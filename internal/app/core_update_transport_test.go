package app

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"naive-client/internal/config"
	"naive-client/internal/telemetry"
	"naive-client/internal/updater"
)

// Verifies initClientUpdater wires a dynamic HTTP client onto desktopShell that honors UpdateProxy and GitHubMirror updates.
func TestInitClientUpdater_WiresDynamicHTTPClient(t *testing.T) {
	a, _, _ := newTestApp(t, nil)
	a.initClientUpdater()

	client := a.testShell().clientUpdaterClient
	if client == nil || client.Transport == nil {
		t.Fatalf("expected initClientUpdater to register a custom HTTP client with transport")
	}

	var mirrorHits atomic.Int32
	mirrorSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mirrorHits.Add(1)
		_, _ = io.WriteString(w, `{"version":"0.9.0"}`)
	}))
	defer mirrorSrv.Close()

	var proxyHits atomic.Int32
	proxySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		proxyHits.Add(1)
		_, _ = io.WriteString(w, `{"version":"0.9.1"}`)
	}))
	defer proxySrv.Close()

	// 1. With no local proxy and GitHubMirror configured, client updater request falls back to mirror.
	a.state.UseRunningServiceForUpd = false
	a.state.GitHubMirror = mirrorSrv.URL + "/"
	a.refreshUpdateNetConfig()

	resp, err := client.Get("https://github.com/jonkimi/mygo-naive-client/releases/latest/download/update-darwin-arm64.json")
	if err != nil {
		t.Fatalf("client updater request via mirror failed: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if mirrorHits.Load() != 1 || string(body) != `{"version":"0.9.0"}` {
		t.Fatalf("expected mirror hit and body, got hits=%d body=%q", mirrorHits.Load(), string(body))
	}

	// 2. Updating UpdateProxy dynamically routes subsequent requests through the dedicated proxy.
	a.state.UpdateProxy = proxySrv.URL
	a.refreshUpdateNetConfig()

	resp2, err := client.Get("http://example.invalid/update.json")
	if err != nil {
		t.Fatalf("client updater request via UpdateProxy failed: %v", err)
	}
	body2, _ := io.ReadAll(resp2.Body)
	_ = resp2.Body.Close()
	if proxyHits.Load() != 1 || string(body2) != `{"version":"0.9.1"}` {
		t.Fatalf("expected UpdateProxy hit and body, got hits=%d body=%q", proxyHits.Load(), string(body2))
	}
}

// Verifies buildUpdaterHTTPOptions includes healthy Sing-Box (DialNode) and Sidecar nodes while excluding CircuitOpen broken nodes.
func TestBuildUpdaterHTTPOptions_IncludesHealthyNodesAndSkipsBroken(t *testing.T) {
	sidecarPort := freeLocalPort(t)
	brokenPort := freeLocalPort(t)

	svcs := []config.Service{
		{
			ID:      "sidecar-ok",
			Name:    "Naive-OK",
			Listens: []string{fmt.Sprintf("socks://127.0.0.1:%d", sidecarPort)},
			Proxies: []string{"https://u:p@ok.example.com:443"},
		},
		{
			ID:      "sidecar-broken",
			Name:    "Naive-Broken",
			Listens: []string{fmt.Sprintf("socks://127.0.0.1:%d", brokenPort)},
			Proxies: []string{"https://u:p@broken.example.com:443"},
		},
		{
			ID:          "singbox-ok",
			Name:        "VLESS-OK",
			Kind:        config.KindExternalProxy,
			ExternalURI: "socks5://127.0.0.1:19999",
		},
	}

	a, _, _ := newTestApp(t, svcs)
	a.state.UseRunningServiceForUpd = true
	a.state.GatewayEnabled = true
	a.state.GatewayPort = freeLocalPort(t)
	a.refreshUpdateNetConfig()

	for _, s := range svcs {
		if err := a.mgr.Start(s); err != nil {
			t.Fatalf("start %s: %v", s.ID, err)
		}
	}
	defer a.mgr.StopAll()

	if err := a.startGateway(); err != nil {
		t.Fatalf("startGateway: %v", err)
	}
	defer a.stopGateway()

	// Mark sidecar-broken as CircuitOpen in telemetry tracker.
	for i, host := range []string{"a.example.com", "b.example.com", "c.example.com"} {
		_ = i
		a.tracker.RecordDial("sidecar-broken", host, 0, errors.New("dial failed"))
	}
	if st := a.tracker.GetScore("sidecar-broken").CircuitState; st != telemetry.CircuitOpen {
		t.Fatalf("expected sidecar-broken CircuitOpen, got %v", st)
	}
	a.tracker.RecordProbe("singbox-ok", 25*time.Millisecond)
	a.tracker.RecordProbe("sidecar-ok", 45*time.Millisecond)

	opts := a.buildUpdaterHTTPOptions(10 * time.Second)
	if opts.LocalEndpoint == nil || opts.LocalEndpoint.Port != a.gateway.Port() {
		t.Fatalf("expected gateway LocalEndpoint on port %d, got %+v", a.gateway.Port(), opts.LocalEndpoint)
	}
	if len(opts.NodeDialers) != 1 || opts.NodeDialers[0].Label != "singbox-ok" {
		t.Fatalf("expected singbox-ok in NodeDialers, got %+v", opts.NodeDialers)
	}
	if len(opts.ExtraEndpoints) != 1 || opts.ExtraEndpoints[0].Port != sidecarPort {
		t.Fatalf("expected only sidecar-ok (port %d) in ExtraEndpoints, got %+v", sidecarPort, opts.ExtraEndpoints)
	}
}

// Verifies update requests bypass gateway preset-gfw strict isolation by falling back directly to healthy node DialNode.
func TestUpdater_BypassGatewayPresetGFWIsolationViaNodeDialer(t *testing.T) {
	originSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "update-payload-via-node")
	}))
	defer originSrv.Close()
	originAddr := originSrv.Listener.Addr().String()

	// Minimal SOCKS5 server representing the remote node outbound that tunnels requests to originSrv.
	socksLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("socksLn listen: %v", err)
	}
	defer socksLn.Close()

	var socksConns atomic.Int32
	go func() {
		for {
			conn, err := socksLn.Accept()
			if err != nil {
				return
			}
			socksConns.Add(1)
			go handleMockSOCKS5(conn, originAddr)
		}
	}()

	socksHost, socksPortStr, _ := net.SplitHostPort(socksLn.Addr().String())
	socksPort, _ := strconv.Atoi(socksPortStr)

	svcHK := config.Service{
		ID:          "node-hk",
		Name:        "HK Node",
		Kind:        config.KindExternalProxy,
		ExternalURI: fmt.Sprintf("socks5://%s:%d", socksHost, socksPort),
		Tags:        []string{"HK"},
	}

	a, _, _ := newTestApp(t, []config.Service{svcHK})
	a.state.UseRunningServiceForUpd = true
	a.state.GatewayEnabled = true
	a.state.GatewayPort = freeLocalPort(t)
	a.refreshUpdateNetConfig()

	// Configure preset-gfw to match github.com while only HK-tagged node exists (0 GFW nodes -> gateway rejects).
	for i := range a.state.RoutingRules {
		if a.state.RoutingRules[i].ID == "preset-gfw" {
			a.state.RoutingRules[i].Enabled = true
			a.state.RoutingRules[i].DomainSuffix = []string{"github.com"}
			a.state.RoutingRules[i].GeoSite = nil
		}
	}
	a.syncRouter()

	if err := a.mgr.Start(svcHK); err != nil {
		t.Fatalf("start svcHK: %v", err)
	}
	defer a.mgr.StopAll()

	if err := a.startGateway(); err != nil {
		t.Fatalf("startGateway: %v", err)
	}
	defer a.stopGateway()

	opts := a.buildUpdaterHTTPOptions(5 * time.Second)
	opts.DisableDirect = true // ensure success comes strictly from NodeDialer, not direct host dial

	client := updater.NewHTTPClient(opts)
	resp, err := client.Get("http://github.com/klzgrad/naiveproxy/releases/latest")
	if err != nil {
		t.Fatalf("expected request to succeed via DialNode fallback despite gateway preset-gfw rejection: %v", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if string(body) != "update-payload-via-node" {
		t.Fatalf("unexpected status=%d body=%q socksConns=%d nodeDialers=%d", resp.StatusCode, string(body), socksConns.Load(), len(opts.NodeDialers))
	}
	if socksConns.Load() == 0 {
		t.Fatalf("expected DialNode to route through HK SOCKS5 node")
	}
}

func handleMockSOCKS5(conn net.Conn, targetAddr string) {
	defer conn.Close()
	buf := make([]byte, 260)
	if _, err := io.ReadFull(conn, buf[:2]); err != nil {
		return
	}
	nMethods := int(buf[1])
	if _, err := io.ReadFull(conn, buf[:nMethods]); err != nil {
		return
	}
	_, _ = conn.Write([]byte{0x05, 0x00})

	if _, err := io.ReadFull(conn, buf[:4]); err != nil {
		return
	}
	switch buf[3] {
	case 0x01: // IPv4
		_, _ = io.ReadFull(conn, buf[:4+2])
	case 0x03: // Domain
		if _, err := io.ReadFull(conn, buf[:1]); err != nil {
			return
		}
		dLen := int(buf[0])
		_, _ = io.ReadFull(conn, buf[:dLen+2])
	case 0x04: // IPv6
		_, _ = io.ReadFull(conn, buf[:16+2])
	}

	upstream, err := net.DialTimeout("tcp", targetAddr, 2*time.Second)
	if err != nil {
		_, _ = conn.Write([]byte{0x05, 0x04, 0x00, 0x01, 0, 0, 0, 0, 0, 0})
		return
	}
	defer upstream.Close()

	resp := make([]byte, 10)
	resp[0] = 0x05
	resp[1] = 0x00
	resp[3] = 0x01
	binary.BigEndian.PutUint16(resp[8:10], 0)
	_, _ = conn.Write(resp)

	go func() {
		_, _ = io.Copy(upstream, conn)
	}()
	_, _ = io.Copy(conn, upstream)
}

// Verifies a failed cold-boot background update check retries once automatically when a service becomes ready.
func TestPendingUpdateCheckRetry_TriggersOnceWhenReady(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses fast local mock server")
	}
	a, tt, _ := newTestApp(t, nil)
	a.testShell().setBackgroundEnabled(true)
	a.state.AutoCheckUpdate = true
	a.state.AutoUpdateCore = false
	a.state.UseRunningServiceForUpd = false
	a.refreshUpdateNetConfig()

	var failRequests atomic.Bool
	failRequests.Store(true)
	var hitCount atomic.Int32

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hitCount.Add(1)
		if failRequests.Load() {
			http.Error(w, "upstream unavailable", http.StatusBadGateway)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(updater.Release{TagName: "v155.0.0.1-1"})
	}))
	defer srv.Close()

	a.naiveReleaseAPI = srv.URL + "/latest"

	// 1. Cold-boot background check fails -> marks pending retry.
	a.triggerCheckUpdate(false)
	waitForUI(t, a, tt, 3*time.Second, func() bool {
		return !a.checkingUpdate && hitCount.Load() == 1
	})

	a.updateRetryMu.Lock()
	pending := a.pendingNaiveCheckRetry
	a.updateRetryMu.Unlock()
	if !pending {
		t.Fatalf("expected pendingNaiveCheckRetry=true after failed background check")
	}

	// 2. Network/service recovers and readiness triggers retry once.
	failRequests.Store(false)
	a.schedulePendingUpdateRetry()

	waitForUI(t, a, tt, 5*time.Second, func() bool {
		return a.latestRelease != nil && a.latestRelease.TagName == "v155.0.0.1-1"
	})

	if hitCount.Load() != 2 {
		t.Fatalf("expected exactly 2 hits (initial + single readiness retry), got %d", hitCount.Load())
	}

	// Subsequent readiness triggers must not re-fire once retried.
	a.schedulePendingUpdateRetry()
	a.drainUI()
	if hitCount.Load() != 2 {
		t.Fatalf("expected no additional retry hits, got %d", hitCount.Load())
	}
}

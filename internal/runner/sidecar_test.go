package runner

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"naive-client/internal/config"
	"naive-client/internal/telemetry"
)

func writeFakeScript(t *testing.T, path, echoMsg string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("shell script test on unix")
	}
	body := "#!/bin/sh\necho \"" + echoMsg + " $1\"\ntrap 'kill \"$child\" 2>/dev/null; exit 0' INT TERM\nwhile true; do sleep 60 & child=$!; wait \"$child\"; done\n"
	if err := os.WriteFile(path, []byte(body), 0o755); err != nil {
		t.Fatalf("failed to write fake script %s: %v", path, err)
	}
}

func TestToXrayConfigJSON(t *testing.T) {
	vlessSvc := config.Service{
		ID:         "vless-node",
		Name:       "VLESS Reality Node",
		Protocol:   config.ProtoVLESS,
		Engine:     config.EngineSidecar,
		Server:     "example.com",
		ServerPort: 443,
		UUID:       "12345678-1234-1234-1234-123456789abc",
		Flow:       "xtls-rprx-vision",
		Security:   "reality",
		SNI:        "yahoo.com",
		Fingerprint: "chrome",
		PublicKey:  "test-pubkey",
		ShortID:    "test-shortid",
		Network:    "tcp",
	}

	cfgBytes, err := GenerateXrayConfig(vlessSvc, 12345)
	if err != nil {
		t.Fatalf("GenerateXrayConfig failed: %v", err)
	}

	var m map[string]any
	if err := json.Unmarshal(cfgBytes, &m); err != nil {
		t.Fatalf("invalid json generated: %v", err)
	}

	inbounds, ok := m["inbounds"].([]any)
	if !ok || len(inbounds) == 0 {
		t.Fatalf("expected inbounds in xray config: %v", m)
	}
	firstInbound := inbounds[0].(map[string]any)
	if int(firstInbound["port"].(float64)) != 12345 {
		t.Errorf("inbound port = %v, want 12345", firstInbound["port"])
	}
	if firstInbound["protocol"] != "socks" {
		t.Errorf("inbound protocol = %v, want socks", firstInbound["protocol"])
	}

	outbounds, ok := m["outbounds"].([]any)
	if !ok || len(outbounds) == 0 {
		t.Fatalf("expected outbounds in xray config: %v", m)
	}
	firstOutbound := outbounds[0].(map[string]any)
	if firstOutbound["protocol"] != "vless" {
		t.Errorf("outbound protocol = %v, want vless", firstOutbound["protocol"])
	}
}

func TestToXrayConfigJSON_VMess(t *testing.T) {
	vmessSvc := config.Service{
		ID:         "vmess-xray",
		Name:       "VMess Xray",
		Protocol:   config.ProtoVMess,
		Engine:     config.EngineSidecar,
		Server:     "104.16.1.1",
		ServerPort: 443,
		UUID:       "12345678-1234-1234-1234-123456789abc",
		Method:     "aes-128-gcm",
		Security:   "tls",
		Network:    "WS",
		Path:       "/ws?ed=2048",
		Host:       "cdn.example.com:443",
	}

	cfgBytes, err := GenerateXrayConfig(vmessSvc, 12346)
	if err != nil {
		t.Fatalf("GenerateXrayConfig VMess failed: %v", err)
	}

	var m map[string]any
	if err := json.Unmarshal(cfgBytes, &m); err != nil {
		t.Fatalf("invalid json: %v", err)
	}
	ob := m["outbounds"].([]any)[0].(map[string]any)
	settings := ob["settings"].(map[string]any)
	user := settings["vnext"].([]any)[0].(map[string]any)["users"].([]any)[0].(map[string]any)
	if user["security"] != "aes-128-gcm" {
		t.Errorf("vmess user security = %v, want aes-128-gcm", user["security"])
	}
	st := ob["streamSettings"].(map[string]any)
	if st["network"] != "ws" {
		t.Errorf("streamSettings network = %v, want ws", st["network"])
	}
	tlsSettings := st["tlsSettings"].(map[string]any)
	if tlsSettings["serverName"] != "cdn.example.com" {
		t.Errorf("tlsSettings serverName = %v, want cdn.example.com", tlsSettings["serverName"])
	}
	wsHeaders := st["wsSettings"].(map[string]any)["headers"].(map[string]any)
	if wsHeaders["Host"] != "cdn.example.com:443" {
		t.Errorf("wsSettings Host = %v, want cdn.example.com:443", wsHeaders["Host"])
	}

	// Legacy gRPC Path fallback
	grpcSvc := config.Service{
		ID:         "vmess-xray-grpc",
		Protocol:   config.ProtoVMess,
		Engine:     config.EngineSidecar,
		Server:     "grpc.example.com",
		ServerPort: 443,
		UUID:       "12345678-1234-1234-1234-123456789abc",
		Network:    "grpc",
		Path:       "LegacySvc",
		Security:   "none",
	}
	cfgBytes2, err := GenerateXrayConfig(grpcSvc, 12347)
	if err != nil {
		t.Fatalf("GenerateXrayConfig VMess gRPC failed: %v", err)
	}
	var m2 map[string]any
	_ = json.Unmarshal(cfgBytes2, &m2)
	ob2 := m2["outbounds"].([]any)[0].(map[string]any)
	grpcSettings := ob2["streamSettings"].(map[string]any)["grpcSettings"].(map[string]any)
	if grpcSettings["serviceName"] != "LegacySvc" {
		t.Errorf("grpcSettings serviceName = %v, want LegacySvc", grpcSettings["serviceName"])
	}
}

func TestManagerDynamicPortAllocation(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("unix only")
	}
	dir := t.TempDir()
	bin := filepath.Join(dir, "naive")
	writeFakeScript(t, bin, "naive started")

	mgr := NewManager(bin, dir, nil)
	svc := config.Service{
		ID:       "dynamic-node",
		Name:     "Dynamic Port Node",
		Protocol: config.ProtoNaive,
		Engine:   config.EngineSidecar,
		Listens:  []string{"socks://127.0.0.1:0"},
		Proxies:  []string{"https://user:pass@example.com"},
	}

	if err := mgr.Start(svc); err != nil {
		t.Fatalf("Start dynamic port service failed: %v", err)
	}
	defer mgr.Stop(svc.ID)

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if mgr.StatusOf(svc.ID).State == StateRunning {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}

	st := mgr.StatusOf(svc.ID)
	if st.State != StateRunning {
		t.Fatalf("expected service running, got %+v", st)
	}
	if st.AllocatedPort <= 0 {
		t.Errorf("expected AllocatedPort > 0, got %d", st.AllocatedPort)
	}
}

func TestManagerDualSidecarSelection(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("unix only")
	}
	dir := t.TempDir()
	naiveBin := filepath.Join(dir, "naive")
	writeFakeScript(t, naiveBin, "naive started")
	xrayBin := filepath.Join(dir, "xray")
	writeFakeScript(t, xrayBin, "xray started")

	mgr := NewManager(naiveBin, dir, nil)
	mgr.SetXrayBinaryPath(xrayBin)

	// Sidecar with VLESS protocol should use xray binary
	vlessSvc := config.Service{
		ID:         "vless-sidecar",
		Name:       "VLESS Sidecar",
		Protocol:   config.ProtoVLESS,
		Engine:     config.EngineSidecar,
		Server:     "vless.example.com",
		ServerPort: 443,
		UUID:       "12345678-1234-1234-1234-123456789abc",
		Listens:    []string{"socks://127.0.0.1:0"},
	}

	if err := mgr.Start(vlessSvc); err != nil {
		t.Fatalf("Start VLESS sidecar failed: %v", err)
	}
	defer mgr.Stop(vlessSvc.ID)

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if mgr.StatusOf(vlessSvc.ID).State == StateRunning {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}

	st := mgr.StatusOf(vlessSvc.ID)
	if st.State != StateRunning {
		t.Fatalf("expected VLESS sidecar running, got %+v", st)
	}

	deadline = time.Now().Add(2 * time.Second)
	hasXray := false
	var logs []string
	for time.Now().Before(deadline) {
		logs = mgr.LogsOf(vlessSvc.ID).Lines()
		for _, l := range logs {
			if strings.Contains(l, "xray started") {
				hasXray = true
				break
			}
		}
		if hasXray {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if !hasXray {
		t.Errorf("expected logs to contain 'xray started', got: %v", logs)
	}
}

// Regression: sidecar subprocesses (xray/naive) previously inherited HTTP_PROXY/HTTPS_PROXY/ALL_PROXY
// from the parent process, allowing Xray transports to loop back into the local gateway (:10809)
// and pollute Insights logs.
func TestManagerSidecarSanitizesProxyEnv(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("unix only")
	}
	dir := t.TempDir()
	xrayBin := filepath.Join(dir, "xray")
	script := "#!/bin/sh\necho \"ENV_HTTP_PROXY=${HTTP_PROXY:-unset}\"\necho \"ENV_http_proxy=${http_proxy:-unset}\"\necho \"ENV_HTTPS_PROXY=${HTTPS_PROXY:-unset}\"\necho \"ENV_ALL_PROXY=${ALL_PROXY:-unset}\"\necho \"ENV_NO_PROXY=${NO_PROXY:-unset}\"\necho \"ENV_KEEP=${KEEP_ME_SIDECAR:-unset}\"\ntrap 'kill \"$child\" 2>/dev/null; exit 0' INT TERM\nwhile true; do sleep 60 & child=$!; wait \"$child\"; done\n"
	if err := os.WriteFile(xrayBin, []byte(script), 0o755); err != nil {
		t.Fatalf("write fake xray script: %v", err)
	}

	t.Setenv("HTTP_PROXY", "http://127.0.0.1:10809")
	t.Setenv("http_proxy", "http://127.0.0.1:10809")
	t.Setenv("HTTPS_PROXY", "http://127.0.0.1:10809")
	t.Setenv("ALL_PROXY", "socks5://127.0.0.1:10809")
	t.Setenv("NO_PROXY", "localhost")
	t.Setenv("KEEP_ME_SIDECAR", "preserved")

	mgr := NewManager("", dir, nil)
	mgr.SetXrayBinaryPath(xrayBin)
	svc := config.Service{
		ID:         "vless-env-test",
		Name:       "VLESS Env",
		Protocol:   config.ProtoVLESS,
		Engine:     config.EngineSidecar,
		Server:     "vless.example.com",
		ServerPort: 443,
		UUID:       "12345678-1234-1234-1234-123456789abc",
		Listens:    []string{"socks://127.0.0.1:0"},
	}

	if err := mgr.Start(svc); err != nil {
		t.Fatalf("Start failed: %v", err)
	}
	defer mgr.Stop(svc.ID)

	deadline := time.Now().Add(2 * time.Second)
	var joined string
	for time.Now().Before(deadline) {
		joined = strings.Join(mgr.LogsOf(svc.ID).Lines(), "\n")
		if strings.Contains(joined, "ENV_KEEP=") {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}

	for _, want := range []string{
		"ENV_HTTP_PROXY=unset",
		"ENV_http_proxy=unset",
		"ENV_HTTPS_PROXY=unset",
		"ENV_ALL_PROXY=unset",
		"ENV_NO_PROXY=unset",
		"ENV_KEEP=preserved",
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("expected %q in sidecar logs, got:\n%s", want, joined)
		}
	}
}

// Tests that Xray sidecar config strips IPv6 brackets and honors DNS IP strategy, and Manager rewrites ::0 listen URIs cleanly.
func TestXrayAndManager_IPv6Support(t *testing.T) {
	svc := config.Service{
		ID:         "vless-xray-v6",
		Name:       "VLESS V6",
		Protocol:   config.ProtoVLESS,
		Engine:     config.EngineSidecar,
		Server:     "[2001:db8::9]",
		ServerPort: 443,
		UUID:       "12345678-1234-1234-1234-123456789abc",
	}
	raw, err := GenerateXrayConfigWithOptions(svc, 10812, "warning", "prefer_ipv6")
	if err != nil {
		t.Fatalf("GenerateXrayConfigWithOptions failed: %v", err)
	}
	var parsed map[string]any
	if err := json.Unmarshal(raw, &parsed); err != nil {
		t.Fatalf("unmarshal xray json: %v", err)
	}
	ob := parsed["outbounds"].([]any)[0].(map[string]any)
	addr := ob["settings"].(map[string]any)["vnext"].([]any)[0].(map[string]any)["address"]
	if addr != "2001:db8::9" {
		t.Errorf("expected unbracketed IPv6 server 2001:db8::9, got %v", addr)
	}
	dnsCfg, _ := parsed["dns"].(map[string]any)
	if dnsCfg["queryStrategy"] != "UseIP" {
		t.Errorf("expected dns.queryStrategy UseIP for prefer_ipv6, got %v", dnsCfg["queryStrategy"])
	}

	if runtime.GOOS != "windows" {
		dir := t.TempDir()
		bin := filepath.Join(dir, "naive")
		writeFakeScript(t, bin, "naive started")
		mgr := NewManager(bin, dir, nil)
		nSvc := config.Service{
			ID:       "naive-v6-loop",
			Name:     "Naive V6",
			Protocol: config.ProtoNaive,
			Engine:   config.EngineSidecar,
			Listens:  []string{"socks://[::1]:0"},
			Proxies:  []string{"https://u:p@example.com"},
		}
		if err := mgr.Start(nSvc); err != nil {
			t.Fatalf("Start naive [::1]:0 failed: %v", err)
		}
		defer mgr.Stop(nSvc.ID)
		if got := mgr.StatusOf(nSvc.ID).AllocatedPort; got <= 0 {
			t.Errorf("expected allocated port > 0, got %d", got)
		}
	}
}

// Tests that ProbeIPv6WithTransport distinguishes reachable targets, unreachable targets, and canceled parent contexts.
func TestProbeIPv6WithTransport(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	tr := &http.Transport{}
	if sup, conc := ProbeIPv6WithTransport(context.Background(), tr, []string{srv.URL}); !sup || !conc {
		t.Fatalf("expected (true, true) for reachable target %s, got (%v, %v)", srv.URL, sup, conc)
	}

	// Closed URL yields (false, true); second reachable URL succeeds.
	closedSrv := httptest.NewServer(http.NotFoundHandler())
	closedURL := closedSrv.URL
	closedSrv.Close()
	if sup, conc := ProbeIPv6WithTransport(context.Background(), tr, []string{closedURL, srv.URL}); !sup || !conc {
		t.Fatalf("expected fallback target to succeed, got (%v, %v)", sup, conc)
	}
	if sup, conc := ProbeIPv6WithTransport(context.Background(), tr, []string{closedURL}); sup || !conc {
		t.Fatalf("expected (false, true) when all targets fail cleanly, got (%v, %v)", sup, conc)
	}

	canceledCtx, cancel := context.WithCancel(context.Background())
	cancel()
	if sup, conc := ProbeIPv6WithTransport(canceledCtx, tr, []string{srv.URL}); sup || conc {
		t.Fatalf("expected (false, false) when parent context is canceled, got (%v, %v)", sup, conc)
	}
}

// Regression: ProbeIPv6DetailedWithTransport must race targets in parallel and classify
// inconclusive errors (gateway unavailable, EOF, HTTP 5xx), timeouts, and definite IPv6 rejections separately.
func TestProbeIPv6DetailedWithTransport_Classification(t *testing.T) {
	oldTimeout := ipv6ProbeAttemptTimeout
	ipv6ProbeAttemptTimeout = 150 * time.Millisecond
	defer func() { ipv6ProbeAttemptTimeout = oldTimeout }()

	// 1. Parallel race: one stalled target + one fast target must succeed immediately.
	fastSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer fastSrv.Close()

	stallDone := make(chan struct{})
	stallSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-stallDone:
		}
	}))
	defer func() {
		close(stallDone)
		stallSrv.Close()
	}()

	start := time.Now()
	got := ProbeIPv6DetailedWithTransport(context.Background(), &http.Transport{}, []string{stallSrv.URL, fastSrv.URL})
	if got != IPv6ProbeSupported {
		t.Fatalf("expected parallel race to return IPv6ProbeSupported, got %v", got)
	}
	if time.Since(start) > 120*time.Millisecond {
		t.Fatalf("expected parallel race not to wait for stalled target, took %v", time.Since(start))
	}

	// 2. Gateway / infrastructure errors must return IPv6ProbeInconclusive.
	gwDownTr := &http.Transport{
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			return nil, fmt.Errorf("%w: gateway engine is not running", ErrIPv6ProbeInconclusive)
		},
	}
	if got := ProbeIPv6DetailedWithTransport(context.Background(), gwDownTr, []string{"https://[2606:4700:4700::1111]/", "https://[2001:4860:4860::8888]/"}); got != IPv6ProbeInconclusive {
		t.Fatalf("gateway unavailable must return IPv6ProbeInconclusive, got %v", got)
	}

	// 3. Proxy-masked stream closure (EOF from VLESS/VMess/Trojan/SS/NaiveProxy) returns IPv6ProbeUnsupportedSoft
	// (so callers confirm with a retry rather than leaving IPv4-only nodes stuck at Unknown),
	// whereas an origin HTTP 502 over IPv6 returns IPv6ProbeInconclusive.
	eofTr := &http.Transport{
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			return nil, io.ErrUnexpectedEOF
		},
	}
	if got := ProbeIPv6DetailedWithTransport(context.Background(), eofTr, []string{"https://[2606:4700:4700::1111]/", "https://[2001:4860:4860::8888]/"}); got != IPv6ProbeUnsupportedSoft {
		t.Fatalf("proxy EOF across all targets must return IPv6ProbeUnsupportedSoft, got %v", got)
	}
	err502Srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
	}))
	defer err502Srv.Close()
	if got := ProbeIPv6DetailedWithTransport(context.Background(), &http.Transport{}, []string{err502Srv.URL}); got != IPv6ProbeInconclusive {
		t.Fatalf("origin HTTP 502 must return IPv6ProbeInconclusive, got %v", got)
	}

	// 4. All targets timing out returns IPv6ProbeUnsupportedSoft (and ProbeIPv6WithTransport returns conclusive=false).
	timeoutTr := &http.Transport{
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			return nil, context.DeadlineExceeded
		},
	}
	if got := ProbeIPv6DetailedWithTransport(context.Background(), timeoutTr, []string{"https://[2606:4700:4700::1111]/", "https://[2001:4860:4860::8888]/"}); got != IPv6ProbeUnsupportedSoft {
		t.Fatalf("expected IPv6ProbeUnsupportedSoft on all-timeout targets, got %v", got)
	}
	if sup, conc := ProbeIPv6WithTransport(context.Background(), timeoutTr, []string{"https://[2606:4700:4700::1111]/"}); sup || conc {
		t.Fatalf("ProbeIPv6WithTransport must treat soft failure as non-conclusive, got (%v, %v)", sup, conc)
	}

	// 5. All targets returning definite IPv6 unsupported errors returns IPv6ProbeUnsupportedDefinite.
	v4OnlyTr := &http.Transport{
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			return nil, errors.New("connect: network is unreachable")
		},
	}
	if got := ProbeIPv6DetailedWithTransport(context.Background(), v4OnlyTr, []string{"https://[2606:4700:4700::1111]/", "https://[2001:4860:4860::8888]/"}); got != IPv6ProbeUnsupportedDefinite {
		t.Fatalf("expected IPv6ProbeUnsupportedDefinite for ENETUNREACH, got %v", got)
	}

	// 6. dialSOCKS5 decodes RFC 1928 reply codes into telemetry-recognized IPv6 unsupported errors,
	// and wraps unreachable local proxy ports with ErrIPv6ProbeInconclusive.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen mock socks5: %v", err)
	}
	defer ln.Close()
	go func() {
		conn, acceptErr := ln.Accept()
		if acceptErr != nil {
			return
		}
		defer conn.Close()
		var greet [3]byte
		_, _ = io.ReadFull(conn, greet[:])
		_, _ = conn.Write([]byte{0x05, 0x00})
		var req [22]byte // VER CMD RSV ATYP(0x04) + 16 IPv6 + 2 port
		_, _ = io.ReadFull(conn, req[:])
		// Reply 0x03 = Network unreachable
		_, _ = conn.Write([]byte{0x05, 0x03, 0x00, 0x01, 0, 0, 0, 0, 0, 0})
	}()
	_, socksErr := dialSOCKS5(context.Background(), ln.Addr().String(), "", "", "[2606:4700:4700::1111]:443")
	if socksErr == nil || !telemetry.IsNodeWideIPv6UnsupportedError(socksErr) {
		t.Fatalf("expected SOCKS5 reply 0x03 to match IsNodeWideIPv6UnsupportedError, got %v", socksErr)
	}

	deadLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen dead port: %v", err)
	}
	deadAddr := deadLn.Addr().String()
	_ = deadLn.Close()
	_, localErr := dialSOCKS5(context.Background(), deadAddr, "", "", "[2606:4700:4700::1111]:443")
	if localErr == nil || !errors.Is(localErr, ErrIPv6ProbeInconclusive) {
		t.Fatalf("expected dead local SOCKS5 proxy error to wrap ErrIPv6ProbeInconclusive, got %v", localErr)
	}
}

// Tests that ProbeUDPDetailed classifies valid DNS-over-UDP replies, explicit UDP-unsupported rejections,
// gateway unavailability, and silent UDP timeouts accurately.
func TestProbeUDPDetailed_Classification(t *testing.T) {
	t.Parallel()
	// Local mock DNS-over-UDP responder that echoes TXID with QR=1.
	dnsPC, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen mock udp dns: %v", err)
	}
	defer dnsPC.Close()
	go func() {
		buf := make([]byte, 512)
		for {
			n, addr, readErr := dnsPC.ReadFrom(buf)
			if readErr != nil {
				return
			}
			if n >= 12 {
				resp := make([]byte, n)
				copy(resp, buf[:n])
				resp[2] |= 0x80 // QR=1 response
				_, _ = dnsPC.WriteTo(resp, addr)
			}
		}
	}()

	// Local silent blackhole UDP socket (receives packets, never replies).
	blackholePC, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen blackhole udp: %v", err)
	}
	defer blackholePC.Close()

	const attemptTimeout = 150 * time.Millisecond

	directListen := func(ctx context.Context, addr string) (net.PacketConn, error) {
		return net.ListenPacket("udp4", "127.0.0.1:0")
	}

	// 1. Parallel race: one blackhole + one valid DNS responder -> UDPProbeSupported.
	if got := ProbeUDPDetailedWithTimeout(context.Background(), directListen, []string{blackholePC.LocalAddr().String(), dnsPC.LocalAddr().String()}, attemptTimeout); got != UDPProbeSupported {
		t.Fatalf("expected UDPProbeSupported when at least one DNS responder replies, got %v", got)
	}

	// 2. Gateway/outbound unavailability -> UDPProbeInconclusive.
	gwDown := func(ctx context.Context, addr string) (net.PacketConn, error) {
		return nil, fmt.Errorf("%w: gateway engine is not running", ErrUDPProbeInconclusive)
	}
	if got := ProbeUDPDetailedWithTimeout(context.Background(), gwDown, []string{"1.1.1.1:53", "8.8.8.8:53"}, attemptTimeout); got != UDPProbeInconclusive {
		t.Fatalf("expected UDPProbeInconclusive when gateway is down, got %v", got)
	}

	// 3. Explicit SOCKS5/protocol UDP rejection across all targets -> UDPProbeUnsupportedDefinite.
	explicitReject := func(ctx context.Context, addr string) (net.PacketConn, error) {
		return nil, errors.New("socks5: command not supported")
	}
	if got := ProbeUDPDetailedWithTimeout(context.Background(), explicitReject, []string{"1.1.1.1:53", "8.8.8.8:53"}, attemptTimeout); got != UDPProbeUnsupportedDefinite {
		t.Fatalf("expected UDPProbeUnsupportedDefinite for explicit rejection, got %v", got)
	}
	// Regression: sing-box SOCKS5 client reports ReplyCodeUnsupported (0x07) as "socks5: request rejected, code=7".
	singCode7Reject := func(ctx context.Context, addr string) (net.PacketConn, error) {
		return nil, errors.New("socks5: request rejected, code=7")
	}
	if got := ProbeUDPDetailedWithTimeout(context.Background(), singCode7Reject, []string{"1.1.1.1:53", "8.8.8.8:53"}, attemptTimeout); got != UDPProbeUnsupportedDefinite {
		t.Fatalf("expected UDPProbeUnsupportedDefinite for sing socks5 code=7 rejection, got %v", got)
	}

	// 4. All targets silently dropping packets -> UDPProbeUnsupportedSoft.
	if got := ProbeUDPDetailedWithTimeout(context.Background(), directListen, []string{blackholePC.LocalAddr().String()}, attemptTimeout); got != UDPProbeUnsupportedSoft {
		t.Fatalf("expected UDPProbeUnsupportedSoft on silent UDP blackhole, got %v", got)
	}
}

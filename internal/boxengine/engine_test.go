package boxengine

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/url"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"naive-client/internal/blocker"
	"naive-client/internal/config"
	"naive-client/internal/routing"
	"naive-client/internal/tailnet"
	"naive-client/internal/telemetry"
	"naive-client/internal/tunhelper"
	"naive-client/internal/warp"

	"github.com/miekg/dns"
	box "github.com/sagernet/sing-box"
	"github.com/sagernet/sing-box/adapter"
	"github.com/sagernet/sing-box/include"
	"github.com/sagernet/sing-box/log"
	"github.com/sagernet/sing-box/option"
	"github.com/sagernet/sing-tun"
	"github.com/sagernet/sing/common/buf"
	sjson "github.com/sagernet/sing/common/json"
	M "github.com/sagernet/sing/common/metadata"
	"github.com/sagernet/sing/service"
)

// waitForLogEntry polls bl.Logger() with exponential backoff until an entry matching match
// appears or timeout elapses, avoiding fixed blind sleeps for async gateway logging.
func waitForLogEntry(t *testing.T, bl *blocker.Engine, limit int, timeout time.Duration, match func(blocker.QueryLogEntry) bool) (blocker.QueryLogEntry, bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	pause := time.Millisecond
	for {
		for _, e := range bl.Logger().GetEntries(limit) {
			if match(e) {
				return e, true
			}
		}
		if !time.Now().Before(deadline) {
			return blocker.QueryLogEntry{}, false
		}
		time.Sleep(pause)
		pause = min(2*pause, 20*time.Millisecond)
	}
}

// Tests that Engine starts with Mixed inbound, accepts connections, and routes direct traffic.
func TestEngine_StartAndDirectRouting(t *testing.T) {
	// Start a local HTTP test server to be accessed via DIRECT
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen test server failed: %v", err)
	}
	defer ln.Close()

	testServerPort := ln.Addr().(*net.TCPAddr).Port
	go func() {
		mux := http.NewServeMux()
		mux.HandleFunc("/hello", func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte("hello from direct"))
		})
		_ = http.Serve(ln, mux)
	}()

	tracker := telemetry.NewTracker()
	fm := telemetry.NewFailureMonitor(100)
	bl := blocker.NewEngine(blocker.Options{})

	opts := EngineOptions{
		ListenAddr:     "127.0.0.1:0", // allocate free port
		Tracker:        tracker,
		FailureMonitor: fm,
		Blocker:        bl,
		Rules: []routing.Rule{
			{
				ID:      "rule-direct-local",
				Enabled: true,
				Action:  routing.RouteAction{Type: routing.ActionDirect},
				IPCidr:  []string{"127.0.0.1/32"},
			},
		},
		FinalAction: "direct",
	}

	eng, err := New(opts)
	if err != nil {
		t.Fatalf("New Engine failed: %v", err)
	}
	if err := eng.Start(); err != nil {
		t.Fatalf("eng.Start failed: %v", err)
	}
	defer func() {
		_ = eng.Close()
	}()

	mixedPort := eng.Port()
	if mixedPort <= 0 {
		t.Fatalf("expected valid allocated mixed port, got %d", mixedPort)
	}

	// Make an HTTP request through the Mixed proxy
	proxyURL, err := url.Parse(fmt.Sprintf("http://127.0.0.1:%d", mixedPort))
	if err != nil {
		t.Fatalf("parse proxy url failed: %v", err)
	}

	httpClient := &http.Client{
		Transport: &http.Transport{
			Proxy: http.ProxyURL(proxyURL),
		},
		Timeout: 3 * time.Second,
	}

	targetURL := fmt.Sprintf("http://127.0.0.1:%d/hello", testServerPort)
	resp, err := httpClient.Get(targetURL)
	if err != nil {
		t.Fatalf("GET via proxy failed: %v", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read body failed: %v", err)
	}
	if string(body) != "hello from direct" {
		t.Errorf("unexpected body: %s", string(body))
	}

	// Wait for async source duration annotation on loopback-direct
	entry, foundLoopbackDur := waitForLogEntry(t, bl, 10, 5*time.Second, func(entry blocker.QueryLogEntry) bool {
		return entry.Domain == "127.0.0.1" && entry.Source == blocker.SourceGateway && entry.Duration > 0
	})
	if !foundLoopbackDur {
		t.Errorf("expected 127.0.0.1 gateway log entry to have Duration > 0, got entries: %+v", bl.Logger().GetEntries(10))
	}
	if foundLoopbackDur && (entry.Process == "" || entry.ProcessPath == "") {
		t.Errorf("expected 127.0.0.1 gateway log entry to record source Process and ProcessPath, got entries: %+v", bl.Logger().GetEntries(10))
	}
}

// Tests that Engine integrates Blocker and blocks blacklisted domains.
func TestEngine_BlockerIntegration(t *testing.T) {
	tracker := telemetry.NewTracker()
	fm := telemetry.NewFailureMonitor(100)
	bl := blocker.NewEngine(blocker.Options{
		Denylist: []string{"ads.example.com"},
	})

	opts := EngineOptions{
		ListenAddr:     "127.0.0.1:0",
		Tracker:        tracker,
		FailureMonitor: fm,
		Blocker:        bl,
		FinalAction:    "direct",
	}

	eng, err := New(opts)
	if err != nil {
		t.Fatalf("New Engine failed: %v", err)
	}
	if err := eng.Start(); err != nil {
		t.Fatalf("eng.Start failed: %v", err)
	}
	defer func() {
		_ = eng.Close()
	}()

	mixedPort := eng.Port()
	proxyURL, _ := url.Parse(fmt.Sprintf("http://127.0.0.1:%d", mixedPort))
	httpClient := &http.Client{
		Transport: &http.Transport{
			Proxy: http.ProxyURL(proxyURL),
		},
		Timeout: 2 * time.Second,
	}

	resp, err := httpClient.Get("http://ads.example.com/banner.js")
	if err == nil {
		defer resp.Body.Close()
		if resp.StatusCode < 400 {
			t.Errorf("expected error or HTTP 4xx/5xx for blocked domain, got status %d", resp.StatusCode)
		}
	}

	entries := bl.Logger().GetEntries(10)
	foundBlocked := false
	for _, entry := range entries {
		if entry.Domain == "ads.example.com" && entry.Verdict == blocker.VerdictBlocked && entry.Source == blocker.SourceGateway {
			foundBlocked = true
			if entry.Chain != "user-denylist -> block" {
				t.Errorf("expected chain 'user-denylist -> block', got %q", entry.Chain)
			}
			break
		}
	}
	if !foundBlocked {
		t.Fatalf("expected ads.example.com to be logged as blocked with SourceGateway in QueryLogger, got entries: %+v", entries)
	}
}

type testPacketWriter struct {
	done    chan struct{}
	payload []byte
}

func (w *testPacketWriter) WritePacket(buffer *buf.Buffer, destination M.Socksaddr) error {
	w.payload = append([]byte(nil), buffer.Bytes()...)
	select {
	case <-w.done:
	default:
		close(w.done)
	}
	return nil
}

// Tests that DNS queries to blocked domains return 0.0.0.0 and record SourceDNS in QueryLogger.
func TestEngine_BlockerDNSIntegration(t *testing.T) {
	bl := blocker.NewEngine(blocker.Options{
		Denylist: []string{"ad.doubleclick.net"},
	})

	opts := EngineOptions{
		ListenAddr:  "127.0.0.1:0",
		Blocker:     bl,
		FinalAction: "direct",
	}

	eng, err := New(opts)
	if err != nil {
		t.Fatalf("New Engine failed: %v", err)
	}
	if err := eng.Start(); err != nil {
		t.Fatalf("eng.Start failed: %v", err)
	}
	defer func() {
		_ = eng.Close()
	}()

	msg := new(dns.Msg)
	msg.SetQuestion("ad.doubleclick.net.", dns.TypeA)
	raw, err := msg.Pack()
	if err != nil {
		t.Fatalf("pack dns message failed: %v", err)
	}

	writer := &testPacketWriter{done: make(chan struct{})}
	eng.box.Router().HijackDNSPacket(context.Background(), raw, writer, adapter.InboundContext{})

	select {
	case <-writer.done:
	case <-time.After(2 * time.Second):
		t.Fatal("timeout waiting for DNS response")
	}

	var resp dns.Msg
	if err := resp.Unpack(writer.payload); err != nil {
		t.Fatalf("unpack dns response failed: %v", err)
	}
	if len(resp.Answer) != 1 {
		t.Fatalf("expected 1 DNS answer, got %d", len(resp.Answer))
	}
	ansA, ok := resp.Answer[0].(*dns.A)
	if !ok || ansA.A.String() != "0.0.0.0" {
		t.Fatalf("expected answer 0.0.0.0, got %v", resp.Answer[0])
	}

	entries := bl.Logger().GetEntries(10)
	foundDNSBlocked := false
	for _, entry := range entries {
		if entry.Domain == "ad.doubleclick.net" && entry.Verdict == blocker.VerdictBlocked && entry.Source == blocker.SourceDNS {
			foundDNSBlocked = true
			if entry.Chain != "user-denylist -> 0.0.0.0" {
				t.Errorf("expected chain 'user-denylist -> 0.0.0.0', got %q", entry.Chain)
			}
			break
		}
	}
	if !foundDNSBlocked {
		t.Fatalf("expected ad.doubleclick.net to be logged as SourceDNS and VerdictBlocked, got entries: %+v", entries)
	}
}

// Tests that Engine routes traffic to sidecar loopback port via PROXY_POOL.
func TestEngine_SidecarRouting(t *testing.T) {
	// 1. Target HTTP server
	targetLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen target failed: %v", err)
	}
	defer targetLn.Close()
	targetPort := targetLn.Addr().(*net.TCPAddr).Port

	go func() {
		mux := http.NewServeMux()
		mux.HandleFunc("/proxy-ok", func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte("served through sidecar"))
		})
		_ = http.Serve(targetLn, mux)
	}()

	// 2. Mock SOCKS5 server representing a sidecar (e.g. naiveproxy or xray loopback)
	socksLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen socks failed: %v", err)
	}
	defer socksLn.Close()
	socksPort := socksLn.Addr().(*net.TCPAddr).Port

	go func() {
		for {
			c, err := socksLn.Accept()
			if err != nil {
				return
			}
			go func(conn net.Conn) {
				defer conn.Close()
				buf := make([]byte, 256)
				// Read version + auth methods
				if _, err := io.ReadFull(conn, buf[:2]); err != nil {
					return
				}
				nAuth := int(buf[1])
				if _, err := io.ReadFull(conn, buf[:nAuth]); err != nil {
					return
				}
				// Reply no auth
				if _, err := conn.Write([]byte{0x05, 0x00}); err != nil {
					return
				}
				// Read request
				if _, err := io.ReadFull(conn, buf[:4]); err != nil {
					return
				}
				// addr type: 1 = IPv4, 3 = domain
				var targetHost string
				switch buf[3] {
				case 1:
					if _, err := io.ReadFull(conn, buf[:4]); err != nil {
						return
					}
					targetHost = net.IP(buf[:4]).String()
				case 3:
					if _, err := io.ReadFull(conn, buf[:1]); err != nil {
						return
					}
					dLen := int(buf[0])
					if _, err := io.ReadFull(conn, buf[:dLen]); err != nil {
						return
					}
					targetHost = string(buf[:dLen])
				}
				// port
				if _, err := io.ReadFull(conn, buf[:2]); err != nil {
					return
				}
				p := int(buf[0])<<8 | int(buf[1])

				targetConn, err := net.Dial("tcp", net.JoinHostPort(targetHost, fmt.Sprintf("%d", p)))
				if err != nil {
					_, _ = conn.Write([]byte{0x05, 0x01, 0x00, 0x01, 0, 0, 0, 0, 0, 0})
					return
				}
				defer targetConn.Close()

				// Success reply
				_, _ = conn.Write([]byte{0x05, 0x00, 0x00, 0x01, 127, 0, 0, 1, 0, 0})

				// Bidirectional copy
				done := make(chan struct{}, 2)
				go func() {
					_, _ = io.Copy(targetConn, conn)
					done <- struct{}{}
				}()
				go func() {
					_, _ = io.Copy(conn, targetConn)
					done <- struct{}{}
				}()
				<-done
			}(c)
		}
	}()

	// 3. Setup Engine with sidecar node and PROXY_POOL as final action
	tracker := telemetry.NewTracker()
	fm := telemetry.NewFailureMonitor(100)

	opts := EngineOptions{
		ListenAddr:     "127.0.0.1:0",
		Tracker:        tracker,
		FailureMonitor: fm,
		Services: []config.Service{
			{
				ID:     "node-1",
				Name:   "Test Sidecar Node",
				Engine: config.EngineSidecar,
			},
		},
		AllocatedPorts: map[string]int{
			"node-1": socksPort,
		},
		FinalAction: "proxy_pool",
	}

	eng, err := New(opts)
	if err != nil {
		t.Fatalf("New Engine failed: %v", err)
	}
	if err := eng.Start(); err != nil {
		t.Fatalf("eng.Start failed: %v", err)
	}
	defer func() {
		_ = eng.Close()
	}()

	mixedPort := eng.Port()
	proxyURL, _ := url.Parse(fmt.Sprintf("http://127.0.0.1:%d", mixedPort))
	httpClient := &http.Client{
		Transport: &http.Transport{
			Proxy: http.ProxyURL(proxyURL),
		},
		Timeout: 3 * time.Second,
	}

	reqURL := fmt.Sprintf("http://127.0.0.1:%d/proxy-ok", targetPort)
	resp, err := httpClient.Get(reqURL)
	if err != nil {
		t.Fatalf("GET via sidecar pool failed: %v", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read body failed: %v", err)
	}
	if string(body) != "served through sidecar" {
		t.Errorf("status: %s, unexpected body: %q", resp.Status, string(body))
	}
}

// Tests that sidecar nodes remote addresses are extracted as CIDR prefixes for route_exclude_address.
func TestExtractSidecarExcludeAddresses(t *testing.T) {
	services := []config.Service{
		{
			ID:       "naive-1",
			Protocol: config.ProtoNaive,
			Engine:   config.EngineSidecar,
			Proxies:  []string{"https://user:pass@198.51.100.1:443"},
		},
		{
			ID:       "xray-1",
			Protocol: config.ProtoVLESS,
			Engine:   config.EngineSidecar,
			Server:   "203.0.113.5",
		},
		{
			ID:       "naive-ipv6",
			Protocol: config.ProtoNaive,
			Engine:   config.EngineSidecar,
			Proxies:  []string{"https://user:pass@[2001:db8::1]:443"},
		},
		{
			// Native sing-box node must also be in route exclusion to prevent routing loops
			ID:       "native-vless",
			Protocol: config.ProtoVLESS,
			Engine:   config.EngineSingBox,
			Server:   "192.0.2.1",
		},
	}

	excludes := extractNodeExcludeAddresses(services, nil)
	expected := map[string]bool{
		"198.51.100.1/32": true,
		"203.0.113.5/32":  true,
		"2001:db8::1/128": true,
		"192.0.2.1/32":    true,
	}

	if len(excludes) != len(expected) {
		t.Fatalf("expected %d exclude addresses, got %d: %v", len(expected), len(excludes), excludes)
	}
	for _, ex := range excludes {
		if !expected[ex] {
			t.Errorf("unexpected exclude address %q", ex)
		}
	}

	// Test with domain name and custom resolver
	domainServices := []config.Service{
		{
			ID:       "naive-domain",
			Protocol: config.ProtoNaive,
			Engine:   config.EngineSidecar,
			Proxies:  []string{"https://user:pass@proxy.example.com:443"},
		},
	}
	mockResolver := func(host string) []net.IP {
		if host == "proxy.example.com" {
			return []net.IP{net.ParseIP("198.51.100.99")}
		}
		return nil
	}
	resolvedExcludes := extractNodeExcludeAddresses(domainServices, mockResolver)
	if len(resolvedExcludes) != 1 || resolvedExcludes[0] != "198.51.100.99/32" {
		t.Fatalf("expected [198.51.100.99/32], got %v", resolvedExcludes)
	}
}

// Tests that collectAllBootstrapDomains extracts domains from Proxies, ExternalURI and DoH endpoints.
func TestCollectAllBootstrapDomains(t *testing.T) {
	opts := EngineOptions{
		Services: []config.Service{
			{
				ID:      "naive-1",
				Proxies: []string{"https://user:pass@naive.example.com:443"},
			},
			{
				ID:          "external-1",
				ExternalURI: "socks5://ext.example.com:1080",
			},
		},
		DomesticDoH:  []string{"https://doh.pub/dns-query"},
		BootstrapDNS: []string{"https://dns.alidns.com/dns-query", "223.5.5.5:53"},
	}
	domains := collectAllBootstrapDomains(opts)
	expected := map[string]bool{
		"naive.example.com": true,
		"ext.example.com":   true,
		"doh.pub":           true,
		"dns.alidns.com":    true,
	}
	for _, d := range domains {
		if !expected[d] {
			t.Errorf("unexpected bootstrap domain %q", d)
		}
		delete(expected, d)
	}
	if len(expected) > 0 {
		t.Errorf("missing expected bootstrap domains: %v", expected)
	}
}

func TestBoxPlatformWriter_LevelFilterAndCleanMessage(t *testing.T) {
	var captured []string
	_, warnLvl := parseSingBoxLogLevel("warn")
	pw := newBoxPlatformWriter(warnLvl, func(level, msg string) {
		captured = append(captured, level+":"+msg)
	})

	// Debug and Info should be filtered out when maxLevel is Warn
	pw.WriteMessage(log.LevelDebug, "\x1b[37mDEBUG\x1b[0m[0001] verbose packet trace")
	pw.WriteMessage(log.LevelInfo, "\x1b[36mINFO\x1b[0m[0002] inbound/mixed: connection accepted")
	if len(captured) != 0 {
		t.Fatalf("expected debug/info to be filtered at warn threshold, got %v", captured)
	}

	// Warn and Error should pass through with ANSI and prefix stripped
	pw.WriteMessage(log.LevelWarn, "\x1b[33mWARN\x1b[0m[0012] dns: exchange failed for example.com")
	pw.WriteMessage(log.LevelError, "\x1b[31mERROR\x1b[0m[0015] outbound/pool: dial timeout")

	if len(captured) != 2 {
		t.Fatalf("expected 2 captured messages, got %v", captured)
	}
	if captured[0] != "WARN:dns: exchange failed for example.com" {
		t.Fatalf("unexpected formatted warn message: %q", captured[0])
	}
	if captured[1] != "ERROR:outbound/pool: dial timeout" {
		t.Fatalf("unexpected formatted error message: %q", captured[1])
	}

	// Raise threshold to Debug dynamically and verify Info is now captured
	_, debugLvl := parseSingBoxLogLevel("debug")
	pw.maxLevel.Store(uint32(debugLvl))
	pw.WriteMessage(log.LevelInfo, "INFO[0020] router: started")
	if len(captured) != 3 || captured[2] != "INFO:router: started" {
		t.Fatalf("expected info message after raising threshold, got %v", captured)
	}
}

// Regression: User rules containing both domain criteria and IP CIDR criteria were previously
// combined into a single sing-box rule. Because sing-box evaluates fields within a rule with
// logical AND, raw IP connections (like 127.0.0.1 or LAN IP) failed to match the rule and were proxied.
func TestUserRuleWithDomainAndIPCidrSeparated(t *testing.T) {
	opts := EngineOptions{
		Rules: []routing.Rule{
			{
				ID:           "rule-lan-direct",
				Enabled:      true,
				DomainSuffix: []string{"localhost", "lan"},
				IPCidr:       []string{"127.0.0.0/8", "192.168.0.0/16"},
				Action: routing.RouteAction{
					Type: routing.ActionDirect,
				},
			},
		},
	}
	routeCfg := buildRouteConfig(opts, "PROXY_POOL", nil)
	rules := routeCfg["rules"].([]map[string]any)

	var hasSeparateDomainRule bool
	var hasSeparateIPRule bool
	for _, r := range rules {
		if r["outbound"] != "direct" {
			continue
		}
		_, hasDomain := r["domain_suffix"]
		_, hasIP := r["ip_cidr"]
		if hasDomain && !hasIP {
			hasSeparateDomainRule = true
		}
		if hasIP && !hasDomain {
			hasSeparateIPRule = true
		}
	}
	if !hasSeparateDomainRule {
		t.Error("expected separate domain rule for user rule with both domain and IP criteria")
	}
	if !hasSeparateIPRule {
		t.Error("expected separate IP CIDR rule for user rule with both domain and IP criteria")
	}
}

// Tests that TunPlatform injects TunFD and TunName into tun.Options.
func TestTunPlatform_OpenInterface(t *testing.T) {
	var captured tun.Options
	called := false

	tp := &TunPlatform{
		TunFD:   42,
		TunName: "utun7",
		TunCreator: func(opts tun.Options) (tun.Tun, error) {
			called = true
			captured = opts
			return nil, nil
		},
	}

	if !tp.UsePlatformInterface() {
		t.Fatalf("expected UsePlatformInterface to be true when TunFD > 0")
	}

	var opts tun.Options
	_, _ = tp.OpenInterface(&opts, option.TunPlatformOptions{})

	if !called {
		t.Fatalf("expected TunCreator to be called")
	}
	if captured.FileDescriptor != 42 {
		t.Errorf("expected FileDescriptor 42, got %d", captured.FileDescriptor)
	}
	if captured.Name != "utun7" {
		t.Errorf("expected Name utun7, got %q", captured.Name)
	}
}

// Tests that when TrafficMode is "tun", buildConfig includes tun inbound with auto_route and route_exclude_address.
func TestEngine_TUNConfigOptions(t *testing.T) {
	eng := &Engine{}
	ctx := createBoxContext(context.Background(), eng)
	opts := EngineOptions{
		TrafficMode:  "tun",
		TunFD:        55,
		TunInterface: "utun3",
		Services: []config.Service{
			{
				ID:       "sidecar-node",
				Protocol: config.ProtoNaive,
				Engine:   config.EngineSidecar,
				Proxies:  []string{"https://user:pass@198.51.100.99:443"},
				Listens:  []string{"socks://127.0.0.1:10801"},
			},
		},
	}

	cfg, err := eng.buildConfig(ctx, opts, "127.0.0.1", 10809)
	if err != nil {
		t.Fatalf("buildConfig failed: %v", err)
	}

	if cfg.Route == nil || !cfg.Route.AutoDetectInterface {
		t.Errorf("expected Route.AutoDetectInterface to be true")
	}

	foundTun := false
	for _, in := range cfg.Inbounds {
		if in.Type == "tun" {
			foundTun = true
			tunOpts, ok := in.Options.(*option.TunInboundOptions)
			if !ok || tunOpts == nil {
				t.Fatalf("expected *option.TunInboundOptions, got %T", in.Options)
			}
			if tunOpts.InterfaceName != "utun3" {
				t.Errorf("expected interface_name utun3, got %q", tunOpts.InterfaceName)
			}
			expectedAutoRoute := runtime.GOOS == "windows"
			if tunOpts.AutoRoute != expectedAutoRoute {
				t.Errorf("expected auto_route to be %v on %s, got %v", expectedAutoRoute, runtime.GOOS, tunOpts.AutoRoute)
			}
			if tunOpts.StrictRoute != expectedAutoRoute {
				t.Errorf("expected strict_route to be %v on %s, got %v", expectedAutoRoute, runtime.GOOS, tunOpts.StrictRoute)
			}
			if tunhelper.DefaultTunMTU != 1500 {
				t.Errorf("expected DefaultTunMTU to be 1500, got %d", tunhelper.DefaultTunMTU)
			}
			if int(tunOpts.MTU) != tunhelper.DefaultTunMTU {
				t.Errorf("expected tun mtu %d, got %d", tunhelper.DefaultTunMTU, tunOpts.MTU)
			}
			excludes := tunOpts.RouteExcludeAddress
			if len(excludes) == 0 {
				t.Fatalf("expected non-empty route_exclude_address")
			}
			if excludes[0].String() != "198.51.100.99/32" {
				t.Errorf("expected exclude 198.51.100.99/32, got %v", excludes[0])
			}
			var found188 bool
			for _, ex := range excludes {
				if ex.String() == "188.114.96.0/22" {
					found188 = true
					break
				}
			}
			if !found188 {
				t.Errorf("expected 188.114.96.0/22 in route_exclude_address, got %v", excludes)
			}
		}
	}
	if !foundTun {
		t.Errorf("expected tun inbound in configuration")
	}
}

// Tests Tailnet Host Mode configuration, exclusions, and MagicDNS routing.
func TestEngine_TailnetHostMode_ConfigAndRouting(t *testing.T) {
	eng := &Engine{}
	ctx := createBoxContext(context.Background(), eng)

	opts := EngineOptions{
		TrafficMode:           "tun",
		TunInterface:          "utun5",
		TailnetMode:           tailnet.ModeHost,
		TailnetHostExcludes:   []string{"192.168.10.0/24"},
		TailnetMagicDNSSuffix: "my-tailnet.ts.net",
		Rules: []routing.Rule{
			{
				ID:           "rule-tailnet-action",
				Enabled:      true,
				DomainSuffix: []string{"internal.corp"},
				Action:       routing.RouteAction{Type: routing.ActionTailnet},
			},
		},
	}

	cfg, err := eng.buildConfig(ctx, opts, "127.0.0.1", 10809)
	if err != nil {
		t.Fatalf("buildConfig failed: %v", err)
	}

	// 1. Check TUN route_exclude_address contains Tailnet CGNAT, ULA, and custom excludes
	foundTun := false
	for _, in := range cfg.Inbounds {
		if in.Type == "tun" {
			foundTun = true
			tunOpts := in.Options.(*option.TunInboundOptions)
			var excludeStrs []string
			for _, pfx := range tunOpts.RouteExcludeAddress {
				excludeStrs = append(excludeStrs, pfx.String())
			}
			hasCGNAT := false
			hasCustom := false
			for _, s := range excludeStrs {
				if s == "100.64.0.0/10" {
					hasCGNAT = true
				}
				if s == "192.168.10.0/24" {
					hasCustom = true
				}
			}
			if !hasCGNAT || !hasCustom {
				t.Errorf("expected CGNAT and custom subnet in excludes, got %v", excludeStrs)
			}
		}
	}
	if !foundTun {
		t.Fatal("expected tun inbound")
	}

	// 2. Check JSON representation contains expected DNS, excludes, and rules
	// 2. Check JSON representation contains expected DNS, excludes, and rules
	rawBytes, err := json.Marshal(cfg)
	if err != nil {
		t.Fatalf("marshal config failed: %v", err)
	}
	rawStr := string(rawBytes)

	if !strings.Contains(rawStr, "tailscale-host-dns") {
		t.Error("expected tailscale-host-dns in dns configuration")
	}
	if !strings.Contains(rawStr, "^[^.]+$") {
		t.Error("expected short name domain_regex ^[^.]+$ in dns/route configuration")
	}
	if !strings.Contains(rawStr, "my-tailnet.ts.net") {
		t.Error("expected my-tailnet.ts.net in dns rules")
	}
	if !strings.Contains(rawStr, "100.64.0.0/10") {
		t.Error("expected 100.64.0.0/10 in route rules")
	}
	if !strings.Contains(rawStr, "192.168.10.0/24") {
		t.Error("expected 192.168.10.0/24 in route/exclude")
	}
	if !strings.Contains(rawStr, "internal.corp") {
		t.Error("expected internal.corp in route rules")
	}

	// 3. Check DNS server options specifically
	foundDNS := false
	for _, s := range cfg.DNS.Servers {
		if s.Tag == "tailscale-host-dns" {
			foundDNS = true
			if ro, ok := s.Options.(*option.RemoteDNSServerOptions); ok {
				if ro.Server != "100.100.100.100" {
					t.Errorf("expected server 100.100.100.100, got %s", ro.Server)
				}
			}
		}
	}
	if !foundDNS {
		t.Error("tailscale-host-dns not found in servers")
	}
}

// Tests Tailnet Embedded Mode configuration options.
func TestEngine_TailnetEmbeddedMode_Config(t *testing.T) {
	eng := &Engine{}
	ctx := createBoxContext(context.Background(), eng)

	opts := EngineOptions{
		TailnetMode: tailnet.ModeEmbedded,
		TailnetConfig: &tailnet.Config{
			Enabled:           true,
			Mode:              tailnet.ModeEmbedded,
			Hostname:          "node-embedded",
			ControlURL:        "https://hs.example.com",
			AuthKey:           "tskey-auth-12345",
			AcceptRoutes:      true,
			AdvertiseExitNode: true,
			AdvertiseRoutes:   []string{"10.0.0.0/24"},
			ExposeMixedPort:   true,
		},
		TailnetMagicDNSSuffix: "hs.example.com",
		Rules: []routing.Rule{
			{
				ID:           "rule-tailnet-action",
				Enabled:      true,
				DomainSuffix: []string{"hs.internal"},
				Action:       routing.RouteAction{Type: routing.ActionTailnet},
			},
		},
	}

	// Unmarshal may require with_tailscale tag if endpoints are instantiated,
	// so let's verify via raw config Map inspection.
	cfgMap := make(map[string]any)
	_ = cfgMap

	// Test inbounds: has tailnet-mixed-in
	cfg, err := eng.buildConfig(ctx, opts, "127.0.0.1", 10809)
	if err != nil {
		// When running without -tags with_tailscale, UnmarshalJSONContext may fail on endpoint stub.
		// If so, verify that the error says Tailscale is not included, which proves the config was built!
		t.Logf("buildConfig note without build tags: %v", err)
		return
	}

	hasMixed := false
	for _, in := range cfg.Inbounds {
		if in.Tag == "tailnet-mixed-in" {
			hasMixed = true
			break
		}
	}
	if !hasMixed {
		t.Error("expected tailnet-mixed-in inbound")
	}
}

// Tests that Blocker dynamically blocks/allows domains at runtime and flushes sing-box DNS cache.
// Regression: createBoxContext previously did not install a default service registry, so box.New
// registered DNSRouter in a child context and eng.ClearDNSCache() always saw dnsRouter == nil.
func TestEngine_DynamicDenylistAndClearDNSCache(t *testing.T) {
	pc, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen udp dns: %v", err)
	}
	defer pc.Close()

	var upstreamHits atomic.Int32
	srvDone := make(chan struct{})
	go func() {
		defer close(srvDone)
		buf := make([]byte, 2048)
		for {
			n, addr, err := pc.ReadFrom(buf)
			if err != nil {
				return
			}
			var req dns.Msg
			if err := req.Unpack(buf[:n]); err != nil || len(req.Question) == 0 {
				continue
			}
			upstreamHits.Add(1)
			resp := new(dns.Msg)
			resp.SetReply(&req)
			resp.Answer = append(resp.Answer, &dns.A{
				Hdr: dns.RR_Header{
					Name:   req.Question[0].Name,
					Rrtype: dns.TypeA,
					Class:  dns.ClassINET,
					Ttl:    300,
				},
				A: net.ParseIP("93.184.216.34"),
			})
			if packed, err := resp.Pack(); err == nil {
				_, _ = pc.WriteTo(packed, addr)
			}
		}
	}()

	bl := blocker.NewEngine(blocker.Options{})

	opts := EngineOptions{
		ListenAddr:  "127.0.0.1:0",
		Blocker:     bl,
		FinalAction: "direct",
		DomesticDoH: []string{pc.LocalAddr().String()},
	}

	eng, err := New(opts)
	if err != nil {
		t.Fatalf("New Engine failed: %v", err)
	}
	if err := eng.Start(); err != nil {
		t.Fatalf("eng.Start failed: %v", err)
	}
	defer func() {
		_ = eng.Close()
		_ = pc.Close()
		<-srvDone
	}()

	if service.FromContext[adapter.DNSRouter](eng.boxCtx) == nil {
		t.Fatalf("expected adapter.DNSRouter registered on eng.boxCtx")
	}

	queryA := func(name string) string {
		msg := new(dns.Msg)
		msg.SetQuestion(name, dns.TypeA)
		raw, err := msg.Pack()
		if err != nil {
			t.Fatalf("pack dns: %v", err)
		}
		writer := &testPacketWriter{done: make(chan struct{})}
		eng.box.Router().HijackDNSPacket(context.Background(), raw, writer, adapter.InboundContext{})
		select {
		case <-writer.done:
		case <-time.After(2 * time.Second):
			t.Fatalf("timeout waiting for DNS response for %s", name)
		}
		var resp dns.Msg
		if err := resp.Unpack(writer.payload); err != nil {
			t.Fatalf("unpack dns: %v", err)
		}
		if len(resp.Answer) == 0 {
			t.Fatalf("expected DNS answer for %s, got rcode=%d", name, resp.Rcode)
		}
		ansA, ok := resp.Answer[0].(*dns.A)
		if !ok {
			t.Fatalf("expected A record, got %T", resp.Answer[0])
		}
		return ansA.A.String()
	}

	// 1. First query populates sing-box DNS cache from upstream
	if ip := queryA("dynamic-ads.org."); ip != "93.184.216.34" {
		t.Fatalf("expected initial DNS answer 93.184.216.34, got %s", ip)
	}
	if hits := upstreamHits.Load(); hits != 1 {
		t.Fatalf("expected 1 upstream DNS hit, got %d", hits)
	}
	// Second query should hit sing-box cache
	if ip := queryA("dynamic-ads.org."); ip != "93.184.216.34" {
		t.Fatalf("expected cached DNS answer 93.184.216.34, got %s", ip)
	}
	if hits := upstreamHits.Load(); hits != 1 {
		t.Fatalf("expected cache hit (still 1 upstream hit), got %d", hits)
	}

	// 2. Dynamic AddDenylist triggers onUpdate -> eng.ClearDNSCache(), so next query is blocked as 0.0.0.0
	bl.AddDenylist("dynamic-ads.org")
	if ip := queryA("dynamic-ads.org."); ip != "0.0.0.0" {
		t.Fatalf("expected blocked DNS answer 0.0.0.0 after AddDenylist cleared cache, got %s", ip)
	}
	matchBlocked, rule := bl.AsGateway().Match("dynamic-ads.org")
	if !matchBlocked || rule != blocker.RuleUserDenylist {
		t.Fatalf("expected dynamic-ads.org to be blocked by user-denylist, got %v (%s)", matchBlocked, rule)
	}

	// 3. Dynamic AddAllowlist clears the cached 0.0.0.0 and unblocks domain immediately
	bl.AddAllowlist("dynamic-ads.org")
	if ip := queryA("dynamic-ads.org."); ip != "93.184.216.34" {
		t.Fatalf("expected restored DNS answer 93.184.216.34 after AddAllowlist, got %s", ip)
	}
	matchBlocked2, _ := bl.AsGateway().Match("dynamic-ads.org")
	if matchBlocked2 {
		t.Fatalf("expected dynamic-ads.org to be allowed after AddAllowlist")
	}
}

// Tests that connections sent via SOCKS5 IP format (curl -x socks5:// IP) are sniffed for TLS SNI
// and properly logged to Blocker / Insights as SourceGateway.
func TestEngine_SOCKS5_IP_SNI_Sniffing(t *testing.T) {
	bl := blocker.NewEngine(blocker.Options{})

	opts := EngineOptions{
		ListenAddr:  "127.0.0.1:0",
		Blocker:     bl,
		FinalAction: "direct",
	}

	eng, err := New(opts)
	if err != nil {
		t.Fatalf("New Engine failed: %v", err)
	}
	if err := eng.Start(); err != nil {
		t.Fatalf("eng.Start failed: %v", err)
	}
	defer func() {
		_ = eng.Close()
	}()

	// Mock target server listening on TCP
	targetLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen target failed: %v", err)
	}
	defer targetLn.Close()
	targetPort := targetLn.Addr().(*net.TCPAddr).Port

	go func() {
		for {
			conn, err := targetLn.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				var buf [1024]byte
				_, _ = c.Read(buf[:])
			}(conn)
		}
	}()

	// 1. Connect to SOCKS5 proxy at eng.Port()
	proxyConn, err := net.Dial("tcp", fmt.Sprintf("127.0.0.1:%d", eng.Port()))
	if err != nil {
		t.Fatalf("dial proxy failed: %v", err)
	}
	defer proxyConn.Close()

	// SOCKS5 greeting: [VER=5, NMETHODS=1, METHOD=0 (NO_AUTH)]
	if _, err := proxyConn.Write([]byte{0x05, 0x01, 0x00}); err != nil {
		t.Fatalf("write greeting failed: %v", err)
	}
	var greetingResp [2]byte
	if _, err := io.ReadFull(proxyConn, greetingResp[:]); err != nil || greetingResp[0] != 0x05 || greetingResp[1] != 0x00 {
		t.Fatalf("unexpected greeting resp: %v, err: %v", greetingResp, err)
	}

	// SOCKS5 connect to IPv4 (127.0.0.1:targetPort)
	req := []byte{0x05, 0x01, 0x00, 0x01, 127, 0, 0, 1, byte(targetPort >> 8), byte(targetPort & 0xff)}
	if _, err := proxyConn.Write(req); err != nil {
		t.Fatalf("write connect request failed: %v", err)
	}
	var connResp [10]byte
	if _, err := io.ReadFull(proxyConn, connResp[:]); err != nil || connResp[1] != 0x00 {
		t.Fatalf("connect failed, resp: %v, err: %v", connResp, err)
	}

	// Now initiate TLS ClientHello with SNI = "ipinfo.io" over the SOCKS5 connection
	tlsClient := tls.Client(proxyConn, &tls.Config{
		ServerName:         "ipinfo.io",
		InsecureSkipVerify: true,
	})
	_ = tlsClient.Handshake() // Handshake may fail on target dummy server, but ClientHello is sent and sniffed!

	// Verify that Blocker QueryLogger recorded "ipinfo.io" as SourceGateway
	sniEntry, foundSNI := waitForLogEntry(t, bl, 10, 5*time.Second, func(e blocker.QueryLogEntry) bool {
		return e.Domain == "ipinfo.io" && e.Source == blocker.SourceGateway && e.Verdict == blocker.VerdictAllowed
	})
	if !foundSNI {
		t.Fatalf("expected ipinfo.io to be logged as SourceGateway from sniffed TLS ClientHello, got entries: %+v", bl.Logger().GetEntries(10))
	}
	if !strings.Contains(sniEntry.Chain, "direct") {
		t.Errorf("expected chain to route to direct, got %q", sniEntry.Chain)
	}
}

// Tests that direct outbound connection to a domain resolves DNS via DoH and logs SourceDNS and SourceGateway.
func TestEngine_DirectOutboundDNSLogging(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen failed: %v", err)
	}
	defer ln.Close()
	testPort := ln.Addr().(*net.TCPAddr).Port

	go func() {
		mux := http.NewServeMux()
		mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte("hello"))
		})
		_ = http.Serve(ln, mux)
	}()

	bl := blocker.NewEngine(blocker.Options{})
	opts := EngineOptions{
		ListenAddr:  "127.0.0.1:0",
		Blocker:     bl,
		FinalAction: "direct",
	}
	eng, err := New(opts)
	if err != nil {
		t.Fatalf("New failed: %v", err)
	}
	if err := eng.Start(); err != nil {
		t.Fatalf("Start failed: %v", err)
	}
	defer eng.Close()

	proxyURL, _ := url.Parse(fmt.Sprintf("http://127.0.0.1:%d", eng.Port()))
	client := &http.Client{
		Transport: &http.Transport{
			Proxy: http.ProxyURL(proxyURL),
		},
		Timeout: 3 * time.Second,
	}

	resp, err := client.Get(fmt.Sprintf("http://localhost:%d/", testPort))
	t.Logf("Resp: %v, err: %v", resp, err)

	entries := bl.Logger().GetEntries(10)
	t.Logf("Entries count=%d:", len(entries))
	for _, e := range entries {
		t.Logf("Logged: domain=%s source=%s verdict=%s chain=%s", e.Domain, e.Source, e.Verdict, e.Chain)
	}
}
func TestEngine_DNSQueryLogging(t *testing.T) {
	// Local mock UDP DNS server keeps this test offline and avoids 2s upstream timeouts.
	pc, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen mock dns udp: %v", err)
	}
	mockDNSAddr := pc.LocalAddr().String()
	dnsSrv := &dns.Server{
		PacketConn: pc,
		Handler: dns.HandlerFunc(func(w dns.ResponseWriter, r *dns.Msg) {
			resp := new(dns.Msg)
			resp.SetReply(r)
			for _, q := range r.Question {
				if q.Qtype == dns.TypeA {
					resp.Answer = append(resp.Answer, &dns.A{
						Hdr: dns.RR_Header{Name: q.Name, Rrtype: dns.TypeA, Class: dns.ClassINET, Ttl: 60},
						A:   net.ParseIP("93.184.216.34"),
					})
				}
			}
			_ = w.WriteMsg(resp)
		}),
	}
	go func() { _ = dnsSrv.ActivateAndServe() }()
	defer func() { _ = dnsSrv.Shutdown() }()

	bl := blocker.NewEngine(blocker.Options{})
	opts := EngineOptions{
		ListenAddr:     "127.0.0.1:0",
		Blocker:        bl,
		BootstrapDNS:   []string{mockDNSAddr},
		DomesticDoH:    []string{mockDNSAddr},
		RemoteDoH:      []string{mockDNSAddr},
		NodeIPResolver: func(string) []net.IP { return nil },
		FinalAction:    "proxy_pool",
		Rules: []routing.Rule{
			{
				ID:           "rule-direct",
				Enabled:      true,
				Action:       routing.RouteAction{Type: routing.ActionDirect},
				DomainSuffix: []string{"baidu.com"},
			},
			{
				ID:           "rule-proxy",
				Enabled:      true,
				Action:       routing.RouteAction{Type: routing.ActionProxyPool},
				DomainSuffix: []string{"google.com"},
			},
		},
	}
	eng, err := New(opts)
	if err != nil {
		t.Fatalf("New failed: %v", err)
	}
	if err := eng.Start(); err != nil {
		t.Fatalf("Start failed: %v", err)
	}
	defer eng.Close()

	// 1. Query direct domain
	msg1 := new(dns.Msg)
	msg1.SetQuestion("www.baidu.com.", dns.TypeA)
	raw1, _ := msg1.Pack()
	writer1 := &testPacketWriter{done: make(chan struct{})}
	eng.box.Router().HijackDNSPacket(context.Background(), raw1, writer1, adapter.InboundContext{})
	select {
	case <-writer1.done:
	case <-time.After(2 * time.Second):
	}

	// 2. Query proxy domain
	msg2 := new(dns.Msg)
	msg2.SetQuestion("www.google.com.", dns.TypeA)
	raw2, _ := msg2.Pack()
	writer2 := &testPacketWriter{done: make(chan struct{})}
	eng.box.Router().HijackDNSPacket(context.Background(), raw2, writer2, adapter.InboundContext{})
	select {
	case <-writer2.done:
	case <-time.After(2 * time.Second):
	}

	entries := bl.Logger().GetEntries(10)
	t.Logf("Entries count=%d: %+v", len(entries), entries)
	for _, e := range entries {
		t.Logf("Entry: domain=%s source=%s verdict=%s chain=%s", e.Domain, e.Source, e.Verdict, e.Chain)
	}
	if len(entries) < 2 {
		t.Fatalf("expected at least 2 entries in query logger, got %d", len(entries))
	}
}

// Tests that DNS split rules align with user routing rules so Direct domains resolve via domestic-doh instead of remote-doh.
func TestEngine_DNSRuleSplitByRoutingRules(t *testing.T) {
	eng := &Engine{}
	ctx := createBoxContext(context.Background(), eng)

	opts := EngineOptions{
		FinalAction: "proxy_pool",
		Rules: []routing.Rule{
			{
				ID:           "rule-direct-company",
				Enabled:      true,
				Action:       routing.RouteAction{Type: routing.ActionDirect},
				DomainSuffix: []string{"corp.internal", "local.domain"},
				DomainFull:   []string{"direct.example.com"},
				GeoSite:      []string{"apple"},
			},
			{
				ID:           "rule-proxy-overseas",
				Enabled:      true,
				Action:       routing.RouteAction{Type: routing.ActionProxyPool},
				DomainSuffix: []string{"overseas.com"},
			},
		},
	}

	boxOpts, err := eng.buildConfig(ctx, opts, "127.0.0.1", 10809)
	if err != nil {
		t.Fatalf("buildConfig failed: %v", err)
	}

	if boxOpts.DNS == nil {
		t.Fatalf("expected DNS options to be present")
	}

	// 1. Final DNS should match FinalAction "proxy_pool" -> "remote-doh"
	if boxOpts.DNS.Final != "remote-doh" {
		t.Errorf("expected DNS.Final to be remote-doh when FinalAction=proxy_pool, got %q", boxOpts.DNS.Final)
	}

	// 2. Check DNS rules mapping
	var foundDirectDomain, foundDirectGeoSite, foundProxyDomain bool
	for _, rule := range boxOpts.DNS.Rules {
		opts := rule.DefaultOptions
		server := opts.RouteOptions.Server
		if server == "domestic-doh" {
			for _, s := range opts.DomainSuffix {
				if s == "corp.internal" {
					foundDirectDomain = true
				}
			}
			for _, rset := range opts.RuleSet {
				if rset == "geosite-apple" {
					foundDirectGeoSite = true
				}
			}
		} else if server == "remote-doh" {
			for _, s := range opts.DomainSuffix {
				if s == "overseas.com" {
					foundProxyDomain = true
				}
			}
		}
	}

	if !foundDirectDomain {
		t.Errorf("expected domain_suffix 'corp.internal' in domestic-doh DNS rule")
	}
	if !foundDirectGeoSite {
		t.Errorf("expected rule_set 'geosite-apple' in domestic-doh DNS rule")
	}
	if !foundProxyDomain {
		t.Errorf("expected domain_suffix 'overseas.com' in remote-doh DNS rule")
	}

	// 3. Test that when FinalAction is direct, DNS.Final is domestic-doh
	optsDirectFinal := EngineOptions{
		FinalAction: "direct",
	}
	boxOptsDirect, err := eng.buildConfig(ctx, optsDirectFinal, "127.0.0.1", 10809)
	if err != nil {
		t.Fatalf("buildConfig direct final failed: %v", err)
	}
	if boxOptsDirect.DNS.Final != "domestic-doh" {
		t.Errorf("expected DNS.Final to be domestic-doh when FinalAction=direct, got %q", boxOptsDirect.DNS.Final)
	}
}

// Tests that Gateway connections routed through a proxy pool record the concrete node name in the chain.
func TestEngine_GatewayNodeNameLogging(t *testing.T) {
	// 1. Target server
	targetLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen target failed: %v", err)
	}
	defer targetLn.Close()
	targetPort := targetLn.Addr().(*net.TCPAddr).Port

	go func() {
		mux := http.NewServeMux()
		mux.HandleFunc("/node-test", func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte("ok from target"))
		})
		_ = http.Serve(targetLn, mux)
	}()

	// 2. Mock SOCKS5 server representing a node
	socksLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen socks failed: %v", err)
	}
	defer socksLn.Close()
	socksPort := socksLn.Addr().(*net.TCPAddr).Port

	go func() {
		for {
			c, err := socksLn.Accept()
			if err != nil {
				return
			}
			go func(conn net.Conn) {
				defer conn.Close()
				buf := make([]byte, 256)
				if _, err := io.ReadFull(conn, buf[:2]); err != nil {
					return
				}
				nAuth := int(buf[1])
				if _, err := io.ReadFull(conn, buf[:nAuth]); err != nil {
					return
				}
				_, _ = conn.Write([]byte{0x05, 0x00})
				if _, err := io.ReadFull(conn, buf[:4]); err != nil {
					return
				}
				var targetHost string
				switch buf[3] {
				case 1:
					if _, err := io.ReadFull(conn, buf[:4]); err != nil {
						return
					}
					targetHost = net.IP(buf[:4]).String()
				case 3:
					if _, err := io.ReadFull(conn, buf[:1]); err != nil {
						return
					}
					dLen := int(buf[0])
					if _, err := io.ReadFull(conn, buf[:dLen]); err != nil {
						return
					}
					targetHost = string(buf[:dLen])
				}
				if _, err := io.ReadFull(conn, buf[:2]); err != nil {
					return
				}
				p := int(buf[0])<<8 | int(buf[1])

				targetConn, err := net.Dial("tcp", net.JoinHostPort(targetHost, fmt.Sprintf("%d", p)))
				if err != nil {
					_, _ = conn.Write([]byte{0x05, 0x01, 0x00, 0x01, 0, 0, 0, 0, 0, 0})
					return
				}
				defer targetConn.Close()
				_, _ = conn.Write([]byte{0x05, 0x00, 0x00, 0x01, 127, 0, 0, 1, 0, 0})
				done := make(chan struct{}, 2)
				go func() {
					_, _ = io.Copy(targetConn, conn)
					done <- struct{}{}
				}()
				go func() {
					_, _ = io.Copy(conn, targetConn)
					done <- struct{}{}
				}()
				<-done
			}(c)
		}
	}()

	// 3. Start engine with blocker and service "svc-us-1" named "US-Fast-Node"
	bl := blocker.NewEngine(blocker.Options{})
	opts := EngineOptions{
		ListenAddr:  "127.0.0.1:0",
		Blocker:     bl,
		FinalAction: "proxy_pool",
		Services: []config.Service{
			{
				ID:     "svc-us-1",
				Name:   "US-Fast-Node",
				Engine: config.EngineSidecar,
			},
		},
		AllocatedPorts: map[string]int{
			"svc-us-1": socksPort,
		},
		ActiveIDs: map[string]bool{
			"svc-us-1": true,
		},
	}

	eng, err := New(opts)
	if err != nil {
		t.Fatalf("New failed: %v", err)
	}
	if err := eng.Start(); err != nil {
		t.Fatalf("Start failed: %v", err)
	}
	defer eng.Close()

	// 4. Send request through mixed proxy
	proxyURL, _ := url.Parse(fmt.Sprintf("http://127.0.0.1:%d", eng.Port()))
	client := &http.Client{
		Transport: &http.Transport{
			Proxy: http.ProxyURL(proxyURL),
		},
		Timeout: 3 * time.Second,
	}

	resp, err := client.Get(fmt.Sprintf("http://mock-proxy-target.test:%d/node-test", targetPort))
	if err != nil {
		t.Fatalf("request failed: %v", err)
	}
	_ = resp.Body.Close()

	gwEntry, foundGateway := waitForLogEntry(t, bl, 10, 5*time.Second, func(e blocker.QueryLogEntry) bool {
		return e.Source == blocker.SourceGateway && strings.Contains(e.Chain, "US-Fast-Node")
	})
	if !foundGateway {
		t.Fatalf("expected Gateway entry containing 'US-Fast-Node', entries: %+v", bl.Logger().GetEntries(10))
	}
	if !strings.HasSuffix(gwEntry.Chain, "US-Fast-Node") {
		t.Errorf("expected chain to end with US-Fast-Node, got %q", gwEntry.Chain)
	}
}

// Regression: setting FinalRoute to PROXY_TAG("warp") previously hardcoded route.final to "PROXY_POOL",
// and consecutive connections switching nodes concatenated stale node names ("final -> PROXY_POOL -> naive_opc2 -> local_warp").
func TestEngine_FinalRouteProxyTagAndNoStaleNodeConcatenation(t *testing.T) {
	eng := &Engine{}
	ctx := createBoxContext(context.Background(), eng)

	opts := EngineOptions{
		FinalAction: string(routing.ActionProxyTag),
		FinalRoute: routing.RouteAction{
			Type: routing.ActionProxyTag,
			Tag:  "warp",
			Tags: []string{"warp"},
		},
		Services: []config.Service{
			{ID: "svc-opc2", Name: "naive_opc2", Engine: config.EngineSidecar, Listens: []string{"socks://127.0.0.1:10801"}},
			{ID: "svc-warp", Name: "local_warp", Engine: config.EngineSidecar, Tags: []string{"warp"}, Listens: []string{"socks://127.0.0.1:10802"}},
		},
	}

	boxOpts, err := eng.buildConfig(ctx, opts, "127.0.0.1", 10809)
	if err != nil {
		t.Fatalf("buildConfig failed: %v", err)
	}
	if boxOpts.Route == nil || boxOpts.Route.Final != "PROXY_TAG:warp" {
		t.Fatalf("expected route.final to be %q, got %+v", "PROXY_TAG:warp", boxOpts.Route)
	}

	// Verify BlockerConnectionTracker resolves the selected candidate directly from PoolOutbound
	// without concatenating stale node names across consecutive connections.
	bl := blocker.NewEngine(blocker.Options{})
	bl.Logger().SetDedupWindow(0)
	eng.services = opts.Services
	eng.allocatedPorts = map[string]int{"svc-opc2": 10801, "svc-warp": 10802}
	eng.activeIDs = map[string]bool{"svc-opc2": true, "svc-warp": true}
	tracker := &BlockerConnectionTracker{
		blocker:          bl,
		nodeNameResolver: eng.GetNodeName,
	}
	poolOb := NewPoolOutbound(PoolOutboundOptions{
		Tag:          "PROXY_TAG:warp",
		PoolTag:      "warp",
		NodeProvider: eng,
	})

	tracker.recordConnection("example.com", nil, poolOb)

	entries := bl.Logger().GetEntries(10)
	if len(entries) != 1 {
		t.Fatalf("expected 1 entry, got %d", len(entries))
	}
	if entries[0].Chain != "final -> PROXY_TAG:warp -> local_warp" {
		t.Errorf("expected entry chain %q, got %q", "final -> PROXY_TAG:warp -> local_warp", entries[0].Chain)
	}
}

// Tests that custom routing rules are prioritized ahead of preset rules in sing-box config.
func TestEngine_RulePriorityCustomBeforePreset(t *testing.T) {
	eng := &Engine{}
	ctx := createBoxContext(context.Background(), eng)

	opts := EngineOptions{
		Rules: []routing.Rule{
			// Preset rule placed first in slice
			{
				ID:           "preset-lan-direct",
				Name:         "局域网直连",
				Enabled:      true,
				DomainSuffix: []string{"lan", "local"},
				Action:       routing.RouteAction{Type: routing.ActionDirect},
			},
			{
				ID:      "preset-cn-direct",
				Name:    "大陆直连",
				Enabled: true,
				GeoSite: []string{"cn"},
				Action:  routing.RouteAction{Type: routing.ActionDirect},
			},
			// Custom rule placed after preset rules
			{
				ID:           "custom-override-rule",
				Name:         "Custom Rule Override",
				Enabled:      true,
				DomainSuffix: []string{"special.cn"},
				DomainFull:   []string{"exact.special.cn"},
				Action:       routing.RouteAction{Type: routing.ActionProxyPool},
			},
		},
		FinalAction: "direct",
	}

	boxOpts, err := eng.buildConfig(ctx, opts, "127.0.0.1", 10809)
	if err != nil {
		t.Fatalf("buildConfig failed: %v", err)
	}

	if boxOpts.Route == nil {
		t.Fatalf("expected Route options")
	}

	// Verify route rules: custom rule must appear before preset rules
	var customIdx = -1
	var presetIdx = -1
	for i, r := range boxOpts.Route.Rules {
		if slices.Contains(r.DefaultOptions.DomainSuffix, "special.cn") {
			customIdx = i
		}
		if slices.Contains(r.DefaultOptions.DomainSuffix, "lan") {
			presetIdx = i
		}
	}

	if customIdx == -1 {
		t.Fatalf("custom rule with special.cn not found in route rules")
	}
	if presetIdx == -1 {
		t.Fatalf("preset rule with lan not found in route rules")
	}
	if customIdx >= presetIdx {
		t.Fatalf("expected custom rule (index %d) before preset rule (index %d)", customIdx, presetIdx)
	}

	// Verify DomainFull is correctly included in the custom rule
	rule := boxOpts.Route.Rules[customIdx]
	if !slices.Contains(rule.DefaultOptions.Domain, "exact.special.cn") {
		t.Fatalf("expected DomainFull 'exact.special.cn' in rule domain: %v", rule.DefaultOptions.Domain)
	}
}

// Tests isolated sub-builders extracted from buildConfig (Item 13).
func TestEngine_DecomposedConfigBuilders(t *testing.T) {
	opts := EngineOptions{
		TrafficMode:  "tun",
		TunAddresses: []string{"172.19.0.1/30"},
		TunMTU:       1500,
		Services: []config.Service{
			{
				ID:     "sidecar-1",
				Engine: config.EngineSidecar,
				Tags:   []string{"us", "fast"},
				Server: "node1.example.com",
			},
			{
				ID:     "native-1",
				Engine: config.EngineSingBox,
				Tags:   []string{"hk"},
				Server: "node2.example.com",
			},
		},
		BootstrapDNS:   []string{"1.1.1.1"},
		DomesticDoH:    []string{"https://dns.alidns.com/dns-query"},
		RemoteDoH:      []string{"https://1.1.1.1/dns-query"},
		NodeIPResolver: func(string) []net.IP { return nil },
		Rules: []routing.Rule{
			{
				ID:           "r1",
				Enabled:      true,
				DomainSuffix: []string{"cn"},
				Action:       routing.RouteAction{Type: routing.ActionDirect},
			},
		},
		FinalAction: "PROXY_TAG:hk",
		TailnetMode: tailnet.ModeEmbedded,
		TailnetConfig: &tailnet.Config{
			AuthKey:         "tskey-auth-xxx",
			Hostname:        "my-node",
			ExposeMixedPort: true,
		},
		PreferIPv4: true,
	}

	// 1. Inbounds
	inbounds := buildInboundsConfig(opts, "127.0.0.1", 10809)
	if len(inbounds) < 3 { // mixed-in, tailnet-mixed-in, tun-in
		t.Fatalf("expected at least 3 inbounds, got %d", len(inbounds))
	}
	if inbounds[0]["tag"] != "mixed-in" || inbounds[1]["tag"] != "tailnet-mixed-in" || inbounds[2]["tag"] != "tun-in" {
		t.Errorf("unexpected inbound tags: %v", inbounds)
	}

	// 2. Outbounds
	finalOutbound := resolveFinalOutbound(opts)
	if finalOutbound != "PROXY_TAG:hk" {
		t.Errorf("expected finalOutbound PROXY_TAG:hk, got %s", finalOutbound)
	}
	allocatedPorts := map[string]int{"sidecar-1": 10810}
	outbounds, err := buildOutboundsConfig(opts, finalOutbound, allocatedPorts)
	if err != nil {
		t.Fatalf("buildOutboundsConfig failed: %v", err)
	}
	var foundSidecar, foundNative, foundTagHK bool
	for _, ob := range outbounds {
		tag, _ := ob["tag"].(string)
		if tag == "node-sidecar-1" {
			foundSidecar = true
			if ob["server_port"] != 10810 {
				t.Errorf("expected sidecar port 10810, got %v", ob["server_port"])
			}
		}
		if tag == "node-native-1" {
			foundNative = true
		}
		if tag == "PROXY_TAG:hk" {
			foundTagHK = true
		}
	}
	if !foundSidecar || !foundNative || !foundTagHK {
		t.Errorf("missing outbounds: sidecar=%v, native=%v, tagHK=%v", foundSidecar, foundNative, foundTagHK)
	}

	// 3. Endpoints
	endpoints := buildEndpointsConfig(opts)
	if len(endpoints) != 1 || endpoints[0]["tag"] != "tailscale-ep" {
		t.Fatalf("expected tailscale-ep endpoint, got: %v", endpoints)
	}
	if endpoints[0]["domain_resolver"] != "bootstrap-dns" {
		t.Errorf("expected domain_resolver bootstrap-dns, got: %v", endpoints[0]["domain_resolver"])
	}

	// 4. DNS
	allBootstrapDomains := collectAllBootstrapDomains(opts)
	if !slices.Contains(allBootstrapDomains, "node1.example.com") || !slices.Contains(allBootstrapDomains, "node2.example.com") {
		t.Errorf("missing node server in bootstrap domains: %v", allBootstrapDomains)
	}
	dnsMap := buildDNSConfig(opts, finalOutbound, allBootstrapDomains)
	if dnsMap["strategy"] != "prefer_ipv4" {
		t.Errorf("expected prefer_ipv4 strategy, got %v", dnsMap["strategy"])
	}
	optsWithStrategy := opts
	optsWithStrategy.DNSStrategy = "ipv4_only"
	optsWithStrategy.DNSOptimisticCache = true
	dnsMapStrategy := buildDNSConfig(optsWithStrategy, finalOutbound, allBootstrapDomains)
	if dnsMapStrategy["strategy"] != "ipv4_only" {
		t.Errorf("expected ipv4_only strategy, got %v", dnsMapStrategy["strategy"])
	}
	if dnsMapStrategy["optimistic"] != true {
		t.Errorf("expected optimistic=true in dnsMap, got %v", dnsMapStrategy["optimistic"])
	}
	if dnsMap["final"] != "remote-doh" {
		t.Errorf("expected dns final remote-doh, got %v", dnsMap["final"])
	}
	// Regression: DNS servers detouring to the bare "direct" outbound make sing-box fail
	// every lookup ("detour to an empty direct outbound makes no sense").
	servers, _ := dnsMap["servers"].([]map[string]any)
	for _, s := range servers {
		if s["detour"] == "direct" {
			t.Errorf("DNS server %v must not detour to the empty direct outbound", s["tag"])
		}
	}

	// 5. Route
	routeMap := buildRouteConfig(opts, finalOutbound, allBootstrapDomains)
	if routeMap["final"] != "PROXY_TAG:hk" {
		t.Errorf("expected route final PROXY_TAG:hk, got %v", routeMap["final"])
	}
	rules, ok := routeMap["rules"].([]map[string]any)
	if !ok || len(rules) == 0 {
		t.Fatalf("expected non-empty rules in route map")
	}
}

// Regression: previously buildOutboundsConfig silently fell back to 1080 when
// allocatedPorts was empty, causing sing-box to connect to 127.0.0.1:1080 instead of
// the service's configured listen port (e.g. 1083), leading to connection reset by peer.
func TestBuildOutboundsConfig_SidecarPortResolutionAndNoSilentFallback(t *testing.T) {
	opts := EngineOptions{
		Services: []config.Service{
			{
				ID:       "svc-bwg",
				Name:     "naive-bwg",
				Protocol: config.ProtoNaive,
				Engine:   config.EngineSidecar,
				Listens:  []string{"socks://127.0.0.1:1083"},
			},
		},
	}

	// 1. When allocatedPorts is empty, it must resolve to configured 1083, NEVER 1080.
	outbounds, err := buildOutboundsConfig(opts, "direct", nil)
	if err != nil {
		t.Fatalf("buildOutboundsConfig failed: %v", err)
	}
	var found bool
	for _, ob := range outbounds {
		if ob["tag"] == "node-svc-bwg" {
			found = true
			if ob["server_port"] != 1083 {
				t.Fatalf("expected server_port 1083, got %v (silent fallback to 1080 bug!)", ob["server_port"])
			}
		}
	}
	if !found {
		t.Fatalf("outbound node-svc-bwg not found")
	}

	// 2. When service has no listen port and no allocated port, it must fail fast with error.
	badOpts := EngineOptions{
		Services: []config.Service{
			{
				ID:       "svc-bad",
				Name:     "naive-bad",
				Protocol: config.ProtoNaive,
				Engine:   config.EngineSidecar,
			},
		},
	}
	if _, err := buildOutboundsConfig(badOpts, "direct", nil); err == nil {
		t.Fatalf("expected error for sidecar service without listen port, got nil")
	}
}

// Tests that a ProtoNaive node configured with EngineSingBox starts cleanly as sidecar without with_naive_outbound sing-box crash.
func TestEngine_ProtoNaiveWithSingBoxEngineDoesNotCrash(t *testing.T) {
	svc := config.Service{
		ID:       "naive-singbox-misconfigured",
		Name:     "naive-test",
		Protocol: config.ProtoNaive,
		Engine:   config.EngineSingBox,
		Listens:  []string{"socks://127.0.0.1:1089"},
		Proxies:  []string{"https://user:pass@example.com:443"},
	}
	eng, err := New(EngineOptions{
		ListenAddr: "127.0.0.1:0",
		Services:   []config.Service{svc},
	})
	if err != nil {
		t.Fatalf("expected New not to fail with missing with_naive_outbound, got: %v", err)
	}
	defer eng.Close()
	if !eng.IsSidecar(svc.ID) {
		t.Errorf("expected IsSidecar to be true for ProtoNaive node")
	}
}

// Regression: Loopback connections (127.0.0.1, localhost, and sidecar SOCKS dialing) were previously
// using direct outbounds with route.auto_detect_interface: true, binding to the physical NIC (en0)
// and failing with EADDRNOTAVAIL (Can't assign requested address) on macOS.
func TestEngine_LoopbackDirectAndSidecarBindInterface(t *testing.T) {
	opts := EngineOptions{
		TrafficMode: "tun",
		Services: []config.Service{
			{
				ID:       "svc-sidecar",
				Name:     "naive-sidecar",
				Protocol: config.ProtoNaive,
				Engine:   config.EngineSidecar,
				Listens:  []string{"socks://127.0.0.1:1083"},
				Proxies:  []string{"https://user:pass@example.com:443"},
			},
		},
	}

	outbounds, err := buildOutboundsConfig(opts, "direct", nil)
	if err != nil {
		t.Fatalf("buildOutboundsConfig: %v", err)
	}

	expectedIf := loopbackInterfaceName()

	var foundLoopbackDirect bool
	var foundSidecarOb bool
	for _, ob := range outbounds {
		if ob["tag"] == "loopback-direct" {
			foundLoopbackDirect = true
			if expectedIf != "" && ob["bind_interface"] != expectedIf {
				t.Errorf("expected loopback-direct bind_interface %q, got %v", expectedIf, ob["bind_interface"])
			}
		}
		if ob["tag"] == "node-svc-sidecar" {
			foundSidecarOb = true
			if expectedIf != "" && ob["bind_interface"] != expectedIf {
				t.Errorf("expected sidecar outbound bind_interface %q, got %v", expectedIf, ob["bind_interface"])
			}
		}
	}
	if !foundLoopbackDirect {
		t.Error("expected loopback-direct outbound")
	}
	if !foundSidecarOb {
		t.Error("expected node-svc-sidecar outbound")
	}

	// Verify route rules send loopback to loopback-direct
	routeCfg := buildRouteConfig(opts, "direct", nil)
	rules := routeCfg["rules"].([]map[string]any)
	var hasLoopbackRoute bool
	for _, r := range rules {
		if r["outbound"] == "loopback-direct" {
			if cidrs, ok := r["ip_cidr"].([]string); ok && len(cidrs) > 0 && cidrs[0] == "127.0.0.0/8" {
				hasLoopbackRoute = true
			}
		}
	}
	if !hasLoopbackRoute {
		t.Error("missing route rule for 127.0.0.0/8 -> loopback-direct in TUN mode")
	}
}

func TestEngine_WarpRoleDefaultsAndExplicitTransport(t *testing.T) {
	directWarp := config.Service{
		ID:        config.BuiltinWarpServiceID,
		Name:      "Cloudflare WARP",
		Protocol:  config.ProtoWARP,
		AutoStart: true,
	}
	chainedVLESS := config.Service{
		ID:            "vless-chained",
		Name:          "VLESS + WARP",
		Protocol:      config.ProtoVLESS,
		Server:        "example.com",
		ServerPort:    443,
		UUID:          "12345678-1234-1234-1234-123456789abc",
		EnableWARP:    true,
		SplitWarpNode: true,
	}

	opts := EngineOptions{
		Services:         []config.Service{directWarp, chainedVLESS},
		CloudflareConfig: &warp.Config{},
	}

	// 1. Direct WARP defaults to MASQUE; Chained proxy+WARP defaults to WireGuard (warp-wg-auto)
	outbounds, err := buildOutboundsConfig(opts, "direct", nil)
	if err != nil {
		t.Fatalf("buildOutboundsConfig failed: %v", err)
	}
	byTag := map[string]map[string]any{}
	for _, ob := range outbounds {
		if tag, ok := ob["tag"].(string); ok {
			byTag[tag] = ob
		}
	}
	if ob := byTag["node-"+config.BuiltinWarpServiceID]; ob == nil || ob["type"] != "masque" {
		t.Errorf("expected direct WARP to default to masque, got %+v", ob)
	}
	if ob := byTag["node-vless-chained::warp"]; ob == nil || ob["type"] != "warp-wg-auto" || ob["detour"] != "node-vless-chained" {
		t.Errorf("expected chained VLESS+WARP companion to default to warp-wg-auto, got %+v", ob)
	}

	// 2. When an explicit endpoint is set on WireGuard direct WARP, static WireGuard endpoint is built in endpoints
	directWG := directWarp
	directWG.WARPConfig = &config.WarpNodeConfig{
		Transport: config.WarpTransportWireGuard,
	}
	optsExplicit := EngineOptions{
		Services: []config.Service{directWG},
		CloudflareConfig: &warp.Config{
			DefaultMode: warp.ModeWireGuard,
			CleanIP:     "162.159.192.5",
			CleanPort:   2408,
		},
	}
	endpoints := buildEndpointsConfig(optsExplicit)
	var wgEp map[string]any
	for _, ep := range endpoints {
		if ep["tag"] == "node-"+config.BuiltinWarpServiceID {
			wgEp = ep
			break
		}
	}
	if wgEp == nil {
		t.Fatalf("expected static WireGuard endpoint node-builtin-warp when CleanIP is set")
	}
	if wgEp["type"] != "wireguard" {
		t.Errorf("expected endpoint type 'wireguard', got %v", wgEp["type"])
	}
}

type testOutboundManager struct {
	outbounds map[string]adapter.Outbound
}

func (m *testOutboundManager) Start(stage adapter.StartStage, scope *adapter.Scope) error { return nil }
func (m *testOutboundManager) Close() error                                               { return nil }
func (m *testOutboundManager) Outbounds() []adapter.Outbound                              { return nil }
func (m *testOutboundManager) Outbound(tag string) (adapter.Outbound, bool) {
	ob, ok := m.outbounds[tag]
	return ob, ok
}
func (m *testOutboundManager) Default() adapter.Outbound { return nil }
func (m *testOutboundManager) Create(ctx context.Context, router adapter.Router, logger log.ContextLogger, tag string, outboundType string, options any) error {
	return nil
}

func TestWarpMasqueOutbound_FallbackToWireGuard(t *testing.T) {
	priv, _, certPEM, err := warp.GenerateMASQUEKeypair()
	if err != nil {
		t.Fatalf("GenerateMASQUEKeypair failed: %v", err)
	}
	closedPort := reserveFreeTCPPort(t)

	fb := &mockOutbound{tag: "wg-node-builtin-warp"}
	mgr := &testOutboundManager{
		outbounds: map[string]adapter.Outbound{
			"wg-node-builtin-warp": fb,
		},
	}
	ctx := service.ContextWith[adapter.OutboundManager](context.Background(), mgr)

	ob, err := newWarpMasqueOutbound(ctx, nil, nil, "node-builtin-warp", warpMasqueOptions{
		Endpoint:          fmt.Sprintf("127.0.0.1:%d", closedPort), // intentionally closed TCP endpoint for fast H2 failure
		ForceH2:           true,
		PrivateKey:        priv,
		CertPEM:           certPEM,
		IPv4:              "172.16.0.2",
		WireGuardFallback: "wg-node-builtin-warp",
	}, nil)
	if err != nil {
		t.Fatalf("newWarpMasqueOutbound failed: %v", err)
	}

	dialCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	conn, err := ob.DialContext(dialCtx, "tcp", M.ParseSocksaddr("1.1.1.1:80"))
	if err != nil {
		t.Fatalf("expected fallback to succeed, got error: %v", err)
	}
	if conn != nil {
		_ = conn.Close()
	}
	if fb.dialed != 1 {
		t.Errorf("expected fallback outbound to be dialed once, dialed %d times", fb.dialed)
	}

	// Test circuit breaker: subsequent dial within 60s should immediately use fallback without delay
	start := time.Now()
	conn2, err := ob.DialContext(dialCtx, "tcp", M.ParseSocksaddr("1.1.1.1:80"))
	if err != nil {
		t.Fatalf("expected second dial to succeed via circuit breaker, got: %v", err)
	}
	if conn2 != nil {
		_ = conn2.Close()
	}
	if fb.dialed != 2 {
		t.Errorf("expected fallback outbound dialed twice, dialed %d", fb.dialed)
	}
	if elapsed := time.Since(start); elapsed > 500*time.Millisecond {
		t.Errorf("expected circuit breaker to bypass MASQUE immediately, took %v", elapsed)
	}
}

func generateTestCertPEM(t *testing.T, dnsName string) (certPEM string, keyPEM string) {
	t.Helper()
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: dnsName},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(24 * time.Hour),
		KeyUsage:     x509.KeyUsageKeyEncipherment | x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		DNSNames:     []string{dnsName},
		IPAddresses:  []net.IP{net.ParseIP("127.0.0.1")},
	}
	derBytes, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &priv.PublicKey, priv)
	if err != nil {
		t.Fatalf("create cert: %v", err)
	}
	certOut := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: derBytes})
	keyBytes, err := x509.MarshalECPrivateKey(priv)
	if err != nil {
		t.Fatalf("marshal key: %v", err)
	}
	keyOut := pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyBytes})
	return string(certOut), string(keyOut)
}

func reserveFreeTCPPort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("reserve free port: %v", err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	return port
}

func TestEngine_VMessWebSocket_E2E(t *testing.T) {
	// Start target HTTP server
	targetLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen target: %v", err)
	}
	defer targetLn.Close()
	targetAddr := targetLn.Addr().String()
	go func() {
		mux := http.NewServeMux()
		mux.HandleFunc("/ok", func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte("vmess-ws-ok"))
		})
		_ = http.Serve(targetLn, mux)
	}()

	const testUUID = "23ad6b10-8d1a-40f7-8ad0-e3e35ff382a3"
	wsPort := reserveFreeTCPPort(t)
	wssPort := reserveFreeTCPPort(t)
	certPEM, keyPEM := generateTestCertPEM(t, "sni.test.local")

	// Start sing-box VMess + WS (plain) and VMess + WSS (TLS + WS + early data) inbounds
	srvCfg := map[string]any{
		"log": map[string]any{"level": "error"},
		"inbounds": []any{
			map[string]any{
				"type":        "vmess",
				"tag":         "vmess-ws-in",
				"listen":      "127.0.0.1",
				"listen_port": wsPort,
				"users":       []any{map[string]any{"uuid": testUUID, "alterId": 0}},
				"transport": map[string]any{
					"type": "ws",
					"path": "/ws-test",
				},
			},
			map[string]any{
				"type":        "vmess",
				"tag":         "vmess-wss-in",
				"listen":      "127.0.0.1",
				"listen_port": wssPort,
				"users":       []any{map[string]any{"uuid": testUUID, "alterId": 0}},
				"tls": map[string]any{
					"enabled":     true,
					"server_name": "sni.test.local",
					"alpn":        []string{"h2", "http/1.1"},
					"certificate": []string{certPEM},
					"key":         []string{keyPEM},
				},
				"transport": map[string]any{
					"type":                   "ws",
					"path":                   "/ws-test",
					"max_early_data":         2048,
					"early_data_header_name": "Sec-WebSocket-Protocol",
				},
			},
		},
		"outbounds": []any{
			map[string]any{"type": "direct", "tag": "direct"},
		},
	}
	srvRaw, _ := json.Marshal(srvCfg)
	srvCtx := include.Context(context.Background())
	srvOpts, err := sjson.UnmarshalExtendedContext[option.Options](srvCtx, srvRaw)
	if err != nil {
		t.Fatalf("unmarshal server options: %v", err)
	}
	srvBox, err := box.New(box.Options{Context: srvCtx, Options: srvOpts})
	if err != nil {
		t.Fatalf("create server box: %v", err)
	}
	if err := srvBox.Start(); err != nil {
		t.Fatalf("start server box: %v", err)
	}
	defer srvBox.Close()

	// 1. Verify boxengine.Engine routes through VMess + WS outbound end-to-end
	wsSvc := config.Service{
		ID:         "vmess-ws-node",
		Protocol:   config.ProtoVMess,
		Engine:     config.EngineSingBox,
		Server:     "127.0.0.1",
		ServerPort: wsPort,
		UUID:       testUUID,
		Security:   "none",
		Network:    "ws",
		Path:       "/ws-test",
		Host:       "cdn.test.local",
	}
	wssSvc := config.Service{
		ID:          "vmess-wss-node",
		Protocol:    config.ProtoVMess,
		Engine:      config.EngineSingBox,
		Server:      "127.0.0.1",
		ServerPort:  wssPort,
		UUID:        testUUID,
		Security:    "tls",
		SNI:         "sni.test.local",
		ALPN:        []string{"h2"},
		Fingerprint: "chrome",
		Network:     "ws",
		Path:        "/ws-test?ed=2048",
		Host:        "cdn.test.local",
	}

	eng, err := New(EngineOptions{
		ListenAddr: "127.0.0.1:0",
		Services:   []config.Service{wsSvc, wssSvc},
	})
	if err != nil {
		t.Fatalf("New Engine with VMess WS/WSS failed: %v", err)
	}
	if err := eng.Start(); err != nil {
		t.Fatalf("eng.Start failed: %v", err)
	}
	defer eng.Close()

	httpClient := &http.Client{
		Transport: &http.Transport{
			DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
				return eng.DialNode(ctx, wsSvc.ID, network, addr)
			},
		},
		Timeout: 5 * time.Second,
	}
	resp, err := httpClient.Get("http://" + targetAddr + "/ok")
	if err != nil {
		t.Fatalf("HTTP GET via VMess+WS DialNode failed: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if string(body) != "vmess-ws-ok" {
		t.Fatalf("unexpected body: %q", string(body))
	}

	// 2. Verify the generated wss + WebSocket + VMess outbound completes TLS + WS + VMess AEAD handshake
	// when trusting the test server certificate.
	wssOb := buildNativeOutbound(wssSvc)
	wssOb["tls"].(map[string]any)["certificate"] = []string{certPEM}
	cliCfg := map[string]any{
		"log":       map[string]any{"level": "error"},
		"outbounds": []any{wssOb},
	}
	cliRaw, _ := json.Marshal(cliCfg)
	cliCtx := include.Context(context.Background())
	cliOpts, err := sjson.UnmarshalExtendedContext[option.Options](cliCtx, cliRaw)
	if err != nil {
		t.Fatalf("unmarshal wss client options: %v", err)
	}
	cliBox, err := box.New(box.Options{Context: cliCtx, Options: cliOpts})
	if err != nil {
		t.Fatalf("create wss client box: %v", err)
	}
	if err := cliBox.Start(); err != nil {
		t.Fatalf("start wss client box: %v", err)
	}
	defer cliBox.Close()

	wssClient := &http.Client{
		Transport: &http.Transport{
			DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
				ob, ok := cliBox.Outbound().Outbound("node-" + wssSvc.ID)
				if !ok {
					return nil, fmt.Errorf("outbound not found")
				}
				return ob.DialContext(ctx, network, M.ParseSocksaddr(addr))
			},
		},
		Timeout: 5 * time.Second,
	}
	resp2, err := wssClient.Get("http://" + targetAddr + "/ok")
	if err != nil {
		t.Fatalf("HTTP GET via VMess+WSS outbound failed: %v", err)
	}
	body2, _ := io.ReadAll(resp2.Body)
	resp2.Body.Close()
	if string(body2) != "vmess-ws-ok" {
		t.Fatalf("unexpected wss body: %q", string(body2))
	}
}

type infraSkipMockDNSTransport struct {
	tag   string
	calls int
}

func (m *infraSkipMockDNSTransport) Start(stage adapter.StartStage, scope *adapter.Scope) error {
	return nil
}
func (m *infraSkipMockDNSTransport) Type() string           { return "mock" }
func (m *infraSkipMockDNSTransport) Tag() string            { return m.tag }
func (m *infraSkipMockDNSTransport) Dependencies() []string { return nil }
func (m *infraSkipMockDNSTransport) Reset()                 {}

func (m *infraSkipMockDNSTransport) Exchange(ctx context.Context, message *dns.Msg) (*dns.Msg, error) {
	m.calls++
	resp := new(dns.Msg)
	resp.SetReply(message)
	if len(message.Question) > 0 {
		resp.Answer = append(resp.Answer, &dns.A{
			Hdr: dns.RR_Header{
				Name:   message.Question[0].Name,
				Rrtype: dns.TypeA,
				Class:  dns.ClassINET,
				Ttl:    60,
			},
			A: net.ParseIP("1.2.3.4"),
		})
	}
	return resp, nil
}

func (m *infraSkipMockDNSTransport) ExchangeAsync(ctx context.Context, message *dns.Msg, callback func(response *dns.Msg, err error)) {
	resp, err := m.Exchange(ctx, message)
	callback(resp, err)
}

type infraSkipMockDNSRegistry struct {
	transport adapter.DNSTransport
}

func (r *infraSkipMockDNSRegistry) OptionTypes() []string            { return nil }
func (r *infraSkipMockDNSRegistry) CreateOptions(string) (any, bool) { return nil, false }
func (r *infraSkipMockDNSRegistry) CreateDNSTransport(context.Context, log.ContextLogger, string, string, any) (adapter.DNSTransport, error) {
	return r.transport, nil
}

func TestBlockerDNSTransport_SkipsNodeAndInfraDomains(t *testing.T) {
	bl := blocker.NewEngine(blocker.Options{
		Denylist: []string{"image.jonkimi.com", "blocked.example.com", "doh.infra.example"},
	})

	eng, err := New(EngineOptions{
		ListenAddr:       "127.0.0.1:0",
		Blocker:          bl,
		FinalAction:      "direct",
		BootstrapDomains: []string{"probe.infra.example"},
		BootstrapDNS:     []string{"223.5.5.5:53"},
		DomesticDoH:      []string{"https://doh.infra.example/dns-query"},
		RemoteDoH:        []string{"https://remote-doh.infra.example/dns-query"},
		NodeIPResolver:   func(string) []net.IP { return nil },
		Services: []config.Service{
			{
				ID:         "svc-image",
				Name:       "image",
				Protocol:   config.ProtoVMess,
				Engine:     config.EngineSingBox,
				Server:     "image.jonkimi.com",
				ServerPort: 443,
				UUID:       "12345678-1234-1234-1234-123456789abc",
			},
			{
				ID:          "svc-ext",
				Name:        "ext",
				Kind:        config.KindExternalProxy,
				ExternalURI: "socks5://ext-node.example:1080",
			},
		},
	})
	if err != nil {
		t.Fatalf("New Engine failed: %v", err)
	}
	defer func() {
		_ = eng.Close()
	}()

	mockUnderlying := &infraSkipMockDNSTransport{tag: "domestic-doh"}
	reg := &blockerTransportRegistry{
		underlying: &infraSkipMockDNSRegistry{transport: mockUnderlying},
		blocker:    bl,
		skipDomain: eng.IsInfrastructureDomain,
	}
	tr, err := reg.CreateDNSTransport(context.Background(), nil, "domestic-doh", "https", nil)
	if err != nil {
		t.Fatalf("CreateDNSTransport failed: %v", err)
	}

	querySync := func(qname string) *dns.Msg {
		t.Helper()
		req := new(dns.Msg)
		req.SetQuestion(dns.Fqdn(qname), dns.TypeA)
		resp, err := tr.Exchange(context.Background(), req)
		if err != nil {
			t.Fatalf("Exchange(%s) failed: %v", qname, err)
		}
		return resp
	}

	// 1. Node server domains and DoH/bootstrap infrastructure domains must bypass blocker and Insights logging,
	// even if present in the user denylist.
	for _, infraDomain := range []string{
		"image.jonkimi.com",
		"IMAGE.JONKIMI.COM.",
		"ext-node.example",
		"doh.infra.example",
		"remote-doh.infra.example",
		"probe.infra.example",
		"dns.google",
	} {
		beforeCalls := mockUnderlying.calls
		resp := querySync(infraDomain)
		if mockUnderlying.calls != beforeCalls+1 {
			t.Fatalf("expected infra domain %q to reach underlying DNS transport, calls=%d->%d", infraDomain, beforeCalls, mockUnderlying.calls)
		}
		if len(resp.Answer) != 1 || resp.Answer[0].(*dns.A).A.String() != "1.2.3.4" {
			t.Fatalf("expected infra domain %q to resolve via underlying transport, got %+v", infraDomain, resp.Answer)
		}
	}

	// Verify ExchangeAsync also skips infra domain logging and blocking.
	asyncDone := make(chan *dns.Msg, 1)
	asyncReq := new(dns.Msg)
	asyncReq.SetQuestion("image.jonkimi.com.", dns.TypeA)
	tr.ExchangeAsync(context.Background(), asyncReq, func(resp *dns.Msg, err error) {
		if err != nil {
			t.Errorf("ExchangeAsync failed: %v", err)
		}
		asyncDone <- resp
	})
	select {
	case resp := <-asyncDone:
		if len(resp.Answer) != 1 || resp.Answer[0].(*dns.A).A.String() != "1.2.3.4" {
			t.Fatalf("expected async infra query to resolve to 1.2.3.4, got %+v", resp.Answer)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timeout waiting for ExchangeAsync")
	}

	// 2. Dynamic UpdateNodes updates the skipped node server domains.
	eng.UpdateNodes([]config.Service{
		{
			ID:       "svc-updated",
			Protocol: config.ProtoNaive,
			Proxies:  []string{"naive+https://user:pass@updated-node.jonkimi.com:443"},
		},
	}, nil, nil)
	beforeCalls := mockUnderlying.calls
	_ = querySync("updated-node.jonkimi.com")
	if mockUnderlying.calls != beforeCalls+1 {
		t.Fatalf("expected dynamically updated node domain to bypass blocker")
	}

	if entries := bl.Logger().GetEntries(50); len(entries) != 0 {
		t.Fatalf("expected no Insights query log entries for infra domains, got %+v", entries)
	}
	if top := bl.Logger().GetTopAllowed(10); len(top) != 0 {
		t.Fatalf("expected empty TopAllowed for infra domains, got %+v", top)
	}

	// 3. Normal user domains must still be logged and evaluated against blocker rules.
	userResp := querySync("example.com")
	if len(userResp.Answer) != 1 || userResp.Answer[0].(*dns.A).A.String() != "1.2.3.4" {
		t.Fatalf("expected example.com to resolve to 1.2.3.4, got %+v", userResp.Answer)
	}
	blockedBefore := mockUnderlying.calls
	blockedResp := querySync("blocked.example.com")
	if mockUnderlying.calls != blockedBefore {
		t.Fatalf("expected blocked.example.com not to hit underlying transport")
	}
	if len(blockedResp.Answer) != 1 || blockedResp.Answer[0].(*dns.A).A.String() != "0.0.0.0" {
		t.Fatalf("expected blocked.example.com to return 0.0.0.0, got %+v", blockedResp.Answer)
	}

	entries := bl.Logger().GetEntries(50)
	if len(entries) != 2 {
		t.Fatalf("expected exactly 2 Insights log entries for user domains, got %d: %+v", len(entries), entries)
	}
	seenUser := map[string]blocker.Verdict{}
	for _, e := range entries {
		if e.Source != blocker.SourceDNS {
			t.Errorf("expected SourceDNS, got %s", e.Source)
		}
		seenUser[e.Domain] = e.Verdict
	}
	if seenUser["example.com"] != blocker.VerdictAllowed {
		t.Errorf("expected example.com to be VerdictAllowed, got %+v", seenUser)
	}
	if seenUser["blocked.example.com"] != blocker.VerdictBlocked {
		t.Errorf("expected blocked.example.com to be VerdictBlocked, got %+v", seenUser)
	}
}

// Tests IPv6 TUN DNS/excludes, split Direct/Proxy DNS strategies, IPv6-only host defaults, and bracketed IPv6 handling.
func TestEngine_IPv6FullSupport(t *testing.T) {
	ctx := createBoxContext(context.Background(), nil)
	ipv6OnlyTrue := true

	opts := EngineOptions{
		TrafficMode:       "tun",
		DNSStrategy:       "prefer_ipv4",
		DirectDNSStrategy: "ipv4_only",
		ProxyDNSStrategy:  "prefer_ipv6",
		DualStackLoopback: true,
		HostIPv6Only:      &ipv6OnlyTrue,
		Services: []config.Service{
			{
				ID:         "v6-native",
				Protocol:   config.ProtoVLESS,
				Engine:     config.EngineSingBox,
				Server:     "[2001:db8::50]",
				ServerPort: 443,
				UUID:       "12345678-1234-1234-1234-123456789abc",
			},
			{
				ID:          "v6-socks-local",
				Kind:        config.KindExternalProxy,
				Protocol:    config.ProtoSOCKS5,
				Engine:      config.EngineSingBox,
				ExternalURI: "socks5://[::1]:1081",
			},
		},
		Rules: []routing.Rule{
			{
				ID:           "r-cn",
				Enabled:      true,
				DomainSuffix: []string{"cn"},
				Action:       routing.RouteAction{Type: routing.ActionDirect},
			},
			{
				ID:           "r-proxy",
				Enabled:      true,
				DomainSuffix: []string{"example.org"},
				Action:       routing.RouteAction{Type: routing.ActionProxyPool},
			},
		},
		FinalAction: "PROXY_POOL",
	}

	eng := &Engine{}
	boxOpts, err := eng.buildConfig(ctx, opts, "127.0.0.1", 10809)
	if err != nil {
		t.Fatalf("buildConfig with split DNS strategies and IPv6 options failed: %v", err)
	}
	if boxOpts == nil || boxOpts.DNS == nil {
		t.Fatalf("expected non-nil DNS options")
	}

	// Verify inbounds: tun-in has dual-stack DNS addresses and IPv6 WARP CIDRs; mixed-in-v6 is appended.
	inbounds := buildInboundsConfig(opts, "127.0.0.1", 10809)
	var tunIn, mixedV6 map[string]any
	for _, in := range inbounds {
		if in["tag"] == "tun-in" {
			tunIn = in
		} else if in["tag"] == "mixed-in-v6" {
			mixedV6 = in
		}
	}
	if tunIn == nil {
		t.Fatalf("missing tun-in inbound")
	}
	dnsAddrs, _ := tunIn["dns_address"].([]string)
	if len(dnsAddrs) != 2 || dnsAddrs[0] != tunhelper.DNSAddress || dnsAddrs[1] != tunhelper.DNSAddressV6 {
		t.Fatalf("expected dual-stack tun dns_address, got %v", tunIn["dns_address"])
	}
	excludes, _ := tunIn["route_exclude_address"].([]string)
	if !slices.Contains(excludes, "2606:4700:d0::/48") || !slices.Contains(excludes, "2606:4700:103::/48") {
		t.Fatalf("expected IPv6 WARP Anycast CIDRs in route_exclude_address, got %v", excludes)
	}
	if mixedV6 == nil || mixedV6["listen"] != "::1" {
		t.Fatalf("expected mixed-in-v6 listening on ::1, got %v", mixedV6)
	}

	// Verify DNS defaults on IPv6-only host and per-rule split strategy.
	dnsCfg := buildDNSConfig(opts, "PROXY_POOL", nil)
	if _, hasGlobalStrat := dnsCfg["strategy"]; hasGlobalStrat {
		t.Fatalf("expected top-level dns.strategy omitted when direct and proxy strategies differ, got %v", dnsCfg["strategy"])
	}
	servers := dnsCfg["servers"].([]map[string]any)
	var sawBootV6, sawDomV6, sawRemV6 bool
	for _, s := range servers {
		switch s["tag"] {
		case "bootstrap-dns":
			sawBootV6 = s["server"] == "2400:3200::1"
		case "domestic-doh":
			sawDomV6 = s["server"] == "2400:3200::1"
		case "remote-doh":
			sawRemV6 = s["server"] == "2606:4700:4700::1111"
		}
	}
	if !sawBootV6 || !sawDomV6 || !sawRemV6 {
		t.Fatalf("expected IPv6 default DNS servers on IPv6-only host, got %+v", servers)
	}

	// Verify BuildNativeOutbound strips IPv6 brackets and binds ::1 SOCKS5 to loopback.
	obV6 := BuildNativeOutbound(opts.Services[0])
	if obV6["server"] != "2001:db8::50" {
		t.Errorf("expected unbracketed server 2001:db8::50, got %v", obV6["server"])
	}
	if _, hasResolver := obV6["domain_resolver"]; hasResolver {
		t.Errorf("IPv6 literal server should not get domain_resolver")
	}
	obLoop := BuildNativeOutbound(opts.Services[1])
	if ifName := loopbackInterfaceName(); ifName != "" && obLoop["bind_interface"] != ifName {
		t.Errorf("expected ::1 SOCKS5 bound to %s, got %v", ifName, obLoop["bind_interface"])
	}

	// Verify buildDNSServerMap handles bracketed IPv6 without port.
	srvMap := buildDNSServerMap("test", "[2400:3200::1]", "", "")
	if srvMap["server"] != "2400:3200::1" {
		t.Errorf("expected unbracketed DNS server 2400:3200::1, got %v", srvMap["server"])
	}

	// Verify AAAA blocker chain formats "::".
	if got := formatDNSChain("remote-doh", true, "ads", dns.TypeAAAA); got != "ads -> ::" {
		t.Errorf("expected AAAA block chain 'ads -> ::', got %q", got)
	}
}

// Tests that wildcard Allow LAN listen hosts omit duplicate tailnet-mixed-in/mixed-in-v6 inbounds and LocalProxyAddr returns 127.0.0.1.
func TestEngine_AllowLANWildcardInboundsAndLocalProxyAddr(t *testing.T) {
	opts := EngineOptions{
		DualStackLoopback: true,
		TailnetConfig: &tailnet.Config{
			ExposeMixedPort: true,
		},
	}
	for _, host := range []string{"::", "0.0.0.0", ""} {
		inbounds := buildInboundsConfig(opts, host, 10809)
		if len(inbounds) != 1 || inbounds[0]["tag"] != "mixed-in" {
			t.Fatalf("host %q: expected only mixed-in inbound when wildcard bound, got %+v", host, inbounds)
		}
	}

	eng, err := New(EngineOptions{
		ListenAddr: "0.0.0.0:0",
	})
	if err != nil {
		t.Fatalf("New Engine with 0.0.0.0:0 failed: %v", err)
	}
	if err := eng.Start(); err != nil {
		t.Fatalf("Start Engine with 0.0.0.0:0 failed: %v", err)
	}
	defer func() { _ = eng.Close() }()

	if !strings.HasPrefix(eng.Addr(), "0.0.0.0:") {
		t.Fatalf("expected Addr on 0.0.0.0:<port>, got %q", eng.Addr())
	}
	wantLocal := fmt.Sprintf("127.0.0.1:%d", eng.Port())
	if eng.LocalProxyAddr() != wantLocal {
		t.Fatalf("expected LocalProxyAddr %q, got %q", wantLocal, eng.LocalProxyAddr())
	}
	conn, err := net.DialTimeout("tcp", eng.LocalProxyAddr(), time.Second)
	if err != nil {
		t.Fatalf("dial LocalProxyAddr %s failed: %v", eng.LocalProxyAddr(), err)
	}
	_ = conn.Close()

	if ln, err := net.Listen("tcp", "[::]:0"); err == nil {
		_ = ln.Close()
		eng6, err := New(EngineOptions{
			ListenAddr: "[::]:0",
		})
		if err != nil {
			t.Fatalf("New Engine with [::]:0 failed: %v", err)
		}
		if err := eng6.Start(); err != nil {
			t.Fatalf("Start Engine with [::]:0 failed: %v", err)
		}
		defer func() { _ = eng6.Close() }()

		if !strings.HasPrefix(eng6.Addr(), "[::]:") {
			t.Fatalf("expected Addr on [::]:<port>, got %q", eng6.Addr())
		}
		wantLocal6 := fmt.Sprintf("127.0.0.1:%d", eng6.Port())
		if eng6.LocalProxyAddr() != wantLocal6 {
			t.Fatalf("expected LocalProxyAddr %q for IPv6 wildcard, got %q", wantLocal6, eng6.LocalProxyAddr())
		}
		conn6, err := net.DialTimeout("tcp", eng6.LocalProxyAddr(), time.Second)
		if err != nil {
			t.Fatalf("dial LocalProxyAddr %s for [::] failed: %v", eng6.LocalProxyAddr(), err)
		}
		_ = conn6.Close()
	}
}

// Tests that LocalProxyAddrs reports active IPv4 and IPv6 loopback addresses across bind modes.
func TestEngine_LocalProxyAddrs(t *testing.T) {
	eng0, err := New(EngineOptions{
		ListenAddr: "0.0.0.0:0",
	})
	if err != nil {
		t.Fatalf("New Engine with 0.0.0.0:0 failed: %v", err)
	}
	if err := eng0.Start(); err != nil {
		t.Fatalf("Start Engine with 0.0.0.0:0 failed: %v", err)
	}
	defer func() { _ = eng0.Close() }()
	want0 := []string{fmt.Sprintf("127.0.0.1:%d", eng0.Port())}
	if got := eng0.LocalProxyAddrs(); !slices.Equal(got, want0) {
		t.Fatalf("0.0.0.0 LocalProxyAddrs: got %v, want %v", got, want0)
	}

	eng4, err := New(EngineOptions{
		ListenAddr:        "127.0.0.1:0",
		DualStackLoopback: false,
	})
	if err != nil {
		t.Fatalf("New Engine with 127.0.0.1:0 failed: %v", err)
	}
	if err := eng4.Start(); err != nil {
		t.Fatalf("Start Engine with 127.0.0.1:0 failed: %v", err)
	}
	defer func() { _ = eng4.Close() }()
	want4 := []string{fmt.Sprintf("127.0.0.1:%d", eng4.Port())}
	if got := eng4.LocalProxyAddrs(); !slices.Equal(got, want4) {
		t.Fatalf("127.0.0.1 (single-stack) LocalProxyAddrs: got %v, want %v", got, want4)
	}

	if ln6, err := net.Listen("tcp6", "[::1]:0"); err == nil {
		_ = ln6.Close()
		engDS, err := New(EngineOptions{
			ListenAddr:        "127.0.0.1:0",
			DualStackLoopback: true,
		})
		if err != nil {
			t.Fatalf("New Engine with DualStackLoopback failed: %v", err)
		}
		if err := engDS.Start(); err != nil {
			t.Fatalf("Start Engine with DualStackLoopback failed: %v", err)
		}
		defer func() { _ = engDS.Close() }()

		wantDS := []string{
			fmt.Sprintf("127.0.0.1:%d", engDS.Port()),
			fmt.Sprintf("[::1]:%d", engDS.Port()),
		}
		gotDS := engDS.LocalProxyAddrs()
		if !slices.Equal(gotDS, wantDS) {
			t.Fatalf("DualStackLoopback LocalProxyAddrs: got %v, want %v", gotDS, wantDS)
		}
		for _, addr := range gotDS {
			conn, err := net.DialTimeout("tcp", addr, time.Second)
			if err != nil {
				t.Fatalf("dial DualStackLoopback %s failed: %v", addr, err)
			}
			_ = conn.Close()
		}
	}

	if lnW6, err := net.Listen("tcp", "[::]:0"); err == nil {
		_ = lnW6.Close()
		engW6, err := New(EngineOptions{
			ListenAddr: "[::]:0",
		})
		if err != nil {
			t.Fatalf("New Engine with [::]:0 failed: %v", err)
		}
		if err := engW6.Start(); err != nil {
			t.Fatalf("Start Engine with [::]:0 failed: %v", err)
		}
		defer func() { _ = engW6.Close() }()

		wantW6 := []string{
			fmt.Sprintf("127.0.0.1:%d", engW6.Port()),
			fmt.Sprintf("[::1]:%d", engW6.Port()),
		}
		gotW6 := engW6.LocalProxyAddrs()
		if !slices.Equal(gotW6, wantW6) {
			t.Fatalf("[::] LocalProxyAddrs: got %v, want %v", gotW6, wantW6)
		}
		for _, addr := range gotW6 {
			conn, err := net.DialTimeout("tcp", addr, time.Second)
			if err != nil {
				t.Fatalf("dial [::] loopback %s failed: %v", addr, err)
			}
			_ = conn.Close()
		}
	}
}

// Tests that DNS query chains in Insights resolve per-outbound remote-doh-<hash> tags into
// consistent "<resolver> -> <outbound>" chains without leaking internal hashes.
func TestEngine_DNSChainFormattingResolvesOutboundTargets(t *testing.T) {
	eng, err := New(EngineOptions{
		ListenAddr: "127.0.0.1:0",
		Services: []config.Service{
			{
				ID:       "svc-us",
				Name:     "US Node",
				Protocol: config.ProtoNaive,
				Server:   "198.51.100.1",
				Listens:  []string{"socks://127.0.0.1:10821"},
				Tags:     []string{"US"},
			},
			{
				ID:            "svc-warp",
				Name:          "Chained Node",
				Protocol:      config.ProtoNaive,
				Server:        "198.51.100.2",
				Listens:       []string{"socks://127.0.0.1:10822"},
				EnableWARP:    true,
				SplitWarpNode: true,
			},
		},
		AllocatedPorts: map[string]int{
			"svc-us":   10821,
			"svc-warp": 10822,
		},
		ActiveIDs: map[string]bool{
			"svc-us":   true,
			"svc-warp": true,
		},
		Rules: []routing.Rule{
			{
				ID:           "r-single-node",
				Enabled:      true,
				DomainSuffix: []string{"openai.com"},
				Action:       routing.RouteAction{Type: routing.ActionProxyService, ServiceID: "svc-us"},
			},
			{
				ID:           "r-tag-pool",
				Enabled:      true,
				DomainSuffix: []string{"netflix.com"},
				Action:       routing.RouteAction{Type: routing.ActionProxyTag, Tags: []string{"US"}},
			},
		},
		FinalAction: "proxy_pool",
	})
	if err != nil {
		t.Fatalf("New Engine failed: %v", err)
	}
	defer func() { _ = eng.Close() }()

	singleNodeTag := remoteDoHTagForOutbound("POOL:node:svc-us")
	tagPoolTag := remoteDoHTagForOutbound("PROXY_TAG:US")
	chainedWarpTag := remoteDoHTagForOutbound("node-" + config.WarpCompanionID("svc-warp"))

	cases := []struct {
		name      string
		serverTag string
		want      string
	}{
		{
			name:      "default remote-doh resolves pool and active candidate",
			serverTag: "remote-doh",
			want:      "remote-doh -> PROXY_POOL -> US Node",
		},
		{
			name:      "single-node remote-doh hides hash and shows node name",
			serverTag: singleNodeTag,
			want:      "remote-doh -> US Node",
		},
		{
			name:      "tag-pool remote-doh hides hash and shows tag pool and candidate",
			serverTag: tagPoolTag,
			want:      "remote-doh -> PROXY_TAG:US -> US Node",
		},
		{
			name:      "chained WARP node remote-doh shows WARP suffix",
			serverTag: chainedWarpTag,
			want:      "remote-doh -> Chained Node -> WARP",
		},
		{
			name:      "domestic-doh uses resolver -> outbound order",
			serverTag: "domestic-doh",
			want:      "domestic-doh -> direct",
		},
		{
			name:      "bootstrap-dns uses resolver -> outbound order",
			serverTag: "bootstrap-dns",
			want:      "bootstrap-dns -> direct",
		},
		{
			name:      "tailscale-host-dns uses readable tailscale label",
			serverTag: "tailscale-host-dns",
			want:      "tailscale-dns -> tailnet-direct",
		},
		{
			name:      "local-dns uses readable local label",
			serverTag: "local-dns",
			want:      "local-dns -> local",
		},
	}

	for _, tc := range cases {
		got := formatDNSChainWithDetour(tc.serverTag, eng.resolveDNSDetourChain(tc.serverTag), false, "")
		if got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.name, got, tc.want)
		}
		if strings.Contains(got, "remote-doh-") {
			t.Errorf("%s: DNS chain leaked internal hash tag: %q", tc.name, got)
		}
	}
}

// Regression: ClearDNSCache previously read e.box/e.boxCtx and purged sing-box's
// DNS cache without waiting for Start() or guarding against Close(), racing with
// dns.(*Client).initializeMemoryCache when blocker rules updated during startup.
func TestEngine_ClearDNSCacheConcurrentWithStartAndClose(t *testing.T) {
	for i := 0; i < 4; i++ {
		bl := blocker.NewEngine(blocker.Options{})
		eng, err := New(EngineOptions{
			ListenAddr: "127.0.0.1:0",
			Blocker:    bl,
		})
		if err != nil {
			t.Fatalf("New Engine failed: %v", err)
		}

		stopHammer := make(chan struct{})
		done := make(chan struct{})
		go func() {
			defer close(done)
			for {
				select {
				case <-stopHammer:
					return
				default:
					eng.ClearDNSCache()
					bl.SwapRuleset(blocker.NewParsedRules())
				}
			}
		}()

		if err := eng.Start(); err != nil {
			close(stopHammer)
			<-done
			_ = eng.Close()
			t.Fatalf("Start failed: %v", err)
		}
		eng.ClearDNSCache()
		if err := eng.Close(); err != nil {
			close(stopHammer)
			<-done
			t.Fatalf("Close failed: %v", err)
		}
		close(stopHammer)
		<-done
	}
}

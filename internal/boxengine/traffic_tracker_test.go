package boxengine

import (
	"context"
	"io"
	"net"
	"net/netip"
	"testing"
	"time"

	"naive-client/internal/routing"
	"naive-client/internal/telemetry"

	"github.com/sagernet/sing-box/adapter"
	"github.com/sagernet/sing-tun"
	"github.com/sagernet/sing/common/buf"
	M "github.com/sagernet/sing/common/metadata"
	N "github.com/sagernet/sing/common/network"
)

type stubRule struct {
	text string
}

func (r *stubRule) Match(metadata *adapter.InboundContext) bool { return false }
func (r *stubRule) Start() error                                { return nil }
func (r *stubRule) Close() error                                { return nil }
func (r *stubRule) String() string                              { return r.text }
func (r *stubRule) Type() string                                { return "default" }
func (r *stubRule) Action() adapter.RuleAction                  { return nil }

type stubPacketConn struct {
	readPayload []byte
	written     int
	closed      bool
}

func (c *stubPacketConn) ReadPacket(buffer *buf.Buffer) (M.Socksaddr, error) {
	if len(c.readPayload) == 0 {
		return M.Socksaddr{}, io.EOF
	}
	n, err := buffer.Write(c.readPayload)
	c.readPayload = c.readPayload[n:]
	return M.SocksaddrFrom(netip.MustParseAddr("1.1.1.1"), 443), err
}

func (c *stubPacketConn) WritePacket(buffer *buf.Buffer, destination M.Socksaddr) error {
	c.written += buffer.Len()
	return nil
}

func (c *stubPacketConn) Close() error                       { c.closed = true; return nil }
func (c *stubPacketConn) LocalAddr() net.Addr                { return &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 12345} }
func (c *stubPacketConn) SetDeadline(t time.Time) error      { return nil }
func (c *stubPacketConn) SetReadDeadline(t time.Time) error  { return nil }
func (c *stubPacketConn) SetWriteDeadline(t time.Time) error { return nil }

var _ N.PacketConn = (*stubPacketConn)(nil)

// TestTrafficConnectionTracker_TCPCountsDirectionAndLifecycle verifies TCP inbound Read=upload, Write=download, app normalization, and idempotent Close.
func TestTrafficConnectionTracker_TCPCountsDirectionAndLifecycle(t *testing.T) {
	stats := telemetry.NewTrafficStats()
	aiRule := &stubRule{text: "rule_set=[geosite-openai]"}
	tracker := newTrafficConnectionTracker(stats, map[adapter.Rule]RouteRuleMeta{
		aiRule: {LaneID: "preset-ai-services", RuleName: "AI 服务", Kind: "user"},
	})

	clientSide, serverSide := net.Pipe()
	defer serverSide.Close()

	meta := adapter.InboundContext{
		Source: M.SocksaddrFrom(netip.MustParseAddr("127.0.0.1"), 54321),
		ProcessInfo: &adapter.ConnectionOwner{
			ProcessPath: "/Applications/Google Chrome.app/Contents/Frameworks/Google Chrome Framework.framework/Helpers/Google Chrome Helper.app/Contents/MacOS/Google Chrome Helper",
		},
	}

	wrapped := tracker.RoutedConnection(context.Background(), clientSide, meta, aiRule, nil)
	if got := stats.SpeedSnapshot().ActiveConns; got != 1 {
		t.Fatalf("expected 1 active conn after RoutedConnection, got %d", got)
	}

	// Client sends 10 bytes (Read on inbound conn => upload).
	go func() {
		_, _ = serverSide.Write([]byte("0123456789"))
	}()
	readBuf := make([]byte, 10)
	if _, err := io.ReadFull(wrapped, readBuf); err != nil {
		t.Fatalf("read failed: %v", err)
	}

	// Engine writes 24 bytes back to client (Write on inbound conn => download).
	go func() {
		sink := make([]byte, 24)
		_, _ = io.ReadFull(serverSide, sink)
	}()
	if _, err := wrapped.Write([]byte("abcdefghijklmnopqrstuvwx")); err != nil {
		t.Fatalf("write failed: %v", err)
	}

	// Duplicate Close must only decrement active conns once.
	_ = wrapped.Close()
	_ = wrapped.Close()

	if got := stats.SpeedSnapshot().ActiveConns; got != 0 {
		t.Fatalf("expected 0 active conns after close, got %d", got)
	}
	dl, ul := stats.TodayTotal()
	if dl != 24 || ul != 10 {
		t.Fatalf("expected download=24 upload=10, got dl=%d ul=%d", dl, ul)
	}
	apps := stats.AppHistory(1).Apps
	if len(apps) != 1 || apps[0].AppName != "Google Chrome" || apps[0].PrimaryLaneID != "preset-ai-services" {
		t.Fatalf("unexpected app attribution: %+v", apps)
	}
}

// TestTrafficConnectionTracker_UDPAndFallbackAppNames verifies UDP packet counting and LAN/System fallback app names.
func TestTrafficConnectionTracker_UDPAndFallbackAppNames(t *testing.T) {
	stats := telemetry.NewTrafficStats()
	tracker := newTrafficConnectionTracker(stats, nil)

	pkt := &stubPacketConn{readPayload: []byte("hello")}
	meta := adapter.InboundContext{
		Source: M.SocksaddrFrom(netip.MustParseAddr("192.168.1.50"), 40000),
	}

	wrapped := tracker.RoutedPacketConnection(context.Background(), pkt, meta, nil, nil)
	if got := stats.SpeedSnapshot().ActiveConns; got != 1 {
		t.Fatalf("expected 1 active UDP conn, got %d", got)
	}

	b := buf.NewSize(64)
	defer b.Release()
	if _, err := wrapped.ReadPacket(b); err != nil {
		t.Fatalf("ReadPacket failed: %v", err)
	}

	outBuf := buf.As([]byte("world12345"))
	if err := wrapped.WritePacket(outBuf, M.SocksaddrFrom(netip.MustParseAddr("192.168.1.50"), 40000)); err != nil {
		t.Fatalf("WritePacket failed: %v", err)
	}
	_ = wrapped.Close()

	if got := stats.SpeedSnapshot().ActiveConns; got != 0 {
		t.Fatalf("expected 0 active UDP conns after close, got %d", got)
	}
	dl, ul := stats.TodayTotal()
	if dl != 10 || ul != 5 {
		t.Fatalf("expected UDP dl=10 ul=5, got dl=%d ul=%d", dl, ul)
	}
	apps := stats.AppHistory(1).Apps
	if len(apps) != 1 || apps[0].AppName != telemetry.AppNameLAN || apps[0].PrimaryLaneID != telemetry.LaneIDFinal {
		t.Fatalf("unexpected UDP app attribution: %+v", apps)
	}
}

// TestTrafficConnectionTracker_RoutedFlowCountsForwardReverse verifies TUN fast-path FlowTracker lifecycle and byte attribution.
func TestTrafficConnectionTracker_RoutedFlowCountsForwardReverse(t *testing.T) {
	stats := telemetry.NewTrafficStats()
	cnRule := &stubRule{text: "rule_set=[geosite-cn]"}
	tracker := newTrafficConnectionTracker(stats, map[adapter.Rule]RouteRuleMeta{
		cnRule: {LaneID: "preset-cn-direct", RuleName: "大陆直连", Kind: "user"},
	})

	meta := adapter.InboundContext{
		Source: M.SocksaddrFrom(netip.MustParseAddr("127.0.0.1"), 55555),
		ProcessInfo: &adapter.ConnectionOwner{
			ProcessPath: "/usr/bin/curl",
		},
	}

	ft := tracker.RoutedFlow(context.Background(), meta, cnRule, nil)
	if ft == nil {
		t.Fatalf("expected non-nil FlowTracker")
	}
	ft.FlowEstablished()
	ft.FlowEstablished() // idempotent
	if got := stats.SpeedSnapshot().ActiveConns; got != 1 {
		t.Fatalf("expected 1 active flow, got %d", got)
	}
	ft.CountForward(300) // upload
	ft.CountReverse(900) // download
	ft.CloseFlow(tun.FlowCloseReason(0))
	ft.CloseFlow(tun.FlowCloseReason(0)) // idempotent

	if got := stats.SpeedSnapshot().ActiveConns; got != 0 {
		t.Fatalf("expected 0 active flows after close, got %d", got)
	}
	dl, ul := stats.TodayTotal()
	if dl != 900 || ul != 300 {
		t.Fatalf("expected flow dl=900 ul=300, got dl=%d ul=%d", dl, ul)
	}
	apps := stats.AppHistory(1).Apps
	if len(apps) != 1 || apps[0].AppName != "curl" || apps[0].PrimaryLaneID != "preset-cn-direct" {
		t.Fatalf("unexpected flow attribution: %+v", apps)
	}
}

// TestEngine_RuleMetaAlignmentAndTrafficTrackingWithoutBlocker verifies 1:1 rule indexing and active traffic stats when Blocker is nil.
func TestEngine_RuleMetaAlignmentAndTrafficTrackingWithoutBlocker(t *testing.T) {
	stats := telemetry.NewTrafficStats()
	rules := []routing.Rule{
		{
			ID:           "rule-ai",
			Name:         "AI 服务",
			Enabled:      true,
			DomainSuffix: []string{"openai.com"},
			IPCidr:       []string{"203.0.113.0/24"},
			Action:       routing.RouteAction{Type: routing.ActionDirect},
		},
	}

	eng, err := New(EngineOptions{
		ListenAddr:   "127.0.0.1:0",
		Rules:        rules,
		FinalRoute:   routing.RouteAction{Type: routing.ActionDirect},
		TrafficStats: stats,
		Blocker:      nil, // explicitly nil: TrafficStats must still attach tracker & find_process
	})
	if err != nil {
		t.Fatalf("New engine failed: %v", err)
	}
	defer eng.Close()

	routerRules := eng.box.Router().Rules()
	if len(eng.ruleMetas) != len(routerRules) {
		t.Fatalf("expected 1:1 rule meta alignment: metas=%d routerRules=%d", len(eng.ruleMetas), len(routerRules))
	}
	if !eng.box.Router().NeedFindProcess() {
		t.Fatalf("expected find_process enabled when TrafficStats is set even with Blocker=nil")
	}

	// Verify both split sing-box rules (domain_suffix and ip_cidr) map back to rule-ai / "AI 服务".
	var matchedAI int
	for _, r := range routerRules {
		if meta, ok := eng.ruleIndex[r]; ok && meta.LaneID == "rule-ai" && meta.RuleName == "AI 服务" {
			matchedAI++
		}
	}
	if matchedAI != 2 {
		t.Fatalf("expected 2 compiled sing-box rules mapped to rule-ai, got %d", matchedAI)
	}

	// Verify ResolveRuleNameFromContext resolves compiled rule strings back to logical rule names.
	var aiRuleStr string
	for _, r := range routerRules {
		if meta, ok := eng.ruleIndex[r]; ok && meta.LaneID == "rule-ai" {
			aiRuleStr = r.String()
			break
		}
	}
	ctxWithRule := adapter.WithContext(context.Background(), &adapter.InboundContext{
		RouteRule: aiRuleStr,
	})
	if got := eng.ResolveRuleNameFromContext(ctxWithRule); got != "AI 服务" {
		t.Fatalf("expected ResolveRuleNameFromContext=%q, got %q", "AI 服务", got)
	}
}

type stubDirectOutbound struct {
	tag     string
	dialErr error
}

func (o *stubDirectOutbound) Type() string          { return "direct" }
func (o *stubDirectOutbound) Tag() string           { return o.tag }
func (o *stubDirectOutbound) Network() []string     { return []string{"tcp", "udp"} }
func (o *stubDirectOutbound) Dependencies() []string { return nil }
func (o *stubDirectOutbound) DialContext(ctx context.Context, network string, destination M.Socksaddr) (net.Conn, error) {
	if o.dialErr != nil {
		return nil, o.dialErr
	}
	c1, c2 := net.Pipe()
	_ = c2.Close()
	return c1, nil
}
func (o *stubDirectOutbound) ListenPacket(ctx context.Context, destination M.Socksaddr) (net.PacketConn, error) {
	return nil, o.dialErr
}

type stubRuleNameProvider struct {
	ruleName string
}

func (p *stubRuleNameProvider) GetCandidates(poolTag string) []string         { return nil }
func (p *stubRuleNameProvider) GetOutbound(nodeID string) (adapter.Outbound, bool) { return nil, false }
func (p *stubRuleNameProvider) IsSidecar(nodeID string) bool                  { return false }
func (p *stubRuleNameProvider) ResolveRuleNameFromContext(ctx context.Context) string {
	return p.ruleName
}

// TestFailureMonitor_PopulatesOriginalRuleAndDirectEWMA verifies direct/pool failure events carry OriginalRule and successful direct dials update DirectEWMA.
func TestFailureMonitor_PopulatesOriginalRuleAndDirectEWMA(t *testing.T) {
	fm := telemetry.NewFailureMonitor(16)
	tr := telemetry.NewTracker()
	provider := &stubRuleNameProvider{ruleName: "大陆直连"}

	// 1. Direct failure must populate OriginalRule.
	failOb := &blockerOutbound{
		Outbound: &stubDirectOutbound{tag: "direct", dialErr: io.EOF},
		fm:       fm,
		tracker:  tr,
		provider: provider,
	}
	ctx := adapter.WithContext(context.Background(), &adapter.InboundContext{
		RouteRule: "rule_set=[geosite-cn]",
	})
	_, _ = failOb.DialContext(ctx, "tcp", M.Socksaddr{Fqdn: "registry.npmjs.org", Port: 443})

	failures := fm.ListUnresolved()
	if len(failures) != 1 || failures[0].OriginalRule != "大陆直连" {
		t.Fatalf("expected direct failure OriginalRule=%q, got %+v", "大陆直连", failures)
	}

	// 2. Pool failure with no candidates must populate OriginalRule.
	pool := NewPoolOutbound(PoolOutboundOptions{
		Tag:            "PROXY_TAG:AI",
		PoolTag:        "AI",
		FailureMonitor: fm,
		NodeProvider:   &stubRuleNameProvider{ruleName: "AI 服务"},
	})
	_, _ = pool.DialContext(ctx, "tcp", M.Socksaddr{Fqdn: "api.anthropic.com", Port: 443})
	failures = fm.ListUnresolved()
	if len(failures) != 2 || failures[0].OriginalRule != "AI 服务" {
		t.Fatalf("expected pool failure OriginalRule=%q, got %+v", "AI 服务", failures)
	}

	// 3. Successful direct dial records DirectEWMA without polluting proxy nodes.
	okOb := &blockerOutbound{
		Outbound: &stubDirectOutbound{tag: "direct"},
		fm:       fm,
		tracker:  tr,
		provider: provider,
	}
	conn, err := okOb.DialContext(ctx, "tcp", M.Socksaddr{Fqdn: "example.cn", Port: 443})
	if err != nil {
		t.Fatalf("unexpected direct dial error: %v", err)
	}
	_ = conn.Close()
	if tr.GetDirectEWMA("direct") <= 0 {
		t.Fatalf("expected positive direct EWMA after successful direct dial")
	}
}

// TestTrafficConnectionTracker_RecordsDomainWithPrecedenceAndIPFallback verifies domain attribution prefers sniffed Domain over Destination.Fqdn and falls back to destination IP across TCP, UDP, and TUN flows.
func TestTrafficConnectionTracker_RecordsDomainWithPrecedenceAndIPFallback(t *testing.T) {
	stats := telemetry.NewTrafficStats()
	aiRule := &stubRule{text: "rule_set=[geosite-openai]"}
	tracker := newTrafficConnectionTracker(stats, map[adapter.Rule]RouteRuleMeta{
		aiRule: {LaneID: "preset-ai-services", RuleName: "AI 服务", Kind: "user"},
	})

	// 1. TCP with both sniffed Domain and Destination.Fqdn: sniffed Domain wins.
	c1, s1 := net.Pipe()
	defer s1.Close()
	metaTCP := adapter.InboundContext{
		Source:      M.SocksaddrFrom(netip.MustParseAddr("127.0.0.1"), 54001),
		Domain:      "API.OpenAI.COM.",
		Destination: M.Socksaddr{Fqdn: "fallback.example.com", Port: 443},
	}
	wTCP := tracker.RoutedConnection(context.Background(), c1, metaTCP, aiRule, nil)
	go func() {
		sink := make([]byte, 16)
		_, _ = io.ReadFull(s1, sink)
	}()
	if _, err := wTCP.Write([]byte("0123456789abcdef")); err != nil {
		t.Fatalf("tcp write failed: %v", err)
	}
	_ = wTCP.Close()

	// 2. UDP with Destination.Fqdn only: Fqdn is recorded.
	pkt := &stubPacketConn{readPayload: []byte("123456")}
	metaUDP := adapter.InboundContext{
		Source:      M.SocksaddrFrom(netip.MustParseAddr("127.0.0.1"), 54002),
		Destination: M.Socksaddr{Fqdn: "dns.google", Port: 443},
	}
	wUDP := tracker.RoutedPacketConnection(context.Background(), pkt, metaUDP, nil, nil)
	b := buf.NewSize(32)
	defer b.Release()
	if _, err := wUDP.ReadPacket(b); err != nil {
		t.Fatalf("udp read failed: %v", err)
	}
	_ = wUDP.Close()

	// 3. TUN flow with raw destination IP only: IP string is recorded.
	metaFlow := adapter.InboundContext{
		Source:      M.SocksaddrFrom(netip.MustParseAddr("127.0.0.1"), 54003),
		Destination: M.SocksaddrFrom(netip.MustParseAddr("8.8.8.8"), 53),
	}
	ft := tracker.RoutedFlow(context.Background(), metaFlow, nil, nil)
	ft.FlowEstablished()
	ft.CountForward(120)
	ft.CountReverse(280)
	ft.CloseFlow(tun.FlowCloseReason(0))

	hist := stats.DomainHistory(1)
	if len(hist.Domains) != 3 {
		t.Fatalf("expected 3 domain entries, got %+v", hist.Domains)
	}
	byDom := make(map[string]telemetry.DomainTrafficItem, len(hist.Domains))
	for _, d := range hist.Domains {
		byDom[d.Domain] = d
	}
	if got := byDom["api.openai.com"]; got.Download != 16 || got.PrimaryLaneID != "preset-ai-services" {
		t.Fatalf("unexpected api.openai.com stats: %+v", got)
	}
	if got := byDom["dns.google"]; got.Upload != 6 || got.PrimaryLaneID != telemetry.LaneIDFinal {
		t.Fatalf("unexpected dns.google stats: %+v", got)
	}
	if got := byDom["8.8.8.8"]; got.Download != 280 || got.Upload != 120 {
		t.Fatalf("unexpected 8.8.8.8 stats: %+v", got)
	}
}

type stubFlowHandle struct {
	closed int
}

func (h *stubFlowHandle) CloseFlow() { h.closed++ }

// TestTrafficConnectionTracker_ForceCloseActiveConns verifies closing TCP, UDP, and TUN flows through TrafficStats.CloseActiveConn and CloseAllActiveConns.
func TestTrafficConnectionTracker_ForceCloseActiveConns(t *testing.T) {
	stats := telemetry.NewTrafficStats()
	tracker := newTrafficConnectionTracker(stats, nil)
	tracker.nodeNameResolver = func(id string) string {
		if id == "node-jp" {
			return "JP-Tokyo-01"
		}
		return id
	}
	tracker.chainedWarpChecker = func(id string) bool { return id == "node-jp" }

	// 1. TCP connection with resolved node + WARP suffix.
	c1, s1 := net.Pipe()
	defer s1.Close()
	wTCP := tracker.RoutedConnection(context.Background(), c1, adapter.InboundContext{
		Source:      M.SocksaddrFrom(netip.MustParseAddr("127.0.0.1"), 54010),
		Domain:      "api.openai.com",
		Destination: M.SocksaddrFrom(netip.MustParseAddr("104.18.32.47"), 443),
	}, nil, &stubDirectOutbound{tag: "node-jp"})

	// 2. UDP packet connection.
	pkt := &stubPacketConn{}
	_ = tracker.RoutedPacketConnection(context.Background(), pkt, adapter.InboundContext{
		Source:      M.SocksaddrFrom(netip.MustParseAddr("127.0.0.1"), 54011),
		Destination: M.Socksaddr{Fqdn: "quic.example.com", Port: 443},
	}, nil, &stubDirectOutbound{tag: "direct"})

	// 3. TUN flow with FlowHandle attached.
	fh := &stubFlowHandle{}
	ft := tracker.RoutedFlow(context.Background(), adapter.InboundContext{
		Network:     "tcp",
		Source:      M.SocksaddrFrom(netip.MustParseAddr("127.0.0.1"), 54012),
		Destination: M.SocksaddrFrom(netip.MustParseAddr("1.1.1.1"), 443),
	}, nil, &stubDirectOutbound{tag: "direct"})
	ft.AttachFlow(fh)
	ft.FlowEstablished()

	snaps := stats.ActiveConnsSnapshot()
	if len(snaps) != 3 {
		t.Fatalf("expected 3 active conns, got %d", len(snaps))
	}

	// Verify node ID, display name, DestIP, and WARP chaining resolution on tracked conns, then close TCP individually.
	var tcpID uint64
	for _, s := range snaps {
		if s.Target == "api.openai.com" {
			tcpID = s.ID
			if s.OutboundNodeID != "node-jp" || !s.ChainedWarp || s.OutboundLabel != "JP-Tokyo-01 → WARP" || s.DestIP != "104.18.32.47" || s.Port != 443 || !s.CanClose {
				t.Fatalf("unexpected TCP active conn metadata: %+v", s)
			}
		} else if s.Target == "1.1.1.1" {
			if s.DestIP != "1.1.1.1" || s.OutboundNodeID != "direct" || s.ChainedWarp {
				t.Fatalf("unexpected TUN flow metadata: %+v", s)
			}
		} else if s.DestIP != "" || s.OutboundNodeID != "direct" || s.ChainedWarp {
			t.Fatalf("expected direct outbound metadata without DestIP on FQDN UDP conn, got %+v", s)
		}
	}
	if tcpID == 0 || !stats.CloseActiveConn(tcpID) {
		t.Fatalf("expected CloseActiveConn on TCP conn to succeed")
	}
	if _, err := wTCP.Write([]byte("x")); err == nil {
		t.Fatalf("expected underlying TCP conn to be closed after CloseActiveConn")
	}

	// Close remaining UDP + TUN flow via CloseAllActiveConns.
	if n := stats.CloseAllActiveConns(); n != 2 {
		t.Fatalf("expected CloseAllActiveConns to close 2 remaining conns, got %d", n)
	}
	if !pkt.closed || fh.closed != 1 {
		t.Fatalf("expected UDP pkt closed (%v) and TUN FlowHandle closed once (%d)", pkt.closed, fh.closed)
	}
	if got := len(stats.ActiveConnsSnapshot()); got != 0 {
		t.Fatalf("expected 0 active conns after CloseAllActiveConns, got %d", got)
	}
}

// Regression: unresolved local TUN connections have non-loopback TUN source IPs (172.19.0.1 /
// fdfe:dcba:9876::1) and were previously misclassified as remote LAN clients instead of System.
func TestResolveAppNameFromMetadata_TunLocalVsRemoteLAN(t *testing.T) {
	cases := []struct {
		name string
		meta adapter.InboundContext
		want string
	}{
		{
			name: "tun inbound with TUN IPv4 source falls back to System",
			meta: adapter.InboundContext{
				Inbound:     "tun-in",
				InboundType: "tun",
				Source:      M.SocksaddrFrom(netip.MustParseAddr("172.19.0.1"), 51234),
			},
			want: telemetry.AppNameSystem,
		},
		{
			name: "tun inbound with host LAN IPv4 source falls back to System",
			meta: adapter.InboundContext{
				Inbound:     "tun-in",
				InboundType: "tun",
				Source:      M.SocksaddrFrom(netip.MustParseAddr("192.168.0.107"), 51235),
			},
			want: telemetry.AppNameSystem,
		},
		{
			name: "TUN IPv6 source without inbound tag falls back to System",
			meta: adapter.InboundContext{
				Source: M.SocksaddrFrom(netip.MustParseAddr("fdfe:dcba:9876::1"), 51236),
			},
			want: telemetry.AppNameSystem,
		},
		{
			name: "mixed inbound from remote LAN client stays LAN",
			meta: adapter.InboundContext{
				Inbound:     "mixed-in",
				InboundType: "mixed",
				Source:      M.SocksaddrFrom(netip.MustParseAddr("192.168.0.105"), 40000),
			},
			want: telemetry.AppNameLAN,
		},
		{
			name: "mixed inbound from Tailnet client stays LAN",
			meta: adapter.InboundContext{
				Inbound:     "tailnet-mixed-in",
				InboundType: "mixed",
				Source:      M.SocksaddrFrom(netip.MustParseAddr("100.89.64.20"), 40001),
			},
			want: telemetry.AppNameLAN,
		},
		{
			name: "tun inbound with resolved process keeps process name",
			meta: adapter.InboundContext{
				Inbound:     "tun-in",
				InboundType: "tun",
				Source:      M.SocksaddrFrom(netip.MustParseAddr("172.19.0.1"), 51237),
				ProcessInfo: &adapter.ConnectionOwner{ProcessPath: "/Applications/Safari.app/Contents/MacOS/Safari"},
			},
			want: "Safari",
		},
	}

	for _, tc := range cases {
		if got := resolveAppNameFromMetadata(tc.meta); got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.name, got, tc.want)
		}
	}
}

// Verifies Engine.UpdateRuleNames hot-updates rule display names for both context resolution
// and TrafficConnectionTracker without restarting the engine, preserving rule priority order.
func TestEngine_UpdateRuleNames_HotUpdatesResolverAndTracker(t *testing.T) {
	stats := telemetry.NewTrafficStats()
	highRule := &stubRule{text: "domain_suffix=[openai.com]"}
	lowRule := &stubRule{text: "domain_suffix=[openai.com]"}
	blockRule := &stubRule{text: "domain_suffix=[ads.example.com]"}
	eng := &Engine{
		trafficStats: stats,
		ruleMetas: []RouteRuleMeta{
			{LaneID: "rule-high", RuleName: "Old High Rule", Kind: "user"},
			{LaneID: "rule-low", RuleName: "Old Low Rule", Kind: "user"},
			{LaneID: "rule-block", RuleName: "Old Block Rule", Kind: "block"},
		},
	}
	eng.indexCompiledRules([]adapter.Rule{highRule, lowRule, blockRule})
	eng.trafficTracker = newTrafficConnectionTracker(stats, eng.ruleIndex)

	ctxWithRule := adapter.WithContext(context.Background(), &adapter.InboundContext{
		RouteRule: highRule.String(),
	})
	if got := eng.ResolveRuleNameFromContext(ctxWithRule); got != "Old High Rule" {
		t.Fatalf("initial ResolveRuleNameFromContext = %q, want %q", got, "Old High Rule")
	}

	eng.UpdateRuleNames([]routing.Rule{
		{ID: "rule-high", Name: "Renamed High Rule", Enabled: true},
		{ID: "rule-low", Name: "Renamed Low Rule", Enabled: true},
		{ID: "rule-block", Name: "Renamed Block Rule", Enabled: true},
	})

	if got := eng.ResolveRuleNameFromContext(ctxWithRule); got != "Renamed High Rule" {
		t.Fatalf("after UpdateRuleNames ResolveRuleNameFromContext = %q, want %q", got, "Renamed High Rule")
	}
	ctxWithBlock := adapter.WithContext(context.Background(), &adapter.InboundContext{
		RouteRule: blockRule.String(),
	})
	if got := eng.ResolveRuleNameFromContext(ctxWithBlock); got != "Renamed Block Rule" {
		t.Fatalf("after UpdateRuleNames block rule ResolveRuleNameFromContext = %q, want %q", got, "Renamed Block Rule")
	}
	if meta := eng.trafficTracker.resolveMeta(highRule, nil); meta.RuleName != "Renamed High Rule" {
		t.Fatalf("after UpdateRuleNames tracker highRule meta.RuleName = %q, want %q", meta.RuleName, "Renamed High Rule")
	}
	if meta := eng.trafficTracker.resolveMeta(lowRule, nil); meta.RuleName != "Renamed Low Rule" {
		t.Fatalf("after UpdateRuleNames tracker lowRule meta.RuleName = %q, want %q", meta.RuleName, "Renamed Low Rule")
	}
	if meta := eng.trafficTracker.resolveMeta(blockRule, nil); meta.RuleName != "Renamed Block Rule" {
		t.Fatalf("after UpdateRuleNames tracker blockRule meta.RuleName = %q, want %q", meta.RuleName, "Renamed Block Rule")
	}
}



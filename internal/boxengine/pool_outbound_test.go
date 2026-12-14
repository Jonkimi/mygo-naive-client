package boxengine

import (
	"context"
	"errors"
	"net"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"naive-client/internal/blocker"
	"naive-client/internal/config"
	"naive-client/internal/routing"
	"naive-client/internal/telemetry"

	"github.com/sagernet/sing-box/adapter"
	"github.com/sagernet/sing/common/bufio"
	M "github.com/sagernet/sing/common/metadata"
)

// mockOutbound simulates an adapter.Outbound for unit testing PoolOutbound.
type mockOutbound struct {
	tag     string
	dialErr error
	dialed  int
}

func (m *mockOutbound) Type() string         { return "mock" }
func (m *mockOutbound) Tag() string          { return m.tag }
func (m *mockOutbound) Network() []string    { return []string{"tcp", "udp"} }
func (m *mockOutbound) Dependencies() []string { return nil }

func (m *mockOutbound) DialContext(ctx context.Context, network string, destination M.Socksaddr) (net.Conn, error) {
	m.dialed++
	if m.dialErr != nil {
		return nil, m.dialErr
	}
	// Return mock connection (pipe)
	c1, _ := net.Pipe()
	return c1, nil
}

func (m *mockOutbound) ListenPacket(ctx context.Context, destination M.Socksaddr) (net.PacketConn, error) {
	if m.dialErr != nil {
		return nil, m.dialErr
	}
	return nil, errors.New("mock packet conn not implemented")
}

type testNodeProvider struct {
	candidates map[string][]string
	nodes      map[string]adapter.Outbound
	sidecars   map[string]bool
}

func (p *testNodeProvider) GetCandidates(tag string) []string {
	return p.candidates[tag]
}

func (p *testNodeProvider) GetOutbound(nodeID string) (adapter.Outbound, bool) {
	ob, ok := p.nodes[nodeID]
	return ob, ok
}

func (p *testNodeProvider) IsSidecar(nodeID string) bool {
	if p.sidecars != nil {
		return p.sidecars[nodeID]
	}
	return false
}

// Tests that PoolOutbound selects candidate using tracker and fails over when primary candidate fails.
func TestPoolOutbound_DialAndFailover(t *testing.T) {
	tracker := telemetry.NewTracker()
	fm := telemetry.NewFailureMonitor(100)

	nodeA := &mockOutbound{tag: "node-a", dialErr: errors.New("connection refused")}
	nodeB := &mockOutbound{tag: "node-b", dialErr: nil}

	provider := &testNodeProvider{
		candidates: map[string][]string{
			"PROXY_POOL": {"node-a", "node-b"},
		},
		nodes: map[string]adapter.Outbound{
			"node-a": nodeA,
			"node-b": nodeB,
		},
	}

	pool := NewPoolOutbound(PoolOutboundOptions{
		Tag:            "PROXY_POOL",
		PoolTag:        "",
		Tracker:        tracker,
		FailureMonitor: fm,
		NodeProvider:   provider,
	})

	dest := M.ParseSocksaddr("chat.openai.com:443")
	conn, err := pool.DialContext(context.Background(), "tcp", dest)
	if err != nil {
		t.Fatalf("expected dial to succeed via failover to node-b, got error: %v", err)
	}
	if conn != nil {
		_ = conn.Close()
	}

	// node-a should have been attempted first and failed
	if nodeA.dialed != 1 {
		t.Errorf("expected node-a to be dialed 1 time, got %d", nodeA.dialed)
	}
	// node-b should have been dialed and succeeded
	if nodeB.dialed != 1 {
		t.Errorf("expected node-b to be dialed 1 time, got %d", nodeB.dialed)
	}

	// Affinity table should now prefer node-b for openai.com
	best, _, ok := tracker.PeekBest([]string{"node-a", "node-b"}, "api.openai.com")
	if !ok || best != "node-b" {
		t.Errorf("expected sticky affinity to lock to node-b, got %s (ok=%v)", best, ok)
	}
}

// Tests that when all candidates fail, PoolOutbound reports failure to FailureMonitor.
func TestPoolOutbound_AllCandidatesFail(t *testing.T) {
	tracker := telemetry.NewTracker()
	fm := telemetry.NewFailureMonitor(100)

	nodeA := &mockOutbound{tag: "node-a", dialErr: errors.New("dial timeout")}
	nodeB := &mockOutbound{tag: "node-b", dialErr: errors.New("connection reset")}

	provider := &testNodeProvider{
		candidates: map[string][]string{
			"PROXY_POOL": {"node-a", "node-b"},
		},
		nodes: map[string]adapter.Outbound{
			"node-a": nodeA,
			"node-b": nodeB,
		},
	}

	pool := NewPoolOutbound(PoolOutboundOptions{
		Tag:            "PROXY_POOL",
		PoolTag:        "",
		Tracker:        tracker,
		FailureMonitor: fm,
		NodeProvider:   provider,
	})

	dest := M.ParseSocksaddr("blocked.com:443")
	conn, err := pool.DialContext(context.Background(), "tcp", dest)
	if err == nil {
		if conn != nil {
			_ = conn.Close()
		}
		t.Fatalf("expected error when all candidates fail")
	}

	// FailureMonitor should have captured 1 failure event for blocked.com
	list := fm.List()
	if len(list) != 1 {
		t.Fatalf("expected 1 captured failure, got %d", len(list))
	}
	if list[0].Target != "blocked.com" {
		t.Errorf("expected target blocked.com, got %s", list[0].Target)
	}
	if list[0].Category != telemetry.FailureProxy {
		t.Errorf("expected FailureProxy category, got %v", list[0].Category)
	}
}

// Regression test: sidecar nodes (running over local loopback socks5) pass rtt=0 to tracker
// so local IPC connect time does not overwrite real EWMA latency with 1ms.
func TestPoolOutbound_SidecarZeroRTT(t *testing.T) {
	tracker := telemetry.NewTracker()
	// Pre-seed real probe latency
	tracker.RecordProbe("sidecar-node", 95*time.Millisecond)

	node := &mockOutbound{tag: "node-sidecar-node", dialErr: nil}
	provider := &testNodeProvider{
		candidates: map[string][]string{
			"PROXY_POOL": {"sidecar-node"},
		},
		nodes: map[string]adapter.Outbound{
			"sidecar-node": node,
		},
		sidecars: map[string]bool{
			"sidecar-node": true,
		},
	}

	pool := NewPoolOutbound(PoolOutboundOptions{
		Tag:          "PROXY_POOL",
		Tracker:      tracker,
		NodeProvider: provider,
	})

	dest := M.ParseSocksaddr("openai.com:443")
	conn, err := pool.DialContext(context.Background(), "tcp", dest)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	if conn != nil {
		_ = conn.Close()
	}

	sc := tracker.GetScore("sidecar-node")
	if sc.EWMA != 95*time.Millisecond {
		t.Fatalf("expected sidecar EWMA preserved at 95ms, got %v", sc.EWMA)
	}
}

// Tests that real business traffic on sidecar nodes measures first-packet RTT and updates tracker EWMA and triggers UI callback.
func TestFirstRTTConn_SingBufioCopyRealTCP(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()

	var rttReported time.Duration
	var rttMu sync.Mutex

	// Remote target server
	go func() {
		sConn, err := ln.Accept()
		if err != nil {
			return
		}
		defer sConn.Close()
		buf := make([]byte, 4)
		_, _ = sConn.Read(buf)
		time.Sleep(30 * time.Millisecond)
		_, _ = sConn.Write([]byte("pong"))
	}()

	clientConn, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer clientConn.Close()

	wrapped := wrapFirstRTTConn(clientConn, func(rtt time.Duration, _ bool, _ error) {
		rttMu.Lock()
		rttReported = rtt
		rttMu.Unlock()
	})

	// Inbound connection from curl / client
	inLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer inLn.Close()

	curlErrCh := make(chan error, 1)
	go func() {
		curlConn, err := net.Dial("tcp", inLn.Addr().String())
		if err != nil {
			curlErrCh <- err
			return
		}
		defer curlConn.Close()
		if _, err := curlConn.Write([]byte("ping")); err != nil {
			curlErrCh <- err
			return
		}
		buf := make([]byte, 4)
		if _, err := curlConn.Read(buf); err != nil {
			curlErrCh <- err
			return
		}
		curlErrCh <- nil
	}()

	inConn, err := inLn.Accept()
	if err != nil {
		t.Fatal(err)
	}
	defer inConn.Close()

	// Sing-box pipes inConn -> wrapped and wrapped -> inConn
	go func() {
		_, _ = bufio.Copy(wrapped, inConn)
	}()
	_, _ = bufio.Copy(inConn, wrapped)

	if err := <-curlErrCh; err != nil {
		t.Fatalf("curl err: %v", err)
	}

	rttMu.Lock()
	rtt := rttReported
	rttMu.Unlock()

	t.Logf("RTT reported: %v", rtt)
	if rtt < 20*time.Millisecond || rtt > 100*time.Millisecond {
		t.Fatalf("expected RTT around 30ms, got %v", rtt)
	}
}

func TestPoolOutbound_SidecarFirstPacketTTFBUpdatesTracker(t *testing.T) {
	tracker := telemetry.NewTracker()
	var uiUpdated int
	var uiMu sync.Mutex

	cClient, cServer := net.Pipe()

	customMock := &customMockOutbound{
		tag:  "node-sidecar",
		conn: cClient,
	}

	provider := &testNodeProvider{
		candidates: map[string][]string{
			"PROXY_POOL": {"sidecar-node"},
		},
		nodes: map[string]adapter.Outbound{
			"sidecar-node": customMock,
		},
		sidecars: map[string]bool{
			"sidecar-node": true,
		},
	}

	pool := NewPoolOutbound(PoolOutboundOptions{
		Tag:          "PROXY_POOL",
		Tracker:      tracker,
		NodeProvider: provider,
		OnTelemetryUpdate: func() {
			uiMu.Lock()
			uiUpdated++
			uiMu.Unlock()
		},
	})

	dest := M.ParseSocksaddr("api.openai.com:443")
	conn, err := pool.DialContext(context.Background(), "tcp", dest)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer conn.Close()

	// Server goroutine to simulate remote endpoint echo with artificial delay
	serverErrCh := make(chan error, 1)
	go func() {
		defer cServer.Close()
		buf := make([]byte, 5)
		if _, err := cServer.Read(buf); err != nil {
			serverErrCh <- err
			return
		}
		time.Sleep(25 * time.Millisecond)
		if _, err := cServer.Write([]byte("pong!")); err != nil {
			serverErrCh <- err
			return
		}
		serverErrCh <- nil
	}()

	// Client sends request and reads response
	if _, err := conn.Write([]byte("ping!")); err != nil {
		t.Fatalf("write: %v", err)
	}
	resp := make([]byte, 5)
	if _, err := conn.Read(resp); err != nil {
		t.Fatalf("read: %v", err)
	}
	if string(resp) != "pong!" {
		t.Fatalf("unexpected resp: %s", string(resp))
	}
	if err := <-serverErrCh; err != nil {
		t.Fatalf("server error: %v", err)
	}

	sc := tracker.GetScore("sidecar-node")
	if sc.EWMA < 20*time.Millisecond || sc.EWMA > 100*time.Millisecond {
		t.Fatalf("expected EWMA around 25ms from real traffic RTT, got %v", sc.EWMA)
	}
	if sc.TotalDials != 1 || sc.SuccessfulDials != 1 {
		t.Fatalf("expected exactly 1 dial recorded (not double-counted with loopback connect), got %d/%d", sc.SuccessfulDials, sc.TotalDials)
	}

	uiMu.Lock()
	count := uiUpdated
	uiMu.Unlock()
	if count == 0 {
		t.Fatalf("expected OnTelemetryUpdate to be called on traffic RTT sample")
	}
}

// Regression test: previously, sidecar loopback DialContext always recorded err=nil on 127.0.0.1 connect
// and firstRTTConn ignored read errors/premature closes before the first response byte, leaving sidecar
// SuccessRate permanently at 100% and preventing CircuitBreaker from ever tripping on remote blackholes.
func TestPoolOutbound_SidecarRemoteFailureAndCircuitBreaker(t *testing.T) {
	tracker := telemetry.NewTracker()
	tracker.RecordProbe("sidecar-bad", 50*time.Millisecond)
	tracker.RecordProbe("sidecar-good", 600*time.Millisecond)

	// sidecar-bad accepts local loopback connections, but remote tunnel either EOFs or hangs until client closes
	badOutbound := &funcMockOutbound{
		tag: "node-sidecar-bad",
		dialFn: func() (net.Conn, error) {
			cClient, cServer := net.Pipe()
			go func() {
				buf := make([]byte, 64)
				_, _ = cServer.Read(buf)
				// Simulate remote proxy tunnel closing without sending any response byte
				_ = cServer.Close()
			}()
			return cClient, nil
		},
	}
	goodOutbound := &funcMockOutbound{
		tag: "node-sidecar-good",
		dialFn: func() (net.Conn, error) {
			cClient, cServer := net.Pipe()
			go func() {
				defer cServer.Close()
				buf := make([]byte, 64)
				_, _ = cServer.Read(buf)
				time.Sleep(10 * time.Millisecond)
				_, _ = cServer.Write([]byte("ok"))
			}()
			return cClient, nil
		},
	}

	provider := &testNodeProvider{
		candidates: map[string][]string{
			"PROXY_POOL": {"sidecar-bad", "sidecar-good"},
		},
		nodes: map[string]adapter.Outbound{
			"sidecar-bad":  badOutbound,
			"sidecar-good": goodOutbound,
		},
		sidecars: map[string]bool{
			"sidecar-bad":  true,
			"sidecar-good": true,
		},
	}

	pool := NewPoolOutbound(PoolOutboundOptions{
		Tag:          "PROXY_POOL",
		Tracker:      tracker,
		NodeProvider: provider,
	})

	dest := M.ParseSocksaddr("cp.cloudflare.com:443")

	// 1. First two requests to distinct domains fail via remote EOF before first response byte
	failDomains := []string{"site1.com:443", "site2.com:443"}
	for i, d := range failDomains {
		conn, err := pool.DialContext(context.Background(), "tcp", M.ParseSocksaddr(d))
		if err != nil {
			t.Fatalf("attempt %d dial: %v", i, err)
		}
		_, _ = conn.Write([]byte("HEAD /generate_204 HTTP/1.1\r\n\r\n"))
		buf := make([]byte, 16)
		_, readErr := conn.Read(buf)
		if readErr == nil {
			t.Fatalf("attempt %d expected read error from EOF tunnel", i)
		}
		_ = conn.Close()
	}

	scBad := tracker.GetScore("sidecar-bad")
	if scBad.ConsecutiveFailures != 2 || scBad.SuccessRate >= 1.0 {
		t.Fatalf("expected 2 consecutive failures and SuccessRate < 100%%, got %+v", scBad)
	}

	// 2. Third request hangs on remote side and client times out & closes conn before receiving first byte
	badOutbound.dialFn = func() (net.Conn, error) {
		cClient, cServer := net.Pipe()
		go func() {
			buf := make([]byte, 64)
			_, _ = cServer.Read(buf)
			// Hang without replying until client closes
		}()
		return cClient, nil
	}
	conn3, err := pool.DialContext(context.Background(), "tcp", M.ParseSocksaddr("other.com:443"))
	if err != nil {
		t.Fatalf("attempt 3 dial: %v", err)
	}
	_, _ = conn3.Write([]byte("ClientHello"))
	// Client gives up waiting and closes connection before any byte is read
	_ = conn3.Close()

	scBadAfter3 := tracker.GetScore("sidecar-bad")
	if !scBadAfter3.IsBroken || scBadAfter3.ConsecutiveFailures != 3 {
		t.Fatalf("expected sidecar-bad circuit breaker tripped after 3 remote failures, got %+v", scBadAfter3)
	}

	// 3. Next request must automatically route to sidecar-good because sidecar-bad is now broken
	conn4, err := pool.DialContext(context.Background(), "tcp", dest)
	if err != nil {
		t.Fatalf("attempt 4 dial: %v", err)
	}
	defer conn4.Close()
	_, _ = conn4.Write([]byte("ping"))
	resp := make([]byte, 2)
	if _, err := conn4.Read(resp); err != nil || string(resp) != "ok" {
		t.Fatalf("expected failover to healthy sidecar-good returning 'ok', got %q (err=%v)", string(resp), err)
	}
}

type funcMockOutbound struct {
	tag            string
	dialFn         func() (net.Conn, error)
	dialDestFn     func(ctx context.Context, network string, destination M.Socksaddr) (net.Conn, error)
	listenPacketFn func(ctx context.Context, destination M.Socksaddr) (net.PacketConn, error)
}

func (m *funcMockOutbound) Type() string           { return "func-mock" }
func (m *funcMockOutbound) Tag() string            { return m.tag }
func (m *funcMockOutbound) Network() []string      { return []string{"tcp", "udp"} }
func (m *funcMockOutbound) Dependencies() []string { return nil }
func (m *funcMockOutbound) DialContext(ctx context.Context, network string, destination M.Socksaddr) (net.Conn, error) {
	if m.dialDestFn != nil {
		return m.dialDestFn(ctx, network, destination)
	}
	return m.dialFn()
}
func (m *funcMockOutbound) ListenPacket(ctx context.Context, destination M.Socksaddr) (net.PacketConn, error) {
	if m.listenPacketFn != nil {
		return m.listenPacketFn(ctx, destination)
	}
	return nil, errors.New("not implemented")
}

type customMockOutbound struct {
	tag  string
	conn net.Conn
}

func (m *customMockOutbound) Type() string                                                  { return "custom" }
func (m *customMockOutbound) Tag() string                                                   { return m.tag }
func (m *customMockOutbound) Network() []string                                             { return []string{"tcp", "udp"} }
func (m *customMockOutbound) Dependencies() []string                                        { return nil }
func (m *customMockOutbound) DialContext(ctx context.Context, network string, destination M.Socksaddr) (net.Conn, error) {
	return m.conn, nil
}
func (m *customMockOutbound) ListenPacket(ctx context.Context, destination M.Socksaddr) (net.PacketConn, error) {
	return nil, errors.New("not implemented")
}

// Tests that when a connection encounters EOF/failure, the Blocker QueryLogger entry is annotated with the failure reason.
func TestPoolOutbound_AnnotatesFailureOnLogEntry(t *testing.T) {
	bl := blocker.NewEngine(blocker.Options{})
	bl.Logger().SetDedupWindow(0)

	// Pre-record Gateway connection entry and bind client source address
	logID := bl.Logger().RecordWithChain("api.test.com", blocker.SourceGateway, blocker.VerdictAllowed, "", "final -> PROXY_POOL -> test-node")
	bl.Logger().BindSourceConn("127.0.0.1:54321", logID)

	clientConn, serverConn := net.Pipe()
	defer clientConn.Close()

	provider := &testNodeProvider{
		candidates: map[string][]string{
			"PROXY_POOL": {"test-node"},
		},
		nodes: map[string]adapter.Outbound{
			"test-node": &customMockOutbound{
				tag:  "test-node",
				conn: clientConn,
			},
		},
		sidecars: map[string]bool{
			"test-node": true,
		},
	}

	poolOb := NewPoolOutbound(PoolOutboundOptions{
		Tag:          "PROXY_POOL",
		PoolTag:      "PROXY_POOL",
		NodeProvider: provider,
		Blocker:      bl,
	})

	inboundCtx := &adapter.InboundContext{
		Source: M.ParseSocksaddr("127.0.0.1:54321"),
	}
	ctx := adapter.WithContext(context.Background(), inboundCtx)
	dest := M.ParseSocksaddr("api.test.com:443")
	conn, err := poolOb.DialContext(ctx, "tcp", dest)
	if err != nil {
		t.Fatalf("DialContext failed: %v", err)
	}

	// Write request from client side
	go func() {
		_, _ = conn.Write([]byte("GET / HTTP/1.1\r\n\r\n"))
	}()

	// Server reads request and immediately closes with EOF without responding
	buf := make([]byte, 64)
	_, _ = serverConn.Read(buf)
	_ = serverConn.Close()

	// Read on client side triggers io.EOF
	_, readErr := conn.Read(make([]byte, 64))
	if readErr == nil {
		t.Fatalf("expected EOF error on read")
	}

	// Check that QueryLogger was annotated with (远端断开: EOF)
	entries := bl.Logger().GetEntries(10)
	if len(entries) == 0 {
		t.Fatalf("expected log entries")
	}
	if entries[0].Error != "远端断开: EOF" {
		t.Errorf("expected entry error %q, got %q", "远端断开: EOF", entries[0].Error)
	}
}

// Tests that when no nodes are active/running (candidates=0), the Gateway log entry is annotated with (节点未启动).
func TestPoolOutbound_NoActiveNodesAnnotatesFailure(t *testing.T) {
	bl := blocker.NewEngine(blocker.Options{})
	bl.Logger().SetDedupWindow(0)

	logID := bl.Logger().RecordWithChain("unreachable.com", blocker.SourceGateway, blocker.VerdictAllowed, "", "domain_suffix(unreachable.com) -> PROXY_POOL")
	bl.Logger().BindSourceConn("127.0.0.1:56789", logID)

	provider := &testNodeProvider{
		candidates: map[string][]string{
			"PROXY_POOL": nil, // No running nodes!
		},
		nodes: make(map[string]adapter.Outbound),
	}

	poolOb := NewPoolOutbound(PoolOutboundOptions{
		Tag:          "PROXY_POOL",
		PoolTag:      "PROXY_POOL",
		NodeProvider: provider,
		Blocker:      bl,
	})

	inboundCtx := &adapter.InboundContext{
		Source: M.ParseSocksaddr("127.0.0.1:56789"),
	}
	ctx := adapter.WithContext(context.Background(), inboundCtx)
	dest := M.ParseSocksaddr("unreachable.com:443")
	_, err := poolOb.DialContext(ctx, "tcp", dest)
	if err == nil {
		t.Fatalf("expected DialContext to return error when candidates=0")
	}

	entries := bl.Logger().GetEntries(10)
	if len(entries) == 0 {
		t.Fatalf("expected log entries")
	}
	if entries[0].Error != "节点未启动" {
		t.Errorf("expected entry error %q, got %q", "节点未启动", entries[0].Error)
	}
}

// Tests that on successful First RTT, PoolOutbound annotates the Gateway log entry with duration.
func TestPoolOutbound_RecordsDurationOnLogEntry(t *testing.T) {
	bl := blocker.NewEngine(blocker.Options{})
	bl.Logger().SetDedupWindow(0)

	logID := bl.Logger().RecordWithChain("example.com", blocker.SourceGateway, blocker.VerdictAllowed, "", "final -> PROXY_POOL -> test-node")
	bl.Logger().BindSourceConn("127.0.0.1:54321", logID)

	clientConn, serverConn := net.Pipe()
	defer clientConn.Close()

	done := make(chan struct{})
	go func() {
		defer close(done)
		defer serverConn.Close()
		buf := make([]byte, 64)
		_, _ = serverConn.Read(buf)
		time.Sleep(10 * time.Millisecond)
		_, _ = serverConn.Write([]byte("HTTP/1.1 200 OK\r\n\r\n"))
	}()

	provider := &testNodeProvider{
		candidates: map[string][]string{
			"PROXY_POOL": {"node-test"},
		},
		nodes: map[string]adapter.Outbound{
			"node-test": &customMockOutbound{
				tag:  "node-test",
				conn: clientConn,
			},
		},
		sidecars: map[string]bool{
			"node-test": true,
		},
	}

	poolOb := NewPoolOutbound(PoolOutboundOptions{
		Tag:          "PROXY_POOL",
		PoolTag:      "PROXY_POOL",
		NodeProvider: provider,
		Blocker:      bl,
	})

	inboundCtx := &adapter.InboundContext{
		Source: M.ParseSocksaddr("127.0.0.1:54321"),
	}
	ctx := adapter.WithContext(context.Background(), inboundCtx)
	dest := M.ParseSocksaddr("example.com:80")
	conn, err := poolOb.DialContext(ctx, "tcp", dest)
	if err != nil {
		t.Fatalf("DialContext failed: %v", err)
	}
	defer conn.Close()

	_, _ = conn.Write([]byte("GET / HTTP/1.1\r\n\r\n"))
	respBuf := make([]byte, 64)
	n, readErr := conn.Read(respBuf)
	if readErr != nil || n == 0 {
		t.Fatalf("Read failed: %v", readErr)
	}
	<-done

	entries := bl.Logger().GetEntries(10)
	if len(entries) == 0 {
		t.Fatalf("expected log entries")
	}
	if entries[0].Duration <= 0 {
		t.Errorf("expected positive duration on log entry, got %v", entries[0].Duration)
	}
	if entries[0].Error != "" {
		t.Errorf("expected no error on log entry, got %q", entries[0].Error)
	}
}

// Regression test: when remote proxy blackholes/hangs, firstRTTConn times out within
// firstPacketTimeout, annotates the query log with elapsed duration and "连接超时",
// and records the dial failure in the tracker instead of hanging for 30s-120s.
func TestPoolOutbound_FirstPacketTimeout_FastFail(t *testing.T) {
	t.Parallel()

	bl := blocker.NewEngine(blocker.Options{})
	bl.Logger().SetDedupWindow(0)
	tr := telemetry.NewTracker()

	logID := bl.Logger().RecordWithChain("timeout.com", blocker.SourceGateway, blocker.VerdictAllowed, "", "final -> PROXY_POOL -> node-blackhole")
	bl.Logger().BindSourceConn("127.0.0.1:58888", logID)

	clientConn, serverConn := net.Pipe()
	defer clientConn.Close()
	defer serverConn.Close()

	go func() {
		buf := make([]byte, 64)
		_, _ = serverConn.Read(buf)
		// Server intentionally does not reply to simulate remote blackhole
	}()

	provider := &testNodeProvider{
		candidates: map[string][]string{
			"PROXY_POOL": {"node-blackhole"},
		},
		nodes: map[string]adapter.Outbound{
			"node-blackhole": &customMockOutbound{
				tag:  "node-blackhole",
				conn: clientConn,
			},
		},
		sidecars: map[string]bool{
			"node-blackhole": true,
		},
	}

	poolOb := NewPoolOutbound(PoolOutboundOptions{
		Tag:                "PROXY_POOL",
		NodeProvider:       provider,
		Tracker:            tr,
		Blocker:            bl,
		FirstPacketTimeout: 60 * time.Millisecond,
		FirstPacketStall:   30 * time.Millisecond,
	})

	inboundCtx := &adapter.InboundContext{
		Source: M.ParseSocksaddr("127.0.0.1:58888"),
	}
	ctx := adapter.WithContext(context.Background(), inboundCtx)
	dest := M.ParseSocksaddr("timeout.com:80")

	conn, err := poolOb.DialContext(ctx, "tcp", dest)
	if err != nil {
		t.Fatalf("DialContext failed: %v", err)
	}
	defer conn.Close()

	// Client sends TLS ClientHello
	tlsClientHello := []byte{0x16, 0x03, 0x01, 0x00, 0x05, 0x01, 0x00}
	if _, err := conn.Write(tlsClientHello); err != nil {
		t.Fatalf("Write failed: %v", err)
	}

	// Server does NOT send any response data. Read must time out around 60ms.
	buf := make([]byte, 64)
	n, readErr := conn.Read(buf)
	if readErr == nil {
		t.Fatalf("expected read error due to deadline, got n=%d", n)
	}

	entries := bl.Logger().GetEntries(10)
	if len(entries) == 0 {
		t.Fatalf("expected log entries")
	}
	if entries[0].Duration <= 0 {
		t.Errorf("expected positive duration on timed-out log entry, got %v", entries[0].Duration)
	}
	if entries[0].Error != "连接超时" {
		t.Errorf("expected error to be '连接超时', got %q", entries[0].Error)
	}

	sc := tr.GetScore("node-blackhole")
	if sc.ConsecutiveFailures == 0 {
		t.Errorf("expected consecutive failures >= 1, got %d", sc.ConsecutiveFailures)
	}
}

// Regression test: when a connection hangs for longer than firstPacketStall,
// RecordStall immediately evicts domain affinity so subsequent requests do not
// continue being funneled into the blackholed node while waiting for full timeout.
func TestPoolOutbound_InFlightStallEvictsAffinity(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		tr := telemetry.NewTracker()
		// Pre-seed affinity for target domain to node-bad
		_, _ = tr.SelectBest([]string{"node-bad", "node-good"}, "example.com")

		clientConn, serverConn := net.Pipe()
		defer clientConn.Close()
		defer serverConn.Close()

		go func() {
			buf := make([]byte, 64)
			_, _ = serverConn.Read(buf)
			// Server intentionally does not reply to simulate remote blackhole
		}()

		provider := &testNodeProvider{
			candidates: map[string][]string{
				"PROXY_POOL": {"node-bad", "node-good"},
			},
			nodes: map[string]adapter.Outbound{
				"node-bad": &customMockOutbound{
					tag:  "node-bad",
					conn: clientConn,
				},
				"node-good": &customMockOutbound{
					tag: "node-good",
				},
			},
			sidecars: map[string]bool{
				"node-bad":  true,
				"node-good": true,
			},
		}

		poolOb := NewPoolOutbound(PoolOutboundOptions{
			Tag:                "PROXY_POOL",
			NodeProvider:       provider,
			Tracker:            tr,
			FirstPacketTimeout: 200 * time.Millisecond,
			FirstPacketStall:   30 * time.Millisecond,
		})

		ctx := context.Background()
		dest := M.ParseSocksaddr("example.com:80")

		conn, err := poolOb.DialContext(ctx, "tcp", dest)
		if err != nil {
			t.Fatalf("DialContext failed: %v", err)
		}
		defer conn.Close()

		// Write TLS ClientHello to arm stall timer
		tlsClientHello := []byte{0x16, 0x03, 0x01, 0x00, 0x05, 0x01, 0x00}
		if _, err := conn.Write(tlsClientHello); err != nil {
			t.Fatalf("Write failed: %v", err)
		}

		// Advance virtual clock past stall timer (30ms) and wait for its callback to finish
		time.Sleep(30 * time.Millisecond)
		synctest.Wait()

		// Subsequent request for example.com must NOT pick node-bad
		nextCand := poolOb.SelectCandidate("example.com")
		if nextCand == "node-bad" {
			t.Errorf("expected affinity to be evicted after in-flight stall, but got %q", nextCand)
		}
		if nextCand != "node-good" {
			t.Errorf("expected next candidate to be node-good, got %q", nextCand)
		}
	})
}

// Regression test: when client aborts/closes the connection before receiving the first response byte,
// firstRTTConn must record the elapsed duration instead of 0, correctly annotating "首包未响应中断".
func TestPoolOutbound_ClientPrematureCloseRecordsDurationAndError(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		bl := blocker.NewEngine(blocker.Options{})
		bl.Logger().SetDedupWindow(0)
		tr := telemetry.NewTracker()

		logID := bl.Logger().RecordWithChain("abort.com", blocker.SourceGateway, blocker.VerdictAllowed, "", "final -> PROXY_POOL -> node-abort")
		bl.Logger().BindSourceConn("127.0.0.1:59999", logID)

		clientConn, serverConn := net.Pipe()
		defer serverConn.Close()

		go func() {
			buf := make([]byte, 64)
			_, _ = serverConn.Read(buf)
		}()

		provider := &testNodeProvider{
			candidates: map[string][]string{
				"PROXY_POOL": {"node-abort"},
			},
			nodes: map[string]adapter.Outbound{
				"node-abort": &customMockOutbound{
					tag:  "node-abort",
					conn: clientConn,
				},
			},
			sidecars: map[string]bool{
				"node-abort": true,
			},
		}

		poolOb := NewPoolOutbound(PoolOutboundOptions{
			Tag:                "PROXY_POOL",
			NodeProvider:       provider,
			Tracker:            tr,
			Blocker:            bl,
			FirstPacketTimeout: 500 * time.Millisecond,
			FirstPacketStall:   500 * time.Millisecond,
		})

		inboundCtx := &adapter.InboundContext{
			Source: M.ParseSocksaddr("127.0.0.1:59999"),
		}
		ctx := adapter.WithContext(context.Background(), inboundCtx)
		dest := M.ParseSocksaddr("abort.com:80")

		conn, err := poolOb.DialContext(ctx, "tcp", dest)
		if err != nil {
			t.Fatalf("DialContext failed: %v", err)
		}

		if _, err := conn.Write([]byte("GET / HTTP/1.1\r\n\r\n")); err != nil {
			t.Fatalf("Write failed: %v", err)
		}

		time.Sleep(15 * time.Millisecond)

		// Client closes prematurely
		_ = conn.Close()

		entries := bl.Logger().GetEntries(10)
		if len(entries) == 0 {
			t.Fatalf("expected log entries")
		}
		if entries[0].Duration <= 0 {
			t.Errorf("expected positive duration on prematurely aborted log entry, got %v", entries[0].Duration)
		}
		if entries[0].Error != "首包未响应中断" {
			t.Errorf("expected error to be '首包未响应中断', got %q", entries[0].Error)
		}
	})
}

// Tests that firstRTTConn accurately detects TLS ClientHello records to measure pure 1-RTT TLS handshake.
func TestPoolOutbound_TLSClientHelloSniffing(t *testing.T) {
	// Standard TLS 1.2/1.3 ClientHello packet header (0x16 0x03 0x01 ... 0x01)
	clientHello := []byte{0x16, 0x03, 0x01, 0x00, 0x05, 0x01, 0x00}
	if !isTLSClientHello(clientHello) {
		t.Fatalf("expected isTLSClientHello to return true for standard ClientHello")
	}

	// Plaintext HTTP request
	httpReq := []byte("GET / HTTP/1.1\r\nHost: example.com\r\n\r\n")
	if isTLSClientHello(httpReq) {
		t.Fatalf("expected isTLSClientHello to return false for plaintext HTTP")
	}

	// Truncated packet
	truncated := []byte{0x16, 0x03}
	if isTLSClientHello(truncated) {
		t.Fatalf("expected isTLSClientHello to return false for truncated buffer")
	}
}

// Tests that non-TLS traffic (e.g. plaintext HTTP AI model inference / slow APIs)
// does not trigger 3.5s in-flight stall penalties or evict domain affinity,
// and does not pollute network PassiveEWMA or trip packet-loss circuit breaker when response is slow.
func TestPoolOutbound_NonTLS_SlowAI_NoStallAndCleanEWMA(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		tr := telemetry.NewTracker()
		// Initial healthy probe baseline so node has low EWMA (e.g. 30ms)
		tr.RecordProbe("node-ai", 30*time.Millisecond)
		// Seed affinity for api.openai.com
		_, _ = tr.SelectBest([]string{"node-ai", "node-backup"}, "api.openai.com")

		clientConn, serverConn := net.Pipe()
		defer clientConn.Close()
		defer serverConn.Close()

		// Server goroutine: simulates AI model processing for 60ms (longer than firstPacketStall=30ms)
		// and then returning HTTP response
		go func() {
			buf := make([]byte, 128)
			_, _ = serverConn.Read(buf)
			time.Sleep(60 * time.Millisecond)
			_, _ = serverConn.Write([]byte("HTTP/1.1 200 OK\r\nContent-Length: 2\r\n\r\nhi"))
		}()

		provider := &testNodeProvider{
			candidates: map[string][]string{
				"PROXY_POOL": {"node-ai", "node-backup"},
			},
			nodes: map[string]adapter.Outbound{
				"node-ai": &customMockOutbound{
					tag:  "node-ai",
					conn: clientConn,
				},
				"node-backup": &customMockOutbound{
					tag: "node-backup",
				},
			},
			sidecars: map[string]bool{
				"node-ai":     true,
				"node-backup": true,
			},
		}

		poolOb := NewPoolOutbound(PoolOutboundOptions{
			Tag:                      "PROXY_POOL",
			NodeProvider:             provider,
			Tracker:                  tr,
			FirstPacketTimeout:       200 * time.Millisecond,
			FirstPacketStall:         30 * time.Millisecond,
			NonTLSFirstPacketTimeout: 300 * time.Millisecond,
		})

		ctx := context.Background()
		dest := M.ParseSocksaddr("api.openai.com:80")

		conn, err := poolOb.DialContext(ctx, "tcp", dest)
		if err != nil {
			t.Fatalf("DialContext failed: %v", err)
		}
		defer conn.Close()

		// Non-TLS plaintext HTTP request payload
		if _, err := conn.Write([]byte("POST /v1/chat/completions HTTP/1.1\r\n\r\n")); err != nil {
			t.Fatalf("Write failed: %v", err)
		}

		// Advance virtual clock 40ms (> 30ms stall timer) before server finishes at 60ms
		time.Sleep(40 * time.Millisecond)
		synctest.Wait()

		// In-flight stall timer must NOT have evicted affinity because this is non-TLS!
		cand := poolOb.SelectCandidate("api.openai.com")
		if cand != "node-ai" {
			t.Fatalf("expected sticky affinity to remain on node-ai for non-TLS request, got %q", cand)
		}

		// Read HTTP response
		resp := make([]byte, 64)
		n, readErr := conn.Read(resp)
		if readErr != nil || n == 0 {
			t.Fatalf("expected successful response read, got n=%d, err=%v", n, readErr)
		}

		sc := tr.GetScore("node-ai")
		// Dial must be counted as successful
		if sc.ConsecutiveFailures != 0 {
			t.Fatalf("expected 0 consecutive failures, got %d", sc.ConsecutiveFailures)
		}
		if sc.IsBroken {
			t.Fatalf("expected node-ai not broken")
		}
	})
}

// Tests that non-TLS traffic uses relaxed nonTLSFirstPacketTimeout instead of firstPacketTimeout.
func TestPoolOutbound_NonTLS_RelaxedTimeout(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		clientConn, serverConn := net.Pipe()
		defer clientConn.Close()
		defer serverConn.Close()

		// Server replies after 60ms (> firstPacketTimeout 30ms, but < nonTLSFirstPacketTimeout 200ms)
		go func() {
			buf := make([]byte, 128)
			_, _ = serverConn.Read(buf)
			time.Sleep(60 * time.Millisecond)
			_, _ = serverConn.Write([]byte("HTTP/1.1 200 OK\r\n\r\n"))
		}()

		provider := &testNodeProvider{
			candidates: map[string][]string{
				"PROXY_POOL": {"node-ai"},
			},
			nodes: map[string]adapter.Outbound{
				"node-ai": &customMockOutbound{
					tag:  "node-ai",
					conn: clientConn,
				},
			},
			sidecars: map[string]bool{
				"node-ai": true,
			},
		}

		poolOb := NewPoolOutbound(PoolOutboundOptions{
			Tag:                      "PROXY_POOL",
			NodeProvider:             provider,
			FirstPacketTimeout:       30 * time.Millisecond,
			NonTLSFirstPacketTimeout: 200 * time.Millisecond,
		})

		conn, err := poolOb.DialContext(context.Background(), "tcp", M.ParseSocksaddr("slow-api.org:80"))
		if err != nil {
			t.Fatalf("DialContext failed: %v", err)
		}
		defer conn.Close()

		if _, err := conn.Write([]byte("GET /slow HTTP/1.1\r\n\r\n")); err != nil {
			t.Fatalf("Write failed: %v", err)
		}

		// Must NOT fail at 30ms because it's non-TLS. Reads successfully after 60ms.
		resp := make([]byte, 64)
		n, readErr := conn.Read(resp)
		if readErr != nil || n == 0 {
			t.Fatalf("expected successful response, got n=%d, err=%v", n, readErr)
		}
	})
}

// Regression: when sidecar node outbounds are wrapped by blockerOutbound (as done by
// blockerOutboundRegistry.CreateOutbound), the 1-4ms local loopback dial must not prematurely
// consume sourceKey and overwrite the real remote TTFB RTT measured by wrapFirstRTTConn.
func TestPoolOutbound_BlockerWrappedSidecarRecordsRealRTT(t *testing.T) {
	t.Run("pool sidecar candidate wrapped by blockerOutbound", func(t *testing.T) {
		bl := blocker.NewEngine(blocker.Options{})
		bl.Logger().SetDedupWindow(0)

		logID := bl.Logger().RecordWithChain("api.example.com", blocker.SourceGateway, blocker.VerdictAllowed, "", "final -> PROXY_POOL -> node-test")
		bl.Logger().BindSourceConn("127.0.0.1:54321", logID)

		clientConn, serverConn := net.Pipe()
		defer clientConn.Close()

		done := make(chan struct{})
		go func() {
			defer close(done)
			defer serverConn.Close()
			buf := make([]byte, 64)
			_, _ = serverConn.Read(buf)
			time.Sleep(40 * time.Millisecond)
			_, _ = serverConn.Write([]byte("HTTP/1.1 200 OK\r\n\r\n"))
		}()

		provider := &testNodeProvider{
			candidates: map[string][]string{
				"PROXY_POOL": {"test"},
			},
			sidecars: map[string]bool{
				"test":      true,
				"node-test": true,
			},
		}
		rawSidecar := &funcMockOutbound{
			tag: "node-test",
			dialFn: func() (net.Conn, error) {
				time.Sleep(1 * time.Millisecond)
				return clientConn, nil
			},
		}
		provider.nodes = map[string]adapter.Outbound{
			"test": &blockerOutbound{
				Outbound: rawSidecar,
				blocker:  bl,
				provider: provider,
			},
		}

		poolOb := NewPoolOutbound(PoolOutboundOptions{
			Tag:          "PROXY_POOL",
			PoolTag:      "PROXY_POOL",
			NodeProvider: provider,
			Blocker:      bl,
		})

		inboundCtx := &adapter.InboundContext{
			Source: M.ParseSocksaddr("127.0.0.1:54321"),
		}
		ctx := adapter.WithContext(context.Background(), inboundCtx)
		conn, err := poolOb.DialContext(ctx, "tcp", M.ParseSocksaddr("api.example.com:80"))
		if err != nil {
			t.Fatalf("DialContext failed: %v", err)
		}
		defer conn.Close()

		if _, err := conn.Write([]byte("GET / HTTP/1.1\r\n\r\n")); err != nil {
			t.Fatalf("Write failed: %v", err)
		}
		resp := make([]byte, 64)
		if n, err := conn.Read(resp); err != nil || n == 0 {
			t.Fatalf("Read failed: n=%d, err=%v", n, err)
		}
		<-done

		entries := bl.Logger().GetEntries(10)
		if len(entries) == 0 {
			t.Fatalf("expected log entries")
		}
		if entries[0].Duration < 35*time.Millisecond {
			t.Errorf("expected real TTFB duration >= 35ms (not 1-4ms loopback dial), got %v", entries[0].Duration)
		}
		if entries[0].Error != "" {
			t.Errorf("expected no error on log entry, got %q", entries[0].Error)
		}
	})

	t.Run("pool failover does not consume sourceKey on first candidate failure", func(t *testing.T) {
		bl := blocker.NewEngine(blocker.Options{})
		bl.Logger().SetDedupWindow(0)

		logID := bl.Logger().RecordWithChain("failover.example.com", blocker.SourceGateway, blocker.VerdictAllowed, "", "final -> PROXY_POOL -> node-2")
		bl.Logger().BindSourceConn("127.0.0.1:54322", logID)

		clientConn, serverConn := net.Pipe()
		defer clientConn.Close()

		done := make(chan struct{})
		go func() {
			defer close(done)
			defer serverConn.Close()
			buf := make([]byte, 64)
			_, _ = serverConn.Read(buf)
			time.Sleep(40 * time.Millisecond)
			_, _ = serverConn.Write([]byte("HTTP/1.1 200 OK\r\n\r\n"))
		}()

		provider := &testNodeProvider{
			candidates: map[string][]string{
				"PROXY_POOL": {"node-1", "node-2"},
			},
			sidecars: map[string]bool{
				"node-1": true,
				"node-2": true,
			},
		}
		tried1 := false
		cand1 := &funcMockOutbound{
			tag: "node-1",
			dialFn: func() (net.Conn, error) {
				tried1 = true
				return nil, errors.New("connection refused")
			},
		}
		cand2 := &funcMockOutbound{
			tag: "node-2",
			dialFn: func() (net.Conn, error) {
				time.Sleep(1 * time.Millisecond)
				return clientConn, nil
			},
		}
		provider.nodes = map[string]adapter.Outbound{
			"node-1": &blockerOutbound{Outbound: cand1, blocker: bl, provider: provider},
			"node-2": &blockerOutbound{Outbound: cand2, blocker: bl, provider: provider},
		}

		poolOb := NewPoolOutbound(PoolOutboundOptions{
			Tag:          "PROXY_POOL",
			PoolTag:      "PROXY_POOL",
			NodeProvider: provider,
			Blocker:      bl,
		})

		inboundCtx := &adapter.InboundContext{
			Source: M.ParseSocksaddr("127.0.0.1:54322"),
		}
		ctx := adapter.WithContext(context.Background(), inboundCtx)
		conn, err := poolOb.DialContext(ctx, "tcp", M.ParseSocksaddr("failover.example.com:80"))
		if err != nil {
			t.Fatalf("DialContext failed: %v", err)
		}
		defer conn.Close()

		if !tried1 {
			t.Fatalf("expected candidate 1 to be tried before failover")
		}
		if _, err := conn.Write([]byte("GET / HTTP/1.1\r\n\r\n")); err != nil {
			t.Fatalf("Write failed: %v", err)
		}
		resp := make([]byte, 64)
		if n, err := conn.Read(resp); err != nil || n == 0 {
			t.Fatalf("Read failed: n=%d, err=%v", n, err)
		}
		<-done

		entries := bl.Logger().GetEntries(10)
		if len(entries) == 0 {
			t.Fatalf("expected log entries")
		}
		if entries[0].Error != "" {
			t.Errorf("expected empty error after successful failover, got %q", entries[0].Error)
		}
		if entries[0].Duration < 35*time.Millisecond {
			t.Errorf("expected real TTFB duration >= 35ms after failover, got %v", entries[0].Duration)
		}
	})

	t.Run("direct-routed sidecar outbound measures real TTFB", func(t *testing.T) {
		bl := blocker.NewEngine(blocker.Options{})
		bl.Logger().SetDedupWindow(0)

		logID := bl.Logger().RecordWithChain("direct-node.example.com", blocker.SourceGateway, blocker.VerdictAllowed, "", "domain(direct-node.example.com) -> node-test")
		bl.Logger().BindSourceConn("127.0.0.1:54323", logID)

		clientConn, serverConn := net.Pipe()
		defer clientConn.Close()

		done := make(chan struct{})
		go func() {
			defer close(done)
			defer serverConn.Close()
			buf := make([]byte, 64)
			_, _ = serverConn.Read(buf)
			time.Sleep(40 * time.Millisecond)
			_, _ = serverConn.Write([]byte("HTTP/1.1 200 OK\r\n\r\n"))
		}()

		provider := &testNodeProvider{
			sidecars: map[string]bool{
				"test":      true,
				"node-test": true,
			},
		}
		directSidecar := &blockerOutbound{
			Outbound: &funcMockOutbound{
				tag: "node-test",
				dialFn: func() (net.Conn, error) {
					time.Sleep(1 * time.Millisecond)
					return clientConn, nil
				},
			},
			blocker:  bl,
			provider: provider,
		}

		inboundCtx := &adapter.InboundContext{
			Source: M.ParseSocksaddr("127.0.0.1:54323"),
		}
		ctx := adapter.WithContext(context.Background(), inboundCtx)
		conn, err := directSidecar.DialContext(ctx, "tcp", M.ParseSocksaddr("direct-node.example.com:80"))
		if err != nil {
			t.Fatalf("DialContext failed: %v", err)
		}
		defer conn.Close()

		if _, err := conn.Write([]byte("GET / HTTP/1.1\r\n\r\n")); err != nil {
			t.Fatalf("Write failed: %v", err)
		}
		resp := make([]byte, 64)
		if n, err := conn.Read(resp); err != nil || n == 0 {
			t.Fatalf("Read failed: n=%d, err=%v", n, err)
		}
		<-done

		entries := bl.Logger().GetEntries(10)
		if len(entries) == 0 {
			t.Fatalf("expected log entries")
		}
		if entries[0].Duration < 35*time.Millisecond {
			t.Errorf("expected direct-routed sidecar duration >= 35ms, got %v", entries[0].Duration)
		}
		if entries[0].Error != "" {
			t.Errorf("expected no error on log entry, got %q", entries[0].Error)
		}
	})
}

func TestPoolOutbound_UnifiedTargetsOrderFailoverAndIsolation(t *testing.T) {
	t.Run("order policy tries tiers strictly and fails over on dial failure or circuit breaker", func(t *testing.T) {
		tracker := telemetry.NewTracker()
		// Make tag node much faster in EWMA than tier1 node to prove order policy ignores cross-tier EWMA.
		tracker.RecordDial("tier2-ai", "example.com", 10*time.Millisecond, nil)
		tracker.RecordDial("tier1-node", "example.com", 200*time.Millisecond, nil)

		var attempts []string
		makeNode := func(id string, fail bool) *funcMockOutbound {
			return &funcMockOutbound{
				tag: "node-" + id,
				dialFn: func() (net.Conn, error) {
					attempts = append(attempts, id)
					if fail {
						return nil, errors.New("dial error")
					}
					c1, _ := net.Pipe()
					return c1, nil
				},
			}
		}

		tier1 := makeNode("tier1-node", false)
		tier2 := makeNode("tier2-ai", false)
		poolNode := makeNode("pool-extra", false)

		provider := &testNodeProvider{
			candidates: map[string][]string{
				"node:tier1-node": {"tier1-node"},
				"AI":              {"tier2-ai"},
				"PROXY_POOL":      {"tier1-node", "tier2-ai", "pool-extra"},
			},
			nodes: map[string]adapter.Outbound{
				"tier1-node": tier1,
				"tier2-ai":   tier2,
				"pool-extra": poolNode,
			},
		}

		pool := NewPoolOutbound(PoolOutboundOptions{
			Tag: "POOL:test-order",
			Targets: []routing.TargetRef{
				{Kind: routing.TargetNode, Value: "tier1-node"},
				{Kind: routing.TargetTag, Value: "AI"},
			},
			DispatchPolicy: routing.DispatchOrder,
			FallbackToPool: false,
			Tracker:        tracker,
			NodeProvider:   provider,
		})

		// 1. Healthy tier1 runs first even though tier2 has lower EWMA.
		conn, err := pool.DialContext(context.Background(), "tcp", M.ParseSocksaddr("api.openai.com:443"))
		if err != nil {
			t.Fatalf("DialContext failed: %v", err)
		}
		_ = conn.Close()
		if len(attempts) != 1 || attempts[0] != "tier1-node" {
			t.Fatalf("expected tier1-node to be attempted first, got %v", attempts)
		}

		// 2. When tier1 trips circuit breaker, tier2 healthy runs before tier1.
		attempts = nil
		tracker.RecordDial("tier1-node", "api.openai.com", 0, errors.New("fail 1"))
		tracker.RecordDial("tier1-node", "api.openai.com", 0, errors.New("fail 2"))
		tracker.RecordDial("tier1-node", "api.openai.com", 0, errors.New("fail 3"))
		if !tracker.GetScore("tier1-node").IsBroken {
			t.Fatalf("expected tier1-node circuit breaker to trip")
		}

		conn2, err := pool.DialContext(context.Background(), "tcp", M.ParseSocksaddr("api.openai.com:443"))
		if err != nil {
			t.Fatalf("DialContext after trip failed: %v", err)
		}
		_ = conn2.Close()
		if len(attempts) != 1 || attempts[0] != "tier2-ai" {
			t.Fatalf("expected failover to tier2-ai when tier1-node tripped, got %v", attempts)
		}
	})

	t.Run("strict isolation fails closed when targets unavailable unless FallbackToPool is true", func(t *testing.T) {
		poolNode := &funcMockOutbound{
			tag: "node-pool-only",
			dialFn: func() (net.Conn, error) {
				c1, _ := net.Pipe()
				return c1, nil
			},
		}
		provider := &testNodeProvider{
			candidates: map[string][]string{
				"node:missing": nil,
				"PROXY_POOL":   {"pool-only"},
			},
			nodes: map[string]adapter.Outbound{
				"pool-only": poolNode,
			},
		}

		strictPool := NewPoolOutbound(PoolOutboundOptions{
			Tag:            "POOL:strict",
			Targets:        []routing.TargetRef{{Kind: routing.TargetNode, Value: "missing"}},
			FallbackToPool: false,
			NodeProvider:   provider,
		})
		if _, err := strictPool.DialContext(context.Background(), "tcp", M.ParseSocksaddr("secret.internal:443")); err == nil {
			t.Fatalf("expected strict isolation pool to fail closed without leaking to PROXY_POOL")
		}

		fallbackPool := NewPoolOutbound(PoolOutboundOptions{
			Tag:            "POOL:fallback",
			Targets:        []routing.TargetRef{{Kind: routing.TargetNode, Value: "missing"}},
			FallbackToPool: true,
			NodeProvider:   provider,
		})
		conn, err := fallbackPool.DialContext(context.Background(), "tcp", M.ParseSocksaddr("fallback.internal:443"))
		if err != nil {
			t.Fatalf("expected fallback pool to succeed via PROXY_POOL, got %v", err)
		}
		_ = conn.Close()
	})
}

// Regression: a single slow TLS domain triggering firstPacketStall before eventually returning
// a response must NOT double-penalize ConsecutiveFailures or pollute MaxProbeRTT.
func TestPoolOutbound_SidecarSingleSlowTLSNoDoublePenaltyOrProbePollution(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		tr := telemetry.NewTracker()
		clientConn, serverConn := net.Pipe()
		defer clientConn.Close()
		defer serverConn.Close()

		go func() {
			buf := make([]byte, 64)
			_, _ = serverConn.Read(buf)
			time.Sleep(55 * time.Millisecond) // exceeds firstPacketStall (25ms), well before timeout (300ms)
			_, _ = serverConn.Write([]byte("server-hello"))
		}()

		provider := &testNodeProvider{
			candidates: map[string][]string{"PROXY_POOL": {"node-slow-tls"}},
			nodes:      map[string]adapter.Outbound{"node-slow-tls": &customMockOutbound{tag: "node-slow-tls", conn: clientConn}},
			sidecars:   map[string]bool{"node-slow-tls": true},
		}
		pool := NewPoolOutbound(PoolOutboundOptions{
			Tag:                "PROXY_POOL",
			NodeProvider:       provider,
			Tracker:            tr,
			FirstPacketTimeout: 300 * time.Millisecond,
			FirstPacketStall:   25 * time.Millisecond,
		})

		conn, err := pool.DialContext(context.Background(), "tcp", M.ParseSocksaddr("slow-cold-forum.org:443"))
		if err != nil {
			t.Fatalf("DialContext failed: %v", err)
		}
		defer conn.Close()

		// Write TLS ClientHello
		if _, err := conn.Write([]byte{0x16, 0x03, 0x01, 0x00, 0x05, 0x01, 0x00}); err != nil {
			t.Fatalf("Write failed: %v", err)
		}
		resp := make([]byte, 32)
		if n, err := conn.Read(resp); err != nil || n == 0 {
			t.Fatalf("Read failed: %v", err)
		}

		sc := tr.GetScore("node-slow-tls")
		if sc.ConsecutiveFailures != 0 || sc.MaxProbeRTT != 0 || sc.IsBroken {
			t.Fatalf("expected single slow TLS domain not to charge ConsecutiveFailures or pollute MaxProbeRTT, got %+v", sc)
		}
	})
}

// Regression: closing a sidecar connection before writing any data (e.g. speculative preconnect abort)
// or canceling the caller's dial context before response must NOT penalize the node.
func TestPoolOutbound_PreWriteCloseAndCanceledDialIgnored(t *testing.T) {
	tr := telemetry.NewTracker()
	provider := &testNodeProvider{
		candidates: map[string][]string{"PROXY_POOL": {"node-pre"}},
		nodes: map[string]adapter.Outbound{
			"node-pre": &funcMockOutbound{
				tag: "node-pre",
				dialFn: func() (net.Conn, error) {
					c1, c2 := net.Pipe()
					go func() {
						buf := make([]byte, 64)
						_, _ = c2.Read(buf)
					}()
					return c1, nil
				},
			},
		},
		sidecars: map[string]bool{"node-pre": true},
	}
	pool := NewPoolOutbound(PoolOutboundOptions{
		Tag:          "PROXY_POOL",
		NodeProvider: provider,
		Tracker:      tr,
	})

	// 1. Pre-write closes (3 times) must never trip the circuit breaker
	for i := 0; i < 3; i++ {
		c, err := pool.DialContext(context.Background(), "tcp", M.ParseSocksaddr("preconnect.com:443"))
		if err != nil {
			t.Fatalf("dial %d: %v", i, err)
		}
		_ = c.Close()
	}

	// 2. Caller-canceled context after Write must also be ignored as client cancellation
	ctx, cancel := context.WithCancel(context.Background())
	cCancel, err := pool.DialContext(ctx, "tcp", M.ParseSocksaddr("tabclose.com:443"))
	if err != nil {
		t.Fatalf("dial cancel: %v", err)
	}
	_, _ = cCancel.Write([]byte("GET / HTTP/1.1\r\n\r\n"))
	cancel()
	_ = cCancel.Close()

	sc := tr.GetScore("node-pre")
	if sc.ConsecutiveFailures != 0 || sc.TotalDials != 0 || sc.IsBroken {
		t.Fatalf("expected pre-write and canceled closes not to penalize node, got %+v", sc)
	}
}

// Regression: UDP ListenPacket failures must feed tracker so UDP-broken nodes trip the circuit breaker.
func TestPoolOutbound_UDPFailureTripsCircuitBreaker(t *testing.T) {
	tr := telemetry.NewTracker()
	provider := &testNodeProvider{
		candidates: map[string][]string{"PROXY_POOL": {"node-udp-bad"}},
		nodes: map[string]adapter.Outbound{
			"node-udp-bad": &mockOutbound{tag: "node-udp-bad", dialErr: errors.New("udp relay unreachable")},
		},
	}
	pool := NewPoolOutbound(PoolOutboundOptions{
		Tag:          "PROXY_POOL",
		NodeProvider: provider,
		Tracker:      tr,
	})

	for i := 0; i < 3; i++ {
		if _, err := pool.ListenPacket(context.Background(), M.ParseSocksaddr("dns.google:443")); err == nil {
			t.Fatalf("expected ListenPacket to fail")
		}
	}
	sc := tr.GetScore("node-udp-bad")
	if !sc.IsBroken || sc.ConsecutiveFailures != 3 {
		t.Fatalf("expected 3 UDP ListenPacket failures to trip circuit breaker, got %+v", sc)
	}
}

type ipv6AwareTestProvider struct {
	*testNodeProvider
	ipv6Modes map[string]string
	warpNodes map[string]bool
}

func (p *ipv6AwareTestProvider) GetNodeIPv6Mode(nodeID string) string {
	return p.ipv6Modes[nodeID]
}

func (p *ipv6AwareTestProvider) IsWarpNode(nodeID string) bool {
	return p.warpNodes[nodeID]
}

// Tests IPv6 capability prioritization, passive learning with zero circuit penalty, and sniffed-domain fallback rewrite.
func TestPoolOutbound_IPv6SchedulingAndPassiveLearning(t *testing.T) {
	tr := telemetry.NewTracker()

	// Record faster RTT on node-v4only (10ms) and slower RTT on node-v6ok (80ms)
	tr.RecordDial("node-v4only", "ipv4.example.com", 10*time.Millisecond, nil)
	tr.RecordDial("node-v6ok", "ipv4.example.com", 80*time.Millisecond, nil)
	tr.SetIPv6Capability("node-v4only", telemetry.IPv6Unsupported)
	tr.SetIPv6Capability("node-v6ok", telemetry.IPv6Supported)

	var dialedByV4Only []M.Socksaddr
	var dialedByV6Ok []M.Socksaddr

	provider := &ipv6AwareTestProvider{
		testNodeProvider: &testNodeProvider{
			candidates: map[string][]string{"PROXY_POOL": {"node-v4only", "node-v6ok"}},
			nodes: map[string]adapter.Outbound{
				"node-v4only": &funcMockOutbound{
					tag: "node-v4only",
					dialDestFn: func(ctx context.Context, network string, dest M.Socksaddr) (net.Conn, error) {
						dialedByV4Only = append(dialedByV4Only, dest)
						c1, _ := net.Pipe()
						return c1, nil
					},
				},
				"node-v6ok": &funcMockOutbound{
					tag: "node-v6ok",
					dialDestFn: func(ctx context.Context, network string, dest M.Socksaddr) (net.Conn, error) {
						dialedByV6Ok = append(dialedByV6Ok, dest)
						c1, _ := net.Pipe()
						return c1, nil
					},
				},
			},
		},
		ipv6Modes: map[string]string{},
		warpNodes: map[string]bool{},
	}

	pool := NewPoolOutbound(PoolOutboundOptions{
		Tag:          "PROXY_POOL",
		NodeProvider: provider,
		Tracker:      tr,
	})

	// 1. IPv6 destination must route directly to slower node-v6ok without touching node-v4only.
	c6, err := pool.DialContext(context.Background(), "tcp", M.ParseSocksaddr("[2606:4700::1]:443"))
	if err != nil {
		t.Fatalf("IPv6 dial failed: %v", err)
	}
	_ = c6.Close()
	if len(dialedByV4Only) != 0 || len(dialedByV6Ok) != 1 {
		t.Fatalf("expected IPv6 dial routed only to node-v6ok, got v4only=%v v6ok=%v", dialedByV4Only, dialedByV6Ok)
	}

	// IPv4 destination still picks faster node-v4only.
	c4, err := pool.DialContext(context.Background(), "tcp", M.ParseSocksaddr("1.1.1.1:443"))
	if err != nil {
		t.Fatalf("IPv4 dial failed: %v", err)
	}
	_ = c4.Close()
	if len(dialedByV4Only) != 1 {
		t.Fatalf("expected IPv4 dial on faster node-v4only, got %v", dialedByV4Only)
	}

	// 2. Unknown node failing IPv6 dial with "network is unreachable" gets marked IPv6Unsupported with ZERO penalty.
	tr2 := telemetry.NewTracker()
	tr2.RecordDial("node-unknown", "a.com", 5*time.Millisecond, nil)
	provider2 := &ipv6AwareTestProvider{
		testNodeProvider: &testNodeProvider{
			candidates: map[string][]string{"PROXY_POOL": {"node-unknown", "node-warp"}},
			nodes: map[string]adapter.Outbound{
				"node-unknown": &mockOutbound{tag: "node-unknown", dialErr: errors.New("connect: network is unreachable")},
				"node-warp": &funcMockOutbound{
					tag: "node-warp",
					dialDestFn: func(ctx context.Context, network string, dest M.Socksaddr) (net.Conn, error) {
						c1, c2 := net.Pipe()
						go func() {
							_, _ = c2.Write([]byte("ok"))
							_ = c2.Close()
						}()
						return c1, nil
					},
				},
			},
		},
		ipv6Modes: map[string]string{},
		warpNodes: map[string]bool{"node-warp": true}, // ordered before unknown once known, but initially unknown is tested against v6
	}
	// Make node-warp slightly slower initially or keep node-unknown first by putting no WARP flag first, wait:
	// WARP nodes sort ahead of unknown! Test passive learning with two non-WARP unknown nodes first:
	provider2.warpNodes["node-warp"] = false
	tr2.RecordDial("node-warp", "a.com", 50*time.Millisecond, nil)
	pool2 := NewPoolOutbound(PoolOutboundOptions{
		Tag:          "PROXY_POOL",
		NodeProvider: provider2,
		Tracker:      tr2,
	})
	connPass, err := pool2.DialContext(context.Background(), "tcp", M.ParseSocksaddr("[2606:4700::1]:443"))
	if err != nil {
		t.Fatalf("expected failover from unknown IPv4-only node to second node, got %v", err)
	}
	// Before reading response bytes from the remote IPv6 peer, lazy non-sidecar DialContext must NOT prematurely mark IPv6Supported.
	if scBefore := tr2.GetScore("node-warp"); scBefore.IPv6Capability != telemetry.IPv6Unknown {
		t.Fatalf("expected node-warp to remain unknown before first remote read byte, got %v", scBefore.IPv6Capability)
	}
	var buf [8]byte
	if n, rErr := connPass.Read(buf[:]); rErr != nil || n == 0 {
		t.Fatalf("expected remote IPv6 response bytes, got n=%d err=%v", n, rErr)
	}
	_ = connPass.Close()
	scUnk := tr2.GetScore("node-unknown")
	if scUnk.IPv6Capability != telemetry.IPv6Unsupported {
		t.Fatalf("expected passive learning to mark node-unknown as IPv6Unsupported, got %v", scUnk.IPv6Capability)
	}
	if scUnk.ConsecutiveFailures != 0 || scUnk.TotalDials != 1 || scUnk.IsBroken {
		t.Fatalf("expected zero health/circuit penalty for IPv6 unsupported error, got %+v", scUnk)
	}
	scWin := tr2.GetScore("node-warp")
	if scWin.IPv6Capability != telemetry.IPv6Supported {
		t.Fatalf("expected winning node passively marked IPv6Supported after remote read, got %v", scWin.IPv6Capability)
	}

	// 3. All nodes IPv6Unsupported + sniffedDomain present -> rewrites [2606:4700::1]:443 to example.com:443.
	tr3 := telemetry.NewTracker()
	tr3.SetIPv6Capability("node-only-v4", telemetry.IPv6Unsupported)
	var gotFallbackDests []M.Socksaddr
	pool3 := NewPoolOutbound(PoolOutboundOptions{
		Tag: "PROXY_POOL",
		NodeProvider: &testNodeProvider{
			candidates: map[string][]string{"PROXY_POOL": {"node-only-v4"}},
			nodes: map[string]adapter.Outbound{
				"node-only-v4": &funcMockOutbound{
					tag: "node-only-v4",
					dialDestFn: func(ctx context.Context, network string, dest M.Socksaddr) (net.Conn, error) {
						gotFallbackDests = append(gotFallbackDests, dest)
						c1, _ := net.Pipe()
						return c1, nil
					},
				},
			},
		},
		Tracker: tr3,
	})
	sniffCtx := adapter.WithContext(context.Background(), &adapter.InboundContext{
		Domain: "Example.COM.",
	})
	connSniff, err := pool3.DialContext(sniffCtx, "tcp", M.ParseSocksaddr("[2606:4700::1]:443"))
	if err != nil {
		t.Fatalf("expected sniffed-domain fallback rewrite to succeed, got %v", err)
	}
	_ = connSniff.Close()
	if len(gotFallbackDests) != 1 || !gotFallbackDests[0].IsDomain() || gotFallbackDests[0].Fqdn != "example.com" || gotFallbackDests[0].Port != 443 {
		t.Fatalf("expected rewritten domain destination example.com:443, got %+v", gotFallbackDests)
	}

	// 4. All nodes IPv6Unsupported + NO sniffed domain -> fails cleanly without dialing node-only-v4.
	gotFallbackDests = nil
	if _, err := pool3.DialContext(context.Background(), "tcp", M.ParseSocksaddr("[2606:4700::1]:443")); err == nil || !strings.Contains(err.Error(), "no IPv6-capable candidates") {
		t.Fatalf("expected no IPv6-capable candidates error, got %v", err)
	}
	if len(gotFallbackDests) != 0 {
		t.Fatalf("expected node-only-v4 not to be dialed without sniffed domain, got %+v", gotFallbackDests)
	}
}

// Regression: UDP ListenPacket and lazy early-data TCP dials that immediately EOF previously
// falsely marked IPv4-only nodes as IPv6Supported, and a single "no route to host" error
// flipped confirmed IPv6Supported nodes to IPv4-only.
func TestPoolOutbound_IPv6PassiveLearningStability(t *testing.T) {
	tr := telemetry.NewTracker()

	// 1. Lazy early-data TCP dial that immediately returns EOF must NOT mark IPv6Supported.
	// 2. UDP ListenPacket returning nil must NOT mark IPv6Supported.
	eofOutbound := &funcMockOutbound{
		tag: "node-lazy-v4",
		dialDestFn: func(ctx context.Context, network string, dest M.Socksaddr) (net.Conn, error) {
			c1, c2 := net.Pipe()
			_ = c2.Close() // Simulate remote proxy closing stream when IPv6 dial fails.
			return c1, nil
		},
		listenPacketFn: func(ctx context.Context, dest M.Socksaddr) (net.PacketConn, error) {
			return net.ListenPacket("udp", "127.0.0.1:0")
		},
	}
	pool := NewPoolOutbound(PoolOutboundOptions{
		Tag: "PROXY_POOL",
		NodeProvider: &testNodeProvider{
			candidates: map[string][]string{"PROXY_POOL": {"node-lazy-v4"}},
			nodes:      map[string]adapter.Outbound{"node-lazy-v4": eofOutbound},
		},
		Tracker: tr,
	})

	conn, err := pool.DialContext(context.Background(), "tcp", M.ParseSocksaddr("[2606:4700::1]:443"))
	if err != nil {
		t.Fatalf("lazy dial unexpectedly failed: %v", err)
	}
	var b [4]byte
	_, _ = conn.Read(b[:]) // triggers EOF
	_ = conn.Close()
	if cap, _ := tr.GetIPv6Capability("node-lazy-v4"); cap != telemetry.IPv6Unknown {
		t.Fatalf("lazy early-data EOF must not mark IPv6Supported, got %v", cap)
	}

	pc, err := pool.ListenPacket(context.Background(), M.ParseSocksaddr("[2606:4700::1]:443"))
	if err != nil {
		t.Fatalf("ListenPacket unexpectedly failed: %v", err)
	}
	_ = pc.Close()
	if cap, _ := tr.GetIPv6Capability("node-lazy-v4"); cap != telemetry.IPv6Unknown {
		t.Fatalf("UDP ListenPacket must not passively mark IPv6Supported, got %v", cap)
	}

	// 3. Confirmed IPv6Supported node must survive a single "no route to host" failure on one target.
	tr.SetIPv6Capability("node-confirmed-v6", telemetry.IPv6Supported)
	pool2 := NewPoolOutbound(PoolOutboundOptions{
		Tag: "PROXY_POOL",
		NodeProvider: &testNodeProvider{
			candidates: map[string][]string{"PROXY_POOL": {"node-confirmed-v6"}},
			nodes: map[string]adapter.Outbound{
				"node-confirmed-v6": &mockOutbound{tag: "node-confirmed-v6", dialErr: errors.New("connect: no route to host")},
			},
		},
		Tracker: tr,
	})
	_, _ = pool2.DialContext(context.Background(), "tcp", M.ParseSocksaddr("[2001:db8::1]:443"))
	if cap, _ := tr.GetIPv6Capability("node-confirmed-v6"); cap != telemetry.IPv6Supported {
		t.Fatalf("single destination no-route-to-host must not demote confirmed IPv6Supported node, got %v", cap)
	}
	// Failing a 2nd distinct IPv6 destination demotes it cleanly.
	_, _ = pool2.DialContext(context.Background(), "tcp", M.ParseSocksaddr("[2001:db8::2]:443"))
	if cap, _ := tr.GetIPv6Capability("node-confirmed-v6"); cap != telemetry.IPv6Unsupported {
		t.Fatalf("expected 2 distinct failing IPv6 targets to demote node-confirmed-v6, got %v", cap)
	}
}

type udpAwareTestProvider struct {
	*testNodeProvider
	udpModes      map[string]string
	staticTCPOnly map[string]bool
	warpNodes     map[string]bool
}

func (p *udpAwareTestProvider) GetNodeUDPMode(nodeID string) string { return p.udpModes[nodeID] }
func (p *udpAwareTestProvider) IsStaticTCPOnly(nodeID string) bool  { return p.staticTCPOnly[nodeID] }
func (p *udpAwareTestProvider) GetNodeIPv6Mode(nodeID string) string {
	return config.IPv6ModeAuto
}
func (p *udpAwareTestProvider) IsWarpNode(nodeID string) bool { return p.warpNodes[nodeID] }

type fakeUDPPacketConn struct {
	replyPayload []byte
	readCh       chan []byte
	closed       atomic.Bool
}

func newFakeUDPPacketConn(reply []byte) *fakeUDPPacketConn {
	ch := make(chan []byte, 1)
	if len(reply) > 0 {
		ch <- reply
	}
	return &fakeUDPPacketConn{replyPayload: reply, readCh: ch}
}

func (c *fakeUDPPacketConn) ReadFrom(p []byte) (int, net.Addr, error) {
	select {
	case data, ok := <-c.readCh:
		if !ok {
			return 0, nil, net.ErrClosed
		}
		n := copy(p, data)
		return n, &net.UDPAddr{IP: net.IPv4(1, 1, 1, 1), Port: 443}, nil
	default:
		return 0, nil, errors.New("i/o timeout")
	}
}

func (c *fakeUDPPacketConn) WriteTo(p []byte, addr net.Addr) (int, error) { return len(p), nil }
func (c *fakeUDPPacketConn) Close() error {
	if c.closed.CompareAndSwap(false, true) {
		close(c.readCh)
	}
	return nil
}
func (c *fakeUDPPacketConn) LocalAddr() net.Addr                { return &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 0} }
func (c *fakeUDPPacketConn) SetDeadline(t time.Time) error      { return nil }
func (c *fakeUDPPacketConn) SetReadDeadline(t time.Time) error  { return nil }
func (c *fakeUDPPacketConn) SetWriteDeadline(t time.Time) error { return nil }

// Tests that PoolOutbound skips TCP-only/Naive nodes for UDP without penalizing their TCP score,
// respects manual UDP overrides, and passively detects silent UDP blackholes and real UDP replies.
func TestPoolOutbound_UDPFilteringAndPassiveBlackhole(t *testing.T) {
	t.Parallel()
	tr := telemetry.NewTracker()
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	tr.SetClock(func() time.Time { return now })

	// Give NaiveProxy node the best TCP RTT and domain affinity so naive would win if not filtered.
	tr.RecordDial("node-naive", "cloudflare-quic.com", 10*time.Millisecond, nil)
	tr.RecordDial("node-vless", "cloudflare-quic.com", 80*time.Millisecond, nil)

	var naiveUDPDials, vlessUDPDials int
	provider := &udpAwareTestProvider{
		testNodeProvider: &testNodeProvider{
			candidates: map[string][]string{"PROXY_POOL": {"node-naive", "node-vless"}},
			nodes: map[string]adapter.Outbound{
				"node-naive": &funcMockOutbound{
					tag: "node-naive",
					listenPacketFn: func(ctx context.Context, dest M.Socksaddr) (net.PacketConn, error) {
						naiveUDPDials++
						return nil, errors.New("socks5: command not supported")
					},
				},
				"node-vless": &funcMockOutbound{
					tag: "node-vless",
					listenPacketFn: func(ctx context.Context, dest M.Socksaddr) (net.PacketConn, error) {
						vlessUDPDials++
						return newFakeUDPPacketConn([]byte("quic-reply")), nil
					},
				},
			},
		},
		staticTCPOnly: map[string]bool{"node-naive": true},
	}

	pool := NewPoolOutbound(PoolOutboundOptions{
		Tag:          "PROXY_POOL",
		NodeProvider: provider,
		Tracker:      tr,
		Now:          func() time.Time { return now },
	})

	// 1. Static TCP-only node is skipped for UDP; UDP goes straight to node-vless and reply confirms UDPSupported.
	pc, err := pool.ListenPacket(context.Background(), M.ParseSocksaddr("cloudflare-quic.com:443"))
	if err != nil {
		t.Fatalf("ListenPacket failed: %v", err)
	}
	_, _ = pc.WriteTo([]byte("quic-init"), &net.UDPAddr{IP: net.IPv4(104, 18, 27, 14), Port: 443})
	buf := make([]byte, 64)
	if n, _, err := pc.ReadFrom(buf); err != nil || n == 0 {
		t.Fatalf("expected UDP reply from node-vless, got n=%d err=%v", n, err)
	}
	_ = pc.Close()

	if naiveUDPDials != 0 {
		t.Fatalf("expected static TCP-only node-naive to be skipped for UDP, got %d dials", naiveUDPDials)
	}
	if vlessUDPDials != 1 {
		t.Fatalf("expected 1 UDP dial on node-vless, got %d", vlessUDPDials)
	}
	if sc := tr.GetScore("node-naive"); sc.ConsecutiveFailures != 0 || sc.IsBroken {
		t.Fatalf("TCP-only node must not be penalized by UDP traffic, got %+v", sc)
	}
	if cap, _ := tr.GetUDPCapability("node-vless"); cap != telemetry.UDPSupported {
		t.Fatalf("expected node-vless passively marked UDPSupported after reply, got %v", cap)
	}

	// 2. Explicit socks5 "command not supported" error marks UDPUnsupported without penalizing TCP health.
	tr2 := telemetry.NewTracker()
	tr2.RecordDial("node-socks-tcp", "example.com", 15*time.Millisecond, nil)
	tr2.RecordDial("node-hy2", "example.com", 90*time.Millisecond, nil)
	pool2 := NewPoolOutbound(PoolOutboundOptions{
		Tag: "PROXY_POOL",
		NodeProvider: &testNodeProvider{
			candidates: map[string][]string{"PROXY_POOL": {"node-socks-tcp", "node-hy2"}},
			nodes: map[string]adapter.Outbound{
				"node-socks-tcp": &funcMockOutbound{
					tag: "node-socks-tcp",
					listenPacketFn: func(ctx context.Context, dest M.Socksaddr) (net.PacketConn, error) {
						return nil, errors.New("socks5: command not supported")
					},
				},
				"node-hy2": &funcMockOutbound{
					tag: "node-hy2",
					listenPacketFn: func(ctx context.Context, dest M.Socksaddr) (net.PacketConn, error) {
						return newFakeUDPPacketConn([]byte("ok")), nil
					},
				},
			},
		},
		Tracker: tr2,
	})
	pc2, err := pool2.ListenPacket(context.Background(), M.ParseSocksaddr("example.com:443"))
	if err != nil {
		t.Fatalf("expected fallback to node-hy2 after command-not-supported, got %v", err)
	}
	_ = pc2.Close()
	if sc := tr2.GetScore("node-socks-tcp"); sc.UDPCapability != telemetry.UDPUnsupported || sc.ConsecutiveFailures != 0 || sc.IsBroken {
		t.Fatalf("expected explicit UDP error to mark UDPUnsupported with 0 TCP penalties, got %+v", sc)
	}

	// 3. Silent UDP blackhole (writes + >=2s elapsed + 0 replies) across 2 distinct hosts demotes node-blackhole and routes to node-good.
	tr3 := telemetry.NewTracker()
	tr3.RecordDial("node-blackhole", "a.example.com", 15*time.Millisecond, nil)
	tr3.RecordDial("node-good", "a.example.com", 80*time.Millisecond, nil)
	var bhDials, goodDials int
	pool3 := NewPoolOutbound(PoolOutboundOptions{
		Tag: "PROXY_POOL",
		NodeProvider: &testNodeProvider{
			candidates: map[string][]string{"PROXY_POOL": {"node-blackhole", "node-good"}},
			nodes: map[string]adapter.Outbound{
				"node-blackhole": &funcMockOutbound{
					tag: "node-blackhole",
					listenPacketFn: func(ctx context.Context, dest M.Socksaddr) (net.PacketConn, error) {
						bhDials++
						return newFakeUDPPacketConn(nil), nil
					},
				},
				"node-good": &funcMockOutbound{
					tag: "node-good",
					listenPacketFn: func(ctx context.Context, dest M.Socksaddr) (net.PacketConn, error) {
						goodDials++
						return newFakeUDPPacketConn([]byte("ok")), nil
					},
				},
			},
		},
		Tracker: tr3,
		Now:     func() time.Time { return now },
	})
	for _, host := range []string{"alpha.com:443", "beta.org:443"} {
		c, err := pool3.ListenPacket(context.Background(), M.ParseSocksaddr(host))
		if err != nil {
			t.Fatalf("ListenPacket(%s) failed: %v", host, err)
		}
		_, _ = c.WriteTo([]byte("initial"), &net.UDPAddr{IP: net.IPv4(1, 1, 1, 1), Port: 443})
		now = now.Add(3 * time.Second)
		_ = c.Close()
	}
	if cap, _ := tr3.GetUDPCapability("node-blackhole"); cap != telemetry.UDPUnsupported {
		t.Fatalf("expected node-blackhole demoted to UDPUnsupported after 2 silent blackholes, got %v", cap)
	}
	c3, err := pool3.ListenPacket(context.Background(), M.ParseSocksaddr("gamma.net:443"))
	if err != nil {
		t.Fatalf("expected subsequent UDP traffic to skip blackholed node and succeed via node-good: %v", err)
	}
	_ = c3.Close()
	if bhDials != 2 || goodDials != 1 {
		t.Fatalf("expected 2 blackhole dials then routing to node-good, got bh=%d good=%d", bhDials, goodDials)
	}

	// 4. All candidates TCP-only -> fails cleanly with no outbound dials.
	onlyNaivePool := NewPoolOutbound(PoolOutboundOptions{
		Tag: "PROXY_POOL",
		NodeProvider: &udpAwareTestProvider{
			testNodeProvider: &testNodeProvider{
				candidates: map[string][]string{"PROXY_POOL": {"node-naive"}},
				nodes:      map[string]adapter.Outbound{"node-naive": &mockOutbound{tag: "node-naive"}},
			},
			staticTCPOnly: map[string]bool{"node-naive": true},
		},
		Tracker: tr,
	})
	if _, err := onlyNaivePool.ListenPacket(context.Background(), M.ParseSocksaddr("cloudflare-quic.com:443")); err == nil || !strings.Contains(err.Error(), "no UDP-capable") {
		t.Fatalf("expected no UDP-capable error when all candidates are TCP-only, got %v", err)
	}
}

// Tests that buildOutboundsConfig constrains TCP-only sidecars (NaiveProxy) to network="tcp".
func TestEngine_SidecarNaiveOutboundNetworkTCP(t *testing.T) {
	outbounds, err := buildOutboundsConfig(EngineOptions{
		Services: []config.Service{
			{
				ID:       "naive-1",
				Name:     "Naive-HK",
				Protocol: config.ProtoNaive,
				Engine:   config.EngineSidecar,
				Proxies:  []string{"https://user:pass@hk.example.com:443"},
				Listens:  []string{"socks://127.0.0.1:10801"},
			},
		},
	}, "PROXY_POOL", map[string]int{"naive-1": 10801})
	if err != nil {
		t.Fatalf("buildOutboundsConfig failed: %v", err)
	}
	for _, ob := range outbounds {
		if ob["tag"] == "node-naive-1" {
			if ob["network"] != "tcp" {
				t.Fatalf("expected NaiveProxy sidecar outbound network=\"tcp\", got %v", ob["network"])
			}
			return
		}
	}
	t.Fatalf("node-naive-1 outbound not found in %+v", outbounds)
}

// Tests that WARP nodes respect runtime UDPUnsupported telemetry in PoolOutbound and that
// DialContext(network="udp") filters out TCP-only/UDP-unsupported candidates without TCP penalty.
func TestPoolOutbound_WarpUDPFallbackAndDialContextUDPFiltering(t *testing.T) {
	t.Parallel()
	tr := telemetry.NewTracker()
	tr.RecordDial("node-warp", "quic.example.com", 10*time.Millisecond, nil)
	tr.RecordDial("node-vless", "quic.example.com", 80*time.Millisecond, nil)

	var warpUDPDials, vlessUDPDials int
	provider := &udpAwareTestProvider{
		testNodeProvider: &testNodeProvider{
			candidates: map[string][]string{"PROXY_POOL": {"node-warp", "node-vless"}},
			nodes: map[string]adapter.Outbound{
				"node-warp": &funcMockOutbound{
					tag: "node-warp",
					listenPacketFn: func(ctx context.Context, dest M.Socksaddr) (net.PacketConn, error) {
						warpUDPDials++
						return newFakeUDPPacketConn([]byte("warp-ok")), nil
					},
				},
				"node-vless": &funcMockOutbound{
					tag: "node-vless",
					listenPacketFn: func(ctx context.Context, dest M.Socksaddr) (net.PacketConn, error) {
						vlessUDPDials++
						return newFakeUDPPacketConn([]byte("vless-ok")), nil
					},
				},
			},
		},
		warpNodes: map[string]bool{"node-warp": true},
	}

	pool := NewPoolOutbound(PoolOutboundOptions{
		Tag:          "PROXY_POOL",
		NodeProvider: provider,
		Tracker:      tr,
	})

	// 1. Unknown-telemetry WARP node is prioritized as UDPSupported.
	pc1, err := pool.ListenPacket(context.Background(), M.ParseSocksaddr("quic.example.com:443"))
	if err != nil {
		t.Fatalf("ListenPacket via WARP failed: %v", err)
	}
	_ = pc1.Close()
	if warpUDPDials != 1 || vlessUDPDials != 0 {
		t.Fatalf("expected initial WARP UDP dial, got warp=%d vless=%d", warpUDPDials, vlessUDPDials)
	}

	// 2. Once tracker marks the WARP node UDPUnsupported, PoolOutbound skips it and routes to node-vless.
	tr.SetUDPCapability("node-warp", telemetry.UDPUnsupported)
	pc2, err := pool.ListenPacket(context.Background(), M.ParseSocksaddr("quic.example.com:443"))
	if err != nil {
		t.Fatalf("ListenPacket fallback after WARP UDPUnsupported failed: %v", err)
	}
	_ = pc2.Close()
	if warpUDPDials != 1 || vlessUDPDials != 1 {
		t.Fatalf("expected PoolOutbound to skip UDPUnsupported WARP node and use node-vless, got warp=%d vless=%d", warpUDPDials, vlessUDPDials)
	}

	// 3. DialContext("udp", ...) also filters static TCP-only nodes and marks explicit UDP errors without TCP penalty.
	tr2 := telemetry.NewTracker()
	tr2.RecordDial("node-naive", "game.example.com", 5*time.Millisecond, nil)
	tr2.RecordDial("node-socks-tcp", "game.example.com", 10*time.Millisecond, nil)
	tr2.RecordDial("node-hy2", "game.example.com", 60*time.Millisecond, nil)
	var naiveDials, socksDials, hy2Dials int
	pool2 := NewPoolOutbound(PoolOutboundOptions{
		Tag: "PROXY_POOL",
		NodeProvider: &udpAwareTestProvider{
			testNodeProvider: &testNodeProvider{
				candidates: map[string][]string{"PROXY_POOL": {"node-naive", "node-socks-tcp", "node-hy2"}},
				nodes: map[string]adapter.Outbound{
					"node-naive": &funcMockOutbound{
						tag: "node-naive",
						dialDestFn: func(ctx context.Context, network string, dest M.Socksaddr) (net.Conn, error) {
							naiveDials++
							return nil, errors.New("should be skipped")
						},
					},
					"node-socks-tcp": &funcMockOutbound{
						tag: "node-socks-tcp",
						dialDestFn: func(ctx context.Context, network string, dest M.Socksaddr) (net.Conn, error) {
							socksDials++
							return nil, errors.New("socks5: command not supported")
						},
					},
					"node-hy2": &funcMockOutbound{
						tag: "node-hy2",
						dialDestFn: func(ctx context.Context, network string, dest M.Socksaddr) (net.Conn, error) {
							hy2Dials++
							c1, c2 := net.Pipe()
							_ = c2.Close()
							return c1, nil
						},
					},
				},
			},
			staticTCPOnly: map[string]bool{"node-naive": true},
		},
		Tracker: tr2,
	})
	conn, err := pool2.DialContext(context.Background(), "udp", M.ParseSocksaddr("game.example.com:7777"))
	if err != nil {
		t.Fatalf("DialContext(udp) failed: %v", err)
	}
	_ = conn.Close()
	if naiveDials != 0 || socksDials != 1 || hy2Dials != 1 {
		t.Fatalf("expected naive=0 socks=1 hy2=1, got naive=%d socks=%d hy2=%d", naiveDials, socksDials, hy2Dials)
	}
	if sc := tr2.GetScore("node-socks-tcp"); sc.UDPCapability != telemetry.UDPUnsupported || sc.ConsecutiveFailures != 0 || sc.IsBroken {
		t.Fatalf("expected explicit UDP DialContext error to mark UDPUnsupported without TCP penalty, got %+v", sc)
	}
}



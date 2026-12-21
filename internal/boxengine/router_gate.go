package boxengine

import (
	"context"
	"io"
	"net"
	"sync"

	"github.com/sagernet/sing-box/adapter"
	"github.com/sagernet/sing-box/log"
	N "github.com/sagernet/sing/common/network"
)

// routerCloseGate deterministically prevents inbound connections from entering
// sing-box's Router.matchRule once Engine.Close starts, and drains all in-flight
// route/sniff calls before Box.Close tears down RuleSetItem.setList.
type routerCloseGate struct {
	mu     sync.Mutex
	closed bool
	active map[io.Closer]int
	wg     sync.WaitGroup
}

func newRouterCloseGate() *routerCloseGate {
	return &routerCloseGate{
		active: make(map[io.Closer]int),
	}
}

func (g *routerCloseGate) enter(closer io.Closer) bool {
	g.mu.Lock()
	if g.closed {
		g.mu.Unlock()
		return false
	}
	g.wg.Add(1)
	if closer != nil {
		g.active[closer]++
	}
	g.mu.Unlock()
	return true
}

func (g *routerCloseGate) leave(closer io.Closer) {
	if closer != nil {
		g.mu.Lock()
		if n := g.active[closer]; n <= 1 {
			delete(g.active, closer)
		} else {
			g.active[closer] = n - 1
		}
		g.mu.Unlock()
	}
	g.wg.Done()
}

// closeAndDrain closes the gate, cancels boxCtx, forcibly closes any connection
// currently blocked inside routing/sniffing so it unblocks immediately, and waits
// until every active Router call has returned.
func (g *routerCloseGate) closeAndDrain(cancel context.CancelFunc) {
	g.mu.Lock()
	if g.closed {
		g.mu.Unlock()
		g.wg.Wait()
		return
	}
	g.closed = true
	conns := make([]io.Closer, 0, len(g.active))
	for c := range g.active {
		conns = append(conns, c)
	}
	g.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	for _, c := range conns {
		_ = c.Close()
	}
	g.wg.Wait()
}

type gatedInboundRegistry struct {
	adapter.InboundRegistry
	gate *routerCloseGate
}

func (r *gatedInboundRegistry) Create(ctx context.Context, router adapter.Router, logger log.ContextLogger, tag string, inboundType string, options any) (adapter.Inbound, error) {
	if router != nil && r.gate != nil {
		router = &gatedRouter{
			Router: router,
			gate:   r.gate,
		}
	}
	return r.InboundRegistry.Create(ctx, router, logger, tag, inboundType, options)
}

type gatedRouter struct {
	adapter.Router
	gate *routerCloseGate
}

func (r *gatedRouter) PreMatch(metadata adapter.InboundContext, firstPacket []byte) adapter.PreMatchResult {
	if !r.gate.enter(nil) {
		return adapter.PreMatchResult{Action: adapter.PreMatchDrop}
	}
	defer r.gate.leave(nil)
	return r.Router.PreMatch(metadata, firstPacket)
}

func (r *gatedRouter) HijackDNSPacket(ctx context.Context, payload []byte, writer N.PacketWriter, metadata adapter.InboundContext) {
	if !r.gate.enter(nil) {
		return
	}
	defer r.gate.leave(nil)
	r.Router.HijackDNSPacket(ctx, payload, writer, metadata)
}

func (r *gatedRouter) RouteConnection(ctx context.Context, conn net.Conn, metadata adapter.InboundContext) error {
	if !r.gate.enter(conn) {
		if conn != nil {
			_ = conn.Close()
		}
		return net.ErrClosed
	}
	defer r.gate.leave(conn)
	return r.Router.RouteConnection(ctx, conn, metadata)
}

func (r *gatedRouter) RoutePacketConnection(ctx context.Context, conn N.PacketConn, metadata adapter.InboundContext) error {
	if !r.gate.enter(conn) {
		if conn != nil {
			_ = conn.Close()
		}
		return net.ErrClosed
	}
	defer r.gate.leave(conn)
	return r.Router.RoutePacketConnection(ctx, conn, metadata)
}

func (r *gatedRouter) RouteConnectionEx(ctx context.Context, conn net.Conn, metadata adapter.InboundContext, onClose N.CloseHandlerFunc) {
	if !r.gate.enter(conn) {
		N.CloseOnHandshakeFailure(conn, onClose, net.ErrClosed)
		return
	}
	defer r.gate.leave(conn)
	r.Router.RouteConnectionEx(ctx, conn, metadata, onClose)
}

func (r *gatedRouter) RoutePacketConnectionEx(ctx context.Context, conn N.PacketConn, metadata adapter.InboundContext, onClose N.CloseHandlerFunc) {
	if !r.gate.enter(conn) {
		N.CloseOnHandshakeFailure(conn, onClose, net.ErrClosed)
		return
	}
	defer r.gate.leave(conn)
	r.Router.RoutePacketConnectionEx(ctx, conn, metadata, onClose)
}

package boxengine

import (
	"context"
	"net"
	"strings"
	"sync"

	"naive-client/internal/telemetry"

	"github.com/sagernet/sing-box/adapter"
	"github.com/sagernet/sing-tun"
	"github.com/sagernet/sing/common/bufio"
	N "github.com/sagernet/sing/common/network"
	"github.com/sagernet/sing/service"
)

// RouteRuleMeta links a compiled sing-box route rule back to its logical routing lane and display name.
type RouteRuleMeta struct {
	LaneID   string
	RuleName string
	Kind     string // "user", "tailnet", "lan", "infra", "block", "final", "action"
}

// TrafficConnectionTracker implements adapter.ConnectionTracker to collect live throughput,
// active connection counts, per-rule volume, and per-app historical traffic across TCP, UDP, and TUN flows.
type TrafficConnectionTracker struct {
	stats     *telemetry.TrafficStats
	ruleIndex map[adapter.Rule]RouteRuleMeta
}

func newTrafficConnectionTracker(stats *telemetry.TrafficStats, ruleIndex map[adapter.Rule]RouteRuleMeta) *TrafficConnectionTracker {
	return &TrafficConnectionTracker{
		stats:     stats,
		ruleIndex: ruleIndex,
	}
}

func (t *TrafficConnectionTracker) resolveMeta(matchedRule adapter.Rule, matchOutbound adapter.Outbound) RouteRuleMeta {
	if matchOutbound != nil && matchOutbound.Tag() == "block" {
		return RouteRuleMeta{
			LaneID:   telemetry.LaneIDBlockAds,
			RuleName: "Block",
			Kind:     "block",
		}
	}
	if matchedRule != nil && t.ruleIndex != nil {
		if meta, ok := t.ruleIndex[matchedRule]; ok {
			return meta
		}
	}
	return RouteRuleMeta{
		LaneID:   telemetry.LaneIDFinal,
		RuleName: "Final",
		Kind:     "final",
	}
}

func resolveAppNameFromMetadata(metadata adapter.InboundContext) string {
	if procName, _ := extractProcessInfoFromMetadata(&metadata); procName != "" {
		return procName
	}
	if metadata.Source.Addr.IsValid() && !metadata.Source.Addr.IsLoopback() && !metadata.Source.Addr.IsUnspecified() {
		return telemetry.AppNameLAN
	}
	return telemetry.AppNameSystem
}

func resolveTargetFromMetadata(ctx context.Context, metadata adapter.InboundContext) string {
	if dom := extractDomainFromMetadata(metadata); dom != "" {
		return dom
	}
	if metadata.Destination.Addr.IsValid() {
		if ctx != nil {
			if dnsRouter := service.FromContext[adapter.DNSRouter](ctx); dnsRouter != nil {
				if rev, ok := dnsRouter.LookupReverseMapping(metadata.Destination.Addr); ok && rev != "" {
					if clean := strings.Trim(strings.ToLower(strings.TrimSpace(rev)), "."); clean != "" {
						return clean
					}
				}
			}
		}
		return metadata.Destination.Addr.String()
	}
	if fqdn := strings.Trim(strings.ToLower(strings.TrimSpace(metadata.Destination.Fqdn)), "."); fqdn != "" {
		return fqdn
	}
	if dom := strings.Trim(strings.ToLower(strings.TrimSpace(metadata.Domain)), "."); dom != "" {
		return dom
	}
	return ""
}

func shouldSkipTrafficMeta(meta RouteRuleMeta) bool {
	return meta.Kind == "infra" || meta.Kind == "block" || meta.Kind == "action"
}

type trackedConn struct {
	*bufio.CounterConn
	closeOnce sync.Once
	onClose   func()
}

func (c *trackedConn) Upstream() any {
	return c.CounterConn
}

func (c *trackedConn) Close() error {
	c.closeOnce.Do(func() {
		if c.onClose != nil {
			c.onClose()
		}
	})
	return c.CounterConn.Close()
}

type trackedPacketConn struct {
	*bufio.CounterPacketConn
	closeOnce sync.Once
	onClose   func()
}

func (c *trackedPacketConn) Upstream() any {
	return c.CounterPacketConn
}

func (c *trackedPacketConn) Close() error {
	c.closeOnce.Do(func() {
		if c.onClose != nil {
			c.onClose()
		}
	})
	return c.CounterPacketConn.Close()
}

type trafficFlowTracker struct {
	stats      *telemetry.TrafficStats
	appName    string
	laneID     string
	target     string
	openOnce   sync.Once
	closeOnce  sync.Once
	opened     bool
	mu         sync.Mutex
}

func (f *trafficFlowTracker) AttachFlow(handle tun.FlowHandle) {}

func (f *trafficFlowTracker) FlowEstablished() {
	f.openOnce.Do(func() {
		f.mu.Lock()
		f.opened = true
		f.mu.Unlock()
		f.stats.OpenConn(f.appName, f.laneID)
	})
}

func (f *trafficFlowTracker) CountForward(n int) {
	if n > 0 {
		f.stats.AddBytesWithTarget(f.appName, f.laneID, f.target, 0, uint64(n))
	}
}

func (f *trafficFlowTracker) CountReverse(n int) {
	if n > 0 {
		f.stats.AddBytesWithTarget(f.appName, f.laneID, f.target, uint64(n), 0)
	}
}

func (f *trafficFlowTracker) CloseFlow(reason tun.FlowCloseReason) {
	f.closeOnce.Do(func() {
		f.mu.Lock()
		wasOpened := f.opened
		f.mu.Unlock()
		if wasOpened {
			f.stats.CloseConn(f.appName, f.laneID)
		}
	})
}

func (t *TrafficConnectionTracker) RoutedConnection(ctx context.Context, conn net.Conn, metadata adapter.InboundContext, matchedRule adapter.Rule, matchOutbound adapter.Outbound) net.Conn {
	if t == nil || t.stats == nil || conn == nil {
		return conn
	}
	meta := t.resolveMeta(matchedRule, matchOutbound)
	if shouldSkipTrafficMeta(meta) {
		return conn
	}
	appName := resolveAppNameFromMetadata(metadata)
	laneID := meta.LaneID
	target := resolveTargetFromMetadata(ctx, metadata)
	if meta.Kind == "user" && meta.RuleName != "" {
		t.stats.SetLaneName(laneID, meta.RuleName)
	}
	t.stats.OpenConn(appName, laneID)

	// conn is the inbound client socket:
	// Read = bytes sent by client (Upload), Write = bytes sent to client (Download).
	readCounter := []N.CountFunc{func(n int64) {
		if n > 0 {
			t.stats.AddBytesWithTarget(appName, laneID, target, 0, uint64(n))
		}
	}}
	writeCounter := []N.CountFunc{func(n int64) {
		if n > 0 {
			t.stats.AddBytesWithTarget(appName, laneID, target, uint64(n), 0)
		}
	}}

	cc := bufio.NewCounterConn(conn, readCounter, writeCounter)
	return &trackedConn{
		CounterConn: cc,
		onClose: func() {
			t.stats.CloseConn(appName, laneID)
		},
	}
}

func (t *TrafficConnectionTracker) RoutedPacketConnection(ctx context.Context, conn N.PacketConn, metadata adapter.InboundContext, matchedRule adapter.Rule, matchOutbound adapter.Outbound) N.PacketConn {
	if t == nil || t.stats == nil || conn == nil {
		return conn
	}
	meta := t.resolveMeta(matchedRule, matchOutbound)
	if shouldSkipTrafficMeta(meta) {
		return conn
	}
	appName := resolveAppNameFromMetadata(metadata)
	laneID := meta.LaneID
	target := resolveTargetFromMetadata(ctx, metadata)
	if meta.Kind == "user" && meta.RuleName != "" {
		t.stats.SetLaneName(laneID, meta.RuleName)
	}
	t.stats.OpenConn(appName, laneID)

	readCounter := []N.CountFunc{func(n int64) {
		if n > 0 {
			t.stats.AddBytesWithTarget(appName, laneID, target, 0, uint64(n))
		}
	}}
	writeCounter := []N.CountFunc{func(n int64) {
		if n > 0 {
			t.stats.AddBytesWithTarget(appName, laneID, target, uint64(n), 0)
		}
	}}

	cc := bufio.NewCounterPacketConn(conn, readCounter, writeCounter)
	return &trackedPacketConn{
		CounterPacketConn: cc,
		onClose: func() {
			t.stats.CloseConn(appName, laneID)
		},
	}
}

func (t *TrafficConnectionTracker) RoutedFlow(ctx context.Context, metadata adapter.InboundContext, matchedRule adapter.Rule, matchOutbound adapter.Outbound) tun.FlowTracker {
	if t == nil || t.stats == nil {
		return nil
	}
	meta := t.resolveMeta(matchedRule, matchOutbound)
	if shouldSkipTrafficMeta(meta) {
		return nil
	}
	if meta.Kind == "user" && meta.RuleName != "" {
		t.stats.SetLaneName(meta.LaneID, meta.RuleName)
	}
	return &trafficFlowTracker{
		stats:   t.stats,
		appName: resolveAppNameFromMetadata(metadata),
		laneID:  meta.LaneID,
		target:  resolveTargetFromMetadata(ctx, metadata),
	}
}

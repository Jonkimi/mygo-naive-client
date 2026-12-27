package boxengine

import (
	"context"
	"net"
	"net/netip"
	"strings"
	"sync"
	"sync/atomic"

	"naive-client/internal/routing"
	"naive-client/internal/telemetry"
	"naive-client/internal/tunhelper"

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
// active connection snapshots with disconnect support, per-rule volume, and per-app/per-domain historical traffic across TCP, UDP, and TUN flows.
type TrafficConnectionTracker struct {
	mu                 sync.RWMutex
	stats              *telemetry.TrafficStats
	ruleIndex          map[adapter.Rule]RouteRuleMeta
	nodeNameResolver   func(nodeID string) string
	chainedWarpChecker func(nodeID string) bool
}

func newTrafficConnectionTracker(stats *telemetry.TrafficStats, ruleIndex map[adapter.Rule]RouteRuleMeta) *TrafficConnectionTracker {
	idxCopy := make(map[adapter.Rule]RouteRuleMeta, len(ruleIndex))
	for k, v := range ruleIndex {
		idxCopy[k] = v
	}
	return &TrafficConnectionTracker{
		stats:     stats,
		ruleIndex: idxCopy,
	}
}

// UpdateRuleNames hot-updates display names of user rules in the tracker without restarting the engine.
func (t *TrafficConnectionTracker) UpdateRuleNames(namesByID map[string]string) {
	if t == nil || len(namesByID) == 0 {
		return
	}
	t.mu.Lock()
	for r, meta := range t.ruleIndex {
		if (meta.Kind == "user" || meta.Kind == "block") && meta.LaneID != "" {
			if name, ok := namesByID[meta.LaneID]; ok && name != "" {
				meta.RuleName = name
				t.ruleIndex[r] = meta
			}
		}
	}
	t.mu.Unlock()
	if t.stats != nil {
		for id, name := range namesByID {
			if id != "" && name != "" {
				t.stats.SetLaneName(id, name)
			}
		}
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
	if matchedRule != nil {
		t.mu.RLock()
		meta, ok := t.ruleIndex[matchedRule]
		t.mu.RUnlock()
		if ok {
			return meta
		}
	}
	return RouteRuleMeta{
		LaneID:   telemetry.LaneIDFinal,
		RuleName: "Final",
		Kind:     "final",
	}
}

func (t *TrafficConnectionTracker) resolveOutboundInfo(target string, matchOutbound adapter.Outbound) (nodeID, label string, chainedWarp bool) {
	if matchOutbound == nil {
		return "", "", false
	}
	tag := strings.TrimSpace(matchOutbound.Tag())
	current := matchOutbound
	for {
		if bo, ok := current.(*blockerOutbound); ok {
			current = bo.Outbound
			continue
		}
		break
	}
	if pool, ok := current.(*PoolOutbound); ok {
		candID := pool.SelectCandidate(target)
		if candID == "" {
			targets := pool.Targets()
			if len(targets) == 1 && targets[0].Kind == routing.TargetNode {
				candID = targets[0].Value
			}
		}
		if candID != "" {
			label = candID
			if t.nodeNameResolver != nil {
				if resolved := strings.TrimSpace(t.nodeNameResolver(candID)); resolved != "" {
					label = resolved
				}
			}
			if t.chainedWarpChecker != nil && t.chainedWarpChecker(candID) {
				chainedWarp = true
				label += " → WARP"
			}
			return candID, label, chainedWarp
		}
	}
	if strings.HasPrefix(tag, "node-") {
		label = tag
		if t.nodeNameResolver != nil {
			if resolved := strings.TrimSpace(t.nodeNameResolver(tag)); resolved != "" {
				label = resolved
			}
		}
		if t.chainedWarpChecker != nil && t.chainedWarpChecker(tag) {
			chainedWarp = true
			label += " → WARP"
		}
		return tag, label, chainedWarp
	}
	return tag, tag, false
}

var (
	tunLocalPrefixV4 = netip.MustParsePrefix(tunhelper.TunIPv4Prefix)
	tunLocalPrefixV6 = netip.MustParsePrefix(tunhelper.TunIPv6Prefix)
)

func isLocalTunSourceAddr(addr netip.Addr) bool {
	if !addr.IsValid() {
		return false
	}
	addr = addr.Unmap()
	return tunLocalPrefixV4.Contains(addr) || tunLocalPrefixV6.Contains(addr)
}

func resolveAppNameFromMetadata(metadata adapter.InboundContext) string {
	if procName, _ := extractProcessInfoFromMetadata(&metadata); procName != "" {
		return procName
	}
	if metadata.InboundType == "tun" || metadata.Inbound == "tun-in" || isLocalTunSourceAddr(metadata.Source.Addr) {
		return telemetry.AppNameSystem
	}
	if metadata.Source.Addr.IsValid() && !metadata.Source.Addr.IsLoopback() && !metadata.Source.Addr.IsUnspecified() {
		return telemetry.AppNameLAN
	}
	return telemetry.AppNameSystem
}

func resolveDestIPFromMetadata(metadata adapter.InboundContext) string {
	if !metadata.Destination.Addr.IsValid() {
		return ""
	}
	return metadata.Destination.Addr.Unmap().String()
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
	stats          *telemetry.TrafficStats
	network        string
	appName        string
	laneID         string
	target         string
	destIP         string
	port           uint16
	outboundNodeID string
	outboundLabel  string
	chainedWarp    bool

	connID      atomic.Uint64
	openOnce    sync.Once
	closeOnce   sync.Once
	opened      bool
	forceClosed bool
	handle      tun.FlowHandle
	mu          sync.Mutex
}

func (f *trafficFlowTracker) AttachFlow(handle tun.FlowHandle) {
	f.mu.Lock()
	f.handle = handle
	alreadyForceClosed := f.forceClosed
	f.mu.Unlock()
	if alreadyForceClosed && handle != nil {
		handle.CloseFlow()
	}
}

func (f *trafficFlowTracker) forceClose() {
	f.mu.Lock()
	f.forceClosed = true
	handle := f.handle
	wasOpened := f.opened
	id := f.connID.Load()
	f.mu.Unlock()
	if handle != nil {
		handle.CloseFlow()
	}
	if wasOpened && id != 0 {
		f.closeOnce.Do(func() {
			f.stats.CloseTrackedConn(id)
		})
	}
}

func (f *trafficFlowTracker) FlowEstablished() {
	f.openOnce.Do(func() {
		id := f.stats.OpenTrackedConn(telemetry.ActiveConnMeta{
			Network:        f.network,
			AppName:        f.appName,
			Target:         f.target,
			DestIP:         f.destIP,
			Port:           f.port,
			LaneID:         f.laneID,
			OutboundNodeID: f.outboundNodeID,
			OutboundLabel:  f.outboundLabel,
			ChainedWarp:    f.chainedWarp,
			CloseFn:        f.forceClose,
		})
		f.mu.Lock()
		f.connID.Store(id)
		f.opened = true
		alreadyForceClosed := f.forceClosed
		f.mu.Unlock()
		if alreadyForceClosed {
			f.closeOnce.Do(func() {
				f.stats.CloseTrackedConn(id)
			})
		}
	})
}

func (f *trafficFlowTracker) CountForward(n int) {
	if n > 0 {
		f.stats.AddConnBytes(f.connID.Load(), f.appName, f.laneID, f.target, 0, uint64(n))
	}
}

func (f *trafficFlowTracker) CountReverse(n int) {
	if n > 0 {
		f.stats.AddConnBytes(f.connID.Load(), f.appName, f.laneID, f.target, uint64(n), 0)
	}
}

func (f *trafficFlowTracker) CloseFlow(reason tun.FlowCloseReason) {
	f.closeOnce.Do(func() {
		f.mu.Lock()
		wasOpened := f.opened
		id := f.connID.Load()
		f.mu.Unlock()
		if wasOpened && id != 0 {
			f.stats.CloseTrackedConn(id)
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
	outboundNodeID, outboundLabel, chainedWarp := t.resolveOutboundInfo(target, matchOutbound)
	if meta.Kind == "user" && meta.RuleName != "" {
		t.stats.SetLaneName(laneID, meta.RuleName)
	}

	var connID atomic.Uint64
	// conn is the inbound client socket:
	// Read = bytes sent by client (Upload), Write = bytes sent to client (Download).
	readCounter := []N.CountFunc{func(n int64) {
		if n > 0 {
			t.stats.AddConnBytes(connID.Load(), appName, laneID, target, 0, uint64(n))
		}
	}}
	writeCounter := []N.CountFunc{func(n int64) {
		if n > 0 {
			t.stats.AddConnBytes(connID.Load(), appName, laneID, target, uint64(n), 0)
		}
	}}

	tc := &trackedConn{
		CounterConn: bufio.NewCounterConn(conn, readCounter, writeCounter),
	}
	var closeMu sync.Mutex
	var closedEarly bool
	tc.onClose = func() {
		closeMu.Lock()
		id := connID.Load()
		if id == 0 {
			closedEarly = true
			closeMu.Unlock()
			return
		}
		closeMu.Unlock()
		t.stats.CloseTrackedConn(id)
	}

	id := t.stats.OpenTrackedConn(telemetry.ActiveConnMeta{
		Network:        "tcp",
		AppName:        appName,
		Target:         target,
		DestIP:         resolveDestIPFromMetadata(metadata),
		Port:           metadata.Destination.Port,
		LaneID:         laneID,
		OutboundNodeID: outboundNodeID,
		OutboundLabel:  outboundLabel,
		ChainedWarp:    chainedWarp,
		CloseFn:        func() { _ = tc.Close() },
	})
	closeMu.Lock()
	connID.Store(id)
	needClose := closedEarly
	closeMu.Unlock()
	if needClose {
		t.stats.CloseTrackedConn(id)
	}
	return tc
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
	outboundNodeID, outboundLabel, chainedWarp := t.resolveOutboundInfo(target, matchOutbound)
	if meta.Kind == "user" && meta.RuleName != "" {
		t.stats.SetLaneName(laneID, meta.RuleName)
	}

	var connID atomic.Uint64
	readCounter := []N.CountFunc{func(n int64) {
		if n > 0 {
			t.stats.AddConnBytes(connID.Load(), appName, laneID, target, 0, uint64(n))
		}
	}}
	writeCounter := []N.CountFunc{func(n int64) {
		if n > 0 {
			t.stats.AddConnBytes(connID.Load(), appName, laneID, target, uint64(n), 0)
		}
	}}

	tc := &trackedPacketConn{
		CounterPacketConn: bufio.NewCounterPacketConn(conn, readCounter, writeCounter),
	}
	var closeMu sync.Mutex
	var closedEarly bool
	tc.onClose = func() {
		closeMu.Lock()
		id := connID.Load()
		if id == 0 {
			closedEarly = true
			closeMu.Unlock()
			return
		}
		closeMu.Unlock()
		t.stats.CloseTrackedConn(id)
	}

	id := t.stats.OpenTrackedConn(telemetry.ActiveConnMeta{
		Network:        "udp",
		AppName:        appName,
		Target:         target,
		DestIP:         resolveDestIPFromMetadata(metadata),
		Port:           metadata.Destination.Port,
		LaneID:         laneID,
		OutboundNodeID: outboundNodeID,
		OutboundLabel:  outboundLabel,
		ChainedWarp:    chainedWarp,
		CloseFn:        func() { _ = tc.Close() },
	})
	closeMu.Lock()
	connID.Store(id)
	needClose := closedEarly
	closeMu.Unlock()
	if needClose {
		t.stats.CloseTrackedConn(id)
	}
	return tc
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
	target := resolveTargetFromMetadata(ctx, metadata)
	netName := metadata.Network
	if netName == "" {
		netName = "tcp"
	}
	outboundNodeID, outboundLabel, chainedWarp := t.resolveOutboundInfo(target, matchOutbound)
	return &trafficFlowTracker{
		stats:          t.stats,
		network:        netName,
		appName:        resolveAppNameFromMetadata(metadata),
		laneID:         meta.LaneID,
		target:         target,
		destIP:         resolveDestIPFromMetadata(metadata),
		port:           metadata.Destination.Port,
		outboundNodeID: outboundNodeID,
		outboundLabel:  outboundLabel,
		chainedWarp:    chainedWarp,
	}
}

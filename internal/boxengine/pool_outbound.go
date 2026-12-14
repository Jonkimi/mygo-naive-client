package boxengine

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"naive-client/internal/blocker"
	"naive-client/internal/config"
	"naive-client/internal/routing"
	"naive-client/internal/telemetry"
	"naive-client/internal/warp"

	"github.com/sagernet/sing-box/adapter"
	"github.com/sagernet/sing/common/buf"
	"github.com/sagernet/sing/common/bufio"
	M "github.com/sagernet/sing/common/metadata"
	N "github.com/sagernet/sing/common/network"
)

type poolDialContextKey struct{}

func withPoolDial(ctx context.Context) context.Context {
	return context.WithValue(ctx, poolDialContextKey{}, true)
}

func isPoolDialContext(ctx context.Context) bool {
	if ctx == nil {
		return false
	}
	v, _ := ctx.Value(poolDialContextKey{}).(bool)
	return v
}

// NodeProvider abstracts the dynamic discovery of active nodes and their Outbounds.
type NodeProvider interface {
	GetCandidates(poolTag string) []string
	GetOutbound(nodeID string) (adapter.Outbound, bool)
	IsSidecar(nodeID string) bool
}

type warpDomainResolverProvider interface {
	ResolveWarpDomain(ctx context.Context, nodeID string, ob adapter.Outbound, dest M.Socksaddr) (M.Socksaddr, error)
}

type nodeIPv6Provider interface {
	GetNodeIPv6Mode(nodeID string) string
	IsWarpNode(nodeID string) bool
}

type nodeUDPProvider interface {
	GetNodeUDPMode(nodeID string) string
	IsStaticTCPOnly(nodeID string) bool
}

type ruleNameResolverProvider interface {
	ResolveRuleNameFromContext(ctx context.Context) string
}

func resolveRuleName(ctx context.Context, provider NodeProvider) string {
	if rp, ok := provider.(ruleNameResolverProvider); ok {
		if name := rp.ResolveRuleNameFromContext(ctx); name != "" {
			return name
		}
	}
	if ctx != nil {
		if inboundCtx := adapter.ContextFrom(ctx); inboundCtx != nil {
			if raw := strings.TrimSpace(inboundCtx.RouteRule); raw != "" {
				return raw
			}
			return "Final"
		}
	}
	return ""
}

type poolDialAttempt struct {
	candID            string
	useDomainFallback bool
	forcedCap         bool
	forcedUDPCap      bool
}

// PoolOutboundOptions defines configuration for a PoolOutbound instance.
type PoolOutboundOptions struct {
	Tag                      string
	PoolTag                  string
	Targets                  []routing.TargetRef
	DispatchPolicy           string
	FallbackToPool           bool
	Tracker                  *telemetry.Tracker
	FailureMonitor           *telemetry.FailureMonitor
	NodeProvider             NodeProvider
	OnTelemetryUpdate        func()
	Blocker                  *blocker.Engine
	FirstPacketTimeout       time.Duration
	FirstPacketStall         time.Duration
	NonTLSFirstPacketTimeout time.Duration
	Now                      func() time.Time
}

// PoolOutbound implements sing-box adapter.Outbound to dynamically route traffic across node pools.
type PoolOutbound struct {
	tag               string
	poolTag           string
	targets           []routing.TargetRef
	dispatchPolicy    string
	fallbackToPool    bool
	tracker           *telemetry.Tracker
	failureMonitor    *telemetry.FailureMonitor
	provider          NodeProvider
	onTelemetryUpdate func()
	blocker           *blocker.Engine
	firstRTTCfg       firstRTTConfig
	nowFn             func() time.Time
	mu                sync.RWMutex
}

// NewPoolOutbound creates a new adaptive proxy pool outbound.
func NewPoolOutbound(opts PoolOutboundOptions) *PoolOutbound {
	policy := routing.DispatchSmart
	if strings.EqualFold(strings.TrimSpace(opts.DispatchPolicy), routing.DispatchOrder) {
		policy = routing.DispatchOrder
	}
	cfg := defaultFirstRTTConfig()
	if opts.FirstPacketTimeout > 0 {
		cfg.tlsTimeout = opts.FirstPacketTimeout
	}
	if opts.FirstPacketStall > 0 {
		cfg.tlsStall = opts.FirstPacketStall
	}
	if opts.NonTLSFirstPacketTimeout > 0 {
		cfg.nonTLSTimeout = opts.NonTLSFirstPacketTimeout
	}
	nowFn := opts.Now
	if nowFn == nil {
		nowFn = time.Now
	}
	return &PoolOutbound{
		tag:               opts.Tag,
		poolTag:           opts.PoolTag,
		targets:           routing.NormalizeTargets(opts.Targets),
		dispatchPolicy:    policy,
		fallbackToPool:    opts.FallbackToPool,
		tracker:           opts.Tracker,
		failureMonitor:    opts.FailureMonitor,
		provider:          opts.NodeProvider,
		onTelemetryUpdate: opts.OnTelemetryUpdate,
		blocker:           opts.Blocker,
		firstRTTCfg:       cfg,
		nowFn:             nowFn,
	}
}

func (p *PoolOutbound) Targets() []routing.TargetRef {
	return append([]routing.TargetRef(nil), p.targets...)
}

func (p *PoolOutbound) DispatchPolicy() string {
	return p.dispatchPolicy
}

func (p *PoolOutbound) FallbackToPool() bool {
	return p.fallbackToPool
}

func (p *PoolOutbound) Type() string {
	return "pool"
}

func (p *PoolOutbound) Tag() string {
	return p.tag
}

func (p *PoolOutbound) Network() []string {
	return []string{"tcp", "udp"}
}

func (p *PoolOutbound) Dependencies() []string {
	return nil
}

var _ adapter.Referrer = (*PoolOutbound)(nil)

// References reports all candidate node outbound tags this pool can dispatch to
// so sing-box's ReferenceManager preserves idle connection pooling on them.
func (p *PoolOutbound) References() []string {
	if p.provider == nil {
		return nil
	}
	lookup := p.provider.GetCandidates
	if ap, ok := p.provider.(interface{ AllCandidates(string) []string }); ok {
		lookup = ap.AllCandidates
	}
	seen := make(map[string]bool)
	var refs []string
	addIDs := func(ids []string) {
		for _, id := range ids {
			if id == "" {
				continue
			}
			tag := id
			if !strings.HasPrefix(tag, "node-") {
				tag = "node-" + tag
			}
			if !seen[tag] {
				seen[tag] = true
				refs = append(refs, tag)
			}
		}
	}
	if len(p.targets) == 0 {
		tagKey := p.poolTag
		if tagKey == "" {
			tagKey = p.tag
		}
		addIDs(lookup(tagKey))
		return refs
	}
	for _, t := range p.targets {
		switch t.Kind {
		case routing.TargetNode:
			addIDs([]string{t.Value})
		case routing.TargetTag:
			addIDs(lookup(t.Value))
		}
	}
	if p.fallbackToPool {
		addIDs(lookup("PROXY_POOL"))
	}
	return refs
}

func extractTargetHost(ctx context.Context, destination M.Socksaddr) string {
	if destination.IsFqdn() || destination.Fqdn != "" {
		return destination.Fqdn
	}
	if ctx != nil {
		if inboundCtx := adapter.ContextFrom(ctx); inboundCtx != nil && inboundCtx.Domain != "" {
			return inboundCtx.Domain
		}
	}
	if destination.IsIP() {
		return destination.Addr.String()
	}
	return destination.AddrString()
}

// orderCandidates sorts candidate node IDs according to tracker affinity and quality score.
func (p *PoolOutbound) orderCandidates(candidates []string, targetHost string) []string {
	if len(candidates) <= 1 || p.tracker == nil {
		return candidates
	}

	bestID, _, hasBest := p.tracker.PeekBest(candidates, targetHost)

	// Sort remaining by score
	type candidateScore struct {
		id    string
		score float64
	}
	scores := make([]candidateScore, 0, len(candidates))
	for _, c := range candidates {
		sc := p.tracker.GetScore(c)
		scores = append(scores, candidateScore{id: c, score: sc.Score})
	}
	sort.SliceStable(scores, func(i, j int) bool {
		return scores[i].score < scores[j].score
	})

	ordered := make([]string, 0, len(candidates))
	if hasBest {
		ordered = append(ordered, bestID)
	}
	for _, s := range scores {
		if hasBest && s.id == bestID {
			continue
		}
		ordered = append(ordered, s.id)
	}
	return ordered
}

func (p *PoolOutbound) candidatesForTarget(t routing.TargetRef) []string {
	if p.provider == nil {
		return nil
	}
	switch t.Kind {
	case routing.TargetNode:
		return p.provider.GetCandidates("node:" + t.Value)
	case routing.TargetTag:
		return p.provider.GetCandidates(t.Value)
	default:
		return nil
	}
}

func (p *PoolOutbound) isCandidateBroken(candID string) bool {
	if p.tracker == nil {
		return false
	}
	return p.tracker.GetScore(candID).IsBroken
}

func (p *PoolOutbound) resolveOrderedCandidates(targetHost string) []string {
	if p.provider == nil {
		return nil
	}
	if len(p.targets) == 0 {
		tagKey := p.poolTag
		if tagKey == "" {
			tagKey = p.tag
		}
		candidates := p.provider.GetCandidates(tagKey)
		if len(candidates) == 0 {
			return nil
		}
		return p.orderCandidates(candidates, targetHost)
	}

	seen := make(map[string]bool)
	dedup := func(list []string) []string {
		var out []string
		for _, id := range list {
			if id == "" || seen[id] {
				continue
			}
			seen[id] = true
			out = append(out, id)
		}
		return out
	}

	if p.dispatchPolicy == routing.DispatchOrder {
		var healthyOrdered []string
		var brokenOrdered []string
		appendTier := func(cands []string) {
			if len(cands) == 0 {
				return
			}
			var healthy, broken []string
			for _, id := range cands {
				if p.isCandidateBroken(id) {
					broken = append(broken, id)
				} else {
					healthy = append(healthy, id)
				}
			}
			if len(healthy) > 0 {
				healthyOrdered = append(healthyOrdered, p.orderCandidates(healthy, targetHost)...)
			}
			if len(broken) > 0 {
				brokenOrdered = append(brokenOrdered, p.orderCandidates(broken, targetHost)...)
			}
		}

		for _, t := range p.targets {
			appendTier(dedup(p.candidatesForTarget(t)))
		}
		if p.fallbackToPool {
			appendTier(dedup(p.provider.GetCandidates("PROXY_POOL")))
		}
		return append(healthyOrdered, brokenOrdered...)
	}

	var primary []string
	for _, t := range p.targets {
		primary = append(primary, dedup(p.candidatesForTarget(t))...)
	}
	ordered := p.orderCandidates(primary, targetHost)
	if p.fallbackToPool {
		fb := dedup(p.provider.GetCandidates("PROXY_POOL"))
		if len(fb) > 0 {
			ordered = append(ordered, p.orderCandidates(fb, targetHost)...)
		}
	}
	return ordered
}

// SelectCandidate returns the top-ranked candidate node ID for targetHost in this pool.
func (p *PoolOutbound) SelectCandidate(targetHost string) string {
	ordered := p.resolveOrderedCandidates(targetHost)
	if len(ordered) == 0 {
		return ""
	}
	return ordered[0]
}

func (p *PoolOutbound) resolveNodeName(candID string) string {
	if np, ok := p.provider.(interface{ GetNodeName(string) string }); ok {
		if name := np.GetNodeName(candID); name != "" {
			return name
		}
	}
	return candID
}

func formatConnectionError(err error) string {
	if err == nil {
		return ""
	}
	errStr := strings.ToLower(err.Error())
	if strings.Contains(errStr, "no active proxy") || strings.Contains(errStr, "no candidates") {
		return "节点未启动"
	}
	if errors.Is(err, errFirstPacketAborted) {
		return "首包未响应中断"
	}
	if errors.Is(err, io.EOF) || strings.Contains(errStr, "unexpected eof") || strings.Contains(errStr, "eof") {
		return "远端断开: EOF"
	}
	if strings.Contains(errStr, "connection reset") || strings.Contains(errStr, "reset by peer") {
		return "连接重置: RST"
	}
	if strings.Contains(errStr, "timeout") || strings.Contains(errStr, "deadline exceeded") {
		return "连接超时"
	}
	if strings.Contains(errStr, "connection refused") {
		return "拒绝连接"
	}
	if strings.Contains(errStr, "handshake") || strings.Contains(errStr, "tls") {
		return "TLS握手失败"
	}
	if strings.Contains(errStr, "no route to host") {
		return "无可用路由"
	}
	if strings.Contains(errStr, "network is unreachable") {
		return "网络不可达"
	}
	if strings.Contains(errStr, "permission denied") || strings.Contains(errStr, "operation not permitted") {
		return "权限拒绝"
	}
	return "连接失败"
}

func (p *PoolOutbound) resolveCandidateDestination(ctx context.Context, candID string, ob adapter.Outbound, destination M.Socksaddr) (M.Socksaddr, error) {
	if !destination.IsDomain() {
		return destination, nil
	}
	if wp, ok := p.provider.(warpDomainResolverProvider); ok {
		return wp.ResolveWarpDomain(ctx, candID, ob, destination)
	}
	return destination, nil
}

func extractSniffedDomain(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	inboundCtx := adapter.ContextFrom(ctx)
	if inboundCtx == nil {
		return ""
	}
	dom := strings.Trim(strings.ToLower(strings.TrimSpace(inboundCtx.Domain)), ".")
	if dom == "" || net.ParseIP(dom) != nil {
		return ""
	}
	return dom
}

func (p *PoolOutbound) effectiveIPv6Capability(candID string) (telemetry.IPv6Capability, bool) {
	if np, ok := p.provider.(nodeIPv6Provider); ok {
		switch config.NormalizeIPv6Mode(np.GetNodeIPv6Mode(candID)) {
		case config.IPv6ModeSupported:
			return telemetry.IPv6Supported, true
		case config.IPv6ModeUnsupported:
			return telemetry.IPv6Unsupported, true
		}
		if np.IsWarpNode(candID) {
			return telemetry.IPv6Supported, true
		}
	}
	if p.tracker != nil {
		cap, _ := p.tracker.GetIPv6Capability(candID)
		return cap, false
	}
	return telemetry.IPv6Unknown, false
}

func outboundSupportsUDP(ob adapter.Outbound) bool {
	if ob == nil {
		return true
	}
	nets := ob.Network()
	if len(nets) == 0 {
		return true
	}
	for _, n := range nets {
		if strings.EqualFold(n, N.NetworkUDP) {
			return true
		}
	}
	return false
}

func (p *PoolOutbound) effectiveUDPCapability(candID string) (telemetry.UDPCapability, bool) {
	if up, ok := p.provider.(nodeUDPProvider); ok {
		if up.IsStaticTCPOnly(candID) {
			return telemetry.UDPUnsupported, true
		}
		switch config.NormalizeUDPMode(up.GetNodeUDPMode(candID)) {
		case config.UDPModeSupported:
			return telemetry.UDPSupported, true
		case config.UDPModeUnsupported:
			return telemetry.UDPUnsupported, true
		}
	}
	if p.provider != nil {
		if ob, ok := p.provider.GetOutbound(candID); ok && ob != nil && !outboundSupportsUDP(ob) {
			return telemetry.UDPUnsupported, true
		}
	}
	isWarp := false
	if np, ok := p.provider.(nodeIPv6Provider); ok && np.IsWarpNode(candID) {
		isWarp = true
	}
	if p.tracker != nil {
		cap, _ := p.tracker.GetUDPCapability(candID)
		if cap != telemetry.UDPUnknown {
			return cap, false
		}
	}
	if isWarp {
		return telemetry.UDPSupported, false
	}
	return telemetry.UDPUnknown, false
}

func (p *PoolOutbound) buildPacketAttempts(ordered []string, dest M.Socksaddr, sniffedDomain string) ([]poolDialAttempt, bool) {
	var udpSupported, udpUnknown []string
	forcedMap := make(map[string]bool, len(ordered))
	for _, id := range ordered {
		cap, forced := p.effectiveUDPCapability(id)
		forcedMap[id] = forced
		switch cap {
		case telemetry.UDPSupported:
			udpSupported = append(udpSupported, id)
		case telemetry.UDPUnsupported:
			// Skip statically TCP-only, manually disabled, and actively blackholed nodes.
			continue
		default:
			udpUnknown = append(udpUnknown, id)
		}
	}
	if len(udpSupported) == 0 && len(udpUnknown) == 0 {
		return nil, true
	}

	var attempts []poolDialAttempt
	if len(udpSupported) > 0 {
		attempts = append(attempts, p.buildDialAttempts(udpSupported, dest, sniffedDomain)...)
	}
	if len(udpUnknown) > 0 {
		attempts = append(attempts, p.buildDialAttempts(udpUnknown, dest, sniffedDomain)...)
	}
	for i := range attempts {
		attempts[i].forcedUDPCap = forcedMap[attempts[i].candID]
	}
	return attempts, false
}

func (p *PoolOutbound) buildDialAttempts(ordered []string, dest M.Socksaddr, sniffedDomain string) []poolDialAttempt {
	if !dest.IsIPv6() {
		attempts := make([]poolDialAttempt, 0, len(ordered))
		for _, id := range ordered {
			attempts = append(attempts, poolDialAttempt{candID: id})
		}
		return attempts
	}
	var supported, unknown, unsupported []poolDialAttempt
	for _, id := range ordered {
		cap, forced := p.effectiveIPv6Capability(id)
		switch cap {
		case telemetry.IPv6Supported:
			supported = append(supported, poolDialAttempt{candID: id, forcedCap: forced})
		case telemetry.IPv6Unsupported:
			if sniffedDomain != "" {
				unsupported = append(unsupported, poolDialAttempt{
					candID:            id,
					useDomainFallback: true,
					forcedCap:         forced,
				})
			}
		default:
			unknown = append(unknown, poolDialAttempt{candID: id, forcedCap: forced})
		}
	}
	attempts := make([]poolDialAttempt, 0, len(supported)+len(unknown)+len(unsupported))
	attempts = append(attempts, supported...)
	attempts = append(attempts, unknown...)
	attempts = append(attempts, unsupported...)
	return attempts
}

func (p *PoolOutbound) markPassiveIPv6Supported(candID string, forced bool) {
	if forced || p.tracker == nil {
		return
	}
	if cap, _ := p.tracker.GetIPv6Capability(candID); cap == telemetry.IPv6Unknown {
		p.tracker.SetIPv6Capability(candID, telemetry.IPv6Supported)
	}
}

func (p *PoolOutbound) dialAttempt(
	ctx, dialCtx context.Context,
	network string,
	destination M.Socksaddr,
	sniffedDomain, targetHost, sourceKey string,
	attempt poolDialAttempt,
	singleCandidate bool,
) (conn net.Conn, err error, abort bool, ipv6Unsupported bool) {
	ob, ok := p.provider.GetOutbound(attempt.candID)
	if !ok || ob == nil {
		return nil, nil, false, false
	}

	isSidecar := false
	if p.provider != nil {
		isSidecar = p.provider.IsSidecar(attempt.candID)
	}

	attemptDest := destination
	if attempt.useDomainFallback && sniffedDomain != "" {
		attemptDest = M.Socksaddr{Fqdn: sniffedDomain, Port: destination.Port}
	}

	start := time.Now()
	candDest, err := p.resolveCandidateDestination(dialCtx, attempt.candID, ob, attemptDest)
	if err != nil && (errors.Is(err, warp.ErrNoDNSRecords) || (ctx != nil && errors.Is(ctx.Err(), context.Canceled)) || errors.Is(err, context.Canceled)) {
		if sourceKey != "" && p.blocker != nil && p.blocker.Logger() != nil {
			p.blocker.Logger().AnnotateBySource(sourceKey, formatConnectionError(err))
		}
		return nil, err, true, false
	}
	if err == nil {
		conn, err = ob.DialContext(dialCtx, network, candDest)
	}
	rtt := time.Since(start)

	if err != nil {
		if errors.Is(err, warp.ErrNoDNSRecords) || (ctx != nil && errors.Is(ctx.Err(), context.Canceled)) || errors.Is(err, context.Canceled) {
			if sourceKey != "" && p.blocker != nil && p.blocker.Logger() != nil {
				p.blocker.Logger().AnnotateBySource(sourceKey, formatConnectionError(err))
			}
			return nil, err, true, false
		}
		if strings.HasPrefix(strings.ToLower(network), "udp") && telemetry.IsUDPUnsupportedError(err) {
			if !attempt.forcedUDPCap && p.tracker != nil {
				p.tracker.RecordPassiveUDPFailure(attempt.candID, err)
				if p.onTelemetryUpdate != nil {
					p.onTelemetryUpdate()
				}
			}
			return nil, err, false, false
		}
		if attemptDest.IsIPv6() && telemetry.IsIPv6UnsupportedError(err) {
			if !attempt.forcedCap && p.tracker != nil {
				p.tracker.RecordPassiveIPv6Failure(attempt.candID, attemptDest.Addr.String(), err)
			}
			return nil, err, false, true
		}
		if p.tracker != nil {
			if isSidecar {
				p.tracker.RecordDial(attempt.candID, targetHost, 0, err)
			} else {
				p.tracker.RecordDial(attempt.candID, targetHost, rtt, err)
			}
		}
		return nil, err, false, false
	}

	if isSidecar && network == "tcp" {
		// Sidecar outbounds connect to localhost (127.0.0.1:allocPort).
		// Local loopback TCP acceptance does not mean the remote proxy tunnel succeeded.
		// Defer both dial success/failure and real internet TTFB RTT recording to wrapFirstRTTConn
		// so remote timeouts, resets, and blackholes accurately update SuccessRate and CircuitBreaker.
		destPort := destination.Port
		poolTag := p.tag
		candID := attempt.candID
		forcedCap := attempt.forcedCap
		attemptIsV6 := attemptDest.IsIPv6()
		attemptV6Host := ""
		if attemptIsV6 {
			attemptV6Host = attemptDest.Addr.String()
		}
		var stalledPenalized atomic.Bool
		wrapped := wrapFirstRTTConnWithConfig(conn, p.firstRTTCfg, func(realRTT time.Duration, isTLS bool, firstErr error) {
			skipPenalty := firstErr != nil && attemptIsV6 && telemetry.IsIPv6UnsupportedError(firstErr)
			if skipPenalty {
				if !forcedCap && p.tracker != nil {
					p.tracker.RecordPassiveIPv6Failure(candID, attemptV6Host, firstErr)
				}
			} else if firstErr == nil && attemptIsV6 {
				p.markPassiveIPv6Supported(candID, forcedCap)
			}
			if !skipPenalty && p.tracker != nil && !errors.Is(firstErr, errPreWriteAborted) {
				trackerRTT := realRTT
				if firstErr == nil {
					// Only plausible first-response RTTs feed the tracker; the log keeps the real value.
					if trackerRTT < minValidFirstRTT {
						trackerRTT = 0
					} else if trackerRTT > maxValidFirstRTT {
						trackerRTT = maxValidFirstRTT
					}
				}
				if !isTLS && firstErr == nil && realRTT >= telemetry.SeverePacketLossRTT {
					// For non-TLS traffic, latencies >= SeverePacketLossRTT (3000ms) typically reflect
					// backend application computation (e.g. AI inference, slow search, report export)
					// rather than network RTO packet loss.
					// Pass trackerRTT = 0 to record a successful dial and maintain domain affinity
					// without contaminating network EWMA or triggering false packet-loss stalls.
					trackerRTT = 0
				}
				if stalledPenalized.Load() {
					if firstErr == nil && trackerRTT > 0 {
						p.tracker.RecordRecoveredStalledDial(candID, trackerRTT)
					}
				} else {
					p.tracker.RecordDial(candID, targetHost, trackerRTT, firstErr)
				}
			}
			if firstErr != nil && sourceKey != "" && p.blocker != nil && p.blocker.Logger() != nil {
				p.blocker.Logger().AnnotateFailureBySource(sourceKey, formatConnectionError(firstErr), realRTT)
			} else if firstErr == nil && sourceKey != "" && p.blocker != nil && p.blocker.Logger() != nil {
				p.blocker.Logger().AnnotateDurationBySource(sourceKey, realRTT)
			}
			if !skipPenalty && firstErr != nil && !errors.Is(firstErr, errPreWriteAborted) && p.failureMonitor != nil && singleCandidate {
				p.failureMonitor.Record(telemetry.FailureEvent{
					Category:       telemetry.FailureProxy,
					Target:         targetHost,
					Port:           destPort,
					OriginalAction: poolTag,
					OriginalRule:   resolveRuleName(ctx, p.provider),
					Error:          firstErr,
				})
			}
			if p.onTelemetryUpdate != nil {
				p.onTelemetryUpdate()
			}
		}, func() {
			if p.tracker != nil && p.tracker.RecordStall(candID, targetHost) {
				stalledPenalized.Store(true)
			}
			if p.onTelemetryUpdate != nil {
				p.onTelemetryUpdate()
			}
		})
		if fc, ok := wrapped.(*firstRTTConn); ok {
			fc.dialCtx = ctx
		}
		return wrapped, nil, false, false
	}

	if attemptDest.IsIPv6() && network == "tcp" && !attempt.forcedCap && p.tracker != nil {
		// Native sing-box outbounds (VLESS/VMess/Trojan/SS) use lazy early-data dials where
		// DialContext succeeds before the remote server dials the IPv6 target. Wait for the
		// first real response byte before passively marking IPv6Supported.
		candID := attempt.candID
		forcedCap := attempt.forcedCap
		attemptV6Host := attemptDest.Addr.String()
		conn = &ipv6FirstReadConn{
			Conn: conn,
			onResult: func(readErr error) {
				if readErr == nil {
					p.markPassiveIPv6Supported(candID, forcedCap)
				} else if telemetry.IsIPv6UnsupportedError(readErr) {
					p.tracker.RecordPassiveIPv6Failure(candID, attemptV6Host, readErr)
				}
			},
		}
	}
	if sourceKey != "" && p.blocker != nil && p.blocker.Logger() != nil {
		p.blocker.Logger().AnnotateDurationBySource(sourceKey, rtt)
	}
	if p.tracker != nil {
		if isSidecar {
			p.tracker.RecordDial(attempt.candID, targetHost, 0, nil)
		} else {
			p.tracker.RecordDial(attempt.candID, targetHost, rtt, nil)
		}
	}
	if p.onTelemetryUpdate != nil {
		p.onTelemetryUpdate()
	}
	return conn, nil, false, false
}

func (p *PoolOutbound) DialContext(ctx context.Context, network string, destination M.Socksaddr) (net.Conn, error) {
	if p.provider == nil {
		return nil, errors.New("node provider is nil")
	}

	sourceKey := ""
	if inboundCtx := adapter.ContextFrom(ctx); inboundCtx != nil && inboundCtx.Source.Port != 0 {
		sourceKey = inboundCtx.Source.String()
	}

	targetHost := extractTargetHost(ctx, destination)
	if p.blocker != nil && targetHost != "" && p.blocker.ShouldBlock(targetHost) {
		return nil, syscall.EPERM
	}

	tagKey := p.poolTag
	if tagKey == "" {
		tagKey = p.tag
	}

	ordered := p.resolveOrderedCandidates(targetHost)
	if len(ordered) == 0 {
		err := fmt.Errorf("no active proxy candidates available for pool %s", tagKey)
		if sourceKey != "" && p.blocker != nil && p.blocker.Logger() != nil {
			p.blocker.Logger().AnnotateBySource(sourceKey, "节点未启动")
		}
		if p.onTelemetryUpdate != nil {
			p.onTelemetryUpdate()
		}
		if p.failureMonitor != nil {
			p.failureMonitor.Record(telemetry.FailureEvent{
				Category:       telemetry.FailureProxy,
				Target:         targetHost,
				Port:           destination.Port,
				OriginalAction: p.tag,
				OriginalRule:   resolveRuleName(ctx, p.provider),
				Error:          err,
			})
		}
		return nil, err
	}

	sniffedDomain := extractSniffedDomain(ctx)
	isUDP := strings.HasPrefix(strings.ToLower(network), "udp")
	var attempts []poolDialAttempt
	if isUDP {
		var noUDPCandidates bool
		attempts, noUDPCandidates = p.buildPacketAttempts(ordered, destination, sniffedDomain)
		if noUDPCandidates {
			err := fmt.Errorf("no UDP-capable candidates available for UDP dial in %s", p.tag)
			if sourceKey != "" && p.blocker != nil && p.blocker.Logger() != nil {
				p.blocker.Logger().AnnotateBySource(sourceKey, "无支持 UDP 的节点")
			}
			if p.onTelemetryUpdate != nil {
				p.onTelemetryUpdate()
			}
			return nil, err
		}
	} else {
		attempts = p.buildDialAttempts(ordered, destination, sniffedDomain)
	}
	if destination.IsIPv6() && len(attempts) == 0 {
		err := fmt.Errorf("no IPv6-capable candidates available in %s", p.tag)
		if sourceKey != "" && p.blocker != nil && p.blocker.Logger() != nil {
			p.blocker.Logger().AnnotateBySource(sourceKey, "无支持 IPv6 的节点")
		}
		if p.onTelemetryUpdate != nil {
			p.onTelemetryUpdate()
		}
		return nil, err
	}

	dialCtx := withPoolDial(ctx)
	var lastErr error
	var domainRetry []poolDialAttempt
	singleCandidate := len(ordered) == 1

	for _, attempt := range attempts {
		conn, err, abort, v6Unsupported := p.dialAttempt(ctx, dialCtx, network, destination, sniffedDomain, targetHost, sourceKey, attempt, singleCandidate)
		if abort {
			return nil, err
		}
		if err == nil && conn != nil {
			return conn, nil
		}
		if v6Unsupported && sniffedDomain != "" && !attempt.useDomainFallback {
			domainRetry = append(domainRetry, poolDialAttempt{
				candID:            attempt.candID,
				useDomainFallback: true,
				forcedCap:         attempt.forcedCap,
				forcedUDPCap:      attempt.forcedUDPCap,
			})
		}
		if err != nil {
			lastErr = err
		}
	}

	for _, retry := range domainRetry {
		conn, err, abort, _ := p.dialAttempt(ctx, dialCtx, network, destination, sniffedDomain, targetHost, sourceKey, retry, singleCandidate)
		if abort {
			return nil, err
		}
		if err == nil && conn != nil {
			return conn, nil
		}
		if err != nil {
			lastErr = err
		}
	}

	if lastErr == nil {
		lastErr = errors.New("all candidates skipped")
	}

	if sourceKey != "" && p.blocker != nil && p.blocker.Logger() != nil {
		p.blocker.Logger().AnnotateBySource(sourceKey, formatConnectionError(lastErr))
	}
	if p.onTelemetryUpdate != nil {
		p.onTelemetryUpdate()
	}

	if p.failureMonitor != nil {
		p.failureMonitor.Record(telemetry.FailureEvent{
			Category:       telemetry.FailureProxy,
			Target:         targetHost,
			Port:           destination.Port,
			OriginalAction: p.tag,
			OriginalRule:   resolveRuleName(ctx, p.provider),
			Error:          lastErr,
		})
	}

	return nil, fmt.Errorf("all candidates failed in %s: %w", p.tag, lastErr)
}

func (p *PoolOutbound) listenPacketAttempt(
	ctx, packetCtx context.Context,
	destination M.Socksaddr,
	sniffedDomain, targetHost, udpSourceKey string,
	attempt poolDialAttempt,
) (conn net.PacketConn, err error, abort bool, ipv6Unsupported bool) {
	ob, ok := p.provider.GetOutbound(attempt.candID)
	if !ok || ob == nil {
		return nil, nil, false, false
	}

	attemptDest := destination
	if attempt.useDomainFallback && sniffedDomain != "" {
		attemptDest = M.Socksaddr{Fqdn: sniffedDomain, Port: destination.Port}
	}

	candDest, err := p.resolveCandidateDestination(packetCtx, attempt.candID, ob, attemptDest)
	if err != nil && (errors.Is(err, warp.ErrNoDNSRecords) || (ctx != nil && errors.Is(ctx.Err(), context.Canceled)) || errors.Is(err, context.Canceled)) {
		if udpSourceKey != "" && p.blocker != nil && p.blocker.Logger() != nil {
			p.blocker.Logger().AnnotateBySource(udpSourceKey, formatConnectionError(err))
		}
		return nil, err, true, false
	}
	if err == nil {
		conn, err = ob.ListenPacket(packetCtx, candDest)
	}
	if err == nil {
		// Do not passively mark IPv6Supported on ListenPacket: proxy UDP relay creation
		// is connectionless and does not verify that the remote egress can reach IPv6.
		if udpSourceKey != "" && p.blocker != nil && p.blocker.Logger() != nil {
			p.blocker.Logger().UnbindSourceConn(udpSourceKey)
		}
		if conn != nil && p.tracker != nil && !attempt.forcedUDPCap {
			candID := attempt.candID
			hostForUDP := targetHost
			conn = wrapUDPCapabilityPacketConn(conn, p.nowFn,
				func() {
					p.tracker.RecordPassiveUDPSuccess(candID)
					if p.onTelemetryUpdate != nil {
						p.onTelemetryUpdate()
					}
				},
				func() {
					if p.tracker.RecordPassiveUDPBlackhole(candID, hostForUDP) && p.onTelemetryUpdate != nil {
						p.onTelemetryUpdate()
					}
				},
				func(pktErr error) {
					if p.tracker.RecordPassiveUDPFailure(candID, pktErr) && p.onTelemetryUpdate != nil {
						p.onTelemetryUpdate()
					}
				},
			)
		}
		return conn, nil, false, false
	}
	if errors.Is(err, warp.ErrNoDNSRecords) || (ctx != nil && errors.Is(ctx.Err(), context.Canceled)) || errors.Is(err, context.Canceled) {
		if udpSourceKey != "" && p.blocker != nil && p.blocker.Logger() != nil {
			p.blocker.Logger().AnnotateBySource(udpSourceKey, formatConnectionError(err))
		}
		return nil, err, true, false
	}
	if telemetry.IsUDPUnsupportedError(err) {
		if !attempt.forcedUDPCap && p.tracker != nil {
			p.tracker.RecordPassiveUDPFailure(attempt.candID, err)
			if p.onTelemetryUpdate != nil {
				p.onTelemetryUpdate()
			}
		}
		return nil, err, false, false
	}
	if attemptDest.IsIPv6() && telemetry.IsIPv6UnsupportedError(err) {
		if !attempt.forcedCap && p.tracker != nil {
			p.tracker.RecordPassiveIPv6Failure(attempt.candID, attemptDest.Addr.String(), err)
		}
		return nil, err, false, true
	}
	if p.tracker != nil {
		p.tracker.RecordDial(attempt.candID, targetHost, 0, err)
	}
	return nil, err, false, false
}

func (p *PoolOutbound) ListenPacket(ctx context.Context, destination M.Socksaddr) (net.PacketConn, error) {
	if p.provider == nil {
		return nil, errors.New("node provider is nil")
	}

	udpSourceKey := ""
	if inboundCtx := adapter.ContextFrom(ctx); inboundCtx != nil && inboundCtx.Source.Port != 0 {
		udpSourceKey = inboundCtx.Source.String()
	}

	targetHost := extractTargetHost(ctx, destination)
	if p.blocker != nil && targetHost != "" && p.blocker.ShouldBlock(targetHost) {
		return nil, syscall.EPERM
	}

	tagKey := p.poolTag
	if tagKey == "" {
		tagKey = p.tag
	}

	ordered := p.resolveOrderedCandidates(targetHost)
	if len(ordered) == 0 {
		if udpSourceKey != "" && p.blocker != nil && p.blocker.Logger() != nil {
			p.blocker.Logger().AnnotateBySource(udpSourceKey, "节点未启动")
		}
		return nil, fmt.Errorf("no active proxy candidates for UDP packet in pool %s", tagKey)
	}

	sniffedDomain := extractSniffedDomain(ctx)
	attempts, noUDPCandidates := p.buildPacketAttempts(ordered, destination, sniffedDomain)
	if noUDPCandidates {
		if udpSourceKey != "" && p.blocker != nil && p.blocker.Logger() != nil {
			p.blocker.Logger().AnnotateBySource(udpSourceKey, "无支持 UDP 的节点")
		}
		return nil, fmt.Errorf("no UDP-capable candidates available for UDP packet in %s", p.tag)
	}
	if destination.IsIPv6() && len(attempts) == 0 {
		if udpSourceKey != "" && p.blocker != nil && p.blocker.Logger() != nil {
			p.blocker.Logger().AnnotateBySource(udpSourceKey, "无支持 IPv6 的节点")
		}
		return nil, fmt.Errorf("no IPv6-capable candidates available for UDP packet in %s", p.tag)
	}

	packetCtx := withPoolDial(ctx)
	var lastErr error
	var domainRetry []poolDialAttempt

	for _, attempt := range attempts {
		conn, err, abort, v6Unsupported := p.listenPacketAttempt(ctx, packetCtx, destination, sniffedDomain, targetHost, udpSourceKey, attempt)
		if abort {
			return nil, err
		}
		if err == nil && conn != nil {
			return conn, nil
		}
		if v6Unsupported && sniffedDomain != "" && !attempt.useDomainFallback {
			domainRetry = append(domainRetry, poolDialAttempt{
				candID:            attempt.candID,
				useDomainFallback: true,
				forcedCap:         attempt.forcedCap,
				forcedUDPCap:      attempt.forcedUDPCap,
			})
		}
		if err != nil {
			lastErr = err
		}
	}

	for _, retry := range domainRetry {
		conn, err, abort, _ := p.listenPacketAttempt(ctx, packetCtx, destination, sniffedDomain, targetHost, udpSourceKey, retry)
		if abort {
			return nil, err
		}
		if err == nil && conn != nil {
			return conn, nil
		}
		if err != nil {
			lastErr = err
		}
	}

	if lastErr == nil {
		lastErr = errors.New("all candidates skipped for UDP")
	}
	if udpSourceKey != "" && p.blocker != nil && p.blocker.Logger() != nil {
		p.blocker.Logger().AnnotateBySource(udpSourceKey, formatConnectionError(lastErr))
	}
	return nil, fmt.Errorf("all candidates failed UDP in %s: %w", p.tag, lastErr)
}

const (
	minValidFirstRTT                = 2 * time.Millisecond
	maxValidFirstRTT                = 10 * time.Second
	defaultFirstPacketTimeout       = 8 * time.Second
	defaultFirstPacketStall         = 3500 * time.Millisecond
	defaultNonTLSFirstPacketTimeout = 60 * time.Second
)

type firstRTTConfig struct {
	tlsTimeout    time.Duration
	tlsStall      time.Duration
	nonTLSTimeout time.Duration
}

func defaultFirstRTTConfig() firstRTTConfig {
	return firstRTTConfig{
		tlsTimeout:    defaultFirstPacketTimeout,
		tlsStall:      defaultFirstPacketStall,
		nonTLSTimeout: defaultNonTLSFirstPacketTimeout,
	}
}

var errFirstPacketAborted = errors.New("connection closed before receiving first response byte")
var errPreWriteAborted = errors.New("connection closed before sending request data")

type firstRTTConn struct {
	net.Conn
	cfg        firstRTTConfig
	dialCtx    context.Context
	onResult   func(rtt time.Duration, isTLS bool, err error)
	onStall    func()
	writeTime  time.Time
	hasWritten bool
	isTLS      bool
	done       bool
	stalled    bool
	stallTimer *time.Timer
	mu         sync.Mutex
}

// isTLSClientHello checks if the payload starts with a TLS ClientHello record.
func isTLSClientHello(b []byte) bool {
	// TLS Record Layer:
	// b[0] == 0x16 (ContentType: Handshake)
	// b[1] == 0x03 (TLS protocol major version 3: SSLv3, TLS 1.0, 1.1, 1.2, 1.3)
	// b[5] == 0x01 (HandshakeType: ClientHello)
	return len(b) >= 6 && b[0] == 0x16 && b[1] == 0x03 && b[5] == 0x01
}

func wrapFirstRTTConn(conn net.Conn, onResult func(rtt time.Duration, isTLS bool, err error), onStall ...func()) net.Conn {
	return wrapFirstRTTConnWithConfig(conn, defaultFirstRTTConfig(), onResult, onStall...)
}

func wrapFirstRTTConnWithConfig(conn net.Conn, cfg firstRTTConfig, onResult func(rtt time.Duration, isTLS bool, err error), onStall ...func()) net.Conn {
	if conn == nil {
		return nil
	}
	var stallFn func()
	if len(onStall) > 0 {
		stallFn = onStall[0]
	}
	return &firstRTTConn{
		Conn:     conn,
		cfg:      cfg,
		onResult: onResult,
		onStall:  stallFn,
	}
}

func (c *firstRTTConn) Write(b []byte) (int, error) {
	if len(b) > 0 {
		c.mu.Lock()
		if !c.hasWritten {
			c.hasWritten = true
			c.isTLS = isTLSClientHello(b)
			c.writeTime = time.Now()
			if c.isTLS {
				if c.cfg.tlsTimeout > 0 {
					_ = c.Conn.SetReadDeadline(time.Now().Add(c.cfg.tlsTimeout))
				}
				if c.onStall != nil && c.cfg.tlsStall > 0 {
					c.stallTimer = time.AfterFunc(c.cfg.tlsStall, func() {
						c.mu.Lock()
						if !c.done && c.hasWritten && !c.stalled {
							c.stalled = true
							c.mu.Unlock()
							if c.onStall != nil {
								c.onStall()
							}
							return
						}
						c.mu.Unlock()
					})
				}
			} else {
				// Non-TLS traffic (plaintext HTTP, arbitrary TCP):
				// Response latency includes server application computation time (e.g. AI inference, slow search).
				// 1. Do not arm aggressive 3.5s in-flight stall timer to avoid false degradation / affinity eviction.
				// 2. Apply relaxed deadline (default 60s) instead of 8s to prevent aborting slow endpoints.
				if c.cfg.nonTLSTimeout > 0 {
					_ = c.Conn.SetReadDeadline(time.Now().Add(c.cfg.nonTLSTimeout))
				}
			}
		}
		c.mu.Unlock()
	}
	n, err := c.Conn.Write(b)
	if err != nil {
		c.mu.Lock()
		if !c.done && c.hasWritten {
			c.done = true
			if c.stallTimer != nil {
				c.stallTimer.Stop()
			}
			_ = c.Conn.SetReadDeadline(time.Time{})
			var elapsed time.Duration
			if !c.writeTime.IsZero() {
				elapsed = time.Since(c.writeTime)
			}
			isTLS := c.isTLS
			c.mu.Unlock()
			if c.onResult != nil {
				c.onResult(elapsed, isTLS, err)
			}
			return n, err
		}
		c.mu.Unlock()
	}
	return n, err
}

func (c *firstRTTConn) Read(b []byte) (int, error) {
	n, err := c.Conn.Read(b)
	if n > 0 {
		c.mu.Lock()
		if !c.done && c.hasWritten && !c.writeTime.IsZero() {
			c.done = true
			if c.stallTimer != nil {
				c.stallTimer.Stop()
			}
			_ = c.Conn.SetReadDeadline(time.Time{})
			rtt := time.Since(c.writeTime)
			isTLS := c.isTLS
			c.mu.Unlock()
			if c.onResult != nil {
				// Report the real measured RTT; consumers decide whether it is a valid tracker sample.
				c.onResult(rtt, isTLS, nil)
			}
		} else {
			c.mu.Unlock()
		}
		return n, err
	}
	if err != nil {
		c.mu.Lock()
		if !c.done && c.hasWritten {
			c.done = true
			if c.stallTimer != nil {
				c.stallTimer.Stop()
			}
			_ = c.Conn.SetReadDeadline(time.Time{})
			var elapsed time.Duration
			if !c.writeTime.IsZero() {
				elapsed = time.Since(c.writeTime)
			}
			isTLS := c.isTLS
			c.mu.Unlock()
			if c.onResult != nil {
				c.onResult(elapsed, isTLS, err)
			}
			return n, err
		}
		c.mu.Unlock()
	}
	return n, err
}

func (c *firstRTTConn) Close() error {
	c.mu.Lock()
	if c.stallTimer != nil {
		c.stallTimer.Stop()
	}
	_ = c.Conn.SetReadDeadline(time.Time{})
	if !c.done {
		c.done = true
		hasWritten := c.hasWritten
		var elapsed time.Duration
		if !c.writeTime.IsZero() {
			elapsed = time.Since(c.writeTime)
		}
		isTLS := c.isTLS
		dialCtx := c.dialCtx
		c.mu.Unlock()
		if c.onResult != nil {
			closeErr := errFirstPacketAborted
			if !hasWritten {
				closeErr = errPreWriteAborted
			} else if dialCtx != nil && errors.Is(dialCtx.Err(), context.Canceled) {
				closeErr = context.Canceled
			}
			c.onResult(elapsed, isTLS, closeErr)
		}
	} else {
		c.mu.Unlock()
	}
	return c.Conn.Close()
}

func (c *firstRTTConn) CloseWrite() error {
	if cw, ok := c.Conn.(interface{ CloseWrite() error }); ok {
		return cw.CloseWrite()
	}
	return nil
}

// ipv6FirstReadConn defers passive IPv6Supported confirmation for non-sidecar TCP connections
// until at least one response byte arrives from the remote IPv6 peer.
type ipv6FirstReadConn struct {
	net.Conn
	done     atomic.Bool
	onResult func(err error)
}

func (c *ipv6FirstReadConn) Read(b []byte) (int, error) {
	n, err := c.Conn.Read(b)
	if !c.done.Load() && (n > 0 || err != nil) {
		if c.done.CompareAndSwap(false, true) && c.onResult != nil {
			if n > 0 {
				c.onResult(nil)
			} else {
				c.onResult(err)
			}
		}
	}
	return n, err
}

func (c *ipv6FirstReadConn) CloseWrite() error {
	if cw, ok := c.Conn.(interface{ CloseWrite() error }); ok {
		return cw.CloseWrite()
	}
	return nil
}

const udpBlackholeMinDuration = 2 * time.Second

// udpCapabilityPacketConn wraps a PacketConn (implementing both net.PacketConn and
// sing's N.NetPacketConn to preserve FQDN destinations and headroom) to passively
// observe whether outbound UDP packets receive replies or silently blackhole.
type udpCapabilityPacketConn struct {
	N.NetPacketConn
	nowFn       func() time.Time
	onReply     func()
	onBlackhole func()
	onError     func(err error)
	wrote       atomic.Bool
	firstWrite  atomic.Int64
	replied     atomic.Bool
	reported    atomic.Bool
}

var _ N.NetPacketConn = (*udpCapabilityPacketConn)(nil)

func wrapUDPCapabilityPacketConn(conn net.PacketConn, nowFn func() time.Time, onReply, onBlackhole func(), onError func(error)) net.PacketConn {
	if conn == nil {
		return nil
	}
	if nowFn == nil {
		nowFn = time.Now
	}
	return &udpCapabilityPacketConn{
		NetPacketConn: bufio.NewPacketConn(conn),
		nowFn:         nowFn,
		onReply:       onReply,
		onBlackhole:   onBlackhole,
		onError:       onError,
	}
}

func (c *udpCapabilityPacketConn) Upstream() any {
	return c.NetPacketConn
}

func (c *udpCapabilityPacketConn) ReaderReplaceable() bool {
	return false
}

func (c *udpCapabilityPacketConn) WriterReplaceable() bool {
	return false
}

func (c *udpCapabilityPacketConn) recordWrite() {
	if c.firstWrite.Load() == 0 {
		c.firstWrite.CompareAndSwap(0, c.nowFn().UnixNano())
	}
	c.wrote.Store(true)
}

func (c *udpCapabilityPacketConn) recordReadResult(hasPayload bool, err error) {
	if hasPayload && err == nil {
		if c.replied.CompareAndSwap(false, true) && c.onReply != nil {
			c.onReply()
		}
		return
	}
	if err != nil && telemetry.IsUDPUnsupportedError(err) {
		if c.reported.CompareAndSwap(false, true) && c.onError != nil {
			c.onError(err)
		}
	}
}

func (c *udpCapabilityPacketConn) WriteTo(p []byte, addr net.Addr) (int, error) {
	if len(p) > 0 {
		c.recordWrite()
	}
	n, err := c.NetPacketConn.WriteTo(p, addr)
	if err != nil && telemetry.IsUDPUnsupportedError(err) {
		if c.reported.CompareAndSwap(false, true) && c.onError != nil {
			c.onError(err)
		}
	}
	return n, err
}

func (c *udpCapabilityPacketConn) WritePacket(buffer *buf.Buffer, destination M.Socksaddr) error {
	if buffer != nil && buffer.Len() > 0 {
		c.recordWrite()
	}
	err := c.NetPacketConn.WritePacket(buffer, destination)
	if err != nil && telemetry.IsUDPUnsupportedError(err) {
		if c.reported.CompareAndSwap(false, true) && c.onError != nil {
			c.onError(err)
		}
	}
	return err
}

func (c *udpCapabilityPacketConn) ReadFrom(p []byte) (int, net.Addr, error) {
	n, addr, err := c.NetPacketConn.ReadFrom(p)
	c.recordReadResult(n > 0, err)
	return n, addr, err
}

func (c *udpCapabilityPacketConn) ReadPacket(buffer *buf.Buffer) (M.Socksaddr, error) {
	before := 0
	if buffer != nil {
		before = buffer.Len()
	}
	dest, err := c.NetPacketConn.ReadPacket(buffer)
	hasPayload := err == nil && (buffer == nil || buffer.Len() > before)
	c.recordReadResult(hasPayload, err)
	return dest, err
}

func (c *udpCapabilityPacketConn) Close() error {
	if c.wrote.Load() && !c.replied.Load() {
		if startNano := c.firstWrite.Load(); startNano > 0 {
			elapsed := c.nowFn().Sub(time.Unix(0, startNano))
			if elapsed >= udpBlackholeMinDuration && c.reported.CompareAndSwap(false, true) && c.onBlackhole != nil {
				c.onBlackhole()
			}
		}
	}
	return c.NetPacketConn.Close()
}

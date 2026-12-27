package app

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"naive-client/internal/config"
	"naive-client/internal/geodata"
	"naive-client/internal/runner"
	"naive-client/internal/telemetry"
	"naive-client/internal/warp"
	"naive-client/locales"

	"github.com/sagernet/sing/common"
)

func (a *app) resolveNodeCountry(svc config.Service) string {
	if a.regions == nil {
		return telemetry.InferCountryFromName(svc.Name, svc.Tags)
	}
	return a.regions.ResolveNodeCountry(svc.ID, svc.Name, svc.Tags)
}

func extractServiceEntryHost(svc config.Service) string {
	if svc.Server != "" {
		return strings.Trim(strings.TrimSpace(svc.Server), "[]")
	}
	if raw := svc.PrimaryProxy(); raw != "" {
		if u, err := url.Parse(strings.TrimSpace(strings.Split(raw, ",")[0])); err == nil && u.Hostname() != "" {
			return u.Hostname()
		}
	}
	if svc.ExternalURI != "" {
		if u, err := url.Parse(strings.TrimSpace(svc.ExternalURI)); err == nil && u.Hostname() != "" {
			return u.Hostname()
		}
	}
	return ""
}

func (a *app) resolveServiceEntryIP(svc config.Service) net.IP {
	h := extractServiceEntryHost(svc)
	if h == "" {
		return nil
	}
	if ip := net.ParseIP(h); ip != nil {
		return ip
	}
	a.resolvedNodeMu.RLock()
	ips := append([]net.IP(nil), a.resolvedNodeIPs[strings.ToLower(h)]...)
	a.resolvedNodeMu.RUnlock()
	for _, ip := range ips {
		if ip != nil && !ip.IsLoopback() && !ip.IsPrivate() && !ip.IsUnspecified() {
			return ip
		}
	}
	lookup := defaultLookupHostIPs
	if a.lookupHostIPs != nil {
		lookup = a.lookupHostIPs
	}
	for _, ip := range lookup(h) {
		if ip != nil && !ip.IsLoopback() && !ip.IsPrivate() && !ip.IsUnspecified() {
			return ip
		}
	}
	return nil
}

func (a *app) probeServiceEntryGeo(svc config.Service) {
	if a.regions == nil || svc.ID == "" || svc.IsBuiltinWarp() {
		return
	}
	a.geoProbeMu.Lock()
	urlFn := a.entryGeoProbeURLFn
	a.geoProbeMu.Unlock()
	if !a.desktop().BackgroundEnabled() && urlFn == nil {
		return
	}

	ip := a.resolveServiceEntryIP(svc)
	if ip == nil || ip.IsLoopback() || ip.IsPrivate() || ip.IsUnspecified() {
		return
	}
	ipStr := ip.String()

	a.geoProbeMu.Lock()
	if cached, ok := a.entryGeoByIP[ipStr]; ok && cached.Valid {
		a.geoProbeMu.Unlock()
		a.regions.SetEntryGeo(svc.ID, cached)
		return
	}
	a.geoProbeMu.Unlock()

	endpoints := []string{
		"https://ipwho.is/" + ipStr,
		"https://ipinfo.io/" + ipStr + "/json",
	}
	if urlFn != nil {
		endpoints = urlFn(ipStr)
	}
	for _, ep := range endpoints {
		ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
		body, err := runner.FetchCloudflareTrace(ctx, nil, ep)
		cancel()
		if err != nil {
			continue
		}
		if pt, ok := telemetry.ParseOriginGeoJSON(body); ok {
			if pt.IP == "" {
				pt.IP = ipStr
			}
			a.geoProbeMu.Lock()
			if a.entryGeoByIP == nil {
				a.entryGeoByIP = make(map[string]telemetry.GeoPoint)
			}
			a.entryGeoByIP[ipStr] = pt
			a.geoProbeMu.Unlock()
			a.regions.SetEntryGeo(svc.ID, pt)
			return
		}
	}
}

func (a *app) refreshNodeGeoIPRegions() {
	if a.regions == nil {
		return
	}
	ipPath := filepath.Join(a.geodataDir(), "geoip.dat")
	f, err := os.Open(ipPath)
	if err != nil {
		return
	}
	defer f.Close()

	services := a.snapshotServices()
	var allIPs []net.IP
	ipBySvc := make(map[string][]net.IP, len(services))

	a.resolvedNodeMu.RLock()
	for _, svc := range services {
		if svc.IsBuiltinWarp() {
			continue
		}
		h := extractServiceEntryHost(svc)
		if h == "" {
			continue
		}
		if ip := net.ParseIP(h); ip != nil {
			ipBySvc[svc.ID] = []net.IP{ip}
			allIPs = append(allIPs, ip)
			continue
		}
		if ips := a.resolvedNodeIPs[strings.ToLower(h)]; len(ips) > 0 {
			ipBySvc[svc.ID] = ips
			allIPs = append(allIPs, ips...)
		}
	}
	a.resolvedNodeMu.RUnlock()

	if len(allIPs) == 0 {
		return
	}
	ccByIP, err := geodata.LookupCountryCodes(f, allIPs)
	if err != nil || len(ccByIP) == 0 {
		return
	}
	for svcID, ips := range ipBySvc {
		for _, ip := range ips {
			if cc := ccByIP[ip.String()]; cc != "" {
				a.regions.SetGeoIPCountry(svcID, cc)
				break
			}
		}
	}
}

func (a *app) startPeriodicProbe() {
	ticker := time.NewTicker(10 * time.Second)
	defer ticker.Stop()

	var lastProbe time.Time
	for {
		select {
		case <-a.quitCh:
			return
		case <-ticker.C:
			bg := a.desktop().BackgroundEnabled()
			st := a.snapshotState()
			if a.tracker != nil {
				a.tracker.SetActiveRecoveryProbe(bg && st.AutoProbePeriodic)
			}
			if !bg || !st.AutoProbePeriodic {
				continue
			}
			intervalMin := st.AutoProbeInterval
			if intervalMin <= 0 {
				intervalMin = 5
			}
			interval := time.Duration(intervalMin) * time.Minute
			if a.tracker != nil {
				a.tracker.SetProbeInterval(interval)
			}
			if lastProbe.IsZero() || time.Since(lastProbe) >= interval {
				lastProbe = time.Now()
				a.probeAllRunningServicesSilent()
				continue
			}
			a.probeDegradedServicesSilent()
		}
	}
}

// probeAllRunningServicesSilent performs a quiet, parallel latency probe on all running services
// to refresh QualityTracker metrics without interrupting the UI or showing toasts.
func (a *app) probeAllRunningServicesSilent() {
	if a.mgr == nil {
		return
	}
	var running []config.Service
	for _, svc := range a.snapshotServices() {
		if a.mgr.StatusOf(svc.ID).State != runner.StateRunning {
			continue
		}
		if host := a.embeddedTailnetTargetHost(svc); host != "" && !a.isEmbeddedTailnetReadyNow(a.tailnetMgr.Status(), host) {
			continue
		}
		running = append(running, svc)
	}
	if len(running) == 0 {
		return
	}

	a.probeServicesListSilent(running)
}

const (
	defaultHalfOpenProbeGap = 300 * time.Millisecond
	halfOpenProbeAttempts   = 3
)

// probeDegradedServicesSilent runs expedited silent verification probes for nodes in Half-Open
// recovery, nodes with nascent probe/dial failures, or WARP nodes with tunnel errors.
func (a *app) probeDegradedServicesSilent() {
	if a.mgr == nil || a.tracker == nil {
		return
	}
	now := time.Now()
	var targets []config.Service
	var halfOpenTargets []config.Service

	a.recoveryProbeMu.Lock()
	if a.lastRecoveryProbeAt == nil {
		a.lastRecoveryProbeAt = make(map[string]time.Time)
	}
	if a.halfOpenProbing == nil {
		a.halfOpenProbing = make(map[string]bool)
	}
	for _, svc := range a.snapshotServices() {
		rt := a.mgr.StatusOf(svc.ID)
		if rt.State != runner.StateRunning || rt.Probing {
			continue
		}
		sc := a.tracker.GetScore(svc.ID)
		if sc.CircuitState == telemetry.CircuitHalfOpen {
			if !a.halfOpenProbing[svc.ID] {
				a.halfOpenProbing[svc.ID] = true
				a.lastRecoveryProbeAt[svc.ID] = now
				halfOpenTargets = append(halfOpenTargets, svc)
			}
			continue
		}
		if lastAt, ok := a.lastRecoveryProbeAt[svc.ID]; ok && now.Sub(lastAt) < 20*time.Second {
			continue
		}
		isWarpNode := svc.EffectiveProtocol() == config.ProtoWARP || svc.HasInlineWARP()
		shouldProbe := false
		switch {
		case sc.CircuitState == telemetry.CircuitClosed && sc.ConsecutiveFailures > 0 && !sc.LastFailure.IsZero() && now.Sub(sc.LastFailure) >= 25*time.Second:
			shouldProbe = true
		case isWarpNode && isWarpTunnelError(rt.ProbeError):
			if lastAt, ok := a.lastRecoveryProbeAt[svc.ID]; !ok || now.Sub(lastAt) >= 60*time.Second {
				shouldProbe = true
			}
		}
		if shouldProbe {
			a.lastRecoveryProbeAt[svc.ID] = now
			targets = append(targets, svc)
		}
	}
	a.recoveryProbeMu.Unlock()

	if len(targets) > 0 {
		a.probeServicesListSilent(targets)
	}
	for _, svc := range halfOpenTargets {
		a.probeHalfOpenService(svc)
	}
}

func (a *app) probeHalfOpenService(svc config.Service) {
	go func() {
		defer func() {
			a.recoveryProbeMu.Lock()
			delete(a.halfOpenProbing, svc.ID)
			a.recoveryProbeMu.Unlock()
		}()

		ctx, cancel := context.WithTimeout(context.Background(), 35*time.Second)
		defer cancel()

		for i := 0; i < halfOpenProbeAttempts; i++ {
			select {
			case <-a.quitCh:
				return
			default:
			}
			if a.mgr == nil || a.tracker == nil {
				return
			}
			if a.mgr.StatusOf(svc.ID).State != runner.StateRunning {
				return
			}
			if a.tracker.GetScore(svc.ID).CircuitState != telemetry.CircuitHalfOpen {
				return
			}
			if _, err := a.mgr.ProbeServiceAutoCtx(ctx, svc, a.probeURLForService(svc)); err != nil {
				return
			}
			if a.tracker.GetScore(svc.ID).CircuitState != telemetry.CircuitHalfOpen {
				return
			}
			if i+1 < halfOpenProbeAttempts && a.halfOpenProbeGap > 0 {
				timer := time.NewTimer(a.halfOpenProbeGap)
				select {
				case <-a.quitCh:
					timer.Stop()
					return
				case <-ctx.Done():
					timer.Stop()
					return
				case <-timer.C:
				}
			}
		}
	}()
}

func (a *app) probeServicesListSilent(targets []config.Service) {
	go func() {
		// Parent safety deadline exceeds ProbeServiceAutoCtx's internal 10s timeout so timeouts
		// are always reported as probe failures rather than parent context cancellations.
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()

		var wg sync.WaitGroup
		for _, svc := range targets {
			wg.Add(1)
			go func(s config.Service) {
				defer wg.Done()
				_, _ = a.mgr.ProbeServiceAutoCtx(ctx, s, a.probeURLForService(s))
			}(svc)
		}
		wg.Wait()
	}()
}

func (a *app) cancelCooldownWakeup(nodeID string) {
	a.recoveryProbeMu.Lock()
	if t, ok := a.cooldownTimers[nodeID]; ok && t != nil {
		t.Stop()
		delete(a.cooldownTimers, nodeID)
	}
	a.recoveryProbeMu.Unlock()
}

func (a *app) cancelAllCooldownWakeups() {
	a.recoveryProbeMu.Lock()
	for id, t := range a.cooldownTimers {
		if t != nil {
			t.Stop()
		}
		delete(a.cooldownTimers, id)
	}
	a.recoveryProbeMu.Unlock()
}

func (a *app) scheduleCooldownWakeup(nodeID string, delay time.Duration) {
	if delay <= 0 {
		return
	}
	a.recoveryProbeMu.Lock()
	if a.cooldownTimers == nil {
		a.cooldownTimers = make(map[string]*time.Timer)
	}
	if old, ok := a.cooldownTimers[nodeID]; ok && old != nil {
		old.Stop()
	}
	var timer *time.Timer
	timer = time.AfterFunc(delay+25*time.Millisecond, func() {
		a.recoveryProbeMu.Lock()
		if a.cooldownTimers[nodeID] == timer {
			delete(a.cooldownTimers, nodeID)
		}
		a.recoveryProbeMu.Unlock()

		select {
		case <-a.quitCh:
			return
		default:
		}
		if a.tracker != nil && a.tracker.ActiveRecoveryProbe() {
			a.probeDegradedServicesSilent()
		}
		a.notifyTelemetryUI()
	})
	a.cooldownTimers[nodeID] = timer
	a.recoveryProbeMu.Unlock()
}

const (
	ipv6ProbeTTL               = 30 * time.Minute
	defaultIPv6ProbeRetryDelay = 1 * time.Second
)

func (a *app) maybeProbeServiceIPv6(svcID string, force bool) {
	if a.mgr == nil || svcID == "" {
		return
	}
	st := a.mgr.StatusOf(svcID)
	if st.State != runner.StateRunning || st.SpeedTesting {
		return
	}
	var target config.Service
	found := false
	for _, svc := range a.snapshotServices() {
		if svc.ID == svcID {
			target = svc
			found = true
			break
		}
	}
	if !found {
		return
	}
	if target.EffectiveIPv6Mode() != config.IPv6ModeAuto {
		return
	}
	if target.EffectiveProtocol() == config.ProtoWARP || target.HasInlineWARP() {
		if a.tracker != nil {
			a.tracker.SetIPv6Capability(svcID, telemetry.IPv6Supported)
		}
		return
	}
	if !force {
		if effectiveProxyDNSStrategyFor(a.snapshotState()) == "ipv4_only" {
			return
		}
		if a.tracker != nil && !a.tracker.NeedsIPv6Probe(svcID, ipv6ProbeTTL) {
			return
		}
	}
	if !a.desktop().BackgroundEnabled() && len(a.ipv6ProbeURLs) == 0 {
		return
	}

	a.ipv6ProbeMu.Lock()
	if a.ipv6Probing == nil {
		a.ipv6Probing = make(map[string]bool)
	}
	if a.ipv6Probing[svcID] {
		a.ipv6ProbeMu.Unlock()
		return
	}
	a.ipv6Probing[svcID] = true
	probeURLs := append([]string(nil), a.ipv6ProbeURLs...)
	a.ipv6ProbeMu.Unlock()

	go func() {
		defer func() {
			a.ipv6ProbeMu.Lock()
			delete(a.ipv6Probing, svcID)
			a.ipv6ProbeMu.Unlock()
		}()
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		outcome := a.mgr.ProbeServiceIPv6OutcomeCtx(ctx, target, probeURLs)
		if outcome == runner.IPv6ProbeUnsupportedSoft {
			// Confirm soft failure (proxy EOF/RST/SOCKS5 code 1 or timeout) once after a short
			// pause so transient jitter never misclassifies a dual-stack node as IPv4-only,
			// while IPv4-only VLESS/VMess/Trojan/SS/NaiveProxy nodes still resolve cleanly.
			if a.ipv6ProbeRetryDelay > 0 {
				timer := time.NewTimer(a.ipv6ProbeRetryDelay)
				select {
				case <-a.quitCh:
					timer.Stop()
					return
				case <-ctx.Done():
					timer.Stop()
					return
				case <-timer.C:
				}
			}
			curSt := a.mgr.StatusOf(svcID)
			if curSt.State != runner.StateRunning || curSt.SpeedTesting || a.batchActiveRunID.Load() != 0 {
				return
			}
			outcome = a.mgr.ProbeServiceIPv6OutcomeCtx(ctx, target, probeURLs)
		}
		if a.tracker == nil {
			return
		}
		switch outcome {
		case runner.IPv6ProbeSupported:
			a.tracker.SetIPv6Capability(svcID, telemetry.IPv6Supported)
			a.notifyTelemetryUI()
		case runner.IPv6ProbeUnsupportedDefinite:
			a.tracker.SetIPv6Capability(svcID, telemetry.IPv6Unsupported)
			a.notifyTelemetryUI()
		case runner.IPv6ProbeUnsupportedSoft:
			if a.tracker.RecordActiveIPv6Timeout(svcID) {
				a.notifyTelemetryUI()
			}
		}
	}()
}

const (
	udpProbeTTL               = 30 * time.Minute
	defaultUDPProbeRetryDelay = 1 * time.Second
)

func (a *app) maybeProbeServiceUDP(svcID string, force bool) {
	if a.mgr == nil || svcID == "" {
		return
	}
	st := a.mgr.StatusOf(svcID)
	if st.State != runner.StateRunning || st.SpeedTesting {
		return
	}
	var target config.Service
	found := false
	for _, svc := range a.snapshotServices() {
		if svc.ID == svcID {
			target = svc
			found = true
			break
		}
	}
	if !found {
		return
	}
	if target.IsStaticTCPOnly() || target.EffectiveUDPMode() != config.UDPModeAuto {
		return
	}
	if !force {
		if a.tracker != nil && !a.tracker.NeedsUDPProbe(svcID, udpProbeTTL) {
			return
		}
	}
	if !a.desktop().BackgroundEnabled() && len(a.udpProbeAddrs) == 0 {
		return
	}

	a.udpProbeMu.Lock()
	if a.udpProbing == nil {
		a.udpProbing = make(map[string]bool)
	}
	if a.udpProbing[svcID] {
		a.udpProbeMu.Unlock()
		return
	}
	a.udpProbing[svcID] = true
	probeAddrs := append([]string(nil), a.udpProbeAddrs...)
	a.udpProbeMu.Unlock()

	go func() {
		defer func() {
			a.udpProbeMu.Lock()
			delete(a.udpProbing, svcID)
			a.udpProbeMu.Unlock()
		}()
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		outcome := a.mgr.ProbeServiceUDPOutcomeCtx(ctx, target, probeAddrs)
		if outcome == runner.UDPProbeUnsupportedSoft {
			if a.udpProbeRetryDelay > 0 {
				timer := time.NewTimer(a.udpProbeRetryDelay)
				select {
				case <-a.quitCh:
					timer.Stop()
					return
				case <-ctx.Done():
					timer.Stop()
					return
				case <-timer.C:
				}
			}
			curSt := a.mgr.StatusOf(svcID)
			if curSt.State != runner.StateRunning || curSt.SpeedTesting || a.batchActiveRunID.Load() != 0 {
				return
			}
			outcome = a.mgr.ProbeServiceUDPOutcomeCtx(ctx, target, probeAddrs)
		}
		if a.tracker == nil {
			return
		}
		switch outcome {
		case runner.UDPProbeSupported:
			a.tracker.RecordPassiveUDPSuccess(svcID)
			a.notifyTelemetryUI()
		case runner.UDPProbeUnsupportedDefinite:
			a.tracker.RecordPassiveUDPFailure(svcID, errors.New("udp unsupported"))
			a.notifyTelemetryUI()
		case runner.UDPProbeUnsupportedSoft:
			if a.tracker.RecordActiveUDPTimeout(svcID) {
				a.notifyTelemetryUI()
			}
		}
	}()
}

const geoProbeTTL = 30 * time.Minute

// maybeProbeServiceGeo detects a running proxy node's real egress city & coordinates through its
// own proxy transport (ipwho.is -> ipinfo.io -> Cloudflare trace) so nodes without city keywords in
// their name still plot accurately at their true city on the global map.
func (a *app) maybeProbeServiceGeo(svcID string, force bool) {
	if a.mgr == nil || a.regions == nil || svcID == "" {
		return
	}
	if a.mgr.StatusOf(svcID).State != runner.StateRunning {
		return
	}
	var target config.Service
	found := false
	for _, svc := range a.snapshotServices() {
		if svc.ID == svcID {
			target = svc
			found = true
			break
		}
	}
	if !found && svcID == config.BuiltinWarpServiceID {
		target = config.Service{
			ID:       config.BuiltinWarpServiceID,
			Name:     "Cloudflare WARP",
			Protocol: config.ProtoWARP,
			Engine:   config.EngineSingBox,
		}
		found = true
	}
	if !found {
		return
	}
	if !force && !a.regions.NeedsGeoProbe(svcID, geoProbeTTL) {
		return
	}
	a.geoProbeMu.Lock()
	if !a.desktop().BackgroundEnabled() && len(a.geoProbeURLs) == 0 {
		a.geoProbeMu.Unlock()
		return
	}
	if a.geoProbing == nil {
		a.geoProbing = make(map[string]bool)
	}
	if a.geoProbing[svcID] {
		a.geoProbeMu.Unlock()
		return
	}
	a.geoProbing[svcID] = true
	customURLs := append([]string(nil), a.geoProbeURLs...)
	a.geoProbeMu.Unlock()

	go func() {
		defer func() {
			a.geoProbeMu.Lock()
			delete(a.geoProbing, svcID)
			a.geoProbeMu.Unlock()
		}()

		urls := customURLs
		useTraceFallback := false
		if len(urls) == 0 {
			urls = runner.DefaultOriginGeoURLs
			useTraceFallback = true
		}

		// Resolve configured entry/relay server IP city in parallel (deduplicated by IP) so
		// relay/IPLC/WARP nodes can render authentic Origin -> Entry -> Exit multi-hop paths.
		if target.EffectiveProtocol() != config.ProtoWARP {
			a.probeServiceEntryGeo(target)
		}

		for _, endpoint := range urls {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			body, err := a.mgr.FetchServiceURLCtx(ctx, target, endpoint)
			cancel()
			if err != nil {
				continue
			}
			if pt, ok := telemetry.ParseOriginGeoJSON(body); ok {
				a.regions.SetRuntimeGeo(svcID, pt)
				a.notifyTelemetryUI()
				return
			}
			if loc, colo, ip := telemetry.ParseCloudflareTraceFull(body); loc != "" || colo != "" {
				pt := telemetry.ResolveGeoLocation(loc, colo, target.Name, target.Tags)
				if pt.Valid {
					pt.IP = ip
					a.regions.SetRuntimeGeo(svcID, pt)
					a.notifyTelemetryUI()
					return
				}
			}
		}

		if useTraceFallback {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			body, err := a.mgr.FetchServiceURLCtx(ctx, target, runner.DefaultTraceURL)
			cancel()
			if err == nil {
				if loc, colo, ip := telemetry.ParseCloudflareTraceFull(body); loc != "" || colo != "" {
					pt := telemetry.ResolveGeoLocation(loc, colo, target.Name, target.Tags)
					if pt.Valid {
						pt.IP = ip
						a.regions.SetRuntimeGeo(svcID, pt)
						a.notifyTelemetryUI()
					}
				}
			}
		}
	}()
}

func (a *app) probeURLForService(svc config.Service) string {
	st := a.snapshotState()
	if svc.EffectiveProtocol() == config.ProtoWARP || svc.HasInlineWARP() {
		if strings.TrimSpace(st.Cloudflare.ProbeURL) != "" {
			return strings.TrimSpace(st.Cloudflare.ProbeURL)
		}
		return defaultWarpProbeURL
	}
	if strings.TrimSpace(st.ProbeURL) != "" {
		return st.ProbeURL
	}
	return defaultProbeURL
}

func isWarpTunnelError(errText string) bool {
	if errText == "" {
		return false
	}
	lower := strings.ToLower(errText)
	return strings.Contains(lower, "warp server") ||
		strings.Contains(lower, "not registered") ||
		strings.Contains(lower, "凭证未注册") ||
		strings.Contains(lower, "detour outbound") ||
		strings.Contains(lower, "masque") ||
		strings.Contains(lower, "wireguard")
}

func (a *app) nodeLatencyMs(serviceID string, rt runner.Status) (ms, ewmaMs, probeMs int) {
	if a.tracker != nil && rt.State == runner.StateRunning {
		if sc := a.tracker.GetScore(serviceID); sc.EWMA > 0 {
			ewmaMs = int(max(1, sc.EWMA.Milliseconds()))
		}
	}
	if rt.Latency > 0 {
		probeMs = int(max(1, rt.Latency.Milliseconds()))
	}
	ms = ewmaMs
	if ms <= 0 {
		ms = probeMs
	}
	return ms, ewmaMs, probeMs
}

func (a *app) isNodeUnhealthy(svc config.Service, rt runner.Status) bool {
	if rt.State != runner.StateRunning {
		return false
	}
	if rt.LastError != "" {
		return true
	}
	isWarpNode := svc.EffectiveProtocol() == config.ProtoWARP || svc.HasInlineWARP()
	if isWarpNode && (isWarpTunnelError(rt.ProbeError) || isWarpTunnelError(rt.SpeedError)) {
		return true
	}
	if a.tracker != nil {
		sc := a.tracker.GetScore(svc.ID)
		if sc.IsBroken || sc.CircuitState != telemetry.CircuitClosed {
			return true
		}
	}
	return false
}

func (a *app) diagnoseNodeUnhealthy(svc config.Service, rt runner.Status) (hint string, isWarp bool, isUnregistered bool) {
	cat := a.catalog()
	isWarpNode := svc.EffectiveProtocol() == config.ProtoWARP || svc.HasInlineWARP()

	if isWarpNode {
		combinedErr := strings.ToLower(rt.ProbeError + rt.SpeedError)
		if !a.getCloudflareAccount().IsRegistered() ||
			strings.Contains(combinedErr, "not registered") ||
			strings.Contains(combinedErr, "凭证未注册") {
			return cat.WarpUnhealthyUnregisteredHint(), true, true
		}

		endpoint := "auto"
		if gw := a.getGateway(); gw != nil {
			if ob, ok := gw.GetOutbound(svc.ID); ok {
				type activeEndpointProvider interface {
					ActiveEndpoint() string
				}
				if p, ok := common.Cast[activeEndpointProvider](ob); ok {
					if ep := strings.TrimSpace(p.ActiveEndpoint()); ep != "" {
						endpoint = ep
					}
				}
			}
		}
		if endpoint == "auto" {
			if ep := extractWarpServerEndpoint(rt.ProbeError + " " + rt.SpeedError); ep != "" {
				endpoint = ep
			}
		}
		if endpoint == "auto" {
			if svc.WARPConfig != nil && strings.TrimSpace(svc.WARPConfig.Endpoint) != "" {
				endpoint = strings.TrimSpace(svc.WARPConfig.Endpoint)
			} else if svc.EffectiveProtocol() == config.ProtoWARP && !svc.IsCompanionWarp() {
				if cf := a.cloudflareConfig(); cf.CleanIP != "" {
					host, port := cf.ResolveEndpoint(warp.ModeAuto)
					endpoint = net.JoinHostPort(host, strconv.Itoa(port))
				}
			}
		}

		if svc.EffectiveProtocol() == config.ProtoWARP && !svc.IsCompanionWarp() {
			return cat.WarpUnhealthyDirectHint(endpoint), true, false
		}
		return cat.WarpUnhealthyDetourHint(endpoint), true, false
	}

	if rt.ProbeError != "" {
		return rt.ProbeError, false, false
	}
	if a.tracker != nil {
		sc := a.tracker.GetScore(svc.ID)
		label := circuitLabelForScore(cat, sc)
		if sc.LastFailureReason != "" {
			return label + " · " + sc.LastFailureReason, false, false
		}
		return label, false, false
	}
	return cat.NodeDrawerCircuitTripped(), false, false
}

func circuitLabelForScore(cat locales.Messages, sc telemetry.QualityScore) string {
	if sc.CircuitState == telemetry.CircuitHalfOpen {
		return cat.NodeDrawerCircuitHalfOpen()
	}
	if sc.CircuitCooldownRemaining > 0 {
		secs := max(1, int(math.Ceil(sc.CircuitCooldownRemaining.Seconds())))
		return cat.NodeDrawerCircuitTrippedCooldown(secs)
	}
	return cat.NodeDrawerCircuitTripped()
}

func extractWarpServerEndpoint(errText string) string {
	const prefix = "warp server ("
	idx := strings.Index(strings.ToLower(errText), prefix)
	if idx < 0 {
		return ""
	}
	rest := errText[idx+len(prefix):]
	end := strings.IndexByte(rest, ')')
	if end <= 0 {
		return ""
	}
	ep := strings.TrimSpace(rest[:end])
	if ep == "" || ep == "auto" {
		return ""
	}
	return ep
}

func (a *app) triggerServiceProbe(svc config.Service) {
	if a.mgr.StatusOf(svc.ID).State != runner.StateRunning {
		a.toast(a.catalog().TestRequiresRunning())
		return
	}
	a.mgr.ProbeService(svc, a.probeURLForService(svc))
}

func (a *app) triggerServiceDownloadTest(svc config.Service) {
	if a.mgr.StatusOf(svc.ID).State != runner.StateRunning {
		a.toast(a.catalog().TestRequiresRunning())
		return
	}
	a.mgr.DownloadTestService(svc, a.downloadTestURL())
}

func (a *app) cancelServiceDownloadTest(svc config.Service) {
	a.mgr.CancelDownloadTest(svc.ID)
}

func (a *app) triggerBatchTest() {
	_ = a.toggleBatchTest()
}

// toggleBatchTest cancels an active batch speed test or starts a new one.
// When a new run starts, the returned channel closes once its deferred cleanup
// callback has been posted to the UI thread.
func (a *app) toggleBatchTest() <-chan struct{} {
	if a.nodesUI.batchTesting.Peek() {
		a.batchRunID++
		a.batchActiveRunID.Store(0)
		if a.batchCancel != nil {
			a.batchCancel()
			a.batchCancel = nil
		}
		a.nodesUI.setBatchState(false, "")
		a.toast("已取消测速")
		return nil
	}

	var targets []config.Service
	for _, svc := range a.servicesSnapshot() {
		if a.mgr.StatusOf(svc.ID).State == runner.StateRunning {
			targets = append(targets, svc)
		}
	}
	if len(targets) == 0 {
		a.toast(a.catalog().TestRequiresRunning())
		return nil
	}

	a.batchRunID++
	runID := a.batchRunID
	a.batchActiveRunID.Store(int64(runID))
	ctx, cancel := context.WithCancel(context.Background())
	a.batchCancel = cancel
	a.nodesUI.setBatchState(true, "测延迟中...")

	downloadURL := a.downloadTestURL()
	probeURLs := make(map[string]string, len(targets))
	for _, svc := range targets {
		probeURLs[svc.ID] = a.probeURLForService(svc)
	}

	done := make(chan struct{})
	go func() {
		defer func() {
			a.batchActiveRunID.CompareAndSwap(int64(runID), 0)
			a.dispatchUI(func() {
				if a.batchRunID != runID {
					return
				}
				a.nodesUI.setBatchState(false, "")
				a.batchCancel = nil
				if a.nodeSortMode() == nodeSortLatency {
					a.refreshLatencySortSnapshot()
				}
			})
			close(done)
		}()

		// Phase 1: Parallel latency probes
		var wg sync.WaitGroup
		for _, svc := range targets {
			if ctx.Err() != nil {
				break
			}
			wg.Add(1)
			probeURL := probeURLs[svc.ID]
			go func(s config.Service, url string) {
				defer wg.Done()
				_, _ = a.mgr.ProbeServiceCtx(ctx, s, url)
			}(svc, probeURL)
		}
		wg.Wait()

		if ctx.Err() != nil {
			return
		}

		// Phase 2: Serial download speed tests
		total := len(targets)
		for i, svc := range targets {
			if ctx.Err() != nil {
				return
			}
			idx := i + 1
			a.dispatchUI(func() {
				if a.batchRunID != runID {
					return
				}
				a.nodesUI.batchStage.Set(fmt.Sprintf("测速中 (%d/%d)...", idx, total))
			})
			_, _ = a.mgr.DownloadTestServiceCtx(ctx, svc, downloadURL)
		}

		if ctx.Err() != nil {
			return
		}

		// Clear batch-active guard before running deferred IPv6/UDP capability probes so they execute
		// after download speed tests without bandwidth contention.
		a.batchActiveRunID.CompareAndSwap(int64(runID), 0)
		for _, svc := range targets {
			if st := a.mgr.StatusOf(svc.ID); st.State == runner.StateRunning && st.ProbeError == "" {
				a.maybeProbeServiceIPv6(svc.ID, true)
				a.maybeProbeServiceUDP(svc.ID, true)
			}
		}

		var successes, failures int
		for _, svc := range targets {
			st := a.mgr.StatusOf(svc.ID)
			if st.ProbeError != "" || st.SpeedError != "" {
				failures++
			} else {
				successes++
			}
		}

		a.dispatchUI(func() {
			if a.batchRunID != runID {
				return
			}
			if failures == 0 {
				a.toast(fmt.Sprintf("一键测速完成：全部 %d 个服务测速成功", successes))
			} else {
				a.toast(fmt.Sprintf("一键测速完成：%d 个成功，%d 个失败", successes, failures))
			}
		})
	}()
	return done
}

package app

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"naive-client/internal/boxengine"
	"naive-client/internal/config"
	"naive-client/internal/geodata"
	"naive-client/internal/routing"
	"naive-client/internal/runner"
	"naive-client/internal/tailnet"
	"naive-client/internal/warp"
)

// gatewayRuntimeSnapshot holds gateway-runtime-derived state that is not stored
// in PersistedState (loaded geodata DB handles, resolved bootstrap domains,
// tailnet runtime signature, and temporary background TUN fallback override).
// Persisted config fields are read lock-free from a.snapshotState().
type gatewayRuntimeSnapshot struct {
	Initialized         bool
	GeoSiteDB           *geodata.GeoSiteDB
	GeoIPDB             *geodata.GeoIPDB
	GeoTag              string
	BootstrapDomains    []string
	TailnetStateSig     string
	TrafficModeOverride string
}

type gatewayConfigSnapshot struct {
	Initialized        bool
	GatewayEnabled     bool
	GatewayPort        int
	GatewayAllowLAN    bool
	TrafficMode        string
	Services           []config.Service
	Rules              []routing.Rule
	Final              routing.RouteAction
	GeoSiteDB          *geodata.GeoSiteDB
	GeoIPDB            *geodata.GeoIPDB
	GeoTag             string
	BootstrapDomains   []string
	BootstrapDNS       string
	DomesticDNS        string
	RemoteDNS          string
	PreferIPv4         bool
	DNSStrategy        string
	DirectDNSStrategy  string
	ProxyDNSStrategy   string
	DNSOptimisticCache bool
	LogLevel           string
	TailnetEnabled     bool
	TailnetMode        string
	TailnetConfig      tailnet.Config
	TailnetStateSig    string
	Cloudflare         warp.Config
	SystemProxyBypass  []string
}

func (a *app) composeGatewaySnapshotLocked(st *PersistedState) gatewayConfigSnapshot {
	if st == nil {
		def := defaultPersistedState()
		st = &def
	}
	trafficMode := st.TrafficMode
	if a.gwRuntime.TrafficModeOverride != "" {
		trafficMode = a.gwRuntime.TrafficModeOverride
	}
	dnsStrat := normalizeDNSStrategy(st.DNSStrategy, st.PreferIPv4)
	cf := st.Cloudflare
	cf.Account = st.Cloudflare.Account.Clone()
	tnCfg := st.tailnetConfig()
	tnCfg.AdvertiseRoutes = append([]string(nil), tnCfg.AdvertiseRoutes...)
	return gatewayConfigSnapshot{
		Initialized:        a.gwRuntime.Initialized,
		GatewayEnabled:     st.GatewayEnabled,
		GatewayPort:        st.GatewayPort,
		GatewayAllowLAN:    st.GatewayAllowLAN,
		TrafficMode:        trafficMode,
		Services:           cloneServices(st.Services),
		Rules:              cloneRoutingRules(st.RoutingRules),
		Final:              cloneRouteAction(st.RoutingFinal),
		GeoSiteDB:          a.gwRuntime.GeoSiteDB,
		GeoIPDB:            a.gwRuntime.GeoIPDB,
		GeoTag:             a.gwRuntime.GeoTag,
		BootstrapDomains:   append([]string(nil), a.gwRuntime.BootstrapDomains...),
		BootstrapDNS:       st.BootstrapDNS,
		DomesticDNS:        effectiveDomesticDNSFor(st),
		RemoteDNS:          effectiveRemoteDNSFor(st),
		PreferIPv4:         dnsStrat == "ipv4_only" || dnsStrat == "prefer_ipv4",
		DNSStrategy:        dnsStrat,
		DirectDNSStrategy:  normalizeOptionalDNSStrategy(st.DirectDNSStrategy),
		ProxyDNSStrategy:   normalizeOptionalDNSStrategy(st.ProxyDNSStrategy),
		DNSOptimisticCache: st.DNSOptimisticCache,
		LogLevel:           normalizeLogLevel(st.LogLevel),
		TailnetEnabled:     st.TailnetEnabled,
		TailnetMode:        st.TailnetMode,
		TailnetConfig:      tnCfg,
		TailnetStateSig:    a.gwRuntime.TailnetStateSig,
		Cloudflare:         cf,
		SystemProxyBypass:  append([]string(nil), st.SystemProxyBypass...),
	}
}

func (a *app) syncTrafficLaneNames() {
	if a.traffic == nil {
		return
	}
	for _, r := range a.routingRulesSnapshot() {
		if r.ID != "" && r.Name != "" {
			a.traffic.SetLaneName(r.ID, r.Name)
		}
	}
}

func (a *app) refreshGatewaySnapshot() {
	a.publishStateSnapshot()
	a.syncTrafficLaneNames()
	st := a.snapshotState()
	rt := gatewayRuntimeSnapshot{
		Initialized:      true,
		GeoSiteDB:        a.cachedSiteDB,
		GeoIPDB:          a.cachedIPDB,
		GeoTag:           a.localGeodataVersion,
		BootstrapDomains: a.collectBootstrapDomainsFor(st),
		TailnetStateSig:  a.currentTailnetStateSig(),
	}
	a.gatewayMu.Lock()
	rt.TrafficModeOverride = a.gwRuntime.TrafficModeOverride
	a.gwRuntime = rt
	a.gatewayMu.Unlock()
}

func (a *app) refreshServicesSnapshot() {
	a.publishStateSnapshot()
}

func (a *app) snapshotServices() []config.Service {
	return cloneServices(a.snapshotState().Services)
}

func (a *app) getGatewaySnapshot() gatewayConfigSnapshot {
	st := a.snapshotState()
	a.gatewayMu.Lock()
	snap := a.composeGatewaySnapshotLocked(st)
	a.gatewayMu.Unlock()
	return snap
}

func (a *app) isGatewayEnabled() bool {
	return a.snapshotState().GatewayEnabled
}

func (a *app) collectNodeServerIPs() []string {
	var ips []string
	seen := make(map[string]bool)
	var mu sync.Mutex

	var pendingDomains []string
	seenDomains := make(map[string]bool)

	addHost := func(host string) {
		host = strings.TrimSpace(host)
		host = strings.TrimPrefix(host, "[")
		host = strings.TrimSuffix(host, "]")
		if host == "" {
			return
		}
		if ip := net.ParseIP(host); ip != nil {
			s := ip.String()
			mu.Lock()
			if !seen[s] {
				seen[s] = true
				ips = append(ips, s)
			}
			mu.Unlock()
			return
		}
		lower := strings.ToLower(host)
		if !seenDomains[lower] {
			seenDomains[lower] = true
			pendingDomains = append(pendingDomains, host)
		}
	}

	st := a.snapshotState()
	for _, svc := range st.Services {
		if svc.Server != "" {
			addHost(svc.Server)
		}
		for _, proxyURI := range svc.Proxies {
			if u, err := url.Parse(proxyURI); err == nil && u.Hostname() != "" {
				addHost(u.Hostname())
			}
		}
		if svc.ExternalURI != "" {
			if u, err := url.Parse(svc.ExternalURI); err == nil && u.Hostname() != "" {
				addHost(u.Hostname())
			}
		}
	}
	// Exclude bootstrap DNS & domestic DoH IPs from TUN routing to prevent routing deadlocks
	for _, b := range parseDNSList(st.BootstrapDNS, effectiveDefaultDNSList(boxengine.DefaultBootstrapDNS, boxengine.DefaultBootstrapDNSV6)) {
		if host, _, err := net.SplitHostPort(b); err == nil {
			b = host
		}
		addHost(b)
	}
	for _, d := range parseDNSList(effectiveDomesticDNSFor(st), effectiveDefaultDNSList(boxengine.DefaultDomesticDoH, boxengine.DefaultDomesticDoHV6)) {
		if u, err := url.Parse(d); err == nil && u.Hostname() != "" {
			addHost(u.Hostname())
		} else {
			if host, _, err := net.SplitHostPort(d); err == nil {
				d = host
			}
			addHost(d)
		}
	}
	// Exclude Cloudflare WARP Anycast subnets from TUN routing to prevent routing loops for local WARP and scans
	for _, warpCIDR := range warp.AnycastBypassCIDRs() {
		if !seen[warpCIDR] {
			seen[warpCIDR] = true
			ips = append(ips, warpCIDR)
		}
	}
	if st.Cloudflare.CleanIP != "" {
		addHost(st.Cloudflare.CleanIP)
	}
	for _, svc := range st.Services {
		if svc.WARPConfig != nil && svc.WARPConfig.Endpoint != "" {
			addHost(svc.WARPConfig.Endpoint)
		}
	}

	if len(pendingDomains) > 0 {
		resolvedMap := make(map[string][]net.IP, len(pendingDomains))
		var wg sync.WaitGroup
		sem := make(chan struct{}, 8) // Limit concurrent lookups
		for _, host := range pendingDomains {
			wg.Add(1)
			go func(targetHost string) {
				defer wg.Done()
				sem <- struct{}{}
				defer func() { <-sem }()

				resolved := a.resolveNodeHostIPs(targetHost)

				mu.Lock()
				resolvedMap[strings.ToLower(strings.TrimSpace(targetHost))] = resolved
				for _, ip := range resolved {
					if tailnet.IsTailnetIP(ip) {
						continue
					}
					s := ip.String()
					if !seen[s] {
						seen[s] = true
						ips = append(ips, s)
					}
				}
				mu.Unlock()
			}(host)
		}
		wg.Wait()
		if a != nil {
			a.resolvedNodeMu.Lock()
			if a.resolvedNodeIPs == nil {
				a.resolvedNodeIPs = make(map[string][]net.IP)
			}
			for k, v := range resolvedMap {
				if len(v) > 0 {
					a.resolvedNodeIPs[k] = v
				}
			}
			a.resolvedNodeMu.Unlock()
		}
	}

	return ips
}

func defaultLookupTailnetHostIPs(host string) []net.IP {
	if ips := lookupDNSServer(host, "100.100.100.100:53", 800*time.Millisecond); len(ips) > 0 {
		return ips
	}
	ctx, cancel := context.WithTimeout(context.Background(), 1000*time.Millisecond)
	defer cancel()
	ips, _ := net.DefaultResolver.LookupIP(ctx, "ip", host)
	return ips
}

func defaultLookupHostIPs(host string) []net.IP {
	ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
	defer cancel()
	ips, _ := net.DefaultResolver.LookupIP(ctx, "ip", host)
	if len(ips) == 0 {
		if !warp.IsIPv6OnlyHost() {
			ips = lookupDNSServer(host, "223.5.5.5:53", 1000*time.Millisecond)
		}
		if len(ips) == 0 {
			ips = lookupDNSServer(host, "[2400:3200::1]:53", 1000*time.Millisecond)
		}
	}
	return ips
}

func (a *app) resolveNodeHostIPs(host string) []net.IP {
	if a != nil && a.tailnetMgr != nil {
		st := a.tailnetMgr.Status()
		records := a.tailnetMgr.GetHostRecords()
		norm := tailnet.NormalizeHost(host)
		if ips := lookupHostRecordNetIPs(records, norm, st.MagicDNSSuffix); len(ips) > 0 {
			return ips
		}
		// Never leak Tailscale hostnames to public DNS (223.5.5.5); resolve via MagicDNS 100.100.100.100.
		tnMode := a.snapshotState().TailnetMode
		if tnMode != string(tailnet.ModeOff) && tailnet.IsTailnetHostname(tailnet.ModeHost, norm, st.MagicDNSSuffix) {
			if tnMode == string(tailnet.ModeEmbedded) {
				return nil
			}
			lookupTarget := norm
			if sfx := tailnet.NormalizeHost(st.MagicDNSSuffix); sfx != "" && !strings.Contains(norm, ".") {
				lookupTarget = norm + "." + sfx
			}
			lookupTailnet := defaultLookupTailnetHostIPs
			if a.lookupTailnetHostIPs != nil {
				lookupTailnet = a.lookupTailnetHostIPs
			}
			return lookupTailnet(lookupTarget)
		}
	}

	lookup := defaultLookupHostIPs
	if a != nil && a.lookupHostIPs != nil {
		lookup = a.lookupHostIPs
	}
	return lookup(host)
}

func lookupHostRecordNetIPs(records map[string][]string, normHost, suffix string) []net.IP {
	if len(records) == 0 || normHost == "" {
		return nil
	}
	rawIPs := records[normHost]
	if len(rawIPs) == 0 && !strings.Contains(normHost, ".") {
		if sfx := tailnet.NormalizeHost(suffix); sfx != "" {
			rawIPs = records[normHost+"."+sfx]
		}
	}
	var out []net.IP
	for _, rawIP := range rawIPs {
		if ip := net.ParseIP(strings.TrimSpace(rawIP)); ip != nil {
			out = append(out, ip)
		}
	}
	return out
}

func lookupDNSServer(host, serverAddr string, timeout time.Duration) []net.IP {
	if strings.TrimSpace(host) == "" {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	r := &net.Resolver{
		PreferGo: true,
		Dial: func(ctx context.Context, network, address string) (net.Conn, error) {
			d := net.Dialer{Timeout: timeout}
			return d.DialContext(ctx, "udp", serverAddr)
		},
	}
	ips, _ := r.LookupIP(ctx, "ip", host)
	return ips
}

func (a *app) nodeIPResolver() func(host string) []net.IP {
	return func(host string) []net.IP {
		key := strings.ToLower(strings.TrimSpace(host))
		a.resolvedNodeMu.RLock()
		if ips, ok := a.resolvedNodeIPs[key]; ok && len(ips) > 0 {
			a.resolvedNodeMu.RUnlock()
			return ips
		}
		a.resolvedNodeMu.RUnlock()

		ips := a.resolveNodeHostIPs(host)
		if len(ips) > 0 {
			a.resolvedNodeMu.Lock()
			if a.resolvedNodeIPs == nil {
				a.resolvedNodeIPs = make(map[string][]net.IP)
			}
			a.resolvedNodeIPs[key] = ips
			a.resolvedNodeMu.Unlock()
		}
		return ips
	}
}

func (a *app) getGateway() *boxengine.Engine {
	a.gatewayMu.Lock()
	gw := a.gateway
	a.gatewayMu.Unlock()
	return gw
}

func (a *app) isGatewayActiveOrStarting() bool {
	a.gatewayMu.Lock()
	active := a.gateway != nil || a.startingGateway != nil || a.gatewayStarting
	a.gatewayMu.Unlock()
	return active
}

func (a *app) waitLocalPortReady(svcID string, port int, maxWait time.Duration) {
	if port <= 0 {
		return
	}
	addr := fmt.Sprintf("127.0.0.1:%d", port)
	deadline := time.Now().Add(maxWait)
	for time.Now().Before(deadline) {
		if a.mgr == nil || a.mgr.StatusOf(svcID).State != runner.StateRunning {
			return
		}
		conn, err := net.DialTimeout("tcp", addr, 150*time.Millisecond)
		if err == nil {
			_ = conn.Close()
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
}

const defaultEmbeddedTailnetReadyTimeout = 15 * time.Second

func (a *app) waitServiceReadyForInitialProbe(svc config.Service) {
	if svc.EffectiveEngine() != config.EngineSingBox {
		if a.mgr != nil {
			st := a.mgr.StatusOf(svc.ID)
			if st.AllocatedPort > 0 {
				a.waitLocalPortReady(svc.ID, st.AllocatedPort, 2*time.Second)
			}
		}
		return
	}
	if targetHost := a.embeddedTailnetTargetHost(svc); targetHost != "" {
		timeout := a.embeddedTailnetReadyTimeout
		if timeout <= 0 {
			timeout = defaultEmbeddedTailnetReadyTimeout
		}
		a.waitEmbeddedTailnetReady(svc.ID, targetHost, timeout)
		return
	}
	time.Sleep(200 * time.Millisecond)
}

func (a *app) embeddedTailnetTargetHost(svc config.Service) string {
	if a == nil || a.tailnetMgr == nil || svc.EffectiveEngine() != config.EngineSingBox {
		return ""
	}
	st := a.tailnetMgr.Status()
	cfg := a.tailnetMgr.GetConfig()
	if !cfg.Enabled {
		return ""
	}
	isEmbedded := st.ActiveMode == tailnet.ModeEmbedded || (cfg.Mode == tailnet.ModeEmbedded && st.ActiveMode != tailnet.ModeHost)
	if !isEmbedded {
		return ""
	}
	targetSvc := svc
	if svc.IsCompanionWarp() && svc.DetourServiceID != "" {
		for _, candidate := range a.snapshotServices() {
			if candidate.ID == svc.DetourServiceID {
				targetSvc = candidate
				break
			}
		}
	}
	host := extractServiceEntryHost(targetSvc)
	if host == "" {
		return ""
	}
	if !tailnet.IsTailnetTarget(tailnet.ModeEmbedded, host, st.MagicDNSSuffix, nil) {
		return ""
	}
	return host
}

func isEmbeddedTailnetReadyForHost(st tailnet.Status, host string) bool {
	if !st.Enabled || st.ActiveMode != tailnet.ModeEmbedded {
		return true
	}
	switch st.BackendState {
	case "NeedsLogin", "Stopped":
		return true
	case "Offline":
		return st.Error != ""
	case "Running":
		if len(st.Self.IPs) == 0 {
			return false
		}
		norm := tailnet.NormalizeHost(host)
		if norm == "" {
			return len(st.Peers) > 0
		}
		if net.ParseIP(norm) != nil {
			for _, ip := range st.Self.IPs {
				if tailnet.NormalizeHost(ip) == norm {
					return true
				}
			}
			// On cold boot, tsnet's on-disk netmap-cache only stores Self+DNS with 0 peers.
			// Wait until the live netmap from controlplane populates Peers before dialing a peer IP.
			return len(st.Peers) > 0
		}
		if hostRecordMatchesStatus(st, norm) {
			return true
		}
		// Never treat a peerless on-disk cached netmap (Self+MagicDNSSuffix, 0 peers) as ready
		// for a peer domain; wait for the live netmap from controlplane to populate Peers.
		return len(st.Peers) > 0
	default:
		return false
	}
}

func hostRecordMatchesStatus(st tailnet.Status, normHost string) bool {
	if normHost == "" {
		return false
	}
	records := tailnet.HostRecordsFromStatus(&st)
	if len(records) == 0 {
		return false
	}
	if _, ok := records[normHost]; ok {
		return true
	}
	if sfx := tailnet.NormalizeHost(st.MagicDNSSuffix); sfx != "" && !strings.Contains(normHost, ".") {
		if _, ok := records[normHost+"."+sfx]; ok {
			return true
		}
	}
	return false
}

func (a *app) isEmbeddedTailnetReadyNow(st tailnet.Status, host string) bool {
	if !isEmbeddedTailnetReadyForHost(st, host) {
		return false
	}
	if !st.Enabled || st.ActiveMode != tailnet.ModeEmbedded || st.BackendState != "Running" {
		return true
	}
	norm := tailnet.NormalizeHost(host)
	if norm == "" || net.ParseIP(norm) != nil {
		return true
	}
	// When the host is a known Tailnet peer/self record, require tailscale-dns to match the
	// host itself rather than falling back to MagicDNSSuffix (which already matches on-disk
	// cached DNS config before peer magicHosts are populated).
	fallbackSuffix := st.MagicDNSSuffix
	if hostRecordMatchesStatus(st, norm) {
		fallbackSuffix = ""
	}
	if a.tailscaleDNSReadyFn != nil {
		return a.tailscaleDNSReadyFn(norm, fallbackSuffix)
	}
	gw := a.getGateway()
	if gw == nil {
		return true
	}
	return gw.IsTailscaleDNSReady(norm, fallbackSuffix)
}

func (a *app) waitEmbeddedTailnetReady(svcID, host string, maxWait time.Duration) {
	if a == nil || a.tailnetMgr == nil || maxWait <= 0 {
		return
	}
	checkCh := make(chan struct{}, 1)
	triggerCheck := func() {
		select {
		case checkCh <- struct{}{}:
		default:
		}
	}

	unsub := a.tailnetMgr.Subscribe(func(tailnet.Status) {
		triggerCheck()
	})
	defer unsub()

	if a.isEmbeddedTailnetReadyNow(a.tailnetMgr.Status(), host) {
		return
	}

	timer := time.NewTimer(maxWait)
	defer timer.Stop()
	// Poll briefly so once BackendState becomes Running (which fires in tailscale's
	// local.go before authReconfigLocked populates tailscale-dns's magicHosts), we
	// detect tailscale-dns readiness within tens of milliseconds.
	poll := time.NewTicker(30 * time.Millisecond)
	defer poll.Stop()

	for {
		select {
		case <-checkCh:
			if a.isEmbeddedTailnetReadyNow(a.tailnetMgr.Status(), host) {
				return
			}
		case <-poll.C:
			if a.mgr != nil && svcID != "" && a.mgr.StatusOf(svcID).State != runner.StateRunning {
				return
			}
			if a.isEmbeddedTailnetReadyNow(a.tailnetMgr.Status(), host) {
				return
			}
		case <-a.quitCh:
			return
		case <-timer.C:
			return
		}
	}
}

func (a *app) hasActiveTun() bool {
	return a.tun != nil && a.tun.Active()
}

func (a *app) closeTun() {
	if a.tun != nil {
		_ = a.tun.Close()
	}
}

func (a *app) getLastGatewayErr() error {
	a.gatewayMu.Lock()
	err := a.lastGatewayErr
	a.gatewayMu.Unlock()
	return err
}

func (a *app) setLastGatewayErr(err error) {
	a.gatewayMu.Lock()
	a.lastGatewayErr = err
	a.gatewayMu.Unlock()
	a.dispatchUI(func() {
		bumpRev(a.sig.gatewayStatusRev)
	})
}

func (a *app) getTrafficMode() string {
	a.gatewayMu.Lock()
	override := a.gwRuntime.TrafficModeOverride
	a.gatewayMu.Unlock()
	if override != "" {
		return override
	}
	return a.snapshotState().TrafficMode
}

func (a *app) setTrafficModeState(mode string) {
	a.setTrafficModeSignal(mode)
	a.gatewayMu.Lock()
	a.gwRuntime.TrafficModeOverride = ""
	a.gatewayMu.Unlock()
	a.publishStateSnapshot()
}

func (a *app) setSnapshotTrafficModeLocked(mode string) {
	a.gatewayMu.Lock()
	a.gwRuntime.TrafficModeOverride = mode
	a.gatewayMu.Unlock()
}

func (a *app) handleGatewayCloudflareAccountUpdate(eng *boxengine.Engine, acc warp.Account) {
	if eng == nil {
		return
	}
	var allocPorts map[string]int
	if a.mgr != nil {
		allocPorts = a.mgr.AllocatedPorts()
	}
	accCopy := acc.Clone()
	a.gatewayMu.Lock()
	if a.gateway != eng && a.startingGateway != eng {
		a.gatewayMu.Unlock()
		return
	}
	prevSnap := a.composeGatewaySnapshotLocked(a.snapshotStateLocked())
	prevSig := a.gatewayConfigSignatureForSnapshot(prevSnap, allocPorts)
	a.setCloudflareAccountSignal(accCopy)
	snap, rev := a.snapshotPersistedStateLocked()
	if a.gwRuntime.Initialized && prevSig == a.lastGatewaySig {
		nextSnap := a.composeGatewaySnapshotLocked(&snap)
		a.lastGatewaySig = a.gatewayConfigSignatureForSnapshot(nextSnap, allocPorts)
	}
	a.gatewayMu.Unlock()

	a.persistStateFiles(snap, rev)
	a.dispatchUI(func() {
		if a.cloudflareUI != nil {
			a.cloudflareUI.bumpRev()
		}
	})
}

func (a *app) ensureGatewaySynced() error {
	a.gatewayLifecycleMu.Lock()
	var allocPorts map[string]int
	if a.mgr != nil {
		allocPorts = a.mgr.AllocatedPorts()
	}
	st := a.snapshotState()
	a.gatewayMu.Lock()
	snap := a.composeGatewaySnapshotLocked(st)
	gw := a.gateway
	lastSig := a.lastGatewaySig
	a.gatewayMu.Unlock()
	if !snap.Initialized {
		a.refreshGatewaySnapshot()
		snap = a.getGatewaySnapshot()
	}
	if !snap.GatewayEnabled {
		a.gatewayLifecycleMu.Unlock()
		return errors.New("gateway engine is not running")
	}
	if gw != nil && a.gatewayConfigSignatureForSnapshot(snap, allocPorts) == lastSig {
		a.gatewayLifecycleMu.Unlock()
		return nil
	}
	needSave, toastMsg, err := a.startGatewayWithFallbackLocked()
	a.gatewayLifecycleMu.Unlock()
	if needSave || toastMsg != "" {
		a.dispatchUI(func() {
			if toastMsg != "" {
				a.toast(toastMsg)
			}
			if needSave {
				a.setTrafficModeState("port")
				a.commitGateway()
			}
		})
	}
	if err != nil && a.getGateway() == nil {
		return fmt.Errorf("网关内核启动失败: %w", err)
	}
	return err
}

func (a *app) startGateway() error {
	a.gatewayLifecycleMu.Lock()
	defer a.gatewayLifecycleMu.Unlock()
	a.refreshGatewaySnapshot()
	return a.startGatewayLocked()
}

func (a *app) detachGatewayLocked() *boxengine.Engine {
	a.gatewayMu.Lock()
	oldGw := a.gateway
	a.gateway = nil
	a.startingGateway = nil
	a.lastGatewayErr = nil
	a.lastGatewaySig = ""
	a.gatewayMu.Unlock()
	return oldGw
}

func (a *app) startGatewayLocked() error {
	a.gatewayMu.Lock()
	a.gatewayStarting = true
	a.gatewayMu.Unlock()
	defer func() {
		a.gatewayMu.Lock()
		a.gatewayStarting = false
		a.gatewayMu.Unlock()
		a.dispatchUI(a.syncKeepRunning)
	}()
	if oldGw := a.detachGatewayLocked(); oldGw != nil {
		// Release gatewayMu before calling Stop() so in-flight engine callbacks
		// (e.g. OnCloudflareAccountUpdate) cannot ABBA-deadlock during shutdown.
		_ = oldGw.Stop()
	}
	snap := a.getGatewaySnapshot()
	if !snap.Initialized {
		a.refreshGatewaySnapshot()
		snap = a.getGatewaySnapshot()
	}
	if a.tailnetMgr != nil && snap.TailnetMode != string(tailnet.ModeEmbedded) {
		a.tailnetMgr.BindEmbeddedEndpoint(nil)
	}
	if !snap.GatewayEnabled {
		return nil
	}
	port := snap.GatewayPort
	if port <= 0 {
		port = 10809
	}

	var allocPorts map[string]int
	var activeIDs map[string]bool
	if a.mgr != nil {
		allocPorts = a.mgr.AllocatedPorts()
		activeIDs = a.mgr.RunningServiceIDs()
	}

	trafficMode := snap.TrafficMode
	wantForceIPv6 := effectiveSnapSubStrategy(snap.ProxyDNSStrategy, snap.DNSStrategy) != "ipv4_only" ||
		effectiveSnapSubStrategy(snap.DirectDNSStrategy, snap.DNSStrategy) != "ipv4_only"
	var tunCfg tunLaunchConfig
	if trafficMode == "tun" {
		if a.tun == nil {
			err := errors.New("TUN backend is not configured")
			a.setLastGatewayErr(err)
			return err
		}
		var err error
		tunCfg, err = a.tun.Prepare(wantForceIPv6)
		if err != nil {
			a.setLastGatewayErr(err)
			return err
		}
	} else {
		a.closeTun()
	}

	tnInfo := a.resolveTailnetRuntimeInfo(snap)
	tnCfg := tnInfo.Config
	tnMode := tnInfo.Mode

	listenHost, dualStackLoopback := gatewayListenTarget(snap.GatewayAllowLAN, port)

	cfCfg := snap.Cloudflare
	cfCfg.Account = cfCfg.Account.Clone()
	var eng *boxengine.Engine
	var err error
	eng, err = boxengine.New(boxengine.EngineOptions{
		ListenAddr:            net.JoinHostPort(listenHost, strconv.Itoa(port)),
		TrafficMode:           trafficMode,
		TunFD:                 tunCfg.FD,
		TunInterface:          tunCfg.Interface,
		TunAddresses:          tunCfg.Addresses,
		TunCreator:            tunCfg.Creator,
		NodeIPResolver:        a.nodeIPResolver(),
		Services:              cloneServices(snap.Services),
		AllocatedPorts:        allocPorts,
		ActiveIDs:             activeIDs,
		Rules:                 cloneRoutingRules(snap.Rules),
		FinalAction:           string(snap.Final.Type),
		FinalRoute:            cloneRouteAction(snap.Final),
		GeoSiteDB:             snap.GeoSiteDB,
		GeoIPDB:               snap.GeoIPDB,
		Tracker:               a.tracker,
		FailureMonitor:        a.failureMonitor,
		TrafficStats:          a.traffic,
		Blocker:               a.blocker,
		BootstrapDomains:      append([]string(nil), snap.BootstrapDomains...),
		BootstrapDNS:          parseOptionalDNSList(snap.BootstrapDNS),
		DomesticDoH:           parseOptionalDNSList(snap.DomesticDNS),
		RemoteDoH:             parseOptionalDNSList(snap.RemoteDNS),
		PreferIPv4:            snap.PreferIPv4,
		DNSStrategy:           snap.DNSStrategy,
		DirectDNSStrategy:     snap.DirectDNSStrategy,
		ProxyDNSStrategy:      snap.ProxyDNSStrategy,
		DNSOptimisticCache:    snap.DNSOptimisticCache,
		DualStackLoopback:     dualStackLoopback,
		TailnetConfig:         &tnCfg,
		TailnetMode:           tnMode,
		TailnetHostExcludes:   tnInfo.Excludes,
		TailnetMagicDNSSuffix: tnInfo.MagicDNSSuffix,
		TailnetHostRecords:    tnInfo.HostRecords,
		TailnetHostInterface:  tnInfo.HostInterface,
		CloudflareConfig:      &cfCfg,
		OnCloudflareAccountUpdate: func(acc warp.Account) {
			a.dispatchUI(func() {
				a.handleGatewayCloudflareAccountUpdate(eng, acc)
			})
		},
		StateDir: a.userDataDir(),
		LogLevel: normalizeLogLevel(snap.LogLevel),
		OnLog:    a.appendGatewayLog,
		OnTelemetryUpdate: func() {
			a.notifyTelemetryUI()
		},
	})
	if err != nil {
		if trafficMode == "tun" {
			a.detachGatewayLocked()
			a.closeTun()
		}
		a.setLastGatewayErr(err)
		a.appendSystemLog("ERROR", "Gateway build failed: %v", err)
		return err
	}
	a.gatewayMu.Lock()
	a.startingGateway = eng
	a.gatewayMu.Unlock()
	if err := eng.Start(); err != nil {
		a.gatewayMu.Lock()
		if a.startingGateway == eng {
			a.startingGateway = nil
		}
		a.gatewayMu.Unlock()
		_ = eng.Close()
		if trafficMode == "tun" {
			a.detachGatewayLocked()
			a.closeTun()
		}
		a.setLastGatewayErr(err)
		a.appendSystemLog("ERROR", "Gateway start failed: %v", err)
		return err
	}
	tnSig := a.currentTailnetStateSig()
	a.gatewayMu.Lock()
	if a.startingGateway == eng {
		a.startingGateway = nil
	}
	a.gateway = eng
	a.gatewayStarting = false
	a.lastGatewayErr = nil
	if cur := a.snapshotStateLocked(); cur != nil {
		snap.Cloudflare.Account = cur.Cloudflare.Account.Clone()
	}
	snap.TailnetStateSig = tnSig
	a.gwRuntime.TailnetStateSig = tnSig
	a.lastGatewaySig = a.gatewayConfigSignatureForSnapshot(snap, allocPorts)
	a.gatewayMu.Unlock()
	a.appendSystemLog("INFO", "Gateway started on %s (mode: %s)", eng.Addr(), trafficMode)

	if a.tailnetMgr != nil {
		if tnMode == tailnet.ModeEmbedded {
			a.tailnetMgr.BindEmbeddedEndpoint(eng.TailscaleEndpoint())
		} else {
			a.tailnetMgr.BindEmbeddedEndpoint(nil)
		}
	}

	if trafficMode == "sysproxy" && a.sysproxy != nil {
		sp, addr, bypass := a.sysproxy, eng.LocalProxyAddr(), snap.SystemProxyBypass
		a.runSysproxyOp(func() { _ = sp.Set(addr, bypass) })
	} else if trafficMode == "tun" && a.sysproxy != nil {
		sp, iface := a.sysproxy, tunCfg.Interface
		a.runSysproxyOp(func() { _ = sp.MarkDirtyTun(iface) })
	}
	a.releaseUnusedMemory()
	a.schedulePendingUpdateRetry()
	a.dispatchUI(func() {
		if a.sig.trafficMode != nil {
			a.sig.trafficMode.Set(a.getTrafficMode())
		}
		bumpRev(a.sig.gatewayStatusRev)
		a.syncKeepRunning()
	})
	return nil
}

func filterEffectiveDomesticDNS(dns string) string {
	// If 100.100.100.100 was set in domestic DNS to work around Tailscale,
	// fall back to default public domestic DoH so domestic domains don't flood MagicDNS.
	if strings.Contains(dns, "100.100.100.100") || strings.Contains(dns, "fd7a:115c:a1e0::53") {
		return ""
	}
	return dns
}

func effectiveDomesticDNSFor(st *PersistedState) string {
	dns := st.DomesticDNS
	if dns == "" {
		dns = st.BootstrapDoH
	}
	return filterEffectiveDomesticDNS(dns)
}

func effectiveRemoteDNSFor(st *PersistedState) string {
	if st.RemoteDNS != "" {
		return st.RemoteDNS
	}
	return st.RemoteDoH
}

func (a *app) effectiveDomesticDNS() string {
	return filterEffectiveDomesticDNS(a.domesticDNS())
}

func (a *app) effectiveRemoteDNS() string {
	return a.remoteDNS()
}

func parseDNSList(s string, defaults []string) []string {
	var list []string
	for _, part := range strings.Split(s, ",") {
		clean := strings.TrimSpace(part)
		if clean != "" {
			list = append(list, clean)
		}
	}
	if len(list) == 0 {
		return defaults
	}
	return list
}

func parseOptionalDNSList(s string) []string {
	return parseDNSList(s, nil)
}

func effectiveDefaultDNSList(v4, v6 []string) []string {
	if warp.IsIPv6OnlyHost() {
		return v6
	}
	return v4
}

func effectiveSnapSubStrategy(override, global string) string {
	if s := normalizeOptionalDNSStrategy(override); s != "" {
		return s
	}
	return global
}

func effectiveProxyDNSStrategyFor(st *PersistedState) string {
	global := normalizeDNSStrategy(st.DNSStrategy, st.PreferIPv4)
	return effectiveSnapSubStrategy(st.ProxyDNSStrategy, global)
}

func (a *app) effectiveProxyDNSStrategy() string {
	return effectiveSnapSubStrategy(a.proxyDNSStrategy(), a.dnsStrategy())
}

func canBindIPv6Loopback(port int) bool {
	if port <= 0 {
		return false
	}
	ln, err := net.Listen("tcp6", fmt.Sprintf("[::1]:%d", port))
	if err != nil {
		return false
	}
	_ = ln.Close()
	return true
}

func canBindIPv6Wildcard(port int) bool {
	if port <= 0 {
		return false
	}
	ln, err := net.Listen("tcp", fmt.Sprintf("[::]:%d", port))
	if err != nil {
		return false
	}
	_ = ln.Close()
	return true
}

func gatewayListenTarget(allowLAN bool, port int) (listenHost string, dualStackLoopback bool) {
	if !allowLAN {
		return "127.0.0.1", canBindIPv6Loopback(port)
	}
	if canBindIPv6Wildcard(port) {
		return "::", false
	}
	return "0.0.0.0", false
}

var ignoredLANInterfacePrefixes = []string{
	"utun", "tun", "tap", "wg", "tailscale",
	"docker", "br-", "veth", "virbr", "vmnet", "vboxnet",
	"awdl", "llw", "anpi", "bridge", "lo", "gif", "stf", "ap",
}

func isIgnoredLANInterface(name string) bool {
	lower := strings.ToLower(strings.TrimSpace(name))
	for _, prefix := range ignoredLANInterfacePrefixes {
		if strings.HasPrefix(lower, prefix) {
			return true
		}
	}
	return false
}

func isTailscaleCGNATv4(ip net.IP) bool {
	ip4 := ip.To4()
	if ip4 == nil {
		return false
	}
	// 100.64.0.0/10
	return ip4[0] == 100 && ip4[1] >= 64 && ip4[1] <= 127
}

func isTailscaleULA6(ip net.IP) bool {
	ip16 := ip.To16()
	if ip16 == nil || ip.To4() != nil {
		return false
	}
	// fd7a:115c:a1e0::/48
	return ip16[0] == 0xfd && ip16[1] == 0x7a &&
		ip16[2] == 0x11 && ip16[3] == 0x5c &&
		ip16[4] == 0xa1 && ip16[5] == 0xe0
}

func discoverLANIPs() []string {
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil
	}
	var v4s, v6s []string
	seen := make(map[string]bool)
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		if isIgnoredLANInterface(iface.Name) {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, raw := range addrs {
			ipNet, ok := raw.(*net.IPNet)
			if !ok || ipNet.IP == nil {
				continue
			}
			ip := ipNet.IP
			if ip.IsLoopback() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsMulticast() || ip.IsUnspecified() {
				continue
			}
			if ip4 := ip.To4(); ip4 != nil {
				if isTailscaleCGNATv4(ip4) {
					continue
				}
				if ip4.IsPrivate() {
					s := ip4.String()
					if !seen[s] {
						seen[s] = true
						v4s = append(v4s, s)
					}
				}
				continue
			}
			if ip.IsGlobalUnicast() && !isTailscaleULA6(ip) {
				s := ip.String()
				if !seen[s] {
					seen[s] = true
					v6s = append(v6s, s)
				}
			}
		}
	}
	return selectDualStackLANIPs(v4s, v6s, 4)
}

func selectDualStackLANIPs(v4s, v6s []string, maxTotal int) []string {
	if maxTotal <= 0 {
		return nil
	}
	v4 := append([]string(nil), v4s...)
	v6 := append([]string(nil), v6s...)
	sort.Strings(v4)
	sort.Strings(v6)
	if len(v4)+len(v6) <= maxTotal {
		return append(v4, v6...)
	}
	v6Quota := min(len(v6), maxTotal/2)
	v4Quota := min(len(v4), maxTotal-v6Quota)
	if rem := maxTotal - v4Quota - v6Quota; rem > 0 {
		addV6 := min(rem, len(v6)-v6Quota)
		v6Quota += addV6
		rem -= addV6
		if rem > 0 {
			v4Quota += min(rem, len(v4)-v4Quota)
		}
	}
	out := make([]string, 0, v4Quota+v6Quota)
	out = append(out, v4[:v4Quota]...)
	out = append(out, v6[:v6Quota]...)
	return out
}

func (a *app) cachedLANIPs() []string {
	if a.listLANIPsFn != nil {
		return a.listLANIPsFn()
	}
	now := time.Now()
	a.gatewayMu.Lock()
	if !a.lanIPsUpdatedAt.IsZero() && now.Sub(a.lanIPsUpdatedAt) < 5*time.Second {
		out := append([]string(nil), a.lanIPsCache...)
		a.gatewayMu.Unlock()
		return out
	}
	a.gatewayMu.Unlock()

	ips := discoverLANIPs()
	a.gatewayMu.Lock()
	a.lanIPsCache = append([]string(nil), ips...)
	a.lanIPsUpdatedAt = now
	a.gatewayMu.Unlock()
	return ips
}

func (a *app) applyGatewayAllowLANChange() {
	a.gatewayMu.Lock()
	a.lanIPsUpdatedAt = time.Time{}
	a.gatewayMu.Unlock()
	a.commitGateway()
	if a.gatewayEnabled() && !a.isGatewayActiveOrStarting() {
		if err := a.startGatewayWithFallback(); err != nil {
			a.toast("网关启动失败: " + err.Error())
		}
	}
}

func (a *app) collectBootstrapDomains() []string {
	st := a.exportPersistedState()
	return a.collectBootstrapDomainsFor(&st)
}

func (a *app) collectBootstrapDomainsFor(st *PersistedState) []string {
	if st == nil {
		def := defaultPersistedState()
		st = &def
	}
	var tnStatus tailnet.Status
	if a.tailnetMgr != nil {
		tnStatus = a.tailnetMgr.Status()
	}
	effectiveMode := tnStatus.ActiveMode
	if effectiveMode == "" || effectiveMode == tailnet.ModeOff {
		// In ModeAuto with TailnetEnabled false, cooperative host detection may still enable
		// ModeHost at gateway startup; never hijack *.ts.net to public bootstrap-dns (223.5.5.5).
		if st.TailnetMode != string(tailnet.ModeOff) {
			effectiveMode = tailnet.ModeHost
		}
	}

	var domains []string
	seen := make(map[string]bool)
	add := func(host string, excludeTailnet bool) {
		host = strings.TrimSpace(host)
		if host == "" {
			return
		}
		if h, _, err := net.SplitHostPort(host); err == nil {
			host = h
		}
		host = tailnet.NormalizeHost(host)
		if host == "" || net.ParseIP(host) != nil {
			return
		}
		if excludeTailnet && tailnet.IsTailnetHostname(effectiveMode, host, tnStatus.MagicDNSSuffix) {
			return
		}
		if !seen[host] {
			seen[host] = true
			domains = append(domains, host)
		}
	}

	for _, svc := range st.Services {
		if svc.Server != "" {
			add(svc.Server, true)
		}
		for _, p := range svc.Proxies {
			if u, err := url.Parse(p); err == nil && u.Hostname() != "" {
				add(u.Hostname(), true)
			}
		}
		if svc.ExternalURI != "" {
			if u, err := url.Parse(svc.ExternalURI); err == nil && u.Hostname() != "" {
				add(u.Hostname(), true)
			}
		}
	}

	// Collect domestic DoH domains to ensure they can be resolved via Bootstrap DNS without deadlocking.
	for _, ep := range parseDNSList(effectiveDomesticDNSFor(st), effectiveDefaultDNSList(boxengine.DefaultDomesticDoH, boxengine.DefaultDomesticDoHV6)) {
		if u, err := url.Parse(ep); err == nil && u.Hostname() != "" {
			add(u.Hostname(), false)
		}
	}

	sort.Strings(domains)
	return domains
}

func (a *app) initDNS() {
	a.refreshGatewaySnapshot()
	if a.isGatewayActiveOrStarting() {
		a.scheduleGatewaySync()
	}
}

func (a *app) stopGateway() {
	a.gatewaySyncMu.Lock()
	a.gatewaySyncPending = false
	a.gatewaySyncMu.Unlock()
	if sp := a.sysproxy; sp != nil {
		a.runSysproxyOpSync(func() { _ = sp.Unset() })
	}
	a.gatewayLifecycleMu.Lock()
	oldGw := a.detachGatewayLocked()
	if oldGw != nil {
		_ = oldGw.Stop()
	}
	a.closeTun()
	a.gatewayLifecycleMu.Unlock()
	if a.tailnetMgr != nil && a.snapshotState().TailnetMode != string(tailnet.ModeEmbedded) {
		a.tailnetMgr.BindEmbeddedEndpoint(nil)
	}
	a.dispatchUI(func() {
		bumpRev(a.sig.gatewayStatusRev)
		a.syncKeepRunning()
	})
}

type tailnetRuntimeInfo struct {
	Config         tailnet.Config
	Mode           tailnet.Mode
	Excludes       []string
	MagicDNSSuffix string
	HostRecords    map[string][]string
	HostInterface  string
}

func (a *app) resolveTailnetRuntimeInfo(snap gatewayConfigSnapshot) tailnetRuntimeInfo {
	info := tailnetRuntimeInfo{
		Mode:   tailnet.ModeOff,
		Config: snap.TailnetConfig,
	}
	if a.tailnetMgr != nil {
		info.Config = a.tailnetMgr.GetConfig()
	}
	if snap.TailnetMode == string(tailnet.ModeOff) {
		return info
	}

	if a.tailnetMgr != nil {
		if a.tailnetMgr.ShouldUseHostMode() {
			st := a.tailnetMgr.Status()
			if st.BackendState != "Running" {
				if detected := a.tailnetMgr.DetectHostStatus(); detected != nil && detected.BackendState == "Running" {
					st = *detected
				}
			}
			info.Mode = tailnet.ModeHost
			info.Excludes = tailnet.ExcludeAddressesFromStatus(&st)
			info.MagicDNSSuffix = st.MagicDNSSuffix
			info.HostRecords = tailnet.HostRecordsFromStatus(&st)
			info.HostInterface = tailnet.DetectHostInterfaceForIPs(st.Self.IPs...)
		} else if a.tailnetMgr.ShouldUseEmbeddedMode() {
			info.Mode = tailnet.ModeEmbedded
			info.MagicDNSSuffix = a.tailnetMgr.GetMagicDNSSuffix()
		} else if hostSt := a.tailnetMgr.DetectHostStatus(); hostSt != nil && hostSt.BackendState == "Running" {
			info.Mode = tailnet.ModeHost
			info.Excludes = tailnet.ExcludeAddressesFromStatus(hostSt)
			info.MagicDNSSuffix = hostSt.MagicDNSSuffix
			info.HostRecords = tailnet.HostRecordsFromStatus(hostSt)
			info.HostInterface = tailnet.DetectHostInterfaceForIPs(hostSt.Self.IPs...)
		}
	}

	if runtime.GOOS == "darwin" && (info.Mode == tailnet.ModeOff || (info.Mode == tailnet.ModeHost && info.MagicDNSSuffix == "")) {
		if sfx := detectDarwinTailscaleMagicDNS("/etc/resolv.conf", "/etc/resolver"); sfx != "" {
			if info.Mode == tailnet.ModeOff {
				info.Mode = tailnet.ModeHost
				info.Excludes = append([]string(nil), tailnet.DefaultTailnetSubnets...)
			}
			if info.MagicDNSSuffix == "" {
				info.MagicDNSSuffix = sfx
			}
		}
	}

	if info.Mode == tailnet.ModeHost && info.HostInterface == "" {
		info.HostInterface = tailnet.DetectHostInterface()
	}
	return info
}

func detectDarwinTailscaleMagicDNS(resolvConfPath, resolverDir string) string {
	if resolvConfPath != "" {
		if data, err := os.ReadFile(resolvConfPath); err == nil {
			s := string(data)
			if strings.Contains(s, "100.100.100.100") || strings.Contains(s, "fd7a:115c:a1e0::53") {
				for _, l := range strings.Split(s, "\n") {
					f := strings.Fields(l)
					if len(f) >= 2 && (f[0] == "search" || f[0] == "domain") {
						for _, tok := range f[1:] {
							clean := tailnet.NormalizeHost(tok)
							if clean == "ts.net" || strings.HasSuffix(clean, ".ts.net") {
								return clean
							}
						}
					}
				}
			}
		}
	}

	if resolverDir != "" {
		if entries, err := os.ReadDir(resolverDir); err == nil {
			for _, entry := range entries {
				if entry.IsDir() {
					continue
				}
				cleanName := tailnet.NormalizeHost(entry.Name())
				if cleanName != "ts.net" && !strings.HasSuffix(cleanName, ".ts.net") {
					continue
				}
				data, err := os.ReadFile(filepath.Join(resolverDir, entry.Name()))
				if err != nil {
					continue
				}
				content := string(data)
				if strings.Contains(content, "100.100.100.100") || strings.Contains(content, "fd7a:115c:a1e0::53") || strings.Contains(content, "tailscaled") {
					return cleanName
				}
			}
		}
	}

	return ""
}

func tailnetHostStateSig(st tailnet.Status, hostIface ...string) string {
	// Embedded Tailscale runtime state (Starting/Running, MagicDNSSuffix, Peers) originates
	// from inside the running sing-box engine itself and must never trigger a gateway restart.
	if st.ActiveMode == tailnet.ModeEmbedded {
		return string(tailnet.ModeEmbedded)
	}
	if st.ActiveMode == tailnet.ModeOff {
		return string(tailnet.ModeOff)
	}
	var b strings.Builder
	b.WriteString(string(st.ActiveMode))
	b.WriteByte('|')
	b.WriteString(st.BackendState)
	b.WriteByte('|')
	b.WriteString(tailnet.NormalizeHost(st.MagicDNSSuffix))
	b.WriteByte('|')
	routes := append([]string(nil), st.SubnetRoutes...)
	sort.Strings(routes)
	b.WriteString(strings.Join(routes, ","))
	b.WriteByte('|')
	records := tailnet.HostRecordsFromStatus(&st)
	if len(records) > 0 {
		keys := make([]string, 0, len(records))
		for k := range records {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			b.WriteString(k)
			b.WriteByte('=')
			b.WriteString(strings.Join(records[k], ","))
			b.WriteByte(';')
		}
	}
	if st.ActiveMode == tailnet.ModeHost && st.BackendState == "Running" && len(hostIface) > 0 {
		if iface := strings.TrimSpace(hostIface[0]); iface != "" {
			b.WriteString("|if=")
			b.WriteString(iface)
		}
	}
	return b.String()
}

func (a *app) currentTailnetStateSig() string {
	if a.tailnetMgr == nil {
		return ""
	}
	st := a.tailnetMgr.Status()
	var hostIface string
	if st.ActiveMode == tailnet.ModeHost && st.BackendState == "Running" {
		hostIface = a.tailnetMgr.GetHostInterface()
	}
	return tailnetHostStateSig(st, hostIface)
}

func (a *app) scheduleTailnetGatewaySync() {
	select {
	case <-a.quitCh:
		return
	default:
	}
	a.tailnetSyncMu.Lock()
	if a.tailnetSyncTimer != nil {
		a.tailnetSyncTimer.Stop()
	}
	a.tailnetSyncTimer = time.AfterFunc(80*time.Millisecond, func() {
		select {
		case <-a.quitCh:
			return
		default:
		}
		if a.tailnetMgr != nil {
			cfg := a.tailnetMgr.GetConfig()
			if cfg.Enabled && (cfg.Mode == tailnet.ModeOff || cfg.Mode == tailnet.ModeEmbedded) {
				return
			}
		}
		if snap := a.getGatewaySnapshot(); snap.Initialized && (snap.TailnetMode == string(tailnet.ModeOff) || snap.TailnetMode == string(tailnet.ModeEmbedded)) {
			return
		}
		if !a.isGatewayEnabled() || !a.isGatewayActiveOrStarting() {
			return
		}
		a.dispatchUI(func() {
			a.refreshGatewaySnapshot()
			a.scheduleGatewaySync()
		})
	})
	a.tailnetSyncMu.Unlock()
}

func (a *app) enqueueSysproxyOp(op func()) bool {
	a.sysproxyMu.Lock()
	if a.sysproxyClosed {
		a.sysproxyMu.Unlock()
		return false
	}
	if a.sysproxySignal == nil {
		a.sysproxySignal = make(chan struct{}, 1)
		sig := a.sysproxySignal
		go a.runSysproxyWorker(sig)
	}
	a.sysproxyOps = append(a.sysproxyOps, op)
	sig := a.sysproxySignal
	a.sysproxyMu.Unlock()
	select {
	case sig <- struct{}{}:
	default:
	}
	return true
}

func (a *app) runSysproxyWorker(sig chan struct{}) {
	for {
		a.sysproxyMu.Lock()
		if len(a.sysproxyOps) == 0 {
			if a.sysproxyClosed {
				a.sysproxyMu.Unlock()
				return
			}
			a.sysproxyMu.Unlock()
			<-sig
			continue
		}
		op := a.sysproxyOps[0]
		a.sysproxyOps[0] = nil
		a.sysproxyOps = a.sysproxyOps[1:]
		if len(a.sysproxyOps) == 0 {
			a.sysproxyOps = nil
		}
		a.sysproxyMu.Unlock()
		op()
	}
}

func (a *app) hasSysproxyWorker() bool {
	a.sysproxyMu.Lock()
	started := a.sysproxySignal != nil
	a.sysproxyMu.Unlock()
	return started
}

func (a *app) closeSysproxyWorker() {
	a.sysproxyMu.Lock()
	if a.sysproxyClosed {
		a.sysproxyMu.Unlock()
		return
	}
	a.sysproxyClosed = true
	sig := a.sysproxySignal
	a.sysproxyMu.Unlock()
	if sig != nil {
		select {
		case sig <- struct{}{}:
		default:
		}
	}
}

// runSysproxyOp queues a system-proxy change on a single worker. Each
// networksetup call takes tens to hundreds of ms and a switch makes many of
// them, so doing it inline froze the UI for 2-3s; the queue keeps rapid clicks ordered.
func (a *app) runSysproxyOp(op func()) {
	if op == nil {
		return
	}
	a.enqueueSysproxyOp(op)
}

// runSysproxyOpSync queues op on the sysproxy worker and waits for it (and all
// earlier queued ops) to finish.
func (a *app) runSysproxyOpSync(op func()) {
	done := make(chan struct{})
	enqueued := a.enqueueSysproxyOp(func() {
		defer close(done)
		if op != nil {
			op()
		}
	})
	if !enqueued {
		if op != nil {
			op()
		}
		return
	}
	<-done
}

// releaseTunDevice stops the running gateway before closing the TUN device.
// Regression: closing the fd while the engine still owned it made sing-tun
// fail with "UTUN_OPT_MAX_PENDING_PACKETS: invalid argument" when leaving TUN mode.
func (a *app) releaseTunDevice() {
	a.gatewayLifecycleMu.Lock()
	oldGw := a.detachGatewayLocked()
	if oldGw != nil {
		_ = oldGw.Stop()
	}
	a.closeTun()
	a.gatewayLifecycleMu.Unlock()
}

// startGatewayWithFallback starts the gateway and, if TUN mode fails (e.g. TUN helper
// timeout or permission denial), cleans up the TUN device, falls back to "port" mode,
// saves state, and restarts the gateway in port mode.
func (a *app) startGatewayWithFallback() error {
	a.gatewayLifecycleMu.Lock()
	a.refreshGatewaySnapshot()
	needSave, toastMsg, err := a.startGatewayWithFallbackLocked()
	a.gatewayLifecycleMu.Unlock()
	if toastMsg != "" {
		a.toast(toastMsg)
	}
	if needSave {
		a.setTrafficModeState("port")
		a.commitGateway()
	}
	return err
}

// startGatewayWithFallbackAsync starts the gateway from a background goroutine
// (such as boot or PreStartChecker), dispatching TUN fallback state/signal
// mutations and toasts onto the UI thread instead of writing signals off-thread.
func (a *app) startGatewayWithFallbackAsync() error {
	a.gatewayLifecycleMu.Lock()
	if !a.getGatewaySnapshot().Initialized {
		a.refreshGatewaySnapshot()
	}
	needSave, toastMsg, err := a.startGatewayWithFallbackLocked()
	a.gatewayLifecycleMu.Unlock()
	if needSave || toastMsg != "" {
		a.dispatchUI(func() {
			if toastMsg != "" {
				a.toast(toastMsg)
			}
			if needSave {
				a.setTrafficModeState("port")
				a.commitGateway()
			}
		})
	}
	return err
}

func (a *app) startGatewayWithFallbackLocked() (bool, string, error) {
	err := a.startGatewayLocked()
	if err == nil {
		return false, "", nil
	}
	if a.getTrafficMode() == "tun" {
		_ = os.WriteFile(filepath.Join(a.userDataDir(), "last_tun_error.txt"), []byte(err.Error()), 0644)
		a.appendSystemLog("WARN", "TUN mode failed (%v); falling back to port mode", err)
		a.detachGatewayLocked()
		a.closeTun()
		a.setSnapshotTrafficModeLocked("port")
		fallbackErr := a.startGatewayLocked()
		toastMsg := "TUN Mode error: " + err.Error()
		if fallbackErr != nil {
			return true, toastMsg, fmt.Errorf("tun start error: %w (port fallback error: %v)", err, fallbackErr)
		}
		return true, toastMsg, err
	}
	return false, "", err
}

func (a *app) appendGatewayLog(level, msg string) {
	if a.gatewayLogs == nil {
		return
	}
	ts := time.Now().Format("15:04:05")
	a.gatewayLogs.AppendLine(fmt.Sprintf("[%s] [%s] [sing-box] %s", ts, strings.ToUpper(strings.TrimSpace(level)), msg))
}

func (a *app) appendSystemLog(level, format string, args ...any) {
	if a.gatewayLogs == nil {
		return
	}
	ts := time.Now().Format("15:04:05")
	msg := fmt.Sprintf(format, args...)
	a.gatewayLogs.AppendLine(fmt.Sprintf("[%s] [%s] [system] %s", ts, strings.ToUpper(strings.TrimSpace(level)), msg))
}

func (a *app) setLogLevel(level string) {
	norm := normalizeLogLevel(level)
	prevSnap := normalizeLogLevel(a.snapshotState().LogLevel)
	curSig := ""
	if a.logs != nil && a.logs.engineLevel != nil {
		curSig = normalizeLogLevel(a.logs.engineLevel.Peek())
		a.logs.engineLevel.Set(norm)
	}
	if prevSnap == norm && curSig == norm {
		return
	}
	if gw := a.getGateway(); gw != nil {
		gw.SetLogLevel(norm)
	}
	if a.mgr != nil {
		a.mgr.SetLogLevel(norm)
	}
	a.refreshGatewaySnapshot()
	a.commitUIPref()
	a.appendSystemLog("INFO", "Engine log level changed to %s", strings.ToUpper(norm))
}

func (a *app) setTrafficMode(mode string) error {
	a.appendSystemLog("INFO", "Switching traffic takeover mode to %s", mode)
	switch mode {
	case "port":
		a.setTrafficModeState("port")
		if sp := a.sysproxy; sp != nil {
			a.runSysproxyOp(func() { _ = sp.Unset() })
		}
		if a.hasActiveTun() {
			restart := a.getGateway() != nil
			a.releaseTunDevice()
			if restart || a.gatewayEnabled() {
				_ = a.startGateway()
			}
		} else if a.getGateway() == nil && a.gatewayEnabled() {
			_ = a.startGateway()
		}
		a.commitGateway()
		return nil
	case "sysproxy":
		a.setTrafficModeState("sysproxy")
		if a.hasActiveTun() {
			a.releaseTunDevice()
			if err := a.startGateway(); err != nil {
				return err
			}
		} else if a.getGateway() == nil {
			if err := a.startGateway(); err != nil {
				return err
			}
		}
		if sp := a.sysproxy; sp != nil {
			if gw := a.getGateway(); gw != nil {
				addr, bypass := gw.LocalProxyAddr(), a.systemProxyBypass()
				a.runSysproxyOp(func() { _ = sp.Set(addr, bypass) })
			}
		}
		a.commitGateway()
		return nil
	case "tun":
		alreadyTun := a.hasActiveTun() && a.getGateway() != nil && a.getTrafficMode() == "tun"
		a.setTrafficModeState("tun")
		if sp := a.sysproxy; sp != nil {
			a.runSysproxyOp(func() { _ = sp.Unset() })
		}
		if !alreadyTun {
			if err := a.startGatewayWithFallback(); err != nil {
				return err
			}
		}
		a.commitGateway()
		return nil
	default:
		return fmt.Errorf("unsupported traffic mode: %s", mode)
	}
}

// engineTrafficMode collapses "port" and "sysproxy": the sing-box config is
// identical for both (only TUN adds an inbound), so switching between them must
// not restart the engine. Regression: saveState -> syncRouter saw a changed
// signature and rebuilt the gateway, so port -> sysproxy took 2s+.
func engineTrafficMode(mode string) string {
	if mode == "tun" {
		return "tun"
	}
	return "port"
}

func (a *app) gatewayConfigSignature() string {
	var allocPorts map[string]int
	if a.mgr != nil {
		allocPorts = a.mgr.AllocatedPorts()
	}
	st := a.exportPersistedState()
	a.gatewayMu.Lock()
	snap := a.composeGatewaySnapshotLocked(&st)
	a.gatewayMu.Unlock()
	snap.Initialized = true
	snap.GeoSiteDB = a.cachedSiteDB
	snap.GeoIPDB = a.cachedIPDB
	snap.GeoTag = a.localGeodataVersion
	snap.BootstrapDomains = a.collectBootstrapDomainsFor(&st)
	snap.TailnetStateSig = a.currentTailnetStateSig()
	return a.gatewayConfigSignatureForSnapshot(snap, allocPorts)
}

// effectiveSidecarPort returns the loopback port sing-box actually dials for a sidecar
// outbound (matching boxengine.resolveSidecarPort). Fixed-port sidecars resolve to their
// configured listen port regardless of running state, so starting or stopping them does
// not alter the sing-box config and must not restart the gateway.
func effectiveSidecarPort(svc config.Service, allocPorts map[string]int) int {
	if svc.EffectiveKind() == config.KindExternalProxy || svc.EffectiveEngine() != config.EngineSidecar {
		return 0
	}
	if allocPorts != nil && allocPorts[svc.ID] > 0 {
		return allocPorts[svc.ID]
	}
	if listen := svc.PrimaryListen(); listen != "" {
		if ep, err := config.ParseListenURI(listen); err == nil && ep.Port > 0 {
			return ep.Port
		}
	}
	return 0
}

func extractSidecarTunHosts(svc config.Service) []string {
	seen := make(map[string]bool)
	var hosts []string
	add := func(raw string) {
		raw = strings.TrimSpace(raw)
		raw = strings.TrimPrefix(raw, "[")
		raw = strings.TrimSuffix(raw, "]")
		if raw == "" {
			return
		}
		lower := strings.ToLower(raw)
		if !seen[lower] {
			seen[lower] = true
			hosts = append(hosts, lower)
		}
	}
	if svc.Server != "" {
		add(svc.Server)
	}
	for _, proxyURI := range svc.Proxies {
		if u, err := url.Parse(proxyURI); err == nil && u.Hostname() != "" {
			add(u.Hostname())
		}
	}
	sort.Strings(hosts)
	return hosts
}

func (a *app) gatewayConfigSignatureForSnapshot(snap gatewayConfigSnapshot, allocPorts map[string]int) string {
	type warpConfigSig struct {
		HasConfig      bool
		Transport      config.WarpTransport
		MasquePreferH2 string
		Endpoint       string
		PrivateKey     string
		AddressIPv4    string
		AddressIPv6    string
		Reserved       []uint8
		PeerPubKey     string
		MTU            int
	}
	type svcSig struct {
		ID                   string
		Engine               config.ExecutionEngine
		Kind                 config.NodeKind
		Protocol             config.Protocol
		IsTCPOnly            bool
		Server               string
		ServerPort           int
		UUID                 string
		Password             string
		Security             string
		SNI                  string
		ALPN                 []string
		Fingerprint          string
		PublicKey            string
		ShortID              string
		SpiderX              string
		Flow                 string
		Network              string
		Path                 string
		Host                 string
		ServiceName          string
		Method               string
		Plugin               string
		PluginOpts           string
		CongestionController string
		UpMbps               int
		DownMbps             int
		UDPRelayMode         string
		ZeroRTTHandshake     bool
		ExtraJSON            string
		Proxies              []string
		ExternalURI          string
		SidecarHosts         []string
		EffectiveSidecarPort int
		EnableWARP           bool
		SplitWarpNode        bool
		DetourServiceID      string
		WARPConfig           warpConfigSig
	}
	type ruleSig struct {
		ID            string
		DomainSuffix  []string
		DomainKeyword []string
		DomainFull    []string
		IPCidr        []string
		GeoSite       []string
		GeoIP         []string
		Action        routing.RouteAction
	}
	type warpAccountTransportSig struct {
		WGPrivateKey     string
		WGPeerPublicKey  string
		Reserved         []uint8
		IPv4             string
		IPv6             string
		MASQUEPrivateKey string
		MASQUECertPEM    string
		MASQUEIPv4       string
		MASQUEIPv6       string
		MASQUEEnrolled   bool
	}
	type tunnelSig struct {
		Active        bool
		Token         string
		Protocol      string
		PostQuantum   bool
		HAConnections int
	}
	type cloudflareSig struct {
		Tunnel         tunnelSig
		DirectMode     warp.Mode
		ChainedMode    warp.Mode
		MasquePreferH2 bool
		CleanIP        string
		CleanPort      int
		TunCleanIP     string
		Account        warpAccountTransportSig
	}
	type tailnetSig struct {
		Enabled           bool
		Mode              string
		StateSig          string
		ExposeMixed       bool
		AcceptRoutes      bool
		ExitNode          string
		AdvertiseExitNode bool
		AdvertiseRoutes   []string
	}

	effTrafficMode := engineTrafficMode(snap.TrafficMode)
	isTunMode := effTrafficMode == "tun"

	poolTagSeen := make(map[string]bool)
	var poolTags []string
	addPoolTag := func(raw string) {
		t := strings.TrimSpace(raw)
		if t == "" || poolTagSeen[t] {
			return
		}
		poolTagSeen[t] = true
		poolTags = append(poolTags, t)
	}

	var hasDirectWarp, hasChainedWarp bool
	svcs := make([]svcSig, len(snap.Services))
	for i, s := range snap.Services {
		for _, t := range s.Tags {
			addPoolTag(t)
		}
		usesWarp := s.EffectiveProtocol() == config.ProtoWARP || s.EnableWARP
		if s.EffectiveProtocol() == config.ProtoWARP && !s.IsCompanionWarp() {
			hasDirectWarp = true
		}
		if s.IsCompanionWarp() || s.HasInlineWARP() || (s.EnableWARP && s.EffectiveProtocol() != config.ProtoWARP) {
			hasChainedWarp = true
		}
		var wcSig warpConfigSig
		if usesWarp && s.WARPConfig != nil {
			preferH2 := "inherit"
			if s.WARPConfig.MasquePreferH2 != nil {
				preferH2 = strconv.FormatBool(*s.WARPConfig.MasquePreferH2)
			}
			wcSig = warpConfigSig{
				HasConfig:      true,
				Transport:      s.WARPConfig.Transport,
				MasquePreferH2: preferH2,
				Endpoint:       s.WARPConfig.Endpoint,
				PrivateKey:     s.WARPConfig.PrivateKey,
				AddressIPv4:    s.WARPConfig.AddressIPv4,
				AddressIPv6:    s.WARPConfig.AddressIPv6,
				Reserved:       s.WARPConfig.Reserved,
				PeerPubKey:     s.WARPConfig.PeerPubKey,
				MTU:            s.WARPConfig.MTU,
			}
		}
		isSidecar := s.EffectiveKind() != config.KindExternalProxy && s.EffectiveEngine() == config.EngineSidecar
		if isSidecar {
			var sidecarHosts []string
			if isTunMode {
				sidecarHosts = extractSidecarTunHosts(s)
			}
			svcs[i] = svcSig{
				ID:                   s.ID,
				Engine:               s.EffectiveEngine(),
				Kind:                 s.EffectiveKind(),
				Protocol:             s.EffectiveProtocol(),
				IsTCPOnly:            s.IsTCPOnlyProxy(),
				SidecarHosts:         sidecarHosts,
				EffectiveSidecarPort: effectiveSidecarPort(s, allocPorts),
				EnableWARP:           s.EnableWARP,
				SplitWarpNode:        s.SplitWarpNode,
				DetourServiceID:      s.DetourServiceID,
				WARPConfig:           wcSig,
			}
			continue
		}
		svcs[i] = svcSig{
			ID:                   s.ID,
			Engine:               s.EffectiveEngine(),
			Kind:                 s.EffectiveKind(),
			Protocol:             s.EffectiveProtocol(),
			IsTCPOnly:            s.IsTCPOnlyProxy(),
			Server:               s.Server,
			ServerPort:           s.ServerPort,
			UUID:                 s.UUID,
			Password:             s.Password,
			Security:             s.Security,
			SNI:                  s.SNI,
			ALPN:                 s.ALPN,
			Fingerprint:          s.Fingerprint,
			PublicKey:            s.PublicKey,
			ShortID:              s.ShortID,
			SpiderX:              s.SpiderX,
			Flow:                 s.Flow,
			Network:              s.Network,
			Path:                 s.Path,
			Host:                 s.Host,
			ServiceName:          s.ServiceName,
			Method:               s.Method,
			Plugin:               s.Plugin,
			PluginOpts:           s.PluginOpts,
			CongestionController: s.CongestionController,
			UpMbps:               s.UpMbps,
			DownMbps:             s.DownMbps,
			UDPRelayMode:         s.UDPRelayMode,
			ZeroRTTHandshake:     s.ZeroRTTHandshake,
			ExtraJSON:            s.ExtraJSON,
			Proxies:              s.Proxies,
			ExternalURI:          s.ExternalURI,
			EffectiveSidecarPort: effectiveSidecarPort(s, allocPorts),
			EnableWARP:           s.EnableWARP,
			SplitWarpNode:        s.SplitWarpNode,
			DetourServiceID:      s.DetourServiceID,
			WARPConfig:           wcSig,
		}
	}
	// Node display/list order does not affect sing-box static config (outbounds are keyed by tag,
	// and live candidate ordering is hot-updated via Engine.UpdateNodes), so sort by ID to avoid
	// unnecessary gateway restarts on drag-reorder / pin / move actions.
	sort.Slice(svcs, func(i, j int) bool {
		return svcs[i].ID < svcs[j].ID
	})
	sort.Strings(poolTags)

	hasBlocker := a != nil && a.blocker != nil
	prioritizedRules := routing.PrioritizedRules(snap.Rules)
	var activeRules []ruleSig
	var hasRuleSite, hasRuleIP bool
	for _, r := range prioritizedRules {
		if !r.Enabled {
			continue
		}
		var effGeoSite []string
		for _, gs := range r.GeoSite {
			cleanGS := strings.ToLower(strings.TrimSpace(gs))
			if cleanGS == "" {
				continue
			}
			if hasBlocker && cleanGS == "category-ads-all" {
				continue
			}
			effGeoSite = append(effGeoSite, cleanGS)
		}
		var effGeoIP []string
		for _, gi := range r.GeoIP {
			if cleanGI := strings.ToLower(strings.TrimSpace(gi)); cleanGI != "" {
				effGeoIP = append(effGeoIP, cleanGI)
			}
		}
		if len(r.DomainFull) == 0 && len(r.DomainSuffix) == 0 && len(r.DomainKeyword) == 0 &&
			len(r.IPCidr) == 0 && len(effGeoSite) == 0 && len(effGeoIP) == 0 {
			continue
		}
		if len(effGeoSite) > 0 {
			hasRuleSite = true
		}
		if len(effGeoIP) > 0 {
			hasRuleIP = true
		}
		activeRules = append(activeRules, ruleSig{
			ID:            r.ID,
			DomainSuffix:  r.DomainSuffix,
			DomainKeyword: r.DomainKeyword,
			DomainFull:    r.DomainFull,
			IPCidr:        r.IPCidr,
			GeoSite:       effGeoSite,
			GeoIP:         effGeoIP,
			Action:        r.Action,
		})
	}

	effHasSiteDB := hasRuleSite && snap.GeoSiteDB != nil
	effHasIPDB := hasRuleIP && snap.GeoIPDB != nil
	effGeoTag := ""
	if effHasSiteDB || effHasIPDB {
		effGeoTag = snap.GeoTag
	}

	var cfSig cloudflareSig
	if snap.Cloudflare.Tunnel.Enabled {
		if tok := strings.TrimSpace(snap.Cloudflare.Tunnel.Token); tok != "" {
			proto := strings.ToLower(strings.TrimSpace(snap.Cloudflare.Tunnel.Protocol))
			if proto == "" {
				proto = "auto"
			}
			cfSig.Tunnel = tunnelSig{
				Active:        true,
				Token:         tok,
				Protocol:      proto,
				PostQuantum:   snap.Cloudflare.Tunnel.PostQuantum,
				HAConnections: snap.Cloudflare.Tunnel.HAConnections,
			}
		}
	}
	if isTunMode {
		cfSig.TunCleanIP = strings.TrimSpace(snap.Cloudflare.CleanIP)
	}
	if hasDirectWarp {
		cfSig.DirectMode = snap.Cloudflare.EffectiveDirectMode()
		cfSig.CleanIP = strings.TrimSpace(snap.Cloudflare.CleanIP)
		cfSig.CleanPort = snap.Cloudflare.CleanPort
	}
	if hasChainedWarp {
		cfSig.ChainedMode = snap.Cloudflare.EffectiveChainedMode()
	}
	if hasDirectWarp || hasChainedWarp {
		cfSig.MasquePreferH2 = snap.Cloudflare.MasquePreferH2
		cfSig.Account = warpAccountTransportSig{
			WGPrivateKey:     snap.Cloudflare.Account.WGPrivateKey,
			WGPeerPublicKey:  snap.Cloudflare.Account.WGPeerPublicKey,
			Reserved:         snap.Cloudflare.Account.Reserved,
			IPv4:             snap.Cloudflare.Account.IPv4,
			IPv6:             snap.Cloudflare.Account.IPv6,
			MASQUEPrivateKey: snap.Cloudflare.Account.MASQUEPrivateKey,
			MASQUECertPEM:    snap.Cloudflare.Account.MASQUECertPEM,
			MASQUEIPv4:       snap.Cloudflare.Account.MASQUEIPv4,
			MASQUEIPv6:       snap.Cloudflare.Account.MASQUEIPv6,
			MASQUEEnrolled:   snap.Cloudflare.Account.MASQUEEnrolled,
		}
	}

	tnSig := tailnetSig{
		Enabled:     snap.TailnetEnabled,
		Mode:        snap.TailnetMode,
		StateSig:    snap.TailnetStateSig,
		ExposeMixed: snap.TailnetConfig.ExposeMixedPort && !snap.GatewayAllowLAN,
	}
	if snap.TailnetMode == string(tailnet.ModeEmbedded) || snap.TailnetStateSig == string(tailnet.ModeEmbedded) {
		advRoutes := append([]string(nil), snap.TailnetConfig.AdvertiseRoutes...)
		sort.Strings(advRoutes)
		// AuthKey / ControlURL / Hostname are edited keystroke-by-keystroke in the Advanced card
		// and intentionally applied via the explicit "Apply & Reconnect" button rather than restarting
		// the gateway on every character typed.
		tnSig.AcceptRoutes = snap.TailnetConfig.AcceptRoutes
		tnSig.ExitNode = snap.TailnetConfig.ExitNode
		tnSig.AdvertiseExitNode = snap.TailnetConfig.AdvertiseExitNode
		tnSig.AdvertiseRoutes = advRoutes
	}

	bootstrapDomains := append([]string(nil), snap.BootstrapDomains...)
	sort.Strings(bootstrapDomains)
	sigObj := struct {
		Port               int
		AllowLAN           bool
		TrafficMode        string
		Svcs               []svcSig
		PoolTags           []string
		Rules              []ruleSig
		Final              routing.RouteAction
		HasSiteDB          bool
		HasIPDB            bool
		GeoTag             string
		BootstrapDomains   []string
		Bootstrap          string
		Domestic           string
		Remote             string
		PreferIPv4         bool
		DNSStrategy        string
		DirectDNSStrategy  string
		ProxyDNSStrategy   string
		DNSOptimisticCache bool
		Tailnet            tailnetSig
		Cloudflare         cloudflareSig
	}{
		Port:               snap.GatewayPort,
		AllowLAN:           snap.GatewayAllowLAN,
		TrafficMode:        effTrafficMode,
		Svcs:               svcs,
		PoolTags:           poolTags,
		Rules:              activeRules,
		Final:              snap.Final,
		HasSiteDB:          effHasSiteDB,
		HasIPDB:            effHasIPDB,
		GeoTag:             effGeoTag,
		BootstrapDomains:   bootstrapDomains,
		Bootstrap:          snap.BootstrapDNS,
		Domestic:           snap.DomesticDNS,
		Remote:             snap.RemoteDNS,
		PreferIPv4:         snap.PreferIPv4,
		DNSStrategy:        snap.DNSStrategy,
		DirectDNSStrategy:  snap.DirectDNSStrategy,
		ProxyDNSStrategy:   snap.ProxyDNSStrategy,
		DNSOptimisticCache: snap.DNSOptimisticCache,
		Tailnet:            tnSig,
		Cloudflare:         cfSig,
	}
	return fmt.Sprintf("%#v", sigObj)
}

func (a *app) scheduleGatewaySync() {
	select {
	case <-a.quitCh:
		return
	default:
	}
	a.gatewaySyncMu.Lock()
	a.gatewaySyncPending = true
	if a.gatewaySyncRunning {
		a.gatewaySyncMu.Unlock()
		return
	}
	a.gatewaySyncRunning = true
	a.gatewaySyncMu.Unlock()
	go a.runGatewaySyncLoop()
}

func (a *app) runGatewaySyncLoop() {
	defer func() {
		a.gatewaySyncMu.Lock()
		a.gatewaySyncRunning = false
		a.gatewaySyncMu.Unlock()
	}()
	for {
		a.gatewaySyncMu.Lock()
		if !a.gatewaySyncPending {
			a.gatewaySyncRunning = false
			a.gatewaySyncMu.Unlock()
			return
		}
		a.gatewaySyncPending = false
		a.gatewaySyncMu.Unlock()

		select {
		case <-a.quitCh:
			return
		default:
		}
		a.syncGatewayAfterConfigChange()
	}
}

func (a *app) syncGatewayAfterConfigChange() {
	a.gatewayLifecycleMu.Lock()
	defer a.gatewayLifecycleMu.Unlock()

	gw := a.getGateway()
	if gw == nil {
		return
	}
	var allocPorts map[string]int
	var activeIDs map[string]bool
	if a.mgr != nil {
		allocPorts = a.mgr.AllocatedPorts()
		activeIDs = a.mgr.RunningServiceIDs()
	}
	st := a.snapshotState()
	a.gatewayMu.Lock()
	snap := a.composeGatewaySnapshotLocked(st)
	lastSig := a.lastGatewaySig
	a.gatewayMu.Unlock()

	needsRestart := !snap.GatewayEnabled || a.gatewayConfigSignatureForSnapshot(snap, allocPorts) != lastSig
	if !needsRestart {
		gw.UpdateNodes(cloneServices(snap.Services), allocPorts, activeIDs)
		gw.UpdateRuleNames(cloneRoutingRules(snap.Rules))
		return
	}
	needSave, toastMsg, err := a.startGatewayWithFallbackLocked()
	if snap.TailnetMode == string(tailnet.ModeEmbedded) && a.tailnetMgr != nil {
		if err != nil && a.getGateway() == nil {
			a.tailnetMgr.SetError(err.Error())
		} else if a.getGateway() != nil {
			a.tailnetMgr.SetError("")
		}
	}
	a.dispatchUI(func() {
		if toastMsg != "" {
			a.toast(toastMsg)
		}
		if needSave {
			a.setTrafficModeState("port")
			a.commitGateway()
		}
		bumpRev(a.sig.gatewayStatusRev)
	})
}

func (a *app) syncRouter() {
	a.router = routing.NewRouter(a.routingRulesSnapshot(), a.routingFinal())
	a.loadGeoDataIfPresent()
	a.refreshGatewaySnapshot()

	st := a.snapshotState()
	a.gatewayMu.Lock()
	gw := a.gateway
	starting := a.gatewayStarting || a.startingGateway != nil
	snap := a.composeGatewaySnapshotLocked(st)
	lastSig := a.lastGatewaySig
	a.gatewayMu.Unlock()

	if gw == nil && !starting {
		return
	}
	var allocPorts map[string]int
	var activeIDs map[string]bool
	if a.mgr != nil {
		allocPorts = a.mgr.AllocatedPorts()
		activeIDs = a.mgr.RunningServiceIDs()
	}
	needsRestart := !snap.GatewayEnabled || a.gatewayConfigSignatureForSnapshot(snap, allocPorts) != lastSig
	if gw != nil && !needsRestart {
		gw.UpdateNodes(cloneServices(snap.Services), allocPorts, activeIDs)
		gw.UpdateRuleNames(cloneRoutingRules(snap.Rules))
	}
	if needsRestart || starting {
		a.scheduleGatewaySync()
	}
}

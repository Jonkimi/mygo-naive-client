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
	"naive-client/internal/tunhelper"
	"naive-client/internal/warp"
)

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
	TailnetStateSig    string
	Cloudflare         warp.Config
	SystemProxyBypass  []string
}

func cloneGatewayConfigSnapshot(snap gatewayConfigSnapshot) gatewayConfigSnapshot {
	cp := snap
	cp.Services = cloneServices(snap.Services)
	cp.Rules = cloneRoutingRules(snap.Rules)
	cp.Final = cloneRouteAction(snap.Final)
	cp.BootstrapDomains = append([]string(nil), snap.BootstrapDomains...)
	cp.Cloudflare.Account = snap.Cloudflare.Account.Clone()
	cp.SystemProxyBypass = append([]string(nil), snap.SystemProxyBypass...)
	return cp
}

func (a *app) buildGatewaySnapshotFromUI() gatewayConfigSnapshot {
	a.gatewayMu.Lock()
	cf := a.state.Cloudflare
	cf.Account = a.state.Cloudflare.Account.Clone()
	a.gatewayMu.Unlock()
	return gatewayConfigSnapshot{
		Initialized:        true,
		GatewayEnabled:     a.state.GatewayEnabled,
		GatewayPort:        a.state.GatewayPort,
		GatewayAllowLAN:    a.state.GatewayAllowLAN,
		TrafficMode:        a.state.TrafficMode,
		Services:           cloneServices(a.state.Services),
		Rules:              cloneRoutingRules(a.state.RoutingRules),
		Final:              cloneRouteAction(a.state.RoutingFinal),
		GeoSiteDB:          a.cachedSiteDB,
		GeoIPDB:            a.cachedIPDB,
		GeoTag:             a.localGeodataVersion,
		BootstrapDomains:   a.collectBootstrapDomains(),
		BootstrapDNS:       a.state.BootstrapDNS,
		DomesticDNS:        a.effectiveDomesticDNS(),
		RemoteDNS:          a.effectiveRemoteDNS(),
		PreferIPv4:         a.state.PreferIPv4,
		DNSStrategy:        normalizeDNSStrategy(a.state.DNSStrategy, a.state.PreferIPv4),
		DirectDNSStrategy:  normalizeOptionalDNSStrategy(a.state.DirectDNSStrategy),
		ProxyDNSStrategy:   normalizeOptionalDNSStrategy(a.state.ProxyDNSStrategy),
		DNSOptimisticCache: a.state.DNSOptimisticCache,
		LogLevel:           a.state.LogLevel,
		TailnetEnabled:     a.state.TailnetEnabled,
		TailnetMode:        a.state.TailnetMode,
		TailnetStateSig:    a.currentTailnetStateSig(),
		Cloudflare:         cf,
		SystemProxyBypass:  append([]string(nil), a.state.SystemProxyBypass...),
	}
}

func (a *app) syncTrafficLaneNames() {
	if a.traffic == nil {
		return
	}
	for _, r := range a.state.RoutingRules {
		if r.ID != "" && r.Name != "" {
			a.traffic.SetLaneName(r.ID, r.Name)
		}
	}
}

func (a *app) refreshGatewaySnapshot() {
	a.syncTrafficLaneNames()
	snap := a.buildGatewaySnapshotFromUI()
	a.gatewayMu.Lock()
	a.gwSnap = snap
	a.gatewayMu.Unlock()
}

func (a *app) refreshServicesSnapshot() {
	services := cloneServices(a.state.Services)
	a.gatewayMu.Lock()
	if !a.gwSnap.Initialized {
		a.gatewayMu.Unlock()
		a.refreshGatewaySnapshot()
		return
	}
	a.gwSnap.Services = services
	a.gatewayMu.Unlock()
}

func (a *app) snapshotServices() []config.Service {
	a.gatewayMu.Lock()
	svcs := cloneServices(a.gwSnap.Services)
	initialized := a.gwSnap.Initialized
	a.gatewayMu.Unlock()
	if !initialized {
		return cloneServices(a.state.Services)
	}
	return svcs
}

func (a *app) getGatewaySnapshot() gatewayConfigSnapshot {
	a.gatewayMu.Lock()
	defer a.gatewayMu.Unlock()
	return cloneGatewayConfigSnapshot(a.gwSnap)
}

func (a *app) isGatewayEnabled() bool {
	a.gatewayMu.Lock()
	if a.gwSnap.Initialized {
		enabled := a.gwSnap.GatewayEnabled
		a.gatewayMu.Unlock()
		return enabled
	}
	a.gatewayMu.Unlock()
	return a.state.GatewayEnabled
}

func (a *app) getCloudflareAccount() warp.Account {
	a.gatewayMu.Lock()
	acc := a.state.Cloudflare.Account.Clone()
	a.gatewayMu.Unlock()
	return acc
}

func (a *app) requestTunDevice(forceIPv6Route bool) (*tunhelper.ReceivedDevice, error) {
	if a.mockTunDevice != nil {
		return a.mockTunDevice()
	}
	exe, err := os.Executable()
	if err != nil {
		return nil, fmt.Errorf("resolve current executable: %w", err)
	}
	if realPath, err := filepath.EvalSymlinks(exe); err == nil {
		exe = realPath
	}
	client := tunhelper.NewClient()
	client.ForceIPv6Route = forceIPv6Route
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	excludeIPs := a.collectNodeServerIPs()
	return client.RequestDevice(ctx, exe, excludeIPs...)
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

	for _, svc := range a.state.Services {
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
	for _, b := range parseDNSList(a.state.BootstrapDNS, effectiveDefaultDNSList(boxengine.DefaultBootstrapDNS, boxengine.DefaultBootstrapDNSV6)) {
		if host, _, err := net.SplitHostPort(b); err == nil {
			b = host
		}
		addHost(b)
	}
	for _, d := range parseDNSList(a.effectiveDomesticDNS(), effectiveDefaultDNSList(boxengine.DefaultDomesticDoH, boxengine.DefaultDomesticDoHV6)) {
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
	if a.state.Cloudflare.CleanIP != "" {
		addHost(a.state.Cloudflare.CleanIP)
	}
	for _, svc := range a.state.Services {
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

func (a *app) resolveNodeHostIPs(host string) []net.IP {
	if a != nil && a.mockNodeResolver != nil {
		return a.mockNodeResolver(host)
	}
	if a != nil && a.tailnetMgr != nil {
		st := a.tailnetMgr.Status()
		records := a.tailnetMgr.GetHostRecords()
		norm := tailnet.NormalizeHost(host)
		if ips := lookupHostRecordNetIPs(records, norm, st.MagicDNSSuffix); len(ips) > 0 {
			return ips
		}
		// Never leak Tailscale hostnames to public DNS (223.5.5.5); resolve via MagicDNS 100.100.100.100.
		if a.state.TailnetMode != string(tailnet.ModeOff) && tailnet.IsTailnetHostname(tailnet.ModeHost, norm, st.MagicDNSSuffix) {
			if a.state.TailnetMode == string(tailnet.ModeEmbedded) {
				return nil
			}
			lookupTarget := norm
			if sfx := tailnet.NormalizeHost(st.MagicDNSSuffix); sfx != "" && !strings.Contains(norm, ".") {
				lookupTarget = norm + "." + sfx
			}
			if ips := lookupDNSServer(lookupTarget, "100.100.100.100:53", 800*time.Millisecond); len(ips) > 0 {
				return ips
			}
			ctx, cancel := context.WithTimeout(context.Background(), 1000*time.Millisecond)
			ips, _ := net.DefaultResolver.LookupIP(ctx, "ip", host)
			cancel()
			return ips
		}
	}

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
	if a.mockNodeResolver != nil {
		return a.mockNodeResolver
	}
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

func (a *app) getTunDevice() *tunhelper.ReceivedDevice {
	a.gatewayMu.Lock()
	dev := a.tunDevice
	a.gatewayMu.Unlock()
	return dev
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
	var m string
	if a.gwSnap.Initialized {
		m = a.gwSnap.TrafficMode
	} else {
		m = a.state.TrafficMode
	}
	a.gatewayMu.Unlock()
	return m
}

func (a *app) setTrafficModeState(mode string) {
	a.gatewayMu.Lock()
	a.state.TrafficMode = mode
	if a.gwSnap.Initialized {
		a.gwSnap.TrafficMode = mode
	}
	a.gatewayMu.Unlock()
	if a.sig.trafficMode != nil {
		a.sig.trafficMode.Set(mode)
	}
}

func (a *app) setSnapshotTrafficModeLocked(mode string) {
	a.gatewayMu.Lock()
	if a.gwSnap.Initialized {
		a.gwSnap.TrafficMode = mode
	}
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
	if !a.gwSnap.Initialized {
		a.state.Cloudflare.Account = accCopy
		snap, rev := a.snapshotPersistedStateLocked()
		a.gatewayMu.Unlock()
		a.persistStateFiles(snap, rev)
		a.dispatchUI(func() {
			bumpRev(a.sig.cloudflareRev)
		})
		return
	}
	prevSig := a.gatewayConfigSignatureForSnapshot(a.gwSnap, allocPorts)
	a.state.Cloudflare.Account = accCopy
	a.gwSnap.Cloudflare.Account = accCopy.Clone()
	if prevSig == a.lastGatewaySig {
		a.lastGatewaySig = a.gatewayConfigSignatureForSnapshot(a.gwSnap, allocPorts)
	}
	snap, rev := a.snapshotPersistedStateLocked()
	a.gatewayMu.Unlock()

	a.persistStateFiles(snap, rev)
	a.dispatchUI(func() {
		bumpRev(a.sig.cloudflareRev)
	})
}

func (a *app) ensureGatewaySynced() error {
	a.gatewayLifecycleMu.Lock()
	var allocPorts map[string]int
	if a.mgr != nil {
		allocPorts = a.mgr.AllocatedPorts()
	}
	a.gatewayMu.Lock()
	snap := cloneGatewayConfigSnapshot(a.gwSnap)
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
				a.saveState()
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

func (a *app) detachGatewayLocked(closeTun bool) (*boxengine.Engine, *tunhelper.ReceivedDevice) {
	a.gatewayMu.Lock()
	oldGw := a.gateway
	a.gateway = nil
	a.startingGateway = nil
	a.lastGatewayErr = nil
	a.lastGatewaySig = ""
	var oldTun *tunhelper.ReceivedDevice
	if closeTun {
		oldTun = a.tunDevice
		a.tunDevice = nil
	}
	a.gatewayMu.Unlock()
	return oldGw, oldTun
}

func (a *app) startGatewayLocked() error {
	a.gatewayMu.Lock()
	a.gatewayStarting = true
	a.gatewayMu.Unlock()
	defer func() {
		a.gatewayMu.Lock()
		a.gatewayStarting = false
		a.gatewayMu.Unlock()
	}()
	if oldGw, _ := a.detachGatewayLocked(false); oldGw != nil {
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
	var tunFD int
	var tunName string
	if trafficMode == "tun" {
		if runtime.GOOS == "windows" {
			if a.mockTunDevice != nil {
				curTun := a.getTunDevice()
				if curTun == nil {
					dev, err := a.mockTunDevice()
					if err != nil {
						err = fmt.Errorf("request TUN device: %w", err)
						a.setLastGatewayErr(err)
						return err
					}
					a.gatewayMu.Lock()
					a.tunDevice = dev
					a.tunForceIPv6 = wantForceIPv6
					a.gatewayMu.Unlock()
					curTun = dev
				}
				if curTun != nil {
					tunFD = curTun.FD
					tunName = curTun.Name
				}
			} else {
				// On Windows, Wintun runs in-process via wintun.dll with TunFD == 0.
				// It requires the client process to be running with Administrator privileges.
				if !tunhelper.IsElevated() {
					err := errors.New("TUN 模式在 Windows 上需要以管理员身份运行客户端")
					a.setLastGatewayErr(err)
					return err
				}
			}
		} else {
			curTun := a.getTunDevice()
			a.gatewayMu.Lock()
			prevForceIPv6 := a.tunForceIPv6
			a.gatewayMu.Unlock()
			if curTun != nil && a.mockTunDevice == nil && prevForceIPv6 != wantForceIPv6 {
				a.gatewayMu.Lock()
				if a.tunDevice == curTun {
					a.tunDevice = nil
				}
				a.gatewayMu.Unlock()
				_ = curTun.Close()
				curTun = nil
			}
			if curTun == nil {
				dev, err := a.requestTunDevice(wantForceIPv6)
				if err != nil {
					err = fmt.Errorf("request TUN device: %w", err)
					a.setLastGatewayErr(err)
					return err
				}
				a.gatewayMu.Lock()
				a.tunDevice = dev
				a.tunForceIPv6 = wantForceIPv6
				a.gatewayMu.Unlock()
				curTun = dev
			}
			if curTun != nil {
				// sing-tun wraps the fd in an os.File and closes it with the engine, so
				// give it a private duplicate; ReceivedDevice keeps closing its own copy.
				// Sharing one fd number made the second close hit an unrelated, reused fd.
				tunFD = curTun.FD
				if a.mockTunDevice == nil {
					fd, err := tunhelper.DupFD(curTun.FD)
					if err != nil {
						err = fmt.Errorf("duplicate TUN fd: %w", err)
						a.setLastGatewayErr(err)
						return err
					}
					tunFD = fd
				}
				tunName = curTun.Name
			}
		}
	} else {
		a.gatewayMu.Lock()
		oldTun := a.tunDevice
		a.tunDevice = nil
		a.gatewayMu.Unlock()
		if oldTun != nil {
			_ = oldTun.Close()
		}
	}

	var tunAddrs []string
	if a.mockTunDevice != nil {
		tunAddrs = []string{"127.0.0.1/24"}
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
		TunFD:                 tunFD,
		TunInterface:          tunName,
		TunAddresses:          tunAddrs,
		TunCreator:            a.mockTunCreator,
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
			if _, oldTun := a.detachGatewayLocked(true); oldTun != nil {
				_ = oldTun.Close()
			}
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
			if _, oldTun := a.detachGatewayLocked(true); oldTun != nil {
				_ = oldTun.Close()
			}
		}
		a.setLastGatewayErr(err)
		a.appendSystemLog("ERROR", "Gateway start failed: %v", err)
		return err
	}
	a.gatewayMu.Lock()
	if a.startingGateway == eng {
		a.startingGateway = nil
	}
	a.gateway = eng
	a.gatewayStarting = false
	a.lastGatewayErr = nil
	if a.gwSnap.Initialized {
		snap.Cloudflare.Account = a.gwSnap.Cloudflare.Account.Clone()
	}
	snap.TailnetStateSig = a.currentTailnetStateSig()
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
		sp := a.sysproxy
		a.runSysproxyOp(func() { _ = sp.MarkDirtyTun(tunName) })
	}
	a.releaseUnusedMemory()
	a.dispatchUI(func() {
		if a.sig.trafficMode != nil {
			a.sig.trafficMode.Set(a.getTrafficMode())
		}
		bumpRev(a.sig.gatewayStatusRev)
	})
	return nil
}

func (a *app) effectiveDomesticDNS() string {
	dns := a.state.DomesticDNS
	if dns == "" {
		dns = a.state.BootstrapDoH
	}
	// If 100.100.100.100 was set in domestic DNS to work around Tailscale,
	// fall back to default public domestic DoH so domestic domains don't flood MagicDNS.
	if strings.Contains(dns, "100.100.100.100") || strings.Contains(dns, "fd7a:115c:a1e0::53") {
		return ""
	}
	return dns
}

func (a *app) effectiveRemoteDNS() string {
	if a.state.RemoteDNS != "" {
		return a.state.RemoteDNS
	}
	return a.state.RemoteDoH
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

func (a *app) effectiveProxyDNSStrategy() string {
	global := normalizeDNSStrategy(a.state.DNSStrategy, a.state.PreferIPv4)
	return effectiveSnapSubStrategy(a.state.ProxyDNSStrategy, global)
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
	a.saveState()
	a.refreshGatewaySnapshot()
	if a.state.GatewayEnabled {
		if err := a.startGatewayWithFallback(); err != nil {
			a.toast("网关启动失败: " + err.Error())
		}
	}
}

func (a *app) collectBootstrapDomains() []string {
	var tnStatus tailnet.Status
	if a.tailnetMgr != nil {
		tnStatus = a.tailnetMgr.Status()
	}
	effectiveMode := tnStatus.ActiveMode
	if effectiveMode == "" || effectiveMode == tailnet.ModeOff {
		// In ModeAuto with TailnetEnabled false, cooperative host detection may still enable
		// ModeHost at gateway startup; never hijack *.ts.net to public bootstrap-dns (223.5.5.5).
		if a.state.TailnetMode != string(tailnet.ModeOff) {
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

	for _, svc := range a.state.Services {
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
	for _, ep := range parseDNSList(a.effectiveDomesticDNS(), effectiveDefaultDNSList(boxengine.DefaultDomesticDoH, boxengine.DefaultDomesticDoHV6)) {
		if u, err := url.Parse(ep); err == nil && u.Hostname() != "" {
			add(u.Hostname(), false)
		}
	}

	return domains
}

func (a *app) initDNS() {
	if a.getGateway() != nil {
		_ = a.startGateway()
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
	oldGw, oldTun := a.detachGatewayLocked(true)
	if oldGw != nil {
		_ = oldGw.Stop()
	}
	if oldTun != nil {
		_ = oldTun.Close()
	}
	a.gatewayLifecycleMu.Unlock()
	if a.tailnetMgr != nil && a.state.TailnetMode != string(tailnet.ModeEmbedded) {
		a.tailnetMgr.BindEmbeddedEndpoint(nil)
	}
	a.dispatchUI(func() {
		bumpRev(a.sig.gatewayStatusRev)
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
	info := tailnetRuntimeInfo{Mode: tailnet.ModeOff}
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
		a.refreshGatewaySnapshot()
		_ = a.ensureGatewaySynced()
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
	oldGw, oldTun := a.detachGatewayLocked(true)
	if oldGw != nil {
		_ = oldGw.Stop()
	}
	if oldTun != nil {
		_ = oldTun.Close()
	}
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
		a.saveState()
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
		if _, oldTun := a.detachGatewayLocked(true); oldTun != nil {
			_ = oldTun.Close()
		}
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
	a.logsEngineLevel = norm
	if a.sig.logsEngineLevel != nil {
		a.sig.logsEngineLevel.Set(norm)
	}
	if a.state.LogLevel == norm {
		return
	}
	a.state.LogLevel = norm
	if gw := a.getGateway(); gw != nil {
		gw.SetLogLevel(norm)
	}
	if a.mgr != nil {
		a.mgr.SetLogLevel(norm)
	}
	a.saveState()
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
		if a.getTunDevice() != nil {
			restart := a.getGateway() != nil
			a.releaseTunDevice()
			if restart || a.state.GatewayEnabled {
				_ = a.startGateway()
			}
		} else if a.getGateway() == nil && a.state.GatewayEnabled {
			_ = a.startGateway()
		}
		a.saveState()
		return nil
	case "sysproxy":
		a.setTrafficModeState("sysproxy")
		if a.getTunDevice() != nil {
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
				addr, bypass := gw.LocalProxyAddr(), a.state.SystemProxyBypass
				a.runSysproxyOp(func() { _ = sp.Set(addr, bypass) })
			}
		}
		a.saveState()
		return nil
	case "tun":
		a.setTrafficModeState("tun")
		if sp := a.sysproxy; sp != nil {
			a.runSysproxyOp(func() { _ = sp.Unset() })
		}
		if err := a.startGatewayWithFallback(); err != nil {
			return err
		}
		a.saveState()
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
	return a.gatewayConfigSignatureForSnapshot(a.buildGatewaySnapshotFromUI(), allocPorts)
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
		Tags                 []string
		Listens              []string
		EnableWARP           bool
		WARPConfig           warpConfigSig
	}
	svcs := make([]svcSig, len(snap.Services))
	for i, s := range snap.Services {
		var wcSig warpConfigSig
		if s.WARPConfig != nil {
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
		svcs[i] = svcSig{
			ID:                   s.ID,
			Engine:               s.Engine,
			Kind:                 s.Kind,
			Protocol:             s.Protocol,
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
			Tags:                 s.Tags,
			Listens:              s.Listens,
			EnableWARP:           s.EnableWARP,
			WARPConfig:           wcSig,
		}
	}
	sigObj := struct {
		Port               int
		AllowLAN           bool
		TrafficMode        string
		Svcs               []svcSig
		AllocatedPorts     map[string]int
		Rules              []routing.Rule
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
		TailnetEnabled     bool
		TailnetMode        string
		TailnetStateSig    string
		Cloudflare         warp.Config
	}{
		Port:               snap.GatewayPort,
		AllowLAN:           snap.GatewayAllowLAN,
		TrafficMode:        engineTrafficMode(snap.TrafficMode),
		Svcs:               svcs,
		AllocatedPorts:     allocPorts,
		Rules:              snap.Rules,
		Final:              snap.Final,
		HasSiteDB:          snap.GeoSiteDB != nil,
		HasIPDB:            snap.GeoIPDB != nil,
		GeoTag:             snap.GeoTag,
		BootstrapDomains:   snap.BootstrapDomains,
		Bootstrap:          snap.BootstrapDNS,
		Domestic:           snap.DomesticDNS,
		Remote:             snap.RemoteDNS,
		PreferIPv4:         snap.PreferIPv4,
		DNSStrategy:        snap.DNSStrategy,
		DirectDNSStrategy:  snap.DirectDNSStrategy,
		ProxyDNSStrategy:   snap.ProxyDNSStrategy,
		DNSOptimisticCache: snap.DNSOptimisticCache,
		TailnetEnabled:     snap.TailnetEnabled,
		TailnetMode:        snap.TailnetMode,
		TailnetStateSig:    snap.TailnetStateSig,
		Cloudflare:         snap.Cloudflare,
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
	a.gatewayMu.Lock()
	snap := cloneGatewayConfigSnapshot(a.gwSnap)
	lastSig := a.lastGatewaySig
	a.gatewayMu.Unlock()

	needsRestart := !snap.GatewayEnabled || a.gatewayConfigSignatureForSnapshot(snap, allocPorts) != lastSig
	if !needsRestart {
		gw.UpdateNodes(cloneServices(snap.Services), allocPorts, activeIDs)
		return
	}
	_ = a.startGatewayLocked()
	a.dispatchUI(func() {
		bumpRev(a.sig.gatewayStatusRev)
	})
}

func (a *app) syncRouter() {
	a.router = routing.NewRouter(a.state.RoutingRules, a.state.RoutingFinal)
	a.loadGeoDataIfPresent()
	a.refreshGatewaySnapshot()

	a.gatewayMu.Lock()
	gw := a.gateway
	starting := a.gatewayStarting || a.startingGateway != nil
	snap := cloneGatewayConfigSnapshot(a.gwSnap)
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
	}
	if needsRestart || starting {
		a.scheduleGatewaySync()
	}
}

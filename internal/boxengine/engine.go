package boxengine

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"naive-client/internal/blocker"
	"naive-client/internal/config"
	"naive-client/internal/geodata"
	"naive-client/internal/routing"
	"naive-client/internal/tailnet"
	"naive-client/internal/telemetry"
	"naive-client/internal/tunhelper"
	"naive-client/internal/warp"

	box "github.com/sagernet/sing-box"
	"github.com/sagernet/sing-box/adapter"
	"github.com/sagernet/sing-box/adapter/outbound"
	"github.com/sagernet/sing-box/include"
	"github.com/sagernet/sing-box/log"
	"github.com/sagernet/sing-box/option"
	"github.com/sagernet/sing-tun"
	"github.com/sagernet/sing/common"
	M "github.com/sagernet/sing/common/metadata"
	"github.com/sagernet/sing/service"
)

// EngineOptions configures the embedded sing-box engine.
type EngineOptions struct {
	ListenAddr         string
	TrafficMode        string // "port", "sysproxy", "tun"
	TunFD              int    // file descriptor passed from tun-helper
	TunInterface       string // e.g. "utun8"
	TunAddresses       []string
	TunMTU             int
	TunCreator         func(options tun.Options) (tun.Tun, error)
	Services           []config.Service
	AllocatedPorts     map[string]int
	Rules              []routing.Rule
	FinalAction        string
	FinalRoute         routing.RouteAction
	GeoSiteDB          *geodata.GeoSiteDB
	GeoIPDB            *geodata.GeoIPDB
	Tracker            *telemetry.Tracker
	FailureMonitor     *telemetry.FailureMonitor
	TrafficStats       *telemetry.TrafficStats
	Blocker            *blocker.Engine
	BootstrapDomains   []string
	BootstrapDNS       []string
	DomesticDoH        []string
	RemoteDoH          []string
	NodeIPResolver     func(host string) []net.IP
	PreferIPv4         bool
	DNSStrategy        string
	DirectDNSStrategy  string
	ProxyDNSStrategy   string
	DNSOptimisticCache bool
	DualStackLoopback  bool
	HostIPv6Only       *bool
	ActiveIDs          map[string]bool
	OnTelemetryUpdate  func()

	// Tailnet integration (ADR-0007)
	TailnetConfig         *tailnet.Config
	TailnetMode           tailnet.Mode
	TailnetHostExcludes   []string
	TailnetMagicDNSSuffix string
	TailnetHostRecords    map[string][]string
	TailnetHostInterface  string
	StateDir              string

	// Cloudflare integration (WARP egress & Tunnel ingress)
	CloudflareConfig          *warp.Config
	EndpointSelector          *warp.EndpointSelector
	OnCloudflareAccountUpdate func(warp.Account)

	// Logging configuration
	LogLevel string
	OnLog    func(level, message string)
}

var (
	ansiEscapeRegex   = regexp.MustCompile(`\x1b\[[0-9;]*[a-zA-Z]`)
	singBoxPrefixExpr = regexp.MustCompile(`^(?:PANIC|FATAL|ERROR|WARN|INFO|DEBUG|TRACE)\[\d+\]\s*`)
)

func parseSingBoxLogLevel(level string) (string, log.Level) {
	switch strings.ToLower(strings.TrimSpace(level)) {
	case "debug", "trace":
		return "debug", log.LevelDebug
	case "info":
		return "info", log.LevelInfo
	case "warn", "warning", "":
		return "warn", log.LevelWarn
	case "error", "fatal", "panic":
		return "error", log.LevelError
	default:
		return "warn", log.LevelWarn
	}
}

func cleanSingBoxLogMessage(msg string) string {
	clean := ansiEscapeRegex.ReplaceAllString(msg, "")
	clean = strings.TrimSpace(clean)
	clean = singBoxPrefixExpr.ReplaceAllString(clean, "")
	return strings.TrimSpace(clean)
}

type boxPlatformWriter struct {
	maxLevel atomic.Uint32
	onLog    func(level, message string)
}

func newBoxPlatformWriter(maxLevel log.Level, onLog func(level, message string)) *boxPlatformWriter {
	if onLog == nil {
		return nil
	}
	w := &boxPlatformWriter{onLog: onLog}
	w.maxLevel.Store(uint32(maxLevel))
	return w
}

func (w *boxPlatformWriter) DisableColors() bool {
	return true
}

func (w *boxPlatformWriter) WriteMessage(level log.Level, message string) {
	if w == nil || w.onLog == nil {
		return
	}
	if uint32(level) > w.maxLevel.Load() {
		return
	}
	clean := cleanSingBoxLogMessage(message)
	if clean == "" {
		return
	}
	if w.maxLevel.Load() < uint32(log.LevelDebug) &&
		(strings.Contains(clean, "found process path: ") ||
			strings.Contains(clean, "failed to search process: ") ||
			strings.Contains(clean, "found user: ") ||
			strings.Contains(clean, "found user id: ")) {
		return
	}
	lvlStr := strings.ToUpper(log.FormatLevel(level))
	w.onLog(lvlStr, clean)
}

// Engine manages the embedded sing-box instance (*box.Box) with dynamic node pools and telemetry.
type Engine struct {
	lifecycleMu               sync.Mutex
	mu                        sync.RWMutex
	box                       *box.Box
	started                   bool
	port                      int
	addr                      string
	dualStackLoopback         bool
	services                  []config.Service
	allocatedPorts            map[string]int
	activeIDs                 map[string]bool
	tracker                   *telemetry.Tracker
	failureMonitor            *telemetry.FailureMonitor
	trafficStats              *telemetry.TrafficStats
	blocker                   *blocker.Engine
	connTracker               *BlockerConnectionTracker
	trafficTracker            *TrafficConnectionTracker
	ruleMetas                 []RouteRuleMeta
	compiledRules             []adapter.Rule
	ruleIndex                 map[adapter.Rule]RouteRuleMeta
	ruleNameByStr             map[string]string
	dnsServerMeta             map[string]dnsServerMeta
	staticInfraDomains        map[string]bool
	nodeInfraDomains          map[string]bool
	onTelemetryUpdate         func()
	onCloudflareAccountUpdate func(warp.Account)
	cloudflareConfig          *warp.Config
	endpointSelector          *warp.EndpointSelector
	tailnetMode               tailnet.Mode
	tailnetMagicDNSSuffix     string
	tailnetHostRecords        map[string][]string
	logLevel                  string
	logWriter                 *boxPlatformWriter
	preferIPv4                bool
	dnsStrategy               string
	proxyDNSStrategy          string
	boxCtx                    context.Context
	cancel                    context.CancelFunc
	routerGate                *routerCloseGate
	closersMu                 sync.Mutex
	closers                   []func() error
}

func (e *Engine) registerCloser(fn func() error) {
	if e == nil || fn == nil {
		return
	}
	e.closersMu.Lock()
	e.closers = append(e.closers, fn)
	e.closersMu.Unlock()
}

func (e *Engine) closeRegisteredClosers() {
	if e == nil {
		return
	}
	e.closersMu.Lock()
	closers := e.closers
	e.closers = nil
	e.closersMu.Unlock()
	for i := len(closers) - 1; i >= 0; i-- {
		_ = closers[i]()
	}
}

// New constructs a new Engine instance.
func New(opts EngineOptions) (*Engine, error) {
	listenHost := "127.0.0.1"
	listenPort := 10809

	if opts.ListenAddr != "" {
		h, pStr, err := net.SplitHostPort(opts.ListenAddr)
		if err == nil {
			listenHost = h
			if p, err := strconv.Atoi(pStr); err == nil {
				listenPort = p
			}
		}
	}

	if listenPort == 0 {
		ln, err := net.Listen("tcp", net.JoinHostPort(listenHost, "0"))
		if err != nil {
			return nil, fmt.Errorf("failed to allocate ephemeral port: %w", err)
		}
		listenPort = ln.Addr().(*net.TCPAddr).Port
		_ = ln.Close()
	}

	allocated := opts.AllocatedPorts
	if allocated == nil {
		allocated = make(map[string]int)
	}

	cfCfg := &warp.Config{}
	if opts.CloudflareConfig != nil {
		*cfCfg = *opts.CloudflareConfig
		cfCfg.Account = cloneWarpAccount(cfCfg.Account)
	}

	services := config.ExpandCompanionWarpServices(opts.Services)
	opts.Services = services

	hasIPv6Loopback := listenHost == "::" || listenHost == "::1" ||
		(listenHost == "127.0.0.1" && (opts.DualStackLoopback || (opts.TailnetConfig != nil && opts.TailnetConfig.ExposeMixedPort)))

	normLvl, parsedLvl := parseSingBoxLogLevel(opts.LogLevel)
	globalStrategy := effectiveDNSStrategy(opts)
	eng := &Engine{
		port:                      listenPort,
		addr:                      net.JoinHostPort(listenHost, strconv.Itoa(listenPort)),
		dualStackLoopback:         hasIPv6Loopback,
		services:                  services,
		allocatedPorts:            allocated,
		activeIDs:                 opts.ActiveIDs,
		tracker:                   opts.Tracker,
		failureMonitor:            opts.FailureMonitor,
		trafficStats:              opts.TrafficStats,
		blocker:                   opts.Blocker,
		staticInfraDomains:        collectStaticInfraDomains(opts),
		nodeInfraDomains:          collectNodeInfraDomains(services),
		onTelemetryUpdate:         opts.OnTelemetryUpdate,
		onCloudflareAccountUpdate: opts.OnCloudflareAccountUpdate,
		cloudflareConfig:          cfCfg,
		endpointSelector:          opts.EndpointSelector,
		tailnetMode:               opts.TailnetMode,
		tailnetMagicDNSSuffix:     opts.TailnetMagicDNSSuffix,
		tailnetHostRecords:        opts.TailnetHostRecords,
		logLevel:                  normLvl,
		logWriter:                 newBoxPlatformWriter(parsedLvl, opts.OnLog),
		preferIPv4:                opts.PreferIPv4,
		dnsStrategy:               globalStrategy,
		proxyDNSStrategy:          effectiveSubDNSStrategy(opts.ProxyDNSStrategy, globalStrategy),
	}

	ctx, cancel := context.WithCancel(context.Background())
	eng.cancel = cancel
	eng.routerGate = newRouterCloseGate()

	boxCtx := createBoxContext(ctx, eng)
	if opts.TrafficMode == "tun" && opts.TunFD > 0 {
		tunPlatform := &TunPlatform{
			TunFD:        opts.TunFD,
			TunName:      opts.TunInterface,
			TunAddresses: opts.TunAddresses,
			TunCreator:   opts.TunCreator,
		}
		boxCtx = service.ContextWith[adapter.PlatformInterface](boxCtx, tunPlatform)
	} else {
		boxCtx = service.ContextWith[adapter.PlatformInterface](boxCtx, &platformInterfaceStub{})
	}

	boxOpts, err := eng.buildConfig(boxCtx, opts, listenHost, listenPort)
	if err != nil {
		eng.closeRegisteredClosers()
		cancel()
		return nil, fmt.Errorf("build sing-box options: %w", err)
	}

	b, err := box.New(box.Options{
		Context: boxCtx,
		Options: *boxOpts,
	})
	if err != nil {
		eng.closeRegisteredClosers()
		cancel()
		if strings.Contains(err.Error(), "with_tailscale") {
			return nil, fmt.Errorf("内嵌 Tailscale 节点需要添加编译标签 (-tags with_tailscale,with_gvisor): %w", err)
		}
		if strings.Contains(err.Error(), "with_utls") {
			return nil, fmt.Errorf("Reality / uTLS 节点需要添加编译标签 (-tags with_utls): %w", err)
		}
		if strings.Contains(err.Error(), "with_quic") {
			return nil, fmt.Errorf("Hysteria2 / TUIC 节点需要添加编译标签 (-tags with_quic): %w", err)
		}
		if strings.Contains(err.Error(), "with_naive_outbound") {
			return nil, fmt.Errorf("NaiveProxy 原生节点需要添加编译标签 (-tags with_naive_outbound): %w", err)
		}
		if strings.Contains(err.Error(), "with_wireguard") {
			return nil, fmt.Errorf("WireGuard 节点需要添加编译标签 (-tags with_wireguard): %w", err)
		}
		return nil, fmt.Errorf("create sing-box core: %w", err)
	}

	eng.boxCtx = boxCtx
	if eng.logWriter != nil && b.LogFactory() != nil {
		b.LogFactory().AttachPlatformWriter(eng.logWriter)
		b.LogFactory().SetLevel(parsedLvl)
	}
	eng.indexCompiledRules(b.Router().Rules())
	if eng.blocker != nil {
		eng.connTracker = &BlockerConnectionTracker{
			blocker:            eng.blocker,
			nodeNameResolver:   eng.GetNodeName,
			chainedWarpChecker: eng.IsChainedWarp,
		}
		b.Router().AppendTracker(eng.connTracker)
		eng.blocker.SetOnUpdate(eng.ClearDNSCache)
	}
	if eng.trafficStats != nil {
		eng.trafficTracker = newTrafficConnectionTracker(eng.trafficStats, eng.ruleIndex)
		eng.trafficTracker.nodeNameResolver = eng.GetNodeName
		eng.trafficTracker.chainedWarpChecker = eng.IsChainedWarp
		b.Router().AppendTracker(eng.trafficTracker)
	}

	eng.box = b
	return eng, nil
}

func (e *Engine) indexCompiledRules(compiled []adapter.Rule) {
	if len(compiled) == 0 || len(e.ruleMetas) == 0 {
		return
	}
	n := min(len(compiled), len(e.ruleMetas))
	idx := make(map[adapter.Rule]RouteRuleMeta, n)
	nameByStr := make(map[string]string, n)
	for i := 0; i < n; i++ {
		r := compiled[i]
		meta := e.ruleMetas[i]
		idx[r] = meta
		if meta.RuleName != "" {
			if s := strings.TrimSpace(r.String()); s != "" {
				if _, exists := nameByStr[s]; !exists {
					nameByStr[s] = meta.RuleName
				}
			}
		}
	}
	e.mu.Lock()
	e.compiledRules = append([]adapter.Rule(nil), compiled[:n]...)
	e.ruleIndex = idx
	e.ruleNameByStr = nameByStr
	e.mu.Unlock()
}

// ResolveRuleNameFromContext resolves the logical routing rule name for an in-flight connection context.
func (e *Engine) ResolveRuleNameFromContext(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	inboundCtx := adapter.ContextFrom(ctx)
	if inboundCtx == nil {
		return ""
	}
	raw := strings.TrimSpace(inboundCtx.RouteRule)
	if raw == "" {
		return "Final"
	}
	if e != nil {
		e.mu.RLock()
		name := e.ruleNameByStr[raw]
		e.mu.RUnlock()
		if name != "" {
			return name
		}
	}
	return raw
}

func trackOutboundCloser(eng *Engine, ob adapter.Outbound, err error) (adapter.Outbound, error) {
	if err == nil && eng != nil {
		if c, ok := ob.(io.Closer); ok {
			eng.registerCloser(c.Close)
		}
	}
	return ob, err
}

func createBoxContext(ctx context.Context, eng *Engine) context.Context {
	outboundReg := include.OutboundRegistry()
	type poolOption struct {
		PoolTag        string              `json:"pool_tag,omitempty"`
		Targets        []routing.TargetRef `json:"targets,omitempty"`
		DispatchPolicy string              `json:"dispatch_policy,omitempty"`
		FallbackToPool bool                `json:"fallback_to_pool,omitempty"`
	}
	outbound.Register[poolOption](outboundReg, "pool", func(ctx context.Context, router adapter.Router, logger log.ContextLogger, tag string, pOpts poolOption) (adapter.Outbound, error) {
		var tracker *telemetry.Tracker
		var fm *telemetry.FailureMonitor
		var np NodeProvider
		var telemetryUpdate func()
		var bl *blocker.Engine
		if eng != nil {
			tracker = eng.tracker
			fm = eng.failureMonitor
			np = eng
			telemetryUpdate = eng.onTelemetryUpdate
			bl = eng.blocker
		}
		return NewPoolOutbound(PoolOutboundOptions{
			Tag:               tag,
			PoolTag:           pOpts.PoolTag,
			Targets:           pOpts.Targets,
			DispatchPolicy:    pOpts.DispatchPolicy,
			FallbackToPool:    pOpts.FallbackToPool,
			Tracker:           tracker,
			FailureMonitor:    fm,
			NodeProvider:      np,
			OnTelemetryUpdate: telemetryUpdate,
			Blocker:           bl,
		}), nil
	})

	outbound.Register[warpMasqueOptions](outboundReg, "masque", func(ctx context.Context, router adapter.Router, logger log.ContextLogger, tag string, mOpts warpMasqueOptions) (adapter.Outbound, error) {
		ob, err := newWarpMasqueOutbound(ctx, router, logger, tag, mOpts, eng)
		return trackOutboundCloser(eng, ob, err)
	})
	outbound.Register[warpAutoWireGuardOptions](outboundReg, "warp-wg-auto", func(ctx context.Context, router adapter.Router, logger log.ContextLogger, tag string, wgOpts warpAutoWireGuardOptions) (adapter.Outbound, error) {
		ob, err := newWarpAutoWireGuardOutbound(ctx, router, logger, tag, wgOpts, eng)
		return trackOutboundCloser(eng, ob, err)
	})

	var finalOutboundReg adapter.OutboundRegistry = outboundReg
	if eng != nil && (eng.blocker != nil || eng.failureMonitor != nil || eng.tracker != nil) {
		finalOutboundReg = &blockerOutboundRegistry{
			underlying: outboundReg,
			blocker:    eng.blocker,
			fm:         eng.failureMonitor,
			tracker:    eng.tracker,
			provider:   eng,
		}
	}

	dnsReg := include.DNSTransportRegistry()
	var finalDNSReg adapter.DNSTransportRegistry = dnsReg
	if eng != nil && (eng.blocker != nil || eng.failureMonitor != nil || eng.tailnetMode == tailnet.ModeHost) {
		finalDNSReg = &blockerTransportRegistry{
			underlying:         dnsReg,
			blocker:            eng.blocker,
			fm:                 eng.failureMonitor,
			tailnetSuffix:      eng.tailnetMagicDNSSuffix,
			tailnetHostRecords: eng.tailnetHostRecords,
			skipDomain:         eng.IsInfrastructureDomain,
			detourResolver:     eng.resolveDNSDetourChain,
		}
	}

	var finalInboundReg adapter.InboundRegistry = include.InboundRegistry()
	if eng != nil && eng.routerGate != nil {
		finalInboundReg = &gatedInboundRegistry{
			InboundRegistry: finalInboundReg,
			gate:            eng.routerGate,
		}
	}

	// Pre-install the service registry on boxCtx so box.New registers DNSRouter and other
	// core services into the same context that ClearDNSCache queries later.
	ctx = service.ContextWithDefaultRegistry(ctx)
	return box.Context(
		ctx,
		finalInboundReg,
		finalOutboundReg,
		include.EndpointRegistry(),
		finalDNSReg,
		include.ServiceRegistry(),
		include.CertificateProviderRegistry(),
	)
}

// Start launches the embedded sing-box engine.
func (e *Engine) Start() error {
	e.lifecycleMu.Lock()
	defer e.lifecycleMu.Unlock()

	e.mu.RLock()
	b := e.box
	e.mu.RUnlock()
	if b == nil {
		return errors.New("engine is closed")
	}
	if err := b.Start(); err != nil {
		return err
	}
	e.mu.Lock()
	if e.box == b {
		e.started = true
	}
	e.mu.Unlock()
	return nil
}

// Close gracefully closes the embedded engine.
func (e *Engine) Close() error {
	e.mu.Lock()
	cancel := e.cancel
	e.cancel = nil
	gate := e.routerGate
	e.mu.Unlock()
	if gate != nil {
		gate.closeAndDrain(cancel)
	} else if cancel != nil {
		cancel()
	}

	e.lifecycleMu.Lock()
	defer e.lifecycleMu.Unlock()

	e.mu.Lock()
	b := e.box
	e.box = nil
	e.started = false
	e.mu.Unlock()

	var err error
	if b != nil {
		err = b.Close()
	}
	e.closeRegisteredClosers()
	return err
}

// Stop is an alias for Close to satisfy standard lifecycle interfaces.
func (e *Engine) Stop() error {
	return e.Close()
}

// Port returns the listening port of the mixed inbound gateway.
func (e *Engine) Port() int {
	return e.port
}

// Addr returns the listening host:port address.
func (e *Engine) Addr() string {
	return e.addr
}

// LocalProxyAddr returns a loopback host:port suitable for local clients and OS system proxy,
// translating wildcard bind hosts (0.0.0.0, ::, or empty) to 127.0.0.1.
func (e *Engine) LocalProxyAddr() string {
	if e == nil {
		return ""
	}
	host, portStr, err := net.SplitHostPort(e.addr)
	if err != nil {
		if e.port > 0 {
			return fmt.Sprintf("127.0.0.1:%d", e.port)
		}
		return e.addr
	}
	if host == "" || host == "0.0.0.0" || host == "::" {
		return net.JoinHostPort("127.0.0.1", portStr)
	}
	return e.addr
}

// LocalProxyAddrs returns all active loopback host:port addresses served by the mixed inbound(s).
func (e *Engine) LocalProxyAddrs() []string {
	if e == nil {
		return nil
	}
	host, portStr, err := net.SplitHostPort(e.addr)
	if err != nil {
		if e.port > 0 {
			portStr = strconv.Itoa(e.port)
			host = "127.0.0.1"
		} else if e.addr != "" {
			return []string{e.addr}
		} else {
			return nil
		}
	}
	if host == "::1" {
		return []string{net.JoinHostPort("::1", portStr)}
	}
	addrs := []string{e.LocalProxyAddr()}
	if e.dualStackLoopback {
		v6 := net.JoinHostPort("::1", portStr)
		if v6 != addrs[0] {
			addrs = append(addrs, v6)
		}
	}
	return addrs
}

// SetLogLevel dynamically updates the embedded sing-box log level without restarting the engine.
func (e *Engine) SetLogLevel(level string) {
	normLvl, parsedLvl := parseSingBoxLogLevel(level)
	e.mu.Lock()
	e.logLevel = normLvl
	if e.logWriter != nil {
		e.logWriter.maxLevel.Store(uint32(parsedLvl))
	}
	b := e.box
	e.mu.Unlock()
	if b != nil && b.LogFactory() != nil {
		b.LogFactory().SetLevel(parsedLvl)
	}
}

func isSidecarService(svc config.Service) bool {
	if svc.EffectiveKind() == config.KindExternalProxy {
		return false
	}
	if svc.Protocol == config.ProtoNaive {
		return true
	}
	if svc.Engine == config.EngineSidecar {
		return true
	}
	if svc.Engine == "" && svc.EffectiveProtocol() == config.ProtoNaive {
		return true
	}
	return false
}

// UpdateNodes updates active services, allocated loopback ports, and active IDs without restarting the engine.
func (e *Engine) UpdateNodes(services []config.Service, allocatedPorts map[string]int, activeIDs map[string]bool) {
	services = config.ExpandCompanionWarpServices(services)
	e.mu.Lock()
	defer e.mu.Unlock()
	e.services = services
	e.nodeInfraDomains = collectNodeInfraDomains(services)
	if allocatedPorts != nil {
		e.allocatedPorts = allocatedPorts
	}
	if activeIDs != nil {
		e.activeIDs = activeIDs
	}
}

// UpdateRuleNames hot-updates user routing rule display names for telemetry and failure reporting
// without restarting the engine.
func (e *Engine) UpdateRuleNames(rules []routing.Rule) {
	if e == nil || len(rules) == 0 {
		return
	}
	namesByID := make(map[string]string, len(rules))
	for _, r := range rules {
		if r.ID != "" && r.Name != "" {
			namesByID[r.ID] = r.Name
		}
	}
	if len(namesByID) == 0 {
		return
	}
	e.mu.Lock()
	for i := range e.ruleMetas {
		if e.ruleMetas[i].Kind == "user" || e.ruleMetas[i].Kind == "block" {
			if name, ok := namesByID[e.ruleMetas[i].LaneID]; ok {
				e.ruleMetas[i].RuleName = name
			}
		}
	}
	if len(e.ruleIndex) > 0 {
		nextIdx := make(map[adapter.Rule]RouteRuleMeta, len(e.ruleIndex))
		for r, meta := range e.ruleIndex {
			if meta.Kind == "user" || meta.Kind == "block" {
				if name, ok := namesByID[meta.LaneID]; ok {
					meta.RuleName = name
				}
			}
			nextIdx[r] = meta
		}
		nextNameByStr := make(map[string]string, len(nextIdx))
		// Iterate in compiled rule priority order so colliding rule strings deterministically keep the first match.
		for _, r := range e.compiledRules {
			meta, ok := nextIdx[r]
			if !ok || meta.RuleName == "" {
				continue
			}
			if s := strings.TrimSpace(r.String()); s != "" {
				if _, exists := nextNameByStr[s]; !exists {
					nextNameByStr[s] = meta.RuleName
				}
			}
		}
		e.ruleIndex = nextIdx
		e.ruleNameByStr = nextNameByStr
	}
	tracker := e.trafficTracker
	e.mu.Unlock()

	if tracker != nil {
		tracker.UpdateRuleNames(namesByID)
	}
}

// IsInfrastructureDomain reports whether domain is a configured proxy node server
// or DNS/bootstrap infrastructure host whose DNS queries should bypass blocker rules and Insights logs.
func (e *Engine) IsInfrastructureDomain(domain string) bool {
	if e == nil {
		return false
	}
	norm := tailnet.NormalizeHost(domain)
	if norm == "" {
		return false
	}
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.staticInfraDomains[norm] || e.nodeInfraDomains[norm]
}

func extractInfraHost(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	if u, err := url.Parse(raw); err == nil && u.Hostname() != "" {
		raw = u.Hostname()
	} else if host, _, err := net.SplitHostPort(raw); err == nil {
		raw = host
	}
	raw = tailnet.NormalizeHost(raw)
	if raw == "" || net.ParseIP(raw) != nil {
		return ""
	}
	return raw
}

func collectStaticInfraDomains(opts EngineOptions) map[string]bool {
	set := make(map[string]bool)
	sources := [][]string{
		opts.BootstrapDomains,
		opts.DomesticDoH,
		opts.BootstrapDNS,
		opts.RemoteDoH,
		DefaultDomesticDoH,
		DefaultBootstrapDNS,
		DefaultRemoteDoH,
	}
	for _, list := range sources {
		for _, raw := range list {
			if host := extractInfraHost(raw); host != "" {
				set[host] = true
			}
		}
	}
	return set
}

func collectNodeInfraDomains(services []config.Service) map[string]bool {
	set := make(map[string]bool)
	add := func(raw string) {
		if host := extractInfraHost(raw); host != "" {
			set[host] = true
		}
	}
	for _, svc := range services {
		add(svc.Server)
		for _, proxyURI := range svc.Proxies {
			add(proxyURI)
		}
		add(svc.ExternalURI)
		if svc.WARPConfig != nil {
			add(svc.WARPConfig.Endpoint)
		}
	}
	return set
}

// GetCandidates implements NodeProvider.
func (e *Engine) GetCandidates(poolTag string) []string {
	cleanTag := strings.TrimSpace(poolTag)
	cleanTag = strings.TrimPrefix(cleanTag, "PROXY_TAG:")

	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.findCandidates(cleanTag, true)
}

// AllCandidates returns all configured candidate IDs matching poolTag regardless of active/sidecar state.
func (e *Engine) AllCandidates(poolTag string) []string {
	cleanTag := strings.TrimSpace(poolTag)
	cleanTag = strings.TrimPrefix(cleanTag, "PROXY_TAG:")

	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.findCandidates(cleanTag, false)
}

func (e *Engine) findCandidates(cleanTag string, activeOnly bool) []string {
	byID := make(map[string]config.Service, len(e.services))
	for _, s := range e.services {
		byID[s.ID] = s
	}
	isCandidateActive := func(svc config.Service) bool {
		if !activeOnly {
			return true
		}
		if e.activeIDs != nil && !e.activeIDs[svc.ID] {
			return false
		}
		if isSidecarService(svc) && e.allocatedPorts[svc.ID] <= 0 {
			return false
		}
		if svc.IsCompanionWarp() {
			if parent, ok := byID[svc.DetourServiceID]; ok {
				if e.activeIDs != nil && !e.activeIDs[parent.ID] {
					return false
				}
				if isSidecarService(parent) && e.allocatedPorts[parent.ID] <= 0 {
					return false
				}
			}
		}
		return true
	}

	if strings.HasPrefix(cleanTag, "node:") {
		targetID := strings.TrimSpace(strings.TrimPrefix(cleanTag, "node:"))
		if targetID == "" {
			return nil
		}
		if svc, ok := byID[targetID]; ok && isCandidateActive(svc) {
			return []string{svc.ID}
		}
		return nil
	}

	var wantTags []string
	for _, part := range strings.Split(cleanTag, ",") {
		if p := strings.TrimSpace(part); p != "" {
			wantTags = append(wantTags, p)
		}
	}

	var candidates []string
	for _, svc := range e.services {
		if !isCandidateActive(svc) {
			continue
		}

		if cleanTag == "" || cleanTag == "PROXY_POOL" || len(wantTags) == 0 {
			if svc.IsBuiltinWarp() || svc.IsCompanionWarp() {
				continue
			}
			candidates = append(candidates, svc.ID)
			continue
		}

		// Check if service matches any requested tag
		matched := false
		for _, t := range svc.Tags {
			for _, wt := range wantTags {
				if strings.EqualFold(t, wt) {
					matched = true
					break
				}
			}
			if matched {
				break
			}
		}
		if matched {
			candidates = append(candidates, svc.ID)
		}
	}
	return candidates
}

func joinCleanTags(tags []string) string {
	var clean []string
	for _, t := range tags {
		t = strings.TrimSpace(t)
		if t != "" {
			clean = append(clean, t)
		}
	}
	return strings.Join(clean, ",")
}

type poolSpec struct {
	OutboundTag    string
	PoolTag        string
	Targets        []routing.TargetRef
	DispatchPolicy string
	FallbackToPool bool
	IsPool         bool
}

func shortSpecHash(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])[:10]
}

func buildCanonicalPoolTag(targets []routing.TargetRef, policy string, fallback bool) string {
	if len(targets) == 1 && targets[0].Kind == routing.TargetNode && policy == routing.DispatchSmart && !fallback {
		return "POOL:node:" + targets[0].Value
	}
	var b strings.Builder
	b.WriteString(policy)
	if fallback {
		b.WriteString("+pool")
	}
	for _, t := range targets {
		b.WriteByte('|')
		b.WriteString(string(t.Kind))
		b.WriteByte('=')
		b.WriteString(t.Value)
	}
	return "POOL:" + shortSpecHash(b.String())
}

func remoteDoHTagForOutbound(outboundTag string) string {
	return "remote-doh-" + shortSpecHash(outboundTag)
}

func resolvePoolSpec(act routing.RouteAction, tailnetMode tailnet.Mode) poolSpec {
	switch act.Type {
	case routing.ActionDirect:
		return poolSpec{OutboundTag: "direct"}
	case routing.ActionBlock:
		return poolSpec{OutboundTag: "block"}
	case routing.ActionTailnet, routing.ActionTailnetExit:
		if tailnetMode == tailnet.ModeHost {
			return poolSpec{OutboundTag: "direct"}
		}
		return poolSpec{OutboundTag: "tailscale-ep"}
	}

	if !act.IsProxyAction() {
		return poolSpec{OutboundTag: "direct"}
	}

	targets := act.NormalizedTargets()
	policy := act.EffectiveDispatchPolicy()
	fallback := act.FallbackToPool

	if len(targets) == 0 {
		return poolSpec{OutboundTag: "PROXY_POOL", IsPool: true}
	}

	allTags := true
	var tagVals []string
	for _, t := range targets {
		if t.Kind != routing.TargetTag {
			allTags = false
			break
		}
		tagVals = append(tagVals, t.Value)
	}
	if allTags && policy == routing.DispatchSmart && !fallback {
		if joined := joinCleanTags(tagVals); joined != "" {
			return poolSpec{
				OutboundTag:    "PROXY_TAG:" + joined,
				PoolTag:        joined,
				Targets:        targets,
				DispatchPolicy: policy,
				IsPool:         true,
			}
		}
		return poolSpec{OutboundTag: "PROXY_POOL", IsPool: true}
	}

	return poolSpec{
		OutboundTag:    buildCanonicalPoolTag(targets, policy, fallback),
		Targets:        targets,
		DispatchPolicy: policy,
		FallbackToPool: fallback,
		IsPool:         true,
	}
}

func resolveRouteOutbound(act routing.RouteAction, tailnetMode tailnet.Mode) string {
	return resolvePoolSpec(act, tailnetMode).OutboundTag
}

// GetOutbound implements NodeProvider.
func (e *Engine) GetOutbound(nodeID string) (adapter.Outbound, bool) {
	e.mu.RLock()
	defer e.mu.RUnlock()

	if e.box == nil {
		return nil, false
	}
	if ob, ok := e.box.Outbound().Outbound("node-" + nodeID); ok {
		return ob, true
	}
	if e.box.Endpoint() != nil {
		if ep, ok := e.box.Endpoint().Get("node-" + nodeID); ok {
			return ep, true
		}
	}
	cleanID := strings.TrimPrefix(nodeID, "node-")
	if ob, ok := e.box.Outbound().Outbound("node-" + cleanID); ok {
		return ob, true
	}
	if e.box.Endpoint() != nil {
		if ep, ok := e.box.Endpoint().Get("node-" + cleanID); ok {
			return ep, true
		}
	}
	if ob, ok := e.box.Outbound().Outbound(nodeID); ok {
		return ob, true
	}
	if e.box.Endpoint() != nil {
		if ep, ok := e.box.Endpoint().Get(nodeID); ok {
			return ep, true
		}
	}
	return nil, false
}

// ResolveWarpDomain resolves domain destinations inside the tunnel for static explicit-endpoint
// WireGuard WARP outbounds so domains do not fall back to dnsRouter/host resolvers.
func (e *Engine) ResolveWarpDomain(ctx context.Context, nodeID string, ob adapter.Outbound, dest M.Socksaddr) (M.Socksaddr, error) {
	if !dest.IsDomain() {
		return dest, nil
	}
	cleanID := strings.TrimPrefix(nodeID, "node-")
	if !e.isWarpNode(cleanID) {
		return dest, nil
	}
	_, isMasque := common.Cast[*warpMasqueOutbound](ob)
	_, isAutoWG := common.Cast[*warpAutoWireGuardOutbound](ob)
	if isMasque || isAutoWG {
		return dest, nil
	}
	e.mu.RLock()
	boxCtx := e.boxCtx
	e.mu.RUnlock()
	rCtx, rCancel := deriveLifecycleContext(ctx, boxCtx, 0)
	ip, rErr := resolveWarpDomainViaDoH(rCtx, e, boxCtx, "node-"+cleanID, e.IsChainedWarp(cleanID), ob, dest.Fqdn, true, true)
	rCancel()
	if rErr != nil {
		return dest, rErr
	}
	return M.SocksaddrFrom(ip, dest.Port), nil
}

func (e *Engine) resetWarpRemoteDoHTransport(warpOutboundTag string) {
	if e == nil {
		return
	}
	e.mu.RLock()
	boxCtx := e.boxCtx
	e.mu.RUnlock()
	if boxCtx == nil {
		return
	}
	transportMgr := service.FromContext[adapter.DNSTransportManager](boxCtx)
	if transportMgr == nil {
		return
	}
	baseTag := strings.TrimPrefix(warpOutboundTag, "wg-")
	for _, tag := range []string{
		remoteDoHTagForOutbound(baseTag),
		remoteDoHTagForOutbound(warpOutboundTag),
	} {
		if tr, ok := transportMgr.Transport(tag); ok && tr != nil {
			tr.Reset()
		}
		if baseTag == warpOutboundTag {
			break
		}
	}
}

// DialNode dials a destination address through the specified node outbound.
func (e *Engine) DialNode(ctx context.Context, nodeID string, network, addr string) (net.Conn, error) {
	ob, ok := e.GetOutbound(nodeID)
	if !ok {
		return nil, fmt.Errorf("outbound not found for node %s", nodeID)
	}
	dest := M.ParseSocksaddr(addr)
	if !dest.IsValid() {
		return nil, fmt.Errorf("invalid destination addr %q", addr)
	}
	if e.blocker != nil && dest.IsDomain() && e.blocker.ShouldBlock(dest.Fqdn) {
		return nil, syscall.EPERM
	}
	isWarp := e.isWarpNode(nodeID)
	var err error
	if isWarp {
		dest, err = e.ResolveWarpDomain(ctx, nodeID, ob, dest)
	}
	var conn net.Conn
	if err == nil {
		conn, err = ob.DialContext(ctx, network, dest)
	}
	if err != nil && isWarp {
		if (ctx != nil && errors.Is(ctx.Err(), context.Canceled)) || errors.Is(err, context.Canceled) || errors.Is(err, warp.ErrNoDNSRecords) {
			return nil, err
		}
		errLower := strings.ToLower(err.Error())
		if !strings.Contains(errLower, "warp server") &&
			(strings.Contains(errLower, "not registered") ||
				strings.Contains(errLower, "凭证未注册") ||
				strings.Contains(errLower, "detour outbound") ||
				strings.Contains(errLower, "masque") ||
				strings.Contains(errLower, "wireguard")) {
			ep := e.getWarpEndpoint(nodeID)
			return nil, fmt.Errorf("warp server (%s) connection failed: %w", ep, err)
		}
	}
	return conn, err
}

// ListenNodePacket opens a direct UDP PacketConn through the specified node outbound,
// bypassing pool routing and TUN DNS hijacking for active UDP capability probing.
func (e *Engine) ListenNodePacket(ctx context.Context, nodeID string, addr string) (net.PacketConn, error) {
	ob, ok := e.GetOutbound(nodeID)
	if !ok {
		return nil, fmt.Errorf("outbound not found for node %s", nodeID)
	}
	if !outboundSupportsUDP(ob) {
		return nil, errors.New("network udp is not supported")
	}
	dest := M.ParseSocksaddr(addr)
	if !dest.IsValid() {
		return nil, fmt.Errorf("invalid destination addr %q", addr)
	}
	isWarp := e.isWarpNode(nodeID)
	var err error
	if isWarp {
		dest, err = e.ResolveWarpDomain(ctx, nodeID, ob, dest)
		if err != nil {
			return nil, err
		}
	}
	return ob.ListenPacket(ctx, dest)
}

// IsWarpNode reports whether nodeID is a standalone WARP node or has chained WARP enabled.
func (e *Engine) IsWarpNode(nodeID string) bool {
	return e.isWarpNode(nodeID)
}

// GetNodeIPv6Mode returns the manual IPv6Mode override configured for nodeID.
func (e *Engine) GetNodeIPv6Mode(nodeID string) string {
	cleanID := strings.TrimPrefix(nodeID, "node-")
	e.mu.RLock()
	defer e.mu.RUnlock()
	for _, svc := range e.services {
		if svc.ID == cleanID {
			return svc.EffectiveIPv6Mode()
		}
	}
	return config.IPv6ModeAuto
}

// GetNodeUDPMode returns the manual UDPMode override configured for nodeID.
func (e *Engine) GetNodeUDPMode(nodeID string) string {
	cleanID := strings.TrimPrefix(nodeID, "node-")
	e.mu.RLock()
	defer e.mu.RUnlock()
	for _, svc := range e.services {
		if svc.ID == cleanID {
			return svc.EffectiveUDPMode()
		}
	}
	return config.UDPModeAuto
}

// IsStaticTCPOnly reports whether nodeID uses a protocol that cannot forward UDP by design
// (NaiveProxy / HTTP without WARP chaining).
func (e *Engine) IsStaticTCPOnly(nodeID string) bool {
	cleanID := strings.TrimPrefix(nodeID, "node-")
	if cleanID == config.BuiltinWarpServiceID {
		return false
	}
	e.mu.RLock()
	defer e.mu.RUnlock()
	for _, svc := range e.services {
		if svc.ID == cleanID {
			return svc.IsStaticTCPOnly()
		}
	}
	return false
}

// IsChainedWarp reports whether nodeID is a chained WARP companion node detouring through a proxy node.
func (e *Engine) IsChainedWarp(nodeID string) bool {
	return e.isChainedWarpNode(nodeID)
}

func (e *Engine) isWarpNode(nodeID string) bool {
	cleanID := strings.TrimPrefix(nodeID, "node-")
	if cleanID == config.BuiltinWarpServiceID {
		return true
	}
	e.mu.RLock()
	defer e.mu.RUnlock()
	for _, svc := range e.services {
		if svc.ID == cleanID {
			return svc.EffectiveProtocol() == config.ProtoWARP || svc.HasInlineWARP()
		}
	}
	return false
}

func (e *Engine) isChainedWarpNode(nodeID string) bool {
	cleanID := strings.TrimPrefix(nodeID, "node-")
	if cleanID == config.BuiltinWarpServiceID {
		return false
	}
	e.mu.RLock()
	defer e.mu.RUnlock()
	for _, svc := range e.services {
		if svc.ID == cleanID {
			return svc.IsCompanionWarp() || svc.HasInlineWARP()
		}
	}
	return false
}

func (e *Engine) getWarpEndpoint(nodeID string) string {
	cleanID := strings.TrimPrefix(nodeID, "node-")
	if ob, ok := e.GetOutbound(cleanID); ok {
		type activeEndpointProvider interface {
			ActiveEndpoint() string
		}
		if p, ok := common.Cast[activeEndpointProvider](ob); ok {
			if ep := strings.TrimSpace(p.ActiveEndpoint()); ep != "" {
				return ep
			}
		}
	}
	e.mu.RLock()
	defer e.mu.RUnlock()
	for _, svc := range e.services {
		if svc.ID == cleanID {
			mode := ResolveServiceWarpMode(svc, e.cloudflareConfig)
			if ep := resolveExplicitWarpEndpoint(svc, e.cloudflareConfig, mode); ep != "" {
				return ep
			}
			return "auto"
		}
	}
	if e.cloudflareConfig != nil && strings.TrimSpace(e.cloudflareConfig.CleanIP) != "" {
		host, port := e.cloudflareConfig.ResolveEndpoint(warp.ModeAuto)
		return net.JoinHostPort(host, strconv.Itoa(port))
	}
	return "auto"
}

// IsSidecar implements NodeProvider.
func (e *Engine) IsSidecar(nodeID string) bool {
	cleanID := strings.TrimPrefix(nodeID, "node-")
	e.mu.RLock()
	defer e.mu.RUnlock()
	for _, svc := range e.services {
		if svc.ID == cleanID {
			if isSidecarService(svc) {
				return true
			}
			if svc.EffectiveKind() == config.KindExternalProxy && svc.ExternalURI != "" {
				if u, err := url.Parse(svc.ExternalURI); err == nil {
					host := strings.ToLower(strings.TrimSpace(u.Hostname()))
					if host == "127.0.0.1" || host == "localhost" || host == "::1" {
						return true
					}
				}
			}
			return false
		}
	}
	return false
}

// GetNodeName returns the friendly name of a node by ID or tag, implementing NodeProvider.
// For companion WARP nodes, it returns the parent node's base name so chain formatters
// can append " -> WARP" cleanly without duplicating the suffix.
func (e *Engine) GetNodeName(nodeID string) string {
	cleanID := strings.TrimPrefix(nodeID, "node-")
	e.mu.RLock()
	defer e.mu.RUnlock()
	for _, svc := range e.services {
		if svc.ID == cleanID {
			if svc.IsCompanionWarp() {
				for _, parent := range e.services {
					if parent.ID == svc.DetourServiceID && parent.Name != "" {
						return parent.Name
					}
				}
				return strings.TrimSuffix(svc.Name, " · WARP")
			}
			if svc.Name != "" {
				return svc.Name
			}
			return cleanID
		}
	}
	return cleanID
}

// extractNodeExcludeAddresses extracts IP addresses from ALL nodes (both native and sidecar) as CIDR strings
// to populate route_exclude_address, preventing node routing loops through sing-tun.
func extractNodeExcludeAddresses(services []config.Service, resolver func(host string) []net.IP) []string {
	var results []string
	seen := make(map[string]bool)
	var mu sync.Mutex

	addIP := func(ip net.IP) {
		var cidr string
		if ip4 := ip.To4(); ip4 != nil {
			cidr = ip4.String() + "/32"
		} else if ip16 := ip.To16(); ip16 != nil {
			cidr = ip16.String() + "/128"
		}
		if cidr != "" {
			mu.Lock()
			if !seen[cidr] {
				seen[cidr] = true
				results = append(results, cidr)
			}
			mu.Unlock()
		}
	}

	var pendingHosts []string
	seenHosts := make(map[string]bool)

	addHost := func(host string) {
		host = strings.TrimSpace(host)
		if host == "" {
			return
		}
		host = strings.TrimPrefix(host, "[")
		host = strings.TrimSuffix(host, "]")
		if ip := net.ParseIP(host); ip != nil {
			addIP(ip)
			return
		}
		lower := strings.ToLower(host)
		if !seenHosts[lower] {
			seenHosts[lower] = true
			pendingHosts = append(pendingHosts, host)
		}
	}

	for _, svc := range services {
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
		if svc.WARPConfig != nil && svc.WARPConfig.Endpoint != "" {
			addHost(svc.WARPConfig.Endpoint)
		}
	}

	if resolver != nil && len(pendingHosts) > 0 {
		var wg sync.WaitGroup
		sem := make(chan struct{}, 8)
		for _, host := range pendingHosts {
			wg.Add(1)
			go func(h string) {
				defer wg.Done()
				sem <- struct{}{}
				defer func() { <-sem }()
				for _, ip := range resolver(h) {
					addIP(ip)
				}
			}(host)
		}
		wg.Wait()
	}

	return results
}

func defaultNodeIPResolver() func(host string) []net.IP {
	var cacheMu sync.Mutex
	cache := make(map[string][]net.IP)
	return func(h string) []net.IP {
		key := strings.ToLower(strings.TrimSpace(h))
		cacheMu.Lock()
		if ips, ok := cache[key]; ok {
			cacheMu.Unlock()
			return ips
		}
		cacheMu.Unlock()

		ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
		defer cancel()
		ips, _ := net.DefaultResolver.LookupIP(ctx, "ip", h)
		if len(ips) == 0 {
			fallbackServers := []string{"223.5.5.5:53", "[2400:3200::1]:53"}
			if warp.IsIPv6OnlyHost() {
				fallbackServers = []string{"[2400:3200::1]:53"}
			}
			for _, srvAddr := range fallbackServers {
				r := &net.Resolver{
					PreferGo: true,
					Dial: func(ctx context.Context, network, address string) (net.Conn, error) {
						d := net.Dialer{Timeout: 1000 * time.Millisecond}
						return d.DialContext(ctx, "udp", srvAddr)
					},
				}
				if found, _ := r.LookupIP(ctx, "ip", h); len(found) > 0 {
					ips = found
					break
				}
			}
		}

		cacheMu.Lock()
		cache[key] = ips
		cacheMu.Unlock()
		return ips
	}
}

func resolveNodeExcludes(opts EngineOptions) []string {
	resolver := opts.NodeIPResolver
	if resolver == nil {
		base := defaultNodeIPResolver()
		resolver = func(h string) []net.IP {
			if tailnet.IsTailnetHostname(opts.TailnetMode, h, opts.TailnetMagicDNSSuffix) {
				if len(opts.TailnetHostRecords) > 0 {
					norm := tailnet.NormalizeHost(h)
					rawIPs := opts.TailnetHostRecords[norm]
					if len(rawIPs) == 0 && !strings.Contains(norm, ".") {
						if sfx := tailnet.NormalizeHost(opts.TailnetMagicDNSSuffix); sfx != "" {
							rawIPs = opts.TailnetHostRecords[norm+"."+sfx]
						}
					}
					var parsed []net.IP
					for _, rawIP := range rawIPs {
						if ip := net.ParseIP(strings.TrimSpace(rawIP)); ip != nil {
							parsed = append(parsed, ip)
						}
					}
					if len(parsed) > 0 {
						return parsed
					}
				}
				return nil
			}
			return base(h)
		}
	}
	raw := extractNodeExcludeAddresses(opts.Services, resolver)
	if opts.TailnetMode != tailnet.ModeHost && opts.TailnetMode != tailnet.ModeEmbedded {
		return raw
	}
	filtered := make([]string, 0, len(raw))
	for _, exc := range raw {
		if tailnet.IsTailnetIPString(exc) {
			continue
		}
		filtered = append(filtered, exc)
	}
	return filtered
}

func tailnetDomainSuffixes(opts EngineOptions) []string {
	suffixes := []string{"ts.net"}
	if sfx := tailnet.NormalizeHost(opts.TailnetMagicDNSSuffix); sfx != "" && sfx != "ts.net" {
		suffixes = append(suffixes, sfx)
	}
	return suffixes
}

func buildTailnetRouteRules(opts EngineOptions) []map[string]any {
	var rules []map[string]any
	if opts.TailnetMode == tailnet.ModeHost {
		var tailnetCIDRs []string
		seen := make(map[string]bool)
		addCIDR := func(c string) {
			c = strings.TrimSpace(c)
			if c == "" || c == "0.0.0.0/0" || c == "::/0" || seen[c] {
				return
			}
			seen[c] = true
			tailnetCIDRs = append(tailnetCIDRs, c)
		}
		for _, c := range tailnet.DefaultTailnetSubnets {
			addCIDR(c)
		}
		for _, c := range opts.TailnetHostExcludes {
			addCIDR(c)
		}
		addCIDR("100.100.100.100/32")
		if len(tailnetCIDRs) > 0 {
			rules = append(rules, map[string]any{
				"ip_cidr":  tailnetCIDRs,
				"outbound": "tailnet-direct",
			})
		}
		rules = append(rules, map[string]any{
			"domain_suffix": tailnetDomainSuffixes(opts),
			"outbound":      "tailnet-direct",
		})
		rules = append(rules, map[string]any{
			"domain_regex": []string{`^[^.]+$`},
			"outbound":     "tailnet-direct",
		})
	} else if opts.TailnetMode == tailnet.ModeEmbedded && opts.TailnetConfig != nil {
		rules = append(rules, map[string]any{
			"domain_suffix": tailnetDomainSuffixes(opts),
			"outbound":      "tailscale-ep",
		})
		rules = append(rules, map[string]any{
			"domain_regex": []string{`^[^.]+$`},
			"outbound":     "tailscale-ep",
		})
		rules = append(rules, map[string]any{
			"ip_cidr":  append([]string{}, tailnet.DefaultTailnetSubnets...),
			"outbound": "tailscale-ep",
		})
	}
	return rules
}

func resolveFinalPoolSpec(opts EngineOptions) poolSpec {
	if opts.FinalRoute.Type != "" || len(opts.FinalRoute.Targets) > 0 {
		return resolvePoolSpec(opts.FinalRoute, opts.TailnetMode)
	}
	if opts.FinalAction != "" {
		fa := strings.TrimSpace(opts.FinalAction)
		if strings.EqualFold(fa, string(routing.ActionWarp)) {
			return resolvePoolSpec(routing.NewWarpTargetAction(), opts.TailnetMode)
		} else if strings.HasPrefix(strings.ToUpper(fa), "PROXY_TAG:") {
			tag := strings.TrimSpace(fa[len("PROXY_TAG:"):])
			if tag != "" {
				var tags []string
				for _, part := range strings.Split(tag, ",") {
					if p := strings.TrimSpace(part); p != "" {
						tags = append(tags, p)
					}
				}
				return resolvePoolSpec(routing.RouteAction{Type: routing.ActionProxyTag, Tags: tags}, opts.TailnetMode)
			}
			return poolSpec{OutboundTag: "PROXY_POOL", IsPool: true}
		} else if strings.HasPrefix(fa, "node-") {
			return resolvePoolSpec(routing.RouteAction{
				Type:      routing.ActionProxyService,
				ServiceID: strings.TrimPrefix(fa, "node-"),
			}, opts.TailnetMode)
		} else if strings.EqualFold(fa, "proxy") || strings.EqualFold(fa, "proxy_pool") || strings.EqualFold(fa, "proxy_tag") || strings.EqualFold(fa, "proxy_service") {
			return poolSpec{OutboundTag: "PROXY_POOL", IsPool: true}
		} else if strings.EqualFold(fa, "block") {
			return poolSpec{OutboundTag: "block"}
		}
	}
	return poolSpec{OutboundTag: "direct"}
}

func resolveFinalOutbound(opts EngineOptions) string {
	return resolveFinalPoolSpec(opts).OutboundTag
}

// collectDoHBootstrapDomains returns the hostnames of the DNS servers themselves
// (domestic DoH and bootstrap DNS). These must stay on bootstrap-dns: a server
// cannot resolve its own address through itself.
func collectDoHBootstrapDomains(opts EngineOptions) map[string]bool {
	set := make(map[string]bool)
	add := func(raw string) {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			return
		}
		if u, err := url.Parse(raw); err == nil && u.Hostname() != "" {
			raw = u.Hostname()
		} else if host, _, err := net.SplitHostPort(raw); err == nil {
			raw = host
		}
		raw = tailnet.NormalizeHost(raw)
		if raw != "" && net.ParseIP(raw) == nil {
			set[raw] = true
		}
	}
	for _, ep := range opts.DomesticDoH {
		add(ep)
	}
	for _, ep := range opts.BootstrapDNS {
		add(ep)
	}
	return set
}

func collectAllBootstrapDomains(opts EngineOptions) []string {
	bootstrapDomainSet := make(map[string]bool)
	addDomain := func(raw string) {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			return
		}
		if u, err := url.Parse(raw); err == nil && u.Hostname() != "" {
			raw = u.Hostname()
		} else if host, _, err := net.SplitHostPort(raw); err == nil {
			raw = host
		}
		raw = tailnet.NormalizeHost(raw)
		if raw != "" && net.ParseIP(raw) == nil && !tailnet.IsTailnetHostname(opts.TailnetMode, raw, opts.TailnetMagicDNSSuffix) {
			bootstrapDomainSet[raw] = true
		}
	}

	for _, d := range opts.BootstrapDomains {
		addDomain(d)
	}
	for _, svc := range opts.Services {
		if svc.Server != "" {
			addDomain(svc.Server)
		}
		for _, proxyURI := range svc.Proxies {
			addDomain(proxyURI)
		}
		if svc.ExternalURI != "" {
			addDomain(svc.ExternalURI)
		}
	}
	for _, ep := range opts.DomesticDoH {
		addDomain(ep)
	}
	for _, ep := range opts.BootstrapDNS {
		addDomain(ep)
	}
	var allBootstrapDomains []string
	for d := range bootstrapDomainSet {
		allBootstrapDomains = append(allBootstrapDomains, d)
	}
	sort.Strings(allBootstrapDomains)
	return allBootstrapDomains
}

func loopbackInterfaceName() string {
	switch runtime.GOOS {
	case "darwin":
		return "lo0"
	case "linux":
		return "lo"
	default:
		return ""
	}
}

func collectRuleSetTags(opts EngineOptions) (siteTags, ipTags []string) {
	for _, r := range opts.Rules {
		if !r.Enabled {
			continue
		}
		for _, gs := range r.GeoSite {
			cleanGS := strings.ToLower(strings.TrimSpace(gs))
			if opts.Blocker != nil && cleanGS == "category-ads-all" {
				continue
			}
			siteTags = append(siteTags, gs)
		}
		ipTags = append(ipTags, r.GeoIP...)
	}
	return siteTags, ipTags
}

func buildInboundsConfig(opts EngineOptions, host string, port int) []map[string]any {
	inbounds := []map[string]any{
		{
			"type":        "mixed",
			"tag":         "mixed-in",
			"listen":      host,
			"listen_port": port,
		},
	}

	isWildcardHost := host == "" || host == "0.0.0.0" || host == "::"
	if !isWildcardHost && opts.TailnetConfig != nil && opts.TailnetConfig.ExposeMixedPort {
		inbounds = append(inbounds, map[string]any{
			"type":        "mixed",
			"tag":         "tailnet-mixed-in",
			"listen":      "::",
			"listen_port": port,
		})
	}

	if opts.CloudflareConfig != nil && opts.CloudflareConfig.Tunnel.Enabled && strings.TrimSpace(opts.CloudflareConfig.Tunnel.Token) != "" {
		tunnelIn := map[string]any{
			"type":  "cloudflared",
			"tag":   "cloudflare-tunnel-in",
			"token": strings.TrimSpace(opts.CloudflareConfig.Tunnel.Token),
		}
		if proto := strings.ToLower(strings.TrimSpace(opts.CloudflareConfig.Tunnel.Protocol)); proto != "" && proto != "auto" {
			tunnelIn["protocol"] = proto
		}
		if opts.CloudflareConfig.Tunnel.HAConnections > 0 {
			tunnelIn["ha_connections"] = opts.CloudflareConfig.Tunnel.HAConnections
		}
		if opts.CloudflareConfig.Tunnel.PostQuantum {
			tunnelIn["post_quantum"] = true
		}
		inbounds = append(inbounds, tunnelIn)
	}

	if opts.TrafficMode == "tun" {
		tunAddrs := opts.TunAddresses
		if len(tunAddrs) == 0 {
			tunAddrs = []string{tunhelper.TunIPv4Prefix, tunhelper.TunIPv6Prefix}
		}
		mtu := opts.TunMTU
		if mtu <= 0 {
			mtu = tunhelper.DefaultTunMTU
		}
		isWindows := runtime.GOOS == "windows"
		tunIn := map[string]any{
			"type":         "tun",
			"tag":          "tun-in",
			"address":      tunAddrs,
			"mtu":          mtu,
			"auto_route":   isWindows,
			"strict_route": isWindows,
			"stack":        "system",
			"dns_address":  []string{tunhelper.DNSAddress, tunhelper.DNSAddressV6},
		}
		if isWindows {
			// On Windows, setting dns_mode to "hijack" combined with strict_route installs
			// WFP (Windows Filtering Platform) filters to block non-TUN port 53 outbound queries,
			// preventing SMHNR (Smart Multi-Homed Name Resolution) from leaking DNS queries to
			// other physical or virtual network adapters.
			tunIn["dns_mode"] = "hijack"
		}
		if opts.TunInterface != "" {
			tunIn["interface_name"] = opts.TunInterface
		}
		excludes := resolveNodeExcludes(opts)
		// Exclude loopback addresses from TUN capture so 127.0.0.1 and ::1 are never trapped in TUN
		excludes = append(excludes, "127.0.0.0/8", "::1/128")
		// Exclude Cloudflare WARP Anycast endpoints so local WARP clients do not loop into TUN
		excludes = append(excludes, warp.AnycastBypassCIDRs()...)
		if opts.TailnetMode == tailnet.ModeHost {
			tailnetExcludes := append([]string{}, tailnet.DefaultTailnetSubnets...)
			tailnetExcludes = append(tailnetExcludes, opts.TailnetHostExcludes...)
			tailnetExcludes = append(tailnetExcludes, "100.100.100.100/32")
			for _, te := range tailnetExcludes {
				te = strings.TrimSpace(te)
				if te != "" && te != "0.0.0.0/0" && te != "::/0" {
					excludes = append(excludes, te)
				}
			}
		}
		if len(excludes) > 0 {
			tunIn["route_exclude_address"] = excludes
		}
		inbounds = append(inbounds, tunIn)
	}

	if opts.DualStackLoopback && host == "127.0.0.1" && !(opts.TailnetConfig != nil && opts.TailnetConfig.ExposeMixedPort) {
		inbounds = append(inbounds, map[string]any{
			"type":        "mixed",
			"tag":         "mixed-in-v6",
			"listen":      "::1",
			"listen_port": port,
		})
	}
	return inbounds
}

func buildOutboundsConfig(opts EngineOptions, finalOutbound string, allocatedPorts map[string]int) ([]map[string]any, error) {
	// Outbound interface selection is left to route.auto_detect_interface, which
	// follows network changes (Wi-Fi/Ethernet switch, wake) instead of a stale bind.
	directOut := map[string]any{
		"type": "direct",
		"tag":  "direct",
	}

	loopbackOut := map[string]any{
		"type": "direct",
		"tag":  "loopback-direct",
	}
	if ifName := loopbackInterfaceName(); ifName != "" {
		loopbackOut["bind_interface"] = ifName
	}

	tailnetHostIf := strings.TrimSpace(opts.TailnetHostInterface)
	if tailnetHostIf == "" {
		tailnetHostIf = tailnet.DetectHostInterface()
	}

	tailnetDirectOut := map[string]any{
		"type": "direct",
		"tag":  "tailnet-direct",
		// A non-zero dial option keeps this outbound from being "empty", otherwise it
		// cannot be used as a DNS server detour (tailscale-host-dns).
		"connect_timeout": "10s",
	}
	if tailnetHostIf != "" {
		tailnetDirectOut["bind_interface"] = tailnetHostIf
	}

	outbounds := []map[string]any{
		directOut,
		loopbackOut,
		tailnetDirectOut,
		{
			"type": "block",
			"tag":  "block",
		},
		{
			"type": "pool",
			"tag":  "PROXY_POOL",
		},
	}

	poolOutboundSet := map[string]bool{"PROXY_POOL": true}
	ensurePoolSpec := func(spec poolSpec) {
		if !spec.IsPool || spec.OutboundTag == "" || poolOutboundSet[spec.OutboundTag] {
			return
		}
		poolOutboundSet[spec.OutboundTag] = true
		ob := map[string]any{
			"type": "pool",
			"tag":  spec.OutboundTag,
		}
		if spec.PoolTag != "" {
			ob["pool_tag"] = spec.PoolTag
		}
		if len(spec.Targets) > 0 {
			ob["targets"] = spec.Targets
		}
		if spec.DispatchPolicy != "" && spec.DispatchPolicy != routing.DispatchSmart {
			ob["dispatch_policy"] = spec.DispatchPolicy
		}
		if spec.FallbackToPool {
			ob["fallback_to_pool"] = true
		}
		outbounds = append(outbounds, ob)
	}
	ensurePoolTag := func(t string) {
		t = strings.TrimSpace(t)
		if t == "" {
			return
		}
		ensurePoolSpec(poolSpec{
			OutboundTag: "PROXY_TAG:" + t,
			PoolTag:     t,
			IsPool:      true,
		})
	}
	for _, svc := range opts.Services {
		for _, t := range svc.Tags {
			ensurePoolTag(t)
		}
	}
	for _, r := range opts.Rules {
		for _, t := range r.Action.GetTags() {
			ensurePoolTag(t)
		}
		ensurePoolSpec(resolvePoolSpec(r.Action, opts.TailnetMode))
	}
	for _, t := range opts.FinalRoute.GetTags() {
		ensurePoolTag(t)
	}
	ensurePoolSpec(resolveFinalPoolSpec(opts))
	if strings.HasPrefix(finalOutbound, "PROXY_TAG:") {
		ensurePoolTag(strings.TrimPrefix(finalOutbound, "PROXY_TAG:"))
	}

	// Node outbounds
	services := config.ExpandCompanionWarpServices(opts.Services)
	byID := make(map[string]config.Service, len(services))
	for _, s := range services {
		byID[s.ID] = s
	}
	appendWarpOutbound := func(svc config.Service, outboundTag, detourTag string, tcpOnlyDetour bool) {
		if !tcpOnlyDetour && isWarpWireGuard(svc, opts.CloudflareConfig) {
			if resolveExplicitWarpEndpoint(svc, opts.CloudflareConfig, warp.ModeWireGuard) == "" {
				outbounds = append(outbounds, buildAutoWireGuardOutboundConfig(svc, opts.CloudflareConfig, outboundTag, detourTag))
			}
			// Explicit endpoints are handled in buildEndpointsConfig as WireGuard endpoint.
			return
		}
		outbounds = append(outbounds, buildMasqueOutboundConfig(svc, opts.CloudflareConfig, outboundTag, detourTag, tcpOnlyDetour))
	}
	for _, svc := range services {
		if svc.EffectiveProtocol() == config.ProtoWARP {
			detourTag := ""
			tcpOnlyDetour := false
			if svc.IsCompanionWarp() {
				parent, ok := byID[svc.DetourServiceID]
				if !ok {
					continue
				}
				if isSidecarService(parent) {
					allocPort, _ := resolveSidecarPort(parent, allocatedPorts)
					if allocPort <= 0 {
						continue
					}
				}
				detourTag = "node-" + parent.ID
				tcpOnlyDetour = parent.IsTCPOnlyProxy()
			}
			appendWarpOutbound(svc, "node-"+svc.ID, detourTag, tcpOnlyDetour)
			continue
		}

		baseTag := "node-" + svc.ID
		if svc.HasInlineWARP() {
			baseTag = "raw-node-" + svc.ID
		}
		if isSidecarService(svc) {
			allocPort, hasAutoZero := resolveSidecarPort(svc, allocatedPorts)
			if allocPort <= 0 {
				if hasAutoZero {
					// Sidecar uses auto-allocated loopback port (:0) and is not currently running;
					// skip creating its outbound until it starts and allocates a concrete port.
					continue
				}
				return nil, fmt.Errorf("sidecar 节点 %q (%s) 缺少有效的本地监听端口，请检查配置或启动状态", svc.Name, svc.ID)
			}
			sidecarOb := map[string]any{
				"type":        "socks",
				"tag":         baseTag,
				"server":      "127.0.0.1",
				"server_port": allocPort,
			}
			if svc.IsTCPOnlyProxy() {
				sidecarOb["network"] = "tcp"
			}
			if ifName := loopbackInterfaceName(); ifName != "" {
				sidecarOb["bind_interface"] = ifName
			}
			outbounds = append(outbounds, sidecarOb)
		} else {
			nativeOb := buildNativeOutbound(svc)
			nativeOb["tag"] = baseTag
			ConfigureNativeOutboundTailnet(nativeOb, opts, tailnetHostIf)
			outbounds = append(outbounds, nativeOb)
		}
		if svc.HasInlineWARP() {
			appendWarpOutbound(svc, "node-"+svc.ID, baseTag, svc.IsTCPOnlyProxy())
		}
	}
	return outbounds, nil
}

func resolveSidecarPort(svc config.Service, allocatedPorts map[string]int) (port int, hasAutoZero bool) {
	if allocatedPorts != nil && allocatedPorts[svc.ID] > 0 {
		return allocatedPorts[svc.ID], false
	}
	if listen := svc.PrimaryListen(); listen != "" {
		if ep, err := config.ParseListenURI(listen); err == nil {
			if ep.Port > 0 {
				return ep.Port, false
			}
			return 0, true
		}
	}
	return 0, false
}

// ResolveServiceWarpMode returns the effective WARP transport mode for svc given globalCfg.
func ResolveServiceWarpMode(svc config.Service, globalCfg *warp.Config) warp.Mode {
	if svc.IsTCPOnlyProxy() {
		return warp.ModeMASQUE
	}
	isDirectWarp := svc.EffectiveProtocol() == config.ProtoWARP && !svc.IsCompanionWarp()
	if svc.WARPConfig != nil && svc.WARPConfig.Transport != "" {
		switch svc.WARPConfig.Transport {
		case config.WarpTransportWireGuard:
			return warp.ModeWireGuard
		case config.WarpTransportMasque:
			return warp.ModeMASQUE
		case config.WarpTransportAuto:
			// Legacy persisted "auto": preserve smart default per node role
			if isDirectWarp {
				if globalCfg != nil {
					return globalCfg.EffectiveDirectMode()
				}
				return warp.ModeMASQUE
			}
			if globalCfg != nil {
				return globalCfg.EffectiveChainedMode()
			}
			return warp.ModeWireGuard
		}
	}
	if isDirectWarp {
		if globalCfg != nil {
			return globalCfg.EffectiveDirectMode()
		}
		return warp.ModeMASQUE
	}
	if globalCfg != nil {
		return globalCfg.EffectiveChainedMode()
	}
	return warp.ModeWireGuard
}

func resolveServiceMasquePreferH2(svc config.Service, globalCfg *warp.Config) bool {
	if svc.WARPConfig != nil && svc.WARPConfig.MasquePreferH2 != nil {
		return *svc.WARPConfig.MasquePreferH2
	}
	if globalCfg != nil {
		return globalCfg.MasquePreferH2
	}
	return false
}

func isWarpWireGuard(svc config.Service, globalCfg *warp.Config) bool {
	if svc.IsTCPOnlyProxy() {
		return false
	}
	return ResolveServiceWarpMode(svc, globalCfg) == warp.ModeWireGuard
}

// resolveExplicitWarpEndpoint returns the explicitly configured WARP endpoint for svc.
// Global CleanIP/CleanPort applies ONLY to direct WARP nodes (ProtoWARP without DetourServiceID).
// Chained proxy+WARP companion nodes default to "" (runtime per-egress auto-selection)
// unless an explicit WARPConfig.Endpoint is configured.
func resolveExplicitWarpEndpoint(svc config.Service, globalCfg *warp.Config, mode warp.Mode) string {
	if svc.WARPConfig != nil && strings.TrimSpace(svc.WARPConfig.Endpoint) != "" {
		return strings.TrimSpace(svc.WARPConfig.Endpoint)
	}
	if svc.EffectiveProtocol() == config.ProtoWARP && !svc.IsCompanionWarp() && globalCfg != nil && strings.TrimSpace(globalCfg.CleanIP) != "" {
		host, port := globalCfg.ResolveEndpoint(mode)
		return net.JoinHostPort(host, strconv.Itoa(port))
	}
	return ""
}

func buildMasqueOutboundConfig(svc config.Service, globalCfg *warp.Config, tag, detour string, tcpOnlyDetour bool) map[string]any {
	endpoint := resolveExplicitWarpEndpoint(svc, globalCfg, warp.ModeMASQUE)

	privKey := ""
	certPEM := ""
	ipv4 := warp.DefaultIPv4
	ipv6 := warp.DefaultIPv6

	if svc.WARPConfig != nil {
		if svc.WARPConfig.PrivateKey != "" {
			privKey = svc.WARPConfig.PrivateKey
		}
		if svc.WARPConfig.AddressIPv4 != "" {
			ipv4 = svc.WARPConfig.AddressIPv4
		}
		if svc.WARPConfig.AddressIPv6 != "" {
			ipv6 = svc.WARPConfig.AddressIPv6
		}
	}

	if privKey == "" && globalCfg != nil {
		privKey = globalCfg.Account.MASQUEPrivateKey
		certPEM = globalCfg.Account.MASQUECertPEM
		if globalCfg.Account.MASQUEIPv4 != "" {
			ipv4 = globalCfg.Account.MASQUEIPv4
		} else if globalCfg.Account.IPv4 != "" {
			ipv4 = globalCfg.Account.IPv4
		}
		if globalCfg.Account.MASQUEIPv6 != "" {
			ipv6 = globalCfg.Account.MASQUEIPv6
		} else if globalCfg.Account.IPv6 != "" {
			ipv6 = globalCfg.Account.IPv6
		}
	}

	ob := map[string]any{
		"type":        "masque",
		"tag":         tag,
		"endpoint":    endpoint,
		"private_key": privKey,
		"cert_pem":    certPEM,
		"ipv4":        ipv4,
		"ipv6":        ipv6,
	}
	if detour != "" {
		ob["detour"] = detour
	} else {
		ob["tls_fragment"] = true
		ob["utls"] = true
	}
	if tcpOnlyDetour {
		ob["tcp_only_detour"] = true
	}
	if !tcpOnlyDetour && resolveServiceMasquePreferH2(svc, globalCfg) {
		ob["prefer_h2"] = true
	}
	return ob
}

func buildWireGuardEndpointConfig(svc config.Service, globalCfg *warp.Config, tag, detour string) map[string]any {
	peerHost := "162.159.192.1"
	peerPort := 2408
	if warp.IsIPv6OnlyHost() {
		peerHost = "2606:4700:d0::1"
	}
	if explicitEP := resolveExplicitWarpEndpoint(svc, globalCfg, warp.ModeWireGuard); explicitEP != "" {
		if h, pStr, err := net.SplitHostPort(explicitEP); err == nil {
			peerHost = h
			if p, err := strconv.Atoi(pStr); err == nil && p > 0 {
				peerPort = p
			}
		} else {
			peerHost = explicitEP
		}
	}
	peerHost = strings.Trim(strings.TrimSpace(peerHost), "[]")

	privKey := ""
	peerPubKey := warp.DefaultWireGuardPubKey
	reserved := []uint8{0, 0, 0}
	ipv4 := warp.DefaultIPv4
	ipv6 := warp.DefaultIPv6

	if svc.WARPConfig != nil {
		if svc.WARPConfig.PrivateKey != "" {
			privKey = svc.WARPConfig.PrivateKey
		}
		if svc.WARPConfig.PeerPubKey != "" {
			peerPubKey = svc.WARPConfig.PeerPubKey
		}
		if len(svc.WARPConfig.Reserved) == 3 {
			reserved = svc.WARPConfig.Reserved
		}
		if svc.WARPConfig.AddressIPv4 != "" {
			ipv4 = svc.WARPConfig.AddressIPv4
		}
		if svc.WARPConfig.AddressIPv6 != "" {
			ipv6 = svc.WARPConfig.AddressIPv6
		}
	}

	if privKey == "" && globalCfg != nil {
		privKey = globalCfg.Account.WGPrivateKey
		if globalCfg.Account.WGPeerPublicKey != "" {
			peerPubKey = globalCfg.Account.WGPeerPublicKey
		}
		if len(globalCfg.Account.Reserved) == 3 {
			reserved = globalCfg.Account.Reserved
		}
		if globalCfg.Account.IPv4 != "" {
			ipv4 = globalCfg.Account.IPv4
		}
		if globalCfg.Account.IPv6 != "" {
			ipv6 = globalCfg.Account.IPv6
		}
	}

	if privKey == "" {
		if priv, _, err := warp.GenerateWireGuardKeypair(); err == nil {
			privKey = priv
		}
	}

	ipv4Prefix := ipv4
	if !strings.Contains(ipv4Prefix, "/") {
		ipv4Prefix += "/32"
	}
	ipv6Prefix := ipv6
	if !strings.Contains(ipv6Prefix, "/") {
		ipv6Prefix += "/128"
	}

	ep := map[string]any{
		"type":        "wireguard",
		"tag":         tag,
		"address":     []string{ipv4Prefix, ipv6Prefix},
		"private_key": privKey,
		"mtu":         1280,
		"peers": []map[string]any{
			{
				"address":     peerHost,
				"port":        peerPort,
				"public_key":  peerPubKey,
				"allowed_ips": []string{"0.0.0.0/0", "::/0"},
				"reserved":    reserved,
			},
		},
	}
	if detour != "" {
		ep["detour"] = detour
	}
	if net.ParseIP(peerHost) == nil {
		ep["domain_resolver"] = "domestic-doh"
	}
	return ep
}

func buildAutoWireGuardOutboundConfig(svc config.Service, globalCfg *warp.Config, tag, detour string) map[string]any {
	privKey := ""
	peerPubKey := ""
	var reserved []uint8
	ipv4 := ""
	ipv6 := ""

	if svc.WARPConfig != nil {
		if svc.WARPConfig.PrivateKey != "" {
			privKey = svc.WARPConfig.PrivateKey
		}
		if svc.WARPConfig.PeerPubKey != "" {
			peerPubKey = svc.WARPConfig.PeerPubKey
		}
		if len(svc.WARPConfig.Reserved) == 3 {
			reserved = svc.WARPConfig.Reserved
		}
		if svc.WARPConfig.AddressIPv4 != "" {
			ipv4 = svc.WARPConfig.AddressIPv4
		}
		if svc.WARPConfig.AddressIPv6 != "" {
			ipv6 = svc.WARPConfig.AddressIPv6
		}
	}
	if privKey == "" && globalCfg != nil {
		privKey = globalCfg.Account.WGPrivateKey
		if peerPubKey == "" {
			peerPubKey = globalCfg.Account.WGPeerPublicKey
		}
		if len(reserved) != 3 && len(globalCfg.Account.Reserved) == 3 {
			reserved = globalCfg.Account.Reserved
		}
		if ipv4 == "" {
			ipv4 = globalCfg.Account.IPv4
		}
		if ipv6 == "" {
			ipv6 = globalCfg.Account.IPv6
		}
	}

	ob := map[string]any{
		"type":         "warp-wg-auto",
		"tag":          tag,
		"private_key":  privKey,
		"peer_pub_key": peerPubKey,
		"reserved":     reserved,
		"address_ipv4": ipv4,
		"address_ipv6": ipv6,
		"mtu":          uint32(warp.DefaultMTU),
	}
	if detour != "" {
		ob["detour"] = detour
	}
	return ob
}

func buildEndpointsConfig(opts EngineOptions) []map[string]any {
	var endpoints []map[string]any
	if opts.TailnetMode == tailnet.ModeEmbedded && opts.TailnetConfig != nil {
		stateDir := opts.StateDir
		if stateDir == "" {
			stateDir = "tsnet-state"
		} else {
			stateDir = filepath.Join(stateDir, "tsnet-state")
		}
		domainResolver := any("bootstrap-dns")
		_, directStrategy, proxyStrategy, hasSplitStrategy := resolveDNSStrategies(opts)
		if hasSplitStrategy && directStrategy != proxyStrategy && directStrategy != "" {
			domainResolver = map[string]any{
				"server":   "bootstrap-dns",
				"strategy": directStrategy,
			}
		}
		tsEp := map[string]any{
			"type":            "tailscale",
			"tag":             "tailscale-ep",
			"state_directory": stateDir,
			"domain_resolver": domainResolver,
		}
		if opts.TailnetConfig.AuthKey != "" {
			tsEp["auth_key"] = opts.TailnetConfig.AuthKey
		}
		if opts.TailnetConfig.ControlURL != "" {
			tsEp["control_url"] = opts.TailnetConfig.ControlURL
		}
		if opts.TailnetConfig.Hostname != "" {
			tsEp["hostname"] = opts.TailnetConfig.Hostname
		}
		if opts.TailnetConfig.AcceptRoutes {
			tsEp["accept_routes"] = true
		}
		if opts.TailnetConfig.ExitNode != "" {
			tsEp["exit_node"] = opts.TailnetConfig.ExitNode
		}
		if opts.TailnetConfig.AdvertiseExitNode {
			tsEp["advertise_exit_node"] = true
		}
		if len(opts.TailnetConfig.AdvertiseRoutes) > 0 {
			tsEp["advertise_routes"] = opts.TailnetConfig.AdvertiseRoutes
		}
		endpoints = append(endpoints, tsEp)
	}

	services := config.ExpandCompanionWarpServices(opts.Services)
	byID := make(map[string]config.Service, len(services))
	for _, s := range services {
		byID[s.ID] = s
	}
	for _, svc := range services {
		if svc.EffectiveProtocol() != config.ProtoWARP && !svc.HasInlineWARP() {
			continue
		}
		detour := ""
		if svc.IsCompanionWarp() {
			parent, ok := byID[svc.DetourServiceID]
			if !ok || parent.IsTCPOnlyProxy() {
				continue
			}
			if isSidecarService(parent) {
				allocPort, _ := resolveSidecarPort(parent, opts.AllocatedPorts)
				if allocPort <= 0 {
					continue
				}
			}
			detour = "node-" + parent.ID
		} else if svc.HasInlineWARP() {
			if svc.IsTCPOnlyProxy() {
				continue
			}
			if isSidecarService(svc) {
				allocPort, _ := resolveSidecarPort(svc, opts.AllocatedPorts)
				if allocPort <= 0 {
					continue
				}
			}
			detour = "raw-node-" + svc.ID
		}
		mode := ResolveServiceWarpMode(svc, opts.CloudflareConfig)
		if resolveExplicitWarpEndpoint(svc, opts.CloudflareConfig, warp.ModeWireGuard) != "" {
			if mode == warp.ModeWireGuard {
				wgEp := buildWireGuardEndpointConfig(svc, opts.CloudflareConfig, "node-"+svc.ID, detour)
				endpoints = append(endpoints, wgEp)
			}
		}
	}

	return endpoints
}

func isDomesticRule(r routing.Rule) bool {
	if r.ID == "preset-lan-direct" || r.ID == "preset-cn-direct" {
		return true
	}
	if r.Action.Type == routing.ActionDirect {
		return true
	}
	if r.Action.TargetsNode(config.BuiltinWarpServiceID) {
		for _, gs := range r.GeoSite {
			clean := strings.ToLower(strings.TrimSpace(gs))
			if clean == "cn" || clean == "geolocation-cn" || clean == "tld-cn" {
				return true
			}
		}
		for _, gi := range r.GeoIP {
			if strings.EqualFold(strings.TrimSpace(gi), "cn") {
				return true
			}
		}
	}
	return false
}

func isProxyOutboundTag(outboundTag string) bool {
	return outboundTag == "PROXY_POOL" ||
		strings.HasPrefix(outboundTag, "PROXY_TAG:") ||
		strings.HasPrefix(outboundTag, "POOL:") ||
		strings.HasPrefix(outboundTag, "node-")
}

func isHostIPv6Only(opts EngineOptions) bool {
	if opts.HostIPv6Only != nil {
		return *opts.HostIPv6Only
	}
	return warp.IsIPv6OnlyHost()
}

func buildDNSConfig(opts EngineOptions, finalOutbound string, allBootstrapDomains []string) map[string]any {
	hostIPv6Only := isHostIPv6Only(opts)
	bootstrapDNS := opts.BootstrapDNS
	if len(bootstrapDNS) == 0 {
		if hostIPv6Only {
			bootstrapDNS = DefaultBootstrapDNSV6
		} else {
			bootstrapDNS = DefaultBootstrapDNS
		}
	}
	domesticDoH := opts.DomesticDoH
	if len(domesticDoH) == 0 {
		if hostIPv6Only {
			domesticDoH = DefaultDomesticDoHV6
		} else {
			domesticDoH = DefaultDomesticDoH
		}
	}
	remoteDoH := opts.RemoteDoH
	if len(remoteDoH) == 0 {
		if hostIPv6Only {
			remoteDoH = DefaultRemoteDoHV6
		} else {
			remoteDoH = DefaultRemoteDoH
		}
	}

	remoteDoHDetour := "PROXY_POOL"
	if isProxyOutboundTag(finalOutbound) {
		remoteDoHDetour = finalOutbound
	}
	services := config.ExpandCompanionWarpServices(opts.Services)
	byID := make(map[string]config.Service, len(services))
	for _, s := range services {
		byID[s.ID] = s
	}
	hasPoolProxy := false
	for _, s := range services {
		if !s.IsBuiltinWarp() && !s.IsCompanionWarp() {
			hasPoolProxy = true
			break
		}
	}
	if !hasPoolProxy && remoteDoHDetour == "PROXY_POOL" {
		remoteDoHDetour = ""
	}

	// bootstrap-dns and domestic-doh intentionally have no detour: they use the default
	// dialer, which route.auto_detect_interface binds to the physical NIC. A detour to a
	// bare "direct" outbound is rejected by sing-box ("detour to an empty direct outbound
	// makes no sense"), which silently breaks every DNS lookup.
	dnsServers := []map[string]any{
		buildDNSServerMap("bootstrap-dns", bootstrapDNS[0], "", ""),
		buildDNSServerMap("domestic-doh", domesticDoH[0], "", "bootstrap-dns"),
		buildDNSServerMap("remote-doh", remoteDoH[0], remoteDoHDetour, "bootstrap-dns"),
		{
			"type": "hosts",
			"tag":  "local-dns",
		},
	}

	remoteDoHByOutbound := make(map[string]string)
	if remoteDoHDetour != "" {
		remoteDoHByOutbound[remoteDoHDetour] = "remote-doh"
	}
	ensureRemoteDoHForOutbound := func(outboundTag string) string {
		if outboundTag == "" || outboundTag == remoteDoHDetour || (remoteDoHDetour == "" && outboundTag == "PROXY_POOL") {
			return "remote-doh"
		}
		if existing, ok := remoteDoHByOutbound[outboundTag]; ok {
			return existing
		}
		tag := remoteDoHTagForOutbound(outboundTag)
		remoteDoHByOutbound[outboundTag] = tag
		dnsServers = append(dnsServers, buildDNSServerMap(tag, remoteDoH[0], outboundTag, "bootstrap-dns"))
		return tag
	}
	for _, svc := range services {
		if !svc.IsCompanionWarp() && !svc.HasInlineWARP() {
			continue
		}
		target := svc
		if svc.IsCompanionWarp() {
			if parent, ok := byID[svc.DetourServiceID]; ok {
				target = parent
			}
		}
		if isSidecarService(target) {
			allocPort, hasAutoZero := resolveSidecarPort(target, opts.AllocatedPorts)
			if allocPort <= 0 && hasAutoZero {
				continue
			}
		}
		ensureRemoteDoHForOutbound("node-" + svc.ID)
	}

	var dnsRules []map[string]any
	dnsRules = append(dnsRules, map[string]any{
		"domain":        []string{"localhost"},
		"domain_suffix": []string{".local", ".localhost"},
		"server":        "local-dns",
	})
	dnsRules = append(dnsRules, map[string]any{
		"domain":        []string{"connect.rom.miui.com", "cp.cloudflare.com"},
		"domain_suffix": []string{".miui.com", ".xiaomi.com", ".qualcomm.cn"},
		"server":        "domestic-doh",
	})
	// DNS server hostnames (domestic DoH / bootstrap) stay on bootstrap-dns since a server
	// cannot resolve itself. Proxy node domains go through domestic-doh, which is direct
	// (no detour), so resolving them never depends on the proxy.
	dohDomains := collectDoHBootstrapDomains(opts)
	var dohRuleDomains, nodeRuleDomains []string
	for _, d := range allBootstrapDomains {
		if dohDomains[d] {
			dohRuleDomains = append(dohRuleDomains, d)
		} else {
			nodeRuleDomains = append(nodeRuleDomains, d)
		}
	}
	if len(dohRuleDomains) > 0 {
		dnsRules = append(dnsRules, map[string]any{
			"domain": dohRuleDomains,
			"server": "bootstrap-dns",
		})
	}
	if len(nodeRuleDomains) > 0 {
		dnsRules = append(dnsRules, map[string]any{
			"domain": nodeRuleDomains,
			"server": "domestic-doh",
		})
	}
	if opts.TailnetMode == tailnet.ModeHost {
		dnsServers = append(dnsServers, map[string]any{
			"type":        "udp",
			"tag":         "tailscale-host-dns",
			"server":      "100.100.100.100",
			"server_port": 53,
			"detour":      "tailnet-direct",
		})
		dnsRules = append(dnsRules, map[string]any{
			"domain_suffix": tailnetDomainSuffixes(opts),
			"server":        "tailscale-host-dns",
		})
		// Match short names (single-label domain without dots, e.g. "nas", "debian") to MagicDNS
		dnsRules = append(dnsRules, map[string]any{
			"domain_regex": []string{`^[^.]+$`},
			"server":       "tailscale-host-dns",
		})
		// Reverse DNS for Tailscale CGNAT and ULA addresses
		dnsRules = append(dnsRules, map[string]any{
			"domain_suffix": []string{".100.in-addr.arpa", ".0.e.1.a.c.5.1.1.a.7.d.f.ip6.arpa"},
			"server":        "tailscale-host-dns",
		})
	} else if opts.TailnetMode == tailnet.ModeEmbedded && opts.TailnetConfig != nil {
		dnsServers = append(dnsServers, map[string]any{
			"type":     "tailscale",
			"tag":      "tailscale-dns",
			"endpoint": "tailscale-ep",
		})
		dnsRules = append(dnsRules, map[string]any{
			"domain_suffix": tailnetDomainSuffixes(opts),
			"server":        "tailscale-dns",
		})
		dnsRules = append(dnsRules, map[string]any{
			"domain_regex": []string{`^[^.]+$`},
			"server":       "tailscale-dns",
		})
	}

	// Build DNS rules aligned with user routing rules (ADR-0003, ADR-0007).
	// Custom rules are prioritized before preset rules.
	prioritizedUserRules := routing.PrioritizedRules(opts.Rules)
	for _, r := range prioritizedUserRules {
		if !r.Enabled {
			continue
		}

		var targetDNSServer string
		switch {
		case r.Action.Type == routing.ActionTailnet || r.Action.Type == routing.ActionTailnetExit:
			if opts.TailnetMode == tailnet.ModeHost {
				targetDNSServer = "tailscale-host-dns"
			} else {
				targetDNSServer = "tailscale-dns"
			}
		case r.Action.Type == routing.ActionBlock:
			targetDNSServer = ""
		case isDomesticRule(r):
			targetDNSServer = "domestic-doh"
		case r.Action.IsProxyAction():
			outTag := resolveRouteOutbound(r.Action, opts.TailnetMode)
			targetDNSServer = ensureRemoteDoHForOutbound(outTag)
		}

		if targetDNSServer == "" {
			continue
		}

		if len(r.DomainFull) > 0 || len(r.DomainSuffix) > 0 || len(r.DomainKeyword) > 0 {
			dr := map[string]any{"server": targetDNSServer}
			if len(r.DomainFull) > 0 {
				dr["domain"] = r.DomainFull
			}
			if len(r.DomainSuffix) > 0 {
				dr["domain_suffix"] = r.DomainSuffix
			}
			if len(r.DomainKeyword) > 0 {
				dr["domain_keyword"] = r.DomainKeyword
			}
			dnsRules = append(dnsRules, dr)
		}

		if len(r.GeoSite) > 0 {
			var rsets []string
			for _, gs := range r.GeoSite {
				cleanGS := strings.ToLower(strings.TrimSpace(gs))
				if opts.Blocker != nil && cleanGS == "category-ads-all" {
					continue
				}
				rsets = append(rsets, "geosite-"+cleanGS)
			}
			if len(rsets) > 0 {
				dnsRules = append(dnsRules, map[string]any{
					"rule_set": rsets,
					"server":   targetDNSServer,
				})
			}
		}
	}

	dnsFinal := "remote-doh"
	if finalOutbound == "direct" {
		dnsFinal = "domestic-doh"
	}

	globalStrategy, directStrategy, proxyStrategy, hasSplitStrategy := resolveDNSStrategies(opts)

	dnsMap := map[string]any{
		"servers":         dnsServers,
		"final":           dnsFinal,
		"reverse_mapping": true,
	}
	if !hasSplitStrategy || directStrategy == proxyStrategy {
		eff := globalStrategy
		if hasSplitStrategy {
			eff = directStrategy
		}
		if eff != "" {
			dnsMap["strategy"] = eff
		}
	} else {
		for _, rule := range dnsRules {
			srv, _ := rule["server"].(string)
			var ruleStrat string
			switch {
			case srv == "domestic-doh" || srv == "bootstrap-dns":
				ruleStrat = directStrategy
			case srv == "remote-doh" || strings.HasPrefix(srv, "remote-doh-"):
				ruleStrat = proxyStrategy
			}
			if ruleStrat != "" {
				rule["strategy"] = ruleStrat
			}
		}
		finalStrat := proxyStrategy
		if dnsFinal == "domestic-doh" {
			finalStrat = directStrategy
		}
		if finalStrat != "" {
			dnsRules = append(dnsRules, map[string]any{
				"domain_regex": []string{".*"},
				"server":       dnsFinal,
				"strategy":     finalStrat,
			})
		}
	}
	allIPv4Only := (!hasSplitStrategy && globalStrategy == "ipv4_only") ||
		(hasSplitStrategy && directStrategy == "ipv4_only" && proxyStrategy == "ipv4_only")
	if !allIPv4Only {
		for _, rule := range dnsRules {
			srv, _ := rule["server"].(string)
			if srv == "tailscale-host-dns" || srv == "tailscale-dns" || srv == "local-dns" {
				rule["strategy"] = "prefer_ipv4"
			}
		}
	}
	if opts.DNSOptimisticCache {
		dnsMap["optimistic"] = true
	}
	if len(dnsRules) > 0 {
		dnsMap["rules"] = dnsRules
	}
	return dnsMap
}

func resolveDNSStrategies(opts EngineOptions) (globalStrategy, directStrategy, proxyStrategy string, hasSplitStrategy bool) {
	globalStrategy = effectiveDNSStrategy(opts)
	hasSplitStrategy = strings.TrimSpace(opts.DirectDNSStrategy) != "" || strings.TrimSpace(opts.ProxyDNSStrategy) != ""
	directStrategy = effectiveSubDNSStrategy(opts.DirectDNSStrategy, globalStrategy)
	proxyStrategy = effectiveSubDNSStrategy(opts.ProxyDNSStrategy, globalStrategy)
	return globalStrategy, directStrategy, proxyStrategy, hasSplitStrategy
}

func effectiveDNSStrategy(opts EngineOptions) string {
	switch strings.ToLower(strings.TrimSpace(opts.DNSStrategy)) {
	case "ipv4_only", "prefer_ipv4", "prefer_ipv6", "ipv6_only":
		return strings.ToLower(strings.TrimSpace(opts.DNSStrategy))
	case "as_is", "default":
		return ""
	}
	if opts.PreferIPv4 {
		return "prefer_ipv4"
	}
	return ""
}

func effectiveSubDNSStrategy(override, globalStrategy string) string {
	switch strings.ToLower(strings.TrimSpace(override)) {
	case "ipv4_only", "prefer_ipv4", "prefer_ipv6", "ipv6_only":
		return strings.ToLower(strings.TrimSpace(override))
	case "as_is", "default":
		return ""
	default:
		return globalStrategy
	}
}

func buildRouteConfig(opts EngineOptions, finalOutbound string, allBootstrapDomains []string) map[string]any {
	cfg, _ := buildRouteConfigWithMeta(opts, finalOutbound, allBootstrapDomains)
	return cfg
}

func buildRouteConfigWithMeta(opts EngineOptions, finalOutbound string, allBootstrapDomains []string) (map[string]any, []RouteRuleMeta) {
	var singRules []map[string]any
	var ruleMetas []RouteRuleMeta

	addRule := func(rule map[string]any, meta RouteRuleMeta) {
		singRules = append(singRules, rule)
		ruleMetas = append(ruleMetas, meta)
	}

	actionMeta := RouteRuleMeta{Kind: "action"}
	lanMeta := RouteRuleMeta{LaneID: telemetry.LaneIDLANDirect, RuleName: "局域网直连", Kind: "lan"}
	tailnetMeta := RouteRuleMeta{LaneID: telemetry.LaneIDTailnet, RuleName: "Tailnet", Kind: "tailnet"}
	infraMeta := RouteRuleMeta{LaneID: "system-infra", RuleName: "Infrastructure", Kind: "infra"}

	// 0. Packet sniffing (ADR-0003, Item 8)
	if opts.TrafficMode == "tun" {
		addRule(map[string]any{
			"inbound": []string{"tun-in"},
			"action":  "sniff",
		}, actionMeta)
	}
	addRule(map[string]any{
		"ip_cidr": []string{"0.0.0.0/0", "::/0"},
		"action":  "sniff",
	}, actionMeta)

	// 0.1 DNS hijacking (ADR-0003, ADR-0004)
	addRule(map[string]any{
		"protocol": "dns",
		"action":   "hijack-dns",
	}, actionMeta)
	addRule(map[string]any{
		"port":   []int{53},
		"action": "hijack-dns",
	}, actionMeta)

	// 0.2 Ensure loopback traffic is routed to loopback-direct (bound to lo0) to avoid en0 binding (Errno 49)
	addRule(map[string]any{
		"ip_cidr":  []string{"127.0.0.0/8", "::1/128"},
		"outbound": "loopback-direct",
	}, lanMeta)
	addRule(map[string]any{
		"domain":        []string{"localhost"},
		"domain_suffix": []string{".local", ".localhost"},
		"outbound":      "loopback-direct",
	}, lanMeta)

	// 0.22 Tailnet traffic (CGNAT, MagicDNS domains/short names, advertised subnet routes) must match
	// before RFC1918/CGNAT direct rules (0.25) and node CIDR direct rules (0.3).
	for _, tr := range buildTailnetRouteRules(opts) {
		addRule(tr, tailnetMeta)
	}

	// 0.25 Ensure RFC1918 private / LAN traffic is always routed direct to protect local network services
	addRule(map[string]any{
		"ip_cidr": []string{
			"10.0.0.0/8",
			"172.16.0.0/12",
			"192.168.0.0/16",
			"169.254.0.0/16",
			"100.64.0.0/10",
			"fc00::/7",
			"fe80::/10",
		},
		"outbound": "direct",
	}, lanMeta)
	addRule(map[string]any{
		"domain_suffix": []string{".lan", ".internal", ".home.arpa"},
		"outbound":      "direct",
	}, lanMeta)

	// 0.3 Node Server IPs routed directly to guarantee sidecars (naive, xray) never loop into proxy pool
	var nodeCIDRs []string
	for _, exc := range resolveNodeExcludes(opts) {
		if !strings.HasPrefix(exc, "127.") && exc != "::1/128" {
			nodeCIDRs = append(nodeCIDRs, exc)
		}
	}
	if len(nodeCIDRs) > 0 {
		addRule(map[string]any{
			"ip_cidr":  nodeCIDRs,
			"outbound": "direct",
		}, infraMeta)
	}

	// 0.4 Cloudflare WARP Anycast endpoints routed directly to prevent local WARP routing loops
	addRule(map[string]any{
		"ip_cidr":  warp.AnycastBypassCIDRs(),
		"outbound": "direct",
	}, infraMeta)

	// 0.4 Bootstrap domains & IPs routing directly to avoid TUN/proxy deadlocks (Item 6)
	if len(allBootstrapDomains) > 0 {
		addRule(map[string]any{
			"domain":   allBootstrapDomains,
			"outbound": "direct",
		}, infraMeta)
	}
	var bootstrapIPs []string
	bootstrapList := opts.BootstrapDNS
	if len(bootstrapList) == 0 {
		if isHostIPv6Only(opts) {
			bootstrapList = DefaultBootstrapDNSV6
		} else {
			bootstrapList = DefaultBootstrapDNS
		}
	}
	addBootstrapIP := func(raw string) {
		raw = strings.TrimSpace(raw)
		if host, _, err := net.SplitHostPort(raw); err == nil {
			raw = host
		}
		raw = strings.Trim(raw, "[]")
		if ip := net.ParseIP(raw); ip != nil {
			if ip4 := ip.To4(); ip4 != nil {
				bootstrapIPs = append(bootstrapIPs, ip4.String()+"/32")
			} else {
				bootstrapIPs = append(bootstrapIPs, ip.String()+"/128")
			}
		}
	}
	for _, raw := range bootstrapList {
		addBootstrapIP(raw)
	}
	for _, doh := range opts.DomesticDoH {
		if u, err := url.Parse(doh); err == nil && u.Hostname() != "" {
			addBootstrapIP(u.Hostname())
		}
	}
	if len(bootstrapIPs) > 0 {
		addRule(map[string]any{
			"ip_cidr":  bootstrapIPs,
			"outbound": "direct",
		}, infraMeta)
	}

	// 4.2 User rules (custom rules prioritized before preset rules)
	prioritizedUserRules := routing.PrioritizedRules(opts.Rules)
	for _, r := range prioritizedUserRules {
		if !r.Enabled {
			continue
		}

		outbound := resolveRouteOutbound(r.Action, opts.TailnetMode)
		kind := "user"
		if r.Action.Type == routing.ActionBlock {
			kind = "block"
		}
		ruleMeta := RouteRuleMeta{
			LaneID:   r.ID,
			RuleName: r.Name,
			Kind:     kind,
		}

		// 1. Direct domain matching rule
		if len(r.DomainFull) > 0 || len(r.DomainSuffix) > 0 || len(r.DomainKeyword) > 0 {
			sr := map[string]any{"outbound": outbound}
			if len(r.DomainFull) > 0 {
				sr["domain"] = r.DomainFull
			}
			if len(r.DomainSuffix) > 0 {
				sr["domain_suffix"] = r.DomainSuffix
			}
			if len(r.DomainKeyword) > 0 {
				sr["domain_keyword"] = r.DomainKeyword
			}
			addRule(sr, ruleMeta)
		}

		// 2. IP CIDR matching rule (separate rule; sing-box evaluates fields within a single rule with logical AND)
		if len(r.IPCidr) > 0 {
			addRule(map[string]any{
				"ip_cidr":  r.IPCidr,
				"outbound": outbound,
			}, ruleMeta)
		}

		// 3. RuleSet matching rule (OR logic with domain criteria)
		if len(r.GeoSite) > 0 || len(r.GeoIP) > 0 {
			var rsets []string
			for _, gs := range r.GeoSite {
				cleanGS := strings.ToLower(strings.TrimSpace(gs))
				if opts.Blocker != nil && cleanGS == "category-ads-all" {
					continue
				}
				rsets = append(rsets, "geosite-"+cleanGS)
			}
			for _, gi := range r.GeoIP {
				cleanGI := strings.ToLower(strings.TrimSpace(gi))
				rsets = append(rsets, "geoip-"+cleanGI)
			}
			if len(rsets) > 0 {
				addRule(map[string]any{
					"rule_set": rsets,
					"outbound": outbound,
				}, ruleMeta)
			}
		}
	}

	return map[string]any{
		"rules":                 singRules,
		"final":                 finalOutbound,
		"auto_detect_interface": true,
		"find_process":          (opts.Blocker != nil && opts.Blocker.Logger() != nil) || opts.TrafficStats != nil,
	}, ruleMetas
}

func (e *Engine) buildConfig(ctx context.Context, opts EngineOptions, host string, port int) (*option.Options, error) {
	configMap := make(map[string]any)

	normLvl, _ := parseSingBoxLogLevel(opts.LogLevel)
	configMap["log"] = map[string]any{
		"level": normLvl,
	}

	finalOutbound := resolveFinalOutbound(opts)
	allBootstrapDomains := collectAllBootstrapDomains(opts)
	if opts.AllocatedPorts == nil && len(e.allocatedPorts) > 0 {
		opts.AllocatedPorts = e.allocatedPorts
	}

	if opts.NodeIPResolver == nil {
		opts.NodeIPResolver = defaultNodeIPResolver()
	}

	configMap["inbounds"] = buildInboundsConfig(opts, host, port)
	outbounds, err := buildOutboundsConfig(opts, finalOutbound, e.allocatedPorts)
	if err != nil {
		return nil, fmt.Errorf("build outbounds: %w", err)
	}
	configMap["outbounds"] = outbounds
	if endpoints := buildEndpointsConfig(opts); len(endpoints) > 0 {
		configMap["endpoints"] = endpoints
	}
	dnsCfg := buildDNSConfig(opts, finalOutbound, allBootstrapDomains)
	configMap["dns"] = dnsCfg
	e.dnsServerMeta = extractDNSServerMeta(dnsCfg)
	routeCfg, ruleMetas := buildRouteConfigWithMeta(opts, finalOutbound, allBootstrapDomains)
	configMap["route"] = routeCfg
	e.ruleMetas = ruleMetas

	// Build RuleSets
	siteTags, ipTags := collectRuleSetTags(opts)
	ruleSets := geodata.BuildRuleSets(opts.GeoSiteDB, opts.GeoIPDB, siteTags, ipTags)

	rawJSON, err := json.Marshal(configMap)
	if err != nil {
		return nil, err
	}

	var boxOptions option.Options
	if err := boxOptions.UnmarshalJSONContext(ctx, rawJSON); err != nil {
		return nil, fmt.Errorf("unmarshal sing-box config: %w", err)
	}

	// Attach RuleSet directly
	if len(ruleSets) > 0 {
		if boxOptions.Route == nil {
			boxOptions.Route = &option.RouteOptions{}
		}
		boxOptions.Route.RuleSet = ruleSets
	}

	return &boxOptions, nil
}

// TailscaleEndpoint returns the adapter.TailscaleEndpoint if running in embedded mode.
func (e *Engine) TailscaleEndpoint() adapter.TailscaleEndpoint {
	e.mu.RLock()
	defer e.mu.RUnlock()
	if e.box == nil {
		return nil
	}
	ep, ok := e.box.Endpoint().Get("tailscale-ep")
	if !ok {
		return nil
	}
	tsEp, _ := ep.(adapter.TailscaleEndpoint)
	return tsEp
}

// IsTailscaleDNSReady reports whether the embedded tailscale-dns transport has completed
// onReconfig (populating magicHosts and domains) so lookups for host will not hit a cold-start
// NXDOMAIN. Returns true when embedded tailscale-dns is not configured on this engine.
func (e *Engine) IsTailscaleDNSReady(host, magicDNSSuffix string) bool {
	if e == nil {
		return true
	}
	e.mu.RLock()
	boxCtx := e.boxCtx
	started := e.started
	e.mu.RUnlock()
	if !started || boxCtx == nil {
		return false
	}
	tm := service.FromContext[adapter.DNSTransportManager](boxCtx)
	if tm == nil {
		return true
	}
	tr, ok := tm.Transport("tailscale-dns")
	if !ok || tr == nil {
		return true
	}
	type upstreamer interface{ Upstream() any }
	for {
		if pd, ok := tr.(adapter.DNSTransportWithPreferredDomain); ok {
			if h := tailnet.NormalizeHost(host); h != "" && pd.PreferredDomain(h) {
				return true
			}
			if sfx := tailnet.NormalizeHost(magicDNSSuffix); sfx != "" && pd.PreferredDomain(sfx) {
				return true
			}
			return false
		}
		u, ok := tr.(upstreamer)
		if !ok {
			return true
		}
		next, ok := u.Upstream().(adapter.DNSTransport)
		if !ok || next == nil || next == tr {
			return true
		}
		tr = next
	}
}

// ClearDNSCache clears sing-box internal DNS cache (memory LRU and persistent store).
// It skips clearing while Start or Close is in progress (an unstarted engine has an
// empty cache and a closing engine is tearing down its cache), avoiding both UI-thread
// blocking and lifecycle races with sing-box DNS cache initialization/teardown.
func (e *Engine) ClearDNSCache() {
	if !e.lifecycleMu.TryLock() {
		return
	}
	defer e.lifecycleMu.Unlock()

	e.mu.RLock()
	b := e.box
	boxCtx := e.boxCtx
	started := e.started
	e.mu.RUnlock()
	if !started || b == nil || boxCtx == nil {
		return
	}
	dnsRouter := service.FromContext[adapter.DNSRouter](boxCtx)
	if dnsRouter != nil {
		dnsRouter.ClearCache()
	}
}

func buildDNSServerMap(tag string, rawAddr string, detour string, domainResolver string) map[string]any {
	rawAddr = strings.TrimSpace(rawAddr)
	if strings.HasPrefix(rawAddr, "https://") || strings.HasPrefix(rawAddr, "http://") {
		u, err := url.Parse(rawAddr)
		if err == nil {
			port := 443
			if u.Scheme == "http" {
				port = 80
			}
			if u.Port() != "" {
				if p, err := strconv.Atoi(u.Port()); err == nil && p > 0 {
					port = p
				}
			}
			path := u.Path
			if path == "" {
				path = "/dns-query"
			}
			m := map[string]any{
				"type":        "https",
				"tag":         tag,
				"server":      u.Hostname(),
				"server_port": port,
				"path":        path,
			}
			if detour != "" {
				m["detour"] = detour
			} else if ip := net.ParseIP(u.Hostname()); ip != nil && ip.IsLoopback() {
				if ifName := loopbackInterfaceName(); ifName != "" {
					m["bind_interface"] = ifName
				}
			}
			if domainResolver != "" {
				m["domain_resolver"] = domainResolver
			}
			return m
		}
	}

	host, portStr, err := net.SplitHostPort(rawAddr)
	if err != nil {
		host = strings.Trim(rawAddr, "[]")
		portStr = "53"
	} else {
		host = strings.Trim(host, "[]")
	}
	port, _ := strconv.Atoi(portStr)
	if port <= 0 {
		port = 53
	}
	m := map[string]any{
		"type":        "udp",
		"tag":         tag,
		"server":      host,
		"server_port": port,
	}
	if detour != "" {
		if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() {
			if ifName := loopbackInterfaceName(); ifName != "" {
				m["bind_interface"] = ifName
			}
		} else {
			m["detour"] = detour
		}
	} else if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() {
		if ifName := loopbackInterfaceName(); ifName != "" {
			m["bind_interface"] = ifName
		}
	}
	if domainResolver != "" {
		m["domain_resolver"] = domainResolver
	}
	return m
}

type dnsServerMeta struct {
	Detour string
	Host   string
}

func extractDNSServerMeta(dnsCfg map[string]any) map[string]dnsServerMeta {
	servers, _ := dnsCfg["servers"].([]map[string]any)
	if len(servers) == 0 {
		return nil
	}
	meta := make(map[string]dnsServerMeta, len(servers))
	for _, s := range servers {
		tag, _ := s["tag"].(string)
		if tag == "" {
			continue
		}
		detour, _ := s["detour"].(string)
		host, _ := s["server"].(string)
		meta[tag] = dnsServerMeta{
			Detour: strings.TrimSpace(detour),
			Host:   strings.TrimSpace(host),
		}
	}
	return meta
}

func (e *Engine) resolveDNSDetourChain(serverTag string) string {
	if e == nil {
		return ""
	}
	e.mu.RLock()
	meta, ok := e.dnsServerMeta[serverTag]
	b := e.box
	e.mu.RUnlock()
	if !ok {
		return ""
	}
	detour := meta.Detour
	if detour == "" {
		return "direct"
	}

	var matchedOutbound adapter.Outbound
	if b != nil && b.Outbound() != nil {
		if ob, found := b.Outbound().Outbound(detour); found {
			matchedOutbound = ob
		}
	}
	if matchedOutbound != nil {
		return formatOutboundTargetChain(meta.Host, matchedOutbound, e.GetNodeName, e.IsChainedWarp)
	}
	if strings.HasPrefix(detour, "node-") {
		name := e.GetNodeName(detour)
		if e.IsChainedWarp(detour) {
			name += " -> WARP"
		}
		return name
	}
	if strings.HasPrefix(detour, "POOL:node:") {
		nodeID := strings.TrimPrefix(detour, "POOL:node:")
		name := e.GetNodeName(nodeID)
		if e.IsChainedWarp(nodeID) {
			name += " -> WARP"
		}
		return name
	}
	if strings.HasPrefix(detour, "POOL:") {
		return "POOL"
	}
	return detour
}

func isCategoryAdsRule(r routing.Rule) bool {
	if r.ID == "preset-block-ads" {
		return true
	}
	if r.Action.Type == routing.ActionBlock {
		for _, gs := range r.GeoSite {
			if strings.EqualFold(strings.TrimSpace(gs), "category-ads-all") {
				return true
			}
		}
	}
	return false
}

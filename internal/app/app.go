package app

import (
	"context"
	"errors"
	"fmt"
	"net"
	"path/filepath"
	"runtime"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"naive-client/internal/blocker"
	"naive-client/internal/boxengine"
	"naive-client/internal/config"
	"naive-client/internal/geodata"
	"naive-client/internal/routing"
	"naive-client/internal/runner"
	"naive-client/internal/sysproxy"
	"naive-client/internal/tailnet"
	"naive-client/internal/telemetry"
	"naive-client/internal/updater"
	"naive-client/internal/warp"
	"naive-client/locales"
)

// TabID identifies a page in the sidebar navigation.
type TabID int

const (
	TabDashboard TabID = iota
	TabNodes
	TabRouting
	TabInsights
	TabTailnet
	TabCloudflare
	TabLogs
	TabSettings
)

type app struct {
	win                *mygo.Window
	tray               *mygo.Tray
	shell              desktopShell
	quitting           atomic.Bool
	keepRunningMu      sync.Mutex
	keepRunningRelease func()
	dataDir            string

	mgr        *runner.Manager
	mgrSpawner runner.ProcessSpawner

	tracker              *telemetry.Tracker
	failureMonitor       *telemetry.FailureMonitor
	traffic              *telemetry.TrafficStats
	regions              *telemetry.RegionResolver
	gateway              *boxengine.Engine
	startingGateway      *boxengine.Engine
	gatewayStarting      bool
	lastGatewayErr       error
	lastGatewaySig       string
	gwRuntime            gatewayRuntimeSnapshot
	stateSnap            atomic.Pointer[PersistedState]
	stateRev             uint64
	persistedRev         uint64
	sysproxyMu           sync.Mutex    // serializes access to sysproxyOps and worker lifecycle
	sysproxyOps          []func()      // FIFO queue so slow networksetup calls stay ordered off the UI thread
	sysproxySignal       chan struct{} // buffered(1) wakeup signal for the sysproxy worker
	sysproxyClosed       bool
	sysproxy             *sysproxy.Sysproxy
	router               *routing.Router
	blocker              *blocker.Engine
	tailnetMgr           *tailnet.Manager
	tailnetUnsub         func()
	tailnetSyncMu               sync.Mutex
	tailnetSyncTimer            *time.Timer
	embeddedTailnetReadyTimeout time.Duration
	tailscaleDNSReadyFn         func(host, magicDNSSuffix string) bool
	tun                  tunBackend
	lanIPsCache          []string
	lanIPsUpdatedAt      time.Time
	listLANIPsFn         func() []string
	lookupHostIPs        func(host string) []net.IP
	lookupTailnetHostIPs func(host string) []net.IP
	resolvedNodeIPs      map[string][]net.IP
	resolvedNodeMu       sync.RWMutex
	gatewayLifecycleMu   sync.Mutex
	gatewayMu            sync.Mutex
	gatewaySyncMu        sync.Mutex
	gatewaySyncPending   bool
	gatewaySyncRunning   bool
	persistMu            sync.Mutex
	toastMu              sync.Mutex
	uiQueueMu            sync.Mutex
	uiQueue              []func()
	uiQueueEnabled       bool
	uiCtx                *ui.Context
	sig                  uiSignals

	naiveReleaseAPI   string
	xrayReleaseAPI    string
	geodataReleaseAPI string

	updateRetryMu            sync.Mutex
	lastUpdateNetCfg         updateNetConfig
	updateRetryTimer         *time.Timer
	pendingNaiveCheckRetry   bool
	pendingXrayCheckRetry    bool
	pendingGeodataCheckRetry bool
	naiveCheckRetried        bool
	xrayCheckRetried         bool
	geodataCheckRetried      bool

	localVersion   string
	latestRelease  *updater.Release
	hasUpdate      bool
	checkingUpdate bool
	updatingCore   bool

	localXrayVersion   string
	latestXrayRelease  *updater.Release
	hasXrayUpdate      bool
	checkingXrayUpdate bool
	updatingXrayCore   bool
	updateXrayError    string

	localGeodataVersion   string
	latestGeodataRelease  *updater.Release
	hasGeodataUpdate      bool
	checkingGeodataUpdate bool
	updatingGeoData       bool
	geoSiteTags           []string
	geoIPTags             []string
	cachedIPDB            *geodata.GeoIPDB
	cachedSiteDB          *geodata.GeoSiteDB
	cachedIPTags          []string
	cachedSiteTags        []string
	cachedAdsRules        *blocker.ParsedRules
	updateStageText       string
	updatePercent         float64
	updateError           string

	stateLoaded            bool
	clientUpdater          *clientUpdaterOps
	clientUpdaterUnsub     func()
	clientVersion          string
	clientLastUpdateCheck  time.Time
	clientAvailableVersion string
	expandedLogs           map[string]bool
	telemetryUIMu          sync.Mutex
	lastTelemetryUI        time.Time
	telemetryPending       bool
	recoveryProbeMu        sync.Mutex
	lastRecoveryProbeAt    map[string]time.Time
	halfOpenProbing        map[string]bool
	cooldownTimers         map[string]*time.Timer
	halfOpenProbeGap       time.Duration
	ipv6ProbeMu            sync.Mutex
	ipv6Probing            map[string]bool
	ipv6ProbeURLs          []string
	ipv6ProbeRetryDelay    time.Duration
	udpProbeMu             sync.Mutex
	udpProbing             map[string]bool
	udpProbeAddrs          []string
	udpProbeRetryDelay     time.Duration
	batchActiveRunID       atomic.Int64
	geoProbeMu             sync.Mutex
	geoProbing             map[string]bool
	geoProbeURLs           []string
	entryGeoByIP           map[string]telemetry.GeoPoint
	entryGeoProbeURLFn     func(ip string) []string

	dashboardMapCanvas         dashboardMapCanvasCache
	dashboardExpandedMapCanvas dashboardMapCanvasCache
	dashboardMapCam            dashboardMapCamera
	dashboardExpandedMapCam    dashboardMapCamera
	nodeSearchInput            ui.Element
	serviceList                *ui.ListElement[config.Service, string]
	latencySortOrder           []string
	latencySortReady           bool

	gatewayLogs *runner.LogBuffer

	batchCancel context.CancelFunc
	batchRunID  uint64

	editor       *editorState
	importDlg    *importDialogState
	deleteDlg    *deleteDialogState
	ruleEditor   *ruleEditorState
	logs         *logsState
	routingUI    *routingUIState
	drawers      *detailDrawersState
	nodesUI      *nodesUIState
	dashboard    *dashboardUIState
	insights     *insightsUIState
	cloudflareUI *cloudflareUIState
	tailnetUI    *tailnetUIState
	settingsUI   *settingsUIState

	// Cloudflare runtime worker state
	warpRegistering     bool
	warpBindingLicense  bool
	warpScanning        bool
	warpScanResults     []warp.EndpointCandidateResult
	warpEndpointScanner func(context.Context, warp.ScanOptions) ([]warp.EndpointCandidateResult, error)

	pendingToast string
	quitCh       chan struct{}
}

func (a *app) catalog() locales.Messages {
	return locales.In(locales.ResolveLocale(a.language()))
}

func (a *app) localizedRuleName(rule routing.Rule) string {
	cat := a.catalog()
	switch rule.ID {
	case "preset-block-ads":
		return cat.PresetRuleBlockAds()
	case "preset-ai-services":
		return cat.PresetRuleAIServices()
	case "preset-streaming":
		return cat.PresetRuleStreaming()
	case "preset-gfw":
		return cat.PresetRuleGFW()
	case "preset-lan-direct":
		return cat.PresetRuleBypassLan()
	case "preset-cn-direct":
		return cat.PresetRuleCnDirect()
	default:
		return rule.Name
	}
}

func (a *app) localizedRuleDescription(rule routing.Rule) string {
	cat := a.catalog()
	switch rule.ID {
	case "preset-block-ads":
		return cat.PresetRuleBlockAdsDesc()
	case "preset-ai-services":
		return cat.PresetRuleAIServicesDesc()
	case "preset-streaming":
		return cat.PresetRuleStreamingDesc()
	case "preset-gfw":
		return cat.PresetRuleGFWDesc()
	case "preset-lan-direct":
		return cat.PresetRuleBypassLanDesc()
	case "preset-cn-direct":
		return cat.PresetRuleCnDirectDesc()
	default:
		return rule.Description
	}
}

func (a *app) toggleSidebar() {
	a.setSidebarCollapsed(!a.sidebarCollapsed())
}

func (a *app) applyLanguagePolicy() {
	lang := a.language()
	tag := ""
	if lang != locales.LangSystem && lang != "" {
		tag = lang
	}
	a.desktop().SetLocale(tag)
	a.rebuildTrayMenu()
	a.installAppMenu()
}

func (a *app) findService(id string) (config.Service, bool) {
	for _, s := range a.servicesSnapshot() {
		if s.ID == id {
			return s, true
		}
	}
	return config.Service{}, false
}

// Run launches the NaiveClient desktop application.
func Run() error {
	if !mygo.App.RequestSingleInstanceLock() {
		return nil
	}

	a := newApp("")
	a.setUIQueueEnabled(true)
	a.initClientUpdater()

	mygo.App.OnSecondInstance(func(args []string, workingDir string) {
		a.showMainWindow()
	})
	mygo.App.OnActivate(func(hasVisibleWindows bool) {
		a.showMainWindow()
	})
	mygo.App.OnLocaleChanged(func(string) {
		a.rebuildTrayMenu()
		a.installAppMenu()
	})
	mygo.App.OnWindowAllClosed(func() {
		if a.tray == nil && runtime.GOOS != "darwin" {
			mygo.App.Quit()
		}
	})
	mygo.App.OnBeforeQuit(func(e *mygo.QuitEvent) {
		a.onBeforeQuit()
	})
	mygo.App.OnQuitCanceled(func() {
		a.onQuitCanceled()
	})
	mygo.App.OnWillQuit(func(e *mygo.QuitEvent) {
		a.cleanupOnQuit()
	})

	mygo.App.WhenReady(func() {
		a.loadState()
		a.initSubsystems()
		a.syncClientUpdaterState()

		win := mygo.NewWindow(mygo.WindowOptions{
			Title:           "NaiveClient",
			Width:           900,
			Height:          660,
			MinWidth:        720,
			MinHeight:       500,
			StateKey:        "main",
			BackgroundColor: "#0f1117",
			Content:         ui.View(a.view),
		})
		a.uiQueueMu.Lock()
		a.win = win
		a.uiQueueMu.Unlock()
		a.win.OnClose(func(e *mygo.CloseEvent) {
			if a.isQuitting() {
				return
			}
			e.PreventDefault()
			if a.appIcon() == appIconDock && runtime.GOOS != "darwin" {
				mygo.App.Quit()
				return
			}
			a.win.Hide()
		})

		a.applyLanguagePolicy()
		a.installAppMenu()
		a.applyAppIconPolicy()
		go a.boot()
	})

	return mygo.App.Run()
}

func (a *app) isQuitting() bool {
	return a != nil && a.quitting.Load()
}

func (a *app) setQuitting(v bool) {
	if a != nil {
		a.quitting.Store(v)
	}
}

func (a *app) onBeforeQuit() {
	a.setQuitting(true)
	a.releaseKeepRunning()
}

func (a *app) onQuitCanceled() {
	a.setQuitting(false)
	a.syncKeepRunning()
}

func (a *app) cleanupOnQuit() {
	a.setQuitting(true)
	a.releaseKeepRunning()
	select {
	case <-a.quitCh:
	default:
		close(a.quitCh)
	}
	if a.batchCancel != nil {
		a.batchCancel()
	}
	a.cancelPendingUpdateRetry()
	a.cancelAllCooldownWakeups()
	a.tailnetSyncMu.Lock()
	if a.tailnetSyncTimer != nil {
		a.tailnetSyncTimer.Stop()
		a.tailnetSyncTimer = nil
	}
	a.tailnetSyncMu.Unlock()
	if a.tailnetUnsub != nil {
		a.tailnetUnsub()
		a.tailnetUnsub = nil
	}
	if a.clientUpdaterUnsub != nil {
		a.clientUpdaterUnsub()
		a.clientUpdaterUnsub = nil
	}
	if a.tailnetMgr != nil {
		a.tailnetMgr.Close()
	}
	var wg sync.WaitGroup
	if a.mgr != nil {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_ = a.mgr.StopAll()
		}()
	}
	a.stopGateway()
	wg.Wait()
	a.flushTrafficStats()
	a.closeSysproxyWorker()
	a.destroyTray()
}

func (a *app) shouldKeepRunning() bool {
	if a == nil || a.isQuitting() {
		return false
	}
	if a.isGatewayActiveOrStarting() {
		return true
	}
	return a.activeRunningCount() > 0
}

// syncKeepRunning acquires or releases MyGo's Power.KeepRunning assertion so
// macOS App Nap and Windows EcoQoS do not throttle background proxy traffic
// while services or the local gateway are active.
// Always invoke on the UI thread (e.g. via dispatchUI or UI lifecycle hooks)
// and never while holding gatewayLifecycleMu, because Power.KeepRunning hops
// synchronously onto the main thread.
func (a *app) syncKeepRunning() {
	if a == nil {
		return
	}
	if !a.shouldKeepRunning() {
		a.releaseKeepRunning()
		return
	}
	a.keepRunningMu.Lock()
	if a.keepRunningRelease != nil {
		a.keepRunningMu.Unlock()
		return
	}
	a.keepRunningMu.Unlock()

	rel := a.desktop().KeepRunning("Serving proxy traffic")

	a.keepRunningMu.Lock()
	if a.shouldKeepRunning() && a.keepRunningRelease == nil {
		a.keepRunningRelease = rel
		rel = nil
	}
	a.keepRunningMu.Unlock()
	if rel != nil {
		rel()
	}
}

func (a *app) releaseKeepRunning() {
	if a == nil {
		return
	}
	a.keepRunningMu.Lock()
	rel := a.keepRunningRelease
	a.keepRunningRelease = nil
	a.keepRunningMu.Unlock()
	if rel != nil {
		rel()
	}
}

// quitApp requests application termination; resource cleanup runs in OnWillQuit.
func (a *app) quitApp() {
	a.onBeforeQuit()
	a.desktop().Quit()
}

func newApp(dataDir string) *app {
	recPath := filepath.Join(dataDir, "network-recovery.json")
	st := defaultPersistedState()
	blk := blocker.NewEngine(blocker.Options{
		Allowlist: st.BlockerAllowlist,
		Denylist:  st.BlockerDenylist,
		Disabled:  !st.BlockerEnabled,
	})
	tnCfg := st.tailnetConfig()
	tnMgr := tailnet.NewManager(tnCfg, nil)
	a := &app{
		shell:                nativeDesktopShell{},
		dataDir:              dataDir,
		stateLoaded:          dataDir != "",
		expandedLogs:         make(map[string]bool),
		tracker:              telemetry.NewTracker(),
		failureMonitor:       telemetry.NewFailureMonitor(500),
		traffic:              telemetry.NewTrafficStats(),
		regions:              telemetry.NewRegionResolver(),
		sysproxy:             sysproxy.New(recPath),
		router:               routing.NewRouter(st.RoutingRules, st.RoutingFinal),
		blocker:              blk,
		tailnetMgr:           tnMgr,
		lookupHostIPs:        defaultLookupHostIPs,
		lookupTailnetHostIPs: defaultLookupTailnetHostIPs,
		naiveReleaseAPI:      updater.LatestReleaseAPI,
		xrayReleaseAPI:       updater.LatestXrayReleaseAPI,
		geodataReleaseAPI:    updater.LatestGeodataReleaseAPI,
		halfOpenProbeGap:     defaultHalfOpenProbeGap,
		ipv6ProbeRetryDelay:  defaultIPv6ProbeRetryDelay,
		udpProbeRetryDelay:   defaultUDPProbeRetryDelay,
		editor:               newEditorState(),
		importDlg:            newImportDialogState(),
		deleteDlg:            newDeleteDialogState(),
		ruleEditor:           newRuleEditorState(),
		logs:                 newLogsState(st.LogLevel),
		routingUI:            newRoutingUIState(),
		drawers:              newDetailDrawersState(),
		nodesUI:              newNodesUIState(),
		dashboard:            newDashboardUIState(st.DashboardTopologyView, st.DashboardMapProjection),
		insights:             newInsightsUIState(st),
		cloudflareUI:         newCloudflareUIState(st.Cloudflare),
		tailnetUI:            newTailnetUIState(st),
		settingsUI:           newSettingsUIState(st),
		quitCh:               make(chan struct{}),
	}
	a.tun = newOSTunBackend(a.collectNodeServerIPs)
	a.refreshUpdateNetConfig()
	a.gatewayLogs = runner.NewLogBuffer(1000, func() {
		a.dispatchUI(func() {
			bumpRev(a.sig.logStreamRev)
		})
	})
	if st.AutoProbeInterval > 0 {
		a.tracker.SetProbeInterval(time.Duration(st.AutoProbeInterval) * time.Minute)
	}
	if dataDir != "" {
		a.loadTrafficStats()
	}
	a.initSignals(st)
	a.refreshGeoDataStatus()
	a.refreshGatewaySnapshot()
	a.publishStateSnapshot()
	return a
}

func (a *app) initSubsystems() {
	if a.tracker != nil {
		if interval := a.autoProbeInterval(); interval > 0 {
			a.tracker.SetProbeInterval(time.Duration(interval) * time.Minute)
		}
		a.tracker.SetActiveRecoveryProbe(a.desktop().BackgroundEnabled() && a.autoProbePeriodic())
		a.tracker.SetOnCapabilityChange(func(string) {
			a.dispatchUI(func() {
				bumpRev(a.sig.telemetryRev)
			})
		})
		a.tracker.SetOnHealthChange(func(nodeID string, recovered bool) {
			if recovered {
				a.cancelCooldownWakeup(nodeID)
				if a.mgr != nil {
					var clearSpeedIf func(string) bool
					for _, svc := range a.snapshotServices() {
						if svc.ID == nodeID && (svc.EffectiveProtocol() == config.ProtoWARP || svc.HasInlineWARP()) {
							clearSpeedIf = isWarpTunnelError
							break
						}
					}
					a.mgr.ClearRecoveredErrors(nodeID, clearSpeedIf)
				}
			} else {
				sc := a.tracker.GetScore(nodeID)
				if sc.CircuitState == telemetry.CircuitOpen && sc.CircuitCooldownRemaining > 0 {
					a.scheduleCooldownWakeup(nodeID, sc.CircuitCooldownRemaining)
				}
			}
			a.notifyTelemetryUI()
		})
	}
	binPath := a.resolveBinaryPath()
	cfgDir := filepath.Join(a.userDataDir(), "configs")
	a.mgr = runner.NewManagerWithOptions(binPath, cfgDir, func() {
		if a.mgr != nil {
			for _, svc := range a.snapshotServices() {
				if !svc.IsCompanionWarp() {
					continue
				}
				compSt := a.mgr.StatusOf(svc.ID).State
				if compSt != runner.StateRunning && compSt != runner.StateStarting {
					continue
				}
				if a.mgr.StatusOf(svc.DetourServiceID).State == runner.StateError {
					go func(id string) { _ = a.mgr.Stop(id) }(svc.ID)
				}
			}
		}
		if gw := a.getGateway(); gw != nil {
			gw.UpdateNodes(a.snapshotServices(), a.mgr.AllocatedPorts(), a.mgr.RunningServiceIDs())
		}
		a.dispatchUI(func() {
			a.syncRuntimeSignals()
			a.rebuildTrayMenu()
		})
	}, runner.ManagerOptions{
		Spawner: a.mgrSpawner,
	})
	a.mgr.SetLogLevel(a.logLevel())
	a.mgr.SetDNSStrategy(a.effectiveProxyDNSStrategy())
	a.appendSystemLog("INFO", "Client initialized (gateway port :%d, traffic mode: %s, log level: %s)", a.gatewayPort(), a.trafficMode(), a.logLevel())
	a.mgr.PreStartChecker = func(svc config.Service) error {
		if svc.EffectiveEngine() == config.EngineSingBox {
			if a.getGateway() == nil {
				if a.isGatewayEnabled() {
					if err := a.startGatewayWithFallbackAsync(); err != nil {
						return fmt.Errorf("网关内核启动失败: %w", err)
					}
				} else {
					return errors.New("网关功能未开启，请先在设置中启用网关")
				}
			}
			if svc.IsCompanionWarp() && !a.isServiceActive(svc.DetourServiceID) {
				parentName := svc.DetourServiceID
				for _, parent := range a.snapshotServices() {
					if parent.ID == svc.DetourServiceID {
						if parent.Name != "" {
							parentName = parent.Name
						}
						break
					}
				}
				return fmt.Errorf("请先启动前置节点 %s", parentName)
			}
		} else if svc.HasInlineWARP() && !a.isGatewayEnabled() {
			return errors.New("网关功能未开启，开启 WARP 链式代理需先在设置中启用网关")
		}
		return nil
	}
	a.mgr.ServiceDialer = func(ctx context.Context, svc config.Service, network, addr string) (net.Conn, error) {
		if err := a.ensureGatewaySynced(); err != nil {
			return nil, err
		}
		gw := a.getGateway()
		if gw == nil {
			return nil, errors.New("gateway engine is not running")
		}
		return gw.DialNode(ctx, svc.ID, network, addr)
	}
	a.mgr.IPv6Dialer = func(ctx context.Context, svc config.Service, network, addr string) (net.Conn, error) {
		gw := a.getGateway()
		if gw == nil {
			return nil, fmt.Errorf("%w: gateway engine is not running", runner.ErrIPv6ProbeInconclusive)
		}
		if _, ok := gw.GetOutbound(svc.ID); !ok {
			return nil, fmt.Errorf("%w: outbound not found for node %s", runner.ErrIPv6ProbeInconclusive, svc.ID)
		}
		return gw.DialNode(ctx, svc.ID, network, addr)
	}
	a.mgr.UDPDialer = func(ctx context.Context, svc config.Service, addr string) (net.PacketConn, error) {
		gw := a.getGateway()
		if gw == nil {
			return nil, fmt.Errorf("%w: gateway engine is not running", runner.ErrUDPProbeInconclusive)
		}
		if _, ok := gw.GetOutbound(svc.ID); !ok {
			return nil, fmt.Errorf("%w: outbound not found for node %s", runner.ErrUDPProbeInconclusive, svc.ID)
		}
		return gw.ListenNodePacket(ctx, svc.ID, addr)
	}
	if a.blocker != nil && a.blocker.Logger() != nil {
		// Queries, durations, processes, and errors update asynchronously; redraw Insights so they show up.
		a.blocker.Logger().SetOnUpdate(func() {
			a.dispatchUI(func() {
				a.insights.bumpRev()
			})
		})
	}
	if a.failureMonitor != nil {
		a.failureMonitor.SetOnChange(func() {
			a.dispatchUI(func() {
				a.insights.bumpRev()
				bumpRev(a.sig.telemetryRev)
			})
		})
	}
	a.mgr.OnLog = func(id string) {
		a.dispatchUI(func() {
			if (a.logs.drawerID.Peek() == id && !a.logs.drawerPaused.Peek()) || a.expandedLogs[id] || (a.activeTabID() == TabLogs && a.logs.subTab.Peek() == 1 && !a.logs.paused.Peek() && (a.logs.selectedNodeID.Peek() == id || a.logs.selectedNodeID.Peek() == "")) {
				bumpRev(a.sig.logStreamRev)
			}
		})
	}
	a.mgr.OnProbeSuccess = func(id string, rtt time.Duration) {
		if a.tracker != nil {
			a.tracker.RecordProbe(id, rtt)
		}
		if a.batchActiveRunID.Load() == 0 {
			a.maybeProbeServiceIPv6(id, true)
			a.maybeProbeServiceUDP(id, true)
		}
		a.maybeProbeServiceGeo(id, true)
		a.schedulePendingUpdateRetry()
	}
	a.mgr.OnAutoProbeSuccess = func(id string, rtt time.Duration) {
		if a.tracker != nil {
			a.tracker.RecordAutoProbe(id, rtt)
		}
		if a.batchActiveRunID.Load() == 0 {
			a.maybeProbeServiceIPv6(id, false)
			a.maybeProbeServiceUDP(id, false)
		}
		a.maybeProbeServiceGeo(id, false)
		a.schedulePendingUpdateRetry()
	}
	a.mgr.OnProbeFailure = func(id string, err error) {
		if a.tracker != nil {
			reason := ""
			if err != nil {
				reason = err.Error()
			}
			a.tracker.RecordProbeFailureReason(id, reason)
		}
	}
	a.mgr.OnServiceStarted = func(svc config.Service) {
		a.cancelCooldownWakeup(svc.ID)
		if a.tracker != nil {
			a.tracker.ResetNode(svc.ID)
		}
		if a.regions != nil {
			a.regions.ClearRuntimeGeo(svc.ID)
		}
		if svc.EffectiveEngine() != config.EngineSingBox && a.isGatewayEnabled() && a.isGatewayActiveOrStarting() {
			go func() {
				_ = a.ensureGatewaySynced()
			}()
		}
		if !a.desktop().BackgroundEnabled() {
			return
		}
		if !a.snapshotState().AutoProbeOnStart {
			// Even without startup latency auto-probe, resolve the node's real egress city once in the background.
			go func() {
				a.waitServiceReadyForInitialProbe(svc)
				if a.mgr != nil && a.mgr.StatusOf(svc.ID).State == runner.StateRunning {
					a.maybeProbeServiceGeo(svc.ID, false)
					a.schedulePendingUpdateRetry()
				}
			}()
			return
		}
		// Cold Start (Path A): Asynchronously probe the newly running service
		// so its real end-to-end HTTPS RTT breaks initial tie in QualityTracker immediately.
		go func() {
			a.waitServiceReadyForInitialProbe(svc)
			if a.mgr != nil && a.mgr.StatusOf(svc.ID).State == runner.StateRunning {
				if (svc.IsCompanionWarp() || svc.HasInlineWARP()) && a.isGatewayEnabled() {
					_ = a.ensureGatewaySynced()
				}
				probeCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
				_, _ = a.mgr.ProbeServiceAutoCtx(probeCtx, svc, a.probeURLForService(svc))
				cancel()
			}
		}()
	}
	a.syncCompanionWarpServices()
	a.syncBinaryPathAndVersion()
	a.syncXrayBinaryPathAndVersion()
	if a.tailnetMgr != nil {
		a.tailnetSyncMu.Lock()
		if a.tailnetSyncTimer != nil {
			a.tailnetSyncTimer.Stop()
			a.tailnetSyncTimer = nil
		}
		a.tailnetSyncMu.Unlock()
		if a.tailnetUnsub != nil {
			a.tailnetUnsub()
		}
		var sigMu sync.Mutex
		firstEvent := true
		prevSig := ""
		a.tailnetUnsub = a.tailnetMgr.Subscribe(func(st tailnet.Status) {
			a.dispatchUI(func() {
				bumpRev(a.sig.tailnetRev)
			})
			var hostIface string
			if st.ActiveMode == tailnet.ModeHost && st.BackendState == "Running" {
				hostIface = a.tailnetMgr.GetHostInterface()
			}
			sig := tailnetHostStateSig(st, hostIface)
			sigMu.Lock()
			if firstEvent {
				prevSig = sig
				firstEvent = false
				sigMu.Unlock()
				return
			}
			if sig == prevSig {
				sigMu.Unlock()
				return
			}
			prevSig = sig
			sigMu.Unlock()

			// Only auto-sync gateway when cooperating with host tailscaled (never on embedded
			// status notifications, which originate inside the running sing-box engine).
			if st.ActiveMode != tailnet.ModeHost || st.BackendState != "Running" {
				return
			}
			tnMode := a.snapshotState().TailnetMode
			if tnMode == string(tailnet.ModeOff) || tnMode == string(tailnet.ModeEmbedded) {
				return
			}
			a.scheduleTailnetGatewaySync()
		})
		if a.desktop().BackgroundEnabled() {
			a.tailnetMgr.WarmHostDetection()
		}
	}
}

func (a *app) boot() {
	openAtLogin := a.desktop().OpenAtLogin()
	a.dispatchUI(func() {
		if a.settingsUI != nil {
			a.settingsUI.openAtLogin.Set(openAtLogin)
		}
	})
	if sp := a.sysproxy; sp != nil {
		a.runSysproxyOpSync(func() { _ = sp.RecoverIfDirty() })
	}
	services := a.snapshotServices()
	neededParents := autoStartParentIDsFor(services)
	hasLocalNaive := a.localVersion != ""
	hasLocalXray := a.localXrayVersion != ""
	for _, svc := range services {
		if (svc.AutoStart || neededParents[svc.ID]) && svc.EffectiveEngine() != config.EngineSingBox && canBootStartService(svc, hasLocalNaive, hasLocalXray) {
			_ = a.mgr.Start(svc)
		}
	}
	if a.isGatewayEnabled() {
		if err := a.startGatewayWithFallbackAsync(); err != nil && a.tailnetMgr != nil {
			a.tailnetMgr.SetError(err.Error())
		}
	}
	a.startAutoStartServicesList(services, hasLocalNaive, hasLocalXray)

	a.dispatchUI(func() {
		a.syncRuntimeSignals()
		if a.autoCheckUpdate() {
			a.triggerCheckUpdate(false)
		}
		if a.autoCheckXray() {
			a.triggerCheckXrayUpdate(false)
		}
		a.triggerCheckGeodataUpdate(false)
	})

	go a.startPeriodicUpdateCheck()
	go a.startPeriodicProbe()
	go a.startTrafficSampler()
	go a.refreshNodeGeoIPRegions()
	go a.refreshOriginTraceRegion()
}

func autoStartParentIDsFor(services []config.Service) map[string]bool {
	needed := make(map[string]bool)
	for _, svc := range services {
		if svc.IsCompanionWarp() && svc.AutoStart && svc.DetourServiceID != "" {
			needed[svc.DetourServiceID] = true
		}
	}
	return needed
}

func (a *app) autoStartParentIDs() map[string]bool {
	return autoStartParentIDsFor(a.servicesSnapshot())
}

func canBootStartService(svc config.Service, hasLocalNaive, hasLocalXray bool) bool {
	if svc.EffectiveKind() == config.KindExternalProxy || svc.EffectiveEngine() == config.EngineSingBox {
		return true
	}
	if svc.EffectiveProtocol() == config.ProtoNaive {
		return hasLocalNaive
	}
	return hasLocalXray
}

func (a *app) startAutoStartServices() {
	a.startAutoStartServicesList(a.servicesSnapshot(), a.localVersion != "", a.localXrayVersion != "")
}

func (a *app) startAutoStartServicesList(services []config.Service, hasLocalNaive, hasLocalXray bool) {
	neededParents := autoStartParentIDsFor(services)
	// Start standalone/parent nodes before companion WARP nodes even if companions were reordered/pinned ahead.
	for _, passCompanion := range []bool{false, true} {
		for _, svc := range services {
			if svc.IsCompanionWarp() != passCompanion {
				continue
			}
			shouldStart := svc.AutoStart || (!svc.IsCompanionWarp() && neededParents[svc.ID])
			if shouldStart && !a.isServiceActive(svc.ID) {
				if canBootStartService(svc, hasLocalNaive, hasLocalXray) {
					_ = a.mgr.Start(svc)
				}
			}
		}
	}
}

func (a *app) refreshOriginTraceRegion() {
	if !a.desktop().BackgroundEnabled() || a.regions == nil {
		return
	}
	// 1. Prefer city-level direct IP geolocation (ipwho.is -> ipinfo.io) so Origin lands on the user's real city.
	for _, endpoint := range runner.DefaultOriginGeoURLs {
		ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
		body, err := runner.FetchCloudflareTrace(ctx, nil, endpoint)
		cancel()
		if err != nil {
			continue
		}
		if pt, ok := telemetry.ParseOriginGeoJSON(body); ok {
			a.regions.SetOriginGeo(pt)
			a.dispatchUI(func() {
				bumpRev(a.sig.telemetryRev)
			})
			return
		}
	}

	// 2. Fallback to lightweight Cloudflare trace (country/colo) if JSON endpoints are unavailable.
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	body, err := runner.FetchCloudflareTrace(ctx, nil, "")
	if err != nil {
		return
	}
	loc, colo := telemetry.ParseCloudflareTrace(body)
	if loc != "" || colo != "" {
		a.regions.SetOriginTrace(loc, colo)
		a.dispatchUI(func() {
			bumpRev(a.sig.telemetryRev)
		})
	}
}

func (a *app) shouldRefreshTrafficUI() bool {
	if !a.desktop().BackgroundEnabled() {
		return false
	}
	if a.activeTabID() == TabDashboard {
		return true
	}
	if a.activeTabID() == TabInsights {
		sub := a.insights.subTab.Peek()
		if sub == 1 {
			return true
		}
		if sub == 2 && !a.insights.connsPaused.Peek() {
			return true
		}
	}
	return false
}

func (a *app) startTrafficSampler() {
	if a.traffic == nil || !a.desktop().BackgroundEnabled() {
		return
	}
	a.loadTrafficStats()
	a.traffic.Sample(time.Now())

	sampleTicker := time.NewTicker(1 * time.Second)
	flushTicker := time.NewTicker(30 * time.Second)
	defer sampleTicker.Stop()
	defer flushTicker.Stop()

	for {
		select {
		case <-a.quitCh:
			a.flushTrafficStats()
			return
		case now := <-sampleTicker.C:
			a.traffic.Sample(now)
			a.dispatchUI(func() {
				if a.shouldRefreshTrafficUI() {
					bumpRev(a.sig.telemetryRev)
				}
			})
		case <-flushTicker.C:
			a.flushTrafficStats()
		}
	}
}

// notifyTelemetryUI triggers a rate-limited UI re-render when business traffic records real RTT samples.
func (a *app) notifyTelemetryUI() {
	a.telemetryUIMu.Lock()
	now := time.Now()
	elapsed := now.Sub(a.lastTelemetryUI)
	if elapsed >= 800*time.Millisecond {
		a.lastTelemetryUI = now
		a.telemetryPending = false
		a.telemetryUIMu.Unlock()
		a.dispatchUI(a.bumpTelemetrySignals)
		return
	}
	if !a.telemetryPending {
		a.telemetryPending = true
		remaining := 800*time.Millisecond - elapsed
		time.AfterFunc(remaining, func() {
			a.telemetryUIMu.Lock()
			a.lastTelemetryUI = time.Now()
			a.telemetryPending = false
			a.telemetryUIMu.Unlock()
			a.dispatchUI(a.bumpTelemetrySignals)
		})
	}
	a.telemetryUIMu.Unlock()
}

func (a *app) setUIQueueEnabled(enabled bool) {
	a.uiQueueMu.Lock()
	a.uiQueueEnabled = enabled
	a.uiQueueMu.Unlock()
}

func (a *app) bindUIContext() {
	c := ui.Current()
	a.uiQueueMu.Lock()
	a.uiCtx = c
	pending := a.uiQueue
	a.uiQueue = nil
	a.uiQueueMu.Unlock()
	if len(pending) > 0 && c != nil {
		c.Post(func() {
			for _, fn := range pending {
				if fn != nil {
					fn()
				}
			}
		})
	}
	ui.OnCleanup(func() {
		a.uiQueueMu.Lock()
		if a.uiCtx == c {
			a.uiCtx = nil
		}
		a.uiQueueMu.Unlock()
	})
}

// drainUI executes queued headless UI callbacks on the caller's UI/test
// goroutine, preserving MyGo's single-threaded UI confinement in Tester mode.
func (a *app) drainUI() {
	for {
		a.uiQueueMu.Lock()
		if !a.uiQueueEnabled || len(a.uiQueue) == 0 {
			a.uiQueueMu.Unlock()
			return
		}
		pending := a.uiQueue
		a.uiQueue = nil
		a.uiQueueMu.Unlock()

		for _, fn := range pending {
			if fn != nil {
				fn()
			}
		}
	}
}

func (a *app) dispatchUI(fn func()) {
	if fn == nil {
		return
	}
	a.uiQueueMu.Lock()
	ctx := a.uiCtx
	win := a.win
	queued := a.uiQueueEnabled
	if ctx == nil && win == nil && queued {
		a.uiQueue = append(a.uiQueue, fn)
	}
	a.uiQueueMu.Unlock()

	if ctx != nil {
		ctx.Post(fn)
		return
	}
	if win != nil {
		win.Update(fn)
		return
	}
	if queued {
		return
	}
	fn()
}

func (a *app) toast(msg string) {
	a.toastMu.Lock()
	a.pendingToast = msg
	a.toastMu.Unlock()

	a.uiQueueMu.Lock()
	ctx := a.uiCtx
	a.uiQueueMu.Unlock()
	if ctx != nil && msg != "" {
		ctx.Post(func() {
			ctx.Toast(msg)
		})
	}
}

func (a *app) consumePendingToast() string {
	a.toastMu.Lock()
	msg := a.pendingToast
	a.pendingToast = ""
	a.toastMu.Unlock()
	return msg
}

// Service Actions
func (a *app) isServiceActive(id string) bool {
	st := a.mgr.StatusOf(id).State
	return st == runner.StateRunning || st == runner.StateStarting
}

// isServiceSwitchOn reports whether a node's enable/run switch should appear ON:
// either actively running/starting, or enabled (AutoStart) while currently in
// StateError so failed enabled nodes remain visible and can be toggled off.
func isServiceSwitchOn(svc config.Service, rt runner.Status) bool {
	if rt.State == runner.StateRunning || rt.State == runner.StateStarting {
		return true
	}
	return svc.AutoStart && rt.State == runner.StateError
}

func (a *app) setServicesAutoStart(updates map[string]bool) bool {
	if len(updates) == 0 {
		return false
	}
	changed := false
	a.updateServices(func(svcs []config.Service) []config.Service {
		for i := range svcs {
			if want, ok := updates[svcs[i].ID]; ok && svcs[i].AutoStart != want {
				svcs[i].AutoStart = want
				changed = true
			}
		}
		return svcs
	})
	if changed {
		a.persistExportedState()
	}
	return changed
}

func (a *app) setAllServicesAutoStart(enabled bool) bool {
	changed := false
	a.updateServices(func(svcs []config.Service) []config.Service {
		for i := range svcs {
			if svcs[i].AutoStart != enabled {
				svcs[i].AutoStart = enabled
				changed = true
			}
		}
		return svcs
	})
	if changed {
		a.persistExportedState()
	}
	return changed
}

func (a *app) toggleService(svc config.Service) {
	if cur, ok := a.findService(svc.ID); ok {
		svc = cur
	}
	rt := a.mgr.StatusOf(svc.ID)
	if isServiceSwitchOn(svc, rt) {
		a.disableAndStopService(svc)
		return
	}
	a.enableAndStartService(svc)
}

func (a *app) retryService(svc config.Service) {
	if cur, ok := a.findService(svc.ID); ok {
		svc = cur
	}
	a.enableAndStartService(svc)
}

func (a *app) disableAndStopService(svc config.Service) {
	_ = a.mgr.Stop(svc.ID)
	updates := map[string]bool{svc.ID: false}
	if !svc.IsCompanionWarp() {
		if compID := config.WarpCompanionID(svc.ID); compID != "" {
			if comp, ok := a.findService(compID); ok {
				if isServiceSwitchOn(comp, a.mgr.StatusOf(compID)) || a.isServiceActive(compID) {
					_ = a.mgr.Stop(compID)
				}
				updates[compID] = false
			}
		}
	}
	if svc.IsBuiltinWarp() {
		// Rules other than the Direct ➔ WARP preset may still depend on the node.
		// Then only stop/disable it and leave the user's rules alone; otherwise turn the
		// feature off, which makes saveState drop the node.
		if n := a.otherWarpRuleCount(); n > 0 {
			a.setServicesAutoStart(updates)
			a.toast(a.catalog().CloudflareDirectWarpStoppedStillUsedToast(n))
		} else {
			a.setCnDirectWarpEnabled(false)
			a.toast(a.catalog().CloudflareDirectWarpDisabledToast())
		}
		a.rebuildTrayMenu()
		return
	}
	a.setServicesAutoStart(updates)
	a.toast("已停止服务: " + svc.Name)
	a.rebuildTrayMenu()
}

func (a *app) enableAndStartService(svc config.Service) {
	updates := make(map[string]bool)
	if svc.IsCompanionWarp() {
		if parent, ok := a.findService(svc.DetourServiceID); ok {
			if !a.isServiceActive(parent.ID) {
				if err := a.mgr.Start(parent); err != nil {
					if a.mgr.StatusOf(parent.ID).State == runner.StateError {
						updates[parent.ID] = true
						a.setServicesAutoStart(updates)
					}
					a.toast("启动失败: " + err.Error())
					a.rebuildTrayMenu()
					return
				}
			}
			updates[parent.ID] = true
		}
	}
	if err := a.mgr.Start(svc); err != nil {
		if a.mgr.StatusOf(svc.ID).State == runner.StateError {
			updates[svc.ID] = true
		}
		a.setServicesAutoStart(updates)
		a.toast("启动失败: " + err.Error())
	} else {
		updates[svc.ID] = true
		if !svc.IsCompanionWarp() && svc.HasSplitCompanionWARP() && a.isGatewayEnabled() {
			if comp, ok := a.findService(config.WarpCompanionID(svc.ID)); ok {
				if !a.isServiceActive(comp.ID) {
					if compErr := a.mgr.Start(comp); compErr == nil || a.mgr.StatusOf(comp.ID).State == runner.StateError {
						updates[comp.ID] = true
					}
				} else {
					updates[comp.ID] = true
				}
			}
		}
		a.setServicesAutoStart(updates)
		a.toast("已启动服务: " + svc.Name)
	}
	a.rebuildTrayMenu()
}

func (a *app) restartService(svc config.Service) {
	cat := a.catalog()
	var comp config.Service
	var restartComp bool
	if !svc.IsCompanionWarp() && svc.HasSplitCompanionWARP() && a.isGatewayEnabled() {
		if c, ok := a.findService(config.WarpCompanionID(svc.ID)); ok && a.isServiceActive(c.ID) {
			comp = c
			restartComp = true
		}
	}
	if err := a.mgr.Start(svc); err != nil {
		if restartComp {
			_ = a.mgr.Stop(comp.ID)
		}
		a.toast(cat.ToastServiceRestartFailed(svc.Name, err.Error()))
		return
	}
	if restartComp {
		_ = a.mgr.Start(comp)
	}
	a.toast(cat.ToastServiceRestarted(svc.Name))
	a.rebuildTrayMenu()
}

func (a *app) startServicesList(svcs []config.Service) (int, map[string]bool, error) {
	started := 0
	enabled := make(map[string]bool, len(svcs))
	var lastErr error
	// Start parent/standalone services before companion WARP nodes so detour parents are active first.
	for _, passCompanion := range []bool{false, true} {
		for _, svc := range svcs {
			if svc.IsCompanionWarp() != passCompanion {
				continue
			}
			if svc.IsCompanionWarp() {
				if parent, ok := a.findService(svc.DetourServiceID); ok {
					if !a.isServiceActive(parent.ID) {
						if err := a.mgr.Start(parent); err != nil {
							if a.mgr.StatusOf(parent.ID).State == runner.StateError {
								enabled[parent.ID] = true
							}
							lastErr = err
							continue
						}
						started++
					}
					enabled[parent.ID] = true
				}
			}
			if !a.isServiceActive(svc.ID) {
				if err := a.mgr.Start(svc); err != nil {
					if a.mgr.StatusOf(svc.ID).State == runner.StateError {
						enabled[svc.ID] = true
					}
					lastErr = err
				} else {
					started++
					enabled[svc.ID] = true
				}
			} else {
				enabled[svc.ID] = true
			}
		}
	}
	return started, enabled, lastErr
}

func (a *app) startServicesSubset(svcs []config.Service) {
	if a.mgr == nil || len(svcs) == 0 {
		return
	}
	started, enabled, lastErr := a.startServicesList(svcs)
	a.setServicesAutoStart(enabled)
	if lastErr != nil && started == 0 {
		a.toast("启动失败: " + lastErr.Error())
	} else if started > 0 {
		a.toast(fmt.Sprintf("已启动 %d 个服务", started))
	}
	a.rebuildTrayMenu()
}

func (a *app) startAllServices() {
	cat := a.catalog()
	svcs := a.servicesSnapshot()
	started, enabled, lastErr := a.startServicesList(svcs)
	a.setServicesAutoStart(enabled)
	if lastErr != nil && started == 0 {
		a.toast("启动失败: " + lastErr.Error())
	} else if started > 0 {
		a.toast(fmt.Sprintf("已启动 %d 个服务", started))
	} else if len(svcs) > 0 {
		a.toast(cat.AllRunningTip())
	}
	a.rebuildTrayMenu()
}

func (a *app) stopAllServices() {
	cat := a.catalog()
	stopped := a.mgr.StopAll()
	stoppedCount := len(stopped)
	for _, svc := range a.servicesSnapshot() {
		if a.mgr.StatusOf(svc.ID).State == runner.StateError {
			_ = a.mgr.Stop(svc.ID)
			stoppedCount++
		}
	}
	a.setAllServicesAutoStart(false)
	if stoppedCount > 0 {
		a.toast(fmt.Sprintf("已停止 %d 个服务", stoppedCount))
	} else if a.servicesLen() > 0 {
		a.toast(cat.AllStoppedTip())
	}
	a.rebuildTrayMenu()
}

// Clipboard & Export Helpers
func (a *app) copyV2rayNLink(svc config.Service) {
	uri := svc.V2rayNSocksURI()
	a.writeClipboard(uri, "已复制本地链接: "+uri)
}

func (a *app) copyShareLink(svc config.Service) {
	uri := svc.ShareURI()
	if uri == "" {
		a.toast("该服务未配置可导出的远端节点")
		return
	}
	a.writeClipboard(uri, a.catalog().CopiedNaiveShareLink())
}

func (a *app) copyNaiveShareLink(svc config.Service) {
	a.copyShareLink(svc)
}

func (a *app) writeClipboard(text, toastMsg string) {
	a.desktop().WriteClipboard(text)
	if toastMsg != "" {
		a.toast(toastMsg)
	}
}

func (a *app) readClipboard() string {
	return a.desktop().ReadClipboard()
}

func cloneService(s config.Service) config.Service {
	cp := s
	cp.Tags = append([]string(nil), s.Tags...)
	cp.ALPN = append([]string(nil), s.ALPN...)
	cp.Listens = append([]string(nil), s.Listens...)
	cp.Proxies = append([]string(nil), s.Proxies...)
	if s.WARPConfig != nil {
		wc := *s.WARPConfig
		wc.Reserved = append([]uint8(nil), s.WARPConfig.Reserved...)
		if s.WARPConfig.MasquePreferH2 != nil {
			b := *s.WARPConfig.MasquePreferH2
			wc.MasquePreferH2 = &b
		}
		cp.WARPConfig = &wc
	}
	return cp
}

func (a *app) cloneServiceNode(svc config.Service) {
	cat := a.catalog()
	cp := cloneService(svc)
	cp.ID = a.generateServiceID()

	svcs := a.servicesSnapshot()
	existingNames := make(map[string]bool, len(svcs))
	usedPorts := make(map[int]bool)
	for _, s := range svcs {
		existingNames[s.Name] = true
		for _, l := range s.Listens {
			if ep, err := config.ParseListenURI(l); err == nil && ep.Port > 0 {
				usedPorts[ep.Port] = true
			}
		}
	}

	baseName := cat.ClonedNodeName(svc.Name)
	name := baseName
	for n := 2; existingNames[name]; n++ {
		name = fmt.Sprintf("%s %d", baseName, n)
	}
	cp.Name = name

	if cp.EffectiveEngine() == config.EngineSidecar {
		for i, l := range cp.Listens {
			ep, err := config.ParseListenURI(l)
			if err != nil || ep.Port <= 0 {
				continue
			}
			newPort := 1080
			for port := 1080; port < 20000; port++ {
				if !usedPorts[port] {
					newPort = port
					usedPorts[port] = true
					break
				}
			}
			host := ep.Addr
			if host == "" {
				host = "127.0.0.1"
			}
			auth := ""
			if ep.User != "" {
				if ep.Pass != "" {
					auth = ep.User + ":" + ep.Pass + "@"
				} else {
					auth = ep.User + "@"
				}
			}
			cp.Listens[i] = fmt.Sprintf("%s://%s%s", ep.Proto, auth, net.JoinHostPort(host, strconv.Itoa(newPort)))
		}
	}

	cp.Pinned = false
	cp.AutoStart = false
	a.updateServices(func(svcs []config.Service) []config.Service {
		return append(svcs, cp)
	})
	a.syncCompanionWarpServices()
	a.commitRouting()
	a.rebuildTrayMenu()
	a.toast(cat.ToastNodeCloned(cp.Name))
}

func cloneServices(svcs []config.Service) []config.Service {
	if svcs == nil {
		return nil
	}
	out := make([]config.Service, len(svcs))
	for i, s := range svcs {
		out[i] = cloneService(s)
	}
	return out
}

func cloneRouteAction(act routing.RouteAction) routing.RouteAction {
	cp := act
	cp.Tags = append([]string(nil), act.Tags...)
	cp.Targets = append([]routing.TargetRef(nil), act.Targets...)
	return cp
}

func cloneRoutingRules(rules []routing.Rule) []routing.Rule {
	if rules == nil {
		return nil
	}
	out := make([]routing.Rule, len(rules))
	for i, r := range rules {
		out[i] = r
		out[i].DomainSuffix = append([]string(nil), r.DomainSuffix...)
		out[i].DomainKeyword = append([]string(nil), r.DomainKeyword...)
		out[i].DomainFull = append([]string(nil), r.DomainFull...)
		out[i].IPCidr = append([]string(nil), r.IPCidr...)
		out[i].GeoSite = append([]string(nil), r.GeoSite...)
		out[i].GeoIP = append([]string(nil), r.GeoIP...)
		out[i].Action = cloneRouteAction(r.Action)
	}
	return out
}

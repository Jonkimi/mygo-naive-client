package app

import (
	"maps"
	"slices"

	"github.com/egoist/mygo/ui"

	"naive-client/internal/config"
	"naive-client/internal/routing"
	"naive-client/internal/runner"
	"naive-client/locales"
)

// uiSignals holds the reactive 1.0 signal surface for *app.
// Business logic continues to mutate a.state and call saveState() /
// dispatchUI(); signals are kept in sync through explicit setters and
// sync* helpers so views stay fine-grained and free of OwnedWrites.
type uiSignals struct {
	// Global app & navigation
	appearance       *ui.Signal[string]
	language         *ui.Signal[string]
	sidebarCollapsed *ui.Signal[bool]
	activeTab        *ui.Signal[TabID]
	settingsSubTab   *ui.Signal[int]
	trafficMode      *ui.Signal[string]

	// Persisted domain snapshots
	routingRules *ui.Signal[[]routing.Rule]
	routingFinal *ui.Signal[routing.RouteAction]
	services     *ui.Signal[[]config.Service]
	nodeSortMode *ui.Signal[string]

	// Runtime & telemetry reactivity
	runningIDs       *ui.Signal[map[string]bool]
	runningCount     *ui.Signal[int]
	geoDataReady     *ui.Signal[bool]
	gatewayStatusRev *ui.Signal[uint64]
	tailnetRev       *ui.Signal[uint64]
	coreVersionsRev  *ui.Signal[uint64]
	telemetryRev     *ui.Signal[uint64]
	serviceStatusRev *ui.Signal[uint64]
	logStreamRev     *ui.Signal[uint64]
	latencySortRev   *ui.Signal[uint64]

	// Nodes page UI state
	searchQuery       *ui.Signal[string]
	activeTagFilter   *ui.Signal[string]
	onlyRunningFilter *ui.Signal[bool]
	selectedNodeID    *ui.Signal[string]
	openNodeMenuID    *ui.Signal[string]
	openBatchMenu     *ui.Signal[bool]
	batchTesting      *ui.Signal[bool]
	batchStage        *ui.Signal[string]

	// Drawers UI state
	activeRuleDrawerID     *ui.Signal[string]
	activeNodeDrawerID     *ui.Signal[string]
	nodeDrawerHelpOpen     *ui.Signal[bool]
	nodeDrawerJSONOpen     *ui.Signal[bool]
	activeLogDrawerID      *ui.Signal[string]
	logDrawerSearch        *ui.Signal[string]
	logDrawerLevel         *ui.Signal[string]
	logDrawerPaused        *ui.Signal[bool]
	logDrawerFrozenEntries *ui.Signal[[]runner.LogEntry]
	logDrawerFollow        *ui.Signal[bool]

	// Logs page UI state
	logsSubTab         *ui.Signal[int]
	logsLevelFilter    *ui.Signal[string]
	logsSourceFilter   *ui.Signal[string]
	logsSearchQuery    *ui.Signal[string]
	logsSelectedNodeID *ui.Signal[string]
	logsPaused         *ui.Signal[bool]
	logsFrozenLines    *ui.Signal[[]string]
	logsEngineLevel    *ui.Signal[string]

	// Tailnet page UI state
	tailnetModeIdx       *ui.Signal[int]
	tailnetExposeMixed   *ui.Signal[bool]
	tailnetAdvertiseExit *ui.Signal[bool]
	tailnetAcceptRoutes  *ui.Signal[bool]
	tailnetControlURL    *ui.Signal[string]
	tailnetHostname      *ui.Signal[string]
	tailnetAuthKey       *ui.Signal[string]

	// Settings page UI state
	settingsRev             *ui.Signal[uint64]
	clientUpdateRev         *ui.Signal[uint64]
	openAtLogin             *ui.Signal[bool]
	clientAutoCheckUpdates  *ui.Signal[bool]
	clientAutoDownloadUpd   *ui.Signal[bool]
	gatewayEnabled          *ui.Signal[bool]
	gatewayPortInput        *ui.Signal[string]
	gatewayAllowLAN         *ui.Signal[bool]
	domesticDNS             *ui.Signal[string]
	remoteDNS               *ui.Signal[string]
	bootstrapDNS            *ui.Signal[string]
	dnsStrategy             *ui.Signal[string]
	directDNSStrategy       *ui.Signal[string]
	proxyDNSStrategy        *ui.Signal[string]
	dnsOptimisticCache      *ui.Signal[bool]
	dnsStrategyHelpOpen     *ui.Signal[bool]
	dnsOptimisticHelpOpen   *ui.Signal[bool]
	settingsExpandNaiveAdv  *ui.Signal[bool]
	settingsExpandXrayAdv   *ui.Signal[bool]
	customNaiveBinaryPath   *ui.Signal[string]
	autoCheckUpdate         *ui.Signal[bool]
	autoUpdateCore          *ui.Signal[bool]
	customXrayBinaryPath    *ui.Signal[string]
	autoCheckXray           *ui.Signal[bool]
	autoUpdateXray          *ui.Signal[bool]
	useRunningServiceForUpd *ui.Signal[bool]
	githubMirror            *ui.Signal[string]
	updateProxy             *ui.Signal[string]
	autoProbeOnStart        *ui.Signal[bool]
	autoProbePeriodic       *ui.Signal[bool]
	autoProbeIntervalInput  *ui.Signal[string]
	probeURL                *ui.Signal[string]
	downloadTestURL         *ui.Signal[string]

	// Cloudflare page UI state
	cloudflareSubTab       *ui.Signal[int]
	cloudflareRev          *ui.Signal[uint64]
	warpShowLicenseForm    *ui.Signal[bool]
	warpLicenseInput       *ui.Signal[string]
	warpCleanEndpointInput *ui.Signal[string]
	warpMasquePreferH2     *ui.Signal[bool]
	warpShowAdvanced       *ui.Signal[bool]
	warpProbeURL           *ui.Signal[string]
	tunnelEnabled          *ui.Signal[bool]
	tunnelToken            *ui.Signal[string]
	tunnelTokenVisible     *ui.Signal[bool]
	tunnelPostQuantum      *ui.Signal[bool]

	// Routing page & Rule Editor drawer UI state
	routingSearch           *ui.Signal[string]
	showRoutingStrategyHelp *ui.Signal[bool]
	openRoutingMoreMenu     *ui.Signal[bool]
	ruleEditorOpen          *ui.Signal[bool]
	ruleEditorRev           *ui.Signal[uint64]
	ruleEditorErr           *ui.Signal[string]
	ruleEditorTab           *ui.Signal[int]
	ruleEditorName          *ui.Signal[string]
	ruleEditorDesc          *ui.Signal[string]
	ruleEditorActionIdx     *ui.Signal[int]
	ruleEditorDirectWarp    *ui.Signal[bool]
	ruleEditorTargetQuery   *ui.Signal[string]
	ruleEditorDispatchIdx   *ui.Signal[int]
	ruleEditorStrictIso     *ui.Signal[bool]
	ruleEditorDomains       *ui.Signal[string]
	ruleEditorFullDomains   *ui.Signal[string]
	ruleEditorCIDRs         *ui.Signal[string]
	ruleEditorKeywords      *ui.Signal[string]
	ruleEditorGeoSiteQuery  *ui.Signal[string]
	ruleEditorGeoIPQuery    *ui.Signal[string]

	// Node Editor drawer & Import/Delete dialogs UI state
	editorOpen          *ui.Signal[bool]
	editorRev           *ui.Signal[uint64]
	editorErr           *ui.Signal[string]
	editorTab           *ui.Signal[int]
	editorName          *ui.Signal[string]
	editorTags          *ui.Signal[string]
	editorAutoStart     *ui.Signal[bool]
	editorProtoName     *ui.Signal[string]
	editorEngineIdx     *ui.Signal[int]
	editorAutoLoopback  *ui.Signal[bool]
	editorListen        *ui.Signal[string]
	editorProxy         *ui.Signal[string]
	editorConcurrency   *ui.Signal[string]
	editorNoPQ          *ui.Signal[bool]
	editorServer        *ui.Signal[string]
	editorServerPort    *ui.Signal[string]
	editorUUID          *ui.Signal[string]
	editorPassword      *ui.Signal[string]
	editorSecIdx        *ui.Signal[int]
	editorVMessSecIdx   *ui.Signal[int]
	editorSNI           *ui.Signal[string]
	editorALPN          *ui.Signal[string]
	editorFingerprint   *ui.Signal[string]
	editorPublicKey     *ui.Signal[string]
	editorShortID       *ui.Signal[string]
	editorSpiderX       *ui.Signal[string]
	editorFlowIdx       *ui.Signal[int]
	editorNetIdx        *ui.Signal[int]
	editorPath          *ui.Signal[string]
	editorHost          *ui.Signal[string]
	editorServiceName   *ui.Signal[string]
	editorMethod        *ui.Signal[string]
	editorVMessMethod   *ui.Signal[string]
	editorCongestionCtl *ui.Signal[string]
	editorUpMbps        *ui.Signal[string]
	editorDownMbps      *ui.Signal[string]
	editorZeroRTT       *ui.Signal[bool]
	editorExternalURI   *ui.Signal[string]
	editorEnableWARP    *ui.Signal[bool]
	editorWarpModeIdx   *ui.Signal[int]
	editorWarpMasqueH2  *ui.Signal[bool]
	editorWarpEndpoint  *ui.Signal[string]
	editorWarpPrivKey   *ui.Signal[string]
	editorWarpIPv4      *ui.Signal[string]
	editorWarpIPv6      *ui.Signal[string]
	editorIPv6ModeIdx   *ui.Signal[int]
	editorTunnelTimeout *ui.Signal[string]
	editorIdleTimeout   *ui.Signal[string]
	editorExtraHeaders  *ui.Signal[string]
	editorHostRules     *ui.Signal[string]
	editorResolverRange *ui.Signal[string]
	editorEnableLog     *ui.Signal[bool]
	editorLogFile       *ui.Signal[string]
	editorLogNetLog     *ui.Signal[string]
	editorSSLKeyLog     *ui.Signal[string]
	editorExtraJSON     *ui.Signal[string]

	importDlgOpen     *ui.Signal[bool]
	importDlgRawInput *ui.Signal[string]
	importDlgErr      *ui.Signal[string]
	deleteDlgOpen     *ui.Signal[bool]
	deleteDlgRev      *ui.Signal[uint64]

	// Insights page UI state
	insightsRev              *ui.Signal[uint64]
	insightsSubTab           *ui.Signal[int]
	insightsFilter           *ui.Signal[string]
	insightsSearch           *ui.Signal[string]
	insightsShowManageRules  *ui.Signal[bool]
	blockerEnabled           *ui.Signal[bool]
	blockerBlockAds          *ui.Signal[bool]
	blockerAllowlistInput    *ui.Signal[string]
	blockerDenylistInput     *ui.Signal[string]
	blockerSubscriptionInput *ui.Signal[string]
	insightsTrafficRange     *ui.Signal[int]
	insightsTrafficDim       *ui.Signal[int]
	insightsTrafficSearch    *ui.Signal[string]
	insightsTrafficSortCol   *ui.Signal[int]
	insightsTrafficSortAsc   *ui.Signal[bool]
	insightsConnsPaused      *ui.Signal[bool]
	insightsConnsNetFilter   *ui.Signal[int]
	insightsConnsSearch      *ui.Signal[string]
	insightsConnsSortCol     *ui.Signal[int]
	insightsConnsSortAsc     *ui.Signal[bool]

	// Dashboard page UI state
	dashboardTopologyView      *ui.Signal[string]
	dashboardSelectedLane      *ui.Signal[string]
	dashboardLanesExpanded     *ui.Signal[bool]
	dashboardMapExpanded       *ui.Signal[bool]
	dashboardSelectedMapKey    *ui.Signal[string]
	dashboardSelectedMapNodeID *ui.Signal[string]
	dashboardHoveredMapKey     *ui.Signal[string]
	dashboardHoveredMapNodeID  *ui.Signal[string]
	dashboardMapCamRev         *ui.Signal[uint64]
	dashboardExpandedMapCamRev *ui.Signal[uint64]
	dashboardFailureDrawerOpen *ui.Signal[bool]
	dashboardEwmaHelpOpen      *ui.Signal[bool]
}

func (a *app) initSignals() {
	if a.cloudflareScroll == nil {
		a.cloudflareScroll = ui.NewScrollState()
	}
	if a.logDrawerScroll == nil {
		a.logDrawerScroll = ui.NewScrollState()
	}
	if a.insightsRulesScroll == nil {
		a.insightsRulesScroll = ui.NewScrollState()
	}
	if a.insightsTrafficScroll == nil {
		a.insightsTrafficScroll = ui.NewScrollState()
	}
	if a.insightsConnsScroll == nil {
		a.insightsConnsScroll = ui.NewScrollState()
	}
	if a.dashboardExpandedScroll == nil {
		a.dashboardExpandedScroll = ui.NewScrollState()
	}
	if a.dashboardAppsScroll == nil {
		a.dashboardAppsScroll = ui.NewScrollState()
	}
	if a.dashboardEwmaScroll == nil {
		a.dashboardEwmaScroll = ui.NewScrollState()
	}
	if a.dashboardFailureScroll == nil {
		a.dashboardFailureScroll = ui.NewScrollState()
	}
	if a.dashboardMapExitsScroll == nil {
		a.dashboardMapExitsScroll = ui.NewScrollState()
	}
	if a.logsEngineLevel == "" {
		a.logsEngineLevel = normalizeLogLevel(a.state.LogLevel)
	}
	a.sig = uiSignals{
		appearance:       ui.NewSignal(a.state.Appearance),
		language:         ui.NewSignal(a.state.Language),
		sidebarCollapsed: ui.NewSignal(a.state.SidebarCollapsed),
		activeTab:        ui.NewSignal(a.activeTab),
		settingsSubTab:   ui.NewSignal(a.settingsSubTab),
		trafficMode:      ui.NewSignal(a.getTrafficMode()),

		routingRules: ui.NewSignalFunc(cloneRoutingRules(a.state.RoutingRules), routingRulesEqual),
		routingFinal: ui.NewSignalFunc(cloneRouteAction(a.state.RoutingFinal), routeActionEqual),
		services:     ui.NewSignalFunc(cloneServices(a.state.Services), nil),
		nodeSortMode: ui.NewSignal(normalizeNodeSortMode(a.state.NodeSortMode)),

		runningIDs:       ui.NewSignalFunc(map[string]bool{}, maps.Equal),
		runningCount:     ui.NewSignal(0),
		geoDataReady:     ui.NewSignal(a.geoDataReady),
		gatewayStatusRev: ui.NewSignal[uint64](0),
		tailnetRev:       ui.NewSignal[uint64](0),
		coreVersionsRev:  ui.NewSignal[uint64](0),
		telemetryRev:     ui.NewSignal[uint64](0),
		serviceStatusRev: ui.NewSignal[uint64](0),
		logStreamRev:     ui.NewSignal[uint64](0),
		latencySortRev:   ui.NewSignal[uint64](0),

		searchQuery:       ui.NewSignal(a.searchQuery),
		activeTagFilter:   ui.NewSignal(a.activeTagFilter),
		onlyRunningFilter: ui.NewSignal(a.onlyRunningFilter),
		selectedNodeID:    ui.NewSignal(a.selectedNodeID),
		openNodeMenuID:    ui.NewSignal(a.openNodeMenuID),
		openBatchMenu:     ui.NewSignal(a.openBatchMenu),
		batchTesting:      ui.NewSignal(a.batchTesting),
		batchStage:        ui.NewSignal(a.batchStage),

		activeRuleDrawerID:     ui.NewSignal(a.activeRuleDrawerID),
		activeNodeDrawerID:     ui.NewSignal(a.activeNodeDrawerID),
		nodeDrawerHelpOpen:     ui.NewSignal(a.nodeDrawerHelpOpen),
		nodeDrawerJSONOpen:     ui.NewSignal(a.nodeDrawerJSONOpen),
		activeLogDrawerID:      ui.NewSignal(a.activeLogDrawerID),
		logDrawerSearch:        ui.NewSignal(a.logDrawerSearch),
		logDrawerLevel:         ui.NewSignal(a.logDrawerLevel),
		logDrawerPaused:        ui.NewSignal(a.logDrawerPaused),
		logDrawerFrozenEntries: ui.NewSignalFunc([]runner.LogEntry(nil), nil),
		logDrawerFollow:        ui.NewSignal(true),

		logsSubTab:         ui.NewSignal(a.logsSubTab),
		logsLevelFilter:    ui.NewSignal(a.logsLevelFilter),
		logsSourceFilter:   ui.NewSignal(a.logsSourceFilter),
		logsSearchQuery:    ui.NewSignal(a.logsSearchQuery),
		logsSelectedNodeID: ui.NewSignal(a.logsSelectedNodeID),
		logsPaused:         ui.NewSignal(a.logsPaused),
		logsFrozenLines:    ui.NewSignalFunc([]string(nil), nil),
		logsEngineLevel:    ui.NewSignal(normalizeLogLevel(a.state.LogLevel)),

		tailnetModeIdx:       ui.NewSignal(tailnetModeToIndex(a.state.TailnetEnabled, a.state.TailnetMode)),
		tailnetExposeMixed:   ui.NewSignal(a.state.TailnetExposeMixedPort),
		tailnetAdvertiseExit: ui.NewSignal(a.state.TailnetAdvertiseExit),
		tailnetAcceptRoutes:  ui.NewSignal(a.state.TailnetAcceptRoutes),
		tailnetControlURL:    ui.NewSignal(a.state.TailnetControlURL),
		tailnetHostname:      ui.NewSignal(a.state.TailnetHostname),
		tailnetAuthKey:       ui.NewSignal(a.state.TailnetAuthKey),

		settingsRev:             ui.NewSignal[uint64](0),
		clientUpdateRev:         ui.NewSignal[uint64](0),
		openAtLogin:             ui.NewSignal(a.openAtLogin),
		clientAutoCheckUpdates:  ui.NewSignal(a.clientAutoCheckUpdates),
		clientAutoDownloadUpd:   ui.NewSignal(a.clientAutoDownloadUpdates),
		gatewayEnabled:          ui.NewSignal(a.state.GatewayEnabled),
		gatewayPortInput:        ui.NewSignal(a.gatewayPortInput),
		gatewayAllowLAN:         ui.NewSignal(a.state.GatewayAllowLAN),
		domesticDNS:             ui.NewSignal(a.state.DomesticDNS),
		remoteDNS:               ui.NewSignal(a.state.RemoteDNS),
		bootstrapDNS:            ui.NewSignal(a.state.BootstrapDNS),
		dnsStrategy:             ui.NewSignal(normalizeDNSStrategy(a.state.DNSStrategy, a.state.PreferIPv4)),
		directDNSStrategy:       ui.NewSignal(normalizeOptionalDNSStrategy(a.state.DirectDNSStrategy)),
		proxyDNSStrategy:        ui.NewSignal(normalizeOptionalDNSStrategy(a.state.ProxyDNSStrategy)),
		dnsOptimisticCache:      ui.NewSignal(a.state.DNSOptimisticCache),
		dnsStrategyHelpOpen:     ui.NewSignal(a.dnsStrategyHelpOpen),
		dnsOptimisticHelpOpen:   ui.NewSignal(a.dnsOptimisticHelpOpen),
		settingsExpandNaiveAdv:  ui.NewSignal(a.settingsExpandNaiveAdv),
		settingsExpandXrayAdv:   ui.NewSignal(a.settingsExpandXrayAdv),
		customNaiveBinaryPath:   ui.NewSignal(a.state.CustomNaiveBinaryPath),
		autoCheckUpdate:         ui.NewSignal(a.state.AutoCheckUpdate),
		autoUpdateCore:          ui.NewSignal(a.state.AutoUpdateCore),
		customXrayBinaryPath:    ui.NewSignal(a.state.CustomXrayBinaryPath),
		autoCheckXray:           ui.NewSignal(a.state.AutoCheckXray),
		autoUpdateXray:          ui.NewSignal(a.state.AutoUpdateXray),
		useRunningServiceForUpd: ui.NewSignal(a.state.UseRunningServiceForUpd),
		githubMirror:            ui.NewSignal(a.state.GitHubMirror),
		updateProxy:             ui.NewSignal(a.state.UpdateProxy),
		autoProbeOnStart:        ui.NewSignal(a.state.AutoProbeOnStart),
		autoProbePeriodic:       ui.NewSignal(a.state.AutoProbePeriodic),
		autoProbeIntervalInput:  ui.NewSignal(a.autoProbeIntervalInput),
		probeURL:                ui.NewSignal(a.state.ProbeURL),
		downloadTestURL:         ui.NewSignal(a.state.DownloadTestURL),

		cloudflareSubTab:       ui.NewSignal(a.cloudflareSubTab),
		cloudflareRev:          ui.NewSignal[uint64](0),
		warpShowLicenseForm:    ui.NewSignal(a.warpShowLicenseForm),
		warpLicenseInput:       ui.NewSignal(a.warpLicenseInput),
		warpCleanEndpointInput: ui.NewSignal(a.warpCleanEndpointInput),
		warpMasquePreferH2:     ui.NewSignal(a.state.Cloudflare.MasquePreferH2),
		warpShowAdvanced:       ui.NewSignal(a.warpShowAdvanced),
		warpProbeURL:           ui.NewSignal(a.state.Cloudflare.ProbeURL),
		tunnelEnabled:          ui.NewSignal(a.state.Cloudflare.Tunnel.Enabled),
		tunnelToken:            ui.NewSignal(a.state.Cloudflare.Tunnel.Token),
		tunnelTokenVisible:     ui.NewSignal(a.tunnelTokenVisible),
		tunnelPostQuantum:      ui.NewSignal(a.state.Cloudflare.Tunnel.PostQuantum),

		routingSearch:           ui.NewSignal(a.routingSearch),
		showRoutingStrategyHelp: ui.NewSignal(a.showRoutingStrategyHelp),
		openRoutingMoreMenu:     ui.NewSignal(a.openRoutingMoreMenu),
		ruleEditorOpen:          ui.NewSignal(a.ruleEditor.open),
		ruleEditorRev:           ui.NewSignal[uint64](0),
		ruleEditorErr:           ui.NewSignal(a.ruleEditor.errText),
		ruleEditorTab:           ui.NewSignal(a.ruleEditor.tab),
		ruleEditorName:          ui.NewSignal(a.ruleEditor.name),
		ruleEditorDesc:          ui.NewSignal(a.ruleEditor.desc),
		ruleEditorActionIdx:     ui.NewSignal(a.ruleEditor.actionIndex),
		ruleEditorDirectWarp:    ui.NewSignal(a.ruleEditor.directWarp),
		ruleEditorTargetQuery:   ui.NewSignal(a.ruleEditor.targetQuery),
		ruleEditorDispatchIdx:   ui.NewSignal(0),
		ruleEditorStrictIso:     ui.NewSignal(a.ruleEditor.strictIsolation),
		ruleEditorDomains:       ui.NewSignal(a.ruleEditor.domainsInput),
		ruleEditorFullDomains:   ui.NewSignal(a.ruleEditor.fullDomainsInput),
		ruleEditorCIDRs:         ui.NewSignal(a.ruleEditor.cidrsInput),
		ruleEditorKeywords:      ui.NewSignal(a.ruleEditor.keywordsInput),
		ruleEditorGeoSiteQuery:  ui.NewSignal(a.ruleEditor.geositeQuery),
		ruleEditorGeoIPQuery:    ui.NewSignal(a.ruleEditor.geoipQuery),

		editorOpen:          ui.NewSignal(a.editor.open),
		editorRev:           ui.NewSignal[uint64](0),
		editorErr:           ui.NewSignal(""),
		editorTab:           ui.NewSignal(0),
		editorName:          ui.NewSignal(""),
		editorTags:          ui.NewSignal(""),
		editorAutoStart:     ui.NewSignal(false),
		editorProtoName:     ui.NewSignal("NaiveProxy"),
		editorEngineIdx:     ui.NewSignal(1),
		editorAutoLoopback:  ui.NewSignal(true),
		editorListen:        ui.NewSignal(""),
		editorProxy:         ui.NewSignal(""),
		editorConcurrency:   ui.NewSignal(""),
		editorNoPQ:          ui.NewSignal(false),
		editorServer:        ui.NewSignal(""),
		editorServerPort:    ui.NewSignal(""),
		editorUUID:          ui.NewSignal(""),
		editorPassword:      ui.NewSignal(""),
		editorSecIdx:        ui.NewSignal(0),
		editorVMessSecIdx:   ui.NewSignal(0),
		editorSNI:           ui.NewSignal(""),
		editorALPN:          ui.NewSignal(""),
		editorFingerprint:   ui.NewSignal(""),
		editorPublicKey:     ui.NewSignal(""),
		editorShortID:       ui.NewSignal(""),
		editorSpiderX:       ui.NewSignal(""),
		editorFlowIdx:       ui.NewSignal(1),
		editorNetIdx:        ui.NewSignal(0),
		editorPath:          ui.NewSignal(""),
		editorHost:          ui.NewSignal(""),
		editorServiceName:   ui.NewSignal(""),
		editorMethod:        ui.NewSignal(""),
		editorVMessMethod:   ui.NewSignal("auto"),
		editorCongestionCtl: ui.NewSignal(""),
		editorUpMbps:        ui.NewSignal(""),
		editorDownMbps:      ui.NewSignal(""),
		editorZeroRTT:       ui.NewSignal(false),
		editorExternalURI:   ui.NewSignal(""),
		editorEnableWARP:    ui.NewSignal(false),
		editorWarpModeIdx:   ui.NewSignal(0),
		editorWarpMasqueH2:  ui.NewSignal(false),
		editorWarpEndpoint:  ui.NewSignal(""),
		editorWarpPrivKey:   ui.NewSignal(""),
		editorWarpIPv4:      ui.NewSignal(""),
		editorWarpIPv6:      ui.NewSignal(""),
		editorIPv6ModeIdx:   ui.NewSignal(0),
		editorTunnelTimeout: ui.NewSignal(""),
		editorIdleTimeout:   ui.NewSignal(""),
		editorExtraHeaders:  ui.NewSignal(""),
		editorHostRules:     ui.NewSignal(""),
		editorResolverRange: ui.NewSignal(""),
		editorEnableLog:     ui.NewSignal(false),
		editorLogFile:       ui.NewSignal(""),
		editorLogNetLog:     ui.NewSignal(""),
		editorSSLKeyLog:     ui.NewSignal(""),
		editorExtraJSON:     ui.NewSignal(""),

		importDlgOpen:     ui.NewSignal(a.importDlg.open),
		importDlgRawInput: ui.NewSignal(a.importDlg.rawInput),
		importDlgErr:      ui.NewSignal(a.importDlg.errText),
		deleteDlgOpen:     ui.NewSignal(a.deleteDlg.open),
		deleteDlgRev:      ui.NewSignal[uint64](0),

		insightsRev:              ui.NewSignal[uint64](0),
		insightsSubTab:           ui.NewSignal(a.insightsSubTab),
		insightsFilter:           ui.NewSignal(a.insightsFilter),
		insightsSearch:           ui.NewSignal(a.insightsSearch),
		insightsShowManageRules:  ui.NewSignal(a.insightsShowManageRules),
		blockerEnabled:           ui.NewSignal(a.state.BlockerEnabled),
		blockerBlockAds:          ui.NewSignal(a.state.BlockerBlockAds),
		blockerAllowlistInput:    ui.NewSignal(a.blockerAllowlistInput),
		blockerDenylistInput:     ui.NewSignal(a.blockerDenylistInput),
		blockerSubscriptionInput: ui.NewSignal(a.blockerSubscriptionInput),
		insightsTrafficRange:     ui.NewSignal(a.insightsTrafficRange),
		insightsTrafficDim:       ui.NewSignal(a.insightsTrafficDim),
		insightsTrafficSearch:    ui.NewSignal(a.insightsTrafficSearch),
		insightsTrafficSortCol:   ui.NewSignal(a.insightsTrafficSortCol),
		insightsTrafficSortAsc:   ui.NewSignal(a.insightsTrafficSortAsc),
		insightsConnsPaused:      ui.NewSignal(a.insightsConnsPaused),
		insightsConnsNetFilter:   ui.NewSignal(a.insightsConnsNetFilter),
		insightsConnsSearch:      ui.NewSignal(a.insightsConnsSearch),
		insightsConnsSortCol:     ui.NewSignal(a.insightsConnsSortCol),
		insightsConnsSortAsc:     ui.NewSignal(a.insightsConnsSortAsc),

		dashboardTopologyView:      ui.NewSignal(a.state.DashboardTopologyView),
		dashboardSelectedLane:      ui.NewSignal(a.dashboardSelectedLane),
		dashboardLanesExpanded:     ui.NewSignal(a.dashboardLanesExpanded),
		dashboardMapExpanded:       ui.NewSignal(a.dashboardMapExpanded),
		dashboardSelectedMapKey:    ui.NewSignal(a.dashboardSelectedMapKey),
		dashboardSelectedMapNodeID: ui.NewSignal(a.dashboardSelectedMapNodeID),
		dashboardHoveredMapKey:     ui.NewSignal(a.dashboardHoveredMapKey),
		dashboardHoveredMapNodeID:  ui.NewSignal(a.dashboardHoveredMapNodeID),
		dashboardMapCamRev:         ui.NewSignal[uint64](0),
		dashboardExpandedMapCamRev: ui.NewSignal[uint64](0),
		dashboardFailureDrawerOpen: ui.NewSignal(a.dashboardFailureDrawerOpen),
		dashboardEwmaHelpOpen:      ui.NewSignal(a.dashboardEwmaHelpOpen),
	}
}

func tailnetModeToIndex(enabled bool, mode string) int {
	if !enabled {
		return 3
	}
	switch mode {
	case "auto":
		return 0
	case "host":
		return 1
	case "embedded":
		return 2
	case "off":
		return 3
	default:
		return 0
	}
}

func bumpRev(sig *ui.Signal[uint64]) {
	if sig != nil {
		sig.Set(sig.Peek() + 1)
	}
}

func (a *app) setAppearance(mode string) {
	a.state.Appearance = mode
	if a.sig.appearance != nil {
		a.sig.appearance.Set(mode)
	}
	a.saveState()
}

func (a *app) setLanguage(lang string) {
	a.state.Language = lang
	if a.sig.language != nil {
		a.sig.language.Set(lang)
	}
	a.applyLanguagePolicy()
	a.saveState()
}

func (a *app) setActiveTab(tab TabID) {
	a.activeTab = tab
	if a.sig.activeTab != nil {
		a.sig.activeTab.Set(tab)
	}
}

func (a *app) setSettingsSubTab(sub int) {
	if sub < 0 || sub > 3 {
		sub = 0
	}
	a.settingsSubTab = sub
	if sub != 1 {
		a.dnsStrategyHelpOpen = false
		a.dnsOptimisticHelpOpen = false
		if a.sig.dnsStrategyHelpOpen != nil {
			a.sig.dnsStrategyHelpOpen.Set(false)
		}
		if a.sig.dnsOptimisticHelpOpen != nil {
			a.sig.dnsOptimisticHelpOpen.Set(false)
		}
	}
	if a.sig.settingsSubTab != nil {
		a.sig.settingsSubTab.Set(sub)
	}
}

func (a *app) setLogsSubTab(sub int) {
	a.logsSubTab = sub
	if a.sig.logsSubTab != nil {
		a.sig.logsSubTab.Set(sub)
	}
}

func (a *app) setLogsSelectedNodeID(id string) {
	a.logsSelectedNodeID = id
	if a.sig.logsSelectedNodeID != nil {
		a.sig.logsSelectedNodeID.Set(id)
	}
}

func (a *app) setCloudflareSubTab(sub int) {
	a.cloudflareSubTab = sub
	if a.sig.cloudflareSubTab != nil {
		a.sig.cloudflareSubTab.Set(sub)
	}
}

func (a *app) setInsightsSubTab(sub int) {
	if sub < 0 || sub > 2 {
		sub = 0
	}
	a.insightsSubTab = sub
	if sub != 0 {
		a.insightsShowManageRules = false
		if a.sig.insightsShowManageRules != nil {
			a.sig.insightsShowManageRules.Set(false)
		}
	}
	if sub != 2 && a.insightsConnsPaused {
		a.insightsConnsPaused = false
		a.insightsConnsFrozen = nil
		if a.sig.insightsConnsPaused != nil {
			a.sig.insightsConnsPaused.Set(false)
		}
	}
	if a.sig.insightsSubTab != nil {
		a.sig.insightsSubTab.Set(sub)
	}
}

func (a *app) setInsightsShowManageRules(open bool) {
	a.insightsShowManageRules = open
	if a.sig.insightsShowManageRules != nil {
		a.sig.insightsShowManageRules.Set(open)
	}
}

func (a *app) syncClientUpdaterSignals() {
	if a.sig.clientAutoCheckUpdates != nil {
		a.sig.clientAutoCheckUpdates.Set(a.clientAutoCheckUpdates)
	}
	if a.sig.clientAutoDownloadUpd != nil {
		a.sig.clientAutoDownloadUpd.Set(a.clientAutoDownloadUpdates)
	}
	bumpRev(a.sig.clientUpdateRev)
}

func (a *app) setActiveRuleDrawerID(id string) {
	a.activeRuleDrawerID = id
	if a.sig.activeRuleDrawerID != nil {
		a.sig.activeRuleDrawerID.Set(id)
	}
}

func (a *app) setActiveNodeDrawerID(id string) {
	if id != a.activeNodeDrawerID {
		a.nodeDrawerHelpOpen = false
		if a.sig.nodeDrawerHelpOpen != nil {
			a.sig.nodeDrawerHelpOpen.Set(false)
		}
		if id != a.nodeDrawerLastID {
			a.nodeDrawerLastID = id
			a.nodeDrawerJSONOpen = false
			if a.sig.nodeDrawerJSONOpen != nil {
				a.sig.nodeDrawerJSONOpen.Set(false)
			}
		}
	}
	a.activeNodeDrawerID = id
	if a.sig.activeNodeDrawerID != nil {
		a.sig.activeNodeDrawerID.Set(id)
	}
}

func (a *app) setActiveLogDrawerID(id string) {
	if id != a.activeLogDrawerID {
		a.resetLogDrawerState()
		a.logDrawerLastID = id
		if a.logDrawerScroll != nil {
			a.logDrawerScroll.ScrollTo(0, 0)
		}
	}
	a.activeLogDrawerID = id
	if a.sig.activeLogDrawerID != nil {
		a.sig.activeLogDrawerID.Set(id)
	}
}

func (a *app) setSearchQuery(q string) {
	a.searchQuery = q
	if a.sig.searchQuery != nil {
		a.sig.searchQuery.Set(q)
	}
}

func (a *app) setActiveTagFilter(tag string) {
	a.activeTagFilter = tag
	if a.sig.activeTagFilter != nil {
		a.sig.activeTagFilter.Set(tag)
	}
}

func (a *app) setOnlyRunningFilter(on bool) {
	a.onlyRunningFilter = on
	if a.sig.onlyRunningFilter != nil {
		a.sig.onlyRunningFilter.Set(on)
	}
}

func (a *app) setSelectedNodeID(id string) {
	a.selectedNodeID = id
	if a.sig.selectedNodeID != nil {
		a.sig.selectedNodeID.Set(id)
	}
}

func (a *app) setOpenNodeMenuID(id string) {
	a.openNodeMenuID = id
	if a.sig.openNodeMenuID != nil {
		a.sig.openNodeMenuID.Set(id)
	}
}

func (a *app) setOpenBatchMenu(open bool) {
	a.openBatchMenu = open
	if a.sig.openBatchMenu != nil {
		a.sig.openBatchMenu.Set(open)
	}
}

func (a *app) syncBatchSignals() {
	if a.sig.batchTesting != nil {
		a.sig.batchTesting.Set(a.batchTesting)
	}
	if a.sig.batchStage != nil {
		a.sig.batchStage.Set(a.batchStage)
	}
}

func (a *app) syncRoutingSignals() {
	if a.sig.routingRules == nil {
		return
	}
	if a.sig.appearance != nil {
		a.sig.appearance.Set(a.state.Appearance)
	}
	if a.sig.language != nil {
		a.sig.language.Set(a.state.Language)
	}
	if a.sig.sidebarCollapsed != nil {
		a.sig.sidebarCollapsed.Set(a.state.SidebarCollapsed)
	}
	if a.sig.trafficMode != nil {
		a.sig.trafficMode.Set(a.getTrafficMode())
	}
	if a.sig.nodeSortMode != nil {
		a.sig.nodeSortMode.Set(normalizeNodeSortMode(a.state.NodeSortMode))
	}
	a.sig.routingRules.Set(cloneRoutingRules(a.state.RoutingRules))
	a.sig.routingFinal.Set(cloneRouteAction(a.state.RoutingFinal))
	if a.sig.services != nil {
		a.sig.services.Set(cloneServices(a.state.Services))
	}
	a.syncSettingsStateSignals()
	a.syncTailnetStateSignals()
	a.syncCloudflareStateSignals()
	if a.sig.blockerEnabled != nil {
		a.sig.blockerEnabled.Set(a.state.BlockerEnabled)
	}
	if a.sig.blockerBlockAds != nil {
		a.sig.blockerBlockAds.Set(a.state.BlockerBlockAds)
	}
	bumpRev(a.sig.gatewayStatusRev)
	bumpRev(a.sig.tailnetRev)
	bumpRev(a.sig.settingsRev)
	bumpRev(a.sig.cloudflareRev)
	bumpRev(a.sig.insightsRev)
}

func (a *app) syncTailnetStateSignals() {
	if a.sig.tailnetModeIdx == nil {
		return
	}
	a.sig.tailnetModeIdx.Set(tailnetModeToIndex(a.state.TailnetEnabled, a.state.TailnetMode))
	a.sig.tailnetExposeMixed.Set(a.state.TailnetExposeMixedPort)
	a.sig.tailnetAdvertiseExit.Set(a.state.TailnetAdvertiseExit)
	a.sig.tailnetAcceptRoutes.Set(a.state.TailnetAcceptRoutes)
	a.sig.tailnetControlURL.Set(a.state.TailnetControlURL)
	a.sig.tailnetHostname.Set(a.state.TailnetHostname)
	a.sig.tailnetAuthKey.Set(a.state.TailnetAuthKey)
}

func (a *app) syncSettingsStateSignals() {
	if a.sig.settingsRev == nil {
		return
	}
	a.logsEngineLevel = normalizeLogLevel(a.state.LogLevel)
	a.sig.logsEngineLevel.Set(a.logsEngineLevel)
	if a.sig.dashboardTopologyView != nil {
		a.sig.dashboardTopologyView.Set(a.state.DashboardTopologyView)
	}
	a.sig.openAtLogin.Set(a.openAtLogin)
	a.sig.gatewayEnabled.Set(a.state.GatewayEnabled)
	if a.gatewayPortInput != "" {
		a.sig.gatewayPortInput.Set(a.gatewayPortInput)
	} else if a.state.GatewayPort > 0 {
		a.sig.gatewayPortInput.Set(intToString(a.state.GatewayPort))
	}
	a.sig.gatewayAllowLAN.Set(a.state.GatewayAllowLAN)
	if a.state.DomesticDNS != "" {
		a.sig.domesticDNS.Set(a.state.DomesticDNS)
	}
	if a.state.RemoteDNS != "" {
		a.sig.remoteDNS.Set(a.state.RemoteDNS)
	}
	if a.state.BootstrapDNS != "" {
		a.sig.bootstrapDNS.Set(a.state.BootstrapDNS)
	}
	a.sig.dnsStrategy.Set(normalizeDNSStrategy(a.state.DNSStrategy, a.state.PreferIPv4))
	a.sig.directDNSStrategy.Set(normalizeOptionalDNSStrategy(a.state.DirectDNSStrategy))
	a.sig.proxyDNSStrategy.Set(normalizeOptionalDNSStrategy(a.state.ProxyDNSStrategy))
	a.sig.dnsOptimisticCache.Set(a.state.DNSOptimisticCache)
	a.sig.customNaiveBinaryPath.Set(a.state.CustomNaiveBinaryPath)
	a.sig.autoCheckUpdate.Set(a.state.AutoCheckUpdate)
	a.sig.autoUpdateCore.Set(a.state.AutoUpdateCore)
	a.sig.customXrayBinaryPath.Set(a.state.CustomXrayBinaryPath)
	a.sig.autoCheckXray.Set(a.state.AutoCheckXray)
	a.sig.autoUpdateXray.Set(a.state.AutoUpdateXray)
	a.sig.useRunningServiceForUpd.Set(a.state.UseRunningServiceForUpd)
	a.sig.githubMirror.Set(a.state.GitHubMirror)
	a.sig.updateProxy.Set(a.state.UpdateProxy)
	a.sig.autoProbeOnStart.Set(a.state.AutoProbeOnStart)
	a.sig.autoProbePeriodic.Set(a.state.AutoProbePeriodic)
	if a.autoProbeIntervalInput != "" {
		a.sig.autoProbeIntervalInput.Set(a.autoProbeIntervalInput)
	} else if a.state.AutoProbeInterval > 0 {
		a.sig.autoProbeIntervalInput.Set(intToString(a.state.AutoProbeInterval))
	}
	a.sig.probeURL.Set(a.state.ProbeURL)
	a.sig.downloadTestURL.Set(a.state.DownloadTestURL)
}

func (a *app) syncCloudflareStateSignals() {
	if a.sig.cloudflareRev == nil {
		return
	}
	a.sig.warpShowLicenseForm.Set(a.warpShowLicenseForm)
	a.sig.warpLicenseInput.Set(a.warpLicenseInput)
	a.sig.warpCleanEndpointInput.Set(a.warpCleanEndpointInput)
	a.sig.warpMasquePreferH2.Set(a.state.Cloudflare.MasquePreferH2)
	a.sig.warpShowAdvanced.Set(a.warpShowAdvanced)
	a.sig.warpProbeURL.Set(a.state.Cloudflare.ProbeURL)
	a.sig.tunnelEnabled.Set(a.state.Cloudflare.Tunnel.Enabled)
	a.sig.tunnelToken.Set(a.state.Cloudflare.Tunnel.Token)
	a.sig.tunnelTokenVisible.Set(a.tunnelTokenVisible)
	a.sig.tunnelPostQuantum.Set(a.state.Cloudflare.Tunnel.PostQuantum)
}

func (a *app) syncRuleEditorSignals() {
	if a.sig.ruleEditorOpen == nil {
		return
	}
	a.sig.ruleEditorOpen.Set(a.ruleEditor.open)
	a.sig.ruleEditorErr.Set(a.ruleEditor.errText)
	a.sig.ruleEditorTab.Set(a.ruleEditor.tab)
	a.sig.ruleEditorName.Set(a.ruleEditor.name)
	a.sig.ruleEditorDesc.Set(a.ruleEditor.desc)
	a.sig.ruleEditorActionIdx.Set(a.ruleEditor.actionIndex)
	a.sig.ruleEditorDirectWarp.Set(a.ruleEditor.directWarp)
	a.sig.ruleEditorTargetQuery.Set(a.ruleEditor.targetQuery)
	polIdx := 0
	if a.ruleEditor.dispatchPolicy == routing.DispatchOrder {
		polIdx = 1
	}
	a.sig.ruleEditorDispatchIdx.Set(polIdx)
	a.sig.ruleEditorStrictIso.Set(a.ruleEditor.strictIsolation)
	a.sig.ruleEditorDomains.Set(a.ruleEditor.domainsInput)
	a.sig.ruleEditorFullDomains.Set(a.ruleEditor.fullDomainsInput)
	a.sig.ruleEditorCIDRs.Set(a.ruleEditor.cidrsInput)
	a.sig.ruleEditorKeywords.Set(a.ruleEditor.keywordsInput)
	a.sig.ruleEditorGeoSiteQuery.Set(a.ruleEditor.geositeQuery)
	a.sig.ruleEditorGeoIPQuery.Set(a.ruleEditor.geoipQuery)
	bumpRev(a.sig.ruleEditorRev)
}

func (a *app) syncImportDialogSignals() {
	if a.sig.importDlgOpen == nil {
		return
	}
	a.sig.importDlgOpen.Set(a.importDlg.open)
	a.sig.importDlgRawInput.Set(a.importDlg.rawInput)
	a.sig.importDlgErr.Set(a.importDlg.errText)
}

func (a *app) syncDeleteDialogSignals() {
	if a.sig.deleteDlgOpen == nil {
		return
	}
	a.sig.deleteDlgOpen.Set(a.deleteDlg.open)
	bumpRev(a.sig.deleteDlgRev)
}

func intToString(v int) string {
	if v == 0 {
		return "0"
	}
	neg := v < 0
	if neg {
		v = -v
	}
	var buf [20]byte
	i := len(buf)
	for v > 0 {
		i--
		buf[i] = byte('0' + v%10)
		v /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}

func (a *app) syncRuntimeSignals() {
	if a.sig.runningIDs == nil {
		return
	}
	var running map[string]bool
	if a.mgr != nil {
		running = a.mgr.RunningServiceIDs()
	}
	if running == nil {
		running = map[string]bool{}
	}
	a.sig.runningIDs.Set(maps.Clone(running))
	if a.sig.runningCount != nil {
		a.sig.runningCount.Set(a.activeRunningCount())
	}
	if a.sig.geoDataReady != nil {
		a.sig.geoDataReady.Set(a.geoDataReady)
	}
	if a.sig.trafficMode != nil {
		a.sig.trafficMode.Set(a.getTrafficMode())
	}
	a.syncBatchSignals()
	bumpRev(a.sig.serviceStatusRev)
	bumpRev(a.sig.logStreamRev)
	bumpRev(a.sig.gatewayStatusRev)
	bumpRev(a.sig.coreVersionsRev)
	bumpRev(a.sig.tailnetRev)
}

func (a *app) bumpTelemetrySignals() {
	bumpRev(a.sig.telemetryRev)
	bumpRev(a.sig.serviceStatusRev)
}

// catalogTracked returns the locale catalog while subscribing the current
// binding/memo/effect to both app language changes and system locale changes.
// Call this only inside bindings, memos, or effects — never directly in a view body.
func (a *app) catalogTracked() locales.Messages {
	lang := a.state.Language
	if a.sig.language != nil {
		lang = a.sig.language.Get()
	}
	if lang == locales.LangSystem || lang == "" {
		a.uiQueueMu.Lock()
		c := a.uiCtx
		a.uiQueueMu.Unlock()
		if c != nil {
			if loc := c.Locale(); loc != "" {
				return locales.In(loc)
			}
		}
	}
	return locales.In(locales.ResolveLocale(lang))
}

func localizedRuleNameWith(cat locales.Messages, rule routing.Rule) string {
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

func localizedRuleDescriptionWith(cat locales.Messages, rule routing.Rule) string {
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

func routeActionEqual(a, b routing.RouteAction) bool {
	return a.Type == b.Type &&
		a.Tag == b.Tag &&
		a.ServiceID == b.ServiceID &&
		a.ExitNode == b.ExitNode &&
		a.DispatchPolicy == b.DispatchPolicy &&
		a.FallbackToPool == b.FallbackToPool &&
		slices.Equal(a.Tags, b.Tags) &&
		slices.Equal(a.Targets, b.Targets)
}

func routingRuleEqual(a, b routing.Rule) bool {
	return a.ID == b.ID &&
		a.Name == b.Name &&
		a.Description == b.Description &&
		a.Enabled == b.Enabled &&
		slices.Equal(a.DomainSuffix, b.DomainSuffix) &&
		slices.Equal(a.DomainFull, b.DomainFull) &&
		slices.Equal(a.DomainKeyword, b.DomainKeyword) &&
		slices.Equal(a.IPCidr, b.IPCidr) &&
		slices.Equal(a.GeoSite, b.GeoSite) &&
		slices.Equal(a.GeoIP, b.GeoIP) &&
		routeActionEqual(a.Action, b.Action)
}

func routingRulesEqual(a, b []routing.Rule) bool {
	return slices.EqualFunc(a, b, routingRuleEqual)
}

func (a *app) setDashboardSelectedLane(laneID string) {
	a.dashboardSelectedLane = laneID
	if a.sig.dashboardSelectedLane != nil {
		a.sig.dashboardSelectedLane.Set(laneID)
	}
}

func (a *app) setDashboardLanesExpanded(open bool) {
	a.dashboardLanesExpanded = open
	if a.sig.dashboardLanesExpanded != nil {
		a.sig.dashboardLanesExpanded.Set(open)
	}
	if !open && a.dashboardExpandedScroll != nil {
		a.dashboardExpandedScroll.ScrollTo(0, 0)
	}
}

func (a *app) setDashboardMapExpanded(open bool) {
	a.dashboardMapExpanded = open
	if a.sig.dashboardMapExpanded != nil {
		a.sig.dashboardMapExpanded.Set(open)
	}
	if a.dashboardMapExitsScroll != nil {
		a.dashboardMapExitsScroll.ScrollTo(0, 0)
	}
	a.dashboardExpandedMapCam.reset()
	bumpRev(a.sig.dashboardExpandedMapCamRev)
}

func (a *app) setDashboardSelectedMap(clusterKey, nodeID string) {
	a.dashboardSelectedMapKey = clusterKey
	a.dashboardSelectedMapNodeID = nodeID
	if a.sig.dashboardSelectedMapKey != nil {
		a.sig.dashboardSelectedMapKey.Set(clusterKey)
	}
	if a.sig.dashboardSelectedMapNodeID != nil {
		a.sig.dashboardSelectedMapNodeID.Set(nodeID)
	}
}

func (a *app) setDashboardHoveredMap(clusterKey, nodeID string) {
	a.dashboardHoveredMapKey = clusterKey
	a.dashboardHoveredMapNodeID = nodeID
	if a.sig.dashboardHoveredMapKey != nil {
		a.sig.dashboardHoveredMapKey.Set(clusterKey)
	}
	if a.sig.dashboardHoveredMapNodeID != nil {
		a.sig.dashboardHoveredMapNodeID.Set(nodeID)
	}
}

func (a *app) setDashboardFailureDrawerOpen(open bool) {
	a.dashboardFailureDrawerOpen = open
	if a.sig.dashboardFailureDrawerOpen != nil {
		a.sig.dashboardFailureDrawerOpen.Set(open)
	}
	if open && a.dashboardFailureScroll != nil {
		a.dashboardFailureScroll.ScrollTo(0, 0)
	}
}

func (a *app) setDashboardEwmaHelpOpen(open bool) {
	a.dashboardEwmaHelpOpen = open
	if a.sig.dashboardEwmaHelpOpen != nil {
		a.sig.dashboardEwmaHelpOpen.Set(open)
	}
}

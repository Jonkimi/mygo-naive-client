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
}

func (a *app) initSignals() {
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
	a.settingsSubTab = sub
	if a.sig.settingsSubTab != nil {
		a.sig.settingsSubTab.Set(sub)
	}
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
	bumpRev(a.sig.gatewayStatusRev)
	bumpRev(a.sig.tailnetRev)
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

package app

import (
	"maps"
	"slices"

	"github.com/egoist/mygo/ui"

	"naive-client/internal/config"
	"naive-client/internal/routing"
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
	trafficMode      *ui.Signal[string]

	// Persisted domain snapshots
	routingRules *ui.Store[[]routing.Rule]
	routingFinal *ui.Signal[routing.RouteAction]
	services     *ui.Store[[]config.Service]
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
}

func (a *app) initSignals() {
	a.sig = uiSignals{
		appearance:       ui.NewSignal(a.state.Appearance),
		language:         ui.NewSignal(a.state.Language),
		sidebarCollapsed: ui.NewSignal(a.state.SidebarCollapsed),
		activeTab:        ui.NewSignal(a.activeTab),
		trafficMode:      ui.NewSignal(a.getTrafficMode()),

		routingRules: ui.NewStore(cloneRoutingRules(a.state.RoutingRules)),
		routingFinal: ui.NewSignalFunc(cloneRouteAction(a.state.RoutingFinal), routeActionEqual),
		services:     ui.NewStore(cloneServices(a.state.Services)),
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
	if a.settingsUI != nil {
		a.settingsUI.setSubTab(sub)
	}
}

func (a *app) setLogsSubTab(sub int) {
	if a.logs != nil {
		a.logs.subTab.Set(sub)
	}
}

func (a *app) setLogsSelectedNodeID(id string) {
	if a.logs != nil {
		a.logs.selectedNodeID.Set(id)
	}
}

func (a *app) setCloudflareSubTab(sub int) {
	if a.cloudflareUI != nil {
		a.cloudflareUI.setSubTab(sub)
	}
}

func (a *app) setInsightsSubTab(sub int) {
	if a.insights != nil {
		a.insights.setSubTab(sub)
	}
}

func (a *app) setInsightsShowManageRules(open bool) {
	if a.insights != nil {
		a.insights.setShowManageRules(open)
	}
}

func (a *app) syncBlockerSignals() {
	if a.insights != nil {
		a.insights.syncBlocker(a.state.BlockerEnabled, a.state.BlockerBlockAds)
	}
}

func (a *app) syncClientUpdaterSignals() {
	if a.settingsUI != nil {
		a.settingsUI.bumpClientUpdateRev()
	}
}

func (a *app) setActiveRuleDrawerID(id string) {
	if a.drawers != nil {
		a.drawers.setRuleID(id)
	}
}

func (a *app) setActiveNodeDrawerID(id string) {
	if a.drawers != nil {
		a.drawers.setNodeID(id)
	}
}

func (a *app) setActiveLogDrawerID(id string) {
	if a.logs != nil {
		a.logs.setDrawerID(id)
	}
}

func (a *app) setSearchQuery(q string) {
	if a.nodesUI != nil {
		a.nodesUI.searchQuery.Set(q)
	}
}

func (a *app) setActiveTagFilter(tag string) {
	if a.nodesUI != nil {
		a.nodesUI.activeTagFilter.Set(tag)
	}
}

func (a *app) setOnlyRunningFilter(on bool) {
	if a.nodesUI != nil {
		a.nodesUI.onlyRunningFilter.Set(on)
	}
}

func (a *app) setSelectedNodeID(id string) {
	if a.nodesUI != nil {
		a.nodesUI.selectedNodeID.Set(id)
	}
}

func (a *app) setOpenNodeMenuID(id string) {
	if a.nodesUI != nil {
		a.nodesUI.openNodeMenuID.Set(id)
	}
}

func (a *app) setOpenBatchMenu(open bool) {
	if a.nodesUI != nil {
		a.nodesUI.openBatchMenu.Set(open)
	}
}

func (a *app) syncRoutingSignals() {
	a.publishStateSnapshot()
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
	a.sig.routingRules.Update(func(dst *[]routing.Rule) {
		ui.Reconcile(dst, cloneRoutingRules(a.state.RoutingRules), func(r routing.Rule) string { return r.ID })
	})
	a.sig.routingFinal.Set(cloneRouteAction(a.state.RoutingFinal))
	if a.sig.services != nil {
		a.sig.services.Update(func(dst *[]config.Service) {
			ui.Reconcile(dst, cloneServices(a.state.Services), func(s config.Service) string { return s.ID })
		})
	}
	a.syncSettingsStateSignals()
	bumpRev(a.sig.gatewayStatusRev)
	bumpRev(a.sig.tailnetRev)
	if a.settingsUI != nil {
		a.settingsUI.bumpRev()
	}
	if a.cloudflareUI != nil {
		a.cloudflareUI.bumpRev()
	}
	if a.insights != nil {
		a.insights.bumpRev()
	}
}

func (a *app) syncTailnetStateSignals() {
	if a.tailnetUI != nil {
		a.tailnetUI.syncFromState(a.state)
	}
}

func (a *app) syncSettingsStateSignals() {
	if a.logs != nil {
		a.logs.engineLevel.Set(normalizeLogLevel(a.state.LogLevel))
	}
	if a.dashboard != nil {
		a.dashboard.topologyView.Set(a.state.DashboardTopologyView)
		a.dashboard.mapProjection.Set(string(normalizeMapProjection(a.state.DashboardMapProjection)))
	}
	a.syncBlockerSignals()
	if a.settingsUI != nil {
		a.settingsUI.syncFromState(a.state)
	}
	a.syncTailnetStateSignals()
	a.syncCloudflareStateSignals()
}

func (a *app) syncCloudflareStateSignals() {
	if a.cloudflareUI != nil {
		a.cloudflareUI.syncFromState(a.state.Cloudflare)
	}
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
	if a.dashboard != nil {
		a.dashboard.setSelectedLane(laneID)
	}
}

func (a *app) setDashboardLanesExpanded(open bool) {
	if a.dashboard != nil {
		a.dashboard.setLanesExpanded(open)
	}
}

func (a *app) setDashboardMapExpanded(open bool) {
	if a.dashboard != nil {
		a.dashboard.mapExpanded.Set(open)
		if !open {
			a.dashboard.mapExitsHovered.Set(false)
			a.dashboard.exitOrder.resetFrozen()
		}
		if a.dashboard.mapExitsScroll != nil {
			a.dashboard.mapExitsScroll.ScrollTo(0, 0)
		}
	}
	a.dashboardExpandedMapCam.reset()
	if a.dashboard != nil {
		a.dashboard.bumpExpandedMapCam()
	}
}

func (a *app) setDashboardSelectedMap(clusterKey, nodeID string) {
	if a.dashboard != nil {
		a.dashboard.setSelectedMap(clusterKey, nodeID)
	}
}

func (a *app) setDashboardHoveredMap(clusterKey, nodeID string) {
	if a.dashboard != nil {
		a.dashboard.setHoveredMap(clusterKey, nodeID)
	}
}

func (a *app) setDashboardFailureDrawerOpen(open bool) {
	if a.dashboard != nil {
		a.dashboard.setFailureDrawerOpen(open)
	}
}

func (a *app) setDashboardEwmaHelpOpen(open bool) {
	if a.dashboard != nil {
		a.dashboard.setEwmaHelpOpen(open)
	}
}

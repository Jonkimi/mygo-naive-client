package app

import (
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"

	"naive-client/internal/config"
	"naive-client/internal/routing"
	"naive-client/internal/tailnet"
	"naive-client/internal/warp"
	"naive-client/locales"
)

// uiSignals holds the reactive 1.0 signal surface for *app.
// All persisted configuration domains treat their Signals and Stores as the
// UI-thread single source of truth; background goroutines read only from
// lock-free immutable snapshots (snapshotState / snapshotServices / getGatewaySnapshot).
type uiSignals struct {
	// Global app & navigation
	appearance       *ui.Signal[string]
	appIcon          *ui.Signal[string]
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

// ensureStateSignals lazily initializes any nil persisted-state signals, stores,
// or domain UI state structs (e.g. on minimal &app{} instances in unit tests),
// while preserving any already-initialized signals such as activeTab.
func (a *app) ensureStateSignals(seed PersistedState) {
	appIcon := seed.AppIcon
	if appIcon == "" {
		appIcon = appIconBoth
	}
	if a.sig.appearance == nil {
		a.sig.appearance = ui.NewSignal(seed.Appearance)
	}
	if a.sig.appIcon == nil {
		a.sig.appIcon = ui.NewSignal(appIcon)
	}
	if a.sig.language == nil {
		a.sig.language = ui.NewSignal(seed.Language)
	}
	if a.sig.sidebarCollapsed == nil {
		a.sig.sidebarCollapsed = ui.NewSignal(seed.SidebarCollapsed)
	}
	if a.sig.activeTab == nil {
		a.sig.activeTab = ui.NewSignal(TabDashboard)
	}
	if a.sig.trafficMode == nil {
		a.sig.trafficMode = ui.NewSignal(seed.TrafficMode)
	}
	if a.sig.routingRules == nil {
		a.sig.routingRules = ui.NewStore(cloneRoutingRules(seed.RoutingRules))
	}
	if a.sig.routingFinal == nil {
		a.sig.routingFinal = ui.NewSignalFunc(cloneRouteAction(seed.RoutingFinal), routeActionEqual)
	}
	if a.sig.services == nil {
		a.sig.services = ui.NewStore(cloneServices(seed.Services))
	}
	if a.sig.nodeSortMode == nil {
		a.sig.nodeSortMode = ui.NewSignal(normalizeNodeSortMode(seed.NodeSortMode))
	}
	if a.sig.runningIDs == nil {
		a.sig.runningIDs = ui.NewSignalFunc(map[string]bool{}, maps.Equal)
	}
	if a.sig.runningCount == nil {
		a.sig.runningCount = ui.NewSignal(0)
	}
	if a.sig.geoDataReady == nil {
		a.sig.geoDataReady = ui.NewSignal(false)
	}
	if a.sig.gatewayStatusRev == nil {
		a.sig.gatewayStatusRev = ui.NewSignal[uint64](0)
	}
	if a.sig.tailnetRev == nil {
		a.sig.tailnetRev = ui.NewSignal[uint64](0)
	}
	if a.sig.coreVersionsRev == nil {
		a.sig.coreVersionsRev = ui.NewSignal[uint64](0)
	}
	if a.sig.telemetryRev == nil {
		a.sig.telemetryRev = ui.NewSignal[uint64](0)
	}
	if a.sig.serviceStatusRev == nil {
		a.sig.serviceStatusRev = ui.NewSignal[uint64](0)
	}
	if a.sig.logStreamRev == nil {
		a.sig.logStreamRev = ui.NewSignal[uint64](0)
	}
	if a.sig.latencySortRev == nil {
		a.sig.latencySortRev = ui.NewSignal[uint64](0)
	}
	if a.logs == nil {
		a.logs = newLogsState(seed.LogLevel)
	}
	if a.dashboard == nil {
		a.dashboard = newDashboardUIState(seed.DashboardTopologyView, seed.DashboardMapProjection)
	}
	if a.insights == nil {
		a.insights = newInsightsUIState(seed)
	}
	if a.cloudflareUI == nil {
		a.cloudflareUI = newCloudflareUIState(seed.Cloudflare)
	}
	if a.tailnetUI == nil {
		a.tailnetUI = newTailnetUIState(seed)
	}
	if a.settingsUI == nil {
		a.settingsUI = newSettingsUIState(seed)
	}
}

func (a *app) initSignals(st PersistedState) {
	a.ensureStateSignals(st)
}

func bumpRev(sig *ui.Signal[uint64]) {
	if sig != nil {
		sig.Set(sig.Peek() + 1)
	}
}

func (a *app) appearance() string {
	if a.sig.appearance != nil {
		if v := a.sig.appearance.Peek(); v != "" {
			return v
		}
	}
	return appearanceSystem
}

func (a *app) setAppearance(mode string) {
	if a.sig.appearance == nil {
		a.sig.appearance = ui.NewSignal(mode)
	} else {
		a.sig.appearance.Set(mode)
	}
	a.commitUIPref()
}

func (a *app) appIcon() string {
	if a.sig.appIcon != nil {
		if v := a.sig.appIcon.Peek(); v != "" {
			return v
		}
	}
	return appIconBoth
}

func (a *app) setAppIcon(mode string) {
	if mode == "" {
		mode = appIconBoth
	}
	if a.sig.appIcon == nil {
		a.sig.appIcon = ui.NewSignal(mode)
	} else {
		a.sig.appIcon.Set(mode)
	}
	a.commitUIPref()
	a.applyAppIconPolicy()
}

func (a *app) language() string {
	if a.sig.language != nil {
		return a.sig.language.Peek()
	}
	return locales.LangSystem
}

func (a *app) setLanguage(lang string) {
	if a.sig.language == nil {
		a.sig.language = ui.NewSignal(lang)
	} else {
		a.sig.language.Set(lang)
	}
	a.applyLanguagePolicy()
	a.commitUIPref()
}

func (a *app) sidebarCollapsed() bool {
	if a.sig.sidebarCollapsed != nil {
		return a.sig.sidebarCollapsed.Peek()
	}
	return false
}

func (a *app) setSidebarCollapsed(collapsed bool) {
	if a.sig.sidebarCollapsed == nil {
		a.sig.sidebarCollapsed = ui.NewSignal(collapsed)
	} else {
		a.sig.sidebarCollapsed.Set(collapsed)
	}
	a.commitUIPref()
}

func (a *app) logLevel() string {
	if a.logs != nil && a.logs.engineLevel != nil {
		return normalizeLogLevel(a.logs.engineLevel.Peek())
	}
	return normalizeLogLevel("")
}

func (a *app) blockerEnabled() bool {
	if a.insights != nil && a.insights.blockerEnabled != nil {
		return a.insights.blockerEnabled.Peek()
	}
	return true
}

func (a *app) setBlockerEnabledSignal(enabled bool) {
	if a.insights == nil {
		a.insights = newInsightsUIState(defaultPersistedState())
	}
	a.insights.blockerEnabled.Set(enabled)
}

func (a *app) blockerBlockAds() bool {
	if a.insights != nil && a.insights.blockerBlockAds != nil {
		return a.insights.blockerBlockAds.Peek()
	}
	return true
}

func (a *app) setBlockerBlockAdsSignal(enabled bool) {
	if a.insights == nil {
		a.insights = newInsightsUIState(defaultPersistedState())
	}
	a.insights.blockerBlockAds.Set(enabled)
}

func (a *app) blockerAllowlist() []string {
	if a.insights != nil && a.insights.blockerAllowlist != nil {
		return append([]string(nil), a.insights.blockerAllowlist.Peek()...)
	}
	return nil
}

func (a *app) blockerDenylist() []string {
	if a.insights != nil && a.insights.blockerDenylist != nil {
		return append([]string(nil), a.insights.blockerDenylist.Peek()...)
	}
	return nil
}

func (a *app) blockerSubscriptions() []string {
	if a.insights != nil && a.insights.blockerSubscriptions != nil {
		return append([]string(nil), a.insights.blockerSubscriptions.Peek()...)
	}
	return nil
}

func (a *app) tailnetEnabled() bool {
	if a.tailnetUI != nil && a.tailnetUI.enabled != nil {
		return a.tailnetUI.enabled.Peek()
	}
	return false
}

func (a *app) tailnetMode() string {
	if a.tailnetUI != nil && a.tailnetUI.mode != nil {
		return a.tailnetUI.mode.Peek()
	}
	return string(tailnet.ModeAuto)
}

func (a *app) setTailnetMode(enabled bool, mode tailnet.Mode) {
	if a.tailnetUI == nil {
		a.tailnetUI = newTailnetUIState(defaultPersistedState())
	}
	a.tailnetUI.enabled.Set(enabled)
	a.tailnetUI.mode.Set(string(mode))
	a.tailnetUI.modeIdx.Set(tailnetModeToIndex(enabled, string(mode)))
}

func (a *app) tailnetAuthKey() string {
	if a.tailnetUI != nil && a.tailnetUI.authKey != nil {
		return a.tailnetUI.authKey.Peek()
	}
	return ""
}

func (a *app) tailnetExposeMixedPort() bool {
	if a.tailnetUI != nil && a.tailnetUI.exposeMixed != nil {
		return a.tailnetUI.exposeMixed.Peek()
	}
	return false
}

func (a *app) tailnetAdvertiseExit() bool {
	if a.tailnetUI != nil && a.tailnetUI.advertiseExit != nil {
		return a.tailnetUI.advertiseExit.Peek()
	}
	return false
}

func (a *app) tailnetAcceptRoutes() bool {
	if a.tailnetUI != nil && a.tailnetUI.acceptRoutes != nil {
		return a.tailnetUI.acceptRoutes.Peek()
	}
	return true
}

func (a *app) tailnetAdvertiseRoutes() []string {
	if a.tailnetUI != nil && a.tailnetUI.advertiseRoutes != nil {
		return append([]string(nil), a.tailnetUI.advertiseRoutes.Peek()...)
	}
	return nil
}

func (a *app) setTailnetAdvertiseRoutes(routes []string) {
	if a.tailnetUI == nil {
		a.tailnetUI = newTailnetUIState(defaultPersistedState())
	}
	reconcileStringStore(a.tailnetUI.advertiseRoutes, routes)
}

func (a *app) cloudflareConfig() warp.Config {
	if a.cloudflareUI != nil {
		return a.cloudflareUI.exportConfig()
	}
	return defaultPersistedState().Cloudflare
}

func (a *app) getCloudflareAccount() warp.Account {
	if a.cloudflareUI != nil && a.cloudflareUI.account != nil {
		return a.cloudflareUI.account.Peek().Clone()
	}
	return warp.Account{}
}

func (a *app) setCloudflareAccountSignal(acc warp.Account) {
	if a.cloudflareUI == nil {
		a.cloudflareUI = newCloudflareUIState(defaultPersistedState().Cloudflare)
	}
	a.cloudflareUI.account.Set(acc.Clone())
}

func (a *app) setCloudflareDefaultMode(mode warp.Mode) {
	if a.cloudflareUI == nil {
		a.cloudflareUI = newCloudflareUIState(defaultPersistedState().Cloudflare)
	}
	a.cloudflareUI.defaultMode.Set(mode)
}

func (a *app) setCloudflareChainedMode(mode warp.Mode) {
	if a.cloudflareUI == nil {
		a.cloudflareUI = newCloudflareUIState(defaultPersistedState().Cloudflare)
	}
	a.cloudflareUI.chainedMode.Set(mode)
}

func (a *app) setCloudflareCleanEndpoint(ip string, port int, rawInput string) {
	if a.cloudflareUI == nil {
		a.cloudflareUI = newCloudflareUIState(defaultPersistedState().Cloudflare)
	}
	a.cloudflareUI.cleanIP.Set(ip)
	a.cloudflareUI.cleanPort.Set(port)
	a.cloudflareUI.warpCleanEndpointInput.Set(rawInput)
}

func (a *app) setCloudflareTunnelProtocol(proto string) {
	if a.cloudflareUI == nil {
		a.cloudflareUI = newCloudflareUIState(defaultPersistedState().Cloudflare)
	}
	a.cloudflareUI.tunnelProtocol.Set(proto)
}

func (a *app) autoCheckUpdate() bool {
	if a.settingsUI != nil && a.settingsUI.autoCheckUpdate != nil {
		return a.settingsUI.autoCheckUpdate.Peek()
	}
	return true
}

func (a *app) autoCheckXray() bool {
	if a.settingsUI != nil && a.settingsUI.autoCheckXray != nil {
		return a.settingsUI.autoCheckXray.Peek()
	}
	return true
}

func (a *app) autoUpdateCore() bool {
	if a.settingsUI != nil && a.settingsUI.autoUpdateCore != nil {
		return a.settingsUI.autoUpdateCore.Peek()
	}
	return true
}

func (a *app) autoUpdateXray() bool {
	if a.settingsUI != nil && a.settingsUI.autoUpdateXray != nil {
		return a.settingsUI.autoUpdateXray.Peek()
	}
	return true
}

func (a *app) useRunningServiceForUpd() bool {
	if a.settingsUI != nil && a.settingsUI.useRunningServiceForUpd != nil {
		return a.settingsUI.useRunningServiceForUpd.Peek()
	}
	return true
}

func (a *app) autoProbeOnStart() bool {
	if a.settingsUI != nil && a.settingsUI.autoProbeOnStart != nil {
		return a.settingsUI.autoProbeOnStart.Peek()
	}
	return true
}

func (a *app) autoProbePeriodic() bool {
	if a.settingsUI != nil && a.settingsUI.autoProbePeriodic != nil {
		return a.settingsUI.autoProbePeriodic.Peek()
	}
	return true
}

func (a *app) autoProbeInterval() int {
	if a.settingsUI != nil && a.settingsUI.autoProbeInterval != nil {
		return a.settingsUI.autoProbeInterval.Peek()
	}
	return 5
}

func (a *app) githubMirror() string {
	if a.settingsUI != nil && a.settingsUI.githubMirror != nil {
		return a.settingsUI.githubMirror.Peek()
	}
	return ""
}

func (a *app) updateProxy() string {
	if a.settingsUI != nil && a.settingsUI.updateProxy != nil {
		return a.settingsUI.updateProxy.Peek()
	}
	return ""
}

func (a *app) probeURL() string {
	if a.settingsUI != nil && a.settingsUI.probeURL != nil {
		return a.settingsUI.probeURL.Peek()
	}
	return defaultProbeURL
}

func (a *app) downloadTestURL() string {
	if a.settingsUI != nil && a.settingsUI.downloadTestURL != nil {
		return a.settingsUI.downloadTestURL.Peek()
	}
	return defaultDownloadURL
}

func (a *app) customNaiveBinaryPath() string {
	if a.settingsUI != nil && a.settingsUI.customNaiveBinaryPath != nil {
		return a.settingsUI.customNaiveBinaryPath.Peek()
	}
	return ""
}

func (a *app) customXrayBinaryPath() string {
	if a.settingsUI != nil && a.settingsUI.customXrayBinaryPath != nil {
		return a.settingsUI.customXrayBinaryPath.Peek()
	}
	return ""
}

func (a *app) coreVersionMeta() coreVersionMeta {
	if a.settingsUI != nil && a.settingsUI.coreVersions != nil {
		return a.settingsUI.coreVersions.Peek()
	}
	return coreVersionMeta{}
}

func (a *app) updateCoreVersionMeta(fn func(m *coreVersionMeta)) {
	if fn == nil {
		return
	}
	if a.settingsUI == nil {
		a.settingsUI = newSettingsUIState(defaultPersistedState())
	}
	a.settingsUI.coreVersions.Update(fn)
}

func (a *app) servicesSnapshot() []config.Service {
	if a.sig.services != nil {
		return cloneServices(a.sig.services.Peek())
	}
	return nil
}

func (a *app) servicesLen() int {
	if a.sig.services != nil {
		return len(a.sig.services.Peek())
	}
	return 0
}

func (a *app) setServices(svcs []config.Service) {
	cloned := cloneServices(svcs)
	if a.sig.services == nil {
		a.sig.services = ui.NewStore(cloned)
		return
	}
	a.sig.services.Update(func(dst *[]config.Service) {
		ui.Reconcile(dst, cloned, func(s config.Service) string { return s.ID })
	})
}

func (a *app) updateServices(fn func(svcs []config.Service) []config.Service) {
	if fn == nil {
		return
	}
	a.setServices(fn(a.servicesSnapshot()))
}

func (a *app) routingRulesSnapshot() []routing.Rule {
	if a.sig.routingRules != nil {
		return cloneRoutingRules(a.sig.routingRules.Peek())
	}
	return routing.DefaultPresets()
}

func (a *app) routingRulesLen() int {
	if a.sig.routingRules != nil {
		return len(a.sig.routingRules.Peek())
	}
	return len(routing.DefaultPresets())
}

func (a *app) setRoutingRules(rules []routing.Rule) {
	cloned := cloneRoutingRules(rules)
	if a.sig.routingRules == nil {
		a.sig.routingRules = ui.NewStore(cloned)
		return
	}
	a.sig.routingRules.Update(func(dst *[]routing.Rule) {
		ui.Reconcile(dst, cloned, func(r routing.Rule) string { return r.ID })
	})
}

func (a *app) updateRoutingRules(fn func(rules []routing.Rule) []routing.Rule) {
	if fn == nil {
		return
	}
	a.setRoutingRules(fn(a.routingRulesSnapshot()))
}

func (a *app) routingFinal() routing.RouteAction {
	if a.sig.routingFinal != nil {
		return cloneRouteAction(a.sig.routingFinal.Peek())
	}
	return routing.RouteAction{Type: routing.ActionProxyPool}
}

func (a *app) setRoutingFinal(act routing.RouteAction) {
	cloned := cloneRouteAction(act)
	if a.sig.routingFinal == nil {
		a.sig.routingFinal = ui.NewSignalFunc(cloned, routeActionEqual)
		return
	}
	a.sig.routingFinal.Set(cloned)
}

func (a *app) ensureSettingsUIState() *settingsUIState {
	if a.settingsUI == nil {
		a.settingsUI = newSettingsUIState(defaultPersistedState())
	}
	return a.settingsUI
}

func (a *app) gatewayEnabled() bool {
	if a.settingsUI != nil && a.settingsUI.gatewayEnabled != nil {
		return a.settingsUI.gatewayEnabled.Peek()
	}
	return true
}

func (a *app) setGatewayEnabled(enabled bool) {
	a.ensureSettingsUIState().gatewayEnabled.Set(enabled)
}

func (a *app) gatewayPort() int {
	if a.settingsUI != nil && a.settingsUI.gatewayPort != nil {
		return a.settingsUI.gatewayPort.Peek()
	}
	return 10809
}

func (a *app) setGatewayPort(port int) {
	s := a.ensureSettingsUIState()
	s.gatewayPort.Set(port)
	if port > 0 {
		if cur, err := strconv.Atoi(strings.TrimSpace(s.gatewayPortInput.Peek())); err != nil || cur != port {
			s.gatewayPortInput.Set(strconv.Itoa(port))
		}
	} else {
		s.gatewayPortInput.Set("")
	}
}

func (a *app) gatewayAllowLAN() bool {
	if a.settingsUI != nil && a.settingsUI.gatewayAllowLAN != nil {
		return a.settingsUI.gatewayAllowLAN.Peek()
	}
	return false
}

func (a *app) setGatewayAllowLAN(allow bool) {
	a.ensureSettingsUIState().gatewayAllowLAN.Set(allow)
}

func (a *app) domesticDNS() string {
	if a.settingsUI != nil && a.settingsUI.domesticDNS != nil {
		return a.settingsUI.domesticDNS.Peek()
	}
	return ""
}

func (a *app) setDomesticDNS(dns string) {
	a.ensureSettingsUIState().domesticDNS.Set(dns)
}

func (a *app) remoteDNS() string {
	if a.settingsUI != nil && a.settingsUI.remoteDNS != nil {
		return a.settingsUI.remoteDNS.Peek()
	}
	return ""
}

func (a *app) setRemoteDNS(dns string) {
	a.ensureSettingsUIState().remoteDNS.Set(dns)
}

func (a *app) bootstrapDNS() string {
	if a.settingsUI != nil && a.settingsUI.bootstrapDNS != nil {
		return a.settingsUI.bootstrapDNS.Peek()
	}
	return ""
}

func (a *app) setBootstrapDNS(dns string) {
	a.ensureSettingsUIState().bootstrapDNS.Set(dns)
}

func (a *app) dnsStrategy() string {
	if a.settingsUI != nil && a.settingsUI.dnsStrategy != nil {
		return normalizeDNSStrategy(a.settingsUI.dnsStrategy.Peek(), false)
	}
	return "prefer_ipv4"
}

func (a *app) setDNSStrategy(strategy string) {
	a.ensureSettingsUIState().dnsStrategy.Set(normalizeDNSStrategy(strategy, false))
}

func (a *app) preferIPv4() bool {
	st := a.dnsStrategy()
	return st == "ipv4_only" || st == "prefer_ipv4"
}

func (a *app) directDNSStrategy() string {
	if a.settingsUI != nil && a.settingsUI.directDNSStrategy != nil {
		return normalizeOptionalDNSStrategy(a.settingsUI.directDNSStrategy.Peek())
	}
	return ""
}

func (a *app) setDirectDNSStrategy(strategy string) {
	a.ensureSettingsUIState().directDNSStrategy.Set(normalizeOptionalDNSStrategy(strategy))
}

func (a *app) proxyDNSStrategy() string {
	if a.settingsUI != nil && a.settingsUI.proxyDNSStrategy != nil {
		return normalizeOptionalDNSStrategy(a.settingsUI.proxyDNSStrategy.Peek())
	}
	return ""
}

func (a *app) setProxyDNSStrategy(strategy string) {
	a.ensureSettingsUIState().proxyDNSStrategy.Set(normalizeOptionalDNSStrategy(strategy))
}

func (a *app) dnsOptimisticCache() bool {
	if a.settingsUI != nil && a.settingsUI.dnsOptimisticCache != nil {
		return a.settingsUI.dnsOptimisticCache.Peek()
	}
	return true
}

func (a *app) setDNSOptimisticCache(enabled bool) {
	a.ensureSettingsUIState().dnsOptimisticCache.Set(enabled)
}

func (a *app) trafficMode() string {
	if a.sig.trafficMode != nil {
		return a.sig.trafficMode.Peek()
	}
	return "port"
}

func (a *app) setTrafficModeSignal(mode string) {
	if a.sig.trafficMode == nil {
		a.sig.trafficMode = ui.NewSignal(mode)
		return
	}
	a.sig.trafficMode.Set(mode)
}

func (a *app) systemProxyBypass() []string {
	if a.settingsUI != nil && a.settingsUI.systemProxyBypass != nil {
		return append([]string(nil), a.settingsUI.systemProxyBypass.Peek()...)
	}
	return nil
}

func (a *app) setSystemProxyBypass(bypass []string) {
	reconcileStringStore(a.ensureSettingsUIState().systemProxyBypass, bypass)
}

func (a *app) activeTabID() TabID {
	if a.sig.activeTab == nil {
		return TabDashboard
	}
	return a.sig.activeTab.Peek()
}

func (a *app) setActiveTab(tab TabID) {
	if a.sig.activeTab == nil {
		a.sig.activeTab = ui.NewSignal(tab)
		return
	}
	a.sig.activeTab.Set(tab)
}

func (a *app) setGeoDataReady(ready bool) {
	if a.sig.geoDataReady == nil {
		a.sig.geoDataReady = ui.NewSignal(ready)
		return
	}
	a.sig.geoDataReady.Set(ready)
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

// bumpConfigViewRevs notifies cross-domain status/summary views whose derived
// text or badges depend on nodes, routing rules, or global configuration.
func (a *app) bumpConfigViewRevs() {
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
	if a.sig.trafficMode != nil {
		a.sig.trafficMode.Set(a.getTrafficMode())
	}
	bumpRev(a.sig.serviceStatusRev)
	bumpRev(a.sig.logStreamRev)
	bumpRev(a.sig.gatewayStatusRev)
	bumpRev(a.sig.coreVersionsRev)
	bumpRev(a.sig.tailnetRev)
	a.syncKeepRunning()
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

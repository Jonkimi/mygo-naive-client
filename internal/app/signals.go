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
	appearance         *ui.Signal[string]
	language           *ui.Signal[string]
	activeTab          *ui.Signal[TabID]
	activeRuleDrawerID *ui.Signal[string]
	routingRules       *ui.Signal[[]routing.Rule]
	routingFinal       *ui.Signal[routing.RouteAction]
	services           *ui.Signal[[]config.Service]
	runningIDs         *ui.Signal[map[string]bool]
	runningCount       *ui.Signal[int]
	geoDataReady       *ui.Signal[bool]
}

func (a *app) initSignals() {
	a.sig = uiSignals{
		appearance:         ui.NewSignal(a.state.Appearance),
		language:           ui.NewSignal(a.state.Language),
		activeTab:          ui.NewSignal(a.activeTab),
		activeRuleDrawerID: ui.NewSignal(a.activeRuleDrawerID),
		routingRules:       ui.NewSignalFunc(cloneRoutingRules(a.state.RoutingRules), routingRulesEqual),
		routingFinal:       ui.NewSignalFunc(cloneRouteAction(a.state.RoutingFinal), routeActionEqual),
		services:           ui.NewSignalFunc(cloneServices(a.state.Services), nil),
		runningIDs:         ui.NewSignalFunc(map[string]bool{}, maps.Equal),
		runningCount:       ui.NewSignal(0),
		geoDataReady:       ui.NewSignal(a.geoDataReady),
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

func (a *app) setActiveRuleDrawerID(id string) {
	a.activeRuleDrawerID = id
	if a.sig.activeRuleDrawerID != nil {
		a.sig.activeRuleDrawerID.Set(id)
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
	a.sig.routingRules.Set(cloneRoutingRules(a.state.RoutingRules))
	a.sig.routingFinal.Set(cloneRouteAction(a.state.RoutingFinal))
	if a.sig.services != nil {
		a.sig.services.Set(cloneServices(a.state.Services))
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
		if c := ui.Current(); c != nil {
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

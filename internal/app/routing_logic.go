package app

import (
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"

	"naive-client/internal/config"
	"naive-client/internal/routing"
	"naive-client/internal/runner"
)

type resolvedTargetNode struct {
	Service   config.Service
	Online    bool
	Missing   bool
	MissingID string
}

type targetResolution struct {
	CandidateIDs   []string
	OnlineNodes    []config.Service
	OfflineNodes   []config.Service
	OnlineCount    int
	MissingNodeIDs []string
	FallbackOnline int
}

func (a *app) activeRunningCount() int {
	if a.mgr == nil {
		return 0
	}
	return a.mgr.RunningOrStartingCount()
}

func resolveRuntimeService(svc config.Service, rt runner.Status) config.Service {
	if svc.EffectiveEngine() != config.EngineSidecar {
		return svc
	}
	isActive := rt.State == runner.StateRunning || rt.State == runner.StateStarting
	if !isActive || rt.AllocatedPort <= 0 {
		return svc
	}
	primary := svc.PrimaryListen()
	ep, parseErr := config.ParseListenURI(primary)
	if parseErr == nil && ep.Port > 0 {
		return svc
	}
	proto := "socks"
	host := "127.0.0.1"
	auth := ""
	if parseErr == nil {
		if ep.Proto != "" {
			proto = ep.Proto
		}
		if ep.Addr != "" && ep.Addr != "0.0.0.0" && ep.Addr != "::" {
			host = ep.Addr
		}
		if ep.User != "" || ep.Pass != "" {
			if ep.Pass != "" {
				auth = url.UserPassword(ep.User, ep.Pass).String() + "@"
			} else {
				auth = url.PathEscape(ep.User) + "@"
			}
		}
	}
	resolved := fmt.Sprintf("%s://%s%s", proto, auth, net.JoinHostPort(host, strconv.Itoa(rt.AllocatedPort)))
	if len(svc.Listens) == 0 {
		svc.Listens = []string{resolved}
	} else {
		listens := make([]string, len(svc.Listens))
		copy(listens, svc.Listens)
		listens[0] = resolved
		svc.Listens = listens
	}
	return svc
}

func (a *app) resolveDisplayService(svc config.Service) config.Service {
	if a == nil || a.mgr == nil {
		return svc
	}
	return resolveRuntimeService(svc, a.mgr.StatusOf(svc.ID))
}

func (a *app) serviceOrBuiltinWarp(id string) (config.Service, bool) {
	for _, s := range a.state.Services {
		if s.ID == id {
			return s, true
		}
	}
	if id == config.BuiltinWarpServiceID {
		cat := a.catalog()
		name := cat.BuiltinWarpNodeName()
		if name == "" {
			name = "Cloudflare WARP"
		}
		return config.Service{
			ID:       config.BuiltinWarpServiceID,
			Name:     name,
			Protocol: config.ProtoWARP,
			Engine:   config.EngineSingBox,
		}, true
	}
	return config.Service{}, false
}

func (a *app) allSelectableNodes() []config.Service {
	var list []config.Service
	var builtin *config.Service
	for _, s := range a.state.Services {
		if s.IsBuiltinWarp() {
			cp := s
			builtin = &cp
			continue
		}
		list = append(list, s)
	}
	if builtin != nil {
		list = append(list, *builtin)
	} else {
		if bw, ok := a.serviceOrBuiltinWarp(config.BuiltinWarpServiceID); ok {
			list = append(list, bw)
		}
	}
	return list
}

func (a *app) resolveActionTargets(act routing.RouteAction, precomputedRunning ...map[string]bool) targetResolution {
	var running map[string]bool
	if len(precomputedRunning) > 0 && precomputedRunning[0] != nil {
		running = precomputedRunning[0]
	} else if a.mgr != nil {
		running = a.mgr.RunningServiceIDs()
	}

	var res targetResolution
	if !act.IsProxyAction() {
		return res
	}

	targets := act.NormalizedTargets()
	seenCand := make(map[string]bool)
	seenOffline := make(map[string]bool)
	addCandidateSvc := func(s config.Service, recordOffline bool) {
		if running[s.ID] {
			if seenCand[s.ID] {
				return
			}
			seenCand[s.ID] = true
			res.CandidateIDs = append(res.CandidateIDs, s.ID)
			res.OnlineNodes = append(res.OnlineNodes, s)
			res.OnlineCount++
			return
		}
		if recordOffline && !seenOffline[s.ID] {
			seenOffline[s.ID] = true
			res.OfflineNodes = append(res.OfflineNodes, s)
		}
	}

	if len(targets) == 0 {
		for _, s := range a.state.Services {
			if s.IsBuiltinWarp() {
				continue
			}
			addCandidateSvc(s, true)
		}
		return res
	}

	seenMissing := make(map[string]bool)
	for _, t := range targets {
		switch t.Kind {
		case routing.TargetNode:
			var realSvc *config.Service
			for i := range a.state.Services {
				if a.state.Services[i].ID == t.Value {
					realSvc = &a.state.Services[i]
					break
				}
			}
			if realSvc != nil {
				addCandidateSvc(*realSvc, true)
				continue
			}
			if _, ok := a.serviceOrBuiltinWarp(t.Value); ok {
				continue
			}
			if !seenMissing[t.Value] {
				seenMissing[t.Value] = true
				res.MissingNodeIDs = append(res.MissingNodeIDs, t.Value)
			}
		case routing.TargetTag:
			for _, s := range a.state.Services {
				for _, st := range s.Tags {
					if strings.EqualFold(strings.TrimSpace(st), strings.TrimSpace(t.Value)) {
						addCandidateSvc(s, true)
						break
					}
				}
			}
		}
	}

	if act.FallbackToPool {
		for _, s := range a.state.Services {
			if s.IsBuiltinWarp() || seenCand[s.ID] {
				continue
			}
			if running[s.ID] {
				seenCand[s.ID] = true
				res.CandidateIDs = append(res.CandidateIDs, s.ID)
				res.OnlineNodes = append(res.OnlineNodes, s)
				res.FallbackOnline++
			}
		}
	}
	return res
}

func (a *app) activeNodesForTags(tags []string, precomputedRunning ...map[string]bool) int {
	if a.mgr == nil || len(tags) == 0 {
		return 0
	}
	var refs []routing.TargetRef
	for _, t := range tags {
		refs = append(refs, routing.TargetRef{Kind: routing.TargetTag, Value: t})
	}
	return a.resolveActionTargets(routing.NewProxyAction(refs, routing.DispatchSmart, false), precomputedRunning...).OnlineCount
}

func (a *app) allKnownServiceTags() []string {
	seen := make(map[string]bool)
	var list []string
	for _, s := range a.state.Services {
		for _, t := range s.Tags {
			t = strings.TrimSpace(t)
			if t != "" && !seen[strings.ToLower(t)] {
				seen[strings.ToLower(t)] = true
				list = append(list, t)
			}
		}
	}
	return list
}

func (a *app) allKnownNodeEditorTags() []string {
	seen := make(map[string]bool)
	var list []string
	appendTag := func(t string) {
		t = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(t), "#"))
		if t == "" {
			return
		}
		key := strings.ToLower(t)
		if seen[key] {
			return
		}
		seen[key] = true
		list = append(list, t)
	}
	for _, t := range a.allKnownServiceTags() {
		appendTag(t)
	}
	for _, rule := range a.state.RoutingRules {
		for _, t := range rule.Action.GetTags() {
			appendTag(t)
		}
	}
	for _, t := range a.state.RoutingFinal.GetTags() {
		appendTag(t)
	}
	return list
}

func (a *app) preferredNodeForAction(act routing.RouteAction, targetHost string, precomputedRunning ...map[string]bool) string {
	if a.tracker == nil || a.mgr == nil || !act.IsProxyAction() {
		return ""
	}
	res := a.resolveActionTargets(act, precomputedRunning...)
	if len(res.CandidateIDs) == 0 {
		return ""
	}
	if targetHost == "" {
		targetHost = "example.com"
	}
	bestID, sc, ok := a.tracker.PeekBest(res.CandidateIDs, targetHost)
	if !ok {
		return ""
	}
	if s, found := a.serviceOrBuiltinWarp(bestID); found {
		if sc.EWMA > 0 {
			return fmt.Sprintf("驻留: %s (%dms)", s.Name, max(1, sc.EWMA.Milliseconds()))
		}
		return fmt.Sprintf("驻留: %s", s.Name)
	}
	return ""
}

func (a *app) preferredNodeForRule(rule routing.Rule, precomputedRunning ...map[string]bool) string {
	if !rule.Action.IsProxyAction() {
		return ""
	}
	targetHost := "example.com"
	if len(rule.DomainSuffix) > 0 {
		targetHost = rule.DomainSuffix[0]
	}
	return a.preferredNodeForAction(rule.Action, targetHost, precomputedRunning...)
}

func isRuleDomesticDNS(rule routing.Rule) bool {
	if rule.ID == "preset-lan-direct" || rule.ID == "preset-cn-direct" {
		return true
	}
	if rule.Action.Type == routing.ActionDirect {
		return true
	}
	if rule.Action.TargetsNode(config.BuiltinWarpServiceID) {
		for _, gs := range rule.GeoSite {
			clean := strings.ToLower(strings.TrimSpace(gs))
			if clean == "cn" || clean == "geolocation-cn" || clean == "tld-cn" {
				return true
			}
		}
		for _, gi := range rule.GeoIP {
			if strings.EqualFold(strings.TrimSpace(gi), "cn") {
				return true
			}
		}
	}
	return false
}

func isSingleWarpTarget(act routing.RouteAction) bool {
	targets := act.NormalizedTargets()
	return len(targets) == 1 &&
		targets[0].Kind == routing.TargetNode &&
		targets[0].Value == config.BuiltinWarpServiceID &&
		!act.FallbackToPool
}

func isDirectWarpRule(rule routing.Rule) bool {
	return isSingleWarpTarget(rule.Action) && isRuleDomesticDNS(rule)
}

func topActionIndexForRouteAction(act routing.RouteAction) int {
	switch act.Type {
	case routing.ActionDirect:
		return 1
	case routing.ActionBlock:
		return 2
	default:
		return 0
	}
}

func (a *app) openEditRuleFromDrawer(rule routing.Rule) {
	a.setActiveRuleDrawerID("")
	a.openEditRuleDialog(rule)
	a.ruleEditor.returnToDrawer = true
	a.syncRuleEditorSignals()
}

func (a *app) openEditFinalRuleFromDrawer() {
	a.setActiveRuleDrawerID("")
	a.openEditFinalRuleDialog()
	a.ruleEditor.returnToDrawer = true
	a.syncRuleEditorSignals()
}

func (a *app) dismissRuleEditorDrawer(reopenDetails bool) {
	wasReturn := a.ruleEditor.returnToDrawer && !a.ruleEditor.isNew
	targetID := a.ruleEditor.ruleID
	if a.ruleEditor.isFinal {
		targetID = "final"
	}
	a.ruleEditor.open = false
	a.ruleEditor.errText = ""
	a.ruleEditor.returnToDrawer = false
	a.syncRuleEditorSignals()
	if reopenDetails && wasReturn && targetID != "" {
		a.setActiveRuleDrawerID(targetID)
	}
}

func (a *app) openCreateRuleDialog() {
	a.ruleEditor = ruleEditorForm{
		open:            true,
		isNew:           true,
		ruleID:          fmt.Sprintf("rule-%d", len(a.state.RoutingRules)+1),
		name:            fmt.Sprintf("分流规则 %d", len(a.state.RoutingRules)+1),
		actionIndex:     0,
		directWarp:      false,
		targets:         nil,
		dispatchPolicy:  routing.DispatchSmart,
		strictIsolation: true,
		scroll:          ui.NewScrollState(),
	}
	a.syncRuleEditorSignals()
	a.syncRoutingSignals()
}

func (a *app) openEditRuleDialog(rule routing.Rule) {
	initTab := 0
	if len(rule.GeoSite) == 0 && len(rule.GeoIP) == 0 && (len(rule.DomainSuffix) > 0 || len(rule.IPCidr) > 0 || len(rule.DomainKeyword) > 0 || len(rule.DomainFull) > 0) {
		initTab = 1
	}

	actionIdx := topActionIndexForRouteAction(rule.Action)
	directWarp := false
	targets := rule.Action.NormalizedTargets()
	if isDirectWarpRule(rule) {
		actionIdx = 1
		directWarp = true
		targets = nil
	}

	a.ruleEditor = ruleEditorForm{
		open:             true,
		isNew:            false,
		ruleID:           rule.ID,
		name:             a.localizedRuleName(rule),
		desc:             a.localizedRuleDescription(rule),
		actionIndex:      actionIdx,
		directWarp:       directWarp,
		targets:          targets,
		dispatchPolicy:   rule.Action.EffectiveDispatchPolicy(),
		strictIsolation:  !rule.Action.FallbackToPool,
		domainsInput:     strings.Join(rule.DomainSuffix, "\n"),
		fullDomainsInput: strings.Join(rule.DomainFull, "\n"),
		cidrsInput:       strings.Join(rule.IPCidr, "\n"),
		keywordsInput:    strings.Join(rule.DomainKeyword, ", "),
		geosites:         append([]string(nil), rule.GeoSite...),
		geoips:           append([]string(nil), rule.GeoIP...),
		tab:              initTab,
		scroll:           ui.NewScrollState(),
	}
	a.syncRuleEditorSignals()
	a.syncRoutingSignals()
}

func (a *app) openEditFinalRuleDialog() {
	cat := a.catalog()
	a.ruleEditor = ruleEditorForm{
		open:            true,
		isNew:           false,
		isFinal:         true,
		ruleID:          "final-fallback",
		name:            cat.RoutingFinalFallback(),
		desc:            cat.RoutingFinalDesc(),
		actionIndex:     topActionIndexForRouteAction(a.state.RoutingFinal),
		targets:         a.state.RoutingFinal.NormalizedTargets(),
		dispatchPolicy:  a.state.RoutingFinal.EffectiveDispatchPolicy(),
		strictIsolation: !a.state.RoutingFinal.FallbackToPool,
		scroll:          ui.NewScrollState(),
	}
	a.syncRuleEditorSignals()
	a.syncRoutingSignals()
}

func (a *app) deleteRule(id string) {
	if strings.HasPrefix(id, "preset-") {
		return
	}
	var remaining []routing.Rule
	for _, r := range a.state.RoutingRules {
		if r.ID != id {
			remaining = append(remaining, r)
		}
	}
	a.state.RoutingRules = remaining
	a.saveState()
	a.toast("已删除分流规则")
}

func (a *app) isCnDirectWarpEnabled() bool {
	for _, r := range a.state.RoutingRules {
		if r.ID == "preset-cn-direct" {
			return r.Enabled && r.Action.TargetsNode(config.BuiltinWarpServiceID)
		}
	}
	return false
}

func (a *app) setCnDirectWarpEnabled(enabled bool) {
	idx := -1
	for i := range a.state.RoutingRules {
		if a.state.RoutingRules[i].ID == "preset-cn-direct" {
			idx = i
			break
		}
	}
	if idx < 0 {
		for _, def := range routing.DefaultPresets() {
			if def.ID == "preset-cn-direct" {
				a.state.RoutingRules = append(a.state.RoutingRules, def)
				idx = len(a.state.RoutingRules) - 1
				break
			}
		}
	}
	if idx >= 0 {
		if enabled {
			a.state.RoutingRules[idx].Enabled = true
			a.state.RoutingRules[idx].Action = routing.NewWarpTargetAction()
		} else {
			a.state.RoutingRules[idx].Action = routing.RouteAction{Type: routing.ActionDirect}
		}
	}
	a.saveState()
	if enabled {
		a.startBuiltinWarpService()
	}
}

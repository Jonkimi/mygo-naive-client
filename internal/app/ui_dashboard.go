//go:build mygo_v0_legacy

package app

import (
	"fmt"
	"math"
	"sort"
	"strings"
	"time"
	"unicode"

	"github.com/egoist/mygo/ui"

	"naive-client/internal/config"
	"naive-client/internal/routing"
	"naive-client/internal/runner"
	"naive-client/internal/tailnet"
	"naive-client/internal/telemetry"
)

const dashboardVisibleLanes = 4

type dashboardLaneStatus uint8

const (
	laneStatusHealthy dashboardLaneStatus = iota
	laneStatusWarn
	laneStatusBlock
	laneStatusIdle
)

type dashboardLaneItem struct {
	ID               string
	Name             string
	RegionCode       string // ISO-2 country code or "MESH", "BLOCK", "LAN", ""
	PrimaryNode      string
	PrimaryWarpBadge string // e.g. "+WARP", "WARP", "MASQUE", "WG"
	EWMAMs           int64  // 0 if unmeasured or block
	DownloadBps      float64
	UploadBps        float64
	TodayDownload    uint64
	TodayUpload      uint64
	TodayBytes       uint64
	Status           dashboardLaneStatus
	IsBlock          bool
	IsDirect         bool
	BlockedHits      int64
	BlockedRatePct   float64
	CandidateNodeID  []string
	RuleOrder        int
}

type dashboardPoolNodeItem struct {
	Service      config.Service
	Running      bool
	Probing      bool
	ProtocolText string
	EngineText   string
	PrimaryTag   string
	WarpChained  bool // true when chained proxy->WARP (EnableWARP on non-WARP node)
	EWMAMs       int64
	HasEWMA      bool
	SuccessRate  float64 // 0..100
	HasDials     bool
	Score        float64
	CircuitState telemetry.CircuitState
	IsBroken     bool
}

type dashboardSelectionFilter struct {
	Label   string
	LaneIDs map[string]bool
	NodeIDs map[string]bool
}

func (f *dashboardSelectionFilter) matchesLane(laneID string) bool {
	if f == nil || laneID == "" {
		return false
	}
	return f.LaneIDs[laneID]
}

func (f *dashboardSelectionFilter) matchesNode(nodeID string) bool {
	if f == nil || nodeID == "" {
		return false
	}
	return f.NodeIDs[nodeID]
}

type fanoutBranchVisual struct {
	Color  ui.Color
	Dashed bool
	Width  float32
	Alpha  float32
	Active bool
}

type fanoutLayoutSpec struct {
	Expanded     bool
	VisibleCount int
	HasStack     bool
	RowHeight    float32
	RowGap       float32
	DeckTotalH   float32
	DeckCenterY  float32
	ScrollY      float32
}

const (
	dashCollapsedRowH   float32 = 32
	dashCollapsedRowGap float32 = 5
	dashExpandedRowH    float32 = 40
	dashExpandedRowGap  float32 = 6
	dashDeckBtnH        float32 = 31
	dashDeckTotalH      float32 = 37 // 31px button + two 3px stacked deck peek bars
	dashFanoutWidth     float32 = 88
)

func (a *app) tunInterfaceName() string {
	a.gatewayMu.Lock()
	dev := a.tunDevice
	a.gatewayMu.Unlock()
	if dev != nil && strings.TrimSpace(dev.Name) != "" {
		return strings.TrimSpace(dev.Name)
	}
	return "utun"
}

func (a *app) isGatewayStarting() bool {
	a.gatewayMu.Lock()
	starting := a.gatewayStarting
	a.gatewayMu.Unlock()
	return starting
}

func (a *app) dashboardGatewayAddr() string {
	if gw := a.getGateway(); gw != nil {
		if addr := gw.LocalProxyAddr(); addr != "" {
			return addr
		}
	}
	port := a.state.GatewayPort
	if port <= 0 {
		port = 10809
	}
	return fmt.Sprintf("127.0.0.1:%d", port)
}

func (a *app) buildDashboardLanes(laneStats map[string]telemetry.LaneTrafficStats, running map[string]bool, blocked24h, total24h int64) []dashboardLaneItem {
	cat := a.catalog()
	prioritized := routing.PrioritizedRules(a.state.RoutingRules)
	lanes := make([]dashboardLaneItem, 0, len(prioritized)+2)

	blockRate := 0.0
	if total24h > 0 {
		blockRate = float64(blocked24h) / float64(total24h) * 100.0
	}
	blockerRuleCount := 0
	if a.blocker != nil {
		blockerRuleCount = a.blocker.RuleCount()
	}

	order := 0
	for _, r := range prioritized {
		if !r.Enabled {
			continue
		}
		item := a.buildLaneFromRule(r, laneStats[r.ID], running, blocked24h, blockRate, blockerRuleCount, order)
		lanes = append(lanes, item)
		order++
	}

	// Built-in Tailnet lane when Tailnet is enabled/running.
	if a.state.TailnetEnabled || (a.tailnetMgr != nil && a.tailnetMgr.Status().ActiveMode != tailnet.ModeOff && a.tailnetMgr.Status().Enabled) {
		st := laneStats[telemetry.LaneIDTailnet]
		tnStatus := tailnet.Status{}
		if a.tailnetMgr != nil {
			tnStatus = a.tailnetMgr.Status()
		}
		primary := a.dashboardTailnetPrimaryLabel(tnStatus)
		var ewmaMs int64
		if a.tracker != nil {
			if d := a.tracker.GetDirectEWMA("tailnet-direct"); d > 0 {
				ewmaMs = max(1, d.Milliseconds())
			}
		}
		lanes = append(lanes, dashboardLaneItem{
			ID:            telemetry.LaneIDTailnet,
			Name:          cat.DashboardLaneTailnet(),
			RegionCode:    "MESH",
			PrimaryNode:   primary,
			EWMAMs:        ewmaMs,
			DownloadBps:   st.DownloadBps,
			UploadBps:     st.UploadBps,
			TodayDownload: st.TodayDownload,
			TodayUpload:   st.TodayUpload,
			TodayBytes:    st.TodayDownload + st.TodayUpload,
			Status:        laneStatusHealthy,
			IsDirect:      true,
			RuleOrder:     order,
		})
		order++
	}

	// Fallback (Final) lane.
	finalRule := routing.Rule{
		ID:      telemetry.LaneIDFinal,
		Name:    cat.DashboardLaneFallback(),
		Enabled: true,
		Action:  a.state.RoutingFinal,
	}
	if finalRule.Action.Type == "" {
		finalRule.Action = routing.RouteAction{Type: routing.ActionProxyPool}
	}
	lanes = append(lanes, a.buildLaneFromRule(finalRule, laneStats[telemetry.LaneIDFinal], running, blocked24h, blockRate, blockerRuleCount, order))

	// Sort lanes so active/alert/high-volume lanes surface into the visible top 4 while low-activity rules stack below.
	sort.SliceStable(lanes, func(i, j int) bool {
		li, lj := lanes[i], lanes[j]
		rateI := li.DownloadBps + li.UploadBps
		rateJ := lj.DownloadBps + lj.UploadBps
		// 1. Live throughput descending.
		if (rateI > 0) != (rateJ > 0) {
			return rateI > 0
		}
		if rateI != rateJ {
			return rateI > rateJ
		}
		// 2. Today's cumulative volume descending.
		if li.TodayBytes != lj.TodayBytes {
			return li.TodayBytes > lj.TodayBytes
		}
		// 3. Warn/alert lanes surface ahead of zero-traffic lanes.
		if (li.Status == laneStatusWarn) != (lj.Status == laneStatusWarn) {
			return li.Status == laneStatusWarn
		}
		// 4. Preserve configured rule priority order.
		return li.RuleOrder < lj.RuleOrder
	})

	return lanes
}

func (a *app) buildLaneFromRule(
	r routing.Rule,
	st telemetry.LaneTrafficStats,
	running map[string]bool,
	blocked24h int64,
	blockRate float64,
	blockerRuleCount int,
	order int,
) dashboardLaneItem {
	cat := a.catalog()
	name := a.localizedRuleName(r)
	if r.ID == telemetry.LaneIDFinal {
		name = cat.DashboardLaneFallback()
	}

	item := dashboardLaneItem{
		ID:            r.ID,
		Name:          name,
		DownloadBps:   st.DownloadBps,
		UploadBps:     st.UploadBps,
		TodayDownload: st.TodayDownload,
		TodayUpload:   st.TodayUpload,
		TodayBytes:    st.TodayDownload + st.TodayUpload,
		Status:        laneStatusHealthy,
		RuleOrder:     order,
	}

	switch {
	case r.Action.Type == routing.ActionBlock || r.ID == telemetry.LaneIDBlockAds:
		item.RegionCode = "BLOCK"
		item.Status = laneStatusBlock
		item.IsBlock = true
		item.BlockedHits = blocked24h
		item.BlockedRatePct = blockRate
		if blockerRuleCount > 0 {
			item.PrimaryNode = cat.DashboardLaneRulesCount(formatCompactInt(int64(blockerRuleCount)))
		} else {
			item.PrimaryNode = cat.RoutingBlock()
		}

	case r.Action.Type == routing.ActionTailnet || r.Action.Type == routing.ActionTailnetExit:
		item.RegionCode = "MESH"
		item.IsDirect = true
		item.PrimaryNode = cat.DashboardLaneTailnetHost()
		if a.tracker != nil {
			if d := a.tracker.GetDirectEWMA("tailnet-direct"); d > 0 {
				item.EWMAMs = max(1, d.Milliseconds())
			}
		}

	case r.Action.Type == routing.ActionDirect:
		item.IsDirect = true
		if r.ID == telemetry.LaneIDLANDirect {
			item.RegionCode = "LAN"
		} else if isRuleDomesticDNS(r) {
			item.RegionCode = "CN"
		} else {
			item.RegionCode = "LAN"
		}
		item.PrimaryNode = cat.DashboardLaneDirect()
		if a.tracker != nil {
			if d := a.tracker.GetDirectEWMA("direct"); d > 0 {
				item.EWMAMs = max(1, d.Milliseconds())
			}
		}

	case r.Action.IsProxyAction():
		res := a.resolveActionTargets(r.Action, running)
		item.CandidateNodeID = append([]string(nil), res.CandidateIDs...)

		if isDirectWarpRule(r) || isSingleWarpTarget(r.Action) {
			item.PrimaryNode = cat.DashboardLaneWarp()
			if bw, ok := a.serviceOrBuiltinWarp(config.BuiltinWarpServiceID); ok {
				item.PrimaryWarpBadge = a.dashboardLaneWarpBadge(bw)
			} else {
				item.PrimaryWarpBadge = "WARP"
			}
			if isRuleDomesticDNS(r) {
				item.RegionCode = "CN"
			} else {
				item.RegionCode = ""
			}
			if a.tracker != nil {
				sc := a.tracker.GetScore(config.BuiltinWarpServiceID)
				if sc.EWMA > 0 {
					item.EWMAMs = max(1, sc.EWMA.Milliseconds())
				}
				if sc.CircuitState != telemetry.CircuitClosed {
					item.Status = laneStatusWarn
				}
			}
			item.IsDirect = isDirectWarpRule(r)
			break
		}

		if len(res.CandidateIDs) == 0 {
			item.PrimaryNode = cat.DashboardLaneNoActiveNodes()
			item.Status = laneStatusIdle
			break
		}

		// Inspect circuit health across candidate nodes.
		degradedCount := 0
		if a.tracker != nil {
			for _, id := range res.CandidateIDs {
				if sc := a.tracker.GetScore(id); sc.CircuitState != telemetry.CircuitClosed {
					degradedCount++
				}
			}
		}
		if degradedCount > 0 {
			item.Status = laneStatusWarn
		}

		targetHost := "example.com"
		if len(r.DomainSuffix) > 0 {
			targetHost = r.DomainSuffix[0]
		}
		bestID := res.CandidateIDs[0]
		if a.tracker != nil {
			if id, sc, ok := a.tracker.PeekBest(res.CandidateIDs, targetHost); ok && id != "" {
				bestID = id
				if sc.EWMA > 0 {
					item.EWMAMs = max(1, sc.EWMA.Milliseconds())
				}
			}
		}
		if svc, ok := a.serviceOrBuiltinWarp(bestID); ok {
			item.PrimaryNode = svc.Name
			item.PrimaryWarpBadge = a.dashboardLaneWarpBadge(svc)
			item.RegionCode = a.resolveNodeCountry(svc)
			if item.EWMAMs == 0 && a.mgr != nil {
				if rt := a.mgr.StatusOf(svc.ID); rt.Latency > 0 {
					item.EWMAMs = max(1, rt.Latency.Milliseconds())
				}
			}
		} else {
			item.PrimaryNode = cat.RoutingProxyPool()
		}
	}

	return item
}

func (a *app) dashboardLaneWarpBadge(svc config.Service) string {
	if svc.EffectiveProtocol() == config.ProtoWARP {
		if svc.IsBuiltinWarp() {
			if tr := strings.TrimPrefix(a.warpTransportPillLabel(svc), "WARP · "); tr != "" && tr != a.warpTransportPillLabel(svc) {
				return tr
			}
		}
		return "WARP"
	}
	if svc.EnableWARP {
		return "+WARP"
	}
	return ""
}

func (a *app) buildDashboardPoolNodes(running map[string]bool) []dashboardPoolNodeItem {
	items := make([]dashboardPoolNodeItem, 0, len(running))
	for _, svc := range a.state.Services {
		if svc.IsBuiltinWarp() || !running[svc.ID] {
			continue
		}
		var rt runner.Status
		if a.mgr != nil {
			rt = a.mgr.StatusOf(svc.ID)
		}
		var sc telemetry.QualityScore
		if a.tracker != nil {
			sc = a.tracker.GetScore(svc.ID)
		}
		var ewmaMs int64
		hasEWMA := false
		if sc.EWMA > 0 {
			ewmaMs = max(1, sc.EWMA.Milliseconds())
			hasEWMA = true
		} else if rt.Latency > 0 {
			ewmaMs = max(1, rt.Latency.Milliseconds())
			hasEWMA = true
		}
		tag := ""
		if len(svc.Tags) > 0 {
			tag = "#" + strings.TrimPrefix(strings.TrimSpace(svc.Tags[0]), "#")
		}
		warpChained := svc.EnableWARP && svc.EffectiveProtocol() != config.ProtoWARP
		items = append(items, dashboardPoolNodeItem{
			Service:      svc,
			Running:      true,
			Probing:      rt.Probing,
			ProtocolText: formatNodeProtocolLabel(svc),
			EngineText:   formatNodeEngineLabel(svc),
			PrimaryTag:   tag,
			WarpChained:  warpChained,
			EWMAMs:       ewmaMs,
			HasEWMA:      hasEWMA,
			SuccessRate:  sc.SuccessRate * 100.0,
			HasDials:     sc.TotalDials > 0,
			Score:        sc.Score,
			CircuitState: sc.CircuitState,
			IsBroken:     sc.IsBroken,
		})
	}

	sort.SliceStable(items, func(i, j int) bool {
		if items[i].Score != items[j].Score {
			return items[i].Score < items[j].Score
		}
		return strings.ToLower(items[i].Service.Name) < strings.ToLower(items[j].Service.Name)
	})
	return items
}

func (a *app) dashboardLaneLabelByID(laneID string) string {
	cat := a.catalog()
	switch laneID {
	case "", telemetry.LaneIDFinal:
		return cat.DashboardLaneFallback()
	case telemetry.LaneIDTailnet:
		return cat.DashboardLaneTailnet()
	}
	for _, r := range a.state.RoutingRules {
		if r.ID == laneID {
			return a.localizedRuleName(r)
		}
	}
	if a.traffic != nil {
		if cached := a.traffic.LaneName(laneID); cached != "" {
			return cached
		}
	}
	return laneID
}

func (a *app) dashboardAppDisplayName(appName string) string {
	cat := a.catalog()
	switch appName {
	case telemetry.AppNameSystem, "":
		return cat.DashboardAppSystem()
	case telemetry.AppNameLAN:
		return cat.DashboardAppLAN()
	default:
		return appName
	}
}

func (a *app) renderDashboardPage(c *ui.Context, p palette) {
	cat := a.catalog()

	var speedSnap telemetry.SpeedSnapshot
	var laneStats map[string]telemetry.LaneTrafficStats
	var outboundStats map[string]telemetry.OutboundTrafficStats
	var todayDL, todayUL uint64
	if a.traffic != nil {
		speedSnap = a.traffic.SpeedSnapshot()
		laneStats = a.traffic.LaneSnapshot()
		outboundStats = a.traffic.OutboundTrafficSnapshot()
		todayDL, todayUL = a.traffic.TodayTotal()
	}

	// Reset per-frame map hover before building map nodes and side-panel rows.
	a.dashboardHoveredMapKey = ""
	a.dashboardHoveredMapNodeID = ""

	var running map[string]bool
	if a.mgr != nil {
		running = a.mgr.RunningServiceIDs()
	}
	poolOnline, poolTotal := 0, 0
	for _, svc := range a.state.Services {
		if svc.IsBuiltinWarp() {
			continue
		}
		poolTotal++
		if running[svc.ID] {
			poolOnline++
		}
	}

	var total24h, blocked24h int64
	if a.blocker != nil && a.blocker.Logger() != nil {
		total24h, blocked24h = a.blocker.Logger().Get24hStatsSummary(time.Now())
	}

	lanes := a.buildDashboardLanes(laneStats, running, blocked24h, total24h)
	poolNodes := a.buildDashboardPoolNodes(running)
	mapViewActive := a.dashboardTopologyView() == dashboardTopologyViewMap

	var mapScene dashboardMapScene
	if mapViewActive || a.dashboardMapExpanded || a.dashboardSelectedMapKey != "" {
		mapScene = a.buildDashboardMapScene(poolNodes, lanes, outboundStats)
	}

	// Clear stale selected lane or map cluster if its rule/node disappeared.
	var selectedLane *dashboardLaneItem
	if a.dashboardSelectedLane != "" {
		for i := range lanes {
			if lanes[i].ID == a.dashboardSelectedLane {
				selectedLane = &lanes[i]
				break
			}
		}
		if selectedLane == nil {
			a.dashboardSelectedLane = ""
		}
	}

	var selectedMapCluster *dashboardMapCluster
	originDirectSelected := a.dashboardSelectedMapKey == dashboardMapOriginDirectKey
	if a.dashboardSelectedMapKey != "" && !originDirectSelected {
		for i := range mapScene.Clusters {
			if mapScene.Clusters[i].Key == a.dashboardSelectedMapKey {
				selectedMapCluster = &mapScene.Clusters[i]
				break
			}
		}
		if selectedMapCluster == nil {
			a.dashboardSelectedMapKey = ""
		}
	}

	var selFilter *dashboardSelectionFilter
	if selectedLane != nil {
		nodeSet := make(map[string]bool, len(selectedLane.CandidateNodeID))
		for _, id := range selectedLane.CandidateNodeID {
			nodeSet[id] = true
		}
		selFilter = &dashboardSelectionFilter{
			Label:   selectedLane.Name,
			LaneIDs: map[string]bool{selectedLane.ID: true},
			NodeIDs: nodeSet,
		}
	} else if originDirectSelected {
		laneSet := make(map[string]bool, len(mapScene.DirectLaneIDs)+len(mapScene.TailnetLaneIDs))
		for _, id := range mapScene.DirectLaneIDs {
			laneSet[id] = true
		}
		for _, id := range mapScene.TailnetLaneIDs {
			laneSet[id] = true
		}
		label := cat.DashboardLaneDirect()
		if mapScene.Origin.City != "" {
			label = label + " · " + mapScene.Origin.City
		}
		selFilter = &dashboardSelectionFilter{
			Label:   label,
			LaneIDs: laneSet,
		}
	} else if selectedMapCluster != nil {
		laneSet := make(map[string]bool, len(selectedMapCluster.LaneIDs))
		nodeSet := make(map[string]bool, len(selectedMapCluster.NodeIDs))
		label := selectedMapCluster.displayName()
		if a.dashboardSelectedMapNodeID != "" {
			matchedSingle := false
			for _, en := range selectedMapCluster.Nodes {
				if en.NodeID == a.dashboardSelectedMapNodeID {
					matchedSingle = true
					label = en.Name
					nodeSet[en.NodeID] = true
					for _, lid := range en.LaneIDs {
						laneSet[lid] = true
					}
					break
				}
			}
			if !matchedSingle {
				a.dashboardSelectedMapNodeID = ""
			}
		}
		if a.dashboardSelectedMapNodeID == "" {
			for _, id := range selectedMapCluster.LaneIDs {
				laneSet[id] = true
			}
			for _, id := range selectedMapCluster.NodeIDs {
				nodeSet[id] = true
			}
		}
		selFilter = &dashboardSelectionFilter{
			Label:   label,
			LaneIDs: laneSet,
			NodeIDs: nodeSet,
		}
	}

	unresolvedFailures := 0
	if a.failureMonitor != nil {
		unresolvedFailures = len(a.failureMonitor.ListUnresolved())
	}

	ui.Column(c.Key("dashboard-page")).Grow(1).Fill().MinHeight(0).Children(func() {
		// Page Header: Title + lightweight global summary | on-demand anomaly capsule when failures exist
		var headerRight func()
		if unresolvedFailures > 0 {
			headerRight = func() {
				btn := ui.ButtonBase(c.Key("btn-dash-open-failures")).
					Label("btn-dash-open-failures").
					AlignItems(ui.Center).Gap(6).
					Height(26).Padding(0, 10, 0, 9).Radius(dsRadiusPill).
					Background(p.redBg).Border(1, p.red.Alpha(0.28))
				if btn.Pressed() {
					btn.Background(p.red.Alpha(0.22))
				} else if btn.Hovered() {
					btn.Background(p.red.Alpha(0.16)).Border(1, p.red.Alpha(0.45))
				}
				btn.Children(func() {
					ui.Icon(c, iconAlert).Size(12, 12).TextColor(p.redText)
					ui.Text(c, cat.DashboardFailureAlertPill(unresolvedFailures)).
						FontSize(dsFontCaption).FontWeight(600).FontFeatures("tnum").TextColor(p.redText).NoWrap()
				})
				if btn.Clicked() {
					a.dashboardFailureDrawerOpen = !a.dashboardFailureDrawerOpen
					a.dashboardFailureScroll.Y = 0
				}
			}
		}

		dsPageHeader(c, p, "dashboard-header", false, func() {
			ui.Row(c).AlignItems(ui.Center).Gap(10).MinWidth(0).Shrink(1).Children(func() {
				dsPageTitle(c, p, cat.NavDashboard())
				ui.Row(c).AlignItems(ui.Center).Gap(dsSpaceSM).MinWidth(0).Shrink(1).Children(func() {
					btnConns := ui.ButtonBase(c.Key("btn-dash-open-active-conns")).
						Label("btn-dash-open-active-conns").
						Padding(2, 6, 2, 6).Radius(dsRadiusXS).
						Background(ui.Transparent).
						Tooltip(cat.DashboardHeaderActiveConnsTooltip())
					connFg := p.textMuted
					if btnConns.Pressed() {
						btnConns.Background(p.borderSubtle)
						connFg = p.accentText
					} else if btnConns.Hovered() {
						btnConns.Background(p.elevated)
						connFg = p.accentText
					}
					btnConns.Children(func() {
						ui.Text(c, cat.DashboardHeaderActiveConns(int(speedSnap.ActiveConns))).
							FontSize(dsFontBody).FontFeatures("tnum").TextColor(connFg).NoWrap()
					})
					if btnConns.Clicked() {
						a.insightsSubTab = 2
						a.insightsConnsPaused = false
						a.insightsConnsFrozen = nil
						a.insightsConnsScroll.Y = 0
						a.activeTab = TabInsights
					}

					ui.Text(c, "·").FontSize(dsFontBody).TextColor(p.textDim).NoWrap()
					restParts := []string{
						cat.DashboardHeaderTodayTotal(formatBytesCompact(todayDL + todayUL)),
						cat.DashboardHeaderPool(poolOnline, poolTotal),
					}
					ui.Text(c, strings.Join(restParts, " · ")).
						FontSize(dsFontBody).FontFeatures("tnum").TextColor(p.textMuted).SingleLine().Ellipsis("…")
				})
			})
		}, headerRight)

		// Main dashboard workspace: 1 (Topology + Sparkline Hub) + 1x2 (App Traffic | Proxy Pool)
		ui.Column(c.Key("dashboard-body")).
			Grow(1).Fill().MinHeight(0).
			Background(p.bg).
			Padding(16, 20, 18, 20).Gap(14).
			Children(func() {
				// 1. Top Module: Left-to-Right Fan-Out Multi-Lane Topology / Global Trajectory Map with integrated 60s Sparkline Hub
				a.renderDashboardTopologyCard(c, p, speedSnap, lanes, mapScene, total24h, blocked24h, false)

				// 2. Lower Module: Spacious 1x2 Primary Tables (Historical App Traffic | Proxy Pool EWMA Scoring)
				ui.Row(c.Key("dashboard-lower-row")).Grow(1).MinHeight(220).FillWidth().AlignItems(ui.Stretch).Gap(14).Children(func() {
					a.renderDashboardAppTrafficCard(c, p, selFilter)
					a.renderDashboardEwmaTableCard(c, p, poolNodes, poolTotal, selFilter)
				})
			})
	})

	// Expanded full-workspace overlays when user unfolds stacked lanes or expands global trajectory map
	a.renderDashboardExpandedOverlay(c, p, speedSnap, lanes, mapScene, total24h, blocked24h)
	a.renderDashboardExpandedMapOverlay(c, p, speedSnap, mapScene)
}

func (a *app) renderDashboardExpandedOverlay(
	c *ui.Context,
	p palette,
	speedSnap telemetry.SpeedSnapshot,
	lanes []dashboardLaneItem,
	mapScene dashboardMapScene,
	total24h, blocked24h int64,
) {
	ui.Overlay(c, func() {
		if !a.dashboardLanesExpanded {
			return
		}
		backdrop := ui.Box(c.Key("dash-expand-backdrop")).
			Absolute().Top(0).Left(0).Right(0).Bottom(0).
			Background(p.drawerBackdrop(false)).
			Transition(ui.ElementTransition{
				Enter: &ui.Motion{Opacity: 0},
				Exit:  &ui.Motion{Opacity: 0},
			})
		if backdrop.Clicked() {
			a.dashboardLanesExpanded = false
		}

		leftInset := float32(208)
		if a.state.SidebarCollapsed {
			leftInset = 74
		}
		// Compute tight natural card height for all lanes so the expanded topology floats
		// vertically centered in the workspace and caps cleanly to 100% viewport height with scroll.
		contentH := float32(len(lanes))*dashExpandedRowH + float32(max(0, len(lanes)-1))*dashExpandedRowGap
		bodyH := contentH
		if bodyH < 196 {
			bodyH = 196
		}
		idealCardH := bodyH + 64 // header (~22px) + card vertical padding (28px) + gap (10px) + borders/slack (4px)

		ui.Column(c.Key("dash-expand-wrap")).
			Absolute().Top(52).Left(leftInset).Right(18).Bottom(18).
			Justify(ui.Center).AlignItems(ui.Stretch).
			PassThrough().
			Children(func() {
				panel := ui.Column(c.Key("dash-expand-panel")).
					FillWidth().Height(idealCardH).MaxHeightPercent(100).
					Transition(ui.ElementTransition{
						Enter: &ui.Motion{Opacity: 0, Y: -8},
						Exit:  &ui.Motion{Opacity: 0, Y: -8},
					}).
					Modal()
				if panel.OverlayShortcut(0, ui.KeyEscape) {
					a.dashboardLanesExpanded = false
					a.dashboardExpandedScroll.Y = 0
				}
				panel.Children(func() {
					a.renderDashboardTopologyCard(c, p, speedSnap, lanes, mapScene, total24h, blocked24h, true)
				})
			})
	})
}

func (a *app) renderDashboardTopologyCard(
	c *ui.Context,
	p palette,
	speedSnap telemetry.SpeedSnapshot,
	lanes []dashboardLaneItem,
	mapScene dashboardMapScene,
	total24h, blocked24h int64,
	expanded bool,
) {
	cat := a.catalog()
	key := "dash-topology-card"
	if expanded {
		key = "dash-topology-card-expanded"
	}
	showMap := !expanded && a.dashboardTopologyView() == dashboardTopologyViewMap

	blockRate := 0.0
	if total24h > 0 {
		blockRate = float64(blocked24h) / float64(total24h) * 100.0
	}
	blockCol := p.textMuted
	if blocked24h > 0 {
		blockCol = p.redText
	}

	card := ui.Column(c.Key(key)).
		FillWidth().Padding(14, 16, 14, 16).Gap(10).
		Radius(dsRadiusLG).Background(p.card)
	if expanded {
		card.Grow(1).FillHeight().MinHeight(0).Border(1, p.border).Shadow(p.popoverShadow())
	} else {
		card.Height(248).Border(1, p.cardBorder()).Shadow(p.cardShadow()).Shrink(0)
	}

	hasStack := len(lanes) > dashboardVisibleLanes
	visible := lanes
	var stacked []dashboardLaneItem
	if !expanded && hasStack {
		visible = lanes[:dashboardVisibleLanes]
		stacked = lanes[dashboardVisibleLanes:]
	}

	card.Children(func() {
		// Card Header: [Routing | Global Map] segmented switcher (top-left) | lightweight DNS & 24h block summary | contextual clear/collapse
		ui.Row(c).AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(8).Shrink(0).Children(func() {
			ui.Row(c).AlignItems(ui.Center).Gap(10).MinWidth(0).Shrink(1).Children(func() {
				if expanded {
					ui.Text(c, cat.DashboardTopologyTitle()).
						FontSize(dsFontSectionTitle).FontWeight(600).TextColor(p.text).NoWrap().
						Tooltip(cat.DashboardTopologyHint())
				} else {
					ui.Row(c.Key("dash-topology-view-toggle")).
						Padding(2, 2, 2, 2).Radius(dsRadiusSM).
						Background(p.elevated).Border(1, p.borderSubtle).
						AlignItems(ui.Center).Gap(2).Shrink(0).
						Children(func() {
							renderViewOpt := func(optKey, a11yLabel, title, tip string, active bool, targetView string) {
								btn := ui.ButtonBase(c.Key(optKey)).
									Label(a11yLabel).
									Padding(2, 9, 2, 9).Radius(dsRadiusXS).
									AlignItems(ui.Center).Justify(ui.Center)
								if tip != "" {
									btn.Tooltip(tip)
								}
								fg := p.textMuted
								if active {
									if p.dark {
										btn.Background(p.card).Shadow(0, 1, 2, 0, ui.RGBA(0, 0, 0, 0.28))
									} else {
										btn.Background(p.card).Shadow(0, 1, 2, 0, ui.RGBA(0, 0, 0, 0.08))
									}
									fg = p.text
								} else {
									btn.Background(ui.Transparent)
									if btn.Hovered() {
										fg = p.text
									}
								}
								btn.Children(func() {
									ui.Text(c, title).FontSize(dsFontCaption).FontWeight(600).TextColor(fg).NoWrap()
								})
								if btn.Clicked() {
									a.setDashboardTopologyView(targetView)
								}
							}
							renderViewOpt("dash-view-lanes", "btn-dash-view-lanes", cat.DashboardTopologyViewLanes(), cat.DashboardTopologyHint(), !showMap, dashboardTopologyViewLanes)
							renderViewOpt("dash-view-map", "btn-dash-view-map", cat.DashboardTopologyViewMap(), "", showMap, dashboardTopologyViewMap)
						})
				}
				ui.Box(c).Size(1, 12).Background(p.borderSubtle).Shrink(0)
				ui.Row(c).AlignItems(ui.Center).Gap(5).MinWidth(0).Shrink(1).Children(func() {
					ui.Text(c, cat.DashboardHubDNSLabel()).FontSize(dsFontCaption).TextColor(p.textDim).NoWrap()
					ui.Text(c, cat.DashboardHubDNSValue()).FontSize(dsFontCaption).FontWeight(500).TextColor(p.textMuted).NoWrap()
					ui.Text(c, "·").FontSize(dsFontCaption).TextColor(p.textDim).NoWrap()
					ui.Text(c, cat.DashboardHubBlockedLabel()).FontSize(dsFontCaption).TextColor(p.textDim).NoWrap()
					ui.Text(c, fmt.Sprintf("%s (%.1f%%)", formatCompactInt(blocked24h), blockRate)).
						Font("monospace").FontSize(dsFontCaption).FontWeight(600).FontFeatures("tnum").
						TextColor(blockCol).SingleLine().Ellipsis("…")
				})
			})

			ui.Row(c).AlignItems(ui.Center).Gap(8).Shrink(0).Children(func() {
				if a.dashboardSelectedLane != "" || a.dashboardSelectedMapKey != "" {
					btnReset := dashboardLinkButton(c.Key(key+"-reset"), p, "btn-dash-clear-lane", cat.DashboardClearFilter())
					if btnReset.Clicked() {
						a.dashboardSelectedLane = ""
						a.dashboardSelectedMapKey = ""
						a.dashboardSelectedMapNodeID = ""
					}
				}
				if expanded && hasStack {
					btnToggle := dashboardLinkButton(c.Key(key+"-toggle"), p, "btn-dash-toggle-expand", cat.DashboardCollapseStack())
					if btnToggle.Clicked() {
						a.dashboardLanesExpanded = false
						a.dashboardExpandedScroll.Y = 0
					}
				}
			})
		})

		// Fan-Out Body: 210px Pure Inbound Hub (with 60s Sparkline) | (Global Map OR 88px Sankey Connector + Parallel Lanes)
		bodyRow := ui.Row(c).Grow(1).MinHeight(0).FillWidth().AlignItems(ui.Stretch)
		if showMap {
			bodyRow.Gap(12)
		}
		bodyRow.Children(func() {
			// Left Unified Entry Hub
			a.renderDashboardInboundHub(c, p, speedSnap, expanded)

			if showMap {
				a.renderDashboardTrajectoryMap(c, p, mapScene, false)
				return
			}

			// Compute max live rate across displayed lanes for Sankey stroke scaling
			var maxLaneRate float64
			for _, l := range visible {
				if r := l.DownloadBps + l.UploadBps; r > maxLaneRate {
					maxLaneRate = r
				}
			}
			var stackedRate float64
			for _, s := range stacked {
				stackedRate += s.DownloadBps + s.UploadBps
			}
			if !expanded && stackedRate > maxLaneRate {
				maxLaneRate = stackedRate
			}

			// Dynamic Sankey-weighted Fan-Out Bezier Connector
			branches := make([]fanoutBranchVisual, 0, len(visible)+1)
			for _, l := range visible {
				branches = append(branches, computeFanoutBranchVisual(l, maxLaneRate, a.dashboardSelectedLane, p))
			}
			if !expanded && len(stacked) > 0 {
				stackBranch := fanoutBranchVisual{
					Color:  p.textDim,
					Dashed: true,
					Width:  1.1,
					Alpha:  0.26,
					Active: stackedRate > 0,
				}
				if stackedRate > 0 && maxLaneRate > 0 {
					ratio := float32(math.Sqrt(math.Min(1.0, stackedRate/maxLaneRate)))
					stackBranch.Width = 1.4 + ratio*1.6
					stackBranch.Alpha = 0.50 + ratio*0.30
					stackBranch.Color = p.accent
				}
				if a.dashboardSelectedLane != "" {
					stackBranch.Alpha *= 0.35
				}
				branches = append(branches, stackBranch)
			}
			layoutSpec := fanoutLayoutSpec{
				Expanded:     expanded,
				VisibleCount: len(visible),
				HasStack:     !expanded && len(stacked) > 0,
				RowHeight:    dashCollapsedRowH,
				RowGap:       dashCollapsedRowGap,
				DeckTotalH:   dashDeckTotalH,
				DeckCenterY:  dashDeckBtnH * 0.5,
			}
			if expanded {
				layoutSpec.RowHeight = dashExpandedRowH
				layoutSpec.RowGap = dashExpandedRowGap
				layoutSpec.ScrollY = a.dashboardExpandedScroll.Y
			}
			drawFanoutConnector(c.Key(key+"-fanout"), branches, layoutSpec, p.border)

			// Right Parallel Routing Lanes Stack
			if expanded {
				ui.Scroll(c.Key("dash-lanes-expanded-scroll")).
					TrackScroll(&a.dashboardExpandedScroll).
					Grow(1).MinWidth(0).FillHeight().
					Children(func() {
						ui.Column(c).FillWidth().MinHeightPercent(100).Justify(ui.Center).Gap(dashExpandedRowGap).Padding(0, 2, 0, 0).Children(func() {
							for _, lane := range lanes {
								a.renderDashboardLaneRow(c, p, lane, true)
							}
						})
					})
			} else {
				ui.Column(c.Key("dash-lanes-collapsed")).
					Grow(1).MinWidth(0).FillHeight().Justify(ui.SpaceBetween).Gap(dashCollapsedRowGap).
					Children(func() {
						for _, lane := range visible {
							a.renderDashboardLaneRow(c, p, lane, false)
						}
						if len(stacked) > 0 {
							a.renderDashboardStackedDeck(c, p, stacked)
						}
					})
			}
		})
	})
}

func computeFanoutBranchVisual(lane dashboardLaneItem, maxRate float64, selectedLane string, p palette) fanoutBranchVisual {
	var v fanoutBranchVisual
	rate := lane.DownloadBps + lane.UploadBps
	switch {
	case lane.IsBlock:
		v = fanoutBranchVisual{
			Color:  p.red,
			Dashed: true,
			Width:  1.25,
			Alpha:  0.22,
			Active: lane.BlockedHits > 0,
		}
		if lane.BlockedHits > 0 {
			v.Alpha = 0.48
		}
	case rate > 0:
		norm := 1.0
		if maxRate > 0 {
			norm = math.Min(1.0, rate/maxRate)
		}
		ratio := float32(math.Sqrt(norm))
		v = fanoutBranchVisual{
			Color:  laneStrokeColor(lane, p),
			Width:  1.6 + ratio*2.2,
			Alpha:  0.64 + ratio*0.31,
			Active: true,
		}
	default:
		// Idle 0 B/s lane fades to a quiet thin gray hairline so active traffic paths stand out immediately.
		v = fanoutBranchVisual{
			Color:  p.textDim,
			Width:  1.0,
			Alpha:  0.20,
			Active: false,
		}
	}

	if selectedLane != "" {
		if lane.ID == selectedLane {
			v.Alpha = float32(math.Min(1.0, float64(v.Alpha)+0.22))
			v.Width += 0.45
			v.Active = true
			if v.Color == p.textDim {
				v.Color = laneStrokeColor(lane, p)
			}
		} else {
			v.Alpha *= 0.35
		}
	}
	return v
}

func (a *app) renderDashboardInboundHub(
	c *ui.Context,
	p palette,
	speedSnap telemetry.SpeedSnapshot,
	expanded bool,
) {
	cat := a.catalog()
	mode := a.getTrafficMode()
	modeLabel := cat.DashboardHubModePort()
	ifaceLine := "Loopback · " + a.dashboardGatewayAddr()
	switch mode {
	case "tun":
		modeLabel = cat.DashboardHubModeTun()
		ifaceLine = a.tunInterfaceName() + " · " + a.dashboardGatewayAddr()
	case "sysproxy":
		modeLabel = cat.DashboardHubModeSysproxy()
		ifaceLine = "SysProxy · " + a.dashboardGatewayAddr()
	}

	gwDot := p.textDim.Alpha(0.5)
	if a.getGateway() != nil {
		gwDot = p.green
	} else if a.isGatewayStarting() {
		gwDot = p.amber
	}

	peak := math.Max(speedSnap.PeakDownloadBps, speedSnap.PeakUploadBps)
	dlCol := p.accentText
	if speedSnap.CurrentDownloadBps <= 0 {
		dlCol = p.textDim.Alpha(0.65)
	}
	ulCol := p.greenText
	if speedSnap.CurrentUploadBps <= 0 {
		ulCol = p.textDim.Alpha(0.65)
	}

	buildHubCard := func(hubKey string, fixedH float32) {
		hub := ui.Column(c.Key(hubKey)).
			Width(210).Shrink(0).
			Padding(10, 12, 10, 12).Radius(dsRadiusMD).
			Background(p.surface).Border(1, p.borderSubtle).
			Justify(ui.SpaceBetween).Gap(8)
		if fixedH > 0 {
			hub.Height(fixedH)
		} else {
			hub.FillHeight()
		}
		hub.Children(func() {
			// Mode & interface
			ui.Column(c).Gap(2).Shrink(0).Children(func() {
				ui.Row(c).AlignItems(ui.Center).Gap(6).Children(func() {
					statusDot(c, gwDot)
					ui.Text(c, modeLabel).FontSize(dsFontSectionTitle).FontWeight(700).TextColor(p.text).SingleLine().Ellipsis("…")
				})
				ui.Text(c, ifaceLine).Font("monospace").FontSize(dsFontMicro).TextColor(p.textDim).SingleLine().Ellipsis("…")
			})

			// Live throughput readout
			ui.Row(c).AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(6).Shrink(0).Children(func() {
				ui.Text(c, "↓ "+formatRateCompact(speedSnap.CurrentDownloadBps)).
					Font("monospace").FontSize(dsFontBody).FontWeight(700).FontFeatures("tnum").TextColor(dlCol).NoWrap()
				ui.Text(c, "↑ "+formatRateCompact(speedSnap.CurrentUploadBps)).
					Font("monospace").FontSize(dsFontBody).FontWeight(700).FontFeatures("tnum").TextColor(ulCol).NoWrap()
			})

			// Integrated 60s Smooth Area Sparkline
			samples := append([]telemetry.SpeedSample(nil), speedSnap.Samples...)
			sparkDL := p.accent
			sparkUL := p.green
			sparkBase := p.borderSubtle
			ui.Column(c).Grow(1).FillWidth().MinHeight(58).
				Padding(6, 8, 5, 8).Radius(dsRadiusSM).
				Background(p.card).Border(1, p.borderSubtle.Alpha(0.75)).Gap(4).
				Children(func() {
					ui.Box(c.Key(hubKey+"-sparkline")).Grow(1).FillWidth().MinHeight(36).Draw(func(pt *ui.Painter, bounds ui.Rect) {
						drawSpeedSparkline(pt, bounds, samples, sparkDL, sparkUL, sparkBase)
					})
					ui.Row(c).FillWidth().AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(6).Shrink(0).Children(func() {
						ui.Row(c).AlignItems(ui.Center).Gap(8).Shrink(0).Children(func() {
							ui.Row(c).AlignItems(ui.Center).Gap(3).Children(func() {
								ui.Box(c).Size(5, 5).Radius(dsRadiusPill).Background(p.accent)
								ui.Text(c, cat.DashboardSpeedDownload()).FontSize(9.5).TextColor(p.textDim).NoWrap()
							})
							ui.Row(c).AlignItems(ui.Center).Gap(3).Children(func() {
								ui.Box(c).Size(5, 5).Radius(dsRadiusPill).Background(p.green)
								ui.Text(c, cat.DashboardSpeedUpload()).FontSize(9.5).TextColor(p.textDim).NoWrap()
							})
						})
						peakLabel := "60s"
						if peak > 0 {
							peakLabel = cat.DashboardSpeedPeak(formatRateCompact(peak))
						}
						ui.Text(c, peakLabel).Font("monospace").FontSize(9.5).FontFeatures("tnum").TextColor(p.textDim).SingleLine().Ellipsis("…")
					})
				})
		})
	}

	if expanded {
		ui.Column(c.Key("dash-inbound-hub-exp-wrap")).
			Width(210).Shrink(0).FillHeight().Justify(ui.Center).
			Children(func() {
				buildHubCard("dash-inbound-hub-exp", 190)
			})
		return
	}
	buildHubCard("dash-inbound-hub", 0)
}

// computeFanoutTargetYs calculates exact DIP Y offsets (relative to bounds.Y) for each right-hand lane center
// in both collapsed (SpaceBetween + optional stacked deck) and expanded (top-aligned scrollable list) modes.
func computeFanoutTargetYs(spec fanoutLayoutSpec, boundsH float32) []float32 {
	totalItems := spec.VisibleCount
	if spec.HasStack {
		totalItems++
	}
	if totalItems <= 0 {
		return nil
	}
	ys := make([]float32, 0, totalItems)
	if spec.Expanded {
		stride := spec.RowHeight + spec.RowGap
		contentH := float32(spec.VisibleCount)*spec.RowHeight + float32(max(0, spec.VisibleCount-1))*spec.RowGap
		var topOffset float32
		if contentH < boundsH {
			topOffset = (boundsH - contentH) * 0.5
		} else {
			topOffset = -spec.ScrollY
		}
		for i := 0; i < spec.VisibleCount; i++ {
			ys = append(ys, topOffset+float32(i)*stride+spec.RowHeight*0.5)
		}
		return ys
	}

	contentH := float32(spec.VisibleCount) * spec.RowHeight
	if spec.HasStack {
		contentH += spec.DeckTotalH
	}
	gap := spec.RowGap
	if totalItems > 1 {
		if distributed := (boundsH - contentH) / float32(totalItems-1); distributed > gap {
			gap = distributed
		}
	}
	for i := 0; i < spec.VisibleCount; i++ {
		ys = append(ys, float32(i)*(spec.RowHeight+gap)+spec.RowHeight*0.5)
	}
	if spec.HasStack {
		ys = append(ys, float32(spec.VisibleCount)*(spec.RowHeight+gap)+spec.DeckCenterY)
	}
	return ys
}

func drawFanoutConnector(c *ui.Context, branches []fanoutBranchVisual, spec fanoutLayoutSpec, hubAnchorCol ui.Color) {
	// Copy slice so the Draw closure owns immutable value data.
	localBranches := append([]fanoutBranchVisual(nil), branches...)
	ui.Box(c).Width(dashFanoutWidth).Shrink(0).FillHeight().Draw(func(pt *ui.Painter, bounds ui.Rect) {
		n := len(localBranches)
		if n == 0 || bounds.W <= 0 || bounds.H <= 0 {
			return
		}
		targetOffsets := computeFanoutTargetYs(spec, bounds.H)
		if len(targetOffsets) < n {
			n = len(targetOffsets)
		}
		x0 := bounds.X
		x1 := bounds.X + bounds.W
		c1x := x0 + bounds.W*0.50
		c2x := x0 + bounds.W*0.50
		midY := bounds.Y + bounds.H*0.5

		pt.Clip(bounds, 0, func() {
			drawBranch := func(i int) {
				b := localBranches[i]
				targetY := bounds.Y + targetOffsets[i]
				if targetY < bounds.Y-32 || targetY > bounds.Y+bounds.H+32 {
					return
				}
				path := new(ui.Path)
				path.MoveTo(x0, midY).CubeTo(c1x, midY, c2x, targetY, x1, targetY)
				path.Cap(ui.RoundCap)
				if b.Dashed {
					path.Dash(0, 4, 3)
				}
				strokeCol := b.Color.Alpha(b.Alpha)
				pt.StrokePath(path, b.Width, strokeCol)
				// Crisp attachment dot at rule entry edge when inside viewport
				if targetY >= bounds.Y && targetY <= bounds.Y+bounds.H {
					dotR := float32(1.4)
					if b.Active {
						dotR = float32(math.Max(2.0, float64(b.Width)*0.75))
					}
					pt.FillPath(new(ui.Path).Circle(x1-1.5, targetY, dotR), strokeCol)
				}
			}
			// Draw idle curves first, then active curves on top so live flows stay visually clear.
			for i := 0; i < n; i++ {
				if !localBranches[i].Active {
					drawBranch(i)
				}
			}
			for i := 0; i < n; i++ {
				if localBranches[i].Active {
					drawBranch(i)
				}
			}
			// Unified hub exit anchor dot
			pt.FillPath(new(ui.Path).Circle(x0+1.5, midY, 2.4), hubAnchorCol)
		})
	})
}

func (a *app) renderDashboardLaneRow(c *ui.Context, p palette, lane dashboardLaneItem, expanded bool) {
	cat := a.catalog()
	isSel := a.dashboardSelectedLane == lane.ID
	isDim := a.dashboardSelectedLane != "" && !isSel

	rowH := dashCollapsedRowH
	if expanded {
		rowH = dashExpandedRowH
	}

	bg := p.surface
	border := p.borderSubtle
	if isSel {
		bg = p.accentBg
		border = p.accent
	}

	keyPrefix := "dash-lane-"
	if expanded {
		keyPrefix = "dash-lane-exp-"
	}
	btn := ui.ButtonBase(c.Key(keyPrefix+lane.ID)).
		Label("dash-lane-"+lane.ID).
		FillWidth().Height(rowH).PaddingX(10).Radius(dsRadiusSM).
		Background(bg).Border(1, border)
	if !isSel {
		if btn.Pressed() {
			btn.Background(p.elevated)
		} else if btn.Hovered() {
			btn.Background(p.cardHover).Border(1, p.border)
		}
	}

	dotCol := laneStatusDotColor(lane, p)
	textAlpha := float32(1.0)
	if isDim {
		textAlpha = 0.45
	}

	btn.Children(func() {
		ui.Row(c).Fill().AlignItems(ui.Center).Gap(10).Children(func() {
			// Col 1: Status dot + Rule Name (128px)
			ui.Row(c).Width(128).Shrink(0).AlignItems(ui.Center).Gap(6).Children(func() {
				statusDot(c, dotCol.Alpha(textAlpha))
				ui.Text(c, lane.Name).FontSize(dsFontBody).FontWeight(600).
					TextColor(p.text.Alpha(textAlpha)).SingleLine().Ellipsis("…")
			})

			// Col 2: 16x11 SVG Flag + Primary Node + WARP Badge + EWMA (flex grow)
			ui.Row(c).Grow(1).MinWidth(130).AlignItems(ui.Center).Gap(6).Children(func() {
				renderDashboardRegionBadge(c, p, lane.RegionCode)
				ui.Row(c).Grow(1).MinWidth(0).AlignItems(ui.Center).Gap(5).Children(func() {
					ui.Text(c, lane.PrimaryNode).Font("monospace").FontSize(dsFontCaption).FontWeight(600).
						TextColor(p.text.Alpha(textAlpha)).SingleLine().Ellipsis("…").Shrink(1).MinWidth(0)
					if lane.PrimaryWarpBadge != "" {
						renderDashboardWarpBadge(c, p, lane.PrimaryWarpBadge, textAlpha)
					}
					if lane.IsBlock {
						ui.Text(c, "· "+cat.DashboardLaneDualBlock()).FontSize(dsFontMicro).
							TextColor(p.textDim.Alpha(textAlpha)).NoWrap().Shrink(0)
					} else if lane.EWMAMs > 0 {
						ui.Text(c, fmt.Sprintf("· %d ms", lane.EWMAMs)).Font("monospace").FontSize(dsFontCaption).
							FontFeatures("tnum").TextColor(dashboardLatencyColor(lane.EWMAMs, p).Alpha(textAlpha)).NoWrap().Shrink(0)
					}
				})
			})

			// Col 3: Live download + upload speed, or block hits (164px)
			ui.Row(c).Width(164).Shrink(0).Justify(ui.End).AlignItems(ui.Center).Gap(8).Children(func() {
				if lane.IsBlock {
					col := p.textDim.Alpha(0.5 * textAlpha)
					if lane.BlockedHits > 0 {
						col = p.redText.Alpha(textAlpha)
					}
					ui.Text(c, cat.DashboardLaneBlockedCount(formatCompactInt(lane.BlockedHits))).
						Font("monospace").FontSize(dsFontCaption).FontWeight(600).FontFeatures("tnum").
						TextColor(col).NoWrap()
				} else if lane.DownloadBps <= 0 && lane.UploadBps <= 0 {
					ui.Text(c, "—").
						Font("monospace").FontSize(dsFontCaption).
						TextColor(p.textDim.Alpha(0.45 * textAlpha)).NoWrap()
				} else {
					dlCol := p.textDim.Alpha(0.45 * textAlpha)
					if lane.DownloadBps > 0 {
						dlCol = p.accentText.Alpha(textAlpha)
					}
					ulCol := p.textDim.Alpha(0.45 * textAlpha)
					if lane.UploadBps > 0 {
						ulCol = p.greenText.Alpha(textAlpha)
					}
					ui.Text(c, "↓ "+formatRateCompact(lane.DownloadBps)).
						Font("monospace").FontSize(dsFontCaption).FontWeight(600).FontFeatures("tnum").
						TextColor(dlCol).NoWrap()
					ui.Text(c, "↑ "+formatRateCompact(lane.UploadBps)).
						Font("monospace").FontSize(dsFontCaption).FontWeight(600).FontFeatures("tnum").
						TextColor(ulCol).NoWrap()
				}
			})

			// Col 4: Today's download / upload traffic, or block rate (146px)
			ui.Row(c).Width(146).Shrink(0).Justify(ui.End).AlignItems(ui.Center).Gap(3).Children(func() {
				if lane.IsBlock {
					ui.Text(c, cat.DashboardLaneBlockedRate(fmt.Sprintf("%.1f", lane.BlockedRatePct))).
						Font("monospace").FontSize(dsFontCaption).FontFeatures("tnum").
						TextColor(p.textMuted.Alpha(textAlpha)).NoWrap()
				} else {
					ui.Text(c, formatBytesCompact(lane.TodayDownload)).
						Font("monospace").FontSize(dsFontCaption).FontFeatures("tnum").
						TextColor(p.textMuted.Alpha(textAlpha)).NoWrap()
					ui.Text(c, "/").
						Font("monospace").FontSize(dsFontMicro).
						TextColor(p.textDim.Alpha(textAlpha)).NoWrap()
					ui.Text(c, formatBytesCompact(lane.TodayUpload)).
						Font("monospace").FontSize(dsFontCaption).FontFeatures("tnum").
						TextColor(p.textMuted.Alpha(textAlpha)).NoWrap()
				}
			})
		})
	})

	if btn.Clicked() {
		if a.dashboardSelectedLane == lane.ID {
			a.dashboardSelectedLane = ""
		} else {
			a.dashboardSelectedLane = lane.ID
		}
		if expanded {
			a.dashboardLanesExpanded = false
			a.dashboardExpandedScroll.Y = 0
		}
	}
}

func (a *app) renderDashboardStackedDeck(c *ui.Context, p palette, stacked []dashboardLaneItem) {
	cat := a.catalog()
	var sumDLRate, sumULRate float64
	var sumDLBytes, sumULBytes uint64
	names := make([]string, 0, len(stacked))
	for _, s := range stacked {
		sumDLRate += s.DownloadBps
		sumULRate += s.UploadBps
		sumDLBytes += s.TodayDownload
		sumULBytes += s.TodayUpload
		names = append(names, s.Name)
	}
	previewNames := strings.Join(names, " · ")

	ui.Column(c.Key("dash-stacked-wrap")).FillWidth().AlignItems(ui.Center).Shrink(0).Children(func() {
		btn := ui.ButtonBase(c.Key("btn-dash-unstack")).
			Label("btn-dash-unstack").
			FillWidth().Height(dashDeckBtnH).PaddingX(10).Radius(dsRadiusSM).
			Background(p.card).Border(1, p.border)
		if btn.Pressed() {
			btn.Background(p.elevated)
		} else if btn.Hovered() {
			btn.Background(p.cardHover).Border(1, p.accent)
		}
		btn.Children(func() {
			ui.Row(c).Fill().AlignItems(ui.Center).Gap(10).Children(func() {
				ui.Row(c).Width(128).Shrink(0).AlignItems(ui.Center).Gap(6).Children(func() {
					hollowStatusDot(c, p.textDim)
					ui.Text(c, cat.DashboardStackedLabel(len(stacked))).
						FontSize(dsFontBody).FontWeight(600).TextColor(p.text).SingleLine().Ellipsis("…")
				})
				ui.Text(c, previewNames).FontSize(dsFontMicro).TextColor(p.textDim).
					SingleLine().Ellipsis("…").Grow(1).MinWidth(0)
				ui.Row(c).Shrink(0).Justify(ui.End).AlignItems(ui.Center).Gap(8).Children(func() {
					if sumDLRate <= 0 && sumULRate <= 0 {
						ui.Text(c, "—").Font("monospace").FontSize(dsFontCaption).
							TextColor(p.textDim.Alpha(0.45)).NoWrap()
					} else {
						dlCol := p.textDim.Alpha(0.45)
						if sumDLRate > 0 {
							dlCol = p.accentText
						}
						ulCol := p.textDim.Alpha(0.45)
						if sumULRate > 0 {
							ulCol = p.greenText
						}
						ui.Text(c, "↓ "+formatRateCompact(sumDLRate)).Font("monospace").FontSize(dsFontCaption).FontWeight(600).
							FontFeatures("tnum").TextColor(dlCol).NoWrap()
						ui.Text(c, "↑ "+formatRateCompact(sumULRate)).Font("monospace").FontSize(dsFontCaption).FontWeight(600).
							FontFeatures("tnum").TextColor(ulCol).NoWrap()
					}
				})
				ui.Row(c).Shrink(0).Justify(ui.End).AlignItems(ui.Center).Gap(3).Children(func() {
					ui.Text(c, formatBytesCompact(sumDLBytes)).Font("monospace").FontSize(dsFontCaption).
						FontFeatures("tnum").TextColor(p.textMuted).NoWrap()
					ui.Text(c, "/").Font("monospace").FontSize(dsFontMicro).TextColor(p.textDim).NoWrap()
					ui.Text(c, formatBytesCompact(sumULBytes)).Font("monospace").FontSize(dsFontCaption).
						FontFeatures("tnum").TextColor(p.textMuted).NoWrap()
				})
				ui.Text(c, cat.DashboardUnstackAction()).FontSize(dsFontCaption).FontWeight(600).
					TextColor(p.accentText).NoWrap().Shrink(0)
			})
		})
		if btn.Clicked() {
			a.dashboardLanesExpanded = true
			a.dashboardExpandedScroll.Y = 0
		}

		// Subtle layered deck edges peeking underneath ("叠起方式")
		ui.Box(c).WidthPercent(97).Height(3).
			Background(p.surface).
			BorderWidth(0, 1, 1, 1).BorderColor(p.borderSubtle).
			Radius(2)
		ui.Box(c).WidthPercent(94).Height(3).
			Background(p.elevated).
			BorderWidth(0, 1, 1, 1).BorderColor(p.borderSubtle).
			Radius(2)
	})
}

func appendSmoothCurve(path *ui.Path, pts [][2]float32, minY, maxY float32) {
	n := len(pts)
	if n == 0 {
		return
	}
	for i := 0; i < n-1; i++ {
		p0 := pts[max(0, i-1)]
		p1 := pts[i]
		p2 := pts[i+1]
		p3 := pts[min(n-1, i+2)]

		segMinY := p1[1]
		segMaxY := p2[1]
		if segMinY > segMaxY {
			segMinY, segMaxY = segMaxY, segMinY
		}
		clampY := func(y float32) float32 {
			if y < segMinY {
				y = segMinY
			}
			if y > segMaxY {
				y = segMaxY
			}
			if y < minY {
				y = minY
			}
			if y > maxY {
				y = maxY
			}
			return y
		}

		cp1x := p1[0] + (p2[0]-p0[0])/6.0
		cp1y := clampY(p1[1] + (p2[1]-p0[1])/6.0)
		cp2x := p2[0] - (p3[0]-p1[0])/6.0
		cp2y := clampY(p2[1] - (p3[1]-p1[1])/6.0)
		path.CubeTo(cp1x, cp1y, cp2x, cp2y, p2[0], p2[1])
	}
}

func drawSpeedSparkline(pt *ui.Painter, bounds ui.Rect, samples []telemetry.SpeedSample, dlCol, ulCol, baseCol ui.Color) {
	if bounds.W <= 4 || bounds.H <= 6 {
		return
	}
	const padT, padB, padL, padR float32 = 4, 2, 1, 3
	x0 := bounds.X + padL
	y0 := bounds.Y + padT
	plotW := bounds.W - padL - padR
	plotH := bounds.H - padT - padB
	if plotW <= 0 || plotH <= 0 {
		return
	}

	// Minimal baseline hairline
	pt.Line(x0, y0+plotH, x0+plotW, y0+plotH, 1, baseCol.Alpha(0.7))

	n := len(samples)
	if n < 2 {
		return
	}

	var peak float64
	for _, s := range samples {
		if s.DownloadBps > peak {
			peak = s.DownloadBps
		}
		if s.UploadBps > peak {
			peak = s.UploadBps
		}
	}
	maxY := math.Max(peak*1.14, 64*1024)

	dlPts := make([][2]float32, n)
	ulPts := make([][2]float32, n)
	for i, s := range samples {
		x := x0 + (float32(i)/float32(n-1))*plotW
		dlY := y0 + plotH - float32(math.Min(1.0, s.DownloadBps/maxY))*plotH
		ulY := y0 + plotH - float32(math.Min(1.0, s.UploadBps/maxY))*plotH
		dlPts[i] = [2]float32{x, dlY}
		ulPts[i] = [2]float32{x, ulY}
	}

	// Smooth download area gradient fill
	area := new(ui.Path)
	area.MoveTo(x0, y0+plotH).LineTo(dlPts[0][0], dlPts[0][1])
	appendSmoothCurve(area, dlPts, y0, y0+plotH)
	area.LineTo(x0+plotW, y0+plotH).Close()
	pt.FillPathGradient(area, ui.LinearGradient{
		From:  dlCol.Alpha(0.20),
		To:    dlCol.Alpha(0.01),
		Angle: 180,
	})

	// Smooth download & upload curves
	dlPath := new(ui.Path)
	dlPath.MoveTo(dlPts[0][0], dlPts[0][1])
	appendSmoothCurve(dlPath, dlPts, y0, y0+plotH)
	dlPath.Cap(ui.RoundCap).Join(ui.RoundJoin)
	pt.StrokePath(dlPath, 1.6, dlCol)

	ulPath := new(ui.Path)
	ulPath.MoveTo(ulPts[0][0], ulPts[0][1])
	appendSmoothCurve(ulPath, ulPts, y0, y0+plotH)
	ulPath.Cap(ui.RoundCap).Join(ui.RoundJoin)
	pt.StrokePath(ulPath, 1.25, ulCol.Alpha(0.85))

	if peak > 0 {
		lastDL := dlPts[n-1]
		lastUL := ulPts[n-1]
		pt.FillPath(new(ui.Path).Circle(lastDL[0], lastDL[1], 2.4), dlCol)
		pt.FillPath(new(ui.Path).Circle(lastUL[0], lastUL[1], 1.8), ulCol)
	}
}

func (a *app) renderDashboardFailureDrawer(c *ui.Context, p palette) {
	cat := a.catalog()
	ui.Overlay(c, func() {
		if !a.dashboardFailureDrawerOpen {
			return
		}
		var failures []telemetry.AggregatedFailure
		if a.failureMonitor != nil {
			failures = a.failureMonitor.ListUnresolved()
		}
		unresolved := len(failures)

		dsDrawerShell(c, p, dsDrawerSpec{
			BackdropKey: "dash-failure-drawer-backdrop",
			PanelKey:    "dash-failure-drawer-panel",
			Modal:       true,
			OnDismiss:   func() { a.dashboardFailureDrawerOpen = false },
		}, func() {
			dsDrawerHeader(c, p, func() {
				ui.Row(c).AlignItems(ui.Center).Gap(8).MinWidth(0).Children(func() {
					ui.Text(c, cat.DashboardFailureTitle()).FontSize(dsFontDrawerTitle).FontWeight(700).TextColor(p.text).NoWrap()
					if unresolved > 0 {
						tagPill(c, cat.DashboardFailureUnresolved(unresolved), p.redText, p.redBg)
					} else {
						tagPill(c, cat.DashboardFailureAllClear(), p.greenText, p.greenBg)
					}
				})
			}, func() {
				btnClose := quietRowIconButton(c.Key("btn-dash-fm-close"), p, iconClose, cat.NodeDrawerClose(), false, false).
					Tooltip(cat.NodeDrawerClose())
				if btnClose.Clicked() {
					a.dashboardFailureDrawerOpen = false
				}
			})

			dsDrawerBody(c, p, "dash-failure-drawer-scroll", &a.dashboardFailureScroll, func() {
				if unresolved == 0 {
					ui.Column(c).Grow(1).Fill().AlignItems(ui.Center).Justify(ui.Center).Padding(40, 16, 40, 16).Children(func() {
						ui.Text(c, cat.DashboardFailureEmpty()).FontSize(dsFontBody).TextColor(p.textDim)
					})
					return
				}

				for i, item := range failures {
					targetLabel := item.Target
					if item.Port > 0 {
						targetLabel = fmt.Sprintf("%s:%d", item.Target, item.Port)
					}
					catLabel := cat.DashboardFailureCatProxy()
					switch item.Category {
					case telemetry.FailureDirect:
						catLabel = cat.DashboardFailureCatDirect()
					case telemetry.FailureDNS:
						catLabel = cat.DashboardFailureCatDNS()
					}
					origRule := strings.TrimSpace(item.OriginalRule)
					if origRule == "" {
						origRule = cat.DashboardLaneFallback()
					}
					suggestLabel := cat.DashboardFailureSuggestProxy()
					if item.RecommendedAction == "DIRECT" {
						suggestLabel = cat.DashboardFailureSuggestDirect()
					}

					ui.Row(c.Key(fmt.Sprintf("dash-fm-%d-%s", i, item.Target))).
						FillWidth().AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(10).
						Padding(10, 12, 10, 12).Radius(dsRadiusMD).
						Background(p.card).Border(1, p.cardBorder()).
						Children(func() {
							ui.Column(c).Grow(1).MinWidth(0).Gap(3).Children(func() {
								ui.Text(c, targetLabel).Font("monospace").FontSize(dsFontBody).FontWeight(600).
									TextColor(p.text).SingleLine().Ellipsis("…")
								ui.Text(c, cat.DashboardFailureSub(catLabel, item.FailCount, origRule)).
									FontSize(dsFontMicro).TextColor(p.textMuted).SingleLine().Ellipsis("…")
								if item.LastError != "" {
									ui.Text(c, item.LastError).Font("monospace").FontSize(dsFontMicro).
										TextColor(p.textDim).SingleLine().Ellipsis("…")
								}
							})

							btnFix := compactStripButton(c.Key(fmt.Sprintf("btn-dash-fm-fix-%d", i)), p, "btn-dash-fm-fix-"+item.Target, suggestLabel, p.accentText)
							if btnFix.Clicked() {
								a.dashboardFailureDrawerOpen = false
								a.openCreateRuleDialogWithTarget(item.Target, item.RecommendedAction)
							}
						})
				}
			})

			dsDrawerFooter(c, p, func() {
				if unresolved > 0 {
					btnDismiss := ui.ButtonBase(c.Key("btn-dash-fm-dismiss-all")).
						Label("btn-dash-fm-dismiss-all").
						Height(dsHeightRowAction).Padding(0, 10, 0, 10).Radius(dsRadiusSM).
						Background(ui.Transparent).
						AlignItems(ui.Center).Justify(ui.Center)
					if btnDismiss.Pressed() {
						btnDismiss.Background(p.elevated)
					} else if btnDismiss.Hovered() {
						btnDismiss.Background(p.cardHover)
					}
					btnDismiss.Children(func() {
						ui.Text(c, cat.DashboardFailureDismissAll()).FontSize(dsFontCaption).FontWeight(500).TextColor(p.textMuted).NoWrap()
					})
					if btnDismiss.Clicked() && a.failureMonitor != nil {
						a.failureMonitor.ResolveAll()
						a.dashboardFailureDrawerOpen = false
					}
				}
			}, func() {
				btnInsights := dashboardLinkButton(c.Key("btn-dash-fm-open-insights"), p, "btn-dash-fm-open-insights", cat.DashboardFailureOpenInsights())
				if btnInsights.Clicked() {
					a.dashboardFailureDrawerOpen = false
					a.insightsSubTab = 0
					a.activeTab = TabInsights
				}
			})
		})
	})
}

const (
	dashboardMaxAppRows         = 10
	dashTableRowH       float32 = 46
)

func (a *app) renderDashboardAppTrafficCard(c *ui.Context, p palette, selFilter *dashboardSelectionFilter) {
	cat := a.catalog()
	rangeLabel := cat.DashboardAppsRangeToday()

	var summary telemetry.AppTrafficSummary
	if a.traffic != nil {
		summary = a.traffic.AppHistory(1)
	}
	subText := fmt.Sprintf("%s %s", rangeLabel, formatBytesCompact(summary.TotalDownload+summary.TotalUpload))
	if selFilter != nil {
		subText = cat.DashboardAppsFocus(selFilter.Label, rangeLabel)
	}

	cardW := a.dashboardAppsCardHandle.Bounds(c).W
	if cardW <= 0 {
		// Conservative default before first layout pass commits bounds (matches 900px default window).
		cardW = 320
	}
	innerRowW := cardW - 44 // card horizontal padding (32) + row horizontal padding (12)
	showShare := innerRowW >= 355
	showLane := innerRowW >= 255
	laneColW := float32(66)
	trafficColW := float32(106)
	rowGap := float32(6)
	if innerRowW >= 355 {
		laneColW = 78
		trafficColW = 124
		rowGap = 8
	}

	ui.Column(c.Key("dash-apps-card")).
		Bind(&a.dashboardAppsCardHandle).
		Grow(108).Basis(0).MinWidth(0).FillHeight().
		Padding(14, 16, 14, 16).Radius(dsRadiusLG).
		Background(p.card).Border(1, p.cardBorder()).Shadow(p.cardShadow()).
		Gap(8).
		Children(func() {
			// Header + Full Stats Link
			ui.Row(c).Height(22).AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(8).Shrink(0).Children(func() {
				ui.Row(c).AlignItems(ui.Center).Gap(8).MinWidth(0).Shrink(1).Children(func() {
					ui.Text(c, cat.DashboardAppsTitle()).FontSize(dsFontSectionTitle).FontWeight(600).TextColor(p.text).NoWrap()
					ui.Text(c, subText).FontSize(dsFontCaption).FontFeatures("tnum").TextColor(p.textDim).SingleLine().Ellipsis("…")
				})
				btnFullStats := dashboardLinkButton(c.Key("btn-dash-full-traffic-stats"), p, "btn-dash-full-traffic-stats", cat.DashboardAppsFullStats())
				if btnFullStats.Clicked() {
					a.insightsSubTab = 1
					a.insightsTrafficRange = 0
					a.insightsTrafficDim = 0
					a.insightsTrafficScroll.Y = 0
					a.activeTab = TabInsights
				}
			})

			// Table Header
			ui.Row(c.Key("dash-apps-thead")).Label("dash-apps-thead").
				FillWidth().Height(22).Padding(0, 6, 6, 6).Gap(rowGap).AlignItems(ui.Center).
				BorderWidth(0, 0, 1, 0).BorderColor(p.borderSubtle).Shrink(0).
				Children(func() {
					ui.Text(c, cat.DashboardAppsColApp()).FontSize(dsFontMicro).FontWeight(500).TextColor(p.textDim).Grow(1).MinWidth(104).SingleLine().Ellipsis("…")
					if showLane {
						ui.Text(c, cat.DashboardAppsColLane()).FontSize(dsFontMicro).FontWeight(500).TextColor(p.textDim).Width(laneColW).SingleLine().Ellipsis("…").Shrink(0)
					}
					if showShare {
						ui.Text(c, cat.DashboardAppsColShare()).FontSize(dsFontMicro).FontWeight(500).TextColor(p.textDim).Width(56).NoWrap().Shrink(0)
					}
					ui.Text(c, cat.DashboardAppsColTraffic()).FontSize(dsFontMicro).FontWeight(500).TextColor(p.textDim).Width(trafficColW).TextAlign(ui.End).NoWrap().Shrink(0)
				})

			if len(summary.Apps) == 0 {
				ui.Column(c).Grow(1).FillWidth().AlignItems(ui.Center).Justify(ui.Center).Children(func() {
					ui.Text(c, cat.DashboardAppsEmpty()).FontSize(dsFontCaption).TextColor(p.textDim)
				})
				return
			}

			displayApps := summary.Apps
			if len(displayApps) > dashboardMaxAppRows {
				displayApps = displayApps[:dashboardMaxAppRows]
			}

			var maxTot uint64 = 1
			for _, appItem := range displayApps {
				if tot := appItem.Download + appItem.Upload; tot > maxTot {
					maxTot = tot
				}
			}

			ui.Scroll(c.Key("dash-apps-scroll")).
				TrackScroll(&a.dashboardAppsScroll).
				Grow(1).Fill().MinHeight(0).
				Children(func() {
					ui.Column(c).FillWidth().Children(func() {
						for idx, appItem := range displayApps {
							tot := appItem.Download + appItem.Upload
							dlRatio := float32(appItem.Download) / float32(maxTot)
							ulRatio := float32(appItem.Upload) / float32(maxTot)

							match := false
							if selFilter != nil {
								if selFilter.matchesLane(appItem.PrimaryLaneID) {
									match = true
								} else {
									for lid, bytes := range appItem.ByLane {
										if bytes > 0 && selFilter.matchesLane(lid) {
											match = true
											break
										}
									}
								}
							}
							muted := selFilter != nil && !match
							alpha := float32(1.0)
							if muted {
								alpha = 0.4
							}

							rowBg := ui.Transparent
							if match {
								rowBg = p.accentBg
							}
							dispName := a.dashboardAppDisplayName(appItem.AppName)
							laneLbl := a.dashboardLaneLabelByID(appItem.PrimaryLaneID)

							row := ui.Row(c.Key("dash-app-row-"+appItem.AppName)).
								Label("dash-app-row-"+appItem.AppName).
								FillWidth().Height(dashTableRowH).Padding(0, 6, 0, 6).Gap(rowGap).AlignItems(ui.Center).
								Background(rowBg).Radius(dsRadiusXS)
							if idx < len(displayApps)-1 {
								row.BorderWidth(0, 0, 1, 0).BorderColor(p.borderSubtle.Alpha(0.55))
							}
							row.Children(func() {
								// App icon / tinted monogram + name (protected minimum width so first column never collapses)
								ui.Row(c).Grow(1).MinWidth(104).AlignItems(ui.Center).Gap(8).Children(func() {
									renderDashboardAppBadge(c, p, appItem.AppName, dispName, alpha)
									ui.Text(c, dispName).FontSize(dsFontBody).FontWeight(600).
										TextColor(p.text.Alpha(alpha)).SingleLine().Ellipsis("…").Shrink(1).MinWidth(0)
								})

								// Primary lane tag (shown unless ultra-narrow)
								if showLane {
									ui.Row(c).Width(laneColW).Shrink(0).AlignItems(ui.Center).Children(func() {
										ui.Row(c).Padding(2, 5, 2, 5).Radius(dsRadiusXS).Background(p.elevated).MinWidth(0).Shrink(1).
											Children(func() {
												ui.Text(c, laneLbl).FontSize(dsFontMicro).TextColor(p.textMuted.Alpha(alpha)).
													SingleLine().Ellipsis("…")
											})
									})
								}

								// Dual DL/UL share bar (shown when card has room beyond core columns)
								if showShare {
									ui.Box(c).Width(56).Height(5).Shrink(0).Draw(func(pt *ui.Painter, bounds ui.Rect) {
										pt.Fill(bounds, p.elevated, 2.5)
										dlW := bounds.W * dlRatio
										ulW := bounds.W * ulRatio
										if dlW > 0 {
											if dlW < 2 {
												dlW = 2
											}
											pt.Fill(ui.Rect{X: bounds.X, Y: bounds.Y, W: dlW, H: bounds.H}, p.accent.Alpha(alpha), 2.5)
										}
										if ulW > 0 {
											startX := bounds.X + dlW
											rem := bounds.W - dlW
											if ulW > rem {
												ulW = rem
											}
											if ulW > 0 {
												pt.Fill(ui.Rect{X: startX, Y: bounds.Y, W: ulW, H: bounds.H}, p.green.Alpha(alpha), 2.5)
											}
										}
									})
								}

								// Two-line Traffic readout: bold Total on line 1, crisp DL / UL on line 2
								ui.Column(c).Width(trafficColW).Shrink(0).AlignItems(ui.End).Gap(1).Children(func() {
									ui.Text(c, formatBytesCompact(tot)).
										Font("monospace").FontSize(dsFontBody).FontWeight(700).FontFeatures("tnum").
										TextColor(p.text.Alpha(alpha)).NoWrap()
									ui.Text(c, fmt.Sprintf("↓%s / ↑%s", formatBytesCompact(appItem.Download), formatBytesCompact(appItem.Upload))).
										Font("monospace").FontSize(dsFontMicro).FontFeatures("tnum").
										TextColor(p.textDim.Alpha(alpha)).SingleLine().Ellipsis("…")
								})
							})
						}
					})
				})
		})
}

func renderDashboardAppBadge(c *ui.Context, p palette, rawName, dispName string, alpha float32) {
	if rawName == telemetry.AppNameSystem || rawName == "" {
		ui.Row(c).Size(24, 24).Radius(6).Background(p.elevated).
			Border(1, p.borderSubtle.Alpha(0.8)).AlignItems(ui.Center).Justify(ui.Center).Shrink(0).
			Children(func() {
				ui.Icon(c, iconTerminal).Size(12, 12).TextColor(p.textMuted.Alpha(alpha))
			})
		return
	}
	if rawName == telemetry.AppNameLAN {
		ui.Row(c).Size(24, 24).Radius(6).Background(p.elevated).
			Border(1, p.borderSubtle.Alpha(0.8)).AlignItems(ui.Center).Justify(ui.Center).Shrink(0).
			Children(func() {
				ui.Icon(c, iconNavTailnet).Size(12, 12).TextColor(p.textMuted.Alpha(alpha))
			})
		return
	}
	bg, fg := appBadgeColors(dispName, p)
	ui.Row(c).Size(24, 24).Radius(6).Background(bg.Alpha(alpha)).
		AlignItems(ui.Center).Justify(ui.Center).Shrink(0).
		Children(func() {
			ui.Text(c, appMonogram(dispName)).FontSize(10).FontWeight(700).TextColor(fg.Alpha(alpha)).NoWrap()
		})
}

func appBadgeColors(name string, p palette) (bg, fg ui.Color) {
	var h uint32 = 2166136261
	for i := 0; i < len(name); i++ {
		h ^= uint32(name[i])
		h *= 16777619
	}
	if p.dark {
		swatches := [][2]ui.Color{
			{ui.RGBA(59, 130, 246, 0.18), ui.RGB(147, 197, 253)},
			{ui.RGBA(16, 185, 129, 0.18), ui.RGB(110, 231, 183)},
			{ui.RGBA(168, 85, 247, 0.18), ui.RGB(216, 180, 254)},
			{ui.RGBA(245, 158, 11, 0.18), ui.RGB(252, 211, 77)},
			{ui.RGBA(236, 72, 153, 0.18), ui.RGB(249, 168, 212)},
			{ui.RGBA(6, 182, 212, 0.18), ui.RGB(103, 232, 249)},
		}
		pair := swatches[h%uint32(len(swatches))]
		return pair[0], pair[1]
	}
	swatches := [][2]ui.Color{
		{ui.RGB(238, 244, 255), ui.RGB(37, 99, 235)},
		{ui.RGB(236, 253, 245), ui.RGB(5, 150, 105)},
		{ui.RGB(245, 243, 255), ui.RGB(124, 58, 237)},
		{ui.RGB(255, 247, 237), ui.RGB(194, 65, 12)},
		{ui.RGB(253, 242, 248), ui.RGB(190, 24, 93)},
		{ui.RGB(236, 254, 255), ui.RGB(14, 116, 144)},
	}
	pair := swatches[h%uint32(len(swatches))]
	return pair[0], pair[1]
}

func (a *app) renderDashboardEwmaTableCard(c *ui.Context, p palette, nodes []dashboardPoolNodeItem, poolTotal int, selFilter *dashboardSelectionFilter) {
	cat := a.catalog()

	anyTripped := false
	for _, n := range nodes {
		if n.Running && n.CircuitState != telemetry.CircuitClosed {
			anyTripped = true
			break
		}
	}

	cardW := a.dashboardEwmaCardHandle.Bounds(c).W
	if cardW <= 0 {
		cardW = 305
	}
	innerRowW := cardW - 44 // card horizontal padding (32) + row horizontal padding (12)
	const (
		ewmaColW    float32 = 50
		srColW      float32 = 44
		scoreColW   float32 = 42
		circuitColW float32 = 54
		actionColW  float32 = 28
		ewmaGap     float32 = 6
	)
	// Always protect >= 104px for the Node/Engine first column; surface secondary columns as width permits,
	// while ensuring Circuit status is always visible whenever any node has tripped.
	showCircuit := anyTripped || innerRowW >= 365
	budgetLeft := innerRowW - 104 - ewmaColW - actionColW - ewmaGap*2
	if showCircuit {
		budgetLeft -= circuitColW + ewmaGap
	}
	showSR := budgetLeft >= srColW+ewmaGap
	if showSR {
		budgetLeft -= srColW + ewmaGap
	}
	showScore := budgetLeft >= scoreColW+ewmaGap

	ui.Column(c.Key("dash-ewma-card")).
		Bind(&a.dashboardEwmaCardHandle).
		Grow(100).Basis(0).MinWidth(0).FillHeight().
		Padding(14, 16, 14, 16).Radius(dsRadiusLG).
		Background(p.card).Border(1, p.cardBorder()).Shadow(p.cardShadow()).
		Gap(8).
		Children(func() {
			// Header
			ui.Row(c).Height(22).AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(8).Shrink(0).Children(func() {
				ui.Row(c).AlignItems(ui.Center).Gap(6).MinWidth(0).Shrink(1).Children(func() {
					ui.Text(c, cat.DashboardEwmaTitle()).FontSize(dsFontSectionTitle).FontWeight(600).TextColor(p.text).NoWrap()
					helpBtn := ui.ButtonBase(c.Key("btn-dash-ewma-help")).
						Label("btn-dash-ewma-help").
						Size(18, 18).Radius(dsRadiusPill).
						AlignItems(ui.Center).Justify(ui.Center).
						Background(p.elevated).Border(1, p.borderSubtle).
						Tooltip(cat.DashboardEwmaFormula())
					if helpBtn.Pressed() {
						helpBtn.Background(p.borderSubtle)
					} else if helpBtn.Hovered() {
						helpBtn.Background(p.cardHover).Border(1, p.border)
					}
					helpBtn.Children(func() {
						ui.Text(c, "?").FontSize(10).FontWeight(700).TextColor(p.textMuted).NoWrap()
					})
					if helpBtn.Clicked() {
						a.dashboardEwmaHelpOpen = !a.dashboardEwmaHelpOpen
					}
					dsHelpPopover(c, p, helpBtn, &a.dashboardEwmaHelpOpen, 300, ui.AnchorBottomStart, ui.AnchorTopStart, func() {
						ui.Text(c, cat.DashboardEwmaHelpTitle()).FontSize(dsFontBody).FontWeight(700).TextColor(p.text)
						ui.Row(c).Padding(4, 8, 4, 8).Radius(dsRadiusXS).Background(p.codeBg).Border(1, p.borderSubtle).Children(func() {
							ui.Text(c, cat.DashboardEwmaFormula()).Font("monospace").FontSize(dsFontMicro).TextColor(p.accentText)
						})
						ui.Text(c, cat.DashboardEwmaHelpDesc()).FontSize(dsFontCaption).TextColor(p.textMuted).LineHeight(dsLineHeightBody)
					})
				})
				btnNodes := dashboardLinkButton(c.Key("btn-dash-manage-nodes"), p, "btn-dash-manage-nodes", cat.DashboardManageNodes())
				if btnNodes.Clicked() {
					a.activeTab = TabNodes
				}
			})

			// Table Header
			ui.Row(c.Key("dash-ewma-thead")).Label("dash-ewma-thead").
				FillWidth().Height(22).Padding(0, 6, 6, 6).Gap(ewmaGap).AlignItems(ui.Center).
				BorderWidth(0, 0, 1, 0).BorderColor(p.borderSubtle).Shrink(0).
				Children(func() {
					ui.Text(c, cat.DashboardEwmaColNode()).FontSize(dsFontMicro).FontWeight(500).TextColor(p.textDim).Grow(1).MinWidth(104).SingleLine().Ellipsis("…")
					ui.Text(c, cat.DashboardEwmaColEWMA()).FontSize(dsFontMicro).FontWeight(500).TextColor(p.textDim).Width(ewmaColW).TextAlign(ui.End).NoWrap().Shrink(0)
					if showSR {
						ui.Text(c, cat.DashboardEwmaColSR()).FontSize(dsFontMicro).FontWeight(500).TextColor(p.textDim).Width(srColW).TextAlign(ui.End).NoWrap().Shrink(0)
					}
					if showScore {
						ui.Text(c, cat.DashboardEwmaColScore()).FontSize(dsFontMicro).FontWeight(500).TextColor(p.textDim).Width(scoreColW).TextAlign(ui.End).NoWrap().Shrink(0)
					}
					if showCircuit {
						ui.Text(c, cat.DashboardEwmaColCircuit()).FontSize(dsFontMicro).FontWeight(500).TextColor(p.textDim).Width(circuitColW).TextAlign(ui.End).NoWrap().Shrink(0)
					}
					ui.Text(c, cat.DashboardEwmaColAction()).FontSize(dsFontMicro).FontWeight(500).TextColor(p.textDim).Width(actionColW).TextAlign(ui.End).NoWrap().Shrink(0)
				})

			if len(nodes) == 0 {
				ui.Column(c).Grow(1).FillWidth().AlignItems(ui.Center).Justify(ui.Center).Gap(6).Children(func() {
					emptyMsg := cat.DashboardEwmaEmpty()
					if poolTotal > 0 {
						emptyMsg = cat.DashboardEwmaEmptyRunning()
					}
					ui.Text(c, emptyMsg).FontSize(dsFontCaption).TextColor(p.textDim)
					if poolTotal > 0 {
						btnGoNodes := dashboardLinkButton(c.Key("btn-dash-empty-open-nodes"), p, "btn-dash-empty-open-nodes", cat.DashboardManageNodes())
						if btnGoNodes.Clicked() {
							a.activeTab = TabNodes
						}
					}
				})
				return
			}

			ui.Scroll(c.Key("dash-ewma-scroll")).
				TrackScroll(&a.dashboardEwmaScroll).
				Grow(1).Fill().MinHeight(0).
				Children(func() {
					ui.Column(c).FillWidth().Children(func() {
						for idx, n := range nodes {
							svc := n.Service
							match := selFilter != nil && selFilter.matchesNode(svc.ID)
							muted := selFilter != nil && !match
							alpha := float32(1.0)
							if muted {
								alpha = 0.4
							}
							rowAlpha := alpha
							if !n.Running {
								rowAlpha *= 0.62
							}

							rowBg := ui.Transparent
							if match {
								rowBg = p.accentBg
							}

							dotCol := p.textDim.Alpha(0.4)
							if n.Running {
								switch n.CircuitState {
								case telemetry.CircuitOpen:
									dotCol = p.red
								case telemetry.CircuitHalfOpen:
									dotCol = p.amber
								default:
									dotCol = p.green
								}
							}

							ewmaStr := "—"
							ewmaCol := p.textDim
							if n.HasEWMA {
								ewmaStr = fmt.Sprintf("%d ms", n.EWMAMs)
								if n.Running && n.CircuitState == telemetry.CircuitOpen {
									ewmaCol = p.redText
								} else {
									ewmaCol = dashboardLatencyColor(n.EWMAMs, p)
								}
							}

							srStr := "—"
							srCol := p.textDim
							if n.HasDials {
								srStr = fmt.Sprintf("%.1f%%", n.SuccessRate)
								switch {
								case n.SuccessRate < 80:
									srCol = p.redText
								case n.SuccessRate < 95:
									srCol = p.amberText
								default:
									srCol = p.text
								}
							}

							scoreStr := "—"
							if n.HasDials || n.HasEWMA {
								if n.Score >= 10000 {
									scoreStr = fmt.Sprintf("%.1fk", n.Score/1000.0)
								} else {
									scoreStr = fmt.Sprintf("%.0f", math.Round(n.Score))
								}
							}

							row := ui.Row(c.Key("dash-ewma-row-"+svc.ID)).
								Label("dash-ewma-row-"+svc.ID).
								FillWidth().Height(dashTableRowH).Padding(0, 6, 0, 6).Gap(ewmaGap).AlignItems(ui.Center).
								Background(rowBg).Radius(dsRadiusXS)
							if idx < len(nodes)-1 {
								row.BorderWidth(0, 0, 1, 0).BorderColor(p.borderSubtle.Alpha(0.55))
							}
							row.Children(func() {
								// Node / Engine (protected minimum width so primary identifier never collapses)
								ui.Column(c).Grow(1).MinWidth(104).Gap(2).Children(func() {
									ui.Row(c).AlignItems(ui.Center).Gap(6).MinWidth(0).Children(func() {
										statusDot(c, dotCol.Alpha(alpha))
										ui.Text(c, svc.Name).FontSize(dsFontBody).FontWeight(600).
											TextColor(p.text.Alpha(rowAlpha)).SingleLine().Ellipsis("…").Shrink(1).MinWidth(0)
										if n.PrimaryTag != "" {
											ui.Row(c).Padding(1, 5, 1, 5).Radius(dsRadiusXS).Background(p.elevated).Shrink(0).
												Children(func() {
													ui.Text(c, n.PrimaryTag).FontSize(9.5).TextColor(p.textMuted.Alpha(rowAlpha)).NoWrap()
												})
										}
									})
									if n.WarpChained {
										ui.Row(c).AlignItems(ui.Center).Padding(0, 0, 0, 13).MinWidth(0).Children(func() {
											ui.Text(c, n.ProtocolText+" · "+n.EngineText).
												Font("monospace").FontSize(dsFontMicro).TextColor(p.textDim.Alpha(rowAlpha)).
												SingleLine().Ellipsis("…").Shrink(1).MinWidth(0)
											ui.Text(c, " ➔ WARP").
												Font("monospace").FontSize(dsFontMicro).TextColor(p.amberText.Alpha(rowAlpha * 0.9)).
												NoWrap().Shrink(0)
										})
									} else if svc.EffectiveProtocol() == config.ProtoWARP {
										ui.Row(c).AlignItems(ui.Center).Padding(0, 0, 0, 13).MinWidth(0).Children(func() {
											ui.Text(c, n.ProtocolText).
												Font("monospace").FontSize(dsFontMicro).TextColor(p.amberText.Alpha(rowAlpha * 0.9)).
												NoWrap().Shrink(0)
											ui.Text(c, " · "+n.EngineText).
												Font("monospace").FontSize(dsFontMicro).TextColor(p.textDim.Alpha(rowAlpha)).
												SingleLine().Ellipsis("…").Shrink(1).MinWidth(0)
										})
									} else {
										ui.Text(c, n.ProtocolText+" · "+n.EngineText).
											Font("monospace").FontSize(dsFontMicro).TextColor(p.textDim.Alpha(rowAlpha)).
											Padding(0, 0, 0, 13).SingleLine().Ellipsis("…")
									}
								})

								// EWMA
								ui.Text(c, ewmaStr).Font("monospace").FontSize(dsFontCaption).FontWeight(600).
									FontFeatures("tnum").TextColor(ewmaCol.Alpha(rowAlpha)).Width(ewmaColW).TextAlign(ui.End).NoWrap().Shrink(0)

								// Success Rate
								if showSR {
									ui.Text(c, srStr).Font("monospace").FontSize(dsFontCaption).
										FontFeatures("tnum").TextColor(srCol.Alpha(rowAlpha)).Width(srColW).TextAlign(ui.End).NoWrap().Shrink(0)
								}

								// Score
								if showScore {
									ui.Text(c, scoreStr).Font("monospace").FontSize(dsFontCaption).FontWeight(600).
										FontFeatures("tnum").TextColor(p.text.Alpha(rowAlpha)).Width(scoreColW).TextAlign(ui.End).NoWrap().Shrink(0)
								}

								// Circuit: quiet dash when healthy/offline; prominent pill only when degraded or tripped
								if showCircuit {
									ui.Row(c).Width(circuitColW).Shrink(0).Justify(ui.End).AlignItems(ui.Center).Children(func() {
										if n.Running && n.CircuitState == telemetry.CircuitOpen {
											tagPill(c, cat.DashboardEwmaCircuitOpen(), p.redText.Alpha(alpha), p.redBg.Alpha(alpha))
										} else if n.Running && n.CircuitState == telemetry.CircuitHalfOpen {
											tagPill(c, cat.DashboardEwmaCircuitHalfOpen(), p.amberText.Alpha(alpha), p.amberBg.Alpha(alpha))
										} else {
											ui.Text(c, "—").Font("monospace").FontSize(dsFontCaption).
												TextColor(p.textDim.Alpha(0.38 * alpha)).NoWrap()
										}
									})
								}

								// Single-node probe action
								ui.Row(c).Width(actionColW).Shrink(0).Justify(ui.End).AlignItems(ui.Center).Children(func() {
									dimmed := !n.Running || n.Probing
									probeBtn := ui.ButtonBase(c.Key("btn-dash-probe-"+svc.ID)).
										Label("btn-dash-probe-"+svc.ID).
										Size(dsHeightRowAction, dsHeightRowAction).Radius(dsRadiusSM).
										Background(ui.Transparent).
										AccessDisabled(dimmed).
										Tooltip(cat.DashboardEwmaProbeTooltip(svc.Name))
									iconCol := p.textMuted.Alpha(alpha)
									if dimmed {
										iconCol = p.textDim.Alpha(0.25 * alpha)
									} else {
										if probeBtn.Pressed() {
											iconCol = p.text
											probeBtn.Background(p.borderSubtle)
										} else if probeBtn.Hovered() {
											iconCol = p.text
											probeBtn.Background(p.elevated)
										}
									}
									probeBtn.Children(func() {
										ui.Icon(c, iconBolt).Size(14, 14).TextColor(iconCol)
									})
									if probeBtn.Clicked() && !dimmed {
										a.triggerServiceProbe(svc)
									}
								})
							})
						}
					})
				})
		})
}

func renderDashboardWarpBadge(c *ui.Context, p palette, text string, alpha float32) {
	ui.Row(c).
		Padding(1, 5, 1, 5).
		Radius(dsRadiusXS).
		Background(p.amberBg.Alpha(alpha)).
		Border(1, p.amber.Alpha(0.28*alpha)).
		Shrink(0).
		Children(func() {
			ui.Text(c, text).
				Font("monospace").
				FontSize(9.5).
				FontWeight(600).
				TextColor(p.amberText.Alpha(alpha)).
				NoWrap()
		})
}

func dashboardLinkButton(c *ui.Context, p palette, a11yLabel, text string) ui.Element {
	btn := ui.ButtonBase(c).
		Label(a11yLabel).
		Padding(2, 6, 2, 6).Radius(dsRadiusXS).
		Background(ui.Transparent)
	if btn.Pressed() {
		btn.Background(p.borderSubtle)
	} else if btn.Hovered() {
		btn.Background(p.elevated)
	}
	return btn.Children(func() {
		ui.Text(c, text).FontSize(dsFontCaption).FontWeight(600).TextColor(p.accentText).NoWrap()
	})
}

func laneStatusDotColor(lane dashboardLaneItem, p palette) ui.Color {
	switch lane.Status {
	case laneStatusWarn:
		return p.amber
	case laneStatusBlock:
		return p.red
	case laneStatusIdle:
		return p.textDim.Alpha(0.5)
	default:
		return p.green
	}
}

func laneStrokeColor(lane dashboardLaneItem, p palette) ui.Color {
	switch lane.Status {
	case laneStatusWarn:
		return p.amber
	case laneStatusBlock:
		return p.red
	case laneStatusIdle:
		return p.textDim
	default:
		if lane.IsDirect {
			return p.green
		}
		return p.accent
	}
}

func dashboardLatencyColor(ms int64, p palette) ui.Color {
	if ms >= 1200 {
		return p.redText
	}
	if ms >= 500 {
		return p.amberText
	}
	return p.text
}

func (a *app) dashboardTailnetPrimaryLabel(st tailnet.Status) string {
	cat := a.catalog()
	if st.ActiveMode == tailnet.ModeEmbedded {
		return cat.DashboardLaneTailnetEmbedded()
	}
	return cat.DashboardLaneTailnetHost()
}

func formatNodeProtocolLabel(svc config.Service) string {
	switch svc.EffectiveProtocol() {
	case config.ProtoNaive:
		return "Naive HTTPS"
	case config.ProtoVLESS:
		if strings.EqualFold(svc.Security, "reality") {
			return "VLESS REALITY"
		}
		return "VLESS"
	case config.ProtoVMess:
		return "VMess"
	case config.ProtoTrojan:
		return "Trojan"
	case config.ProtoShadowsocks:
		return "Shadowsocks"
	case config.ProtoHysteria2:
		return "Hysteria2"
	case config.ProtoTUIC:
		return "TUIC"
	case config.ProtoWARP:
		return "WARP+"
	case config.ProtoHTTP:
		return "HTTP"
	default:
		return "SOCKS5"
	}
}

func formatNodeEngineLabel(svc config.Service) string {
	if svc.EffectiveEngine() == config.EngineSidecar {
		if svc.EffectiveProtocol() == config.ProtoNaive {
			return "naiveproxy"
		}
		return "xray-core"
	}
	return "sing-box"
}

func formatBytesCompact(b uint64) string {
	const (
		kb = 1024.0
		mb = kb * 1024.0
		gb = mb * 1024.0
		tb = gb * 1024.0
	)
	v := float64(b)
	switch {
	case v >= tb:
		return fmt.Sprintf("%.2f TB", v/tb)
	case v >= gb:
		return fmt.Sprintf("%.2f GB", v/gb)
	case v >= mb:
		if v >= 100*mb {
			return fmt.Sprintf("%.0f MB", v/mb)
		}
		return fmt.Sprintf("%.1f MB", v/mb)
	case v >= kb:
		return fmt.Sprintf("%.0f KB", v/kb)
	default:
		return fmt.Sprintf("%d B", b)
	}
}

func formatRateCompact(bps float64) string {
	if bps <= 0 {
		return "0 B/s"
	}
	const (
		kb = 1024.0
		mb = kb * 1024.0
		gb = mb * 1024.0
	)
	switch {
	case bps >= gb:
		return fmt.Sprintf("%.2f GB/s", bps/gb)
	case bps >= mb:
		return fmt.Sprintf("%.1f MB/s", bps/mb)
	case bps >= kb:
		return fmt.Sprintf("%.0f KB/s", bps/kb)
	default:
		return fmt.Sprintf("%.0f B/s", bps)
	}
}

func formatCompactInt(n int64) string {
	neg := n < 0
	if neg {
		n = -n
	}
	s := fmt.Sprintf("%d", n)
	if len(s) <= 3 {
		if neg {
			return "-" + s
		}
		return s
	}
	var out []byte
	rem := len(s) % 3
	if rem > 0 {
		out = append(out, s[:rem]...)
	}
	for i := rem; i < len(s); i += 3 {
		if len(out) > 0 {
			out = append(out, ',')
		}
		out = append(out, s[i:i+3]...)
	}
	if neg {
		return "-" + string(out)
	}
	return string(out)
}

func appMonogram(name string) string {
	trimmed := strings.TrimSpace(name)
	if trimmed == "" {
		return "??"
	}
	runes := []rune(trimmed)
	var letters []rune
	for _, r := range runes {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			letters = append(letters, r)
			if len(letters) == 2 {
				break
			}
		}
	}
	if len(letters) == 0 {
		return string(runes[:min(2, len(runes))])
	}
	if len(letters) == 1 {
		return strings.ToUpper(string(letters[0]))
	}
	return strings.ToUpper(string(letters[0])) + strings.ToLower(string(letters[1]))
}

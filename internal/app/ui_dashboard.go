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

type fanoutBranchVisual struct {
	Color  ui.Color
	Dashed bool
	Width  float32
	Alpha  float32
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
	dashCollapsedRowH   float32 = 30
	dashCollapsedRowGap float32 = 4
	dashExpandedRowH    float32 = 40
	dashExpandedRowGap  float32 = 6
	dashDeckBtnH        float32 = 31
	dashDeckTotalH      float32 = 37 // 31px button + two 3px stacked deck peek bars
	dashFanoutWidth     float32 = 96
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
	items := make([]dashboardPoolNodeItem, 0, len(a.state.Services))
	for _, svc := range a.state.Services {
		if svc.IsBuiltinWarp() {
			continue
		}
		var rt runner.Status
		if a.mgr != nil {
			rt = a.mgr.StatusOf(svc.ID)
		}
		isRun := running[svc.ID]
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
			Running:      isRun,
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
		if items[i].Running != items[j].Running {
			return items[i].Running
		}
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
	var todayDL, todayUL uint64
	if a.traffic != nil {
		speedSnap = a.traffic.SpeedSnapshot()
		laneStats = a.traffic.LaneSnapshot()
		todayDL, todayUL = a.traffic.TodayTotal()
	}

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

	// Clear stale selected lane if its rule was disabled/deleted.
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

	ui.Column(c.Key("dashboard-page")).Grow(1).Fill().MinHeight(0).Children(func() {
		// Minimal Page Header (Single-Source Status Rule: no right-side action clutter)
		dsPageHeader(c, p, "dashboard-header", false, func() {
			ui.Row(c).AlignItems(ui.Center).Gap(10).MinWidth(0).Shrink(1).Children(func() {
				dsPageTitle(c, p, cat.NavDashboard())
				ui.Row(c).AlignItems(ui.Center).Gap(dsSpaceSM).MinWidth(0).Shrink(1).Children(func() {
					ui.Text(c, cat.DashboardSubtitle()).FontSize(dsFontBody).TextColor(p.textDim).NoWrap()
					ui.Text(c, "·").FontSize(dsFontBody).TextColor(p.textDim).NoWrap()
					ui.Text(c, cat.DashboardHeaderSummary(int(speedSnap.ActiveConns), formatBytesCompact(todayDL+todayUL))).
						FontSize(dsFontBody).FontFeatures("tnum").TextColor(p.textMuted).SingleLine().Ellipsis("…")
				})
			})
		}, nil)

		// Main dashboard workspace
		ui.Column(c.Key("dashboard-body")).
			Grow(1).Fill().MinHeight(0).
			Padding(12, 18, 14, 18).Gap(10).
			Children(func() {
				// 1. Top Module: Left-to-Right Fan-Out Multi-Lane Topology (4 visible lanes + bottom stacked deck, 234px fixed)
				a.renderDashboardTopologyCard(c, p, speedSnap, lanes, poolOnline, poolTotal, total24h, blocked24h, false)

				// 2. Lower Module: Equal-Height 2x2 Grid
				// Primary tables occupy visual center (Row 1); secondary live waveform & failure monitor sit along the bottom (Row 2).
				ui.Column(c.Key("dashboard-lower-grid")).Grow(1).FillWidth().MinHeight(0).Gap(10).Children(func() {
					// Row 1 (visual center, flex grow): Historical App Traffic | Proxy Pool EWMA Scoring Table
					ui.Row(c.Key("dashboard-row-1")).Grow(1).MinHeight(200).FillWidth().AlignItems(ui.Stretch).Gap(10).Children(func() {
						a.renderDashboardAppTrafficCard(c, p, selectedLane)
						a.renderDashboardEwmaTableCard(c, p, poolNodes, selectedLane)
					})

					// Row 2 (bottom secondary strip, fixed 134px): 60s Live Speed Waveform | FailureMonitor
					ui.Row(c.Key("dashboard-row-2")).Height(134).Shrink(0).FillWidth().AlignItems(ui.Stretch).Gap(10).Children(func() {
						a.renderDashboardSpeedCard(c, p, speedSnap)
						a.renderDashboardFailureCard(c, p)
					})
				})
			})
	})

	// Expanded full-workspace topology overlay when user unfolds stacked lanes
	a.renderDashboardExpandedOverlay(c, p, speedSnap, lanes, poolOnline, poolTotal, total24h, blocked24h)
}

func (a *app) renderDashboardExpandedOverlay(
	c *ui.Context,
	p palette,
	speedSnap telemetry.SpeedSnapshot,
	lanes []dashboardLaneItem,
	poolOnline, poolTotal int,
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
		idealCardH := bodyH + 54 // header (~22px) + card vertical padding (20px) + gap (8px) + borders/slack (4px)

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
					a.renderDashboardTopologyCard(c, p, speedSnap, lanes, poolOnline, poolTotal, total24h, blocked24h, true)
				})
			})
	})
}

func (a *app) renderDashboardTopologyCard(
	c *ui.Context,
	p palette,
	speedSnap telemetry.SpeedSnapshot,
	lanes []dashboardLaneItem,
	poolOnline, poolTotal int,
	total24h, blocked24h int64,
	expanded bool,
) {
	cat := a.catalog()
	key := "dash-topology-card"
	if expanded {
		key = "dash-topology-card-expanded"
	}

	card := ui.Column(c.Key(key)).
		FillWidth().Padding(10, 14, 10, 14).Gap(8).
		Radius(dsRadiusLG).Background(p.card)
	if expanded {
		card.Grow(1).FillHeight().MinHeight(0).Border(1, p.border).Shadow(p.popoverShadow())
	} else {
		card.Height(234).Border(1, p.borderSubtle).Shrink(0)
	}

	hasStack := len(lanes) > dashboardVisibleLanes
	visible := lanes
	var stacked []dashboardLaneItem
	if !expanded && hasStack {
		visible = lanes[:dashboardVisibleLanes]
		stacked = lanes[dashboardVisibleLanes:]
	}

	card.Children(func() {
		// Card Header
		ui.Row(c).AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(8).Shrink(0).Children(func() {
			ui.Row(c).AlignItems(ui.Center).Gap(8).MinWidth(0).Shrink(1).Children(func() {
				ui.Text(c, cat.DashboardTopologyTitle()).FontSize(dsFontSectionTitle).FontWeight(600).TextColor(p.text).NoWrap()
				ui.Text(c, cat.DashboardTopologyHint()).FontSize(dsFontCaption).TextColor(p.textDim).SingleLine().Ellipsis("…")
			})

			ui.Row(c).AlignItems(ui.Center).Gap(10).Shrink(0).Children(func() {
				if a.dashboardSelectedLane != "" {
					btnReset := dashboardLinkButton(c.Key(key+"-reset"), p, "btn-dash-clear-lane", cat.DashboardClearFilter())
					if btnReset.Clicked() {
						a.dashboardSelectedLane = ""
					}
				}
				if hasStack {
					toggleLabel := cat.DashboardExpandAll(len(lanes))
					if expanded {
						toggleLabel = cat.DashboardCollapseStack()
					}
					btnToggle := dashboardLinkButton(c.Key(key+"-toggle"), p, "btn-dash-toggle-expand", toggleLabel)
					if btnToggle.Clicked() {
						a.dashboardLanesExpanded = !a.dashboardLanesExpanded
						a.dashboardExpandedScroll.Y = 0
					}
				}
			})
		})

		// Fan-Out Body: 196px Left Hub | 56px Bezier Connector | Parallel Lanes Stack
		ui.Row(c).Grow(1).MinHeight(0).FillWidth().AlignItems(ui.Stretch).Children(func() {
			// Left Unified Entry Hub (196px; vertically centered at fixed height in expanded mode)
			a.renderDashboardInboundHub(c, p, speedSnap, poolOnline, poolTotal, total24h, blocked24h, expanded)

			// Dynamic Fan-Out Bezier Connector (56px wide for clear, spacious S-curves)
			branches := make([]fanoutBranchVisual, 0, len(visible)+1)
			for _, l := range visible {
				branches = append(branches, fanoutBranchVisual{
					Color:  laneStrokeColor(l, p),
					Dashed: l.IsBlock,
					Width:  1.6,
					Alpha:  0.72,
				})
			}
			if !expanded && len(stacked) > 0 {
				branches = append(branches, fanoutBranchVisual{
					Color:  p.textDim,
					Dashed: true,
					Width:  1.45,
					Alpha:  0.6,
				})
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

func (a *app) renderDashboardInboundHub(
	c *ui.Context,
	p palette,
	speedSnap telemetry.SpeedSnapshot,
	poolOnline, poolTotal int,
	total24h, blocked24h int64,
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

	blockRate := 0.0
	if total24h > 0 {
		blockRate = float64(blocked24h) / float64(total24h) * 100.0
	}
	blockCol := p.textMuted
	if blocked24h > 0 {
		blockCol = p.redText
	}

	buildHubCard := func(hubKey string, fixedH float32) {
		hub := ui.Column(c.Key(hubKey)).
			Width(196).Shrink(0).
			Padding(9, 11, 9, 11).Radius(dsRadiusMD).
			Background(p.surface).Border(1, p.borderSubtle).
			Justify(ui.SpaceBetween).Gap(6)
		if fixedH > 0 {
			hub.Height(fixedH)
		} else {
			hub.FillHeight()
		}
		hub.Children(func() {
			// Mode & interface
			ui.Column(c).Gap(2).Children(func() {
				ui.Row(c).AlignItems(ui.Center).Gap(6).Children(func() {
					statusDot(c, gwDot)
					ui.Text(c, modeLabel).FontSize(dsFontSectionTitle).FontWeight(700).TextColor(p.text).SingleLine().Ellipsis("…")
				})
				ui.Text(c, ifaceLine).Font("monospace").FontSize(dsFontMicro).TextColor(p.textDim).SingleLine().Ellipsis("…")
			})

			// Live throughput inset box
			ui.Column(c).Padding(7, 8, 7, 8).Radius(dsRadiusSM).
				Background(p.card).Border(1, p.borderSubtle).Gap(3).
				Children(func() {
					ui.Row(c).AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(6).Children(func() {
						ui.Text(c, "↓ "+formatRateCompact(speedSnap.CurrentDownloadBps)).
							FontSize(dsFontBody).FontWeight(700).FontFeatures("tnum").TextColor(p.accentText).NoWrap()
						ui.Text(c, "↑ "+formatRateCompact(speedSnap.CurrentUploadBps)).
							FontSize(dsFontBody).FontWeight(700).FontFeatures("tnum").TextColor(p.greenText).NoWrap()
					})
					ui.Text(c, cat.DashboardHubThroughputMeta(int(speedSnap.ActiveConns))).
						FontSize(dsFontMicro).FontFeatures("tnum").TextColor(p.textDim).SingleLine().Ellipsis("…")
				})

			// Metadata rows
			ui.Column(c).Gap(3).Children(func() {
				hubMetaRow(c, p, cat.DashboardHubDNSLabel(), cat.DashboardHubDNSValue(), p.text, false)
				hubMetaRow(c, p, cat.DashboardHubPoolLabel(), cat.DashboardHubPoolValue(poolOnline, poolTotal), p.text, true)
				hubMetaRow(c, p, cat.DashboardHubBlockedLabel(), fmt.Sprintf("%s (%.1f%%)", formatCompactInt(blocked24h), blockRate), blockCol, true)
			})
		})
	}

	if expanded {
		ui.Column(c.Key("dash-inbound-hub-exp-wrap")).
			Width(196).Shrink(0).FillHeight().Justify(ui.Center).
			Children(func() {
				buildHubCard("dash-inbound-hub-exp", 196)
			})
		return
	}
	buildHubCard("dash-inbound-hub", 0)
}

func hubMetaRow(c *ui.Context, p palette, label, val string, valCol ui.Color, mono bool) {
	ui.Row(c).AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(6).Children(func() {
		ui.Text(c, label).FontSize(dsFontMicro).TextColor(p.textMuted).NoWrap()
		v := ui.Text(c, val).FontSize(dsFontMicro).FontWeight(600).FontFeatures("tnum").TextColor(valCol).SingleLine().Ellipsis("…")
		if mono {
			v.Font("monospace")
		}
	})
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
			for i := 0; i < n; i++ {
				b := localBranches[i]
				targetY := bounds.Y + targetOffsets[i]
				if targetY < bounds.Y-32 || targetY > bounds.Y+bounds.H+32 {
					continue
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
					pt.FillPath(new(ui.Path).Circle(x1-1.5, targetY, 2.0), strokeCol)
				}
			}
			// Unified hub exit anchor dot
			pt.FillPath(new(ui.Path).Circle(x0+1.5, midY, 2.2), hubAnchorCol)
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
					ui.Text(c, cat.DashboardLaneBlockedCount(formatCompactInt(lane.BlockedHits))).
						Font("monospace").FontSize(dsFontCaption).FontWeight(600).FontFeatures("tnum").
						TextColor(p.redText.Alpha(textAlpha)).NoWrap()
				} else {
					ui.Text(c, "↓ "+formatRateCompact(lane.DownloadBps)).
						Font("monospace").FontSize(dsFontCaption).FontWeight(600).FontFeatures("tnum").
						TextColor(p.accentText.Alpha(textAlpha)).NoWrap()
					ui.Text(c, "↑ "+formatRateCompact(lane.UploadBps)).
						Font("monospace").FontSize(dsFontCaption).FontWeight(600).FontFeatures("tnum").
						TextColor(p.greenText.Alpha(textAlpha)).NoWrap()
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
					ui.Text(c, "↓ "+formatRateCompact(sumDLRate)).Font("monospace").FontSize(dsFontCaption).FontWeight(600).
						FontFeatures("tnum").TextColor(p.accentText).NoWrap()
					ui.Text(c, "↑ "+formatRateCompact(sumULRate)).Font("monospace").FontSize(dsFontCaption).FontWeight(600).
						FontFeatures("tnum").TextColor(p.greenText).NoWrap()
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

func (a *app) renderDashboardSpeedCard(c *ui.Context, p palette, snap telemetry.SpeedSnapshot) {
	cat := a.catalog()
	peak := math.Max(snap.PeakDownloadBps, snap.PeakUploadBps)

	ui.Column(c.Key("dash-speed-card")).
		Grow(108).Basis(0).MinWidth(0).FillHeight().
		Padding(10, 14, 10, 14).Radius(dsRadiusLG).
		Background(p.card).Border(1, p.borderSubtle).
		Justify(ui.SpaceBetween).Gap(6).
		Children(func() {
			// Header
			ui.Row(c).AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(8).Shrink(0).Children(func() {
				ui.Row(c).AlignItems(ui.Center).Gap(8).MinWidth(0).Shrink(1).Children(func() {
					ui.Text(c, cat.DashboardSpeedTitle()).FontSize(dsFontSectionTitle).FontWeight(600).TextColor(p.text).NoWrap()
					ui.Text(c, cat.DashboardSpeedLegend()).FontSize(dsFontMicro).TextColor(p.textDim).SingleLine().Ellipsis("…")
				})
				ui.Row(c).AlignItems(ui.Center).Gap(10).Shrink(0).Children(func() {
					ui.Text(c, "↓ "+formatRateCompact(snap.CurrentDownloadBps)).
						Font("monospace").FontSize(dsFontBody).FontWeight(700).FontFeatures("tnum").TextColor(p.accentText).NoWrap()
					ui.Text(c, "↑ "+formatRateCompact(snap.CurrentUploadBps)).
						Font("monospace").FontSize(dsFontBody).FontWeight(700).FontFeatures("tnum").TextColor(p.greenText).NoWrap()
				})
			})

			// 60s Dual-Series Vector Oscilloscope
			samples := append([]telemetry.SpeedSample(nil), snap.Samples...)
			dlCol := p.accent
			ulCol := p.green
			gridCol := p.borderSubtle
			ui.Box(c.Key("dash-speed-canvas")).Grow(1).FillWidth().MinHeight(54).Draw(func(pt *ui.Painter, bounds ui.Rect) {
				drawSpeedOscilloscope(pt, bounds, samples, dlCol, ulCol, gridCol)
			})

			// X-Axis ticks
			ui.Row(c).FillWidth().Justify(ui.SpaceBetween).AlignItems(ui.Center).Shrink(0).Children(func() {
				ui.Text(c, "-60s").Font("monospace").FontSize(dsFontMicro).TextColor(p.textDim).NoWrap()
				ui.Text(c, "-40s").Font("monospace").FontSize(dsFontMicro).TextColor(p.textDim).NoWrap()
				ui.Text(c, "-20s").Font("monospace").FontSize(dsFontMicro).TextColor(p.textDim).NoWrap()
				ui.Text(c, cat.DashboardSpeedPeakNow(formatRateCompact(peak))).
					Font("monospace").FontSize(dsFontMicro).FontFeatures("tnum").TextColor(p.textDim).NoWrap()
			})
		})
}

func drawSpeedOscilloscope(pt *ui.Painter, bounds ui.Rect, samples []telemetry.SpeedSample, dlCol, ulCol, gridCol ui.Color) {
	if bounds.W <= 4 || bounds.H <= 8 {
		return
	}
	const padT, padB, padL, padR float32 = 6, 4, 2, 4
	x0 := bounds.X + padL
	y0 := bounds.Y + padT
	plotW := bounds.W - padL - padR
	plotH := bounds.H - padT - padB
	if plotW <= 0 || plotH <= 0 {
		return
	}

	// Subtle horizontal hairline grid (top dashed, mid dashed, bottom solid)
	for _, frac := range []float32{0.0, 0.5} {
		gy := y0 + plotH*frac
		gp := new(ui.Path)
		gp.MoveTo(x0, gy).LineTo(x0+plotW, gy).Dash(0, 3, 3)
		pt.StrokePath(gp, 1, gridCol)
	}
	pt.Line(x0, y0+plotH, x0+plotW, y0+plotH, 1, gridCol)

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
	maxY := math.Max(peak*1.12, 64*1024) // floor at 64 KB/s so tiny idle noise stays calm near baseline

	dlPts := make([][2]float32, n)
	ulPts := make([][2]float32, n)
	for i, s := range samples {
		x := x0 + (float32(i)/float32(n-1))*plotW
		dlY := y0 + plotH - float32(math.Min(1.0, s.DownloadBps/maxY))*plotH
		ulY := y0 + plotH - float32(math.Min(1.0, s.UploadBps/maxY))*plotH
		dlPts[i] = [2]float32{x, dlY}
		ulPts[i] = [2]float32{x, ulY}
	}

	// Download area gradient fill
	area := new(ui.Path)
	area.MoveTo(x0, y0+plotH)
	for _, p := range dlPts {
		area.LineTo(p[0], p[1])
	}
	area.LineTo(x0+plotW, y0+plotH).Close()
	pt.FillPathGradient(area, ui.LinearGradient{
		From:  dlCol.Alpha(0.18),
		To:    dlCol.Alpha(0.01),
		Angle: 180,
	})

	// Download & upload strokes
	dlPath := new(ui.Path)
	dlPath.MoveTo(dlPts[0][0], dlPts[0][1])
	for i := 1; i < n; i++ {
		dlPath.LineTo(dlPts[i][0], dlPts[i][1])
	}
	dlPath.Cap(ui.RoundCap).Join(ui.RoundJoin)
	pt.StrokePath(dlPath, 1.8, dlCol)

	ulPath := new(ui.Path)
	ulPath.MoveTo(ulPts[0][0], ulPts[0][1])
	for i := 1; i < n; i++ {
		ulPath.LineTo(ulPts[i][0], ulPts[i][1])
	}
	ulPath.Cap(ui.RoundCap).Join(ui.RoundJoin)
	pt.StrokePath(ulPath, 1.4, ulCol)

	// Terminal sample dots
	lastDL := dlPts[n-1]
	lastUL := ulPts[n-1]
	pt.FillPath(new(ui.Path).Circle(lastDL[0], lastDL[1], 2.8), dlCol)
	pt.FillPath(new(ui.Path).Circle(lastUL[0], lastUL[1], 2.2), ulCol)
}

func (a *app) renderDashboardFailureCard(c *ui.Context, p palette) {
	cat := a.catalog()
	var failures []telemetry.AggregatedFailure
	if a.failureMonitor != nil {
		failures = a.failureMonitor.ListUnresolved()
	}
	unresolved := len(failures)

	ui.Column(c.Key("dash-failure-card")).
		Grow(100).Basis(0).MinWidth(0).FillHeight().
		Padding(10, 14, 10, 14).Radius(dsRadiusLG).
		Background(p.card).Border(1, p.borderSubtle).
		Gap(6).
		Children(func() {
			// Header
			ui.Row(c).AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(8).Shrink(0).Children(func() {
				ui.Text(c, cat.DashboardFailureTitle()).FontSize(dsFontSectionTitle).FontWeight(600).TextColor(p.text).NoWrap()
				if unresolved > 0 {
					tagPill(c, cat.DashboardFailureUnresolved(unresolved), p.redText, p.redBg)
				} else {
					tagPill(c, cat.DashboardFailureAllClear(), p.greenText, p.greenBg)
				}
			})

			if unresolved == 0 {
				ui.Column(c).Grow(1).FillWidth().AlignItems(ui.Center).Justify(ui.Center).Children(func() {
					ui.Text(c, cat.DashboardFailureEmpty()).FontSize(dsFontCaption).TextColor(p.textDim)
				})
				return
			}

			// Show top 2 unresolved items cleanly inside the 138px equal-height card
			maxRows := min(2, len(failures))
			ui.Column(c).Grow(1).FillWidth().Gap(6).Justify(ui.Center).Children(func() {
				for i := 0; i < maxRows; i++ {
					item := failures[i]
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
						FillWidth().AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(8).
						Padding(5, 9, 5, 9).Radius(dsRadiusSM).
						Background(p.surface).Border(1, p.borderSubtle).
						Children(func() {
							ui.Column(c).Grow(1).MinWidth(0).Gap(1).Children(func() {
								ui.Text(c, targetLabel).Font("monospace").FontSize(dsFontCaption).FontWeight(600).
									TextColor(p.text).SingleLine().Ellipsis("…")
								ui.Text(c, cat.DashboardFailureSub(catLabel, item.FailCount, origRule)).
									FontSize(dsFontMicro).TextColor(p.textDim).SingleLine().Ellipsis("…")
							})

							btnFix := compactStripButton(c.Key(fmt.Sprintf("btn-dash-fm-fix-%d", i)), p, "btn-dash-fm-fix-"+item.Target, suggestLabel, p.accentText)
							if btnFix.Clicked() {
								a.openCreateRuleDialogWithTarget(item.Target, item.RecommendedAction)
							}
						})
				}
			})
		})
}

func (a *app) renderDashboardAppTrafficCard(c *ui.Context, p palette, selectedLane *dashboardLaneItem) {
	cat := a.catalog()
	rangeDays := 1
	rangeLabel := cat.DashboardAppsRangeToday()
	switch a.dashboardAppRange {
	case 1:
		rangeDays = 7
		rangeLabel = cat.DashboardAppsRange7dLong()
	case 2:
		rangeDays = 30
		rangeLabel = cat.DashboardAppsRange30dLong()
	}

	var summary telemetry.AppTrafficSummary
	if a.traffic != nil {
		summary = a.traffic.AppHistory(rangeDays)
	}
	subText := fmt.Sprintf("%s %s", rangeLabel, formatBytesCompact(summary.TotalDownload+summary.TotalUpload))
	if selectedLane != nil {
		subText = cat.DashboardAppsFocus(selectedLane.Name, rangeLabel)
	}

	ui.Column(c.Key("dash-apps-card")).
		Grow(108).Basis(0).MinWidth(0).FillHeight().
		Padding(10, 14, 10, 14).Radius(dsRadiusLG).
		Background(p.card).Border(1, p.borderSubtle).
		Gap(6).
		Children(func() {
			// Header + Range Segmented Switcher
			ui.Row(c).AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(8).Shrink(0).Children(func() {
				ui.Row(c).AlignItems(ui.Center).Gap(8).MinWidth(0).Shrink(1).Children(func() {
					ui.Text(c, cat.DashboardAppsTitle()).FontSize(dsFontSectionTitle).FontWeight(600).TextColor(p.text).NoWrap()
					ui.Text(c, subText).FontSize(dsFontCaption).FontFeatures("tnum").TextColor(p.textDim).SingleLine().Ellipsis("…")
				})
				rangeOpts := []segmentedOption{
					{Label: cat.DashboardAppsRangeToday(), A11yLabel: "dash-range-today"},
					{Label: cat.DashboardAppsRange7d(), A11yLabel: "dash-range-7d"},
					{Label: cat.DashboardAppsRange30d(), A11yLabel: "dash-range-30d"},
				}
				compactSegmentedOptions(c.Key("dash-apps-range"), p, &a.dashboardAppRange, rangeOpts)
			})

			// Table Header
			ui.Row(c).FillWidth().Padding(0, 4, 5, 4).Gap(8).AlignItems(ui.Center).
				BorderWidth(0, 0, 1, 0).BorderColor(p.borderSubtle).Shrink(0).
				Children(func() {
					ui.Text(c, cat.DashboardAppsColApp()).FontSize(dsFontMicro).FontWeight(500).TextColor(p.textDim).Grow(1).MinWidth(0)
					ui.Text(c, cat.DashboardAppsColLane()).FontSize(dsFontMicro).FontWeight(500).TextColor(p.textDim).Width(78).NoWrap()
					ui.Text(c, cat.DashboardAppsColShare()).FontSize(dsFontMicro).FontWeight(500).TextColor(p.textDim).Width(74).NoWrap()
					ui.Text(c, cat.DashboardAppsColDLUL()).FontSize(dsFontMicro).FontWeight(500).TextColor(p.textDim).Width(116).TextAlign(ui.End).NoWrap()
					ui.Text(c, cat.DashboardAppsColTotal()).FontSize(dsFontMicro).FontWeight(500).TextColor(p.textDim).Width(62).TextAlign(ui.End).NoWrap()
				})

			if len(summary.Apps) == 0 {
				ui.Column(c).Grow(1).FillWidth().AlignItems(ui.Center).Justify(ui.Center).Children(func() {
					ui.Text(c, cat.DashboardAppsEmpty()).FontSize(dsFontCaption).TextColor(p.textDim)
				})
				return
			}

			var maxTot uint64 = 1
			for _, appItem := range summary.Apps {
				if tot := appItem.Download + appItem.Upload; tot > maxTot {
					maxTot = tot
				}
			}

			ui.Scroll(c.Key("dash-apps-scroll")).
				TrackScroll(&a.dashboardAppsScroll).
				Grow(1).Fill().MinHeight(0).
				Children(func() {
					ui.Column(c).FillWidth().Children(func() {
						for idx, appItem := range summary.Apps {
							tot := appItem.Download + appItem.Upload
							dlRatio := float32(appItem.Download) / float32(maxTot)
							ulRatio := float32(appItem.Upload) / float32(maxTot)

							match := selectedLane != nil && (appItem.PrimaryLaneID == selectedLane.ID || appItem.ByLane[selectedLane.ID] > 0)
							muted := selectedLane != nil && !match
							alpha := float32(1.0)
							if muted {
								alpha = 0.4
							}

							rowBg := ui.Transparent
							if match {
								rowBg = p.accentBg
							}
							dispName := a.dashboardAppDisplayName(appItem.AppName)
							mono := appMonogram(dispName)
							laneLbl := a.dashboardLaneLabelByID(appItem.PrimaryLaneID)

							row := ui.Row(c.Key("dash-app-row-"+appItem.AppName)).
								FillWidth().Padding(5, 4, 5, 4).Gap(8).AlignItems(ui.Center).
								Background(rowBg).Radius(dsRadiusXS)
							if idx < len(summary.Apps)-1 {
								row.BorderWidth(0, 0, 1, 0).BorderColor(p.borderSubtle.Alpha(0.6))
							}
							row.Children(func() {
								// App monogram + name
								ui.Row(c).Grow(1).MinWidth(0).AlignItems(ui.Center).Gap(7).Children(func() {
									ui.Row(c).Size(20, 20).Radius(5).Background(p.elevated).
										Border(1, p.borderSubtle).AlignItems(ui.Center).Justify(ui.Center).Shrink(0).
										Children(func() {
											ui.Text(c, mono).FontSize(9.5).FontWeight(700).TextColor(p.textMuted.Alpha(alpha)).NoWrap()
										})
									ui.Text(c, dispName).FontSize(dsFontBody).FontWeight(600).
										TextColor(p.text.Alpha(alpha)).SingleLine().Ellipsis("…")
								})

								// Primary lane tag
								ui.Row(c).Width(78).Shrink(0).AlignItems(ui.Center).Children(func() {
									ui.Row(c).Padding(2, 6, 2, 6).Radius(dsRadiusXS).Background(p.elevated).
										Children(func() {
											ui.Text(c, laneLbl).FontSize(dsFontMicro).TextColor(p.textMuted.Alpha(alpha)).
												SingleLine().Ellipsis("…")
										})
								})

								// Dual DL/UL share bar
								ui.Box(c).Width(74).Height(5).Shrink(0).Draw(func(pt *ui.Painter, bounds ui.Rect) {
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

								// DL / UL bytes
								ui.Text(c, fmt.Sprintf("↓%s · ↑%s", formatBytesCompact(appItem.Download), formatBytesCompact(appItem.Upload))).
									Font("monospace").FontSize(dsFontMicro).FontFeatures("tnum").
									TextColor(p.textMuted.Alpha(alpha)).Width(116).TextAlign(ui.End).SingleLine().Ellipsis("…").Shrink(0)

								// Total bytes
								ui.Text(c, formatBytesCompact(tot)).
									Font("monospace").FontSize(dsFontCaption).FontWeight(700).FontFeatures("tnum").
									TextColor(p.text.Alpha(alpha)).Width(62).TextAlign(ui.End).NoWrap().Shrink(0)
							})
						}
					})
				})
		})
}

func (a *app) renderDashboardEwmaTableCard(c *ui.Context, p palette, nodes []dashboardPoolNodeItem, selectedLane *dashboardLaneItem) {
	cat := a.catalog()
	selectedNodeSet := make(map[string]bool)
	if selectedLane != nil {
		for _, id := range selectedLane.CandidateNodeID {
			selectedNodeSet[id] = true
		}
	}

	ui.Column(c.Key("dash-ewma-card")).
		Grow(100).Basis(0).MinWidth(0).FillHeight().
		Padding(10, 14, 10, 14).Radius(dsRadiusLG).
		Background(p.card).Border(1, p.borderSubtle).
		Gap(6).
		Children(func() {
			// Header
			ui.Row(c).AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(8).Shrink(0).Children(func() {
				ui.Row(c).AlignItems(ui.Center).Gap(8).MinWidth(0).Shrink(1).Children(func() {
					ui.Text(c, cat.DashboardEwmaTitle()).FontSize(dsFontSectionTitle).FontWeight(600).TextColor(p.text).NoWrap()
					ui.Text(c, cat.DashboardEwmaFormula()).FontSize(dsFontMicro).TextColor(p.textDim).SingleLine().Ellipsis("…")
				})
				btnNodes := dashboardLinkButton(c.Key("btn-dash-manage-nodes"), p, "btn-dash-manage-nodes", cat.DashboardManageNodes())
				if btnNodes.Clicked() {
					a.activeTab = TabNodes
				}
			})

			// Table Header
			ui.Row(c).FillWidth().Padding(0, 4, 5, 4).Gap(6).AlignItems(ui.Center).
				BorderWidth(0, 0, 1, 0).BorderColor(p.borderSubtle).Shrink(0).
				Children(func() {
					ui.Text(c, cat.DashboardEwmaColNode()).FontSize(dsFontMicro).FontWeight(500).TextColor(p.textDim).Grow(1).MinWidth(0)
					ui.Text(c, cat.DashboardEwmaColEWMA()).FontSize(dsFontMicro).FontWeight(500).TextColor(p.textDim).Width(56).TextAlign(ui.End).NoWrap()
					ui.Text(c, cat.DashboardEwmaColSR()).FontSize(dsFontMicro).FontWeight(500).TextColor(p.textDim).Width(48).TextAlign(ui.End).NoWrap()
					ui.Text(c, cat.DashboardEwmaColScore()).FontSize(dsFontMicro).FontWeight(500).TextColor(p.textDim).Width(48).TextAlign(ui.End).NoWrap()
					ui.Text(c, cat.DashboardEwmaColCircuit()).FontSize(dsFontMicro).FontWeight(500).TextColor(p.textDim).Width(56).TextAlign(ui.End).NoWrap()
					ui.Text(c, cat.DashboardEwmaColAction()).FontSize(dsFontMicro).FontWeight(500).TextColor(p.textDim).Width(28).TextAlign(ui.End).NoWrap()
				})

			if len(nodes) == 0 {
				ui.Column(c).Grow(1).FillWidth().AlignItems(ui.Center).Justify(ui.Center).Children(func() {
					ui.Text(c, cat.DashboardEwmaEmpty()).FontSize(dsFontCaption).TextColor(p.textDim)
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
							match := selectedLane != nil && selectedNodeSet[svc.ID]
							muted := selectedLane != nil && !match
							alpha := float32(1.0)
							if muted {
								alpha = 0.4
							}

							rowBg := ui.Transparent
							if match {
								rowBg = p.accentBg
							}

							dotCol := p.textDim.Alpha(0.45)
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
								ewmaCol = dashboardLatencyColor(n.EWMAMs, p)
							}

							srStr := "—"
							srCol := p.textDim
							if n.HasDials {
								srStr = fmt.Sprintf("%.1f%%", n.SuccessRate)
								if n.SuccessRate < 80 {
									srCol = p.amberText
								} else {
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

							cbStr := cat.DashboardEwmaCircuitNormal()
							cbCol := p.greenText
							if !n.Running {
								cbStr = "—"
								cbCol = p.textDim
							} else if n.CircuitState == telemetry.CircuitOpen {
								cbStr = cat.DashboardEwmaCircuitOpen()
								cbCol = p.redText
							} else if n.CircuitState == telemetry.CircuitHalfOpen {
								cbStr = cat.DashboardEwmaCircuitHalfOpen()
								cbCol = p.amberText
							}

							row := ui.Row(c.Key("dash-ewma-row-"+svc.ID)).
								FillWidth().Padding(6, 4, 6, 4).Gap(6).AlignItems(ui.Center).
								Background(rowBg).Radius(dsRadiusXS)
							if idx < len(nodes)-1 {
								row.BorderWidth(0, 0, 1, 0).BorderColor(p.borderSubtle.Alpha(0.6))
							}
							row.Children(func() {
								// Node / Engine
								ui.Column(c).Grow(1).MinWidth(0).Gap(1).Children(func() {
									ui.Row(c).AlignItems(ui.Center).Gap(6).MinWidth(0).Children(func() {
										statusDot(c, dotCol.Alpha(alpha))
										ui.Text(c, svc.Name).FontSize(dsFontBody).FontWeight(600).
											TextColor(p.text.Alpha(alpha)).SingleLine().Ellipsis("…").Shrink(1).MinWidth(0)
										if n.PrimaryTag != "" {
											ui.Row(c).Padding(1, 5, 1, 5).Radius(dsRadiusXS).Background(p.elevated).Shrink(0).
												Children(func() {
													ui.Text(c, n.PrimaryTag).FontSize(9.5).TextColor(p.textMuted.Alpha(alpha)).NoWrap()
												})
										}
									})
									if n.WarpChained {
										ui.Row(c).AlignItems(ui.Center).Padding(0, 0, 0, 13).MinWidth(0).Children(func() {
											ui.Text(c, n.ProtocolText+" · "+n.EngineText).
												Font("monospace").FontSize(dsFontMicro).TextColor(p.textDim.Alpha(alpha)).
												SingleLine().Ellipsis("…").Shrink(1).MinWidth(0)
											ui.Text(c, " ➔ WARP").
												Font("monospace").FontSize(dsFontMicro).TextColor(p.amberText.Alpha(alpha * 0.9)).
												NoWrap().Shrink(0)
										})
									} else if svc.EffectiveProtocol() == config.ProtoWARP {
										ui.Row(c).AlignItems(ui.Center).Padding(0, 0, 0, 13).MinWidth(0).Children(func() {
											ui.Text(c, n.ProtocolText).
												Font("monospace").FontSize(dsFontMicro).TextColor(p.amberText.Alpha(alpha * 0.9)).
												NoWrap().Shrink(0)
											ui.Text(c, " · "+n.EngineText).
												Font("monospace").FontSize(dsFontMicro).TextColor(p.textDim.Alpha(alpha)).
												SingleLine().Ellipsis("…").Shrink(1).MinWidth(0)
										})
									} else {
										ui.Text(c, n.ProtocolText+" · "+n.EngineText).
											Font("monospace").FontSize(dsFontMicro).TextColor(p.textDim.Alpha(alpha)).
											Padding(0, 0, 0, 13).SingleLine().Ellipsis("…")
									}
								})

								// EWMA
								ui.Text(c, ewmaStr).Font("monospace").FontSize(dsFontCaption).FontWeight(600).
									FontFeatures("tnum").TextColor(ewmaCol.Alpha(alpha)).Width(56).TextAlign(ui.End).NoWrap().Shrink(0)

								// Success Rate
								ui.Text(c, srStr).Font("monospace").FontSize(dsFontCaption).
									FontFeatures("tnum").TextColor(srCol.Alpha(alpha)).Width(48).TextAlign(ui.End).NoWrap().Shrink(0)

								// Score
								ui.Text(c, scoreStr).Font("monospace").FontSize(dsFontCaption).FontWeight(600).
									FontFeatures("tnum").TextColor(p.text.Alpha(alpha)).Width(48).TextAlign(ui.End).NoWrap().Shrink(0)

								// Circuit
								ui.Text(c, cbStr).FontSize(dsFontCaption).
									TextColor(cbCol.Alpha(alpha)).Width(56).TextAlign(ui.End).NoWrap().Shrink(0)

								// Single-node probe action
								ui.Row(c).Width(28).Shrink(0).Justify(ui.End).AlignItems(ui.Center).Children(func() {
									dimmed := !n.Running || n.Probing
									probeBtn := quietRowIconButton(c.Key("btn-dash-probe-"+svc.ID), p, iconBolt, "btn-dash-probe-"+svc.ID, dimmed, false).
										Tooltip(cat.DashboardEwmaProbeTooltip(svc.Name))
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
	if ms >= 250 {
		return p.redText
	}
	if ms >= 120 {
		return p.amberText
	}
	return p.greenText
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

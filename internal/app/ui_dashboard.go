package app

import (
	"fmt"
	"math"
	"net"
	"sort"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"naive-client/internal/config"
	"naive-client/internal/routing"
	"naive-client/internal/runner"
	"naive-client/internal/tailnet"
	"naive-client/internal/telemetry"
	"naive-client/locales"
)

const dashboardVisibleLanes = 4

var (
	styleDashLaneRowBase = s.Of(
		s.Width(s.Fill), s.MinWidth(0), s.Overflow(s.Clip), s.PaddingX(10), s.Radius(dsRadiusSM),
		s.BorderWidth(1),
		s.Background(pal.surface), s.BorderColor(pal.borderSubtle),
		s.Hover(s.Background(pal.cardHover), s.BorderColor(pal.border)),
	)
	styleDashLaneRowSelected = s.Of(
		s.Background(pal.accentBg), s.BorderColor(pal.accent),
		s.Hover(s.Background(pal.accentBg), s.BorderColor(pal.accent)),
	)
	dashActivePillShadow = s.BoxShadow{
		Y: 1, Blur: 2,
		Color: pal.segActiveShadowCol,
	}
)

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
	Color  s.Color
	Dashed bool
	Width  float32
	Alpha  float32
	Active bool
}

type dashboardPageSnapshot struct {
	speedSnap          telemetry.SpeedSnapshot
	todayDL            uint64
	todayUL            uint64
	poolOnline         int
	poolTotal          int
	total24h           int64
	blocked24h         int64
	lanes              []dashboardLaneItem
	lanesByID          map[string]dashboardLaneItem
	poolNodes          []dashboardPoolNodeItem
	mapScene           dashboardMapScene
	unresolvedFailures int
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

type dashboardLaneLayoutMetrics struct {
	showSpeed   bool
	showTraffic bool
	showPreview bool
	nameColW    float32
	rowGap      float32
}

// computeDashboardLaneLayoutMetrics decides which optional lane columns fit inside the topology
// card at its current laid-out width, progressively hiding traffic first and then speed on narrow windows.
func computeDashboardLaneLayoutMetrics(cardW float32, expanded bool) dashboardLaneLayoutMetrics {
	if cardW <= 0 {
		cardW = 670
	}
	// Card horizontal padding (32) + border (2) + Inbound Hub (210) + Fanout connector (88) + Row padding/border (22) = 354.
	overhead := float32(354)
	if expanded {
		overhead += 2 // expanded ScrollView inner right padding
	}
	innerLaneW := cardW - overhead
	m := dashboardLaneLayoutMetrics{
		showSpeed:   innerLaneW >= 448,
		showTraffic: innerLaneW >= 604,
		showPreview: innerLaneW >= 220,
		nameColW:    128,
		rowGap:      10,
	}
	if innerLaneW < 200 {
		m.nameColW = 84
		m.rowGap = 6
	} else if innerLaneW < 280 {
		m.nameColW = 104
		m.rowGap = 8
	}
	return m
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
	if a.tun != nil {
		if name := a.tun.InterfaceName(); name != "" {
			return name
		}
	}
	return "utun"
}

func (a *app) isGatewayStarting() bool {
	a.gatewayMu.Lock()
	starting := a.gatewayStarting
	a.gatewayMu.Unlock()
	return starting
}

func (a *app) dashboardGatewayAddr(port int, allowLAN bool) string {
	if gw := a.getGateway(); gw != nil {
		if allowLAN {
			if addr := gw.Addr(); addr != "" {
				if host, _, err := net.SplitHostPort(addr); err == nil && (host == "0.0.0.0" || host == "::") {
					return addr
				}
			}
			if gwPort := gw.Port(); gwPort > 0 {
				return fmt.Sprintf("0.0.0.0:%d", gwPort)
			}
		} else if addr := gw.LocalProxyAddr(); addr != "" {
			return addr
		}
	}
	if port <= 0 {
		port = a.gatewayPort()
	}
	if port <= 0 {
		port = 10809
	}
	if allowLAN {
		return fmt.Sprintf("0.0.0.0:%d", port)
	}
	return fmt.Sprintf("127.0.0.1:%d", port)
}

func (a *app) dashboardGatewaySubtitle(mode string, port int, allowLAN bool) string {
	addr := a.dashboardGatewayAddr(port, allowLAN)
	switch mode {
	case "tun":
		return a.tunInterfaceName() + " · " + addr
	case "sysproxy":
		return "SysProxy · " + addr
	default:
		if allowLAN {
			return "LAN · " + addr
		}
		return "Loopback · " + addr
	}
}

func (a *app) buildDashboardLanes(laneStats map[string]telemetry.LaneTrafficStats, running map[string]bool, blocked24h, total24h int64) []dashboardLaneItem {
	cat := a.catalog()
	prioritized := routing.PrioritizedRules(a.routingRulesSnapshot())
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
	if a.tailnetEnabled() || (a.tailnetMgr != nil && a.tailnetMgr.Status().ActiveMode != tailnet.ModeOff && a.tailnetMgr.Status().Enabled) {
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
		Action:  a.routingFinal(),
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
	if svc.IsCompanionWarp() || svc.HasInlineWARP() {
		return "+WARP"
	}
	if svc.EffectiveProtocol() == config.ProtoWARP {
		if svc.IsBuiltinWarp() {
			if tr := strings.TrimPrefix(a.warpTransportPillLabel(svc), "WARP · "); tr != "" && tr != a.warpTransportPillLabel(svc) {
				return tr
			}
		}
		return "WARP"
	}
	return ""
}

func (a *app) buildDashboardPoolNodes(running map[string]bool) []dashboardPoolNodeItem {
	items := make([]dashboardPoolNodeItem, 0, len(running))
	for _, svc := range a.servicesSnapshot() {
		if svc.IsBuiltinWarp() || svc.IsCompanionWarp() || !running[svc.ID] {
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
		warpChained := svc.IsCompanionWarp() || svc.HasInlineWARP()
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

func (a *app) renderDashboardPage() {
	dashMemo := ui.NewMemoFunc(func() dashboardPageSnapshot {
		_ = a.sig.telemetryRev.Get()
		_ = a.insights.rev.Get()
		svcs := a.sig.services.Get()
		_ = a.sig.runningIDs.Get()
		_ = a.sig.routingRules.Get()
		_ = a.sig.routingFinal.Get()
		_ = a.sig.serviceStatusRev.Get()
		_ = a.sig.gatewayStatusRev.Get()
		_ = a.sig.trafficMode.Get()
		if a.settingsUI != nil && a.settingsUI.gatewayPort != nil {
			_ = a.settingsUI.gatewayPort.Get()
		}
		_ = a.sig.tailnetRev.Get()
		if a.tailnetUI != nil && a.tailnetUI.enabled != nil {
			_ = a.tailnetUI.enabled.Get()
		}
		_ = locales.Current()
		topoView := a.dashboard.topologyView.Get()
		mapExp := a.dashboard.mapExpanded.Get()
		selMapKey := a.dashboard.selectedMapKey.Get()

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

		var running map[string]bool
		if a.mgr != nil {
			running = a.mgr.RunningServiceIDs()
		}
		poolOnline, poolTotal := 0, 0
		for _, svc := range svcs {
			if svc.IsBuiltinWarp() || svc.IsCompanionWarp() {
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
		lanesByID := make(map[string]dashboardLaneItem, len(lanes))
		for _, l := range lanes {
			lanesByID[l.ID] = l
		}
		poolNodes := a.buildDashboardPoolNodes(running)

		var mapScene dashboardMapScene
		if topoView == dashboardTopologyViewMap || mapExp || selMapKey != "" {
			mapScene = a.buildDashboardMapScene(poolNodes, lanes, outboundStats)
		}

		unresolvedFailures := 0
		if a.failureMonitor != nil {
			unresolvedFailures = len(a.failureMonitor.ListUnresolved())
		}

		return dashboardPageSnapshot{
			speedSnap:          speedSnap,
			todayDL:            todayDL,
			todayUL:            todayUL,
			poolOnline:         poolOnline,
			poolTotal:          poolTotal,
			total24h:           total24h,
			blocked24h:         blocked24h,
			lanes:              lanes,
			lanesByID:          lanesByID,
			poolNodes:          poolNodes,
			mapScene:           mapScene,
			unresolvedFailures: unresolvedFailures,
		}
	}, nil)

	sceneMemo := ui.NewMemoFunc(func() dashboardMapScene {
		return dashMemo.Get().mapScene
	}, nil)

	// Purely derive active cross-filter selection; clear stale selections in Watch rather than during memo evaluation.
	ui.WatchFunc(dashMemo.Get, func(snap, _ dashboardPageSnapshot) {
		if selLane := a.dashboard.selectedLane.Peek(); selLane != "" {
			if _, ok := snap.lanesByID[selLane]; !ok {
				a.setDashboardSelectedLane("")
			}
		}
		selMapKey := a.dashboard.selectedMapKey.Peek()
		selMapNode := a.dashboard.selectedMapNodeID.Peek()
		if selMapKey != "" && selMapKey != dashboardMapOriginDirectKey {
			var foundCluster *dashboardMapCluster
			for i := range snap.mapScene.Clusters {
				if snap.mapScene.Clusters[i].Key == selMapKey {
					foundCluster = &snap.mapScene.Clusters[i]
					break
				}
			}
			if foundCluster == nil {
				a.setDashboardSelectedMap("", "")
			} else if selMapNode != "" {
				matched := false
				for _, en := range foundCluster.Nodes {
					if en.NodeID == selMapNode {
						matched = true
						break
					}
				}
				if !matched {
					a.setDashboardSelectedMap(selMapKey, "")
				}
			}
		}
	}, nil)

	selFilterMemo := ui.NewMemoFunc(func() *dashboardSelectionFilter {
		snap := dashMemo.Get()
		cat := locales.Current()
		selLaneID := a.dashboard.selectedLane.Get()
		selMapKey := a.dashboard.selectedMapKey.Get()
		selMapNodeID := a.dashboard.selectedMapNodeID.Get()

		if selLaneID != "" {
			if lane, ok := snap.lanesByID[selLaneID]; ok {
				nodeSet := make(map[string]bool, len(lane.CandidateNodeID))
				for _, id := range lane.CandidateNodeID {
					nodeSet[id] = true
				}
				return &dashboardSelectionFilter{
					Label:   lane.Name,
					LaneIDs: map[string]bool{lane.ID: true},
					NodeIDs: nodeSet,
				}
			}
		}
		if selMapKey == dashboardMapOriginDirectKey {
			laneSet := make(map[string]bool, len(snap.mapScene.DirectLaneIDs)+len(snap.mapScene.TailnetLaneIDs))
			for _, id := range snap.mapScene.DirectLaneIDs {
				laneSet[id] = true
			}
			for _, id := range snap.mapScene.TailnetLaneIDs {
				laneSet[id] = true
			}
			label := cat.DashboardLaneDirect()
			if snap.mapScene.Origin.City != "" {
				label = label + " · " + snap.mapScene.Origin.City
			}
			return &dashboardSelectionFilter{
				Label:   label,
				LaneIDs: laneSet,
			}
		}
		if selMapKey != "" {
			for i := range snap.mapScene.Clusters {
				cl := &snap.mapScene.Clusters[i]
				if cl.Key != selMapKey {
					continue
				}
				laneSet := make(map[string]bool, len(cl.LaneIDs))
				nodeSet := make(map[string]bool, len(cl.NodeIDs))
				label := cl.displayName()
				matchedSingle := false
				if selMapNodeID != "" {
					for _, en := range cl.Nodes {
						if en.NodeID == selMapNodeID {
							matchedSingle = true
							label = en.Name
							nodeSet[en.NodeID] = true
							for _, lid := range en.LaneIDs {
								laneSet[lid] = true
							}
							break
						}
					}
				}
				if !matchedSingle {
					for _, id := range cl.LaneIDs {
						laneSet[id] = true
					}
					for _, id := range cl.NodeIDs {
						nodeSet[id] = true
					}
				}
				return &dashboardSelectionFilter{
					Label:   label,
					LaneIDs: laneSet,
					NodeIDs: nodeSet,
				}
			}
		}
		return nil
	}, nil)

	ui.Column().Key("dashboard-page").Style(s.Grow(1), s.Width(s.Fill), s.Height(s.Fill), s.MinHeight(0)).Children(func() {
		// Page Header: Title + lightweight global summary | on-demand anomaly capsule when failures exist
		dsPageHeader("dashboard-header", false, func() {
			ui.Row().Style(s.Align(s.Center), s.Gap(10), s.MinWidth(0), s.Shrink(1)).Children(func() {
				dsPageTitle(locales.NavDashboard)
				ui.Row().Style(s.Align(s.Center), s.Gap(dsSpaceSM), s.MinWidth(0), s.Shrink(1)).Children(func() {
					ui.ButtonBase().
						Key("btn-dash-open-active-conns").
						Label("btn-dash-open-active-conns").
						Tooltip(locales.DashboardHeaderActiveConnsTooltip).
						Style(
							s.Padding(2, 6, 2, 6), s.Radius(dsRadiusXS),
							s.Background(s.Transparent), s.TextColor(pal.textMuted),
							s.Hover(s.Background(pal.elevated), s.TextColor(pal.accentText)),
							s.Pressed(s.Background(pal.borderSubtle), s.TextColor(pal.accentText)),
						).
						OnClick(func() {
							a.setInsightsSubTab(2)
							a.insights.resumeConns()
							if a.insights.connsScroll != nil {
								a.insights.connsScroll.ScrollTo(0, 0)
							}
							a.setActiveTab(TabInsights)
						}).
						Children(func() {
							ui.Text(func() string {
								return locales.DashboardHeaderActiveConns(int(dashMemo.Get().speedSnap.ActiveConns))
							}).Style(s.FontSize(dsFontBody), s.FontFeatures("tnum"), s.NoWrap(true))
						})

					ui.Text("·").Style(s.FontSize(dsFontBody), s.TextColor(pal.textDim), s.NoWrap(true))
					ui.Text(func() string {
						snap := dashMemo.Get()
						cat := locales.Current()
						return cat.DashboardHeaderTodayTotal(formatBytesCompact(snap.todayDL+snap.todayUL)) +
							" · " + cat.DashboardHeaderPool(snap.poolOnline, snap.poolTotal)
					}).Style(s.FontSize(dsFontBody), s.FontFeatures("tnum"), s.TextColor(pal.textMuted), s.SingleLine(true), s.Ellipsis("…"))
				})
			})
		}, func() {
			ui.Show(func() bool { return dashMemo.Get().unresolvedFailures > 0 }, func() {
				ui.ButtonBase().
					Key("btn-dash-open-failures").
					Label("btn-dash-open-failures").
					Style(
						s.Align(s.Center), s.Gap(6),
						s.Height(26), s.Padding(0, 10, 0, 9), s.Radius(dsRadiusPill),
						s.Background(pal.redBg), s.BorderWidth(1), s.BorderColor(pal.red.Alpha(0.28)),
						s.Hover(s.Background(pal.red.Alpha(0.16)), s.BorderColor(pal.red.Alpha(0.45))),
						s.Pressed(s.Background(pal.red.Alpha(0.22))),
					).
					OnClick(func() {
						a.setDashboardFailureDrawerOpen(!a.dashboard.failureDrawerOpen.Peek())
					}).
					Children(func() {
						ui.Icon(iconAlert).Style(s.Width(12), s.Height(12), s.TextColor(pal.redText))
						ui.Text(func() string {
							return locales.DashboardFailureAlertPill(dashMemo.Get().unresolvedFailures)
						}).Style(s.FontSize(dsFontCaption), s.FontWeight(s.Semibold), s.FontFeatures("tnum"), s.TextColor(pal.redText), s.NoWrap(true))
					})
			})
		})

		// Main dashboard workspace: 1 (Topology + Sparkline Hub) + 1x2 (App Traffic | Proxy Pool)
		ui.Column().
			Key("dashboard-body").
			Style(
				s.Grow(1), s.Width(s.Fill), s.Height(s.Fill), s.MinHeight(0),
				s.Background(pal.bg),
				s.Padding(16, 20, 18, 20), s.Gap(14),
			).
			Children(func() {
				a.renderDashboardTopologyCard(dashMemo, sceneMemo, false)

				ui.Row().
					Key("dashboard-lower-row").
					Style(s.Grow(1), s.MinHeight(220), s.Width(s.Fill), s.Align(s.Stretch), s.Gap(14)).
					Children(func() {
						a.renderDashboardAppTrafficCard(selFilterMemo)
						a.renderDashboardEwmaTableCard(dashMemo, selFilterMemo)
					})
			})
	})

	// Expanded full-workspace overlays when user unfolds stacked lanes or expands global trajectory map
	a.renderDashboardExpandedOverlay(dashMemo, sceneMemo)
	a.renderDashboardExpandedMapOverlay(dashMemo, sceneMemo)
}

func (a *app) renderDashboardExpandedOverlay(
	dashMemo *ui.Memo[dashboardPageSnapshot],
	sceneMemo *ui.Memo[dashboardMapScene],
) {
	ui.Show(a.dashboard.lanesExpanded.Get, func() {
		ui.Overlay(func() {
			ui.Box().
				Key("dash-expand-backdrop").
				Style(
					s.Position(s.Absolute), s.Top(0), s.Left(0), s.Right(0), s.Bottom(0),
					s.Background(pal.drawerBackdrop(false)),
					s.Enter(s.Opacity(0)),
					s.Exit(s.Opacity(0)),
					ui.Animate(dsDrawerTransition),
				).
				OnClick(func() { a.setDashboardLanesExpanded(false) })

			ui.Column().
				Key("dash-expand-wrap").
				Style(
					s.Position(s.Absolute), s.Top(52), s.Right(18), s.Bottom(18),
					s.Left(func() s.Length {
						if a.sig.sidebarCollapsed.Get() {
							return s.Px(74)
						}
						return s.Px(208)
					}),
					s.Justify(s.Center), s.Align(s.Stretch),
				).
				PassThrough(true).
				Children(func() {
					panel := ui.Column().
						Key("dash-expand-panel").
						Style(
							s.Width(s.Fill),
							s.Height(func() s.Length {
								n := len(dashMemo.Get().lanes)
								contentH := float32(n)*dashExpandedRowH + float32(max(0, n-1))*dashExpandedRowGap
								if contentH < 196 {
									contentH = 196
								}
								return s.Px(contentH + 64)
							}),
							s.MaxHeight(s.Percent(100)),
							s.Enter(s.Opacity(0), s.Y(-8)),
							s.Exit(s.Opacity(0), s.Y(-8)),
							ui.Animate(dsDrawerTransition),
						).
						Modal().
						OverlayShortcut(0, ui.KeyEscape, func() {
							a.setDashboardLanesExpanded(false)
						})

					panel.Children(func() {
						a.renderDashboardTopologyCard(dashMemo, sceneMemo, true)
					})
				})
		})
	})
}

func (a *app) renderDashboardTopologyCard(
	dashMemo *ui.Memo[dashboardPageSnapshot],
	sceneMemo *ui.Memo[dashboardMapScene],
	expanded bool,
) {
	key := "dash-topology-card"
	if expanded {
		key = "dash-topology-card-expanded"
	}

	showMapFn := func() bool {
		return !expanded && a.dashboard.topologyView.Get() == dashboardTopologyViewMap
	}

	hasStackMemo := ui.NewMemo(func() bool {
		return len(dashMemo.Get().lanes) > dashboardVisibleLanes
	})
	visibleLanesMemo := ui.NewMemoFunc(func() []dashboardLaneItem {
		lanes := dashMemo.Get().lanes
		if !expanded && len(lanes) > dashboardVisibleLanes {
			return lanes[:dashboardVisibleLanes]
		}
		return lanes
	}, nil)
	stackedLanesMemo := ui.NewMemoFunc(func() []dashboardLaneItem {
		lanes := dashMemo.Get().lanes
		if !expanded && len(lanes) > dashboardVisibleLanes {
			return lanes[dashboardVisibleLanes:]
		}
		return nil
	}, nil)

	cardStyle := s.Of(
		s.Width(s.Fill), s.MinWidth(0), s.Padding(14, 16, 14, 16), s.Gap(10),
		s.Radius(dsRadiusLG), s.Background(pal.card), s.BorderWidth(1),
	)
	if expanded {
		cardStyle = s.Of(cardStyle, s.Grow(1), s.Height(s.Fill), s.MinHeight(0), s.BorderColor(pal.border), s.Shadow(pal.popoverShadow()))
	} else {
		cardStyle = s.Of(cardStyle, s.Height(248), s.BorderColor(pal.cardBorder()), s.Shadow(pal.cardShadow()), s.NoShrink(true))
	}

	activePillShadow := dashActivePillShadow

	card := ui.Column().Key(key).Style(cardStyle)
	cardSize := card.Size()
	laneMetricsMemo := ui.NewMemo(func() dashboardLaneLayoutMetrics {
		return computeDashboardLaneLayoutMetrics(cardSize.Get().Width, expanded)
	})

	card.Children(func() {
		// Card Header
		ui.Row().Style(s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(8), s.NoShrink(true)).Children(func() {
			ui.Row().Style(s.Align(s.Center), s.Gap(10), s.MinWidth(0), s.Shrink(1)).Children(func() {
				if expanded {
					ui.Text(locales.DashboardTopologyTitle).
						Tooltip(locales.DashboardTopologyHint).
						Style(s.FontSize(dsFontSectionTitle), s.FontWeight(s.Semibold), s.TextColor(pal.text), s.NoWrap(true))
				} else {
					ui.Row().Key("dash-topology-view-toggle").Style(
						s.Padding(2, 2, 2, 2), s.Radius(dsRadiusSM),
						s.Background(pal.elevated), s.BorderWidth(1), s.BorderColor(pal.borderSubtle),
						s.Align(s.Center), s.Gap(2), s.NoShrink(true),
					).Children(func() {
						renderViewOpt := func(optKey, a11yLabel string, titleFn, tipFn func() string, activeFn func() bool, targetView string) {
							btn := ui.ButtonBase().
								Key(optKey).
								Label(a11yLabel).
								Style(
									s.Padding(2, 9, 2, 9), s.Radius(dsRadiusXS),
									s.Align(s.Center), s.Justify(s.Center),
									s.Background(func() s.Color {
										if activeFn() {
											return pal.card
										}
										return s.Transparent
									}),
									s.Shadow(func() s.BoxShadow {
										if activeFn() {
											return activePillShadow
										}
										return s.BoxShadow{}
									}),
									s.TextColor(func() s.Color {
										if activeFn() {
											return pal.text
										}
										return pal.textMuted
									}),
									s.Hover(s.TextColor(pal.text)),
								).
								OnClick(func() { a.setDashboardTopologyView(targetView) })
							if tipFn != nil {
								btn.Tooltip(tipFn)
							}
							btn.Children(func() {
								ui.Text(titleFn).Style(s.FontSize(dsFontCaption), s.FontWeight(s.Semibold), s.NoWrap(true))
							})
						}
						renderViewOpt(
							"dash-view-lanes", "btn-dash-view-lanes",
							locales.DashboardTopologyViewLanes,
							locales.DashboardTopologyHint,
							func() bool { return !showMapFn() },
							dashboardTopologyViewLanes,
						)
						renderViewOpt(
							"dash-view-map", "btn-dash-view-map",
							locales.DashboardTopologyViewMap,
							nil,
							showMapFn,
							dashboardTopologyViewMap,
						)
					})
				}

				ui.Box().Style(s.Width(1), s.Height(12), s.Background(pal.borderSubtle), s.NoShrink(true))
				ui.Row().Style(s.Align(s.Center), s.Gap(5), s.MinWidth(0), s.Shrink(1)).Children(func() {
					ui.Text(locales.DashboardHubDNSLabel).Style(s.FontSize(dsFontCaption), s.TextColor(pal.textDim), s.NoWrap(true))
					ui.Text(locales.DashboardHubDNSValue).Style(s.FontSize(dsFontCaption), s.FontWeight(s.Medium), s.TextColor(pal.textMuted), s.NoWrap(true))
					ui.Text("·").Style(s.FontSize(dsFontCaption), s.TextColor(pal.textDim), s.NoWrap(true))
					ui.Text(locales.DashboardHubBlockedLabel).Style(s.FontSize(dsFontCaption), s.TextColor(pal.textDim), s.NoWrap(true))
					ui.Text(func() string {
						snap := dashMemo.Get()
						blockRate := 0.0
						if snap.total24h > 0 {
							blockRate = float64(snap.blocked24h) / float64(snap.total24h) * 100.0
						}
						return fmt.Sprintf("%s (%.1f%%)", formatCompactInt(snap.blocked24h), blockRate)
					}).Style(
						s.Font("monospace"), s.FontSize(dsFontCaption), s.FontWeight(s.Semibold), s.FontFeatures("tnum"),
						s.TextColor(func() s.Color {
							if dashMemo.Get().blocked24h > 0 {
								return pal.redText
							}
							return pal.textMuted
						}),
						s.SingleLine(true), s.Ellipsis("…"),
					)
				})
			})

			ui.Row().Style(s.Align(s.Center), s.Gap(8), s.NoShrink(true)).Children(func() {
				ui.Show(func() bool {
					return a.dashboard.selectedLane.Get() != "" || a.dashboard.selectedMapKey.Get() != ""
				}, func() {
					dashboardLinkButton("btn-dash-clear-lane", locales.DashboardClearFilter).
						Key(key + "-reset").
						OnClick(func() {
							a.setDashboardSelectedLane("")
							a.setDashboardSelectedMap("", "")
						})
				})
				if expanded {
					ui.Show(hasStackMemo.Get, func() {
						dashboardLinkButton("btn-dash-toggle-expand", locales.DashboardCollapseStack).
							Key(key + "-toggle").
							OnClick(func() { a.setDashboardLanesExpanded(false) })
					})
				}
			})
		})

		// Fan-Out Body: 210px Pure Inbound Hub (with 60s Sparkline) | (Global Map OR 88px Sankey Connector + Parallel Lanes)
		ui.Row().Style(
			s.Grow(1), s.MinHeight(0), s.Width(s.Fill), s.Align(s.Stretch),
			s.Gap(func() float32 {
				if showMapFn() {
					return 12
				}
				return 0
			}),
		).Children(func() {
			a.renderDashboardInboundHub(dashMemo, expanded)

			if !expanded {
				ui.Show(showMapFn, func() {
					a.renderDashboardTrajectoryMap(sceneMemo, false)
				})
			}

			ui.Show(func() bool { return !showMapFn() }, func() {
				// Dynamic Sankey-weighted Fan-Out Bezier Connector
				type fanoutDrawData struct {
					branches []fanoutBranchVisual
					spec     fanoutLayoutSpec
				}
				fanoutMemo := ui.NewMemoFunc(func() fanoutDrawData {
					vis := dashMemo.Get().lanes
					if !expanded && len(vis) > dashboardVisibleLanes {
						vis = vis[:dashboardVisibleLanes]
					}
					stk := stackedLanesMemo.Get()
					selLane := a.dashboard.selectedLane.Get()

					var maxLaneRate float64
					for _, l := range vis {
						if r := l.DownloadBps + l.UploadBps; r > maxLaneRate {
							maxLaneRate = r
						}
					}
					var stackedRate float64
					for _, st := range stk {
						stackedRate += st.DownloadBps + st.UploadBps
					}
					if !expanded && stackedRate > maxLaneRate {
						maxLaneRate = stackedRate
					}

					branches := make([]fanoutBranchVisual, 0, len(vis)+1)
					for _, l := range vis {
						branches = append(branches, computeFanoutBranchVisual(l, maxLaneRate, selLane))
					}
					if !expanded && len(stk) > 0 {
						stackBranch := fanoutBranchVisual{
							Color:  pal.textDim,
							Dashed: true,
							Width:  1.1,
							Alpha:  0.26,
							Active: stackedRate > 0,
						}
						if stackedRate > 0 && maxLaneRate > 0 {
							ratio := float32(math.Sqrt(math.Min(1.0, stackedRate/maxLaneRate)))
							stackBranch.Width = 1.4 + ratio*1.6
							stackBranch.Alpha = 0.50 + ratio*0.30
							stackBranch.Color = pal.accent
						}
						if selLane != "" {
							stackBranch.Alpha *= 0.35
						}
						branches = append(branches, stackBranch)
					}
					spec := fanoutLayoutSpec{
						Expanded:     expanded,
						VisibleCount: len(vis),
						HasStack:     !expanded && len(stk) > 0,
						RowHeight:    dashCollapsedRowH,
						RowGap:       dashCollapsedRowGap,
						DeckTotalH:   dashDeckTotalH,
						DeckCenterY:  dashDeckBtnH * 0.5,
					}
					if expanded {
						spec.RowHeight = dashExpandedRowH
						spec.RowGap = dashExpandedRowGap
						if a.dashboard.expandedScroll != nil {
							spec.ScrollY = a.dashboard.expandedScroll.Y()
						}
					}
					return fanoutDrawData{branches: branches, spec: spec}
				}, nil)

				fanoutBox := ui.Box().
					Key(key+"-fanout").
					Style(s.Width(dashFanoutWidth), s.NoShrink(true), s.Height(s.Fill)).
					Draw(func(pt *ui.Painter, bounds ui.Rect) {
						data := fanoutMemo.Peek()
						n := len(data.branches)
						if n == 0 || bounds.W <= 0 || bounds.H <= 0 {
							return
						}
						targetOffsets := computeFanoutTargetYs(data.spec, bounds.H)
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
								b := data.branches[i]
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
								if targetY >= bounds.Y && targetY <= bounds.Y+bounds.H {
									dotR := float32(1.4)
									if b.Active {
										dotR = float32(math.Max(2.0, float64(b.Width)*0.75))
									}
									pt.FillPath(new(ui.Path).Circle(x1-1.5, targetY, dotR), strokeCol)
								}
							}
							for i := 0; i < n; i++ {
								if !data.branches[i].Active {
									drawBranch(i)
								}
							}
							for i := 0; i < n; i++ {
								if data.branches[i].Active {
									drawBranch(i)
								}
							}
							pt.FillPath(new(ui.Path).Circle(x0+1.5, midY, 2.4), pal.border)
						})
					})
				ui.Effect(func() {
					_ = fanoutMemo.Get()
					fanoutBox.Repaint()
				})

				// Right Parallel Routing Lanes Stack
				if expanded {
					ui.ScrollView().
						Key("dash-lanes-expanded-scroll").
						TrackScroll(a.dashboard.expandedScroll).
						Style(s.Grow(1), s.MinWidth(0), s.Height(s.Fill)).
						Children(func() {
							ui.Column().Style(
								s.Width(s.Fill), s.MinHeight(s.Percent(100)),
								s.Justify(s.Center), s.Gap(dashExpandedRowGap), s.Padding(0, 2, 0, 0),
							).Children(func() {
								ui.ForStore(visibleLanesMemo, func(l dashboardLaneItem) string { return l.ID }, func(laneStore *ui.Store[dashboardLaneItem]) {
									a.renderDashboardLaneRow(laneStore, true, laneMetricsMemo)
								})
							})
						})
				} else {
					ui.Column().
						Key("dash-lanes-collapsed").
						Style(s.Grow(1), s.MinWidth(0), s.Height(s.Fill), s.Justify(s.SpaceBetween), s.Gap(dashCollapsedRowGap)).
						Children(func() {
							ui.ForStore(visibleLanesMemo, func(l dashboardLaneItem) string { return l.ID }, func(laneStore *ui.Store[dashboardLaneItem]) {
								a.renderDashboardLaneRow(laneStore, false, laneMetricsMemo)
							})
							ui.Show(func() bool { return len(stackedLanesMemo.Get()) > 0 }, func() {
								a.renderDashboardStackedDeck(stackedLanesMemo, laneMetricsMemo)
							})
						})
				}
			})
		})
	})
}

func computeFanoutBranchVisual(lane dashboardLaneItem, maxRate float64, selectedLane string) fanoutBranchVisual {
	var v fanoutBranchVisual
	rate := lane.DownloadBps + lane.UploadBps
	switch {
	case lane.IsBlock:
		v = fanoutBranchVisual{
			Color:  pal.red,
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
			Color:  laneStrokeColor(lane),
			Width:  1.6 + ratio*2.2,
			Alpha:  0.64 + ratio*0.31,
			Active: true,
		}
	default:
		v = fanoutBranchVisual{
			Color:  pal.textDim,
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
			if v.Color == pal.textDim {
				v.Color = laneStrokeColor(lane)
			}
		} else {
			v.Alpha *= 0.35
		}
	}
	return v
}

func (a *app) renderDashboardInboundHub(
	dashMemo *ui.Memo[dashboardPageSnapshot],
	expanded bool,
) {
	buildHubCard := func(hubKey string, fixedH float32) {
		hubStyle := s.Of(
			s.Width(210), s.NoShrink(true),
			s.Padding(10, 12, 10, 12), s.Radius(dsRadiusMD),
			s.Background(pal.surface), s.BorderWidth(1), s.BorderColor(pal.borderSubtle),
			s.Justify(s.SpaceBetween), s.Gap(8),
		)
		if fixedH > 0 {
			hubStyle = s.Of(hubStyle, s.Height(fixedH))
		} else {
			hubStyle = s.Of(hubStyle, s.Height(s.Fill))
		}

		ui.Column().Key(hubKey).Style(hubStyle).Children(func() {
			allowLAN := func() bool {
				if a.settingsUI != nil && a.settingsUI.gatewayAllowLAN != nil {
					return a.settingsUI.gatewayAllowLAN.Get()
				}
				return false
			}

			// Mode & interface
			ui.Column().Style(s.Gap(2), s.NoShrink(true)).Children(func() {
				ui.Row().Style(s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(6)).Children(func() {
					ui.Row().Style(s.Align(s.Center), s.Gap(6), s.MinWidth(0), s.Shrink(1)).Children(func() {
						statusDot(func() s.Color {
							_ = a.sig.gatewayStatusRev.Get()
							if a.getGateway() != nil {
								return pal.green
							}
							if a.isGatewayStarting() {
								return pal.amber
							}
							return pal.textDim.Alpha(0.5)
						})
						ui.Text(func() string {
							cat := locales.Current()
							switch a.sig.trafficMode.Get() {
							case "tun":
								return cat.DashboardHubModeTun()
							case "sysproxy":
								return cat.DashboardHubModeSysproxy()
							default:
								return cat.DashboardHubModePort()
							}
						}).Style(s.FontSize(dsFontSectionTitle), s.FontWeight(s.Bold), s.TextColor(pal.text), s.SingleLine(true), s.Ellipsis("…"))
					})
					ui.Show(allowLAN, func() {
						ui.Row().Style(
							s.Align(s.Center), s.NoShrink(true),
							s.Padding(1, 5, 1, 5), s.Radius(dsRadiusXS),
							s.Background(pal.accentBg),
						).Children(func() {
							ui.Text(locales.GatewayLANBadge).Style(
								s.FontSize(dsFontMicro), s.FontWeight(s.Semibold),
								s.TextColor(pal.accentText), s.NoWrap(true),
							)
						})
					})
				})
				ui.Text(func() string {
					_ = a.sig.gatewayStatusRev.Get()
					port := 0
					if a.settingsUI != nil && a.settingsUI.gatewayPort != nil {
						port = a.settingsUI.gatewayPort.Get()
					}
					return a.dashboardGatewaySubtitle(a.sig.trafficMode.Get(), port, allowLAN())
				}).Style(s.Font("monospace"), s.FontSize(dsFontMicro), s.TextColor(pal.textDim), s.SingleLine(true), s.Ellipsis("…"))
			})

			// Live throughput readout
			ui.Row().Style(s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(6), s.NoShrink(true)).Children(func() {
				ui.Text(func() string { return "↓ " + formatRateCompact(dashMemo.Get().speedSnap.CurrentDownloadBps) }).Style(
					s.Font("monospace"), s.FontSize(dsFontBody), s.FontWeight(s.Bold), s.FontFeatures("tnum"),
					s.TextColor(func() s.Color {
						if dashMemo.Get().speedSnap.CurrentDownloadBps <= 0 {
							return pal.textDim.Alpha(0.65)
						}
						return pal.accentText
					}),
					s.NoWrap(true),
				)
				ui.Text(func() string { return "↑ " + formatRateCompact(dashMemo.Get().speedSnap.CurrentUploadBps) }).Style(
					s.Font("monospace"), s.FontSize(dsFontBody), s.FontWeight(s.Bold), s.FontFeatures("tnum"),
					s.TextColor(func() s.Color {
						if dashMemo.Get().speedSnap.CurrentUploadBps <= 0 {
							return pal.textDim.Alpha(0.65)
						}
						return pal.greenText
					}),
					s.NoWrap(true),
				)
			})

			// Integrated 60s Smooth Area Sparkline
			ui.Column().Style(
				s.Grow(1), s.Width(s.Fill), s.MinHeight(58),
				s.Padding(6, 8, 5, 8), s.Radius(dsRadiusSM),
				s.Background(pal.card), s.BorderWidth(1), s.BorderColor(pal.borderSubtle.Alpha(0.75)), s.Gap(4),
			).Children(func() {
				sparkBox := ui.Box().
					Key(hubKey+"-sparkline").
					Style(s.Grow(1), s.Width(s.Fill), s.MinHeight(36)).
					Draw(func(pt *ui.Painter, bounds ui.Rect) {
						samples := dashMemo.Peek().speedSnap.Samples
						drawSpeedSparkline(pt, bounds, samples, pal.accent, pal.green, pal.borderSubtle)
					})
				ui.Effect(func() {
					_ = dashMemo.Get()
					sparkBox.Repaint()
				})

				ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(6), s.NoShrink(true)).Children(func() {
					ui.Row().Style(s.Align(s.Center), s.Gap(8), s.NoShrink(true)).Children(func() {
						ui.Row().Style(s.Align(s.Center), s.Gap(3)).Children(func() {
							ui.Box().Style(s.Size(5, 5), s.Radius(dsRadiusPill), s.Background(pal.accent))
							ui.Text(locales.DashboardSpeedDownload).Style(s.FontSize(9.5), s.TextColor(pal.textDim), s.NoWrap(true))
						})
						ui.Row().Style(s.Align(s.Center), s.Gap(3)).Children(func() {
							ui.Box().Style(s.Size(5, 5), s.Radius(dsRadiusPill), s.Background(pal.green))
							ui.Text(locales.DashboardSpeedUpload).Style(s.FontSize(9.5), s.TextColor(pal.textDim), s.NoWrap(true))
						})
					})
					ui.Text(func() string {
						sp := dashMemo.Get().speedSnap
						peak := math.Max(sp.PeakDownloadBps, sp.PeakUploadBps)
						if peak > 0 {
							return locales.DashboardSpeedPeak(formatRateCompact(peak))
						}
						return "60s"
					}).Style(s.Font("monospace"), s.FontSize(9.5), s.FontFeatures("tnum"), s.TextColor(pal.textDim), s.SingleLine(true), s.Ellipsis("…"))
				})
			})
		})
	}

	if expanded {
		ui.Column().Key("dash-inbound-hub-exp-wrap").Style(
			s.Width(210), s.NoShrink(true), s.Height(s.Fill), s.Justify(s.Center),
		).Children(func() {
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

func (a *app) renderDashboardLaneRow(
	laneMemo *ui.Store[dashboardLaneItem],
	expanded bool,
	laneMetricsMemo *ui.Memo[dashboardLaneLayoutMetrics],
) {
	laneID := laneMemo.Peek().ID

	isSelFn := func() bool { return a.dashboard.selectedLane.Get() == laneID }
	textAlphaFn := func() float32 {
		sel := a.dashboard.selectedLane.Get()
		if sel != "" && sel != laneID {
			return 0.45
		}
		return 1.0
	}

	rowH := dashCollapsedRowH
	keyPrefix := "dash-lane-"
	if expanded {
		rowH = dashExpandedRowH
		keyPrefix = "dash-lane-exp-"
	}

	ui.ButtonBase().
		Key(keyPrefix+laneID).
		Label("dash-lane-"+laneID).
		Style(
			styleDashLaneRowBase,
			s.Height(rowH),
			s.When(isSelFn, styleDashLaneRowSelected),
		).
		OnClick(func() {
			if a.dashboard.selectedLane.Peek() == laneID {
				a.setDashboardSelectedLane("")
			} else {
				a.setDashboardSelectedLane(laneID)
			}
			if expanded {
				a.setDashboardLanesExpanded(false)
			}
		}).
		Children(func() {
			ui.Row().Style(
				s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Center),
				s.Gap(func() float32 { return laneMetricsMemo.Get().rowGap }),
			).Children(func() {
				// Col 1: Status dot + Rule Name
				ui.Row().Style(
					s.Width(func() s.Length { return s.Px(laneMetricsMemo.Get().nameColW) }),
					s.NoShrink(true), s.Align(s.Center), s.Gap(6),
				).Children(func() {
					statusDot(func() s.Color { return laneStatusDotColor(laneMemo.Get()).Alpha(textAlphaFn()) })
					ui.Text(func() string { return laneMemo.Get().Name }).Style(
						s.FontSize(dsFontBody), s.FontWeight(s.Semibold),
						s.TextColor(func() s.Color { return pal.text.Alpha(textAlphaFn()) }),
						s.SingleLine(true), s.Ellipsis("…"), s.Shrink(1), s.MinWidth(0),
					)
				})

				// Col 2: 16x11 SVG Flag + Primary Node + WARP Badge + EWMA (flex grow)
				ui.Row().Style(s.Grow(1), s.Shrink(1), s.MinWidth(0), s.Align(s.Center), s.Gap(6)).Children(func() {
					ui.DynamicOn(func() string { return laneMemo.Get().RegionCode }, func(code string) {
						renderDashboardRegionBadge(code)
					})
					ui.Row().Style(s.Grow(1), s.MinWidth(0), s.Align(s.Center), s.Gap(5)).Children(func() {
						ui.Text(func() string { return laneMemo.Get().PrimaryNode }).Style(
							s.Font("monospace"), s.FontSize(dsFontCaption), s.FontWeight(s.Semibold),
							s.TextColor(func() s.Color { return pal.text.Alpha(textAlphaFn()) }),
							s.SingleLine(true), s.Ellipsis("…"), s.Shrink(1), s.MinWidth(0),
						)
						ui.Show(func() bool { return laneMemo.Get().PrimaryWarpBadge != "" }, func() {
							renderDashboardWarpBadge(func() string { return laneMemo.Get().PrimaryWarpBadge }, textAlphaFn)
						})
						ui.Show(func() bool { return laneMemo.Get().IsBlock }, func() {
							ui.Text(func() string { return "· " + locales.DashboardLaneDualBlock() }).Style(
								s.FontSize(dsFontMicro),
								s.TextColor(func() s.Color { return pal.textDim.Alpha(textAlphaFn()) }),
								s.NoWrap(true), s.NoShrink(true),
							)
						})
						ui.Show(func() bool {
							cur := laneMemo.Get()
							return !cur.IsBlock && cur.EWMAMs > 0
						}, func() {
							ui.Text(func() string { return fmt.Sprintf("· %d ms", laneMemo.Get().EWMAMs) }).Style(
								s.Font("monospace"), s.FontSize(dsFontCaption), s.FontFeatures("tnum"),
								s.TextColor(func() s.Color { return dashboardLatencyColor(laneMemo.Get().EWMAMs).Alpha(textAlphaFn()) }),
								s.NoWrap(true), s.NoShrink(true),
							)
						})
					})
				})

				// Col 3: Live download + upload speed, or block hits (164px; hidden on narrow windows)
				ui.Show(func() bool { return laneMetricsMemo.Get().showSpeed }, func() {
					ui.Row().
						Key(keyPrefix+"speed-"+laneID).
						Label(keyPrefix+"speed-"+laneID).
						Style(s.Width(164), s.NoShrink(true), s.Justify(s.End), s.Align(s.Center), s.Gap(8)).
						Children(func() {
							ui.Show(func() bool { return laneMemo.Get().IsBlock }, func() {
								ui.Text(func() string {
									return locales.DashboardLaneBlockedCount(formatCompactInt(laneMemo.Get().BlockedHits))
								}).Style(
									s.Font("monospace"), s.FontSize(dsFontCaption), s.FontWeight(s.Semibold), s.FontFeatures("tnum"),
									s.TextColor(func() s.Color {
										alpha := textAlphaFn()
										if laneMemo.Get().BlockedHits > 0 {
											return pal.redText.Alpha(alpha)
										}
										return pal.textDim.Alpha(0.5 * alpha)
									}),
									s.NoWrap(true),
								)
							})
							ui.Show(func() bool {
								cur := laneMemo.Get()
								return !cur.IsBlock && cur.DownloadBps <= 0 && cur.UploadBps <= 0
							}, func() {
								ui.Text("—").Style(
									s.Font("monospace"), s.FontSize(dsFontCaption),
									s.TextColor(func() s.Color { return pal.textDim.Alpha(0.45 * textAlphaFn()) }),
									s.NoWrap(true),
								)
							})
							ui.Show(func() bool {
								cur := laneMemo.Get()
								return !cur.IsBlock && (cur.DownloadBps > 0 || cur.UploadBps > 0)
							}, func() {
								ui.Text(func() string { return "↓ " + formatRateCompact(laneMemo.Get().DownloadBps) }).Style(
									s.Font("monospace"), s.FontSize(dsFontCaption), s.FontWeight(s.Semibold), s.FontFeatures("tnum"),
									s.TextColor(func() s.Color {
										alpha := textAlphaFn()
										if laneMemo.Get().DownloadBps > 0 {
											return pal.accentText.Alpha(alpha)
										}
										return pal.textDim.Alpha(0.45 * alpha)
									}),
									s.NoWrap(true),
								)
								ui.Text(func() string { return "↑ " + formatRateCompact(laneMemo.Get().UploadBps) }).Style(
									s.Font("monospace"), s.FontSize(dsFontCaption), s.FontWeight(s.Semibold), s.FontFeatures("tnum"),
									s.TextColor(func() s.Color {
										alpha := textAlphaFn()
										if laneMemo.Get().UploadBps > 0 {
											return pal.greenText.Alpha(alpha)
										}
										return pal.textDim.Alpha(0.45 * alpha)
									}),
									s.NoWrap(true),
								)
							})
						})
				})

				// Col 4: Today's download / upload traffic, or block rate (146px; hidden on narrow windows)
				ui.Show(func() bool { return laneMetricsMemo.Get().showTraffic }, func() {
					ui.Row().
						Key(keyPrefix+"traffic-"+laneID).
						Label(keyPrefix+"traffic-"+laneID).
						Style(s.Width(146), s.NoShrink(true), s.Justify(s.End), s.Align(s.Center), s.Gap(3)).
						Children(func() {
							ui.Show(func() bool { return laneMemo.Get().IsBlock }, func() {
								ui.Text(func() string {
									return locales.DashboardLaneBlockedRate(fmt.Sprintf("%.1f", laneMemo.Get().BlockedRatePct))
								}).Style(
									s.Font("monospace"), s.FontSize(dsFontCaption), s.FontFeatures("tnum"),
									s.TextColor(func() s.Color { return pal.textMuted.Alpha(textAlphaFn()) }),
									s.NoWrap(true),
								)
							})
							ui.Show(func() bool { return !laneMemo.Get().IsBlock }, func() {
								ui.Text(func() string { return formatBytesCompact(laneMemo.Get().TodayDownload) }).Style(
									s.Font("monospace"), s.FontSize(dsFontCaption), s.FontFeatures("tnum"),
									s.TextColor(func() s.Color { return pal.textMuted.Alpha(textAlphaFn()) }),
									s.NoWrap(true),
								)
								ui.Text("/").Style(
									s.Font("monospace"), s.FontSize(dsFontMicro),
									s.TextColor(func() s.Color { return pal.textDim.Alpha(textAlphaFn()) }),
									s.NoWrap(true),
								)
								ui.Text(func() string { return formatBytesCompact(laneMemo.Get().TodayUpload) }).Style(
									s.Font("monospace"), s.FontSize(dsFontCaption), s.FontFeatures("tnum"),
									s.TextColor(func() s.Color { return pal.textMuted.Alpha(textAlphaFn()) }),
									s.NoWrap(true),
								)
							})
						})
				})
			})
		})
}

func (a *app) renderDashboardStackedDeck(
	stackedMemo *ui.Memo[[]dashboardLaneItem],
	laneMetricsMemo *ui.Memo[dashboardLaneLayoutMetrics],
) {
	type stackSummary struct {
		count        int
		previewNames string
		sumDLRate    float64
		sumULRate    float64
		sumDLBytes   uint64
		sumULBytes   uint64
	}
	sumMemo := ui.NewMemo(func() stackSummary {
		stacked := stackedMemo.Get()
		var out stackSummary
		out.count = len(stacked)
		names := make([]string, 0, len(stacked))
		for _, item := range stacked {
			out.sumDLRate += item.DownloadBps
			out.sumULRate += item.UploadBps
			out.sumDLBytes += item.TodayDownload
			out.sumULBytes += item.TodayUpload
			names = append(names, item.Name)
		}
		out.previewNames = strings.Join(names, " · ")
		return out
	})

	ui.Column().Key("dash-stacked-wrap").Style(s.Width(s.Fill), s.Align(s.Center), s.NoShrink(true)).Children(func() {
		ui.ButtonBase().
			Key("btn-dash-unstack").
			Label("btn-dash-unstack").
			Style(
				s.Width(s.Fill), s.MinWidth(0), s.Overflow(s.Clip), s.Height(dashDeckBtnH), s.PaddingX(10), s.Radius(dsRadiusSM),
				s.Background(pal.card), s.BorderWidth(1), s.BorderColor(pal.border),
				s.Hover(s.Background(pal.cardHover), s.BorderColor(pal.accent)),
				s.Pressed(s.Background(pal.elevated)),
			).
			OnClick(func() {
				if a.dashboard.expandedScroll != nil {
					a.dashboard.expandedScroll.ScrollTo(0, 0)
				}
				a.setDashboardLanesExpanded(true)
			}).
			Children(func() {
				ui.Row().Style(
					s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Center),
					s.Gap(func() float32 { return laneMetricsMemo.Get().rowGap }),
				).Children(func() {
					ui.Row().Style(
						s.Align(s.Center), s.Gap(6),
						s.Dynamic(func() s.Attr {
							m := laneMetricsMemo.Get()
							if !m.showPreview {
								return s.Of(s.Width(s.Auto), s.Grow(1), s.Shrink(1), s.MinWidth(0))
							}
							return s.Of(s.Width(m.nameColW), s.Grow(0), s.NoShrink(true))
						}),
					).Children(func() {
						hollowStatusDot(pal.textDim)
						ui.Text(func() string {
							return locales.DashboardStackedLabel(sumMemo.Get().count)
						}).Style(s.FontSize(dsFontBody), s.FontWeight(s.Semibold), s.TextColor(pal.text), s.SingleLine(true), s.Ellipsis("…"), s.Shrink(1), s.MinWidth(0))
					})
					ui.Show(func() bool { return laneMetricsMemo.Get().showPreview }, func() {
						ui.Text(func() string { return sumMemo.Get().previewNames }).
							Style(s.FontSize(dsFontMicro), s.TextColor(pal.textDim), s.SingleLine(true), s.Ellipsis("…"), s.Grow(1), s.MinWidth(0))
					})
					ui.Show(func() bool { return laneMetricsMemo.Get().showSpeed }, func() {
						ui.Row().
							Key("dash-stacked-speed").
							Label("dash-stacked-speed").
							Style(s.NoShrink(true), s.Justify(s.End), s.Align(s.Center), s.Gap(8)).
							Children(func() {
								ui.Show(func() bool {
									st := sumMemo.Get()
									return st.sumDLRate <= 0 && st.sumULRate <= 0
								}, func() {
									ui.Text("—").Style(s.Font("monospace"), s.FontSize(dsFontCaption), s.TextColor(pal.textDim.Alpha(0.45)), s.NoWrap(true))
								})
								ui.Show(func() bool {
									st := sumMemo.Get()
									return st.sumDLRate > 0 || st.sumULRate > 0
								}, func() {
									ui.Text(func() string { return "↓ " + formatRateCompact(sumMemo.Get().sumDLRate) }).Style(
										s.Font("monospace"), s.FontSize(dsFontCaption), s.FontWeight(s.Semibold), s.FontFeatures("tnum"),
										s.TextColor(func() s.Color {
											if sumMemo.Get().sumDLRate > 0 {
												return pal.accentText
											}
											return pal.textDim.Alpha(0.45)
										}),
										s.NoWrap(true),
									)
									ui.Text(func() string { return "↑ " + formatRateCompact(sumMemo.Get().sumULRate) }).Style(
										s.Font("monospace"), s.FontSize(dsFontCaption), s.FontWeight(s.Semibold), s.FontFeatures("tnum"),
										s.TextColor(func() s.Color {
											if sumMemo.Get().sumULRate > 0 {
												return pal.greenText
											}
											return pal.textDim.Alpha(0.45)
										}),
										s.NoWrap(true),
									)
								})
							})
					})
					ui.Show(func() bool { return laneMetricsMemo.Get().showTraffic }, func() {
						ui.Row().
							Key("dash-stacked-traffic").
							Label("dash-stacked-traffic").
							Style(s.NoShrink(true), s.Justify(s.End), s.Align(s.Center), s.Gap(3)).
							Children(func() {
								ui.Text(func() string { return formatBytesCompact(sumMemo.Get().sumDLBytes) }).Style(
									s.Font("monospace"), s.FontSize(dsFontCaption), s.FontFeatures("tnum"), s.TextColor(pal.textMuted), s.NoWrap(true),
								)
								ui.Text("/").Style(s.Font("monospace"), s.FontSize(dsFontMicro), s.TextColor(pal.textDim), s.NoWrap(true))
								ui.Text(func() string { return formatBytesCompact(sumMemo.Get().sumULBytes) }).Style(
									s.Font("monospace"), s.FontSize(dsFontCaption), s.FontFeatures("tnum"), s.TextColor(pal.textMuted), s.NoWrap(true),
								)
							})
					})
					ui.Text(locales.DashboardUnstackAction).
						Style(s.FontSize(dsFontCaption), s.FontWeight(s.Semibold), s.TextColor(pal.accentText), s.NoWrap(true), s.NoShrink(true))
				})
			})

		// Subtle layered deck edges peeking underneath ("叠起方式")
		ui.Box().Style(
			s.Width(s.Percent(97)), s.Height(3),
			s.Background(pal.surface),
			s.BorderWidth(0, 1, 1, 1), s.BorderColor(pal.borderSubtle),
			s.Radius(2),
		)
		ui.Box().Style(
			s.Width(s.Percent(94)), s.Height(3),
			s.Background(pal.elevated),
			s.BorderWidth(0, 1, 1, 1), s.BorderColor(pal.borderSubtle),
			s.Radius(2),
		)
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

func drawSpeedSparkline(pt *ui.Painter, bounds ui.Rect, samples []telemetry.SpeedSample, dlCol, ulCol, baseCol s.Color) {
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
	for _, sample := range samples {
		if sample.DownloadBps > peak {
			peak = sample.DownloadBps
		}
		if sample.UploadBps > peak {
			peak = sample.UploadBps
		}
	}
	maxY := math.Max(peak*1.14, 64*1024)

	dlPts := make([][2]float32, n)
	ulPts := make([][2]float32, n)
	for i, sample := range samples {
		x := x0 + (float32(i)/float32(n-1))*plotW
		dlY := y0 + plotH - float32(math.Min(1.0, sample.DownloadBps/maxY))*plotH
		ulY := y0 + plotH - float32(math.Min(1.0, sample.UploadBps/maxY))*plotH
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

func (a *app) renderDashboardFailureDrawer() {
	ui.Show(a.dashboard.failureDrawerOpen.Get, func() {
		ui.Overlay(func() {
			failMemo := ui.NewMemoFunc(func() []telemetry.AggregatedFailure {
				_ = a.insights.rev.Get()
				_ = a.sig.telemetryRev.Get()
				if a.failureMonitor != nil {
					return a.failureMonitor.ListUnresolved()
				}
				return nil
			}, nil)

			dsDrawerShell(dsDrawerSpec{
				BackdropKey: "dash-failure-drawer-backdrop",
				PanelKey:    "dash-failure-drawer-panel",
				Modal:       true,
				OnDismiss:   func() { a.setDashboardFailureDrawerOpen(false) },
			}, func() {
				dsDrawerHeader(func() {
					ui.Row().Style(s.Align(s.Center), s.Gap(8), s.MinWidth(0)).Children(func() {
						ui.Text(locales.DashboardFailureTitle).
							Style(s.FontSize(dsFontDrawerTitle), s.FontWeight(s.Bold), s.TextColor(pal.text), s.NoWrap(true))
						ui.Show(func() bool { return len(failMemo.Get()) > 0 }, func() {
							tagPill(func() string { return locales.DashboardFailureUnresolved(len(failMemo.Get())) }, pal.redText, pal.redBg)
						})
						ui.Show(func() bool { return len(failMemo.Get()) == 0 }, func() {
							tagPill(locales.DashboardFailureAllClear, pal.greenText, pal.greenBg)
						})
					})
				}, func() {
					quietRowIconButton(iconClose, locales.NodeDrawerClose, false, false).
						Key("btn-dash-fm-close").
						Tooltip(locales.NodeDrawerClose).
						OnClick(func() { a.setDashboardFailureDrawerOpen(false) })
				})

				dsDrawerBody("dash-failure-drawer-scroll", a.dashboard.failureScroll, func() {
					ui.Show(func() bool { return len(failMemo.Get()) == 0 }, func() {
						ui.Column().Style(s.Grow(1), s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Center), s.Justify(s.Center), s.Padding(40, 16, 40, 16)).Children(func() {
							ui.Text(locales.DashboardFailureEmpty).Style(s.FontSize(dsFontBody), s.TextColor(pal.textDim))
						})
					})

					ui.Show(func() bool { return len(failMemo.Get()) > 0 }, func() {
						ui.ForStore(failMemo, func(it telemetry.AggregatedFailure) string { return it.Target + "|" + it.OriginalAction }, func(itemMemo *ui.Store[telemetry.AggregatedFailure]) {
							first := itemMemo.Peek()
							target := first.Target
							rowKey := first.Target + "|" + first.OriginalAction

							ui.Row().Key("dash-fm-"+rowKey).Style(
								s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(10),
								s.Padding(10, 12, 10, 12), s.Radius(dsRadiusMD),
								s.Background(pal.card), s.BorderWidth(1), s.BorderColor(pal.cardBorder()),
							).Children(func() {
								ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(3)).Children(func() {
									ui.Text(func() string {
										cur := itemMemo.Get()
										if cur.Port > 0 {
											return fmt.Sprintf("%s:%d", cur.Target, cur.Port)
										}
										return cur.Target
									}).Style(s.Font("monospace"), s.FontSize(dsFontBody), s.FontWeight(s.Semibold), s.TextColor(pal.text), s.SingleLine(true), s.Ellipsis("…"))

									ui.Text(func() string {
										cur := itemMemo.Get()
										cat := locales.Current()
										catLabel := cat.DashboardFailureCatProxy()
										switch cur.Category {
										case telemetry.FailureDirect:
											catLabel = cat.DashboardFailureCatDirect()
										case telemetry.FailureDNS:
											catLabel = cat.DashboardFailureCatDNS()
										}
										origRule := strings.TrimSpace(cur.OriginalRule)
										if origRule == "" {
											origRule = cat.DashboardLaneFallback()
										}
										return cat.DashboardFailureSub(catLabel, cur.FailCount, origRule)
									}).Style(s.FontSize(dsFontMicro), s.TextColor(pal.textMuted), s.SingleLine(true), s.Ellipsis("…"))

									ui.Show(func() bool { return itemMemo.Get().LastError != "" }, func() {
										ui.Text(func() string { return itemMemo.Get().LastError }).
											Style(s.Font("monospace"), s.FontSize(dsFontMicro), s.TextColor(pal.textDim), s.SingleLine(true), s.Ellipsis("…"))
									})
								})

								ui.Row().Style(s.Align(s.Center), s.Gap(4), s.NoShrink(true)).Children(func() {
									compactStripButton("btn-dash-fm-fix-"+target, func() string {
										cat := locales.Current()
										if itemMemo.Get().RecommendedAction == "DIRECT" {
											return cat.DashboardFailureSuggestDirect()
										}
										return cat.DashboardFailureSuggestProxy()
									}, pal.accentText).
										Key("btn-dash-fm-fix-" + rowKey).
										OnClick(func() {
											cur := itemMemo.Peek()
											a.setDashboardFailureDrawerOpen(false)
											a.openCreateRuleDialogWithTarget(cur.Target, cur.RecommendedAction)
										})

									ui.ButtonBase().
										Key("btn-dash-fm-dismiss-"+rowKey).
										Label("btn-dash-fm-dismiss-"+target).
										Style(
											s.Padding(4, 8, 4, 8), s.Radius(dsRadiusSM),
											s.Background(s.Transparent), s.Align(s.Center), s.Justify(s.Center),
											s.Hover(s.Background(pal.cardHover)),
											s.Pressed(s.Background(pal.elevated)),
										).
										OnClick(func() {
											cur := itemMemo.Peek()
											if a.failureMonitor != nil {
												a.failureMonitor.ResolveItem(cur.Target, cur.OriginalAction)
											}
										}).
										Children(func() {
											ui.Text(locales.DashboardFailureDismiss).
												Style(s.FontSize(dsFontCaption), s.FontWeight(s.Medium), s.TextColor(pal.textMuted), s.NoWrap(true))
										})
								})
							})
						})
					})
				})

				dsDrawerFooter(func() {
					ui.Show(func() bool { return len(failMemo.Get()) > 0 }, func() {
						ui.ButtonBase().
							Key("btn-dash-fm-dismiss-all").
							Label("btn-dash-fm-dismiss-all").
							Style(
								s.Height(dsHeightRowAction), s.Padding(0, 10, 0, 10), s.Radius(dsRadiusSM),
								s.Background(s.Transparent), s.Align(s.Center), s.Justify(s.Center),
								s.Hover(s.Background(pal.cardHover)),
								s.Pressed(s.Background(pal.elevated)),
							).
							OnClick(func() {
								if a.failureMonitor != nil {
									a.failureMonitor.ResolveAll()
								}
								a.setDashboardFailureDrawerOpen(false)
							}).
							Children(func() {
								ui.Text(locales.DashboardFailureDismissAll).
									Style(s.FontSize(dsFontCaption), s.FontWeight(s.Medium), s.TextColor(pal.textMuted), s.NoWrap(true))
							})
					})
				}, func() {
					dashboardLinkButton("btn-dash-fm-open-insights", locales.DashboardFailureOpenInsights).
						Key("btn-dash-fm-open-insights").
						OnClick(func() {
							a.setDashboardFailureDrawerOpen(false)
							a.setInsightsSubTab(0)
							a.setActiveTab(TabInsights)
						})
				})
			})
		})
	})
}

const (
	dashboardMaxAppRows         = 10
	dashTableRowH       float32 = 46
)

func (a *app) renderDashboardAppTrafficCard(selFilterMemo *ui.Memo[*dashboardSelectionFilter]) {
	type appsCardSnap struct {
		totalBytes uint64
		apps       []telemetry.AppTrafficItem
		maxTot     uint64
		lastApp    string
	}
	appsSnapMemo := ui.NewMemoFunc(func() appsCardSnap {
		_ = a.sig.telemetryRev.Get()
		var summary telemetry.AppTrafficSummary
		if a.traffic != nil {
			summary = a.traffic.AppHistory(1)
		}
		disp := summary.Apps
		if len(disp) > dashboardMaxAppRows {
			disp = disp[:dashboardMaxAppRows]
		}
		var maxTot uint64 = 1
		var lastApp string
		for _, it := range disp {
			if tot := it.Download + it.Upload; tot > maxTot {
				maxTot = tot
			}
			lastApp = it.AppName
		}
		return appsCardSnap{
			totalBytes: summary.TotalDownload + summary.TotalUpload,
			apps:       disp,
			maxTot:     maxTot,
			lastApp:    lastApp,
		}
	}, nil)
	appsListMemo := ui.NewMemoFunc(func() []telemetry.AppTrafficItem {
		return appsSnapMemo.Get().apps
	}, nil)

	card := ui.Column().
		Key("dash-apps-card").
		Style(
			s.Grow(108), s.Basis(0), s.MinWidth(0), s.Height(s.Fill),
			s.Padding(14, 16, 14, 16), s.Radius(dsRadiusLG),
			s.Background(pal.card), s.BorderWidth(1), s.BorderColor(pal.cardBorder()), s.Shadow(pal.cardShadow()),
			s.Gap(8),
		)
	cardSize := card.Size()

	type appsLayoutMetrics struct {
		showShare   bool
		showLane    bool
		laneColW    float32
		trafficColW float32
		rowGap      float32
	}
	metricsMemo := ui.NewMemo(func() appsLayoutMetrics {
		cardW := cardSize.Get().Width
		if cardW <= 0 {
			cardW = 320
		}
		innerRowW := cardW - 44
		m := appsLayoutMetrics{
			showShare:   innerRowW >= 355,
			showLane:    innerRowW >= 255,
			laneColW:    66,
			trafficColW: 106,
			rowGap:      6,
		}
		if innerRowW >= 355 {
			m.laneColW = 78
			m.trafficColW = 124
			m.rowGap = 8
		}
		return m
	})

	card.Children(func() {
		// Header + Full Stats Link
		ui.Row().Style(s.Height(22), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(8), s.NoShrink(true)).Children(func() {
			ui.Row().Style(s.Align(s.Center), s.Gap(8), s.MinWidth(0), s.Shrink(1)).Children(func() {
				ui.Text(locales.DashboardAppsTitle).
					Style(s.FontSize(dsFontSectionTitle), s.FontWeight(s.Semibold), s.TextColor(pal.text), s.NoWrap(true))
				ui.Text(func() string {
					cat := locales.Current()
					rangeLabel := cat.DashboardAppsRangeToday()
					if sf := selFilterMemo.Get(); sf != nil {
						return cat.DashboardAppsFocus(sf.Label, rangeLabel)
					}
					return fmt.Sprintf("%s %s", rangeLabel, formatBytesCompact(appsSnapMemo.Get().totalBytes))
				}).Style(s.FontSize(dsFontCaption), s.FontFeatures("tnum"), s.TextColor(pal.textDim), s.SingleLine(true), s.Ellipsis("…"))
			})
			dashboardLinkButton("btn-dash-full-traffic-stats", locales.DashboardAppsFullStats).
				Key("btn-dash-full-traffic-stats").
				OnClick(func() {
					a.setInsightsSubTab(1)
					a.insights.trafficRange.Set(0)
					a.insights.trafficDim.Set(0)
					if a.insights.trafficScroll != nil {
						a.insights.trafficScroll.ScrollTo(0, 0)
					}
					a.setActiveTab(TabInsights)
				})
		})

		// Table Header
		ui.Row().Key("dash-apps-thead").Label("dash-apps-thead").Style(
			s.Width(s.Fill), s.Height(22), s.Padding(0, 6, 6, 6),
			s.Gap(func() float32 { return metricsMemo.Get().rowGap }),
			s.Align(s.Center),
			s.BorderWidth(0, 0, 1, 0), s.BorderColor(pal.borderSubtle), s.NoShrink(true),
		).Children(func() {
			ui.Text(locales.DashboardAppsColApp).
				Style(s.FontSize(dsFontMicro), s.FontWeight(s.Medium), s.TextColor(pal.textDim), s.Grow(1), s.MinWidth(104), s.SingleLine(true), s.Ellipsis("…"))
			ui.Show(func() bool { return metricsMemo.Get().showLane }, func() {
				ui.Text(locales.DashboardAppsColLane).Style(
					s.FontSize(dsFontMicro), s.FontWeight(s.Medium), s.TextColor(pal.textDim),
					s.Width(func() s.Length { return s.Px(metricsMemo.Get().laneColW) }),
					s.SingleLine(true), s.Ellipsis("…"), s.NoShrink(true),
				)
			})
			ui.Show(func() bool { return metricsMemo.Get().showShare }, func() {
				ui.Text(locales.DashboardAppsColShare).
					Style(s.FontSize(dsFontMicro), s.FontWeight(s.Medium), s.TextColor(pal.textDim), s.Width(56), s.NoWrap(true), s.NoShrink(true))
			})
			ui.Text(locales.DashboardAppsColTraffic).Style(
				s.FontSize(dsFontMicro), s.FontWeight(s.Medium), s.TextColor(pal.textDim),
				s.Width(func() s.Length { return s.Px(metricsMemo.Get().trafficColW) }),
				s.TextAlign(s.End), s.NoWrap(true), s.NoShrink(true),
			)
		})

		ui.Show(func() bool { return len(appsListMemo.Get()) == 0 }, func() {
			ui.Column().Style(s.Grow(1), s.Width(s.Fill), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
				ui.Text(locales.DashboardAppsEmpty).Style(s.FontSize(dsFontCaption), s.TextColor(pal.textDim))
			})
		})

		ui.Show(func() bool { return len(appsListMemo.Get()) > 0 }, func() {
			ui.ScrollView().
				Key("dash-apps-scroll").
				TrackScroll(a.dashboard.appsScroll).
				Style(s.Grow(1), s.Width(s.Fill), s.Height(s.Fill), s.MinHeight(0)).
				Children(func() {
					ui.Column().Style(s.Width(s.Fill)).Children(func() {
						ui.ForStore(appsListMemo, func(it telemetry.AppTrafficItem) string { return it.AppName }, func(itemMemo *ui.Store[telemetry.AppTrafficItem]) {
							rawName := itemMemo.Peek().AppName

							matchMemo := ui.NewMemo(func() bool {
								sf := selFilterMemo.Get()
								if sf == nil {
									return false
								}
								cur := itemMemo.Get()
								if sf.matchesLane(cur.PrimaryLaneID) {
									return true
								}
								for lid, bytes := range cur.ByLane {
									if bytes > 0 && sf.matchesLane(lid) {
										return true
									}
								}
								return false
							})
							alphaFn := func() float32 {
								if selFilterMemo.Get() != nil && !matchMemo.Get() {
									return 0.4
								}
								return 1.0
							}
							dispNameFn := func() string { return a.dashboardAppDisplayName(rawName) }

							ui.Row().
								Key("dash-app-row-"+rawName).
								Label("dash-app-row-"+rawName).
								Style(
									s.Width(s.Fill), s.Height(dashTableRowH), s.Padding(0, 6, 0, 6),
									s.Gap(func() float32 { return metricsMemo.Get().rowGap }),
									s.Align(s.Center), s.Radius(dsRadiusXS),
									s.Background(func() s.Color {
										if matchMemo.Get() {
											return pal.accentBg
										}
										return s.Transparent
									}),
									s.BorderWidth(0, 0, 1, 0),
									s.BorderColor(func() s.Color {
										if appsSnapMemo.Get().lastApp == rawName {
											return s.Transparent
										}
										return pal.borderSubtle.Alpha(0.55)
									}),
								).
								Children(func() {
									// App icon / tinted monogram + name
									ui.Row().Style(s.Grow(1), s.MinWidth(104), s.Align(s.Center), s.Gap(8)).Children(func() {
										renderDashboardAppBadgeReactive(rawName, dispNameFn, alphaFn)
										ui.Text(dispNameFn).Style(
											s.FontSize(dsFontBody), s.FontWeight(s.Semibold),
											s.TextColor(func() s.Color { return pal.text.Alpha(alphaFn()) }),
											s.SingleLine(true), s.Ellipsis("…"), s.Shrink(1), s.MinWidth(0),
										)
									})

									// Primary lane tag
									ui.Show(func() bool { return metricsMemo.Get().showLane }, func() {
										ui.Row().Style(
											s.Width(func() s.Length { return s.Px(metricsMemo.Get().laneColW) }),
											s.NoShrink(true), s.Align(s.Center),
										).Children(func() {
											ui.Row().Style(s.Padding(2, 5, 2, 5), s.Radius(dsRadiusXS), s.Background(pal.elevated), s.MinWidth(0), s.Shrink(1)).Children(func() {
												ui.Text(func() string {
													_ = a.sig.routingRules.Get()
													return a.dashboardLaneLabelByID(itemMemo.Get().PrimaryLaneID)
												}).Style(
													s.FontSize(dsFontMicro),
													s.TextColor(func() s.Color { return pal.textMuted.Alpha(alphaFn()) }),
													s.SingleLine(true), s.Ellipsis("…"),
												)
											})
										})
									})

									// Dual DL/UL share bar
									ui.Show(func() bool { return metricsMemo.Get().showShare }, func() {
										type barSpec struct {
											dlRatio float32
											ulRatio float32
											alpha   float32
										}
										barMemo := ui.NewMemo(func() barSpec {
											cur := itemMemo.Get()
											maxTot := appsSnapMemo.Get().maxTot
											if maxTot == 0 {
												maxTot = 1
											}
											return barSpec{
												dlRatio: float32(cur.Download) / float32(maxTot),
												ulRatio: float32(cur.Upload) / float32(maxTot),
												alpha:   alphaFn(),
											}
										})
										barBox := ui.Box().Style(s.Width(56), s.Height(5), s.NoShrink(true)).Draw(func(pt *ui.Painter, bounds ui.Rect) {
											sp := barMemo.Peek()
											pt.Fill(bounds, pal.elevated, 2.5)
											dlW := bounds.W * sp.dlRatio
											ulW := bounds.W * sp.ulRatio
											if dlW > 0 {
												if dlW < 2 {
													dlW = 2
												}
												pt.Fill(ui.Rect{X: bounds.X, Y: bounds.Y, W: dlW, H: bounds.H}, pal.accent.Alpha(sp.alpha), 2.5)
											}
											if ulW > 0 {
												startX := bounds.X + dlW
												rem := bounds.W - dlW
												if ulW > rem {
													ulW = rem
												}
												if ulW > 0 {
													pt.Fill(ui.Rect{X: startX, Y: bounds.Y, W: ulW, H: bounds.H}, pal.green.Alpha(sp.alpha), 2.5)
												}
											}
										})
										ui.Effect(func() {
											_ = barMemo.Get()
											barBox.Repaint()
										})
									})

									// Two-line Traffic readout
									ui.Column().Style(
										s.Width(func() s.Length { return s.Px(metricsMemo.Get().trafficColW) }),
										s.NoShrink(true), s.Align(s.End), s.Gap(1),
									).Children(func() {
										ui.Text(func() string {
											cur := itemMemo.Get()
											return formatBytesCompact(cur.Download + cur.Upload)
										}).Style(
											s.Font("monospace"), s.FontSize(dsFontBody), s.FontWeight(s.Bold), s.FontFeatures("tnum"),
											s.TextColor(func() s.Color { return pal.text.Alpha(alphaFn()) }),
											s.NoWrap(true),
										)
										ui.Text(func() string {
											cur := itemMemo.Get()
											return fmt.Sprintf("↓%s / ↑%s", formatBytesCompact(cur.Download), formatBytesCompact(cur.Upload))
										}).Style(
											s.Font("monospace"), s.FontSize(dsFontMicro), s.FontFeatures("tnum"),
											s.TextColor(func() s.Color { return pal.textDim.Alpha(alphaFn()) }),
											s.SingleLine(true), s.Ellipsis("…"),
										)
									})
								})
						})
					})
				})
		})
	})
}

func (a *app) renderDashboardEwmaTableCard(dashMemo *ui.Memo[dashboardPageSnapshot], selFilterMemo *ui.Memo[*dashboardSelectionFilter]) {
	const (
		ewmaColW    float32 = 50
		srColW      float32 = 44
		scoreColW   float32 = 42
		circuitColW float32 = 54
		actionColW  float32 = 28
		ewmaGap     float32 = 6
	)

	poolNodesMemo := ui.NewMemoFunc(func() []dashboardPoolNodeItem {
		return dashMemo.Get().poolNodes
	}, nil)
	lastNodeIDMemo := ui.NewMemo(func() string {
		nodes := dashMemo.Get().poolNodes
		if len(nodes) == 0 {
			return ""
		}
		return nodes[len(nodes)-1].Service.ID
	})

	card := ui.Column().
		Key("dash-ewma-card").
		Style(
			s.Grow(100), s.Basis(0), s.MinWidth(0), s.Height(s.Fill),
			s.Padding(14, 16, 14, 16), s.Radius(dsRadiusLG),
			s.Background(pal.card), s.BorderWidth(1), s.BorderColor(pal.cardBorder()), s.Shadow(pal.cardShadow()),
			s.Gap(8),
		)
	cardSize := card.Size()

	type ewmaCols struct {
		showSR      bool
		showScore   bool
		showCircuit bool
	}
	colsMemo := ui.NewMemo(func() ewmaCols {
		anyTripped := false
		for _, n := range dashMemo.Get().poolNodes {
			if n.Running && n.CircuitState != telemetry.CircuitClosed {
				anyTripped = true
				break
			}
		}
		cardW := cardSize.Get().Width
		if cardW <= 0 {
			cardW = 305
		}
		innerRowW := cardW - 44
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
		return ewmaCols{showSR: showSR, showScore: showScore, showCircuit: showCircuit}
	})

	card.Children(func() {
		// Header
		ui.Row().Style(s.Height(22), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(8), s.NoShrink(true)).Children(func() {
			ui.Row().Style(s.Align(s.Center), s.Gap(6), s.MinWidth(0), s.Shrink(1)).Children(func() {
				ui.Text(locales.DashboardEwmaTitle).
					Style(s.FontSize(dsFontSectionTitle), s.FontWeight(s.Semibold), s.TextColor(pal.text), s.NoWrap(true))

				helpBtn := ui.ButtonBase().
					Key("btn-dash-ewma-help").
					Label("btn-dash-ewma-help").
					Tooltip(locales.DashboardEwmaFormula).
					Style(
						s.Size(18, 18), s.Radius(dsRadiusPill),
						s.Align(s.Center), s.Justify(s.Center),
						s.Background(pal.elevated), s.BorderWidth(1), s.BorderColor(pal.borderSubtle),
						s.Hover(s.Background(pal.cardHover), s.BorderColor(pal.border)),
						s.Pressed(s.Background(pal.borderSubtle)),
					).
					OnClick(func() {
						a.setDashboardEwmaHelpOpen(!a.dashboard.ewmaHelpOpen.Peek())
					}).
					Children(func() {
						ui.Text("?").Style(s.FontSize(10), s.FontWeight(s.Bold), s.TextColor(pal.textMuted), s.NoWrap(true))
					})

				dsHelpPopover(helpBtn, a.dashboard.ewmaHelpOpen, 300, ui.Placement{Side: ui.SideBottom, Align: s.Start, Offset: 4}, func() {
					ui.Text(locales.DashboardEwmaHelpTitle).
						Style(s.FontSize(dsFontBody), s.FontWeight(s.Bold), s.TextColor(pal.text))
					ui.Row().Style(s.Padding(4, 8, 4, 8), s.Radius(dsRadiusXS), s.Background(pal.codeBg), s.BorderWidth(1), s.BorderColor(pal.borderSubtle)).Children(func() {
						ui.Text(locales.DashboardEwmaFormula).
							Style(s.Font("monospace"), s.FontSize(dsFontMicro), s.TextColor(pal.accentText))
					})
					ui.Text(locales.DashboardEwmaHelpDesc).
						Style(s.FontSize(dsFontCaption), s.TextColor(pal.textMuted), s.LineHeight(dsLineHeightBody))
				})
			})
			dashboardLinkButton("btn-dash-manage-nodes", locales.DashboardManageNodes).
				Key("btn-dash-manage-nodes").
				OnClick(func() { a.setActiveTab(TabNodes) })
		})

		// Table Header
		ui.Row().Key("dash-ewma-thead").Label("dash-ewma-thead").Style(
			s.Width(s.Fill), s.Height(22), s.Padding(0, 6, 6, 6), s.Gap(ewmaGap), s.Align(s.Center),
			s.BorderWidth(0, 0, 1, 0), s.BorderColor(pal.borderSubtle), s.NoShrink(true),
		).Children(func() {
			ui.Text(locales.DashboardEwmaColNode).
				Style(s.FontSize(dsFontMicro), s.FontWeight(s.Medium), s.TextColor(pal.textDim), s.Grow(1), s.MinWidth(104), s.SingleLine(true), s.Ellipsis("…"))
			ui.Text(locales.DashboardEwmaColEWMA).
				Style(s.FontSize(dsFontMicro), s.FontWeight(s.Medium), s.TextColor(pal.textDim), s.Width(ewmaColW), s.TextAlign(s.End), s.NoWrap(true), s.NoShrink(true))
			ui.Show(func() bool { return colsMemo.Get().showSR }, func() {
				ui.Text(locales.DashboardEwmaColSR).
					Style(s.FontSize(dsFontMicro), s.FontWeight(s.Medium), s.TextColor(pal.textDim), s.Width(srColW), s.TextAlign(s.End), s.NoWrap(true), s.NoShrink(true))
			})
			ui.Show(func() bool { return colsMemo.Get().showScore }, func() {
				ui.Text(locales.DashboardEwmaColScore).
					Style(s.FontSize(dsFontMicro), s.FontWeight(s.Medium), s.TextColor(pal.textDim), s.Width(scoreColW), s.TextAlign(s.End), s.NoWrap(true), s.NoShrink(true))
			})
			ui.Show(func() bool { return colsMemo.Get().showCircuit }, func() {
				ui.Text(locales.DashboardEwmaColCircuit).
					Style(s.FontSize(dsFontMicro), s.FontWeight(s.Medium), s.TextColor(pal.textDim), s.Width(circuitColW), s.TextAlign(s.End), s.NoWrap(true), s.NoShrink(true))
			})
			ui.Text(locales.DashboardEwmaColAction).
				Style(s.FontSize(dsFontMicro), s.FontWeight(s.Medium), s.TextColor(pal.textDim), s.Width(actionColW), s.TextAlign(s.End), s.NoWrap(true), s.NoShrink(true))
		})

		ui.Show(func() bool { return len(poolNodesMemo.Get()) == 0 }, func() {
			ui.Column().Style(s.Grow(1), s.Width(s.Fill), s.Align(s.Center), s.Justify(s.Center), s.Gap(6)).Children(func() {
				ui.Text(func() string {
					cat := locales.Current()
					if dashMemo.Get().poolTotal > 0 {
						return cat.DashboardEwmaEmptyRunning()
					}
					return cat.DashboardEwmaEmpty()
				}).Style(s.FontSize(dsFontCaption), s.TextColor(pal.textDim))
				ui.Show(func() bool { return dashMemo.Get().poolTotal > 0 }, func() {
					dashboardLinkButton("btn-dash-empty-open-nodes", locales.DashboardManageNodes).
						Key("btn-dash-empty-open-nodes").
						OnClick(func() { a.setActiveTab(TabNodes) })
				})
			})
		})

		ui.Show(func() bool { return len(poolNodesMemo.Get()) > 0 }, func() {
			ui.ScrollView().
				Key("dash-ewma-scroll").
				TrackScroll(a.dashboard.ewmaScroll).
				Style(s.Grow(1), s.Width(s.Fill), s.Height(s.Fill), s.MinHeight(0)).
				Children(func() {
					ui.Column().Style(s.Width(s.Fill)).Children(func() {
						ui.ForStore(poolNodesMemo, func(n dashboardPoolNodeItem) string { return n.Service.ID }, func(nodeMemo *ui.Store[dashboardPoolNodeItem]) {
							svcID := nodeMemo.Peek().Service.ID

							matchFn := func() bool {
								sf := selFilterMemo.Get()
								return sf != nil && sf.matchesNode(svcID)
							}
							alphaFn := func() float32 {
								sf := selFilterMemo.Get()
								if sf != nil && !sf.matchesNode(svcID) {
									return 0.4
								}
								return 1.0
							}
							rowAlphaFn := func() float32 {
								al := alphaFn()
								if !nodeMemo.Get().Running {
									al *= 0.62
								}
								return al
							}

							ui.Row().
								Key("dash-ewma-row-"+svcID).
								Label("dash-ewma-row-"+svcID).
								Style(
									s.Width(s.Fill), s.Height(dashTableRowH), s.Padding(0, 6, 0, 6), s.Gap(ewmaGap),
									s.Align(s.Center), s.Radius(dsRadiusXS),
									s.Background(func() s.Color {
										if matchFn() {
											return pal.accentBg
										}
										return s.Transparent
									}),
									s.BorderWidth(0, 0, 1, 0),
									s.BorderColor(func() s.Color {
										if lastNodeIDMemo.Get() == svcID {
											return s.Transparent
										}
										return pal.borderSubtle.Alpha(0.55)
									}),
								).
								Children(func() {
									// Node / Engine
									ui.Column().Style(s.Grow(1), s.MinWidth(104), s.Gap(2)).Children(func() {
										ui.Row().Style(s.Align(s.Center), s.Gap(6), s.MinWidth(0)).Children(func() {
											statusDot(func() s.Color {
												cur := nodeMemo.Get()
												al := alphaFn()
												if !cur.Running {
													return pal.textDim.Alpha(0.4 * al)
												}
												switch cur.CircuitState {
												case telemetry.CircuitOpen:
													return pal.red.Alpha(al)
												case telemetry.CircuitHalfOpen:
													return pal.amber.Alpha(al)
												default:
													return pal.green.Alpha(al)
												}
											})
											ui.Text(func() string { return nodeMemo.Get().Service.Name }).Style(
												s.FontSize(dsFontBody), s.FontWeight(s.Semibold),
												s.TextColor(func() s.Color { return pal.text.Alpha(rowAlphaFn()) }),
												s.SingleLine(true), s.Ellipsis("…"), s.Shrink(1), s.MinWidth(0),
											)
											ui.Show(func() bool { return nodeMemo.Get().PrimaryTag != "" }, func() {
												ui.Row().Style(s.Padding(1, 5, 1, 5), s.Radius(dsRadiusXS), s.Background(pal.elevated), s.NoShrink(true)).Children(func() {
													ui.Text(func() string { return nodeMemo.Get().PrimaryTag }).Style(
														s.FontSize(9.5),
														s.TextColor(func() s.Color { return pal.textMuted.Alpha(rowAlphaFn()) }),
														s.NoWrap(true),
													)
												})
											})
										})

										ui.Show(func() bool { return nodeMemo.Get().WarpChained }, func() {
											ui.Row().Style(s.Align(s.Center), s.Padding(0, 0, 0, 13), s.MinWidth(0)).Children(func() {
												ui.Text(func() string {
													cur := nodeMemo.Get()
													return cur.ProtocolText + " · " + cur.EngineText
												}).Style(
													s.Font("monospace"), s.FontSize(dsFontMicro),
													s.TextColor(func() s.Color { return pal.textDim.Alpha(rowAlphaFn()) }),
													s.SingleLine(true), s.Ellipsis("…"), s.Shrink(1), s.MinWidth(0),
												)
												ui.Text(" ➔ WARP").Style(
													s.Font("monospace"), s.FontSize(dsFontMicro),
													s.TextColor(func() s.Color { return pal.amberText.Alpha(rowAlphaFn() * 0.9) }),
													s.NoWrap(true), s.NoShrink(true),
												)
											})
										})
										ui.Show(func() bool {
											cur := nodeMemo.Get()
											return !cur.WarpChained && cur.Service.EffectiveProtocol() == config.ProtoWARP
										}, func() {
											ui.Row().Style(s.Align(s.Center), s.Padding(0, 0, 0, 13), s.MinWidth(0)).Children(func() {
												ui.Text(func() string { return nodeMemo.Get().ProtocolText }).Style(
													s.Font("monospace"), s.FontSize(dsFontMicro),
													s.TextColor(func() s.Color { return pal.amberText.Alpha(rowAlphaFn() * 0.9) }),
													s.NoWrap(true), s.NoShrink(true),
												)
												ui.Text(func() string { return " · " + nodeMemo.Get().EngineText }).Style(
													s.Font("monospace"), s.FontSize(dsFontMicro),
													s.TextColor(func() s.Color { return pal.textDim.Alpha(rowAlphaFn()) }),
													s.SingleLine(true), s.Ellipsis("…"), s.Shrink(1), s.MinWidth(0),
												)
											})
										})
										ui.Show(func() bool {
											cur := nodeMemo.Get()
											return !cur.WarpChained && cur.Service.EffectiveProtocol() != config.ProtoWARP
										}, func() {
											ui.Text(func() string {
												cur := nodeMemo.Get()
												return cur.ProtocolText + " · " + cur.EngineText
											}).Style(
												s.Font("monospace"), s.FontSize(dsFontMicro),
												s.TextColor(func() s.Color { return pal.textDim.Alpha(rowAlphaFn()) }),
												s.Padding(0, 0, 0, 13), s.SingleLine(true), s.Ellipsis("…"),
											)
										})
									})

									// EWMA
									ui.Text(func() string {
										cur := nodeMemo.Get()
										if cur.HasEWMA {
											return fmt.Sprintf("%d ms", cur.EWMAMs)
										}
										return "—"
									}).Style(
										s.Font("monospace"), s.FontSize(dsFontCaption), s.FontWeight(s.Semibold), s.FontFeatures("tnum"),
										s.TextColor(func() s.Color {
											cur := nodeMemo.Get()
											ra := rowAlphaFn()
											if !cur.HasEWMA {
												return pal.textDim.Alpha(ra)
											}
											if cur.Running && cur.CircuitState == telemetry.CircuitOpen {
												return pal.redText.Alpha(ra)
											}
											return dashboardLatencyColor(cur.EWMAMs).Alpha(ra)
										}),
										s.Width(ewmaColW), s.TextAlign(s.End), s.NoWrap(true), s.NoShrink(true),
									)

									// Success Rate
									ui.Show(func() bool { return colsMemo.Get().showSR }, func() {
										ui.Text(func() string {
											cur := nodeMemo.Get()
											if cur.HasDials {
												return fmt.Sprintf("%.1f%%", cur.SuccessRate)
											}
											return "—"
										}).Style(
											s.Font("monospace"), s.FontSize(dsFontCaption), s.FontFeatures("tnum"),
											s.TextColor(func() s.Color {
												cur := nodeMemo.Get()
												ra := rowAlphaFn()
												if !cur.HasDials {
													return pal.textDim.Alpha(ra)
												}
												switch {
												case cur.SuccessRate < 80:
													return pal.redText.Alpha(ra)
												case cur.SuccessRate < 95:
													return pal.amberText.Alpha(ra)
												default:
													return pal.text.Alpha(ra)
												}
											}),
											s.Width(srColW), s.TextAlign(s.End), s.NoWrap(true), s.NoShrink(true),
										)
									})

									// Score
									ui.Show(func() bool { return colsMemo.Get().showScore }, func() {
										ui.Text(func() string {
											cur := nodeMemo.Get()
											if !cur.HasDials && !cur.HasEWMA {
												return "—"
											}
											if cur.Score >= 10000 {
												return fmt.Sprintf("%.1fk", cur.Score/1000.0)
											}
											return fmt.Sprintf("%.0f", math.Round(cur.Score))
										}).Style(
											s.Font("monospace"), s.FontSize(dsFontCaption), s.FontWeight(s.Semibold), s.FontFeatures("tnum"),
											s.TextColor(func() s.Color { return pal.text.Alpha(rowAlphaFn()) }),
											s.Width(scoreColW), s.TextAlign(s.End), s.NoWrap(true), s.NoShrink(true),
										)
									})

									// Circuit
									ui.Show(func() bool { return colsMemo.Get().showCircuit }, func() {
										ui.Row().Style(s.Width(circuitColW), s.NoShrink(true), s.Justify(s.End), s.Align(s.Center)).Children(func() {
											ui.Show(func() bool {
												cur := nodeMemo.Get()
												return cur.Running && cur.CircuitState == telemetry.CircuitOpen
											}, func() {
												ui.Row().Style(
													s.Padding(2, 6, 2, 6), s.Radius(4),
													s.Background(func() s.Color { return pal.redBg.Alpha(alphaFn()) }),
													s.NoShrink(true),
												).Children(func() {
													ui.Text(locales.DashboardEwmaCircuitOpen).Style(
														s.FontSize(10), s.FontWeight(s.Semibold),
														s.TextColor(func() s.Color { return pal.redText.Alpha(alphaFn()) }),
														s.NoWrap(true),
													)
												})
											})
											ui.Show(func() bool {
												cur := nodeMemo.Get()
												return cur.Running && cur.CircuitState == telemetry.CircuitHalfOpen
											}, func() {
												ui.Row().Style(
													s.Padding(2, 6, 2, 6), s.Radius(4),
													s.Background(func() s.Color { return pal.amberBg.Alpha(alphaFn()) }),
													s.NoShrink(true),
												).Children(func() {
													ui.Text(locales.DashboardEwmaCircuitHalfOpen).Style(
														s.FontSize(10), s.FontWeight(s.Semibold),
														s.TextColor(func() s.Color { return pal.amberText.Alpha(alphaFn()) }),
														s.NoWrap(true),
													)
												})
											})
											ui.Show(func() bool {
												cur := nodeMemo.Get()
												return !cur.Running || cur.CircuitState == telemetry.CircuitClosed
											}, func() {
												ui.Text("—").Style(
													s.Font("monospace"), s.FontSize(dsFontCaption),
													s.TextColor(func() s.Color { return pal.textDim.Alpha(0.38 * alphaFn()) }),
													s.NoWrap(true),
												)
											})
										})
									})

									// Single-node probe action
									ui.Row().Style(s.Width(actionColW), s.NoShrink(true), s.Justify(s.End), s.Align(s.Center)).Children(func() {
										dimmedFn := func() bool {
											cur := nodeMemo.Get()
											return !cur.Running || cur.Probing
										}
										ui.ButtonBase().
											Key("btn-dash-probe-"+svcID).
											Label("btn-dash-probe-"+svcID).
											AccessDisabled(dimmedFn).
											Tooltip(func() string { return locales.DashboardEwmaProbeTooltip(nodeMemo.Get().Service.Name) }).
											Style(
												s.Width(dsHeightRowAction), s.Height(dsHeightRowAction), s.Radius(dsRadiusSM),
												s.Align(s.Center), s.Justify(s.Center),
												s.Background(s.Transparent),
												s.Hover(s.Background(pal.elevated)),
												s.Pressed(s.Background(pal.borderSubtle)),
												s.Disabled(s.Background(s.Transparent)),
											).
											OnClick(func() {
												cur := nodeMemo.Peek()
												if cur.Running && !cur.Probing {
													a.triggerServiceProbe(cur.Service)
												}
											}).
											Children(func() {
												ui.Icon(iconBolt).Style(
													s.Width(14), s.Height(14),
													s.TextColor(func() s.Color {
														al := alphaFn()
														if dimmedFn() {
															return pal.textDim.Alpha(0.25 * al)
														}
														return pal.textMuted.Alpha(al)
													}),
												)
											})
									})
								})
						})
					})
				})
		})
	})
}

func renderDashboardWarpBadge(text func() string, alpha func() float32) {
	ui.Row().Style(
		s.Padding(1, 5, 1, 5),
		s.Radius(dsRadiusXS),
		s.Background(func() s.Color { return pal.amberBg.Alpha(alpha()) }),
		s.BorderWidth(1),
		s.BorderColor(func() s.Color { return pal.amber.Alpha(0.28 * alpha()) }),
		s.NoShrink(true),
	).Children(func() {
		ui.Text(text).Style(
			s.Font("monospace"),
			s.FontSize(9.5),
			s.FontWeight(s.Semibold),
			s.TextColor(func() s.Color { return pal.amberText.Alpha(alpha()) }),
			s.NoWrap(true),
		)
	})
}

func laneStatusDotColor(lane dashboardLaneItem) s.Color {
	switch lane.Status {
	case laneStatusWarn:
		return pal.amber
	case laneStatusBlock:
		return pal.red
	case laneStatusIdle:
		return pal.textDim.Alpha(0.5)
	default:
		return pal.green
	}
}

func laneStrokeColor(lane dashboardLaneItem) s.Color {
	switch lane.Status {
	case laneStatusWarn:
		return pal.amber
	case laneStatusBlock:
		return pal.red
	case laneStatusIdle:
		return pal.textDim
	default:
		if lane.IsDirect {
			return pal.green
		}
		return pal.accent
	}
}

func dashboardLatencyColor(ms int64) s.Color {
	if ms >= 1200 {
		return pal.redText
	}
	if ms >= 500 {
		return pal.amberText
	}
	return pal.text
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

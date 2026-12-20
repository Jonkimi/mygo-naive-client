package app

import (
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/egoist/mygo/plugins/glass"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"golang.org/x/image/vector"

	"naive-client/internal/config"
	"naive-client/internal/runner"
	"naive-client/internal/telemetry"
	"naive-client/locales"
)

const (
	dashboardTopologyViewLanes  = "lanes"
	dashboardTopologyViewMap    = "map"
	dashboardMapOriginDirectKey = "ORIGIN_DIRECT"
	mapBasemapSettleDelay       = 130 * time.Millisecond
)

var (
	styleDashMapExitRow = s.Of(
		s.Width(s.Fill), s.Padding(0), s.Radius(dsRadiusSM), s.Overflow(s.Clip),
		s.BorderWidth(1),
		s.Background(pal.card), s.BorderColor(pal.borderSubtle),
		s.Hover(s.Background(pal.cardHover), s.BorderColor(pal.border)),
	)
	styleDashMapExitRowSelected = s.Of(
		s.Background(pal.accentBg), s.BorderColor(pal.accent),
		s.Hover(s.Background(pal.accentBg), s.BorderColor(pal.accent)),
	)
)

// dashboardMapCanvasCache caches the static vector world basemap rasterized to an immutable RGBA Bitmap.
// Using an offscreen RGBA Bitmap avoids contending with MyGo's transient path MaskAtlas during atlas growth.
type dashboardMapCanvasCache struct {
	bitmap *ui.Bitmap
	w      int
	h      int
	dark   bool
	proj   mapProjection
	win    mapGeoWindow
	vp     ui.Rect // viewport rect relative to container bounds origin
}

// dashboardMapCamera tracks interactive zoom/pan state independently for compact and expanded maps.
type dashboardMapCamera struct {
	Manual       bool
	Window       mapGeoWindow
	LastEditAt   time.Time
	Dragging     bool
	DragMoved    bool
	DragStartX   float32
	DragStartY   float32
	DragStartWin mapGeoWindow
}

func (cam *dashboardMapCamera) reset() {
	cam.Manual = false
	cam.Window = mapGeoWindow{}
	cam.LastEditAt = time.Time{}
	cam.Dragging = false
	cam.DragMoved = false
}

// dashboardMapExitNode represents a single unfolded exit node for tooltips and the panoramic Active Exits panel.
type dashboardMapExitNode struct {
	NodeID       string
	Name         string
	ClusterKey   string
	CountryCode  string
	City         string
	Colo         string
	Lat          float32
	Lon          float32
	EntryGeo     telemetry.GeoPoint
	HasRelay     bool // Distinct entry -> exit relay (for Tooltip & Active Exits text)
	PlotRelay    bool // Visually separate enough to plot an intermediate diamond hop on the map
	DownloadBps  float64
	UploadBps    float64
	ActiveConns  int64
	EWMAMs       int64
	HasEWMA      bool
	Running      bool
	IsBroken     bool
	ChainedWarp  bool
	IsWarp       bool
	ConfigOrder  int  // Stable service index from config (builtin WARP sorts after regular services)
	IsActiveTier bool // True when exit has live traffic/conns or is within cooldown hysteresis window
	LaneIDs      []string
}

func (n dashboardMapExitNode) totalRate() float64 {
	return n.DownloadBps + n.UploadBps
}

func formatGeoShort(g telemetry.GeoPoint) string {
	if g.City != "" {
		return g.City
	}
	return g.CountryCode
}

// locationParts splits the Active Exits route subtitle into a neutral base segment and an optional amber WARP next-hop.
// Chained WARP nodes display as "Entry → City (WARP)" (or "→ City (WARP)" when entry city is unknown) instead of a badge.
func (n dashboardMapExitNode) locationParts() (base string, warpHop string) {
	cityShort := n.City
	if cityShort == "" {
		cityShort = n.CountryCode
	}
	if n.IsWarp {
		if cityShort != "" && !strings.EqualFold(cityShort, "WARP Edge") {
			return "", fmt.Sprintf("%s (WARP)", cityShort)
		}
		if n.CountryCode != "" {
			return "", fmt.Sprintf("%s (WARP)", n.CountryCode)
		}
		return "", "WARP"
	}
	if n.ChainedWarp {
		hop := "→ WARP"
		if cityShort != "" {
			hop = fmt.Sprintf("→ %s (WARP)", cityShort)
		}
		if n.EntryGeo.Valid {
			if entryLbl := formatGeoShort(n.EntryGeo); entryLbl != "" {
				return entryLbl, hop
			}
		}
		return "", hop
	}
	exitLbl := n.ClusterKey
	switch {
	case n.City != "" && n.CountryCode != "":
		exitLbl = fmt.Sprintf("%s · %s", n.City, n.CountryCode)
	case n.CountryCode != "":
		exitLbl = n.CountryCode
	}
	if n.HasRelay && n.EntryGeo.Valid {
		if entryLbl := formatGeoShort(n.EntryGeo); entryLbl != "" {
			return fmt.Sprintf("%s → %s", entryLbl, exitLbl), ""
		}
	}
	return exitLbl, ""
}

func (n dashboardMapExitNode) locationLabel() string {
	base, warpHop := n.locationParts()
	if base != "" && warpHop != "" {
		return base + " " + warpHop
	}
	if warpHop != "" {
		return warpHop
	}
	return base
}

// dashboardMapCluster represents a geographic hub (country/city) aggregating one or more co-located exit nodes on the map.
type dashboardMapCluster struct {
	Key              string // Stable ASCII key, e.g. "JP-Tokyo", "US-San-Jose", "WARP"
	CountryCode      string // ISO-2 country code (e.g. "JP") or "MESH" / "LAN"
	City             string
	Colo             string
	Lat              float32
	Lon              float32
	HasDirectHop     bool               // True when at least one node in this cluster connects directly (1-hop)
	DirectHopDL      float64            // Sum of download Bps across 1-hop nodes in this cluster
	DirectHopUL      float64            // Sum of upload Bps across 1-hop nodes in this cluster
	RelayGeo         telemetry.GeoPoint // Intermediate entry/relay location for 2-hop nodes in this cluster
	HasRelay         bool               // True when at least one node in this cluster plots a 2-hop Origin -> Entry -> Exit path
	RelayHopDL       float64            // Sum of download Bps across 2-hop relay nodes in this cluster
	RelayHopUL       float64            // Sum of upload Bps across 2-hop relay nodes in this cluster
	RelayChainedWarp bool               // True when the 2-hop relay path represents a chained Proxy -> WARP hop
	NodeIDs          []string
	NodeNames        []string
	Nodes            []dashboardMapExitNode
	LaneIDs          []string
	DownloadBps      float64
	UploadBps        float64
	ActiveConns      int64
	BestEWMAMs       int64
	HasEWMA          bool
	HasRunning       bool
	AnyBroken        bool
	AnyChainedWarp   bool
	IsWarp           bool
	IsDirect         bool
	IsTailnet        bool
}

// dashboardMapScene holds immutable view data for one frame of the global trajectory map.
type dashboardMapScene struct {
	Origin             telemetry.GeoPoint
	Clusters           []dashboardMapCluster
	Exits              []dashboardMapExitNode // Unfolded per-node list partitioned into Active/Standby with stable within-tier order
	DirectDownloadBps  float64
	DirectUploadBps    float64
	DirectRateBps      float64
	DirectConns        int64
	DirectLaneIDs      []string
	TailnetDownloadBps float64
	TailnetUploadBps   float64
	TailnetRateBps     float64
	TailnetConns       int64
	TailnetLaneIDs     []string
	MaxClusterRate     float64
	MaxExitRate        float64
	TotalActiveBps     float64
	ActiveClusters     int
}

func (c dashboardMapCluster) totalRate() float64 {
	return c.DownloadBps + c.UploadBps
}

func (c dashboardMapCluster) displayName() string {
	switch {
	case c.City != "" && c.CountryCode != "":
		return fmt.Sprintf("%s · %s", c.City, c.CountryCode)
	case c.CountryCode != "":
		return c.CountryCode
	case len(c.NodeNames) > 0:
		return c.NodeNames[0]
	default:
		return c.Key
	}
}

func (c dashboardMapCluster) mapLabel(directLabel string, showCity bool) string {
	if c.IsDirect {
		if directLabel != "" {
			return directLabel
		}
		return "DIR"
	}
	if c.IsTailnet {
		return "MESH"
	}
	if showCity && c.City != "" {
		return c.City
	}
	if c.CountryCode != "" {
		return c.CountryCode
	}
	if c.City != "" {
		return c.City
	}
	if c.IsWarp {
		return "WARP"
	}
	return c.Key
}

func sanitizeMapKeyToken(s string) string {
	var b strings.Builder
	prevDash := false
	for _, r := range strings.TrimSpace(s) {
		isAlnum := (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9')
		if isAlnum {
			b.WriteRune(r)
			prevDash = false
		} else if !prevDash && b.Len() > 0 {
			b.WriteByte('-')
			prevDash = true
		}
	}
	return strings.Trim(b.String(), "-")
}

func clusterKeyForGeo(geo telemetry.GeoPoint, fallbackID string) string {
	cc := strings.ToUpper(strings.TrimSpace(geo.CountryCode))
	city := sanitizeMapKeyToken(geo.City)
	if cc != "" && city != "" {
		return cc + "-" + city
	}
	if cc != "" {
		return cc
	}
	if tok := sanitizeMapKeyToken(fallbackID); tok != "" {
		return tok
	}
	return "UNKNOWN"
}

func (a *app) dashboardMapProjection() mapProjection {
	if a.dashboard != nil && a.dashboard.mapProjection != nil {
		return normalizeMapProjection(a.dashboard.mapProjection.Peek())
	}
	return mapProjectionEqualEarth
}

func (a *app) setDashboardMapProjection(proj mapProjection) {
	proj = normalizeMapProjection(string(proj))
	if a.dashboard == nil {
		a.dashboard = newDashboardUIState(dashboardTopologyViewLanes, string(proj))
	} else if a.dashboard.mapProjection != nil && a.dashboard.mapProjection.Peek() == string(proj) {
		return
	} else if a.dashboard.mapProjection != nil {
		a.dashboard.mapProjection.Set(string(proj))
	} else {
		a.dashboard.mapProjection = ui.NewSignal(string(proj))
	}
	a.dashboardMapCam.reset()
	a.dashboardExpandedMapCam.reset()
	a.dashboard.bumpMapCam()
	a.dashboard.bumpExpandedMapCam()
	a.commitUIPref()
}

func (a *app) cycleDashboardMapProjection() {
	a.setDashboardMapProjection(nextMapProjection(a.dashboardMapProjection()))
}

func mapProjectionLabel(proj mapProjection, cat locales.Messages) string {
	switch normalizeMapProjection(string(proj)) {
	case mapProjectionNaturalEarth:
		return cat.DashboardMapProjectionNaturalEarth()
	case mapProjectionEquirectangular:
		return cat.DashboardMapProjectionFlat()
	default:
		return cat.DashboardMapProjectionEqualEarth()
	}
}

func (a *app) dashboardTopologyView() string {
	if a.dashboard != nil && a.dashboard.topologyView != nil && a.dashboard.topologyView.Peek() == dashboardTopologyViewMap {
		return dashboardTopologyViewMap
	}
	return dashboardTopologyViewLanes
}

func (a *app) setDashboardTopologyView(view string) {
	if view != dashboardTopologyViewMap {
		view = dashboardTopologyViewLanes
	}
	if a.dashboard == nil {
		a.dashboard = newDashboardUIState(view, string(mapProjectionEqualEarth))
	} else if a.dashboard.topologyView != nil && a.dashboard.topologyView.Peek() == view {
		return
	} else if a.dashboard.topologyView != nil {
		a.dashboard.topologyView.Set(view)
	} else {
		a.dashboard.topologyView = ui.NewSignal(view)
	}
	if view == dashboardTopologyViewLanes {
		a.setDashboardSelectedMap("", "")
		a.setDashboardHoveredMap("", "")
		a.setDashboardMapExpanded(false)
		a.dashboardMapCam.reset()
		a.dashboard.bumpMapCam()
	} else {
		a.setDashboardSelectedLane("")
		a.setDashboardLanesExpanded(false)
	}
	a.commitUIPref()
}

// isWarpRoutedLane reports whether a dashboard routing lane exits via standalone built-in WARP
// (including domestic "Local Direct" rules when WARP is enabled on them).
func isWarpRoutedLane(lane dashboardLaneItem) bool {
	if lane.PrimaryWarpBadge != "" && !strings.HasPrefix(lane.PrimaryWarpBadge, "+") {
		return true
	}
	return len(lane.CandidateNodeID) == 1 && lane.CandidateNodeID[0] == config.BuiltinWarpServiceID
}

// buildDashboardMapScene aggregates running proxy nodes, chained WARP hops, direct/tailnet flows,
// and live outbound throughput into geographic clusters for Plan A rendering.
func (a *app) buildDashboardMapScene(
	poolNodes []dashboardPoolNodeItem,
	lanes []dashboardLaneItem,
	outboundStats map[string]telemetry.OutboundTrafficStats,
) dashboardMapScene {
	lang := a.language()
	origin := telemetry.DefaultOriginGeo(lang)
	if a.regions != nil {
		origin = a.regions.OriginGeo(lang)
	}

	scene := dashboardMapScene{
		Origin: origin,
	}

	// Build candidate lane lookup by node ID so clicking a map cluster can cross-filter App Traffic
	// even when no live connection is open at the exact instant of click.
	lanesByNode := make(map[string][]string)
	for _, lane := range lanes {
		for _, nid := range lane.CandidateNodeID {
			lanesByNode[nid] = append(lanesByNode[nid], lane.ID)
		}
	}

	clusterMap := make(map[string]*dashboardMapCluster)
	clusterLaneSets := make(map[string]map[string]struct{})
	ensureCluster := func(key string, geo telemetry.GeoPoint) *dashboardMapCluster {
		cl, ok := clusterMap[key]
		if !ok {
			cl = &dashboardMapCluster{
				Key:         key,
				CountryCode: geo.CountryCode,
				City:        geo.City,
				Colo:        geo.Colo,
				Lat:         geo.Lat,
				Lon:         geo.Lon,
			}
			clusterMap[key] = cl
			clusterLaneSets[key] = make(map[string]struct{})
		} else if cl.Colo == "" && geo.Colo != "" {
			cl.Colo = geo.Colo
		}
		return cl
	}

	addClusterLanes := func(key string, ids []string) {
		set := clusterLaneSets[key]
		if set == nil {
			set = make(map[string]struct{})
			clusterLaneSets[key] = set
		}
		for _, id := range ids {
			if id != "" {
				set[id] = struct{}{}
			}
		}
	}

	// Map each service ID to its configured list index so the Active Exits panel stays
	// anchored to stable config order rather than fluctuating with EWMA score or live speed.
	allServices := a.servicesSnapshot()
	serviceOrder := make(map[string]int, len(allServices))
	for i, svc := range allServices {
		serviceOrder[svc.ID] = i
	}

	mapNodes := make([]dashboardPoolNodeItem, 0, len(poolNodes))
	mapNodes = append(mapNodes, poolNodes...)
	inPoolNodes := make(map[string]bool, len(poolNodes))
	for _, n := range poolNodes {
		inPoolNodes[n.Service.ID] = true
	}
	for _, svc := range allServices {
		if !svc.IsCompanionWarp() || inPoolNodes[svc.ID] {
			continue
		}
		isRun := a.mgr != nil && a.mgr.StatusOf(svc.ID).State == runner.StateRunning
		st, hasStats := outboundStats[svc.ID]
		if !isRun && (!hasStats || (st.DownloadBps+st.UploadBps <= 0 && st.ActiveConns == 0)) {
			continue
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
		} else if a.mgr != nil {
			if rt := a.mgr.StatusOf(svc.ID); rt.Latency > 0 {
				ewmaMs = max(1, rt.Latency.Milliseconds())
				hasEWMA = true
			}
		}
		mapNodes = append(mapNodes, dashboardPoolNodeItem{
			Service:      svc,
			Running:      isRun,
			ProtocolText: formatNodeProtocolLabel(svc),
			EngineText:   formatNodeEngineLabel(svc),
			WarpChained:  true,
			EWMAMs:       ewmaMs,
			HasEWMA:      hasEWMA,
			IsBroken:     sc.IsBroken,
		})
	}

	seenNodes := make(map[string]bool)
	for _, n := range mapNodes {
		svc := n.Service
		seenNodes[svc.ID] = true
		st, hasStats := outboundStats[svc.ID]
		if !n.Running && (!hasStats || (st.DownloadBps+st.UploadBps <= 0 && st.ActiveConns == 0)) {
			continue
		}

		warpChained := n.WarpChained || st.ChainedWarp
		var geo, entryGeo telemetry.GeoPoint
		var hasVerifiedExit bool
		if a.regions != nil {
			geo = a.regions.ResolveNodeGeo(svc.ID, svc.Name, svc.Tags)
			hasVerifiedExit = a.regions.HasRuntimeGeo(svc.ID)
			if hasVerifiedExit || warpChained {
				entryGeo = a.regions.ResolveNodeEntryGeo(svc.ID)
			}
		} else {
			geo = telemetry.ResolveGeoLocation("", "", svc.Name, svc.Tags)
		}
		if !geo.Valid {
			continue
		}
		hasRelay := hasVerifiedExit && telemetry.HasDistinctRelay(entryGeo, geo)
		plotRelay := hasVerifiedExit && telemetry.ShouldPlotRelayHop(origin, entryGeo, geo)

		key := clusterKeyForGeo(geo, svc.ID)
		cl := ensureCluster(key, geo)
		cl.NodeIDs = append(cl.NodeIDs, svc.ID)
		cl.NodeNames = append(cl.NodeNames, svc.Name)
		if n.Running {
			cl.HasRunning = true
		}
		if n.HasEWMA && n.EWMAMs > 0 && (!cl.HasEWMA || n.EWMAMs < cl.BestEWMAMs) {
			cl.BestEWMAMs = n.EWMAMs
			cl.HasEWMA = true
		}
		if n.IsBroken {
			cl.AnyBroken = true
		}
		if n.WarpChained || st.ChainedWarp {
			cl.AnyChainedWarp = true
		}
		var nodeLanes []string
		if hasStats {
			cl.DownloadBps += st.DownloadBps
			cl.UploadBps += st.UploadBps
			cl.ActiveConns += st.ActiveConns
			addClusterLanes(key, st.LaneIDs)
			nodeLanes = append(nodeLanes, st.LaneIDs...)
		}
		addClusterLanes(key, lanesByNode[svc.ID])
		nodeLanes = append(nodeLanes, lanesByNode[svc.ID]...)
		cfgOrd, ok := serviceOrder[svc.ID]
		if !ok {
			cfgOrd = len(allServices)
		}
		exitNode := dashboardMapExitNode{
			NodeID:      svc.ID,
			Name:        svc.Name,
			ClusterKey:  key,
			CountryCode: geo.CountryCode,
			City:        geo.City,
			Colo:        geo.Colo,
			Lat:         geo.Lat,
			Lon:         geo.Lon,
			EntryGeo:    entryGeo,
			HasRelay:    hasRelay,
			PlotRelay:   plotRelay,
			DownloadBps: st.DownloadBps,
			UploadBps:   st.UploadBps,
			ActiveConns: st.ActiveConns,
			EWMAMs:      n.EWMAMs,
			HasEWMA:     n.HasEWMA,
			Running:     n.Running,
			IsBroken:    n.IsBroken,
			ChainedWarp: n.WarpChained || st.ChainedWarp,
			ConfigOrder: cfgOrd,
			LaneIDs:     dedupeSortedStrings(nodeLanes),
		}
		cl.Nodes = append(cl.Nodes, exitNode)
		scene.Exits = append(scene.Exits, exitNode)
	}

	// Include standalone WARP, Direct, and Tailnet outbound stats.
	var directDL, directUL float64
	var directConns int64
	var directLanes []string
	var tailnetDL, tailnetUL float64
	var tailnetConns int64
	var tailnetLanes []string
	var warpDL, warpUL float64
	var warpConns int64
	var warpLanes []string
	hasWarpOutbound := false

	for outID, st := range outboundStats {
		if seenNodes[outID] {
			continue
		}
		rate := st.DownloadBps + st.UploadBps
		if rate <= 0 && st.ActiveConns == 0 {
			continue
		}
		lower := strings.ToLower(strings.TrimSpace(outID))
		switch {
		case lower == "direct":
			directDL += st.DownloadBps
			directUL += st.UploadBps
			directConns += st.ActiveConns
			directLanes = append(directLanes, st.LaneIDs...)
		case lower == "tailscale" || lower == "tailscale-host":
			tailnetDL += st.DownloadBps
			tailnetUL += st.UploadBps
			tailnetConns += st.ActiveConns
			tailnetLanes = append(tailnetLanes, st.LaneIDs...)
		case lower == "warp" || outID == config.BuiltinWarpServiceID:
			warpDL += st.DownloadBps
			warpUL += st.UploadBps
			warpConns += st.ActiveConns
			warpLanes = append(warpLanes, st.LaneIDs...)
			hasWarpOutbound = true
		}
	}

	// Fold lane-level direct/tailnet/WARP speed and collect lane IDs for cross-filtering.
	// Domestic rules routed through built-in WARP (e.g. Local Direct with WARP enabled) must NEVER
	// be folded into Local Direct, otherwise Active Exits double-counts the same traffic under both
	// "Local Direct" and "Cloudflare WARP".
	hasDirectOutbound := directDL+directUL > 0 || directConns > 0
	hasTailnetOutbound := tailnetDL+tailnetUL > 0 || tailnetConns > 0
	for _, lane := range lanes {
		if lane.RegionCode == "MESH" {
			tailnetLanes = append(tailnetLanes, lane.ID)
			if !hasTailnetOutbound && (lane.DownloadBps+lane.UploadBps) > 0 {
				tailnetDL += lane.DownloadBps
				tailnetUL += lane.UploadBps
			}
		} else if isWarpRoutedLane(lane) {
			warpLanes = append(warpLanes, lane.ID)
			if !hasWarpOutbound && (lane.DownloadBps+lane.UploadBps) > 0 {
				warpDL += lane.DownloadBps
				warpUL += lane.UploadBps
			}
		} else if lane.IsDirect {
			directLanes = append(directLanes, lane.ID)
			if !hasDirectOutbound && (lane.DownloadBps+lane.UploadBps) > 0 {
				directDL += lane.DownloadBps
				directUL += lane.UploadBps
			}
		}
	}
	warpLanes = append(warpLanes, lanesByNode[config.BuiltinWarpServiceID]...)

	warpRunning := a.mgr != nil && a.mgr.StatusOf(config.BuiltinWarpServiceID).State == runner.StateRunning
	if hasWarpOutbound || warpDL+warpUL > 0 || warpConns > 0 || (warpRunning && len(warpLanes) > 0) {
		var geo telemetry.GeoPoint
		if a.regions != nil {
			geo = a.regions.ResolveNodeGeo(config.BuiltinWarpServiceID, "WARP", nil)
			if warpRunning && a.regions.NeedsGeoProbe(config.BuiltinWarpServiceID, geoProbeTTL) {
				a.maybeProbeServiceGeo(config.BuiltinWarpServiceID, false)
			}
		}
		var warpEWMAMs int64
		var warpHasEWMA bool
		var warpBroken bool
		if a.tracker != nil {
			sc := a.tracker.GetScore(config.BuiltinWarpServiceID)
			if sc.EWMA > 0 {
				warpEWMAMs = max(1, sc.EWMA.Milliseconds())
				warpHasEWMA = true
			}
			warpBroken = sc.IsBroken
		}
		if !warpHasEWMA && a.mgr != nil {
			if rt := a.mgr.StatusOf(config.BuiltinWarpServiceID); rt.Latency > 0 {
				warpEWMAMs = max(1, rt.Latency.Milliseconds())
				warpHasEWMA = true
			}
		}
		key := "WARP"
		warpExit := dashboardMapExitNode{
			NodeID:      config.BuiltinWarpServiceID,
			Name:        "Cloudflare WARP",
			ClusterKey:  key,
			CountryCode: geo.CountryCode,
			City:        geo.City,
			Colo:        geo.Colo,
			Lat:         geo.Lat,
			Lon:         geo.Lon,
			DownloadBps: warpDL,
			UploadBps:   warpUL,
			ActiveConns: warpConns,
			EWMAMs:      warpEWMAMs,
			HasEWMA:     warpHasEWMA,
			Running:     true,
			IsBroken:    warpBroken,
			IsWarp:      true,
			ConfigOrder: len(allServices) + 1,
			LaneIDs:     dedupeSortedStrings(warpLanes),
		}
		// Only plot standalone WARP on the geographic map once its real egress coordinates are known;
		// never fabricate a synthetic offset pin (e.g. origin+12°E) in the wrong city/ocean.
		if geo.Valid {
			cl := ensureCluster(key, geo)
			cl.IsWarp = true
			cl.HasRunning = true
			cl.AnyBroken = cl.AnyBroken || warpBroken
			if warpHasEWMA && (!cl.HasEWMA || warpEWMAMs < cl.BestEWMAMs) {
				cl.BestEWMAMs = warpEWMAMs
				cl.HasEWMA = true
			}
			cl.NodeIDs = append(cl.NodeIDs, config.BuiltinWarpServiceID)
			cl.NodeNames = append(cl.NodeNames, "Cloudflare WARP")
			cl.DownloadBps += warpDL
			cl.UploadBps += warpUL
			cl.ActiveConns += warpConns
			addClusterLanes(key, warpLanes)
			cl.Nodes = append(cl.Nodes, warpExit)
		}
		scene.Exits = append(scene.Exits, warpExit)
	}

	scene.DirectDownloadBps = directDL
	scene.DirectUploadBps = directUL
	scene.DirectRateBps = directDL + directUL
	scene.DirectConns = directConns
	scene.DirectLaneIDs = dedupeSortedStrings(directLanes)
	scene.TailnetDownloadBps = tailnetDL
	scene.TailnetUploadBps = tailnetUL
	scene.TailnetRateBps = tailnetDL + tailnetUL
	scene.TailnetConns = tailnetConns
	scene.TailnetLaneIDs = dedupeSortedStrings(tailnetLanes)
	scene.TotalActiveBps += scene.DirectRateBps + scene.TailnetRateBps

	// Cluster tooltips and relay selection prioritize live throughput nodes within each geographic hub.
	sortClusterExitNodes := func(list []dashboardMapExitNode) {
		sort.Slice(list, func(i, j int) bool {
			ri, rj := list[i].totalRate(), list[j].totalRate()
			if ri != rj {
				return ri > rj
			}
			if list[i].ActiveConns != list[j].ActiveConns {
				return list[i].ActiveConns > list[j].ActiveConns
			}
			if list[i].IsBroken != list[j].IsBroken {
				return !list[i].IsBroken
			}
			if list[i].HasEWMA && list[j].HasEWMA && list[i].EWMAMs != list[j].EWMAMs {
				return list[i].EWMAMs < list[j].EWMAMs
			}
			return list[i].Name < list[j].Name
		})
	}

	clusters := make([]dashboardMapCluster, 0, len(clusterMap))
	for key, cl := range clusterMap {
		sortClusterExitNodes(cl.Nodes)
		// Preserve both direct 1-hop paths and 2-hop relay paths independently so a relay node
		// in the same city never erases single-hop direct trajectories.
		for _, nd := range cl.Nodes {
			if nd.PlotRelay && nd.EntryGeo.Valid {
				if !cl.HasRelay {
					cl.RelayGeo = nd.EntryGeo
					cl.HasRelay = true
				}
				cl.RelayHopDL += nd.DownloadBps
				cl.RelayHopUL += nd.UploadBps
				if nd.ChainedWarp {
					cl.RelayChainedWarp = true
				}
			} else {
				cl.HasDirectHop = true
				cl.DirectHopDL += nd.DownloadBps
				cl.DirectHopUL += nd.UploadBps
			}
		}
		if !cl.HasDirectHop && !cl.HasRelay {
			cl.HasDirectHop = true
			cl.DirectHopDL = cl.DownloadBps
			cl.DirectHopUL = cl.UploadBps
		}
		if set := clusterLaneSets[key]; len(set) > 0 {
			cl.LaneIDs = make([]string, 0, len(set))
			for lid := range set {
				cl.LaneIDs = append(cl.LaneIDs, lid)
			}
			sort.Strings(cl.LaneIDs)
		}
		// Only mark cluster broken if every node in it is broken and none are healthy running.
		if cl.AnyBroken && len(cl.NodeIDs) > 1 {
			allBroken := true
			for _, nid := range cl.NodeIDs {
				for _, pn := range poolNodes {
					if pn.Service.ID == nid && pn.Running && !pn.IsBroken {
						allBroken = false
						break
					}
				}
				if !allBroken {
					break
				}
			}
			cl.AnyBroken = allBroken
		}
		rate := cl.totalRate()
		if rate > scene.MaxClusterRate {
			scene.MaxClusterRate = rate
		}
		if rate > 0 {
			scene.TotalActiveBps += rate
			scene.ActiveClusters++
		}
		clusters = append(clusters, *cl)
	}

	sort.Slice(clusters, func(i, j int) bool {
		ri, rj := clusters[i].totalRate(), clusters[j].totalRate()
		if ri != rj {
			return ri > rj
		}
		if clusters[i].ActiveConns != clusters[j].ActiveConns {
			return clusters[i].ActiveConns > clusters[j].ActiveConns
		}
		if clusters[i].HasRunning != clusters[j].HasRunning {
			return clusters[i].HasRunning
		}
		return clusters[i].Key < clusters[j].Key
	})

	scene.MaxExitRate = max(scene.DirectRateBps, scene.TailnetRateBps)
	for _, nd := range scene.Exits {
		if r := nd.totalRate(); r > scene.MaxExitRate {
			scene.MaxExitRate = r
		}
	}

	// Decouple Active Exits panel ordering from map cluster throughput priority: partition into
	// Active (live or within cooldown) vs Standby tiers, stably sorted by config order within each tier.
	var exitOrderer *dashboardMapExitOrderer
	if a.dashboard != nil {
		exitOrderer = a.dashboard.exitOrder
	}
	exitOrderer.orderSceneExits(scene.Exits, exitOrderer.now())
	scene.Clusters = clusters
	return scene
}

func styleColorToNRGBA(c s.Color) color.NRGBA {
	return color.NRGBA{R: c.R, G: c.G, B: c.B, A: c.A}
}

func blendPixelOver(img *image.RGBA, x, y int, c color.NRGBA) {
	if x < 0 || y < 0 || x >= img.Rect.Dx() || y >= img.Rect.Dy() || c.A == 0 {
		return
	}
	off := img.PixOffset(x, y)
	sa := uint32(c.A)
	inv := 255 - sa
	// img.Pix stores premultiplied RGBA; c is non-premultiplied NRGBA.
	sr := (uint32(c.R)*sa + 127) / 255
	sg := (uint32(c.G)*sa + 127) / 255
	sb := (uint32(c.B)*sa + 127) / 255

	dr := uint32(img.Pix[off+0])
	dg := uint32(img.Pix[off+1])
	db := uint32(img.Pix[off+2])
	da := uint32(img.Pix[off+3])

	img.Pix[off+0] = uint8(min(255, sr+(dr*inv+127)/255))
	img.Pix[off+1] = uint8(min(255, sg+(dg*inv+127)/255))
	img.Pix[off+2] = uint8(min(255, sb+(db*inv+127)/255))
	img.Pix[off+3] = uint8(min(255, sa+(da*inv+127)/255))
}

// drawAALine draws an anti-aliased Xiaolin Wu line segment into img, clipping out-of-bounds spans first.
func drawAALine(img *image.RGBA, x0, y0, x1, y1 float32, c color.NRGBA) {
	if c.A == 0 {
		return
	}
	maxX := float32(img.Rect.Dx())
	maxY := float32(img.Rect.Dy())
	// Quick reject when segment bbox does not intersect image bounds.
	if (x0 < -2 && x1 < -2) || (x0 > maxX+2 && x1 > maxX+2) ||
		(y0 < -2 && y1 < -2) || (y0 > maxY+2 && y1 > maxY+2) {
		return
	}
	steep := math.Abs(float64(y1-y0)) > math.Abs(float64(x1-x0))
	if steep {
		x0, y0 = y0, x0
		x1, y1 = y1, x1
	}
	if x0 > x1 {
		x0, x1 = x1, x0
		y0, y1 = y1, y0
	}
	dx := x1 - x0
	dy := y1 - y0
	grad := float32(0)
	if dx > 1e-4 {
		grad = dy / dx
	}

	limit := img.Rect.Dx()
	if steep {
		limit = img.Rect.Dy()
	}

	plot := func(px, py int, cov float32) {
		if cov <= 0 {
			return
		}
		if cov > 1 {
			cov = 1
		}
		col := c
		col.A = uint8(float32(c.A)*cov + 0.5)
		if steep {
			blendPixelOver(img, py, px, col)
		} else {
			blendPixelOver(img, px, py, col)
		}
	}

	xStart := int(math.Round(float64(x0)))
	xEnd := int(math.Round(float64(x1)))
	if xStart < -1 {
		xStart = -1
	}
	if xEnd > limit {
		xEnd = limit
	}
	y := y0 + grad*(float32(xStart)-x0)
	for x := xStart; x <= xEnd; x++ {
		iy := int(math.Floor(float64(y)))
		frac := y - float32(iy)
		plot(x, iy, 1-frac)
		plot(x, iy+1, frac)
		y += grad
	}
}

func resolveMapViewportAndWindow(bounds ui.Rect, scene dashboardMapScene, expanded bool, cam *dashboardMapCamera, proj mapProjection) (ui.Rect, mapGeoWindow) {
	availW := max(1, bounds.W-8)
	availH := max(1, bounds.H-8)
	if cam != nil && cam.Manual && cam.Window.spanX() > 0 && cam.Window.spanY() > 0 {
		return mapViewportForWindow(bounds, cam.Window, proj), cam.Window
	}
	var win mapGeoWindow
	if expanded {
		win = computeExpandedMapWindow(proj, scene, availW/availH)
	} else {
		win = computeCompactMapWindow(proj, scene, availW/availH)
	}
	return mapViewportForWindow(bounds, win, proj), win
}

func (a *app) ensureMapBasemapBitmap(cache *dashboardMapCanvasCache, bounds ui.Rect, vp ui.Rect, win mapGeoWindow, proj mapProjection, theme *ui.Theme) *ui.Bitmap {
	if bounds.W <= 1 || bounds.H <= 1 {
		return nil
	}
	proj = normalizeMapProjection(string(proj))
	isDark := theme != nil && theme.Dark
	resolve := func(c s.Color) color.NRGBA {
		if theme != nil {
			c = theme.Resolve(c)
		}
		return styleColorToNRGBA(c)
	}
	const texScale float32 = 2.0
	cw := max(2, int(math.Ceil(float64(bounds.W*texScale))))
	ch := max(2, int(math.Ceil(float64(bounds.H*texScale))))
	if cw > 2400 {
		cw = 2400
	}
	if ch > 1600 {
		ch = 1600
	}
	relVP := ui.Rect{
		X: vp.X - bounds.X,
		Y: vp.Y - bounds.Y,
		W: vp.W,
		H: vp.H,
	}

	if cache.bitmap != nil && cache.w == cw && cache.h == ch && cache.dark == isDark && cache.proj == proj && cache.win == win && cache.vp == relVP {
		return cache.bitmap
	}

	rgba := image.NewRGBA(image.Rect(0, 0, cw, ch))
	sx := float32(cw) / bounds.W
	sy := float32(ch) / bounds.H
	texVP := ui.Rect{
		X: relVP.X * sx,
		Y: relVP.Y * sy,
		W: relVP.W * sx,
		H: relVP.H * sy,
	}

	gridCol := resolve(pal.borderSubtle.Alpha(0.55))
	landFill := resolve(pal.textDim.Alpha(0.16))
	landStroke := resolve(pal.border.Alpha(0.75))
	oceanFill := resolve(pal.accent.Alpha(0.035))
	globeOutline := resolve(pal.border.Alpha(0.72))
	if isDark {
		gridCol = resolve(pal.borderSubtle.Alpha(0.45))
		landFill = resolve(pal.textDim.Alpha(0.20))
		landStroke = resolve(pal.border.Alpha(0.60))
		oceanFill = resolve(pal.accent.Alpha(0.055))
		globeOutline = resolve(pal.border.Alpha(0.58))
	}

	// Adaptive precision-instrument graticule spacing based on horizontal magnification.
	zoom := mapWindowZoomLevel(proj, win)
	latStep := float32(30)
	lonStep := float32(60)
	if zoom >= 3.4 {
		latStep = 10
		lonStep = 15
	} else if zoom >= 2.2 {
		latStep = 15
		lonStep = 30
	} else if zoom >= 1.5 {
		latStep = 20
		lonStep = 30
	}

	var outlinePts [][2]float32
	if proj.isPseudocylindrical() {
		// 1a. Subtle tinted ocean silhouette inside the curved Equal Earth / Natural Earth globe boundary.
		outlinePts = buildGlobeOutlineRing(proj)
		if len(outlinePts) >= 3 {
			oceanRas := vector.NewRasterizer(cw, ch)
			for i, ptCoord := range outlinePts {
				px, py := mapPlanarToScreen(ptCoord[0], ptCoord[1], win, texVP)
				if i == 0 {
					oceanRas.MoveTo(px, py)
				} else {
					oceanRas.LineTo(px, py)
				}
			}
			oceanRas.ClosePath()
			oceanRas.Draw(rgba, rgba.Bounds(), image.NewUniform(oceanFill), image.Point{})
		}

		// 1b. Curved meridians and globe-clipped parallels.
		minLat, maxLat := proj.latBounds()
		startLat := float32(math.Ceil(float64(minLat+0.5)/float64(latStep))) * latStep
		for lat := startLat; lat <= maxLat-0.5; lat += latStep {
			x0, gy := projectShiftedInWindow(proj, worldMapSplitLon, lat, win, texVP)
			x1, _ := projectShiftedInWindow(proj, worldMapMaxLon, lat, win, texVP)
			drawAALine(rgba, x0, gy, x1, gy, gridCol)
		}
		for slon := worldMapSplitLon + lonStep; slon <= worldMapMaxLon-0.5; slon += lonStep {
			var prevX, prevY float32
			hasPrev := false
			for lat := minLat; lat <= maxLat+0.01; lat += 4 {
				clampedLat := min(lat, maxLat)
				gx, gy := projectShiftedInWindow(proj, slon, clampedLat, win, texVP)
				if hasPrev {
					drawAALine(rgba, prevX, prevY, gx, gy, gridCol)
				}
				prevX, prevY = gx, gy
				hasPrev = true
				if clampedLat >= maxLat {
					break
				}
			}
		}
	} else {
		// 1. Full-canvas rectangular graticule lines for Equirectangular projection.
		minLat, maxLat := proj.latBounds()
		startLat := float32(math.Ceil(float64(minLat)/float64(latStep))) * latStep
		for lat := startLat; lat <= maxLat; lat += latStep {
			_, gy := projectShiftedInWindow(proj, worldMapCenterLon, lat, win, texVP)
			iy := int(math.Round(float64(gy)))
			if iy < 0 || iy >= ch {
				continue
			}
			for x := 0; x < cw; x++ {
				blendPixelOver(rgba, x, iy, gridCol)
			}
		}
		for slon := worldMapSplitLon + lonStep; slon < worldMapMaxLon; slon += lonStep {
			gx, _ := projectShiftedInWindow(proj, slon, 0, win, texVP)
			ix := int(math.Round(float64(gx)))
			if ix < 0 || ix >= cw {
				continue
			}
			for y := 0; y < ch; y++ {
				blendPixelOver(rgba, ix, y, gridCol)
			}
		}
	}

	// 2. Anti-aliased Natural Earth landmass fills via vector.Rasterizer (using subdivided rings so curved edges stay smooth).
	ras := vector.NewRasterizer(cw, ch)
	for _, poly := range worldMapPolygonsDense {
		if len(poly) < 3 {
			continue
		}
		for i, ptCoord := range poly {
			px, py := projectShiftedInWindow(proj, ptCoord[0], ptCoord[1], win, texVP)
			if i == 0 {
				ras.MoveTo(px, py)
			} else {
				ras.LineTo(px, py)
			}
		}
		ras.ClosePath()
	}
	ras.Draw(rgba, rgba.Bounds(), image.NewUniform(landFill), image.Point{})

	// 3. Crisp anti-aliased coastline outlines.
	for _, poly := range worldMapPolygonsDense {
		if len(poly) < 3 {
			continue
		}
		for i := 0; i < len(poly)-1; i++ {
			x0, y0 := projectShiftedInWindow(proj, poly[i][0], poly[i][1], win, texVP)
			x1, y1 := projectShiftedInWindow(proj, poly[i+1][0], poly[i+1][1], win, texVP)
			drawAALine(rgba, x0, y0, x1, y1, landStroke)
		}
	}

	// 4. Crisp outer globe boundary stroke for pseudocylindrical projections.
	if len(outlinePts) >= 3 {
		for i := 0; i < len(outlinePts); i++ {
			aPt := outlinePts[i]
			bPt := outlinePts[(i+1)%len(outlinePts)]
			x0, y0 := mapPlanarToScreen(aPt[0], aPt[1], win, texVP)
			x1, y1 := mapPlanarToScreen(bPt[0], bPt[1], win, texVP)
			drawAALine(rgba, x0, y0, x1, y1, globeOutline)
		}
	}

	_ = draw.Over

	bm := ui.NewBitmap(rgba)
	cache.bitmap = bm
	cache.w = cw
	cache.h = ch
	cache.dark = isDark
	cache.proj = proj
	cache.win = win
	cache.vp = relVP
	return bm
}

// mapArcFlowMode determines directional pulse flow along a trajectory arc.
type mapArcFlowMode struct {
	PrimaryUpload bool // false: Download (Node -> Origin); true: Upload (Origin -> Node)
	ShowSecondary bool // true: substantial full-duplex (>= 25% of primary and > 16 KB/s)
}

func computeMapArcFlowMode(downloadBps, uploadBps float64) mapArcFlowMode {
	if downloadBps <= 0 && uploadBps <= 0 {
		return mapArcFlowMode{}
	}
	primaryUpload := uploadBps > downloadBps*1.25
	primary, secondary := downloadBps, uploadBps
	if primaryUpload {
		primary, secondary = uploadBps, downloadBps
	}
	const minDuplexSecondaryBps = 16 * 1024
	showSecondary := primary > 0 && secondary >= primary*0.25 && secondary > minDuplexSecondaryBps
	return mapArcFlowMode{
		PrimaryUpload: primaryUpload,
		ShowSecondary: showSecondary,
	}
}

// drawDirectionalLightDot draws a crisp moving light dot (soft halo + bright core)
// gliding along quadratic Bézier (p0=Origin, cp, p1=Node) in the requested direction.
func drawDirectionalLightDot(
	pt *ui.Painter,
	p0, cp, p1 [2]float32,
	phase float32,
	outward bool,
	dotR float32,
	col s.Color,
	alpha float32,
) {
	tHead := 1 - phase
	if outward {
		tHead = phase
	}
	headPt := evalQuadBezier(p0, cp, p1, tHead)
	pt.FillPath(new(ui.Path).Circle(headPt[0], headPt[1], dotR*1.85), col.Alpha(0.22*alpha))
	pt.FillPath(new(ui.Path).Circle(headPt[0], headPt[1], dotR), col.Alpha(alpha))
}

// drawDirectionalTwoHopLightDot glides a single continuous light dot smoothly across a 2-hop relay path:
// Leg 1 (Origin -> Relay) + Leg 2 (Relay -> Exit), proportional to each leg's visual distance.
func drawDirectionalTwoHopLightDot(
	pt *ui.Painter,
	p0, cp1, relay, cp2, p1 [2]float32,
	phase float32,
	outward bool,
	dotR float32,
	col s.Color,
	alpha float32,
) {
	d1 := float32(math.Hypot(float64(relay[0]-p0[0]), float64(relay[1]-p0[1])))
	d2 := float32(math.Hypot(float64(p1[0]-relay[0]), float64(p1[1]-relay[1])))
	total := d1 + d2
	if total < 1e-3 {
		return
	}
	split := d1 / total
	if split < 0.15 {
		split = 0.15
	} else if split > 0.85 {
		split = 0.85
	}

	var pos [2]float32
	if outward {
		// Upload: Origin -> Relay (0..split) -> Exit (split..1)
		if phase <= split {
			pos = evalQuadBezier(p0, cp1, relay, phase/split)
		} else {
			pos = evalQuadBezier(relay, cp2, p1, (phase-split)/(1-split))
		}
	} else {
		// Download: Exit -> Relay (0..1-split) -> Origin (1-split..1)
		leg2Frac := 1 - split
		if phase <= leg2Frac {
			pos = evalQuadBezier(relay, cp2, p1, 1-(phase/leg2Frac))
		} else {
			pos = evalQuadBezier(p0, cp1, relay, 1-((phase-leg2Frac)/split))
		}
	}
	pt.FillPath(new(ui.Path).Circle(pos[0], pos[1], dotR*1.85), col.Alpha(0.22*alpha))
	pt.FillPath(new(ui.Path).Circle(pos[0], pos[1], dotR), col.Alpha(alpha))
}

const (
	dashboardMapNodeLabelPadX   float32 = 6.0
	dashboardMapNodeLabelPadY   float32 = 7.5
	dashboardMapRelayLabelPadY  float32 = 7.0
	dashboardMapOriginLabelPadX float32 = 8.5
	dashboardMapOriginLabelPadY float32 = 9.5
)

type mapTextLabel struct {
	stableKey string
	priority  int
	ax, ay    float32
	padX      float32
	padY      float32
	text      string
	size      float32
	col       s.Color
	mustShow  bool
}

type placedMapLabel struct {
	label mapTextLabel
	x, y  float32
	rect  ui.Rect
}

// originMapLabel builds the local origin anchor label using the same cartographic placement
// model as remote node labels (with padX/padY sized for the wider origin bullseye ring).
func originMapLabel(ox, oy float32, text string, col s.Color, mustShow bool) mapTextLabel {
	return mapTextLabel{
		stableKey: "0:ORIGIN",
		priority:  35,
		ax:        ox,
		ay:        oy,
		padX:      dashboardMapOriginLabelPadX,
		padY:      dashboardMapOriginLabelPadY,
		text:      text,
		size:      9.5,
		col:       col,
		mustShow:  mustShow,
	}
}

// segmentIntersectsRect reports whether line segment (a, b) intersects axis-aligned rect r.
func segmentIntersectsRect(a, b [2]float32, r ui.Rect) bool {
	minX, maxX := r.X, r.X+r.W
	minY, maxY := r.Y, r.Y+r.H
	dx := b[0] - a[0]
	dy := b[1] - a[1]
	t0, t1 := float32(0), float32(1)
	clip := func(p, q float32) bool {
		if p == 0 {
			return q >= 0
		}
		t := q / p
		if p < 0 {
			if t > t1 {
				return false
			}
			if t > t0 {
				t0 = t
			}
		} else {
			if t < t0 {
				return false
			}
			if t < t1 {
				t1 = t
			}
		}
		return true
	}
	return clip(-dx, a[0]-minX) &&
		clip(dx, maxX-a[0]) &&
		clip(-dy, a[1]-minY) &&
		clip(dy, maxY-a[1])
}

// layoutMapLabels places pending map labels in priority order using a unified tight ring of
// candidate positions around each anchor while avoiding placed labels, neighboring dots, and trajectory arcs.
func layoutMapLabels(
	pending []mapTextLabel,
	allAnchors [][2]float32,
	placedArcs []mapPlacedArc,
	bounds ui.Rect,
	zoomedForCities bool,
	measureWidth func(text string, size float32) float32,
) []placedMapLabel {
	ordered := make([]mapTextLabel, len(pending))
	copy(ordered, pending)
	sort.SliceStable(ordered, func(i, j int) bool {
		if ordered[i].priority != ordered[j].priority {
			return ordered[i].priority > ordered[j].priority
		}
		return ordered[i].stableKey < ordered[j].stableKey
	})

	placedLabels := make([]placedMapLabel, 0, len(ordered))
	rectsOverlap := func(a, b ui.Rect) bool {
		return a.X < b.X+b.W && a.X+a.W > b.X && a.Y < b.Y+b.H && a.Y+a.H > b.Y
	}
	collidesAnyLabel := func(r ui.Rect) bool {
		for _, prev := range placedLabels {
			if rectsOverlap(r, prev.rect) {
				return true
			}
		}
		return false
	}
	sharesAnchorWithPlaced := func(ax, ay float32) bool {
		for _, prev := range placedLabels {
			if math.Hypot(float64(ax-prev.label.ax), float64(ay-prev.label.ay)) < 10 {
				return true
			}
		}
		return false
	}
	collidesOtherAnchor := func(glyphRect ui.Rect, ownAX, ownAY float32) bool {
		for i, anc := range allAnchors {
			if math.Hypot(float64(anc[0]-ownAX), float64(anc[1]-ownAY)) < 10 {
				continue
			}
			dotPad := float32(4.5)
			if i == 0 {
				dotPad = 7.0 // Origin bullseye has a wider outer ring
			}
			dotRect := ui.Rect{X: anc[0] - dotPad, Y: anc[1] - dotPad, W: dotPad * 2, H: dotPad * 2}
			if rectsOverlap(glyphRect, dotRect) {
				return true
			}
		}
		return false
	}
	arcOverlapPenalty := func(glyphRect ui.Rect) float32 {
		if len(placedArcs) == 0 {
			return 0
		}
		const nearPad float32 = 2.5
		nearRect := ui.Rect{
			X: glyphRect.X - nearPad,
			Y: glyphRect.Y - nearPad,
			W: glyphRect.W + nearPad*2,
			H: glyphRect.H + nearPad*2,
		}
		var penalty float32
		for i := range placedArcs {
			arc := &placedArcs[i]
			if arc.maxX < nearRect.X || arc.minX > nearRect.X+nearRect.W ||
				arc.maxY < nearRect.Y || arc.minY > nearRect.Y+nearRect.H {
				continue
			}
			directHit := false
			nearHit := false
			for s := 0; s < mapArcPolySamples; s++ {
				a, b := arc.pts[s], arc.pts[s+1]
				if segmentIntersectsRect(a, b, glyphRect) {
					directHit = true
					break
				}
				if !nearHit && segmentIntersectsRect(a, b, nearRect) {
					nearHit = true
				}
			}
			if directHit {
				penalty += 30.0
			} else if nearHit {
				penalty += 8.0
			}
		}
		return penalty
	}

	type labelCand struct {
		x, y float32
		bias float32
	}

	for _, lbl := range ordered {
		if lbl.ax < bounds.X-6 || lbl.ax > bounds.X+bounds.W+6 || lbl.ay < bounds.Y-6 || lbl.ay > bounds.Y+bounds.H+6 {
			continue
		}
		if !lbl.mustShow && sharesAnchorWithPlaced(lbl.ax, lbl.ay) {
			continue
		}

		estW := float32(len([]rune(lbl.text))) * lbl.size * 0.62
		if measureWidth != nil {
			if w := measureWidth(lbl.text, lbl.size); w > 0 {
				estW = w
			}
		}
		if estW < 14 {
			estW = 14
		}
		estH := lbl.size + 3.5
		capH := lbl.size * 0.74
		padX := lbl.padX
		if padX <= 0 {
			padX = dashboardMapNodeLabelPadX
		}
		padY := lbl.padY
		if padY <= 0 {
			padY = dashboardMapNodeLabelPadY
		}

		makeRect := func(x, y float32) ui.Rect {
			return ui.Rect{X: x - 2, Y: y - lbl.size - 1, W: estW + 4, H: estH}
		}
		makeGlyphRect := func(x, y float32) ui.Rect {
			return ui.Rect{X: x, Y: y - capH, W: estW, H: capH + 1.0}
		}
		inBounds := func(x, y float32) bool {
			return x >= bounds.X+4 && x+estW <= bounds.X+bounds.W-4 &&
				y-lbl.size >= bounds.Y+2 && y <= bounds.Y+bounds.H-4
		}
		clampPos := func(x, y float32) (float32, float32) {
			if x+estW > bounds.X+bounds.W-4 {
				x = bounds.X + bounds.W - 4 - estW
			}
			if x < bounds.X+4 {
				x = bounds.X + 4
			}
			if y-lbl.size < bounds.Y+2 {
				y = bounds.Y + 2 + lbl.size
			}
			if y > bounds.Y+bounds.H-4 {
				y = bounds.Y + bounds.H - 4
			}
			return x, y
		}

		// Unified tight candidate ring around the anchor: cardinal positions first (all equally close),
		// followed by compact diagonal fallbacks if cardinal slots are occupied.
		baseY := lbl.ay + capH*0.5
		cands := []labelCand{
			{lbl.ax + padX, baseY, 0.0},                               // Right
			{lbl.ax - estW - padX, baseY, 0.4},                        // Left
			{lbl.ax - estW*0.5, lbl.ay - padY, 0.9},                   // Above
			{lbl.ax - estW*0.5, lbl.ay + padY + capH, 1.1},            // Below
			{lbl.ax + padX - 1, lbl.ay - padY + 1, 1.8},               // Above-Right
			{lbl.ax - estW - padX + 1, lbl.ay - padY + 1, 2.0},        // Above-Left
			{lbl.ax + padX - 1, lbl.ay + padY + capH - 1, 2.2},        // Below-Right
			{lbl.ax - estW - padX + 1, lbl.ay + padY + capH - 1, 2.4}, // Below-Left
		}

		foundLabelFree := false
		bestScore := float32(1e9)
		var bestX, bestY float32
		var bestRect ui.Rect

		for _, cand := range cands {
			cx, cy := cand.x, cand.y
			oobPenalty := float32(0)
			if !inBounds(cx, cy) {
				cx, cy = clampPos(cx, cy)
				oobPenalty = 60.0
			}
			r := makeRect(cx, cy)
			if collidesAnyLabel(r) {
				continue
			}
			glyph := makeGlyphRect(cx, cy)
			score := cand.bias + oobPenalty + arcOverlapPenalty(glyph)
			if collidesOtherAnchor(glyph, lbl.ax, lbl.ay) {
				score += 45.0
			}
			if !foundLabelFree || score < bestScore {
				foundLabelFree = true
				bestScore = score
				bestX, bestY, bestRect = cx, cy, r
			}
		}

		if !foundLabelFree {
			if !lbl.mustShow || lbl.priority < 45 {
				continue
			}
			bestX, bestY = clampPos(cands[0].x, cands[0].y)
			bestRect = makeRect(bestX, bestY)
		} else if !lbl.mustShow && !zoomedForCities && bestScore >= 120.0 {
			continue
		}

		placedLabels = append(placedLabels, placedMapLabel{label: lbl, x: bestX, y: bestY, rect: bestRect})
	}
	return placedLabels
}

// drawRelayDiamond draws a crisp hollow diamond marker (◇) for intermediate entry/relay hops.
func drawRelayDiamond(pt *ui.Painter, x, y, r float32, knockout, fill, stroke s.Color) {
	ko := new(ui.Path)
	ko.MoveTo(x, y-(r+1.5)).LineTo(x+(r+1.5), y).LineTo(x, y+(r+1.5)).LineTo(x-(r+1.5), y).Close()
	pt.FillPath(ko, knockout)

	dm := new(ui.Path)
	dm.MoveTo(x, y-r).LineTo(x+r, y).LineTo(x, y+r).LineTo(x-r, y).Close()
	pt.FillPath(dm, fill)
	pt.StrokePath(dm, 1.35, stroke)
}

func (a *app) renderDashboardTrajectoryMap(
	sceneMemo *ui.Memo[dashboardMapScene],
	expanded bool,
) {
	c := ui.Current()
	keyPrefix := "dash-map"
	cache := &a.dashboardMapCanvas
	cam := &a.dashboardMapCam
	camRevSig := a.dashboard.mapCamRev
	if expanded {
		keyPrefix = "dash-map-exp"
		cache = &a.dashboardExpandedMapCanvas
		cam = &a.dashboardExpandedMapCam
		camRevSig = a.dashboard.expandedMapCamRev
	}

	// Container holds the rasterized basemap bitmap + live arcs, plus declarative interactive node buttons on top.
	container := ui.Box().
		Key(keyPrefix+"-surface").
		Style(
			s.Grow(1), s.MinWidth(0), s.Height(s.Fill), s.MinHeight(0),
			s.Radius(dsRadiusMD),
			s.Background(pal.surface),
			s.BorderWidth(1), s.BorderColor(pal.borderSubtle),
			s.Overflow(s.Clip),
		)
	sizeReader := container.Size()

	// Repaint canvas whenever scene, selection, hover, camera, projection, theme, or language changes.
	ui.Effect(func() {
		_ = sceneMemo.Get()
		_ = a.dashboard.selectedMapKey.Get()
		_ = a.dashboard.selectedMapNodeID.Get()
		_ = a.dashboard.hoveredMapKey.Get()
		_ = a.dashboard.hoveredMapNodeID.Get()
		_ = a.dashboard.mapProjection.Get()
		_ = camRevSig.Get()
		_ = a.dashboard.mapExpanded.Get()
		_ = a.sig.language.Get()
		_ = a.sig.appearance.Get()
		container.Repaint()
	})

	// Handle pinch-zoom and wheel-zoom at container level so zooming works anywhere over the map
	// without ever intercepting pointer clicks destined for overlaid node or control buttons.
	container.OnPinch(func(ev ui.Pinch) {
		bounds := container.Bounds()
		if bounds.W <= 4 || bounds.H <= 4 {
			return
		}
		if ev.Scale <= 0 || math.Abs(float64(ev.Scale-1)) <= 1e-4 {
			return
		}
		proj := a.dashboardMapProjection()
		localBounds := ui.Rect{X: 0, Y: 0, W: bounds.W, H: bounds.H}
		innerAspect := max(1, bounds.W-8) / max(1, bounds.H-8)
		vp, win := resolveMapViewportAndWindow(localBounds, sceneMemo.Peek(), expanded, cam, proj)
		cam.Window = zoomMapWindowAt(proj, win, vp, ev.X, ev.Y, ev.Scale, innerAspect)
		cam.Manual = true
		if c.Preferences().ReduceMotion {
			cam.LastEditAt = time.Time{}
		} else {
			cam.LastEditAt = c.Now()
		}
		bumpRev(camRevSig)
		container.Repaint()
	})

	container.OnScroll(func(ev ui.ScrollEvent) bool {
		bounds := container.Bounds()
		if bounds.W <= 4 || bounds.H <= 4 {
			return false
		}
		// In compact view, require Cmd/Ctrl so normal vertical scrolling never gets trapped by the map.
		if !expanded && ev.Mods&(ui.Cmd|ui.Ctrl) == 0 {
			return false
		}
		if ev.DY == 0 {
			return expanded
		}
		proj := a.dashboardMapProjection()
		localBounds := ui.Rect{X: 0, Y: 0, W: bounds.W, H: bounds.H}
		innerAspect := max(1, bounds.W-8) / max(1, bounds.H-8)
		vp, win := resolveMapViewportAndWindow(localBounds, sceneMemo.Peek(), expanded, cam, proj)
		sens := 0.008
		if ev.Precise {
			sens = 0.0045
		}
		scale := float32(math.Exp(float64(-ev.DY) * sens))
		if scale < 0.75 {
			scale = 0.75
		} else if scale > 1.35 {
			scale = 1.35
		}
		cam.Window = zoomMapWindowAt(proj, win, vp, ev.X, ev.Y, scale, innerAspect)
		cam.Manual = true
		if c.Preferences().ReduceMotion {
			cam.LastEditAt = time.Time{}
		} else {
			cam.LastEditAt = c.Now()
		}
		bumpRev(camRevSig)
		container.Repaint()
		return true
	})

	container.Draw(func(pt *ui.Painter, bounds ui.Rect) {
		if bounds.W <= 4 || bounds.H <= 4 {
			return
		}
		localScene := sceneMemo.Peek()
		selectedKey := a.dashboard.selectedMapKey.Peek()
		selectedNodeID := a.dashboard.selectedMapNodeID.Peek()
		hoveredKey := a.dashboard.hoveredMapKey.Peek()
		hoveredNodeID := a.dashboard.hoveredMapNodeID.Peek()
		mapExpanded := a.dashboard.mapExpanded.Peek()
		reduceMotion := pt.ReduceMotion()
		theme := pt.Theme()
		isDark := theme != nil && theme.Dark

		var selectedNode *dashboardMapExitNode
		if selectedNodeID != "" {
			for i := range localScene.Exits {
				if localScene.Exits[i].NodeID == selectedNodeID {
					selectedNode = &localScene.Exits[i]
					break
				}
			}
		}
		var hoveredNode *dashboardMapExitNode
		if hoveredNodeID != "" {
			for i := range localScene.Exits {
				if localScene.Exits[i].NodeID == hoveredNodeID {
					hoveredNode = &localScene.Exits[i]
					break
				}
			}
		}

		now := pt.Now()
		proj := a.dashboardMapProjection()
		vp, win := resolveMapViewportAndWindow(bounds, localScene, expanded, cam, proj)

		// Two-stage basemap rendering: reuse cached GPU bitmap via affine transform during active pan/zoom
		// for 60 fps responsiveness, then re-rasterize crisp 2x Retina coastlines once input settles.
		elapsed := now.Sub(cam.LastEditAt)
		interacting := cam.Dragging || (!cam.LastEditAt.IsZero() && elapsed >= 0 && elapsed < mapBasemapSettleDelay)
		canFastBlit := interacting && cache.bitmap != nil && cache.dark == isDark && cache.proj == proj &&
			cache.w > 0 && cache.h > 0 && cache.vp.W > 1 && cache.vp.H > 1

		ox, oy := projectInWindow(proj, localScene.Origin.Lon, localScene.Origin.Lat, win, vp)
		originPt := [2]float32{ox, oy}

		hasActiveAnimation := localScene.TotalActiveBps > 0 && !reduceMotion && (expanded || !mapExpanded)
		if hasActiveAnimation {
			// Gate live telemetry pulse strictly to 30 fps while traffic is flowing; idle views stay at 0 fps.
			pt.AnimationFrameRate(30)
		}
		phaseSec := float64(now.UnixNano()%60_000_000_000) / 1e9

		pt.Clip(bounds, dsRadiusMD, func() {
			if canFastBlit {
				cachedScreenVP := ui.Rect{
					X: bounds.X + cache.vp.X,
					Y: bounds.Y + cache.vp.Y,
					W: cache.vp.W,
					H: cache.vp.H,
				}
				dest := mapCachedBasemapDestRect(bounds, cachedScreenVP, cache.win, vp, win)
				pt.Image(cache.bitmap, dest, ui.FillBox)
				if !cam.Dragging {
					remaining := mapBasemapSettleDelay - elapsed + 10*time.Millisecond
					if remaining < 10*time.Millisecond {
						remaining = 10 * time.Millisecond
					}
					pt.RepaintAfter(remaining)
				}
			} else if bm := a.ensureMapBasemapBitmap(cache, bounds, vp, win, proj, theme); bm != nil {
				pt.Image(bm, bounds, ui.FillBox)
			}
			// Precompute projected anchor positions and obstacle-avoiding control points for both 1-hop and 2-hop paths.
			clusterPts := make([][2]float32, len(localScene.Clusters))
			relayPts := make([][2]float32, len(localScene.Clusters))
			clusterRelayGeo := make([]telemetry.GeoPoint, len(localScene.Clusters))
			clusterHasRelay := make([]bool, len(localScene.Clusters))
			directCPs := make([][2]float32, len(localScene.Clusters))
			relayCP1s := make([][2]float32, len(localScene.Clusters))
			relayCP2s := make([][2]float32, len(localScene.Clusters))
			for i, cl := range localScene.Clusters {
				tx, ty := projectInWindow(proj, cl.Lon, cl.Lat, win, vp)
				clusterPts[i] = [2]float32{tx, ty}
				rGeo := cl.RelayGeo
				hasR := cl.HasRelay && rGeo.Valid
				// If a specific node in this cluster is selected (or hovered), route through that node's exact relay city.
				focusNd := selectedNode
				if focusNd == nil || focusNd.ClusterKey != cl.Key {
					focusNd = hoveredNode
				}
				if focusNd != nil && focusNd.ClusterKey == cl.Key && focusNd.PlotRelay && focusNd.EntryGeo.Valid {
					rGeo = focusNd.EntryGeo
					hasR = true
				}
				clusterRelayGeo[i] = rGeo
				clusterHasRelay[i] = hasR
				if hasR {
					rx, ry := projectInWindow(proj, rGeo.Lon, rGeo.Lat, win, vp)
					relayPts[i] = [2]float32{rx, ry}
				}
			}
			// Sort cluster indices by stable Key so arc layout and anchor ordering remain invariant
			// across live traffic ticks (localScene.Clusters is sorted by live throughput desc).
			geoOrder := make([]int, len(localScene.Clusters))
			for i := range localScene.Clusters {
				geoOrder[i] = i
			}
			sort.Slice(geoOrder, func(a, b int) bool {
				return localScene.Clusters[geoOrder[a]].Key < localScene.Clusters[geoOrder[b]].Key
			})

			allAnchors := make([][2]float32, 0, 1+len(localScene.Clusters)*2)
			allAnchors = append(allAnchors, originPt)
			for _, i := range geoOrder {
				allAnchors = append(allAnchors, clusterPts[i])
				if clusterHasRelay[i] {
					allAnchors = append(allAnchors, relayPts[i])
				}
			}

			type arcRef struct {
				clusterIdx int
				kind       uint8 // 0: direct, 1: relay leg1, 2: relay leg2
			}
			arcSpecs := make([]mapArcSpec, 0, len(localScene.Clusters)*3)
			arcRefs := make([]arcRef, 0, len(localScene.Clusters)*3)
			defaultCurveDir := func(p0, p1 [2]float32) float32 {
				if p1[1] > p0[1]+18 {
					return -1.0
				}
				return 1.0
			}
			for _, i := range geoOrder {
				cl := localScene.Clusters[i]
				ptCoord := clusterPts[i]
				var activeSelNode *dashboardMapExitNode
				if selectedKey != "" && selectedKey == cl.Key && selectedNode != nil && selectedNode.ClusterKey == cl.Key {
					activeSelNode = selectedNode
				}
				directFocused := selectedKey != "" && selectedKey == cl.Key && (activeSelNode == nil || !activeSelNode.PlotRelay)
				if cl.HasDirectHop || directFocused {
					arcSpecs = append(arcSpecs, mapArcSpec{
						P0:         originPt,
						P1:         ptCoord,
						DefaultDir: defaultCurveDir(originPt, ptCoord),
					})
					arcRefs = append(arcRefs, arcRef{clusterIdx: i, kind: 0})
				} else {
					directCPs[i] = mapArcControlPoint(originPt, ptCoord, defaultCurveDir(originPt, ptCoord))
				}
				if clusterHasRelay[i] {
					rPt := relayPts[i]
					arcSpecs = append(arcSpecs, mapArcSpec{
						P0:         originPt,
						P1:         rPt,
						DefaultDir: defaultCurveDir(originPt, rPt),
					})
					arcRefs = append(arcRefs, arcRef{clusterIdx: i, kind: 1})
					arcSpecs = append(arcSpecs, mapArcSpec{
						P0:         rPt,
						P1:         ptCoord,
						DefaultDir: defaultCurveDir(rPt, ptCoord),
					})
					arcRefs = append(arcRefs, arcRef{clusterIdx: i, kind: 2})
				}
			}
			laidOutCPs := layoutMapArcs(arcSpecs, allAnchors, bounds)
			placedArcs := make([]mapPlacedArc, 0, len(arcSpecs))
			for k, ref := range arcRefs {
				if math.Hypot(float64(arcSpecs[k].P1[0]-arcSpecs[k].P0[0]), float64(arcSpecs[k].P1[1]-arcSpecs[k].P0[1])) >= 4 {
					placedArcs = append(placedArcs, newMapPlacedArc(arcSpecs[k].P0, laidOutCPs[k], arcSpecs[k].P1))
				}
				switch ref.kind {
				case 0:
					directCPs[ref.clusterIdx] = laidOutCPs[k]
				case 1:
					relayCP1s[ref.clusterIdx] = laidOutCPs[k]
				case 2:
					relayCP2s[ref.clusterIdx] = laidOutCPs[k]
				}
			}

			// Helper to compute the crisp focus accent color for a selected cluster or specific exit node.
			focusColorFor := func(cl dashboardMapCluster, nd *dashboardMapExitNode, dl, ul float64) s.Color {
				if (nd != nil && nd.IsBroken) || (nd == nil && cl.AnyBroken) {
					return pal.red
				}
				if (nd != nil && nd.IsWarp) || (nd == nil && cl.IsWarp) {
					return pal.amber
				}
				if dl+ul > 0 && computeMapArcFlowMode(dl, ul).PrimaryUpload {
					return pal.green
				}
				return pal.accent
			}

			// Draw idle trajectories first, then active trajectories, and finally the selected node/cluster path on top.
			drawClusterArc := func(idx int, cl dashboardMapCluster) {
				targetPt := clusterPts[idx]
				tx, ty := targetPt[0], targetPt[1]
				dist := float32(math.Hypot(float64(tx-ox), float64(ty-oy)))
				if dist < 4 {
					return
				}

				isSelCluster := selectedKey != "" && selectedKey == cl.Key
				isHovCluster := hoveredKey != "" && hoveredKey == cl.Key
				hasAnySelection := selectedKey != ""
				isClusterDim := hasAnySelection && !isSelCluster

				// Determine exact per-path focus/hover when a specific exit node is targeted inside a multi-path city.
				var activeSelNode *dashboardMapExitNode
				if isSelCluster && selectedNode != nil && selectedNode.ClusterKey == cl.Key {
					activeSelNode = selectedNode
				}
				var activeHovNode *dashboardMapExitNode
				if isHovCluster && hoveredNode != nil && hoveredNode.ClusterKey == cl.Key {
					activeHovNode = hoveredNode
				}
				directFocused := isSelCluster && (activeSelNode == nil || !activeSelNode.PlotRelay)
				relayFocused := isSelCluster && (activeSelNode == nil || activeSelNode.PlotRelay)
				directHov := isHovCluster && (activeHovNode == nil || !activeHovNode.PlotRelay)
				relayHov := isHovCluster && (activeHovNode == nil || activeHovNode.PlotRelay)
				directDim := isClusterDim || (isSelCluster && activeSelNode != nil && activeSelNode.PlotRelay)
				relayDim := isClusterDim || (isSelCluster && activeSelNode != nil && !activeSelNode.PlotRelay)

				// Neutral precision-instrument track color; reserve blue/green strictly for download/upload flow dots.
				baseTrackCol := pal.textMuted
				if cl.AnyBroken {
					baseTrackCol = pal.red
				} else if cl.IsWarp {
					baseTrackCol = pal.amber
				}

				pathStyle := func(pathRate float64, focused, hovered, dimmed bool, fCol s.Color) (float32, float32, s.Color, bool) {
					pathActive := pathRate > 0
					w := float32(1.2)
					al := float32(0.42)
					if isDark {
						al = 0.46
					}
					col := baseTrackCol
					if pathActive {
						norm := 1.0
						if localScene.MaxClusterRate > 0 {
							norm = math.Min(1.0, pathRate/localScene.MaxClusterRate)
						}
						ratio := float32(math.Sqrt(norm))
						w = 1.5 + ratio*1.9
						al = 0.50 + ratio*0.30
						if cl.AnyBroken || cl.IsWarp {
							al = 0.58 + ratio*0.32
						}
					}
					if focused {
						w = max(2.4, w+0.7)
						col = fCol
						al = 0.96
					} else if hovered && !dimmed {
						w += 0.5
						if !cl.AnyBroken && !cl.IsWarp {
							col = pal.text
						}
						al = float32(math.Min(0.92, float64(al)+0.28))
					} else if dimmed {
						al *= 0.22
					}
					return w, al, col, pathActive
				}

				// Blue (pal.accent) gliding Node -> Origin = Download; Green (pal.green) gliding Origin -> Node = Upload.
				flowDotColor := func(outward bool) s.Color {
					if cl.AnyBroken || (activeSelNode != nil && activeSelNode.IsBroken) {
						return pal.red
					}
					if outward {
						return pal.green
					}
					return pal.accent
				}

				// 1. Direct 1-hop trajectory (Origin -> Exit) whenever this cluster has any single-hop node.
				if cl.HasDirectHop || directFocused {
					dDL, dUL := cl.DirectHopDL, cl.DirectHopUL
					if directFocused && activeSelNode != nil {
						dDL, dUL = activeSelNode.DownloadBps, activeSelNode.UploadBps
					}
					dRate := dDL + dUL
					fCol := focusColorFor(cl, activeSelNode, dDL, dUL)
					w, al, col, pathActive := pathStyle(dRate, directFocused, directHov, directDim, fCol)
					cp := directCPs[idx]

					if directFocused {
						haloPath := new(ui.Path)
						haloPath.MoveTo(ox, oy).QuadTo(cp[0], cp[1], tx, ty).Cap(ui.RoundCap)
						pt.StrokePath(haloPath, w+5.0, fCol.Alpha(0.18))
					}

					arcPath := new(ui.Path)
					arcPath.MoveTo(ox, oy).QuadTo(cp[0], cp[1], tx, ty).Cap(ui.RoundCap)
					if !pathActive && !directFocused {
						arcPath.Dash(0, 4, 3)
					}
					pt.StrokePath(arcPath, w, col.Alpha(al))

					if pathActive && !reduceMotion && !directDim {
						flow := computeMapArcFlowMode(dDL, dUL)
						speed := 0.28 + 0.14*float64(idx%3)/2.0
						phase := float32(math.Mod(phaseSec*speed+float64(idx)*0.21, 1.0))
						dotR := float32(2.45)
						if directFocused || (localScene.MaxClusterRate > 0 && dRate/localScene.MaxClusterRate >= 0.45) {
							dotR = 2.85
						}
						primaryCol := flowDotColor(flow.PrimaryUpload)
						drawDirectionalLightDot(pt, originPt, cp, targetPt, phase, flow.PrimaryUpload, dotR, primaryCol, 0.98)
						if localScene.MaxClusterRate > 0 && dRate/localScene.MaxClusterRate >= 0.45 && dist >= 70 {
							phase2 := float32(math.Mod(float64(phase)+0.5, 1.0))
							drawDirectionalLightDot(pt, originPt, cp, targetPt, phase2, flow.PrimaryUpload, dotR*0.88, primaryCol, 0.85)
						}
						if flow.ShowSecondary {
							secPhase := float32(math.Mod(float64(phase)+0.25, 1.0))
							secCol := flowDotColor(!flow.PrimaryUpload)
							drawDirectionalLightDot(pt, originPt, cp, targetPt, secPhase, !flow.PrimaryUpload, 1.85, secCol, 0.78)
						}
					}
				}

				// 2. Relayed 2-hop trajectory (Origin -> ◇ Relay -> Exit) whenever this cluster has any true relay node.
				if clusterHasRelay[idx] {
					rDL, rUL := cl.RelayHopDL, cl.RelayHopUL
					relayWarp := cl.RelayChainedWarp
					if relayFocused && activeSelNode != nil {
						rDL, rUL = activeSelNode.DownloadBps, activeSelNode.UploadBps
						relayWarp = activeSelNode.ChainedWarp
					}
					rRate := rDL + rUL
					fCol := focusColorFor(cl, activeSelNode, rDL, rUL)
					w, al, col, pathActive := pathStyle(rRate, relayFocused, relayHov, relayDim, fCol)
					rPt := relayPts[idx]
					cp1 := relayCP1s[idx]
					cp2 := relayCP2s[idx]

					leg2Col := col
					if relayWarp && !cl.AnyBroken && !(activeSelNode != nil && activeSelNode.IsBroken) {
						leg2Col = pal.amber
					}

					if relayFocused {
						halo1 := new(ui.Path)
						halo1.MoveTo(ox, oy).QuadTo(cp1[0], cp1[1], rPt[0], rPt[1]).Cap(ui.RoundCap)
						pt.StrokePath(halo1, w+4.6, fCol.Alpha(0.18))
						halo2 := new(ui.Path)
						halo2.MoveTo(rPt[0], rPt[1]).QuadTo(cp2[0], cp2[1], tx, ty).Cap(ui.RoundCap)
						pt.StrokePath(halo2, w+5.0, leg2Col.Alpha(0.20))
					}

					leg1Path := new(ui.Path)
					leg1Path.MoveTo(ox, oy).QuadTo(cp1[0], cp1[1], rPt[0], rPt[1]).Cap(ui.RoundCap)
					if !pathActive && !relayFocused {
						leg1Path.Dash(0, 4, 3)
					}
					pt.StrokePath(leg1Path, max(1.1, w*0.92), col.Alpha(al*0.94))

					leg2Path := new(ui.Path)
					leg2Path.MoveTo(rPt[0], rPt[1]).QuadTo(cp2[0], cp2[1], tx, ty).Cap(ui.RoundCap)
					if !pathActive && !relayFocused {
						leg2Path.Dash(0, 4, 3)
					}
					pt.StrokePath(leg2Path, w, leg2Col.Alpha(al))

					if pathActive && !reduceMotion && !relayDim {
						flow := computeMapArcFlowMode(rDL, rUL)
						speed := 0.28 + 0.14*float64(idx%3)/2.0
						phase := float32(math.Mod(phaseSec*speed+float64(idx)*0.21, 1.0))
						dotR := float32(2.45)
						if relayFocused || (localScene.MaxClusterRate > 0 && rRate/localScene.MaxClusterRate >= 0.45) {
							dotR = 2.85
						}
						primaryCol := flowDotColor(flow.PrimaryUpload)
						drawDirectionalTwoHopLightDot(pt, originPt, cp1, rPt, cp2, targetPt, phase, flow.PrimaryUpload, dotR, primaryCol, 0.98)
						if localScene.MaxClusterRate > 0 && rRate/localScene.MaxClusterRate >= 0.45 && dist >= 70 {
							phase2 := float32(math.Mod(float64(phase)+0.5, 1.0))
							drawDirectionalTwoHopLightDot(pt, originPt, cp1, rPt, cp2, targetPt, phase2, flow.PrimaryUpload, dotR*0.88, primaryCol, 0.85)
						}
						if flow.ShowSecondary {
							secPhase := float32(math.Mod(float64(phase)+0.25, 1.0))
							secCol := flowDotColor(!flow.PrimaryUpload)
							drawDirectionalTwoHopLightDot(pt, originPt, cp1, rPt, cp2, targetPt, secPhase, !flow.PrimaryUpload, 1.85, secCol, 0.78)
						}
					}
				}
			}

			// Semantic zoom LOD: show city names automatically when zoomed in enough (>= 3 DIP/deg),
			// and stay on concise country codes at global overview unless selected or hovered.
			zoomedForCities := vp.W*mapWindowZoomLevel(proj, win)/360.0 >= 3.0
			pendingLabels := make([]mapTextLabel, 0, len(localScene.Clusters)*2+1)

			// Helper to draw an intermediate entry/relay diamond marker (◇) for a 2-hop trajectory.
			drawRelayMarker := func(idx int, cl dashboardMapCluster) {
				if !clusterHasRelay[idx] {
					return
				}
				rGeo := clusterRelayGeo[idx]
				rx, ry := relayPts[idx][0], relayPts[idx][1]
				rate := cl.RelayHopDL + cl.RelayHopUL
				var activeSelNode *dashboardMapExitNode
				if selectedKey != "" && selectedKey == cl.Key && selectedNode != nil && selectedNode.ClusterKey == cl.Key {
					activeSelNode = selectedNode
				}
				var activeHovNode *dashboardMapExitNode
				if hoveredKey != "" && hoveredKey == cl.Key && hoveredNode != nil && hoveredNode.ClusterKey == cl.Key {
					activeHovNode = hoveredNode
				}
				isSel := selectedKey != "" && selectedKey == cl.Key &&
					(activeSelNode == nil || activeSelNode.PlotRelay)
				isHov := hoveredKey != "" && hoveredKey == cl.Key &&
					(activeHovNode == nil || activeHovNode.PlotRelay)
				isDim := selectedKey != "" && !isSel && !isHov

				rDL, rUL := cl.RelayHopDL, cl.RelayHopUL
				if isSel && activeSelNode != nil {
					rDL, rUL = activeSelNode.DownloadBps, activeSelNode.UploadBps
				} else if isHov && activeHovNode != nil {
					rDL, rUL = activeHovNode.DownloadBps, activeHovNode.UploadBps
				}
				relayBroken := cl.AnyBroken
				if !isSel && isHov && activeHovNode != nil {
					relayBroken = activeHovNode.IsBroken
				}
				strokeCol := pal.textMuted
				if isSel {
					strokeCol = focusColorFor(cl, activeSelNode, rDL, rUL)
				} else if relayBroken {
					strokeCol = pal.red
				} else if rate > 0 || isHov {
					strokeCol = pal.text
				}
				rAlpha := float32(0.75)
				diamondR := float32(2.9)
				if isSel || isHov {
					rAlpha = 1.0
					diamondR = 3.6
					ringAlpha := float32(0.35)
					if isSel {
						ringAlpha = 0.45
					}
					pt.StrokePath(new(ui.Path).Circle(rx, ry, 6.2), 1.35, strokeCol.Alpha(ringAlpha))
				} else if rate > 0 {
					rAlpha = 0.96
				}
				if isDim {
					rAlpha *= 0.25
				}
				drawRelayDiamond(pt, rx, ry, diamondR, pal.surface, pal.card, strokeCol.Alpha(rAlpha))
				// Show intermediate relay labels only when traffic is active (or hovered/selected) on both compact and panoramic maps.
				if (rate > 0 || isSel || isHov) && !isDim {
					showCity := isSel || isHov || zoomedForCities
					rLbl := rGeo.CountryCode
					if showCity && rGeo.City != "" {
						rLbl = rGeo.City
					} else if rLbl == "" {
						rLbl = rGeo.City
					}
					if rLbl != "" {
						lblCol := pal.textMuted.Alpha(0.85)
						if isSel {
							lblCol = strokeCol
						} else if isHov {
							lblCol = pal.text
						}
						// Keep relay label priority strictly below landing clusters (20) unless explicitly
						// hovered/selected so activating traffic never overrides a co-located cluster label
						// or displaces existing labels.
						prio := 10
						if isHov {
							prio = 58
						} else if isSel {
							prio = 48
						}
						pendingLabels = append(pendingLabels, mapTextLabel{
							stableKey: "2:" + cl.Key + ":" + clusterKeyForGeo(rGeo, ""),
							priority:  prio,
							ax:        rx,
							ay:        ry,
							padX:      dashboardMapNodeLabelPadX,
							padY:      dashboardMapRelayLabelPadY,
							text:      rLbl,
							size:      9.0,
							col:       lblCol,
							mustShow:  isSel || isHov,
						})
					}
				}
			}

			// Helper to draw a node cluster landing anchor marker (●) and its label.
			directShort := a.catalog().DashboardMapDirectShort()
			drawClusterMarker := func(idx int, cl dashboardMapCluster) {
				tx, ty := clusterPts[idx][0], clusterPts[idx][1]
				var activeSelNode *dashboardMapExitNode
				if selectedKey != "" && selectedKey == cl.Key && selectedNode != nil && selectedNode.ClusterKey == cl.Key {
					activeSelNode = selectedNode
				}
				var activeHovNode *dashboardMapExitNode
				if hoveredKey != "" && hoveredKey == cl.Key && hoveredNode != nil && hoveredNode.ClusterKey == cl.Key {
					activeHovNode = hoveredNode
				}
				rate := cl.totalRate()
				isSel := selectedKey != "" && selectedKey == cl.Key
				isHov := hoveredKey != "" && hoveredKey == cl.Key
				isDim := selectedKey != "" && !isSel && !isHov

				targetNd := activeSelNode
				if !isSel && isHov {
					targetNd = activeHovNode
				}

				selDL, selUL := cl.DownloadBps, cl.UploadBps
				if targetNd != nil {
					selDL, selUL = targetNd.DownloadBps, targetNd.UploadBps
				}
				nodeBroken := cl.AnyBroken
				nodeWarp := cl.IsWarp
				nodeChainedWarp := cl.AnyChainedWarp && !cl.RelayChainedWarp
				if (isSel || isHov) && targetNd != nil {
					nodeBroken = targetNd.IsBroken
					nodeWarp = targetNd.IsWarp
					nodeChainedWarp = targetNd.ChainedWarp && !targetNd.PlotRelay
				}

				col := pal.textMuted
				if isSel {
					col = focusColorFor(cl, targetNd, selDL, selUL)
				} else if nodeBroken {
					col = pal.red
				} else if nodeWarp {
					col = pal.amber
				} else if rate > 0 || isHov {
					col = pal.text
				}

				r := float32(3.4)
				dotAlpha := float32(0.86)
				if rate > 0 || nodeBroken {
					r = 3.9
					dotAlpha = 0.96
				}
				// Crisp surface knockout ring separates every anchor cleanly from nearby trajectories.
				pt.FillPath(new(ui.Path).Circle(tx, ty, r+1.6), pal.surface)
				if rate <= 0 && !nodeBroken && !isDim && !nodeChainedWarp {
					pt.StrokePath(new(ui.Path).Circle(tx, ty, r+1.8), 0.9, col.Alpha(0.32))
				}
				if isSel || isHov {
					r += 0.9
					dotAlpha = 1.0
					ringCol := focusColorFor(cl, targetNd, selDL, selUL)
					if isSel {
						pt.FillPath(new(ui.Path).Circle(tx, ty, r+4.2), ringCol.Alpha(0.16))
						pt.StrokePath(new(ui.Path).Circle(tx, ty, r+3.4), 1.5, ringCol.Alpha(0.88))
					} else {
						pt.StrokePath(new(ui.Path).Circle(tx, ty, r+3.2), 1.35, ringCol.Alpha(0.75))
					}
				} else if isDim {
					dotAlpha *= 0.32
				}
				if nodeChainedWarp && !nodeBroken {
					warpRingAlpha := float32(0.88)
					if isDim {
						warpRingAlpha = 0.28
					}
					pt.StrokePath(new(ui.Path).Circle(tx, ty, r+1.6), 1.4, pal.amber.Alpha(warpRingAlpha))
				}
				pt.FillPath(new(ui.Path).Circle(tx, ty, r), col.Alpha(dotAlpha))

				showStandbyLabel := len(localScene.Clusters) <= 6
				if expanded || isSel || isHov || rate > 0 || nodeBroken || showStandbyLabel {
					showCity := isSel || isHov || zoomedForCities
					lbl := cl.mapLabel(directShort, showCity)
					if lbl != "" {
						lblAlpha := float32(0.92)
						lblBase := pal.text
						if rate <= 0 && !nodeBroken && !isSel && !isHov {
							lblBase = pal.textMuted
							lblAlpha = 0.82
						}
						if isDim {
							lblAlpha = 0.28
						}
						lblCol := lblBase.Alpha(lblAlpha)
						if nodeBroken {
							lblCol = pal.redText.Alpha(lblAlpha)
						}
						// Keep unselected cluster label priority invariant across idle/active traffic states
						// so labels never jump or swap positions when trajectories activate.
						prio := 20
						if isHov {
							prio = 60
						} else if isSel {
							prio = 50
						}
						pendingLabels = append(pendingLabels, mapTextLabel{
							stableKey: "1:" + cl.Key,
							priority:  prio,
							ax:        tx,
							ay:        ty,
							padX:      dashboardMapNodeLabelPadX,
							padY:      dashboardMapNodeLabelPadY,
							text:      lbl,
							size:      9.5,
							col:       lblCol,
							mustShow:  isSel || isHov,
						})
					}
				}
			}

			// Layer 1: Inactive background routes.
			for i, cl := range localScene.Clusters {
				if cl.Key != selectedKey && cl.Key != hoveredKey && cl.totalRate() <= 0 {
					drawClusterArc(i, cl)
				}
			}
			for i, cl := range localScene.Clusters {
				if cl.Key != selectedKey && cl.Key != hoveredKey && cl.totalRate() <= 0 {
					drawRelayMarker(i, cl)
				}
			}
			for i, cl := range localScene.Clusters {
				if cl.Key != selectedKey && cl.Key != hoveredKey && cl.totalRate() <= 0 {
					drawClusterMarker(i, cl)
				}
			}
			// Layer 2: Active background routes.
			for i, cl := range localScene.Clusters {
				if cl.Key != selectedKey && cl.Key != hoveredKey && cl.totalRate() > 0 {
					drawClusterArc(i, cl)
				}
			}
			for i, cl := range localScene.Clusters {
				if cl.Key != selectedKey && cl.Key != hoveredKey && cl.totalRate() > 0 {
					drawRelayMarker(i, cl)
				}
			}
			for i, cl := range localScene.Clusters {
				if cl.Key != selectedKey && cl.Key != hoveredKey && cl.totalRate() > 0 {
					drawClusterMarker(i, cl)
				}
			}
			// Layer 3: Promoted route arcs (selected, then hovered).
			if selectedKey != "" && selectedKey != hoveredKey {
				for i, cl := range localScene.Clusters {
					if cl.Key == selectedKey {
						drawClusterArc(i, cl)
					}
				}
			}
			if hoveredKey != "" {
				for i, cl := range localScene.Clusters {
					if cl.Key == hoveredKey {
						drawClusterArc(i, cl)
					}
				}
			}

			// Layer 4: Origin anchor as a precision hollow bullseye at the user's real city.
			localDL := localScene.DirectDownloadBps + localScene.TailnetDownloadBps
			localUL := localScene.DirectUploadBps + localScene.TailnetUploadBps
			localActive := localDL+localUL > 0
			directFlow := computeMapArcFlowMode(localDL, localUL)
			origSel := selectedKey == dashboardMapOriginDirectKey
			origHov := hoveredKey == dashboardMapOriginDirectKey
			origFlowCol := pal.accent
			if directFlow.PrimaryUpload {
				origFlowCol = pal.green
			}
			origRingCol := pal.text
			if localActive {
				origRingCol = origFlowCol
			}
			pt.FillPath(new(ui.Path).Circle(ox, oy, 5.4), pal.surface)
			if localActive {
				pt.StrokePath(new(ui.Path).Circle(ox, oy, 7.6), 1.5, origFlowCol.Alpha(0.65))
				if hasActiveAnimation {
					pulsePhase := float32(math.Mod(phaseSec*0.85, 1.0))
					var pulseR float32
					if directFlow.PrimaryUpload {
						pulseR = 6.0 + pulsePhase*9.0
					} else {
						pulseR = 15.0 - pulsePhase*9.0
					}
					pulseAlpha := (1.0 - pulsePhase) * 0.55
					pt.StrokePath(new(ui.Path).Circle(ox, oy, pulseR), 1.25, origFlowCol.Alpha(pulseAlpha))
				}
			} else {
				pt.StrokePath(new(ui.Path).Circle(ox, oy, 6.4), 1.0, pal.textMuted.Alpha(0.32))
			}
			if origSel || origHov {
				pt.StrokePath(new(ui.Path).Circle(ox, oy, 9.2), 1.4, origRingCol.Alpha(0.75))
			}
			pt.FillPath(new(ui.Path).Circle(ox, oy, 3.8), pal.card)
			pt.StrokePath(new(ui.Path).Circle(ox, oy, 3.8), 1.8, origRingCol)
			pt.FillPath(new(ui.Path).Circle(ox, oy, 1.4), origRingCol)

			if ox >= bounds.X-6 && ox <= bounds.X+bounds.W+6 && oy >= bounds.Y-6 && oy <= bounds.Y+bounds.H+6 {
				showOriginCity := origSel || origHov || zoomedForCities
				originLabel := localScene.Origin.CountryCode
				if showOriginCity && localScene.Origin.City != "" {
					originLabel = localScene.Origin.City
				} else if originLabel == "" {
					originLabel = localScene.Origin.City
				}
				if originLabel == "" {
					originLabel = "LOC"
				}
				lblCol := pal.textMuted
				if localActive {
					if directFlow.PrimaryUpload {
						lblCol = pal.greenText
					} else {
						lblCol = pal.accentText
					}
				}
				pendingLabels = append(pendingLabels, originMapLabel(ox, oy, originLabel, lblCol, origSel || origHov))
			}

			// Layer 5: Promoted route markers (selected, then hovered).
			if selectedKey != "" && selectedKey != hoveredKey {
				for i, cl := range localScene.Clusters {
					if cl.Key == selectedKey {
						drawRelayMarker(i, cl)
						drawClusterMarker(i, cl)
					}
				}
			}
			if hoveredKey != "" {
				for i, cl := range localScene.Clusters {
					if cl.Key == hoveredKey {
						drawRelayMarker(i, cl)
						drawClusterMarker(i, cl)
					}
				}
			}

			// Layer 6: Priority collision-free label pass.
			placedLabels := layoutMapLabels(pendingLabels, allAnchors, placedArcs, bounds, zoomedForCities, func(text string, size float32) float32 {
				if lay := pt.ShapeText(text, s.FontSize(size), 0); lay != nil && lay.Width > 0 {
					return lay.Width
				}
				return 0
			})
			for _, pl := range placedLabels {
				lay := pt.ShapeText(pl.label.text, s.FontSize(pl.label.size), 0)
				baseline := pl.label.size
				if lay != nil && len(lay.Lines) > 0 {
					baseline = lay.Lines[0].Baseline
				}
				pt.Text(lay, pl.x, pl.y-baseline, pl.label.col)
			}
		})
	})

	type mapVPMemoState struct {
		hasBounds bool
		w, h      float32
		proj      mapProjection
		vp        ui.Rect
		win       mapGeoWindow
		camManual bool
	}
	vpMemo := ui.NewMemo(func() mapVPMemoState {
		sz := sizeReader.Get()
		sc := sceneMemo.Get()
		proj := normalizeMapProjection(a.dashboard.mapProjection.Get())
		_ = camRevSig.Get()
		hasBounds := sz.Width > 4 && sz.Height > 4
		if !hasBounds {
			return mapVPMemoState{proj: proj, win: globalMapWindowFor(proj), camManual: cam.Manual}
		}
		localBounds := ui.Rect{X: 0, Y: 0, W: sz.Width, H: sz.Height}
		vp, win := resolveMapViewportAndWindow(localBounds, sc, expanded, cam, proj)
		return mapVPMemoState{
			hasBounds: true,
			w:         sz.Width,
			h:         sz.Height,
			proj:      proj,
			vp:        vp,
			win:       win,
			camManual: cam.Manual,
		}
	})

	orderedClustersMemo := ui.NewMemoFunc(func() []dashboardMapCluster {
		sc := sceneMemo.Get()
		selKey := a.dashboard.selectedMapKey.Get()
		ordered := make([]dashboardMapCluster, 0, len(sc.Clusters))
		for _, cl := range sc.Clusters {
			if cl.Key != selKey && cl.totalRate() <= 0 {
				ordered = append(ordered, cl)
			}
		}
		for _, cl := range sc.Clusters {
			if cl.Key != selKey && cl.totalRate() > 0 {
				ordered = append(ordered, cl)
			}
		}
		if selKey != "" {
			for _, cl := range sc.Clusters {
				if cl.Key == selKey {
					ordered = append(ordered, cl)
				}
			}
		}
		return ordered
	}, nil)

	// Overlay declarative interactive buttons positioned from reactive container Size so hover/click/tooltip/a11y work natively.
	container.Children(func() {
		// Background gesture layer sits strictly underneath node anchors and floating buttons as a sibling,
		// so drag-to-pan and double-click-to-zoom never intercept button clicks.
		ui.Box().
			Key(keyPrefix+"-gestures").
			Style(
				s.Position(s.Absolute), s.Left(0), s.Right(0), s.Top(0), s.Bottom(0),
				s.Background(s.Transparent),
			).
			OnPointer(func(ev ui.PointerEvent) {
				bounds := container.Bounds()
				if bounds.W <= 4 || bounds.H <= 4 {
					return
				}
				proj := a.dashboardMapProjection()
				localBounds := ui.Rect{X: 0, Y: 0, W: bounds.W, H: bounds.H}
				innerAspect := max(1, bounds.W-8) / max(1, bounds.H-8)
				vp, win := resolveMapViewportAndWindow(localBounds, sceneMemo.Peek(), expanded, cam, proj)
				evTime := c.Now()
				reduceMotion := c.Preferences().ReduceMotion
				switch ev.Kind {
				case ui.PointerPress:
					if ev.Button != 0 {
						return
					}
					if ev.Clicks >= 2 {
						if mapWindowZoomLevel(proj, win) >= 3.4 {
							cam.reset()
						} else {
							cam.Window = zoomMapWindowAt(proj, win, vp, ev.X, ev.Y, 1.65, innerAspect)
							cam.Manual = true
							cam.LastEditAt = time.Time{}
						}
						bumpRev(camRevSig)
						container.Repaint()
						return
					}
					if expanded || (cam.Manual && mapWindowZoomLevel(proj, win) > 1.05) {
						cam.Dragging = true
						cam.DragMoved = false
						cam.DragStartX = ev.X
						cam.DragStartY = ev.Y
						cam.DragStartWin = win
					}
				case ui.PointerMove:
					if cam.Dragging {
						dx := ev.X - cam.DragStartX
						dy := ev.Y - cam.DragStartY
						if !cam.DragMoved && math.Hypot(float64(dx), float64(dy)) >= 4 {
							cam.DragMoved = true
						}
						if cam.DragMoved {
							cam.Window = panMapWindowBy(proj, cam.DragStartWin, vp, dx, dy)
							cam.Manual = true
							if reduceMotion {
								cam.LastEditAt = time.Time{}
							} else {
								cam.LastEditAt = evTime
							}
							bumpRev(camRevSig)
							container.Repaint()
						}
					}
				case ui.PointerRelease:
					if cam.Dragging {
						moved := cam.DragMoved
						cam.Dragging = false
						cam.DragMoved = false
						if moved {
							if reduceMotion {
								cam.LastEditAt = time.Time{}
							} else {
								cam.LastEditAt = evTime
							}
							bumpRev(camRevSig)
							container.Repaint()
						}
					}
				case ui.PointerCancel:
					if cam.Dragging {
						if cam.DragMoved {
							cam.Window = cam.DragStartWin
						}
						cam.Dragging = false
						cam.DragMoved = false
						bumpRev(camRevSig)
						container.Repaint()
					}
				}
			})

		// Interactive hit targets rendered once layout size is known.
		ui.Show(func() bool { return vpMemo.Get().hasBounds }, func() {
			const hitSize float32 = 22

			// Interactive clickable bullseye target on Local Origin.
			origPosMemo := ui.NewMemo(func() struct {
				visible   bool
				left, top float32
			} {
				v := vpMemo.Get()
				if !v.hasBounds {
					return struct {
						visible   bool
						left, top float32
					}{}
				}
				sc := sceneMemo.Get()
				ox, oy := projectInWindow(v.proj, sc.Origin.Lon, sc.Origin.Lat, v.win, v.vp)
				if ox < -12 || ox > v.w+12 || oy < -12 || oy > v.h+12 {
					return struct {
						visible   bool
						left, top float32
					}{}
				}
				return struct {
					visible   bool
					left, top float32
				}{
					visible: true,
					left:    max(0, min(v.w-hitSize, ox-hitSize*0.5)),
					top:     max(0, min(v.h-hitSize, oy-hitSize*0.5)),
				}
			})

			ui.Show(func() bool { return origPosMemo.Get().visible }, func() {
				ui.ButtonBase().
					Key(keyPrefix+"-origin").
					Label(keyPrefix+"-origin").
					Tooltip(func() string {
						return formatOriginMapTooltip(sceneMemo.Get(), locales.Current())
					}).
					Style(
						s.Position(s.Absolute),
						s.Left(func() s.Length { return s.Px(origPosMemo.Get().left) }),
						s.Top(func() s.Length { return s.Px(origPosMemo.Get().top) }),
						s.Width(hitSize), s.Height(hitSize),
						s.Radius(dsRadiusPill), s.Background(s.Transparent),
					).
					OnHover(func(in bool) {
						if in {
							a.setDashboardHoveredMap(dashboardMapOriginDirectKey, "")
						} else if a.dashboard.hoveredMapKey.Peek() == dashboardMapOriginDirectKey {
							a.setDashboardHoveredMap("", "")
						}
					}).
					OnClick(func() {
						if a.dashboard.selectedMapKey.Peek() == dashboardMapOriginDirectKey {
							a.setDashboardSelectedMap("", "")
						} else {
							a.setDashboardSelectedMap(dashboardMapOriginDirectKey, "")
							a.setDashboardSelectedLane("")
						}
					})
			})

			// Interactive clickable targets for each geographic cluster.
			ui.ForStore(orderedClustersMemo, func(cl dashboardMapCluster) string { return cl.Key }, func(clStore *ui.Store[dashboardMapCluster]) {
				clKey := clStore.Peek().Key
				btnLabel := keyPrefix + "-node-" + clKey

				clPosMemo := ui.NewMemo(func() struct {
					visible   bool
					left, top float32
				} {
					v := vpMemo.Get()
					if !v.hasBounds {
						return struct {
							visible   bool
							left, top float32
						}{}
					}
					cur := clStore.Get()
					tx, ty := projectInWindow(v.proj, cur.Lon, cur.Lat, v.win, v.vp)
					if tx < -12 || tx > v.w+12 || ty < -12 || ty > v.h+12 {
						return struct {
							visible   bool
							left, top float32
						}{}
					}
					left := tx - hitSize*0.5
					top := ty - hitSize*0.5
					if left < 0 {
						left = 0
					} else if left > v.w-hitSize {
						left = v.w - hitSize
					}
					if top < 0 {
						top = 0
					} else if top > v.h-hitSize {
						top = v.h - hitSize
					}
					return struct {
						visible   bool
						left, top float32
					}{visible: true, left: left, top: top}
				})

				ui.Show(func() bool { return clPosMemo.Get().visible }, func() {
					ui.ButtonBase().
						Key(btnLabel).
						Label(btnLabel).
						Tooltip(func() string {
							return formatMapClusterTooltip(clStore.Get(), locales.Current())
						}).
						Style(
							s.Position(s.Absolute),
							s.Left(func() s.Length { return s.Px(clPosMemo.Get().left) }),
							s.Top(func() s.Length { return s.Px(clPosMemo.Get().top) }),
							s.Width(hitSize), s.Height(hitSize),
							s.Radius(dsRadiusPill), s.Background(s.Transparent),
						).
						OnHover(func(in bool) {
							if in {
								a.setDashboardHoveredMap(clKey, "")
							} else if a.dashboard.hoveredMapKey.Peek() == clKey && a.dashboard.hoveredMapNodeID.Peek() == "" {
								a.setDashboardHoveredMap("", "")
							}
						}).
						OnClick(func() {
							if a.dashboard.selectedMapKey.Peek() == clKey && a.dashboard.selectedMapNodeID.Peek() == "" {
								a.setDashboardSelectedMap("", "")
							} else {
								a.setDashboardSelectedMap(clKey, "")
								a.setDashboardSelectedLane("")
							}
						})
				})
			})
		})

		// Empty state hint when no geolocated proxy nodes are online yet.
		ui.Show(func() bool { return len(sceneMemo.Get().Clusters) == 0 }, func() {
			ui.Row().
				Style(
					s.Position(s.Absolute), s.Left(0), s.Right(0), s.Top(0), s.Bottom(0),
					s.Align(s.Center), s.Justify(s.Center),
				).
				PassThrough(true).
				Children(func() {
					ui.Row().Style(
						s.Padding(4, 10, 4, 10), s.Radius(dsRadiusSM),
						s.Background(pal.card.Alpha(0.88)),
						s.BorderWidth(1), s.BorderColor(pal.borderSubtle),
					).Children(func() {
						ui.Text(locales.DashboardMapEmptyHint).
							Style(s.FontSize(dsFontCaption), s.TextColor(pal.textMuted), s.NoWrap(true))
					})
				})
		})

		projTooltipFn := func() string {
			cat := locales.Current()
			p := normalizeMapProjection(a.dashboard.mapProjection.Get())
			return cat.DashboardMapProjectionTooltip(mapProjectionLabel(p, cat))
		}

		// Minimal translucent frosted controls floating in the top-right corner of the map canvas.
		if !expanded {
			ui.Row().Key(keyPrefix+"-controls").Style(
				s.Position(s.Absolute), s.Right(8), s.Top(8), s.Align(s.Center), s.Gap(4),
			).Children(func() {
				ui.Show(func() bool { return vpMemo.Get().camManual }, func() {
					mapGlassIconButton(
						"dash-map-compact-fit-btn",
						"btn-dash-map-compact-fit",
						locales.DashboardMapFitView,
						iconFitView,
						nil,
					).OnClick(func() {
						cam.reset()
						bumpRev(camRevSig)
						container.Repaint()
					})
				})
				mapGlassIconButton(
					"dash-map-compact-proj-btn",
					"btn-dash-map-projection",
					projTooltipFn,
					iconGlobe,
					nil,
				).OnClick(func() {
					a.cycleDashboardMapProjection()
				})
				mapGlassIconButton(
					"dash-map-expand-btn",
					"btn-dash-expand-map",
					locales.DashboardMapExpand,
					iconExpand,
					nil,
				).OnClick(func() {
					a.setDashboardMapExpanded(true)
				})
			})
		} else {
			zoomLevelMemo := ui.NewMemo(func() float32 {
				v := vpMemo.Get()
				return mapWindowZoomLevel(v.proj, v.win)
			})
			canZoomInFn := func() bool { return zoomLevelMemo.Get() < 4.45 }
			canZoomOutFn := func() bool {
				v := vpMemo.Get()
				return v.win != globalMapWindowFor(v.proj)
			}

			fitTooltipFn := func() string {
				cat := locales.Current()
				v := vpMemo.Get()
				gw := globalMapWindowFor(v.proj)
				innerAspect := gw.spanX() / gw.spanY()
				if v.hasBounds {
					innerAspect = max(1, v.w-8) / max(1, v.h-8)
				}
				focusWin, hasFocusTarget := computeFocusPathMapWindow(
					v.proj,
					sceneMemo.Get(),
					a.dashboard.selectedMapKey.Get(),
					a.dashboard.selectedMapNodeID.Get(),
					innerAspect,
				)
				if hasFocusTarget && !mapWindowApproxEqual(v.proj, v.win, focusWin) {
					return cat.DashboardMapFocusSelected()
				}
				if v.camManual {
					return cat.DashboardMapFitView()
				}
				if v.win != gw {
					return cat.DashboardMapResetGlobal()
				}
				return cat.DashboardMapFitView()
			}

			ui.Row().Key(keyPrefix+"-controls").Style(
				s.Position(s.Absolute), s.Right(10), s.Top(10), s.Align(s.Center), s.Gap(4),
			).Children(func() {
				ui.ButtonBase().
					Key("dash-map-exp-proj-pill").
					Label("btn-dash-map-exp-projection").
					Tooltip(projTooltipFn).
					Material(glass.Blur{Radius: 8}).
					Style(
						s.Height(26), s.Padding(0, 8, 0, 7), s.Radius(dsRadiusSM),
						s.Align(s.Center), s.Justify(s.Center),
						s.Background(pal.card.Alpha(0.68)),
						s.BorderWidth(1), s.BorderColor(pal.border.Alpha(0.70)),
						s.Hover(s.Background(pal.card.Alpha(0.88)), s.BorderColor(pal.border)),
						s.Pressed(s.Background(pal.elevated.Alpha(0.90)), s.BorderColor(pal.border)),
					).
					OnClick(func() {
						a.cycleDashboardMapProjection()
					}).
					Children(func() {
						ui.Row().Style(s.Align(s.Center), s.Gap(4)).Children(func() {
							ui.Icon(iconGlobe).Style(s.Width(12), s.Height(12), s.TextColor(pal.textMuted))
							ui.Text(func() string {
								cat := locales.Current()
								p := normalizeMapProjection(a.dashboard.mapProjection.Get())
								return mapProjectionLabel(p, cat)
							}).Style(s.FontSize(10.5), s.FontWeight(s.Semibold), s.TextColor(pal.textMuted), s.NoWrap(true))
						})
					})

				ui.Show(func() bool { return zoomLevelMemo.Get() > 1.05 }, func() {
					ui.ButtonBase().
						Key("dash-map-exp-zoom-pill").
						Label("btn-dash-map-zoom-reset").
						Tooltip(locales.DashboardMapFitView).
						Material(glass.Blur{Radius: 8}).
						Style(
							s.Height(26), s.Padding(0, 8, 0, 8), s.Radius(dsRadiusSM),
							s.Align(s.Center), s.Justify(s.Center),
							s.Background(pal.card.Alpha(0.68)),
							s.BorderWidth(1), s.BorderColor(pal.border.Alpha(0.70)),
							s.Hover(s.Background(pal.card.Alpha(0.88)), s.BorderColor(pal.border)),
							s.Pressed(s.Background(pal.elevated.Alpha(0.90)), s.BorderColor(pal.border)),
						).
						OnClick(func() {
							cam.reset()
							bumpRev(camRevSig)
							container.Repaint()
						}).
						Children(func() {
							ui.Text(func() string { return fmt.Sprintf("%.1f×", zoomLevelMemo.Get()) }).
								Style(s.Font("monospace"), s.FontSize(10.5), s.FontWeight(s.Semibold), s.FontFeatures("tnum"), s.TextColor(pal.textMuted), s.NoWrap(true))
						})
				})

				mapGlassIconButton(
					"dash-map-exp-zoom-in",
					"btn-dash-map-zoom-in",
					locales.DashboardMapZoomIn,
					iconPlus,
					func() bool { return !canZoomInFn() },
				).OnClick(func() {
					v := vpMemo.Peek()
					if !v.hasBounds || mapWindowZoomLevel(v.proj, v.win) >= 4.45 {
						return
					}
					innerAspect := max(1, v.w-8) / max(1, v.h-8)
					centerX := v.vp.X + v.vp.W*0.5
					centerY := v.vp.Y + v.vp.H*0.5
					cam.Window = zoomMapWindowAt(v.proj, v.win, v.vp, centerX, centerY, 1.45, innerAspect)
					cam.Manual = true
					cam.LastEditAt = time.Time{}
					bumpRev(camRevSig)
					container.Repaint()
				})

				mapGlassIconButton(
					"dash-map-exp-zoom-out",
					"btn-dash-map-zoom-out",
					locales.DashboardMapZoomOut,
					iconMinus,
					func() bool { return !canZoomOutFn() },
				).OnClick(func() {
					v := vpMemo.Peek()
					if !v.hasBounds || v.win == globalMapWindowFor(v.proj) {
						return
					}
					innerAspect := max(1, v.w-8) / max(1, v.h-8)
					centerX := v.vp.X + v.vp.W*0.5
					centerY := v.vp.Y + v.vp.H*0.5
					cam.Window = zoomMapWindowAt(v.proj, v.win, v.vp, centerX, centerY, 1.0/1.45, innerAspect)
					cam.Manual = true
					cam.LastEditAt = time.Time{}
					bumpRev(camRevSig)
					container.Repaint()
				})

				mapGlassIconButton(
					"dash-map-exp-fit",
					"btn-dash-map-fit",
					fitTooltipFn,
					iconFitView,
					nil,
				).OnClick(func() {
					v := vpMemo.Peek()
					gw := globalMapWindowFor(v.proj)
					innerAspect := gw.spanX() / gw.spanY()
					if v.hasBounds {
						innerAspect = max(1, v.w-8) / max(1, v.h-8)
					}
					focusWin, hasFocusTarget := computeFocusPathMapWindow(
						v.proj,
						sceneMemo.Peek(),
						a.dashboard.selectedMapKey.Peek(),
						a.dashboard.selectedMapNodeID.Peek(),
						innerAspect,
					)
					if hasFocusTarget && !mapWindowApproxEqual(v.proj, v.win, focusWin) {
						cam.Manual = true
						cam.Window = focusWin
						cam.LastEditAt = time.Time{}
					} else if cam.Manual {
						cam.reset()
					} else if v.win != gw {
						cam.Manual = true
						cam.Window = gw
						cam.LastEditAt = time.Time{}
					} else {
						cam.reset()
					}
					bumpRev(camRevSig)
					container.Repaint()
				})
			})
		}

		// Minimal bottom-left precision legend strictly aligned with Overview flow colors.
		hasAnyRelayMemo := ui.NewMemo(func() bool {
			sc := sceneMemo.Get()
			for _, cl := range sc.Clusters {
				if cl.HasRelay && cl.RelayGeo.Valid {
					return true
				}
			}
			for _, nd := range sc.Exits {
				if nd.PlotRelay && nd.EntryGeo.Valid {
					return true
				}
			}
			return false
		})

		ui.Row().
			Style(
				s.Position(s.Absolute), s.Left(8), s.Bottom(6),
				s.Padding(2, 7, 2, 7), s.Radius(dsRadiusXS),
				s.Background(pal.card.Alpha(0.88)),
				s.BorderWidth(1), s.BorderColor(pal.borderSubtle.Alpha(0.75)),
				s.Align(s.Center), s.Gap(8),
			).
			PassThrough(true).
			Children(func() {
				mapOriginLegendItem(locales.DashboardMapLegendOrigin)
				ui.Show(hasAnyRelayMemo.Get, func() {
					mapRelayLegendItem(locales.DashboardMapLegendRelay)
				})
				mapLegendItem(pal.accent, locales.DashboardSpeedDownload, pal.textDim)
				mapLegendItem(pal.green, locales.DashboardSpeedUpload, pal.textDim)
				mapLegendItem(pal.amber, locales.DashboardMapLegendWarp, pal.textDim)
				mapLegendItem(pal.red, locales.DashboardMapLegendFault, pal.textDim)
			})
	})
}

func mapGlassIconButton(key, label string, tooltip func() string, icon *ui.SVG, disabled func() bool) ui.Element {
	btn := ui.ButtonBase().
		Key(key).
		Label(label).
		Tooltip(tooltip).
		Material(glass.Blur{Radius: 8}).
		Style(
			s.Width(26), s.Height(26), s.Radius(dsRadiusSM),
			s.Align(s.Center), s.Justify(s.Center),
			s.Background(pal.card.Alpha(0.68)),
			s.BorderWidth(1), s.BorderColor(pal.border.Alpha(0.70)),
			s.Hover(s.Background(pal.card.Alpha(0.88)), s.BorderColor(pal.border)),
			s.Pressed(s.Background(pal.elevated.Alpha(0.90)), s.BorderColor(pal.border)),
		)
	if disabled != nil {
		btn.AccessDisabled(disabled).Style(
			s.Background(func() s.Color {
				if disabled() {
					return pal.card.Alpha(0.45)
				}
				return pal.card.Alpha(0.68)
			}),
			s.BorderColor(func() s.Color {
				if disabled() {
					return pal.borderSubtle.Alpha(0.55)
				}
				return pal.border.Alpha(0.70)
			}),
		)
		btn.Children(func() {
			ui.Icon(icon).Style(
				s.Width(13), s.Height(13),
				s.TextColor(func() s.Color {
					if disabled() {
						return pal.textDim.Alpha(0.45)
					}
					return pal.textMuted
				}),
			)
		})
	} else {
		btn.Children(func() {
			ui.Icon(icon).Style(s.Width(13), s.Height(13), s.TextColor(pal.textMuted))
		})
	}
	return btn
}

func mapOriginLegendItem(label func() string) {
	ui.Row().Style(s.Align(s.Center), s.Gap(4)).Children(func() {
		ui.Box().Style(s.Width(6), s.Height(6), s.Radius(dsRadiusPill), s.Background(pal.card), s.BorderWidth(1.5), s.BorderColor(pal.text))
		ui.Text(label).Style(s.FontSize(9.5), s.TextColor(pal.textDim), s.NoWrap(true))
	})
}

func mapRelayLegendItem(label func() string) {
	ui.Row().Style(s.Align(s.Center), s.Gap(4)).Children(func() {
		ui.Box().Style(s.Width(8), s.Height(8)).Draw(func(pt *ui.Painter, b ui.Rect) {
			cx := b.X + b.W*0.5
			cy := b.Y + b.H*0.5
			dm := new(ui.Path)
			dm.MoveTo(cx, cy-2.8).LineTo(cx+2.8, cy).LineTo(cx, cy+2.8).LineTo(cx-2.8, cy).Close()
			pt.FillPath(dm, pal.card)
			pt.StrokePath(dm, 1.3, pal.textMuted)
		})
		ui.Text(label).Style(s.FontSize(9.5), s.TextColor(pal.textDim), s.NoWrap(true))
	})
}

func mapLegendItem(dotCol s.Color, label func() string, textCol s.Color) {
	ui.Row().Style(s.Align(s.Center), s.Gap(4)).Children(func() {
		ui.Box().Style(s.Width(5), s.Height(5), s.Radius(dsRadiusPill), s.Background(dotCol))
		ui.Text(label).Style(s.FontSize(9.5), s.TextColor(textCol), s.NoWrap(true))
	})
}

func dedupeSortedStrings(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(in))
	out := make([]string, 0, len(in))
	for _, s := range in {
		if s == "" {
			continue
		}
		if _, ok := seen[s]; ok {
			continue
		}
		seen[s] = struct{}{}
		out = append(out, s)
	}
	sort.Strings(out)
	return out
}

func formatOriginMapTooltip(scene dashboardMapScene, cat interface {
	DashboardMapOriginTooltip(region string) string
	DashboardLaneDirect() string
	DashboardLaneTailnet() string
	DashboardMapActiveConns(count int) string
}) string {
	originRegion := scene.Origin.CountryCode
	if scene.Origin.City != "" && scene.Origin.CountryCode != "" {
		originRegion = scene.Origin.City + " · " + scene.Origin.CountryCode
	} else if scene.Origin.City != "" {
		originRegion = scene.Origin.City
	} else if originRegion == "" {
		originRegion = "LOCAL"
	}
	parts := []string{cat.DashboardMapOriginTooltip(originRegion)}
	if scene.DirectRateBps > 0 {
		parts = append(parts, fmt.Sprintf("%s ↓ %s  ↑ %s", cat.DashboardLaneDirect(), formatRateCompact(scene.DirectDownloadBps), formatRateCompact(scene.DirectUploadBps)))
	}
	if scene.DirectConns > 0 {
		parts = append(parts, cat.DashboardMapActiveConns(int(scene.DirectConns)))
	}
	if scene.TailnetRateBps > 0 {
		parts = append(parts, fmt.Sprintf("%s %s", cat.DashboardLaneTailnet(), formatRateCompact(scene.TailnetRateBps)))
	}
	return strings.Join(parts, " · ")
}

func formatMapClusterTooltip(cl dashboardMapCluster, cat interface {
	DashboardMapIdleStatus() string
	DashboardMapFaultStatus() string
	DashboardMapActiveConns(count int) string
}) string {
	title := cl.displayName()
	warpInTitle := false
	if len(cl.Nodes) > 0 {
		primary := cl.Nodes[0]
		if primary.ChainedWarp || primary.IsWarp {
			title = primary.locationLabel()
			warpInTitle = true
		} else if primary.HasRelay && primary.EntryGeo.Valid {
			if entryLbl := formatGeoShort(primary.EntryGeo); entryLbl != "" {
				title = fmt.Sprintf("%s → %s", entryLbl, title)
			}
		}
	}
	parts := []string{title}
	if cl.Colo != "" {
		parts = append(parts, cl.Colo)
	}
	if cl.AnyBroken {
		parts = append(parts, cat.DashboardMapFaultStatus())
	}
	if cl.totalRate() > 0 {
		parts = append(parts, fmt.Sprintf("↓ %s  ↑ %s", formatRateCompact(cl.DownloadBps), formatRateCompact(cl.UploadBps)))
	} else {
		parts = append(parts, cat.DashboardMapIdleStatus())
	}
	if cl.HasEWMA && cl.BestEWMAMs > 0 {
		parts = append(parts, fmt.Sprintf("%d ms", cl.BestEWMAMs))
	}
	if cl.ActiveConns > 0 {
		parts = append(parts, cat.DashboardMapActiveConns(int(cl.ActiveConns)))
	}
	if cl.AnyChainedWarp && !warpInTitle {
		cityShort := cl.City
		if cityShort == "" {
			cityShort = cl.CountryCode
		}
		if cityShort != "" {
			parts = append(parts, fmt.Sprintf("→ %s (WARP)", cityShort))
		} else {
			parts = append(parts, "→ WARP")
		}
	}
	if len(cl.Nodes) > 0 {
		// Prioritize currently active traffic nodes in the tooltip instead of hiding them behind idle nodes.
		var activeLabels []string
		idleCount := 0
		for _, nd := range cl.Nodes {
			if nd.totalRate() > 0 || nd.ActiveConns > 0 {
				if nd.totalRate() > 0 && len(cl.Nodes) > 1 {
					activeLabels = append(activeLabels, fmt.Sprintf("%s (%s)", nd.Name, formatRateCompact(nd.totalRate())))
				} else {
					activeLabels = append(activeLabels, nd.Name)
				}
			} else {
				idleCount++
			}
		}
		if len(activeLabels) > 0 {
			summary := strings.Join(activeLabels, ", ")
			if len(activeLabels) > 3 {
				summary = fmt.Sprintf("%s +%d", strings.Join(activeLabels[:3], ", "), len(activeLabels)-3)
			}
			if idleCount > 0 {
				summary = fmt.Sprintf("%s (+%d %s)", summary, idleCount, cat.DashboardMapIdleStatus())
			}
			parts = append(parts, summary)
		} else {
			standbyNames := make([]string, 0, min(3, len(cl.Nodes)))
			for i := 0; i < len(cl.Nodes) && i < 3; i++ {
				standbyNames = append(standbyNames, cl.Nodes[i].Name)
			}
			summary := strings.Join(standbyNames, ", ")
			if len(cl.Nodes) > 3 {
				summary = fmt.Sprintf("%s +%d", summary, len(cl.Nodes)-3)
			}
			parts = append(parts, summary)
		}
	} else if len(cl.NodeNames) > 0 {
		summary := strings.Join(cl.NodeNames, ", ")
		if len(cl.NodeNames) > 3 {
			summary = fmt.Sprintf("%s +%d", strings.Join(cl.NodeNames[:3], ", "), len(cl.NodeNames)-3)
		}
		parts = append(parts, summary)
	}
	return strings.Join(parts, " · ")
}

// renderDashboardExpandedMapOverlay renders UX 3: the full-workspace panoramic trajectory map
// paired with a live scrollable Active Exits panel, dismissible via Escape or backdrop click.
func (a *app) renderDashboardExpandedMapOverlay(
	dashMemo *ui.Memo[dashboardPageSnapshot],
	sceneMemo *ui.Memo[dashboardMapScene],
) {
	ui.Show(a.dashboard.mapExpanded.Get, func() {
		ui.Overlay(func() {
			ui.Box().
				Key("dash-map-expand-backdrop").
				Style(
					s.Position(s.Absolute), s.Top(0), s.Left(0), s.Right(0), s.Bottom(0),
					s.Background(pal.drawerBackdrop(false)),
					s.Enter(s.Opacity(0)),
					s.Exit(s.Opacity(0)),
					ui.Animate(dsDrawerTransition),
				).
				OnClick(func() {
					a.setDashboardMapExpanded(false)
				})

			ui.Column().
				Key("dash-map-expand-wrap").
				Style(
					s.Position(s.Absolute), s.Top(52), s.Right(18), s.Bottom(18),
					s.Left(func() s.Length {
						if a.sig.sidebarCollapsed.Get() {
							return s.Px(74)
						}
						return s.Px(208)
					}),
					s.Align(s.Stretch),
				).
				PassThrough(true).
				Children(func() {
					panel := ui.Column().
						Key("dash-map-expand-panel").
						Style(
							s.Grow(1), s.Width(s.Fill), s.Height(s.Fill), s.MinHeight(0),
							s.Padding(14, 16, 14, 16), s.Gap(10),
							s.Radius(dsRadiusLG), s.Background(pal.card),
							s.BorderWidth(1), s.BorderColor(pal.border),
							s.Shadow(pal.popoverShadow()),
							s.Enter(s.Opacity(0), s.Y(-8)),
							s.Exit(s.Opacity(0), s.Y(-8)),
							ui.Animate(dsDrawerTransition),
						).
						Modal().
						OverlayShortcut(0, ui.KeyEscape, func() {
							a.setDashboardMapExpanded(false)
						})

					panel.Children(func() {
						// Panoramic Header
						ui.Row().Style(s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(8), s.NoShrink(true)).Children(func() {
							ui.Row().Style(s.Align(s.Center), s.Gap(10), s.MinWidth(0), s.Shrink(1)).Children(func() {
								ui.Text(locales.DashboardMapExpandedTitle).
									Style(s.FontSize(dsFontSectionTitle), s.FontWeight(s.Semibold), s.TextColor(pal.text), s.NoWrap(true))
								ui.Box().Style(s.Width(1), s.Height(12), s.Background(pal.borderSubtle), s.NoShrink(true))
								ui.Text(func() string {
									snap := dashMemo.Get().speedSnap
									return fmt.Sprintf("↓ %s · ↑ %s · %s",
										formatRateCompact(snap.CurrentDownloadBps),
										formatRateCompact(snap.CurrentUploadBps),
										locales.DashboardHeaderActiveConns(int(snap.ActiveConns)),
									)
								}).Style(
									s.Font("monospace"), s.FontSize(dsFontCaption), s.FontFeatures("tnum"),
									s.TextColor(pal.textMuted), s.SingleLine(true), s.Ellipsis("…"),
								)
							})

							ui.Row().Style(s.Align(s.Center), s.Gap(8), s.NoShrink(true)).Children(func() {
								ui.Show(func() bool { return a.dashboard.selectedMapKey.Get() != "" }, func() {
									dashboardLinkButton("btn-dash-clear-lane", locales.DashboardClearFilter).
										Key("dash-map-exp-clear").
										OnClick(func() { a.setDashboardSelectedMap("", "") })
								})
								dashboardLinkButton("btn-dash-close-map-expand", locales.DashboardMapCollapse).
									Key("dash-map-exp-close").
									OnClick(func() { a.setDashboardMapExpanded(false) })
							})
						})

						// Body: Wide Interactive World Map | 236px Active Exits Panel
						ui.Row().Style(s.Grow(1), s.Width(s.Fill), s.Height(s.Fill), s.MinHeight(0), s.Gap(12), s.Align(s.Stretch)).Children(func() {
							a.renderDashboardTrajectoryMap(sceneMemo, true)
							a.renderDashboardMapExitsPanel(sceneMemo)
						})
					})
				})
		})
	})
}

func mapExitBandwidthPct(rate, maxRate float64) float32 {
	if rate <= 0 || maxRate <= 0 {
		return 0
	}
	pct := float32(rate / maxRate * 100.0)
	if pct < 6 {
		return 6
	}
	if pct > 100 {
		return 100
	}
	return pct
}

func (a *app) renderDashboardMapExitsPanel(sceneMemo *ui.Memo[dashboardMapScene]) {
	exitsMemo := ui.NewMemoFunc(func() []dashboardMapExitNode {
		sc := sceneMemo.Get()
		hovered := a.dashboard != nil && a.dashboard.mapExitsHovered.Get()
		if a.dashboard == nil || a.dashboard.exitOrder == nil {
			return sc.Exits
		}
		return a.dashboard.exitOrder.applyHoverFreeze(sc.Exits, hovered)
	}, nil)

	activeExitsMemo := ui.NewMemoFunc(func() []dashboardMapExitNode {
		all := exitsMemo.Get()
		out := make([]dashboardMapExitNode, 0, len(all))
		for _, nd := range all {
			if nd.IsActiveTier {
				out = append(out, nd)
			}
		}
		return out
	}, nil)

	standbyExitsMemo := ui.NewMemoFunc(func() []dashboardMapExitNode {
		all := exitsMemo.Get()
		out := make([]dashboardMapExitNode, 0, len(all))
		for _, nd := range all {
			if !nd.IsActiveTier {
				out = append(out, nd)
			}
		}
		return out
	}, nil)

	activeCountFn := func() int {
		sc := sceneMemo.Get()
		n := len(activeExitsMemo.Get())
		if sc.DirectRateBps > 0 || sc.DirectConns > 0 {
			n++
		}
		if sc.TailnetRateBps > 0 || sc.TailnetConns > 0 {
			n++
		}
		return n
	}

	showBothTiersFn := func() bool {
		return activeCountFn() > 0 && len(standbyExitsMemo.Get()) > 0
	}

	ui.Column().
		Key("dash-map-exits-panel").
		Label("dash-map-exits-panel").
		Style(
			s.Width(236), s.NoShrink(true), s.Height(s.Fill), s.MinHeight(0),
			s.Padding(10, 12, 10, 12), s.Radius(dsRadiusMD),
			s.Background(pal.surface), s.BorderWidth(1), s.BorderColor(pal.borderSubtle),
			s.Gap(8),
		).
		OnHover(func(in bool) {
			if a.dashboard != nil {
				a.dashboard.mapExitsHovered.Set(in)
			}
		}).
		Children(func() {
			ui.Row().Style(s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(6), s.NoShrink(true)).Children(func() {
				ui.Text(locales.DashboardMapExitsTitle).
					Style(s.FontSize(dsFontBody), s.FontWeight(s.Semibold), s.TextColor(pal.text), s.NoWrap(true))
				ui.Text(func() string {
					return fmt.Sprintf("%d", activeCountFn()+len(standbyExitsMemo.Get()))
				}).Style(s.Font("monospace"), s.FontSize(dsFontCaption), s.FontFeatures("tnum"), s.TextColor(pal.textDim), s.NoWrap(true))
			})

			ui.ScrollView().
				Key("dash-map-exits-scroll").
				TrackScroll(a.dashboard.mapExitsScroll).
				Style(s.Grow(1), s.Width(s.Fill), s.Height(s.Fill), s.MinHeight(0)).
				Children(func() {
					ui.Column().Style(s.Width(s.Fill), s.Gap(5)).Children(func() {
						ui.Show(func() bool {
							sc := sceneMemo.Get()
							return len(sc.Exits) == 0 && sc.DirectRateBps <= 0 && sc.TailnetRateBps <= 0
						}, func() {
							ui.Text(locales.DashboardMapEmptyHint).
								Style(s.FontSize(dsFontCaption), s.TextColor(pal.textDim))
						})

						ui.Show(showBothTiersFn, func() {
							ui.Row().
								Key("dash-map-exits-active-divider").
								Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(6), s.Padding(0, 2, 1, 2)).
								Children(func() {
									ui.Text(locales.DashboardMapActiveStatus).
										Style(s.FontSize(dsFontMicro), s.FontWeight(s.Medium), s.TextColor(pal.textMuted), s.NoWrap(true))
									ui.Box().Style(s.Grow(1), s.Height(1), s.Background(pal.borderSubtle))
									ui.Text(func() string {
										return fmt.Sprintf("%d", activeCountFn())
									}).Style(s.Font("monospace"), s.FontSize(dsFontMicro), s.FontFeatures("tnum"), s.TextColor(pal.textMuted), s.NoWrap(true))
								})
						})

						ui.ForStore(activeExitsMemo, func(nd dashboardMapExitNode) string { return nd.NodeID }, func(ndMemo *ui.Store[dashboardMapExitNode]) {
							a.renderDashboardMapExitRow(ndMemo, sceneMemo, false)
						})

						ui.Show(func() bool {
							sc := sceneMemo.Get()
							return sc.DirectRateBps > 0 || sc.DirectConns > 0
						}, func() {
							a.renderMapLocalExitRow(sceneMemo, false)
						})
						ui.Show(func() bool {
							sc := sceneMemo.Get()
							return sc.TailnetRateBps > 0 || sc.TailnetConns > 0
						}, func() {
							a.renderMapLocalExitRow(sceneMemo, true)
						})

						ui.Show(showBothTiersFn, func() {
							ui.Row().
								Key("dash-map-exits-standby-divider").
								Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(6), s.Padding(4, 2, 1, 2)).
								Children(func() {
									ui.Text(locales.DashboardMapIdleStatus).
										Style(s.FontSize(dsFontMicro), s.FontWeight(s.Medium), s.TextColor(pal.textDim), s.NoWrap(true))
									ui.Box().Style(s.Grow(1), s.Height(1), s.Background(pal.borderSubtle))
									ui.Text(func() string {
										return fmt.Sprintf("%d", len(standbyExitsMemo.Get()))
									}).Style(s.Font("monospace"), s.FontSize(dsFontMicro), s.FontFeatures("tnum"), s.TextColor(pal.textDim), s.NoWrap(true))
								})
						})

						ui.ForStore(standbyExitsMemo, func(nd dashboardMapExitNode) string { return nd.NodeID }, func(ndMemo *ui.Store[dashboardMapExitNode]) {
							a.renderDashboardMapExitRow(ndMemo, sceneMemo, true)
						})
					})
				})
		})
}

func (a *app) renderDashboardMapExitRow(ndMemo *ui.Store[dashboardMapExitNode], sceneMemo *ui.Memo[dashboardMapScene], standby bool) {
	nodeID := ndMemo.Peek().NodeID
	rowHovered := ui.NewSignal(false)

	isSelFn := func() bool {
		selNode := a.dashboard.selectedMapNodeID.Get()
		selKey := a.dashboard.selectedMapKey.Get()
		cur := ndMemo.Get()
		return selNode == nodeID || (selNode == "" && selKey == cur.ClusterKey)
	}

	ui.ButtonBase().
		Key("dash-map-exit-"+nodeID).
		Label("dash-map-exit-"+nodeID).
		Style(
			styleDashMapExitRow,
			s.When(isSelFn, styleDashMapExitRowSelected),
			s.Opacity(func() float32 {
				if standby && !isSelFn() && !rowHovered.Get() {
					return 0.72
				}
				return 1.0
			}),
		).
		OnHover(func(in bool) {
			rowHovered.Set(in)
			cur := ndMemo.Peek()
			if in {
				a.setDashboardHoveredMap(cur.ClusterKey, nodeID)
			} else if a.dashboard.hoveredMapNodeID.Peek() == nodeID {
				a.setDashboardHoveredMap("", "")
			}
		}).
		OnClick(func() {
			cur := ndMemo.Peek()
			if a.dashboard.selectedMapNodeID.Peek() == nodeID {
				a.setDashboardSelectedMap("", "")
			} else {
				a.setDashboardSelectedMap(cur.ClusterKey, nodeID)
				a.setDashboardSelectedLane("")
			}
		}).
		Children(func() {
			// Subtle proportional throughput fill wash conveys live traffic share without reordering rows.
			ui.Box().
				Style(
					s.Position(s.Absolute), s.Top(0), s.Bottom(0), s.Left(0),
					s.Width(func() s.Length {
						cur := ndMemo.Get()
						return s.Percent(mapExitBandwidthPct(cur.totalRate(), sceneMemo.Get().MaxExitRate))
					}),
					s.Background(func() s.Color {
						cur := ndMemo.Get()
						if cur.totalRate() <= 0 {
							return s.Color{}
						}
						if cur.IsBroken {
							return pal.red.Alpha(0.11)
						}
						if computeMapArcFlowMode(cur.DownloadBps, cur.UploadBps).PrimaryUpload {
							return pal.green.Alpha(0.10)
						}
						return pal.accent.Alpha(0.10)
					}),
				).
				PassThrough(true)

			ui.Column().Style(s.Width(s.Fill), s.Padding(7, 8, 7, 8), s.Gap(3)).Children(func() {
				ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(6)).Children(func() {
					ui.Row().Style(s.Align(s.Center), s.Gap(6), s.MinWidth(0), s.Shrink(1)).Children(func() {
						ui.DynamicOn(func() string { return ndMemo.Get().CountryCode }, func(cc string) {
							renderDashboardRegionBadge(cc)
						})
						ui.Text(func() string { return ndMemo.Get().Name }).
							Style(s.FontSize(dsFontCaption), s.FontWeight(s.Semibold), s.TextColor(pal.text), s.SingleLine(true), s.Ellipsis("…"))
					})
					ui.Text(func() string {
						cur := ndMemo.Get()
						if cur.totalRate() > 0 {
							return formatRateCompact(cur.totalRate())
						}
						return "—"
					}).Style(
						s.Font("monospace"), s.FontSize(dsFontCaption), s.FontWeight(s.Semibold), s.FontFeatures("tnum"),
						s.TextColor(func() s.Color {
							cur := ndMemo.Get()
							if cur.totalRate() <= 0 {
								return pal.textDim
							}
							if cur.IsBroken {
								return pal.redText
							}
							if computeMapArcFlowMode(cur.DownloadBps, cur.UploadBps).PrimaryUpload {
								return pal.greenText
							}
							return pal.accentText
						}),
						s.NoWrap(true), s.NoShrink(true),
					)
				})

				ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(6)).Children(func() {
					ui.Row().Style(s.Align(s.Center), s.Gap(3), s.MinWidth(0), s.Shrink(1)).Children(func() {
						ui.Show(func() bool {
							base, _ := ndMemo.Get().locationParts()
							return base != ""
						}, func() {
							ui.Text(func() string {
								base, _ := ndMemo.Get().locationParts()
								return base
							}).Style(s.FontSize(dsFontMicro), s.TextColor(pal.textMuted), s.SingleLine(true), s.Ellipsis("…"))
						})
						ui.Show(func() bool {
							_, warpHop := ndMemo.Get().locationParts()
							return warpHop != ""
						}, func() {
							ui.Text(func() string {
								_, warpHop := ndMemo.Get().locationParts()
								return warpHop
							}).Style(s.FontSize(dsFontMicro), s.TextColor(pal.amberText), s.SingleLine(true), s.Ellipsis("…"))
						})
					})

					ui.Row().Style(s.Align(s.Center), s.Gap(4), s.NoShrink(true)).Children(func() {
						ui.Show(func() bool { return ndMemo.Get().IsBroken }, func() {
							tagPill(locales.DashboardMapFaultStatus, pal.redText, pal.redBg)
						})
						ui.Show(func() bool {
							cur := ndMemo.Get()
							return cur.HasEWMA && cur.EWMAMs > 0
						}, func() {
							ui.Text(func() string { return fmt.Sprintf("%dms", ndMemo.Get().EWMAMs) }).
								Style(
									s.Font("monospace"), s.FontSize(dsFontMicro), s.FontFeatures("tnum"),
									s.TextColor(func() s.Color { return dashboardLatencyColor(ndMemo.Get().EWMAMs) }),
									s.NoWrap(true),
								)
						})
					})
				})
			})
		})
}

func (a *app) renderMapLocalExitRow(sceneMemo *ui.Memo[dashboardMapScene], isTailnet bool) {
	key := "dash-map-exit-ORIGIN_DIRECT"
	if isTailnet {
		key = "dash-map-exit-TAILNET"
	}

	flowUploadFn := func() bool {
		sc := sceneMemo.Get()
		if isTailnet {
			return computeMapArcFlowMode(sc.TailnetDownloadBps, sc.TailnetUploadBps).PrimaryUpload
		}
		return computeMapArcFlowMode(sc.DirectDownloadBps, sc.DirectUploadBps).PrimaryUpload
	}
	isSelFn := func() bool { return a.dashboard.selectedMapKey.Get() == dashboardMapOriginDirectKey }

	rowHovered := ui.NewSignal(false)
	ui.ButtonBase().
		Key(key).
		Label(key).
		Style(
			s.Width(s.Fill), s.Padding(0), s.Radius(dsRadiusSM), s.Overflow(s.Clip),
			s.BorderWidth(1),
			s.Background(func() s.Color {
				if isSelFn() {
					return pal.accentBg
				}
				if rowHovered.Get() {
					return pal.cardHover
				}
				return pal.card
			}),
			s.BorderColor(func() s.Color {
				if isSelFn() {
					if flowUploadFn() {
						return pal.green
					}
					return pal.accent
				}
				if rowHovered.Get() {
					return pal.border
				}
				return pal.borderSubtle
			}),
		).
		OnHover(func(in bool) {
			rowHovered.Set(in)
			if in {
				a.setDashboardHoveredMap(dashboardMapOriginDirectKey, "")
			} else if a.dashboard.hoveredMapKey.Peek() == dashboardMapOriginDirectKey {
				a.setDashboardHoveredMap("", "")
			}
		}).
		OnClick(func() {
			if a.dashboard.selectedMapKey.Peek() == dashboardMapOriginDirectKey {
				a.setDashboardSelectedMap("", "")
			} else {
				a.setDashboardSelectedMap(dashboardMapOriginDirectKey, "")
				a.setDashboardSelectedLane("")
			}
		}).
		Children(func() {
			ui.Box().
				Style(
					s.Position(s.Absolute), s.Top(0), s.Bottom(0), s.Left(0),
					s.Width(func() s.Length {
						sc := sceneMemo.Get()
						rate := sc.DirectRateBps
						if isTailnet {
							rate = sc.TailnetRateBps
						}
						return s.Percent(mapExitBandwidthPct(rate, sc.MaxExitRate))
					}),
					s.Background(func() s.Color {
						sc := sceneMemo.Get()
						rate := sc.DirectRateBps
						if isTailnet {
							rate = sc.TailnetRateBps
						}
						if rate <= 0 {
							return s.Color{}
						}
						if flowUploadFn() {
							return pal.green.Alpha(0.10)
						}
						return pal.accent.Alpha(0.10)
					}),
				).
				PassThrough(true)

			ui.Column().Style(s.Width(s.Fill), s.Padding(7, 8, 7, 8), s.Gap(3)).Children(func() {
				ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(6)).Children(func() {
					ui.Row().Style(s.Align(s.Center), s.Gap(6), s.MinWidth(0), s.Shrink(1)).Children(func() {
						ui.DynamicOn(func() string {
							if isTailnet {
								return "MESH"
							}
							cc := sceneMemo.Get().Origin.CountryCode
							if cc == "" {
								return "LAN"
							}
							return cc
						}, func(code string) {
							renderDashboardRegionBadge(code)
						})
						ui.Text(func() string {
							cat := locales.Current()
							if isTailnet {
								return cat.DashboardLaneTailnet()
							}
							return cat.DashboardLaneDirect()
						}).Style(s.FontSize(dsFontCaption), s.FontWeight(s.Semibold), s.TextColor(pal.text), s.SingleLine(true), s.Ellipsis("…"))
					})
					ui.Text(func() string {
						sc := sceneMemo.Get()
						rate := sc.DirectRateBps
						if isTailnet {
							rate = sc.TailnetRateBps
						}
						if rate > 0 {
							return formatRateCompact(rate)
						}
						return "—"
					}).Style(
						s.Font("monospace"), s.FontSize(dsFontCaption), s.FontWeight(s.Semibold), s.FontFeatures("tnum"),
						s.TextColor(func() s.Color {
							if flowUploadFn() {
								return pal.greenText
							}
							return pal.accentText
						}),
						s.NoWrap(true), s.NoShrink(true),
					)
				})
				ui.Text(func() string {
					sub := locales.DashboardMapLegendOrigin()
					if city := sceneMemo.Get().Origin.City; city != "" {
						return sub + " · " + city
					}
					return sub
				}).Style(s.FontSize(dsFontMicro), s.TextColor(pal.textMuted), s.SingleLine(true), s.Ellipsis("…"))
			})
		})
}

package app

import (
	"context"
	"image"
	"math"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"naive-client/internal/config"
	"naive-client/internal/runner"
	"naive-client/internal/telemetry"
)

// Regression: compact map basemap must render visible continent fills on both the first and subsequent cached frames without losing paths to MaskAtlas growth.
func TestDashboardMap_CompactBasemapRendersContinentsAcrossFrames(t *testing.T) {
	svcs := []config.Service{
		{ID: "svc-jp", Name: "JP-Tokyo-01", Protocol: config.ProtoVLESS, Engine: config.EngineSingBox, Server: "jp.example.com", ServerPort: 443},
	}
	a, tt, _ := newTestApp(t, svcs)
	a.mgr.SetStatus("svc-jp", runner.Status{State: runner.StateRunning, Latency: 42 * time.Millisecond})
	a.syncRuntimeSignals()
	a.setDashboardTopologyView(dashboardTopologyViewMap)
	a.setActiveTab(TabDashboard)

	// Render multiple frames so both initial rasterization and cached bitmap blits are exercised.
	tt.Frame()
	tt.Frame()
	tt.Frame()

	img := tt.Image()
	if a.dashboardMapCanvas.bitmap == nil || a.dashboardMapCanvas.w <= 0 || a.dashboardMapCanvas.h <= 0 {
		t.Fatalf("expected compact basemap bitmap to be rasterized and cached")
	}

	// Verify land pixels inside the cached compact map surface differ visibly from the light ocean surface color (248, 250, 252).
	// Search the upper-right region of the 900x660 dashboard where the compact map card sits (x in [450..850], y in [105..285]).
	landPixels := 0
	for y := 115; y < 275; y += 2 {
		for x := 460; x < 840; x += 2 {
			px := img.RGBAAt(x, y)
			// Land fill blends textDim (100,109,124) over surface (248,250,252) -> roughly (224,227,231).
			if px.R >= 200 && px.R <= 236 && px.G >= 204 && px.G <= 239 && px.B >= 210 && px.B <= 243 {
				landPixels++
			}
		}
	}
	if landPixels < 200 {
		t.Fatalf("expected compact world map to render visible continent landmass pixels across cached frames, found only %d", landPixels)
	}
}

// Compact smart auto-fit zooms tightly around regional clusters (e.g. East Asia / Asia-Pacific) while falling back to global view for worldwide spreads across every projection.
func TestCompactMapWindow_SmartAutoFitAndGlobalFallback(t *testing.T) {
	cnOrigin, _ := telemetry.LookupCountryCoord("CN")
	jpPt, _ := telemetry.LookupCountryCoord("JP")
	sgPt, _ := telemetry.LookupCountryCoord("SG")
	uswPt, _ := telemetry.LookupColoCoord("SJC")
	dePt, _ := telemetry.LookupCountryCoord("DE")
	usePt, _ := telemetry.LookupColoCoord("JFK")

	eastAsia := dashboardMapScene{
		Origin: cnOrigin,
		Clusters: []dashboardMapCluster{
			{Key: "JP-Tokyo", Lat: jpPt.Lat, Lon: jpPt.Lon},
			{Key: "SG-Singapore", Lat: sgPt.Lat, Lon: sgPt.Lon},
		},
	}
	transPac := dashboardMapScene{
		Origin: cnOrigin,
		Clusters: []dashboardMapCluster{
			{Key: "JP-Tokyo", Lat: jpPt.Lat, Lon: jpPt.Lon},
			{Key: "SG-Singapore", Lat: sgPt.Lat, Lon: sgPt.Lon},
			{Key: "US-San-Jose", Lat: uswPt.Lat, Lon: uswPt.Lon},
		},
	}
	worldwide := dashboardMapScene{
		Origin: cnOrigin,
		Clusters: []dashboardMapCluster{
			{Key: "DE-Frankfurt", Lat: dePt.Lat, Lon: dePt.Lon},
			{Key: "JP-Tokyo", Lat: jpPt.Lat, Lon: jpPt.Lon},
			{Key: "US-New-York", Lat: usePt.Lat, Lon: usePt.Lon},
		},
	}

	for _, proj := range []mapProjection{mapProjectionEqualEarth, mapProjectionNaturalEarth, mapProjectionEquirectangular} {
		gw := globalMapWindowFor(proj)

		// 1. East Asia only (CN -> JP + SG): zooms tightly (< 50% width & < 70% height) and contains all anchors with margin.
		wAsia := computeCompactMapWindow(proj, eastAsia, 2.2)
		if wAsia.spanX() >= gw.spanX()*0.50 || wAsia.spanY() >= gw.spanY()*0.70 {
			t.Fatalf("[%s] expected East Asia smart window to zoom tightly, got %.2fx%.2f vs global %.2fx%.2f", proj, wAsia.spanX(), wAsia.spanY(), gw.spanX(), gw.spanY())
		}
		for _, pt := range []telemetry.GeoPoint{cnOrigin, jpPt, sgPt} {
			px, py := projectGeoToPlanar(proj, pt.Lon, pt.Lat)
			if px <= wAsia.minX || px >= wAsia.maxX || py <= wAsia.minY || py >= wAsia.maxY {
				t.Fatalf("[%s] expected point %+v (%.2f,%.2f) strictly inside smart window %+v", proj, pt, px, py, wAsia)
			}
		}

		// 2. Asia-Pacific + US West (CN -> JP + SG + SJC): wider than East Asia yet tighter than global.
		wPac := computeCompactMapWindow(proj, transPac, 2.2)
		if wPac.spanX() >= gw.spanX()*0.80 || wPac.spanX() <= wAsia.spanX() {
			t.Fatalf("[%s] expected Asia-Pacific+USW span (%.2f) between East Asia (%.2f) and global (%.2f)", proj, wPac.spanX(), wAsia.spanX(), gw.spanX())
		}

		// 3. Worldwide spread (DE + JP + JFK): smoothly falls back to full global window.
		wGlobal := computeCompactMapWindow(proj, worldwide, 2.2)
		if wGlobal != gw {
			t.Fatalf("[%s] expected worldwide spread to fall back to global window %+v, got %+v", proj, gw, wGlobal)
		}
	}
}

// Arc obstacle avoidance routes CN -> US trajectories cleanly around an intermediate JP node while keeping the curve inside viewport bounds.
func TestMapArcObstacleAvoidance_ClearsIntermediateNode(t *testing.T) {
	cnPt, _ := telemetry.LookupCountryCoord("CN")
	jpPt, _ := telemetry.LookupCountryCoord("JP")
	uswPt, _ := telemetry.LookupColoCoord("SJC")

	bounds := ui.Rect{X: 0, Y: 0, W: 410, H: 186}
	scene := dashboardMapScene{
		Origin: cnPt,
		Clusters: []dashboardMapCluster{
			{Key: "JP-Tokyo", Lat: jpPt.Lat, Lon: jpPt.Lon},
			{Key: "US-San-Jose", Lat: uswPt.Lat, Lon: uswPt.Lon},
		},
	}
	proj := mapProjectionEqualEarth
	vp, win := resolveMapViewportAndWindow(bounds, scene, false, nil, proj)
	ox, oy := projectInWindow(proj, cnPt.Lon, cnPt.Lat, win, vp)
	jpx, jpy := projectInWindow(proj, jpPt.Lon, jpPt.Lat, win, vp)
	usx, usy := projectInWindow(proj, uswPt.Lon, uswPt.Lat, win, vp)

	p0 := [2]float32{ox, oy}
	pJP := [2]float32{jpx, jpy}
	pUS := [2]float32{usx, usy}
	obstacles := [][2]float32{pJP}

	naiveCP := mapArcControlPoint(p0, pUS, 1.0)
	naiveClear := quadMinObstacleClearance(p0, naiveCP, pUS, obstacles)

	avoidCP := mapArcControlPointAvoiding(p0, pUS, 1.0, obstacles, bounds)
	avoidClear := quadMinObstacleClearance(p0, avoidCP, pUS, obstacles)

	if avoidClear < 14 {
		t.Fatalf("expected obstacle-avoiding CN->US arc to clear JP by >= 14px, got %.1fpx (naive was %.1fpx)", avoidClear, naiveClear)
	}
	if avoidClear <= naiveClear {
		t.Fatalf("expected obstacle-avoiding clearance (%.1fpx) to improve over naive fixed arc (%.1fpx)", avoidClear, naiveClear)
	}
	if !quadInsideBounds(p0, avoidCP, pUS, bounds) {
		t.Fatalf("expected obstacle-avoiding CN->US arc to stay inside map bounds %+v", bounds)
	}
}

// Regression: joint arc layout prevents CN->US and 2-hop relay arcs from crossing other trajectories or getting stuck at a 78px lift cap on large maps.
func TestLayoutMapArcs_AvoidsArcToArcCrossingsAndRelayObstacles(t *testing.T) {
	cnPt, _ := telemetry.LookupCountryCoord("CN")
	jpPt, _ := telemetry.LookupCountryCoord("JP")
	hkPt, _ := telemetry.LookupCountryCoord("HK")
	sgPt, _ := telemetry.LookupCountryCoord("SG")
	usPt, _ := telemetry.LookupColoCoord("SJC")
	dePt, _ := telemetry.LookupCountryCoord("DE")

	bounds := ui.Rect{X: 0, Y: 0, W: 620, H: 420}
	scene := dashboardMapScene{
		Origin: cnPt,
		Clusters: []dashboardMapCluster{
			{Key: "JP-Tokyo", Lat: jpPt.Lat, Lon: jpPt.Lon},
			{Key: "HK-Hong-Kong", Lat: hkPt.Lat, Lon: hkPt.Lon},
			{Key: "SG-Singapore", Lat: sgPt.Lat, Lon: sgPt.Lon},
			{Key: "US-San-Jose", Lat: usPt.Lat, Lon: usPt.Lon, HasRelay: true, RelayGeo: hkPt},
			{Key: "DE-Frankfurt", Lat: dePt.Lat, Lon: dePt.Lon},
		},
	}
	projMode := mapProjectionEqualEarth
	vp, win := resolveMapViewportAndWindow(bounds, scene, true, nil, projMode)
	proj := func(g telemetry.GeoPoint) [2]float32 {
		x, y := projectInWindow(projMode, g.Lon, g.Lat, win, vp)
		return [2]float32{x, y}
	}

	pOrigin := proj(cnPt)
	pJP := proj(jpPt)
	pHK := proj(hkPt)
	pSG := proj(sgPt)
	pUS := proj(usPt)
	pDE := proj(dePt)

	defaultDir := func(p0, p1 [2]float32) float32 {
		if p1[1] > p0[1]+18 {
			return -1.0
		}
		return 1.0
	}

	anchors := [][2]float32{pOrigin, pJP, pHK, pSG, pUS, pDE}
	specs := []mapArcSpec{
		{P0: pOrigin, P1: pJP, DefaultDir: defaultDir(pOrigin, pJP)},
		{P0: pOrigin, P1: pHK, DefaultDir: defaultDir(pOrigin, pHK)},
		{P0: pOrigin, P1: pSG, DefaultDir: defaultDir(pOrigin, pSG)},
		{P0: pOrigin, P1: pUS, DefaultDir: defaultDir(pOrigin, pUS)},
		{P0: pOrigin, P1: pDE, DefaultDir: defaultDir(pOrigin, pDE)},
		{P0: pHK, P1: pUS, DefaultDir: defaultDir(pHK, pUS)}, // 2-hop relay leg2 (HK -> SJC)
	}

	cps := layoutMapArcs(specs, anchors, bounds)
	if len(cps) != len(specs) {
		t.Fatalf("expected %d control points, got %d", len(specs), len(cps))
	}

	placed := make([]mapPlacedArc, len(specs))
	for i, s := range specs {
		if !quadInsideBounds(s.P0, cps[i], s.P1, bounds) {
			t.Fatalf("arc %d went out of bounds %+v: p0=%v cp=%v p1=%v", i, bounds, s.P0, cps[i], s.P1)
		}
		placed[i] = newMapPlacedArc(s.P0, cps[i], s.P1)
	}

	for i := 0; i < len(placed); i++ {
		for j := i + 1; j < len(placed); j++ {
			crossings, _ := quadArcsCrossingsAndGap(placed[i], placed[j])
			if crossings > 0 {
				t.Fatalf("expected zero crossings between arc %d and arc %d, got %d", i, j, crossings)
			}
		}
	}
}

// Regression: co-located same-city trajectories (e.g. Proxy HK and WARP HK) separate cleanly instead of overlapping with zero gap.
func TestLayoutMapArcs_SeparatesCoLocatedSameCityClusters(t *testing.T) {
	bounds := ui.Rect{X: 0, Y: 0, W: 410, H: 186}
	pOrigin := [2]float32{160, 70}
	pHK := [2]float32{150, 120}
	specs := []mapArcSpec{
		{P0: pOrigin, P1: pHK, DefaultDir: -1.0},
		{P0: pOrigin, P1: pHK, DefaultDir: -1.0},
	}
	cps := layoutMapArcs(specs, [][2]float32{pOrigin, pHK}, bounds)
	a := newMapPlacedArc(specs[0].P0, cps[0], specs[0].P1)
	b := newMapPlacedArc(specs[1].P0, cps[1], specs[1].P1)
	crossings, gap := quadArcsCrossingsAndGap(a, b)
	if crossings > 0 {
		t.Fatalf("expected co-located arcs not to cross, got %d crossings", crossings)
	}
	if gap < 8.0 {
		t.Fatalf("expected co-located arcs to separate by >= 8px mid-span, got %.1fpx (cp0=%v cp1=%v)", gap, cps[0], cps[1])
	}
}

// Regression: panoramic long-haul trajectories must keep restrained sagitta curvature instead of ballooning proportionally with viewport width or inflating curvature for unnecessary extra clearance.
func TestLayoutMapArcs_PanoramicCurvatureStaysRestrained(t *testing.T) {
	cnPt, _ := telemetry.LookupCountryCoord("CN")
	jpPt, _ := telemetry.LookupCountryCoord("JP")
	hkPt, _ := telemetry.LookupCountryCoord("HK")
	sgPt, _ := telemetry.LookupCountryCoord("SG")
	usPt, _ := telemetry.LookupColoCoord("SJC")
	dePt, _ := telemetry.LookupCountryCoord("DE")

	bounds := ui.Rect{X: 0, Y: 0, W: 760, H: 540}
	scene := dashboardMapScene{
		Origin: cnPt,
		Clusters: []dashboardMapCluster{
			{Key: "JP-Tokyo", Lat: jpPt.Lat, Lon: jpPt.Lon},
			{Key: "HK-Hong-Kong", Lat: hkPt.Lat, Lon: hkPt.Lon},
			{Key: "SG-Singapore", Lat: sgPt.Lat, Lon: sgPt.Lon},
			{Key: "US-San-Jose", Lat: usPt.Lat, Lon: usPt.Lon},
			{Key: "DE-Frankfurt", Lat: dePt.Lat, Lon: dePt.Lon},
		},
	}
	projMode := mapProjectionEqualEarth
	vp, win := resolveMapViewportAndWindow(bounds, scene, true, nil, projMode)
	proj := func(g telemetry.GeoPoint) [2]float32 {
		x, y := projectInWindow(projMode, g.Lon, g.Lat, win, vp)
		return [2]float32{x, y}
	}

	pOrigin := proj(cnPt)
	pJP := proj(jpPt)
	pHK := proj(hkPt)
	pSG := proj(sgPt)
	pUS := proj(usPt)
	pDE := proj(dePt)

	defaultDir := func(p0, p1 [2]float32) float32 {
		if p1[1] > p0[1]+18 {
			return -1.0
		}
		return 1.0
	}

	anchors := [][2]float32{pOrigin, pJP, pHK, pSG, pUS, pDE}
	specs := []mapArcSpec{
		{P0: pOrigin, P1: pJP, DefaultDir: defaultDir(pOrigin, pJP)},
		{P0: pOrigin, P1: pHK, DefaultDir: defaultDir(pOrigin, pHK)},
		{P0: pOrigin, P1: pSG, DefaultDir: defaultDir(pOrigin, pSG)},
		{P0: pOrigin, P1: pUS, DefaultDir: defaultDir(pOrigin, pUS)},
		{P0: pOrigin, P1: pDE, DefaultDir: defaultDir(pOrigin, pDE)},
		{P0: pHK, P1: pUS, DefaultDir: defaultDir(pHK, pUS)},
	}
	cps := layoutMapArcs(specs, anchors, bounds)

	placed := make([]mapPlacedArc, len(specs))
	for i, sp := range specs {
		placed[i] = newMapPlacedArc(sp.P0, cps[i], sp.P1)
		midChord := [2]float32{(sp.P0[0] + sp.P1[0]) * 0.5, (sp.P0[1] + sp.P1[1]) * 0.5}
		apex := evalQuadBezier(sp.P0, cps[i], sp.P1, 0.5)
		chord := float32(math.Hypot(float64(sp.P1[0]-sp.P0[0]), float64(sp.P1[1]-sp.P0[1])))
		sagitta := float32(math.Hypot(float64(apex[0]-midChord[0]), float64(apex[1]-midChord[1])))
		if chord >= 200 && sagitta > chord*0.16 {
			t.Fatalf("arc %d sagitta %.1fpx is too curved for chord %.1fpx (ratio %.2f > 0.16)", i, sagitta, chord, sagitta/chord)
		}
		if sagitta > 45 {
			t.Fatalf("arc %d sagitta %.1fpx exceeds restrained panoramic ceiling (45px) for chord %.1fpx", i, sagitta, chord)
		}
	}
	for i := 0; i < len(placed); i++ {
		for j := i + 1; j < len(placed); j++ {
			if crossings, _ := quadArcsCrossingsAndGap(placed[i], placed[j]); crossings > 0 {
				t.Fatalf("expected zero crossings between panoramic arcs %d and %d, got %d", i, j, crossings)
			}
		}
	}
}

// Regression: local origin and remote labels must use a unified tight offset ring around their anchor, avoid crossing trajectory lines (e.g. CN flips left when arcs exit right, while US stays close to the right when arcs arrive from the left instead of floating far up-right), and clear neighboring dots.
func TestDashboardMap_OriginLabelUsesStandardOffsetAndClearsBullseye(t *testing.T) {
	bounds := ui.Rect{X: 0, Y: 0, W: 640, H: 420}
	ox, oy := float32(240), float32(200)
	measure := func(text string, size float32) float32 {
		return float32(len([]rune(text))) * size * 0.6
	}

	// 1. Unobstructed origin city label ("Shanghai") sits to the right, vertically centered with the dot, clearing the bullseye ring (r=6.4).
	lblCity := originMapLabel(ox, oy, "Shanghai", pal.textMuted, true)
	placedCity := layoutMapLabels([]mapTextLabel{lblCity}, [][2]float32{{ox, oy}}, nil, bounds, true, measure)
	if len(placedCity) != 1 {
		t.Fatalf("expected 1 placed origin label, got %d", len(placedCity))
	}
	got := placedCity[0]
	if math.Abs(float64(got.y-(oy+3.5))) > 1.0 {
		t.Fatalf("expected origin label baseline vertically centered near oy+3.5 (%.1f), got %.1f", oy+3.5, got.y)
	}
	if got.x < ox+7.5 {
		t.Fatalf("expected origin city label left edge (%.1f) to clear bullseye ring (>= %.1f)", got.x, ox+7.5)
	}

	// 2. When trajectories exit CN to the right toward JP and US (user screenshot topology),
	// CN avoids the lines by flipping left while US stays close to the right instead of floating diagonally upward.
	pCN := [2]float32{140, 210}
	pJP := [2]float32{220, 180}
	pUS := [2]float32{520, 190}
	arcs := []mapPlacedArc{
		newMapPlacedArc(pCN, mapArcControlPoint(pCN, pJP, 1.0), pJP),
		newMapPlacedArc(pCN, mapArcControlPoint(pCN, pUS, -1.0), pUS),
		newMapPlacedArc(pJP, mapArcControlPoint(pJP, pUS, 1.0), pUS),
	}
	pending := []mapTextLabel{
		originMapLabel(pCN[0], pCN[1], "CN", pal.textMuted, false),
		{priority: 12, ax: pUS[0], ay: pUS[1], padX: dashboardMapNodeLabelPadX, padY: dashboardMapNodeLabelPadY, text: "US", size: 9.5, col: pal.textMuted},
	}
	placed := layoutMapLabels(pending, [][2]float32{pCN, pJP, pUS}, arcs, bounds, false, measure)
	if len(placed) != 2 {
		t.Fatalf("expected 2 placed labels (CN & US), got %d", len(placed))
	}
	var gotCN, gotUS *placedMapLabel
	for i := range placed {
		switch placed[i].label.text {
		case "CN":
			gotCN = &placed[i]
		case "US":
			gotUS = &placed[i]
		}
	}
	cnW := max(float32(14), measure("CN", 9.5))
	if gotCN == nil || gotCN.x+cnW > pCN[0]-7.5 {
		t.Fatalf("expected CN label to flip left of bullseye to avoid eastward arcs, got %+v", gotCN)
	}
	if gotUS == nil || gotUS.x < pUS[0]+5.0 || gotUS.x > pUS[0]+8.0 || math.Abs(float64(gotUS.y-(pUS[1]+3.5))) > 1.5 {
		t.Fatalf("expected US label to sit close to the right of its dot (not floating up-right), got %+v (dot=%v)", gotUS, pUS)
	}

	// 3. When a nearby eastern dot blocks the right side without arcs, origin label still flips cleanly left.
	lblCN := originMapLabel(ox, oy, "CN", pal.textMuted, false)
	anchors := [][2]float32{{ox, oy}, {ox + 18, oy - 4}}
	placedCompact := layoutMapLabels([]mapTextLabel{lblCN}, anchors, nil, bounds, false, measure)
	if len(placedCompact) != 1 {
		t.Fatalf("expected 1 placed compact origin label, got %d", len(placedCompact))
	}
	gotLeft := placedCompact[0]
	textW := max(float32(14), measure("CN", 9.5))
	if gotLeft.x+textW > ox-7.5 {
		t.Fatalf("expected left-flipped origin label right edge (%.1f) to clear bullseye ring (<= %.1f)", gotLeft.x+textW, ox-7.5)
	}
}

// Regression: activating traffic on a trajectory previously re-sorted clusters by rate, bumped active cluster/relay label priorities above idle clusters (allowing a co-located relay label to steal a cluster's label), and shifted label positions; layout order and positions must stay invariant across idle/active traffic transitions.
func TestDashboardMap_LabelsAndArcsStayStableWhenTrafficActivates(t *testing.T) {
	bounds := ui.Rect{X: 0, Y: 0, W: 640, H: 420}
	pCN := [2]float32{140, 210}
	pJP := [2]float32{220, 180}
	pHK := [2]float32{128, 245}
	pUS := [2]float32{520, 190}
	anchors := [][2]float32{pCN, pHK, pJP, pUS}
	arcs := []mapPlacedArc{
		newMapPlacedArc(pCN, mapArcControlPoint(pCN, pJP, 1.0), pJP),
		newMapPlacedArc(pCN, mapArcControlPoint(pCN, pUS, -1.0), pUS),
		newMapPlacedArc(pJP, mapArcControlPoint(pJP, pUS, 1.0), pUS),
		newMapPlacedArc(pCN, mapArcControlPoint(pCN, pHK, -1.0), pHK),
	}
	measure := func(text string, size float32) float32 {
		return float32(len([]rune(text))) * size * 0.6
	}

	// Idle state: Origin + landing clusters (JP, US, HK); no relay label shown yet.
	idlePending := []mapTextLabel{
		originMapLabel(pCN[0], pCN[1], "CN", pal.textMuted, false),
		{stableKey: "1:JP-Tokyo", priority: 20, ax: pJP[0], ay: pJP[1], padX: dashboardMapNodeLabelPadX, padY: dashboardMapNodeLabelPadY, text: "JP", size: 9.5, col: pal.textMuted},
		{stableKey: "1:US-Los-Angeles", priority: 20, ax: pUS[0], ay: pUS[1], padX: dashboardMapNodeLabelPadX, padY: dashboardMapNodeLabelPadY, text: "US", size: 9.5, col: pal.textMuted},
		{stableKey: "1:HK-Hong-Kong", priority: 20, ax: pHK[0], ay: pHK[1], padX: dashboardMapNodeLabelPadX, padY: dashboardMapNodeLabelPadY, text: "HK", size: 9.5, col: pal.textMuted},
	}
	idlePlaced := layoutMapLabels(idlePending, anchors, arcs, bounds, false, measure)

	// Active state: US-Via-JP activates (clusters appended in flipped traffic order, plus co-located relay ◇ JP at prio 10).
	activePending := []mapTextLabel{
		{stableKey: "1:US-Los-Angeles", priority: 20, ax: pUS[0], ay: pUS[1], padX: dashboardMapNodeLabelPadX, padY: dashboardMapNodeLabelPadY, text: "US", size: 9.5, col: pal.text},
		{stableKey: "2:US-Los-Angeles:JP-Tokyo", priority: 10, ax: pJP[0], ay: pJP[1], padX: dashboardMapNodeLabelPadX, padY: dashboardMapRelayLabelPadY, text: "JP", size: 9.0, col: pal.textMuted},
		{stableKey: "1:HK-Hong-Kong", priority: 20, ax: pHK[0], ay: pHK[1], padX: dashboardMapNodeLabelPadX, padY: dashboardMapNodeLabelPadY, text: "HK", size: 9.5, col: pal.textMuted},
		{stableKey: "1:JP-Tokyo", priority: 20, ax: pJP[0], ay: pJP[1], padX: dashboardMapNodeLabelPadX, padY: dashboardMapNodeLabelPadY, text: "JP", size: 9.5, col: pal.textMuted},
		originMapLabel(pCN[0], pCN[1], "CN", pal.accentText, false),
	}
	activePlaced := layoutMapLabels(activePending, anchors, arcs, bounds, false, measure)

	if len(idlePlaced) != len(activePlaced) {
		t.Fatalf("expected identical placed label count idle=%d vs active=%d", len(idlePlaced), len(activePlaced))
	}
	for i := range idlePlaced {
		a, b := idlePlaced[i], activePlaced[i]
		if a.label.stableKey != b.label.stableKey || a.label.text != b.label.text || a.label.size != b.label.size || a.x != b.x || a.y != b.y {
			t.Fatalf("label %d changed on traffic activation:\n  idle:   key=%q text=%q size=%.1f pos=(%.2f,%.2f)\n  active: key=%q text=%q size=%.1f pos=(%.2f,%.2f)",
				i, a.label.stableKey, a.label.text, a.label.size, a.x, a.y,
				b.label.stableKey, b.label.text, b.label.size, b.x, b.y)
		}
	}
}

// Trajectory flow direction defaults to inbound download, applies 1.25x hysteresis before flipping to upload, and enables a quiet reverse pulse only during substantial full-duplex traffic.
func TestMapArcFlowMode_DirectionHysteresisAndDuplex(t *testing.T) {
	// Download-dominant: inbound (PrimaryUpload=false), no reverse clutter when upload is small.
	dl := computeMapArcFlowMode(500*1024, 30*1024)
	if dl.PrimaryUpload || dl.ShowSecondary {
		t.Fatalf("expected inbound-only flow for download-heavy traffic, got %+v", dl)
	}

	// Slightly higher upload (within 1.25x hysteresis): keeps inbound primary to prevent jittery flips.
	hyst := computeMapArcFlowMode(100*1024, 115*1024)
	if hyst.PrimaryUpload || !hyst.ShowSecondary {
		t.Fatalf("expected hysteresis to keep inbound primary while showing duplex secondary, got %+v", hyst)
	}

	// Clearly upload-dominant (> 1.25x download): flips outward (PrimaryUpload=true).
	ul := computeMapArcFlowMode(20*1024, 400*1024)
	if !ul.PrimaryUpload || ul.ShowSecondary {
		t.Fatalf("expected outward-only flow for upload-heavy traffic, got %+v", ul)
	}

	// Full-duplex high throughput (both >= 25% of primary and > 16 KB/s): enables secondary reverse micro-pulse.
	duplex := computeMapArcFlowMode(120*1024, 300*1024)
	if !duplex.PrimaryUpload || !duplex.ShowSecondary {
		t.Fatalf("expected outward primary + reverse duplex pulse, got %+v", duplex)
	}

	// Tiny balanced traffic (<= 16 KB/s secondary): suppresses secondary micro-pulse to keep idle/trickle calm.
	trickle := computeMapArcFlowMode(10*1024, 10*1024)
	if trickle.ShowSecondary {
		t.Fatalf("expected low-rate trickle traffic not to enable secondary reverse pulse, got %+v", trickle)
	}
}

// Runtime egress city probing through each node's proxy transport separates generic same-country nodes (e.g. US-01 vs US-02) into their true cities.
func TestDashboardMap_RuntimeNodeCityProbeSeparatesSameCountryNodes(t *testing.T) {
	srvLA := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"success":true,"country_code":"US","city":"Los Angeles","latitude":34.0522,"longitude":-118.2437}`))
	}))
	defer srvLA.Close()

	srvNY := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"country":"US","city":"New York","loc":"40.7128,-74.0060"}`))
	}))
	defer srvNY.Close()

	svcs := []config.Service{
		{ID: "svc-us1", Name: "US-01", Protocol: config.ProtoVLESS, Engine: config.EngineSingBox, Server: "a.example.com", ServerPort: 443},
		{ID: "svc-us2", Name: "US-02", Protocol: config.ProtoVLESS, Engine: config.EngineSingBox, Server: "b.example.com", ServerPort: 443},
	}
	a, _, _ := newTestApp(t, svcs)
	a.mgr.SetStatus("svc-us1", runner.Status{State: runner.StateRunning, Latency: 145 * time.Millisecond})
	a.mgr.SetStatus("svc-us2", runner.Status{State: runner.StateRunning, Latency: 215 * time.Millisecond})

	// Route each service's probe dial to its respective local mock geo server.
	a.mgr.ServiceDialer = func(ctx context.Context, svc config.Service, network, addr string) (net.Conn, error) {
		targetAddr := srvLA.Listener.Addr().String()
		if svc.ID == "svc-us2" {
			targetAddr = srvNY.Listener.Addr().String()
		}
		return (&net.Dialer{Timeout: 2 * time.Second}).DialContext(ctx, "tcp", targetAddr)
	}
	a.geoProbeURLs = []string{"http://geo-probe.local/json"}

	// Before runtime geo probe, both generic US nodes collapse into the US default centroid cluster.
	before := a.buildDashboardMapScene(a.buildDashboardPoolNodes(a.mgr.RunningServiceIDs()), nil, nil)
	if len(before.Clusters) != 1 {
		t.Fatalf("expected 1 merged US cluster before city probe, got %d: %+v", len(before.Clusters), before.Clusters)
	}

	a.maybeProbeServiceGeo("svc-us1", false)
	a.maybeProbeServiceGeo("svc-us2", false)

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if !a.regions.NeedsGeoProbe("svc-us1", geoProbeTTL) && !a.regions.NeedsGeoProbe("svc-us2", geoProbeTTL) {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}

	after := a.buildDashboardMapScene(a.buildDashboardPoolNodes(a.mgr.RunningServiceIDs()), nil, nil)
	if len(after.Clusters) != 2 {
		t.Fatalf("expected 2 distinct city clusters (Los Angeles & New York) after runtime probe, got %d: %+v", len(after.Clusters), after.Clusters)
	}
	keys := map[string]bool{after.Clusters[0].Key: true, after.Clusters[1].Key: true}
	if !keys["US-Los-Angeles"] || !keys["US-New-York"] {
		t.Fatalf("expected clusters US-Los-Angeles and US-New-York, got %+v", after.Clusters)
	}
}

// Entry IP city probing detects distinct transit -> landing relays (HK -> Tokyo) while suppressing Cloudflare Anycast frontends.
func TestDashboardMap_EntryToExitRelayHopAndAnycastGuard(t *testing.T) {
	srvEntryHK := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"success":true,"country_code":"HK","city":"Hong Kong","latitude":22.3193,"longitude":114.1694,"connection":{"org":"PCCW Global"}}`))
	}))
	defer srvEntryHK.Close()

	srvEntryCF := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"success":true,"country_code":"US","city":"San Jose","latitude":37.3382,"longitude":-121.8863,"connection":{"org":"Cloudflare, Inc."}}`))
	}))
	defer srvEntryCF.Close()

	srvExitJP := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"success":true,"country_code":"JP","city":"Tokyo","latitude":35.6762,"longitude":139.6503}`))
	}))
	defer srvExitJP.Close()

	svcs := []config.Service{
		{ID: "svc-relay", Name: "IPLC-JP", Protocol: config.ProtoVLESS, Engine: config.EngineSingBox, Server: "203.0.113.10", ServerPort: 443},
		{ID: "svc-cdn", Name: "CF-JP", Protocol: config.ProtoVLESS, Engine: config.EngineSingBox, Server: "198.51.100.20", ServerPort: 443},
	}
	a, _, _ := newTestApp(t, svcs)
	a.regions.SetOriginGeo(telemetry.GeoPoint{CountryCode: "CN", City: "Shanghai", Lat: 31.23, Lon: 121.47, Valid: true})
	a.mgr.SetStatus("svc-relay", runner.Status{State: runner.StateRunning, Latency: 38 * time.Millisecond})
	a.mgr.SetStatus("svc-cdn", runner.Status{State: runner.StateRunning, Latency: 92 * time.Millisecond})

	a.mgr.ServiceDialer = func(ctx context.Context, svc config.Service, network, addr string) (net.Conn, error) {
		return (&net.Dialer{Timeout: 2 * time.Second}).DialContext(ctx, "tcp", srvExitJP.Listener.Addr().String())
	}
	a.geoProbeURLs = []string{"http://exit-probe.local/json"}
	a.entryGeoProbeURLFn = func(ip string) []string {
		if ip == "203.0.113.10" {
			return []string{srvEntryHK.URL}
		}
		return []string{srvEntryCF.URL}
	}

	a.maybeProbeServiceGeo("svc-relay", false)
	a.maybeProbeServiceGeo("svc-cdn", false)

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if !a.regions.NeedsGeoProbe("svc-relay", geoProbeTTL) && !a.regions.NeedsGeoProbe("svc-cdn", geoProbeTTL) {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}

	scene := a.buildDashboardMapScene(a.buildDashboardPoolNodes(a.mgr.RunningServiceIDs()), nil, nil)
	var relayExit, cdnExit *dashboardMapExitNode
	for i := range scene.Exits {
		switch scene.Exits[i].NodeID {
		case "svc-relay":
			relayExit = &scene.Exits[i]
		case "svc-cdn":
			cdnExit = &scene.Exits[i]
		}
	}
	if relayExit == nil || !relayExit.HasRelay || !relayExit.PlotRelay || relayExit.locationLabel() != "Hong Kong → Tokyo · JP" {
		t.Fatalf("expected svc-relay to detect HK->Tokyo relay hop, got %+v", relayExit)
	}
	if cdnExit == nil || cdnExit.HasRelay || cdnExit.PlotRelay {
		t.Fatalf("expected Cloudflare Anycast frontend svc-cdn not to trigger fake relay hop, got %+v", cdnExit)
	}
	if len(scene.Clusters) != 1 || !scene.Clusters[0].HasRelay || scene.Clusters[0].RelayGeo.City != "Hong Kong" {
		t.Fatalf("expected JP-Tokyo cluster to adopt Hong Kong relay hop, got %+v", scene.Clusters)
	}
	if !scene.Clusters[0].HasDirectHop {
		t.Fatalf("expected JP-Tokyo cluster to preserve direct 1-hop trajectory alongside HK relay because svc-cdn is single-hop, got %+v", scene.Clusters[0])
	}
}

// Pacific/China-centered projections keep Europe -> Asia -> Americas ordered left-to-right without antimeridian wrap and inside viewport bounds across all 3 projections.
func TestWorldMapProjection_PacificContinuityAndBounds(t *testing.T) {
	for _, proj := range []mapProjection{mapProjectionEqualEarth, mapProjectionNaturalEarth, mapProjectionEquirectangular} {
		vp := mapInnerViewport(ui.Rect{X: 10, Y: 20, W: 640, H: 300}, 10, 14, 14, proj)

		xDE, yDE := projectPacific(proj, 8.68, 50.11, vp)
		xCN, yCN := projectPacific(proj, 121.47, 31.23, vp)
		xJP, _ := projectPacific(proj, 139.69, 35.68, vp)
		xUSW, _ := projectPacific(proj, -121.89, 37.34, vp)
		xUSE, _ := projectPacific(proj, -74.01, 40.71, vp)

		if !(xDE < xCN && xCN < xJP && xJP < xUSW && xUSW < xUSE) {
			t.Fatalf("[%s] expected strict Pacific left-to-right order DE<CN<JP<USW<USE, got %.1f, %.1f, %.1f, %.1f, %.1f", proj, xDE, xCN, xJP, xUSW, xUSE)
		}
		if !(yDE < yCN) {
			t.Fatalf("[%s] expected higher-latitude Frankfurt (%.1f) above Shanghai (%.1f)", proj, yDE, yCN)
		}

		if proj.isPseudocylindrical() {
			// High-latitude parallels must taper inward compared to the equator in Equal Earth / Natural Earth.
			eqL, _ := projectShiftedToPlanar(proj, worldMapSplitLon, 0)
			eqR, _ := projectShiftedToPlanar(proj, worldMapMaxLon, 0)
			hiL, _ := projectShiftedToPlanar(proj, worldMapSplitLon, 60)
			hiR, _ := projectShiftedToPlanar(proj, worldMapMaxLon, 60)
			if (hiR - hiL) >= (eqR-eqL)*0.90 {
				t.Fatalf("[%s] expected 60N parallel span (%.3f) to taper inward relative to equator (%.3f)", proj, hiR-hiL, eqR-eqL)
			}
		}

		for idx, poly := range worldMapPolygons {
			if len(poly) < 4 {
				t.Fatalf("[%s] polygon %d has fewer than 4 vertices", proj, idx)
			}
			for _, pt := range poly {
				px, py := projectPacific(proj, pt[0], pt[1], vp)
				if px < vp.X-0.5 || px > vp.X+vp.W+0.5 || py < vp.Y-0.5 || py > vp.Y+vp.H+0.5 {
					t.Fatalf("[%s] polygon %d vertex (%.1f, %.1f) projected outside viewport %+v: (%.1f, %.1f)", proj, idx, pt[0], pt[1], vp, px, py)
				}
			}
		}
	}
}

// buildDashboardMapScene clusters co-located nodes, sums outbound throughput, preserves distinct US cities, and carries chained WARP and direct flows.
func TestDashboardMap_ClusterAggregationAndChainedWarp(t *testing.T) {
	svcs := []config.Service{
		{ID: "svc-jp1", Name: "JP-Tokyo-01", Protocol: config.ProtoNaive, Engine: config.EngineSidecar, EnableWARP: true},
		{ID: "svc-jp2", Name: "JP-Tokyo-02", Protocol: config.ProtoVLESS, Engine: config.EngineSingBox},
		{ID: "svc-usw", Name: "US-San Jose-01", Protocol: config.ProtoVLESS, Engine: config.EngineSingBox},
		{ID: "svc-use", Name: "US-New York-01", Protocol: config.ProtoVLESS, Engine: config.EngineSingBox},
	}
	a, _, _ := newTestApp(t, svcs)
	a.mgr.SetStatus("svc-jp1", runner.Status{State: runner.StateRunning, Latency: 42 * time.Millisecond})
	a.mgr.SetStatus("svc-jp2", runner.Status{State: runner.StateRunning, Latency: 65 * time.Millisecond})
	a.mgr.SetStatus("svc-usw", runner.Status{State: runner.StateRunning, Latency: 150 * time.Millisecond})
	a.mgr.SetStatus("svc-use", runner.Status{State: runner.StateRunning, Latency: 210 * time.Millisecond})
	a.tracker.RecordProbe("svc-jp1", 42*time.Millisecond)
	a.tracker.RecordProbe("svc-jp2", 65*time.Millisecond)

	running := a.mgr.RunningServiceIDs()
	poolNodes := a.buildDashboardPoolNodes(running)
	outboundStats := map[string]telemetry.OutboundTrafficStats{
		"svc-jp1": {OutboundNodeID: "svc-jp1", DownloadBps: 3000, UploadBps: 500, ActiveConns: 3, ChainedWarp: true, LaneIDs: []string{"preset-ai-services"}},
		"svc-jp2": {OutboundNodeID: "svc-jp2", DownloadBps: 1000, UploadBps: 200, ActiveConns: 1, LaneIDs: []string{"final"}},
		"direct":  {OutboundNodeID: "direct", DownloadBps: 800, UploadBps: 100, ActiveConns: 2},
	}

	scene := a.buildDashboardMapScene(poolNodes, nil, outboundStats)
	if len(scene.Clusters) != 3 {
		t.Fatalf("expected 3 remote clusters (JP-Tokyo merged + US-San-Jose + US-New-York; Direct stays on Origin), got %d: %+v", len(scene.Clusters), scene.Clusters)
	}
	top := scene.Clusters[0]
	if top.Key != "JP-Tokyo" || len(top.NodeIDs) != 2 || top.DownloadBps != 4000 || top.UploadBps != 700 || !top.AnyChainedWarp || top.BestEWMAMs != 42 {
		t.Fatalf("unexpected merged JP-Tokyo cluster: %+v", top)
	}
	if scene.DirectDownloadBps != 800 || scene.DirectUploadBps != 100 || scene.DirectRateBps != 900 || scene.DirectConns != 2 || scene.ActiveClusters != 1 {
		t.Fatalf("expected Direct stats on Origin (dl=800, ul=100, conns=2) and ActiveClusters=1, got %+v", scene)
	}
	if len(scene.Exits) != 4 || scene.Exits[0].NodeID != "svc-jp1" || scene.Exits[1].NodeID != "svc-jp2" {
		t.Fatalf("expected Active Exits list to remain unfolded with active exits ahead of standby in config order, got %+v", scene.Exits)
	}
	// Chained WARP active exit formats as "-> City (WARP)" (or "Entry -> City (WARP)") instead of a separate +WARP badge.
	if got := scene.Exits[0].locationLabel(); got != "→ Tokyo (WARP)" {
		t.Fatalf("expected chained WARP exit without entry geo to format as '→ Tokyo (WARP)', got %q", got)
	}
	chainedWithEntry := dashboardMapExitNode{
		City:        "Los Angeles",
		CountryCode: "US",
		ChainedWarp: true,
		EntryGeo:    telemetry.GeoPoint{CountryCode: "JP", City: "Tokyo", Valid: true},
	}
	if base, hop := chainedWithEntry.locationParts(); base != "Tokyo" || hop != "→ Los Angeles (WARP)" || chainedWithEntry.locationLabel() != "Tokyo → Los Angeles (WARP)" {
		t.Fatalf("unexpected chained WARP parts: base=%q hop=%q full=%q", base, hop, chainedWithEntry.locationLabel())
	}
	warpTip := formatMapClusterTooltip(top, a.catalog())
	if !strings.Contains(warpTip, "→ Tokyo (WARP)") || strings.Contains(warpTip, "+WARP") {
		t.Fatalf("expected chained WARP cluster tooltip to use next-hop syntax without +WARP badge, got %q", warpTip)
	}
	// Map anchor labels show CountryCode when unselected (never clashing IATA colo codes like KIX) and City when selected/hovered.
	osakaCluster := dashboardMapCluster{Key: "JP-Osaka", CountryCode: "JP", City: "Osaka", Colo: "KIX"}
	if got := osakaCluster.mapLabel("DIR", false); got != "JP" {
		t.Fatalf("expected unselected map label to show country code 'JP', got %q", got)
	}
	if got := osakaCluster.mapLabel("DIR", true); got != "Osaka" {
		t.Fatalf("expected selected/hovered map label to show city 'Osaka', got %q", got)
	}

	// Tooltip prioritizes active traffic nodes over standby nodes even when active node is later in config order.
	tip := formatMapClusterTooltip(dashboardMapCluster{
		Key:         "JP-Tokyo",
		CountryCode: "JP",
		City:        "Tokyo",
		DownloadBps: 4096,
		Nodes: []dashboardMapExitNode{
			{NodeID: "n4", Name: "JP-Active-04", DownloadBps: 4096},
			{NodeID: "n1", Name: "JP-Idle-01"},
			{NodeID: "n2", Name: "JP-Idle-02"},
		},
	}, a.catalog())
	if !strings.Contains(tip, "JP-Active-04") || strings.Contains(tip, "JP-Idle-01") {
		t.Fatalf("expected tooltip to focus on active node JP-Active-04 rather than listing idle nodes first, got %q", tip)
	}
}

// Switching topology view persists to state, clicking a map node cross-filters lower tables, and Clear Filter resets selection.
func TestDashboardMap_ViewTogglePersistenceAndCrossFilter(t *testing.T) {
	svcs := []config.Service{
		{ID: "svc-jp", Name: "JP-Tokyo-01", Protocol: config.ProtoVLESS, Engine: config.EngineSingBox, Server: "jp.example.com", ServerPort: 443},
		{ID: "svc-sg", Name: "SG-Singapore-01", Protocol: config.ProtoVLESS, Engine: config.EngineSingBox, Server: "sg.example.com", ServerPort: 443},
	}
	a, tt, _ := newTestApp(t, svcs)
	a.mgr.SetStatus("svc-jp", runner.Status{State: runner.StateRunning, Latency: 44 * time.Millisecond})
	a.mgr.SetStatus("svc-sg", runner.Status{State: runner.StateRunning, Latency: 72 * time.Millisecond})
	a.syncRuntimeSignals()
	a.setActiveTab(TabDashboard)
	tt.Frame()

	// Switch to Global Map view and confirm state persistence.
	if err := tt.Click("btn-dash-view-map"); err != nil {
		t.Fatalf("click map view toggle: %v", err)
	}
	tt.Frame()
	// Run one additional frame so committed mapHandle.Bounds(c) populates declarative map anchor buttons.
	tt.Frame()
	if a.dashboardTopologyView() != dashboardTopologyViewMap || a.snapshotState().DashboardTopologyView != dashboardTopologyViewMap {
		t.Fatalf("expected persisted DashboardTopologyView=%q, got sig=%q snap=%q", dashboardTopologyViewMap, a.dashboardTopologyView(), a.snapshotState().DashboardTopologyView)
	}

	// Click JP-Tokyo map anchor to cross-filter lower tables.
	if err := tt.Click("dash-map-node-JP-Tokyo"); err != nil {
		t.Fatalf("click JP-Tokyo map anchor: %v", err)
	}
	tt.Frame()
	if a.dashboard.selectedMapKey.Peek() != "JP-Tokyo" {
		t.Fatalf("expected dashboard selectedMapKey=JP-Tokyo, got %q", a.dashboard.selectedMapKey.Peek())
	}

	// Clear Filter resets map selection.
	if err := tt.Click("btn-dash-clear-lane"); err != nil {
		t.Fatalf("click Clear Filter: %v", err)
	}
	tt.Frame()
	if a.dashboard.selectedMapKey.Peek() != "" {
		t.Fatalf("expected Clear Filter to reset dashboard selectedMapKey, got %q", a.dashboard.selectedMapKey.Peek())
	}

	// Clicking Local Origin bullseye selects local Direct filtering, and Clear Filter resets it.
	if err := tt.Click("dash-map-origin"); err != nil {
		t.Fatalf("click Local Origin bullseye: %v", err)
	}
	tt.Frame()
	if a.dashboard.selectedMapKey.Peek() != dashboardMapOriginDirectKey {
		t.Fatalf("expected Origin click to select %q, got %q", dashboardMapOriginDirectKey, a.dashboard.selectedMapKey.Peek())
	}
	if err := tt.Click("btn-dash-clear-lane"); err != nil {
		t.Fatalf("click Clear Filter after Origin selection: %v", err)
	}
	tt.Frame()
	if a.dashboard.selectedMapKey.Peek() != "" {
		t.Fatalf("expected Clear Filter to clear Origin selection, got %q", a.dashboard.selectedMapKey.Peek())
	}

	// Switch back to Routing Lanes view.
	if err := tt.Click("btn-dash-view-lanes"); err != nil {
		t.Fatalf("click lanes view toggle: %v", err)
	}
	tt.Frame()
	if a.dashboardTopologyView() != dashboardTopologyViewLanes || a.snapshotState().DashboardTopologyView != dashboardTopologyViewLanes {
		t.Fatalf("expected persisted DashboardTopologyView=%q, got sig=%q snap=%q", dashboardTopologyViewLanes, a.dashboardTopologyView(), a.snapshotState().DashboardTopologyView)
	}
}

// Expanding the map opens the UX 3 panoramic overlay with Active Exits rows and dismisses cleanly on Escape.
func TestDashboardMap_ExpandedPanoramicOverlayAndEscape(t *testing.T) {
	svcs := []config.Service{
		{ID: "svc-jp", Name: "JP-Tokyo-01", Protocol: config.ProtoVLESS, Engine: config.EngineSingBox, Server: "jp.example.com", ServerPort: 443},
	}
	a, tt, _ := newTestApp(t, svcs)
	a.mgr.SetStatus("svc-jp", runner.Status{State: runner.StateRunning, Latency: 48 * time.Millisecond})
	a.syncRuntimeSignals()
	a.setDashboardTopologyView(dashboardTopologyViewMap)
	a.setActiveTab(TabDashboard)
	tt.Frame()

	if err := tt.Click("btn-dash-expand-map"); err != nil {
		t.Fatalf("click expand map button: %v", err)
	}
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	if !a.dashboard.mapExpanded.Peek() {
		t.Fatalf("expected dashboard mapExpanded=true after clicking expand map")
	}

	// Click individual unfolded Active Exits row inside the panoramic overlay.
	if err := tt.Click("dash-map-exit-svc-jp"); err != nil {
		t.Fatalf("click active exit row in panoramic overlay: %v", err)
	}
	tt.Frame()
	if a.dashboard.selectedMapKey.Peek() != "JP-Tokyo" || a.dashboard.selectedMapNodeID.Peek() != "svc-jp" {
		t.Fatalf("expected exit row click to select node svc-jp in cluster JP-Tokyo, got key=%q node=%q", a.dashboard.selectedMapKey.Peek(), a.dashboard.selectedMapNodeID.Peek())
	}

	// Press Escape to dismiss panoramic overlay.
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	if a.dashboard.mapExpanded.Peek() {
		t.Fatalf("expected Escape to dismiss expanded map overlay")
	}
}

// Selecting a specific Active Exit node highlights its exact path (direct vs 2-hop relay) and toggles cleanly on re-click.
func TestDashboardMap_SelectActiveExitHighlightsSpecificPath(t *testing.T) {
	svcs := []config.Service{
		{ID: "svc-us-direct", Name: "US-Direct", Protocol: config.ProtoVLESS, Engine: config.EngineSingBox, Server: "198.51.100.10", ServerPort: 443},
		{ID: "svc-us-relay", Name: "US-Relay-HK", Protocol: config.ProtoVLESS, Engine: config.EngineSingBox, Server: "203.0.113.20", ServerPort: 443},
		{ID: "svc-jp", Name: "JP-Tokyo", Protocol: config.ProtoVLESS, Engine: config.EngineSingBox, Server: "192.0.2.30", ServerPort: 443},
	}
	a, tt, _ := newTestApp(t, svcs)
	a.regions.SetOriginGeo(telemetry.GeoPoint{CountryCode: "CN", City: "Shanghai", Lat: 31.23, Lon: 121.47, Valid: true})
	a.regions.SetRuntimeGeo("svc-us-direct", telemetry.GeoPoint{CountryCode: "US", City: "Los Angeles", Colo: "LAX", Lat: 33.94, Lon: -118.41, IP: "198.51.100.10", Valid: true})
	a.regions.SetEntryGeo("svc-us-direct", telemetry.GeoPoint{CountryCode: "US", City: "Los Angeles", Lat: 33.94, Lon: -118.41, IP: "198.51.100.10", Valid: true})
	a.regions.SetRuntimeGeo("svc-us-relay", telemetry.GeoPoint{CountryCode: "US", City: "Los Angeles", Colo: "LAX", Lat: 33.94, Lon: -118.41, IP: "198.51.100.99", Valid: true})
	a.regions.SetEntryGeo("svc-us-relay", telemetry.GeoPoint{CountryCode: "HK", City: "Hong Kong", Lat: 22.32, Lon: 114.17, IP: "203.0.113.20", Valid: true})
	a.regions.SetRuntimeGeo("svc-jp", telemetry.GeoPoint{CountryCode: "JP", City: "Tokyo", Colo: "NRT", Lat: 35.68, Lon: 139.65, IP: "192.0.2.30", Valid: true})

	a.mgr.SetStatus("svc-us-direct", runner.Status{State: runner.StateRunning, Latency: 140 * time.Millisecond})
	a.mgr.SetStatus("svc-us-relay", runner.Status{State: runner.StateRunning, Latency: 165 * time.Millisecond})
	a.mgr.SetStatus("svc-jp", runner.Status{State: runner.StateRunning, Latency: 48 * time.Millisecond})

	a.syncRuntimeSignals()
	a.setDashboardTopologyView(dashboardTopologyViewMap)
	a.setActiveTab(TabDashboard)
	tt.Frame()

	if err := tt.Click("btn-dash-expand-map"); err != nil {
		t.Fatalf("click expand map button: %v", err)
	}
	tt.Frame()
	tt.Advance(300 * time.Millisecond)

	unselectedImg := tt.Image()
	// Expanded panoramic map occupies the left region of the overlay (~x:[220..620], y:[80..600] in 900x660).
	mapRegion := image.Rect(230, 90, 610, 580)

	// Select the 2-hop relayed exit node.
	if err := tt.Click("dash-map-exit-svc-us-relay"); err != nil {
		t.Fatalf("click relayed exit row: %v", err)
	}
	tt.Frame()
	if a.dashboard.selectedMapNodeID.Peek() != "svc-us-relay" || a.dashboard.selectedMapKey.Peek() != "US-Los-Angeles" {
		t.Fatalf("expected relay node selected, got node=%q key=%q", a.dashboard.selectedMapNodeID.Peek(), a.dashboard.selectedMapKey.Peek())
	}
	relaySelectedImg := tt.Image()

	// Switch selection to the direct 1-hop exit node in the same destination city.
	if err := tt.Click("dash-map-exit-svc-us-direct"); err != nil {
		t.Fatalf("click direct exit row: %v", err)
	}
	tt.Frame()
	if a.dashboard.selectedMapNodeID.Peek() != "svc-us-direct" || a.dashboard.selectedMapKey.Peek() != "US-Los-Angeles" {
		t.Fatalf("expected direct node selected, got node=%q key=%q", a.dashboard.selectedMapNodeID.Peek(), a.dashboard.selectedMapKey.Peek())
	}
	directSelectedImg := tt.Image()

	countDiffPixels := func(imgA, imgB *image.RGBA, r image.Rectangle) int {
		if imgA == nil || imgB == nil {
			return 0
		}
		b := r.Intersect(imgA.Bounds()).Intersect(imgB.Bounds())
		diff := 0
		for y := b.Min.Y; y < b.Max.Y; y++ {
			for x := b.Min.X; x < b.Max.X; x++ {
				if imgA.RGBAAt(x, y) != imgB.RGBAAt(x, y) {
					diff++
				}
			}
		}
		return diff
	}

	if d := countDiffPixels(unselectedImg, relaySelectedImg, mapRegion); d < 50 {
		t.Fatalf("expected selecting relayed exit node to visually highlight its path on the map, diff pixels=%d", d)
	}
	if d := countDiffPixels(relaySelectedImg, directSelectedImg, mapRegion); d < 50 {
		t.Fatalf("expected switching from relayed node to direct node in same city to highlight a distinct path, diff pixels=%d", d)
	}

	// Re-clicking the already selected exit row clears selection cleanly.
	if err := tt.Click("dash-map-exit-svc-us-direct"); err != nil {
		t.Fatalf("re-click direct exit row to deselect: %v", err)
	}
	tt.Frame()
	if a.dashboard.selectedMapNodeID.Peek() != "" || a.dashboard.selectedMapKey.Peek() != "" {
		t.Fatalf("expected re-click to clear selection, got node=%q key=%q", a.dashboard.selectedMapNodeID.Peek(), a.dashboard.selectedMapKey.Peek())
	}
	if tt.Animating() || tt.FrameRequested() {
		t.Fatalf("expected idle expanded map after deselect not to keep requesting frames")
	}
	assertGraphHealthy(t, tt)
}

// Global map requests zero animation frames when idle or under ReduceMotion, animates when traffic flows, and stops animating when switched back to lanes.
func TestDashboardMap_IdleAndReduceMotionFrameBudget(t *testing.T) {
	svcs := []config.Service{
		{ID: "svc-jp", Name: "JP-Tokyo-01", Protocol: config.ProtoVLESS, Engine: config.EngineSingBox, Server: "jp.example.com", ServerPort: 443},
	}
	a, tt, _ := newTestApp(t, svcs)
	a.mgr.SetStatus("svc-jp", runner.Status{State: runner.StateRunning, Latency: 42 * time.Millisecond})
	a.syncRuntimeSignals()
	a.setDashboardTopologyView(dashboardTopologyViewMap)
	a.setActiveTab(TabDashboard)

	// 1. Idle map (0 B/s) must not ask for continuous animation frames.
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	if tt.Animating() || tt.FrameRequested() || tt.Timers() > 0 {
		t.Fatalf("expected idle global map (0 B/s) not to request extra frames (anim=%v req=%v timers=%d)", tt.Animating(), tt.FrameRequested(), tt.Timers())
	}

	// 2. Active outbound traffic schedules 30 fps telemetry pulse frames.
	now := time.Date(2026, 12, 12, 12, 0, 0, 0, time.UTC)
	a.traffic.SetClock(func() time.Time { return now })
	a.traffic.Sample(now)
	connID := a.traffic.OpenTrackedConn(telemetry.ActiveConnMeta{
		Network:        "tcp",
		AppName:        "Cursor",
		Target:         "api.openai.com",
		Port:           443,
		LaneID:         "preset-ai-services",
		OutboundNodeID: "svc-jp",
		OutboundLabel:  "JP-Tokyo-01",
	})
	a.traffic.AddConnBytes(connID, "Cursor", "preset-ai-services", "api.openai.com", 64*1024, 8*1024)
	a.traffic.Sample(now.Add(1 * time.Second))
	bumpRev(a.sig.telemetryRev)

	tt.Frame()
	if !(tt.Animating() || tt.FrameRequested() || tt.Timers() > 0) {
		t.Fatalf("expected active global map traffic to request 30fps paced animation frames")
	}

	// 3. Enabling ReduceMotion stops continuous map animation frames even with active traffic.
	tt.SetPreferences(ui.Preferences{ReduceMotion: true})
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	if tt.Animating() || tt.FrameRequested() || tt.Timers() > 0 {
		t.Fatalf("expected ReduceMotion global map not to request continuous frames (anim=%v req=%v timers=%d)", tt.Animating(), tt.FrameRequested(), tt.Timers())
	}

	// 4. Restoring normal motion and switching back to Routing Lanes stops map animation frames.
	tt.SetPreferences(ui.Preferences{ReduceMotion: false})
	if err := tt.Click("btn-dash-view-lanes"); err != nil {
		t.Fatalf("switch back to lanes view: %v", err)
	}
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	if tt.Animating() || tt.FrameRequested() || tt.Timers() > 0 {
		t.Fatalf("expected routing lanes view not to request continuous map animation frames (anim=%v req=%v timers=%d)", tt.Animating(), tt.FrameRequested(), tt.Timers())
	}
	assertGraphHealthy(t, tt)
}

// Adaptive expanded windows, cursor-anchored zoom, bounded pan, focus-path fit, and GPU fast-blit math preserve coordinates cleanly.
func TestMapCamera_ZoomPanFitAndFastBlit(t *testing.T) {
	cnOrigin, _ := telemetry.LookupCountryCoord("CN")
	jpPt, _ := telemetry.LookupCountryCoord("JP")
	hkPt, _ := telemetry.LookupCountryCoord("HK")
	usPt, _ := telemetry.LookupColoCoord("LAX")
	dePt, _ := telemetry.LookupCountryCoord("DE")

	for _, proj := range []mapProjection{mapProjectionEqualEarth, mapProjectionNaturalEarth, mapProjectionEquirectangular} {
		gw := globalMapWindowFor(proj)

		// 1. Expanded adaptive window zooms tightly on regional nodes and falls back to global on worldwide spread.
		regional := dashboardMapScene{
			Origin: cnOrigin,
			Clusters: []dashboardMapCluster{
				{Key: "JP-Tokyo", CountryCode: "JP", Lat: jpPt.Lat, Lon: jpPt.Lon},
				{Key: "HK", CountryCode: "HK", Lat: hkPt.Lat, Lon: hkPt.Lon},
			},
		}
		regWin := computeExpandedMapWindow(proj, regional, 1.8)
		if regWin == gw || regWin.spanX() >= gw.spanX()*0.62 {
			t.Fatalf("[%s] expected expanded regional window to zoom in tightly, got %+v vs global %+v", proj, regWin, gw)
		}

		worldwide := dashboardMapScene{
			Origin: cnOrigin,
			Clusters: []dashboardMapCluster{
				{Key: "DE", CountryCode: "DE", Lat: dePt.Lat, Lon: dePt.Lon},
				{Key: "US-LAX", CountryCode: "US", Lat: usPt.Lat, Lon: usPt.Lon},
			},
			Exits: []dashboardMapExitNode{
				{NodeID: "svc-us", ClusterKey: "US-LAX", Lat: usPt.Lat, Lon: usPt.Lon, PlotRelay: true, EntryGeo: hkPt},
			},
		}
		if w := computeExpandedMapWindow(proj, worldwide, 1.8); w != gw {
			t.Fatalf("[%s] expected worldwide spread to fall back to global window %+v, got %+v", proj, gw, w)
		}

		// 2. Focusing a selected relayed node frames Origin + Relay + Exit tightly.
		focusWin, ok := computeFocusPathMapWindow(proj, worldwide, "US-LAX", "svc-us", 1.8)
		if !ok || focusWin == gw {
			t.Fatalf("[%s] expected focus window for selected relayed node, got ok=%v win=%+v", proj, ok, focusWin)
		}
		hkX, _ := projectGeoToPlanar(proj, hkPt.Lon, hkPt.Lat)
		usX, _ := projectGeoToPlanar(proj, usPt.Lon, usPt.Lat)
		if hkX < focusWin.minX || usX > focusWin.maxX {
			t.Fatalf("[%s] expected focus window %+v to contain HK relay (%.2f) and LAX exit (%.2f)", proj, focusWin, hkX, usX)
		}

		// 3. Cursor-anchored zoom keeps the projected point under (px, py) stationary and clamps cleanly.
		vp := ui.Rect{X: 10, Y: 20, W: 600, H: 300}
		px, py := float32(430), float32(110)
		xBefore := gw.minX + ((px-vp.X)/vp.W)*gw.spanX()
		yBefore := gw.maxY - ((py-vp.Y)/vp.H)*gw.spanY()

		zoomed := zoomMapWindowAt(proj, gw, vp, px, py, 2.0, vp.W/vp.H)
		if mapWindowZoomLevel(proj, zoomed) <= 1.5 {
			t.Fatalf("[%s] expected 2x zoom to shrink horizontal span, got %+v (zoom=%.2f)", proj, zoomed, mapWindowZoomLevel(proj, zoomed))
		}
		xAfter := zoomed.minX + ((px-vp.X)/vp.W)*zoomed.spanX()
		yAfter := zoomed.maxY - ((py-vp.Y)/vp.H)*zoomed.spanY()
		if math.Abs(float64(xAfter-xBefore)) > float64(gw.spanX()*0.005) || math.Abs(float64(yAfter-yBefore)) > float64(gw.spanY()*0.01) {
			t.Fatalf("[%s] expected cursor anchor (%.3f, %.3f) to stay fixed under zoom, got (%.3f, %.3f)", proj, xBefore, yBefore, xAfter, yAfter)
		}

		// Repeated zoom-in respects minimum 110m span; zoom-out snaps back to global window.
		maxZoomed := zoomed
		for range 12 {
			maxZoomed = zoomMapWindowAt(proj, maxZoomed, vp, px, py, 1.5, vp.W/vp.H)
		}
		if maxZoomed.spanX() < gw.spanX()*mapMinManualFracX-1e-3 || maxZoomed.spanY() < gw.spanY()*mapMinManualFracY-1e-3 {
			t.Fatalf("[%s] expected max zoom span to respect minimum bounds, got %+v", proj, maxZoomed)
		}
		zoomedOut := zoomMapWindowAt(proj, gw, vp, px, py, 0.5, vp.W/vp.H)
		if zoomedOut != gw {
			t.Fatalf("[%s] expected zooming out from global to stay global, got %+v", proj, zoomedOut)
		}

		// 4. Pan preserves exact span even when hitting world edge.
		panned := panMapWindowBy(proj, zoomed, vp, 5000, -5000)
		if math.Abs(float64(panned.spanX()-zoomed.spanX())) > 1e-3 || math.Abs(float64(panned.spanY()-zoomed.spanY())) > 1e-3 {
			t.Fatalf("[%s] expected clamped pan to preserve window span: before=%+v after=%+v", proj, zoomed, panned)
		}
		if panned.minX < gw.minX-1e-4 || panned.maxX > gw.maxX+1e-4 || panned.minY < gw.minY-1e-4 || panned.maxY > gw.maxY+1e-4 {
			t.Fatalf("[%s] expected panned window within global bounds %+v, got %+v", proj, gw, panned)
		}

		// 5. GPU fast-blit rect maps a cached geographic point onto the exact same screen pixel as projectInWindow.
		bounds := ui.Rect{X: 0, Y: 0, W: 620, H: 340}
		dest := mapCachedBasemapDestRect(bounds, vp, gw, vp, zoomed)
		oldX, oldY := projectInWindow(proj, jpPt.Lon, jpPt.Lat, gw, vp)
		newX, newY := projectInWindow(proj, jpPt.Lon, jpPt.Lat, zoomed, vp)
		mappedX := dest.X + (oldX-bounds.X)/bounds.W*dest.W
		mappedY := dest.Y + (oldY-bounds.Y)/bounds.H*dest.H
		if math.Abs(float64(mappedX-newX)) > 0.5 || math.Abs(float64(mappedY-newY)) > 0.5 {
			t.Fatalf("[%s] expected fast-blit transform to align JP anchor: mapped=(%.2f,%.2f) expected=(%.2f,%.2f)", proj, mappedX, mappedY, newX, newY)
		}
	}
}

// Expanded map supports button zoom, wheel zoom with settle re-rasterization, drag pan, focus-path fit, and zero idle frames; compact map wheel does not hijack page scroll.
func TestDashboardMap_ExpandedZoomPanFitAndIdleBudget(t *testing.T) {
	svcs := []config.Service{
		{ID: "svc-de", Name: "DE-Frankfurt", Protocol: config.ProtoVLESS, Engine: config.EngineSingBox, Server: "198.51.100.1", ServerPort: 443},
		{ID: "svc-us", Name: "US-LosAngeles", Protocol: config.ProtoVLESS, Engine: config.EngineSingBox, Server: "203.0.113.2", ServerPort: 443},
	}
	a, tt, _ := newTestApp(t, svcs)
	a.regions.SetOriginGeo(telemetry.GeoPoint{CountryCode: "CN", City: "Shanghai", Lat: 31.23, Lon: 121.47, Valid: true})
	a.regions.SetRuntimeGeo("svc-de", telemetry.GeoPoint{CountryCode: "DE", City: "Frankfurt", Colo: "FRA", Lat: 50.11, Lon: 8.68, Valid: true})
	a.regions.SetRuntimeGeo("svc-us", telemetry.GeoPoint{CountryCode: "US", City: "Los Angeles", Colo: "LAX", Lat: 33.94, Lon: -118.41, Valid: true})
	a.mgr.SetStatus("svc-de", runner.Status{State: runner.StateRunning, Latency: 150 * time.Millisecond})
	a.mgr.SetStatus("svc-us", runner.Status{State: runner.StateRunning, Latency: 145 * time.Millisecond})

	a.syncRuntimeSignals()
	a.setDashboardTopologyView(dashboardTopologyViewMap)
	a.setActiveTab(TabDashboard)
	tt.Frame()

	// 1. Plain wheel scroll over compact map (without Cmd/Ctrl) must NOT hijack scroll into map zoom.
	tt.Scroll(ui.Point{X: 620, Y: 180}, 0, -40)
	tt.Frame()
	if a.dashboardMapCam.Manual {
		t.Fatalf("expected plain wheel over compact map not to hijack page scroll into manual zoom")
	}

	// 2. Open expanded panoramic map (worldwide DE + US starts at 1.0x global view).
	if err := tt.Click("btn-dash-expand-map"); err != nil {
		t.Fatalf("open expanded map: %v", err)
	}
	tt.Frame()
	tt.Advance(300 * time.Millisecond)

	// Click + button to zoom in immediately.
	if err := tt.Click("btn-dash-map-zoom-in"); err != nil {
		t.Fatalf("click zoom in: %v", err)
	}
	tt.Frame()
	if !a.dashboardExpandedMapCam.Manual {
		t.Fatalf("expected zoom-in button to switch expanded camera to Manual mode")
	}
	proj := a.dashboardMapProjection()
	zAfterPlus := mapWindowZoomLevel(proj, a.dashboardExpandedMapCam.Window)
	if zAfterPlus <= 1.25 {
		t.Fatalf("expected zoom level > 1.25x after clicking +, got %.2f", zAfterPlus)
	}

	// 3. Mouse wheel zoom over expanded map uses fast-blit first, then settles into crisp cached bitmap after 130ms.
	tt.Scroll(ui.Point{X: 420, Y: 320}, 0, -60)
	tt.Frame()
	zAfterWheel := mapWindowZoomLevel(proj, a.dashboardExpandedMapCam.Window)
	if zAfterWheel <= zAfterPlus {
		t.Fatalf("expected wheel-up over expanded map to zoom further in: before=%.2f after=%.2f", zAfterPlus, zAfterWheel)
	}
	tt.Advance(220 * time.Millisecond)
	tt.Frame()
	if a.dashboardExpandedMapCanvas.win != a.dashboardExpandedMapCam.Window {
		t.Fatalf("expected basemap cache to re-rasterize to settled window after settle delay: cache=%+v cam=%+v",
			a.dashboardExpandedMapCanvas.win, a.dashboardExpandedMapCam.Window)
	}
	if tt.Animating() || tt.FrameRequested() {
		t.Fatalf("expected idle expanded map after zoom settle not to request continuous frames")
	}

	// 4. Dragging across expanded map surface pans the window smoothly and settles with zero idle frames.
	winBeforePan := a.dashboardExpandedMapCam.Window
	tt.Drag(ui.Point{X: 420, Y: 320}, ui.Point{X: 480, Y: 340})
	tt.Frame()
	if a.dashboardExpandedMapCam.Window == winBeforePan {
		t.Fatalf("expected dragging expanded map to pan camera window")
	}
	tt.Advance(220 * time.Millisecond)
	tt.Frame()
	if tt.Animating() || tt.FrameRequested() {
		t.Fatalf("expected idle expanded map after pan settle not to request continuous frames")
	}

	// 5. Select US exit row and click Fit button -> focuses on selected path; click Fit again -> resets to auto-fit.
	if err := tt.Click("dash-map-exit-svc-us"); err != nil {
		t.Fatalf("select US exit row: %v", err)
	}
	tt.Frame()
	if err := tt.Click("btn-dash-map-fit"); err != nil {
		t.Fatalf("click Fit to focus selected path: %v", err)
	}
	tt.Frame()
	if !a.dashboardExpandedMapCam.Manual || a.dashboardExpandedMapCam.Window == globalMapWindowFor(proj) {
		t.Fatalf("expected Fit with selected node to focus tightly on selected path, got %+v", a.dashboardExpandedMapCam.Window)
	}
	if err := tt.Click("btn-dash-map-fit"); err != nil {
		t.Fatalf("click Fit second time to reset to auto-fit: %v", err)
	}
	tt.Frame()
	if a.dashboardExpandedMapCam.Manual {
		t.Fatalf("expected second Fit click to reset expanded camera back to Auto-Fit")
	}
}

// Cycling map projections via compact and expanded map buttons switches Equal Earth -> Natural Earth -> Equirectangular, persists settings, resets manual zoom, re-rasterizes basemap caches, and stays idle.
func TestDashboardMap_ProjectionSwitchingPersistenceAndIdleBudget(t *testing.T) {
	svcs := []config.Service{
		{ID: "svc-de", Name: "DE-Frankfurt", Protocol: config.ProtoVLESS, Engine: config.EngineSingBox, Server: "198.51.100.1", ServerPort: 443},
		{ID: "svc-us", Name: "US-LosAngeles", Protocol: config.ProtoVLESS, Engine: config.EngineSingBox, Server: "203.0.113.2", ServerPort: 443},
	}
	a, tt, _ := newTestApp(t, svcs)
	a.regions.SetOriginGeo(telemetry.GeoPoint{CountryCode: "CN", City: "Shanghai", Lat: 31.23, Lon: 121.47, Valid: true})
	a.regions.SetRuntimeGeo("svc-de", telemetry.GeoPoint{CountryCode: "DE", City: "Frankfurt", Colo: "FRA", Lat: 50.11, Lon: 8.68, Valid: true})
	a.regions.SetRuntimeGeo("svc-us", telemetry.GeoPoint{CountryCode: "US", City: "Los Angeles", Colo: "LAX", Lat: 33.94, Lon: -118.41, Valid: true})
	a.mgr.SetStatus("svc-de", runner.Status{State: runner.StateRunning, Latency: 150 * time.Millisecond})
	a.mgr.SetStatus("svc-us", runner.Status{State: runner.StateRunning, Latency: 145 * time.Millisecond})

	a.syncRuntimeSignals()
	a.setDashboardTopologyView(dashboardTopologyViewMap)
	a.setActiveTab(TabDashboard)
	tt.Frame()
	tt.Frame()

	// Default projection is Equal Earth and basemap cache matches it.
	if got := a.dashboardMapProjection(); got != mapProjectionEqualEarth {
		t.Fatalf("expected default map projection %q, got %q", mapProjectionEqualEarth, got)
	}
	if a.dashboardMapCanvas.proj != mapProjectionEqualEarth {
		t.Fatalf("expected compact basemap cache projection %q, got %q", mapProjectionEqualEarth, a.dashboardMapCanvas.proj)
	}

	// Compact switcher cycles Equal Earth -> Natural Earth -> Equirectangular -> Equal Earth.
	wantOrder := []mapProjection{mapProjectionNaturalEarth, mapProjectionEquirectangular, mapProjectionEqualEarth}
	for _, want := range wantOrder {
		if err := tt.Click("btn-dash-map-projection"); err != nil {
			t.Fatalf("click compact projection toggle for %q: %v", want, err)
		}
		tt.Frame()
		if a.snapshotState().DashboardMapProjection != string(want) || a.dashboardMapProjection() != want {
			t.Fatalf("expected persisted map projection %q, got snap=%q sig=%q", want, a.snapshotState().DashboardMapProjection, a.dashboardMapProjection())
		}
		if a.dashboardMapCanvas.proj != want {
			t.Fatalf("expected compact basemap cache to re-rasterize for %q, got %q", want, a.dashboardMapCanvas.proj)
		}
	}

	// Open expanded map, zoom in manually, then click expanded projection pill -> switches projection and resets manual camera.
	if err := tt.Click("btn-dash-expand-map"); err != nil {
		t.Fatalf("open expanded map: %v", err)
	}
	tt.Frame()
	tt.Advance(300 * time.Millisecond)

	if err := tt.Click("btn-dash-map-zoom-in"); err != nil {
		t.Fatalf("zoom in expanded map: %v", err)
	}
	tt.Frame()
	if !a.dashboardExpandedMapCam.Manual {
		t.Fatalf("expected expanded camera to be Manual after zoom-in")
	}

	if err := tt.Click("btn-dash-map-exp-projection"); err != nil {
		t.Fatalf("click expanded projection pill: %v", err)
	}
	tt.Frame()
	if a.dashboardMapProjection() != mapProjectionNaturalEarth {
		t.Fatalf("expected expanded projection toggle to switch to %q, got %q", mapProjectionNaturalEarth, a.dashboardMapProjection())
	}
	if a.dashboardExpandedMapCam.Manual {
		t.Fatalf("expected switching projection to reset manual camera state")
	}
	if a.dashboardExpandedMapCanvas.proj != mapProjectionNaturalEarth {
		t.Fatalf("expected expanded basemap cache projection %q, got %q", mapProjectionNaturalEarth, a.dashboardExpandedMapCanvas.proj)
	}
	if tt.Animating() || tt.FrameRequested() || tt.Timers() != 0 {
		t.Fatalf("expected idle expanded map after projection switch to request zero frames/timers (anim=%v frame=%v timers=%d)",
			tt.Animating(), tt.FrameRequested(), tt.Timers())
	}
	assertGraphHealthy(t, tt)
}

// Regression: when Local Direct (preset-cn-direct) has WARP enabled, its traffic exits via Cloudflare WARP
// and must not be double-counted into Local Direct, avoiding duplicate Active Exits with identical throughput.
func TestDashboardMap_DirectWarpDoesNotDuplicateLocalDirect(t *testing.T) {
	a, _, _ := newTestApp(t, nil)
	a.regions.SetOriginGeo(telemetry.GeoPoint{CountryCode: "CN", City: "Shanghai", Lat: 31.23, Lon: 121.47, Valid: true})
	a.regions.SetRuntimeGeo(config.BuiltinWarpServiceID, telemetry.GeoPoint{CountryCode: "HK", City: "Hong Kong", Colo: "HKG", Lat: 22.32, Lon: 114.17, Valid: true})
	a.mgr.SetStatus(config.BuiltinWarpServiceID, runner.Status{State: runner.StateRunning, Latency: 38 * time.Millisecond})
	a.tracker.RecordProbe(config.BuiltinWarpServiceID, 38*time.Millisecond)

	lanes := []dashboardLaneItem{
		{
			ID:               "preset-cn-direct",
			Name:             "CN Direct",
			RegionCode:       "CN",
			PrimaryNode:      "WARP",
			PrimaryWarpBadge: "MASQUE",
			CandidateNodeID:  []string{config.BuiltinWarpServiceID},
			DownloadBps:      120_000,
			UploadBps:        15_000,
			IsDirect:         true, // Mirrors buildLaneFromRule for isDirectWarpRule(r)
		},
	}
	outboundStats := map[string]telemetry.OutboundTrafficStats{
		config.BuiltinWarpServiceID: {
			OutboundNodeID: config.BuiltinWarpServiceID,
			DownloadBps:    120_000,
			UploadBps:      15_000,
			ActiveConns:    4,
			LaneIDs:        []string{"preset-cn-direct"},
		},
	}

	scene := a.buildDashboardMapScene(nil, lanes, outboundStats)
	if scene.DirectRateBps != 0 || scene.DirectConns != 0 {
		t.Fatalf("expected WARP-routed CN Direct not to duplicate into Local Direct, got rate=%.0f conns=%d", scene.DirectRateBps, scene.DirectConns)
	}
	if len(scene.Exits) != 1 || scene.Exits[0].NodeID != config.BuiltinWarpServiceID {
		t.Fatalf("expected single Cloudflare WARP active exit, got %+v", scene.Exits)
	}
	warpExit := scene.Exits[0]
	if warpExit.totalRate() != 135_000 || !warpExit.HasEWMA || warpExit.EWMAMs != 38 || warpExit.locationLabel() != "Hong Kong (WARP)" {
		t.Fatalf("unexpected Cloudflare WARP active exit: %+v label=%q", warpExit, warpExit.locationLabel())
	}

	// If real local LAN traffic also exists alongside WARP-routed CN Direct, Local Direct shows ONLY the LAN traffic.
	outboundStats["direct"] = telemetry.OutboundTrafficStats{
		OutboundNodeID: "direct",
		DownloadBps:    2_000,
		UploadBps:      500,
		ActiveConns:    1,
		LaneIDs:        []string{"preset-lan-direct"},
	}
	scene2 := a.buildDashboardMapScene(nil, lanes, outboundStats)
	if scene2.DirectRateBps != 2_500 || scene2.DirectConns != 1 {
		t.Fatalf("expected Local Direct to show only true direct LAN traffic (2500 B/s), got %.0f", scene2.DirectRateBps)
	}

	// Regression: before builtin-warp resolves its real egress city, Active Exits still lists it
	// without fabricating a synthetic offset pin (e.g. origin+12°E) on the geographic map.
	a.regions = telemetry.NewRegionResolver()
	a.regions.SetOriginGeo(telemetry.GeoPoint{CountryCode: "CN", City: "Shanghai", Lat: 31.23, Lon: 121.47, Valid: true})
	sceneUnprobed := a.buildDashboardMapScene(nil, lanes, outboundStats)
	if len(sceneUnprobed.Exits) != 1 || sceneUnprobed.Exits[0].NodeID != config.BuiltinWarpServiceID {
		t.Fatalf("expected unprobed builtin-warp to remain in Active Exits, got %+v", sceneUnprobed.Exits)
	}
	if len(sceneUnprobed.Clusters) != 0 {
		t.Fatalf("expected unprobed builtin-warp not to plot a synthetic offset cluster on the map, got %+v", sceneUnprobed.Clusters)
	}
}

// Regression: when two clusters occupy the same city (e.g. Proxy HK and Cloudflare WARP HK),
// selecting either route renders its anchor marker cleanly on top of the dimmed co-located dot.
func TestDashboardMap_SelectedRouteNodesRenderOnTopOfSameCityPeers(t *testing.T) {
	svcs := []config.Service{
		{ID: "svc-hk", Name: "HK-01", Protocol: config.ProtoVLESS, Engine: config.EngineSingBox, Server: "198.51.100.1", ServerPort: 443},
	}
	a, tt, _ := newTestApp(t, svcs)
	hkGeo := telemetry.GeoPoint{CountryCode: "HK", City: "Hong Kong", Colo: "HKG", Lat: 22.32, Lon: 114.17, Valid: true}
	a.regions.SetOriginGeo(telemetry.GeoPoint{CountryCode: "CN", City: "Shanghai", Lat: 31.23, Lon: 121.47, Valid: true})
	a.regions.SetRuntimeGeo("svc-hk", hkGeo)
	a.regions.SetRuntimeGeo(config.BuiltinWarpServiceID, hkGeo)
	a.mgr.SetStatus("svc-hk", runner.Status{State: runner.StateRunning, Latency: 35 * time.Millisecond})
	a.mgr.SetStatus(config.BuiltinWarpServiceID, runner.Status{State: runner.StateRunning, Latency: 42 * time.Millisecond})

	now := time.Date(2026, 12, 12, 12, 0, 0, 0, time.UTC)
	a.traffic.SetClock(func() time.Time { return now })
	a.traffic.Sample(now)
	c1 := a.traffic.OpenTrackedConn(telemetry.ActiveConnMeta{
		Network: "tcp", AppName: "Browser", Target: "example.com", Port: 443,
		LaneID: "final", OutboundNodeID: "svc-hk", OutboundLabel: "HK-01",
	})
	c2 := a.traffic.OpenTrackedConn(telemetry.ActiveConnMeta{
		Network: "tcp", AppName: "Chat", Target: "cn.example.com", Port: 443,
		LaneID: "preset-cn-direct", OutboundNodeID: config.BuiltinWarpServiceID, OutboundLabel: "Cloudflare WARP",
	})
	a.traffic.AddConnBytes(c1, "Browser", "final", "example.com", 64*1024, 4*1024)
	a.traffic.AddConnBytes(c2, "Chat", "preset-cn-direct", "cn.example.com", 32*1024, 2*1024)
	a.traffic.Sample(now.Add(1 * time.Second))

	tt.SetPreferences(ui.Preferences{ReduceMotion: true})
	a.syncRuntimeSignals()
	bumpRev(a.sig.telemetryRev)
	a.setDashboardTopologyView(dashboardTopologyViewMap)
	a.setActiveTab(TabDashboard)
	tt.Frame()
	if err := tt.Click("btn-dash-expand-map"); err != nil {
		t.Fatalf("open expanded map: %v", err)
	}
	tt.Frame()
	tt.Advance(300 * time.Millisecond)

	// Select Proxy HK: its blue anchor must render on top of the co-located WARP HK anchor.
	if err := tt.Click("dash-map-exit-svc-hk"); err != nil {
		t.Fatalf("select Proxy HK exit row: %v", err)
	}
	tt.Frame()
	imgProxySel := tt.Image()

	// Select Cloudflare WARP HK: its amber anchor must render on top of the co-located Proxy HK anchor.
	if err := tt.Click("dash-map-exit-" + config.BuiltinWarpServiceID); err != nil {
		t.Fatalf("select WARP HK exit row: %v", err)
	}
	tt.Frame()
	imgWarpSel := tt.Image()

	// Verify the expanded map area around Hong Kong visibly switches between blue-dominant (Proxy) and amber-dominant (WARP).
	var blueWinsProxy, amberWinsWarp int
	b := image.Rect(230, 90, 610, 580).Intersect(imgProxySel.Bounds())
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			p1 := imgProxySel.RGBAAt(x, y)
			p2 := imgWarpSel.RGBAAt(x, y)
			if p1 == p2 {
				continue
			}
			if int(p1.B)-int(p1.R) > 60 {
				blueWinsProxy++
			}
			if int(p2.R)-int(p2.B) > 60 {
				amberWinsWarp++
			}
		}
	}
	if blueWinsProxy < 25 || amberWinsWarp < 25 {
		t.Fatalf("expected co-located HK selection to render blue Proxy on top (%d px) vs amber WARP on top (%d px)", blueWinsProxy, amberWinsWarp)
	}
}

// Regression: active trajectories and their markers must render above inactive nodes (instead of idle dots occluding active arcs or co-located active hubs).
func TestDashboardMap_ActiveTrajectoryRendersAboveInactiveNodes(t *testing.T) {
	svcs := []config.Service{
		{ID: "svc-hk-idle", Name: "HK-Idle", Protocol: config.ProtoVLESS, Engine: config.EngineSingBox, Server: "198.51.100.1", ServerPort: 443},
	}
	a, tt, _ := newTestApp(t, svcs)
	hkGeo := telemetry.GeoPoint{CountryCode: "HK", City: "Hong Kong", Colo: "HKG", Lat: 22.32, Lon: 114.17, Valid: true}
	a.regions.SetOriginGeo(telemetry.GeoPoint{CountryCode: "CN", City: "Shanghai", Lat: 31.23, Lon: 121.47, Valid: true})
	a.regions.SetRuntimeGeo("svc-hk-idle", hkGeo)
	a.regions.SetRuntimeGeo(config.BuiltinWarpServiceID, hkGeo)
	a.mgr.SetStatus("svc-hk-idle", runner.Status{State: runner.StateRunning, Latency: 35 * time.Millisecond})
	a.mgr.SetStatus(config.BuiltinWarpServiceID, runner.Status{State: runner.StateRunning, Latency: 42 * time.Millisecond})

	// Only Cloudflare WARP (amber) has active traffic; HK-Idle proxy has 0 B/s.
	now := time.Date(2026, 12, 12, 12, 0, 0, 0, time.UTC)
	a.traffic.SetClock(func() time.Time { return now })
	a.traffic.Sample(now)
	connID := a.traffic.OpenTrackedConn(telemetry.ActiveConnMeta{
		Network: "tcp", AppName: "Browser", Target: "example.com", Port: 443,
		LaneID: "preset-cn-direct", OutboundNodeID: config.BuiltinWarpServiceID, OutboundLabel: "Cloudflare WARP",
	})
	a.traffic.AddConnBytes(connID, "Browser", "preset-cn-direct", "example.com", 64*1024, 4*1024)
	a.traffic.Sample(now.Add(1 * time.Second))

	tt.SetPreferences(ui.Preferences{ReduceMotion: true})
	a.syncRuntimeSignals()
	bumpRev(a.sig.telemetryRev)
	a.setDashboardTopologyView(dashboardTopologyViewMap)
	a.setActiveTab(TabDashboard)
	tt.Frame()
	if err := tt.Click("btn-dash-expand-map"); err != nil {
		t.Fatalf("open expanded map: %v", err)
	}
	tt.Frame()
	tt.Advance(300 * time.Millisecond)

	// With nothing selected, active amber WARP trajectory and marker must sit on top of the co-located idle gray Proxy dot.
	img := tt.Image()
	b := image.Rect(230, 90, 610, 580).Intersect(img.Bounds())
	amberPixels := 0
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			px := img.RGBAAt(x, y)
			if int(px.R)-int(px.B) > 60 {
				amberPixels++
			}
		}
	}
	if amberPixels < 30 {
		t.Fatalf("expected active amber WARP route to render above co-located idle Proxy node, found only %d amber pixels", amberPixels)
	}
}

// Regression: intermediate relay labels on the panoramic map previously rendered even when idle (unlike the compact map); they must stay hidden when idle and appear only when traffic is active or the route is focused.
func TestDashboardMap_ExpandedRelayLabelOnlyWhenActiveOrFocused(t *testing.T) {
	svcs := []config.Service{
		{ID: "svc-us-relay", Name: "US-Via-HK", Protocol: config.ProtoVLESS, Engine: config.EngineSingBox, Server: "198.51.100.5", ServerPort: 443},
	}
	a, tt, _ := newTestApp(t, svcs)
	tt.Resize(1200, 780)
	tt.SetPreferences(ui.Preferences{ReduceMotion: true})
	cnGeo := telemetry.GeoPoint{CountryCode: "CN", City: "Shanghai", Lat: 31.23, Lon: 121.47, Valid: true}
	hkGeo := telemetry.GeoPoint{CountryCode: "HK", City: "Hong Kong", Lat: 22.32, Lon: 114.17, Valid: true}
	usGeo := telemetry.GeoPoint{CountryCode: "US", City: "San Jose", Lat: 37.34, Lon: -121.89, Valid: true}
	a.regions.SetOriginGeo(cnGeo)
	a.regions.SetRuntimeGeo("svc-us-relay", usGeo)
	a.regions.SetEntryGeo("svc-us-relay", hkGeo)
	a.mgr.SetStatus("svc-us-relay", runner.Status{State: runner.StateRunning, Latency: 120 * time.Millisecond})
	a.syncRuntimeSignals()
	a.setDashboardTopologyView(dashboardTopologyViewMap)
	a.setActiveTab(TabDashboard)
	tt.Frame()

	if err := tt.Click("btn-dash-expand-map"); err != nil {
		t.Fatalf("open expanded map: %v", err)
	}
	// Move cursor off the map so hover does not force the relay label visible.
	tt.MoveTo(ui.Point{X: 5, Y: 5})
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	tt.Frame()

	origRect, ok := tt.Find("dash-map-exp-origin")
	if !ok {
		t.Fatalf("expected expanded map origin button to be present")
	}
	proj := a.dashboardExpandedMapCanvas.proj
	win := a.dashboardExpandedMapCanvas.win
	relVP := a.dashboardExpandedMapCanvas.vp
	oxRel, oyRel := projectInWindow(proj, cnGeo.Lon, cnGeo.Lat, win, relVP)
	hkRelX, hkRelY := projectInWindow(proj, hkGeo.Lon, hkGeo.Lat, win, relVP)
	origCenterX := origRect.X + origRect.W*0.5
	origCenterY := origRect.Y + origRect.H*0.5
	hkScreenX := int(math.Round(float64(origCenterX + (hkRelX - oxRel))))
	hkScreenY := int(math.Round(float64(origCenterY + (hkRelY - oyRel))))

	// Sample strictly to the left of the HK relay diamond (clear of both northeast & east trajectory legs).
	labelBox := image.Rect(hkScreenX-58, hkScreenY-6, hkScreenX-7, hkScreenY+7)
	countDarkTextPixels := func(img *image.RGBA) int {
		b := labelBox.Intersect(img.Bounds())
		n := 0
		for y := b.Min.Y; y < b.Max.Y; y++ {
			for x := b.Min.X; x < b.Max.X; x++ {
				px := img.RGBAAt(x, y)
				if px.R < 185 && px.G < 185 && px.B < 185 {
					n++
				}
			}
		}
		return n
	}

	if darkIdle := countDarkTextPixels(tt.Image()); darkIdle > 0 {
		t.Fatalf("expected idle panoramic relay diamond not to render a text label, found %d dark pixels in %v", darkIdle, labelBox)
	}

	// Activate traffic on the relayed node -> relay label must now render cleanly beside the diamond.
	now := time.Date(2026, 12, 13, 12, 0, 0, 0, time.UTC)
	a.traffic.SetClock(func() time.Time { return now })
	a.traffic.Sample(now)
	cid := a.traffic.OpenTrackedConn(telemetry.ActiveConnMeta{
		Network: "tcp", AppName: "Browser", Target: "example.com", Port: 443,
		LaneID: "final", OutboundNodeID: "svc-us-relay", OutboundLabel: "US-Via-HK",
	})
	a.traffic.AddConnBytes(cid, "Browser", "final", "example.com", 64*1024, 4*1024)
	a.traffic.Sample(now.Add(1 * time.Second))
	bumpRev(a.sig.telemetryRev)
	tt.Frame()

	if darkActive := countDarkTextPixels(tt.Image()); darkActive < 20 {
		t.Fatalf("expected active panoramic relay route to display its relay label, found only %d dark pixels in %v", darkActive, labelBox)
	}
	assertGraphHealthy(t, tt)
}

// Active Exits decouples panel order from map cluster throughput priority, keeps active exits in stable config order across speed/EWMA swings, and enforces 15s cooldown hysteresis before demoting to standby.
func TestDashboardMap_ActiveExitsDecoupledStableOrderAndCooldown(t *testing.T) {
	svcs := []config.Service{
		{ID: "svc-a", Name: "JP-Tokyo-01", Protocol: config.ProtoVLESS, Engine: config.EngineSingBox},
		{ID: "svc-b", Name: "US-Los Angeles-01", Protocol: config.ProtoVLESS, Engine: config.EngineSingBox},
		{ID: "svc-c", Name: "SG-Singapore-01", Protocol: config.ProtoVLESS, Engine: config.EngineSingBox},
		{ID: "svc-d", Name: "DE-Frankfurt-01", Protocol: config.ProtoVLESS, Engine: config.EngineSingBox},
	}
	a, _, _ := newTestApp(t, svcs)
	now := time.Date(2026, 12, 13, 12, 0, 0, 0, time.UTC)
	a.dashboard.exitOrder.clockNow = func() time.Time { return now }

	for _, id := range []string{"svc-a", "svc-b", "svc-c", "svc-d"} {
		a.mgr.SetStatus(id, runner.Status{State: runner.StateRunning, Latency: 80 * time.Millisecond})
	}
	// Make svc-b have a much better EWMA score than svc-a so poolNodes sorts svc-b ahead of svc-a.
	a.tracker.RecordProbe("svc-a", 180*time.Millisecond)
	a.tracker.RecordProbe("svc-b", 35*time.Millisecond)

	exitIDsAndTiers := func(exits []dashboardMapExitNode) ([]string, []bool) {
		ids := make([]string, len(exits))
		tiers := make([]bool, len(exits))
		for i, nd := range exits {
			ids[i] = nd.NodeID
			tiers[i] = nd.IsActiveTier
		}
		return ids, tiers
	}

	// Tick 1: svc-b has 5x higher live speed and lower EWMA than svc-a, yet Active Exits keeps
	// stable config order (svc-a before svc-b) while map clusters still prioritize svc-b (US).
	poolNodes := a.buildDashboardPoolNodes(a.mgr.RunningServiceIDs())
	stats1 := map[string]telemetry.OutboundTrafficStats{
		"svc-a": {OutboundNodeID: "svc-a", DownloadBps: 1000, ActiveConns: 1},
		"svc-b": {OutboundNodeID: "svc-b", DownloadBps: 5000, ActiveConns: 4},
	}
	sc1 := a.buildDashboardMapScene(poolNodes, nil, stats1)
	if len(sc1.Clusters) == 0 || sc1.Clusters[0].Key != "US-Los-Angeles" {
		t.Fatalf("expected map clusters to keep throughput priority (US first), got %+v", sc1.Clusters)
	}
	if sc1.MaxExitRate != 5000 {
		t.Fatalf("expected MaxExitRate=5000, got %v", sc1.MaxExitRate)
	}
	ids1, tiers1 := exitIDsAndTiers(sc1.Exits)
	wantIDs1 := []string{"svc-a", "svc-b", "svc-c", "svc-d"}
	wantTiers1 := []bool{true, true, false, false}
	for i := range wantIDs1 {
		if ids1[i] != wantIDs1[i] || tiers1[i] != wantTiers1[i] {
			t.Fatalf("tick 1: expected exits %v tiers %v, got %v tiers %v", wantIDs1, wantTiers1, ids1, tiers1)
		}
	}

	// Tick 2 (t+1s): speeds and EWMA invert -> map clusters flip to JP first, Active Exits does not move.
	now = now.Add(1 * time.Second)
	a.tracker.RecordProbe("svc-a", 25*time.Millisecond)
	a.tracker.RecordProbe("svc-b", 260*time.Millisecond)
	poolNodes = a.buildDashboardPoolNodes(a.mgr.RunningServiceIDs())
	stats2 := map[string]telemetry.OutboundTrafficStats{
		"svc-a": {OutboundNodeID: "svc-a", DownloadBps: 8000, ActiveConns: 2},
		"svc-b": {OutboundNodeID: "svc-b", DownloadBps: 200, ActiveConns: 1},
	}
	sc2 := a.buildDashboardMapScene(poolNodes, nil, stats2)
	if sc2.Clusters[0].Key != "JP-Tokyo" {
		t.Fatalf("expected map clusters to follow live rate flip (JP first), got %+v", sc2.Clusters)
	}
	ids2, tiers2 := exitIDsAndTiers(sc2.Exits)
	for i := range wantIDs1 {
		if ids2[i] != wantIDs1[i] || tiers2[i] != wantTiers1[i] {
			t.Fatalf("tick 2: expected Active Exits order to stay stable across speed swap, got %v tiers %v", ids2, tiers2)
		}
	}

	// Tick 3 (t+10s, 9s after svc-b last active < 15s cooldown): svc-b goes completely idle but stays in Active tier.
	now = now.Add(9 * time.Second)
	stats3 := map[string]telemetry.OutboundTrafficStats{
		"svc-a": {OutboundNodeID: "svc-a", DownloadBps: 4000, ActiveConns: 1},
	}
	sc3 := a.buildDashboardMapScene(poolNodes, nil, stats3)
	ids3, tiers3 := exitIDsAndTiers(sc3.Exits)
	for i := range wantIDs1 {
		if ids3[i] != wantIDs1[i] || tiers3[i] != wantTiers1[i] {
			t.Fatalf("tick 3 (cooldown): expected svc-b to stay in Active tier during cooldown, got %v tiers %v", ids3, tiers3)
		}
	}

	// Tick 4 (t+16s, 15s after svc-b last active): cooldown expires and svc-b demotes cleanly to Standby.
	now = now.Add(6 * time.Second)
	sc4 := a.buildDashboardMapScene(poolNodes, nil, stats3)
	ids4, tiers4 := exitIDsAndTiers(sc4.Exits)
	wantTiers4 := []bool{true, false, false, false}
	for i := range wantIDs1 {
		if ids4[i] != wantIDs1[i] || tiers4[i] != wantTiers4[i] {
			t.Fatalf("tick 4 (cooldown expired): expected svc-b demoted to standby in config order, got %v tiers %v", ids4, tiers4)
		}
	}

	// Tick 5 (t+17s): svc-d becomes active -> promotes into Active tier after svc-a, keeping config order in both tiers.
	now = now.Add(1 * time.Second)
	stats5 := map[string]telemetry.OutboundTrafficStats{
		"svc-a": {OutboundNodeID: "svc-a", DownloadBps: 4000, ActiveConns: 1},
		"svc-d": {OutboundNodeID: "svc-d", DownloadBps: 9000, ActiveConns: 2},
	}
	sc5 := a.buildDashboardMapScene(poolNodes, nil, stats5)
	ids5, tiers5 := exitIDsAndTiers(sc5.Exits)
	wantIDs5 := []string{"svc-a", "svc-d", "svc-b", "svc-c"}
	wantTiers5 := []bool{true, true, false, false}
	for i := range wantIDs5 {
		if ids5[i] != wantIDs5[i] || tiers5[i] != wantTiers5[i] {
			t.Fatalf("tick 5: expected svc-d promoted in config order %v tiers %v, got %v tiers %v", wantIDs5, wantTiers5, ids5, tiers5)
		}
	}
}

// Hovering the Active Exits panel freezes row order while updating live metrics, and leaving the panel applies pending promotions cleanly.
func TestDashboardMap_ActiveExitsHoverFreezeAndRelease(t *testing.T) {
	svcs := []config.Service{
		{ID: "svc-jp", Name: "JP-Tokyo-01", Protocol: config.ProtoVLESS, Engine: config.EngineSingBox, Server: "198.51.100.1", ServerPort: 443},
		{ID: "svc-us", Name: "US-San Jose-01", Protocol: config.ProtoVLESS, Engine: config.EngineSingBox, Server: "198.51.100.2", ServerPort: 443},
		{ID: "svc-sg", Name: "SG-Singapore-01", Protocol: config.ProtoVLESS, Engine: config.EngineSingBox, Server: "198.51.100.3", ServerPort: 443},
	}
	a, tt, _ := newTestApp(t, svcs)
	now := time.Date(2026, 12, 13, 12, 0, 0, 0, time.UTC)
	a.traffic.SetClock(func() time.Time { return now })
	a.dashboard.exitOrder.clockNow = func() time.Time { return now }
	a.traffic.Sample(now)

	for _, id := range []string{"svc-jp", "svc-us", "svc-sg"} {
		a.mgr.SetStatus(id, runner.Status{State: runner.StateRunning, Latency: 50 * time.Millisecond})
	}
	// Start traffic on svc-jp so svc-jp is Active and svc-us, svc-sg are Standby.
	cidJP := a.traffic.OpenTrackedConn(telemetry.ActiveConnMeta{
		Network: "tcp", AppName: "Browser", Target: "example.jp", Port: 443,
		LaneID: "final", OutboundNodeID: "svc-jp", OutboundLabel: "JP-Tokyo-01",
	})
	a.traffic.AddConnBytes(cidJP, "Browser", "final", "example.jp", 16*1024, 2*1024)
	now = now.Add(1 * time.Second)
	a.traffic.Sample(now)

	a.syncRuntimeSignals()
	a.setDashboardTopologyView(dashboardTopologyViewMap)
	a.setActiveTab(TabDashboard)
	tt.Frame()

	if err := tt.Click("btn-dash-expand-map"); err != nil {
		t.Fatalf("open expanded map: %v", err)
	}
	tt.MoveTo(ui.Point{X: 5, Y: 5})
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	tt.Frame()

	mustRowRect := func(id string) ui.Rect {
		t.Helper()
		r, ok := tt.Find("dash-map-exit-" + id)
		if !ok {
			t.Fatalf("expected exit row %q to be present", id)
		}
		return r
	}

	jpBefore := mustRowRect("svc-jp")
	usBefore := mustRowRect("svc-us")
	sgBefore := mustRowRect("svc-sg")
	if !(jpBefore.Y < usBefore.Y && usBefore.Y < sgBefore.Y) {
		t.Fatalf("expected initial vertical order jp < us < sg, got jp=%.1f us=%.1f sg=%.1f", jpBefore.Y, usBefore.Y, sgBefore.Y)
	}

	// Hover inside the Active Exits panel (over svc-us row) to freeze ordering.
	tt.MoveTo(ui.Point{X: usBefore.X + usBefore.W*0.5, Y: usBefore.Y + usBefore.H*0.5})
	tt.Frame()
	if !a.dashboard.mapExitsHovered.Peek() {
		t.Fatalf("expected hovering over exit row to mark mapExitsHovered=true")
	}

	// Activate traffic on svc-sg while hovered: svc-sg must NOT jump above svc-us under the cursor.
	cidSG := a.traffic.OpenTrackedConn(telemetry.ActiveConnMeta{
		Network: "tcp", AppName: "Browser", Target: "example.sg", Port: 443,
		LaneID: "final", OutboundNodeID: "svc-sg", OutboundLabel: "SG-Singapore-01",
	})
	a.traffic.AddConnBytes(cidSG, "Browser", "final", "example.sg", 128*1024, 8*1024)
	now = now.Add(1 * time.Second)
	a.traffic.Sample(now)
	bumpRev(a.sig.telemetryRev)
	tt.Frame()

	usFrozen := mustRowRect("svc-us")
	sgFrozen := mustRowRect("svc-sg")
	if usFrozen.Y != usBefore.Y || sgFrozen.Y != sgBefore.Y {
		t.Fatalf("expected rows to stay frozen while hovered: before us=%.1f sg=%.1f, frozen us=%.1f sg=%.1f",
			usBefore.Y, sgBefore.Y, usFrozen.Y, sgFrozen.Y)
	}

	// Move pointer out of the Active Exits panel: svc-sg now promotes to Active tier above svc-us.
	tt.MoveTo(ui.Point{X: 5, Y: 5})
	tt.Frame()
	if a.dashboard.mapExitsHovered.Peek() {
		t.Fatalf("expected moving pointer outside panel to clear mapExitsHovered")
	}

	jpAfter := mustRowRect("svc-jp")
	sgAfter := mustRowRect("svc-sg")
	usAfter := mustRowRect("svc-us")
	if !(jpAfter.Y < sgAfter.Y && sgAfter.Y < usAfter.Y) {
		t.Fatalf("expected svc-sg to promote above svc-us after hover release (jp < sg < us), got jp=%.1f sg=%.1f us=%.1f",
			jpAfter.Y, sgAfter.Y, usAfter.Y)
	}

	// Dismiss expanded map and verify hover-freeze state resets cleanly with zero idle animation frames.
	a.traffic.CloseTrackedConn(cidJP)
	a.traffic.CloseTrackedConn(cidSG)
	now = now.Add(2 * time.Second)
	a.traffic.Sample(now)
	bumpRev(a.sig.telemetryRev)
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	if a.dashboard.mapExitsHovered.Peek() {
		t.Fatalf("expected closing expanded map to reset mapExitsHovered")
	}
	if tt.Animating() || tt.FrameRequested() {
		t.Fatalf("expected idle view after dismissing expanded map not to request frames")
	}
	assertGraphHealthy(t, tt)
}

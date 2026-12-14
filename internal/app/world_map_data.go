package app

import (
	"math"
	"sort"

	"github.com/egoist/mygo/ui"
)

const (
	// worldMapSplitLon cuts the projection cleanly down the Mid-Atlantic (-28 deg)
	// so Asia-Pacific <-> Americas trans-Pacific arcs never wrap across the map edge.
	worldMapSplitLon float32 = -28.0
	worldMapMaxLon   float32 = 332.0 // worldMapSplitLon + 360
	worldMapMinLat   float32 = -55.0
	worldMapMaxLat   float32 = 78.0
	worldMapAspect   float32 = 2.15

	mapGlobalDegRatio   float32 = (worldMapMaxLon - worldMapSplitLon) / (worldMapMaxLat - worldMapMinLat)
	mapMinManualSpanLon float32 = 80.0
	mapMinManualSpanLat float32 = 32.0
)

// mapGeoWindow defines a geographic viewport in Pacific-shifted longitude space [-28, 332] and latitude [-55, 75].
type mapGeoWindow struct {
	minLon float32
	maxLon float32
	minLat float32
	maxLat float32
}

var globalMapGeoWindow = mapGeoWindow{
	minLon: worldMapSplitLon,
	maxLon: worldMapMaxLon,
	minLat: worldMapMinLat,
	maxLat: worldMapMaxLat,
}

func (w mapGeoWindow) spanLon() float32 { return w.maxLon - w.minLon }
func (w mapGeoWindow) spanLat() float32 { return w.maxLat - w.minLat }

// worldMapPolygons stores simplified Natural Earth 110m landmass outlines as [lon, lat] rings.
// All rings stay cleanly east or west of worldMapSplitLon (-28 deg) without antimeridian wrap artifacts.
var worldMapPolygons = [][][2]float32{
	// Eurasia (Europe + Asia mainland)
	{
		{-9.2, 37.0}, {-9.4, 41.9}, {-7.6, 43.7}, {-1.8, 43.4}, {-1.2, 46.2},
		{-4.7, 48.4}, {1.6, 50.9}, {4.9, 53.0}, {8.5, 54.0}, {8.2, 57.1},
		{10.6, 57.7}, {10.0, 54.4}, {13.8, 54.1}, {18.9, 54.5}, {21.1, 56.5},
		{24.2, 59.5}, {28.8, 60.4}, {21.5, 61.5}, {24.8, 65.8}, {21.4, 64.6},
		{17.8, 60.2}, {18.6, 59.0}, {16.0, 56.1}, {13.0, 55.4}, {11.2, 58.9},
		{7.9, 58.1}, {5.1, 60.4}, {6.3, 62.5}, {10.4, 64.5}, {15.5, 68.5},
		{20.5, 70.1}, {27.9, 71.1}, {31.1, 69.8}, {40.4, 67.6}, {44.3, 66.8},
		{53.5, 68.5}, {60.8, 69.8}, {68.5, 72.9}, {74.0, 72.5}, {84.5, 73.6},
		{98.0, 76.5}, {106.0, 77.2}, {114.5, 73.8}, {127.0, 73.3}, {140.0, 73.0},
		{158.0, 70.5}, {173.0, 69.5}, {179.0, 66.2}, {172.0, 64.4}, {165.0, 60.0},
		{162.5, 56.2}, {157.0, 51.0}, {155.8, 55.2}, {160.0, 61.2}, {150.5, 59.6},
		{141.5, 59.2}, {137.0, 55.4}, {141.2, 53.0}, {140.4, 48.2}, {135.4, 44.0},
		{131.0, 42.5}, {129.0, 39.0}, {129.4, 35.1}, {126.4, 34.8}, {126.5, 37.6},
		{124.4, 39.9}, {121.6, 38.9}, {122.3, 40.7}, {119.5, 39.8}, {117.7, 38.9},
		{120.5, 37.6}, {122.6, 37.4}, {119.5, 34.7}, {121.9, 31.0}, {121.4, 28.0},
		{119.6, 25.4}, {117.2, 23.6}, {114.2, 22.3}, {110.4, 20.3}, {108.1, 21.5},
		{106.5, 20.4}, {109.2, 13.5}, {109.0, 11.4}, {106.7, 10.4}, {104.8, 8.7},
		{102.9, 12.0}, {100.5, 13.5}, {99.8, 9.2}, {102.3, 6.2}, {103.8, 1.3},
		{101.2, 3.0}, {99.8, 6.6}, {98.5, 10.1}, {97.6, 16.5}, {94.3, 16.1},
		{92.2, 21.0}, {88.6, 21.8}, {85.9, 19.8}, {80.3, 13.1}, {77.5, 8.1},
		{75.2, 12.8}, {72.8, 19.0}, {72.2, 21.8}, {69.0, 22.4}, {67.0, 24.9},
		{61.5, 25.2}, {56.5, 27.1}, {52.0, 28.6}, {49.2, 30.0}, {50.1, 26.3},
		{51.5, 25.2}, {55.3, 25.2}, {59.8, 22.5}, {56.5, 18.0}, {52.0, 15.6},
		{45.0, 12.8}, {43.3, 12.7}, {41.5, 16.5}, {39.0, 21.5}, {35.0, 28.0},
		{34.9, 29.5}, {34.2, 31.4}, {35.9, 35.8}, {35.2, 36.8}, {30.7, 36.8},
		{27.1, 38.4}, {26.2, 40.0}, {28.9, 41.1}, {35.0, 42.0}, {41.5, 41.6},
		{39.0, 44.3}, {36.6, 45.2}, {33.5, 44.6}, {31.8, 46.5}, {28.6, 44.2},
		{27.9, 42.1}, {26.1, 40.9}, {23.0, 40.4}, {23.8, 37.8}, {22.4, 36.5},
		{20.6, 39.0}, {19.3, 41.8}, {15.5, 44.0}, {13.6, 45.6}, {12.4, 44.5},
		{15.9, 41.7}, {18.5, 40.1}, {16.6, 38.8}, {15.6, 38.0}, {13.6, 41.2},
		{10.3, 43.8}, {8.9, 44.4}, {5.4, 43.3}, {3.2, 42.3}, {0.1, 38.8},
		{-2.4, 36.8}, {-5.5, 36.0}, {-7.4, 37.2}, {-9.2, 37.0},
	},
	// Great Britain
	{
		{-5.5, 50.1}, {-3.2, 51.4}, {-5.1, 51.8}, {-4.5, 53.3}, {-3.2, 54.7},
		{-5.6, 55.8}, {-5.2, 58.6}, {-3.1, 58.6}, {-1.8, 57.6}, {-2.6, 56.0},
		{-1.4, 55.0}, {0.1, 53.6}, {1.7, 52.5}, {1.3, 51.1}, {-1.5, 50.7},
		{-3.6, 50.4}, {-5.5, 50.1},
	},
	// Ireland
	{
		{-10.2, 51.8}, {-9.9, 53.6}, {-8.2, 54.6}, {-6.0, 55.1}, {-6.1, 53.3},
		{-6.5, 52.2}, {-8.5, 51.6}, {-10.2, 51.8},
	},
	// Iceland
	{
		{-24.3, 65.5}, {-22.0, 66.3}, {-16.0, 66.4}, {-13.6, 65.0},
		{-15.2, 64.1}, {-20.5, 63.6}, {-22.7, 64.0}, {-24.3, 65.5},
	},
	// Japan (Honshu + Kyushu + Hokkaido simplified)
	{
		{130.1, 31.3}, {131.6, 32.0}, {131.8, 33.4}, {133.5, 33.5}, {135.5, 34.4},
		{137.0, 34.7}, {139.8, 35.4}, {140.9, 36.0}, {141.5, 38.3}, {141.9, 40.3},
		{141.3, 41.3}, {140.0, 40.2}, {139.0, 38.0}, {136.8, 36.9}, {135.1, 35.6},
		{132.1, 34.7}, {130.8, 33.9}, {129.8, 32.8}, {130.1, 31.3},
	},
	{
		{140.1, 41.5}, {141.4, 42.3}, {143.3, 42.0}, {145.4, 43.3},
		{144.6, 44.3}, {141.7, 45.4}, {141.2, 43.4}, {140.1, 41.5},
	},
	// Taiwan
	{
		{120.2, 22.6}, {120.8, 22.0}, {121.6, 23.8}, {121.9, 25.1},
		{121.0, 24.9}, {120.2, 23.7}, {120.2, 22.6},
	},
	// Philippines (Luzon + Mindanao simplified)
	{
		{120.0, 14.2}, {120.6, 18.4}, {122.4, 18.2}, {122.6, 15.6},
		{124.1, 13.0}, {122.3, 13.6}, {120.0, 14.2},
	},
	{
		{122.2, 7.0}, {124.0, 8.6}, {126.4, 9.4}, {126.2, 6.4},
		{124.4, 6.2}, {122.2, 7.0},
	},
	// Sumatra, Java, Borneo, Sulawesi, New Guinea
	{
		{95.4, 5.5}, {98.8, 3.6}, {103.5, 0.3}, {105.8, -5.8},
		{103.5, -5.0}, {100.3, -1.0}, {97.5, 2.0}, {95.4, 5.5},
	},
	{
		{105.5, -6.4}, {109.0, -6.9}, {114.4, -7.8}, {114.2, -8.6},
		{109.2, -7.8}, {105.5, -6.9}, {105.5, -6.4},
	},
	{
		{109.1, 1.5}, {114.2, 4.5}, {117.2, 6.9}, {119.0, 5.1},
		{117.8, 1.0}, {116.2, -3.7}, {111.5, -3.2}, {109.3, -1.5}, {109.1, 1.5},
	},
	{
		{131.2, -1.2}, {136.0, -2.5}, {141.0, -2.6}, {147.0, -6.5},
		{150.5, -10.2}, {146.5, -9.2}, {141.0, -8.5}, {136.0, -4.8},
		{132.5, -3.8}, {131.2, -1.2},
	},
	// Sri Lanka
	{
		{79.9, 6.9}, {80.2, 9.6}, {81.8, 7.3}, {80.6, 6.0}, {79.9, 6.9},
	},
	// Africa
	{
		{-17.4, 14.7}, {-16.5, 21.0}, {-13.2, 27.9}, {-9.8, 31.5}, {-5.8, 35.8},
		{3.0, 36.8}, {10.3, 37.1}, {11.3, 33.2}, {15.5, 32.3}, {20.2, 32.8},
		{25.2, 31.6}, {32.5, 31.2}, {34.8, 25.0}, {37.2, 20.5}, {43.3, 12.5},
		{51.3, 11.9}, {49.0, 6.5}, {45.2, 2.0}, {41.0, -2.0}, {39.6, -7.5},
		{40.6, -15.0}, {35.4, -20.5}, {32.9, -26.0}, {28.0, -33.0}, {20.0, -34.8},
		{18.3, -34.0}, {15.0, -26.5}, {13.3, -17.0}, {12.2, -6.0}, {9.4, 1.0},
		{9.1, 4.3}, {5.0, 5.8}, {1.2, 6.1}, {-4.0, 5.2}, {-7.7, 4.4},
		{-13.3, 8.5}, {-16.6, 12.2}, {-17.4, 14.7},
	},
	// Madagascar
	{
		{44.1, -25.1}, {43.6, -21.0}, {46.3, -15.6}, {49.3, -12.0},
		{50.4, -15.3}, {49.2, -19.0}, {47.1, -25.0}, {44.1, -25.1},
	},
	// Australia
	{
		{113.5, -22.2}, {118.6, -20.2}, {122.2, -17.9}, {126.4, -14.0}, {130.9, -12.4},
		{136.8, -12.2}, {135.8, -15.4}, {140.8, -17.6}, {142.5, -10.8}, {145.4, -15.5},
		{149.2, -21.0}, {153.2, -26.4}, {153.5, -28.6}, {151.3, -33.9}, {149.9, -37.5},
		{145.0, -38.4}, {140.8, -38.0}, {138.5, -35.0}, {135.6, -34.9}, {131.2, -31.5},
		{124.2, -33.0}, {118.0, -35.0}, {115.0, -34.2}, {115.6, -31.8}, {113.5, -26.2},
		{113.5, -22.2},
	},
	// Tasmania
	{
		{144.8, -40.8}, {148.2, -41.0}, {147.8, -43.2}, {145.4, -42.8}, {144.8, -40.8},
	},
	// New Zealand (North & South Islands)
	{
		{172.7, -34.5}, {175.3, -36.8}, {178.4, -37.7}, {176.8, -40.8},
		{174.8, -41.3}, {173.8, -39.1}, {174.4, -36.9}, {172.7, -34.5},
	},
	{
		{166.5, -46.2}, {170.5, -42.8}, {173.9, -41.1}, {173.0, -43.7},
		{170.5, -45.9}, {168.3, -46.6}, {166.5, -46.2},
	},
	// North America
	{
		{-166.0, 65.5}, {-163.0, 68.5}, {-156.5, 71.3}, {-141.0, 69.6}, {-128.0, 70.0},
		{-115.0, 68.8}, {-95.0, 68.0}, {-84.0, 65.5}, {-94.0, 60.5}, {-88.0, 56.5},
		{-79.0, 52.0}, {-78.0, 62.0}, {-65.0, 60.2}, {-55.6, 52.2}, {-61.0, 50.2},
		{-66.0, 48.0}, {-60.0, 45.8}, {-66.2, 44.2}, {-70.0, 42.0}, {-74.0, 40.5},
		{-75.5, 35.5}, {-80.9, 32.0}, {-80.1, 25.8}, {-81.8, 25.0}, {-82.8, 28.0},
		{-85.0, 29.8}, {-89.4, 29.2}, {-94.5, 29.5}, {-97.2, 26.0}, {-97.8, 22.0},
		{-96.1, 19.2}, {-91.8, 18.6}, {-90.5, 21.3}, {-87.0, 21.5}, {-88.2, 16.0},
		{-83.5, 15.0}, {-83.5, 10.5}, {-79.8, 9.2}, {-77.5, 8.2}, {-78.5, 7.5},
		{-83.0, 8.6}, {-85.7, 10.6}, {-90.0, 13.8}, {-94.5, 16.0}, {-100.0, 17.0},
		{-105.5, 20.5}, {-109.4, 25.5}, {-114.5, 31.5}, {-110.0, 23.0}, {-112.5, 25.0},
		{-117.1, 32.5}, {-120.6, 34.6}, {-122.5, 37.8}, {-124.4, 40.4}, {-124.6, 48.4},
		{-129.0, 52.5}, {-135.0, 57.0}, {-141.0, 60.0}, {-150.0, 60.5}, {-156.0, 57.0},
		{-163.0, 55.0}, {-161.5, 58.6}, {-166.0, 60.0}, {-165.0, 63.0}, {-166.0, 65.5},
	},
	// Greenland (clipped west of -28 deg so zero wrap)
	{
		{-72.5, 76.5}, {-54.0, 74.0}, {-51.0, 66.0}, {-44.0, 60.0},
		{-37.0, 65.5}, {-28.5, 70.0}, {-28.5, 75.0}, {-48.0, 75.0}, {-72.5, 76.5},
	},
	// Cuba
	{
		{-84.9, 21.9}, {-82.4, 23.1}, {-78.0, 22.2}, {-74.2, 20.2},
		{-77.5, 19.9}, {-81.5, 22.1}, {-84.9, 21.9},
	},
	// South America
	{
		{-78.2, 8.8}, {-75.5, 10.6}, {-71.8, 12.1}, {-67.0, 10.6}, {-61.8, 10.0},
		{-58.0, 6.8}, {-52.0, 4.5}, {-49.0, 0.0}, {-41.5, -2.8}, {-35.0, -5.8},
		{-34.8, -8.0}, {-38.5, -13.0}, {-41.0, -22.0}, {-43.2, -23.0}, {-48.5, -26.5},
		{-52.5, -32.2}, {-56.2, -34.9}, {-58.0, -38.5}, {-63.5, -40.8}, {-65.5, -45.5},
		{-68.5, -52.5}, {-67.5, -55.0}, {-72.0, -54.0}, {-74.8, -48.5}, {-73.6, -42.0},
		{-71.6, -33.0}, {-70.4, -22.0}, {-71.5, -17.5}, {-77.1, -12.0}, {-81.3, -4.8},
		{-79.9, -2.2}, {-78.2, 3.8}, {-78.2, 8.8},
	},
}

// shiftPacificLon shifts longitudes west of -28 deg by +360 so the Pacific stays contiguous.
func shiftPacificLon(lon float32) float32 {
	if lon < worldMapSplitLon {
		return lon + 360
	}
	return lon
}

// mapInnerViewport computes an aspect-ratio-preserving sub-rect centered inside bounds.
func mapInnerViewport(bounds ui.Rect, padX, padTop, padBot float32) ui.Rect {
	availW := bounds.W - padX*2
	availH := bounds.H - padTop - padBot
	if availW <= 1 || availH <= 1 {
		return bounds
	}
	w := availW
	h := w / worldMapAspect
	if h > availH {
		h = availH
		w = h * worldMapAspect
	}
	return ui.Rect{
		X: bounds.X + padX + (availW-w)*0.5,
		Y: bounds.Y + padTop + (availH-h)*0.5,
		W: w,
		H: h,
	}
}

// mapViewportForWindow returns the largest centered sub-rect inside bounds that preserves
// true landmass proportions for win (filling the full inner canvas whenever win matches bounds aspect).
func mapViewportForWindow(bounds ui.Rect, win mapGeoWindow) ui.Rect {
	padX, padTop, padBot := float32(4), float32(4), float32(4)
	if win == globalMapGeoWindow {
		padX, padTop, padBot = 6, 8, 10
	}
	availW := bounds.W - padX*2
	availH := bounds.H - padTop - padBot
	if availW <= 1 || availH <= 1 {
		return bounds
	}
	spanLon := win.spanLon()
	spanLat := win.spanLat()
	if spanLon <= 0 || spanLat <= 0 {
		return mapInnerViewport(bounds, 6, 8, 10)
	}
	natAspect := (spanLon / spanLat) * (worldMapAspect / mapGlobalDegRatio)
	boxAspect := availW / availH
	if math.Abs(float64(natAspect-boxAspect))/float64(max(natAspect, boxAspect)) < 0.025 {
		return ui.Rect{
			X: bounds.X + padX,
			Y: bounds.Y + padTop,
			W: availW,
			H: availH,
		}
	}
	w := availW
	h := w / natAspect
	if h > availH {
		h = availH
		w = h * natAspect
	}
	return ui.Rect{
		X: bounds.X + padX + (availW-w)*0.5,
		Y: bounds.Y + padTop + (availH-h)*0.5,
		W: w,
		H: h,
	}
}

// projectInWindow maps (lon, lat) into DIP coordinates inside vp using the given geographic window.
func projectInWindow(lon, lat float32, win mapGeoWindow, vp ui.Rect) (float32, float32) {
	slon := shiftPacificLon(lon)
	spanLon := win.spanLon()
	if spanLon <= 0 {
		spanLon = 360
	}
	spanLat := win.spanLat()
	if spanLat <= 0 {
		spanLat = 130
	}
	normX := (slon - win.minLon) / spanLon
	normY := (win.maxLat - lat) / spanLat
	return vp.X + normX*vp.W, vp.Y + normY*vp.H
}

// projectPacific maps (lon, lat) into DIP coordinates inside the full global map viewport.
func projectPacific(lon, lat float32, vp ui.Rect) (float32, float32) {
	return projectInWindow(lon, lat, globalMapGeoWindow, vp)
}

// clampGeoWindow shifts and clamps a geographic window inside the contiguous Pacific-centered world bounds,
// preserving its span whenever only one edge exceeds the boundary.
func clampGeoWindow(w mapGeoWindow) mapGeoWindow {
	if w.minLon < worldMapSplitLon {
		shift := worldMapSplitLon - w.minLon
		w.minLon += shift
		w.maxLon += shift
	}
	if w.maxLon > worldMapMaxLon {
		shift := w.maxLon - worldMapMaxLon
		w.minLon -= shift
		w.maxLon -= shift
	}
	if w.minLon < worldMapSplitLon {
		w.minLon = worldMapSplitLon
	}
	if w.maxLon > worldMapMaxLon {
		w.maxLon = worldMapMaxLon
	}

	if w.minLat < worldMapMinLat {
		shift := worldMapMinLat - w.minLat
		w.minLat += shift
		w.maxLat += shift
	}
	if w.maxLat > worldMapMaxLat {
		shift := w.maxLat - worldMapMaxLat
		w.minLat -= shift
		w.maxLat -= shift
	}
	if w.minLat < worldMapMinLat {
		w.minLat = worldMapMinLat
	}
	if w.maxLat > worldMapMaxLat {
		w.maxLat = worldMapMaxLat
	}
	return w
}

func collectSceneGeoPoints(scene dashboardMapScene) [][2]float32 {
	pts := make([][2]float32, 0, 1+len(scene.Clusters)*2)
	pts = append(pts, [2]float32{scene.Origin.Lon, scene.Origin.Lat})
	for _, cl := range scene.Clusters {
		pts = append(pts, [2]float32{cl.Lon, cl.Lat})
		if cl.HasRelay && cl.RelayGeo.Valid {
			pts = append(pts, [2]float32{cl.RelayGeo.Lon, cl.RelayGeo.Lat})
		}
	}
	return pts
}

// computePointsMapWindow calculates an aspect-matched geographic window framing pts without
// distorting landmass proportions or over-zooming 110m coastlines.
func computePointsMapWindow(pts [][2]float32, boxAspect, minGeoSpanLon, minGeoSpanLat float32, quantize bool) mapGeoWindow {
	if len(pts) < 2 || boxAspect <= 0.2 {
		return globalMapGeoWindow
	}

	minLon := shiftPacificLon(pts[0][0])
	maxLon := minLon
	minLat := pts[0][1]
	maxLat := minLat
	for _, pt := range pts[1:] {
		sl := shiftPacificLon(pt[0])
		if sl < minLon {
			minLon = sl
		}
		if sl > maxLon {
			maxLon = sl
		}
		if pt[1] < minLat {
			minLat = pt[1]
		}
		if pt[1] > maxLat {
			maxLat = pt[1]
		}
	}

	rawSpanLon := maxLon - minLon
	rawSpanLat := maxLat - minLat

	// Add breathing room around points plus extra top headroom for northward Bézier arc bulges.
	padLon := float32(math.Max(18.0, float64(rawSpanLon)*0.20))
	padBot := float32(math.Max(11.0, float64(rawSpanLat)*0.24))
	padTop := float32(math.Max(15.0, float64(rawSpanLat)*0.32))

	minLon -= padLon
	maxLon += padLon
	minLat -= padBot
	maxLat += padTop

	if span := maxLon - minLon; span < minGeoSpanLon {
		mid := (minLon + maxLon) * 0.5
		minLon = mid - minGeoSpanLon*0.5
		maxLon = mid + minGeoSpanLon*0.5
	}
	if span := maxLat - minLat; span < minGeoSpanLat {
		mid := (minLat + maxLat) * 0.5
		minLat = mid - minGeoSpanLat*0.5
		maxLat = mid + minGeoSpanLat*0.5
	}

	// Expand the tighter axis to match the container aspect without stretching landmasses.
	targetDegRatio := mapGlobalDegRatio * (boxAspect / worldMapAspect)
	curLon := maxLon - minLon
	curLat := maxLat - minLat
	if curLon/curLat < targetDegRatio {
		wantLon := curLat * targetDegRatio
		mid := (minLon + maxLon) * 0.5
		minLon = mid - wantLon*0.5
		maxLon = mid + wantLon*0.5
	} else {
		wantLat := curLon / targetDegRatio
		mid := (minLat + maxLat) * 0.5
		minLat = mid - wantLat*0.5
		maxLat = mid + wantLat*0.5
	}

	// When the required longitude span already covers nearly the entire world, fall back cleanly to global view.
	if maxLon-minLon >= 310 || (maxLon-minLon >= 270 && maxLat-minLat >= 115) {
		return globalMapGeoWindow
	}

	w := clampGeoWindow(mapGeoWindow{
		minLon: minLon,
		maxLon: maxLon,
		minLat: minLat,
		maxLat: maxLat,
	})

	if quantize {
		quant := func(v float32) float32 {
			return float32(math.Round(float64(v)/2.0) * 2.0)
		}
		w = clampGeoWindow(mapGeoWindow{
			minLon: quant(w.minLon),
			maxLon: quant(w.maxLon),
			minLat: quant(w.minLat),
			maxLat: quant(w.maxLat),
		})
	}
	if w.spanLon() < 30 || w.spanLat() < 15 {
		return globalMapGeoWindow
	}
	return w
}

// computeCompactMapWindow calculates a smart auto-fitted geographic window framing origin and all
// active/standby clusters in the compact overview card.
func computeCompactMapWindow(scene dashboardMapScene, boxAspect float32) mapGeoWindow {
	if len(scene.Clusters) == 0 || boxAspect <= 0.2 {
		return globalMapGeoWindow
	}
	return computePointsMapWindow(collectSceneGeoPoints(scene), boxAspect, 88.0, 42.0, true)
}

// computeExpandedMapWindow calculates an aspect-matched auto-fitted window for the panoramic map
// so regional topologies fill the workspace cleanly while worldwide topologies show the full globe.
func computeExpandedMapWindow(scene dashboardMapScene, boxAspect float32) mapGeoWindow {
	if len(scene.Clusters) == 0 || boxAspect <= 0.2 {
		return globalMapGeoWindow
	}
	return computePointsMapWindow(collectSceneGeoPoints(scene), boxAspect, 96.0, 44.0, true)
}

// computeFocusPathMapWindow computes a focused geographic window framing Origin and the currently
// selected exit node (including its intermediate relay city if applicable) or cluster.
func computeFocusPathMapWindow(scene dashboardMapScene, selectedKey, selectedNodeID string, boxAspect float32) (mapGeoWindow, bool) {
	if selectedKey == "" || selectedKey == dashboardMapOriginDirectKey || boxAspect <= 0.2 {
		return globalMapGeoWindow, false
	}
	pts := [][2]float32{{scene.Origin.Lon, scene.Origin.Lat}}
	if selectedNodeID != "" {
		for _, nd := range scene.Exits {
			if nd.NodeID == selectedNodeID {
				pts = append(pts, [2]float32{nd.Lon, nd.Lat})
				if nd.PlotRelay && nd.EntryGeo.Valid {
					pts = append(pts, [2]float32{nd.EntryGeo.Lon, nd.EntryGeo.Lat})
				}
				return computePointsMapWindow(pts, boxAspect, mapMinManualSpanLon, 36.0, false), true
			}
		}
	}
	for _, cl := range scene.Clusters {
		if cl.Key == selectedKey {
			pts = append(pts, [2]float32{cl.Lon, cl.Lat})
			if cl.HasRelay && cl.RelayGeo.Valid {
				pts = append(pts, [2]float32{cl.RelayGeo.Lon, cl.RelayGeo.Lat})
			}
			return computePointsMapWindow(pts, boxAspect, mapMinManualSpanLon, 36.0, false), true
		}
	}
	return globalMapGeoWindow, false
}

// zoomMapWindowAt scales win by scaleFactor (>1 zooms in, <1 zooms out) anchored at pointer (px, py) inside vp,
// preserving landmass proportions for the container's boxAspect and clamping cleanly to [minSpan, global].
func zoomMapWindowAt(win mapGeoWindow, vp ui.Rect, px, py, scaleFactor, boxAspect float32) mapGeoWindow {
	if scaleFactor <= 0 || vp.W <= 1 || vp.H <= 1 || boxAspect <= 0.2 {
		return win
	}
	const (
		fullLon = worldMapMaxLon - worldMapSplitLon
		fullLat = worldMapMaxLat - worldMapMinLat
	)

	targetDegRatio := mapGlobalDegRatio * (boxAspect / worldMapAspect)
	curSpanLon := win.spanLon()
	if curSpanLon <= 1 {
		curSpanLon = fullLon
	}

	newSpanLon := curSpanLon / scaleFactor
	newSpanLat := newSpanLon / targetDegRatio

	if scaleFactor < 1 {
		// Zooming out near full world snaps cleanly to the full global window.
		if newSpanLon >= fullLon*0.97 {
			return globalMapGeoWindow
		}
		if newSpanLat > fullLat {
			newSpanLat = fullLat
		}
	} else {
		// Zooming in: clamp both axes to minimum readable 110m span while preserving aspect ratio.
		if newSpanLon < mapMinManualSpanLon {
			newSpanLon = mapMinManualSpanLon
			newSpanLat = newSpanLon / targetDegRatio
		}
		if newSpanLat < mapMinManualSpanLat {
			newSpanLat = mapMinManualSpanLat
			newSpanLon = newSpanLat * targetDegRatio
		}
		if newSpanLat > fullLat {
			newSpanLat = fullLat
		}
		if newSpanLon > fullLon {
			newSpanLon = fullLon
		}
	}

	if newSpanLat > fullLat {
		newSpanLat = fullLat
	}
	if newSpanLon > fullLon {
		newSpanLon = fullLon
	}

	fx := (px - vp.X) / vp.W
	if fx < 0 {
		fx = 0
	} else if fx > 1 {
		fx = 1
	}
	fy := (py - vp.Y) / vp.H
	if fy < 0 {
		fy = 0
	} else if fy > 1 {
		fy = 1
	}

	anchorLon := win.minLon + fx*win.spanLon()
	anchorLat := win.maxLat - fy*win.spanLat()

	out := mapGeoWindow{
		minLon: anchorLon - fx*newSpanLon,
		maxLon: anchorLon + (1-fx)*newSpanLon,
		maxLat: anchorLat + fy*newSpanLat,
		minLat: anchorLat - (1-fy)*newSpanLat,
	}
	return clampGeoWindow(out)
}

// panMapWindowBy translates win by screen-space pointer delta (dx, dy) inside vp without changing its span.
func panMapWindowBy(win mapGeoWindow, vp ui.Rect, dx, dy float32) mapGeoWindow {
	if vp.W <= 1 || vp.H <= 1 {
		return win
	}
	dLon := -(dx / vp.W) * win.spanLon()
	dLat := (dy / vp.H) * win.spanLat()
	return clampGeoWindow(mapGeoWindow{
		minLon: win.minLon + dLon,
		maxLon: win.maxLon + dLon,
		minLat: win.minLat + dLat,
		maxLat: win.maxLat + dLat,
	})
}

// mapWindowZoomLevel returns the horizontal magnification relative to the full 360-degree globe (>= 1.0).
func mapWindowZoomLevel(win mapGeoWindow) float32 {
	if win == globalMapGeoWindow || win.spanLon() <= 0 {
		return 1.0
	}
	z := (worldMapMaxLon - worldMapSplitLon) / win.spanLon()
	if z < 1.0 {
		return 1.0
	}
	return z
}

func mapWindowApproxEqual(a, b mapGeoWindow) bool {
	return math.Abs(float64(a.minLon-b.minLon)) < 1.5 &&
		math.Abs(float64(a.maxLon-b.maxLon)) < 1.5 &&
		math.Abs(float64(a.minLat-b.minLat)) < 1.5 &&
		math.Abs(float64(a.maxLat-b.maxLat)) < 1.5
}

// mapCachedBasemapDestRect computes the affine screen-space destination rect that aligns a previously
// rasterized basemap bitmap (rendered for cachedWin in cachedVP) with the current (curWin, curVP) on GPU.
func mapCachedBasemapDestRect(bounds, cachedVP ui.Rect, cachedWin mapGeoWindow, curVP ui.Rect, curWin mapGeoWindow) ui.Rect {
	if cachedVP.W <= 1 || cachedVP.H <= 1 || curWin.spanLon() <= 0 || curWin.spanLat() <= 0 {
		return bounds
	}
	aX := (cachedWin.spanLon() / curWin.spanLon()) * (curVP.W / cachedVP.W)
	bX := curVP.X - aX*cachedVP.X + ((cachedWin.minLon-curWin.minLon)/curWin.spanLon())*curVP.W

	aY := (cachedWin.spanLat() / curWin.spanLat()) * (curVP.H / cachedVP.H)
	bY := curVP.Y - aY*cachedVP.Y + ((curWin.maxLat-cachedWin.maxLat)/curWin.spanLat())*curVP.H

	return ui.Rect{
		X: aX*bounds.X + bX,
		Y: aY*bounds.Y + bY,
		W: aX * bounds.W,
		H: aY * bounds.H,
	}
}

const mapArcDefaultLiftFrac float32 = 0.16

// effectiveMapArcSpan gently tapers very long screen-space chords (such as panoramic or zoomed
// trans-oceanic routes) so arcs stay sleek and refined instead of ballooning proportionally
// with viewport width.
func effectiveMapArcSpan(dist float32) float32 {
	const knee float32 = 140.0
	if dist <= knee {
		return dist
	}
	return knee + (dist-knee)/(1.0+(dist-knee)/320.0)
}

// mapArcControlPoint computes a gentle perpendicular quadratic Bézier control point
// connecting two projected map points so arcs read clearly without overlapping straight lines.
func mapArcControlPoint(p0, p1 [2]float32, curveDir float32) [2]float32 {
	return mapArcControlPointScaled(p0, p1, curveDir, mapArcDefaultLiftFrac)
}

func mapArcControlPointScaled(p0, p1 [2]float32, curveDir, liftFrac float32) [2]float32 {
	return mapArcControlPointBounded(p0, p1, curveDir, liftFrac, 78)
}

func mapArcMaxLiftForBounds(dist float32, bounds ui.Rect) float32 {
	maxLift := effectiveMapArcSpan(dist) * 0.46
	if bounds.H > 12 {
		byBounds := bounds.H * 0.34
		if byBounds < maxLift {
			maxLift = byBounds
		}
	}
	if maxLift < 68 {
		return 68
	}
	return maxLift
}

func mapArcControlPointBounded(p0, p1 [2]float32, curveDir, liftFrac, maxLift float32) [2]float32 {
	mx := (p0[0] + p1[0]) * 0.5
	my := (p0[1] + p1[1]) * 0.5
	dx := p1[0] - p0[0]
	dy := p1[1] - p0[1]
	dist := float32(math.Hypot(float64(dx), float64(dy)))
	if dist < 1e-3 {
		return [2]float32{mx, my}
	}
	// Unit normal perpendicular to chord, oriented upward (ny <= 0) for positive curveDir.
	nx := -dy / dist
	ny := dx / dist
	if ny > 0 || (ny == 0 && nx < 0) {
		nx, ny = -nx, -ny
	}
	lift := effectiveMapArcSpan(dist) * liftFrac
	minLift := float32(4.0)
	if dist < 12 {
		minLift = dist * 0.25
	}
	if lift < minLift {
		lift = minLift
	}
	if maxLift > 0 && lift > maxLift {
		lift = maxLift
	}
	if curveDir < 0 {
		return [2]float32{mx - nx*lift, my - ny*lift}
	}
	return [2]float32{mx + nx*lift, my + ny*lift}
}

// quadMinObstacleClearance returns the minimum Euclidean distance from interior samples
// of quadratic Bézier (p0, cp, p1) to any obstacle point.
func quadMinObstacleClearance(p0, cp, p1 [2]float32, obstacles [][2]float32) float32 {
	if len(obstacles) == 0 {
		return 1e6
	}
	minDist := float32(1e6)
	const samples = 21
	for s := 1; s <= samples; s++ {
		t := 0.06 + 0.88*float32(s-1)/float32(samples-1)
		pt := evalQuadBezier(p0, cp, p1, t)
		for _, ob := range obstacles {
			d := float32(math.Hypot(float64(pt[0]-ob[0]), float64(pt[1]-ob[1])))
			if d < minDist {
				minDist = d
			}
		}
	}
	return minDist
}

func quadInsideBounds(p0, cp, p1 [2]float32, bounds ui.Rect) bool {
	if bounds.W <= 12 || bounds.H <= 12 {
		return true
	}
	const margin float32 = 6
	minX := bounds.X + margin
	maxX := bounds.X + bounds.W - margin
	minY := bounds.Y + margin
	maxY := bounds.Y + bounds.H - margin
	for _, t := range []float32{0.15, 0.35, 0.5, 0.65, 0.85} {
		pt := evalQuadBezier(p0, cp, p1, t)
		if pt[0] < minX || pt[0] > maxX || pt[1] < minY || pt[1] > maxY {
			return false
		}
	}
	return true
}

const mapArcPolySamples = 16

// mapArcSpec describes one visible trajectory arc to be laid out jointly with all other arcs.
type mapArcSpec struct {
	P0         [2]float32
	P1         [2]float32
	DefaultDir float32
}

type mapPlacedArc struct {
	p0, cp, p1 [2]float32
	pts        [mapArcPolySamples + 1][2]float32
	minX, maxX float32
	minY, maxY float32
}

func newMapPlacedArc(p0, cp, p1 [2]float32) mapPlacedArc {
	a := mapPlacedArc{
		p0:   p0,
		cp:   cp,
		p1:   p1,
		minX: p0[0],
		maxX: p0[0],
		minY: p0[1],
		maxY: p0[1],
	}
	for i := 0; i <= mapArcPolySamples; i++ {
		t := float32(i) / float32(mapArcPolySamples)
		pt := evalQuadBezier(p0, cp, p1, t)
		a.pts[i] = pt
		if pt[0] < a.minX {
			a.minX = pt[0]
		}
		if pt[0] > a.maxX {
			a.maxX = pt[0]
		}
		if pt[1] < a.minY {
			a.minY = pt[1]
		}
		if pt[1] > a.maxY {
			a.maxY = pt[1]
		}
	}
	return a
}

// segmentsIntersect reports whether segments (a0, a1) and (b0, b1) intersect and returns the intersection point.
func segmentsIntersect(a0, a1, b0, b1 [2]float32) ([2]float32, bool) {
	if max(a0[0], a1[0]) < min(b0[0], b1[0]) || max(b0[0], b1[0]) < min(a0[0], a1[0]) ||
		max(a0[1], a1[1]) < min(b0[1], b1[1]) || max(b0[1], b1[1]) < min(a0[1], a1[1]) {
		return [2]float32{}, false
	}
	rx, ry := a1[0]-a0[0], a1[1]-a0[1]
	sx, sy := b1[0]-b0[0], b1[1]-b0[1]
	denom := rx*sy - ry*sx
	if math.Abs(float64(denom)) < 1e-6 {
		return [2]float32{}, false
	}
	qpx, qpy := b0[0]-a0[0], b0[1]-a0[1]
	t := (qpx*sy - qpy*sx) / denom
	u := (qpx*ry - qpy*rx) / denom
	if t >= 0 && t <= 1 && u >= 0 && u <= 1 {
		return [2]float32{a0[0] + t*rx, a0[1] + t*ry}, true
	}
	return [2]float32{}, false
}

// quadArcsCrossingsAndGap counts non-endpoint crossings between two quadratic Bézier arcs
// and returns the minimum mid-span distance between them so co-located arcs separate cleanly.
func quadArcsCrossingsAndGap(a, b mapPlacedArc) (int, float32) {
	const bboxPad float32 = 10.0
	if a.maxX+bboxPad < b.minX || b.maxX+bboxPad < a.minX ||
		a.maxY+bboxPad < b.minY || b.maxY+bboxPad < a.minY {
		return 0, 1e6
	}

	var shared [4][2]float32
	nShared := 0
	aEnds := [2][2]float32{a.p0, a.p1}
	bEnds := [2][2]float32{b.p0, b.p1}
	for _, ae := range aEnds {
		for _, be := range bEnds {
			if math.Hypot(float64(ae[0]-be[0]), float64(ae[1]-be[1])) < 4.5 {
				shared[nShared] = [2]float32{(ae[0] + be[0]) * 0.5, (ae[1] + be[1]) * 0.5}
				nShared++
			}
		}
	}
	nearShared := func(pt [2]float32, radius float64) bool {
		for k := 0; k < nShared; k++ {
			if math.Hypot(float64(pt[0]-shared[k][0]), float64(pt[1]-shared[k][1])) < radius {
				return true
			}
		}
		return false
	}

	crossings := 0
	for i := 0; i < mapArcPolySamples; i++ {
		a0, a1 := a.pts[i], a.pts[i+1]
		for j := 0; j < mapArcPolySamples; j++ {
			ix, ok := segmentsIntersect(a0, a1, b.pts[j], b.pts[j+1])
			if ok && !nearShared(ix, 5.5) {
				crossings++
			}
		}
	}

	minGap := float32(1e6)
	startIdx := mapArcPolySamples / 4
	endIdx := mapArcPolySamples - startIdx
	for i := startIdx; i <= endIdx; i++ {
		pa := a.pts[i]
		if nearShared(pa, 10.0) {
			continue
		}
		for j := startIdx; j <= endIdx; j++ {
			pb := b.pts[j]
			if nearShared(pb, 10.0) {
				continue
			}
			d := float32(math.Hypot(float64(pa[0]-pb[0]), float64(pa[1]-pb[1])))
			if d < minGap {
				minGap = d
			}
		}
	}
	return crossings, minGap
}

func evaluateArcAgainstPlaced(cand mapPlacedArc, placed []mapPlacedArc) (int, float32) {
	totalCrossings := 0
	minGap := float32(1e6)
	for i := range placed {
		c, g := quadArcsCrossingsAndGap(cand, placed[i])
		totalCrossings += c
		if g < minGap {
			minGap = g
		}
	}
	return totalCrossings, minGap
}

func chooseMapArcControlPoint(p0, p1 [2]float32, defaultDir float32, obstacles [][2]float32, placed []mapPlacedArc, bounds ui.Rect) ([2]float32, int, float32) {
	const (
		safeClearance float32 = 18.0
		safeArcGap    float32 = 10.0
	)
	dist := float32(math.Hypot(float64(p1[0]-p0[0]), float64(p1[1]-p0[1])))
	maxLift := mapArcMaxLiftForBounds(dist, bounds)

	type arcCandidate struct {
		dir      float32
		liftFrac float32
		penalty  float32
	}
	candidates := []arcCandidate{
		{defaultDir, mapArcDefaultLiftFrac, 0.0},
		{defaultDir, 0.10, 0.8},
		{-defaultDir, mapArcDefaultLiftFrac, 1.3},
		{defaultDir, 0.24, 1.8},
		{-defaultDir, 0.10, 2.2},
		{-defaultDir, 0.24, 2.8},
		{defaultDir, 0.05, 3.2},
		{-defaultDir, 0.05, 3.6},
		{defaultDir, 0.33, 4.4},
		{-defaultDir, 0.33, 5.0},
		{defaultDir, 0.42, 6.8},
		{-defaultDir, 0.42, 7.4},
	}

	bestCP := mapArcControlPointBounded(p0, p1, defaultDir, mapArcDefaultLiftFrac, maxLift)
	bestCross := 1 << 20
	bestScore := float32(-1e9)

	for idx, cand := range candidates {
		cp := mapArcControlPointBounded(p0, p1, cand.dir, cand.liftFrac, maxLift)
		inside := quadInsideBounds(p0, cp, p1, bounds)
		clear := quadMinObstacleClearance(p0, cp, p1, obstacles)

		crossings := 0
		minGap := float32(1e6)
		if len(placed) > 0 {
			crossings, minGap = evaluateArcAgainstPlaced(newMapPlacedArc(p0, cp, p1), placed)
		}

		score := -cand.penalty
		if clear < safeClearance {
			score -= (safeClearance - clear) * 2.5
		} else {
			// Gentle tie-breaker for extra node clearance without ever outweighing curvature penalties.
			extra := clear - safeClearance
			if extra > 8 {
				extra = 8
			}
			score += extra * 0.04
		}
		if crossings > 0 {
			score -= float32(crossings) * 140.0
		}
		if minGap < safeArcGap {
			score -= (safeArcGap - minGap) * 4.5
		}
		if !inside {
			score -= 200.0
		}

		if idx == 0 && inside && clear >= safeClearance && crossings == 0 && minGap >= safeArcGap {
			return cp, 0, score
		}
		if score > bestScore {
			bestScore = score
			bestCross = crossings
			bestCP = cp
		}
	}
	return bestCP, bestCross, bestScore
}

// layoutMapArcs computes obstacle- and crossing-avoiding quadratic Bézier control points
// for all visible trajectory arcs jointly (shorter arcs placed first, followed by a relaxation pass).
func layoutMapArcs(arcs []mapArcSpec, anchors [][2]float32, bounds ui.Rect) [][2]float32 {
	n := len(arcs)
	if n == 0 {
		return nil
	}
	cps := make([][2]float32, n)
	dists := make([]float32, n)
	obstacles := make([][][2]float32, n)
	order := make([]int, n)

	for i, spec := range arcs {
		order[i] = i
		dists[i] = float32(math.Hypot(float64(spec.P1[0]-spec.P0[0]), float64(spec.P1[1]-spec.P0[1])))
		if dists[i] < 4 {
			cps[i] = [2]float32{(spec.P0[0] + spec.P1[0]) * 0.5, (spec.P0[1] + spec.P1[1]) * 0.5}
			continue
		}
		obs := make([][2]float32, 0, len(anchors))
		for _, a := range anchors {
			if math.Hypot(float64(a[0]-spec.P0[0]), float64(a[1]-spec.P0[1])) < 6 ||
				math.Hypot(float64(a[0]-spec.P1[0]), float64(a[1]-spec.P1[1])) < 6 {
				continue
			}
			dup := false
			for _, prev := range obs {
				if math.Hypot(float64(a[0]-prev[0]), float64(a[1]-prev[1])) < 2 {
					dup = true
					break
				}
			}
			if !dup {
				obs = append(obs, a)
			}
		}
		obstacles[i] = obs
	}

	// Place shorter arcs first so inner corridors stay tight and longer arcs arch cleanly around them.
	sort.SliceStable(order, func(i, j int) bool {
		return dists[order[i]] < dists[order[j]]
	})

	placed := make([]mapPlacedArc, n)
	isPlaced := make([]bool, n)
	scratch := make([]mapPlacedArc, 0, n)

	// Pass 1: greedy shortest-first placement.
	for _, idx := range order {
		if dists[idx] < 4 {
			continue
		}
		scratch = scratch[:0]
		for j := 0; j < n; j++ {
			if isPlaced[j] {
				scratch = append(scratch, placed[j])
			}
		}
		cp, _, _ := chooseMapArcControlPoint(arcs[idx].P0, arcs[idx].P1, arcs[idx].DefaultDir, obstacles[idx], scratch, bounds)
		cps[idx] = cp
		placed[idx] = newMapPlacedArc(arcs[idx].P0, cp, arcs[idx].P1)
		isPlaced[idx] = true
	}

	// Pass 2: single relaxation pass so earlier arcs can flip or adjust if they blocked a later arc.
	if n >= 2 {
		for _, idx := range order {
			if !isPlaced[idx] {
				continue
			}
			scratch = scratch[:0]
			for j := 0; j < n; j++ {
				if j != idx && isPlaced[j] {
					scratch = append(scratch, placed[j])
				}
			}
			curCross, curGap := evaluateArcAgainstPlaced(placed[idx], scratch)
			if curCross == 0 && curGap >= 10.0 {
				continue
			}
			newCP, newCross, _ := chooseMapArcControlPoint(arcs[idx].P0, arcs[idx].P1, arcs[idx].DefaultDir, obstacles[idx], scratch, bounds)
			newPlaced := newMapPlacedArc(arcs[idx].P0, newCP, arcs[idx].P1)
			_, newGap := evaluateArcAgainstPlaced(newPlaced, scratch)
			if newCross < curCross || (newCross == curCross && newGap > curGap+1.0) {
				cps[idx] = newCP
				placed[idx] = newPlaced
			}
		}
	}

	return cps
}

// mapArcControlPointAvoiding chooses a quadratic Bézier control point that routes cleanly around
// intermediate node anchors (e.g. preventing CN -> US arcs from slicing across an intermediate JP dot)
// while keeping the arc inside bounds with minimal unnecessary curvature.
func mapArcControlPointAvoiding(p0, p1 [2]float32, defaultDir float32, obstacles [][2]float32, bounds ui.Rect) [2]float32 {
	cp, _, _ := chooseMapArcControlPoint(p0, p1, defaultDir, obstacles, nil, bounds)
	return cp
}

// evalQuadBezier evaluates a quadratic Bézier curve at t in [0, 1].
func evalQuadBezier(p0, cp, p1 [2]float32, t float32) [2]float32 {
	u := 1 - t
	return [2]float32{
		u*u*p0[0] + 2*u*t*cp[0] + t*t*p1[0],
		u*u*p0[1] + 2*u*t*cp[1] + t*t*p1[1],
	}
}

//go:build !mygo_v0_legacy

package app

import "github.com/egoist/mygo/ui"

// Temporary stubs for Batch 5 pages still gated behind mygo_v0_legacy
// during phased MyGo 1.0 migration. Removed completely in Batch 5.

func (a *app) renderDashboardPage() {
	a.renderPlaceholderPage(
		func() string { return a.catalogTracked().NavDashboard() },
		"MyGo 1.0 Migration · Pending Batch 5",
	)
}
func (a *app) renderInsightsPage() {
	a.renderPlaceholderPage(
		func() string { return a.catalogTracked().NavInsights() },
		"MyGo 1.0 Migration · Pending Batch 5",
	)
}

func (a *app) renderDashboardFailureDrawer()    {}
func (a *app) renderInsightsManageRulesDrawer() {}

type mapGeoWindow struct {
	minLon float32
	maxLon float32
	minLat float32
	maxLat float32
}

type dashboardMapCanvasCache struct {
	bitmap *ui.Bitmap
	w      int
	h      int
	dark   bool
	win    mapGeoWindow
	vp     ui.Rect
}

type dashboardMapCamera struct {
	Manual       bool
	Window       mapGeoWindow
	LastEditAt   int64
	Dragging     bool
	DragMoved    bool
	DragStartX   float32
	DragStartY   float32
	DragStartWin mapGeoWindow
}

func (cam *dashboardMapCamera) reset() {
	cam.Manual = false
	cam.Window = mapGeoWindow{}
	cam.LastEditAt = 0
	cam.Dragging = false
	cam.DragMoved = false
}

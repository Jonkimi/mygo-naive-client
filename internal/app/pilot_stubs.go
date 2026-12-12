//go:build !mygo_v0_legacy

package app

import "github.com/egoist/mygo/ui"

// Pilot-only temporary stubs for menu callbacks whose dialogs live in
// unmigrated ui_editor.go. Removed as soon as ui_editor.go migrates to 1.0.
func (a *app) openCreateServiceDialog() {}
func (a *app) openImportDialog()        {}

// Temporary type placeholders for fields on app whose owning UI files are
// gated behind mygo_v0_legacy during the pilot.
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

type editorForm struct {
	open           bool
	isNew          bool
	returnToDrawer bool
	svcID          string
}

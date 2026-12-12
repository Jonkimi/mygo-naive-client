//go:build !mygo_v0_legacy

package app

import (
	"github.com/egoist/mygo/ui"

	"naive-client/internal/config"
)

// Temporary stubs for pages and dialogs still gated behind mygo_v0_legacy
// during phased MyGo 1.0 migration. Each stub is removed as its owning file
// migrates in Batches 3–5.

func (a *app) openCreateServiceDialog() {
	a.editor.open = true
	a.editor.isNew = true
}
func (a *app) openImportDialog() {
	a.importDlg.open = true
}
func (a *app) openEditServiceDialog(svc config.Service) {
	a.editor.open = true
	a.editor.isNew = false
	a.editor.returnToDrawer = false
	a.editor.svcID = svc.ID
}
func (a *app) openEditServiceFromDrawer(svc config.Service) {
	a.setActiveNodeDrawerID("")
	a.editor.open = true
	a.editor.isNew = false
	a.editor.returnToDrawer = true
	a.editor.svcID = svc.ID
}
func (a *app) openDeleteServiceDialog(svc config.Service) {
	a.deleteDlg.open = true
	a.deleteDlg.svcID = svc.ID
	a.deleteDlg.svcName = svc.Name
}

func (a *app) renderDashboardPage() {
	a.renderPlaceholderPage(
		func() string { return a.catalogTracked().NavDashboard() },
		"MyGo 1.0 Migration · Pending Batch 5",
	)
}
func (a *app) renderRoutingPage() {
	a.renderPlaceholderPage(
		func() string { return a.catalogTracked().NavRouting() },
		"MyGo 1.0 Migration · Pending Batch 4",
	)
}
func (a *app) renderInsightsPage() {
	a.renderPlaceholderPage(
		func() string { return a.catalogTracked().NavInsights() },
		"MyGo 1.0 Migration · Pending Batch 5",
	)
}
func (a *app) renderTailnetPage() {
	a.renderPlaceholderPage(
		func() string { return a.catalogTracked().NavTailnet() },
		"MyGo 1.0 Migration · Pending Batch 3",
	)
}
func (a *app) renderCloudflarePage() {
	a.renderPlaceholderPage(
		func() string { return a.catalogTracked().NavCloudflare() },
		"MyGo 1.0 Migration · Pending Batch 3",
	)
}
func (a *app) renderLogsPage() {
	a.renderPlaceholderPage(
		func() string { return a.catalogTracked().NavLogs() },
		"MyGo 1.0 Migration · Pending Batch 3",
	)
}
func (a *app) renderSettingsPage() {
	a.renderPlaceholderPage(
		func() string { return a.catalogTracked().NavSettings() },
		"MyGo 1.0 Migration · Pending Batch 3",
	)
}

func (a *app) renderDashboardFailureDrawer()    {}
func (a *app) renderEditorDrawer()              {}
func (a *app) renderImportDialog()              {}
func (a *app) renderDeleteDialog()              {}
func (a *app) renderRuleEditorDrawer()          {}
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

type editorForm struct {
	open           bool
	isNew          bool
	returnToDrawer bool
	svcID          string
}

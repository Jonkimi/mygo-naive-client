package app

import (
	"encoding/json"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"naive-client/internal/config"
	"naive-client/internal/runner"
	"naive-client/internal/telemetry"
)

func serviceIDs(svcs []config.Service) []string {
	ids := make([]string, len(svcs))
	for i, s := range svcs {
		ids[i] = s.ID
	}
	return ids
}

// Verifies orthogonal sort modes, latency snapshot anti-jitter, and top-of-unpinned insertion.
func TestNodeOrder_SortModesLatencySnapshotAndNewInsert(t *testing.T) {
	svcs := []config.Service{
		{ID: "svc-c", Name: "Charlie", Protocol: config.ProtoVLESS, Engine: config.EngineSingBox, Server: "c.example.com", ServerPort: 443, UUID: "11111111-1111-1111-1111-111111111111"},
		{ID: "svc-a", Name: "Alpha", Protocol: config.ProtoVLESS, Engine: config.EngineSingBox, Server: "a.example.com", ServerPort: 443, UUID: "22222222-2222-2222-2222-222222222222"},
		{ID: "svc-b", Name: "Bravo", Pinned: true, Protocol: config.ProtoVLESS, Engine: config.EngineSingBox, Server: "b.example.com", ServerPort: 443, UUID: "33333333-3333-3333-3333-333333333333"},
		{ID: "svc-d", Name: "Delta", Protocol: config.ProtoVLESS, Engine: config.EngineSingBox, Server: "d.example.com", ServerPort: 443, UUID: "44444444-4444-4444-4444-444444444444"},
	}

	a, tt, _ := newTestApp(t, svcs)

	if got := normalizeNodeSortMode("active"); got != nodeSortCustom {
		t.Fatalf("normalizeNodeSortMode(active) = %q, want %q", got, nodeSortCustom)
	}

	a.setNodeSortMode(nodeSortCustom)
	if got := serviceIDs(a.orderedServices()); !slices.Equal(got, []string{"svc-b", "svc-c", "svc-a", "svc-d"}) {
		t.Fatalf("custom order = %v, want [svc-b svc-c svc-a svc-d]", got)
	}

	a.setNodeSortMode(nodeSortName)
	if got := serviceIDs(a.orderedServices()); !slices.Equal(got, []string{"svc-b", "svc-a", "svc-c", "svc-d"}) {
		t.Fatalf("name order = %v, want [svc-b svc-a svc-c svc-d]", got)
	}

	a.mgr.SetStatus("svc-d", runner.Status{State: runner.StateRunning, Latency: 120 * time.Millisecond})
	a.mgr.SetStatus("svc-a", runner.Status{State: runner.StateRunning, Latency: 45 * time.Millisecond})
	a.mgr.SetStatus("svc-c", runner.Status{State: runner.StateError, LastError: "dial failed"})
	a.tracker = telemetry.NewTracker()
	a.tracker.RecordDial("svc-d", "example.com", 30*time.Millisecond, nil)
	a.setNodeSortMode(nodeSortLatency)
	if got := serviceIDs(a.orderedServices()); !slices.Equal(got, []string{"svc-b", "svc-d", "svc-a", "svc-c"}) {
		t.Fatalf("initial latency order = %v, want [svc-b svc-d svc-a svc-c]", got)
	}

	a.tracker.RecordDial("svc-a", "example.com", 10*time.Millisecond, nil)
	if got := serviceIDs(a.orderedServices()); !slices.Equal(got, []string{"svc-b", "svc-d", "svc-a", "svc-c"}) {
		t.Fatalf("latency snapshot should remain stable during background changes, got %v", got)
	}
	a.refreshLatencySortSnapshot()
	if got := serviceIDs(a.orderedServices()); !slices.Equal(got, []string{"svc-b", "svc-a", "svc-d", "svc-c"}) {
		t.Fatalf("refreshed latency order = %v, want [svc-b svc-a svc-d svc-c]", got)
	}

	a.setNodeSortMode(nodeSortCustom)
	a.insertNewServices(config.Service{
		ID: "svc-new", Name: "New-Main", Protocol: config.ProtoVLESS, Engine: config.EngineSingBox,
		Server: "new.example.com", ServerPort: 443, UUID: "55555555-5555-5555-5555-555555555555",
	})
	if got := serviceIDs(a.servicesSnapshot()); !slices.Equal(got, []string{"svc-b", "svc-new", "svc-c", "svc-a", "svc-d"}) {
		t.Fatalf("after insertNewServices: ids=%v, want [svc-b svc-new svc-c svc-a svc-d]", got)
	}
	assertGraphHealthy(t, tt)
}

// Verifies pin/unpin, move-up/down, cross-boundary drag sync, filter drag guard, cloning, and persistence.
func TestNodeOrder_PinMoveByAndDragReorderCrossBoundary(t *testing.T) {
	svcs := []config.Service{
		{ID: "svc-1", Name: "Node-1", Tags: []string{"HK"}, Protocol: config.ProtoVLESS, Engine: config.EngineSingBox, Server: "1.example.com", ServerPort: 443, UUID: "11111111-1111-1111-1111-111111111111"},
		{ID: "svc-2", Name: "Node-2", Tags: []string{"JP"}, Protocol: config.ProtoVLESS, Engine: config.EngineSingBox, Server: "2.example.com", ServerPort: 443, UUID: "22222222-2222-2222-2222-222222222222"},
		{ID: "svc-3", Name: "Node-3", Tags: []string{"HK"}, Protocol: config.ProtoVLESS, Engine: config.EngineSingBox, Server: "3.example.com", ServerPort: 443, UUID: "33333333-3333-3333-3333-333333333333"},
		{ID: "svc-4", Name: "Node-4", Tags: []string{"HK"}, Protocol: config.ProtoVLESS, Engine: config.EngineSingBox, Server: "4.example.com", ServerPort: 443, UUID: "44444444-4444-4444-4444-444444444444"},
	}

	a, tt, _ := newTestApp(t, svcs)

	if !a.togglePinService("svc-4") {
		t.Fatal("togglePinService(svc-4) returned false")
	}
	if svcsSnap := a.servicesSnapshot(); !slices.Equal(serviceIDs(svcsSnap), []string{"svc-4", "svc-1", "svc-2", "svc-3"}) || !svcsSnap[0].Pinned {
		t.Fatalf("after pin svc-4: ids=%v pinned0=%v", serviceIDs(svcsSnap), svcsSnap[0].Pinned)
	}

	a.setNodeSortMode(nodeSortName)
	if !a.moveServiceToTop("svc-3") {
		t.Fatal("moveServiceToTop(svc-3) returned false")
	}
	if a.nodeSortMode() != nodeSortCustom || a.snapshotState().NodeSortMode != nodeSortCustom {
		t.Fatalf("expected moveServiceToTop to switch to custom sort mode, got sig=%q snap=%q", a.nodeSortMode(), a.snapshotState().NodeSortMode)
	}
	if msg := a.consumePendingToast(); msg != a.catalog().ToastSwitchedToCustomOrder() {
		t.Fatalf("expected custom-order toast %q, got %q", a.catalog().ToastSwitchedToCustomOrder(), msg)
	}
	if got := serviceIDs(a.servicesSnapshot()); !slices.Equal(got, []string{"svc-4", "svc-3", "svc-1", "svc-2"}) {
		t.Fatalf("after moveServiceToTop(svc-3): ids=%v", got)
	}

	if a.moveServiceBy("svc-3", -1) {
		t.Fatal("expected moveServiceBy(-1) at top of unpinned section to return false")
	}
	if !a.moveServiceBy("svc-3", 1) {
		t.Fatal("expected moveServiceBy(+1) on svc-3 to succeed")
	}
	if got := serviceIDs(a.servicesSnapshot()); !slices.Equal(got, []string{"svc-4", "svc-1", "svc-3", "svc-2"}) {
		t.Fatalf("after moveServiceBy(svc-3, +1): ids=%v", got)
	}

	if !a.reorderVisibleServices(a.orderedServices(), []int{3}, 0) {
		t.Fatal("expected cross-boundary drag to succeed")
	}
	if svcsSnap := a.servicesSnapshot(); !slices.Equal(serviceIDs(svcsSnap), []string{"svc-2", "svc-4", "svc-1", "svc-3"}) {
		t.Fatalf("after dragging svc-2 above pinned: ids=%v", serviceIDs(svcsSnap))
	} else if !svcsSnap[0].Pinned || !svcsSnap[1].Pinned || svcsSnap[2].Pinned {
		t.Fatalf("unexpected pinned flags after drag into pinned zone: [%v %v %v %v]",
			svcsSnap[0].Pinned, svcsSnap[1].Pinned, svcsSnap[2].Pinned, svcsSnap[3].Pinned)
	}
	if msg := a.consumePendingToast(); msg != a.catalog().ToastNodePinned("Node-2") {
		t.Fatalf("expected cross-boundary pin toast, got %q", msg)
	}

	if !a.reorderVisibleServices(a.orderedServices(), []int{0}, 3) {
		t.Fatal("expected drag out of pinned zone to succeed")
	}
	if svcsSnap := a.servicesSnapshot(); !slices.Equal(serviceIDs(svcsSnap), []string{"svc-4", "svc-1", "svc-2", "svc-3"}) {
		t.Fatalf("after dragging svc-2 below svc-1: ids=%v", serviceIDs(svcsSnap))
	} else if svcsSnap[2].Pinned {
		t.Fatal("expected svc-2 to be unpinned after dragging into unpinned zone")
	}
	if msg := a.consumePendingToast(); msg != a.catalog().ToastNodeUnpinned("Node-2") {
		t.Fatalf("expected cross-boundary unpin toast, got %q", msg)
	}

	a.setActiveTagFilter("HK")
	if a.reorderVisibleServices(a.filteredServices(), []int{2}, 1) {
		t.Fatal("expected drag reorder to be disabled while a filter is active")
	}
	a.setActiveTagFilter("")

	a.setNodeSortMode(nodeSortLatency)
	raw, err := os.ReadFile(a.stateFilePath())
	if err != nil {
		t.Fatalf("read persisted state.json: %v", err)
	}
	var saved PersistedState
	if err := json.Unmarshal(raw, &saved); err != nil {
		t.Fatalf("unmarshal state.json: %v", err)
	}
	if saved.NodeSortMode != nodeSortLatency {
		t.Fatalf("persisted NodeSortMode = %q, want %q", saved.NodeSortMode, nodeSortLatency)
	}
	if got := serviceIDs(saved.Services); !slices.Equal(got, []string{"svc-4", "svc-1", "svc-2", "svc-3"}) || !saved.Services[0].Pinned {
		t.Fatalf("persisted Services = %v (pinned0=%v)", got, saved.Services[0].Pinned)
	}

	// Editing a pinned node preserves Pinned; cloning a pinned node creates an unpinned clone.
	a.openEditServiceDialog(a.servicesSnapshot()[0])
	a.editor.name.Set("Node-4-Edited")
	a.saveEditorService()
	svcsAfterEdit := a.servicesSnapshot()
	if !svcsAfterEdit[0].Pinned || svcsAfterEdit[0].Name != "Node-4-Edited" {
		t.Fatalf("expected editing pinned service to preserve Pinned=true, got %+v", svcsAfterEdit[0])
	}
	a.cloneServiceNode(svcsAfterEdit[0])
	svcsAfterClone := a.servicesSnapshot()
	cloned := svcsAfterClone[len(svcsAfterClone)-1]
	if cloned.Pinned {
		t.Fatal("expected cloned service to be unpinned, got Pinned=true")
	}
	assertGraphHealthy(t, tt)
}

// Verifies that the sort dropdown and drag handle are hidden when only one node exists.
func TestNodesUI_SingleNodeHidesSortSelector(t *testing.T) {
	svcs := []config.Service{
		{ID: "svc-only", Name: "Solo-HK", Protocol: config.ProtoVLESS, Engine: config.EngineSingBox, Server: "solo.example.com", ServerPort: 443, UUID: "11111111-1111-1111-1111-111111111111"},
	}

	a, tt, _ := newTestApp(t, svcs)
	a.setActiveTab(TabNodes)
	tt.Frame()

	if _, ok := tt.Find("select-nodes-sort"); ok {
		t.Fatal("expected sort selector to be hidden when only 1 node exists")
	}
	if _, ok := tt.Find("drag-node-svc-only"); ok {
		t.Fatal("expected drag handle to be hidden when only 1 node exists")
	}
	assertGraphHealthy(t, tt)
}

// Verifies drag-and-drop, 1-click symmetrical pin, keyboard navigation/reorder, context menu, filter/sort orthogonality, and zero idle frames.
func TestNodesUI_DragReorderPinKeyboardContextMenuAndIdleBudget(t *testing.T) {
	svcs := []config.Service{
		{ID: "svc-alpha", Name: "Alpha-HK", Protocol: config.ProtoVLESS, Engine: config.EngineSingBox, Server: "a.example.com", ServerPort: 443, UUID: "11111111-1111-1111-1111-111111111111"},
		{ID: "svc-beta", Name: "Beta-JP", Protocol: config.ProtoVLESS, Engine: config.EngineSingBox, Server: "b.example.com", ServerPort: 443, UUID: "22222222-2222-2222-2222-222222222222"},
		{ID: "svc-gamma", Name: "Gamma-US", Protocol: config.ProtoVLESS, Engine: config.EngineSingBox, Server: "c.example.com", ServerPort: 443, UUID: "33333333-3333-3333-3333-333333333333"},
	}

	a, tt, _ := newTestApp(t, svcs)
	a.setActiveTab(TabNodes)
	tt.Frame()
	if tt.Animating() || tt.FrameRequested() {
		t.Fatal("expected idle Nodes view not to request extra frames")
	}

	// 1. Drag Gamma-US above Alpha-HK using pointer press/move/release.
	alphaRect, ok := tt.Find("Alpha-HK")
	if !ok {
		t.Fatal("Alpha-HK not found")
	}
	gammaRect, ok := tt.Find("Gamma-US")
	if !ok {
		t.Fatal("Gamma-US not found")
	}
	from := ui.Point{X: gammaRect.X + gammaRect.W/2, Y: gammaRect.Y + gammaRect.H/2}
	to := ui.Point{X: alphaRect.X + alphaRect.W/2, Y: alphaRect.Y + 2}
	tt.Press(from, 0)
	for step := 1; step <= 4; step++ {
		f := float32(step) / 4
		tt.MoveTo(ui.Point{X: from.X + (to.X-from.X)*f, Y: from.Y + (to.Y-from.Y)*f})
	}
	tt.Release(to)
	tt.Advance(time.Second)

	if got := serviceIDs(a.servicesSnapshot()); !slices.Equal(got, []string{"svc-gamma", "svc-alpha", "svc-beta"}) {
		t.Fatalf("expected drag reorder to yield [svc-gamma svc-alpha svc-beta], got %v", got)
	}
	if a.drawers.nodeID.Peek() != "" {
		t.Fatalf("dragging a node card must not open the details drawer, got %q", a.drawers.nodeID.Peek())
	}
	if tt.Animating() || tt.FrameRequested() {
		t.Fatal("expected idle frame budget after drag reorder animation settles")
	}

	// 2. Symmetrical 1-click Pin / Unpin button on card row + pinned section divider.
	if err := tt.Click("pin-node-svc-beta"); err != nil {
		t.Fatalf("click 1-step pin button on Beta-JP: %v", err)
	}
	tt.Advance(time.Second)
	if svcsSnap := a.servicesSnapshot(); !slices.Equal(serviceIDs(svcsSnap), []string{"svc-beta", "svc-gamma", "svc-alpha"}) || !svcsSnap[0].Pinned {
		t.Fatalf("expected Beta-JP pinned at top, got %v (pinned0=%v)", serviceIDs(svcsSnap), svcsSnap[0].Pinned)
	}
	if err := tt.Click("unpin-node-svc-beta"); err != nil {
		t.Fatalf("click 1-step unpin button on Beta-JP: %v", err)
	}
	tt.Advance(time.Second)
	if a.servicesSnapshot()[0].Pinned {
		t.Fatal("expected Beta-JP to be unpinned after clicking unpin button")
	}
	if a.drawers.nodeID.Peek() != "" {
		t.Fatalf("clicking pin/unpin button must not open details drawer, got %q", a.drawers.nodeID.Peek())
	}

	// 3. Keyboard navigation: Down -> Down -> Alt+Up -> P -> Enter -> Esc.
	tt.Key(0, ui.KeyDown)
	tt.Key(0, ui.KeyDown)
	if a.nodesUI.selectedNodeID.Peek() != "svc-gamma" {
		t.Fatalf("expected selectedNodeID='svc-gamma', got %q", a.nodesUI.selectedNodeID.Peek())
	}
	tt.Key(ui.Alt, ui.KeyUp)
	tt.Advance(time.Second)
	if got := serviceIDs(a.servicesSnapshot()); !slices.Equal(got, []string{"svc-gamma", "svc-beta", "svc-alpha"}) {
		t.Fatalf("expected Alt+Up to move svc-gamma to top, got %v", got)
	}
	tt.Key(0, ui.KeyP)
	tt.Advance(time.Second)
	if !a.servicesSnapshot()[0].Pinned {
		t.Fatal("expected KeyP to pin selected node svc-gamma")
	}
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if a.drawers.nodeID.Peek() != "svc-gamma" {
		t.Fatalf("expected KeyEnter to open details drawer for svc-gamma, got %q", a.drawers.nodeID.Peek())
	}
	tt.Key(0, ui.KeyEscape)
	tt.Advance(400 * time.Millisecond)
	if a.drawers.nodeID.Peek() != "" || a.nodesUI.selectedNodeID.Peek() != "" {
		t.Fatalf("expected Escape to close drawer and clear selection, got drawer=%q sel=%q", a.drawers.nodeID.Peek(), a.nodesUI.selectedNodeID.Peek())
	}

	// 4. Cmd+F focuses search input and typing filters instead of triggering Pin shortcut.
	tt.Key(ui.Cmd, ui.KeyF)
	tt.Type("jp")
	tt.Frame()
	if a.nodesUI.searchQuery.Peek() != "jp" {
		t.Fatalf("expected Cmd+F + typing to set searchQuery='jp', got %q", a.nodesUI.searchQuery.Peek())
	}
	if _, ok := tt.Find("drag-node-svc-beta"); ok {
		t.Fatal("expected drag handle hidden while search filter is active")
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if a.nodesUI.searchQuery.Peek() != "" {
		t.Fatalf("expected Escape in search field to clear query, got %q", a.nodesUI.searchQuery.Peek())
	}

	// 5. Right-click context menu on Alpha-HK triggers Pin to Top.
	cat := a.catalog()
	if err := tt.RightClick("Alpha-HK"); err != nil {
		t.Fatalf("right-click Alpha-HK: %v", err)
	}
	if err := tt.ChooseMenuItem(cat.ActionPinNode()); err != nil {
		t.Fatalf("choose context menu Pin to Top (menu=%v): %v", tt.Menu(), err)
	}
	tt.Advance(time.Second)
	if svcsSnap := a.servicesSnapshot(); svcsSnap[0].ID != "svc-alpha" || !svcsSnap[0].Pinned {
		t.Fatalf("expected context menu Pin to move svc-alpha to index 0, got %v (pinned0=%v)", serviceIDs(svcsSnap), svcsSnap[0].Pinned)
	}

	// 6. Latency sort mode with 0 measured nodes shows gentle empty-data hint and hides drag handles.
	if err := tt.Click("select-nodes-sort"); err != nil {
		t.Fatalf("open sort selector: %v", err)
	}
	tt.Frame()
	if err := tt.Click("btn-nodes-sort-latency"); err != nil {
		t.Fatalf("select Lowest Latency sort: %v", err)
	}
	tt.Advance(time.Second)

	if a.nodeSortMode() != nodeSortLatency || a.snapshotState().NodeSortMode != nodeSortLatency {
		t.Fatalf("expected NodeSortMode=%q, got sig=%q snap=%q", nodeSortLatency, a.nodeSortMode(), a.snapshotState().NodeSortMode)
	}
	if !tt.HasText(cat.NodesSortLatencyNoData()) {
		t.Fatalf("expected latency no-data hint %q when no nodes have latency", cat.NodesSortLatencyNoData())
	}
	if _, ok := tt.Find("btn-nodes-sort-refresh"); !ok {
		t.Fatal("expected refresh latency order button in latency sort mode")
	}
	if _, ok := tt.Find("drag-node-svc-alpha"); ok {
		t.Fatal("expected drag handles hidden in latency sort mode")
	}

	// Switch back to Custom and verify idle frame budget.
	if err := tt.Click("select-nodes-sort"); err != nil {
		t.Fatalf("reopen sort selector: %v", err)
	}
	tt.Frame()
	if err := tt.Click("btn-nodes-sort-custom"); err != nil {
		t.Fatalf("select Custom sort: %v", err)
	}
	tt.Advance(time.Second)

	if a.nodeSortMode() != nodeSortCustom || a.snapshotState().NodeSortMode != nodeSortCustom {
		t.Fatalf("expected NodeSortMode=%q, got sig=%q snap=%q", nodeSortCustom, a.nodeSortMode(), a.snapshotState().NodeSortMode)
	}
	if _, ok := tt.Find("drag-node-svc-alpha"); !ok {
		t.Fatal("expected drag handles restored in custom sort mode")
	}
	if tt.Animating() || tt.FrameRequested() {
		t.Fatal("expected idle frame budget after sort mode switch settles")
	}
	assertGraphHealthy(t, tt)
}

// Regression: gatewayConfigSignatureForSnapshot and collectBootstrapDomainsFor previously preserved
// the UI list order of Services, causing drag-reordering, moving, or pinning nodes to change the
// gateway config signature and trigger an unnecessary gateway restart instead of hot-updating via UpdateNodes.
func TestNodeOrder_ReorderDoesNotChangeGatewaySignature(t *testing.T) {
	a, _, _ := newTestApp(t, []config.Service{
		{ID: "svc-alpha", Name: "Alpha", Engine: config.EngineSingBox, Protocol: config.ProtoVLESS, Server: "alpha.example.com", ServerPort: 443, UUID: "u1"},
		{ID: "svc-beta", Name: "Beta", Engine: config.EngineSidecar, Proxies: []string{"https://u:p@beta.example.com:443"}, Listens: []string{"socks://127.0.0.1:1081"}},
		{ID: "svc-gamma", Name: "Gamma", Engine: config.EngineSingBox, Protocol: config.ProtoTrojan, Server: "gamma.example.com", ServerPort: 443, Password: "p3"},
	})
	a.refreshGatewaySnapshot()

	sigBefore := a.gatewayConfigSignature()

	if !a.reorderVisibleServices(a.orderedServices(), []int{2}, 0) {
		t.Fatal("reorderVisibleServices returned false")
	}
	if got := a.gatewayConfigSignature(); got != sigBefore {
		t.Fatal("drag-reordering nodes must not change gatewayConfigSignature")
	}

	if !a.moveServiceBy("svc-gamma", 1) {
		t.Fatal("moveServiceBy returned false")
	}
	if got := a.gatewayConfigSignature(); got != sigBefore {
		t.Fatal("moving a node must not change gatewayConfigSignature")
	}

	if !a.moveServiceToTop("svc-beta") {
		t.Fatal("moveServiceToTop returned false")
	}
	if got := a.gatewayConfigSignature(); got != sigBefore {
		t.Fatal("moving a node to top must not change gatewayConfigSignature")
	}

	a.togglePinService("svc-alpha")
	if got := a.gatewayConfigSignature(); got != sigBefore {
		t.Fatal("pinning a node must not change gatewayConfigSignature")
	}
}

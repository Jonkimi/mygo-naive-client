package app

import (
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"naive-client/internal/config"
	"naive-client/internal/runner"
)

var nodeListMoveAnim = ui.Animation{Spring: ui.SpringOptions{Duration: 200 * time.Millisecond}}

func (a *app) nodeSortMode() string {
	if a.sig.nodeSortMode != nil {
		return normalizeNodeSortMode(a.sig.nodeSortMode.Peek())
	}
	return nodeSortCustom
}

func (a *app) setNodeSortMode(mode string) {
	norm := normalizeNodeSortMode(mode)
	prevSnap := normalizeNodeSortMode(a.snapshotState().NodeSortMode)
	curSig := ""
	if a.sig.nodeSortMode != nil {
		curSig = normalizeNodeSortMode(a.sig.nodeSortMode.Peek())
		a.sig.nodeSortMode.Set(norm)
	} else {
		a.sig.nodeSortMode = ui.NewSignal(norm)
	}
	changed := prevSnap != norm || curSig != norm
	a.setOpenNodeMenuID("")
	a.setOpenBatchMenu(false)
	if norm == nodeSortLatency {
		a.refreshLatencySortSnapshot()
	} else {
		a.latencySortReady = false
		a.latencySortOrder = nil
	}
	if changed {
		a.commitUIPref()
		a.rebuildTrayMenu()
	}
}

func (a *app) hasActiveNodeFilters() bool {
	return a.nodesUI != nil && a.nodesUI.hasActiveFilters()
}

func (a *app) canDragReorderNodes(visibleCount int) bool {
	return a.nodeSortMode() == nodeSortCustom && !a.hasActiveNodeFilters() && visibleCount > 1
}

func (a *app) serviceStatusRank(svc config.Service) int {
	if a.mgr == nil {
		return 2
	}
	rt := a.mgr.StatusOf(svc.ID)
	switch rt.State {
	case runner.StateRunning, runner.StateStarting:
		return 0
	case runner.StateError:
		return 1
	default:
		if rt.LastError != "" {
			return 1
		}
		return 2
	}
}

func (a *app) serviceEffectiveLatencyMs(svc config.Service) (int, bool) {
	if a.mgr == nil {
		return 0, false
	}
	rt := a.mgr.StatusOf(svc.ID)
	if rt.State != runner.StateRunning && rt.State != runner.StateStarting {
		return 0, false
	}
	if a.tracker != nil {
		sc := a.tracker.GetScore(svc.ID)
		if sc.EWMA > 0 {
			return max(1, int(sc.EWMA.Milliseconds())), true
		}
	}
	if rt.Latency > 0 {
		return max(1, int(rt.Latency.Milliseconds())), true
	}
	return 0, false
}

func (a *app) countServicesWithLatency(svcs []config.Service) int {
	n := 0
	for _, svc := range svcs {
		if _, ok := a.serviceEffectiveLatencyMs(svc); ok {
			n++
		}
	}
	return n
}

func (a *app) orderedServicesLive(mode string) []config.Service {
	out := a.servicesSnapshot()
	if len(out) == 0 {
		return nil
	}

	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Pinned != out[j].Pinned {
			return out[i].Pinned
		}
		switch mode {
		case nodeSortLatency:
			li, hasI := a.serviceEffectiveLatencyMs(out[i])
			lj, hasJ := a.serviceEffectiveLatencyMs(out[j])
			if hasI != hasJ {
				return hasI
			}
			if hasI && li != lj {
				return li < lj
			}
			ri, rj := a.serviceStatusRank(out[i]), a.serviceStatusRank(out[j])
			if ri != rj {
				return ri < rj
			}
			return false
		case nodeSortName:
			ni := strings.ToLower(out[i].Name)
			nj := strings.ToLower(out[j].Name)
			if ni != nj {
				return ni < nj
			}
			return false
		default:
			return false
		}
	})
	return out
}

// refreshLatencySortSnapshot captures the current live latency ordering so
// background periodic probes do not cause rows to jump under the pointer.
func (a *app) refreshLatencySortSnapshot() {
	live := a.orderedServicesLive(nodeSortLatency)
	ids := make([]string, len(live))
	for i, s := range live {
		ids[i] = s.ID
	}
	a.latencySortOrder = ids
	a.latencySortReady = true
	bumpRev(a.sig.latencySortRev)
}

// orderedServices returns a copy of services ordered according to Pinned
// status (pinned nodes always first) and the active NodeSortMode.
func (a *app) orderedServices() []config.Service {
	mode := a.nodeSortMode()
	if mode != nodeSortLatency || !a.latencySortReady {
		return a.orderedServicesLive(mode)
	}
	out := a.servicesSnapshot()
	if len(out) == 0 {
		return nil
	}

	rank := make(map[string]int, len(a.latencySortOrder))
	for i, id := range a.latencySortOrder {
		rank[id] = i
	}

	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Pinned != out[j].Pinned {
			return out[i].Pinned
		}
		ri, hasI := rank[out[i].ID]
		rj, hasJ := rank[out[j].ID]
		if hasI != hasJ {
			return hasI
		}
		if hasI && ri != rj {
			return ri < rj
		}
		// Fallback to live latency for nodes added after the snapshot.
		li, okI := a.serviceEffectiveLatencyMs(out[i])
		lj, okJ := a.serviceEffectiveLatencyMs(out[j])
		if okI != okJ {
			return okI
		}
		if okI && li != lj {
			return li < lj
		}
		return false
	})
	return out
}

// partitionPinnedServices stably places pinned services ahead of unpinned services.
func partitionPinnedServices(svcs []config.Service) []config.Service {
	out := make([]config.Service, 0, len(svcs))
	for _, s := range svcs {
		if s.Pinned {
			out = append(out, s)
		}
	}
	for _, s := range svcs {
		if !s.Pinned {
			out = append(out, s)
		}
	}
	return out
}

// insertNewServices inserts newly created or imported services at the top of the
// unpinned section (right below pinned nodes) so new nodes are immediately visible.
func (a *app) insertNewServices(svcs ...config.Service) {
	if len(svcs) == 0 {
		return
	}
	normalized := partitionPinnedServices(a.servicesSnapshot())
	insertAt := 0
	for insertAt < len(normalized) && normalized[insertAt].Pinned {
		insertAt++
	}
	a.setServices(slices.Insert(normalized, insertAt, svcs...))
	a.syncCompanionWarpServices()
	if a.latencySortReady && a.nodeSortMode() == nodeSortLatency {
		a.refreshLatencySortSnapshot()
	}
}

// canMoveServiceToTop reports whether moving svc to the top of its section
// (pinned or unpinned) would change the current display order.
func (a *app) canMoveServiceToTop(svc config.Service) bool {
	if a.servicesLen() <= 1 {
		return false
	}
	if a.nodeSortMode() != nodeSortCustom {
		return true
	}
	ordered := a.orderedServices()
	for _, s := range ordered {
		if s.Pinned == svc.Pinned {
			return s.ID != svc.ID
		}
	}
	return false
}

// canMoveServiceBy reports whether svc can be moved by delta (-1 up, +1 down)
// within its pinned or unpinned section in unfiltered custom sort mode.
func (a *app) canMoveServiceBy(svc config.Service, delta int) bool {
	if delta == 0 || a.nodeSortMode() != nodeSortCustom || a.hasActiveNodeFilters() || a.servicesLen() <= 1 {
		return false
	}
	normalized := partitionPinnedServices(a.servicesSnapshot())
	idx := -1
	for i := range normalized {
		if normalized[i].ID == svc.ID {
			idx = i
			break
		}
	}
	if idx < 0 {
		return false
	}
	target := idx + delta
	if target < 0 || target >= len(normalized) {
		return false
	}
	return normalized[target].Pinned == normalized[idx].Pinned
}

// moveServiceBy shifts a service up (delta < 0) or down (delta > 0) within its
// pinned/unpinned section in unfiltered custom sort mode.
func (a *app) moveServiceBy(id string, delta int) bool {
	if delta == 0 || a.nodeSortMode() != nodeSortCustom || a.hasActiveNodeFilters() {
		return false
	}
	normalized := partitionPinnedServices(a.servicesSnapshot())
	idx := -1
	for i := range normalized {
		if normalized[i].ID == id {
			idx = i
			break
		}
	}
	if idx < 0 {
		return false
	}
	target := idx + delta
	if target < 0 || target >= len(normalized) || normalized[target].Pinned != normalized[idx].Pinned {
		return false
	}
	normalized[idx], normalized[target] = normalized[target], normalized[idx]
	a.setServices(normalized)
	a.setOpenNodeMenuID("")
	a.setOpenBatchMenu(false)
	a.refreshServicesSnapshot()
	a.commitRouting()
	a.rebuildTrayMenu()
	if a.serviceList != nil {
		a.serviceList.ScrollTo(target, 0)
	}
	return true
}

// togglePinService pins or unpins a service, placing newly pinned services at the
// top of the pinned section and newly unpinned services at the top of the unpinned section.
func (a *app) togglePinService(id string) bool {
	normalized := partitionPinnedServices(a.servicesSnapshot())
	idx := -1
	for i := range normalized {
		if normalized[i].ID == id {
			idx = i
			break
		}
	}
	if idx < 0 {
		return false
	}

	svc := normalized[idx]
	svc.Pinned = !svc.Pinned
	remaining := append(normalized[:idx:idx], normalized[idx+1:]...)

	insertAt := 0
	if !svc.Pinned {
		for insertAt < len(remaining) && remaining[insertAt].Pinned {
			insertAt++
		}
	}

	a.setServices(slices.Insert(remaining, insertAt, svc))
	a.setOpenNodeMenuID("")
	a.setOpenBatchMenu(false)
	if a.latencySortReady && a.nodeSortMode() == nodeSortLatency {
		a.refreshLatencySortSnapshot()
	}
	a.refreshServicesSnapshot()
	a.commitRouting()
	a.rebuildTrayMenu()
	if svc.Pinned && a.serviceList != nil {
		a.serviceList.ScrollTo(0, 0)
	}
	return true
}

// moveServiceToTop moves a service to the top of its section (pinned or unpinned)
// and switches the list to custom sort mode so the manual order is visible.
func (a *app) moveServiceToTop(id string) bool {
	normalized := partitionPinnedServices(a.servicesSnapshot())
	idx := -1
	for i := range normalized {
		if normalized[i].ID == id {
			idx = i
			break
		}
	}
	if idx < 0 {
		return false
	}

	wasNonCustom := a.nodeSortMode() != nodeSortCustom
	svc := normalized[idx]
	remaining := append(normalized[:idx:idx], normalized[idx+1:]...)

	insertAt := 0
	if !svc.Pinned {
		for insertAt < len(remaining) && remaining[insertAt].Pinned {
			insertAt++
		}
	}

	a.setServices(slices.Insert(remaining, insertAt, svc))
	if a.sig.nodeSortMode != nil {
		a.sig.nodeSortMode.Set(nodeSortCustom)
	} else {
		a.sig.nodeSortMode = ui.NewSignal(nodeSortCustom)
	}
	a.latencySortReady = false
	a.latencySortOrder = nil
	a.setOpenNodeMenuID("")
	a.setOpenBatchMenu(false)
	a.refreshServicesSnapshot()
	a.commitRouting()
	a.rebuildTrayMenu()
	if a.serviceList != nil {
		a.serviceList.ScrollTo(insertAt, 0)
	}
	if wasNonCustom {
		a.toast(a.catalog().ToastSwitchedToCustomOrder())
	}
	return true
}

// reorderVisibleServices applies a drag-and-drop reorder from the currently visible
// list (in unfiltered custom sort mode) back to the services store. Dragging across the
// pinned/unpinned boundary updates the dragged service's Pinned state so it lands
// at the exact drop boundary shown to the user and emits a brief status toast.
func (a *app) reorderVisibleServices(visible []config.Service, rows []int, to int) bool {
	if !a.canDragReorderNodes(len(visible)) || len(rows) == 0 {
		return false
	}
	if to < 0 {
		to = 0
	}
	if to > len(visible) {
		to = len(visible)
	}

	draggedSet := make(map[string]bool, len(rows))
	var validRows []int
	for _, r := range rows {
		if r < 0 || r >= len(visible) {
			continue
		}
		id := visible[r].ID
		if !draggedSet[id] {
			draggedSet[id] = true
			validRows = append(validRows, r)
		}
	}
	if len(validRows) == 0 {
		return false
	}
	if len(validRows) == 1 && (to == validRows[0] || to == validRows[0]+1) {
		return false
	}

	pinnedVisible := 0
	for _, s := range visible {
		if s.Pinned {
			pinnedVisible++
		}
	}

	normalized := partitionPinnedServices(a.servicesSnapshot())
	byID := make(map[string]config.Service, len(normalized))
	for _, s := range normalized {
		byID[s.ID] = s
	}

	var pinChangedName string
	var pinChangedTo bool
	moved := make([]config.Service, 0, len(validRows))
	for _, r := range validRows {
		svc, ok := byID[visible[r].ID]
		if !ok {
			continue
		}
		oldPinned := svc.Pinned
		switch {
		case to < pinnedVisible:
			svc.Pinned = true
		case to > pinnedVisible:
			svc.Pinned = false
		}
		if svc.Pinned != oldPinned {
			pinChangedName = svc.Name
			pinChangedTo = svc.Pinned
		}
		moved = append(moved, svc)
	}
	if len(moved) == 0 {
		return false
	}

	var beforeID, afterID string
	for k := to; k < len(visible); k++ {
		if !draggedSet[visible[k].ID] {
			beforeID = visible[k].ID
			break
		}
	}
	if beforeID == "" {
		for k := to - 1; k >= 0; k-- {
			if !draggedSet[visible[k].ID] {
				afterID = visible[k].ID
				break
			}
		}
	}

	remaining := make([]config.Service, 0, len(normalized)-len(moved))
	for _, s := range normalized {
		if !draggedSet[s.ID] {
			remaining = append(remaining, s)
		}
	}

	insertAt := len(remaining)
	if beforeID != "" {
		for i, s := range remaining {
			if s.ID == beforeID {
				insertAt = i
				break
			}
		}
	} else if afterID != "" {
		for i, s := range remaining {
			if s.ID == afterID {
				insertAt = i + 1
				break
			}
		}
	} else {
		insertAt = 0
	}

	reordered := partitionPinnedServices(slices.Insert(remaining, insertAt, moved...))
	a.setServices(reordered)
	a.nodesUI.closeMenus()
	a.refreshServicesSnapshot()
	a.commitRouting()
	a.rebuildTrayMenu()
	if pinChangedName != "" {
		if pinChangedTo {
			a.toast(a.catalog().ToastNodePinned(pinChangedName))
		} else {
			a.toast(a.catalog().ToastNodeUnpinned(pinChangedName))
		}
	}
	return true
}

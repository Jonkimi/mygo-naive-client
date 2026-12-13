package app

import (
	"strings"

	"github.com/egoist/mygo/ui"
)

// nodesUIState owns all reactive UI signals for the Nodes page toolbar, filters,
// selection, menus, and batch testing state.
// Signals are the single source of truth — there are no mirrored plain fields
// on app or ui.Watch mirror callbacks.
type nodesUIState struct {
	searchQuery       *ui.Signal[string]
	activeTagFilter   *ui.Signal[string]
	onlyRunningFilter *ui.Signal[bool]
	selectedNodeID    *ui.Signal[string]
	openNodeMenuID    *ui.Signal[string]
	openBatchMenu     *ui.Signal[bool]
	batchTesting      *ui.Signal[bool]
	batchStage        *ui.Signal[string]
}

func newNodesUIState() *nodesUIState {
	return &nodesUIState{
		searchQuery:       ui.NewSignal(""),
		activeTagFilter:   ui.NewSignal(""),
		onlyRunningFilter: ui.NewSignal(false),
		selectedNodeID:    ui.NewSignal(""),
		openNodeMenuID:    ui.NewSignal(""),
		openBatchMenu:     ui.NewSignal(false),
		batchTesting:      ui.NewSignal(false),
		batchStage:        ui.NewSignal(""),
	}
}

func (s *nodesUIState) closeMenus() {
	s.openNodeMenuID.Set("")
	s.openBatchMenu.Set(false)
}

func (s *nodesUIState) toggleBatchMenu() {
	s.openNodeMenuID.Set("")
	s.openBatchMenu.Set(!s.openBatchMenu.Peek())
}

func (s *nodesUIState) toggleNodeMenu(id string) {
	s.openBatchMenu.Set(false)
	if s.openNodeMenuID.Peek() == id {
		s.openNodeMenuID.Set("")
	} else {
		s.openNodeMenuID.Set(id)
	}
}

func (s *nodesUIState) resetFilters() {
	s.activeTagFilter.Set("")
	s.searchQuery.Set("")
	s.onlyRunningFilter.Set(false)
}

func (s *nodesUIState) hasActiveFilters() bool {
	return s.activeTagFilter.Peek() != "" || s.onlyRunningFilter.Peek() || strings.TrimSpace(s.searchQuery.Peek()) != ""
}

func (s *nodesUIState) setBatchState(testing bool, stage string) {
	s.batchTesting.Set(testing)
	s.batchStage.Set(stage)
}

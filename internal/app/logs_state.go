package app

import (
	"slices"

	"github.com/egoist/mygo/ui"

	"naive-client/internal/runner"
)

// logsState owns all reactive UI signals for the Logs page and the per-node Log Drawer.
// Signals are the single source of truth — there are no mirrored plain fields on app
// or ui.Watch mirror callbacks.
type logsState struct {
	// Per-node log drawer
	drawerID            *ui.Signal[string]
	drawerSearch        *ui.Signal[string]
	drawerLevel         *ui.Signal[string]
	drawerPaused        *ui.Signal[bool]
	drawerFrozenEntries *ui.Signal[[]runner.LogEntry]

	// Logs page
	subTab         *ui.Signal[int]
	levelFilter    *ui.Signal[string]
	sourceFilter   *ui.Signal[string]
	searchQuery    *ui.Signal[string]
	selectedNodeID *ui.Signal[string]
	paused         *ui.Signal[bool]
	frozenLines    *ui.Signal[[]string]
	engineLevel    *ui.Signal[string]
}

func newLogsState(initialEngineLevel string) *logsState {
	return &logsState{
		drawerID:            ui.NewSignal(""),
		drawerSearch:        ui.NewSignal(""),
		drawerLevel:         ui.NewSignal(""),
		drawerPaused:        ui.NewSignal(false),
		drawerFrozenEntries: ui.NewSignalFunc([]runner.LogEntry(nil), nil),

		subTab:         ui.NewSignal(0),
		levelFilter:    ui.NewSignal(""),
		sourceFilter:   ui.NewSignal(""),
		searchQuery:    ui.NewSignal(""),
		selectedNodeID: ui.NewSignal(""),
		paused:         ui.NewSignal(false),
		frozenLines:    ui.NewSignalFunc([]string(nil), nil),
		engineLevel:    ui.NewSignal(normalizeLogLevel(initialEngineLevel)),
	}
}

func (s *logsState) resetDrawer() {
	s.drawerSearch.Set("")
	s.drawerLevel.Set("")
	s.drawerPaused.Set(false)
	s.drawerFrozenEntries.Set(nil)
}

func (s *logsState) setDrawerID(id string) {
	if id != s.drawerID.Peek() {
		s.resetDrawer()
	}
	s.drawerID.Set(id)
}

func (s *logsState) dismissDrawer() {
	s.drawerID.Set("")
	s.resetDrawer()
}

func (s *logsState) pauseDrawer(entries []runner.LogEntry) {
	if len(entries) == 0 {
		s.drawerFrozenEntries.Set([]runner.LogEntry{})
	} else {
		s.drawerFrozenEntries.Set(slices.Clone(entries))
	}
	s.drawerPaused.Set(true)
}

func (s *logsState) resumeDrawer() {
	s.drawerPaused.Set(false)
	s.drawerFrozenEntries.Set(nil)
}

func (s *logsState) clearDrawerFilters() {
	s.drawerSearch.Set("")
	s.drawerLevel.Set("")
}

func (s *logsState) resetPagePause() {
	s.paused.Set(false)
	s.frozenLines.Set(nil)
}

func (s *logsState) pausePage(lines []string) {
	if len(lines) == 0 {
		s.frozenLines.Set([]string{})
	} else {
		s.frozenLines.Set(slices.Clone(lines))
	}
	s.paused.Set(true)
}

func (s *logsState) effectiveSourceFilter() string {
	if s.subTab.Peek() != 0 {
		return ""
	}
	return s.sourceFilter.Peek()
}

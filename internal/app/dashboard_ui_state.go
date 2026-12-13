package app

import "github.com/egoist/mygo/ui"

// dashboardUIState owns all reactive UI signals and scroll states for the Dashboard page,
// including lanes, trajectory map selection/hover/expansion, failure drawer, and EWMA help.
// Signals are the single source of truth — there are no mirrored plain fields on app
// or ui.Watch mirror callbacks.
type dashboardUIState struct {
	topologyView      *ui.Signal[string]
	selectedLane      *ui.Signal[string]
	lanesExpanded     *ui.Signal[bool]
	mapExpanded       *ui.Signal[bool]
	selectedMapKey    *ui.Signal[string]
	selectedMapNodeID *ui.Signal[string]
	hoveredMapKey     *ui.Signal[string]
	hoveredMapNodeID  *ui.Signal[string]
	mapCamRev         *ui.Signal[uint64]
	expandedMapCamRev *ui.Signal[uint64]
	failureDrawerOpen *ui.Signal[bool]
	ewmaHelpOpen      *ui.Signal[bool]

	expandedScroll *ui.ScrollState
	appsScroll     *ui.ScrollState
	ewmaScroll     *ui.ScrollState
	failureScroll  *ui.ScrollState
	mapExitsScroll *ui.ScrollState
}

func newDashboardUIState(initialTopologyView string) *dashboardUIState {
	return &dashboardUIState{
		topologyView:      ui.NewSignal(initialTopologyView),
		selectedLane:      ui.NewSignal(""),
		lanesExpanded:     ui.NewSignal(false),
		mapExpanded:       ui.NewSignal(false),
		selectedMapKey:    ui.NewSignal(""),
		selectedMapNodeID: ui.NewSignal(""),
		hoveredMapKey:     ui.NewSignal(""),
		hoveredMapNodeID:  ui.NewSignal(""),
		mapCamRev:         ui.NewSignal[uint64](0),
		expandedMapCamRev: ui.NewSignal[uint64](0),
		failureDrawerOpen: ui.NewSignal(false),
		ewmaHelpOpen:      ui.NewSignal(false),

		expandedScroll: ui.NewScrollState(),
		appsScroll:     ui.NewScrollState(),
		ewmaScroll:     ui.NewScrollState(),
		failureScroll:  ui.NewScrollState(),
		mapExitsScroll: ui.NewScrollState(),
	}
}

func (s *dashboardUIState) setSelectedLane(laneID string) {
	s.selectedLane.Set(laneID)
}

func (s *dashboardUIState) setLanesExpanded(open bool) {
	s.lanesExpanded.Set(open)
	if !open && s.expandedScroll != nil {
		s.expandedScroll.ScrollTo(0, 0)
	}
}

func (s *dashboardUIState) setSelectedMap(clusterKey, nodeID string) {
	s.selectedMapKey.Set(clusterKey)
	s.selectedMapNodeID.Set(nodeID)
}

func (s *dashboardUIState) setHoveredMap(clusterKey, nodeID string) {
	s.hoveredMapKey.Set(clusterKey)
	s.hoveredMapNodeID.Set(nodeID)
}

func (s *dashboardUIState) setFailureDrawerOpen(open bool) {
	s.failureDrawerOpen.Set(open)
	if open && s.failureScroll != nil {
		s.failureScroll.ScrollTo(0, 0)
	}
}

func (s *dashboardUIState) setEwmaHelpOpen(open bool) {
	s.ewmaHelpOpen.Set(open)
}

func (s *dashboardUIState) bumpMapCam() {
	bumpRev(s.mapCamRev)
}

func (s *dashboardUIState) bumpExpandedMapCam() {
	bumpRev(s.expandedMapCamRev)
}

package app

import (
	"sort"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
)

const dashboardMapExitCooldown = 15 * time.Second

// dashboardMapExitOrderer maintains two-tier (Active vs Standby) cooldown hysteresis and
// hover-freeze snapshots for the panoramic Active Exits panel so rows never jump on speed jitter.
type dashboardMapExitOrderer struct {
	clockNow      func() time.Time
	lastActiveAt  map[string]time.Time
	frozenOrder   []string
	frozenActive  map[string]bool
	hasFrozenSnap bool
}

func newDashboardMapExitOrderer() *dashboardMapExitOrderer {
	return &dashboardMapExitOrderer{
		lastActiveAt: make(map[string]time.Time),
		frozenActive: make(map[string]bool),
	}
}

func (o *dashboardMapExitOrderer) now() time.Time {
	if o != nil && o.clockNow != nil {
		return o.clockNow()
	}
	return time.Now()
}

func (o *dashboardMapExitOrderer) resetFrozen() {
	if o == nil {
		return
	}
	o.frozenOrder = nil
	clear(o.frozenActive)
	o.hasFrozenSnap = false
}

// orderSceneExits partitions exits into Active (live traffic/conns or within cooldown) and Standby
// tiers, sorting stably by configured service order and name inside each tier.
func (o *dashboardMapExitOrderer) orderSceneExits(exits []dashboardMapExitNode, now time.Time) {
	present := make(map[string]struct{}, len(exits))
	for i := range exits {
		nd := &exits[i]
		present[nd.NodeID] = struct{}{}
		live := nd.totalRate() > 0 || nd.ActiveConns > 0
		if live {
			if o != nil {
				if o.lastActiveAt == nil {
					o.lastActiveAt = make(map[string]time.Time)
				}
				o.lastActiveAt[nd.NodeID] = now
			}
			nd.IsActiveTier = true
			continue
		}
		if o != nil {
			if lastAt, ok := o.lastActiveAt[nd.NodeID]; ok && !now.Before(lastAt) && now.Sub(lastAt) < dashboardMapExitCooldown {
				nd.IsActiveTier = true
				continue
			}
			delete(o.lastActiveAt, nd.NodeID)
		}
		nd.IsActiveTier = false
	}
	if o != nil {
		for id := range o.lastActiveAt {
			if _, ok := present[id]; !ok {
				delete(o.lastActiveAt, id)
			}
		}
	}

	sort.SliceStable(exits, func(i, j int) bool {
		if exits[i].IsActiveTier != exits[j].IsActiveTier {
			return exits[i].IsActiveTier
		}
		if exits[i].ConfigOrder != exits[j].ConfigOrder {
			return exits[i].ConfigOrder < exits[j].ConfigOrder
		}
		ni, nj := strings.ToLower(exits[i].Name), strings.ToLower(exits[j].Name)
		if ni != nj {
			return ni < nj
		}
		if exits[i].Name != exits[j].Name {
			return exits[i].Name < exits[j].Name
		}
		return exits[i].NodeID < exits[j].NodeID
	})
}

func (o *dashboardMapExitOrderer) captureSnapshot(exits []dashboardMapExitNode) {
	if o == nil {
		return
	}
	o.frozenOrder = o.frozenOrder[:0]
	if o.frozenActive == nil {
		o.frozenActive = make(map[string]bool, len(exits))
	} else {
		clear(o.frozenActive)
	}
	for _, nd := range exits {
		o.frozenOrder = append(o.frozenOrder, nd.NodeID)
		o.frozenActive[nd.NodeID] = nd.IsActiveTier
	}
	o.hasFrozenSnap = true
}

// applyHoverFreeze keeps row positions and tier membership frozen while the pointer hovers the
// Active Exits panel, while still projecting live throughput/latency updates into each row.
func (o *dashboardMapExitOrderer) applyHoverFreeze(exits []dashboardMapExitNode, hovered bool) []dashboardMapExitNode {
	if o == nil {
		return exits
	}
	if !hovered {
		o.captureSnapshot(exits)
		return exits
	}
	if !o.hasFrozenSnap {
		o.captureSnapshot(exits)
		return exits
	}

	byID := make(map[string]dashboardMapExitNode, len(exits))
	for _, nd := range exits {
		byID[nd.NodeID] = nd
	}

	out := make([]dashboardMapExitNode, 0, len(exits))
	for _, id := range o.frozenOrder {
		if nd, ok := byID[id]; ok {
			nd.IsActiveTier = o.frozenActive[id]
			out = append(out, nd)
			delete(byID, id)
		}
	}
	// Append any newly started nodes at the bottom of Standby while hovered so existing rows
	// never shift vertically under the pointer; they promote immediately once hover ends.
	if len(byID) > 0 {
		for _, nd := range exits {
			if _, remaining := byID[nd.NodeID]; remaining {
				nd.IsActiveTier = false
				out = append(out, nd)
				delete(byID, nd.NodeID)
			}
		}
	}
	return out
}

// dashboardUIState owns all reactive UI signals and scroll states for the Dashboard page,
// including lanes, trajectory map selection/hover/expansion, failure drawer, and EWMA help.
// Signals are the single source of truth — there are no mirrored plain fields on app
// or ui.Watch mirror callbacks.
type dashboardUIState struct {
	topologyView      *ui.Signal[string]
	mapProjection     *ui.Signal[string]
	selectedLane      *ui.Signal[string]
	lanesExpanded     *ui.Signal[bool]
	mapExpanded       *ui.Signal[bool]
	mapExitsHovered   *ui.Signal[bool]
	selectedMapKey    *ui.Signal[string]
	selectedMapNodeID *ui.Signal[string]
	hoveredMapKey     *ui.Signal[string]
	hoveredMapNodeID  *ui.Signal[string]
	mapCamRev         *ui.Signal[uint64]
	expandedMapCamRev *ui.Signal[uint64]
	failureDrawerOpen *ui.Signal[bool]
	ewmaHelpOpen      *ui.Signal[bool]

	exitOrder *dashboardMapExitOrderer

	expandedScroll *ui.ScrollState
	appsScroll     *ui.ScrollState
	ewmaScroll     *ui.ScrollState
	failureScroll  *ui.ScrollState
	mapExitsScroll *ui.ScrollState
}

func newDashboardUIState(initialTopologyView, initialMapProjection string) *dashboardUIState {
	return &dashboardUIState{
		topologyView:      ui.NewSignal(initialTopologyView),
		mapProjection:     ui.NewSignal(string(normalizeMapProjection(initialMapProjection))),
		selectedLane:      ui.NewSignal(""),
		lanesExpanded:     ui.NewSignal(false),
		mapExpanded:       ui.NewSignal(false),
		mapExitsHovered:   ui.NewSignal(false),
		selectedMapKey:    ui.NewSignal(""),
		selectedMapNodeID: ui.NewSignal(""),
		hoveredMapKey:     ui.NewSignal(""),
		hoveredMapNodeID:  ui.NewSignal(""),
		mapCamRev:         ui.NewSignal[uint64](0),
		expandedMapCamRev: ui.NewSignal[uint64](0),
		failureDrawerOpen: ui.NewSignal(false),
		ewmaHelpOpen:      ui.NewSignal(false),

		exitOrder: newDashboardMapExitOrderer(),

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

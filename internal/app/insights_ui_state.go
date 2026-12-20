package app

import (
	"time"

	"github.com/egoist/mygo/ui"

	"naive-client/internal/telemetry"
)

// insightsUIState owns all reactive UI signals, stores, and scroll states for the Insights page
// (Security & Blocking, Traffic Statistics, and Active Connections).
// Signals and Stores are the single source of truth for Blocker settings — hydrated
// from PersistedState only via syncBlockerFromState() on load/test replacement.
type insightsUIState struct {
	rev                  *ui.Signal[uint64]
	subTab               *ui.Signal[int]
	filter               *ui.Signal[string]
	search               *ui.Signal[string]
	showManageRules      *ui.Signal[bool]
	blockerEnabled       *ui.Signal[bool]
	blockerBlockAds      *ui.Signal[bool]
	blockerSubscriptions *ui.Store[[]string]
	blockerAllowlist     *ui.Store[[]string]
	blockerDenylist      *ui.Store[[]string]
	allowlistInput       *ui.Signal[string]
	denylistInput        *ui.Signal[string]
	subscriptionInput    *ui.Signal[string]
	trafficRange      *ui.Signal[int]
	trafficDim        *ui.Signal[int]
	trafficSearch     *ui.Signal[string]
	trafficSortCol    *ui.Signal[int]
	trafficSortAsc    *ui.Signal[bool]
	connsPaused       *ui.Signal[bool]
	connsNetFilter    *ui.Signal[int]
	connsSearch       *ui.Signal[string]
	connsSortCol      *ui.Signal[int]
	connsSortAsc      *ui.Signal[bool]

	rulesScroll   *ui.ScrollState
	trafficScroll *ui.ScrollState
	connsScroll   *ui.ScrollState

	connsFrozen   []telemetry.ActiveConnSnapshot
	connsFrozenAt time.Time
}

func newInsightsUIState(st PersistedState) *insightsUIState {
	return &insightsUIState{
		rev:                  ui.NewSignal[uint64](0),
		subTab:               ui.NewSignal(0),
		filter:               ui.NewSignal(""),
		search:               ui.NewSignal(""),
		showManageRules:      ui.NewSignal(false),
		blockerEnabled:       ui.NewSignal(st.BlockerEnabled),
		blockerBlockAds:      ui.NewSignal(st.BlockerBlockAds),
		blockerSubscriptions: ui.NewStore(append([]string(nil), st.BlockerSubscriptions...)),
		blockerAllowlist:     ui.NewStore(append([]string(nil), st.BlockerAllowlist...)),
		blockerDenylist:      ui.NewStore(append([]string(nil), st.BlockerDenylist...)),
		allowlistInput:       ui.NewSignal(""),
		denylistInput:        ui.NewSignal(""),
		subscriptionInput:    ui.NewSignal(""),
		trafficRange:      ui.NewSignal(0),
		trafficDim:        ui.NewSignal(0),
		trafficSearch:     ui.NewSignal(""),
		trafficSortCol:    ui.NewSignal(0),
		trafficSortAsc:    ui.NewSignal(false),
		connsPaused:       ui.NewSignal(false),
		connsNetFilter:    ui.NewSignal(0),
		connsSearch:       ui.NewSignal(""),
		connsSortCol:      ui.NewSignal(0),
		connsSortAsc:      ui.NewSignal(false),

		rulesScroll:   ui.NewScrollState(),
		trafficScroll: ui.NewScrollState(),
		connsScroll:   ui.NewScrollState(),
	}
}

func (s *insightsUIState) bumpRev() {
	bumpRev(s.rev)
}

func reconcileStringStore(store *ui.Store[[]string], items []string) {
	if store == nil {
		return
	}
	cloned := append([]string(nil), items...)
	store.Update(func(dst *[]string) {
		ui.Reconcile(dst, cloned, func(v string) string { return v })
	})
}

func (s *insightsUIState) syncBlockerFromState(st PersistedState) {
	s.blockerEnabled.Set(st.BlockerEnabled)
	s.blockerBlockAds.Set(st.BlockerBlockAds)
	reconcileStringStore(s.blockerSubscriptions, st.BlockerSubscriptions)
	reconcileStringStore(s.blockerAllowlist, st.BlockerAllowlist)
	reconcileStringStore(s.blockerDenylist, st.BlockerDenylist)
}

func (s *insightsUIState) setSubTab(sub int) {
	if sub < 0 || sub > 2 {
		sub = 0
	}
	if sub != 0 {
		s.showManageRules.Set(false)
	}
	if sub != 2 && s.connsPaused.Peek() {
		s.connsFrozen = nil
		s.connsPaused.Set(false)
	}
	s.subTab.Set(sub)
}

func (s *insightsUIState) setShowManageRules(open bool) {
	s.showManageRules.Set(open)
}

func (s *insightsUIState) toggleTrafficSort(col int) {
	if s.trafficSortCol.Peek() == col {
		s.trafficSortAsc.Set(!s.trafficSortAsc.Peek())
	} else {
		s.trafficSortCol.Set(col)
		s.trafficSortAsc.Set(col == trafficSortName)
	}
	if s.trafficScroll != nil {
		s.trafficScroll.ScrollTo(0, 0)
	}
}

func (s *insightsUIState) toggleConnsSort(col int) {
	if s.connsSortCol.Peek() == col {
		s.connsSortAsc.Set(!s.connsSortAsc.Peek())
	} else {
		s.connsSortCol.Set(col)
		s.connsSortAsc.Set(col == connsSortApp || col == connsSortTarget)
	}
	if s.connsScroll != nil {
		s.connsScroll.ScrollTo(0, 0)
	}
}

func (s *insightsUIState) pauseConns(snaps []telemetry.ActiveConnSnapshot, now time.Time) {
	s.connsFrozen = snaps
	s.connsFrozenAt = now
	s.connsPaused.Set(true)
	s.bumpRev()
}

func (s *insightsUIState) resumeConns() {
	s.connsFrozen = nil
	s.connsPaused.Set(false)
	s.bumpRev()
}

func (s *insightsUIState) removeFrozenConn(id uint64) {
	if s.connsPaused.Peek() && len(s.connsFrozen) > 0 {
		next := make([]telemetry.ActiveConnSnapshot, 0, len(s.connsFrozen))
		for _, snap := range s.connsFrozen {
			if snap.ID != id {
				next = append(next, snap)
			}
		}
		s.connsFrozen = next
	}
}

func (s *insightsUIState) clearFrozenConns() {
	if s.connsPaused.Peek() {
		s.connsFrozen = nil
	}
}

func (s *insightsUIState) clearConnsFilters() {
	s.connsSearch.Set("")
	s.connsNetFilter.Set(0)
}

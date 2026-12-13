package app

import "github.com/egoist/mygo/ui"

// routingUIState owns the reactive toolbar UI signals for the Routing page.
// Popovers close these signals directly without ui.Watch mirror boilerplate.
type routingUIState struct {
	search       *ui.Signal[string]
	strategyHelp *ui.Signal[bool]
	moreMenu     *ui.Signal[bool]
}

func newRoutingUIState() *routingUIState {
	return &routingUIState{
		search:       ui.NewSignal(""),
		strategyHelp: ui.NewSignal(false),
		moreMenu:     ui.NewSignal(false),
	}
}

func (s *routingUIState) closePopovers() {
	s.moreMenu.Set(false)
	s.strategyHelp.Set(false)
}

func (s *routingUIState) toggleStrategyHelp() {
	s.moreMenu.Set(false)
	s.strategyHelp.Set(!s.strategyHelp.Peek())
}

func (s *routingUIState) toggleMoreMenu() {
	s.strategyHelp.Set(false)
	s.moreMenu.Set(!s.moreMenu.Peek())
}

// detailDrawersState owns the reactive UI signals for the Rule Details and Node Details drawers.
type detailDrawersState struct {
	ruleID       *ui.Signal[string]
	nodeID       *ui.Signal[string]
	nodeHelpOpen *ui.Signal[bool]
	nodeJSONOpen *ui.Signal[bool]
}

func newDetailDrawersState() *detailDrawersState {
	return &detailDrawersState{
		ruleID:       ui.NewSignal(""),
		nodeID:       ui.NewSignal(""),
		nodeHelpOpen: ui.NewSignal(false),
		nodeJSONOpen: ui.NewSignal(false),
	}
}

func (s *detailDrawersState) setRuleID(id string) {
	s.ruleID.Set(id)
}

func (s *detailDrawersState) setNodeID(id string) {
	if id != s.nodeID.Peek() {
		s.nodeHelpOpen.Set(false)
		s.nodeJSONOpen.Set(false)
	}
	s.nodeID.Set(id)
}

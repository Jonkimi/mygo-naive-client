package app

import (
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"

	"naive-client/internal/routing"
)

type ruleEditorMeta struct {
	IsNew          bool
	IsFinal        bool
	ReturnToDrawer bool
	RuleID         string
}

type ruleEditorSeed struct {
	Meta            ruleEditorMeta
	Name            string
	Desc            string
	ActionIndex     int
	DirectWarp      bool
	Targets         []routing.TargetRef
	DispatchPolicy  string
	StrictIsolation bool
	Domains         string
	FullDomains     string
	CIDRs           string
	Keywords        string
	GeoSites        []string
	GeoIPs          []string
	Tab             int
}

// ruleEditorState owns all reactive signals for the Routing Rule Editor drawer.
// Signals are the single source of truth — there are no mirrored plain struct fields,
// manual OnChange mirror callbacks, or coarse revision counters.
type ruleEditorState struct {
	open         *ui.Signal[bool]
	meta         *ui.Signal[ruleEditorMeta]
	errText      *ui.Signal[string]
	tab          *ui.Signal[int]
	name         *ui.Signal[string]
	desc         *ui.Signal[string]
	actionIndex  *ui.Signal[int] // 0: Proxy, 1: Direct, 2: Block
	directWarp   *ui.Signal[bool]
	targets      *ui.Signal[[]routing.TargetRef]
	targetQuery  *ui.Signal[string]
	dispatchIdx  *ui.Signal[int] // 0: Smart, 1: Order
	strictIso    *ui.Signal[bool]
	domains      *ui.Signal[string]
	fullDomains  *ui.Signal[string]
	cidrs        *ui.Signal[string]
	keywords     *ui.Signal[string]
	geosites     *ui.Signal[[]string]
	geositeQuery *ui.Signal[string]
	geoips       *ui.Signal[[]string]
	geoipQuery   *ui.Signal[string]
	scroll       *ui.ScrollState
}

func newRuleEditorState() *ruleEditorState {
	return &ruleEditorState{
		open:         ui.NewSignal(false),
		meta:         ui.NewSignal(ruleEditorMeta{}),
		errText:      ui.NewSignal(""),
		tab:          ui.NewSignal(0),
		name:         ui.NewSignal(""),
		desc:         ui.NewSignal(""),
		actionIndex:  ui.NewSignal(0),
		directWarp:   ui.NewSignal(false),
		targets:      ui.NewSignalFunc([]routing.TargetRef(nil), slices.Equal),
		targetQuery:  ui.NewSignal(""),
		dispatchIdx:  ui.NewSignal(0),
		strictIso:    ui.NewSignal(true),
		domains:      ui.NewSignal(""),
		fullDomains:  ui.NewSignal(""),
		cidrs:        ui.NewSignal(""),
		keywords:     ui.NewSignal(""),
		geosites:     ui.NewSignalFunc([]string(nil), slices.Equal),
		geositeQuery: ui.NewSignal(""),
		geoips:       ui.NewSignalFunc([]string(nil), slices.Equal),
		geoipQuery:   ui.NewSignal(""),
		scroll:       ui.NewScrollState(),
	}
}

func (s *ruleEditorState) load(seed ruleEditorSeed) {
	s.meta.Set(seed.Meta)
	s.errText.Set("")
	s.tab.Set(seed.Tab)
	s.name.Set(seed.Name)
	s.desc.Set(seed.Desc)
	s.actionIndex.Set(seed.ActionIndex)
	s.directWarp.Set(seed.DirectWarp)
	s.targets.Set(slices.Clone(seed.Targets))
	s.targetQuery.Set("")
	s.setDispatchPolicy(seed.DispatchPolicy)
	s.strictIso.Set(seed.StrictIsolation)
	s.domains.Set(seed.Domains)
	s.fullDomains.Set(seed.FullDomains)
	s.cidrs.Set(seed.CIDRs)
	s.keywords.Set(seed.Keywords)
	s.geosites.Set(slices.Clone(seed.GeoSites))
	s.geositeQuery.Set("")
	s.geoips.Set(slices.Clone(seed.GeoIPs))
	s.geoipQuery.Set("")
	s.scroll = ui.NewScrollState()
	s.open.Set(true)
}

func (s *ruleEditorState) close() {
	m := s.meta.Peek()
	m.ReturnToDrawer = false
	s.meta.Set(m)
	s.errText.Set("")
	s.open.Set(false)
}

func (s *ruleEditorState) setReturnToDrawer(v bool) {
	m := s.meta.Peek()
	m.ReturnToDrawer = v
	s.meta.Set(m)
}

func (s *ruleEditorState) dispatchPolicy() string {
	if s.dispatchIdx.Peek() == 1 {
		return routing.DispatchOrder
	}
	return routing.DispatchSmart
}

func (s *ruleEditorState) setDispatchPolicy(pol string) {
	if pol == routing.DispatchOrder {
		s.dispatchIdx.Set(1)
	} else {
		s.dispatchIdx.Set(0)
	}
}

func targetListContains(targets []routing.TargetRef, kind routing.TargetKind, value string) bool {
	for _, t := range targets {
		if t.Kind != kind {
			continue
		}
		if kind == routing.TargetTag && strings.EqualFold(t.Value, value) {
			return true
		}
		if kind == routing.TargetNode && t.Value == value {
			return true
		}
	}
	return false
}

func (s *ruleEditorState) hasTargetRef(kind routing.TargetKind, value string) bool {
	return targetListContains(s.targets.Peek(), kind, value)
}

func (s *ruleEditorState) hasTargetRefTracked(kind routing.TargetKind, value string) bool {
	return targetListContains(s.targets.Get(), kind, value)
}

func (s *ruleEditorState) toggleTargetRef(kind routing.TargetKind, value string) {
	value = strings.TrimSpace(value)
	if kind == routing.TargetTag {
		value = strings.TrimSpace(strings.TrimPrefix(value, "#"))
	}
	if value == "" {
		return
	}
	cur := s.targets.Peek()
	for i, t := range cur {
		if t.Kind != kind {
			continue
		}
		match := (kind == routing.TargetNode && t.Value == value) || (kind == routing.TargetTag && strings.EqualFold(t.Value, value))
		if match {
			next := slices.Delete(slices.Clone(cur), i, i+1)
			s.targets.Set(next)
			return
		}
	}
	next := append(slices.Clone(cur), routing.TargetRef{Kind: kind, Value: value})
	s.targets.Set(next)
}

func (s *ruleEditorState) appendTarget(ref routing.TargetRef) {
	if targetListContains(s.targets.Peek(), ref.Kind, ref.Value) {
		return
	}
	next := append(slices.Clone(s.targets.Peek()), ref)
	s.targets.Set(next)
}

func (s *ruleEditorState) moveTargetRef(idx, delta int) {
	cur := s.targets.Peek()
	nextIdx := idx + delta
	if idx < 0 || idx >= len(cur) || nextIdx < 0 || nextIdx >= len(cur) {
		return
	}
	next := slices.Clone(cur)
	next[idx], next[nextIdx] = next[nextIdx], next[idx]
	s.targets.Set(next)
}

func (s *ruleEditorState) clearTargets() {
	s.targets.Set(nil)
	s.targetQuery.Set("")
}

package app

import "github.com/egoist/mygo/ui"

// importDialogState owns the reactive signals for the Import Node modal dialog.
// Signals are the single source of truth — there are no mirrored plain fields,
// OnChange mirror callbacks, or sync helpers.
type importDialogState struct {
	visible  *ui.Signal[bool]
	rawInput *ui.Signal[string]
	errText  *ui.Signal[string]
}

func newImportDialogState() *importDialogState {
	return &importDialogState{
		visible:  ui.NewSignal(false),
		rawInput: ui.NewSignal(""),
		errText:  ui.NewSignal(""),
	}
}

func (s *importDialogState) open(initialInput string) {
	s.errText.Set("")
	if initialInput != "" {
		s.rawInput.Set(initialInput)
	}
	s.visible.Set(true)
}

func (s *importDialogState) close() {
	s.errText.Set("")
	s.visible.Set(false)
}

func (s *importDialogState) resetAndClose() {
	s.errText.Set("")
	s.rawInput.Set("")
	s.visible.Set(false)
}

type deleteTarget struct {
	SvcID   string
	SvcName string
}

// deleteDialogState owns the reactive signals for the Delete Service confirmation modal.
// Holding a comparable deleteTarget value eliminates coarse revision counters.
type deleteDialogState struct {
	visible *ui.Signal[bool]
	target  *ui.Signal[deleteTarget]
}

func newDeleteDialogState() *deleteDialogState {
	return &deleteDialogState{
		visible: ui.NewSignal(false),
		target:  ui.NewSignal(deleteTarget{}),
	}
}

func (s *deleteDialogState) openFor(svcID, svcName string) {
	s.target.Set(deleteTarget{SvcID: svcID, SvcName: svcName})
	s.visible.Set(true)
}

func (s *deleteDialogState) close() {
	s.visible.Set(false)
}

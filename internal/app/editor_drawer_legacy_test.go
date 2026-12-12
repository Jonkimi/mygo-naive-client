//go:build mygo_v0_legacy

package app

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"naive-client/internal/config"
)

// Preserved from nodes_redesign_test.go until ui_editor.go migrates in Batch 4.
func TestNodeEditorDrawer_UnifiedSlideOverAndDetailsRoundTrip(t *testing.T) {
	svc := config.Service{
		ID:         "svc-edit-flow",
		Name:       "HK-Original",
		Protocol:   config.ProtoVLESS,
		Engine:     config.EngineSingBox,
		AutoStart:  false,
		Server:     "hk01.edge.net",
		ServerPort: 443,
		UUID:       "11111111-2222-3333-4444-555555555555",
		Security:   "tls",
	}

	a, tt, _ := newTestApp(t, []config.Service{svc})
	cat := a.catalog()

	if err := tt.Click(cat.NewNode()); err != nil {
		t.Fatalf("click NewNode CTA: %v", err)
	}
	tt.Advance(300 * time.Millisecond)
	if !a.editor.open || !a.editor.isNew || a.editor.returnToDrawer {
		t.Fatalf("unexpected create drawer state: open=%v isNew=%v returnToDrawer=%v", a.editor.open, a.editor.isNew, a.editor.returnToDrawer)
	}
	if !tt.HasText(cat.NewNodeTitle()) || !tt.HasText(cat.EditorSaveCreate()) {
		t.Fatalf("expected Create drawer title %q and CTA %q, got texts: %v", cat.NewNodeTitle(), cat.EditorSaveCreate(), tt.Texts())
	}
	if tt.HasText(cat.EditorBackToDetails()) {
		t.Fatalf("did not expect 'Back to Details' when creating new node from list")
	}
	saveRect, ok := tt.Find(cat.EditorSaveCreate())
	if !ok || saveRect.X < 440 || saveRect.X+saveRect.W > 900 {
		t.Fatalf("expected save CTA inside right-anchored 460px drawer [440, 900], got rect=%+v ok=%v", saveRect, ok)
	}

	a.state.Language = "en"
	a.applyLanguagePolicy()
	tt.Frame()
	enCat := a.catalog()
	previewTab, ok := tt.Find(enCat.EditorTabPreview())
	if !ok || previewTab.X < 440 || previewTab.X+previewTab.W > 900 {
		t.Fatalf("expected English preview tab inside [440, 900], got rect=%+v ok=%v", previewTab, ok)
	}
	a.state.Language = "zh-Hans"
	a.applyLanguagePolicy()
	tt.Frame()

	tt.Key(0, ui.KeyEscape)
	tt.Advance(300 * time.Millisecond)
	if a.editor.open {
		t.Fatalf("expected Esc to close editor drawer")
	}

	if err := tt.Click("HK-Original"); err != nil {
		t.Fatalf("click HK-Original card: %v", err)
	}
	tt.Advance(300 * time.Millisecond)
	if err := tt.Click(cat.NodeDrawerEdit()); err != nil {
		t.Fatalf("click Edit in details drawer: %v", err)
	}
	tt.Advance(300 * time.Millisecond)
	if !a.editor.open || !a.editor.returnToDrawer || a.activeNodeDrawerID != "" {
		t.Fatalf("expected transition from details to edit drawer with returnToDrawer=true, got editor.open=%v returnToDrawer=%v drawerID=%q",
			a.editor.open, a.editor.returnToDrawer, a.activeNodeDrawerID)
	}
	a.editor.name = "HK-TempUnsaved"
	if err := tt.Click(cat.EditorBackToDetails()); err != nil {
		t.Fatalf("click Back to Details: %v", err)
	}
	tt.Advance(300 * time.Millisecond)
	if a.editor.open || a.activeNodeDrawerID != svc.ID {
		t.Fatalf("expected Back to Details to close editor and restore details drawer %q, got open=%v drawerID=%q",
			svc.ID, a.editor.open, a.activeNodeDrawerID)
	}
	if a.state.Services[0].Name != "HK-Original" {
		t.Fatalf("expected Back to Details to leave saved service unchanged, got %q", a.state.Services[0].Name)
	}

	if err := tt.Click(cat.NodeDrawerEdit()); err != nil {
		t.Fatalf("reopen Edit from details drawer: %v", err)
	}
	tt.Advance(300 * time.Millisecond)
	if err := tt.Click(cat.EditorAutoStartDesc()); err != nil {
		t.Fatalf("toggle AutoStart switch in Group A card: %v", err)
	}
	tt.Frame()
	if !a.editor.autoStart {
		t.Fatalf("expected editor.autoStart=true after clicking AutoStart row in Group A")
	}
	a.editor.name = "HK-Updated"
	if err := tt.Click(cat.EditorSaveEdit()); err != nil {
		t.Fatalf("click Save Edit: %v", err)
	}
	tt.Advance(300 * time.Millisecond)
	if a.editor.open || a.activeNodeDrawerID != svc.ID {
		t.Fatalf("expected saving edit opened from details drawer to return to details drawer %q, got open=%v drawerID=%q",
			svc.ID, a.editor.open, a.activeNodeDrawerID)
	}
	if a.state.Services[0].Name != "HK-Updated" || !a.state.Services[0].AutoStart {
		t.Fatalf("expected saved service updated with Name='HK-Updated' AutoStart=true, got %+v", a.state.Services[0])
	}
	if !tt.HasText("HK-Updated") {
		t.Fatalf("expected updated node name visible immediately in returned details drawer")
	}

	if err := tt.Click(cat.NodeDrawerEdit()); err != nil {
		t.Fatalf("open Edit again from details drawer: %v", err)
	}
	tt.Advance(400 * time.Millisecond)
	if tt.FramePending() {
		t.Fatalf("expected settled editor drawer to be idle with FramePending=false")
	}
	if err := tt.Click(cat.Cancel()); err != nil {
		t.Fatalf("click Cancel in editor drawer: %v", err)
	}
	tt.Advance(400 * time.Millisecond)
	if a.editor.open || a.activeNodeDrawerID != "" {
		t.Fatalf("expected Cancel to close editor and not reopen details drawer, got open=%v drawerID=%q",
			a.editor.open, a.activeNodeDrawerID)
	}
	if tt.FramePending() {
		t.Fatalf("expected settled node list after closing editor drawer to have FramePending=false")
	}
}

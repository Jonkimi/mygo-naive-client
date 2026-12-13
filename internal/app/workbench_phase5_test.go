package app

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"naive-client/internal/boxengine"
	"naive-client/internal/config"
	"naive-client/internal/runner"
)

// Tests creating and editing multi-protocol services with execution engine toggles (SingBox vs Sidecar).
func TestEditor_MultiProtocolCreationAndEngineSwitch(t *testing.T) {
	a, tt, _ := newTestApp(t, nil)

	// 1. Open create dialog
	a.openCreateServiceDialog()
	tt.Frame()

	if !a.editor.open || !a.editor.isNew {
		t.Fatalf("expected editor dialog to be open and isNew=true")
	}

	// 2. Configure VLESS protocol with REALITY
	a.editor.name = "US-VLESS-Node"
	a.editor.tagsQuery = "us, fast"
	// Set protocol to VLESS (index 1 in editorProtocols)
	a.editor.protoIndex = 1
	a.editor.server = "vless.example.com"
	a.editor.serverPort = "443"
	a.editor.uuid = "12345678-1234-1234-1234-123456789abc"
	a.editor.securityIndex = 1 // REALITY
	a.editor.publicKey = "pbk-test-key-123"
	a.editor.shortID = "sid-test"
	a.editor.flowIndex = 0   // xtls-rprx-vision
	a.editor.engineIndex = 0 // SingBox default

	// 3. Verify preview tab generates sing-box outbound
	a.editor.tab = 2
	tt.Frame()
	svcPreview, err := a.buildServiceFromEditor()
	if err != nil {
		t.Fatalf("buildServiceFromEditor failed: %v", err)
	}
	if svcPreview.EffectiveProtocol() != config.ProtoVLESS || svcPreview.EffectiveEngine() != config.EngineSingBox {
		t.Fatalf("unexpected preview service: proto=%v, engine=%v", svcPreview.EffectiveProtocol(), svcPreview.EffectiveEngine())
	}

	// 4. Switch engine to Sidecar (Xray) and verify autoLoopback
	a.editor.tab = 0
	a.editor.engineIndex = 1 // Sidecar
	a.editor.autoLoopback = true

	// Verify preview tab generates Xray config
	a.editor.tab = 2
	tt.Frame()
	svcSidecar, err := a.buildServiceFromEditor()
	if err != nil {
		t.Fatalf("buildServiceFromEditor (sidecar) failed: %v", err)
	}
	if svcSidecar.EffectiveEngine() != config.EngineSidecar {
		t.Fatalf("expected EngineSidecar, got %v", svcSidecar.EffectiveEngine())
	}
	if len(svcSidecar.Listens) == 0 || svcSidecar.Listens[0] != "socks://127.0.0.1:0" {
		t.Fatalf("expected auto loopback listen socks://127.0.0.1:0, got %v", svcSidecar.Listens)
	}

	// 5. Save service and verify it is added to state
	a.saveEditorService()
	tt.Frame()

	if a.editor.open {
		t.Fatalf("expected editor dialog to close on save, errText=%q", a.editor.errText)
	}
	if len(a.state.Services) != 1 {
		t.Fatalf("expected 1 service in state, got %d", len(a.state.Services))
	}
	saved := a.state.Services[0]
	if saved.Name != "US-VLESS-Node" || saved.EffectiveProtocol() != config.ProtoVLESS || saved.EffectiveEngine() != config.EngineSidecar {
		t.Fatalf("saved service mismatch: %+v", saved)
	}
	if saved.PublicKey != "pbk-test-key-123" || saved.ShortID != "sid-test" {
		t.Fatalf("REALITY fields not preserved: %+v", saved)
	}
	if !slices.Equal(saved.Tags, []string{"us", "fast"}) {
		t.Fatalf("expected saved tags [us fast], got %v", saved.Tags)
	}

	// 6. Open edit dialog and switch back to SingBox
	a.openEditServiceDialog(saved)
	tt.Frame()

	if a.editor.isNew {
		t.Fatalf("expected isNew=false when editing existing service")
	}
	if !slices.Equal(a.editor.tags, []string{"us", "fast"}) || a.editor.tagsQuery != "" {
		t.Fatalf("expected populated tags [us fast] and empty query, got tags=%v query=%q", a.editor.tags, a.editor.tagsQuery)
	}
	if a.editor.protoIndex != 1 || a.editor.engineIndex != 1 {
		t.Fatalf("editor did not populate protoIndex or engineIndex correctly: proto=%d, engine=%d", a.editor.protoIndex, a.editor.engineIndex)
	}

	// Switch to SingBox and save
	a.editor.engineIndex = 0
	a.saveEditorService()
	tt.Frame()

	if a.state.Services[0].EffectiveEngine() != config.EngineSingBox {
		t.Fatalf("expected updated EngineSingBox, got %v", a.state.Services[0].EffectiveEngine())
	}
}

// Tests adding, suggesting, removing, and saving node tags via the chips tag input in the node editor.
func TestEditor_ChipsTagInput(t *testing.T) {
	existing := config.DefaultService("svc-hk", 1081)
	existing.Name = "HK-Edge"
	existing.Tags = []string{"HK", "Streaming"}
	a, tt, _ := newTestApp(t, []config.Service{existing})
	tt.Resize(1100, 860)

	// Open create node drawer and let drawer enter transition settle.
	a.openCreateServiceDialog()
	tt.Frame()
	tt.Advance(300 * time.Millisecond)

	// Suggestions should include both existing service tags and routing rule target tags.
	if !tt.HasText("+ HK") || !tt.HasText("+ AI") {
		t.Fatalf("expected '+ HK' and '+ AI' suggestion chips, got texts: %v", tt.Texts())
	}

	// Click quick-pick suggestion chip to add tag (should not bump coarse editorRev).
	revBefore := a.sig.editorRev.Peek()
	if err := tt.Click("+ AI"); err != nil {
		t.Fatalf("click '+ AI': %v", err)
	}
	tt.Frame()
	if !slices.Equal(a.editor.tags, []string{"AI"}) || !slices.Equal(a.sig.editorTags.Peek(), []string{"AI"}) {
		t.Fatalf("expected tags [AI] after clicking suggestion, got model=%v sig=%v", a.editor.tags, a.sig.editorTags.Peek())
	}
	if a.sig.editorRev.Peek() != revBefore {
		t.Fatalf("expected tag edit to update editorTags signal without bumping coarse editorRev")
	}
	if tt.HasText("+ AI") {
		t.Fatalf("expected '+ AI' suggestion to disappear once selected")
	}

	// Focus tag input and add tags via comma, Chinese comma, and Enter (with # prefix & duplicate ignored).
	if err := tt.Click(a.catalog().TagsLabel()); err != nil {
		t.Fatalf("click tags input: %v", err)
	}
	tt.Type("#fast,")
	tt.Frame()
	if !slices.Equal(a.editor.tags, []string{"AI", "fast"}) {
		t.Fatalf("expected tags [AI fast] after comma input, got %v", a.editor.tags)
	}

	tt.Type("ai，")
	tt.Frame()
	if !slices.Equal(a.editor.tags, []string{"AI", "fast"}) {
		t.Fatalf("expected case-insensitive duplicate 'ai' ignored, got %v", a.editor.tags)
	}

	tt.Type("gaming")
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if !slices.Equal(a.editor.tags, []string{"AI", "fast", "gaming"}) {
		t.Fatalf("expected tags [AI fast gaming] after Enter, got %v", a.editor.tags)
	}

	// Backspace on empty input removes the last chip.
	tt.Key(0, ui.KeyBackspace)
	tt.Frame()
	if !slices.Equal(a.editor.tags, []string{"AI", "fast"}) {
		t.Fatalf("expected Backspace on empty input to remove last tag, got %v", a.editor.tags)
	}

	// Clicking '×' removes the specific tag chip.
	if err := tt.Click("del-tag-fast"); err != nil {
		t.Fatalf("click 'del-tag-fast': %v", err)
	}
	tt.Frame()
	if !slices.Equal(a.editor.tags, []string{"AI"}) {
		t.Fatalf("expected tags [AI] after clicking delete button, got %v", a.editor.tags)
	}

	// Uncommitted text in the input should still be saved when submitting the form.
	if err := tt.Click(a.catalog().TagsLabel()); err != nil {
		t.Fatalf("refocus tags input: %v", err)
	}
	tt.Type("jp")
	tt.Frame()

	a.editor.name = "JP-Node"
	a.editor.proxyInput = "https://user:pass@jp.example.com:443"
	a.saveEditorService()
	tt.Frame()
	tt.Advance(300 * time.Millisecond)

	if a.editor.open {
		t.Fatalf("expected editor to close after save, err=%q", a.editor.errText)
	}
	var saved config.Service
	found := false
	for _, s := range a.state.Services {
		if s.Name == "JP-Node" {
			saved = s
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("expected saved service 'JP-Node' in state, got %+v", a.state.Services)
	}
	if !slices.Equal(saved.Tags, []string{"AI", "jp"}) {
		t.Fatalf("expected saved tags [AI jp], got %v", saved.Tags)
	}

	// Reopen in edit mode and confirm chips are rendered with empty query.
	a.openEditServiceDialog(saved)
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	if !slices.Equal(a.editor.tags, []string{"AI", "jp"}) || a.editor.tagsQuery != "" {
		t.Fatalf("expected edit mode tags [AI jp] and empty query, got tags=%v query=%q", a.editor.tags, a.editor.tagsQuery)
	}
	if _, ok := tt.Find("del-tag-jp"); !ok {
		t.Fatalf("expected delete chip button 'del-tag-jp' in edit mode")
	}

	assertGraphHealthy(t, tt)
}

// Tests mounting chipsTagInput as a standalone MyGo 1.0 component without *app, verifying click-to-focus, disabled state, and graph health.
func TestChipsTagInput_StandaloneComponent(t *testing.T) {
	tags := ui.NewSignalFunc([]string{"HK"}, slices.Equal)
	disabled := ui.NewSignal(false)
	known := ui.NewSignalFunc([]string{"HK", "AI", "Media"}, slices.Equal)

	tt := ui.NewTester(func() {
		ui.Column().Children(func() {
			chipsTagInput(chipsTagInputProps{
				Key:                 "standalone-tags",
				Label:               func() string { return "Tags" },
				Tags:                tags,
				Placeholder:         func() string { return "Add tag" },
				DisabledPlaceholder: func() string { return "Unavailable" },
				Disabled:            disabled.Get,
				Suggestions:         known.Get,
			})
		})
	}, 420, 260)
	tt.Frame()

	// Focus inline input by label and add tags via Enter, comma, and suggestion click.
	if err := tt.Click("Tags"); err != nil {
		t.Fatalf("click 'Tags': %v", err)
	}
	tt.Type("US")
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if !slices.Equal(tags.Peek(), []string{"HK", "US"}) {
		t.Fatalf("expected [HK US] after Enter, got %v", tags.Peek())
	}

	if err := tt.Click("+ AI"); err != nil {
		t.Fatalf("click '+ AI': %v", err)
	}
	tt.Frame()
	if !slices.Equal(tags.Peek(), []string{"HK", "US", "AI"}) {
		t.Fatalf("expected [HK US AI] after suggestion click, got %v", tags.Peek())
	}

	// Disabling hides delete buttons and suggestion chips.
	disabled.Set(true)
	tt.Frame()
	if _, ok := tt.Find("del-tag-HK"); ok {
		t.Fatalf("expected delete button hidden when disabled")
	}
	if tt.HasText("+ Media") {
		t.Fatalf("expected suggestions hidden when disabled")
	}

	assertGraphHealthy(t, tt)
}

// Tests clicking the sidebar Engine Status Pill to navigate to Settings.
func TestSidebar_EngineStatusPillAndNavigation(t *testing.T) {
	a, tt, _ := newTestApp(t, nil)

	// Ensure on Nodes tab initially
	a.setActiveTab(TabNodes)
	tt.Frame()

	// Click sidebar gateway status row
	if err := tt.Click(a.catalog().MasterGateway()); err != nil {
		t.Fatalf("click sidebar gateway row: %v", err)
	}
	tt.Frame()

	if a.activeTab != TabSettings {
		t.Fatalf("expected clicking gateway status row to navigate to TabSettings, got %v", a.activeTab)
	}
}

// Tests Settings Tri-Core manager displaying embedded Sing-Box, NaiveProxy, and Xray sidecar options.
func TestSettings_TriCoreManagerUI(t *testing.T) {
	a, tt, _ := newTestApp(t, nil)

	// Create mock xray binary in temp dir
	xrayBin := filepath.Join(a.userDataDir(), "bin", "mock-xray")
	_ = os.MkdirAll(filepath.Dir(xrayBin), 0o755)
	script := `#!/bin/sh
if [ "$1" = "version" ]; then
  echo "Xray 1.8.24 (Xray, Penetrates Everything.) Custom"
  exit 0
fi
exit 0
`
	if err := os.WriteFile(xrayBin, []byte(script), 0o755); err != nil {
		t.Fatalf("write mock xray: %v", err)
	}

	// Navigate to Settings -> Core Engines tab
	a.setActiveTab(TabSettings)
	a.setSettingsSubTab(2)
	tt.Frame()

	// Set custom Xray path
	a.state.CustomXrayBinaryPath = xrayBin
	a.saveState()
	a.syncXrayBinaryPathAndVersion()
	tt.Frame()

	if a.localXrayVersion != "v1.8.24" {
		t.Fatalf("expected localXrayVersion = v1.8.24, got %q", a.localXrayVersion)
	}

	// Verify sing-box, naive, and xray labels exist in settings
	cat := a.catalog()
	if _, ok := tt.Find(cat.CoreSingBoxStatus()); !ok {
		t.Fatalf("expected to find sing-box in-memory ready badge %q", cat.CoreSingBoxStatus())
	}
	if _, ok := tt.Find(cat.CoreNaiveTitle()); !ok {
		t.Fatalf("expected to find naive card title %q", cat.CoreNaiveTitle())
	}
	if _, ok := tt.Find(cat.CoreXrayTitle()); !ok {
		t.Fatalf("expected to find xray card title %q", cat.CoreXrayTitle())
	}
}

// Tests service card renders protocol and execution engine capsule tag.
func TestServiceCard_ProtocolAndEngineCapsule(t *testing.T) {
	vlessSvc := config.Service{
		ID:         "vless-01",
		Name:       "US-Vision",
		Protocol:   config.ProtoVLESS,
		Engine:     config.EngineSingBox,
		Server:     "us.node.com",
		ServerPort: 443,
		UUID:       "uuid-123",
	}
	naiveSvc := config.Service{
		ID:       "naive-01",
		Name:     "SG-Naive",
		Protocol: config.ProtoNaive,
		Engine:   config.EngineSidecar,
		Listens:  []string{"socks://127.0.0.1:0"},
		Proxies:  []string{"https://user:pass@sg.node.com"},
	}

	a, tt, _ := newTestApp(t, []config.Service{vlessSvc, naiveSvc})
	a.setActiveTab(TabNodes)
	tt.Frame()

	// Check clean metadata line without noisy pill soup or redundant loopback/in-process text
	if _, ok := tt.Find("VLESS · Sing-Box"); !ok {
		t.Fatalf("expected service card to show compact meta %q, got texts: %v", "VLESS · Sing-Box", tt.Texts())
	}
	if _, ok := tt.Find("Naive · Sidecar"); !ok {
		t.Fatalf("expected service card to show compact meta %q, got texts: %v", "Naive · Sidecar", tt.Texts())
	}
	if _, ok := tt.Find("sing-box (in-process)"); ok {
		t.Fatalf("did not expect redundant 'sing-box (in-process)' on redesigned list card")
	}
	if _, ok := tt.Find("Auto Loopback (:0)"); ok {
		t.Fatalf("did not expect stopped 'Auto Loopback (:0)' on redesigned list card")
	}

	// Clicking the card opens the Node Details Drawer where full engine badge & local listen details live
	if err := tt.Click("US-Vision"); err != nil {
		t.Fatalf("click US-Vision card: %v", err)
	}
	tt.Frame()
	if !tt.HasText("VLESS · SING-BOX") || !tt.HasText(a.catalog().NodeDrawerLocalListenInProcess()) {
		t.Fatalf("expected node drawer to show VLESS · SING-BOX and in-process listen detail")
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if err := tt.Click("SG-Naive"); err != nil {
		t.Fatalf("click SG-Naive card: %v", err)
	}
	tt.Frame()
	if !tt.HasText("NAIVE · SIDECAR") || !tt.HasText("Auto Loopback (:0)") {
		t.Fatalf("expected node drawer to show NAIVE · SIDECAR and Auto Loopback (:0)")
	}
}

// Regression: running :0 (auto-loopback) xray and naive sidecars previously omitted the
// dynamically allocated port from node cards and showed :0 / fallback 1080 in the details drawer.
func TestNodes_AutoLoopbackSidecarDisplaysAllocatedPort(t *testing.T) {
	xraySvc := config.Service{
		ID:         "xray-auto-01",
		Name:       "JP-VLESS-Sidecar",
		Protocol:   config.ProtoVLESS,
		Engine:     config.EngineSidecar,
		Server:     "jp.example.com",
		ServerPort: 443,
		UUID:       "12345678-1234-1234-1234-123456789abc",
		Listens:    []string{"socks://127.0.0.1:0"},
	}
	naiveSvc := config.Service{
		ID:       "naive-auto-01",
		Name:     "HK-Naive-Sidecar",
		Protocol: config.ProtoNaive,
		Engine:   config.EngineSidecar,
		Listens:  []string{"socks://127.0.0.1:0"},
		Proxies:  []string{"https://user:pass@hk.example.com:443"},
	}

	a, tt, _ := newTestApp(t, []config.Service{xraySvc, naiveSvc})
	xrayPort := freeLocalPort(t)
	naivePort := freeLocalPort(t)
	a.mgr.SetStatusForTest(xraySvc.ID, runner.Status{State: runner.StateRunning, PID: 2001, AllocatedPort: xrayPort})
	a.mgr.SetStatusForTest(naiveSvc.ID, runner.Status{State: runner.StateRunning, PID: 2002, AllocatedPort: naivePort})
	a.syncRuntimeSignals()

	a.setActiveTab(TabNodes)
	tt.Frame()

	wantXrayMeta := fmt.Sprintf("VLESS · Sidecar (:%d)", xrayPort)
	wantNaiveMeta := fmt.Sprintf("Naive · Sidecar (:%d)", naivePort)
	if !tt.HasText(wantXrayMeta) {
		t.Fatalf("expected xray card meta %q, got texts: %v", wantXrayMeta, tt.Texts())
	}
	if !tt.HasText(wantNaiveMeta) {
		t.Fatalf("expected naive card meta %q, got texts: %v", wantNaiveMeta, tt.Texts())
	}

	if err := tt.Click("JP-VLESS-Sidecar"); err != nil {
		t.Fatalf("click JP-VLESS-Sidecar: %v", err)
	}
	tt.Frame()
	wantXrayListen := fmt.Sprintf("socks://127.0.0.1:%d", xrayPort)
	if !tt.HasText(wantXrayListen) {
		t.Fatalf("expected xray drawer to show %q, got texts: %v", wantXrayListen, tt.Texts())
	}
	if tt.HasText("Auto Loopback (:0)") {
		t.Fatalf("did not expect Auto Loopback (:0) for running xray sidecar")
	}

	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if err := tt.Click("HK-Naive-Sidecar"); err != nil {
		t.Fatalf("click HK-Naive-Sidecar: %v", err)
	}
	tt.Frame()
	wantNaiveListen := fmt.Sprintf("socks://127.0.0.1:%d", naivePort)
	if !tt.HasText(wantNaiveListen) {
		t.Fatalf("expected naive drawer to show %q, got texts: %v", wantNaiveListen, tt.Texts())
	}
}

// Tests seamless language hot switching without app restart.
func TestSettings_LanguageHotSwitch(t *testing.T) {
	a, tt, _ := newTestApp(t, nil)

	// Switch to English on Core Engines tab
	a.setLanguage("en")
	a.setActiveTab(TabSettings)
	a.setSettingsSubTab(2)
	tt.Frame()

	if _, ok := tt.Find("Core Engines & Geodata Manager"); !ok {
		t.Fatalf("expected English title 'Core Engines & Geodata Manager' after switching to en")
	}

	// Switch to Simplified Chinese
	a.setLanguage("zh-Hans")
	tt.Frame()

	if _, ok := tt.Find("核心引擎与规则库管理"); !ok {
		t.Fatalf("expected Chinese title '核心引擎与规则库管理' after switching to zh-Hans")
	}
}

// Tests opening and closing the slide-out log drawer.
func TestLogDrawer_OpenClose(t *testing.T) {
	svc := config.Service{
		ID:       "log-svc-01",
		Name:     "HK-Node",
		Protocol: config.ProtoNaive,
		Engine:   config.EngineSidecar,
	}
	a, tt, _ := newTestApp(t, []config.Service{svc})
	a.setActiveTab(TabNodes)
	tt.Frame()

	// Open log drawer for HK-Node
	a.setActiveLogDrawerID("log-svc-01")
	tt.Frame()
	tt.Advance(300 * time.Millisecond)

	if a.activeLogDrawerID != "log-svc-01" {
		t.Fatalf("expected activeLogDrawerID to be log-svc-01")
	}

	// Verify log drawer title is present
	cat := a.catalog()
	if !tt.HasText(cat.LogDrawerTitle()) {
		t.Fatalf("expected log drawer title %q to be visible", cat.LogDrawerTitle())
	}

	// Press Esc to close log drawer
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	tt.Advance(300 * time.Millisecond)

	if a.activeLogDrawerID != "" {
		t.Fatalf("expected log drawer to close after Esc, got activeLogDrawerID=%q", a.activeLogDrawerID)
	}
}

// Tests that built-in and in-process sing-box nodes retain "sing-box (in-process)" across app restart,
// and are never overwritten with "socks://127.0.0.1:1080".
func TestInProcessNodes_PersistListenSummaryAcrossRestart(t *testing.T) {
	inprocessNode := config.Service{
		ID:         "vless-inprocess-test",
		Name:       "Test VLESS Node",
		Protocol:   config.ProtoVLESS,
		Engine:     config.EngineSingBox,
		Server:     "vless.example.com",
		ServerPort: 443,
		UUID:       "11111111-2222-3333-4444-555555555555",
	}

	a, tt, _ := newTestApp(t, []config.Service{inprocessNode})
	a.setCnDirectWarpEnabled(true)
	tt.Frame()

	// 1. Initially, should show compact "VLESS · Sing-Box" and NOT "socks://127.0.0.1:1080"
	if _, ok := tt.Find("VLESS · Sing-Box"); !ok {
		t.Fatalf("expected 'VLESS · Sing-Box' on initial render, got texts: %v", tt.Texts())
	}
	if _, ok := tt.Find("socks://127.0.0.1:1080"); ok {
		t.Fatalf("did not expect 'socks://127.0.0.1:1080' on initial render")
	}

	// 2. Simulate app restart by saving and reloading state
	a.saveState()
	a.loadState()
	tt.Frame()

	// 3. Verify that after loadState, in-process node retains empty listens and shows in-process summary in drawer
	if _, ok := tt.Find("VLESS · Sing-Box"); !ok {
		t.Fatalf("expected 'VLESS · Sing-Box' after restart/loadState")
	}
	if _, ok := tt.Find("socks://127.0.0.1:1080"); ok {
		t.Fatalf("expected no 'socks://127.0.0.1:1080' for in-process node after restart/loadState")
	}
	a.setActiveNodeDrawerID(inprocessNode.ID)
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	if !tt.HasText(a.catalog().NodeDrawerLocalListenInProcess()) {
		t.Fatalf("expected %q in drawer after restart/loadState", a.catalog().NodeDrawerLocalListenInProcess())
	}
}

func TestEditor_VMessSecurityNetworkAndProtocolSwitch(t *testing.T) {
	a, tt, _ := newTestApp(t, nil)

	// 1. Create dialog -> select VMess via UI dropdown (verifies Select binds persistent protoName)
	a.openCreateServiceDialog()
	tt.Frame()
	tt.Advance(300 * time.Millisecond)

	if err := tt.Click("NaiveProxy"); err != nil {
		t.Fatalf("click protocol dropdown: %v", err)
	}
	tt.Frame()
	if err := tt.Click("VMess"); err != nil {
		t.Fatalf("select VMess in dropdown: %v", err)
	}
	tt.Frame()

	if editorProtocols[a.editor.protoIndex] != config.ProtoVMess {
		t.Fatalf("expected protoIndex to switch to VMess via UI click, got %v", editorProtocols[a.editor.protoIndex])
	}
	if a.editor.vmessSecIndex != 0 || a.editor.fingerprint != "chrome" {
		t.Fatalf("expected VMess default TLS with chrome fingerprint, got sec=%d fp=%q", a.editor.vmessSecIndex, a.editor.fingerprint)
	}

	// Verify toggling engine segmented control works directly on persistent state
	if err := tt.Click(a.catalog().EngineSidecarXray()); err != nil {
		t.Fatalf("click Xray engine segment: %v", err)
	}
	tt.Frame()
	if a.editor.engineIndex != 1 {
		t.Fatalf("expected engineIndex=1 after clicking Xray sidecar, got %d", a.editor.engineIndex)
	}
	if err := tt.Click(a.catalog().EngineSingBox()); err != nil {
		t.Fatalf("click SingBox engine segment: %v", err)
	}
	tt.Frame()
	if a.editor.engineIndex != 0 {
		t.Fatalf("expected engineIndex=0 after clicking Sing-Box, got %d", a.editor.engineIndex)
	}

	// Scroll down inside the editor form so transport controls are visible in the viewport
	a.editor.scroll.ScrollTo(0, 180)
	tt.Frame()

	// Switch transport to ws, fill fields, and save via UI button
	if err := tt.Click("ws"); err != nil {
		t.Fatalf("click ws segment: %v", err)
	}
	tt.Frame()
	a.editor.name = "VMess-WSS"
	a.editor.server = "104.16.1.1"
	a.editor.uuid = "23ad6b10-8d1a-40f7-8ad0-e3e35ff382a3"
	a.editor.path = "/vmess"
	a.editor.host = "cdn.example.com"
	a.syncEditorSignals()
	tt.Frame()

	if err := tt.Click(a.catalog().EditorSaveCreate()); err != nil {
		t.Fatalf("click save button: %v", err)
	}
	tt.Frame()
	tt.Advance(300 * time.Millisecond)

	if len(a.state.Services) != 1 {
		t.Fatalf("expected 1 saved service, got %d (err=%q)", len(a.state.Services), a.editor.errText)
	}
	saved := a.state.Services[0]
	if saved.EffectiveProtocol() != config.ProtoVMess || saved.Security != "tls" || saved.Network != "ws" || saved.Host != "cdn.example.com" {
		t.Fatalf("unexpected saved VMess service: %+v", saved)
	}

	// 2. Editing an existing Security="none" VMess node must not populate fingerprint="chrome"
	plainVMess := config.Service{
		ID:         "vmess-plain",
		Name:       "VMess-Plain",
		Protocol:   config.ProtoVMess,
		Server:     "plain.example.com",
		ServerPort: 80,
		UUID:       "23ad6b10-8d1a-40f7-8ad0-e3e35ff382a3",
		Security:   "none",
		Network:    "grpc",
		Path:       "LegacySvc",
	}
	a.openEditServiceDialog(plainVMess)
	tt.Frame()
	tt.Advance(300 * time.Millisecond)

	if a.editor.vmessSecIndex != 1 {
		t.Fatalf("expected vmessSecIndex=1 for Security=none, got %d", a.editor.vmessSecIndex)
	}
	if a.editor.fingerprint != "" {
		t.Fatalf("expected empty fingerprint for plain VMess, got %q", a.editor.fingerprint)
	}
	if a.editor.serviceName != "LegacySvc" {
		t.Fatalf("expected legacy grpc Path to populate serviceName, got %q", a.editor.serviceName)
	}
	// Toggling security from None -> TLS via UI must restore default chrome fingerprint
	if err := tt.Click("TLS"); err != nil {
		t.Fatalf("click TLS segment on plain VMess: %v", err)
	}
	tt.Frame()
	if a.editor.vmessSecIndex != 0 || a.editor.fingerprint != "chrome" {
		t.Fatalf("expected TLS switch to populate chrome fingerprint, got sec=%d fp=%q", a.editor.vmessSecIndex, a.editor.fingerprint)
	}
	if err := tt.Click("None"); err != nil {
		t.Fatalf("click None segment on VMess: %v", err)
	}
	tt.Frame()
	a.editor.serviceName = "UpdatedSvc"
	builtLegacy, err := a.buildServiceFromEditor()
	if err != nil {
		t.Fatalf("buildServiceFromEditor failed: %v", err)
	}
	if builtLegacy.Path != "" || builtLegacy.ServiceName != "UpdatedSvc" || builtLegacy.Fingerprint != "" {
		t.Fatalf("expected gRPC save to clear stale Path/Fingerprint and keep ServiceName, got Path=%q ServiceName=%q Fingerprint=%q", builtLegacy.Path, builtLegacy.ServiceName, builtLegacy.Fingerprint)
	}

	// 3. Regression: switching from VLESS (xhttp, networkIndex=3) to VMess must reset networkIndex to tcp (0),
	// not let UI Segmented clamp it to grpc (2).
	vlessXHTTP := config.Service{
		ID:       "vless-xhttp",
		Name:     "VLESS-XHTTP",
		Protocol: config.ProtoVLESS,
		Server:   "xhttp.example.com",
		UUID:     "23ad6b10-8d1a-40f7-8ad0-e3e35ff382a3",
		Network:  "xhttp",
	}
	a.openEditServiceDialog(vlessXHTTP)
	tt.Frame()
	if err := tt.Click("VLESS"); err != nil {
		t.Fatalf("open protocol dropdown: %v", err)
	}
	tt.Frame()
	if err := tt.Click("VMess"); err != nil {
		t.Fatalf("select VMess from VLESS xhttp: %v", err)
	}
	tt.Frame()
	if a.editor.networkIndex != 0 {
		t.Fatalf("expected networkIndex reset to 0 (tcp) when switching VLESS xhttp -> VMess, got %d", a.editor.networkIndex)
	}

	// 4. Regression: switching from Shadowsocks to VMess must clear SS method (even if shared cipher name)
	ssNode := config.Service{
		ID:       "ss-node",
		Name:     "SS-Node",
		Protocol: config.ProtoShadowsocks,
		Server:   "ss.example.com",
		Password: "secret",
		Method:   "aes-128-gcm",
	}
	a.openEditServiceDialog(ssNode)
	tt.Frame()
	if err := tt.Click("Shadowsocks"); err != nil {
		t.Fatalf("open protocol dropdown on SS: %v", err)
	}
	tt.Frame()
	if err := tt.Click("VMess"); err != nil {
		t.Fatalf("select VMess from SS: %v", err)
	}
	tt.Frame()
	if a.editor.method != "" {
		t.Fatalf("expected SS method to be cleared when switching to VMess, got %q", a.editor.method)
	}
}

func TestEditor_ALPNComboboxCandidates(t *testing.T) {
	a, tt, _ := newTestApp(t, nil)
	cat := a.catalog()

	vmessSvc := config.Service{
		ID:         "vmess-alpn-ui",
		Name:       "VMess-ALPN",
		Protocol:   config.ProtoVMess,
		Server:     "ws.example.com",
		ServerPort: 443,
		UUID:       "23ad6b10-8d1a-40f7-8ad0-e3e35ff382a3",
		Security:   "tls",
		ALPN:       []string{"h2"},
		Network:    "ws",
		Path:       "/ws",
	}
	a.state.Services = []config.Service{vmessSvc}
	a.openEditServiceDialog(vmessSvc)
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	a.editor.scroll.ScrollTo(0, 160)
	tt.Frame()

	// 1. Clicking the dropdown toggle opens preset ALPN candidates even before input focus.
	if err := tt.Click(cat.AlpnDropdownLabel()); err != nil {
		t.Fatalf("click ALPN dropdown toggle: %v", err)
	}
	tt.Frame()
	if !tt.HasText("http/1.1") || !tt.HasText("h2, http/1.1") || !tt.HasText(cat.AlpnAutoOption()) {
		t.Fatalf("expected ALPN candidates in popup, got texts: %q", tt.Texts())
	}

	// 2. Picking a candidate updates alpnInput and closes the popup.
	if err := tt.Click("http/1.1"); err != nil {
		t.Fatalf("click http/1.1 candidate: %v", err)
	}
	tt.Frame()
	if a.editor.alpnInput != "http/1.1" {
		t.Fatalf("expected alpnInput='http/1.1', got %q", a.editor.alpnInput)
	}
	if tt.HasText("h2, http/1.1") {
		t.Fatalf("expected ALPN popup to close after selection, still visible: %q", tt.Texts())
	}

	// 3. Reopening via toggle button and choosing Default (Auto) clears ALPN.
	if err := tt.Click(cat.AlpnDropdownLabel()); err != nil {
		t.Fatalf("reopen ALPN dropdown: %v", err)
	}
	tt.Frame()
	if err := tt.Click(cat.AlpnAutoOption()); err != nil {
		t.Fatalf("click auto option: %v", err)
	}
	tt.Frame()
	if a.editor.alpnInput != "" {
		t.Fatalf("expected alpnInput cleared by auto option, got %q", a.editor.alpnInput)
	}

	// 4. Blur, then click the input field itself -> opens candidates; typing filters them and preserves custom text on blur.
	tt.Key(0, ui.KeyTab)
	tt.Frame()
	toggleRect, ok := tt.Find(cat.AlpnDropdownLabel())
	if !ok {
		t.Fatalf("could not find ALPN dropdown toggle")
	}
	tt.ClickAt(ui.Point{X: toggleRect.X - 40, Y: toggleRect.Y + toggleRect.H/2})
	tt.Frame()
	if !tt.HasText("h3") {
		t.Fatalf("expected clicking input to show all ALPN candidates, got: %q", tt.Texts())
	}
	tt.Type("h2")
	tt.Frame()
	texts := tt.Texts()
	if !slices.Contains(texts, "h2") || !slices.Contains(texts, "h2, http/1.1") || !slices.Contains(texts, "h3, h2, http/1.1") {
		t.Fatalf("expected filtered h2 candidates while typing 'h2', got: %q", texts)
	}
	if slices.Contains(texts, "h3") || slices.Contains(texts, "http/1.1") {
		t.Fatalf("expected non-matching 'h3'/'http/1.1' candidates filtered out, got: %q", texts)
	}
	tt.Type(", custom/1")
	tt.Key(0, ui.KeyEscape)
	tt.Key(0, ui.KeyTab)
	tt.Frame()
	if a.editor.alpnInput != "h2, custom/1" {
		t.Fatalf("expected custom ALPN input preserved on blur, got %q", a.editor.alpnInput)
	}

	built, err := a.buildServiceFromEditor()
	if err != nil {
		t.Fatalf("buildServiceFromEditor failed: %v", err)
	}
	if len(built.ALPN) != 2 || built.ALPN[0] != "h2" || built.ALPN[1] != "custom/1" {
		t.Fatalf("expected saved ALPN [h2 custom/1], got %#v", built.ALPN)
	}
}

func TestEditor_VMessCipherSelectionAndSave(t *testing.T) {
	a, tt, _ := newTestApp(t, nil)
	cat := a.catalog()

	vmessSvc := config.Service{
		ID:         "vmess-cipher-ui",
		Name:       "VMess-Cipher",
		Protocol:   config.ProtoVMess,
		Engine:     config.EngineSingBox,
		Server:     "v.example.com",
		ServerPort: 443,
		UUID:       "23ad6b10-8d1a-40f7-8ad0-e3e35ff382a3",
		Security:   "tls",
		Network:    "ws",
		Path:       "/ws",
	}
	a.state.Services = []config.Service{vmessSvc}

	// 1. Opening VMess node with empty Method shows "auto"
	a.openEditServiceDialog(vmessSvc)
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	if a.editor.vmessMethod != "auto" {
		t.Fatalf("expected default vmessMethod='auto', got %q", a.editor.vmessMethod)
	}

	// 2. Selecting "aes-128-gcm" from the UI dropdown updates vmessMethod and persists on save
	if err := tt.Click("auto"); err != nil {
		t.Fatalf("open VMess cipher dropdown: %v", err)
	}
	tt.Frame()
	if err := tt.Click("aes-128-gcm"); err != nil {
		t.Fatalf("select aes-128-gcm cipher: %v", err)
	}
	tt.Frame()
	if a.editor.vmessMethod != "aes-128-gcm" {
		t.Fatalf("expected vmessMethod='aes-128-gcm', got %q", a.editor.vmessMethod)
	}

	if err := tt.Click(cat.EditorSaveEdit()); err != nil {
		t.Fatalf("save edited VMess node: %v", err)
	}
	tt.Frame()
	tt.Advance(300 * time.Millisecond)

	saved := a.state.Services[0]
	if saved.Method != "aes-128-gcm" {
		t.Fatalf("expected saved.Method='aes-128-gcm', got %q", saved.Method)
	}
	ob := boxengine.BuildNativeOutbound(saved)
	if ob["security"] != "aes-128-gcm" {
		t.Fatalf("expected sing-box outbound security='aes-128-gcm', got %v", ob["security"])
	}

	// 3. Re-opening saved node preserves the selected cipher in UI state
	a.openEditServiceDialog(saved)
	tt.Frame()
	if a.editor.vmessMethod != "aes-128-gcm" {
		t.Fatalf("expected reopened vmessMethod='aes-128-gcm', got %q", a.editor.vmessMethod)
	}

	// 4. Regression: editing sing-box outbound fields (Method/Host/Path/SNI/ServerPort) must change
	// gatewayConfigSignature() so syncRouter() restarts the embedded sing-box gateway, while renaming
	// the node must keep the signature stable.
	sigBase := a.gatewayConfigSignature()
	a.state.Services[0].Name = "VMess-Renamed"
	if a.gatewayConfigSignature() != sigBase {
		t.Fatalf("expected renaming node not to change gatewayConfigSignature")
	}
	a.state.Services[0].Method = "chacha20-poly1305"
	if a.gatewayConfigSignature() == sigBase {
		t.Fatalf("expected changing VMess Method to change gatewayConfigSignature")
	}
	sigAfterMethod := a.gatewayConfigSignature()
	a.state.Services[0].Host = "cdn2.example.com"
	if a.gatewayConfigSignature() == sigAfterMethod {
		t.Fatalf("expected changing WS Host to change gatewayConfigSignature")
	}
}

func TestEditor_FingerprintComboboxCandidates(t *testing.T) {
	a, tt, _ := newTestApp(t, nil)
	cat := a.catalog()

	vmessSvc := config.Service{
		ID:          "vmess-fp-ui",
		Name:        "VMess-FP",
		Protocol:    config.ProtoVMess,
		Server:      "ws.example.com",
		ServerPort:  443,
		UUID:        "23ad6b10-8d1a-40f7-8ad0-e3e35ff382a3",
		Security:    "tls",
		Fingerprint: "chrome",
		Network:     "ws",
		Path:        "/ws",
	}
	a.state.Services = []config.Service{vmessSvc}
	a.openEditServiceDialog(vmessSvc)
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	a.editor.scroll.ScrollTo(0, 140)
	tt.Frame()

	// 1. Clicking the dropdown toggle opens preset uTLS fingerprint candidates.
	if err := tt.Click(cat.FingerprintDropdownLabel()); err != nil {
		t.Fatalf("click fingerprint dropdown toggle: %v", err)
	}
	tt.Frame()
	if !tt.HasText("firefox") || !tt.HasText("safari") || !tt.HasText("randomized") {
		t.Fatalf("expected uTLS fingerprint candidates in popup, got texts: %q", tt.Texts())
	}

	// 2. Picking a candidate updates fingerprint and closes the popup.
	if err := tt.Click("firefox"); err != nil {
		t.Fatalf("click firefox candidate: %v", err)
	}
	tt.Frame()
	if a.editor.fingerprint != "firefox" {
		t.Fatalf("expected fingerprint='firefox', got %q", a.editor.fingerprint)
	}
	if tt.HasText("safari") {
		t.Fatalf("expected fingerprint popup to close after selection, still visible: %q", tt.Texts())
	}

	if err := tt.Click(cat.EditorSaveEdit()); err != nil {
		t.Fatalf("save selected fingerprint: %v", err)
	}
	tt.Frame()
	if a.state.Services[0].Fingerprint != "firefox" {
		t.Fatalf("expected saved Fingerprint='firefox', got %q", a.state.Services[0].Fingerprint)
	}

	a.openEditServiceDialog(a.state.Services[0])
	tt.Frame()
	if a.editor.fingerprint != "firefox" {
		t.Fatalf("expected reopened Fingerprint='firefox', got %q", a.editor.fingerprint)
	}
}

func TestEditor_Hysteria2BandwidthUpDownMbps(t *testing.T) {
	a, tt, _ := newTestApp(t, nil)
	cat := a.catalog()

	hy2Svc := config.Service{
		ID:                   "hy2-bw-ui",
		Name:                 "Hy2-BW",
		Protocol:             config.ProtoHysteria2,
		Engine:               config.EngineSingBox,
		Server:               "hy2.example.com",
		ServerPort:           443,
		Password:             "secret-pass",
		SNI:                  "hy2.example.com",
		CongestionController: "bbr",
	}
	a.state.Services = []config.Service{hy2Svc}
	a.openEditServiceDialog(hy2Svc)
	tt.Frame()
	tt.Advance(300 * time.Millisecond)

	// Scroll down if needed so both up_mbps and down_mbps inputs are visible in the drawer viewport.
	a.editor.scroll.ScrollTo(0, 200)
	tt.Frame()

	downRect, ok := tt.Find(cat.DownMbpsLabel())
	if !ok {
		t.Fatalf("expected DownMbps label %q in Hysteria2 editor, got texts: %v", cat.DownMbpsLabel(), tt.Texts())
	}
	upRect, ok := tt.Find(cat.UpMbpsLabel())
	if !ok {
		t.Fatalf("expected UpMbps label %q in Hysteria2 editor, got texts: %v", cat.UpMbpsLabel(), tt.Texts())
	}
	if downRect.X >= upRect.X {
		t.Fatalf("expected DownMbps (%v) to appear to the left of UpMbps (%v)", downRect, upRect)
	}
	tt.ClickAt(ui.Point{X: downRect.X + 10, Y: downRect.Y + downRect.H + 10})
	tt.Frame()
	tt.Type("200")
	tt.Frame()

	tt.ClickAt(ui.Point{X: upRect.X + 10, Y: upRect.Y + upRect.H + 10})
	tt.Frame()
	tt.Type("50")
	tt.Frame()

	if a.editor.upMbps != "50" || a.editor.downMbps != "200" {
		t.Fatalf("expected editor upMbps='50' downMbps='200', got upMbps=%q downMbps=%q", a.editor.upMbps, a.editor.downMbps)
	}

	// Switch to Preview tab and verify Sing-Box JSON includes up_mbps and down_mbps.
	if err := tt.Click(cat.EditorTabPreview()); err != nil {
		t.Fatalf("click Preview tab: %v", err)
	}
	tt.Frame()
	if !tt.HasText(`"up_mbps": 50`) || !tt.HasText(`"down_mbps": 200`) {
		t.Fatalf("expected up_mbps/down_mbps in Sing-Box JSON preview, got texts: %v", tt.Texts())
	}

	// Switch back to Basic tab and test invalid bandwidth rejects save.
	if err := tt.Click(cat.EditorTabBasic()); err != nil {
		t.Fatalf("click Basic tab: %v", err)
	}
	tt.Frame()
	a.editor.upMbps = "abc"
	a.syncEditorSignals()
	if err := tt.Click(cat.EditorSaveEdit()); err != nil {
		t.Fatalf("click Save Edit with invalid up_mbps: %v", err)
	}
	tt.Frame()
	if !a.editor.open || a.editor.errText == "" {
		t.Fatalf("expected invalid up_mbps to keep editor open with error banner")
	}
	if a.state.Services[0].UpMbps != 0 {
		t.Fatalf("expected failed validation not to mutate saved UpMbps, got %d", a.state.Services[0].UpMbps)
	}

	// Fix up_mbps and save cleanly.
	a.editor.upMbps = "50"
	a.syncEditorSignals()
	sigBefore := a.gatewayConfigSignature()
	if err := tt.Click(cat.EditorSaveEdit()); err != nil {
		t.Fatalf("click Save Edit: %v", err)
	}
	tt.Frame()
	if a.editor.open {
		t.Fatalf("expected valid edit to close editor, errText=%q", a.editor.errText)
	}
	saved := a.state.Services[0]
	if saved.UpMbps != 50 || saved.DownMbps != 200 {
		t.Fatalf("expected saved UpMbps=50 DownMbps=200, got UpMbps=%d DownMbps=%d", saved.UpMbps, saved.DownMbps)
	}
	if a.gatewayConfigSignature() == sigBefore {
		t.Fatalf("expected changing up_mbps/down_mbps to change gatewayConfigSignature")
	}

	// Re-open saved node and verify values populate back into editor fields.
	a.openEditServiceDialog(saved)
	tt.Frame()
	if a.editor.upMbps != "50" || a.editor.downMbps != "200" {
		t.Fatalf("expected reopened editor upMbps='50' downMbps='200', got upMbps=%q downMbps=%q", a.editor.upMbps, a.editor.downMbps)
	}
}

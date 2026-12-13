package app

import (
	"math"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"naive-client/internal/config"
	"naive-client/internal/routing"
	"naive-client/locales"
)

func newPilotTestApp(t *testing.T, services []config.Service) (*app, *ui.Tester) {
	t.Helper()
	dir := t.TempDir()
	a := newApp(dir)
	a.headless = true
	a.setUIQueueEnabled(true)
	a.state.Language = locales.LangZhHans
	a.state.Appearance = appearanceLight
	a.state.Services = services
	a.state.RoutingRules = routing.DefaultPresets()
	a.state.RoutingFinal = routing.RouteAction{Type: routing.ActionProxyPool}
	a.syncRoutingSignals()
	a.syncRuntimeSignals()

	tt := ui.NewTester(a.view, 1120, 760)
	t.Cleanup(func() {
		tt.Close()
		a.closeSysproxyWorker()
	})
	bindTesterLocale(t, a, tt)
	tt.Frame()
	return a, tt
}

func assertPilotIdle(t *testing.T, tt *ui.Tester) {
	t.Helper()
	if tt.Animating() || tt.FrameRequested() {
		t.Errorf("expected idle frame budget, got animating=%v frameRequested=%v", tt.Animating(), tt.FrameRequested())
	}
}

func pilotSRGBLinear(v uint8) float64 {
	c := float64(v) / 255.0
	if c <= 0.03928 {
		return c / 12.92
	}
	return math.Pow((c+0.055)/1.055, 2.4)
}

func pilotLuminance(col s.Color) float64 {
	return 0.2126*pilotSRGBLinear(col.R) +
		0.7152*pilotSRGBLinear(col.G) +
		0.0722*pilotSRGBLinear(col.B)
}

func pilotBlendOpaque(fg, bg s.Color) s.Color {
	if fg.A >= 255 {
		return fg
	}
	a := float64(fg.A) / 255.0
	return s.RGB(
		uint8(math.Round(float64(fg.R)*a+float64(bg.R)*(1-a))),
		uint8(math.Round(float64(fg.G)*a+float64(bg.G)*(1-a))),
		uint8(math.Round(float64(fg.B)*a+float64(bg.B)*(1-a))),
	)
}

func pilotContrastRatio(fg, bg s.Color) float64 {
	l1 := pilotLuminance(pilotBlendOpaque(fg, bg))
	l2 := pilotLuminance(bg)
	if l1 < l2 {
		l1, l2 = l2, l1
	}
	return (l1 + 0.05) / (l2 + 0.05)
}

// Verifies adaptive s.LightDark tokens resolve identically to lightPalette/darkPalette and satisfy WCAG AA contrast.
func TestPilot_PaletteLightDarkAndWCAGContrast(t *testing.T) {
	if got := appLightTheme.Resolve(pal.surface); got != lightPalette.surface {
		t.Fatalf("light surface resolve mismatch: got %+v want %+v", got, lightPalette.surface)
	}
	if got := appDarkTheme.Resolve(pal.surface); got != darkPalette.surface {
		t.Fatalf("dark surface resolve mismatch: got %+v want %+v", got, darkPalette.surface)
	}
	if got := appLightTheme.Resolve(pal.cardBorder()); got != lightPalette.cardBorderCol {
		t.Fatalf("light cardBorder resolve mismatch: got %+v want %+v", got, lightPalette.cardBorderCol)
	}
	if got := appDarkTheme.Resolve(pal.cardBorder()); got != darkPalette.cardBorderCol {
		t.Fatalf("dark cardBorder resolve mismatch: got %+v want %+v", got, darkPalette.cardBorderCol)
	}

	white := s.RGB(255, 255, 255)
	for _, tc := range []struct {
		name string
		p    palette
	}{
		{"light", lightPalette},
		{"dark", darkPalette},
	} {
		p := tc.p
		pairs := []struct {
			label string
			fg    s.Color
			bg    s.Color
		}{
			{"text on card", p.text, p.card},
			{"text on surface", p.text, p.surface},
			{"textMuted on card", p.textMuted, p.card},
			{"textDim on card", p.textDim, p.card},
			{"white on accent", white, p.accent},
			{"white on redFill", white, p.redFill},
			{"accentText on accentBg(card)", p.accentText, pilotBlendOpaque(p.accentBg, p.card)},
			{"greenText on greenBg(card)", p.greenText, pilotBlendOpaque(p.greenBg, p.card)},
			{"amberText on amberBg(card)", p.amberText, pilotBlendOpaque(p.amberBg, p.card)},
			{"redText on redBg(card)", p.redText, pilotBlendOpaque(p.redBg, p.card)},
		}
		for _, pair := range pairs {
			if ratio := pilotContrastRatio(pair.fg, pair.bg); ratio < 4.5 {
				t.Errorf("%s palette %q contrast %.2f:1 is below WCAG AA 4.5:1", tc.name, pair.label, ratio)
			}
		}
	}
}

// Verifies theme Watch switches between system, light, and dark modes without recreating view nodes or leaving idle frames.
func TestPilot_ThemeWatchSwitchingNoRemake(t *testing.T) {
	a, tt := newPilotTestApp(t, nil)
	a.setActiveRuleDrawerID("preset-ai-services")
	tt.Advance(300 * time.Millisecond)
	assertPilotIdle(t, tt)

	before := tt.Stats()
	a.setAppearance(appearanceDark)
	tt.Frame()
	a.setAppearance(appearanceSystem)
	tt.Frame()
	tt.SetDark(true)
	tt.SetDark(false)
	a.setAppearance(appearanceLight)
	tt.Frame()
	after := tt.Stats()

	if after.Made != before.Made {
		t.Fatalf("theme switching recreated %d nodes; s.LightDark should update at paint time without rebuilding", after.Made-before.Made)
	}
	assertPilotIdle(t, tt)
	assertGraphHealthy(t, tt)
}

// Verifies rule detail drawer opening, switch toggling (normal and ads-block rules), edit handoff, final rule, and Escape/close dismissal.
func TestPilot_RuleDrawerInteractions(t *testing.T) {
	a, tt := newPilotTestApp(t, nil)
	cat := a.catalog()

	// 1. Open AI services preset rule and settle slide-in transition.
	a.setActiveRuleDrawerID("preset-ai-services")
	tt.Advance(300 * time.Millisecond)
	assertPilotIdle(t, tt)

	if !tt.HasText(cat.PresetRuleAIServices()) || !tt.HasText("preset-ai-services") {
		t.Fatalf("expected AI services rule drawer content, got texts: %v", tt.Texts())
	}
	if !tt.HasText(cat.StatusRunning()) {
		t.Fatalf("expected enabled rule status %q, got texts: %v", cat.StatusRunning(), tt.Texts())
	}

	// 2. Toggle quick switch in place and assert zero Dynamic remakes.
	remakesBefore := len(tt.Remakes())
	if err := tt.Click("drawer-toggle-rule"); err != nil {
		t.Fatalf("click drawer toggle switch: %v", err)
	}
	tt.Advance(200 * time.Millisecond) // let 140ms switch knob animation settle
	assertPilotIdle(t, tt)

	var aiEnabled bool
	for _, r := range a.state.RoutingRules {
		if r.ID == "preset-ai-services" {
			aiEnabled = r.Enabled
		}
	}
	if aiEnabled {
		t.Fatalf("expected preset-ai-services to be disabled after clicking drawer switch")
	}
	if !tt.HasText(cat.StatusStopped()) {
		t.Fatalf("expected stopped status %q after toggle, got texts: %v", cat.StatusStopped(), tt.Texts())
	}
	for _, r := range tt.Remakes()[remakesBefore:] {
		if r.Remade() {
			t.Errorf("toggling rule switch caused Dynamic remake at %s (%s, %d nodes)", r.At, r.Cause, r.Made)
		}
	}

	// 3. Edit button closes drawer and opens rule editor with returnToDrawer=true.
	if err := tt.Click(cat.RuleDrawerEdit()); err != nil {
		t.Fatalf("click edit button: %v", err)
	}
	tt.Advance(300 * time.Millisecond)
	if a.activeRuleDrawerID != "" || !a.ruleEditor.open || !a.ruleEditor.returnToDrawer || a.ruleEditor.ruleID != "preset-ai-services" {
		t.Fatalf("unexpected rule editor handoff state: drawer=%q open=%v return=%v id=%q",
			a.activeRuleDrawerID, a.ruleEditor.open, a.ruleEditor.returnToDrawer, a.ruleEditor.ruleID)
	}

	// 4. Open final fallback rule: displays FINAL, omits quick toggle switch, closes on Escape.
	a.dismissRuleEditorDrawer(false)
	tt.Advance(300 * time.Millisecond)
	a.setActiveRuleDrawerID("final")
	tt.Advance(300 * time.Millisecond)
	if !tt.HasText("FINAL") || !tt.HasText(cat.RoutingFinalFallback()) {
		t.Fatalf("expected final rule drawer content, got texts: %v", tt.Texts())
	}
	if _, ok := tt.AccessNamed("drawer-toggle-rule"); ok {
		t.Fatalf("final fallback rule must not render a disable switch")
	}
	tt.Key(0, ui.KeyEscape)
	tt.Advance(300 * time.Millisecond)
	if a.activeRuleDrawerID != "" {
		t.Fatalf("expected Escape to dismiss rule drawer, got %q", a.activeRuleDrawerID)
	}
	assertPilotIdle(t, tt)

	// 5. Close button dismisses drawer cleanly.
	a.setActiveRuleDrawerID("preset-block-ads")
	tt.Advance(300 * time.Millisecond)
	if err := tt.Click(cat.RuleDrawerClose()); err != nil {
		t.Fatalf("click close button: %v", err)
	}
	tt.Advance(300 * time.Millisecond)
	if a.activeRuleDrawerID != "" {
		t.Fatalf("expected close button to dismiss rule drawer, got %q", a.activeRuleDrawerID)
	}
	assertPilotIdle(t, tt)
	assertGraphHealthy(t, tt)
}

// Verifies runtime node status updates, language switching, and deleted-rule auto-dismiss work reactively without owned writes.
func TestPilot_RuleDrawerReactiveUpdatesAndAutoDismiss(t *testing.T) {
	svc := config.Service{
		ID:       "node-jp-1",
		Name:     "Tokyo-01",
		Protocol: config.ProtoNaive,
		Engine:   config.EngineSingBox,
	}
	a, tt := newPilotTestApp(t, []config.Service{svc})

	customRule := routing.Rule{
		ID:           "custom-tokyo",
		Name:         "Tokyo Custom",
		Enabled:      true,
		DomainSuffix: []string{"example.jp"},
		Action: routing.NewProxyAction(
			[]routing.TargetRef{{Kind: routing.TargetNode, Value: svc.ID}},
			routing.DispatchOrder,
			false,
		),
	}
	a.state.RoutingRules = append(a.state.RoutingRules, customRule)
	a.saveState()

	a.setActiveRuleDrawerID(customRule.ID)
	tt.Advance(300 * time.Millisecond)

	// Offline state shows start-target-nodes CTA and no-nodes-online status.
	if !tt.HasText(a.catalog().RuleDrawerStartTargetNodes()) {
		t.Fatalf("expected offline start button %q, got texts: %v", a.catalog().RuleDrawerStartTargetNodes(), tt.Texts())
	}

	// Simulate background worker reporting node-jp-1 online via dispatchUI (c.Post).
	remakesBefore := len(tt.Remakes())
	a.dispatchUI(func() {
		a.sig.runningIDs.Set(map[string]bool{svc.ID: true})
		a.sig.runningCount.Set(1)
	})
	tt.Frame()

	if !tt.HasText(a.catalog().RuleDrawerNodesOnline("1")) || !tt.HasText("Tokyo-01") {
		t.Fatalf("expected online node count and candidate chip after dispatchUI, got texts: %v", tt.Texts())
	}
	if tt.HasText(a.catalog().RuleDrawerStartTargetNodes()) {
		t.Fatalf("offline start button should disappear once target node is online")
	}
	for _, r := range tt.Remakes()[remakesBefore:] {
		if r.Remade() {
			t.Errorf("runtime node update triggered unexpected Dynamic remake at %s", r.At)
		}
	}

	// Live language switch updates drawer copy in place with zero remakes.
	remakesBefore = len(tt.Remakes())
	a.setLanguage(locales.LangEn)
	tt.Frame()
	if !tt.HasText(locales.In(locales.LangEn).RuleDrawerTitle()) {
		t.Fatalf("expected English drawer title %q, got texts: %v", locales.In(locales.LangEn).RuleDrawerTitle(), tt.Texts())
	}
	a.setLanguage(locales.LangZhHans)
	tt.Frame()
	if !tt.HasText(locales.In(locales.LangZhHans).RuleDrawerTitle()) {
		t.Fatalf("expected Chinese drawer title %q, got texts: %v", locales.In(locales.LangZhHans).RuleDrawerTitle(), tt.Texts())
	}
	for _, r := range tt.Remakes()[remakesBefore:] {
		if r.Remade() {
			t.Errorf("language switch triggered unexpected Dynamic remake at %s", r.At)
		}
	}

	// Deleting the currently displayed rule auto-dismisses via Watch (zero OwnedWrites).
	a.deleteRule(customRule.ID)
	tt.Advance(300 * time.Millisecond)
	if a.activeRuleDrawerID != "" {
		t.Fatalf("expected Watch to auto-dismiss deleted rule drawer, got %q", a.activeRuleDrawerID)
	}
	assertPilotIdle(t, tt)
	assertGraphHealthy(t, tt)
}

// Escape shortcut clears mirrored popover signals and dismissing batch menu popover syncs openBatchMenu back to the plain field.
func TestMigration_EscapeSyncsPopoverSignalsAndBatchMenuWatch(t *testing.T) {
	svcs := []config.Service{
		{ID: "svc-1", Name: "Node-1", Protocol: config.ProtoNaive, Engine: config.EngineSingBox, Server: "198.51.100.1", ServerPort: 443},
		{ID: "svc-2", Name: "Node-2", Protocol: config.ProtoNaive, Engine: config.EngineSingBox, Server: "198.51.100.2", ServerPort: 443},
	}
	a, tt := newPilotTestApp(t, svcs)
	a.setActiveTab(TabNodes)
	tt.Frame()

	// Regression: PopoverBase closes a.sig.openBatchMenu on Escape without invoking a click handler; Watch must mirror to a.openBatchMenu.
	if err := tt.Click(a.catalog().BatchActionsLabel()); err != nil {
		t.Fatalf("open batch actions popover: %v", err)
	}
	tt.Frame()
	if !a.openBatchMenu || !a.sig.openBatchMenu.Peek() {
		t.Fatalf("expected batch menu open=true, plain=%v sig=%v", a.openBatchMenu, a.sig.openBatchMenu.Peek())
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if a.openBatchMenu || a.sig.openBatchMenu.Peek() {
		t.Fatalf("expected Escape to dismiss batch menu and sync plain field, plain=%v sig=%v", a.openBatchMenu, a.sig.openBatchMenu.Peek())
	}

	// Regression: Root Escape shortcut previously cleared only plain bool fields without resetting routing/DNS popover signals.
	a.openRoutingMoreMenu = true
	a.showRoutingStrategyHelp = true
	a.dnsStrategyHelpOpen = true
	a.dnsOptimisticHelpOpen = true
	a.sig.openRoutingMoreMenu.Set(true)
	a.sig.showRoutingStrategyHelp.Set(true)
	a.sig.dnsStrategyHelpOpen.Set(true)
	a.sig.dnsOptimisticHelpOpen.Set(true)
	tt.Frame()

	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if a.sig.openRoutingMoreMenu.Peek() || a.sig.showRoutingStrategyHelp.Peek() ||
		a.sig.dnsStrategyHelpOpen.Peek() || a.sig.dnsOptimisticHelpOpen.Peek() {
		t.Fatalf("expected Escape to reset routing/DNS popover signals, got routingMore=%v routingHelp=%v dnsStrat=%v dnsOpt=%v",
			a.sig.openRoutingMoreMenu.Peek(), a.sig.showRoutingStrategyHelp.Peek(),
			a.sig.dnsStrategyHelpOpen.Peek(), a.sig.dnsOptimisticHelpOpen.Peek())
	}
	assertPilotIdle(t, tt)
	assertGraphHealthy(t, tt)
}

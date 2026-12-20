package app

import (
	"math"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"naive-client/internal/config"
	"naive-client/internal/routing"
	"naive-client/internal/runner"
	"naive-client/internal/warp"
	"naive-client/locales"
)

func TestP1Redesign_RoutingSearchAndMoreMenu(t *testing.T) {
	a, tt, _ := newTestApp(t, nil)
	a.updateRoutingRules(func(rules []routing.Rule) []routing.Rule {
		return append(rules, routing.Rule{
			ID:           "cust-corp",
			Name:         "Corp Internal",
			Description:  "Internal git and wiki",
			Enabled:      true,
			DomainSuffix: []string{"corp.example.internal"},
			Action:       routing.RouteAction{Type: routing.ActionDirect},
		})
	})
	a.commitRouting()

	tt.Key(ui.Cmd, ui.Key3)
	tt.Frame()

	cat := a.catalog()
	if err := tt.Click(cat.RoutingSearchPlaceholder()); err != nil {
		t.Fatalf("click routing search: %v", err)
	}
	tt.Type("corp.example.internal")
	tt.Frame()

	if !tt.HasText("Corp Internal") || tt.HasText(cat.PresetRuleAIServices()) {
		t.Fatalf("expected search to isolate Corp Internal rule, got texts: %v", tt.Texts())
	}

	// Non-matching search shows empty state with ResetFilters action
	a.routingUI.search.Set("definitely-no-rule-matches")
	tt.Frame()
	if !tt.HasText(cat.RoutingEmptySearch()) {
		t.Fatalf("expected empty search state %q", cat.RoutingEmptySearch())
	}
	if err := tt.Click(cat.ResetFilters()); err != nil {
		t.Fatalf("click ResetFilters: %v", err)
	}
	tt.Frame()
	if a.routingUI.search.Peek() != "" || !tt.HasText("Corp Internal") || !tt.HasText(cat.PresetRuleAIServices()) {
		t.Fatalf("expected ResetFilters to clear search and restore all rules")
	}

	// More overflow menu resets presets back to defaults
	if err := tt.Click(cat.RoutingMoreActions()); err != nil {
		t.Fatalf("click RoutingMoreActions: %v", err)
	}
	tt.Frame()
	if !a.routingUI.moreMenu.Peek() {
		t.Fatalf("expected openRoutingMoreMenu = true")
	}
	if err := tt.Click(cat.ResetPresets()); err != nil {
		t.Fatalf("click ResetPresets in more menu: %v", err)
	}
	tt.Frame()
	if a.routingUI.moreMenu.Peek() {
		t.Fatalf("expected more menu to close after clicking ResetPresets")
	}
	if tt.HasText("Corp Internal") {
		t.Fatalf("expected custom rule removed after ResetPresets")
	}

	// Switching away from TabRouting cleans up open popovers
	a.routingUI.moreMenu.Set(true)
	a.routingUI.strategyHelp.Set(true)
	tt.Key(ui.Cmd, ui.Key2)
	tt.Frame()
	if a.routingUI.moreMenu.Peek() || a.routingUI.strategyHelp.Peek() {
		t.Fatalf("expected routing popovers reset when switching tabs")
	}
	assertGraphHealthy(t, tt)
}

func TestP1Redesign_RuleDetailsToEditorRoundTripAndToggle(t *testing.T) {
	a, tt, _ := newTestApp(t, nil)
	a.setActiveTab(TabRouting)
	tt.Frame()

	cat := a.catalog()

	// 1. Open Details Drawer for preset-block-ads and toggle via drawer Switch
	if err := tt.Click(cat.PresetRuleBlockAds()); err != nil {
		t.Fatalf("click preset-block-ads card: %v", err)
	}
	tt.Advance(300 * time.Millisecond)
	if a.drawers.ruleID.Peek() != "preset-block-ads" {
		t.Fatalf("expected activeRuleDrawerID = 'preset-block-ads', got %q", a.drawers.ruleID.Peek())
	}

	if err := tt.Click("drawer-toggle-rule"); err != nil {
		t.Fatalf("click drawer-toggle-rule: %v", err)
	}
	tt.Frame()
	if a.blockerBlockAds() || a.routingRulesSnapshot()[0].Enabled {
		t.Fatalf("expected drawer toggle to disable preset-block-ads and sync BlockerBlockAds")
	}

	// 2. Click Edit in Details Drawer -> closes details, opens 460px Rule Editor Drawer with Back to Details
	if err := tt.Click(cat.RuleDrawerEdit()); err != nil {
		t.Fatalf("click RuleDrawerEdit: %v", err)
	}
	tt.Advance(300 * time.Millisecond)
	if a.drawers.ruleID.Peek() != "" || !a.ruleEditor.open.Peek() || !a.ruleEditor.meta.Peek().ReturnToDrawer {
		t.Fatalf("expected transition from details drawer to rule editor drawer, active=%q open=%v return=%v",
			a.drawers.ruleID.Peek(), a.ruleEditor.open.Peek(), a.ruleEditor.meta.Peek().ReturnToDrawer)
	}

	// 3. Click Back to Details -> restores Details Drawer
	if err := tt.Click(cat.EditorBackToDetails()); err != nil {
		t.Fatalf("click EditorBackToDetails: %v", err)
	}
	tt.Advance(300 * time.Millisecond)
	if a.ruleEditor.open.Peek() || a.drawers.ruleID.Peek() != "preset-block-ads" {
		t.Fatalf("expected Back to Details to restore rule details drawer, open=%v active=%q",
			a.ruleEditor.open.Peek(), a.drawers.ruleID.Peek())
	}

	// 4. Edit again, save -> returns to Details Drawer
	if err := tt.Click(cat.RuleDrawerEdit()); err != nil {
		t.Fatalf("re-open rule editor from details: %v", err)
	}
	tt.Advance(300 * time.Millisecond)
	if err := tt.Click(cat.Confirm()); err != nil {
		t.Fatalf("save rule from editor drawer: %v", err)
	}
	tt.Advance(300 * time.Millisecond)
	if a.ruleEditor.open.Peek() || a.drawers.ruleID.Peek() != "preset-block-ads" {
		t.Fatalf("expected saving from details-originated editor to reopen details drawer, open=%v active=%q",
			a.ruleEditor.open.Peek(), a.drawers.ruleID.Peek())
	}

	// 5. Re-open editor and press Escape -> dismisses editor without reopening details
	if err := tt.Click(cat.RuleDrawerEdit()); err != nil {
		t.Fatalf("open editor for Esc test: %v", err)
	}
	tt.Advance(300 * time.Millisecond)
	tt.Key(0, ui.KeyEscape)
	tt.Advance(300 * time.Millisecond)
	if a.ruleEditor.open.Peek() || a.drawers.ruleID.Peek() != "" {
		t.Fatalf("expected Escape to dismiss rule editor drawer cleanly, open=%v active=%q",
			a.ruleEditor.open.Peek(), a.drawers.ruleID.Peek())
	}
}

func TestP1Redesign_IdleFrameBudgetAndWidthsAndLocales(t *testing.T) {
	svc := config.Service{
		ID:         "svc-warp-p1",
		Name:       "HK-WARP",
		Protocol:   config.ProtoVLESS,
		Server:     "hk.example.com",
		ServerPort: 443,
		EnableWARP: true,
	}
	a, tt, _ := newTestApp(t, []config.Service{svc})

	for _, lang := range []string{locales.LangZhHans, locales.LangEn} {
		a.setLanguage(lang)
		for _, width := range []int{440, 900} {
			tt.Resize(float32(width), 660)

			// Routing list idle check
			a.setActiveTab(TabRouting)
			a.setActiveRuleDrawerID("")
			a.dismissRuleEditorDrawer(false)
			tt.Frame()
			tt.Advance(500 * time.Millisecond)
			if tt.Animating() || tt.FrameRequested() {
				t.Fatalf("idle Routing page requested frames (lang=%s width=%d)", lang, width)
			}

			// Routing details drawer idle check
			a.setActiveRuleDrawerID("preset-ai-services")
			tt.Frame()
			tt.Advance(500 * time.Millisecond)
			if tt.Animating() || tt.FrameRequested() {
				t.Fatalf("idle Rule Details drawer requested frames (lang=%s width=%d)", lang, width)
			}
			a.setActiveRuleDrawerID("")
			tt.Frame()

			// Routing editor drawer idle check
			a.openCreateRuleDialog()
			tt.Frame()
			tt.Advance(500 * time.Millisecond)
			if tt.Animating() || tt.FrameRequested() {
				t.Fatalf("idle Rule Editor drawer requested frames (lang=%s width=%d)", lang, width)
			}
			a.dismissRuleEditorDrawer(false)
			tt.Frame()

			// Cloudflare WARP & Tunnel subtabs idle check
			a.setActiveTab(TabCloudflare)
			for sub := 0; sub <= 1; sub++ {
				a.setCloudflareSubTab(sub)
				tt.Frame()
				tt.Advance(500 * time.Millisecond)
				if tt.Animating() || tt.FrameRequested() {
					t.Fatalf("idle Cloudflare subtab %d requested frames (lang=%s width=%d)", sub, lang, width)
				}
			}
		}
	}
}

func TestP1Redesign_CloudflareHTMLAlignment(t *testing.T) {
	a, tt, _ := newTestApp(t, nil)
	a.mutateStateForTest(func(st *PersistedState) {
		st.Cloudflare.Account = warp.Account{
			DeviceID:     "dev-html-123",
			WGPrivateKey: "wg-priv-ok",
			IPv4:         "172.16.0.2/32",
			IPv6:         "2606:4700:110::2/128",
		}
	})
	a.commitCloudflare()

	tt.Key(ui.Cmd, ui.Key6)
	tt.Frame()
	if a.activeTabID() != TabCloudflare {
		t.Fatalf("expected TabCloudflare, got %v", a.activeTabID())
	}

	cat := a.catalog()

	// 1. Whole Device ID cell copies device ID cleanly
	if err := tt.Click("btn-copy-warp-device-id"); err != nil {
		t.Fatalf("click btn-copy-warp-device-id: %v", err)
	}
	tt.Frame()
	if got := a.readClipboard(); got != "dev-html-123" {
		t.Fatalf("expected clipboard = dev-html-123, got %q", got)
	}
	if !tt.HasText(cat.CloudflareWarpToastCopiedDeviceID()) {
		t.Fatalf("expected copied toast %q", cat.CloudflareWarpToastCopiedDeviceID())
	}

	// 2. Side-by-side Direct & Chained transport switches operate independently
	if err := tt.Click(cat.CloudflareWarpTransportWireGuard()); err != nil {
		t.Fatalf("click direct WireGuard: %v", err)
	}
	tt.Frame()
	if err := tt.Click("btn-warp-chained-masque"); err != nil {
		t.Fatalf("click chained MASQUE: %v", err)
	}
	tt.Frame()
	if cf := a.cloudflareConfig(); cf.DefaultMode != warp.ModeWireGuard || cf.ChainedMode != warp.ModeMASQUE {
		t.Fatalf("expected independent Direct=wireguard Chained=masque, got direct=%s chained=%s",
			cf.DefaultMode, cf.ChainedMode)
	}

	// 3. Switch to Tunnel subtab and verify unified card controls
	if err := tt.Click(cat.CloudflareSubtabTunnel()); err != nil {
		t.Fatalf("click CloudflareSubtabTunnel: %v", err)
	}
	tt.Frame()
	if a.cloudflareUI.subTab.Peek() != 1 {
		t.Fatalf("expected cloudflareSubTab = 1, got %d", a.cloudflareUI.subTab.Peek())
	}

	if err := tt.Click(cat.CloudflareTunnelEnable()); err != nil {
		t.Fatalf("click CloudflareTunnelEnable: %v", err)
	}
	tt.Frame()
	if !a.cloudflareConfig().Tunnel.Enabled {
		t.Fatalf("expected Tunnel.Enabled = true")
	}

	if err := tt.Click("QUIC"); err != nil {
		t.Fatalf("click QUIC protocol: %v", err)
	}
	tt.Frame()
	if got := a.cloudflareConfig().Tunnel.Protocol; got != "quic" {
		t.Fatalf("expected Tunnel.Protocol = quic, got %q", got)
	}
	if err := tt.Click("HTTP/2"); err != nil {
		t.Fatalf("click HTTP/2 protocol: %v", err)
	}
	tt.Frame()
	if got := a.cloudflareConfig().Tunnel.Protocol; got != "http2" {
		t.Fatalf("expected Tunnel.Protocol = http2, got %q", got)
	}

	if err := tt.Click(cat.CloudflareTunnelPostQuantum()); err != nil {
		t.Fatalf("click CloudflareTunnelPostQuantum: %v", err)
	}
	tt.Frame()
	if !a.cloudflareConfig().Tunnel.PostQuantum {
		t.Fatalf("expected Tunnel.PostQuantum = true")
	}
}

// Regression: ButtonBase defaults to centered flex alignment, which centered scan candidates
// and attached WARP node rows instead of stretching edge-to-edge, while raw H3/H2 protocol
// strings, duplicate "→ WARP" suffixes, "warp://auto", and un-unified latency formatting
// diverged from the design system.
func TestP1Redesign_CloudflareScanAndAttachedNodesAlignmentAndContent(t *testing.T) {
	chainedSvc := config.Service{
		ID:            "cf-sg-warp",
		Name:          "SG-Xray-WARP",
		Protocol:      config.ProtoVLESS,
		Engine:        config.EngineSingBox,
		Server:        "sg.example.com",
		ServerPort:    443,
		UUID:          "11111111-2222-3333-4444-555555555555",
		EnableWARP:    true,
		SplitWarpNode: true,
	}
	a, tt, _ := newTestApp(t, []config.Service{chainedSvc})
	a.warpRegistering = true
	a.setCnDirectWarpEnabled(true)

	// Mark built-in WARP running with timeout error, and chained companion node healthy at 48ms.
	a.mgr.SetStatus(config.BuiltinWarpServiceID, runner.Status{
		State:      runner.StateRunning,
		ProbeError: "warp server (162.159.198.2:443) connection failed: i/o timeout",
	})
	a.mgr.SetStatus(config.WarpCompanionID(chainedSvc.ID), runner.Status{
		State:   runner.StateRunning,
		Latency: 48 * time.Millisecond,
	})

	a.warpScanResults = []warp.EndpointCandidateResult{
		{Endpoint: "162.159.193.5:2408", Protocol: "wireguard", RTT: 34 * time.Millisecond, LossRate: 0},
		{Endpoint: "162.159.198.2:443", Protocol: "h3", RTT: 41 * time.Millisecond, LossRate: 0.02},
		{Endpoint: "188.114.97.3:443", Protocol: "h2", RTT: 55 * time.Millisecond, LossRate: 0.05},
	}

	tt.Resize(900, 660)
	a.setActiveTab(TabCloudflare)
	a.setCloudflareSubTab(0)
	tt.Frame()

	// 1. Verify scan result data formatting
	for _, want := range []string{"WireGuard", "MASQUE H3", "MASQUE H2", "34 ms", "41 ms", "55 ms"} {
		if !tt.HasText(want) {
			t.Fatalf("expected scan results to contain %q, got texts: %v", want, tt.Texts())
		}
	}

	// 2. Verify attached nodes data content & clean metadata (no duplicate "→ WARP" or "warp://auto")
	cat := a.catalog()
	for _, want := range []string{"48 ms", "SG-Xray-WARP · WARP · WG", "Built-in", cat.StatusUnhealthy(), cat.WarpServerUnreachablePill()} {
		if !tt.HasText(want) {
			t.Fatalf("expected attached WARP nodes to display %q, got texts: %v", want, tt.Texts())
		}
	}
	for _, txt := range tt.Texts() {
		if strings.Contains(txt, "→ WARP") {
			t.Fatalf("unexpected duplicate '→ WARP' suffix in Cloudflare attached node metadata: %q", txt)
		}
		if strings.Contains(txt, "warp://auto") {
			t.Fatalf("unexpected 'warp://auto' in Cloudflare attached node metadata: %q", txt)
		}
	}

	// 3. Verify scan rows stretch edge-to-edge and align vertically across columns on 900x660
	ep1, ok := tt.Find("162.159.193.5:2408")
	if !ok || ep1.X >= 300 {
		t.Fatalf("expected scan endpoint flush-left (X < 300), got ok=%v rect=%+v", ok, ep1)
	}
	rtt1, ok1 := tt.Find("34 ms")
	rtt2, ok2 := tt.Find("41 ms")
	if !ok1 || !ok2 {
		t.Fatalf("missing scan RTT rects: ok1=%v ok2=%v", ok1, ok2)
	}
	if rtt1.X+rtt1.W <= 780 {
		t.Fatalf("expected scan RTT flush-right (X+W > 780), got rect=%+v", rtt1)
	}
	if diff := math.Abs(float64((rtt1.X + rtt1.W) - (rtt2.X + rtt2.W))); diff > 1 {
		t.Fatalf("expected scan RTT right edges aligned within 1px, diff=%.2f (%+v vs %+v)", diff, rtt1, rtt2)
	}
	loss1, okL1 := tt.Find("0% loss")
	loss2, okL2 := tt.Find("2% loss")
	if !okL1 || !okL2 {
		t.Fatalf("missing scan loss rects: okL1=%v okL2=%v", okL1, okL2)
	}
	if diff := math.Abs(float64((loss1.X + loss1.W) - (loss2.X + loss2.W))); diff > 1 {
		t.Fatalf("expected scan loss right edges aligned within 1px, diff=%.2f (%+v vs %+v)", diff, loss1, loss2)
	}
	pH3, okP1 := tt.Find("MASQUE H3")
	pH2, okP2 := tt.Find("MASQUE H2")
	if !okP1 || !okP2 {
		t.Fatalf("missing scan protocol rects: okP1=%v okP2=%v", okP1, okP2)
	}
	if diff := math.Abs(float64((pH3.X + pH3.W) - (pH2.X + pH2.W))); diff > 1 {
		t.Fatalf("expected scan protocol right edges aligned within 1px, diff=%.2f (%+v vs %+v)", diff, pH3, pH2)
	}

	// 4. Verify attached WARP node rows stretch edge-to-edge on 900x660
	nameRect, okName := tt.Find("SG-Xray-WARP · WARP")
	if !okName || nameRect.X >= 300 {
		t.Fatalf("expected attached node name flush-left (X < 300), got ok=%v rect=%+v", okName, nameRect)
	}
	latRect, okLat := tt.Find("48 ms")
	if !okLat || latRect.X <= 700 {
		t.Fatalf("expected attached node latency aligned right (X > 700), got ok=%v rect=%+v", okLat, latRect)
	}
}

// Regression test: previously the Outbound Action segmented control (rule-set-action) in New/Edit Rule
// used compactSegmentedControl inside a stretched Column, producing a thin (~17px) track with the
// three segments clustered on the left and empty track space on the right, and later after migrating to
// MyGo 1.0 SegmentedBase lacked Justify(Center) so segment labels sat flush-left instead of centered.
// It must render as a full-width, equal-column segmented control with centered labels, comfortable
// vertical sizing, and interactive clicks.
func TestP1Redesign_RuleEditorActionSegmentedLayout(t *testing.T) {
	a, tt, _ := newTestApp(t, nil)
	tt.Resize(900, 960)
	a.setActiveTab(TabRouting)
	tt.Frame()
	cat := a.catalog()

	assertTextCenteredInSegment := func(mode, name string, rect ui.Rect) {
		t.Helper()
		img := tt.Image()
		b := img.Bounds()
		x0 := max(b.Min.X, int(math.Ceil(float64(rect.X)))+6)
		x1 := min(b.Max.X, int(math.Floor(float64(rect.X+rect.W)))-6)
		y0 := max(b.Min.Y, int(math.Ceil(float64(rect.Y)))+4)
		y1 := min(b.Max.Y, int(math.Floor(float64(rect.Y+rect.H)))-4)
		if x1 <= x0 || y1 <= y0 {
			t.Fatalf("[%s] segment %q interior too small: rect=%+v", mode, name, rect)
		}
		// Sample background from top-left corner of interior (away from centered text).
		// Use the corner with the same color as the opposite corner to be resilient if text is near one edge.
		bg := img.RGBAAt(x1-1, y0)
		diff := func(c1, c2 uint8) int {
			if c1 > c2 {
				return int(c1 - c2)
			}
			return int(c2 - c1)
		}
		minX, maxX := x1, x0-1
		for y := y0; y < y1; y++ {
			for x := x0; x < x1; x++ {
				px := img.RGBAAt(x, y)
				if diff(px.R, bg.R)+diff(px.G, bg.G)+diff(px.B, bg.B) > 24 {
					if x < minX {
						minX = x
					}
					if x > maxX {
						maxX = x
					}
				}
			}
		}
		if maxX < minX {
			t.Fatalf("[%s] segment %q rendered no visible text pixels inside %+v", mode, name, rect)
		}
		glyphMidX := float64(minX+maxX) / 2.0
		segMidX := float64(rect.X) + float64(rect.W)/2.0
		if math.Abs(glyphMidX-segMidX) > 3.0 {
			t.Fatalf("[%s] expected %q label centered horizontally inside segment (segMid=%.1f, glyphMid=%.1f, glyphs=[%d..%d], rect=%+v)",
				mode, name, segMidX, glyphMidX, minX, maxX, rect)
		}
	}

	assertActionSegments := func(mode string) {
		t.Helper()
		proxyRect, okP := tt.Find(cat.RoutingProxy())
		directRect, okD := tt.Find(cat.RoutingDirect())
		blockRect, okB := tt.Find(cat.RoutingBlock())
		if !okP || !okD || !okB {
			t.Fatalf("[%s] missing action segment rects: proxy=%v direct=%v block=%v", mode, okP, okD, okB)
		}
		if proxyRect.H < 24 || directRect.H < 24 || blockRect.H < 24 {
			t.Fatalf("[%s] expected comfortable action segment height >= 24px, got proxy=%.1f direct=%.1f block=%.1f",
				mode, proxyRect.H, directRect.H, blockRect.H)
		}
		if proxyRect.W < 100 || math.Abs(float64(proxyRect.W-directRect.W)) > 1 || math.Abs(float64(directRect.W-blockRect.W)) > 1 {
			t.Fatalf("[%s] expected equal full-width segments >= 100px, got proxy=%+v direct=%+v block=%+v",
				mode, proxyRect, directRect, blockRect)
		}
		if math.Abs(float64(proxyRect.Y-directRect.Y)) > 0.5 || math.Abs(float64(directRect.Y-blockRect.Y)) > 0.5 {
			t.Fatalf("[%s] expected segments aligned on same row, got proxy=%+v direct=%+v block=%+v",
				mode, proxyRect, directRect, blockRect)
		}
		assertTextCenteredInSegment(mode, cat.RoutingProxy(), proxyRect)
		assertTextCenteredInSegment(mode, cat.RoutingDirect(), directRect)
		assertTextCenteredInSegment(mode, cat.RoutingBlock(), blockRect)

		// Verify section typography alignment: Outbound Action and Outbound Target share dsSectionLabel height.
		actionLabelRect, okAL := tt.Find(cat.RuleActionLabel())
		if !okAL {
			t.Fatalf("[%s] missing Outbound Action label %q", mode, cat.RuleActionLabel())
		}
		if a.ruleEditor.actionIndex.Peek() == 0 {
			targetLabelRect, okTL := tt.Find(cat.RuleTargetLabel())
			if !okTL {
				t.Fatalf("[%s] missing Outbound Target label %q", mode, cat.RuleTargetLabel())
			}
			if math.Abs(float64(actionLabelRect.H-targetLabelRect.H)) > 0.5 {
				t.Fatalf("[%s] expected Outbound Action (H=%.2f) and Outbound Target (H=%.2f) to use the same dsSectionLabel scale",
					mode, actionLabelRect.H, targetLabelRect.H)
			}
		}

		// Verify Matching Criteria segmented control sits in Card 3 below Outbound Action (not in the top header),
		// with equal full-width segments and centered labels.
		geoRect, okG := tt.Find(cat.RuleTabGeoData())
		critRect, okC := tt.Find(cat.RuleTabCriteria())
		if !okG || !okC {
			t.Fatalf("[%s] missing criteria tab rects: geo=%v criteria=%v", mode, okG, okC)
		}
		if geoRect.Y <= proxyRect.Y+proxyRect.H {
			t.Fatalf("[%s] expected criteria tabs inside Card 3 below Outbound Action (actionBottom=%.1f), got geo=%+v",
				mode, proxyRect.Y+proxyRect.H, geoRect)
		}
		if geoRect.W < 150 || math.Abs(float64(geoRect.W-critRect.W)) > 1 {
			t.Fatalf("[%s] expected equal full-width criteria segments >= 150px, got geo=%+v criteria=%+v",
				mode, geoRect, critRect)
		}
		assertTextCenteredInSegment(mode, cat.RuleTabGeoData(), geoRect)
		assertTextCenteredInSegment(mode, cat.RuleTabCriteria(), critRect)

		// Verify drawer footer buttons are right-aligned and share identical height even when left back-button is hidden.
		cancelBtn, okCancel := tt.AccessByRole(ui.RoleButton, cat.Cancel())
		confirmBtn, okConfirm := tt.AccessByRole(ui.RoleButton, cat.Confirm())
		if !okCancel || !okConfirm {
			t.Fatalf("[%s] missing footer buttons: cancel=%v confirm=%v", mode, okCancel, okConfirm)
		}
		drawerMidX := float64(proxyRect.X) + float64(proxyRect.W)*1.5
		if float64(cancelBtn.Bounds.X) < drawerMidX {
			t.Fatalf("[%s] expected footer actions right-aligned (X >= %.1f), got cancel=%+v confirm=%+v",
				mode, drawerMidX, cancelBtn.Bounds, confirmBtn.Bounds)
		}
		if math.Abs(float64(cancelBtn.Bounds.H-confirmBtn.Bounds.H)) > 0.5 {
			t.Fatalf("[%s] expected Cancel (H=%.2f) and Confirm (H=%.2f) buttons to share identical height",
				mode, cancelBtn.Bounds.H, confirmBtn.Bounds.H)
		}

		if a.ruleEditor.actionIndex.Peek() == 0 {
			smartRect, okS := tt.Find(cat.RuleDispatchSmart())
			orderRect, okO := tt.Find(cat.RuleDispatchOrder())
			if !okS || !okO {
				t.Fatalf("[%s] missing dispatch policy segment rects: smart=%v order=%v", mode, okS, okO)
			}
			if smartRect.H < 24 || orderRect.H < 24 {
				t.Fatalf("[%s] expected comfortable dispatch segment height >= 24px, got smart=%.1f order=%.1f",
					mode, smartRect.H, orderRect.H)
			}
			if math.Abs(float64(smartRect.Y-orderRect.Y)) > 0.5 {
				t.Fatalf("[%s] expected dispatch segments aligned on same row, got smart=%+v order=%+v",
					mode, smartRect, orderRect)
			}
			if math.Abs(float64(smartRect.H-proxyRect.H)) > 0.5 {
				t.Fatalf("[%s] expected dispatch and action segments to share unified standard height, got smart=%.2f proxy=%.2f",
					mode, smartRect.H, proxyRect.H)
			}
		}
	}

	// 1. New Rule drawer
	if err := tt.Click(cat.NewRule()); err != nil {
		t.Fatalf("click NewRule: %v", err)
	}
	tt.Frame()
	tt.Advance(500 * time.Millisecond)
	tt.Frame()
	assertActionSegments("new-rule")

	if err := tt.Click(cat.RuleDispatchOrder()); err != nil {
		t.Fatalf("click Ordered Failover segment: %v", err)
	}
	tt.Frame()
	if a.ruleEditor.dispatchPolicy() != routing.DispatchOrder {
		t.Fatalf("expected dispatchPolicy=%q after clicking Ordered Failover, got %q", routing.DispatchOrder, a.ruleEditor.dispatchPolicy())
	}

	if err := tt.Click(cat.RoutingDirect()); err != nil {
		t.Fatalf("click Direct segment: %v", err)
	}
	tt.Frame()
	if a.ruleEditor.actionIndex.Peek() != 1 {
		t.Fatalf("expected actionIndex=1 after clicking Direct, got %d", a.ruleEditor.actionIndex.Peek())
	}

	if err := tt.Click(cat.RoutingBlock()); err != nil {
		t.Fatalf("click Block segment: %v", err)
	}
	tt.Frame()
	if a.ruleEditor.actionIndex.Peek() != 2 {
		t.Fatalf("expected actionIndex=2 after clicking Block, got %d", a.ruleEditor.actionIndex.Peek())
	}

	a.dismissRuleEditorDrawer(false)
	tt.Advance(500 * time.Millisecond)
	tt.Frame()

	// 2. Edit Rule drawer
	a.openEditRuleDialog(a.routingRulesSnapshot()[1])
	tt.Frame()
	tt.Advance(500 * time.Millisecond)
	tt.Frame()
	assertActionSegments("edit-rule")
	assertGraphHealthy(t, tt)
}

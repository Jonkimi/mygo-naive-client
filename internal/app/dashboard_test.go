package app

import (
	"errors"
	"fmt"
	"net"
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"naive-client/internal/config"
	"naive-client/internal/routing"
	"naive-client/internal/runner"
	"naive-client/internal/telemetry"
)

// newApp defaults to TabDashboard, and Cmd+1 / Manage Nodes button switch cleanly between Overview and Nodes.
func TestDashboard_DefaultTabAndShortcutNavigation(t *testing.T) {
	fresh := newApp(t.TempDir())
	if fresh.activeTabID() != TabDashboard {
		t.Fatalf("expected newApp default activeTab = TabDashboard, got %v", fresh.activeTabID())
	}

	a, tt, _ := newTestApp(t, nil)
	tt.Key(ui.Cmd, ui.Key1)
	tt.Frame()
	if a.activeTabID() != TabDashboard {
		t.Fatalf("expected Cmd+1 to open TabDashboard, got %v", a.activeTabID())
	}

	if err := tt.Click("btn-dash-manage-nodes"); err != nil {
		t.Fatalf("click Manage Nodes button: %v", err)
	}
	tt.Frame()
	if a.activeTabID() != TabNodes {
		t.Fatalf("expected Manage Nodes button to switch to TabNodes, got %v", a.activeTabID())
	}
}

// Multi-rule topology stacks rules beyond top 4, expands/dismisses via overlay and Escape, and toggles lane filtering.
func TestDashboard_LaneSelectionAndStackExpand(t *testing.T) {
	svcs := []config.Service{
		{
			ID:       "svc-jp",
			Name:     "JP-Tokyo-01",
			Protocol: config.ProtoNaive,
			Engine:   config.EngineSidecar,
			Tags:     []string{"AI", "GFW"},
			Listens:  []string{"socks://127.0.0.1:0"},
			Proxies:  []string{"https://u:p@jp.example.com"},
		},
		{
			ID:         "svc-sg",
			Name:       "SG-Edge-02",
			Protocol:   config.ProtoVLESS,
			Engine:     config.EngineSingBox,
			Tags:       []string{"Media"},
			Server:     "sg.example.com",
			ServerPort: 443,
		},
	}

	a, tt, _ := newTestApp(t, svcs)
	// Add 2 extra enabled custom rules so total lanes (presets + custom + final) exceed dashboardVisibleLanes (5).
	a.updateRoutingRules(func(rules []routing.Rule) []routing.Rule {
		return append(rules,
			routing.Rule{ID: "custom-github", Name: "GitHub", Enabled: true, DomainSuffix: []string{"github.com"}, Action: routing.RouteAction{Type: routing.ActionProxyPool}},
			routing.Rule{ID: "custom-steam", Name: "Steam", Enabled: true, DomainSuffix: []string{"steampowered.com"}, Action: routing.RouteAction{Type: routing.ActionProxyPool}},
		)
	})
	a.publishStateSnapshot()
	a.tracker.RecordProbe("svc-jp", 46*time.Millisecond)
	a.tracker.RecordProbe("svc-sg", 68*time.Millisecond)

	now := time.Date(2026, 11, 29, 12, 0, 0, 0, time.Local)
	a.traffic.SetClock(func() time.Time { return now })
	a.traffic.Sample(now)
	a.traffic.AddBytes("Cursor", "preset-ai-services", 4*1024*1024, 512*1024)
	a.traffic.AddBytes("Spotify", "preset-streaming", 2*1024*1024, 128*1024)
	a.traffic.Sample(now.Add(1 * time.Second))
	bumpRev(a.sig.telemetryRev)

	a.setActiveTab(TabDashboard)
	tt.Frame()

	// 1. Stacked deck button opens full-workspace expanded overlay.
	if err := tt.Click("btn-dash-unstack"); err != nil {
		t.Fatalf("click stacked deck unstack button: %v", err)
	}
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	if !a.dashboard.lanesExpanded.Peek() {
		t.Fatalf("expected dashboard lanesExpanded = true after clicking stacked deck")
	}

	// 2. Pressing Escape dismisses the expanded overlay cleanly.
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	if a.dashboard.lanesExpanded.Peek() {
		t.Fatalf("expected Escape to dismiss expanded topology overlay")
	}

	// 3. Clicking a visible lane selects it and shows Clear Filter; clicking Clear Filter resets it.
	if err := tt.Click("dash-lane-preset-ai-services"); err != nil {
		t.Fatalf("click AI lane strip: %v", err)
	}
	tt.Frame()
	if a.dashboard.selectedLane.Peek() != "preset-ai-services" {
		t.Fatalf("expected dashboard selectedLane = preset-ai-services, got %q", a.dashboard.selectedLane.Peek())
	}

	if err := tt.Click("btn-dash-clear-lane"); err != nil {
		t.Fatalf("click Clear Filter button: %v", err)
	}
	tt.Frame()
	if a.dashboard.selectedLane.Peek() != "" {
		t.Fatalf("expected Clear Filter to reset dashboard selectedLane, got %q", a.dashboard.selectedLane.Peek())
	}
}

// Overview App Traffic shows today's traffic only and leaves multi-day ranges to Insights Traffic Statistics.
func TestDashboard_AppTrafficShowsTodayOnly(t *testing.T) {
	svcs := []config.Service{
		{ID: "svc-jp", Name: "JP-Tokyo-01", Protocol: config.ProtoVLESS, Engine: config.EngineSingBox, Tags: []string{"AI"}, Server: "jp.example.com", ServerPort: 443},
	}
	a, tt, _ := newTestApp(t, svcs)
	a.mgr.SetStatus("svc-jp", runner.Status{State: runner.StateRunning, Latency: 42 * time.Millisecond})
	day0 := time.Date(2026, 11, 29, 15, 0, 0, 0, time.Local)
	cur := day0
	a.traffic.SetClock(func() time.Time { return cur })

	// 15 days ago and 3 days ago: must not appear in Overview's today-only card.
	cur = day0.AddDate(0, 0, -15)
	a.traffic.AddBytes("ArchiveApp", "preset-gfw", 500*1024*1024, 10*1024*1024)
	cur = day0.AddDate(0, 0, -3)
	a.traffic.AddBytes("WeeklyApp", "preset-streaming", 200*1024*1024, 5*1024*1024)

	// Today: Cursor appears.
	cur = day0
	a.traffic.AddBytes("Cursor", "preset-ai-services", 50*1024*1024, 5*1024*1024)
	a.syncRuntimeSignals()
	bumpRev(a.sig.telemetryRev)

	a.setActiveTab(TabDashboard)
	tt.Frame()

	if !tt.HasText("Cursor") || tt.HasText("WeeklyApp") || tt.HasText("ArchiveApp") {
		t.Fatalf("expected Overview App Traffic to show today's apps only, got texts: %v", tt.Texts())
	}
	if _, ok := tt.Find("dash-range-7d"); ok {
		t.Fatalf("expected Overview App Traffic not to render multi-day range switcher")
	}

	// Regression: App Traffic and Proxy Pool table header dividers and data rows previously drifted in height.
	appsHead, ok1 := tt.Find("dash-apps-thead")
	ewmaHead, ok2 := tt.Find("dash-ewma-thead")
	if !ok1 || !ok2 {
		t.Fatalf("expected both dash-apps-thead and dash-ewma-thead to be rendered")
	}
	if appsHead.Y+appsHead.H != ewmaHead.Y+ewmaHead.H {
		t.Fatalf("expected App Traffic and Proxy Pool header dividers to align exactly, got apps=%.2f ewma=%.2f",
			appsHead.Y+appsHead.H, ewmaHead.Y+ewmaHead.H)
	}
	appRow, ok3 := tt.Find("dash-app-row-Cursor")
	ewmaRow, ok4 := tt.Find("dash-ewma-row-svc-jp")
	if !ok3 || !ok4 {
		t.Fatalf("expected both dash-app-row-Cursor and dash-ewma-row-svc-jp to be rendered")
	}
	if appRow.Y != ewmaRow.Y || appRow.H != ewmaRow.H {
		t.Fatalf("expected App Traffic and Proxy Pool data rows to share identical Y and height, got app=(y=%.2f h=%.2f) ewma=(y=%.2f h=%.2f)",
			appRow.Y, appRow.H, ewmaRow.Y, ewmaRow.H)
	}

	// Regression: first columns (App / Node) must keep >= 100px width on default 900x660 viewports instead of collapsing behind fixed columns.
	tt.Frame()
	if cursorBox, ok := tt.Find("Cursor"); !ok || cursorBox.W < 30 {
		t.Fatalf("expected App first-column text 'Cursor' to remain visibly wide, ok=%v box=%+v", ok, cursorBox)
	}
	if jpBox, ok := tt.Find("JP-Tokyo-01"); !ok || jpBox.W < 50 {
		t.Fatalf("expected EWMA first-column text 'JP-Tokyo-01' to remain visibly wide, ok=%v box=%+v", ok, jpBox)
	}
}

// FailureMonitor surfaces an on-demand header anomaly pill when failures exist, opens a drawer with quick-fix actions, and hides cleanly when all failures are dismissed.
func TestDashboard_FailureMonitorQuickFix(t *testing.T) {
	a, tt, _ := newTestApp(t, nil)
	a.setActiveTab(TabDashboard)
	tt.Frame()

	// Zero unresolved failures: header anomaly pill stays absent.
	if err := tt.Click("btn-dash-open-failures"); err == nil {
		t.Fatalf("expected failure anomaly pill to be hidden when unresolved count is 0")
	}

	a.failureMonitor.Record(telemetry.FailureEvent{
		Category:       telemetry.FailureDirect,
		Target:         "registry.npmjs.org",
		Port:           443,
		OriginalAction: "direct",
		OriginalRule:   "大陆直连",
		Error:          errors.New("connection reset by peer"),
	})
	tt.Frame()

	// Clicking the header anomaly pill slides open the on-demand failure drawer.
	if err := tt.Click("btn-dash-open-failures"); err != nil {
		t.Fatalf("click failure anomaly pill: %v", err)
	}
	tt.Frame()
	tt.Advance(300 * time.Millisecond)

	if !a.dashboard.failureDrawerOpen.Peek() {
		t.Fatalf("expected dashboard failureDrawerOpen = true after clicking anomaly pill")
	}
	if !tt.HasText("registry.npmjs.org:443") {
		t.Fatalf("expected failure target registry.npmjs.org:443 inside failure drawer")
	}
	if err := tt.Click("btn-dash-fm-fix-registry.npmjs.org"); err != nil {
		t.Fatalf("click failure quick-fix chip: %v", err)
	}
	tt.Frame()
	tt.Advance(300 * time.Millisecond)

	if a.dashboard.failureDrawerOpen.Peek() {
		t.Fatalf("expected quick-fix click to close failure drawer")
	}
	if a.activeTabID() != TabRouting || !a.ruleEditor.open.Peek() || a.ruleEditor.domains.Peek() != "registry.npmjs.org" {
		t.Fatalf("expected quick-fix to open Routing rule editor for registry.npmjs.org, got tab=%v open=%v domains=%q",
			a.activeTabID(), a.ruleEditor.open.Peek(), a.ruleEditor.domains.Peek())
	}

	// Returning to Dashboard and clicking Dismiss All resolves all anomalies and removes the pill.
	a.ruleEditor.close()
	a.setActiveTab(TabDashboard)
	tt.Frame()
	tt.Advance(300 * time.Millisecond)

	if err := tt.Click("btn-dash-open-failures"); err != nil {
		t.Fatalf("re-open failure drawer: %v", err)
	}
	tt.Frame()
	tt.Advance(300 * time.Millisecond)

	if err := tt.Click("btn-dash-fm-dismiss-all"); err != nil {
		t.Fatalf("click dismiss all failures: %v", err)
	}
	tt.Frame()
	tt.Advance(300 * time.Millisecond)

	if a.dashboard.failureDrawerOpen.Peek() {
		t.Fatalf("expected Dismiss All to close failure drawer")
	}
	if got := len(a.failureMonitor.ListUnresolved()); got != 0 {
		t.Fatalf("expected 0 unresolved failures after Dismiss All, got %d", got)
	}
	if tt.Animating() || tt.FrameRequested() {
		t.Fatalf("expected idle Dashboard after dismissing failure drawer not to request extra frames")
	}
	assertGraphHealthy(t, tt)
}

// FailureMonitor drawer allows ignoring a single anomaly without dismissing sibling subdomains, and switches to All Clear once the last item is ignored.
func TestDashboard_FailureMonitorDismissSingle(t *testing.T) {
	a, tt, _ := newTestApp(t, nil)
	a.setActiveTab(TabDashboard)
	tt.Frame()

	a.failureMonitor.Record(telemetry.FailureEvent{
		Category:       telemetry.FailureDirect,
		Target:         "github.com",
		Port:           443,
		OriginalAction: "DIRECT",
		OriginalRule:   "大陆直连",
		Error:          errors.New("i/o timeout"),
	})
	a.failureMonitor.Record(telemetry.FailureEvent{
		Category:       telemetry.FailureDirect,
		Target:         "api.github.com",
		Port:           443,
		OriginalAction: "DIRECT",
		OriginalRule:   "大陆直连",
		Error:          errors.New("connection reset by peer"),
	})
	tt.Frame()

	if err := tt.Click("btn-dash-open-failures"); err != nil {
		t.Fatalf("open failure drawer: %v", err)
	}
	tt.Frame()
	tt.Advance(300 * time.Millisecond)

	if !tt.HasExactText("github.com:443") || !tt.HasExactText("api.github.com:443") {
		t.Fatalf("expected both failure targets inside failure drawer")
	}

	// Dismissing root domain github.com removes only that entry and leaves api.github.com intact.
	if err := tt.Click("btn-dash-fm-dismiss-github.com"); err != nil {
		t.Fatalf("click single dismiss for github.com: %v", err)
	}
	tt.Frame()

	if !a.dashboard.failureDrawerOpen.Peek() {
		t.Fatalf("expected drawer to stay open after dismissing a single anomaly")
	}
	if got := len(a.failureMonitor.ListUnresolved()); got != 1 {
		t.Fatalf("expected 1 unresolved failure remaining, got %d", got)
	}
	if tt.HasExactText("github.com:443") {
		t.Fatalf("expected github.com:443 to be removed from drawer")
	}
	if !tt.HasExactText("api.github.com:443") {
		t.Fatalf("expected api.github.com:443 to remain visible in drawer")
	}

	// Dismissing the last anomaly transitions the drawer to All Clear and removes the header anomaly pill.
	if err := tt.Click("btn-dash-fm-dismiss-api.github.com"); err != nil {
		t.Fatalf("click single dismiss for api.github.com: %v", err)
	}
	tt.Frame()

	if got := len(a.failureMonitor.ListUnresolved()); got != 0 {
		t.Fatalf("expected 0 unresolved failures after dismissing last item, got %d", got)
	}
	if !tt.HasText(a.catalog().DashboardFailureAllClear()) {
		t.Fatalf("expected All Clear badge after dismissing last failure")
	}
	if err := tt.Click("btn-dash-fm-dismiss-all"); err == nil {
		t.Fatalf("expected Dismiss All button to be hidden when unresolved count is 0")
	}

	if err := tt.Click(a.catalog().NodeDrawerClose()); err != nil {
		t.Fatalf("close failure drawer: %v", err)
	}
	tt.Frame()
	tt.Advance(300 * time.Millisecond)

	if err := tt.Click("btn-dash-open-failures"); err == nil {
		t.Fatalf("expected header anomaly pill to be hidden when 0 failures remain")
	}
	if tt.Animating() || tt.FrameRequested() {
		t.Fatalf("expected idle Dashboard after closing failure drawer not to request extra frames")
	}
	assertGraphHealthy(t, tt)
}

// Idle Dashboard views in both Light and Dark themes must not request unnecessary animation frames.
func TestDashboard_IdleFrameBudget(t *testing.T) {
	svcs := []config.Service{
		{ID: "svc-jp", Name: "JP-Tokyo-01", Protocol: config.ProtoNaive, Engine: config.EngineSidecar, Tags: []string{"AI"}, Listens: []string{"socks://127.0.0.1:0"}, Proxies: []string{"https://u:p@jp.example.com"}},
	}
	a, tt, _ := newTestApp(t, svcs)
	a.tracker.RecordDial("svc-jp", "api.openai.com", 45*time.Millisecond, nil)
	now := time.Date(2026, 11, 29, 12, 0, 0, 0, time.Local)
	a.traffic.SetClock(func() time.Time { return now })
	a.traffic.Sample(now)
	a.traffic.AddBytes("Cursor", "preset-ai-services", 1024*1024, 128*1024)
	a.traffic.Sample(now.Add(1 * time.Second))
	bumpRev(a.sig.telemetryRev)

	for _, appearance := range []string{appearanceLight, appearanceDark} {
		a.setAppearance(appearance)
		a.setActiveTab(TabDashboard)
		tt.Frame()
		tt.Advance(300 * time.Millisecond)
		if tt.Animating() || tt.FrameRequested() {
			t.Fatalf("expected idle Dashboard (%s) not to request extra frames", appearance)
		}
	}
	assertGraphHealthy(t, tt)
}

// Pure formatting helpers produce stable compact units and monograms for dashboard metrics.
func TestDashboard_Formatters(t *testing.T) {
	if got := formatBytesCompact(0); got != "0 B" {
		t.Errorf("formatBytesCompact(0) = %q", got)
	}
	if got := formatBytesCompact(1536 * 1024); got != "1.5 MB" {
		t.Errorf("formatBytesCompact(1.5MB) = %q", got)
	}
	if got := formatBytesCompact(uint64(106) * 1024 * 1024 * 1024 / 10); got != "10.60 GB" {
		t.Errorf("formatBytesCompact(10.6GB) = %q", got)
	}
	if got := formatRateCompact(0); got != "0 B/s" {
		t.Errorf("formatRateCompact(0) = %q", got)
	}
	if got := formatRateCompact(14.8 * 1024 * 1024); got != "14.8 MB/s" {
		t.Errorf("formatRateCompact(14.8MB/s) = %q", got)
	}
	if got := formatCompactInt(84210); got != "84,210" {
		t.Errorf("formatCompactInt(84210) = %q", got)
	}
	if got := appMonogram("Google Chrome"); got != "Go" {
		t.Errorf("appMonogram(Google Chrome) = %q", got)
	}
}

// Regression: Expanded topology fan-out curves previously divided viewport height evenly by N,
// misaligning curves from top-aligned scrollable rows and ignoring scroll offset.
func TestDashboard_FanoutTargetYAlignment(t *testing.T) {
	// 1. Collapsed mode: 4 rows (32px) + 1 stacked deck (37px total, button center 15.5px) in 185px body.
	// contentH = 128 + 37 = 165, remaining = 20 across 4 gaps => gap = 5px.
	collapsed := computeFanoutTargetYs(fanoutLayoutSpec{
		Expanded:     false,
		VisibleCount: 4,
		HasStack:     true,
		RowHeight:    dashCollapsedRowH,
		RowGap:       dashCollapsedRowGap,
		DeckTotalH:   dashDeckTotalH,
		DeckCenterY:  dashDeckBtnH * 0.5,
	}, 185)
	wantCollapsed := []float32{16, 53, 90, 127, 163.5}
	if len(collapsed) != len(wantCollapsed) {
		t.Fatalf("expected %d collapsed targets, got %d", len(wantCollapsed), len(collapsed))
	}
	for i, w := range wantCollapsed {
		if collapsed[i] != w {
			t.Errorf("collapsed target[%d] = %.2f, want %.2f", i, collapsed[i], w)
		}
	}

	// 2. Expanded mode (non-overflowing): 7 rows (contentH = 7*40 + 6*6 = 316px) inside a 400px body.
	// Rows center vertically with topOffset = (400 - 316)/2 = 42px so curves align symmetrically with Hub center.
	expandedCentered := computeFanoutTargetYs(fanoutLayoutSpec{
		Expanded:     true,
		VisibleCount: 7,
		RowHeight:    dashExpandedRowH,
		RowGap:       dashExpandedRowGap,
	}, 400)
	if len(expandedCentered) != 7 {
		t.Fatalf("expected 7 centered expanded targets, got %d", len(expandedCentered))
	}
	// First row center = 42 + 20 = 62; last row center = 42 + 6*46 + 20 = 338 (symmetric around 200).
	if expandedCentered[0] != 62 || expandedCentered[6] != 338 {
		t.Fatalf("expected symmetric centered expanded targets [62 .. 338], got %v", expandedCentered)
	}

	// 3. Expanded mode (scrollable overflow): 12 rows (contentH = 546px) inside a 300px viewport scrolled by 30px.
	expandedScrolled := computeFanoutTargetYs(fanoutLayoutSpec{
		Expanded:     true,
		VisibleCount: 12,
		RowHeight:    dashExpandedRowH,
		RowGap:       dashExpandedRowGap,
		ScrollY:      30,
	}, 300)
	if len(expandedScrolled) != 12 {
		t.Fatalf("expected 12 scrolled expanded targets, got %d", len(expandedScrolled))
	}
	// Row 0 center = 20 - 30 = -10; Row 1 center = 66 - 30 = 36; Row 6 center = 6*46 + 20 - 30 = 266.
	if expandedScrolled[0] != -10 || expandedScrolled[1] != 36 || expandedScrolled[6] != 266 {
		t.Fatalf("unexpected scrolled expanded targets with ScrollY=30: %v", expandedScrolled)
	}
}

// Deleting a custom rule preserves its last known display name in historical app traffic instead of showing a raw rule ID.
func TestDashboard_DeletedRulePreservesHistoricalLaneName(t *testing.T) {
	a, tt, _ := newTestApp(t, nil)
	customRule := routing.Rule{
		ID:           "rule-99",
		Name:         "公司内网 Git",
		Enabled:      true,
		DomainSuffix: []string{"git.corp.internal"},
		Action:       routing.RouteAction{Type: routing.ActionDirect},
	}
	a.updateRoutingRules(func(rules []routing.Rule) []routing.Rule {
		return append(rules, customRule)
	})
	a.refreshGatewaySnapshot()

	now := time.Date(2026, 11, 29, 12, 0, 0, 0, time.Local)
	a.traffic.SetClock(func() time.Time { return now })
	a.traffic.AddBytes("git", "rule-99", 8*1024*1024, 2*1024*1024)

	// Delete the custom rule from active routing rules.
	a.updateRoutingRules(func(rules []routing.Rule) []routing.Rule {
		return rules[:len(rules)-1]
	})
	a.refreshGatewaySnapshot()
	bumpRev(a.sig.telemetryRev)

	if got := a.dashboardLaneLabelByID("rule-99"); got != "公司内网 Git" {
		t.Fatalf("expected deleted rule to resolve cached name %q, got %q", "公司内网 Git", got)
	}

	a.setActiveTab(TabDashboard)
	tt.Frame()
	if !tt.HasText("公司内网 Git") || tt.HasText("rule-99") {
		t.Fatalf("expected dashboard app table to display cached rule name rather than raw ID, texts: %v", tt.Texts())
	}
}

// Nodes with WARP enabled or standalone WARP surface concise indicators on Dashboard lanes/pool (➔ WARP inline) and append specific WARP transport protocols inline on the Nodes list.
func TestDashboard_WarpNodeIndicatorsInLanesAndPool(t *testing.T) {
	svcs := []config.Service{
		{
			ID:            "svc-naive-warp",
			Name:          "JP-Tokyo-01",
			Protocol:      config.ProtoNaive,
			Engine:        config.EngineSidecar,
			EnableWARP:    true,
			SplitWarpNode: true,
			Tags:          []string{"AI"},
			Listens:       []string{"socks://127.0.0.1:0"},
			Proxies:       []string{"https://u:p@jp.example.com"},
		},
		{
			ID:            "svc-vless-warp",
			Name:          "SG-Edge-02",
			Protocol:      config.ProtoVLESS,
			Engine:        config.EngineSingBox,
			EnableWARP:    true,
			SplitWarpNode: true,
			Server:        "sg.example.com",
			ServerPort:    443,
		},
		{
			ID:       "svc-standalone-warp",
			Name:     "CF-Direct-01",
			Protocol: config.ProtoWARP,
			Engine:   config.EngineSingBox,
		},
		{
			ID:         "svc-plain",
			Name:       "US-Plain-03",
			Protocol:   config.ProtoVLESS,
			Engine:     config.EngineSingBox,
			Server:     "us.example.com",
			ServerPort: 443,
		},
	}

	a, tt, _ := newTestApp(t, svcs)
	for _, s := range svcs {
		a.mgr.SetStatus(s.ID, runner.Status{State: runner.StateRunning, Latency: 42 * time.Millisecond})
	}
	a.mgr.SetStatus(config.WarpCompanionID("svc-naive-warp"), runner.Status{State: runner.StateRunning, Latency: 38 * time.Millisecond})
	a.mgr.SetStatus(config.WarpCompanionID("svc-vless-warp"), runner.Status{State: runner.StateRunning, Latency: 55 * time.Millisecond})
	a.tracker.RecordProbe("svc-naive-warp", 38*time.Millisecond)
	a.tracker.RecordProbe("svc-vless-warp", 55*time.Millisecond)
	a.tracker.RecordProbe(config.WarpCompanionID("svc-naive-warp"), 38*time.Millisecond)
	a.tracker.RecordProbe(config.WarpCompanionID("svc-vless-warp"), 55*time.Millisecond)
	a.tracker.RecordProbe("svc-standalone-warp", 48*time.Millisecond)
	a.tracker.RecordProbe("svc-plain", 60*time.Millisecond)

	a.setRoutingRules([]routing.Rule{
		{
			ID:           "rule-ai",
			Name:         "AI Services",
			Enabled:      true,
			DomainSuffix: []string{"openai.com"},
			Action: routing.RouteAction{
				Type:    routing.ActionProxyPool,
				Targets: []routing.TargetRef{{Kind: routing.TargetNode, Value: config.WarpCompanionID("svc-naive-warp")}},
			},
		},
		{
			ID:           "rule-plain",
			Name:         "Plain Pool",
			Enabled:      true,
			DomainSuffix: []string{"example.org"},
			Action: routing.RouteAction{
				Type:    routing.ActionProxyPool,
				Targets: []routing.TargetRef{{Kind: routing.TargetNode, Value: "svc-plain"}},
			},
		},
		{
			ID:           "rule-warp-direct",
			Name:         "WARP Direct",
			Enabled:      true,
			DomainSuffix: []string{"cloudflare.com"},
			Action:       routing.RouteAction{Type: routing.ActionWarp},
		},
	})

	running := map[string]bool{
		"svc-naive-warp":                         true,
		config.WarpCompanionID("svc-naive-warp"): true,
		"svc-vless-warp":                         true,
		config.WarpCompanionID("svc-vless-warp"): true,
		"svc-standalone-warp":                    true,
		"svc-plain":                              true,
	}

	lanes := a.buildDashboardLanes(nil, running, 0, 0)
	byLane := make(map[string]dashboardLaneItem, len(lanes))
	for _, l := range lanes {
		byLane[l.ID] = l
	}
	if got := byLane["rule-ai"].PrimaryWarpBadge; got != "+WARP" {
		t.Fatalf("expected rule-ai PrimaryWarpBadge = +WARP, got %q", got)
	}
	if got := byLane["rule-plain"].PrimaryWarpBadge; got != "" {
		t.Fatalf("expected rule-plain PrimaryWarpBadge empty, got %q", got)
	}
	if got := byLane["rule-warp-direct"].PrimaryWarpBadge; got != "MASQUE" {
		t.Fatalf("expected rule-warp-direct PrimaryWarpBadge = MASQUE, got %q", got)
	}

	poolNodes := a.buildDashboardPoolNodes(running)
	byNode := make(map[string]dashboardPoolNodeItem, len(poolNodes))
	for _, n := range poolNodes {
		byNode[n.Service.ID] = n
	}
	if _, hasComp := byNode[config.WarpCompanionID("svc-naive-warp")]; hasComp {
		t.Fatalf("expected companion WARP node to stay excluded from PROXY_POOL poolNodes")
	}
	if byNode["svc-naive-warp"].WarpChained || byNode["svc-vless-warp"].WarpChained || byNode["svc-standalone-warp"].WarpChained || byNode["svc-plain"].WarpChained {
		t.Fatalf("expected pool nodes (direct proxies + standalone) to have WarpChained = false")
	}

	// Dashboard lanes keep "+WARP" badge while Nodes list shows both original nodes and companion WARP cards with transport protocols.
	a.publishStateSnapshot()
	a.syncRuntimeSignals()
	bumpRev(a.sig.telemetryRev)
	a.setActiveTab(TabDashboard)
	tt.Frame()
	tt.Advance(300 * time.Millisecond)

	if !tt.HasText("+WARP") {
		t.Fatalf("expected rendered dashboard lane to show '+WARP', texts: %v", tt.Texts())
	}
	if tt.HasText("WARP · MASQUE H2") || tt.HasText("WARP · WG") {
		t.Fatalf("expected dashboard proxy pool not to display verbose WARP transport protocols, texts: %v", tt.Texts())
	}
	if tt.Animating() || tt.FrameRequested() {
		t.Fatalf("expected idle dashboard with WARP indicators not to request extra frames")
	}

	// Nodes list displays both original nodes and companion WARP nodes with inline WARP transport protocols.
	a.setActiveTab(TabNodes)
	tt.Frame()
	tt.Advance(300 * time.Millisecond)

	for _, want := range []string{
		"JP-Tokyo-01",
		"JP-Tokyo-01 · WARP",
		"WARP · MASQUE H2 · Sing-Box",
		"SG-Edge-02 · WARP",
		"WARP · WG · Sing-Box",
		"WARP · MASQUE · Sing-Box",
	} {
		if !tt.HasText(want) {
			t.Fatalf("expected Nodes list to show %q, texts: %v", want, tt.Texts())
		}
	}
	if tt.Animating() || tt.FrameRequested() {
		t.Fatalf("expected idle Nodes list with inline WARP protocols not to request extra frames")
	}
}

// Sankey fan-out branches scale stroke weight and opacity by live throughput, while latency colors stay neutral within healthy trans-oceanic ranges.
func TestDashboard_SankeyBranchVisualsAndLatencySemantics(t *testing.T) {
	high := dashboardLaneItem{ID: "ai", DownloadBps: 500 * 1024, Status: laneStatusHealthy}
	low := dashboardLaneItem{ID: "direct", DownloadBps: 20 * 1024, IsDirect: true, Status: laneStatusHealthy}
	idle := dashboardLaneItem{ID: "idle", DownloadBps: 0, UploadBps: 0, Status: laneStatusHealthy}

	vHigh := computeFanoutBranchVisual(high, 500*1024, "")
	vLow := computeFanoutBranchVisual(low, 500*1024, "")
	vIdle := computeFanoutBranchVisual(idle, 500*1024, "")

	if !vHigh.Active || !vLow.Active || vIdle.Active {
		t.Fatalf("expected active flags (true, true, false), got (%v, %v, %v)", vHigh.Active, vLow.Active, vIdle.Active)
	}
	if !(vHigh.Width > vLow.Width && vLow.Width > vIdle.Width) {
		t.Fatalf("expected strictly decreasing widths high > low > idle, got %.2f, %.2f, %.2f", vHigh.Width, vLow.Width, vIdle.Width)
	}
	if !(vHigh.Alpha > vLow.Alpha && vLow.Alpha > vIdle.Alpha) {
		t.Fatalf("expected strictly decreasing alphas high > low > idle, got %.2f, %.2f, %.2f", vHigh.Alpha, vLow.Alpha, vIdle.Alpha)
	}

	// Selecting a lane highlights it and dims unselected lanes.
	vSel := computeFanoutBranchVisual(low, 500*1024, "direct")
	vDim := computeFanoutBranchVisual(high, 500*1024, "direct")
	if !(vSel.Alpha > vLow.Alpha && vDim.Alpha < vHigh.Alpha) {
		t.Fatalf("expected selection to boost selected branch and dim unselected branch")
	}

	// Latency color scale avoids red/green conflict on normal 491 ms trans-oceanic hops.
	if got := dashboardLatencyColor(491); got != pal.text {
		t.Fatalf("expected 491ms latency to use neutral pal.text, got %v", got)
	}
	if got := dashboardLatencyColor(750); got != pal.amberText {
		t.Fatalf("expected 750ms latency to use amberText, got %v", got)
	}
	if got := dashboardLatencyColor(1500); got != pal.redText {
		t.Fatalf("expected 1500ms latency to use redText, got %v", got)
	}
}

// EWMA formula help popover toggles from the compact '?' trigger, only running nodes appear in the pool table, and healthy rows omit redundant 'Healthy' labels while surfacing tripped circuits.
func TestDashboard_EwmaHelpPopoverAndQuietCircuitState(t *testing.T) {
	svcs := []config.Service{
		{ID: "svc-ok", Name: "JP-Healthy", Protocol: config.ProtoVLESS, Engine: config.EngineSingBox, Server: "jp.example.com", ServerPort: 443},
		{ID: "svc-trip", Name: "US-Tripped", Protocol: config.ProtoVLESS, Engine: config.EngineSingBox, Server: "us.example.com", ServerPort: 443},
		{ID: "svc-stopped", Name: "SG-Stopped", Protocol: config.ProtoVLESS, Engine: config.EngineSingBox, Server: "sg.example.com", ServerPort: 443},
	}
	a, tt, _ := newTestApp(t, svcs)
	a.mgr.SetStatus("svc-ok", runner.Status{State: runner.StateRunning, Latency: 420 * time.Millisecond})
	a.mgr.SetStatus("svc-trip", runner.Status{State: runner.StateRunning, Latency: 900 * time.Millisecond})
	a.tracker.RecordDial("svc-ok", "example.com", 420*time.Millisecond, nil)
	for i := 0; i < 5; i++ {
		a.tracker.RecordDial("svc-trip", "example.com", 0, errors.New("timeout"))
	}

	a.syncRuntimeSignals()
	bumpRev(a.sig.telemetryRev)
	a.setActiveTab(TabDashboard)
	tt.Frame()
	tt.Advance(300 * time.Millisecond)

	cat := a.catalog()
	if tt.HasText("SG-Stopped") {
		t.Fatalf("expected stopped node SG-Stopped to be excluded from active proxy pool table")
	}
	if !tt.HasText("JP-Healthy") || !tt.HasText("US-Tripped") {
		t.Fatalf("expected running nodes JP-Healthy and US-Tripped in proxy pool table")
	}
	if tt.HasText(cat.DashboardEwmaCircuitNormal()) {
		t.Fatalf("expected healthy pool rows to hide redundant %q circuit label", cat.DashboardEwmaCircuitNormal())
	}
	if !tt.HasText(cat.DashboardEwmaCircuitOpen()) {
		t.Fatalf("expected tripped pool row to show %q circuit badge", cat.DashboardEwmaCircuitOpen())
	}
	if tt.HasText(cat.DashboardEwmaFormula()) {
		t.Fatalf("expected EWMA formula to stay tucked inside help popover until clicked")
	}

	if err := tt.Click("btn-dash-ewma-help"); err != nil {
		t.Fatalf("click EWMA help button: %v", err)
	}
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	if !a.dashboard.ewmaHelpOpen.Peek() || !tt.HasText(cat.DashboardEwmaFormula()) {
		t.Fatalf("expected EWMA formula popover to open on '?' click, open=%v", a.dashboard.ewmaHelpOpen.Peek())
	}

	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	if a.dashboard.ewmaHelpOpen.Peek() {
		t.Fatalf("expected Escape to dismiss EWMA help popover")
	}

	// Stopping all nodes switches the pool table to the distinct 'no active nodes running' state with a Nodes shortcut.
	a.mgr.SetStatus("svc-ok", runner.Status{State: runner.StateStopped})
	a.mgr.SetStatus("svc-trip", runner.Status{State: runner.StateStopped})
	a.syncRuntimeSignals()
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	if !tt.HasText(cat.DashboardEwmaEmptyRunning()) {
		t.Fatalf("expected empty-running message %q when configured nodes are all stopped", cat.DashboardEwmaEmptyRunning())
	}
	if tt.Animating() || tt.FrameRequested() {
		t.Fatalf("expected idle Dashboard after stopping all pool nodes not to request extra frames")
	}
	assertGraphHealthy(t, tt)
}

// Overview App Traffic caps displayed rows at Top 10 and Full Stats navigates to Insights Traffic Statistics with the selected time range preserved.
func TestDashboard_AppTrafficTop10CapAndFullStatsLink(t *testing.T) {
	a, tt, _ := newTestApp(t, nil)
	day0 := time.Date(2026, 11, 29, 15, 0, 0, 0, time.Local)
	cur := day0
	a.traffic.SetClock(func() time.Time { return cur })

	// 4 days ago: WeeklyOnlyApp appears only in 7d/30d.
	cur = day0.AddDate(0, 0, -4)
	a.traffic.AddBytesWithTarget("WeeklyOnlyApp", "preset-streaming", "media.example.com", 50*1024*1024, 1*1024*1024)

	// Today: 12 distinct apps with strictly decreasing totals so App-01..App-10 are Top 10 and App-11/App-12 are capped.
	cur = day0
	for i := 1; i <= 12; i++ {
		dl := uint64((13 - i) * 1024 * 1024)
		a.traffic.AddBytesWithTarget(fmt.Sprintf("App-%02d", i), "preset-gfw", fmt.Sprintf("host%02d.example.com", i), dl, 1024)
	}
	bumpRev(a.sig.telemetryRev)

	a.setActiveTab(TabDashboard)
	tt.Frame()
	tt.Advance(300 * time.Millisecond)

	if !tt.HasText("App-01") || !tt.HasText("App-10") {
		t.Fatalf("expected Top 10 apps App-01..App-10 in Overview card")
	}
	if tt.HasText("App-11") || tt.HasText("App-12") {
		t.Fatalf("expected Overview App Traffic card to cap display at Top 10, hiding App-11 and App-12")
	}

	// Clicking Full Stats → opens Insights Traffic Statistics with Today's full app list (including ranks beyond Top 10).
	if err := tt.Click("btn-dash-full-traffic-stats"); err != nil {
		t.Fatalf("click btn-dash-full-traffic-stats: %v", err)
	}
	tt.Frame()
	tt.Advance(300 * time.Millisecond)

	if a.activeTabID() != TabInsights || a.insights.subTab.Peek() != 1 || a.insights.trafficRange.Peek() != 0 {
		t.Fatalf("expected Full Stats link to open TabInsights Traffic sub-tab on Today range, got tab=%v sub=%d range=%d",
			a.activeTabID(), a.insights.subTab.Peek(), a.insights.trafficRange.Peek())
	}
	if !tt.HasText("App-12") {
		t.Fatalf("expected Insights Traffic Statistics to display full Today app list including App-12")
	}
	if tt.Animating() || tt.FrameRequested() {
		t.Fatalf("expected idle Insights Traffic Statistics after navigation not to request extra frames")
	}
	assertGraphHealthy(t, tt)
}

// Live telemetry updates on Dashboard mutate lane, app, and EWMA metrics in place with zero row recreations; regression for ui.For receiving mutable struct slices.
func TestDashboard_TelemetryTickReusesRowsWithoutRemake(t *testing.T) {
	svcs := []config.Service{
		{ID: "svc-jp", Name: "Tokyo-01", Protocol: config.ProtoNaive, Engine: config.EngineSingBox, Server: "198.51.100.1", ServerPort: 443},
		{ID: "svc-sg", Name: "Singapore-01", Protocol: config.ProtoNaive, Engine: config.EngineSingBox, Server: "198.51.100.2", ServerPort: 443},
	}
	a, tt, _ := newTestApp(t, svcs)
	a.mgr.SetStatus("svc-jp", runner.Status{State: runner.StateRunning})
	a.mgr.SetStatus("svc-sg", runner.Status{State: runner.StateRunning})
	a.tracker.RecordProbe("svc-jp", 42*time.Millisecond)
	a.tracker.RecordProbe("svc-sg", 88*time.Millisecond)
	a.traffic.AddBytesWithTarget("Chrome", "preset-gfw", "example.com", 2*1024*1024, 256*1024)
	a.traffic.AddBytesWithTarget("Slack", "preset-ai-services", "api.openai.com", 1024*1024, 128*1024)
	a.syncRuntimeSignals()
	a.setActiveTab(TabDashboard)
	tt.Frame()
	tt.Advance(300 * time.Millisecond)

	before := tt.Stats()
	remakesBefore := len(tt.Remakes())

	// Mutate bytes and latencies under the exact same lane/app/node keys and bump telemetryRev.
	a.traffic.AddBytesWithTarget("Chrome", "preset-gfw", "example.com", 5*1024*1024, 512*1024)
	a.tracker.RecordProbe("svc-jp", 65*time.Millisecond)
	a.bumpTelemetrySignals()
	tt.Frame()

	after := tt.Stats()
	if delta := after.Made - before.Made; delta != 0 {
		t.Fatalf("expected 0 nodes recreated on Dashboard telemetry tick with unchanged keys, got %d", delta)
	}
	for _, r := range tt.Remakes()[remakesBefore:] {
		if r.Remade() {
			t.Errorf("Dashboard telemetry tick triggered unexpected Dynamic remake at %s (%s)", r.At, r.Cause)
		}
	}
	if !tt.HasText("7.8 MB") {
		t.Fatalf("expected updated Chrome traffic total (7.8 MB) to render in place, texts: %v", tt.Texts())
	}
	assertGraphHealthy(t, tt)
}

// Enabling or disabling Gateway Allow LAN updates Overview's Inbound Hub badge and listening address across traffic modes; regression for dashboardGatewayAddr always normalizing to 127.0.0.1 and ignoring gatewayAllowLAN.
func TestDashboard_GatewayAllowLANUpdatesInboundHub(t *testing.T) {
	a, tt, _ := newTestApp(t, nil)
	port := freeLocalPort(t)
	a.setGatewayEnabled(true)
	a.setGatewayPort(port)
	a.commitGateway()
	if err := a.startGateway(); err != nil {
		t.Fatalf("startGateway initial: %v", err)
	}
	defer a.stopGateway()

	cat := a.catalog()
	a.setActiveTab(TabDashboard)
	tt.Frame()
	tt.Advance(300 * time.Millisecond)

	wantLoopback := fmt.Sprintf("Loopback · 127.0.0.1:%d", port)
	if !tt.HasText(wantLoopback) {
		t.Fatalf("expected initial Overview hub subtitle %q, texts: %v", wantLoopback, tt.Texts())
	}
	if slices.Contains(tt.Texts(), cat.GatewayLANBadge()) {
		t.Fatalf("did not expect LAN badge %q when Allow LAN is disabled, texts: %v", cat.GatewayLANBadge(), tt.Texts())
	}

	// Enable Allow LAN via Settings -> Gateway switch and return to Overview.
	a.setActiveTab(TabSettings)
	a.setSettingsSubTab(1)
	tt.Resize(960, 1400)
	tt.Frame()

	sw, ok := tt.AccessByRole(ui.RoleSwitch, cat.GatewayAllowLANLabel())
	if !ok {
		t.Fatalf("expected Allow LAN switch with label %q in Settings", cat.GatewayAllowLANLabel())
	}
	tt.ClickAt(ui.Point{X: sw.Bounds.X + sw.Bounds.W/2, Y: sw.Bounds.Y + sw.Bounds.H/2})
	tt.Frame()

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if gw := a.getGateway(); gw != nil {
			if host, _, err := net.SplitHostPort(gw.Addr()); err == nil && (host == "::" || host == "0.0.0.0") {
				break
			}
		}
		time.Sleep(15 * time.Millisecond)
	}
	gw := a.getGateway()
	if gw == nil {
		t.Fatalf("expected gateway running after enabling Allow LAN")
	}
	host, _, err := net.SplitHostPort(gw.Addr())
	if err != nil || (host != "::" && host != "0.0.0.0") {
		t.Fatalf("expected wildcard gateway bind after enabling Allow LAN, got %q", gw.Addr())
	}

	a.setActiveTab(TabDashboard)
	tt.Resize(960, 720)
	tt.Frame()
	tt.Advance(300 * time.Millisecond)

	wantLANPort := "LAN · " + gw.Addr()
	if !tt.HasText(wantLANPort) {
		t.Fatalf("expected Overview hub subtitle %q after enabling Allow LAN, texts: %v", wantLANPort, tt.Texts())
	}
	if tt.HasText(wantLoopback) {
		t.Fatalf("did not expect loopback subtitle %q when Allow LAN is enabled", wantLoopback)
	}
	if !slices.Contains(tt.Texts(), cat.GatewayLANBadge()) {
		t.Fatalf("expected LAN badge %q on Overview hub when Allow LAN is enabled, texts: %v", cat.GatewayLANBadge(), tt.Texts())
	}

	// Verify sysproxy and tun modes also display the wildcard gateway address rather than 127.0.0.1.
	a.sig.trafficMode.Set("sysproxy")
	tt.Frame()
	wantLANSysProxy := "SysProxy · " + gw.Addr()
	if !tt.HasText(wantLANSysProxy) {
		t.Fatalf("expected Overview hub subtitle %q in sysproxy mode, texts: %v", wantLANSysProxy, tt.Texts())
	}

	a.sig.trafficMode.Set("tun")
	tt.Frame()
	wantLANTun := a.tunInterfaceName() + " · " + gw.Addr()
	if !tt.HasText(wantLANTun) {
		t.Fatalf("expected Overview hub subtitle %q in tun mode, texts: %v", wantLANTun, tt.Texts())
	}

	// Verify stopped gateway with Allow LAN enabled falls back to wildcard 0.0.0.0:<port>, not 127.0.0.1.
	a.sig.trafficMode.Set("port")
	a.stopGateway()
	tt.Frame()
	wantStoppedLAN := fmt.Sprintf("LAN · 0.0.0.0:%d", port)
	if !tt.HasText(wantStoppedLAN) {
		t.Fatalf("expected stopped Overview hub subtitle %q with Allow LAN enabled, texts: %v", wantStoppedLAN, tt.Texts())
	}

	// Turning Allow LAN back off restores loopback subtitle and hides the LAN badge immediately.
	a.setGatewayAllowLAN(false)
	a.commitGateway()
	tt.Frame()
	tt.Advance(300 * time.Millisecond)

	if !tt.HasText(wantLoopback) {
		t.Fatalf("expected Overview hub subtitle %q after disabling Allow LAN, texts: %v", wantLoopback, tt.Texts())
	}
	if slices.Contains(tt.Texts(), cat.GatewayLANBadge()) {
		t.Fatalf("expected LAN badge %q hidden after disabling Allow LAN, texts: %v", cat.GatewayLANBadge(), tt.Texts())
	}
	if tt.Animating() || tt.FrameRequested() {
		t.Fatalf("expected idle Overview not to request extra frames")
	}
	assertGraphHealthy(t, tt)
}

// Overview routing topology lanes hide speed and today's traffic columns on narrow windows and restore them progressively as width grows, across both collapsed and expanded views.
func TestDashboard_TopologyLanesHideSpeedAndTrafficWhenNarrow(t *testing.T) {
	svcs := []config.Service{
		{
			ID:       "svc-jp",
			Name:     "JP-Tokyo-01",
			Protocol: config.ProtoNaive,
			Engine:   config.EngineSidecar,
			Tags:     []string{"AI", "GFW"},
			Listens:  []string{"socks://127.0.0.1:0"},
			Proxies:  []string{"https://u:p@jp.example.com"},
		},
	}

	a, tt, _ := newTestApp(t, svcs)
	// Add extra rules so the stacked deck row is also rendered and verified.
	a.updateRoutingRules(func(rules []routing.Rule) []routing.Rule {
		return append(rules,
			routing.Rule{ID: "custom-github", Name: "GitHub", Enabled: true, DomainSuffix: []string{"github.com"}, Action: routing.RouteAction{Type: routing.ActionProxyPool}},
			routing.Rule{ID: "custom-steam", Name: "Steam", Enabled: true, DomainSuffix: []string{"steampowered.com"}, Action: routing.RouteAction{Type: routing.ActionProxyPool}},
		)
	})
	a.publishStateSnapshot()
	a.tracker.RecordProbe("svc-jp", 46*time.Millisecond)

	now := time.Date(2026, 11, 29, 12, 0, 0, 0, time.Local)
	a.traffic.SetClock(func() time.Time { return now })
	a.traffic.Sample(now)
	a.traffic.AddBytes("Cursor", "preset-ai-services", 4*1024*1024, 512*1024)
	a.traffic.AddBytes("Steam", "custom-steam", 2*1024*1024, 256*1024)
	a.traffic.Sample(now.Add(1 * time.Second))
	bumpRev(a.sig.telemetryRev)

	a.setActiveTab(TabDashboard)
	settle := func() {
		tt.Frame()
		tt.Advance(300 * time.Millisecond)
	}
	assertLaneCols := func(ctx string, wantSpeed, wantTraffic bool) {
		t.Helper()
		_, hasSpeed := tt.Find("dash-lane-speed-preset-ai-services")
		_, hasTraffic := tt.Find("dash-lane-traffic-preset-ai-services")
		_, hasStackSpeed := tt.Find("dash-stacked-speed")
		_, hasStackTraffic := tt.Find("dash-stacked-traffic")
		if hasSpeed != wantSpeed || hasStackSpeed != wantSpeed {
			t.Fatalf("%s: expected showSpeed=%v (lane=%v, stacked=%v)", ctx, wantSpeed, hasSpeed, hasStackSpeed)
		}
		if hasTraffic != wantTraffic || hasStackTraffic != wantTraffic {
			t.Fatalf("%s: expected showTraffic=%v (lane=%v, stacked=%v)", ctx, wantTraffic, hasTraffic, hasStackTraffic)
		}
	}

	// Narrow (default 900px and minimum 720px with expanded sidebar): hide both speed and traffic.
	tt.Resize(900, 660)
	settle()
	assertLaneCols("900px expanded sidebar", false, false)

	tt.Resize(720, 660)
	settle()
	assertLaneCols("720px expanded sidebar", false, false)
	if _, ok := tt.Find("dash-lane-preset-ai-services"); !ok {
		t.Fatalf("expected lane row to remain rendered at 720px")
	}

	// Medium width (1100px with expanded sidebar): speed fits, traffic stays hidden.
	tt.Resize(1100, 660)
	settle()
	assertLaneCols("1100px expanded sidebar", true, false)

	// Wide window (1280px with expanded sidebar): both speed and traffic are visible.
	tt.Resize(1280, 660)
	settle()
	assertLaneCols("1280px expanded sidebar", true, true)

	// Expanded topology overlay also follows window width responsively.
	if err := tt.Click("btn-dash-unstack"); err != nil {
		t.Fatalf("click stacked deck unstack button: %v", err)
	}
	settle()
	if _, ok := tt.Find("dash-lane-exp-speed-preset-ai-services"); !ok {
		t.Fatalf("expected expanded lane speed column visible at 1280px")
	}
	if _, ok := tt.Find("dash-lane-exp-traffic-preset-ai-services"); !ok {
		t.Fatalf("expected expanded lane traffic column visible at 1280px")
	}

	tt.Resize(900, 660)
	settle()
	if _, ok := tt.Find("dash-lane-exp-speed-preset-ai-services"); ok {
		t.Fatalf("expected expanded lane speed column hidden at 900px")
	}
	if _, ok := tt.Find("dash-lane-exp-traffic-preset-ai-services"); ok {
		t.Fatalf("expected expanded lane traffic column hidden at 900px")
	}

	tt.Key(0, ui.KeyEscape)
	settle()
	assertLaneCols("900px after closing expanded overlay", false, false)

	// Collapsing the sidebar at 900px frees enough width to reveal speed while keeping traffic hidden.
	a.sig.sidebarCollapsed.Set(true)
	tt.Advance(800 * time.Millisecond)
	tt.Frame()
	assertLaneCols("900px collapsed sidebar", true, false)

	if tt.Animating() || tt.FrameRequested() {
		t.Fatalf("expected idle Overview not to request extra frames after responsive resizes")
	}
	assertGraphHealthy(t, tt)
}

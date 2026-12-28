package app

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"naive-client/internal/config"
	"naive-client/internal/runner"
)

// Verifies search input filtering, Escape clearing, running-only toggle, and ResetFilters empty state recovery.
func TestNodesRedesign_SearchRunningOnlyAndResetFilters(t *testing.T) {
	svcs := []config.Service{
		{
			ID:       "svc-hk",
			Name:     "HK-Edge-01",
			Protocol: config.ProtoVLESS,
			Engine:   config.EngineSingBox,
			Server:   "hk01.edge.net",
			Tags:     []string{"HK", "Streaming"},
		},
		{
			ID:       "svc-jp",
			Name:     "JP-Tokyo-Naive",
			Protocol: config.ProtoNaive,
			Engine:   config.EngineSidecar,
			Proxies:  []string{"https://user:pass@jp.example.com:443"},
			Tags:     []string{"AI"},
		},
		{
			ID:       "svc-us",
			Name:     "US-LosAngeles",
			Protocol: config.ProtoTrojan,
			Engine:   config.EngineSingBox,
			Server:   "la.example.net",
			Tags:     []string{"US"},
		},
	}

	a, tt, _ := newTestApp(t, svcs)
	a.mgr.SetStatus("svc-hk", runner.Status{State: runner.StateRunning, Latency: 42 * time.Millisecond})
	a.mgr.SetStatus("svc-jp", runner.Status{State: runner.StateRunning, Latency: 88 * time.Millisecond})
	tt.Frame()

	cat := a.catalog()

	if !tt.HasText(cat.NodesRunningSummary(2, 3)) {
		t.Fatalf("expected running summary %q, got texts: %v", cat.NodesRunningSummary(2, 3), tt.Texts())
	}

	if err := tt.Click(cat.SearchPlaceholder()); err != nil {
		t.Fatalf("click search field: %v", err)
	}
	tt.Type("jp.example")
	tt.Frame()
	if !tt.HasText("JP-Tokyo-Naive") || tt.HasText("HK-Edge-01") || tt.HasText("US-LosAngeles") {
		t.Fatalf("expected only JP-Tokyo-Naive after host search, got texts: %v", tt.Texts())
	}

	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if !tt.HasText("HK-Edge-01") || !tt.HasText("US-LosAngeles") {
		t.Fatalf("expected all nodes restored after clearing search, got texts: %v", tt.Texts())
	}

	if err := tt.Click(cat.FilterOnlyRunning()); err != nil {
		t.Fatalf("click FilterOnlyRunning: %v", err)
	}
	tt.Frame()
	if !tt.HasText("HK-Edge-01") || !tt.HasText("JP-Tokyo-Naive") || tt.HasText("US-LosAngeles") {
		t.Fatalf("expected only running nodes when FilterOnlyRunning is checked, got texts: %v", tt.Texts())
	}

	if err := tt.Click(cat.SearchPlaceholder()); err != nil {
		t.Fatalf("click search field: %v", err)
	}
	tt.Type("nonexistent-node")
	tt.Frame()
	if !tt.HasText(cat.EmptyFilteredNodes()) {
		t.Fatalf("expected empty filtered state %q, got texts: %v", cat.EmptyFilteredNodes(), tt.Texts())
	}
	if err := tt.Click(cat.ResetFilters()); err != nil {
		t.Fatalf("click ResetFilters: %v", err)
	}
	tt.Frame()
	if !tt.HasText("HK-Edge-01") || !tt.HasText("JP-Tokyo-Naive") || !tt.HasText("US-LosAngeles") {
		t.Fatalf("expected all nodes restored after ResetFilters, got texts: %v", tt.Texts())
	}
	assertGraphHealthy(t, tt)
}

// Verifies row Switch toggling, overflow menu cloning, details opening, and builtin WARP delete guard.
func TestNodesRedesign_SwitchToggleAndOverflowMenuActions(t *testing.T) {
	p1 := freeLocalPort(t)
	svcs := []config.Service{
		{
			ID:        "svc-1",
			Name:      "HK-Primary",
			Protocol:  config.ProtoNaive,
			Engine:    config.EngineSidecar,
			AutoStart: true,
			Listens:   []string{fmt.Sprintf("socks://127.0.0.1:%d", p1)},
			Proxies:   []string{"https://alice:secret@hk.example.com:443"},
			Tags:      []string{"HK", "AI", "Backup"},
		},
	}

	a, tt, _ := newTestApp(t, svcs)
	a.setCnDirectWarpEnabled(true)
	tt.Frame()

	if !tt.HasText("+1") {
		t.Fatalf("expected '+1' overflow tag pill when node has 3 tags, got texts: %v", tt.Texts())
	}

	if err := tt.Click("toggle-node-svc-1"); err != nil {
		t.Fatalf("click row switch: %v", err)
	}
	if !waitForUI(t, a, tt, 2*time.Second, func() bool {
		return a.mgr.StatusOf("svc-1").State == runner.StateRunning
	}) {
		t.Fatalf("expected svc-1 to start via Switch toggle")
	}
	if a.drawers.nodeID.Peek() != "" {
		t.Fatalf("clicking row Switch must not open details drawer, got %q", a.drawers.nodeID.Peek())
	}

	cat := a.catalog()
	if err := tt.Click(cat.MoreActionsForNode("HK-Primary")); err != nil {
		t.Fatalf("open overflow menu: %v", err)
	}
	tt.Frame()
	if err := tt.Click(cat.ActionClone()); err != nil {
		t.Fatalf("click Clone: %v", err)
	}
	tt.Frame()
	gotSvcs := a.servicesSnapshot()
	if len(gotSvcs) != 3 {
		t.Fatalf("expected 3 services after clone, got %d", len(gotSvcs))
	}
	cloned := gotSvcs[2]
	if cloned.Name != cat.ClonedNodeName("HK-Primary") {
		t.Fatalf("expected cloned name %q, got %q", cat.ClonedNodeName("HK-Primary"), cloned.Name)
	}
	if cloned.PrimaryListen() == svcs[0].PrimaryListen() {
		t.Fatalf("expected cloned static sidecar port to differ from original %q", svcs[0].PrimaryListen())
	}
	if cloned.AutoStart {
		t.Fatalf("expected cloned node to start disabled (AutoStart=false)")
	}

	if err := tt.Click(cat.MoreActionsForNode("HK-Primary")); err != nil {
		t.Fatalf("open overflow menu: %v", err)
	}
	tt.Frame()
	if err := tt.Click(cat.ActionDetailsTelemetry()); err != nil {
		t.Fatalf("click Details & Telemetry: %v", err)
	}
	tt.Frame()
	if a.drawers.nodeID.Peek() != "svc-1" {
		t.Fatalf("expected activeNodeDrawerID 'svc-1', got %q", a.drawers.nodeID.Peek())
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()

	if err := tt.Click(cat.MoreActionsForNode("Cloudflare WARP")); err != nil {
		t.Fatalf("open builtin warp overflow menu: %v", err)
	}
	tt.Frame()
	_ = tt.Click(cat.ActionDeleteNode())
	tt.Frame()
	if a.deleteDlg.visible.Peek() {
		t.Fatalf("expected Delete Node to remain disabled for builtin WARP node")
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()

	if err := tt.Click(cat.MoreActionsForNode("HK-Primary")); err != nil {
		t.Fatalf("open HK-Primary overflow menu: %v", err)
	}
	tt.Frame()
	if err := tt.Click(cat.ActionDeleteNode()); err != nil {
		t.Fatalf("click Delete Node on HK-Primary: %v", err)
	}
	tt.Frame()
	if !a.deleteDlg.visible.Peek() || a.deleteDlg.target.Peek().SvcID != "svc-1" {
		t.Fatalf("expected delete dialog open for svc-1, got open=%v id=%q", a.deleteDlg.visible.Peek(), a.deleteDlg.target.Peek().SvcID)
	}
	assertGraphHealthy(t, tt)
}

// Verifies contextual inline Logs buttons appear only on error and unhealthy strips and open the log drawer.
func TestNodesRedesign_ContextualLogsOnErrorAndUnhealthyStrips(t *testing.T) {
	svcs := []config.Service{
		{
			ID:       "svc-healthy",
			Name:     "Healthy-Node",
			Protocol: config.ProtoVLESS,
			Engine:   config.EngineSingBox,
			Server:   "ok.example.com",
		},
		{
			ID:       "svc-err",
			Name:     "Err-Node",
			Protocol: config.ProtoVLESS,
			Engine:   config.EngineSingBox,
			Server:   "err.example.com",
		},
		{
			ID:       "svc-unhealthy",
			Name:     "Warn-Node",
			Protocol: config.ProtoVLESS,
			Engine:   config.EngineSingBox,
			Server:   "warn.example.com",
		},
	}

	a, tt, _ := newTestApp(t, svcs)
	cat := a.catalog()

	if _, ok := tt.Find("btn-error-logs-svc-err"); ok {
		t.Fatalf("did not expect inline error Logs button on healthy rows")
	}
	if _, ok := tt.Find("btn-unhealthy-logs-svc-unhealthy"); ok {
		t.Fatalf("did not expect inline unhealthy Logs button on healthy rows")
	}

	a.mgr.SetError("svc-err", "dial tcp: connection refused")
	tt.Frame()
	if err := tt.Click("btn-error-logs-svc-err"); err != nil {
		t.Fatalf("click contextual Logs button on error strip: %v", err)
	}
	tt.Frame()
	if a.logs.drawerID.Peek() != "svc-err" {
		t.Fatalf("expected log drawer to open for 'svc-err', got %q", a.logs.drawerID.Peek())
	}
	a.dismissLogDrawer()
	a.mgr.SetStatus("svc-err", runner.Status{State: runner.StateStopped})
	tt.Advance(300 * time.Millisecond)

	a.mgr.SetStatus("svc-unhealthy", runner.Status{
		State:      runner.StateRunning,
		ProbeError: "timeout reaching probe target",
	})
	tt.Frame()
	if _, ok := tt.Find(cat.StatusUnhealthy()); ok {
		t.Fatalf("did not expect single transient ProbeError to mark non-WARP node unhealthy before circuit trips")
	}
	a.tracker.RecordProbeFailureReason("svc-unhealthy", "timeout reaching probe target")
	a.tracker.RecordProbeFailureReason("svc-unhealthy", "timeout reaching probe target")
	a.tracker.RecordProbeFailureReason("svc-unhealthy", "timeout reaching probe target")
	a.bumpTelemetrySignals()
	tt.Frame()
	if err := tt.Click("btn-unhealthy-logs-svc-unhealthy"); err != nil {
		t.Fatalf("click contextual Logs button on unhealthy strip: %v", err)
	}
	tt.Frame()
	if a.logs.drawerID.Peek() != "svc-unhealthy" {
		t.Fatalf("expected log drawer to open for 'svc-unhealthy', got %q", a.logs.drawerID.Peek())
	}
	assertGraphHealthy(t, tt)
}

// Verifies latency priority switches from probe RTT to EWMA when sampled and exposes breakdown tooltip.
func TestNodesRedesign_EffectiveLatencyPriorityAndTooltip(t *testing.T) {
	svc := config.Service{
		ID:                  "svc-lat",
		Name:                "Latency-Node",
		Protocol:            config.ProtoVLESS,
		Engine:              config.EngineSingBox,
		Server:              "lat.example.com",
		AutoStart:           true,
		InsecureConcurrency: 4,
		NoPostQuantum:       true,
	}

	a, tt, _ := newTestApp(t, []config.Service{svc})
	a.mgr.SetStatus(svc.ID, runner.Status{
		State:   runner.StateRunning,
		Latency: 95 * time.Millisecond,
	})
	tt.Frame()

	cat := a.catalog()
	r, ok := tt.Find("95 ms")
	if !ok {
		t.Fatalf("expected probe latency '95 ms', got texts: %v", tt.Texts())
	}
	tt.MoveTo(ui.Point{X: r.X + r.W/2, Y: r.Y + r.H/2})
	tt.Advance(time.Second)
	if !tt.HasText(cat.LatencyTooltipProbe(95)) {
		t.Fatalf("expected tooltip %q, got texts: %v", cat.LatencyTooltipProbe(95), tt.Texts())
	}

	tt.MoveTo(ui.Point{X: 0, Y: 0})
	tt.Advance(time.Second)
	a.tracker.RecordDial(svc.ID, "example.com", 48*time.Millisecond, nil)
	a.bumpTelemetrySignals()
	tt.Frame()
	r, ok = tt.Find("48 ms")
	if !ok {
		t.Fatalf("expected effective EWMA latency '48 ms', got texts: %v", tt.Texts())
	}
	if _, found := tt.Find("95 ms"); found {
		t.Fatalf("expected single effective latency on row rather than duplicate '95 ms' label")
	}
	tt.MoveTo(ui.Point{X: r.X + r.W/2, Y: r.Y + r.H/2})
	tt.Advance(time.Second)
	if !tt.HasText(cat.LatencyTooltipBoth(48, 95)) {
		t.Fatalf("expected combined breakdown tooltip %q, got texts: %v", cat.LatencyTooltipBoth(48, 95), tt.Texts())
	}
	assertGraphHealthy(t, tt)
}

// Verifies node details drawer telemetry help popover, collapsible JSON preview, idle budget, and header switch.
func TestNodeDetailsDrawer_TelemetryHelpCollapsibleJSONAndHeaderSwitch(t *testing.T) {
	svc := config.Service{
		ID:         "svc-details",
		Name:       "HK-Edge-01",
		Protocol:   config.ProtoVLESS,
		Engine:     config.EngineSingBox,
		AutoStart:  true,
		Server:     "hk01.edge.net",
		ServerPort: 443,
		UUID:       "11111111-2222-3333-4444-555555555555",
		Security:   "tls",
		Tags:       []string{"HK", "Streaming", "Fast"},
	}

	a, tt, _ := newTestApp(t, []config.Service{svc})
	tt.Resize(1000, 760)
	a.setGatewayPort(freeLocalPort(t))
	a.commitGateway()
	if err := a.mgr.Start(svc); err != nil {
		t.Fatalf("start sing-box service: %v", err)
	}
	a.mgr.SetStatus(svc.ID, runner.Status{State: runner.StateRunning, Latency: 95 * time.Millisecond})
	a.tracker.RecordDial(svc.ID, "example.com", 48*time.Millisecond, nil)
	a.bumpTelemetrySignals()
	tt.Frame()

	cat := a.catalog()

	if err := tt.Click("HK-Edge-01"); err != nil {
		t.Fatalf("click node card: %v", err)
	}
	tt.Advance(300 * time.Millisecond)
	if a.drawers.nodeID.Peek() != svc.ID {
		t.Fatalf("expected activeNodeDrawerID=%q, got %q", svc.ID, a.drawers.nodeID.Peek())
	}

	if !tt.HasText("48 ms") || !tt.HasText("95 ms") {
		t.Fatalf("expected both EWMA '48 ms' and RTT '95 ms' in drawer telemetry, got texts: %v", tt.Texts())
	}
	if tt.HasText(cat.NodeDrawerProbeLatencyDesc()) {
		t.Fatalf("did not expect telemetry formula explanation inline before opening help popover")
	}
	if tt.HasText(`"server": "hk01.edge.net"`) {
		t.Fatalf("did not expect raw sing-box JSON body expanded by default")
	}

	if err := tt.Click(cat.NodeDrawerMetricsHelpButton()); err != nil {
		t.Fatalf("click telemetry help button: %v", err)
	}
	tt.Advance(250 * time.Millisecond)
	if !a.drawers.nodeHelpOpen.Peek() || !tt.HasText(cat.NodeDrawerProbeLatencyDesc()) {
		t.Fatalf("expected telemetry help popover open with formula explanations")
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if a.drawers.nodeHelpOpen.Peek() {
		t.Fatalf("expected first Esc to close telemetry help popover")
	}
	if a.drawers.nodeID.Peek() != svc.ID {
		t.Fatalf("expected details drawer to stay open after closing help popover via Esc")
	}

	if err := tt.Click(cat.PreviewSingBoxJSON()); err != nil {
		t.Fatalf("click collapsible JSON trigger: %v", err)
	}
	tt.Advance(250 * time.Millisecond)
	if !a.drawers.nodeJSONOpen.Peek() || !tt.HasText(`"type": "vless"`) {
		t.Fatalf("expected collapsible JSON preview to expand, open=%v texts=%v", a.drawers.nodeJSONOpen.Peek(), tt.Texts())
	}
	tt.Advance(500 * time.Millisecond)
	if tt.Animating() || tt.FrameRequested() {
		t.Fatalf("expected idle details drawer with expanded JSON to stop requesting frames")
	}

	if err := tt.Click(cat.ActionStopNode()); err != nil {
		t.Fatalf("click header stop switch: %v", err)
	}
	if !waitForUI(t, a, tt, 2*time.Second, func() bool {
		return a.mgr.StatusOf(svc.ID).State == runner.StateStopped
	}) {
		t.Fatalf("expected service to stop via details drawer header switch")
	}
	if err := tt.Click(cat.ActionStartNode()); err != nil {
		t.Fatalf("click header start switch: %v", err)
	}
	if !waitForUI(t, a, tt, 2*time.Second, func() bool {
		return a.mgr.StatusOf(svc.ID).State == runner.StateRunning
	}) {
		t.Fatalf("expected service to start again via details drawer header switch")
	}
	assertGraphHealthy(t, tt)
}

// Verifies log drawer header layout in zh/en, level filtering, search + Escape, pause/resume, and cross-drawer switch.
func TestLogDrawer_RedesignFiltersPauseAndCrossDrawerNavigation(t *testing.T) {
	svc := config.Service{
		ID:       "svc-log",
		Name:     "HK-Log-Node",
		Protocol: config.ProtoVLESS,
		Engine:   config.EngineSingBox,
		Server:   "hk01.edge.net",
	}

	a, tt, _ := newTestApp(t, []config.Service{svc})
	cat := a.catalog()
	logs := a.mgr.LogsOf(svc.ID)
	logs.AppendLine("[10:00:01] [INFO] dialer initialized cleanly")
	logs.AppendLine("[10:00:02] [WARN] upstream TLS handshake retry timeout")
	logs.AppendLine("[10:00:03] [ERROR] connection refused by remote")

	a.setActiveLogDrawerID(svc.ID)
	tt.Advance(300 * time.Millisecond)

	if !tt.HasText(cat.LogDrawerTitle()) || !tt.HasText(cat.LogsStatusLive()) || !tt.HasText(cat.LogsLineCount(3, 3)) {
		t.Fatalf("expected log drawer header title, live status, and 3/3 line count, got texts: %v", tt.Texts())
	}
	closeRect, ok := tt.Find(cat.LogClose())
	if !ok || closeRect.X < 440 || closeRect.X+closeRect.W > 900 {
		t.Fatalf("expected close button inside [440, 900], got rect=%+v ok=%v", closeRect, ok)
	}
	a.setLanguage("en")
	tt.Frame()
	enCat := a.catalog()
	enCloseRect, ok := tt.Find(enCat.LogClose())
	if !ok || enCloseRect.X < 440 || enCloseRect.X+enCloseRect.W > 900 {
		t.Fatalf("expected English log close button inside [440, 900], got rect=%+v ok=%v", enCloseRect, ok)
	}
	a.setLanguage("zh-Hans")
	tt.Frame()

	if err := tt.Click("btn-drawer-level-error"); err != nil {
		t.Fatalf("click error filter pill: %v", err)
	}
	tt.Frame()
	if !tt.HasText("[ERROR] connection refused by remote") || tt.HasText("[INFO] dialer initialized cleanly") {
		t.Fatalf("expected only ERROR line after clicking Error filter, got texts: %v", tt.Texts())
	}
	if err := tt.Click("btn-drawer-level-all"); err != nil {
		t.Fatalf("click all filter pill: %v", err)
	}
	tt.Frame()

	if err := tt.Click(cat.LogsSearchPlaceholder()); err != nil {
		t.Fatalf("click drawer search: %v", err)
	}
	tt.Type("timeout")
	tt.Frame()
	if !tt.HasText("[WARN] upstream TLS handshake retry timeout") || tt.HasText("[ERROR] connection refused by remote") {
		t.Fatalf("expected search 'timeout' to match only WARN line, got texts: %v", tt.Texts())
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if a.logs.drawerSearch.Peek() != "" || a.logs.drawerID.Peek() == "" {
		t.Fatalf("expected first Esc in search field to clear search while keeping drawer open, search=%q drawerID=%q",
			a.logs.drawerSearch.Peek(), a.logs.drawerID.Peek())
	}

	if err := tt.Click(cat.LogsSearchPlaceholder()); err != nil {
		t.Fatalf("click drawer search for unmatched test: %v", err)
	}
	tt.Type("no-such-log-entry")
	tt.Frame()
	if !tt.HasText(cat.LogsNoMatch()) {
		t.Fatalf("expected no-match message %q", cat.LogsNoMatch())
	}
	if err := tt.Click(cat.ResetFilters()); err != nil {
		t.Fatalf("click reset filters: %v", err)
	}
	tt.Frame()
	if !tt.HasText("[INFO] dialer initialized cleanly") {
		t.Fatalf("expected all log lines restored after ResetFilters")
	}

	if err := tt.Click(cat.LogsActionPause()); err != nil {
		t.Fatalf("click Pause in log drawer: %v", err)
	}
	tt.Frame()
	if !a.logs.drawerPaused.Peek() || !tt.HasText(cat.LogsStatusPaused()) {
		t.Fatalf("expected paused state and label, paused=%v texts=%v", a.logs.drawerPaused.Peek(), tt.Texts())
	}
	logs.AppendLine("[10:00:04] [INFO] hidden while paused")
	tt.Frame()
	if tt.HasText("hidden while paused") {
		t.Fatalf("did not expect newly appended log to appear while drawer is paused")
	}
	if err := tt.Click(cat.LogsActionResume()); err != nil {
		t.Fatalf("click Resume in log drawer: %v", err)
	}
	tt.Frame()
	if a.logs.drawerPaused.Peek() || !tt.HasText("hidden while paused") {
		t.Fatalf("expected resumed drawer to show new log line")
	}

	if err := tt.Click(cat.NodeDrawerTitle()); err != nil {
		t.Fatalf("click Details icon in log drawer header: %v", err)
	}
	tt.Advance(300 * time.Millisecond)
	if a.logs.drawerID.Peek() != "" || a.drawers.nodeID.Peek() != svc.ID {
		t.Fatalf("expected switch from log drawer to details drawer %q, got logID=%q nodeID=%q",
			svc.ID, a.logs.drawerID.Peek(), a.drawers.nodeID.Peek())
	}
	tt.Key(0, ui.KeyEscape)
	tt.Advance(400 * time.Millisecond)
	if tt.Animating() || tt.FrameRequested() {
		t.Fatalf("expected idle frame budget after closing drawer")
	}
	assertGraphHealthy(t, tt)
}

// Verifies multi-line drag selection in the log drawer survives live log appends and supports Cmd+C and context menu Copy.
func TestLogDrawer_MouseSelectionAndCopyAcrossLines(t *testing.T) {
	svc := config.Service{
		ID:       "svc-log-sel",
		Name:     "Sel-Node",
		Protocol: config.ProtoVLESS,
		Engine:   config.EngineSingBox,
		Server:   "hk01.edge.net",
	}

	a, tt, _ := newTestApp(t, []config.Service{svc})
	lineA := "[10:00:01] [INFO] dialed hk01.edge.net"
	lineB := "[10:00:02] [WARN] retry handshake attempt 1"
	lineC := "[10:00:03] [ERROR] connection reset by peer"

	logs := a.mgr.LogsOf(svc.ID)
	logs.AppendLine(lineA)
	logs.AppendLine(lineB)
	logs.AppendLine(lineC)

	a.setActiveLogDrawerID(svc.ID)
	tt.Advance(300 * time.Millisecond)

	rA, ok := tt.Find(lineA)
	if !ok {
		t.Fatalf("could not find lineA in log drawer")
	}
	if rA.X < 440 || rA.X+rA.W > 900 {
		t.Fatalf("expected selectable log line inside [440, 900], got rect=%+v", rA)
	}
	rB, ok := tt.Find(lineB)
	if !ok {
		t.Fatalf("could not find lineB in log drawer")
	}

	start := ui.Point{X: rA.X + 4, Y: rA.Y + rA.H/2}
	end := ui.Point{X: rB.X + rB.W*0.75, Y: rB.Y + rB.H/2}

	tt.Press(start, 0)
	tt.MoveTo(end)
	tt.Release(end)
	tt.Frame()

	// Append a new log line while user still holds selection -> must NOT wipe selection!
	logs.AppendLine("[10:00:04] [INFO] background heartbeat ok")
	tt.Frame()

	tt.Key(ui.Cmd, ui.KeyC)
	copied := tt.Clipboard()
	if !strings.HasPrefix(copied, "10:00:01] [INFO] dialed hk01.edge.net\n[10:00:02] [WARN]") {
		t.Fatalf("expected Cmd+C on mouse drag selection across lineA..lineB to copy partial multi-line substring, got %q", copied)
	}
	if strings.Contains(copied, lineC) || strings.Contains(copied, "background heartbeat ok") {
		t.Fatalf("did not expect unselected lineC or newer line in copied selection, got %q", copied)
	}

	tt.SetClipboard("")
	mid := ui.Point{X: rB.X + rB.W*0.25, Y: rB.Y + rB.H/2}
	tt.RightClickAt(mid)
	if err := tt.ChooseMenuItem(a.catalog().BtnCopy()); err != nil {
		t.Fatalf("right-click Copy on selected log text: %v (menu=%v)", err, tt.Menu())
	}
	if tt.Clipboard() != copied {
		t.Fatalf("expected right-click Copy %q to match Cmd+C %q", tt.Clipboard(), copied)
	}

	if err := tt.Click(a.catalog().LogCopy()); err != nil {
		t.Fatalf("click header Copy button: %v", err)
	}
	tt.Frame()
	if got := a.readClipboard(); !strings.Contains(got, lineC) || !strings.Contains(got, "background heartbeat ok") {
		t.Fatalf("expected header Copy button to copy full log stream, got %q", got)
	}
	assertGraphHealthy(t, tt)
}

// Verifies download speed testing, live sample rendering, in-flight cancellation, and stopped-state disabling in the node drawer.
func TestNodeDrawer_DownloadSpeedTestAndCancel(t *testing.T) {
	svc := config.Service{
		ID:         "svc-drawer-speed",
		Name:       "HK-Speed-01",
		Protocol:   config.ProtoVLESS,
		Engine:     config.EngineSingBox,
		Server:     "hk01.edge.net",
		ServerPort: 443,
		UUID:       "11111111-2222-3333-4444-555555555555",
	}

	a, tt, _ := newTestApp(t, []config.Service{svc})
	a.setGatewayPort(freeLocalPort(t))
	a.commitGateway()
	tt.Resize(1000, 760)

	var mu sync.Mutex
	holdStream := true
	releaseCh := make(chan struct{})
	firstChunkSent := make(chan struct{})
	var firstOnce sync.Once
	secondRunDone := make(chan struct{})
	var secondOnce sync.Once

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		fl, _ := w.(http.Flusher)
		chunk := make([]byte, 32*1024)
		_, _ = w.Write(chunk)
		if fl != nil {
			fl.Flush()
		}
		mu.Lock()
		hold := holdStream
		mu.Unlock()
		if hold {
			time.Sleep(220 * time.Millisecond)
			_, _ = w.Write(chunk)
			if fl != nil {
				fl.Flush()
			}
			firstOnce.Do(func() { close(firstChunkSent) })
			select {
			case <-r.Context().Done():
			case <-releaseCh:
			}
			return
		}
		for i := 0; i < 4; i++ {
			_, _ = w.Write(chunk)
		}
		secondOnce.Do(func() { close(secondRunDone) })
	}))
	defer srv.Close()
	defer close(releaseCh)

	a.mutateStateForTest(func(st *PersistedState) {
		st.DownloadTestURL = srv.URL
	})
	a.mgr.ServiceDialer = func(ctx context.Context, _ config.Service, _, addr string) (net.Conn, error) {
		var d net.Dialer
		return d.DialContext(ctx, "tcp", addr)
	}

	if err := a.mgr.Start(svc); err != nil {
		t.Fatalf("start service: %v", err)
	}
	a.setActiveNodeDrawerID(svc.ID)
	tt.Advance(300 * time.Millisecond)

	cat := a.catalog()

	if err := tt.Click(cat.ActionDownload()); err != nil {
		t.Fatalf("click drawer speed button: %v", err)
	}
	select {
	case <-firstChunkSent:
	case <-time.After(2 * time.Second):
		t.Fatalf("timed out waiting for download speed server response")
	}
	if !waitForUI(t, a, tt, 2*time.Second, func() bool {
		st := a.mgr.StatusOf(svc.ID)
		return st.SpeedTesting && st.DownloadSpeed > 0 && tt.HasText(cat.ActionCancelSpeed())
	}) {
		t.Fatalf("expected SpeedTesting=true with live DownloadSpeed sample, got %+v", a.mgr.StatusOf(svc.ID))
	}
	if tt.HasText(cat.DownloadTesting()) {
		t.Fatalf("expected drawer to indicate speed testing by color without extra %q text, got texts: %v", cat.DownloadTesting(), tt.Texts())
	}

	if err := tt.Click(cat.ActionCancelSpeed()); err != nil {
		t.Fatalf("click drawer cancel speed button: %v", err)
	}
	if !waitForUI(t, a, tt, 2*time.Second, func() bool {
		return !a.mgr.StatusOf(svc.ID).SpeedTesting && tt.HasText(cat.ActionDownload())
	}) {
		t.Fatalf("expected SpeedTesting=false after clicking speed button to cancel")
	}

	mu.Lock()
	holdStream = false
	mu.Unlock()
	if err := tt.Click(cat.ActionDownload()); err != nil {
		t.Fatalf("click drawer speed button for full run: %v", err)
	}
	select {
	case <-secondRunDone:
	case <-time.After(2 * time.Second):
		t.Fatalf("timed out waiting for full download speed server response")
	}
	if !waitForUI(t, a, tt, 2*time.Second, func() bool {
		st := a.mgr.StatusOf(svc.ID)
		if st.SpeedTesting || st.DownloadSpeed <= 0 || st.SpeedError != "" {
			return false
		}
		return tt.HasText("↓ " + runner.FormatSpeed(st.DownloadSpeed))
	}) {
		t.Fatalf("expected completed download speed test, got %+v", a.mgr.StatusOf(svc.ID))
	}
	expectedPrefix := "↓ " + runner.FormatSpeed(a.mgr.StatusOf(svc.ID).DownloadSpeed)
	if !tt.HasText(expectedPrefix) {
		t.Fatalf("expected drawer to render %q, got texts: %v", expectedPrefix, tt.Texts())
	}

	if err := a.mgr.Stop(svc.ID); err != nil {
		t.Fatalf("stop service: %v", err)
	}
	tt.Frame()
	_ = tt.Click(cat.ActionDownload())
	tt.Frame()
	if a.mgr.StatusOf(svc.ID).SpeedTesting {
		t.Fatalf("expected drawer speed button disabled while service is stopped")
	}
	assertGraphHealthy(t, tt)
}

// Tests unified slide-over node editor drawer create, details round-trip, save, and cancel flows.
func TestNodeEditorDrawer_UnifiedSlideOverAndDetailsRoundTrip(t *testing.T) {
	svc := config.Service{
		ID:         "svc-edit-flow",
		Name:       "HK-Original",
		Protocol:   config.ProtoVLESS,
		Engine:     config.EngineSingBox,
		AutoStart:  true,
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
	if !a.editor.open.Peek() || !a.editor.meta.Peek().IsNew || a.editor.meta.Peek().ReturnToDrawer {
		t.Fatalf("unexpected create drawer state: open=%v isNew=%v returnToDrawer=%v", a.editor.open.Peek(), a.editor.meta.Peek().IsNew, a.editor.meta.Peek().ReturnToDrawer)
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

	a.setLanguage("en")
	tt.Frame()
	enCat := a.catalog()
	previewTab, ok := tt.Find(enCat.EditorTabPreview())
	if !ok || previewTab.X < 440 || previewTab.X+previewTab.W > 900 {
		t.Fatalf("expected English preview tab inside [440, 900], got rect=%+v ok=%v", previewTab, ok)
	}
	a.setLanguage("zh-Hans")
	tt.Frame()

	tt.Key(0, ui.KeyEscape)
	tt.Advance(300 * time.Millisecond)
	if a.editor.open.Peek() {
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
	if !a.editor.open.Peek() || !a.editor.meta.Peek().ReturnToDrawer || a.drawers.nodeID.Peek() != "" {
		t.Fatalf("expected transition from details to edit drawer with returnToDrawer=true, got editor.open=%v returnToDrawer=%v drawerID=%q",
			a.editor.open.Peek(), a.editor.meta.Peek().ReturnToDrawer, a.drawers.nodeID.Peek())
	}
	a.editor.name.Set("HK-TempUnsaved")
	if err := tt.Click(cat.EditorBackToDetails()); err != nil {
		t.Fatalf("click Back to Details: %v", err)
	}
	tt.Advance(300 * time.Millisecond)
	if a.editor.open.Peek() || a.drawers.nodeID.Peek() != svc.ID {
		t.Fatalf("expected Back to Details to close editor and restore details drawer %q, got open=%v drawerID=%q",
			svc.ID, a.editor.open.Peek(), a.drawers.nodeID.Peek())
	}
	if cur := a.servicesSnapshot(); cur[0].Name != "HK-Original" {
		t.Fatalf("expected Back to Details to leave saved service unchanged, got %q", cur[0].Name)
	}

	if err := tt.Click(cat.NodeDrawerEdit()); err != nil {
		t.Fatalf("reopen Edit from details drawer: %v", err)
	}
	tt.Advance(300 * time.Millisecond)
	a.editor.name.Set("HK-Updated")
	if err := tt.Click(cat.EditorSaveEdit()); err != nil {
		t.Fatalf("click Save Edit: %v", err)
	}
	tt.Advance(300 * time.Millisecond)
	if a.editor.open.Peek() || a.drawers.nodeID.Peek() != svc.ID {
		t.Fatalf("expected saving edit opened from details drawer to return to details drawer %q, got open=%v drawerID=%q",
			svc.ID, a.editor.open.Peek(), a.drawers.nodeID.Peek())
	}
	if cur := a.servicesSnapshot(); cur[0].Name != "HK-Updated" || !cur[0].AutoStart {
		t.Fatalf("expected saved service updated with Name='HK-Updated' and preserved AutoStart=true, got %+v", cur[0])
	}
	if !tt.HasText("HK-Updated") {
		t.Fatalf("expected updated node name visible immediately in returned details drawer")
	}

	if err := tt.Click(cat.NodeDrawerEdit()); err != nil {
		t.Fatalf("open Edit again from details drawer: %v", err)
	}
	tt.Advance(400 * time.Millisecond)
	if tt.Animating() || tt.FrameRequested() {
		t.Fatalf("expected settled editor drawer to be idle with FramePending=false")
	}
	if err := tt.Click(cat.Cancel()); err != nil {
		t.Fatalf("click Cancel in editor drawer: %v", err)
	}
	tt.Advance(400 * time.Millisecond)
	if a.editor.open.Peek() || a.drawers.nodeID.Peek() != "" {
		t.Fatalf("expected Cancel to close editor and not reopen details drawer, got open=%v drawerID=%q",
			a.editor.open.Peek(), a.drawers.nodeID.Peek())
	}
	if tt.Animating() || tt.FrameRequested() {
		t.Fatalf("expected settled node list after closing editor drawer to have FramePending=false")
	}
	assertGraphHealthy(t, tt)
}

// Verifies that toggling a node's switch persists its enabled (AutoStart) state across restarts,
// preserves enabled intent on crash/error with working Retry, and allows disabling an errored node.
func TestNodeToggle_PersistsEnabledStateAndHandlesErrorRetry(t *testing.T) {
	svcs := []config.Service{
		{
			ID:         "svc-persist-1",
			Name:       "JP-VLESS",
			Protocol:   config.ProtoVLESS,
			Engine:     config.EngineSingBox,
			AutoStart:  false,
			Server:     "jp01.edge.net",
			ServerPort: 443,
			UUID:       "11111111-2222-3333-4444-555555555555",
			Security:   "tls",
		},
		{
			ID:         "svc-persist-2",
			Name:       "SG-VLESS",
			Protocol:   config.ProtoVLESS,
			Engine:     config.EngineSingBox,
			AutoStart:  false,
			Server:     "sg01.edge.net",
			ServerPort: 443,
			UUID:       "22222222-2222-3333-4444-555555555555",
			Security:   "tls",
		},
	}

	a, tt, _ := newTestApp(t, svcs)
	a.stateLoaded = true

	// 1. Turning switch ON starts the node and persists AutoStart=true.
	if err := tt.Click("toggle-node-svc-persist-1"); err != nil {
		t.Fatalf("click switch ON: %v", err)
	}
	tt.Frame()
	if a.mgr.StatusOf("svc-persist-1").State != runner.StateRunning {
		t.Fatalf("expected svc-persist-1 running after toggle ON")
	}
	if cur, _ := a.findService("svc-persist-1"); !cur.AutoStart {
		t.Fatalf("expected svc-persist-1 AutoStart=true after toggle ON")
	}
	if other, _ := a.findService("svc-persist-2"); other.AutoStart {
		t.Fatalf("expected svc-persist-2 AutoStart=false")
	}

	// Simulate app restart: stop runtime instances and run startAutoStartServices.
	a.mgr.StopAll()
	a.startAutoStartServices()
	tt.Frame()
	if a.mgr.StatusOf("svc-persist-1").State != runner.StateRunning {
		t.Fatalf("expected enabled svc-persist-1 to auto-start on restart")
	}
	if a.mgr.StatusOf("svc-persist-2").State == runner.StateRunning {
		t.Fatalf("expected disabled svc-persist-2 to stay stopped on restart")
	}

	// 2. Crash/error preserves AutoStart=true, shows Retry button on error strip, and Retry recovers it.
	a.mgr.SetError("svc-persist-1", "simulated transport failure")
	tt.Frame()
	if cur, _ := a.findService("svc-persist-1"); !cur.AutoStart {
		t.Fatalf("expected crash/error not to clear persisted AutoStart=true")
	}
	if !isServiceSwitchOn(a.servicesSnapshot()[0], a.mgr.StatusOf("svc-persist-1")) {
		t.Fatalf("expected switch to remain ON for enabled errored node")
	}
	if err := tt.Click("btn-retry-node-svc-persist-1"); err != nil {
		t.Fatalf("click Retry button on error strip: %v", err)
	}
	tt.Frame()
	if a.mgr.StatusOf("svc-persist-1").State != runner.StateRunning {
		t.Fatalf("expected Retry button to restart svc-persist-1")
	}

	// 3. Toggling an errored enabled node OFF disables it (AutoStart=false) and clears LastError.
	a.mgr.SetError("svc-persist-1", "simulated failure before disable")
	tt.Frame()
	if err := tt.Click("toggle-node-svc-persist-1"); err != nil {
		t.Fatalf("click switch OFF on errored enabled node: %v", err)
	}
	tt.Frame()
	if st := a.mgr.StatusOf("svc-persist-1"); st.State != runner.StateStopped || st.LastError != "" {
		t.Fatalf("expected errored node stopped with cleared LastError after switch OFF, got %+v", st)
	}
	if cur, _ := a.findService("svc-persist-1"); cur.AutoStart {
		t.Fatalf("expected svc-persist-1 AutoStart=false after switch OFF")
	}

	// 4. Batch startAll / stopAll persist AutoStart for all nodes.
	a.startAllServices()
	tt.Frame()
	for _, s := range a.servicesSnapshot() {
		if !s.AutoStart || a.mgr.StatusOf(s.ID).State != runner.StateRunning {
			t.Fatalf("expected startAllServices to enable and run %s, got AutoStart=%v state=%v", s.ID, s.AutoStart, a.mgr.StatusOf(s.ID).State)
		}
	}
	a.stopAllServices()
	tt.Frame()
	for _, s := range a.servicesSnapshot() {
		if s.AutoStart || a.mgr.StatusOf(s.ID).State != runner.StateStopped {
			t.Fatalf("expected stopAllServices to disable and stop %s, got AutoStart=%v state=%v", s.ID, s.AutoStart, a.mgr.StatusOf(s.ID).State)
		}
	}

	assertGraphHealthy(t, tt)
}

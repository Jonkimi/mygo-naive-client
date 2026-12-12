//go:build mygo_v0_legacy

package app

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/sagernet/tailscale/ipn/ipnstate"

	"time"

	"naive-client/internal/blocker"
	"naive-client/internal/config"
	"naive-client/internal/routing"
	"naive-client/internal/runner"
	"naive-client/internal/tailnet"
	"naive-client/internal/warp"
)

func TestNodeEditor_CreateDirectWARPNode(t *testing.T) {
	a, tt, _ := newTestApp(t, nil)

	a.openCreateServiceDialog()
	tt.Frame()

	// Select Cloudflare WARP protocol (index 9 in editorProtocols)
	warpProtoIndex := -1
	for i, p := range editorProtocols {
		if p == config.ProtoWARP {
			warpProtoIndex = i
			break
		}
	}
	if warpProtoIndex < 0 {
		t.Fatalf("ProtoWARP not found in editorProtocols")
	}

	a.editor.name = "My Direct WARP"
	a.editor.protoIndex = warpProtoIndex
	a.editor.warpModeIndex = 0 // MASQUE (index 0 for direct WARP)
	a.editor.warpEndpoint = "162.159.198.2:443"

	svc, err := a.buildServiceFromEditor()
	if err != nil {
		t.Fatalf("buildServiceFromEditor failed: %v", err)
	}

	if svc.EffectiveProtocol() != config.ProtoWARP {
		t.Errorf("expected ProtoWARP, got %s", svc.EffectiveProtocol())
	}
	if svc.WARPConfig == nil || svc.WARPConfig.Transport != config.WarpTransportMasque {
		t.Errorf("expected WarpTransportMasque, got %+v", svc.WARPConfig)
	}
}

func TestNodeEditor_EnableWARPOnProxyNode(t *testing.T) {
	a, tt, _ := newTestApp(t, nil)

	svc := config.Service{
		ID:         "vless-01",
		Name:       "VLESS Node",
		Protocol:   config.ProtoVLESS,
		Server:     "node.example.com",
		ServerPort: 443,
		UUID:       "00000000-0000-0000-0000-000000000001",
	}

	a.openEditServiceDialog(svc)
	tt.Frame()

	a.editor.enableWARP = true
	a.editor.warpModeIndex = 1 // WireGuard (default for chained proxy+WARP)
	a.editor.warpEndpoint = "162.159.192.1:2408"

	updated, err := a.buildServiceFromEditor()
	if err != nil {
		t.Fatalf("buildServiceFromEditor failed: %v", err)
	}

	if !updated.EnableWARP {
		t.Errorf("expected EnableWARP to be true")
	}
	if updated.WARPConfig == nil || updated.WARPConfig.Transport != config.WarpTransportWireGuard {
		t.Errorf("expected WarpTransportWireGuard, got %+v", updated.WARPConfig)
	}
}

func TestCloudflareWarpPreferH2_ToggleAndNodeEditorAndSignature(t *testing.T) {
	a, tt, _ := newTestApp(t, nil)
	a.activeTab = TabCloudflare
	tt.Frame()

	sigBefore := a.gatewayConfigSignature()
	cat := a.catalog()

	// Toggle Prefer H2 on Cloudflare page
	if err := tt.Click(cat.CloudflareWarpPreferH2()); err != nil {
		t.Fatalf("click CloudflareWarpPreferH2: %v", err)
	}
	tt.Frame()
	if !a.state.Cloudflare.MasquePreferH2 {
		t.Fatalf("expected Cloudflare.MasquePreferH2 to become true")
	}
	sigAfter := a.gatewayConfigSignature()
	if sigBefore == sigAfter {
		t.Fatalf("expected gatewayConfigSignature to change when MasquePreferH2 is toggled")
	}

	// Node editor inherits global MasquePreferH2 for new WARP nodes and persists per-node setting
	a.openCreateServiceDialog()
	tt.Frame()
	for i, p := range editorProtocols {
		if p == config.ProtoWARP {
			a.editor.protoIndex = i
			break
		}
	}
	a.editor.name = "WARP H2 First"
	svc, err := a.buildServiceFromEditor()
	if err != nil {
		t.Fatalf("buildServiceFromEditor failed: %v", err)
	}
	if svc.WARPConfig == nil || svc.WARPConfig.MasquePreferH2 == nil || !*svc.WARPConfig.MasquePreferH2 {
		t.Fatalf("expected built WARP node to inherit MasquePreferH2=true, got %+v", svc.WARPConfig)
	}

	// Per-node toggle back to false overrides global setting and changes gatewayConfigSignature
	falseVal := false
	svc.WARPConfig.MasquePreferH2 = &falseVal
	a.state.Services = append(a.state.Services, svc)
	sigNodeFalse := a.gatewayConfigSignature()
	trueVal := true
	a.state.Services[len(a.state.Services)-1].WARPConfig.MasquePreferH2 = &trueVal
	sigNodeTrue := a.gatewayConfigSignature()
	if sigNodeFalse == sigNodeTrue {
		t.Fatalf("expected gatewayConfigSignature to distinguish per-node MasquePreferH2 false vs true")
	}

	// Regression: changing WARPConfig struct pointer with identical field values must not change signature
	// (otherwise syncBuiltinWarpService allocating a new WarpNodeConfig restarts the gateway and resets circuit breakers).
	copyVal := true
	a.state.Services[len(a.state.Services)-1].WARPConfig = &config.WarpNodeConfig{
		Transport:      svc.WARPConfig.Transport,
		MasquePreferH2: &copyVal,
	}
	sigCopy := a.gatewayConfigSignature()
	if sigNodeTrue != sigCopy {
		t.Fatalf("expected identical WARPConfig values under new pointer to keep gatewayConfigSignature stable")
	}
}

// Regression: enabling WARP on a Naive sidecar node previously inherited global ChainedMode
// (WireGuard) in the node editor, saving WARPConfig.Transport="wireguard" and rendering
// "➔ WARP · WG" on the node card even though boxengine always forces MASQUE over HTTP/2.
func TestNaiveWarp_EditorSavesMasqueH2AndNormalizesCardBadge(t *testing.T) {
	naiveSvc := config.Service{
		ID:       "naive-warp-ui-01",
		Name:     "Naive Sidecar",
		Protocol: config.ProtoNaive,
		Engine:   config.EngineSidecar,
		Listens:  []string{"socks://127.0.0.1:1080"},
		Proxies:  []string{"https://user:pass@example.com:443"},
	}
	a, tt, _ := newTestApp(t, []config.Service{naiveSvc})
	a.state.Cloudflare.ChainedMode = warp.ModeWireGuard
	a.saveState()

	// 1. Toggle EnableWARP in node editor -> must persist MASQUE + PreferH2=true, never WireGuard.
	tt.SetSize(960, 900)
	a.openEditServiceDialog(naiveSvc)
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	a.editor.scroll.Y = 400
	tt.Frame()
	if err := tt.Click(a.catalog().NodeEditorEnableWarp()); err != nil {
		t.Fatalf("toggle enable warp: %v", err)
	}
	tt.Frame()
	if !a.editor.enableWARP {
		t.Fatalf("expected editor.enableWARP to become true")
	}

	built, err := a.buildServiceFromEditor()
	if err != nil {
		t.Fatalf("buildServiceFromEditor failed: %v", err)
	}
	if built.WARPConfig == nil || built.WARPConfig.Transport != config.WarpTransportMasque {
		t.Fatalf("expected Naive+WARP to save WarpTransportMasque, got %+v", built.WARPConfig)
	}
	if built.WARPConfig.MasquePreferH2 == nil || !*built.WARPConfig.MasquePreferH2 {
		t.Fatalf("expected Naive+WARP to save MasquePreferH2=true, got %+v", built.WARPConfig)
	}

	// 2. Legacy persisted state with Transport="wireguard" on Naive+WARP must normalize on load
	// and render "➔ WARP · MASQUE H2" (not "WARP · WG") on the node card.
	a.editor.open = false
	legacy := naiveSvc
	legacy.EnableWARP = true
	legacy.WARPConfig = &config.WarpNodeConfig{Transport: config.WarpTransportWireGuard}
	a.state.Services = []config.Service{legacy}
	a.saveState()

	a.loadState()
	tt.Frame()
	tt.Advance(300 * time.Millisecond)

	reloaded := a.state.Services[0]
	if reloaded.WARPConfig == nil || reloaded.WARPConfig.Transport != config.WarpTransportMasque {
		t.Fatalf("expected loadState to normalize Naive+WARP transport to masque, got %+v", reloaded.WARPConfig)
	}
	if reloaded.WARPConfig.MasquePreferH2 == nil || !*reloaded.WARPConfig.MasquePreferH2 {
		t.Fatalf("expected loadState to normalize Naive+WARP MasquePreferH2=true, got %+v", reloaded.WARPConfig)
	}
	if !tt.HasText("→ WARP") {
		t.Fatalf("expected compact endpoint on node card to show '→ WARP'")
	}
	if err := tt.Click(reloaded.Name); err != nil {
		t.Fatalf("open node drawer: %v", err)
	}
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	if !tt.HasText("➔ WARP · MASQUE H2") {
		t.Fatalf("expected node drawer to show '➔ WARP · MASQUE H2'")
	}
	if tt.HasText("WARP · WG") {
		t.Fatalf("node drawer must not show 'WARP · WG' for Naive sidecar node")
	}
}

// Regression: disabling WARP on a running :0 sidecar node in the node editor previously
// restarted the sidecar while syncRouter rebuilt the gateway before StateRunning, and
// startGatewayLocked overwrote lastGatewaySig with post-build AllocatedPorts while
// OnServiceStarted skipped ensureGatewaySynced when a.gateway was nil mid-restart.
// That left node-<id> missing from the gateway (falling back to other pool/WARP nodes)
// or out of sync.
func TestSidecarWarp_DisableWhileRunningSyncsGatewayWithoutWarp(t *testing.T) {
	naiveSvc := config.Service{
		ID:         "naive-warp-disable-01",
		Name:       "Naive Sidecar WARP",
		Protocol:   config.ProtoNaive,
		Engine:     config.EngineSidecar,
		Listens:    []string{"socks://127.0.0.1:0"},
		Proxies:    []string{"https://user:pass@example.com:443"},
		EnableWARP: true,
	}

	a, tt, _ := newTestApp(t, []config.Service{naiveSvc})
	a.state.GatewayPort = freeLocalPort(t)
	a.state.GatewayEnabled = true
	a.saveState()
	if err := a.startGateway(); err != nil {
		t.Fatalf("startGateway failed: %v", err)
	}
	defer a.stopGateway()

	if err := a.mgr.Start(naiveSvc); err != nil {
		t.Fatalf("mgr.Start failed: %v", err)
	}
	defer a.mgr.StopAll()

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if a.mgr.StatusOf(naiveSvc.ID).State == runner.StateRunning {
			if gw := a.getGateway(); gw != nil {
				if _, ok := gw.GetOutbound("raw-node-" + naiveSvc.ID); ok {
					break
				}
			}
		}
		time.Sleep(20 * time.Millisecond)
	}

	gwBefore := a.getGateway()
	if gwBefore == nil {
		t.Fatalf("expected running gateway")
	}
	obBefore, ok := gwBefore.GetOutbound(naiveSvc.ID)
	if !ok || obBefore.Type() != "masque" {
		t.Fatalf("expected node-%s outbound type=masque before disabling WARP, got ok=%v ob=%v", naiveSvc.ID, ok, obBefore)
	}
	if _, ok := gwBefore.GetOutbound("raw-node-" + naiveSvc.ID); !ok {
		t.Fatalf("expected raw-node-%s before disabling WARP", naiveSvc.ID)
	}
	if !gwBefore.IsChainedWarp(naiveSvc.ID) {
		t.Fatalf("expected IsChainedWarp(%s)=true before disabling WARP", naiveSvc.ID)
	}

	// Open editor, toggle WARP off, and save while the sidecar is running.
	tt.SetSize(960, 900)
	a.openEditServiceDialog(a.state.Services[0])
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	a.editor.scroll.Y = 400
	tt.Frame()
	if err := tt.Click(a.catalog().NodeEditorEnableWarp()); err != nil {
		t.Fatalf("toggle disable warp: %v", err)
	}
	tt.Frame()
	if a.editor.enableWARP {
		t.Fatalf("expected editor.enableWARP to become false")
	}
	a.saveEditorService()

	if a.state.Services[0].EnableWARP {
		t.Fatalf("expected saved service EnableWARP=false")
	}

	// Wait for restarted sidecar and async ensureGatewaySynced() to converge.
	deadline = time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if a.mgr.StatusOf(naiveSvc.ID).State == runner.StateRunning {
			if gw := a.getGateway(); gw != nil {
				if ob, ok := gw.GetOutbound(naiveSvc.ID); ok && ob.Type() == "socks" {
					break
				}
			}
		}
		time.Sleep(20 * time.Millisecond)
	}

	gwAfter := a.getGateway()
	if gwAfter == nil {
		t.Fatalf("expected running gateway after disabling WARP")
	}
	obAfter, ok := gwAfter.GetOutbound(naiveSvc.ID)
	if !ok {
		t.Fatalf("expected node-%s outbound in gateway after disabling WARP", naiveSvc.ID)
	}
	if obAfter.Type() != "socks" {
		t.Fatalf("expected node-%s outbound type=socks after disabling WARP, got %q", naiveSvc.ID, obAfter.Type())
	}
	if _, ok := gwAfter.GetOutbound("raw-node-" + naiveSvc.ID); ok {
		t.Fatalf("expected raw-node-%s to be removed after disabling WARP", naiveSvc.ID)
	}
	if gwAfter.IsChainedWarp(naiveSvc.ID) {
		t.Fatalf("expected IsChainedWarp(%s)=false after disabling WARP", naiveSvc.ID)
	}
}

// Regression: enabling WARP on a running node and saving in the node editor previously ran
// tailnet.UpdateConfig(Background), syncRouter gateway rebuild, and mgr.Start synchronously on
// the UI thread, freezing the UI for several seconds or hanging until macOS showed "Not Responding".
func TestSaveEditorService_EnableWarpDoesNotBlockUIThread(t *testing.T) {
	naiveSvc := config.Service{
		ID:       "naive-warp-nonblock-01",
		Name:     "Naive NonBlock",
		Protocol: config.ProtoNaive,
		Engine:   config.EngineSidecar,
		Listens:  []string{"socks://127.0.0.1:0"},
		Proxies:  []string{"https://user:pass@example.com:443"},
	}

	a, tt, _ := newTestApp(t, []config.Service{naiveSvc})
	releaseTailnet := make(chan struct{})
	defer close(releaseTailnet)
	if a.tailnetMgr != nil {
		a.tailnetMgr.Close()
	}
	a.state.TailnetEnabled = true
	a.state.TailnetMode = string(tailnet.ModeHost)
	a.tailnetMgr = tailnet.NewManager(a.state.tailnetConfig(), tailnet.NewDetectorWithClient(&blockingTailnetClient{release: releaseTailnet}))
	defer a.tailnetMgr.Close()

	a.state.GatewayPort = freeLocalPort(t)
	a.state.GatewayEnabled = true
	a.saveState()
	if err := a.startGateway(); err != nil {
		t.Fatalf("startGateway failed: %v", err)
	}
	defer a.stopGateway()

	if err := a.mgr.Start(naiveSvc); err != nil {
		t.Fatalf("mgr.Start failed: %v", err)
	}
	defer a.mgr.StopAll()

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if a.mgr.StatusOf(naiveSvc.ID).State == runner.StateRunning {
			if gw := a.getGateway(); gw != nil {
				if ob, ok := gw.GetOutbound(naiveSvc.ID); ok && ob.Type() == "socks" {
					break
				}
			}
		}
		time.Sleep(20 * time.Millisecond)
	}

	tt.SetSize(960, 900)
	a.openEditServiceDialog(a.state.Services[0])
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	a.editor.scroll.Y = 400
	tt.Frame()
	if err := tt.Click(a.catalog().NodeEditorEnableWarp()); err != nil {
		t.Fatalf("toggle enable warp: %v", err)
	}
	tt.Frame()

	saveDone := make(chan struct{})
	go func() {
		a.saveEditorService()
		close(saveDone)
	}()
	select {
	case <-saveDone:
	case <-time.After(500 * time.Millisecond):
		t.Fatal("saveEditorService blocked the UI thread instead of scheduling gateway/sidecar work asynchronously")
	}

	// Gateway and restarted sidecar must converge asynchronously to a chained WARP outbound.
	convergeDeadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(convergeDeadline) {
		if a.mgr.StatusOf(naiveSvc.ID).State == runner.StateRunning {
			if gw := a.getGateway(); gw != nil {
				if ob, ok := gw.GetOutbound(naiveSvc.ID); ok && ob.Type() == "masque" && gw.IsChainedWarp(naiveSvc.ID) {
					return
				}
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("expected gateway to converge asynchronously to chained WARP outbound")
}

// Tests that built-in WARP auto-start is edge-triggered: manual stop is preserved across unrelated saves
// and non-action rule edits, while explicit WARP enablement actions start it.
func TestBuiltinWarp_EdgeTriggeredRespectsManualStop(t *testing.T) {
	a, tt, _ := newTestApp(t, nil)
	a.warpRegistering = true
	a.state.GatewayPort = freeLocalPort(t)
	a.state.GatewayEnabled = true
	if err := a.startGateway(); err != nil {
		t.Fatalf("startGateway failed: %v", err)
	}
	defer a.stopGateway()

	customRule := routing.Rule{
		ID:           "custom-warp-rule",
		Name:         "Custom WARP",
		Enabled:      true,
		DomainSuffix: []string{"example.com"},
		Action:       routing.NewWarpTargetAction(),
	}
	a.state.RoutingRules = append(a.state.RoutingRules, customRule)
	a.saveState()
	tt.Frame()

	var warpSvc config.Service
	var found bool
	for _, s := range a.state.Services {
		if s.IsBuiltinWarp() {
			warpSvc = s
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("expected builtin-warp to be created on false->true edge")
	}
	if a.mgr.StatusOf(config.BuiltinWarpServiceID).State != runner.StateRunning {
		t.Fatalf("expected builtin-warp to start on false->true edge")
	}

	// Manually stop builtin-warp while custom-warp-rule remains enabled.
	a.toggleService(warpSvc)
	tt.Frame()
	if a.mgr.StatusOf(config.BuiltinWarpServiceID).State == runner.StateRunning {
		t.Fatalf("expected builtin-warp to be stopped after manual toggleService")
	}

	// Unrelated saveState must NOT revive manually stopped builtin-warp.
	a.state.LogLevel = "debug"
	a.saveState()
	tt.Frame()
	if a.mgr.StatusOf(config.BuiltinWarpServiceID).State == runner.StateRunning {
		t.Fatalf("expected unrelated saveState not to restart manually stopped builtin-warp")
	}

	// Editing domains on the already-WARP rule without changing action must NOT revive it.
	a.openEditRuleDialog(customRule)
	a.ruleEditor.domainsInput = "example.com\nexample.org"
	a.saveRuleEditor()
	tt.Frame()
	if a.mgr.StatusOf(config.BuiltinWarpServiceID).State == runner.StateRunning {
		t.Fatalf("expected editing domains on existing WARP rule not to restart manually stopped builtin-warp")
	}

	// Explicit WARP enablement via Direct -> WARP toggle starts builtin-warp even on true->true.
	a.setCnDirectWarpEnabled(true)
	tt.Frame()
	if a.mgr.StatusOf(config.BuiltinWarpServiceID).State != runner.StateRunning {
		t.Fatalf("expected explicit setCnDirectWarpEnabled(true) to start builtin-warp")
	}

	// Turn Direct -> WARP off, manually stop builtin-warp, then toggle custom WARP rule off and back on.
	a.setCnDirectWarpEnabled(false)
	tt.Frame()
	a.toggleService(warpSvc)
	tt.Frame()
	if a.mgr.StatusOf(config.BuiltinWarpServiceID).State == runner.StateRunning {
		t.Fatalf("expected builtin-warp to be stopped before rule re-enable test")
	}

	tt.Key(ui.Cmd, ui.Key3)
	tt.Frame()
	if err := tt.Click("toggle-rule-custom-warp-rule"); err != nil {
		t.Fatalf("toggle custom rule off: %v", err)
	}
	tt.Frame()
	if a.isBuiltinWarpNeeded() {
		t.Fatalf("expected builtin-warp no longer needed after disabling custom rule")
	}

	if err := tt.Click("toggle-rule-custom-warp-rule"); err != nil {
		t.Fatalf("toggle custom rule back on: %v", err)
	}
	tt.Frame()
	if a.mgr.StatusOf(config.BuiltinWarpServiceID).State != runner.StateRunning {
		t.Fatalf("expected re-enabling WARP rule to start builtin-warp")
	}
}

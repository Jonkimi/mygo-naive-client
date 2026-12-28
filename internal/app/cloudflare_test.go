package app

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/sagernet/tailscale/ipn/ipnstate"

	"time"

	"naive-client/internal/blocker"
	"naive-client/internal/config"
	"naive-client/internal/routing"
	"naive-client/internal/runner"
	"naive-client/internal/tailnet"
	"naive-client/internal/telemetry"
	"naive-client/internal/warp"
)

func TestCloudflarePage_NavigationAndSubtabs(t *testing.T) {
	a, tt, _ := newTestApp(t, nil)

	// 1. Navigate via Cmd+6
	tt.Key(ui.Cmd, ui.Key6)
	tt.Frame()

	if a.activeTabID() != TabCloudflare {
		t.Fatalf("expected activeTab = TabCloudflare, got %v", a.activeTabID())
	}

	// Default subtab is 0 (WARP)
	if a.cloudflareUI.subTab.Peek() != 0 {
		t.Fatalf("expected default cloudflareSubTab = 0, got %d", a.cloudflareUI.subTab.Peek())
	}

	// 2. Switch to Tunnel subtab (index 1)
	a.setCloudflareSubTab(1)
	tt.Frame()

	// Enable Tunnel and set token
	a.mutateStateForTest(func(st *PersistedState) {
		st.Cloudflare.Tunnel.Enabled = true
		st.Cloudflare.Tunnel.Token = "test-token-zero-trust-123"
	})
	a.commitCloudflare()

	if cf := a.cloudflareConfig(); !cf.Tunnel.Enabled || cf.Tunnel.Token != "test-token-zero-trust-123" {
		t.Errorf("failed to persist Tunnel config")
	}
}

func TestCloudflarePage_TriggerWarpRegister(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/reg") {
			w.WriteHeader(http.StatusOK)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":    "device-mock-123",
				"type":  "PC",
				"token": "tok-456",
				"account": map[string]any{
					"id":           "acc-789",
					"account_type": "free",
				},
				"config": map[string]any{
					"client_id": "AQID",
					"interface": map[string]any{
						"addresses": map[string]any{
							"v4": "172.16.0.2/32",
							"v6": "2606:4700:110:8a36::2/128",
						},
					},
				},
			})
			return
		}
		if strings.Contains(r.URL.Path, "/v0a4471/reg") {
			w.WriteHeader(http.StatusOK)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id": "device-mock-123",
			})
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer ts.Close()

	a, tt, _ := newTestApp(t, nil)

	// Use mock server by testing client directly and verifying state update
	cli := warp.NewClient(ts.Client())
	cli.BaseURL = ts.URL

	acc, err := cli.ProvisionAll(context.Background(), warp.Account{}, "")
	if err != nil {
		t.Fatalf("ProvisionAll failed: %v", err)
	}

	a.mutateStateForTest(func(st *PersistedState) {
		st.Cloudflare.Account = acc
	})
	a.commitCloudflare()

	gotAcc := a.getCloudflareAccount()
	if gotAcc.DeviceID != "device-mock-123" {
		t.Errorf("unexpected device ID: %s", gotAcc.DeviceID)
	}
	if gotAcc.IPv4 != "172.16.0.2/32" {
		t.Errorf("unexpected IPv4: %s", gotAcc.IPv4)
	}

	tt.Frame()
}

func TestGatewayConfigSignature_TracksWARPAndTunnelChanges(t *testing.T) {
	a, _, _ := newTestApp(t, nil)

	sig1 := a.gatewayConfigSignature()

	// Enabling Cloudflare Tunnel without a token does not generate a cloudflared inbound
	// and therefore must not change the gateway signature.
	a.mutateStateForTest(func(st *PersistedState) {
		st.Cloudflare.Tunnel.Enabled = true
	})
	if got := a.gatewayConfigSignature(); got != sig1 {
		t.Errorf("expected signature unchanged when Tunnel is enabled without a token")
	}

	// Setting a Tunnel Token while enabled activates the inbound and changes the signature.
	a.mutateStateForTest(func(st *PersistedState) {
		st.Cloudflare.Tunnel.Token = "new-token-456"
	})
	sig2 := a.gatewayConfigSignature()
	if sig1 == sig2 {
		t.Errorf("expected signature to change when active Tunnel Token is set")
	}

	// Changing an active Tunnel Token changes the signature again.
	a.mutateStateForTest(func(st *PersistedState) {
		st.Cloudflare.Tunnel.Token = "new-token-789"
	})
	sig3 := a.gatewayConfigSignature()
	if sig2 == sig3 {
		t.Errorf("expected signature to change when active Tunnel Token is modified")
	}

	// Disabling Tunnel drops the inbound and restores the signature to sig1.
	a.mutateStateForTest(func(st *PersistedState) {
		st.Cloudflare.Tunnel.Enabled = false
	})
	if got := a.gatewayConfigSignature(); got != sig1 {
		t.Errorf("expected signature to return to baseline when Tunnel is disabled")
	}

	// Add service with EnableWARP
	a.updateServices(func(svcs []config.Service) []config.Service {
		return append(svcs, config.Service{
			ID:         "svc-warp-test",
			Name:       "Test WARP Node",
			Protocol:   config.ProtoVLESS,
			Server:     "test.example.com",
			ServerPort: 443,
			UUID:       "11111111-1111-1111-1111-111111111111",
			EnableWARP: true,
		})
	})
	sig4 := a.gatewayConfigSignature()
	if sig1 == sig4 {
		t.Errorf("expected signature to change when node with EnableWARP is added")
	}
}

func TestBuiltinWarp_LifecycleAndRuleSync(t *testing.T) {
	a, tt, _ := newTestApp(t, nil)
	a.warpRegistering = true // Prevent background live Cloudflare API calls during unit test.
	gwPort := freeLocalPort(t)
	a.setGatewayPort(gwPort)
	a.setGatewayEnabled(true)
	a.commitGateway()
	if err := a.startGateway(); err != nil {
		t.Fatalf("startGateway failed: %v", err)
	}
	defer a.stopGateway()

	// Initially, builtin-warp should not exist
	for _, s := range a.servicesSnapshot() {
		if s.IsBuiltinWarp() {
			t.Fatalf("expected no builtin-warp initially")
		}
	}

	// 1. Set preset-cn-direct to target builtin-warp and saveState
	a.setCnDirectWarpEnabled(true)
	tt.Frame()

	// Verify builtin-warp now exists in services
	var foundBuiltin *config.Service
	for _, s := range a.servicesSnapshot() {
		if s.IsBuiltinWarp() {
			cp := s
			foundBuiltin = &cp
			break
		}
	}
	if foundBuiltin == nil {
		t.Fatalf("expected builtin-warp to be injected into Services")
	}
	if foundBuiltin.Protocol != config.ProtoWARP {
		t.Errorf("expected ProtoWARP, got %s", foundBuiltin.Protocol)
	}
	if a.mgr.StatusOf(config.BuiltinWarpServiceID).State != runner.StateRunning {
		t.Errorf("expected builtin-warp to be running")
	}

	// 2. Switch preset-cn-direct back to ActionDirect and saveState
	a.setCnDirectWarpEnabled(false)
	tt.Frame()

	// Verify builtin-warp is stopped and removed
	for _, s := range a.servicesSnapshot() {
		if s.IsBuiltinWarp() {
			t.Fatalf("expected builtin-warp to be removed from Services")
		}
	}
	if a.mgr.StatusOf(config.BuiltinWarpServiceID).State == runner.StateRunning {
		t.Errorf("expected builtin-warp to be stopped")
	}

	// 3. Re-enable via Cloudflare Direct -> WARP toggle helper (single source of truth on preset-cn-direct)
	a.setCnDirectWarpEnabled(true)
	tt.Frame()

	var foundAgain bool
	for _, s := range a.servicesSnapshot() {
		if s.IsBuiltinWarp() {
			foundAgain = true
			break
		}
	}
	if !foundAgain {
		t.Fatalf("expected builtin-warp to re-appear when preset-cn-direct targets builtin-warp")
	}
}

func TestDirectWARP_DefaultProbeURL(t *testing.T) {
	a, _, _ := newTestApp(t, nil)

	warpSvc := config.Service{
		ID:       "warp-node",
		Name:     "WARP Direct",
		Protocol: config.ProtoWARP,
	}

	proxySvc := config.Service{
		ID:       "vless-node",
		Name:     "VLESS Proxy",
		Protocol: config.ProtoVLESS,
	}

	// 1. Direct WARP node defaults to MIUI 204
	warpProbe := a.probeURLForService(warpSvc)
	if warpProbe != "http://connect.rom.miui.com/generate_204" {
		t.Errorf("expected http://connect.rom.miui.com/generate_204, got %s", warpProbe)
	}

	// 2. Normal proxy node defaults to Cloudflare 204
	proxyProbe := a.probeURLForService(proxySvc)
	if proxyProbe != defaultProbeURL {
		t.Errorf("expected defaultProbeURL %s, got %s", defaultProbeURL, proxyProbe)
	}

	// 3. Cloudflare custom probe URL override
	a.mutateStateForTest(func(st *PersistedState) {
		st.Cloudflare.ProbeURL = "http://www.qualcomm.cn/generate_204"
	})
	warpCustomProbe := a.probeURLForService(warpSvc)
	if warpCustomProbe != "http://www.qualcomm.cn/generate_204" {
		t.Errorf("expected custom probe URL, got %s", warpCustomProbe)
	}
}

func TestBuiltinWarp_NodeNameAndDisabledDelete(t *testing.T) {
	a, tt, _ := newTestApp(t, nil)
	a.warpRegistering = true
	a.setCnDirectWarpEnabled(true)
	tt.Frame()

	var found *config.Service
	for _, s := range a.servicesSnapshot() {
		if s.IsBuiltinWarp() {
			cp := s
			found = &cp
			break
		}
	}
	if found == nil {
		t.Fatalf("expected builtin-warp in services")
	}

	// 1. Name must be clean "Cloudflare WARP", not containing "(内置直连)"
	if found.Name != "Cloudflare WARP" {
		t.Errorf("expected node name to be 'Cloudflare WARP', got %q", found.Name)
	}

	// 2. Migration: if an older state had "(内置直连)", saveState migrates it cleanly
	a.updateServices(func(svcs []config.Service) []config.Service {
		for i := range svcs {
			if svcs[i].IsBuiltinWarp() {
				svcs[i].Name = "Cloudflare WARP (内置直连)"
			}
		}
		return svcs
	})
	a.saveState()
	tt.Frame()
	if got := a.servicesSnapshot()[0].Name; got != "Cloudflare WARP" {
		t.Errorf("expected migration to restore 'Cloudflare WARP', got %q", got)
	}

	// 3. Render card and verify delete dialog is NOT opened
	tt.Frame()
	if a.deleteDlg.visible.Peek() {
		t.Errorf("delete dialog should not be open")
	}
}

func TestInsights_WarpChainDisplay(t *testing.T) {
	a, tt, _ := newTestApp(t, nil)
	a.setActiveTab(TabInsights)
	tt.Frame()

	now := time.Now()
	// Record gateway entry with Cloudflare WARP chain
	a.blocker.Logger().RecordAtWithChain("api.cloudflare.com", blocker.SourceGateway, blocker.VerdictAllowed, "geosite-cn", "rule_set(geosite-cn) -> Cloudflare WARP", now)
	tt.Frame()

	entries := a.blocker.Logger().GetEntries(10)
	if len(entries) == 0 {
		t.Fatalf("expected recorded entry")
	}
	if entries[0].Chain != "rule_set(geosite-cn) -> Cloudflare WARP" {
		t.Errorf("unexpected chain: %s", entries[0].Chain)
	}
	if entries[0].Error != "" {
		t.Errorf("unexpected error in entry: %s", entries[0].Error)
	}
}

func TestBuiltinWarp_DirectLatencyProbe(t *testing.T) {
	if testing.Short() || os.Getenv("LIVE") == "" {
		t.Skip("live Cloudflare WARP network test skipped; set LIVE=1 to run")
	}
	a, tt, _ := newTestApp(t, nil)
	freePort, err := runner.AllocateFreePort()
	if err != nil {
		t.Fatalf("failed to allocate free port: %v", err)
	}
	a.setGatewayPort(freePort)
	a.setLogLevel("debug")
	a.warpRegistering = true
	a.setCnDirectWarpEnabled(true)
	tt.Frame()

	var warpSvc *config.Service
	for _, s := range a.servicesSnapshot() {
		if s.IsBuiltinWarp() {
			cp := s
			warpSvc = &cp
			break
		}
	}
	if warpSvc == nil {
		t.Fatalf("expected builtin-warp in services")
	}

	a.warpRegistering = true
	cli := warp.NewClient(nil)
	regCtx, regCancel := context.WithTimeout(context.Background(), 10*time.Second)
	acc, regErr := cli.ProvisionAll(regCtx, a.getCloudflareAccount(), "")
	regCancel()
	t.Logf("ProvisionAll: devID=%s, err=%v", acc.DeviceID, regErr)
	if regErr != nil {
		if strings.Contains(regErr.Error(), "429") {
			t.Skipf("Cloudflare API rate-limited (HTTP 429): %v", regErr)
		}
		t.Fatalf("ProvisionAll failed: %v", regErr)
	}
	if !acc.IsRegistered() {
		t.Skipf("WARP account is not registered, skipping live probe test")
	}
	a.setCloudflareAccountSignal(acc)
	a.warpRegistering = false
	a.commitCloudflare()
	tt.Frame()

	probeURL := a.probeURLForService(*warpSvc)
	t.Logf("Probing URL: %s", probeURL)
	t.Logf("Status of warpSvc: %+v", a.mgr.StatusOf(warpSvc.ID))

	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()

	rtt, err := a.mgr.ProbeServiceCtx(ctx, *warpSvc, probeURL)
	t.Logf("Probe 1 result: rtt=%v, err=%v", rtt, err)
	if err != nil {
		t.Fatalf("first probe failed: %v", err)
	}

	// Second probe should hit the cached endpoint / circuit breaker quickly
	ctx2, cancel2 := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel2()
	rtt2, err2 := a.mgr.ProbeServiceCtx(ctx2, *warpSvc, probeURL)
	t.Logf("Probe 2 (circuit breaker) result: rtt=%v, err=%v", rtt2, err2)
	if err2 != nil {
		t.Fatalf("second probe failed: %v", err2)
	}

	dlCtx, dlCancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer dlCancel()
	bps, dlErr := a.mgr.DownloadTestServiceCtx(dlCtx, *warpSvc, "https://speed.cloudflare.com/__down?bytes=1000000")
	t.Logf("Download test result: speed=%.2f MB/s, err=%v", bps/(1024*1024), dlErr)
	if dlErr != nil {
		t.Fatalf("download test failed: %v", dlErr)
	}
	if a.gatewayLogs != nil {
		for _, l := range a.gatewayLogs.Lines() {
			t.Logf("gateway log: %s", l)
		}
	}
}

func TestDirectWARP_UnhealthyStatusAndDiagnostics(t *testing.T) {
	a, tt, _ := newTestApp(t, nil)
	a.warpRegistering = true
	a.setCnDirectWarpEnabled(true)
	tt.Frame()

	var warpSvc *config.Service
	for _, s := range a.servicesSnapshot() {
		if s.IsBuiltinWarp() {
			cp := s
			warpSvc = &cp
			break
		}
	}
	if warpSvc == nil {
		t.Fatalf("expected builtin-warp in services")
	}

	// 1. When running normally without error, it is healthy
	stNormal := runner.Status{
		State:   runner.StateRunning,
		Latency: 80 * time.Millisecond,
	}
	a.mgr.SetStatus(warpSvc.ID, stNormal)
	if a.isNodeUnhealthy(*warpSvc, stNormal) {
		t.Errorf("expected normal node to be healthy")
	}

	// 2. When probe fails with WARP server dial failure, mark unhealthy
	stUnhealthy := runner.Status{
		State:      runner.StateRunning,
		ProbeError: "warp server (162.159.198.2:443) connection failed: dial tcp 162.159.198.2:443: i/o timeout",
	}
	a.mgr.SetStatus(warpSvc.ID, stUnhealthy)
	if !a.isNodeUnhealthy(*warpSvc, stUnhealthy) {
		t.Fatalf("expected node to be marked unhealthy on probe failure")
	}

	// 2a. When account is not registered yet, diagnosis guides user to register credentials
	diagUnreg, isWarpUnreg, isUnreg := a.diagnoseNodeUnhealthy(*warpSvc, stUnhealthy)
	if !isWarpUnreg || !isUnreg {
		t.Errorf("expected isWarp and isUnregistered to be true")
	}
	if !strings.Contains(diagUnreg, "注册") && !strings.Contains(diagUnreg, "register") {
		t.Errorf("expected unregistered hint, got: %s", diagUnreg)
	}

	// 2b. Once account is registered, diagnosis targets WARP server Anycast network block
	a.mutateStateForTest(func(st *PersistedState) {
		st.Cloudflare.Account.DeviceID = "test-device-id"
		st.Cloudflare.Account.WGPrivateKey = "test-wg-key"
	})
	a.commitCloudflare()

	diag, isWarp, _ := a.diagnoseNodeUnhealthy(*warpSvc, stUnhealthy)
	if !isWarp {
		t.Errorf("expected isWarp to be true")
	}
	if !strings.Contains(diag, "162.159.198.2:443") {
		t.Errorf("expected diagnostic message to mention WARP endpoint, got: %s", diag)
	}
	if !strings.Contains(diag, "并非") && !strings.Contains(diag, "not") {
		t.Errorf("expected diagnostic message to clarify it's not a user config error, got: %s", diag)
	}

	// 3. Render UI frame: should find "不健康" status badge and diagnostic banner
	tt.Frame()
	cat := a.catalog()
	if _, ok := tt.Find(cat.StatusUnhealthy()); !ok {
		t.Errorf("expected '%s' status badge on card", cat.StatusUnhealthy())
	}
	if _, ok := tt.Find(cat.NodeUnhealthyDiagnosticTitle()); !ok {
		t.Errorf("expected '%s' diagnostic title in banner", cat.NodeUnhealthyDiagnosticTitle())
	}

	// 4. Click "前往 Cloudflare 设置" button to switch to TabCloudflare
	if err := tt.Click(cat.ActionGoToCloudflare()); err != nil {
		t.Fatalf("failed to click '%s': %v", cat.ActionGoToCloudflare(), err)
	}
	tt.Frame()
	if a.activeTabID() != TabCloudflare {
		t.Errorf("expected activeTab to switch to TabCloudflare, got %v", a.activeTabID())
	}
}

func TestNodeDrawer_UnhealthyReflected(t *testing.T) {
	a, tt, _ := newTestApp(t, nil)
	a.warpRegistering = true
	a.setCnDirectWarpEnabled(true)
	tt.Frame()

	var warpSvc *config.Service
	for _, s := range a.servicesSnapshot() {
		if s.IsBuiltinWarp() {
			cp := s
			warpSvc = &cp
			break
		}
	}
	if warpSvc == nil {
		t.Fatalf("expected builtin-warp in services")
	}

	// Set status to unhealthy
	stUnhealthy := runner.Status{
		State:      runner.StateRunning,
		ProbeError: "warp server (162.159.198.2:443) connection failed: connection refused",
	}
	a.mgr.SetStatus(warpSvc.ID, stUnhealthy)

	// Open node drawer
	a.setActiveNodeDrawerID(warpSvc.ID)
	tt.Advance(300 * time.Millisecond)
	tt.Frame()

	cat := a.catalog()
	if _, ok := tt.Find(cat.NodeDrawerTitle()); !ok {
		t.Fatalf("expected node drawer to be open")
	}

	// Should show StatusUnhealthy in drawer
	if _, ok := tt.Find(cat.StatusUnhealthy()); !ok {
		t.Errorf("expected drawer to display StatusUnhealthy")
	}
	// Should show diagnostic banner in drawer
	if _, ok := tt.Find(cat.NodeUnhealthyDiagnosticTitle()); !ok {
		t.Errorf("expected drawer to display diagnostic banner")
	}
	assertGraphHealthy(t, tt)
}

func TestDownloadSpeedFailure_DoesNotTriggerUnhealthy(t *testing.T) {
	a, tt, _ := newTestApp(t, nil)
	svc := config.Service{
		ID:       "test-vless-node",
		Name:     "Test VLESS",
		Protocol: config.ProtoVLESS,
	}
	a.updateServices(func(svcs []config.Service) []config.Service {
		return append(svcs, svc)
	})
	a.commitRouting()
	tt.Frame()

	// Download bandwidth test failure shows inline "DownloadFailed" telemetry without marking
	// the node globally Unhealthy or tripping its connectivity circuit breaker.
	stSpeedErr := runner.Status{
		State:      runner.StateRunning,
		SpeedError: "download test failed: context deadline exceeded",
	}
	a.mgr.SetStatus(svc.ID, stSpeedErr)

	if a.isNodeUnhealthy(svc, stSpeedErr) {
		t.Errorf("expected service not to be marked unhealthy from download SpeedError alone")
	}
	if a.tracker.GetScore(svc.ID).IsBroken {
		t.Errorf("expected download SpeedError not to trip connectivity circuit breaker")
	}

	tt.Frame()
	cat := a.catalog()
	if _, ok := tt.Find(cat.StatusUnhealthy()); ok {
		t.Errorf("did not expect StatusUnhealthy badge on card for speed test failure alone")
	}
	if !tt.HasText(cat.DownloadFailed()) {
		t.Errorf("expected %q telemetry indicator when SpeedError is present", cat.DownloadFailed())
	}
}

func TestCloudflarePage_AttachedNodesHealth(t *testing.T) {
	a, tt, _ := newTestApp(t, nil)
	a.warpRegistering = true
	a.setCnDirectWarpEnabled(true)
	tt.Frame()

	var warpSvc *config.Service
	for _, s := range a.servicesSnapshot() {
		if s.IsBuiltinWarp() {
			cp := s
			warpSvc = &cp
			break
		}
	}
	if warpSvc == nil {
		t.Fatalf("expected builtin-warp in services")
	}

	// Mark WARP node unhealthy
	stUnhealthy := runner.Status{
		State:      runner.StateRunning,
		ProbeError: "warp server (162.159.198.2:443) connection failed: timeout",
	}
	a.mgr.SetStatus(warpSvc.ID, stUnhealthy)

	// Switch to Cloudflare tab
	a.setActiveTab(TabCloudflare)
	tt.Frame()

	cat := a.catalog()
	if _, ok := tt.Find(cat.CloudflareWarpAttachedNodes()); !ok {
		t.Fatalf("expected attached nodes card on Cloudflare tab")
	}
	if _, ok := tt.Find(cat.StatusUnhealthy()); !ok {
		t.Errorf("expected StatusUnhealthy badge in attached nodes list")
	}
}

// Regression: a Naive sidecar with auto loopback (:0) and EnableWARP must:
// 1. Keep the parent sidecar startable independently, while rejecting its companion WARP node if GatewayEnabled is false.
// 2. Not prevent the gateway from building while stopped.
// 3. Dynamically sync its allocated port into sing-box outbounds (node-<id> + node-<id>::warp) when started.
func TestNaiveWarp_DynamicPortSyncAndPreStartCheck(t *testing.T) {
	naiveSvc := config.Service{
		ID:            "naive-warp-01",
		Name:          "Naive + WARP",
		Protocol:      config.ProtoNaive,
		Engine:        config.EngineSidecar,
		Listens:       []string{"socks://127.0.0.1:0"},
		Proxies:       []string{"https://user:pass@example.com:443"},
		EnableWARP:    true,
		SplitWarpNode: true,
	}

	a, tt, _ := newTestApp(t, []config.Service{naiveSvc})
	compSvc, ok := a.findService(config.WarpCompanionID(naiveSvc.ID))
	if !ok {
		t.Fatalf("expected companion WARP service %s to be materialized", config.WarpCompanionID(naiveSvc.ID))
	}
	a.setGatewayPort(freeLocalPort(t))
	a.setGatewayEnabled(false)
	a.commitGateway()
	tt.Frame()

	// 1. With GatewayEnabled == false, starting the companion WARP node must fail PreStartChecker.
	if err := a.mgr.Start(compSvc); err == nil {
		t.Fatalf("expected companion WARP Start to fail when GatewayEnabled is false")
	}

	// 2. Enable gateway and start gateway BEFORE starting the :0 sidecar — must succeed
	a.setGatewayEnabled(true)
	a.commitGateway()
	if err := a.startGateway(); err != nil {
		t.Fatalf("startGateway with stopped :0 sidecar failed: %v", err)
	}
	if a.getGateway() == nil {
		t.Fatalf("expected gateway to be running")
	}

	// 3. Start the Naive sidecar -> allocates dynamic port -> sync gateway -> direct & companion outbounds ready
	if err := a.mgr.Start(naiveSvc); err != nil {
		t.Fatalf("mgr.Start failed: %v", err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if a.mgr.StatusOf(naiveSvc.ID).State == runner.StateRunning {
			break
		}
		time.Sleep(2 * time.Millisecond)
	}
	allocPort := a.mgr.AllocatedPorts()[naiveSvc.ID]
	if allocPort <= 0 {
		t.Fatalf("expected non-zero allocated port for started naive sidecar, got %d", allocPort)
	}

	if err := a.ensureGatewaySynced(); err != nil {
		t.Fatalf("ensureGatewaySynced failed: %v", err)
	}
	gw := a.getGateway()
	if gw == nil {
		t.Fatalf("expected gateway after ensureGatewaySynced")
	}
	if _, ok := gw.GetOutbound("node-" + naiveSvc.ID); !ok {
		t.Errorf("expected node-%s outbound in gateway after sidecar start", naiveSvc.ID)
	}
	if _, ok := gw.GetOutbound("node-" + compSvc.ID); !ok {
		t.Errorf("expected node-%s companion masque outbound in gateway after sidecar start", compSvc.ID)
	}
}

// Regression: for WARP-enabled nodes (direct WARP and chained proxy+WARP),
// transient probe/speed-test request failures (e.g. packet loss or target timeout)
// must NOT mark the node as unhealthy unless the WARP tunnel itself failed or
// consecutive failures tripped the circuit breaker.
func TestWARPNode_TransientProbeFailureStaysHealthy(t *testing.T) {
	chainedSvc := config.Service{
		ID:            "vless-warp-health",
		Name:          "VLESS + WARP",
		Protocol:      config.ProtoVLESS,
		EnableWARP:    true,
		SplitWarpNode: true,
	}
	directWarp := config.Service{
		ID:       config.BuiltinWarpServiceID,
		Name:     "Cloudflare WARP",
		Protocol: config.ProtoWARP,
	}

	a, tt, _ := newTestApp(t, []config.Service{chainedSvc, directWarp})
	compSvc, ok := a.findService(config.WarpCompanionID(chainedSvc.ID))
	if !ok {
		t.Fatalf("expected companion WARP service %s", config.WarpCompanionID(chainedSvc.ID))
	}
	a.warpRegistering = true
	a.setCnDirectWarpEnabled(true)
	tt.Frame()

	// 1. Single probe timeout on target URL -> must stay healthy
	stTransientProbe := runner.Status{
		State:      runner.StateRunning,
		ProbeError: "Get \"https://www.gstatic.com/generate_204\": context deadline exceeded",
	}
	a.mgr.SetStatus(compSvc.ID, stTransientProbe)
	if a.isNodeUnhealthy(compSvc, stTransientProbe) {
		t.Errorf("expected chained WARP node to remain healthy on transient probe timeout")
	}
	a.mgr.SetStatus(directWarp.ID, stTransientProbe)
	if a.isNodeUnhealthy(directWarp, stTransientProbe) {
		t.Errorf("expected direct WARP node to remain healthy on transient probe timeout")
	}

	// 2. Single download speed test timeout -> must stay healthy for WARP nodes
	stTransientSpeed := runner.Status{
		State:      runner.StateRunning,
		SpeedError: "download test failed: unexpected EOF",
	}
	if a.isNodeUnhealthy(compSvc, stTransientSpeed) {
		t.Errorf("expected chained WARP node to remain healthy on transient speed test failure")
	}

	// 3. WARP tunnel / registration failure -> must be marked unhealthy
	stWarpErr := runner.Status{
		State:      runner.StateRunning,
		ProbeError: "warp server (162.159.198.2:443) connection failed: i/o timeout",
	}
	if !a.isNodeUnhealthy(compSvc, stWarpErr) {
		t.Errorf("expected chained WARP node to be unhealthy on WARP server tunnel error")
	}
	if !a.isNodeUnhealthy(directWarp, stWarpErr) {
		t.Errorf("expected direct WARP node to be unhealthy on WARP server tunnel error")
	}

	// 4. Circuit breaker tripped on node itself -> must be marked unhealthy
	a.tracker.RecordProbeFailure(compSvc.ID)
	a.tracker.RecordProbeFailure(compSvc.ID)
	a.tracker.RecordProbeFailure(compSvc.ID)
	if !a.isNodeUnhealthy(compSvc, stTransientProbe) {
		t.Errorf("expected chained WARP node to be unhealthy when circuit breaker is tripped")
	}
}

func TestCloudflareWarpTransport_ModeSelectionUpdatesState(t *testing.T) {
	a, tt, _ := newTestApp(t, nil)
	a.setActiveTab(TabCloudflare)
	tt.Frame()

	cat := a.catalog()
	if err := tt.Click(cat.CloudflareWarpTransportMasque()); err != nil {
		t.Fatalf("click MASQUE mode: %v", err)
	}
	tt.Frame()
	if got := a.cloudflareConfig().DefaultMode; got != warp.ModeMASQUE {
		t.Fatalf("expected DefaultMode = %q, got %q", warp.ModeMASQUE, got)
	}

	if err := tt.Click(cat.CloudflareWarpTransportWireGuard()); err != nil {
		t.Fatalf("click WireGuard mode: %v", err)
	}
	tt.Frame()
	if got := a.cloudflareConfig().DefaultMode; got != warp.ModeWireGuard {
		t.Fatalf("expected DefaultMode = %q, got %q", warp.ModeWireGuard, got)
	}
}

func TestCloudflareWarpEndpointScan_OneClickAndCandidateSwitchAndReset(t *testing.T) {
	a, tt, _ := newTestApp(t, nil)
	a.setActiveTab(TabCloudflare)

	// Install mock scanner returning deterministic Anycast candidates with loss rate
	a.warpEndpointScanner = func(ctx context.Context, opts warp.ScanOptions) ([]warp.EndpointCandidateResult, error) {
		return []warp.EndpointCandidateResult{
			{Endpoint: "162.159.198.5:443", Protocol: "h3", RTT: 14 * time.Millisecond, LossRate: 0},
			{Endpoint: "162.159.198.2:8443", Protocol: "h2", RTT: 28 * time.Millisecond, LossRate: 0.33},
		}, nil
	}

	tt.Frame()
	cat := a.catalog()

	// Scroll Cloudflare page so the Clean Endpoint & Scan section is inside the test viewport
	a.cloudflareUI.scroll.ScrollTo(0, 350)
	tt.Frame()

	// 1. Click One-Click Scan button
	if err := tt.Click(cat.CloudflareWarpScanBtn()); err != nil {
		t.Fatalf("click scan button: %v", err)
	}

	// Wait for background scan goroutine to dispatch UI update
	waitForUI(t, a, tt, 2*time.Second, func() bool {
		return !a.warpScanning && len(a.warpScanResults) == 2
	})
	if a.warpScanning {
		t.Fatalf("expected scan to finish")
	}
	if cf := a.cloudflareConfig(); cf.CleanIP != "162.159.198.5" || cf.CleanPort != 443 {
		t.Fatalf("expected fastest endpoint 162.159.198.5:443 to be auto-filled, got %s:%d", cf.CleanIP, cf.CleanPort)
	}
	if a.cloudflareUI.warpCleanEndpointInput.Peek() != "162.159.198.5:443" {
		t.Fatalf("expected input field updated to 162.159.198.5:443, got %q", a.cloudflareUI.warpCleanEndpointInput.Peek())
	}

	// 2. Click second candidate pill to switch CleanIP:CleanPort
	tt.Frame()
	secondLabel := "162.159.198.2:8443 (28ms · 33% loss · h2)"
	if err := tt.Click(secondLabel); err != nil {
		t.Fatalf("click candidate pill %q: %v", secondLabel, err)
	}
	tt.Frame()
	if cf := a.cloudflareConfig(); cf.CleanIP != "162.159.198.2" || cf.CleanPort != 8443 {
		t.Fatalf("expected switched endpoint 162.159.198.2:8443, got %s:%d", cf.CleanIP, cf.CleanPort)
	}

	// 3. Click Reset Auto button to clear CleanIP/CleanPort back to automatic per-network selection
	if err := tt.Click(cat.CloudflareWarpResetAutoBtn()); err != nil {
		t.Fatalf("click reset auto button: %v", err)
	}
	tt.Frame()
	if cf := a.cloudflareConfig(); cf.CleanIP != "" || cf.CleanPort != 0 {
		t.Fatalf("expected CleanIP/CleanPort cleared after reset, got %s:%d", cf.CleanIP, cf.CleanPort)
	}
}

func TestCollectNodeServerIPs_IncludesWARPAnycastCIDRs(t *testing.T) {
	a, _, _ := newTestApp(t, nil)
	ips := a.collectNodeServerIPs()
	wantCIDRs := []string{"162.159.192.0/24", "162.159.198.0/24", "188.114.96.0/22"}
	for _, want := range wantCIDRs {
		found := false
		for _, got := range ips {
			if got == want {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("expected %s in collectNodeServerIPs(), got %v", want, ips)
		}
	}
}

func TestCloudflarePage_ProgressiveDisclosureAndAttachedNodeDrawer(t *testing.T) {
	chainedSvc := config.Service{
		ID:            "vless-warp-drawer",
		Name:          "JP-VLESS-WARP",
		Protocol:      config.ProtoVLESS,
		Server:        "jp.example.com",
		ServerPort:    443,
		UUID:          "11111111-2222-3333-4444-555555555555",
		EnableWARP:    true,
		SplitWarpNode: true,
	}
	a, tt, _ := newTestApp(t, []config.Service{chainedSvc})
	a.setActiveTab(TabCloudflare)
	tt.Resize(960, 900)
	tt.Frame()

	cat := a.catalog()

	// 1. License form and Advanced settings are collapsed by default
	if _, ok := tt.Find(cat.CloudflareWarpLicenseBindBtn()); ok {
		t.Fatalf("expected license bind form to be collapsed initially")
	}
	if _, ok := tt.Find(cat.CloudflareWarpProbeURL()); ok {
		t.Fatalf("expected advanced probe URL input to be collapsed initially")
	}

	// 2. Toggle WARP+ License form open
	if err := tt.Click(cat.CloudflareWarpLicenseToggleBtn()); err != nil {
		t.Fatalf("click license toggle: %v", err)
	}
	tt.Frame()
	if !a.cloudflareUI.warpShowLicenseForm.Peek() {
		t.Fatalf("expected warpShowLicenseForm to be true")
	}
	if _, ok := tt.Find(cat.CloudflareWarpLicenseBindBtn()); !ok {
		t.Fatalf("expected license bind button after expanding form")
	}
	// Collapse it again so below-the-fold layout stays reachable
	if err := tt.Click(cat.CloudflareWarpLicenseToggleBtn()); err != nil {
		t.Fatalf("collapse license toggle: %v", err)
	}
	tt.Frame()

	// 3. Chained default protocol switches summary dynamically
	if !tt.HasText(cat.CloudflareWarpTransportWireGuardSummary()) {
		t.Fatalf("expected WireGuard chained summary initially")
	}
	if err := tt.Click("btn-warp-chained-masque"); err != nil {
		t.Fatalf("click chained MASQUE segment: %v", err)
	}
	tt.Frame()
	if got := a.cloudflareConfig().ChainedMode; got != warp.ModeMASQUE {
		t.Fatalf("expected ChainedMode = %q, got %q", warp.ModeMASQUE, got)
	}
	if !tt.HasText(cat.CloudflareWarpTransportMasqueSummary()) {
		t.Fatalf("expected MASQUE chained summary after switching segment")
	}

	// 4. Scroll down to attached nodes and Advanced settings
	a.cloudflareUI.scroll.ScrollTo(0, 450)
	tt.Frame()

	// Click attached companion WARP node row -> opens NodeDrawer for companion service
	compID := config.WarpCompanionID(chainedSvc.ID)
	compSvc, _ := a.findService(compID)
	if err := tt.Click(compSvc.Name); err != nil {
		t.Fatalf("click attached node row: %v", err)
	}
	tt.Frame()
	if a.drawers.nodeID.Peek() != compID {
		t.Fatalf("expected activeNodeDrawerID = %q, got %q", compID, a.drawers.nodeID.Peek())
	}
	a.setActiveNodeDrawerID("")
	tt.Frame()

	// 5. Expand Advanced Network Settings and verify ProbeURL persistence + reset
	if err := tt.Click(cat.CloudflareWarpAdvancedTitle()); err != nil {
		t.Fatalf("click advanced settings header: %v", err)
	}
	tt.Frame()
	if !a.cloudflareUI.warpShowAdvanced.Peek() {
		t.Fatalf("expected warpShowAdvanced = true")
	}
	a.cloudflareUI.scroll.ScrollTo(0, 550)
	tt.Frame()

	probeRect, ok := tt.Find(cat.CloudflareWarpProbeURL())
	if !ok {
		t.Fatalf("expected probe URL label after expanding advanced settings")
	}
	// Click inside the TextInput directly below the Probe URL label
	tt.ClickAt(ui.Point{X: probeRect.X + 60, Y: probeRect.Y + probeRect.H + 16})
	tt.Type("http://example.com/204")
	tt.Frame()
	if got := a.cloudflareConfig().ProbeURL; got != "http://example.com/204" {
		t.Fatalf("expected ProbeURL persisted, got %q", got)
	}
	if err := tt.Click(cat.CloudflareWarpResetDefaultBtn()); err != nil {
		t.Fatalf("click reset probe URL: %v", err)
	}
	tt.Frame()
	if got := a.cloudflareConfig().ProbeURL; got != "" {
		t.Fatalf("expected ProbeURL cleared after reset, got %q", got)
	}
	assertGraphHealthy(t, tt)
}

func TestCloudflareTunnelView_GatewayHintPasteAndIdleBudget(t *testing.T) {
	a, tt, _ := newTestApp(t, nil)
	a.setActiveTab(TabCloudflare)
	a.setCloudflareSubTab(1)
	a.setGatewayEnabled(false)
	a.commitGateway()
	tt.Frame()

	cat := a.catalog()

	// 1. Enable Tunnel while Gateway is off -> shows need-gateway banner
	if err := tt.Click(cat.CloudflareTunnelEnable()); err != nil {
		t.Fatalf("click tunnel enable: %v", err)
	}
	tt.Frame()
	if !a.cloudflareConfig().Tunnel.Enabled {
		t.Fatalf("expected Tunnel.Enabled = true")
	}
	if !tt.HasText(cat.CloudflareTunnelNeedGatewayHint()) {
		t.Fatalf("expected gateway dependency hint when GatewayEnabled is false")
	}

	// 2. Paste Tunnel Token from clipboard
	a.testShell().WriteClipboard("tok-paste-987654")
	if err := tt.Click(cat.CloudflareTunnelPasteToken()); err != nil {
		t.Fatalf("click paste tunnel token: %v", err)
	}
	tt.Frame()
	if got := a.cloudflareConfig().Tunnel.Token; got != "tok-paste-987654" {
		t.Fatalf("expected pasted token, got %q", got)
	}

	// 3. Toggle token visibility
	if err := tt.Click(cat.CloudflareTunnelShowToken()); err != nil {
		t.Fatalf("click show token: %v", err)
	}
	tt.Frame()
	if !a.cloudflareUI.tunnelTokenVisible.Peek() {
		t.Fatalf("expected tunnelTokenVisible = true")
	}

	// 4. Verify idle frame budget on both Cloudflare subtabs
	tt.Advance(500 * time.Millisecond)
	tt.Frame()
	if tt.Animating() || tt.FrameRequested() {
		t.Fatalf("idle Cloudflare Tunnel view should not continuously request animation frames")
	}
	a.setCloudflareSubTab(0)
	tt.Advance(500 * time.Millisecond)
	tt.Frame()
	if tt.Animating() || tt.FrameRequested() {
		t.Fatalf("idle Cloudflare WARP view should not continuously request animation frames")
	}
	assertGraphHealthy(t, tt)
}

func TestCloudflare_PresetSplitMigrationAndSingleSourceToggle(t *testing.T) {
	a, tt, _ := newTestApp(t, nil)

	// 1. Simulate legacy state.json where preset-lan-direct had ActionWarp + DirectWarpEnabled=true and preset-cn-direct was absent.
	legacyState := PersistedState{
		Language:    "zh-Hans",
		GatewayPort: freeLocalPort(t),
		Cloudflare: warp.Config{
			DirectWarpEnabled: true,
		},
		RoutingRules: []routing.Rule{
			{
				ID:      "preset-block-ads",
				Name:    "广告拦截",
				Enabled: true,
				GeoSite: []string{"category-ads-all"},
				Action:  routing.RouteAction{Type: routing.ActionBlock},
			},
			{
				ID:           "preset-lan-direct",
				Name:         "直连",
				Enabled:      true,
				GeoSite:      []string{"cn"},
				GeoIP:        []string{"cn", "private"},
				IPCidr:       []string{"192.168.0.0/16"},
				DomainSuffix: []string{"local"},
				Action:       routing.RouteAction{Type: routing.ActionWarp},
			},
		},
	}
	rawLegacy, err := json.Marshal(legacyState)
	if err != nil {
		t.Fatalf("marshal legacyState: %v", err)
	}
	if err := os.WriteFile(a.stateFilePath(), rawLegacy, 0o600); err != nil {
		t.Fatalf("write legacy state: %v", err)
	}

	// Reload from disk to exercise loadState() migration
	a.warpRegistering = true
	a.loadState()
	tt.Frame()

	if a.cloudflareConfig().DirectWarpEnabled {
		t.Fatalf("expected legacy DirectWarpEnabled to be cleared after migration")
	}

	var lanRule, cnRule *routing.Rule
	rulesAfter := a.routingRulesSnapshot()
	for i := range rulesAfter {
		switch rulesAfter[i].ID {
		case "preset-lan-direct":
			lanRule = &rulesAfter[i]
		case "preset-cn-direct":
			cnRule = &rulesAfter[i]
		}
	}
	if lanRule == nil || cnRule == nil {
		t.Fatalf("expected both preset-lan-direct and preset-cn-direct after migration")
	}
	if lanRule.Action.Type != routing.ActionDirect {
		t.Fatalf("expected preset-lan-direct restored to ActionDirect, got %+v", lanRule.Action)
	}
	if len(lanRule.GeoSite) != 0 || len(lanRule.GeoIP) != 1 || lanRule.GeoIP[0] != "private" {
		t.Fatalf("expected preset-lan-direct split to LAN-only criteria, got GeoSite=%v GeoIP=%v", lanRule.GeoSite, lanRule.GeoIP)
	}
	if !cnRule.Action.TargetsNode(config.BuiltinWarpServiceID) {
		t.Fatalf("expected preset-cn-direct migrated to target builtin-warp, got %+v", cnRule.Action)
	}
	if !a.isCnDirectWarpEnabled() || !a.isBuiltinWarpNeeded() {
		t.Fatalf("expected isCnDirectWarpEnabled and isBuiltinWarpNeeded to reflect migrated preset-cn-direct")
	}

	// 2. Toggle Direct -> WARP switch on Cloudflare tab and verify preset-cn-direct updates directly.
	a.setActiveTab(TabCloudflare)
	a.setCloudflareSubTab(0)
	tt.Frame()
	if err := tt.Click("toggle-direct-warp-takeover"); err != nil {
		t.Fatalf("click toggle-direct-warp-takeover: %v", err)
	}
	tt.Frame()

	if a.isCnDirectWarpEnabled() || a.isBuiltinWarpNeeded() {
		t.Fatalf("expected Direct -> WARP toggle off to clear builtin-warp from preset-cn-direct")
	}
	for _, r := range a.routingRulesSnapshot() {
		if r.ID == "preset-cn-direct" && r.Action.Type != routing.ActionDirect {
			t.Fatalf("expected preset-cn-direct to revert to ActionDirect, got %+v", r.Action)
		}
		if r.ID == "preset-lan-direct" && r.Action.Type != routing.ActionDirect {
			t.Fatalf("expected preset-lan-direct to remain ActionDirect, got %+v", r.Action)
		}
	}
}

// Regression test: auto-enrolling WARP credentials from a running gateway must
// persist the account without restarting the active gateway (which previously
// deadlocked headless mode on eng.Close() and interrupted live GUI dials).
func TestCloudflareAccountUpdate_DoesNotRestartOrDeadlockGateway(t *testing.T) {
	a, _, _ := newTestApp(t, nil)
	a.win = nil // Exercise headless synchronous dispatchUI path.
	a.setUIQueueEnabled(false)
	a.setGatewayPort(freeLocalPort(t))
	a.setGatewayEnabled(true)
	a.commitGateway()
	if err := a.startGateway(); err != nil {
		t.Fatalf("startGateway failed: %v", err)
	}
	defer a.stopGateway()

	origGw := a.getGateway()
	if origGw == nil {
		t.Fatalf("expected running gateway")
	}

	updated := warp.Account{
		DeviceID:         "auto-wg-dev",
		WGPrivateKey:     "wg-priv-secret",
		MASQUEDeviceID:   "auto-masque-dev",
		MASQUEPrivateKey: "masque-priv-secret",
		Reserved:         []uint8{1, 2, 3},
	}
	a.handleGatewayCloudflareAccountUpdate(origGw, updated)

	if a.getGateway() != origGw {
		t.Fatalf("expected gateway instance to remain running without restart")
	}
	if gotAcc := a.getCloudflareAccount(); gotAcc.DeviceID != "auto-wg-dev" || gotAcc.MASQUEDeviceID != "auto-masque-dev" {
		t.Fatalf("expected state Cloudflare account updated, got %+v", gotAcc)
	}

	// Subsequent saveState/ensureGatewaySynced must keep the same gateway alive.
	a.saveState()
	if err := a.ensureGatewaySynced(); err != nil {
		t.Fatalf("ensureGatewaySynced failed: %v", err)
	}
	if a.getGateway() != origGw {
		t.Fatalf("expected saveState + ensureGatewaySynced not to restart gateway")
	}

	// Verify secrets were written without dropping keys.
	var reloaded warp.Config
	a.readCloudflareSecrets(&reloaded)
	if reloaded.Account.WGPrivateKey != "wg-priv-secret" || reloaded.Account.MASQUEPrivateKey != "masque-priv-secret" {
		t.Fatalf("expected Cloudflare secrets persisted, got %+v", reloaded.Account)
	}

	// Stale persistence snapshots (older stateRev) must not overwrite newer credentials on disk.
	staleSnap := a.exportPersistedState()
	staleSnap.Cloudflare.Account = warp.Account{DeviceID: "stale-dev", WGPrivateKey: "stale-priv"}
	a.persistStateFiles(staleSnap, 1)
	var afterStale warp.Config
	a.readCloudflareSecrets(&afterStale)
	if afterStale.Account.WGPrivateKey != "wg-priv-secret" {
		t.Fatalf("expected stale snapshot rev=1 not to overwrite newer secrets, got %+v", afterStale.Account)
	}

	// Concurrent MASQUE enrollment on cur must be preserved when WG registration finishes.
	merged := mergeRegisteredWarpAccount(
		warp.Account{MASQUEDeviceID: "live-masque-dev", MASQUEPrivateKey: "live-masque-priv"},
		warp.Account{},
		warp.Account{DeviceID: "new-wg-dev", WGPrivateKey: "new-wg-priv", MASQUEDeviceID: "reg-masque", MASQUEPrivateKey: "reg-priv"},
	)
	if merged.DeviceID != "new-wg-dev" || merged.MASQUEPrivateKey != "live-masque-priv" {
		t.Fatalf("expected merged account to keep live MASQUE key while updating WG, got %+v", merged)
	}

	// Concurrent account update + stopGateway must never ABBA-deadlock or race.
	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := 0; i < 10; i++ {
			a.handleGatewayCloudflareAccountUpdate(origGw, updated)
		}
	}()
	a.stopGateway()
	<-done
}

// Regression: the Cloudflare page's Attached Nodes section previously rendered a generic
// "<PROTO> ➔ WARP" pill without the actual WARP transport protocol (and omitted the protocol
// badge for direct WARP nodes), diverging from the main node cards and drawer.
func TestCloudflarePage_AttachedNodesShowsActualWarpTransportBadges(t *testing.T) {
	naiveSvc := config.Service{
		ID:            "cf-naive-warp",
		Name:          "CF-Naive-WARP",
		Protocol:      config.ProtoNaive,
		Engine:        config.EngineSidecar,
		Listens:       []string{"socks://127.0.0.1:1080"},
		Proxies:       []string{"https://user:pass@example.com:443"},
		EnableWARP:    true,
		SplitWarpNode: true,
		WARPConfig:    &config.WarpNodeConfig{Transport: config.WarpTransportWireGuard},
	}
	vlessSvc := config.Service{
		ID:            "cf-vless-warp",
		Name:          "CF-VLESS-WARP",
		Protocol:      config.ProtoVLESS,
		Server:        "vless.example.com",
		ServerPort:    443,
		UUID:          "11111111-1111-1111-1111-111111111111",
		EnableWARP:    true,
		SplitWarpNode: true,
	}
	directSvc := config.Service{
		ID:       "cf-direct-warp",
		Name:     "CF-Direct-WARP",
		Protocol: config.ProtoWARP,
	}

	a, tt, _ := newTestApp(t, []config.Service{naiveSvc, vlessSvc, directSvc})
	a.setActiveTab(TabCloudflare)
	tt.Resize(960, 900)
	tt.Frame()
	a.cloudflareUI.scroll.ScrollTo(0, 450)
	tt.Frame()

	if !tt.HasText("CF-Naive-WARP · WARP") || !tt.HasText("WARP · MASQUE H2") {
		t.Fatalf("expected Naive+WARP companion row to show 'CF-Naive-WARP · WARP' and 'WARP · MASQUE H2', texts: %v", tt.Texts())
	}
	if !tt.HasText("CF-VLESS-WARP · WARP") || !tt.HasText("WARP · WG") {
		t.Fatalf("expected VLESS+WARP companion row to show 'CF-VLESS-WARP · WARP' and 'WARP · WG', texts: %v", tt.Texts())
	}
	if !tt.HasText(a.catalog().CloudflareWarpDirectBadge()) || !tt.HasText("WARP · MASQUE") {
		t.Fatalf("expected direct WARP row to show direct badge and 'WARP · MASQUE'")
	}
}

// Regression: when a :0 sidecar finishes starting while startGatewayLocked() is mid-restart,
// lastGatewaySig must still reflect the ports passed into boxengine.New so ensureGatewaySynced()
// detects the new port and rebuilds the gateway with node-<id>.
func TestSidecar_StartGatewayLockedPreservesBuiltPortsForSig(t *testing.T) {
	naiveSvc := config.Service{
		ID:       "naive-sig-race-01",
		Name:     "Naive Sig Race",
		Protocol: config.ProtoNaive,
		Engine:   config.EngineSidecar,
		Listens:  []string{"socks://127.0.0.1:0"},
		Proxies:  []string{"https://user:pass@example.com:443"},
	}

	a, _, _ := newTestApp(t, []config.Service{naiveSvc})
	a.setGatewayPort(freeLocalPort(t))
	a.setGatewayEnabled(true)
	a.commitGateway()

	// Build initial gateway while sidecar is stopped (node outbound is omitted).
	if err := a.startGateway(); err != nil {
		t.Fatalf("startGateway failed: %v", err)
	}
	defer a.stopGateway()

	if _, ok := a.getGateway().GetOutbound(naiveSvc.ID); ok {
		t.Fatalf("expected no node-%s outbound while sidecar is stopped", naiveSvc.ID)
	}

	// Simulate sidecar reaching StateRunning with an allocated port.
	a.mgr.SetStatus(naiveSvc.ID, runner.Status{
		State:         runner.StateRunning,
		AllocatedPort: freeLocalPort(t),
	})

	if err := a.ensureGatewaySynced(); err != nil {
		t.Fatalf("ensureGatewaySynced failed: %v", err)
	}
	ob, ok := a.getGateway().GetOutbound(naiveSvc.ID)
	if !ok || ob.Type() != "socks" {
		t.Fatalf("expected node-%s outbound type=socks after ensureGatewaySynced, got ok=%v ob=%v", naiveSvc.ID, ok, ob)
	}
}

type blockingTailnetClient struct {
	armed   atomic.Bool
	release chan struct{}
}

func (b *blockingTailnetClient) Status(ctx context.Context) (*ipnstate.Status, error) {
	if !b.armed.Load() {
		return &ipnstate.Status{BackendState: "Running"}, nil
	}
	select {
	case <-b.release:
		return &ipnstate.Status{BackendState: "Running"}, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (b *blockingTailnetClient) SetExitNode(context.Context, string) error  { return nil }
func (b *blockingTailnetClient) SetUseExitNode(context.Context, bool) error { return nil }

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

	a.editor.name.Set("My Direct WARP")
	a.editor.setProtocolIndex(warpProtoIndex)
	a.editor.warpModeIndex.Set(0) // MASQUE (index 0 for direct WARP)
	a.editor.warpEndpoint.Set("162.159.198.2:443")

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

	a.editor.enableWARP.Set(true)
	a.editor.warpModeIndex.Set(1) // WireGuard (default for chained proxy+WARP)
	a.editor.warpEndpoint.Set("162.159.192.1:2408")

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
	a.setActiveTab(TabCloudflare)
	tt.Frame()

	sigNoWarpBefore := a.gatewayConfigSignature()
	cat := a.catalog()

	// Toggle Prefer H2 on Cloudflare page: with no WARP nodes configured, the gateway config
	// does not change and must not trigger a restart.
	if err := tt.Click(cat.CloudflareWarpPreferH2()); err != nil {
		t.Fatalf("click CloudflareWarpPreferH2: %v", err)
	}
	tt.Frame()
	if !a.cloudflareConfig().MasquePreferH2 {
		t.Fatalf("expected Cloudflare.MasquePreferH2 to become true")
	}
	if sigNoWarpAfter := a.gatewayConfigSignature(); sigNoWarpBefore != sigNoWarpAfter {
		t.Fatalf("expected gatewayConfigSignature unchanged when MasquePreferH2 is toggled without any WARP nodes")
	}

	// Once a WARP node exists, toggling global MasquePreferH2 must change the gateway signature.
	a.updateServices(func(svcs []config.Service) []config.Service {
		return append(svcs, config.Service{
			ID:       "svc-warp-inherit",
			Name:     "WARP Inherit",
			Engine:   config.EngineSingBox,
			Protocol: config.ProtoWARP,
		})
	})
	sigWithWarpTrue := a.gatewayConfigSignature()
	if err := tt.Click(cat.CloudflareWarpPreferH2()); err != nil {
		t.Fatalf("toggle CloudflareWarpPreferH2 off: %v", err)
	}
	tt.Frame()
	if sigWithWarpFalse := a.gatewayConfigSignature(); sigWithWarpTrue == sigWithWarpFalse {
		t.Fatalf("expected gatewayConfigSignature to change when MasquePreferH2 is toggled with a WARP node present")
	}
	if err := tt.Click(cat.CloudflareWarpPreferH2()); err != nil {
		t.Fatalf("toggle CloudflareWarpPreferH2 back on: %v", err)
	}
	tt.Frame()

	// Node editor inherits global MasquePreferH2 for new WARP nodes and persists per-node setting
	a.openCreateServiceDialog()
	tt.Frame()
	for i, p := range editorProtocols {
		if p == config.ProtoWARP {
			a.editor.setProtocolIndex(i)
			break
		}
	}
	a.editor.name.Set("WARP H2 First")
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
	a.updateServices(func(svcs []config.Service) []config.Service {
		return append(svcs, svc)
	})
	sigNodeFalse := a.gatewayConfigSignature()
	trueVal := true
	a.updateServices(func(svcs []config.Service) []config.Service {
		svcs[len(svcs)-1].WARPConfig.MasquePreferH2 = &trueVal
		return svcs
	})
	sigNodeTrue := a.gatewayConfigSignature()
	if sigNodeFalse == sigNodeTrue {
		t.Fatalf("expected gatewayConfigSignature to distinguish per-node MasquePreferH2 false vs true")
	}

	// Regression: changing WARPConfig struct pointer with identical field values must not change signature
	// (otherwise syncBuiltinWarpService allocating a new WarpNodeConfig restarts the gateway and resets circuit breakers).
	copyVal := true
	a.updateServices(func(svcs []config.Service) []config.Service {
		svcs[len(svcs)-1].WARPConfig = &config.WarpNodeConfig{
			Transport:      svc.WARPConfig.Transport,
			MasquePreferH2: &copyVal,
		}
		return svcs
	})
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
	a.mutateStateForTest(func(st *PersistedState) {
		st.Cloudflare.ChainedMode = warp.ModeWireGuard
	})
	a.commitCloudflare()

	// 1. Toggle EnableWARP in node editor -> must persist MASQUE + PreferH2=true, never WireGuard.
	tt.Resize(960, 900)
	a.openEditServiceDialog(naiveSvc)
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	a.editor.scroll.ScrollTo(0, 400)
	tt.Frame()
	if err := tt.Click(a.catalog().NodeEditorEnableWarp()); err != nil {
		t.Fatalf("toggle enable warp: %v", err)
	}
	tt.Frame()
	if !a.editor.enableWARP.Peek() {
		t.Fatalf("expected editor.enableWARP to become true")
	}
	// By default SplitWarpNode is false (inline mode, same as before); toggling it enables companion splitting.
	inlineBuilt, err := a.buildServiceFromEditor()
	if err != nil {
		t.Fatalf("buildServiceFromEditor inline failed: %v", err)
	}
	if !inlineBuilt.HasInlineWARP() || inlineBuilt.SplitWarpNode {
		t.Fatalf("expected default EnableWARP without split toggle to remain inline WARP, got %+v", inlineBuilt)
	}
	if err := tt.Click(a.catalog().NodeEditorSplitWarpCompanion()); err != nil {
		t.Fatalf("toggle split warp companion: %v", err)
	}
	tt.Frame()

	built, err := a.buildServiceFromEditor()
	if err != nil {
		t.Fatalf("buildServiceFromEditor failed: %v", err)
	}
	if !built.SplitWarpNode {
		t.Fatalf("expected built.SplitWarpNode=true after clicking sub-option")
	}
	if built.WARPConfig == nil || built.WARPConfig.Transport != config.WarpTransportMasque {
		t.Fatalf("expected Naive+WARP to save WarpTransportMasque, got %+v", built.WARPConfig)
	}
	if built.WARPConfig.MasquePreferH2 == nil || !*built.WARPConfig.MasquePreferH2 {
		t.Fatalf("expected Naive+WARP to save MasquePreferH2=true, got %+v", built.WARPConfig)
	}

	// 2. Legacy persisted state with Transport="wireguard" on Naive+WARP must normalize on load
	// and render "➔ WARP · MASQUE H2" (not "WARP · WG") on the node card.
	a.dismissEditorDrawer(false)
	legacy := naiveSvc
	legacy.EnableWARP = true
	legacy.SplitWarpNode = true
	legacy.WARPConfig = &config.WarpNodeConfig{Transport: config.WarpTransportWireGuard}
	a.setServices([]config.Service{legacy})
	a.commitRouting()

	a.loadState()
	tt.Frame()
	tt.Advance(300 * time.Millisecond)

	reloaded := a.servicesSnapshot()[0]
	if reloaded.WARPConfig == nil || reloaded.WARPConfig.Transport != config.WarpTransportMasque {
		t.Fatalf("expected loadState to normalize Naive+WARP transport to masque, got %+v", reloaded.WARPConfig)
	}
	if reloaded.WARPConfig.MasquePreferH2 == nil || !*reloaded.WARPConfig.MasquePreferH2 {
		t.Fatalf("expected loadState to normalize Naive+WARP MasquePreferH2=true, got %+v", reloaded.WARPConfig)
	}
	comp, ok := a.findService(config.WarpCompanionID(reloaded.ID))
	if !ok {
		t.Fatalf("expected companion WARP service %s after loadState", config.WarpCompanionID(reloaded.ID))
	}
	if comp.WARPConfig == nil || comp.WARPConfig.Transport != config.WarpTransportMasque {
		t.Fatalf("expected companion WARP transport normalized to masque, got %+v", comp.WARPConfig)
	}
	if !tt.HasText("WARP · MASQUE H2 · Sing-Box") {
		t.Fatalf("expected companion card on node list to show 'WARP · MASQUE H2 · Sing-Box', got texts: %v", tt.Texts())
	}
	if err := tt.Click(comp.Name); err != nil {
		t.Fatalf("open companion node drawer: %v", err)
	}
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	if !tt.HasText(reloaded.Name + " ➔ WARP · MASQUE H2") {
		t.Fatalf("expected companion node drawer to show '%s ➔ WARP · MASQUE H2', got texts: %v", reloaded.Name, tt.Texts())
	}
	if tt.HasText("WARP · WG") {
		t.Fatalf("companion node drawer must not show 'WARP · WG' for Naive sidecar node")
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
		ID:            "naive-warp-disable-01",
		Name:          "Naive Sidecar WARP",
		Protocol:      config.ProtoNaive,
		Engine:        config.EngineSidecar,
		Listens:       []string{"socks://127.0.0.1:0"},
		Proxies:       []string{"https://user:pass@example.com:443"},
		EnableWARP:    true,
		SplitWarpNode: true,
	}

	a, tt, _ := newTestApp(t, []config.Service{naiveSvc})
	a.setGatewayPort(freeLocalPort(t))
	a.setGatewayEnabled(true)
	a.commitGateway()
	if err := a.startGateway(); err != nil {
		t.Fatalf("startGateway failed: %v", err)
	}
	defer a.stopGateway()

	if err := a.mgr.Start(naiveSvc); err != nil {
		t.Fatalf("mgr.Start failed: %v", err)
	}
	defer a.mgr.StopAll()

	compID := config.WarpCompanionID(naiveSvc.ID)
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if a.mgr.StatusOf(naiveSvc.ID).State == runner.StateRunning {
			if gw := a.getGateway(); gw != nil {
				if _, ok := gw.GetOutbound(compID); ok {
					break
				}
			}
		}
		time.Sleep(2 * time.Millisecond)
	}

	gwBefore := a.getGateway()
	if gwBefore == nil {
		t.Fatalf("expected running gateway")
	}
	obBefore, ok := gwBefore.GetOutbound(compID)
	if !ok || obBefore.Type() != "masque" {
		t.Fatalf("expected node-%s outbound type=masque before disabling WARP, got ok=%v ob=%v", compID, ok, obBefore)
	}
	if _, ok := gwBefore.GetOutbound(naiveSvc.ID); !ok {
		t.Fatalf("expected node-%s before disabling WARP", naiveSvc.ID)
	}
	if !gwBefore.IsChainedWarp(compID) {
		t.Fatalf("expected IsChainedWarp(%s)=true before disabling WARP", compID)
	}

	// Open editor, toggle WARP off, and save while the sidecar is running.
	tt.Resize(960, 900)
	a.openEditServiceDialog(a.servicesSnapshot()[0])
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	a.editor.scroll.ScrollTo(0, 400)
	tt.Frame()
	if err := tt.Click(a.catalog().NodeEditorEnableWarp()); err != nil {
		t.Fatalf("toggle disable warp: %v", err)
	}
	tt.Frame()
	if a.editor.enableWARP.Peek() {
		t.Fatalf("expected editor.enableWARP to become false")
	}
	a.saveEditorService()

	if a.servicesSnapshot()[0].EnableWARP {
		t.Fatalf("expected saved service EnableWARP=false")
	}
	if _, stillHasComp := a.findService(compID); stillHasComp {
		t.Fatalf("expected companion %s to be removed when WARP disabled", compID)
	}

	// Wait for restarted sidecar and async ensureGatewaySynced() to converge.
	deadline = time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if a.mgr.StatusOf(naiveSvc.ID).State == runner.StateRunning {
			if gw := a.getGateway(); gw != nil {
				if _, hasComp := gw.GetOutbound(compID); !hasComp {
					if ob, ok := gw.GetOutbound(naiveSvc.ID); ok && ob.Type() == "socks" {
						break
					}
				}
			}
		}
		time.Sleep(2 * time.Millisecond)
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
	if _, ok := gwAfter.GetOutbound(compID); ok {
		t.Fatalf("expected companion %s to be removed after disabling WARP", compID)
	}
	if gwAfter.IsChainedWarp(compID) {
		t.Fatalf("expected IsChainedWarp(%s)=false after disabling WARP", compID)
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
	a.mutateStateForTest(func(st *PersistedState) {
		st.TailnetEnabled = true
		st.TailnetMode = string(tailnet.ModeHost)
	})
	blockingClient := &blockingTailnetClient{release: releaseTailnet}
	a.tailnetMgr = tailnet.NewManager(a.snapshotState().tailnetConfig(), tailnet.NewDetectorWithClient(blockingClient))
	defer a.tailnetMgr.Close()
	a.tailnetMgr.Refresh(context.Background())

	a.setGatewayPort(freeLocalPort(t))
	a.setGatewayEnabled(true)
	a.commitGateway()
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
		time.Sleep(2 * time.Millisecond)
	}

	tt.Resize(960, 900)
	a.openEditServiceDialog(a.servicesSnapshot()[0])
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	a.editor.scroll.ScrollTo(0, 400)
	tt.Frame()
	if err := tt.Click(a.catalog().NodeEditorEnableWarp()); err != nil {
		t.Fatalf("toggle enable warp: %v", err)
	}
	tt.Frame()
	if err := tt.Click(a.catalog().NodeEditorSplitWarpCompanion()); err != nil {
		t.Fatalf("toggle split warp companion: %v", err)
	}
	tt.Frame()

	// Arm the blocking Tailnet client right before saving so any synchronous tailnet call
	// inside saveEditorService blocks past the 500ms assertion without stalling test setup.
	blockingClient.armed.Store(true)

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

	// Gateway and restarted sidecar must converge asynchronously with both direct and companion WARP outbounds.
	compID := config.WarpCompanionID(naiveSvc.ID)
	convergeDeadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(convergeDeadline) {
		if a.mgr.StatusOf(naiveSvc.ID).State == runner.StateRunning {
			if gw := a.getGateway(); gw != nil {
				if ob, ok := gw.GetOutbound(compID); ok && ob.Type() == "masque" && gw.IsChainedWarp(compID) {
					return
				}
			}
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatalf("expected gateway to converge asynchronously to companion WARP outbound")
}

// Tests that built-in WARP auto-start is edge-triggered: manual stop is preserved across unrelated saves
// and non-action rule edits, while explicit WARP enablement actions start it.
func TestBuiltinWarp_EdgeTriggeredRespectsManualStop(t *testing.T) {
	a, tt, _ := newTestApp(t, nil)
	a.warpRegistering = true
	a.setGatewayPort(freeLocalPort(t))
	a.setGatewayEnabled(true)
	a.commitGateway()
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
	a.updateRoutingRules(func(rules []routing.Rule) []routing.Rule {
		return append(rules, customRule)
	})
	a.commitRouting()
	tt.Frame()

	var warpSvc config.Service
	var found bool
	for _, s := range a.servicesSnapshot() {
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
	if curWarp, _ := a.findService(config.BuiltinWarpServiceID); curWarp.AutoStart {
		t.Fatalf("expected manually stopped builtin-warp to persist AutoStart=false")
	}

	// Unrelated saveState must NOT revive manually stopped builtin-warp or flip its AutoStart back to true.
	a.setLogLevel("debug")
	a.saveState()
	tt.Frame()
	if a.mgr.StatusOf(config.BuiltinWarpServiceID).State == runner.StateRunning {
		t.Fatalf("expected unrelated saveState not to restart manually stopped builtin-warp")
	}
	if curWarp, _ := a.findService(config.BuiltinWarpServiceID); curWarp.AutoStart {
		t.Fatalf("expected unrelated saveState not to overwrite manually stopped builtin-warp AutoStart")
	}

	// Editing domains on the already-WARP rule without changing action must NOT revive it.
	a.openEditRuleDialog(customRule)
	a.ruleEditor.domains.Set("example.com\nexample.org")
	a.saveRuleEditor()
	tt.Advance(300 * time.Millisecond)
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

// Verifies that an EnableWARP node shows both the original node and its companion WARP node
// in TabNodes, couples parent/companion start-stop lifecycles, keeps the companion out of
// PROXY_POOL, and allows explicit split routing across both nodes.
func TestCompanionWarp_NodeListAndRoutingSplit(t *testing.T) {
	parentSvc := config.Service{
		ID:            "naive-split-01",
		Name:          "Tokyo Naive",
		Protocol:      config.ProtoNaive,
		Engine:        config.EngineSidecar,
		Listens:       []string{"socks://127.0.0.1:0"},
		Proxies:       []string{"https://user:pass@example.com:443"},
		Tags:          []string{"hk"},
		EnableWARP:    true,
		SplitWarpNode: false,
	}
	a, tt, _ := newTestApp(t, []config.Service{parentSvc})
	a.warpRegistering = true
	a.setGatewayPort(freeLocalPort(t))
	a.setGatewayEnabled(true)
	a.commitGateway()
	if err := a.startGateway(); err != nil {
		t.Fatalf("startGateway failed: %v", err)
	}
	defer a.stopGateway()

	compID := config.WarpCompanionID(parentSvc.ID)
	// 0. With EnableWARP=true and SplitWarpNode=false, no companion is created (stays single inline WARP node).
	if _, exists := a.findService(compID); exists {
		t.Fatalf("did not expect companion WARP %s when SplitWarpNode=false", compID)
	}
	// Enable SplitWarpNode on the node in editor -> companion WARP node is materialized.
	tt.Resize(1000, 800)
	a.openEditServiceDialog(parentSvc)
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	a.editor.splitWarpNode.Set(true)
	a.saveEditorService()
	tt.Frame()
	tt.Advance(300 * time.Millisecond)

	compSvc, ok := a.findService(compID)
	if !ok {
		t.Fatalf("expected companion WARP service %s to exist", compID)
	}
	if len(compSvc.Tags) != 0 {
		t.Fatalf("expected companion WARP node not to inherit parent Tags, got %v", compSvc.Tags)
	}

	// 1. Both original and companion nodes render in TabNodes.
	tt.Resize(1000, 800)
	a.setActiveTab(TabNodes)
	tt.Frame()
	if !tt.HasText(parentSvc.Name) {
		t.Fatalf("expected parent node %q in Nodes list, got texts: %v", parentSvc.Name, tt.Texts())
	}
	if !tt.HasText(compSvc.Name) {
		t.Fatalf("expected companion WARP node %q in Nodes list, got texts: %v", compSvc.Name, tt.Texts())
	}
	wantRemote := parentSvc.Name + " → WARP"
	if !tt.HasText(wantRemote) {
		t.Fatalf("expected companion remote text %q in Nodes list, got texts: %v", wantRemote, tt.Texts())
	}
	if tt.HasText(parentSvc.Name + " → auto") {
		t.Fatalf("did not expect '→ auto' in companion remote text, got texts: %v", tt.Texts())
	}

	// 2. Starting the companion node auto-starts its parent sidecar; stopping the parent auto-stops the companion.
	a.toggleService(compSvc)
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if a.mgr.StatusOf(parentSvc.ID).State == runner.StateRunning && a.mgr.StatusOf(compID).State == runner.StateRunning {
			break
		}
		time.Sleep(2 * time.Millisecond)
	}
	if a.mgr.StatusOf(parentSvc.ID).State != runner.StateRunning || a.mgr.StatusOf(compID).State != runner.StateRunning {
		t.Fatalf("expected parent (%v) and companion (%v) both running after starting companion",
			a.mgr.StatusOf(parentSvc.ID).State, a.mgr.StatusOf(compID).State)
	}

	// 3. PROXY_POOL and #tag pools exclude companion, while explicit target list includes both parent and companion.
	poolRes := a.resolveActionTargets(routing.NewProxyAction(nil, routing.DispatchSmart, false))
	if len(poolRes.CandidateIDs) != 1 || poolRes.CandidateIDs[0] != parentSvc.ID {
		t.Fatalf("expected PROXY_POOL candidates = [%s], got %v", parentSvc.ID, poolRes.CandidateIDs)
	}
	tagRes := a.resolveActionTargets(routing.NewProxyAction([]routing.TargetRef{{Kind: routing.TargetTag, Value: "hk"}}, routing.DispatchSmart, false))
	if len(tagRes.CandidateIDs) != 1 || tagRes.CandidateIDs[0] != parentSvc.ID {
		t.Fatalf("expected #hk tag candidates = [%s], got %v", parentSvc.ID, tagRes.CandidateIDs)
	}
	if gw := a.getGateway(); gw != nil {
		if cands := gw.AllCandidates("hk"); len(cands) != 1 || cands[0] != parentSvc.ID {
			t.Fatalf("expected boxengine #hk candidates = [%s], got %v", parentSvc.ID, cands)
		}
	}

	splitRefs := []routing.TargetRef{
		{Kind: routing.TargetNode, Value: parentSvc.ID},
		{Kind: routing.TargetNode, Value: compID},
	}
	splitRes := a.resolveActionTargets(routing.NewProxyAction(splitRefs, routing.DispatchOrder, false))
	if len(splitRes.CandidateIDs) != 2 || splitRes.CandidateIDs[0] != parentSvc.ID || splitRes.CandidateIDs[1] != compID {
		t.Fatalf("expected explicit split candidates = [%s %s], got %v", parentSvc.ID, compID, splitRes.CandidateIDs)
	}

	// Stopping parent must also stop companion.
	a.toggleService(parentSvc)
	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if !a.isServiceActive(parentSvc.ID) && !a.isServiceActive(compID) {
			break
		}
		time.Sleep(2 * time.Millisecond)
	}
	if a.isServiceActive(parentSvc.ID) || a.isServiceActive(compID) {
		t.Fatalf("expected stopping parent to stop companion too, got parent=%v companion=%v",
			a.isServiceActive(parentSvc.ID), a.isServiceActive(compID))
	}

	// 4. Parent transitioning to StateError automatically stops its active companion.
	a.toggleService(compSvc)
	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if a.mgr.StatusOf(parentSvc.ID).State == runner.StateRunning && a.mgr.StatusOf(compID).State == runner.StateRunning {
			break
		}
		time.Sleep(2 * time.Millisecond)
	}
	a.mgr.SetError(parentSvc.ID, "simulated parent crash")
	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if !a.isServiceActive(compID) {
			break
		}
		time.Sleep(2 * time.Millisecond)
	}
	if a.isServiceActive(compID) {
		t.Fatalf("expected companion %s to stop automatically when parent transitions to StateError", compID)
	}

	// 5. Pinning companion ahead of parent is preserved across subsequent syncCompanionWarpServices calls.
	if !a.togglePinService(compID) {
		t.Fatalf("expected togglePinService(%s) to succeed", compID)
	}
	a.syncCompanionWarpServices()
	svcsSnap := a.servicesSnapshot()
	if len(svcsSnap) < 2 || svcsSnap[0].ID != compID || !svcsSnap[0].Pinned || svcsSnap[1].ID != parentSvc.ID {
		t.Fatalf("expected pinned companion order [%s (pinned), %s] preserved across sync, got %+v",
			compID, parentSvc.ID, []string{svcsSnap[0].ID, svcsSnap[1].ID})
	}

	// 6. Editing the companion directly allows customizing its name, tags, and WARP endpoint,
	// persists across syncCompanionWarpServices, and enables #tag routing for custom companion tags.
	a.openEditServiceDialog(svcsSnap[0])
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	if meta := a.editor.meta.Peek(); meta.SvcID != compID || meta.DetourServiceID != parentSvc.ID {
		t.Fatalf("expected direct companion editor meta SvcID=%s DetourServiceID=%s, got %+v", compID, parentSvc.ID, meta)
	}
	if !tt.HasText(a.catalog().CompanionWarpEditUpstream()) {
		t.Fatalf("expected upstream jump action %q in companion editor", a.catalog().CompanionWarpEditUpstream())
	}
	a.editor.name.Set("Tokyo WARP Custom")
	a.editor.tags.Set([]string{"warp-udp"})
	a.editor.warpEndpoint.Set("162.159.193.5:443")
	a.saveEditorService()
	tt.Frame()
	tt.Advance(300 * time.Millisecond)

	a.syncCompanionWarpServices()
	editedComp, ok := a.findService(compID)
	if !ok {
		t.Fatalf("expected companion %s after edit & sync", compID)
	}
	if editedComp.Name != "Tokyo WARP Custom" || len(editedComp.Tags) != 1 || editedComp.Tags[0] != "warp-udp" {
		t.Fatalf("expected edited companion Name='Tokyo WARP Custom' Tags=[warp-udp], got %+v", editedComp)
	}
	if editedComp.WARPConfig == nil || editedComp.WARPConfig.Endpoint != "162.159.193.5:443" {
		t.Fatalf("expected edited companion endpoint preserved, got %+v", editedComp.WARPConfig)
	}

	// Restart parent + companion and verify custom #warp-udp tag routes exclusively to companion.
	a.toggleService(editedComp)
	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if a.mgr.StatusOf(parentSvc.ID).State == runner.StateRunning && a.mgr.StatusOf(compID).State == runner.StateRunning {
			break
		}
		time.Sleep(2 * time.Millisecond)
	}
	warpTagRes := a.resolveActionTargets(routing.NewProxyAction([]routing.TargetRef{{Kind: routing.TargetTag, Value: "warp-udp"}}, routing.DispatchSmart, false))
	if len(warpTagRes.CandidateIDs) != 1 || warpTagRes.CandidateIDs[0] != compID {
		t.Fatalf("expected #warp-udp tag candidates = [%s], got %v", compID, warpTagRes.CandidateIDs)
	}
	if gw := a.getGateway(); gw != nil {
		if cands := gw.AllCandidates("warp-udp"); len(cands) != 1 || cands[0] != compID {
			t.Fatalf("expected boxengine #warp-udp candidates = [%s], got %v", compID, cands)
		}
	}

	// Clicking "Edit Upstream" while editing the companion switches editor directly to the parent node.
	a.openEditServiceDialog(editedComp)
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	if err := tt.Click(a.catalog().CompanionWarpEditUpstream()); err != nil {
		t.Fatalf("click CompanionWarpEditUpstream: %v", err)
	}
	tt.Frame()
	if meta := a.editor.meta.Peek(); meta.SvcID != parentSvc.ID || meta.DetourServiceID != "" {
		t.Fatalf("expected upstream jump to load parentSvc (%s) without DetourServiceID, got %+v", parentSvc.ID, meta)
	}
	if tt.HasText(a.catalog().CompanionWarpEditUpstream()) || !tt.HasText("NaiveProxy") {
		t.Fatalf("expected protocol UI switched to upstream parent NaiveProxy editor, got texts: %v", tt.Texts())
	}
	a.dismissEditorDrawer(false)
	tt.Advance(300 * time.Millisecond)

	// 7. Toggling companion ON persists parent.AutoStart=true & companion.AutoStart=true;
	// toggling parent OFF clears both parent.AutoStart and companion.AutoStart.
	if pAfter, _ := a.findService(parentSvc.ID); !pAfter.AutoStart {
		t.Fatalf("expected starting companion to also persist parent AutoStart=true")
	}
	if cAfter, _ := a.findService(compID); !cAfter.AutoStart {
		t.Fatalf("expected starting companion to persist companion AutoStart=true")
	}

	// Simulate hand-edited/legacy state where only companion has AutoStart=true; boot auto-start must
	// still start parent first so companion passes PreStartChecker.
	a.mgr.StopAll()
	a.updateServices(func(svcs []config.Service) []config.Service {
		for i := range svcs {
			if svcs[i].ID == parentSvc.ID {
				svcs[i].AutoStart = false
			}
		}
		return svcs
	})
	prevLocalVer := a.localVersion
	a.localVersion = "test"
	a.startAutoStartServices()
	a.localVersion = prevLocalVer
	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if a.mgr.StatusOf(parentSvc.ID).State == runner.StateRunning && a.mgr.StatusOf(compID).State == runner.StateRunning {
			break
		}
		time.Sleep(2 * time.Millisecond)
	}
	if a.mgr.StatusOf(parentSvc.ID).State != runner.StateRunning || a.mgr.StatusOf(compID).State != runner.StateRunning {
		t.Fatalf("expected startAutoStartServices to launch parent (%v) and companion (%v) when only companion has AutoStart=true",
			a.mgr.StatusOf(parentSvc.ID).State, a.mgr.StatusOf(compID).State)
	}

	pAfter, _ := a.findService(parentSvc.ID)
	a.toggleService(pAfter)
	tt.Frame()
	if pOff, _ := a.findService(parentSvc.ID); pOff.AutoStart {
		t.Fatalf("expected stopping parent to persist parent AutoStart=false")
	}
	if cAfter, _ := a.findService(compID); cAfter.AutoStart {
		t.Fatalf("expected stopping parent to also persist companion AutoStart=false")
	}
	assertGraphHealthy(t, tt)
}

// Verifies that editing Name, Tags, AutoStart, IPv6Mode, or EnableWARP/WARPConfig on a running
// proxy sidecar does not restart the sidecar process itself, while changing Proxies does restart it.
func TestEditor_SelectiveRestartSkipsSidecarOnMetadataOrWarpToggle(t *testing.T) {
	parentSvc := config.Service{
		ID:         "naive-no-restart-01",
		Name:       "JP-Naive",
		Protocol:   config.ProtoNaive,
		Engine:     config.EngineSidecar,
		Listens:    []string{"socks://127.0.0.1:0"},
		Proxies:    []string{"https://user:pass@example.com:443"},
		EnableWARP: false,
	}
	a, tt, _ := newTestApp(t, []config.Service{parentSvc})
	a.warpRegistering = true
	a.setGatewayPort(freeLocalPort(t))
	a.setGatewayEnabled(true)
	a.commitGateway()
	if err := a.startGateway(); err != nil {
		t.Fatalf("startGateway failed: %v", err)
	}
	defer a.stopGateway()

	if err := a.mgr.Start(parentSvc); err != nil {
		t.Fatalf("mgr.Start failed: %v", err)
	}
	defer a.mgr.StopAll()

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if a.mgr.StatusOf(parentSvc.ID).State == runner.StateRunning {
			break
		}
		time.Sleep(2 * time.Millisecond)
	}
	initialSt := a.mgr.StatusOf(parentSvc.ID)
	if initialSt.State != runner.StateRunning || initialSt.AllocatedPort <= 0 {
		t.Fatalf("expected running sidecar with allocated port, got %+v", initialSt)
	}

	// 1. Seed stale direct-proxy telemetry, geo, and errors, then toggle inline WARP on:
	// sidecar must NOT restart, while stale caches clear and gateway updates to inline WARP.
	for i := 0; i < 3; i++ {
		a.tracker.RecordProbeFailureReason(parentSvc.ID, "direct outage")
	}
	if a.regions != nil {
		a.regions.SetRuntimeGeo(parentSvc.ID, telemetry.GeoPoint{City: "Tokyo", CountryCode: "JP", IP: "198.51.100.1", Valid: true})
	}
	tt.Resize(960, 900)
	cur, _ := a.findService(parentSvc.ID)
	a.openEditServiceDialog(cur)
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	a.editor.enableWARP.Set(true)
	a.editor.splitWarpNode.Set(false)
	a.saveEditorService()
	tt.Frame()
	tt.Advance(300 * time.Millisecond)

	afterInlineSt := a.mgr.StatusOf(parentSvc.ID)
	if !afterInlineSt.StartedAt.Equal(initialSt.StartedAt) || afterInlineSt.AllocatedPort != initialSt.AllocatedPort {
		t.Fatalf("expected sidecar not to restart when enabling inline WARP; before=%+v after=%+v", initialSt, afterInlineSt)
	}
	if sc := a.tracker.GetScore(parentSvc.ID); sc.ConsecutiveFailures != 0 || sc.CircuitState != telemetry.CircuitClosed {
		t.Fatalf("expected tracker circuit/failures reset after toggling inline WARP, got %+v", sc)
	}
	if a.regions != nil && a.regions.HasRuntimeGeo(parentSvc.ID) {
		t.Fatalf("expected stale runtime geo cleared after toggling inline WARP")
	}

	// 2. Edit Name, Tags, IPv6Mode, and SplitWarpNode=true -> parent sidecar still must NOT restart,
	// while companion WARP node starts automatically.
	cur, _ = a.findService(parentSvc.ID)
	a.openEditServiceDialog(cur)
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	a.editor.name.Set("JP-Naive-Renamed")
	a.editor.tags.Set([]string{"jp"})
	a.editor.ipv6ModeIndex.Set(1)
	a.editor.enableWARP.Set(true)
	a.editor.splitWarpNode.Set(true)
	a.saveEditorService()
	tt.Frame()
	tt.Advance(300 * time.Millisecond)

	compID := config.WarpCompanionID(parentSvc.ID)
	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if a.mgr.StatusOf(compID).State == runner.StateRunning {
			break
		}
		time.Sleep(2 * time.Millisecond)
	}
	afterMetaSt := a.mgr.StatusOf(parentSvc.ID)
	if !afterMetaSt.StartedAt.Equal(initialSt.StartedAt) || afterMetaSt.AllocatedPort != initialSt.AllocatedPort {
		t.Fatalf("expected sidecar not to restart on metadata/WARP toggle; before=%+v after=%+v", initialSt, afterMetaSt)
	}
	if a.mgr.StatusOf(compID).State != runner.StateRunning {
		t.Fatalf("expected companion WARP node %s to start when enabling WARP on running parent", compID)
	}

	// 2. Edit Proxies -> parent sidecar MUST restart (new StartedAt).
	time.Sleep(5 * time.Millisecond)
	cur, _ = a.findService(parentSvc.ID)
	a.openEditServiceDialog(cur)
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	a.editor.proxyInput.Set("https://user:pass@other.example.com:443")
	a.saveEditorService()
	tt.Frame()
	tt.Advance(300 * time.Millisecond)

	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		st := a.mgr.StatusOf(parentSvc.ID)
		if st.State == runner.StateRunning && st.StartedAt.After(initialSt.StartedAt) {
			break
		}
		time.Sleep(2 * time.Millisecond)
	}
	afterProxySt := a.mgr.StatusOf(parentSvc.ID)
	if !afterProxySt.StartedAt.After(initialSt.StartedAt) {
		t.Fatalf("expected sidecar to restart when Proxies changed; initial=%v after=%v", initialSt.StartedAt, afterProxySt.StartedAt)
	}
	assertGraphHealthy(t, tt)
}

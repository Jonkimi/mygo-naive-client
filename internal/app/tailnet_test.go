package app

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"naive-client/internal/config"
	"naive-client/internal/runner"
	"naive-client/internal/tailnet"
	"naive-client/internal/tunhelper"

	"github.com/sagernet/sing-box/adapter"

	"github.com/sagernet/tailscale/ipn/ipnstate"
	"github.com/sagernet/tailscale/tailcfg"
	"github.com/sagernet/tailscale/types/key"
	"github.com/sagernet/tailscale/types/views"
)

type mockAppHostClient struct {
	statusFunc         func(ctx context.Context) (*ipnstate.Status, error)
	setExitNodeFunc    func(ctx context.Context, id string) error
	setUseExitNodeFunc func(ctx context.Context, on bool) error
}

func (m *mockAppHostClient) Status(ctx context.Context) (*ipnstate.Status, error) {
	if m.statusFunc != nil {
		return m.statusFunc(ctx)
	}
	return nil, nil
}

func (m *mockAppHostClient) SetExitNode(ctx context.Context, id string) error {
	if m.setExitNodeFunc != nil {
		return m.setExitNodeFunc(ctx, id)
	}
	return nil
}

func (m *mockAppHostClient) SetUseExitNode(ctx context.Context, on bool) error {
	if m.setUseExitNodeFunc != nil {
		return m.setUseExitNodeFunc(ctx, on)
	}
	return nil
}

// Tests navigating to Tailnet tab, displaying peer information, and toggling exit nodes.
func TestTailnetUI_NavigationAndExitNode(t *testing.T) {
	a, tt, _ := newTestApp(t, nil)

	selectedExitNode := ""
	mockClient := &mockAppHostClient{
		statusFunc: func(ctx context.Context) (*ipnstate.Status, error) {
			peerKey := key.NodePublic{}
			prefix := netip.MustParsePrefix("10.0.0.0/24")
			sliceView := views.SliceOf([]netip.Prefix{prefix})
			return &ipnstate.Status{
				BackendState:   "Running",
				MagicDNSSuffix: "testnet.ts.net",
				Self: &ipnstate.PeerStatus{
					HostName:     "raw-workstation-os",
					DNSName:      "my-workstation.testnet.ts.net.",
					TailscaleIPs: []netip.Addr{netip.MustParseAddr("100.64.0.10")},
					Online:       true,
				},
				Peer: map[key.NodePublic]*ipnstate.PeerStatus{
					peerKey: {
						ID:             tailcfg.StableNodeID("peer-sg-exit"),
						HostName:       "instance-20220211-1708",
						DNSName:        "sg-gateway.testnet.ts.net.",
						OS:             "linux",
						TailscaleIPs:   []netip.Addr{netip.MustParseAddr("100.64.0.20")},
						AllowedIPs:     &sliceView,
						Online:         true,
						ExitNodeOption: true,
						ExitNode:       selectedExitNode == "peer-sg-exit",
					},
				},
			}, nil
		},
		setExitNodeFunc: func(ctx context.Context, id string) error {
			selectedExitNode = id
			return nil
		},
		setUseExitNodeFunc: func(ctx context.Context, on bool) error {
			if !on {
				selectedExitNode = ""
			}
			return nil
		},
	}

	det := tailnet.NewDetectorWithClient(mockClient)
	cfg := tailnet.Config{
		Enabled: true,
		Mode:    tailnet.ModeHost,
	}
	a.tailnetMgr = tailnet.NewManager(cfg, det)
	a.tailnetUnsub = a.tailnetMgr.Subscribe(func(st tailnet.Status) {
		a.dispatchUI(func() { bumpRev(a.sig.tailnetRev) })
	})
	a.tailnetMgr.Refresh(context.Background())

	// 1. Switch to Tailnet tab
	a.setActiveTab(TabTailnet)
	tt.Frame()

	// 2. Verify node details and peer use configured Tailnet node names (not raw OS hostnames)
	if !tt.HasText("my-workstation") {
		t.Error("expected local node name 'my-workstation' on screen")
	}
	if tt.HasText("raw-workstation-os") {
		t.Error("expected raw OS hostname 'raw-workstation-os' not to be displayed")
	}
	if !tt.HasText("sg-gateway") {
		t.Error("expected peer node name 'sg-gateway' on screen")
	}
	if tt.HasText("instance-20220211-1708") {
		t.Error("expected raw OS hostname 'instance-20220211-1708' not to be displayed")
	}

	// 3. Click "Use as Exit Node" button
	if err := tt.Click(a.catalog().TailnetPeerUseExitNode()); err != nil {
		t.Fatalf("click 'Use as Exit Node': %v", err)
	}
	tt.Frame()

	if selectedExitNode != "peer-sg-exit" {
		t.Errorf("expected exit node peer-sg-exit, got %s", selectedExitNode)
	}

	// 4. Refresh status so that peer.ExitNode == true
	a.tailnetMgr.Refresh(context.Background())
	a.drainUI()
	tt.Frame()

	// 5. Button should now be the active exit node button
	if err := tt.Click(a.catalog().TailnetPeerActiveExitNode()); err != nil {
		t.Fatalf("click active exit node: %v", err)
	}
	tt.Frame()

	if selectedExitNode != "" {
		t.Errorf("expected exit node cleared, got %s", selectedExitNode)
	}
	assertGraphHealthy(t, tt)
}

// Tests inbound sharing switches persist to state and trigger gateway update.
func TestTailnetUI_SharingToggles(t *testing.T) {
	a, tt, _ := newTestApp(t, []config.Service{
		{
			ID:      "svc-1",
			Name:    "TestNode",
			Listens: []string{"socks://127.0.0.1:1080"},
			Proxies: []string{"https://user:pass@test.com"},
		},
	})

	a.setActiveTab(TabTailnet)
	tt.Frame()

	// 1. Toggle Expose Mixed Port
	swExpose, ok := tt.AccessByRole(ui.RoleSwitch, a.catalog().TailnetExposeMixed())
	if !ok {
		t.Fatal("expected TailnetExposeMixed switch")
	}
	tt.ClickAt(ui.Point{X: swExpose.Bounds.X + swExpose.Bounds.W/2, Y: swExpose.Bounds.Y + swExpose.Bounds.H/2})
	tt.Frame()

	if !a.tailnetExposeMixedPort() || !a.snapshotState().TailnetExposeMixedPort {
		t.Error("expected TailnetExposeMixedPort to be true")
	}

	// 2. Toggle Advertise Exit Node
	swExit, ok := tt.AccessByRole(ui.RoleSwitch, a.catalog().TailnetAdvertiseExit())
	if !ok {
		t.Fatal("expected TailnetAdvertiseExit switch")
	}
	tt.ClickAt(ui.Point{X: swExit.Bounds.X + swExit.Bounds.W/2, Y: swExit.Bounds.Y + swExit.Bounds.H/2})
	tt.Frame()

	if !a.tailnetAdvertiseExit() || !a.snapshotState().TailnetAdvertiseExit {
		t.Error("expected TailnetAdvertiseExit to be true")
	}
	assertGraphHealthy(t, tt)
}

// Tests rendering Tailnet auth banner when login is required and error banner when errors occur.
func TestTailnetUI_EmbeddedAuthAndError(t *testing.T) {
	a, tt, _ := newTestApp(t, nil)
	a.setActiveTab(TabTailnet)
	tt.Frame()

	// 1. Simulate NeedsLogin with AuthURL
	a.tailnetMgr.SetError("")
	mockEp := &mockAppHostClient{}
	det := tailnet.NewDetectorWithClient(mockEp)
	a.tailnetMgr = tailnet.NewManager(tailnet.Config{Enabled: true, Mode: tailnet.ModeEmbedded}, det)
	a.tailnetUnsub = a.tailnetMgr.Subscribe(func(st tailnet.Status) {
		a.dispatchUI(func() { bumpRev(a.sig.tailnetRev) })
	})
	a.tailnetMgr.Refresh(context.Background())

	// Simulate error
	a.tailnetMgr.SetError("内嵌 Tailscale 节点需要添加编译标签 (-tags with_tailscale,with_gvisor)")
	a.drainUI()
	tt.Frame()

	if !tt.HasText("内嵌 Tailscale 节点需要添加编译标签") {
		t.Error("expected error banner text on screen")
	}
	assertGraphHealthy(t, tt)
}

// Tests Tailnet AuthKey secure persistence without plaintext leak into state.json.
func TestTailnet_AuthKeySecureStorage(t *testing.T) {
	a, _, dir := newTestApp(t, nil)

	a.mutateStateForTest(func(st *PersistedState) {
		st.TailnetAuthKey = "tskey-auth-secret-xyz"
	})
	a.commitTailnet()

	// 1. Verify state.json on disk does NOT leak the plaintext key
	raw, err := os.ReadFile(a.stateFilePath())
	if err != nil {
		t.Fatalf("read stateFilePath: %v", err)
	}
	if strings.Contains(string(raw), "tskey-auth-secret-xyz") {
		t.Errorf("expected state.json to not contain plaintext auth key, got: %s", string(raw))
	}

	// 2. Clear in-memory state and reload; verify AuthKey is recovered securely
	a.tailnetUI.authKey.Set("")
	a.loadState()
	if a.tailnetAuthKey() != "tskey-auth-secret-xyz" {
		t.Errorf("expected loaded AuthKey to be recovered, got %q", a.tailnetAuthKey())
	}

	// 3. Test migration: write an unmigrated state.json with plaintext key
	_ = os.Remove(a.tailnetKeyFile())
	unmigrated := fmt.Sprintf(`{"tailnetAuthKey": "tskey-auth-legacy-migrated", "tailnetMode": "embedded"}`)
	if err := os.WriteFile(a.stateFilePath(), []byte(unmigrated), 0o600); err != nil {
		t.Fatalf("write unmigrated state: %v", err)
	}
	a.tailnetUI.authKey.Set("")
	a.loadState()
	if a.tailnetAuthKey() != "tskey-auth-legacy-migrated" {
		t.Errorf("expected migrated key to be loaded, got %q", a.tailnetAuthKey())
	}

	// Verify state.json on disk had its plaintext key erased after migration resave
	rawMigrated, _ := os.ReadFile(a.stateFilePath())
	if strings.Contains(string(rawMigrated), "tskey-auth-legacy-migrated") {
		t.Errorf("expected migrated state.json to clear plaintext key, got: %s", string(rawMigrated))
	}
	_ = dir
}

// Tests advanced embedded settings card is visible only when embedded mode is selected or active.
func TestTailnetUI_AdvancedCardVisibility(t *testing.T) {
	a, tt, _ := newTestApp(t, nil)
	a.setActiveTab(TabTailnet)
	a.mutateStateForTest(func(st *PersistedState) {
		st.TailnetEnabled = true
		st.TailnetMode = string(tailnet.ModeHost)
	})
	tt.Frame()

	// 1. Host mode: advanced card should be hidden
	if tt.HasText(a.catalog().TailnetAdvancedTitle()) {
		t.Error("expected TailnetAdvancedTitle to be hidden in Host mode")
	}

	// 2. Switch to Embedded mode: advanced card should be visible
	a.mutateStateForTest(func(st *PersistedState) {
		st.TailnetMode = string(tailnet.ModeEmbedded)
	})
	tt.Frame()

	if !tt.HasText(a.catalog().TailnetAdvancedTitle()) {
		t.Error("expected TailnetAdvancedTitle to be visible in Embedded mode")
	}
	assertGraphHealthy(t, tt)
}

// Regression: toggling Tailnet mode or sharing switches while in TUN mode must
// reload the gateway engine by reusing the existing TUN device rather than
// closing it and re-requesting administrator privileges via tunhelper.
func TestTailnetUI_TunModeDoesNotReRequestTunDevice(t *testing.T) {
	a, tt, _ := newTestApp(t, nil)
	a.setGatewayPort(freeLocalPort(t))
	a.setGatewayEnabled(true)
	a.commitGateway()
	defer a.stopGateway()

	fakeTun := a.tun.(*fakeTunBackend)
	origRequest := fakeTun.request
	tunRequestCount := 0
	tunCloseCount := 0
	fakeTun.request = func() (*tunhelper.ReceivedDevice, error) {
		tunRequestCount++
		dev, err := origRequest()
		if err != nil {
			return nil, err
		}
		dev.Conn = mockCloser{onClose: func() error {
			tunCloseCount++
			return nil
		}}
		return dev, nil
	}

	if err := a.setTrafficMode("tun"); err != nil {
		t.Fatalf("setTrafficMode('tun') failed: %v", err)
	}
	if tunRequestCount != 1 {
		t.Fatalf("expected 1 initial TUN device request, got %d", tunRequestCount)
	}

	a.setActiveTab(TabTailnet)
	tt.Frame()

	// 1. Switch Tailnet mode (e.g., to Host mode)
	if err := tt.Click(a.catalog().TailnetModeHost()); err != nil {
		t.Fatalf("click TailnetModeHost: %v", err)
	}
	tt.Frame()

	if tunRequestCount != 1 || tunCloseCount != 0 {
		t.Fatalf("switching Tailnet mode in TUN mode re-requested/closed TUN device: requests=%d, closes=%d", tunRequestCount, tunCloseCount)
	}

	// 2. Toggle Expose Mixed Port switch
	swExpose, ok := tt.AccessByRole(ui.RoleSwitch, a.catalog().TailnetExposeMixed())
	if !ok {
		t.Fatal("expected TailnetExposeMixed switch")
	}
	tt.ClickAt(ui.Point{X: swExpose.Bounds.X + swExpose.Bounds.W/2, Y: swExpose.Bounds.Y + swExpose.Bounds.H/2})
	tt.Frame()

	if !a.tailnetExposeMixedPort() || !a.snapshotState().TailnetExposeMixedPort {
		t.Fatal("expected TailnetExposeMixedPort to be enabled")
	}
	if !waitForUI(t, a, tt, 2*time.Second, func() bool {
		return a.getGateway() != nil && !a.isGatewayStarting()
	}) {
		t.Fatal("expected gateway to remain running in TUN mode after Tailnet update")
	}
	if tunRequestCount != 1 || tunCloseCount != 0 {
		t.Fatalf("toggling Tailnet sharing switch in TUN mode re-requested/closed TUN device: requests=%d, closes=%d", tunRequestCount, tunCloseCount)
	}
}

// Regression: when host Tailnet cooperation is enabled and a proxy node uses a Tailscale
// FQDN or single-label peer hostname, app previously put those names into BootstrapDomains,
// cached empty nodeIPResolver misses, missed Split DNS /etc/resolver suffixes, and skipped
// Tailnet metadata in gatewayConfigSignatureForSnapshot.
func TestApp_HostTailnetNode_ResolvesViaMagicDNSAndExcludesBootstrap(t *testing.T) {
	services := []config.Service{
		{
			ID:         "ts-fqdn",
			Name:       "TS FQDN",
			Engine:     config.EngineSingBox,
			Protocol:   config.ProtoVLESS,
			Server:     "my-vps.tail8bfe1c.ts.net",
			ServerPort: 443,
			UUID:       "11111111-1111-1111-1111-111111111111",
		},
		{
			ID:         "ts-short",
			Name:       "TS Short",
			Engine:     config.EngineSingBox,
			Protocol:   config.ProtoShadowsocks,
			Server:     "my-vps",
			ServerPort: 8388,
			Method:     "aes-256-gcm",
			Password:   "pw",
		},
		{
			ID:         "pub",
			Name:       "Public",
			Engine:     config.EngineSingBox,
			Protocol:   config.ProtoTrojan,
			Server:     "public.example.com",
			ServerPort: 443,
			Password:   "pw",
		},
	}

	a, _, _ := newTestApp(t, services)
	allowed := views.SliceOf([]netip.Prefix{
		netip.MustParsePrefix("100.64.77.7/32"),
		netip.MustParsePrefix("10.99.0.0/16"),
	})
	det := tailnet.NewDetectorWithClient(&mockAppHostClient{
		statusFunc: func(ctx context.Context) (*ipnstate.Status, error) {
			return &ipnstate.Status{
				BackendState:   "Running",
				MagicDNSSuffix: "tail8bfe1c.ts.net.",
				Self: &ipnstate.PeerStatus{
					HostName:     "local-mac",
					DNSName:      "local-mac.tail8bfe1c.ts.net.",
					TailscaleIPs: []netip.Addr{netip.MustParseAddr("100.64.0.1")},
					Online:       true,
				},
				Peer: map[key.NodePublic]*ipnstate.PeerStatus{
					key.NewNode().Public(): {
						ID:           "peer-1",
						HostName:     "my-vps",
						DNSName:      "my-vps.tail8bfe1c.ts.net.",
						TailscaleIPs: []netip.Addr{netip.MustParseAddr("100.64.77.7")},
						AllowedIPs:   &allowed,
						Online:       true,
					},
				},
			}, nil
		},
	})
	if a.tailnetUnsub != nil {
		a.tailnetUnsub()
		a.tailnetUnsub = nil
	}
	if a.tailnetMgr != nil {
		a.tailnetMgr.Close()
	}
	a.mutateStateForTest(func(st *PersistedState) {
		st.TailnetEnabled = true
		st.TailnetMode = string(tailnet.ModeHost)
	})
	a.tailnetMgr = tailnet.NewManager(a.snapshotState().tailnetConfig(), det)
	t.Cleanup(func() { a.tailnetMgr.Close() })

	// Deliberately test resolveTailnetRuntimeInfo BEFORE Refresh() has run:
	// ModeHost + BackendState=="" must still fetch host status rather than reading empty fields.
	a.refreshGatewaySnapshot()
	snapBefore := a.getGatewaySnapshot()
	info := a.resolveTailnetRuntimeInfo(snapBefore)
	if info.Mode != tailnet.ModeHost || info.MagicDNSSuffix != "tail8bfe1c.ts.net" {
		t.Fatalf("resolveTailnetRuntimeInfo() = %+v, want ModeHost + tail8bfe1c.ts.net", info)
	}
	if got := info.HostRecords["my-vps"]; len(got) != 1 || got[0] != "100.64.77.7" {
		t.Fatalf("expected HostRecords[my-vps] = [100.64.77.7], got %v", got)
	}

	// BootstrapDomains must exclude Tailnet FQDNs and single-label MagicDNS names.
	boot := a.collectBootstrapDomains()
	bootSet := make(map[string]bool, len(boot))
	for _, d := range boot {
		bootSet[d] = true
	}
	if bootSet["my-vps.tail8bfe1c.ts.net"] || bootSet["my-vps"] {
		t.Errorf("Tailnet domains must be excluded from collectBootstrapDomains(), got %v", boot)
	}
	if !bootSet["public.example.com"] {
		t.Errorf("expected public.example.com in collectBootstrapDomains(), got %v", boot)
	}

	// nodeIPResolver must resolve both short-name and FQDN from cached Tailnet records without public DNS.
	resolve := a.nodeIPResolver()
	for _, host := range []string{"my-vps", "my-vps.tail8bfe1c.ts.net"} {
		ips := resolve(host)
		if len(ips) != 1 || ips[0].String() != "100.64.77.7" {
			t.Errorf("nodeIPResolver(%q) = %v, want [100.64.77.7]", host, ips)
		}
	}

	// collectNodeServerIPs must not inject Tailnet peer CGNAT IPs into OS TUN bypass routes.
	for _, ip := range a.collectNodeServerIPs() {
		if ip == "100.64.77.7" {
			t.Errorf("collectNodeServerIPs() must not include Tailnet CGNAT IP %s", ip)
		}
	}

	// Gateway signature must reflect Tailnet state changes so ensureGatewaySynced triggers reload.
	a.refreshGatewaySnapshot()
	snapAfter := a.getGatewaySnapshot()
	if a.gatewayConfigSignatureForSnapshot(snapBefore, nil) == a.gatewayConfigSignatureForSnapshot(snapAfter, nil) {
		t.Error("expected gatewayConfigSignatureForSnapshot to change after Tailnet host status populated")
	}

	// detectDarwinTailscaleMagicDNS handles multi-token search lines and /etc/resolver Split DNS.
	tmp := t.TempDir()
	resolvPath := filepath.Join(tmp, "resolv.conf")
	resolverDir := filepath.Join(tmp, "resolver")
	_ = os.MkdirAll(resolverDir, 0o755)
	_ = os.WriteFile(resolvPath, []byte("nameserver 100.100.100.100\nsearch home.arpa my-tailnet.ts.net\n"), 0o644)
	if got := detectDarwinTailscaleMagicDNS(resolvPath, ""); got != "my-tailnet.ts.net" {
		t.Errorf("resolv.conf detection got %q, want my-tailnet.ts.net", got)
	}
	_ = os.WriteFile(filepath.Join(resolverDir, "split.ts.net"), []byte("nameserver 100.100.100.100\n"), 0o644)
	if got := detectDarwinTailscaleMagicDNS("", resolverDir); got != "split.ts.net" {
		t.Errorf("resolver dir detection got %q, want split.ts.net", got)
	}
}

// Regression: when IPNExtension restarts and receives a new utun interface with identical
// Self IPs/Peers/Suffix, tailnetHostStateSig must change so gateway rebinds tailnet-direct.
func TestTailnetHostStateSig_ChangesOnHostInterfaceChange(t *testing.T) {
	st := tailnet.Status{
		Enabled:        true,
		ActiveMode:     tailnet.ModeHost,
		BackendState:   "Running",
		MagicDNSSuffix: "tail8bfe1c.ts.net",
		Self: tailnet.NodeInfo{
			Hostname: "my-mac",
			IPs:      []string{"100.89.64.219", "fd7a:115c:a1e0::ea32:c953"},
		},
	}
	sig1 := tailnetHostStateSig(st, "utun11")
	sig2 := tailnetHostStateSig(st, "utun12")
	if sig1 == sig2 {
		t.Fatalf("expected tailnetHostStateSig to differ across host interface changes, both=%q", sig1)
	}
}

// Tests that tailnet error banner allows copying the error message.
func TestTailnetErrorBanner_CopyError(t *testing.T) {
	a, tt, _ := newTestApp(t, []config.Service{})

	a.setActiveTab(TabTailnet)
	tt.Frame()

	// Set an error on tailnet manager
	testErr := "tailscale auth failed: key expired"
	a.tailnetMgr.SetError(testErr)
	a.drainUI()
	tt.Frame()

	if !tt.HasText(testErr) {
		t.Fatalf("expected tailnet error banner to display %q, got texts: %v", testErr, tt.Texts())
	}

	// Click copy tailnet error
	if err := tt.Click("btn-copy-tailnet-error"); err != nil {
		t.Fatalf("failed to click btn-copy-tailnet-error: %v", err)
	}
	tt.Frame()

	if got := a.readClipboard(); got != testErr {
		t.Fatalf("expected clipboard = %q, got %q", testErr, got)
	}
	if !tt.HasText(a.catalog().ToastErrorCopied()) {
		t.Fatalf("expected toast %q, got texts: %v", a.catalog().ToastErrorCopied(), tt.Texts())
	}
	assertGraphHealthy(t, tt)
}

// Regression: embedded Tailscale runtime state (Starting -> Running, MagicDNSSuffix, Peers)
// originates inside the running sing-box engine; tailnetHostStateSig must stay invariant in
// ModeEmbedded so live netmap updates never cause spurious gateway restarts.
func TestTailnetHostStateSig_EmbeddedIgnoresLiveRuntimeUpdates(t *testing.T) {
	starting := tailnet.Status{
		Enabled:      true,
		ActiveMode:   tailnet.ModeEmbedded,
		BackendState: "Starting",
	}
	running := tailnet.Status{
		Enabled:        true,
		ActiveMode:     tailnet.ModeEmbedded,
		BackendState:   "Running",
		MagicDNSSuffix: "tail8bfe1c.ts.net",
		Self: tailnet.NodeInfo{
			Hostname: "jun-mbp-1",
			DNSName:  "jun-mbp-1.tail8bfe1c.ts.net",
			IPs:      []string{"100.89.64.31"},
		},
		Peers: []tailnet.PeerInfo{
			{
				ID:       "p1",
				Hostname: "ts-opc2",
				DNSName:  "ts-opc2.tail8bfe1c.ts.net",
				IPs:      []string{"100.85.114.58"},
				Online:   true,
			},
		},
	}
	sigStarting := tailnetHostStateSig(starting)
	sigRunning := tailnetHostStateSig(running)
	if sigStarting != sigRunning {
		t.Fatalf("expected ModeEmbedded sig to stay invariant across runtime updates, got %q vs %q", sigStarting, sigRunning)
	}
	offSig := tailnetHostStateSig(tailnet.Status{ActiveMode: tailnet.ModeOff, BackendState: "Offline"})
	hostSig := tailnetHostStateSig(tailnet.Status{Enabled: true, ActiveMode: tailnet.ModeHost, BackendState: "Running"})
	if sigStarting == offSig || sigStarting == hostSig {
		t.Fatalf("expected ModeEmbedded sig %q to differ from ModeOff (%q) and ModeHost (%q)", sigStarting, offSig, hostSig)
	}
}

// Regression: loadState previously called refreshGatewaySnapshot before tailnetMgr.UpdateConfigAsync,
// leaving gwRuntime.TailnetStateSig stuck at "off" on cold boot and causing ensureGatewaySynced to
// restart the gateway on every subsequent ServiceDialer call.
func TestLoadState_EmbeddedTailnetSyncsGatewaySnapshot(t *testing.T) {
	a, _, _ := newTestApp(t, nil)

	st := defaultPersistedState()
	st.GatewayEnabled = true
	st.GatewayPort = freeLocalPort(t)
	st.TailnetEnabled = true
	st.TailnetMode = string(tailnet.ModeEmbedded)
	raw, err := json.Marshal(st)
	if err != nil {
		t.Fatalf("marshal state: %v", err)
	}
	if err := os.WriteFile(filepath.Join(a.userDataDir(), "state.json"), raw, 0o600); err != nil {
		t.Fatalf("write state.json: %v", err)
	}

	a.loadState()

	gotSnapSig := a.getGatewaySnapshot().TailnetStateSig
	wantSig := a.currentTailnetStateSig()
	if gotSnapSig != wantSig || wantSig != string(tailnet.ModeEmbedded) {
		t.Fatalf("after loadState(), gateway snapshot TailnetStateSig = %q, currentTailnetStateSig() = %q, want %q", gotSnapSig, wantSig, tailnet.ModeEmbedded)
	}

	// Switching Tailnet mode via commitTailnet must also update tailnetMgr before snapshotting.
	a.setTailnetMode(false, tailnet.ModeOff)
	a.commitTailnet()
	if got := a.getGatewaySnapshot().TailnetStateSig; got != string(tailnet.ModeOff) {
		t.Fatalf("after commitTailnet(off), gateway snapshot TailnetStateSig = %q, want %q", got, tailnet.ModeOff)
	}
}

// Regression: startGatewayLocked previously computed lastGatewaySig using a local snap.TailnetStateSig
// without writing it back to gwRuntime.TailnetStateSig; if gwRuntime was stale before startup, every
// ensureGatewaySynced call repeatedly killed and restarted the running gateway.
func TestEnsureGatewaySynced_WritesBackTailnetStateSigWithoutRestartLoop(t *testing.T) {
	a, _, _ := newTestApp(t, nil)
	if a.tailnetMgr != nil {
		a.tailnetMgr.Close()
	}

	mockClient := &mockAppHostClient{
		statusFunc: func(ctx context.Context) (*ipnstate.Status, error) {
			return &ipnstate.Status{
				BackendState:   "Running",
				MagicDNSSuffix: "tail8bfe1c.ts.net",
				Self: &ipnstate.PeerStatus{
					HostName:     "my-mac",
					DNSName:      "my-mac.tail8bfe1c.ts.net.",
					TailscaleIPs: []netip.Addr{netip.MustParseAddr("100.89.64.219")},
					Online:       true,
				},
			}, nil
		},
	}
	a.tailnetMgr = tailnet.NewManager(tailnet.Config{Enabled: true, Mode: tailnet.ModeHost}, tailnet.NewDetectorWithClient(mockClient))
	t.Cleanup(func() { a.tailnetMgr.Close() })
	a.tailnetMgr.Refresh(context.Background())

	a.setGatewayPort(freeLocalPort(t))
	a.setGatewayEnabled(true)
	a.setTailnetMode(true, tailnet.ModeHost)
	a.commitGateway()

	// Simulate stale gwRuntime.TailnetStateSig from cold boot before startGatewayWithFallbackAsync.
	a.gatewayMu.Lock()
	a.gwRuntime.Initialized = true
	a.gwRuntime.TailnetStateSig = string(tailnet.ModeOff)
	a.gatewayMu.Unlock()

	if err := a.startGatewayWithFallbackAsync(); err != nil {
		t.Fatalf("startGatewayWithFallbackAsync failed: %v", err)
	}
	defer a.stopGateway()

	gwBefore := a.getGateway()
	if gwBefore == nil {
		t.Fatal("expected gateway to be running after startGatewayWithFallbackAsync")
	}
	if got, want := a.getGatewaySnapshot().TailnetStateSig, a.currentTailnetStateSig(); got != want {
		t.Fatalf("after gateway start, gwRuntime TailnetStateSig = %q, want %q", got, want)
	}

	for i := 0; i < 3; i++ {
		if err := a.ensureGatewaySynced(); err != nil {
			t.Fatalf("ensureGatewaySynced[%d] failed: %v", i, err)
		}
		if gwAfter := a.getGateway(); gwAfter != gwBefore {
			t.Fatalf("ensureGatewaySynced[%d] spuriously restarted gateway (ptr %p -> %p)", i, gwBefore, gwAfter)
		}
	}
}

// Regression: gatewayConfigSignatureForSnapshot previously hashed the raw AllocatedPorts map,
// so each fixed-port sidecar transitioning StateStarting -> StateRunning during cold boot added
// its already-known port to AllocatedPorts and triggered a full gateway restart.
func TestEnsureGatewaySynced_FixedPortSidecarStartDoesNotRestartGateway(t *testing.T) {
	fixedSidecar1 := config.Service{
		ID:       "svc-fixed-1",
		Name:     "naive-bwg",
		Protocol: config.ProtoNaive,
		Engine:   config.EngineSidecar,
		Listens:  []string{"socks://127.0.0.1:1083"},
		Proxies:  []string{"https://user:pass@bwg.example.com:443"},
	}
	fixedSidecar2 := config.Service{
		ID:       "svc-fixed-2",
		Name:     "naive-opc2",
		Protocol: config.ProtoNaive,
		Engine:   config.EngineSidecar,
		Listens:  []string{"socks://127.0.0.1:1084"},
		Proxies:  []string{"https://user:pass@opc2.example.com:443"},
	}
	autoSidecar := config.Service{
		ID:       "svc-auto-0",
		Name:     "naive-auto",
		Protocol: config.ProtoNaive,
		Engine:   config.EngineSidecar,
		Listens:  []string{"socks://127.0.0.1:0"},
		Proxies:  []string{"https://user:pass@auto.example.com:443"},
	}

	a, _, _ := newTestApp(t, []config.Service{fixedSidecar1, fixedSidecar2, autoSidecar})
	a.setGatewayPort(freeLocalPort(t))
	a.setGatewayEnabled(true)
	a.commitGateway()

	if err := a.startGateway(); err != nil {
		t.Fatalf("startGateway failed: %v", err)
	}
	defer a.stopGateway()

	gwBefore := a.getGateway()
	if gwBefore == nil {
		t.Fatal("expected gateway to be running")
	}

	// Fixed-port sidecars becoming StateRunning with their configured ports must not restart the gateway.
	a.mgr.SetStatus(fixedSidecar1.ID, runner.Status{State: runner.StateRunning, AllocatedPort: 1083})
	if err := a.ensureGatewaySynced(); err != nil {
		t.Fatalf("ensureGatewaySynced after fixedSidecar1 start failed: %v", err)
	}
	if gwAfter := a.getGateway(); gwAfter != gwBefore {
		t.Fatalf("fixed-port sidecar 1 spuriously restarted gateway (%p -> %p)", gwBefore, gwAfter)
	}

	a.mgr.SetStatus(fixedSidecar2.ID, runner.Status{State: runner.StateRunning, AllocatedPort: 1084})
	if err := a.ensureGatewaySynced(); err != nil {
		t.Fatalf("ensureGatewaySynced after fixedSidecar2 start failed: %v", err)
	}
	if gwAfter := a.getGateway(); gwAfter != gwBefore {
		t.Fatalf("fixed-port sidecar 2 spuriously restarted gateway (%p -> %p)", gwBefore, gwAfter)
	}

	// An auto-port (:0) sidecar acquiring a real loopback port MUST still trigger a gateway sync.
	a.mgr.SetStatus(autoSidecar.ID, runner.Status{State: runner.StateRunning, AllocatedPort: 54321})
	if err := a.ensureGatewaySynced(); err != nil {
		t.Fatalf("ensureGatewaySynced after autoSidecar start failed: %v", err)
	}
	if gwAfter := a.getGateway(); gwAfter == gwBefore {
		t.Fatal("expected auto-port (:0) sidecar acquiring port 54321 to restart gateway")
	}
}

type mockAppEmbeddedEndpoint struct {
	adapter.TailscaleEndpoint
	mu         sync.Mutex
	subscribed chan struct{}
	subOnce    sync.Once
	statusFn   func(*adapter.TailscaleEndpointStatus)
}

func newMockAppEmbeddedEndpoint() *mockAppEmbeddedEndpoint {
	return &mockAppEmbeddedEndpoint{subscribed: make(chan struct{})}
}

func (m *mockAppEmbeddedEndpoint) SubscribeTailscaleStatus(ctx context.Context, fn func(*adapter.TailscaleEndpointStatus)) error {
	m.mu.Lock()
	m.statusFn = fn
	m.mu.Unlock()
	m.subOnce.Do(func() { close(m.subscribed) })
	<-ctx.Done()
	return ctx.Err()
}

func (m *mockAppEmbeddedEndpoint) emit(st *adapter.TailscaleEndpointStatus) {
	m.mu.Lock()
	fn := m.statusFn
	m.mu.Unlock()
	if fn != nil {
		fn(st)
	}
}

// Regression: cold-boot auto-probes for embedded Tailscale nodes must wait until embedded tailscale-ep
// reaches Running with netmap populated (so tailscale-dns does not return NXDOMAIN before onReconfig),
// while public non-Tailnet nodes must not be delayed.
func TestWaitEmbeddedTailnetReady_UnblocksWhenRunningWithNetmap(t *testing.T) {
	tsSvc := config.Service{
		ID:          "svc-ts-opc2",
		Name:        "ts-opc2",
		Kind:        config.KindExternalProxy,
		Protocol:    config.ProtoSOCKS5,
		Engine:      config.EngineSingBox,
		ExternalURI: "socks://ts-opc2:1080",
	}
	tsIPSvc := config.Service{
		ID:          "svc-ts-ip",
		Name:        "ts-ip",
		Kind:        config.KindExternalProxy,
		Protocol:    config.ProtoSOCKS5,
		Engine:      config.EngineSingBox,
		ExternalURI: "socks://100.85.114.58:1080",
	}
	pubSvc := config.Service{
		ID:         "svc-pub",
		Name:       "opc2-hy2",
		Protocol:   config.ProtoHysteria2,
		Engine:     config.EngineSingBox,
		Server:     "claudecode-api.zihanma.com",
		ServerPort: 443,
	}

	a, _, _ := newTestApp(t, []config.Service{tsSvc, tsIPSvc, pubSvc})
	if a.tailnetMgr != nil {
		a.tailnetMgr.Close()
	}
	a.tailnetMgr = tailnet.NewManager(tailnet.Config{Enabled: true, Mode: tailnet.ModeEmbedded}, tailnet.NewDetectorWithClient(&mockAppHostClient{}))
	t.Cleanup(func() { a.tailnetMgr.Close() })
	a.tailnetMgr.Refresh(context.Background())

	ep := newMockAppEmbeddedEndpoint()
	a.tailnetMgr.BindEmbeddedEndpoint(ep)
	select {
	case <-ep.subscribed:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for embedded endpoint subscription")
	}

	if got := a.embeddedTailnetTargetHost(tsSvc); got != "ts-opc2" {
		t.Fatalf("embeddedTailnetTargetHost(tsSvc) = %q, want ts-opc2", got)
	}
	if got := a.embeddedTailnetTargetHost(tsIPSvc); got != "100.85.114.58" {
		t.Fatalf("embeddedTailnetTargetHost(tsIPSvc) = %q, want 100.85.114.58", got)
	}
	if got := a.embeddedTailnetTargetHost(pubSvc); got != "" {
		t.Fatalf("embeddedTailnetTargetHost(pubSvc) = %q, want empty for public node", got)
	}

	a.mgr.SetStatus(tsSvc.ID, runner.Status{State: runner.StateRunning})
	done := make(chan struct{})
	go func() {
		a.waitEmbeddedTailnetReady(tsSvc.ID, "ts-opc2", 5*time.Second)
		close(done)
	}()

	// Must stay blocked while embedded endpoint is still Starting.
	ep.emit(&adapter.TailscaleEndpointStatus{BackendState: "Starting"})
	select {
	case <-done:
		t.Fatal("waitEmbeddedTailnetReady returned early while BackendState was Starting")
	case <-time.After(60 * time.Millisecond):
	}

	// Emitting Running with Self IP, MagicDNSSuffix, and peer unblocks immediately.
	ep.emit(&adapter.TailscaleEndpointStatus{
		BackendState:   "Running",
		MagicDNSSuffix: "tail8bfe1c.ts.net",
		Self: &adapter.TailscalePeer{
			HostName:     "jun-mbp-1",
			DNSName:      "jun-mbp-1.tail8bfe1c.ts.net.",
			TailscaleIPs: []string{"100.89.64.31"},
			Online:       true,
		},
		UserGroups: []*adapter.TailscaleUserGroup{{
			Peers: []*adapter.TailscalePeer{{
				StableID:     "p1",
				HostName:     "instance-1",
				DNSName:      "ts-opc2.tail8bfe1c.ts.net.",
				TailscaleIPs: []string{"100.85.114.58"},
				Online:       true,
			}},
		}},
	})

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("waitEmbeddedTailnetReady did not unblock after Running netmap arrived")
	}

	// NeedsLogin and explicit error Offline states must unblock immediately rather than waiting for timeout.
	if !isEmbeddedTailnetReadyForHost(tailnet.Status{Enabled: true, ActiveMode: tailnet.ModeEmbedded, BackendState: "NeedsLogin"}, "ts-opc2") {
		t.Fatal("expected NeedsLogin not to block readiness wait")
	}
	if !isEmbeddedTailnetReadyForHost(tailnet.Status{Enabled: true, ActiveMode: tailnet.ModeEmbedded, BackendState: "Offline", Error: "auth failed"}, "ts-opc2") {
		t.Fatal("expected Offline with error not to block readiness wait")
	}
}

// Regression: OnServiceStarted must hold a Tailnet node's cold-start auto-probe until embedded
// Tailscale reaches Running, while public sing-box nodes probe without waiting on Tailnet.
func TestOnServiceStarted_EmbeddedTailnetNodeWaitsForReadyBeforeAutoProbe(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()

	tsSvc := config.Service{
		ID:          "svc-ts-boot",
		Name:        "ts-opc2",
		Kind:        config.KindExternalProxy,
		Protocol:    config.ProtoSOCKS5,
		Engine:      config.EngineSingBox,
		ExternalURI: "socks://ts-opc2:1080",
	}
	pubSvc := config.Service{
		ID:         "svc-pub-boot",
		Name:       "opc2-hy2",
		Protocol:   config.ProtoHysteria2,
		Engine:     config.EngineSingBox,
		Server:     "claudecode-api.zihanma.com",
		ServerPort: 443,
	}

	a, _, _ := newTestApp(t, []config.Service{tsSvc, pubSvc})
	a.testShell().backgroundEnabled = true
	a.embeddedTailnetReadyTimeout = 5 * time.Second
	a.mutateStateForTest(func(st *PersistedState) {
		st.AutoProbeOnStart = true
		st.ProbeURL = srv.URL
		st.TailnetEnabled = true
		st.TailnetMode = string(tailnet.ModeEmbedded)
	})

	if a.tailnetMgr != nil {
		a.tailnetMgr.Close()
	}
	a.tailnetMgr = tailnet.NewManager(tailnet.Config{Enabled: true, Mode: tailnet.ModeEmbedded}, tailnet.NewDetectorWithClient(&mockAppHostClient{}))
	t.Cleanup(func() { a.tailnetMgr.Close() })
	a.tailnetMgr.Refresh(context.Background())

	ep := newMockAppEmbeddedEndpoint()
	a.tailnetMgr.BindEmbeddedEndpoint(ep)
	select {
	case <-ep.subscribed:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for embedded endpoint subscription")
	}

	pubProbed := make(chan struct{}, 1)
	tsProbed := make(chan struct{}, 1)
	a.mgr.ServiceDialer = func(ctx context.Context, svc config.Service, network, addr string) (net.Conn, error) {
		switch svc.ID {
		case pubSvc.ID:
			select {
			case pubProbed <- struct{}{}:
			default:
			}
		case tsSvc.ID:
			select {
			case tsProbed <- struct{}{}:
			default:
			}
		}
		var d net.Dialer
		return d.DialContext(ctx, "tcp", srv.Listener.Addr().String())
	}

	// Mark both services running and fire OnServiceStarted as boot() does.
	a.mgr.SetStatus(pubSvc.ID, runner.Status{State: runner.StateRunning})
	a.mgr.SetStatus(tsSvc.ID, runner.Status{State: runner.StateRunning})
	a.mgr.OnServiceStarted(pubSvc)
	a.mgr.OnServiceStarted(tsSvc)

	// Public node must probe without waiting on embedded Tailscale.
	select {
	case <-pubProbed:
	case <-time.After(2 * time.Second):
		t.Fatal("public node auto-probe did not run while embedded Tailscale was Starting")
	}

	// Tailnet node must still be waiting while embedded Tailscale is Starting.
	select {
	case <-tsProbed:
		t.Fatal("Tailnet node auto-probe fired before embedded Tailscale became Running")
	default:
	}

	// Once embedded Tailscale reports Running with netmap, Tailnet node auto-probe runs immediately.
	ep.emit(&adapter.TailscaleEndpointStatus{
		BackendState:   "Running",
		MagicDNSSuffix: "tail8bfe1c.ts.net",
		Self: &adapter.TailscalePeer{
			HostName:     "jun-mbp-1",
			DNSName:      "jun-mbp-1.tail8bfe1c.ts.net.",
			TailscaleIPs: []string{"100.89.64.31"},
			Online:       true,
		},
		UserGroups: []*adapter.TailscaleUserGroup{{
			Peers: []*adapter.TailscalePeer{{
				StableID:     "p1",
				HostName:     "instance-1",
				DNSName:      "ts-opc2.tail8bfe1c.ts.net.",
				TailscaleIPs: []string{"100.85.114.58"},
				Online:       true,
			}},
		}},
	})

	select {
	case <-tsProbed:
	case <-time.After(2 * time.Second):
		t.Fatal("Tailnet node auto-probe did not run after embedded Tailscale became Running")
	}
}

// Regression: tailscale local.go emits BackendState=Running before authReconfigLocked populates
// sing-box tailscale-dns magicHosts, and cold-boot update checks pick running services immediately.
// Both waitEmbeddedTailnetReady and buildUpdateNetOptions must wait until Tailscale DNS is ready.
func TestEmbeddedTailnet_WaitsForTailscaleDNSReadyAndSkipsUpdateDial(t *testing.T) {
	tsSvc := config.Service{
		ID:          "svc-ts-bwg",
		Name:        "ts-bwg",
		Kind:        config.KindExternalProxy,
		Protocol:    config.ProtoSOCKS5,
		Engine:      config.EngineSingBox,
		ExternalURI: "socks://ts-bwg:1080",
	}
	pubSvc := config.Service{
		ID:         "svc-pub-hy2",
		Name:       "opc2-hy2",
		Protocol:   config.ProtoHysteria2,
		Engine:     config.EngineSingBox,
		Server:     "claudecode-api.zihanma.com",
		ServerPort: 443,
	}

	a, _, _ := newTestApp(t, []config.Service{tsSvc, pubSvc})
	a.setGatewayPort(freeLocalPort(t))
	a.setGatewayEnabled(true)
	a.mutateStateForTest(func(st *PersistedState) {
		st.UseRunningServiceForUpd = true
	})
	a.refreshUpdateNetConfig()
	a.commitGateway()
	if err := a.startGateway(); err != nil {
		t.Fatalf("startGateway failed: %v", err)
	}
	defer a.stopGateway()

	if a.tailnetMgr != nil {
		a.tailnetMgr.Close()
	}
	a.tailnetMgr = tailnet.NewManager(tailnet.Config{Enabled: true, Mode: tailnet.ModeEmbedded}, tailnet.NewDetectorWithClient(&mockAppHostClient{}))
	t.Cleanup(func() { a.tailnetMgr.Close() })
	a.tailnetMgr.Refresh(context.Background())

	var dnsReady atomic.Bool
	a.tailscaleDNSReadyFn = func(host, suffix string) bool {
		return dnsReady.Load()
	}

	ep := newMockAppEmbeddedEndpoint()
	a.tailnetMgr.BindEmbeddedEndpoint(ep)
	select {
	case <-ep.subscribed:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for embedded endpoint subscription")
	}

	// Emit Running + netmap while tailscale-dns onReconfig has not populated magicHosts yet.
	ep.emit(&adapter.TailscaleEndpointStatus{
		BackendState:   "Running",
		MagicDNSSuffix: "tail8bfe1c.ts.net",
		Self: &adapter.TailscalePeer{
			HostName:     "jun-mbp-1",
			DNSName:      "jun-mbp-1.tail8bfe1c.ts.net.",
			TailscaleIPs: []string{"100.89.64.31"},
			Online:       true,
		},
		UserGroups: []*adapter.TailscaleUserGroup{{
			Peers: []*adapter.TailscalePeer{{
				StableID:     "p1",
				HostName:     "localhost",
				DNSName:      "ts-bwg.tail8bfe1c.ts.net.",
				TailscaleIPs: []string{"100.89.132.120"},
				Online:       true,
			}},
		}},
	})

	if err := a.mgr.Start(tsSvc); err != nil {
		t.Fatalf("mgr.Start(tsSvc) failed: %v", err)
	}
	if err := a.mgr.Start(pubSvc); err != nil {
		t.Fatalf("mgr.Start(pubSvc) failed: %v", err)
	}

	// 1. Cold-boot update net options must skip ts-bwg while tailscale-dns is not ready yet.
	optsBefore := a.buildUpdaterHTTPOptions(5 * time.Second)
	for _, nd := range optsBefore.NodeDialers {
		if nd.Label == tsSvc.ID {
			t.Fatalf("buildUpdaterHTTPOptions selected unready embedded Tailnet node %s before tailscale-dns was ready", tsSvc.ID)
		}
	}

	// 2. waitEmbeddedTailnetReady must stay blocked even though BackendState is Running.
	done := make(chan struct{})
	go func() {
		a.waitEmbeddedTailnetReady(tsSvc.ID, "ts-bwg", 5*time.Second)
		close(done)
	}()
	select {
	case <-done:
		t.Fatal("waitEmbeddedTailnetReady unblocked before tailscale-dns reported ready")
	case <-time.After(75 * time.Millisecond):
	}

	// 3. Once tailscale-dns finishes onReconfig, wait unblocks and update options may include ts-bwg.
	dnsReady.Store(true)
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("waitEmbeddedTailnetReady did not unblock after tailscale-dns became ready")
	}

	optsAfter := a.buildUpdaterHTTPOptions(5 * time.Second)
	foundTS := false
	for _, nd := range optsAfter.NodeDialers {
		if nd.Label == tsSvc.ID {
			foundTS = true
			break
		}
	}
	if !foundTS {
		t.Fatalf("expected buildUpdaterHTTPOptions to include %s once tailscale-dns is ready, got %+v", tsSvc.ID, optsAfter.NodeDialers)
	}
}

// Regression: on cold boot tsnet's on-disk netmap-cache loads Self+DNS with 0 Peers and reports
// BackendState=Running immediately; readiness must stay false until controlplane delivers Peers
// and tailscale-dns matches the peer host itself (without falling back to MagicDNSSuffix).
func TestWaitEmbeddedTailnetReady_IgnoresPeerlessCachedNetmap(t *testing.T) {
	cachedRunning := tailnet.Status{
		Enabled:        true,
		ActiveMode:     tailnet.ModeEmbedded,
		BackendState:   "Running",
		MagicDNSSuffix: "tail8bfe1c.ts.net",
		Self: tailnet.NodeInfo{
			Hostname: "jun-mbp-1",
			DNSName:  "jun-mbp-1.tail8bfe1c.ts.net",
			IPs:      []string{"100.89.64.31"},
			Online:   true,
		},
		Peers: nil,
	}

	if isEmbeddedTailnetReadyForHost(cachedRunning, "ts-bwg") {
		t.Fatal("expected peerless cached netmap not to be ready for peer short name ts-bwg")
	}
	if isEmbeddedTailnetReadyForHost(cachedRunning, "ts-bwg.tail8bfe1c.ts.net") {
		t.Fatal("expected peerless cached netmap not to be ready for peer FQDN")
	}
	if isEmbeddedTailnetReadyForHost(cachedRunning, "100.89.132.120") {
		t.Fatal("expected peerless cached netmap not to be ready for peer Tailscale IP")
	}
	if !isEmbeddedTailnetReadyForHost(cachedRunning, "jun-mbp-1") || !isEmbeddedTailnetReadyForHost(cachedRunning, "100.89.64.31") {
		t.Fatal("expected cached netmap containing Self to be ready for Self hostname/IP")
	}

	tsSvc := config.Service{
		ID:          "svc-ts-cached",
		Name:        "ts-bwg",
		Kind:        config.KindExternalProxy,
		Protocol:    config.ProtoSOCKS5,
		Engine:      config.EngineSingBox,
		ExternalURI: "socks://ts-bwg:1080",
	}
	a, _, _ := newTestApp(t, []config.Service{tsSvc})
	if a.tailnetMgr != nil {
		a.tailnetMgr.Close()
	}
	a.tailnetMgr = tailnet.NewManager(tailnet.Config{Enabled: true, Mode: tailnet.ModeEmbedded}, tailnet.NewDetectorWithClient(&mockAppHostClient{}))
	t.Cleanup(func() { a.tailnetMgr.Close() })
	a.tailnetMgr.Refresh(context.Background())

	var peerDNSReady atomic.Bool
	a.tailscaleDNSReadyFn = func(host, fallbackSuffix string) bool {
		// Simulate cached DNS suffix matching while peer host itself is not yet in magicHosts.
		if fallbackSuffix != "" {
			return true
		}
		return peerDNSReady.Load() && host == "ts-bwg"
	}

	ep := newMockAppEmbeddedEndpoint()
	a.tailnetMgr.BindEmbeddedEndpoint(ep)
	select {
	case <-ep.subscribed:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for embedded endpoint subscription")
	}

	a.mgr.SetStatus(tsSvc.ID, runner.Status{State: runner.StateRunning})
	// Emit peerless on-disk cached netmap first.
	ep.emit(&adapter.TailscaleEndpointStatus{
		BackendState:   "Running",
		MagicDNSSuffix: "tail8bfe1c.ts.net",
		Self: &adapter.TailscalePeer{
			HostName:     "jun-mbp-1",
			DNSName:      "jun-mbp-1.tail8bfe1c.ts.net.",
			TailscaleIPs: []string{"100.89.64.31"},
			Online:       true,
		},
	})

	done := make(chan struct{})
	go func() {
		a.waitEmbeddedTailnetReady(tsSvc.ID, "ts-bwg", 5*time.Second)
		close(done)
	}()

	select {
	case <-done:
		t.Fatal("waitEmbeddedTailnetReady unblocked on peerless cached netmap")
	case <-time.After(75 * time.Millisecond):
	}

	// Emit live netmap with ts-bwg peer, but tailscale-dns magicHosts not updated yet.
	ep.emit(&adapter.TailscaleEndpointStatus{
		BackendState:   "Running",
		MagicDNSSuffix: "tail8bfe1c.ts.net",
		Self: &adapter.TailscalePeer{
			HostName:     "jun-mbp-1",
			DNSName:      "jun-mbp-1.tail8bfe1c.ts.net.",
			TailscaleIPs: []string{"100.89.64.31"},
			Online:       true,
		},
		UserGroups: []*adapter.TailscaleUserGroup{{
			Peers: []*adapter.TailscalePeer{{
				StableID:     "p1",
				HostName:     "localhost",
				DNSName:      "ts-bwg.tail8bfe1c.ts.net.",
				TailscaleIPs: []string{"100.89.132.120"},
				Online:       true,
			}},
		}},
	})

	select {
	case <-done:
		t.Fatal("waitEmbeddedTailnetReady bypassed peer host check via MagicDNSSuffix fallback")
	case <-time.After(75 * time.Millisecond):
	}

	// Once peer host itself is resolvable in tailscale-dns, unblock immediately.
	peerDNSReady.Store(true)
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("waitEmbeddedTailnetReady did not unblock after peer became resolvable in tailscale-dns")
	}
}

package app

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"naive-client/internal/config"
	"naive-client/internal/routing"
	"naive-client/internal/tailnet"
	"naive-client/internal/warp"
	"naive-client/locales"
)

// Exporting persisted state returns an isolated deep copy so mutations never alias live app state or atomic snapshots.
func TestExportPersistedState_DeepClonesSlicesAndAccount(t *testing.T) {
	a := newApp(t.TempDir())
	a.mutateStateForTest(func(st *PersistedState) {
		st.Services = []config.Service{{ID: "svc-1", Name: "Node 1", Tags: []string{"JP"}}}
		st.BlockerAllowlist = []string{"example.com"}
		st.SystemProxyBypass = []string{"localhost"}
		st.Cloudflare.Account.Reserved = []uint8{1, 2, 3}
	})

	exported := a.exportPersistedState()
	exported.Services[0].Name = "MUTATED"
	exported.Services[0].Tags[0] = "MUTATED"
	exported.BlockerAllowlist[0] = "mutated.test"
	exported.SystemProxyBypass[0] = "mutated"
	exported.Cloudflare.Account.Reserved[0] = 99

	snap := a.snapshotState()
	if snap.Services[0].Name != "Node 1" || snap.Services[0].Tags[0] != "JP" {
		t.Fatalf("snapshot services were aliased: %+v", snap.Services[0])
	}
	if snap.BlockerAllowlist[0] != "example.com" {
		t.Fatalf("snapshot allowlist was aliased: %v", snap.BlockerAllowlist)
	}
	if snap.SystemProxyBypass[0] != "localhost" {
		t.Fatalf("snapshot bypass was aliased: %v", snap.SystemProxyBypass)
	}
	if snap.Cloudflare.Account.Reserved[0] != 1 {
		t.Fatalf("snapshot cloudflare account reserved bytes were aliased: %v", snap.Cloudflare.Account.Reserved)
	}
}

// mutateStateForTest re-hydrates domain signals, stores, and background snapshots from a single DTO update.
func TestMutateStateForTest_HydratesSignalsAndSnapshots(t *testing.T) {
	a := newApp(t.TempDir())
	a.mutateStateForTest(func(st *PersistedState) {
		st.Appearance = appearanceDark
		st.SidebarCollapsed = true
		st.TrafficMode = "sysproxy"
		st.NodeSortMode = nodeSortLatency
		st.GatewayPort = 18080
		st.UpdateProxy = "socks://127.0.0.1:9999"
		st.BlockerEnabled = false
		st.TailnetEnabled = true
		st.TailnetMode = "host"
		st.Cloudflare.CleanIP = "162.159.192.1"
		st.Cloudflare.CleanPort = 2408
		st.Services = []config.Service{{ID: "n1", Name: "Tokyo"}}
		st.RoutingFinal = routing.RouteAction{Type: routing.ActionDirect}
	})

	if a.sig.appearance.Peek() != appearanceDark || !a.sig.sidebarCollapsed.Peek() {
		t.Fatalf("global signals not hydrated: appearance=%q collapsed=%v", a.sig.appearance.Peek(), a.sig.sidebarCollapsed.Peek())
	}
	if a.sig.trafficMode.Peek() != "sysproxy" || a.sig.nodeSortMode.Peek() != nodeSortLatency {
		t.Fatalf("traffic/sort signals not hydrated: mode=%q sort=%q", a.sig.trafficMode.Peek(), a.sig.nodeSortMode.Peek())
	}
	if got := a.sig.services.Peek(); len(got) != 1 || got[0].ID != "n1" {
		t.Fatalf("services store not hydrated: %+v", got)
	}
	if a.sig.routingFinal.Peek().Type != routing.ActionDirect {
		t.Fatalf("routingFinal signal not hydrated: %+v", a.sig.routingFinal.Peek())
	}
	if a.settingsUI.gatewayPortInput.Peek() != "18080" || a.settingsUI.updateProxy.Peek() != "socks://127.0.0.1:9999" {
		t.Fatalf("settingsUI not hydrated: port=%q proxy=%q", a.settingsUI.gatewayPortInput.Peek(), a.settingsUI.updateProxy.Peek())
	}
	if a.insights.blockerEnabled.Peek() {
		t.Fatalf("insights blockerEnabled not hydrated")
	}
	if a.tailnetUI.modeIdx.Peek() != 1 {
		t.Fatalf("tailnetUI modeIdx not hydrated: got %d", a.tailnetUI.modeIdx.Peek())
	}
	if a.cloudflareUI.warpCleanEndpointInput.Peek() != "162.159.192.1:2408" {
		t.Fatalf("cloudflareUI clean endpoint not hydrated: got %q", a.cloudflareUI.warpCleanEndpointInput.Peek())
	}
	if a.snapshotState().GatewayPort != 18080 || a.getGatewaySnapshot().GatewayPort != 18080 {
		t.Fatalf("snapshots not refreshed: stateSnap=%d gwSnap=%d", a.snapshotState().GatewayPort, a.getGatewaySnapshot().GatewayPort)
	}
	if a.snapshotUpdateNetConfig().ProxyURL != "socks://127.0.0.1:9999" {
		t.Fatalf("updateNetCfg not refreshed: %+v", a.snapshotUpdateNetConfig())
	}
}

// commitUIPref publishes the atomic snapshot and writes state.json without running router/WARP sync or writing before stateLoaded.
func TestCommitUIPref_PersistsAndRespectsStateLoaded(t *testing.T) {
	tmp := t.TempDir()
	a := newApp(tmp)
	a.stateLoaded = false
	a.setSidebarCollapsed(true)

	if !a.snapshotState().SidebarCollapsed {
		t.Fatalf("expected stateSnap updated even before stateLoaded")
	}
	if _, err := os.Stat(filepath.Join(tmp, "state.json")); !os.IsNotExist(err) {
		t.Fatalf("expected no state.json written while stateLoaded=false, got err=%v", err)
	}

	a.stateLoaded = true
	a.setAppearance(appearanceLight)

	raw, err := os.ReadFile(filepath.Join(tmp, "state.json"))
	if err != nil {
		t.Fatalf("read persisted state.json: %v", err)
	}
	var disk PersistedState
	if err := json.Unmarshal(raw, &disk); err != nil {
		t.Fatalf("unmarshal state.json: %v", err)
	}
	if disk.Appearance != appearanceLight || !disk.SidebarCollapsed {
		t.Fatalf("unexpected persisted UI prefs: appearance=%q collapsed=%v", disk.Appearance, disk.SidebarCollapsed)
	}
}

// Signal-backed activeTab and geoDataReady helpers work safely even on minimal &app{} structs without initSignals.
func TestSignalBackedAppHelpers_NilSafe(t *testing.T) {
	a := &app{}
	if a.activeTabID() != TabDashboard {
		t.Fatalf("expected default TabDashboard, got %v", a.activeTabID())
	}
	a.setActiveTab(TabRouting)
	if a.activeTabID() != TabRouting {
		t.Fatalf("expected TabRouting after setActiveTab, got %v", a.activeTabID())
	}
	if a.hasGeoData() {
		t.Fatalf("expected default hasGeoData=false")
	}
	a.setGeoDataReady(true)
	if !a.hasGeoData() {
		t.Fatalf("expected hasGeoData=true after setGeoDataReady")
	}
}

// Phase 1a domains (UI Preferences, Blocker, Tailnet) export from canonical Signals/Stores, deep-clone Store slices, and round-trip through state.json.
func TestPhase1aSSOT_ExportHydrateAndPersist(t *testing.T) {
	tmp := t.TempDir()
	a := newApp(tmp)
	a.shell = newFakeDesktopShell()
	a.stateLoaded = true

	// 1. UI Preferences
	a.setAppearance(appearanceDark)
	a.setAppIcon(appIconMenubar)
	a.setLanguage(locales.LangEn)
	a.setSidebarCollapsed(true)
	a.setDashboardTopologyView(dashboardTopologyViewMap)
	a.setDashboardMapProjection(mapProjectionNaturalEarth)
	a.setNodeSortMode(nodeSortLatency)
	a.setLogLevel("debug")

	// 2. Blocker
	a.addBlockerAllowlist("allow.example.com")
	a.addBlockerDenylist("deny.example.com")
	a.addBlockerSubscription("https://example.com/list.txt")
	a.applyBlockerEnabled(false)
	a.applyBlockerBlockAds(false)

	// 3. Tailnet
	a.setTailnetMode(true, tailnet.ModeEmbedded)
	a.tailnetUI.controlURL.Set("https://headscale.example.com")
	a.tailnetUI.hostname.Set("naive-mac")
	a.tailnetUI.authKey.Set("tskey-auth-ssot")
	a.tailnetUI.acceptRoutes.Set(false)
	a.tailnetUI.exitNode.Set("peer-exit-1")
	a.tailnetUI.exposeMixed.Set(true)
	a.tailnetUI.advertiseExit.Set(true)
	a.setTailnetAdvertiseRoutes([]string{"10.0.0.0/24", "192.168.1.0/24"})
	a.commitTailnet()

	// Verify exported snapshot is deep-cloned and isolated from Store backing slices
	exported := a.exportPersistedState()
	exported.BlockerAllowlist[0] = "mutated"
	exported.BlockerDenylist[0] = "mutated"
	exported.BlockerSubscriptions[0] = "mutated"
	exported.TailnetAdvertiseRoutes[0] = "mutated"
	if a.blockerAllowlist()[0] != "allow.example.com" ||
		a.blockerDenylist()[0] != "deny.example.com" ||
		a.blockerSubscriptions()[0] != "https://example.com/list.txt" ||
		a.tailnetAdvertiseRoutes()[0] != "10.0.0.0/24" {
		t.Fatalf("Store slices were aliased by exportPersistedState()")
	}

	// Reload into a fresh app and verify all 23 fields round-trip cleanly into Signals/Stores
	b := newApp(tmp)
	b.shell = newFakeDesktopShell()
	b.loadState()

	if b.appearance() != appearanceDark || b.appIcon() != appIconMenubar || b.language() != locales.LangEn ||
		!b.sidebarCollapsed() || b.dashboardTopologyView() != dashboardTopologyViewMap ||
		b.dashboardMapProjection() != mapProjectionNaturalEarth || b.nodeSortMode() != nodeSortLatency ||
		b.logLevel() != "debug" {
		t.Fatalf("UI prefs round-trip mismatch: %+v", b.exportPersistedState())
	}
	if b.blockerEnabled() || b.blockerBlockAds() ||
		len(b.blockerAllowlist()) != 1 || b.blockerAllowlist()[0] != "allow.example.com" ||
		len(b.blockerDenylist()) != 1 || b.blockerDenylist()[0] != "deny.example.com" ||
		len(b.blockerSubscriptions()) != 1 || b.blockerSubscriptions()[0] != "https://example.com/list.txt" {
		t.Fatalf("Blocker round-trip mismatch: enabled=%v ads=%v allow=%v deny=%v subs=%v",
			b.blockerEnabled(), b.blockerBlockAds(), b.blockerAllowlist(), b.blockerDenylist(), b.blockerSubscriptions())
	}
	if !b.tailnetEnabled() || b.tailnetMode() != string(tailnet.ModeEmbedded) ||
		b.tailnetUI.controlURL.Peek() != "https://headscale.example.com" ||
		b.tailnetUI.hostname.Peek() != "naive-mac" ||
		b.tailnetAuthKey() != "tskey-auth-ssot" ||
		b.tailnetAcceptRoutes() ||
		b.tailnetUI.exitNode.Peek() != "peer-exit-1" ||
		!b.tailnetExposeMixedPort() || !b.tailnetAdvertiseExit() ||
		len(b.tailnetAdvertiseRoutes()) != 2 || b.tailnetAdvertiseRoutes()[1] != "192.168.1.0/24" {
		t.Fatalf("Tailnet round-trip mismatch: %+v", b.exportPersistedState())
	}
}

// Phase 1b domains (Cloudflare/WARP/Tunnel and Updates/Probing/Version Metadata) export from canonical Signals/Store, deep-clone Cloudflare.Account.Reserved, and round-trip through state.json.
func TestPhase1bSSOT_ExportHydratePersistAndDeepClone(t *testing.T) {
	tmp := t.TempDir()
	a := newApp(tmp)
	a.shell = newFakeDesktopShell()
	a.stateLoaded = true

	// 1. Mutate Cloudflare / WARP / Tunnel via canonical signals & setters
	a.setCloudflareAccountSignal(warp.Account{
		DeviceID:         "dev-ssot-1b",
		AccessToken:      "tok-acc",
		AccountID:        "acc-1b",
		AccountType:      "unlimited",
		LicenseKey:       "lic-123",
		WGPrivateKey:     "wg-priv-ssot",
		WGPublicKey:      "wg-pub-ssot",
		WGPeerPublicKey:  "wg-peer-ssot",
		ClientID:         "AQID",
		Reserved:         []uint8{1, 2, 3},
		IPv4:             "172.16.0.2/32",
		IPv6:             "2606:4700:110::2/128",
		MASQUEDeviceID:   "masque-dev-1b",
		MASQUEToken:      "masque-tok",
		MASQUEPrivateKey: "masque-priv-ssot",
		MASQUEPublicKey:  "masque-pub-ssot",
		MASQUECertPEM:    "cert-pem",
		MASQUEIPv4:       "172.16.0.3/32",
		MASQUEIPv6:       "2606:4700:110::3/128",
		MASQUEEnrolled:   true,
	})
	a.setCloudflareDefaultMode(warp.ModeWireGuard)
	a.setCloudflareChainedMode(warp.ModeMASQUE)
	a.cloudflareUI.warpMasquePreferH2.Set(true)
	a.setCloudflareCleanEndpoint("162.159.198.9", 8443, "162.159.198.9:8443")
	a.cloudflareUI.warpProbeURL.Set("http://captive.apple.com/hotspot-detect.html")
	a.cloudflareUI.tunnelEnabled.Set(true)
	a.cloudflareUI.tunnelToken.Set("tunnel-secret-token-1b")
	a.setCloudflareTunnelProtocol("quic")
	a.cloudflareUI.tunnelPostQuantum.Set(true)
	a.cloudflareUI.tunnelHAConnections.Set(6)
	a.commitCloudflare()

	// 2. Mutate all 22 Update / Probe / Binary Path / Core Version Metadata fields via canonical Signals/Store
	a.settingsUI.autoCheckUpdate.Set(false)
	a.settingsUI.autoCheckXray.Set(false)
	a.settingsUI.autoUpdateCore.Set(false)
	a.settingsUI.autoUpdateXray.Set(false)
	a.settingsUI.useRunningServiceForUpd.Set(false)
	a.settingsUI.autoProbeOnStart.Set(false)
	a.settingsUI.autoProbePeriodic.Set(false)
	a.settingsUI.autoProbeInterval.Set(17)
	a.settingsUI.autoProbeIntervalInput.Set("17")
	a.settingsUI.githubMirror.Set("https://mirror.example/")
	a.settingsUI.updateProxy.Set("socks5://127.0.0.1:10808")
	a.settingsUI.probeURL.Set("https://probe.example/204")
	a.settingsUI.downloadTestURL.Set("https://speed.example/10mb")
	a.settingsUI.customNaiveBinaryPath.Set("/opt/custom/naive")
	a.settingsUI.customXrayBinaryPath.Set("/opt/custom/xray")
	a.updateCoreVersionMeta(func(m *coreVersionMeta) {
		m.LastKnownRemoteTag = "v155.0.0.1-1"
		m.InstalledNaiveTag = "v154.0.0.1-1"
		m.InstalledNaiveSHA256 = "sha-naive-1b"
		m.LastKnownRemoteXrayTag = "v25.2.1"
		m.InstalledXrayTag = "v25.1.1"
		m.InstalledXraySHA256 = "sha-xray-1b"
		m.LastKnownRemoteGeodataTag = "202612200001"
		m.InstalledGeodataTag = "202612190001"
	})
	a.commitUpdateSettings()

	// 3. Verify deep-clone isolation of Cloudflare.Account.Reserved across exportPersistedState, cloudflareConfig, and getCloudflareAccount
	exported := a.exportPersistedState()
	exported.Cloudflare.Account.Reserved[0] = 99
	cfgCopy := a.cloudflareConfig()
	cfgCopy.Account.Reserved[1] = 88
	accCopy := a.getCloudflareAccount()
	accCopy.AccountType = "mutated"
	accCopy.Reserved[2] = 77

	liveAcc := a.getCloudflareAccount()
	if len(liveAcc.Reserved) != 3 || liveAcc.Reserved[0] != 1 || liveAcc.Reserved[1] != 2 || liveAcc.Reserved[2] != 3 {
		t.Fatalf("Cloudflare.Account.Reserved was aliased: got %v", liveAcc.Reserved)
	}
	if snap := a.snapshotState(); len(snap.Cloudflare.Account.Reserved) != 3 || snap.Cloudflare.Account.Reserved[0] != 1 {
		t.Fatalf("snapshotState Cloudflare.Account.Reserved was aliased: got %v", snap.Cloudflare.Account.Reserved)
	}

	// 4. Reload into a fresh app and verify all Cloudflare + 22 update/probe/version fields round-trip cleanly
	b := newApp(tmp)
	b.shell = newFakeDesktopShell()
	b.loadState()

	gotCF := b.cloudflareConfig()
	if gotCF.DefaultMode != warp.ModeWireGuard || gotCF.ChainedMode != warp.ModeMASQUE ||
		!gotCF.MasquePreferH2 || gotCF.CleanIP != "162.159.198.9" || gotCF.CleanPort != 8443 ||
		gotCF.ProbeURL != "http://captive.apple.com/hotspot-detect.html" ||
		!gotCF.Tunnel.Enabled || gotCF.Tunnel.Token != "tunnel-secret-token-1b" ||
		gotCF.Tunnel.Protocol != "quic" || !gotCF.Tunnel.PostQuantum || gotCF.Tunnel.HAConnections != 6 {
		t.Fatalf("Cloudflare round-trip mismatch: %+v", gotCF)
	}
	if gotCF.Account.DeviceID != "dev-ssot-1b" || gotCF.Account.WGPrivateKey != "wg-priv-ssot" ||
		gotCF.Account.MASQUEDeviceID != "masque-dev-1b" || gotCF.Account.MASQUEPrivateKey != "masque-priv-ssot" ||
		!gotCF.Account.MASQUEEnrolled || len(gotCF.Account.Reserved) != 3 || gotCF.Account.Reserved[2] != 3 {
		t.Fatalf("Cloudflare.Account round-trip mismatch: %+v", gotCF.Account)
	}
	if b.cloudflareUI.warpCleanEndpointInput.Peek() != "162.159.198.9:8443" {
		t.Fatalf("expected clean endpoint input hydrated, got %q", b.cloudflareUI.warpCleanEndpointInput.Peek())
	}

	if b.autoCheckUpdate() || b.autoCheckXray() || b.autoUpdateCore() || b.autoUpdateXray() ||
		b.useRunningServiceForUpd() || b.autoProbeOnStart() || b.autoProbePeriodic() ||
		b.autoProbeInterval() != 17 || b.settingsUI.autoProbeIntervalInput.Peek() != "17" ||
		b.githubMirror() != "https://mirror.example/" || b.updateProxy() != "socks5://127.0.0.1:10808" ||
		b.probeURL() != "https://probe.example/204" || b.downloadTestURL() != "https://speed.example/10mb" ||
		b.customNaiveBinaryPath() != "/opt/custom/naive" || b.customXrayBinaryPath() != "/opt/custom/xray" {
		t.Fatalf("Update/Probe settings round-trip mismatch: %+v", b.exportPersistedState())
	}

	gotMeta := b.coreVersionMeta()
	if gotMeta.LastKnownRemoteTag != "v155.0.0.1-1" || gotMeta.InstalledNaiveTag != "v154.0.0.1-1" ||
		gotMeta.InstalledNaiveSHA256 != "sha-naive-1b" || gotMeta.LastKnownRemoteXrayTag != "v25.2.1" ||
		gotMeta.InstalledXrayTag != "v25.1.1" || gotMeta.InstalledXraySHA256 != "sha-xray-1b" ||
		gotMeta.LastKnownRemoteGeodataTag != "202612200001" || gotMeta.InstalledGeodataTag != "202612190001" {
		t.Fatalf("CoreVersionMeta round-trip mismatch: %+v", gotMeta)
	}
}

// Phase 1c domains (Nodes/Routing and Gateway/DNS/TrafficMode/SystemProxyBypass) export from canonical Signals/Stores, deep-clone slices/structs, and round-trip through state.json.
func TestPhase1cSSOT_ExportHydratePersistAndDeepClone(t *testing.T) {
	tmp := t.TempDir()
	a := newApp(tmp)
	a.shell = newFakeDesktopShell()
	a.stateLoaded = true

	// 1. Mutate Nodes & Routing via canonical Store/Signal helpers
	preferH2 := true
	a.setServices([]config.Service{
		{
			ID:        "svc-1c-1",
			Name:      "Tokyo SSOT",
			Protocol:  config.ProtoNaive,
			Engine:    config.EngineSidecar,
			AutoStart: true,
			Tags:      []string{"JP", "AI"},
			Listens:   []string{"socks://127.0.0.1:1081"},
			Proxies:   []string{"https://u:p@jp.example.com:443"},
			WARPConfig: &config.WarpNodeConfig{
				Transport:      config.WarpTransportMasque,
				MasquePreferH2: &preferH2,
				Endpoint:       "162.159.192.1:443",
			},
		},
	})
	a.setRoutingRules([]routing.Rule{
		{
			ID:           "preset-block-ads",
			Name:         "广告拦截",
			Enabled:      true,
			GeoSite:      []string{"category-ads-all"},
			Action:       routing.RouteAction{Type: routing.ActionBlock},
		},
		{
			ID:           "custom-1c",
			Name:         "Work",
			Enabled:      true,
			DomainSuffix: []string{"corp.example.com"},
			GeoSite:      []string{"openai"},
			Action: routing.NewProxyAction(
				[]routing.TargetRef{{Kind: routing.TargetNode, Value: "svc-1c-1"}},
				routing.DispatchOrder,
				false,
			),
		},
	})
	a.setRoutingFinal(routing.NewProxyAction(
		[]routing.TargetRef{{Kind: routing.TargetTag, Value: "JP"}},
		routing.DispatchSmart,
		true,
	))
	a.commitRouting()

	// 2. Mutate Gateway, DNS & Traffic Takeover (13 fields) via canonical Signals/Store
	a.setGatewayEnabled(false)
	a.setGatewayPort(19090)
	a.setGatewayAllowLAN(true)
	a.setDomesticDNS("https://dns.alidns.com/dns-query")
	a.setRemoteDNS("https://dns.google/dns-query")
	a.setBootstrapDNS("114.114.114.114")
	a.setDNSStrategy("prefer_ipv6")
	a.setDirectDNSStrategy("ipv4_only")
	a.setProxyDNSStrategy("as_is")
	a.setDNSOptimisticCache(false)
	a.setTrafficModeState("sysproxy")
	a.setSystemProxyBypass([]string{"localhost", "127.0.0.1", "*.corp.local"})
	a.commitGateway()

	// 3. Verify PreferIPv4 stays consistent with DNSStrategy on export
	exported := a.exportPersistedState()
	if exported.DNSStrategy != "prefer_ipv6" || exported.PreferIPv4 {
		t.Fatalf("expected DNSStrategy=prefer_ipv6 -> PreferIPv4=false, got %q / %v", exported.DNSStrategy, exported.PreferIPv4)
	}

	// 4. Verify deep-clone isolation across exportPersistedState, accessors, and snapshots
	exported.Services[0].Name = "MUTATED"
	exported.Services[0].Tags[0] = "MUTATED"
	exported.Services[0].WARPConfig.Endpoint = "mutated:443"
	exported.RoutingRules[1].DomainSuffix[0] = "mutated.example"
	exported.RoutingRules[1].Action.Targets[0].Value = "mutated-node"
	exported.RoutingFinal.Targets[0].Value = "MUTATED"
	exported.SystemProxyBypass[0] = "mutated-bypass"

	svcsCopy := a.servicesSnapshot()
	svcsCopy[0].Tags[1] = "MUTATED"
	rulesCopy := a.routingRulesSnapshot()
	rulesCopy[1].GeoSite[0] = "mutated-site"
	finalCopy := a.routingFinal()
	finalCopy.Targets[0].Value = "MUTATED-FINAL"
	bypassCopy := a.systemProxyBypass()
	bypassCopy[1] = "mutated-bypass-2"

	liveSvcs := a.servicesSnapshot()
	if liveSvcs[0].Name != "Tokyo SSOT" || liveSvcs[0].Tags[0] != "JP" || liveSvcs[0].Tags[1] != "AI" || liveSvcs[0].WARPConfig.Endpoint != "162.159.192.1:443" {
		t.Fatalf("Services store was aliased: %+v", liveSvcs[0])
	}
	liveRules := a.routingRulesSnapshot()
	if liveRules[1].DomainSuffix[0] != "corp.example.com" || liveRules[1].GeoSite[0] != "openai" || liveRules[1].Action.Targets[0].Value != "svc-1c-1" {
		t.Fatalf("RoutingRules store was aliased: %+v", liveRules[1])
	}
	if liveFinal := a.routingFinal(); liveFinal.Targets[0].Value != "JP" {
		t.Fatalf("RoutingFinal signal was aliased: %+v", liveFinal)
	}
	if liveBypass := a.systemProxyBypass(); len(liveBypass) != 3 || liveBypass[0] != "localhost" || liveBypass[1] != "127.0.0.1" {
		t.Fatalf("SystemProxyBypass store was aliased: %v", liveBypass)
	}
	if snap := a.snapshotState(); snap.Services[0].Name != "Tokyo SSOT" || snap.SystemProxyBypass[0] != "localhost" {
		t.Fatalf("snapshotState was aliased: svc=%+v bypass=%v", snap.Services[0], snap.SystemProxyBypass)
	}

	// 5. Reload into a fresh app and verify all 16 fields round-trip cleanly
	b := newApp(tmp)
	b.shell = newFakeDesktopShell()
	b.loadState()

	gotSvcs := b.servicesSnapshot()
	if len(gotSvcs) != 1 || gotSvcs[0].ID != "svc-1c-1" || gotSvcs[0].Name != "Tokyo SSOT" {
		t.Fatalf("Services round-trip mismatch: %+v", gotSvcs)
	}
	foundCustomRule := false
	for _, r := range b.routingRulesSnapshot() {
		if r.ID == "custom-1c" && len(r.DomainSuffix) == 1 && r.DomainSuffix[0] == "corp.example.com" {
			foundCustomRule = true
		}
	}
	if !foundCustomRule {
		t.Fatalf("RoutingRules round-trip missing custom-1c: %+v", b.routingRulesSnapshot())
	}
	if gotFinal := b.routingFinal(); len(gotFinal.Targets) != 1 || gotFinal.Targets[0].Value != "JP" || !gotFinal.FallbackToPool {
		t.Fatalf("RoutingFinal round-trip mismatch: %+v", gotFinal)
	}
	if b.gatewayEnabled() || b.gatewayPort() != 19090 || b.settingsUI.gatewayPortInput.Peek() != "19090" ||
		!b.gatewayAllowLAN() || b.domesticDNS() != "https://dns.alidns.com/dns-query" ||
		b.remoteDNS() != "https://dns.google/dns-query" || b.bootstrapDNS() != "114.114.114.114" ||
		b.dnsStrategy() != "prefer_ipv6" || b.preferIPv4() ||
		b.directDNSStrategy() != "ipv4_only" || b.proxyDNSStrategy() != "as_is" ||
		b.dnsOptimisticCache() || b.trafficMode() != "sysproxy" ||
		len(b.systemProxyBypass()) != 3 || b.systemProxyBypass()[2] != "*.corp.local" {
		t.Fatalf("Gateway/DNS/Traffic round-trip mismatch: %+v", b.exportPersistedState())
	}
}

// Legacy bootstrapDoH/remoteDoH/preferIpv4 JSON fields migrate cleanly into canonical Phase 1c DNS signals on loadState().
func TestPhase1cSSOT_LegacyDNSMigrationOnLoad(t *testing.T) {
	tmp := t.TempDir()
	raw := []byte(`{
		"gatewayEnabled": true,
		"gatewayPort": 18089,
		"bootstrapDoH": "https://223.6.6.6/dns-query",
		"remoteDoH": "https://8.8.8.8/dns-query",
		"preferIpv4": false
	}`)
	if err := os.WriteFile(filepath.Join(tmp, "state.json"), raw, 0o600); err != nil {
		t.Fatalf("write legacy state.json: %v", err)
	}

	a := newApp(tmp)
	a.shell = newFakeDesktopShell()
	a.loadState()

	if a.domesticDNS() != "https://223.6.6.6/dns-query" {
		t.Fatalf("expected BootstrapDoH migrated to DomesticDNS, got %q", a.domesticDNS())
	}
	if a.remoteDNS() != "https://8.8.8.8/dns-query" {
		t.Fatalf("expected RemoteDoH migrated to RemoteDNS, got %q", a.remoteDNS())
	}
	if a.dnsStrategy() != "as_is" || a.preferIPv4() {
		t.Fatalf("expected preferIpv4=false -> dnsStrategy=as_is, got %q / %v", a.dnsStrategy(), a.preferIPv4())
	}
	exported := a.exportPersistedState()
	if exported.BootstrapDoH != "" || exported.RemoteDoH != "" {
		t.Fatalf("expected deprecated DoH aliases cleared on export, got bootstrapDoH=%q remoteDoH=%q", exported.BootstrapDoH, exported.RemoteDoH)
	}
}

// Minimal &app{} instances safely hydrate canonical signals on loadState() without clobbering pre-set signals, and compose updateNet/gateway snapshots directly from stateSnap + gwRuntime.
func TestPhase2And3SSOT_MinimalAppHydrateAndComposedSnapshots(t *testing.T) {
	tmp := t.TempDir()
	raw := []byte(`{
		"gatewayEnabled": true,
		"gatewayPort": 18443,
		"trafficMode": "tun",
		"updateProxy": "socks5://127.0.0.1:10888",
		"githubMirror": "https://gh.example/",
		"useRunningServiceForUpdate": false,
		"services": [{"id": "min-1", "name": "Minimal Node"}]
	}`)
	if err := os.WriteFile(filepath.Join(tmp, "state.json"), raw, 0o600); err != nil {
		t.Fatalf("write state.json: %v", err)
	}

	a := &app{dataDir: tmp, shell: newFakeDesktopShell()}
	a.setActiveTab(TabSettings)
	a.loadState()

	if a.activeTabID() != TabSettings {
		t.Fatalf("loadState clobbered pre-set activeTab: got %v", a.activeTabID())
	}
	if a.servicesLen() != 1 || a.servicesSnapshot()[0].ID != "min-1" {
		t.Fatalf("expected minimal &app{} loadState to hydrate services store, got %+v", a.servicesSnapshot())
	}
	if a.gatewayPort() != 18443 || a.trafficMode() != "tun" {
		t.Fatalf("expected minimal &app{} loadState to hydrate gateway signals, got port=%d mode=%q", a.gatewayPort(), a.trafficMode())
	}

	// snapshotUpdateNetConfig reads lock-free from stateSnap without a separate config cache.
	netCfg := a.snapshotUpdateNetConfig()
	if netCfg.ProxyURL != "socks5://127.0.0.1:10888" || netCfg.GitHubMirror != "https://gh.example/" || netCfg.UseRunningService {
		t.Fatalf("unexpected snapshotUpdateNetConfig: %+v", netCfg)
	}
	if a.refreshUpdateNetConfig() {
		t.Fatalf("expected no change when update net config matches lastUpdateNetCfg")
	}
	a.settingsUI.updateProxy.Set("http://127.0.0.1:8888")
	a.commitUpdateSettings()
	if got := a.snapshotUpdateNetConfig().ProxyURL; got != "http://127.0.0.1:8888" {
		t.Fatalf("expected snapshotUpdateNetConfig to reflect updated stateSnap, got %q", got)
	}

	// getGatewaySnapshot composes persisted stateSnap + gwRuntime, and TrafficModeOverride works across TUN fallback and clears on UI commit.
	gwSnap := a.getGatewaySnapshot()
	if !gwSnap.Initialized || gwSnap.GatewayPort != 18443 || gwSnap.TrafficMode != "tun" || len(gwSnap.Services) != 1 {
		t.Fatalf("unexpected composed gateway snapshot: %+v", gwSnap)
	}
	a.setSnapshotTrafficModeLocked("port")
	if a.getTrafficMode() != "port" || a.getGatewaySnapshot().TrafficMode != "port" {
		t.Fatalf("expected temporary TUN fallback override to report port mode, got mode=%q snap=%q", a.getTrafficMode(), a.getGatewaySnapshot().TrafficMode)
	}
	a.setTrafficModeState("sysproxy")
	if a.getTrafficMode() != "sysproxy" || a.getGatewaySnapshot().TrafficMode != "sysproxy" || a.snapshotState().TrafficMode != "sysproxy" {
		t.Fatalf("expected setTrafficModeState to clear override and publish sysproxy, got mode=%q snap=%q state=%q",
			a.getTrafficMode(), a.getGatewaySnapshot().TrafficMode, a.snapshotState().TrafficMode)
	}
}

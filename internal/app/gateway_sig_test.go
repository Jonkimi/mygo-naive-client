package app

import (
	"testing"
	"time"

	"naive-client/internal/config"
	"naive-client/internal/geodata"
	"naive-client/internal/routing"
	"naive-client/internal/tailnet"
	"naive-client/internal/warp"
)

// Regression: non-gateway changes (disabled rules, rule name/description, blocker-managed ads toggle,
// unused GeoTag, Cloudflare ProbeURL / account metadata / inactive Tunnel, sidecar credentials/listens,
// node tag ordering / existing pool membership, inactive Tailnet fields) must not alter
// gatewayConfigSignatureForSnapshot and cause unnecessary gateway restarts.
func TestGatewayConfigSignature_IgnoresNonGatewayChanges(t *testing.T) {
	a, _, _ := newTestApp(t, []config.Service{
		{
			ID:         "svc-native",
			Name:       "Native Node",
			Engine:     config.EngineSingBox,
			Protocol:   config.ProtoVLESS,
			Server:     "native.example.com",
			ServerPort: 443,
			UUID:       "11111111-1111-1111-1111-111111111111",
			Tags:       []string{"US", "Streaming"},
			Listens:    []string{"socks://127.0.0.1:2080"},
		},
		{
			ID:       "svc-sidecar",
			Name:     "Sidecar Node",
			Engine:   config.EngineSidecar,
			Protocol: config.ProtoNaive,
			Proxies:  []string{"https://user1:pass1@sidecar.example.com:443"},
			Listens:  []string{"socks://127.0.0.1:1081", "http://127.0.0.1:1082"},
			Tags:     []string{"Streaming", "US"},
		},
	})
	a.mutateStateForTest(func(st *PersistedState) {
		st.RoutingRules = []routing.Rule{
			{
				ID:           "rule-custom",
				Name:         "Custom Rule",
				Description:  "initial desc",
				Enabled:      true,
				DomainSuffix: []string{"example.org"},
				Action:       routing.RouteAction{Type: routing.ActionProxyPool},
			},
			{
				ID:          "preset-block-ads",
				Name:        "Block Ads",
				Enabled:     true,
				GeoSite:     []string{"category-ads-all"},
				Action:      routing.RouteAction{Type: routing.ActionBlock},
			},
			{
				ID:           "rule-disabled",
				Name:         "Disabled Rule",
				Enabled:      false,
				DomainSuffix: []string{"disabled.example.com"},
				Action:       routing.RouteAction{Type: routing.ActionDirect},
			},
		}
		st.TailnetEnabled = true
		st.TailnetMode = string(tailnet.ModeHost)
	})
	a.refreshGatewaySnapshot()

	baseSig := a.gatewayConfigSignature()

	// 1. Editing, adding, or deleting disabled rules must not change signature.
	a.updateRoutingRules(func(rules []routing.Rule) []routing.Rule {
		rules[2].DomainSuffix = []string{"changed-disabled.example.com"}
		return append(rules, routing.Rule{
			ID:           "rule-disabled-2",
			Name:         "Another Disabled",
			Enabled:      false,
			DomainSuffix: []string{"ignored.example.com"},
			Action:       routing.RouteAction{Type: routing.ActionBlock},
		})
	})
	if got := a.gatewayConfigSignature(); got != baseSig {
		t.Fatal("modifying/adding disabled rules must not change gatewayConfigSignature")
	}

	// 2. Renaming or changing description of an enabled rule must not change signature.
	a.updateRoutingRules(func(rules []routing.Rule) []routing.Rule {
		rules[0].Name = "Renamed Custom Rule"
		rules[0].Description = "updated description"
		return rules
	})
	if got := a.gatewayConfigSignature(); got != baseSig {
		t.Fatal("changing enabled rule Name/Description must not change gatewayConfigSignature")
	}

	// 3. Toggling blocker-managed preset-block-ads rule must not change signature when blocker is active.
	if a.blocker == nil {
		t.Fatal("expected test app to initialize blocker")
	}
	a.updateRoutingRules(func(rules []routing.Rule) []routing.Rule {
		rules[1].Enabled = false
		return rules
	})
	if got := a.gatewayConfigSignature(); got != baseSig {
		t.Fatal("toggling blocker-managed category-ads-all rule must not change gatewayConfigSignature")
	}

	// 4. Changing GeoTag when no enabled rule uses GeoSite/GeoIP must not change signature.
	a.localGeodataVersion = "2026.12.27"
	a.cachedSiteDB = &geodata.GeoSiteDB{}
	if got := a.gatewayConfigSignature(); got != baseSig {
		t.Fatal("changing GeoTag without any enabled GeoSite/GeoIP rules must not change gatewayConfigSignature")
	}
	a.cachedSiteDB = nil

	// 5. Cloudflare ProbeURL, WarpEnabled, DirectWarpEnabled, inactive Tunnel edits, and WARP account metadata.
	a.mutateStateForTest(func(st *PersistedState) {
		st.Cloudflare.ProbeURL = "https://cp.cloudflare.com/generate_204"
		st.Cloudflare.WarpEnabled = true
		st.Cloudflare.DirectWarpEnabled = true
		st.Cloudflare.Tunnel.Enabled = false
		st.Cloudflare.Tunnel.Token = "draft-token-while-disabled"
		st.Cloudflare.Tunnel.Protocol = "http2"
		st.Cloudflare.Tunnel.PostQuantum = true
		st.Cloudflare.Account.LicenseKey = "XXXX-YYYY-ZZZZ"
		st.Cloudflare.Account.AccountType = "unlimited"
		st.Cloudflare.Account.AccountID = "acc-123"
		st.Cloudflare.Account.AccessToken = "tok-123"
		st.Cloudflare.Account.DeviceID = "dev-123"
	})
	if got := a.gatewayConfigSignature(); got != baseSig {
		t.Fatal("changing Cloudflare ProbeURL / metadata / disabled Tunnel fields must not change gatewayConfigSignature")
	}

	// 6. Sidecar credentials, secondary listen address, native listens, tag order, and residual WARPConfig.
	a.updateServices(func(svcs []config.Service) []config.Service {
		svcs[0].Tags = []string{"Streaming", "US"}
		svcs[0].Listens = []string{"socks://127.0.0.1:2999"}
		svcs[0].WARPConfig = &config.WarpNodeConfig{Endpoint: "162.159.198.2:443"} // EnableWARP is false
		svcs[1].Proxies = []string{"https://user2:pass2@sidecar.example.com:8443"}
		svcs[1].Listens = []string{"socks://127.0.0.1:1081", "http://127.0.0.1:1999"}
		svcs[1].ExtraJSON = `{"insecure-concurrency":4}`
		svcs[1].Tags = []string{"US"} // "Streaming" still exists on svcs[0]
		return svcs
	})
	if got := a.gatewayConfigSignature(); got != baseSig {
		t.Fatal("changing sidecar credentials, secondary listens, tag order, or unused WARPConfig must not change gatewayConfigSignature")
	}

	// 7. Sidecar primary port change MUST change signature.
	a.updateServices(func(svcs []config.Service) []config.Service {
		svcs[1].Listens = []string{"socks://127.0.0.1:1091"}
		return svcs
	})
	sigPortChanged := a.gatewayConfigSignature()
	if sigPortChanged == baseSig {
		t.Fatal("changing sidecar primary listen port must change gatewayConfigSignature")
	}
	baseSig = sigPortChanged

	// 8. Adding a brand-new tag pool MUST change signature.
	a.updateServices(func(svcs []config.Service) []config.Service {
		svcs[0].Tags = append(svcs[0].Tags, "NewPool")
		return svcs
	})
	sigNewTag := a.gatewayConfigSignature()
	if sigNewTag == baseSig {
		t.Fatal("adding a previously non-existent tag pool must change gatewayConfigSignature")
	}
	baseSig = sigNewTag

	// 9. Tailnet embedded-only fields in ModeHost must not change signature; ExposeMixedPort when AllowLAN=false MUST.
	a.mutateStateForTest(func(st *PersistedState) {
		st.TailnetAdvertiseExit = true
		st.TailnetAcceptRoutes = false
		st.TailnetAuthKey = "tskey-auth-ignored-in-host"
	})
	if got := a.gatewayConfigSignature(); got != baseSig {
		t.Fatal("changing embedded-only Tailnet options in ModeHost must not change gatewayConfigSignature")
	}

	a.mutateStateForTest(func(st *PersistedState) {
		st.TailnetExposeMixedPort = true
	})
	sigExpose := a.gatewayConfigSignature()
	if sigExpose == baseSig {
		t.Fatal("toggling TailnetExposeMixedPort with AllowLAN=false must change gatewayConfigSignature")
	}

	// 10. With AllowLAN=true, toggling TailnetExposeMixedPort must NOT change signature (wildcard host already binds all interfaces).
	a.mutateStateForTest(func(st *PersistedState) {
		st.GatewayAllowLAN = true
	})
	sigAllowLAN := a.gatewayConfigSignature()
	a.mutateStateForTest(func(st *PersistedState) {
		st.TailnetExposeMixedPort = false
	})
	if got := a.gatewayConfigSignature(); got != sigAllowLAN {
		t.Fatal("toggling TailnetExposeMixedPort while GatewayAllowLAN=true must not change gatewayConfigSignature")
	}

	// 11. In ModeEmbedded, AdvertiseExitNode/AcceptRoutes MUST change signature, while AuthKey/ControlURL/Hostname stay gated on explicit Apply & Reconnect.
	a.mutateStateForTest(func(st *PersistedState) {
		st.TailnetMode = string(tailnet.ModeEmbedded)
	})
	sigEmb := a.gatewayConfigSignature()
	a.mutateStateForTest(func(st *PersistedState) {
		st.TailnetAuthKey = "tskey-auth-typing"
		st.TailnetControlURL = "https://headscale.example.com"
		st.TailnetHostname = "my-laptop"
	})
	if got := a.gatewayConfigSignature(); got != sigEmb {
		t.Fatal("typing Tailnet AuthKey/ControlURL/Hostname must not change gatewayConfigSignature")
	}
	a.mutateStateForTest(func(st *PersistedState) {
		st.TailnetAcceptRoutes = true
	})
	if got := a.gatewayConfigSignature(); got == sigEmb {
		t.Fatal("toggling TailnetAcceptRoutes in ModeEmbedded must change gatewayConfigSignature")
	}

	// 12. With a WARP node present, non-transport WARP account updates (LicenseKey/AccountType) still do not restart,
	// whereas transport key updates (WGPrivateKey) DO change signature.
	a.updateServices(func(svcs []config.Service) []config.Service {
		return append(svcs, config.Service{
			ID:       config.BuiltinWarpServiceID,
			Name:     "Cloudflare WARP",
			Engine:   config.EngineSingBox,
			Protocol: config.ProtoWARP,
		})
	})
	sigWarp := a.gatewayConfigSignature()
	a.mutateStateForTest(func(st *PersistedState) {
		st.Cloudflare.Account.LicenseKey = "AAAA-BBBB-CCCC"
		st.Cloudflare.Account.AccountType = "team"
		st.Cloudflare.Account.AccountID = "acc-999"
		st.Cloudflare.Account.DeviceID = "dev-999"
		st.Cloudflare.Account.AccessToken = "tok-999"
		st.Cloudflare.ChainedMode = warp.ModeMASQUE // no chained WARP node present
	})
	if got := a.gatewayConfigSignature(); got != sigWarp {
		t.Fatal("updating non-transport WARP account metadata or unused ChainedMode must not change gatewayConfigSignature")
	}
	a.mutateStateForTest(func(st *PersistedState) {
		st.Cloudflare.Account.WGPrivateKey = "new-wg-private-key"
	})
	if got := a.gatewayConfigSignature(); got == sigWarp {
		t.Fatal("updating WARP WGPrivateKey with a WARP node present must change gatewayConfigSignature")
	}
}

// Verifies running gateway is not restarted by toggling blocker ads, renaming rules,
// changing Cloudflare ProbeURL, calling initDNS without DNS changes, or repeating setTrafficMode("tun").
func TestGatewayLifecycle_NoSpuriousRestarts(t *testing.T) {
	a, _, _ := newTestApp(t, []config.Service{
		{
			ID:         "svc-1",
			Name:       "Node 1",
			Engine:     config.EngineSingBox,
			Protocol:   config.ProtoVLESS,
			Server:     "node1.example.com",
			ServerPort: 443,
			UUID:       "11111111-1111-1111-1111-111111111111",
		},
	})
	a.setGatewayPort(freeLocalPort(t))
	a.setGatewayEnabled(true)
	a.mutateStateForTest(func(st *PersistedState) {
		st.TailnetEnabled = true
		st.TailnetMode = string(tailnet.ModeHost)
	})
	a.commitTailnet()
	a.commitGateway()

	if err := a.startGateway(); err != nil {
		t.Fatalf("startGateway failed: %v", err)
	}
	defer a.stopGateway()

	initialGW := a.getGateway()
	if initialGW == nil {
		t.Fatal("expected running gateway")
	}

	assertSameGW := func(action string) {
		t.Helper()
		// Wait briefly for any erroneously scheduled background sync loop to run.
		deadline := time.Now().Add(150 * time.Millisecond)
		for time.Now().Before(deadline) {
			a.gatewaySyncMu.Lock()
			busy := a.gatewaySyncRunning || a.gatewaySyncPending
			a.gatewaySyncMu.Unlock()
			if !busy {
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
		if got := a.getGateway(); got != initialGW {
			t.Fatalf("%s spuriously restarted gateway (%p -> %p)", action, initialGW, got)
		}
	}

	// 1. Toggling blocker ad-block switch must not restart gateway.
	a.setBlockerBlockAds(!a.blockerBlockAds())
	assertSameGW("setBlockerBlockAds")

	// 2. Renaming an enabled rule must not restart gateway.
	a.updateRoutingRules(func(rules []routing.Rule) []routing.Rule {
		for i := range rules {
			if rules[i].Enabled {
				rules[i].Name = "Renamed Live Rule"
				rules[i].Description = "Updated Live Desc"
				break
			}
		}
		return rules
	})
	a.commitRouting()
	assertSameGW("rename enabled rule")

	// 3. Updating Cloudflare ProbeURL must not restart gateway.
	a.cloudflareUI.warpProbeURL.Set("https://cp.cloudflare.com/generate_204")
	a.commitCloudflare()
	assertSameGW("update Cloudflare ProbeURL")

	// 4. Calling initDNS when DNS config did not change must not restart gateway.
	a.initDNS()
	assertSameGW("no-op initDNS")

	// 5. Toggling embedded-only Tailnet switches while in ModeHost must not restart gateway.
	a.tailnetUI.advertiseExit.Set(true)
	a.tailnetUI.acceptRoutes.Set(false)
	a.commitTailnet()
	assertSameGW("toggle embedded-only Tailnet switches in ModeHost")

	// 6. Calling setTrafficMode("tun") twice must not restart gateway on the second call.
	if err := a.setTrafficMode("tun"); err != nil {
		t.Fatalf("first setTrafficMode('tun') failed: %v", err)
	}
	tunGW := a.getGateway()
	if tunGW == nil {
		t.Fatal("expected gateway running in tun mode")
	}
	if err := a.setTrafficMode("tun"); err != nil {
		t.Fatalf("second setTrafficMode('tun') failed: %v", err)
	}
	if got := a.getGateway(); got != tunGW {
		t.Fatalf("redundant setTrafficMode('tun') restarted gateway (%p -> %p)", tunGW, got)
	}
}

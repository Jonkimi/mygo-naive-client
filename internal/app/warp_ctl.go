package app

import (
	"context"
	"net"
	"strconv"
	"strings"
	"time"

	"naive-client/internal/config"
	"naive-client/internal/runner"
	"naive-client/internal/warp"
)

func mergeRegisteredWarpAccount(cur, base, enrolled warp.Account) warp.Account {
	out := cur.Clone()
	if enrolled.DeviceID != "" {
		out.DeviceID = enrolled.DeviceID
		out.AccessToken = enrolled.AccessToken
		out.AccountID = enrolled.AccountID
		out.AccountType = enrolled.AccountType
		out.LicenseKey = enrolled.LicenseKey
		out.WGPrivateKey = enrolled.WGPrivateKey
		out.WGPublicKey = enrolled.WGPublicKey
		out.WGPeerPublicKey = enrolled.WGPeerPublicKey
		out.ClientID = enrolled.ClientID
		out.Reserved = append([]uint8(nil), enrolled.Reserved...)
		out.IPv4 = enrolled.IPv4
		out.IPv6 = enrolled.IPv6
	}
	if enrolled.MASQUEDeviceID != "" || enrolled.MASQUEPrivateKey != "" {
		if cur.MASQUEPrivateKey == "" || cur.MASQUEPrivateKey == base.MASQUEPrivateKey {
			out.MASQUEDeviceID = enrolled.MASQUEDeviceID
			out.MASQUEToken = enrolled.MASQUEToken
			out.MASQUEPrivateKey = enrolled.MASQUEPrivateKey
			out.MASQUEPublicKey = enrolled.MASQUEPublicKey
			out.MASQUECertPEM = enrolled.MASQUECertPEM
			out.MASQUEIPv4 = enrolled.MASQUEIPv4
			out.MASQUEIPv6 = enrolled.MASQUEIPv6
			out.MASQUEEnrolled = enrolled.MASQUEEnrolled
		}
	}
	return out
}

// Cloudflare WARP registration and license actions
func (a *app) triggerWarpRegister() {
	if a.warpRegistering {
		return
	}
	a.warpRegistering = true
	a.cloudflareUI.bumpRev()
	accSnap := a.getCloudflareAccount()
	licenseSnap := a.cloudflareUI.warpLicenseInput.Peek()
	go func() {
		defer func() {
			a.dispatchUI(func() {
				a.warpRegistering = false
				a.cloudflareUI.bumpRev()
			})
		}()
		cli := warp.NewClient(nil)
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		acc, err := cli.ProvisionAll(ctx, accSnap, licenseSnap)
		a.dispatchUI(func() {
			cat := a.catalog()
			if err != nil {
				a.toast(cat.CloudflareWarpToastRegFailed(err.Error()))
				return
			}
			a.gatewayMu.Lock()
			merged := mergeRegisteredWarpAccount(a.state.Cloudflare.Account, accSnap, acc)
			a.state.Cloudflare.Account = merged
			a.gwSnap.Cloudflare.Account = merged.Clone()
			a.gatewayMu.Unlock()
			a.saveState()
			a.toast(cat.CloudflareWarpToastRegSuccess(merged.IPv4))
			for _, svc := range a.snapshotServices() {
				if (svc.EffectiveProtocol() == config.ProtoWARP || svc.HasInlineWARP()) && a.mgr != nil && a.mgr.StatusOf(svc.ID).State == runner.StateRunning {
					a.mgr.ProbeService(svc, a.probeURLForService(svc))
				}
			}
		})
	}()
}

func (a *app) triggerWarpBindLicense() {
	key := strings.TrimSpace(a.cloudflareUI.warpLicenseInput.Peek())
	if key == "" {
		a.toast(a.catalog().CloudflareWarpToastLicenseEmpty())
		return
	}
	if a.warpBindingLicense {
		return
	}
	a.warpBindingLicense = true
	a.cloudflareUI.bumpRev()
	accSnap := a.getCloudflareAccount()
	go func() {
		defer func() {
			a.dispatchUI(func() {
				a.warpBindingLicense = false
				a.cloudflareUI.bumpRev()
			})
		}()
		cli := warp.NewClient(nil)
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		err := cli.BindLicense(ctx, &accSnap, key)
		a.dispatchUI(func() {
			cat := a.catalog()
			if err != nil {
				a.toast(cat.CloudflareWarpToastLicenseFailed(err.Error()))
				return
			}
			a.gatewayMu.Lock()
			merged := a.state.Cloudflare.Account.Clone()
			merged.LicenseKey = key
			if accSnap.AccountType != "" {
				merged.AccountType = accSnap.AccountType
			}
			if accSnap.AccountID != "" {
				merged.AccountID = accSnap.AccountID
			}
			a.state.Cloudflare.Account = merged
			a.gwSnap.Cloudflare.Account = merged.Clone()
			a.gatewayMu.Unlock()
			a.cloudflareUI.warpShowLicenseForm.Set(false)
			a.saveState()
			a.toast(cat.CloudflareWarpToastLicenseSuccess(merged.AccountType))
		})
	}()
}

func (a *app) resetWarpNodesHealth(reprobe bool) {
	for _, svc := range a.snapshotServices() {
		if svc.EffectiveProtocol() != config.ProtoWARP && !svc.HasInlineWARP() {
			continue
		}
		a.cancelCooldownWakeup(svc.ID)
		if a.tracker != nil {
			a.tracker.ResetNode(svc.ID)
		}
		if a.mgr != nil {
			a.mgr.ClearErrors(svc.ID)
			if reprobe && a.desktop().BackgroundEnabled() && a.mgr.StatusOf(svc.ID).State == runner.StateRunning {
				a.mgr.ProbeService(svc, a.probeURLForService(svc))
			}
		}
	}
}

func (a *app) applyWarpCleanEndpoint(raw string) {
	raw = strings.TrimSpace(raw)
	if a.cloudflareUI != nil {
		a.cloudflareUI.warpCleanEndpointInput.Set(raw)
	}
	if raw == "" {
		a.state.Cloudflare.CleanIP = ""
		a.state.Cloudflare.CleanPort = 0
	} else if h, pStr, err := net.SplitHostPort(raw); err == nil {
		a.state.Cloudflare.CleanIP = strings.Trim(h, "[]")
		if p, err := strconv.Atoi(pStr); err == nil && p > 0 {
			a.state.Cloudflare.CleanPort = p
		} else {
			a.state.Cloudflare.CleanPort = 0
		}
	} else {
		a.state.Cloudflare.CleanIP = strings.Trim(raw, "[]")
		a.state.Cloudflare.CleanPort = 0
	}
	a.saveState()
	a.resetWarpNodesHealth(false)
}

func (a *app) triggerWarpEndpointScan() {
	if a.warpScanning {
		return
	}
	a.warpScanning = true
	a.cloudflareUI.bumpRev()
	mode := a.state.Cloudflare.EffectiveDirectMode()
	preferH2 := a.state.Cloudflare.MasquePreferH2
	acc := a.getCloudflareAccount()
	scanner := a.warpEndpointScanner
	if scanner == nil {
		scanner = warp.ScanBestEndpoints
	}

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
		defer cancel()
		results, err := scanner(ctx, warp.ScanOptions{
			Mode:           mode,
			PreferH2:       preferH2,
			TLSFragment:    true,
			UTLS:           true,
			Account:        &acc,
			Dialer:         warp.NewBypassTUNDialer(),
			TopN:           8,
			SampleCount:    64,
			Concurrency:    24,
			ProbeRounds:    3,
			PerProbeTimout: 2500 * time.Millisecond,
		})
		a.dispatchUI(func() {
			defer func() { a.cloudflareUI.bumpRev() }()
			a.warpScanning = false
			cat := a.catalog()
			if err != nil {
				a.toast(cat.CloudflareWarpScanFailed(err.Error()))
				return
			}
			a.warpScanResults = results
			if len(results) == 0 {
				a.toast(cat.CloudflareWarpScanEmpty())
				return
			}
			best := results[0]
			a.applyWarpCleanEndpoint(best.Endpoint)
			lossPct := int(best.LossRate*100 + 0.5)
			a.toast(cat.CloudflareWarpScanSuccess(best.Endpoint, int(best.RTT.Milliseconds()), lossPct))
		})
	}()
}

// otherWarpRuleCount counts the routing rules (including the final fallback)
// that target the built-in WARP node, excluding the Direct ➔ WARP preset.
func (a *app) otherWarpRuleCount() int {
	n := 0
	if a.state.RoutingFinal.TargetsNode(config.BuiltinWarpServiceID) {
		n++
	}
	for _, r := range a.state.RoutingRules {
		if r.ID != "preset-cn-direct" && r.Enabled && r.Action.TargetsNode(config.BuiltinWarpServiceID) {
			n++
		}
	}
	return n
}

func (a *app) isBuiltinWarpNeeded() bool {
	if a.state.RoutingFinal.TargetsNode(config.BuiltinWarpServiceID) {
		return true
	}
	for _, r := range a.state.RoutingRules {
		if r.Enabled && r.Action.TargetsNode(config.BuiltinWarpServiceID) {
			return true
		}
	}
	return false
}

func (a *app) startBuiltinWarpIfReady(warpSvc config.Service) {
	if a.mgr != nil && a.mgr.StatusOf(config.BuiltinWarpServiceID).State != runner.StateRunning {
		if a.getGateway() != nil || a.state.GatewayEnabled {
			_ = a.mgr.Start(warpSvc)
		}
	}
}

func (a *app) startBuiltinWarpService() {
	for _, s := range a.state.Services {
		if s.IsBuiltinWarp() {
			a.startBuiltinWarpIfReady(s)
			return
		}
	}
}

func (a *app) syncBuiltinWarpService() {
	needed := a.isBuiltinWarpNeeded()
	foundIdx := -1
	for i, s := range a.state.Services {
		if s.IsBuiltinWarp() {
			foundIdx = i
			break
		}
	}

	if needed {
		created := foundIdx < 0
		cat := a.catalog()
		nodeName := cat.BuiltinWarpNodeName()
		if nodeName == "" {
			nodeName = "Cloudflare WARP"
		}

		cleanIP := a.state.Cloudflare.CleanIP
		if a.state.Cloudflare.CleanPort > 0 && cleanIP != "" {
			cleanIP = net.JoinHostPort(cleanIP, strconv.Itoa(a.state.Cloudflare.CleanPort))
		}

		warpTransport := config.WarpTransportMasque
		if a.state.Cloudflare.EffectiveDirectMode() == warp.ModeWireGuard {
			warpTransport = config.WarpTransportWireGuard
		}

		preferH2 := a.state.Cloudflare.MasquePreferH2
		warpSvc := config.Service{
			ID:        config.BuiltinWarpServiceID,
			Name:      nodeName,
			Protocol:  config.ProtoWARP,
			Engine:    config.EngineSingBox,
			AutoStart: true,
			WARPConfig: &config.WarpNodeConfig{
				Transport:      warpTransport,
				MasquePreferH2: &preferH2,
				Endpoint:       cleanIP,
			},
		}

		if created {
			a.state.Services = append(a.state.Services, warpSvc)
		} else {
			a.state.Services[foundIdx].Name = nodeName
			a.state.Services[foundIdx].AutoStart = true
			if a.state.Services[foundIdx].WARPConfig == nil {
				a.state.Services[foundIdx].WARPConfig = warpSvc.WARPConfig
			} else {
				a.state.Services[foundIdx].WARPConfig.Transport = warpTransport
				a.state.Services[foundIdx].WARPConfig.MasquePreferH2 = &preferH2
				a.state.Services[foundIdx].WARPConfig.Endpoint = cleanIP
			}
			warpSvc = a.state.Services[foundIdx]
		}

		a.refreshServicesSnapshot()
		if created {
			a.startBuiltinWarpIfReady(warpSvc)
		}

		registered := a.getCloudflareAccount().IsRegistered()
		if !registered && !a.warpRegistering {
			a.triggerWarpRegister()
		}
	} else {
		if foundIdx >= 0 {
			if a.mgr != nil {
				_ = a.mgr.Stop(config.BuiltinWarpServiceID)
			}
			a.state.Services = append(a.state.Services[:foundIdx], a.state.Services[foundIdx+1:]...)
			a.refreshServicesSnapshot()
		}
	}
}

func (a *app) syncCompanionWarpServices() {
	a.gatewayMu.Lock()
	prev := a.state.Services
	next := config.ExpandCompanionWarpServices(prev)
	nextIDs := make(map[string]bool, len(next))
	for _, s := range next {
		nextIDs[s.ID] = true
	}
	var removedIDs []string
	for _, s := range prev {
		if s.IsCompanionWarp() && !nextIDs[s.ID] {
			removedIDs = append(removedIDs, s.ID)
		}
	}
	a.state.Services = next
	a.gatewayMu.Unlock()

	for _, id := range removedIDs {
		if a.mgr != nil {
			a.mgr.Remove(id)
		}
		if a.expandedLogs != nil {
			delete(a.expandedLogs, id)
		}
		if a.nodesUI != nil && a.nodesUI.openNodeMenuID.Peek() == id {
			a.setOpenNodeMenuID("")
		}
		if a.drawers != nil && a.drawers.nodeID.Peek() == id {
			a.setActiveNodeDrawerID("")
		}
		if a.logs != nil && a.logs.drawerID.Peek() == id {
			a.setActiveLogDrawerID("")
		}
	}

	a.refreshServicesSnapshot()
	if !a.getCloudflareAccount().IsRegistered() && !a.warpRegistering {
		for _, svc := range a.snapshotServices() {
			if svc.IsCompanionWarp() || svc.HasInlineWARP() {
				a.triggerWarpRegister()
				break
			}
		}
	}
}

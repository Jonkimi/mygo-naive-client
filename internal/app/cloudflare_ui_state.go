package app

import (
	"net"
	"slices"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"

	"naive-client/internal/warp"
)

// cloudflareUIState owns all reactive UI signals and scroll state for the
// Cloudflare page (WARP egress and Tunnel ingress).
// Canonical persisted warp.Config fields live in these signals and are exported
// via exportConfig() (deep-cloned) and hydrated via hydrate() on load/test setup.
type cloudflareUIState struct {
	// Transient UI state
	subTab                 *ui.Signal[int]
	rev                    *ui.Signal[uint64]
	warpShowLicenseForm    *ui.Signal[bool]
	warpLicenseInput       *ui.Signal[string]
	warpCleanEndpointInput *ui.Signal[string]
	warpShowAdvanced       *ui.Signal[bool]
	tunnelTokenVisible     *ui.Signal[bool]

	// Canonical persisted Cloudflare / WARP / Tunnel state
	warpEnabled         *ui.Signal[bool]
	directWarpEnabled   *ui.Signal[bool]
	account             *ui.Signal[warp.Account]
	defaultMode         *ui.Signal[warp.Mode]
	chainedMode         *ui.Signal[warp.Mode]
	warpMasquePreferH2  *ui.Signal[bool]
	cleanIP             *ui.Signal[string]
	cleanPort           *ui.Signal[int]
	warpProbeURL        *ui.Signal[string]
	tunnelEnabled       *ui.Signal[bool]
	tunnelToken         *ui.Signal[string]
	tunnelProtocol      *ui.Signal[string]
	tunnelPostQuantum   *ui.Signal[bool]
	tunnelHAConnections *ui.Signal[int]

	scroll *ui.ScrollState
}

func warpAccountEqual(a, b warp.Account) bool {
	return a.DeviceID == b.DeviceID &&
		a.AccessToken == b.AccessToken &&
		a.AccountID == b.AccountID &&
		a.AccountType == b.AccountType &&
		a.LicenseKey == b.LicenseKey &&
		a.WGPrivateKey == b.WGPrivateKey &&
		a.WGPublicKey == b.WGPublicKey &&
		a.WGPeerPublicKey == b.WGPeerPublicKey &&
		a.ClientID == b.ClientID &&
		slices.Equal(a.Reserved, b.Reserved) &&
		a.IPv4 == b.IPv4 &&
		a.IPv6 == b.IPv6 &&
		a.MASQUEDeviceID == b.MASQUEDeviceID &&
		a.MASQUEToken == b.MASQUEToken &&
		a.MASQUEPrivateKey == b.MASQUEPrivateKey &&
		a.MASQUEPublicKey == b.MASQUEPublicKey &&
		a.MASQUECertPEM == b.MASQUECertPEM &&
		a.MASQUEIPv4 == b.MASQUEIPv4 &&
		a.MASQUEIPv6 == b.MASQUEIPv6 &&
		a.MASQUEEnrolled == b.MASQUEEnrolled
}

func formatWarpCleanEndpoint(cf warp.Config) string {
	ip := strings.TrimSpace(cf.CleanIP)
	if ip == "" {
		return ""
	}
	if cf.CleanPort > 0 {
		return net.JoinHostPort(ip, strconv.Itoa(cf.CleanPort))
	}
	return ip
}

func newCloudflareUIState(cf warp.Config) *cloudflareUIState {
	return &cloudflareUIState{
		subTab:                 ui.NewSignal(0),
		rev:                    ui.NewSignal[uint64](0),
		warpShowLicenseForm:    ui.NewSignal(false),
		warpLicenseInput:       ui.NewSignal(""),
		warpCleanEndpointInput: ui.NewSignal(formatWarpCleanEndpoint(cf)),
		warpShowAdvanced:       ui.NewSignal(false),
		tunnelTokenVisible:     ui.NewSignal(false),

		warpEnabled:         ui.NewSignal(cf.WarpEnabled),
		directWarpEnabled:   ui.NewSignal(cf.DirectWarpEnabled),
		account:             ui.NewSignalFunc(cf.Account.Clone(), warpAccountEqual),
		defaultMode:         ui.NewSignal(cf.DefaultMode),
		chainedMode:         ui.NewSignal(cf.ChainedMode),
		warpMasquePreferH2:  ui.NewSignal(cf.MasquePreferH2),
		cleanIP:             ui.NewSignal(cf.CleanIP),
		cleanPort:           ui.NewSignal(cf.CleanPort),
		warpProbeURL:        ui.NewSignal(cf.ProbeURL),
		tunnelEnabled:       ui.NewSignal(cf.Tunnel.Enabled),
		tunnelToken:         ui.NewSignal(cf.Tunnel.Token),
		tunnelProtocol:      ui.NewSignal(cf.Tunnel.Protocol),
		tunnelPostQuantum:   ui.NewSignal(cf.Tunnel.PostQuantum),
		tunnelHAConnections: ui.NewSignal(cf.Tunnel.HAConnections),

		scroll: ui.NewScrollState(),
	}
}

func (s *cloudflareUIState) exportConfig() warp.Config {
	return warp.Config{
		WarpEnabled:       s.warpEnabled.Peek(),
		DirectWarpEnabled: s.directWarpEnabled.Peek(),
		Account:           s.account.Peek().Clone(),
		DefaultMode:       s.defaultMode.Peek(),
		ChainedMode:       s.chainedMode.Peek(),
		MasquePreferH2:    s.warpMasquePreferH2.Peek(),
		CleanIP:           s.cleanIP.Peek(),
		CleanPort:         s.cleanPort.Peek(),
		ProbeURL:          s.warpProbeURL.Peek(),
		Tunnel: warp.TunnelConfig{
			Enabled:       s.tunnelEnabled.Peek(),
			Token:         s.tunnelToken.Peek(),
			Protocol:      s.tunnelProtocol.Peek(),
			PostQuantum:   s.tunnelPostQuantum.Peek(),
			HAConnections: s.tunnelHAConnections.Peek(),
		},
	}
}

func (s *cloudflareUIState) hydrate(cf warp.Config) {
	s.warpEnabled.Set(cf.WarpEnabled)
	s.directWarpEnabled.Set(cf.DirectWarpEnabled)
	s.account.Set(cf.Account.Clone())
	s.defaultMode.Set(cf.DefaultMode)
	s.chainedMode.Set(cf.ChainedMode)
	s.warpMasquePreferH2.Set(cf.MasquePreferH2)
	s.cleanIP.Set(cf.CleanIP)
	s.cleanPort.Set(cf.CleanPort)
	s.warpCleanEndpointInput.Set(formatWarpCleanEndpoint(cf))
	s.warpProbeURL.Set(cf.ProbeURL)
	s.tunnelEnabled.Set(cf.Tunnel.Enabled)
	s.tunnelToken.Set(cf.Tunnel.Token)
	s.tunnelProtocol.Set(cf.Tunnel.Protocol)
	s.tunnelPostQuantum.Set(cf.Tunnel.PostQuantum)
	s.tunnelHAConnections.Set(cf.Tunnel.HAConnections)
}

func (s *cloudflareUIState) bumpRev() {
	bumpRev(s.rev)
}

func (s *cloudflareUIState) setSubTab(sub int) {
	s.subTab.Set(sub)
}

func (s *cloudflareUIState) toggleLicenseForm() {
	s.warpShowLicenseForm.Set(!s.warpShowLicenseForm.Peek())
}

func (s *cloudflareUIState) toggleAdvanced() {
	s.warpShowAdvanced.Set(!s.warpShowAdvanced.Peek())
}

func (s *cloudflareUIState) toggleTunnelTokenVisible() {
	s.tunnelTokenVisible.Set(!s.tunnelTokenVisible.Peek())
}

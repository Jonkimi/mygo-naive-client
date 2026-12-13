package app

import (
	"net"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"

	"naive-client/internal/warp"
)

// cloudflareUIState owns all reactive UI signals and scroll state for the
// Cloudflare page (WARP egress and Tunnel ingress).
// Signals are the single source of truth for transient UI state, while persisted
// Cloudflare fields are synced from PersistedState via syncFromState().
type cloudflareUIState struct {
	subTab                 *ui.Signal[int]
	rev                    *ui.Signal[uint64]
	warpShowLicenseForm    *ui.Signal[bool]
	warpLicenseInput       *ui.Signal[string]
	warpCleanEndpointInput *ui.Signal[string]
	warpMasquePreferH2     *ui.Signal[bool]
	warpShowAdvanced       *ui.Signal[bool]
	warpProbeURL           *ui.Signal[string]
	tunnelEnabled          *ui.Signal[bool]
	tunnelToken            *ui.Signal[string]
	tunnelTokenVisible     *ui.Signal[bool]
	tunnelPostQuantum      *ui.Signal[bool]

	scroll *ui.ScrollState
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
		warpMasquePreferH2:     ui.NewSignal(cf.MasquePreferH2),
		warpShowAdvanced:       ui.NewSignal(false),
		warpProbeURL:           ui.NewSignal(cf.ProbeURL),
		tunnelEnabled:          ui.NewSignal(cf.Tunnel.Enabled),
		tunnelToken:            ui.NewSignal(cf.Tunnel.Token),
		tunnelTokenVisible:     ui.NewSignal(false),
		tunnelPostQuantum:      ui.NewSignal(cf.Tunnel.PostQuantum),

		scroll: ui.NewScrollState(),
	}
}

func (s *cloudflareUIState) syncFromState(cf warp.Config) {
	s.warpMasquePreferH2.Set(cf.MasquePreferH2)
	s.warpProbeURL.Set(cf.ProbeURL)
	s.tunnelEnabled.Set(cf.Tunnel.Enabled)
	s.tunnelToken.Set(cf.Tunnel.Token)
	s.tunnelPostQuantum.Set(cf.Tunnel.PostQuantum)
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

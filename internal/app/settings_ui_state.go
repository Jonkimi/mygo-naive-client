package app

import (
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"
)

// settingsUIState owns all reactive UI signals for the Settings page (General,
// Gateway & DoH, Core Engines, and Telemetry tabs).
// Signals are the single source of truth for transient popovers, toggles,
// subtab selection, and runtime-backed controls; persisted settings fields are
// synced from PersistedState via syncFromState().
type settingsUIState struct {
	subTab                  *ui.Signal[int]
	rev                     *ui.Signal[uint64]
	clientUpdateRev         *ui.Signal[uint64]
	openAtLogin             *ui.Signal[bool]
	clientAutoCheckUpdates  *ui.Signal[bool]
	clientAutoDownloadUpd   *ui.Signal[bool]
	gatewayEnabled          *ui.Signal[bool]
	gatewayPortInput        *ui.Signal[string]
	gatewayAllowLAN         *ui.Signal[bool]
	domesticDNS             *ui.Signal[string]
	remoteDNS               *ui.Signal[string]
	bootstrapDNS            *ui.Signal[string]
	dnsStrategy             *ui.Signal[string]
	directDNSStrategy       *ui.Signal[string]
	proxyDNSStrategy        *ui.Signal[string]
	dnsOptimisticCache      *ui.Signal[bool]
	dnsStrategyHelpOpen     *ui.Signal[bool]
	dnsOptimisticHelpOpen   *ui.Signal[bool]
	expandNaiveAdv          *ui.Signal[bool]
	expandXrayAdv           *ui.Signal[bool]
	customNaiveBinaryPath   *ui.Signal[string]
	autoCheckUpdate         *ui.Signal[bool]
	autoUpdateCore          *ui.Signal[bool]
	customXrayBinaryPath    *ui.Signal[string]
	autoCheckXray           *ui.Signal[bool]
	autoUpdateXray          *ui.Signal[bool]
	useRunningServiceForUpd *ui.Signal[bool]
	githubMirror            *ui.Signal[string]
	updateProxy             *ui.Signal[string]
	autoProbeOnStart        *ui.Signal[bool]
	autoProbePeriodic       *ui.Signal[bool]
	autoProbeIntervalInput  *ui.Signal[string]
	probeURL                *ui.Signal[string]
	downloadTestURL         *ui.Signal[string]
}

func newSettingsUIState(st PersistedState) *settingsUIState {
	portStr := ""
	if st.GatewayPort > 0 {
		portStr = strconv.Itoa(st.GatewayPort)
	}
	intervalStr := ""
	if st.AutoProbeInterval > 0 {
		intervalStr = strconv.Itoa(st.AutoProbeInterval)
	}
	return &settingsUIState{
		subTab:                  ui.NewSignal(0),
		rev:                     ui.NewSignal[uint64](0),
		clientUpdateRev:         ui.NewSignal[uint64](0),
		openAtLogin:             ui.NewSignal(false),
		clientAutoCheckUpdates:  ui.NewSignal(true),
		clientAutoDownloadUpd:   ui.NewSignal(false),
		gatewayEnabled:          ui.NewSignal(st.GatewayEnabled),
		gatewayPortInput:        ui.NewSignal(portStr),
		gatewayAllowLAN:         ui.NewSignal(st.GatewayAllowLAN),
		domesticDNS:             ui.NewSignal(st.DomesticDNS),
		remoteDNS:               ui.NewSignal(st.RemoteDNS),
		bootstrapDNS:            ui.NewSignal(st.BootstrapDNS),
		dnsStrategy:             ui.NewSignal(normalizeDNSStrategy(st.DNSStrategy, st.PreferIPv4)),
		directDNSStrategy:       ui.NewSignal(normalizeOptionalDNSStrategy(st.DirectDNSStrategy)),
		proxyDNSStrategy:        ui.NewSignal(normalizeOptionalDNSStrategy(st.ProxyDNSStrategy)),
		dnsOptimisticCache:      ui.NewSignal(st.DNSOptimisticCache),
		dnsStrategyHelpOpen:     ui.NewSignal(false),
		dnsOptimisticHelpOpen:   ui.NewSignal(false),
		expandNaiveAdv:          ui.NewSignal(false),
		expandXrayAdv:           ui.NewSignal(false),
		customNaiveBinaryPath:   ui.NewSignal(st.CustomNaiveBinaryPath),
		autoCheckUpdate:         ui.NewSignal(st.AutoCheckUpdate),
		autoUpdateCore:          ui.NewSignal(st.AutoUpdateCore),
		customXrayBinaryPath:    ui.NewSignal(st.CustomXrayBinaryPath),
		autoCheckXray:           ui.NewSignal(st.AutoCheckXray),
		autoUpdateXray:          ui.NewSignal(st.AutoUpdateXray),
		useRunningServiceForUpd: ui.NewSignal(st.UseRunningServiceForUpd),
		githubMirror:            ui.NewSignal(st.GitHubMirror),
		updateProxy:             ui.NewSignal(st.UpdateProxy),
		autoProbeOnStart:        ui.NewSignal(st.AutoProbeOnStart),
		autoProbePeriodic:       ui.NewSignal(st.AutoProbePeriodic),
		autoProbeIntervalInput:  ui.NewSignal(intervalStr),
		probeURL:                ui.NewSignal(st.ProbeURL),
		downloadTestURL:         ui.NewSignal(st.DownloadTestURL),
	}
}

func (s *settingsUIState) syncFromState(st PersistedState) {
	s.gatewayEnabled.Set(st.GatewayEnabled)
	if st.GatewayPort > 0 {
		if cur, err := strconv.Atoi(strings.TrimSpace(s.gatewayPortInput.Peek())); err != nil || cur != st.GatewayPort {
			s.gatewayPortInput.Set(strconv.Itoa(st.GatewayPort))
		}
	}
	s.gatewayAllowLAN.Set(st.GatewayAllowLAN)
	if st.DomesticDNS != "" {
		s.domesticDNS.Set(st.DomesticDNS)
	}
	if st.RemoteDNS != "" {
		s.remoteDNS.Set(st.RemoteDNS)
	}
	if st.BootstrapDNS != "" {
		s.bootstrapDNS.Set(st.BootstrapDNS)
	}
	s.dnsStrategy.Set(normalizeDNSStrategy(st.DNSStrategy, st.PreferIPv4))
	s.directDNSStrategy.Set(normalizeOptionalDNSStrategy(st.DirectDNSStrategy))
	s.proxyDNSStrategy.Set(normalizeOptionalDNSStrategy(st.ProxyDNSStrategy))
	s.dnsOptimisticCache.Set(st.DNSOptimisticCache)
	s.customNaiveBinaryPath.Set(st.CustomNaiveBinaryPath)
	s.autoCheckUpdate.Set(st.AutoCheckUpdate)
	s.autoUpdateCore.Set(st.AutoUpdateCore)
	s.customXrayBinaryPath.Set(st.CustomXrayBinaryPath)
	s.autoCheckXray.Set(st.AutoCheckXray)
	s.autoUpdateXray.Set(st.AutoUpdateXray)
	s.useRunningServiceForUpd.Set(st.UseRunningServiceForUpd)
	s.githubMirror.Set(st.GitHubMirror)
	s.updateProxy.Set(st.UpdateProxy)
	s.autoProbeOnStart.Set(st.AutoProbeOnStart)
	s.autoProbePeriodic.Set(st.AutoProbePeriodic)
	if st.AutoProbeInterval > 0 {
		if cur, err := strconv.Atoi(strings.TrimSpace(s.autoProbeIntervalInput.Peek())); err != nil || cur != st.AutoProbeInterval {
			s.autoProbeIntervalInput.Set(strconv.Itoa(st.AutoProbeInterval))
		}
	}
	s.probeURL.Set(st.ProbeURL)
	s.downloadTestURL.Set(st.DownloadTestURL)
}

func (s *settingsUIState) setSubTab(sub int) {
	if sub < 0 || sub > 3 {
		sub = 0
	}
	if sub != 1 {
		s.closeHelpPopovers()
	}
	s.subTab.Set(sub)
}

func (s *settingsUIState) closeHelpPopovers() {
	s.dnsStrategyHelpOpen.Set(false)
	s.dnsOptimisticHelpOpen.Set(false)
}

func (s *settingsUIState) toggleNaiveAdv() {
	s.expandNaiveAdv.Set(!s.expandNaiveAdv.Peek())
}

func (s *settingsUIState) toggleXrayAdv() {
	s.expandXrayAdv.Set(!s.expandXrayAdv.Peek())
}

func (s *settingsUIState) bumpRev() {
	bumpRev(s.rev)
}

func (s *settingsUIState) bumpClientUpdateRev() {
	bumpRev(s.clientUpdateRev)
}

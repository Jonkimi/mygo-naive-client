package app

import (
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"
)

// coreVersionMeta holds persisted remote/installed version tags and SHA256
// checksums for NaiveProxy, Xray-core, and geodata. All fields are strings,
// keeping the struct flat and ==-comparable inside *ui.Store[coreVersionMeta].
type coreVersionMeta struct {
	LastKnownRemoteTag        string
	InstalledNaiveTag         string
	InstalledNaiveSHA256      string
	LastKnownRemoteXrayTag    string
	InstalledXrayTag          string
	InstalledXraySHA256       string
	LastKnownRemoteGeodataTag string
	InstalledGeodataTag       string
}

func coreVersionMetaFromState(st PersistedState) coreVersionMeta {
	return coreVersionMeta{
		LastKnownRemoteTag:        st.LastKnownRemoteTag,
		InstalledNaiveTag:         st.InstalledNaiveTag,
		InstalledNaiveSHA256:      st.InstalledNaiveSHA256,
		LastKnownRemoteXrayTag:    st.LastKnownRemoteXrayTag,
		InstalledXrayTag:          st.InstalledXrayTag,
		InstalledXraySHA256:       st.InstalledXraySHA256,
		LastKnownRemoteGeodataTag: st.LastKnownRemoteGeodataTag,
		InstalledGeodataTag:       st.InstalledGeodataTag,
	}
}

// settingsUIState owns all reactive UI signals for the Settings page (General,
// Gateway & DoH, Core Engines, and Telemetry tabs).
// All persisted settings signals and stores in this struct are the canonical
// UI-thread SSOT and are hydrated on load/replace via hydrateFromState().
type settingsUIState struct {
	subTab                  *ui.Signal[int]
	rev                     *ui.Signal[uint64]
	clientUpdateRev         *ui.Signal[uint64]
	openAtLogin             *ui.Signal[bool]
	clientAutoCheckUpdates  *ui.Signal[bool]
	clientAutoDownloadUpd   *ui.Signal[bool]
	gatewayEnabled          *ui.Signal[bool]
	gatewayPort             *ui.Signal[int]
	gatewayPortInput        *ui.Signal[string]
	gatewayAllowLAN         *ui.Signal[bool]
	domesticDNS             *ui.Signal[string]
	remoteDNS               *ui.Signal[string]
	bootstrapDNS            *ui.Signal[string]
	dnsStrategy             *ui.Signal[string]
	directDNSStrategy       *ui.Signal[string]
	proxyDNSStrategy        *ui.Signal[string]
	dnsOptimisticCache      *ui.Signal[bool]
	systemProxyBypass       *ui.Store[[]string]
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
	autoProbeInterval       *ui.Signal[int]
	autoProbeIntervalInput  *ui.Signal[string]
	probeURL                *ui.Signal[string]
	downloadTestURL         *ui.Signal[string]
	coreVersions            *ui.Store[coreVersionMeta]
}

func newSettingsUIState(st PersistedState) *settingsUIState {
	portStr := ""
	if st.GatewayPort > 0 {
		portStr = strconv.Itoa(st.GatewayPort)
	}
	interval := st.AutoProbeInterval
	intervalStr := ""
	if interval > 0 {
		intervalStr = strconv.Itoa(interval)
	}
	domDNS := st.DomesticDNS
	if domDNS == "" {
		domDNS = st.BootstrapDoH
	}
	remDNS := st.RemoteDNS
	if remDNS == "" {
		remDNS = st.RemoteDoH
	}
	return &settingsUIState{
		subTab:                  ui.NewSignal(0),
		rev:                     ui.NewSignal[uint64](0),
		clientUpdateRev:         ui.NewSignal[uint64](0),
		openAtLogin:             ui.NewSignal(false),
		clientAutoCheckUpdates:  ui.NewSignal(true),
		clientAutoDownloadUpd:   ui.NewSignal(false),
		gatewayEnabled:          ui.NewSignal(st.GatewayEnabled),
		gatewayPort:             ui.NewSignal(st.GatewayPort),
		gatewayPortInput:        ui.NewSignal(portStr),
		gatewayAllowLAN:         ui.NewSignal(st.GatewayAllowLAN),
		domesticDNS:             ui.NewSignal(domDNS),
		remoteDNS:               ui.NewSignal(remDNS),
		bootstrapDNS:            ui.NewSignal(st.BootstrapDNS),
		dnsStrategy:             ui.NewSignal(normalizeDNSStrategy(st.DNSStrategy, st.PreferIPv4)),
		directDNSStrategy:       ui.NewSignal(normalizeOptionalDNSStrategy(st.DirectDNSStrategy)),
		proxyDNSStrategy:        ui.NewSignal(normalizeOptionalDNSStrategy(st.ProxyDNSStrategy)),
		dnsOptimisticCache:      ui.NewSignal(st.DNSOptimisticCache),
		systemProxyBypass:       ui.NewStore(append([]string(nil), st.SystemProxyBypass...)),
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
		autoProbeInterval:       ui.NewSignal(interval),
		autoProbeIntervalInput:  ui.NewSignal(intervalStr),
		probeURL:                ui.NewSignal(st.ProbeURL),
		downloadTestURL:         ui.NewSignal(st.DownloadTestURL),
		coreVersions:            ui.NewStore(coreVersionMetaFromState(st)),
	}
}

// hydrateFromState hydrates all settings signals and stores from a loaded or
// replaced PersistedState DTO.
func (s *settingsUIState) hydrateFromState(st PersistedState) {
	s.gatewayEnabled.Set(st.GatewayEnabled)
	s.gatewayPort.Set(st.GatewayPort)
	if st.GatewayPort > 0 {
		if cur, err := strconv.Atoi(strings.TrimSpace(s.gatewayPortInput.Peek())); err != nil || cur != st.GatewayPort {
			s.gatewayPortInput.Set(strconv.Itoa(st.GatewayPort))
		}
	} else {
		s.gatewayPortInput.Set("")
	}
	s.gatewayAllowLAN.Set(st.GatewayAllowLAN)
	domDNS := st.DomesticDNS
	if domDNS == "" {
		domDNS = st.BootstrapDoH
	}
	s.domesticDNS.Set(domDNS)
	remDNS := st.RemoteDNS
	if remDNS == "" {
		remDNS = st.RemoteDoH
	}
	s.remoteDNS.Set(remDNS)
	s.bootstrapDNS.Set(st.BootstrapDNS)
	s.dnsStrategy.Set(normalizeDNSStrategy(st.DNSStrategy, st.PreferIPv4))
	s.directDNSStrategy.Set(normalizeOptionalDNSStrategy(st.DirectDNSStrategy))
	s.proxyDNSStrategy.Set(normalizeOptionalDNSStrategy(st.ProxyDNSStrategy))
	s.dnsOptimisticCache.Set(st.DNSOptimisticCache)
	reconcileStringStore(s.systemProxyBypass, st.SystemProxyBypass)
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
	s.autoProbeInterval.Set(st.AutoProbeInterval)
	if st.AutoProbeInterval > 0 {
		if cur, err := strconv.Atoi(strings.TrimSpace(s.autoProbeIntervalInput.Peek())); err != nil || cur != st.AutoProbeInterval {
			s.autoProbeIntervalInput.Set(strconv.Itoa(st.AutoProbeInterval))
		}
	}
	s.probeURL.Set(st.ProbeURL)
	s.downloadTestURL.Set(st.DownloadTestURL)
	meta := coreVersionMetaFromState(st)
	s.coreVersions.Update(func(dst *coreVersionMeta) {
		*dst = meta
	})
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

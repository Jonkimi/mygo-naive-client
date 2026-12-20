package app

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"naive-client/internal/blocker"
	"naive-client/internal/config"
	"naive-client/internal/routing"
	"naive-client/internal/tailnet"
	"naive-client/internal/updater"
	"naive-client/internal/warp"
	"naive-client/locales"
)

const (
	appearanceSystem = "system"
	appearanceLight  = "light"
	appearanceDark   = "dark"

	appIconBoth    = "dock-and-menubar"
	appIconDock    = "dock"
	appIconMenubar = "menubar"

	defaultProbeURL     = "https://cp.cloudflare.com/generate_204"
	defaultWarpProbeURL = "http://connect.rom.miui.com/generate_204"
	defaultDownloadURL  = "https://speed.cloudflare.com/__down?bytes=10000000"

	nodeSortCustom  = "custom"
	nodeSortLatency = "latency"
	nodeSortName    = "name"
)

// PersistedState holds the client settings and configured NaiveProxy services.
type PersistedState struct {
	Services                  []config.Service    `json:"services"`
	Language                  string              `json:"language,omitempty"`
	Appearance                string              `json:"appearance,omitempty"`
	AppIcon                   string              `json:"appIcon,omitempty"`
	SidebarCollapsed          bool                `json:"sidebarCollapsed,omitempty"`
	DashboardTopologyView     string              `json:"dashboardTopologyView,omitempty"`
	DashboardMapProjection    string              `json:"dashboardMapProjection,omitempty"`
	GatewayEnabled            bool                `json:"gatewayEnabled"`
	GatewayPort               int                 `json:"gatewayPort,omitempty"`
	GatewayAllowLAN           bool                `json:"gatewayAllowLan,omitempty"`
	DomesticDNS               string              `json:"domesticDns,omitempty"`
	RemoteDNS                 string              `json:"remoteDns,omitempty"`
	BootstrapDNS              string              `json:"bootstrapDns,omitempty"`
	BootstrapDoH              string              `json:"bootstrapDoH,omitempty"` // Deprecated alias
	RemoteDoH                 string              `json:"remoteDoH,omitempty"`    // Deprecated alias
	PreferIPv4                bool                `json:"preferIpv4"`
	DNSStrategy               string              `json:"dnsStrategy,omitempty"`
	DirectDNSStrategy         string              `json:"directDnsStrategy,omitempty"`
	ProxyDNSStrategy          string              `json:"proxyDnsStrategy,omitempty"`
	DNSOptimisticCache        bool                `json:"dnsOptimisticCache"`
	TrafficMode               string              `json:"trafficMode,omitempty"`
	SystemProxyBypass         []string            `json:"systemProxyBypass,omitempty"`
	RoutingRules              []routing.Rule      `json:"routingRules,omitempty"`
	RoutingFinal              routing.RouteAction `json:"routingFinal,omitempty"`
	AutoCheckUpdate           bool                `json:"autoCheckUpdate"`
	AutoCheckXray             bool                `json:"autoCheckXray"`
	AutoUpdateCore            bool                `json:"autoUpdateCore"`
	AutoUpdateXray            bool                `json:"autoUpdateXray"`
	UseRunningServiceForUpd   bool                `json:"useRunningServiceForUpdate"`
	AutoProbeOnStart          bool                `json:"autoProbeOnStart"`
	AutoProbePeriodic         bool                `json:"autoProbePeriodic"`
	AutoProbeInterval         int                 `json:"autoProbeInterval"`
	GitHubMirror              string              `json:"githubMirror,omitempty"`
	UpdateProxy               string              `json:"updateProxy,omitempty"`
	ProbeURL                  string              `json:"probeUrl,omitempty"`
	DownloadTestURL           string              `json:"downloadTestUrl,omitempty"`
	CustomNaiveBinaryPath     string              `json:"customNaiveBinaryPath,omitempty"`
	LastKnownRemoteTag        string              `json:"lastKnownRemoteTag,omitempty"`
	InstalledNaiveTag         string              `json:"installedNaiveTag,omitempty"`
	InstalledNaiveSHA256      string              `json:"installedNaiveSha256,omitempty"`
	CustomXrayBinaryPath      string              `json:"customXrayBinaryPath,omitempty"`
	LastKnownRemoteXrayTag    string              `json:"lastKnownRemoteXrayTag,omitempty"`
	InstalledXrayTag          string              `json:"installedXrayTag,omitempty"`
	InstalledXraySHA256       string              `json:"installedXraySha256,omitempty"`
	LastKnownRemoteGeodataTag string              `json:"lastKnownRemoteGeodataTag,omitempty"`
	InstalledGeodataTag       string              `json:"installedGeodataTag,omitempty"`
	BlockerEnabled            bool                `json:"blockerEnabled"`
	BlockerBlockAds           bool                `json:"blockerBlockAds"`
	BlockerSubscriptions      []string            `json:"blockerSubscriptions,omitempty"`
	BlockerAllowlist          []string            `json:"blockerAllowlist,omitempty"`
	BlockerDenylist           []string            `json:"blockerDenylist,omitempty"`

	// Tailnet integration (ADR-0007)
	TailnetEnabled         bool     `json:"tailnetEnabled"`
	TailnetMode            string   `json:"tailnetMode,omitempty"` // "auto", "host", "embedded", "off"
	TailnetControlURL      string   `json:"tailnetControlUrl,omitempty"`
	TailnetAuthKey         string   `json:"tailnetAuthKey,omitempty"`
	TailnetHostname        string   `json:"tailnetHostname,omitempty"`
	TailnetAcceptRoutes    bool     `json:"tailnetAcceptRoutes"`
	TailnetExitNode        string   `json:"tailnetExitNode,omitempty"`
	TailnetExposeMixedPort bool     `json:"tailnetExposeMixedPort"`
	TailnetAdvertiseExit   bool     `json:"tailnetAdvertiseExit"`
	TailnetAdvertiseRoutes []string `json:"tailnetAdvertiseRoutes,omitempty"`

	// Cloudflare integration (WARP egress & Tunnel ingress)
	Cloudflare warp.Config `json:"cloudflare"`

	// Engine diagnostic log level ("debug", "info", "warn", "error")
	LogLevel string `json:"logLevel,omitempty"`

	// Node list display sort mode ("custom", "latency", "name")
	NodeSortMode string `json:"nodeSortMode,omitempty"`
}

func normalizeNodeSortMode(mode string) string {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case nodeSortLatency:
		return nodeSortLatency
	case nodeSortName:
		return nodeSortName
	default:
		return nodeSortCustom
	}
}

func normalizeLogLevel(lvl string) string {
	switch strings.ToLower(strings.TrimSpace(lvl)) {
	case "debug":
		return "debug"
	case "info":
		return "info"
	case "warn", "warning":
		return "warn"
	case "error":
		return "error"
	default:
		return "warn"
	}
}

func normalizeDNSStrategy(strategy string, preferIPv4 bool) string {
	switch strings.ToLower(strings.TrimSpace(strategy)) {
	case "ipv4_only", "prefer_ipv4", "as_is", "prefer_ipv6", "ipv6_only":
		return strings.ToLower(strings.TrimSpace(strategy))
	}
	if preferIPv4 {
		return "prefer_ipv4"
	}
	return "as_is"
}

func normalizeOptionalDNSStrategy(strategy string) string {
	switch strings.ToLower(strings.TrimSpace(strategy)) {
	case "ipv4_only", "prefer_ipv4", "as_is", "prefer_ipv6", "ipv6_only":
		return strings.ToLower(strings.TrimSpace(strategy))
	default:
		return ""
	}
}

func defaultPersistedState() PersistedState {
	return PersistedState{
		Services:                []config.Service{},
		Language:                locales.LangSystem,
		Appearance:              appearanceSystem,
		AppIcon:                 appIconBoth,
		GatewayEnabled:          true,
		GatewayPort:             10809,
		PreferIPv4:              true,
		DNSStrategy:             "prefer_ipv4",
		DNSOptimisticCache:      true,
		TrafficMode:             "port",
		RoutingRules:            routing.DefaultPresets(),
		RoutingFinal:            routing.RouteAction{Type: routing.ActionProxyPool},
		AutoCheckUpdate:         true,
		AutoCheckXray:           true,
		AutoUpdateCore:          true,
		AutoUpdateXray:          true,
		UseRunningServiceForUpd: true,
		AutoProbeOnStart:        true,
		AutoProbePeriodic:       true,
		AutoProbeInterval:       5,
		ProbeURL:                defaultProbeURL,
		DownloadTestURL:         defaultDownloadURL,
		BlockerEnabled:          true,
		BlockerBlockAds:         true,
		BlockerSubscriptions:    []string{},
		BlockerAllowlist:        []string{},
		BlockerDenylist:         []string{},
		TailnetEnabled:          false,
		TailnetMode:             "auto",
		TailnetAcceptRoutes:     true,
		TailnetExposeMixedPort:  false,
		TailnetAdvertiseExit:    false,
		TailnetAdvertiseRoutes:  []string{},
		Cloudflare: warp.Config{
			DefaultMode: warp.ModeMASQUE,
			ChainedMode: warp.ModeWireGuard,
			Tunnel: warp.TunnelConfig{
				HAConnections: 4,
				Protocol:      "auto",
			},
		},
		LogLevel:     "warn",
		NodeSortMode: nodeSortCustom,
	}
}

func (s *PersistedState) tailnetConfig() tailnet.Config {
	mode := tailnet.Mode(s.TailnetMode)
	if mode == "" {
		mode = tailnet.ModeAuto
	}
	return tailnet.Config{
		Enabled:           s.TailnetEnabled,
		Mode:              mode,
		ControlURL:        s.TailnetControlURL,
		AuthKey:           s.TailnetAuthKey,
		Hostname:          s.TailnetHostname,
		AcceptRoutes:      s.TailnetAcceptRoutes,
		ExitNode:          s.TailnetExitNode,
		ExposeMixedPort:   s.TailnetExposeMixedPort,
		AdvertiseExitNode: s.TailnetAdvertiseExit,
		AdvertiseRoutes:   s.TailnetAdvertiseRoutes,
	}
}

func (a *app) userDataDir() string {
	if a.dataDir != "" {
		return a.dataDir
	}
	dir, err := mygo.App.Path(mygo.PathUserData)
	if err != nil || dir == "" {
		dir = filepath.Join(os.TempDir(), "naive-client")
	}
	a.dataDir = dir
	return dir
}

func (a *app) stateFilePath() string {
	return filepath.Join(a.userDataDir(), "state.json")
}

func (a *app) trafficStatsFilePath() string {
	return filepath.Join(a.userDataDir(), "traffic_stats.json")
}

func (a *app) loadTrafficStats() {
	if a.traffic == nil {
		return
	}
	_ = a.traffic.Load(a.trafficStatsFilePath())
}

func (a *app) flushTrafficStats() {
	if a.traffic == nil {
		return
	}
	_, _ = a.traffic.SaveIfDirty(a.trafficStatsFilePath())
}

func (a *app) defaultBinaryPath() string {
	return filepath.Join(a.userDataDir(), "bin", updater.BinaryFilename(runtime.GOOS))
}

func (a *app) resolveBinaryPath() string {
	if p := strings.TrimSpace(a.customNaiveBinaryPath()); p != "" {
		return p
	}
	return a.defaultBinaryPath()
}

func (a *app) defaultXrayBinaryPath() string {
	return filepath.Join(a.userDataDir(), "bin", updater.XrayBinaryFilename(runtime.GOOS))
}

func (a *app) resolveXrayBinaryPath() string {
	if p := strings.TrimSpace(a.customXrayBinaryPath()); p != "" {
		return p
	}
	return a.defaultXrayBinaryPath()
}

const (
	secretTailnetAuthKey    = "tailnet-auth-key"
	secretWarpWGPrivKey     = "cloudflare-warp-wg-privkey"
	secretWarpMasquePrivKey = "cloudflare-warp-masque-privkey"
	secretCloudflareToken   = "cloudflare-tunnel-token"
)

func (a *app) tailnetKeyFile() string {
	return filepath.Join(a.userDataDir(), ".tailnet-key")
}

func (a *app) cloudflareSecretFile(name string) string {
	return filepath.Join(a.userDataDir(), "."+name)
}

func (a *app) readSecretString(key string) string {
	if val, ok, err := a.desktop().ReadSecret(key); ok {
		if err == nil && val != "" {
			return val
		}
		if errors.Is(err, mygo.ErrSecretNotFound) {
			return ""
		}
	}
	raw, err := os.ReadFile(a.cloudflareSecretFile(key))
	if err == nil {
		return strings.TrimSpace(string(raw))
	}
	return ""
}

func (a *app) writeSecretString(key, val string) {
	val = strings.TrimSpace(val)
	if val == "" {
		_ = a.desktop().DeleteSecret(key)
	} else if err := a.desktop().WriteSecret(key, val); err == nil {
		_ = os.Remove(a.cloudflareSecretFile(key))
		return
	}
	path := a.cloudflareSecretFile(key)
	if val == "" {
		_ = os.Remove(path)
		return
	}
	_ = os.MkdirAll(filepath.Dir(path), 0o700)
	_ = os.WriteFile(path, []byte(val), 0o600)
}

func (a *app) readCloudflareSecrets(cfg *warp.Config) {
	if wgKey := a.readSecretString(secretWarpWGPrivKey); wgKey != "" {
		cfg.Account.WGPrivateKey = wgKey
	}
	if mKey := a.readSecretString(secretWarpMasquePrivKey); mKey != "" {
		cfg.Account.MASQUEPrivateKey = mKey
	}
	if tok := a.readSecretString(secretCloudflareToken); tok != "" {
		cfg.Tunnel.Token = tok
	}
}

func (a *app) writeCloudflareSecrets(cfg *warp.Config) {
	a.writeSecretString(secretWarpWGPrivKey, cfg.Account.WGPrivateKey)
	a.writeSecretString(secretWarpMasquePrivKey, cfg.Account.MASQUEPrivateKey)
	a.writeSecretString(secretCloudflareToken, cfg.Tunnel.Token)
}

func (a *app) readTailnetAuthKey() string {
	if val, ok, err := a.desktop().ReadSecret(secretTailnetAuthKey); ok {
		if err == nil && val != "" {
			return val
		}
		if errors.Is(err, mygo.ErrSecretNotFound) {
			return ""
		}
	}
	raw, err := os.ReadFile(a.tailnetKeyFile())
	if err == nil {
		return strings.TrimSpace(string(raw))
	}
	return ""
}

func (a *app) writeTailnetAuthKey(key string) {
	key = strings.TrimSpace(key)
	if key == "" {
		_ = a.desktop().DeleteSecret(secretTailnetAuthKey)
	} else if err := a.desktop().WriteSecret(secretTailnetAuthKey, key); err == nil {
		_ = os.Remove(a.tailnetKeyFile())
		return
	}
	path := a.tailnetKeyFile()
	if key == "" {
		_ = os.Remove(path)
		return
	}
	_ = os.MkdirAll(filepath.Dir(path), 0o700)
	_ = os.WriteFile(path, []byte(key), 0o600)
}

func (a *app) loadState() {
	a.stateLoaded = true
	st := defaultPersistedState()
	raw, err := os.ReadFile(a.stateFilePath())
	var needsResave bool
	if err == nil && len(raw) > 0 {
		st.DNSStrategy = ""
		_ = json.Unmarshal(raw, &st)
	}
	if strings.TrimSpace(st.DomesticDNS) == "" && strings.TrimSpace(st.BootstrapDoH) != "" {
		st.DomesticDNS = st.BootstrapDoH
		st.BootstrapDoH = ""
		needsResave = true
	}
	if strings.TrimSpace(st.RemoteDNS) == "" && strings.TrimSpace(st.RemoteDoH) != "" {
		st.RemoteDNS = st.RemoteDoH
		st.RemoteDoH = ""
		needsResave = true
	}
	st.DNSStrategy = normalizeDNSStrategy(st.DNSStrategy, st.PreferIPv4)
	st.DirectDNSStrategy = normalizeOptionalDNSStrategy(st.DirectDNSStrategy)
	st.ProxyDNSStrategy = normalizeOptionalDNSStrategy(st.ProxyDNSStrategy)
	st.PreferIPv4 = st.DNSStrategy == "ipv4_only" || st.DNSStrategy == "prefer_ipv4"

	if st.InstalledGeodataTag == "" && a.localGeodataVersion != "" {
		st.InstalledGeodataTag = a.localGeodataVersion
		needsResave = true
	}
	if st.Cloudflare.DefaultMode == "" || st.Cloudflare.DefaultMode == warp.ModeAuto {
		st.Cloudflare.DefaultMode = warp.ModeMASQUE
	}
	if st.Cloudflare.ChainedMode == "" || st.Cloudflare.ChainedMode == warp.ModeAuto {
		st.Cloudflare.ChainedMode = warp.ModeWireGuard
	}

	if len(st.Services) == 0 {
		if bakRaw, err := os.ReadFile(a.stateFilePath() + ".bak"); err == nil && len(bakRaw) > 0 {
			var bakSt PersistedState
			if json.Unmarshal(bakRaw, &bakSt) == nil && len(bakSt.Services) > 0 {
				st.Services = bakSt.Services
				needsResave = true
			}
		}
		if len(st.Services) == 0 {
			if recovered := a.recoverServicesFromConfigs(); len(recovered) > 0 {
				st.Services = recovered
				needsResave = true
			}
		}
	}
	authKey := a.readTailnetAuthKey()
	if authKey != "" {
		st.TailnetAuthKey = authKey
	} else if st.TailnetAuthKey != "" {
		// Migration: persist plaintext key from older state.json into secure store
		a.writeTailnetAuthKey(st.TailnetAuthKey)
		needsResave = true
	}

	a.readCloudflareSecrets(&st.Cloudflare)
	if st.Cloudflare.Account.WGPrivateKey != "" || st.Cloudflare.Account.MASQUEPrivateKey != "" || st.Cloudflare.Tunnel.Token != "" {
		// Migration: persist plaintext secrets from state.json into secure store
		a.writeCloudflareSecrets(&st.Cloudflare)
		needsResave = true
	}
	if st.Appearance == "" {
		st.Appearance = appearanceSystem
	}
	if st.GatewayPort <= 0 {
		st.GatewayPort = 10809
	}
	if st.TrafficMode == "" {
		st.TrafficMode = "port"
	}
	st.LogLevel = normalizeLogLevel(st.LogLevel)
	st.NodeSortMode = normalizeNodeSortMode(st.NodeSortMode)
	if len(st.RoutingRules) == 0 {
		st.RoutingRules = routing.DefaultPresets()
	} else {
		var cleanedRules []routing.Rule
		hasLanDirect := false
		hasCnDirect := false
		lanHadWarp := false
		for i := range st.RoutingRules {
			r := st.RoutingRules[i]
			if r.ID == "preset-telegram" {
				r.ID = "preset-gfw"
				r.Name = "GFW 专线"
				r.Description = "加速受 GFW 阻断的境外网站与服务"
				r.GeoSite = []string{"gfw"}
				r.Action = routing.RouteAction{Type: routing.ActionProxyTag, Tag: "GFW", Tags: []string{"GFW"}}
			}
			if r.ID == "preset-cn-direct" {
				hasCnDirect = true
				r.Name = "大陆直连"
				r.Description = "中国大陆域名与 IP 直连（可编辑为 WARP 或指定节点）"
				if len(r.GeoSite) == 0 {
					r.GeoSite = []string{"cn"}
				}
				if len(r.GeoIP) == 0 {
					r.GeoIP = []string{"cn"}
				}
				if r.Action.Type == routing.ActionWarp {
					r.Action = routing.NewWarpTargetAction()
					needsResave = true
				}
			}
			if r.ID == "preset-lan-direct" {
				hasLanDirect = true
				if r.Action.Type == routing.ActionWarp || r.Action.TargetsNode(config.BuiltinWarpServiceID) {
					lanHadWarp = true
					needsResave = true
				}
				r.Name = "局域网直连"
				r.Description = "局域网、内网与本地主机域名直连，不走代理"
				r.GeoSite = nil
				r.GeoIP = []string{"private"}
				if len(r.IPCidr) == 0 {
					r.IPCidr = []string{
						"127.0.0.0/8",
						"10.0.0.0/8",
						"172.16.0.0/12",
						"192.168.0.0/16",
						"169.254.0.0/16",
						"::1/128",
						"fc00::/7",
						"fe80::/10",
					}
				}
				if len(r.DomainSuffix) == 0 {
					r.DomainSuffix = []string{
						"local",
						"localhost",
						"internal",
						"lan",
					}
				}
				if r.Action.Type != routing.ActionDirect {
					r.Action = routing.RouteAction{Type: routing.ActionDirect}
					needsResave = true
				}
			}
			switch r.ID {
			case "preset-block-ads":
				r.Name = "广告拦截"
				r.DomainSuffix = nil
				r.IPCidr = nil
			case "preset-ai-services":
				r.Name = "AI 服务"
				r.DomainSuffix = nil
				r.IPCidr = nil
			case "preset-streaming":
				r.Name = "流媒体服务"
				r.DomainSuffix = nil
				r.IPCidr = nil
			case "preset-gfw":
				r.DomainSuffix = nil
				r.IPCidr = nil
			}
			cleanedRules = append(cleanedRules, r)
		}
		if !hasLanDirect {
			for _, def := range routing.DefaultPresets() {
				if def.ID == "preset-lan-direct" {
					cleanedRules = append(cleanedRules, def)
					needsResave = true
					break
				}
			}
		}
		if !hasCnDirect {
			for _, def := range routing.DefaultPresets() {
				if def.ID == "preset-cn-direct" {
					if lanHadWarp || st.Cloudflare.DirectWarpEnabled {
						def.Action = routing.NewWarpTargetAction()
					}
					cleanedRules = append(cleanedRules, def)
					needsResave = true
					break
				}
			}
		} else if lanHadWarp || st.Cloudflare.DirectWarpEnabled {
			for i := range cleanedRules {
				if cleanedRules[i].ID == "preset-cn-direct" && cleanedRules[i].Action.Type == routing.ActionDirect {
					cleanedRules[i].Action = routing.NewWarpTargetAction()
					needsResave = true
					break
				}
			}
		}
		if st.Cloudflare.DirectWarpEnabled {
			st.Cloudflare.DirectWarpEnabled = false
			needsResave = true
		}
		st.RoutingRules = cleanedRules
		for _, r := range st.RoutingRules {
			if isCategoryAdsBlockRule(r) {
				st.BlockerBlockAds = r.Enabled
				break
			}
		}
	}
	if st.RoutingFinal.Type == "" {
		st.RoutingFinal = routing.RouteAction{Type: routing.ActionProxyPool}
	}
	if st.AppIcon == "" {
		st.AppIcon = appIconBoth
	}
	if strings.TrimSpace(st.ProbeURL) == "" {
		st.ProbeURL = defaultProbeURL
	}
	if strings.TrimSpace(st.DownloadTestURL) == "" {
		st.DownloadTestURL = defaultDownloadURL
	}
	if st.AutoProbeInterval <= 0 {
		st.AutoProbeInterval = 5
	}
	for i := range st.Services {
		if st.Services[i].EffectiveEngine() == config.EngineSingBox {
			st.Services[i].Listens = nil
		} else if len(st.Services[i].Listens) == 0 {
			st.Services[i].Listens = []string{"socks://127.0.0.1:1080"}
		}
		if st.Services[i].EnableWARP && st.Services[i].IsTCPOnlyProxy() && st.Services[i].WARPConfig != nil {
			if st.Services[i].WARPConfig.Transport != config.WarpTransportMasque {
				st.Services[i].WARPConfig.Transport = config.WarpTransportMasque
				needsResave = true
			}
			if st.Services[i].WARPConfig.MasquePreferH2 == nil || !*st.Services[i].WARPConfig.MasquePreferH2 {
				preferH2 := true
				st.Services[i].WARPConfig.MasquePreferH2 = &preferH2
				needsResave = true
			}
		}
	}
	normAllow, allowChanged := normalizeUserDomainList(st.BlockerAllowlist)
	if allowChanged {
		st.BlockerAllowlist = normAllow
		needsResave = true
	}
	normDeny, denyChanged := normalizeUserDomainList(st.BlockerDenylist)
	if denyChanged {
		st.BlockerDenylist = normDeny
		needsResave = true
	}
	a.hydrateStateToSignals(st)
	a.publishStateSnapshot()
	a.refreshUpdateNetConfig()
	a.refreshGatewaySnapshot()
	a.syncBuiltinWarpService()
	a.syncCompanionWarpServices()
	a.syncRouter()
	a.syncBlocker()
	a.bumpConfigViewRevs()
	a.syncRuntimeSignals()
	if a.mgr != nil {
		effProxy := st.ProxyDNSStrategy
		if effProxy == "" {
			effProxy = st.DNSStrategy
		}
		a.mgr.SetDNSStrategy(effProxy)
	}
	if a.tailnetMgr != nil {
		a.tailnetMgr.UpdateConfigAsync(st.tailnetConfig())
	}
	if needsResave {
		a.saveState()
	}
}

func normalizeUserDomainList(raw []string) ([]string, bool) {
	if len(raw) == 0 {
		return raw, false
	}
	seen := make(map[string]bool, len(raw))
	out := make([]string, 0, len(raw))
	changed := false
	for _, entry := range raw {
		norm := blocker.NormalizeUserDomain(entry)
		if norm == "" {
			changed = true
			continue
		}
		if norm != entry {
			changed = true
		}
		if seen[norm] {
			changed = true
			continue
		}
		seen[norm] = true
		out = append(out, norm)
	}
	return out, changed
}

func clonePersistedState(st PersistedState) PersistedState {
	snap := st
	snap.Cloudflare.Account = st.Cloudflare.Account.Clone()
	snap.Services = cloneServices(st.Services)
	snap.RoutingRules = cloneRoutingRules(st.RoutingRules)
	snap.RoutingFinal = cloneRouteAction(st.RoutingFinal)
	snap.SystemProxyBypass = append([]string(nil), st.SystemProxyBypass...)
	snap.BlockerAllowlist = append([]string(nil), st.BlockerAllowlist...)
	snap.BlockerDenylist = append([]string(nil), st.BlockerDenylist...)
	snap.BlockerSubscriptions = append([]string(nil), st.BlockerSubscriptions...)
	snap.TailnetAdvertiseRoutes = append([]string(nil), st.TailnetAdvertiseRoutes...)
	return snap
}

// exportPersistedStateLocked builds a deep-cloned PersistedState DTO solely
// from canonical domain Signals and Stores via .Peek(), falling back to
// defaultPersistedState() for any uninitialized domain on minimal &app{} tests.
func (a *app) exportPersistedStateLocked() PersistedState {
	snap := defaultPersistedState()

	// UI Preferences & Global Settings (8 fields)
	if a.sig.appearance != nil {
		snap.Appearance = a.sig.appearance.Peek()
	}
	if a.sig.appIcon != nil {
		snap.AppIcon = a.sig.appIcon.Peek()
	}
	if a.sig.language != nil {
		snap.Language = a.sig.language.Peek()
	}
	if a.sig.sidebarCollapsed != nil {
		snap.SidebarCollapsed = a.sig.sidebarCollapsed.Peek()
	}
	if a.sig.nodeSortMode != nil {
		snap.NodeSortMode = normalizeNodeSortMode(a.sig.nodeSortMode.Peek())
	}
	if a.dashboard != nil {
		if a.dashboard.topologyView != nil {
			snap.DashboardTopologyView = a.dashboard.topologyView.Peek()
		}
		if a.dashboard.mapProjection != nil {
			snap.DashboardMapProjection = a.dashboard.mapProjection.Peek()
		}
	}
	if a.logs != nil && a.logs.engineLevel != nil {
		snap.LogLevel = normalizeLogLevel(a.logs.engineLevel.Peek())
	}

	// Blocker / Insights (5 fields)
	if a.insights != nil {
		if a.insights.blockerEnabled != nil {
			snap.BlockerEnabled = a.insights.blockerEnabled.Peek()
		}
		if a.insights.blockerBlockAds != nil {
			snap.BlockerBlockAds = a.insights.blockerBlockAds.Peek()
		}
		if a.insights.blockerSubscriptions != nil {
			snap.BlockerSubscriptions = append([]string(nil), a.insights.blockerSubscriptions.Peek()...)
		}
		if a.insights.blockerAllowlist != nil {
			snap.BlockerAllowlist = append([]string(nil), a.insights.blockerAllowlist.Peek()...)
		}
		if a.insights.blockerDenylist != nil {
			snap.BlockerDenylist = append([]string(nil), a.insights.blockerDenylist.Peek()...)
		}
	}

	// Tailnet (10 fields)
	if a.tailnetUI != nil {
		if a.tailnetUI.enabled != nil {
			snap.TailnetEnabled = a.tailnetUI.enabled.Peek()
		}
		if a.tailnetUI.mode != nil {
			snap.TailnetMode = a.tailnetUI.mode.Peek()
		}
		if a.tailnetUI.controlURL != nil {
			snap.TailnetControlURL = a.tailnetUI.controlURL.Peek()
		}
		if a.tailnetUI.authKey != nil {
			snap.TailnetAuthKey = a.tailnetUI.authKey.Peek()
		}
		if a.tailnetUI.hostname != nil {
			snap.TailnetHostname = a.tailnetUI.hostname.Peek()
		}
		if a.tailnetUI.acceptRoutes != nil {
			snap.TailnetAcceptRoutes = a.tailnetUI.acceptRoutes.Peek()
		}
		if a.tailnetUI.exitNode != nil {
			snap.TailnetExitNode = a.tailnetUI.exitNode.Peek()
		}
		if a.tailnetUI.exposeMixed != nil {
			snap.TailnetExposeMixedPort = a.tailnetUI.exposeMixed.Peek()
		}
		if a.tailnetUI.advertiseExit != nil {
			snap.TailnetAdvertiseExit = a.tailnetUI.advertiseExit.Peek()
		}
		if a.tailnetUI.advertiseRoutes != nil {
			snap.TailnetAdvertiseRoutes = append([]string(nil), a.tailnetUI.advertiseRoutes.Peek()...)
		}
	}

	// Cloudflare / WARP / Tunnel (warp.Config, deep-cloned)
	if a.cloudflareUI != nil {
		snap.Cloudflare = a.cloudflareUI.exportConfig()
	}

	// Updates, Probing, Binary Paths & Version Metadata (22 fields)
	if a.settingsUI != nil {
		if a.settingsUI.autoCheckUpdate != nil {
			snap.AutoCheckUpdate = a.settingsUI.autoCheckUpdate.Peek()
		}
		if a.settingsUI.autoCheckXray != nil {
			snap.AutoCheckXray = a.settingsUI.autoCheckXray.Peek()
		}
		if a.settingsUI.autoUpdateCore != nil {
			snap.AutoUpdateCore = a.settingsUI.autoUpdateCore.Peek()
		}
		if a.settingsUI.autoUpdateXray != nil {
			snap.AutoUpdateXray = a.settingsUI.autoUpdateXray.Peek()
		}
		if a.settingsUI.useRunningServiceForUpd != nil {
			snap.UseRunningServiceForUpd = a.settingsUI.useRunningServiceForUpd.Peek()
		}
		if a.settingsUI.autoProbeOnStart != nil {
			snap.AutoProbeOnStart = a.settingsUI.autoProbeOnStart.Peek()
		}
		if a.settingsUI.autoProbePeriodic != nil {
			snap.AutoProbePeriodic = a.settingsUI.autoProbePeriodic.Peek()
		}
		if a.settingsUI.autoProbeInterval != nil {
			snap.AutoProbeInterval = a.settingsUI.autoProbeInterval.Peek()
		}
		if a.settingsUI.githubMirror != nil {
			snap.GitHubMirror = a.settingsUI.githubMirror.Peek()
		}
		if a.settingsUI.updateProxy != nil {
			snap.UpdateProxy = a.settingsUI.updateProxy.Peek()
		}
		if a.settingsUI.probeURL != nil {
			snap.ProbeURL = a.settingsUI.probeURL.Peek()
		}
		if a.settingsUI.downloadTestURL != nil {
			snap.DownloadTestURL = a.settingsUI.downloadTestURL.Peek()
		}
		if a.settingsUI.customNaiveBinaryPath != nil {
			snap.CustomNaiveBinaryPath = a.settingsUI.customNaiveBinaryPath.Peek()
		}
		if a.settingsUI.customXrayBinaryPath != nil {
			snap.CustomXrayBinaryPath = a.settingsUI.customXrayBinaryPath.Peek()
		}
		if a.settingsUI.coreVersions != nil {
			meta := a.settingsUI.coreVersions.Peek()
			snap.LastKnownRemoteTag = meta.LastKnownRemoteTag
			snap.InstalledNaiveTag = meta.InstalledNaiveTag
			snap.InstalledNaiveSHA256 = meta.InstalledNaiveSHA256
			snap.LastKnownRemoteXrayTag = meta.LastKnownRemoteXrayTag
			snap.InstalledXrayTag = meta.InstalledXrayTag
			snap.InstalledXraySHA256 = meta.InstalledXraySHA256
			snap.LastKnownRemoteGeodataTag = meta.LastKnownRemoteGeodataTag
			snap.InstalledGeodataTag = meta.InstalledGeodataTag
		}
	}

	// Nodes & Routing (3 fields)
	if a.sig.services != nil {
		snap.Services = cloneServices(a.sig.services.Peek())
	}
	if a.sig.routingRules != nil {
		snap.RoutingRules = cloneRoutingRules(a.sig.routingRules.Peek())
	}
	if a.sig.routingFinal != nil {
		snap.RoutingFinal = cloneRouteAction(a.sig.routingFinal.Peek())
	}

	// Gateway, DNS & Traffic Takeover (13 fields)
	if a.sig.trafficMode != nil {
		snap.TrafficMode = a.sig.trafficMode.Peek()
	}
	if a.settingsUI != nil {
		if a.settingsUI.gatewayEnabled != nil {
			snap.GatewayEnabled = a.settingsUI.gatewayEnabled.Peek()
		}
		if a.settingsUI.gatewayPort != nil {
			snap.GatewayPort = a.settingsUI.gatewayPort.Peek()
		}
		if a.settingsUI.gatewayAllowLAN != nil {
			snap.GatewayAllowLAN = a.settingsUI.gatewayAllowLAN.Peek()
		}
		if a.settingsUI.domesticDNS != nil {
			snap.DomesticDNS = a.settingsUI.domesticDNS.Peek()
			snap.BootstrapDoH = ""
		}
		if a.settingsUI.remoteDNS != nil {
			snap.RemoteDNS = a.settingsUI.remoteDNS.Peek()
			snap.RemoteDoH = ""
		}
		if a.settingsUI.bootstrapDNS != nil {
			snap.BootstrapDNS = a.settingsUI.bootstrapDNS.Peek()
		}
		if a.settingsUI.dnsStrategy != nil {
			snap.DNSStrategy = normalizeDNSStrategy(a.settingsUI.dnsStrategy.Peek(), snap.PreferIPv4)
			snap.PreferIPv4 = snap.DNSStrategy == "ipv4_only" || snap.DNSStrategy == "prefer_ipv4"
		}
		if a.settingsUI.directDNSStrategy != nil {
			snap.DirectDNSStrategy = normalizeOptionalDNSStrategy(a.settingsUI.directDNSStrategy.Peek())
		}
		if a.settingsUI.proxyDNSStrategy != nil {
			snap.ProxyDNSStrategy = normalizeOptionalDNSStrategy(a.settingsUI.proxyDNSStrategy.Peek())
		}
		if a.settingsUI.dnsOptimisticCache != nil {
			snap.DNSOptimisticCache = a.settingsUI.dnsOptimisticCache.Peek()
		}
		if a.settingsUI.systemProxyBypass != nil {
			snap.SystemProxyBypass = append([]string(nil), a.settingsUI.systemProxyBypass.Peek()...)
		}
	}

	return snap
}

// exportPersistedState constructs a deep-cloned, immutable PersistedState DTO
// on the UI thread. Both publishStateSnapshot and state persistence share this
// single export path so background snapshots and async disk serialization never
// share mutable slices with UI state.
func (a *app) exportPersistedState() PersistedState {
	a.gatewayMu.Lock()
	snap := a.exportPersistedStateLocked()
	a.gatewayMu.Unlock()
	return snap
}

// hydrateStateToSignals ensures all canonical domain signals and stores exist
// and hydrates them from a loaded or replaced PersistedState DTO. Safe on
// minimal &app{} instances in unit tests.
func (a *app) hydrateStateToSignals(st PersistedState) {
	a.ensureStateSignals(st)
	a.gatewayMu.Lock()
	a.gwRuntime.TrafficModeOverride = ""
	a.gatewayMu.Unlock()
	if a.sig.appearance != nil {
		a.sig.appearance.Set(st.Appearance)
	}
	if a.sig.appIcon != nil {
		icon := st.AppIcon
		if icon == "" {
			icon = appIconBoth
		}
		a.sig.appIcon.Set(icon)
	}
	if a.sig.language != nil {
		a.sig.language.Set(st.Language)
	}
	if a.sig.sidebarCollapsed != nil {
		a.sig.sidebarCollapsed.Set(st.SidebarCollapsed)
	}
	if a.sig.trafficMode != nil {
		a.sig.trafficMode.Set(st.TrafficMode)
	}
	if a.sig.nodeSortMode != nil {
		a.sig.nodeSortMode.Set(normalizeNodeSortMode(st.NodeSortMode))
	}
	if a.sig.routingRules != nil {
		a.sig.routingRules.Update(func(dst *[]routing.Rule) {
			ui.Reconcile(dst, cloneRoutingRules(st.RoutingRules), func(r routing.Rule) string { return r.ID })
		})
	}
	if a.sig.routingFinal != nil {
		a.sig.routingFinal.Set(cloneRouteAction(st.RoutingFinal))
	}
	if a.sig.services != nil {
		a.sig.services.Update(func(dst *[]config.Service) {
			ui.Reconcile(dst, cloneServices(st.Services), func(s config.Service) string { return s.ID })
		})
	}
	if a.logs != nil {
		a.logs.engineLevel.Set(normalizeLogLevel(st.LogLevel))
	}
	if a.dashboard != nil {
		a.dashboard.topologyView.Set(st.DashboardTopologyView)
		a.dashboard.mapProjection.Set(string(normalizeMapProjection(st.DashboardMapProjection)))
	}
	if a.insights != nil {
		a.insights.syncBlockerFromState(st)
	}
	if a.settingsUI != nil {
		a.settingsUI.hydrateFromState(st)
	}
	if a.tailnetUI != nil {
		a.tailnetUI.syncFromState(st)
	}
	if a.cloudflareUI != nil {
		a.cloudflareUI.hydrate(st.Cloudflare)
	}
}

// publishStateSnapshot publishes a deep-cloned, read-only PersistedState snapshot
// for lock-free reads from background goroutines. Call on the UI thread (or before
// starting background goroutines) after mutating persisted UI state.
func (a *app) publishStateSnapshot() {
	snap := a.exportPersistedState()
	a.stateSnap.Store(&snap)
}

// snapshotState returns the latest immutable PersistedState snapshot safe for
// lock-free reading from any goroutine. Callers must treat the returned value as
// read-only.
func (a *app) snapshotState() *PersistedState {
	if p := a.stateSnap.Load(); p != nil {
		return p
	}
	snap := a.exportPersistedState()
	return &snap
}

// snapshotStateLocked returns the latest immutable PersistedState snapshot when
// the caller already holds a.gatewayMu.
func (a *app) snapshotStateLocked() *PersistedState {
	if p := a.stateSnap.Load(); p != nil {
		return p
	}
	snap := a.exportPersistedStateLocked()
	return &snap
}

func (a *app) snapshotPersistedStateLocked() (PersistedState, uint64) {
	a.stateRev++
	snap := a.exportPersistedStateLocked()
	snapCopy := clonePersistedState(snap)
	a.stateSnap.Store(&snapCopy)
	return snap, a.stateRev
}

func (a *app) persistExportedState() {
	if !a.stateLoaded {
		a.publishStateSnapshot()
		return
	}
	a.gatewayMu.Lock()
	snap, rev := a.snapshotPersistedStateLocked()
	a.gatewayMu.Unlock()
	a.persistStateFiles(snap, rev)
}

func (a *app) persistStateFiles(st PersistedState, rev uint64) {
	if !a.stateLoaded {
		return
	}
	a.persistMu.Lock()
	defer a.persistMu.Unlock()
	if rev != 0 && rev < a.persistedRev {
		return
	}

	a.writeTailnetAuthKey(st.TailnetAuthKey)
	a.writeCloudflareSecrets(&st.Cloudflare)

	toPersist := st
	toPersist.TailnetAuthKey = "" // never store plaintext auth key in state.json
	toPersist.Cloudflare.Account.WGPrivateKey = ""
	toPersist.Cloudflare.Account.MASQUEPrivateKey = ""
	toPersist.Cloudflare.Tunnel.Token = ""

	if len(toPersist.Services) == 0 {
		if rawExisting, err := os.ReadFile(a.stateFilePath()); err == nil && len(rawExisting) > 0 {
			var prev PersistedState
			if json.Unmarshal(rawExisting, &prev) == nil && len(prev.Services) > 0 {
				_ = os.WriteFile(a.stateFilePath()+".bak", rawExisting, 0o600)
			}
		}
	}

	dir := a.userDataDir()
	_ = os.MkdirAll(dir, 0o755)
	raw, err := json.MarshalIndent(toPersist, "", "  ")
	if err != nil {
		return
	}
	tmp := a.stateFilePath() + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err == nil {
		if _ = os.Rename(tmp, a.stateFilePath()); rev > a.persistedRev {
			a.persistedRev = rev
		}
	}
}

// commitUIPref publishes the immutable state snapshot and persists state.json
// for pure UI preference changes (appearance, app icon, language, sidebar,
// dashboard topology/projection, node sort mode, log level) without triggering
// router, WARP, blocker, gateway, tailnet, or updater side effects.
func (a *app) commitUIPref() {
	a.persistExportedState()
}

// commitRouting synchronizes the built-in WARP service, routing engine/geodata,
// gateway snapshot & restart check, and routing/service signals, then publishes
// the immutable state snapshot and persists state.json.
func (a *app) commitRouting() {
	if !a.stateLoaded {
		a.publishStateSnapshot()
		a.bumpConfigViewRevs()
		return
	}
	a.publishStateSnapshot()
	a.syncBuiltinWarpService()
	a.syncRouter()
	a.bumpConfigViewRevs()
	a.persistExportedState()
}

// commitGateway refreshes the gateway snapshot & schedules gateway sync if the
// running gateway configuration signature changed, bumps gateway/settings UI
// signals, publishes the immutable state snapshot, and persists state.json.
func (a *app) commitGateway() {
	if !a.stateLoaded {
		a.refreshGatewaySnapshot()
		bumpRev(a.sig.gatewayStatusRev)
		if a.settingsUI != nil {
			a.settingsUI.bumpRev()
		}
		return
	}
	a.publishStateSnapshot()
	a.syncRouter()
	bumpRev(a.sig.gatewayStatusRev)
	if a.settingsUI != nil {
		a.settingsUI.bumpRev()
	}
	a.persistExportedState()
}

// commitBlocker synchronizes the router/geodata ad-block rules and blocker
// engine, updates Insights UI signals, publishes the immutable state
// snapshot, and persists state.json.
func (a *app) commitBlocker() {
	if !a.stateLoaded {
		a.publishStateSnapshot()
		if a.insights != nil {
			a.insights.bumpRev()
		}
		return
	}
	a.publishStateSnapshot()
	a.syncRouter()
	a.syncBlocker()
	if a.insights != nil {
		a.insights.bumpRev()
	}
	a.persistExportedState()
}

// commitTailnet refreshes the gateway snapshot/router, pushes the updated
// Tailnet config asynchronously to tailnetMgr, bumps Tailnet/gateway UI
// signals, publishes the immutable state snapshot, and persists state.json.
func (a *app) commitTailnet() {
	if !a.stateLoaded {
		a.publishStateSnapshot()
		bumpRev(a.sig.tailnetRev)
		return
	}
	a.publishStateSnapshot()
	a.syncRouter()
	bumpRev(a.sig.tailnetRev)
	bumpRev(a.sig.gatewayStatusRev)
	if a.tailnetMgr != nil {
		snap := a.exportPersistedState()
		a.tailnetMgr.UpdateConfigAsync(snap.tailnetConfig())
	}
	a.persistExportedState()
}

// commitCloudflare synchronizes the built-in WARP service configuration and
// gateway snapshot/router, reconciles service & Cloudflare UI signals,
// publishes the immutable state snapshot, and persists state.json.
func (a *app) commitCloudflare() {
	if !a.stateLoaded {
		a.publishStateSnapshot()
		if a.cloudflareUI != nil {
			a.cloudflareUI.bumpRev()
		}
		return
	}
	a.publishStateSnapshot()
	a.syncBuiltinWarpService()
	a.syncRouter()
	bumpRev(a.sig.gatewayStatusRev)
	if a.cloudflareUI != nil {
		a.cloudflareUI.bumpRev()
	}
	a.persistExportedState()
}

// commitUpdateSettings refreshes update transport settings (triggering pending
// update check retries when proxy/mirror changed), bumps Settings & core
// version signals, publishes the immutable state snapshot, and persists state.json.
func (a *app) commitUpdateSettings() {
	if !a.stateLoaded {
		a.publishStateSnapshot()
		if a.settingsUI != nil {
			a.settingsUI.bumpRev()
		}
		return
	}
	a.publishStateSnapshot()
	if a.refreshUpdateNetConfig() {
		a.schedulePendingUpdateRetry()
	}
	if a.settingsUI != nil {
		a.settingsUI.bumpRev()
	}
	bumpRev(a.sig.coreVersionsRev)
	a.persistExportedState()
}

func (a *app) saveState() {
	if !a.stateLoaded {
		a.publishStateSnapshot()
		a.bumpConfigViewRevs()
		return
	}
	a.publishStateSnapshot()
	a.syncBuiltinWarpService()
	a.syncRouter()
	a.bumpConfigViewRevs()
	if a.refreshUpdateNetConfig() {
		a.schedulePendingUpdateRetry()
	}
	if a.tailnetMgr != nil {
		snap := a.exportPersistedState()
		a.tailnetMgr.UpdateConfigAsync(snap.tailnetConfig())
	}
	a.persistExportedState()
}

func (a *app) recoverServicesFromConfigs() []config.Service {
	cfgDir := filepath.Join(a.userDataDir(), "configs")
	entries, err := os.ReadDir(cfgDir)
	if err != nil {
		return nil
	}

	prodServices := make(map[string]string)
	prodStatePath := filepath.Join(filepath.Dir(a.userDataDir()), "Naive Client", "state.json")
	if prodRaw, err := os.ReadFile(prodStatePath); err == nil {
		var prodSt PersistedState
		if json.Unmarshal(prodRaw, &prodSt) == nil {
			for _, s := range prodSt.Services {
				for _, p := range s.Proxies {
					prodServices[p] = s.Name
				}
			}
		}
	}

	var recovered []config.Service
	for _, e := range entries {
		if e.IsDir() || !strings.HasPrefix(e.Name(), "service-") || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		if strings.HasSuffix(e.Name(), "-xray.json") {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(cfgDir, e.Name()))
		if err != nil || len(raw) == 0 {
			continue
		}

		id := strings.TrimSuffix(strings.TrimPrefix(e.Name(), "service-"), ".json")
		var naiveCfg struct {
			Listen string `json:"listen"`
			Proxy  string `json:"proxy"`
			Log    string `json:"log"`
		}
		if err := json.Unmarshal(raw, &naiveCfg); err != nil || naiveCfg.Proxy == "" {
			continue
		}

		name := prodServices[naiveCfg.Proxy]
		if name == "" {
			name = "Node " + id
		}

		recovered = append(recovered, config.Service{
			ID:        id,
			Name:      name,
			AutoStart: true,
			Listens:   []string{naiveCfg.Listen},
			Proxies:   []string{naiveCfg.Proxy},
			EnableLog: true,
		})
	}

	sort.Slice(recovered, func(i, j int) bool {
		return recovered[i].ID < recovered[j].ID
	})
	return recovered
}

func (a *app) nextAvailableListenPort() int {
	used := make(map[int]bool)
	for _, svc := range a.servicesSnapshot() {
		for _, l := range svc.Listens {
			if p, err := config.ParseListenURI(l); err == nil && p.Port > 0 {
				used[p.Port] = true
			}
		}
	}
	for port := 1080; port < 20000; port++ {
		if !used[port] {
			return port
		}
	}
	return 1080
}

var serviceIDSeq atomic.Uint64

func (a *app) generateServiceID() string {
	return fmt.Sprintf("svc-%d-%d", time.Now().UnixNano(), serviceIDSeq.Add(1))
}

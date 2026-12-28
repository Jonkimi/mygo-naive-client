package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"
)

// NodeKind identifies whether the service is a locally managed NaiveProxy subprocess
// or an external SOCKS5 / HTTP proxy endpoint.
type NodeKind string

const (
	KindManagedNaive  NodeKind = "naive"
	KindExternalProxy NodeKind = "external"
)

// Protocol represents the proxy protocol of the service.
type Protocol string

const (
	ProtoNaive       Protocol = "naive"
	ProtoVLESS       Protocol = "vless"
	ProtoVMess       Protocol = "vmess"
	ProtoTrojan      Protocol = "trojan"
	ProtoShadowsocks Protocol = "shadowsocks"
	ProtoHysteria2   Protocol = "hysteria2"
	ProtoTUIC        Protocol = "tuic"
	ProtoSOCKS5      Protocol = "socks5"
	ProtoHTTP        Protocol = "http"
	ProtoWARP        Protocol = "warp"
)

// BuiltinWarpServiceID is the reserved service ID for the automatically managed Cloudflare WARP direct node.
const BuiltinWarpServiceID = "builtin-warp"

// WarpCompanionSuffix is appended to a parent proxy node's ID to form its managed companion WARP node ID.
const WarpCompanionSuffix = "::warp"

// WarpTransport defines the underlying protocol for Cloudflare WARP.
type WarpTransport string

const (
	WarpTransportAuto      WarpTransport = "auto"      // MASQUE H3 -> H2 -> WireGuard
	WarpTransportMasque    WarpTransport = "masque"    // MASQUE (H3 + H2 fallback)
	WarpTransportWireGuard WarpTransport = "wireguard" // Native WireGuard UDP
)

// WarpNodeConfig holds optional per-node overrides for Cloudflare WARP egress.
type WarpNodeConfig struct {
	Transport      WarpTransport `json:"transport,omitempty"`      // "auto", "masque", "wireguard"
	MasquePreferH2 *bool         `json:"masquePreferH2,omitempty"` // nil inherits global Cloudflare setting; true tries HTTP/2 before HTTP/3
	Endpoint       string        `json:"endpoint,omitempty"`       // clean IP:port (e.g. "162.159.192.1:2408" or "162.159.198.2:443")
	PrivateKey     string        `json:"privateKey,omitempty"`     // custom private key override; empty uses global account
	AddressIPv4    string        `json:"addressIpv4,omitempty"`    // e.g. "172.16.0.2/32"
	AddressIPv6    string        `json:"addressIpv6,omitempty"`    // e.g. "2606:4700:110:.../128"
	Reserved       []uint8       `json:"reserved,omitempty"`       // WireGuard 3-byte client_id
	PeerPubKey     string        `json:"peerPubKey,omitempty"`
	MTU            int           `json:"mtu,omitempty"` // default 1280
}

// ExecutionEngine specifies which underlying engine handles the outbound node.
type ExecutionEngine string

const (
	EngineSingBox ExecutionEngine = "singbox"
	EngineSidecar ExecutionEngine = "sidecar"
)

// Service describes a local NaiveProxy instance or external proxy endpoint managed by the client.
// For KindManagedNaive, its fields map directly to klzgrad/naiveproxy's USAGE.txt options.
type Service struct {
	ID        string          `json:"id"`
	Name      string          `json:"name"`
	Pinned    bool            `json:"pinned,omitempty"`
	// AutoStart persists whether the node is enabled (remembered across restarts).
	AutoStart bool            `json:"autoStart,omitempty"`
	Kind      NodeKind        `json:"kind,omitempty"`
	Protocol  Protocol        `json:"protocol,omitempty"`
	Engine    ExecutionEngine `json:"engine,omitempty"`
	Tags      []string        `json:"tags,omitempty"`

	// ExternalURI is used when Kind == KindExternalProxy (e.g. "socks5://1.2.3.4:1080", "http://host:8080").
	ExternalURI string `json:"externalUri,omitempty"`

	// Multi-protocol parameters (VLESS, VMess, Trojan, Shadowsocks, Hysteria2, TUIC)
	Server               string   `json:"server,omitempty"`
	ServerPort           int      `json:"serverPort,omitempty"`
	UUID                 string   `json:"uuid,omitempty"`
	Password             string   `json:"password,omitempty"`
	Security             string   `json:"security,omitempty"` // "tls", "reality", "none"
	SNI                  string   `json:"sni,omitempty"`
	ALPN                 []string `json:"alpn,omitempty"`
	Fingerprint          string   `json:"fingerprint,omitempty"` // "chrome", "firefox", etc.
	PublicKey            string   `json:"publicKey,omitempty"`   // REALITY pbk
	ShortID              string   `json:"shortId,omitempty"`     // REALITY sid
	SpiderX              string   `json:"spiderX,omitempty"`     // REALITY spx
	Flow                 string   `json:"flow,omitempty"`        // "xtls-rprx-vision"
	Network              string   `json:"network,omitempty"`     // "tcp", "ws", "grpc", "xhttp", "http"
	Path                 string   `json:"path,omitempty"`        // ws/xhttp path
	Host                 string   `json:"host,omitempty"`        // ws host header
	ServiceName          string   `json:"serviceName,omitempty"` // grpc service name
	Method               string   `json:"method,omitempty"`      // Shadowsocks cipher method
	Plugin               string   `json:"plugin,omitempty"`      // Shadowsocks plugin
	PluginOpts           string   `json:"pluginOpts,omitempty"`
	CongestionController string   `json:"congestionController,omitempty"` // "bbr"
	UpMbps               int      `json:"upMbps,omitempty"`
	DownMbps             int      `json:"downMbps,omitempty"`
	UDPRelayMode         string   `json:"udpRelayMode,omitempty"`
	ZeroRTTHandshake     bool     `json:"zeroRttHandshake,omitempty"`

	// Listen URIs: <LISTEN-PROTO>"://"[<USER>":"<PASS>"@"][<ADDR>][":"<PORT>]
	// LISTEN-PROTO = "socks" | "http" | "redir"
	// At least one listen entry is used; when multiple are specified, they emit
	// a JSON array in config.json.
	Listens []string `json:"listens,omitempty"`

	// Proxy chains or URIs: <PROXY-PROTO>"://"[<USER>":"<PASS>"@"]<HOSTNAME>[":"<PORT>]
	// PROXY-PROTO = "http" | "https" | "quic" | "socks"
	// When multiple are specified, they must match the number of Listens.
	Proxies []string `json:"proxies,omitempty"`

	// Advanced options from USAGE.txt
	InsecureConcurrency int    `json:"insecureConcurrency,omitempty"` // --insecure-concurrency=<N> (1..4 recommended)
	TunnelTimeout       int    `json:"tunnelTimeout,omitempty"`       // --tunnel-timeout=<SECONDS>
	IdleTimeout         int    `json:"idleTimeout,omitempty"`         // --idle-timeout=<SECONDS>
	ExtraHeaders        string `json:"extraHeaders,omitempty"`        // --extra-headers=... (CRLF separated)
	HostResolverRules   string `json:"hostResolverRules,omitempty"`   // --host-resolver-rules="MAP proxy.example.com 1.2.3.4"
	ResolverRange       string `json:"resolverRange,omitempty"`       // --resolver-range=CIDR
	EnableLog           bool   `json:"enableLog,omitempty"`           // --log (empty path prints to console for live log capture)
	LogFile             string `json:"logFile,omitempty"`             // --log=<path> (optional file path)
	LogNetLog           string `json:"logNetLog,omitempty"`           // --log-net-log=<path>
	SSLKeyLogFile       string `json:"sslKeyLogFile,omitempty"`       // --ssl-key-log-file=<path>
	NoPostQuantum       bool   `json:"noPostQuantum,omitempty"`       // --no-post-quantum

	// ExtraJSON holds optional raw JSON key-values merged into the generated config.json.
	ExtraJSON string `json:"extraJson,omitempty"`

	// Cloudflare WARP egress chaining or standalone node settings
	EnableWARP      bool            `json:"enableWarp,omitempty"`
	SplitWarpNode   bool            `json:"splitWarpNode,omitempty"`
	DetourServiceID string          `json:"detourServiceId,omitempty"`
	WARPConfig      *WarpNodeConfig `json:"warpConfig,omitempty"`

	// IPv6Mode controls per-node IPv6 egress scheduling ("", "supported", "unsupported").
	IPv6Mode string `json:"ipv6Mode,omitempty"`
	// UDPMode controls per-node UDP/QUIC forwarding scheduling ("", "supported", "unsupported").
	UDPMode string `json:"udpMode,omitempty"`
}

const (
	IPv6ModeAuto        = ""
	IPv6ModeSupported   = "supported"
	IPv6ModeUnsupported = "unsupported"

	UDPModeAuto        = ""
	UDPModeSupported   = "supported"
	UDPModeUnsupported = "unsupported"
)

// NormalizeIPv6Mode normalizes persisted or user-supplied node IPv6 mode strings.
func NormalizeIPv6Mode(mode string) string {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "supported", "on", "true":
		return IPv6ModeSupported
	case "unsupported", "off", "false", "ipv4_only":
		return IPv6ModeUnsupported
	default:
		return IPv6ModeAuto
	}
}

// EffectiveIPv6Mode returns the normalized per-node IPv6 egress mode.
func (s Service) EffectiveIPv6Mode() string {
	return NormalizeIPv6Mode(s.IPv6Mode)
}

// NormalizeUDPMode normalizes persisted or user-supplied node UDP forwarding mode strings.
func NormalizeUDPMode(mode string) string {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "supported", "on", "true":
		return UDPModeSupported
	case "unsupported", "off", "false", "tcp_only":
		return UDPModeUnsupported
	default:
		return UDPModeAuto
	}
}

// EffectiveUDPMode returns the normalized per-node UDP forwarding mode.
func (s Service) EffectiveUDPMode() string {
	return NormalizeUDPMode(s.UDPMode)
}

// IsBuiltinWarp returns true if this service is the client's built-in direct Cloudflare WARP node.
func (s Service) IsBuiltinWarp() bool {
	return s.ID == BuiltinWarpServiceID
}

// WarpCompanionID returns the deterministic managed companion WARP node ID for parentID.
func WarpCompanionID(parentID string) string {
	parentID = strings.TrimSpace(parentID)
	if parentID == "" {
		return ""
	}
	return parentID + WarpCompanionSuffix
}

// IsCompanionWarp returns true if this service is a managed WARP companion node chained over DetourServiceID.
func (s Service) IsCompanionWarp() bool {
	return strings.TrimSpace(s.DetourServiceID) != "" && s.EffectiveProtocol() == ProtoWARP
}

// IsManagedWarp returns true for automatically managed WARP nodes (builtin direct or parent-chained companion).
func (s Service) IsManagedWarp() bool {
	return s.IsBuiltinWarp() || s.IsCompanionWarp()
}

// HasInlineWARP reports whether s chains WARP egress inline inside the same node outbound
// (EnableWARP=true with SplitWarpNode=false on a non-WARP proxy node).
func (s Service) HasInlineWARP() bool {
	return s.EnableWARP && !s.SplitWarpNode && s.EffectiveProtocol() != ProtoWARP && !s.IsBuiltinWarp() && !s.IsCompanionWarp()
}

// HasSplitCompanionWARP reports whether s keeps its own outbound direct while spawning
// a managed companion WARP node (<id>::warp).
func (s Service) HasSplitCompanionWARP() bool {
	return s.EnableWARP && s.SplitWarpNode && s.EffectiveProtocol() != ProtoWARP && !s.IsBuiltinWarp() && !s.IsCompanionWarp()
}

// CloneWarpNodeConfig returns a deep copy of wc (including Reserved and MasquePreferH2 pointers).
func CloneWarpNodeConfig(wc *WarpNodeConfig) *WarpNodeConfig {
	if wc == nil {
		return nil
	}
	cp := *wc
	if len(wc.Reserved) > 0 {
		cp.Reserved = append([]uint8(nil), wc.Reserved...)
	}
	if wc.MasquePreferH2 != nil {
		b := *wc.MasquePreferH2
		cp.MasquePreferH2 = &b
	}
	return &cp
}

func normalizeTCPOnlyWarpConfig(wc *WarpNodeConfig) *WarpNodeConfig {
	if wc == nil {
		wc = &WarpNodeConfig{}
	}
	wc.Transport = WarpTransportMasque
	preferH2 := true
	wc.MasquePreferH2 = &preferH2
	return wc
}

// BuildCompanionWarpService constructs the managed chained WARP companion Service for a parent proxy node.
func BuildCompanionWarpService(parent Service, displayName string) Service {
	wc := CloneWarpNodeConfig(parent.WARPConfig)
	if parent.IsTCPOnlyProxy() {
		wc = normalizeTCPOnlyWarpConfig(wc)
	}
	if strings.TrimSpace(displayName) == "" {
		displayName = strings.TrimSpace(parent.Name) + " · WARP"
	}
	return Service{
		ID:              WarpCompanionID(parent.ID),
		Name:            displayName,
		Protocol:        ProtoWARP,
		Engine:          EngineSingBox,
		DetourServiceID: parent.ID,
		AutoStart:       parent.AutoStart,
		WARPConfig:      wc,
	}
}

// ExpandCompanionWarpServices normalizes services so every non-WARP service with EnableWARP
// and SplitWarpNode enabled has a managed companion WARP node. Newly materialized companions are
// placed immediately after their parent, while already-positioned companions preserve their custom
// Name, Tags, AutoStart, Pinned, IPv6Mode, UDPMode, WARPConfig, and relative order, and companions
// whose parent disabled WARP or SplitWarpNode (or was deleted) are pruned.
func ExpandCompanionWarpServices(services []Service) []Service {
	parentByCompID := make(map[string]Service)
	for _, s := range services {
		if !s.HasSplitCompanionWARP() {
			continue
		}
		if compID := WarpCompanionID(s.ID); compID != "" {
			parentByCompID[compID] = s
		}
	}
	existingByID := make(map[string]bool, len(services))
	for _, s := range services {
		if s.IsCompanionWarp() {
			if _, want := parentByCompID[s.ID]; want {
				existingByID[s.ID] = true
			}
		}
	}

	out := make([]Service, 0, len(services)+len(parentByCompID))
	emitted := make(map[string]bool, len(parentByCompID))
	for _, s := range services {
		if s.IsCompanionWarp() {
			if parent, ok := parentByCompID[s.ID]; ok && !emitted[s.ID] {
				comp := s
				comp.Protocol = ProtoWARP
				comp.Engine = EngineSingBox
				comp.DetourServiceID = parent.ID
				comp.Listens = nil
				if strings.TrimSpace(comp.Name) == "" {
					comp.Name = strings.TrimSpace(parent.Name) + " · WARP"
				}
				if comp.WARPConfig == nil {
					comp.WARPConfig = CloneWarpNodeConfig(parent.WARPConfig)
				} else {
					comp.WARPConfig = CloneWarpNodeConfig(comp.WARPConfig)
				}
				if parent.IsTCPOnlyProxy() {
					comp.WARPConfig = normalizeTCPOnlyWarpConfig(comp.WARPConfig)
				}
				out = append(out, comp)
				emitted[s.ID] = true
			}
			continue
		}
		out = append(out, s)
		if compID := WarpCompanionID(s.ID); compID != "" && !existingByID[compID] && !emitted[compID] {
			if parent, ok := parentByCompID[compID]; ok {
				out = append(out, BuildCompanionWarpService(parent, ""))
				emitted[compID] = true
			}
		}
	}
	return out
}

// EffectiveKind returns KindExternalProxy if Kind == KindExternalProxy, else KindManagedNaive.
func (s Service) EffectiveKind() NodeKind {
	if s.Kind == KindExternalProxy {
		return KindExternalProxy
	}
	return KindManagedNaive
}

// EffectiveProtocol returns the configured Protocol, or infers it from Kind/ExternalURI/Proxies.
func (s Service) EffectiveProtocol() Protocol {
	if s.Protocol != "" {
		return s.Protocol
	}
	if s.EffectiveKind() == KindExternalProxy {
		if strings.HasPrefix(strings.ToLower(s.ExternalURI), "http") {
			return ProtoHTTP
		}
		return ProtoSOCKS5
	}
	return ProtoNaive
}

// EffectiveEngine returns the execution engine for this node.
// ProtoNaive always runs as EngineSidecar because embedded sing-box requires CGO (cronet-go)
// for native naive outbounds, which is disabled in pure-Go desktop builds.
func (s Service) EffectiveEngine() ExecutionEngine {
	if s.Protocol == ProtoWARP || s.EffectiveProtocol() == ProtoWARP {
		return EngineSingBox
	}
	if s.Protocol == ProtoNaive {
		return EngineSidecar
	}
	if s.Engine != "" {
		return s.Engine
	}
	if s.EffectiveProtocol() == ProtoNaive {
		return EngineSidecar
	}
	return EngineSingBox
}

// IsTCPOnlyProxy reports whether the node's upstream proxy only carries TCP traffic
// (e.g., NaiveProxy or HTTP proxy), requiring MASQUE over HTTP/2 for WARP chaining.
func (s Service) IsTCPOnlyProxy() bool {
	proto := s.EffectiveProtocol()
	return proto == ProtoNaive || proto == ProtoHTTP
}

// IsStaticTCPOnly reports whether the node cannot forward UDP traffic by protocol design
// (TCP-only protocols without inline WARP MASQUE chaining). When SplitWarpNode is enabled,
// the parent node itself remains TCP-only while UDP/IPv6 is provided by its companion WARP node.
func (s Service) IsStaticTCPOnly() bool {
	return s.IsTCPOnlyProxy() && !s.HasInlineWARP()
}

// IsNaiveHTTP2Sidecar reports whether the node is a NaiveProxy sidecar using HTTPS (HTTP/2)
// rather than HTTP/3 QUIC (quic://) or other proxy transports.
func (s Service) IsNaiveHTTP2Sidecar() bool {
	if s.EffectiveKind() == KindExternalProxy ||
		s.EffectiveProtocol() != ProtoNaive ||
		s.EffectiveEngine() != EngineSidecar {
		return false
	}
	hasHTTPS := false
	for _, raw := range cleanSlice(s.Proxies) {
		for _, hop := range strings.Split(raw, ",") {
			hop = strings.TrimSpace(hop)
			if hop == "" {
				continue
			}
			u, err := url.Parse(hop)
			if err != nil {
				continue
			}
			switch strings.ToLower(u.Scheme) {
			case "quic":
				return false
			case "https":
				hasHTTPS = true
			}
		}
	}
	return hasHTTPS
}

// NormalizeVMessSecurity returns the normalized VMess cipher name if supported, or "".
func NormalizeVMessSecurity(method string) string {
	switch m := strings.ToLower(strings.TrimSpace(method)); m {
	case "auto", "none", "zero", "aes-128-cfb", "aes-128-gcm", "chacha20-poly1305":
		return m
	default:
		return ""
	}
}

// VMessSecurityOrAuto returns a valid VMess cipher name, defaulting to "auto".
func VMessSecurityOrAuto(method string) string {
	if m := NormalizeVMessSecurity(method); m != "" {
		return m
	}
	return "auto"
}

// SplitHostList splits a comma-separated Host header string into trimmed non-empty hostnames.
func SplitHostList(raw string) []string {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	return cleanSlice(strings.Split(raw, ","))
}

// EffectiveGRPCServiceName returns ServiceName, falling back to Path for legacy imported gRPC configs.
func (s Service) EffectiveGRPCServiceName() string {
	if sn := strings.TrimSpace(s.ServiceName); sn != "" {
		return sn
	}
	return strings.TrimSpace(s.Path)
}

// EffectiveTLSServerName returns SNI, or falls back to the first HTTP Host (without port) on HTTP-based transports.
func (s Service) EffectiveTLSServerName() string {
	if sni := strings.TrimSpace(s.SNI); sni != "" {
		return sni
	}
	switch strings.ToLower(strings.TrimSpace(s.Network)) {
	case "ws", "httpupgrade", "http", "h2":
		hosts := SplitHostList(s.Host)
		if len(hosts) == 0 {
			return ""
		}
		host := hosts[0]
		if h, _, err := net.SplitHostPort(host); err == nil && h != "" {
			return h
		}
		return host
	default:
		return ""
	}
}

// OutboundEndpoint returns the proxy dial endpoint for this service.
// For KindManagedNaive, it returns the primary local listen address (e.g. socks://127.0.0.1:1080).
// For KindExternalProxy, it parses and returns the remote proxy endpoint from ExternalURI.
func (s Service) OutboundEndpoint() (ListenEndpoint, error) {
	if s.EffectiveKind() == KindExternalProxy {
		return ParseExternalURI(s.ExternalURI)
	}
	return ParseListenURI(s.PrimaryListen())
}

// ParseExternalURI parses an external proxy URI (socks5://, socks://, http://, https://).
func ParseExternalURI(raw string) (ListenEndpoint, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ListenEndpoint{}, errors.New("外部代理地址不能为空")
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return ListenEndpoint{}, fmt.Errorf("无效的外部代理地址 %q", raw)
	}
	proto := strings.ToLower(u.Scheme)
	defaultPort := 1080
	switch proto {
	case "socks", "socks5", "socks5h":
		proto = "socks5"
	case "http", "https":
		defaultPort = 8080
	default:
		return ListenEndpoint{}, fmt.Errorf("不支持的外部代理协议 %q (仅支持 socks5, socks, http, https)", u.Scheme)
	}

	host := u.Hostname()
	port := defaultPort
	if p := u.Port(); p != "" {
		if parsedPort, err := strconv.Atoi(p); err == nil && parsedPort > 0 && parsedPort <= 65535 {
			port = parsedPort
		}
	}
	ep := ListenEndpoint{
		Proto: proto,
		Addr:  host,
		Port:  port,
	}
	if u.User != nil {
		ep.User = u.User.Username()
		ep.Pass, _ = u.User.Password()
	}
	return ep, nil
}

// DefaultService returns a new Service pre-filled with sensible defaults.
func DefaultService(id string, port int) Service {
	if port <= 0 {
		port = 1080
	}
	return Service{
		ID:        id,
		Name:      fmt.Sprintf("Naive-%d", port),
		Protocol:  ProtoNaive,
		Engine:    EngineSidecar,
		Listens:   []string{fmt.Sprintf("socks://127.0.0.1:%d", port)},
		Proxies:   []string{"https://user:pass@example.com"},
		EnableLog: true,
	}
}

// PrimaryListen returns the first non-empty listen URI, or empty string if none.
func (s Service) PrimaryListen() string {
	for _, l := range s.Listens {
		if trimmed := strings.TrimSpace(l); trimmed != "" {
			return trimmed
		}
	}
	return ""
}

// PrimaryProxy returns the first non-empty proxy URI.
func (s Service) PrimaryProxy() string {
	for _, p := range s.Proxies {
		if trimmed := strings.TrimSpace(p); trimmed != "" {
			return trimmed
		}
	}
	return ""
}

// RedactedProxy returns a display-safe summary of the primary proxy (hiding password).
func (s Service) RedactedProxy() string {
	if s.EffectiveProtocol() == ProtoWARP {
		ep := "auto"
		if s.WARPConfig != nil && s.WARPConfig.Endpoint != "" {
			ep = s.WARPConfig.Endpoint
		}
		mode := "masque"
		if s.WARPConfig != nil && s.WARPConfig.Transport != "" {
			mode = string(s.WARPConfig.Transport)
		}
		return fmt.Sprintf("warp://%s (%s)", ep, mode)
	}
	var res string
	if s.EffectiveProtocol() != ProtoNaive && s.Server != "" {
		port := s.ServerPort
		if port <= 0 {
			port = 443
		}
		res = fmt.Sprintf("%s://%s", s.EffectiveProtocol(), net.JoinHostPort(strings.Trim(s.Server, "[]"), strconv.Itoa(port)))
	} else if s.EffectiveKind() == KindExternalProxy {
		u, err := url.Parse(s.ExternalURI)
		if err != nil || u.Host == "" {
			res = s.ExternalURI
		} else {
			if u.User != nil {
				username := u.User.Username()
				if username != "" {
					u.User = url.UserPassword(username, "***")
				}
			}
			res = u.String()
		}
	} else {
		raw := s.PrimaryProxy()
		if raw == "" {
			res = "直连 (无代理)"
		} else {
			// If it's a proxy chain (comma-separated), redact each hop.
			parts := strings.Split(raw, ",")
			out := make([]string, 0, len(parts))
			for _, part := range parts {
				part = strings.TrimSpace(part)
				u, err := url.Parse(part)
				if err != nil || u.Scheme == "" || u.Host == "" {
					out = append(out, part)
					continue
				}
				if u.User != nil {
					username := u.User.Username()
					if username != "" {
						u.User = nil
						out = append(out, fmt.Sprintf("%s://%s:***@%s", u.Scheme, username, u.Host))
						continue
					}
				}
				out = append(out, fmt.Sprintf("%s://%s", u.Scheme, u.Host))
			}
			res = strings.Join(out, " -> ")
		}
	}
	if s.HasInlineWARP() {
		return res + " → WARP"
	}
	return res
}

// CompactRemoteEndpoint returns a concise protocol://host:port summary without credentials
// for clean display in service cards.
func (s Service) CompactRemoteEndpoint() string {
	if s.EffectiveProtocol() == ProtoWARP {
		ep := "auto"
		if s.WARPConfig != nil && s.WARPConfig.Endpoint != "" {
			ep = s.WARPConfig.Endpoint
		}
		return fmt.Sprintf("warp://%s", ep)
	}
	var res string
	if s.EffectiveProtocol() != ProtoNaive && s.Server != "" {
		port := s.ServerPort
		if port <= 0 {
			port = 443
		}
		res = fmt.Sprintf("%s://%s", s.EffectiveProtocol(), net.JoinHostPort(strings.Trim(s.Server, "[]"), strconv.Itoa(port)))
	} else if s.EffectiveKind() == KindExternalProxy {
		u, err := url.Parse(s.ExternalURI)
		if err != nil || u.Host == "" {
			res = s.ExternalURI
		} else {
			res = fmt.Sprintf("%s://%s", u.Scheme, u.Host)
		}
	} else {
		raw := s.PrimaryProxy()
		if raw == "" {
			res = ""
		} else {
			parts := strings.Split(raw, ",")
			out := make([]string, 0, len(parts))
			for _, part := range parts {
				part = strings.TrimSpace(part)
				u, err := url.Parse(part)
				if err != nil || u.Scheme == "" || u.Host == "" {
					out = append(out, part)
					continue
				}
				out = append(out, fmt.Sprintf("%s://%s", u.Scheme, u.Host))
			}
			res = strings.Join(out, " → ")
		}
	}
	if s.HasInlineWARP() && res != "" {
		return res + " → WARP"
	}
	return res
}

// ListenEndpoint parses a listen URI into protocol, host, and port.
// According to USAGE.txt:
// LISTEN-URI = <LISTEN-PROTO>"://"[<USER>":"<PASS>"@"][<ADDR>][":"<PORT>]
// Default proto, addr, port: socks, 0.0.0.0, 1080.
type ListenEndpoint struct {
	Proto string
	User  string
	Pass  string
	Addr  string
	Port  int
}

// DialAddr returns the local address suitable for dialing from this machine
// (converting 0.0.0.0 or empty addr to 127.0.0.1, and :: to ::1).
func (e ListenEndpoint) DialAddr() string {
	host := strings.Trim(e.Addr, "[]")
	if host == "" || host == "0.0.0.0" {
		host = "127.0.0.1"
	} else if host == "::" {
		host = "::1"
	}
	return net.JoinHostPort(host, strconv.Itoa(e.Port))
}

// ListenAddr returns the address suitable for net.Listen pre-check.
func (e ListenEndpoint) ListenAddr() string {
	host := e.Addr
	if host == "" {
		host = "0.0.0.0"
	}
	return net.JoinHostPort(host, strconv.Itoa(e.Port))
}

// ParseListenURI parses a NaiveProxy listen URI according to USAGE.txt.
func ParseListenURI(raw string) (ListenEndpoint, error) {
	raw = strings.TrimSpace(raw)
	ep := ListenEndpoint{
		Proto: "socks",
		Addr:  "0.0.0.0",
		Port:  1080,
	}
	if raw == "" {
		return ep, nil
	}
	idx := strings.Index(raw, "://")
	if idx < 0 {
		return ep, fmt.Errorf("监听地址缺少协议前缀 (例如 socks://127.0.0.1:1080): %q", raw)
	}
	proto := strings.ToLower(raw[:idx])
	switch proto {
	case "socks", "http", "redir":
		ep.Proto = proto
	default:
		return ep, fmt.Errorf("不支持的监听协议 %q (仅支持 socks, http, redir)", proto)
	}
	rest := raw[idx+3:]
	if at := strings.LastIndex(rest, "@"); at >= 0 {
		userinfo := rest[:at]
		rest = rest[at+1:]
		if colon := strings.Index(userinfo, ":"); colon >= 0 {
			ep.User = userinfo[:colon]
			ep.Pass = userinfo[colon+1:]
		} else {
			ep.User = userinfo
		}
	}
	rest = strings.TrimSuffix(rest, "/")
	if rest == "" {
		return ep, nil
	}
	if strings.HasPrefix(rest, ":") {
		port, err := strconv.Atoi(rest[1:])
		if err != nil || port < 0 || port > 65535 {
			return ep, fmt.Errorf("无效的监听端口: %q", rest[1:])
		}
		ep.Port = port
		return ep, nil
	}
	host, portStr, err := net.SplitHostPort(rest)
	if err == nil {
		if host != "" {
			ep.Addr = host
		}
		port, err := strconv.Atoi(portStr)
		if err != nil || port < 0 || port > 65535 {
			return ep, fmt.Errorf("无效的监听端口: %q", portStr)
		}
		ep.Port = port
		return ep, nil
	}
	// No port specified, treat rest as host.
	ep.Addr = strings.Trim(rest, "[]")
	return ep, nil
}

// Validate checks whether the service configuration satisfies USAGE.txt rules or external proxy constraints.
func (s Service) Validate() error {
	if strings.TrimSpace(s.Name) == "" {
		return errors.New("服务名称不能为空")
	}
	if s.EffectiveProtocol() == ProtoWARP {
		if s.WARPConfig != nil && s.WARPConfig.Endpoint != "" {
			ep := strings.TrimSpace(s.WARPConfig.Endpoint)
			if _, _, err := net.SplitHostPort(ep); err != nil {
				if net.ParseIP(strings.Trim(ep, "[]")) == nil && strings.Contains(ep, ":") {
					return fmt.Errorf("无效的 WARP 端点地址: %q", s.WARPConfig.Endpoint)
				}
			}
		}
		return nil
	}
	if s.EffectiveKind() == KindExternalProxy {
		if strings.TrimSpace(s.ExternalURI) == "" {
			return errors.New("外部代理地址 (externalUri) 不能为空")
		}
		if _, err := ParseExternalURI(s.ExternalURI); err != nil {
			return err
		}
		return nil
	}
	listens := cleanSlice(s.Listens)
	if s.EffectiveEngine() == EngineSidecar || s.EffectiveProtocol() == ProtoNaive {
		if len(listens) == 0 {
			return errors.New("至少需要配置一个本地监听地址 (listen)")
		}
	}
	for _, l := range listens {
		if _, err := ParseListenURI(l); err != nil {
			return err
		}
	}
	if s.EffectiveProtocol() != ProtoNaive {
		if strings.TrimSpace(s.Server) == "" {
			return errors.New("服务器地址 (server) 不能为空")
		}
		if s.ServerPort < 0 || s.ServerPort > 65535 {
			return errors.New("无效的服务器端口 (serverPort)")
		}
		if s.UpMbps < 0 {
			return errors.New("上行带宽不能为负数")
		}
		if s.DownMbps < 0 {
			return errors.New("下行带宽不能为负数")
		}
		return nil
	}
	proxies := cleanSlice(s.Proxies)
	if len(proxies) > 1 && len(proxies) != len(listens) {
		return fmt.Errorf("当配置多个远端代理 (%d 个) 时，数量必须与本地监听地址 (%d 个) 一致", len(proxies), len(listens))
	}
	for _, chain := range proxies {
		if err := ValidateProxyChain(chain); err != nil {
			return err
		}
	}
	if s.InsecureConcurrency < 0 {
		return errors.New("并发连接数 (insecure-concurrency) 不能为负数")
	}
	if s.ExtraJSON != "" {
		var extra map[string]any
		if err := json.Unmarshal([]byte(s.ExtraJSON), &extra); err != nil {
			return fmt.Errorf("额外 JSON 参数格式错误: %w", err)
		}
	}
	return nil
}

// ValidateProxyChain validates a proxy or comma-separated proxy chain according to USAGE.txt.
func ValidateProxyChain(chain string) error {
	chain = strings.TrimSpace(chain)
	if chain == "" {
		return errors.New("远端代理地址不能为空")
	}
	hops := strings.Split(chain, ",")
	seenTCP := false
	for i, hop := range hops {
		hop = strings.TrimSpace(hop)
		u, err := url.Parse(hop)
		if err != nil || u.Scheme == "" || u.Hostname() == "" {
			return fmt.Errorf("无效的代理地址 %q (格式应为 https://user:pass@example.com)", hop)
		}
		scheme := strings.ToLower(u.Scheme)
		switch scheme {
		case "https", "http":
			seenTCP = true
		case "quic":
			if seenTCP {
				return errors.New("代理链限制：QUIC 代理不能排在基于 TCP 的代理 (http/https) 之后")
			}
		case "socks":
			if len(hops) > 1 {
				return errors.New("代理链限制：SOCKS 远端代理不支持代理链")
			}
			if u.User != nil {
				return errors.New("代理限制：SOCKS 远端代理不支持账号密码认证")
			}
		default:
			return fmt.Errorf("不支持的远端代理协议 %q (仅支持 https, quic, http, socks)", u.Scheme)
		}
		if portStr := u.Port(); portStr != "" {
			if p, err := strconv.Atoi(portStr); err != nil || p <= 0 || p > 65535 {
				return fmt.Errorf("第 %d 跳代理端口无效: %q", i+1, portStr)
			}
		}
	}
	return nil
}

// ToConfigJSON generates the JSON bytes expected by `naive config.json`.
func (s Service) ToConfigJSON() ([]byte, error) {
	if s.EffectiveKind() == KindExternalProxy {
		return nil, errors.New("外部代理节点无需生成 config.json")
	}
	if err := s.Validate(); err != nil {
		return nil, err
	}
	m := make(map[string]any)
	if strings.TrimSpace(s.ExtraJSON) != "" {
		if err := json.Unmarshal([]byte(s.ExtraJSON), &m); err != nil {
			return nil, err
		}
	}

	listens := cleanSlice(s.Listens)
	if len(listens) == 1 {
		m["listen"] = listens[0]
	} else if len(listens) > 1 {
		m["listen"] = listens
	}

	proxies := cleanSlice(s.Proxies)
	if len(proxies) == 1 {
		m["proxy"] = proxies[0]
	} else if len(proxies) > 1 {
		m["proxy"] = proxies
	}

	if s.InsecureConcurrency > 0 {
		m["insecure-concurrency"] = s.InsecureConcurrency
	}
	if s.TunnelTimeout > 0 {
		m["tunnel-timeout"] = s.TunnelTimeout
	}
	if s.IdleTimeout > 0 {
		m["idle-timeout"] = s.IdleTimeout
	}
	if hdr := strings.TrimSpace(s.ExtraHeaders); hdr != "" {
		// Normalize LF to CRLF as required by USAGE.txt:
		// "Multiple headers are separated by CRLF."
		lines := strings.Split(strings.ReplaceAll(hdr, "\r\n", "\n"), "\n")
		var cleanLines []string
		for _, line := range lines {
			if t := strings.TrimSpace(line); t != "" {
				cleanLines = append(cleanLines, t)
			}
		}
		if len(cleanLines) > 0 {
			m["extra-headers"] = strings.Join(cleanLines, "\r\n")
		}
	}
	if rules := strings.TrimSpace(s.HostResolverRules); rules != "" {
		m["host-resolver-rules"] = rules
	}
	if cidr := strings.TrimSpace(s.ResolverRange); cidr != "" {
		m["resolver-range"] = cidr
	}
	if s.LogFile != "" {
		m["log"] = strings.TrimSpace(s.LogFile)
	} else if s.EnableLog {
		m["log"] = ""
	}
	if netLog := strings.TrimSpace(s.LogNetLog); netLog != "" {
		m["log-net-log"] = netLog
	}
	if sslLog := strings.TrimSpace(s.SSLKeyLogFile); sslLog != "" {
		m["ssl-key-log-file"] = sslLog
	}
	if s.NoPostQuantum {
		m["no-post-quantum"] = true
	}

	return json.MarshalIndent(m, "", "  ")
}

func cleanSlice(in []string) []string {
	var out []string
	for _, v := range in {
		if t := strings.TrimSpace(v); t != "" {
			out = append(out, t)
		}
	}
	return out
}

package app

import (
	"slices"

	"github.com/egoist/mygo/ui"

	"naive-client/internal/config"
)

var editorProtocols = []config.Protocol{
	config.ProtoNaive,
	config.ProtoVLESS,
	config.ProtoVMess,
	config.ProtoTrojan,
	config.ProtoShadowsocks,
	config.ProtoHysteria2,
	config.ProtoTUIC,
	config.ProtoSOCKS5,
	config.ProtoHTTP,
	config.ProtoWARP,
}

var editorProtocolNames = []string{
	"NaiveProxy",
	"VLESS",
	"VMess",
	"Trojan",
	"Shadowsocks",
	"Hysteria2",
	"TUIC",
	"SOCKS5 (External)",
	"HTTP (External)",
	"Cloudflare WARP (Direct)",
}

type editorMeta struct {
	IsNew           bool
	ReturnToDrawer  bool
	SvcID           string
	DetourServiceID string
}

type editorSeed struct {
	Meta      editorMeta
	Tab       int
	Name      string
	AutoStart bool
	Tags      []string

	// Protocol & Execution Engine
	ProtoIndex  int
	EngineIndex int // 0: Sing-Box, 1: Sidecar

	// Sidecar Loopback
	AutoLoopback bool
	ListenInput  string

	// NaiveProxy
	ProxyInput     string
	ConcurrencyStr string
	NoPostQuantum  bool

	// Multi-protocol (VLESS, VMess, Trojan, Shadowsocks, Hysteria2, TUIC)
	Server        string
	ServerPort    string
	UUID          string
	Password      string
	SecurityIndex int // 0: tls, 1: reality, 2: none
	VMessSecIndex int // 0: tls, 1: none
	SNI           string
	ALPNInput     string
	Fingerprint   string
	PublicKey     string
	ShortID       string
	SpiderX       string
	FlowIndex     int // 0: xtls-rprx-vision, 1: none
	NetworkIndex  int // 0: tcp, 1: ws, 2: grpc, 3: xhttp
	Path          string
	Host          string
	ServiceName   string
	Method        string
	VMessMethod   string
	CongestionCtl string
	UpMbps        string
	DownMbps      string
	ZeroRTT       bool

	// External SOCKS5 / HTTP
	ExternalURI string

	// Cloudflare WARP
	EnableWARP         bool
	SplitWarpNode      bool
	WarpModeIndex      int // 0: MASQUE, 1: WireGuard
	WarpMasquePreferH2 bool
	WarpEndpoint       string
	WarpPrivateKey     string
	WarpIPv4           string
	WarpIPv6           string

	IPv6ModeIndex int // 0: Auto, 1: Supported, 2: Unsupported
	UDPModeIndex  int // 0: Auto, 1: Supported, 2: Unsupported

	// Advanced Naive fields
	TunnelTimeout string
	IdleTimeout   string
	ExtraHeaders  string
	HostRules     string
	ResolverRange string
	EnableLog     bool
	LogFile       string
	LogNetLog     string
	SSLKeyLogFile string
	ExtraJSON     string
}

// editorState owns all reactive signals for the Node Editor drawer.
// Signals are the single source of truth — there are no mirrored plain struct fields,
// manual OnChange mirror callbacks, or coarse revision counters.
type editorState struct {
	open      *ui.Signal[bool]
	meta      *ui.Signal[editorMeta]
	errText   *ui.Signal[string]
	tab       *ui.Signal[int]
	name      *ui.Signal[string]
	autoStart *ui.Signal[bool]
	tags      *ui.Signal[[]string]
	tagsQuery *ui.Signal[string]

	// Protocol & Execution Engine
	protoIndex  *ui.Signal[int]
	protoName   *ui.Signal[string]
	engineIndex *ui.Signal[int] // 0: Sing-Box, 1: Sidecar

	// Sidecar Loopback
	autoLoopback *ui.Signal[bool]
	listenInput  *ui.Signal[string]

	// NaiveProxy
	proxyInput     *ui.Signal[string]
	concurrencyStr *ui.Signal[string]
	noPostQuantum  *ui.Signal[bool]

	// Multi-protocol (VLESS, VMess, Trojan, Shadowsocks, Hysteria2, TUIC)
	server        *ui.Signal[string]
	serverPort    *ui.Signal[string]
	uuid          *ui.Signal[string]
	password      *ui.Signal[string]
	securityIndex *ui.Signal[int] // 0: tls, 1: reality, 2: none
	vmessSecIndex *ui.Signal[int] // 0: tls, 1: none
	sni           *ui.Signal[string]
	alpnInput     *ui.Signal[string]
	fingerprint   *ui.Signal[string]
	publicKey     *ui.Signal[string]
	shortID       *ui.Signal[string]
	spiderX       *ui.Signal[string]
	flowIndex     *ui.Signal[int] // 0: xtls-rprx-vision, 1: none
	networkIndex  *ui.Signal[int] // 0: tcp, 1: ws, 2: grpc, 3: xhttp
	path          *ui.Signal[string]
	host          *ui.Signal[string]
	serviceName   *ui.Signal[string]
	method        *ui.Signal[string]
	vmessMethod   *ui.Signal[string]
	congestionCtl *ui.Signal[string]
	upMbps        *ui.Signal[string]
	downMbps      *ui.Signal[string]
	zeroRTT       *ui.Signal[bool]

	// External SOCKS5 / HTTP
	externalURI *ui.Signal[string]

	// Cloudflare WARP
	enableWARP         *ui.Signal[bool]
	splitWarpNode      *ui.Signal[bool]
	warpModeIndex      *ui.Signal[int] // 0: MASQUE, 1: WireGuard
	warpMasquePreferH2 *ui.Signal[bool]
	warpEndpoint       *ui.Signal[string]
	warpPrivateKey     *ui.Signal[string]
	warpIPv4           *ui.Signal[string]
	warpIPv6           *ui.Signal[string]

	ipv6ModeIndex *ui.Signal[int] // 0: Auto, 1: Supported, 2: Unsupported
	udpModeIndex  *ui.Signal[int] // 0: Auto, 1: Supported, 2: Unsupported

	// Advanced Naive fields
	tunnelTimeout *ui.Signal[string]
	idleTimeout   *ui.Signal[string]
	extraHeaders  *ui.Signal[string]
	hostRules     *ui.Signal[string]
	resolverRange *ui.Signal[string]
	enableLog     *ui.Signal[bool]
	logFile       *ui.Signal[string]
	logNetLog     *ui.Signal[string]
	sslKeyLogFile *ui.Signal[string]
	extraJSON     *ui.Signal[string]

	scroll *ui.ScrollState
}

func newEditorState() *editorState {
	return &editorState{
		open:               ui.NewSignal(false),
		meta:               ui.NewSignal(editorMeta{}),
		errText:            ui.NewSignal(""),
		tab:                ui.NewSignal(0),
		name:               ui.NewSignal(""),
		autoStart:          ui.NewSignal(false),
		tags:               ui.NewSignalFunc([]string(nil), slices.Equal),
		tagsQuery:          ui.NewSignal(""),
		protoIndex:         ui.NewSignal(0),
		protoName:          ui.NewSignal(editorProtocolNames[0]),
		engineIndex:        ui.NewSignal(1),
		autoLoopback:       ui.NewSignal(true),
		listenInput:        ui.NewSignal(""),
		proxyInput:         ui.NewSignal(""),
		concurrencyStr:     ui.NewSignal(""),
		noPostQuantum:      ui.NewSignal(false),
		server:             ui.NewSignal(""),
		serverPort:         ui.NewSignal(""),
		uuid:               ui.NewSignal(""),
		password:           ui.NewSignal(""),
		securityIndex:      ui.NewSignal(0),
		vmessSecIndex:      ui.NewSignal(0),
		sni:                ui.NewSignal(""),
		alpnInput:          ui.NewSignal(""),
		fingerprint:        ui.NewSignal(""),
		publicKey:          ui.NewSignal(""),
		shortID:            ui.NewSignal(""),
		spiderX:            ui.NewSignal(""),
		flowIndex:          ui.NewSignal(1),
		networkIndex:       ui.NewSignal(0),
		path:               ui.NewSignal(""),
		host:               ui.NewSignal(""),
		serviceName:        ui.NewSignal(""),
		method:             ui.NewSignal(""),
		vmessMethod:        ui.NewSignal("auto"),
		congestionCtl:      ui.NewSignal(""),
		upMbps:             ui.NewSignal(""),
		downMbps:           ui.NewSignal(""),
		zeroRTT:            ui.NewSignal(false),
		externalURI:        ui.NewSignal(""),
		enableWARP:         ui.NewSignal(false),
		splitWarpNode:      ui.NewSignal(false),
		warpModeIndex:      ui.NewSignal(0),
		warpMasquePreferH2: ui.NewSignal(false),
		warpEndpoint:       ui.NewSignal(""),
		warpPrivateKey:     ui.NewSignal(""),
		warpIPv4:           ui.NewSignal(""),
		warpIPv6:           ui.NewSignal(""),
		ipv6ModeIndex:      ui.NewSignal(0),
		udpModeIndex:       ui.NewSignal(0),
		tunnelTimeout:      ui.NewSignal(""),
		idleTimeout:        ui.NewSignal(""),
		extraHeaders:       ui.NewSignal(""),
		hostRules:          ui.NewSignal(""),
		resolverRange:      ui.NewSignal(""),
		enableLog:          ui.NewSignal(false),
		logFile:            ui.NewSignal(""),
		logNetLog:          ui.NewSignal(""),
		sslKeyLogFile:      ui.NewSignal(""),
		extraJSON:          ui.NewSignal(""),
		scroll:             ui.NewScrollState(),
	}
}

func (s *editorState) load(seed editorSeed) {
	protoIdx := seed.ProtoIndex
	if protoIdx < 0 || protoIdx >= len(editorProtocols) {
		protoIdx = 0
	}
	s.meta.Set(seed.Meta)
	s.errText.Set("")
	s.tab.Set(seed.Tab)
	s.name.Set(seed.Name)
	s.autoStart.Set(seed.AutoStart)
	s.tags.Set(slices.Clone(seed.Tags))
	s.tagsQuery.Set("")
	s.protoIndex.Set(protoIdx)
	s.protoName.Set(editorProtocolNames[protoIdx])
	s.engineIndex.Set(seed.EngineIndex)
	s.autoLoopback.Set(seed.AutoLoopback)
	s.listenInput.Set(seed.ListenInput)
	s.proxyInput.Set(seed.ProxyInput)
	s.concurrencyStr.Set(seed.ConcurrencyStr)
	s.noPostQuantum.Set(seed.NoPostQuantum)
	s.server.Set(seed.Server)
	s.serverPort.Set(seed.ServerPort)
	s.uuid.Set(seed.UUID)
	s.password.Set(seed.Password)
	s.securityIndex.Set(seed.SecurityIndex)
	s.vmessSecIndex.Set(seed.VMessSecIndex)
	s.sni.Set(seed.SNI)
	s.alpnInput.Set(seed.ALPNInput)
	s.fingerprint.Set(seed.Fingerprint)
	s.publicKey.Set(seed.PublicKey)
	s.shortID.Set(seed.ShortID)
	s.spiderX.Set(seed.SpiderX)
	s.flowIndex.Set(seed.FlowIndex)
	s.networkIndex.Set(seed.NetworkIndex)
	s.path.Set(seed.Path)
	s.host.Set(seed.Host)
	s.serviceName.Set(seed.ServiceName)
	s.method.Set(seed.Method)
	s.vmessMethod.Set(seed.VMessMethod)
	s.congestionCtl.Set(seed.CongestionCtl)
	s.upMbps.Set(seed.UpMbps)
	s.downMbps.Set(seed.DownMbps)
	s.zeroRTT.Set(seed.ZeroRTT)
	s.externalURI.Set(seed.ExternalURI)
	s.enableWARP.Set(seed.EnableWARP)
	s.splitWarpNode.Set(seed.SplitWarpNode)
	s.warpModeIndex.Set(seed.WarpModeIndex)
	s.warpMasquePreferH2.Set(seed.WarpMasquePreferH2)
	s.warpEndpoint.Set(seed.WarpEndpoint)
	s.warpPrivateKey.Set(seed.WarpPrivateKey)
	s.warpIPv4.Set(seed.WarpIPv4)
	s.warpIPv6.Set(seed.WarpIPv6)
	s.ipv6ModeIndex.Set(seed.IPv6ModeIndex)
	s.udpModeIndex.Set(seed.UDPModeIndex)
	s.tunnelTimeout.Set(seed.TunnelTimeout)
	s.idleTimeout.Set(seed.IdleTimeout)
	s.extraHeaders.Set(seed.ExtraHeaders)
	s.hostRules.Set(seed.HostRules)
	s.resolverRange.Set(seed.ResolverRange)
	s.enableLog.Set(seed.EnableLog)
	s.logFile.Set(seed.LogFile)
	s.logNetLog.Set(seed.LogNetLog)
	s.sslKeyLogFile.Set(seed.SSLKeyLogFile)
	s.extraJSON.Set(seed.ExtraJSON)
	if s.scroll == nil {
		s.scroll = ui.NewScrollState()
	} else {
		s.scroll.ScrollTo(0, 0)
	}
	s.open.Set(true)
}

func (s *editorState) close() {
	m := s.meta.Peek()
	m.ReturnToDrawer = false
	s.meta.Set(m)
	s.errText.Set("")
	s.open.Set(false)
}

func protocolAtIndex(idx int) config.Protocol {
	if idx >= 0 && idx < len(editorProtocols) {
		return editorProtocols[idx]
	}
	return config.ProtoNaive
}

func (s *editorState) protocol() config.Protocol {
	return protocolAtIndex(s.protoIndex.Peek())
}

func (s *editorState) protocolTracked() config.Protocol {
	return protocolAtIndex(s.protoIndex.Get())
}

func (s *editorState) setProtocolIndex(idx int) {
	if idx < 0 || idx >= len(editorProtocols) {
		idx = 0
	}
	s.protoIndex.Set(idx)
	s.protoName.Set(editorProtocolNames[idx])
}

func readEditorSignal[T any](sig *ui.Signal[T], tracked bool) T {
	if tracked {
		return sig.Get()
	}
	return sig.Peek()
}

func (s *editorState) ipv6Mode(tracked bool) string {
	switch readEditorSignal(s.ipv6ModeIndex, tracked) {
	case 1:
		return config.IPv6ModeSupported
	case 2:
		return config.IPv6ModeUnsupported
	default:
		return config.IPv6ModeAuto
	}
}

func (s *editorState) udpMode(tracked bool) string {
	switch readEditorSignal(s.udpModeIndex, tracked) {
	case 1:
		return config.UDPModeSupported
	case 2:
		return config.UDPModeUnsupported
	default:
		return config.UDPModeAuto
	}
}

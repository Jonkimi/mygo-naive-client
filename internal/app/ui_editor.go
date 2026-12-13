package app

import (
	"fmt"
	"strconv"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"naive-client/internal/config"
	"naive-client/internal/runner"
	"naive-client/internal/telemetry"
	"naive-client/internal/warp"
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

var vmessCipherOptions = []string{
	"auto",
	"aes-128-gcm",
	"chacha20-poly1305",
	"zero",
	"none",
	"aes-128-cfb",
}

type editorForm struct {
	open           bool
	isNew          bool
	returnToDrawer bool
	tab            int
	scroll         *ui.ScrollState
	errText        string
	svcID          string
	name           string
	autoStart      bool
	tagsInput      string

	// Protocol & Execution Engine
	protoIndex  int
	protoName   string
	engineIndex int // 0: Sing-Box, 1: Sidecar

	// Sidecar Loopback
	autoLoopback bool
	listenInput  string

	// NaiveProxy
	proxyInput     string
	concurrencyStr string
	noPostQuantum  bool

	// Multi-protocol (VLESS, VMess, Trojan, Shadowsocks, Hysteria2, TUIC)
	server             string
	serverPort         string
	uuid               string
	password           string
	securityIndex      int // 0: tls, 1: reality, 2: none
	vmessSecIndex      int // 0: tls, 1: none
	sni                string
	alpnInput          string
	alpnInputEl        ui.Element
	fingerprint        string
	fingerprintInputEl ui.Element
	publicKey          string
	shortID            string
	spiderX            string
	flowIndex          int // 0: xtls-rprx-vision, 1: none
	networkIndex       int // 0: tcp, 1: ws, 2: grpc, 3: xhttp
	path               string
	host               string
	serviceName        string
	method             string
	vmessMethod        string
	congestionCtl      string
	upMbps             string
	downMbps           string
	zeroRTT            bool

	// External SOCKS5 / HTTP
	externalURI string

	// Cloudflare WARP
	enableWARP         bool
	warpModeIndex      int // 0: MASQUE, 1: WireGuard
	warpMasquePreferH2 bool
	warpEndpoint       string
	warpPrivateKey     string
	warpIPv4           string
	warpIPv6           string

	ipv6ModeIndex int // 0: Auto, 1: Supported, 2: Unsupported

	// Advanced Naive fields
	tunnelTimeout string
	idleTimeout   string
	extraHeaders  string
	hostRules     string
	resolverRange string
	enableLog     bool
	logFile       string
	logNetLog     string
	sslKeyLogFile string
	extraJSON     string
}

func (a *app) syncEditorSignals() {
	if a.sig.editorOpen == nil {
		return
	}
	a.sig.editorOpen.Set(a.editor.open)
	a.sig.editorErr.Set(a.editor.errText)
	a.sig.editorTab.Set(a.editor.tab)
	a.sig.editorName.Set(a.editor.name)
	a.sig.editorTags.Set(a.editor.tagsInput)
	a.sig.editorAutoStart.Set(a.editor.autoStart)
	if a.editor.protoIndex >= 0 && a.editor.protoIndex < len(editorProtocolNames) {
		a.editor.protoName = editorProtocolNames[a.editor.protoIndex]
	}
	a.sig.editorProtoName.Set(a.editor.protoName)
	a.sig.editorEngineIdx.Set(a.editor.engineIndex)
	a.sig.editorAutoLoopback.Set(a.editor.autoLoopback)
	a.sig.editorListen.Set(a.editor.listenInput)
	a.sig.editorProxy.Set(a.editor.proxyInput)
	a.sig.editorConcurrency.Set(a.editor.concurrencyStr)
	a.sig.editorNoPQ.Set(a.editor.noPostQuantum)
	a.sig.editorServer.Set(a.editor.server)
	a.sig.editorServerPort.Set(a.editor.serverPort)
	a.sig.editorUUID.Set(a.editor.uuid)
	a.sig.editorPassword.Set(a.editor.password)
	a.sig.editorSecIdx.Set(a.editor.securityIndex)
	a.sig.editorVMessSecIdx.Set(a.editor.vmessSecIndex)
	a.sig.editorSNI.Set(a.editor.sni)
	a.sig.editorALPN.Set(a.editor.alpnInput)
	a.sig.editorFingerprint.Set(a.editor.fingerprint)
	a.sig.editorPublicKey.Set(a.editor.publicKey)
	a.sig.editorShortID.Set(a.editor.shortID)
	a.sig.editorSpiderX.Set(a.editor.spiderX)
	a.sig.editorFlowIdx.Set(a.editor.flowIndex)
	a.sig.editorNetIdx.Set(a.editor.networkIndex)
	a.sig.editorPath.Set(a.editor.path)
	a.sig.editorHost.Set(a.editor.host)
	a.sig.editorServiceName.Set(a.editor.serviceName)
	a.sig.editorMethod.Set(a.editor.method)
	a.sig.editorVMessMethod.Set(a.editor.vmessMethod)
	a.sig.editorCongestionCtl.Set(a.editor.congestionCtl)
	a.sig.editorUpMbps.Set(a.editor.upMbps)
	a.sig.editorDownMbps.Set(a.editor.downMbps)
	a.sig.editorZeroRTT.Set(a.editor.zeroRTT)
	a.sig.editorExternalURI.Set(a.editor.externalURI)
	a.sig.editorEnableWARP.Set(a.editor.enableWARP)
	a.sig.editorWarpModeIdx.Set(a.editor.warpModeIndex)
	a.sig.editorWarpMasqueH2.Set(a.editor.warpMasquePreferH2)
	a.sig.editorWarpEndpoint.Set(a.editor.warpEndpoint)
	a.sig.editorWarpPrivKey.Set(a.editor.warpPrivateKey)
	a.sig.editorWarpIPv4.Set(a.editor.warpIPv4)
	a.sig.editorWarpIPv6.Set(a.editor.warpIPv6)
	a.sig.editorIPv6ModeIdx.Set(a.editor.ipv6ModeIndex)
	a.sig.editorTunnelTimeout.Set(a.editor.tunnelTimeout)
	a.sig.editorIdleTimeout.Set(a.editor.idleTimeout)
	a.sig.editorExtraHeaders.Set(a.editor.extraHeaders)
	a.sig.editorHostRules.Set(a.editor.hostRules)
	a.sig.editorResolverRange.Set(a.editor.resolverRange)
	a.sig.editorEnableLog.Set(a.editor.enableLog)
	a.sig.editorLogFile.Set(a.editor.logFile)
	a.sig.editorLogNetLog.Set(a.editor.logNetLog)
	a.sig.editorSSLKeyLog.Set(a.editor.sslKeyLogFile)
	a.sig.editorExtraJSON.Set(a.editor.extraJSON)
	bumpRev(a.sig.editorRev)
}

func (a *app) clearActiveOverlaysForEditor() {
	a.setOpenNodeMenuID("")
	a.setOpenBatchMenu(false)
	a.setActiveLogDrawerID("")
	a.setActiveRuleDrawerID("")
	a.setActiveNodeDrawerID("")
}

func (a *app) openCreateServiceDialog() {
	a.clearActiveOverlaysForEditor()
	port := a.nextAvailableListenPort()
	svc := config.DefaultService(a.generateServiceID(), port)
	svc.Name = a.catalog().DefaultNodeName(len(a.state.Services) + 1)
	a.populateEditorForm(svc, true, false)
}

func (a *app) openEditServiceDialog(svc config.Service) {
	a.clearActiveOverlaysForEditor()
	a.populateEditorForm(svc, false, false)
}

func (a *app) openEditServiceFromDrawer(svc config.Service) {
	a.clearActiveOverlaysForEditor()
	a.populateEditorForm(svc, false, true)
}

func (a *app) dismissEditorDrawer(returnToDetails bool) {
	targetID := a.editor.svcID
	goBack := returnToDetails && a.editor.returnToDrawer && !a.editor.isNew && targetID != ""
	a.editor.open = false
	a.editor.errText = ""
	a.editor.returnToDrawer = false
	a.syncEditorSignals()
	if goBack {
		a.setActiveNodeDrawerID(targetID)
	}
}

func (a *app) populateEditorForm(svc config.Service, isNew, returnToDrawer bool) {
	proto := svc.EffectiveProtocol()
	protoIdx := 0
	for i, p := range editorProtocols {
		if p == proto {
			protoIdx = i
			break
		}
	}

	engineIdx := 0
	if svc.EffectiveEngine() == config.EngineSidecar {
		engineIdx = 1
	} else if isNew && proto == config.ProtoNaive {
		engineIdx = 1
	}

	autoLoop := true
	if len(svc.Listens) > 0 {
		ep, err := config.ParseListenURI(svc.PrimaryListen())
		if err == nil && ep.Port > 0 {
			autoLoop = false
		}
	}

	secIdx := 0
	switch strings.ToLower(svc.Security) {
	case "reality":
		secIdx = 1
	case "none":
		secIdx = 2
	default:
		secIdx = 0
	}

	vmessSecIdx := 0
	if !isNew && svc.EffectiveProtocol() == config.ProtoVMess && (strings.EqualFold(svc.Security, "none") || strings.TrimSpace(svc.Security) == "") {
		vmessSecIdx = 1
	}

	flowIdx := 1
	if svc.Flow == "xtls-rprx-vision" {
		flowIdx = 0
	}

	netIdx := 0
	switch strings.ToLower(svc.Network) {
	case "ws":
		netIdx = 1
	case "grpc":
		netIdx = 2
	case "xhttp":
		netIdx = 3
	default:
		netIdx = 0
	}

	serverPortStr := ""
	if svc.ServerPort > 0 {
		serverPortStr = strconv.Itoa(svc.ServerPort)
	} else if proto != config.ProtoNaive && proto != config.ProtoSOCKS5 && proto != config.ProtoHTTP {
		serverPortStr = "443"
	}

	conc := ""
	if svc.InsecureConcurrency > 0 {
		conc = strconv.Itoa(svc.InsecureConcurrency)
	}
	tunnel := ""
	if svc.TunnelTimeout > 0 {
		tunnel = strconv.Itoa(svc.TunnelTimeout)
	}
	idle := ""
	if svc.IdleTimeout > 0 {
		idle = strconv.Itoa(svc.IdleTimeout)
	}

	listens := strings.Join(svc.Listens, ", ")
	if listens == "" {
		listens = "socks://127.0.0.1:1080"
	}
	proxies := strings.Join(svc.Proxies, "\n")

	method := svc.Method
	if method == "" && proto == config.ProtoShadowsocks {
		method = "2022-blake3-aes-128-gcm"
	}
	vmessMethod := "auto"
	if proto == config.ProtoVMess {
		vmessMethod = config.VMessSecurityOrAuto(svc.Method)
	}
	congestion := svc.CongestionController
	if congestion == "" && (proto == config.ProtoHysteria2 || proto == config.ProtoTUIC) {
		congestion = "bbr"
	}
	upMbps := ""
	if svc.UpMbps > 0 {
		upMbps = strconv.Itoa(svc.UpMbps)
	}
	downMbps := ""
	if svc.DownMbps > 0 {
		downMbps = strconv.Itoa(svc.DownMbps)
	}
	fingerprint := svc.Fingerprint
	if isNew && fingerprint == "" && (proto == config.ProtoVLESS || (proto == config.ProtoVMess && vmessSecIdx == 0)) {
		fingerprint = "chrome"
	}
	serviceName := svc.ServiceName
	if strings.EqualFold(strings.TrimSpace(svc.Network), "grpc") {
		serviceName = svc.EffectiveGRPCServiceName()
	}

	warpModeIdx := 1 // Chained proxy+WARP defaults to WireGuard
	if proto == config.ProtoWARP {
		warpModeIdx = 0 // Direct/local WARP defaults to MASQUE
		if a.state.Cloudflare.EffectiveDirectMode() == warp.ModeWireGuard {
			warpModeIdx = 1
		}
	} else if svc.IsTCPOnlyProxy() || a.state.Cloudflare.EffectiveChainedMode() == warp.ModeMASQUE {
		warpModeIdx = 0
	}
	warpMasquePreferH2 := a.state.Cloudflare.MasquePreferH2
	warpEndpoint := ""
	warpPrivKey := ""
	warpIPv4 := ""
	warpIPv6 := ""
	if svc.WARPConfig != nil {
		if !svc.IsTCPOnlyProxy() {
			switch svc.WARPConfig.Transport {
			case config.WarpTransportMasque:
				warpModeIdx = 0
			case config.WarpTransportWireGuard:
				warpModeIdx = 1
			}
			if svc.WARPConfig.MasquePreferH2 != nil {
				warpMasquePreferH2 = *svc.WARPConfig.MasquePreferH2
			}
		}
		warpEndpoint = svc.WARPConfig.Endpoint
		warpPrivKey = svc.WARPConfig.PrivateKey
		warpIPv4 = svc.WARPConfig.AddressIPv4
		warpIPv6 = svc.WARPConfig.AddressIPv6
	}

	ipv6ModeIdx := 0
	switch svc.EffectiveIPv6Mode() {
	case config.IPv6ModeSupported:
		ipv6ModeIdx = 1
	case config.IPv6ModeUnsupported:
		ipv6ModeIdx = 2
	}

	a.editor = editorForm{
		open:               true,
		isNew:              isNew,
		returnToDrawer:     returnToDrawer,
		tab:                0,
		scroll:             ui.NewScrollState(),
		svcID:              svc.ID,
		name:               svc.Name,
		autoStart:          svc.AutoStart,
		tagsInput:          strings.Join(svc.Tags, ", "),
		protoIndex:         protoIdx,
		protoName:          editorProtocolNames[protoIdx],
		engineIndex:        engineIdx,
		autoLoopback:       autoLoop,
		listenInput:        listens,
		proxyInput:         proxies,
		server:             svc.Server,
		serverPort:         serverPortStr,
		uuid:               svc.UUID,
		password:           svc.Password,
		securityIndex:      secIdx,
		vmessSecIndex:      vmessSecIdx,
		sni:                svc.SNI,
		alpnInput:          strings.Join(svc.ALPN, ", "),
		fingerprint:        fingerprint,
		publicKey:          svc.PublicKey,
		shortID:            svc.ShortID,
		spiderX:            svc.SpiderX,
		flowIndex:          flowIdx,
		networkIndex:       netIdx,
		path:               svc.Path,
		host:               svc.Host,
		serviceName:        serviceName,
		method:             method,
		vmessMethod:        vmessMethod,
		congestionCtl:      congestion,
		upMbps:             upMbps,
		downMbps:           downMbps,
		zeroRTT:            svc.ZeroRTTHandshake,
		externalURI:        svc.ExternalURI,
		enableWARP:         svc.EnableWARP,
		warpModeIndex:      warpModeIdx,
		warpMasquePreferH2: warpMasquePreferH2,
		warpEndpoint:       warpEndpoint,
		warpPrivateKey:     warpPrivKey,
		warpIPv4:           warpIPv4,
		warpIPv6:           warpIPv6,
		ipv6ModeIndex:      ipv6ModeIdx,
		concurrencyStr:     conc,
		tunnelTimeout:      tunnel,
		idleTimeout:        idle,
		extraHeaders:       strings.ReplaceAll(svc.ExtraHeaders, "\r\n", "\n"),
		hostRules:          svc.HostResolverRules,
		resolverRange:      svc.ResolverRange,
		enableLog:          svc.EnableLog,
		logFile:            svc.LogFile,
		logNetLog:          svc.LogNetLog,
		sslKeyLogFile:      svc.SSLKeyLogFile,
		noPostQuantum:      svc.NoPostQuantum,
		extraJSON:          svc.ExtraJSON,
	}
	a.syncEditorSignals()
}

func (a *app) editorIPv6Mode() string {
	switch a.editor.ipv6ModeIndex {
	case 1:
		return config.IPv6ModeSupported
	case 2:
		return config.IPv6ModeUnsupported
	default:
		return config.IPv6ModeAuto
	}
}

func (a *app) buildServiceFromEditor() (config.Service, error) {
	proto := editorProtocols[a.editor.protoIndex]
	var tags []string
	for _, part := range strings.Split(a.editor.tagsInput, ",") {
		if t := strings.TrimSpace(part); t != "" {
			tags = append(tags, strings.TrimPrefix(t, "#"))
		}
	}

	engine := config.EngineSingBox
	if proto == config.ProtoNaive || a.editor.engineIndex == 1 {
		engine = config.EngineSidecar
	}

	var listens []string
	if engine == config.EngineSidecar {
		if a.editor.autoLoopback {
			listens = []string{"socks://127.0.0.1:0"}
		} else {
			listens = splitMultiValues(a.editor.listenInput)
		}
	} else if strings.TrimSpace(a.editor.listenInput) != "" && !a.editor.autoLoopback {
		listens = splitMultiValues(a.editor.listenInput)
	}

	attachWARP := func(svc *config.Service) {
		if a.editor.enableWARP {
			transport := config.WarpTransportWireGuard
			preferH2 := a.editor.warpMasquePreferH2
			if svc.IsTCPOnlyProxy() {
				transport = config.WarpTransportMasque
				preferH2 = true
			} else if a.editor.warpModeIndex == 0 {
				transport = config.WarpTransportMasque
			}
			svc.EnableWARP = true
			svc.WARPConfig = &config.WarpNodeConfig{
				Transport:      transport,
				MasquePreferH2: &preferH2,
				Endpoint:       strings.TrimSpace(a.editor.warpEndpoint),
				PrivateKey:     strings.TrimSpace(a.editor.warpPrivateKey),
				AddressIPv4:    strings.TrimSpace(a.editor.warpIPv4),
				AddressIPv6:    strings.TrimSpace(a.editor.warpIPv6),
			}
		}
	}

	if proto == config.ProtoWARP {
		transport := config.WarpTransportMasque
		if a.editor.warpModeIndex == 1 {
			transport = config.WarpTransportWireGuard
		}
		preferH2 := a.editor.warpMasquePreferH2
		svc := config.Service{
			ID:        a.editor.svcID,
			Name:      strings.TrimSpace(a.editor.name),
			AutoStart: a.editor.autoStart,
			Protocol:  config.ProtoWARP,
			Engine:    config.EngineSingBox,
			Tags:      tags,
			IPv6Mode:  a.editorIPv6Mode(),
			WARPConfig: &config.WarpNodeConfig{
				Transport:      transport,
				MasquePreferH2: &preferH2,
				Endpoint:       strings.TrimSpace(a.editor.warpEndpoint),
				PrivateKey:     strings.TrimSpace(a.editor.warpPrivateKey),
				AddressIPv4:    strings.TrimSpace(a.editor.warpIPv4),
				AddressIPv6:    strings.TrimSpace(a.editor.warpIPv6),
			},
		}
		if err := svc.Validate(); err != nil {
			return svc, err
		}
		return svc, nil
	}

	if proto == config.ProtoSOCKS5 || proto == config.ProtoHTTP {
		svc := config.Service{
			ID:          a.editor.svcID,
			Name:        strings.TrimSpace(a.editor.name),
			AutoStart:   a.editor.autoStart,
			Kind:        config.KindExternalProxy,
			Protocol:    proto,
			Engine:      config.EngineSingBox,
			Tags:        tags,
			ExternalURI: strings.TrimSpace(a.editor.externalURI),
			IPv6Mode:    a.editorIPv6Mode(),
		}
		attachWARP(&svc)
		if err := svc.Validate(); err != nil {
			return svc, err
		}
		return svc, nil
	}

	if proto == config.ProtoNaive {
		svc := config.Service{
			ID:                a.editor.svcID,
			Name:              strings.TrimSpace(a.editor.name),
			AutoStart:         a.editor.autoStart,
			Kind:              config.KindManagedNaive,
			Protocol:          config.ProtoNaive,
			Engine:            engine,
			Tags:              tags,
			Listens:           listens,
			Proxies:           splitLinesNonEmpty(a.editor.proxyInput),
			ExtraHeaders:      strings.TrimSpace(a.editor.extraHeaders),
			HostResolverRules: strings.TrimSpace(a.editor.hostRules),
			ResolverRange:     strings.TrimSpace(a.editor.resolverRange),
			EnableLog:         a.editor.enableLog,
			LogFile:           strings.TrimSpace(a.editor.logFile),
			LogNetLog:         strings.TrimSpace(a.editor.logNetLog),
			SSLKeyLogFile:     strings.TrimSpace(a.editor.sslKeyLogFile),
			NoPostQuantum:     a.editor.noPostQuantum,
			ExtraJSON:         strings.TrimSpace(a.editor.extraJSON),
			IPv6Mode:          a.editorIPv6Mode(),
		}
		if raw := strings.TrimSpace(a.editor.concurrencyStr); raw != "" {
			if v, err := strconv.Atoi(raw); err == nil {
				svc.InsecureConcurrency = v
			}
		}
		if raw := strings.TrimSpace(a.editor.tunnelTimeout); raw != "" {
			if v, err := strconv.Atoi(raw); err == nil {
				svc.TunnelTimeout = v
			}
		}
		if raw := strings.TrimSpace(a.editor.idleTimeout); raw != "" {
			if v, err := strconv.Atoi(raw); err == nil {
				svc.IdleTimeout = v
			}
		}
		attachWARP(&svc)
		if err := svc.Validate(); err != nil {
			return svc, err
		}
		return svc, nil
	}

	// Multi-protocol (VLESS, VMess, Trojan, Shadowsocks, Hysteria2, TUIC)
	port := 443
	if pStr := strings.TrimSpace(a.editor.serverPort); pStr != "" {
		if p, err := strconv.Atoi(pStr); err == nil && p > 0 && p <= 65535 {
			port = p
		}
	}

	sec := "tls"
	switch a.editor.securityIndex {
	case 1:
		sec = "reality"
	case 2:
		sec = "none"
	}
	if proto == config.ProtoVMess {
		if a.editor.vmessSecIndex == 1 {
			sec = "none"
		} else {
			sec = "tls"
		}
	}

	flow := ""
	if a.editor.flowIndex == 0 && proto == config.ProtoVLESS {
		flow = "xtls-rprx-vision"
	}

	netType := "tcp"
	switch a.editor.networkIndex {
	case 1:
		netType = "ws"
	case 2:
		netType = "grpc"
	case 3:
		if proto == config.ProtoVLESS {
			netType = "xhttp"
		}
	}

	method := strings.TrimSpace(a.editor.method)
	if proto == config.ProtoVMess {
		method = config.VMessSecurityOrAuto(a.editor.vmessMethod)
	}

	var alpn []string
	for _, part := range strings.Split(a.editor.alpnInput, ",") {
		if t := strings.TrimSpace(part); t != "" {
			alpn = append(alpn, t)
		}
	}

	sni := strings.TrimSpace(a.editor.sni)
	fingerprint := strings.TrimSpace(a.editor.fingerprint)
	path := strings.TrimSpace(a.editor.path)
	host := strings.TrimSpace(a.editor.host)
	serviceName := strings.TrimSpace(a.editor.serviceName)

	if proto == config.ProtoVMess && sec == "none" {
		sni = ""
		fingerprint = ""
		alpn = nil
	}
	if proto == config.ProtoVLESS || proto == config.ProtoVMess {
		switch netType {
		case "tcp":
			path, host, serviceName = "", "", ""
		case "ws", "xhttp":
			serviceName = ""
		case "grpc":
			path, host = "", ""
		}
	}

	var upMbps, downMbps int
	if proto == config.ProtoHysteria2 {
		cat := a.catalog()
		var ok bool
		if upMbps, ok = parseOptionalNonNegInt(a.editor.upMbps); !ok {
			return config.Service{}, fmt.Errorf("%s", cat.InvalidBandwidthMbps(cat.UpMbpsLabel()))
		}
		if downMbps, ok = parseOptionalNonNegInt(a.editor.downMbps); !ok {
			return config.Service{}, fmt.Errorf("%s", cat.InvalidBandwidthMbps(cat.DownMbpsLabel()))
		}
	}

	svc := config.Service{
		ID:                   a.editor.svcID,
		Name:                 strings.TrimSpace(a.editor.name),
		AutoStart:            a.editor.autoStart,
		Kind:                 config.KindManagedNaive,
		Protocol:             proto,
		Engine:               engine,
		Tags:                 tags,
		Listens:              listens,
		Server:               strings.TrimSpace(a.editor.server),
		ServerPort:           port,
		UUID:                 strings.TrimSpace(a.editor.uuid),
		Password:             strings.TrimSpace(a.editor.password),
		Security:             sec,
		SNI:                  sni,
		ALPN:                 alpn,
		Fingerprint:          fingerprint,
		PublicKey:            strings.TrimSpace(a.editor.publicKey),
		ShortID:              strings.TrimSpace(a.editor.shortID),
		SpiderX:              strings.TrimSpace(a.editor.spiderX),
		Flow:                 flow,
		Network:              netType,
		Path:                 path,
		Host:                 host,
		ServiceName:          serviceName,
		Method:               method,
		CongestionController: strings.TrimSpace(a.editor.congestionCtl),
		UpMbps:               upMbps,
		DownMbps:             downMbps,
		ZeroRTTHandshake:     a.editor.zeroRTT,
		ExtraJSON:            strings.TrimSpace(a.editor.extraJSON),
		IPv6Mode:             a.editorIPv6Mode(),
	}
	if raw := strings.TrimSpace(a.editor.concurrencyStr); raw != "" {
		if v, err := strconv.Atoi(raw); err == nil {
			svc.InsecureConcurrency = v
		}
	}
	svc.NoPostQuantum = a.editor.noPostQuantum
	attachWARP(&svc)

	if err := svc.Validate(); err != nil {
		return svc, err
	}
	return svc, nil
}

func parseOptionalNonNegInt(raw string) (int, bool) {
	str := strings.TrimSpace(raw)
	if str == "" {
		return 0, true
	}
	v, err := strconv.Atoi(str)
	if err != nil || v < 0 {
		return 0, false
	}
	return v, true
}

func splitMultiValues(raw string) []string {
	raw = strings.ReplaceAll(raw, "\r\n", "\n")
	var out []string
	for _, line := range strings.Split(raw, "\n") {
		for _, part := range strings.Split(line, ",") {
			if p := strings.TrimSpace(part); p != "" {
				out = append(out, p)
			}
		}
	}
	return out
}

func splitLinesNonEmpty(raw string) []string {
	raw = strings.ReplaceAll(raw, "\r\n", "\n")
	var out []string
	for _, line := range strings.Split(raw, "\n") {
		if p := strings.TrimSpace(line); p != "" {
			out = append(out, p)
		}
	}
	return out
}

func (a *app) renderEditorDrawer() {
	ui.Show(a.sig.editorOpen.Get, func() {
		ui.Overlay(func() {
			if a.editor.scroll == nil {
				a.editor.scroll = ui.NewScrollState()
			}

			metaMemo := ui.NewMemo(func() struct {
				isNew          bool
				returnToDrawer bool
				proto          config.Protocol
			} {
				_ = a.sig.editorRev.Get()
				proto := config.ProtoNaive
				if a.editor.protoIndex >= 0 && a.editor.protoIndex < len(editorProtocols) {
					proto = editorProtocols[a.editor.protoIndex]
				}
				return struct {
					isNew          bool
					returnToDrawer bool
					proto          config.Protocol
				}{
					isNew:          a.editor.isNew,
					returnToDrawer: a.editor.returnToDrawer,
					proto:          proto,
				}
			})

			dsDrawerShell(dsDrawerSpec{
				BackdropKey: "editor-drawer-backdrop",
				PanelKey:    "editor-drawer-panel",
				Modal:       true,
				OnDismiss:   func() { a.dismissEditorDrawer(false) },
			}, func() {
				dsDrawerHeader(func() {
					ui.Row().Style(s.Align(s.Center), s.Gap(dsSpaceSM), s.MinWidth(0), s.Shrink(1)).Children(func() {
						ui.Show(func() bool {
							m := metaMemo.Get()
							return m.returnToDrawer && !m.isNew
						}, func() {
							quietRowIconButton(iconArrowLeft, func() string { return a.catalogTracked().EditorBackToDetails() }, false, false).
								Key("editor-back-header").
								Tooltip(func() string { return a.catalogTracked().EditorBackToDetails() }).
								OnClick(func() { a.dismissEditorDrawer(true) })
						})
						ui.Text(func() string {
							cat := a.catalogTracked()
							if metaMemo.Get().isNew {
								return cat.NewNodeTitle()
							}
							return cat.EditNodeTitle()
						}).Style(
							s.FontSize(dsFontDrawerTitle), s.FontWeight(s.Bold), s.TextColor(pal.text),
							s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0), s.Shrink(1),
						)
					})
				}, func() {
					ui.Row().Style(s.Align(s.Center), s.Gap(dsSpaceSM), s.NoShrink(true)).Children(func() {
						segmentedOptions(a.sig.editorTab, []segmentedOption{
							{LabelFn: func() string { return a.catalogTracked().EditorTabBasic() }},
							{LabelFn: func() string { return a.catalogTracked().EditorTabAdvanced() }},
							{LabelFn: func() string { return a.catalogTracked().EditorTabPreview() }},
						}, func() {
							a.editor.tab = a.sig.editorTab.Peek()
							bumpRev(a.sig.editorRev)
						}).Key("editor-tabs")

						quietRowIconButton(iconClose, func() string { return a.catalogTracked().NodeDrawerClose() }, false, false).
							Key("editor-close").
							Tooltip(func() string { return a.catalogTracked().NodeDrawerClose() }).
							OnClick(func() { a.dismissEditorDrawer(false) })
					})
				})

				dsDrawerErrorBanner(
					"editor-error-row", "btn-copy-editor-error",
					a.sig.editorErr.Get,
					func() string { return a.catalogTracked().BtnCopy() },
					func() string { return a.catalogTracked().ActionCopyError() },
					func() { a.writeClipboard(a.sig.editorErr.Peek(), a.catalog().ToastErrorCopied()) },
				)

				dsDrawerBody("editor-scroll", a.editor.scroll, func() {
					ui.DynamicOn(a.sig.editorTab.Get, func(tab int) {
						switch tab {
						case 0:
							a.renderEditorBasicTab(func() config.Protocol { return metaMemo.Get().proto })
						case 1:
							a.renderEditorAdvancedTab(func() config.Protocol { return metaMemo.Get().proto })
						case 2:
							a.renderEditorPreviewTab()
						}
					})
				})

				dsDrawerFooter(func() {
					ui.Show(func() bool {
						m := metaMemo.Get()
						return m.returnToDrawer && !m.isNew
					}, func() {
						subtleActionChip(iconArrowLeft, func() string { return a.catalogTracked().EditorBackToDetails() }, false).
							Key("editor-back-to-details").
							OnClick(func() { a.dismissEditorDrawer(true) })
					})
				}, func() {
					ui.Row().Style(s.Align(s.Center), s.Gap(dsSpaceMD), s.NoShrink(true)).Children(func() {
						ui.Button(func() string { return a.catalogTracked().Cancel() }).
							Key("editor-cancel").
							OnClick(func() { a.dismissEditorDrawer(false) })
						ui.PrimaryButton(func() string {
							cat := a.catalogTracked()
							if metaMemo.Get().isNew {
								return cat.EditorSaveCreate()
							}
							return cat.EditorSaveEdit()
						}).
							Key("editor-save").
							OnClick(func() { a.saveEditorService() })
					})
				})
			})
		})
	})
}

func (a *app) syncEditorFieldsForProtocolSwitch(oldProto, newProto config.Protocol) {
	if newProto == config.ProtoNaive {
		a.editor.engineIndex = 1
	} else {
		a.editor.engineIndex = 0
	}
	if newProto != config.ProtoVLESS && a.editor.networkIndex >= 3 {
		a.editor.networkIndex = 0
	}
	if oldProto == config.ProtoVLESS && newProto == config.ProtoVMess {
		if a.editor.securityIndex == 2 {
			a.editor.vmessSecIndex = 1
		} else {
			a.editor.vmessSecIndex = 0
		}
	} else if oldProto == config.ProtoVMess && newProto == config.ProtoVLESS {
		if a.editor.vmessSecIndex == 1 {
			a.editor.securityIndex = 2
		} else if a.editor.securityIndex == 2 {
			a.editor.securityIndex = 0
		}
	}
	switch newProto {
	case config.ProtoVMess:
		if oldProto != config.ProtoVMess {
			a.editor.method = ""
			a.editor.vmessMethod = "auto"
		}
	case config.ProtoShadowsocks:
		if oldProto != config.ProtoShadowsocks || strings.TrimSpace(a.editor.method) == "" {
			a.editor.method = "2022-blake3-aes-128-gcm"
		}
	}
	if (newProto == config.ProtoVLESS || (newProto == config.ProtoVMess && a.editor.vmessSecIndex == 0)) && strings.TrimSpace(a.editor.fingerprint) == "" {
		a.editor.fingerprint = "chrome"
	}
	a.syncEditorSignals()
}

func (a *app) renderALPNField(key string) {
	inp := labeledCombobox(
		key,
		func() string { return a.catalogTracked().AlpnLabel() },
		func() string { return a.catalogTracked().AlpnDropdownLabel() },
		a.sig.editorALPN,
		&a.editor.alpnInputEl,
		func() string { return a.catalogTracked().AlpnPlaceholder() },
		func() []comboboxOption {
			cat := a.catalogTracked()
			return []comboboxOption{
				{Value: "", Label: cat.AlpnAutoOption()},
				{Value: "http/1.1", Label: "http/1.1"},
				{Value: "h2", Label: "h2"},
				{Value: "h2, http/1.1", Label: "h2, http/1.1"},
				{Value: "h3", Label: "h3"},
				{Value: "h3, h2, http/1.1", Label: "h3, h2, http/1.1"},
			}
		},
		func(val string) {
			a.editor.alpnInput = val
			bumpRev(a.sig.editorRev)
		},
	)
	inp.OnChange(func() {
		a.editor.alpnInput = a.sig.editorALPN.Peek()
		bumpRev(a.sig.editorRev)
	})
}

func (a *app) renderFingerprintField(key string) {
	opts := []comboboxOption{
		{Value: "chrome", Label: "chrome"},
		{Value: "firefox", Label: "firefox"},
		{Value: "edge", Label: "edge"},
		{Value: "safari", Label: "safari"},
		{Value: "ios", Label: "ios"},
		{Value: "android", Label: "android"},
		{Value: "random", Label: "random"},
		{Value: "randomized", Label: "randomized"},
		{Value: "360", Label: "360"},
		{Value: "qq", Label: "qq"},
	}
	inp := labeledCombobox(
		key,
		func() string { return a.catalogTracked().FingerprintLabel() },
		func() string { return a.catalogTracked().FingerprintDropdownLabel() },
		a.sig.editorFingerprint,
		&a.editor.fingerprintInputEl,
		func() string { return a.catalogTracked().FingerprintPlaceholder() },
		func() []comboboxOption { return opts },
		func(val string) {
			a.editor.fingerprint = val
			bumpRev(a.sig.editorRev)
		},
	)
	inp.OnChange(func() {
		a.editor.fingerprint = a.sig.editorFingerprint.Peek()
		bumpRev(a.sig.editorRev)
	})
}

func (a *app) renderEditorServerPortRow(keyPrefix, portPlaceholder string) {
	ui.Box().Key("editor-srv-port-" + keyPrefix).Style(s.Columns(s.Tracks(s.Fr(3), s.Fr(1))), s.Gap(10)).Children(func() {
		labeledInput("inp-"+keyPrefix+"-server", func() string { return a.catalogTracked().ServerLabel() }, a.sig.editorServer, "example.com").
			OnChange(func() { a.editor.server = a.sig.editorServer.Peek() })
		labeledInput("inp-"+keyPrefix+"-port", func() string { return a.catalogTracked().ServerPortLabel() }, a.sig.editorServerPort, portPlaceholder).
			OnChange(func() { a.editor.serverPort = a.sig.editorServerPort.Peek() })
	})
}

func (a *app) renderEditorBasicTab(protoFn func() config.Protocol) {
	ui.Column().Style(s.Gap(12)).Children(func() {
		a.renderEditorIdentityCard()
		a.renderEditorProtocolEngineCard(protoFn)
		ui.DynamicOn(protoFn, func(proto config.Protocol) {
			a.renderEditorConnectionCard(proto)
			if proto != config.ProtoWARP {
				a.renderEditorChainedWarpCard(proto)
			}
		})
	})
}

func (a *app) renderEditorIdentityCard() {
	editorSectionCard(func() {
		ui.Box().Key("editor-identity-grid").Style(s.Columns(s.Repeat(2, s.Fr(1))), s.Gap(10)).Children(func() {
			labeledInput("inp-name", func() string { return a.catalogTracked().NodeNameLabel() }, a.sig.editorName, "HK-01").
				OnChange(func() { a.editor.name = a.sig.editorName.Peek() })
			labeledInput("inp-tags", func() string { return a.catalogTracked().TagsLabel() }, a.sig.editorTags, func() string { return a.catalogTracked().TagsHint() }).
				OnChange(func() { a.editor.tagsInput = a.sig.editorTags.Peek() })
		})
		ui.Box().Style(s.Width(s.Fill), s.Padding(8, 0, 0, 0), s.BorderWidth(1, 0, 0, 0), s.BorderColor(pal.borderSubtle)).Children(func() {
			switchRow("editor-autostart", func() string { return a.catalogTracked().EditorAutoStartDesc() }, a.sig.editorAutoStart, func() {
				a.editor.autoStart = a.sig.editorAutoStart.Peek()
			})
		})
	})
}

func (a *app) renderEditorProtocolEngineCard(protoFn func() config.Protocol) {
	editorSectionCard(func() {
		// Protocol Type
		ui.Row().Style(s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(10)).Children(func() {
			ui.Text(func() string { return a.catalogTracked().ProtocolLabel() }).
				Style(s.FontSize(12), s.FontWeight(s.Semibold), s.TextColor(pal.text), s.NoWrap(true))
			ui.Select(a.sig.editorProtoName, editorProtocolNames).
				Key("inp-proto-select").
				Label(func() string { return a.catalogTracked().ProtocolLabel() }).
				Style(s.Width(220)).
				OnChange(func() {
					chosen := a.sig.editorProtoName.Peek()
					a.editor.protoName = chosen
					for i, name := range editorProtocolNames {
						if name == chosen {
							oldProto := editorProtocols[a.editor.protoIndex]
							a.editor.protoIndex = i
							if oldProto != editorProtocols[i] {
								a.syncEditorFieldsForProtocolSwitch(oldProto, editorProtocols[i])
							} else {
								bumpRev(a.sig.editorRev)
							}
							break
						}
					}
				})
		})

		// Execution Engine
		ui.Row().Style(s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(10)).Children(func() {
			ui.Column().Style(s.Gap(2), s.MinWidth(0), s.Shrink(1)).Children(func() {
				ui.Text(func() string { return a.catalogTracked().EngineLabel() }).
					Style(s.FontSize(12), s.FontWeight(s.Semibold), s.TextColor(pal.text))
				ui.Text(func() string {
					cat := a.catalogTracked()
					switch protoFn() {
					case config.ProtoNaive:
						return cat.CoreNaiveDesc()
					case config.ProtoHysteria2, config.ProtoTUIC:
						return cat.EditorEngineFixedDesc()
					case config.ProtoSOCKS5, config.ProtoHTTP:
						return cat.EditorEngineExternalDesc()
					case config.ProtoWARP:
						return cat.EditorEngineWarpDesc()
					default:
						return cat.EditorEngineSwitchDesc()
					}
				}).Style(s.FontSize(11), s.TextColor(pal.textDim), s.SingleLine(true), s.Ellipsis("…"))
			})

			ui.DynamicOn(protoFn, func(proto config.Protocol) {
				switch proto {
				case config.ProtoNaive:
					tagPill(func() string { return a.catalogTracked().EngineSidecarNaive() }, pal.textMuted, pal.elevated)
				case config.ProtoVLESS, config.ProtoVMess, config.ProtoTrojan, config.ProtoShadowsocks:
					compactSegmentedOptions(a.sig.editorEngineIdx, []segmentedOption{
						{LabelFn: func() string { return a.catalogTracked().EngineSingBox() }},
						{LabelFn: func() string { return a.catalogTracked().EngineSidecarXray() }},
					}, func() {
						a.editor.engineIndex = a.sig.editorEngineIdx.Peek()
						bumpRev(a.sig.editorRev)
					}).Key("editor-xray-engine")
				case config.ProtoHysteria2, config.ProtoTUIC, config.ProtoWARP:
					tagPill(func() string { return a.catalogTracked().EngineSingBoxOnly() }, pal.textMuted, pal.elevated)
				case config.ProtoSOCKS5, config.ProtoHTTP:
					tagPill(func() string { return a.catalogTracked().NodeKindExternal() }, pal.textMuted, pal.elevated)
				}
			})
		})

		// Sidecar Loopback Configuration
		ui.Show(func() bool {
			proto := protoFn()
			hasSidecar := proto == config.ProtoNaive || proto == config.ProtoVLESS || proto == config.ProtoVMess || proto == config.ProtoTrojan || proto == config.ProtoShadowsocks
			return a.sig.editorEngineIdx.Get() == 1 && hasSidecar
		}, func() {
			ui.Column().Style(
				s.Gap(6), s.Padding(10, 0, 0, 0),
				s.BorderWidth(1, 0, 0, 0), s.BorderColor(pal.borderSubtle),
			).Children(func() {
				switchRow("inp-auto-loopback", func() string { return a.catalogTracked().AutoLoopbackPortLabel() }, a.sig.editorAutoLoopback, func() {
					a.editor.autoLoopback = a.sig.editorAutoLoopback.Peek()
				})
				ui.Text(func() string { return a.catalogTracked().AutoLoopbackPortShortDesc() }).
					Style(s.FontSize(11), s.TextColor(pal.textDim))
				ui.Show(func() bool { return !a.sig.editorAutoLoopback.Get() }, func() {
					labeledInput("inp-listen", func() string { return a.catalogTracked().ListenPortLabel() }, a.sig.editorListen, "socks://127.0.0.1:1080").
						OnChange(func() { a.editor.listenInput = a.sig.editorListen.Peek() })
				})
			})
		})
	})
}

func (a *app) renderEditorConnectionCard(proto config.Protocol) {
	editorSectionCard(func() {
		ui.Text(func() string {
			cat := a.catalogTracked()
			if proto == config.ProtoWARP {
				return cat.EditorGroupWarpTransport()
			}
			return cat.EditorGroupConnection()
		}).Style(s.FontSize(11), s.FontWeight(s.Bold), s.TextColor(pal.textDim))

		switch proto {
		case config.ProtoNaive:
			ui.Column().Style(s.Gap(4)).Children(func() {
				labeledInput("inp-proxy", func() string { return a.catalogTracked().ProxyURILabel() }, a.sig.editorProxy, func() string { return a.catalogTracked().ProxyURIHint() }).
					OnChange(func() { a.editor.proxyInput = a.sig.editorProxy.Peek() })
				ui.Text(func() string { return a.catalogTracked().EditorProxyHintFull() }).
					Style(s.FontSize(11), s.TextColor(pal.textDim))
			})
			labeledInput("inp-concurrency-basic", func() string { return a.catalogTracked().EditorConcurrencyLabel() }, a.sig.editorConcurrency, "1").
				OnChange(func() { a.editor.concurrencyStr = a.sig.editorConcurrency.Peek() })
			switchRow("inp-nopq-basic", func() string { return a.catalogTracked().EditorNoPQLabel() }, a.sig.editorNoPQ, func() {
				a.editor.noPostQuantum = a.sig.editorNoPQ.Peek()
			})

		case config.ProtoVLESS:
			a.renderEditorServerPortRow("vless", "443")
			labeledInput("inp-vless-uuid", func() string { return a.catalogTracked().UuidLabel() }, a.sig.editorUUID, "a1b2c3d4-e5f6-7890-abcd-ef1234567890").
				OnChange(func() { a.editor.uuid = a.sig.editorUUID.Peek() })

			ui.Column().Style(s.Gap(8), s.Padding(8, 0, 0, 0), s.BorderWidth(1, 0, 0, 0), s.BorderColor(pal.borderSubtle)).Children(func() {
				ui.Row().Style(s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(10)).Children(func() {
					ui.Text(func() string { return a.catalogTracked().SecurityLabel() }).Style(s.FontSize(12), s.FontWeight(s.Medium), s.TextColor(pal.text))
					compactSegmentedControl(a.sig.editorSecIdx, []string{"TLS", "REALITY", "None"}, func() {
						a.editor.securityIndex = a.sig.editorSecIdx.Peek()
					}).Key("inp-vless-sec")
				})

				ui.Show(func() bool { return a.sig.editorSecIdx.Get() == 1 }, func() {
					labeledInput("inp-vless-pbk", func() string { return a.catalogTracked().PublicKeyLabel() }, a.sig.editorPublicKey, "publicKey...").
						OnChange(func() { a.editor.publicKey = a.sig.editorPublicKey.Peek() })
					ui.Box().Key("editor-vless-reality-grid").Style(s.Columns(s.Repeat(2, s.Fr(1))), s.Gap(10)).Children(func() {
						labeledInput("inp-vless-sid", func() string { return a.catalogTracked().ShortIDLabel() }, a.sig.editorShortID, "shortId").
							OnChange(func() { a.editor.shortID = a.sig.editorShortID.Peek() })
						labeledInput("inp-vless-spx", func() string { return a.catalogTracked().SpiderXLabel() }, a.sig.editorSpiderX, "/").
							OnChange(func() { a.editor.spiderX = a.sig.editorSpiderX.Peek() })
					})
				})

				ui.Row().Style(s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(10)).Children(func() {
					ui.Text(func() string { return a.catalogTracked().FlowLabel() }).Style(s.FontSize(12), s.FontWeight(s.Medium), s.TextColor(pal.text))
					compactSegmentedControl(a.sig.editorFlowIdx, []string{"xtls-rprx-vision", "None"}, func() {
						a.editor.flowIndex = a.sig.editorFlowIdx.Peek()
					}).Key("inp-vless-flow")
				})

				ui.Show(func() bool { return a.sig.editorSecIdx.Get() != 2 }, func() {
					ui.Box().Key("editor-vless-tls-grid").Style(s.Columns(s.Repeat(2, s.Fr(1))), s.Gap(10)).Children(func() {
						labeledInput("inp-vless-sni", func() string { return a.catalogTracked().SniLabel() }, a.sig.editorSNI, "domain.com").
							OnChange(func() { a.editor.sni = a.sig.editorSNI.Peek() })
						a.renderFingerprintField("inp-vless-fp")
					})
				})
				ui.Show(func() bool { return a.sig.editorSecIdx.Get() == 0 }, func() {
					a.renderALPNField("inp-vless-alpn")
				})

				ui.Row().Style(s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(10)).Children(func() {
					ui.Text(func() string { return a.catalogTracked().NetworkLabel() }).Style(s.FontSize(12), s.FontWeight(s.Medium), s.TextColor(pal.text))
					compactSegmentedControl(a.sig.editorNetIdx, []string{"tcp", "ws", "grpc", "xhttp"}, func() {
						a.editor.networkIndex = a.sig.editorNetIdx.Peek()
					}).Key("inp-vless-net")
				})

				ui.Show(func() bool {
					n := a.sig.editorNetIdx.Get()
					return n == 1 || n == 3
				}, func() {
					ui.Box().Key("editor-vless-ws-grid").Style(s.Columns(s.Repeat(2, s.Fr(1))), s.Gap(10)).Children(func() {
						labeledInput("inp-vless-path", func() string { return a.catalogTracked().PathLabel() }, a.sig.editorPath, "/").
							OnChange(func() { a.editor.path = a.sig.editorPath.Peek() })
						labeledInput("inp-vless-host", func() string { return a.catalogTracked().HostHeaderLabel() }, a.sig.editorHost, "").
							OnChange(func() { a.editor.host = a.sig.editorHost.Peek() })
					})
				})
				ui.Show(func() bool { return a.sig.editorNetIdx.Get() == 2 }, func() {
					labeledInput("inp-vless-service", func() string { return a.catalogTracked().ServiceNameLabel() }, a.sig.editorServiceName, "GunService").
						OnChange(func() { a.editor.serviceName = a.sig.editorServiceName.Peek() })
				})
			})

		case config.ProtoVMess:
			a.renderEditorServerPortRow("vmess", "443")
			labeledInput("inp-vmess-uuid", func() string { return a.catalogTracked().UuidLabel() }, a.sig.editorUUID, "a1b2c3d4-e5f6-7890-abcd-ef1234567890").
				OnChange(func() { a.editor.uuid = a.sig.editorUUID.Peek() })
			ui.Row().Style(s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(10)).Children(func() {
				ui.Text(func() string { return a.catalogTracked().VmessMethodLabel() }).Style(s.FontSize(12), s.FontWeight(s.Medium), s.TextColor(pal.text), s.NoWrap(true))
				ui.Select(a.sig.editorVMessMethod, vmessCipherOptions).
					Key("inp-vmess-method").
					Label(func() string { return a.catalogTracked().VmessMethodLabel() }).
					Style(s.Width(220)).
					OnChange(func() { a.editor.vmessMethod = a.sig.editorVMessMethod.Peek() })
			})

			ui.Column().Style(s.Gap(8), s.Padding(8, 0, 0, 0), s.BorderWidth(1, 0, 0, 0), s.BorderColor(pal.borderSubtle)).Children(func() {
				ui.Row().Style(s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(10)).Children(func() {
					ui.Text(func() string { return a.catalogTracked().SecurityLabel() }).Style(s.FontSize(12), s.FontWeight(s.Medium), s.TextColor(pal.text))
					compactSegmentedControl(a.sig.editorVMessSecIdx, []string{"TLS", "None"}, func() {
						a.editor.vmessSecIndex = a.sig.editorVMessSecIdx.Peek()
						if a.editor.vmessSecIndex == 0 && strings.TrimSpace(a.editor.fingerprint) == "" {
							a.editor.fingerprint = "chrome"
							a.sig.editorFingerprint.Set("chrome")
						}
					}).Key("inp-vmess-sec")
				})
				ui.Show(func() bool { return a.sig.editorVMessSecIdx.Get() == 0 }, func() {
					ui.Box().Key("editor-vmess-tls-grid").Style(s.Columns(s.Repeat(2, s.Fr(1))), s.Gap(10)).Children(func() {
						labeledInput("inp-vmess-sni", func() string { return a.catalogTracked().SniLabel() }, a.sig.editorSNI, "domain.com").
							OnChange(func() { a.editor.sni = a.sig.editorSNI.Peek() })
						a.renderFingerprintField("inp-vmess-fp")
					})
					a.renderALPNField("inp-vmess-alpn")
				})
				ui.Row().Style(s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(10)).Children(func() {
					ui.Text(func() string { return a.catalogTracked().NetworkLabel() }).Style(s.FontSize(12), s.FontWeight(s.Medium), s.TextColor(pal.text))
					compactSegmentedControl(a.sig.editorNetIdx, []string{"tcp", "ws", "grpc"}, func() {
						a.editor.networkIndex = a.sig.editorNetIdx.Peek()
					}).Key("inp-vmess-net")
				})
				ui.Show(func() bool { return a.sig.editorNetIdx.Get() == 1 }, func() {
					ui.Box().Key("editor-vmess-ws-grid").Style(s.Columns(s.Repeat(2, s.Fr(1))), s.Gap(10)).Children(func() {
						labeledInput("inp-vmess-path", func() string { return a.catalogTracked().PathLabel() }, a.sig.editorPath, "/").
							OnChange(func() { a.editor.path = a.sig.editorPath.Peek() })
						labeledInput("inp-vmess-host", func() string { return a.catalogTracked().HostHeaderLabel() }, a.sig.editorHost, "").
							OnChange(func() { a.editor.host = a.sig.editorHost.Peek() })
					})
				})
				ui.Show(func() bool { return a.sig.editorNetIdx.Get() == 2 }, func() {
					labeledInput("inp-vmess-service", func() string { return a.catalogTracked().ServiceNameLabel() }, a.sig.editorServiceName, "").
						OnChange(func() { a.editor.serviceName = a.sig.editorServiceName.Peek() })
				})
			})

		case config.ProtoTrojan:
			a.renderEditorServerPortRow("trojan", "443")
			ui.Box().Key("editor-trojan-grid").Style(s.Columns(s.Repeat(2, s.Fr(1))), s.Gap(10)).Children(func() {
				labeledInput("inp-trojan-password", func() string { return a.catalogTracked().PasswordLabel() }, a.sig.editorPassword, "password").
					OnChange(func() { a.editor.password = a.sig.editorPassword.Peek() })
				labeledInput("inp-trojan-sni", func() string { return a.catalogTracked().SniLabel() }, a.sig.editorSNI, "domain.com").
					OnChange(func() { a.editor.sni = a.sig.editorSNI.Peek() })
			})
			a.renderALPNField("inp-trojan-alpn")

		case config.ProtoShadowsocks:
			a.renderEditorServerPortRow("ss", "8388")
			ui.Box().Key("editor-ss-grid").Style(s.Columns(s.Repeat(2, s.Fr(1))), s.Gap(10)).Children(func() {
				labeledInput("inp-ss-password", func() string { return a.catalogTracked().PasswordLabel() }, a.sig.editorPassword, "password").
					OnChange(func() { a.editor.password = a.sig.editorPassword.Peek() })
				labeledInput("inp-ss-method", func() string { return a.catalogTracked().SsMethodLabel() }, a.sig.editorMethod, "2022-blake3-aes-128-gcm").
					OnChange(func() { a.editor.method = a.sig.editorMethod.Peek() })
			})

		case config.ProtoHysteria2:
			a.renderEditorServerPortRow("hy2", "443")
			labeledInput("inp-hy2-password", func() string { return a.catalogTracked().PasswordLabel() }, a.sig.editorPassword, "password / user:password").
				OnChange(func() { a.editor.password = a.sig.editorPassword.Peek() })
			ui.Box().Key("editor-hy2-grid").Style(s.Columns(s.Repeat(2, s.Fr(1))), s.Gap(10)).Children(func() {
				labeledInput("inp-hy2-sni", func() string { return a.catalogTracked().SniLabel() }, a.sig.editorSNI, "domain.com").
					OnChange(func() { a.editor.sni = a.sig.editorSNI.Peek() })
				labeledInput("inp-hy2-cc", func() string { return a.catalogTracked().CongestionCtlLabel() }, a.sig.editorCongestionCtl, "bbr").
					OnChange(func() { a.editor.congestionCtl = a.sig.editorCongestionCtl.Peek() })
			})
			ui.Box().Key("editor-hy2-bw-grid").Style(s.Columns(s.Repeat(2, s.Fr(1))), s.Gap(10)).Children(func() {
				labeledInput("inp-hy2-down-mbps", func() string { return a.catalogTracked().DownMbpsLabel() }, a.sig.editorDownMbps, "Mbps").
					OnChange(func() { a.editor.downMbps = a.sig.editorDownMbps.Peek() })
				labeledInput("inp-hy2-up-mbps", func() string { return a.catalogTracked().UpMbpsLabel() }, a.sig.editorUpMbps, "Mbps").
					OnChange(func() { a.editor.upMbps = a.sig.editorUpMbps.Peek() })
			})

		case config.ProtoTUIC:
			a.renderEditorServerPortRow("tuic", "443")
			labeledInput("inp-tuic-uuid", func() string { return a.catalogTracked().UuidLabel() }, a.sig.editorUUID, "uuid").
				OnChange(func() { a.editor.uuid = a.sig.editorUUID.Peek() })
			ui.Box().Key("editor-tuic-grid").Style(s.Columns(s.Repeat(2, s.Fr(1))), s.Gap(10)).Children(func() {
				labeledInput("inp-tuic-password", func() string { return a.catalogTracked().PasswordLabel() }, a.sig.editorPassword, "password").
					OnChange(func() { a.editor.password = a.sig.editorPassword.Peek() })
				labeledInput("inp-tuic-sni", func() string { return a.catalogTracked().SniLabel() }, a.sig.editorSNI, "domain.com").
					OnChange(func() { a.editor.sni = a.sig.editorSNI.Peek() })
			})
			switchRow("inp-tuic-zerortt", func() string { return a.catalogTracked().ZeroRTTLabel() }, a.sig.editorZeroRTT, func() {
				a.editor.zeroRTT = a.sig.editorZeroRTT.Peek()
			})

		case config.ProtoSOCKS5, config.ProtoHTTP:
			labeledInput("inp-external-uri", func() string { return a.catalogTracked().ExternalURILabel() }, a.sig.editorExternalURI, func() string { return a.catalogTracked().ExternalURIHint() }).
				OnChange(func() { a.editor.externalURI = a.sig.editorExternalURI.Peek() })

		case config.ProtoWARP:
			ui.Column().Style(s.Gap(6)).Children(func() {
				ui.Row().Style(s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(10)).Children(func() {
					ui.Text(func() string { return a.catalogTracked().CloudflareWarpTransport() }).Style(s.FontSize(12), s.FontWeight(s.Medium), s.TextColor(pal.text))
					compactSegmentedControl(a.sig.editorWarpModeIdx, []string{"MASQUE", "WireGuard"}, func() {
						a.editor.warpModeIndex = a.sig.editorWarpModeIdx.Peek()
					}).Key("inp-warp-direct-transport")
				})
				a.renderWarpTransportGuide("editor-warp-direct", a.sig.editorWarpModeIdx.Get, true)
			})
			ui.Show(func() bool { return a.sig.editorWarpModeIdx.Get() == 0 }, func() {
				ui.Column().Style(s.Gap(4), s.Padding(10), s.Radius(8), s.Background(pal.surface), s.BorderWidth(1), s.BorderColor(pal.borderSubtle)).Children(func() {
					switchRow("inp-warp-direct-prefer-h2", func() string { return a.catalogTracked().CloudflareWarpPreferH2() }, a.sig.editorWarpMasqueH2, func() {
						a.editor.warpMasquePreferH2 = a.sig.editorWarpMasqueH2.Peek()
					})
					ui.Text(func() string { return a.catalogTracked().CloudflareWarpPreferH2Desc() }).Style(s.FontSize(11), s.TextColor(pal.textMuted), s.LineHeight(1.35))
				})
			})
			labeledInput("inp-warp-direct-endpoint", func() string { return a.catalogTracked().CloudflareWarpCleanEndpoint() }, a.sig.editorWarpEndpoint, func() string { return a.catalogTracked().CloudflareWarpCleanEndpointPlaceholder() }).
				OnChange(func() { a.editor.warpEndpoint = a.sig.editorWarpEndpoint.Peek() })
		}
	})
}

func (a *app) renderEditorChainedWarpCard(proto config.Protocol) {
	editorSectionCard(func() {
		switchRow("inp-enable-warp-toggle", func() string { return a.catalogTracked().NodeEditorEnableWarp() }, a.sig.editorEnableWARP, func() {
			on := a.sig.editorEnableWARP.Peek()
			a.editor.enableWARP = on
			if on {
				if proto == config.ProtoNaive || proto == config.ProtoHTTP || a.state.Cloudflare.EffectiveChainedMode() == warp.ModeMASQUE {
					a.editor.warpModeIndex = 0
					a.sig.editorWarpModeIdx.Set(0)
				} else {
					a.editor.warpModeIndex = 1
					a.sig.editorWarpModeIdx.Set(1)
				}
			}
			bumpRev(a.sig.editorRev)
		})
		ui.Text(func() string { return a.catalogTracked().NodeEditorEnableWarpDesc() }).
			Style(s.FontSize(11), s.TextColor(pal.textDim), s.LineHeight(1.35))

		ui.Show(a.sig.editorEnableWARP.Get, func() {
			ui.Column().Style(s.Gap(8), s.Padding(10, 0, 0, 0), s.BorderWidth(1, 0, 0, 0), s.BorderColor(pal.borderSubtle)).Children(func() {
				if proto == config.ProtoNaive || proto == config.ProtoHTTP {
					ui.Row().Style(s.Gap(6), s.Padding(8, 10, 8, 10), s.Radius(6), s.Background(pal.accentBg)).Children(func() {
						ui.Text(func() string { return a.catalogTracked().NodeEditorWarpNaiveNotice() }).
							Style(s.FontSize(11), s.TextColor(pal.accentText), s.LineHeight(1.35))
					})
				} else {
					ui.Column().Style(s.Gap(6)).Children(func() {
						ui.Row().Style(s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(10)).Children(func() {
							ui.Text(func() string { return a.catalogTracked().CloudflareWarpChainedTransport() }).
								Style(s.FontSize(12), s.FontWeight(s.Medium), s.TextColor(pal.text))
							compactSegmentedControl(a.sig.editorWarpModeIdx, []string{"MASQUE", "WireGuard"}, func() {
								a.editor.warpModeIndex = a.sig.editorWarpModeIdx.Peek()
							}).Key("inp-warp-chained-transport")
						})
						a.renderWarpTransportGuide("editor-warp-chained", a.sig.editorWarpModeIdx.Get, true)
					})

					ui.Show(func() bool { return a.sig.editorWarpModeIdx.Get() == 0 }, func() {
						ui.Column().Style(s.Gap(4), s.Padding(10), s.Radius(8), s.Background(pal.surface), s.BorderWidth(1), s.BorderColor(pal.borderSubtle)).Children(func() {
							switchRow("inp-warp-chained-prefer-h2", func() string { return a.catalogTracked().CloudflareWarpPreferH2() }, a.sig.editorWarpMasqueH2, func() {
								a.editor.warpMasquePreferH2 = a.sig.editorWarpMasqueH2.Peek()
							})
							ui.Text(func() string { return a.catalogTracked().CloudflareWarpPreferH2Desc() }).
								Style(s.FontSize(11), s.TextColor(pal.textMuted), s.LineHeight(1.35))
						})
					})
				}

				labeledInput("inp-warp-chained-endpoint", func() string { return a.catalogTracked().CloudflareWarpCleanEndpoint() }, a.sig.editorWarpEndpoint, func() string { return a.catalogTracked().CloudflareWarpChainedEndpointPlaceholder() }).
					OnChange(func() { a.editor.warpEndpoint = a.sig.editorWarpEndpoint.Peek() })
			})
		})
	})
}

func (a *app) renderEditorAdvancedTab(protoFn func() config.Protocol) {
	ui.Column().Style(s.Gap(12)).Children(func() {
		ui.Show(func() bool {
			return protoFn() == config.ProtoWARP || a.sig.editorEnableWARP.Get()
		}, func() {
			editorSectionCard(func() {
				ui.Text(func() string { return a.catalogTracked().EditorGroupWarpTransport() }).
					Style(s.FontSize(11), s.FontWeight(s.Bold), s.TextColor(pal.textDim))
				labeledInput("inp-warp-privkey-adv", func() string { return a.catalogTracked().WarpCustomPrivKeyLabel() }, a.sig.editorWarpPrivKey, func() string { return a.catalogTracked().WarpCustomPrivKeyHint() }).
					OnChange(func() { a.editor.warpPrivateKey = a.sig.editorWarpPrivKey.Peek() })
				ui.Box().Key("editor-warp-ips-grid").Style(s.Columns(s.Repeat(2, s.Fr(1))), s.Gap(10)).Children(func() {
					labeledInput("inp-warp-ipv4-adv", func() string { return a.catalogTracked().WarpCustomIPv4Label() }, a.sig.editorWarpIPv4, "172.16.0.2/32").
						OnChange(func() { a.editor.warpIPv4 = a.sig.editorWarpIPv4.Peek() })
					labeledInput("inp-warp-ipv6-adv", func() string { return a.catalogTracked().WarpCustomIPv6Label() }, a.sig.editorWarpIPv6, "2606:4700:110:8a36::2/128").
						OnChange(func() { a.editor.warpIPv6 = a.sig.editorWarpIPv6.Peek() })
				})
			})
		})

		editorSectionCard(func() {
			ui.Text(func() string { return a.catalogTracked().EditorGroupAdvanced() }).
				Style(s.FontSize(11), s.FontWeight(s.Bold), s.TextColor(pal.textDim))

			ui.Column().Style(s.Gap(6)).Children(func() {
				ui.Row().Style(s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(10)).Children(func() {
					ui.Text(func() string { return a.catalogTracked().NodeIPv6CapabilityLabel() }).
						Style(s.FontSize(12), s.FontWeight(s.Medium), s.TextColor(pal.text))
					compactSegmentedOptions(a.sig.editorIPv6ModeIdx, []segmentedOption{
						{LabelFn: func() string { return a.catalogTracked().NodeIPv6ModeAuto() }},
						{LabelFn: func() string { return a.catalogTracked().NodeIPv6ModeSupported() }},
						{LabelFn: func() string { return a.catalogTracked().NodeIPv6ModeUnsupported() }},
					}, func() {
						a.editor.ipv6ModeIndex = a.sig.editorIPv6ModeIdx.Peek()
					}).Key("inp-node-ipv6-mode")
				})
				ui.Text(func() string { return a.catalogTracked().NodeIPv6EditorHint() }).
					Style(s.FontSize(11), s.TextColor(pal.textDim), s.LineHeight(1.35))
			})

			ui.Box().Style(s.Width(s.Fill), s.Height(1), s.Background(pal.borderSubtle))

			ui.Show(func() bool { return protoFn() == config.ProtoNaive }, func() {
				ui.Box().Key("editor-naive-timeouts-grid").Style(s.Columns(s.Repeat(2, s.Fr(1))), s.Gap(10)).Children(func() {
					labeledInput("inp-tunnel-timeout", func() string { return a.catalogTracked().EditorTunnelTimeoutLabel() }, a.sig.editorTunnelTimeout, "").
						OnChange(func() { a.editor.tunnelTimeout = a.sig.editorTunnelTimeout.Peek() })
					labeledInput("inp-idle-timeout", func() string { return a.catalogTracked().EditorIdleTimeoutLabel() }, a.sig.editorIdleTimeout, "").
						OnChange(func() { a.editor.idleTimeout = a.sig.editorIdleTimeout.Peek() })
				})
				labeledInput("inp-extra-headers", func() string { return a.catalogTracked().EditorExtraHeadersLabel() }, a.sig.editorExtraHeaders, "Header1: Value1").
					OnChange(func() { a.editor.extraHeaders = a.sig.editorExtraHeaders.Peek() })
				ui.Box().Key("editor-naive-rules-grid").Style(s.Columns(s.Repeat(2, s.Fr(1))), s.Gap(10)).Children(func() {
					labeledInput("inp-host-rules", func() string { return a.catalogTracked().EditorHostRulesLabel() }, a.sig.editorHostRules, "MAP example.com 1.2.3.4").
						OnChange(func() { a.editor.hostRules = a.sig.editorHostRules.Peek() })
					labeledInput("inp-resolver-range", func() string { return a.catalogTracked().EditorResolverRangeLabel() }, a.sig.editorResolverRange, "100.64.0.0/10").
						OnChange(func() { a.editor.resolverRange = a.sig.editorResolverRange.Peek() })
				})
				switchRow("inp-enable-log", func() string { return a.catalogTracked().EditorEnableLogLabel() }, a.sig.editorEnableLog, func() {
					a.editor.enableLog = a.sig.editorEnableLog.Peek()
				})
				labeledInput("inp-log-file", func() string { return a.catalogTracked().EditorLogFileLabel() }, a.sig.editorLogFile, func() string { return a.catalogTracked().EditorLogFileHint() }).
					OnChange(func() { a.editor.logFile = a.sig.editorLogFile.Peek() })
				ui.Box().Key("editor-naive-logs-grid").Style(s.Columns(s.Repeat(2, s.Fr(1))), s.Gap(10)).Children(func() {
					labeledInput("inp-net-log", func() string { return a.catalogTracked().EditorNetLogLabel() }, a.sig.editorLogNetLog, "").
						OnChange(func() { a.editor.logNetLog = a.sig.editorLogNetLog.Peek() })
					labeledInput("inp-ssl-key-log", func() string { return a.catalogTracked().EditorSSLKeyLogLabel() }, a.sig.editorSSLKeyLog, "").
						OnChange(func() { a.editor.sslKeyLogFile = a.sig.editorSSLKeyLog.Peek() })
				})
				labeledInput("inp-extra-json", func() string { return a.catalogTracked().EditorExtraJSONLabel() }, a.sig.editorExtraJSON, `{"padding": true}`).
					OnChange(func() { a.editor.extraJSON = a.sig.editorExtraJSON.Peek() })
			})

			ui.Show(func() bool { return protoFn() != config.ProtoNaive }, func() {
				labeledInput("inp-concurrency-adv", func() string { return a.catalogTracked().EditorConcurrencyLabel() }, a.sig.editorConcurrency, "1").
					OnChange(func() { a.editor.concurrencyStr = a.sig.editorConcurrency.Peek() })
				switchRow("inp-nopq-adv", func() string { return a.catalogTracked().EditorNoPQLabel() }, a.sig.editorNoPQ, func() {
					a.editor.noPostQuantum = a.sig.editorNoPQ.Peek()
				})

				ui.Show(func() bool { return a.sig.editorEngineIdx.Get() == 1 }, func() {
					ui.Column().Style(s.Gap(8), s.Padding(8, 0, 0, 0), s.BorderWidth(1, 0, 0, 0), s.BorderColor(pal.borderSubtle)).Children(func() {
						switchRow("inp-enable-log", func() string { return a.catalogTracked().EditorEnableLogLabel() }, a.sig.editorEnableLog, func() {
							a.editor.enableLog = a.sig.editorEnableLog.Peek()
						})
						labeledInput("inp-log-file", func() string { return a.catalogTracked().EditorLogFileLabel() }, a.sig.editorLogFile, func() string { return a.catalogTracked().EditorLogFileHint() }).
							OnChange(func() { a.editor.logFile = a.sig.editorLogFile.Peek() })
					})
				})

				ui.Column().Style(s.Gap(4), s.Padding(8, 0, 0, 0), s.BorderWidth(1, 0, 0, 0), s.BorderColor(pal.borderSubtle)).Children(func() {
					labeledInput("inp-extra-json", func() string { return a.catalogTracked().EditorExtraJSONLabel() }, a.sig.editorExtraJSON, `{"mux": {"enabled": true}}`).
						OnChange(func() { a.editor.extraJSON = a.sig.editorExtraJSON.Peek() })
					ui.Text(func() string { return a.catalogTracked().EditorAdvancedCoreCustomDesc() }).
						Style(s.FontSize(11), s.TextColor(pal.textDim), s.LineHeight(1.35))
				})
			})
		})
	})
}

func (a *app) renderEditorPreviewTab() {
	type previewState struct {
		err         error
		isSidecar   bool
		v2rayURI    string
		shareURI    string
		jsonTitle   string
		rawJSON     string
		copiedToast string
	}
	previewMemo := ui.NewMemoFunc(func() previewState {
		_ = a.sig.editorRev.Get()
		cat := a.catalogTracked()
		svc, err := a.buildServiceFromEditor()
		if err != nil {
			return previewState{err: err}
		}
		jsonTitle, _ := nodeCoreJSONMeta(cat, svc)
		rawJSON, copiedToast := buildNodeCoreConfigJSON(cat, svc)
		return previewState{
			isSidecar:   svc.EffectiveEngine() == config.EngineSidecar,
			v2rayURI:    svc.V2rayNSocksURI(),
			shareURI:    svc.ShareURI(),
			jsonTitle:   jsonTitle,
			rawJSON:     rawJSON,
			copiedToast: copiedToast,
		}
	}, nil)

	ui.Show(func() bool { return previewMemo.Get().err != nil }, func() {
		ui.Row().Style(
			s.PaddingX(12), s.PaddingY(10), s.Radius(8),
			s.Background(pal.redBg), s.BorderWidth(1), s.BorderColor(pal.red.Alpha(0.24)),
		).Children(func() {
			ui.Text(func() string {
				err := previewMemo.Get().err
				if err == nil {
					return ""
				}
				return a.catalogTracked().ConfigValidationFailed(err.Error())
			}).Style(s.FontSize(12), s.TextColor(pal.redText))
		})
	})

	ui.Show(func() bool { return previewMemo.Get().err == nil }, func() {
		ui.Column().Style(s.Gap(12)).Children(func() {
			ui.Show(func() bool { return previewMemo.Get().isSidecar }, func() {
				editorSectionCard(func() {
					ui.Row().Style(s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
						ui.Text(func() string { return a.catalogTracked().PreviewLocalLink() }).
							Style(s.FontSize(11), s.FontWeight(s.Semibold), s.TextColor(pal.textMuted))
						subtleActionChip(iconCopy, func() string { return a.catalogTracked().BtnCopy() }, false).
							Key("preview-copy-local").
							OnClick(func() {
								a.writeClipboard(previewMemo.Peek().v2rayURI, a.catalog().CopiedLocalLink())
							})
					})
					ui.Box().Style(s.Padding(8), s.Radius(6), s.Background(pal.codeBg), s.BorderWidth(1), s.BorderColor(pal.borderSubtle)).Children(func() {
						ui.Text(func() string { return previewMemo.Get().v2rayURI }).
							Style(s.Font("monospace"), s.FontSize(11), s.FontWeight(s.Medium), s.TextColor(pal.accent), s.LineHeight(1.35))
					})
				})
			})

			ui.Show(func() bool { return previewMemo.Get().shareURI != "" }, func() {
				editorSectionCard(func() {
					ui.Row().Style(s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
						ui.Text(func() string { return a.catalogTracked().PreviewNaiveShareLink() }).
							Style(s.FontSize(11), s.FontWeight(s.Semibold), s.TextColor(pal.textMuted))
						subtleActionChip(iconCopy, func() string { return a.catalogTracked().BtnCopy() }, false).
							Key("preview-copy-share").
							OnClick(func() {
								a.writeClipboard(previewMemo.Peek().shareURI, a.catalog().CopiedNaiveShareLink())
							})
					})
					ui.Box().Style(s.Padding(8), s.Radius(6), s.Background(pal.codeBg), s.BorderWidth(1), s.BorderColor(pal.borderSubtle)).Children(func() {
						ui.Text(func() string { return previewMemo.Get().shareURI }).
							Style(s.Font("monospace"), s.FontSize(11), s.TextColor(pal.text), s.LineHeight(1.35))
					})
				})
			})

			editorSectionCard(func() {
				ui.Row().Style(s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
					ui.Text(func() string { return previewMemo.Get().jsonTitle }).
						Style(s.FontSize(11), s.FontWeight(s.Semibold), s.TextColor(pal.textMuted), s.SingleLine(true), s.Ellipsis("…"), s.Shrink(1), s.MinWidth(0))
					subtleActionChip(iconCopy, func() string { return a.catalogTracked().BtnCopyJSON() }, false).
						Key("preview-copy-core-json").
						OnClick(func() {
							st := previewMemo.Peek()
							a.writeClipboard(st.rawJSON, st.copiedToast)
						})
				})
				ui.Box().Style(s.Padding(8), s.Radius(6), s.Background(pal.codeBg), s.BorderWidth(1), s.BorderColor(pal.borderSubtle)).Children(func() {
					ui.Text(func() string { return previewMemo.Get().rawJSON }).
						Style(s.Font("monospace"), s.FontSize(11), s.TextColor(pal.text), s.LineHeight(1.35))
				})
			})
		})
	})
}

func (a *app) saveEditorService() {
	svc, err := a.buildServiceFromEditor()
	if err != nil {
		a.editor.errText = err.Error()
		a.syncEditorSignals()
		return
	}
	var shouldRestart bool
	if a.editor.isNew {
		a.insertNewServices(svc)
		a.toast(a.catalog().ToastServiceCreated(svc.Name))
	} else {
		var prevIPv6Mode string
		for i := range a.state.Services {
			if a.state.Services[i].ID == svc.ID {
				prevIPv6Mode = a.state.Services[i].EffectiveIPv6Mode()
				svc.Pinned = a.state.Services[i].Pinned
				a.state.Services[i] = svc
				break
			}
		}
		if prevIPv6Mode != svc.EffectiveIPv6Mode() && a.tracker != nil {
			a.tracker.SetIPv6Capability(svc.ID, telemetry.IPv6Unknown)
		}
		a.refreshServicesSnapshot()
		st := a.mgr.StatusOf(svc.ID).State
		if st == runner.StateRunning || st == runner.StateStarting {
			shouldRestart = true
			a.toast(a.catalog().ToastServiceUpdatedRestarted(svc.Name))
		} else {
			a.toast(a.catalog().ToastServiceUpdated(svc.Name))
		}
	}
	a.saveState()
	if shouldRestart {
		go func(sv config.Service) {
			_ = a.mgr.Start(sv)
		}(svc)
	}
	a.rebuildTrayMenu()
	returnID := ""
	if a.editor.returnToDrawer && !a.editor.isNew {
		returnID = svc.ID
	}
	a.editor.open = false
	a.editor.errText = ""
	a.editor.returnToDrawer = false
	a.syncEditorSignals()
	if returnID != "" {
		a.setActiveNodeDrawerID(returnID)
	}
}

// Import Dialog
func (a *app) openImportDialog() {
	clip := strings.TrimSpace(a.readClipboard())
	a.importDlg.open = true
	a.importDlg.errText = ""
	if clip != "" {
		a.importDlg.rawInput = clip
	}
	a.syncImportDialogSignals()
}

func (a *app) renderImportDialog() {
	ui.Watch(a.sig.importDlgOpen.Get, func(open, _ bool) {
		a.importDlg.open = open
		if !open {
			a.importDlg.errText = ""
			if a.sig.importDlgErr.Peek() != "" {
				a.sig.importDlgErr.Set("")
			}
		}
	})

	dsModalDialog("import-dialog", a.sig.importDlgOpen, 540, func() {
		ui.Text(func() string { return a.catalogTracked().ImportTitle() }).
			Style(s.FontSize(dsFontDialogTitle), s.FontWeight(s.Bold), s.TextColor(pal.text))
		ui.Text(func() string { return a.catalogTracked().ImportDesc() }).
			Style(s.FontSize(dsFontBody), s.TextColor(pal.textMuted))

		ui.Show(func() bool { return a.sig.importDlgErr.Get() != "" }, func() {
			ui.Row().Key("import-error-row").Style(
				s.Align(s.Center), s.Justify(s.SpaceBetween),
				s.PaddingX(dsSpaceLG), s.PaddingY(dsSpaceMD), s.Radius(dsRadiusMD),
				s.Background(pal.redBg), s.BorderWidth(1), s.BorderColor(pal.red.Alpha(0.24)),
			).Children(func() {
				ui.Text(a.sig.importDlgErr).Style(s.FontSize(dsFontBody), s.TextColor(pal.redText), s.Grow(1))
				ui.ButtonBase().
					Key("btn-copy-import-error").
					Label("btn-copy-import-error").
					Tooltip(func() string { return a.catalogTracked().ActionCopyError() }).
					Style(
						s.Padding(2, 6, 2, 6), s.Radius(dsRadiusXS),
						s.Background(pal.card), s.BorderWidth(1), s.BorderColor(pal.borderSubtle),
					).
					OnClick(func() {
						a.writeClipboard(a.sig.importDlgErr.Peek(), a.catalog().ToastErrorCopied())
					}).
					Children(func() {
						ui.Text(func() string { return a.catalogTracked().BtnCopy() }).
							Style(s.FontSize(dsFontMicro), s.TextColor(pal.textDim))
					})
			})
		})

		labeledTextArea(
			"import-raw-input",
			func() string { return a.catalogTracked().ImportTitle() },
			a.sig.importDlgRawInput,
			"https://user:pass@example.com#Node-1\nnaive+https://user:pass@example.com:443?security=tls&sni=sni.example.com#Node-2\nsocks5://1.2.3.4:1080",
			5, 10,
		).OnChange(func() {
			a.importDlg.rawInput = a.sig.importDlgRawInput.Peek()
		})

		ui.Row().Style(s.Align(s.Center), s.Justify(s.SpaceBetween), s.Padding(6, 0, 0, 0)).Children(func() {
			actionChip(iconPaste, func() string { return a.catalogTracked().ImportClipboard() }, false).
				Key("import-read-clip").
				OnClick(func() {
					clip := strings.TrimSpace(a.readClipboard())
					a.importDlg.rawInput = clip
					a.sig.importDlgRawInput.Set(clip)
				})

			ui.Row().Style(s.Align(s.Center), s.Gap(dsSpaceMD)).Children(func() {
				quietToolbarButton(nil, func() string { return a.catalogTracked().Cancel() }, false).
					Key("import-cancel").
					OnClick(func() {
						a.importDlg.open = false
						a.importDlg.errText = ""
						a.syncImportDialogSignals()
					})
				primaryPillButton(nil, func() string { return a.catalogTracked().ImportBtn() }, pal.accent, false).
					Key("import-confirm").
					OnClick(func() { a.confirmImportDialog() })
			})
		})
	})
}

func (a *app) confirmImportDialog() {
	used := make(map[int]bool)
	for _, svc := range a.state.Services {
		for _, l := range svc.Listens {
			if p, err := config.ParseListenURI(l); err == nil && p.Port > 0 {
				used[p.Port] = true
			}
		}
	}
	allocPort := func() int {
		for port := 1080; port < 20000; port++ {
			if !used[port] {
				used[port] = true
				return port
			}
		}
		return 1080
	}

	svcs, err := config.ParseImports(a.importDlg.rawInput, allocPort)
	if err != nil {
		a.importDlg.errText = err.Error()
		a.syncImportDialogSignals()
		return
	}
	for i := range svcs {
		if err := svcs[i].Validate(); err != nil {
			a.importDlg.errText = a.catalog().ConfigValidationFailed(fmt.Sprintf("%s: %v", svcs[i].Name, err))
			a.syncImportDialogSignals()
			return
		}
	}

	for i := range svcs {
		svcs[i].ID = a.generateServiceID()
	}
	a.insertNewServices(svcs...)
	a.importDlg.open = false
	a.importDlg.errText = ""
	a.importDlg.rawInput = ""
	a.syncImportDialogSignals()
	a.saveState()
	a.rebuildTrayMenu()

	if len(svcs) == 1 {
		a.toast(a.catalog().ToastImportSingle(svcs[0].Name))
	} else {
		a.toast(a.catalog().ToastImportMultiple(len(svcs)))
	}
}

// Delete Confirmation Dialog
func (a *app) openDeleteServiceDialog(svc config.Service) {
	a.deleteDlg.open = true
	a.deleteDlg.svcID = svc.ID
	a.deleteDlg.svcName = svc.Name
	a.syncDeleteDialogSignals()
}

func (a *app) renderDeleteDialog() {
	ui.Watch(a.sig.deleteDlgOpen.Get, func(open, _ bool) {
		a.deleteDlg.open = open
	})

	dsModalDialog("delete-dialog", a.sig.deleteDlgOpen, 400, func() {
		ui.Text(func() string { return a.catalogTracked().DeleteTitle() }).
			Style(s.FontSize(dsFontDialogTitle), s.FontWeight(s.Bold), s.TextColor(pal.text))
		ui.Text(func() string {
			_ = a.sig.deleteDlgRev.Get()
			cat := a.catalogTracked()
			if a.deleteDlg.svcName != "" {
				return fmt.Sprintf("「%s」: %s", a.deleteDlg.svcName, cat.DeleteConfirmMsg())
			}
			return cat.DeleteConfirmMsg()
		}).Style(s.FontSize(dsFontSectionTitle), s.TextColor(pal.textMuted))

		ui.Row().Style(s.Align(s.Center), s.Justify(s.End), s.Gap(dsSpaceMD), s.Padding(6, 0, 0, 0)).Children(func() {
			quietToolbarButton(nil, func() string { return a.catalogTracked().Cancel() }, false).
				Key("delete-cancel").
				OnClick(func() {
					a.deleteDlg.open = false
					a.syncDeleteDialogSignals()
				})
			primaryPillButton(iconTrash, func() string { return a.catalogTracked().ActionDelete() }, pal.redFill, false).
				Key("delete-confirm").
				OnClick(func() { a.confirmDeleteService() })
		})
	})
}

func (a *app) confirmDeleteService() {
	id := a.deleteDlg.svcID
	name := a.deleteDlg.svcName
	a.deleteDlg.open = false
	a.syncDeleteDialogSignals()
	if id == "" {
		return
	}
	a.mgr.Remove(id)
	filtered := make([]config.Service, 0, len(a.state.Services))
	for _, svc := range a.state.Services {
		if svc.ID != id {
			filtered = append(filtered, svc)
		}
	}
	a.state.Services = filtered
	delete(a.expandedLogs, id)
	if a.openNodeMenuID == id {
		a.setOpenNodeMenuID("")
	}
	if a.activeNodeDrawerID == id {
		a.setActiveNodeDrawerID("")
	}
	if a.activeLogDrawerID == id {
		a.setActiveLogDrawerID("")
	}
	a.saveState()
	a.rebuildTrayMenu()
	a.toast(a.catalog().ToastServiceDeleted(name))
}

package app

import (
	"context"
	"fmt"
	"reflect"
	"strconv"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"naive-client/internal/config"
	"naive-client/internal/runner"
	"naive-client/internal/telemetry"
	"naive-client/internal/uikit"
	"naive-client/internal/warp"
	"naive-client/locales"
)

var vmessCipherOptions = []string{
	"auto",
	"aes-128-gcm",
	"chacha20-poly1305",
	"zero",
	"none",
	"aes-128-cfb",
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
	m := a.editor.meta.Peek()
	goBack := returnToDetails && m.ReturnToDrawer && !m.IsNew && m.SvcID != ""
	a.editor.close()
	if goBack {
		a.setActiveNodeDrawerID(m.SvcID)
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

	tcpOnlyWarp := svc.IsTCPOnlyProxy()
	warpModeIdx := 1 // Chained proxy+WARP defaults to WireGuard
	if svc.IsCompanionWarp() {
		if parent, ok := a.findService(svc.DetourServiceID); ok && parent.IsTCPOnlyProxy() {
			tcpOnlyWarp = true
			warpModeIdx = 0
		} else if a.state.Cloudflare.EffectiveChainedMode() == warp.ModeMASQUE {
			warpModeIdx = 0
		}
	} else if proto == config.ProtoWARP {
		warpModeIdx = 0 // Direct/local WARP defaults to MASQUE
		if a.state.Cloudflare.EffectiveDirectMode() == warp.ModeWireGuard {
			warpModeIdx = 1
		}
	} else if tcpOnlyWarp || a.state.Cloudflare.EffectiveChainedMode() == warp.ModeMASQUE {
		warpModeIdx = 0
	}
	warpMasquePreferH2 := a.state.Cloudflare.MasquePreferH2
	if tcpOnlyWarp {
		warpMasquePreferH2 = true
	}
	warpEndpoint := ""
	warpPrivKey := ""
	warpIPv4 := ""
	warpIPv6 := ""
	if svc.WARPConfig != nil {
		if !tcpOnlyWarp {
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

	udpModeIdx := 0
	switch svc.EffectiveUDPMode() {
	case config.UDPModeSupported:
		udpModeIdx = 1
	case config.UDPModeUnsupported:
		udpModeIdx = 2
	}

	var editorTags []string
	for _, t := range svc.Tags {
		addTag(&editorTags, t)
	}

	a.editor.load(editorSeed{
		Meta: editorMeta{
			IsNew:           isNew,
			ReturnToDrawer:  returnToDrawer,
			SvcID:           svc.ID,
			DetourServiceID: svc.DetourServiceID,
		},
		Tab:                0,
		Name:               svc.Name,
		AutoStart:          svc.AutoStart,
		Tags:               editorTags,
		ProtoIndex:         protoIdx,
		EngineIndex:        engineIdx,
		AutoLoopback:       autoLoop,
		ListenInput:        listens,
		ProxyInput:         proxies,
		Server:             svc.Server,
		ServerPort:         serverPortStr,
		UUID:               svc.UUID,
		Password:           svc.Password,
		SecurityIndex:      secIdx,
		VMessSecIndex:      vmessSecIdx,
		SNI:                svc.SNI,
		ALPNInput:          strings.Join(svc.ALPN, ", "),
		Fingerprint:        fingerprint,
		PublicKey:          svc.PublicKey,
		ShortID:            svc.ShortID,
		SpiderX:            svc.SpiderX,
		FlowIndex:          flowIdx,
		NetworkIndex:       netIdx,
		Path:               svc.Path,
		Host:               svc.Host,
		ServiceName:        serviceName,
		Method:             method,
		VMessMethod:        vmessMethod,
		CongestionCtl:      congestion,
		UpMbps:             upMbps,
		DownMbps:           downMbps,
		ZeroRTT:            svc.ZeroRTTHandshake,
		ExternalURI:        svc.ExternalURI,
		EnableWARP:         svc.EnableWARP,
		SplitWarpNode:      svc.SplitWarpNode,
		WarpModeIndex:      warpModeIdx,
		WarpMasquePreferH2: warpMasquePreferH2,
		WarpEndpoint:       warpEndpoint,
		WarpPrivateKey:     warpPrivKey,
		WarpIPv4:           warpIPv4,
		WarpIPv6:           warpIPv6,
		IPv6ModeIndex:      ipv6ModeIdx,
		UDPModeIndex:       udpModeIdx,
		ConcurrencyStr:     conc,
		TunnelTimeout:      tunnel,
		IdleTimeout:        idle,
		ExtraHeaders:       strings.ReplaceAll(svc.ExtraHeaders, "\r\n", "\n"),
		HostRules:          svc.HostResolverRules,
		ResolverRange:      svc.ResolverRange,
		EnableLog:          svc.EnableLog,
		LogFile:            svc.LogFile,
		LogNetLog:          svc.LogNetLog,
		SSLKeyLogFile:      svc.SSLKeyLogFile,
		NoPostQuantum:      svc.NoPostQuantum,
		ExtraJSON:          svc.ExtraJSON,
	})
}

func (a *app) buildServiceFromEditor() (config.Service, error) {
	return a.buildServiceFromEditorWith(false)
}

func (a *app) buildServiceFromEditorWith(tracked bool) (config.Service, error) {
	ed := a.editor
	meta := readEditorSignal(ed.meta, tracked)
	proto := protocolAtIndex(readEditorSignal(ed.protoIndex, tracked))
	var tags []string
	for _, t := range readEditorSignal(ed.tags, tracked) {
		addTag(&tags, t)
	}
	if q := strings.TrimSpace(readEditorSignal(ed.tagsQuery, tracked)); q != "" {
		for _, pt := range parseCommaOrLines(q) {
			addTag(&tags, pt)
		}
	}

	engine := config.EngineSingBox
	if proto == config.ProtoNaive || readEditorSignal(ed.engineIndex, tracked) == 1 {
		engine = config.EngineSidecar
	}

	var listens []string
	listenInput := readEditorSignal(ed.listenInput, tracked)
	autoLoopback := readEditorSignal(ed.autoLoopback, tracked)
	if engine == config.EngineSidecar {
		if autoLoopback {
			listens = []string{"socks://127.0.0.1:0"}
		} else {
			listens = splitMultiValues(listenInput)
		}
	} else if strings.TrimSpace(listenInput) != "" && !autoLoopback {
		listens = splitMultiValues(listenInput)
	}

	attachWARP := func(svc *config.Service) {
		if readEditorSignal(ed.enableWARP, tracked) {
			transport := config.WarpTransportWireGuard
			preferH2 := readEditorSignal(ed.warpMasquePreferH2, tracked)
			if svc.IsTCPOnlyProxy() {
				transport = config.WarpTransportMasque
				preferH2 = true
			} else if readEditorSignal(ed.warpModeIndex, tracked) == 0 {
				transport = config.WarpTransportMasque
			}
			svc.EnableWARP = true
			svc.SplitWarpNode = readEditorSignal(ed.splitWarpNode, tracked)
			svc.WARPConfig = &config.WarpNodeConfig{
				Transport:      transport,
				MasquePreferH2: &preferH2,
				Endpoint:       strings.TrimSpace(readEditorSignal(ed.warpEndpoint, tracked)),
				PrivateKey:     strings.TrimSpace(readEditorSignal(ed.warpPrivateKey, tracked)),
				AddressIPv4:    strings.TrimSpace(readEditorSignal(ed.warpIPv4, tracked)),
				AddressIPv6:    strings.TrimSpace(readEditorSignal(ed.warpIPv6, tracked)),
			}
		}
	}

	name := strings.TrimSpace(readEditorSignal(ed.name, tracked))
	autoStart := readEditorSignal(ed.autoStart, tracked)
	ipv6Mode := ed.ipv6Mode(tracked)
	udpMode := ed.udpMode(tracked)

	if proto == config.ProtoWARP {
		transport := config.WarpTransportMasque
		if readEditorSignal(ed.warpModeIndex, tracked) == 1 {
			transport = config.WarpTransportWireGuard
		}
		preferH2 := readEditorSignal(ed.warpMasquePreferH2, tracked)
		if meta.DetourServiceID != "" {
			if parent, ok := a.findService(meta.DetourServiceID); ok && parent.IsTCPOnlyProxy() {
				transport = config.WarpTransportMasque
				preferH2 = true
			}
		}
		svc := config.Service{
			ID:              meta.SvcID,
			Name:            name,
			AutoStart:       autoStart,
			Protocol:        config.ProtoWARP,
			Engine:          config.EngineSingBox,
			DetourServiceID: meta.DetourServiceID,
			Tags:            tags,
			IPv6Mode:        ipv6Mode,
			UDPMode:         udpMode,
			WARPConfig: &config.WarpNodeConfig{
				Transport:      transport,
				MasquePreferH2: &preferH2,
				Endpoint:       strings.TrimSpace(readEditorSignal(ed.warpEndpoint, tracked)),
				PrivateKey:     strings.TrimSpace(readEditorSignal(ed.warpPrivateKey, tracked)),
				AddressIPv4:    strings.TrimSpace(readEditorSignal(ed.warpIPv4, tracked)),
				AddressIPv6:    strings.TrimSpace(readEditorSignal(ed.warpIPv6, tracked)),
			},
		}
		if err := svc.Validate(); err != nil {
			return svc, err
		}
		return svc, nil
	}

	if proto == config.ProtoSOCKS5 || proto == config.ProtoHTTP {
		svc := config.Service{
			ID:          meta.SvcID,
			Name:        name,
			AutoStart:   autoStart,
			Kind:        config.KindExternalProxy,
			Protocol:    proto,
			Engine:      config.EngineSingBox,
			Tags:        tags,
			ExternalURI: strings.TrimSpace(readEditorSignal(ed.externalURI, tracked)),
			IPv6Mode:    ipv6Mode,
			UDPMode:     udpMode,
		}
		attachWARP(&svc)
		if err := svc.Validate(); err != nil {
			return svc, err
		}
		return svc, nil
	}

	if proto == config.ProtoNaive {
		svc := config.Service{
			ID:                meta.SvcID,
			Name:              name,
			AutoStart:         autoStart,
			Kind:              config.KindManagedNaive,
			Protocol:          config.ProtoNaive,
			Engine:            engine,
			Tags:              tags,
			Listens:           listens,
			Proxies:           splitLinesNonEmpty(readEditorSignal(ed.proxyInput, tracked)),
			ExtraHeaders:      strings.TrimSpace(readEditorSignal(ed.extraHeaders, tracked)),
			HostResolverRules: strings.TrimSpace(readEditorSignal(ed.hostRules, tracked)),
			ResolverRange:     strings.TrimSpace(readEditorSignal(ed.resolverRange, tracked)),
			EnableLog:         readEditorSignal(ed.enableLog, tracked),
			LogFile:           strings.TrimSpace(readEditorSignal(ed.logFile, tracked)),
			LogNetLog:         strings.TrimSpace(readEditorSignal(ed.logNetLog, tracked)),
			SSLKeyLogFile:     strings.TrimSpace(readEditorSignal(ed.sslKeyLogFile, tracked)),
			NoPostQuantum:     readEditorSignal(ed.noPostQuantum, tracked),
			ExtraJSON:         strings.TrimSpace(readEditorSignal(ed.extraJSON, tracked)),
			IPv6Mode:          ipv6Mode,
			UDPMode:           udpMode,
		}
		if raw := strings.TrimSpace(readEditorSignal(ed.concurrencyStr, tracked)); raw != "" {
			if v, err := strconv.Atoi(raw); err == nil {
				svc.InsecureConcurrency = v
			}
		}
		if raw := strings.TrimSpace(readEditorSignal(ed.tunnelTimeout, tracked)); raw != "" {
			if v, err := strconv.Atoi(raw); err == nil {
				svc.TunnelTimeout = v
			}
		}
		if raw := strings.TrimSpace(readEditorSignal(ed.idleTimeout, tracked)); raw != "" {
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
	if pStr := strings.TrimSpace(readEditorSignal(ed.serverPort, tracked)); pStr != "" {
		if p, err := strconv.Atoi(pStr); err == nil && p > 0 && p <= 65535 {
			port = p
		}
	}

	sec := "tls"
	switch readEditorSignal(ed.securityIndex, tracked) {
	case 1:
		sec = "reality"
	case 2:
		sec = "none"
	}
	if proto == config.ProtoVMess {
		if readEditorSignal(ed.vmessSecIndex, tracked) == 1 {
			sec = "none"
		} else {
			sec = "tls"
		}
	}

	flow := ""
	if readEditorSignal(ed.flowIndex, tracked) == 0 && proto == config.ProtoVLESS {
		flow = "xtls-rprx-vision"
	}

	netType := "tcp"
	switch readEditorSignal(ed.networkIndex, tracked) {
	case 1:
		netType = "ws"
	case 2:
		netType = "grpc"
	case 3:
		if proto == config.ProtoVLESS {
			netType = "xhttp"
		}
	}

	method := strings.TrimSpace(readEditorSignal(ed.method, tracked))
	if proto == config.ProtoVMess {
		method = config.VMessSecurityOrAuto(readEditorSignal(ed.vmessMethod, tracked))
	}

	var alpn []string
	for _, part := range strings.Split(readEditorSignal(ed.alpnInput, tracked), ",") {
		if t := strings.TrimSpace(part); t != "" {
			alpn = append(alpn, t)
		}
	}

	sni := strings.TrimSpace(readEditorSignal(ed.sni, tracked))
	fingerprint := strings.TrimSpace(readEditorSignal(ed.fingerprint, tracked))
	path := strings.TrimSpace(readEditorSignal(ed.path, tracked))
	host := strings.TrimSpace(readEditorSignal(ed.host, tracked))
	serviceName := strings.TrimSpace(readEditorSignal(ed.serviceName, tracked))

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
		if tracked {
			cat = locales.Current()
		}
		var ok bool
		if upMbps, ok = parseOptionalNonNegInt(readEditorSignal(ed.upMbps, tracked)); !ok {
			return config.Service{}, fmt.Errorf("%s", cat.InvalidBandwidthMbps(cat.UpMbpsLabel()))
		}
		if downMbps, ok = parseOptionalNonNegInt(readEditorSignal(ed.downMbps, tracked)); !ok {
			return config.Service{}, fmt.Errorf("%s", cat.InvalidBandwidthMbps(cat.DownMbpsLabel()))
		}
	}

	svc := config.Service{
		ID:                   meta.SvcID,
		Name:                 name,
		AutoStart:            autoStart,
		Kind:                 config.KindManagedNaive,
		Protocol:             proto,
		Engine:               engine,
		Tags:                 tags,
		Listens:              listens,
		Server:               strings.TrimSpace(readEditorSignal(ed.server, tracked)),
		ServerPort:           port,
		UUID:                 strings.TrimSpace(readEditorSignal(ed.uuid, tracked)),
		Password:             strings.TrimSpace(readEditorSignal(ed.password, tracked)),
		Security:             sec,
		SNI:                  sni,
		ALPN:                 alpn,
		Fingerprint:          fingerprint,
		PublicKey:            strings.TrimSpace(readEditorSignal(ed.publicKey, tracked)),
		ShortID:              strings.TrimSpace(readEditorSignal(ed.shortID, tracked)),
		SpiderX:              strings.TrimSpace(readEditorSignal(ed.spiderX, tracked)),
		Flow:                 flow,
		Network:              netType,
		Path:                 path,
		Host:                 host,
		ServiceName:          serviceName,
		Method:               method,
		CongestionController: strings.TrimSpace(readEditorSignal(ed.congestionCtl, tracked)),
		UpMbps:               upMbps,
		DownMbps:             downMbps,
		ZeroRTTHandshake:     readEditorSignal(ed.zeroRTT, tracked),
		ExtraJSON:            strings.TrimSpace(readEditorSignal(ed.extraJSON, tracked)),
		IPv6Mode:             ipv6Mode,
		UDPMode:              udpMode,
	}
	if raw := strings.TrimSpace(readEditorSignal(ed.concurrencyStr, tracked)); raw != "" {
		if v, err := strconv.Atoi(raw); err == nil {
			svc.InsecureConcurrency = v
		}
	}
	svc.NoPostQuantum = readEditorSignal(ed.noPostQuantum, tracked)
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
	ui.Show(a.editor.open.Get, func() {
		ui.Overlay(func() {
			if a.editor.scroll == nil {
				a.editor.scroll = ui.NewScrollState()
			}

			dsDrawerShell(dsDrawerSpec{
				BackdropKey: "editor-drawer-backdrop",
				PanelKey:    "editor-drawer-panel",
				Modal:       true,
				OnDismiss:   func() { a.dismissEditorDrawer(false) },
			}, func() {
				dsDrawerHeader(func() {
					ui.Row().Style(s.Align(s.Center), s.Gap(dsSpaceSM), s.MinWidth(0), s.Shrink(1)).Children(func() {
						ui.Show(func() bool {
							m := a.editor.meta.Get()
							return m.ReturnToDrawer && !m.IsNew
						}, func() {
							quietRowIconButton(iconArrowLeft, locales.EditorBackToDetails, false, false).
								Key("editor-back-header").
								Tooltip(locales.EditorBackToDetails).
								OnClick(func() { a.dismissEditorDrawer(true) })
						})
						ui.Text(func() string {
							cat := locales.Current()
							if a.editor.meta.Get().IsNew {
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
						segmentedOptions(a.editor.tab, []segmentedOption{
							{LabelFn: locales.EditorTabBasic},
							{LabelFn: locales.EditorTabAdvanced},
							{LabelFn: locales.EditorTabPreview},
						}).Key("editor-tabs")

						quietRowIconButton(iconClose, locales.NodeDrawerClose, false, false).
							Key("editor-close").
							Tooltip(locales.NodeDrawerClose).
							OnClick(func() { a.dismissEditorDrawer(false) })
					})
				})

				dsDrawerErrorBanner(
					"editor-error-row", "btn-copy-editor-error",
					a.editor.errText.Get,
					locales.BtnCopy,
					locales.ActionCopyError,
					func() { a.writeClipboard(a.editor.errText.Peek(), a.catalog().ToastErrorCopied()) },
				)

				dsDrawerBody("editor-scroll", a.editor.scroll, func() {
					ui.DynamicOn(a.editor.tab.Get, func(tab int) {
						switch tab {
						case 0:
							a.renderEditorBasicTab(a.editor.protocolTracked)
						case 1:
							a.renderEditorAdvancedTab(a.editor.protocolTracked)
						case 2:
							a.renderEditorPreviewTab()
						}
					})
				})

				dsDrawerFooter(func() {
					ui.Show(func() bool {
						m := a.editor.meta.Get()
						return m.ReturnToDrawer && !m.IsNew
					}, func() {
						subtleActionChip(iconArrowLeft, locales.EditorBackToDetails, false).
							Key("editor-back-to-details").
							OnClick(func() { a.dismissEditorDrawer(true) })
					})
				}, func() {
					ui.Row().Style(s.Align(s.Center), s.Gap(dsSpaceMD), s.NoShrink(true)).Children(func() {
						ui.Button(locales.Cancel).
							Key("editor-cancel").
							Style(s.Height(dsHeightControl)).
							OnClick(func() { a.dismissEditorDrawer(false) })
						ui.PrimaryButton(func() string {
							cat := locales.Current()
							if a.editor.meta.Get().IsNew {
								return cat.EditorSaveCreate()
							}
							return cat.EditorSaveEdit()
						}).
							Key("editor-save").
							Style(s.Height(dsHeightControl)).
							OnClick(func() { a.saveEditorService() })
					})
				})
			})
		})
	})
}

func (a *app) syncEditorFieldsForProtocolSwitch(oldProto, newProto config.Protocol) {
	if newProto == config.ProtoNaive {
		a.editor.engineIndex.Set(1)
	} else {
		a.editor.engineIndex.Set(0)
	}
	if newProto != config.ProtoVLESS && a.editor.networkIndex.Peek() >= 3 {
		a.editor.networkIndex.Set(0)
	}
	if oldProto == config.ProtoVLESS && newProto == config.ProtoVMess {
		if a.editor.securityIndex.Peek() == 2 {
			a.editor.vmessSecIndex.Set(1)
		} else {
			a.editor.vmessSecIndex.Set(0)
		}
	} else if oldProto == config.ProtoVMess && newProto == config.ProtoVLESS {
		if a.editor.vmessSecIndex.Peek() == 1 {
			a.editor.securityIndex.Set(2)
		} else if a.editor.securityIndex.Peek() == 2 {
			a.editor.securityIndex.Set(0)
		}
	}
	switch newProto {
	case config.ProtoVMess:
		if oldProto != config.ProtoVMess {
			a.editor.method.Set("")
			a.editor.vmessMethod.Set("auto")
		}
	case config.ProtoShadowsocks:
		if oldProto != config.ProtoShadowsocks || strings.TrimSpace(a.editor.method.Peek()) == "" {
			a.editor.method.Set("2022-blake3-aes-128-gcm")
		}
	}
	if (newProto == config.ProtoVLESS || (newProto == config.ProtoVMess && a.editor.vmessSecIndex.Peek() == 0)) && strings.TrimSpace(a.editor.fingerprint.Peek()) == "" {
		a.editor.fingerprint.Set("chrome")
	}
}

func (a *app) renderALPNField(key string) {
	labeledCombobox(
		key,
		locales.AlpnLabel,
		locales.AlpnDropdownLabel,
		a.editor.alpnInput,
		locales.AlpnPlaceholder,
		func() []comboboxOption {
			cat := locales.Current()
			return []comboboxOption{
				{Value: "", Label: cat.AlpnAutoOption()},
				{Value: "http/1.1", Label: "http/1.1"},
				{Value: "h2", Label: "h2"},
				{Value: "h2, http/1.1", Label: "h2, http/1.1"},
				{Value: "h3", Label: "h3"},
				{Value: "h3, h2, http/1.1", Label: "h3, h2, http/1.1"},
			}
		},
		nil,
	)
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
	labeledCombobox(
		key,
		locales.FingerprintLabel,
		locales.FingerprintDropdownLabel,
		a.editor.fingerprint,
		locales.FingerprintPlaceholder,
		func() []comboboxOption { return opts },
		nil,
	)
}

func (a *app) renderEditorServerPortRow(keyPrefix, portPlaceholder string) {
	ui.Box().Key("editor-srv-port-"+keyPrefix).Style(s.Columns(s.Tracks(s.Fr(3), s.Fr(1))), s.Gap(10)).Children(func() {
		labeledInput("inp-"+keyPrefix+"-server", locales.ServerLabel, a.editor.server, "example.com")
		labeledInput("inp-"+keyPrefix+"-port", locales.ServerPortLabel, a.editor.serverPort, portPlaceholder)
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
		labeledInput("inp-name", locales.NodeNameLabel, a.editor.name, "HK-01")
		uikit.ChipsTagInput(uikit.ChipsTagInputProps{
			Key:         "inp-tags",
			Label:       locales.TagsLabel,
			Tags:        a.editor.tags,
			Query:       a.editor.tagsQuery,
			Placeholder: locales.TagsHint,
			Suggestions: func() []string {
				_ = a.sig.services.Get()
				_ = a.sig.routingRules.Get()
				_ = a.sig.routingFinal.Get()
				return a.allKnownNodeEditorTags()
			},
		})
		ui.Box().Style(s.Width(s.Fill), s.Padding(8, 0, 0, 0), s.BorderWidth(1, 0, 0, 0), s.BorderColor(pal.borderSubtle)).Children(func() {
			switchRow("editor-autostart", locales.EditorAutoStartDesc, a.editor.autoStart, nil)
		})
	})
}

func (a *app) renderEditorProtocolEngineCard(protoFn func() config.Protocol) {
	editorSectionCard(func() {
		ui.DynamicOn(a.editor.meta.Get, func(meta editorMeta) {
			isCompanion := !meta.IsNew && meta.DetourServiceID != ""
			if isCompanion {
				ui.Row().Style(s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(10)).Children(func() {
					ui.Text(locales.ProtocolLabel).
						Style(s.FontSize(12), s.FontWeight(s.Semibold), s.TextColor(pal.text), s.NoWrap(true))
					ui.Row().Style(s.Align(s.Center), s.Gap(6)).Children(func() {
						tagPill("Cloudflare WARP", pal.accentText, pal.accentBg)
						tagPill(locales.ChainedTag, pal.textMuted, pal.elevated)
					})
				})
				if parent, ok := a.findService(meta.DetourServiceID); ok {
					ui.Row().Style(s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(10)).Children(func() {
						ui.Row().Style(s.Align(s.Center), s.Gap(6), s.MinWidth(0), s.Shrink(1)).Children(func() {
							ui.Text(locales.CompanionWarpUpstreamLabel).
								Style(s.FontSize(12), s.FontWeight(s.Medium), s.TextColor(pal.textMuted), s.NoWrap(true))
							ui.Text(parent.Name).
								Style(s.FontSize(12), s.FontWeight(s.Semibold), s.TextColor(pal.text), s.SingleLine(true), s.Ellipsis("…"), s.Shrink(1), s.MinWidth(0))
						})
						subtleActionChip(iconEdit, locales.CompanionWarpEditUpstream, false).
							Key("editor-edit-upstream").
							OnClick(func() {
								a.openEditServiceDialog(parent)
							})
					})
				}
				ui.Text(locales.CompanionWarpEditorDesc).
					Style(s.FontSize(11), s.TextColor(pal.textDim), s.LineHeight(1.35))
			} else {
				// Protocol Type
				ui.Row().Style(s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(10)).Children(func() {
					ui.Text(locales.ProtocolLabel).
						Style(s.FontSize(12), s.FontWeight(s.Semibold), s.TextColor(pal.text), s.NoWrap(true))
					ui.Select(a.editor.protoName, editorProtocolNames).
						Key("inp-proto-select").
						Label(locales.ProtocolLabel).
						Style(s.Width(220)).
						OnChange(func() {
							chosen := a.editor.protoName.Peek()
							for i, name := range editorProtocolNames {
								if name == chosen {
									oldProto := a.editor.protocol()
									a.editor.protoIndex.Set(i)
									if oldProto != editorProtocols[i] {
										a.syncEditorFieldsForProtocolSwitch(oldProto, editorProtocols[i])
									}
									break
								}
							}
						})
				})
			}
		})

		// Execution Engine
		ui.Row().Style(s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(10)).Children(func() {
			ui.Column().Style(s.Gap(2), s.MinWidth(0), s.Shrink(1)).Children(func() {
				ui.Text(locales.EngineLabel).
					Style(s.FontSize(12), s.FontWeight(s.Semibold), s.TextColor(pal.text))
				ui.Text(func() string {
					cat := locales.Current()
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
					tagPill(locales.EngineSidecarNaive, pal.textMuted, pal.elevated)
				case config.ProtoVLESS, config.ProtoVMess, config.ProtoTrojan, config.ProtoShadowsocks:
					compactSegmentedOptions(a.editor.engineIndex, []segmentedOption{
						{LabelFn: locales.EngineSingBox},
						{LabelFn: locales.EngineSidecarXray},
					}).Key("editor-xray-engine")
				case config.ProtoHysteria2, config.ProtoTUIC, config.ProtoWARP:
					tagPill(locales.EngineSingBoxOnly, pal.textMuted, pal.elevated)
				case config.ProtoSOCKS5, config.ProtoHTTP:
					tagPill(locales.NodeKindExternal, pal.textMuted, pal.elevated)
				}
			})
		})

		// Sidecar Loopback Configuration
		ui.Show(func() bool {
			proto := protoFn()
			hasSidecar := proto == config.ProtoNaive || proto == config.ProtoVLESS || proto == config.ProtoVMess || proto == config.ProtoTrojan || proto == config.ProtoShadowsocks
			return a.editor.engineIndex.Get() == 1 && hasSidecar
		}, func() {
			ui.Column().Style(
				s.Gap(6), s.Padding(10, 0, 0, 0),
				s.BorderWidth(1, 0, 0, 0), s.BorderColor(pal.borderSubtle),
			).Children(func() {
				switchRow("inp-auto-loopback", locales.AutoLoopbackPortLabel, a.editor.autoLoopback, nil)
				ui.Text(locales.AutoLoopbackPortShortDesc).
					Style(s.FontSize(11), s.TextColor(pal.textDim))
				ui.Show(func() bool { return !a.editor.autoLoopback.Get() }, func() {
					labeledInput("inp-listen", locales.ListenPortLabel, a.editor.listenInput, "socks://127.0.0.1:1080")
				})
			})
		})
	})
}

func (a *app) renderEditorConnectionCard(proto config.Protocol) {
	editorSectionCard(func() {
		ui.Text(func() string {
			cat := locales.Current()
			if proto == config.ProtoWARP {
				return cat.EditorGroupWarpTransport()
			}
			return cat.EditorGroupConnection()
		}).Style(s.FontSize(11), s.FontWeight(s.Bold), s.TextColor(pal.textDim))

		switch proto {
		case config.ProtoNaive:
			ui.Column().Style(s.Gap(4)).Children(func() {
				labeledInput("inp-proxy", locales.ProxyURILabel, a.editor.proxyInput, locales.ProxyURIHint)
				ui.Text(locales.EditorProxyHintFull).
					Style(s.FontSize(11), s.TextColor(pal.textDim))
			})
			labeledInput("inp-concurrency-basic", locales.EditorConcurrencyLabel, a.editor.concurrencyStr, "1")
			switchRow("inp-nopq-basic", locales.EditorNoPQLabel, a.editor.noPostQuantum, nil)

		case config.ProtoVLESS:
			a.renderEditorServerPortRow("vless", "443")
			labeledInput("inp-vless-uuid", locales.UuidLabel, a.editor.uuid, "a1b2c3d4-e5f6-7890-abcd-ef1234567890")

			ui.Column().Style(s.Gap(8), s.Padding(8, 0, 0, 0), s.BorderWidth(1, 0, 0, 0), s.BorderColor(pal.borderSubtle)).Children(func() {
				ui.Row().Style(s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(10)).Children(func() {
					ui.Text(locales.SecurityLabel).Style(s.FontSize(12), s.FontWeight(s.Medium), s.TextColor(pal.text))
					compactSegmentedControl(a.editor.securityIndex, []string{"TLS", "REALITY", "None"}).Key("inp-vless-sec")
				})

				ui.Show(func() bool { return a.editor.securityIndex.Get() == 1 }, func() {
					labeledInput("inp-vless-pbk", locales.PublicKeyLabel, a.editor.publicKey, "publicKey...")
					ui.Box().Key("editor-vless-reality-grid").Style(s.Columns(s.Repeat(2, s.Fr(1))), s.Gap(10)).Children(func() {
						labeledInput("inp-vless-sid", locales.ShortIDLabel, a.editor.shortID, "shortId")
						labeledInput("inp-vless-spx", locales.SpiderXLabel, a.editor.spiderX, "/")
					})
				})

				ui.Row().Style(s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(10)).Children(func() {
					ui.Text(locales.FlowLabel).Style(s.FontSize(12), s.FontWeight(s.Medium), s.TextColor(pal.text))
					compactSegmentedControl(a.editor.flowIndex, []string{"xtls-rprx-vision", "None"}).Key("inp-vless-flow")
				})

				ui.Show(func() bool { return a.editor.securityIndex.Get() != 2 }, func() {
					ui.Box().Key("editor-vless-tls-grid").Style(s.Columns(s.Repeat(2, s.Fr(1))), s.Gap(10)).Children(func() {
						labeledInput("inp-vless-sni", locales.SniLabel, a.editor.sni, "domain.com")
						a.renderFingerprintField("inp-vless-fp")
					})
				})
				ui.Show(func() bool { return a.editor.securityIndex.Get() == 0 }, func() {
					a.renderALPNField("inp-vless-alpn")
				})

				ui.Row().Style(s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(10)).Children(func() {
					ui.Text(locales.NetworkLabel).Style(s.FontSize(12), s.FontWeight(s.Medium), s.TextColor(pal.text))
					compactSegmentedControl(a.editor.networkIndex, []string{"tcp", "ws", "grpc", "xhttp"}).Key("inp-vless-net")
				})

				ui.Show(func() bool {
					n := a.editor.networkIndex.Get()
					return n == 1 || n == 3
				}, func() {
					ui.Box().Key("editor-vless-ws-grid").Style(s.Columns(s.Repeat(2, s.Fr(1))), s.Gap(10)).Children(func() {
						labeledInput("inp-vless-path", locales.PathLabel, a.editor.path, "/")
						labeledInput("inp-vless-host", locales.HostHeaderLabel, a.editor.host, "")
					})
				})
				ui.Show(func() bool { return a.editor.networkIndex.Get() == 2 }, func() {
					labeledInput("inp-vless-service", locales.ServiceNameLabel, a.editor.serviceName, "GunService")
				})
			})

		case config.ProtoVMess:
			a.renderEditorServerPortRow("vmess", "443")
			labeledInput("inp-vmess-uuid", locales.UuidLabel, a.editor.uuid, "a1b2c3d4-e5f6-7890-abcd-ef1234567890")
			ui.Row().Style(s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(10)).Children(func() {
				ui.Text(locales.VmessMethodLabel).Style(s.FontSize(12), s.FontWeight(s.Medium), s.TextColor(pal.text), s.NoWrap(true))
				ui.Select(a.editor.vmessMethod, vmessCipherOptions).
					Key("inp-vmess-method").
					Label(locales.VmessMethodLabel).
					Style(s.Width(220))
			})

			ui.Column().Style(s.Gap(8), s.Padding(8, 0, 0, 0), s.BorderWidth(1, 0, 0, 0), s.BorderColor(pal.borderSubtle)).Children(func() {
				ui.Row().Style(s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(10)).Children(func() {
					ui.Text(locales.SecurityLabel).Style(s.FontSize(12), s.FontWeight(s.Medium), s.TextColor(pal.text))
					compactSegmentedControl(a.editor.vmessSecIndex, []string{"TLS", "None"}, func() {
						if a.editor.vmessSecIndex.Peek() == 0 && strings.TrimSpace(a.editor.fingerprint.Peek()) == "" {
							a.editor.fingerprint.Set("chrome")
						}
					}).Key("inp-vmess-sec")
				})
				ui.Show(func() bool { return a.editor.vmessSecIndex.Get() == 0 }, func() {
					ui.Box().Key("editor-vmess-tls-grid").Style(s.Columns(s.Repeat(2, s.Fr(1))), s.Gap(10)).Children(func() {
						labeledInput("inp-vmess-sni", locales.SniLabel, a.editor.sni, "domain.com")
						a.renderFingerprintField("inp-vmess-fp")
					})
					a.renderALPNField("inp-vmess-alpn")
				})
				ui.Row().Style(s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(10)).Children(func() {
					ui.Text(locales.NetworkLabel).Style(s.FontSize(12), s.FontWeight(s.Medium), s.TextColor(pal.text))
					compactSegmentedControl(a.editor.networkIndex, []string{"tcp", "ws", "grpc"}).Key("inp-vmess-net")
				})
				ui.Show(func() bool { return a.editor.networkIndex.Get() == 1 }, func() {
					ui.Box().Key("editor-vmess-ws-grid").Style(s.Columns(s.Repeat(2, s.Fr(1))), s.Gap(10)).Children(func() {
						labeledInput("inp-vmess-path", locales.PathLabel, a.editor.path, "/")
						labeledInput("inp-vmess-host", locales.HostHeaderLabel, a.editor.host, "")
					})
				})
				ui.Show(func() bool { return a.editor.networkIndex.Get() == 2 }, func() {
					labeledInput("inp-vmess-service", locales.ServiceNameLabel, a.editor.serviceName, "")
				})
			})

		case config.ProtoTrojan:
			a.renderEditorServerPortRow("trojan", "443")
			ui.Box().Key("editor-trojan-grid").Style(s.Columns(s.Repeat(2, s.Fr(1))), s.Gap(10)).Children(func() {
				labeledInput("inp-trojan-password", locales.PasswordLabel, a.editor.password, "password")
				labeledInput("inp-trojan-sni", locales.SniLabel, a.editor.sni, "domain.com")
			})
			a.renderALPNField("inp-trojan-alpn")

		case config.ProtoShadowsocks:
			a.renderEditorServerPortRow("ss", "8388")
			ui.Box().Key("editor-ss-grid").Style(s.Columns(s.Repeat(2, s.Fr(1))), s.Gap(10)).Children(func() {
				labeledInput("inp-ss-password", locales.PasswordLabel, a.editor.password, "password")
				labeledInput("inp-ss-method", locales.SsMethodLabel, a.editor.method, "2022-blake3-aes-128-gcm")
			})

		case config.ProtoHysteria2:
			a.renderEditorServerPortRow("hy2", "443")
			labeledInput("inp-hy2-password", locales.PasswordLabel, a.editor.password, "password / user:password")
			ui.Box().Key("editor-hy2-grid").Style(s.Columns(s.Repeat(2, s.Fr(1))), s.Gap(10)).Children(func() {
				labeledInput("inp-hy2-sni", locales.SniLabel, a.editor.sni, "domain.com")
				labeledInput("inp-hy2-cc", locales.CongestionCtlLabel, a.editor.congestionCtl, "bbr")
			})
			ui.Box().Key("editor-hy2-bw-grid").Style(s.Columns(s.Repeat(2, s.Fr(1))), s.Gap(10)).Children(func() {
				labeledInput("inp-hy2-down-mbps", locales.DownMbpsLabel, a.editor.downMbps, "Mbps")
				labeledInput("inp-hy2-up-mbps", locales.UpMbpsLabel, a.editor.upMbps, "Mbps")
			})

		case config.ProtoTUIC:
			a.renderEditorServerPortRow("tuic", "443")
			labeledInput("inp-tuic-uuid", locales.UuidLabel, a.editor.uuid, "uuid")
			ui.Box().Key("editor-tuic-grid").Style(s.Columns(s.Repeat(2, s.Fr(1))), s.Gap(10)).Children(func() {
				labeledInput("inp-tuic-password", locales.PasswordLabel, a.editor.password, "password")
				labeledInput("inp-tuic-sni", locales.SniLabel, a.editor.sni, "domain.com")
			})
			switchRow("inp-tuic-zerortt", locales.ZeroRTTLabel, a.editor.zeroRTT, nil)

		case config.ProtoSOCKS5, config.ProtoHTTP:
			labeledInput("inp-external-uri", locales.ExternalURILabel, a.editor.externalURI, locales.ExternalURIHint)

		case config.ProtoWARP:
			ui.DynamicOn(a.editor.meta.Get, func(meta editorMeta) {
				tcpOnlyCompanion := false
				if meta.DetourServiceID != "" {
					if parent, ok := a.findService(meta.DetourServiceID); ok && parent.IsTCPOnlyProxy() {
						tcpOnlyCompanion = true
					}
				}
				if tcpOnlyCompanion {
					ui.Row().Style(s.Gap(6), s.Padding(8, 10, 8, 10), s.Radius(6), s.Background(pal.accentBg)).Children(func() {
						ui.Text(locales.NodeEditorWarpNaiveNotice).
							Style(s.FontSize(11), s.TextColor(pal.accentText), s.LineHeight(1.35))
					})
				} else {
					ui.Column().Style(s.Gap(6)).Children(func() {
						ui.Row().Style(s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(10)).Children(func() {
							ui.Text(locales.CloudflareWarpTransport).Style(s.FontSize(12), s.FontWeight(s.Medium), s.TextColor(pal.text))
							compactSegmentedControl(a.editor.warpModeIndex, []string{"MASQUE", "WireGuard"}).Key("inp-warp-direct-transport")
						})
						a.renderWarpTransportGuide("editor-warp-direct", a.editor.warpModeIndex.Get, true)
					})
					ui.Show(func() bool { return a.editor.warpModeIndex.Get() == 0 }, func() {
						ui.Column().Style(s.Gap(4), s.Padding(10), s.Radius(8), s.Background(pal.surface), s.BorderWidth(1), s.BorderColor(pal.borderSubtle)).Children(func() {
							switchRow("inp-warp-direct-prefer-h2", locales.CloudflareWarpPreferH2, a.editor.warpMasquePreferH2, nil)
							ui.Text(locales.CloudflareWarpPreferH2Desc).Style(s.FontSize(11), s.TextColor(pal.textMuted), s.LineHeight(1.35))
						})
					})
				}
			})
			labeledInput("inp-warp-direct-endpoint", locales.CloudflareWarpCleanEndpoint, a.editor.warpEndpoint, locales.CloudflareWarpCleanEndpointPlaceholder)
		}
	})
}

func (a *app) renderEditorChainedWarpCard(proto config.Protocol) {
	editorSectionCard(func() {
		switchRow("inp-enable-warp-toggle", locales.NodeEditorEnableWarp, a.editor.enableWARP, func() {
			if a.editor.enableWARP.Peek() {
				if proto == config.ProtoNaive || proto == config.ProtoHTTP || a.state.Cloudflare.EffectiveChainedMode() == warp.ModeMASQUE {
					a.editor.warpModeIndex.Set(0)
				} else {
					a.editor.warpModeIndex.Set(1)
				}
			}
		})
		ui.Text(locales.NodeEditorEnableWarpDesc).
			Style(s.FontSize(11), s.TextColor(pal.textDim), s.LineHeight(1.35))

		ui.Show(a.editor.enableWARP.Get, func() {
			ui.Column().Style(s.Gap(8), s.Padding(10, 0, 0, 0), s.BorderWidth(1, 0, 0, 0), s.BorderColor(pal.borderSubtle)).Children(func() {
				switchRow("inp-warp-split-companion", locales.NodeEditorSplitWarpCompanion, a.editor.splitWarpNode, nil)
				ui.Text(locales.NodeEditorSplitWarpCompanionDesc).
					Style(s.FontSize(11), s.TextColor(pal.textDim), s.LineHeight(1.35))
				if proto == config.ProtoNaive || proto == config.ProtoHTTP {
					ui.Row().Style(s.Gap(6), s.Padding(8, 10, 8, 10), s.Radius(6), s.Background(pal.accentBg)).Children(func() {
						ui.Text(locales.NodeEditorWarpNaiveNotice).
							Style(s.FontSize(11), s.TextColor(pal.accentText), s.LineHeight(1.35))
					})
				} else {
					ui.Column().Style(s.Gap(6)).Children(func() {
						ui.Row().Style(s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(10)).Children(func() {
							ui.Text(locales.CloudflareWarpChainedTransport).
								Style(s.FontSize(12), s.FontWeight(s.Medium), s.TextColor(pal.text))
							compactSegmentedControl(a.editor.warpModeIndex, []string{"MASQUE", "WireGuard"}).Key("inp-warp-chained-transport")
						})
						a.renderWarpTransportGuide("editor-warp-chained", a.editor.warpModeIndex.Get, true)
					})

					ui.Show(func() bool { return a.editor.warpModeIndex.Get() == 0 }, func() {
						ui.Column().Style(s.Gap(4), s.Padding(10), s.Radius(8), s.Background(pal.surface), s.BorderWidth(1), s.BorderColor(pal.borderSubtle)).Children(func() {
							switchRow("inp-warp-chained-prefer-h2", locales.CloudflareWarpPreferH2, a.editor.warpMasquePreferH2, nil)
							ui.Text(locales.CloudflareWarpPreferH2Desc).
								Style(s.FontSize(11), s.TextColor(pal.textMuted), s.LineHeight(1.35))
						})
					})
				}

				labeledInput("inp-warp-chained-endpoint", locales.CloudflareWarpCleanEndpoint, a.editor.warpEndpoint, locales.CloudflareWarpChainedEndpointPlaceholder)
			})
		})
	})
}

func (a *app) renderEditorAdvancedTab(protoFn func() config.Protocol) {
	ui.Column().Style(s.Gap(12)).Children(func() {
		ui.Show(func() bool {
			return protoFn() == config.ProtoWARP || a.editor.enableWARP.Get()
		}, func() {
			editorSectionCard(func() {
				ui.Text(locales.EditorGroupWarpTransport).
					Style(s.FontSize(11), s.FontWeight(s.Bold), s.TextColor(pal.textDim))
				labeledInput("inp-warp-privkey-adv", locales.WarpCustomPrivKeyLabel, a.editor.warpPrivateKey, locales.WarpCustomPrivKeyHint)
				ui.Box().Key("editor-warp-ips-grid").Style(s.Columns(s.Repeat(2, s.Fr(1))), s.Gap(10)).Children(func() {
					labeledInput("inp-warp-ipv4-adv", locales.WarpCustomIPv4Label, a.editor.warpIPv4, "172.16.0.2/32")
					labeledInput("inp-warp-ipv6-adv", locales.WarpCustomIPv6Label, a.editor.warpIPv6, "2606:4700:110:8a36::2/128")
				})
			})
		})

		editorSectionCard(func() {
			ui.Text(locales.EditorGroupAdvanced).
				Style(s.FontSize(11), s.FontWeight(s.Bold), s.TextColor(pal.textDim))

			ui.Column().Style(s.Gap(6)).Children(func() {
				ui.Row().Style(s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(10)).Children(func() {
					ui.Text(locales.NodeIPv6CapabilityLabel).
						Style(s.FontSize(12), s.FontWeight(s.Medium), s.TextColor(pal.text))
					compactSegmentedOptions(a.editor.ipv6ModeIndex, []segmentedOption{
						{LabelFn: locales.NodeIPv6ModeAuto},
						{LabelFn: locales.NodeIPv6ModeSupported},
						{LabelFn: locales.NodeIPv6ModeUnsupported},
					}).Key("inp-node-ipv6-mode")
				})
				ui.Text(locales.NodeIPv6EditorHint).
					Style(s.FontSize(11), s.TextColor(pal.textDim), s.LineHeight(1.35))
			})

			ui.Box().Style(s.Width(s.Fill), s.Height(1), s.Background(pal.borderSubtle))

			ui.Column().Style(s.Gap(6)).Children(func() {
				isStaticTCPOnly := func() bool {
					p := protoFn()
					return (p == config.ProtoNaive || p == config.ProtoHTTP) && (!a.editor.enableWARP.Get() || a.editor.splitWarpNode.Get())
				}
				ui.Row().Style(s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(10)).Children(func() {
					ui.Text(locales.NodeUDPCapabilityLabel).
						Style(s.FontSize(12), s.FontWeight(s.Medium), s.TextColor(pal.text))
					ui.Show(isStaticTCPOnly, func() {
						ui.Text(locales.NodeUDPStatusUnsupported).
							Style(s.FontSize(12), s.FontWeight(s.Medium), s.TextColor(pal.amberText))
					}, func() {
						compactSegmentedOptions(a.editor.udpModeIndex, []segmentedOption{
							{LabelFn: locales.NodeUDPModeAuto},
							{LabelFn: locales.NodeUDPModeSupported},
							{LabelFn: locales.NodeUDPModeUnsupported},
						}).Key("inp-node-udp-mode")
					})
				})
				ui.Text(func() string {
					cat := locales.Current()
					if isStaticTCPOnly() {
						return cat.NodeUDPTCPOnlyLockedHint()
					}
					return cat.NodeUDPEditorHint()
				}).Style(s.FontSize(11), s.TextColor(pal.textDim), s.LineHeight(1.35))
			})

			ui.Box().Style(s.Width(s.Fill), s.Height(1), s.Background(pal.borderSubtle))

			ui.Show(func() bool { return protoFn() == config.ProtoNaive }, func() {
				ui.Box().Key("editor-naive-timeouts-grid").Style(s.Columns(s.Repeat(2, s.Fr(1))), s.Gap(10)).Children(func() {
					labeledInput("inp-tunnel-timeout", locales.EditorTunnelTimeoutLabel, a.editor.tunnelTimeout, "")
					labeledInput("inp-idle-timeout", locales.EditorIdleTimeoutLabel, a.editor.idleTimeout, "")
				})
				labeledInput("inp-extra-headers", locales.EditorExtraHeadersLabel, a.editor.extraHeaders, "Header1: Value1")
				ui.Box().Key("editor-naive-rules-grid").Style(s.Columns(s.Repeat(2, s.Fr(1))), s.Gap(10)).Children(func() {
					labeledInput("inp-host-rules", locales.EditorHostRulesLabel, a.editor.hostRules, "MAP example.com 1.2.3.4")
					labeledInput("inp-resolver-range", locales.EditorResolverRangeLabel, a.editor.resolverRange, "100.64.0.0/10")
				})
				switchRow("inp-enable-log", locales.EditorEnableLogLabel, a.editor.enableLog, nil)
				labeledInput("inp-log-file", locales.EditorLogFileLabel, a.editor.logFile, locales.EditorLogFileHint)
				ui.Box().Key("editor-naive-logs-grid").Style(s.Columns(s.Repeat(2, s.Fr(1))), s.Gap(10)).Children(func() {
					labeledInput("inp-net-log", locales.EditorNetLogLabel, a.editor.logNetLog, "")
					labeledInput("inp-ssl-key-log", locales.EditorSSLKeyLogLabel, a.editor.sslKeyLogFile, "")
				})
				labeledInput("inp-extra-json", locales.EditorExtraJSONLabel, a.editor.extraJSON, `{"padding": true}`)
			})

			ui.Show(func() bool { return protoFn() != config.ProtoNaive }, func() {
				labeledInput("inp-concurrency-adv", locales.EditorConcurrencyLabel, a.editor.concurrencyStr, "1")
				switchRow("inp-nopq-adv", locales.EditorNoPQLabel, a.editor.noPostQuantum, nil)

				ui.Show(func() bool { return a.editor.engineIndex.Get() == 1 }, func() {
					ui.Column().Style(s.Gap(8), s.Padding(8, 0, 0, 0), s.BorderWidth(1, 0, 0, 0), s.BorderColor(pal.borderSubtle)).Children(func() {
						switchRow("inp-enable-log", locales.EditorEnableLogLabel, a.editor.enableLog, nil)
						labeledInput("inp-log-file", locales.EditorLogFileLabel, a.editor.logFile, locales.EditorLogFileHint)
					})
				})

				ui.Column().Style(s.Gap(4), s.Padding(8, 0, 0, 0), s.BorderWidth(1, 0, 0, 0), s.BorderColor(pal.borderSubtle)).Children(func() {
					labeledInput("inp-extra-json", locales.EditorExtraJSONLabel, a.editor.extraJSON, `{"mux": {"enabled": true}}`)
					ui.Text(locales.EditorAdvancedCoreCustomDesc).
						Style(s.FontSize(11), s.TextColor(pal.textDim), s.LineHeight(1.35))
				})
			})
		})
	})
}

func (a *app) renderEditorPreviewTab() {
	type previewState struct {
		errMsg      string
		isSidecar   bool
		v2rayURI    string
		shareURI    string
		jsonTitle   string
		rawJSON     string
		copiedToast string
	}
	previewMemo := ui.NewMemo(func() previewState {
		cat := locales.Current()
		svc, err := a.buildServiceFromEditorWith(true)
		if err != nil {
			return previewState{errMsg: err.Error()}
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
	})

	ui.Show(func() bool { return previewMemo.Get().errMsg != "" }, func() {
		ui.Row().Style(
			s.PaddingX(12), s.PaddingY(10), s.Radius(8),
			s.Background(pal.redBg), s.BorderWidth(1), s.BorderColor(pal.red.Alpha(0.24)),
		).Children(func() {
			ui.Text(func() string {
				errMsg := previewMemo.Get().errMsg
				if errMsg == "" {
					return ""
				}
				return locales.ConfigValidationFailed(errMsg)
			}).Style(s.FontSize(12), s.TextColor(pal.redText))
		})
	})

	ui.Show(func() bool { return previewMemo.Get().errMsg == "" }, func() {
		ui.Column().Style(s.Gap(12)).Children(func() {
			ui.Show(func() bool { return previewMemo.Get().isSidecar }, func() {
				editorSectionCard(func() {
					ui.Row().Style(s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
						ui.Text(locales.PreviewLocalLink).
							Style(s.FontSize(11), s.FontWeight(s.Semibold), s.TextColor(pal.textMuted))
						subtleActionChip(iconCopy, locales.BtnCopy, false).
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
						ui.Text(locales.PreviewNaiveShareLink).
							Style(s.FontSize(11), s.FontWeight(s.Semibold), s.TextColor(pal.textMuted))
						subtleActionChip(iconCopy, locales.BtnCopy, false).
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
					subtleActionChip(iconCopy, locales.BtnCopyJSON, false).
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

func normalizeSliceForCompare(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	return in
}

func normalizeWarpConfigForCompare(wc *config.WarpNodeConfig) *config.WarpNodeConfig {
	cp := config.CloneWarpNodeConfig(wc)
	if cp != nil && len(cp.Reserved) == 0 {
		cp.Reserved = nil
	}
	return cp
}

// serviceRuntimeConfigEqual reports whether edits between prev and next preserve the node's own
// runtime process / outbound configuration so a running node does not need to restart.
func serviceRuntimeConfigEqual(prev, next config.Service) bool {
	strip := func(s config.Service) config.Service {
		s.Kind = s.EffectiveKind()
		s.Protocol = s.EffectiveProtocol()
		s.Engine = s.EffectiveEngine()
		s.Name = ""
		s.AutoStart = false
		s.Pinned = false
		s.Tags = nil
		s.IPv6Mode = ""
		s.UDPMode = ""
		if s.Engine == config.EngineSingBox {
			s.Listens = nil
		} else {
			s.Listens = normalizeSliceForCompare(s.Listens)
		}
		s.Proxies = normalizeSliceForCompare(s.Proxies)
		s.ALPN = normalizeSliceForCompare(s.ALPN)
		s.ExtraHeaders = strings.ReplaceAll(strings.TrimSpace(s.ExtraHeaders), "\r\n", "\n")
		if !s.IsCompanionWarp() && s.Protocol != config.ProtoWARP {
			if s.Engine == config.EngineSidecar {
				s.EnableWARP = false
				s.SplitWarpNode = false
				s.WARPConfig = nil
			} else if !s.EnableWARP {
				s.SplitWarpNode = false
				s.WARPConfig = nil
			} else if s.SplitWarpNode {
				s.WARPConfig = nil
			} else {
				s.WARPConfig = normalizeWarpConfigForCompare(s.WARPConfig)
			}
		} else {
			s.WARPConfig = normalizeWarpConfigForCompare(s.WARPConfig)
		}
		return s
	}
	return reflect.DeepEqual(strip(prev), strip(next))
}

func (a *app) saveEditorService() {
	svc, err := a.buildServiceFromEditor()
	if err != nil {
		a.editor.errText.Set(err.Error())
		return
	}
	meta := a.editor.meta.Peek()
	var (
		shouldRestart       bool
		shouldStartComp     bool
		compChangedOnParent bool
		shouldRefreshInline bool
	)
	if meta.IsNew {
		a.insertNewServices(svc)
		a.toast(a.catalog().ToastServiceCreated(svc.Name))
	} else {
		var (
			prevSvc  config.Service
			hasPrev  bool
			prevIPv6 string
			prevUDP  string
			prevName string
		)
		for i := range a.state.Services {
			if a.state.Services[i].ID == svc.ID {
				prevSvc = a.state.Services[i]
				hasPrev = true
				prevIPv6 = prevSvc.EffectiveIPv6Mode()
				prevUDP = prevSvc.EffectiveUDPMode()
				prevName = prevSvc.Name
				svc.Pinned = prevSvc.Pinned
				a.state.Services[i] = svc
				break
			}
		}
		if svc.IsCompanionWarp() {
			for i := range a.state.Services {
				if a.state.Services[i].ID == svc.DetourServiceID {
					a.state.Services[i].WARPConfig = config.CloneWarpNodeConfig(svc.WARPConfig)
					if svc.AutoStart {
						a.state.Services[i].AutoStart = true
					}
					break
				}
			}
		} else if svc.HasSplitCompanionWARP() {
			if compID := config.WarpCompanionID(svc.ID); compID != "" {
				for i := range a.state.Services {
					if a.state.Services[i].ID == compID {
						if a.state.Services[i].Name == strings.TrimSpace(prevName)+" · WARP" {
							a.state.Services[i].Name = strings.TrimSpace(svc.Name) + " · WARP"
						}
						a.state.Services[i].WARPConfig = config.CloneWarpNodeConfig(svc.WARPConfig)
						if !svc.AutoStart {
							a.state.Services[i].AutoStart = false
						}
						break
					}
				}
			}
		}
		if prevIPv6 != svc.EffectiveIPv6Mode() && a.tracker != nil {
			a.tracker.SetIPv6Capability(svc.ID, telemetry.IPv6Unknown)
		}
		if prevUDP != svc.EffectiveUDPMode() && a.tracker != nil {
			a.tracker.SetUDPCapability(svc.ID, telemetry.UDPUnknown)
		}
		a.syncCompanionWarpServices()
		a.refreshServicesSnapshot()
		st := a.mgr.StatusOf(svc.ID).State
		isActive := st == runner.StateRunning || st == runner.StateStarting
		if isActive {
			if !hasPrev || !serviceRuntimeConfigEqual(prevSvc, svc) {
				shouldRestart = true
				a.toast(a.catalog().ToastServiceUpdatedRestarted(svc.Name))
			} else {
				a.mgr.UpdateService(svc)
				if hasPrev {
					inlineWarpChanged := prevSvc.HasInlineWARP() != svc.HasInlineWARP() ||
						(svc.HasInlineWARP() && !reflect.DeepEqual(normalizeWarpConfigForCompare(prevSvc.WARPConfig), normalizeWarpConfigForCompare(svc.WARPConfig)))
					if inlineWarpChanged {
						shouldRefreshInline = true
						if a.tracker != nil {
							a.tracker.ResetNode(svc.ID)
						}
						if a.regions != nil {
							a.regions.ClearRuntimeGeo(svc.ID)
						}
						a.mgr.ClearErrors(svc.ID)
					}
				}
				a.toast(a.catalog().ToastServiceUpdated(svc.Name))
			}
		} else {
			a.toast(a.catalog().ToastServiceUpdated(svc.Name))
		}
		if !svc.IsCompanionWarp() && svc.HasSplitCompanionWARP() && isActive && a.isGatewayEnabled() {
			compID := config.WarpCompanionID(svc.ID)
			if !hasPrev || !prevSvc.HasSplitCompanionWARP() {
				shouldStartComp = true
			} else if !reflect.DeepEqual(normalizeWarpConfigForCompare(prevSvc.WARPConfig), normalizeWarpConfigForCompare(svc.WARPConfig)) && a.isServiceActive(compID) {
				compChangedOnParent = true
			}
		}
	}
	a.saveState()
	if shouldRestart {
		comp, hasComp := a.findService(config.WarpCompanionID(svc.ID))
		go func(sv config.Service, compSvc config.Service, hasCompSvc bool) {
			if err := a.mgr.Start(sv); err == nil && sv.HasSplitCompanionWARP() && a.isGatewayEnabled() && hasCompSvc {
				_ = a.mgr.Start(compSvc)
			}
		}(svc, comp, hasComp)
	} else if shouldStartComp || compChangedOnParent {
		if comp, ok := a.findService(config.WarpCompanionID(svc.ID)); ok {
			go func(c config.Service) {
				_ = a.mgr.Start(c)
			}(comp)
		}
	} else if shouldRefreshInline {
		autoProbeOnStart := a.state.AutoProbeOnStart
		go func(sv config.Service) {
			if a.isGatewayEnabled() {
				_ = a.ensureGatewaySynced()
			}
			if a.desktop().BackgroundEnabled() && a.mgr != nil && a.mgr.StatusOf(sv.ID).State == runner.StateRunning {
				if autoProbeOnStart {
					probeCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
					_, _ = a.mgr.ProbeServiceAutoCtx(probeCtx, sv, a.probeURLForService(sv))
					cancel()
				} else {
					a.maybeProbeServiceGeo(sv.ID, false)
					a.schedulePendingUpdateRetry()
				}
			}
		}(svc)
	}
	a.rebuildTrayMenu()
	returnID := ""
	if meta.ReturnToDrawer && !meta.IsNew {
		returnID = svc.ID
	}
	a.editor.close()
	if returnID != "" {
		a.setActiveNodeDrawerID(returnID)
	}
}

// Import Dialog
func (a *app) openImportDialog() {
	a.importDlg.open(strings.TrimSpace(a.readClipboard()))
}

func (a *app) renderImportDialog() {
	ui.Watch(a.importDlg.visible.Get, func(open, _ bool) {
		if !open && a.importDlg.errText.Peek() != "" {
			a.importDlg.errText.Set("")
		}
	})

	dsModalDialog("import-dialog", a.importDlg.visible, 540, func() {
		ui.Text(locales.ImportTitle).
			Style(s.FontSize(dsFontDialogTitle), s.FontWeight(s.Bold), s.TextColor(pal.text))
		ui.Text(locales.ImportDesc).
			Style(s.FontSize(dsFontBody), s.TextColor(pal.textMuted))

		ui.Show(func() bool { return a.importDlg.errText.Get() != "" }, func() {
			ui.Row().Key("import-error-row").Style(
				s.Align(s.Center), s.Justify(s.SpaceBetween),
				s.PaddingX(dsSpaceLG), s.PaddingY(dsSpaceMD), s.Radius(dsRadiusMD),
				s.Background(pal.redBg), s.BorderWidth(1), s.BorderColor(pal.red.Alpha(0.24)),
			).Children(func() {
				ui.Text(a.importDlg.errText).Style(s.FontSize(dsFontBody), s.TextColor(pal.redText), s.Grow(1))
				ui.ButtonBase().
					Key("btn-copy-import-error").
					Label("btn-copy-import-error").
					Tooltip(locales.ActionCopyError).
					Style(
						s.Padding(2, 6, 2, 6), s.Radius(dsRadiusXS),
						s.Background(pal.card), s.BorderWidth(1), s.BorderColor(pal.borderSubtle),
					).
					OnClick(func() {
						a.writeClipboard(a.importDlg.errText.Peek(), a.catalog().ToastErrorCopied())
					}).
					Children(func() {
						ui.Text(locales.BtnCopy).
							Style(s.FontSize(dsFontMicro), s.TextColor(pal.textDim))
					})
			})
		})

		labeledTextArea(
			"import-raw-input",
			locales.ImportTitle,
			a.importDlg.rawInput,
			"https://user:pass@example.com#Node-1\nnaive+https://user:pass@example.com:443?security=tls&sni=sni.example.com#Node-2\nsocks5://1.2.3.4:1080",
			5, 10,
		)

		ui.Row().Style(s.Align(s.Center), s.Justify(s.SpaceBetween), s.Padding(6, 0, 0, 0)).Children(func() {
			actionChip(iconPaste, locales.ImportClipboard, false).
				Key("import-read-clip").
				OnClick(func() {
					a.importDlg.rawInput.Set(strings.TrimSpace(a.readClipboard()))
				})

			ui.Row().Style(s.Align(s.Center), s.Gap(dsSpaceMD)).Children(func() {
				quietToolbarButton(nil, locales.Cancel, false).
					Key("import-cancel").
					OnClick(func() { a.importDlg.close() })
				primaryPillButton(nil, locales.ImportBtn, pal.accent, false).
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

	svcs, err := config.ParseImports(a.importDlg.rawInput.Peek(), allocPort)
	if err != nil {
		a.importDlg.errText.Set(err.Error())
		return
	}
	for i := range svcs {
		if err := svcs[i].Validate(); err != nil {
			a.importDlg.errText.Set(a.catalog().ConfigValidationFailed(fmt.Sprintf("%s: %v", svcs[i].Name, err)))
			return
		}
	}

	for i := range svcs {
		svcs[i].ID = a.generateServiceID()
	}
	a.insertNewServices(svcs...)
	a.importDlg.resetAndClose()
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
	a.deleteDlg.openFor(svc.ID, svc.Name)
}

func (a *app) renderDeleteDialog() {
	dsModalDialog("delete-dialog", a.deleteDlg.visible, 400, func() {
		ui.Text(locales.DeleteTitle).
			Style(s.FontSize(dsFontDialogTitle), s.FontWeight(s.Bold), s.TextColor(pal.text))
		ui.Text(func() string {
			tgt := a.deleteDlg.target.Get()
			cat := locales.Current()
			if tgt.SvcName != "" {
				return fmt.Sprintf("「%s」: %s", tgt.SvcName, cat.DeleteConfirmMsg())
			}
			return cat.DeleteConfirmMsg()
		}).Style(s.FontSize(dsFontSectionTitle), s.TextColor(pal.textMuted))

		ui.Row().Style(s.Align(s.Center), s.Justify(s.End), s.Gap(dsSpaceMD), s.Padding(6, 0, 0, 0)).Children(func() {
			quietToolbarButton(nil, locales.Cancel, false).
				Key("delete-cancel").
				OnClick(func() { a.deleteDlg.close() })
			primaryPillButton(iconTrash, locales.ActionDelete, pal.redFill, false).
				Key("delete-confirm").
				OnClick(func() { a.confirmDeleteService() })
		})
	})
}

func (a *app) confirmDeleteService() {
	tgt := a.deleteDlg.target.Peek()
	a.deleteDlg.close()
	if tgt.SvcID == "" {
		return
	}
	id := tgt.SvcID
	name := tgt.SvcName
	a.mgr.Remove(id)
	filtered := make([]config.Service, 0, len(a.state.Services))
	for _, svc := range a.state.Services {
		if svc.ID != id {
			filtered = append(filtered, svc)
		}
	}
	a.state.Services = filtered
	a.syncCompanionWarpServices()
	delete(a.expandedLogs, id)
	if a.nodesUI.openNodeMenuID.Peek() == id {
		a.setOpenNodeMenuID("")
	}
	if a.drawers.nodeID.Peek() == id {
		a.setActiveNodeDrawerID("")
	}
	if a.logs.drawerID.Peek() == id {
		a.setActiveLogDrawerID("")
	}
	a.saveState()
	a.rebuildTrayMenu()
	a.toast(a.catalog().ToastServiceDeleted(name))
}

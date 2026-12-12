package app

import (
	"fmt"
	"runtime"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/sagernet/sing-box/constant"

	"naive-client/internal/config"
	"naive-client/internal/tailnet"
)

const collapsedTileSize float32 = 36

var (
	sidebarWidthTransition = &ui.Transition{
		Animation: ui.Animation{Spring: ui.SpringOptions{Duration: 220 * time.Millisecond, Bounce: 0.04}},
		Width:     true,
	}

	colSidebarBarUnlit = s.LightDark(lightPalette.borderSubtle, darkPalette.textDim)

	styleSidebarShell = s.Of(
		s.Padding(10, 10, 10, 10),
		s.Gap(8),
		s.Overflow(s.Clip),
		s.Background(pal.sidebarBg),
		s.BorderWidth(0, 1, 0, 0),
		s.BorderColor(pal.borderSubtle),
		ui.Animate(sidebarWidthTransition),
	)
	styleSidebarBrandBadge = s.Of(
		s.Align(s.Center),
		s.Justify(s.Center),
		s.Width(collapsedTileSize),
		s.Height(collapsedTileSize),
		s.Radius(dsRadiusMD),
		s.Background(pal.accentBg),
	)
	styleSidebarBrandTitle = s.Of(
		s.FontSize(dsFontDrawerTitle),
		s.FontWeight(s.Bold),
		s.TextColor(pal.text),
		s.NoWrap(true),
	)
	styleSidebarToggleCollapsed = s.Of(
		s.Width(collapsedTileSize),
		s.Height(collapsedTileSize),
		s.Radius(dsRadiusMD),
		s.Background(s.Transparent),
		s.Align(s.Center),
		s.Justify(s.Center),
		s.Hover(s.Background(pal.cardHover)),
		s.Pressed(s.Background(pal.elevated)),
	)
	styleSidebarToggleExpanded = s.Of(
		s.Width(s.Fill),
		s.Align(s.Center),
		s.Justify(s.SpaceBetween),
		s.Gap(8),
		s.Height(collapsedTileSize),
		s.PaddingX(10),
		s.Radius(dsRadiusMD),
		s.Background(s.Transparent),
		s.Hover(s.Background(pal.cardHover)),
		s.Pressed(s.Background(pal.elevated)),
	)
	styleSidebarNavCollapsed = s.Of(
		s.Width(collapsedTileSize),
		s.Height(collapsedTileSize),
		s.Radius(dsRadiusMD),
		s.Align(s.Center),
		s.Justify(s.Center),
		s.Hover(s.Background(pal.cardHover)),
		s.Pressed(s.Background(pal.elevated)),
	)
	styleSidebarNavExpanded = s.Of(
		s.Width(s.Fill),
		s.Align(s.Center),
		s.Justify(s.SpaceBetween),
		s.Gap(8),
		s.Height(collapsedTileSize),
		s.PaddingX(10),
		s.Radius(dsRadiusMD),
		s.Hover(s.Background(pal.cardHover)),
		s.Pressed(s.Background(pal.elevated)),
	)
	styleSidebarEngineCardCollapsed = s.Of(
		s.Width(collapsedTileSize),
		s.Height(91),
		s.Padding(6, 2, 6, 2),
		s.Gap(dsSpaceXS),
		s.Radius(dsRadiusMD),
		s.Background(pal.card),
		s.BorderWidth(1),
		s.BorderColor(pal.borderSubtle),
		s.Align(s.Center),
	)
	styleSidebarEngineCardExpanded = s.Of(
		s.Height(91),
		s.Padding(6, 8, 6, 8),
		s.Gap(dsSpaceXS),
		s.Radius(dsRadiusMD),
		s.Background(pal.card),
		s.BorderWidth(1),
		s.BorderColor(pal.borderSubtle),
	)
	styleSidebarMiniRowBtn = s.Of(
		s.Width(s.Fill),
		s.Height(22),
		s.Align(s.Center),
		s.Justify(s.SpaceBetween),
		s.Padding(0, 4, 0, 4),
		s.Radius(dsRadiusSM),
		s.Background(s.Transparent),
		s.Hover(s.Background(pal.cardHover)),
		s.Pressed(s.Background(pal.elevated)),
	)
	styleSidebarCollapsedDotBtn = s.Of(
		s.Width(28),
		s.Height(22),
		s.Radius(dsRadiusXS),
		s.Background(s.Transparent),
		s.Align(s.Center),
		s.Justify(s.Center),
		s.Hover(s.Background(pal.cardHover)),
		s.Pressed(s.Background(pal.elevated)),
	)
	styleSidebarCollapsedModeBtn = s.Of(
		s.Direction(s.Vertical),
		s.Grow(1),
		s.Height(22),
		s.Radius(3),
		s.Background(s.Transparent),
		s.Align(s.Center),
		s.Justify(s.End),
		s.Hover(s.Background(pal.cardHover)),
		s.Pressed(s.Background(pal.elevated)),
	)
	styleSidebarExpandedModeBtn = s.Of(
		s.Grow(1),
		s.Justify(s.Center),
		s.Align(s.Center),
		s.Height(22),
		s.Radius(dsRadiusXS),
		s.Hover(s.Background(pal.cardHover)),
		s.Pressed(s.Background(pal.borderSubtle)),
	)
	styleSidebarTooltipBox = s.Of(
		s.Attach(s.AnchorRight, s.AnchorLeft),
		s.Margin(0, 0, 0, dsSpaceMD),
		s.Padding(10, 12, 10, 12),
		s.Radius(dsRadiusMD),
		s.Background(darkPalette.card),
		s.BorderWidth(1),
		s.BorderColor(darkPalette.border),
		s.Shadow(darkPalette.popoverShadow()),
	)
)

func primaryShortcutLabel(key string) string {
	return formatPrimaryShortcutForOS(runtime.GOOS, key)
}

func formatPrimaryShortcutForOS(goos, key string) string {
	if goos == "darwin" {
		return "⌘" + key
	}
	return "Ctrl+" + key
}

func renderSidebarShortcutHint(shortcut string) {
	st := s.Of(s.Align(s.Center), s.MinWidth(36), s.Justify(s.End))
	if runtime.GOOS == "darwin" {
		st = s.Of(s.Align(s.Center), s.Width(24), s.Justify(s.Start))
	}
	ui.Row().Style(st).Children(func() {
		ui.Text(shortcut).Style(s.FontSize(dsFontCaption), s.TextColor(pal.textDim), s.NoWrap(true))
	})
}

func (a *app) renderSidebar() {
	tabSel := ui.NewSelector(a.sig.activeTab)

	sidebar := ui.Column().Key("sidebar").Style(
		styleSidebarShell,
		s.Dynamic(func() s.Attr {
			collapsed := a.sig.sidebarCollapsed.Get()
			var targetWidth float32 = 190
			if runtime.GOOS != "darwin" {
				targetWidth = 204
			}
			if collapsed {
				return s.Of(s.Width(56), s.Align(s.Center))
			}
			return s.Width(targetWidth)
		}),
	)

	sidebar.Children(func() {
		// Brand header
		a.renderSidebarHeader()

		// Navigation items
		ui.Column().Style(
			s.Width(s.Fill),
			s.Height(s.Fill),
			s.Gap(4),
			s.Dynamic(func() s.Attr {
				if a.sig.sidebarCollapsed.Get() {
					return s.Align(s.Center)
				}
				return s.Attr{}
			}),
		).Children(func() {
			a.renderNavItem(tabSel, TabDashboard, iconNavDashboard, func() string { return a.catalogTracked().NavDashboard() }, primaryShortcutLabel("1"))
			a.renderNavItem(tabSel, TabNodes, iconNavNodes, func() string { return a.catalogTracked().NavNodes() }, primaryShortcutLabel("2"))
			a.renderNavItem(tabSel, TabRouting, iconNavRouting, func() string { return a.catalogTracked().NavRouting() }, primaryShortcutLabel("3"))
			a.renderNavItem(tabSel, TabInsights, iconNavInsights, func() string { return a.catalogTracked().NavInsights() }, primaryShortcutLabel("4"))
			a.renderNavItem(tabSel, TabTailnet, iconNavTailnet, func() string { return a.catalogTracked().NavTailnet() }, primaryShortcutLabel("5"))
			a.renderNavItem(tabSel, TabCloudflare, iconNavCloudflare, func() string { return a.catalogTracked().NavCloudflare() }, primaryShortcutLabel("6"))
			a.renderNavItem(tabSel, TabLogs, iconTerminal, func() string { return a.catalogTracked().NavLogs() }, primaryShortcutLabel("7"))
			a.renderNavItem(tabSel, TabSettings, iconNavSettings, func() string { return a.catalogTracked().NavSettings() }, primaryShortcutLabel(","))
		})

		// Spacer
		ui.Box().Style(s.Grow(1))

		// Multi-engine status pill (sing-box + sidecars + tailnet)
		a.renderSidebarEngineStatusPill()

		// Dedicated collapse/expand toggle button at bottom of navigation
		a.renderSidebarToggleButton()
	})
}

func (a *app) renderSidebarHeader() {
	c := ui.Current()
	brandImg := func() ui.ImageSource {
		return iconBrandFor(c.Theme().Dark)
	}
	ui.Show(a.sig.sidebarCollapsed.Get, func() {
		ui.Column().Style(s.Align(s.Center), s.Padding(4, 0, 6, 0)).Children(func() {
			ui.Row().Style(styleSidebarBrandBadge).Children(func() {
				ui.Image(brandImg).Style(s.Width(18), s.Height(18))
			})
		})
	}, func() {
		ui.Row().Style(s.Align(s.Center), s.Padding(4, 2, 6, 2)).Children(func() {
			ui.Row().Style(s.Align(s.Center), s.Gap(10)).Children(func() {
				ui.Row().Style(styleSidebarBrandBadge).Children(func() {
					ui.Image(brandImg).Style(s.Width(18), s.Height(18))
				})
				ui.Text("NaiveClient").Style(styleSidebarBrandTitle)
			})
		})
	})
}

func (a *app) renderSidebarToggleButton() {
	toggleShortcut := primaryShortcutLabel("B")

	ui.Show(a.sig.sidebarCollapsed.Get, func() {
		ui.ButtonBase().
			Key("btn-sidebar-toggle-bottom").
			Label(func() string { return a.catalogTracked().SidebarExpand() }).
			Tooltip(func() string { return fmt.Sprintf("%s (%s)", a.catalogTracked().SidebarExpand(), toggleShortcut) }).
			Style(styleSidebarToggleCollapsed).
			OnClick(a.toggleSidebar).
			Children(func() {
				ui.Icon(iconSidebarExpand).Style(s.Width(16), s.Height(16), s.TextColor(pal.textDim))
			})
	}, func() {
		ui.ButtonBase().
			Key("btn-sidebar-toggle-bottom").
			Label(func() string { return a.catalogTracked().SidebarCollapse() }).
			Tooltip(func() string { return fmt.Sprintf("%s (%s)", a.catalogTracked().SidebarCollapse(), toggleShortcut) }).
			Style(styleSidebarToggleExpanded).
			OnClick(a.toggleSidebar).
			Children(func() {
				ui.Row().Style(s.Align(s.Center), s.Gap(9)).Children(func() {
					ui.Icon(iconSidebarCollapse).Style(s.Width(16), s.Height(16), s.TextColor(pal.textDim))
					ui.Text(func() string { return a.catalogTracked().SidebarCollapse() }).
						Style(s.FontSize(dsFontBody), s.TextColor(pal.textMuted), s.NoWrap(true))
				})
				renderSidebarShortcutHint(toggleShortcut)
			})
	})
}

func (a *app) renderNavItem(tabSel *ui.Selector[TabID], tab TabID, icon *ui.SVG, label func() string, shortcut string) {
	key := fmt.Sprintf("nav-item-%d", tab)
	hasBadge := func() bool {
		if tab != TabSettings {
			return false
		}
		_ = a.sig.coreVersionsRev.Get()
		return a.localVersion == "" || a.hasUpdate || a.hasXrayUpdate
	}
	fgColor := func() s.Color {
		if tabSel.Is(tab) {
			return pal.navActiveColor()
		}
		return pal.textMuted
	}
	bgColor := func() s.Color {
		if tabSel.Is(tab) {
			return pal.elevated
		}
		return s.Transparent
	}

	ui.Show(a.sig.sidebarCollapsed.Get, func() {
		ui.ButtonBase().
			Key(key).
			Label(label).
			Tooltip(func() string { return fmt.Sprintf("%s (%s)", label(), shortcut) }).
			Style(styleSidebarNavCollapsed, s.Background(bgColor)).
			OnClick(func() { a.setActiveTab(tab) }).
			Children(func() {
				if icon != nil {
					ui.Icon(icon).Style(s.Width(16), s.Height(16), s.TextColor(fgColor))
				}
				ui.Show(hasBadge, func() {
					ui.Box().Style(
						s.Position(s.Absolute), s.Top(6), s.Right(6),
						s.Width(6), s.Height(6), s.Radius(dsRadiusPill), s.Background(pal.amber),
					)
				})
			})
	}, func() {
		ui.ButtonBase().
			Key(key).
			Label(label).
			Style(styleSidebarNavExpanded, s.Background(bgColor)).
			OnClick(func() { a.setActiveTab(tab) }).
			Children(func() {
				ui.Row().Style(s.Align(s.Center), s.Gap(9)).Children(func() {
					if icon != nil {
						ui.Icon(icon).Style(s.Width(16), s.Height(16), s.TextColor(fgColor))
					}
					ui.Text(label).Style(
						s.FontSize(dsFontSectionTitle),
						s.FontWeight(func() s.Weight {
							if tabSel.Is(tab) {
								return s.Semibold
							}
							return s.Regular
						}),
						s.TextColor(fgColor),
						s.NoWrap(true),
					)
					ui.Show(hasBadge, func() {
						ui.Box().Style(s.Width(6), s.Height(6), s.Radius(dsRadiusPill), s.Background(pal.amber))
					})
				})
				renderSidebarShortcutHint(shortcut)
			})
	})
}

type sidebarEngineStatusSnapshot struct {
	sbVer           string
	runningSidecars int
	missingCore     bool
	hasAnyUpdate    bool
	gwRunning       bool
	gwAddr          string
	gwDotColor      s.Color
	gwBadgeText     string
	gwBadgeFg       s.Color
	gwBadgeBg       s.Color
	gwDetail        string
	gwTipColor      s.Color

	tsDotColor   s.Color
	tsBadgeText  string
	tsBadgeFg    s.Color
	tsBadgeBg    s.Color
	tsModeName   string
	tsIP         string
	tsDetail     string
	tsTipColor   s.Color
	tsShowMode   bool

	activeMode      string
	activeModeLabel string
	naiveText       string
	naiveInstalled  bool
	naiveHasUpd     bool
	xrayText        string
	xrayInstalled   bool
	xrayHasUpd      bool
}

func (a *app) sidebarEngineStatusSnapshot() sidebarEngineStatusSnapshot {
	cat := a.catalogTracked()
	svcs := a.sig.services.Get()
	runningSidecars := a.sig.runningCount.Get()
	_ = a.sig.gatewayStatusRev.Get()
	_ = a.sig.tailnetRev.Get()
	_ = a.sig.coreVersionsRev.Get()
	activeMode := a.sig.trafficMode.Get()
	if activeMode == "" {
		activeMode = "port"
	}

	sbVer := "v1.14.4"
	if constant.Version != "" && constant.Version != "unknown" {
		sbVer = constant.Version
	}

	needsNaive := false
	needsXray := false
	for _, svc := range svcs {
		if svc.EffectiveEngine() == config.EngineSidecar {
			if svc.EffectiveProtocol() == config.ProtoNaive {
				needsNaive = true
			} else {
				needsXray = true
			}
		}
	}
	missingCore := (needsNaive && a.localVersion == "") || (needsXray && a.localXrayVersion == "")
	hasAnyUpdate := a.hasUpdate || a.hasXrayUpdate

	gwPort := a.state.GatewayPort
	if gwPort <= 0 {
		gwPort = 10809
	}
	gwAddr := fmt.Sprintf("127.0.0.1:%d", gwPort)
	if a.state.GatewayAllowLAN {
		gwAddr = fmt.Sprintf("LAN :%d", gwPort)
	}

	gwRunning := a.state.GatewayEnabled && a.getGateway() != nil
	gwErr := a.getLastGatewayErr()
	gwDotColor := pal.textDim
	gwBadgeText := ""
	gwBadgeFg := pal.textDim
	gwBadgeBg := pal.elevated

	if !gwRunning {
		if a.state.GatewayEnabled && gwErr != nil {
			gwDotColor = pal.red
			gwBadgeText = cat.StatusError()
			gwBadgeFg = pal.redText
			gwBadgeBg = pal.redBg
		} else {
			gwBadgeText = cat.TailnetModeOff()
		}
	} else {
		gwDotColor = pal.green
	}

	if missingCore {
		gwDotColor = pal.amber
		gwBadgeText = cat.EngineMissingSidecar()
		gwBadgeFg = pal.amberText
		gwBadgeBg = pal.amberBg
	} else if hasAnyUpdate {
		gwDotColor = pal.amber
		gwBadgeText = cat.UpdateAvailableBadge()
		gwBadgeFg = pal.amberText
		gwBadgeBg = pal.amberBg
	}

	tp := darkPalette
	gwDetail := gwAddr
	gwTipColor := tp.greenText
	if !gwRunning {
		gwDetail = cat.TailnetModeOff()
		gwTipColor = tp.textMuted
	} else if missingCore || hasAnyUpdate {
		gwTipColor = tp.amberText
	}

	var ts tailnet.Status
	if a.tailnetMgr != nil {
		ts = a.tailnetMgr.Status()
	}
	tsDotColor := pal.textDim
	tsBadgeText := cat.TailnetModeOff()
	tsBadgeFg := pal.textDim
	tsBadgeBg := pal.elevated
	var tsModeName string

	tsIP := ""
	if a.state.TailnetEnabled && a.state.TailnetMode != string(tailnet.ModeOff) && len(ts.Self.IPs) > 0 {
		tsIP = ts.Self.IPs[0]
	}

	if a.state.TailnetEnabled && a.state.TailnetMode != string(tailnet.ModeOff) {
		if ts.ActiveMode == tailnet.ModeHost {
			tsModeName = cat.TailnetModeHost()
		} else {
			tsModeName = cat.TailnetModeEmbedded()
		}
		switch ts.BackendState {
		case "Running":
			tsDotColor = pal.green
			if tsIP == "" {
				tsBadgeText = cat.TailnetStatusConnected()
			} else {
				tsBadgeText = ""
			}
			tsBadgeFg = pal.accentText
			tsBadgeBg = pal.accentBg
		case "NeedsLogin":
			tsDotColor = pal.amber
			tsBadgeText = cat.TailnetStatusNeedsLogin()
			tsBadgeFg = pal.amberText
			tsBadgeBg = pal.amberBg
		case "Starting":
			tsDotColor = pal.amber
			tsBadgeText = cat.TailnetStarting()
			tsBadgeFg = pal.textDim
			tsBadgeBg = pal.elevated
		default:
			tsDotColor = pal.textDim
			tsBadgeText = cat.TailnetStatusOffline()
			tsBadgeFg = pal.textDim
			tsBadgeBg = pal.elevated
		}
	}

	tsDetail := tsBadgeText
	if tsIP != "" {
		tsDetail = tsIP
	} else if ts.BackendState == "Running" {
		tsDetail = cat.TailnetStatusConnected()
	}

	tsTipColor := tp.textMuted
	if a.state.TailnetEnabled && a.state.TailnetMode != string(tailnet.ModeOff) {
		switch ts.BackendState {
		case "Running":
			tsTipColor = tp.greenText
		case "NeedsLogin", "Starting":
			tsTipColor = tp.amberText
		}
	}

	var activeModeLabel string
	switch activeMode {
	case "sysproxy":
		activeModeLabel = cat.ModeSysProxy()
	case "tun":
		activeModeLabel = cat.ModeTun()
	default:
		activeModeLabel = cat.ModePortOnly()
	}

	naiveText := a.localVersion
	if naiveText == "" {
		naiveText = cat.CoreNotInstalled()
	}
	xrayText := a.localXrayVersion
	if xrayText == "" {
		xrayText = cat.XrayNotInstalled()
	}

	return sidebarEngineStatusSnapshot{
		sbVer:           sbVer,
		runningSidecars: runningSidecars,
		missingCore:     missingCore,
		hasAnyUpdate:    hasAnyUpdate,
		gwRunning:       gwRunning,
		gwAddr:          gwAddr,
		gwDotColor:      gwDotColor,
		gwBadgeText:     gwBadgeText,
		gwBadgeFg:       gwBadgeFg,
		gwBadgeBg:       gwBadgeBg,
		gwDetail:        gwDetail,
		gwTipColor:      gwTipColor,
		tsDotColor:      tsDotColor,
		tsBadgeText:     tsBadgeText,
		tsBadgeFg:       tsBadgeFg,
		tsBadgeBg:       tsBadgeBg,
		tsModeName:      tsModeName,
		tsIP:            tsIP,
		tsDetail:        tsDetail,
		tsTipColor:      tsTipColor,
		tsShowMode:      a.state.TailnetEnabled && a.state.TailnetMode != string(tailnet.ModeOff) && ts.BackendState == "Running" && tsModeName != "",
		activeMode:      activeMode,
		activeModeLabel: activeModeLabel,
		naiveText:       naiveText,
		naiveInstalled:  a.localVersion != "",
		naiveHasUpd:     a.hasUpdate,
		xrayText:        xrayText,
		xrayInstalled:   a.localXrayVersion != "",
		xrayHasUpd:      a.hasXrayUpdate,
	}
}

func (a *app) renderSidebarEngineStatusPill() {
	snapMemo := ui.NewMemoFunc(a.sidebarEngineStatusSnapshot, nil)
	tp := darkPalette

	attachTooltip := func(anchor ui.Element) {
		ui.TooltipBase(anchor, func() string { return a.catalogTracked().EngineStatusPillTitle() }, func(tip ui.Element) {
			tip.Style(styleSidebarTooltipBox).Children(func() {
				ui.Column().Style(s.Gap(dsSpaceSM), s.Width(210)).Children(func() {
					// Section 1: Gateway & Working mode
					ui.Column().Style(s.Gap(dsSpaceXS)).Children(func() {
						ui.Row().Style(s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
							ui.Row().Style(s.Align(s.Center), s.Gap(dsSpaceSM)).Children(func() {
								ui.Box().Style(s.Width(6), s.Height(6), s.Radius(dsRadiusPill), s.Background(func() s.Color { return snapMemo.Get().gwDotColor }))
								ui.Text(func() string { return a.catalogTracked().MasterGateway() }).
									Style(s.FontSize(dsFontCaption), s.FontWeight(s.Semibold), s.TextColor(tp.text))
							})
							ui.Text(func() string { return snapMemo.Get().gwDetail }).
								Style(s.FontSize(dsFontCaption), s.TextColor(func() s.Color { return snapMemo.Get().gwTipColor }))
						})

						ui.Row().Style(s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
							ui.Text(func() string { return a.catalogTracked().TrafficModeLabel() }).
								Style(s.FontSize(dsFontCaption), s.TextColor(tp.textMuted))
							ui.Text(func() string { return snapMemo.Get().activeModeLabel }).
								Style(s.FontSize(dsFontCaption), s.FontWeight(s.Semibold), s.TextColor(tp.accentText))
						})

						ui.Show(func() bool { return snapMemo.Get().gwRunning }, func() {
							ui.Row().Style(s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
								ui.Text(func() string { return a.catalogTracked().RuleDrawerActiveNodes() }).
									Style(s.FontSize(dsFontCaption), s.TextColor(tp.textMuted))
								ui.Text(func() string {
									return a.catalogTracked().RunningCountBadge(snapMemo.Get().runningSidecars)
								}).Style(s.FontSize(dsFontCaption), s.TextColor(func() s.Color {
									if snapMemo.Get().runningSidecars == 0 {
										return tp.textMuted
									}
									return tp.greenText
								}))
							})
						})
					})

					ui.Box().Style(s.Width(s.Fill), s.Height(1), s.Background(tp.border))

					// Section 2: Tailnet
					ui.Column().Style(s.Gap(dsSpaceXS)).Children(func() {
						ui.Row().Style(s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
							ui.Row().Style(s.Align(s.Center), s.Gap(dsSpaceSM)).Children(func() {
								ui.Box().Style(s.Width(6), s.Height(6), s.Radius(dsRadiusPill), s.Background(func() s.Color { return snapMemo.Get().tsDotColor }))
								ui.Text(func() string { return a.catalogTracked().NavTailnet() }).
									Style(s.FontSize(dsFontCaption), s.TextColor(tp.text))
							})
							ui.Text(func() string { return snapMemo.Get().tsDetail }).
								Style(s.FontSize(dsFontCaption), s.TextColor(func() s.Color { return snapMemo.Get().tsTipColor }))
						})

						ui.Show(func() bool { return snapMemo.Get().tsShowMode }, func() {
							ui.Row().Style(s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
								ui.Text(func() string { return a.catalogTracked().TailnetModeLabel() }).
									Style(s.FontSize(dsFontCaption), s.TextColor(tp.textMuted))
								ui.Text(func() string { return snapMemo.Get().tsModeName }).
									Style(s.FontSize(dsFontCaption), s.TextColor(tp.accentText))
							})
						})
					})

					ui.Box().Style(s.Width(s.Fill), s.Height(1), s.Background(tp.border))

					// Section 3: Core versions
					ui.Column().Style(s.Gap(3)).Children(func() {
						ui.Row().Style(s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
							ui.Text(func() string { return "sing-box (" + a.catalogTracked().TagBuiltin() + ")" }).
								Style(s.FontSize(dsFontCaption), s.TextColor(tp.textMuted))
							ui.Text(func() string { return snapMemo.Get().sbVer }).
								Style(s.FontSize(dsFontCaption), s.TextColor(tp.greenText))
						})

						renderCoreVersion := func(name string, textFn func() string, installedFn, hasUpdFn func() bool) {
							colFn := func() s.Color {
								if !installedFn() || (installedFn() && hasUpdFn()) {
									return tp.amberText
								}
								return tp.text
							}
							ui.Row().Style(s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
								ui.Text(name).Style(s.FontSize(dsFontCaption), s.TextColor(tp.textMuted))
								ui.Row().Style(s.Align(s.Center), s.Gap(3)).Children(func() {
									ui.Text(textFn).Style(s.FontSize(dsFontCaption), s.TextColor(colFn))
									ui.Show(func() bool { return installedFn() && hasUpdFn() }, func() {
										ui.Icon(iconArrowUp).Style(s.Width(11), s.Height(11), s.TextColor(colFn))
									})
								})
							})
						}

						renderCoreVersion(
							"NaiveProxy",
							func() string { return snapMemo.Get().naiveText },
							func() bool { return snapMemo.Get().naiveInstalled },
							func() bool { return snapMemo.Get().naiveHasUpd },
						)
						renderCoreVersion(
							"Xray-core",
							func() string { return snapMemo.Get().xrayText },
							func() bool { return snapMemo.Get().xrayInstalled },
							func() bool { return snapMemo.Get().xrayHasUpd },
						)

						ui.Show(func() bool {
							sn := snapMemo.Get()
							return sn.hasAnyUpdate || sn.missingCore
						}, func() {
							ui.Row().Style(s.Align(s.Center), s.Justify(s.End)).Children(func() {
								ui.Text(func() string {
									sn := snapMemo.Get()
									cat := a.catalogTracked()
									if sn.hasAnyUpdate {
										return cat.UpdateAvailableBadge()
									}
									return cat.EngineMissingSidecar()
								}).Style(
									s.FontSize(dsFontMicro),
									s.FontWeight(func() s.Weight {
										if snapMemo.Get().hasAnyUpdate {
											return s.Semibold
										}
										return s.Medium
									}),
									s.TextColor(tp.amberText),
								)
							})
						})
					})
				})
			})
		})
	}

	tierOf := func(id string) int {
		switch id {
		case "sysproxy":
			return 2
		case "tun":
			return 3
		default:
			return 1
		}
	}

	ui.Show(a.sig.sidebarCollapsed.Get, func() {
		card := ui.Column().
			Key("sidebar-engine-pill").
			Label(func() string { return a.catalogTracked().EngineStatusPillTitle() }).
			Style(styleSidebarEngineCardCollapsed).
			Children(func() {
				// Row 1: Positional 3-bar mode capsule
				ui.Row().Key("collapsed-mode-row").Style(
					s.Width(32), s.Height(22), s.Radius(dsRadiusXS),
					s.Background(s.Transparent), s.Align(s.Center), s.Justify(s.Center),
				).Children(func() {
					renderCollapsedModeBtn := func(modeID string, label func() string) {
						tier := tierOf(modeID)
						ui.ButtonBase().
							Key("collapsed-mode-btn-" + modeID).
							Label(label).
							Tooltip(label).
							Style(styleSidebarCollapsedModeBtn).
							OnClick(func() { _ = a.setTrafficMode(modeID) }).
							Children(func() {
								ui.Box().Style(
									s.Width(6),
									s.Height(float32(6+tier*4)),
									s.Radius(2),
									s.Background(func() s.Color {
										if tier <= tierOf(snapMemo.Get().activeMode) {
											return pal.navActiveColor()
										}
										return colSidebarBarUnlit
									}),
								)
							})
					}

					renderCollapsedModeBtn("port", func() string { return a.catalogTracked().ModePortOnly() })
					renderCollapsedModeBtn("sysproxy", func() string { return a.catalogTracked().ModeSysProxy() })
					renderCollapsedModeBtn("tun", func() string { return a.catalogTracked().ModeTun() })
				})

				// Row 2: Gateway status dot
				ui.ButtonBase().
					Key("collapsed-gw-dot").
					Label(func() string { return a.catalogTracked().MasterGateway() }).
					Style(styleSidebarCollapsedDotBtn).
					OnClick(func() {
						a.setActiveTab(TabSettings)
						a.setSettingsSubTab(1)
					}).
					Children(func() {
						ui.Box().Style(s.Width(7), s.Height(7), s.Radius(dsRadiusPill), s.Background(func() s.Color { return snapMemo.Get().gwDotColor }))
					})

				ui.Box().Style(s.Width(24), s.Height(1), s.Background(pal.borderSubtle))

				// Row 3: Tailnet status dot
				ui.ButtonBase().
					Key("collapsed-ts-dot").
					Label(func() string { return a.catalogTracked().NavTailnet() }).
					Style(styleSidebarCollapsedDotBtn).
					OnClick(func() { a.setActiveTab(TabTailnet) }).
					Children(func() {
						ui.Box().Style(s.Width(7), s.Height(7), s.Radius(dsRadiusPill), s.Background(func() s.Color { return snapMemo.Get().tsDotColor }))
					})
			})
		attachTooltip(card)
	}, func() {
		// Expanded state: unified 3-row card
		card := ui.Column().
			Key("sidebar-engine-pill").
			Label(func() string { return a.catalogTracked().EngineStatusPillTitle() }).
			Style(styleSidebarEngineCardExpanded).
			Children(func() {
				// Row 1: 3-Way Segmented Working Mode
				ui.Row().Key("expanded-mode-row").Style(
					s.Height(22), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(3),
				).Children(func() {
					renderModeBtn := func(modeID string, label func() string) {
						isSelected := func() bool { return snapMemo.Get().activeMode == modeID }
						ui.ButtonBase().
							Key("btn-mode-" + modeID).
							Label(label).
							Style(
								styleSidebarExpandedModeBtn,
								s.Background(func() s.Color {
									if isSelected() {
										return pal.elevated
									}
									return s.Transparent
								}),
							).
							OnClick(func() { _ = a.setTrafficMode(modeID) }).
							Children(func() {
								ui.Text(label).Style(
									s.FontSize(dsFontMicro),
									s.FontWeight(func() s.Weight {
										if isSelected() {
											return s.Semibold
										}
										return s.Regular
									}),
									s.TextColor(func() s.Color {
										if isSelected() {
											return pal.navActiveColor()
										}
										return pal.textDim
									}),
									s.NoWrap(true),
								)
							})
					}

					renderModeBtn("port", func() string { return a.catalogTracked().ModePortOnly() })
					renderModeBtn("sysproxy", func() string { return a.catalogTracked().ModeSysProxy() })
					renderModeBtn("tun", func() string { return a.catalogTracked().ModeTun() })
				})

				// Row 2: Gateway status + full address
				ui.ButtonBase().
					Key("expanded-gw-row").
					Label(func() string { return a.catalogTracked().MasterGateway() }).
					Style(styleSidebarMiniRowBtn).
					OnClick(func() {
						a.setActiveTab(TabSettings)
						a.setSettingsSubTab(1)
					}).
					Children(func() {
						ui.Row().Style(s.Align(s.Center), s.Gap(dsSpaceSM)).Children(func() {
							ui.Box().Style(s.Width(7), s.Height(7), s.Radius(dsRadiusPill), s.Background(func() s.Color { return snapMemo.Get().gwDotColor }))
							ui.Text(func() string { return a.catalogTracked().MasterGateway() }).
								Style(s.FontSize(dsFontCaption), s.FontWeight(s.Semibold), s.TextColor(pal.text), s.NoWrap(true))
						})
						ui.Show(func() bool { return snapMemo.Get().gwBadgeText != "" }, func() {
							ui.Row().Style(styleTagPill, s.Background(func() s.Color { return snapMemo.Get().gwBadgeBg })).Children(func() {
								ui.Text(func() string { return snapMemo.Get().gwBadgeText }).
									Style(styleTagPillText, s.TextColor(func() s.Color { return snapMemo.Get().gwBadgeFg }))
							})
						}, func() {
							ui.Text(func() string { return snapMemo.Get().gwAddr }).
								Style(s.FontSize(dsFontCaption), s.TextColor(pal.textMuted), s.NoWrap(true))
						})
					})

				ui.Box().Style(s.Width(s.Fill), s.Height(1), s.Background(pal.borderSubtle))

				// Row 3: Tailnet status
				ui.ButtonBase().
					Key("expanded-ts-row").
					Label(func() string { return a.catalogTracked().NavTailnet() }).
					Style(styleSidebarMiniRowBtn).
					OnClick(func() { a.setActiveTab(TabTailnet) }).
					Children(func() {
						ui.Row().Style(s.Align(s.Center), s.Gap(dsSpaceSM)).Children(func() {
							ui.Box().Style(s.Width(7), s.Height(7), s.Radius(dsRadiusPill), s.Background(func() s.Color { return snapMemo.Get().tsDotColor }))
							ui.Text(func() string { return a.catalogTracked().NavTailnet() }).
								Style(s.FontSize(dsFontCaption), s.FontWeight(s.Semibold), s.TextColor(pal.text), s.NoWrap(true))
						})
						ui.Show(func() bool { return snapMemo.Get().tsIP != "" }, func() {
							ui.Text(func() string { return snapMemo.Get().tsIP }).
								Style(s.FontSize(dsFontCaption), s.TextColor(pal.textMuted), s.NoWrap(true))
						}, func() {
							ui.Show(func() bool { return snapMemo.Get().tsBadgeText != "" }, func() {
								ui.Row().Style(styleTagPill, s.Background(func() s.Color { return snapMemo.Get().tsBadgeBg })).Children(func() {
									ui.Text(func() string { return snapMemo.Get().tsBadgeText }).
										Style(styleTagPillText, s.TextColor(func() s.Color { return snapMemo.Get().tsBadgeFg }))
								})
							})
						})
					})
			})
		attachTooltip(card)
	})
}

func (a *app) naiveStatusText() string {
	if a.localVersion != "" {
		return a.localVersion
	}
	return a.catalog().CoreNotInstalled()
}

func (a *app) xrayStatusText() string {
	if a.localXrayVersion != "" {
		return a.localXrayVersion
	}
	return a.catalog().XrayNotInstalled()
}

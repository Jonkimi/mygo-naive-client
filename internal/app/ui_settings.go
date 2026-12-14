package app

import (
	"fmt"
	"net"
	"runtime"
	"strconv"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/sagernet/sing-box/constant"

	"naive-client/internal/boxengine"
	"naive-client/locales"
)

var (
	langCodes = []string{locales.LangSystem, locales.LangZhHans, locales.LangEn}

	appearanceCodes = []string{appearanceSystem, appearanceLight, appearanceDark}

	appIconCodes = []string{appIconBoth, appIconDock, appIconMenubar}

	domesticDNSPresets = []string{
		"https://223.5.5.5/dns-query",
		"https://dns.alidns.com/dns-query",
		"https://1.12.12.12/dns-query",
		"https://doh.pub/dns-query",
		"https://[2400:3200::1]/dns-query",
		"https://[2402:4e00::]/dns-query",
	}

	remoteDNSPresets = []string{
		"https://1.1.1.1/dns-query",
		"https://cloudflare-dns.com/dns-query",
		"https://8.8.8.8/dns-query",
		"https://dns.google/dns-query",
		"https://dns.quad9.net/dns-query",
		"https://doh.opendns.com/dns-query",
		"https://[2606:4700:4700::1111]/dns-query",
		"https://[2001:4860:4860::8888]/dns-query",
	}

	bootstrapDNSPresets = []string{
		"223.5.5.5",
		"119.29.29.29",
		"114.114.114.114",
		"180.76.76.76",
		"1.12.12.12",
		"2400:3200::1",
		"2402:4e00::",
		"2606:4700:4700::1111",
	}

	dnsStrategyCodes = []string{
		"ipv4_only",
		"prefer_ipv4",
		"as_is",
		"prefer_ipv6",
		"ipv6_only",
	}

	dnsSubStrategyCodes = []string{
		"",
		"ipv4_only",
		"prefer_ipv4",
		"as_is",
		"prefer_ipv6",
		"ipv6_only",
	}

	probeURLPresets = []struct {
		url   string
		label string
	}{
		{url: defaultProbeURL, label: "Cloudflare"},
		{url: "https://www.gstatic.com/generate_204", label: "Google (gstatic)"},
		{url: "https://clients3.google.com/generate_204", label: "Google (clients3)"},
		{url: "http://captive.apple.com/hotspot-detect.html", label: "Apple Captive"},
		{url: defaultWarpProbeURL, label: "MIUI 204"},
	}
)

func probeURLPresetOptions(cat locales.Messages) []comboboxOption {
	opts := make([]comboboxOption, 0, len(probeURLPresets))
	for _, item := range probeURLPresets {
		lbl := item.url + " · " + item.label
		if item.url == defaultProbeURL {
			lbl += " (" + cat.ProbeURLDefaultSuffix() + ")"
		}
		opts = append(opts, comboboxOption{Value: item.url, Label: lbl})
	}
	return opts
}

func warpProbeURLPresetOptions(cat locales.Messages) []comboboxOption {
	opts := make([]comboboxOption, 0, len(probeURLPresets)+1)
	opts = append(opts, comboboxOption{Value: "", Label: cat.CloudflareWarpProbeURLPlaceholder()})
	for _, item := range probeURLPresets {
		opts = append(opts, comboboxOption{
			Value: item.url,
			Label: item.url + " · " + item.label,
		})
	}
	return opts
}

func ensureSelectOption(opts []string, cur string) []string {
	if cur == "" {
		return opts
	}
	for _, o := range opts {
		if o == cur {
			return opts
		}
	}
	res := make([]string, 0, len(opts)+1)
	res = append(res, cur)
	res = append(res, opts...)
	return res
}

func dnsSelectRow[L ui.StringValue, H ui.StringValue](key string, label L, value *ui.Signal[string], defaultValue string, presets []string, hint H, onChange func(string)) {
	curInit := value.Peek()
	if curInit == "" {
		curInit = defaultValue
	}
	localSig := ui.NewSignal(curInit)
	ui.Watch(value.Get, func(v, _ string) {
		if v == "" {
			v = defaultValue
		}
		if localSig.Peek() != v {
			localSig.Set(v)
		}
	})

	ui.Row().Style(s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(12), s.Wrap(true)).Children(func() {
		ui.Column().Style(s.Gap(2), s.Grow(1), s.Shrink(1), s.MinWidth(140)).Children(func() {
			ui.Text(label).Style(s.FontSize(13), s.FontWeight(s.Medium), s.TextColor(pal.text))
			ui.Text(hint).Style(s.FontSize(11), s.TextColor(pal.textDim))
		})
		ui.Select(localSig, func() []string {
			return ensureSelectOption(presets, localSig.Get())
		}).
			Key(key).
			Label(label).
			Style(s.Width(250), s.MaxWidth(s.Percent(100)), s.NoShrink(true)).
			OnChange(func() {
				v := localSig.Peek()
				value.Set(v)
				if onChange != nil {
					onChange(v)
				}
			})
	})
}

func indexOfCode(codes []string, v string) int {
	for i, c := range codes {
		if c == v {
			return i
		}
	}
	return 0
}

func (a *app) langLabels() []string {
	cat := a.catalog()
	return []string{cat.LanguageSystem(), cat.LanguageZhHans(), cat.LanguageEn()}
}

func (a *app) appearanceLabels() []string {
	cat := a.catalog()
	return []string{cat.AppearanceSystem(), cat.AppearanceLight(), cat.AppearanceDark()}
}

func (a *app) appIconLabels() []string {
	cat := a.catalog()
	return []string{cat.AppIconBoth(), cat.AppIconDock(), cat.AppIconMenubar()}
}

func (a *app) dnsStrategyLabels() []string {
	cat := a.catalog()
	return []string{
		cat.DnsStrategyIPv4Only(),
		cat.DnsStrategyPreferIPv4(),
		cat.DnsStrategyAsIs(),
		cat.DnsStrategyPreferIPv6(),
		cat.DnsStrategyIPv6Only(),
	}
}

func (a *app) dnsSubStrategyLabels() []string {
	cat := a.catalog()
	return []string{
		cat.DnsStrategyInherit(),
		cat.DnsStrategyIPv4Only(),
		cat.DnsStrategyPreferIPv4(),
		cat.DnsStrategyAsIs(),
		cat.DnsStrategyPreferIPv6(),
		cat.DnsStrategyIPv6Only(),
	}
}

func dnsStrategyNameWith(cat locales.Messages, code string) string {
	switch code {
	case "ipv4_only":
		return cat.DnsStrategyIPv4Only()
	case "prefer_ipv4":
		return cat.DnsStrategyPreferIPv4()
	case "as_is":
		return cat.DnsStrategyAsIs()
	case "prefer_ipv6":
		return cat.DnsStrategyPreferIPv6()
	case "ipv6_only":
		return cat.DnsStrategyIPv6Only()
	default:
		return cat.DnsStrategyInherit()
	}
}

func renderSettingsHelpButtonWithPopover[L ui.StringValue, T ui.StringValue, D ui.StringValue](btnKey string, btnLabel L, popTitle T, popDesc D, open *ui.Signal[bool], onOpen func()) {
	helpBtn := ui.ButtonBase().
		Key(btnKey).
		Label(btnLabel).
		Tooltip(btnLabel).
		Style(
			s.Size(18, 18), s.Radius(999),
			s.Align(s.Center), s.Justify(s.Center),
			s.Background(pal.elevated),
			s.Hover(s.Background(pal.cardHover)),
		).
		OnClick(func() {
			next := !open.Peek()
			open.Set(next)
			if next && onOpen != nil {
				onOpen()
			}
		}).
		Children(func() {
			ui.Text("?").Style(s.FontSize(10), s.FontWeight(s.Bold), s.TextColor(pal.textMuted))
		})

	dsHelpPopover(helpBtn, open, 320, ui.Placement{Side: ui.SideBottom, Align: s.Start, Offset: 6}, func() {
		ui.Text(popTitle).Style(s.FontSize(dsFontBody), s.FontWeight(s.Bold), s.TextColor(pal.text))
		ui.Text(popDesc).Style(s.FontSize(dsFontCaption), s.TextColor(pal.textMuted), s.LineHeight(1.4))
	})
}

func (a *app) renderSettingsPage() {
	ui.Column().Key("settings-page").Style(s.Grow(1), s.Size(s.Fill, s.Fill), s.MinHeight(0)).Children(func() {
		// 1. Fixed Top Header with 4-Tab Segmented Navigation
		dsPageHeader("settings-header", true, func() {
			dsPageTitle(locales.SettingsTitle)
		}, func() {
			tabOpts := []segmentedOption{
				{LabelFn: locales.SettingsTabGeneral},
				{LabelFn: locales.SettingsTabGateway},
				{LabelFn: locales.SettingsTabCore},
				{LabelFn: locales.SettingsTabTelemetry},
			}
			ui.Row().Style(s.NoShrink(true), s.MaxWidth(s.Percent(100))).Children(func() {
				segmentedOptions(a.settingsUI.subTab, tabOpts, func() {
					a.setSettingsSubTab(a.settingsUI.subTab.Peek())
				}).Key("settings-subtab-ctrl")
			})
		})

		// 2. Scrollable Centered Content Column (MaxWidth 700)
		ui.ScrollView().Key("settings-page-scroll").Style(
			s.Grow(1), s.Size(s.Fill, s.Fill), s.MinHeight(0),
			s.Padding(18, 20, 28, 20),
		).Children(func() {
			ui.Column().Key("settings-content-col").Style(
				s.Width(s.Fill), s.MaxWidth(700), s.AlignSelf(s.Center),
				s.Gap(14),
			).Children(func() {
				ui.DynamicOn(a.settingsUI.subTab.Get, func(sub int) {
					switch sub {
					case 0:
						a.renderSettingsGeneralTab()
					case 1:
						a.renderSettingsGatewayTab()
					case 2:
						a.renderSettingsCoreTab()
					case 3:
						a.renderSettingsTelemetryTab()
					default:
						a.renderSettingsGeneralTab()
					}
				})
			})
		})
	})
}

func (a *app) renderSettingsGeneralTab() {
	langIdxSig := ui.NewSignal(indexOfCode(langCodes, a.sig.language.Peek()))
	ui.Watch(a.sig.language.Get, func(lang, _ string) {
		idx := indexOfCode(langCodes, lang)
		if langIdxSig.Peek() != idx {
			langIdxSig.Set(idx)
		}
	})

	appIdxSig := ui.NewSignal(indexOfCode(appearanceCodes, a.sig.appearance.Peek()))
	ui.Watch(a.sig.appearance.Get, func(mode, _ string) {
		idx := indexOfCode(appearanceCodes, mode)
		if appIdxSig.Peek() != idx {
			appIdxSig.Set(idx)
		}
	})

	iconIdxSig := ui.NewSignal(indexOfCode(appIconCodes, a.state.AppIcon))
	ui.Watch(a.settingsUI.rev.Get, func(_, _ uint64) {
		idx := indexOfCode(appIconCodes, a.state.AppIcon)
		if iconIdxSig.Peek() != idx {
			iconIdxSig.Set(idx)
		}
	})

	// Appearance & System Card
	ui.Column().Style(
		s.Gap(12), s.Padding(16), s.Radius(10),
		s.Background(pal.card), s.BorderWidth(1), s.BorderColor(pal.borderSubtle),
	).Children(func() {
		ui.Text(locales.AppearanceLabel).
			Style(s.FontSize(14), s.FontWeight(s.Semibold), s.TextColor(pal.text))

		ui.Row().Style(s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(12), s.Wrap(true)).Children(func() {
			ui.Column().Style(s.Gap(2), s.Grow(1), s.Shrink(1), s.MinWidth(140)).Children(func() {
				ui.Text(locales.LanguageLabel).
					Style(s.FontSize(13), s.FontWeight(s.Medium), s.TextColor(pal.text))
				ui.Text(locales.LanguageDesc).
					Style(s.FontSize(11), s.TextColor(pal.textMuted))
			})
			segmentedOptions(langIdxSig, []segmentedOption{
				{LabelFn: locales.LanguageSystem},
				{LabelFn: locales.LanguageZhHans},
				{LabelFn: locales.LanguageEn},
			}, func() {
				idx := langIdxSig.Peek()
				if idx >= 0 && idx < len(langCodes) {
					a.setLanguage(langCodes[idx])
				}
			}).Key("page-set-language")
		})

		ui.Box().Style(s.Width(s.Fill), s.Height(1), s.Background(pal.borderSubtle))

		ui.Row().Style(s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(12), s.Wrap(true)).Children(func() {
			ui.Column().Style(s.Gap(2), s.Grow(1), s.Shrink(1), s.MinWidth(140)).Children(func() {
				ui.Text(locales.ThemeLabel).
					Style(s.FontSize(13), s.FontWeight(s.Medium), s.TextColor(pal.text))
				ui.Text(locales.AppearanceDesc).
					Style(s.FontSize(11), s.TextColor(pal.textMuted))
			})
			segmentedOptions(appIdxSig, []segmentedOption{
				{LabelFn: locales.AppearanceSystem},
				{LabelFn: locales.AppearanceLight},
				{LabelFn: locales.AppearanceDark},
			}, func() {
				idx := appIdxSig.Peek()
				if idx >= 0 && idx < len(appearanceCodes) {
					a.setAppearance(appearanceCodes[idx])
				}
			}).Key("page-set-appearance")
		})

		if runtime.GOOS == "darwin" {
			ui.Box().Style(s.Width(s.Fill), s.Height(1), s.Background(pal.borderSubtle))

			ui.Row().Style(s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(12), s.Wrap(true)).Children(func() {
				ui.Text(locales.AppIconLabel).
					Style(s.FontSize(13), s.FontWeight(s.Medium), s.TextColor(pal.text))
				segmentedOptions(iconIdxSig, []segmentedOption{
					{LabelFn: locales.AppIconBoth},
					{LabelFn: locales.AppIconDock},
					{LabelFn: locales.AppIconMenubar},
				}, func() {
					idx := iconIdxSig.Peek()
					if idx >= 0 && idx < len(appIconCodes) {
						a.state.AppIcon = appIconCodes[idx]
						a.saveState()
						a.applyAppIconPolicy()
					}
				}).Key("page-set-app-icon")
			})
		}

		ui.Box().Style(s.Width(s.Fill), s.Height(1), s.Background(pal.borderSubtle))

		switchRow("page-set-open-login", locales.AutoStartLabel, a.settingsUI.openAtLogin, func() {
			_ = a.desktop().SetOpenAtLogin(a.settingsUI.openAtLogin.Peek())
		})
	})

	// Software Update Card
	ui.Column().Key("settings-software-update-card").Style(
		s.Gap(12), s.Padding(16), s.Radius(10),
		s.Background(pal.card), s.BorderWidth(1), s.BorderColor(pal.borderSubtle),
	).Children(func() {
		ui.Row().Style(s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(12), s.Wrap(true)).Children(func() {
			ui.Column().Style(s.Gap(2), s.Grow(1), s.Shrink(1), s.MinWidth(140)).Children(func() {
				ui.Text(locales.SoftwareUpdateTitle).
					Style(s.FontSize(14), s.FontWeight(s.Semibold), s.TextColor(pal.text))
				ui.Text(func() string {
					_ = a.settingsUI.clientUpdateRev.Get()
					cat := locales.Current()
					if !a.clientLastUpdateCheck.IsZero() {
						return cat.SoftwareUpdateLastChecked(a.clientLastUpdateCheck.Local().Format("2006-01-02 15:04"))
					}
					return cat.SoftwareUpdateDesc()
				}).Style(s.FontSize(11), s.FontFeatures("tnum"), s.TextColor(pal.textMuted))
			})
			quietToolbarButton(iconRefresh, locales.SoftwareUpdateCheckButton, false).
				Key("page-btn-check-client-update").
				Label(locales.SoftwareUpdateCheckButton).
				Style(s.Height(28)).
				OnClick(func() {
					a.triggerCheckClientUpdates()
				})
		})

		ui.Box().Style(s.Width(s.Fill), s.Height(1), s.Background(pal.borderSubtle))

		ui.Row().Style(s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(12), s.Wrap(true)).Children(func() {
			ui.Text(locales.SoftwareUpdateCurrentVersionLabel).
				Style(s.FontSize(13), s.FontWeight(s.Medium), s.TextColor(pal.text))
			ui.Row().Style(s.Align(s.Center), s.Gap(8), s.NoShrink(true)).Children(func() {
				ui.Text(func() string {
					_ = a.settingsUI.clientUpdateRev.Get()
					return formatClientVersion(a.clientVersion, locales.SoftwareUpdateVersionDev())
				}).Style(s.Font("monospace"), s.FontSize(12), s.FontWeight(s.Medium), s.FontFeatures("tnum"), s.TextColor(pal.textMuted), s.NoWrap(true))

				ui.Show(func() bool {
					_ = a.settingsUI.clientUpdateRev.Get()
					return strings.TrimSpace(a.clientAvailableVersion) != ""
				}, func() {
					tagPill(func() string {
						_ = a.settingsUI.clientUpdateRev.Get()
						return locales.CoreNewVersion(formatClientVersion(strings.TrimSpace(a.clientAvailableVersion), ""))
					}, pal.amberText, pal.amberBg)
				})
			})
		})

		ui.Box().Style(s.Width(s.Fill), s.Height(1), s.Background(pal.borderSubtle))

		ui.Row().Style(s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(12), s.Wrap(true)).Children(func() {
			ui.Column().Style(s.Gap(2), s.Grow(1), s.Shrink(1), s.MinWidth(140)).Children(func() {
				ui.Text(locales.SoftwareUpdateAutoCheckLabel).
					Style(s.FontSize(13), s.FontWeight(s.Medium), s.TextColor(pal.text)).
					OnClick(func() {
						a.applyClientAutoCheckUpdates(!a.settingsUI.clientAutoCheckUpdates.Peek())
					})
				ui.Text(locales.SoftwareUpdateAutoCheckDesc).
					Style(s.FontSize(11), s.TextColor(pal.textMuted))
			})
			ui.Switch(a.settingsUI.clientAutoCheckUpdates, "").
				Key("page-set-client-auto-check").
				Label(locales.SoftwareUpdateAutoCheckLabel).
				OnChange(func() {
					a.applyClientAutoCheckUpdates(a.settingsUI.clientAutoCheckUpdates.Peek())
				})
		})

		ui.Box().Style(s.Width(s.Fill), s.Height(1), s.Background(pal.borderSubtle))

		autoDownloadDisabled := func() bool { return !a.settingsUI.clientAutoCheckUpdates.Get() }
		ui.Row().Style(s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(12), s.Wrap(true)).Children(func() {
			ui.Column().Style(s.Gap(2), s.Grow(1), s.Shrink(1), s.MinWidth(140)).Children(func() {
				ui.Text(locales.SoftwareUpdateAutoDownloadLabel).
					Style(
						s.FontSize(13), s.FontWeight(s.Medium),
						s.TextColor(func() s.Color {
							if autoDownloadDisabled() {
								return pal.textDim
							}
							return pal.text
						}),
					).
					OnClick(func() {
						if !a.settingsUI.clientAutoCheckUpdates.Peek() {
							return
						}
						a.applyClientAutoDownloadUpdates(!a.settingsUI.clientAutoDownloadUpd.Peek())
					})
				ui.Text(locales.SoftwareUpdateAutoDownloadDesc).
					Style(s.FontSize(11), s.TextColor(pal.textMuted))
			})
			ui.Switch(a.settingsUI.clientAutoDownloadUpd, "").
				Key("page-set-client-auto-download").
				Label(locales.SoftwareUpdateAutoDownloadLabel).
				Disabled(autoDownloadDisabled).
				OnChange(func() {
					if !a.settingsUI.clientAutoCheckUpdates.Peek() {
						return
					}
					a.applyClientAutoDownloadUpdates(a.settingsUI.clientAutoDownloadUpd.Peek())
				})
		})
	})
}

type settingsGatewayViewState struct {
	running    bool
	enabled    bool
	port       int
	allowLAN   bool
	gwErr      error
	localAddrs []string
	lanIPs     []string
}

func (a *app) renderSettingsGatewayTab() {
	gwMemo := ui.NewMemoFunc(func() settingsGatewayViewState {
		_ = a.sig.gatewayStatusRev.Get()
		_ = a.settingsUI.rev.Get()
		enabled := a.settingsUI.gatewayEnabled.Get()
		allowLAN := a.settingsUI.gatewayAllowLAN.Get()
		gw := a.getGateway()
		gwErr := a.getLastGatewayErr()
		var localAddrs []string
		if gw != nil && enabled {
			localAddrs = gw.LocalProxyAddrs()
		}
		var lanIPs []string
		if allowLAN {
			lanIPs = a.cachedLANIPs()
		}
		port := a.state.GatewayPort
		if port <= 0 {
			port = 10809
		}
		return settingsGatewayViewState{
			running:    gw != nil && enabled,
			enabled:    enabled,
			port:       port,
			allowLAN:   allowLAN,
			gwErr:      gwErr,
			localAddrs: localAddrs,
			lanIPs:     lanIPs,
		}
	}, nil)

	localAddrsMemo := ui.NewMemoFunc(func() []string { return gwMemo.Get().localAddrs }, nil)
	lanIPsMemo := ui.NewMemoFunc(func() []string { return gwMemo.Get().lanIPs }, nil)

	// Gateway Card
	ui.Column().Style(
		s.Gap(12), s.Padding(16), s.Radius(10),
		s.Background(pal.card), s.BorderWidth(1), s.BorderColor(pal.borderSubtle),
	).Children(func() {
		ui.Row().Style(s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(8)).Children(func() {
			ui.Text(locales.GatewaySectionTitle).
				Style(s.FontSize(14), s.FontWeight(s.Semibold), s.TextColor(pal.text))
			ui.Row().Style(s.Align(s.Center), s.Gap(6)).Children(func() {
				ui.Show(func() bool { return gwMemo.Get().running }, func() {
					statusDot(pal.green)
					ui.Text(func() string { return "Running :" + fmt.Sprint(gwMemo.Get().port) }).
						Style(s.FontSize(12), s.FontWeight(s.Medium), s.FontFeatures("tnum"), s.TextColor(pal.greenText), s.NoWrap(true))
					ui.Show(func() bool { return gwMemo.Get().allowLAN }, func() {
						tagPill(locales.GatewayLANBadge, pal.accentText, pal.accentBg)
					})
				})
				ui.Show(func() bool {
					st := gwMemo.Get()
					return !st.running && st.enabled && st.gwErr != nil
				}, func() {
					statusDot(pal.red)
					ui.Text(locales.StatusError).
						Style(s.FontSize(12), s.FontWeight(s.Medium), s.TextColor(pal.redText), s.NoWrap(true))
				})
				ui.Show(func() bool {
					st := gwMemo.Get()
					return !st.running && (!st.enabled || st.gwErr == nil)
				}, func() {
					hollowStatusDot(pal.textDim.Alpha(0.5))
					ui.Text(locales.StatusStopped).
						Style(s.FontSize(12), s.TextColor(pal.textDim), s.NoWrap(true))
				})
			})
		})

		switchRow("page-set-gateway-enable", locales.GatewayAutoStart, a.settingsUI.gatewayEnabled, func() {
			a.state.GatewayEnabled = a.settingsUI.gatewayEnabled.Peek()
			a.saveState()
			if a.state.GatewayEnabled {
				if err := a.startGatewayWithFallback(); err != nil {
					a.toast("网关启动失败: " + err.Error())
				}
			} else {
				a.stopGateway()
			}
		})

		ui.Show(func() bool {
			st := gwMemo.Get()
			return st.enabled && !st.running && st.gwErr != nil
		}, func() {
			ui.Row().Style(
				s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(8), s.Wrap(true),
				s.Padding(8, 10, 8, 10), s.Radius(6),
				s.Background(pal.redBg), s.BorderWidth(1), s.BorderColor(pal.red.Alpha(0.25)),
			).Children(func() {
				ui.Text(func() string {
					st := gwMemo.Get()
					if st.gwErr == nil {
						return ""
					}
					return locales.ErrorPrefix() + st.gwErr.Error()
				}).Style(s.FontSize(11), s.TextColor(pal.redText), s.Grow(1), s.Shrink(1), s.MinWidth(0))

				quietToolbarButton(iconRefresh, locales.ActionRetry, false).
					Key("page-btn-retry-gw").
					Label(locales.ActionRetry).
					Style(s.Height(28)).
					OnClick(func() {
						if err := a.startGatewayWithFallback(); err != nil {
							a.toast(a.catalog().ActionRetry() + ": " + err.Error())
						}
					})
			})
		})

		ui.Box().Style(s.Width(s.Fill), s.Height(1), s.Background(pal.borderSubtle))

		labeledInput(
			"page-set-gateway-port",
			locales.GatewayPortLabel,
			a.settingsUI.gatewayPortInput,
			locales.GatewayPortHint,
		).OnChange(func() {
			raw := a.settingsUI.gatewayPortInput.Peek()
			if parsed, err := strconv.Atoi(raw); err == nil && parsed > 0 && parsed <= 65535 {
				a.state.GatewayPort = parsed
				a.saveState()
				if a.state.GatewayEnabled {
					_ = a.startGatewayWithFallback()
				}
			}
		})

		ui.Show(func() bool { return len(gwMemo.Get().localAddrs) > 0 }, func() {
			ui.Column().Key("page-set-gateway-local-addrs").Style(
				s.Gap(6), s.Padding(8, 10, 8, 10), s.Radius(6),
				s.Background(pal.elevated), s.BorderWidth(1), s.BorderColor(pal.borderSubtle),
			).Children(func() {
				ui.Text(locales.GatewayLocalAddressesLabel).
					Style(s.FontSize(11), s.FontWeight(s.Medium), s.TextColor(pal.textDim))
				ui.Row().Style(s.Align(s.Center), s.Gap(6), s.Wrap(true)).Children(func() {
					ui.For(localAddrsMemo, func(addr string) string { return addr }, func(addr string) {
						ui.ButtonBase().
							Key("page-set-gateway-local-addr-"+addr).
							Label(addr).
							Style(
								s.Padding(4, 8, 4, 8), s.Radius(5),
								s.Background(pal.card), s.BorderWidth(1), s.BorderColor(pal.border),
								s.Hover(s.Background(pal.cardHover)),
								s.Pressed(s.Background(pal.borderSubtle)),
							).
							OnClick(func() {
								a.writeClipboard(addr, a.catalog().GatewayLocalAddressCopied())
							}).
							Children(func() {
								ui.Text(addr).Style(s.FontSize(11), s.FontFeatures("tnum"), s.TextColor(pal.text), s.NoWrap(true))
							})
					})
				})
			})
		})

		ui.Box().Style(s.Width(s.Fill), s.Height(1), s.Background(pal.borderSubtle))

		ui.Row().Style(s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(12), s.Wrap(true)).Children(func() {
			ui.Column().Style(s.Gap(2), s.Grow(1), s.Shrink(1), s.MinWidth(140)).Children(func() {
				ui.Text(locales.GatewayAllowLANLabel).
					Style(s.FontSize(13), s.FontWeight(s.Medium), s.TextColor(pal.text)).
					OnClick(func() {
						next := !a.settingsUI.gatewayAllowLAN.Peek()
						a.state.GatewayAllowLAN = next
						a.settingsUI.gatewayAllowLAN.Set(next)
						a.applyGatewayAllowLANChange()
					})
				ui.Text(locales.GatewayAllowLANHint).
					Style(s.FontSize(11), s.TextColor(pal.textDim))
			})
			ui.Switch(a.settingsUI.gatewayAllowLAN, "").
				Key("page-set-gateway-allow-lan").
				Label(locales.GatewayAllowLANLabel).
				OnChange(func() {
					a.state.GatewayAllowLAN = a.settingsUI.gatewayAllowLAN.Peek()
					a.applyGatewayAllowLANChange()
				})
		})

		ui.Show(func() bool { return gwMemo.Get().allowLAN }, func() {
			ui.Column().Key("page-set-gateway-lan-addrs").Style(
				s.Gap(6), s.Padding(8, 10, 8, 10), s.Radius(6),
				s.Background(pal.elevated), s.BorderWidth(1), s.BorderColor(pal.borderSubtle),
			).Children(func() {
				ui.Text(locales.GatewayLANAddressesLabel).
					Style(s.FontSize(11), s.FontWeight(s.Medium), s.TextColor(pal.textDim))
				ui.Show(func() bool { return len(gwMemo.Get().lanIPs) == 0 }, func() {
					ui.Text(locales.GatewayLANNoAddress).
						Style(s.FontSize(11), s.TextColor(pal.textMuted))
				})
				ui.Show(func() bool { return len(gwMemo.Get().lanIPs) > 0 }, func() {
					ui.Row().Style(s.Align(s.Center), s.Gap(6), s.Wrap(true)).Children(func() {
						ui.For(lanIPsMemo, func(ip string) string { return ip }, func(ip string) {
							addrFn := func() string {
								return net.JoinHostPort(ip, strconv.Itoa(gwMemo.Get().port))
							}
							ui.ButtonBase().
								Key("page-set-gateway-lan-addr-"+ip).
								Label(addrFn).
								Style(
									s.Padding(4, 8, 4, 8), s.Radius(5),
									s.Background(pal.card), s.BorderWidth(1), s.BorderColor(pal.border),
									s.Hover(s.Background(pal.cardHover)),
									s.Pressed(s.Background(pal.borderSubtle)),
								).
								OnClick(func() {
									addr := net.JoinHostPort(ip, strconv.Itoa(gwMemo.Peek().port))
									a.writeClipboard(addr, a.catalog().GatewayLANAddressCopied())
								}).
								Children(func() {
									ui.Text(addrFn).Style(s.FontSize(11), s.FontFeatures("tnum"), s.TextColor(pal.text), s.NoWrap(true))
								})
						})
					})
				})
			})
		})
	})

	// Split-DoH Upstreams Card
	ui.Column().Style(
		s.Gap(12), s.Padding(16), s.Radius(10),
		s.Background(pal.card), s.BorderWidth(1), s.BorderColor(pal.borderSubtle),
	).Children(func() {
		ui.Column().Style(s.Gap(2)).Children(func() {
			ui.Text(locales.DohSectionTitle).
				Style(s.FontSize(14), s.FontWeight(s.Semibold), s.TextColor(pal.text))
			ui.Text(locales.DohSectionDesc).
				Style(s.FontSize(11), s.TextColor(pal.textDim))
		})

		dnsSelectRow(
			"page-set-dns-domestic",
			locales.DnsDomesticLabel,
			a.settingsUI.domesticDNS,
			boxengine.DefaultDomesticDoH[0],
			domesticDNSPresets,
			locales.DnsDomesticHint,
			func(v string) {
				a.state.DomesticDNS = v
				a.saveState()
				a.initDNS()
			},
		)

		ui.Box().Style(s.Width(s.Fill), s.Height(1), s.Background(pal.borderSubtle))

		dnsSelectRow(
			"page-set-dns-remote",
			locales.DnsRemoteLabel,
			a.settingsUI.remoteDNS,
			boxengine.DefaultRemoteDoH[0],
			remoteDNSPresets,
			locales.DnsRemoteHint,
			func(v string) {
				a.state.RemoteDNS = v
				a.saveState()
				a.initDNS()
			},
		)

		ui.Box().Style(s.Width(s.Fill), s.Height(1), s.Background(pal.borderSubtle))

		dnsSelectRow(
			"page-set-dns-bootstrap",
			locales.DnsBootstrapLabel,
			a.settingsUI.bootstrapDNS,
			bootstrapDNSPresets[0],
			bootstrapDNSPresets,
			locales.DnsBootstrapHint,
			func(v string) {
				a.state.BootstrapDNS = v
				a.saveState()
				a.initDNS()
			},
		)
	})

	// DNS Strategy & Cache Card
	ui.Column().Style(
		s.Gap(12), s.Padding(16), s.Radius(10),
		s.Background(pal.card), s.BorderWidth(1), s.BorderColor(pal.borderSubtle),
	).Children(func() {
		ui.Column().Style(s.Gap(2)).Children(func() {
			ui.Text(locales.DnsPolicySectionTitle).
				Style(s.FontSize(14), s.FontWeight(s.Semibold), s.TextColor(pal.text))
			ui.Text(locales.DnsPolicySectionDesc).
				Style(s.FontSize(11), s.TextColor(pal.textDim))
		})

		ui.Row().Style(s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(12), s.Wrap(true)).Children(func() {
			ui.Column().Style(s.Gap(2), s.Grow(1), s.Shrink(1), s.MinWidth(140)).Children(func() {
				ui.Row().Style(s.Align(s.Center), s.Gap(6)).Children(func() {
					ui.Text(locales.DnsPreferIPv4Label).
						Style(s.FontSize(13), s.FontWeight(s.Medium), s.TextColor(pal.text))
					renderSettingsHelpButtonWithPopover(
						"btn-dns-strategy-help",
						locales.DnsStrategyHelpButton,
						locales.DnsStrategyHelpTitle,
						locales.DnsStrategyHelpDesc,
						a.settingsUI.dnsStrategyHelpOpen,
						func() {
							a.settingsUI.dnsOptimisticHelpOpen.Set(false)
						},
					)
				})
				ui.Text(locales.DnsStrategyHint).
					Style(s.FontSize(11), s.TextColor(pal.textDim))
			})
			ui.SelectNamed(a.settingsUI.dnsStrategy, dnsStrategyCodes, func(code string) string {
				return dnsStrategyNameWith(locales.Current(), code)
			}).
				Key("page-set-dns-strategy").
				Label(locales.DnsPreferIPv4Label).
				Style(s.Width(250), s.MaxWidth(s.Percent(100)), s.NoShrink(true)).
				OnChange(func() {
					nextCode := a.settingsUI.dnsStrategy.Peek()
					a.state.DNSStrategy = nextCode
					a.state.PreferIPv4 = nextCode == "ipv4_only" || nextCode == "prefer_ipv4"
					if a.mgr != nil {
						a.mgr.SetDNSStrategy(a.effectiveProxyDNSStrategy())
					}
					a.saveState()
					a.initDNS()
				})
		})

		ui.Row().Style(s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(12), s.Wrap(true)).Children(func() {
			ui.Column().Style(s.Gap(2), s.Grow(1), s.Shrink(1), s.MinWidth(140)).Children(func() {
				ui.Text(locales.DnsDirectStrategyLabel).
					Style(s.FontSize(13), s.FontWeight(s.Medium), s.TextColor(pal.text))
				ui.Text(locales.DnsDirectStrategyHint).
					Style(s.FontSize(11), s.TextColor(pal.textDim))
			})
			ui.SelectNamed(a.settingsUI.directDNSStrategy, dnsSubStrategyCodes, func(code string) string {
				return dnsStrategyNameWith(locales.Current(), code)
			}).
				Key("page-set-dns-direct-strategy").
				Label(locales.DnsDirectStrategyLabel).
				Style(s.Width(250), s.MaxWidth(s.Percent(100)), s.NoShrink(true)).
				OnChange(func() {
					a.state.DirectDNSStrategy = a.settingsUI.directDNSStrategy.Peek()
					a.saveState()
					a.initDNS()
				})
		})

		ui.Row().Style(s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(12), s.Wrap(true)).Children(func() {
			ui.Column().Style(s.Gap(2), s.Grow(1), s.Shrink(1), s.MinWidth(140)).Children(func() {
				ui.Text(locales.DnsProxyStrategyLabel).
					Style(s.FontSize(13), s.FontWeight(s.Medium), s.TextColor(pal.text))
				ui.Text(locales.DnsProxyStrategyHint).
					Style(s.FontSize(11), s.TextColor(pal.textDim))
			})
			ui.SelectNamed(a.settingsUI.proxyDNSStrategy, dnsSubStrategyCodes, func(code string) string {
				return dnsStrategyNameWith(locales.Current(), code)
			}).
				Key("page-set-dns-proxy-strategy").
				Label(locales.DnsProxyStrategyLabel).
				Style(s.Width(250), s.MaxWidth(s.Percent(100)), s.NoShrink(true)).
				OnChange(func() {
					a.state.ProxyDNSStrategy = a.settingsUI.proxyDNSStrategy.Peek()
					if a.mgr != nil {
						a.mgr.SetDNSStrategy(a.effectiveProxyDNSStrategy())
					}
					a.saveState()
					a.initDNS()
				})
		})

		ui.Box().Style(s.Width(s.Fill), s.Height(1), s.Background(pal.borderSubtle))

		ui.Row().Style(s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(12), s.Wrap(true)).Children(func() {
			ui.Column().Style(s.Gap(2), s.Grow(1), s.Shrink(1), s.MinWidth(140)).Children(func() {
				ui.Row().Style(s.Align(s.Center), s.Gap(6)).Children(func() {
					ui.Text(locales.DnsOptimisticLabel).
						Style(s.FontSize(13), s.FontWeight(s.Medium), s.TextColor(pal.text)).
						OnClick(func() {
							next := !a.settingsUI.dnsOptimisticCache.Peek()
							a.state.DNSOptimisticCache = next
							a.settingsUI.dnsOptimisticCache.Set(next)
							a.saveState()
							a.initDNS()
						})
					renderSettingsHelpButtonWithPopover(
						"btn-dns-optimistic-help",
						locales.DnsOptimisticHelpButton,
						locales.DnsOptimisticHelpTitle,
						locales.DnsOptimisticHelpDesc,
						a.settingsUI.dnsOptimisticHelpOpen,
						func() {
							a.settingsUI.dnsStrategyHelpOpen.Set(false)
						},
					)
				})
				ui.Text(locales.DnsOptimisticHint).
					Style(s.FontSize(11), s.TextColor(pal.textDim))
			})
			ui.Switch(a.settingsUI.dnsOptimisticCache, "").
				Key("page-set-dns-optimistic").
				Label(locales.DnsOptimisticLabel).
				OnChange(func() {
					a.state.DNSOptimisticCache = a.settingsUI.dnsOptimisticCache.Peek()
					a.saveState()
					a.initDNS()
				})
		})
	})
}

type settingsCoreViewState struct {
	busy                bool
	localVersion        string
	hasUpdate           bool
	latestNaiveTag      string
	updatingCore        bool
	localXrayVersion    string
	hasXrayUpdate       bool
	latestXrayTag       string
	updatingXrayCore    bool
	hasGeoData          bool
	localGeodataVersion string
	hasGeodataUpdate    bool
	latestGeodataTag    string
	updatingGeoData     bool
}

func (a *app) renderSettingsCoreTab() {
	sbVer := "v1.14.4"
	if constant.Version != "" && constant.Version != "unknown" {
		sbVer = constant.Version
	}

	coreMemo := ui.NewMemo(func() settingsCoreViewState {
		_ = a.sig.coreVersionsRev.Get()
		_ = a.sig.geoDataReady.Get()
		var latestNaive, latestXray, latestGeo string
		if a.latestRelease != nil {
			latestNaive = a.latestRelease.TagName
		}
		if a.latestXrayRelease != nil {
			latestXray = a.latestXrayRelease.TagName
		}
		if a.latestGeodataRelease != nil {
			latestGeo = a.latestGeodataRelease.TagName
		}
		return settingsCoreViewState{
			busy: a.checkingUpdate || a.checkingXrayUpdate || a.checkingGeodataUpdate ||
				a.updatingCore || a.updatingXrayCore || a.updatingGeoData,
			localVersion:        a.localVersion,
			hasUpdate:           a.hasUpdate,
			latestNaiveTag:      latestNaive,
			updatingCore:        a.updatingCore,
			localXrayVersion:    a.localXrayVersion,
			hasXrayUpdate:       a.hasXrayUpdate,
			latestXrayTag:       latestXray,
			updatingXrayCore:    a.updatingXrayCore,
			hasGeoData:          a.hasGeoData(),
			localGeodataVersion: a.localGeodataVersion,
			hasGeodataUpdate:    a.hasGeodataUpdate,
			latestGeodataTag:    latestGeo,
			updatingGeoData:     a.updatingGeoData,
		}
	})

	ui.Column().Style(
		s.Gap(0), s.Padding(16), s.Radius(10),
		s.Background(pal.card), s.BorderWidth(1), s.BorderColor(pal.borderSubtle),
	).Children(func() {
		// Unified Matrix Header
		ui.Row().Style(s.Padding(0, 0, 12, 0), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(8)).Children(func() {
			ui.Text(locales.TriCoreSectionTitle).
				Style(s.FontSize(14), s.FontWeight(s.Semibold), s.TextColor(pal.text))
			busyFn := func() bool { return coreMemo.Get().busy }
			quietToolbarButtonReactive(iconRefresh, locales.CheckUpdates, busyFn).
				Key("page-btn-check-core").
				Label(locales.CheckUpdates).
				Style(s.Height(28)).
				Disabled(busyFn).
				DimDisabled(false).
				OnClick(func() {
					if coreMemo.Peek().busy {
						return
					}
					a.triggerCheckUpdate(true)
				})
		})

		ui.Box().Style(s.Width(s.Fill), s.Height(1), s.Background(pal.borderSubtle))

		// 1. In-process sing-box core
		ui.Row().Style(s.Padding(12, 0, 12, 0), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(10), s.Wrap(true)).Children(func() {
			ui.Row().Style(s.Align(s.Center), s.Gap(10), s.Grow(1), s.Shrink(1), s.MinWidth(0)).Children(func() {
				statusDot(pal.green)
				ui.Column().Style(s.Gap(2), s.Grow(1), s.Shrink(1), s.MinWidth(0)).Children(func() {
					ui.Row().Style(s.Align(s.Center), s.Gap(8), s.Wrap(true)).Children(func() {
						ui.Text("sing-box "+sbVer).Style(s.Font("monospace"), s.FontSize(13), s.FontWeight(s.Semibold), s.FontFeatures("tnum"), s.TextColor(pal.text))
						ui.Text(locales.CoreSingBoxStatus).
							Style(s.FontSize(11), s.FontWeight(s.Medium), s.TextColor(pal.greenText), s.NoWrap(true))
					})
					ui.Text(locales.CoreSingBoxDesc).
						Style(s.FontSize(11), s.TextColor(pal.textDim))
				})
			})
			ui.Text(locales.SettingsCoreBuiltInLabel).
				Style(s.FontSize(11), s.TextColor(pal.textDim), s.NoWrap(true))
		})

		ui.Box().Style(s.Width(s.Fill), s.Height(1), s.Background(pal.borderSubtle))

		// 2. Official NaiveProxy Sidecar
		ui.Column().Style(s.Padding(12, 0, 12, 0), s.Gap(10)).Children(func() {
			ui.Row().Style(s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(10), s.Wrap(true)).Children(func() {
				ui.Row().Style(s.Align(s.Center), s.Gap(10), s.Grow(1), s.Shrink(1), s.MinWidth(0)).Children(func() {
					statusDot(func() s.Color {
						if coreMemo.Get().localVersion == "" {
							return pal.amber
						}
						return pal.green
					})
					ui.Column().Style(s.Gap(2), s.Grow(1), s.Shrink(1), s.MinWidth(0)).Children(func() {
						ui.Row().Style(s.Align(s.Center), s.Gap(8), s.Wrap(true)).Children(func() {
							ui.Text(locales.CoreNaiveTitle).
								Style(s.FontSize(13), s.FontWeight(s.Semibold), s.TextColor(pal.text))
							ui.Text(func() string {
								st := coreMemo.Get()
								cat := locales.Current()
								if st.localVersion == "" {
									return cat.CoreNotInstalled()
								}
								return cat.CoreLocal() + st.localVersion
							}).Style(
								s.FontSize(11), s.FontWeight(s.Medium), s.FontFeatures("tnum"), s.NoWrap(true),
								s.Dynamic(func() s.Attr {
									if coreMemo.Get().localVersion == "" {
										return s.TextColor(pal.amberText)
									}
									return s.Of(s.Font("monospace"), s.TextColor(pal.greenText))
								}),
							)
							ui.Show(func() bool {
								st := coreMemo.Get()
								return st.hasUpdate && st.latestNaiveTag != ""
							}, func() {
								ui.Text(func() string {
									return locales.CoreNewVersion(coreMemo.Get().latestNaiveTag)
								}).Style(s.FontSize(11), s.FontWeight(s.Semibold), s.FontFeatures("tnum"), s.TextColor(pal.amberText), s.NoWrap(true))
							})
						})
						ui.Text(locales.CoreNaiveDesc).
							Style(s.FontSize(11), s.TextColor(pal.textDim))
					})
				})

				ui.Row().Style(s.Align(s.Center), s.Gap(6), s.NoShrink(true)).Children(func() {
					needsNaiveAction := func() bool {
						st := coreMemo.Get()
						return st.localVersion == "" || st.hasUpdate || st.updatingCore
					}
					ui.Show(needsNaiveAction, func() {
						primaryPillButton(
							iconDownload,
							func() string {
								st := coreMemo.Get()
								cat := locales.Current()
								if st.updatingCore {
									return cat.Updating()
								}
								if st.hasUpdate && st.latestNaiveTag != "" {
									return cat.CoreSeamlessUpdateTo(st.latestNaiveTag)
								}
								return cat.InstallCore()
							},
							pal.accent,
							func() bool { return coreMemo.Get().updatingCore },
						).Key("btn-seamless-update").Style(s.Height(28)).OnClick(func() {
							a.triggerSeamlessUpdate()
						})
					})
					ui.Show(func() bool { return !needsNaiveAction() }, func() {
						ui.Text(locales.SettingsCoreUpToDate).
							Style(s.FontSize(11), s.TextColor(pal.textDim), s.NoWrap(true))
					})

					quietToolbarButtonReactive(
						func() *ui.SVG {
							if a.settingsUI.expandNaiveAdv.Get() {
								return iconChevronUp
							}
							return iconChevronDown
						},
						locales.SettingsCoreAdvancedToggle,
						nil,
					).Key("btn-toggle-naive-adv").Label("btn-toggle-naive-adv").Style(s.Height(28)).OnClick(func() {
						a.settingsUI.toggleNaiveAdv()
					})
				})
			})

			ui.Show(a.settingsUI.expandNaiveAdv.Get, func() {
				ui.Column().Key("settings-naive-adv-panel").Style(
					s.Padding(12), s.Radius(8), s.Background(pal.surface), s.BorderWidth(1), s.BorderColor(pal.borderSubtle), s.Gap(10),
				).Children(func() {
					labeledInput(
						"page-set-custom-bin",
						locales.CustomCorePathLabel,
						a.settingsUI.customNaiveBinaryPath,
						locales.CustomCorePathHint,
					).Style(s.Background(pal.card), s.BorderWidth(1), s.BorderColor(pal.borderSubtle)).OnChange(func() {
						a.state.CustomNaiveBinaryPath = a.settingsUI.customNaiveBinaryPath.Peek()
						a.saveState()
						a.syncBinaryPathAndVersion()
					})
					switchRow("page-set-auto-check", locales.CoreAutoCheckLabel, a.settingsUI.autoCheckUpdate, func() {
						a.state.AutoCheckUpdate = a.settingsUI.autoCheckUpdate.Peek()
						a.saveState()
					})
					switchRow("page-set-auto-update-core", locales.CoreAutoUpdateLabel, a.settingsUI.autoUpdateCore, func() {
						a.state.AutoUpdateCore = a.settingsUI.autoUpdateCore.Peek()
						a.saveState()
					})
				})
			})
		})

		ui.Box().Style(s.Width(s.Fill), s.Height(1), s.Background(pal.borderSubtle))

		// 3. Official Xray-core Sidecar
		ui.Column().Style(s.Padding(12, 0, 12, 0), s.Gap(10)).Children(func() {
			ui.Row().Style(s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(10), s.Wrap(true)).Children(func() {
				ui.Row().Style(s.Align(s.Center), s.Gap(10), s.Grow(1), s.Shrink(1), s.MinWidth(0)).Children(func() {
					statusDot(func() s.Color {
						if coreMemo.Get().localXrayVersion == "" {
							return pal.amber
						}
						return pal.green
					})
					ui.Column().Style(s.Gap(2), s.Grow(1), s.Shrink(1), s.MinWidth(0)).Children(func() {
						ui.Row().Style(s.Align(s.Center), s.Gap(8), s.Wrap(true)).Children(func() {
							ui.Text(locales.CoreXrayTitle).
								Style(s.FontSize(13), s.FontWeight(s.Semibold), s.TextColor(pal.text))
							ui.Text(func() string {
								st := coreMemo.Get()
								cat := locales.Current()
								if st.localXrayVersion == "" {
									return cat.XrayNotInstalled()
								}
								return cat.XrayLocal() + st.localXrayVersion
							}).Style(
								s.FontSize(11), s.FontWeight(s.Medium), s.FontFeatures("tnum"), s.NoWrap(true),
								s.Dynamic(func() s.Attr {
									if coreMemo.Get().localXrayVersion == "" {
										return s.TextColor(pal.amberText)
									}
									return s.Of(s.Font("monospace"), s.TextColor(pal.greenText))
								}),
							)
							ui.Show(func() bool {
								st := coreMemo.Get()
								return st.hasXrayUpdate && st.latestXrayTag != ""
							}, func() {
								ui.Text(func() string {
									return locales.CoreNewVersion(coreMemo.Get().latestXrayTag)
								}).Style(s.FontSize(11), s.FontWeight(s.Semibold), s.FontFeatures("tnum"), s.TextColor(pal.amberText), s.NoWrap(true))
							})
						})
						ui.Text(locales.CoreXrayDesc).
							Style(s.FontSize(11), s.TextColor(pal.textDim))
					})
				})

				ui.Row().Style(s.Align(s.Center), s.Gap(6), s.NoShrink(true)).Children(func() {
					needsXrayAction := func() bool {
						st := coreMemo.Get()
						return st.localXrayVersion == "" || st.hasXrayUpdate || st.updatingXrayCore
					}
					ui.Show(needsXrayAction, func() {
						primaryPillButton(
							iconDownload,
							func() string {
								st := coreMemo.Get()
								cat := locales.Current()
								if st.updatingXrayCore {
									return cat.Updating()
								}
								if st.hasXrayUpdate && st.latestXrayTag != "" {
									return cat.CoreUpdateTo(st.latestXrayTag)
								}
								return cat.InstallXray()
							},
							pal.accent,
							func() bool { return coreMemo.Get().updatingXrayCore },
						).Key("btn-update-xray").Style(s.Height(28)).OnClick(func() {
							a.triggerSeamlessXrayUpdate()
						})
					})
					ui.Show(func() bool { return !needsXrayAction() }, func() {
						ui.Text(locales.SettingsCoreUpToDate).
							Style(s.FontSize(11), s.TextColor(pal.textDim), s.NoWrap(true))
					})

					quietToolbarButtonReactive(
						func() *ui.SVG {
							if a.settingsUI.expandXrayAdv.Get() {
								return iconChevronUp
							}
							return iconChevronDown
						},
						locales.SettingsCoreAdvancedToggle,
						nil,
					).Key("btn-toggle-xray-adv").Label("btn-toggle-xray-adv").Style(s.Height(28)).OnClick(func() {
						a.settingsUI.toggleXrayAdv()
					})
				})
			})

			ui.Show(a.settingsUI.expandXrayAdv.Get, func() {
				ui.Column().Key("settings-xray-adv-panel").Style(
					s.Padding(12), s.Radius(8), s.Background(pal.surface), s.BorderWidth(1), s.BorderColor(pal.borderSubtle), s.Gap(10),
				).Children(func() {
					labeledInput(
						"page-set-custom-xray-bin",
						locales.CustomXrayPathLabel,
						a.settingsUI.customXrayBinaryPath,
						locales.CustomCorePathHint,
					).Style(s.Background(pal.card), s.BorderWidth(1), s.BorderColor(pal.borderSubtle)).OnChange(func() {
						a.state.CustomXrayBinaryPath = a.settingsUI.customXrayBinaryPath.Peek()
						a.saveState()
						a.syncXrayBinaryPathAndVersion()
					})
					switchRow("page-set-auto-check-xray", locales.XrayAutoCheckLabel, a.settingsUI.autoCheckXray, func() {
						a.state.AutoCheckXray = a.settingsUI.autoCheckXray.Peek()
						a.saveState()
					})
					switchRow("page-set-auto-update-xray", locales.XrayAutoUpdateLabel, a.settingsUI.autoUpdateXray, func() {
						a.state.AutoUpdateXray = a.settingsUI.autoUpdateXray.Peek()
						a.saveState()
					})
				})
			})
		})

		ui.Box().Style(s.Width(s.Fill), s.Height(1), s.Background(pal.borderSubtle))

		// 4. Routing GeoData Database (Loyalsoldier)
		ui.Row().Style(s.Padding(12, 0, 0, 0), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(10), s.Wrap(true)).Children(func() {
			ui.Row().Style(s.Align(s.Center), s.Gap(10), s.Grow(1), s.Shrink(1), s.MinWidth(0)).Children(func() {
				statusDot(func() s.Color {
					if !coreMemo.Get().hasGeoData {
						return pal.amber
					}
					return pal.green
				})
				ui.Column().Style(s.Gap(2), s.Grow(1), s.Shrink(1), s.MinWidth(0)).Children(func() {
					ui.Row().Style(s.Align(s.Center), s.Gap(8), s.Wrap(true)).Children(func() {
						ui.Text(locales.GeodataSectionTitle).
							Style(s.FontSize(13), s.FontWeight(s.Semibold), s.TextColor(pal.text))
						ui.Text(func() string {
							st := coreMemo.Get()
							cat := locales.Current()
							if !st.hasGeoData {
								return cat.GeodataStatusMissing()
							}
							if st.localGeodataVersion != "" {
								return cat.GeodataLocal() + st.localGeodataVersion
							}
							return cat.GeodataStatusReady()
						}).Style(
							s.FontSize(11), s.FontWeight(s.Medium), s.FontFeatures("tnum"), s.NoWrap(true),
							s.Dynamic(func() s.Attr {
								st := coreMemo.Get()
								if !st.hasGeoData {
									return s.TextColor(pal.amberText)
								}
								if st.localGeodataVersion != "" {
									return s.Of(s.Font("monospace"), s.TextColor(pal.greenText))
								}
								return s.TextColor(pal.greenText)
							}),
						)
						ui.Show(func() bool {
							st := coreMemo.Get()
							return st.hasGeodataUpdate && st.latestGeodataTag != ""
						}, func() {
							ui.Text(func() string {
								return locales.CoreNewVersion(coreMemo.Get().latestGeodataTag)
							}).Style(s.FontSize(11), s.FontWeight(s.Semibold), s.FontFeatures("tnum"), s.TextColor(pal.amberText), s.NoWrap(true))
						})
					})
					ui.Text(locales.GeodataDesc).
						Style(s.FontSize(11), s.TextColor(pal.textDim))
				})
			})

			primaryPillButton(
				iconDownload,
				func() string {
					st := coreMemo.Get()
					cat := locales.Current()
					if st.updatingGeoData {
						return cat.Updating()
					}
					if st.hasGeodataUpdate && st.latestGeodataTag != "" {
						return cat.CoreUpdateTo(st.latestGeodataTag)
					}
					return cat.UpdateGeoData()
				},
				pal.accent,
				func() bool { return coreMemo.Get().updatingGeoData },
			).Key("page-btn-update-geodata").Style(s.Height(28), s.NoShrink(true)).OnClick(func() {
				a.triggerUpdateGeoData()
			})
		})
	})
}

func (a *app) renderSettingsTelemetryTab() {
	proxyOverrideActive := func() bool {
		return strings.TrimSpace(a.settingsUI.updateProxy.Get()) != ""
	}
	effectiveUpdateRoute := func() string {
		cat := locales.Current()
		updProxy := strings.TrimSpace(a.settingsUI.updateProxy.Get())
		if updProxy != "" {
			return cat.UpdateChannelEffectivePrefix() + cat.UpdateChannelRouteDedicated(updProxy)
		}
		var hops []string
		if a.settingsUI.useRunningServiceForUpd.Get() {
			hops = append(hops, cat.UpdateChannelHopLocal())
		}
		hops = append(hops, cat.UpdateChannelHopSysProxy())
		if strings.TrimSpace(a.settingsUI.githubMirror.Get()) != "" {
			hops = append(hops, cat.UpdateChannelHopMirror())
		}
		if a.sig.trafficMode != nil && a.sig.trafficMode.Get() == "tun" {
			hops = append(hops, cat.UpdateChannelHopDirectTun())
		} else {
			hops = append(hops, cat.UpdateChannelHopDirect())
		}
		return cat.UpdateChannelEffectivePrefix() + strings.Join(hops, " → ")
	}

	// Download & Update Channels Card
	ui.Column().Style(
		s.Gap(12), s.Padding(16), s.Radius(10),
		s.Background(pal.card), s.BorderWidth(1), s.BorderColor(pal.borderSubtle),
	).Children(func() {
		ui.Column().Style(s.Gap(2)).Children(func() {
			ui.Text(locales.DownloadChannelTitle).
				Style(s.FontSize(14), s.FontWeight(s.Semibold), s.TextColor(pal.text))
			ui.Text(locales.DownloadChannelDesc).
				Style(s.FontSize(11), s.TextColor(pal.textDim))
		})

		ui.Row().Key("page-set-upd-effective-route").Style(
			s.Align(s.Center), s.Gap(8), s.Padding(8, 10, 8, 10), s.Radius(8),
			s.Background(pal.elevated), s.BorderWidth(1), s.BorderColor(pal.borderSubtle),
		).Children(func() {
			statusDot(func() s.Color {
				if proxyOverrideActive() {
					return pal.amber
				}
				return pal.green
			})
			ui.Text(effectiveUpdateRoute).
				Style(s.FontSize(11), s.FontWeight(s.Medium), s.TextColor(pal.textMuted), s.Grow(1), s.Shrink(1))
		})

		ui.Row().Style(s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(12), s.Wrap(true)).Children(func() {
			ui.Column().Style(s.Gap(3), s.Grow(1), s.Shrink(1), s.MinWidth(160)).Children(func() {
				ui.Row().Style(s.Align(s.Center), s.Gap(8), s.Wrap(true)).Children(func() {
					ui.Text(locales.CoreUseRunningProxy).
						Style(
							s.FontSize(12),
							s.TextColor(func() s.Color {
								if proxyOverrideActive() {
									return pal.textDim
								}
								return pal.text
							}),
						).
						OnClick(func() {
							if strings.TrimSpace(a.settingsUI.updateProxy.Peek()) != "" {
								return
							}
							a.settingsUI.useRunningServiceForUpd.Set(!a.settingsUI.useRunningServiceForUpd.Peek())
							a.state.UseRunningServiceForUpd = a.settingsUI.useRunningServiceForUpd.Peek()
							a.saveState()
						})
					ui.Show(proxyOverrideActive, func() {
						tagPill(locales.UpdateChannelOverriddenBadge, pal.amberText, pal.amberBg)
					})
				})
				ui.Show(proxyOverrideActive, func() {
					ui.Text(locales.UpdateChannelOverriddenDesc).
						Style(s.FontSize(11), s.TextColor(pal.amberText))
				})
			})
			ui.Switch(a.settingsUI.useRunningServiceForUpd, "").
				Key("page-set-use-running").
				Label(locales.CoreUseRunningProxy).
				Disabled(proxyOverrideActive).
				OnChange(func() {
					if strings.TrimSpace(a.settingsUI.updateProxy.Peek()) != "" {
						return
					}
					a.state.UseRunningServiceForUpd = a.settingsUI.useRunningServiceForUpd.Peek()
					a.saveState()
				})
		})

		ui.Box().Style(s.Width(s.Fill), s.Height(1), s.Background(pal.borderSubtle))

		ui.Column().Style(s.Gap(4)).Children(func() {
			labeledInput(
				"page-set-gh-mirror",
				locales.GitHubMirrorLabel,
				a.settingsUI.githubMirror,
				locales.GitHubMirrorHint,
			).OnChange(func() {
				a.state.GitHubMirror = a.settingsUI.githubMirror.Peek()
				a.saveState()
			})
			ui.Text(locales.UpdateChannelMirrorNote).
				Style(s.FontSize(11), s.TextColor(pal.textDim))
		})
		labeledInput(
			"page-set-upd-proxy",
			locales.UpdateProxyLabel,
			a.settingsUI.updateProxy,
			"socks://127.0.0.1:1080",
		).OnChange(func() {
			a.state.UpdateProxy = a.settingsUI.updateProxy.Peek()
			a.saveState()
		})
	})

	// Telemetry & Network Testing Card
	ui.Column().Style(
		s.Gap(12), s.Padding(16), s.Radius(10),
		s.Background(pal.card), s.BorderWidth(1), s.BorderColor(pal.borderSubtle),
	).Children(func() {
		ui.Text(locales.TelemetrySectionTitle).
			Style(s.FontSize(14), s.FontWeight(s.Semibold), s.TextColor(pal.text))

		switchRow("page-set-auto-probe", locales.AutoProbeOnStart, a.settingsUI.autoProbeOnStart, func() {
			a.state.AutoProbeOnStart = a.settingsUI.autoProbeOnStart.Peek()
			a.saveState()
		})

		ui.Box().Style(s.Width(s.Fill), s.Height(1), s.Background(pal.borderSubtle))

		switchRow("page-set-auto-probe-periodic", locales.AutoProbePeriodic, a.settingsUI.autoProbePeriodic, func() {
			on := a.settingsUI.autoProbePeriodic.Peek()
			a.state.AutoProbePeriodic = on
			if a.tracker != nil {
				a.tracker.SetActiveRecoveryProbe(a.desktop().BackgroundEnabled() && on)
			}
			a.saveState()
		})

		ui.Show(a.settingsUI.autoProbePeriodic.Get, func() {
			labeledInput(
				"page-set-probe-interval",
				locales.AutoProbeIntervalLabel,
				a.settingsUI.autoProbeIntervalInput,
				"5",
			).OnChange(func() {
				raw := a.settingsUI.autoProbeIntervalInput.Peek()
				if parsed, err := strconv.Atoi(strings.TrimSpace(raw)); err == nil && parsed >= 1 && parsed <= 1440 {
					a.state.AutoProbeInterval = parsed
					if a.tracker != nil {
						a.tracker.SetProbeInterval(time.Duration(parsed) * time.Minute)
					}
					a.saveState()
				}
			})
		})

		ui.Box().Style(s.Width(s.Fill), s.Height(1), s.Background(pal.borderSubtle))

		probeInp := labeledCombobox(
			"page-set-probe-url",
			locales.ProbeURLLabel,
			locales.ProbeURLDropdownLabel,
			a.settingsUI.probeURL,
			defaultProbeURL,
			func() []comboboxOption { return probeURLPresetOptions(locales.Current()) },
			func(val string) {
				a.state.ProbeURL = val
				a.saveState()
			},
		)
		probeInp.OnChange(func() {
			a.state.ProbeURL = a.settingsUI.probeURL.Peek()
			a.saveState()
		})

		labeledInput(
			"page-set-download-url",
			locales.DownloadURLLabel,
			a.settingsUI.downloadTestURL,
			defaultDownloadURL,
		).OnChange(func() {
			a.state.DownloadTestURL = a.settingsUI.downloadTestURL.Peek()
			a.saveState()
		})
	})
}

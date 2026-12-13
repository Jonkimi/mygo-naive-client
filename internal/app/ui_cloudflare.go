package app

import (
	"fmt"
	"net"
	"strconv"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"naive-client/internal/config"
	"naive-client/internal/runner"
	"naive-client/internal/warp"
)

type cloudflareHeaderState struct {
	subTab          int
	accountType     string
	registered      bool
	cnDirectWarp    bool
	tunnelEnabled   bool
	tunnelConnected bool
}

func (a *app) renderCloudflarePage() {
	if a.cloudflareScroll == nil {
		a.cloudflareScroll = ui.NewScrollState()
	}

	headerMemo := ui.NewMemo(func() cloudflareHeaderState {
		subTab := a.sig.cloudflareSubTab.Get()
		_ = a.sig.cloudflareRev.Get()
		_ = a.sig.routingRules.Get()
		_ = a.sig.gatewayStatusRev.Get()
		_ = a.sig.tunnelEnabled.Get()
		_ = a.sig.tunnelToken.Get()

		acc := a.getCloudflareAccount()
		tunCfg := a.state.Cloudflare.Tunnel
		return cloudflareHeaderState{
			subTab:          subTab,
			accountType:     acc.AccountType,
			registered:      acc.IsRegistered(),
			cnDirectWarp:    a.isCnDirectWarpEnabled(),
			tunnelEnabled:   tunCfg.Enabled,
			tunnelConnected: a.getGateway() != nil && strings.TrimSpace(tunCfg.Token) != "",
		}
	})

	ui.Column().Key("cloudflare-page").Style(s.Grow(1), s.Size(s.Fill, s.Fill), s.MinHeight(0)).Children(func() {
		// 1. Fixed Header row (single quiet status dot + summary, Segmented subtabs)
		dsPageHeader("cloudflare-header", true, func() {
			ui.Row().Style(s.Align(s.Center), s.Gap(10), s.Wrap(true), s.MinWidth(0), s.Shrink(1)).Children(func() {
				dsPageTitle(func() string { return a.catalogTracked().NavCloudflare() })

				ui.Row().Style(s.Align(s.Center), s.Gap(dsSpaceSM), s.MinWidth(0), s.Shrink(1)).Children(func() {
					isHollow := func() bool {
						st := headerMemo.Get()
						if st.subTab == 0 {
							return st.accountType != "unlimited" && !st.registered
						}
						return !st.tunnelEnabled
					}
					ui.Show(isHollow, func() {
						hollowStatusDot(pal.textDim.Alpha(0.5))
					})
					ui.Show(func() bool { return !isHollow() }, func() {
						statusDot(func() s.Color {
							st := headerMemo.Get()
							if st.subTab == 0 {
								return pal.green
							}
							if st.tunnelConnected {
								return pal.green
							}
							return pal.amber
						})
					})
					ui.Text(func() string {
						st := headerMemo.Get()
						cat := a.catalogTracked()
						if st.subTab == 0 {
							var statusParts []string
							switch {
							case st.accountType == "unlimited":
								statusParts = append(statusParts, "WARP+")
							case st.registered:
								statusParts = append(statusParts, cat.CloudflareStatusReady())
							default:
								statusParts = append(statusParts, cat.CloudflareWarpAccountNotRegistered())
							}
							if st.cnDirectWarp {
								statusParts = append(statusParts, cat.CloudflareStatusDirectTakeover())
							}
							return strings.Join(statusParts, " · ")
						}
						switch {
						case !st.tunnelEnabled:
							return cat.TailnetModeOff()
						case st.tunnelConnected:
							return cat.CloudflareTunnelConnected()
						default:
							return cat.CloudflareTunnelDisconnected()
						}
					}).Style(s.FontSize(dsFontBody), s.TextColor(pal.textMuted), s.SingleLine(true), s.Ellipsis("…"))
				})
			})
		}, func() {
			ui.Row().Style(s.NoShrink(true)).Children(func() {
				segmentedOptions(a.sig.cloudflareSubTab, []segmentedOption{
					{LabelFn: func() string { return a.catalogTracked().CloudflareSubtabWarp() }},
					{LabelFn: func() string { return a.catalogTracked().CloudflareSubtabTunnel() }},
				}, func() {
					a.cloudflareSubTab = a.sig.cloudflareSubTab.Peek()
				}).Key("cloudflare-subtab-ctrl")
			})
		})

		// 2. Body scrollable view
		ui.ScrollView().Key("cloudflare-page-scroll").
			TrackScroll(a.cloudflareScroll).
			Style(
				s.Grow(1), s.Size(s.Fill, s.Fill), s.MinHeight(0),
				s.Padding(16, 18, 24, 18), s.Gap(14),
			).
			Children(func() {
				ui.DynamicOn(a.sig.cloudflareSubTab.Get, func(sub int) {
					if sub == 0 {
						a.renderCloudflareWarpView()
					} else {
						a.renderCloudflareTunnelView()
					}
				})
			})
	})
}

func (a *app) renderWarpTransportGuide(keyPrefix string, modeIdxFn func() int, compact bool) {
	if compact {
		ui.Column().Key(keyPrefix+"-guide").Style(
			s.Gap(3), s.Padding(8, 10, 8, 10), s.Radius(6),
			s.Background(pal.surface), s.BorderWidth(1), s.BorderColor(pal.borderSubtle),
		).Children(func() {
			ui.Text(func() string {
				cat := a.catalogTracked()
				if modeIdxFn() == 1 {
					return cat.CloudflareWarpTransportWireGuardShort()
				}
				return cat.CloudflareWarpTransportMasqueShort()
			}).Style(s.FontSize(11), s.FontWeight(s.Semibold), s.TextColor(pal.accent))
			ui.Text(func() string {
				cat := a.catalogTracked()
				if modeIdxFn() == 1 {
					return cat.CloudflareWarpTransportWireGuardDesc()
				}
				return cat.CloudflareWarpTransportMasqueDesc()
			}).Style(s.FontSize(11), s.TextColor(pal.textMuted), s.LineHeight(1.4))
		})
		return
	}

	ui.Text(func() string {
		cat := a.catalogTracked()
		if modeIdxFn() == 1 {
			return cat.CloudflareWarpTransportWireGuardSummary()
		}
		return cat.CloudflareWarpTransportMasqueSummary()
	}).Key(keyPrefix+"-summary").Style(s.FontSize(11), s.TextColor(pal.textMuted), s.LineHeight(1.4))
}

func warpScanProtocolLabel(proto string) string {
	switch strings.ToLower(strings.TrimSpace(proto)) {
	case "wireguard":
		return "WireGuard"
	case "h3":
		return "MASQUE H3"
	case "h2":
		return "MASQUE H2"
	case "masque":
		return "MASQUE"
	default:
		return strings.ToUpper(strings.TrimSpace(proto))
	}
}

func (a *app) attachedWarpNodeMeta(svc config.Service) string {
	cat := a.catalogTracked()
	if svc.EffectiveProtocol() == config.ProtoWARP {
		epLabel := ""
		if svc.WARPConfig != nil && strings.TrimSpace(svc.WARPConfig.Endpoint) != "" {
			epLabel = strings.TrimSpace(svc.WARPConfig.Endpoint)
		} else if ip := strings.TrimSpace(a.state.Cloudflare.CleanIP); ip != "" {
			if a.state.Cloudflare.CleanPort > 0 {
				epLabel = net.JoinHostPort(ip, strconv.Itoa(a.state.Cloudflare.CleanPort))
			} else {
				epLabel = ip
			}
		} else if svc.IsBuiltinWarp() {
			epLabel = "Built-in"
		} else {
			epLabel = cat.CloudflareWarpEndpointModeAuto()
		}
		return strings.Join([]string{cat.CloudflareWarpDirectBadge(), a.warpTransportPillLabel(svc), epLabel}, " · ")
	}

	parts := []string{nodeProtocolEngineLabel(svc) + " ➔ " + a.warpTransportPillLabel(svc)}
	ep := strings.TrimSuffix(svc.CompactRemoteEndpoint(), " → WARP")
	if idx := strings.Index(ep, "://"); idx >= 0 {
		ep = ep[idx+3:]
	}
	if ep = strings.TrimSpace(ep); ep != "" {
		parts = append(parts, ep)
	}
	return strings.Join(parts, " · ")
}

type warpTransportSegOption struct {
	modeKey warp.Mode
	a11y    string
	a11yFn  func() string
	label   string
}

func (a *app) renderWarpTransportTile(
	tileKey string,
	titleFn func() string,
	currentModeFn func() warp.Mode,
	summaryFn func() string,
	opts [2]warpTransportSegOption,
	onSelect func(mode warp.Mode),
) {
	modeToIdx := func(m warp.Mode) int {
		if m == opts[1].modeKey {
			return 1
		}
		return 0
	}
	initMode := warp.ModeMASQUE
	if currentModeFn != nil {
		// Initialize without subscribing in view body via Peek-backed lookup below.
		initMode = opts[0].modeKey
	}
	idxSig := ui.NewSignal(modeToIdx(initMode))
	ui.Watch(currentModeFn, func(m, _ warp.Mode) {
		next := modeToIdx(m)
		if idxSig.Peek() != next {
			idxSig.Set(next)
		}
	})

	segOpts := []segmentedOption{
		{Label: opts[0].label, A11yLabel: opts[0].a11y, A11yLabelFn: opts[0].a11yFn},
		{Label: opts[1].label, A11yLabel: opts[1].a11y, A11yLabelFn: opts[1].a11yFn},
	}
	ui.Column().Key(tileKey).Style(
		s.Grow(1), s.MinWidth(220), s.MaxWidth(s.Percent(100)), s.Gap(6),
		s.Padding(10, 12, 10, 12), s.Radius(8), s.Background(pal.surface),
	).Children(func() {
		ui.Row().Style(s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(8)).Children(func() {
			ui.Text(titleFn).Style(s.FontSize(12), s.FontWeight(s.Medium), s.TextColor(pal.text), s.SingleLine(true), s.Ellipsis("…"))
			ui.Row().Style(s.NoShrink(true)).Children(func() {
				compactSegmentedOptions(idxSig, segOpts, func() {
					idx := idxSig.Peek()
					if idx >= 0 && idx < len(opts) {
						onSelect(opts[idx].modeKey)
					}
				}).Key(tileKey + "-seg")
			})
		})
		ui.Text(summaryFn).Style(s.FontSize(11), s.TextColor(pal.textMuted), s.LineHeight(1.35))
	})
}

type warpViewState struct {
	account          warp.Account
	registered       bool
	registering      bool
	bindingLicense   bool
	scanning         bool
	scanResults      []warp.EndpointCandidateResult
	cnDirectWarp     bool
	directMode       warp.Mode
	chainedMode      warp.Mode
	hasCustomEp      bool
	hasCustomProbe   bool
	attachedServices []config.Service
}

func (a *app) renderCloudflareWarpView() {
	warpMemo := ui.NewMemoFunc(func() warpViewState {
		_ = a.sig.cloudflareRev.Get()
		_ = a.sig.routingRules.Get()
		services := a.sig.services.Get()
		cleanEpInput := a.sig.warpCleanEndpointInput.Get()
		probeURL := a.sig.warpProbeURL.Get()

		acc := a.getCloudflareAccount()
		var attached []config.Service
		for _, svc := range services {
			if svc.EnableWARP || svc.EffectiveProtocol() == config.ProtoWARP {
				attached = append(attached, svc)
			}
		}
		scanCopy := make([]warp.EndpointCandidateResult, len(a.warpScanResults))
		copy(scanCopy, a.warpScanResults)

		return warpViewState{
			account:          acc,
			registered:       acc.IsRegistered(),
			registering:      a.warpRegistering,
			bindingLicense:   a.warpBindingLicense,
			scanning:         a.warpScanning,
			scanResults:      scanCopy,
			cnDirectWarp:     a.isCnDirectWarpEnabled(),
			directMode:       a.state.Cloudflare.EffectiveDirectMode(),
			chainedMode:      a.state.Cloudflare.EffectiveChainedMode(),
			hasCustomEp:      strings.TrimSpace(cleanEpInput) != "" || strings.TrimSpace(a.state.Cloudflare.CleanIP) != "",
			hasCustomProbe:   strings.TrimSpace(probeURL) != "" || strings.TrimSpace(a.state.Cloudflare.ProbeURL) != "",
			attachedServices: attached,
		}
	}, nil)

	cnWarpSig := ui.NewSignal(a.isCnDirectWarpEnabled())
	ui.Watch(func() bool { return warpMemo.Get().cnDirectWarp }, func(v, _ bool) {
		if cnWarpSig.Peek() != v {
			cnWarpSig.Set(v)
		}
	})

	scanResultsMemo := ui.NewMemoFunc(func() []warp.EndpointCandidateResult {
		return warpMemo.Get().scanResults
	}, nil)

	attachedMemo := ui.NewMemoFunc(func() []config.Service {
		return warpMemo.Get().attachedServices
	}, nil)

	// Card 1: WARP Device Credentials
	ui.Column().Key("warp-account-card").Style(
		s.Gap(12), s.Padding(16), s.Radius(10),
		s.Background(pal.card), s.BorderWidth(1), s.BorderColor(pal.borderSubtle),
	).Children(func() {
		ui.Row().Style(s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(10), s.Wrap(true)).Children(func() {
			ui.Row().Style(s.Align(s.Center), s.Gap(8), s.MinWidth(0), s.Shrink(1)).Children(func() {
				ui.Text(func() string { return a.catalogTracked().CloudflareWarpAccountTitle() }).
					Style(s.FontSize(14), s.FontWeight(s.Semibold), s.TextColor(pal.text), s.SingleLine(true), s.Ellipsis("…"))

				ui.Show(func() bool { return warpMemo.Get().account.AccountType == "unlimited" }, func() {
					ui.Box().Style(s.Padding(2, 6, 2, 6), s.Radius(4), s.Background(pal.accentBg)).Children(func() {
						ui.Text(func() string { return a.catalogTracked().CloudflareWarpUnlimitedBadge() }).
							Style(s.FontSize(11), s.FontWeight(s.Medium), s.TextColor(pal.accentText), s.NoWrap(true))
					})
				})
				ui.Show(func() bool {
					st := warpMemo.Get()
					return st.account.AccountType != "unlimited" && st.registered
				}, func() {
					ui.Box().Style(s.Padding(2, 6, 2, 6), s.Radius(4), s.Background(pal.elevated)).Children(func() {
						ui.Text(func() string { return a.catalogTracked().CloudflareWarpFreeTierBadge() }).
							Style(s.FontSize(11), s.FontWeight(s.Medium), s.TextColor(pal.textMuted), s.NoWrap(true))
					})
				})
			})

			ui.Row().Style(s.Align(s.Center), s.Gap(6), s.NoShrink(true)).Children(func() {
				ui.ButtonBase().
					Key("btn-toggle-warp-license").
					Label(func() string { return a.catalogTracked().CloudflareWarpLicenseToggleBtn() }).
					Style(
						s.Height(28), s.Padding(0, 10, 0, 10), s.Radius(6),
						s.Background(s.Transparent),
						s.Hover(s.Background(pal.elevated)),
					).
					OnClick(func() {
						next := !a.sig.warpShowLicenseForm.Peek()
						a.warpShowLicenseForm = next
						a.sig.warpShowLicenseForm.Set(next)
					}).
					Children(func() {
						ui.Text(func() string { return a.catalogTracked().CloudflareWarpLicenseToggleBtn() }).
							Style(s.FontSize(12), s.FontWeight(s.Medium), s.TextColor(pal.textMuted), s.NoWrap(true))
					})

				regLabel := func() string {
					st := warpMemo.Get()
					cat := a.catalogTracked()
					if st.registering {
						return cat.CloudflareWarpAccountRegistering()
					}
					if !st.registered {
						return cat.CloudflareWarpAccountRegisterBtn()
					}
					return cat.CloudflareWarpRefreshBtn()
				}
				ui.ButtonBase().
					Key("btn-warp-register").
					Label(regLabel).
					Disabled(func() bool { return warpMemo.Get().registering }).
					Style(
						s.Height(28), s.Padding(0, 10, 0, 10), s.Radius(6),
						s.Dynamic(func() s.Attr {
							st := warpMemo.Get()
							if !st.registered {
								return s.Of(
									s.Background(pal.accent),
									s.Hover(s.Background(pal.accent.Alpha(0.88))),
								)
							}
							return s.Of(
								s.Background(pal.elevated),
								s.Hover(s.Background(pal.cardHover)),
							)
						}),
					).
					OnClick(func() {
						a.triggerWarpRegister()
					}).
					Children(func() {
						ui.Text(regLabel).Style(
							s.FontSize(12), s.FontWeight(s.Medium), s.NoWrap(true),
							s.TextColor(func() s.Color {
								if !warpMemo.Get().registered {
									return s.RGB(255, 255, 255)
								}
								return pal.text
							}),
						)
					})
			})
		})

		ui.Show(func() bool { return warpMemo.Get().registered }, func() {
			deviceIDOf := func(acc warp.Account) string {
				if v := strings.TrimSpace(acc.DeviceID); v != "" {
					return v
				}
				if v := strings.TrimSpace(acc.MASQUEDeviceID); v != "" {
					return v
				}
				return "-"
			}
			ipv4Of := func(acc warp.Account) string {
				if v := strings.TrimSpace(acc.IPv4); v != "" {
					return v
				}
				if v := strings.TrimSpace(acc.MASQUEIPv4); v != "" {
					return v
				}
				return "-"
			}
			ipv6Of := func(acc warp.Account) string {
				if v := strings.TrimSpace(acc.IPv6); v != "" {
					return v
				}
				if v := strings.TrimSpace(acc.MASQUEIPv6); v != "" {
					return v
				}
				return "-"
			}

			ui.Box().Key("warp-metrics-grid").Style(
				s.Columns(s.Repeat(3, s.Fr(1))), s.Gap(12), s.Padding(12), s.Radius(8), s.Background(pal.surface),
			).Children(func() {
				// Col 1: Whole cell clickable to copy Device ID
				copyDisabled := func() bool { return deviceIDOf(warpMemo.Get().account) == "-" }
				ui.ButtonBase().
					Key("btn-copy-warp-device-id").
					Label("btn-copy-warp-device-id").
					Disabled(copyDisabled).
					Style(
						s.Width(s.Fill), s.Align(s.Start), s.Justify(s.Start),
						s.Padding(2, 4, 2, 4), s.Radius(6),
						s.Background(s.Transparent),
						s.Hover(s.Background(pal.cardHover)),
					).
					OnClick(func() {
						id := deviceIDOf(warpMemo.Peek().account)
						if id == "-" {
							return
						}
						a.writeClipboard(id, a.catalog().CloudflareWarpToastCopiedDeviceID())
					}).
					Children(func() {
						ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Width(s.Fill), s.Gap(3)).Children(func() {
							ui.Text(func() string { return a.catalogTracked().CloudflareWarpMetricDeviceCopy() }).
								Style(s.FontSize(11), s.TextColor(pal.textDim), s.SingleLine(true), s.Ellipsis("…"))
							ui.Text(func() string { return deviceIDOf(warpMemo.Get().account) }).
								Style(s.Font("monospace"), s.FontSize(11), s.FontWeight(s.Medium), s.TextColor(pal.text), s.SingleLine(true), s.Ellipsis("…"))
						})
					})

				// Col 2: Virtual IPv4
				ui.Column().Style(s.MinWidth(0), s.Padding(2, 4, 2, 4), s.Gap(3)).Children(func() {
					ui.Text(func() string { return a.catalogTracked().CloudflareWarpMetricIPv4() }).
						Style(s.FontSize(11), s.TextColor(pal.textDim), s.SingleLine(true), s.Ellipsis("…"))
					ui.Text(func() string { return ipv4Of(warpMemo.Get().account) }).
						Style(s.Font("monospace"), s.FontSize(11), s.FontWeight(s.Medium), s.FontFeatures("tnum"), s.TextColor(pal.text), s.SingleLine(true), s.Ellipsis("…"))
				})

				// Col 3: Virtual IPv6
				ui.Column().Style(s.MinWidth(0), s.Padding(2, 4, 2, 4), s.Gap(3)).Children(func() {
					ui.Text(func() string { return a.catalogTracked().CloudflareWarpMetricIPv6() }).
						Style(s.FontSize(11), s.TextColor(pal.textDim), s.SingleLine(true), s.Ellipsis("…"))
					ui.Text(func() string { return ipv6Of(warpMemo.Get().account) }).
						Style(s.Font("monospace"), s.FontSize(11), s.FontWeight(s.Medium), s.FontFeatures("tnum"), s.TextColor(pal.text), s.SingleLine(true), s.Ellipsis("…"))
				})
			})
		})

		ui.Show(func() bool { return !warpMemo.Get().registered }, func() {
			ui.Row().Key("warp-unregistered-banner").Style(
				s.Padding(8, 12, 8, 12), s.Radius(8), s.Background(pal.surface),
			).Children(func() {
				ui.Text(func() string { return a.catalogTracked().CloudflareWarpUnregisteredHint() }).
					Style(s.FontSize(12), s.TextColor(pal.textMuted), s.LineHeight(1.4))
			})
		})

		ui.Show(a.sig.warpShowLicenseForm.Get, func() {
			ui.Row().Key("warp-license-form").Style(
				s.Align(s.Center), s.Gap(8),
				s.Padding(8, 10, 8, 10), s.Radius(8), s.Background(pal.surface), s.BorderWidth(1), s.BorderColor(pal.borderSubtle),
			).Children(func() {
				inp := ui.TextInput(a.sig.warpLicenseInput).
					Placeholder(func() string { return a.catalogTracked().CloudflareWarpLicensePlaceholder() })
				inp.Key("input-warp-license").
					Label(func() string { return a.catalogTracked().CloudflareWarpLicenseTitle() }).
					Style(s.Background(pal.card), s.Grow(1)).
					OnChange(func() {
						a.warpLicenseInput = a.sig.warpLicenseInput.Peek()
					})

				actionChip(
					nil,
					func() string {
						cat := a.catalogTracked()
						if warpMemo.Get().bindingLicense {
							return cat.CloudflareWarpLicenseBinding()
						}
						return cat.CloudflareWarpLicenseBindBtn()
					},
					func() bool { return warpMemo.Get().bindingLicense },
				).Key("btn-warp-bind-license").OnClick(func() {
					a.warpLicenseInput = a.sig.warpLicenseInput.Peek()
					a.triggerWarpBindLicense()
				})
			})
		})
	})

	// Card 2: Direct WARP + Side-by-Side 2-Col Transport Grid + Clean Endpoint Scan
	ui.Column().Key("warp-direct-card").Style(
		s.Gap(12), s.Padding(16), s.Radius(10),
		s.Background(pal.card), s.BorderWidth(1), s.BorderColor(pal.borderSubtle),
	).Children(func() {
		// Master Direct -> WARP switch
		ui.Row().Style(s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(12)).Children(func() {
			ui.Column().Style(s.Grow(1), s.Gap(3), s.MinWidth(0)).Children(func() {
				ui.Row().Style(s.Align(s.Center), s.Gap(8)).Children(func() {
					ui.Show(cnWarpSig.Get, func() {
						statusDot(pal.green)
					})
					ui.Show(func() bool { return !cnWarpSig.Get() }, func() {
						hollowStatusDot(pal.textDim.Alpha(0.5))
					})
					ui.Text(func() string { return a.catalogTracked().CloudflareDirectWarpTakeover() }).
						Style(s.FontSize(14), s.FontWeight(s.Semibold), s.TextColor(pal.text))
				})
				ui.Box().Style(s.Padding(0, 0, 0, 15)).Children(func() {
					ui.Text(func() string { return a.catalogTracked().CloudflareDirectWarpTakeoverDesc() }).
						Style(s.FontSize(11), s.TextColor(pal.textMuted), s.LineHeight(1.4))
				})
			})

			ui.Switch(cnWarpSig, "").
				Key("toggle-direct-warp-takeover").
				Label("toggle-direct-warp-takeover").
				OnChange(func() {
					a.setCnDirectWarpEnabled(cnWarpSig.Peek())
				})
		})

		ui.Box().Style(s.Width(s.Fill), s.Height(1), s.Background(pal.borderSubtle))

		// Side-by-Side 2-Column Transport Grid (Direct Default | Chained Default)
		ui.Row().Key("warp-transport-grid").Style(s.Gap(12), s.Wrap(true)).Children(func() {
			a.renderWarpTransportTile(
				"warp-direct-transport-tile",
				func() string { return a.catalogTracked().CloudflareWarpTransport() },
				func() warp.Mode { return warpMemo.Get().directMode },
				func() string {
					cat := a.catalogTracked()
					if warpMemo.Get().directMode == warp.ModeWireGuard {
						return cat.CloudflareWarpTransportWireGuardSummary()
					}
					return cat.CloudflareWarpTransportMasqueSummary()
				},
				[2]warpTransportSegOption{
					{modeKey: warp.ModeMASQUE, a11yFn: func() string { return a.catalogTracked().CloudflareWarpTransportMasque() }, label: "MASQUE"},
					{modeKey: warp.ModeWireGuard, a11yFn: func() string { return a.catalogTracked().CloudflareWarpTransportWireGuard() }, label: "WireGuard"},
				},
				func(mode warp.Mode) {
					a.state.Cloudflare.DefaultMode = mode
					a.saveState()
					a.resetWarpNodesHealth(true)
				},
			)

			a.renderWarpTransportTile(
				"warp-chained-transport-tile",
				func() string { return a.catalogTracked().CloudflareWarpChainedTransport() },
				func() warp.Mode { return warpMemo.Get().chainedMode },
				func() string {
					cat := a.catalogTracked()
					if warpMemo.Get().chainedMode == warp.ModeMASQUE {
						return cat.CloudflareWarpTransportMasqueSummary()
					}
					return cat.CloudflareWarpTransportWireGuardSummary()
				},
				[2]warpTransportSegOption{
					{modeKey: warp.ModeMASQUE, a11y: "btn-warp-chained-masque", label: "MASQUE"},
					{modeKey: warp.ModeWireGuard, a11y: "btn-warp-chained-wg", label: "WireGuard"},
				},
				func(mode warp.Mode) {
					a.state.Cloudflare.ChainedMode = mode
					a.saveState()
					a.resetWarpNodesHealth(true)
				},
			)
		})

		// Compact inline MASQUE Prefer HTTP/2 toggle
		ui.Show(func() bool {
			st := warpMemo.Get()
			return st.directMode == warp.ModeMASQUE || st.chainedMode == warp.ModeMASQUE
		}, func() {
			ui.Box().Key("warp-prefer-h2-box").
				Tooltip(func() string { return a.catalogTracked().CloudflareWarpPreferH2Desc() }).
				Style(s.Padding(6, 10, 6, 10), s.Radius(8), s.Background(pal.surface)).
				Children(func() {
					switchRow("toggle-warp-prefer-h2", func() string { return a.catalogTracked().CloudflareWarpPreferH2() }, a.sig.warpMasquePreferH2, func() {
						a.state.Cloudflare.MasquePreferH2 = a.sig.warpMasquePreferH2.Peek()
						a.saveState()
						a.resetWarpNodesHealth(true)
					})
				})
		})

		// Anycast Clean Endpoint & One-Click Scan
		ui.Column().Key("warp-clean-endpoint-section").Style(s.Gap(8)).Children(func() {
			ui.Row().Style(s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(8), s.Wrap(true)).Children(func() {
				ui.Row().Style(s.Align(s.Center), s.Gap(8), s.MinWidth(0), s.Shrink(1)).Children(func() {
					ui.Text(func() string { return a.catalogTracked().CloudflareWarpCleanEndpoint() }).
						Style(s.FontSize(12), s.FontWeight(s.Semibold), s.TextColor(pal.text), s.SingleLine(true), s.Ellipsis("…"))
					ui.Text(func() string {
						cat := a.catalogTracked()
						if warpMemo.Get().hasCustomEp {
							return cat.CloudflareWarpEndpointModeManual()
						}
						return cat.CloudflareWarpEndpointModeAuto()
					}).Style(
						s.FontSize(11), s.NoWrap(true),
						s.Dynamic(func() s.Attr {
							if warpMemo.Get().hasCustomEp {
								return s.Of(s.FontWeight(s.Medium), s.TextColor(pal.accentText))
							}
							return s.Of(s.FontWeight(s.Regular), s.TextColor(pal.textDim))
						}),
					)
				})

				ui.Row().Style(s.Align(s.Center), s.Gap(6), s.NoShrink(true)).Children(func() {
					scanLabel := func() string {
						cat := a.catalogTracked()
						if warpMemo.Get().scanning {
							return cat.CloudflareWarpScanningBtn()
						}
						return cat.CloudflareWarpScanBtn()
					}
					ui.ButtonBase().
						Key("btn-warp-scan-endpoint").
						Label(scanLabel).
						Disabled(func() bool { return warpMemo.Get().scanning }).
						Style(
							s.Padding(3, 6, 3, 6), s.Radius(6),
							s.Background(s.Transparent),
							s.Hover(s.Background(pal.accentBg)),
						).
						OnClick(func() {
							a.triggerWarpEndpointScan()
						}).
						Children(func() {
							ui.Row().Style(s.Align(s.Center), s.Gap(4)).Children(func() {
								ui.Icon(iconBolt).Style(s.Width(12), s.Height(12), s.TextColor(pal.accentText))
								ui.Text(scanLabel).Style(s.FontSize(12), s.FontWeight(s.Medium), s.TextColor(pal.accentText), s.NoWrap(true))
							})
						})

					ui.Show(func() bool { return warpMemo.Get().hasCustomEp }, func() {
						ui.ButtonBase().
							Key("btn-warp-reset-auto").
							Label(func() string { return a.catalogTracked().CloudflareWarpResetAutoBtn() }).
							Style(
								s.Padding(3, 6, 3, 6), s.Radius(6),
								s.Background(s.Transparent),
								s.Hover(s.Background(pal.elevated)),
							).
							OnClick(func() {
								a.applyWarpCleanEndpoint("")
								a.resetWarpNodesHealth(true)
							}).
							Children(func() {
								ui.Text(func() string { return a.catalogTracked().CloudflareWarpResetAutoBtn() }).
									Style(s.FontSize(11), s.TextColor(pal.textMuted), s.NoWrap(true))
							})
					})
				})
			})

			epInp := ui.TextInput(a.sig.warpCleanEndpointInput).
				Placeholder(func() string { return a.catalogTracked().CloudflareWarpCleanEndpointPlaceholder() })
			epInp.Key("input-warp-clean-endpoint").
				Label(func() string { return a.catalogTracked().CloudflareWarpCleanEndpoint() }).
				Tooltip(func() string { return a.catalogTracked().CloudflareWarpCleanEndpointDesc() }).
				Style(s.Font("monospace"), s.FontSize(11), s.Height(30)).
				OnChange(func() {
					a.applyWarpCleanEndpoint(a.sig.warpCleanEndpointInput.Peek())
				})

			ui.Show(func() bool { return len(warpMemo.Get().scanResults) > 0 }, func() {
				ui.Column().Key("warp-scan-results").Style(s.Gap(6)).Children(func() {
					ui.Text(func() string { return a.catalogTracked().CloudflareWarpScanResultsTitle() }).
						Style(s.FontSize(11), s.FontWeight(s.Semibold), s.TextColor(pal.textDim))
					ui.Column().Style(s.Radius(8), s.Background(pal.surface), s.BorderWidth(1), s.BorderColor(pal.borderSubtle), s.Overflow(s.Clip)).Children(func() {
						type scanRowItem struct {
							idx int
							res warp.EndpointCandidateResult
						}
						rowsMemo := ui.NewMemoFunc(func() []scanRowItem {
							list := scanResultsMemo.Get()
							out := make([]scanRowItem, len(list))
							for i, r := range list {
								out[i] = scanRowItem{idx: i, res: r}
							}
							return out
						}, nil)
						ui.ForStore(rowsMemo, func(item scanRowItem) string {
							return item.res.Endpoint
						}, func(itemStore *ui.Store[scanRowItem]) {
							endpoint := itemStore.Peek().res.Endpoint
							idxMemo := itemStore.Select(func(it *scanRowItem) int { return it.idx })
							lossPctMemo := itemStore.Select(func(it *scanRowItem) int { return int(it.res.LossRate*100 + 0.5) })
							rttMsMemo := itemStore.Select(func(it *scanRowItem) int {
								ms := int(it.res.RTT.Milliseconds())
								if it.res.RTT > 0 && ms < 1 {
									ms = 1
								}
								return ms
							})
							protoLabelMemo := itemStore.Select(func(it *scanRowItem) string { return warpScanProtocolLabel(it.res.Protocol) })
							labelMemo := itemStore.Select(func(it *scanRowItem) string {
								lp := int(it.res.LossRate*100 + 0.5)
								return fmt.Sprintf("%s (%dms · %d%% loss · %s)", it.res.Endpoint, it.res.RTT.Milliseconds(), lp, it.res.Protocol)
							})
							isSelected := func() bool {
								return strings.TrimSpace(a.sig.warpCleanEndpointInput.Get()) == endpoint
							}

							ui.ButtonBase().
								Key("btn-warp-candidate-"+endpoint).
								Label(labelMemo).
								Style(
									s.Width(s.Fill), s.Padding(8, 12, 8, 12),
									s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(12),
									s.Background(s.Transparent), s.Hover(s.Background(pal.cardHover)),
									s.When(isSelected, s.Background(pal.accentBg.Alpha(0.55)), s.Hover(s.Background(pal.accentBg.Alpha(0.55)))),
									s.When(func() bool { return idxMemo.Get() > 0 }, s.BorderWidth(1, 0, 0, 0), s.BorderColor(pal.borderSubtle)),
								).
								OnClick(func() {
									a.applyWarpCleanEndpoint(endpoint)
									a.resetWarpNodesHealth(true)
								}).
								Children(func() {
									ui.Row().Style(s.Align(s.Center), s.Gap(8), s.Grow(1), s.Shrink(1), s.MinWidth(0)).Children(func() {
										ui.Show(isSelected, func() {
											ui.Box().Style(s.Size(8, 8), s.Radius(999), s.Background(pal.accent), s.NoShrink(true))
										})
										ui.Show(func() bool { return !isSelected() }, func() {
											ui.Box().Style(s.Size(8, 8), s.Radius(999), s.BorderWidth(1.5), s.BorderColor(pal.textDim.Alpha(0.6)), s.NoShrink(true))
										})
										ui.Text(endpoint).Style(
											s.Font("monospace"), s.FontSize(11), s.FontWeight(s.Medium),
											s.SingleLine(true), s.Ellipsis("…"),
											s.TextColor(func() s.Color {
												if isSelected() {
													return pal.accentText
												}
												return pal.text
											}),
										)
									})
									ui.Row().Style(s.Align(s.Center), s.Gap(16), s.NoShrink(true)).Children(func() {
										ui.Text(protoLabelMemo).Style(s.FontSize(11), s.TextColor(pal.textDim), s.Width(72), s.TextAlign(s.End), s.NoWrap(true))
										ui.Textf("%d%% loss", lossPctMemo).Style(s.FontSize(11), s.FontFeatures("tnum"), s.TextColor(pal.textMuted), s.Width(54), s.TextAlign(s.End), s.NoWrap(true))
										ui.Textf("%d ms", rttMsMemo).Style(
											s.FontSize(11), s.FontWeight(s.Semibold), s.FontFeatures("tnum"),
											s.TextColor(func() s.Color { return latencyThresholdColor(rttMsMemo.Get()) }),
											s.Width(50), s.TextAlign(s.End), s.NoWrap(true),
										)
									})
								})
						})
					})
				})
			})
		})
	})

	// Card 3: Standalone Attached WARP Nodes
	ui.Column().Key("warp-attached-card").Style(
		s.Gap(10), s.Padding(16), s.Radius(10),
		s.Background(pal.card), s.BorderWidth(1), s.BorderColor(pal.borderSubtle),
	).Children(func() {
		ui.Row().Style(s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(8)).Children(func() {
			ui.Row().Style(s.Align(s.Center), s.Gap(6)).Children(func() {
				ui.Text(func() string { return a.catalogTracked().CloudflareWarpAttachedNodes() }).
					Style(s.FontSize(14), s.FontWeight(s.Semibold), s.TextColor(pal.text))
				ui.Text(func() string { return fmt.Sprintf("(%d)", len(attachedMemo.Get())) }).
					Style(s.FontSize(12), s.FontFeatures("tnum"), s.TextColor(pal.textDim))
			})
			ui.Show(func() bool { return len(attachedMemo.Get()) > 0 }, func() {
				ui.Text(func() string { return a.catalogTracked().CloudflareAttachedNodesHint() }).
					Style(s.FontSize(11), s.TextColor(pal.textDim))
			})
		})

		ui.Show(func() bool { return len(attachedMemo.Get()) == 0 }, func() {
			ui.Row().Style(s.Justify(s.Center), s.Padding(12, 0, 12, 0)).Children(func() {
				ui.Text(func() string { return a.catalogTracked().CloudflareWarpNoAttachedNodes() }).
					Style(s.FontSize(12), s.TextColor(pal.textDim))
			})
		})

		ui.Show(func() bool { return len(attachedMemo.Get()) > 0 }, func() {
			ui.Column().Style(s.Gap(6)).Children(func() {
				ui.ForStore(attachedMemo, func(svc config.Service) string { return svc.ID }, func(svcStore *ui.Store[config.Service]) {
					svcID := svcStore.Peek().ID
					type attachedWarpRowState struct {
						svc       config.Service
						rt        runner.Status
						unhealthy bool
						latText   string
						latColor  s.Color
						latTip    string
					}
					rowMemo := ui.NewMemoFunc(func() attachedWarpRowState {
						_ = a.sig.serviceStatusRev.Get()
						_ = a.sig.telemetryRev.Get()
						_ = a.sig.cloudflareRev.Get()
						curSvc := svcStore.Get()
						var rt runner.Status
						if a.mgr != nil {
							rt = a.mgr.StatusOf(curSvc.ID)
						}
						unhealthy := a.isNodeUnhealthy(curSvc, rt)
						isRunning := rt.State == runner.StateRunning || rt.State == runner.StateStarting
						latText, latColor, latTip := a.serviceLatencyDisplay(curSvc, rt, isRunning, a.catalogTracked())
						return attachedWarpRowState{
							svc:       curSvc,
							rt:        rt,
							unhealthy: unhealthy,
							latText:   latText,
							latColor:  latColor,
							latTip:    latTip,
						}
					}, nil)

					ui.ButtonBase().
						Key("warp-attached-node-"+svcID).
						Label(func() string { return rowMemo.Get().svc.Name }).
						Style(
							s.Width(s.Fill), s.Padding(10, 12, 10, 12), s.Radius(8),
							s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(12),
							s.Background(pal.surface), s.BorderWidth(1), s.BorderColor(pal.borderSubtle),
							s.Hover(s.Background(pal.cardHover), s.BorderWidth(1), s.BorderColor(pal.border)),
						).
						OnClick(func() {
							a.setActiveLogDrawerID("")
							a.setActiveNodeDrawerID(svcID)
						}).
						Children(func() {
							ui.Column().Style(s.Grow(1), s.Shrink(1), s.MinWidth(0), s.Align(s.Start), s.Gap(3)).Children(func() {
								ui.Row().Style(s.Align(s.Center), s.Gap(8), s.MinWidth(0)).Children(func() {
									renderServiceStatusDotReactive(
										func() runner.Status { return rowMemo.Get().rt },
										func() bool { return rowMemo.Get().unhealthy },
									)
									ui.Text(func() string { return rowMemo.Get().svc.Name }).Style(
										s.FontSize(12), s.FontWeight(s.Semibold),
										s.SingleLine(true), s.Ellipsis("…"), s.Shrink(1), s.MinWidth(0),
										s.TextColor(func() s.Color {
											rt := rowMemo.Get().rt
											if rt.State == runner.StateRunning || rt.State == runner.StateStarting || rt.State == runner.StateError {
												return pal.text
											}
											return pal.textMuted
										}),
									)
									if svcStore.Peek().IsBuiltinWarp() {
										drawerInlineNeutralChip(func() string { return a.catalogTracked().BuiltinTag() })
									}
								})
								ui.Box().Style(s.Padding(0, 0, 0, 15)).Children(func() {
									ui.Text(func() string { return a.attachedWarpNodeMeta(rowMemo.Get().svc) }).
										Style(s.FontSize(11), s.TextColor(pal.textMuted), s.SingleLine(true), s.Ellipsis("…"))
								})
							})

							ui.Row().Style(s.Align(s.Center), s.Gap(10), s.NoShrink(true)).Children(func() {
								ui.Show(func() bool {
									st := rowMemo.Get()
									return st.rt.State == runner.StateRunning && st.unhealthy
								}, func() {
									ui.Text(func() string { return a.catalogTracked().StatusUnhealthy() }).
										Style(s.FontSize(11), s.FontWeight(s.Semibold), s.TextColor(pal.amberText), s.NoWrap(true))
								})
								ui.Show(func() bool { return rowMemo.Get().rt.State == runner.StateError }, func() {
									ui.Text(func() string { return a.catalogTracked().StatusError() }).
										Style(s.FontSize(11), s.FontWeight(s.Semibold), s.TextColor(pal.redText), s.NoWrap(true))
								})
								ui.Text(func() string { return rowMemo.Get().latText }).
									Tooltip(func() string { return rowMemo.Get().latTip }).
									Style(
										s.FontSize(12), s.FontFeatures("tnum"), s.TextAlign(s.End), s.NoWrap(true),
										s.Dynamic(func() s.Attr {
											st := rowMemo.Get()
											weight := s.Semibold
											if st.latText == "—" {
												weight = s.Medium
											}
											return s.Of(s.FontWeight(weight), s.TextColor(st.latColor))
										}),
									)
								ui.Text("›").Style(s.FontSize(14), s.TextColor(pal.textDim), s.NoWrap(true))
							})
						})
				})
			})
		})
	})

	// Card 4: Collapsible Advanced Network Parameters (collapsed by default)
	ui.Column().Key("warp-advanced-card").Style(
		s.Gap(10), s.Padding(14, 16, 14, 16), s.Radius(10),
		s.Background(pal.card), s.BorderWidth(1), s.BorderColor(pal.borderSubtle),
	).Children(func() {
		ui.ButtonBase().
			Key("btn-toggle-warp-advanced").
			Label(func() string { return a.catalogTracked().CloudflareWarpAdvancedTitle() }).
			Style(
				s.Width(s.Fill), s.Padding(2, 0, 2, 0),
				s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(8),
				s.Background(s.Transparent),
			).
			OnClick(func() {
				next := !a.sig.warpShowAdvanced.Peek()
				a.warpShowAdvanced = next
				a.sig.warpShowAdvanced.Set(next)
			}).
			Children(func() {
				ui.Row().Style(s.Align(s.Center), s.Gap(8)).Children(func() {
					ui.Text(func() string { return a.catalogTracked().CloudflareWarpAdvancedTitle() }).
						Style(s.FontSize(13), s.FontWeight(s.Semibold), s.TextColor(pal.text))
					ui.Show(func() bool { return warpMemo.Get().hasCustomProbe }, func() {
						ui.Text(func() string { return a.catalogTracked().CloudflareWarpCustomizedBadge() }).
							Style(s.FontSize(11), s.FontWeight(s.Medium), s.TextColor(pal.accentText))
					})
				})
				ui.Icon(func() *ui.SVG {
					if a.sig.warpShowAdvanced.Get() {
						return iconChevronUp
					}
					return iconChevronDown
				}).Style(s.Width(15), s.Height(15), s.TextColor(pal.textDim))
			})

		ui.Show(a.sig.warpShowAdvanced.Get, func() {
			ui.Column().Style(
				s.Gap(6), s.Padding(8, 0, 0, 0),
				s.BorderWidth(1, 0, 0, 0), s.BorderColor(pal.borderSubtle),
			).Children(func() {
				ui.Text(func() string { return a.catalogTracked().CloudflareWarpProbeURL() }).
					Style(s.FontSize(12), s.FontWeight(s.Medium), s.TextColor(pal.text))
				ui.Row().Style(s.Align(s.Center), s.Gap(8)).Children(func() {
					fieldBox, probeInp := comboboxField(
						"input-warp-probe-url",
						func() string { return a.catalogTracked().CloudflareWarpProbeURL() },
						func() string { return a.catalogTracked().ProbeURLDropdownLabel() },
						a.sig.warpProbeURL,
						func() string { return a.catalogTracked().CloudflareWarpProbeURLPlaceholder() },
						func() []comboboxOption { return warpProbeURLPresetOptions(a.catalogTracked()) },
						func(val string) {
							a.state.Cloudflare.ProbeURL = val
							a.saveState()
							a.resetWarpNodesHealth(false)
						},
					)
					fieldBox.Style(s.Grow(1), s.Shrink(1), s.MinWidth(0))
					probeInp.OnChange(func() {
						a.state.Cloudflare.ProbeURL = a.sig.warpProbeURL.Peek()
						a.saveState()
						a.resetWarpNodesHealth(false)
					})

					ui.Show(func() bool { return warpMemo.Get().hasCustomProbe }, func() {
						subtleActionChip(nil, func() string { return a.catalogTracked().CloudflareWarpResetDefaultBtn() }, false).
							Key("btn-reset-warp-probe-url").
							OnClick(func() {
								a.state.Cloudflare.ProbeURL = ""
								a.sig.warpProbeURL.Set("")
								a.saveState()
								a.resetWarpNodesHealth(true)
							})
					})
				})
			})
		})
	})
}

type tunnelViewState struct {
	enabled        bool
	gatewayEnabled bool
	gatewayRunning bool
	tokenEmpty     bool
	protocol       string
}

func (a *app) renderCloudflareTunnelView() {
	tunMemo := ui.NewMemo(func() tunnelViewState {
		enabled := a.sig.tunnelEnabled.Get()
		token := a.sig.tunnelToken.Get()
		_ = a.sig.cloudflareRev.Get()
		_ = a.sig.gatewayStatusRev.Get()
		gwEnabled := a.sig.gatewayEnabled.Get()
		return tunnelViewState{
			enabled:        enabled,
			gatewayEnabled: gwEnabled,
			gatewayRunning: a.getGateway() != nil,
			tokenEmpty:     strings.TrimSpace(token) == "",
			protocol:       a.state.Cloudflare.Tunnel.Protocol,
		}
	})

	protoToIdx := func(p string) int {
		switch strings.ToLower(p) {
		case "quic":
			return 1
		case "http2":
			return 2
		default:
			return 0
		}
	}
	protoIdxSig := ui.NewSignal(protoToIdx(a.state.Cloudflare.Tunnel.Protocol))
	ui.Watch(func() string { return tunMemo.Get().protocol }, func(p, _ string) {
		idx := protoToIdx(p)
		if protoIdxSig.Peek() != idx {
			protoIdxSig.Set(idx)
		}
	})

	// Single Unified Card
	ui.Column().Key("cloudflare-tunnel-card").Style(
		s.Gap(12), s.Padding(16), s.Radius(10),
		s.Background(pal.card), s.BorderWidth(1), s.BorderColor(pal.borderSubtle),
	).Children(func() {
		// Header row: status dot + title + quiet status text | Enable Switch
		ui.Row().Style(s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(12)).Children(func() {
			ui.Row().Style(s.Align(s.Center), s.Gap(8), s.MinWidth(0), s.Shrink(1)).Children(func() {
				ui.Show(func() bool { return !tunMemo.Get().enabled }, func() {
					hollowStatusDot(pal.textDim.Alpha(0.5))
				})
				ui.Show(func() bool { return tunMemo.Get().enabled }, func() {
					statusDot(func() s.Color {
						st := tunMemo.Get()
						if st.gatewayRunning && !st.tokenEmpty {
							return pal.green
						}
						return pal.amber
					})
				})
				ui.Text(func() string { return a.catalogTracked().CloudflareTunnelTitle() }).
					Style(s.FontSize(14), s.FontWeight(s.Semibold), s.TextColor(pal.text), s.SingleLine(true), s.Ellipsis("…"))

				ui.Text(func() string {
					st := tunMemo.Get()
					cat := a.catalogTracked()
					if !st.enabled {
						return cat.TailnetModeOff()
					}
					if st.gatewayRunning && !st.tokenEmpty {
						return cat.CloudflareTunnelConnected()
					}
					return cat.CloudflareTunnelStatusWaiting()
				}).Style(
					s.FontSize(11), s.NoWrap(true),
					s.Dynamic(func() s.Attr {
						st := tunMemo.Get()
						if !st.enabled {
							return s.Of(s.FontWeight(s.Regular), s.TextColor(pal.textDim))
						}
						if st.gatewayRunning && !st.tokenEmpty {
							return s.Of(s.FontWeight(s.Medium), s.TextColor(pal.greenText))
						}
						return s.Of(s.FontWeight(s.Medium), s.TextColor(pal.amberText))
					}),
				)
			})

			ui.Switch(a.sig.tunnelEnabled, "").
				Key("toggle-cf-tunnel-enabled").
				Label(func() string { return a.catalogTracked().CloudflareTunnelEnable() }).
				OnChange(func() {
					a.state.Cloudflare.Tunnel.Enabled = a.sig.tunnelEnabled.Peek()
					a.saveState()
				})
		})

		// Conditional amber banners when Tunnel needs Gateway or Token
		ui.Show(func() bool {
			st := tunMemo.Get()
			return st.enabled && !st.gatewayEnabled
		}, func() {
			ui.Row().Key("tunnel-need-gateway-banner").Style(
				s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(10), s.Wrap(true),
				s.Padding(8, 12, 8, 12), s.Radius(8),
				s.Background(pal.amberBg), s.BorderWidth(1), s.BorderColor(pal.amber.Alpha(0.25)),
			).Children(func() {
				ui.Row().Style(s.Align(s.Center), s.Gap(8), s.Grow(1), s.MinWidth(0)).Children(func() {
					ui.Icon(iconAlert).Style(s.Width(15), s.Height(15), s.TextColor(pal.amberText), s.NoShrink(true))
					ui.Text(func() string { return a.catalogTracked().CloudflareTunnelNeedGatewayHint() }).
						Style(s.FontSize(12), s.TextColor(pal.amberText), s.Grow(1), s.Shrink(1), s.MinWidth(0))
				})
				actionChip(iconPlay, func() string { return a.catalogTracked().CloudflareTunnelEnableGatewayBtn() }, false).
					Key("btn-tunnel-enable-gateway").
					OnClick(func() {
						a.state.GatewayEnabled = true
						a.sig.gatewayEnabled.Set(true)
						a.saveState()
						if err := a.startGatewayWithFallback(); err != nil {
							a.toast(a.catalog().CloudflareTunnelGatewayStartFailed(err.Error()))
						}
					})
			})
		})

		ui.Show(func() bool {
			st := tunMemo.Get()
			return st.enabled && st.gatewayEnabled && st.tokenEmpty
		}, func() {
			ui.Row().Key("tunnel-need-token-banner").Style(
				s.Align(s.Center), s.Gap(8),
				s.Padding(8, 12, 8, 12), s.Radius(8),
				s.Background(pal.amberBg), s.BorderWidth(1), s.BorderColor(pal.amber.Alpha(0.25)),
			).Children(func() {
				ui.Icon(iconAlert).Style(s.Width(15), s.Height(15), s.TextColor(pal.amberText), s.NoShrink(true))
				ui.Text(func() string { return a.catalogTracked().CloudflareTunnelNeedTokenHint() }).
					Style(s.FontSize(12), s.TextColor(pal.amberText), s.Grow(1), s.Shrink(1), s.MinWidth(0))
			})
		})

		ui.Box().Style(s.Width(s.Fill), s.Height(1), s.Background(pal.borderSubtle))

		// Tunnel Token label row + Show/Paste accent-text buttons + monospace input
		ui.Column().Style(s.Gap(6)).Children(func() {
			ui.Row().Style(s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
				ui.Text(func() string { return a.catalogTracked().CloudflareTunnelToken() }).
					Style(s.FontSize(12), s.FontWeight(s.Medium), s.TextColor(pal.textMuted))
				ui.Row().Style(s.Align(s.Center), s.Gap(6)).Children(func() {
					visLabel := func() string {
						cat := a.catalogTracked()
						if a.sig.tunnelTokenVisible.Get() {
							return cat.CloudflareTunnelHideToken()
						}
						return cat.CloudflareTunnelShowToken()
					}
					ui.ButtonBase().
						Key("btn-toggle-tunnel-token-vis").
						Label(visLabel).
						Style(
							s.Padding(2, 6, 2, 6), s.Radius(5),
							s.Background(s.Transparent),
							s.Hover(s.Background(pal.accentBg)),
						).
						OnClick(func() {
							next := !a.sig.tunnelTokenVisible.Peek()
							a.tunnelTokenVisible = next
							a.sig.tunnelTokenVisible.Set(next)
						}).
						Children(func() {
							ui.Text(visLabel).Style(s.FontSize(11), s.FontWeight(s.Medium), s.TextColor(pal.accentText), s.NoWrap(true))
						})

					ui.ButtonBase().
						Key("btn-paste-tunnel-token").
						Label(func() string { return a.catalogTracked().CloudflareTunnelPasteToken() }).
						Style(
							s.Padding(2, 6, 2, 6), s.Radius(5),
							s.Background(s.Transparent),
							s.Hover(s.Background(pal.accentBg)),
						).
						OnClick(func() {
							clip := a.readClipboard()
							if clip != "" {
								trimmed := strings.TrimSpace(clip)
								a.state.Cloudflare.Tunnel.Token = trimmed
								a.tunnelTokenInput = trimmed
								a.sig.tunnelToken.Set(trimmed)
								a.saveState()
								a.toast(a.catalog().CloudflareTunnelToastPasted())
							}
						}).
						Children(func() {
							ui.Text(func() string { return a.catalogTracked().CloudflareTunnelPasteToken() }).
								Style(s.FontSize(11), s.FontWeight(s.Medium), s.TextColor(pal.accentText), s.NoWrap(true))
						})
				})
			})

			tokenInp := ui.TextInput(a.sig.tunnelToken).
				Placeholder(func() string { return a.catalogTracked().CloudflareTunnelTokenPlaceholder() }).
				Password(func() bool { return !a.sig.tunnelTokenVisible.Get() })
			tokenInp.Key("input-cf-tunnel-token").
				Label(func() string { return a.catalogTracked().CloudflareTunnelToken() }).
				Style(s.Font("monospace"), s.FontSize(12), s.Height(32), s.Background(pal.surface)).
				OnChange(func() {
					a.state.Cloudflare.Tunnel.Token = a.sig.tunnelToken.Peek()
					a.saveState()
				})
		})

		// Bottom 2-Column Surface Tile Grid (Protocol | Post-Quantum)
		ui.Row().Key("tunnel-options-grid").Style(s.Gap(12), s.Wrap(true)).Children(func() {
			ui.Row().Style(
				s.Grow(1), s.MinWidth(220), s.MaxWidth(s.Percent(100)),
				s.Padding(10, 12, 10, 12), s.Radius(8), s.Background(pal.surface),
				s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(8),
			).Children(func() {
				ui.Text(func() string { return a.catalogTracked().CloudflareTunnelProtocol() }).
					Style(s.FontSize(12), s.FontWeight(s.Medium), s.TextColor(pal.text), s.SingleLine(true), s.Ellipsis("…"))

				compactSegmentedControl(protoIdxSig, []string{"Auto", "QUIC", "HTTP/2"}, func() {
					switch protoIdxSig.Peek() {
					case 1:
						a.state.Cloudflare.Tunnel.Protocol = "quic"
					case 2:
						a.state.Cloudflare.Tunnel.Protocol = "http2"
					default:
						a.state.Cloudflare.Tunnel.Protocol = "auto"
					}
					a.saveState()
				}).Key("cf-tunnel-proto-segmented")
			})

			ui.Row().
				Tooltip(func() string { return a.catalogTracked().CloudflareTunnelPostQuantumDesc() }).
				Style(
					s.Grow(1), s.MinWidth(220), s.MaxWidth(s.Percent(100)),
					s.Padding(10, 12, 10, 12), s.Radius(8), s.Background(pal.surface),
					s.Align(s.Center),
				).
				Children(func() {
					ui.Box().Style(s.Width(s.Fill)).Children(func() {
						switchRow("toggle-cf-tunnel-pq", func() string { return a.catalogTracked().CloudflareTunnelPostQuantum() }, a.sig.tunnelPostQuantum, func() {
							a.state.Cloudflare.Tunnel.PostQuantum = a.sig.tunnelPostQuantum.Peek()
							a.saveState()
						})
					})
				})
		})
	})
}

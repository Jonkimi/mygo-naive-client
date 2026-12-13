package app

import (
	"context"
	"fmt"
	"os/exec"
	"runtime"
	"slices"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"naive-client/internal/tailnet"
)

type tailnetPageViewState struct {
	st          tailnet.Status
	onlineCount int
	enabled     bool
	mode        string
}

func (a *app) renderTailnetPage() {
	c := ui.Current()

	stateMemo := ui.NewMemoFunc(func() tailnetPageViewState {
		_ = a.sig.tailnetRev.Get()
		_ = a.sig.tailnetModeIdx.Get()

		var st tailnet.Status
		if a.tailnetMgr != nil {
			st = a.tailnetMgr.Status()
		}
		onlineCount := 0
		for _, peer := range st.Peers {
			if peer.Online {
				onlineCount++
			}
		}
		return tailnetPageViewState{
			st:          st,
			onlineCount: onlineCount,
			enabled:     a.state.TailnetEnabled,
			mode:        a.state.TailnetMode,
		}
	}, nil)

	ui.Column().Key("tailnet-page").Style(s.Grow(1), s.Size(s.Fill, s.Fill), s.MinHeight(0)).Children(func() {
		// 1. Fixed Header with quiet dot status summary & Segmented mode switch
		dsPageHeader("tailnet-header", true, func() {
			ui.Column().Style(s.MinWidth(0), s.Shrink(1), s.Gap(2)).Children(func() {
				ui.Row().Style(s.Align(s.Center), s.Gap(10), s.Wrap(true)).Children(func() {
					dsPageTitle(func() string { return a.catalogTracked().TailnetTitle() })

					ui.Row().Style(s.Align(s.Center), s.Gap(dsSpaceSM)).Children(func() {
						isOff := func() bool {
							vm := stateMemo.Get()
							return !vm.enabled || vm.mode == string(tailnet.ModeOff)
						}

						ui.Show(isOff, func() {
							hollowStatusDot(pal.textDim.Alpha(0.5))
							ui.Text(func() string { return a.catalogTracked().TailnetModeOff() }).
								Style(s.FontSize(dsFontBody), s.TextColor(pal.textMuted), s.NoWrap(true))
						})

						ui.Show(func() bool { return !isOff() }, func() {
							statusDot(func() s.Color {
								switch stateMemo.Get().st.BackendState {
								case "Running":
									return pal.green
								case "NeedsLogin", "Starting":
									return pal.amber
								default:
									return pal.textDim
								}
							})
							ui.Text(func() string {
								vm := stateMemo.Get()
								cat := a.catalogTracked()
								if vm.st.ActiveMode == tailnet.ModeHost {
									return cat.TailnetModeHost()
								}
								if vm.st.ActiveMode == tailnet.ModeEmbedded {
									return cat.TailnetModeEmbedded()
								}
								switch tailnet.Mode(vm.mode) {
								case tailnet.ModeHost:
									return cat.TailnetModeHost()
								case tailnet.ModeEmbedded:
									return cat.TailnetModeEmbedded()
								default:
									return cat.TailnetModeAuto()
								}
							}).Style(s.FontSize(dsFontBody), s.TextColor(pal.textMuted), s.NoWrap(true))
							ui.Text("·").Style(s.FontSize(dsFontBody), s.TextColor(pal.textDim), s.NoWrap(true))
							ui.Text(func() string {
								vm := stateMemo.Get()
								return a.catalogTracked().TailnetOnlinePeersSummary(vm.onlineCount, len(vm.st.Peers))
							}).Style(s.FontSize(dsFontBody), s.FontFeatures("tnum"), s.TextColor(pal.textMuted), s.NoWrap(true))
						})
					})
				})
				ui.Text(func() string { return a.catalogTracked().TailnetSubtitle() }).
					Style(s.FontSize(dsFontCaption), s.TextColor(pal.textDim), s.SingleLine(true), s.Ellipsis("…"))
			})
		}, func() {
			modeOpts := []segmentedOption{
				{LabelFn: func() string { return a.catalogTracked().TailnetModeAuto() }},
				{LabelFn: func() string { return a.catalogTracked().TailnetModeHost() }},
				{LabelFn: func() string { return a.catalogTracked().TailnetModeEmbedded() }},
				{LabelFn: func() string { return a.catalogTracked().TailnetModeOff() }},
			}
			ui.Row().Style(s.NoShrink(true)).Children(func() {
				segmentedOptions(a.sig.tailnetModeIdx, modeOpts, func() {
					modeIdx := a.sig.tailnetModeIdx.Peek()
					var newMode tailnet.Mode
					switch modeIdx {
					case 0:
						newMode = tailnet.ModeAuto
						a.state.TailnetEnabled = true
					case 1:
						newMode = tailnet.ModeHost
						a.state.TailnetEnabled = true
					case 2:
						newMode = tailnet.ModeEmbedded
						a.state.TailnetEnabled = true
					default:
						newMode = tailnet.ModeOff
						a.state.TailnetEnabled = false
					}
					a.state.TailnetMode = string(newMode)
					a.saveState()
					if a.tailnetMgr != nil {
						a.tailnetMgr.RefreshAsync()
					}
					a.restartGatewayIfRunning()
				}).Key("tailnet-mode-switch")
			})
		})

		// 2. Scrollable Body (full width preserved so Sharing switches remain aligned)
		ui.ScrollView().Key("tailnet-scroll").Style(s.Grow(1), s.Size(s.Fill, s.Fill)).Children(func() {
			ui.Column().Key("tailnet-scroll-body").Style(s.Padding(16), s.Gap(14)).Children(func() {
				// Auth notification banner
				ui.Show(func() bool {
					st := stateMemo.Get().st
					return st.BackendState == "NeedsLogin" && st.AuthURL != ""
				}, func() {
					a.renderTailnetAuthBanner(stateMemo)
				})

				// Error banner
				ui.Show(func() bool {
					return stateMemo.Get().st.Error != ""
				}, func() {
					a.renderTailnetErrorBanner(stateMemo)
				})

				// Current Node Info
				a.renderTailnetNodeCard(stateMemo)

				// Inbound Sharing Options
				a.renderTailnetSharingCard()

				// Discovered Peers
				a.renderTailnetPeersCard(c, stateMemo)

				// Advanced Embedded Settings (Only shown in Embedded mode or when Auto falls back to Embedded)
				ui.Show(func() bool {
					vm := stateMemo.Get()
					return vm.mode == string(tailnet.ModeEmbedded) || vm.st.ActiveMode == tailnet.ModeEmbedded
				}, func() {
					a.renderTailnetAdvancedCard(c, stateMemo)
				})
			})
		})
	})
}

func (a *app) renderTailnetAuthBanner(stateMemo *ui.Memo[tailnetPageViewState]) {
	ui.Row().Key("tailnet-auth-banner").Style(
		s.Padding(12, 16, 12, 16), s.Radius(10),
		s.Background(pal.accentBg), s.BorderWidth(1), s.BorderColor(pal.accent.Alpha(0.3)),
		s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(12), s.Wrap(true),
	).Children(func() {
		ui.Row().Style(s.Align(s.Center), s.Gap(10), s.Grow(1), s.Shrink(1), s.MinWidth(0)).Children(func() {
			ui.Icon(iconAlert).Style(s.Width(16), s.Height(16), s.TextColor(pal.accent), s.NoShrink(true))
			ui.Column().Style(s.Grow(1), s.Shrink(1), s.MinWidth(0), s.Gap(2)).Children(func() {
				ui.Text(func() string { return a.catalogTracked().TailnetStatusNeedsLogin() }).
					Style(s.FontSize(13), s.FontWeight(s.Semibold), s.TextColor(pal.text))
				ui.Text(func() string { return stateMemo.Get().st.AuthURL }).
					Style(s.Font("monospace"), s.FontSize(11), s.TextColor(pal.textDim), s.SingleLine(true), s.Ellipsis("…"))
			})
		})
		ui.Row().Style(s.Align(s.Center), s.Gap(6), s.NoShrink(true)).Children(func() {
			ui.ButtonBase().
				Key("btn-open-auth-url").
				Label("btn-open-auth-url").
				Style(
					s.Height(28), s.Padding(0, 12, 0, 12), s.Radius(7),
					s.Background(pal.accent),
				).
				OnClick(func() {
					openBrowserURL(stateMemo.Peek().st.AuthURL)
				}).
				Children(func() {
					ui.Text(func() string { return a.catalogTracked().TailnetLoginBtn() }).
						Style(s.FontSize(12), s.FontWeight(s.Semibold), s.TextColor(s.RGB(255, 255, 255)), s.NoWrap(true))
				})

			quietToolbarButton(iconCopy, func() string { return a.catalogTracked().BtnCopy() }, false).
				Key("btn-copy-auth-url").
				Label("btn-copy-auth-url").
				Style(s.Height(28)).
				OnClick(func() {
					a.writeClipboard(stateMemo.Peek().st.AuthURL, a.catalog().TailnetCopiedAuthURL())
				})
		})
	})
}

func (a *app) renderTailnetErrorBanner(stateMemo *ui.Memo[tailnetPageViewState]) {
	ui.Row().Key("tailnet-error-banner").Style(
		s.Padding(10, 14, 10, 14), s.Radius(8),
		s.Background(pal.redBg), s.BorderWidth(1), s.BorderColor(pal.red.Alpha(0.25)),
		s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(10), s.Wrap(true),
	).Children(func() {
		ui.Row().Style(s.Align(s.Center), s.Gap(8), s.Grow(1), s.Shrink(1), s.MinWidth(0)).Children(func() {
			ui.Icon(iconAlert).Style(s.Width(15), s.Height(15), s.TextColor(pal.redText), s.NoShrink(true))
			ui.Text(func() string { return stateMemo.Get().st.Error }).
				Style(s.FontSize(12), s.TextColor(pal.redText), s.Grow(1), s.Shrink(1), s.MinWidth(0))
		})

		compactStripButton("btn-copy-tailnet-error", func() string { return a.catalogTracked().BtnCopy() }, pal.textMuted).
			Key("btn-copy-tailnet-error").
			Tooltip(func() string { return a.catalogTracked().ActionCopyError() }).
			OnClick(func() {
				a.writeClipboard(stateMemo.Peek().st.Error, a.catalog().ToastErrorCopied())
			})
	})
}

func (a *app) renderTailnetNodeCard(stateMemo *ui.Memo[tailnetPageViewState]) {
	copyAddrOf := func(st tailnet.Status) string {
		if len(st.Self.IPs) > 0 && strings.TrimSpace(st.Self.IPs[0]) != "" {
			return st.Self.IPs[0]
		}
		if st.Self.Hostname != "" {
			return st.Self.Hostname
		}
		return ""
	}

	ui.Column().Key("tailnet-node-card").Style(
		s.Padding(16), s.Radius(10),
		s.Background(pal.card), s.BorderWidth(1), s.BorderColor(pal.borderSubtle), s.Gap(12),
	).Children(func() {
		ui.Row().Style(s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(8), s.Wrap(true)).Children(func() {
			ui.Row().Style(s.Align(s.Center), s.Gap(10), s.Wrap(true)).Children(func() {
				ui.Text(func() string { return a.catalogTracked().TailnetNodeInfo() }).
					Style(s.FontSize(14), s.FontWeight(s.Semibold), s.TextColor(pal.text), s.NoWrap(true))
				ui.Row().Style(s.Align(s.Center), s.Gap(6)).Children(func() {
					isOffline := func() bool {
						b := stateMemo.Get().st.BackendState
						return b != "Running" && b != "NeedsLogin" && b != "Starting"
					}
					ui.Show(isOffline, func() {
						hollowStatusDot(pal.textDim.Alpha(0.5))
					})
					ui.Show(func() bool { return !isOffline() }, func() {
						statusDot(func() s.Color {
							if stateMemo.Get().st.BackendState == "Running" {
								return pal.green
							}
							return pal.amber
						})
					})
					ui.Text(func() string {
						cat := a.catalogTracked()
						switch stateMemo.Get().st.BackendState {
						case "Running":
							return cat.TailnetStatusConnected()
						case "NeedsLogin":
							return cat.TailnetStatusNeedsLogin()
						case "Starting":
							return cat.TailnetStarting()
						default:
							return cat.TailnetStatusOffline()
						}
					}).Style(
						s.FontSize(12),
						s.NoWrap(true),
						s.Dynamic(func() s.Attr {
							switch stateMemo.Get().st.BackendState {
							case "Running":
								return s.Of(s.FontWeight(s.Medium), s.TextColor(pal.greenText))
							case "NeedsLogin":
								return s.Of(s.FontWeight(s.Medium), s.TextColor(pal.amberText))
							case "Starting":
								return s.Of(s.FontWeight(s.Regular), s.TextColor(pal.textMuted))
							default:
								return s.Of(s.FontWeight(s.Regular), s.TextColor(pal.textDim))
							}
						}),
					)
				})
			})

			copyDisabled := func() bool { return copyAddrOf(stateMemo.Get().st) == "" }
			quietToolbarButtonReactive(iconCopy, func() string { return a.catalogTracked().TailnetCopyAddress() }, copyDisabled).
				Key("btn-copy-tailnet-addr").
				Label("btn-copy-tailnet-addr").
				Style(s.Height(28)).
				Disabled(copyDisabled).
				DimDisabled(false).
				OnClick(func() {
					addr := copyAddrOf(stateMemo.Peek().st)
					if addr == "" {
						return
					}
					a.writeClipboard(addr, a.catalog().TailnetAddressCopied())
				})
		})

		ui.Row().Key("tailnet-metrics-grid").Style(s.Gap(12), s.Wrap(true)).Children(func() {
			metricBox := func(labelFn, valFn func() string, tnum bool) {
				ui.Column().Style(
					s.Grow(1), s.MinWidth(140), s.Gap(3),
					s.Padding(10, 12, 10, 12), s.Radius(8),
					s.Background(pal.surface), s.BorderWidth(1), s.BorderColor(pal.borderSubtle),
				).Children(func() {
					ui.Text(labelFn).Style(s.FontSize(11), s.TextColor(pal.textDim), s.NoWrap(true))
					txtAttr := s.Of(s.Font("monospace"), s.FontSize(13), s.FontWeight(s.Semibold), s.TextColor(pal.text), s.SingleLine(true), s.Ellipsis("…"))
					if tnum {
						txtAttr = s.Of(txtAttr, s.FontFeatures("tnum"))
					}
					ui.Text(valFn).Style(txtAttr)
				})
			}
			metricBox(
				func() string { return a.catalogTracked().TailnetHostname() },
				func() string {
					if h := stateMemo.Get().st.Self.Hostname; h != "" {
						return h
					}
					return "-"
				},
				false,
			)
			metricBox(
				func() string { return a.catalogTracked().TailnetIPs() },
				func() string {
					if ips := strings.Join(stateMemo.Get().st.Self.IPs, "  /  "); ips != "" {
						return ips
					}
					return "-"
				},
				true,
			)
			metricBox(
				func() string { return a.catalogTracked().TailnetMagicDNS() },
				func() string {
					if d := stateMemo.Get().st.MagicDNSSuffix; d != "" {
						return d
					}
					return "-"
				},
				false,
			)
		})
	})
}

func (a *app) renderTailnetSharingCard() {
	ui.Column().Key("tailnet-sharing-card").Style(
		s.Padding(16), s.Radius(10),
		s.Background(pal.card), s.BorderWidth(1), s.BorderColor(pal.borderSubtle), s.Gap(10),
	).Children(func() {
		ui.Column().Style(s.Gap(2)).Children(func() {
			ui.Text(func() string { return a.catalogTracked().TailnetSharingTitle() }).
				Style(s.FontSize(14), s.FontWeight(s.Semibold), s.TextColor(pal.text))
			ui.Text(func() string { return a.catalogTracked().TailnetAdvertiseExitDesc() }).
				Style(s.FontSize(11), s.TextColor(pal.textDim))
		})

		switchRow("switch-tailnet-expose-mixed", func() string { return a.catalogTracked().TailnetExposeMixed() }, a.sig.tailnetExposeMixed, func() {
			a.state.TailnetExposeMixedPort = a.sig.tailnetExposeMixed.Peek()
			a.saveState()
			a.restartGatewayIfRunning()
		})

		ui.Box().Style(s.Width(s.Fill), s.Height(1), s.Background(pal.borderSubtle))

		switchRow("switch-tailnet-advertise-exit", func() string { return a.catalogTracked().TailnetAdvertiseExit() }, a.sig.tailnetAdvertiseExit, func() {
			a.state.TailnetAdvertiseExit = a.sig.tailnetAdvertiseExit.Peek()
			a.saveState()
			a.restartGatewayIfRunning()
		})

		ui.Box().Style(s.Width(s.Fill), s.Height(1), s.Background(pal.borderSubtle))

		switchRow("switch-tailnet-accept-routes", func() string { return a.catalogTracked().TailnetAcceptRoutes() }, a.sig.tailnetAcceptRoutes, func() {
			a.state.TailnetAcceptRoutes = a.sig.tailnetAcceptRoutes.Peek()
			a.saveState()
			a.restartGatewayIfRunning()
		})
	})
}

type tailnetPeerRowItem struct {
	index           int
	peer            tailnet.PeerInfo
	currentExitNode string
}

func (a *app) renderTailnetPeersCard(c *ui.Context, stateMemo *ui.Memo[tailnetPageViewState]) {
	type peersSnap struct {
		keys            []string
		byKey           map[string]tailnetPeerRowItem
		currentExitNode string
	}
	peersMemo := ui.NewMemoFunc(func() peersSnap {
		st := stateMemo.Get().st
		keys := make([]string, len(st.Peers))
		byKey := make(map[string]tailnetPeerRowItem, len(st.Peers))
		for i, p := range st.Peers {
			k := p.ID
			if k == "" {
				k = fmt.Sprintf("idx-%d", i)
			}
			keys[i] = k
			byKey[k] = tailnetPeerRowItem{
				index:           i,
				peer:            p,
				currentExitNode: st.CurrentExitNode,
			}
		}
		return peersSnap{keys: keys, byKey: byKey, currentExitNode: st.CurrentExitNode}
	}, nil)
	peerKeysMemo := ui.NewMemoFunc(func() []string {
		return peersMemo.Get().keys
	}, slices.Equal)

	metaStyle := s.Of(
		s.Font("monospace"), s.FontSize(11), s.FontFeatures("tnum"),
		s.TextColor(pal.textDim), s.SingleLine(true), s.Ellipsis("…"),
	)

	ui.Column().Key("tailnet-peers-card").Style(
		s.Padding(16), s.Radius(10),
		s.Background(pal.card), s.BorderWidth(1), s.BorderColor(pal.borderSubtle), s.Gap(10),
	).Children(func() {
		ui.Row().Style(s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(8)).Children(func() {
			ui.Row().Style(s.Align(s.Center), s.Gap(6)).Children(func() {
				ui.Text(func() string { return a.catalogTracked().TailnetPeersTitle() }).
					Style(s.FontSize(14), s.FontWeight(s.Semibold), s.TextColor(pal.text))
				ui.Text(func() string { return fmt.Sprintf("(%d)", len(stateMemo.Get().st.Peers)) }).
					Style(s.FontSize(12), s.FontFeatures("tnum"), s.TextColor(pal.textDim))
			})

			quietToolbarButton(iconRefresh, func() string { return a.catalogTracked().BtnRefresh() }, false).
				Key("btn-refresh-tailnet").
				Label("btn-refresh-tailnet").
				Style(s.Height(28)).
				OnClick(func() {
					if a.tailnetMgr != nil {
						a.tailnetMgr.RefreshAsync()
					}
				})
		})

		ui.Show(func() bool { return len(peerKeysMemo.Get()) == 0 }, func() {
			ui.Row().Style(s.Justify(s.Center), s.Padding(16, 0, 16, 0)).Children(func() {
				ui.Text(func() string { return a.catalogTracked().TailnetNoPeers() }).Style(s.FontSize(12), s.TextColor(pal.textDim))
			})
		})

		ui.Show(func() bool { return len(peerKeysMemo.Get()) > 0 }, func() {
			ui.Column().Style(s.Gap(0)).Children(func() {
				ui.For(peerKeysMemo, func(k string) string { return k }, func(rowKey string) {
					initial := peersMemo.Peek().byKey[rowKey]
					itemMemo := ui.NewMemoFunc(func() tailnetPeerRowItem {
						if cur, ok := peersMemo.Get().byKey[rowKey]; ok {
							return cur
						}
						return initial
					}, nil)

					ui.Show(func() bool { return itemMemo.Get().index > 0 }, func() {
						ui.Box().Style(s.Width(s.Fill), s.Height(1), s.Background(pal.borderSubtle))
					})

					peerKey := initial.peer.ID
					if peerKey == "" {
						peerKey = fmt.Sprintf("peer-row-%d", initial.index)
					} else {
						peerKey = "peer-row-" + peerKey
					}
					isCurrentExitFn := func() bool {
						cur := itemMemo.Get()
						return cur.peer.ExitNode || (cur.currentExitNode != "" && cur.currentExitNode == cur.peer.ID)
					}

					ui.Row().Key(peerKey).Style(
						s.Padding(10, 0, 10, 0),
						s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(10),
					).Children(func() {
						// Left: Status dot + Hostname + monospace metadata line
						ui.Row().Style(s.Align(s.Center), s.Gap(10), s.Grow(1), s.Shrink(1), s.MinWidth(0)).Children(func() {
							ui.Show(func() bool { return itemMemo.Get().peer.Online }, func() {
								statusDot(pal.green)
							}, func() {
								hollowStatusDot(pal.textDim.Alpha(0.5))
							})

							ui.Column().Style(s.Gap(2), s.Grow(1), s.Shrink(1), s.MinWidth(0)).Children(func() {
								ui.Text(func() string { return itemMemo.Get().peer.Hostname }).
									Style(s.FontSize(13), s.FontWeight(s.Semibold), s.TextColor(pal.text), s.SingleLine(true), s.Ellipsis("…"))

								ui.Show(func() bool {
									p := itemMemo.Get().peer
									return len(p.IPs) > 0 || p.OS != "" || !p.Online
								}, func() {
									ui.Text(func() string {
										p := itemMemo.Get().peer
										var metaParts []string
										if ipStr := strings.Join(p.IPs, ", "); ipStr != "" {
											metaParts = append(metaParts, ipStr)
										}
										if p.OS != "" {
											metaParts = append(metaParts, p.OS)
										}
										if !p.Online {
											metaParts = append(metaParts, a.catalogTracked().TailnetPeerOffline())
										}
										return strings.Join(metaParts, " · ")
									}).Style(metaStyle)
								})
							})
						})

						// Right: Exit Node Action
						ui.Row().Style(s.NoShrink(true)).Children(func() {
							ui.Show(isCurrentExitFn, func() {
								ui.ButtonBase().
									Key("btn-exit-active-" + initial.peer.ID).
									Label("btn-exit-active").
									Style(
										s.Padding(5, 10, 5, 10), s.Radius(6),
										s.Background(pal.accentBg), s.BorderWidth(1), s.BorderColor(pal.accent.Alpha(0.35)),
									).
									Tooltip(func() string { return a.catalogTracked().TailnetPeerClearExitNode() }).
									OnClick(func() {
										if a.tailnetMgr != nil {
											_ = a.tailnetMgr.SetExitNode(context.Background(), "")
											c.Toast(a.catalog().TailnetExitNodeDisconnected())
										}
									}).
									Children(func() {
										ui.Text(func() string { return a.catalogTracked().TailnetPeerActiveExitNode() }).
											Style(s.FontSize(11), s.FontWeight(s.Semibold), s.TextColor(pal.accentText), s.NoWrap(true))
									})
							}, func() {
								ui.Show(func() bool { return itemMemo.Get().peer.ExitNodeOption }, func() {
									quietToolbarButton(nil, func() string { return a.catalogTracked().TailnetPeerUseExitNode() }, false).
										Key("btn-exit-use-" + initial.peer.ID).
										Label("btn-exit-use").
										Style(s.Height(28)).
										Tooltip(func() string { return a.catalogTracked().TailnetPeerUseExitNode() }).
										OnClick(func() {
											if a.tailnetMgr != nil {
												cur := itemMemo.Peek().peer
												_ = a.tailnetMgr.SetExitNode(context.Background(), cur.ID)
												c.Toast(a.catalog().TailnetExitNodeSwitched(cur.Hostname))
											}
										})
								})
							})
						})
					})
				})
			})
		})
	})
}

func (a *app) renderTailnetAdvancedCard(c *ui.Context, stateMemo *ui.Memo[tailnetPageViewState]) {
	ui.Column().Key("tailnet-advanced-card").Style(
		s.Padding(16), s.Radius(10),
		s.Background(pal.card), s.BorderWidth(1), s.BorderColor(pal.borderSubtle), s.Gap(12),
	).Children(func() {
		ui.Row().Style(s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(8)).Children(func() {
			ui.Text(func() string { return a.catalogTracked().TailnetAdvancedTitle() }).
				Style(s.FontSize(14), s.FontWeight(s.Semibold), s.TextColor(pal.text))

			ui.Show(func() bool { return stateMemo.Get().mode == string(tailnet.ModeEmbedded) }, func() {
				ui.ButtonBase().
					Key("btn-tailnet-apply-reconnect").
					Label("btn-tailnet-apply-reconnect").
					Style(
						s.Padding(5, 10, 5, 10), s.Radius(6),
						s.Background(pal.accentBg), s.BorderWidth(1), s.BorderColor(pal.accent.Alpha(0.3)),
					).
					OnClick(func() {
						a.saveState()
						a.restartGatewayIfRunning()
						c.Toast(a.catalog().TailnetAppliedRestarted())
					}).
					Children(func() {
						ui.Text(func() string { return a.catalogTracked().TailnetApplyReconnect() }).
							Style(s.FontSize(11), s.FontWeight(s.Semibold), s.TextColor(pal.accentText), s.NoWrap(true))
					})
			})
		})

		ui.Row().Style(s.Gap(12), s.Wrap(true)).Children(func() {
			ui.Column().Style(s.Grow(1), s.MinWidth(200)).Children(func() {
				labeledInput("inp-tailnet-control-url", func() string { return a.catalogTracked().TailnetControlURL() }, a.sig.tailnetControlURL, "https://controlplane.tailscale.com").
					OnChange(func() {
						a.state.TailnetControlURL = a.sig.tailnetControlURL.Peek()
						a.saveState()
					})
			})
			ui.Column().Style(s.Grow(1), s.MinWidth(200)).Children(func() {
				labeledInput("inp-tailnet-hostname", func() string { return a.catalogTracked().TailnetCustomHostname() }, a.sig.tailnetHostname, "NaiveClient").
					OnChange(func() {
						a.state.TailnetHostname = a.sig.tailnetHostname.Peek()
						a.saveState()
					})
			})
		})
		labeledInput("inp-tailnet-auth-key", func() string { return a.catalogTracked().TailnetAuthKey() }, a.sig.tailnetAuthKey, "tskey-auth-...").
			OnChange(func() {
				a.state.TailnetAuthKey = a.sig.tailnetAuthKey.Peek()
				a.saveState()
			})
	})
}

func (a *app) restartGatewayIfRunning() {
	if a.state.GatewayEnabled || a.state.TailnetMode == string(tailnet.ModeEmbedded) {
		a.state.GatewayEnabled = true
		if err := a.startGatewayWithFallback(); err != nil {
			if a.tailnetMgr != nil {
				a.tailnetMgr.SetError(err.Error())
			}
		} else if a.tailnetMgr != nil {
			a.tailnetMgr.SetError("")
		}
	}
}

func openBrowserURL(rawURL string) {
	rawURL = strings.TrimSpace(rawURL)
	if rawURL == "" {
		return
	}
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", rawURL)
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", rawURL)
	default:
		cmd = exec.Command("xdg-open", rawURL)
	}
	_ = cmd.Start()
}

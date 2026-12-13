package app

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"naive-client/internal/boxengine"
	"naive-client/internal/config"
	"naive-client/internal/runner"
	"naive-client/internal/telemetry"
	"naive-client/locales"
)

var (
	styleNodeDrawerHelpBtn = s.Of(
		s.Width(18), s.Height(18), s.Radius(dsRadiusPill),
		s.Align(s.Center), s.Justify(s.Center),
		s.Background(pal.elevated),
		s.Hover(s.Background(pal.cardHover)),
	)
	styleNodeDrawerTelemetryGrid = s.Of(
		s.Columns(s.Repeat(2, s.Fr(1))),
		s.Gap(8),
	)
	styleNodeDrawerFooterStrip = s.Of(
		s.Align(s.Center),
		s.Justify(s.SpaceBetween),
		s.Gap(8),
		s.Padding(9, 0, 0, 0),
		s.BorderWidth(1, 0, 0, 0),
		s.BorderColor(pal.borderSubtle),
	)
	styleNodeDrawerCollapsibleTrigger = s.Of(
		s.Width(s.Fill),
		s.Align(s.Center),
		s.Justify(s.SpaceBetween),
		s.Padding(6, 4, 6, 4),
		s.Radius(6),
		s.Hover(s.Background(pal.elevated)),
	)
	styleNodeDrawerInlineNeutralChip = s.Of(
		s.Align(s.Center),
		s.NoShrink(true),
		s.PaddingX(6),
		s.PaddingY(1),
		s.Radius(4),
		s.Background(pal.elevated),
	)
	styleNodeDrawerInlineAccentChip = s.Of(
		s.Align(s.Center),
		s.NoShrink(true),
		s.PaddingX(6),
		s.PaddingY(1),
		s.Radius(4),
		s.Background(pal.accentBg),
	)
)

type nodeDrawerViewState struct {
	found      bool
	svc        config.Service
	displaySvc config.Service
	rt         runner.Status
	unhealthy  bool
	isRunning  bool
	canTest    bool
}

func (a *app) renderNodeDrawer() {
	stateMemo := ui.NewMemoFunc(func() nodeDrawerViewState {
		id := a.sig.activeNodeDrawerID.Get()
		if id == "" {
			return nodeDrawerViewState{}
		}
		_ = a.sig.services.Get()
		_ = a.sig.serviceStatusRev.Get()
		_ = a.sig.telemetryRev.Get()

		svc, ok := a.findService(id)
		if !ok {
			return nodeDrawerViewState{}
		}
		var rt runner.Status
		if a.mgr != nil {
			rt = a.mgr.StatusOf(svc.ID)
		}
		displaySvc := resolveRuntimeService(svc, rt)
		unhealthy := a.isNodeUnhealthy(svc, rt)
		isRunning := rt.State == runner.StateRunning || rt.State == runner.StateStarting
		return nodeDrawerViewState{
			found:      true,
			svc:        svc,
			displaySvc: displaySvc,
			rt:         rt,
			unhealthy:  unhealthy,
			isRunning:  isRunning,
			canTest:    rt.State == runner.StateRunning,
		}
	}, nil)

	// Auto-dismiss via Watch if the open node was deleted.
	ui.Watch(func() bool {
		return a.sig.activeNodeDrawerID.Get() != "" && !stateMemo.Get().found
	}, func(missing, _ bool) {
		if missing {
			a.setActiveNodeDrawerID("")
		}
	})

	ui.Show(func() bool { return stateMemo.Get().found }, func() {
		a.renderNodeDrawerContent(stateMemo)
	})
}

func (a *app) renderNodeDrawerContent(stateMemo *ui.Memo[nodeDrawerViewState]) {
	ui.Watch(a.sig.nodeDrawerHelpOpen.Get, func(open, _ bool) { a.nodeDrawerHelpOpen = open })
	ui.Watch(a.sig.nodeDrawerJSONOpen.Get, func(open, _ bool) { a.nodeDrawerJSONOpen = open })

	dsDrawerShell(dsDrawerSpec{
		BackdropKey: "node-drawer-backdrop",
		PanelKey:    "node-drawer-panel",
		OnDismiss:   func() { a.setActiveNodeDrawerID("") },
	}, func() {
		a.renderNodeDrawerHeader(stateMemo)

		dsDetailBody("node-drawer-scroll", nil, func() {
			a.renderNodeDrawerDiagnosticBanner(stateMemo)
			a.renderNodeDrawerTelemetryCard(stateMemo)
			a.renderNodeDrawerParamsCard(stateMemo)
			a.renderNodeDrawerConfigCard(stateMemo)
		})
	})
}

func (a *app) renderNodeDrawerHeader(stateMemo *ui.Memo[nodeDrawerViewState]) {
	tagsMemo := ui.NewMemoFunc(func() []string {
		svc := stateMemo.Get().svc
		var out []string
		for i, tag := range svc.Tags {
			if i >= 2 {
				break
			}
			if trimmed := strings.TrimSpace(tag); trimmed != "" {
				out = append(out, trimmed)
			}
		}
		return out
	}, slices.Equal)

	ui.Row().Style(styleRuleDrawerHeader).Children(func() {
		// Left: eyebrow + status dot & name + compact meta line
		ui.Column().Style(styleRuleDrawerTitleCol).Children(func() {
			dsDetailHeaderEyebrow(
				func() string { return a.catalogTracked().NodeDrawerTitle() },
				func() string {
					st := stateMemo.Get()
					txt, _ := runtimeStatusTextAndColor(a.catalogTracked(), st.rt.State, st.unhealthy)
					return txt
				},
				func() s.Color {
					st := stateMemo.Get()
					_, col := runtimeStatusTextAndColor(a.catalogTracked(), st.rt.State, st.unhealthy)
					return col
				},
			)

			ui.Row().Style(styleRuleDrawerTitleRow).Children(func() {
				renderServiceStatusDotReactive(
					func() runner.Status { return stateMemo.Get().rt },
					func() bool { return stateMemo.Get().unhealthy },
				)
				ui.Text(func() string { return stateMemo.Get().svc.Name }).Style(styleRuleDrawerTitleText)
			})

			ui.Row().Style(s.Align(s.Center), s.Gap(6), s.Padding(0, 0, 0, 15), s.MinWidth(0)).Children(func() {
				ui.Text(func() string { return nodeProtocolEngineLabel(stateMemo.Get().svc) }).
					Style(s.FontSize(11), s.FontWeight(s.Medium), s.TextColor(pal.textMuted), s.NoWrap(true), s.NoShrink(true))

				ui.Show(func() bool { return stateMemo.Get().svc.EffectiveProtocol() == config.ProtoWARP }, func() {
					ui.Show(func() bool { return stateMemo.Get().svc.IsBuiltinWarp() }, func() {
						drawerInlineNeutralChip(func() string { return a.catalogTracked().BuiltinTag() })
					})
					drawerInlineNeutralChip(func() string { return a.warpTransportPillLabel(stateMemo.Get().svc) })
				}, func() {
					ui.Show(func() bool { return stateMemo.Get().svc.EnableWARP }, func() {
						drawerInlineAccentChip(func() string { return "➔ " + a.warpTransportPillLabel(stateMemo.Get().svc) })
					})
				})

				ui.For(tagsMemo, func(tag string) string { return tag }, func(tag string) {
					drawerInlineNeutralChip("#" + tag)
				})
			})
		})

		// Right: Logs + Edit | Start/Stop Switch + Close
		ui.Row().Style(styleRuleDrawerActionsRow).Children(func() {
			subtleActionChip(iconList, func() string { return a.catalogTracked().NodeDrawerLogsShort() }, false).
				Key("btn-drawer-logs-node").
				Label(func() string { return a.catalogTracked().NodeDrawerLogs() }).
				Tooltip(func() string { return a.catalogTracked().NodeDrawerLogs() }).
				OnClick(func() {
					targetID := stateMemo.Peek().svc.ID
					a.setActiveNodeDrawerID("")
					a.setActiveLogDrawerID(targetID)
				})

			editLocked := func() bool {
				st := stateMemo.Get()
				return st.svc.IsBuiltinWarp() && st.isRunning
			}
			subtleActionChip(iconEdit, func() string { return a.catalogTracked().ActionEdit() }, editLocked).
				Key("btn-drawer-edit-node").
				Label(func() string { return a.catalogTracked().NodeDrawerEdit() }).
				Tooltip(func() string { return a.catalogTracked().NodeDrawerEdit() }).
				OnClick(func() {
					st := stateMemo.Peek()
					if !(st.svc.IsBuiltinWarp() && st.isRunning) {
						a.openEditServiceFromDrawer(st.svc)
					}
				})

			ui.Box().Style(styleRuleDrawerDivider)

			toggleTip := func() string {
				cat := a.catalogTracked()
				if stateMemo.Get().isRunning {
					return cat.ActionStopNode()
				}
				return cat.ActionStartNode()
			}
			switchOn := ui.NewSignal(stateMemo.Peek().isRunning)
			ui.Watch(func() bool { return stateMemo.Get().isRunning }, func(running, _ bool) {
				if switchOn.Peek() != running {
					switchOn.Set(running)
				}
			})
			ui.Switch(switchOn, "").
				Key("drawer-toggle").
				Label(toggleTip).
				Tooltip(toggleTip).
				OnChange(func() {
					a.toggleService(stateMemo.Peek().svc)
				})

			quietRowIconButton(iconClose, func() string { return a.catalogTracked().NodeDrawerClose() }, false, false).
				Key("btn-drawer-close-node").
				Tooltip(func() string { return a.catalogTracked().NodeDrawerClose() }).
				OnClick(func() { a.setActiveNodeDrawerID("") })
		})
	})
}

func (a *app) renderNodeDrawerDiagnosticBanner(stateMemo *ui.Memo[nodeDrawerViewState]) {
	ui.Show(func() bool { return stateMemo.Get().rt.LastError != "" }, func() {
		ui.Column().Key("drawer-error-diag").Style(
			s.Gap(8), s.Padding(12), s.Radius(10),
			s.Background(pal.redBg), s.BorderWidth(1), s.BorderColor(pal.red.Alpha(0.24)),
		).Children(func() {
			ui.Row().Style(s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(8)).Children(func() {
				ui.Row().Style(s.Align(s.Center), s.Gap(6)).Children(func() {
					ui.Icon(iconAlert).Style(s.Width(13), s.Height(13), s.TextColor(pal.redText))
					ui.Text(func() string { return a.catalogTracked().StatusError() }).
						Style(s.FontSize(12), s.FontWeight(s.Bold), s.TextColor(pal.redText))
				})
				subtleActionChip(iconCopy, func() string { return a.catalogTracked().BtnCopy() }, false).
					Key("btn-copy-drawer-err").
					Tooltip(func() string { return a.catalogTracked().ActionCopyError() }).
					OnClick(func() {
						a.writeClipboard(stateMemo.Peek().rt.LastError, a.catalog().ToastErrorCopied())
					})
			})
			ui.Text(func() string { return stateMemo.Get().rt.LastError }).
				Style(s.FontSize(11), s.TextColor(pal.redText), s.LineHeight(1.4))
		})
	}, func() {
		diagMemo := ui.NewMemoFunc(func() (res struct {
			hint   string
			isWarp bool
		}) {
			st := stateMemo.Get()
			if !st.unhealthy {
				return res
			}
			_ = a.catalogTracked()
			res.hint, res.isWarp, _ = a.diagnoseNodeUnhealthy(st.svc, st.rt)
			return res
		}, nil)

		ui.Show(func() bool { return diagMemo.Get().hint != "" }, func() {
			ui.Column().Key("drawer-unhealthy-diag").Style(
				s.Gap(6), s.Padding(12), s.Radius(10),
				s.Background(pal.amberBg), s.BorderWidth(1), s.BorderColor(pal.amber.Alpha(0.28)),
			).Children(func() {
				ui.Row().Style(s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(8)).Children(func() {
					ui.Text(func() string { return a.catalogTracked().NodeUnhealthyDiagnosticTitle() }).
						Style(s.FontSize(12), s.FontWeight(s.Bold), s.TextColor(pal.amberText))
					ui.Show(func() bool { return diagMemo.Get().isWarp }, func() {
						compactStripButton(
							func() string { return a.catalogTracked().ActionGoToCloudflare() },
							func() string { return a.catalogTracked().ActionGoToCloudflare() },
							pal.text,
						).Key("btn-drawer-goto-cf").OnClick(func() {
							a.setActiveNodeDrawerID("")
							a.setActiveTab(TabCloudflare)
						})
					})
				})
				ui.Text(func() string { return diagMemo.Get().hint }).
					Style(s.FontSize(11), s.TextColor(pal.textMuted), s.LineHeight(1.4))
			})
		})
	})
}

type nodeDrawerMetrics struct {
	ewmaText, ewmaSub   string
	ewmaColor           s.Color
	probeText, probeTip string
	probeColor          s.Color
	probeCompact        bool
	rateText            string
	rateColor           s.Color
	rateCompact         bool
	scoreText           string
	scoreColor          s.Color
	circuitText         string
	circuitColor        s.Color
	bwText, bwTip       string
	bwColor             s.Color
}

func (a *app) renderNodeDrawerTelemetryCard(stateMemo *ui.Memo[nodeDrawerViewState]) {
	metricsMemo := ui.NewMemoFunc(func() nodeDrawerMetrics {
		st := stateMemo.Get()
		cat := a.catalogTracked()
		running := st.canTest
		rt := st.rt

		m := nodeDrawerMetrics{
			ewmaText:     "—",
			ewmaColor:    pal.textDim,
			probeText:    "—",
			probeColor:   pal.textDim,
			rateText:     "—",
			rateColor:    pal.textDim,
			scoreText:    "—",
			scoreColor:   pal.textDim,
			circuitText:  "—",
			circuitColor: pal.textDim,
			bwText:       "—",
			bwColor:      pal.textDim,
		}

		if running && a.tracker != nil {
			sc := a.tracker.GetScore(st.svc.ID)
			if sc.EWMA > 0 {
				ms := int(max(1, sc.EWMA.Milliseconds()))
				m.ewmaText = fmt.Sprintf("%d ms", ms)
				m.ewmaColor = latencyThresholdColor(ms)
			} else {
				m.ewmaText = cat.NodeDrawerAwaitingSample()
				m.ewmaSub = "small"
			}
			if sc.TotalDials > 0 {
				pct := sc.SuccessRate * 100
				m.rateText = fmt.Sprintf("%.1f%% (%d/%d)", pct, sc.SuccessfulDials, sc.TotalDials)
				switch {
				case pct >= 95:
					m.rateColor = pal.text
				case pct >= 75:
					m.rateColor = pal.amberText
				default:
					m.rateColor = pal.redText
				}
			} else {
				m.rateText = cat.NodeDrawerAwaitingSample()
				m.rateCompact = true
			}
			m.scoreText = cat.NodeDrawerScorePts(fmt.Sprintf("%.1f", sc.Score))
			m.scoreColor = pal.text

			switch {
			case sc.CircuitState == telemetry.CircuitHalfOpen:
				m.circuitText, m.circuitColor = circuitLabelForScore(cat, sc), pal.amberText
			case sc.IsBroken || sc.CircuitState == telemetry.CircuitOpen:
				m.circuitText, m.circuitColor = circuitLabelForScore(cat, sc), pal.redText
			case sc.ConsecutiveFailures > 0:
				m.circuitText, m.circuitColor = fmt.Sprintf("%d", sc.ConsecutiveFailures), pal.amberText
			case st.unhealthy:
				m.circuitText, m.circuitColor = cat.StatusUnhealthy(), pal.amberText
			default:
				m.circuitText, m.circuitColor = cat.NodeDrawerCircuitNormal(), pal.greenText
			}
		} else if running {
			if st.unhealthy {
				m.circuitText, m.circuitColor = cat.StatusUnhealthy(), pal.amberText
			} else {
				m.circuitText, m.circuitColor = cat.NodeDrawerCircuitNormal(), pal.greenText
			}
		}

		if rt.Probing {
			if rt.AutoProbing {
				m.probeText = cat.AutoProbingShort()
				m.probeColor = pal.textMuted
				m.probeTip = cat.AutoProbing()
			} else {
				m.probeText = cat.LatencyTestingShort()
				m.probeColor = pal.amberText
			}
		} else if rt.ProbeError != "" {
			m.probeText = cat.LatencyFailed()
			m.probeColor = pal.redText
			m.probeTip = rt.ProbeError
		} else if rt.Latency > 0 {
			ms := int(max(1, rt.Latency.Milliseconds()))
			m.probeText = fmt.Sprintf("%d ms", ms)
			m.probeColor = latencyThresholdColor(ms)
		} else if running {
			m.probeText = cat.NodeDrawerNotTested()
			m.probeCompact = true
		}

		switch {
		case rt.SpeedTesting && rt.DownloadSpeed > 0:
			m.bwText, m.bwColor = "↓ "+runner.FormatSpeed(rt.DownloadSpeed), pal.amberText
		case rt.SpeedTesting:
			m.bwText, m.bwColor = "—", pal.amberText
		case rt.SpeedError != "":
			m.bwText, m.bwColor, m.bwTip = cat.DownloadFailed(), pal.redText, rt.SpeedError
		case rt.DownloadSpeed > 0:
			m.bwText, m.bwColor = "↓ "+runner.FormatSpeed(rt.DownloadSpeed), pal.text
		}

		return m
	}, nil)

	dsDetailCard(func() {
		// Card Header: Section label + ? Help Popover + Immediate Ping/Speed actions
		ui.Row().Style(s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
			ui.Row().Style(s.Align(s.Center), s.Gap(6)).Children(func() {
				dsDetailSectionTitle(func() string { return a.catalogTracked().NodeDrawerTelemetry() })

				helpBtn := ui.ButtonBase().
					Key("btn-drawer-telemetry-help").
					Label(func() string { return a.catalogTracked().NodeDrawerMetricsHelpButton() }).
					Tooltip(func() string { return a.catalogTracked().NodeDrawerMetricsHelpButton() }).
					Style(styleNodeDrawerHelpBtn).
					OnClick(func() {
						next := !a.sig.nodeDrawerHelpOpen.Peek()
						a.nodeDrawerHelpOpen = next
						a.sig.nodeDrawerHelpOpen.Set(next)
					}).
					Children(func() {
						ui.Text("?").Style(s.FontSize(10), s.FontWeight(s.Semibold), s.TextColor(pal.textMuted))
					})
				a.renderNodeDrawerHelpPopover(helpBtn)
			})

			ui.Row().Style(s.Align(s.Center), s.Gap(4)).Children(func() {
				probeDisabled := func() bool {
					st := stateMemo.Get()
					manualProbing := st.rt.Probing && !st.rt.AutoProbing
					return !st.canTest || manualProbing
				}
				compactSubtleActionChip(iconBolt, func() string { return a.catalogTracked().ActionLatency() }, probeDisabled).
					Key("btn-drawer-probe").
					Tooltip(func() string {
						st := stateMemo.Get()
						cat := a.catalogTracked()
						if !st.canTest {
							return cat.TestRequiresRunning()
						}
						if st.rt.Probing && st.rt.AutoProbing {
							return cat.AutoProbingActionHint()
						}
						return ""
					}).
					OnClick(func() {
						a.triggerServiceProbe(stateMemo.Peek().svc)
					})

				ui.Show(func() bool { return stateMemo.Get().rt.SpeedTesting }, func() {
					compactDangerActionChip(iconStop, func() string { return a.catalogTracked().ActionCancelSpeed() }).
						Key("btn-drawer-speed").
						Tooltip(func() string { return a.catalogTracked().ActionCancelSpeed() }).
						OnClick(func() { a.cancelServiceDownloadTest(stateMemo.Peek().svc) })
				}, func() {
					compactSubtleActionChip(iconDownload, func() string { return a.catalogTracked().ActionDownload() }, func() bool {
						return !stateMemo.Get().canTest
					}).
						Key("btn-drawer-speed").
						Tooltip(func() string {
							if !stateMemo.Get().canTest {
								return a.catalogTracked().TestRequiresRunning()
							}
							return ""
						}).
						OnClick(func() { a.triggerServiceDownloadTest(stateMemo.Peek().svc) })
				})
			})
		})

		// 2x2 Tabular Metrics Grid
		ui.Box().Key("drawer-telemetry-grid").Style(styleNodeDrawerTelemetryGrid).Children(func() {
			dsDetailMetricTile(
				func() string { return a.catalogTracked().NodeDrawerRealLatency() },
				func() string { return metricsMemo.Get().ewmaText },
				func() s.Color { return metricsMemo.Get().ewmaColor },
				false,
			)
			dsDetailMetricTile(
				func() string { return a.catalogTracked().NodeDrawerProbeLatency() },
				func() string { return metricsMemo.Get().probeText },
				func() s.Color { return metricsMemo.Get().probeColor },
				false,
				func() string { return metricsMemo.Get().probeTip },
			)
			dsDetailMetricTile(
				func() string { return a.catalogTracked().NodeDrawerSuccessRate() },
				func() string { return metricsMemo.Get().rateText },
				func() s.Color { return metricsMemo.Get().rateColor },
				false,
			)
			dsDetailMetricTile(
				func() string { return a.catalogTracked().NodeDrawerFinalScore() },
				func() string { return metricsMemo.Get().scoreText },
				func() s.Color { return metricsMemo.Get().scoreColor },
				false,
			)
		})

		ui.Show(func() bool { return stateMemo.Get().rt.ProbeError != "" }, func() {
			ui.Text(func() string { return stateMemo.Get().rt.ProbeError }).
				Style(s.FontSize(11), s.TextColor(pal.redText), s.LineHeight(1.35))
		})
		ui.Show(func() bool { return stateMemo.Get().rt.SpeedError != "" }, func() {
			ui.Text(func() string { return stateMemo.Get().rt.SpeedError }).
				Style(s.FontSize(11), s.TextColor(pal.redText), s.LineHeight(1.35))
		})

		// Compact Circuit + Bandwidth footer
		ui.Row().Style(styleNodeDrawerFooterStrip).Children(func() {
			ui.Row().Style(s.Align(s.Center), s.Gap(4)).Children(func() {
				ui.Text(func() string { return a.catalogTracked().NodeDrawerCircuitLabel() + ":" }).
					Style(s.FontSize(11), s.TextColor(pal.textMuted))
				ui.Text(func() string { return metricsMemo.Get().circuitText }).
					Style(s.FontSize(11), s.FontWeight(s.Medium), s.TextColor(func() s.Color { return metricsMemo.Get().circuitColor }), s.NoWrap(true))
			})
			ui.Row().Style(s.Align(s.Center), s.Gap(4)).Children(func() {
				ui.Text(func() string { return a.catalogTracked().NodeDrawerBandwidthLabel() + ":" }).
					Style(s.FontSize(11), s.TextColor(pal.textMuted))
				ui.Text(func() string { return metricsMemo.Get().bwText }).
					Tooltip(func() string { return metricsMemo.Get().bwTip }).
					Style(s.FontSize(11), s.FontWeight(s.Medium), s.FontFeatures("tnum"), s.TextColor(func() s.Color { return metricsMemo.Get().bwColor }), s.NoWrap(true))
			})
		})

		ui.Show(func() bool { return stateMemo.Get().svc.IsNaiveHTTP2Sidecar() }, func() {
			ui.Row().Style(styleNodeDrawerFooterStrip, s.Gap(10)).Children(func() {
				ui.Text(func() string { return a.catalogTracked().NaiveH2TelemetryHint() }).
					Style(s.FontSize(11), s.TextColor(pal.textMuted), s.LineHeight(1.35), s.Grow(1), s.Shrink(1), s.MinWidth(0))
				compactSubtleActionChip(iconRefresh, func() string { return a.catalogTracked().ActionRestartNode() }, func() bool {
					return !stateMemo.Get().canTest
				}).
					Key("btn-drawer-restart-h2").
					Label(func() string { return "btn-drawer-restart-" + stateMemo.Get().svc.ID }).
					Tooltip(func() string {
						cat := a.catalogTracked()
						if !stateMemo.Get().canTest {
							return cat.TestRequiresRunning()
						}
						return cat.ActionRestartH2Tooltip()
					}).
					Style(s.NoShrink(true)).
					OnClick(func() {
						st := stateMemo.Peek()
						if st.canTest {
							a.restartService(st.svc)
						}
					})
			})
		})
	})
}

func (a *app) renderNodeDrawerHelpPopover(anchor ui.Element) {
	dsHelpPopover(anchor, a.sig.nodeDrawerHelpOpen, 320, ui.Placement{Side: ui.SideBottom, Align: s.Start, Offset: 4}, func() {
		ui.Text(func() string { return a.catalogTracked().NodeDrawerTelemetryHelp() }).
			Style(s.FontSize(dsFontBody), s.FontWeight(s.Bold), s.TextColor(pal.text))
		ui.Text(func() string { return a.catalogTracked().NodeDrawerProbeLatencyDesc() }).Style(styleHintText, s.TextColor(pal.textMuted))
		ui.Text(func() string { return a.catalogTracked().NodeDrawerRealLatencyDesc() }).Style(styleHintText, s.TextColor(pal.textMuted))
		ui.Text(func() string { return a.catalogTracked().NodeDrawerSuccessRateDesc() }).Style(styleHintText, s.TextColor(pal.textMuted))
		ui.Text(func() string { return a.catalogTracked().NodeDrawerCircuitDesc() }).Style(styleHintText, s.TextColor(pal.textMuted))
		ui.Text(func() string { return a.catalogTracked().NodeDrawerFinalScoreDesc() }).Style(styleHintText, s.TextColor(pal.textMuted))
	})
}

func (a *app) nodeIPv6StatusDisplay(svc config.Service) (string, s.Color) {
	return a.nodeIPv6StatusDisplayWith(a.catalog(), svc)
}

func (a *app) nodeIPv6StatusDisplayWith(cat locales.Messages, svc config.Service) (string, s.Color) {
	switch svc.EffectiveIPv6Mode() {
	case config.IPv6ModeUnsupported:
		return cat.NodeIPv6StatusUnsupported(), pal.amberText
	case config.IPv6ModeSupported:
		return cat.NodeIPv6StatusSupported(), pal.greenText
	}
	if svc.EffectiveProtocol() == config.ProtoWARP || svc.EnableWARP {
		return cat.NodeIPv6StatusSupportedWarp(), pal.greenText
	}
	if a.tracker != nil {
		switch a.tracker.GetScore(svc.ID).IPv6Capability {
		case telemetry.IPv6Supported:
			return cat.NodeIPv6StatusSupported(), pal.greenText
		case telemetry.IPv6Unsupported:
			return cat.NodeIPv6StatusUnsupported(), pal.amberText
		}
	}
	return cat.NodeIPv6StatusUnknown(), pal.textDim
}

func (a *app) renderNodeDrawerParamsCard(stateMemo *ui.Memo[nodeDrawerViewState]) {
	listenSummaryFn := func() string {
		st := stateMemo.Get()
		svc := st.displaySvc
		cat := a.catalogTracked()
		if svc.EffectiveEngine() != config.EngineSidecar {
			return cat.NodeDrawerLocalListenInProcess()
		}
		listens := strings.Join(svc.Listens, ", ")
		if listens == "" || svc.PrimaryListen() == "socks://127.0.0.1:0" {
			if st.rt.State == runner.StateRunning && st.rt.PID > 0 {
				return svc.PrimaryListen()
			}
			return "Auto Loopback (:0)"
		}
		return listens
	}

	remoteFn := func() string {
		svc := stateMemo.Get().displaySvc
		remote := svc.RedactedProxy()
		if remote == "" {
			remote = svc.CompactRemoteEndpoint()
		}
		if remote == "" {
			remote = a.catalogTracked().NoRemoteConfigured()
		}
		return remote
	}

	dsDetailCard(func() {
		dsDetailSectionTitle(func() string { return a.catalogTracked().NodeDrawerNetwork() })

		dsDetailKvGroup(func() {
			// PID
			dsDetailKvRow(
				func() string { return a.catalogTracked().NodeDrawerPID() },
				func() string {
					st := stateMemo.Get()
					cat := a.catalogTracked()
					if st.rt.State == runner.StateRunning {
						if st.rt.PID > 0 {
							return fmt.Sprintf("PID %d", st.rt.PID)
						}
						if st.displaySvc.EffectiveEngine() == config.EngineSingBox {
							return cat.NodeDrawerPIDEmbedded()
						}
					}
					return cat.NodeDrawerPIDNone()
				},
				false, true,
				func() s.Color {
					st := stateMemo.Get()
					if st.rt.State == runner.StateRunning {
						if st.rt.PID > 0 {
							return pal.text
						}
						if st.displaySvc.EffectiveEngine() == config.EngineSingBox {
							return pal.textMuted
						}
					}
					return pal.textDim
				},
			)

			// Local Listen
			dsDetailKvRow(
				func() string { return a.catalogTracked().NodeDrawerLocalListen() },
				listenSummaryFn,
				false, false, pal.text, listenSummaryFn,
			)

			// Remote Endpoint
			dsDetailKvRow(
				func() string { return a.catalogTracked().NodeDrawerRemoteEndpoint() },
				remoteFn,
				true, false, pal.textMuted, remoteFn,
			)

			// AutoStart
			dsDetailKvRow(
				func() string { return a.catalogTracked().NodeDrawerAutoStart() },
				func() string {
					cat := a.catalogTracked()
					if stateMemo.Get().displaySvc.AutoStart {
						return cat.NodeDrawerEnabled()
					}
					return cat.NodeDrawerDisabled()
				},
				false, false,
				func() s.Color {
					if stateMemo.Get().displaySvc.AutoStart {
						return pal.text
					}
					return pal.textDim
				},
			)

			ui.Show(func() bool { return stateMemo.Get().displaySvc.InsecureConcurrency > 1 }, func() {
				dsDetailKvRow(
					func() string { return a.catalogTracked().NodeDrawerConcurrency() },
					func() string { return fmt.Sprintf("%dx", stateMemo.Get().displaySvc.InsecureConcurrency) },
					false, true, pal.text,
				)
			})

			ui.Show(func() bool {
				svc := stateMemo.Get().displaySvc
				return svc.EnableWARP && svc.EffectiveProtocol() != config.ProtoWARP
			}, func() {
				dsDetailKvRow(
					func() string { return a.catalogTracked().NodeDrawerWarpChain() },
					func() string { return a.warpTransportPillLabel(stateMemo.Get().displaySvc) },
					false, false, pal.text,
				)
			})

			dsDetailKvRow(
				func() string { return a.catalogTracked().NodeIPv6CapabilityLabel() },
				func() string {
					txt, _ := a.nodeIPv6StatusDisplayWith(a.catalogTracked(), stateMemo.Get().displaySvc)
					return txt
				},
				false, false,
				func() s.Color {
					_, col := a.nodeIPv6StatusDisplayWith(a.catalogTracked(), stateMemo.Get().displaySvc)
					return col
				},
			)

			ui.Show(func() bool { return stateMemo.Get().rt.Restarts > 0 }, func() {
				dsDetailKvRow(
					func() string { return a.catalogTracked().NodeDrawerRestarts() },
					func() string { return a.catalogTracked().RestartsPill(stateMemo.Get().rt.Restarts) },
					false, true, pal.amberText,
				)
			})

			ui.Show(func() bool { return len(stateMemo.Get().displaySvc.Tags) > 2 }, func() {
				dsDetailKvRow(
					func() string { return a.catalogTracked().TagsLabel() },
					func() string { return strings.Join(stateMemo.Get().displaySvc.Tags, ", ") },
					false, false, pal.textMuted,
				)
			})
		})

		// Subtle ID metadata footer
		ui.Row().Style(
			s.Align(s.Center), s.Justify(s.SpaceBetween),
			s.Padding(6, 0, 0, 0), s.BorderWidth(1, 0, 0, 0), s.BorderColor(pal.borderSubtle),
		).Children(func() {
			ui.Text("ID").Style(s.FontSize(11), s.TextColor(pal.textDim))
			ui.Text(func() string { return stateMemo.Get().displaySvc.ID }).
				Style(s.Font("monospace"), s.FontSize(11), s.TextColor(pal.textDim))
		})
	})
}

func (a *app) renderNodeDrawerConfigCard(stateMemo *ui.Memo[nodeDrawerViewState]) {
	shareURIMemo := ui.NewMemo(func() string {
		return stateMemo.Get().displaySvc.ShareURI()
	})
	localURIMemo := ui.NewMemo(func() string {
		svc := stateMemo.Get().displaySvc
		if svc.EffectiveEngine() != config.EngineSidecar {
			return ""
		}
		return svc.V2rayNSocksURI()
	})

	dsDetailCard(func() {
		dsDetailSectionTitle(func() string { return a.catalogTracked().NodeDrawerConfigPreview() })

		ui.Show(func() bool { return shareURIMemo.Get() != "" }, func() {
			dsDetailInsetBlock(5, func() {
				ui.Row().Style(s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
					ui.Text(func() string { return a.catalogTracked().PreviewNaiveShareLink() }).
						Style(s.FontSize(11), s.FontWeight(s.Medium), s.TextColor(pal.textMuted))
					compactSubtleActionChip(iconCopy, func() string { return a.catalogTracked().BtnCopy() }, false).
						Key("drawer-preview-copy-share").
						OnClick(func() {
							a.writeClipboard(shareURIMemo.Peek(), a.catalog().CopiedNaiveShareLink())
						})
				})
				ui.Text(shareURIMemo).
					Tooltip(shareURIMemo.Get).
					Style(s.Font("monospace"), s.FontSize(11), s.TextColor(pal.text), s.SingleLine(true), s.Ellipsis("…"))
			})
		})

		ui.Show(func() bool { return stateMemo.Get().displaySvc.EffectiveEngine() == config.EngineSidecar }, func() {
			dsDetailInsetBlock(5, func() {
				ui.Row().Style(s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
					ui.Text(func() string { return a.catalogTracked().PreviewLocalLink() }).
						Style(s.FontSize(11), s.FontWeight(s.Medium), s.TextColor(pal.textMuted))
					compactSubtleActionChip(iconCopy, func() string { return a.catalogTracked().BtnCopy() }, false).
						Key("drawer-preview-copy-local").
						OnClick(func() {
							a.writeClipboard(localURIMemo.Peek(), a.catalog().CopiedLocalLink())
						})
				})
				ui.Text(localURIMemo).
					Tooltip(localURIMemo.Get).
					Style(s.Font("monospace"), s.FontSize(11), s.TextColor(pal.accent), s.SingleLine(true), s.Ellipsis("…"))
			})
		})

		// Collapsible Core Engine JSON Preview
		col := ui.CollapsibleBase(a.sig.nodeDrawerJSONOpen)
		col.Trigger.Key("drawer-json-collapsible").Style(styleNodeDrawerCollapsibleTrigger).Children(func() {
			ui.Text(func() string {
				title, _ := nodeCoreJSONMeta(a.catalogTracked(), stateMemo.Get().displaySvc)
				return title
			}).Style(s.FontSize(11), s.FontWeight(s.Medium), s.TextColor(pal.textMuted), s.SingleLine(true), s.Ellipsis("…"), s.Shrink(1), s.MinWidth(0))
			ui.Row().Style(s.Align(s.Center), s.Gap(4), s.NoShrink(true)).Children(func() {
				ui.Text(func() string {
					cat := a.catalogTracked()
					if a.sig.nodeDrawerJSONOpen.Get() {
						return cat.NodeDrawerCollapsePreview()
					}
					return cat.NodeDrawerExpandPreview()
				}).Style(s.FontSize(11), s.FontWeight(s.Medium), s.TextColor(pal.accentText), s.NoWrap(true))
				ui.Icon(func() *ui.SVG {
					if a.sig.nodeDrawerJSONOpen.Get() {
						return iconChevronUp
					}
					return iconChevronDown
				}).Style(s.Width(12), s.Height(12), s.TextColor(pal.accentText))
			})
		})

		col.Panel(func(panel ui.Element) {
			panel.Style(s.Padding(4, 0, 0, 0))
			jsonMemo := ui.NewMemoFunc(func() (out struct {
				raw   string
				toast string
			}) {
				out.raw, out.toast = buildNodeCoreConfigJSON(a.catalogTracked(), stateMemo.Get().displaySvc)
				return out
			}, nil)
			dsDetailInsetBlock(6, func() {
				ui.Row().Style(s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
					ui.Text("JSON").Style(s.FontSize(11), s.FontWeight(s.Medium), s.TextColor(pal.textDim))
					compactSubtleActionChip(iconCopy, func() string { return a.catalogTracked().BtnCopyJSON() }, false).
						Key("drawer-preview-copy-core-json").
						Label(func() string {
							_, copyKey := nodeCoreJSONMeta(a.catalogTracked(), stateMemo.Get().displaySvc)
							return copyKey
						}).
						OnClick(func() {
							res := jsonMemo.Peek()
							a.writeClipboard(res.raw, res.toast)
						})
				})
				ui.Text(func() string { return jsonMemo.Get().raw }).
					Style(s.Font("monospace"), s.FontSize(11), s.TextColor(pal.text), s.LineHeight(1.35))
			})
		})
	})
}

func runtimeStatusTextAndColor(cat locales.Messages, st runner.State, unhealthy bool) (string, s.Color) {
	if unhealthy && st == runner.StateRunning {
		return cat.StatusUnhealthy(), pal.amberText
	}
	switch st {
	case runner.StateRunning:
		return cat.StatusRunning(), pal.greenText
	case runner.StateStarting:
		return cat.StatusStarting(), pal.amberText
	case runner.StateError:
		return cat.StatusError(), pal.redText
	default:
		return cat.StatusStopped(), pal.textMuted
	}
}

func drawerInlineNeutralChip[V ui.StringValue](label V) {
	ui.Row().Style(styleNodeDrawerInlineNeutralChip).Children(func() {
		ui.Text(label).Style(s.FontSize(10), s.FontWeight(s.Medium), s.TextColor(pal.textMuted), s.NoWrap(true))
	})
}

func drawerInlineAccentChip[V ui.StringValue](label V) {
	ui.Row().Style(styleNodeDrawerInlineAccentChip).Children(func() {
		ui.Text(label).Style(s.FontSize(10), s.FontWeight(s.Medium), s.TextColor(pal.accentText), s.NoWrap(true))
	})
}

func nodeCoreJSONMeta(cat locales.Messages, svc config.Service) (title, copyKey string) {
	if svc.EffectiveEngine() == config.EngineSidecar && svc.EffectiveProtocol() == config.ProtoNaive {
		return cat.PreviewNaiveJSON(), "drawer-preview-copy-json"
	}
	if svc.EffectiveEngine() == config.EngineSidecar {
		return cat.PreviewXrayJSON(), "drawer-preview-copy-xray-json"
	}
	return cat.PreviewSingBoxJSON(), "drawer-preview-copy-sb-json"
}

func buildNodeCoreConfigJSON(cat locales.Messages, svc config.Service) (rawJSON, copiedToast string) {
	if svc.EffectiveEngine() == config.EngineSidecar && svc.EffectiveProtocol() == config.ProtoNaive {
		b, _ := svc.ToConfigJSON()
		return string(b), cat.CopiedConfigJSON()
	}
	if svc.EffectiveEngine() == config.EngineSidecar {
		port := 1080
		if ep, err := config.ParseListenURI(svc.PrimaryListen()); err == nil && ep.Port > 0 {
			port = ep.Port
		}
		b, _ := runner.GenerateXrayConfig(svc, port)
		return string(b), cat.CopiedXrayJSON()
	}
	obMap := boxengine.BuildNativeOutbound(svc)
	b, _ := json.MarshalIndent(obMap, "", "  ")
	return string(b), cat.CopiedSingBoxJSON()
}

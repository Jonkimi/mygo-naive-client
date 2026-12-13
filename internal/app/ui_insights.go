package app

import (
	"fmt"
	"net"
	"slices"
	"strconv"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"naive-client/internal/blocker"
	"naive-client/internal/routing"
	"naive-client/internal/telemetry"
	"naive-client/locales"
)

type insightsActiveConnsState struct {
	snaps         []telemetry.ActiveConnSnapshot
	now           time.Time
	dlBps         float64
	ulBps         float64
	closableCount int
}

func (a *app) renderInsightsPage() {
	activeConnsMemo := ui.NewMemoFunc(func() insightsActiveConnsState {
		sub := a.sig.insightsSubTab.Get()
		_ = a.sig.insightsConnsPaused.Get()
		_ = a.sig.insightsRev.Get()
		_ = a.sig.telemetryRev.Get()
		if sub != 2 {
			return insightsActiveConnsState{}
		}
		snaps, now := a.currentActiveConnsSnapshot()
		var dlBps, ulBps float64
		closable := 0
		for _, snap := range snaps {
			dlBps += snap.DownloadBps
			ulBps += snap.UploadBps
			if snap.CanClose {
				closable++
			}
		}
		return insightsActiveConnsState{
			snaps:         snaps,
			now:           now,
			dlBps:         dlBps,
			ulBps:         ulBps,
			closableCount: closable,
		}
	}, nil)

	ui.Column().Key("insights-page").Style(s.Grow(1), s.Size(s.Fill, s.Fill), s.MinHeight(0)).Children(func() {
		// Header row: Title + Sub-Tab Segmented Switch + quiet contextual status | Sub-tab actions
		dsPageHeader("insights-header", true, func() {
			ui.Row().Style(s.Align(s.Center), s.Gap(10), s.Wrap(true), s.MinWidth(0), s.Shrink(1)).Children(func() {
				dsPageTitle(func() string { return a.catalogTracked().NavInsights() })

				subTabOpts := []segmentedOption{
					{LabelFn: func() string { return a.catalogTracked().InsightsTabSecurity() }, A11yLabel: "insights-tab-security"},
					{LabelFn: func() string { return a.catalogTracked().InsightsTabTraffic() }, A11yLabel: "insights-tab-traffic"},
					{LabelFn: func() string { return a.catalogTracked().InsightsTabConnections() }, A11yLabel: "insights-tab-connections"},
				}
				segmentedOptions(a.sig.insightsSubTab, subTabOpts, func() {
					sub := a.sig.insightsSubTab.Peek()
					a.setInsightsSubTab(sub)
					if sub == 2 && a.insightsConnsScroll != nil {
						a.insightsConnsScroll.ScrollTo(0, 0)
					}
				}).Key("insights-subtab-ctrl")

				ui.DynamicOn(a.sig.insightsSubTab.Get, func(sub int) {
					switch sub {
					case 0:
						ui.Row().Style(s.Align(s.Center), s.Gap(dsSpaceSM), s.MinWidth(0), s.Shrink(1)).Children(func() {
							ui.Show(a.sig.blockerEnabled.Get, func() {
								statusDot(pal.green)
							})
							ui.Show(func() bool { return !a.sig.blockerEnabled.Get() }, func() {
								hollowStatusDot(pal.textDim.Alpha(0.5))
							})
							ui.Text(func() string {
								cat := a.catalogTracked()
								if a.sig.blockerEnabled.Get() {
									return cat.InsightsProtectionActive()
								}
								return cat.InsightsProtectionPaused()
							}).Style(s.FontSize(dsFontBody), s.TextColor(pal.textMuted), s.NoWrap(true))
							ui.Text("·").Style(s.FontSize(dsFontBody), s.TextColor(pal.textDim), s.NoWrap(true))
							ui.Text(func() string {
								_ = a.sig.insightsRev.Get()
								activeRules := 0
								if a.blocker != nil {
									activeRules = a.blocker.RuleCount()
								}
								return a.catalogTracked().InsightsRulesCountShort(activeRules)
							}).Style(s.FontSize(dsFontBody), s.FontFeatures("tnum"), s.TextColor(pal.textMuted), s.SingleLine(true), s.Ellipsis("…"))
						})
					case 1:
						ui.Text(func() string {
							_ = a.sig.insightsTrafficRange.Get()
							_ = a.sig.telemetryRev.Get()
							_ = a.sig.insightsRev.Get()
							rangeDays, rangeLabel := a.insightsTrafficRangeSpec()
							var totalBytes uint64
							if a.traffic != nil {
								sum := a.traffic.AppHistory(rangeDays)
								totalBytes = sum.TotalDownload + sum.TotalUpload
							}
							return a.catalogTracked().InsightsTrafficHeaderSummary(rangeLabel, formatBytesCompact(totalBytes))
						}).Style(s.FontSize(dsFontBody), s.FontFeatures("tnum"), s.TextColor(pal.textMuted), s.NoWrap(true))
					case 2:
						ui.Row().Style(s.Align(s.Center), s.Gap(dsSpaceSM), s.MinWidth(0), s.Shrink(1)).Children(func() {
							ui.Show(a.sig.insightsConnsPaused.Get, func() {
								statusDot(pal.amber)
								ui.Text(func() string {
									return a.catalogTracked().InsightsConnsHeaderPaused(len(activeConnsMemo.Get().snaps))
								}).Style(s.FontSize(dsFontBody), s.FontFeatures("tnum"), s.TextColor(pal.amberText), s.NoWrap(true))
							})
							ui.Show(func() bool { return !a.sig.insightsConnsPaused.Get() }, func() {
								ui.Show(func() bool { return len(activeConnsMemo.Get().snaps) > 0 }, func() {
									statusDot(pal.green)
								})
								ui.Show(func() bool { return len(activeConnsMemo.Get().snaps) == 0 }, func() {
									hollowStatusDot(pal.textDim.Alpha(0.5))
								})
								ui.Text(func() string {
									st := activeConnsMemo.Get()
									return a.catalogTracked().InsightsConnsHeaderSummary(len(st.snaps), formatRateCompact(st.dlBps), formatRateCompact(st.ulBps))
								}).Style(s.FontSize(dsFontBody), s.FontFeatures("tnum"), s.TextColor(pal.textMuted), s.SingleLine(true), s.Ellipsis("…"))
							})
						})
					}
				})
			})
		}, func() {
			ui.DynamicOn(a.sig.insightsSubTab.Get, func(sub int) {
				switch sub {
				case 0:
					// Security & Blocking Action Controls
					ui.Row().Style(s.Align(s.Center), s.Gap(10), s.NoShrink(true)).Children(func() {
						ui.Row().Style(s.Align(s.Center), s.Gap(dsSpaceSM)).Children(func() {
							ui.Text(func() string { return a.catalogTracked().InsightsProtectionShort() }).
								Style(s.FontSize(dsFontBody), s.TextColor(pal.textMuted), s.NoWrap(true))
							ui.Switch(a.sig.blockerEnabled, "").
								Key("btn-toggle-blocker").
								Label("btn-toggle-blocker").
								Tooltip(func() string { return a.catalogTracked().InsightsToggleProtectionTooltip() }).
								OnChange(func() {
									a.toggleBlockerEnabled()
								})
						})

						ui.Box().Style(s.Size(1, 16), s.Background(pal.borderSubtle), s.NoShrink(true))

						ui.Row().Style(s.Align(s.Center), s.Gap(dsSpaceSM)).Children(func() {
							ui.Text(func() string { return a.catalogTracked().InsightsBuiltinAdsShort() }).
								Style(s.FontSize(dsFontBody), s.TextColor(pal.textMuted), s.NoWrap(true))
							ui.Switch(a.sig.blockerBlockAds, "").
								Key("btn-toggle-ads").
								Label("btn-toggle-ads").
								Tooltip(func() string { return a.catalogTracked().InsightsToggleAdsTooltip() }).
								OnChange(func() {
									a.toggleBlockerBlockAds()
								})
						})

						actionChip(iconList, func() string { return a.catalogTracked().InsightsRulesAndSubscriptions() }, false).
							Key("btn-manage-rules").
							Label("btn-manage-rules").
							Tooltip(func() string { return a.catalogTracked().InsightsManageRulesTooltip() }).
							OnClick(func() {
								a.setInsightsShowManageRules(!a.sig.insightsShowManageRules.Peek())
							})
					})
				case 1:
					// Traffic Statistics Range Selector
					rangeOpts := []segmentedOption{
						{LabelFn: func() string { return a.catalogTracked().DashboardAppsRangeToday() }, A11yLabel: "insights-traffic-range-today"},
						{LabelFn: func() string { return a.catalogTracked().DashboardAppsRange7d() }, A11yLabel: "insights-traffic-range-7d"},
						{LabelFn: func() string { return a.catalogTracked().DashboardAppsRange30d() }, A11yLabel: "insights-traffic-range-30d"},
					}
					ui.Row().Style(s.Align(s.Center), s.NoShrink(true)).Children(func() {
						segmentedOptions(a.sig.insightsTrafficRange, rangeOpts, func() {
							a.insightsTrafficRange = a.sig.insightsTrafficRange.Peek()
						}).Key("insights-traffic-range-ctrl")
					})
				case 2:
					// Active Connections Actions: Pause/Resume + Close All
					ui.Row().Style(s.Align(s.Center), s.Gap(dsSpaceSM), s.NoShrink(true)).Children(func() {
						quietToolbarButtonReactive(
							func() *ui.SVG {
								if a.sig.insightsConnsPaused.Get() {
									return iconPlay
								}
								return iconStop
							},
							func() string {
								cat := a.catalogTracked()
								if a.sig.insightsConnsPaused.Get() {
									return cat.LogsActionResume()
								}
								return cat.LogsActionPause()
							},
							nil,
						).Key("btn-conns-pause").Label("btn-conns-pause").OnClick(func() {
							a.toggleInsightsConnsPause()
						})

						closeDisabled := func() bool { return activeConnsMemo.Get().closableCount == 0 }
						quietToolbarButtonReactive(
							iconClose,
							func() string { return a.catalogTracked().InsightsConnsCloseAll() },
							closeDisabled,
						).Key("btn-conns-close-all").
							Label("btn-conns-close-all").
							Tooltip(func() string { return a.catalogTracked().InsightsConnsCloseAllTooltip() }).
							Disabled(closeDisabled).
							DimDisabled(false).
							OnClick(func() {
								if activeConnsMemo.Peek().closableCount == 0 {
									return
								}
								a.closeAllActiveConnections()
							})
					})
				}
			})
		})

		ui.DynamicOn(a.sig.insightsSubTab.Get, func(sub int) {
			switch sub {
			case 0:
				// Scrollable Security & Blocking content
				ui.ScrollView().Key("insights-scroll").Style(s.Grow(1), s.Size(s.Fill, s.Fill), s.MinHeight(0)).Children(func() {
					ui.Column().Style(s.Padding(16, 18, 22, 18), s.Gap(14)).Children(func() {
						a.renderInsightsKPICards()
						a.renderInsightsTrendChart()
						a.renderInsightsTopDomains()
						a.renderInsightsFailures()
						a.renderInsightsQueryLogs()
					})
				})
			case 1:
				a.renderInsightsTrafficView()
			case 2:
				a.renderInsightsConnectionsView(activeConnsMemo)
			}
		})
	})
}

func (a *app) renderInsightsKPICards() {
	type kpiSnap struct {
		totalQueries int64
		totalBlocked int64
		blockRate    float64
		activeRules  int
	}
	kpiMemo := ui.NewMemo(func() kpiSnap {
		_ = a.sig.insightsRev.Get()
		_ = a.sig.telemetryRev.Get()
		var q, b int64
		rules := 0
		if a.blocker != nil {
			q, b = a.blocker.Logger().GetStatsSummary()
			rules = a.blocker.RuleCount()
		}
		rate := 0.0
		if q > 0 {
			rate = float64(b) / float64(q) * 100.0
		}
		return kpiSnap{totalQueries: q, totalBlocked: b, blockRate: rate, activeRules: rules}
	})

	ui.Row().Key("insights-kpi-row").Style(s.Gap(10)).Children(func() {
		a.renderKPICardReactive(
			func() string { return a.catalogTracked().InsightsKpi24hQueries() },
			func() string { return fmt.Sprintf("%d", kpiMemo.Get().totalQueries) },
			nil,
		)
		a.renderKPICardReactive(
			func() string { return a.catalogTracked().InsightsKpiBlocked() },
			func() string { return fmt.Sprintf("%d", kpiMemo.Get().totalBlocked) },
			&pal.red,
		)
		a.renderKPICardReactive(
			func() string { return a.catalogTracked().InsightsKpiBlockRate() },
			func() string { return fmt.Sprintf("%.1f%%", kpiMemo.Get().blockRate) },
			&pal.amber,
		)
		a.renderKPICardReactive(
			func() string { return a.catalogTracked().InsightsKpiActiveRules() },
			func() string { return fmt.Sprintf("%d", kpiMemo.Get().activeRules) },
			&pal.accent,
		)
	})
}

func (a *app) renderKPICardReactive(titleFn, valueFn func() string, dotCol *s.Color) {
	ui.Column().Style(
		s.Grow(1), s.MinWidth(0),
		s.Padding(12, 14, 12, 14), s.Radius(10), s.Gap(4),
		s.Background(pal.card), s.BorderWidth(1), s.BorderColor(pal.borderSubtle),
	).Children(func() {
		ui.Row().Style(s.Align(s.Center), s.Gap(6)).Children(func() {
			if dotCol != nil {
				statusDot(*dotCol)
			}
			ui.Text(titleFn).Style(s.FontSize(11), s.TextColor(pal.textDim), s.SingleLine(true), s.Ellipsis("…"))
		})
		ui.Text(valueFn).Style(s.FontSize(19), s.FontWeight(s.Bold), s.FontFeatures("tnum"), s.TextColor(pal.text), s.SingleLine(true), s.Ellipsis("…"))
	})
}

func (a *app) renderInsightsTrendChart() {
	if a.blocker == nil {
		return
	}

	type trendSnap struct {
		buckets  [24]blocker.HourlyBucket
		maxVal   int64
		total24h int64
	}
	trendMemo := ui.NewMemoFunc(func() trendSnap {
		_ = a.sig.insightsRev.Get()
		_ = a.sig.telemetryRev.Get()
		buckets := a.blocker.Logger().Get24HourlyBuckets(time.Now())
		var maxVal int64 = 1
		var total24h int64
		for _, b := range buckets {
			if b.Total > maxVal {
				maxVal = b.Total
			}
			total24h += b.Total
		}
		return trendSnap{buckets: buckets, maxVal: maxVal, total24h: total24h}
	}, nil)

	const chartHeight float32 = 64
	const maxBarHeight float32 = 56

	barHeights := func(idx int) (totalH, allowedH, blockedH float32, empty bool) {
		st := trendMemo.Get()
		if idx >= len(st.buckets) {
			return 0, 0, 0, true
		}
		b := st.buckets[idx]
		if b.Total == 0 {
			return 0, 0, 0, true
		}
		totalH = float32(b.Total) / float32(st.maxVal) * maxBarHeight
		if totalH < 3 {
			totalH = 3
		}
		blockedH = float32(b.Blocked) / float32(st.maxVal) * maxBarHeight
		if b.Blocked > 0 && blockedH < 2 {
			blockedH = 2
		}
		if blockedH > totalH {
			blockedH = totalH
		}
		allowedH = totalH - blockedH
		if b.Total > b.Blocked && allowedH < 2 {
			allowedH = 2
			totalH = allowedH + blockedH
		}
		return totalH, allowedH, blockedH, false
	}

	ui.Column().Key("insights-chart-card").Style(
		s.Padding(12, 14, 12, 14), s.Radius(10),
		s.Background(pal.card), s.BorderWidth(1), s.BorderColor(pal.borderSubtle), s.Gap(8),
	).Children(func() {
		ui.Row().Style(s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
			ui.Row().Style(s.Align(s.Center), s.Gap(8)).Children(func() {
				ui.Text(func() string { return a.catalogTracked().InsightsTrendTitle() }).
					Style(s.FontSize(12), s.FontWeight(s.Semibold), s.TextColor(pal.text))
				ui.Show(func() bool { return trendMemo.Get().total24h > 0 }, func() {
					ui.Text(func() string {
						maxVal := trendMemo.Get().maxVal
						if locales.ResolveLocale(a.sig.language.Get()) == locales.LangEn {
							return fmt.Sprintf("Peak: %d/h", maxVal)
						}
						return fmt.Sprintf("峰值: %d/时", maxVal)
					}).Style(s.FontSize(11), s.FontFeatures("tnum"), s.TextColor(pal.textMuted))
				})
			})
			ui.Row().Style(s.Gap(12), s.Align(s.Center)).Children(func() {
				ui.Row().Style(s.Gap(4), s.Align(s.Center)).Children(func() {
					ui.Box().Style(s.Size(8, 8), s.Radius(2), s.Background(pal.accent))
					ui.Text(func() string { return a.catalogTracked().InsightsTrendTotal() }).Style(s.FontSize(10), s.TextColor(pal.textDim))
				})
				ui.Row().Style(s.Gap(4), s.Align(s.Center)).Children(func() {
					ui.Box().Style(s.Size(8, 8), s.Radius(2), s.Background(pal.red))
					ui.Text(func() string { return a.catalogTracked().InsightsTrendBlocked() }).Style(s.FontSize(10), s.TextColor(pal.textDim))
				})
			})
		})

		// Fixed 24 bar columns updated fine-grained via reactive height & tooltip bindings
		ui.Row().Key("trend-bars-container").Style(
			s.Height(chartHeight), s.Align(s.End), s.Gap(2), s.Padding(4, 0, 0, 0),
		).Children(func() {
			for i := 0; i < 24; i++ {
				idx := i
				ui.Column().
					Key(fmt.Sprintf("bar-%d", idx)).
					Tooltip(func() string {
						st := trendMemo.Get()
						if idx >= len(st.buckets) {
							return ""
						}
						b := st.buckets[idx]
						return a.catalogTracked().InsightsTrendTooltip(b.Hour.Format("15:04"), int(b.Total), int(b.Blocked))
					}).
					Style(
						s.Grow(1), s.Height(chartHeight), s.Align(s.Center), s.Justify(s.End),
						s.Radius(3), s.Padding(2, 1, 2, 1), s.Overflow(s.Clip),
						s.Hover(s.Background(pal.elevated)),
					).
					Children(func() {
						ui.Show(func() bool {
							_, _, _, empty := barHeights(idx)
							return empty
						}, func() {
							ui.Box().Style(s.Width(s.Fill), s.Height(2), s.Radius(1), s.Background(pal.borderSubtle))
						})
						ui.Show(func() bool {
							_, _, _, empty := barHeights(idx)
							return !empty
						}, func() {
							ui.Column().Style(
								s.Width(s.Fill),
								s.Height(func() s.Length {
									totalH, _, _, _ := barHeights(idx)
									return s.Px(totalH)
								}),
								s.Radius(2), s.Overflow(s.Clip),
							).Children(func() {
								ui.Box().Style(
									s.Width(s.Fill),
									s.Height(func() s.Length {
										_, allowedH, _, _ := barHeights(idx)
										return s.Px(allowedH)
									}),
									s.Background(pal.accent),
								)
								ui.Box().Style(
									s.Width(s.Fill),
									s.Height(func() s.Length {
										_, _, blockedH, _ := barHeights(idx)
										return s.Px(blockedH)
									}),
									s.Background(pal.red),
								)
							})
						})
					})
			}
		})

		// X-Axis Time Labels
		bucketLabel := func(idx int) func() string {
			return func() string {
				st := trendMemo.Get()
				if idx < len(st.buckets) {
					return st.buckets[idx].Hour.Format("15:04")
				}
				return ""
			}
		}
		ui.Row().Key("trend-x-axis").Style(s.Justify(s.SpaceBetween), s.Padding(2, 2, 0, 2)).Children(func() {
			ui.Text(bucketLabel(0)).Style(s.FontSize(10), s.TextColor(pal.textDim))
			ui.Text(bucketLabel(6)).Style(s.FontSize(10), s.TextColor(pal.textDim))
			ui.Text(bucketLabel(12)).Style(s.FontSize(10), s.TextColor(pal.textDim))
			ui.Text(bucketLabel(18)).Style(s.FontSize(10), s.TextColor(pal.textDim))
			ui.Text(func() string {
				if locales.ResolveLocale(a.sig.language.Get()) == locales.LangEn {
					return "Now"
				}
				return "现在"
			}).Style(s.FontSize(10), s.TextColor(pal.textDim))
		})
	})
}

func (a *app) renderInsightsTopDomains() {
	if a.blocker == nil {
		return
	}

	topBlockedMemo := ui.NewMemoFunc(func() []blocker.TopDomainItem {
		_ = a.sig.insightsRev.Get()
		_ = a.sig.telemetryRev.Get()
		return a.blocker.Logger().GetTopBlocked(10)
	}, nil)

	topAllowedMemo := ui.NewMemoFunc(func() []blocker.TopDomainItem {
		_ = a.sig.insightsRev.Get()
		_ = a.sig.telemetryRev.Get()
		return a.blocker.Logger().GetTopAllowed(10)
	}, nil)

	blockedCountMap := ui.NewMemoFunc(func() map[string]int64 {
		items := topBlockedMemo.Get()
		m := make(map[string]int64, len(items))
		for _, it := range items {
			m[it.Domain] = it.Count
		}
		return m
	}, nil)

	allowedCountMap := ui.NewMemoFunc(func() map[string]int64 {
		items := topAllowedMemo.Get()
		m := make(map[string]int64, len(items))
		for _, it := range items {
			m[it.Domain] = it.Count
		}
		return m
	}, nil)

	ui.Row().Key("insights-top-row").Style(s.Align(s.Stretch), s.Gap(10)).Children(func() {
		// Top Blocked Panel
		ui.Column().Key("top-blocked-panel").Label("panel-top-blocked").Style(
			s.Grow(1), s.Padding(12, 14, 12, 14), s.Radius(10),
			s.Background(pal.card), s.BorderWidth(1), s.BorderColor(pal.borderSubtle), s.Gap(6),
		).Children(func() {
			ui.Row().Style(s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
				ui.Text(func() string { return a.catalogTracked().InsightsTopBlockedTitle() }).
					Style(s.FontSize(12), s.FontWeight(s.Semibold), s.TextColor(pal.text))
				ui.Text(func() string { return fmt.Sprintf("%d", len(topBlockedMemo.Get())) }).
					Style(s.FontSize(11), s.FontFeatures("tnum"), s.TextColor(pal.textDim))
			})

			ui.Show(func() bool { return len(topBlockedMemo.Get()) == 0 }, func() {
				ui.Column().Style(s.Grow(1), s.Align(s.Center), s.Justify(s.Center), s.PaddingY(16)).Children(func() {
					ui.Text(func() string { return a.catalogTracked().InsightsTopBlockedEmpty() }).
						Style(s.FontSize(11), s.TextColor(pal.textDim))
				})
			})

			ui.Show(func() bool { return len(topBlockedMemo.Get()) > 0 }, func() {
				ui.For(topBlockedMemo, func(item blocker.TopDomainItem) string { return item.Domain }, func(item blocker.TopDomainItem) {
					dom := item.Domain
					ui.Row().Key("top-block-"+dom).Style(
						s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(8), s.PaddingY(3),
					).Children(func() {
						ui.Text(dom).Tooltip(dom).Style(
							s.Font("monospace"), s.FontSize(11), s.TextColor(pal.text),
							s.Grow(1), s.SingleLine(true), s.Ellipsis("…"),
						)
						ui.Row().Style(s.Align(s.Center), s.Gap(8), s.NoShrink(true)).Children(func() {
							ui.Text(func() string { return fmt.Sprintf("%d", blockedCountMap.Get()[dom]) }).
								Style(s.FontSize(11), s.FontWeight(s.Semibold), s.FontFeatures("tnum"), s.TextColor(pal.redText))
							ui.ButtonBase().
								Key("btn-quick-whitelist-"+dom).
								Label("btn-quick-whitelist-"+dom).
								Tooltip(func() string { return a.catalogTracked().InsightsActionWhitelistTooltip() }).
								Style(
									s.Padding(2, 6, 2, 6), s.Radius(4),
									s.Background(s.Transparent), s.Hover(s.Background(pal.elevated)),
								).
								OnClick(func() { a.addBlockerAllowlist(dom) }).
								Children(func() {
									ui.Text(func() string { return a.catalogTracked().InsightsActionWhitelist() }).
										Style(s.FontSize(11), s.FontWeight(s.Medium), s.TextColor(pal.accentText))
								})
						})
					})
				})
				ui.Box().Style(s.Grow(1))
			})
		})

		// Top Allowed Panel
		ui.Column().Key("top-allowed-panel").Label("panel-top-allowed").Style(
			s.Grow(1), s.Padding(12, 14, 12, 14), s.Radius(10),
			s.Background(pal.card), s.BorderWidth(1), s.BorderColor(pal.borderSubtle), s.Gap(6),
		).Children(func() {
			ui.Row().Style(s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
				ui.Text(func() string { return a.catalogTracked().InsightsTopAllowedTitle() }).
					Style(s.FontSize(12), s.FontWeight(s.Semibold), s.TextColor(pal.text))
				ui.Text(func() string { return fmt.Sprintf("%d", len(topAllowedMemo.Get())) }).
					Style(s.FontSize(11), s.FontFeatures("tnum"), s.TextColor(pal.textDim))
			})

			ui.Show(func() bool { return len(topAllowedMemo.Get()) == 0 }, func() {
				ui.Column().Style(s.Grow(1), s.Align(s.Center), s.Justify(s.Center), s.PaddingY(16)).Children(func() {
					ui.Text(func() string { return a.catalogTracked().InsightsTopAllowedEmpty() }).
						Style(s.FontSize(11), s.TextColor(pal.textDim))
				})
			})

			ui.Show(func() bool { return len(topAllowedMemo.Get()) > 0 }, func() {
				ui.For(topAllowedMemo, func(item blocker.TopDomainItem) string { return item.Domain }, func(item blocker.TopDomainItem) {
					dom := item.Domain
					ui.Row().Key("top-allow-"+dom).Style(
						s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(8), s.PaddingY(3),
					).Children(func() {
						ui.Text(dom).Tooltip(dom).Style(
							s.Font("monospace"), s.FontSize(11), s.TextColor(pal.text),
							s.Grow(1), s.SingleLine(true), s.Ellipsis("…"),
						)
						ui.Row().Style(s.Align(s.Center), s.Gap(8), s.NoShrink(true)).Children(func() {
							ui.Text(func() string { return fmt.Sprintf("%d", allowedCountMap.Get()[dom]) }).
								Style(s.FontSize(11), s.FontWeight(s.Semibold), s.FontFeatures("tnum"), s.TextColor(pal.greenText))
							ui.ButtonBase().
								Key("btn-quick-denylist-"+dom).
								Label("btn-quick-denylist-"+dom).
								Tooltip(func() string { return a.catalogTracked().InsightsActionDenylistTooltip() }).
								Style(
									s.Padding(2, 6, 2, 6), s.Radius(4),
									s.Background(s.Transparent), s.Hover(s.Background(pal.redBg)),
								).
								OnClick(func() { a.addBlockerDenylist(dom) }).
								Children(func() {
									ui.Text(func() string { return a.catalogTracked().InsightsActionDenylist() }).
										Style(s.FontSize(11), s.FontWeight(s.Medium), s.TextColor(pal.redText))
								})
						})
					})
				})
				ui.Box().Style(s.Grow(1))
			})
		})
	})
}

func (a *app) renderInsightsQueryLogs() {
	if a.blocker == nil {
		return
	}

	ui.Watch(a.sig.insightsSearch.Get, func(q, _ string) {
		a.insightsSearch = q
	})

	filterKeys := []string{"", "blocked", "allowed"}
	filterToIdx := func(f string) int {
		for i, k := range filterKeys {
			if k == f {
				return i
			}
		}
		return 0
	}
	filterIdxSig := ui.NewSignal(filterToIdx(a.sig.insightsFilter.Peek()))
	ui.Watch(a.sig.insightsFilter.Get, func(f, _ string) {
		idx := filterToIdx(f)
		if filterIdxSig.Peek() != idx {
			filterIdxSig.Set(idx)
		}
	})

	type queryLogsSnap struct {
		filtered   []blocker.FoldedEntry
		totalCount int
		byID       map[int64]blocker.FoldedEntry
	}
	logsMemo := ui.NewMemoFunc(func() queryLogsSnap {
		_ = a.sig.insightsRev.Get()
		_ = a.sig.telemetryRev.Get()
		filt := a.sig.insightsFilter.Get()
		search := a.sig.insightsSearch.Get()
		entries, total := a.blocker.Logger().GetFoldedEntries(filt, search, 30)
		byID := make(map[int64]blocker.FoldedEntry, len(entries))
		for _, e := range entries {
			byID[e.ID] = e
		}
		return queryLogsSnap{filtered: entries, totalCount: total, byID: byID}
	}, nil)

	entryIDsMemo := ui.NewMemoFunc(func() []int64 {
		filtered := logsMemo.Get().filtered
		ids := make([]int64, len(filtered))
		for i, e := range filtered {
			ids[i] = e.ID
		}
		return ids
	}, slices.Equal)

	ui.Column().Key("insights-query-log-card").Style(
		s.Padding(12, 14, 12, 14), s.Radius(10),
		s.Background(pal.card), s.BorderWidth(1), s.BorderColor(pal.borderSubtle), s.Gap(8),
	).Children(func() {
		ui.Row().Style(s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(8)).Children(func() {
			ui.Row().Style(s.Align(s.Center), s.Gap(8), s.MinWidth(0), s.Shrink(1)).Children(func() {
				ui.Text(func() string { return a.catalogTracked().InsightsQueryLogTitle() }).
					Style(s.FontSize(12), s.FontWeight(s.Semibold), s.TextColor(pal.text), s.NoWrap(true))
				ui.Text(func() string { return a.catalogTracked().InsightsLogCount(logsMemo.Get().totalCount) }).
					Style(s.FontSize(11), s.FontFeatures("tnum"), s.TextColor(pal.textDim), s.NoWrap(true))
			})

			ui.Row().Style(s.Align(s.Center), s.Gap(8), s.NoShrink(true)).Children(func() {
				ui.SearchField(a.sig.insightsSearch).
					Placeholder(func() string { return a.catalogTracked().InsightsSearchPlaceholder() }).
					Key("input-search-query-logs").
					Label(func() string { return a.catalogTracked().InsightsSearchPlaceholder() }).
					Style(s.Width(176), s.Height(28), s.Radius(6), s.FontSize(11), s.Background(pal.surface))

				filterOpts := []segmentedOption{
					{LabelFn: func() string { return a.catalogTracked().InsightsFilterAll() }, A11yLabel: "btn-filter-all", ActiveColor: pal.text},
					{LabelFn: func() string { return a.catalogTracked().InsightsFilterBlocked() }, A11yLabel: "btn-filter-blocked", ActiveColor: pal.redText},
					{LabelFn: func() string { return a.catalogTracked().InsightsFilterAllowed() }, A11yLabel: "btn-filter-allowed", ActiveColor: pal.greenText},
				}
				compactSegmentedOptions(filterIdxSig, filterOpts, func() {
					idx := filterIdxSig.Peek()
					if idx >= 0 && idx < len(filterKeys) {
						a.insightsFilter = filterKeys[idx]
						a.sig.insightsFilter.Set(filterKeys[idx])
					}
				}).Key("insights-log-filter-ctrl")
			})
		})

		// Table header
		ui.Row().Style(s.Padding(4, 6, 4, 6), s.Background(pal.surface), s.Radius(6), s.Align(s.Center), s.Gap(8)).Children(func() {
			ui.Text(func() string { return a.catalogTracked().InsightsColTime() }).Style(s.FontSize(10), s.FontWeight(s.Semibold), s.TextColor(pal.textDim), s.Width(55))
			ui.Text(func() string { return a.catalogTracked().InsightsColSource() }).Style(s.FontSize(10), s.FontWeight(s.Semibold), s.TextColor(pal.textDim), s.Width(84))
			ui.Text(func() string { return a.catalogTracked().InsightsColVerdict() }).Style(s.FontSize(10), s.FontWeight(s.Semibold), s.TextColor(pal.textDim), s.Width(84))
			ui.Text(func() string { return a.catalogTracked().InsightsColDuration() }).Style(s.FontSize(10), s.FontWeight(s.Semibold), s.TextColor(pal.textDim), s.Width(55))
			ui.Text(func() string { return a.catalogTracked().InsightsColDomain() }).Style(s.FontSize(10), s.FontWeight(s.Semibold), s.TextColor(pal.textDim), s.Width(175))
			ui.Text(func() string { return a.catalogTracked().InsightsColRule() }).Style(s.FontSize(10), s.FontWeight(s.Semibold), s.TextColor(pal.textDim), s.Grow(1), s.Shrink(1), s.MinWidth(0))
			ui.Text(func() string { return a.catalogTracked().InsightsColAction() }).Style(s.FontSize(10), s.FontWeight(s.Semibold), s.TextColor(pal.textDim), s.Width(50), s.TextAlign(s.End))
		})

		ui.Show(func() bool { return len(entryIDsMemo.Get()) == 0 }, func() {
			ui.Text(func() string { return a.catalogTracked().InsightsQueryLogEmpty() }).
				Style(s.FontSize(11), s.TextColor(pal.textDim), s.Padding(10, 6, 10, 6))
		})

		ui.Show(func() bool { return len(entryIDsMemo.Get()) > 0 }, func() {
			ui.For(entryIDsMemo, func(id int64) int64 { return id }, func(entryID int64) {
				initial := logsMemo.Peek().byID[entryID]
				idStr := strconv.FormatInt(entryID, 10)
				dom := initial.Domain

				rowMemo := ui.NewMemoFunc(func() blocker.FoldedEntry {
					if cur, ok := logsMemo.Get().byID[entryID]; ok {
						return cur
					}
					return initial
				}, nil)

				e := initial.QueryLogEntry
				verdictDot := pal.green
				verdictFg := pal.greenText
				if e.Verdict == blocker.VerdictBlocked {
					verdictDot = pal.red
					verdictFg = pal.redText
				} else if e.Verdict == blocker.VerdictWhitelisted {
					verdictDot = pal.accent
					verdictFg = pal.accentText
				}

				ui.Row().Key("log-row-"+idStr).Style(
					s.Align(s.Center), s.Padding(5, 6, 5, 6),
					s.BorderWidth(0, 0, 1, 0), s.BorderColor(pal.borderSubtle.Alpha(0.5)),
					s.Gap(8),
				).Children(func() {
					// Col 1: Time
					ui.Text(func() string { return rowMemo.Get().Timestamp.Format("15:04:05") }).
						Style(s.FontSize(10), s.FontFeatures("tnum"), s.TextColor(pal.textDim), s.Width(55))

					// Col 2: Source / Application (process may be attached asynchronously after initial record)
					ui.Row().Tooltip(func() string { return rowMemo.Get().SourceTooltip() }).Style(s.Width(84), s.Align(s.Center)).Children(func() {
						ui.Text(func() string { return rowMemo.Get().SourceDisplay() }).Style(
							s.FontSize(10), s.FontWeight(s.Medium),
							s.TextColor(func() s.Color {
								cur := rowMemo.Get()
								if cur.Process != "" && cur.SourceDisplay() == cur.Process {
									return pal.text
								}
								return pal.textMuted
							}),
							s.SingleLine(true), s.Ellipsis("…"), s.Shrink(1), s.MinWidth(0),
						)
					})

					// Col 3: Verdict
					ui.Row().Style(s.Width(84), s.Align(s.Center), s.Gap(6)).Children(func() {
						statusDot(verdictDot)
						ui.Text(string(e.Verdict)).Style(s.FontSize(10), s.FontWeight(s.Semibold), s.TextColor(verdictFg), s.SingleLine(true), s.Ellipsis("…"))
					})

					// Col 4: Duration (annotated asynchronously after entry creation)
					ui.Text(func() string {
						cur := rowMemo.Get()
						if cur.Duration <= 0 && cur.Network == "udp" {
							return "UDP"
						}
						return formatQueryDuration(cur.Duration)
					}).Style(
						s.FontSize(10), s.FontWeight(s.Semibold), s.FontFeatures("tnum"),
						s.TextColor(func() s.Color { return queryDurationColor(rowMemo.Get().Duration) }),
						s.Width(55), s.NoWrap(true),
					)

					// Col 5: Domain + optional fold badge
					ui.Row().Tooltip(func() string {
						cur := rowMemo.Get()
						if cur.Count > 1 {
							return fmt.Sprintf("%s ×%d (%s – %s)", cur.Domain, cur.Count, cur.First.Format("15:04:05"), cur.Timestamp.Format("15:04:05"))
						}
						return cur.Domain
					}).Style(s.Width(175), s.Align(s.Center), s.Gap(4)).Children(func() {
						ui.Text(dom).Style(s.Font("monospace"), s.FontSize(11), s.TextColor(pal.text), s.SingleLine(true), s.Ellipsis("…"), s.Shrink(1), s.MinWidth(0))
						ui.Show(func() bool { return rowMemo.Get().Count > 1 }, func() {
							ui.Text(func() string { return fmt.Sprintf("×%d", rowMemo.Get().Count) }).
								Style(s.FontSize(10), s.FontWeight(s.Semibold), s.FontFeatures("tnum"), s.TextColor(pal.redText), s.NoShrink(true))
						})
					})

					// Col 6: Chain
					type chainParts struct {
						prefix     string
						target     string
						hasArrow   bool
						isWarp     bool
						errText    string
						fullChain  string
					}
					chainMemo := ui.NewMemo(func() chainParts {
						cur := rowMemo.Get()
						ct := cur.Chain
						if ct == "" {
							ct = cur.Rule
						}
						if ct == "" {
							ct = "-"
						}
						et := cur.Error
						if et == "" && !strings.Contains(ct, "WARP") {
							if idx := strings.LastIndex(ct, " ("); idx > 0 && strings.HasSuffix(ct, ")") {
								et = strings.TrimSuffix(ct[idx+2:], ")")
								ct = ct[:idx]
							}
						}
						fc := ct
						if et != "" {
							fc = ct + " (" + et + ")"
						}
						if idx := strings.LastIndex(ct, " -> "); idx >= 0 {
							tgt := ct[idx+4:]
							return chainParts{
								prefix:    ct[:idx+4],
								target:    tgt,
								hasArrow:  true,
								isWarp:    strings.Contains(tgt, "WARP") || strings.Contains(tgt, "Cloudflare"),
								errText:   et,
								fullChain: fc,
							}
						}
						return chainParts{
							prefix:    ct,
							isWarp:    strings.Contains(ct, "WARP") || strings.Contains(ct, "Cloudflare"),
							errText:   et,
							fullChain: fc,
						}
					})

					ui.Row().Tooltip(func() string { return chainMemo.Get().fullChain }).
						Style(s.Grow(1), s.Shrink(1), s.MinWidth(0), s.Align(s.Center), s.Gap(4)).
						Children(func() {
							ui.Text(func() string { return chainMemo.Get().prefix }).Style(
								s.FontSize(10), s.SingleLine(true), s.Ellipsis("…"), s.Shrink(1), s.MinWidth(0),
								s.Dynamic(func() s.Attr {
									cp := chainMemo.Get()
									if !cp.hasArrow && cp.isWarp {
										return s.Of(s.FontWeight(s.Semibold), s.TextColor(pal.amberText))
									}
									return s.Of(s.FontWeight(s.Regular), s.TextColor(pal.textDim))
								}),
							)
							ui.Show(func() bool { return chainMemo.Get().hasArrow }, func() {
								ui.Text(func() string { return chainMemo.Get().target }).Style(
									s.FontSize(10), s.SingleLine(true), s.Ellipsis("…"), s.NoShrink(true),
									s.Dynamic(func() s.Attr {
										if chainMemo.Get().isWarp {
											return s.Of(s.FontWeight(s.Semibold), s.TextColor(pal.amberText))
										}
										return s.Of(s.FontWeight(s.Regular), s.TextColor(pal.textDim))
									}),
								)
							})
							ui.Show(func() bool { return chainMemo.Get().errText != "" }, func() {
								ui.Text(func() string { return "(" + chainMemo.Get().errText + ")" }).
									Style(s.FontSize(10), s.TextColor(pal.redText), s.SingleLine(true), s.NoShrink(true))
							})
						})

					// Col 7: Quiet row action
					ui.Row().Style(s.Width(50), s.Align(s.Center), s.Justify(s.End)).Children(func() {
						if e.Verdict == blocker.VerdictBlocked {
							ui.ButtonBase().
								Key("btn-log-whitelist-"+idStr).
								Label("btn-log-whitelist-"+dom).
								Style(s.Padding(2, 6, 2, 6), s.Radius(4), s.Background(s.Transparent), s.Hover(s.Background(pal.elevated))).
								OnClick(func() { a.addBlockerAllowlist(dom) }).
								Children(func() {
									ui.Text(func() string { return a.catalogTracked().InsightsActionWhitelist() }).
										Style(s.FontSize(11), s.FontWeight(s.Medium), s.TextColor(pal.accentText))
								})
						} else {
							ui.ButtonBase().
								Key("btn-log-block-"+idStr).
								Label("btn-log-block-"+dom).
								Style(s.Padding(2, 6, 2, 6), s.Radius(4), s.Background(s.Transparent), s.Hover(s.Background(pal.redBg))).
								OnClick(func() { a.addBlockerDenylist(dom) }).
								Children(func() {
									ui.Text(func() string { return a.catalogTracked().InsightsActionDenylist() }).
										Style(s.FontSize(11), s.FontWeight(s.Medium), s.TextColor(pal.redText))
								})
						}
					})
				})
			})
		})
	})
}

func (a *app) renderInsightsManageRulesDrawer() {
	ui.Show(a.sig.insightsShowManageRules.Get, func() {
		ui.Overlay(func() {
			if a.insightsRulesScroll == nil {
				a.insightsRulesScroll = ui.NewScrollState()
			}

			allowMemo := ui.NewMemoFunc(func() []string {
				_ = a.sig.insightsRev.Get()
				return append([]string(nil), a.state.BlockerAllowlist...)
			}, nil)
			denyMemo := ui.NewMemoFunc(func() []string {
				_ = a.sig.insightsRev.Get()
				return append([]string(nil), a.state.BlockerDenylist...)
			}, nil)
			subsMemo := ui.NewMemoFunc(func() []string {
				_ = a.sig.insightsRev.Get()
				return append([]string(nil), a.state.BlockerSubscriptions...)
			}, nil)

			submitAllow := func() {
				d := strings.TrimSpace(a.sig.blockerAllowlistInput.Peek())
				if d == "" {
					d = strings.TrimSpace(a.blockerAllowlistInput)
				}
				if d != "" {
					a.addBlockerAllowlist(d)
					a.blockerAllowlistInput = ""
					a.sig.blockerAllowlistInput.Set("")
				}
			}
			submitDeny := func() {
				d := strings.TrimSpace(a.sig.blockerDenylistInput.Peek())
				if d == "" {
					d = strings.TrimSpace(a.blockerDenylistInput)
				}
				if d != "" {
					a.addBlockerDenylist(d)
					a.blockerDenylistInput = ""
					a.sig.blockerDenylistInput.Set("")
				}
			}
			submitSub := func() {
				raw := strings.TrimSpace(a.sig.blockerSubscriptionInput.Peek())
				if raw == "" {
					raw = strings.TrimSpace(a.blockerSubscriptionInput)
				}
				if raw != "" {
					a.addBlockerSubscription(raw)
					a.blockerSubscriptionInput = ""
					a.sig.blockerSubscriptionInput.Set("")
				}
			}

			dsDrawerShell(dsDrawerSpec{
				BackdropKey: "insights-rules-backdrop",
				PanelKey:    "insights-rules-panel",
				Modal:       true,
				OnDismiss:   func() { a.setInsightsShowManageRules(false) },
			}, func() {
				dsDrawerHeader(func() {
					ui.Column().Style(s.Grow(1), s.Shrink(1), s.MinWidth(0), s.Gap(2)).Children(func() {
						ui.Text(func() string { return a.catalogTracked().InsightsDrawerEyebrow() }).
							Style(s.FontSize(dsFontCaption), s.FontWeight(s.Semibold), s.TextColor(pal.textDim), s.NoWrap(true))
						ui.Text(func() string { return a.catalogTracked().InsightsModalTitle() }).
							Style(s.FontSize(dsFontDrawerTitle), s.FontWeight(s.Bold), s.TextColor(pal.text), s.SingleLine(true), s.Ellipsis("…"))
					})
				}, func() {
					quietRowIconButton(iconClose, "btn-close-rules", false, false).
						Key("btn-close-rules").
						Tooltip(func() string { return a.catalogTracked().InsightsModalClose() }).
						OnClick(func() { a.setInsightsShowManageRules(false) })
				})

				// Scrollable drawer body
				dsDrawerBody("insights-rules-scroll", a.insightsRulesScroll, func() {
					// 1. User Allowlist
					editorSectionCard(func() {
						ui.Row().Style(s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
							ui.Text(func() string { return a.catalogTracked().InsightsAllowlistTitle() }).
								Style(s.FontSize(12), s.FontWeight(s.Semibold), s.TextColor(pal.text))
							ui.Text(func() string { return fmt.Sprintf("%d", len(allowMemo.Get())) }).
								Style(s.FontSize(11), s.FontFeatures("tnum"), s.TextColor(pal.textDim))
						})
						ui.Text(func() string { return a.catalogTracked().InsightsAllowlistDesc() }).
							Style(s.FontSize(11), s.TextColor(pal.textMuted))

						ui.Row().Style(s.Align(s.Center), s.Gap(8)).Children(func() {
							allowInp := ui.TextInput(a.sig.blockerAllowlistInput).
								Placeholder(func() string { return a.catalogTracked().InsightsAllowlistPlaceholder() }).
								OnSubmit(submitAllow)
							allowInp.Key("input-add-allowlist").
								Style(s.FontSize(12), s.Grow(1)).
								OnChange(func() { a.blockerAllowlistInput = a.sig.blockerAllowlistInput.Peek() })

							primaryPillButton(nil, func() string { return a.catalogTracked().InsightsActionAdd() }, pal.accent, false).
								Key("btn-add-allowlist").
								Label("btn-add-allowlist").
								Style(s.Height(30)).
								OnClick(submitAllow)
						})

						ui.Show(func() bool { return len(allowMemo.Get()) > 0 }, func() {
							ui.Row().Style(s.Wrap(true), s.Gap(6)).Children(func() {
								ui.For(allowMemo, func(d string) string { return d }, func(d string) {
									ui.Row().Key("chip-allow-"+d).Style(
										s.Align(s.Center), s.Gap(4), s.Padding(3, 8, 3, 8), s.Radius(6), s.Background(pal.elevated),
									).Children(func() {
										ui.Text(d).Style(s.Font("monospace"), s.FontSize(11), s.TextColor(pal.text))
										ui.ButtonBase().
											Key("btn-del-allowlist-"+d).
											Label("btn-del-allowlist-"+d).
											Style(s.Radius(999), s.PaddingX(2), s.Background(s.Transparent)).
											OnClick(func() { a.removeBlockerAllowlist(d) }).
											Children(func() {
												ui.Text("×").Style(s.FontSize(11), s.FontWeight(s.Bold), s.TextColor(pal.textDim))
											})
									})
								})
							})
						})
					})

					// 2. User Denylist
					editorSectionCard(func() {
						ui.Row().Style(s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
							ui.Text(func() string { return a.catalogTracked().InsightsDenylistTitle() }).
								Style(s.FontSize(12), s.FontWeight(s.Semibold), s.TextColor(pal.text))
							ui.Text(func() string { return fmt.Sprintf("%d", len(denyMemo.Get())) }).
								Style(s.FontSize(11), s.FontFeatures("tnum"), s.TextColor(pal.redText))
						})
						ui.Text(func() string { return a.catalogTracked().InsightsDenylistDesc() }).
							Style(s.FontSize(11), s.TextColor(pal.textMuted))

						ui.Row().Style(s.Align(s.Center), s.Gap(8)).Children(func() {
							denyInp := ui.TextInput(a.sig.blockerDenylistInput).
								Placeholder(func() string { return a.catalogTracked().InsightsDenylistPlaceholder() }).
								OnSubmit(submitDeny)
							denyInp.Key("input-add-denylist").
								Style(s.FontSize(12), s.Grow(1)).
								OnChange(func() { a.blockerDenylistInput = a.sig.blockerDenylistInput.Peek() })

							primaryPillButton(nil, func() string { return a.catalogTracked().InsightsActionDenylist() }, pal.redFill, false).
								Key("btn-add-denylist").
								Label("btn-add-denylist").
								Style(s.Height(30)).
								OnClick(submitDeny)
						})

						ui.Show(func() bool { return len(denyMemo.Get()) > 0 }, func() {
							ui.Row().Style(s.Wrap(true), s.Gap(6)).Children(func() {
								ui.For(denyMemo, func(d string) string { return d }, func(d string) {
									ui.Row().Key("chip-deny-"+d).Style(
										s.Align(s.Center), s.Gap(4), s.Padding(3, 8, 3, 8), s.Radius(6), s.Background(pal.elevated),
									).Children(func() {
										ui.Text(d).Style(s.Font("monospace"), s.FontSize(11), s.TextColor(pal.text))
										ui.ButtonBase().
											Key("btn-del-denylist-"+d).
											Label("btn-del-denylist-"+d).
											Style(s.Radius(999), s.PaddingX(2), s.Background(s.Transparent)).
											OnClick(func() { a.removeBlockerDenylist(d) }).
											Children(func() {
												ui.Text("×").Style(s.FontSize(11), s.FontWeight(s.Bold), s.TextColor(pal.textDim))
											})
									})
								})
							})
						})
					})

					// 3. External Rule Subscriptions
					editorSectionCard(func() {
						ui.Row().Style(s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
							ui.Text(func() string { return a.catalogTracked().InsightsSubscriptionsTitle() }).
								Style(s.FontSize(12), s.FontWeight(s.Semibold), s.TextColor(pal.text))
							ui.Text(func() string { return fmt.Sprintf("%d", len(subsMemo.Get())) }).
								Style(s.FontSize(11), s.FontFeatures("tnum"), s.TextColor(pal.textDim))
						})
						ui.Text(func() string { return a.catalogTracked().InsightsSubscriptionsDesc() }).
							Style(s.FontSize(11), s.TextColor(pal.textMuted))

						ui.Row().Style(s.Align(s.Center), s.Gap(8)).Children(func() {
							subInp := ui.TextInput(a.sig.blockerSubscriptionInput).
								Placeholder(func() string { return a.catalogTracked().InsightsSubscriptionsPlaceholder() }).
								OnSubmit(submitSub)
							subInp.Key("input-add-sub").
								Style(s.FontSize(12), s.Grow(1)).
								OnChange(func() { a.blockerSubscriptionInput = a.sig.blockerSubscriptionInput.Peek() })

							primaryPillButton(nil, func() string { return a.catalogTracked().InsightsActionSubscribe() }, pal.accent, false).
								Key("btn-add-sub").
								Label("btn-add-sub").
								Style(s.Height(30)).
								OnClick(submitSub)
						})

						ui.For(subsMemo, func(subURL string) string { return subURL }, func(subURL string) {
							ui.Row().Key("sub-item-"+subURL).Style(
								s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(8),
								s.Padding(6, 10, 6, 10), s.Radius(8),
								s.Background(pal.surface), s.BorderWidth(1), s.BorderColor(pal.borderSubtle),
							).Children(func() {
								ui.Text(subURL).Style(
									s.Font("monospace"), s.FontSize(11), s.TextColor(pal.text),
									s.SingleLine(true), s.Ellipsis("…"), s.Grow(1), s.Shrink(1), s.MinWidth(0),
								)
								ui.ButtonBase().
									Key("btn-del-sub-"+subURL).
									Label("btn-del-sub-"+subURL).
									Style(s.Padding(2, 6, 2, 6), s.Radius(4), s.Background(s.Transparent), s.Hover(s.Background(pal.redBg))).
									OnClick(func() { a.removeBlockerSubscription(subURL) }).
									Children(func() {
										ui.Text(func() string { return a.catalogTracked().InsightsActionDelete() }).
											Style(s.FontSize(11), s.TextColor(pal.redText))
									})
							})
						})
					})
				})
			})
		})
	})
}

func (a *app) openCreateRuleDialogWithTarget(target string, recommendedAction string) {
	actionIdx := 0 // Proxy by default
	if recommendedAction == "DIRECT" {
		actionIdx = 1
	} else if recommendedAction == "BLOCK" {
		actionIdx = 2
	}
	clean := strings.TrimSpace(target)
	domainsInput := clean
	cidrsInput := ""
	if ip := net.ParseIP(clean); ip != nil {
		domainsInput = ""
		if ip.To4() != nil {
			cidrsInput = ip.String() + "/32"
		} else {
			cidrsInput = ip.String() + "/128"
		}
	}
	a.setActiveTab(TabRouting)
	a.ruleEditor = ruleEditorForm{
		open:            true,
		isNew:           true,
		ruleID:          fmt.Sprintf("rule-%d", len(a.state.RoutingRules)+1),
		name:            "分流修复: " + clean,
		actionIndex:     actionIdx,
		dispatchPolicy:  routing.DispatchSmart,
		strictIsolation: true,
		domainsInput:    domainsInput,
		cidrsInput:      cidrsInput,
		tab:             1, // Custom domains/CIDRs tab
		scroll:          ui.NewScrollState(),
	}
	a.syncRuleEditorSignals()
}

const maxInsightsFailures = 5

func (a *app) renderInsightsFailures() {
	if a.failureMonitor == nil {
		return
	}

	type failuresSnap struct {
		total   int
		display []telemetry.AggregatedFailure
		byKey   map[string]telemetry.AggregatedFailure
	}
	failMemo := ui.NewMemoFunc(func() failuresSnap {
		_ = a.sig.insightsRev.Get()
		_ = a.sig.telemetryRev.Get()
		list := a.failureMonitor.ListUnresolved()
		total := len(list)
		disp := list
		if len(disp) > maxInsightsFailures {
			disp = disp[:maxInsightsFailures]
		}
		byKey := make(map[string]telemetry.AggregatedFailure, len(disp))
		for _, it := range disp {
			byKey[it.Target] = it
		}
		return failuresSnap{total: total, display: disp, byKey: byKey}
	}, nil)

	displayKeysMemo := ui.NewMemoFunc(func() []string {
		disp := failMemo.Get().display
		keys := make([]string, len(disp))
		for i, f := range disp {
			keys[i] = f.Target
		}
		return keys
	}, slices.Equal)

	white := s.RGB(255, 255, 255)

	ui.Show(func() bool { return failMemo.Get().total > 0 }, func() {
		ui.Column().Key("insights-failures-card").Style(
			s.Padding(12, 14, 12, 14), s.Radius(10),
			s.Background(pal.card), s.BorderWidth(1), s.BorderColor(pal.borderSubtle), s.Gap(8),
		).Children(func() {
			ui.Row().Style(s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
				ui.Row().Style(s.Align(s.Center), s.Gap(8)).Children(func() {
					statusDot(pal.red)
					ui.Text("异常连接与分流诊断").Style(s.FontSize(12), s.FontWeight(s.Semibold), s.TextColor(pal.text))
					ui.Text(func() string { return fmt.Sprintf("共 %d 项异常", failMemo.Get().total) }).
						Style(s.FontSize(11), s.FontFeatures("tnum"), s.TextColor(pal.redText))
				})

				ui.ButtonBase().
					Key("btn-resolve-all-failures").
					Label("btn-resolve-all-failures").
					Style(s.Padding(3, 8, 3, 8), s.Radius(5), s.Background(s.Transparent), s.Hover(s.Background(pal.elevated))).
					OnClick(func() {
						a.failureMonitor.ResolveAll()
						bumpRev(a.sig.insightsRev)
					}).
					Children(func() {
						ui.Text("全部忽略").Style(s.FontSize(11), s.TextColor(pal.textMuted))
					})
			})

			ui.For(displayKeysMemo, func(target string) string { return target }, func(target string) {
				initial := failMemo.Peek().byKey[target]
				recFn := func() telemetry.AggregatedFailure {
					if cur, ok := failMemo.Get().byKey[target]; ok {
						return cur
					}
					return initial
				}
				ui.Row().Key("failure-item-"+target).Style(
					s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(8),
					s.Padding(8, 10, 8, 10), s.Radius(8),
					s.Background(pal.surface), s.BorderWidth(1), s.BorderColor(pal.borderSubtle),
				).Children(func() {
					ui.Column().Style(s.Gap(2), s.Grow(1), s.MinWidth(0)).Children(func() {
						ui.Row().Style(s.Align(s.Center), s.Gap(6)).Children(func() {
							ui.Text(target).Style(s.Font("monospace"), s.FontSize(11), s.FontWeight(s.Semibold), s.TextColor(pal.text))
							drawerInlineNeutralChip(func() string { return string(recFn().Category) })
							ui.Text(func() string { return fmt.Sprintf("失败 %d 次", recFn().FailCount) }).
								Style(s.FontSize(10), s.FontFeatures("tnum"), s.TextColor(pal.textDim))
						})
						ui.Show(func() bool { return recFn().LastError != "" }, func() {
							ui.Text(func() string { return recFn().LastError }).
								Style(s.FontSize(10), s.TextColor(pal.textDim), s.SingleLine(true), s.Ellipsis("…"))
						})
					})

					ui.Row().Style(s.Align(s.Center), s.Gap(4), s.NoShrink(true)).Children(func() {
						ui.ButtonBase().
							Key("btn-fix-"+target).
							Label("btn-fix-"+target).
							Style(s.Padding(4, 8, 4, 8), s.Radius(5), s.Background(pal.accent), s.Hover(s.Background(pal.accent.Alpha(0.88)))).
							OnClick(func() {
								cur := initial
								if m, ok := failMemo.Peek().byKey[target]; ok {
									cur = m
								}
								a.openCreateRuleDialogWithTarget(cur.Target, cur.RecommendedAction)
							}).
							Children(func() {
								ui.Text("快速分流").Style(s.FontSize(11), s.FontWeight(s.Semibold), s.TextColor(white))
							})

						ui.ButtonBase().
							Key("btn-resolve-"+target).
							Label("btn-resolve-"+target).
							Style(s.Padding(4, 8, 4, 8), s.Radius(5), s.Background(s.Transparent), s.Hover(s.Background(pal.elevated))).
							OnClick(func() {
								a.failureMonitor.Resolve(target)
								bumpRev(a.sig.insightsRev)
							}).
							Children(func() {
								ui.Text("忽略").Style(s.FontSize(11), s.TextColor(pal.textMuted))
							})
					})
				})
			})

			ui.Show(func() bool {
				st := failMemo.Get()
				return st.total > len(st.display)
			}, func() {
				ui.Row().Style(s.Justify(s.Center), s.PaddingY(2)).Children(func() {
					ui.Text(func() string {
						st := failMemo.Get()
						return fmt.Sprintf("已显示前 %d 项，还有 %d 项异常", len(st.display), st.total-len(st.display))
					}).Style(s.FontSize(10), s.FontFeatures("tnum"), s.TextColor(pal.textDim))
				})
			})
		})
	})
}

func formatQueryDuration(d time.Duration) string {
	if d <= 0 {
		return "-"
	}
	if d < time.Millisecond {
		return fmt.Sprintf("%dµs", d.Microseconds())
	}
	if d < 100*time.Millisecond {
		ms := float64(d.Microseconds()) / 1000.0
		return fmt.Sprintf("%.1fms", ms)
	}
	if d < time.Second {
		return fmt.Sprintf("%dms", d.Milliseconds())
	}
	return fmt.Sprintf("%.2fs", d.Seconds())
}

func queryDurationColor(d time.Duration) s.Color {
	if d <= 0 {
		return pal.textDim
	}
	if d < 200*time.Millisecond {
		return pal.greenText
	}
	if d < 800*time.Millisecond {
		return pal.amberText
	}
	return pal.redText
}

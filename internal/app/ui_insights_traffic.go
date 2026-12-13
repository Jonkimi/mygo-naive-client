package app

import (
	"fmt"
	"slices"
	"sort"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

const (
	trafficSortTotal = iota
	trafficSortDownload
	trafficSortUpload
	trafficSortName
)

type trafficTableRow struct {
	Key           string
	DisplayName   string
	Download      uint64
	Upload        uint64
	Total         uint64
	PrimaryLaneID string
	LaneLabel     string
	ActiveConns   int64
	IsDomain      bool
}

func (a *app) insightsTrafficRangeSpec() (days int, label string) {
	cat := a.catalogTracked()
	r := a.insightsTrafficRange
	if a.sig.insightsTrafficRange != nil {
		r = a.sig.insightsTrafficRange.Get()
	}
	switch r {
	case 1:
		return 7, cat.DashboardAppsRange7dLong()
	case 2:
		return 30, cat.DashboardAppsRange30dLong()
	default:
		return 1, cat.DashboardAppsRangeToday()
	}
}

func (a *app) buildInsightsTrafficRows(rangeDays int, dim int) (rows []trafficTableRow, totalDL, totalUL uint64) {
	if a.traffic == nil {
		return nil, 0, 0
	}
	if dim == 1 {
		summary := a.traffic.DomainHistory(rangeDays)
		rows = make([]trafficTableRow, 0, len(summary.Domains))
		for _, d := range summary.Domains {
			rows = append(rows, trafficTableRow{
				Key:           d.Domain,
				DisplayName:   d.Domain,
				Download:      d.Download,
				Upload:        d.Upload,
				Total:         d.Download + d.Upload,
				PrimaryLaneID: d.PrimaryLaneID,
				LaneLabel:     a.dashboardLaneLabelByID(d.PrimaryLaneID),
				IsDomain:      true,
			})
		}
		return rows, summary.TotalDownload, summary.TotalUpload
	}

	summary := a.traffic.AppHistory(rangeDays)
	rows = make([]trafficTableRow, 0, len(summary.Apps))
	for _, item := range summary.Apps {
		rows = append(rows, trafficTableRow{
			Key:           item.AppName,
			DisplayName:   a.dashboardAppDisplayName(item.AppName),
			Download:      item.Download,
			Upload:        item.Upload,
			Total:         item.Download + item.Upload,
			PrimaryLaneID: item.PrimaryLaneID,
			LaneLabel:     a.dashboardLaneLabelByID(item.PrimaryLaneID),
			ActiveConns:   item.ActiveConns,
			IsDomain:      false,
		})
	}
	return rows, summary.TotalDownload, summary.TotalUpload
}

func filterAndSortTrafficRows(rows []trafficTableRow, query string, sortCol int, sortAsc bool) []trafficTableRow {
	q := strings.ToLower(strings.TrimSpace(query))
	out := make([]trafficTableRow, 0, len(rows))
	for _, r := range rows {
		if q != "" {
			if !strings.Contains(strings.ToLower(r.DisplayName), q) &&
				!strings.Contains(strings.ToLower(r.Key), q) &&
				!strings.Contains(strings.ToLower(r.LaneLabel), q) {
				continue
			}
		}
		out = append(out, r)
	}

	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		var cmp int
		switch sortCol {
		case trafficSortDownload:
			if a.Download != b.Download {
				if a.Download < b.Download {
					cmp = -1
				} else {
					cmp = 1
				}
			}
		case trafficSortUpload:
			if a.Upload != b.Upload {
				if a.Upload < b.Upload {
					cmp = -1
				} else {
					cmp = 1
				}
			}
		case trafficSortName:
			na, nb := strings.ToLower(a.DisplayName), strings.ToLower(b.DisplayName)
			if na != nb {
				if na < nb {
					cmp = -1
				} else {
					cmp = 1
				}
			}
		default: // trafficSortTotal
			if a.Total != b.Total {
				if a.Total < b.Total {
					cmp = -1
				} else {
					cmp = 1
				}
			}
		}
		if cmp != 0 {
			if sortAsc {
				return cmp < 0
			}
			return cmp > 0
		}
		if a.Total != b.Total {
			return a.Total > b.Total
		}
		na, nb := strings.ToLower(a.DisplayName), strings.ToLower(b.DisplayName)
		if na != nb {
			return na < nb
		}
		return a.Key < b.Key
	})
	return out
}

func formatTrafficSharePct(part, grandTotal uint64) string {
	if grandTotal == 0 || part == 0 {
		return "0%"
	}
	pct := float64(part) / float64(grandTotal) * 100.0
	if pct < 0.1 {
		return "<0.1%"
	}
	if pct >= 99.95 {
		return "100%"
	}
	return fmt.Sprintf("%.1f%%", pct)
}

func (a *app) toggleTrafficSort(col int) {
	if a.insightsTrafficSortCol == col {
		a.insightsTrafficSortAsc = !a.insightsTrafficSortAsc
	} else {
		a.insightsTrafficSortCol = col
		a.insightsTrafficSortAsc = col == trafficSortName
	}
	if a.sig.insightsTrafficSortCol != nil {
		a.sig.insightsTrafficSortCol.Set(a.insightsTrafficSortCol)
	}
	if a.sig.insightsTrafficSortAsc != nil {
		a.sig.insightsTrafficSortAsc.Set(a.insightsTrafficSortAsc)
	}
	if a.insightsTrafficScroll != nil {
		a.insightsTrafficScroll.ScrollTo(0, 0)
	}
}

type indexedTrafficRow struct {
	idx int
	row trafficTableRow
}

type trafficViewSnap struct {
	dim         int
	allCount    int
	rows        []trafficTableRow
	byKey       map[string]indexedTrafficRow
	totalDL     uint64
	totalUL     uint64
	grandTotal  uint64
	maxRowTotal uint64
}

func (a *app) renderInsightsTrafficView() {
	if a.insightsTrafficScroll == nil {
		a.insightsTrafficScroll = ui.NewScrollState()
	}

	ui.Watch(a.sig.insightsTrafficSearch.Get, func(q, _ string) {
		a.insightsTrafficSearch = q
	})

	viewMemo := ui.NewMemoFunc(func() trafficViewSnap {
		_ = a.sig.telemetryRev.Get()
		_ = a.sig.insightsRev.Get()
		_ = a.sig.routingRules.Get()
		rangeDays, _ := a.insightsTrafficRangeSpec()
		dim := a.sig.insightsTrafficDim.Get()
		if dim < 0 || dim > 1 {
			dim = 0
		}
		search := a.sig.insightsTrafficSearch.Get()
		sortCol := a.sig.insightsTrafficSortCol.Get()
		sortAsc := a.sig.insightsTrafficSortAsc.Get()

		allRows, totalDL, totalUL := a.buildInsightsTrafficRows(rangeDays, dim)
		rows := filterAndSortTrafficRows(allRows, search, sortCol, sortAsc)
		var maxRow uint64 = 1
		byKey := make(map[string]indexedTrafficRow, len(rows))
		for i, r := range rows {
			if r.Total > maxRow {
				maxRow = r.Total
			}
			byKey[r.Key] = indexedTrafficRow{idx: i, row: r}
		}
		return trafficViewSnap{
			dim:         dim,
			allCount:    len(allRows),
			rows:        rows,
			byKey:       byKey,
			totalDL:     totalDL,
			totalUL:     totalUL,
			grandTotal:  totalDL + totalUL,
			maxRowTotal: maxRow,
		}
	}, nil)

	rowKeysMemo := ui.NewMemoFunc(func() []string {
		rows := viewMemo.Get().rows
		keys := make([]string, len(rows))
		for i, r := range rows {
			if r.IsDomain {
				keys[i] = "dom:" + r.Key
			} else {
				keys[i] = "app:" + r.Key
			}
		}
		return keys
	}, slices.Equal)

	isDomainFn := func() bool { return viewMemo.Get().dim == 1 }

	ui.Column().Key("insights-traffic-body").Style(
		s.Grow(1), s.Size(s.Fill, s.Fill), s.MinHeight(0),
		s.Padding(14, 18, 18, 18), s.Gap(12),
	).Children(func() {
		// 1. KPI Summary Strip
		ui.Row().Key("insights-traffic-kpi-row").Style(s.Gap(10), s.NoShrink(true)).Children(func() {
			a.renderKPICardReactive(
				func() string { return a.catalogTracked().InsightsTrafficKpiTotal() },
				func() string { return formatBytesCompact(viewMemo.Get().grandTotal) },
				nil,
			)
			a.renderKPICardReactive(
				func() string { return a.catalogTracked().InsightsTrafficKpiDownload() },
				func() string { return formatBytesCompact(viewMemo.Get().totalDL) },
				&pal.accent,
			)
			a.renderKPICardReactive(
				func() string { return a.catalogTracked().InsightsTrafficKpiUpload() },
				func() string { return formatBytesCompact(viewMemo.Get().totalUL) },
				&pal.green,
			)
			a.renderKPICardReactive(
				func() string {
					cat := a.catalogTracked()
					if isDomainFn() {
						return cat.InsightsTrafficKpiDomains()
					}
					return cat.InsightsTrafficKpiApps()
				},
				func() string { return fmt.Sprintf("%d", viewMemo.Get().allCount) },
				nil,
			)
		})

		// 2. Main Ranked Traffic Table Card
		ui.Column().Key("insights-traffic-table-card").Style(
			s.Grow(1), s.Width(s.Fill), s.MinHeight(0),
			s.Padding(14, 16, 14, 16), s.Radius(dsRadiusLG),
			s.Background(pal.card), s.BorderWidth(1), s.BorderColor(pal.cardBorder), s.Shadow(pal.cardShadow()),
			s.Gap(10),
		).Children(func() {
			// Toolbar: Dimension Switcher + Count | Search Field
			ui.Row().Key("insights-traffic-toolbar").Style(
				s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(10), s.Wrap(true), s.NoShrink(true),
			).Children(func() {
				ui.Row().Style(s.Align(s.Center), s.Gap(10), s.NoShrink(true)).Children(func() {
					dimOpts := []segmentedOption{
						{LabelFn: func() string { return a.catalogTracked().InsightsTrafficDimApps() }, A11yLabel: "insights-traffic-dim-apps"},
						{LabelFn: func() string { return a.catalogTracked().InsightsTrafficDimDomains() }, A11yLabel: "insights-traffic-dim-domains"},
					}
					compactSegmentedOptions(a.sig.insightsTrafficDim, dimOpts, func() {
						a.insightsTrafficDim = a.sig.insightsTrafficDim.Peek()
						if a.insightsTrafficScroll != nil {
							a.insightsTrafficScroll.ScrollTo(0, 0)
						}
					}).Key("insights-traffic-dim-ctrl")

					ui.Text(func() string {
						st := viewMemo.Get()
						cat := a.catalogTracked()
						if strings.TrimSpace(a.sig.insightsTrafficSearch.Get()) != "" {
							return cat.InsightsTrafficFilteredCount(len(st.rows), st.allCount)
						}
						return cat.InsightsTrafficCount(st.allCount)
					}).Style(s.FontSize(dsFontCaption), s.FontFeatures("tnum"), s.TextColor(pal.textDim), s.NoWrap(true))
				})

				ui.SearchField(a.sig.insightsTrafficSearch).
					Placeholder(func() string {
						cat := a.catalogTracked()
						if isDomainFn() {
							return cat.InsightsTrafficSearchDomainsPlaceholder()
						}
						return cat.InsightsTrafficSearchAppsPlaceholder()
					}).
					Key("input-search-insights-traffic").
					Label("input-search-insights-traffic").
					Style(s.Width(228), s.Height(28), s.Radius(dsRadiusSM), s.FontSize(dsFontCaption), s.Background(pal.surface))
			})

			// Table Column Header (pinned above scroll viewport)
			ui.Row().Key("insights-traffic-thead").Style(
				s.Width(s.Fill), s.Padding(5, 8, 5, 8), s.Radius(dsRadiusSM),
				s.Background(pal.surface), s.Align(s.Center), s.Gap(8), s.NoShrink(true),
			).Children(func() {
				ui.Text("#").Style(s.FontSize(dsFontMicro), s.FontWeight(s.Semibold), s.TextColor(pal.textDim), s.Width(22), s.TextAlign(s.End), s.NoWrap(true))

				ui.Row().Style(s.Grow(1), s.Shrink(1), s.MinWidth(100), s.Align(s.Center)).Children(func() {
					a.renderTrafficSortHeader("btn-traffic-sort-name", func() string {
						cat := a.catalogTracked()
						if isDomainFn() {
							return cat.InsightsTrafficColDomain()
						}
						return cat.InsightsTrafficColApp()
					}, trafficSortName, false)
				})

				ui.Text(func() string { return a.catalogTracked().InsightsTrafficColLane() }).Style(s.FontSize(dsFontMicro), s.FontWeight(s.Semibold), s.TextColor(pal.textDim), s.Width(88), s.NoWrap(true))
				ui.Text(func() string { return a.catalogTracked().InsightsTrafficColShare() }).Style(s.FontSize(dsFontMicro), s.FontWeight(s.Semibold), s.TextColor(pal.textDim), s.Width(84), s.NoWrap(true))

				ui.Row().Style(s.Width(66), s.NoShrink(true), s.Justify(s.End)).Children(func() {
					a.renderTrafficSortHeader("btn-traffic-sort-dl", func() string { return a.catalogTracked().InsightsTrafficColDownload() }, trafficSortDownload, true)
				})
				ui.Row().Style(s.Width(66), s.NoShrink(true), s.Justify(s.End)).Children(func() {
					a.renderTrafficSortHeader("btn-traffic-sort-ul", func() string { return a.catalogTracked().InsightsTrafficColUpload() }, trafficSortUpload, true)
				})
				ui.Row().Style(s.Width(72), s.NoShrink(true), s.Justify(s.End)).Children(func() {
					a.renderTrafficSortHeader("btn-traffic-sort-total", func() string { return a.catalogTracked().InsightsTrafficColTotal() }, trafficSortTotal, true)
				})

				ui.Show(isDomainFn, func() {
					ui.Text(func() string { return a.catalogTracked().InsightsTrafficColAction() }).Style(s.FontSize(dsFontMicro), s.FontWeight(s.Semibold), s.TextColor(pal.textDim), s.Width(66), s.TextAlign(s.End), s.NoWrap(true))
				})
			})

			// Empty / Search-Empty States
			ui.Show(func() bool { return viewMemo.Get().allCount == 0 }, func() {
				ui.Column().Style(s.Grow(1), s.Size(s.Fill, s.Fill), s.Align(s.Center), s.Justify(s.Center), s.Padding(36, 16, 36, 16)).Children(func() {
					ui.Text(func() string {
						cat := a.catalogTracked()
						if isDomainFn() {
							return cat.InsightsTrafficEmptyDomains()
						}
						return cat.InsightsTrafficEmptyApps()
					}).Style(s.FontSize(dsFontBody), s.TextColor(pal.textDim))
				})
			})

			ui.Show(func() bool {
				st := viewMemo.Get()
				return st.allCount > 0 && len(st.rows) == 0
			}, func() {
				ui.Column().Style(s.Grow(1), s.Size(s.Fill, s.Fill), s.Align(s.Center), s.Justify(s.Center), s.Gap(8), s.Padding(36, 16, 36, 16)).Children(func() {
					ui.Text(func() string { return a.catalogTracked().InsightsTrafficSearchEmpty() }).Style(s.FontSize(dsFontBody), s.TextColor(pal.textDim))
					dashboardLinkButton("btn-traffic-clear-search", func() string { return a.catalogTracked().InsightsTrafficClearSearch() }).
						Key("btn-traffic-clear-search").
						OnClick(func() {
							a.insightsTrafficSearch = ""
							a.sig.insightsTrafficSearch.Set("")
						})
				})
			})

			// Scrollable Rows
			ui.Show(func() bool { return len(viewMemo.Get().rows) > 0 }, func() {
				ui.ScrollView().Key("insights-traffic-scroll").
					TrackScroll(a.insightsTrafficScroll).
					Style(s.Grow(1), s.Size(s.Fill, s.Fill), s.MinHeight(0)).
					Children(func() {
						ui.Column().Style(s.Width(s.Fill)).Children(func() {
							ui.For(rowKeysMemo, func(k string) string { return k }, func(k string) {
								isDom := strings.HasPrefix(k, "dom:")
								mapKey := k[4:]
								a.renderInsightsTrafficRow(viewMemo, isDom, mapKey)
							})
						})
					})
			})
		})
	})
}

func (a *app) renderTrafficSortHeader(key string, labelFn func() string, col int, alignEnd bool) {
	txtStyle := s.Of(
		s.FontSize(dsFontMicro), s.FontWeight(s.Semibold), s.NoWrap(true),
		s.TextColor(func() s.Color {
			if a.sig.insightsTrafficSortCol.Get() == col {
				return pal.text
			}
			return pal.textDim
		}),
	)
	if alignEnd {
		txtStyle = s.Of(txtStyle, s.TextAlign(s.End))
	}

	ui.ButtonBase().
		Key(key).
		Label(key).
		Style(s.Padding(1, 4, 1, 4), s.Radius(dsRadiusXS), s.Background(s.Transparent), s.Hover(s.Background(pal.elevated))).
		OnClick(func() { a.toggleTrafficSort(col) }).
		Children(func() {
			ui.Text(func() string {
				lbl := labelFn()
				if a.sig.insightsTrafficSortCol.Get() == col {
					if a.sig.insightsTrafficSortAsc.Get() {
						return lbl + " ▴"
					}
					return lbl + " ▾"
				}
				return lbl
			}).Style(txtStyle)
		})
}

func (a *app) renderInsightsTrafficRow(viewMemo *ui.Memo[trafficViewSnap], isDomain bool, mapKey string) {
	initialRow := viewMemo.Peek().byKey[mapKey].row
	rowKey := "traffic-row-app-" + mapKey
	if isDomain {
		rowKey = "traffic-row-dom-" + mapKey
	}

	rowMemo := ui.NewMemoFunc(func() (out struct {
		idx         int
		totalRows   int
		row         trafficTableRow
		maxRowTotal uint64
		grandTotal  uint64
	}) {
		st := viewMemo.Get()
		out.totalRows = len(st.rows)
		out.maxRowTotal = st.maxRowTotal
		out.grandTotal = st.grandTotal
		if found, ok := st.byKey[mapKey]; ok {
			out.idx = found.idx
			out.row = found.row
		} else {
			out.row = initialRow
		}
		return out
	}, nil)

	ui.Row().Key(rowKey).Style(
		s.Width(s.Fill), s.Padding(8, 8, 8, 8), s.Gap(8), s.Align(s.Center), s.Radius(dsRadiusXS),
		s.When(func() bool {
			st := rowMemo.Get()
			return st.idx < st.totalRows-1
		}, styleTableRowDivider),
	).Children(func() {
		// Col 1: Rank
		ui.Text(func() string { return fmt.Sprintf("%d", rowMemo.Get().idx+1) }).Style(
			s.Font("monospace"), s.FontSize(dsFontCaption), s.FontFeatures("tnum"),
			s.TextColor(pal.textDim), s.Width(22), s.TextAlign(s.End), s.NoWrap(true),
		)

		// Col 2: App or Domain identity
		if isDomain {
			ui.Row().Tooltip(initialRow.DisplayName).Style(s.Grow(1), s.Shrink(1), s.MinWidth(100), s.Align(s.Center)).Children(func() {
				ui.Text(initialRow.DisplayName).Style(
					s.Font("monospace"), s.FontSize(dsFontBody), s.FontWeight(s.Medium),
					s.TextColor(pal.text), s.SingleLine(true), s.Ellipsis("…"), s.Shrink(1), s.MinWidth(0),
				)
			})
		} else {
			ui.Row().Style(s.Grow(1), s.Shrink(1), s.MinWidth(100), s.Align(s.Center), s.Gap(8)).Children(func() {
				renderDashboardAppBadge(initialRow.Key, initialRow.DisplayName, 1.0)
				ui.Text(func() string { return rowMemo.Get().row.DisplayName }).Style(
					s.FontSize(dsFontBody), s.FontWeight(s.Semibold),
					s.TextColor(pal.text), s.SingleLine(true), s.Ellipsis("…"), s.Shrink(1), s.MinWidth(0),
				)
				ui.Show(func() bool { return rowMemo.Get().row.ActiveConns > 0 }, func() {
					ui.Row().Style(s.Align(s.Center), s.Gap(4), s.NoShrink(true)).Children(func() {
						statusDot(pal.green)
						ui.Text(func() string {
							return a.catalogTracked().InsightsTrafficActiveConns(int(rowMemo.Get().row.ActiveConns))
						}).Style(s.FontSize(dsFontMicro), s.FontFeatures("tnum"), s.TextColor(pal.textDim), s.NoWrap(true))
					})
				})
			})
		}

		// Col 3: Primary Lane badge
		ui.Row().Style(s.Width(88), s.NoShrink(true), s.Align(s.Center)).Children(func() {
			ui.Row().Tooltip(func() string { return rowMemo.Get().row.LaneLabel }).Style(
				s.Padding(2, 6, 2, 6), s.Radius(dsRadiusXS), s.Background(pal.elevated),
			).Children(func() {
				ui.Text(func() string { return rowMemo.Get().row.LaneLabel }).
					Style(s.FontSize(dsFontMicro), s.TextColor(pal.textMuted), s.SingleLine(true), s.Ellipsis("…"))
			})
		})

		// Col 4: Dual DL/UL Share bar + percentage
		ui.Row().Style(s.Width(84), s.NoShrink(true), s.Align(s.Center), s.Gap(4)).Children(func() {
			const barW float32 = 44
			ui.Row().Style(s.Width(barW), s.Height(5), s.Radius(2.5), s.Background(pal.elevated), s.Overflow(s.Clip), s.NoShrink(true)).Children(func() {
				ui.Box().Style(
					s.Height(5),
					s.Width(func() s.Length {
						st := rowMemo.Get()
						if st.maxRowTotal == 0 || st.row.Download == 0 {
							return s.Px(0)
						}
						w := barW * float32(st.row.Download) / float32(st.maxRowTotal)
						if w < 2 {
							w = 2
						}
						if w > barW {
							w = barW
						}
						return s.Px(w)
					}),
					s.Background(pal.accent),
				)
				ui.Box().Style(
					s.Height(5),
					s.Width(func() s.Length {
						st := rowMemo.Get()
						if st.maxRowTotal == 0 || st.row.Upload == 0 {
							return s.Px(0)
						}
						dlW := float32(0)
						if st.row.Download > 0 {
							dlW = barW * float32(st.row.Download) / float32(st.maxRowTotal)
							if dlW < 2 {
								dlW = 2
							}
						}
						ulW := barW * float32(st.row.Upload) / float32(st.maxRowTotal)
						rem := barW - dlW
						if rem < 0 {
							rem = 0
						}
						if ulW > rem {
							ulW = rem
						}
						return s.Px(ulW)
					}),
					s.Background(pal.green),
				)
			})
			ui.Text(func() string {
				st := rowMemo.Get()
				return formatTrafficSharePct(st.row.Total, st.grandTotal)
			}).Style(s.Font("monospace"), s.FontSize(dsFontMicro), s.FontFeatures("tnum"), s.TextColor(pal.textDim), s.Width(36), s.TextAlign(s.End), s.NoWrap(true))
		})

		// Col 5: Download
		ui.Text(func() string { return formatBytesCompact(rowMemo.Get().row.Download) }).Style(
			s.Font("monospace"), s.FontSize(dsFontCaption), s.FontFeatures("tnum"),
			s.TextColor(func() s.Color {
				if rowMemo.Get().row.Download > 0 {
					return pal.accentText
				}
				return pal.textDim
			}),
			s.Width(66), s.TextAlign(s.End), s.NoWrap(true),
		)

		// Col 6: Upload
		ui.Text(func() string { return formatBytesCompact(rowMemo.Get().row.Upload) }).Style(
			s.Font("monospace"), s.FontSize(dsFontCaption), s.FontFeatures("tnum"),
			s.TextColor(func() s.Color {
				if rowMemo.Get().row.Upload > 0 {
					return pal.greenText
				}
				return pal.textDim
			}),
			s.Width(66), s.TextAlign(s.End), s.NoWrap(true),
		)

		// Col 7: Total
		ui.Text(func() string { return formatBytesCompact(rowMemo.Get().row.Total) }).Style(
			s.Font("monospace"), s.FontSize(dsFontBody), s.FontWeight(s.Bold), s.FontFeatures("tnum"),
			s.TextColor(pal.text), s.Width(72), s.TextAlign(s.End), s.NoWrap(true),
		)

		// Col 8: Domain-only one-click Create Routing Rule button
		if isDomain {
			dom := mapKey
			ui.Row().Style(s.Width(66), s.NoShrink(true), s.Align(s.Center), s.Justify(s.End)).Children(func() {
				ui.ButtonBase().
					Key("btn-traffic-create-rule-"+dom).
					Label("btn-traffic-create-rule-"+dom).
					Tooltip(func() string { return a.catalogTracked().InsightsTrafficCreateRuleTooltip(dom) }).
					Style(
						s.Padding(3, 6, 3, 6), s.Radius(dsRadiusXS), s.Background(s.Transparent),
						s.Hover(s.Background(pal.accentBg)), s.Pressed(s.Background(pal.accentBg)),
					).
					OnClick(func() { a.openCreateRuleDialogWithTarget(dom, "") }).
					Children(func() {
						ui.Text(func() string { return a.catalogTracked().InsightsTrafficCreateRule() }).
							Style(s.FontSize(dsFontMicro), s.FontWeight(s.Semibold), s.TextColor(pal.accentText), s.NoWrap(true))
					})
			})
		}
	})
}

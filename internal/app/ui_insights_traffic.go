//go:build mygo_v0_legacy

package app

import (
	"fmt"
	"sort"
	"strings"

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
	cat := a.catalog()
	switch a.insightsTrafficRange {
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
	a.insightsTrafficScroll.Y = 0
}

func (a *app) renderInsightsTrafficView(c *ui.Context, p palette, rangeDays int) {
	cat := a.catalog()
	if a.insightsTrafficDim < 0 || a.insightsTrafficDim > 1 {
		a.insightsTrafficDim = 0
	}

	allRows, totalDL, totalUL := a.buildInsightsTrafficRows(rangeDays, a.insightsTrafficDim)
	rows := filterAndSortTrafficRows(allRows, a.insightsTrafficSearch, a.insightsTrafficSortCol, a.insightsTrafficSortAsc)
	grandTotal := totalDL + totalUL

	var maxRowTotal uint64 = 1
	for _, r := range rows {
		if r.Total > maxRowTotal {
			maxRowTotal = r.Total
		}
	}

	ui.Column(c.Key("insights-traffic-body")).
		Grow(1).Fill().MinHeight(0).
		Padding(14, 18, 18, 18).Gap(12).
		Children(func() {
			// 1. KPI Summary Strip
			countTitle := cat.InsightsTrafficKpiApps()
			if a.insightsTrafficDim == 1 {
				countTitle = cat.InsightsTrafficKpiDomains()
			}
			ui.Row(c.Key("insights-traffic-kpi-row")).Gap(10).Shrink(0).Children(func() {
				a.renderKPICard(c, p, cat.InsightsTrafficKpiTotal(), formatBytesCompact(grandTotal), nil)
				a.renderKPICard(c, p, cat.InsightsTrafficKpiDownload(), formatBytesCompact(totalDL), &p.accent)
				a.renderKPICard(c, p, cat.InsightsTrafficKpiUpload(), formatBytesCompact(totalUL), &p.green)
				a.renderKPICard(c, p, countTitle, fmt.Sprintf("%d", len(allRows)), nil)
			})

			// 2. Main Ranked Traffic Table Card
			ui.Column(c.Key("insights-traffic-table-card")).
				Grow(1).FillWidth().MinHeight(0).
				Padding(14, 16, 14, 16).Radius(dsRadiusLG).
				Background(p.card).Border(1, p.cardBorder()).Shadow(p.cardShadow()).
				Gap(10).
				Children(func() {
					// Toolbar: Dimension Switcher + Count | Search Field
					ui.Row(c.Key("insights-traffic-toolbar")).
						AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(10).Wrap().Shrink(0).
						Children(func() {
							ui.Row(c).AlignItems(ui.Center).Gap(10).Shrink(0).Children(func() {
								dimOpts := []segmentedOption{
									{Label: cat.InsightsTrafficDimApps(), A11yLabel: "insights-traffic-dim-apps"},
									{Label: cat.InsightsTrafficDimDomains(), A11yLabel: "insights-traffic-dim-domains"},
								}
								if compactSegmentedOptions(c.Key("insights-traffic-dim-ctrl"), p, &a.insightsTrafficDim, dimOpts) {
									a.insightsTrafficScroll.Y = 0
								}

								countText := cat.InsightsTrafficCount(len(allRows))
								if strings.TrimSpace(a.insightsTrafficSearch) != "" {
									countText = cat.InsightsTrafficFilteredCount(len(rows), len(allRows))
								}
								ui.Text(c, countText).FontSize(dsFontCaption).FontFeatures("tnum").TextColor(p.textDim).NoWrap()
							})

							searchPlaceholder := cat.InsightsTrafficSearchAppsPlaceholder()
							if a.insightsTrafficDim == 1 {
								searchPlaceholder = cat.InsightsTrafficSearchDomainsPlaceholder()
							}
							ui.SearchField(c.Key("input-search-insights-traffic"), &a.insightsTrafficSearch).
								Placeholder(searchPlaceholder).
								Label("input-search-insights-traffic").
								Width(228).Height(28).Radius(dsRadiusSM).FontSize(dsFontCaption).
								Background(p.surface)
						})

					// Table Column Header (pinned above scroll viewport)
					isDomain := a.insightsTrafficDim == 1
					nameTitle := cat.InsightsTrafficColApp()
					if isDomain {
						nameTitle = cat.InsightsTrafficColDomain()
					}
					ui.Row(c.Key("insights-traffic-thead")).
						FillWidth().Padding(5, 8, 5, 8).Radius(dsRadiusSM).
						Background(p.surface).AlignItems(ui.Center).Gap(8).Shrink(0).
						Children(func() {
							ui.Text(c, "#").FontSize(dsFontMicro).FontWeight(600).TextColor(p.textDim).Width(22).TextAlign(ui.End).NoWrap()

							ui.Row(c).Grow(1).Shrink(1).MinWidth(100).AlignItems(ui.Center).Children(func() {
								a.renderTrafficSortHeader(c, p, "btn-traffic-sort-name", nameTitle, trafficSortName, false)
							})

							ui.Text(c, cat.InsightsTrafficColLane()).FontSize(dsFontMicro).FontWeight(600).TextColor(p.textDim).Width(88).NoWrap()
							ui.Text(c, cat.InsightsTrafficColShare()).FontSize(dsFontMicro).FontWeight(600).TextColor(p.textDim).Width(84).NoWrap()

							ui.Row(c).Width(66).Shrink(0).Justify(ui.End).Children(func() {
								a.renderTrafficSortHeader(c, p, "btn-traffic-sort-dl", cat.InsightsTrafficColDownload(), trafficSortDownload, true)
							})
							ui.Row(c).Width(66).Shrink(0).Justify(ui.End).Children(func() {
								a.renderTrafficSortHeader(c, p, "btn-traffic-sort-ul", cat.InsightsTrafficColUpload(), trafficSortUpload, true)
							})
							ui.Row(c).Width(72).Shrink(0).Justify(ui.End).Children(func() {
								a.renderTrafficSortHeader(c, p, "btn-traffic-sort-total", cat.InsightsTrafficColTotal(), trafficSortTotal, true)
							})

							if isDomain {
								ui.Text(c, cat.InsightsTrafficColAction()).FontSize(dsFontMicro).FontWeight(600).TextColor(p.textDim).Width(66).TextAlign(ui.End).NoWrap()
							}
						})

					// Empty / Search-Empty States
					if len(allRows) == 0 {
						emptyText := cat.InsightsTrafficEmptyApps()
						if isDomain {
							emptyText = cat.InsightsTrafficEmptyDomains()
						}
						ui.Column(c).Grow(1).Fill().AlignItems(ui.Center).Justify(ui.Center).Padding(36, 16, 36, 16).Children(func() {
							ui.Text(c, emptyText).FontSize(dsFontBody).TextColor(p.textDim)
						})
						return
					}
					if len(rows) == 0 {
						ui.Column(c).Grow(1).Fill().AlignItems(ui.Center).Justify(ui.Center).Gap(8).Padding(36, 16, 36, 16).Children(func() {
							ui.Text(c, cat.InsightsTrafficSearchEmpty()).FontSize(dsFontBody).TextColor(p.textDim)
							btnClear := dashboardLinkButton(c.Key("btn-traffic-clear-search"), p, "btn-traffic-clear-search", cat.InsightsTrafficClearSearch())
							if btnClear.Clicked() {
								a.insightsTrafficSearch = ""
							}
						})
						return
					}

					// Scrollable Rows
					ui.Scroll(c.Key("insights-traffic-scroll")).
						TrackScroll(&a.insightsTrafficScroll).
						Grow(1).Fill().MinHeight(0).
						Children(func() {
							ui.Column(c).FillWidth().Children(func() {
								for idx, row := range rows {
									a.renderInsightsTrafficRow(c, p, idx, len(rows), row, maxRowTotal, grandTotal)
								}
							})
						})
				})
		})
}

func (a *app) renderTrafficSortHeader(c *ui.Context, p palette, key, label string, col int, alignEnd bool) {
	active := a.insightsTrafficSortCol == col
	text := label
	fg := p.textDim
	if active {
		fg = p.text
		if a.insightsTrafficSortAsc {
			text = label + " ▴"
		} else {
			text = label + " ▾"
		}
	}

	btn := ui.ButtonBase(c.Key(key)).
		Label(key).
		Padding(1, 4, 1, 4).Radius(dsRadiusXS).
		Background(ui.Transparent)
	if btn.Hovered() {
		btn.Background(p.elevated)
	}
	btn.Children(func() {
		t := ui.Text(c, text).FontSize(dsFontMicro).FontWeight(600).TextColor(fg).NoWrap()
		if alignEnd {
			t.TextAlign(ui.End)
		}
	})
	if btn.Clicked() {
		a.toggleTrafficSort(col)
	}
}

func (a *app) renderInsightsTrafficRow(
	c *ui.Context,
	p palette,
	idx int,
	totalRows int,
	row trafficTableRow,
	maxRowTotal uint64,
	grandTotal uint64,
) {
	cat := a.catalog()
	rowKey := "traffic-row-app-" + row.Key
	if row.IsDomain {
		rowKey = "traffic-row-dom-" + row.Key
	}

	dlRatio := float32(row.Download) / float32(maxRowTotal)
	ulRatio := float32(row.Upload) / float32(maxRowTotal)
	pctLabel := formatTrafficSharePct(row.Total, grandTotal)

	el := ui.Row(c.Key(rowKey)).
		FillWidth().Padding(8, 8, 8, 8).Gap(8).AlignItems(ui.Center).
		Radius(dsRadiusXS)
	if idx < totalRows-1 {
		el.BorderWidth(0, 0, 1, 0).BorderColor(p.borderSubtle.Alpha(0.55))
	}

	el.Children(func() {
		// Col 1: Rank
		ui.Text(c, fmt.Sprintf("%d", idx+1)).
			Font("monospace").FontSize(dsFontCaption).FontFeatures("tnum").
			TextColor(p.textDim).Width(22).TextAlign(ui.End).NoWrap()

		// Col 2: App or Domain identity
		if row.IsDomain {
			ui.Row(c).Grow(1).Shrink(1).MinWidth(100).AlignItems(ui.Center).Tooltip(row.DisplayName).Children(func() {
				ui.Text(c, row.DisplayName).Font("monospace").FontSize(dsFontBody).FontWeight(500).
					TextColor(p.text).SingleLine().Ellipsis("…").Shrink(1).MinWidth(0)
			})
		} else {
			ui.Row(c).Grow(1).Shrink(1).MinWidth(100).AlignItems(ui.Center).Gap(8).Children(func() {
				renderDashboardAppBadge(c, p, row.Key, row.DisplayName, 1.0)
				ui.Text(c, row.DisplayName).FontSize(dsFontBody).FontWeight(600).
					TextColor(p.text).SingleLine().Ellipsis("…").Shrink(1).MinWidth(0)
				if row.ActiveConns > 0 {
					ui.Row(c).AlignItems(ui.Center).Gap(4).Shrink(0).Children(func() {
						statusDot(c, p.green)
						ui.Text(c, cat.InsightsTrafficActiveConns(int(row.ActiveConns))).
							FontSize(dsFontMicro).FontFeatures("tnum").TextColor(p.textDim).NoWrap()
					})
				}
			})
		}

		// Col 3: Primary Lane badge
		ui.Row(c).Width(88).Shrink(0).AlignItems(ui.Center).Children(func() {
			ui.Row(c).Padding(2, 6, 2, 6).Radius(dsRadiusXS).Background(p.elevated).
				Tooltip(row.LaneLabel).
				Children(func() {
					ui.Text(c, row.LaneLabel).FontSize(dsFontMicro).TextColor(p.textMuted).
						SingleLine().Ellipsis("…")
				})
		})

		// Col 4: Dual DL/UL Share bar + percentage
		ui.Row(c).Width(84).Shrink(0).AlignItems(ui.Center).Gap(4).Children(func() {
			trackCol := p.elevated
			accentCol := p.accent
			greenCol := p.green
			ui.Box(c).Width(44).Height(5).Shrink(0).Draw(func(pt *ui.Painter, bounds ui.Rect) {
				pt.Fill(bounds, trackCol, 2.5)
				dlW := bounds.W * dlRatio
				ulW := bounds.W * ulRatio
				if dlW > 0 {
					if dlW < 2 {
						dlW = 2
					}
					pt.Fill(ui.Rect{X: bounds.X, Y: bounds.Y, W: dlW, H: bounds.H}, accentCol, 2.5)
				}
				if ulW > 0 {
					startX := bounds.X + dlW
					rem := bounds.W - dlW
					if ulW > rem {
						ulW = rem
					}
					if ulW > 0 {
						pt.Fill(ui.Rect{X: startX, Y: bounds.Y, W: ulW, H: bounds.H}, greenCol, 2.5)
					}
				}
			})
			ui.Text(c, pctLabel).Font("monospace").FontSize(dsFontMicro).FontFeatures("tnum").
				TextColor(p.textDim).Width(36).TextAlign(ui.End).NoWrap()
		})

		// Col 5: Download
		dlCol := p.textDim
		if row.Download > 0 {
			dlCol = p.accentText
		}
		ui.Text(c, formatBytesCompact(row.Download)).
			Font("monospace").FontSize(dsFontCaption).FontFeatures("tnum").
			TextColor(dlCol).Width(66).TextAlign(ui.End).NoWrap()

		// Col 6: Upload
		ulCol := p.textDim
		if row.Upload > 0 {
			ulCol = p.greenText
		}
		ui.Text(c, formatBytesCompact(row.Upload)).
			Font("monospace").FontSize(dsFontCaption).FontFeatures("tnum").
			TextColor(ulCol).Width(66).TextAlign(ui.End).NoWrap()

		// Col 7: Total
		ui.Text(c, formatBytesCompact(row.Total)).
			Font("monospace").FontSize(dsFontBody).FontWeight(700).FontFeatures("tnum").
			TextColor(p.text).Width(72).TextAlign(ui.End).NoWrap()

		// Col 8: Domain-only one-click Create Routing Rule button
		if row.IsDomain {
			dom := row.Key
			ui.Row(c).Width(66).Shrink(0).AlignItems(ui.Center).Justify(ui.End).Children(func() {
				btnRule := ui.ButtonBase(c.Key("btn-traffic-create-rule-" + dom)).
					Label("btn-traffic-create-rule-" + dom).
					Padding(3, 6, 3, 6).Radius(dsRadiusXS).
					Background(ui.Transparent).
					Tooltip(cat.InsightsTrafficCreateRuleTooltip(dom))
				if btnRule.Pressed() {
					btnRule.Background(p.accentBg)
				} else if btnRule.Hovered() {
					btnRule.Background(p.accentBg)
				}
				btnRule.Children(func() {
					ui.Text(c, cat.InsightsTrafficCreateRule()).FontSize(dsFontMicro).FontWeight(600).TextColor(p.accentText).NoWrap()
				})
				if btnRule.Clicked() {
					a.openCreateRuleDialogWithTarget(dom, "")
				}
			})
		}
	})
}

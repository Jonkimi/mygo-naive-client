//go:build mygo_v0_legacy

package app

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"naive-client/internal/telemetry"
	"naive-client/locales"
)

const (
	connsSortRate = iota
	connsSortTraffic
	connsSortDuration
	connsSortApp
	connsSortTarget
)

const maxDisplayedActiveConns = 200

type activeConnRow struct {
	ID            uint64
	Network       string
	AppRaw        string
	AppDisplay    string
	Target        string
	TargetDisplay string
	Port          uint16
	LaneID        string
	LaneLabel     string
	OutboundLabel string
	StartedAt     time.Time
	Age           time.Duration
	Download      uint64
	Upload        uint64
	Total         uint64
	DownloadBps   float64
	UploadBps     float64
	TotalBps      float64
	CanClose      bool
}

func (a *app) currentActiveConnsSnapshot() ([]telemetry.ActiveConnSnapshot, time.Time) {
	if a.insightsConnsPaused {
		return a.insightsConnsFrozen, a.insightsConnsFrozenAt
	}
	if a.traffic == nil {
		return nil, time.Now()
	}
	return a.traffic.ActiveConnsSnapshot(), time.Now()
}

func (a *app) toggleInsightsConnsPause() {
	if a.insightsConnsPaused {
		a.insightsConnsPaused = false
		a.insightsConnsFrozen = nil
		return
	}
	if a.traffic != nil {
		a.insightsConnsFrozen = a.traffic.ActiveConnsSnapshot()
	} else {
		a.insightsConnsFrozen = nil
	}
	a.insightsConnsFrozenAt = time.Now()
	a.insightsConnsPaused = true
}

func (a *app) closeSingleActiveConnection(id uint64) {
	if a.traffic != nil {
		a.traffic.CloseActiveConn(id)
	}
	if a.insightsConnsPaused && len(a.insightsConnsFrozen) > 0 {
		next := make([]telemetry.ActiveConnSnapshot, 0, len(a.insightsConnsFrozen))
		for _, s := range a.insightsConnsFrozen {
			if s.ID != id {
				next = append(next, s)
			}
		}
		a.insightsConnsFrozen = next
	}
}

func (a *app) closeAllActiveConnections() {
	if a.traffic != nil {
		a.traffic.CloseAllActiveConns()
	}
	if a.insightsConnsPaused {
		a.insightsConnsFrozen = nil
	}
}

func localizeOutboundLabel(raw string, cat locales.Messages) string {
	s := strings.TrimSpace(raw)
	switch strings.ToLower(s) {
	case "":
		return ""
	case "direct":
		return cat.DashboardLaneDirect()
	case "warp":
		return cat.DashboardLaneWarp()
	case "tailscale", "tailscale-host":
		return cat.DashboardLaneTailnet()
	default:
		return s
	}
}

func formatConnTargetPort(target string, port uint16) string {
	t := strings.TrimSpace(target)
	if t == "" {
		return "—"
	}
	if port == 0 {
		return t
	}
	if strings.Contains(t, ":") {
		return fmt.Sprintf("[%s]:%d", t, port)
	}
	return fmt.Sprintf("%s:%d", t, port)
}

func formatConnAge(d time.Duration) string {
	if d < time.Second {
		return "<1s"
	}
	sec := int64(d / time.Second)
	if sec < 60 {
		return fmt.Sprintf("%ds", sec)
	}
	min := sec / 60
	remSec := sec % 60
	if min < 60 {
		return fmt.Sprintf("%dm%02ds", min, remSec)
	}
	hr := min / 60
	remMin := min % 60
	if hr < 24 {
		return fmt.Sprintf("%dh%02dm", hr, remMin)
	}
	days := hr / 24
	remHr := hr % 24
	return fmt.Sprintf("%dd%dh", days, remHr)
}

func (a *app) buildActiveConnRows(snaps []telemetry.ActiveConnSnapshot, now time.Time) []activeConnRow {
	cat := a.catalog()
	rows := make([]activeConnRow, 0, len(snaps))
	for _, s := range snaps {
		age := now.Sub(s.StartedAt)
		if age < 0 {
			age = 0
		}
		rows = append(rows, activeConnRow{
			ID:            s.ID,
			Network:       s.Network,
			AppRaw:        s.AppName,
			AppDisplay:    a.dashboardAppDisplayName(s.AppName),
			Target:        s.Target,
			TargetDisplay: formatConnTargetPort(s.Target, s.Port),
			Port:          s.Port,
			LaneID:        s.LaneID,
			LaneLabel:     a.dashboardLaneLabelByID(s.LaneID),
			OutboundLabel: localizeOutboundLabel(s.OutboundLabel, cat),
			StartedAt:     s.StartedAt,
			Age:           age,
			Download:      s.Download,
			Upload:        s.Upload,
			Total:         s.Download + s.Upload,
			DownloadBps:   s.DownloadBps,
			UploadBps:     s.UploadBps,
			TotalBps:      s.DownloadBps + s.UploadBps,
			CanClose:      s.CanClose,
		})
	}
	return rows
}

func filterAndSortActiveConns(rows []activeConnRow, netFilter int, query string, sortCol int, sortAsc bool) []activeConnRow {
	q := strings.ToLower(strings.TrimSpace(query))
	out := make([]activeConnRow, 0, len(rows))
	for _, r := range rows {
		if netFilter == 1 && r.Network != "tcp" {
			continue
		}
		if netFilter == 2 && r.Network != "udp" {
			continue
		}
		if q != "" {
			if !strings.Contains(strings.ToLower(r.AppDisplay), q) &&
				!strings.Contains(strings.ToLower(r.AppRaw), q) &&
				!strings.Contains(strings.ToLower(r.TargetDisplay), q) &&
				!strings.Contains(strings.ToLower(r.LaneLabel), q) &&
				!strings.Contains(strings.ToLower(r.OutboundLabel), q) {
				continue
			}
		}
		out = append(out, r)
	}

	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		var cmp int
		switch sortCol {
		case connsSortTraffic:
			if a.Total != b.Total {
				if a.Total < b.Total {
					cmp = -1
				} else {
					cmp = 1
				}
			}
		case connsSortDuration:
			if a.Age != b.Age {
				if a.Age < b.Age {
					cmp = -1
				} else {
					cmp = 1
				}
			}
		case connsSortApp:
			na, nb := strings.ToLower(a.AppDisplay), strings.ToLower(b.AppDisplay)
			if na != nb {
				if na < nb {
					cmp = -1
				} else {
					cmp = 1
				}
			}
		case connsSortTarget:
			ta, tb := strings.ToLower(a.TargetDisplay), strings.ToLower(b.TargetDisplay)
			if ta != tb {
				if ta < tb {
					cmp = -1
				} else {
					cmp = 1
				}
			}
		default: // connsSortRate
			if a.TotalBps != b.TotalBps {
				if a.TotalBps < b.TotalBps {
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
		return a.ID > b.ID
	})
	return out
}

func (a *app) toggleConnsSort(col int) {
	if a.insightsConnsSortCol == col {
		a.insightsConnsSortAsc = !a.insightsConnsSortAsc
	} else {
		a.insightsConnsSortCol = col
		a.insightsConnsSortAsc = col == connsSortApp || col == connsSortTarget
	}
	a.insightsConnsScroll.Y = 0
}

func (a *app) renderInsightsConnectionsView(c *ui.Context, p palette, snaps []telemetry.ActiveConnSnapshot, now time.Time) {
	cat := a.catalog()
	allRows := a.buildActiveConnRows(snaps, now)
	rows := filterAndSortActiveConns(allRows, a.insightsConnsNetFilter, a.insightsConnsSearch, a.insightsConnsSortCol, a.insightsConnsSortAsc)

	var totalDLBps, totalULBps float64
	var totalBytes uint64
	for _, r := range allRows {
		totalDLBps += r.DownloadBps
		totalULBps += r.UploadBps
		totalBytes += r.Total
	}

	displayRows := rows
	if len(displayRows) > maxDisplayedActiveConns {
		displayRows = displayRows[:maxDisplayedActiveConns]
	}

	ui.Column(c.Key("insights-conns-body")).
		Grow(1).Fill().MinHeight(0).
		Padding(14, 18, 18, 18).Gap(12).
		Children(func() {
			// 1. KPI Summary Strip
			ui.Row(c.Key("insights-conns-kpi-row")).Gap(10).Shrink(0).Children(func() {
				a.renderKPICard(c, p, cat.InsightsConnsKpiActive(), fmt.Sprintf("%d", len(allRows)), nil)
				a.renderKPICard(c, p, cat.InsightsConnsKpiDownloadRate(), formatRateCompact(totalDLBps), &p.accent)
				a.renderKPICard(c, p, cat.InsightsConnsKpiUploadRate(), formatRateCompact(totalULBps), &p.green)
				a.renderKPICard(c, p, cat.InsightsConnsKpiVolume(), formatBytesCompact(totalBytes), nil)
			})

			// 2. Active Connections Table Card
			ui.Column(c.Key("insights-conns-table-card")).
				Grow(1).FillWidth().MinHeight(0).
				Padding(14, 16, 14, 16).Radius(dsRadiusLG).
				Background(p.card).Border(1, p.cardBorder()).Shadow(p.cardShadow()).
				Gap(10).
				Children(func() {
					// Toolbar: Network Filter + Count | Search Field
					ui.Row(c.Key("insights-conns-toolbar")).
						AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(10).Wrap().Shrink(0).
						Children(func() {
							ui.Row(c).AlignItems(ui.Center).Gap(10).Shrink(0).Children(func() {
								netOpts := []segmentedOption{
									{Label: cat.InsightsConnsNetAll(), A11yLabel: "insights-conns-net-all"},
									{Label: "TCP", A11yLabel: "insights-conns-net-tcp"},
									{Label: "UDP", A11yLabel: "insights-conns-net-udp"},
								}
								if compactSegmentedOptions(c.Key("insights-conns-net-ctrl"), p, &a.insightsConnsNetFilter, netOpts) {
									a.insightsConnsScroll.Y = 0
								}

								countText := cat.InsightsTrafficCount(len(allRows))
								if a.insightsConnsNetFilter != 0 || strings.TrimSpace(a.insightsConnsSearch) != "" {
									countText = cat.InsightsTrafficFilteredCount(len(rows), len(allRows))
								}
								ui.Text(c, countText).FontSize(dsFontCaption).FontFeatures("tnum").TextColor(p.textDim).NoWrap()
							})

							ui.SearchField(c.Key("input-search-insights-conns"), &a.insightsConnsSearch).
								Placeholder(cat.InsightsConnsSearchPlaceholder()).
								Label("input-search-insights-conns").
								Width(238).Height(28).Radius(dsRadiusSM).FontSize(dsFontCaption).
								Background(p.surface)
						})

					// Pinned Table Header
					ui.Row(c.Key("insights-conns-thead")).
						FillWidth().Padding(5, 8, 5, 8).Radius(dsRadiusSM).
						Background(p.surface).AlignItems(ui.Center).Gap(6).Shrink(0).
						Children(func() {
							ui.Row(c).Width(96).Shrink(0).AlignItems(ui.Center).Children(func() {
								a.renderConnsSortHeader(c, p, "btn-conns-sort-app", cat.InsightsConnsColApp(), connsSortApp, false)
							})
							ui.Row(c).Grow(1).Shrink(1).MinWidth(105).AlignItems(ui.Center).Children(func() {
								a.renderConnsSortHeader(c, p, "btn-conns-sort-target", cat.InsightsConnsColTarget(), connsSortTarget, false)
							})
							ui.Text(c, cat.InsightsConnsColRoute()).FontSize(dsFontMicro).FontWeight(600).TextColor(p.textDim).Width(136).NoWrap()
							ui.Row(c).Width(78).Shrink(0).Justify(ui.End).Children(func() {
								a.renderConnsSortHeader(c, p, "btn-conns-sort-rate", cat.InsightsConnsColRate(), connsSortRate, true)
							})
							ui.Row(c).Width(68).Shrink(0).Justify(ui.End).Children(func() {
								a.renderConnsSortHeader(c, p, "btn-conns-sort-traffic", cat.InsightsConnsColTraffic(), connsSortTraffic, true)
							})
							ui.Row(c).Width(44).Shrink(0).Justify(ui.End).Children(func() {
								a.renderConnsSortHeader(c, p, "btn-conns-sort-duration", cat.InsightsConnsColDuration(), connsSortDuration, true)
							})
							ui.Text(c, cat.InsightsConnsColAction()).FontSize(dsFontMicro).FontWeight(600).TextColor(p.textDim).Width(60).TextAlign(ui.End).NoWrap()
						})

					// Empty / Search-Empty States
					if len(allRows) == 0 {
						ui.Column(c).Grow(1).Fill().AlignItems(ui.Center).Justify(ui.Center).Padding(36, 16, 36, 16).Children(func() {
							ui.Text(c, cat.InsightsConnsEmpty()).FontSize(dsFontBody).TextColor(p.textDim)
						})
						return
					}
					if len(rows) == 0 {
						ui.Column(c).Grow(1).Fill().AlignItems(ui.Center).Justify(ui.Center).Gap(8).Padding(36, 16, 36, 16).Children(func() {
							ui.Text(c, cat.InsightsConnsSearchEmpty()).FontSize(dsFontBody).TextColor(p.textDim)
							btnClear := dashboardLinkButton(c.Key("btn-conns-clear-search"), p, "btn-conns-clear-search", cat.InsightsTrafficClearSearch())
							if btnClear.Clicked() {
								a.insightsConnsSearch = ""
								a.insightsConnsNetFilter = 0
							}
						})
						return
					}

					// Scrollable Rows
					ui.Scroll(c.Key("insights-conns-scroll")).
						TrackScroll(&a.insightsConnsScroll).
						Grow(1).Fill().MinHeight(0).
						Children(func() {
							ui.Column(c).FillWidth().Children(func() {
								for idx, row := range displayRows {
									a.renderInsightsConnRow(c, p, idx, len(displayRows), row)
								}
								if len(rows) > len(displayRows) {
									ui.Row(c).FillWidth().Justify(ui.Center).Padding(8, 6, 4, 6).Children(func() {
										ui.Text(c, cat.InsightsConnsOverflowHint(len(displayRows), len(rows))).
											FontSize(dsFontMicro).FontFeatures("tnum").TextColor(p.textDim)
									})
								}
							})
						})
				})
		})
}

func (a *app) renderConnsSortHeader(c *ui.Context, p palette, key, label string, col int, alignEnd bool) {
	active := a.insightsConnsSortCol == col
	text := label
	fg := p.textDim
	if active {
		fg = p.text
		if a.insightsConnsSortAsc {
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
		a.toggleConnsSort(col)
	}
}

func (a *app) renderInsightsConnRow(c *ui.Context, p palette, idx, totalRows int, row activeConnRow) {
	cat := a.catalog()
	idStr := strconv.FormatUint(row.ID, 10)

	el := ui.Row(c.Key("conn-row-" + idStr)).
		FillWidth().Height(46).Padding(0, 8, 0, 8).Gap(6).AlignItems(ui.Center).
		Radius(dsRadiusXS)
	if idx < totalRows-1 {
		el.BorderWidth(0, 0, 1, 0).BorderColor(p.borderSubtle.Alpha(0.55))
	}

	el.Children(func() {
		// Col 1: App icon + name
		ui.Row(c).Width(96).Shrink(0).AlignItems(ui.Center).Gap(6).Tooltip(row.AppDisplay).Children(func() {
			renderDashboardAppBadge(c, p, row.AppRaw, row.AppDisplay, 1.0)
			ui.Text(c, row.AppDisplay).FontSize(dsFontCaption).FontWeight(600).
				TextColor(p.text).SingleLine().Ellipsis("…").Shrink(1).MinWidth(0)
		})

		// Col 2: Target domain/IP:port + TCP/UDP micro badge
		ui.Row(c).Grow(1).Shrink(1).MinWidth(105).AlignItems(ui.Center).Gap(5).Tooltip(row.TargetDisplay).Children(func() {
			ui.Text(c, row.TargetDisplay).Font("monospace").FontSize(dsFontCaption).FontWeight(500).
				TextColor(p.text).SingleLine().Ellipsis("…").Shrink(1).MinWidth(0)
			netUpper := strings.ToUpper(row.Network)
			netBg := p.elevated
			netFg := p.textDim
			if row.Network == "udp" {
				netBg = p.amberBg
				netFg = p.amberText
			}
			ui.Row(c).Padding(1, 4, 1, 4).Radius(dsRadiusXS).Background(netBg).Shrink(0).Children(func() {
				ui.Text(c, netUpper).Font("monospace").FontSize(9).FontWeight(600).TextColor(netFg).NoWrap()
			})
		})

		// Col 3: Route / Outbound (2 lines: Lane + Exit Node)
		routeTip := row.LaneLabel
		if row.OutboundLabel != "" && row.OutboundLabel != row.LaneLabel {
			routeTip = row.LaneLabel + " → " + row.OutboundLabel
		}
		ui.Column(c).Width(136).Shrink(0).Gap(1).Tooltip(routeTip).Children(func() {
			ui.Text(c, row.LaneLabel).FontSize(dsFontMicro).FontWeight(600).TextColor(p.textMuted).
				SingleLine().Ellipsis("…")
			if row.OutboundLabel != "" && row.OutboundLabel != row.LaneLabel {
				obCol := p.textDim
				if strings.Contains(row.OutboundLabel, "WARP") {
					obCol = p.amberText
				}
				ui.Text(c, "→ "+row.OutboundLabel).Font("monospace").FontSize(dsFontMicro).TextColor(obCol).
					SingleLine().Ellipsis("…")
			}
		})

		// Col 4: Live Download / Upload rate
		ui.Column(c).Width(78).Shrink(0).AlignItems(ui.End).Gap(1).Children(func() {
			if row.DownloadBps <= 0 && row.UploadBps <= 0 {
				ui.Text(c, "—").Font("monospace").FontSize(dsFontCaption).TextColor(p.textDim.Alpha(0.45)).NoWrap()
			} else {
				if row.DownloadBps > 0 {
					ui.Text(c, "↓"+formatRateCompact(row.DownloadBps)).
						Font("monospace").FontSize(dsFontMicro).FontWeight(600).FontFeatures("tnum").
						TextColor(p.accentText).NoWrap()
				}
				if row.UploadBps > 0 {
					ui.Text(c, "↑"+formatRateCompact(row.UploadBps)).
						Font("monospace").FontSize(dsFontMicro).FontWeight(600).FontFeatures("tnum").
						TextColor(p.greenText).NoWrap()
				}
			}
		})

		// Col 5: Connection session total + DL/UL tooltip
		volTip := fmt.Sprintf("↓ %s / ↑ %s", formatBytesCompact(row.Download), formatBytesCompact(row.Upload))
		ui.Column(c).Width(68).Shrink(0).AlignItems(ui.End).Gap(1).Tooltip(volTip).Children(func() {
			ui.Text(c, formatBytesCompact(row.Total)).
				Font("monospace").FontSize(dsFontCaption).FontWeight(700).FontFeatures("tnum").
				TextColor(p.text).NoWrap()
			ui.Text(c, fmt.Sprintf("↓%s", formatBytesCompact(row.Download))).
				Font("monospace").FontSize(9.5).FontFeatures("tnum").
				TextColor(p.textDim).NoWrap()
		})

		// Col 6: Connection Age
		ui.Text(c, formatConnAge(row.Age)).
			Font("monospace").FontSize(dsFontMicro).FontFeatures("tnum").
			TextColor(p.textDim).Width(44).TextAlign(ui.End).NoWrap()

		// Col 7: Quick Actions (Create Rule + Disconnect)
		ui.Row(c).Width(60).Shrink(0).AlignItems(ui.Center).Justify(ui.End).Gap(4).Children(func() {
			hasTarget := row.Target != ""
			btnRule := quietRowIconButton(c.Key("btn-conn-rule-"+idStr), p, iconNavRouting, "btn-conn-rule-"+idStr, false, !hasTarget).
				Tooltip(cat.InsightsTrafficCreateRuleTooltip(row.Target))
			if hasTarget && btnRule.Clicked() {
				a.openCreateRuleDialogWithTarget(row.Target, "")
			}

			btnClose := quietRowIconButton(c.Key("btn-conn-close-"+idStr), p, iconClose, "btn-conn-close-"+idStr, true, !row.CanClose).
				Tooltip(cat.InsightsConnsActionClose())
			if row.CanClose && btnClose.Clicked() {
				a.closeSingleActiveConnection(row.ID)
			}
		})
	})
}

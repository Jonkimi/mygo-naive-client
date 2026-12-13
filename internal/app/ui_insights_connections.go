package app

import (
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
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
		if a.sig.insightsConnsPaused != nil {
			a.sig.insightsConnsPaused.Set(false)
		}
		bumpRev(a.sig.insightsRev)
		return
	}
	if a.traffic != nil {
		a.insightsConnsFrozen = a.traffic.ActiveConnsSnapshot()
	} else {
		a.insightsConnsFrozen = nil
	}
	a.insightsConnsFrozenAt = time.Now()
	a.insightsConnsPaused = true
	if a.sig.insightsConnsPaused != nil {
		a.sig.insightsConnsPaused.Set(true)
	}
	bumpRev(a.sig.insightsRev)
}

func (a *app) closeSingleActiveConnection(id uint64) {
	if a.traffic != nil {
		a.traffic.CloseActiveConn(id)
	}
	if a.insightsConnsPaused && len(a.insightsConnsFrozen) > 0 {
		next := make([]telemetry.ActiveConnSnapshot, 0, len(a.insightsConnsFrozen))
		for _, snap := range a.insightsConnsFrozen {
			if snap.ID != id {
				next = append(next, snap)
			}
		}
		a.insightsConnsFrozen = next
	}
	bumpRev(a.sig.insightsRev)
}

func (a *app) closeAllActiveConnections() {
	if a.traffic != nil {
		a.traffic.CloseAllActiveConns()
	}
	if a.insightsConnsPaused {
		a.insightsConnsFrozen = nil
	}
	bumpRev(a.sig.insightsRev)
}

func localizeOutboundLabel(raw string, cat locales.Messages) string {
	str := strings.TrimSpace(raw)
	switch strings.ToLower(str) {
	case "":
		return ""
	case "direct":
		return cat.DashboardLaneDirect()
	case "warp":
		return cat.DashboardLaneWarp()
	case "tailscale", "tailscale-host":
		return cat.DashboardLaneTailnet()
	default:
		return str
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
	cat := a.catalogTracked()
	rows := make([]activeConnRow, 0, len(snaps))
	for _, snap := range snaps {
		age := now.Sub(snap.StartedAt)
		if age < 0 {
			age = 0
		}
		rows = append(rows, activeConnRow{
			ID:            snap.ID,
			Network:       snap.Network,
			AppRaw:        snap.AppName,
			AppDisplay:    a.dashboardAppDisplayName(snap.AppName),
			Target:        snap.Target,
			TargetDisplay: formatConnTargetPort(snap.Target, snap.Port),
			Port:          snap.Port,
			LaneID:        snap.LaneID,
			LaneLabel:     a.dashboardLaneLabelByID(snap.LaneID),
			OutboundLabel: localizeOutboundLabel(snap.OutboundLabel, cat),
			StartedAt:     snap.StartedAt,
			Age:           age,
			Download:      snap.Download,
			Upload:        snap.Upload,
			Total:         snap.Download + snap.Upload,
			DownloadBps:   snap.DownloadBps,
			UploadBps:     snap.UploadBps,
			TotalBps:      snap.DownloadBps + snap.UploadBps,
			CanClose:      snap.CanClose,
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
	if a.sig.insightsConnsSortCol != nil {
		a.sig.insightsConnsSortCol.Set(a.insightsConnsSortCol)
	}
	if a.sig.insightsConnsSortAsc != nil {
		a.sig.insightsConnsSortAsc.Set(a.insightsConnsSortAsc)
	}
	if a.insightsConnsScroll != nil {
		a.insightsConnsScroll.ScrollTo(0, 0)
	}
}

type indexedConnRow struct {
	idx int
	row activeConnRow
}

type connsViewSnap struct {
	allCount    int
	filteredLen int
	displayRows []activeConnRow
	byID        map[uint64]indexedConnRow
	totalDLBps  float64
	totalULBps  float64
	totalBytes  uint64
}

func (a *app) renderInsightsConnectionsView(activeConnsMemo *ui.Memo[insightsActiveConnsState]) {
	if a.insightsConnsScroll == nil {
		a.insightsConnsScroll = ui.NewScrollState()
	}

	ui.Watch(a.sig.insightsConnsSearch.Get, func(q, _ string) {
		a.insightsConnsSearch = q
	})

	viewMemo := ui.NewMemoFunc(func() connsViewSnap {
		snap := activeConnsMemo.Get()
		_ = a.sig.routingRules.Get()
		netFilter := a.sig.insightsConnsNetFilter.Get()
		search := a.sig.insightsConnsSearch.Get()
		sortCol := a.sig.insightsConnsSortCol.Get()
		sortAsc := a.sig.insightsConnsSortAsc.Get()

		allRows := a.buildActiveConnRows(snap.snaps, snap.now)
		rows := filterAndSortActiveConns(allRows, netFilter, search, sortCol, sortAsc)

		var totalDLBps, totalULBps float64
		var totalBytes uint64
		for _, r := range allRows {
			totalDLBps += r.DownloadBps
			totalULBps += r.UploadBps
			totalBytes += r.Total
		}

		disp := rows
		if len(disp) > maxDisplayedActiveConns {
			disp = disp[:maxDisplayedActiveConns]
		}
		byID := make(map[uint64]indexedConnRow, len(disp))
		for i, r := range disp {
			byID[r.ID] = indexedConnRow{idx: i, row: r}
		}

		return connsViewSnap{
			allCount:    len(allRows),
			filteredLen: len(rows),
			displayRows: disp,
			byID:        byID,
			totalDLBps:  totalDLBps,
			totalULBps:  totalULBps,
			totalBytes:  totalBytes,
		}
	}, nil)

	displayRowIDsMemo := ui.NewMemoFunc(func() []uint64 {
		rows := viewMemo.Get().displayRows
		ids := make([]uint64, len(rows))
		for i, r := range rows {
			ids[i] = r.ID
		}
		return ids
	}, slices.Equal)

	ui.Column().Key("insights-conns-body").Style(
		s.Grow(1), s.Size(s.Fill, s.Fill), s.MinHeight(0),
		s.Padding(14, 18, 18, 18), s.Gap(12),
	).Children(func() {
		// 1. KPI Summary Strip
		ui.Row().Key("insights-conns-kpi-row").Style(s.Gap(10), s.NoShrink(true)).Children(func() {
			a.renderKPICardReactive(
				func() string { return a.catalogTracked().InsightsConnsKpiActive() },
				func() string { return fmt.Sprintf("%d", viewMemo.Get().allCount) },
				nil,
			)
			a.renderKPICardReactive(
				func() string { return a.catalogTracked().InsightsConnsKpiDownloadRate() },
				func() string { return formatRateCompact(viewMemo.Get().totalDLBps) },
				&pal.accent,
			)
			a.renderKPICardReactive(
				func() string { return a.catalogTracked().InsightsConnsKpiUploadRate() },
				func() string { return formatRateCompact(viewMemo.Get().totalULBps) },
				&pal.green,
			)
			a.renderKPICardReactive(
				func() string { return a.catalogTracked().InsightsConnsKpiVolume() },
				func() string { return formatBytesCompact(viewMemo.Get().totalBytes) },
				nil,
			)
		})

		// 2. Active Connections Table Card
		ui.Column().Key("insights-conns-table-card").Style(
			s.Grow(1), s.Width(s.Fill), s.MinHeight(0),
			s.Padding(14, 16, 14, 16), s.Radius(dsRadiusLG),
			s.Background(pal.card), s.BorderWidth(1), s.BorderColor(pal.cardBorder), s.Shadow(pal.cardShadow()),
			s.Gap(10),
		).Children(func() {
			// Toolbar: Network Filter + Count | Search Field
			ui.Row().Key("insights-conns-toolbar").Style(
				s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(10), s.Wrap(true), s.NoShrink(true),
			).Children(func() {
				ui.Row().Style(s.Align(s.Center), s.Gap(10), s.NoShrink(true)).Children(func() {
					netOpts := []segmentedOption{
						{LabelFn: func() string { return a.catalogTracked().InsightsConnsNetAll() }, A11yLabel: "insights-conns-net-all"},
						{Label: "TCP", A11yLabel: "insights-conns-net-tcp"},
						{Label: "UDP", A11yLabel: "insights-conns-net-udp"},
					}
					compactSegmentedOptions(a.sig.insightsConnsNetFilter, netOpts, func() {
						a.insightsConnsNetFilter = a.sig.insightsConnsNetFilter.Peek()
						if a.insightsConnsScroll != nil {
							a.insightsConnsScroll.ScrollTo(0, 0)
						}
					}).Key("insights-conns-net-ctrl")

					ui.Text(func() string {
						st := viewMemo.Get()
						cat := a.catalogTracked()
						if a.sig.insightsConnsNetFilter.Get() != 0 || strings.TrimSpace(a.sig.insightsConnsSearch.Get()) != "" {
							return cat.InsightsTrafficFilteredCount(st.filteredLen, st.allCount)
						}
						return cat.InsightsTrafficCount(st.allCount)
					}).Style(s.FontSize(dsFontCaption), s.FontFeatures("tnum"), s.TextColor(pal.textDim), s.NoWrap(true))
				})

				ui.SearchField(a.sig.insightsConnsSearch).
					Placeholder(func() string { return a.catalogTracked().InsightsConnsSearchPlaceholder() }).
					Key("input-search-insights-conns").
					Label("input-search-insights-conns").
					Style(s.Width(238), s.Height(28), s.Radius(dsRadiusSM), s.FontSize(dsFontCaption), s.Background(pal.surface))
			})

			// Pinned Table Header
			ui.Row().Key("insights-conns-thead").Style(
				s.Width(s.Fill), s.Padding(5, 8, 5, 8), s.Radius(dsRadiusSM),
				s.Background(pal.surface), s.Align(s.Center), s.Gap(6), s.NoShrink(true),
			).Children(func() {
				ui.Row().Style(s.Width(96), s.NoShrink(true), s.Align(s.Center)).Children(func() {
					a.renderConnsSortHeader("btn-conns-sort-app", func() string { return a.catalogTracked().InsightsConnsColApp() }, connsSortApp, false)
				})
				ui.Row().Style(s.Grow(1), s.Shrink(1), s.MinWidth(105), s.Align(s.Center)).Children(func() {
					a.renderConnsSortHeader("btn-conns-sort-target", func() string { return a.catalogTracked().InsightsConnsColTarget() }, connsSortTarget, false)
				})
				ui.Text(func() string { return a.catalogTracked().InsightsConnsColRoute() }).Style(s.FontSize(dsFontMicro), s.FontWeight(s.Semibold), s.TextColor(pal.textDim), s.Width(136), s.NoWrap(true))
				ui.Row().Style(s.Width(78), s.NoShrink(true), s.Justify(s.End)).Children(func() {
					a.renderConnsSortHeader("btn-conns-sort-rate", func() string { return a.catalogTracked().InsightsConnsColRate() }, connsSortRate, true)
				})
				ui.Row().Style(s.Width(68), s.NoShrink(true), s.Justify(s.End)).Children(func() {
					a.renderConnsSortHeader("btn-conns-sort-traffic", func() string { return a.catalogTracked().InsightsConnsColTraffic() }, connsSortTraffic, true)
				})
				ui.Row().Style(s.Width(44), s.NoShrink(true), s.Justify(s.End)).Children(func() {
					a.renderConnsSortHeader("btn-conns-sort-duration", func() string { return a.catalogTracked().InsightsConnsColDuration() }, connsSortDuration, true)
				})
				ui.Text(func() string { return a.catalogTracked().InsightsConnsColAction() }).Style(s.FontSize(dsFontMicro), s.FontWeight(s.Semibold), s.TextColor(pal.textDim), s.Width(60), s.TextAlign(s.End), s.NoWrap(true))
			})

			// Empty / Search-Empty States
			ui.Show(func() bool { return viewMemo.Get().allCount == 0 }, func() {
				ui.Column().Style(s.Grow(1), s.Size(s.Fill, s.Fill), s.Align(s.Center), s.Justify(s.Center), s.Padding(36, 16, 36, 16)).Children(func() {
					ui.Text(func() string { return a.catalogTracked().InsightsConnsEmpty() }).Style(s.FontSize(dsFontBody), s.TextColor(pal.textDim))
				})
			})

			ui.Show(func() bool {
				st := viewMemo.Get()
				return st.allCount > 0 && st.filteredLen == 0
			}, func() {
				ui.Column().Style(s.Grow(1), s.Size(s.Fill, s.Fill), s.Align(s.Center), s.Justify(s.Center), s.Gap(8), s.Padding(36, 16, 36, 16)).Children(func() {
					ui.Text(func() string { return a.catalogTracked().InsightsConnsSearchEmpty() }).Style(s.FontSize(dsFontBody), s.TextColor(pal.textDim))
					dashboardLinkButton("btn-conns-clear-search", func() string { return a.catalogTracked().InsightsTrafficClearSearch() }).
						Key("btn-conns-clear-search").
						OnClick(func() {
							a.insightsConnsSearch = ""
							a.insightsConnsNetFilter = 0
							a.sig.insightsConnsSearch.Set("")
							a.sig.insightsConnsNetFilter.Set(0)
						})
				})
			})

			// Scrollable Rows
			ui.Show(func() bool { return len(viewMemo.Get().displayRows) > 0 }, func() {
				ui.ScrollView().Key("insights-conns-scroll").
					TrackScroll(a.insightsConnsScroll).
					Style(s.Grow(1), s.Size(s.Fill, s.Fill), s.MinHeight(0)).
					Children(func() {
						ui.Column().Style(s.Width(s.Fill)).Children(func() {
							ui.For(displayRowIDsMemo, func(id uint64) uint64 { return id }, func(connID uint64) {
								a.renderInsightsConnRow(viewMemo, connID)
							})
							ui.Show(func() bool {
								st := viewMemo.Get()
								return st.filteredLen > len(st.displayRows)
							}, func() {
								ui.Row().Style(s.Width(s.Fill), s.Justify(s.Center), s.Padding(8, 6, 4, 6)).Children(func() {
									ui.Text(func() string {
										st := viewMemo.Get()
										return a.catalogTracked().InsightsConnsOverflowHint(len(st.displayRows), st.filteredLen)
									}).Style(s.FontSize(dsFontMicro), s.FontFeatures("tnum"), s.TextColor(pal.textDim))
								})
							})
						})
					})
			})
		})
	})
}

func (a *app) renderConnsSortHeader(key string, labelFn func() string, col int, alignEnd bool) {
	txtStyle := s.Of(
		s.FontSize(dsFontMicro), s.FontWeight(s.Semibold), s.NoWrap(true),
		s.TextColor(func() s.Color {
			if a.sig.insightsConnsSortCol.Get() == col {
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
		OnClick(func() { a.toggleConnsSort(col) }).
		Children(func() {
			ui.Text(func() string {
				lbl := labelFn()
				if a.sig.insightsConnsSortCol.Get() == col {
					if a.sig.insightsConnsSortAsc.Get() {
						return lbl + " ▴"
					}
					return lbl + " ▾"
				}
				return lbl
			}).Style(txtStyle)
		})
}

var styleTableRowDivider = s.Of(
	s.BorderWidth(0, 0, 1, 0),
	s.BorderColor(pal.borderSubtle.Alpha(0.55)),
)

func (a *app) renderInsightsConnRow(viewMemo *ui.Memo[connsViewSnap], connID uint64) {
	initialRow := viewMemo.Peek().byID[connID].row
	idStr := strconv.FormatUint(connID, 10)

	rowMemo := ui.NewMemoFunc(func() (out struct {
		idx       int
		totalRows int
		row       activeConnRow
	}) {
		st := viewMemo.Get()
		out.totalRows = len(st.displayRows)
		if found, ok := st.byID[connID]; ok {
			out.idx = found.idx
			out.row = found.row
		} else {
			out.row = initialRow
		}
		return out
	}, nil)

	ui.Row().Key("conn-row-"+idStr).Style(
		s.Width(s.Fill), s.Height(46), s.Padding(0, 8, 0, 8), s.Gap(6), s.Align(s.Center), s.Radius(dsRadiusXS),
		s.When(func() bool {
			st := rowMemo.Get()
			return st.idx < st.totalRows-1
		}, styleTableRowDivider),
	).Children(func() {
		// Col 1: App icon + name
		ui.Row().Tooltip(func() string { return rowMemo.Get().row.AppDisplay }).
			Style(s.Width(96), s.NoShrink(true), s.Align(s.Center), s.Gap(6)).
			Children(func() {
				renderDashboardAppBadge(initialRow.AppRaw, initialRow.AppDisplay, 1.0)
				ui.Text(func() string { return rowMemo.Get().row.AppDisplay }).Style(
					s.FontSize(dsFontCaption), s.FontWeight(s.Semibold),
					s.TextColor(pal.text), s.SingleLine(true), s.Ellipsis("…"), s.Shrink(1), s.MinWidth(0),
				)
			})

		// Col 2: Target domain/IP:port + TCP/UDP micro badge
		netUpper := strings.ToUpper(initialRow.Network)
		netBg := pal.elevated
		netFg := pal.textDim
		if initialRow.Network == "udp" {
			netBg = pal.amberBg
			netFg = pal.amberText
		}
		ui.Row().Tooltip(initialRow.TargetDisplay).
			Style(s.Grow(1), s.Shrink(1), s.MinWidth(105), s.Align(s.Center), s.Gap(5)).
			Children(func() {
				ui.Text(initialRow.TargetDisplay).Style(
					s.Font("monospace"), s.FontSize(dsFontCaption), s.FontWeight(s.Medium),
					s.TextColor(pal.text), s.SingleLine(true), s.Ellipsis("…"), s.Shrink(1), s.MinWidth(0),
				)
				ui.Row().Style(s.Padding(1, 4, 1, 4), s.Radius(dsRadiusXS), s.Background(netBg), s.NoShrink(true)).Children(func() {
					ui.Text(netUpper).Style(s.Font("monospace"), s.FontSize(9), s.FontWeight(s.Semibold), s.TextColor(netFg), s.NoWrap(true))
				})
			})

		// Col 3: Route / Outbound (2 lines: Lane + Exit Node)
		ui.Column().Tooltip(func() string {
			r := rowMemo.Get().row
			if r.OutboundLabel != "" && r.OutboundLabel != r.LaneLabel {
				return r.LaneLabel + " → " + r.OutboundLabel
			}
			return r.LaneLabel
		}).Style(s.Width(136), s.NoShrink(true), s.Gap(1)).Children(func() {
			ui.Text(func() string { return rowMemo.Get().row.LaneLabel }).Style(
				s.FontSize(dsFontMicro), s.FontWeight(s.Semibold), s.TextColor(pal.textMuted), s.SingleLine(true), s.Ellipsis("…"),
			)
			ui.Show(func() bool {
				r := rowMemo.Get().row
				return r.OutboundLabel != "" && r.OutboundLabel != r.LaneLabel
			}, func() {
				ui.Text(func() string { return "→ " + rowMemo.Get().row.OutboundLabel }).Style(
					s.Font("monospace"), s.FontSize(dsFontMicro),
					s.TextColor(func() s.Color {
						if strings.Contains(rowMemo.Get().row.OutboundLabel, "WARP") {
							return pal.amberText
						}
						return pal.textDim
					}),
					s.SingleLine(true), s.Ellipsis("…"),
				)
			})
		})

		// Col 4: Live Download / Upload rate
		ui.Column().Style(s.Width(78), s.NoShrink(true), s.Align(s.End), s.Gap(1)).Children(func() {
			ui.Show(func() bool {
				r := rowMemo.Get().row
				return r.DownloadBps <= 0 && r.UploadBps <= 0
			}, func() {
				ui.Text("—").Style(s.Font("monospace"), s.FontSize(dsFontCaption), s.TextColor(pal.textDim.Alpha(0.45)), s.NoWrap(true))
			})
			ui.Show(func() bool { return rowMemo.Get().row.DownloadBps > 0 }, func() {
				ui.Text(func() string { return "↓" + formatRateCompact(rowMemo.Get().row.DownloadBps) }).Style(
					s.Font("monospace"), s.FontSize(dsFontMicro), s.FontWeight(s.Semibold), s.FontFeatures("tnum"),
					s.TextColor(pal.accentText), s.NoWrap(true),
				)
			})
			ui.Show(func() bool { return rowMemo.Get().row.UploadBps > 0 }, func() {
				ui.Text(func() string { return "↑" + formatRateCompact(rowMemo.Get().row.UploadBps) }).Style(
					s.Font("monospace"), s.FontSize(dsFontMicro), s.FontWeight(s.Semibold), s.FontFeatures("tnum"),
					s.TextColor(pal.greenText), s.NoWrap(true),
				)
			})
		})

		// Col 5: Connection session total + DL/UL tooltip
		ui.Column().Tooltip(func() string {
			r := rowMemo.Get().row
			return fmt.Sprintf("↓ %s / ↑ %s", formatBytesCompact(r.Download), formatBytesCompact(r.Upload))
		}).Style(s.Width(68), s.NoShrink(true), s.Align(s.End), s.Gap(1)).Children(func() {
			ui.Text(func() string { return formatBytesCompact(rowMemo.Get().row.Total) }).Style(
				s.Font("monospace"), s.FontSize(dsFontCaption), s.FontWeight(s.Bold), s.FontFeatures("tnum"),
				s.TextColor(pal.text), s.NoWrap(true),
			)
			ui.Text(func() string { return fmt.Sprintf("↓%s", formatBytesCompact(rowMemo.Get().row.Download)) }).Style(
				s.Font("monospace"), s.FontSize(9.5), s.FontFeatures("tnum"),
				s.TextColor(pal.textDim), s.NoWrap(true),
			)
		})

		// Col 6: Connection Age
		ui.Text(func() string { return formatConnAge(rowMemo.Get().row.Age) }).Style(
			s.Font("monospace"), s.FontSize(dsFontMicro), s.FontFeatures("tnum"),
			s.TextColor(pal.textDim), s.Width(44), s.TextAlign(s.End), s.NoWrap(true),
		)

		// Col 7: Quick Actions (Create Rule + Disconnect)
		ui.Row().Style(s.Width(60), s.NoShrink(true), s.Align(s.Center), s.Justify(s.End), s.Gap(4)).Children(func() {
			hasTarget := initialRow.Target != ""
			quietRowIconButton(iconNavRouting, "btn-conn-rule-"+idStr, !hasTarget, false).
				Key("btn-conn-rule-" + idStr).
				Tooltip(func() string { return a.catalogTracked().InsightsTrafficCreateRuleTooltip(initialRow.Target) }).
				OnClick(func() {
					if hasTarget {
						a.openCreateRuleDialogWithTarget(initialRow.Target, "")
					}
				})

			canCloseFn := func() bool { return !rowMemo.Get().row.CanClose }
			quietRowIconButtonReactive(iconClose, "btn-conn-close-"+idStr, canCloseFn, nil).
				Key("btn-conn-close-" + idStr).
				Tooltip(func() string { return a.catalogTracked().InsightsConnsActionClose() }).
				OnClick(func() {
					if rowMemo.Peek().row.CanClose {
						a.closeSingleActiveConnection(connID)
					}
				})
		})
	})
}

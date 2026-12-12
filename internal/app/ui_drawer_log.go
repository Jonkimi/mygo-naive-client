package app

import (
	"fmt"
	"math"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"naive-client/internal/config"
	"naive-client/internal/runner"
)

var (
	styleLogDrawerHeader = s.Of(
		s.Align(s.Center),
		s.Justify(s.SpaceBetween),
		s.Gap(8),
		s.Padding(14, 20, 12, 20),
		s.BorderWidth(0, 0, 1, 0),
		s.BorderColor(pal.borderSubtle),
	)
	styleLogDrawerToolbar = s.Of(
		s.Padding(10, 20, 10, 20),
		s.Gap(8),
		s.Background(pal.surface),
		s.BorderWidth(0, 0, 1, 0),
		s.BorderColor(pal.borderSubtle),
	)
	styleLogDrawerBody = s.Of(
		s.Grow(1),
		s.Width(s.Fill),
		s.Height(s.Fill),
		s.MinHeight(0),
		s.Padding(12, 20, 18, 20),
		s.Background(pal.surface),
	)
	styleLogDrawerFrame = s.Of(
		s.Grow(1),
		s.Width(s.Fill),
		s.Height(s.Fill),
		s.MinHeight(0),
		s.Radius(10),
		s.Background(pal.codeBg),
		s.BorderWidth(1),
		s.BorderColor(pal.borderSubtle),
	)
	styleLogDrawerEmpty = s.Of(
		s.Grow(1),
		s.Width(s.Fill),
		s.Height(s.Fill),
		s.Align(s.Center),
		s.Justify(s.Center),
		s.Padding(24),
		s.Gap(8),
	)
	styleLogDrawerScroll = s.Of(
		s.Grow(1),
		s.Width(s.Fill),
		s.Height(s.Fill),
		s.MinHeight(0),
		s.Padding(10, 12, 10, 12),
		s.Gap(3),
	)
	styleLogDrawerLine = s.Of(
		s.Font("monospace"),
		s.FontSize(11),
		s.LineHeight(1.45),
		s.NoShrink(true),
	)
	styleLogLevelPill = s.Of(
		s.Padding(3, 8, 3, 8),
		s.Radius(6),
		s.Hover(s.Background(pal.elevated)),
	)
)

func (a *app) resetLogDrawerState() {
	a.logDrawerLastID = ""
	a.logDrawerSearch = ""
	a.logDrawerLevel = ""
	a.logDrawerPaused = false
	a.logDrawerFrozenEntries = nil
	a.logDrawerFollow = true
	a.logDrawerLastMaxSeq = 0
	if a.sig.logDrawerSearch != nil {
		a.sig.logDrawerSearch.Set("")
	}
	if a.sig.logDrawerLevel != nil {
		a.sig.logDrawerLevel.Set("")
	}
	if a.sig.logDrawerPaused != nil {
		a.sig.logDrawerPaused.Set(false)
	}
	if a.sig.logDrawerFrozenEntries != nil {
		a.sig.logDrawerFrozenEntries.Set(nil)
	}
	if a.sig.logDrawerFollow != nil {
		a.sig.logDrawerFollow.Set(true)
	}
}

func (a *app) dismissLogDrawer() {
	a.activeLogDrawerID = ""
	if a.sig.activeLogDrawerID != nil {
		a.sig.activeLogDrawerID.Set("")
	}
	a.resetLogDrawerState()
}

type logDrawerViewState struct {
	id         string
	svc        config.Service
	svcOK      bool
	name       string
	rt         runner.Status
	unhealthy  bool
	rawEntries []runner.LogEntry
	filtered   []runner.LogEntry
	latestSeq  uint64
}

func (a *app) renderLogDrawer() {
	if a.logDrawerScroll == nil {
		a.logDrawerScroll = ui.NewScrollState()
	}

	ui.Show(func() bool { return a.sig.activeLogDrawerID.Get() != "" }, func() {
		a.renderLogDrawerContent()
	})
}

func (a *app) renderLogDrawerContent() {
	stateMemo := ui.NewMemoFunc(func() logDrawerViewState {
		id := a.sig.activeLogDrawerID.Get()
		if id == "" {
			return logDrawerViewState{}
		}
		_ = a.sig.services.Get()
		_ = a.sig.serviceStatusRev.Get()
		_ = a.sig.telemetryRev.Get()
		_ = a.sig.logStreamRev.Get()

		svc, svcOK := a.findService(id)
		name := id
		var rt runner.Status
		unhealthy := false
		if svcOK {
			if svc.Name != "" {
				name = svc.Name
			}
			if a.mgr != nil {
				rt = a.mgr.StatusOf(svc.ID)
			}
			unhealthy = a.isNodeUnhealthy(svc, rt)
		}

		var rawEntries []runner.LogEntry
		paused := a.sig.logDrawerPaused.Get()
		frozen := a.sig.logDrawerFrozenEntries.Get()
		if paused && frozen != nil {
			rawEntries = frozen
		} else if a.mgr != nil {
			rawEntries = a.mgr.LogsOf(id).Entries()
		}

		level := a.sig.logDrawerLevel.Get()
		search := a.sig.logDrawerSearch.Get()
		filtered := filterLogEntries(rawEntries, level, "", search)

		var latestSeq uint64
		if n := len(rawEntries); n > 0 {
			latestSeq = rawEntries[n-1].Seq
		}

		return logDrawerViewState{
			id:         id,
			svc:        svc,
			svcOK:      svcOK,
			name:       name,
			rt:         rt,
			unhealthy:  unhealthy,
			rawEntries: rawEntries,
			filtered:   filtered,
			latestSeq:  latestSeq,
		}
	}, nil)

	// Keep legacy plain fields synced when user edits search/level in 1.0 signals.
	ui.Watch(a.sig.logDrawerSearch.Get, func(q, _ string) { a.logDrawerSearch = q })

	// Pause auto-tail when the user scrolls up manually.
	ui.Watch(func() bool {
		maxY := a.logDrawerScroll.MaxY()
		y := a.logDrawerScroll.Y()
		return maxY > 0 && y < maxY-12
	}, func(scrolledUp, _ bool) {
		if scrolledUp && a.sig.logDrawerFollow.Peek() {
			a.logDrawerFollow = false
			a.sig.logDrawerFollow.Set(false)
		}
	})

	// Auto-tail to bottom on new log sequence when following and not paused.
	ui.Watch(func() uint64 {
		st := stateMemo.Get()
		follow := a.sig.logDrawerFollow.Get()
		paused := a.sig.logDrawerPaused.Get()
		if !follow || paused || len(st.filtered) == 0 {
			return 0
		}
		return st.latestSeq
	}, func(seq, prev uint64) {
		if seq != 0 && seq != prev {
			a.logDrawerLastMaxSeq = seq
			a.logDrawerScroll.ScrollTo(0, math.MaxFloat32)
		}
	})

	dsDrawerShell(dsDrawerSpec{
		BackdropKey: "drawer-backdrop",
		PanelKey:    "drawer-panel",
		OnDismiss:   a.dismissLogDrawer,
	}, func() {
		a.renderLogDrawerHeader(stateMemo)
		a.renderLogDrawerToolbar(stateMemo)
		a.renderLogDrawerViewport(stateMemo)
	})
}

func (a *app) renderLogDrawerHeader(stateMemo *ui.Memo[logDrawerViewState]) {
	ui.Row().Style(styleLogDrawerHeader).Children(func() {
		// Left: eyebrow (LogDrawerTitle · LIVE · lines) + service dot & name
		ui.Column().Style(styleRuleDrawerTitleCol).Children(func() {
			ui.Row().Style(s.Align(s.Center), s.Gap(6)).Children(func() {
				ui.Text(func() string { return a.catalogTracked().LogDrawerTitle() }).Style(styleDetailEyebrowDim)
				ui.Text("·").Style(styleDetailEyebrowDot)
				ui.Text(func() string {
					cat := a.catalogTracked()
					if a.sig.logDrawerPaused.Get() {
						return cat.LogsStatusPaused()
					}
					return cat.LogsStatusLive()
				}).Style(styleDetailEyebrowStatus, s.TextColor(func() s.Color {
					if a.sig.logDrawerPaused.Get() {
						return pal.amberText
					}
					return pal.greenText
				}))
				ui.Text("·").Style(styleDetailEyebrowDot)
				ui.Text(func() string {
					st := stateMemo.Get()
					return a.catalogTracked().LogsLineCount(len(st.filtered), len(st.rawEntries))
				}).Style(s.FontSize(11), s.FontFeatures("tnum"), s.TextColor(pal.textDim), s.NoWrap(true))
			})

			ui.Row().Style(styleRuleDrawerTitleRow).Children(func() {
				ui.Show(func() bool { return stateMemo.Get().svcOK }, func() {
					renderServiceStatusDotReactive(
						func() runner.Status { return stateMemo.Get().rt },
						func() bool { return stateMemo.Get().unhealthy },
					)
				}, func() {
					statusDot(pal.textDim)
				})
				ui.Text(func() string { return stateMemo.Get().name }).Style(styleRuleDrawerTitleText)
			})
		})

		// Right: Pause/Resume, Details, Full View | Copy, Clear, Close
		ui.Row().Style(s.Align(s.Center), s.Gap(2), s.NoShrink(true)).Children(func() {
			pauseLabel := func() string {
				cat := a.catalogTracked()
				if a.sig.logDrawerPaused.Get() {
					return cat.LogsActionResume()
				}
				return cat.LogsActionPause()
			}
			quietRowIconButtonReactive(
				func() *ui.SVG {
					if a.sig.logDrawerPaused.Get() {
						return iconPlay
					}
					return iconStop
				},
				pauseLabel,
				nil,
				a.sig.logDrawerPaused.Get,
			).Key("btn-drawer-pause").Tooltip(pauseLabel).OnClick(func() {
				if a.sig.logDrawerPaused.Peek() {
					a.logDrawerPaused = false
					a.logDrawerFrozenEntries = nil
					a.logDrawerFollow = true
					a.sig.logDrawerPaused.Set(false)
					a.sig.logDrawerFrozenEntries.Set(nil)
					a.sig.logDrawerFollow.Set(true)
					a.logDrawerScroll.ScrollTo(0, math.MaxFloat32)
				} else {
					var entries []runner.LogEntry
					if a.mgr != nil {
						entries = a.mgr.LogsOf(stateMemo.Peek().id).Entries()
					}
					a.logDrawerFrozenEntries = entries
					a.logDrawerPaused = true
					a.sig.logDrawerFrozenEntries.Set(entries)
					a.sig.logDrawerPaused.Set(true)
				}
			})

			ui.Show(func() bool { return stateMemo.Get().svcOK }, func() {
				quietRowIconButton(iconInfo, func() string { return a.catalogTracked().NodeDrawerTitle() }, false, false).
					Key("btn-drawer-details-from-logs").
					Tooltip(func() string { return a.catalogTracked().NodeDrawerTitle() }).
					OnClick(func() {
						targetID := stateMemo.Peek().svc.ID
						a.dismissLogDrawer()
						a.setActiveNodeDrawerID(targetID)
					})
			})

			quietRowIconButton(iconTerminal, func() string { return a.catalogTracked().LogsOpenFullPage() }, false, false).
				Key("btn-drawer-open-full-logs").
				Tooltip(func() string { return a.catalogTracked().LogsOpenFullPage() }).
				OnClick(func() {
					a.setLogsSelectedNodeID(stateMemo.Peek().id)
					a.setLogsSubTab(1)
					a.dismissLogDrawer()
					a.setActiveTab(TabLogs)
				})

			ui.Box().Style(styleRuleDrawerDivider)

			subtleActionChip(iconCopy, func() string { return a.catalogTracked().BtnCopy() }, func() bool {
				return len(stateMemo.Get().filtered) == 0
			}).
				Key("btn-drawer-copy").
				Label(func() string { return a.catalogTracked().LogCopy() }).
				Tooltip(func() string { return a.catalogTracked().LogDrawerCopyTooltip() }).
				OnClick(func() {
					st := stateMemo.Peek()
					a.writeClipboard(joinLogEntries(st.filtered), a.catalog().CopiedServiceLogs())
				})

			quietRowIconButtonReactive(
				iconTrash,
				func() string { return a.catalogTracked().LogClear() },
				func() bool { return len(stateMemo.Get().rawEntries) == 0 },
				nil,
			).
				Key("btn-drawer-clear").
				Disabled(func() bool { return len(stateMemo.Get().rawEntries) == 0 }).
				DimDisabled(false).
				Tooltip(func() string { return a.catalogTracked().LogClear() }).
				OnClick(func() {
					st := stateMemo.Peek()
					if len(st.rawEntries) == 0 || a.mgr == nil {
						return
					}
					a.mgr.LogsOf(st.id).Clear()
					if a.sig.logDrawerPaused.Peek() {
						a.logDrawerFrozenEntries = []runner.LogEntry{}
						a.sig.logDrawerFrozenEntries.Set([]runner.LogEntry{})
					}
					bumpRev(a.sig.logStreamRev)
				})

			quietRowIconButton(iconClose, func() string { return a.catalogTracked().LogClose() }, false, false).
				Key("btn-drawer-close").
				Tooltip(func() string { return a.catalogTracked().LogClose() }).
				OnClick(a.dismissLogDrawer)
		})
	})
}

func (a *app) renderLogDrawerToolbar(stateMemo *ui.Memo[logDrawerViewState]) {
	levels := []struct {
		key      string
		label    func() string
		activeFg s.Color
		activeBg s.Color
	}{
		{"", func() string { return a.catalogTracked().LogsLevelAll() }, pal.text, pal.elevated},
		{"info", func() string { return a.catalogTracked().LogsLevelInfo() }, pal.accentText, pal.accentBg},
		{"warn", func() string { return a.catalogTracked().LogsLevelWarn() }, pal.amberText, pal.amberBg},
		{"error", func() string { return a.catalogTracked().LogsLevelError() }, pal.redText, pal.redBg},
		{"debug", func() string { return a.catalogTracked().LogsLevelDebug() }, pal.textMuted, pal.elevated},
	}

	ui.Column().Key("drawer-log-toolbar").Style(styleLogDrawerToolbar).Children(func() {
		sf := ui.SearchField(a.sig.logDrawerSearch).Placeholder(func() string { return a.catalogTracked().LogsSearchPlaceholder() })
		sf.Key("drawer-log-search").
			Label(func() string { return a.catalogTracked().LogsSearchPlaceholder() }).
			Style(s.Height(30), s.Radius(8), s.FontSize(12), s.Background(pal.card), s.Width(s.Fill))

		ui.Row().Style(s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(6)).Children(func() {
			ui.Row().Style(s.Align(s.Center), s.Gap(4), s.NoShrink(true)).Children(func() {
				for _, item := range levels {
					lvl := item.key
					activeFg := item.activeFg
					activeBg := item.activeBg
					lblFn := item.label
					btnKey := "btn-drawer-level-" + lvl
					if lvl == "" {
						btnKey = "btn-drawer-level-all"
					}
					ui.ButtonBase().
						Key(btnKey).
						Label(btnKey).
						Style(
							styleLogLevelPill,
							s.Background(func() s.Color {
								if a.sig.logDrawerLevel.Get() == lvl {
									return activeBg
								}
								return s.Transparent
							}),
						).
						OnClick(func() {
							a.logDrawerLevel = lvl
							a.sig.logDrawerLevel.Set(lvl)
						}).
						Children(func() {
							ui.Text(lblFn).Style(
								s.FontSize(11),
								s.FontWeight(s.Semibold),
								s.TextColor(func() s.Color {
									if a.sig.logDrawerLevel.Get() == lvl {
										return activeFg
									}
									return pal.textMuted
								}),
								s.NoWrap(true),
							)
						})
				}
			})

			ui.Show(func() bool {
				return !a.sig.logDrawerFollow.Get() && len(stateMemo.Get().filtered) > 0 && a.logDrawerScroll.MaxY() > 0
			}, func() {
				compactStripButton(
					func() string { return a.catalogTracked().LogJumpToLatest() },
					func() string { return a.catalogTracked().LogJumpToLatest() },
					pal.accentText,
				).Key("btn-drawer-jump-bottom").OnClick(func() {
					a.logDrawerFollow = true
					a.sig.logDrawerFollow.Set(true)
					a.logDrawerScroll.ScrollTo(0, math.MaxFloat32)
				})
			}, func() {
				ui.Show(func() bool { return len(stateMemo.Get().filtered) > 0 }, func() {
					ui.Text(func() string { return a.catalogTracked().LogDrawerSelectionHint() }).
						Style(s.FontSize(10), s.TextColor(pal.textDim), s.NoWrap(true))
				})
			})
		})
	})
}

func (a *app) renderLogDrawerViewport(stateMemo *ui.Memo[logDrawerViewState]) {
	filteredMemo := ui.NewMemoFunc(func() []runner.LogEntry {
		return stateMemo.Get().filtered
	}, func(x, y []runner.LogEntry) bool {
		if len(x) != len(y) {
			return false
		}
		for i := range x {
			if x[i].Seq != y[i].Seq || x[i].Text != y[i].Text {
				return false
			}
		}
		return true
	})

	ui.Column().Key("drawer-log-body").Style(styleLogDrawerBody).Children(func() {
		ui.Column().Key("drawer-log-frame").Style(styleLogDrawerFrame).Children(func() {
			ui.Show(func() bool { return len(stateMemo.Get().rawEntries) == 0 }, func() {
				ui.Column().Style(styleLogDrawerEmpty).Children(func() {
					ui.Icon(iconTerminal).Style(s.Width(20), s.Height(20), s.TextColor(pal.textDim))
					ui.Text(func() string { return a.catalogTracked().LogEmpty() }).
						Style(s.FontSize(12), s.TextColor(pal.textDim), s.TextAlign(s.Center))
				})
			}, func() {
				ui.Show(func() bool { return len(filteredMemo.Get()) == 0 }, func() {
					ui.Column().Style(styleLogDrawerEmpty, s.Gap(10)).Children(func() {
						ui.Text(func() string { return a.catalogTracked().LogsNoMatch() }).
							Style(s.FontSize(12), s.TextColor(pal.textDim), s.TextAlign(s.Center))
						compactStripButton(
							func() string { return a.catalogTracked().ResetFilters() },
							func() string { return a.catalogTracked().ResetFilters() },
							pal.accentText,
						).Key("btn-drawer-log-reset-filter").OnClick(func() {
							a.logDrawerSearch = ""
							a.logDrawerLevel = ""
							a.sig.logDrawerSearch.Set("")
							a.sig.logDrawerLevel.Set("")
						})
					})
				}, func() {
					ui.ScrollView().
						Key("drawer-scroll").
						Selectable().
						TrackScroll(a.logDrawerScroll).
						Style(styleLogDrawerScroll).
						Children(func() {
							ui.For(filteredMemo, func(entry runner.LogEntry) uint64 { return entry.Seq }, func(entry runner.LogEntry) {
								ui.Text(entry.Text).
									Key(fmt.Sprintf("drawer-log-seq-%d", entry.Seq)).
									Style(styleLogDrawerLine, s.TextColor(logLineColor(entry.Text)))
							})
						})
				})
			})
		})
	})
}

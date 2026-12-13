package app

import (
	"fmt"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"naive-client/internal/config"
	"naive-client/internal/runner"
)

type logsPageViewState struct {
	subTab          int
	hasServices     bool
	selectedNodeID  string
	rawEntries      []runner.LogEntry
	filteredEntries []runner.LogEntry
	paused          bool
}

func (a *app) renderLogsPage() {
	// Resolve selected node ID without mutating signals during layout/view.
	effectiveNodeID := ui.NewMemo(func() string {
		services := a.sig.services.Get()
		_ = a.sig.serviceStatusRev.Get()
		cur := a.sig.logsSelectedNodeID.Get()
		if len(services) == 0 {
			return ""
		}
		if cur != "" {
			for _, svc := range services {
				if svc.ID == cur {
					return cur
				}
			}
		}
		if a.mgr != nil {
			for _, svc := range services {
				st := a.mgr.StatusOf(svc.ID)
				if st.State == runner.StateRunning || st.State == runner.StateStarting {
					return svc.ID
				}
			}
		}
		return services[0].ID
	})

	ui.Watch(effectiveNodeID.Get, func(id, _ string) {
		a.logsSelectedNodeID = id
		if a.sig.logsSelectedNodeID.Peek() != id {
			a.sig.logsSelectedNodeID.Set(id)
		}
	})

	ui.Watch(a.sig.logsSearchQuery.Get, func(q, _ string) {
		a.logsSearchQuery = q
	})

	stateMemo := ui.NewMemoFunc(func() logsPageViewState {
		subTab := a.sig.logsSubTab.Get()
		services := a.sig.services.Get()
		selID := effectiveNodeID.Get()
		paused := a.sig.logsPaused.Get()
		frozen := a.sig.logsFrozenLines.Get()
		level := a.sig.logsLevelFilter.Get()
		source := a.sig.logsSourceFilter.Get()
		query := a.sig.logsSearchQuery.Get()
		_ = a.sig.logStreamRev.Get()

		var rawEntries []runner.LogEntry
		if paused && frozen != nil {
			rawEntries = make([]runner.LogEntry, len(frozen))
			for i, line := range frozen {
				rawEntries[i] = runner.LogEntry{Seq: uint64(i + 1), Text: line}
			}
		} else if subTab == 0 {
			if a.gatewayLogs != nil {
				rawEntries = a.gatewayLogs.Entries()
			}
		} else if a.mgr != nil && selID != "" {
			rawEntries = a.mgr.LogsOf(selID).Entries()
		}

		effSource := ""
		if subTab == 0 {
			effSource = source
		}
		filtered := filterLogEntries(rawEntries, level, effSource, query)

		return logsPageViewState{
			subTab:          subTab,
			hasServices:     len(services) > 0,
			selectedNodeID:  selID,
			rawEntries:      rawEntries,
			filteredEntries: filtered,
			paused:          paused,
		}
	}, nil)

	entriesMemo := ui.NewMemoFunc(func() []runner.LogEntry {
		return stateMemo.Get().filteredEntries
	}, nil)

	ui.Column().Key("logs-page").Style(s.Grow(1), s.Size(s.Fill, s.Fill), s.MinHeight(0)).Children(func() {
		// Layer 1: Unified Header (Title + Segmented Sub-Tab + Live Status | Engine Level Select + Actions)
		dsPageHeader("logs-header", true, func() {
			ui.Row().Style(s.Align(s.Center), s.Gap(10), s.Wrap(true), s.MinWidth(0), s.Shrink(1)).Children(func() {
				dsPageTitle(func() string { return a.catalogTracked().LogsPageTitle() })

				segmentedOptions(a.sig.logsSubTab, []segmentedOption{
					{LabelFn: func() string { return a.catalogTracked().LogsTabGateway() }},
					{LabelFn: func() string { return a.catalogTracked().LogsTabNodes() }},
				}, func() {
					a.logsSubTab = a.sig.logsSubTab.Peek()
					a.logsPaused = false
					a.logsFrozenLines = nil
					a.sig.logsPaused.Set(false)
					a.sig.logsFrozenLines.Set(nil)
					if a.logsSubTab == 1 {
						a.ensureSelectedLogNode()
					}
				}).Key("logs-subtab-ctrl")

				ui.Row().Style(s.Align(s.Center), s.Gap(dsSpaceSM)).Children(func() {
					statusDot(func() s.Color {
						if stateMemo.Get().paused {
							return pal.amber
						}
						return pal.green
					})
					ui.Text(func() string {
						cat := a.catalogTracked()
						if stateMemo.Get().paused {
							return cat.LogsStatusPaused()
						}
						return cat.LogsStatusLive()
					}).Style(
						s.FontSize(dsFontBody),
						s.NoWrap(true),
						s.TextColor(func() s.Color {
							if stateMemo.Get().paused {
								return pal.amberText
							}
							return pal.textMuted
						}),
					)
					ui.Text("·").Style(s.FontSize(dsFontBody), s.TextColor(pal.textDim), s.NoWrap(true))
					ui.Text(func() string {
						st := stateMemo.Get()
						return a.catalogTracked().LogsLineCount(len(st.filteredEntries), len(st.rawEntries))
					}).Style(s.FontSize(dsFontBody), s.FontFeatures("tnum"), s.TextColor(pal.textMuted), s.NoWrap(true))
				})
			})
		}, func() {
			// Right header controls: Engine Log Level Select + Pause / Copy / Clear
			ui.Row().Style(s.Align(s.Center), s.NoShrink(true), s.Gap(dsSpaceSM), s.Wrap(true)).Children(func() {
				a.renderLogsEngineLevelSelect()

				pauseLabel := func() string {
					cat := a.catalogTracked()
					if stateMemo.Get().paused {
						return cat.LogsActionResume()
					}
					return cat.LogsActionPause()
				}
				quietToolbarButtonReactive(
					func() *ui.SVG {
						if stateMemo.Get().paused {
							return iconPlay
						}
						return iconStop
					},
					pauseLabel,
					nil,
				).Key("btn-logs-pause").Label(pauseLabel).OnClick(func() {
					a.toggleLogsPause()
				})

				copyDimmed := func() bool { return len(stateMemo.Get().filteredEntries) == 0 }
				quietToolbarButtonReactive(
					iconCopy,
					func() string { return a.catalogTracked().LogCopy() },
					copyDimmed,
				).Key("btn-logs-copy").
					Label(func() string { return a.catalogTracked().LogCopy() }).
					Disabled(copyDimmed).
					DimDisabled(false).
					OnClick(func() {
						st := stateMemo.Peek()
						if len(st.filteredEntries) == 0 {
							return
						}
						a.writeClipboard(joinLogEntries(st.filteredEntries), a.catalog().CopiedServiceLogs())
					})

				clearDimmed := func() bool { return len(stateMemo.Get().rawEntries) == 0 }
				quietToolbarButtonReactive(
					iconTrash,
					func() string { return a.catalogTracked().LogClear() },
					clearDimmed,
				).Key("btn-logs-clear").
					Label(func() string { return a.catalogTracked().LogClear() }).
					Disabled(clearDimmed).
					DimDisabled(false).
					OnClick(func() {
						if len(stateMemo.Peek().rawEntries) == 0 {
							return
						}
						a.clearCurrentLogs()
					})
			})
		})

		// 2. Main Body Container
		ui.Column().Key("logs-body").Style(
			s.Grow(1), s.Size(s.Fill, s.Fill), s.MinHeight(0),
			s.Padding(12, 18, 16, 18), s.Gap(10),
		).Children(func() {
			// Layer 2: Unified Filter Toolbar (Source or Node Select + Search | Level Filter Track)
			a.renderLogsFilterToolbar(effectiveNodeID)

			// Terminal Log Stream Viewport (virtualized & mouse-selectable across lines)
			ui.Column().Key("logs-viewport-frame").Style(
				s.Grow(1), s.Size(s.Fill, s.Fill), s.MinHeight(0),
				s.Radius(8),
				s.Background(pal.codeBg),
				s.BorderWidth(1), s.BorderColor(pal.borderSubtle),
				s.Overflow(s.Clip),
			).Children(func() {
				ui.Show(func() bool {
					st := stateMemo.Get()
					return st.subTab == 1 && !st.hasServices
				}, func() {
					ui.Box().Style(s.Padding(12)).Children(func() {
						ui.Text(func() string { return a.catalogTracked().LogsNoNodes() }).Style(s.FontSize(12), s.TextColor(pal.textDim))
					})
				})

				ui.Show(func() bool {
					st := stateMemo.Get()
					return !(st.subTab == 1 && !st.hasServices) && len(st.rawEntries) == 0
				}, func() {
					ui.Box().Style(s.Padding(12)).Children(func() {
						ui.Text(func() string { return a.catalogTracked().LogsEmpty() }).Style(s.FontSize(12), s.TextColor(pal.textDim))
					})
				})

				ui.Show(func() bool {
					st := stateMemo.Get()
					return !(st.subTab == 1 && !st.hasServices) && len(st.rawEntries) > 0 && len(st.filteredEntries) == 0
				}, func() {
					ui.Box().Style(s.Padding(12)).Children(func() {
						ui.Text(func() string { return a.catalogTracked().LogsNoMatch() }).Style(s.FontSize(12), s.TextColor(pal.textDim))
					})
				})

				ui.Show(func() bool { return len(entriesMemo.Get()) > 0 }, func() {
					ui.List(entriesMemo, func(entry runner.LogEntry) uint64 { return entry.Seq }, func(entry runner.LogEntry, _ ui.ListRow) {
						ui.Text(entry.Text).
							Key(fmt.Sprintf("log-entry-%d", entry.Seq)).
							Style(
								s.Font("monospace"),
								s.FontSize(11),
								s.LineHeight(1.45),
								s.TextColor(logLineColor(entry.Text)),
								s.Padding(0, 0, 3, 0),
							)
					}).
						EstimatedRowHeight(19).
						RowStyle(s.Radius(0)).
						FollowEnd().
						Key("logs-scroll").
						Selectable().
						Style(s.Grow(1), s.Size(s.Fill, s.Fill), s.MinHeight(0), s.Padding(12))
				})
			})
		})
	})
}

func (a *app) renderLogsEngineLevelSelect() {
	levels := []struct {
		key   string
		label func() string
	}{
		{"debug", func() string { return a.catalogTracked().LogsLevelDebug() }},
		{"info", func() string { return a.catalogTracked().LogsLevelInfo() }},
		{"warn", func() string { return a.catalogTracked().LogsLevelWarn() }},
		{"error", func() string { return a.catalogTracked().LogsLevelError() }},
	}

	activeLabel := func() string {
		activeKey := normalizeLogLevel(a.sig.logsEngineLevel.Get())
		for _, item := range levels {
			if item.key == activeKey {
				return item.label()
			}
		}
		return a.catalogTracked().LogsLevelInfo()
	}

	sel := ui.SelectBase(a.sig.logsEngineLevel)
	sel.Trigger.
		Key("select-engine-level").
		Label("select-engine-level").
		Tooltip(func() string { return a.catalogTracked().LogsEngineLevelLabel() }).
		Style(
			s.Height(32), s.Padding(0, 10, 0, 10), s.Radius(8),
			s.Background(pal.card), s.BorderWidth(1), s.BorderColor(pal.border),
			s.Hover(s.Background(pal.cardHover)),
		).
		OnChange(func() {
			a.setLogLevel(a.sig.logsEngineLevel.Peek())
		}).
		Children(func() {
			ui.Row().Style(s.Align(s.Center), s.Gap(6)).Children(func() {
				ui.Text(func() string { return a.catalogTracked().LogsEngineLevelLabel() }).Style(s.FontSize(11), s.TextColor(pal.textDim), s.NoWrap(true))
				ui.Text(activeLabel).Style(s.FontSize(12), s.FontWeight(s.Medium), s.TextColor(pal.text), s.NoWrap(true))
				ui.Icon(iconChevronDown).Style(s.Width(12), s.Height(12), s.TextColor(pal.textMuted))
			})
		})

	sel.Popup(func(panel ui.Element) {
		panel.Style(
			s.Direction(s.Vertical), s.Gap(2), s.MinWidth(136),
			s.Padding(4), s.Radius(dsRadiusLG),
			s.Background(pal.card), s.BorderWidth(1), s.BorderColor(pal.border),
			s.Shadow(pal.popoverShadow()),
		)
		activeKey := normalizeLogLevel(a.sig.logsEngineLevel.Peek())
		for _, item := range levels {
			item := item
			selected := item.key == activeKey
			opt := sel.Item(item.key).
				Label("btn-engine-level-"+item.key).
				Style(
					s.Width(s.Fill), s.Height(28), s.Padding(0, 10, 0, 10), s.Radius(6),
					s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(8),
					s.TextColor(pal.textMuted),
					s.Hover(s.Background(pal.elevated), s.TextColor(pal.text)),
					s.Focused(s.Background(pal.elevated), s.TextColor(pal.text)),
					s.Checked(s.TextColor(pal.text)),
				)
			opt.Children(func() {
				ui.Text(item.label).Style(s.FontSize(12), s.FontWeight(s.Medium), s.NoWrap(true))
				if selected {
					statusDot(pal.accent)
				}
			})
		}
	}, ui.Placement{Side: ui.SideBottom, Align: s.End, Offset: 4})
}

func (a *app) renderLogsFilterToolbar(effectiveNodeID *ui.Memo[string]) {
	levelKeys := []string{"", "info", "warn", "error", "debug"}
	levelToIdx := func(k string) int {
		for i, key := range levelKeys {
			if key == k {
				return i
			}
		}
		return 0
	}
	lvlIdxSig := ui.NewSignal(levelToIdx(a.sig.logsLevelFilter.Peek()))
	ui.Watch(a.sig.logsLevelFilter.Get, func(k, _ string) {
		idx := levelToIdx(k)
		if lvlIdxSig.Peek() != idx {
			lvlIdxSig.Set(idx)
		}
	})

	lvlOpts := []segmentedOption{
		{LabelFn: func() string { return a.catalogTracked().LogsLevelAll() }, A11yLabel: "btn-logs-filter-all", ActiveColor: pal.text},
		{LabelFn: func() string { return a.catalogTracked().LogsLevelInfo() }, A11yLabel: "btn-logs-filter-info", ActiveColor: pal.accentText},
		{LabelFn: func() string { return a.catalogTracked().LogsLevelWarn() }, A11yLabel: "btn-logs-filter-warn", ActiveColor: pal.amberText},
		{LabelFn: func() string { return a.catalogTracked().LogsLevelError() }, A11yLabel: "btn-logs-filter-error", ActiveColor: pal.redText},
		{LabelFn: func() string { return a.catalogTracked().LogsLevelDebug() }, A11yLabel: "btn-logs-filter-debug", ActiveColor: pal.textMuted},
	}

	ui.Row().Key("logs-filter-toolbar").Style(
		s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(8), s.Wrap(true),
	).Children(func() {
		// Left: Gateway/System Source segmented track OR Node Select + SearchField
		ui.Row().Style(s.Align(s.Center), s.Gap(8), s.Grow(1), s.MinWidth(0), s.Wrap(true)).Children(func() {
			ui.Show(func() bool { return a.sig.logsSubTab.Get() == 0 }, func() {
				a.renderGatewaySourceTrack()
			})
			ui.Show(func() bool { return a.sig.logsSubTab.Get() != 0 }, func() {
				a.renderNodeLogSelect(effectiveNodeID)
			})

			ui.SearchField(a.sig.logsSearchQuery).
				Placeholder(func() string { return a.catalogTracked().LogsSearchPlaceholder() }).
				Key("input-logs-search").
				Label(func() string { return a.catalogTracked().LogsSearchPlaceholder() }).
				Style(
					s.Height(28), s.Radius(7), s.FontSize(11),
					s.MinWidth(100), s.Grow(1), s.MaxWidth(260),
					s.Background(pal.card),
				)
		})

		// Right: Level Filter Segmented Track
		ui.Row().Style(s.NoShrink(true)).Children(func() {
			segmentedOptions(lvlIdxSig, lvlOpts, func() {
				idx := lvlIdxSig.Peek()
				if idx >= 0 && idx < len(levelKeys) {
					a.logsLevelFilter = levelKeys[idx]
					a.sig.logsLevelFilter.Set(levelKeys[idx])
				}
			}).Key("logs-level-filter-pills")
		})
	})
}

func (a *app) renderGatewaySourceTrack() {
	sourceKeys := []string{"", "gateway", "system"}
	srcToIdx := func(k string) int {
		for i, key := range sourceKeys {
			if key == k {
				return i
			}
		}
		return 0
	}
	srcIdxSig := ui.NewSignal(srcToIdx(a.sig.logsSourceFilter.Peek()))
	ui.Watch(a.sig.logsSourceFilter.Get, func(k, _ string) {
		idx := srcToIdx(k)
		if srcIdxSig.Peek() != idx {
			srcIdxSig.Set(idx)
		}
	})

	srcOpts := []segmentedOption{
		{LabelFn: func() string { return a.catalogTracked().LogsSourceAll() }},
		{LabelFn: func() string { return a.catalogTracked().LogsSourceGateway() }},
		{LabelFn: func() string { return a.catalogTracked().LogsSourceSystem() }},
	}

	ui.Row().Style(s.NoShrink(true)).Children(func() {
		segmentedOptions(srcIdxSig, srcOpts, func() {
			idx := srcIdxSig.Peek()
			if idx >= 0 && idx < len(sourceKeys) {
				a.logsSourceFilter = sourceKeys[idx]
				a.sig.logsSourceFilter.Set(sourceKeys[idx])
			}
		}).Key("logs-source-bar")
	})
}

func (a *app) nodeLogStatusDotColor(svcID string) s.Color {
	if a.mgr == nil {
		return pal.textDim
	}
	switch a.mgr.StatusOf(svcID).State {
	case runner.StateRunning:
		return pal.green
	case runner.StateStarting:
		return pal.amber
	case runner.StateError:
		return pal.red
	default:
		return pal.textDim
	}
}

func (a *app) renderNodeLogSelect(effectiveNodeID *ui.Memo[string]) {
	hasServices := ui.NewMemo(func() bool { return len(a.sig.services.Get()) > 0 })

	ui.Show(func() bool { return !hasServices.Get() }, func() {
		ui.Row().Key("logs-node-bar-empty").Style(
			s.Padding(4, 10, 4, 10), s.Radius(7),
			s.Background(pal.card), s.BorderWidth(1), s.BorderColor(pal.borderSubtle),
		).Children(func() {
			ui.Text(func() string { return a.catalogTracked().LogsNoNodes() }).Style(s.FontSize(11), s.TextColor(pal.textDim))
		})
	})

	ui.Show(hasServices.Get, func() {
		type selectedNodeSummary struct {
			name string
			meta string
			col  s.Color
		}
		selectedSvcMemo := ui.NewMemo(func() selectedNodeSummary {
			services := a.sig.services.Get()
			_ = a.sig.serviceStatusRev.Get()
			id := effectiveNodeID.Get()
			var selSvc config.Service
			found := false
			for _, svc := range services {
				if svc.ID == id {
					selSvc = svc
					found = true
					break
				}
			}
			if !found && len(services) > 0 {
				selSvc = services[0]
			}
			name := selSvc.Name
			if name == "" {
				name = selSvc.ID
			}
			return selectedNodeSummary{
				name: name,
				meta: nodeCompactMeta(a.resolveDisplayService(selSvc)),
				col:  a.nodeLogStatusDotColor(selSvc.ID),
			}
		})

		sel := ui.SelectBase(a.sig.logsSelectedNodeID)
		sel.Trigger.
			Key("select-logs-node").
			Label("select-logs-node").
			Tooltip(func() string { return a.catalogTracked().LogsNodeSelectorLabel() }).
			Style(
				s.Height(28), s.Padding(0, 10, 0, 10), s.Radius(7),
				s.Background(pal.card), s.BorderWidth(1), s.BorderColor(pal.border),
				s.Hover(s.Background(pal.cardHover)),
			).
			OnChange(func() {
				a.logsSelectedNodeID = a.sig.logsSelectedNodeID.Peek()
				a.logsPaused = false
				a.logsFrozenLines = nil
				a.sig.logsPaused.Set(false)
				a.sig.logsFrozenLines.Set(nil)
			}).
			Children(func() {
				ui.Row().Style(s.Align(s.Center), s.Gap(6)).Children(func() {
					statusDot(func() s.Color { return selectedSvcMemo.Get().col })
					ui.Text(func() string { return selectedSvcMemo.Get().name }).
						Style(s.FontSize(11), s.FontWeight(s.Semibold), s.TextColor(pal.text), s.SingleLine(true), s.Ellipsis("…"), s.MaxWidth(150))
					ui.Text(func() string { return selectedSvcMemo.Get().meta }).
						Style(s.FontSize(11), s.FontFeatures("tnum"), s.TextColor(pal.textDim), s.NoWrap(true))
					ui.Icon(iconChevronDown).Style(s.Width(12), s.Height(12), s.TextColor(pal.textMuted))
				})
			})

		sel.Popup(func(panel ui.Element) {
			panel.Style(
				s.Direction(s.Vertical), s.Gap(2), s.MinWidth(230),
				s.Padding(4), s.Radius(dsRadiusLG),
				s.Background(pal.card), s.BorderWidth(1), s.BorderColor(pal.border),
				s.Shadow(pal.popoverShadow()),
			)
			for _, svc := range a.sig.services.Peek() {
				svc := svc
				svcName := svc.Name
				if svcName == "" {
					svcName = svc.ID
				}
				dotCol := a.nodeLogStatusDotColor(svc.ID)
				opt := sel.Item(svc.ID).
					Label("btn-logs-node-"+svc.ID).
					Style(
						s.Width(s.Fill), s.Padding(6, 10, 6, 10), s.Radius(6),
						s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(10),
						s.TextColor(pal.textMuted),
						s.Hover(s.Background(pal.elevated), s.TextColor(pal.text)),
						s.Focused(s.Background(pal.elevated), s.TextColor(pal.text)),
						s.Checked(s.TextColor(pal.text)),
					)
				opt.Children(func() {
					ui.Row().Style(s.Align(s.Center), s.Gap(6), s.MinWidth(0), s.Shrink(1)).Children(func() {
						statusDot(dotCol)
						ui.Text(svcName).Style(s.FontSize(12), s.FontWeight(s.Medium), s.SingleLine(true), s.Ellipsis("…"))
					})
					ui.Text(nodeCompactMeta(a.resolveDisplayService(svc))).Style(s.FontSize(11), s.FontFeatures("tnum"), s.TextColor(pal.textDim), s.NoWrap(true), s.NoShrink(true))
				})
			}
		}, ui.Placement{Side: ui.SideBottom, Align: s.Start, Offset: 4})
	})
}

func (a *app) ensureSelectedLogNode() {
	if len(a.state.Services) == 0 {
		a.setLogsSelectedNodeID("")
		return
	}
	if a.logsSelectedNodeID != "" {
		if _, ok := a.findService(a.logsSelectedNodeID); ok {
			return
		}
	}
	if a.mgr != nil {
		for _, svc := range a.state.Services {
			st := a.mgr.StatusOf(svc.ID)
			if st.State == runner.StateRunning || st.State == runner.StateStarting {
				a.setLogsSelectedNodeID(svc.ID)
				return
			}
		}
	}
	a.setLogsSelectedNodeID(a.state.Services[0].ID)
}

func (a *app) currentLogBuffer() *runner.LogBuffer {
	if a.logsSubTab == 0 {
		return a.gatewayLogs
	}
	if a.mgr == nil || a.logsSelectedNodeID == "" {
		return nil
	}
	return a.mgr.LogsOf(a.logsSelectedNodeID)
}

func (a *app) currentLogEntries() []runner.LogEntry {
	if a.logsPaused && a.logsFrozenLines != nil {
		out := make([]runner.LogEntry, len(a.logsFrozenLines))
		for i, line := range a.logsFrozenLines {
			out[i] = runner.LogEntry{Seq: uint64(i + 1), Text: line}
		}
		return out
	}
	buf := a.currentLogBuffer()
	if buf == nil {
		return nil
	}
	return buf.Entries()
}

func (a *app) currentLogLines() []string {
	if a.logsPaused && a.logsFrozenLines != nil {
		return a.logsFrozenLines
	}
	buf := a.currentLogBuffer()
	if buf == nil {
		return nil
	}
	return buf.Lines()
}

func (a *app) toggleLogsPause() {
	if a.logsPaused {
		a.logsPaused = false
		a.logsFrozenLines = nil
		if a.sig.logsPaused != nil {
			a.sig.logsPaused.Set(false)
		}
		if a.sig.logsFrozenLines != nil {
			a.sig.logsFrozenLines.Set(nil)
		}
		return
	}
	buf := a.currentLogBuffer()
	if buf != nil {
		a.logsFrozenLines = buf.Lines()
	} else {
		a.logsFrozenLines = []string{}
	}
	a.logsPaused = true
	if a.sig.logsFrozenLines != nil {
		a.sig.logsFrozenLines.Set(a.logsFrozenLines)
	}
	if a.sig.logsPaused != nil {
		a.sig.logsPaused.Set(true)
	}
}

func (a *app) clearCurrentLogs() {
	buf := a.currentLogBuffer()
	if buf != nil {
		buf.Clear()
	}
	if a.logsPaused {
		a.logsFrozenLines = []string{}
		if a.sig.logsFrozenLines != nil {
			a.sig.logsFrozenLines.Set(a.logsFrozenLines)
		}
	}
	bumpRev(a.sig.logStreamRev)
}

func (a *app) effectiveSourceFilter() string {
	if a.logsSubTab != 0 {
		return ""
	}
	return a.logsSourceFilter
}

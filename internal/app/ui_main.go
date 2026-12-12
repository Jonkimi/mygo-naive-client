package app

import (
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"

	"naive-client/internal/boxengine"
	"naive-client/internal/config"
	"naive-client/internal/runner"
	"naive-client/internal/warp"
	"naive-client/locales"
)

func (a *app) view(c *ui.Context) {
	if a.win == nil {
		a.setUIServices(c.Services())
		a.drainUI()
	}
	a.applyThemeToContext(c)
	p := paletteFor(c.Theme())

	if a.activeTab != TabDashboard {
		a.dashboardLanesExpanded = false
		a.dashboardMapExpanded = false
		a.dashboardExpandedMapCam.reset()
		a.dashboardFailureDrawerOpen = false
		a.dashboardEwmaHelpOpen = false
	}
	if a.activeTab != TabNodes {
		a.openNodeMenuID = ""
		a.openBatchMenu = false
	}
	if a.activeTab != TabRouting {
		a.openRoutingMoreMenu = false
		a.showRoutingStrategyHelp = false
	}
	if a.activeTab != TabInsights {
		a.insightsShowManageRules = false
	}
	if a.activeTab != TabSettings {
		a.dnsStrategyHelpOpen = false
		a.dnsOptimisticHelpOpen = false
	}

	c.OnShortcut(0, ui.KeyEscape, func() {
		a.dashboardLanesExpanded = false
		a.dashboardMapExpanded = false
		a.dashboardExpandedMapCam.reset()
		a.dashboardFailureDrawerOpen = false
		a.dashboardEwmaHelpOpen = false
		if a.activeLogDrawerID != "" {
			a.activeLogDrawerID = ""
		}
		if a.activeRuleDrawerID != "" {
			a.activeRuleDrawerID = ""
		}
		if a.activeNodeDrawerID != "" {
			a.activeNodeDrawerID = ""
			a.nodeDrawerHelpOpen = false
		}
		a.openRoutingMoreMenu = false
		a.showRoutingStrategyHelp = false
		a.dnsStrategyHelpOpen = false
		a.dnsOptimisticHelpOpen = false
		a.selectedNodeID = ""
	})
	c.OnShortcut(ui.Cmd, ui.Key1, func() { a.activeTab = TabDashboard })
	c.OnShortcut(ui.Cmd, ui.Key2, func() { a.activeTab = TabNodes })
	c.OnShortcut(ui.Cmd, ui.Key3, func() { a.activeTab = TabRouting })
	c.OnShortcut(ui.Cmd, ui.Key4, func() { a.activeTab = TabInsights })
	c.OnShortcut(ui.Cmd, ui.Key5, func() { a.activeTab = TabTailnet })
	c.OnShortcut(ui.Cmd, ui.Key6, func() { a.activeTab = TabCloudflare })
	c.OnShortcut(ui.Cmd, ui.Key7, func() { a.activeTab = TabLogs })
	c.OnShortcut(ui.Cmd, ui.Key8, func() { a.activeTab = TabSettings })
	c.OnShortcut(ui.Cmd, ui.KeyComma, func() { a.activeTab = TabSettings })
	c.OnShortcut(ui.Cmd, ui.KeyB, func() { a.toggleSidebar() })
	c.OnShortcut(ui.Cmd, ui.KeyN, func() { a.openCreateServiceDialog() })
	c.OnShortcut(ui.Cmd|ui.Shift, ui.KeyV, func() { a.openImportDialog() })
	c.OnShortcut(ui.Cmd, ui.KeyR, func() { a.triggerCheckUpdate(true) })
	c.OnShortcut(ui.Cmd, ui.KeyQ, func() { a.quitApp() })

	ui.Row(c).Fill().AlignItems(ui.Stretch).Children(func() {
		a.renderSidebar(c, p)

		ui.Column(c.Key("main")).Grow(1).MinWidth(0).Background(p.surface).Children(func() {
			switch a.activeTab {
			case TabDashboard:
				a.renderDashboardPage(c, p)
			case TabNodes:
				if a.lastRenderedTab != TabNodes && a.nodeSortMode() == nodeSortLatency {
					a.refreshLatencySortSnapshot()
				}
				a.renderToolbar(c, p)
				a.renderTagFilterBar(c, p)
				a.renderServiceList(c, p)
			case TabSettings:
				a.renderSettingsPage(c, p)
			case TabRouting:
				a.renderRoutingPage(c, p)
			case TabInsights:
				a.renderInsightsPage(c, p)
			case TabTailnet:
				a.renderTailnetPage(c, p)
			case TabCloudflare:
				a.renderCloudflarePage(c, p)
			case TabLogs:
				a.renderLogsPage(c, p)
			}
			a.lastRenderedTab = a.activeTab
		})
	})

	a.renderDashboardFailureDrawer(c, p)
	a.renderLogDrawer(c, p)
	a.renderRuleDrawer(c, p)
	a.renderNodeDrawer(c, p)

	a.renderEditorDrawer(c, p)
	a.renderImportDialog(c, p)
	a.renderDeleteDialog(c, p)
	a.renderRuleEditorDrawer(c, p)
	a.renderInsightsManageRulesDrawer(c, p)

	if msg := a.consumePendingToast(); msg != "" {
		c.Toast(msg)
	}
}

func (a *app) activeRunningCount() int {
	if a.mgr == nil {
		return 0
	}
	return a.mgr.RunningOrStartingCount()
}

func (a *app) renderPlaceholderPage(c *ui.Context, p palette, title, desc string) {
	ui.Column(c).
		AlignItems(ui.Center).Justify(ui.Center).
		Grow(1).Fill().Gap(10).
		Children(func() {
			ui.Text(c, title).FontSize(16).FontWeight(700).TextColor(p.text)
			ui.Text(c, desc).FontSize(12).TextColor(p.textMuted)
		})
}

func (a *app) applyThemeToContext(c *ui.Context) {
	var t *ui.Theme
	switch a.state.Appearance {
	case appearanceDark:
		t = ui.DarkTheme()
	case appearanceLight:
		t = ui.LightTheme()
	default:
		if cur := c.Theme(); cur != nil {
			cp := *cur
			t = &cp
		} else {
			t = ui.LightTheme()
		}
	}
	p := paletteFor(t)
	p.applyToTheme(t)
	c.SetTheme(t)
}

func (a *app) renderToolbar(c *ui.Context, p palette) {
	cat := a.catalog()
	runningCount := a.activeRunningCount()
	totalCount := len(a.state.Services)

	dsPageHeader(c, p, "nodes-header", false, func() {
		// Left: Page title & quiet tabular running summary
		ui.Row(c).AlignItems(ui.Center).Gap(10).MinWidth(0).Shrink(1).Children(func() {
			dsPageTitle(c, p, cat.NavNodes())
			if totalCount > 0 {
				ui.Text(c, cat.NodesRunningSummary(runningCount, totalCount)).
					FontSize(dsFontBody).FontFeatures("tnum").TextColor(p.textMuted).NoWrap()
			}
		})
	}, func() {
		// Right: Search + quiet secondary actions + optional batch overflow + single primary CTA
		ui.Row(c).AlignItems(ui.Center).Gap(dsSpaceSM).Shrink(0).Children(func() {
				if totalCount > 0 {
					ui.SearchField(c.Key("input-nodes-search"), &a.searchQuery).
						Bind(&a.nodeSearchHandle).
						Placeholder(cat.SearchPlaceholder()).
						Label(cat.SearchPlaceholder()).
						Width(164).Height(32).Radius(8).FontSize(12).
						Background(p.card)

					batchLabel := cat.ActionBatchTestShort()
					if a.batchTesting && a.batchStage != "" {
						batchLabel = a.batchStage
					}
					batchDimmed := runningCount == 0 && !a.batchTesting
					batchTip := cat.BatchTestTooltip()
					if batchDimmed {
						batchTip = cat.TestRequiresRunning()
					}
					batchProbeBtn := quietToolbarButton(c.Key("btn-batch-test"), p, iconBolt, batchLabel, batchDimmed).
						Tooltip(batchTip)
					if batchProbeBtn.Clicked() {
						a.openNodeMenuID = ""
						a.openBatchMenu = false
						a.triggerBatchTest()
					}
				}

				importBtn := quietToolbarButton(c.Key("btn-import-service"), p, nil, cat.ActionImportShort(), false).
					Tooltip(cat.ImportFromClipboard())
				if importBtn.Clicked() {
					a.openNodeMenuID = ""
					a.openBatchMenu = false
					a.openImportDialog()
				}

				if totalCount > 1 {
					batchMoreBtn := quietToolbarIconButton(c.Key("btn-batch-actions"), p, iconMore, cat.BatchActionsLabel(), a.openBatchMenu).
						Tooltip(cat.BatchActionsLabel())
					if batchMoreBtn.Clicked() {
						a.openNodeMenuID = ""
						a.openBatchMenu = !a.openBatchMenu
					}
					ui.PopoverBase(c, batchMoreBtn, &a.openBatchMenu, func(panel ui.Element) {
						styleMenuPopoverPanel(panel, batchMoreBtn, p, 156)
						panel.Children(func() {
							allRunning := runningCount == totalCount
							startAllItem := popoverMenuItem(c.Key("menu-start-all"), p, cat.ActionStartAll(), p.text, allRunning, false)
							if allRunning {
								startAllItem.Tooltip(cat.AllRunningTip())
							}
							if startAllItem.Clicked() {
								a.openBatchMenu = false
								a.startAllServices()
							}

							allStopped := runningCount == 0
							stopAllItem := popoverMenuItem(c.Key("menu-stop-all"), p, cat.ActionStopAll(), p.text, allStopped, false)
							if allStopped {
								stopAllItem.Tooltip(cat.AllStoppedTip())
							}
							if stopAllItem.Clicked() {
								a.openBatchMenu = false
								a.stopAllServices()
							}
						})
					})
				}

		if primaryPillButton(c.Key("btn-new-service"), p, iconPlus, cat.NewNode(), p.accent, false).Clicked() {
			a.openNodeMenuID = ""
			a.openBatchMenu = false
			a.openCreateServiceDialog()
		}
		})
	})
}

func (a *app) filteredServices() []config.Service {
	ordered := a.orderedServices()
	q := strings.ToLower(strings.TrimSpace(a.searchQuery))
	if a.activeTagFilter == "" && !a.onlyRunningFilter && q == "" {
		return ordered
	}
	var filtered []config.Service
	for _, svc := range ordered {
		if a.activeTagFilter != "" && !serviceHasTag(svc, a.activeTagFilter) {
			continue
		}
		if a.onlyRunningFilter && !a.isServiceActive(svc.ID) {
			continue
		}
		if q != "" && !serviceMatchesQuery(a.resolveDisplayService(svc), q) {
			continue
		}
		filtered = append(filtered, svc)
	}
	return filtered
}

func serviceHasTag(svc config.Service, target string) bool {
	for _, t := range svc.Tags {
		if strings.EqualFold(strings.TrimSpace(t), target) {
			return true
		}
	}
	return false
}

func serviceMatchesQuery(svc config.Service, lowerQuery string) bool {
	if strings.Contains(strings.ToLower(svc.Name), lowerQuery) ||
		strings.Contains(strings.ToLower(svc.CompactRemoteEndpoint()), lowerQuery) ||
		strings.Contains(strings.ToLower(svc.Server), lowerQuery) ||
		strings.Contains(strings.ToLower(nodeCompactMeta(svc)), lowerQuery) ||
		strings.Contains(strings.ToLower(string(svc.EffectiveProtocol())), lowerQuery) ||
		strings.Contains(strings.ToLower(svc.PrimaryListen()), lowerQuery) {
		return true
	}
	for _, t := range svc.Tags {
		if strings.Contains(strings.ToLower(strings.TrimSpace(t)), lowerQuery) {
			return true
		}
	}
	return false
}

func (a *app) renderTagFilterBar(c *ui.Context, p palette) {
	if len(a.state.Services) == 0 {
		return
	}
	tags := a.allKnownServiceTags()
	runningCount := a.activeRunningCount()
	cat := a.catalog()

	ui.Row(c.Key("tag-filter-bar")).
		AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(12).
		Padding(8, 18, 8, 18).
		Background(p.surface).
		BorderWidth(0, 0, 1, 0).BorderColor(p.borderSubtle).
		Children(func() {
			// Left: Status + Tag filter chips (all ephemeral view filters grouped together)
			ui.Row(c).AlignItems(ui.Center).Gap(4).Wrap().Grow(1).MinWidth(0).Children(func() {
				allActive := a.activeTagFilter == "" && !a.onlyRunningFilter
				if filterTagChip(c.Key("filter-tag-all"), p, cat.TagFilterAll(), len(a.state.Services), allActive).Clicked() {
					a.activeTagFilter = ""
					a.onlyRunningFilter = false
				}
				if filterTagChip(c.Key("filter-only-running"), p, cat.FilterOnlyRunning(), runningCount, a.onlyRunningFilter).Clicked() {
					a.onlyRunningFilter = !a.onlyRunningFilter
				}
				if len(tags) > 0 {
					ui.Box(c).Size(1, 14).Margin(0, 4, 0, 4).Background(p.borderSubtle).Shrink(0)
				}
				for _, t := range tags {
					tag := t
					count := 0
					for _, s := range a.state.Services {
						if serviceHasTag(s, tag) {
							count++
						}
					}
					isActive := strings.EqualFold(a.activeTagFilter, tag)
					if filterTagChip(c.Key("filter-tag-"+strings.ToLower(tag)), p, "#"+tag, count, isActive).Clicked() {
						if isActive {
							a.activeTagFilter = ""
						} else {
							a.activeTagFilter = tag
						}
					}
				}
			})

			// Right: Persisted sort mode selector (only meaningful with 2+ nodes)
			if len(a.state.Services) > 1 {
				ui.Row(c).AlignItems(ui.Center).Gap(4).Shrink(0).Children(func() {
					if a.nodeSortMode() == nodeSortLatency {
						refreshBtn := ui.ButtonBase(c.Key("btn-nodes-sort-refresh")).
							Label("btn-nodes-sort-refresh").
							Size(26, 26).Radius(6).
							AlignItems(ui.Center).Justify(ui.Center).
							Background(ui.Transparent).
							Cursor(ui.CursorPointer).
							Tooltip(cat.NodesSortRefreshOrder())
						if refreshBtn.Hovered() {
							refreshBtn.Background(p.elevated)
						}
						refreshBtn.Children(func() {
							ui.Icon(c, iconRefresh).Size(12, 12).TextColor(p.textMuted)
						})
						if refreshBtn.Clicked() {
							a.refreshLatencySortSnapshot()
						}
					}
					a.renderNodeSortSelect(c, p)
				})
			}
		})
}

func (a *app) renderNodeSortSelect(c *ui.Context, p palette) {
	cat := a.catalog()
	if a.state.NodeSortMode == "" {
		a.state.NodeSortMode = nodeSortCustom
	}
	activeKey := normalizeNodeSortMode(a.state.NodeSortMode)
	options := []struct {
		key   string
		label string
	}{
		{nodeSortCustom, cat.NodesSortCustom()},
		{nodeSortLatency, cat.NodesSortLatency()},
		{nodeSortName, cat.NodesSortName()},
	}
	activeLabel := options[0].label
	for _, opt := range options {
		if opt.key == activeKey {
			activeLabel = opt.label
			break
		}
	}

	sel := ui.SelectBase(c.Key("select-nodes-sort"), &a.state.NodeSortMode)
	sel.Trigger.
		Label("select-nodes-sort").
		Tooltip(cat.NodesSortLabel()).
		Height(26).Padding(0, 8, 0, 8).Radius(6).
		Background(p.card).Border(1, p.borderSubtle).
		Children(func() {
			ui.Row(c).AlignItems(ui.Center).Gap(5).Children(func() {
				ui.Text(c, cat.NodesSortLabel()).FontSize(11).TextColor(p.textDim).NoWrap()
				ui.Text(c, activeLabel).FontSize(12).FontWeight(500).TextColor(p.text).NoWrap()
				ui.Icon(c, iconChevronDown).Size(12, 12).TextColor(p.textMuted)
			})
		})
	if sel.Trigger.Hovered() {
		sel.Trigger.Background(p.cardHover).Border(1, p.border)
	}

	sel.Popup(func(panel ui.Element) {
		panel.Column().Gap(2).MinWidth(148).
			AttachTo(sel.Trigger, ui.AnchorBottomEnd, ui.AnchorTopEnd).
			Margin(4, 0, 0, 0).
			Padding(4).Radius(dsRadiusLG).
			Background(p.card).Border(1, p.border).
			Shadow(p.popoverShadow())
		for _, item := range options {
			selected := item.key == activeKey
			opt := sel.Item(item.key).
				Label("btn-nodes-sort-" + item.key).
				FillWidth().Height(28).PaddingX(10).Radius(6).
				AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(8)
			if opt.Highlighted() {
				opt.Background(p.elevated)
			}
			opt.Children(func() {
				fg := p.textMuted
				if selected || opt.Highlighted() {
					fg = p.text
				}
				ui.Text(c, item.label).FontSize(12).FontWeight(500).TextColor(fg).NoWrap()
				if selected {
					statusDot(c, p.accent)
				}
			})
		}
	})

	if sel.Trigger.Changed() {
		a.setNodeSortMode(a.state.NodeSortMode)
	}
}

func filterTagChip(c *ui.Context, p palette, label string, count int, active bool) ui.Element {
	bg := ui.Transparent
	fg := p.textMuted
	weight := 500
	if active {
		bg = p.accentBg
		fg = p.accentText
		weight = 600
	}
	btn := ui.ButtonBase(c).
		PaddingX(10).PaddingY(4).Radius(6).
		Background(bg)
	if !active && btn.Hovered() {
		btn.Background(p.elevated)
		fg = p.text
	}
	return btn.Children(func() {
		ui.Row(c).AlignItems(ui.Center).Gap(5).Children(func() {
			ui.Text(c, label).FontSize(12).FontWeight(weight).TextColor(fg).NoWrap()
			ui.Text(c, fmt.Sprint(count)).FontSize(11).FontFeatures("tnum").TextColor(fg.Alpha(0.7)).NoWrap()
		})
	})
}

func (a *app) renderServiceList(c *ui.Context, p palette) {
	services := a.filteredServices()
	cat := a.catalog()

	if len(a.state.Services) == 0 || len(services) == 0 {
		ui.Scroll(c.Key("service-scroll")).
			Grow(1).Fill().MinHeight(0).
			Padding(14, 18, 18, 18).
			Gap(8).
			Children(func() {
				if len(a.state.Services) == 0 {
					a.renderEmptyState(c, p)
					return
				}
				emptyMsg := cat.EmptyFilteredNodes()
				if a.activeTagFilter != "" && strings.TrimSpace(a.searchQuery) == "" && !a.onlyRunningFilter {
					emptyMsg = cat.EmptyNodesWithTag(a.activeTagFilter)
				}
				ui.Column(c.Key("filter-empty-state")).
					AlignItems(ui.Center).Justify(ui.Center).
					Padding(36).Gap(10).
					Radius(12).Background(p.card).Border(1, p.borderSubtle).
					Children(func() {
						ui.Text(c, emptyMsg).FontSize(13).FontWeight(600).TextColor(p.textMuted)
						resetBtn := ui.ButtonBase(c.Key("btn-clear-tag-filter")).
							PaddingX(10).PaddingY(4).Radius(6).
							Background(ui.Transparent)
						if resetBtn.Hovered() {
							resetBtn.Background(p.accentBg)
						}
						resetBtn.Children(func() {
							ui.Text(c, cat.ResetFilters()).FontSize(12).FontWeight(500).TextColor(p.accentText)
						})
						if resetBtn.Clicked() {
							a.activeTagFilter = ""
							a.searchQuery = ""
							a.onlyRunningFilter = false
						}
					})
			})
		return
	}

	visible := services
	a.registerNodeListShortcuts(c, visible)

	if a.nodeSortMode() == nodeSortLatency && len(visible) > 1 && a.countServicesWithLatency(visible) == 0 {
		ui.Row(c.Key("nodes-latency-empty-hint")).
			AlignItems(ui.Center).Gap(6).
			Padding(6, 18, 6, 18).
			Background(p.surface).
			BorderWidth(0, 0, 1, 0).BorderColor(p.borderSubtle).
			Children(func() {
				ui.Icon(c, iconInfo).Size(12, 12).TextColor(p.textDim).Shrink(0)
				ui.Text(c, cat.NodesSortLatencyNoData()).FontSize(11).TextColor(p.textMuted)
			})
	}

	canDragReorder := a.canDragReorderNodes(len(visible))
	pinnedCount := 0
	for _, s := range visible {
		if s.Pinned {
			pinnedCount++
		}
	}

	a.serviceListState.Key = func(i int) any { return visible[i].ID }
	a.serviceListState.KeepOffset = true
	a.serviceListState.MoveAnimation = &nodeListMoveAnim
	if canDragReorder {
		a.serviceListState.Reorder = func(rows []int, to int) {
			a.reorderVisibleServices(visible, rows, to)
		}
	} else {
		a.serviceListState.Reorder = nil
	}

	ui.List(c.Key("service-list"), &a.serviceListState, len(visible), func(i int) {
		isLastPinned := visible[i].Pinned && pinnedCount < len(visible) && i == pinnedCount-1
		ui.Column(c).FillWidth().Children(func() {
			a.renderServiceCard(c, p, visible[i], canDragReorder)
			if isLastPinned {
				ui.Row(c.Key("pinned-section-divider")).
					FillWidth().Padding(8, 6, 0, 6).
					Children(func() {
						ui.Box(c).Grow(1).Height(1).Background(p.border)
					})
			}
		})
	}).
		Grow(1).Fill().MinHeight(0).
		Padding(14, 18, 18, 18).
		Gap(8)
}

func (a *app) hasNodeListOverlayOpen() bool {
	return a.editor.open || a.importDlg.open || a.deleteDlg.open ||
		a.activeNodeDrawerID != "" || a.activeLogDrawerID != "" || a.activeRuleDrawerID != ""
}

func (a *app) registerNodeListShortcuts(c *ui.Context, visible []config.Service) {
	c.OnShortcut(ui.Cmd, ui.KeyF, func() {
		if a.hasNodeListOverlayOpen() || len(a.state.Services) == 0 {
			return
		}
		a.nodeSearchHandle.Focus(c)
	})

	navEnabled := func() bool {
		return !a.hasNodeListOverlayOpen() && !a.nodeSearchHandle.Focused(c) && len(visible) > 0
	}

	selectedIndex := func() int {
		for i := range visible {
			if visible[i].ID == a.selectedNodeID {
				return i
			}
		}
		return -1
	}

	c.OnShortcut(0, ui.KeyDown, func() {
		if !navEnabled() {
			return
		}
		idx := selectedIndex()
		if idx < 0 {
			idx = 0
		} else if idx+1 < len(visible) {
			idx++
		}
		a.selectedNodeID = visible[idx].ID
		a.serviceListState.ScrollIntoView(idx)
	})

	c.OnShortcut(0, ui.KeyUp, func() {
		if !navEnabled() {
			return
		}
		idx := selectedIndex()
		if idx < 0 {
			idx = len(visible) - 1
		} else if idx > 0 {
			idx--
		}
		a.selectedNodeID = visible[idx].ID
		a.serviceListState.ScrollIntoView(idx)
	})

	c.OnShortcut(ui.Alt, ui.KeyUp, func() {
		if !navEnabled() || a.selectedNodeID == "" {
			return
		}
		a.moveServiceBy(a.selectedNodeID, -1)
	})

	c.OnShortcut(ui.Alt, ui.KeyDown, func() {
		if !navEnabled() || a.selectedNodeID == "" {
			return
		}
		a.moveServiceBy(a.selectedNodeID, 1)
	})

	c.OnShortcut(0, ui.KeyP, func() {
		if !navEnabled() || a.selectedNodeID == "" {
			return
		}
		a.togglePinService(a.selectedNodeID)
	})

	c.OnShortcut(0, ui.KeyEnter, func() {
		if !navEnabled() || a.selectedNodeID == "" {
			return
		}
		if selectedIndex() >= 0 {
			a.openNodeMenuID = ""
			a.openBatchMenu = false
			a.activeLogDrawerID = ""
			a.activeNodeDrawerID = a.selectedNodeID
		}
	})
}

func (a *app) renderEmptyState(c *ui.Context, p palette) {
	cat := a.catalog()
	ui.Column(c).
		AlignItems(ui.Center).Justify(ui.Center).
		PaddingX(32).PaddingY(48).Gap(12).
		Radius(12).Background(p.card).Border(1, p.borderSubtle).
		Children(func() {
			ui.Row(c).AlignItems(ui.Center).Justify(ui.Center).
				Size(48, 48).Radius(999).Background(p.accentBg).TextColor(p.accent).
				Children(func() {
					ui.Icon(c, iconShield).Size(24, 24)
				})
			ui.Text(c, cat.NoNodes()).FontSize(15).FontWeight(600).TextColor(p.text)
			ui.Text(c, cat.NoNodesDesc()).FontSize(12).TextColor(p.textMuted)
			ui.Row(c).AlignItems(ui.Center).Gap(10).Padding(8, 0, 0, 0).Children(func() {
				if primaryPillButton(c.Key("empty-new-btn"), p, iconPlus, cat.AddNode(), p.accent, false).Clicked() {
					a.openCreateServiceDialog()
				}
				if quietToolbarButton(c.Key("empty-import-btn"), p, iconPaste, cat.ImportFromClipboard(), false).Clicked() {
					a.openImportDialog()
				}
			})
		})
}

func (a *app) renderServiceCard(c *ui.Context, p palette, svc config.Service, canDragReorder bool) {
	cat := a.catalog()
	rt := a.mgr.StatusOf(svc.ID)
	unhealthy := a.isNodeUnhealthy(svc, rt)
	isRunning := rt.State == runner.StateRunning || rt.State == runner.StateStarting

	isSelected := a.selectedNodeID == svc.ID
	padLeft := float32(16)
	if canDragReorder {
		padLeft = 10
	}
	borderColor := p.borderSubtle
	hoverBorderColor := p.border
	if svc.Pinned {
		borderColor = p.accent.Alpha(0.24)
		hoverBorderColor = p.accent.Alpha(0.45)
	}
	if isSelected {
		borderColor = p.accent
		hoverBorderColor = p.accent
	}

	card := ui.Column(c).
		FillWidth().
		Padding(12, 16, 12, padLeft).Gap(10).
		Radius(12).Background(p.card).
		Border(1, borderColor)
	hovered := card.Hovered() || a.openNodeMenuID == svc.ID
	if hovered {
		card.Background(p.cardHover).Border(1, hoverBorderColor)
	}

	canTest := rt.State == runner.StateRunning
	card.ContextMenu(func(m *ui.Menu) {
		a.buildNodeContextMenu(m, svc, rt, canTest)
	})

	card.Children(func() {
		// Upper row: Left (Optional Grip + Status dot + Name + Pin/Neutral Tags + Clean Metadata) | Right (Telemetry + Actions + Switch)
		ui.Row(c).AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(16).Children(func() {
			ui.Row(c).AlignItems(ui.Center).Gap(8).Grow(1).Shrink(1).MinWidth(0).Children(func() {
				if canDragReorder {
					gripColor := p.textDim.Alpha(0.55)
					if hovered || isSelected {
						gripColor = p.textMuted
					}
					ui.Row(c.Key("drag-handle-" + svc.ID)).
						Label("drag-node-" + svc.ID).
						Size(14, 28).
						AlignItems(ui.Center).Justify(ui.Center).
						Cursor(ui.CursorGrab).
						Tooltip(cat.NodeDragReorderTooltip()).
						Shrink(0).
						Children(func() {
							ui.Icon(c, iconGripVertical).Size(12, 12).TextColor(gripColor)
						})
				}

				ui.Column(c).Grow(1).Shrink(1).MinWidth(0).Gap(4).Children(func() {
					// Line 1: 7px Status dot + Node Name + Pinned Indicator + 0~2 Neutral Pills
					ui.Row(c).AlignItems(ui.Center).Gap(8).MinWidth(0).Children(func() {
						renderServiceStatusDot(c, p, rt, unhealthy)

						titleColor := p.textMuted
						if isRunning || rt.LastError != "" || rt.State == runner.StateError {
							titleColor = p.text
						}
						ui.Text(c, svc.Name).FontSize(14).FontWeight(600).TextColor(titleColor).
							SingleLine().Ellipsis("…").Shrink(1).MinWidth(0)

						if svc.Pinned {
							ui.Icon(c, iconPin).Size(11, 11).TextColor(p.accentText).Shrink(0)
						}

						renderServiceNeutralPills(c, p, svc, cat)
					})

					// Line 2: Clean Metadata (Protocol · Engine · compact endpoint with WARP transport)
					displaySvc := resolveRuntimeService(svc, rt)
					metaText, compactRemote := a.formatNodeListMetaAndRemote(displaySvc, svc)
					ui.Row(c).AlignItems(ui.Center).Gap(5).Padding(0, 0, 0, 15).MinWidth(0).Children(func() {
						ui.Text(c, metaText).FontSize(12).FontWeight(500).TextColor(p.textMuted).NoWrap().Shrink(0)
						if compactRemote != "" {
							ui.Text(c, "·").FontSize(12).TextColor(p.textDim).NoWrap().Shrink(0)
							ui.Text(c, compactRemote).Font("monospace").FontSize(11).TextColor(p.textDim).
								SingleLine().Ellipsis("…").Shrink(1).MinWidth(0).
								Tooltip(svc.RedactedProxy())
						}
					})
				})
			})

			// Right: Fixed-width tabular telemetry + quiet icon actions + overflow + switch
			ui.Row(c).AlignItems(ui.Center).Gap(10).Shrink(0).Children(func() {
				a.renderServiceTelemetryColumn(c, p, svc, rt, isRunning)

				ui.Row(c).AlignItems(ui.Center).Gap(2).Shrink(0).Children(func() {
					pinBtnLabel := "pin-node-" + svc.ID
					pinBtnTip := cat.ActionPinNode()
					pinBg := ui.Transparent
					pinIconColor := ui.Transparent
					if svc.Pinned {
						pinBtnLabel = "unpin-node-" + svc.ID
						pinBtnTip = cat.NodePinnedBadgeTooltip()
						pinBg = p.accentBg
						pinIconColor = p.accentText
					} else if hovered || isSelected {
						pinIconColor = p.textMuted
					}
					pinBtn := ui.ButtonBase(c.Key("pin-btn")).
						Label(pinBtnLabel).
						Size(28, 28).Radius(7).
						AlignItems(ui.Center).Justify(ui.Center).
						Background(pinBg).
						Cursor(ui.CursorPointer).
						Tooltip(pinBtnTip)
					if pinBtn.Hovered() {
						if svc.Pinned {
							pinBtn.Background(p.accent.Alpha(0.22))
						} else {
							pinBtn.Background(p.elevated)
							pinIconColor = p.text
						}
					}
					pinBtn.Children(func() {
						ui.Icon(c, iconPin).Size(13, 13).TextColor(pinIconColor)
					})
					if pinBtn.Clicked() {
						a.togglePinService(svc.ID)
					}

					manualProbing := rt.Probing && !rt.AutoProbing
					probeTip := cat.ActionLatency()
					if manualProbing {
						probeTip = cat.LatencyTesting()
					} else if rt.Probing && rt.AutoProbing {
						probeTip = cat.AutoProbingActionHint()
					} else if !canTest {
						probeTip = cat.TestRequiresRunning()
					}
					probeBtn := quietRowIconButton(c.Key("probe-btn"), p, iconBolt, cat.ActionLatency(), !canTest || manualProbing, false).
						Tooltip(probeTip)
					if probeBtn.Clicked() && !manualProbing {
						a.openNodeMenuID = ""
						a.openBatchMenu = false
						a.triggerServiceProbe(svc)
					}

					editLocked := svc.IsBuiltinWarp() && isRunning
					editBtn := quietRowIconButton(c.Key("edit-btn"), p, iconEdit, cat.ActionEdit(), editLocked, false).
						Tooltip(cat.ActionEdit())
					if editBtn.Clicked() && !editLocked {
						a.openNodeMenuID = ""
						a.openBatchMenu = false
						a.openEditServiceDialog(svc)
					}

					menuOpen := a.openNodeMenuID == svc.ID
					moreBtn := quietRowIconButton(c.Key("more-btn"), p, iconMore, cat.MoreActionsForNode(svc.Name), false, menuOpen).
						Tooltip(cat.ActionMore())
					if moreBtn.Clicked() {
						a.openBatchMenu = false
						if a.openNodeMenuID == svc.ID {
							a.openNodeMenuID = ""
						} else {
							a.openNodeMenuID = svc.ID
						}
					}

					menuOpen = a.openNodeMenuID == svc.ID
					ui.PopoverBase(c, moreBtn, &menuOpen, func(panel ui.Element) {
						a.renderNodeOverflowMenu(c, panel, moreBtn, p, svc, rt, canTest)
					})
					if !menuOpen && a.openNodeMenuID == svc.ID {
						a.openNodeMenuID = ""
					}
				})

				ui.Box(c).Size(1, 16).Background(p.borderSubtle).Shrink(0)

				toggleKey := "toggle-node-" + svc.ID
				toggleTip := cat.ActionStartNode()
				if isRunning {
					toggleTip = cat.ActionStopNode()
				}
				swVal := isRunning
				if ui.Switch(c.Key(toggleKey), &swVal).Label(toggleKey).Tooltip(toggleTip).Changed() {
					a.openNodeMenuID = ""
					a.openBatchMenu = false
					a.toggleService(svc)
				}
			})
		})

		// Contextual inline diagnostic strip (only when error or unhealthy)
		if rt.LastError != "" {
			a.renderServiceErrorStrip(c, p, svc, rt)
		} else if unhealthy {
			a.renderServiceUnhealthyStrip(c, p, svc, rt)
		}
	})

	if card.Clicked() {
		a.openNodeMenuID = ""
		a.openBatchMenu = false
		a.activeLogDrawerID = ""
		a.activeNodeDrawerID = svc.ID
	}
}

func renderServiceStatusDot(c *ui.Context, p palette, rt runner.Status, unhealthy bool) {
	dot := ui.Box(c).Size(7, 7).Radius(999).Shrink(0)
	switch {
	case rt.LastError != "" || rt.State == runner.StateError:
		dot.Background(p.red)
	case unhealthy && rt.State == runner.StateRunning:
		dot.Background(p.amber)
	case rt.State == runner.StateStarting:
		dot.Background(p.amber)
	case rt.State == runner.StateRunning:
		dot.Background(p.green)
	default:
		dot.Border(1.5, p.textDim)
	}
}

func (a *app) formatNodeListMetaAndRemote(displaySvc, svc config.Service) (string, string) {
	meta := nodeCompactMeta(displaySvc)
	remote := stripEndpointSchemes(svc.CompactRemoteEndpoint())
	if svc.EffectiveProtocol() == config.ProtoWARP {
		meta = strings.Replace(meta, "WARP", a.warpTransportPillLabel(svc), 1)
	} else if svc.EnableWARP {
		warpLabel := a.warpTransportPillLabel(svc)
		if strings.HasSuffix(remote, " → WARP") {
			remote = strings.TrimSuffix(remote, " → WARP") + " → " + warpLabel
		} else if remote == "" {
			remote = "→ " + warpLabel
		} else {
			remote = remote + " → " + warpLabel
		}
	}
	return meta, remote
}

func renderServiceNeutralPills(c *ui.Context, p palette, svc config.Service, cat locales.Messages) {
	var pills []string
	if svc.IsBuiltinWarp() {
		pills = append(pills, cat.BuiltinTag())
	}
	var tags []string
	for _, t := range svc.Tags {
		if trimmed := strings.TrimSpace(t); trimmed != "" {
			tags = append(tags, trimmed)
		}
	}
	limit := min(2, len(tags))
	for i := 0; i < limit; i++ {
		pills = append(pills, "#"+tags[i])
	}
	if len(tags) > 2 {
		pills = append(pills, fmt.Sprintf("+%d", len(tags)-2))
	}
	if len(pills) == 0 {
		return
	}
	ui.Row(c).AlignItems(ui.Center).Gap(4).Shrink(0).Children(func() {
		for _, label := range pills {
			ui.Row(c).AlignItems(ui.Center).Shrink(0).
				PaddingX(6).PaddingY(2).Radius(4).Background(p.elevated).
				Children(func() {
					ui.Text(c, label).FontSize(11).FontWeight(500).TextColor(p.textMuted).NoWrap()
				})
		}
	})
}

func (a *app) renderServiceTelemetryColumn(c *ui.Context, p palette, svc config.Service, rt runner.Status, isRunning bool) {
	cat := a.catalog()
	latText, latColor, latTip := a.serviceLatencyDisplay(p, svc, rt, isRunning, cat)

	ui.Column(c).Width(84).AlignItems(ui.End).Gap(2).Shrink(0).Children(func() {
		latLabel := ui.Text(c, latText).FontSize(13).FontWeight(600).FontFeatures("tnum").TextAlign(ui.End).TextColor(latColor).NoWrap()
		if latText == "—" {
			latLabel.FontSize(12).FontWeight(500)
		}
		if latTip != "" {
			latLabel.Tooltip(latTip)
		}

		if isRunning {
			if rt.SpeedTesting {
				txt := cat.DownloadTesting()
				if rt.DownloadSpeed > 0 {
					txt = "↓ " + runner.FormatSpeed(rt.DownloadSpeed)
				}
				ui.Text(c, txt).FontSize(11).FontFeatures("tnum").TextAlign(ui.End).TextColor(p.amberText).NoWrap()
			} else if rt.SpeedError != "" {
				txt := cat.DownloadFailed()
				if isWarpUnreachable(rt.SpeedError) {
					txt = cat.WarpServerUnreachablePill()
				}
				ui.Text(c, txt).FontSize(11).TextAlign(ui.End).TextColor(p.redText).NoWrap().Tooltip(rt.SpeedError)
			} else if rt.DownloadSpeed > 0 {
				ui.Text(c, "↓ "+runner.FormatSpeed(rt.DownloadSpeed)).FontSize(11).FontFeatures("tnum").TextAlign(ui.End).TextColor(p.textDim).NoWrap()
			}
		}
	})
}

func (a *app) serviceLatencyDisplay(p palette, svc config.Service, rt runner.Status, isRunning bool, cat locales.Messages) (string, ui.Color, string) {
	if !isRunning {
		return "—", p.textDim, ""
	}
	if rt.Probing {
		if rt.AutoProbing {
			return cat.AutoProbingShort(), p.textMuted, cat.AutoProbing()
		}
		return cat.LatencyTestingShort(), p.amberText, cat.LatencyTesting()
	}
	if rt.ProbeError != "" {
		txt := cat.LatencyFailed()
		if isWarpUnreachable(rt.ProbeError) {
			txt = cat.WarpServerUnreachablePill()
		}
		return txt, p.redText, rt.ProbeError
	}

	ms, ewmaMs, probeMs := a.nodeLatencyMs(svc.ID, rt)
	if ms <= 0 {
		return "—", p.textDim, ""
	}

	fg := latencyThresholdColor(p, ms)

	tip := ""
	switch {
	case ewmaMs > 0 && probeMs > 0:
		tip = cat.LatencyTooltipBoth(ewmaMs, probeMs)
	case ewmaMs > 0:
		tip = cat.LatencyTooltipEWMA(ewmaMs)
	case probeMs > 0:
		tip = cat.LatencyTooltipProbe(probeMs)
	}
	return fmt.Sprintf("%d ms", ms), fg, tip
}

func latencyThresholdColor(p palette, ms int) ui.Color {
	if ms >= 250 {
		return p.redText
	}
	if ms >= 120 {
		return p.amberText
	}
	return p.greenText
}

func (a *app) renderNodeOverflowMenu(c *ui.Context, panel, anchor ui.Element, p palette, svc config.Service, rt runner.Status, canTest bool) {
	cat := a.catalog()
	styleMenuPopoverPanel(panel, anchor, p, 176)

	panel.Children(func() {
		if popoverMenuItem(c.Key("menu-details"), p, cat.ActionDetailsTelemetry(), p.text, false, false).Clicked() {
			a.openNodeMenuID = ""
			a.activeLogDrawerID = ""
			a.activeNodeDrawerID = svc.ID
		}

		if popoverMenuItem(c.Key("menu-logs"), p, cat.NodeDrawerLogs(), p.text, false, false).Clicked() {
			a.openNodeMenuID = ""
			a.activeNodeDrawerID = ""
			a.activeLogDrawerID = svc.ID
		}

		speedDimmed := !canTest || rt.SpeedTesting
		speedItem := popoverMenuItem(c.Key("menu-speed"), p, cat.ActionDownload(), p.text, speedDimmed, false)
		if !canTest {
			speedItem.Tooltip(cat.TestRequiresRunning())
		}
		if speedItem.Clicked() {
			a.openNodeMenuID = ""
			if !rt.SpeedTesting {
				a.triggerServiceDownloadTest(svc)
			}
		}

		if svc.IsNaiveHTTP2Sidecar() {
			restartItem := popoverMenuItem(c.Key("menu-restart-h2"), p, cat.ActionRestartNode(), p.text, !canTest, false)
			if !canTest {
				restartItem.Tooltip(cat.TestRequiresRunning())
			} else {
				restartItem.Tooltip(cat.ActionRestartH2Tooltip())
			}
			if restartItem.Clicked() && canTest {
				a.openNodeMenuID = ""
				a.restartService(svc)
			}
		}

		ui.Box(c).Height(1).Margin(4, 6, 4, 6).Background(p.borderSubtle)

		pinLabel := cat.ActionPinNode()
		if svc.Pinned {
			pinLabel = cat.ActionUnpinNode()
		}
		if popoverMenuItem(c.Key("menu-pin"), p, pinLabel, p.text, false, false).Clicked() {
			a.togglePinService(svc.ID)
		}

		if len(a.state.Services) > 1 {
			canMoveTop := a.canMoveServiceToTop(svc)
			if popoverMenuItem(c.Key("menu-move-top"), p, cat.ActionMoveNodeToTop(), p.text, !canMoveTop, false).Clicked() && canMoveTop {
				a.moveServiceToTop(svc.ID)
			}
			if a.nodeSortMode() == nodeSortCustom && !a.hasActiveNodeFilters() {
				canUp := a.canMoveServiceBy(svc, -1)
				if popoverMenuItem(c.Key("menu-move-up"), p, cat.ActionMoveNodeUp(), p.text, !canUp, false).Clicked() && canUp {
					a.moveServiceBy(svc.ID, -1)
				}
				canDown := a.canMoveServiceBy(svc, 1)
				if popoverMenuItem(c.Key("menu-move-down"), p, cat.ActionMoveNodeDown(), p.text, !canDown, false).Clicked() && canDown {
					a.moveServiceBy(svc.ID, 1)
				}
			}
		}

		ui.Box(c).Height(1).Margin(4, 6, 4, 6).Background(p.borderSubtle)

		shareTip := svc.ShareURI()
		if shareTip == "" {
			shareTip = cat.NoRemoteConfigured()
		}
		if popoverMenuItem(c.Key("menu-copy-share"), p, cat.ActionCopyNaive(), p.text, false, false).Tooltip(shareTip).Clicked() {
			a.openNodeMenuID = ""
			a.copyShareLink(svc)
		}

		if svc.EffectiveEngine() == config.EngineSidecar {
			displaySvc := resolveRuntimeService(svc, rt)
			localLink := displaySvc.V2rayNSocksURI()
			if popoverMenuItem(c.Key("menu-copy-local"), p, cat.ActionCopyV2rayN(), p.text, false, false).Tooltip(localLink).Clicked() {
				a.openNodeMenuID = ""
				a.copyV2rayNLink(displaySvc)
			}
		}

		if popoverMenuItem(c.Key("menu-clone"), p, cat.ActionClone(), p.text, false, false).Clicked() {
			a.openNodeMenuID = ""
			a.cloneServiceNode(svc)
		}

		ui.Box(c).Height(1).Margin(4, 6, 4, 6).Background(p.borderSubtle)

		if svc.IsBuiltinWarp() {
			popoverMenuItem(c.Key("menu-delete"), p, cat.ActionDeleteNode(), p.redText, true, true).
				Tooltip(cat.BuiltinWarpDeleteTooltip())
		} else {
			if popoverMenuItem(c.Key("menu-delete"), p, cat.ActionDeleteNode(), p.redText, false, true).Clicked() {
				a.openNodeMenuID = ""
				a.openDeleteServiceDialog(svc)
			}
		}
	})
}

func (a *app) buildNodeContextMenu(m *ui.Menu, svc config.Service, rt runner.Status, canTest bool) {
	cat := a.catalog()
	if m.Item(cat.ActionDetailsTelemetry()).Shortcut(0, ui.KeyEnter).Chosen() {
		a.openNodeMenuID = ""
		a.activeLogDrawerID = ""
		a.activeNodeDrawerID = svc.ID
	}
	if m.Item(cat.NodeDrawerLogs()).Chosen() {
		a.openNodeMenuID = ""
		a.activeNodeDrawerID = ""
		a.activeLogDrawerID = svc.ID
	}
	if m.Item(cat.ActionDownload()).Disabled(!canTest || rt.SpeedTesting).Chosen() {
		a.openNodeMenuID = ""
		if !rt.SpeedTesting {
			a.triggerServiceDownloadTest(svc)
		}
	}
	if svc.IsNaiveHTTP2Sidecar() {
		if m.Item(cat.ActionRestartNode()).Disabled(!canTest).Chosen() {
			a.openNodeMenuID = ""
			a.restartService(svc)
		}
	}

	m.Separator()

	pinLabel := cat.ActionPinNode()
	if svc.Pinned {
		pinLabel = cat.ActionUnpinNode()
	}
	if m.Item(pinLabel).Shortcut(0, ui.KeyP).Chosen() {
		a.togglePinService(svc.ID)
	}
	if len(a.state.Services) > 1 {
		if m.Item(cat.ActionMoveNodeToTop()).Disabled(!a.canMoveServiceToTop(svc)).Chosen() {
			a.moveServiceToTop(svc.ID)
		}
		if a.nodeSortMode() == nodeSortCustom && !a.hasActiveNodeFilters() {
			if m.Item(cat.ActionMoveNodeUp()).Shortcut(ui.Alt, ui.KeyUp).Disabled(!a.canMoveServiceBy(svc, -1)).Chosen() {
				a.moveServiceBy(svc.ID, -1)
			}
			if m.Item(cat.ActionMoveNodeDown()).Shortcut(ui.Alt, ui.KeyDown).Disabled(!a.canMoveServiceBy(svc, 1)).Chosen() {
				a.moveServiceBy(svc.ID, 1)
			}
		}
	}

	m.Separator()

	if m.Item(cat.ActionCopyNaive()).Chosen() {
		a.openNodeMenuID = ""
		a.copyShareLink(svc)
	}
	if svc.EffectiveEngine() == config.EngineSidecar {
		displaySvc := resolveRuntimeService(svc, rt)
		if m.Item(cat.ActionCopyV2rayN()).Chosen() {
			a.openNodeMenuID = ""
			a.copyV2rayNLink(displaySvc)
		}
	}
	if m.Item(cat.ActionClone()).Chosen() {
		a.openNodeMenuID = ""
		a.cloneServiceNode(svc)
	}

	m.Separator()

	if m.Item(cat.ActionDeleteNode()).Disabled(svc.IsBuiltinWarp()).Chosen() {
		a.openNodeMenuID = ""
		a.openDeleteServiceDialog(svc)
	}
}

func (a *app) renderServiceErrorStrip(c *ui.Context, p palette, svc config.Service, rt runner.Status) {
	cat := a.catalog()
	isMissingCore, isXray := isMissingCoreError(rt.LastError)
	if !isMissingCore {
		if svc.EffectiveProtocol() == config.ProtoNaive && (a.localVersion == "" || !a.mgr.BinaryExists()) {
			isMissingCore = true
			isXray = false
		} else if svc.EffectiveProtocol() != config.ProtoNaive && (a.localXrayVersion == "" || !a.mgr.XrayBinaryExists()) {
			isMissingCore = true
			isXray = true
		}
	}

	displayErr := rt.LastError
	if isMissingCore {
		if isXray {
			displayErr = cat.CoreMissingXrayError()
		} else {
			displayErr = cat.CoreMissingNaiveError()
		}
	} else if !strings.HasPrefix(rt.LastError, cat.ErrorPrefix()) && !strings.HasPrefix(rt.LastError, "Error:") && !strings.HasPrefix(rt.LastError, "错误:") {
		displayErr = cat.ErrorPrefix() + rt.LastError
	}

	strip := ui.Row(c.Key("error-banner-" + svc.ID)).
		AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(10).
		Padding(8, 0, 0, 0).
		BorderWidth(1, 0, 0, 0).BorderColor(p.borderSubtle)

	strip.Children(func() {
		ui.Row(c).AlignItems(ui.Center).Gap(6).Grow(1).Shrink(1).MinWidth(0).Children(func() {
			ui.Icon(c, iconAlert).Size(13, 13).TextColor(p.redText).Shrink(0)
			ui.Text(c, displayErr).FontSize(11).FontWeight(500).TextColor(p.redText).
				Grow(1).Shrink(1).MinWidth(0).SingleLine().Ellipsis("…").Tooltip(displayErr)
		})

		ui.Row(c).AlignItems(ui.Center).Gap(6).Shrink(0).Children(func() {
			if isMissingCore {
				isUpdating := a.updatingCore
				if isXray {
					isUpdating = a.updatingXrayCore
				}
				btnLabel := cat.ActionInstallCoreShort()
				if isUpdating {
					btnLabel = cat.CoreDownloading()
				}
				btnInstall := ui.ButtonBase(c.Key("btn-install-core-" + svc.ID)).
					Label("btn-install-core-" + svc.ID).
					Padding(4, 8, 4, 8).Radius(6).
					Background(p.accent).
					Tooltip(cat.EngineStatusPillHint()).
					Children(func() {
						ui.Text(c, btnLabel).FontSize(11).FontWeight(600).TextColor(ui.RGB(255, 255, 255)).NoWrap()
					})
				if !isUpdating && btnInstall.Clicked() {
					if isXray {
						a.triggerSeamlessXrayUpdate()
					} else {
						a.triggerSeamlessUpdate()
					}
				}

				btnSettings := compactStripButton(c.Key("btn-goto-settings-"+svc.ID), p, "btn-goto-settings-"+svc.ID, cat.ActionGoToSettings(), p.text).
					Tooltip(cat.ActionGoToSettings())
				if btnSettings.Clicked() {
					a.activeTab = TabSettings
					a.settingsSubTab = 2
				}
			}

			if compactStripButton(c.Key("btn-error-logs-"+svc.ID), p, "btn-error-logs-"+svc.ID, cat.ActionLogs(), p.text).Clicked() {
				a.openNodeMenuID = ""
				a.activeNodeDrawerID = ""
				a.activeLogDrawerID = svc.ID
			}

			btnCopy := ui.ButtonBase(c.Key("btn-copy-error-" + svc.ID)).
				Label("btn-copy-error-" + svc.ID).
				Size(24, 24).Radius(6).
				Background(ui.Transparent).
				Tooltip(cat.ActionCopyError())
			if btnCopy.Hovered() {
				btnCopy.Background(p.elevated)
			}
			btnCopy.Children(func() {
				ui.Icon(c, iconCopy).Size(13, 13).TextColor(p.textMuted)
			})
			if btnCopy.Clicked() {
				copyText := rt.LastError
				if isMissingCore && displayErr != "" {
					copyText = displayErr
				}
				a.writeClipboard(copyText, cat.ToastErrorCopied())
			}
		})
	})
	_ = strip.Clicked()
}

func (a *app) renderServiceUnhealthyStrip(c *ui.Context, p palette, svc config.Service, rt runner.Status) {
	cat := a.catalog()
	hint, isWarp, _ := a.diagnoseNodeUnhealthy(svc, rt)

	strip := ui.Row(c.Key("unhealthy-banner-" + svc.ID)).
		AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(10).
		Padding(8, 0, 0, 0).
		BorderWidth(1, 0, 0, 0).BorderColor(p.borderSubtle)

	strip.Children(func() {
		ui.Row(c).AlignItems(ui.Center).Gap(6).Grow(1).Shrink(1).MinWidth(0).Children(func() {
			ui.Icon(c, iconAlert).Size(13, 13).TextColor(p.amberText).Shrink(0)
			ui.Text(c, cat.StatusUnhealthy()).FontSize(11).FontWeight(700).TextColor(p.amberText).NoWrap().Shrink(0)
			ui.Text(c, "·").FontSize(11).TextColor(p.amberText.Alpha(0.6)).NoWrap().Shrink(0)
			ui.Text(c, cat.NodeUnhealthyDiagnosticTitle()).FontSize(11).FontWeight(600).TextColor(p.amberText).NoWrap().Shrink(0)
			ui.Text(c, hint).FontSize(11).TextColor(p.textMuted).
				Grow(1).Shrink(1).MinWidth(0).SingleLine().Ellipsis("…").Tooltip(hint)
		})

		ui.Row(c).AlignItems(ui.Center).Gap(6).Shrink(0).Children(func() {
			if compactStripButton(c.Key("btn-unhealthy-logs-"+svc.ID), p, "btn-unhealthy-logs-"+svc.ID, cat.ActionLogs(), p.textMuted).Clicked() {
				a.openNodeMenuID = ""
				a.activeNodeDrawerID = ""
				a.activeLogDrawerID = svc.ID
			}

			if isWarp {
				btnCF := compactStripButton(c.Key("btn-goto-cloudflare-"+svc.ID), p, "btn-goto-cloudflare-"+svc.ID, cat.ActionGoToCloudflare(), p.text).
					Tooltip(cat.ActionGoToCloudflare())
				if btnCF.Clicked() {
					a.activeTab = TabCloudflare
				}
			}
		})
	})
	_ = strip.Clicked()
}

func nodeProtocolDisplayName(p config.Protocol) string {
	switch p {
	case config.ProtoNaive:
		return "Naive"
	case config.ProtoVLESS:
		return "VLESS"
	case config.ProtoVMess:
		return "VMess"
	case config.ProtoTrojan:
		return "Trojan"
	case config.ProtoShadowsocks:
		return "Shadowsocks"
	case config.ProtoHysteria2:
		return "Hysteria2"
	case config.ProtoTUIC:
		return "TUIC"
	case config.ProtoSOCKS5:
		return "SOCKS5"
	case config.ProtoHTTP:
		return "HTTP"
	case config.ProtoWARP:
		return "WARP"
	default:
		return strings.ToUpper(string(p))
	}
}

// resolveRuntimeService substitutes an active sidecar's auto-allocated loopback
// port (:0 or empty listen) with rt.AllocatedPort for UI display and link copy.
func resolveRuntimeService(svc config.Service, rt runner.Status) config.Service {
	if svc.EffectiveEngine() != config.EngineSidecar {
		return svc
	}
	isActive := rt.State == runner.StateRunning || rt.State == runner.StateStarting
	if !isActive || rt.AllocatedPort <= 0 {
		return svc
	}
	primary := svc.PrimaryListen()
	ep, parseErr := config.ParseListenURI(primary)
	if parseErr == nil && ep.Port > 0 {
		return svc
	}
	proto := "socks"
	host := "127.0.0.1"
	auth := ""
	if parseErr == nil {
		if ep.Proto != "" {
			proto = ep.Proto
		}
		if ep.Addr != "" && ep.Addr != "0.0.0.0" && ep.Addr != "::" {
			host = ep.Addr
		}
		if ep.User != "" || ep.Pass != "" {
			if ep.Pass != "" {
				auth = url.UserPassword(ep.User, ep.Pass).String() + "@"
			} else {
				auth = url.PathEscape(ep.User) + "@"
			}
		}
	}
	resolved := fmt.Sprintf("%s://%s%s", proto, auth, net.JoinHostPort(host, strconv.Itoa(rt.AllocatedPort)))
	if len(svc.Listens) == 0 {
		svc.Listens = []string{resolved}
	} else {
		listens := make([]string, len(svc.Listens))
		copy(listens, svc.Listens)
		listens[0] = resolved
		svc.Listens = listens
	}
	return svc
}

func (a *app) resolveDisplayService(svc config.Service) config.Service {
	if a == nil || a.mgr == nil {
		return svc
	}
	return resolveRuntimeService(svc, a.mgr.StatusOf(svc.ID))
}

func nodeCompactMeta(svc config.Service) string {
	engine := "Sing-Box"
	if svc.EffectiveEngine() == config.EngineSidecar {
		engine = "Sidecar"
	}
	meta := nodeProtocolDisplayName(svc.EffectiveProtocol()) + " · " + engine
	if svc.EffectiveEngine() == config.EngineSidecar {
		if ep, err := config.ParseListenURI(svc.PrimaryListen()); err == nil && ep.Port > 0 {
			meta += fmt.Sprintf(" (:%d)", ep.Port)
		}
	}
	return meta
}

func nodeProtocolEngineLabel(svc config.Service) string {
	protoStr := strings.ToUpper(string(svc.EffectiveProtocol()))
	engineStr := "SING-BOX"
	if svc.EffectiveEngine() == config.EngineSidecar {
		engineStr = "SIDECAR"
	}
	return protoStr + " · " + engineStr
}

func (a *app) warpTransportPillLabel(svc config.Service) string {
	if svc.EffectiveProtocol() == config.ProtoWARP && svc.WARPConfig != nil && svc.WARPConfig.Transport == config.WarpTransportAuto {
		return "WARP · AUTO"
	}
	if svc.EffectiveProtocol() != config.ProtoWARP && svc.IsTCPOnlyProxy() {
		return "WARP · MASQUE H2"
	}
	if boxengine.ResolveServiceWarpMode(svc, &a.state.Cloudflare) == warp.ModeWireGuard {
		return "WARP · WG"
	}
	return "WARP · MASQUE"
}

func isWarpUnreachable(errText string) bool {
	return isWarpTunnelError(errText)
}

func isMissingCoreError(errText string) (missing bool, isXray bool) {
	if errText == "" {
		return false, false
	}
	lower := strings.ToLower(errText)
	if strings.Contains(errText, "xray 核心") || strings.Contains(lower, "xray core") || (strings.Contains(lower, "xray") && (strings.Contains(errText, "不存在") || strings.Contains(errText, "未找到") || strings.Contains(lower, "not found"))) {
		return true, true
	}
	if strings.Contains(errText, "naive 核心") || strings.Contains(lower, "naive core") || (strings.Contains(lower, "naive") && (strings.Contains(errText, "不存在") || strings.Contains(errText, "未找到") || strings.Contains(lower, "not found"))) {
		return true, false
	}
	return false, false
}

// stripEndpointSchemes removes "scheme://" from every hop of a compact endpoint
// chain ("a://h:1 → b://h:2 → WARP"), leaving host:port. The protocol is
// already shown in the metadata label next to it.
func stripEndpointSchemes(ep string) string {
	parts := strings.Split(ep, " → ")
	for i, part := range parts {
		if idx := strings.Index(part, "://"); idx >= 0 {
			parts[i] = part[idx+3:]
		}
	}
	return strings.Join(parts, " → ")
}

package app

import (
	"fmt"
	"slices"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"naive-client/internal/boxengine"
	"naive-client/internal/config"
	"naive-client/internal/runner"
	"naive-client/internal/warp"
	"naive-client/locales"
)

var (
	styleMainRoot = s.Of(
		s.Width(s.Fill),
		s.Height(s.Fill),
		s.Align(s.Stretch),
	)
	styleMainPane = s.Of(
		s.Grow(1),
		s.MinWidth(0),
		s.Background(pal.surface),
	)
	styleTagFilterBar = s.Of(
		s.Align(s.Center),
		s.Justify(s.SpaceBetween),
		s.Gap(12),
		s.Padding(8, 18, 8, 18),
		s.Background(pal.surface),
		s.BorderWidth(0, 0, 1, 0),
		s.BorderColor(pal.borderSubtle),
	)
	styleFilterChipBase = s.Of(
		s.PaddingX(10),
		s.PaddingY(4),
		s.Radius(6),
		s.Hover(s.Background(pal.elevated)),
	)
	styleSortSelectTrigger = s.Of(
		s.Height(26),
		s.Padding(0, 8, 0, 8),
		s.Radius(6),
		s.Background(pal.card),
		s.BorderWidth(1),
		s.BorderColor(pal.borderSubtle),
		s.Hover(s.Background(pal.cardHover), s.BorderColor(pal.border)),
	)
	styleSortSelectPanel = s.Of(
		s.Direction(s.Vertical),
		s.Gap(2),
		s.MinWidth(148),
		s.Margin(4, 0, 0, 0),
		s.Padding(4),
		s.Radius(dsRadiusLG),
		s.Background(pal.card),
		s.BorderWidth(1),
		s.BorderColor(pal.border),
		s.Shadow(pal.popoverShadow()),
	)
	styleSortSelectOption = s.Of(
		s.Width(s.Fill),
		s.Height(28),
		s.PaddingX(10),
		s.Radius(6),
		s.Align(s.Center),
		s.Justify(s.SpaceBetween),
		s.Gap(8),
		s.TextColor(pal.textMuted),
		s.Hover(s.Background(pal.elevated), s.TextColor(pal.text)),
		s.Focused(s.Background(pal.elevated), s.TextColor(pal.text)),
		s.Checked(s.TextColor(pal.text)),
	)
	styleServiceListContainer = s.Of(
		s.Grow(1),
		s.Width(s.Fill),
		s.Height(s.Fill),
		s.MinHeight(0),
		s.Padding(14, 18, 18, 18),
		s.Gap(8),
	)
	styleServiceCardBase = s.Of(
		s.Width(s.Fill),
		s.Gap(10),
		s.Radius(12),
		s.Background(pal.card),
		s.BorderWidth(1),
		s.Hover(s.Background(pal.cardHover)),
	)
	stylePinBtnBase = s.Of(
		s.Width(28),
		s.Height(28),
		s.Radius(7),
		s.Align(s.Center),
		s.Justify(s.Center),
		s.Cursor(s.CursorPointer),
		s.Hover(s.Background(pal.elevated)),
	)
	stylePinBtnPinned = s.Of(
		s.Width(28),
		s.Height(28),
		s.Radius(7),
		s.Align(s.Center),
		s.Justify(s.Center),
		s.Cursor(s.CursorPointer),
		s.Background(pal.accentBg),
		s.Hover(s.Background(pal.accent.Alpha(0.22))),
	)
	styleServiceStrip = s.Of(
		s.Align(s.Center),
		s.Justify(s.SpaceBetween),
		s.Gap(10),
		s.Padding(8, 0, 0, 0),
		s.BorderWidth(1, 0, 0, 0),
		s.BorderColor(pal.borderSubtle),
	)
)

func (a *app) view() {
	c := ui.Current()
	a.attachUIContext(c)
	ui.OnCleanup(func() {
		a.detachUIContext(c)
	})

	a.bindThemeWatch(c)

	// Tab-change side effects handled in Watch (never in view body).
	ui.Watch(a.sig.activeTab.Get, func(tab, prev TabID) {
		if tab != TabDashboard {
			a.setDashboardLanesExpanded(false)
			a.setDashboardMapExpanded(false)
			a.setDashboardFailureDrawerOpen(false)
			a.setDashboardEwmaHelpOpen(false)
			a.setDashboardHoveredMap("", "")
		}
		if tab != TabNodes {
			a.setOpenNodeMenuID("")
			a.setOpenBatchMenu(false)
		}
		if tab != TabRouting {
			a.openRoutingMoreMenu = false
			a.showRoutingStrategyHelp = false
			if a.sig.openRoutingMoreMenu != nil {
				a.sig.openRoutingMoreMenu.Set(false)
			}
			if a.sig.showRoutingStrategyHelp != nil {
				a.sig.showRoutingStrategyHelp.Set(false)
			}
		}
		if tab != TabInsights {
			a.setInsightsShowManageRules(false)
		}
		if tab != TabSettings {
			a.dnsStrategyHelpOpen = false
			a.dnsOptimisticHelpOpen = false
			if a.sig.dnsStrategyHelpOpen != nil {
				a.sig.dnsStrategyHelpOpen.Set(false)
			}
			if a.sig.dnsOptimisticHelpOpen != nil {
				a.sig.dnsOptimisticHelpOpen.Set(false)
			}
		}
		if tab == TabNodes && prev != TabNodes && a.nodeSortMode() == nodeSortLatency {
			a.refreshLatencySortSnapshot()
		}
		a.lastRenderedTab = tab
	})

	ui.Shortcut(0, ui.KeyEscape, func() {
		a.setDashboardLanesExpanded(false)
		a.setDashboardMapExpanded(false)
		a.setDashboardFailureDrawerOpen(false)
		a.setDashboardEwmaHelpOpen(false)
		if a.activeLogDrawerID != "" {
			a.dismissLogDrawer()
		}
		if a.activeRuleDrawerID != "" {
			a.setActiveRuleDrawerID("")
		}
		if a.activeNodeDrawerID != "" {
			a.setActiveNodeDrawerID("")
		}
		a.openRoutingMoreMenu = false
		a.showRoutingStrategyHelp = false
		a.dnsStrategyHelpOpen = false
		a.dnsOptimisticHelpOpen = false
		if a.sig.openRoutingMoreMenu != nil {
			a.sig.openRoutingMoreMenu.Set(false)
		}
		if a.sig.showRoutingStrategyHelp != nil {
			a.sig.showRoutingStrategyHelp.Set(false)
		}
		if a.sig.dnsStrategyHelpOpen != nil {
			a.sig.dnsStrategyHelpOpen.Set(false)
		}
		if a.sig.dnsOptimisticHelpOpen != nil {
			a.sig.dnsOptimisticHelpOpen.Set(false)
		}
		a.setSelectedNodeID("")
	})
	ui.Shortcut(ui.Cmd, ui.Key1, func() { a.setActiveTab(TabDashboard) })
	ui.Shortcut(ui.Cmd, ui.Key2, func() { a.setActiveTab(TabNodes) })
	ui.Shortcut(ui.Cmd, ui.Key3, func() { a.setActiveTab(TabRouting) })
	ui.Shortcut(ui.Cmd, ui.Key4, func() { a.setActiveTab(TabInsights) })
	ui.Shortcut(ui.Cmd, ui.Key5, func() { a.setActiveTab(TabTailnet) })
	ui.Shortcut(ui.Cmd, ui.Key6, func() { a.setActiveTab(TabCloudflare) })
	ui.Shortcut(ui.Cmd, ui.Key7, func() { a.setActiveTab(TabLogs) })
	ui.Shortcut(ui.Cmd, ui.Key8, func() { a.setActiveTab(TabSettings) })
	ui.Shortcut(ui.Cmd, ui.KeyComma, func() { a.setActiveTab(TabSettings) })
	ui.Shortcut(ui.Cmd, ui.KeyB, func() { a.toggleSidebar() })
	ui.Shortcut(ui.Cmd, ui.KeyN, func() { a.openCreateServiceDialog() })
	ui.Shortcut(ui.Cmd|ui.Shift, ui.KeyV, func() { a.openImportDialog() })
	ui.Shortcut(ui.Cmd, ui.KeyR, func() { a.triggerCheckUpdate(true) })
	ui.Shortcut(ui.Cmd, ui.KeyQ, func() { a.quitApp() })

	ui.Row().Style(styleMainRoot).Children(func() {
		a.renderSidebar()

		ui.Column().Key("main").Style(styleMainPane).Children(func() {
			ui.DynamicOn(a.sig.activeTab.Get, func(tab TabID) {
				switch tab {
				case TabDashboard:
					a.renderDashboardPage()
				case TabNodes:
					a.renderToolbar()
					a.renderTagFilterBar()
					a.renderServiceList()
				case TabSettings:
					a.renderSettingsPage()
				case TabRouting:
					a.renderRoutingPage()
				case TabInsights:
					a.renderInsightsPage()
				case TabTailnet:
					a.renderTailnetPage()
				case TabCloudflare:
					a.renderCloudflarePage()
				case TabLogs:
					a.renderLogsPage()
				}
			})
		})
	})

	a.renderDashboardFailureDrawer()
	a.renderLogDrawer()
	a.renderRuleDrawer()
	a.renderNodeDrawer()

	a.renderEditorDrawer()
	a.renderImportDialog()
	a.renderDeleteDialog()
	a.renderRuleEditorDrawer()
	a.renderInsightsManageRulesDrawer()
}

// bindThemeWatch keeps the window's theme synchronized with a.sig.appearance.
// In "system" mode, SetThemes hands system light/dark tracking directly to MyGo.
func (a *app) bindThemeWatch(c *ui.Context) {
	ui.Watch(a.sig.appearance.Get, func(mode, _ string) {
		switch mode {
		case appearanceDark:
			c.SetTheme(appDarkTheme)
		case appearanceLight:
			c.SetTheme(appLightTheme)
		default:
			c.SetThemes(appLightTheme, appDarkTheme)
		}
	})
}

func (a *app) renderPlaceholderPage[T, D ui.StringValue](title T, desc D) {
	ui.Column().Style(
		s.Align(s.Center), s.Justify(s.Center),
		s.Grow(1), s.Width(s.Fill), s.Height(s.Fill), s.Gap(10),
	).Children(func() {
		ui.Text(title).Style(s.FontSize(16), s.FontWeight(s.Bold), s.TextColor(pal.text))
		ui.Text(desc).Style(s.FontSize(12), s.TextColor(pal.textMuted))
	})
}

func (a *app) renderToolbar() {
	totalCountMemo := ui.NewMemo(func() int { return len(a.sig.services.Get()) })

	// Sync search query and batch popover open signal edits back to plain fields used by business helpers.
	ui.Watch(a.sig.searchQuery.Get, func(q, _ string) { a.searchQuery = q })
	ui.Watch(a.sig.openBatchMenu.Get, func(open, _ bool) { a.openBatchMenu = open })

	dsPageHeader("nodes-header", false, func() {
		// Left: Page title & quiet tabular running summary
		ui.Row().Style(s.Align(s.Center), s.Gap(10), s.MinWidth(0), s.Shrink(1)).Children(func() {
			dsPageTitle(func() string { return a.catalogTracked().NavNodes() })
			ui.Show(func() bool { return totalCountMemo.Get() > 0 }, func() {
				ui.Text(func() string {
					return a.catalogTracked().NodesRunningSummary(a.sig.runningCount.Get(), totalCountMemo.Get())
				}).Style(s.FontSize(dsFontBody), s.FontFeatures("tnum"), s.TextColor(pal.textMuted), s.NoWrap(true))
			})
		})
	}, func() {
		// Right: Search + quiet secondary actions + optional batch overflow + single primary CTA
		ui.Row().Style(s.Align(s.Center), s.Gap(dsSpaceSM), s.NoShrink(true)).Children(func() {
			ui.Show(func() bool { return totalCountMemo.Get() > 0 }, func() {
				sf := ui.SearchField(a.sig.searchQuery).Placeholder(func() string { return a.catalogTracked().SearchPlaceholder() })
				sf.Key("input-nodes-search").
					Ref(&a.nodeSearchInput).
					Label(func() string { return a.catalogTracked().SearchPlaceholder() }).
					Style(s.Width(164), s.Height(32), s.Radius(8), s.FontSize(12), s.Background(pal.card))

				batchDimmed := func() bool {
					return a.sig.runningCount.Get() == 0 && !a.sig.batchTesting.Get()
				}
				quietToolbarButtonReactive(
					iconBolt,
					func() string {
						if a.sig.batchTesting.Get() {
							if stage := a.sig.batchStage.Get(); stage != "" {
								return stage
							}
						}
						return a.catalogTracked().ActionBatchTestShort()
					},
					batchDimmed,
				).
					Key("btn-batch-test").
					Tooltip(func() string {
						cat := a.catalogTracked()
						if batchDimmed() {
							return cat.TestRequiresRunning()
						}
						return cat.BatchTestTooltip()
					}).
					OnClick(func() {
						a.setOpenNodeMenuID("")
						a.setOpenBatchMenu(false)
						a.triggerBatchTest()
					})
			})

			quietToolbarButton(nil, func() string { return a.catalogTracked().ActionImportShort() }, false).
				Key("btn-import-service").
				Tooltip(func() string { return a.catalogTracked().ImportFromClipboard() }).
				OnClick(func() {
					a.setOpenNodeMenuID("")
					a.setOpenBatchMenu(false)
					a.openImportDialog()
				})

			ui.Show(func() bool { return totalCountMemo.Get() > 1 }, func() {
				batchMoreBtn := quietToolbarIconButtonReactive(
					iconMore,
					func() string { return a.catalogTracked().BatchActionsLabel() },
					a.sig.openBatchMenu.Get,
				).
					Key("btn-batch-actions").
					Tooltip(func() string { return a.catalogTracked().BatchActionsLabel() }).
					OnClick(func() {
						a.setOpenNodeMenuID("")
						a.setOpenBatchMenu(!a.sig.openBatchMenu.Peek())
					})

				ui.PopoverBase(batchMoreBtn, a.sig.openBatchMenu, func(panel ui.Element) {
					styleMenuPopoverPanel(panel, 156)
					panel.Children(func() {
						allRunning := a.sig.runningCount.Peek() == totalCountMemo.Peek()
						startAllItem := popoverMenuItem(
							func() string { return a.catalogTracked().ActionStartAll() },
							pal.text, allRunning, false,
						).Key("menu-start-all").OnClick(func() {
							a.setOpenBatchMenu(false)
							a.startAllServices()
						})
						if allRunning {
							startAllItem.Tooltip(func() string { return a.catalogTracked().AllRunningTip() })
						}

						allStopped := a.sig.runningCount.Peek() == 0
						stopAllItem := popoverMenuItem(
							func() string { return a.catalogTracked().ActionStopAll() },
							pal.text, allStopped, false,
						).Key("menu-stop-all").OnClick(func() {
							a.setOpenBatchMenu(false)
							a.stopAllServices()
						})
						if allStopped {
							stopAllItem.Tooltip(func() string { return a.catalogTracked().AllStoppedTip() })
						}
					})
				}, ui.Placement{Side: ui.SideBottom, Align: s.End, Offset: 4})
			})

			primaryPillButton(iconPlus, func() string { return a.catalogTracked().NewNode() }, pal.accent, false).
				Key("btn-new-service").
				OnClick(func() {
					a.setOpenNodeMenuID("")
					a.setOpenBatchMenu(false)
					a.openCreateServiceDialog()
				})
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

func (a *app) filteredServicesTracked() []config.Service {
	_ = a.sig.services.Get()
	_ = a.sig.nodeSortMode.Get()
	_ = a.sig.latencySortRev.Get()
	q := strings.ToLower(strings.TrimSpace(a.sig.searchQuery.Get()))
	tag := a.sig.activeTagFilter.Get()
	onlyRunning := a.sig.onlyRunningFilter.Get()
	if onlyRunning {
		_ = a.sig.runningIDs.Get()
		_ = a.sig.serviceStatusRev.Get()
	}

	ordered := a.orderedServices()
	if tag == "" && !onlyRunning && q == "" {
		return ordered
	}
	var filtered []config.Service
	for _, svc := range ordered {
		if tag != "" && !serviceHasTag(svc, tag) {
			continue
		}
		if onlyRunning && !a.isServiceActive(svc.ID) {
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

func (a *app) renderTagFilterBar() {
	tagsMemo := ui.NewMemoFunc(func() []string {
		_ = a.sig.services.Get()
		return a.allKnownServiceTags()
	}, slices.Equal)

	ui.Show(func() bool { return len(a.sig.services.Get()) > 0 }, func() {
		ui.Row().Key("tag-filter-bar").Style(styleTagFilterBar).Children(func() {
			// Left: Status + Tag filter chips
			ui.Row().Style(s.Align(s.Center), s.Gap(4), s.Wrap(true), s.Grow(1), s.MinWidth(0)).Children(func() {
				filterTagChip(
					"filter-tag-all",
					func() string { return a.catalogTracked().TagFilterAll() },
					func() int { return len(a.sig.services.Get()) },
					func() bool { return a.sig.activeTagFilter.Get() == "" && !a.sig.onlyRunningFilter.Get() },
					func() {
						a.setActiveTagFilter("")
						a.setOnlyRunningFilter(false)
					},
				)
				filterTagChip(
					"filter-only-running",
					func() string { return a.catalogTracked().FilterOnlyRunning() },
					a.sig.runningCount.Get,
					a.sig.onlyRunningFilter.Get,
					func() {
						a.setOnlyRunningFilter(!a.sig.onlyRunningFilter.Peek())
					},
				)

				ui.Show(func() bool { return len(tagsMemo.Get()) > 0 }, func() {
					ui.Box().Style(s.Width(1), s.Height(14), s.Margin(0, 4, 0, 4), s.Background(pal.borderSubtle), s.NoShrink(true))
				})

				ui.For(tagsMemo, func(tag string) string { return strings.ToLower(tag) }, func(tag string) {
					filterTagChip(
						"filter-tag-"+strings.ToLower(tag),
						func() string { return "#" + tag },
						func() int {
							count := 0
							for _, svc := range a.sig.services.Get() {
								if serviceHasTag(svc, tag) {
									count++
								}
							}
							return count
						},
						func() bool { return strings.EqualFold(a.sig.activeTagFilter.Get(), tag) },
						func() {
							if strings.EqualFold(a.sig.activeTagFilter.Peek(), tag) {
								a.setActiveTagFilter("")
							} else {
								a.setActiveTagFilter(tag)
							}
						},
					)
				})
			})

			// Right: Persisted sort mode selector (only meaningful with 2+ nodes)
			ui.Show(func() bool { return len(a.sig.services.Get()) > 1 }, func() {
				ui.Row().Style(s.Align(s.Center), s.Gap(4), s.NoShrink(true)).Children(func() {
					ui.Show(func() bool { return a.sig.nodeSortMode.Get() == nodeSortLatency }, func() {
						ui.ButtonBase().
							Key("btn-nodes-sort-refresh").
							Label("btn-nodes-sort-refresh").
							Tooltip(func() string { return a.catalogTracked().NodesSortRefreshOrder() }).
							Style(
								s.Width(26), s.Height(26), s.Radius(6),
								s.Align(s.Center), s.Justify(s.Center),
								s.Background(s.Transparent),
								s.Cursor(s.CursorPointer),
								s.Hover(s.Background(pal.elevated)),
							).
							OnClick(a.refreshLatencySortSnapshot).
							Children(func() {
								ui.Icon(iconRefresh).Style(s.Width(12), s.Height(12), s.TextColor(pal.textMuted))
							})
					})
					a.renderNodeSortSelect()
				})
			})
		})
	})
}

func (a *app) renderNodeSortSelect() {
	options := []struct {
		key   string
		label func() string
	}{
		{nodeSortCustom, func() string { return a.catalogTracked().NodesSortCustom() }},
		{nodeSortLatency, func() string { return a.catalogTracked().NodesSortLatency() }},
		{nodeSortName, func() string { return a.catalogTracked().NodesSortName() }},
	}

	sel := ui.SelectBase(a.sig.nodeSortMode)
	sel.Trigger.
		Key("select-nodes-sort").
		Label("select-nodes-sort").
		Tooltip(func() string { return a.catalogTracked().NodesSortLabel() }).
		Style(styleSortSelectTrigger).
		OnChange(func() {
			a.setNodeSortMode(a.sig.nodeSortMode.Peek())
		}).
		Children(func() {
			ui.Row().Style(s.Align(s.Center), s.Gap(5)).Children(func() {
				ui.Text(func() string { return a.catalogTracked().NodesSortLabel() }).
					Style(s.FontSize(11), s.TextColor(pal.textDim), s.NoWrap(true))
				ui.Text(func() string {
					activeKey := normalizeNodeSortMode(a.sig.nodeSortMode.Get())
					for _, opt := range options {
						if opt.key == activeKey {
							return opt.label()
						}
					}
					return options[0].label()
				}).Style(s.FontSize(12), s.FontWeight(s.Medium), s.TextColor(pal.text), s.NoWrap(true))
				ui.Icon(iconChevronDown).Style(s.Width(12), s.Height(12), s.TextColor(pal.textMuted))
			})
		})

	sel.Popup(func(panel ui.Element) {
		panel.Style(styleSortSelectPanel)
		for _, item := range options {
			key := item.key
			lblFn := item.label
			opt := sel.Item(key).
				Label("btn-nodes-sort-" + key).
				Style(styleSortSelectOption)
			opt.Children(func() {
				ui.Text(lblFn).Style(s.FontSize(12), s.FontWeight(s.Medium), s.NoWrap(true))
				ui.Show(func() bool { return normalizeNodeSortMode(a.sig.nodeSortMode.Get()) == key }, func() {
					statusDot(pal.accent)
				})
			})
		}
	}, ui.Placement{Side: ui.SideBottom, Align: s.End, Offset: 4})
}

func filterTagChip(key string, label func() string, count func() int, active func() bool, onClick func()) {
	fgFn := func() s.Color {
		if active() {
			return pal.accentText
		}
		return pal.textMuted
	}
	ui.ButtonBase().
		Key(key).
		Style(
			styleFilterChipBase,
			s.Background(func() s.Color {
				if active() {
					return pal.accentBg
				}
				return s.Transparent
			}),
		).
		OnClick(onClick).
		Children(func() {
			ui.Row().Style(s.Align(s.Center), s.Gap(5)).Children(func() {
				ui.Text(label).Style(
					s.FontSize(12),
					s.FontWeight(func() s.Weight {
						if active() {
							return s.Semibold
						}
						return s.Medium
					}),
					s.TextColor(fgFn),
					s.NoWrap(true),
				)
				ui.Text(func() string { return fmt.Sprint(count()) }).Style(
					s.FontSize(11),
					s.FontFeatures("tnum"),
					s.TextColor(func() s.Color { return fgFn().Alpha(0.7) }),
					s.NoWrap(true),
				)
			})
		})
}

func (a *app) renderServiceList() {
	visibleMemo := ui.NewMemoFunc(a.filteredServicesTracked, nil)
	a.registerNodeListShortcuts(visibleMemo)

	isEmpty := func() bool {
		return len(a.sig.services.Get()) == 0 || len(visibleMemo.Get()) == 0
	}

	ui.Show(isEmpty, func() {
		ui.ScrollView().Key("service-scroll").Style(styleServiceListContainer).Children(func() {
			ui.Show(func() bool { return len(a.sig.services.Get()) == 0 }, func() {
				a.renderEmptyState()
			}, func() {
				ui.Column().Key("filter-empty-state").Style(
					s.Align(s.Center), s.Justify(s.Center),
					s.Padding(36), s.Gap(10),
					s.Radius(12), s.Background(pal.card), s.BorderWidth(1), s.BorderColor(pal.borderSubtle),
				).Children(func() {
					ui.Text(func() string {
						cat := a.catalogTracked()
						tag := a.sig.activeTagFilter.Get()
						if tag != "" && strings.TrimSpace(a.sig.searchQuery.Get()) == "" && !a.sig.onlyRunningFilter.Get() {
							return cat.EmptyNodesWithTag(tag)
						}
						return cat.EmptyFilteredNodes()
					}).Style(s.FontSize(13), s.FontWeight(s.Semibold), s.TextColor(pal.textMuted))

					ui.ButtonBase().
						Key("btn-clear-tag-filter").
						Style(
							s.PaddingX(10), s.PaddingY(4), s.Radius(6),
							s.Background(s.Transparent),
							s.Hover(s.Background(pal.accentBg)),
						).
						OnClick(func() {
							a.setActiveTagFilter("")
							a.setSearchQuery("")
							a.setOnlyRunningFilter(false)
						}).
						Children(func() {
							ui.Text(func() string { return a.catalogTracked().ResetFilters() }).
								Style(s.FontSize(12), s.FontWeight(s.Medium), s.TextColor(pal.accentText))
						})
				})
			})
		})
	}, func() {
		ui.Show(func() bool {
			_ = a.sig.serviceStatusRev.Get()
			_ = a.sig.telemetryRev.Get()
			visible := visibleMemo.Get()
			return a.sig.nodeSortMode.Get() == nodeSortLatency && len(visible) > 1 && a.countServicesWithLatency(visible) == 0
		}, func() {
			ui.Row().Key("nodes-latency-empty-hint").Style(
				s.Align(s.Center), s.Gap(6),
				s.Padding(6, 18, 6, 18),
				s.Background(pal.surface),
				s.BorderWidth(0, 0, 1, 0), s.BorderColor(pal.borderSubtle),
			).Children(func() {
				ui.Icon(iconInfo).Style(s.Width(12), s.Height(12), s.TextColor(pal.textDim), s.NoShrink(true))
				ui.Text(func() string { return a.catalogTracked().NodesSortLatencyNoData() }).
					Style(s.FontSize(11), s.TextColor(pal.textMuted))
			})
		})

		canDragMemo := ui.NewMemo(func() bool {
			visible := visibleMemo.Get()
			mode := a.sig.nodeSortMode.Get()
			hasFilters := a.sig.activeTagFilter.Get() != "" ||
				a.sig.onlyRunningFilter.Get() ||
				strings.TrimSpace(a.sig.searchQuery.Get()) != ""
			return mode == nodeSortCustom && !hasFilters && len(visible) > 1
		})

		pinnedCountMemo := ui.NewMemo(func() int {
			n := 0
			for _, svc := range visibleMemo.Get() {
				if svc.Pinned {
					n++
				}
			}
			return n
		})

		selectedSel := ui.NewSelector(a.sig.selectedNodeID)
		openMenuSel := ui.NewSelector(a.sig.openNodeMenuID)

		ui.DynamicOn(canDragMemo.Get, func(canDrag bool) {
			list := ui.List(visibleMemo, func(svc config.Service) string { return svc.ID }, func(svc config.Service, r ui.ListRow) {
				svcID := svc.ID
				ui.Column().Style(s.Width(s.Fill)).Children(func() {
					a.renderServiceCard(svcID, svc, canDrag, selectedSel, openMenuSel)
					ui.Show(func() bool {
						pc := pinnedCountMemo.Get()
						vis := visibleMemo.Get()
						idx := r.Index()
						return pc > 0 && pc < len(vis) && idx == pc-1
					}, func() {
						ui.Row().Key("pinned-section-divider").Style(s.Width(s.Fill), s.Padding(8, 6, 0, 6)).Children(func() {
							ui.Box().Style(s.Grow(1), s.Height(1), s.Background(pal.border))
						})
					})
				})
			}).
				KeepOffset(true).
				MoveAnimation(nodeListMoveAnim)

			if canDrag {
				list.Reorder(func(rows []int, to int) {
					a.reorderVisibleServices(visibleMemo.Peek(), rows, to)
				})
			}

			list.Key("service-list")
			list.Style(styleServiceListContainer)
			a.serviceList = list
			ui.OnCleanup(func() {
				if a.serviceList == list {
					a.serviceList = nil
				}
			})
		})
	})
}

func (a *app) hasNodeListOverlayOpen() bool {
	return a.editor.open || a.importDlg.open || a.deleteDlg.open ||
		a.activeNodeDrawerID != "" || a.activeLogDrawerID != "" || a.activeRuleDrawerID != ""
}

func (a *app) registerNodeListShortcuts(visibleMemo *ui.Memo[[]config.Service]) {
	ui.Shortcut(ui.Cmd, ui.KeyF, func() {
		if a.hasNodeListOverlayOpen() || len(a.state.Services) == 0 {
			return
		}
		if a.nodeSearchInput.Valid() {
			a.nodeSearchInput.Focus()
		}
	})

	navEnabled := func() bool {
		return !a.hasNodeListOverlayOpen() &&
			!(a.nodeSearchInput.Valid() && a.nodeSearchInput.Focused()) &&
			len(visibleMemo.Peek()) > 0
	}

	selectedIndex := func(visible []config.Service) int {
		sel := a.sig.selectedNodeID.Peek()
		for i := range visible {
			if visible[i].ID == sel {
				return i
			}
		}
		return -1
	}

	ui.Shortcut(0, ui.KeyDown, func() {
		if !navEnabled() {
			return
		}
		visible := visibleMemo.Peek()
		idx := selectedIndex(visible)
		if idx < 0 {
			idx = 0
		} else if idx+1 < len(visible) {
			idx++
		}
		a.setSelectedNodeID(visible[idx].ID)
		if a.serviceList != nil {
			a.serviceList.ScrollTo(idx, 0)
		}
	})

	ui.Shortcut(0, ui.KeyUp, func() {
		if !navEnabled() {
			return
		}
		visible := visibleMemo.Peek()
		idx := selectedIndex(visible)
		if idx < 0 {
			idx = len(visible) - 1
		} else if idx > 0 {
			idx--
		}
		a.setSelectedNodeID(visible[idx].ID)
		if a.serviceList != nil {
			a.serviceList.ScrollTo(idx, 0)
		}
	})

	ui.Shortcut(ui.Alt, ui.KeyUp, func() {
		if !navEnabled() || a.sig.selectedNodeID.Peek() == "" {
			return
		}
		a.moveServiceBy(a.sig.selectedNodeID.Peek(), -1)
	})

	ui.Shortcut(ui.Alt, ui.KeyDown, func() {
		if !navEnabled() || a.sig.selectedNodeID.Peek() == "" {
			return
		}
		a.moveServiceBy(a.sig.selectedNodeID.Peek(), 1)
	})

	ui.Shortcut(0, ui.KeyP, func() {
		if !navEnabled() || a.sig.selectedNodeID.Peek() == "" {
			return
		}
		a.togglePinService(a.sig.selectedNodeID.Peek())
	})

	ui.Shortcut(0, ui.KeyEnter, func() {
		if !navEnabled() || a.sig.selectedNodeID.Peek() == "" {
			return
		}
		visible := visibleMemo.Peek()
		if selectedIndex(visible) >= 0 {
			a.setOpenNodeMenuID("")
			a.setOpenBatchMenu(false)
			a.dismissLogDrawer()
			a.setActiveNodeDrawerID(a.sig.selectedNodeID.Peek())
		}
	})
}

func (a *app) renderEmptyState() {
	ui.Column().Style(
		s.Align(s.Center), s.Justify(s.Center),
		s.PaddingX(32), s.PaddingY(48), s.Gap(12),
		s.Radius(12), s.Background(pal.card), s.BorderWidth(1), s.BorderColor(pal.borderSubtle),
	).Children(func() {
		ui.Row().Style(
			s.Align(s.Center), s.Justify(s.Center),
			s.Width(48), s.Height(48), s.Radius(999),
			s.Background(pal.accentBg), s.TextColor(pal.accent),
		).Children(func() {
			ui.Icon(iconShield).Style(s.Width(24), s.Height(24))
		})
		ui.Text(func() string { return a.catalogTracked().NoNodes() }).
			Style(s.FontSize(15), s.FontWeight(s.Semibold), s.TextColor(pal.text))
		ui.Text(func() string { return a.catalogTracked().NoNodesDesc() }).
			Style(s.FontSize(12), s.TextColor(pal.textMuted))
		ui.Row().Style(s.Align(s.Center), s.Gap(10), s.Padding(8, 0, 0, 0)).Children(func() {
			primaryPillButton(iconPlus, func() string { return a.catalogTracked().AddNode() }, pal.accent, false).
				Key("empty-new-btn").
				OnClick(a.openCreateServiceDialog)
			quietToolbarButton(iconPaste, func() string { return a.catalogTracked().ImportFromClipboard() }, false).
				Key("empty-import-btn").
				OnClick(a.openImportDialog)
		})
	})
}

type serviceCardState struct {
	svc        config.Service
	displaySvc config.Service
	rt         runner.Status
	unhealthy  bool
	isRunning  bool
	canTest    bool
}

func (a *app) renderServiceCard(
	svcID string,
	initial config.Service,
	canDragReorder bool,
	selectedSel *ui.Selector[string],
	openMenuSel *ui.Selector[string],
) {
	rowMemo := ui.NewMemoFunc(func() serviceCardState {
		svcs := a.sig.services.Get()
		_ = a.sig.serviceStatusRev.Get()
		_ = a.sig.telemetryRev.Get()

		svc := initial
		for _, cur := range svcs {
			if cur.ID == svcID {
				svc = cur
				break
			}
		}
		var rt runner.Status
		if a.mgr != nil {
			rt = a.mgr.StatusOf(svcID)
		}
		return serviceCardState{
			svc:        svc,
			displaySvc: resolveRuntimeService(svc, rt),
			rt:         rt,
			unhealthy:  a.isNodeUnhealthy(svc, rt),
			isRunning:  rt.State == runner.StateRunning || rt.State == runner.StateStarting,
			canTest:    rt.State == runner.StateRunning,
		}
	}, nil)

	padLeft := float32(16)
	if canDragReorder {
		padLeft = 10
	}

	cardHovered := ui.NewSignal(false)
	menuOpenSig := ui.NewSignal(a.sig.openNodeMenuID.Peek() == svcID)
	ui.Watch(func() bool { return openMenuSel.Is(svcID) }, func(open, _ bool) {
		if menuOpenSig.Peek() != open {
			menuOpenSig.Set(open)
		}
	})
	ui.Watch(menuOpenSig.Get, func(open, prev bool) {
		if !open && prev && a.sig.openNodeMenuID.Peek() == svcID {
			a.setOpenNodeMenuID("")
		}
	})

	card := ui.Column().Style(
		styleServiceCardBase,
		s.Padding(12, 16, 12, padLeft),
		s.Background(func() s.Color {
			if cardHovered.Get() || openMenuSel.Is(svcID) {
				return pal.cardHover
			}
			return pal.card
		}),
		s.BorderColor(func() s.Color {
			hov := cardHovered.Get() || openMenuSel.Is(svcID)
			if selectedSel.Is(svcID) {
				return pal.accent
			}
			if rowMemo.Get().svc.Pinned {
				if hov {
					return pal.accent.Alpha(0.45)
				}
				return pal.accent.Alpha(0.24)
			}
			if hov {
				return pal.border
			}
			return pal.borderSubtle
		}),
	).
		OnHover(func(in bool) { cardHovered.Set(in) }).
		OnClick(func() {
			a.setOpenNodeMenuID("")
			a.setOpenBatchMenu(false)
			a.dismissLogDrawer()
			a.setActiveNodeDrawerID(svcID)
		})

	card.ContextMenu(func(m *ui.Menu) {
		st := rowMemo.Peek()
		a.buildNodeContextMenu(m, st.svc, st.rt, st.canTest)
	})

	card.Children(func() {
		// Upper row
		ui.Row().Style(s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(16)).Children(func() {
			ui.Row().Style(s.Align(s.Center), s.Gap(8), s.Grow(1), s.Shrink(1), s.MinWidth(0)).Children(func() {
				if canDragReorder {
					ui.Row().
						Key("drag-handle-" + svcID).
						Label("drag-node-" + svcID).
						Tooltip(func() string { return a.catalogTracked().NodeDragReorderTooltip() }).
						Style(
							s.Width(14), s.Height(28),
							s.Align(s.Center), s.Justify(s.Center),
							s.Cursor(s.CursorGrab), s.NoShrink(true),
						).
						Children(func() {
							ui.Icon(iconGripVertical).Style(
								s.Width(12), s.Height(12),
								s.TextColor(func() s.Color {
									if cardHovered.Get() || openMenuSel.Is(svcID) || selectedSel.Is(svcID) {
										return pal.textMuted
									}
									return pal.textDim.Alpha(0.55)
								}),
							)
						})
				}

				ui.Column().Style(s.Grow(1), s.Shrink(1), s.MinWidth(0), s.Gap(4)).Children(func() {
					// Line 1: 7px Status dot + Node Name + Pinned Indicator + Neutral Pills
					ui.Row().Style(s.Align(s.Center), s.Gap(8), s.MinWidth(0)).Children(func() {
						renderServiceStatusDotReactive(
							func() runner.Status { return rowMemo.Get().rt },
							func() bool { return rowMemo.Get().unhealthy },
						)

						ui.Text(func() string { return rowMemo.Get().svc.Name }).Style(
							s.FontSize(14),
							s.FontWeight(s.Semibold),
							s.TextColor(func() s.Color {
								st := rowMemo.Get()
								if st.isRunning || st.rt.LastError != "" || st.rt.State == runner.StateError {
									return pal.text
								}
								return pal.textMuted
							}),
							s.SingleLine(true), s.Ellipsis("…"), s.Shrink(1), s.MinWidth(0),
						)

						ui.Show(func() bool { return rowMemo.Get().svc.Pinned }, func() {
							ui.Icon(iconPin).Style(s.Width(11), s.Height(11), s.TextColor(pal.accentText), s.NoShrink(true))
						})

						a.renderServiceNeutralPills(rowMemo)
					})

					// Line 2: Clean Metadata
					metaMemo := ui.NewMemoFunc(func() (out struct {
						meta, remote, tip string
					}) {
						st := rowMemo.Get()
						out.meta, out.remote = a.formatNodeListMetaAndRemote(st.displaySvc, st.svc)
						out.tip = st.svc.RedactedProxy()
						return out
					}, nil)

					ui.Row().Style(s.Align(s.Center), s.Gap(5), s.Padding(0, 0, 0, 15), s.MinWidth(0)).Children(func() {
						ui.Text(func() string { return metaMemo.Get().meta }).
							Style(s.FontSize(12), s.FontWeight(s.Medium), s.TextColor(pal.textMuted), s.NoWrap(true), s.NoShrink(true))
						ui.Show(func() bool { return metaMemo.Get().remote != "" }, func() {
							ui.Text("·").Style(s.FontSize(12), s.TextColor(pal.textDim), s.NoWrap(true), s.NoShrink(true))
							ui.Text(func() string { return metaMemo.Get().remote }).
								Tooltip(func() string { return metaMemo.Get().tip }).
								Style(s.Font("monospace"), s.FontSize(11), s.TextColor(pal.textDim), s.SingleLine(true), s.Ellipsis("…"), s.Shrink(1), s.MinWidth(0))
						})
					})
				})
			})

			// Right: Fixed-width tabular telemetry + quiet icon actions + overflow + switch
			ui.Row().Style(s.Align(s.Center), s.Gap(10), s.NoShrink(true)).Children(func() {
				a.renderServiceTelemetryColumn(rowMemo)

				ui.Row().Style(s.Align(s.Center), s.Gap(2), s.NoShrink(true)).Children(func() {
					pinHovered := ui.NewSignal(false)
					ui.ButtonBase().
						Key("pin-btn").
						Label(func() string {
							if rowMemo.Get().svc.Pinned {
								return "unpin-node-" + svcID
							}
							return "pin-node-" + svcID
						}).
						Tooltip(func() string {
							cat := a.catalogTracked()
							if rowMemo.Get().svc.Pinned {
								return cat.NodePinnedBadgeTooltip()
							}
							return cat.ActionPinNode()
						}).
						Style(
							stylePinBtnBase,
							s.Background(func() s.Color {
								pinned := rowMemo.Get().svc.Pinned
								if pinHovered.Get() {
									if pinned {
										return pal.accent.Alpha(0.22)
									}
									return pal.elevated
								}
								if pinned {
									return pal.accentBg
								}
								return s.Transparent
							}),
						).
						OnHover(func(in bool) { pinHovered.Set(in) }).
						OnClick(func() { a.togglePinService(svcID) }).
						Children(func() {
							ui.Icon(iconPin).Style(
								s.Width(13), s.Height(13),
								s.TextColor(func() s.Color {
									if rowMemo.Get().svc.Pinned {
										return pal.accentText
									}
									if pinHovered.Get() {
										return pal.text
									}
									if cardHovered.Get() || openMenuSel.Is(svcID) || selectedSel.Is(svcID) {
										return pal.textMuted
									}
									return s.Transparent
								}),
							)
						})

					probeDimmed := func() bool {
						st := rowMemo.Get()
						return !st.canTest || (st.rt.Probing && !st.rt.AutoProbing)
					}
					quietRowIconButtonReactive(
						iconBolt,
						func() string { return a.catalogTracked().ActionLatency() },
						probeDimmed,
						nil,
					).
						Key("probe-btn").
						Tooltip(func() string {
							st := rowMemo.Get()
							cat := a.catalogTracked()
							if st.rt.Probing && !st.rt.AutoProbing {
								return cat.LatencyTesting()
							}
							if st.rt.Probing && st.rt.AutoProbing {
								return cat.AutoProbingActionHint()
							}
							if !st.canTest {
								return cat.TestRequiresRunning()
							}
							return cat.ActionLatency()
						}).
						OnClick(func() {
							st := rowMemo.Peek()
							if st.rt.Probing && !st.rt.AutoProbing {
								return
							}
							a.setOpenNodeMenuID("")
							a.setOpenBatchMenu(false)
							a.triggerServiceProbe(st.svc)
						})

					editDimmed := func() bool {
						st := rowMemo.Get()
						return st.svc.IsBuiltinWarp() && st.isRunning
					}
					quietRowIconButtonReactive(
						iconEdit,
						func() string { return a.catalogTracked().ActionEdit() },
						editDimmed,
						nil,
					).
						Key("edit-btn").
						Tooltip(func() string { return a.catalogTracked().ActionEdit() }).
						OnClick(func() {
							st := rowMemo.Peek()
							if st.svc.IsBuiltinWarp() && st.isRunning {
								return
							}
							a.setOpenNodeMenuID("")
							a.setOpenBatchMenu(false)
							a.openEditServiceDialog(st.svc)
						})

					moreBtn := quietRowIconButtonReactive(
						iconMore,
						func() string { return a.catalogTracked().MoreActionsForNode(rowMemo.Get().svc.Name) },
						nil,
						func() bool { return openMenuSel.Is(svcID) },
					).
						Key("more-btn").
						Tooltip(func() string { return a.catalogTracked().ActionMore() }).
						OnClick(func() {
							a.setOpenBatchMenu(false)
							if a.sig.openNodeMenuID.Peek() == svcID {
								a.setOpenNodeMenuID("")
							} else {
								a.setOpenNodeMenuID(svcID)
							}
						})

					ui.PopoverBase(moreBtn, menuOpenSig, func(panel ui.Element) {
						st := rowMemo.Peek()
						a.renderNodeOverflowMenu(panel, st.svc, st.rt, st.canTest)
					}, ui.Placement{Side: ui.SideBottom, Align: s.End, Offset: 4})
				})

				ui.Box().Style(s.Width(1), s.Height(16), s.Background(pal.borderSubtle), s.NoShrink(true))

				toggleKey := "toggle-node-" + svcID
				switchOn := ui.NewSignal(rowMemo.Peek().isRunning)
				ui.Watch(func() bool { return rowMemo.Get().isRunning }, func(running, _ bool) {
					if switchOn.Peek() != running {
						switchOn.Set(running)
					}
				})
				ui.Switch(switchOn, "").
					Key(toggleKey).
					Label(toggleKey).
					Tooltip(func() string {
						cat := a.catalogTracked()
						if rowMemo.Get().isRunning {
							return cat.ActionStopNode()
						}
						return cat.ActionStartNode()
					}).
					OnChange(func() {
						a.setOpenNodeMenuID("")
						a.setOpenBatchMenu(false)
						a.toggleService(rowMemo.Peek().svc)
					})
			})
		})

		// Contextual inline diagnostic strip (only when error or unhealthy)
		ui.Show(func() bool { return rowMemo.Get().rt.LastError != "" }, func() {
			a.renderServiceErrorStrip(rowMemo)
		}, func() {
			ui.Show(func() bool { return rowMemo.Get().unhealthy }, func() {
				a.renderServiceUnhealthyStrip(rowMemo)
			})
		})
	})
}

func renderServiceStatusDotReactive(rtFn func() runner.Status, unhealthyFn func() bool) {
	ui.Box().Style(
		s.Width(7), s.Height(7), s.Radius(999), s.NoShrink(true),
		s.Dynamic(func() s.Attr {
			rt := rtFn()
			unhealthy := unhealthyFn()
			switch {
			case rt.LastError != "" || rt.State == runner.StateError:
				return s.Background(pal.red)
			case unhealthy && rt.State == runner.StateRunning:
				return s.Background(pal.amber)
			case rt.State == runner.StateStarting:
				return s.Background(pal.amber)
			case rt.State == runner.StateRunning:
				return s.Background(pal.green)
			default:
				return s.Of(s.BorderWidth(1.5), s.BorderColor(pal.textDim))
			}
		}),
	)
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

func (a *app) renderServiceNeutralPills(rowMemo *ui.Memo[serviceCardState]) {
	pillsMemo := ui.NewMemoFunc(func() []string {
		svc := rowMemo.Get().svc
		cat := a.catalogTracked()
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
		return pills
	}, slices.Equal)

	ui.Show(func() bool { return len(pillsMemo.Get()) > 0 }, func() {
		ui.Row().Style(s.Align(s.Center), s.Gap(4), s.NoShrink(true)).Children(func() {
			ui.For(pillsMemo, func(label string) string { return label }, func(label string) {
				ui.Row().Style(s.Align(s.Center), s.NoShrink(true), s.PaddingX(6), s.PaddingY(2), s.Radius(4), s.Background(pal.elevated)).Children(func() {
					ui.Text(label).Style(s.FontSize(11), s.FontWeight(s.Medium), s.TextColor(pal.textMuted), s.NoWrap(true))
				})
			})
		})
	})
}

func (a *app) renderServiceTelemetryColumn(rowMemo *ui.Memo[serviceCardState]) {
	latMemo := ui.NewMemoFunc(func() (out struct {
		text  string
		color s.Color
		tip   string
	}) {
		st := rowMemo.Get()
		out.text, out.color, out.tip = a.serviceLatencyDisplay(st.svc, st.rt, st.isRunning, a.catalogTracked())
		return out
	}, nil)

	speedMemo := ui.NewMemoFunc(func() (out struct {
		show  bool
		text  string
		color s.Color
		tip   string
		tnum  bool
	}) {
		st := rowMemo.Get()
		if !st.isRunning {
			return out
		}
		cat := a.catalogTracked()
		switch {
		case st.rt.SpeedTesting:
			out.show = true
			out.text = cat.DownloadTesting()
			if st.rt.DownloadSpeed > 0 {
				out.text = "↓ " + runner.FormatSpeed(st.rt.DownloadSpeed)
			}
			out.color = pal.amberText
			out.tnum = true
		case st.rt.SpeedError != "":
			out.show = true
			out.text = cat.DownloadFailed()
			if isWarpUnreachable(st.rt.SpeedError) {
				out.text = cat.WarpServerUnreachablePill()
			}
			out.color = pal.redText
			out.tip = st.rt.SpeedError
		case st.rt.DownloadSpeed > 0:
			out.show = true
			out.text = "↓ " + runner.FormatSpeed(st.rt.DownloadSpeed)
			out.color = pal.textDim
			out.tnum = true
		}
		return out
	}, nil)

	ui.Column().Style(s.Width(84), s.Align(s.End), s.Gap(2), s.NoShrink(true)).Children(func() {
		ui.Text(func() string { return latMemo.Get().text }).
			Tooltip(func() string { return latMemo.Get().tip }).
			Style(
				s.FontFeatures("tnum"),
				s.TextAlign(s.End),
				s.NoWrap(true),
				s.FontSize(func() float32 {
					if latMemo.Get().text == "—" {
						return 12
					}
					return 13
				}),
				s.FontWeight(func() s.Weight {
					if latMemo.Get().text == "—" {
						return s.Medium
					}
					return s.Semibold
				}),
				s.TextColor(func() s.Color { return latMemo.Get().color }),
			)

		ui.Show(func() bool { return speedMemo.Get().show }, func() {
			ui.Text(func() string { return speedMemo.Get().text }).
				Tooltip(func() string { return speedMemo.Get().tip }).
				Style(
					s.FontSize(11),
					s.FontFeatures("tnum"),
					s.TextAlign(s.End),
					s.TextColor(func() s.Color { return speedMemo.Get().color }),
					s.NoWrap(true),
				)
		})
	})
}

func (a *app) serviceLatencyDisplay(svc config.Service, rt runner.Status, isRunning bool, cat locales.Messages) (string, s.Color, string) {
	if !isRunning {
		return "—", pal.textDim, ""
	}
	if rt.Probing {
		if rt.AutoProbing {
			return cat.AutoProbingShort(), pal.textMuted, cat.AutoProbing()
		}
		return cat.LatencyTestingShort(), pal.amberText, cat.LatencyTesting()
	}
	if rt.ProbeError != "" {
		txt := cat.LatencyFailed()
		if isWarpUnreachable(rt.ProbeError) {
			txt = cat.WarpServerUnreachablePill()
		}
		return txt, pal.redText, rt.ProbeError
	}

	ms, ewmaMs, probeMs := a.nodeLatencyMs(svc.ID, rt)
	if ms <= 0 {
		return "—", pal.textDim, ""
	}

	fg := latencyThresholdColor(ms)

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

func latencyThresholdColor(ms int) s.Color {
	if ms >= 250 {
		return pal.redText
	}
	if ms >= 120 {
		return pal.amberText
	}
	return pal.greenText
}

func (a *app) renderNodeOverflowMenu(panel ui.Element, svc config.Service, rt runner.Status, canTest bool) {
	cat := a.catalog()
	styleMenuPopoverPanel(panel, 176)

	panel.Children(func() {
		popoverMenuItem(cat.ActionDetailsTelemetry(), pal.text, false, false).
			Key("menu-details").
			OnClick(func() {
				a.setOpenNodeMenuID("")
				a.dismissLogDrawer()
				a.setActiveNodeDrawerID(svc.ID)
			})

		popoverMenuItem(cat.NodeDrawerLogs(), pal.text, false, false).
			Key("menu-logs").
			OnClick(func() {
				a.setOpenNodeMenuID("")
				a.setActiveNodeDrawerID("")
				a.setActiveLogDrawerID(svc.ID)
			})

		speedDimmed := !canTest || rt.SpeedTesting
		speedItem := popoverMenuItem(cat.ActionDownload(), pal.text, speedDimmed, false).
			Key("menu-speed").
			OnClick(func() {
				a.setOpenNodeMenuID("")
				if !rt.SpeedTesting {
					a.triggerServiceDownloadTest(svc)
				}
			})
		if !canTest {
			speedItem.Tooltip(cat.TestRequiresRunning())
		}

		if svc.IsNaiveHTTP2Sidecar() {
			restartItem := popoverMenuItem(cat.ActionRestartNode(), pal.text, !canTest, false).
				Key("menu-restart-h2").
				OnClick(func() {
					if canTest {
						a.setOpenNodeMenuID("")
						a.restartService(svc)
					}
				})
			if !canTest {
				restartItem.Tooltip(cat.TestRequiresRunning())
			} else {
				restartItem.Tooltip(cat.ActionRestartH2Tooltip())
			}
		}

		ui.Box().Style(s.Height(1), s.Margin(4, 6, 4, 6), s.Background(pal.borderSubtle))

		pinLabel := cat.ActionPinNode()
		if svc.Pinned {
			pinLabel = cat.ActionUnpinNode()
		}
		popoverMenuItem(pinLabel, pal.text, false, false).
			Key("menu-pin").
			OnClick(func() { a.togglePinService(svc.ID) })

		if len(a.state.Services) > 1 {
			canMoveTop := a.canMoveServiceToTop(svc)
			popoverMenuItem(cat.ActionMoveNodeToTop(), pal.text, !canMoveTop, false).
				Key("menu-move-top").
				OnClick(func() {
					if canMoveTop {
						a.moveServiceToTop(svc.ID)
					}
				})
			if a.nodeSortMode() == nodeSortCustom && !a.hasActiveNodeFilters() {
				canUp := a.canMoveServiceBy(svc, -1)
				popoverMenuItem(cat.ActionMoveNodeUp(), pal.text, !canUp, false).
					Key("menu-move-up").
					OnClick(func() {
						if canUp {
							a.moveServiceBy(svc.ID, -1)
						}
					})
				canDown := a.canMoveServiceBy(svc, 1)
				popoverMenuItem(cat.ActionMoveNodeDown(), pal.text, !canDown, false).
					Key("menu-move-down").
					OnClick(func() {
						if canDown {
							a.moveServiceBy(svc.ID, 1)
						}
					})
			}
		}

		ui.Box().Style(s.Height(1), s.Margin(4, 6, 4, 6), s.Background(pal.borderSubtle))

		shareTip := svc.ShareURI()
		if shareTip == "" {
			shareTip = cat.NoRemoteConfigured()
		}
		popoverMenuItem(cat.ActionCopyNaive(), pal.text, false, false).
			Key("menu-copy-share").
			Tooltip(shareTip).
			OnClick(func() {
				a.setOpenNodeMenuID("")
				a.copyShareLink(svc)
			})

		if svc.EffectiveEngine() == config.EngineSidecar {
			displaySvc := resolveRuntimeService(svc, rt)
			localLink := displaySvc.V2rayNSocksURI()
			popoverMenuItem(cat.ActionCopyV2rayN(), pal.text, false, false).
				Key("menu-copy-local").
				Tooltip(localLink).
				OnClick(func() {
					a.setOpenNodeMenuID("")
					a.copyV2rayNLink(displaySvc)
				})
		}

		popoverMenuItem(cat.ActionClone(), pal.text, false, false).
			Key("menu-clone").
			OnClick(func() {
				a.setOpenNodeMenuID("")
				a.cloneServiceNode(svc)
			})

		ui.Box().Style(s.Height(1), s.Margin(4, 6, 4, 6), s.Background(pal.borderSubtle))

		if svc.IsBuiltinWarp() {
			popoverMenuItem(cat.ActionDeleteNode(), pal.redText, true, true).
				Key("menu-delete").
				Tooltip(cat.BuiltinWarpDeleteTooltip())
		} else {
			popoverMenuItem(cat.ActionDeleteNode(), pal.redText, false, true).
				Key("menu-delete").
				OnClick(func() {
					a.setOpenNodeMenuID("")
					a.openDeleteServiceDialog(svc)
				})
		}
	})
}

func (a *app) buildNodeContextMenu(m *ui.Menu, svc config.Service, rt runner.Status, canTest bool) {
	cat := a.catalog()
	m.Item(cat.ActionDetailsTelemetry()).Shortcut(0, ui.KeyEnter).OnClick(func() {
		a.setOpenNodeMenuID("")
		a.dismissLogDrawer()
		a.setActiveNodeDrawerID(svc.ID)
	})
	m.Item(cat.NodeDrawerLogs()).OnClick(func() {
		a.setOpenNodeMenuID("")
		a.setActiveNodeDrawerID("")
		a.setActiveLogDrawerID(svc.ID)
	})
	m.Item(cat.ActionDownload()).Disabled(!canTest || rt.SpeedTesting).OnClick(func() {
		a.setOpenNodeMenuID("")
		if !rt.SpeedTesting {
			a.triggerServiceDownloadTest(svc)
		}
	})
	if svc.IsNaiveHTTP2Sidecar() {
		m.Item(cat.ActionRestartNode()).Disabled(!canTest).OnClick(func() {
			a.setOpenNodeMenuID("")
			a.restartService(svc)
		})
	}

	m.Separator()

	pinLabel := cat.ActionPinNode()
	if svc.Pinned {
		pinLabel = cat.ActionUnpinNode()
	}
	m.Item(pinLabel).Shortcut(0, ui.KeyP).OnClick(func() {
		a.togglePinService(svc.ID)
	})
	if len(a.state.Services) > 1 {
		m.Item(cat.ActionMoveNodeToTop()).Disabled(!a.canMoveServiceToTop(svc)).OnClick(func() {
			a.moveServiceToTop(svc.ID)
		})
		if a.nodeSortMode() == nodeSortCustom && !a.hasActiveNodeFilters() {
			m.Item(cat.ActionMoveNodeUp()).Shortcut(ui.Alt, ui.KeyUp).Disabled(!a.canMoveServiceBy(svc, -1)).OnClick(func() {
				a.moveServiceBy(svc.ID, -1)
			})
			m.Item(cat.ActionMoveNodeDown()).Shortcut(ui.Alt, ui.KeyDown).Disabled(!a.canMoveServiceBy(svc, 1)).OnClick(func() {
				a.moveServiceBy(svc.ID, 1)
			})
		}
	}

	m.Separator()

	m.Item(cat.ActionCopyNaive()).OnClick(func() {
		a.setOpenNodeMenuID("")
		a.copyShareLink(svc)
	})
	if svc.EffectiveEngine() == config.EngineSidecar {
		displaySvc := resolveRuntimeService(svc, rt)
		m.Item(cat.ActionCopyV2rayN()).OnClick(func() {
			a.setOpenNodeMenuID("")
			a.copyV2rayNLink(displaySvc)
		})
	}
	m.Item(cat.ActionClone()).OnClick(func() {
		a.setOpenNodeMenuID("")
		a.cloneServiceNode(svc)
	})

	m.Separator()

	m.Item(cat.ActionDeleteNode()).Disabled(svc.IsBuiltinWarp()).OnClick(func() {
		a.setOpenNodeMenuID("")
		a.openDeleteServiceDialog(svc)
	})
}

func (a *app) renderServiceErrorStrip(rowMemo *ui.Memo[serviceCardState]) {
	errInfoMemo := ui.NewMemoFunc(func() (out struct {
		svcID         string
		isMissingCore bool
		isXray        bool
		displayErr    string
		rawErr        string
		isUpdating    bool
	}) {
		st := rowMemo.Get()
		_ = a.sig.coreVersionsRev.Get()
		cat := a.catalogTracked()
		out.svcID = st.svc.ID
		out.rawErr = st.rt.LastError

		out.isMissingCore, out.isXray = isMissingCoreError(st.rt.LastError)
		if !out.isMissingCore && a.mgr != nil {
			if st.svc.EffectiveProtocol() == config.ProtoNaive && (a.localVersion == "" || !a.mgr.BinaryExists()) {
				out.isMissingCore = true
				out.isXray = false
			} else if st.svc.EffectiveProtocol() != config.ProtoNaive && (a.localXrayVersion == "" || !a.mgr.XrayBinaryExists()) {
				out.isMissingCore = true
				out.isXray = true
			}
		}

		out.displayErr = st.rt.LastError
		if out.isMissingCore {
			if out.isXray {
				out.displayErr = cat.CoreMissingXrayError()
			} else {
				out.displayErr = cat.CoreMissingNaiveError()
			}
		} else if !strings.HasPrefix(st.rt.LastError, cat.ErrorPrefix()) && !strings.HasPrefix(st.rt.LastError, "Error:") && !strings.HasPrefix(st.rt.LastError, "错误:") {
			out.displayErr = cat.ErrorPrefix() + st.rt.LastError
		}
		if out.isXray {
			out.isUpdating = a.updatingXrayCore
		} else {
			out.isUpdating = a.updatingCore
		}
		return out
	}, nil)

	svcID := rowMemo.Peek().svc.ID
	ui.Row().Key("error-banner-" + svcID).Style(styleServiceStrip).OnClick(func() {}).Children(func() {
		ui.Row().Style(s.Align(s.Center), s.Gap(6), s.Grow(1), s.Shrink(1), s.MinWidth(0)).Children(func() {
			ui.Icon(iconAlert).Style(s.Width(13), s.Height(13), s.TextColor(pal.redText), s.NoShrink(true))
			ui.Text(func() string { return errInfoMemo.Get().displayErr }).
				Tooltip(func() string { return errInfoMemo.Get().displayErr }).
				Style(s.FontSize(11), s.FontWeight(s.Medium), s.TextColor(pal.redText), s.Grow(1), s.Shrink(1), s.MinWidth(0), s.SingleLine(true), s.Ellipsis("…"))
		})

		ui.Row().Style(s.Align(s.Center), s.Gap(6), s.NoShrink(true)).Children(func() {
			ui.Show(func() bool { return errInfoMemo.Get().isMissingCore }, func() {
				ui.ButtonBase().
					Key("btn-install-core-" + svcID).
					Label("btn-install-core-" + svcID).
					Tooltip(func() string { return a.catalogTracked().EngineStatusPillHint() }).
					Style(s.Padding(4, 8, 4, 8), s.Radius(6), s.Background(pal.accent)).
					OnClick(func() {
						info := errInfoMemo.Peek()
						if info.isUpdating {
							return
						}
						if info.isXray {
							a.triggerSeamlessXrayUpdate()
						} else {
							a.triggerSeamlessUpdate()
						}
					}).
					Children(func() {
						ui.Text(func() string {
							cat := a.catalogTracked()
							if errInfoMemo.Get().isUpdating {
								return cat.CoreDownloading()
							}
							return cat.ActionInstallCoreShort()
						}).Style(s.FontSize(11), s.FontWeight(s.Semibold), s.TextColor(s.RGB(255, 255, 255)), s.NoWrap(true))
					})

				compactStripButton(
					"btn-goto-settings-"+svcID,
					func() string { return a.catalogTracked().ActionGoToSettings() },
					pal.text,
				).
					Key("btn-goto-settings-" + svcID).
					Tooltip(func() string { return a.catalogTracked().ActionGoToSettings() }).
					OnClick(func() {
						a.setActiveTab(TabSettings)
						a.setSettingsSubTab(2)
					})
			})

			compactStripButton(
				"btn-error-logs-"+svcID,
				func() string { return a.catalogTracked().ActionLogs() },
				pal.text,
			).
				Key("btn-error-logs-" + svcID).
				OnClick(func() {
					a.setOpenNodeMenuID("")
					a.setActiveNodeDrawerID("")
					a.setActiveLogDrawerID(svcID)
				})

			ui.ButtonBase().
				Key("btn-copy-error-" + svcID).
				Label("btn-copy-error-" + svcID).
				Tooltip(func() string { return a.catalogTracked().ActionCopyError() }).
				Style(
					s.Width(24), s.Height(24), s.Radius(6),
					s.Align(s.Center), s.Justify(s.Center),
					s.Background(s.Transparent),
					s.Hover(s.Background(pal.elevated)),
				).
				OnClick(func() {
					info := errInfoMemo.Peek()
					copyText := info.rawErr
					if info.isMissingCore && info.displayErr != "" {
						copyText = info.displayErr
					}
					a.writeClipboard(copyText, a.catalog().ToastErrorCopied())
				}).
				Children(func() {
					ui.Icon(iconCopy).Style(s.Width(13), s.Height(13), s.TextColor(pal.textMuted))
				})
		})
	})
}

func (a *app) renderServiceUnhealthyStrip(rowMemo *ui.Memo[serviceCardState]) {
	diagMemo := ui.NewMemoFunc(func() (out struct {
		hint   string
		isWarp bool
	}) {
		st := rowMemo.Get()
		_ = a.catalogTracked()
		out.hint, out.isWarp, _ = a.diagnoseNodeUnhealthy(st.svc, st.rt)
		return out
	}, nil)

	svcID := rowMemo.Peek().svc.ID
	ui.Row().Key("unhealthy-banner-" + svcID).Style(styleServiceStrip).OnClick(func() {}).Children(func() {
		ui.Row().Style(s.Align(s.Center), s.Gap(6), s.Grow(1), s.Shrink(1), s.MinWidth(0)).Children(func() {
			ui.Icon(iconAlert).Style(s.Width(13), s.Height(13), s.TextColor(pal.amberText), s.NoShrink(true))
			ui.Text(func() string { return a.catalogTracked().StatusUnhealthy() }).
				Style(s.FontSize(11), s.FontWeight(s.Bold), s.TextColor(pal.amberText), s.NoWrap(true), s.NoShrink(true))
			ui.Text("·").Style(s.FontSize(11), s.TextColor(pal.amberText.Alpha(0.6)), s.NoWrap(true), s.NoShrink(true))
			ui.Text(func() string { return a.catalogTracked().NodeUnhealthyDiagnosticTitle() }).
				Style(s.FontSize(11), s.FontWeight(s.Semibold), s.TextColor(pal.amberText), s.NoWrap(true), s.NoShrink(true))
			ui.Text(func() string { return diagMemo.Get().hint }).
				Tooltip(func() string { return diagMemo.Get().hint }).
				Style(s.FontSize(11), s.TextColor(pal.textMuted), s.Grow(1), s.Shrink(1), s.MinWidth(0), s.SingleLine(true), s.Ellipsis("…"))
		})

		ui.Row().Style(s.Align(s.Center), s.Gap(6), s.NoShrink(true)).Children(func() {
			compactStripButton(
				"btn-unhealthy-logs-"+svcID,
				func() string { return a.catalogTracked().ActionLogs() },
				pal.textMuted,
			).
				Key("btn-unhealthy-logs-" + svcID).
				OnClick(func() {
					a.setOpenNodeMenuID("")
					a.setActiveNodeDrawerID("")
					a.setActiveLogDrawerID(svcID)
				})

			ui.Show(func() bool { return diagMemo.Get().isWarp }, func() {
				compactStripButton(
					"btn-goto-cloudflare-"+svcID,
					func() string { return a.catalogTracked().ActionGoToCloudflare() },
					pal.text,
				).
					Key("btn-goto-cloudflare-" + svcID).
					Tooltip(func() string { return a.catalogTracked().ActionGoToCloudflare() }).
					OnClick(func() { a.setActiveTab(TabCloudflare) })
			})
		})
	})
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

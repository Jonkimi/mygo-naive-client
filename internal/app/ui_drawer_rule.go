package app

import (
	"fmt"
	"slices"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"naive-client/internal/config"
	"naive-client/internal/routing"
	"naive-client/locales"
)

var (
	styleRuleDrawerHeader = s.Of(
		s.Align(s.Center),
		s.Justify(s.SpaceBetween),
		s.Gap(10),
		s.Padding(14, 20, 14, 20),
		s.BorderWidth(0, 0, 1, 0),
		s.BorderColor(pal.borderSubtle),
	)
	styleRuleDrawerTitleCol = s.Of(
		s.Grow(1),
		s.Shrink(1),
		s.MinWidth(0),
		s.Gap(4),
	)
	styleRuleDrawerTitleRow = s.Of(
		s.Align(s.Center),
		s.Gap(8),
		s.MinWidth(0),
	)
	styleRuleDrawerTitleText = s.Of(
		s.FontSize(15),
		s.FontWeight(s.Bold),
		s.TextColor(pal.text),
		s.SingleLine(true),
		s.Ellipsis("…"),
		s.Shrink(1),
		s.MinWidth(0),
	)
	styleRuleDrawerActionsRow = s.Of(
		s.Align(s.Center),
		s.Gap(4),
		s.NoShrink(true),
	)
	styleRuleDrawerDivider = s.Of(
		s.Width(1),
		s.Height(16),
		s.Background(pal.borderSubtle),
		s.Margin(0, 4, 0, 4),
		s.NoShrink(true),
	)
	styleRuleDrawerDesc = s.Of(
		s.FontSize(12),
		s.TextColor(pal.textMuted),
		s.LineHeight(1.45),
	)
	styleRuleDrawerActionNote = s.Of(
		s.FontSize(11),
		s.LineHeight(1.4),
	)
	styleRuleDrawerCandidatesWrap = s.Of(
		s.Gap(6),
		s.Padding(8, 0, 0, 0),
		s.BorderWidth(1, 0, 0, 0),
		s.BorderColor(pal.borderSubtle),
	)
	styleRuleCriteriaWrap = s.Of(
		s.Align(s.Center),
		s.Gap(6),
		s.Wrap(true),
	)
	styleRuleCriteriaGroupTitle = s.Of(
		s.FontSize(11),
		s.FontWeight(s.Medium),
		s.FontFeatures("tnum"),
		s.TextColor(pal.textMuted),
	)
	styleRuleCriteriaChip = s.Of(
		s.Align(s.Center),
		s.PaddingX(8),
		s.PaddingY(3),
		s.Radius(6),
		s.Background(pal.elevated),
	)
	styleRuleCriteriaText = s.Of(
		s.FontSize(11),
		s.TextColor(pal.text),
	)
	styleRuleCriteriaTextMono = s.Of(
		styleRuleCriteriaText,
		s.Font("monospace"),
	)
)

type ruleDrawerViewState struct {
	found     bool
	isFinal   bool
	ruleIndex int
	rule      routing.Rule
}

type ruleDrawerProxyInfo struct {
	targets          []routing.TargetRef
	res              targetResolution
	isDirectWarp     bool
	activeCount      int
	hasOnline        bool
	primaryUDPCount  int
	primaryTCPOnly   int
	fallbackUDPCount int
}

func (a *app) renderRuleDrawer() {
	stateMemo := ui.NewMemoFunc(func() ruleDrawerViewState {
		id := a.drawers.ruleID.Get()
		if id == "" {
			return ruleDrawerViewState{}
		}
		if id == "final" {
			return ruleDrawerViewState{
				found:     true,
				isFinal:   true,
				ruleIndex: -1,
				rule: routing.Rule{
					ID:      "final",
					Enabled: true,
					Action:  a.sig.routingFinal.Get(),
				},
			}
		}
		rules := a.sig.routingRules.Get()
		for i, r := range rules {
			if r.ID == id {
				return ruleDrawerViewState{
					found:     true,
					isFinal:   false,
					ruleIndex: i,
					rule:      r,
				}
			}
		}
		return ruleDrawerViewState{}
	}, nil)

	// Auto-dismiss via Watch (not inside a memo or view body) if the open rule
	// is removed from RoutingRules while the drawer is visible.
	ui.Watch(func() bool {
		return a.drawers.ruleID.Get() != "" && !stateMemo.Get().found
	}, func(missing, _ bool) {
		if missing {
			a.setActiveRuleDrawerID("")
		}
	})

	ui.Show(func() bool { return stateMemo.Get().found }, func() {
		a.renderRuleDrawerContent(stateMemo)
	})
}

func (a *app) renderRuleDrawerContent(stateMemo *ui.Memo[ruleDrawerViewState]) {
	proxyInfoMemo := ui.NewMemoFunc(func() ruleDrawerProxyInfo {
		st := stateMemo.Get()
		if !st.found || !st.rule.Action.IsProxyAction() {
			return ruleDrawerProxyInfo{}
		}
		// Subscribe to services, runtime status, and telemetry capability changes so
		// online/offline counts, UDP dispatch status, and target labels refresh in place.
		_ = a.sig.services.Get()
		_ = a.sig.telemetryRev.Get()
		runningIDs := a.sig.runningIDs.Get()
		runningCount := a.sig.runningCount.Get()

		targets := st.rule.Action.NormalizedTargets()
		res := a.resolveActionTargets(st.rule.Action, runningIDs)
		isDirectWarp := !st.isFinal && isSingleWarpTarget(st.rule.Action) && isRuleDomesticDNS(st.rule)
		activeCount := res.OnlineCount
		if len(targets) == 0 && activeCount == 0 && !a.isBuiltinWarpNeeded() {
			activeCount = runningCount
		}
		hasOnline := res.OnlineCount > 0
		if len(targets) == 0 {
			hasOnline = activeCount > 0
		}

		primaryEnd := res.OnlineCount
		if primaryEnd > len(res.OnlineNodes) {
			primaryEnd = len(res.OnlineNodes)
		}
		primaryUDPCount := 0
		primaryTCPOnly := 0
		for _, svc := range res.OnlineNodes[:primaryEnd] {
			if a.nodeSupportsUDP(svc) {
				primaryUDPCount++
			} else {
				primaryTCPOnly++
			}
		}
		fallbackUDPCount := 0
		for _, svc := range res.OnlineNodes[primaryEnd:] {
			if a.nodeSupportsUDP(svc) {
				fallbackUDPCount++
			}
		}

		return ruleDrawerProxyInfo{
			targets:          targets,
			res:              res,
			isDirectWarp:     isDirectWarp,
			activeCount:      activeCount,
			hasOnline:        hasOnline,
			primaryUDPCount:  primaryUDPCount,
			primaryTCPOnly:   primaryTCPOnly,
			fallbackUDPCount: fallbackUDPCount,
		}
	}, nil)

	descMemo := ui.NewMemo(func() string {
		st := stateMemo.Get()
		cat := locales.Current()
		if st.isFinal {
			return cat.RoutingFinalDesc()
		}
		return localizedRuleDescriptionWith(cat, st.rule)
	})

	dsDrawerShell(dsDrawerSpec{
		BackdropKey: "rule-drawer-backdrop",
		PanelKey:    "rule-drawer-panel",
		OnDismiss:   func() { a.setActiveRuleDrawerID("") },
	}, func() {
		// Header aligned with ui_drawer_node.go
		ui.Row().Style(styleRuleDrawerHeader).Children(func() {
			// Left: eyebrow + dot & rule name
			ui.Column().Style(styleRuleDrawerTitleCol).Children(func() {
				dsDetailHeaderEyebrow(
					locales.RuleDrawerTitle,
					func() string {
						st := stateMemo.Get()
						cat := locales.Current()
						if st.isFinal {
							return "FINAL"
						}
						if st.rule.Enabled {
							return cat.StatusRunning()
						}
						return cat.StatusStopped()
					},
					func() s.Color {
						st := stateMemo.Get()
						if st.isFinal {
							return pal.accentText
						}
						if st.rule.Enabled {
							return pal.greenText
						}
						return pal.textDim
					},
				)
				ui.Row().Style(styleRuleDrawerTitleRow).Children(func() {
					ui.Show(func() bool {
						st := stateMemo.Get()
						return st.rule.Enabled || st.isFinal
					}, func() {
						statusDot(pal.green)
					}, func() {
						hollowStatusDot(pal.textDim.Alpha(0.5))
					})
					ui.Text(func() string {
						st := stateMemo.Get()
						cat := locales.Current()
						if st.isFinal {
							return cat.RoutingFinalFallback()
						}
						return localizedRuleNameWith(cat, st.rule)
					}).Style(styleRuleDrawerTitleText)
				})
			})

			// Right: Edit | Quick Switch (non-final) + Close
			ui.Row().Style(styleRuleDrawerActionsRow).Children(func() {
				subtleActionChip(iconEdit, locales.ActionEdit, false).
					Key("btn-drawer-edit-rule").
					Label(locales.RuleDrawerEdit).
					Tooltip(locales.RuleDrawerEdit).
					OnClick(func() {
						st := stateMemo.Peek()
						if st.isFinal {
							a.openEditFinalRuleFromDrawer()
						} else {
							a.openEditRuleFromDrawer(st.rule)
						}
					})

				ui.Show(func() bool { return !stateMemo.Get().isFinal }, func() {
					ui.Box().Style(styleRuleDrawerDivider)
					switchOn := ui.NewSignal(stateMemo.Peek().rule.Enabled)
					ui.Watch(func() bool { return stateMemo.Get().rule.Enabled }, func(enabled, _ bool) {
						if switchOn.Peek() != enabled {
							switchOn.Set(enabled)
						}
					})
					ui.Switch(switchOn, "").
						Key("drawer-toggle-rule").
						Label("drawer-toggle-rule").
						OnChange(func() {
							a.applyRuleDrawerToggle(stateMemo.Peek(), switchOn.Peek())
						})
				})

				quietRowIconButton(iconClose, locales.RuleDrawerClose, false, false).
					Key("btn-drawer-close-rule").
					Tooltip(locales.RuleDrawerClose).
					OnClick(func() { a.setActiveRuleDrawerID("") })
			})
		})

		// Body: Scrollable section cards
		dsDetailBody("rule-drawer-scroll", nil, func() {
			// 1. Basic Info Section
			dsDetailCard(func() {
				dsDetailSectionTitle(locales.RuleDrawerBasic)
				ui.Show(func() bool { return descMemo.Get() != "" }, func() {
					ui.Text(descMemo).Style(styleRuleDrawerDesc)
				})
				dsDetailKvGroup(func() {
					dsDetailKvRow(
						locales.RuleDrawerRuleID,
						func() string {
							st := stateMemo.Get()
							if st.isFinal {
								return "FINAL"
							}
							return st.rule.ID
						},
						true,
						false,
						func() s.Color {
							if stateMemo.Get().isFinal {
								return pal.accentText
							}
							return pal.text
						},
					)
				})
			})

			// 2. Outbound Action & Scheduling Section
			dsDetailCard(func() {
				dsDetailSectionTitle(locales.RuleDrawerAction)

				ui.DynamicOn(func() routing.ActionType {
					return stateMemo.Get().rule.Action.Type
				}, func(actType routing.ActionType) {
					switch actType {
					case routing.ActionBlock:
						dsDetailKvGroup(func() {
							dsDetailKvRow(
								locales.RuleActionLabel,
								locales.RoutingBlock,
								false, false, pal.redText,
							)
						})
						ui.Text(locales.RuleDrawerDescBlock).
							Style(styleRuleDrawerActionNote, s.TextColor(pal.textMuted))

					case routing.ActionDirect:
						dsDetailKvGroup(func() {
							dsDetailKvRow(
								locales.RuleActionLabel,
								locales.RoutingDirect,
								false, false, pal.text,
							)
							dsDetailKvRow(
								"DNS",
								locales.DnsDomesticBadge,
								false, false, pal.textMuted,
							)
						})
						ui.Text(locales.RuleDrawerDescDirect).
							Style(styleRuleDrawerActionNote, s.TextColor(pal.textMuted))

					default:
						a.renderRuleDrawerProxyAction(stateMemo, proxyInfoMemo)
					}
				})
			})

			// 3. Routing Criteria Section
			a.renderRuleDrawerCriteriaCard(stateMemo)
		})
	})
}

func (a *app) renderRuleDrawerProxyAction(stateMemo *ui.Memo[ruleDrawerViewState], proxyInfoMemo *ui.Memo[ruleDrawerProxyInfo]) {
	targetSummaryMemo := ui.NewMemo(func() string {
		st := stateMemo.Get()
		p := proxyInfoMemo.Get()
		cat := locales.Current()
		if len(p.targets) == 0 {
			return ""
		}
		isOrder := st.rule.Action.EffectiveDispatchPolicy() == routing.DispatchOrder
		targetParts := make([]string, 0, len(p.targets))
		for _, t := range p.targets {
			if t.Kind == routing.TargetNode {
				if svc, ok := a.serviceOrBuiltinWarp(t.Value); ok {
					part := svc.Name
					if svc.HasInlineWARP() {
						part += " +WARP"
					}
					targetParts = append(targetParts, part)
				} else {
					targetParts = append(targetParts, t.Value+" ("+cat.RuleTargetMissingNode()+")")
				}
			} else {
				targetParts = append(targetParts, "#"+t.Value)
			}
		}
		sep := ", "
		if isOrder && len(p.targets) > 1 {
			sep = " → "
		}
		return strings.Join(targetParts, sep)
	})

	dsDetailKvGroup(func() {
		dsDetailKvRow(
			locales.RuleActionLabel,
			func() string {
				cat := locales.Current()
				if proxyInfoMemo.Get().isDirectWarp {
					return cat.RoutingWarp()
				}
				return cat.RoutingProxy()
			},
			false, false, pal.text,
		)

		dsDetailKvRow(
			"DNS",
			func() string {
				st := stateMemo.Get()
				cat := locales.Current()
				if !st.isFinal && isRuleDomesticDNS(st.rule) {
					return cat.DnsDomesticBadge()
				}
				return cat.DnsRemoteBadge()
			},
			false, false, pal.textMuted,
		)

		ui.Show(func() bool { return len(proxyInfoMemo.Get().targets) == 0 }, func() {
			dsDetailKvRow(
				locales.RuleDrawerTargetsTitle,
				locales.RoutingProxyPool,
				false, false, pal.text,
			)
			dsDetailKvRow(
				locales.RuleDrawerActiveNodes,
				func() string {
					cat := locales.Current()
					if n := proxyInfoMemo.Get().activeCount; n > 0 {
						return cat.RuleDrawerNodesOnline(fmt.Sprint(n))
					}
					return cat.RuleDrawerNoNodesOnline()
				},
				false, true,
				func() s.Color {
					if proxyInfoMemo.Get().activeCount > 0 {
						return pal.greenText
					}
					return pal.amberText
				},
			)
		}, func() {
			dsDetailKvRow(
				locales.RuleDrawerTargetsTitle,
				targetSummaryMemo,
				false, false,
				func() s.Color {
					if len(proxyInfoMemo.Get().res.MissingNodeIDs) > 0 {
						return pal.amberText
					}
					return pal.text
				},
				targetSummaryMemo.Get,
			)
			dsDetailKvRow(
				locales.RuleDrawerDispatchTitle,
				func() string {
					st := stateMemo.Get()
					cat := locales.Current()
					dispatchLabel := cat.RuleDispatchSmart()
					if st.rule.Action.EffectiveDispatchPolicy() == routing.DispatchOrder {
						dispatchLabel = cat.RuleDispatchOrder()
					}
					if st.rule.Action.FallbackToPool {
						dispatchLabel += " · " + cat.RuleTargetFallbackBadge()
					} else {
						dispatchLabel += " · " + cat.RuleTargetStrictBadge()
					}
					return dispatchLabel
				},
				false, false, pal.textMuted,
			)
			dsDetailKvRow(
				locales.RuleDrawerActiveNodes,
				func() string {
					cat := locales.Current()
					if n := proxyInfoMemo.Get().res.OnlineCount; n > 0 {
						return cat.RuleDrawerNodesOnline(fmt.Sprint(n))
					}
					return cat.RuleDrawerNoNodesOnline()
				},
				false, true,
				func() s.Color {
					if proxyInfoMemo.Get().res.OnlineCount > 0 {
						return pal.greenText
					}
					return pal.amberText
				},
			)
		})
	})

	ui.Show(func() bool {
		p := proxyInfoMemo.Get()
		return len(p.targets) == 0 || p.isDirectWarp
	}, func() {
		ui.Text(func() string {
			p := proxyInfoMemo.Get()
			cat := locales.Current()
			if len(p.targets) == 0 {
				if p.hasOnline {
					return cat.RuleDrawerDescProxyPool()
				}
				return cat.RuleDrawerDescProxyPoolEmpty()
			}
			return cat.RuleDrawerDescWarp()
		}).Style(
			styleRuleDrawerActionNote,
			s.TextColor(func() s.Color {
				p := proxyInfoMemo.Get()
				if len(p.targets) == 0 && !p.hasOnline {
					return pal.amberText
				}
				return pal.textMuted
			}),
		)
	})

	ui.Show(func() bool {
		p := proxyInfoMemo.Get()
		if !p.hasOnline || p.isDirectWarp || len(p.res.OnlineNodes) == 0 {
			return false
		}
		return p.primaryUDPCount == 0 || p.primaryTCPOnly > 0
	}, func() {
		ui.Text(func() string {
			p := proxyInfoMemo.Get()
			cat := locales.Current()
			if p.primaryUDPCount == 0 {
				if p.fallbackUDPCount > 0 {
					return cat.RuleDrawerUDPFallbackPool(fmt.Sprint(p.fallbackUDPCount))
				}
				return cat.RuleDrawerUDPUnavailable()
			}
			return cat.RuleDrawerUDPAutoDispatch(fmt.Sprint(p.primaryUDPCount))
		}).Style(
			styleRuleDrawerActionNote,
			s.TextColor(func() s.Color {
				p := proxyInfoMemo.Get()
				if p.primaryUDPCount == 0 && p.fallbackUDPCount == 0 {
					return pal.amberText
				}
				return pal.textMuted
			}),
		)
	})

	ui.Show(func() bool {
		p := proxyInfoMemo.Get()
		return !p.hasOnline && len(p.res.OfflineNodes) > 0
	}, func() {
		ui.Row().Style(s.Align(s.Center), s.Padding(4, 0, 0, 0)).Children(func() {
			subtleActionChip(iconPlay, locales.RuleDrawerStartTargetNodes, false).
				Key("btn-drawer-start-rule-nodes").
				OnClick(func() {
					a.startServicesSubset(proxyInfoMemo.Peek().res.OfflineNodes)
				})
		})
	})

	onlineNodesMemo := ui.NewMemoFunc(func() []config.Service {
		return proxyInfoMemo.Get().res.OnlineNodes
	}, func(x, y []config.Service) bool {
		if len(x) != len(y) {
			return false
		}
		for i := range x {
			if x[i].ID != y[i].ID || x[i].Name != y[i].Name ||
				x[i].UDPMode != y[i].UDPMode || x[i].EnableWARP != y[i].EnableWARP ||
				x[i].SplitWarpNode != y[i].SplitWarpNode ||
				x[i].DetourServiceID != y[i].DetourServiceID || x[i].Protocol != y[i].Protocol {
				return false
			}
		}
		return true
	})

	ui.Show(func() bool { return len(onlineNodesMemo.Get()) > 0 }, func() {
		ui.Column().Style(styleRuleDrawerCandidatesWrap).Children(func() {
			ui.Text(locales.RuleDrawerCandidatesTitle).
				Style(s.FontSize(11), s.FontWeight(s.Medium), s.TextColor(pal.textDim))
			ui.Row().Style(styleRuleCriteriaWrap).Children(func() {
				ui.ForStore(onlineNodesMemo, func(svc config.Service) string { return svc.ID }, func(svcStore *ui.Store[config.Service]) {
					labelMemo := ui.NewMemo(func() string {
						_ = a.sig.telemetryRev.Get()
						svc := svcStore.Get()
						if !a.nodeSupportsUDP(svc) {
							return svc.Name + " · " + locales.Current().RuleDrawerNodeTCPOnlyBadge()
						}
						return svc.Name
					})
					renderRuleCriteriaChip(labelMemo, true)
				})
			})
		})
	})
}

func (a *app) renderRuleDrawerCriteriaCard(stateMemo *ui.Memo[ruleDrawerViewState]) {
	hasGeoCriteria := ui.NewMemo(func() bool {
		r := stateMemo.Get().rule
		return len(r.GeoSite) > 0 || len(r.GeoIP) > 0
	})
	hasAnyCriteria := ui.NewMemo(func() bool {
		r := stateMemo.Get().rule
		return len(r.GeoSite) > 0 || len(r.GeoIP) > 0 ||
			len(r.DomainFull) > 0 || len(r.DomainSuffix) > 0 ||
			len(r.IPCidr) > 0 || len(r.DomainKeyword) > 0
	})

	geoSiteMemo := ui.NewMemoFunc(func() []string { return stateMemo.Get().rule.GeoSite }, slices.Equal)
	geoIPMemo := ui.NewMemoFunc(func() []string { return stateMemo.Get().rule.GeoIP }, slices.Equal)
	domainFullMemo := ui.NewMemoFunc(func() []string { return stateMemo.Get().rule.DomainFull }, slices.Equal)
	domainSuffixMemo := ui.NewMemoFunc(func() []string { return stateMemo.Get().rule.DomainSuffix }, slices.Equal)
	ipCidrMemo := ui.NewMemoFunc(func() []string { return stateMemo.Get().rule.IPCidr }, slices.Equal)
	domainKeywordMemo := ui.NewMemoFunc(func() []string { return stateMemo.Get().rule.DomainKeyword }, slices.Equal)

	dsDetailCard(func() {
		ui.Row().Style(s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
			dsDetailSectionTitle(locales.RuleDrawerCriteria)
			ui.Show(hasGeoCriteria.Get, func() {
				ui.Text(func() string {
					cat := locales.Current()
					if a.sig.geoDataReady.Get() {
						return cat.GeodataStatusReady()
					}
					return cat.RulePendingGeoData()
				}).Style(
					s.FontSize(11),
					s.FontWeight(s.Medium),
					s.TextColor(func() s.Color {
						if a.sig.geoDataReady.Get() {
							return pal.greenText
						}
						return pal.amberText
					}),
				)
			})
		})

		ui.Column().Style(s.Gap(10)).Children(func() {
			ui.Show(func() bool { return len(geoSiteMemo.Get()) > 0 }, func() {
				ui.Column().Style(s.Gap(6)).Children(func() {
					dsDetailSubTitle(locales.RuleDrawerGeoSiteTitle)
					ui.Row().Style(styleRuleCriteriaWrap).Children(func() {
						ui.For(geoSiteMemo, func(gs string) string { return gs }, func(gs string) {
							renderRuleCriteriaChip("geosite:"+gs, true)
						})
					})
				})
			})

			ui.Show(func() bool { return len(geoIPMemo.Get()) > 0 }, func() {
				ui.Column().Style(s.Gap(6)).Children(func() {
					dsDetailSubTitle(locales.RuleDrawerGeoIPTitle)
					ui.Row().Style(styleRuleCriteriaWrap).Children(func() {
						ui.For(geoIPMemo, func(gi string) string { return gi }, func(gi string) {
							renderRuleCriteriaChip("geoip:"+gi, true)
						})
					})
				})
			})

			renderRuleCriteriaGroup(locales.RuleDrawerDomainFullTitle, domainFullMemo, "", "")
			renderRuleCriteriaGroup(locales.RuleDrawerDomainSuffixTitle, domainSuffixMemo, "", "")
			renderRuleCriteriaGroup(locales.RuleDrawerIPCidrTitle, ipCidrMemo, "", "")
			renderRuleCriteriaGroup(locales.RuleDrawerKeywordTitle, domainKeywordMemo, "*", "*")

			ui.Show(func() bool { return !hasAnyCriteria.Get() }, func() {
				ui.Row().Style(s.Align(s.Center), s.Gap(8)).Children(func() {
					renderRuleCriteriaChip("MATCH: *", true)
					ui.Text(locales.RuleDrawerNoCriteria).
						Style(s.FontSize(11), s.TextColor(pal.textMuted), s.Grow(1), s.Shrink(1), s.MinWidth(0))
				})
			})
		})
	})
}

func renderRuleCriteriaGroup(title func() string, items *ui.Memo[[]string], prefix, suffix string) {
	ui.Show(func() bool { return len(items.Get()) > 0 }, func() {
		ui.Column().Style(s.Gap(6)).Children(func() {
			ui.Text(func() string {
				return fmt.Sprintf("%s (%d)", title(), len(items.Get()))
			}).Style(styleRuleCriteriaGroupTitle)
			ui.Row().Style(styleRuleCriteriaWrap).Children(func() {
				ui.For(items, func(item string) string { return item }, func(item string) {
					renderRuleCriteriaChip(prefix+item+suffix, true)
				})
			})
		})
	})
}

func (a *app) applyRuleDrawerToggle(st ruleDrawerViewState, enabled bool) {
	if !st.found || st.isFinal {
		return
	}
	if isCategoryAdsBlockRule(st.rule) {
		a.setBlockerBlockAds(enabled)
		if enabled {
			a.toast("已启用内置广告拦截")
		} else {
			a.toast("已关闭内置广告拦截")
		}
		return
	}
	if st.ruleIndex < 0 || st.ruleIndex >= len(a.state.RoutingRules) || a.state.RoutingRules[st.ruleIndex].ID != st.rule.ID {
		for i, r := range a.state.RoutingRules {
			if r.ID == st.rule.ID {
				st.ruleIndex = i
				break
			}
		}
	}
	if st.ruleIndex < 0 || st.ruleIndex >= len(a.state.RoutingRules) {
		return
	}
	a.state.RoutingRules[st.ruleIndex].Enabled = enabled
	a.saveState()
	if enabled && a.state.RoutingRules[st.ruleIndex].Action.TargetsNode(config.BuiltinWarpServiceID) {
		a.startBuiltinWarpService()
	}
}

func renderRuleCriteriaChip[V ui.StringValue](text V, mono bool) {
	ui.Row().Style(styleRuleCriteriaChip).Children(func() {
		if mono {
			ui.Text(text).Style(styleRuleCriteriaTextMono)
		} else {
			ui.Text(text).Style(styleRuleCriteriaText)
		}
	})
}

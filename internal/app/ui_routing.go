package app

import (
	"fmt"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"naive-client/internal/config"
	"naive-client/internal/routing"
)

func (a *app) resetRoutingPresets() {
	a.state.RoutingRules = routing.DefaultPresets()
	a.state.RoutingFinal = routing.RouteAction{Type: routing.ActionProxyPool}
	a.state.BlockerBlockAds = true
	a.saveState()
	a.toast("已恢复为默认分流预设")
}

func (a *app) cycleFinalAction() {
	if a.state.RoutingFinal.Type == routing.ActionProxyPool && len(a.state.RoutingFinal.NormalizedTargets()) == 0 {
		a.state.RoutingFinal = routing.RouteAction{Type: routing.ActionDirect}
	} else if a.state.RoutingFinal.Type == routing.ActionDirect {
		a.state.RoutingFinal = routing.NewWarpTargetAction()
	} else if a.state.RoutingFinal.TargetsNode(config.BuiltinWarpServiceID) {
		a.state.RoutingFinal = routing.NewProxyAction([]routing.TargetRef{{Kind: routing.TargetTag, Value: "AI"}}, routing.DispatchSmart, false)
	} else {
		a.state.RoutingFinal = routing.RouteAction{Type: routing.ActionProxyPool}
	}
	a.saveState()
}

func parseLines(text string) []string {
	var out []string
	lines := strings.Split(text, "\n")
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line != "" {
			out = append(out, line)
		}
	}
	return out
}

func parseCommaOrLines(text string) []string {
	var out []string
	repl := strings.ReplaceAll(text, "\n", ",")
	parts := strings.Split(repl, ",")
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

func addTag(tags *[]string, tag string) {
	tag = strings.TrimSpace(tag)
	tag = strings.TrimPrefix(tag, "#")
	if tag == "" {
		return
	}
	for _, t := range *tags {
		if strings.EqualFold(t, tag) {
			return
		}
	}
	*tags = append(*tags, tag)
}

func filterSuggestedTags(allTags []string, currentTags []string, query string, maxSuggestions int) []string {
	existingMap := make(map[string]bool)
	for _, t := range currentTags {
		existingMap[strings.ToLower(strings.TrimSpace(t))] = true
	}

	query = strings.ToLower(strings.TrimSpace(query))
	var matches []string

	if query != "" {
		var prefixMatches []string
		var containsMatches []string
		for _, t := range allTags {
			cleanTag := strings.TrimSpace(t)
			if cleanTag == "" || existingMap[strings.ToLower(cleanTag)] {
				continue
			}
			tLower := strings.ToLower(cleanTag)
			if strings.HasPrefix(tLower, query) {
				prefixMatches = append(prefixMatches, cleanTag)
			} else if strings.Contains(tLower, query) {
				containsMatches = append(containsMatches, cleanTag)
			}
		}
		matches = append(prefixMatches, containsMatches...)
		if len(matches) > maxSuggestions {
			matches = matches[:maxSuggestions]
		}
		return matches
	}

	for _, t := range allTags {
		cleanTag := strings.TrimSpace(t)
		if cleanTag == "" || existingMap[strings.ToLower(cleanTag)] {
			continue
		}
		matches = append(matches, cleanTag)
		if len(matches) >= maxSuggestions {
			break
		}
	}
	return matches
}

func (a *app) renderChipsTagInput(
	key string,
	labelFn func() string,
	tagsPtr *[]string,
	querySig *ui.Signal[string],
	queryPtr *string,
	placeholderFn func() string,
	allKnownTagsFn func() []string,
	isGeoData bool,
) {
	tagsMemo := ui.NewMemoFunc(func() []string {
		_ = a.sig.ruleEditorRev.Get()
		out := make([]string, len(*tagsPtr))
		copy(out, *tagsPtr)
		return out
	}, nil)

	knownMemo := ui.NewMemoFunc(func() []string {
		_ = a.sig.geoDataReady.Get()
		_ = a.sig.coreVersionsRev.Get()
		return allKnownTagsFn()
	}, nil)

	isDisabledMemo := ui.NewMemo(func() bool {
		return isGeoData && len(knownMemo.Get()) == 0
	})

	suggestionsMemo := ui.NewMemoFunc(func() []string {
		if isDisabledMemo.Get() {
			return nil
		}
		return filterSuggestedTags(knownMemo.Get(), tagsMemo.Get(), querySig.Get(), 7)
	}, nil)

	ui.Column().Style(s.Gap(6)).Children(func() {
		// Label row with count
		ui.Row().Style(s.Align(s.Center), s.Gap(6)).Children(func() {
			ui.Text(labelFn).Style(s.FontSize(12), s.FontWeight(s.Medium), s.TextColor(pal.text))
			ui.Show(func() bool { return len(tagsMemo.Get()) > 0 }, func() {
				tagPill(func() string { return fmt.Sprintf("%d", len(tagsMemo.Get())) }, pal.accentText, pal.accentBg)
			})
		})

		// Container box mimicking a chip-input field
		ui.Row().Key(key+"-container").Style(
			s.Align(s.Center), s.Gap(6), s.Wrap(true),
			s.Padding(6, 8, 6, 8), s.Radius(6),
			s.BorderWidth(1),
			s.Dynamic(func() s.Attr {
				if isDisabledMemo.Get() {
					return s.Of(
						s.Background(pal.elevated.Alpha(0.4)),
						s.BorderColor(pal.borderSubtle.Alpha(0.4)),
						s.Opacity(0.65),
					)
				}
				return s.Of(
					s.Background(pal.surface),
					s.BorderColor(pal.borderSubtle),
					s.Opacity(1),
				)
			}),
		).Children(func() {
			// Render existing tags as chips
			ui.For(tagsMemo, func(t string) string { return t }, func(tagVal string) {
				ui.Row().Key(fmt.Sprintf("%s-pill-%s", key, tagVal)).Style(
					s.Align(s.Center), s.Gap(4),
					s.PaddingX(6), s.PaddingY(2), s.Radius(4),
					s.Background(pal.elevated), s.BorderWidth(1), s.BorderColor(pal.borderSubtle),
				).Children(func() {
					ui.Text(tagVal).Style(s.FontSize(11), s.FontWeight(s.Medium), s.TextColor(pal.text))
					ui.Show(func() bool { return !isDisabledMemo.Get() }, func() {
						ui.ButtonBase().
							Key(fmt.Sprintf("%s-del-%s", key, tagVal)).
							Label("del-tag-"+tagVal).
							Style(s.Radius(999), s.PaddingX(2), s.Background(s.Transparent)).
							OnClick(func() {
								var newTags []string
								for _, elem := range *tagsPtr {
									if elem != tagVal {
										newTags = append(newTags, elem)
									}
								}
								*tagsPtr = newTags
								bumpRev(a.sig.ruleEditorRev)
							}).
							Children(func() {
								ui.Text("×").Style(s.FontSize(11), s.FontWeight(s.Bold), s.TextColor(pal.textDim))
							})
					})
				})
			})

			// Inline text input to type and add new tag
			inp := ui.TextInput(querySig).
				Placeholder(func() string {
					if isDisabledMemo.Get() {
						return a.catalogTracked().GeodataStatusMissing()
					}
					return placeholderFn()
				}).
				ReadOnly(isDisabledMemo.Get)
			inp.Key(key+"-input").
				Label(labelFn).
				Disabled(isDisabledMemo.Get).
				Style(
					s.Height(24), s.Radius(4), s.FontSize(11),
					s.Background(s.Transparent), s.BorderWidth(0), s.BorderColor(s.Transparent),
				).
				OnChange(func() {
					q := querySig.Peek()
					*queryPtr = q
					if !isDisabledMemo.Peek() && (strings.Contains(q, ",") || strings.Contains(q, "\n")) {
						for _, pt := range parseCommaOrLines(q) {
							addTag(tagsPtr, pt)
						}
						*queryPtr = ""
						querySig.Set("")
						bumpRev(a.sig.ruleEditorRev)
					}
				})
		})

		// Suggestions or download guidance
		ui.Show(isDisabledMemo.Get, func() {
			ui.ButtonBase().
				Key(key+"-guide-download").
				Style(
					s.Radius(4), s.PaddingX(8), s.PaddingY(3),
					s.Background(pal.elevated), s.BorderWidth(1), s.BorderColor(pal.amber.Alpha(0.3)),
				).
				OnClick(func() {
					if !a.updatingGeoData {
						a.triggerUpdateGeoData()
					}
				}).
				Children(func() {
					ui.Row().Style(s.Align(s.Center), s.Gap(4)).Children(func() {
						ui.Icon(iconDownload).Style(s.Width(11), s.Height(11), s.TextColor(pal.amberText))
						ui.Text(func() string {
							_ = a.sig.coreVersionsRev.Get()
							cat := a.catalogTracked()
							if a.updatingGeoData {
								return cat.GeodataDownloading()
							}
							return cat.GeodataDownloadGuide()
						}).Style(s.FontSize(11), s.TextColor(pal.amberText))
					})
				})
		})

		ui.Show(func() bool { return !isDisabledMemo.Get() && len(suggestionsMemo.Get()) > 0 }, func() {
			ui.Row().Style(s.Align(s.Center), s.Gap(6), s.Wrap(true)).Children(func() {
				ui.For(suggestionsMemo, func(sug string) string { return sug }, func(sugTag string) {
					ui.ButtonBase().
						Key(fmt.Sprintf("%s-sug-%s", key, sugTag)).
						Style(s.Radius(4), s.PaddingX(6), s.PaddingY(2), s.Background(pal.elevated)).
						OnClick(func() {
							addTag(tagsPtr, sugTag)
							*queryPtr = ""
							querySig.Set("")
							bumpRev(a.sig.ruleEditorRev)
						}).
						Children(func() {
							ui.Text("+ "+sugTag).Style(s.FontSize(11), s.TextColor(pal.accentText))
						})
				})
			})
		})
	})
}

func (a *app) hasTargetRef(kind routing.TargetKind, value string) bool {
	for _, t := range a.ruleEditor.targets {
		if t.Kind != kind {
			continue
		}
		if kind == routing.TargetTag && strings.EqualFold(t.Value, value) {
			return true
		}
		if kind == routing.TargetNode && t.Value == value {
			return true
		}
	}
	return false
}

func (a *app) toggleTargetRef(kind routing.TargetKind, value string) {
	value = strings.TrimSpace(value)
	if kind == routing.TargetTag {
		value = strings.TrimSpace(strings.TrimPrefix(value, "#"))
	}
	if value == "" {
		return
	}
	for i, t := range a.ruleEditor.targets {
		if t.Kind != kind {
			continue
		}
		match := (kind == routing.TargetNode && t.Value == value) || (kind == routing.TargetTag && strings.EqualFold(t.Value, value))
		if match {
			a.ruleEditor.targets = append(a.ruleEditor.targets[:i], a.ruleEditor.targets[i+1:]...)
			bumpRev(a.sig.ruleEditorRev)
			return
		}
	}
	a.ruleEditor.targets = append(a.ruleEditor.targets, routing.TargetRef{Kind: kind, Value: value})
	bumpRev(a.sig.ruleEditorRev)
}

func (a *app) addTargetFromQuery(raw string) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return
	}
	if strings.HasPrefix(raw, "#") {
		tag := strings.TrimSpace(strings.TrimPrefix(raw, "#"))
		if tag != "" && !a.hasTargetRef(routing.TargetTag, tag) {
			a.ruleEditor.targets = append(a.ruleEditor.targets, routing.TargetRef{Kind: routing.TargetTag, Value: tag})
			bumpRev(a.sig.ruleEditorRev)
		}
		return
	}
	clean := strings.TrimSpace(strings.TrimPrefix(raw, "@"))
	for _, svc := range a.allSelectableNodes() {
		if strings.EqualFold(svc.Name, clean) || svc.ID == clean {
			if !a.hasTargetRef(routing.TargetNode, svc.ID) {
				a.ruleEditor.targets = append(a.ruleEditor.targets, routing.TargetRef{Kind: routing.TargetNode, Value: svc.ID})
				bumpRev(a.sig.ruleEditorRev)
			}
			return
		}
	}
	if !a.hasTargetRef(routing.TargetTag, clean) {
		a.ruleEditor.targets = append(a.ruleEditor.targets, routing.TargetRef{Kind: routing.TargetTag, Value: clean})
		bumpRev(a.sig.ruleEditorRev)
	}
}

func (a *app) moveTargetRef(idx int, delta int) {
	next := idx + delta
	if idx < 0 || idx >= len(a.ruleEditor.targets) || next < 0 || next >= len(a.ruleEditor.targets) {
		return
	}
	a.ruleEditor.targets[idx], a.ruleEditor.targets[next] = a.ruleEditor.targets[next], a.ruleEditor.targets[idx]
	bumpRev(a.sig.ruleEditorRev)
}

type targetChipItem struct {
	idx     int
	total   int
	ref     routing.TargetRef
	isOrder bool
}

func (a *app) renderProxyTargetPicker() {
	targetsMemo := ui.NewMemoFunc(func() []targetChipItem {
		_ = a.sig.ruleEditorRev.Get()
		isOrder := a.sig.ruleEditorDispatchIdx.Get() == 1
		n := len(a.ruleEditor.targets)
		items := make([]targetChipItem, n)
		for i, t := range a.ruleEditor.targets {
			items[i] = targetChipItem{idx: i, total: n, ref: t, isOrder: isOrder}
		}
		return items
	}, nil)

	visibleNodesMemo := ui.NewMemoFunc(func() []config.Service {
		_ = a.sig.services.Get()
		q := strings.ToLower(strings.TrimSpace(a.sig.ruleEditorTargetQuery.Get()))
		if strings.HasPrefix(q, "#") {
			return nil
		}
		nodeQuery := q
		if strings.HasPrefix(nodeQuery, "@") {
			nodeQuery = strings.TrimSpace(strings.TrimPrefix(nodeQuery, "@"))
		}
		nodes := a.allSelectableNodes()
		var out []config.Service
		for _, svc := range nodes {
			if nodeQuery != "" {
				protoStr := strings.ToLower(string(svc.EffectiveProtocol()))
				if !strings.Contains(strings.ToLower(svc.Name), nodeQuery) &&
					!strings.Contains(strings.ToLower(svc.ID), nodeQuery) &&
					!strings.Contains(protoStr, nodeQuery) {
					continue
				}
			}
			out = append(out, svc)
		}
		return out
	}, nil)

	visibleTagsMemo := ui.NewMemoFunc(func() []string {
		_ = a.sig.services.Get()
		q := strings.ToLower(strings.TrimSpace(a.sig.ruleEditorTargetQuery.Get()))
		allTags := a.allKnownServiceTags()
		tagFilter := strings.TrimSpace(strings.TrimPrefix(q, "#"))
		var out []string
		for _, t := range allTags {
			if tagFilter == "" || strings.Contains(strings.ToLower(t), tagFilter) {
				out = append(out, t)
			}
		}
		return out
	}, nil)

	ui.Column().Key("rule-proxy-target-picker").Style(s.Gap(6)).Children(func() {
		// Header row: Label + Mode Pill + Clear button
		ui.Row().Style(s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(8)).Children(func() {
			ui.Row().Style(s.Align(s.Center), s.Gap(6)).Children(func() {
				ui.Text(func() string { return a.catalogTracked().RuleTargetLabel() }).
					Style(s.FontSize(12), s.FontWeight(s.Semibold), s.TextColor(pal.text))
				tagPill(func() string {
					items := targetsMemo.Get()
					if len(items) == 0 {
						return a.catalogTracked().RoutingProxyPool()
					}
					return fmt.Sprintf("%d", len(items))
				}, pal.accentText, pal.accentBg)
			})
			ui.Show(func() bool { return len(targetsMemo.Get()) > 0 }, func() {
				ui.ButtonBase().
					Key("btn-clear-rule-targets").
					Label(func() string { return a.catalogTracked().RuleTargetClearAll() }).
					Style(
						s.Radius(4), s.PaddingX(8), s.PaddingY(2),
						s.Background(pal.elevated), s.BorderWidth(1), s.BorderColor(pal.borderSubtle),
					).
					OnClick(func() {
						a.ruleEditor.targets = nil
						a.ruleEditor.targetQuery = ""
						a.sig.ruleEditorTargetQuery.Set("")
						bumpRev(a.sig.ruleEditorRev)
					}).
					Children(func() {
						ui.Text(func() string { return a.catalogTracked().RuleTargetClearAll() }).
							Style(s.FontSize(11), s.TextColor(pal.textMuted))
					})
			})
		})

		// Unified Chip Box + Quick-Pick Palette
		dsInsetBox("rule-target-picker-box", func() {
			// Selected Chips + Inline Query Input
			ui.Row().Key("rule-target-chips-row").Style(s.Align(s.Center), s.Gap(6), s.Wrap(true)).Children(func() {
				ui.ForStore(targetsMemo, func(item targetChipItem) string {
					return string(item.ref.Kind) + ":" + item.ref.Value
				}, func(itemStore *ui.Store[targetChipItem]) {
					ref := itemStore.Peek().ref
					chipKey := fmt.Sprintf("rule-target-chip-%s-%s", ref.Kind, ref.Value)
					isNode := ref.Kind == routing.TargetNode
					idxMemo := itemStore.Select(func(it *targetChipItem) int { return it.idx })
					orderNumMemo := itemStore.Select(func(it *targetChipItem) int { return it.idx + 1 })
					showOrderMemo := itemStore.Select(func(it *targetChipItem) bool { return it.isOrder && it.total > 1 })
					canMoveLeftMemo := itemStore.Select(func(it *targetChipItem) bool { return it.isOrder && it.total > 1 && it.idx > 0 })
					canMoveRightMemo := itemStore.Select(func(it *targetChipItem) bool { return it.isOrder && it.total > 1 && it.idx < it.total-1 })

					var labelText string
					var svc config.Service
					var foundSvc bool
					var missing bool
					if isNode {
						svc, foundSvc = a.serviceOrBuiltinWarp(ref.Value)
						if !foundSvc {
							missing = true
							labelText = ref.Value
						} else {
							labelText = svc.Name
						}
					} else {
						labelText = "#" + ref.Value
					}

					chipBg := pal.accentBg
					chipBorder := pal.accent.Alpha(0.35)
					chipText := pal.accentText
					if isNode && missing {
						chipBg = pal.amberBg
						chipBorder = pal.amber.Alpha(0.5)
						chipText = pal.amberText
					} else if isNode {
						chipBg = pal.elevated
						chipBorder = pal.borderSubtle
						chipText = pal.text
					}

					ui.Row().Key(chipKey).Style(
						s.Align(s.Center), s.Gap(4),
						s.PaddingX(7), s.PaddingY(3), s.Radius(5),
						s.Background(chipBg), s.BorderWidth(1), s.BorderColor(chipBorder),
					).Children(func() {
						ui.Show(showOrderMemo, func() {
							ui.Textf("%d.", orderNumMemo).Style(s.FontSize(10), s.FontWeight(s.Bold), s.TextColor(pal.textDim))
						})
						if isNode {
							ui.Box().Style(
								s.Size(6, 6), s.Radius(3),
								s.Background(func() s.Color {
									running := a.sig.runningIDs.Get()
									if missing {
										return pal.amber
									}
									if foundSvc && running[svc.ID] {
										return pal.green
									}
									return pal.textDim.Alpha(0.45)
								}),
							)
						}
						ui.Text(labelText).Style(s.FontSize(11), s.FontWeight(s.Medium), s.TextColor(chipText))
						if isNode && foundSvc && svc.EnableWARP {
							tagPill("+WARP", pal.greenText, pal.greenBg)
						}
						if isNode && missing {
							tagPill(func() string { return a.catalogTracked().RuleTargetMissingNode() }, pal.amberText, pal.amberBg)
						}
						ui.Show(canMoveLeftMemo, func() {
							ui.ButtonBase().
								Key(chipKey+"-left").
								Label("move-left-"+ref.Value).
								Style(s.Radius(3), s.PaddingX(3), s.Background(s.Transparent)).
								OnClick(func() { a.moveTargetRef(idxMemo.Peek(), -1) }).
								Children(func() {
									ui.Text("‹").Style(s.FontSize(11), s.FontWeight(s.Bold), s.TextColor(pal.textDim))
								})
						})
						ui.Show(canMoveRightMemo, func() {
							ui.ButtonBase().
								Key(chipKey+"-right").
								Label("move-right-"+ref.Value).
								Style(s.Radius(3), s.PaddingX(3), s.Background(s.Transparent)).
								OnClick(func() { a.moveTargetRef(idxMemo.Peek(), 1) }).
								Children(func() {
									ui.Text("›").Style(s.FontSize(11), s.FontWeight(s.Bold), s.TextColor(pal.textDim))
								})
						})
						ui.ButtonBase().
							Key(fmt.Sprintf("rule-target-del-%s-%s", ref.Kind, ref.Value)).
							Label("del-target-"+ref.Value).
							Style(s.Radius(999), s.PaddingX(2), s.Background(s.Transparent)).
							OnClick(func() { a.toggleTargetRef(ref.Kind, ref.Value) }).
							Children(func() {
								ui.Text("×").Style(s.FontSize(11), s.FontWeight(s.Bold), s.TextColor(pal.textDim))
							})
					})
				})

				targetInp := ui.TextInput(a.sig.ruleEditorTargetQuery).
					Placeholder(func() string {
						cat := a.catalogTracked()
						if len(targetsMemo.Get()) > 0 {
							return cat.RuleTargetHintMore()
						}
						return cat.RuleTargetHintEmpty()
					}).
					OnSubmit(func() {
						q := strings.TrimSpace(a.sig.ruleEditorTargetQuery.Peek())
						if q != "" {
							a.addTargetFromQuery(q)
							a.ruleEditor.targetQuery = ""
							a.sig.ruleEditorTargetQuery.Set("")
						}
					})
				targetInp.Key("rule-set-target-input").
					Label(func() string { return a.catalogTracked().RuleTargetLabel() }).
					Style(
						s.Height(24), s.Radius(4), s.FontSize(11), s.Grow(1), s.MinWidth(160),
						s.Background(s.Transparent), s.BorderWidth(0), s.BorderColor(s.Transparent),
					).
					OnChange(func() {
						q := a.sig.ruleEditorTargetQuery.Peek()
						a.ruleEditor.targetQuery = q
						if strings.Contains(q, ",") || strings.Contains(q, "\n") {
							for _, pt := range parseCommaOrLines(q) {
								a.addTargetFromQuery(pt)
							}
							a.ruleEditor.targetQuery = ""
							a.sig.ruleEditorTargetQuery.Set("")
						}
					})
			})

			ui.Box().Style(s.Width(s.Fill), s.Height(1), s.Background(pal.borderSubtle))

			// Group A: Direct Node Suggestions
			ui.Column().Key("rule-pick-nodes-group").Style(s.Gap(5)).Children(func() {
				ui.Text(func() string { return a.catalogTracked().RuleTargetNodesGroup() }).
					Style(s.FontSize(11), s.FontWeight(s.Medium), s.TextColor(pal.textMuted))
				ui.Row().Style(s.Align(s.Center), s.Gap(6), s.Wrap(true)).Children(func() {
					ui.ForStore(visibleNodesMemo, func(svc config.Service) string { return svc.ID }, func(svcStore *ui.Store[config.Service]) {
						svcID := svcStore.Peek().ID
						nameMemo := svcStore.Select(func(s *config.Service) string { return s.Name })
						protoMemo := svcStore.Select(func(s *config.Service) string { return strings.ToUpper(string(s.EffectiveProtocol())) })
						isBuiltinMemo := svcStore.Select(func(s *config.Service) bool { return s.IsBuiltinWarp() })
						hasWarpMemo := svcStore.Select(func(s *config.Service) bool { return !s.IsBuiltinWarp() && s.EnableWARP })
						selectedFn := func() bool {
							_ = a.sig.ruleEditorRev.Get()
							return a.hasTargetRef(routing.TargetNode, svcID)
						}
						ui.ButtonBase().
							Key("rule-pick-node-"+svcID).
							Label("pick-node-"+svcID).
							Style(
								s.Radius(5), s.PaddingX(8), s.PaddingY(4), s.BorderWidth(1),
								s.Background(pal.elevated), s.BorderColor(pal.borderSubtle),
								s.When(selectedFn, s.Background(pal.accentBg), s.BorderColor(pal.accent.Alpha(0.5))),
							).
							OnClick(func() {
								a.toggleTargetRef(routing.TargetNode, svcID)
								a.ruleEditor.targetQuery = ""
								a.sig.ruleEditorTargetQuery.Set("")
							}).
							Children(func() {
								ui.Row().Style(s.Align(s.Center), s.Gap(5)).Children(func() {
									ui.Box().Style(
										s.Size(6, 6), s.Radius(3),
										s.Background(func() s.Color {
											if a.sig.runningIDs.Get()[svcID] {
												return pal.green
											}
											return pal.textDim.Alpha(0.45)
										}),
									)
									ui.Text(nameMemo).Style(s.FontSize(11), s.FontWeight(s.Medium), s.TextColor(pal.text))
									ui.Text(protoMemo).Style(s.FontSize(dsFontMicro), s.TextColor(pal.textDim))
									ui.Show(isBuiltinMemo, func() {
										tagPill(func() string { return a.catalogTracked().TagBuiltin() }, pal.greenText, pal.greenBg)
									})
									ui.Show(hasWarpMemo, func() {
										tagPill("+WARP", pal.greenText, pal.greenBg)
									})
								})
							})
					})
				})
			})

			// Group B: Tag Pool Suggestions
			ui.Show(func() bool { return len(visibleTagsMemo.Get()) > 0 }, func() {
				ui.Column().Key("rule-pick-tags-group").Style(s.Gap(5)).Children(func() {
					ui.Text(func() string { return a.catalogTracked().RuleTargetTagsGroup() }).
						Style(s.FontSize(11), s.FontWeight(s.Medium), s.TextColor(pal.textMuted))
					ui.Row().Style(s.Align(s.Center), s.Gap(6), s.Wrap(true)).Children(func() {
						ui.For(visibleTagsMemo, func(t string) string { return t }, func(tagVal string) {
							selectedFn := func() bool {
								_ = a.sig.ruleEditorRev.Get()
								return a.hasTargetRef(routing.TargetTag, tagVal)
							}
							ui.ButtonBase().
								Key("rule-pick-tag-"+tagVal).
								Label("pick-tag-"+tagVal).
								Style(
									s.Radius(5), s.PaddingX(8), s.PaddingY(3), s.BorderWidth(1),
									s.Dynamic(func() s.Attr {
										if selectedFn() {
											return s.Of(s.Background(pal.accentBg), s.BorderColor(pal.accent.Alpha(0.5)))
										}
										return s.Of(s.Background(pal.elevated), s.BorderColor(pal.borderSubtle))
									}),
								).
								OnClick(func() {
									a.toggleTargetRef(routing.TargetTag, tagVal)
									a.ruleEditor.targetQuery = ""
									a.sig.ruleEditorTargetQuery.Set("")
								}).
								Children(func() {
									ui.Text("#"+tagVal).Style(s.FontSize(11), s.FontWeight(s.Medium), s.TextColor(pal.accentText))
								})
						})
					})
				})
			})
		})

		// Dispatch Policy & Isolation Bar
		dsInsetBox("rule-policy-bar", func() {
			dsSettingHeaderRow(
				"",
				func() string { return a.catalogTracked().RuleDispatchPolicyLabel() },
				func() string {
					cat := a.catalogTracked()
					if a.sig.ruleEditorDispatchIdx.Get() == 1 {
						return cat.RuleDispatchOrderDesc()
					}
					return cat.RuleDispatchSmartDesc()
				},
				true,
				func() {
					segmentedOptions(a.sig.ruleEditorDispatchIdx, []segmentedOption{
						{LabelFn: func() string { return a.catalogTracked().RuleDispatchSmart() }},
						{LabelFn: func() string { return a.catalogTracked().RuleDispatchOrder() }},
					}, func() {
						if a.sig.ruleEditorDispatchIdx.Peek() == 1 {
							a.ruleEditor.dispatchPolicy = routing.DispatchOrder
						} else {
							a.ruleEditor.dispatchPolicy = routing.DispatchSmart
						}
						bumpRev(a.sig.ruleEditorRev)
					}).Key("rule-dispatch-policy")
				},
			)

			ui.Show(func() bool { return len(targetsMemo.Get()) > 0 }, func() {
				ui.Box().Style(s.Width(s.Fill), s.Height(1), s.Background(pal.borderSubtle))

				dsSettingHeaderRow(
					"rule-isolation-row",
					func() string { return a.catalogTracked().RuleStrictIsolationLabel() },
					func() string {
						cat := a.catalogTracked()
						if !a.sig.ruleEditorStrictIso.Get() {
							return cat.RuleFallbackOpenDesc()
						}
						return cat.RuleFallbackStrictDesc()
					},
					true,
					func() {
						ui.Switch(a.sig.ruleEditorStrictIso, "").
							Key("toggle-rule-strict-isolation").
							Label("toggle-rule-strict-isolation").
							OnChange(func() {
								a.ruleEditor.strictIsolation = a.sig.ruleEditorStrictIso.Peek()
							})
					},
				)
			})
		})
	})
}

func (a *app) saveRuleEditor() {
	var act routing.RouteAction
	switch a.ruleEditor.actionIndex {
	case 0:
		targets := append([]routing.TargetRef(nil), a.ruleEditor.targets...)
		if q := strings.TrimSpace(a.ruleEditor.targetQuery); q != "" {
			for _, pt := range parseCommaOrLines(q) {
				a.addTargetFromQuery(pt)
			}
			targets = append([]routing.TargetRef(nil), a.ruleEditor.targets...)
		}
		act = routing.NewProxyAction(targets, a.ruleEditor.dispatchPolicy, !a.ruleEditor.strictIsolation)
	case 1:
		if a.ruleEditor.directWarp && a.ruleEditor.ruleID != "preset-lan-direct" {
			act = routing.NewWarpTargetAction()
		} else {
			act = routing.RouteAction{Type: routing.ActionDirect}
		}
	case 2:
		act = routing.RouteAction{Type: routing.ActionBlock}
	}

	if a.ruleEditor.isFinal {
		wasWarp := a.state.RoutingFinal.TargetsNode(config.BuiltinWarpServiceID)
		a.state.RoutingFinal = act
		a.saveState()
		if !wasWarp && act.TargetsNode(config.BuiltinWarpServiceID) {
			a.startBuiltinWarpService()
		}
		returnToDetails := a.ruleEditor.returnToDrawer
		a.ruleEditor.open = false
		a.ruleEditor.errText = ""
		a.ruleEditor.returnToDrawer = false
		a.syncRuleEditorSignals()
		if returnToDetails {
			a.setActiveRuleDrawerID("final")
		}
		a.toast("兜底出站策略已更新")
		return
	}

	name := strings.TrimSpace(a.ruleEditor.name)
	if name == "" {
		a.ruleEditor.errText = a.catalog().RuleNameRequired()
		a.syncRuleEditorSignals()
		return
	}

	domains := parseLines(a.ruleEditor.domainsInput)
	fullDomains := parseLines(a.ruleEditor.fullDomainsInput)
	cidrs := parseLines(a.ruleEditor.cidrsInput)
	keywords := parseCommaOrLines(a.ruleEditor.keywordsInput)

	geosites := append([]string(nil), a.ruleEditor.geosites...)
	if q := strings.TrimSpace(a.ruleEditor.geositeQuery); q != "" {
		for _, pt := range parseCommaOrLines(q) {
			addTag(&geosites, pt)
		}
	}

	geoips := append([]string(nil), a.ruleEditor.geoips...)
	if q := strings.TrimSpace(a.ruleEditor.geoipQuery); q != "" {
		for _, pt := range parseCommaOrLines(q) {
			addTag(&geoips, pt)
		}
	}

	if len(domains) == 0 && len(fullDomains) == 0 && len(cidrs) == 0 && len(keywords) == 0 && len(geosites) == 0 && len(geoips) == 0 {
		a.ruleEditor.errText = a.catalog().RuleCriteriaRequired()
		a.syncRuleEditorSignals()
		return
	}

	shouldStartBuiltinWarp := false
	if a.ruleEditor.isNew {
		newRule := routing.Rule{
			ID:            a.ruleEditor.ruleID,
			Name:          name,
			Description:   strings.TrimSpace(a.ruleEditor.desc),
			Enabled:       true,
			DomainSuffix:  domains,
			DomainFull:    fullDomains,
			IPCidr:        cidrs,
			DomainKeyword: keywords,
			GeoSite:       geosites,
			GeoIP:         geoips,
			Action:        act,
		}
		a.state.RoutingRules = append(a.state.RoutingRules, newRule)
		shouldStartBuiltinWarp = act.TargetsNode(config.BuiltinWarpServiceID)
	} else {
		for i := range a.state.RoutingRules {
			if a.state.RoutingRules[i].ID == a.ruleEditor.ruleID {
				prevEnabled := a.state.RoutingRules[i].Enabled
				wasWarp := a.state.RoutingRules[i].Action.TargetsNode(config.BuiltinWarpServiceID)
				a.state.RoutingRules[i].Name = name
				a.state.RoutingRules[i].Description = strings.TrimSpace(a.ruleEditor.desc)
				a.state.RoutingRules[i].DomainSuffix = domains
				a.state.RoutingRules[i].DomainFull = fullDomains
				a.state.RoutingRules[i].IPCidr = cidrs
				a.state.RoutingRules[i].DomainKeyword = keywords
				a.state.RoutingRules[i].GeoSite = geosites
				a.state.RoutingRules[i].GeoIP = geoips
				a.state.RoutingRules[i].Action = act
				shouldStartBuiltinWarp = prevEnabled && !wasWarp && act.TargetsNode(config.BuiltinWarpServiceID)
				break
			}
		}
	}

	a.saveState()
	if shouldStartBuiltinWarp {
		a.startBuiltinWarpService()
	}
	returnToDetails := a.ruleEditor.returnToDrawer && !a.ruleEditor.isNew
	savedID := a.ruleEditor.ruleID
	a.ruleEditor.open = false
	a.ruleEditor.errText = ""
	a.ruleEditor.returnToDrawer = false
	a.syncRuleEditorSignals()
	if returnToDetails && savedID != "" {
		a.setActiveRuleDrawerID(savedID)
	}
	a.toast("分流规则已更新")
}

func (a *app) ruleMatchesSearch(rule routing.Rule, lowerQuery string) bool {
	if lowerQuery == "" {
		return true
	}
	cat := a.catalogTracked()
	if strings.Contains(strings.ToLower(localizedRuleNameWith(cat, rule)), lowerQuery) ||
		strings.Contains(strings.ToLower(localizedRuleDescriptionWith(cat, rule)), lowerQuery) ||
		strings.Contains(strings.ToLower(rule.ID), lowerQuery) {
		return true
	}
	for _, list := range [][]string{
		rule.DomainSuffix,
		rule.DomainFull,
		rule.IPCidr,
		rule.DomainKeyword,
		rule.GeoSite,
		rule.GeoIP,
	} {
		for _, item := range list {
			if strings.Contains(strings.ToLower(item), lowerQuery) {
				return true
			}
		}
	}
	return false
}

func (a *app) finalRuleMatchesSearch(lowerQuery string) bool {
	if lowerQuery == "" {
		return true
	}
	cat := a.catalogTracked()
	return strings.Contains(strings.ToLower(cat.RoutingFinalFallback()), lowerQuery) ||
		strings.Contains(strings.ToLower(cat.RoutingFinalDesc()), lowerQuery) ||
		strings.Contains("final", lowerQuery)
}

func (a *app) preferredNodeNameForRule(act routing.RouteAction, targetHost string, precomputedRunning ...map[string]bool) string {
	if a.tracker == nil || a.mgr == nil || !act.IsProxyAction() {
		return ""
	}
	res := a.resolveActionTargets(act, precomputedRunning...)
	if len(res.CandidateIDs) == 0 {
		return ""
	}
	if targetHost == "" {
		targetHost = "example.com"
	}
	bestID, sc, ok := a.tracker.PeekBest(res.CandidateIDs, targetHost)
	if !ok {
		return ""
	}
	if svc, found := a.serviceOrBuiltinWarp(bestID); found {
		if sc.EWMA > 0 {
			return fmt.Sprintf("%s (%dms)", svc.Name, max(1, sc.EWMA.Milliseconds()))
		}
		return svc.Name
	}
	return ""
}

type ruleRouteSummaryState struct {
	routeText  string
	routeColor s.Color
	warnLabel  string
	dnsText    string
}

func (a *app) computeRuleRouteSummary(rule routing.Rule, isFinal, hasGeo bool, runningIDs map[string]bool) ruleRouteSummaryState {
	cat := a.catalogTracked()
	act := rule.Action
	hasGeoCriteria := len(rule.GeoSite) > 0 || len(rule.GeoIP) > 0
	hasOtherCriteria := len(rule.DomainSuffix) > 0 || len(rule.IPCidr) > 0 || len(rule.DomainKeyword) > 0 || len(rule.DomainFull) > 0

	var out ruleRouteSummaryState
	switch act.Type {
	case routing.ActionBlock:
		out.routeText = "➔ " + cat.RoutingBlock()
		out.routeColor = pal.redText
	case routing.ActionDirect:
		out.routeText = "➔ " + cat.RoutingDirect()
		out.routeColor = pal.textMuted
		out.dnsText = cat.DnsDomesticBadge()
	default:
		targets := act.NormalizedTargets()
		res := a.resolveActionTargets(act, runningIDs)
		targetHost := ""
		if len(rule.DomainSuffix) > 0 {
			targetHost = rule.DomainSuffix[0]
		}
		pref := a.preferredNodeNameForRule(act, targetHost, runningIDs)

		if len(targets) == 0 {
			activeCount := res.OnlineCount
			if activeCount == 0 && !a.isBuiltinWarpNeeded() {
				activeCount = a.activeRunningCount()
			}
			out.routeText = fmt.Sprintf("➔ %s (%s)", cat.RoutingProxyPool(), cat.RoutingOnlineCount(fmt.Sprint(activeCount)))
			if pref != "" {
				out.routeText += " · " + pref
			}
			if activeCount > 0 {
				out.routeColor = pal.text
			} else {
				out.routeColor = pal.amberText
			}
		} else {
			allTags := true
			var tagLabels []string
			for _, t := range targets {
				if t.Kind != routing.TargetTag {
					allTags = false
					break
				}
				tagLabels = append(tagLabels, "#"+t.Value)
			}
			isOrder := act.EffectiveDispatchPolicy() == routing.DispatchOrder && len(targets) > 1
			if !isFinal && isSingleWarpTarget(act) && isRuleDomesticDNS(rule) {
				out.routeText = "➔ " + cat.RoutingWarp()
				if res.OnlineCount > 0 {
					out.routeColor = pal.greenText
				} else {
					out.routeColor = pal.amberText
				}
			} else if allTags && !isOrder {
				tagDisplay := strings.Join(tagLabels, ", ")
				out.routeText = fmt.Sprintf("➔ %s (%s)", tagDisplay, cat.RoutingOnlineCount(fmt.Sprint(res.OnlineCount)))
				if act.FallbackToPool {
					out.routeText += " · " + cat.RuleTargetFallbackBadge()
				}
				if pref != "" {
					out.routeText += " · " + pref
				}
				if res.OnlineCount > 0 {
					out.routeColor = pal.text
				} else {
					out.routeColor = pal.amberText
				}
			} else {
				var parts []string
				for _, t := range targets {
					if t.Kind == routing.TargetNode {
						if svc, ok := a.serviceOrBuiltinWarp(t.Value); ok {
							part := svc.Name
							if svc.EnableWARP {
								part += " +WARP"
							}
							parts = append(parts, part)
						} else {
							parts = append(parts, t.Value+" ("+cat.RuleTargetMissingNode()+")")
						}
					} else {
						parts = append(parts, "#"+t.Value)
					}
				}
				sep := ", "
				if isOrder {
					sep = " → "
				}
				out.routeText = fmt.Sprintf("➔ %s (%s)", strings.Join(parts, sep), cat.RoutingOnlineCount(fmt.Sprint(res.OnlineCount)))
				if act.FallbackToPool {
					out.routeText += " · " + cat.RuleTargetFallbackBadge()
				}
				if pref != "" {
					out.routeText += " · " + pref
				}
				if len(res.MissingNodeIDs) > 0 || res.OnlineCount == 0 {
					out.routeColor = pal.amberText
				} else {
					out.routeColor = pal.text
				}
			}
		}

		if !isFinal && isRuleDomesticDNS(rule) {
			out.dnsText = cat.DnsDomesticBadge()
		} else {
			out.dnsText = cat.DnsRemoteBadge()
		}
	}

	if !isFinal && rule.Enabled && hasGeoCriteria && !hasGeo {
		if !hasOtherCriteria {
			out.warnLabel = cat.RulePendingGeoData()
		} else {
			out.warnLabel = cat.RulePartialGeoPending()
		}
	}
	return out
}

func (a *app) renderRuleRouteSummaryReactive(summaryMemo *ui.Memo[ruleRouteSummaryState]) {
	ui.Row().Style(
		s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(8),
		s.Padding(8, 0, 0, 15),
		s.BorderWidth(1, 0, 0, 0), s.BorderColor(pal.borderSubtle),
	).Children(func() {
		ui.Text(func() string { return summaryMemo.Get().routeText }).Style(
			s.FontSize(11), s.FontWeight(s.Medium), s.FontFeatures("tnum"),
			s.TextColor(func() s.Color { return summaryMemo.Get().routeColor }),
			s.SingleLine(true), s.Ellipsis("…"), s.Shrink(1), s.MinWidth(0),
		)

		ui.Row().Style(s.Align(s.Center), s.Gap(6), s.NoShrink(true)).Children(func() {
			ui.Show(func() bool { return summaryMemo.Get().warnLabel != "" }, func() {
				ui.Text(func() string { return summaryMemo.Get().warnLabel }).
					Style(s.FontSize(10), s.FontWeight(s.Semibold), s.TextColor(pal.amberText), s.NoWrap(true))
			})
			ui.Show(func() bool { return summaryMemo.Get().dnsText != "" }, func() {
				ui.Text(func() string { return summaryMemo.Get().dnsText }).
					Style(s.FontSize(11), s.TextColor(pal.textDim), s.NoWrap(true))
			})
		})
	})
}

func (a *app) renderRuleCard(ruleStore *ui.Store[routing.Rule]) {
	ruleID := ruleStore.Peek().ID
	type ruleCardState struct {
		rule             routing.Rule
		hasGeo           bool
		hasGeoCriteria   bool
		hasOtherCriteria bool
		runningIDs       map[string]bool
	}
	cardMemo := ui.NewMemoFunc(func() ruleCardState {
		r := ruleStore.Get()
		hasGeo := a.sig.geoDataReady.Get()
		runningIDs := a.sig.runningIDs.Get()
		_ = a.sig.runningCount.Get()
		_ = a.sig.serviceStatusRev.Get()
		_ = a.sig.telemetryRev.Get()
		_ = a.sig.services.Get()
		return ruleCardState{
			rule:             r,
			hasGeo:           hasGeo,
			hasGeoCriteria:   len(r.GeoSite) > 0 || len(r.GeoIP) > 0,
			hasOtherCriteria: len(r.DomainSuffix) > 0 || len(r.IPCidr) > 0 || len(r.DomainKeyword) > 0 || len(r.DomainFull) > 0,
			runningIDs:       runningIDs,
		}
	}, nil)

	summaryMemo := ui.NewMemoFunc(func() ruleRouteSummaryState {
		st := cardMemo.Get()
		return a.computeRuleRouteSummary(st.rule, false, st.hasGeo, st.runningIDs)
	}, nil)

	enabledSig := ui.NewSignal(ruleStore.Peek().Enabled)
	ui.Watch(func() bool { return ruleStore.Get().Enabled }, func(v, _ bool) {
		if enabledSig.Peek() != v {
			enabledSig.Set(v)
		}
	})

	isPreset := strings.HasPrefix(ruleID, "preset-")

	ui.Column().Key(fmt.Sprintf("rule-card-%s", ruleID)).Style(
		s.Grow(1), s.Padding(14), s.Radius(10), s.Gap(6),
		s.Background(pal.card), s.BorderWidth(1),
		s.BorderColor(func() s.Color {
			st := cardMemo.Get()
			if st.rule.Enabled && st.hasGeoCriteria && !st.hasGeo && !st.hasOtherCriteria {
				return pal.amber.Alpha(0.35)
			}
			return pal.borderSubtle
		}),
		s.Hover(s.Background(pal.cardHover), s.BorderColor(pal.border)),
	).OnClick(func() {
		a.setActiveRuleDrawerID(ruleID)
	}).Children(func() {
		// Line 1: Status dot + Rule Name on left, Quiet icon actions + Switch on right
		ui.Row().Style(s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(8)).Children(func() {
			ui.Row().Style(s.Align(s.Center), s.Gap(8), s.Grow(1), s.Shrink(1), s.MinWidth(0)).Children(func() {
				ui.Show(func() bool { return !cardMemo.Get().rule.Enabled }, func() {
					hollowStatusDot(pal.textDim.Alpha(0.5))
				})
				ui.Show(func() bool { return cardMemo.Get().rule.Enabled }, func() {
					statusDot(func() s.Color {
						st := cardMemo.Get()
						if st.hasGeoCriteria && !st.hasGeo && !st.hasOtherCriteria {
							return pal.amber
						}
						return pal.green
					})
				})

				ui.Box().Key("btn-name-rule-"+ruleID).Style(s.MinWidth(0), s.Shrink(1)).
					OnClick(func() { a.setActiveRuleDrawerID(ruleID) }).
					Children(func() {
						ui.Text(func() string {
							return localizedRuleNameWith(a.catalogTracked(), cardMemo.Get().rule)
						}).Style(
							s.FontSize(13), s.FontWeight(s.Semibold),
							s.TextColor(func() s.Color {
								if !cardMemo.Get().rule.Enabled {
									return pal.textMuted
								}
								return pal.text
							}),
							s.SingleLine(true), s.Ellipsis("…"),
						)
					})
			})

			ui.Row().Style(s.Align(s.Center), s.Gap(2), s.NoShrink(true)).Children(func() {
				quietRowIconButton(iconList, func() string { return a.catalogTracked().RuleDrawerTitle() }, false, false).
					Key("btn-detail-rule-" + ruleID).
					Tooltip(func() string { return a.catalogTracked().RuleDrawerTitle() }).
					OnClick(func() { a.setActiveRuleDrawerID(ruleID) })

				quietRowIconButton(iconEdit, func() string { return a.catalogTracked().ActionEdit() }, false, false).
					Key("btn-edit-rule-" + ruleID).
					Tooltip(func() string { return a.catalogTracked().ActionEdit() }).
					OnClick(func() { a.openEditRuleDialog(cardMemo.Peek().rule) })

				if !isPreset {
					dangerActionChip(iconTrash, "", false).
						Key("btn-delete-rule-" + ruleID).
						Label(func() string { return a.catalogTracked().ActionDelete() }).
						Tooltip(func() string { return a.catalogTracked().ActionDelete() }).
						OnClick(func() { a.deleteRule(ruleID) })
				}

				ui.Box().Style(s.Size(1, 14), s.Background(pal.borderSubtle), s.Margin(0, 4, 0, 4), s.NoShrink(true))

				toggleKey := fmt.Sprintf("toggle-rule-%s", ruleID)
				ui.Switch(enabledSig, "").
					Key(toggleKey).
					Label(toggleKey).
					OnChange(func() {
						enabled := enabledSig.Peek()
						st := cardMemo.Peek()
						if isCategoryAdsBlockRule(st.rule) {
							a.setBlockerBlockAds(enabled)
							if enabled {
								a.toast("已启用内置广告拦截")
							} else {
								a.toast("已关闭内置广告拦截")
							}
						} else {
							for idx := range a.state.RoutingRules {
								if a.state.RoutingRules[idx].ID == ruleID {
									a.state.RoutingRules[idx].Enabled = enabled
									a.saveState()
									if enabled && a.state.RoutingRules[idx].Action.TargetsNode(config.BuiltinWarpServiceID) {
										a.startBuiltinWarpService()
									}
									break
								}
							}
						}
					})
			})
		})

		// Line 2: Description (always render one line so cards stay uniform in height)
		ui.Box().Style(s.Padding(0, 0, 0, 15)).Children(func() {
			ui.Text(func() string {
				desc := strings.TrimSpace(localizedRuleDescriptionWith(a.catalogTracked(), cardMemo.Get().rule))
				if desc == "" {
					return a.catalogTracked().RuleCardDefaultDesc()
				}
				return desc
			}).Style(
				s.FontSize(11),
				s.TextColor(func() s.Color {
					if strings.TrimSpace(localizedRuleDescriptionWith(a.catalogTracked(), cardMemo.Get().rule)) == "" {
						return pal.textDim
					}
					return pal.textMuted
				}),
				s.SingleLine(true), s.Ellipsis("…"),
			)
		})

		// Line 3: Single-line outbound route summary + right-aligned DNS/Geo status
		a.renderRuleRouteSummaryReactive(summaryMemo)
	})
}

type routingPageFilteredState struct {
	enabledCount int
	totalCount   int
	hasGeo       bool
	geoVersion   string
	lowerQuery   string
	customRules  []routing.Rule
	presetRules  []routing.Rule
	finalMatches bool
}

func (a *app) renderRoutingPage() {
	ui.Watch(a.sig.routingSearch.Get, func(q, _ string) {
		a.routingSearch = q
	})
	ui.Watch(a.sig.showRoutingStrategyHelp.Get, func(v, _ bool) {
		a.showRoutingStrategyHelp = v
	})
	ui.Watch(a.sig.openRoutingMoreMenu.Get, func(v, _ bool) {
		a.openRoutingMoreMenu = v
	})

	pageMemo := ui.NewMemoFunc(func() routingPageFilteredState {
		rules := a.sig.routingRules.Get()
		hasGeo := a.sig.geoDataReady.Get()
		_ = a.sig.coreVersionsRev.Get()
		q := strings.ToLower(strings.TrimSpace(a.sig.routingSearch.Get()))

		enabledCount := 1
		var customRules, presetRules []routing.Rule
		for _, r := range rules {
			if r.Enabled {
				enabledCount++
			}
			if !a.ruleMatchesSearch(r, q) {
				continue
			}
			if strings.HasPrefix(r.ID, "preset-") {
				presetRules = append(presetRules, r)
			} else {
				customRules = append(customRules, r)
			}
		}

		return routingPageFilteredState{
			enabledCount: enabledCount,
			totalCount:   len(rules) + 1,
			hasGeo:       hasGeo,
			geoVersion:   a.localGeodataVersion,
			lowerQuery:   q,
			customRules:  customRules,
			presetRules:  presetRules,
			finalMatches: a.finalRuleMatchesSearch(q),
		}
	}, nil)

	customRulesMemo := ui.NewMemoFunc(func() []routing.Rule { return pageMemo.Get().customRules }, nil)
	presetRulesMemo := ui.NewMemoFunc(func() []routing.Rule { return pageMemo.Get().presetRules }, nil)

	ui.Column().Key("routing-page").Style(s.Grow(1), s.Size(s.Fill, s.Fill), s.MinHeight(0)).Children(func() {
		// Fixed Page Header
		dsPageHeader("routing-header", false, func() {
			// Left: Title + tabular summary + GeoData dot
			ui.Row().Style(s.Align(s.Center), s.Gap(10), s.MinWidth(0), s.Shrink(1)).Children(func() {
				dsPageTitle(func() string { return a.catalogTracked().RoutingTitle() })

				ui.Row().Style(s.Align(s.Center), s.Gap(dsSpaceSM), s.MinWidth(0), s.Shrink(1)).Children(func() {
					ui.Text(func() string {
						st := pageMemo.Get()
						return a.catalogTracked().RoutingEnabledSummary(st.enabledCount, st.totalCount)
					}).Style(s.FontSize(dsFontBody), s.FontFeatures("tnum"), s.TextColor(pal.textMuted), s.NoWrap(true))

					ui.Text("·").Style(s.FontSize(dsFontBody), s.TextColor(pal.textDim), s.NoWrap(true))

					statusDot(func() s.Color {
						if pageMemo.Get().hasGeo {
							return pal.green
						}
						return pal.amber
					})
					ui.Text(func() string {
						st := pageMemo.Get()
						cat := a.catalogTracked()
						if st.hasGeo {
							if st.geoVersion != "" {
								return fmt.Sprintf("%s (%s)", cat.GeodataStatusReady(), st.geoVersion)
							}
							return cat.GeodataStatusReady()
						}
						return cat.GeodataStatusMissing()
					}).Style(
						s.FontSize(dsFontBody), s.FontFeatures("tnum"), s.SingleLine(true), s.Ellipsis("…"),
						s.TextColor(func() s.Color {
							if pageMemo.Get().hasGeo {
								return pal.textMuted
							}
							return pal.amberText
						}),
					)
				})
			})
		}, func() {
			// Right: Search + Strategy Help Popover + More Menu + New Rule CTA
			ui.Row().Style(s.Align(s.Center), s.Gap(dsSpaceSM), s.NoShrink(true)).Children(func() {
				ui.SearchField(a.sig.routingSearch).
					Placeholder(func() string { return a.catalogTracked().RoutingSearchPlaceholder() }).
					Key("input-routing-search").
					Label(func() string { return a.catalogTracked().RoutingSearchPlaceholder() }).
					Style(s.Width(156), s.Height(dsHeightControl), s.Radius(dsRadiusMD), s.FontSize(dsFontBody), s.Background(pal.card))

				helpBtn := quietToolbarButton(iconInfo, func() string { return a.catalogTracked().RoutingStrategyHelpBtn() }, false).
					Key("btn-routing-strategy-help").
					Tooltip(func() string { return a.catalogTracked().RoutingStrategyHelpTooltip() }).
					OnClick(func() {
						a.sig.openRoutingMoreMenu.Set(false)
						a.sig.showRoutingStrategyHelp.Set(!a.sig.showRoutingStrategyHelp.Peek())
					})
				dsHelpPopover(helpBtn, a.sig.showRoutingStrategyHelp, 380, ui.Placement{Side: ui.SideBottom, Align: s.End, Offset: 6}, func() {
					ui.Column().Style(s.Gap(dsSpaceXS)).Children(func() {
						ui.Text(func() string { return a.catalogTracked().RoutingMatchOrderTitle() }).Style(s.FontSize(dsFontBody), s.FontWeight(s.Semibold), s.TextColor(pal.text))
						ui.Text(func() string { return a.catalogTracked().RoutingMatchOrderDesc() }).Style(s.FontSize(dsFontCaption), s.TextColor(pal.textMuted), s.LineHeight(1.4))
					})
					ui.Box().Style(s.Width(s.Fill), s.Height(1), s.Background(pal.borderSubtle))
					ui.Column().Style(s.Gap(dsSpaceXS)).Children(func() {
						ui.Text(func() string { return a.catalogTracked().RoutingDnsAlignmentTitle() }).Style(s.FontSize(dsFontBody), s.FontWeight(s.Semibold), s.TextColor(pal.text))
						ui.Text(func() string { return a.catalogTracked().RoutingDnsAlignmentDesc() }).Style(s.FontSize(dsFontCaption), s.TextColor(pal.textMuted), s.LineHeight(1.4))
						ui.Text(func() string { return a.catalogTracked().RoutingDnsDescDirect() }).Style(s.FontSize(dsFontCaption), s.TextColor(pal.textDim), s.LineHeight(1.4))
						ui.Text(func() string { return a.catalogTracked().RoutingDnsDescProxyPort() }).Style(s.FontSize(dsFontCaption), s.TextColor(pal.textDim), s.LineHeight(1.4))
						ui.Text(func() string { return a.catalogTracked().RoutingDnsDescTun() }).Style(s.FontSize(dsFontCaption), s.TextColor(pal.textDim), s.LineHeight(1.4))
					})
					ui.Box().Style(s.Width(s.Fill), s.Height(1), s.Background(pal.borderSubtle))
					ui.Column().Style(s.Gap(dsSpaceXS)).Children(func() {
						ui.Text(func() string { return a.catalogTracked().RoutingSmartPoolTitle() }).Style(s.FontSize(dsFontBody), s.FontWeight(s.Semibold), s.TextColor(pal.text))
						ui.Text(func() string { return a.catalogTracked().RoutingSmartPoolDesc() }).Style(s.FontSize(dsFontCaption), s.TextColor(pal.textMuted), s.LineHeight(1.4))
						ui.Text(func() string { return a.catalogTracked().RoutingSmartPoolDetailEWMA() }).Style(s.FontSize(dsFontCaption), s.TextColor(pal.textDim), s.LineHeight(1.4))
						ui.Text(func() string { return a.catalogTracked().RoutingSmartPoolDetailCircuit() }).Style(s.FontSize(dsFontCaption), s.TextColor(pal.textDim), s.LineHeight(1.4))
						ui.Text(func() string { return a.catalogTracked().RoutingSmartPoolDetailAffinity() }).Style(s.FontSize(dsFontCaption), s.TextColor(pal.textDim), s.LineHeight(1.4))
					})
				})

				moreBtn := quietToolbarIconButtonReactive(iconMore, func() string { return a.catalogTracked().RoutingMoreActions() }, a.sig.openRoutingMoreMenu.Get).
					Key("btn-routing-more").
					Tooltip(func() string { return a.catalogTracked().RoutingMoreActions() }).
					OnClick(func() {
						a.sig.showRoutingStrategyHelp.Set(false)
						a.sig.openRoutingMoreMenu.Set(!a.sig.openRoutingMoreMenu.Peek())
					})
				ui.PopoverBase(moreBtn, a.sig.openRoutingMoreMenu, func(panel ui.Element) {
					styleMenuPopoverPanel(panel, 176)
					panel.Children(func() {
						updatingFn := func() bool {
							_ = a.sig.coreVersionsRev.Get()
							return a.updatingGeoData
						}
						popoverMenuItem(func() string {
							cat := a.catalogTracked()
							if updatingFn() {
								return cat.Updating()
							}
							return cat.UpdateGeoData()
						}, pal.text, false, false).
							Key("btn-update-geodata").
							Disabled(updatingFn).
							DimDisabled(false).
							OnClick(func() {
								if a.updatingGeoData {
									return
								}
								a.sig.openRoutingMoreMenu.Set(false)
								a.triggerUpdateGeoData()
							})

						popoverMenuItem(func() string { return a.catalogTracked().ResetPresets() }, pal.text, false, false).
							Key("btn-reset-presets").
							OnClick(func() {
								a.sig.openRoutingMoreMenu.Set(false)
								a.resetRoutingPresets()
							})
					})
				}, ui.Placement{Side: ui.SideBottom, Align: s.End, Offset: 4})

				primaryPillButton(iconPlus, func() string { return a.catalogTracked().NewRule() }, pal.accent, false).
					Key("btn-new-rule").
					OnClick(func() {
						a.sig.openRoutingMoreMenu.Set(false)
						a.sig.showRoutingStrategyHelp.Set(false)
						a.openCreateRuleDialog()
					})
			})
		})

		ui.ScrollView().Key("routing-page-scroll").Style(
			s.Grow(1), s.Size(s.Fill, s.Fill), s.MinHeight(0),
			s.Padding(16, 18, 24, 18), s.Gap(14),
		).Children(func() {
			// Missing GeoData Callout Banner
			ui.Show(func() bool { return !pageMemo.Get().hasGeo }, func() {
				ui.Row().Key("banner-geodata-missing").Style(
					s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(10),
					s.Padding(10, 14, 10, 14), s.Radius(8),
					s.Background(pal.amberBg), s.BorderWidth(1), s.BorderColor(pal.amber.Alpha(0.3)),
				).Children(func() {
					ui.Row().Style(s.Align(s.Center), s.Gap(8), s.Grow(1), s.MinWidth(0)).Children(func() {
						ui.Icon(iconAlert).Style(s.Width(14), s.Height(14), s.TextColor(pal.amberText), s.NoShrink(true))
						ui.Text(func() string { return a.catalogTracked().RoutingGeodataBanner() }).
							Style(s.FontSize(12), s.FontWeight(s.Medium), s.TextColor(pal.amberText), s.SingleLine(true), s.Ellipsis("…"))
					})
					amberOutlineButton(
						iconDownload,
						func() string {
							_ = a.sig.coreVersionsRev.Get()
							cat := a.catalogTracked()
							if a.updatingGeoData {
								return cat.Updating()
							}
							return cat.UpdateGeoData()
						},
						func() bool {
							_ = a.sig.coreVersionsRev.Get()
							return a.updatingGeoData
						},
					).Key("btn-banner-download-geodata").Style(s.NoShrink(true)).OnClick(func() {
						a.triggerUpdateGeoData()
					})
				})
			})

			isSearchEmpty := func() bool {
				st := pageMemo.Get()
				return st.lowerQuery != "" && len(st.customRules) == 0 && len(st.presetRules) == 0 && !st.finalMatches
			}

			ui.Show(isSearchEmpty, func() {
				ui.Column().Key("routing-search-empty").Style(
					s.Align(s.Center), s.Justify(s.Center),
					s.Padding(28, 20, 28, 20), s.Radius(10), s.Gap(10),
					s.Background(pal.card), s.BorderWidth(1), s.BorderColor(pal.borderSubtle),
				).Children(func() {
					ui.Text(func() string { return a.catalogTracked().RoutingEmptySearch() }).
						Style(s.FontSize(13), s.TextColor(pal.textMuted))
					compactStripButton(
						func() string { return a.catalogTracked().ResetFilters() },
						func() string { return a.catalogTracked().ResetFilters() },
						pal.accentText,
					).Key("btn-routing-reset-search").OnClick(func() {
						a.routingSearch = ""
						a.sig.routingSearch.Set("")
					})
				})
			})

			ui.Show(func() bool { return !isSearchEmpty() }, func() {
				// Section 1: Custom Rules (Top Priority)
				ui.Row().Style(s.Align(s.Center), s.Gap(8)).Children(func() {
					ui.Text(func() string { return a.catalogTracked().RoutingCustomSection() }).
						Style(s.FontSize(13), s.FontWeight(s.Bold), s.TextColor(pal.text))
					ui.Text(func() string { return fmt.Sprintf("%d", len(pageMemo.Get().customRules)) }).
						Style(s.FontSize(11), s.FontFeatures("tnum"), s.TextColor(pal.textDim))
					ui.Text("·").Style(s.FontSize(11), s.TextColor(pal.textDim))
					ui.Text(func() string { return a.catalogTracked().RoutingCustomPriorityHint() }).
						Style(s.FontSize(11), s.TextColor(pal.textDim))
				})

				ui.Show(func() bool { return len(pageMemo.Get().customRules) > 0 }, func() {
					ui.Box().Key("custom-rules-grid").Style(s.Columns(s.Repeat(2, s.Fr(1))), s.Gap(12)).Children(func() {
						ui.ForStore(customRulesMemo, func(r routing.Rule) string { return r.ID }, func(ruleStore *ui.Store[routing.Rule]) {
							a.renderRuleCard(ruleStore)
						})
					})
				})

				ui.Show(func() bool {
					st := pageMemo.Get()
					return len(st.customRules) == 0 && st.lowerQuery == ""
				}, func() {
					ui.Column().Key("custom-rules-empty").Style(
						s.Padding(14), s.Radius(10),
						s.Background(pal.card), s.BorderWidth(1), s.BorderColor(pal.borderSubtle),
					).Children(func() {
						ui.Text(func() string { return a.catalogTracked().RoutingCustomEmpty() }).
							Style(s.FontSize(12), s.TextColor(pal.textMuted))
					})
				})

				// Section 2: Preset Rule Groups (Presets + Final Fallback)
				hasPresetsSection := func() bool {
					st := pageMemo.Get()
					return len(st.presetRules) > 0 || st.finalMatches
				}
				ui.Show(hasPresetsSection, func() {
					ui.Row().Style(s.Align(s.Center), s.Gap(8)).Children(func() {
						ui.Text(func() string { return a.catalogTracked().RoutingPresetsSection() }).
							Style(s.FontSize(13), s.FontWeight(s.Bold), s.TextColor(pal.text))
						ui.Text(func() string {
							st := pageMemo.Get()
							n := len(st.presetRules)
							if st.finalMatches {
								n++
							}
							return fmt.Sprintf("%d", n)
						}).Style(s.FontSize(11), s.FontFeatures("tnum"), s.TextColor(pal.textDim))
						ui.Text("·").Style(s.FontSize(11), s.TextColor(pal.textDim))
						ui.Text(func() string { return a.catalogTracked().RoutingPresetsFallbackHint() }).
							Style(s.FontSize(11), s.TextColor(pal.textDim))
					})

					ui.Box().Key("preset-rules-grid").Style(s.Columns(s.Repeat(2, s.Fr(1))), s.Gap(12)).Children(func() {
						ui.ForStore(presetRulesMemo, func(r routing.Rule) string { return r.ID }, func(ruleStore *ui.Store[routing.Rule]) {
							a.renderRuleCard(ruleStore)
						})
						ui.Show(func() bool { return pageMemo.Get().finalMatches }, func() {
							a.renderFinalFallbackCard()
						})
					})
				})
			})
		})
	})
}

func (a *app) renderFinalFallbackCard() {
	summaryMemo := ui.NewMemoFunc(func() ruleRouteSummaryState {
		finalAct := a.sig.routingFinal.Get()
		hasGeo := a.sig.geoDataReady.Get()
		runningIDs := a.sig.runningIDs.Get()
		_ = a.sig.runningCount.Get()
		_ = a.sig.serviceStatusRev.Get()
		_ = a.sig.telemetryRev.Get()
		_ = a.sig.services.Get()
		return a.computeRuleRouteSummary(routing.Rule{ID: "final", Action: finalAct}, true, hasGeo, runningIDs)
	}, nil)

	ui.Column().Key("rule-card-final-fallback").Style(
		s.Grow(1), s.Padding(14), s.Radius(10), s.Gap(6),
		s.Background(pal.card), s.BorderWidth(1), s.BorderColor(pal.borderSubtle),
		s.Hover(s.Background(pal.cardHover), s.BorderColor(pal.border)),
	).OnClick(func() {
		a.setActiveRuleDrawerID("final")
	}).Children(func() {
		// Line 1: Status dot + Name + FINAL chip on left, Actions + Always Active text on right
		ui.Row().Style(s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(8)).Children(func() {
			ui.Row().Style(s.Align(s.Center), s.Gap(8), s.Grow(1), s.Shrink(1), s.MinWidth(0)).Children(func() {
				statusDot(pal.green)
				ui.Text(func() string { return a.catalogTracked().RoutingFinalFallback() }).
					Style(s.FontSize(13), s.FontWeight(s.Semibold), s.TextColor(pal.text), s.SingleLine(true), s.Ellipsis("…"))
				drawerInlineNeutralChip("FINAL")
			})

			ui.Row().Style(s.Align(s.Center), s.Gap(2), s.NoShrink(true)).Children(func() {
				quietRowIconButton(iconList, func() string { return a.catalogTracked().RuleDrawerTitle() }, false, false).
					Key("btn-detail-final-rule").
					Tooltip(func() string { return a.catalogTracked().RuleDrawerTitle() }).
					OnClick(func() { a.setActiveRuleDrawerID("final") })

				quietRowIconButton(iconEdit, func() string { return a.catalogTracked().ActionEdit() }, false, false).
					Key("btn-edit-final-rule").
					Tooltip(func() string { return a.catalogTracked().ActionEdit() }).
					OnClick(func() { a.openEditFinalRuleDialog() })

				ui.Box().Style(s.Size(1, 14), s.Background(pal.borderSubtle), s.Margin(0, 4, 0, 4), s.NoShrink(true))
				ui.Text(func() string { return a.catalogTracked().RoutingFinalAlwaysActive() }).
					Style(s.FontSize(10), s.FontWeight(s.Medium), s.TextColor(pal.textDim), s.NoWrap(true))
			})
		})

		// Line 2: Description
		ui.Box().Style(s.Padding(0, 0, 0, 15)).Children(func() {
			ui.Text(func() string { return a.catalogTracked().RoutingFinalDesc() }).
				Style(s.FontSize(11), s.TextColor(pal.textMuted), s.SingleLine(true), s.Ellipsis("…"))
		})

		// Line 3: Single-line Outbound Route Summary
		a.renderRuleRouteSummaryReactive(summaryMemo)
	})
}

func (a *app) renderRuleEditorDrawer() {
	ui.Show(a.sig.ruleEditorOpen.Get, func() {
		ui.Overlay(func() {
			if a.ruleEditor.scroll == nil {
				a.ruleEditor.scroll = ui.NewScrollState()
			}

			metaMemo := ui.NewMemo(func() struct {
				isNew          bool
				isFinal        bool
				returnToDrawer bool
				ruleID         string
			} {
				_ = a.sig.ruleEditorRev.Get()
				return struct {
					isNew          bool
					isFinal        bool
					returnToDrawer bool
					ruleID         string
				}{
					isNew:          a.ruleEditor.isNew,
					isFinal:        a.ruleEditor.isFinal,
					returnToDrawer: a.ruleEditor.returnToDrawer,
					ruleID:         a.ruleEditor.ruleID,
				}
			})

			dsDrawerShell(dsDrawerSpec{
				BackdropKey: "rule-editor-backdrop",
				PanelKey:    "rule-editor-panel",
				Modal:       true,
				OnDismiss:   func() { a.dismissRuleEditorDrawer(false) },
			}, func() {
				dsDrawerHeader(func() {
					ui.Row().Style(s.Align(s.Center), s.Gap(dsSpaceSM), s.MinWidth(0), s.Shrink(1)).Children(func() {
						ui.Show(func() bool {
							m := metaMemo.Get()
							return m.returnToDrawer && !m.isNew
						}, func() {
							quietRowIconButton(iconArrowLeft, func() string { return a.catalogTracked().EditorBackToDetails() }, false, false).
								Key("rule-editor-back-header").
								Tooltip(func() string { return a.catalogTracked().EditorBackToDetails() }).
								OnClick(func() { a.dismissRuleEditorDrawer(true) })
						})
						ui.Text(func() string {
							m := metaMemo.Get()
							cat := a.catalogTracked()
							if m.isFinal {
								return cat.EditFinalRule()
							}
							if m.isNew {
								return cat.NewRule()
							}
							return cat.EditRule()
						}).Style(
							s.FontSize(dsFontDrawerTitle), s.FontWeight(s.Bold), s.TextColor(pal.text),
							s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0), s.Shrink(1),
						)
					})
				}, func() {
					ui.Row().Style(s.Align(s.Center), s.Gap(dsSpaceSM), s.NoShrink(true)).Children(func() {
						ui.Show(func() bool { return !metaMemo.Get().isFinal }, func() {
							segmentedOptions(a.sig.ruleEditorTab, []segmentedOption{
								{LabelFn: func() string { return a.catalogTracked().RuleTabGeoData() }},
								{LabelFn: func() string { return a.catalogTracked().RuleTabCriteria() }},
							}, func() {
								a.ruleEditor.tab = a.sig.ruleEditorTab.Peek()
							}).Key("rule-criteria-tabs")
						})
						quietRowIconButton(iconClose, func() string { return a.catalogTracked().RuleDrawerClose() }, false, false).
							Key("btn-close-rule-editor").
							Label("btn-close-rule-editor").
							Tooltip(func() string { return a.catalogTracked().RuleDrawerClose() }).
							OnClick(func() { a.dismissRuleEditorDrawer(false) })
					})
				})

				dsDrawerErrorBanner(
					"rule-editor-error-row", "btn-copy-rule-error",
					a.sig.ruleEditorErr.Get,
					func() string { return a.catalogTracked().BtnCopy() },
					func() string { return a.catalogTracked().ActionCopyError() },
					func() { a.writeClipboard(a.sig.ruleEditorErr.Peek(), a.catalog().ToastErrorCopied()) },
				)

				dsDrawerBody("rule-editor-scroll", a.ruleEditor.scroll, func() {
					// Card 1: Rule Identity
					dsCard(func() {
						ui.Show(func() bool { return !metaMemo.Get().isFinal }, func() {
							ui.Box().Key("rule-editor-identity-grid").Style(s.Columns(s.Repeat(2, s.Fr(1))), s.Gap(10)).Children(func() {
								labeledInput("rule-set-name", func() string { return a.catalogTracked().RuleNameLabel() }, a.sig.ruleEditorName, "规则名称").
									OnChange(func() { a.ruleEditor.name = a.sig.ruleEditorName.Peek() })
								labeledInput("rule-set-desc", func() string { return a.catalogTracked().RuleDescLabel() }, a.sig.ruleEditorDesc, "可选说明").
									OnChange(func() { a.ruleEditor.desc = a.sig.ruleEditorDesc.Peek() })
							})
						})
						ui.Show(func() bool { return metaMemo.Get().isFinal }, func() {
							ui.Text(func() string { return a.catalogTracked().RoutingFinalDesc() }).
								Style(s.FontSize(dsFontBody), s.TextColor(pal.textMuted), s.LineHeight(dsLineHeightBody))
						})
					})

					// Card 2: Outbound Action & Scheduling
					dsCard(func() {
						ui.Column().Style(s.Gap(dsSpaceSM)).Children(func() {
							dsSectionLabel(func() string { return a.catalogTracked().RuleActionLabel() })
							actionOpts := []segmentedOption{
								{LabelFn: func() string { return a.catalogTracked().RoutingProxy() }, ActiveColor: pal.accentText},
								{LabelFn: func() string { return a.catalogTracked().RoutingDirect() }, ActiveColor: pal.text},
								{LabelFn: func() string { return a.catalogTracked().RoutingBlock() }, ActiveColor: pal.redText},
							}
							fullWidthSegmentedOptions(a.sig.ruleEditorActionIdx, actionOpts, func() {
								a.ruleEditor.actionIndex = a.sig.ruleEditorActionIdx.Peek()
							}).Key("rule-set-action")

							ui.Show(func() bool { return a.sig.ruleEditorActionIdx.Get() == 0 }, func() {
								dsHintText(func() string { return a.catalogTracked().RuleActionProxyHint() }, pal.textDim)
							})
							ui.Show(func() bool {
								return a.sig.ruleEditorActionIdx.Get() == 1 && metaMemo.Get().ruleID == "preset-lan-direct"
							}, func() {
								dsHintText(func() string { return a.catalogTracked().RuleActionDirectHint() }, pal.textDim)
							})
							ui.Show(func() bool { return a.sig.ruleEditorActionIdx.Get() == 2 }, func() {
								dsHintText(func() string { return a.catalogTracked().RuleDrawerDescBlock() }, pal.redText)
							})
						})

						ui.Show(func() bool { return a.sig.ruleEditorActionIdx.Get() == 0 }, func() {
							a.renderProxyTargetPicker()
						})
						ui.Show(func() bool {
							return a.sig.ruleEditorActionIdx.Get() == 1 && metaMemo.Get().ruleID != "preset-lan-direct"
						}, func() {
							dsInsetBox("rule-direct-warp-box", func() {
								ui.Column().Style(s.Gap(dsSpaceXS)).Children(func() {
									ui.Row().Style(s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(dsSpaceMD)).Children(func() {
										ui.Row().Style(s.Align(s.Center), s.Gap(dsSpaceSM), s.Grow(1)).Children(func() {
											dsSectionLabel(func() string { return a.catalogTracked().RuleDirectWarpTitle() })
											ui.Show(a.sig.ruleEditorDirectWarp.Get, func() {
												tagPill(func() string { return a.catalogTracked().RoutingWarp() }, pal.greenText, pal.greenBg)
											})
										})
										ui.Switch(a.sig.ruleEditorDirectWarp, "").
											Key("toggle-rule-direct-warp").
											Label("toggle-rule-direct-warp").
											OnChange(func() {
												a.ruleEditor.directWarp = a.sig.ruleEditorDirectWarp.Peek()
											})
									})
									dsHintText(func() string { return a.catalogTracked().RuleDirectWarpDesc() }, pal.textMuted)
								})
								ui.Box().Style(s.Width(s.Fill), s.Height(1), s.Background(pal.borderSubtle))
								dsHintText(
									func() string {
										cat := a.catalogTracked()
										if a.sig.ruleEditorDirectWarp.Get() {
											return cat.RuleActionWarpHint()
										}
										return cat.RuleActionDirectHint()
									},
									func() s.Color {
										if a.sig.ruleEditorDirectWarp.Get() {
											return pal.greenText
										}
										return pal.textDim
									},
								)
							})
						})
					})

					// Card 3: Matching Criteria
					ui.Show(func() bool { return !metaMemo.Get().isFinal }, func() {
						dsCard(func() {
							ui.Show(func() bool { return a.sig.ruleEditorTab.Get() == 0 }, func() {
								a.renderChipsTagInput(
									"rule-set-geosite",
									func() string { return a.catalogTracked().RuleGeoSiteLabel() },
									&a.ruleEditor.geosites,
									a.sig.ruleEditorGeoSiteQuery,
									&a.ruleEditor.geositeQuery,
									func() string { return a.catalogTracked().RuleGeoSiteHint() },
									a.availableGeoSiteTags,
									true,
								)
								a.renderChipsTagInput(
									"rule-set-geoip",
									func() string { return a.catalogTracked().RuleGeoIPLabel() },
									&a.ruleEditor.geoips,
									a.sig.ruleEditorGeoIPQuery,
									&a.ruleEditor.geoipQuery,
									func() string { return a.catalogTracked().RuleGeoIPHint() },
									a.availableGeoIPTags,
									true,
								)
							})
							ui.Show(func() bool { return a.sig.ruleEditorTab.Get() != 0 }, func() {
								labeledTextArea(
									"rule-set-domains",
									func() string { return a.catalogTracked().RuleDomainsLabel() },
									a.sig.ruleEditorDomains,
									func() string { return a.catalogTracked().RuleDomainsHint() },
									2, 4,
								).OnChange(func() { a.ruleEditor.domainsInput = a.sig.ruleEditorDomains.Peek() })

								labeledTextArea(
									"rule-set-full-domains",
									func() string { return a.catalogTracked().RuleFullDomainsLabel() },
									a.sig.ruleEditorFullDomains,
									func() string { return a.catalogTracked().RuleFullDomainsHint() },
									2, 3,
								).OnChange(func() { a.ruleEditor.fullDomainsInput = a.sig.ruleEditorFullDomains.Peek() })

								labeledTextArea(
									"rule-set-cidrs",
									func() string { return a.catalogTracked().RuleCIDRsLabel() },
									a.sig.ruleEditorCIDRs,
									func() string { return a.catalogTracked().RuleCIDRsHint() },
									2, 3,
								).OnChange(func() { a.ruleEditor.cidrsInput = a.sig.ruleEditorCIDRs.Peek() })

								labeledInput(
									"rule-set-keywords",
									func() string { return a.catalogTracked().RuleKeywordsLabel() },
									a.sig.ruleEditorKeywords,
									func() string { return a.catalogTracked().RuleKeywordsHint() },
								).OnChange(func() { a.ruleEditor.keywordsInput = a.sig.ruleEditorKeywords.Peek() })
							})
						})
					})
				})

				dsDrawerFooter(func() {
					ui.Show(func() bool {
						m := metaMemo.Get()
						return m.returnToDrawer && !m.isNew
					}, func() {
						subtleActionChip(iconArrowLeft, func() string { return a.catalogTracked().EditorBackToDetails() }, false).
							Key("rule-editor-back-to-details").
							OnClick(func() { a.dismissRuleEditorDrawer(true) })
					})
				}, func() {
					ui.Row().Style(s.Align(s.Center), s.Gap(dsSpaceMD), s.NoShrink(true)).Children(func() {
						ui.Button(func() string { return a.catalogTracked().Cancel() }).
							Key("btn-cancel-rule-editor").
							OnClick(func() { a.dismissRuleEditorDrawer(false) })
						primaryPillButton(nil, func() string { return a.catalogTracked().Confirm() }, pal.accent, false).
							Key("btn-save-rule-editor").
							OnClick(func() { a.saveRuleEditor() })
					})
				})
			})
		})
	})
}

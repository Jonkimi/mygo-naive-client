//go:build !mygo_v0_legacy

package app

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"naive-client/internal/routing"
	"naive-client/locales"
)

var (
	stylePilotRoot = s.Of(
		s.Width(s.Fill),
		s.Height(s.Fill),
		s.Align(s.Stretch),
		s.Background(pal.surface),
	)
	stylePilotMain = s.Of(
		s.Grow(1),
		s.MinWidth(0),
		s.Height(s.Fill),
		s.Background(pal.surface),
	)
	stylePilotBody = s.Of(
		s.Grow(1),
		s.Width(s.Fill),
		s.Height(s.Fill),
		s.Padding(20),
		s.Gap(16),
	)
	stylePilotRuleRow = s.Of(
		s.Width(s.Fill),
		s.Align(s.Center),
		s.Justify(s.SpaceBetween),
		s.Gap(12),
		s.Padding(10, 12, 10, 12),
		s.Radius(dsRadiusMD),
		s.Background(pal.surface),
		s.BorderWidth(1),
		s.BorderColor(pal.borderSubtle),
		s.Hover(s.Background(pal.cardHover)),
		s.Pressed(s.Background(pal.elevated)),
	)
)

// view is the MyGo 1.0 pilot root view. It binds window theme updates via
// ui.Watch, renders an interactive pilot workbench for inspecting theme,
// locale, and the migrated rule detail drawer, and mounts renderRuleDrawer.
func (a *app) view() {
	c := ui.Current()
	a.attachUIContext(c)
	ui.OnCleanup(func() {
		a.detachUIContext(c)
	})

	a.bindThemeWatch(c)

	ui.Shortcut(0, ui.KeyEscape, func() {
		if a.sig.activeRuleDrawerID != nil && a.sig.activeRuleDrawerID.Peek() != "" {
			a.setActiveRuleDrawerID("")
		}
	})

	ui.Row().Style(stylePilotRoot).Children(func() {
		ui.Column().Key("main").Style(stylePilotMain).Children(func() {
			a.renderPilotWorkbench()
		})
	})

	a.renderRuleDrawer()
}

func (a *app) renderPilotWorkbench() {
	appearanceIdx := ui.NewSignal(appearanceIndexFromMode(a.sig.appearance.Peek()))
	ui.Watch(a.sig.appearance.Get, func(mode, _ string) {
		idx := appearanceIndexFromMode(mode)
		if appearanceIdx.Peek() != idx {
			appearanceIdx.Set(idx)
		}
	})

	langIdx := ui.NewSignal(languageIndexFromCode(a.sig.language.Peek()))
	ui.Watch(a.sig.language.Get, func(lang, _ string) {
		idx := languageIndexFromCode(lang)
		if langIdx.Peek() != idx {
			langIdx.Set(idx)
		}
	})

	dsPageHeader("pilot-header", true, func() {
		ui.Row().Style(s.Align(s.Center), s.Gap(10)).Children(func() {
			dsPageTitle("MyGo 1.0 Pilot")
			tagPill("Phase 1 · ui_drawer_rule", pal.accentText, pal.accentBg)
		})
	}, func() {
		ui.Row().Style(s.Align(s.Center), s.Gap(10)).Children(func() {
			compactSegmentedControl(appearanceIdx, []string{"System", "Light", "Dark"}, func() {
				switch appearanceIdx.Peek() {
				case 1:
					a.setAppearance(appearanceLight)
				case 2:
					a.setAppearance(appearanceDark)
				default:
					a.setAppearance(appearanceSystem)
				}
			})
			compactSegmentedControl(langIdx, []string{"中文", "EN"}, func() {
				if langIdx.Peek() == 1 {
					a.setLanguage(locales.LangEn)
				} else {
					a.setLanguage(locales.LangZhHans)
				}
			})
		})
	})

	ui.ScrollView().Key("pilot-scroll").Style(stylePilotBody).Children(func() {
		dsCard(func() {
			dsSectionLabel(func() string { return a.catalogTracked().NavRouting() })
			dsHintText(func() string {
				return a.catalogTracked().RuleDrawerTitle() + " · MyGo 1.0 (v1.0.0-beta.12)"
			}, pal.textMuted)

			ui.Column().Style(s.Gap(8)).Children(func() {
				ui.For(a.sig.routingRules, func(r routing.Rule) string { return r.ID }, func(r routing.Rule) {
					ruleID := r.ID
					ui.ButtonBase().Style(stylePilotRuleRow).OnClick(func() {
						a.setActiveRuleDrawerID(ruleID)
					}).Children(func() {
						ui.Row().Style(s.Align(s.Center), s.Gap(8), s.Grow(1), s.MinWidth(0)).Children(func() {
							ui.Show(func() bool {
								for _, cur := range a.sig.routingRules.Get() {
									if cur.ID == ruleID {
										return cur.Enabled
									}
								}
								return false
							}, func() {
								statusDot(pal.green)
							}, func() {
								hollowStatusDot(pal.textDim.Alpha(0.5))
							})
							ui.Text(func() string {
								cat := a.catalogTracked()
								for _, cur := range a.sig.routingRules.Get() {
									if cur.ID == ruleID {
										return localizedRuleNameWith(cat, cur)
									}
								}
								return ruleID
							}).Style(s.FontSize(dsFontBody), s.FontWeight(s.Semibold), s.TextColor(pal.text), s.SingleLine(true), s.Ellipsis("…"))
						})
						ui.Text(ruleID).Style(s.Font("monospace"), s.FontSize(dsFontCaption), s.TextColor(pal.textDim))
					})
				})

				ui.ButtonBase().Style(stylePilotRuleRow).OnClick(func() {
					a.setActiveRuleDrawerID("final")
				}).Children(func() {
					ui.Row().Style(s.Align(s.Center), s.Gap(8), s.Grow(1), s.MinWidth(0)).Children(func() {
						statusDot(pal.accent)
						ui.Text(func() string { return a.catalogTracked().RoutingFinalFallback() }).
							Style(s.FontSize(dsFontBody), s.FontWeight(s.Semibold), s.TextColor(pal.text))
					})
					ui.Text("FINAL").Style(s.Font("monospace"), s.FontSize(dsFontCaption), s.TextColor(pal.accentText))
				})
			})
		})
	})
}

func appearanceIndexFromMode(mode string) int {
	switch mode {
	case appearanceLight:
		return 1
	case appearanceDark:
		return 2
	default:
		return 0
	}
}

func languageIndexFromCode(lang string) int {
	if lang == locales.LangEn {
		return 1
	}
	return 0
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

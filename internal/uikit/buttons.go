package uikit

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

var (
	styleActionChip = s.Of(
		s.Height(HeightRowAction),
		s.PaddingX(10),
		s.Radius(RadiusSM),
		s.Background(Pal.Elevated),
		s.BorderWidth(1),
		s.BorderColor(Pal.BorderSubtle),
		s.TextColor(Pal.Text),
		s.Hover(s.Background(Pal.CardHover)),
		s.Pressed(s.Background(Pal.BorderSubtle)),
		s.Disabled(s.Background(Pal.Elevated.Alpha(0.5)), s.TextColor(Pal.TextDim)),
	)

	styleSubtleChip = s.Of(
		s.Height(HeightRowAction),
		s.PaddingX(SpaceMD),
		s.Radius(RadiusSM),
		s.Background(s.Transparent),
		s.TextColor(Pal.TextMuted),
		s.Hover(s.Background(Pal.Elevated), s.TextColor(Pal.Text)),
		s.Pressed(s.Background(Pal.BorderSubtle), s.TextColor(Pal.Text)),
		s.Disabled(s.TextColor(Pal.TextDim.Alpha(0.6))),
	)

	styleCompactSubtleChip = s.Of(
		s.Height(HeightCompact),
		s.PaddingX(7),
		s.Radius(RadiusSM),
		s.Background(s.Transparent),
		s.TextColor(Pal.TextMuted),
		s.Hover(s.Background(Pal.Elevated), s.TextColor(Pal.Text)),
		s.Pressed(s.Background(Pal.BorderSubtle), s.TextColor(Pal.Text)),
		s.Disabled(s.TextColor(Pal.TextDim.Alpha(0.6))),
	)

	styleCompactDangerChip = s.Of(
		s.Height(HeightCompact),
		s.PaddingX(7),
		s.Radius(RadiusSM),
		s.Background(Pal.RedBG),
		s.TextColor(Pal.RedText),
		s.Hover(s.Background(Pal.Red.Alpha(0.22)), s.TextColor(Pal.RedText)),
		s.Pressed(s.Background(Pal.BorderSubtle), s.TextColor(Pal.RedText)),
	)

	styleDangerChip = s.Of(
		s.Height(HeightRowAction),
		s.PaddingX(SpaceMD),
		s.Radius(RadiusSM),
		s.Background(s.Transparent),
		s.TextColor(Pal.TextMuted),
		s.Hover(s.Background(Pal.RedBG), s.TextColor(Pal.RedText)),
		s.Pressed(s.Background(Pal.BorderSubtle), s.TextColor(Pal.RedText)),
		s.Disabled(s.TextColor(Pal.TextDim.Alpha(0.6))),
	)

	styleChipContentRow = s.Of(
		s.Align(s.Center),
		s.Gap(5),
	)
	styleCompactChipContentRow = s.Of(
		s.Align(s.Center),
		s.Gap(4),
	)
	styleChipLabel = s.Of(
		s.FontSize(FontBody),
		s.FontWeight(s.Medium),
	)
	styleCompactChipLabel = s.Of(
		s.FontSize(FontCaption),
		s.FontWeight(s.Medium),
	)

	stylePrimaryPillBase = s.Of(
		s.Height(HeightControl),
		s.PaddingX(13),
		s.Radius(RadiusMD),
		s.TextColor(s.RGB(255, 255, 255)),
		s.Disabled(s.TextColor(s.RGBA(255, 255, 255, 0.55))),
	)
	stylePrimaryPillAccent = s.Of(
		stylePrimaryPillBase,
		s.Background(Pal.Accent),
		s.Hover(s.Background(Pal.AccentHover)),
		s.Pressed(s.Background(Pal.AccentPressed)),
		s.Disabled(s.Background(Pal.Accent.Alpha(0.5))),
	)

	styleAmberOutlineBtn = s.Of(
		s.Height(HeightControl),
		s.PaddingX(SpaceLG),
		s.Radius(RadiusMD),
		s.Background(Pal.Card),
		s.BorderWidth(1),
		s.BorderColor(Pal.Amber.Alpha(0.45)),
		s.TextColor(Pal.AmberText),
		s.Hover(s.Background(Pal.AmberBG), s.BorderColor(Pal.Amber.Alpha(0.65))),
		s.Pressed(s.Background(Pal.Amber.Alpha(0.18))),
		s.Disabled(s.TextColor(Pal.AmberText.Alpha(0.5)), s.BorderColor(Pal.Amber.Alpha(0.25))),
	)

	styleQuietToolbarBtn = s.Of(
		s.Height(HeightControl),
		s.PaddingX(10),
		s.Radius(RadiusMD),
		s.Background(Pal.Card),
		s.BorderWidth(1),
		s.BorderColor(Pal.Border),
		s.TextColor(Pal.Text),
		s.Hover(s.Background(Pal.CardHover)),
		s.Pressed(s.Background(Pal.Elevated)),
	)
	styleQuietToolbarBtnDimmed = s.Of(
		s.Height(HeightControl),
		s.PaddingX(10),
		s.Radius(RadiusMD),
		s.Background(Pal.Card),
		s.BorderWidth(1),
		s.BorderColor(Pal.Border),
		s.TextColor(Pal.TextDim),
	)

	styleQuietToolbarIconBtn = s.Of(
		s.Width(HeightControl),
		s.Height(HeightControl),
		s.Radius(RadiusMD),
		s.Background(Pal.Card),
		s.BorderWidth(1),
		s.BorderColor(Pal.Border),
		s.TextColor(Pal.TextMuted),
		s.Hover(s.Background(Pal.CardHover), s.TextColor(Pal.Text)),
		s.Pressed(s.Background(Pal.Elevated), s.TextColor(Pal.Text)),
	)
	styleQuietToolbarIconBtnActive = s.Of(
		s.Background(Pal.CardHover),
		s.TextColor(Pal.Text),
	)

	styleQuietRowIconBtn = s.Of(
		s.Width(HeightRowAction),
		s.Height(HeightRowAction),
		s.Radius(RadiusSM),
		s.Background(s.Transparent),
		s.TextColor(Pal.TextMuted),
		s.Hover(s.Background(Pal.Elevated), s.TextColor(Pal.Text)),
		s.Pressed(s.Background(Pal.BorderSubtle), s.TextColor(Pal.Text)),
	)
	styleQuietRowIconBtnActive = s.Of(
		styleQuietRowIconBtn,
		s.Background(Pal.Elevated),
		s.TextColor(Pal.Text),
	)
	styleQuietRowIconBtnDimmed = s.Of(
		s.Width(HeightRowAction),
		s.Height(HeightRowAction),
		s.Radius(RadiusSM),
		s.Background(s.Transparent),
		s.TextColor(Pal.TextDim.Alpha(0.45)),
	)

	styleCompactStripBtn = s.Of(
		s.Padding(4, 8, 4, 8),
		s.Radius(RadiusSM),
		s.Background(Pal.Elevated),
		s.Hover(s.Background(Pal.CardHover)),
		s.Pressed(s.Background(Pal.BorderSubtle)),
	)

	stylePopoverMenuItem = s.Of(
		s.Width(s.Fill),
		s.Height(30),
		s.PaddingX(10),
		s.Radius(RadiusSM),
		s.Justify(s.Start),
		s.Align(s.Center),
		s.Background(s.Transparent),
		s.Hover(s.Background(Pal.Elevated)),
		s.Pressed(s.Background(Pal.BorderSubtle)),
	)
	stylePopoverMenuItemDanger = s.Of(
		s.Width(s.Fill),
		s.Height(30),
		s.PaddingX(10),
		s.Radius(RadiusSM),
		s.Justify(s.Start),
		s.Align(s.Center),
		s.Background(s.Transparent),
		s.Hover(s.Background(Pal.RedBG)),
		s.Pressed(s.Background(Pal.Red.Alpha(0.24))),
	)
	stylePopoverMenuItemDimmed = s.Of(
		s.Width(s.Fill),
		s.Height(30),
		s.PaddingX(10),
		s.Radius(RadiusSM),
		s.Justify(s.Start),
		s.Align(s.Center),
		s.Background(s.Transparent),
	)
)

func ActionChip[L ui.StringValue, D ui.BoolValue](iconSVG *ui.SVG, label L, disabled D) ui.Element {
	btn := ui.ButtonBase().
		Disabled(disabled).
		DimDisabled(false).
		Style(styleActionChip)
	return btn.Children(func() {
		ui.Row().Style(styleChipContentRow).Children(func() {
			if iconSVG != nil {
				ui.Icon(iconSVG).Style(s.Width(13), s.Height(13))
			}
			ui.Text(label).Style(styleChipLabel)
		})
	})
}

func SubtleActionChip[L ui.StringValue, D ui.BoolValue](iconSVG *ui.SVG, label L, disabled D) ui.Element {
	btn := ui.ButtonBase().
		Disabled(disabled).
		DimDisabled(false).
		Style(styleSubtleChip)
	return btn.Children(func() {
		ui.Row().Style(styleChipContentRow).Children(func() {
			if iconSVG != nil {
				ui.Icon(iconSVG).Style(s.Width(13), s.Height(13))
			}
			ui.Text(label).Style(styleChipLabel)
		})
	})
}

func CompactSubtleActionChip[L ui.StringValue, D ui.BoolValue](iconSVG *ui.SVG, label L, disabled D) ui.Element {
	btn := ui.ButtonBase().
		Disabled(disabled).
		DimDisabled(false).
		Style(styleCompactSubtleChip)
	return btn.Children(func() {
		ui.Row().Style(styleCompactChipContentRow).Children(func() {
			if iconSVG != nil {
				ui.Icon(iconSVG).Style(s.Width(12), s.Height(12))
			}
			ui.Text(label).Style(styleCompactChipLabel)
		})
	})
}

func CompactDangerActionChip[L ui.StringValue](iconSVG *ui.SVG, label L) ui.Element {
	btn := ui.ButtonBase().
		DimDisabled(false).
		Style(styleCompactDangerChip)
	return btn.Children(func() {
		ui.Row().Style(styleCompactChipContentRow).Children(func() {
			if iconSVG != nil {
				ui.Icon(iconSVG).Style(s.Width(12), s.Height(12))
			}
			ui.Text(label).Style(styleCompactChipLabel)
		})
	})
}

func DangerActionChip[L ui.StringValue, D ui.BoolValue](iconSVG *ui.SVG, label L, disabled D) ui.Element {
	btn := ui.ButtonBase().
		Disabled(disabled).
		DimDisabled(false).
		Style(styleDangerChip)
	return btn.Children(func() {
		ui.Row().Style(styleChipContentRow).Children(func() {
			if iconSVG != nil {
				ui.Icon(iconSVG).Style(s.Width(13), s.Height(13))
			}
			ui.Text(label).Style(styleChipLabel)
		})
	})
}

func PrimaryPillButton[L ui.StringValue, D ui.BoolValue](iconSVG *ui.SVG, label L, bg s.Color, disabled D) ui.Element {
	st := stylePrimaryPillAccent
	if bg != Pal.Accent {
		st = s.Of(
			stylePrimaryPillBase,
			s.Background(bg),
			s.Hover(s.Background(bg.Alpha(0.88))),
			s.Pressed(s.Background(bg.Alpha(0.76))),
			s.Disabled(s.Background(bg.Alpha(0.5))),
		)
	}
	btn := ui.ButtonBase().
		Disabled(disabled).
		DimDisabled(false).
		Style(st)
	return btn.Children(func() {
		ui.Row().Style(s.Align(s.Center), s.Gap(SpaceSM)).Children(func() {
			if iconSVG != nil {
				ui.Icon(iconSVG).Style(s.Width(14), s.Height(14))
			}
			ui.Text(label).Style(s.FontSize(FontBody), s.FontWeight(s.Semibold))
		})
	})
}

func AmberOutlineButton[L ui.StringValue, D ui.BoolValue](iconSVG *ui.SVG, label L, disabled D) ui.Element {
	btn := ui.ButtonBase().
		Disabled(disabled).
		DimDisabled(false).
		Style(styleAmberOutlineBtn)
	return btn.Children(func() {
		ui.Row().Style(s.Align(s.Center), s.Gap(SpaceSM)).Children(func() {
			if iconSVG != nil {
				ui.Icon(iconSVG).Style(s.Width(14), s.Height(14))
			}
			ui.Text(label).Style(s.FontSize(FontBody), s.FontWeight(s.Semibold), s.NoWrap(true))
		})
	})
}

func QuietToolbarButton[L ui.StringValue](iconSVG *ui.SVG, label L, dimmed bool) ui.Element {
	st := styleQuietToolbarBtn
	iconCol := Pal.TextMuted
	if dimmed {
		st = styleQuietToolbarBtnDimmed
		iconCol = Pal.TextDim
	}
	btn := ui.ButtonBase().AccessDisabled(dimmed).Style(st)
	return btn.Children(func() {
		ui.Row().Style(s.Align(s.Center), s.Gap(5)).Children(func() {
			if iconSVG != nil {
				ui.Icon(iconSVG).Style(s.Width(13), s.Height(13), s.TextColor(iconCol))
			}
			ui.Text(label).Style(s.FontSize(FontBody), s.FontWeight(s.Medium), s.NoWrap(true))
		})
	})
}

func QuietToolbarButtonReactive[V ui.SVGValue, L ui.StringValue](iconSVG V, label L, dimmed func() bool) ui.Element {
	btn := ui.ButtonBase()
	styles := []s.Attr{styleQuietToolbarBtn}
	if dimmed != nil {
		btn = btn.AccessDisabled(dimmed)
		styles = append(styles, s.TextColor(func() s.Color {
			if dimmed() {
				return Pal.TextDim
			}
			return Pal.Text
		}))
	}
	return btn.Style(styles...).Children(func() {
		ui.Row().Style(s.Align(s.Center), s.Gap(5)).Children(func() {
			iconEl := ui.Icon(iconSVG)
			if dimmed != nil {
				iconEl.Style(s.Width(13), s.Height(13), s.TextColor(func() s.Color {
					if dimmed() {
						return Pal.TextDim
					}
					return Pal.TextMuted
				}))
			} else {
				iconEl.Style(s.Width(13), s.Height(13), s.TextColor(Pal.TextMuted))
			}
			ui.Text(label).Style(s.FontSize(FontBody), s.FontWeight(s.Medium), s.NoWrap(true))
		})
	})
}

func QuietToolbarIconButton[L ui.StringValue](iconSVG *ui.SVG, label L, active bool) ui.Element {
	st := styleQuietToolbarIconBtn
	if active {
		st = s.Of(st, s.Background(Pal.CardHover), s.TextColor(Pal.Text))
	}
	return ui.ButtonBase().Label(label).Style(st).Children(func() {
		ui.Icon(iconSVG).Style(s.Width(15), s.Height(15))
	})
}

func QuietToolbarIconButtonReactive[L ui.StringValue](iconSVG *ui.SVG, label L, active func() bool) ui.Element {
	return ui.ButtonBase().Label(label).Style(
		styleQuietToolbarIconBtn,
		s.When(active, styleQuietToolbarIconBtnActive),
	).Children(func() {
		ui.Icon(iconSVG).Style(s.Width(15), s.Height(15))
	})
}

func QuietRowIconButton[L ui.StringValue](iconSVG *ui.SVG, label L, dimmed, active bool) ui.Element {
	st := styleQuietRowIconBtn
	if active {
		st = styleQuietRowIconBtnActive
	} else if dimmed {
		st = styleQuietRowIconBtnDimmed
	}
	return ui.ButtonBase().Label(label).AccessDisabled(dimmed).Style(st).Children(func() {
		ui.Icon(iconSVG).Style(s.Width(14), s.Height(14))
	})
}

func QuietRowIconButtonReactive[V ui.SVGValue, L ui.StringValue](iconSVG V, label L, dimmed, active func() bool) ui.Element {
	btn := ui.ButtonBase().Label(label)
	if dimmed != nil {
		btn = btn.AccessDisabled(dimmed)
	}
	styles := []s.Attr{styleQuietRowIconBtn}
	if active != nil {
		styles = append(styles, s.Background(func() s.Color {
			if active() {
				return Pal.Elevated
			}
			return s.Transparent
		}))
	}
	if active != nil || dimmed != nil {
		styles = append(styles, s.TextColor(func() s.Color {
			if active != nil && active() {
				return Pal.Text
			}
			if dimmed != nil && dimmed() {
				return Pal.TextDim.Alpha(0.45)
			}
			return Pal.TextMuted
		}))
	}
	return btn.Style(styles...).Children(func() {
		ui.Icon(iconSVG).Style(s.Width(14), s.Height(14))
	})
}

func CompactStripButton[L, T ui.StringValue](a11yLabel L, text T, fg s.Color) ui.Element {
	btn := ui.ButtonBase().Label(a11yLabel).Style(styleCompactStripBtn)
	return btn.Children(func() {
		ui.Text(text).Style(s.FontSize(FontCaption), s.FontWeight(s.Medium), s.TextColor(fg), s.NoWrap(true))
	})
}

func StyleMenuPopoverPanel(panel ui.Element, width float32) {
	panel.Style(
		s.Direction(s.Vertical),
		s.Margin(SpaceXS, 0, 0, 0),
		s.Width(width),
		s.Padding(SpaceXS),
		s.Radius(RadiusLG),
		s.Background(Pal.Card),
		s.BorderWidth(1),
		s.BorderColor(Pal.Border),
		s.Shadow(Pal.PopoverShadow()),
	)
}

func PopoverMenuItem[L ui.StringValue](label L, fg s.Color, dimmed, danger bool) ui.Element {
	textCol := fg
	st := stylePopoverMenuItem
	if dimmed {
		textCol = Pal.TextDim.Alpha(0.5)
		st = stylePopoverMenuItemDimmed
	} else if danger {
		st = stylePopoverMenuItemDanger
	}
	btn := ui.ButtonBase().Style(st)
	if danger && dimmed {
		btn.Disabled(true).DimDisabled(false)
	} else if dimmed {
		btn.AccessDisabled(true)
	}
	return btn.Children(func() {
		ui.Text(label).Style(s.FontSize(FontBody), s.FontWeight(s.Medium), s.TextColor(textCol), s.NoWrap(true))
	})
}

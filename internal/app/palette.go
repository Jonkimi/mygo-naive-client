package app

import (
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type palette struct {
	dark bool

	bg        s.Color
	sidebarBg s.Color
	surface   s.Color
	card      s.Color
	cardHover s.Color
	elevated  s.Color
	drawerBg  s.Color
	codeBg    s.Color

	border       s.Color
	borderSubtle s.Color
	switchOff    s.Color

	text      s.Color
	textMuted s.Color
	textDim   s.Color

	accent        s.Color
	accentHover   s.Color
	accentPressed s.Color
	accentBg      s.Color
	accentText    s.Color

	green     s.Color
	greenBg   s.Color
	greenText s.Color
	amber     s.Color
	amberBg   s.Color
	amberText s.Color
	red       s.Color
	redBg     s.Color
	redText   s.Color
	redFill   s.Color

	// Adaptive derived colors (populated on pal via s.LightDark).
	navActive          s.Color
	cardBorderCol      s.Color
	segTrackBg         s.Color
	segActiveBg        s.Color
	segHoverBg         s.Color
	cardShadowCol      s.Color
	popoverShadowCol   s.Color
	dropdownShadowCol  s.Color
	modalShadowCol     s.Color
	drawerShadowCol    s.Color
	modalBackdropCol   s.Color
	drawerBackdropCol  s.Color
	drawerModalBgCol   s.Color
	segActiveShadowCol s.Color
}

var lightPalette = palette{
	dark:               false,
	bg:                 s.RGB(242, 244, 248),
	sidebarBg:          s.RGB(242, 244, 248),
	surface:            s.RGB(248, 250, 252),
	card:               s.RGB(255, 255, 255),
	cardHover:          s.RGB(245, 247, 250),
	elevated:           s.RGB(241, 243, 247),
	drawerBg:           s.RGB(255, 255, 255),
	codeBg:             s.RGB(242, 244, 248),
	border:             s.RGB(209, 215, 224),
	borderSubtle:       s.RGB(229, 233, 240),
	switchOff:          s.RGB(184, 191, 204),
	text:               s.RGB(20, 24, 33),
	textMuted:          s.RGB(76, 85, 101),
	textDim:            s.RGB(100, 109, 124),
	accent:             s.RGB(37, 99, 235),
	accentHover:        s.RGB(29, 78, 216),
	accentPressed:      s.RGB(30, 64, 175),
	accentBg:           s.RGB(239, 246, 255),
	accentText:         s.RGB(29, 78, 216),
	green:              s.RGB(22, 163, 74),
	greenBg:            s.RGB(240, 253, 244),
	greenText:          s.RGB(21, 128, 61),
	amber:              s.RGB(217, 119, 6),
	amberBg:            s.RGB(255, 251, 235),
	amberText:          s.RGB(180, 83, 9),
	red:                s.RGB(220, 38, 38),
	redBg:              s.RGB(254, 245, 245),
	redText:            s.RGB(220, 38, 38),
	redFill:            s.RGB(220, 38, 38),
	navActive:          s.RGB(37, 99, 235),
	cardBorderCol:      s.RGB(229, 233, 240).Alpha(0.72),
	segTrackBg:         s.RGB(241, 243, 247),
	segActiveBg:        s.RGB(255, 255, 255),
	segHoverBg:         s.RGBA(255, 255, 255, 0.55),
	cardShadowCol:      s.RGBA(15, 23, 42, 0.05),
	popoverShadowCol:   s.RGBA(0, 0, 0, 0.18),
	dropdownShadowCol:  s.RGBA(0, 0, 0, 0.16),
	modalShadowCol:     s.RGBA(0, 0, 0, 0.28),
	drawerShadowCol:    s.RGBA(0, 0, 0, 0.30),
	modalBackdropCol:   s.RGBA(0, 0, 0, 0.42),
	drawerBackdropCol:  s.RGBA(0, 0, 0, 0.26),
	drawerModalBgCol:   s.RGBA(0, 0, 0, 0.34),
	segActiveShadowCol: s.RGBA(0, 0, 0, 0.08),
}

var darkPalette = palette{
	dark:               true,
	bg:                 s.RGB(11, 13, 19),
	sidebarBg:          s.RGB(11, 13, 19),
	surface:            s.RGB(17, 20, 29),
	card:               s.RGB(24, 28, 40),
	cardHover:          s.RGB(32, 38, 54),
	elevated:           s.RGB(30, 35, 50),
	drawerBg:           s.RGB(26, 31, 44),
	codeBg:             s.RGB(14, 16, 24),
	border:             s.RGB(48, 56, 78),
	borderSubtle:       s.RGB(36, 42, 60),
	switchOff:          s.RGB(64, 78, 102),
	text:               s.RGB(241, 245, 249),
	textMuted:          s.RGB(158, 172, 193),
	textDim:            s.RGB(132, 146, 169),
	accent:             s.RGB(37, 99, 235),
	accentHover:        s.RGB(59, 130, 246),
	accentPressed:      s.RGB(29, 78, 216),
	accentBg:           s.RGBA(59, 130, 246, 0.16),
	accentText:         s.RGB(147, 197, 253),
	green:              s.RGB(34, 197, 94),
	greenBg:            s.RGBA(34, 197, 94, 0.16),
	greenText:          s.RGB(34, 197, 94),
	amber:              s.RGB(245, 158, 11),
	amberBg:            s.RGBA(245, 158, 11, 0.16),
	amberText:          s.RGB(245, 158, 11),
	red:                s.RGB(248, 113, 113),
	redBg:              s.RGBA(239, 68, 68, 0.16),
	redText:            s.RGB(248, 113, 113),
	redFill:            s.RGB(220, 38, 38),
	navActive:          s.RGB(147, 197, 253),
	cardBorderCol:      s.RGB(36, 42, 60),
	segTrackBg:         s.RGB(14, 16, 24),
	segActiveBg:        s.RGB(30, 35, 50),
	segHoverBg:         s.RGB(24, 28, 40),
	cardShadowCol:      s.Transparent,
	popoverShadowCol:   s.RGBA(0, 0, 0, 0.52),
	dropdownShadowCol:  s.RGBA(0, 0, 0, 0.48),
	modalShadowCol:     s.RGBA(0, 0, 0, 0.62),
	drawerShadowCol:    s.RGBA(0, 0, 0, 0.58),
	modalBackdropCol:   s.RGBA(0, 0, 0, 0.60),
	drawerBackdropCol:  s.RGBA(0, 0, 0, 0.45),
	drawerModalBgCol:   s.RGBA(0, 0, 0, 0.55),
	segActiveShadowCol: s.RGBA(0, 0, 0, 0.28),
}

// pal holds package-level s.LightDark tokens that automatically follow the
// window's light/dark theme at paint time without reactive bindings.
// Always define LightDark pairs once here (MyGo allows up to 224 pairs).
var pal = palette{
	bg:                 s.LightDark(lightPalette.bg, darkPalette.bg),
	sidebarBg:          s.LightDark(lightPalette.sidebarBg, darkPalette.sidebarBg),
	surface:            s.LightDark(lightPalette.surface, darkPalette.surface),
	card:               s.LightDark(lightPalette.card, darkPalette.card),
	cardHover:          s.LightDark(lightPalette.cardHover, darkPalette.cardHover),
	elevated:           s.LightDark(lightPalette.elevated, darkPalette.elevated),
	drawerBg:           s.LightDark(lightPalette.drawerBg, darkPalette.drawerBg),
	codeBg:             s.LightDark(lightPalette.codeBg, darkPalette.codeBg),
	border:             s.LightDark(lightPalette.border, darkPalette.border),
	borderSubtle:       s.LightDark(lightPalette.borderSubtle, darkPalette.borderSubtle),
	switchOff:          s.LightDark(lightPalette.switchOff, darkPalette.switchOff),
	text:               s.LightDark(lightPalette.text, darkPalette.text),
	textMuted:          s.LightDark(lightPalette.textMuted, darkPalette.textMuted),
	textDim:            s.LightDark(lightPalette.textDim, darkPalette.textDim),
	accent:             s.LightDark(lightPalette.accent, darkPalette.accent),
	accentHover:        s.LightDark(lightPalette.accentHover, darkPalette.accentHover),
	accentPressed:      s.LightDark(lightPalette.accentPressed, darkPalette.accentPressed),
	accentBg:           s.LightDark(lightPalette.accentBg, darkPalette.accentBg),
	accentText:         s.LightDark(lightPalette.accentText, darkPalette.accentText),
	green:              s.LightDark(lightPalette.green, darkPalette.green),
	greenBg:            s.LightDark(lightPalette.greenBg, darkPalette.greenBg),
	greenText:          s.LightDark(lightPalette.greenText, darkPalette.greenText),
	amber:              s.LightDark(lightPalette.amber, darkPalette.amber),
	amberBg:            s.LightDark(lightPalette.amberBg, darkPalette.amberBg),
	amberText:          s.LightDark(lightPalette.amberText, darkPalette.amberText),
	red:                s.LightDark(lightPalette.red, darkPalette.red),
	redBg:              s.LightDark(lightPalette.redBg, darkPalette.redBg),
	redText:            s.LightDark(lightPalette.redText, darkPalette.redText),
	redFill:            s.LightDark(lightPalette.redFill, darkPalette.redFill),
	navActive:          s.LightDark(lightPalette.navActive, darkPalette.navActive),
	cardBorderCol:      s.LightDark(lightPalette.cardBorderCol, darkPalette.cardBorderCol),
	segTrackBg:         s.LightDark(lightPalette.segTrackBg, darkPalette.segTrackBg),
	segActiveBg:        s.LightDark(lightPalette.segActiveBg, darkPalette.segActiveBg),
	segHoverBg:         s.LightDark(lightPalette.segHoverBg, darkPalette.segHoverBg),
	cardShadowCol:      s.LightDark(lightPalette.cardShadowCol, darkPalette.cardShadowCol),
	popoverShadowCol:   s.LightDark(lightPalette.popoverShadowCol, darkPalette.popoverShadowCol),
	dropdownShadowCol:  s.LightDark(lightPalette.dropdownShadowCol, darkPalette.dropdownShadowCol),
	modalShadowCol:     s.LightDark(lightPalette.modalShadowCol, darkPalette.modalShadowCol),
	drawerShadowCol:    s.LightDark(lightPalette.drawerShadowCol, darkPalette.drawerShadowCol),
	modalBackdropCol:   s.LightDark(lightPalette.modalBackdropCol, darkPalette.modalBackdropCol),
	drawerBackdropCol:  s.LightDark(lightPalette.drawerBackdropCol, darkPalette.drawerBackdropCol),
	drawerModalBgCol:   s.LightDark(lightPalette.drawerModalBgCol, darkPalette.drawerModalBgCol),
	segActiveShadowCol: s.LightDark(lightPalette.segActiveShadowCol, darkPalette.segActiveShadowCol),
}

var (
	appLightTheme = buildAppTheme(false)
	appDarkTheme  = buildAppTheme(true)
)

func buildAppTheme(dark bool) *ui.Theme {
	var t *ui.Theme
	p := lightPalette
	if dark {
		t = ui.DarkTheme()
		p = darkPalette
	} else {
		t = ui.LightTheme()
	}
	p.applyToTheme(t)
	return t
}

func paletteFor(t *ui.Theme) palette {
	if t != nil && t.Dark {
		return darkPalette
	}
	return lightPalette
}

// applyToTheme synchronizes MyGo's global ui.Theme tokens with this palette
// so all built-in widgets (TextInput, TextArea, Switch, Combobox, etc.) share
// the same visual language as custom palette-styled containers.
func (p palette) applyToTheme(t *ui.Theme) {
	t.Background = p.card
	t.Surface = p.surface
	t.SurfaceHover = p.cardHover
	t.SurfacePressed = p.elevated
	t.Border = p.border
	t.Text = p.text
	t.TextMuted = p.textMuted
	t.Accent = p.accent
	t.AccentHover = p.accentHover
	t.AccentPressed = p.accentPressed
	t.AccentText = s.RGB(255, 255, 255)
	t.Danger = p.redFill
	t.Warning = p.amber
	t.Success = p.green
	if p.dark {
		t.Focus = p.accentHover.Alpha(0.65)
		t.Selection = p.accentHover.Alpha(0.35)
		t.Inverse = lightPalette.card
		t.InverseText = lightPalette.text
	} else {
		t.Focus = p.accent.Alpha(0.55)
		t.Selection = p.accent.Alpha(0.22)
		t.Inverse = darkPalette.card
		t.InverseText = darkPalette.text
	}
	t.Radius = dsRadiusMD
	t.Spacing = dsSpaceXS
	t.FontSize = dsFontBody
}

func (p palette) navActiveColor() s.Color { return p.navActive }
func (p palette) cardBorder() s.Color     { return p.cardBorderCol }

func (p palette) cardShadow() s.BoxShadow {
	return s.BoxShadow{X: 0, Y: 1, Blur: 4, Spread: 0, Color: p.cardShadowCol}
}

func (p palette) popoverShadow() s.BoxShadow {
	return s.BoxShadow{X: 0, Y: 10, Blur: 28, Spread: 0, Color: p.popoverShadowCol}
}

func (p palette) dropdownShadow() s.BoxShadow {
	return s.BoxShadow{X: 0, Y: 6, Blur: 20, Spread: 0, Color: p.dropdownShadowCol}
}

func (p palette) modalShadow() s.BoxShadow {
	return s.BoxShadow{X: 0, Y: 14, Blur: 40, Spread: 0, Color: p.modalShadowCol}
}

func (p palette) drawerShadow() s.BoxShadow {
	return s.BoxShadow{X: 0, Y: 8, Blur: 36, Spread: 0, Color: p.drawerShadowCol}
}

func (p palette) modalBackdrop() s.Color { return p.modalBackdropCol }

func (p palette) drawerBackdrop(modal bool) s.Color {
	if modal {
		return p.drawerModalBgCol
	}
	return p.drawerBackdropCol
}

// Package-level reusable style bundles composed from adaptive pal tokens.
var (
	styleTagPill = s.Of(
		s.Align(s.Center),
		s.NoShrink(true),
		s.PaddingX(dsSpaceMD),
		s.PaddingY(3),
		s.Radius(dsRadiusSM),
	)
	styleTagPillText = s.Of(
		s.FontSize(dsFontCaption),
		s.FontWeight(s.Medium),
	)

	styleActionChip = s.Of(
		s.Height(dsHeightRowAction),
		s.PaddingX(10),
		s.Radius(dsRadiusSM),
		s.Background(pal.elevated),
		s.BorderWidth(1),
		s.BorderColor(pal.borderSubtle),
		s.TextColor(pal.text),
		s.Hover(s.Background(pal.cardHover)),
		s.Pressed(s.Background(pal.borderSubtle)),
		s.Disabled(s.Background(pal.elevated.Alpha(0.5)), s.TextColor(pal.textDim)),
	)

	styleSubtleChip = s.Of(
		s.Height(dsHeightRowAction),
		s.PaddingX(dsSpaceMD),
		s.Radius(dsRadiusSM),
		s.Background(s.Transparent),
		s.TextColor(pal.textMuted),
		s.Hover(s.Background(pal.elevated), s.TextColor(pal.text)),
		s.Pressed(s.Background(pal.borderSubtle), s.TextColor(pal.text)),
		s.Disabled(s.TextColor(pal.textDim.Alpha(0.6))),
	)

	styleCompactSubtleChip = s.Of(
		s.Height(dsHeightCompact),
		s.PaddingX(7),
		s.Radius(dsRadiusSM),
		s.Background(s.Transparent),
		s.TextColor(pal.textMuted),
		s.Hover(s.Background(pal.elevated), s.TextColor(pal.text)),
		s.Pressed(s.Background(pal.borderSubtle), s.TextColor(pal.text)),
		s.Disabled(s.TextColor(pal.textDim.Alpha(0.6))),
	)

	styleCompactDangerChip = s.Of(
		s.Height(dsHeightCompact),
		s.PaddingX(7),
		s.Radius(dsRadiusSM),
		s.Background(pal.redBg),
		s.TextColor(pal.redText),
		s.Hover(s.Background(pal.red.Alpha(0.22)), s.TextColor(pal.redText)),
		s.Pressed(s.Background(pal.borderSubtle), s.TextColor(pal.redText)),
	)

	styleDangerChip = s.Of(
		s.Height(dsHeightRowAction),
		s.PaddingX(dsSpaceMD),
		s.Radius(dsRadiusSM),
		s.Background(s.Transparent),
		s.TextColor(pal.textMuted),
		s.Hover(s.Background(pal.redBg), s.TextColor(pal.redText)),
		s.Pressed(s.Background(pal.borderSubtle), s.TextColor(pal.redText)),
		s.Disabled(s.TextColor(pal.textDim.Alpha(0.6))),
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
		s.FontSize(dsFontBody),
		s.FontWeight(s.Medium),
	)
	styleCompactChipLabel = s.Of(
		s.FontSize(dsFontCaption),
		s.FontWeight(s.Medium),
	)

	stylePrimaryPillBase = s.Of(
		s.Height(dsHeightControl),
		s.PaddingX(13),
		s.Radius(dsRadiusMD),
		s.TextColor(s.RGB(255, 255, 255)),
		s.Disabled(s.TextColor(s.RGBA(255, 255, 255, 0.55))),
	)
	stylePrimaryPillAccent = s.Of(
		stylePrimaryPillBase,
		s.Background(pal.accent),
		s.Hover(s.Background(pal.accentHover)),
		s.Pressed(s.Background(pal.accentPressed)),
		s.Disabled(s.Background(pal.accent.Alpha(0.5))),
	)

	styleAmberOutlineBtn = s.Of(
		s.Height(dsHeightControl),
		s.PaddingX(dsSpaceLG),
		s.Radius(dsRadiusMD),
		s.Background(pal.card),
		s.BorderWidth(1),
		s.BorderColor(pal.amber.Alpha(0.45)),
		s.TextColor(pal.amberText),
		s.Hover(s.Background(pal.amberBg), s.BorderColor(pal.amber.Alpha(0.65))),
		s.Pressed(s.Background(pal.amber.Alpha(0.18))),
		s.Disabled(s.TextColor(pal.amberText.Alpha(0.5)), s.BorderColor(pal.amber.Alpha(0.25))),
	)

	styleQuietToolbarBtn = s.Of(
		s.Height(dsHeightControl),
		s.PaddingX(10),
		s.Radius(dsRadiusMD),
		s.Background(pal.card),
		s.BorderWidth(1),
		s.BorderColor(pal.border),
		s.TextColor(pal.text),
		s.Hover(s.Background(pal.cardHover)),
		s.Pressed(s.Background(pal.elevated)),
	)
	styleQuietToolbarBtnDimmed = s.Of(
		s.Height(dsHeightControl),
		s.PaddingX(10),
		s.Radius(dsRadiusMD),
		s.Background(pal.card),
		s.BorderWidth(1),
		s.BorderColor(pal.border),
		s.TextColor(pal.textDim),
	)

	styleQuietToolbarIconBtn = s.Of(
		s.Width(dsHeightControl),
		s.Height(dsHeightControl),
		s.Radius(dsRadiusMD),
		s.Background(pal.card),
		s.BorderWidth(1),
		s.BorderColor(pal.border),
		s.TextColor(pal.textMuted),
		s.Hover(s.Background(pal.cardHover), s.TextColor(pal.text)),
		s.Pressed(s.Background(pal.elevated), s.TextColor(pal.text)),
	)

	styleQuietRowIconBtn = s.Of(
		s.Width(dsHeightRowAction),
		s.Height(dsHeightRowAction),
		s.Radius(dsRadiusSM),
		s.Background(s.Transparent),
		s.TextColor(pal.textMuted),
		s.Hover(s.Background(pal.elevated), s.TextColor(pal.text)),
		s.Pressed(s.Background(pal.borderSubtle), s.TextColor(pal.text)),
	)
	styleQuietRowIconBtnActive = s.Of(
		styleQuietRowIconBtn,
		s.Background(pal.elevated),
		s.TextColor(pal.text),
	)
	styleQuietRowIconBtnDimmed = s.Of(
		s.Width(dsHeightRowAction),
		s.Height(dsHeightRowAction),
		s.Radius(dsRadiusSM),
		s.Background(s.Transparent),
		s.TextColor(pal.textDim.Alpha(0.45)),
	)

	styleCompactStripBtn = s.Of(
		s.Padding(4, 8, 4, 8),
		s.Radius(dsRadiusSM),
		s.Background(pal.elevated),
		s.Hover(s.Background(pal.cardHover)),
		s.Pressed(s.Background(pal.borderSubtle)),
	)

	styleStatusDot = s.Of(
		s.Width(7),
		s.Height(7),
		s.Radius(dsRadiusPill),
		s.NoShrink(true),
	)
	styleHollowStatusDot = s.Of(
		s.Width(7),
		s.Height(7),
		s.Radius(dsRadiusPill),
		s.BorderWidth(1.5),
		s.NoShrink(true),
	)

	styleSegTrackStandard = s.Of(
		s.Align(s.Stretch),
		s.Padding(3),
		s.Gap(3),
		s.Radius(dsRadiusMD),
		s.Background(pal.segTrackBg),
	)
	styleSegTrackCompact = s.Of(
		s.Align(s.Stretch),
		s.Padding(2),
		s.Gap(2),
		s.Radius(dsRadiusSM),
		s.Background(pal.segTrackBg),
	)
	styleSegItemBase = s.Of(
		s.TextColor(pal.textMuted),
		s.Hover(s.Background(pal.segHoverBg), s.TextColor(pal.text)),
		s.Pressed(s.Background(pal.borderSubtle), s.TextColor(pal.text)),
		s.Checked(
			s.Background(pal.segActiveBg),
			s.TextColor(pal.text),
			s.Shadow(s.BoxShadow{X: 0, Y: 1, Blur: 2, Spread: 0, Color: pal.segActiveShadowCol}),
		),
	)
	styleSegItemStandard = s.Of(
		styleSegItemBase,
		s.Padding(5, 10, 5, 10),
		s.Radius(dsRadiusSM),
	)
	styleSegItemCompact = s.Of(
		styleSegItemBase,
		s.Padding(3.5, dsSpaceMD, 3.5, dsSpaceMD),
		s.Radius(dsRadiusXS),
	)

	stylePopoverMenuItem = s.Of(
		s.Width(s.Fill),
		s.Height(30),
		s.PaddingX(10),
		s.Radius(dsRadiusSM),
		s.Justify(s.Start),
		s.Align(s.Center),
		s.Background(s.Transparent),
		s.Hover(s.Background(pal.elevated)),
		s.Pressed(s.Background(pal.borderSubtle)),
	)
	stylePopoverMenuItemDanger = s.Of(
		s.Width(s.Fill),
		s.Height(30),
		s.PaddingX(10),
		s.Radius(dsRadiusSM),
		s.Justify(s.Start),
		s.Align(s.Center),
		s.Background(s.Transparent),
		s.Hover(s.Background(pal.redBg)),
		s.Pressed(s.Background(pal.red.Alpha(0.24))),
	)
	stylePopoverMenuItemDimmed = s.Of(
		s.Width(s.Fill),
		s.Height(30),
		s.PaddingX(10),
		s.Radius(dsRadiusSM),
		s.Justify(s.Start),
		s.Align(s.Center),
		s.Background(s.Transparent),
	)

	styleComboboxInput = s.Of(
		s.Padding(6, 10),
		s.PaddingEnd(28),
		s.Radius(dsRadiusMD),
		s.Background(pal.surface),
		s.BorderWidth(1),
		s.BorderColor(pal.border),
		s.Hover(s.BorderColor(pal.textDim)),
		s.Focused(s.BorderColor(pal.accent)),
	)
	styleComboboxPanel = s.Of(
		s.Margin(4, 0, 0, 0),
		s.Padding(4),
		s.Radius(dsRadiusMD+2),
		s.Background(pal.card),
		s.BorderWidth(1),
		s.BorderColor(pal.border),
		s.Shadow(pal.dropdownShadow()),
	)
	styleComboboxItem = s.Of(
		s.PaddingX(10),
		s.PaddingY(6),
		s.Radius(dsRadiusMD),
		s.TextColor(pal.text),
		s.Checked(s.Background(pal.accent), s.TextColor(s.Palette.AccentText)),
	)
)

func tagPill[V ui.StringValue](label V, fg, bg s.Color) {
	ui.Row().Style(styleTagPill, s.Background(bg)).Children(func() {
		ui.Text(label).Style(styleTagPillText, s.TextColor(fg))
	})
}

func actionChip[L ui.StringValue, D ui.BoolValue](iconSVG *ui.SVG, label L, disabled D) ui.Element {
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

func subtleActionChip[L ui.StringValue, D ui.BoolValue](iconSVG *ui.SVG, label L, disabled D) ui.Element {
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

func compactSubtleActionChip[L ui.StringValue, D ui.BoolValue](iconSVG *ui.SVG, label L, disabled D) ui.Element {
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

func compactDangerActionChip[L ui.StringValue](iconSVG *ui.SVG, label L) ui.Element {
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

func dangerActionChip[L ui.StringValue, D ui.BoolValue](iconSVG *ui.SVG, label L, disabled D) ui.Element {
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

func primaryPillButton[L ui.StringValue, D ui.BoolValue](iconSVG *ui.SVG, label L, bg s.Color, disabled D) ui.Element {
	st := stylePrimaryPillAccent
	if bg != pal.accent {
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
		ui.Row().Style(s.Align(s.Center), s.Gap(dsSpaceSM)).Children(func() {
			if iconSVG != nil {
				ui.Icon(iconSVG).Style(s.Width(14), s.Height(14))
			}
			ui.Text(label).Style(s.FontSize(dsFontBody), s.FontWeight(s.Semibold))
		})
	})
}

func amberOutlineButton[L ui.StringValue, D ui.BoolValue](iconSVG *ui.SVG, label L, disabled D) ui.Element {
	btn := ui.ButtonBase().
		Disabled(disabled).
		DimDisabled(false).
		Style(styleAmberOutlineBtn)
	return btn.Children(func() {
		ui.Row().Style(s.Align(s.Center), s.Gap(dsSpaceSM)).Children(func() {
			if iconSVG != nil {
				ui.Icon(iconSVG).Style(s.Width(14), s.Height(14))
			}
			ui.Text(label).Style(s.FontSize(dsFontBody), s.FontWeight(s.Semibold), s.NoWrap(true))
		})
	})
}

type segmentedOption struct {
	Label       string
	LabelFn     func() string
	A11yLabel   string
	A11yLabelFn func() string
	ActiveColor s.Color
}

func segmentedOptionsFromStrings(labels []string) []segmentedOption {
	opts := make([]segmentedOption, len(labels))
	for i, lbl := range labels {
		opts[i] = segmentedOption{Label: lbl}
	}
	return opts
}

type segmentedStyle uint8

const (
	segmentedStandard segmentedStyle = iota
	segmentedCompact
	segmentedFullWidth
)

func renderSegmentedTrack(selected *ui.Signal[int], opts []segmentedOption, st segmentedStyle, onChange ...func()) ui.Element {
	if selected == nil || len(opts) == 0 {
		return ui.Element{}
	}

	parts := ui.SegmentedBase(selected)
	track := parts.Group

	trackAttr := styleSegTrackStandard
	itemAttr := styleSegItemStandard
	fontSize := dsFontBody
	if st == segmentedCompact {
		trackAttr = styleSegTrackCompact
		itemAttr = styleSegItemCompact
		fontSize = dsFontCaption
	}
	if st == segmentedFullWidth {
		trackAttr = s.Of(trackAttr, s.Width(s.Fill))
	}
	track.Style(trackAttr)
	if len(onChange) > 0 && onChange[0] != nil {
		track.OnChange(onChange[0])
	}

	track.Children(func() {
		for _, opt := range opts {
			opt := opt
			segStyle := itemAttr
			if st == segmentedFullWidth {
				segStyle = s.Of(segStyle, s.Grow(1), s.Basis(0), s.MinWidth(0))
			}
			if opt.ActiveColor.IsSet() {
				segStyle = s.Of(segStyle, s.Checked(s.TextColor(opt.ActiveColor)))
			}
			seg := parts.Segment().Style(segStyle)
			switch {
			case opt.A11yLabelFn != nil:
				seg.Label(opt.A11yLabelFn)
			case opt.A11yLabel != "":
				seg.Label(opt.A11yLabel)
			case opt.LabelFn != nil:
				seg.Label(opt.LabelFn)
			default:
				seg.Label(opt.Label)
			}
			seg.Children(func() {
				txtAttr := s.Of(s.FontSize(fontSize), s.FontWeight(s.Medium), s.SingleLine(true))
				if st == segmentedFullWidth {
					txtAttr = s.Of(txtAttr, s.Ellipsis("…"))
				}
				if opt.LabelFn != nil {
					ui.Text(opt.LabelFn).Style(txtAttr)
				} else {
					ui.Text(opt.Label).Style(txtAttr)
				}
			})
		}
	})
	return track
}

func segmentedControl(selected *ui.Signal[int], labels []string, onChange ...func()) ui.Element {
	return renderSegmentedTrack(selected, segmentedOptionsFromStrings(labels), segmentedStandard, onChange...)
}

func segmentedOptions(selected *ui.Signal[int], opts []segmentedOption, onChange ...func()) ui.Element {
	return renderSegmentedTrack(selected, opts, segmentedStandard, onChange...)
}

func compactSegmentedControl(selected *ui.Signal[int], labels []string, onChange ...func()) ui.Element {
	return renderSegmentedTrack(selected, segmentedOptionsFromStrings(labels), segmentedCompact, onChange...)
}

func compactSegmentedOptions(selected *ui.Signal[int], opts []segmentedOption, onChange ...func()) ui.Element {
	return renderSegmentedTrack(selected, opts, segmentedCompact, onChange...)
}

func fullWidthSegmentedOptions(selected *ui.Signal[int], opts []segmentedOption, onChange ...func()) ui.Element {
	return renderSegmentedTrack(selected, opts, segmentedFullWidth, onChange...)
}

func labeledInput[L ui.StringValue, P ui.StringValue](key string, label L, value *ui.Signal[string], placeholder P) *ui.TextInputElement {
	var inp *ui.TextInputElement
	ui.Column().Style(s.Gap(5)).Children(func() {
		ui.Text(label).Style(s.FontSize(12), s.FontWeight(s.Medium), s.TextColor(pal.text))
		inp = ui.TextInput(value).Placeholder(placeholder)
		inp.Key(key).Label(label)
	})
	return inp
}

type comboboxOption struct {
	Value string
	Label string
}

// comboboxField renders an editable text input with a dropdown list of preset candidates.
func comboboxField[L ui.StringValue, T ui.StringValue, P ui.StringValue](key string, label L, toggleLabel T, value *ui.Signal[string], inputRef *ui.Element, placeholder P, optionsFn func() []comboboxOption, onChoose func(string)) (container ui.Element, inp *ui.TextInputElement) {
	container = ui.Column().Children(func() {
		cb := ui.ComboboxBase(value)
		inp = cb.Input
		inp.Placeholder(placeholder)
		inp.Key(key).Label(label).Style(styleComboboxInput)
		if inputRef != nil {
			inp.Ref(inputRef)
		}

		filtered := ui.NewMemoFunc(func() []comboboxOption {
			options := optionsFn()
			if !cb.Filtering() {
				return options
			}
			q := strings.ToLower(strings.TrimSpace(cb.Filter()))
			if q == "" {
				return options
			}
			var starts, contains []comboboxOption
			for _, opt := range options {
				if opt.Value == "" {
					continue
				}
				lv := strings.ToLower(opt.Value)
				ll := strings.ToLower(opt.Label)
				switch {
				case strings.HasPrefix(lv, q) || strings.HasPrefix(ll, q):
					starts = append(starts, opt)
				case strings.Contains(lv, q) || strings.Contains(ll, q):
					contains = append(contains, opt)
				}
			}
			return append(starts, contains...)
		}, nil)

		cb.Popup(func(panel ui.Element) {
			panel.Style(styleComboboxPanel).Children(func() {
				ui.For(filtered, func(opt comboboxOption) string { return opt.Value + "\x00" + opt.Label }, func(opt comboboxOption) {
					item := cb.Item(opt.Value).Style(
						styleComboboxItem,
						s.Dynamic(func() s.Attr {
							if strings.TrimSpace(value.Get()) == opt.Value {
								return s.Background(pal.elevated)
							}
							return s.Attr{}
						}),
					)
					if onChoose != nil {
						item.OnClick(func() { onChoose(opt.Value) })
					}
					item.Children(func() {
						txtAttr := s.Of(s.FontSize(12), s.NoWrap(true))
						if opt.Value == "" {
							txtAttr = s.Of(txtAttr, s.TextColor(pal.textMuted))
						}
						ui.Text(opt.Label).Style(txtAttr)
					})
				})
			})
		})

		toggleBtn := ui.ButtonBase().
			Key(key + "-toggle").
			KeepFocus().
			Label(toggleLabel).
			Style(
				s.Position(s.Absolute),
				s.Top(0), s.Bottom(0), s.Right(2), s.Width(26),
				s.Align(s.Center), s.Justify(s.Center),
			).
			OnClick(func() {
				if cb.Open() {
					cb.SetOpen(false)
				} else {
					inp.Focus()
					cb.SetOpen(true)
				}
			})
		toggleBtn.Children(func() {
			ui.Icon(func() *ui.SVG {
				if cb.Open() {
					return iconChevronUp
				}
				return iconChevronDown
			}).Style(s.Width(12), s.Height(12), s.TextColor(pal.textMuted))
		})
	})
	return container, inp
}

func labeledCombobox[L ui.StringValue, T ui.StringValue, P ui.StringValue](key string, label L, toggleLabel T, value *ui.Signal[string], inputRef *ui.Element, placeholder P, optionsFn func() []comboboxOption, onChoose func(string)) *ui.TextInputElement {
	var inp *ui.TextInputElement
	ui.Column().Style(s.Gap(5)).Children(func() {
		ui.Text(label).Style(s.FontSize(12), s.FontWeight(s.Medium), s.TextColor(pal.text))
		_, inp = comboboxField(key, label, toggleLabel, value, inputRef, placeholder, optionsFn, onChoose)
	})
	return inp
}

func labeledTextArea[L ui.StringValue, P ui.StringValue](key string, label L, value *ui.Signal[string], placeholder P, minLines, maxLines int) *ui.TextAreaElement {
	var area *ui.TextAreaElement
	ui.Column().Style(s.Gap(5)).Children(func() {
		ui.Text(label).Style(s.FontSize(12), s.FontWeight(s.Medium), s.TextColor(pal.text))
		area = ui.TextArea(value).Lines(minLines, maxLines).Placeholder(placeholder)
		area.Key(key).Label(label)
	})
	return area
}

func switchRow[L ui.StringValue](key string, label L, value *ui.Signal[bool], onChange func()) {
	ui.Row().Style(s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(12)).Children(func() {
		ui.Text(label).Style(s.FontSize(12), s.TextColor(pal.text)).OnClick(func() {
			value.Set(!value.Peek())
			if onChange != nil {
				onChange()
			}
		})
		sw := ui.Switch(value, "").Key(key).Label(label)
		if onChange != nil {
			sw.OnChange(onChange)
		}
	})
}

func statusDot[C s.ColorValue](col C) {
	ui.Box().Style(styleStatusDot, s.Background(col))
}

func hollowStatusDot[C s.ColorValue](borderCol C) {
	ui.Box().Style(styleHollowStatusDot, s.BorderColor(borderCol))
}

func editorSectionCard(children func()) {
	dsCard(children)
}

func quietToolbarButton[L ui.StringValue](iconSVG *ui.SVG, label L, dimmed bool) ui.Element {
	st := styleQuietToolbarBtn
	iconCol := pal.textMuted
	if dimmed {
		st = styleQuietToolbarBtnDimmed
		iconCol = pal.textDim
	}
	btn := ui.ButtonBase().AccessDisabled(dimmed).Style(st)
	return btn.Children(func() {
		ui.Row().Style(s.Align(s.Center), s.Gap(5)).Children(func() {
			if iconSVG != nil {
				ui.Icon(iconSVG).Style(s.Width(13), s.Height(13), s.TextColor(iconCol))
			}
			ui.Text(label).Style(s.FontSize(dsFontBody), s.FontWeight(s.Medium), s.NoWrap(true))
		})
	})
}

func quietToolbarButtonReactive[V ui.SVGValue, L ui.StringValue](iconSVG V, label L, dimmed func() bool) ui.Element {
	btn := ui.ButtonBase()
	styles := []s.Attr{styleQuietToolbarBtn}
	if dimmed != nil {
		btn = btn.AccessDisabled(dimmed)
		styles = append(styles, s.TextColor(func() s.Color {
			if dimmed() {
				return pal.textDim
			}
			return pal.text
		}))
	}
	return btn.Style(styles...).Children(func() {
		ui.Row().Style(s.Align(s.Center), s.Gap(5)).Children(func() {
			iconEl := ui.Icon(iconSVG)
			if dimmed != nil {
				iconEl.Style(s.Width(13), s.Height(13), s.TextColor(func() s.Color {
					if dimmed() {
						return pal.textDim
					}
					return pal.textMuted
				}))
			} else {
				iconEl.Style(s.Width(13), s.Height(13), s.TextColor(pal.textMuted))
			}
			ui.Text(label).Style(s.FontSize(dsFontBody), s.FontWeight(s.Medium), s.NoWrap(true))
		})
	})
}

func quietToolbarIconButton[L ui.StringValue](iconSVG *ui.SVG, label L, active bool) ui.Element {
	st := styleQuietToolbarIconBtn
	if active {
		st = s.Of(st, s.Background(pal.cardHover), s.TextColor(pal.text))
	}
	return ui.ButtonBase().Label(label).Style(st).Children(func() {
		ui.Icon(iconSVG).Style(s.Width(15), s.Height(15))
	})
}

func quietToolbarIconButtonReactive[L ui.StringValue](iconSVG *ui.SVG, label L, active func() bool) ui.Element {
	return ui.ButtonBase().Label(label).Style(
		styleQuietToolbarIconBtn,
		s.Background(func() s.Color {
			if active() {
				return pal.cardHover
			}
			return pal.card
		}),
		s.TextColor(func() s.Color {
			if active() {
				return pal.text
			}
			return pal.textMuted
		}),
	).Children(func() {
		ui.Icon(iconSVG).Style(s.Width(15), s.Height(15))
	})
}

func quietRowIconButton[L ui.StringValue](iconSVG *ui.SVG, label L, dimmed, active bool) ui.Element {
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

func quietRowIconButtonReactive[V ui.SVGValue, L ui.StringValue](iconSVG V, label L, dimmed, active func() bool) ui.Element {
	btn := ui.ButtonBase().Label(label)
	if dimmed != nil {
		btn = btn.AccessDisabled(dimmed)
	}
	styles := []s.Attr{styleQuietRowIconBtn}
	if active != nil {
		styles = append(styles, s.Background(func() s.Color {
			if active() {
				return pal.elevated
			}
			return s.Transparent
		}))
	}
	if active != nil || dimmed != nil {
		styles = append(styles, s.TextColor(func() s.Color {
			if active != nil && active() {
				return pal.text
			}
			if dimmed != nil && dimmed() {
				return pal.textDim.Alpha(0.45)
			}
			return pal.textMuted
		}))
	}
	return btn.Style(styles...).Children(func() {
		ui.Icon(iconSVG).Style(s.Width(14), s.Height(14))
	})
}

func compactStripButton[L, T ui.StringValue](a11yLabel L, text T, fg s.Color) ui.Element {
	btn := ui.ButtonBase().Label(a11yLabel).Style(styleCompactStripBtn)
	return btn.Children(func() {
		ui.Text(text).Style(s.FontSize(dsFontCaption), s.FontWeight(s.Medium), s.TextColor(fg), s.NoWrap(true))
	})
}

func styleMenuPopoverPanel(panel ui.Element, width float32) {
	panel.Style(
		s.Direction(s.Vertical),
		s.Margin(dsSpaceXS, 0, 0, 0),
		s.Width(width),
		s.Padding(dsSpaceXS),
		s.Radius(dsRadiusLG),
		s.Background(pal.card),
		s.BorderWidth(1),
		s.BorderColor(pal.border),
		s.Shadow(pal.popoverShadow()),
	)
}

func popoverMenuItem[L ui.StringValue](label L, fg s.Color, dimmed, danger bool) ui.Element {
	textCol := fg
	st := stylePopoverMenuItem
	if dimmed {
		textCol = pal.textDim.Alpha(0.5)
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
		ui.Text(label).Style(s.FontSize(dsFontBody), s.FontWeight(s.Medium), s.TextColor(textCol), s.NoWrap(true))
	})
}

package uikit

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type Palette struct {
	Dark bool

	BG        s.Color
	SidebarBG s.Color
	Surface   s.Color
	Card      s.Color
	CardHover s.Color
	Elevated  s.Color
	DrawerBG  s.Color
	CodeBG    s.Color

	Border       s.Color
	BorderSubtle s.Color
	SwitchOff    s.Color

	Text      s.Color
	TextMuted s.Color
	TextDim   s.Color

	Accent        s.Color
	AccentHover   s.Color
	AccentPressed s.Color
	AccentBG      s.Color
	AccentText    s.Color

	Green     s.Color
	GreenBG   s.Color
	GreenText s.Color
	Amber     s.Color
	AmberBG   s.Color
	AmberText s.Color
	Red       s.Color
	RedBG     s.Color
	RedText   s.Color
	RedFill   s.Color

	// Adaptive derived colors (populated on Pal via s.LightDark).
	NavActive          s.Color
	CardBorderCol      s.Color
	SegTrackBG         s.Color
	SegActiveBG        s.Color
	SegHoverBG         s.Color
	CardShadowCol      s.Color
	PopoverShadowCol   s.Color
	DropdownShadowCol  s.Color
	ModalShadowCol     s.Color
	DrawerShadowCol    s.Color
	ModalBackdropCol   s.Color
	DrawerBackdropCol  s.Color
	DrawerModalBGCol   s.Color
	SegActiveShadowCol s.Color
}

var Light = Palette{
	Dark:               false,
	BG:                 s.RGB(242, 244, 248),
	SidebarBG:          s.RGB(242, 244, 248),
	Surface:            s.RGB(248, 250, 252),
	Card:               s.RGB(255, 255, 255),
	CardHover:          s.RGB(245, 247, 250),
	Elevated:           s.RGB(241, 243, 247),
	DrawerBG:           s.RGB(255, 255, 255),
	CodeBG:             s.RGB(242, 244, 248),
	Border:             s.RGB(209, 215, 224),
	BorderSubtle:       s.RGB(229, 233, 240),
	SwitchOff:          s.RGB(184, 191, 204),
	Text:               s.RGB(20, 24, 33),
	TextMuted:          s.RGB(76, 85, 101),
	TextDim:            s.RGB(100, 109, 124),
	Accent:             s.RGB(37, 99, 235),
	AccentHover:        s.RGB(29, 78, 216),
	AccentPressed:      s.RGB(30, 64, 175),
	AccentBG:           s.RGB(239, 246, 255),
	AccentText:         s.RGB(29, 78, 216),
	Green:              s.RGB(22, 163, 74),
	GreenBG:            s.RGB(240, 253, 244),
	GreenText:          s.RGB(21, 128, 61),
	Amber:              s.RGB(217, 119, 6),
	AmberBG:            s.RGB(255, 251, 235),
	AmberText:          s.RGB(180, 83, 9),
	Red:                s.RGB(220, 38, 38),
	RedBG:              s.RGB(254, 245, 245),
	RedText:            s.RGB(220, 38, 38),
	RedFill:            s.RGB(220, 38, 38),
	NavActive:          s.RGB(37, 99, 235),
	CardBorderCol:      s.RGB(229, 233, 240).Alpha(0.72),
	SegTrackBG:         s.RGB(241, 243, 247),
	SegActiveBG:        s.RGB(255, 255, 255),
	SegHoverBG:         s.RGBA(255, 255, 255, 0.55),
	CardShadowCol:      s.RGBA(15, 23, 42, 0.05),
	PopoverShadowCol:   s.RGBA(0, 0, 0, 0.18),
	DropdownShadowCol:  s.RGBA(0, 0, 0, 0.16),
	ModalShadowCol:     s.RGBA(0, 0, 0, 0.28),
	DrawerShadowCol:    s.RGBA(0, 0, 0, 0.30),
	ModalBackdropCol:   s.RGBA(0, 0, 0, 0.42),
	DrawerBackdropCol:  s.RGBA(0, 0, 0, 0.26),
	DrawerModalBGCol:   s.RGBA(0, 0, 0, 0.34),
	SegActiveShadowCol: s.RGBA(0, 0, 0, 0.08),
}

var Dark = Palette{
	Dark:               true,
	BG:                 s.RGB(11, 13, 19),
	SidebarBG:          s.RGB(11, 13, 19),
	Surface:            s.RGB(17, 20, 29),
	Card:               s.RGB(24, 28, 40),
	CardHover:          s.RGB(32, 38, 54),
	Elevated:           s.RGB(30, 35, 50),
	DrawerBG:           s.RGB(26, 31, 44),
	CodeBG:             s.RGB(14, 16, 24),
	Border:             s.RGB(48, 56, 78),
	BorderSubtle:       s.RGB(36, 42, 60),
	SwitchOff:          s.RGB(64, 78, 102),
	Text:               s.RGB(241, 245, 249),
	TextMuted:          s.RGB(158, 172, 193),
	TextDim:            s.RGB(132, 146, 169),
	Accent:             s.RGB(37, 99, 235),
	AccentHover:        s.RGB(59, 130, 246),
	AccentPressed:      s.RGB(29, 78, 216),
	AccentBG:           s.RGBA(59, 130, 246, 0.16),
	AccentText:         s.RGB(147, 197, 253),
	Green:              s.RGB(34, 197, 94),
	GreenBG:            s.RGBA(34, 197, 94, 0.16),
	GreenText:          s.RGB(34, 197, 94),
	Amber:              s.RGB(245, 158, 11),
	AmberBG:            s.RGBA(245, 158, 11, 0.16),
	AmberText:          s.RGB(245, 158, 11),
	Red:                s.RGB(248, 113, 113),
	RedBG:              s.RGBA(239, 68, 68, 0.16),
	RedText:            s.RGB(248, 113, 113),
	RedFill:            s.RGB(220, 38, 38),
	NavActive:          s.RGB(147, 197, 253),
	CardBorderCol:      s.RGB(36, 42, 60),
	SegTrackBG:         s.RGB(14, 16, 24),
	SegActiveBG:        s.RGB(30, 35, 50),
	SegHoverBG:         s.RGB(24, 28, 40),
	CardShadowCol:      s.Transparent,
	PopoverShadowCol:   s.RGBA(0, 0, 0, 0.52),
	DropdownShadowCol:  s.RGBA(0, 0, 0, 0.48),
	ModalShadowCol:     s.RGBA(0, 0, 0, 0.62),
	DrawerShadowCol:    s.RGBA(0, 0, 0, 0.58),
	ModalBackdropCol:   s.RGBA(0, 0, 0, 0.60),
	DrawerBackdropCol:  s.RGBA(0, 0, 0, 0.45),
	DrawerModalBGCol:   s.RGBA(0, 0, 0, 0.55),
	SegActiveShadowCol: s.RGBA(0, 0, 0, 0.28),
}

// Pal holds package-level s.LightDark tokens that automatically follow the
// window's light/dark theme at paint time without reactive bindings.
// Always define LightDark pairs once here (MyGo allows up to 224 pairs).
var Pal = Palette{
	BG:                 s.LightDark(Light.BG, Dark.BG),
	SidebarBG:          s.LightDark(Light.SidebarBG, Dark.SidebarBG),
	Surface:            s.LightDark(Light.Surface, Dark.Surface),
	Card:               s.LightDark(Light.Card, Dark.Card),
	CardHover:          s.LightDark(Light.CardHover, Dark.CardHover),
	Elevated:           s.LightDark(Light.Elevated, Dark.Elevated),
	DrawerBG:           s.LightDark(Light.DrawerBG, Dark.DrawerBG),
	CodeBG:             s.LightDark(Light.CodeBG, Dark.CodeBG),
	Border:             s.LightDark(Light.Border, Dark.Border),
	BorderSubtle:       s.LightDark(Light.BorderSubtle, Dark.BorderSubtle),
	SwitchOff:          s.LightDark(Light.SwitchOff, Dark.SwitchOff),
	Text:               s.LightDark(Light.Text, Dark.Text),
	TextMuted:          s.LightDark(Light.TextMuted, Dark.TextMuted),
	TextDim:            s.LightDark(Light.TextDim, Dark.TextDim),
	Accent:             s.LightDark(Light.Accent, Dark.Accent),
	AccentHover:        s.LightDark(Light.AccentHover, Dark.AccentHover),
	AccentPressed:      s.LightDark(Light.AccentPressed, Dark.AccentPressed),
	AccentBG:           s.LightDark(Light.AccentBG, Dark.AccentBG),
	AccentText:         s.LightDark(Light.AccentText, Dark.AccentText),
	Green:              s.LightDark(Light.Green, Dark.Green),
	GreenBG:            s.LightDark(Light.GreenBG, Dark.GreenBG),
	GreenText:          s.LightDark(Light.GreenText, Dark.GreenText),
	Amber:              s.LightDark(Light.Amber, Dark.Amber),
	AmberBG:            s.LightDark(Light.AmberBG, Dark.AmberBG),
	AmberText:          s.LightDark(Light.AmberText, Dark.AmberText),
	Red:                s.LightDark(Light.Red, Dark.Red),
	RedBG:              s.LightDark(Light.RedBG, Dark.RedBG),
	RedText:            s.LightDark(Light.RedText, Dark.RedText),
	RedFill:            s.LightDark(Light.RedFill, Dark.RedFill),
	NavActive:          s.LightDark(Light.NavActive, Dark.NavActive),
	CardBorderCol:      s.LightDark(Light.CardBorderCol, Dark.CardBorderCol),
	SegTrackBG:         s.LightDark(Light.SegTrackBG, Dark.SegTrackBG),
	SegActiveBG:        s.LightDark(Light.SegActiveBG, Dark.SegActiveBG),
	SegHoverBG:         s.LightDark(Light.SegHoverBG, Dark.SegHoverBG),
	CardShadowCol:      s.LightDark(Light.CardShadowCol, Dark.CardShadowCol),
	PopoverShadowCol:   s.LightDark(Light.PopoverShadowCol, Dark.PopoverShadowCol),
	DropdownShadowCol:  s.LightDark(Light.DropdownShadowCol, Dark.DropdownShadowCol),
	ModalShadowCol:     s.LightDark(Light.ModalShadowCol, Dark.ModalShadowCol),
	DrawerShadowCol:    s.LightDark(Light.DrawerShadowCol, Dark.DrawerShadowCol),
	ModalBackdropCol:   s.LightDark(Light.ModalBackdropCol, Dark.ModalBackdropCol),
	DrawerBackdropCol:  s.LightDark(Light.DrawerBackdropCol, Dark.DrawerBackdropCol),
	DrawerModalBGCol:   s.LightDark(Light.DrawerModalBGCol, Dark.DrawerModalBGCol),
	SegActiveShadowCol: s.LightDark(Light.SegActiveShadowCol, Dark.SegActiveShadowCol),
}

var (
	LightTheme = BuildTheme(false)
	DarkTheme  = BuildTheme(true)
)

func BuildTheme(dark bool) *ui.Theme {
	var t *ui.Theme
	p := Light
	if dark {
		t = ui.DarkTheme()
		p = Dark
	} else {
		t = ui.LightTheme()
	}
	p.ApplyToTheme(t)
	return t
}

func PaletteFor(t *ui.Theme) Palette {
	if t != nil && t.Dark {
		return Dark
	}
	return Light
}

// ApplyToTheme synchronizes MyGo's global ui.Theme tokens with this palette
// so all built-in widgets (TextInput, TextArea, Switch, Combobox, etc.) share
// the same visual language as custom palette-styled containers.
func (p Palette) ApplyToTheme(t *ui.Theme) {
	t.Background = p.Card
	t.Surface = p.Surface
	t.SurfaceHover = p.CardHover
	t.SurfacePressed = p.Elevated
	t.Border = p.Border
	t.Text = p.Text
	t.TextMuted = p.TextMuted
	t.Accent = p.Accent
	t.AccentHover = p.AccentHover
	t.AccentPressed = p.AccentPressed
	t.AccentText = s.RGB(255, 255, 255)
	t.Danger = p.RedFill
	t.Warning = p.Amber
	t.Success = p.Green
	if p.Dark {
		t.Focus = p.AccentHover.Alpha(0.65)
		t.Selection = p.AccentHover.Alpha(0.35)
		t.Inverse = Light.Card
		t.InverseText = Light.Text
	} else {
		t.Focus = p.Accent.Alpha(0.55)
		t.Selection = p.Accent.Alpha(0.22)
		t.Inverse = Dark.Card
		t.InverseText = Dark.Text
	}
	t.Radius = RadiusMD
	t.Spacing = SpaceXS
	t.FontSize = FontBody
}

func (p Palette) NavActiveColor() s.Color { return p.NavActive }
func (p Palette) CardBorder() s.Color     { return p.CardBorderCol }

func (p Palette) CardShadow() s.BoxShadow {
	return s.BoxShadow{X: 0, Y: 1, Blur: 4, Spread: 0, Color: p.CardShadowCol}
}

func (p Palette) PopoverShadow() s.BoxShadow {
	return s.BoxShadow{X: 0, Y: 10, Blur: 28, Spread: 0, Color: p.PopoverShadowCol}
}

func (p Palette) DropdownShadow() s.BoxShadow {
	return s.BoxShadow{X: 0, Y: 6, Blur: 20, Spread: 0, Color: p.DropdownShadowCol}
}

func (p Palette) ModalShadow() s.BoxShadow {
	return s.BoxShadow{X: 0, Y: 14, Blur: 40, Spread: 0, Color: p.ModalShadowCol}
}

func (p Palette) DrawerShadow() s.BoxShadow {
	return s.BoxShadow{X: 0, Y: 8, Blur: 36, Spread: 0, Color: p.DrawerShadowCol}
}

func (p Palette) ModalBackdrop() s.Color { return p.ModalBackdropCol }

func (p Palette) DrawerBackdrop(modal bool) s.Color {
	if modal {
		return p.DrawerModalBGCol
	}
	return p.DrawerBackdropCol
}

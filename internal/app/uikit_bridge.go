package app

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"naive-client/internal/uikit"
)

// Thin compatibility bridge forwarding legacy internal/app identifiers to internal/uikit.
// All color definitions, s.LightDark tokens, styles, and reusable UI widgets live exclusively
// in internal/uikit so the Go compiler enforces zero app/business coupling.

const (
	dsFontPageTitle    = uikit.FontPageTitle
	dsFontDialogTitle  = uikit.FontDialogTitle
	dsFontDrawerTitle  = uikit.FontDrawerTitle
	dsFontCardTitle    = uikit.FontCardTitle
	dsFontSectionTitle = uikit.FontSectionTitle
	dsFontLabel        = uikit.FontLabel
	dsFontBody         = uikit.FontBody
	dsFontCaption      = uikit.FontCaption
	dsFontMicro        = uikit.FontMicro

	dsLineHeightBody = uikit.LineHeightBody

	dsSpaceXS  = uikit.SpaceXS
	dsSpaceSM  = uikit.SpaceSM
	dsSpaceMD  = uikit.SpaceMD
	dsSpaceLG  = uikit.SpaceLG
	dsSpaceXL  = uikit.SpaceXL
	dsSpace2XL = uikit.Space2XL

	dsRadiusXS   = uikit.RadiusXS
	dsRadiusSM   = uikit.RadiusSM
	dsRadiusMD   = uikit.RadiusMD
	dsRadiusLG   = uikit.RadiusLG
	dsRadiusXL   = uikit.RadiusXL
	dsRadiusPill = uikit.RadiusPill

	dsHeightCompact   = uikit.HeightCompact
	dsHeightRowAction = uikit.HeightRowAction
	dsHeightControl   = uikit.HeightControl

	dsPageHeaderPadV = uikit.PageHeaderPadV
	dsPageHeaderPadH = uikit.PageHeaderPadH

	dsDrawerWidth        = uikit.DrawerWidth
	dsDrawerPadH         = uikit.DrawerPadH
	dsDrawerHeaderPadV   = uikit.DrawerHeaderPadV
	dsDrawerBodyPadTop   = uikit.DrawerBodyPadTop
	dsDrawerBodyGap      = uikit.DrawerBodyGap
	dsDrawerFooterPadTop = uikit.DrawerFooterPadTop
	dsDrawerFooterPadBot = uikit.DrawerFooterPadBot

	dsCardPad  = uikit.CardPad
	dsCardGap  = uikit.CardGap
	dsInsetPad = uikit.InsetPad
	dsInsetGap = uikit.InsetGap

	dsDetailBodyPadTop = uikit.DetailBodyPadTop
	dsDetailCardPad    = uikit.DetailCardPad
	dsDetailCardGap    = uikit.DetailCardGap
	dsDetailGroupGap   = uikit.DetailGroupGap
)

type palette struct {
	raw uikit.Palette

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

	segActiveShadowCol s.Color
}

func paletteFromUIKit(u uikit.Palette) palette {
	return palette{
		raw:           u,
		dark:          u.Dark,
		bg:            u.BG,
		sidebarBg:     u.SidebarBG,
		surface:       u.Surface,
		card:          u.Card,
		cardHover:     u.CardHover,
		elevated:      u.Elevated,
		drawerBg:      u.DrawerBG,
		codeBg:        u.CodeBG,
		border:        u.Border,
		borderSubtle:  u.BorderSubtle,
		switchOff:     u.SwitchOff,
		text:          u.Text,
		textMuted:     u.TextMuted,
		textDim:       u.TextDim,
		accent:        u.Accent,
		accentHover:   u.AccentHover,
		accentPressed: u.AccentPressed,
		accentBg:      u.AccentBG,
		accentText:    u.AccentText,
		green:         u.Green,
		greenBg:       u.GreenBG,
		greenText:     u.GreenText,
		amber:         u.Amber,
		amberBg:       u.AmberBG,
		amberText:     u.AmberText,
		red:                u.Red,
		redBg:              u.RedBG,
		redText:            u.RedText,
		redFill:            u.RedFill,
		segActiveShadowCol: u.SegActiveShadowCol,
	}
}

func (p palette) navActiveColor() s.Color          { return p.raw.NavActiveColor() }
func (p palette) cardBorder() s.Color              { return p.raw.CardBorder() }
func (p palette) cardShadow() s.BoxShadow          { return p.raw.CardShadow() }
func (p palette) popoverShadow() s.BoxShadow       { return p.raw.PopoverShadow() }
func (p palette) dropdownShadow() s.BoxShadow      { return p.raw.DropdownShadow() }
func (p palette) modalShadow() s.BoxShadow         { return p.raw.ModalShadow() }
func (p palette) drawerShadow() s.BoxShadow        { return p.raw.DrawerShadow() }
func (p palette) modalBackdrop() s.Color           { return p.raw.ModalBackdrop() }
func (p palette) drawerBackdrop(modal bool) s.Color { return p.raw.DrawerBackdrop(modal) }

var (
	lightPalette = paletteFromUIKit(uikit.Light)
	darkPalette  = paletteFromUIKit(uikit.Dark)
	pal          = paletteFromUIKit(uikit.Pal)

	appLightTheme = uikit.LightTheme
	appDarkTheme  = uikit.DarkTheme

	dsDrawerTransition = uikit.DrawerTransition

	styleDetailEyebrowDim    = uikit.StyleDetailEyebrowDim
	styleDetailEyebrowDot    = uikit.StyleDetailEyebrowDot
	styleDetailEyebrowStatus = uikit.StyleDetailEyebrowStatus
	styleHintText            = uikit.StyleHintText
	styleTagPill             = uikit.StyleTagPill
	styleTagPillText         = uikit.StyleTagPillText
)

func paletteFor(t *ui.Theme) palette {
	return paletteFromUIKit(uikit.PaletteFor(t))
}

type (
	dsDrawerSpec    = uikit.DrawerSpec
	segmentedOption = uikit.SegmentedOption
	comboboxOption  = uikit.ComboboxOption
)

var (
	dsPageHeader       = uikit.PageHeader
	dsHelpPopover      = uikit.HelpPopover
	dsModalDialog      = uikit.ModalDialog
	dsDrawerShell      = uikit.DrawerShell
	dsDrawerHeader     = uikit.DrawerHeader
	dsDrawerBody       = uikit.DrawerBody
	dsDrawerFooter     = uikit.DrawerFooter
	dsDrawerErrorBanner = uikit.DrawerErrorBanner
	dsCard             = uikit.Card
	editorSectionCard  = uikit.Card
	dsInsetBox         = uikit.InsetBox
	dsDetailBody       = uikit.DetailBody
	dsDetailCard       = uikit.DetailCard
	dsDetailKvGroup    = uikit.DetailKvGroup
	dsDetailInsetBlock = uikit.DetailInsetBlock

	segmentedControl          = uikit.SegmentedControl
	segmentedOptions          = uikit.SegmentedOptions
	compactSegmentedControl   = uikit.CompactSegmentedControl
	compactSegmentedOptions   = uikit.CompactSegmentedOptions
	fullWidthSegmentedOptions = uikit.FullWidthSegmentedOptions

	styleMenuPopoverPanel = uikit.StyleMenuPopoverPanel

	parseCommaOrLines   = uikit.ParseCommaOrLines
	addTag              = uikit.AddTag
	filterSuggestedTags = uikit.FilterSuggestedTags
)

func dsPageTitle[V ui.StringValue](title V)         { uikit.PageTitle(title) }
func dsSectionLabel[V ui.StringValue](text V)       { uikit.SectionLabel(text) }
func dsInsetTitle[V ui.StringValue](text V)         { uikit.InsetTitle(text) }
func dsFieldLabel[V ui.StringValue](text V)         { uikit.FieldLabel(text) }
func dsDetailSectionTitle[V ui.StringValue](text V) { uikit.DetailSectionTitle(text) }
func dsDetailSubTitle[V ui.StringValue](text V)     { uikit.DetailSubTitle(text) }

func dsHintText[V ui.StringValue, C s.ColorValue](text V, col C) { uikit.HintText(text, col) }
func dsSettingHeaderRow[T, D ui.StringValue](key string, title T, desc D, hasDesc bool, control func()) {
	uikit.SettingHeaderRow(key, title, desc, hasDesc, control)
}
func dsDetailHeaderEyebrow[T, S ui.StringValue, C s.ColorValue](title T, statusText S, statusCol C) {
	uikit.DetailHeaderEyebrow(title, statusText, statusCol)
}
func dsDetailKvRow[L, V ui.StringValue, C s.ColorValue](label L, value V, mono, tabular bool, valColor C, tip ...func() string) {
	uikit.DetailKvRow(label, value, mono, tabular, valColor, tip...)
}
func dsDetailMetricTile[L, V ui.StringValue, C s.ColorValue](label L, value V, valColor C, compactVal bool, tip ...func() string) {
	uikit.DetailMetricTile(label, value, valColor, compactVal, tip...)
}

func tagPill[V ui.StringValue](label V, fg, bg s.Color) { uikit.TagPill(label, fg, bg) }
func statusDot[C s.ColorValue](col C)                   { uikit.StatusDot(col) }
func hollowStatusDot[C s.ColorValue](borderCol C)       { uikit.HollowStatusDot(borderCol) }

func actionChip[L ui.StringValue, D ui.BoolValue](iconSVG *ui.SVG, label L, disabled D) ui.Element {
	return uikit.ActionChip(iconSVG, label, disabled)
}
func subtleActionChip[L ui.StringValue, D ui.BoolValue](iconSVG *ui.SVG, label L, disabled D) ui.Element {
	return uikit.SubtleActionChip(iconSVG, label, disabled)
}
func compactSubtleActionChip[L ui.StringValue, D ui.BoolValue](iconSVG *ui.SVG, label L, disabled D) ui.Element {
	return uikit.CompactSubtleActionChip(iconSVG, label, disabled)
}
func compactDangerActionChip[L ui.StringValue](iconSVG *ui.SVG, label L) ui.Element {
	return uikit.CompactDangerActionChip(iconSVG, label)
}
func dangerActionChip[L ui.StringValue, D ui.BoolValue](iconSVG *ui.SVG, label L, disabled D) ui.Element {
	return uikit.DangerActionChip(iconSVG, label, disabled)
}
func primaryPillButton[L ui.StringValue, D ui.BoolValue](iconSVG *ui.SVG, label L, bg s.Color, disabled D) ui.Element {
	return uikit.PrimaryPillButton(iconSVG, label, bg, disabled)
}
func amberOutlineButton[L ui.StringValue, D ui.BoolValue](iconSVG *ui.SVG, label L, disabled D) ui.Element {
	return uikit.AmberOutlineButton(iconSVG, label, disabled)
}
func quietToolbarButton[L ui.StringValue](iconSVG *ui.SVG, label L, dimmed bool) ui.Element {
	return uikit.QuietToolbarButton(iconSVG, label, dimmed)
}
func quietToolbarButtonReactive[V ui.SVGValue, L ui.StringValue](iconSVG V, label L, dimmed func() bool) ui.Element {
	return uikit.QuietToolbarButtonReactive(iconSVG, label, dimmed)
}
func quietToolbarIconButton[L ui.StringValue](iconSVG *ui.SVG, label L, active bool) ui.Element {
	return uikit.QuietToolbarIconButton(iconSVG, label, active)
}
func quietToolbarIconButtonReactive[L ui.StringValue](iconSVG *ui.SVG, label L, active func() bool) ui.Element {
	return uikit.QuietToolbarIconButtonReactive(iconSVG, label, active)
}
func quietRowIconButton[L ui.StringValue](iconSVG *ui.SVG, label L, dimmed, active bool) ui.Element {
	return uikit.QuietRowIconButton(iconSVG, label, dimmed, active)
}
func quietRowIconButtonReactive[V ui.SVGValue, L ui.StringValue](iconSVG V, label L, dimmed, active func() bool) ui.Element {
	return uikit.QuietRowIconButtonReactive(iconSVG, label, dimmed, active)
}
func compactStripButton[L, T ui.StringValue](a11yLabel L, text T, fg s.Color) ui.Element {
	return uikit.CompactStripButton(a11yLabel, text, fg)
}
func popoverMenuItem[L ui.StringValue](label L, fg s.Color, dimmed, danger bool) ui.Element {
	return uikit.PopoverMenuItem(label, fg, dimmed, danger)
}

func labeledInput[L ui.StringValue, P ui.StringValue](key string, label L, value *ui.Signal[string], placeholder P) *ui.TextInputElement {
	return uikit.LabeledInput(key, label, value, placeholder)
}
func comboboxField[L ui.StringValue, T ui.StringValue, P ui.StringValue](key string, label L, toggleLabel T, value *ui.Signal[string], placeholder P, optionsFn func() []comboboxOption, onChoose func(string)) (ui.Element, *ui.TextInputElement) {
	return uikit.ComboboxField(key, label, toggleLabel, value, placeholder, optionsFn, onChoose)
}
func labeledCombobox[L ui.StringValue, T ui.StringValue, P ui.StringValue](key string, label L, toggleLabel T, value *ui.Signal[string], placeholder P, optionsFn func() []comboboxOption, onChoose func(string)) *ui.TextInputElement {
	return uikit.LabeledCombobox(key, label, toggleLabel, value, placeholder, optionsFn, onChoose)
}
func labeledTextArea[L ui.StringValue, P ui.StringValue](key string, label L, value *ui.Signal[string], placeholder P, minLines, maxLines int) *ui.TextAreaElement {
	return uikit.LabeledTextArea(key, label, value, placeholder, minLines, maxLines)
}
func switchRow[L ui.StringValue](key string, label L, value *ui.Signal[bool], onChange func()) {
	uikit.SwitchRow(key, label, value, onChange)
}

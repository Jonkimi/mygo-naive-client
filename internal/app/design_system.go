package app

import (
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Design system typography, spacing, radius, control height, and drawer layout tokens.
// Keep visual rhythm consistent across pages, forms, cards, and slide-over drawers by
// referencing these tokens instead of scattering ad-hoc pixel literals.
const (
	// Typography scale (pt/px)
	dsFontPageTitle    float32 = 17
	dsFontDialogTitle  float32 = 16
	dsFontDrawerTitle  float32 = 15
	dsFontCardTitle    float32 = 14
	dsFontSectionTitle float32 = 13
	dsFontLabel        float32 = 12
	dsFontBody         float32 = 12
	dsFontCaption      float32 = 11
	dsFontMicro        float32 = 10

	dsLineHeightBody float32 = 1.35

	// Spacing scale (4px base grid)
	dsSpaceXS  float32 = 4
	dsSpaceSM  float32 = 6
	dsSpaceMD  float32 = 8
	dsSpaceLG  float32 = 12
	dsSpaceXL  float32 = 16
	dsSpace2XL float32 = 20

	// Corner radius scale
	dsRadiusXS   float32 = 4
	dsRadiusSM   float32 = 6
	dsRadiusMD   float32 = 8
	dsRadiusLG   float32 = 10
	dsRadiusXL   float32 = 12
	dsRadiusPill float32 = 999

	// Control height scale
	dsHeightCompact   float32 = 24
	dsHeightRowAction float32 = 28
	dsHeightControl   float32 = 32

	// Page header rhythm
	dsPageHeaderPadV float32 = 12
	dsPageHeaderPadH float32 = 18

	// Drawer & card layout rhythm
	dsDrawerWidth        float32 = 460
	dsDrawerPadH         float32 = 20
	dsDrawerHeaderPadV   float32 = 14
	dsDrawerBodyPadTop   float32 = 12
	dsDrawerBodyGap      float32 = 10
	dsDrawerFooterPadTop float32 = 12
	dsDrawerFooterPadBot float32 = 14

	dsCardPad  float32 = 12
	dsCardGap  float32 = 8
	dsInsetPad float32 = 10
	dsInsetGap float32 = 8

	// Read-only detail drawer rhythm (shared across node & rule detail drawers)
	dsDetailBodyPadTop float32 = 14
	dsDetailCardPad    float32 = 14
	dsDetailCardGap    float32 = 10
	dsDetailGroupGap   float32 = 8
)

var (
	dsDrawerTransition = &ui.Transition{
		Animation: ui.Animation{Duration: 200 * time.Millisecond, Ease: ui.EaseOut},
		Opacity:   true,
		Pose:      true,
	}

	stylePageHeader = s.Of(
		s.Padding(dsPageHeaderPadV, dsPageHeaderPadH, dsPageHeaderPadV, dsPageHeaderPadH),
		s.Align(s.Center),
		s.Justify(s.SpaceBetween),
		s.Gap(dsSpaceLG),
		s.Background(pal.surface),
		s.BorderWidth(0, 0, 1, 0),
		s.BorderColor(pal.borderSubtle),
	)
	stylePageTitle = s.Of(
		s.FontSize(dsFontPageTitle),
		s.FontWeight(s.Bold),
		s.TextColor(pal.text),
		s.NoWrap(true),
	)

	styleHelpPopoverPanel = s.Of(
		s.Direction(s.Vertical),
		s.Margin(dsSpaceSM, 0, 0, 0),
		s.Padding(dsCardPad),
		s.Gap(dsSpaceMD),
		s.Radius(dsRadiusLG),
		s.Background(pal.card),
		s.BorderWidth(1),
		s.BorderColor(pal.border),
		s.Shadow(pal.popoverShadow()),
	)

	styleModalPanel = s.Of(
		s.Direction(s.Vertical),
		s.Padding(dsSpace2XL),
		s.Gap(14),
		s.Radius(dsRadiusXL),
		s.Background(pal.card),
		s.BorderWidth(1),
		s.BorderColor(pal.border),
		s.Shadow(pal.modalShadow()),
	)

	styleDrawerBackdropBase = s.Of(
		s.Position(s.Absolute),
		s.Top(0), s.Left(0), s.Right(0), s.Bottom(0),
		s.Enter(s.Opacity(0)),
		s.Exit(s.Opacity(0)),
		ui.Animate(dsDrawerTransition),
	)
	styleDrawerPanel = s.Of(
		s.Position(s.Absolute),
		s.Top(0), s.Right(0), s.Bottom(0),
		s.Width(dsDrawerWidth),
		s.MaxWidth(s.Percent(100)),
		s.Background(pal.drawerBg),
		s.BorderWidth(0, 0, 0, 1),
		s.BorderColor(pal.border),
		s.Shadow(pal.drawerShadow()),
		s.Enter(s.X(dsDrawerWidth)),
		s.Exit(s.X(dsDrawerWidth)),
		ui.Animate(dsDrawerTransition),
	)
	styleDrawerHeader = s.Of(
		s.Align(s.Center),
		s.Justify(s.SpaceBetween),
		s.Gap(dsSpaceMD),
		s.Padding(dsDrawerHeaderPadV, dsDrawerPadH, dsDrawerHeaderPadV, dsDrawerPadH),
		s.BorderWidth(0, 0, 1, 0),
		s.BorderColor(pal.borderSubtle),
	)
	styleDrawerBody = s.Of(
		s.Grow(1),
		s.Width(s.Fill),
		s.Height(s.Fill),
		s.Background(pal.surface),
		s.Padding(dsDrawerBodyPadTop, dsDrawerPadH, dsDrawerPadH, dsDrawerPadH),
		s.Gap(dsDrawerBodyGap),
	)
	styleDetailBody = s.Of(
		styleDrawerBody,
		s.Padding(dsDetailBodyPadTop, dsDrawerPadH, dsDrawerPadH, dsDrawerPadH),
	)
	styleDrawerFooter = s.Of(
		s.Align(s.Center),
		s.Justify(s.SpaceBetween),
		s.Gap(dsSpaceMD),
		s.Padding(dsDrawerFooterPadTop, dsDrawerPadH, dsDrawerFooterPadBot, dsDrawerPadH),
		s.Background(pal.drawerBg),
		s.BorderWidth(1, 0, 0, 0),
		s.BorderColor(pal.borderSubtle),
	)

	styleCard = s.Of(
		s.Gap(dsCardGap),
		s.Padding(dsCardPad),
		s.Radius(dsRadiusLG),
		s.Background(pal.card),
		s.BorderWidth(1),
		s.BorderColor(pal.borderSubtle),
	)
	styleInsetBox = s.Of(
		s.Gap(dsInsetGap),
		s.Padding(dsInsetPad),
		s.Radius(dsRadiusMD),
		s.Background(pal.surface),
		s.BorderWidth(1),
		s.BorderColor(pal.borderSubtle),
	)
	styleSectionLabel = s.Of(
		s.FontSize(dsFontSectionTitle),
		s.FontWeight(s.Semibold),
		s.TextColor(pal.text),
	)
	styleInsetTitle = s.Of(
		s.FontSize(dsFontLabel),
		s.FontWeight(s.Semibold),
		s.TextColor(pal.text),
	)
	styleFieldLabel = s.Of(
		s.FontSize(dsFontLabel),
		s.FontWeight(s.Medium),
		s.TextColor(pal.text),
	)
	styleHintText = s.Of(
		s.FontSize(dsFontCaption),
		s.LineHeight(dsLineHeightBody),
	)

	styleDetailHeaderEyebrowRow = s.Of(
		s.Align(s.Center),
		s.Gap(dsSpaceSM),
	)
	styleDetailEyebrowDim = s.Of(
		s.FontSize(dsFontCaption),
		s.FontWeight(s.Semibold),
		s.TextColor(pal.textDim),
		s.NoWrap(true),
	)
	styleDetailEyebrowDot = s.Of(
		s.FontSize(dsFontCaption),
		s.TextColor(pal.textDim),
	)
	styleDetailEyebrowStatus = s.Of(
		s.FontSize(dsFontCaption),
		s.FontWeight(s.Semibold),
		s.NoWrap(true),
	)
	styleDetailCard = s.Of(
		s.Gap(dsDetailCardGap),
		s.Padding(dsDetailCardPad),
		s.Radius(dsRadiusLG),
		s.Background(pal.card),
		s.BorderWidth(1),
		s.BorderColor(pal.borderSubtle),
	)
	styleDetailSectionTitle = s.Of(
		s.FontSize(dsFontCaption),
		s.FontWeight(s.Semibold),
		s.TextColor(pal.textDim),
	)
	styleDetailSubTitle = s.Of(
		s.FontSize(dsFontCaption),
		s.FontWeight(s.Medium),
		s.TextColor(pal.textMuted),
	)
	styleDetailKvGroup = s.Gap(dsDetailGroupGap)
	styleDetailKvRow   = s.Of(
		s.Align(s.Center),
		s.Justify(s.SpaceBetween),
		s.Gap(dsSpaceLG),
	)
	styleDetailKvLabel = s.Of(
		s.FontSize(dsFontBody),
		s.TextColor(pal.textMuted),
		s.NoWrap(true),
		s.NoShrink(true),
	)
	styleDetailKvValue = s.Of(
		s.FontSize(dsFontBody),
		s.TextAlign(s.End),
		s.SingleLine(true),
		s.Ellipsis("…"),
		s.Shrink(1),
		s.MinWidth(0),
	)
	styleDetailKvValueMono = s.Of(
		styleDetailKvValue,
		s.Font("monospace"),
		s.FontSize(dsFontCaption),
	)
	styleDetailMetricTile = s.Of(
		s.Gap(dsSpaceXS),
		s.Padding(10, 12, 10, 12),
		s.Radius(dsRadiusMD),
		s.Background(pal.surface),
	)
	styleDetailInsetBlock = s.Of(
		s.Padding(10, 12, 10, 12),
		s.Radius(dsRadiusMD),
		s.Background(pal.codeBg),
		s.BorderWidth(1),
		s.BorderColor(pal.borderSubtle),
	)
)

// dsPageHeader renders the unified fixed top header bar across workbench pages.
func dsPageHeader(key string, wrap bool, left, right func()) {
	st := stylePageHeader
	if wrap {
		st = s.Of(st, s.Wrap(true))
	}
	ui.Row().Key(key).Style(st).Children(func() {
		if left != nil {
			left()
		}
		if right != nil {
			right()
		}
	})
}

// dsPageTitle renders the unified primary page heading inside dsPageHeader.
func dsPageTitle[V ui.StringValue](title V) {
	ui.Text(title).Style(stylePageTitle)
}

// dsHelpPopover renders a standardized anchored help popover for inline '?' and strategy help triggers.
func dsHelpPopover(anchor ui.Element, open *ui.Signal[bool], width float32, place ui.Placement, children func()) {
	ui.PopoverBase(anchor, open, func(panel ui.Element) {
		panel.Style(styleHelpPopoverPanel, s.Width(width)).Children(children)
	}, place)
}

// dsModalDialog renders a standardized centered modal dialog for focused import and destructive confirmations.
func dsModalDialog(key string, open *ui.Signal[bool], width float32, build func()) {
	ui.DialogBase(open, func(backdrop, panel ui.Element) {
		backdrop.Style(s.Background(pal.modalBackdrop()))
		panel.Key(key).Style(styleModalPanel, s.Width(width)).Children(build)
	})
}

// dsDrawerSpec configures a unified 460px right-edge slide-over drawer.
type dsDrawerSpec struct {
	BackdropKey string
	PanelKey    string
	Modal       bool
	OnDismiss   func()
}

// dsDrawerShell renders the standardized right-edge slide-over drawer backdrop, panel geometry,
// transition, border, shadow, and optional modal Escape handling.
func dsDrawerShell(spec dsDrawerSpec, build func()) {
	backdrop := ui.Box().
		Key(spec.BackdropKey).
		Style(styleDrawerBackdropBase, s.Background(pal.drawerBackdrop(spec.Modal)))
	if spec.OnDismiss != nil {
		backdrop.OnClick(spec.OnDismiss)
	}

	panel := ui.Column().
		Key(spec.PanelKey).
		Style(styleDrawerPanel)

	if spec.Modal {
		panel.Modal()
		if spec.OnDismiss != nil {
			panel.OverlayShortcut(0, ui.KeyEscape, spec.OnDismiss)
		}
	}

	panel.Children(build)
}

// dsDrawerHeader renders the standardized drawer header bar with bottom hairline border.
func dsDrawerHeader(left, right func()) {
	ui.Row().Style(styleDrawerHeader).Children(func() {
		if left != nil {
			left()
		}
		if right != nil {
			right()
		}
	})
}

// dsDrawerBody renders the standardized scrollable drawer content region.
func dsDrawerBody(key string, scroll *ui.ScrollState, children func()) ui.Element {
	sc := ui.ScrollView().Key(key).Style(styleDrawerBody)
	if scroll != nil {
		sc.TrackScroll(scroll)
	}
	return sc.Children(children)
}

// dsDrawerFooter renders the standardized sticky drawer footer bar.
func dsDrawerFooter(left, right func()) {
	ui.Row().Style(styleDrawerFooter).Children(func() {
		if left != nil {
			// Always mount a persistent left wrapper so conditional ui.Show children
			// inside left never collapse SpaceBetween and pull right actions to the left.
			ui.Row().Style(s.Align(s.Center)).Children(left)
		} else {
			ui.Box()
		}
		if right != nil {
			right()
		}
	})
}

// dsDrawerErrorBanner renders a consistent inline error alert inside drawers with a copy button.
func dsDrawerErrorBanner(rowKey, copyBtnKey string, errText func() string, copyLabel, copyTooltip func() string, onCopy func()) {
	ui.Show(func() bool { return errText() != "" }, func() {
		ui.Box().Style(s.Padding(dsSpaceLG, dsDrawerPadH, 0, dsDrawerPadH)).Children(func() {
			ui.Row().Key(rowKey).Style(
				s.Align(s.Center),
				s.Justify(s.SpaceBetween),
				s.Gap(dsSpaceMD),
				s.PaddingX(dsSpaceLG),
				s.PaddingY(dsSpaceMD),
				s.Radius(dsRadiusMD),
				s.Background(pal.redBg),
				s.BorderWidth(1),
				s.BorderColor(pal.red.Alpha(0.24)),
			).Children(func() {
				ui.Text(errText).Style(
					s.FontSize(dsFontBody),
					s.FontWeight(s.Medium),
					s.TextColor(pal.redText),
					s.LineHeight(dsLineHeightBody),
					s.Grow(1),
				)
				btnCopy := ui.ButtonBase().
					Key(copyBtnKey).
					Label(copyBtnKey).
					Tooltip(copyTooltip).
					Style(
						s.Padding(2, 6, 2, 6),
						s.Radius(dsRadiusXS),
						s.Background(pal.card),
						s.BorderWidth(1),
						s.BorderColor(pal.borderSubtle),
					)
				if onCopy != nil {
					btnCopy.OnClick(onCopy)
				}
				btnCopy.Children(func() {
					ui.Text(copyLabel).Style(s.FontSize(dsFontMicro), s.TextColor(pal.textDim))
				})
			})
		})
	})
}

// dsCard renders a primary form or detail card container.
func dsCard(children func()) {
	ui.Column().Style(styleCard).Children(children)
}

// dsInsetBox renders a secondary nested surface inside a card (e.g., policy bar, picker box).
func dsInsetBox(key string, children func()) {
	box := ui.Column().Style(styleInsetBox)
	if key != "" {
		box.Key(key)
	}
	box.Children(children)
}

// dsSectionLabel renders a card section heading using the unified typography scale.
func dsSectionLabel[V ui.StringValue](text V) {
	ui.Text(text).Style(styleSectionLabel)
}

// dsInsetTitle renders a nested setting or inset-box heading one step below dsSectionLabel.
func dsInsetTitle[V ui.StringValue](text V) {
	ui.Text(text).Style(styleInsetTitle)
}

// dsFieldLabel renders a form field label using the unified typography scale.
func dsFieldLabel[V ui.StringValue](text V) {
	ui.Text(text).Style(styleFieldLabel)
}

// dsHintText renders secondary helper or warning text with unified caption line-height.
func dsHintText[V ui.StringValue, C s.ColorValue](text V, col C) {
	ui.Text(text).Style(styleHintText, s.TextColor(col))
}

// dsSettingHeaderRow renders a standardized setting row with a title + right-aligned control on row 1
// and an optional full-width description underneath.
func dsSettingHeaderRow[T, D ui.StringValue](key string, title T, desc D, hasDesc bool, control func()) {
	col := ui.Column().Style(s.Gap(dsSpaceXS))
	if key != "" {
		col.Key(key)
	}
	col.Children(func() {
		ui.Row().Style(s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(10)).Children(func() {
			ui.Text(title).Style(styleInsetTitle, s.Grow(1), s.MinWidth(0))
			if control != nil {
				ui.Row().Style(s.NoShrink(true)).Children(control)
			}
		})
		if hasDesc {
			dsHintText(desc, pal.textMuted)
		}
	})
}

// dsDetailBody renders the standardized scrollable body for read-only detail drawers.
func dsDetailBody(key string, scroll *ui.ScrollState, children func()) ui.Element {
	sc := ui.ScrollView().Key(key).Style(styleDetailBody)
	if scroll != nil {
		sc.TrackScroll(scroll)
	}
	return sc.Children(children)
}

// dsDetailHeaderEyebrow renders the compact eyebrow status line ("Title · Status") in detail drawer headers.
func dsDetailHeaderEyebrow[T, S ui.StringValue, C s.ColorValue](title T, statusText S, statusCol C) {
	ui.Row().Style(styleDetailHeaderEyebrowRow).Children(func() {
		ui.Text(title).Style(styleDetailEyebrowDim)
		ui.Text("·").Style(styleDetailEyebrowDot)
		ui.Text(statusText).Style(styleDetailEyebrowStatus, s.TextColor(statusCol))
	})
}

// dsDetailCard renders a light, well-spaced section card inside detail drawers.
func dsDetailCard(children func()) {
	ui.Column().Style(styleDetailCard).Children(children)
}

// dsDetailSectionTitle renders a restrained card group heading in detail drawers.
func dsDetailSectionTitle[V ui.StringValue](text V) {
	ui.Text(text).Style(styleDetailSectionTitle)
}

// dsDetailSubTitle renders a subordinate sub-group heading inside a detail card.
func dsDetailSubTitle[V ui.StringValue](text V) {
	ui.Text(text).Style(styleDetailSubTitle)
}

// dsDetailKvGroup groups key-value rows inside a detail card with consistent vertical rhythm.
func dsDetailKvGroup(children func()) {
	ui.Column().Style(styleDetailKvGroup).Children(children)
}

// dsDetailKvRow renders a two-column key-value metadata row inside detail drawers.
func dsDetailKvRow[L, V ui.StringValue, C s.ColorValue](label L, value V, mono, tabular bool, valColor C, tip ...func() string) {
	ui.Row().Style(styleDetailKvRow).Children(func() {
		ui.Text(label).Style(styleDetailKvLabel)
		base := styleDetailKvValue
		if mono {
			base = styleDetailKvValueMono
		} else {
			base = s.Of(base, s.FontWeight(s.Regular))
		}
		if tabular {
			base = s.Of(base, s.FontFeatures("tnum"))
		}
		v := ui.Text(value).Style(base, s.TextColor(valColor))
		if len(tip) > 0 && tip[0] != nil {
			v.Tooltip(tip[0])
		}
	})
}

// dsDetailMetricTile renders a compact telemetry metric cell inside detail drawers.
func dsDetailMetricTile[L, V ui.StringValue, C s.ColorValue](label L, value V, valColor C, compactVal bool, tip ...func() string) {
	tile := ui.Column().Style(styleDetailMetricTile)
	if len(tip) > 0 && tip[0] != nil {
		tile.Tooltip(tip[0])
	}
	tile.Children(func() {
		ui.Text(label).Style(s.FontSize(dsFontCaption), s.TextColor(pal.textDim), s.SingleLine(true), s.Ellipsis("…"))
		size := dsFontCardTitle
		weight := s.Semibold
		if compactVal {
			size = dsFontBody
			weight = s.Medium
		}
		ui.Text(value).Style(
			s.FontSize(size),
			s.FontWeight(weight),
			s.FontFeatures("tnum"),
			s.TextColor(valColor),
			s.SingleLine(true),
			s.Ellipsis("…"),
		)
	})
}

// dsDetailInsetBlock renders a subtle code/URI preview inset block inside detail drawers.
func dsDetailInsetBlock(gap float32, children func()) {
	ui.Column().Style(styleDetailInsetBlock, s.Gap(gap)).Children(children)
}

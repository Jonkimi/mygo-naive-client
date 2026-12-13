package uikit

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

var (
	stylePageHeader = s.Of(
		s.Padding(PageHeaderPadV, PageHeaderPadH, PageHeaderPadV, PageHeaderPadH),
		s.Align(s.Center),
		s.Justify(s.SpaceBetween),
		s.Gap(SpaceLG),
		s.Background(Pal.Surface),
		s.BorderWidth(0, 0, 1, 0),
		s.BorderColor(Pal.BorderSubtle),
	)
	stylePageTitle = s.Of(
		s.FontSize(FontPageTitle),
		s.FontWeight(s.Bold),
		s.TextColor(Pal.Text),
		s.NoWrap(true),
	)

	styleHelpPopoverPanel = s.Of(
		s.Direction(s.Vertical),
		s.Margin(SpaceSM, 0, 0, 0),
		s.Padding(CardPad),
		s.Gap(SpaceMD),
		s.Radius(RadiusLG),
		s.Background(Pal.Card),
		s.BorderWidth(1),
		s.BorderColor(Pal.Border),
		s.Shadow(Pal.PopoverShadow()),
	)

	styleModalPanel = s.Of(
		s.Direction(s.Vertical),
		s.Padding(Space2XL),
		s.Gap(14),
		s.Radius(RadiusXL),
		s.Background(Pal.Card),
		s.BorderWidth(1),
		s.BorderColor(Pal.Border),
		s.Shadow(Pal.ModalShadow()),
	)

	styleDrawerBackdropBase = s.Of(
		s.Position(s.Absolute),
		s.Top(0), s.Left(0), s.Right(0), s.Bottom(0),
		s.Enter(s.Opacity(0)),
		s.Exit(s.Opacity(0)),
		ui.Animate(DrawerTransition),
	)
	styleDrawerPanel = s.Of(
		s.Position(s.Absolute),
		s.Top(0), s.Right(0), s.Bottom(0),
		s.Width(DrawerWidth),
		s.MaxWidth(s.Percent(100)),
		s.Background(Pal.DrawerBG),
		s.BorderWidth(0, 0, 0, 1),
		s.BorderColor(Pal.Border),
		s.Shadow(Pal.DrawerShadow()),
		s.Enter(s.X(DrawerWidth)),
		s.Exit(s.X(DrawerWidth)),
		ui.Animate(DrawerTransition),
	)
	styleDrawerHeader = s.Of(
		s.Align(s.Center),
		s.Justify(s.SpaceBetween),
		s.Gap(SpaceMD),
		s.Padding(DrawerHeaderPadV, DrawerPadH, DrawerHeaderPadV, DrawerPadH),
		s.BorderWidth(0, 0, 1, 0),
		s.BorderColor(Pal.BorderSubtle),
	)
	styleDrawerBody = s.Of(
		s.Grow(1),
		s.Width(s.Fill),
		s.Height(s.Fill),
		s.Background(Pal.Surface),
		s.Padding(DrawerBodyPadTop, DrawerPadH, DrawerPadH, DrawerPadH),
		s.Gap(DrawerBodyGap),
	)
	styleDetailBody = s.Of(
		styleDrawerBody,
		s.Padding(DetailBodyPadTop, DrawerPadH, DrawerPadH, DrawerPadH),
	)
	styleDrawerFooter = s.Of(
		s.Align(s.Center),
		s.Justify(s.SpaceBetween),
		s.Gap(SpaceMD),
		s.Padding(DrawerFooterPadTop, DrawerPadH, DrawerFooterPadBot, DrawerPadH),
		s.Background(Pal.DrawerBG),
		s.BorderWidth(1, 0, 0, 0),
		s.BorderColor(Pal.BorderSubtle),
	)

	styleCard = s.Of(
		s.Gap(CardGap),
		s.Padding(CardPad),
		s.Radius(RadiusLG),
		s.Background(Pal.Card),
		s.BorderWidth(1),
		s.BorderColor(Pal.BorderSubtle),
	)
	styleInsetBox = s.Of(
		s.Gap(InsetGap),
		s.Padding(InsetPad),
		s.Radius(RadiusMD),
		s.Background(Pal.Surface),
		s.BorderWidth(1),
		s.BorderColor(Pal.BorderSubtle),
	)
	styleSectionLabel = s.Of(
		s.FontSize(FontSectionTitle),
		s.FontWeight(s.Semibold),
		s.TextColor(Pal.Text),
	)
	styleInsetTitle = s.Of(
		s.FontSize(FontLabel),
		s.FontWeight(s.Semibold),
		s.TextColor(Pal.Text),
	)
	styleFieldLabel = s.Of(
		s.FontSize(FontLabel),
		s.FontWeight(s.Medium),
		s.TextColor(Pal.Text),
	)
	StyleHintText = s.Of(
		s.FontSize(FontCaption),
		s.LineHeight(LineHeightBody),
	)

	styleDetailHeaderEyebrowRow = s.Of(
		s.Align(s.Center),
		s.Gap(SpaceSM),
	)
	styleDetailCard = s.Of(
		s.Gap(DetailCardGap),
		s.Padding(DetailCardPad),
		s.Radius(RadiusLG),
		s.Background(Pal.Card),
		s.BorderWidth(1),
		s.BorderColor(Pal.BorderSubtle),
	)
	styleDetailSectionTitle = s.Of(
		s.FontSize(FontCaption),
		s.FontWeight(s.Semibold),
		s.TextColor(Pal.TextDim),
	)
	styleDetailSubTitle = s.Of(
		s.FontSize(FontCaption),
		s.FontWeight(s.Medium),
		s.TextColor(Pal.TextMuted),
	)
	styleDetailKvGroup = s.Gap(DetailGroupGap)
	styleDetailKvRow   = s.Of(
		s.Align(s.Center),
		s.Justify(s.SpaceBetween),
		s.Gap(SpaceLG),
	)
	styleDetailKvLabel = s.Of(
		s.FontSize(FontBody),
		s.TextColor(Pal.TextMuted),
		s.NoWrap(true),
		s.NoShrink(true),
	)
	styleDetailKvValue = s.Of(
		s.FontSize(FontBody),
		s.TextAlign(s.End),
		s.SingleLine(true),
		s.Ellipsis("…"),
		s.Shrink(1),
		s.MinWidth(0),
	)
	styleDetailKvValueMono = s.Of(
		styleDetailKvValue,
		s.Font("monospace"),
		s.FontSize(FontCaption),
	)
	styleDetailMetricTile = s.Of(
		s.Gap(SpaceXS),
		s.Padding(10, 12, 10, 12),
		s.Radius(RadiusMD),
		s.Background(Pal.Surface),
	)
	styleDetailInsetBlock = s.Of(
		s.Padding(10, 12, 10, 12),
		s.Radius(RadiusMD),
		s.Background(Pal.CodeBG),
		s.BorderWidth(1),
		s.BorderColor(Pal.BorderSubtle),
	)

	StyleTagPill = s.Of(
		s.Align(s.Center),
		s.NoShrink(true),
		s.PaddingX(SpaceMD),
		s.PaddingY(3),
		s.Radius(RadiusSM),
	)
	StyleTagPillText = s.Of(
		s.FontSize(FontCaption),
		s.FontWeight(s.Medium),
	)
	styleStatusDot = s.Of(
		s.Width(7),
		s.Height(7),
		s.Radius(RadiusPill),
		s.NoShrink(true),
	)
	styleHollowStatusDot = s.Of(
		s.Width(7),
		s.Height(7),
		s.Radius(RadiusPill),
		s.BorderWidth(1.5),
		s.NoShrink(true),
	)
)

func TagPill[V ui.StringValue](label V, fg, bg s.Color) {
	ui.Row().Style(StyleTagPill, s.Background(bg)).Children(func() {
		ui.Text(label).Style(StyleTagPillText, s.TextColor(fg))
	})
}

func StatusDot[C s.ColorValue](col C) {
	ui.Box().Style(styleStatusDot, s.Background(col))
}

func HollowStatusDot[C s.ColorValue](borderCol C) {
	ui.Box().Style(styleHollowStatusDot, s.BorderColor(borderCol))
}

// PageHeader renders the unified fixed top header bar across workbench pages.
func PageHeader(key string, wrap bool, left, right func()) {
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

// PageTitle renders the unified primary page heading inside PageHeader.
func PageTitle[V ui.StringValue](title V) {
	ui.Text(title).Style(stylePageTitle)
}

// HelpPopover renders a standardized anchored help popover for inline '?' and strategy help triggers.
func HelpPopover(anchor ui.Element, open *ui.Signal[bool], width float32, place ui.Placement, children func()) {
	ui.PopoverBase(anchor, open, func(panel ui.Element) {
		panel.Style(styleHelpPopoverPanel, s.Width(width)).Children(children)
	}, place)
}

// ModalDialog renders a standardized centered modal dialog for focused import and destructive confirmations.
func ModalDialog(key string, open *ui.Signal[bool], width float32, build func()) {
	ui.DialogBase(open, func(backdrop, panel ui.Element) {
		backdrop.Style(s.Background(Pal.ModalBackdrop()))
		panel.Key(key).Style(styleModalPanel, s.Width(width)).Children(build)
	})
}

// DrawerSpec configures a unified 460px right-edge slide-over drawer.
type DrawerSpec struct {
	BackdropKey string
	PanelKey    string
	Modal       bool
	OnDismiss   func()
}

// DrawerShell renders the standardized right-edge slide-over drawer backdrop, panel geometry,
// transition, border, shadow, and optional modal Escape handling.
func DrawerShell(spec DrawerSpec, build func()) {
	backdrop := ui.Box().
		Key(spec.BackdropKey).
		Style(styleDrawerBackdropBase, s.Background(Pal.DrawerBackdrop(spec.Modal)))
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

// DrawerHeader renders the standardized drawer header bar with bottom hairline border.
func DrawerHeader(left, right func()) {
	ui.Row().Style(styleDrawerHeader).Children(func() {
		if left != nil {
			left()
		}
		if right != nil {
			right()
		}
	})
}

// DrawerBody renders the standardized scrollable drawer content region.
func DrawerBody(key string, scroll *ui.ScrollState, children func()) ui.Element {
	sc := ui.ScrollView().Key(key).Style(styleDrawerBody)
	if scroll != nil {
		sc.TrackScroll(scroll)
	}
	return sc.Children(children)
}

// DrawerFooter renders the standardized sticky drawer footer bar.
func DrawerFooter(left, right func()) {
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

// DrawerErrorBanner renders a consistent inline error alert inside drawers with a copy button.
func DrawerErrorBanner(rowKey, copyBtnKey string, errText func() string, copyLabel, copyTooltip func() string, onCopy func()) {
	ui.Show(func() bool { return errText() != "" }, func() {
		ui.Box().Style(s.Padding(SpaceLG, DrawerPadH, 0, DrawerPadH)).Children(func() {
			ui.Row().Key(rowKey).Style(
				s.Align(s.Center),
				s.Justify(s.SpaceBetween),
				s.Gap(SpaceMD),
				s.PaddingX(SpaceLG),
				s.PaddingY(SpaceMD),
				s.Radius(RadiusMD),
				s.Background(Pal.RedBG),
				s.BorderWidth(1),
				s.BorderColor(Pal.Red.Alpha(0.24)),
			).Children(func() {
				ui.Text(errText).Style(
					s.FontSize(FontBody),
					s.FontWeight(s.Medium),
					s.TextColor(Pal.RedText),
					s.LineHeight(LineHeightBody),
					s.Grow(1),
				)
				btnCopy := ui.ButtonBase().
					Key(copyBtnKey).
					Label(copyBtnKey).
					Tooltip(copyTooltip).
					Style(
						s.Padding(2, 6, 2, 6),
						s.Radius(RadiusXS),
						s.Background(Pal.Card),
						s.BorderWidth(1),
						s.BorderColor(Pal.BorderSubtle),
					)
				if onCopy != nil {
					btnCopy.OnClick(onCopy)
				}
				btnCopy.Children(func() {
					ui.Text(copyLabel).Style(s.FontSize(FontMicro), s.TextColor(Pal.TextDim))
				})
			})
		})
	})
}

// Card renders a primary form or detail card container.
func Card(children func()) {
	ui.Column().Style(styleCard).Children(children)
}

// InsetBox renders a secondary nested surface inside a card (e.g., policy bar, picker box).
func InsetBox(key string, children func()) {
	box := ui.Column().Style(styleInsetBox)
	if key != "" {
		box.Key(key)
	}
	box.Children(children)
}

// SectionLabel renders a card section heading using the unified typography scale.
func SectionLabel[V ui.StringValue](text V) {
	ui.Text(text).Style(styleSectionLabel)
}

// InsetTitle renders a nested setting or inset-box heading one step below SectionLabel.
func InsetTitle[V ui.StringValue](text V) {
	ui.Text(text).Style(styleInsetTitle)
}

// FieldLabel renders a form field label using the unified typography scale.
func FieldLabel[V ui.StringValue](text V) {
	ui.Text(text).Style(styleFieldLabel)
}

// HintText renders secondary helper or warning text with unified caption line-height.
func HintText[V ui.StringValue, C s.ColorValue](text V, col C) {
	ui.Text(text).Style(StyleHintText, s.TextColor(col))
}

// SettingHeaderRow renders a standardized setting row with a title + right-aligned control on row 1
// and an optional full-width description underneath.
func SettingHeaderRow[T, D ui.StringValue](key string, title T, desc D, hasDesc bool, control func()) {
	col := ui.Column().Style(s.Gap(SpaceXS))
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
			HintText(desc, Pal.TextMuted)
		}
	})
}

// DetailBody renders the standardized scrollable body for read-only detail drawers.
func DetailBody(key string, scroll *ui.ScrollState, children func()) ui.Element {
	sc := ui.ScrollView().Key(key).Style(styleDetailBody)
	if scroll != nil {
		sc.TrackScroll(scroll)
	}
	return sc.Children(children)
}

// DetailHeaderEyebrow renders the compact eyebrow status line ("Title · Status") in detail drawer headers.
func DetailHeaderEyebrow[T, S ui.StringValue, C s.ColorValue](title T, statusText S, statusCol C) {
	ui.Row().Style(styleDetailHeaderEyebrowRow).Children(func() {
		ui.Text(title).Style(StyleDetailEyebrowDim)
		ui.Text("·").Style(StyleDetailEyebrowDot)
		ui.Text(statusText).Style(StyleDetailEyebrowStatus, s.TextColor(statusCol))
	})
}

// DetailCard renders a light, well-spaced section card inside detail drawers.
func DetailCard(children func()) {
	ui.Column().Style(styleDetailCard).Children(children)
}

// DetailSectionTitle renders a restrained card group heading in detail drawers.
func DetailSectionTitle[V ui.StringValue](text V) {
	ui.Text(text).Style(styleDetailSectionTitle)
}

// DetailSubTitle renders a subordinate sub-group heading inside a detail card.
func DetailSubTitle[V ui.StringValue](text V) {
	ui.Text(text).Style(styleDetailSubTitle)
}

// DetailKvGroup groups key-value rows inside a detail card with consistent vertical rhythm.
func DetailKvGroup(children func()) {
	ui.Column().Style(styleDetailKvGroup).Children(children)
}

// DetailKvRow renders a two-column key-value metadata row inside detail drawers.
func DetailKvRow[L, V ui.StringValue, C s.ColorValue](label L, value V, mono, tabular bool, valColor C, tip ...func() string) {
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

// DetailMetricTile renders a compact telemetry metric cell inside detail drawers.
func DetailMetricTile[L, V ui.StringValue, C s.ColorValue](label L, value V, valColor C, compactVal bool, tip ...func() string) {
	tile := ui.Column().Style(styleDetailMetricTile)
	if len(tip) > 0 && tip[0] != nil {
		tile.Tooltip(tip[0])
	}
	tile.Children(func() {
		ui.Text(label).Style(s.FontSize(FontCaption), s.TextColor(Pal.TextDim), s.SingleLine(true), s.Ellipsis("…"))
		size := FontCardTitle
		weight := s.Semibold
		if compactVal {
			size = FontBody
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

// DetailInsetBlock renders a subtle code/URI preview inset block inside detail drawers.
func DetailInsetBlock(gap float32, children func()) {
	ui.Column().Style(styleDetailInsetBlock, s.Gap(gap)).Children(children)
}

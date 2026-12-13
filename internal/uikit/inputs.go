package uikit

import (
	"slices"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

var (
	styleSegTrackStandard = s.Of(
		s.Align(s.Stretch),
		s.Padding(3),
		s.Gap(3),
		s.Radius(RadiusMD),
		s.Background(Pal.SegTrackBG),
	)
	styleSegTrackCompact = s.Of(
		s.Align(s.Stretch),
		s.Padding(2),
		s.Gap(2),
		s.Radius(RadiusSM),
		s.Background(Pal.SegTrackBG),
	)
	styleSegItemBase = s.Of(
		s.Align(s.Center),
		s.Justify(s.Center),
		s.TextColor(Pal.TextMuted),
		s.Hover(s.Background(Pal.SegHoverBG), s.TextColor(Pal.Text)),
		s.Pressed(s.Background(Pal.BorderSubtle), s.TextColor(Pal.Text)),
		s.Checked(
			s.Background(Pal.SegActiveBG),
			s.TextColor(Pal.Text),
			s.Shadow(s.BoxShadow{X: 0, Y: 1, Blur: 2, Spread: 0, Color: Pal.SegActiveShadowCol}),
		),
	)
	styleSegItemStandard = s.Of(
		styleSegItemBase,
		s.Padding(5, 10, 5, 10),
		s.Radius(RadiusSM),
	)
	styleSegItemCompact = s.Of(
		styleSegItemBase,
		s.Padding(3.5, SpaceMD, 3.5, SpaceMD),
		s.Radius(RadiusXS),
	)

	styleComboboxInput = s.Of(
		s.Padding(6, 10),
		s.PaddingEnd(28),
		s.Radius(RadiusMD),
		s.Background(Pal.Surface),
		s.BorderWidth(1),
		s.BorderColor(Pal.Border),
		s.Hover(s.BorderColor(Pal.TextDim)),
		s.Focused(s.BorderColor(Pal.Accent)),
	)
	styleComboboxPanel = s.Of(
		s.Margin(4, 0, 0, 0),
		s.Padding(4),
		s.Radius(RadiusMD+2),
		s.Background(Pal.Card),
		s.BorderWidth(1),
		s.BorderColor(Pal.Border),
		s.Shadow(Pal.DropdownShadow()),
	)
	styleComboboxItemSelected = s.Background(Pal.Elevated)
	styleComboboxItem         = s.Of(
		s.PaddingX(10),
		s.PaddingY(6),
		s.Radius(RadiusMD),
		s.TextColor(Pal.Text),
		s.Checked(s.Background(Pal.Accent), s.TextColor(s.Palette.AccentText)),
	)
)

type SegmentedOption struct {
	Label       string
	LabelFn     func() string
	A11yLabel   string
	A11yLabelFn func() string
	ActiveColor s.Color
}

func segmentedOptionsFromStrings(labels []string) []SegmentedOption {
	opts := make([]SegmentedOption, len(labels))
	for i, lbl := range labels {
		opts[i] = SegmentedOption{Label: lbl}
	}
	return opts
}

type segmentedStyle uint8

const (
	segmentedStandard segmentedStyle = iota
	segmentedCompact
	segmentedFullWidth
)

func renderSegmentedTrack(selected *ui.Signal[int], opts []SegmentedOption, st segmentedStyle, onChange ...func()) ui.Element {
	if selected == nil || len(opts) == 0 {
		return ui.Element{}
	}

	parts := ui.SegmentedBase(selected)
	track := parts.Group

	trackAttr := styleSegTrackStandard
	itemAttr := styleSegItemStandard
	fontSize := FontBody
	if st == segmentedCompact {
		trackAttr = styleSegTrackCompact
		itemAttr = styleSegItemCompact
		fontSize = FontCaption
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
				txtAttr := s.Of(s.FontSize(fontSize), s.FontWeight(s.Medium), s.SingleLine(true), s.TextAlign(s.Center))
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

func SegmentedControl(selected *ui.Signal[int], labels []string, onChange ...func()) ui.Element {
	return renderSegmentedTrack(selected, segmentedOptionsFromStrings(labels), segmentedStandard, onChange...)
}

func SegmentedOptions(selected *ui.Signal[int], opts []SegmentedOption, onChange ...func()) ui.Element {
	return renderSegmentedTrack(selected, opts, segmentedStandard, onChange...)
}

func CompactSegmentedControl(selected *ui.Signal[int], labels []string, onChange ...func()) ui.Element {
	return renderSegmentedTrack(selected, segmentedOptionsFromStrings(labels), segmentedCompact, onChange...)
}

func CompactSegmentedOptions(selected *ui.Signal[int], opts []SegmentedOption, onChange ...func()) ui.Element {
	return renderSegmentedTrack(selected, opts, segmentedCompact, onChange...)
}

func FullWidthSegmentedOptions(selected *ui.Signal[int], opts []SegmentedOption, onChange ...func()) ui.Element {
	return renderSegmentedTrack(selected, opts, segmentedFullWidth, onChange...)
}

func LabeledInput[L ui.StringValue, P ui.StringValue](key string, label L, value *ui.Signal[string], placeholder P) *ui.TextInputElement {
	var inp *ui.TextInputElement
	ui.Column().Style(s.Gap(5)).Children(func() {
		FieldLabel(label)
		inp = ui.TextInput(value).Placeholder(placeholder)
		inp.Key(key).Label(label)
	})
	return inp
}

type ComboboxOption struct {
	Value string
	Label string
}

// ComboboxField renders an editable text input with a dropdown list of preset candidates.
func ComboboxField[L ui.StringValue, T ui.StringValue, P ui.StringValue](key string, label L, toggleLabel T, value *ui.Signal[string], placeholder P, optionsFn func() []ComboboxOption, onChoose func(string)) (container ui.Element, inp *ui.TextInputElement) {
	container = ui.Column().Children(func() {
		cb := ui.ComboboxBase(value)
		inp = cb.Input
		inp.Placeholder(placeholder)
		inp.Key(key).Label(label).Style(styleComboboxInput)

		filtered := ui.NewMemoFunc(func() []ComboboxOption {
			options := optionsFn()
			if !cb.Filtering() {
				return options
			}
			q := strings.ToLower(strings.TrimSpace(cb.Filter()))
			if q == "" {
				return options
			}
			var starts, contains []ComboboxOption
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
		}, slices.Equal)

		cb.Popup(func(panel ui.Element) {
			panel.Style(styleComboboxPanel).Children(func() {
				ui.For(filtered, func(opt ComboboxOption) string { return opt.Value + "\x00" + opt.Label }, func(opt ComboboxOption) {
					item := cb.Item(opt.Value).Style(
						styleComboboxItem,
						s.When(func() bool { return strings.TrimSpace(value.Get()) == opt.Value }, styleComboboxItemSelected),
					)
					if onChoose != nil {
						item.OnClick(func() { onChoose(opt.Value) })
					}
					item.Children(func() {
						txtAttr := s.Of(s.FontSize(12), s.NoWrap(true))
						if opt.Value == "" {
							txtAttr = s.Of(txtAttr, s.TextColor(Pal.TextMuted))
						}
						ui.Text(opt.Label).Style(txtAttr)
					})
				})
			})
		})

		toggleBtn := ui.ButtonBase().
			Key(key+"-toggle").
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
					return IconChevronUp
				}
				return IconChevronDown
			}).Style(s.Width(12), s.Height(12), s.TextColor(Pal.TextMuted))
		})
	})
	return container, inp
}

func LabeledCombobox[L ui.StringValue, T ui.StringValue, P ui.StringValue](key string, label L, toggleLabel T, value *ui.Signal[string], placeholder P, optionsFn func() []ComboboxOption, onChoose func(string)) *ui.TextInputElement {
	var inp *ui.TextInputElement
	ui.Column().Style(s.Gap(5)).Children(func() {
		FieldLabel(label)
		_, inp = ComboboxField(key, label, toggleLabel, value, placeholder, optionsFn, onChoose)
	})
	return inp
}

func LabeledTextArea[L ui.StringValue, P ui.StringValue](key string, label L, value *ui.Signal[string], placeholder P, minLines, maxLines int) *ui.TextAreaElement {
	var area *ui.TextAreaElement
	ui.Column().Style(s.Gap(5)).Children(func() {
		FieldLabel(label)
		area = ui.TextArea(value).Lines(minLines, maxLines).Placeholder(placeholder)
		area.Key(key).Label(label)
	})
	return area
}

func SwitchRow[L ui.StringValue](key string, label L, value *ui.Signal[bool], onChange func()) {
	ui.Row().Style(s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(12)).Children(func() {
		ui.Text(label).Style(s.FontSize(12), s.TextColor(Pal.Text)).OnClick(func() {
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

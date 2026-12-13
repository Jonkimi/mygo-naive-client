package app

import (
	"fmt"
	"slices"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

var (
	styleChipsFieldRoot = s.Gap(dsSpaceSM)
	styleChipsBoxBase   = s.Of(
		s.Align(s.Center), s.Gap(dsSpaceSM), s.Wrap(true),
		s.Padding(dsSpaceSM, dsSpaceMD, dsSpaceSM, dsSpaceMD),
		s.Radius(dsRadiusSM), s.BorderWidth(1),
	)
	styleChipsBoxDisabled = s.Of(
		s.Background(pal.elevated.Alpha(0.4)),
		s.BorderColor(pal.borderSubtle.Alpha(0.4)),
		s.Opacity(0.65),
		s.Cursor(s.CursorDefault),
	)
	styleChipsBoxNormal = s.Of(
		s.Background(pal.surface),
		s.BorderColor(pal.borderSubtle),
		s.Opacity(1),
		s.Cursor(s.CursorText),
	)
	styleChipsBoxFocused = s.Of(
		s.Background(pal.surface),
		s.BorderColor(pal.accent),
		s.Opacity(1),
		s.Cursor(s.CursorText),
	)
	styleChipsPill = s.Of(
		s.Align(s.Center), s.Gap(4),
		s.PaddingX(6), s.PaddingY(2), s.Radius(4),
		s.Background(pal.elevated), s.BorderWidth(1), s.BorderColor(pal.borderSubtle),
		s.Cursor(s.CursorDefault),
	)
	styleChipsPillText  = s.Of(s.FontSize(11), s.FontWeight(s.Medium), s.TextColor(pal.text))
	styleChipsDeleteBtn = s.Of(
		s.Radius(999), s.PaddingX(2), s.Background(s.Transparent),
		s.Hover(s.Background(pal.borderSubtle)),
		s.Cursor(s.CursorDefault),
	)
	styleChipsDeleteGlyph = s.Of(s.FontSize(11), s.FontWeight(s.Bold), s.TextColor(pal.textDim))
	styleChipsInlineInput = s.Of(
		s.MinHeight(22), s.Height(22), s.Padding(2, 4), s.Radius(dsRadiusXS),
		s.FontSize(dsFontBody), s.Grow(1), s.MinWidth(100),
		s.Background(s.Transparent), s.BorderWidth(0), s.BorderColor(s.Transparent),
		s.Cursor(s.CursorText),
	)
	styleChipsSugRow = s.Of(s.Align(s.Center), s.Gap(6), s.Wrap(true))
	styleChipsSugBtn = s.Of(
		s.Radius(4), s.PaddingX(6), s.PaddingY(2),
		s.Background(pal.elevated),
		s.Hover(s.Background(pal.accentBg)),
	)
	styleChipsSugText = s.Of(s.FontSize(11), s.TextColor(pal.accentText))
)

type chipsTagInputProps struct {
	Key                 string
	Label               func() string
	Tags                *ui.Signal[[]string]
	Query               *ui.Signal[string]
	Placeholder         func() string
	DisabledPlaceholder func() string
	Disabled            func() bool
	Suggestions         func() []string
	MaxSuggestions      int
	OnTagsChange        func([]string)
	OnQueryChange       func(string)
}

func parseCommaOrLines(text string) []string {
	var out []string
	repl := strings.ReplaceAll(text, "\n", ",")
	repl = strings.ReplaceAll(repl, "，", ",")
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

// chipsTagInput is a standalone MyGo 1.0 retained component for editing a
// *ui.Signal[[]string] of tags with inline chips, keyboard commit/backspace,
// container click-to-focus, and fuzzy quick-pick suggestions.
func chipsTagInput(p chipsTagInputProps) ui.Element {
	query := p.Query
	if query == nil {
		query = ui.NewSignal("")
	}
	maxSug := p.MaxSuggestions
	if maxSug <= 0 {
		maxSug = 7
	}

	focused := ui.NewSignal(false)

	disabledMemo := ui.NewMemo(func() bool {
		return p.Disabled != nil && p.Disabled()
	})
	countMemo := ui.NewMemo(func() int {
		return len(p.Tags.Get())
	})
	knownMemo := ui.NewMemoFunc(func() []string {
		if p.Suggestions == nil {
			return nil
		}
		return p.Suggestions()
	}, slices.Equal)
	suggestionsMemo := ui.NewMemoFunc(func() []string {
		if disabledMemo.Get() {
			return nil
		}
		return filterSuggestedTags(knownMemo.Get(), p.Tags.Get(), query.Get(), maxSug)
	}, slices.Equal)

	setTags := func(next []string) {
		if slices.Equal(p.Tags.Peek(), next) {
			return
		}
		p.Tags.Set(next)
		if p.OnTagsChange != nil {
			p.OnTagsChange(slices.Clone(next))
		}
	}
	setQuery := func(q string) {
		query.Set(q)
		if p.OnQueryChange != nil {
			p.OnQueryChange(q)
		}
	}
	addTags := func(raws []string) {
		next := slices.Clone(p.Tags.Peek())
		for _, r := range raws {
			addTag(&next, r)
		}
		setTags(next)
	}
	removeTag := func(target string) {
		cur := p.Tags.Peek()
		var next []string
		for _, elem := range cur {
			if elem != target {
				next = append(next, elem)
			}
		}
		setTags(next)
	}
	commitQuery := func() {
		if disabledMemo.Peek() {
			return
		}
		q := strings.TrimSpace(query.Peek())
		if q == "" {
			return
		}
		addTags(parseCommaOrLines(q))
		setQuery("")
	}

	var inp *ui.TextInputElement

	return ui.Column().BaseStyle(styleChipsFieldRoot).Children(func() {
		// Label row with tag count badge
		ui.Row().Style(s.Align(s.Center), s.Gap(dsSpaceSM)).Children(func() {
			dsFieldLabel(p.Label)
			ui.Show(func() bool { return countMemo.Get() > 0 }, func() {
				tagPill(func() string { return fmt.Sprintf("%d", countMemo.Get()) }, pal.accentText, pal.accentBg)
			})
		})

		// Container box mimicking a unified chip-input field
		ui.Row().Key(p.Key+"-container").
			Style(
				styleChipsBoxBase,
				s.Dynamic(func() s.Attr {
					if disabledMemo.Get() {
						return styleChipsBoxDisabled
					}
					if focused.Get() {
						return styleChipsBoxFocused
					}
					return styleChipsBoxNormal
				}),
			).
			OnClick(func() {
				if !disabledMemo.Peek() && inp != nil {
					inp.Focus()
				}
			}).
			Children(func() {
				// Render existing tags as chips
				ui.For(p.Tags, func(t string) string { return t }, func(tagVal string) {
					ui.Row().Key(fmt.Sprintf("%s-pill-%s", p.Key, tagVal)).Style(styleChipsPill).Children(func() {
						ui.Text(tagVal).Style(styleChipsPillText)
						ui.Show(func() bool { return !disabledMemo.Get() }, func() {
							ui.ButtonBase().
								Key(fmt.Sprintf("%s-del-%s", p.Key, tagVal)).
								Label("del-tag-"+tagVal).
								Style(styleChipsDeleteBtn).
								OnClick(func() { removeTag(tagVal) }).
								Children(func() {
									ui.Text("×").Style(styleChipsDeleteGlyph)
								})
						})
					})
				})

				// Inline text input to type and add new tags
				inp = ui.TextInput(query).
					Placeholder(func() string {
						if disabledMemo.Get() && p.DisabledPlaceholder != nil {
							return p.DisabledPlaceholder()
						}
						if p.Placeholder != nil {
							return p.Placeholder()
						}
						return ""
					}).
					ReadOnly(disabledMemo.Get).
					OnSubmit(commitQuery).
					OnTextKey(func(k ui.TextKey) bool {
						if disabledMemo.Peek() {
							return false
						}
						if k.Key == ui.KeyBackspace && k.Mods == 0 && k.Text() == "" {
							cur := p.Tags.Peek()
							if len(cur) > 0 {
								setTags(slices.Clone(cur[:len(cur)-1]))
								return true
							}
						}
						return false
					})
				inp.Key(p.Key+"-input").
					Label(p.Label).
					Disabled(disabledMemo.Get).
					FocusRing(false).
					Style(styleChipsInlineInput).
					OnFocus(func(in bool) {
						focused.Set(in)
					}).
					OnChange(func() {
						q := query.Peek()
						if p.OnQueryChange != nil {
							p.OnQueryChange(q)
						}
						if !disabledMemo.Peek() && (strings.Contains(q, ",") || strings.Contains(q, "，") || strings.Contains(q, "\n")) {
							addTags(parseCommaOrLines(q))
							setQuery("")
						}
					})
			})

		// Quick-pick suggestion chips
		ui.Show(func() bool { return !disabledMemo.Get() && len(suggestionsMemo.Get()) > 0 }, func() {
			ui.Row().Style(styleChipsSugRow).Children(func() {
				ui.For(suggestionsMemo, func(sug string) string { return sug }, func(sugTag string) {
					ui.ButtonBase().
						Key(fmt.Sprintf("%s-sug-%s", p.Key, sugTag)).
						Style(styleChipsSugBtn).
						OnClick(func() {
							addTags([]string{sugTag})
							setQuery("")
						}).
						Children(func() {
							ui.Text("+ "+sugTag).Style(styleChipsSugText)
						})
				})
			})
		})
	})
}

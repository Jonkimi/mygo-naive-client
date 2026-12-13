package uikit

import (
	"math"
	"slices"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func assertGraphHealthy(t *testing.T, tt *ui.Tester) {
	t.Helper()
	if got := tt.Untracked(); len(got) > 0 {
		t.Fatalf("unexpected untracked signal reads: %v", got)
	}
	if got := tt.OwnedWrites(); len(got) > 0 {
		t.Fatalf("unexpected owned signal writes: %v", got)
	}
	if got := tt.StoreWrites(); len(got) > 0 {
		t.Fatalf("unexpected store writes outside setter: %v", got)
	}
	if got := tt.StaticEffects(); len(got) > 0 {
		t.Fatalf("unexpected static effects: %v", got)
	}
}

func srgbChannelLinear(v uint8) float64 {
	c := float64(v) / 255.0
	if c <= 0.03928 {
		return c / 12.92
	}
	return math.Pow((c+0.055)/1.055, 2.4)
}

func relativeLuminance(col s.Color) float64 {
	return 0.2126*srgbChannelLinear(col.R) +
		0.7152*srgbChannelLinear(col.G) +
		0.0722*srgbChannelLinear(col.B)
}

func blendOverOpaque(fg, bg s.Color) s.Color {
	if fg.A >= 255 {
		return fg
	}
	a := float64(fg.A) / 255.0
	return s.RGB(
		uint8(math.Round(float64(fg.R)*a+float64(bg.R)*(1-a))),
		uint8(math.Round(float64(fg.G)*a+float64(bg.G)*(1-a))),
		uint8(math.Round(float64(fg.B)*a+float64(bg.B)*(1-a))),
	)
}

func contrastRatio(fg, bg s.Color) float64 {
	l1 := relativeLuminance(blendOverOpaque(fg, bg))
	l2 := relativeLuminance(bg)
	if l1 < l2 {
		l1, l2 = l2, l1
	}
	return (l1 + 0.05) / (l2 + 0.05)
}

// Light and dark palette foreground/background pairs must meet WCAG AA (>= 4.5:1).
func TestPalette_WCAGContrastAA(t *testing.T) {
	white := s.RGB(255, 255, 255)
	palettes := []struct {
		name string
		p    Palette
	}{
		{"light", Light},
		{"dark", Dark},
	}

	for _, tc := range palettes {
		p := tc.p
		if p.Red != p.RedText {
			t.Errorf("%s palette Red (%v) != RedText (%v)", tc.name, p.Red, p.RedText)
		}
		if p.Dark {
			if p.Green != p.GreenText {
				t.Errorf("dark palette Green (%v) != GreenText (%v)", p.Green, p.GreenText)
			}
			if p.Amber != p.AmberText {
				t.Errorf("dark palette Amber (%v) != AmberText (%v)", p.Amber, p.AmberText)
			}
		}
		pairs := []struct {
			label string
			fg    s.Color
			bg    s.Color
		}{
			{"text on card", p.Text, p.Card},
			{"text on surface", p.Text, p.Surface},
			{"textMuted on card", p.TextMuted, p.Card},
			{"textMuted on surface", p.TextMuted, p.Surface},
			{"textMuted on elevated", p.TextMuted, p.Elevated},
			{"textDim on card", p.TextDim, p.Card},
			{"textDim on surface", p.TextDim, p.Surface},
			{"textDim on elevated", p.TextDim, p.Elevated},
			{"textDim on sidebarBg", p.TextDim, p.SidebarBG},
			{"white on accent", white, p.Accent},
			{"white on redFill", white, p.RedFill},
			{"accentText on accentBg(card)", p.AccentText, blendOverOpaque(p.AccentBG, p.Card)},
			{"accentText on elevated", p.AccentText, p.Elevated},
			{"greenText on card", p.GreenText, p.Card},
			{"greenText on greenBg(card)", p.GreenText, blendOverOpaque(p.GreenBG, p.Card)},
			{"amberText on card", p.AmberText, p.Card},
			{"amberText on amberBg(card)", p.AmberText, blendOverOpaque(p.AmberBG, p.Card)},
			{"redText on card", p.RedText, p.Card},
			{"redText on redBg(card)", p.RedText, blendOverOpaque(p.RedBG, p.Card)},
		}
		for _, pair := range pairs {
			ratio := contrastRatio(pair.fg, pair.bg)
			if ratio < 4.5 {
				t.Errorf("%s palette %q contrast %.2f:1 is below WCAG AA 4.5:1", tc.name, pair.label, ratio)
			}
		}
	}
}

// Adaptive LightDark palette tokens must resolve to their exact Light and Dark counterparts.
func TestPalette_LightDarkResolution(t *testing.T) {
	if got := LightTheme.Resolve(Pal.Surface); got != Light.Surface {
		t.Fatalf("light surface resolve mismatch: got %+v want %+v", got, Light.Surface)
	}
	if got := DarkTheme.Resolve(Pal.Surface); got != Dark.Surface {
		t.Fatalf("dark surface resolve mismatch: got %+v want %+v", got, Dark.Surface)
	}
	if got := LightTheme.Resolve(Pal.CardBorder()); got != Light.CardBorder() {
		t.Fatalf("light cardBorder resolve mismatch: got %+v want %+v", got, Light.CardBorder())
	}
	if got := DarkTheme.Resolve(Pal.CardBorder()); got != Dark.CardBorder() {
		t.Fatalf("dark cardBorder resolve mismatch: got %+v want %+v", got, Dark.CardBorder())
	}
}

// Hard-disabled ActionChip must block clicks and remove focusability.
func TestActionChip_DisabledBlocksClicks(t *testing.T) {
	var clicks int
	tt := ui.NewTester(func() {
		ActionChip(nil, "Locked", true).Key("hard-disabled-chip").OnClick(func() {
			clicks++
		})
	}, 400, 120)
	t.Cleanup(tt.Close)
	tt.Frame()

	if node, ok := tt.AccessByRole(ui.RoleButton, "Locked"); !ok || !node.Disabled || node.Focusable {
		t.Fatalf("expected Disabled=true Focusable=false, got ok=%v node=%+v", ok, node)
	}
	_ = tt.Click("Locked")
	tt.Frame()
	if clicks != 0 {
		t.Fatalf("expected disabled ActionChip to block clicks, got %d", clicks)
	}
	assertGraphHealthy(t, tt)
}

// ChipsTagInput must support keyboard commit/backspace, comma splitting, suggestions, disabled state, and stay graph-healthy without app dependencies.
func TestChipsTagInput_Standalone(t *testing.T) {
	tags := ui.NewSignalFunc([]string{"HK"}, slices.Equal)
	disabled := ui.NewSignal(false)
	known := ui.NewSignalFunc([]string{"HK", "AI", "Media"}, slices.Equal)

	tt := ui.NewTester(func() {
		ui.Column().Children(func() {
			ChipsTagInput(ChipsTagInputProps{
				Key:                 "standalone-tags",
				Label:               func() string { return "Tags" },
				Tags:                tags,
				Placeholder:         func() string { return "Add tag" },
				DisabledPlaceholder: func() string { return "Unavailable" },
				Disabled:            disabled.Get,
				Suggestions:         known.Get,
			})
		})
	}, 420, 260)
	t.Cleanup(tt.Close)
	tt.Frame()

	if err := tt.Click("Tags"); err != nil {
		t.Fatalf("click 'Tags': %v", err)
	}
	tt.Type("#US,jp，")
	tt.Frame()
	if !slices.Equal(tags.Peek(), []string{"HK", "US", "jp"}) {
		t.Fatalf("expected [HK US jp] after comma splitting, got %v", tags.Peek())
	}

	tt.Type("gaming")
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if !slices.Equal(tags.Peek(), []string{"HK", "US", "jp", "gaming"}) {
		t.Fatalf("expected [HK US jp gaming] after Enter, got %v", tags.Peek())
	}

	tt.Key(0, ui.KeyBackspace)
	tt.Frame()
	if !slices.Equal(tags.Peek(), []string{"HK", "US", "jp"}) {
		t.Fatalf("expected Backspace on empty input to remove last tag, got %v", tags.Peek())
	}

	if err := tt.Click("+ AI"); err != nil {
		t.Fatalf("click '+ AI': %v", err)
	}
	tt.Frame()
	if !slices.Equal(tags.Peek(), []string{"HK", "US", "jp", "AI"}) {
		t.Fatalf("expected [HK US jp AI] after suggestion click, got %v", tags.Peek())
	}

	if err := tt.Click("del-tag-US"); err != nil {
		t.Fatalf("click 'del-tag-US': %v", err)
	}
	tt.Frame()
	if !slices.Equal(tags.Peek(), []string{"HK", "jp", "AI"}) {
		t.Fatalf("expected [HK jp AI] after delete button click, got %v", tags.Peek())
	}

	disabled.Set(true)
	tt.Frame()
	if _, ok := tt.Find("del-tag-HK"); ok {
		t.Fatalf("expected delete button hidden when disabled")
	}
	if tt.HasText("+ Media") {
		t.Fatalf("expected suggestions hidden when disabled")
	}

	assertGraphHealthy(t, tt)
}

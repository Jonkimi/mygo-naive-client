package app

import (
	"fmt"
	"strings"
	"unicode"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"naive-client/internal/telemetry"
	"naive-client/locales"
)

func (a *app) dashboardLaneLabelByID(laneID string) string {
	cat := locales.Current()
	switch laneID {
	case "", telemetry.LaneIDFinal:
		return cat.DashboardLaneFallback()
	case telemetry.LaneIDTailnet:
		return cat.DashboardLaneTailnet()
	}
	for _, r := range a.routingRulesSnapshot() {
		if r.ID == laneID {
			return localizedRuleNameWith(cat, r)
		}
	}
	if a.traffic != nil {
		if cached := a.traffic.LaneName(laneID); cached != "" {
			return cached
		}
	}
	return laneID
}

func (a *app) dashboardAppDisplayName(appName string) string {
	cat := locales.Current()
	switch appName {
	case telemetry.AppNameSystem, "":
		return cat.DashboardAppSystem()
	case telemetry.AppNameLAN:
		return cat.DashboardAppLAN()
	default:
		return appName
	}
}

var appBadgeSwatches = [][2]s.Color{
	{s.LightDark(s.RGB(238, 244, 255), s.RGBA(59, 130, 246, 0.18)), s.LightDark(s.RGB(37, 99, 235), s.RGB(147, 197, 253))},
	{s.LightDark(s.RGB(236, 253, 245), s.RGBA(16, 185, 129, 0.18)), s.LightDark(s.RGB(5, 150, 105), s.RGB(110, 231, 183))},
	{s.LightDark(s.RGB(245, 243, 255), s.RGBA(168, 85, 247, 0.18)), s.LightDark(s.RGB(124, 58, 237), s.RGB(216, 180, 254))},
	{s.LightDark(s.RGB(255, 247, 237), s.RGBA(245, 158, 11, 0.18)), s.LightDark(s.RGB(194, 65, 12), s.RGB(252, 211, 77))},
	{s.LightDark(s.RGB(253, 242, 248), s.RGBA(236, 72, 153, 0.18)), s.LightDark(s.RGB(190, 24, 93), s.RGB(249, 168, 212))},
	{s.LightDark(s.RGB(236, 254, 255), s.RGBA(6, 182, 212, 0.18)), s.LightDark(s.RGB(14, 116, 144), s.RGB(103, 232, 249))},
}

func appBadgeColors(name string) (bg, fg s.Color) {
	var h uint32 = 2166136261
	for i := 0; i < len(name); i++ {
		h ^= uint32(name[i])
		h *= 16777619
	}
	pair := appBadgeSwatches[h%uint32(len(appBadgeSwatches))]
	return pair[0], pair[1]
}

func renderDashboardAppBadge(rawName, dispName string, alpha float32) {
	if rawName == telemetry.AppNameSystem || rawName == "" {
		ui.Row().Style(
			s.Size(24, 24), s.Radius(6), s.Background(pal.elevated),
			s.BorderWidth(1), s.BorderColor(pal.borderSubtle.Alpha(0.8)),
			s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
		).Children(func() {
			ui.Icon(iconTerminal).Style(s.Width(12), s.Height(12), s.TextColor(pal.textMuted.Alpha(alpha)))
		})
		return
	}
	if rawName == telemetry.AppNameLAN {
		ui.Row().Style(
			s.Size(24, 24), s.Radius(6), s.Background(pal.elevated),
			s.BorderWidth(1), s.BorderColor(pal.borderSubtle.Alpha(0.8)),
			s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
		).Children(func() {
			ui.Icon(iconNavTailnet).Style(s.Width(12), s.Height(12), s.TextColor(pal.textMuted.Alpha(alpha)))
		})
		return
	}
	bg, fg := appBadgeColors(dispName)
	ui.Row().Style(
		s.Size(24, 24), s.Radius(6), s.Background(bg.Alpha(alpha)),
		s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
	).Children(func() {
		ui.Text(appMonogram(dispName)).Style(s.FontSize(10), s.FontWeight(s.Bold), s.TextColor(fg.Alpha(alpha)), s.NoWrap(true))
	})
}

func renderDashboardAppBadgeReactive(rawName string, dispName func() string, alpha func() float32) {
	if rawName == telemetry.AppNameSystem || rawName == "" {
		ui.Row().Style(
			s.Size(24, 24), s.Radius(6), s.Background(pal.elevated),
			s.BorderWidth(1), s.BorderColor(pal.borderSubtle.Alpha(0.8)),
			s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
		).Children(func() {
			ui.Icon(iconTerminal).Style(s.Width(12), s.Height(12), s.TextColor(func() s.Color { return pal.textMuted.Alpha(alpha()) }))
		})
		return
	}
	if rawName == telemetry.AppNameLAN {
		ui.Row().Style(
			s.Size(24, 24), s.Radius(6), s.Background(pal.elevated),
			s.BorderWidth(1), s.BorderColor(pal.borderSubtle.Alpha(0.8)),
			s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
		).Children(func() {
			ui.Icon(iconNavTailnet).Style(s.Width(12), s.Height(12), s.TextColor(func() s.Color { return pal.textMuted.Alpha(alpha()) }))
		})
		return
	}
	ui.Row().Style(
		s.Size(24, 24), s.Radius(6),
		s.Background(func() s.Color {
			bg, _ := appBadgeColors(dispName())
			return bg.Alpha(alpha())
		}),
		s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
	).Children(func() {
		ui.Text(func() string { return appMonogram(dispName()) }).Style(
			s.FontSize(10), s.FontWeight(s.Bold),
			s.TextColor(func() s.Color {
				_, fg := appBadgeColors(dispName())
				return fg.Alpha(alpha())
			}),
			s.NoWrap(true),
		)
	})
}

func dashboardLinkButton[L ui.StringValue, T ui.StringValue](a11yLabel L, text T) ui.Element {
	return ui.ButtonBase().
		Label(a11yLabel).
		Style(
			s.Padding(2, 6, 2, 6), s.Radius(dsRadiusXS),
			s.Background(s.Transparent),
			s.Hover(s.Background(pal.elevated)),
			s.Pressed(s.Background(pal.borderSubtle)),
		).
		Children(func() {
			ui.Text(text).Style(s.FontSize(dsFontCaption), s.FontWeight(s.Semibold), s.TextColor(pal.accentText), s.NoWrap(true))
		})
}

func formatBytesCompact(b uint64) string {
	const (
		kb = 1024.0
		mb = kb * 1024.0
		gb = mb * 1024.0
		tb = gb * 1024.0
	)
	v := float64(b)
	switch {
	case v >= tb:
		return fmt.Sprintf("%.2f TB", v/tb)
	case v >= gb:
		return fmt.Sprintf("%.2f GB", v/gb)
	case v >= mb:
		if v >= 100*mb {
			return fmt.Sprintf("%.0f MB", v/mb)
		}
		return fmt.Sprintf("%.1f MB", v/mb)
	case v >= kb:
		return fmt.Sprintf("%.0f KB", v/kb)
	default:
		return fmt.Sprintf("%d B", b)
	}
}

func formatRateCompact(bps float64) string {
	if bps <= 0 {
		return "0 B/s"
	}
	const (
		kb = 1024.0
		mb = kb * 1024.0
		gb = mb * 1024.0
	)
	switch {
	case bps >= gb:
		return fmt.Sprintf("%.2f GB/s", bps/gb)
	case bps >= mb:
		return fmt.Sprintf("%.1f MB/s", bps/mb)
	case bps >= kb:
		return fmt.Sprintf("%.0f KB/s", bps/kb)
	default:
		return fmt.Sprintf("%.0f B/s", bps)
	}
}

func formatCompactInt(n int64) string {
	neg := n < 0
	if neg {
		n = -n
	}
	str := fmt.Sprintf("%d", n)
	if len(str) <= 3 {
		if neg {
			return "-" + str
		}
		return str
	}
	var out []byte
	rem := len(str) % 3
	if rem > 0 {
		out = append(out, str[:rem]...)
	}
	for i := rem; i < len(str); i += 3 {
		if len(out) > 0 {
			out = append(out, ',')
		}
		out = append(out, str[i:i+3]...)
	}
	if neg {
		return "-" + string(out)
	}
	return string(out)
}

func appMonogram(name string) string {
	trimmed := strings.TrimSpace(name)
	if trimmed == "" {
		return "??"
	}
	runes := []rune(trimmed)
	var letters []rune
	for _, r := range runes {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			letters = append(letters, r)
			if len(letters) == 2 {
				break
			}
		}
	}
	if len(letters) == 0 {
		return string(runes[:min(2, len(runes))])
	}
	if len(letters) == 1 {
		return strings.ToUpper(string(letters[0]))
	}
	return strings.ToUpper(string(letters[0])) + strings.ToLower(string(letters[1]))
}

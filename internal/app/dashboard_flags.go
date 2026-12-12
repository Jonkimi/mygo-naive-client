package app

import (
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Crisp 16x11 cross-platform vector SVG region flags & aligned topology micro-icons.
// Parsed once at startup using simple SVG primitives (no clipPath/filters) for crisp rendering across macOS/Windows/Linux.
var (
	flagSVGByCode = map[string]*ui.SVG{
		"JP": ui.MustParseSVG([]byte(`<svg viewBox="0 0 18 12"><rect x="0.4" y="0.4" width="17.2" height="11.2" rx="1.6" fill="#ffffff" stroke="#cbd5e1" stroke-width="0.8"/><circle cx="9" cy="6" r="3.2" fill="#bc002d"/></svg>`)),
		"SG": ui.MustParseSVG([]byte(`<svg viewBox="0 0 18 12"><rect x="0.4" y="0.4" width="17.2" height="11.2" rx="1.6" fill="#ffffff" stroke="#cbd5e1" stroke-width="0.8"/><rect x="0.8" y="0.8" width="16.4" height="5.2" rx="1.1" fill="#ef3340"/><circle cx="4.8" cy="3.4" r="1.8" fill="#ffffff"/><circle cx="5.5" cy="3.4" r="1.5" fill="#ef3340"/><circle cx="7.0" cy="2.6" r="0.45" fill="#ffffff"/><circle cx="7.8" cy="3.4" r="0.45" fill="#ffffff"/><circle cx="7.0" cy="4.2" r="0.45" fill="#ffffff"/></svg>`)),
		"US": ui.MustParseSVG([]byte(`<svg viewBox="0 0 18 12"><rect x="0.4" y="0.4" width="17.2" height="11.2" rx="1.6" fill="#ffffff" stroke="#cbd5e1" stroke-width="0.8"/><rect x="0.8" y="0.8" width="16.4" height="1.5" fill="#b22234"/><rect x="0.8" y="3.8" width="16.4" height="1.5" fill="#b22234"/><rect x="0.8" y="6.8" width="16.4" height="1.5" fill="#b22234"/><rect x="0.8" y="9.7" width="16.4" height="1.5" fill="#b22234"/><rect x="0.8" y="0.8" width="8.0" height="6.0" fill="#3c3b6e"/><circle cx="2.5" cy="2.3" r="0.55" fill="#ffffff"/><circle cx="4.8" cy="2.3" r="0.55" fill="#ffffff"/><circle cx="7.1" cy="2.3" r="0.55" fill="#ffffff"/><circle cx="3.6" cy="3.8" r="0.55" fill="#ffffff"/><circle cx="6.0" cy="3.8" r="0.55" fill="#ffffff"/><circle cx="2.5" cy="5.3" r="0.55" fill="#ffffff"/><circle cx="4.8" cy="5.3" r="0.55" fill="#ffffff"/><circle cx="7.1" cy="5.3" r="0.55" fill="#ffffff"/></svg>`)),
		"CN": ui.MustParseSVG([]byte(`<svg viewBox="0 0 18 12"><rect x="0.4" y="0.4" width="17.2" height="11.2" rx="1.6" fill="#de2910" stroke="#b91c1c" stroke-width="0.6"/><polygon points="3.9,2.1 4.3,3.3 5.5,3.3 4.5,4.0 4.9,5.2 3.9,4.5 2.9,5.2 3.3,4.0 2.3,3.3 3.5,3.3" fill="#ffde00"/><circle cx="6.9" cy="2.1" r="0.45" fill="#ffde00"/><circle cx="7.7" cy="3.1" r="0.45" fill="#ffde00"/><circle cx="7.7" cy="4.4" r="0.45" fill="#ffde00"/><circle cx="6.9" cy="5.3" r="0.45" fill="#ffde00"/></svg>`)),
		"HK": ui.MustParseSVG([]byte(`<svg viewBox="0 0 18 12"><rect x="0.4" y="0.4" width="17.2" height="11.2" rx="1.6" fill="#de2910" stroke="#b91c1c" stroke-width="0.6"/><circle cx="9" cy="4.3" r="1.3" fill="#ffffff"/><circle cx="10.7" cy="5.5" r="1.3" fill="#ffffff"/><circle cx="10.0" cy="7.5" r="1.3" fill="#ffffff"/><circle cx="8.0" cy="7.5" r="1.3" fill="#ffffff"/><circle cx="7.3" cy="5.5" r="1.3" fill="#ffffff"/><circle cx="9" cy="6.1" r="0.8" fill="#de2910"/></svg>`)),
		"TW": ui.MustParseSVG([]byte(`<svg viewBox="0 0 18 12"><rect x="0.4" y="0.4" width="17.2" height="11.2" rx="1.6" fill="#fe0000" stroke="#b91c1c" stroke-width="0.6"/><rect x="0.8" y="0.8" width="8.4" height="5.6" fill="#000095"/><circle cx="5.0" cy="3.6" r="1.6" fill="#ffffff"/></svg>`)),
		"KR": ui.MustParseSVG([]byte(`<svg viewBox="0 0 18 12"><rect x="0.4" y="0.4" width="17.2" height="11.2" rx="1.6" fill="#ffffff" stroke="#cbd5e1" stroke-width="0.8"/><path d="M6.4 6 A2.6 2.6 0 0 1 11.6 6 Z" fill="#cd2e3a"/><path d="M11.6 6 A2.6 2.6 0 0 1 6.4 6 Z" fill="#0047a0"/><line x1="2.4" y1="3.4" x2="4.4" y2="2.0" stroke="#1e293b" stroke-width="0.9"/><line x1="13.6" y1="2.0" x2="15.6" y2="3.4" stroke="#1e293b" stroke-width="0.9"/><line x1="2.4" y1="8.6" x2="4.4" y2="10.0" stroke="#1e293b" stroke-width="0.9"/><line x1="13.6" y1="10.0" x2="15.6" y2="8.6" stroke="#1e293b" stroke-width="0.9"/></svg>`)),
		"GB": ui.MustParseSVG([]byte(`<svg viewBox="0 0 18 12"><rect x="0.4" y="0.4" width="17.2" height="11.2" rx="1.6" fill="#012169" stroke="#94a3b8" stroke-width="0.6"/><line x1="1" y1="1" x2="17" y2="11" stroke="#ffffff" stroke-width="2.1"/><line x1="17" y1="1" x2="1" y2="11" stroke="#ffffff" stroke-width="2.1"/><line x1="1" y1="1" x2="17" y2="11" stroke="#c8102e" stroke-width="0.9"/><line x1="17" y1="1" x2="1" y2="11" stroke="#c8102e" stroke-width="0.9"/><rect x="7.4" y="0.8" width="3.2" height="10.4" fill="#ffffff"/><rect x="0.8" y="4.4" width="16.4" height="3.2" fill="#ffffff"/><rect x="8.1" y="0.8" width="1.8" height="10.4" fill="#c8102e"/><rect x="0.8" y="5.1" width="16.4" height="1.8" fill="#c8102e"/></svg>`)),
		"DE": ui.MustParseSVG([]byte(`<svg viewBox="0 0 18 12"><rect x="0.4" y="0.4" width="17.2" height="11.2" rx="1.6" fill="#ffce00" stroke="#cbd5e1" stroke-width="0.7"/><rect x="0.8" y="0.8" width="16.4" height="3.5" fill="#111827"/><rect x="0.8" y="4.3" width="16.4" height="3.5" fill="#dd0000"/></svg>`)),
		"FR": ui.MustParseSVG([]byte(`<svg viewBox="0 0 18 12"><rect x="0.4" y="0.4" width="17.2" height="11.2" rx="1.6" fill="#ffffff" stroke="#cbd5e1" stroke-width="0.8"/><rect x="0.8" y="0.8" width="5.5" height="10.4" fill="#002395"/><rect x="11.7" y="0.8" width="5.5" height="10.4" fill="#ed2939"/></svg>`)),
		"NL": ui.MustParseSVG([]byte(`<svg viewBox="0 0 18 12"><rect x="0.4" y="0.4" width="17.2" height="11.2" rx="1.6" fill="#ffffff" stroke="#cbd5e1" stroke-width="0.8"/><rect x="0.8" y="0.8" width="16.4" height="3.5" fill="#ae1c28"/><rect x="0.8" y="7.7" width="16.4" height="3.5" fill="#21468b"/></svg>`)),
		"CA": ui.MustParseSVG([]byte(`<svg viewBox="0 0 18 12"><rect x="0.4" y="0.4" width="17.2" height="11.2" rx="1.6" fill="#ffffff" stroke="#cbd5e1" stroke-width="0.8"/><rect x="0.8" y="0.8" width="4.4" height="10.4" fill="#d80621"/><rect x="12.8" y="0.8" width="4.4" height="10.4" fill="#d80621"/><polygon points="9,2.8 9.8,5.2 11.4,4.8 10.2,6.4 10.8,7.6 9.3,7.3 9.3,9.1 8.7,9.1 8.7,7.3 7.2,7.6 7.8,6.4 6.6,4.8 8.2,5.2" fill="#d80621"/></svg>`)),
		"AU": ui.MustParseSVG([]byte(`<svg viewBox="0 0 18 12"><rect x="0.4" y="0.4" width="17.2" height="11.2" rx="1.6" fill="#00008b" stroke="#94a3b8" stroke-width="0.6"/><rect x="0.8" y="0.8" width="7.2" height="4.8" fill="#012169"/><rect x="3.8" y="0.8" width="1.2" height="4.8" fill="#ffffff"/><rect x="0.8" y="2.6" width="7.2" height="1.2" fill="#ffffff"/><rect x="4.1" y="0.8" width="0.6" height="4.8" fill="#c8102e"/><rect x="0.8" y="2.9" width="7.2" height="0.6" fill="#c8102e"/><circle cx="13.5" cy="3.6" r="0.7" fill="#ffffff"/><circle cx="11.6" cy="6.2" r="0.65" fill="#ffffff"/><circle cx="15.0" cy="6.2" r="0.65" fill="#ffffff"/><circle cx="13.5" cy="8.9" r="0.75" fill="#ffffff"/><circle cx="4.4" cy="8.4" r="1.0" fill="#ffffff"/></svg>`)),
	}

	iconLaneMesh  = ui.MustParseSVG([]byte(`<svg viewBox="0 0 16 12" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round"><circle cx="3.5" cy="6" r="2"/><circle cx="12.5" cy="3" r="2"/><circle cx="12.5" cy="9" r="2"/><line x1="5.3" y1="5.3" x2="10.7" y2="3.7"/><line x1="5.3" y1="6.7" x2="10.7" y2="8.3"/></svg>`))
	iconLaneBlock = ui.MustParseSVG([]byte(`<svg viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round"><circle cx="8" cy="8" r="6"/><line x1="4" y1="12" x2="12" y2="4"/></svg>`))
	iconLaneLAN   = ui.MustParseSVG([]byte(`<svg viewBox="0 0 16 12" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round"><rect x="1.5" y="2" width="13" height="8" rx="1.6"/><line x1="5" y1="6" x2="11" y2="6"/></svg>`))
	iconLaneGlobe = ui.MustParseSVG([]byte(`<svg viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.4" stroke-linecap="round"><circle cx="8" cy="8" r="6"/><line x1="2" y1="8" x2="14" y2="8"/><path d="M8 2a8.5 8.5 0 0 1 2.4 6A8.5 8.5 0 0 1 8 14a8.5 8.5 0 0 1-2.4-6A8.5 8.5 0 0 1 8 2z"/></svg>`))
)

var (
	styleRegionBadgeWrap = s.Of(
		s.Width(16), s.Height(11),
		s.Align(s.Center), s.Justify(s.Center),
		s.NoShrink(true),
	)
	styleRegionCodePill = s.Of(
		s.Width(16), s.Height(11),
		s.Radius(2),
		s.Background(pal.elevated),
		s.BorderWidth(0.7), s.BorderColor(pal.border),
		s.Align(s.Center), s.Justify(s.Center),
	)
	styleRegionCodeText = s.Of(
		s.FontSize(7.5), s.FontWeight(s.Bold),
		s.TextColor(pal.textMuted), s.NoWrap(true),
	)
)

// renderDashboardRegionBadge renders a 16x11 vector SVG country flag or aligned semantic micro-icon.
func renderDashboardRegionBadge(regionCode string) {
	code := strings.ToUpper(strings.TrimSpace(regionCode))
	ui.Row().Style(styleRegionBadgeWrap).Children(func() {
		switch code {
		case "MESH":
			ui.Icon(iconLaneMesh).Style(s.Width(14), s.Height(11), s.TextColor(pal.greenText))
		case "BLOCK":
			ui.Icon(iconLaneBlock).Style(s.Width(13), s.Height(11), s.TextColor(pal.redText))
		case "LAN":
			ui.Icon(iconLaneLAN).Style(s.Width(14), s.Height(11), s.TextColor(pal.textMuted))
		default:
			if svg, ok := flagSVGByCode[code]; ok {
				ui.Image(svg).Style(s.Width(16), s.Height(11))
			} else if len(code) == 2 {
				ui.Row().Style(styleRegionCodePill).Children(func() {
					ui.Text(code).Style(styleRegionCodeText)
				})
			} else {
				ui.Icon(iconLaneGlobe).Style(s.Width(12), s.Height(11), s.TextColor(pal.textDim))
			}
		}
	})
}

package uikit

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
	FontPageTitle    float32 = 17
	FontDialogTitle  float32 = 16
	FontDrawerTitle  float32 = 15
	FontCardTitle    float32 = 14
	FontSectionTitle float32 = 13
	FontLabel        float32 = 12
	FontBody         float32 = 12
	FontCaption      float32 = 11
	FontMicro        float32 = 10

	LineHeightBody float32 = 1.35

	// Spacing scale (4px base grid)
	SpaceXS  float32 = 4
	SpaceSM  float32 = 6
	SpaceMD  float32 = 8
	SpaceLG  float32 = 12
	SpaceXL  float32 = 16
	Space2XL float32 = 20

	// Corner radius scale
	RadiusXS   float32 = 4
	RadiusSM   float32 = 6
	RadiusMD   float32 = 8
	RadiusLG   float32 = 10
	RadiusXL   float32 = 12
	RadiusPill float32 = 999

	// Control height scale
	HeightCompact   float32 = 24
	HeightRowAction float32 = 28
	HeightControl   float32 = 32

	// Page header rhythm
	PageHeaderPadV float32 = 12
	PageHeaderPadH float32 = 18

	// Drawer & card layout rhythm
	DrawerWidth        float32 = 460
	DrawerPadH         float32 = 20
	DrawerHeaderPadV   float32 = 14
	DrawerBodyPadTop   float32 = 12
	DrawerBodyGap      float32 = 10
	DrawerFooterPadTop float32 = 12
	DrawerFooterPadBot float32 = 14

	CardPad  float32 = 12
	CardGap  float32 = 8
	InsetPad float32 = 10
	InsetGap float32 = 8

	// Read-only detail drawer rhythm (shared across node & rule detail drawers)
	DetailBodyPadTop float32 = 14
	DetailCardPad    float32 = 14
	DetailCardGap    float32 = 10
	DetailGroupGap   float32 = 8
)

var (
	DrawerTransition = &ui.Transition{
		Animation: ui.Animation{Duration: 200 * time.Millisecond, Ease: ui.EaseOut},
		Opacity:   true,
		Pose:      true,
	}

	StyleDetailEyebrowDim = s.Of(
		s.FontSize(FontCaption),
		s.FontWeight(s.Semibold),
		s.TextColor(Pal.TextDim),
		s.NoWrap(true),
	)
	StyleDetailEyebrowDot = s.Of(
		s.FontSize(FontCaption),
		s.TextColor(Pal.TextDim),
	)
	StyleDetailEyebrowStatus = s.Of(
		s.FontSize(FontCaption),
		s.FontWeight(s.Semibold),
		s.NoWrap(true),
	)
)

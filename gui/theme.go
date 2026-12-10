package main

import (
	"hash/fnv"
	"image/color"
	"strconv"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/theme"

	"github.com/ayn2op/arikawa/v3/discord"
)

// bufferTheme is the dense, monospace, always-dark look from
// docs/ui-mockup.html: near-black ground, amber for focus and activity.
type bufferTheme struct{}

var _ fyne.Theme = bufferTheme{}

// nickColorNames are custom theme color names, one per nick color, so
// RichText segments can carry per-author colors through the theme.
var nickColorNames = []fyne.ThemeColorName{
	"nick0", "nick1", "nick2", "nick3", "nick4", "nick5", "nick6", "nick7",
}

var nickColors = map[fyne.ThemeColorName]color.Color{
	"nick0": hexColor(0x7fd1a8),
	"nick1": hexColor(0xf0a868),
	"nick2": hexColor(0xc4a5ff),
	"nick3": hexColor(0x8fb4ff),
	"nick4": hexColor(0xf2797e),
	"nick5": hexColor(0xe6d06a),
	"nick6": hexColor(0x6fd3e0),
	"nick7": hexColor(0xe59ad6),
}

var bufferColors = map[fyne.ThemeColorName]color.Color{
	theme.ColorNameBackground:                hexColor(0x0e1013),
	theme.ColorNameForeground:                hexColor(0xd4d7dd),
	theme.ColorNamePlaceHolder:               hexColor(0x8b919c),
	theme.ColorNameDisabled:                  hexColor(0x5c626d),
	theme.ColorNamePrimary:                   hexColor(0xe0b43a),
	theme.ColorNameForegroundOnPrimary:       hexColor(0x0e1013),
	theme.ColorNameButton:                    hexColor(0x1a1e25),
	theme.ColorNameDisabledButton:            hexColor(0x15181e),
	theme.ColorNameHover:                     hexColor(0x1f2530),
	theme.ColorNamePressed:                   hexColor(0x262c38),
	theme.ColorNameSelection:                 hexColor(0x1f2530),
	theme.ColorNameFocus:                     color.NRGBA{R: 0xe0, G: 0xb4, B: 0x3a, A: 0x80},
	theme.ColorNameInputBackground:           hexColor(0x15181e),
	theme.ColorNameInputBorder:               hexColor(0x2c313a),
	theme.ColorNameHeaderBackground:          hexColor(0x14171c),
	theme.ColorNameMenuBackground:            hexColor(0x14171c),
	theme.ColorNameOverlayBackground:         hexColor(0x14171c),
	theme.ColorNameSeparator:                 hexColor(0x23272f),
	theme.ColorNameScrollBar:                 hexColor(0x3a404b),
	theme.ColorNameScrollBarBackground:       color.Transparent,
	theme.ColorNameHyperlink:                 hexColor(0x7cc7ff),
	theme.ColorNameSuccess:                   hexColor(0x3fbf7f),
	theme.ColorNameWarning:                   hexColor(0xe0b43a),
	theme.ColorNameError:                     hexColor(0xf2545b),
	theme.ColorNameShadow:                    color.NRGBA{A: 0x66},
	theme.ColorNameForegroundOnError:         hexColor(0x0e1013),
	theme.ColorNameForegroundOnSuccess:       hexColor(0x0e1013),
	theme.ColorNameForegroundOnWarning:       hexColor(0x0e1013),
	theme.ColorNameInnerWindowBorder:         hexColor(0x23272f),
	theme.ColorNameInnerWindowBorderInactive: hexColor(0x1a1e25),
}

var bufferSizes = map[fyne.ThemeSizeName]float32{
	theme.SizeNameText:            13,
	theme.SizeNameCaptionText:     11,
	theme.SizeNameHeadingText:     16,
	theme.SizeNameSubHeadingText:  14,
	theme.SizeNamePadding:         3,
	theme.SizeNameInnerPadding:    5,
	theme.SizeNameLineSpacing:     3,
	theme.SizeNameInputRadius:     0,
	theme.SizeNameSelectionRadius: 0,
	theme.SizeNameButtonRadius:    0,
}

// Color resolves theme colors, including the custom nick colors. The
// variant is ignored: the buffer look is dark only.
func (bufferTheme) Color(name fyne.ThemeColorName, _ fyne.ThemeVariant) color.Color {
	if nickColor, ok := nickColors[name]; ok {
		return nickColor
	}

	if bufferColor, ok := bufferColors[name]; ok {
		return bufferColor
	}

	return theme.DefaultTheme().Color(name, theme.VariantDark)
}

// Font renders all text in the bundled JetBrains Mono so message columns
// align, picking the bold/italic face the style asks for. Symbol glyphs
// keep the default symbol font.
func (bufferTheme) Font(style fyne.TextStyle) fyne.Resource {
	if style.Symbol {
		return theme.DefaultTheme().Font(style)
	}

	return bufferFontFor(style)
}

// Icon defers to the default icon set.
func (bufferTheme) Icon(name fyne.ThemeIconName) fyne.Resource {
	return theme.DefaultTheme().Icon(name)
}

// Size tightens padding and text for a dense, terminal-like layout.
func (bufferTheme) Size(name fyne.ThemeSizeName) float32 {
	if size, ok := bufferSizes[name]; ok {
		return size
	}

	return theme.DefaultTheme().Size(name)
}

// nickColorName picks a stable color for a user, IRC-client style. The ID
// is hashed because a snowflake's low bits are a per-process counter.
func nickColorName(userID discord.UserID) fyne.ThemeColorName {
	hash := fnv.New32a()
	_, _ = hash.Write([]byte(strconv.FormatUint(uint64(userID), 10)))

	return nickColorNames[hash.Sum32()%uint32(len(nickColorNames))]
}

// hexColor converts 0xRRGGBB into an opaque color.
func hexColor(value uint32) color.NRGBA {
	return color.NRGBA{R: uint8(value >> 16), G: uint8(value >> 8), B: uint8(value), A: 0xff}
}

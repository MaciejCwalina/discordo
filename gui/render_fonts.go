package main

import (
	_ "embed"

	"fyne.io/fyne/v2"
)

// JetBrains Mono (SIL Open Font License 1.1, see fonts/OFL.txt) replaces
// Fyne's bundled monospace face, which ships no bold or italic variants,
// so **bold** and *italic* markdown would otherwise render plain.
var (
	//go:embed fonts/JetBrainsMono-Regular.ttf
	jetBrainsMonoRegular []byte

	//go:embed fonts/JetBrainsMono-Bold.ttf
	jetBrainsMonoBold []byte

	//go:embed fonts/JetBrainsMono-Italic.ttf
	jetBrainsMonoItalic []byte

	//go:embed fonts/JetBrainsMono-BoldItalic.ttf
	jetBrainsMonoBoldItalic []byte
)

var (
	bufferFontRegular    = fyne.NewStaticResource("JetBrainsMono-Regular.ttf", jetBrainsMonoRegular)
	bufferFontBold       = fyne.NewStaticResource("JetBrainsMono-Bold.ttf", jetBrainsMonoBold)
	bufferFontItalic     = fyne.NewStaticResource("JetBrainsMono-Italic.ttf", jetBrainsMonoItalic)
	bufferFontBoldItalic = fyne.NewStaticResource("JetBrainsMono-BoldItalic.ttf", jetBrainsMonoBoldItalic)
)

// bufferFontFor picks the JetBrains Mono face matching the bold and italic
// flags of style. Every other flag is ignored: the buffer renders all text
// monospace so the message columns line up.
func bufferFontFor(style fyne.TextStyle) fyne.Resource {
	switch {
	case style.Bold && style.Italic:
		return bufferFontBoldItalic
	case style.Bold:
		return bufferFontBold
	case style.Italic:
		return bufferFontItalic
	default:
		return bufferFontRegular
	}
}

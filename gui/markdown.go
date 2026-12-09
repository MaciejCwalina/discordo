package main

import (
	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/widget"
)

// markdownWidgets renders Discord markdown content into widgets.
//
// Placeholder implementation: plain wrapped text. The markdown rendering
// work replaces this file's body with real formatting (bold, italic, code,
// spoilers, links, mentions).
func markdownWidgets(content string) []fyne.CanvasObject {
	label := widget.NewLabel(content)
	label.Wrapping = fyne.TextWrapWord

	return []fyne.CanvasObject{label}
}

package main

import (
	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/widget"

	"github.com/ayn2op/arikawa/v3/discord"
)

// messageContentWidgets returns the rendered body of a message: its markdown
// content followed by any embeds. The pieces live in markdown.go and
// embeds.go; this file only composes them.
func messageContentWidgets(message discord.Message) []fyne.CanvasObject {
	widgets := markdownWidgets(message.Content)
	widgets = append(widgets, embedWidgets(message.Embeds)...)

	if len(widgets) == 0 {
		widgets = append(widgets, widget.NewLabel(""))
	}

	return widgets
}

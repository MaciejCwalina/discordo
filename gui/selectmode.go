package main

import (
	"fmt"
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/driver/desktop"

	"github.com/ayn2op/arikawa/v3/discord"
)

// toggleSelectModeShortcut (Ctrl+Shift+S) switches select mode.
var toggleSelectModeShortcut = &desktop.CustomShortcut{
	KeyName:  fyne.KeyS,
	Modifier: fyne.KeyModifierShortcutDefault | fyne.KeyModifierShift,
}

// toggleSelectMode swaps the message view for a plain-text transcript that
// can be drag-selected across messages, like a terminal. Fyne cannot select
// across separate widgets, so the rich view cannot do this itself.
func (ui *chatUI) toggleSelectMode() {
	if ui.transcriptScroll.Visible() {
		ui.transcriptScroll.Hide()
		ui.messagesScroll.Show()
		ui.selectModeButton.SetText("select")
		ui.setStatus("")
		ui.window.Canvas().Focus(ui.composerEntry)

		return
	}

	ui.transcriptLabel.SetText(transcriptText(ui.messages))
	ui.messagesScroll.Hide()
	ui.transcriptScroll.Show()
	ui.transcriptScroll.ScrollToBottom()
	ui.selectModeButton.SetText("done")
	ui.setStatus("select mode: drag to select, Ctrl+C or right-click copies; \"done\" returns")
}

// transcriptText renders messages as aligned plain-text lines, matching the
// buffer view's columns.
func transcriptText(messages []discord.Message) string {
	var builder strings.Builder

	indent := strings.Repeat(" ", len(lineTimeFormat)+1+lineNickColumnChars+2)

	var previous *discord.Message
	for position := range messages {
		message := messages[position]

		if startsNewDay(previous, message) {
			fmt.Fprintf(&builder, "── %s\n", message.Timestamp.Time().Local().Format("Monday, 2 January 2006"))
		}

		nick := truncateRunes(message.Author.Username, lineNickColumnChars)
		if continuesGroup(previous, message) {
			nick = "│"
		}

		prefix := fmt.Sprintf("%s %*s  ", message.Timestamp.Time().Local().Format(lineTimeFormat), lineNickColumnChars, nick)
		if continuesGroup(previous, message) {
			prefix = fmt.Sprintf("%*s  ", len(lineTimeFormat)+1+lineNickColumnChars, nick)
		}

		lines := strings.Split(messagePlainText(message), "\n")
		if message.ReferencedMessage != nil {
			lines[0] = "↳ " + message.ReferencedMessage.Author.Username + ": " + lines[0]
		}

		for index, line := range lines {
			if index == 0 {
				builder.WriteString(prefix)
			} else {
				builder.WriteString(indent)
			}

			builder.WriteString(line)
			builder.WriteByte('\n')
		}

		previous = &messages[position]
	}

	return strings.TrimSuffix(builder.String(), "\n")
}

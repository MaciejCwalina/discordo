package main

import (
	"fmt"
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/driver/desktop"
	"fyne.io/fyne/v2/layout"
	"fyne.io/fyne/v2/widget"

	"github.com/ayn2op/arikawa/v3/discord"
)

// editEntry is the multi-line editor of the edit popup. Fyne's multi-line
// Entry submits on Shift+Enter; chat convention is the reverse, so Enter
// saves, Shift+Enter inserts a newline and Escape cancels.
type editEntry struct {
	widget.Entry

	shiftHeld bool

	onSave   func(text string)
	onCancel func()
}

// newEditEntry builds an editor prefilled with text.
func newEditEntry(text string, onSave func(string), onCancel func()) *editEntry {
	entry := &editEntry{onSave: onSave, onCancel: onCancel}
	entry.MultiLine = true
	entry.Wrapping = fyne.TextWrapWord
	entry.ExtendBaseWidget(entry)
	entry.SetText(text)

	return entry
}

// KeyDown tracks Shift so Enter can tell save from newline.
func (entry *editEntry) KeyDown(event *fyne.KeyEvent) {
	if event.Name == desktop.KeyShiftLeft || event.Name == desktop.KeyShiftRight {
		entry.shiftHeld = true
	}

	entry.Entry.KeyDown(event)
}

// KeyUp tracks Shift release.
func (entry *editEntry) KeyUp(event *fyne.KeyEvent) {
	if event.Name == desktop.KeyShiftLeft || event.Name == desktop.KeyShiftRight {
		entry.shiftHeld = false
	}

	entry.Entry.KeyUp(event)
}

// TypedKey saves on Enter and cancels on Escape; Shift+Enter falls through
// to the Entry, which inserts a newline because OnSubmitted is unset.
func (entry *editEntry) TypedKey(event *fyne.KeyEvent) {
	switch event.Name {
	case fyne.KeyReturn, fyne.KeyEnter:
		if !entry.shiftHeld {
			entry.onSave(entry.Text)

			return
		}
	case fyne.KeyEscape:
		entry.onCancel()

		return
	}

	entry.Entry.TypedKey(event)
}

// showEditMessage opens a modal editor for one of the user's messages.
// UI thread only.
func (ui *chatUI) showEditMessage(message discord.Message) {
	if !ui.isOwnMessage(message) {
		ui.setStatus("you can only edit your own messages")

		return
	}

	windowCanvas := ui.window.Canvas()

	var popup *widget.PopUp
	closeEditor := func() {
		popup.Hide()
		windowCanvas.Focus(ui.composerEntry)
	}

	save := func(text string) {
		closeEditor()

		text = strings.TrimRight(text, " \t\n")
		if text == message.Content {
			return
		}

		// Discord rejects an empty edit on a text-only message; clearing
		// the text is what deleting is for.
		if strings.TrimSpace(text) == "" && len(message.Attachments) == 0 {
			ui.confirmDeleteMessage(message)

			return
		}

		go ui.editMessageText(message, text)
	}

	editor := newEditEntry(message.Content, save, closeEditor)
	editor.SetMinRowsVisible(4)

	title := widget.NewLabelWithStyle("Edit message", fyne.TextAlignLeading, fyne.TextStyle{Bold: true})
	hint := widget.NewLabel("Enter saves · Shift+Enter newline · Esc cancels")
	hint.Importance = widget.LowImportance

	saveButton := widget.NewButton("Save", func() { save(editor.Text) })
	saveButton.Importance = widget.HighImportance
	cancelButton := widget.NewButton("Cancel", closeEditor)

	buttons := container.NewHBox(hint, layout.NewSpacer(), cancelButton, saveButton)
	content := container.NewBorder(title, buttons, nil, nil, editor)

	popup = widget.NewModalPopUp(content, windowCanvas)

	windowSize := windowCanvas.Size()
	popup.Resize(fyne.NewSize(windowSize.Width*0.6, max(content.MinSize().Height, windowSize.Height*0.3)))
	popup.Show()

	windowCanvas.Focus(editor)
	editor.CursorRow = len(strings.Split(editor.Text, "\n")) - 1
	editor.CursorColumn = len([]rune(lastLine(editor.Text)))
	editor.Refresh()
}

// editMessageText sends an edit and mirrors it locally, so the view updates
// even if the gateway echo is slow. Runs off the UI thread.
func (ui *chatUI) editMessageText(message discord.Message, text string) {
	edited, err := ui.session.Client.EditText(message.ChannelID, message.ID, text)
	if err != nil {
		ui.setStatus(fmt.Sprintf("edit failed: %v", err))

		return
	}

	fyne.Do(func() {
		for position := range ui.messages {
			if ui.messages[position].ID != message.ID {
				continue
			}

			// Keep fields the PATCH response may omit, like the guild ID
			// and the referenced message.
			updated := ui.messages[position]
			updated.Content = text
			if edited != nil {
				updated.Content = edited.Content
				updated.EditedTimestamp = edited.EditedTimestamp
			}

			ui.messages[position] = updated
			ui.renderMessages()

			break
		}
	})
}

// confirmDeleteMessage asks before deleting one of the user's messages.
// UI thread only.
func (ui *chatUI) confirmDeleteMessage(message discord.Message) {
	if !ui.isOwnMessage(message) {
		ui.setStatus("you can only delete your own messages")

		return
	}

	preview := truncateRunes(firstLine(messagePlainText(message)), 80)
	confirm := dialog.NewConfirm("Delete message", "Delete this message?\n\n"+preview, func(confirmed bool) {
		ui.window.Canvas().Focus(ui.composerEntry)

		if confirmed {
			go ui.deleteMessage(message)
		}
	}, ui.window)
	confirm.SetConfirmText("Delete")
	confirm.SetConfirmImportance(widget.DangerImportance)
	confirm.Show()
}

// deleteMessage deletes a message and drops it locally. Runs off the UI
// thread.
func (ui *chatUI) deleteMessage(message discord.Message) {
	if err := ui.session.Client.DeleteMessage(message.ChannelID, message.ID, ""); err != nil {
		ui.setStatus(fmt.Sprintf("delete failed: %v", err))

		return
	}

	fyne.Do(func() {
		for position := range ui.messages {
			if ui.messages[position].ID == message.ID {
				ui.messages = append(ui.messages[:position], ui.messages[position+1:]...)
				ui.renderMessages()

				break
			}
		}

		ui.setStatus("message deleted")
	})
}

// lastLine returns text after its last newline.
func lastLine(text string) string {
	if index := strings.LastIndex(text, "\n"); index >= 0 {
		return text[index+1:]
	}

	return text
}

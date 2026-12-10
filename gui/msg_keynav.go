package main

import (
	"slices"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/driver/desktop"

	"github.com/ayn2op/arikawa/v3/discord"
)

// messageSelectionShortcut (Alt+Up) enters keyboard message selection even
// when the input line holds text.
var messageSelectionShortcut = &desktop.CustomShortcut{KeyName: fyne.KeyUp, Modifier: fyne.KeyModifierAlt}

// messageSelectionHelp is shown in the status line while selecting.
const messageSelectionHelp = "select: ↑/↓ (k/j) move · Home/End · r reply · e edit · d delete · y copy · Esc leaves"

// handleMessageSelectionShortcut starts selection on Alt+Up; it reports
// whether it consumed the shortcut.
func (ui *chatUI) handleMessageSelectionShortcut(shortcut fyne.Shortcut) bool {
	if shortcut.ShortcutName() != messageSelectionShortcut.ShortcutName() {
		return false
	}

	return ui.startMessageSelection()
}

// startMessageSelection selects the newest message and moves keyboard focus
// to it, like discordo's message list. It reports whether selection began,
// so the input line can fall back to its own Up handling. UI thread only.
func (ui *chatUI) startMessageSelection() bool {
	if len(ui.messages) == 0 || (ui.transcriptScroll != nil && ui.transcriptScroll.Visible()) {
		return false
	}

	state := ui.messageActions()
	state.selecting = true
	ui.selectMessageAt(len(ui.messages) - 1)
	ui.setStatus(messageSelectionHelp)

	return state.selecting
}

// stopMessageSelection leaves selection mode and returns focus to the
// input line. UI thread only.
func (ui *chatUI) stopMessageSelection() {
	state := ui.messageActions()
	if !state.selecting {
		return
	}

	ui.clearSelectionState()
	ui.setStatus("")
	ui.window.Canvas().Focus(ui.composerEntry)
}

// clearSelectionState drops the selection without moving focus.
func (ui *chatUI) clearSelectionState() {
	state := ui.messageActions()
	state.selecting = false

	if row := state.rows[state.selectedID]; row != nil {
		row.setSelected(false)
	}

	state.selectedID = 0
}

// selectedMessage returns the selected message, if any.
func (ui *chatUI) selectedMessage() (discord.Message, bool) {
	state := ui.messageActions()
	if !state.selecting {
		return discord.Message{}, false
	}

	index := slices.IndexFunc(ui.messages, func(message discord.Message) bool {
		return message.ID == state.selectedID
	})
	if index < 0 {
		return discord.Message{}, false
	}

	return ui.messages[index], true
}

// selectMessageAt selects ui.messages[index], focuses its row and scrolls
// it into view. UI thread only.
func (ui *chatUI) selectMessageAt(index int) {
	state := ui.messageActions()
	if len(ui.messages) == 0 {
		ui.stopMessageSelection()

		return
	}

	index = min(max(index, 0), len(ui.messages)-1)

	if previous := state.rows[state.selectedID]; previous != nil {
		previous.setSelected(false)
	}

	state.selectedID = ui.messages[index].ID
	state.selectedIndex = index

	row := state.rows[state.selectedID]
	if row == nil {
		return
	}

	row.setSelected(true)

	// Moving focus between rows sends FocusLost to the old one, which
	// must not end the selection.
	state.refocusing = true
	ui.window.Canvas().Focus(row)
	state.refocusing = false

	ui.scrollRowIntoView(row)
}

// moveMessageSelection moves the selection by delta messages.
func (ui *chatUI) moveMessageSelection(delta int) {
	state := ui.messageActions()
	ui.selectMessageAt(neighbourMessageIndex(ui.messages, state.selectedID, state.selectedIndex, delta))
}

// neighbourMessageIndex finds the selected message (falling back to its
// last known index if it is gone) and steps delta positions, clamped.
func neighbourMessageIndex(messages []discord.Message, selectedID discord.MessageID, fallbackIndex int, delta int) int {
	if len(messages) == 0 {
		return -1
	}

	index := slices.IndexFunc(messages, func(message discord.Message) bool {
		return message.ID == selectedID
	})
	if index < 0 {
		index = fallbackIndex
	}

	return min(max(index+delta, 0), len(messages)-1)
}

// restoreMessageSelection re-applies the selection after renderMessages
// rebuilt the rows; a deleted selection moves to its neighbour.
func (ui *chatUI) restoreMessageSelection() {
	state := ui.messageActions()
	if !state.selecting {
		return
	}

	ui.selectMessageAt(neighbourMessageIndex(ui.messages, state.selectedID, state.selectedIndex, 0))
}

// selectionTypedKey handles navigation keys on the selected row.
func (ui *chatUI) selectionTypedKey(event *fyne.KeyEvent) {
	switch event.Name {
	case fyne.KeyUp:
		ui.moveMessageSelection(-1)
	case fyne.KeyDown:
		ui.moveMessageSelection(1)
	case fyne.KeyPageUp:
		ui.moveMessageSelection(-10)
	case fyne.KeyPageDown:
		ui.moveMessageSelection(10)
	case fyne.KeyHome:
		ui.selectMessageAt(0)
	case fyne.KeyEnd:
		ui.selectMessageAt(len(ui.messages) - 1)
	case fyne.KeyEscape:
		ui.stopMessageSelection()
	}
}

// selectionTypedRune handles letter commands on the selected message.
func (ui *chatUI) selectionTypedRune(character rune) {
	message, ok := ui.selectedMessage()
	if !ok {
		return
	}

	switch character {
	case 'k':
		ui.moveMessageSelection(-1)
	case 'j':
		ui.moveMessageSelection(1)
	case 'g':
		ui.selectMessageAt(0)
	case 'G':
		ui.selectMessageAt(len(ui.messages) - 1)
	case 'r':
		ui.clearSelectionState()
		ui.startReply(message)
	case 'y':
		ui.copyMessageText(message)
	case 'e':
		if ui.isOwnMessage(message) {
			ui.clearSelectionState()
			ui.showEditMessage(message)
		}
	case 'd':
		if ui.isOwnMessage(message) {
			ui.clearSelectionState()
			ui.confirmDeleteMessage(message)
		}
	}
}

// selectionFocusLost ends selection when focus leaves the selected row for
// anything other than a re-render, e.g. a click on the input line.
func (ui *chatUI) selectionFocusLost(row *messageRow) {
	state := ui.messageActions()
	if state.refocusing || !state.selecting || row.messageID != state.selectedID {
		return
	}

	// A replaced row (re-render) is no longer registered; its successor
	// takes focus right after, so only the live row ends selection.
	if state.rows[row.messageID] != row {
		return
	}

	ui.clearSelectionState()
	ui.setStatus("")
}

// scrollRowIntoView scrolls the message list just enough to show row.
func (ui *chatUI) scrollRowIntoView(row *messageRow) {
	scroll := ui.messagesScroll
	if scroll == nil || scroll.Content == nil {
		return
	}

	contentHeight := scroll.Content.MinSize().Height
	viewportHeight := scroll.Size().Height

	offset := scrollOffsetToReveal(row.Position().Y, row.Size().Height, scroll.Offset.Y, viewportHeight, contentHeight)
	scroll.ScrollToOffset(fyne.NewPos(scroll.Offset.X, offset))
	ui.followLatest = offset >= contentHeight-viewportHeight-followLatestThreshold
}

// scrollOffsetToReveal returns the smallest scroll offset change that shows
// the span [top, top+height] in a viewport, clamped to the content.
func scrollOffsetToReveal(top, height, offset, viewport, content float32) float32 {
	switch {
	case top < offset:
		offset = top
	case top+height > offset+viewport:
		// Rows taller than the viewport show their top.
		offset = min(top+height-viewport, top)
	}

	return min(max(offset, 0), max(content-viewport, 0))
}

package main

import (
	"fmt"

	"fyne.io/fyne/v2"
)

// showPins fetches the open channel's pinned messages and lists them in a
// popup. Safe to call from any goroutine; the fetch runs in the background.
func (ui *chatUI) showPins() {
	channelID := ui.selectedChannelID
	if !channelID.IsValid() {
		ui.setStatus("open a channel first")

		return
	}

	ui.setStatus("loading pinned messages…")

	go func() {
		pinned, err := ui.session.Client.PinnedMessages(channelID)
		if err != nil {
			ui.setStatus(fmt.Sprintf("failed to load pins: %v", err))

			return
		}

		// The API returns pins newest first, which suits a pin board.
		items := make([]messageListItem, 0, len(pinned))
		for _, message := range pinned {
			items = append(items, messageListItem{message: message})
		}

		fyne.Do(func() {
			if ui.selectedChannelID != channelID {
				return
			}

			ui.setStatus("")
			ui.showMessageListPopup(fmt.Sprintf("Pinned messages (%d)", len(pinned)), items, "")
		})
	}()
}

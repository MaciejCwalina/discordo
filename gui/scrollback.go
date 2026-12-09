package main

import (
	"slices"
	"sync"
	"time"

	"fyne.io/fyne/v2"

	"github.com/ayn2op/arikawa/v3/discord"
)

// scrollbackPageSize is how many older messages each load-older request fetches.
const scrollbackPageSize = 50

// scrollbackTopThreshold is how close to the top of the viewport, in pixels,
// the user must scroll before older messages are fetched.
const scrollbackTopThreshold = float32(100)

// scrollbackPollInterval is how often the scrollback watcher checks the viewport.
const scrollbackPollInterval = 250 * time.Millisecond

// scrollbackState tracks the in-flight load and channels whose history has
// been fully consumed. It lives outside chatUI because the struct definition
// in chat.go belongs to another task.
type scrollbackState struct {
	mu                 sync.Mutex
	loadInFlight       bool
	exhaustedChannelID discord.ChannelID
}

// scrollbackLoader is the process-wide scrollback state; the app opens a
// single chatUI at a time.
var scrollbackLoader scrollbackState

// beginLoad claims the single scrollback slot for channelID. It reports
// whether the caller may proceed, skipping channels whose history is already
// known to be exhausted.
func (loader *scrollbackState) beginLoad(channelID discord.ChannelID) bool {
	loader.mu.Lock()
	defer loader.mu.Unlock()

	if loader.loadInFlight || loader.exhaustedChannelID == channelID {
		return false
	}

	loader.loadInFlight = true

	return true
}

// finishLoad releases the slot and records exhaustion when a page came back
// empty, so the watcher stops retrying a channel with no more history.
func (loader *scrollbackState) finishLoad(channelID discord.ChannelID, exhausted bool) {
	loader.mu.Lock()
	defer loader.mu.Unlock()

	loader.loadInFlight = false
	if exhausted {
		loader.exhaustedChannelID = channelID
	} else if loader.exhaustedChannelID == channelID {
		loader.exhaustedChannelID = 0
	}
}

// startScrollback begins watching the message viewport; when the user scrolls
// near the top it fetches the next page of older messages. Call once after
// the window is set up.
func (ui *chatUI) startScrollback() {
	go ui.scrollbackLoop()
}

// scrollbackLoop polls the viewport position until the UI stops.
func (ui *chatUI) scrollbackLoop() {
	ticker := time.NewTicker(scrollbackPollInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ui.stop:
			return
		case <-ticker.C:
			ui.maybeLoadOlderMessages()
		}
	}
}

// maybeLoadOlderMessages fetches one page of older messages when the viewport
// sits near the top with more history available.
func (ui *chatUI) maybeLoadOlderMessages() {
	channelID := ui.selectedChannelID
	if channelID == 0 {
		return
	}

	if !scrollbackLoader.beginLoad(channelID) {
		return
	}

	var oldestID discord.MessageID
	var atTop bool

	fyne.DoAndWait(func() {
		if len(ui.messages) == 0 {
			return
		}

		oldestID = ui.messages[0].ID

		contentHeight := ui.messagesBox.MinSize().Height
		viewportHeight := ui.messagesScroll.Size().Height
		offsetY := ui.messagesScroll.Offset.Y

		atTop = offsetY <= scrollbackTopThreshold && contentHeight > viewportHeight
	})

	if !atTop {
		scrollbackLoader.finishLoad(channelID, false)

		return
	}

	older, err := ui.session.Client.MessagesBefore(channelID, oldestID, scrollbackPageSize)
	if err != nil {
		ui.logger.Printf("scrollback fetch failed: %v", err)
		scrollbackLoader.finishLoad(channelID, false)

		return
	}

	if len(older) == 0 {
		scrollbackLoader.finishLoad(channelID, true)

		return
	}

	fyne.Do(func() {
		if ui.selectedChannelID != channelID {
			scrollbackLoader.finishLoad(channelID, false)

			return
		}

		contentHeightBefore := ui.messagesBox.MinSize().Height

		// MessagesBefore returns newest first; prepend oldest first so the
		// slice stays in ascending snowflake order.
		slices.Reverse(older)
		ui.messages = slices.Concat(older, ui.messages)

		ui.renderMessages()

		contentHeightAfter := ui.messagesBox.MinSize().Height

		// Shift the viewport down by the height of the prepended content so
		// the same messages stay on screen.
		offset := ui.messagesScroll.Offset
		offset.Y += contentHeightAfter - contentHeightBefore
		ui.messagesScroll.ScrollToOffset(offset)

		scrollbackLoader.finishLoad(channelID, false)
	})
}

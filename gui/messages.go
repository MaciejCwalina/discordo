package main

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"fyne.io/fyne/v2"

	"github.com/ayn2op/arikawa/v3/discord"
)

// updateHeader refreshes the channel header from the state cache.
func (ui *chatUI) updateHeader() {
	channelID := ui.selectedChannelID
	if channelID == 0 {
		fyne.Do(func() {
			ui.headerLabel.SetText("")
			ui.setPrompt("")
		})

		return
	}

	channel, err := ui.state.Channel(channelID)
	if err != nil {
		return
	}

	isDM := channel.Type == discord.DirectMessage

	name := channel.Name
	if isDM && len(channel.DMRecipients) > 0 {
		name = channel.DMRecipients[0].Username
	}

	prefix := "# "
	if isDM {
		prefix = "@ "
	}

	text := prefix + name
	if channel.Topic != "" {
		text += "  —  " + channel.Topic
	}

	fyne.Do(func() {
		ui.headerLabel.SetText(text)
		ui.setPrompt(strings.TrimSpace(prefix) + name)
	})
}

// onChannelSelected switches the message view to the chosen channel.
func (ui *chatUI) onChannelSelected(index int) {
	if index < 0 || index >= len(ui.channelEntries) {
		return
	}

	ui.openChannel(ui.channelEntries[index])
}

// openChannel shows a channel's messages, header and members. It does not
// touch the sidebar; jumpToChannel also moves the sidebar to it.
func (ui *chatUI) openChannel(entry sidebarEntry) {
	ui.cancelReply()
	ui.stopMessageSelection()
	ui.selectedChannelID = entry.channelID
	ui.noteChannelOpened(entry)
	ui.rememberOpenChannel(entry)
	ui.updateHeader()

	if entry.isDM {
		ui.members.SetGuild(0)
	} else {
		ui.members.SetGuild(entry.guildID)
	}

	go ui.members.Refresh()

	ui.showCachedMessages()
	go ui.refreshMessages()
}

// showCachedMessages renders whatever the state cache already holds for the
// selected channel so switching channels feels instant; a background REST
// refresh fills in anything the cache missed.
func (ui *chatUI) showCachedMessages() {
	channelID := ui.selectedChannelID

	cached, err := ui.state.Cabinet.Messages(channelID)
	if err != nil || len(cached) == 0 {
		return
	}

	// Snowflake IDs increase over time; sorting makes the order
	// deterministic regardless of how the store kept them.
	slices.SortStableFunc(cached, func(a, b discord.Message) int {
		return cmp.Compare(a.ID, b.ID)
	})

	fyne.Do(func() {
		if ui.selectedChannelID != channelID {
			return
		}

		ui.messages = cached
		ui.renderMessages()
		ui.scrollToLatest()
	})
}

// refreshMessages replaces the cached view with authoritative history.
func (ui *chatUI) refreshMessages() {
	channelID := ui.selectedChannelID

	messages, err := ui.session.Client.Messages(channelID, 50)
	fyne.Do(func() {
		if ui.selectedChannelID != channelID {
			return
		}

		if err != nil {
			ui.setStatus(fmt.Sprintf("failed to load messages: %v", err))

			return
		}

		// The API returns newest first; render oldest first.
		ui.messages = slices.Clone(messages)
		slices.Reverse(ui.messages)

		ui.renderMessages()
		ui.scrollToLatest()
	})
}

// renderMessages rebuilds the message list widget. Must run on the UI thread.
func (ui *chatUI) renderMessages() {
	ui.messagesBox.Objects = nil

	// Rows register themselves in newMessageRow; old rows are discarded.
	actions := ui.messageActions()
	actions.rows = map[discord.MessageID]*messageRow{}
	actions.hoveredRow = nil

	// Messages newer than the read marker from when the channel was opened
	// get a "new since you left" divider above the first of them.
	lastRead := ui.lastReadMessageID(ui.selectedChannelID)

	var previous *discord.Message
	for position := range ui.messages {
		message := ui.messages[position]
		if startsUnread(previous, message, lastRead) {
			ui.messagesBox.Add(newMessagesDividerLine())
		}

		for _, line := range ui.messageLines(previous, message) {
			ui.messagesBox.Add(line)
		}

		previous = &ui.messages[position]
	}

	ui.messagesBox.Refresh()
	ui.restoreMessageSelection()

	// Keep select mode's transcript in step with new messages.
	if ui.transcriptScroll.Visible() {
		ui.transcriptLabel.SetText(transcriptText(ui.messages))
	}
}

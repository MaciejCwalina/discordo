package main

import (
	"cmp"
	"fmt"
	"slices"

	"fyne.io/fyne/v2"

	"github.com/ayn2op/arikawa/v3/api"
	"github.com/ayn2op/arikawa/v3/discord"
)

// threadListLimit caps how many forum posts one popup fetches.
const threadListLimit = 25

// showThreads lists the threads under the open channel (or, inside a
// thread, its siblings) and opens the one picked.
func (ui *chatUI) showThreads() {
	ui.showThreadsIn(ui.selectedChannelID)
}

// showThreadsIn lists the threads under channelID, which need not be open:
// the sidebar can call it for a forum channel, which has no messages of its
// own. Forum posts come from the thread search API, text-channel threads
// from the state cache plus the guild's active threads. Safe to call from
// any goroutine.
func (ui *chatUI) showThreadsIn(channelID discord.ChannelID) {
	if !channelID.IsValid() {
		ui.setStatus("open a channel first")

		return
	}

	ui.setStatus("loading threads…")

	go func() {
		channel, err := ui.state.Channel(channelID)
		if err != nil {
			ui.setStatus(fmt.Sprintf("failed to load channel: %v", err))

			return
		}

		if !channel.GuildID.IsValid() {
			ui.setStatus("direct messages have no threads")

			return
		}

		// Inside a thread, list the parent's threads instead.
		parentID := channel.ID
		if channel.Type.IsThread() && channel.ParentID.IsValid() {
			parentID = channel.ParentID
		}

		threads := ui.collectThreads(channel.GuildID, parentID)

		parentName := channel.Name
		if parent, err := ui.state.Channel(parentID); err == nil {
			parentName = parent.Name
		}

		fyne.Do(func() {
			ui.setStatus("")
			ui.showThreadPicker(channel.GuildID, parentName, threads)
		})
	}()
}

// collectThreads gathers the threads under parentID from every source
// available, ignoring sources that fail. Runs off the UI thread.
func (ui *chatUI) collectThreads(guildID discord.GuildID, parentID discord.ChannelID) []discord.Channel {
	candidates := []discord.Channel{}

	if cached, err := ui.state.Channels(guildID); err == nil {
		candidates = append(candidates, cached...)
	}

	parent, err := ui.state.Channel(parentID)
	if err == nil && parent.Type == discord.GuildForum {
		// Forum posts are mostly not in the gateway cache; this is the
		// endpoint the official client uses for the forum view.
		response, err := ui.session.Client.SearchThreads(parentID, api.SearchThreadsData{
			SortBy:    api.LastMessageTime,
			SortOrder: api.SortDescending,
			Limit:     threadListLimit,
		})
		if err == nil {
			candidates = append(candidates, response.Threads...)
		} else {
			ui.logger.Printf("forum thread search failed: %v", err)
		}
	} else if active, err := ui.session.Client.ActiveThreads(guildID); err == nil && active != nil {
		candidates = append(candidates, active.Threads...)
	} else if err != nil {
		ui.logger.Printf("active threads failed: %v", err)
	}

	return threadsUnder(candidates, parentID)
}

// threadsUnder filters channels to unique threads of parentID, newest
// activity first.
func threadsUnder(channels []discord.Channel, parentID discord.ChannelID) []discord.Channel {
	seen := map[discord.ChannelID]bool{}
	threads := []discord.Channel{}

	for _, channel := range channels {
		if !channel.Type.IsThread() || channel.ParentID != parentID || seen[channel.ID] {
			continue
		}

		seen[channel.ID] = true
		threads = append(threads, channel)
	}

	// A thread without messages sorts by its own (creation) ID.
	slices.SortStableFunc(threads, func(a, b discord.Channel) int {
		return cmp.Compare(threadActivityID(b), threadActivityID(a))
	})

	return threads
}

// threadActivityID is the snowflake of a thread's latest activity.
func threadActivityID(thread discord.Channel) discord.Snowflake {
	if thread.LastMessageID.IsValid() {
		return discord.Snowflake(thread.LastMessageID)
	}

	return discord.Snowflake(thread.ID)
}

// showThreadPicker lists threads; picking one opens it. UI thread only.
func (ui *chatUI) showThreadPicker(guildID discord.GuildID, parentName string, threads []discord.Channel) {
	items := make([]pickerItem, 0, len(threads))
	for _, thread := range threads {
		entry := sidebarEntry{guildID: guildID, channelID: thread.ID, name: "» " + thread.Name}

		detail := ""
		if thread.ThreadMetadata != nil && thread.ThreadMetadata.Archived {
			detail = "archived"
		}

		if thread.MessageCount > 0 {
			if detail != "" {
				detail += " · "
			}

			detail += fmt.Sprintf("%d messages", thread.MessageCount)
		}

		items = append(items, pickerItem{
			label:  "» " + thread.Name,
			detail: detail,
			onPick: func() { ui.openChannel(entry) },
		})
	}

	ui.showPickerPopup(fmt.Sprintf("Threads in #%s (%d)", parentName, len(threads)), items, "")
}

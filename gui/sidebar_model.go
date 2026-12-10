package main

import (
	"slices"
	"strings"
	"sync"
	"sync/atomic"

	"fyne.io/fyne/v2"

	"github.com/ayn2op/arikawa/v3/api"
	"github.com/ayn2op/arikawa/v3/discord"
	"github.com/ayn2op/arikawa/v3/gateway"
)

// directSectionName is the header of the direct messages section, as in
// the mockup's "─ direct".
const directSectionName = "direct"

// sidebarModel holds the buffer tree's state that outlives one sync: which
// sections are expanded, the read state store and the cached per-section
// unread summaries.
type sidebarModel struct {
	readStates *readStateStore

	// expanded lists the open sections by guild ID; the DMs section uses
	// the zero ID. Servers start collapsed so ~40 of them fit on screen.
	// UI thread only.
	expanded map[discord.GuildID]bool

	// summaries caches each section's unread state for the headers and
	// rail badges. UI thread only.
	summaries map[discord.GuildID]readSummary

	// selectedRow is the list row currently highlighted, to avoid
	// re-selecting (and re-scrolling) on every refresh. UI thread only.
	selectedRow int

	// selectingProgrammatically is set while the sidebar moves the list
	// highlight itself, so the selection callback can ignore it. UI
	// thread only.
	selectingProgrammatically bool

	attachOnce   sync.Once
	redrawQueued atomic.Bool
}

// newSidebarModel creates a model with only the DMs section expanded.
func newSidebarModel() *sidebarModel {
	return &sidebarModel{
		readStates:  newReadStateStore(),
		expanded:    map[discord.GuildID]bool{0: true},
		summaries:   map[discord.GuildID]readSummary{},
		selectedRow: -1,
	}
}

// attach connects the model to the session once: it seeds read state from
// the READY payload already received (Open blocks until READY, so the
// handler below would miss it) and subscribes to the gateway events that
// move read markers.
func (model *sidebarModel) attach(ui *chatUI) {
	model.attachOnce.Do(func() {
		store := model.readStates
		store.sendAck = func(channelID discord.ChannelID, messageID discord.MessageID) {
			if err := ui.session.Client.Ack(channelID, messageID, &api.Ack{}); err != nil {
				ui.logger.Printf("ack %v/%v failed: %v", channelID, messageID, err)
			}
		}

		if ui.state == nil {
			return
		}

		store.loadReady(ui.state.Ready())

		// Set after seeding: the listener looks the model up again, which
		// would re-enter this sync.Once and deadlock.
		store.onChange = ui.requestSidebarRedraw

		// Sync handlers keep read state ordered with message events; they
		// only touch the store and queue UI work, so they never block.
		ui.state.AddSyncHandler(func(event *gateway.ReadyEvent) {
			store.loadReady(*event)
		})
		ui.state.AddSyncHandler(func(event *gateway.MessageAckEvent) {
			store.handleAck(event.ChannelID, event.MessageID)
		})
		ui.state.AddSyncHandler(func(event *gateway.UserGuildSettingsUpdateEvent) {
			store.applyGuildSetting(event.UserGuildSetting)
		})
		ui.state.AddSyncHandler(func(event *gateway.ChannelUnreadUpdateEvent) {
			latest := make(map[discord.ChannelID]discord.MessageID, len(event.ChannelUnreadUpdates))
			for _, update := range event.ChannelUnreadUpdates {
				latest[update.ID] = update.LastMessageID
			}

			store.noteLatest(latest)
			ui.requestSidebarRedraw()
		})
		ui.state.AddSyncHandler(func(event *gateway.MessageCreateEvent) {
			ui.handleReadStateMessage(event.Message)
		})
	})
}

// handleReadStateMessage updates unread markers for a new message and
// acks it straight away when the user is looking at its channel.
func (ui *chatUI) handleReadStateMessage(message discord.Message) {
	store := ui.sidebarModel().readStates
	selfID := store.selfUserID()

	var selfRoleIDs []discord.RoleID
	if message.GuildID.IsValid() && selfID.IsValid() {
		if member, err := ui.state.Cabinet.Member(message.GuildID, selfID); err == nil {
			selfRoleIDs = member.RoleIDs
		}
	}

	mentionsMe := messageMentionsUser(message, selfID, selfRoleIDs, store.isSuppressingEveryone(message.GuildID))
	store.handleMessage(message, mentionsMe)

	channelID := message.ChannelID
	fyne.Do(func() {
		if channelID == ui.selectedChannelID && ui.notifications.windowFocused.Load() {
			ui.markOpenChannelRead()
		}
	})

	// DMs are ordered by recent activity, and a message may be the first
	// in a DM the sidebar has not seen yet.
	if !message.GuildID.IsValid() {
		ui.requestSidebarSync()
	}
}

// requestSidebarRedraw schedules one repaint of unread markers on the UI
// thread, coalescing bursts of read state changes. Safe from any goroutine.
func (ui *chatUI) requestSidebarRedraw() {
	model := ui.sidebarModel()
	if !model.redrawQueued.CompareAndSwap(false, true) {
		return
	}

	fyne.Do(func() {
		model.redrawQueued.Store(false)
		ui.redrawSidebar()
	})
}

// redrawSidebar recomputes section summaries and repaints the visible
// rows and rail badges. Must run on the UI thread.
func (ui *chatUI) redrawSidebar() {
	model := ui.sidebarModel()
	model.summaries = model.readStates.summarize(ui.sidebarChannels)

	if ui.channelList != nil {
		ui.channelList.Refresh()
	}

	if ui.rail != nil {
		ui.rail.Refresh()
	}
}

// lastReadMessageID returns the newest message the user had read in a
// channel. For the open channel it is the marker from when it was opened,
// so a "new since you left" divider can be drawn after the channel has
// already been acked. Zero means unknown or never read.
func (ui *chatUI) lastReadMessageID(channelID discord.ChannelID) discord.MessageID {
	return ui.sidebarModel().readStates.lastReadMessageID(channelID)
}

// markOpenChannelRead marks the open channel read and acks it. Must run on
// the UI thread.
func (ui *chatUI) markOpenChannelRead() {
	channelID := ui.selectedChannelID
	if !channelID.IsValid() {
		return
	}

	store := ui.sidebarModel().readStates
	store.beginViewing(channelID)
	store.markRead(channelID)
}

// orderGuilds sorts guilds as the user arranged them in Discord: folder
// by folder from the user settings, then by guild positions, then any
// remaining guilds alphabetically. Folders are flattened; the tree shows
// servers only.
func orderGuilds(guilds []discord.Guild, settings *gateway.UserSettings) []discord.Guild {
	byID := make(map[discord.GuildID]discord.Guild, len(guilds))
	for _, guild := range guilds {
		byID[guild.ID] = guild
	}

	ordered := make([]discord.Guild, 0, len(guilds))
	placed := make(map[discord.GuildID]bool, len(guilds))
	place := func(guildID discord.GuildID) {
		if guild, ok := byID[guildID]; ok && !placed[guildID] {
			placed[guildID] = true
			ordered = append(ordered, guild)
		}
	}

	if settings != nil {
		for _, folder := range settings.GuildFolders {
			for _, guildID := range folder.GuildIDs {
				place(guildID)
			}
		}

		for _, guildID := range settings.GuildPositions {
			place(guildID)
		}
	}

	rest := make([]discord.Guild, 0, len(guilds)-len(ordered))
	for _, guild := range guilds {
		if !placed[guild.ID] {
			rest = append(rest, guild)
		}
	}

	slices.SortStableFunc(rest, func(a, b discord.Guild) int {
		return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
	})

	return append(ordered, rest...)
}

// buildSidebarRows flattens the buffer tree into list rows: a header per
// rail entry, followed by its channels when that section is expanded.
func buildSidebarRows(railEntries []railEntry, sidebarChannels map[discord.GuildID][]sidebarEntry, expanded map[discord.GuildID]bool) []sidebarEntry {
	rows := make([]sidebarEntry, 0, len(railEntries)*2)
	for _, rail := range railEntries {
		name := rail.Name
		if rail.IsDM {
			name = directSectionName
		}

		rows = append(rows, sidebarEntry{
			category: true,
			header:   true,
			isDM:     rail.IsDM,
			guildID:  rail.GuildID,
			name:     name,
		})

		if expanded[rail.GuildID] {
			rows = append(rows, sidebarChannels[rail.GuildID]...)
		}
	}

	return rows
}

// sidebarHeaderIndex returns the row of a section's header, or -1.
func sidebarHeaderIndex(rows []sidebarEntry, guildID discord.GuildID) int {
	return slices.IndexFunc(rows, func(entry sidebarEntry) bool {
		return entry.header && entry.guildID == guildID
	})
}

// sidebarChannelIndex returns the row of a channel, or -1.
func sidebarChannelIndex(rows []sidebarEntry, channelID discord.ChannelID) int {
	if !channelID.IsValid() {
		return -1
	}

	return slices.IndexFunc(rows, func(entry sidebarEntry) bool {
		return !entry.category && entry.channelID == channelID
	})
}

// privateChannelName names a DM by its recipient and a group DM by its
// own name, or failing that by its recipients' names.
func privateChannelName(channel discord.Channel) string {
	if channel.Type != discord.GroupDM {
		if len(channel.DMRecipients) > 0 {
			return channel.DMRecipients[0].Username
		}

		return "Direct Message"
	}

	if channel.Name != "" {
		return channel.Name
	}

	names := make([]string, 0, len(channel.DMRecipients))
	for _, recipient := range channel.DMRecipients {
		names = append(names, recipient.Username)
	}

	if len(names) == 0 {
		return "Group DM"
	}

	return strings.Join(names, ", ")
}

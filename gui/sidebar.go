package main

import (
	"cmp"
	"slices"
	"strings"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"github.com/ayn2op/arikawa/v3/discord"
)

// sidebarEntry identifies one row of the buffer tree: a section header
// (the direct messages section or a server), a category label, or a
// single channel. Headers and categories set category, so code looking for
// channels skips them.
type sidebarEntry struct {
	category  bool
	header    bool
	isDM      bool
	guildID   discord.GuildID
	channelID discord.ChannelID

	// parentID is a channel's category, used for category-level mutes.
	parentID discord.ChannelID
	name     string

	// forum marks a forum channel: it has no messages of its own, so
	// selecting it lists its posts (threads) instead of opening it.
	forum bool
}

// syncSidebar reloads servers and channels from state, in the user's
// Discord order, and rebuilds the rail and buffer tree.
func (ui *chatUI) syncSidebar() {
	model := ui.sidebarModel()

	guilds, err := ui.state.Guilds()
	if err != nil {
		ui.logger.Printf("guild sync failed: %v", err)
	}

	guilds = orderGuilds(guilds, ui.state.Ready().UserSettings)

	railEntries := []railEntry{{IsDM: true, Name: "Direct Messages"}}
	for _, guild := range guilds {
		railEntries = append(railEntries, railEntry{GuildID: guild.ID, Name: guild.Name})
	}

	latest := map[discord.ChannelID]discord.MessageID{}
	sidebarChannels := map[discord.GuildID][]sidebarEntry{0: ui.dmSidebarEntries(latest)}
	for _, guild := range guilds {
		sidebarChannels[guild.ID] = ui.guildSidebarEntries(guild.ID, latest)
	}

	model.readStates.noteLatest(latest)

	fyne.Do(func() {
		ui.railEntries = railEntries
		ui.sidebarChannels = sidebarChannels
		ui.rail.SetBadgeSource(ui.railBadge)
		ui.rail.SetEntries(railEntries)

		// Track the selection by identity: guilds joining or leaving
		// shift the indices.
		selectedIndex := slices.IndexFunc(railEntries, func(entry railEntry) bool {
			return entry.IsDM == ui.selectedRail.IsDM && entry.GuildID == ui.selectedRail.GuildID
		})
		if selectedIndex < 0 {
			selectedIndex = 0
			ui.selectedRail = railEntries[0]
		}

		ui.rail.SetSelectedIndex(selectedIndex)
		ui.rebuildSidebarRows()

		// Covers messages that arrived while the window was in the
		// background: they are read once the user is back.
		if ui.notifications.windowFocused.Load() {
			ui.markOpenChannelRead()
		}
	})
}

// showRailChannels reveals the open channel in the buffer tree: it expands
// the selected rail entry's section, highlights the channel and marks it
// read. jumpToChannel calls it after opening a channel. Must run on the UI
// thread.
func (ui *chatUI) showRailChannels() {
	model := ui.sidebarModel()
	model.expanded[ui.selectedRail.GuildID] = true

	ui.rebuildSidebarRows()
	ui.markOpenChannelRead()
}

// rebuildSidebarRows flattens the tree into the channel list and keeps the
// open channel highlighted. Must run on the UI thread.
func (ui *chatUI) rebuildSidebarRows() {
	model := ui.sidebarModel()

	ui.channelEntries = buildSidebarRows(ui.railEntries, ui.sidebarChannels, model.expanded)
	model.summaries = model.readStates.summarize(ui.sidebarChannels)

	if ui.channelList == nil {
		return
	}

	ui.channelList.Refresh()
	ui.rail.Refresh()

	selected := sidebarChannelIndex(ui.channelEntries, ui.selectedChannelID)
	if selected == model.selectedRow {
		return
	}

	// Re-selecting only on change: Select scrolls the row into view,
	// which would yank the list back on every periodic sync.
	model.selectedRow = selected
	model.selectingProgrammatically = true
	ui.channelList.UnselectAll()
	if selected >= 0 {
		ui.channelList.Select(selected)
	}
	model.selectingProgrammatically = false
}

// newSidebarList creates the buffer tree list: section headers toggle
// their section, channel rows open the channel.
func (ui *chatUI) newSidebarList() *widget.List {
	list := widget.NewList(
		func() int { return len(ui.channelEntries) },
		func() fyne.CanvasObject { return newSidebarRow() },
		func(id widget.ListItemID, item fyne.CanvasObject) {
			row, ok := item.(*sidebarRow)
			if !ok || id < 0 || id >= len(ui.channelEntries) {
				return
			}

			row.setLook(ui.sidebarRowLook(ui.channelEntries[id]))
		},
	)
	list.HideSeparators = true
	list.OnSelected = ui.onSidebarRowSelected

	return list
}

// sidebarRowLook computes a row's look from the model. Must run on the UI
// thread.
func (ui *chatUI) sidebarRowLook(entry sidebarEntry) sidebarRowLook {
	model := ui.sidebarModel()

	var status channelReadStatus
	if !entry.category {
		status = model.readStates.status(entry.channelID, entry.parentID)
	}

	open := !entry.category && entry.channelID == ui.selectedChannelID

	return lookForSidebarRow(entry, model.expanded[entry.guildID], status, model.summaries[entry.guildID], open)
}

// onSidebarRowSelected toggles a section when its header is clicked and
// opens a channel when a channel row is.
func (ui *chatUI) onSidebarRowSelected(id widget.ListItemID) {
	if id < 0 || id >= len(ui.channelEntries) {
		return
	}

	model := ui.sidebarModel()

	// Highlight moves made by rebuildSidebarRows are not user clicks and
	// must not move the rail or reopen anything.
	if model.selectingProgrammatically {
		return
	}

	entry := ui.channelEntries[id]
	ui.selectRailFor(entry.guildID)

	switch {
	case entry.header:
		model.expanded[entry.guildID] = !model.expanded[entry.guildID]

		// Drop the header's selection highlight; rebuilding re-selects
		// the open channel if it is still visible.
		model.selectedRow = -2
		ui.rebuildSidebarRows()
	case entry.category:
		model.selectedRow = -2
		ui.rebuildSidebarRows()
	case entry.forum:
		// Forums hold only posts; list them to pick one.
		model.selectedRow = -2
		ui.rebuildSidebarRows()
		ui.showThreadsIn(entry.channelID)
	case entry.channelID == ui.selectedChannelID:
		// Re-selecting the open channel after a refresh must not reload
		// its messages.
		model.selectedRow = id
	default:
		model.selectedRow = id

		// Capture the read marker before openChannel renders, so the
		// "new since you left" divider has it, then ack the channel.
		model.readStates.beginViewing(entry.channelID)
		ui.openChannel(entry)
		ui.markOpenChannelRead()
		ui.channelList.Refresh()
	}
}

// selectRailFor highlights the rail icon of a section. Must run on the UI
// thread.
func (ui *chatUI) selectRailFor(guildID discord.GuildID) {
	railIndex := slices.IndexFunc(ui.railEntries, func(rail railEntry) bool {
		return rail.GuildID == guildID
	})
	if railIndex < 0 {
		return
	}

	ui.selectedRail = ui.railEntries[railIndex]
	ui.rail.SetSelectedIndex(railIndex)
}

// railBadge reports a rail icon's unread dot and mention count from the
// cached section summaries. Must run on the UI thread.
func (ui *chatUI) railBadge(entry railEntry) railBadge {
	summary := ui.sidebarModel().summaries[entry.GuildID]

	return railBadge{unread: summary.unread, mentions: summary.mentions}
}

// dmSidebarEntries lists DMs and group DMs, most recently active first,
// recording each one's newest message ID in latest.
func (ui *chatUI) dmSidebarEntries(latest map[discord.ChannelID]discord.MessageID) []sidebarEntry {
	privateChannels, err := ui.state.PrivateChannels()
	if err != nil {
		ui.logger.Printf("private channel sync failed: %v", err)
	}

	store := ui.sidebarModel().readStates
	activity := make(map[discord.ChannelID]discord.MessageID, len(privateChannels))

	entries := make([]sidebarEntry, 0, len(privateChannels))
	for _, channel := range privateChannels {
		if channel.Type != discord.DirectMessage && channel.Type != discord.GroupDM {
			continue
		}

		latest[channel.ID] = channel.LastMessageID

		// A DM with no messages sorts by when it was created.
		activity[channel.ID] = max(channel.LastMessageID, store.latestMessageID(channel.ID), discord.MessageID(channel.ID))
		entries = append(entries, sidebarEntry{isDM: true, channelID: channel.ID, name: dmChannelName(channel)})
	}

	slices.SortStableFunc(entries, func(a, b sidebarEntry) int {
		return cmp.Or(cmp.Compare(activity[b.channelID], activity[a.channelID]), strings.Compare(a.name, b.name))
	})

	return entries
}

// guildSidebarEntries lists the text and announcement channels of a guild
// the user can see, in Discord's order: uncategorized channels first, then
// each category with its channels, all by position. Each channel's newest
// message ID is recorded in latest.
func (ui *chatUI) guildSidebarEntries(guildID discord.GuildID, latest map[discord.ChannelID]discord.MessageID) []sidebarEntry {
	channels, err := ui.state.Channels(guildID)
	if err != nil {
		ui.logger.Printf("channel sync failed for %v: %v", guildID, err)

		return nil
	}

	slices.SortStableFunc(channels, func(a, b discord.Channel) int {
		return cmp.Or(cmp.Compare(a.Position, b.Position), cmp.Compare(a.ID, b.ID))
	})

	canView := ui.channelVisibility(guildID)
	isChatChannel := func(channel discord.Channel) bool {
		switch channel.Type {
		case discord.GuildText, discord.GuildAnnouncement, discord.GuildForum:
			return canView(channel)
		default:
			return false
		}
	}

	channelEntry := func(channel discord.Channel) sidebarEntry {
		if channel.Type == discord.GuildForum {
			return sidebarEntry{guildID: guildID, channelID: channel.ID, parentID: channel.ParentID, name: "▤ " + channel.Name, forum: true}
		}

		latest[channel.ID] = channel.LastMessageID

		return sidebarEntry{guildID: guildID, channelID: channel.ID, parentID: channel.ParentID, name: "# " + channel.Name}
	}

	entries := []sidebarEntry{}
	for _, channel := range channels {
		if isChatChannel(channel) && !channel.ParentID.IsValid() {
			entries = append(entries, channelEntry(channel))
		}
	}

	for _, category := range channels {
		if category.Type != discord.GuildCategory {
			continue
		}

		children := []sidebarEntry{}
		for _, channel := range channels {
			if channel.ParentID == category.ID && isChatChannel(channel) {
				children = append(children, channelEntry(channel))
			}
		}

		// Categories holding only voice, forum or hidden channels add
		// nothing here.
		if len(children) == 0 {
			continue
		}

		entries = append(entries, sidebarEntry{category: true, guildID: guildID, channelID: category.ID, name: category.Name})
		entries = append(entries, children...)
	}

	return entries
}

// channelVisibility returns a filter for channels the user may view in a
// guild. It computes permissions from cached data only (state.Permissions
// would fall back to REST calls per channel); when the member or roles are
// not cached it lets everything through rather than hide real channels.
func (ui *chatUI) channelVisibility(guildID discord.GuildID) func(discord.Channel) bool {
	allowAll := func(discord.Channel) bool { return true }

	selfID := ui.sidebarModel().readStates.selfUserID()
	if !selfID.IsValid() {
		return allowAll
	}

	guild, err := ui.state.Cabinet.Guild(guildID)
	if err != nil {
		return allowAll
	}

	member, err := ui.state.Cabinet.Member(guildID, selfID)
	if err != nil {
		return allowAll
	}

	roles, err := ui.state.Cabinet.Roles(guildID)
	if err != nil {
		return allowAll
	}

	return func(channel discord.Channel) bool {
		return discord.CalcOverrides(*guild, channel, *member, roles).Has(discord.PermissionViewChannel)
	}
}

// sidebarSyncLoop keeps the sidebar fresh: promptly after relevant gateway
// events (debounced) and periodically as a backstop.
func (ui *chatUI) sidebarSyncLoop() {
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-ui.stop:
			return
		case <-ticker.C:
			ui.syncSidebar()
		case <-ui.sidebarSignal:
			// Coalesce bursts of events into a single refresh.
			time.Sleep(300 * time.Millisecond)

			draining := true
			for draining {
				draining = false
				select {
				case <-ui.sidebarSignal:
					draining = true
				default:
				}
			}

			ui.syncSidebar()
		}
	}
}

// requestSidebarSync asks for a debounced sidebar refresh.
func (ui *chatUI) requestSidebarSync() {
	select {
	case ui.sidebarSignal <- struct{}{}:
	default:
	}
}

// onRailSelected expands that rail entry's section in the buffer tree and
// scrolls its header to the top.
func (ui *chatUI) onRailSelected(index int) {
	if index < 0 || index >= len(ui.railEntries) {
		return
	}

	model := ui.sidebarModel()
	ui.selectedRail = ui.railEntries[index]
	ui.rail.SetSelectedIndex(index)
	model.expanded[ui.selectedRail.GuildID] = true
	ui.rebuildSidebarRows()

	header := sidebarHeaderIndex(ui.channelEntries, ui.selectedRail.GuildID)
	if header >= 0 && ui.channelList != nil {
		// The list lays rows out at one height plus padding, so a row's
		// offset is its index times that pitch.
		rowPitch := newSidebarRow().MinSize().Height + theme.Padding()
		ui.channelList.ScrollToOffset(float32(header) * rowPitch)
	}
}

// dmChannelName renders a DM or group DM row's name, "@" plus the
// recipient or group name; /name commands match on it.
func dmChannelName(channel discord.Channel) string {
	return "@" + privateChannelName(channel)
}

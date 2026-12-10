package main

import (
	"slices"
	"sync"
	"time"

	"github.com/ayn2op/arikawa/v3/discord"
	"github.com/ayn2op/arikawa/v3/gateway"
)

// readStateAckDelay batches acks: a busy open channel would otherwise send
// one ack per incoming message, and Discord rate-limits the ack endpoint.
const readStateAckDelay = 750 * time.Millisecond

// channelReadState is what the client knows about one channel's unread
// state: the newest message it has seen announced, the newest message the
// user has read, and the unread mentions since then.
type channelReadState struct {
	lastRead discord.MessageID
	latest   discord.MessageID
	mentions int

	// tracked is set once the channel has a read state from READY, an ack
	// or a message seen this session. Untracked channels count as read,
	// as in ningen: Discord omits read states for channels never visited,
	// and lighting up every one of them would make unread markers useless.
	tracked bool
}

// readSummary aggregates the unread state of a group of channels, such as
// a server or the direct messages section.
type readSummary struct {
	unread   bool
	mentions int
}

// channelReadStatus is how one channel row should be drawn.
type channelReadStatus struct {
	unread   bool
	mentions int
	muted    bool
}

// readStateStore tracks per-channel read markers, mention counts and mute
// settings. It is fed from the READY payload and gateway events on the
// gateway goroutine and read by the UI thread, so every method locks.
type readStateStore struct {
	mutex sync.Mutex

	selfID   discord.UserID
	channels map[discord.ChannelID]*channelReadState

	mutedGuilds      map[discord.GuildID]bool
	mutedChannels    map[discord.ChannelID]bool
	suppressEveryone map[discord.GuildID]bool

	// anchorChannelID and anchorMessageID remember the read marker of the
	// open channel as it was when the user opened it, so the "new since
	// you left" divider survives the ack sent on opening.
	anchorChannelID discord.ChannelID
	anchorMessageID discord.MessageID

	pendingAcks map[discord.ChannelID]discord.MessageID
	ackTimer    *time.Timer

	// sendAck posts an ack to Discord; nil disables acking (tests).
	sendAck func(channelID discord.ChannelID, messageID discord.MessageID)

	// onChange is told when anything that affects unread markers changed.
	onChange func()

	// now is the clock used for mute expiry; replaceable in tests.
	now func() time.Time
}

// newReadStateStore creates an empty store with no ack sender.
func newReadStateStore() *readStateStore {
	return &readStateStore{
		channels:         map[discord.ChannelID]*channelReadState{},
		mutedGuilds:      map[discord.GuildID]bool{},
		mutedChannels:    map[discord.ChannelID]bool{},
		suppressEveryone: map[discord.GuildID]bool{},
		pendingAcks:      map[discord.ChannelID]discord.MessageID{},
		now:              time.Now,
	}
}

// changed notifies the listener outside the lock, so the listener may
// call back into the store.
func (store *readStateStore) changed() {
	if store.onChange != nil {
		store.onChange()
	}
}

// channel returns the entry for channelID, creating it. Caller holds the lock.
func (store *readStateStore) channel(channelID discord.ChannelID) *channelReadState {
	state, ok := store.channels[channelID]
	if !ok {
		state = &channelReadState{}
		store.channels[channelID] = state
	}

	return state
}

// loadReady replaces all read and mute state with the READY payload's.
func (store *readStateStore) loadReady(ready gateway.ReadyEvent) {
	store.mutex.Lock()

	store.selfID = ready.User.ID

	// Keep the latest-message cursors learned from channel syncs; only
	// the read side is authoritative in READY.
	for _, state := range store.channels {
		state.lastRead = 0
		state.mentions = 0
		state.tracked = false
	}

	for _, readState := range ready.ReadStates {
		// Non-channel read states (guild events, notification centre)
		// share the ID space but are not channels.
		if readState.Type != gateway.ReadStateTypeChannel {
			continue
		}

		state := store.channel(readState.ChannelID)
		state.lastRead = readState.LastMessageID
		state.mentions = readState.MentionCount
		state.tracked = true
	}

	clear(store.mutedGuilds)
	clear(store.mutedChannels)
	clear(store.suppressEveryone)
	for _, setting := range ready.UserGuildSettings {
		store.applyGuildSettingLocked(setting)
	}

	store.mutex.Unlock()
	store.changed()
}

// applyGuildSetting records a guild's mute settings from a
// USER_GUILD_SETTINGS_UPDATE event.
func (store *readStateStore) applyGuildSetting(setting gateway.UserGuildSetting) {
	store.mutex.Lock()
	store.applyGuildSettingLocked(setting)
	store.mutex.Unlock()
	store.changed()
}

// applyGuildSettingLocked records one guild's settings. Caller holds the lock.
func (store *readStateStore) applyGuildSettingLocked(setting gateway.UserGuildSetting) {
	store.mutedGuilds[setting.GuildID] = store.isMuteActive(setting.Muted, setting.MuteConfig)
	store.suppressEveryone[setting.GuildID] = setting.SuppressEveryone

	for _, override := range setting.ChannelOverrides {
		store.mutedChannels[override.ChannelID] = store.isMuteActive(override.Muted, override.MuteConfig)
	}
}

// isMuteActive reports whether a mute is in effect: timed mutes carry an
// end time after which Discord treats them as lifted.
func (store *readStateStore) isMuteActive(muted bool, config *gateway.UserMuteConfig) bool {
	if !muted {
		return false
	}

	if config == nil || !config.EndTime.IsValid() {
		return true
	}

	return config.EndTime.Time().After(store.now())
}

// noteLatest records the newest message IDs known for channels, as found in
// the channel cache during a sidebar sync. It never moves a cursor back and
// does not notify: the sync redraws anyway.
func (store *readStateStore) noteLatest(latest map[discord.ChannelID]discord.MessageID) {
	store.mutex.Lock()
	defer store.mutex.Unlock()

	for channelID, messageID := range latest {
		if !messageID.IsValid() {
			continue
		}

		state := store.channel(channelID)
		state.latest = max(state.latest, messageID)
	}
}

// latestMessageID returns the newest message ID known for a channel.
func (store *readStateStore) latestMessageID(channelID discord.ChannelID) discord.MessageID {
	store.mutex.Lock()
	defer store.mutex.Unlock()

	if state, ok := store.channels[channelID]; ok {
		return state.latest
	}

	return 0
}

// selfUserID returns the logged-in user's ID from READY.
func (store *readStateStore) selfUserID() discord.UserID {
	store.mutex.Lock()
	defer store.mutex.Unlock()

	return store.selfID
}

// isSuppressingEveryone reports whether @everyone pings are muted in a guild.
func (store *readStateStore) isSuppressingEveryone(guildID discord.GuildID) bool {
	store.mutex.Lock()
	defer store.mutex.Unlock()

	return store.suppressEveryone[guildID]
}

// handleMessage advances a channel's cursor for a newly created message.
// Your own messages count as read, as Discord's servers record them so.
func (store *readStateStore) handleMessage(message discord.Message, mentionsMe bool) {
	store.mutex.Lock()

	state := store.channel(message.ChannelID)
	state.latest = max(state.latest, message.ID)
	state.tracked = true

	if message.Author.ID == store.selfID && store.selfID.IsValid() {
		state.lastRead = max(state.lastRead, message.ID)
		state.mentions = 0
	} else if mentionsMe {
		state.mentions++
	}

	store.mutex.Unlock()
	store.changed()
}

// handleAck applies a MESSAGE_ACK, which arrives when this or another
// client read a channel. An ack behind the newest message is a "mark
// unread" from another client, so mentions are only cleared when it
// covers everything.
func (store *readStateStore) handleAck(channelID discord.ChannelID, messageID discord.MessageID) {
	store.mutex.Lock()

	state := store.channel(channelID)
	state.lastRead = messageID
	state.tracked = true
	state.latest = max(state.latest, messageID)

	if messageID >= state.latest {
		state.mentions = 0
	}

	store.mutex.Unlock()
	store.changed()
}

// beginViewing remembers the channel's read marker before it is marked
// read, for lastReadMessageID. Re-opening the channel already being viewed
// keeps the original marker.
func (store *readStateStore) beginViewing(channelID discord.ChannelID) {
	store.mutex.Lock()
	defer store.mutex.Unlock()

	if store.anchorChannelID == channelID {
		return
	}

	store.anchorChannelID = channelID
	store.anchorMessageID = 0
	if state, ok := store.channels[channelID]; ok {
		store.anchorMessageID = state.lastRead
	}
}

// lastReadMessageID returns the last message the user had read in a
// channel; for the open channel, as it was when it was opened.
func (store *readStateStore) lastReadMessageID(channelID discord.ChannelID) discord.MessageID {
	store.mutex.Lock()
	defer store.mutex.Unlock()

	if channelID == store.anchorChannelID {
		return store.anchorMessageID
	}

	if state, ok := store.channels[channelID]; ok {
		return state.lastRead
	}

	return 0
}

// markRead marks everything in a channel read and queues an ack to Discord.
// It does nothing when the channel is already read, so it is cheap to call
// on every opportunity.
func (store *readStateStore) markRead(channelID discord.ChannelID) {
	store.mutex.Lock()

	state := store.channel(channelID)
	if state.lastRead >= state.latest && state.mentions == 0 {
		store.mutex.Unlock()

		return
	}

	state.lastRead = max(state.lastRead, state.latest)
	state.mentions = 0
	state.tracked = true

	if state.latest.IsValid() && store.sendAck != nil {
		store.pendingAcks[channelID] = state.latest
		if store.ackTimer == nil {
			store.ackTimer = time.AfterFunc(readStateAckDelay, store.flushAcks)
		}
	}

	store.mutex.Unlock()
	store.changed()
}

// flushAcks sends every queued ack. Runs on the ack timer's goroutine.
func (store *readStateStore) flushAcks() {
	store.mutex.Lock()
	pending := store.pendingAcks
	store.pendingAcks = map[discord.ChannelID]discord.MessageID{}
	store.ackTimer = nil
	sendAck := store.sendAck
	store.mutex.Unlock()

	if sendAck == nil {
		return
	}

	for channelID, messageID := range pending {
		sendAck(channelID, messageID)
	}
}

// isMuted reports whether a channel is muted directly or through its
// category. Caller holds the lock.
func (store *readStateStore) isMutedLocked(channelID, parentID discord.ChannelID) bool {
	return store.mutedChannels[channelID] || parentID.IsValid() && store.mutedChannels[parentID]
}

// statusLocked computes a channel row's status. Caller holds the lock.
func (store *readStateStore) statusLocked(channelID, parentID discord.ChannelID) channelReadStatus {
	status := channelReadStatus{muted: store.isMutedLocked(channelID, parentID)}

	state, ok := store.channels[channelID]
	if !ok || !state.tracked {
		return status
	}

	status.mentions = state.mentions

	// Muted channels only surface mentions, like Discord's client.
	status.unread = !status.muted && state.latest > state.lastRead

	return status
}

// status returns how a channel row should be drawn.
func (store *readStateStore) status(channelID, parentID discord.ChannelID) channelReadStatus {
	store.mutex.Lock()
	defer store.mutex.Unlock()

	return store.statusLocked(channelID, parentID)
}

// summarize aggregates the unread state of each group of sidebar entries,
// keyed like the sidebar map (DMs under the zero guild ID), under a single
// lock so redraws stay cheap with thousands of channels.
func (store *readStateStore) summarize(groups map[discord.GuildID][]sidebarEntry) map[discord.GuildID]readSummary {
	store.mutex.Lock()
	defer store.mutex.Unlock()

	summaries := make(map[discord.GuildID]readSummary, len(groups))
	for guildID, entries := range groups {
		var summary readSummary
		for _, entry := range entries {
			if entry.category {
				continue
			}

			status := store.statusLocked(entry.channelID, entry.parentID)
			summary.mentions += status.mentions
			summary.unread = summary.unread || status.unread
		}

		// A muted server only shows its mentions.
		if guildID.IsValid() && store.mutedGuilds[guildID] {
			summary.unread = false
		}

		summary.unread = summary.unread || summary.mentions > 0
		summaries[guildID] = summary
	}

	return summaries
}

// messageMentionsUser reports whether a message should count as a mention
// of the user: any DM or group DM message, a direct @mention, an
// @everyone/@here unless suppressed, or a mention of one of their roles.
func messageMentionsUser(message discord.Message, selfID discord.UserID, selfRoleIDs []discord.RoleID, suppressEveryone bool) bool {
	if !selfID.IsValid() || message.Author.ID == selfID {
		return false
	}

	if !message.GuildID.IsValid() {
		return true
	}

	if message.MentionEveryone && !suppressEveryone {
		return true
	}

	for _, mentioned := range message.Mentions {
		if mentioned.ID == selfID {
			return true
		}
	}

	for _, roleID := range message.MentionRoleIDs {
		if slices.Contains(selfRoleIDs, roleID) {
			return true
		}
	}

	return false
}

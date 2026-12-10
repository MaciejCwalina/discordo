package main

import (
	"slices"
	"sync"
	"time"

	"github.com/ayn2op/arikawa/v3/discord"
	"github.com/ayn2op/arikawa/v3/gateway"
	"github.com/ayn2op/arikawa/v3/state"
)

// muteSettings mirrors the account's Discord notification settings (guild
// mutes, channel overrides, @everyone/role suppression, notification
// levels). It is fed by READY and USER_GUILD_SETTINGS_UPDATE; the logic
// follows ningen's states/mute and State.MessageMentions without changing
// the app's *state.State to ningen's type.
type muteSettings struct {
	mutex    sync.RWMutex
	guilds   map[discord.GuildID]gateway.UserGuildSetting
	channels map[discord.ChannelID]gateway.UserChannelOverride
}

// newMuteSettings returns an empty store: nothing muted, defaults apply.
func newMuteSettings() *muteSettings {
	return &muteSettings{
		guilds:   map[discord.GuildID]gateway.UserGuildSetting{},
		channels: map[discord.ChannelID]gateway.UserChannelOverride{},
	}
}

// applyReady replaces everything with READY's snapshot; a full re-identify
// sends a fresh READY, so stale entries must not survive it.
func (mutes *muteSettings) applyReady(ready *gateway.ReadyEvent) {
	mutes.mutex.Lock()
	defer mutes.mutex.Unlock()

	clear(mutes.guilds)
	clear(mutes.channels)

	for _, guildSetting := range ready.UserGuildSettings {
		mutes.storeLocked(guildSetting)
	}
}

// applyUpdate stores one guild's (or, with a null guild, the DMs') new
// settings from USER_GUILD_SETTINGS_UPDATE.
func (mutes *muteSettings) applyUpdate(update *gateway.UserGuildSettingsUpdateEvent) {
	mutes.mutex.Lock()
	defer mutes.mutex.Unlock()

	mutes.storeLocked(update.UserGuildSetting)
}

// storeLocked records a guild setting and its channel overrides. DM
// overrides arrive under a null guild ID; channel overrides are keyed by
// channel alone, so they are found without knowing the guild.
func (mutes *muteSettings) storeLocked(guildSetting gateway.UserGuildSetting) {
	guildID := guildSetting.GuildID
	if guildID.IsNull() {
		guildID = 0
	}

	mutes.guilds[guildID] = guildSetting

	for _, override := range guildSetting.ChannelOverrides {
		mutes.channels[override.ChannelID] = override
	}
}

// guildSetting returns the stored setting for a guild, if any.
func (mutes *muteSettings) guildSetting(guildID discord.GuildID) (gateway.UserGuildSetting, bool) {
	mutes.mutex.RLock()
	defer mutes.mutex.RUnlock()

	setting, found := mutes.guilds[guildID]

	return setting, found
}

// channelOverride returns the stored override for a channel, if any.
func (mutes *muteSettings) channelOverride(channelID discord.ChannelID) (gateway.UserChannelOverride, bool) {
	if !channelID.IsValid() {
		return gateway.UserChannelOverride{}, false
	}

	mutes.mutex.RLock()
	defer mutes.mutex.RUnlock()

	override, found := mutes.channels[channelID]

	return override, found
}

// muteActive reports whether a muted flag is in force: a nil config or a
// -1 time window is a permanent mute, otherwise it ends at EndTime.
func muteActive(muted bool, config *gateway.UserMuteConfig, now time.Time) bool {
	if !muted {
		return false
	}

	if config == nil || config.SelectedTimeWindow == -1 {
		return true
	}

	return config.EndTime.Time().After(now)
}

// notifyReason is why a message would alert before mute settings apply.
type notifyReason int

const (
	notifyReasonNone notifyReason = iota
	// notifyReasonDM is any message in a DM or group DM.
	notifyReasonDM
	// notifyReasonDirect is a user mention or a reply to you.
	notifyReasonDirect
	// notifyReasonRole is a mention of a role you have.
	notifyReasonRole
	// notifyReasonEveryone is @everyone or @here.
	notifyReasonEveryone
)

// notifyReasonFor classifies message for meID, ignoring mute settings. The
// strongest reason wins so suppressing @everyone cannot hide a direct ping
// in the same message. Messages in the channel you are looking at, with
// the window focused, never alert.
func notifyReasonFor(message discord.Message, meID discord.UserID, myRoles []discord.RoleID, windowFocused bool, openChannelID discord.ChannelID) notifyReason {
	if !meID.IsValid() || message.Author.ID == meID {
		return notifyReasonNone
	}

	if windowFocused && message.ChannelID == openChannelID {
		return notifyReasonNone
	}

	if !message.GuildID.IsValid() {
		return notifyReasonDM
	}

	for _, mentioned := range message.Mentions {
		if mentioned.ID == meID {
			return notifyReasonDirect
		}
	}

	if message.ReferencedMessage != nil && message.ReferencedMessage.Author.ID == meID {
		return notifyReasonDirect
	}

	for _, roleID := range message.MentionRoleIDs {
		if slices.Contains(myRoles, roleID) {
			return notifyReasonRole
		}
	}

	if message.MentionEveryone {
		return notifyReasonEveryone
	}

	return notifyReasonNone
}

// channelScope is what the notification policy needs to know about the
// channel a message arrived in, resolved from the state cache by the
// caller so the policy itself stays pure.
type channelScope struct {
	channelID discord.ChannelID

	// parentID is the category of a channel, or the channel of a thread.
	parentID discord.ChannelID

	// isThread marks threads: they take their parent channel's override
	// (not a category's), adjusted by the thread member settings.
	isThread     bool
	threadMember *discord.ThreadMember

	// guildDefault is the guild's server-wide default notification level,
	// used when the user never changed the guild's settings.
	guildDefault gateway.UserNotification
}

// permits reports whether a message with the given reason may alert under
// the user's Discord settings. Muted guilds, channels and categories never
// alert (as in ningen); "nothing" blocks everything; "only mentions" and
// "all messages" both pass, because this app only alerts on mentions,
// replies and DMs anyway.
func (mutes *muteSettings) permits(message discord.Message, reason notifyReason, scope channelScope, now time.Time) bool {
	if reason == notifyReasonNone {
		return false
	}

	level, muted := mutes.channelLevel(scope, now)
	if muted {
		return false
	}

	if !message.GuildID.IsValid() {
		// DMs only have per-channel overrides.
		return level != gateway.NoNotifications
	}

	guildSetting, hasGuildSetting := mutes.guildSetting(message.GuildID)
	if hasGuildSetting && muteActive(guildSetting.Muted, guildSetting.MuteConfig, now) {
		return false
	}

	if level == gateway.GuildDefaults {
		level = scope.guildDefault
		if hasGuildSetting && guildSetting.Notifications != gateway.GuildDefaults {
			level = guildSetting.Notifications
		}
	}

	if level == gateway.NoNotifications {
		return false
	}

	switch reason {
	case notifyReasonEveryone:
		return !guildSetting.SuppressEveryone
	case notifyReasonRole:
		return !guildSetting.SuppressRoles
	}

	return true
}

// channelLevel resolves the channel-level notification level (GuildDefaults
// when nothing overrides it) and whether the channel is muted, walking to
// the category or, for threads, the parent channel.
func (mutes *muteSettings) channelLevel(scope channelScope, now time.Time) (gateway.UserNotification, bool) {
	level := gateway.GuildDefaults

	if scope.isThread {
		parentOverride, found := mutes.channelOverride(scope.parentID)
		if found {
			level = parentOverride.Notifications
		}

		muted := found && muteActive(parentOverride.Muted, parentOverride.MuteConfig, now)
		if member := scope.threadMember; member != nil {
			muted = muted || member.Muted

			switch {
			case member.Flags&discord.ThreadMemberAllMessages != 0:
				level = gateway.AllNotifications
			case member.Flags&discord.ThreadMemberOnlyMentions != 0:
				level = gateway.OnlyMentions
			case member.Flags&discord.ThreadMemberNoMessages != 0:
				level = gateway.NoNotifications
			}
		}

		return level, muted
	}

	override, found := mutes.channelOverride(scope.channelID)
	if found {
		if muteActive(override.Muted, override.MuteConfig, now) {
			return level, true
		}

		level = override.Notifications
	}

	// A muted category mutes its channels; its level applies when the
	// channel itself has none.
	categoryOverride, categoryFound := mutes.channelOverride(scope.parentID)
	if categoryFound {
		if muteActive(categoryOverride.Muted, categoryOverride.MuteConfig, now) {
			return level, true
		}

		if level == gateway.GuildDefaults {
			level = categoryOverride.Notifications
		}
	}

	return level, false
}

// muteSettingsByState associates each live session's state with its mute
// store. connect creates the store before the gateway opens (READY arrives
// inside Open, before any chatUI exists), and this registry lets notify.go
// find it without a new chatUI field.
var muteSettingsByState sync.Map // *state.State -> *muteSettings

// trackMuteSettings creates the mute store for discordState and subscribes
// it to the settings events. Call before opening the gateway.
func trackMuteSettings(discordState *state.State) *muteSettings {
	mutes := newMuteSettings()
	muteSettingsByState.Store(discordState, mutes)

	// Sync handlers keep READY and later updates in order.
	discordState.AddSyncHandler(func(ready *gateway.ReadyEvent) {
		mutes.applyReady(ready)
	})
	discordState.AddSyncHandler(func(update *gateway.UserGuildSettingsUpdateEvent) {
		mutes.applyUpdate(update)
	})

	return mutes
}

// muteSettingsFor returns the mute store for discordState, or an empty one
// (nothing muted) when the state was not created by connect.
func muteSettingsFor(discordState *state.State) *muteSettings {
	if stored, found := muteSettingsByState.Load(discordState); found {
		if mutes, ok := stored.(*muteSettings); ok {
			return mutes
		}
	}

	return newMuteSettings()
}

// forgetMuteSettings drops the store of a closed session.
func forgetMuteSettings(discordState *state.State) {
	muteSettingsByState.Delete(discordState)
}

// guildDefaultLevel maps a guild's server-wide default notification level
// to the user setting enum.
func guildDefaultLevel(level discord.Notification) gateway.UserNotification {
	if level == discord.OnlyMentions {
		return gateway.OnlyMentions
	}

	return gateway.AllNotifications
}

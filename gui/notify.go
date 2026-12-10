package main

import (
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"fyne.io/fyne/v2"

	"github.com/ayn2op/arikawa/v3/discord"
	"github.com/ayn2op/arikawa/v3/gateway"
)

// notifyBodyLimit caps the message preview shown in a notification.
const notifyBodyLimit = 200

// focusJumpWindow is how long after a notification refocusing the window
// still jumps to its channel. Fyne notifications have no click callback,
// so returning to the window soon after an alert stands in for a click;
// past this window the user is probably coming back for something else.
const focusJumpWindow = 30 * time.Second

// notifier decides which incoming messages raise a desktop notification.
// Fields are atomics or mutex-guarded: gateway events arrive off the UI
// thread.
type notifier struct {
	windowFocused atomic.Bool
	disabled      atomic.Bool

	// lastMutex guards the last notified channel and the focus jump.
	lastMutex sync.Mutex
	// lastGuildID and lastChannelID are where the last alert came from,
	// for /last and the focus jump.
	lastGuildID   discord.GuildID
	lastChannelID discord.ChannelID
	// focusJump, when set, runs once on the next window focus before
	// focusJumpDeadline.
	focusJump         func()
	focusJumpDeadline time.Time
}

// watchFocus tracks whether the app window has input focus, restores the
// persisted /notify toggle, and jumps to a fresh alert's channel when the
// window regains focus.
func (notifications *notifier) watchFocus(application fyne.App) {
	notifications.windowFocused.Store(true)
	notifications.disabled.Store(appSettings.NotificationsDisabled())

	application.Lifecycle().SetOnEnteredForeground(func() {
		notifications.windowFocused.Store(true)

		if jump := notifications.takeFocusJump(time.Now()); jump != nil {
			// Lifecycle callbacks may run outside a fyne.Do context.
			fyne.Do(jump)
		}
	})
	application.Lifecycle().SetOnExitedForeground(func() {
		notifications.windowFocused.Store(false)
	})
}

// recordNotified remembers an alert's channel and arms the focus jump.
func (notifications *notifier) recordNotified(guildID discord.GuildID, channelID discord.ChannelID, jump func(), now time.Time) {
	notifications.lastMutex.Lock()
	defer notifications.lastMutex.Unlock()

	notifications.lastGuildID = guildID
	notifications.lastChannelID = channelID
	notifications.focusJump = jump
	notifications.focusJumpDeadline = now.Add(focusJumpWindow)
}

// lastNotified returns the channel of the most recent alert.
func (notifications *notifier) lastNotified() (discord.GuildID, discord.ChannelID) {
	notifications.lastMutex.Lock()
	defer notifications.lastMutex.Unlock()

	return notifications.lastGuildID, notifications.lastChannelID
}

// takeFocusJump returns the armed focus jump if it has not expired, and
// disarms it either way so it fires at most once.
func (notifications *notifier) takeFocusJump(now time.Time) func() {
	notifications.lastMutex.Lock()
	defer notifications.lastMutex.Unlock()

	jump := notifications.focusJump
	notifications.focusJump = nil

	if jump == nil || now.After(notifications.focusJumpDeadline) {
		return nil
	}

	return jump
}

// disarm forgets the focus jump, e.g. on logout, so a stale chat UI is
// never driven from a lifecycle callback.
func (notifications *notifier) disarm() {
	notifications.lastMutex.Lock()
	defer notifications.lastMutex.Unlock()

	notifications.focusJump = nil
}

// shouldNotify reports whether a new message deserves an alert, before
// Discord mute settings apply: it is not yours, and it is a DM, mentions
// you or @everyone, or replies to you. Messages in the channel you are
// looking at, with the window focused, never alert.
func shouldNotify(message discord.Message, meID discord.UserID, windowFocused bool, openChannelID discord.ChannelID) bool {
	return notifyReasonFor(message, meID, nil, windowFocused, openChannelID) != notifyReasonNone
}

// maybeNotify raises a desktop notification for message if it qualifies
// and the user's Discord notification settings allow it. Runs on the
// gateway event goroutine.
func (ui *chatUI) maybeNotify(message discord.Message) {
	if ui.notifications.disabled.Load() {
		return
	}

	me, err := ui.state.Me()
	if err != nil {
		return
	}

	var myRoles []discord.RoleID
	if message.GuildID.IsValid() && len(message.MentionRoleIDs) > 0 {
		// Cabinet only: a REST member fetch per message would be far too
		// slow for the event loop.
		if member, err := ui.state.Cabinet.Member(message.GuildID, me.ID); err == nil {
			myRoles = member.RoleIDs
		}
	}

	reason := notifyReasonFor(message, me.ID, myRoles, ui.notifications.windowFocused.Load(), ui.selectedChannelID)
	if reason == notifyReasonNone {
		return
	}

	now := time.Now()
	if !muteSettingsFor(ui.state).permits(message, reason, ui.channelScopeFor(message), now) {
		return
	}

	body := truncateRunes(strings.TrimSpace(messagePlainText(message)), notifyBodyLimit)
	if body == "" {
		body = "sent an attachment"
	}

	ui.notifications.recordNotified(message.GuildID, message.ChannelID, ui.jumpToLastNotified, now)
	fyne.CurrentApp().SendNotification(fyne.NewNotification(ui.notificationTitle(message), body))
}

// channelScopeFor resolves the channel facts the mute policy needs from
// the state cache; unknown channels fall back to "no overrides".
func (ui *chatUI) channelScopeFor(message discord.Message) channelScope {
	scope := channelScope{channelID: message.ChannelID, guildDefault: gateway.AllNotifications}

	if channel, err := ui.state.Cabinet.Channel(message.ChannelID); err == nil {
		scope.parentID = channel.ParentID
		scope.isThread = channel.Type.IsThread()
		scope.threadMember = channel.ThreadMember
	}

	if message.GuildID.IsValid() {
		if guild, err := ui.state.Cabinet.Guild(message.GuildID); err == nil {
			scope.guildDefault = guildDefaultLevel(guild.Notification)
		}
	}

	return scope
}

// jumpToLastNotified opens the channel of the most recent desktop alert,
// standing in for clicking the notification (Fyne has no click callback).
// Must run on the UI thread.
func (ui *chatUI) jumpToLastNotified() {
	guildID, channelID := ui.notifications.lastNotified()
	if !channelID.IsValid() {
		ui.setStatus("no notifications yet")

		return
	}

	entry, found := ui.sidebarEntryForChannel(guildID, channelID)
	if !found {
		ui.setStatus("the last notified channel is no longer available")

		return
	}

	ui.jumpToChannel(entry)
}

// notificationTitle names the sender and where they wrote.
func (ui *chatUI) notificationTitle(message discord.Message) string {
	author := message.Author.DisplayOrUsername()

	if !message.GuildID.IsValid() {
		return author
	}

	channel, err := ui.state.Channel(message.ChannelID)
	if err != nil {
		return author
	}

	title := fmt.Sprintf("%s in #%s", author, channel.Name)
	if guild, err := ui.state.Guild(message.GuildID); err == nil {
		title += " (" + guild.Name + ")"
	}

	return title
}

// setNotifications handles /notify [on|off]; no argument toggles. The
// choice is persisted across runs.
func (ui *chatUI) setNotifications(argument string) {
	switch strings.ToLower(argument) {
	case "on":
		ui.notifications.disabled.Store(false)
	case "off":
		ui.notifications.disabled.Store(true)
	default:
		ui.notifications.disabled.Store(!ui.notifications.disabled.Load())
	}

	disabled := ui.notifications.disabled.Load()
	appSettings.SetNotificationsDisabled(disabled)

	if disabled {
		ui.setStatus("notifications off")
	} else {
		ui.setStatus("notifications on: DMs, mentions and replies to you (Discord mutes respected)")
	}
}

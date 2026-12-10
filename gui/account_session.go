package main

import (
	"slices"

	"fyne.io/fyne/v2"

	"github.com/ayn2op/arikawa/v3/discord"
)

// sidebarEntryForChannel finds the sidebar row for a channel, or builds one
// from the state cache when the sidebar has not been synced yet (as on
// startup, when the last channel is reopened). Must run on the UI thread.
func (ui *chatUI) sidebarEntryForChannel(guildID discord.GuildID, channelID discord.ChannelID) (sidebarEntry, bool) {
	// Category and header rows carry no channel ID, so matching the ID
	// alone finds the channel row.
	matchesChannel := func(entry sidebarEntry) bool {
		return entry.channelID == channelID
	}

	if index := slices.IndexFunc(ui.sidebarChannels[guildID], matchesChannel); index >= 0 {
		return ui.sidebarChannels[guildID][index], true
	}

	channel, err := ui.state.Cabinet.Channel(channelID)
	if err != nil {
		return sidebarEntry{}, false
	}

	if !channel.GuildID.IsValid() {
		return sidebarEntry{isDM: true, channelID: channel.ID, name: dmChannelName(*channel)}, true
	}

	return sidebarEntry{guildID: channel.GuildID, channelID: channel.ID, name: "# " + channel.Name}, true
}

// rememberOpenChannel persists the open channel so the next start reopens
// it. Call from openChannel.
func (ui *chatUI) rememberOpenChannel(entry sidebarEntry) {
	me, err := ui.state.Me()
	if err != nil {
		return
	}

	appSettings.SetLastChannel(me.ID, entry.guildID, entry.channelID)
}

// reopenLastChannel opens the channel this account had open last run, if
// it still exists. Must run on the UI thread, after syncSidebar.
func (ui *chatUI) reopenLastChannel() {
	me, err := ui.state.Me()
	if err != nil {
		return
	}

	saved, found := appSettings.LastChannel(me.ID)
	if !found {
		return
	}

	entry, found := ui.sidebarEntryForChannel(saved.GuildID, saved.ChannelID)
	if !found {
		return
	}

	// syncSidebar publishes the rail through fyne.Do; queue behind it so
	// jumpToChannel can select the matching rail entry.
	fyne.Do(func() { ui.jumpToChannel(entry) })
}

// applySavedLayout restores layout preferences, currently whether the
// sidebars are hidden. Must run on the UI thread after the layout exists.
func (ui *chatUI) applySavedLayout() {
	if !appSettings.SidebarsHidden() {
		return
	}

	for _, sidebar := range ui.sidebars {
		sidebar.Hide()
	}
}

// logout ends the session and returns the window to the login screen with
// a live QR code, so another account can sign in. The saved token is
// deleted so the next start does not log back in. Must run on the UI
// thread.
func (ui *chatUI) logout() {
	// Closing stop ends the watchdog, sidebar and scrollback loops. Guard
	// against a double logout closing it twice.
	select {
	case <-ui.stop:
	default:
		close(ui.stop)
	}

	ui.notifications.disarm()
	application := fyne.CurrentApp()
	application.Lifecycle().SetOnEnteredForeground(nil)
	application.Lifecycle().SetOnExitedForeground(nil)

	// The chat UI registered these on the window canvas; left in place
	// they would drive the dead UI from the login screen.
	canvas := ui.window.Canvas()
	canvas.RemoveShortcut(toggleSidebarsShortcut)
	canvas.RemoveShortcut(toggleSelectModeShortcut)
	ui.unregisterTabShortcuts(canvas)

	if ui.removeEventHandler != nil {
		ui.removeEventHandler()
	}
	ui.window.SetOnDropped(nil)

	if err := deleteSavedToken(); err != nil {
		ui.logger.Printf("logout: delete saved token: %v", err)
	}

	forgetMuteSettings(ui.state)

	// Closing the gateway waits on the network; keep it off the UI thread.
	discordSession := ui.session
	go func() {
		if err := discordSession.Close(); err != nil {
			ui.logger.Printf("logout: close session: %v", err)
		}
	}()

	login := newLoginUI(ui.window, ui.logger)
	login.startQRLogin()
}

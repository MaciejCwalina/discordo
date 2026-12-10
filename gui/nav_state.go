package main

import (
	"strings"
	"sync"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/driver/desktop"
	"fyne.io/fyne/v2/widget"

	"github.com/ayn2op/arikawa/v3/discord"
)

// quickSwitcherShortcut (Ctrl+K) opens the channel quick switcher.
var quickSwitcherShortcut = &desktop.CustomShortcut{KeyName: fyne.KeyK, Modifier: fyne.KeyModifierShortcutDefault}

// tabShortcutKeys are the keys that, with Alt, select buffer tabs 1…9.
var tabShortcutKeys = []fyne.KeyName{
	fyne.Key1, fyne.Key2, fyne.Key3, fyne.Key4, fyne.Key5,
	fyne.Key6, fyne.Key7, fyne.Key8, fyne.Key9,
}

// navActivity is a channel's unread state as shown on tabs and in the
// status bar's activity list.
type navActivity struct {
	unread   int
	mentions int
}

// hasActivity reports whether the channel has anything unread.
func (activity navActivity) hasActivity() bool {
	return activity.unread > 0 || activity.mentions > 0
}

// navState holds the quick switcher, buffer tabs and status bar state.
// Every field is touched only on the UI thread.
type navState struct {
	tabs navTabList

	// activity reports a channel's unread state. It is nil until a read
	// state source is wired in; nil means "no activity information".
	//
	// READ-STATE HOOK: set this from ui.readStates once that exists, and
	// call ui.refreshNavActivity() whenever read states change.
	activity func(sidebarEntry) navActivity

	tabsBox *fyne.Container

	statusLeft  *widget.RichText
	statusRight *widget.RichText

	username   string
	connection navConnectionState
	latency    time.Duration
	hasLatency bool

	switcherOpen bool
}

// navStates backs ui.navigation() so the navigation widgets compile
// without a chatUI field. Replace with a `nav *navState` field later.
var navStates sync.Map

// navigation returns the navigation state for this window, creating it on
// first use.
func (ui *chatUI) navigation() *navState {
	if existing, ok := navStates.Load(ui); ok {
		return existing.(*navState)
	}

	created, _ := navStates.LoadOrStore(ui, &navState{})

	return created.(*navState)
}

// activityFor returns a channel's unread state, or none when no read state
// source is wired in.
func (nav *navState) activityFor(entry sidebarEntry) navActivity {
	if nav.activity == nil {
		return navActivity{}
	}

	return nav.activity(entry)
}

// registerTabShortcuts adds Ctrl+K and Alt+1…Alt+9 to the window canvas.
// The canvas only sees them while no widget holds focus; the focused input
// line forwards them through handleNavShortcut instead.
func (ui *chatUI) registerTabShortcuts(canvas fyne.Canvas) {
	canvas.AddShortcut(quickSwitcherShortcut, func(shortcut fyne.Shortcut) {
		ui.handleNavShortcut(shortcut)
	})

	for _, key := range tabShortcutKeys {
		shortcut := &desktop.CustomShortcut{KeyName: key, Modifier: fyne.KeyModifierAlt}
		canvas.AddShortcut(shortcut, func(typed fyne.Shortcut) {
			ui.handleNavShortcut(typed)
		})
	}
}

// handleNavShortcut runs the navigation shortcuts and reports whether it
// consumed the shortcut. Must run on the UI thread.
func (ui *chatUI) handleNavShortcut(shortcut fyne.Shortcut) bool {
	if shortcut.ShortcutName() == quickSwitcherShortcut.ShortcutName() {
		ui.showQuickSwitcher()

		return true
	}

	tabNumber, ok := tabShortcutNumber(shortcut)
	if !ok {
		return false
	}

	ui.switchToTab(tabNumber)

	return true
}

// tabShortcutNumber maps an Alt+digit shortcut to its 1-based tab number.
func tabShortcutNumber(shortcut fyne.Shortcut) (int, bool) {
	custom, ok := shortcut.(*desktop.CustomShortcut)
	if !ok || custom.Modifier != fyne.KeyModifierAlt {
		return 0, false
	}

	for index, key := range tabShortcutKeys {
		if custom.KeyName == key {
			return index + 1, true
		}
	}

	return 0, false
}

// serverName looks up a guild's name from the rail. Must run on the UI
// thread.
func (ui *chatUI) serverName(guildID discord.GuildID) string {
	for _, entry := range ui.railEntries {
		if !entry.IsDM && entry.GuildID == guildID {
			return entry.Name
		}
	}

	return ""
}

// navChannelLabel renders a sidebar entry as "#general" or "@ana". Sidebar
// rows carry a "# " prefix for list alignment; the compact form drops the
// space.
func navChannelLabel(entry sidebarEntry) string {
	if strings.HasPrefix(entry.name, "# ") {
		return "#" + strings.TrimPrefix(entry.name, "# ")
	}

	return entry.name
}

package main

import (
	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/driver/desktop"
)

// unregisterTabShortcuts removes the Ctrl+K and Alt+1…9 window shortcuts,
// so a logged-out chat UI is not driven from the login screen.
func (ui *chatUI) unregisterTabShortcuts(canvas fyne.Canvas) {
	canvas.RemoveShortcut(quickSwitcherShortcut)

	for _, key := range tabShortcutKeys {
		canvas.RemoveShortcut(&desktop.CustomShortcut{KeyName: key, Modifier: fyne.KeyModifierAlt})
	}
}

// wireNavActivity feeds the sidebar's read states into the tab bar and
// status bar, and refreshes them whenever unread state changes.
func (ui *chatUI) wireNavActivity() {
	store := ui.sidebarModel().readStates

	ui.navigation().activity = func(entry sidebarEntry) navActivity {
		status := store.status(entry.channelID, entry.parentID)
		if status.muted && status.mentions == 0 {
			return navActivity{}
		}

		activity := navActivity{mentions: status.mentions}
		if status.unread {
			activity.unread = 1
		}

		return activity
	}

	store.mutex.Lock()
	sidebarRedraw := store.onChange
	store.onChange = func() {
		if sidebarRedraw != nil {
			sidebarRedraw()
		}

		fyne.Do(ui.refreshNavActivity)
	}
	store.mutex.Unlock()
}

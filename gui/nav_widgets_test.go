package main

import (
	"strings"
	"testing"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/test"

	"github.com/ayn2op/arikawa/v3/discord"
)

// TestNavWidgetsBuild renders the tabs and status bars against a test app
// and checks that opening channels updates both.
func TestNavWidgetsBuild(t *testing.T) {
	test.NewTempApp(t)

	ui := &chatUI{railEntries: []railEntry{{IsDM: true, Name: "Direct Messages"}, {GuildID: 7, Name: "Gophers"}}}
	tabs := ui.newNavTabsBar()
	status := ui.newNavStatusBar()
	test.NewTempWindow(t, container.NewVBox(tabs, status))

	ui.selectedChannelID = 2
	ui.noteChannelOpened(sidebarEntry{guildID: 7, channelID: 1, name: "# general"})
	ui.noteChannelOpened(sidebarEntry{guildID: 7, channelID: 2, name: "# go-dev"})
	ui.navigation().activity = func(entry sidebarEntry) navActivity {
		if entry.channelID == 1 {
			return navActivity{unread: 1, mentions: 1}
		}

		return navActivity{}
	}
	ui.refreshNavActivity()

	nav := ui.navigation()
	if got := len(nav.tabsBox.Objects); got != 2 {
		t.Fatalf("tab buttons = %d, want 2", got)
	}

	if got := segmentsText(nav.statusLeft.Segments); !strings.HasSuffix(got, "]  [2:Gophers/#go-dev]  [act: 1]") {
		t.Fatalf("status = %q", got)
	}
}

// TestQuickSwitcherFiltersAndCloses opens the switcher, types a query and
// closes it with Escape, without opening a channel.
func TestQuickSwitcherFiltersAndCloses(t *testing.T) {
	test.NewTempApp(t)

	ui := &chatUI{
		railEntries: []railEntry{{IsDM: true}, {GuildID: 7, Name: "Gophers"}},
		sidebarChannels: map[discord.GuildID][]sidebarEntry{
			0: {{category: true, name: "DIRECT MESSAGES"}, {isDM: true, channelID: 1, name: "@ana"}},
			7: {{guildID: 7, channelID: 2, name: "# general"}, {guildID: 7, channelID: 3, name: "# go-dev"}},
		},
		composerEntry: newCommandEntry(nil),
	}
	ui.window = test.NewTempWindow(t, ui.composerEntry)

	ui.showQuickSwitcher()
	if !ui.navigation().switcherOpen {
		t.Fatal("switcher did not open")
	}

	search, ok := ui.window.Canvas().Focused().(*navSwitcherEntry)
	if !ok {
		t.Fatalf("focused = %T, want the switcher search", ui.window.Canvas().Focused())
	}

	test.Type(search, "godev")
	search.TypedKey(&fyne.KeyEvent{Name: fyne.KeyDown})
	search.TypedKey(&fyne.KeyEvent{Name: fyne.KeyEscape})

	if ui.navigation().switcherOpen {
		t.Fatal("Escape did not close the switcher")
	}

	if ui.selectedChannelID != 0 {
		t.Fatal("closing must not open a channel")
	}
}

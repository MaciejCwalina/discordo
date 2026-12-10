package main

import (
	"testing"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/theme"
)

// TestSidebarRowLayout checks that long names are cut to leave room for
// the mention count inside the row.
func TestSidebarRowLayout(t *testing.T) {
	test.NewTempApp(t)

	row := newSidebarRow()
	test.NewTempWindow(t, row)
	row.Resize(fyne.NewSize(160, row.MinSize().Height))
	row.setLook(sidebarRowLook{text: "#a-very-long-channel-name-that-overflows", indent: sidebarChannelIndent, color: theme.ColorNamePrimary, bold: true, count: 12})

	countEnd := row.count.Position().X + row.count.MinSize().Width
	if countEnd > row.Size().Width {
		t.Errorf("count ends at %v, beyond row width %v", countEnd, row.Size().Width)
	}

	if row.count.Text != "12" {
		t.Errorf("count text = %q", row.count.Text)
	}

	if row.marker.Visible() {
		t.Error("marker visible on a channel that is not open")
	}
}

// TestServerRailBadges checks that rail icons pick up their badges and
// that the rail scrolls instead of growing with its entries.
func TestServerRailBadges(t *testing.T) {
	test.NewTempApp(t)

	rail := newServerRail()
	test.NewTempWindow(t, rail)

	entries := make([]railEntry, 40)
	for index := range entries {
		entries[index] = railEntry{GuildID: 1, Name: "Server"}
	}

	rail.SetBadgeSource(func(railEntry) railBadge { return railBadge{unread: true, mentions: 3} })
	rail.SetEntries(entries)

	if height := rail.MinSize().Height; height > 2*railIconSize+railPaddingTop*2 {
		t.Errorf("rail min height %v grows with entries", height)
	}

	renderer := test.TempWidgetRenderer(t, rail).(*serverRailRenderer)
	if len(renderer.column.Objects) != len(entries) {
		t.Fatalf("icons = %d, want %d", len(renderer.column.Objects), len(entries))
	}

	icon := renderer.column.Objects[0].(*serverRailIcon)
	if icon.badge.mentions != 3 || !icon.badge.unread {
		t.Errorf("icon badge = %+v", icon.badge)
	}

	iconRenderer := test.TempWidgetRenderer(t, icon).(*serverRailIconRenderer)
	if !iconRenderer.badge.Visible() || iconRenderer.badgeText.Text != "3" || !iconRenderer.unreadDot.Visible() {
		t.Errorf("badge visible=%v text=%q dot=%v", iconRenderer.badge.Visible(), iconRenderer.badgeText.Text, iconRenderer.unreadDot.Visible())
	}
}

package main

import (
	"slices"
	"testing"

	"fyne.io/fyne/v2/theme"

	"github.com/ayn2op/arikawa/v3/discord"
	"github.com/ayn2op/arikawa/v3/gateway"
)

func TestOrderGuilds(t *testing.T) {
	guilds := []discord.Guild{
		{ID: 1, Name: "zeta"},
		{ID: 2, Name: "Alpha"},
		{ID: 3, Name: "beta"},
		{ID: 4, Name: "gamma"},
	}

	guildIDs := func(ordered []discord.Guild) []discord.GuildID {
		ids := make([]discord.GuildID, len(ordered))
		for index, guild := range ordered {
			ids[index] = guild.ID
		}

		return ids
	}

	// Without settings, alphabetical ignoring case.
	if got := guildIDs(orderGuilds(guilds, nil)); !slices.Equal(got, []discord.GuildID{2, 3, 4, 1}) {
		t.Errorf("no settings: %v", got)
	}

	// Folders first, in order, then positions, then the rest; unknown
	// guild IDs are skipped.
	settings := &gateway.UserSettings{
		GuildFolders:   []gateway.GuildFolder{{GuildIDs: []discord.GuildID{4, 99}}, {GuildIDs: []discord.GuildID{1}}},
		GuildPositions: []discord.GuildID{3},
	}
	if got := guildIDs(orderGuilds(guilds, settings)); !slices.Equal(got, []discord.GuildID{4, 1, 3, 2}) {
		t.Errorf("with settings: %v", got)
	}
}

func TestBuildSidebarRows(t *testing.T) {
	railEntries := []railEntry{{IsDM: true, Name: "Direct Messages"}, {GuildID: 5, Name: "Gophers"}, {GuildID: 6, Name: "Rust"}}
	channels := map[discord.GuildID][]sidebarEntry{
		0: {{isDM: true, channelID: 1, name: "@ana"}},
		5: {{guildID: 5, channelID: 2, name: "# general"}},
		6: {{guildID: 6, channelID: 3, name: "# off-topic"}},
	}

	rows := buildSidebarRows(railEntries, channels, map[discord.GuildID]bool{0: true, 6: true})

	names := make([]string, len(rows))
	for index, row := range rows {
		names[index] = row.name
	}

	want := []string{"direct", "@ana", "Gophers", "Rust", "# off-topic"}
	if !slices.Equal(names, want) {
		t.Fatalf("rows = %v, want %v", names, want)
	}

	if !rows[2].header || !rows[2].category || rows[2].guildID != 5 {
		t.Errorf("server header row = %+v", rows[2])
	}

	if got := sidebarHeaderIndex(rows, 6); got != 3 {
		t.Errorf("sidebarHeaderIndex = %d, want 3", got)
	}

	if got := sidebarChannelIndex(rows, 3); got != 4 {
		t.Errorf("sidebarChannelIndex = %d, want 4", got)
	}

	if got := sidebarChannelIndex(rows, 2); got != -1 {
		t.Errorf("collapsed channel index = %d, want -1", got)
	}
}

func TestPrivateChannelName(t *testing.T) {
	cases := []struct {
		channel discord.Channel
		want    string
	}{
		{discord.Channel{Type: discord.DirectMessage, DMRecipients: []discord.User{{Username: "ana"}}}, "@ana"},
		{discord.Channel{Type: discord.DirectMessage}, "@Direct Message"},
		{discord.Channel{Type: discord.GroupDM, Name: "weekend"}, "@weekend"},
		{discord.Channel{Type: discord.GroupDM, DMRecipients: []discord.User{{Username: "ana"}, {Username: "tomek"}}}, "@ana, tomek"},
		{discord.Channel{Type: discord.GroupDM}, "@Group DM"},
	}

	for _, testCase := range cases {
		if got := dmChannelName(testCase.channel); got != testCase.want {
			t.Errorf("dmChannelName(%+v) = %q, want %q", testCase.channel, got, testCase.want)
		}
	}
}

func TestLookForSidebarRow(t *testing.T) {
	header := sidebarEntry{category: true, header: true, guildID: 5, name: "Rust PL"}
	channel := sidebarEntry{guildID: 5, channelID: 9, name: "# help"}

	cases := []struct {
		name     string
		entry    sidebarEntry
		expanded bool
		status   channelReadStatus
		summary  readSummary
		open     bool
		want     sidebarRowLook
	}{
		{"expanded header", header, true, channelReadStatus{}, readSummary{unread: true, mentions: 3}, false,
			sidebarRowLook{text: "─ Rust PL", color: theme.ColorNamePlaceHolder}},
		{"collapsed header with mentions", header, false, channelReadStatus{}, readSummary{unread: true, mentions: 3}, false,
			sidebarRowLook{text: "+ Rust PL", color: theme.ColorNameForeground, bold: true, count: 3}},
		{"collapsed read header", header, false, channelReadStatus{}, readSummary{}, false,
			sidebarRowLook{text: "+ Rust PL", color: theme.ColorNamePlaceHolder}},
		{"category", sidebarEntry{category: true, name: "Text Channels"}, true, channelReadStatus{}, readSummary{}, false,
			sidebarRowLook{text: "text channels", indent: sidebarCategoryIndent, color: theme.ColorNameDisabled}},
		{"read channel", channel, true, channelReadStatus{}, readSummary{}, false,
			sidebarRowLook{text: "#help", indent: sidebarChannelIndent, color: theme.ColorNamePlaceHolder}},
		{"unread channel", channel, true, channelReadStatus{unread: true}, readSummary{}, false,
			sidebarRowLook{text: "#help", indent: sidebarChannelIndent, color: theme.ColorNameForeground, bold: true}},
		{"mentioned channel", channel, true, channelReadStatus{unread: true, mentions: 2}, readSummary{}, false,
			sidebarRowLook{text: "#help", indent: sidebarChannelIndent, color: theme.ColorNamePrimary, bold: true, count: 2}},
		{"muted channel", channel, true, channelReadStatus{muted: true}, readSummary{}, false,
			sidebarRowLook{text: "#help", indent: sidebarChannelIndent, color: theme.ColorNameDisabled}},
		{"open channel", channel, true, channelReadStatus{unread: true}, readSummary{}, true,
			sidebarRowLook{text: "#help", indent: sidebarChannelIndent, color: theme.ColorNameForeground, bold: true, marked: true}},
	}

	for _, testCase := range cases {
		got := lookForSidebarRow(testCase.entry, testCase.expanded, testCase.status, testCase.summary, testCase.open)
		if got != testCase.want {
			t.Errorf("%s: got %+v, want %+v", testCase.name, got, testCase.want)
		}
	}
}

func TestTruncateToCells(t *testing.T) {
	cases := []struct {
		text  string
		cells int
		want  string
	}{
		{"#general", 20, "#general"},
		{"#general", 8, "#general"},
		{"#general", 5, "#gen…"},
		{"#general", 1, "…"},
		{"#general", -3, "…"},
		{"#żółć-chat", 4, "#żó…"},
	}

	for _, testCase := range cases {
		if got := truncateToCells(testCase.text, testCase.cells); got != testCase.want {
			t.Errorf("truncateToCells(%q, %d) = %q, want %q", testCase.text, testCase.cells, got, testCase.want)
		}
	}

	if got := mentionCountText(150); got != "99+" {
		t.Errorf("mentionCountText(150) = %q", got)
	}
}

package main

import (
	"testing"

	"github.com/ayn2op/arikawa/v3/discord"
)

func TestFindSidebarEntry(t *testing.T) {
	entries := []sidebarEntry{
		{category: true, name: "@ana"},
		{name: "@anakin", channelID: 1},
		{name: "@Ana", channelID: 2},
		{name: "# general", channelID: 3},
	}

	cases := []struct {
		query string
		want  int
		found bool
	}{
		{"@ana", 2, true},  // exact match beats the earlier prefix match
		{"@ANAK", 1, true}, // prefix, case-insensitive
		{"# gen", 3, true}, // channel prefix
		{"@bob", 0, false}, // no match
		{"@", 1, true},     // bare prefix picks the first channel row
	}

	for _, testCase := range cases {
		entry, found := findSidebarEntry(entries, testCase.query)
		if found != testCase.found || int(entry.channelID) != testCase.want {
			t.Errorf("findSidebarEntry(%q) = %d, %v; want %d, %v", testCase.query, entry.channelID, found, testCase.want, testCase.found)
		}
	}
}

func TestFileURIPaths(t *testing.T) {
	got := fileURIPaths("# comment\r\nfile:///home/me/My%20Pics/a.png\r\nhttps://example.com/b.png\nfile:///tmp/c.jpg\n")
	want := []string{"/home/me/My Pics/a.png", "/tmp/c.jpg"}

	if len(got) != len(want) {
		t.Fatalf("fileURIPaths = %q, want %q", got, want)
	}

	for index := range want {
		if got[index] != want[index] {
			t.Errorf("fileURIPaths[%d] = %q, want %q", index, got[index], want[index])
		}
	}
}

func TestFitWithin(t *testing.T) {
	cases := []struct {
		width, height, wantWidth, wantHeight float32
	}{
		{1600, 400, 400, 100}, // wide: width-bound
		{600, 1200, 150, 300}, // tall: height-bound
		{120, 80, 120, 80},    // small: never upscaled
	}

	for _, testCase := range cases {
		size := fitWithin(testCase.width, testCase.height, thumbnailMaxWidth, thumbnailMaxHeight)
		if size.Width != testCase.wantWidth || size.Height != testCase.wantHeight {
			t.Errorf("fitWithin(%v, %v) = %v, want %vx%v", testCase.width, testCase.height, size, testCase.wantWidth, testCase.wantHeight)
		}
	}
}

func TestShouldNotify(t *testing.T) {
	const me, other = discord.UserID(1), discord.UserID(2)

	mine := discord.Message{Author: discord.User{ID: me}}

	dm := discord.Message{ChannelID: 10, Author: discord.User{ID: other}}
	guildPlain := discord.Message{ChannelID: 20, GuildID: 5, Author: discord.User{ID: other}}
	mention := guildPlain
	mention.Mentions = []discord.GuildUser{{User: discord.User{ID: me}}}
	reply := guildPlain
	reply.ReferencedMessage = &mine
	own := discord.Message{ChannelID: 10, Author: discord.User{ID: me}}

	cases := []struct {
		name    string
		message discord.Message
		focused bool
		open    discord.ChannelID
		want    bool
	}{
		{"dm", dm, true, 99, true},
		{"plain guild message", guildPlain, false, 99, false},
		{"mention", mention, false, 99, true},
		{"reply to me", reply, false, 99, true},
		{"own message", own, false, 99, false},
		{"dm in open focused channel", dm, true, 10, false},
		{"dm in open channel, window unfocused", dm, false, 10, true},
	}

	for _, testCase := range cases {
		if got := shouldNotify(testCase.message, me, testCase.focused, testCase.open); got != testCase.want {
			t.Errorf("%s: shouldNotify = %v, want %v", testCase.name, got, testCase.want)
		}
	}
}

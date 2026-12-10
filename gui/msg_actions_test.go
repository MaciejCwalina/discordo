package main

import (
	"testing"

	"fyne.io/fyne/v2"

	"github.com/ayn2op/arikawa/v3/api"
	"github.com/ayn2op/arikawa/v3/discord"
)

// TestPointerLikelyInside checks the MouseOut prediction that tells a child
// taking hover apart from the pointer leaving the row.
func TestPointerLikelyInside(t *testing.T) {
	size := fyne.NewSize(400, 60)

	cases := []struct {
		name     string
		previous fyne.Position
		last     fyne.Position
		samples  int
		want     bool
	}{
		{"no samples", fyne.Position{}, fyne.Position{}, 0, false},
		{"slow move in the middle onto a chip", fyne.NewPos(100, 30), fyne.NewPos(101, 32), 5, true},
		{"leaving through the bottom", fyne.NewPos(100, 55), fyne.NewPos(100, 59), 5, false},
		{"leaving fast through the top", fyne.NewPos(100, 10), fyne.NewPos(100, 4), 5, false},
		{"leaving through the right", fyne.NewPos(396, 30), fyne.NewPos(399, 30), 5, false},
		{"single sample inside", fyne.Position{}, fyne.NewPos(200, 30), 1, true},
	}

	for _, testCase := range cases {
		got := pointerLikelyInside(testCase.previous, testCase.last, testCase.samples, size)
		if got != testCase.want {
			t.Errorf("%s: got %v, want %v", testCase.name, got, testCase.want)
		}
	}
}

// TestNeighbourMessageIndex covers selection movement and the fallback for a
// deleted selection.
func TestNeighbourMessageIndex(t *testing.T) {
	messages := []discord.Message{{ID: 10}, {ID: 20}, {ID: 30}}

	cases := []struct {
		name     string
		selected discord.MessageID
		fallback int
		delta    int
		want     int
	}{
		{"up from newest", 30, 2, -1, 1},
		{"down clamps at newest", 30, 2, 1, 2},
		{"up clamps at oldest", 10, 0, -5, 0},
		{"deleted selection uses fallback", 99, 1, 0, 1},
		{"stale fallback clamps", 99, 7, 0, 2},
	}

	for _, testCase := range cases {
		got := neighbourMessageIndex(messages, testCase.selected, testCase.fallback, testCase.delta)
		if got != testCase.want {
			t.Errorf("%s: got %d, want %d", testCase.name, got, testCase.want)
		}
	}

	if got := neighbourMessageIndex(nil, 1, 0, 0); got != -1 {
		t.Errorf("empty list: got %d, want -1", got)
	}
}

// TestScrollOffsetToReveal checks minimal scrolling to show a row.
func TestScrollOffsetToReveal(t *testing.T) {
	cases := []struct {
		name                                   string
		top, height, offset, viewport, content float32
		want                                   float32
	}{
		{"already visible", 100, 20, 50, 200, 1000, 50},
		{"above the viewport", 10, 20, 50, 200, 1000, 10},
		{"below the viewport", 400, 20, 50, 200, 1000, 220},
		{"taller than the viewport shows its top", 400, 500, 50, 200, 1000, 400},
		{"clamped to content end", 990, 10, 50, 200, 1000, 800},
		{"short content", 10, 10, 0, 200, 100, 0},
	}

	for _, testCase := range cases {
		got := scrollOffsetToReveal(testCase.top, testCase.height, testCase.offset, testCase.viewport, testCase.content)
		if got != testCase.want {
			t.Errorf("%s: got %v, want %v", testCase.name, got, testCase.want)
		}
	}
}

// TestSearchHits picks the middle (matching) message of each group.
func TestSearchHits(t *testing.T) {
	response := api.SearchResponse{Messages: [][]discord.Message{
		{{ID: 1}},
		{{ID: 2}, {ID: 3}, {ID: 4}, {ID: 5}, {ID: 6}},
		{},
	}}

	hits := searchHits(response)
	if len(hits) != 2 || hits[0].ID != 1 || hits[1].ID != 4 {
		t.Fatalf("unexpected hits: %+v", hits)
	}
}

// TestLocalMessageSearch matches text and author case-insensitively,
// newest first.
func TestLocalMessageSearch(t *testing.T) {
	messages := []discord.Message{
		{ID: 1, Content: "Hello world", Author: discord.User{Username: "alice"}},
		{ID: 2, Content: "unrelated", Author: discord.User{Username: "bob"}},
		{ID: 3, Content: "say HELLO", Author: discord.User{Username: "carol"}},
		{ID: 4, Content: "from bob's friend", Author: discord.User{Username: "dave"}},
	}

	hits := localMessageSearch(messages, "hello")
	if len(hits) != 2 || hits[0].ID != 3 || hits[1].ID != 1 {
		t.Fatalf("hello: unexpected hits: %+v", hits)
	}

	hits = localMessageSearch(messages, "BOB")
	if len(hits) != 2 || hits[0].ID != 4 || hits[1].ID != 2 {
		t.Fatalf("bob: unexpected hits: %+v", hits)
	}

	if hits := localMessageSearch(messages, "  "); len(hits) != 0 {
		t.Fatalf("blank query matched %d messages", len(hits))
	}
}

// TestThreadsUnder keeps unique threads of the parent, newest activity first.
func TestThreadsUnder(t *testing.T) {
	const parent discord.ChannelID = 100

	channels := []discord.Channel{
		{ID: 100, Type: discord.GuildText},
		{ID: 201, Type: discord.GuildPublicThread, ParentID: parent, LastMessageID: 500},
		{ID: 202, Type: discord.GuildPrivateThread, ParentID: parent},
		{ID: 203, Type: discord.GuildPublicThread, ParentID: 999, LastMessageID: 900},
		{ID: 204, Type: discord.GuildAnnouncementThread, ParentID: parent, LastMessageID: 700},
		{ID: 201, Type: discord.GuildPublicThread, ParentID: parent, LastMessageID: 500},
		{ID: 205, Type: discord.GuildText, ParentID: parent},
	}

	threads := threadsUnder(channels, parent)

	want := []discord.ChannelID{204, 201, 202}
	if len(threads) != len(want) {
		t.Fatalf("got %d threads, want %d: %+v", len(threads), len(want), threads)
	}

	for position, id := range want {
		if threads[position].ID != id {
			t.Errorf("position %d: got %d, want %d", position, threads[position].ID, id)
		}
	}
}

// TestLastLine returns the text after the final newline.
func TestLastLine(t *testing.T) {
	if got := lastLine("one\ntwo\nthree"); got != "three" {
		t.Errorf("got %q", got)
	}

	if got := lastLine("single"); got != "single" {
		t.Errorf("got %q", got)
	}
}

package main

import (
	"slices"
	"strings"
	"testing"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/driver/desktop"
	"fyne.io/fyne/v2/widget"

	"github.com/ayn2op/arikawa/v3/discord"
)

// tabEntry builds a guild channel sidebar row for tab tests.
func tabEntry(id discord.ChannelID) sidebarEntry {
	return sidebarEntry{channelID: id, name: "# c" + id.String()}
}

// tabIDs lists the channel IDs of a tab list in visible order.
func tabIDs(list navTabList) []discord.ChannelID {
	ids := []discord.ChannelID{}
	for _, tab := range list.tabs {
		ids = append(ids, tab.entry.channelID)
	}

	return ids
}

func TestNavTabListKeepsOpenOrder(t *testing.T) {
	var list navTabList
	list.note(tabEntry(1))
	list.note(tabEntry(2))
	list.note(tabEntry(3))
	list.note(tabEntry(1))

	got := tabIDs(list)
	want := []discord.ChannelID{1, 2, 3}
	if !slices.Equal(got, want) {
		t.Fatalf("tabs = %v, want %v", got, want)
	}

	if list.current != 1 {
		t.Fatalf("current = %v, want 1", list.current)
	}

	if number := list.numberOf(3); number != 3 {
		t.Fatalf("numberOf(3) = %d, want 3", number)
	}
}

func TestNavTabListEvictsLeastRecentlyUsed(t *testing.T) {
	var list navTabList
	for id := discord.ChannelID(1); id <= maxBufferTabs; id++ {
		list.note(tabEntry(id))
	}

	// Revisit 1 so 2 becomes the least recently used tab.
	list.note(tabEntry(1))
	list.note(tabEntry(100))

	if len(list.tabs) != maxBufferTabs {
		t.Fatalf("len = %d, want %d", len(list.tabs), maxBufferTabs)
	}

	if list.numberOf(2) != 0 {
		t.Fatalf("tab 2 should have been evicted: %v", tabIDs(list))
	}

	if list.numberOf(1) != 1 || list.numberOf(100) != maxBufferTabs {
		t.Fatalf("unexpected order: %v", tabIDs(list))
	}
}

func TestNavTabListAtAndClose(t *testing.T) {
	var list navTabList
	list.note(tabEntry(10))
	list.note(tabEntry(20))

	if entry, ok := list.at(2); !ok || entry.channelID != 20 {
		t.Fatalf("at(2) = %v, %v", entry, ok)
	}

	if _, ok := list.at(0); ok {
		t.Fatal("at(0) should not exist")
	}

	if _, ok := list.at(3); ok {
		t.Fatal("at(3) should not exist")
	}

	list.close(0)
	if got := tabIDs(list); !slices.Equal(got, []discord.ChannelID{20}) {
		t.Fatalf("after close tabs = %v", got)
	}

	list.close(5) // out of range is ignored
}

func TestNavFuzzyScore(t *testing.T) {
	if navFuzzyScore("xyz", "#general — Gophers") >= 0 {
		t.Fatal("non-matching query should score -1")
	}

	if navFuzzyScore("", "#general") != 0 {
		t.Fatal("empty query should match with 0")
	}

	if navFuzzyScore("gen goph", "#general — Gophers") < 0 {
		t.Fatal("multi-word query should match channel and server")
	}

	if navFuzzyScore("GNRL", "#general") < 0 {
		t.Fatal("subsequence match should be case-insensitive")
	}

	substring := navFuzzyScore("gen", "#general")
	subsequence := navFuzzyScore("gnl", "#general")
	if substring <= subsequence {
		t.Fatalf("substring %d should beat subsequence %d", substring, subsequence)
	}

	wordStart := navFuzzyScore("dev", "#go-dev")
	midWord := navFuzzyScore("dev", "#godevs")
	if wordStart <= midWord {
		t.Fatalf("word-start %d should beat mid-word %d", wordStart, midWord)
	}
}

func TestNavRankCandidates(t *testing.T) {
	candidates := []navCandidate{
		{label: "@ana", entry: sidebarEntry{channelID: 1}},
		{label: "#go-dev", server: "Gophers", entry: sidebarEntry{channelID: 2}},
		{label: "#go", server: "Gophers", entry: sidebarEntry{channelID: 3}, recency: 5},
		{label: "#general", server: "Rustaceans", entry: sidebarEntry{channelID: 4}, recency: 9},
	}

	ids := func(results []navCandidate) []discord.ChannelID {
		out := []discord.ChannelID{}
		for _, result := range results {
			out = append(out, result.entry.channelID)
		}

		return out
	}

	if got := ids(navRankCandidates("", candidates)); !slices.Equal(got, []discord.ChannelID{4, 3, 1, 2}) {
		t.Fatalf("empty query order = %v", got)
	}

	if got := ids(navRankCandidates("go", candidates)); len(got) == 0 || got[0] != 3 {
		t.Fatalf("\"go\" should rank #go first, got %v", got)
	}

	if got := ids(navRankCandidates("rust", candidates)); !slices.Equal(got, []discord.ChannelID{4}) {
		t.Fatalf("server-name query = %v", got)
	}

	if got := navRankCandidates("zzz", candidates); len(got) != 0 {
		t.Fatalf("no-match query = %v", got)
	}
}

func TestNavChannelLabel(t *testing.T) {
	if got := navChannelLabel(sidebarEntry{name: "# general"}); got != "#general" {
		t.Fatalf("guild label = %q", got)
	}

	if got := navChannelLabel(sidebarEntry{name: "@ana"}); got != "@ana" {
		t.Fatalf("DM label = %q", got)
	}
}

func TestNavStatusText(t *testing.T) {
	if got := navBufferLabel(2, "#go-dev", "Gophers"); got != "[2:Gophers/#go-dev]" {
		t.Fatalf("buffer label = %q", got)
	}

	if got := navBufferLabel(4, "@ana", ""); got != "[4:@ana]" {
		t.Fatalf("DM buffer label = %q", got)
	}

	if got := navClockText(time.Date(2026, 1, 1, 9, 5, 0, 0, time.UTC)); got != "[09:05]" {
		t.Fatalf("clock = %q", got)
	}

	cases := []struct {
		state      navConnectionState
		latency    time.Duration
		hasLatency bool
		want       string
	}{
		{navConnected, 42 * time.Millisecond, true, "gateway connected · 42 ms"},
		{navConnected, 0, false, "gateway connected"},
		{navReconnecting, 0, false, "gateway reconnecting…"},
		{navDisconnected, 0, false, "gateway disconnected"},
		{navConnecting, 0, false, "gateway connecting…"},
	}

	for _, testCase := range cases {
		if got := navConnectionText(testCase.state, testCase.latency, testCase.hasLatency); got != testCase.want {
			t.Errorf("navConnectionText(%v) = %q, want %q", testCase.state, got, testCase.want)
		}
	}

	segments := navStatusLeftSegments(time.Date(2026, 1, 1, 11, 7, 0, 0, time.UTC), "maciej", "[2:Gophers/#go-dev]", []int{3}, []int{5})
	if got := segmentsText(segments); got != "[11:07]  [maciej]  [2:Gophers/#go-dev]  [act: 3,5]" {
		t.Fatalf("status line = %q", got)
	}

	bare := navStatusLeftSegments(time.Date(2026, 1, 1, 11, 7, 0, 0, time.UTC), "", "", nil, nil)
	if got := segmentsText(bare); got != "[11:07]" {
		t.Fatalf("bare status line = %q", got)
	}
}

func TestTabShortcutNumber(t *testing.T) {
	if number, ok := tabShortcutNumber(&desktop.CustomShortcut{KeyName: fyne.Key3, Modifier: fyne.KeyModifierAlt}); !ok || number != 3 {
		t.Fatalf("Alt+3 = %d, %v", number, ok)
	}

	if _, ok := tabShortcutNumber(&desktop.CustomShortcut{KeyName: fyne.Key3, Modifier: fyne.KeyModifierControl}); ok {
		t.Fatal("Ctrl+3 should not switch tabs")
	}
}

func TestNavTabSegmentsShowMentions(t *testing.T) {
	got := segmentsText(navTabSegments(3, sidebarEntry{name: "# help"}, false, navActivity{unread: 4, mentions: 2}))
	if got != "3 #help (2)" {
		t.Fatalf("tab label = %q", got)
	}
}

// segmentsText concatenates rich text segments' plain text.
func segmentsText(segments []widget.RichTextSegment) string {
	var builder strings.Builder
	for _, segment := range segments {
		builder.WriteString(segment.Textual())
	}

	return builder.String()
}

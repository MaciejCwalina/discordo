package main

import (
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func TestSplitMessageContent(t *testing.T) {
	cases := []struct {
		name    string
		content string
		limit   int
		want    []string
	}{
		{"within limit", "hello world", 20, []string{"hello world"}},
		{"empty stays one part", "", 20, []string{""}},
		{"exactly the limit", "abcde", 5, []string{"abcde"}},
		{"prefers newline", "aaa bbb\nccc ddd", 12, []string{"aaa bbb", "ccc ddd"}},
		{"falls back to space", "aaa bbb ccc", 8, []string{"aaa bbb", "ccc"}},
		{"separator right at the limit", "aaaa bbbb", 4, []string{"aaaa", "bbbb"}},
		{"hard cut without whitespace", "abcdefghij", 4, []string{"abcd", "efgh", "ij"}},
		{"skips blank parts", "aaaa\n\n\n\nbbbb", 4, []string{"aaaa", "bbbb"}},
		{"counts runes not bytes", "ąąąą ęęęę", 4, []string{"ąąąą", "ęęęę"}},
	}

	for _, testCase := range cases {
		got := splitMessageContent(testCase.content, testCase.limit)
		if !slices.Equal(got, testCase.want) {
			t.Errorf("%s: splitMessageContent(%q, %d) = %q; want %q", testCase.name, testCase.content, testCase.limit, got, testCase.want)
		}
	}
}

func TestSplitMessageContentRespectsDiscordLimit(t *testing.T) {
	content := strings.Repeat("lorem ipsum dolor sit amet\n", 300)

	parts := splitMessageContent(content, messageLengthLimit)
	if len(parts) < 2 {
		t.Fatalf("got %d parts for %d characters; want at least 2", len(parts), len(content))
	}

	for index, part := range parts {
		if count := utf8.RuneCountInString(part); count > messageLengthLimit {
			t.Errorf("part %d has %d characters; want at most %d", index, count, messageLengthLimit)
		}

		if strings.HasPrefix(part, "\n") || strings.HasSuffix(part, "\n") {
			t.Errorf("part %d keeps the newline it was split at", index)
		}
	}

	if joined := strings.Join(parts, "\n"); joined != strings.TrimSuffix(content, "\n") {
		t.Error("joining the parts with newlines does not give back the content")
	}
}

func TestFindCompletionToken(t *testing.T) {
	cases := []struct {
		text    string
		cursor  int
		found   bool
		trigger rune
		query   string
		start   int
	}{
		{"hi @na", 6, true, '@', "na", 3},
		{"@", 1, true, '@', "", 0},
		{"see #gen", 8, true, '#', "gen", 4},
		{"nice :smi", 9, true, ':', "smi", 5},
		{"nice :s", 7, false, 0, "", 0},           // too short for emoji
		{":smile: ok", 7, false, 0, "", 0},        // shortcode already closed
		{"mail a@b", 8, false, 0, "", 0},          // trigger not at word start
		{"hi @na there", 6, true, '@', "na", 3},   // cursor mid-text
		{"hi @na there", 12, false, 0, "", 0},     // cursor after a plain word
		{"hi ", 3, false, 0, "", 0},               // nothing typed
		{"zażółć @ża", 10, true, '@', "ża", 7},    // rune offsets
		{"line one\n#ch", 12, true, '#', "ch", 9}, // newline separates words
	}

	for _, testCase := range cases {
		token, found := findCompletionToken([]rune(testCase.text), testCase.cursor)
		if found != testCase.found {
			t.Errorf("findCompletionToken(%q, %d) found = %v; want %v", testCase.text, testCase.cursor, found, testCase.found)

			continue
		}

		if !found {
			continue
		}

		if token.trigger != testCase.trigger || token.query != testCase.query || token.start != testCase.start || token.end != testCase.cursor {
			t.Errorf("findCompletionToken(%q, %d) = %+v; want trigger %q query %q start %d", testCase.text, testCase.cursor, token, testCase.trigger, testCase.query, testCase.start)
		}
	}
}

func TestRankCompletions(t *testing.T) {
	candidates := []completionItem{
		{names: []string{"grinning"}, insert: "😀"},
		{names: []string{"smile"}, insert: "😄"},
		{names: []string{"smiley"}, insert: "😃"},
		{names: []string{"sweat_smile"}, insert: "😅"},
		{names: []string{"smile_cat"}, insert: "😸"},
		{names: []string{"smiling"}, insert: "😄"}, // alias of an earlier emoji
		{names: []string{"Bob", "", "Bobby"}, insert: "<@1>"},
	}

	insertsOf := func(items []completionItem) []string {
		inserts := make([]string, len(items))
		for index, item := range items {
			inserts[index] = item.insert
		}

		return inserts
	}

	if got, want := insertsOf(rankCompletions(candidates, "smi", 10)), []string{"😄", "😃", "😸", "😅"}; !slices.Equal(got, want) {
		t.Errorf("prefix-before-substring ranking = %q; want %q", got, want)
	}

	if got := rankCompletions(candidates, "smi", 2); len(got) != 2 {
		t.Errorf("limit 2 returned %d items", len(got))
	}

	if got := insertsOf(rankCompletions(candidates, "BOBB", 10)); !slices.Equal(got, []string{"<@1>"}) {
		t.Errorf("case-insensitive match on any name = %q", got)
	}

	if got := rankCompletions(candidates, "", 3); len(got) != 3 {
		t.Errorf("empty query returned %d items; want the first 3", len(got))
	}
}

func TestEntryCursorOffset(t *testing.T) {
	if got := entryCursorOffset("ab\nżółw", 1, 2); got != 5 {
		t.Errorf("entryCursorOffset = %d; want 5", got)
	}
}

func TestTypingThrottle(t *testing.T) {
	var throttle typingThrottle

	start := time.Unix(1000, 0)

	if !throttle.shouldSend(1, start) {
		t.Fatal("first keystroke did not send")
	}

	if throttle.shouldSend(1, start.Add(time.Second)) {
		t.Error("sent again within the interval")
	}

	if !throttle.shouldSend(2, start.Add(2*time.Second)) {
		t.Error("switching channels did not send")
	}

	if !throttle.shouldSend(2, start.Add(2*time.Second+typingSendInterval)) {
		t.Error("did not send after the interval")
	}

	throttle.reset()

	if !throttle.shouldSend(2, start.Add(2*time.Second+typingSendInterval+time.Millisecond)) {
		t.Error("did not send after reset")
	}
}

func TestIsTypingText(t *testing.T) {
	cases := map[string]bool{
		"hello":    true,
		"   ":      false,
		"":         false,
		"/help":    false,
		"//slash":  true,
		" /attach": false,
	}

	for text, want := range cases {
		if got := isTypingText(text); got != want {
			t.Errorf("isTypingText(%q) = %v; want %v", text, got, want)
		}
	}
}

func TestFilterReactionChoices(t *testing.T) {
	choices := unicodeReactionChoices()
	if len(choices) == 0 {
		t.Fatal("no unicode emoji loaded")
	}

	seen := make(map[string]bool)
	for _, choice := range choices {
		if seen[choice.text] {
			t.Fatalf("emoji %q listed twice", choice.text)
		}

		seen[choice.text] = true
	}

	filtered := filterReactionChoices(choices, "thumbsup", 5)
	if len(filtered) == 0 || filtered[0].text != "👍" {
		t.Errorf("thumbsup search = %v; want 👍 first", filtered)
	}
}

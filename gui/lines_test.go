package main

import (
	"testing"
	"time"

	"github.com/ayn2op/arikawa/v3/discord"
)

func testMessage(authorID discord.UserID, at time.Time) discord.Message {
	return discord.Message{
		Author:    discord.User{ID: authorID},
		Timestamp: discord.NewTimestamp(at),
	}
}

func TestContinuesGroup(t *testing.T) {
	base := time.Date(2026, 12, 10, 10, 53, 0, 0, time.Local)
	first := testMessage(1, base)

	reply := testMessage(1, base.Add(time.Minute))
	reply.ReferencedMessage = &first

	cases := []struct {
		name     string
		previous *discord.Message
		message  discord.Message
		want     bool
	}{
		{"first message", nil, first, false},
		{"same author soon after", &first, testMessage(1, base.Add(2*time.Minute)), true},
		{"other author", &first, testMessage(2, base.Add(time.Minute)), false},
		{"same author after window", &first, testMessage(1, base.Add(lineGroupWindow)), false},
		{"reply breaks group", &first, reply, false},
		{"out of order", &first, testMessage(1, base.Add(-time.Minute)), false},
	}

	for _, testCase := range cases {
		if got := continuesGroup(testCase.previous, testCase.message); got != testCase.want {
			t.Errorf("%s: continuesGroup = %v, want %v", testCase.name, got, testCase.want)
		}
	}
}

func TestStartsNewDay(t *testing.T) {
	evening := testMessage(1, time.Date(2026, 12, 9, 23, 58, 0, 0, time.Local))
	lateEvening := testMessage(1, time.Date(2026, 12, 9, 23, 59, 0, 0, time.Local))
	morning := testMessage(1, time.Date(2026, 12, 10, 0, 1, 0, 0, time.Local))

	if !startsNewDay(nil, evening) {
		t.Error("first message should start a day")
	}

	if startsNewDay(&evening, lateEvening) {
		t.Error("same day should not start a new day")
	}

	if !startsNewDay(&lateEvening, morning) {
		t.Error("crossing midnight should start a new day")
	}

	if continuesGroup(&lateEvening, morning) {
		t.Error("crossing midnight should break the group")
	}
}

func TestNickColorNameStable(t *testing.T) {
	seen := map[string]bool{}
	for userID := discord.UserID(1000); userID < 1064; userID++ {
		name := nickColorName(userID)
		if name != nickColorName(userID) {
			t.Fatalf("nickColorName(%d) not stable", userID)
		}

		if _, ok := nickColors[name]; !ok {
			t.Fatalf("nickColorName(%d) = %q has no color", userID, name)
		}

		seen[string(name)] = true
	}

	if len(seen) < len(nickColorNames)/2 {
		t.Errorf("only %d of %d nick colors used across 64 users", len(seen), len(nickColorNames))
	}
}

func TestTranscriptText(t *testing.T) {
	base := time.Date(2026, 12, 10, 10, 53, 0, 0, time.Local)

	first := testMessage(1, base)
	first.Author.Username = "ana"
	first.Content = "is there a clean way\nto debounce?"

	second := testMessage(1, base.Add(time.Minute))
	second.Author.Username = "ana"
	second.Content = "sidebar flickers"

	reply := testMessage(2, base.Add(2*time.Minute))
	reply.Author.Username = "tomek"
	reply.Content = "buffered channel"
	reply.ReferencedMessage = &first

	got := transcriptText([]discord.Message{first, second, reply})
	want := "── Thursday, 10 December 2026\n" +
		"10:53            ana  is there a clean way\n" +
		"                      to debounce?\n" +
		"                   │  sidebar flickers\n" +
		"10:55          tomek  ↳ ana: buffered channel"

	if got != want {
		t.Errorf("transcriptText =\n%s\nwant\n%s", got, want)
	}
}

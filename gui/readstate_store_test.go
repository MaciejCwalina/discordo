package main

import (
	"testing"
	"time"

	"github.com/ayn2op/arikawa/v3/discord"
	"github.com/ayn2op/arikawa/v3/gateway"
)

const (
	testSelfID  discord.UserID = 100
	testOtherID discord.UserID = 200
)

// newTestReadStateStore returns a store seeded with one read channel (1,
// read up to message 10) and recording acks instead of sending them.
func newTestReadStateStore(t *testing.T) (*readStateStore, *map[discord.ChannelID]discord.MessageID) {
	t.Helper()

	acks := map[discord.ChannelID]discord.MessageID{}
	store := newReadStateStore()
	store.sendAck = func(channelID discord.ChannelID, messageID discord.MessageID) {
		acks[channelID] = messageID
	}

	ready := gateway.ReadyEvent{}
	ready.User.ID = testSelfID
	ready.ReadStates = []gateway.ReadState{
		{ChannelID: 1, LastMessageID: 10},
		{ChannelID: 2, LastMessageID: 5, MentionCount: 2},
		{ChannelID: 3, LastMessageID: 99, Type: gateway.ReadStateTypeGuildEvent},
	}
	store.loadReady(ready)
	store.noteLatest(map[discord.ChannelID]discord.MessageID{1: 10, 2: 8, 4: 50})

	return store, &acks
}

func TestReadStateStoreInitialStatus(t *testing.T) {
	store, _ := newTestReadStateStore(t)

	cases := []struct {
		channelID discord.ChannelID
		want      channelReadStatus
	}{
		{1, channelReadStatus{}},                          // read up to latest
		{2, channelReadStatus{unread: true, mentions: 2}}, // behind, with mentions
		{3, channelReadStatus{}},                          // non-channel read state ignored
		{4, channelReadStatus{}},                          // no read state counts as read
	}

	for _, testCase := range cases {
		if got := store.status(testCase.channelID, 0); got != testCase.want {
			t.Errorf("status(%d) = %+v, want %+v", testCase.channelID, got, testCase.want)
		}
	}
}

func TestReadStateStoreMessages(t *testing.T) {
	store, _ := newTestReadStateStore(t)

	store.handleMessage(discord.Message{ID: 11, ChannelID: 1, Author: discord.User{ID: testOtherID}}, true)
	if got := store.status(1, 0); !got.unread || got.mentions != 1 {
		t.Fatalf("after mention: %+v, want unread with 1 mention", got)
	}

	// Your own message marks the channel read, as Discord does.
	store.handleMessage(discord.Message{ID: 12, ChannelID: 1, Author: discord.User{ID: testSelfID}}, false)
	if got := store.status(1, 0); got.unread || got.mentions != 0 {
		t.Fatalf("after own message: %+v, want read", got)
	}

	// A message in a channel without read state starts tracking it.
	store.handleMessage(discord.Message{ID: 60, ChannelID: 4, Author: discord.User{ID: testOtherID}}, false)
	if got := store.status(4, 0); !got.unread {
		t.Fatalf("new message in untracked channel: %+v, want unread", got)
	}
}

func TestReadStateStoreAck(t *testing.T) {
	store, _ := newTestReadStateStore(t)

	// An ack behind the newest message ("mark unread") keeps mentions.
	store.handleAck(2, 6)
	if got := store.status(2, 0); !got.unread || got.mentions != 2 {
		t.Fatalf("partial ack: %+v, want unread with mentions", got)
	}

	store.handleAck(2, 8)
	if got := store.status(2, 0); got.unread || got.mentions != 0 {
		t.Fatalf("full ack: %+v, want read", got)
	}
}

func TestReadStateStoreMarkReadAndAnchor(t *testing.T) {
	store, acks := newTestReadStateStore(t)

	store.beginViewing(2)
	store.markRead(2)

	if got := store.status(2, 0); got.unread || got.mentions != 0 {
		t.Fatalf("after markRead: %+v, want read", got)
	}

	// The divider anchor stays where the user left off.
	if got := store.lastReadMessageID(2); got != 5 {
		t.Fatalf("lastReadMessageID(open) = %d, want 5", got)
	}

	// Re-opening the same channel keeps the anchor.
	store.beginViewing(2)
	if got := store.lastReadMessageID(2); got != 5 {
		t.Fatalf("lastReadMessageID after re-open = %d, want 5", got)
	}

	store.flushAcks()
	if (*acks)[2] != 8 {
		t.Fatalf("acks = %v, want channel 2 acked at 8", *acks)
	}

	// Marking an already read channel sends nothing.
	clear(*acks)
	store.markRead(1)
	store.flushAcks()
	if len(*acks) != 0 {
		t.Fatalf("acks = %v, want none for a read channel", *acks)
	}

	// Moving to another channel releases the anchor.
	store.beginViewing(1)
	if got := store.lastReadMessageID(2); got != 8 {
		t.Fatalf("lastReadMessageID(2) after leaving = %d, want 8", got)
	}
}

func TestReadStateStoreMutes(t *testing.T) {
	store, _ := newTestReadStateStore(t)
	store.now = func() time.Time { return time.Unix(1000, 0) }

	expired := &gateway.UserMuteConfig{EndTime: discord.NewTimestamp(time.Unix(500, 0))}
	store.applyGuildSetting(gateway.UserGuildSetting{
		GuildID: 7,
		Muted:   true,
		ChannelOverrides: []gateway.UserChannelOverride{
			{ChannelID: 2, Muted: true},
			{ChannelID: 30, Muted: true},
			{ChannelID: 1, Muted: true, MuteConfig: expired},
		},
	})

	if got := store.status(2, 0); got.unread || !got.muted || got.mentions != 2 {
		t.Fatalf("muted channel: %+v, want muted, not unread, mentions kept", got)
	}

	// Category mutes apply to their channels.
	store.handleMessage(discord.Message{ID: 70, ChannelID: 5, Author: discord.User{ID: testOtherID}}, false)
	if got := store.status(5, 30); got.unread || !got.muted {
		t.Fatalf("channel in muted category: %+v, want muted", got)
	}

	if got := store.status(1, 0); got.muted {
		t.Fatalf("expired mute: %+v, want not muted", got)
	}

	// A muted guild shows only mentions in its summary.
	store.handleMessage(discord.Message{ID: 71, ChannelID: 6, Author: discord.User{ID: testOtherID}}, false)
	summaries := store.summarize(map[discord.GuildID][]sidebarEntry{
		7: {{channelID: 6}},
		8: {{channelID: 6}},
		0: {{channelID: 2}, {category: true, channelID: 6}},
	})

	if got := summaries[7]; got.unread || got.mentions != 0 {
		t.Errorf("muted guild summary = %+v, want nothing", got)
	}

	if got := summaries[8]; !got.unread {
		t.Errorf("unmuted guild summary = %+v, want unread", got)
	}

	if got := summaries[0]; !got.unread || got.mentions != 2 {
		t.Errorf("DM summary = %+v, want unread with 2 mentions", got)
	}
}

func TestMessageMentionsUser(t *testing.T) {
	guildMessage := func(mutate func(*discord.Message)) discord.Message {
		message := discord.Message{GuildID: 1, Author: discord.User{ID: testOtherID}}
		mutate(&message)

		return message
	}

	cases := []struct {
		name             string
		message          discord.Message
		suppressEveryone bool
		want             bool
	}{
		{"plain guild message", guildMessage(func(*discord.Message) {}), false, false},
		{"DM", discord.Message{Author: discord.User{ID: testOtherID}}, false, true},
		{"own DM", discord.Message{Author: discord.User{ID: testSelfID}}, false, false},
		{"direct mention", guildMessage(func(m *discord.Message) { m.Mentions = []discord.GuildUser{{User: discord.User{ID: testSelfID}}} }), false, true},
		{"everyone", guildMessage(func(m *discord.Message) { m.MentionEveryone = true }), false, true},
		{"suppressed everyone", guildMessage(func(m *discord.Message) { m.MentionEveryone = true }), true, false},
		{"my role", guildMessage(func(m *discord.Message) { m.MentionRoleIDs = []discord.RoleID{42} }), false, true},
		{"other role", guildMessage(func(m *discord.Message) { m.MentionRoleIDs = []discord.RoleID{43} }), false, false},
	}

	for _, testCase := range cases {
		got := messageMentionsUser(testCase.message, testSelfID, []discord.RoleID{42}, testCase.suppressEveryone)
		if got != testCase.want {
			t.Errorf("%s: got %v, want %v", testCase.name, got, testCase.want)
		}
	}
}

package main

import (
	"testing"
	"time"

	"github.com/ayn2op/arikawa/v3/discord"
	"github.com/ayn2op/arikawa/v3/gateway"
)

// TestNotifyReasonFor checks message classification before mutes apply.
func TestNotifyReasonFor(t *testing.T) {
	me := discord.UserID(1)
	other := discord.User{ID: 2}
	myRole := discord.RoleID(500)

	cases := []struct {
		name    string
		message discord.Message
		want    notifyReason
	}{
		{"dm", discord.Message{ChannelID: 10, Author: other}, notifyReasonDM},
		{"plain guild", discord.Message{GuildID: 3, ChannelID: 11, Author: other}, notifyReasonNone},
		{"mention", discord.Message{GuildID: 3, ChannelID: 11, Author: other, Mentions: []discord.GuildUser{{User: discord.User{ID: me}}}}, notifyReasonDirect},
		{"my role", discord.Message{GuildID: 3, ChannelID: 11, Author: other, MentionRoleIDs: []discord.RoleID{myRole}}, notifyReasonRole},
		{"other role", discord.Message{GuildID: 3, ChannelID: 11, Author: other, MentionRoleIDs: []discord.RoleID{501}}, notifyReasonNone},
		{"everyone", discord.Message{GuildID: 3, ChannelID: 11, Author: other, MentionEveryone: true}, notifyReasonEveryone},
		{"direct beats everyone", discord.Message{GuildID: 3, ChannelID: 11, Author: other, MentionEveryone: true, Mentions: []discord.GuildUser{{User: discord.User{ID: me}}}}, notifyReasonDirect},
		{"own", discord.Message{ChannelID: 10, Author: discord.User{ID: me}}, notifyReasonNone},
	}

	for _, testCase := range cases {
		if got := notifyReasonFor(testCase.message, me, []discord.RoleID{myRole}, false, 99); got != testCase.want {
			t.Errorf("%s: got %v, want %v", testCase.name, got, testCase.want)
		}
	}
}

// TestMuteSettingsPermits checks Discord mute and level settings.
func TestMuteSettingsPermits(t *testing.T) {
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	future := discord.NewTimestamp(now.Add(time.Hour))
	past := discord.NewTimestamp(now.Add(-time.Hour))

	const (
		guildID          = discord.GuildID(3)
		mutedGuildID     = discord.GuildID(4)
		channelID        = discord.ChannelID(11)
		mutedChannelID   = discord.ChannelID(12)
		categoryID       = discord.ChannelID(13)
		expiredChannelID = discord.ChannelID(14)
		nothingChannelID = discord.ChannelID(15)
		dmChannelID      = discord.ChannelID(20)
		mutedDMID        = discord.ChannelID(21)
		threadID         = discord.ChannelID(30)
	)

	mutes := newMuteSettings()
	mutes.applyReady(&gateway.ReadyEvent{ReadyEventExtras: gateway.ReadyEventExtras{UserGuildSettings: []gateway.UserGuildSetting{
		{
			GuildID:          guildID,
			SuppressEveryone: true,
			Notifications:    gateway.OnlyMentions,
			ChannelOverrides: []gateway.UserChannelOverride{
				{ChannelID: mutedChannelID, Muted: true},
				{ChannelID: categoryID, Muted: true, MuteConfig: &gateway.UserMuteConfig{SelectedTimeWindow: 3600, EndTime: future}},
				{ChannelID: expiredChannelID, Muted: true, MuteConfig: &gateway.UserMuteConfig{SelectedTimeWindow: 3600, EndTime: past}},
				{ChannelID: nothingChannelID, Notifications: gateway.NoNotifications},
			},
		},
		{GuildID: mutedGuildID, Muted: true, MuteConfig: &gateway.UserMuteConfig{SelectedTimeWindow: -1}},
		{GuildID: discord.GuildID(discord.NullSnowflake), ChannelOverrides: []gateway.UserChannelOverride{{ChannelID: mutedDMID, Muted: true}}},
	}}})

	guildMessage := func(guild discord.GuildID, channel discord.ChannelID) discord.Message {
		return discord.Message{GuildID: guild, ChannelID: channel}
	}

	cases := []struct {
		name    string
		message discord.Message
		reason  notifyReason
		scope   channelScope
		want    bool
	}{
		{"mention in plain channel", guildMessage(guildID, channelID), notifyReasonDirect, channelScope{channelID: channelID}, true},
		{"suppressed everyone", guildMessage(guildID, channelID), notifyReasonEveryone, channelScope{channelID: channelID}, false},
		{"role allowed", guildMessage(guildID, channelID), notifyReasonRole, channelScope{channelID: channelID}, true},
		{"muted channel", guildMessage(guildID, mutedChannelID), notifyReasonDirect, channelScope{channelID: mutedChannelID}, false},
		{"timed category mute", guildMessage(guildID, channelID), notifyReasonDirect, channelScope{channelID: channelID, parentID: categoryID}, false},
		{"expired mute", guildMessage(guildID, expiredChannelID), notifyReasonDirect, channelScope{channelID: expiredChannelID}, true},
		{"channel set to nothing", guildMessage(guildID, nothingChannelID), notifyReasonDirect, channelScope{channelID: nothingChannelID}, false},
		{"permanently muted guild", guildMessage(mutedGuildID, channelID), notifyReasonDirect, channelScope{channelID: channelID}, false},
		{"unknown guild everyone", guildMessage(5, channelID), notifyReasonEveryone, channelScope{channelID: channelID, guildDefault: gateway.AllNotifications}, true},
		{"dm", discord.Message{ChannelID: dmChannelID}, notifyReasonDM, channelScope{channelID: dmChannelID}, true},
		{"muted dm", discord.Message{ChannelID: mutedDMID}, notifyReasonDM, channelScope{channelID: mutedDMID}, false},
		{"thread under muted channel", guildMessage(guildID, threadID), notifyReasonDirect, channelScope{channelID: threadID, parentID: mutedChannelID, isThread: true}, false},
		{"muted thread", guildMessage(guildID, threadID), notifyReasonDirect, channelScope{channelID: threadID, parentID: channelID, isThread: true, threadMember: &discord.ThreadMember{Muted: true}}, false},
		{"thread set to nothing", guildMessage(guildID, threadID), notifyReasonDirect, channelScope{channelID: threadID, parentID: channelID, isThread: true, threadMember: &discord.ThreadMember{Flags: discord.ThreadMemberNoMessages}}, false},
		{"no reason", guildMessage(guildID, channelID), notifyReasonNone, channelScope{channelID: channelID}, false},
	}

	for _, testCase := range cases {
		if got := mutes.permits(testCase.message, testCase.reason, testCase.scope, now); got != testCase.want {
			t.Errorf("%s: permits = %v, want %v", testCase.name, got, testCase.want)
		}
	}

	// An update unmutes the channel.
	mutes.applyUpdate(&gateway.UserGuildSettingsUpdateEvent{UserGuildSetting: gateway.UserGuildSetting{
		GuildID:          guildID,
		Notifications:    gateway.OnlyMentions,
		ChannelOverrides: []gateway.UserChannelOverride{{ChannelID: mutedChannelID}},
	}})
	if !mutes.permits(guildMessage(guildID, mutedChannelID), notifyReasonDirect, channelScope{channelID: mutedChannelID}, now) {
		t.Error("unmuted channel still blocked after update")
	}

	// A new READY drops everything learned before.
	mutes.applyReady(&gateway.ReadyEvent{})
	if !mutes.permits(guildMessage(mutedGuildID, channelID), notifyReasonDirect, channelScope{channelID: channelID}, now) {
		t.Error("guild mute survived a fresh READY")
	}
}

// TestNotifierFocusJump checks the jump fires once and only while fresh.
func TestNotifierFocusJump(t *testing.T) {
	var notifications notifier
	now := time.Now()
	jumps := 0

	notifications.recordNotified(3, 11, func() { jumps++ }, now)

	if guildID, channelID := notifications.lastNotified(); guildID != 3 || channelID != 11 {
		t.Fatalf("lastNotified = %v, %v", guildID, channelID)
	}

	if jump := notifications.takeFocusJump(now.Add(focusJumpWindow + time.Second)); jump != nil {
		t.Fatal("stale focus jump fired")
	}

	notifications.recordNotified(3, 11, func() { jumps++ }, now)
	if jump := notifications.takeFocusJump(now.Add(time.Second)); jump != nil {
		jump()
	}

	if jump := notifications.takeFocusJump(now.Add(2 * time.Second)); jump != nil {
		t.Fatal("focus jump fired twice")
	}

	if jumps != 1 {
		t.Fatalf("jumps = %d, want 1", jumps)
	}
}

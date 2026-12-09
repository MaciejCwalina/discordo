package main

import (
	"os"
	"testing"
	"time"
)

// TestConnectDebug connects to the real Discord gateway using DISCORD_TOKEN
// and reports what the state cache contains. Run with:
//
//	DISCORD_TOKEN=... go test -run TestConnectDebug -v -timeout 60s ./gui
func TestConnectDebug(t *testing.T) {
	token := os.Getenv("DISCORD_TOKEN")
	if token == "" {
		t.Skip("DISCORD_TOKEN not set")
	}

	discordSession, discordState, err := connect(token)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer func() { _ = discordSession.Close() }()

	// Give gateway events time to populate the state cache.
	time.Sleep(8 * time.Second)

	guilds, err := discordState.Guilds()
	if err != nil {
		t.Errorf("Guilds: %v", err)
	}

	t.Logf("guild count: %d", len(guilds))
	for _, guild := range guilds {
		channels, chanErr := discordState.Channels(guild.ID)
		t.Logf("guild %q (%d): %d channels, err=%v", guild.Name, guild.ID, len(channels), chanErr)
	}

	privateChannels, err := discordState.PrivateChannels()
	if err != nil {
		t.Errorf("PrivateChannels: %v", err)
	}

	t.Logf("private channel count: %d", len(privateChannels))

	me, err := discordState.Me()
	if err != nil {
		t.Errorf("Me: %v", err)
	} else {
		t.Logf("me: %s (%s)", me.Username, me.ID)
	}
}

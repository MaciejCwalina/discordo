package main

import (
	"os"
	"testing"
	"time"
)

// TestMessagesDebug fetches #memeski history through the same client path
// the GUI uses and reports what comes back.
func TestMessagesDebug(t *testing.T) {
	token := os.Getenv("DISCORD_TOKEN")
	if token == "" {
		t.Skip("DISCORD_TOKEN not set")
	}

	discordSession, _, err := connect(token)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer func() { _ = discordSession.Close() }()

	time.Sleep(3 * time.Second)

	messages, err := discordSession.Client.Messages(949785799195504691, 50)
	if err != nil {
		t.Fatalf("Messages: %v", err)
	}

	t.Logf("message count: %d", len(messages))
	for i, message := range messages {
		if i >= 5 {
			break
		}

		t.Logf("%d: %s | %s", i, message.Author.Username, message.Content[:min(40, len(message.Content))])
	}
}

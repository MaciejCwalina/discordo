package main

import (
	"strings"
	"time"

	"github.com/ayn2op/arikawa/v3/discord"
)

// typingSendInterval is how often "is typing" is re-sent while the user
// keeps typing. Discord shows the indicator for about ten seconds, so a
// shorter interval keeps it on without flicker.
const typingSendInterval = 8 * time.Second

// typingThrottle limits outgoing typing indicators to one per channel per
// typingSendInterval. It is only used on the UI thread, so it needs no lock.
type typingThrottle struct {
	channelID discord.ChannelID
	lastSent  time.Time
}

// shouldSend reports whether a typing indicator is due for channelID at
// now, and records it as sent when it is.
func (throttle *typingThrottle) shouldSend(channelID discord.ChannelID, now time.Time) bool {
	if channelID == throttle.channelID && now.Sub(throttle.lastSent) < typingSendInterval {
		return false
	}

	throttle.channelID = channelID
	throttle.lastSent = now

	return true
}

// reset forgets the last indicator. Sending a message clears the indicator
// on Discord's side, so the next keystroke should announce typing again.
func (throttle *typingThrottle) reset() {
	*throttle = typingThrottle{}
}

// isTypingText reports whether composer text counts as typing a message:
// non-blank and not a /command ("//" escapes a literal slash message).
func isTypingText(text string) bool {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return false
	}

	return !strings.HasPrefix(trimmed, "/") || strings.HasPrefix(trimmed, "//")
}

// announceTyping sends "is typing" for the open channel when the composer
// text is a message and the throttle allows it. Must run on the UI thread;
// the request itself runs in the background.
func (ui *chatUI) announceTyping(text string, throttle *typingThrottle) {
	channelID := ui.selectedChannelID
	if !channelID.IsValid() || !isTypingText(text) || !throttle.shouldSend(channelID, time.Now()) {
		return
	}

	go func() {
		if err := ui.session.Client.Typing(channelID); err != nil {
			ui.logger.Printf("typing indicator failed for %v: %v", channelID, err)
		}
	}()
}

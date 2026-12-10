package main

import (
	"slices"
	"strings"
	"sync"
	"time"

	"fyne.io/fyne/v2"

	"github.com/ayn2op/arikawa/v3/discord"
	"github.com/ayn2op/arikawa/v3/gateway"
)

// typingExpiry is how long a TYPING_START event keeps its user marked as
// typing before the indicator clears.
const typingExpiry = 5 * time.Second

// typingSweepInterval is how often the background sweeper prunes expired
// typing entries and refreshes the status label.
const typingSweepInterval = time.Second

// typingEntry records one user's typing state in one channel.
type typingEntry struct {
	displayName string
	expiresAt   time.Time
}

// typingState tracks which users are typing in which channels, plus whether
// the status label currently shows typing text so the sweeper never clobbers
// other status messages. It lives at package scope because chatUI's fields
// are declared in chat.go; the client runs a single chat window per process.
type typingState struct {
	mutex     sync.Mutex
	entries   map[discord.ChannelID]map[discord.UserID]typingEntry
	displayed bool
}

// sharedTyping is the one typing-state instance used by the event loop and
// the sweeper goroutine.
var sharedTyping = &typingState{
	entries: make(map[discord.ChannelID]map[discord.UserID]typingEntry),
}

// mark records that a user started typing in a channel, refreshing the
// expiry time.
func (state *typingState) mark(channelID discord.ChannelID, userID discord.UserID, displayName string, now time.Time) {
	state.mutex.Lock()
	defer state.mutex.Unlock()

	if state.entries[channelID] == nil {
		state.entries[channelID] = make(map[discord.UserID]typingEntry)
	}

	state.entries[channelID][userID] = typingEntry{
		displayName: displayName,
		expiresAt:   now.Add(typingExpiry),
	}
}

// activeNames returns the display names of users still typing in a channel,
// sorted for deterministic output. Expired entries are dropped.
func (state *typingState) activeNames(channelID discord.ChannelID, now time.Time) []string {
	state.mutex.Lock()
	defer state.mutex.Unlock()

	entries := state.entries[channelID]
	names := make([]string, 0, len(entries))

	for userID, entry := range entries {
		if now.Before(entry.expiresAt) {
			names = append(names, entry.displayName)
		} else {
			delete(entries, userID)
		}
	}

	if len(entries) == 0 {
		delete(state.entries, channelID)
	}

	slices.Sort(names)

	return names
}

// setDisplayed records whether the status label currently shows typing text.
func (state *typingState) setDisplayed(value bool) {
	state.mutex.Lock()
	defer state.mutex.Unlock()

	state.displayed = value
}

// isDisplayed reports whether the status label currently shows typing text.
func (state *typingState) isDisplayed() bool {
	state.mutex.Lock()
	defer state.mutex.Unlock()

	return state.displayed
}

// handleTypingEvent records a TYPING_START event and refreshes the status
// label when the event belongs to the selected channel. The event loop
// dispatches gateway.TypingStartEvent values here.
func (ui *chatUI) handleTypingEvent(event gateway.TypingStartEvent) {
	ui.startTypingSweep()

	sharedTyping.mark(event.ChannelID, event.UserID, ui.typingDisplayName(event), time.Now())

	if event.ChannelID != ui.selectedChannelID {
		return
	}

	ui.applyTypingStatus(sharedTyping.activeNames(event.ChannelID, time.Now()))
}

// startTypingSweep launches the background loop that prunes expired typing
// entries and clears the status label. Safe to call repeatedly; only the
// first call starts a goroutine.
func (ui *chatUI) startTypingSweep() {
	ui.typingSweepOnce.Do(func() {
		go func() {
			ticker := time.NewTicker(typingSweepInterval)
			defer ticker.Stop()

			for {
				select {
				case <-ui.stop:
					return
				case <-ticker.C:
					ui.sweepTyping()
				}
			}
		}()
	})
}

// typingSweepOnce guards the sweeper goroutine against duplicate starts.

// sweepTyping prunes expired typing entries and refreshes or clears the
// status label for the selected channel. Runs on the UI thread.
func (ui *chatUI) sweepTyping() {
	fyne.Do(func() {
		ui.applyTypingStatus(sharedTyping.activeNames(ui.selectedChannelID, time.Now()))
	})
}

// applyTypingStatus writes the typing indicator for the given names to the
// status label, or clears it when nobody is typing. Clearing only happens
// when typing text was last shown, so error messages are not clobbered.
func (ui *chatUI) applyTypingStatus(names []string) {
	if len(names) == 0 {
		if !sharedTyping.isDisplayed() {
			return
		}

		sharedTyping.setDisplayed(false)
		ui.setStatus("")

		return
	}

	sharedTyping.setDisplayed(true)

	suffix := " is typing…"
	if len(names) > 1 {
		suffix = " are typing…"
	}

	ui.setStatus(strings.Join(names, ", ") + suffix)
}

// typingDisplayName resolves a human-readable name for the user who started
// typing, preferring data carried by the event itself.
func (ui *chatUI) typingDisplayName(event gateway.TypingStartEvent) string {
	if event.Member != nil {
		if event.Member.Nick != "" {
			return event.Member.Nick
		}

		return event.Member.User.Username
	}

	if event.GuildID.IsValid() {
		if name, err := ui.state.MemberDisplayName(event.GuildID, event.UserID); err == nil {
			return name
		}
	}

	if channel, err := ui.state.Channel(event.ChannelID); err == nil && len(channel.DMRecipients) > 0 {
		return channel.DMRecipients[0].Username
	}

	return "Someone"
}

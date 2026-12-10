package main

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/widget"

	"github.com/ayn2op/arikawa/v3/discord"
)

// reactionStore tracks per-message reaction counts fed by gateway events.
//
// Emoji keys use the API form produced by discord.Emoji.APIString(): the
// raw unicode character for stock emoji, or "name:id" for custom emoji.
// All methods are safe for concurrent use.
type reactionStore struct {
	mutex  sync.Mutex
	counts map[discord.MessageID]map[string]int
}

// newReactionStore creates an empty store.
func newReactionStore() *reactionStore {
	return &reactionStore{
		counts: make(map[discord.MessageID]map[string]int),
	}
}

// apply sets the absolute count for one emoji on a message. Entries whose
// count reaches zero or below are dropped.
func (store *reactionStore) apply(messageID discord.MessageID, emoji string, count int) {
	store.mutex.Lock()
	defer store.mutex.Unlock()

	if count <= 0 {
		delete(store.counts[messageID], emoji)
		if len(store.counts[messageID]) == 0 {
			delete(store.counts, messageID)
		}

		return
	}

	if store.counts[messageID] == nil {
		store.counts[messageID] = make(map[string]int)
	}

	store.counts[messageID][emoji] = count
}

// add increments the count for one emoji on a message by one.
func (store *reactionStore) add(messageID discord.MessageID, emoji string) {
	store.mutex.Lock()
	defer store.mutex.Unlock()

	if store.counts[messageID] == nil {
		store.counts[messageID] = make(map[string]int)
	}

	store.counts[messageID][emoji]++
}

// remove decrements the count for one emoji on a message by one, dropping
// the entry when it reaches zero.
func (store *reactionStore) remove(messageID discord.MessageID, emoji string) {
	store.mutex.Lock()
	defer store.mutex.Unlock()

	counts := store.counts[messageID]
	if counts == nil {
		return
	}

	count := counts[emoji] - 1
	if count <= 0 {
		delete(counts, emoji)
	} else {
		counts[emoji] = count
	}

	if len(counts) == 0 {
		delete(store.counts, messageID)
	}
}

// snapshot returns a copy of the stored counts for one message, keyed by
// API-form emoji string. The caller owns the returned map.
func (store *reactionStore) snapshot(messageID discord.MessageID) map[string]int {
	store.mutex.Lock()
	defer store.mutex.Unlock()

	stored := store.counts[messageID]
	copied := make(map[string]int, len(stored))
	for emoji, count := range stored {
		copied[emoji] = count
	}

	return copied
}

// reactionRowWidgets renders the reaction chips for a message, or nil when
// the message has no reactions. Counts recorded through gateway events take
// precedence over the counts embedded in the message payload. Each chip is
// a button: clicking it toggles the current user's reaction via the REST
// API and re-renders the list. A trailing "+" chip opens the reaction picker.
func (ui *chatUI) reactionRowWidgets(message discord.Message) []fyne.CanvasObject {
	stored := ui.reactions.snapshot(message.ID)
	if len(stored) == 0 && len(message.Reactions) == 0 {
		return nil
	}

	chips := container.NewHBox()

	for _, reaction := range message.Reactions {
		key := string(reaction.Emoji.APIString())

		count := reaction.Count
		if overridden, ok := stored[key]; ok {
			count = overridden
			delete(stored, key) // consumed; snapshot is a private copy
		}

		chips.Add(ui.reactionChipWidget(message, discord.APIEmoji(key), count, reaction.Me))
	}

	// Reactions that arrived through gateway events for a message loaded
	// earlier have no entry in the message payload; render them too.
	remaining := make([]string, 0, len(stored))
	for key := range stored {
		remaining = append(remaining, key)
	}

	slices.Sort(remaining)

	for _, key := range remaining {
		chips.Add(ui.reactionChipWidget(message, discord.APIEmoji(key), stored[key], false))
	}

	if len(chips.Objects) == 0 {
		return nil
	}

	// New reactions are added through the picker behind the trailing "+".
	chips.Add(ui.addReactionChip(message))

	return []fyne.CanvasObject{chips}
}

// reactionChipWidget builds one clickable chip showing an emoji and its
// count. Clicking it toggles the current user's reaction.
func (ui *chatUI) reactionChipWidget(message discord.Message, emoji discord.APIEmoji, count int, reacted bool) fyne.CanvasObject {
	label := fmt.Sprintf("%s %d", reactionDisplayText(emoji), count)

	chip := widget.NewButton(label, func() {
		ui.toggleReaction(message.ChannelID, message.ID, emoji, reacted, count)
	})

	// Your own reactions are drawn in the accent color, others stay flat.
	chip.Importance = widget.LowImportance
	if reacted {
		chip.Importance = widget.HighImportance
	}

	return chip
}

// toggleReaction adds or removes the current user's reaction on a message
// through the REST API, then updates the local view. Runs off the UI thread;
// the final re-render is dispatched back onto it.
func (ui *chatUI) toggleReaction(channelID discord.ChannelID, messageID discord.MessageID, emoji discord.APIEmoji, reacted bool, count int) {
	go func() {
		var err error
		if reacted {
			err = ui.session.Client.Unreact(channelID, messageID, emoji)
		} else {
			err = ui.session.Client.React(channelID, messageID, emoji)
		}

		if err != nil {
			ui.logger.Printf("reaction toggle failed for %v: %v", messageID, err)

			return
		}

		newCount := count
		if reacted {
			newCount--
			if newCount < 0 {
				newCount = 0
			}
		} else {
			newCount++
		}

		ui.reactions.apply(messageID, string(emoji), newCount)

		fyne.Do(func() {
			for position := range ui.messages {
				if ui.messages[position].ID == messageID {
					setLocalReaction(&ui.messages[position], emoji, !reacted, newCount)

					break
				}
			}

			ui.renderMessages()
		})
	}()
}

// setLocalReaction records the outcome of a local reaction toggle on the
// in-memory message so subsequent renders show the updated count and
// reacted state.
func setLocalReaction(message *discord.Message, emoji discord.APIEmoji, reacted bool, count int) {
	for position := range message.Reactions {
		existing := message.Reactions[position]
		if string(existing.Emoji.APIString()) == string(emoji) {
			existing.Count = count
			existing.Me = reacted
			message.Reactions[position] = existing

			return
		}
	}

	message.Reactions = append(message.Reactions, discord.Reaction{
		Count: count,
		Me:    reacted,
		Emoji: emojiFromAPI(emoji),
	})
}

// emojiFromAPI parses an API-form emoji string back into a discord.Emoji so
// in-memory messages stay consistent with the store's keys.
func emojiFromAPI(emoji discord.APIEmoji) discord.Emoji {
	text := string(emoji)

	colon := strings.LastIndex(text, ":")
	if colon < 0 {
		return discord.Emoji{Name: text}
	}

	id, err := strconv.ParseUint(text[colon+1:], 10, 64)
	if err != nil {
		return discord.Emoji{Name: text[:colon]}
	}

	return discord.Emoji{Name: text[:colon], ID: discord.EmojiID(id)}
}

// reactionDisplayText renders an API-form emoji string as readable chip
// text: stock emoji show as themselves, custom emoji as :name:.
func reactionDisplayText(emoji discord.APIEmoji) string {
	text := string(emoji)

	colon := strings.LastIndex(text, ":")
	if colon < 0 {
		return text
	}

	return ":" + text[:colon] + ":"
}

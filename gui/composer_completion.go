package main

import (
	"strings"
	"sync"
	"unicode"

	"github.com/ayn2op/arikawa/v3/discord"
	"github.com/ayn2op/discordo/pkg/discordemoji"
)

// completionLimit caps how many suggestions the popup lists.
const completionLimit = 25

// emojiQueryMinimum is how many characters must follow ':' before emoji
// suggestions appear, so smileys like ":)" or ":D" stay quiet (as in
// Discord's own client).
const emojiQueryMinimum = 2

// completionItem is one suggestion: what it is matched by, how it is
// shown, and what replaces the typed token when picked.
type completionItem struct {
	// names are matched against the query, case-insensitively.
	names []string

	// label is the text shown in the popup.
	label string

	// insert replaces the token, e.g. "<@123>", "😀" or "<#456>".
	insert string
}

// completionToken is the "@na", ":smi" or "#gen" being completed.
type completionToken struct {
	trigger rune
	query   string

	// start and end are rune offsets of the token, trigger included, in
	// the composer text.
	start, end int
}

// findCompletionToken returns the token that ends at the cursor when it
// starts with a completion trigger (@, :, #) at a word start. The cursor is
// a rune offset into text.
func findCompletionToken(text []rune, cursor int) (completionToken, bool) {
	if cursor < 0 || cursor > len(text) {
		return completionToken{}, false
	}

	start := cursor
	for start > 0 && !unicode.IsSpace(text[start-1]) {
		start--
	}

	if start == cursor {
		return completionToken{}, false
	}

	trigger := text[start]
	query := string(text[start+1 : cursor])

	switch trigger {
	case '@', '#':
	case ':':
		// A second colon means the shortcode is already closed (":smile:").
		if len([]rune(query)) < emojiQueryMinimum || strings.ContainsRune(query, ':') {
			return completionToken{}, false
		}
	default:
		return completionToken{}, false
	}

	return completionToken{trigger: trigger, query: query, start: start, end: cursor}, true
}

// rankCompletions returns up to limit candidates matching query: those
// with a name starting with it first, then those merely containing it, each
// group in candidate order. Candidates with the same insert text appear
// once, so emoji aliases do not repeat.
func rankCompletions(candidates []completionItem, query string, limit int) []completionItem {
	query = strings.ToLower(query)

	var prefixed, contained []completionItem

	seen := make(map[string]bool)

	for _, candidate := range candidates {
		if seen[candidate.insert] {
			continue
		}

		match := matchNames(candidate.names, query)
		if match == noMatch {
			continue
		}

		seen[candidate.insert] = true

		if match == prefixMatch {
			prefixed = append(prefixed, candidate)
		} else {
			contained = append(contained, candidate)
		}

		// Enough prefix matches means the substring ones would never show.
		if len(prefixed) >= limit {
			break
		}
	}

	ranked := append(prefixed, contained...)
	if len(ranked) > limit {
		ranked = ranked[:limit]
	}

	return ranked
}

// nameMatch grades how well a candidate's names match a query.
type nameMatch int

const (
	noMatch nameMatch = iota
	containsMatch
	prefixMatch
)

// matchNames returns the best match of any name against a lower-cased
// query; an empty query matches everything as a prefix.
func matchNames(names []string, query string) nameMatch {
	best := noMatch

	for _, name := range names {
		name = strings.ToLower(name)

		if strings.HasPrefix(name, query) {
			return prefixMatch
		}

		if strings.Contains(name, query) {
			best = containsMatch
		}
	}

	return best
}

// unicodeEmojiCandidates is every unicode emoji under each of its names,
// in Discord's picker order, built once on first use.
var unicodeEmojiCandidates = sync.OnceValue(func() []completionItem {
	var items []completionItem

	for name, emoji := range discordemoji.All() {
		items = append(items, completionItem{
			names:  []string{name},
			label:  emoji + "  :" + name + ":",
			insert: emoji,
		})
	}

	return items
})

// customEmojiCandidates lists the custom emoji usable in a guild: its own,
// plus every other cached guild's when the user has Nitro.
func (ui *chatUI) customEmojiCandidates(guildID discord.GuildID) []discord.Emoji {
	guildIDs := []discord.GuildID{}
	if guildID.IsValid() {
		guildIDs = append(guildIDs, guildID)
	}

	if me, err := ui.state.Me(); err == nil && me.Nitro != discord.NoUserNitro {
		if guilds, err := ui.state.Guilds(); err == nil {
			for _, guild := range guilds {
				if guild.ID != guildID {
					guildIDs = append(guildIDs, guild.ID)
				}
			}
		}
	}

	var emojis []discord.Emoji

	for _, id := range guildIDs {
		guildEmojis, err := ui.state.Emojis(id)
		if err != nil {
			continue
		}

		for _, emoji := range guildEmojis {
			// Available cannot filter: payloads often omit it, which
			// decodes as false. Nameless entries cannot be typed anyway.
			if emoji.Name != "" {
				emojis = append(emojis, emoji)
			}
		}
	}

	return emojis
}

// emojiCompletionCandidates lists custom emoji first, then unicode ones.
func (ui *chatUI) emojiCompletionCandidates(guildID discord.GuildID) []completionItem {
	var items []completionItem

	for _, emoji := range ui.customEmojiCandidates(guildID) {
		items = append(items, completionItem{
			names:  []string{emoji.Name},
			label:  ":" + emoji.Name + ":  (custom)",
			insert: emoji.String(),
		})
	}

	return append(items, unicodeEmojiCandidates()...)
}

// memberCompletionCandidates lists the people who can be mentioned in the
// open channel: DM recipients, cached guild members, and authors of the
// loaded messages (the member cache is often sparse in large guilds).
func (ui *chatUI) memberCompletionCandidates(channel *discord.Channel) []completionItem {
	var items []completionItem

	addUser := func(user discord.User, nick string) {
		display := firstNonEmpty(nick, user.DisplayName, user.Username)

		label := "@" + display
		if display != user.Username {
			label += "  (" + user.Username + ")"
		}

		items = append(items, completionItem{
			names:  []string{user.Username, user.DisplayName, nick},
			label:  label,
			insert: user.Mention(),
		})
	}

	if channel != nil {
		for _, recipient := range channel.DMRecipients {
			addUser(recipient, "")
		}

		if channel.GuildID.IsValid() {
			if members, err := ui.state.Members(channel.GuildID); err == nil {
				for _, member := range members {
					addUser(member.User, member.Nick)
				}
			}
		}
	}

	// Newest authors first: they are the likeliest to be replied to.
	for index := len(ui.messages) - 1; index >= 0; index-- {
		addUser(ui.messages[index].Author, "")
	}

	return items
}

// channelCompletionCandidates lists the non-category channels of a guild.
func (ui *chatUI) channelCompletionCandidates(guildID discord.GuildID) []completionItem {
	if !guildID.IsValid() {
		return nil
	}

	channels, err := ui.state.Channels(guildID)
	if err != nil {
		return nil
	}

	var items []completionItem

	for _, channel := range channels {
		if channel.Type == discord.GuildCategory {
			continue
		}

		items = append(items, completionItem{
			names:  []string{channel.Name},
			label:  "# " + channel.Name,
			insert: channel.Mention(),
		})
	}

	return items
}

// completionsFor returns the suggestions for a token in the open channel.
func (ui *chatUI) completionsFor(token completionToken) []completionItem {
	channel, err := ui.state.Channel(ui.selectedChannelID)
	if err != nil {
		channel = nil
	}

	guildID := ui.selectedRail.GuildID
	if channel != nil {
		guildID = channel.GuildID
	}

	var candidates []completionItem

	switch token.trigger {
	case '@':
		candidates = ui.memberCompletionCandidates(channel)
	case ':':
		candidates = ui.emojiCompletionCandidates(guildID)
	case '#':
		candidates = ui.channelCompletionCandidates(guildID)
	}

	return rankCompletions(candidates, token.query, completionLimit)
}

// firstNonEmpty returns the first non-empty string, or "".
func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}

	return ""
}

package main

import (
	"fmt"
	"regexp"
	"strconv"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"github.com/ayn2op/arikawa/v3/discord"
	"github.com/ayn2op/arikawa/v3/state"
)

// mentionResolver turns the IDs inside <@id>, <#id> and <@&id> mentions
// into display names while markdown renders. Each method also reports
// whether the mention targets the current user, so it can be highlighted.
type mentionResolver interface {
	// userMention returns the name to show after "@" for a user, and
	// whether that user is the current user.
	userMention(userID discord.UserID) (name string, self bool)

	// channelMention returns the name to show after "#" for a channel.
	channelMention(channelID discord.ChannelID) string

	// roleMention returns the name to show after "@" for a role, and
	// whether the current user holds that role.
	roleMention(roleID discord.RoleID) (name string, self bool)

	// everyoneMention reports whether @everyone/@here in this message
	// actually pinged; without permission Discord leaves it as text.
	everyoneMention() bool
}

const (
	// unknownUserMention, unknownChannelMention and unknownRoleMention are
	// what Discord itself shows when a mention cannot be resolved.
	unknownUserMention    = "unknown-user"
	unknownChannelMention = "unknown"
	unknownRoleMention    = "deleted-role"
)

// messageMentionResolver resolves mentions for one message from the
// message's own mention list first and then the state cache. It only reads
// the cache (state.Cabinet) and never calls the API, since it runs on the
// UI thread while rendering.
type messageMentionResolver struct {
	discordState *state.State
	guildID      discord.GuildID
	mentions     []discord.GuildUser
	selfID       discord.UserID
	selfRoles    map[discord.RoleID]bool
	everyone     bool
}

var _ mentionResolver = (*messageMentionResolver)(nil)

// mentionResolverFor builds the resolver used to render message.
func (ui *chatUI) mentionResolverFor(message discord.Message) mentionResolver {
	resolver := &messageMentionResolver{
		discordState: ui.state,
		guildID:      message.GuildID,
		mentions:     message.Mentions,
		everyone:     message.MentionEveryone,
	}

	if ui.state == nil || ui.state.Cabinet == nil {
		return resolver
	}

	// Messages fetched over REST carry no guild ID; the channel knows it.
	if !resolver.guildID.IsValid() {
		if channel, err := ui.state.Cabinet.Channel(message.ChannelID); err == nil {
			resolver.guildID = channel.GuildID
		}
	}

	if me, err := ui.state.Cabinet.Me(); err == nil {
		resolver.selfID = me.ID
	}

	if resolver.guildID.IsValid() && resolver.selfID.IsValid() {
		if member, err := ui.state.Cabinet.Member(resolver.guildID, resolver.selfID); err == nil {
			resolver.selfRoles = make(map[discord.RoleID]bool, len(member.RoleIDs))
			for _, roleID := range member.RoleIDs {
				resolver.selfRoles[roleID] = true
			}
		}
	}

	return resolver
}

// userMention prefers the guild nickname, then the global display name,
// then the username.
func (resolver *messageMentionResolver) userMention(userID discord.UserID) (string, bool) {
	self := resolver.selfID.IsValid() && userID == resolver.selfID

	for _, mentioned := range resolver.mentions {
		if mentioned.ID != userID {
			continue
		}

		if mentioned.Member != nil && mentioned.Member.Nick != "" {
			return mentioned.Member.Nick, self
		}

		// The mention list may lack the member; the cache can still know
		// the nickname.
		if nick := resolver.cachedNick(userID); nick != "" {
			return nick, self
		}

		return mentioned.User.DisplayOrUsername(), self
	}

	if resolver.discordState == nil || resolver.discordState.Cabinet == nil {
		return unknownUserMention, self
	}

	if resolver.guildID.IsValid() {
		if member, err := resolver.discordState.Cabinet.Member(resolver.guildID, userID); err == nil {
			if member.Nick != "" {
				return member.Nick, self
			}

			return member.User.DisplayOrUsername(), self
		}
	}

	if user, err := resolver.discordState.Cabinet.User(userID); err == nil {
		return user.DisplayOrUsername(), self
	}

	return unknownUserMention, self
}

// cachedNick returns the user's cached guild nickname, or "".
func (resolver *messageMentionResolver) cachedNick(userID discord.UserID) string {
	if resolver.discordState == nil || resolver.discordState.Cabinet == nil || !resolver.guildID.IsValid() {
		return ""
	}

	member, err := resolver.discordState.Cabinet.Member(resolver.guildID, userID)
	if err != nil {
		return ""
	}

	return member.Nick
}

// channelMention looks the channel up in the cache.
func (resolver *messageMentionResolver) channelMention(channelID discord.ChannelID) string {
	if resolver.discordState == nil || resolver.discordState.Cabinet == nil {
		return unknownChannelMention
	}

	channel, err := resolver.discordState.Cabinet.Channel(channelID)
	if err != nil || channel.Name == "" {
		return unknownChannelMention
	}

	return channel.Name
}

// roleMention looks the role up in the message's guild.
func (resolver *messageMentionResolver) roleMention(roleID discord.RoleID) (string, bool) {
	self := resolver.selfRoles[roleID]

	if resolver.discordState == nil || resolver.discordState.Cabinet == nil || !resolver.guildID.IsValid() {
		return unknownRoleMention, self
	}

	role, err := resolver.discordState.Cabinet.Role(resolver.guildID, roleID)
	if err != nil {
		return unknownRoleMention, self
	}

	return role.Name, self
}

// everyoneMention reports the message's mention_everyone flag.
func (resolver *messageMentionResolver) everyoneMention() bool {
	return resolver.everyone
}

// mentionKind tells which Discord token a parsed mention came from.
type mentionKind int

const (
	mentionUser mentionKind = iota
	mentionChannel
	mentionRole
	mentionEveryone
	mentionTimestamp
	mentionCommand
)

// parsedMention is a mention token recognized at the start of some text.
type parsedMention struct {
	kind   mentionKind
	id     uint64
	text   string // @everyone/@here, the command name, or the timestamp style
	length int
}

var (
	mentionUserPattern      = regexp.MustCompile(`^<@!?([0-9]+)>`)
	mentionChannelPattern   = regexp.MustCompile(`^<#([0-9]+)>`)
	mentionRolePattern      = regexp.MustCompile(`^<@&([0-9]+)>`)
	mentionEveryonePattern  = regexp.MustCompile(`^@(everyone|here)\b`)
	mentionTimestampPattern = regexp.MustCompile(`^<t:(-?[0-9]+)(?::([tTdDfFR]))?>`)
	mentionCommandPattern   = regexp.MustCompile(`^</([^:<>]+):([0-9]+)>`)
)

// parseMention recognizes a user, channel, role, @everyone/@here,
// timestamp or slash-command mention at the start of text.
func parseMention(text string) (parsedMention, bool) {
	if len(text) == 0 || (text[0] != '<' && text[0] != '@') {
		return parsedMention{}, false
	}

	idMatchers := []struct {
		pattern *regexp.Regexp
		kind    mentionKind
	}{
		{mentionRolePattern, mentionRole},
		{mentionUserPattern, mentionUser},
		{mentionChannelPattern, mentionChannel},
	}

	for _, matcher := range idMatchers {
		match := matcher.pattern.FindStringSubmatch(text)
		if match == nil {
			continue
		}

		id, err := strconv.ParseUint(match[1], 10, 64)
		if err != nil {
			return parsedMention{}, false
		}

		return parsedMention{kind: matcher.kind, id: id, length: len(match[0])}, true
	}

	if match := mentionEveryonePattern.FindStringSubmatch(text); match != nil {
		return parsedMention{kind: mentionEveryone, text: "@" + match[1], length: len(match[0])}, true
	}

	if match := mentionTimestampPattern.FindStringSubmatch(text); match != nil {
		seconds, err := strconv.ParseInt(match[1], 10, 64)
		if err != nil {
			return parsedMention{}, false
		}

		return parsedMention{kind: mentionTimestamp, id: uint64(seconds), text: match[2], length: len(match[0])}, true
	}

	if match := mentionCommandPattern.FindStringSubmatch(text); match != nil {
		return parsedMention{kind: mentionCommand, text: match[1], length: len(match[0])}, true
	}

	return parsedMention{}, false
}

// mentionDisplay returns the text shown for mention and whether it
// targets the current user. A nil resolver yields generic placeholders.
func mentionDisplay(mention parsedMention, resolver mentionResolver, now time.Time) (string, bool) {
	switch mention.kind {
	case mentionUser:
		if resolver == nil {
			return "@" + unknownUserMention, false
		}

		name, self := resolver.userMention(discord.UserID(mention.id))

		return "@" + name, self

	case mentionChannel:
		if resolver == nil {
			return "#" + unknownChannelMention, false
		}

		return "#" + resolver.channelMention(discord.ChannelID(mention.id)), false

	case mentionRole:
		if resolver == nil {
			return "@" + unknownRoleMention, false
		}

		name, self := resolver.roleMention(discord.RoleID(mention.id))

		return "@" + name, self

	case mentionEveryone:
		return mention.text, resolver != nil && resolver.everyoneMention()

	case mentionTimestamp:
		return formatDiscordTimestamp(time.Unix(int64(mention.id), 0), mention.text, now), false

	case mentionCommand:
		return "/" + mention.text, false
	}

	return "", false
}

// formatDiscordTimestamp renders a <t:unix:style> timestamp in local time
// using Discord's style letters; the default style is "f".
func formatDiscordTimestamp(moment time.Time, style string, now time.Time) string {
	moment = moment.Local()

	switch style {
	case "t":
		return moment.Format("15:04")
	case "T":
		return moment.Format("15:04:05")
	case "d":
		return moment.Format("02/01/2006")
	case "D":
		return moment.Format("2 January 2006")
	case "F":
		return moment.Format("Monday, 2 January 2006 15:04")
	case "R":
		return relativeTime(moment, now)
	default:
		return moment.Format("2 January 2006 15:04")
	}
}

// relativeTime renders moment relative to now, e.g. "in 3 hours" or
// "2 days ago", using the largest whole unit.
func relativeTime(moment time.Time, now time.Time) string {
	difference := moment.Sub(now)
	future := difference > 0

	if !future {
		difference = -difference
	}

	units := []struct {
		name   string
		length time.Duration
	}{
		{"year", 365 * 24 * time.Hour},
		{"month", 30 * 24 * time.Hour},
		{"day", 24 * time.Hour},
		{"hour", time.Hour},
		{"minute", time.Minute},
		{"second", time.Second},
	}

	amount, unit := 0, "second"
	for _, candidate := range units {
		if difference >= candidate.length {
			amount, unit = int(difference/candidate.length), candidate.name

			break
		}
	}

	if amount != 1 {
		unit += "s"
	}

	if future {
		return fmt.Sprintf("in %d %s", amount, unit)
	}

	return fmt.Sprintf("%d %s ago", amount, unit)
}

// mentionStyle styles a mention: amber bold when it targets the current
// user, dim for timestamps, otherwise the link color so mentions stand out
// from prose.
func mentionStyle(mention parsedMention, self bool) widget.RichTextStyle {
	if self {
		return widget.RichTextStyle{Inline: true, ColorName: theme.ColorNamePrimary, TextStyle: fyne.TextStyle{Bold: true}}
	}

	if mention.kind == mentionTimestamp {
		return widget.RichTextStyle{Inline: true, ColorName: theme.ColorNamePlaceHolder}
	}

	return widget.RichTextStyle{Inline: true, ColorName: theme.ColorNameHyperlink}
}

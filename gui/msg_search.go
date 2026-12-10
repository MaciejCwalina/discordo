package main

import (
	"fmt"
	"slices"
	"strings"

	"fyne.io/fyne/v2"

	"github.com/ayn2op/arikawa/v3/api"
	"github.com/ayn2op/arikawa/v3/discord"
)

// showSearch searches the open guild, or the open DM, for query through
// Discord's user search API and lists the hits in a popup. If the API
// fails (it is user-account only and may answer "index not ready"), it
// falls back to searching the messages already loaded. Safe to call from
// any goroutine.
func (ui *chatUI) showSearch(query string) {
	query = strings.TrimSpace(query)
	if query == "" {
		ui.setStatus("usage: /search <text>")

		return
	}

	channelID := ui.selectedChannelID
	if !channelID.IsValid() {
		ui.setStatus("open a channel first")

		return
	}

	ui.setStatus(fmt.Sprintf("searching for %q…", query))

	go func() {
		guildID := discord.GuildID(0)
		if channel, err := ui.state.Channel(channelID); err == nil {
			guildID = channel.GuildID
		}

		var response api.SearchResponse
		var err error
		if guildID.IsValid() {
			response, err = ui.session.Client.Search(guildID, api.SearchData{Content: query})
		} else {
			response, err = ui.session.Client.SearchDirectMessages(api.SearchData{ChannelID: channelID, Content: query})
		}

		fyne.Do(func() {
			ui.setStatus("")

			if err != nil {
				ui.logger.Printf("search failed, using loaded messages: %v", err)
				hits := localMessageSearch(ui.messages, query)
				ui.showSearchResults(query, hits, guildID, fmt.Sprintf("server search failed (%v); showing matches among the %d loaded messages", err, len(ui.messages)))

				return
			}

			hits := searchHits(response)
			footer := fmt.Sprintf("%d of %d results", len(hits), response.TotalResults)
			ui.showSearchResults(query, hits, guildID, footer)
		})
	}()
}

// showSearchResults lists search hits; hits in another channel get an open
// button that switches to it, moving the sidebar along. UI thread only.
func (ui *chatUI) showSearchResults(query string, hits []discord.Message, guildID discord.GuildID, footer string) {
	items := make([]messageListItem, 0, len(hits))
	for _, hit := range hits {
		// Search results omit the guild ID, which message links need.
		if !hit.GuildID.IsValid() {
			hit.GuildID = guildID
		}

		item := messageListItem{message: hit}

		if channel, err := ui.state.Channel(hit.ChannelID); err == nil && channel.Name != "" {
			item.context = "#" + channel.Name
		}

		if hit.ChannelID != ui.selectedChannelID {
			entry := sidebarEntry{guildID: guildID, channelID: hit.ChannelID, isDM: !guildID.IsValid(), name: item.context}
			item.onOpen = func() { ui.jumpToChannel(entry) }
		}

		items = append(items, item)
	}

	ui.showMessageListPopup(fmt.Sprintf("Search: %s", query), items, footer)
}

// searchHits extracts the matching message from each result group. Older
// API versions return the hit surrounded by two context messages each side,
// newer ones a single message; the middle element is the hit either way.
func searchHits(response api.SearchResponse) []discord.Message {
	hits := make([]discord.Message, 0, len(response.Messages))
	for _, group := range response.Messages {
		if len(group) == 0 {
			continue
		}

		hits = append(hits, group[len(group)/2])
	}

	return hits
}

// localMessageSearch returns loaded messages whose text or author contains
// query, case-insensitively, newest first.
func localMessageSearch(messages []discord.Message, query string) []discord.Message {
	needle := strings.ToLower(strings.TrimSpace(query))
	if needle == "" {
		return nil
	}

	hits := []discord.Message{}
	for _, message := range messages {
		haystack := strings.ToLower(messagePlainText(message) + "\n" + message.Author.Username)
		if strings.Contains(haystack, needle) {
			hits = append(hits, message)
		}
	}

	slices.Reverse(hits)

	return hits
}

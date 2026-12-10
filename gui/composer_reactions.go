package main

import (
	"sync"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/widget"

	"github.com/ayn2op/arikawa/v3/discord"
	"github.com/ayn2op/discordo/pkg/discordemoji"
)

// reactionPickerLimit caps how many emoji the picker grid holds at once;
// the grid is virtualized, so this only bounds the ranking work.
const reactionPickerLimit = 600

// reactionPickerCellSize is one emoji button in the picker grid.
var reactionPickerCellSize = fyne.NewSize(44, 40)

// reactionPickerSize is the picker popup's size before the window clamps it.
var reactionPickerSize = fyne.NewSize(380, 360)

// reactionChoice is one emoji offered by the reaction picker.
type reactionChoice struct {
	// names are matched against the search text.
	names []string

	// text is what the grid cell shows.
	text string

	// emoji is sent to the React endpoint.
	emoji discord.APIEmoji
}

// unicodeReactionChoices is every unicode emoji once, under all its names,
// in Discord's picker order, built once on first use.
var unicodeReactionChoices = sync.OnceValue(func() []reactionChoice {
	var choices []reactionChoice

	positions := make(map[string]int)

	for name, emoji := range discordemoji.All() {
		if position, seen := positions[emoji]; seen {
			choices[position].names = append(choices[position].names, name)

			continue
		}

		positions[emoji] = len(choices)
		choices = append(choices, reactionChoice{names: []string{name}, text: emoji, emoji: discord.APIEmoji(emoji)})
	}

	return choices
})

// reactionChoices lists the custom emoji usable here first, then unicode.
func (ui *chatUI) reactionChoices(guildID discord.GuildID) []reactionChoice {
	var choices []reactionChoice

	for _, emoji := range ui.customEmojiCandidates(guildID) {
		choices = append(choices, reactionChoice{
			names: []string{emoji.Name},
			text:  ":" + emoji.Name + ":",
			emoji: emoji.APIString(),
		})
	}

	return append(choices, unicodeReactionChoices()...)
}

// filterReactionChoices keeps the choices matching query, prefix matches
// first, reusing the autocomplete ranking.
func filterReactionChoices(choices []reactionChoice, query string, limit int) []reactionChoice {
	candidates := make([]completionItem, len(choices))
	byInsert := make(map[string]reactionChoice, len(choices))

	for index, choice := range choices {
		candidates[index] = completionItem{names: choice.names, insert: string(choice.emoji)}
		byInsert[string(choice.emoji)] = choice
	}

	ranked := rankCompletions(candidates, query, limit)

	filtered := make([]reactionChoice, len(ranked))
	for index, item := range ranked {
		filtered[index] = byInsert[item.insert]
	}

	return filtered
}

// showReactionPicker opens a popup to add a reaction to message: a search
// box over a grid of emoji, the message's guild's custom emoji first.
// Picking one reacts (or un-reacts, if already reacted with it). Enter
// picks the first match, Escape closes. Must run on the UI thread.
func (ui *chatUI) showReactionPicker(message discord.Message) {
	guildID := message.GuildID
	if !guildID.IsValid() {
		if channel, err := ui.state.Channel(message.ChannelID); err == nil {
			guildID = channel.GuildID
		}
	}

	all := ui.reactionChoices(guildID)
	shown := filterReactionChoices(all, "", reactionPickerLimit)

	var popup *widget.PopUp

	choose := func(choice reactionChoice) {
		popup.Hide()
		ui.addReaction(message, choice.emoji)
	}

	grid := widget.NewGridWrap(
		func() int { return len(shown) },
		func() fyne.CanvasObject {
			button := widget.NewButton("", nil)
			button.Importance = widget.LowImportance

			return container.NewGridWrap(reactionPickerCellSize, button)
		},
		func(id widget.GridWrapItemID, object fyne.CanvasObject) {
			cell, ok := object.(*fyne.Container)
			if !ok || id >= len(shown) || len(cell.Objects) == 0 {
				return
			}

			button, ok := cell.Objects[0].(*widget.Button)
			if !ok {
				return
			}

			choice := shown[id]
			button.SetText(choice.text)
			button.OnTapped = func() { choose(choice) }
		},
	)

	search := newCommandEntry(nil)
	search.SetPlaceHolder("search emoji")
	search.OnChanged = func(query string) {
		shown = filterReactionChoices(all, query, reactionPickerLimit)
		grid.Refresh()
		grid.ScrollToTop()
	}
	search.OnSubmitted = func(string) {
		if len(shown) > 0 {
			choose(shown[0])
		}
	}
	search.onEscape = func() bool {
		popup.Hide()

		return true
	}

	content := container.NewBorder(search, nil, nil, nil, grid)

	popup = widget.NewPopUp(content, ui.window.Canvas())

	size := reactionPickerSize
	windowSize := ui.window.Canvas().Size()
	size = fyne.NewSize(min(size.Width, windowSize.Width), min(size.Height, windowSize.Height))

	popup.ShowAtPosition(fyne.NewPos((windowSize.Width-size.Width)/2, (windowSize.Height-size.Height)/2))
	popup.Resize(size)

	ui.window.Canvas().Focus(search)
}

// addReaction toggles the user's reaction with emoji on message, using the
// message's current count and state so the local view stays consistent.
// Must run on the UI thread.
func (ui *chatUI) addReaction(message discord.Message, emoji discord.APIEmoji) {
	// The passed message may be a stale copy; prefer the live one.
	for _, live := range ui.messages {
		if live.ID == message.ID {
			message = live

			break
		}
	}

	count, reacted := 0, false

	for _, reaction := range message.Reactions {
		if reaction.Emoji.APIString() == emoji {
			count, reacted = reaction.Count, reaction.Me

			break
		}
	}

	if stored, ok := ui.reactions.snapshot(message.ID)[string(emoji)]; ok {
		count = stored
	}

	ui.toggleReaction(message.ChannelID, message.ID, emoji, reacted, count)
}

// addReactionChip is the "+" chip ending a reaction row; it opens the
// reaction picker for that message.
func (ui *chatUI) addReactionChip(message discord.Message) fyne.CanvasObject {
	chip := widget.NewButton("+", func() { ui.showReactionPicker(message) })
	chip.Importance = widget.LowImportance

	return chip
}

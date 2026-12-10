package main

import (
	"github.com/ayn2op/arikawa/v3/discord"
)

// messageActionState holds per-window state for message rows: which row
// shows hover, the rows of the current render, and the keyboard selection.
// It lives outside chatUI so the message-action files stay self-contained;
// all access happens on the UI thread.
type messageActionState struct {
	// hoveredRow is the row currently showing hover, so a new row taking
	// hover can clear one left stale by a child hoverable.
	hoveredRow *messageRow

	// rows maps message IDs to their rows in the current render.
	rows map[discord.MessageID]*messageRow

	// selecting is true while keyboard message selection is active.
	selecting bool

	// selectedID is the selected message; selectedIndex is its position in
	// ui.messages, kept so a deleted selection falls back to a neighbour.
	selectedID    discord.MessageID
	selectedIndex int

	// refocusing suppresses leaving selection while a re-render moves
	// focus from the old selected row to its replacement.
	refocusing bool
}

// messageActionStates maps each chat window to its message-action state.
// UI thread only.
var messageActionStates = map[*chatUI]*messageActionState{}

// messageActions returns the window's message-action state, creating it on
// first use. UI thread only.
func (ui *chatUI) messageActions() *messageActionState {
	state, ok := messageActionStates[ui]
	if !ok {
		state = &messageActionState{rows: map[discord.MessageID]*messageRow{}}
		messageActionStates[ui] = state
	}

	return state
}

// activateHover makes row the hovered row, clearing the previous one.
func (state *messageActionState) activateHover(row *messageRow) {
	if state == nil {
		return
	}

	if state.hoveredRow != nil && state.hoveredRow != row {
		state.hoveredRow.clearHover()
	}

	state.hoveredRow = row
}

// isOwnMessage reports whether the logged-in user wrote message.
func (ui *chatUI) isOwnMessage(message discord.Message) bool {
	if ui.state == nil {
		return false
	}

	me, err := ui.state.Me()
	if err != nil || me == nil {
		return false
	}

	return message.Author.ID == me.ID
}

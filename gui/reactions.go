package main

import (
	"sync"

	"fyne.io/fyne/v2"

	"github.com/ayn2op/arikawa/v3/discord"
)

// reactionStore tracks per-message reaction counts fed by gateway events.
//
// Placeholder implementation: stores nothing and renders nothing yet. The
// reactions work fills in apply/snapshot and the chip rendering.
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

// reactionRowWidgets renders the reaction chips for a message.
func (ui *chatUI) reactionRowWidgets(_ discord.Message) []fyne.CanvasObject {
	return nil
}

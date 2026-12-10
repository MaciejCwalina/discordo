package main

import (
	"fyne.io/fyne/v2"

	"github.com/ayn2op/arikawa/v3/gateway"
)

// eventLoop consumes gateway events and updates the open channel's view.
func (ui *chatUI) eventLoop() {
	for {
		var event any
		select {
		case <-ui.stop:
			return
		case event = <-ui.events:
		}

		switch typedEvent := event.(type) {
		case *gateway.MessageReactionAddEvent:
			if typedEvent.ChannelID != ui.selectedChannelID {
				continue
			}

			reactionMessageID := typedEvent.MessageID
			reactionEmoji := string(typedEvent.Emoji.APIString())
			fyne.Do(func() {
				ui.reactions.add(reactionMessageID, reactionEmoji)
				ui.renderMessages()
			})
		case *gateway.MessageReactionRemoveEvent:
			if typedEvent.ChannelID != ui.selectedChannelID {
				continue
			}

			removedMessageID := typedEvent.MessageID
			removedEmoji := string(typedEvent.Emoji.APIString())
			fyne.Do(func() {
				ui.reactions.remove(removedMessageID, removedEmoji)
				ui.renderMessages()
			})
		case *gateway.TypingStartEvent:
			ui.handleTypingEvent(*typedEvent)
		case *gateway.GuildCreateEvent, *gateway.ChannelCreateEvent, *gateway.GuildDeleteEvent, *gateway.ChannelDeleteEvent:
			ui.requestSidebarSync()
		case *gateway.MessageCreateEvent:
			ui.maybeNotify(typedEvent.Message)

			if typedEvent.ChannelID != ui.selectedChannelID {
				continue
			}

			message := typedEvent.Message
			fyne.Do(func() {
				ui.messages = append(ui.messages, message)
				ui.renderMessages()

				if ui.followLatest {
					ui.messagesScroll.ScrollToBottom()
				}
			})
		case *gateway.MessageUpdateEvent:
			if typedEvent.ChannelID != ui.selectedChannelID {
				continue
			}

			updated := typedEvent.Message
			fyne.Do(func() {
				for position, existing := range ui.messages {
					if existing.ID == updated.ID {
						ui.messages[position] = updated

						break
					}
				}

				ui.renderMessages()
			})
		case *gateway.MessageDeleteEvent:
			if typedEvent.ChannelID != ui.selectedChannelID {
				continue
			}

			messageID := typedEvent.ID
			fyne.Do(func() {
				for position, existing := range ui.messages {
					if existing.ID == messageID {
						ui.messages = append(ui.messages[:position], ui.messages[position+1:]...)

						break
					}
				}

				ui.renderMessages()
			})
		}
	}
}

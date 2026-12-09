package main

import (
	"fmt"
	"log"
	"slices"
	"strings"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/widget"

	"github.com/ayn2op/arikawa/v3/discord"
	"github.com/ayn2op/arikawa/v3/gateway"
	"github.com/ayn2op/arikawa/v3/session"
	"github.com/ayn2op/arikawa/v3/state"
)

// sidebarEntry identifies one row in either sidebar list: a guild, the
// Direct Messages pseudo-guild, or a single channel.
type sidebarEntry struct {
	isDM      bool
	guildID   discord.GuildID
	channelID discord.ChannelID
	name      string
}

// chatUI is the main window: guild/channel sidebar, message list, composer.
type chatUI struct {
	window  fyne.Window
	logger  *log.Logger
	session *session.Session
	state   *state.State
	events  chan gateway.Event
	stop    chan struct{}

	guildList   *widget.List
	channelList *widget.List

	sidebarEntries []sidebarEntry
	channelEntries []sidebarEntry

	selectedChannelID discord.ChannelID

	messagesBox    *fyne.Container
	messagesScroll *container.Scroll
	messages       []discord.Message

	composerEntry *widget.Entry
	statusLabel   *widget.Label
}

// newChatUI builds the main window layout around an established session.
func newChatUI(window fyne.Window, logger *log.Logger, discordSession *session.Session, discordState *state.State) *chatUI {
	ui := &chatUI{
		window:  window,
		logger:  logger,
		session: discordSession,
		state:   discordState,
		events:  make(chan gateway.Event, 256),
		stop:    make(chan struct{}),
	}

	ui.guildList = widget.NewList(
		func() int { return len(ui.sidebarEntries) },
		func() fyne.CanvasObject { return widget.NewLabel("") },
		func(id widget.ListItemID, item fyne.CanvasObject) {
			label, ok := item.(*widget.Label)
			if !ok || int(id) >= len(ui.sidebarEntries) {
				return
			}

			label.SetText(ui.sidebarEntries[id].name)
		},
	)
	ui.guildList.OnSelected = func(id widget.ListItemID) {
		ui.onGuildSelected(int(id))
	}

	ui.channelList = widget.NewList(
		func() int { return len(ui.channelEntries) },
		func() fyne.CanvasObject { return widget.NewLabel("") },
		func(id widget.ListItemID, item fyne.CanvasObject) {
			label, ok := item.(*widget.Label)
			if !ok || int(id) >= len(ui.channelEntries) {
				return
			}

			label.SetText(ui.channelEntries[id].name)
		},
	)
	ui.channelList.OnSelected = func(id widget.ListItemID) {
		ui.onChannelSelected(int(id))
	}

	sidebar := container.NewVBox(ui.guildList, ui.channelList)
	sidebar.Resize(fyne.NewSize(240, 600))

	ui.messagesBox = container.NewVBox()
	ui.messagesScroll = container.NewVScroll(ui.messagesBox)

	ui.composerEntry = widget.NewEntry()
	ui.composerEntry.SetPlaceHolder("Send a message...")
	ui.composerEntry.OnSubmitted = func(string) {
		ui.sendMessage()
	}

	sendButton := widget.NewButton("Send", ui.sendMessage)
	composerRow := container.NewBorder(nil, nil, nil, sendButton, ui.composerEntry)

	ui.statusLabel = widget.NewLabel("")
	ui.statusLabel.Wrapping = fyne.TextWrapWord

	center := container.NewBorder(ui.messagesScroll, container.NewVBox(composerRow, ui.statusLabel), nil, nil)
	window.SetContent(container.NewBorder(nil, nil, sidebar, nil, center))

	return ui
}

// start begins event processing and the sidebar refresh ticker.
func (ui *chatUI) start() {
	ui.state.AddChanHandler(ui.events)

	go ui.eventLoop()
	go ui.sidebarTicker()

	ui.syncSidebar()
}

// setStatus updates the status label from any goroutine.
func (ui *chatUI) setStatus(text string) {
	fyne.Do(func() {
		ui.statusLabel.SetText(text)
	})
}

// syncSidebar reloads the guild list (plus the DMs pseudo-guild) from state.
func (ui *chatUI) syncSidebar() {
	entries := []sidebarEntry{{isDM: true, name: "Direct Messages"}}

	guilds, err := ui.state.Guilds()
	if err != nil {
		ui.logger.Printf("guild sync failed: %v", err)
	}

	for _, guild := range guilds {
		entries = append(entries, sidebarEntry{guildID: guild.ID, name: guild.Name})
	}

	fyne.Do(func() {
		ui.sidebarEntries = entries
		ui.guildList.Refresh()
	})
}

// sidebarTicker periodically re-syncs the sidebar so newly joined guilds
// and channels appear without restarting the client.
func (ui *chatUI) sidebarTicker() {
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-ui.stop:
			return
		case <-ticker.C:
			ui.syncSidebar()
		}
	}
}

// onGuildSelected loads the channel list for the selected guild or DMs.
func (ui *chatUI) onGuildSelected(index int) {
	if index < 0 || index >= len(ui.sidebarEntries) {
		return
	}

	entry := ui.sidebarEntries[index]

	var channels []discord.Channel
	var err error
	if entry.isDM {
		channels, err = ui.state.PrivateChannels()
	} else {
		channels, err = ui.state.Channels(entry.guildID)
	}

	if err != nil {
		ui.logger.Printf("channel load failed for %v: %v", entry.guildID, err)
	}

	entries := make([]sidebarEntry, 0, len(channels))
	for _, channel := range channels {
		switch {
		case entry.isDM && channel.Type == discord.DirectMessage:
			entries = append(entries, sidebarEntry{isDM: true, channelID: channel.ID, name: dmChannelName(channel)})
		case !entry.isDM && channel.Type == discord.GuildText:
			entries = append(entries, sidebarEntry{channelID: channel.ID, name: "# " + channel.Name})
		}
	}

	fyne.Do(func() {
		ui.channelEntries = entries
		ui.channelList.Refresh()
	})
}

// dmChannelName renders a recipient's name for a DM channel row.
func dmChannelName(channel discord.Channel) string {
	if len(channel.DMRecipients) > 0 {
		recipient := channel.DMRecipients[0]

		return recipient.Username
	}

	return "Direct Message"
}

// onChannelSelected switches the message view to the chosen channel.
func (ui *chatUI) onChannelSelected(index int) {
	if index < 0 || index >= len(ui.channelEntries) {
		return
	}

	ui.selectedChannelID = ui.channelEntries[index].channelID
	ui.loadMessages()
}

// loadMessages fetches recent history for the selected channel.
func (ui *chatUI) loadMessages() {
	channelID := ui.selectedChannelID

	go func() {
		messages, err := ui.session.Client.Messages(channelID, 50)
		fyne.Do(func() {
			if err != nil {
				ui.setStatus(fmt.Sprintf("failed to load messages: %v", err))

				return
			}

			// The API returns newest first; render oldest first.
			ui.messages = slices.Clone(messages)
			slices.Reverse(ui.messages)

			ui.renderMessages()
			ui.messagesScroll.ScrollToBottom()
		})
	}()
}

// renderMessages rebuilds the message list widget. Must run on the UI thread.
func (ui *chatUI) renderMessages() {
	ui.messagesBox.Objects = nil
	for _, message := range ui.messages {
		ui.messagesBox.Add(ui.messageWidget(message))
	}

	ui.messagesBox.Refresh()
}

// messageWidget renders one message as a wrapped label.
func (ui *chatUI) messageWidget(message discord.Message) fyne.CanvasObject {
	timestamp := message.Timestamp.Format("Jan 02 15:04")
	text := fmt.Sprintf("[%s] %s: %s", timestamp, message.Author.Username, message.Content)

	label := widget.NewLabel(text)
	label.Wrapping = fyne.TextWrapWord

	return label
}

// eventLoop consumes gateway events and updates the open channel's view.
func (ui *chatUI) eventLoop() {
	for event := range ui.events {
		switch typedEvent := event.(type) {
		case *gateway.MessageCreateEvent:
			if typedEvent.ChannelID != ui.selectedChannelID {
				continue
			}

			message := typedEvent.Message
			fyne.Do(func() {
				ui.messages = append(ui.messages, message)
				ui.renderMessages()
				ui.messagesScroll.ScrollToBottom()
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

// sendMessage posts the composer text to the selected channel.
func (ui *chatUI) sendMessage() {
	content := strings.TrimSpace(ui.composerEntry.Text)
	if content == "" || ui.selectedChannelID == 0 {
		return
	}

	ui.composerEntry.SetText("")

	channelID := ui.selectedChannelID

	go func() {
		_, err := ui.session.Client.SendMessage(channelID, content)
		if err != nil {
			ui.logger.Printf("send failed: %v", err)
			ui.setStatus(fmt.Sprintf("failed to send: %v", err))

			return
		}

		// The sent message arrives back through MESSAGE_CREATE.
		ui.setStatus("")
	}()
}

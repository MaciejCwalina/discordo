package main

import (
	"cmp"
	"fmt"
	"log"
	"slices"
	"strings"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/theme"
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

	// sidebarSignal triggers debounced sidebar refreshes after gateway
	// events change the guild or channel set.
	sidebarSignal chan struct{}

	guildList   *widget.List
	channelList *widget.List

	sidebarEntries []sidebarEntry
	channelEntries []sidebarEntry

	selectedChannelID discord.ChannelID
	selectedGuild     sidebarEntry

	// reactions holds per-message reaction counts fed by gateway events.
	reactions *reactionStore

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

		reactions:     newReactionStore(),
		sidebarSignal: make(chan struct{}, 8),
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

	// Lists report a near-zero MinSize by default, which collapses the
	// sidebar in the border layout; pin a usable width instead.
	sidebar := container.New(
		splitLayout{topFraction: 0.45},
		newMinSizeWrap(ui.guildList, fyne.NewSize(240, 120)),
		newMinSizeWrap(ui.channelList, fyne.NewSize(240, 120)),
	)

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

	// The message scroll must sit in the border's center slot: top/bottom
	// slots pack at MinSize height, which collapsed the viewport to one line.
	center := container.NewBorder(nil, container.NewVBox(composerRow, ui.statusLabel), nil, nil, ui.messagesScroll)
	window.SetContent(container.NewBorder(nil, nil, sidebar, nil, center))

	return ui
}

// start begins event processing, scrollback polling, the reconnect
// watchdog and the sidebar refresh ticker.
func (ui *chatUI) start() {
	ui.state.AddChanHandler(ui.events)

	go ui.eventLoop()
	go ui.sidebarSyncLoop()

	ui.startScrollback()
	go startReconnectWatchdog(func() *session.Session { return ui.session }, ui.setStatus, ui.logger, ui.stop)

	ui.syncSidebar()
}

// splitLayout stacks two objects vertically, giving the first one the given
// fraction of the available height. Fyne's VBox packs children at their
// MinSize height instead of stretching them, which left the sidebar lists
// collapsed at the top of the window.
type splitLayout struct {
	topFraction float32
}

// Layout positions the two objects across the full allocated height.
func (layout splitLayout) Layout(objects []fyne.CanvasObject, size fyne.Size) {
	if len(objects) < 2 {
		return
	}

	topHeight := size.Height * layout.topFraction

	objects[0].Move(fyne.NewPos(0, 0))
	objects[0].Resize(fyne.NewSize(size.Width, topHeight))

	objects[1].Move(fyne.NewPos(0, topHeight))
	objects[1].Resize(fyne.NewSize(size.Width, size.Height-topHeight))
}

// MinSize sums the children's minimum sizes.
func (layout splitLayout) MinSize(objects []fyne.CanvasObject) fyne.Size {
	width := float32(0)
	height := float32(0)

	for _, object := range objects {
		minSize := object.MinSize()
		if minSize.Width > width {
			width = minSize.Width
		}

		height += minSize.Height
	}

	return fyne.NewSize(width, height)
}

// minSizeWrap pins a minimum size on a child object. Fyne's List reports a
// near-zero MinSize, which collapses sidebar columns in border layouts.
type minSizeWrap struct {
	widget.BaseWidget

	inner fyne.CanvasObject
	min   fyne.Size
}

// newMinSizeWrap wraps inner and reports min as its minimum size.
func newMinSizeWrap(inner fyne.CanvasObject, min fyne.Size) *minSizeWrap {
	wrap := &minSizeWrap{
		inner: inner,
		min:   min,
	}
	wrap.ExtendBaseWidget(wrap)

	return wrap
}

// MinSize reports the pinned minimum instead of the inner object's.
func (wrap *minSizeWrap) MinSize() fyne.Size {
	return wrap.min
}

// CreateRenderer lays out the inner object at the wrap's allocated size.
func (wrap *minSizeWrap) CreateRenderer() fyne.WidgetRenderer {
	return widget.NewSimpleRenderer(wrap.inner)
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

	// Gateway events arrive out of order; sort so the sidebar does not
	// reshuffle under the cursor on every refresh.
	slices.SortStableFunc(entries, func(a, b sidebarEntry) int {
		return strings.Compare(a.name, b.name)
	})

	fyne.Do(func() {
		ui.sidebarEntries = entries
		ui.guildList.Refresh()
	})
}

// sidebarTicker periodically re-syncs the sidebar so newly joined guilds
// and channels appear without restarting the client.
// sidebarSyncLoop keeps the sidebar fresh: promptly after relevant gateway
// events (debounced) and periodically as a backstop.
func (ui *chatUI) sidebarSyncLoop() {
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-ui.stop:
			return
		case <-ticker.C:
			ui.syncSidebar()
		case <-ui.sidebarSignal:
			// Coalesce bursts of events into a single refresh.
			time.Sleep(300 * time.Millisecond)

			draining := true
			for draining {
				draining = false
				select {
				case <-ui.sidebarSignal:
					draining = true
				default:
				}
			}

			ui.syncSidebar()
		}
	}
}

// requestSidebarSync asks for a debounced sidebar refresh.
func (ui *chatUI) requestSidebarSync() {
	select {
	case ui.sidebarSignal <- struct{}{}:
	default:
	}
}

// onGuildSelected loads the channel list for the selected guild or DMs.
func (ui *chatUI) onGuildSelected(index int) {
	if index < 0 || index >= len(ui.sidebarEntries) {
		return
	}

	entry := ui.sidebarEntries[index]
	ui.selectedGuild = entry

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

	ui.applyChannelEntries(entry, channels)

	// A guild can arrive before its channels are cached; fetch them in the
	// background so the UI thread never blocks on the network.
	if !entry.isDM && len(channels) == 0 && err == nil {
		go func() {
			fetched, fetchErr := ui.session.Client.Channels(entry.guildID)
			if fetchErr != nil {
				ui.logger.Printf("channel fetch failed for %v: %v", entry.guildID, fetchErr)

				return
			}

			fyne.Do(func() {
				if ui.selectedGuild.guildID != entry.guildID || ui.selectedGuild.isDM != entry.isDM {
					return
				}

				ui.applyChannelEntries(entry, fetched)
			})
		}()
	}
}

// applyChannelEntries filters and sorts channels into the channel list.
func (ui *chatUI) applyChannelEntries(entry sidebarEntry, channels []discord.Channel) {
	entries := make([]sidebarEntry, 0, len(channels))
	for _, channel := range channels {
		switch {
		case entry.isDM && channel.Type == discord.DirectMessage:
			entries = append(entries, sidebarEntry{isDM: true, channelID: channel.ID, name: dmChannelName(channel)})
		case !entry.isDM && channel.Type == discord.GuildText:
			entries = append(entries, sidebarEntry{channelID: channel.ID, name: "# " + channel.Name})
		}
	}

	slices.SortStableFunc(entries, func(a, b sidebarEntry) int {
		return strings.Compare(a.name, b.name)
	})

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

	ui.showCachedMessages()
	go ui.refreshMessages()
}

// showCachedMessages renders whatever the state cache already holds for the
// selected channel so switching channels feels instant; a background REST
// refresh fills in anything the cache missed.
func (ui *chatUI) showCachedMessages() {
	channelID := ui.selectedChannelID

	cached, err := ui.state.Cabinet.Messages(channelID)
	if err != nil || len(cached) == 0 {
		return
	}

	// Snowflake IDs increase over time; sorting makes the order
	// deterministic regardless of how the store kept them.
	slices.SortStableFunc(cached, func(a, b discord.Message) int {
		return cmp.Compare(a.ID, b.ID)
	})

	fyne.Do(func() {
		if ui.selectedChannelID != channelID {
			return
		}

		ui.messages = cached
		ui.renderMessages()
		ui.messagesScroll.ScrollToBottom()
	})
}

// refreshMessages replaces the cached view with authoritative history.
func (ui *chatUI) refreshMessages() {
	channelID := ui.selectedChannelID

	messages, err := ui.session.Client.Messages(channelID, 50)
	fyne.Do(func() {
		if ui.selectedChannelID != channelID {
			return
		}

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
}

// renderMessages rebuilds the message list widget. Must run on the UI thread.
func (ui *chatUI) renderMessages() {
	ui.messagesBox.Objects = nil
	for _, message := range ui.messages {
		ui.messagesBox.Add(ui.messageWidget(message))
	}

	ui.messagesBox.Refresh()
}

// messageWidget renders one message as a single IRC-style line: timestamp,
// author and content. Reactions and embeds, when present, sit below it.
func (ui *chatUI) messageWidget(message discord.Message) fyne.CanvasObject {
	timestamp := message.Timestamp.Format("3:04 PM")

	line := widget.NewRichText()
	line.Segments = append(line.Segments,
		&widget.TextSegment{
			Text:  timestamp + " ",
			Style: widget.RichTextStyle{ColorName: theme.ColorNamePlaceHolder},
		},
		&widget.TextSegment{
			Text:  message.Author.Username + "  ",
			Style: widget.RichTextStyle{TextStyle: fyne.TextStyle{Bold: true}},
		},
	)
	line.Segments = append(line.Segments, inlineSegments(message.Content)...)
	line.Wrapping = fyne.TextWrapWord

	below := ui.reactionRowWidgets(message)
	below = append(below, messageImageWidgets(message)...)
	below = append(below, embedWidgets(message.Embeds)...)
	if len(below) == 0 {
		return line
	}

	return container.NewBorder(nil, container.NewVBox(below...), nil, nil, line)
}

// eventLoop consumes gateway events and updates the open channel's view.
func (ui *chatUI) eventLoop() {
	for event := range ui.events {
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

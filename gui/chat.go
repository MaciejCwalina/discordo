package main

import (
	"log"
	"sync"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"github.com/ayn2op/arikawa/v3/discord"
	"github.com/ayn2op/arikawa/v3/gateway"
	"github.com/ayn2op/arikawa/v3/session"
	"github.com/ayn2op/arikawa/v3/state"
)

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

	rail        *serverRail
	channelList *widget.List
	members     *memberList

	railEntries    []railEntry
	channelEntries []sidebarEntry

	// sidebarChannels maps each rail entry's guild ID to its channel rows;
	// DMs live under the zero guild ID.
	sidebarChannels map[discord.GuildID][]sidebarEntry

	selectedChannelID discord.ChannelID
	selectedGuild     sidebarEntry

	// selectedRail is the rail entry whose channels the sidebar lists.
	// The zero value is a guild entry, so newChatUI starts it on DMs.
	selectedRail railEntry

	// reactions holds per-message reaction counts fed by gateway events.
	reactions *reactionStore

	messagesBox    *fyne.Container
	messagesScroll *container.Scroll
	messages       []discord.Message

	// followLatest keeps the view pinned to the newest message while the
	// user is at the bottom; scrolling up releases it.
	followLatest bool

	composerEntry *commandEntry
	promptText    *widget.RichText
	statusLabel   *widget.Label
	headerLabel   *widget.Label

	// sidebars are the rail+channel column and the member list, hidden
	// together by toggleSidebars.
	sidebars []fyne.CanvasObject

	// promptChannel is the open channel's name shown before the input.
	promptChannel string

	// pendingFiles are local paths sent with the next message.
	pendingFiles []string

	// notifications decides which incoming messages raise desktop alerts.
	notifications notifier

	// typingSweepOnce starts this UI's typing-indicator sweeper; it stops
	// with ui.stop so a logged-out UI is not swept.
	typingSweepOnce sync.Once

	// removeEventHandler detaches ui.events from the state on logout.
	removeEventHandler func()

	// replyTo is the message the next sent message replies to, if any.
	replyTo *discord.Message

	// transcriptLabel holds the selectable plain-text view of select mode.
	transcriptLabel  *widget.Label
	transcriptScroll *container.Scroll
	selectModeButton *widget.Button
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

		selectedRail:  railEntry{IsDM: true},
		reactions:     newReactionStore(),
		sidebarSignal: make(chan struct{}, 8),
	}

	ui.rail = newServerRail()
	ui.rail.SetOnSelected(ui.onRailSelected)

	ui.members = newMemberList(discordState)

	// The channel column is the folding server tree with unread markers.
	ui.channelList = ui.newSidebarList()

	// Lists report a near-zero MinSize by default, which collapses the
	// sidebar in the border layout; pin a usable width instead.
	sidebar := newMinSizeWrap(ui.channelList, fyne.NewSize(240, 120))
	leftColumn := container.NewBorder(nil, nil, ui.rail, nil, sidebar)

	ui.messagesBox = container.NewVBox()
	ui.messagesScroll = container.NewVScroll(newGrowWatcher(ui.messagesBox, ui.onMessagesGrew))
	ui.messagesScroll.OnScrolled = func(offset fyne.Position) {
		contentHeight := ui.messagesScroll.Content.MinSize().Height
		viewportHeight := ui.messagesScroll.Size().Height
		ui.followLatest = offset.Y >= contentHeight-viewportHeight-followLatestThreshold
	}

	ui.composerEntry = newCommandEntry(ui.handleShortcut)
	ui.composerEntry.onEscape = ui.cancelReply
	ui.composerEntry.onEmptyUp = ui.startMessageSelection
	ui.composerEntry.SetPlaceHolder("message, or /help for commands")
	ui.composerEntry.OnSubmitted = func(string) {
		ui.sendMessage()
	}

	ui.promptText = columnText("", theme.ColorNamePrimary, fyne.TextAlignLeading)
	ui.promptText.Truncation = fyne.TextTruncateOff
	inputBar := container.NewBorder(nil, nil, ui.promptText, nil, ui.composerEntry)

	ui.statusLabel = widget.NewLabel("")
	ui.statusLabel.Wrapping = fyne.TextWrapWord
	ui.statusLabel.Importance = widget.LowImportance
	ui.statusLabel.Hide()

	ui.headerLabel = widget.NewLabel("")
	ui.selectModeButton = widget.NewButton("select", ui.toggleSelectMode)
	ui.selectModeButton.Importance = widget.LowImportance
	pinsButton := widget.NewButton("pins", ui.showPins)
	pinsButton.Importance = widget.LowImportance
	threadsButton := widget.NewButton("threads", ui.showThreads)
	threadsButton.Importance = widget.LowImportance
	headerBar := container.NewBorder(nil, nil, nil, container.NewHBox(pinsButton, threadsButton, ui.selectModeButton), container.NewPadded(ui.headerLabel))

	ui.transcriptLabel = widget.NewLabel("")
	ui.transcriptLabel.Selectable = true
	ui.transcriptLabel.Wrapping = fyne.TextWrapWord
	ui.transcriptScroll = container.NewVScroll(ui.transcriptLabel)
	ui.transcriptScroll.Hide()

	// The message scroll must sit in the border's center slot: top/bottom
	// slots pack at MinSize height, which collapsed the viewport to one line.
	center := container.NewBorder(headerBar, nil, nil, nil, container.NewStack(ui.messagesScroll, ui.transcriptScroll))

	// The input bar spans the full window width under the sidebars, like
	// a terminal client's input line.
	ui.sidebars = []fyne.CanvasObject{leftColumn, ui.members}
	mainArea := container.NewBorder(nil, nil, leftColumn, ui.members, center)
	tabsBar := ui.newNavTabsBar()
	statusBar := ui.newNavStatusBar()
	window.SetContent(container.NewBorder(tabsBar, container.NewVBox(ui.statusLabel, inputBar, statusBar), nil, nil, mainArea))
	ui.registerTabShortcuts(window.Canvas())

	window.Canvas().AddShortcut(toggleSidebarsShortcut, func(fyne.Shortcut) {
		ui.toggleSidebars()
	})
	window.Canvas().AddShortcut(toggleSelectModeShortcut, func(fyne.Shortcut) {
		ui.toggleSelectMode()
	})
	window.SetOnDropped(ui.onFilesDropped)
	ui.notifications.watchFocus(fyne.CurrentApp())
	ui.applySavedLayout()
	ui.setPrompt("")

	return ui
}

// start begins event processing, scrollback polling, the reconnect
// watchdog and the sidebar refresh ticker.
func (ui *chatUI) start() {
	ui.removeEventHandler = ui.state.AddChanHandler(ui.events)

	go ui.eventLoop()
	go ui.sidebarSyncLoop()

	ui.startScrollback()
	go startReconnectWatchdog(func() *session.Session { return ui.session }, func(text string) {
		ui.setStatus(text)
		ui.noteReconnectStatus(text)
	}, ui.logger, ui.stop)
	ui.startNavStatus()

	ui.syncSidebar()
	ui.wireNavActivity()
	ui.reopenLastChannel()
}

// followLatestThreshold is how close to the bottom, in pixels, still
// counts as following the newest message.
const followLatestThreshold = 32

// scrollToLatest pins the view to the newest message, now and as wrapped
// lines and images settle. Must run on the UI thread.
func (ui *chatUI) scrollToLatest() {
	ui.followLatest = true
	ui.messagesScroll.ScrollToBottom()
}

// onMessagesGrew re-pins the view after the message list changes height:
// wrapped text only reaches its final height after layout, so a scroll
// issued right after rendering falls short of the bottom.
func (ui *chatUI) onMessagesGrew() {
	if ui.followLatest {
		ui.messagesScroll.ScrollToBottom()
	}
}

// growWatcher wraps scroll content and reports when its height changes.
type growWatcher struct {
	widget.BaseWidget

	inner    fyne.CanvasObject
	onChange func()
}

// newGrowWatcher wraps inner and calls onChange after each height change.
func newGrowWatcher(inner fyne.CanvasObject, onChange func()) *growWatcher {
	watcher := &growWatcher{inner: inner, onChange: onChange}
	watcher.ExtendBaseWidget(watcher)

	return watcher
}

// Resize applies the new size and reports height changes.
func (watcher *growWatcher) Resize(size fyne.Size) {
	heightChanged := size.Height != watcher.Size().Height
	watcher.BaseWidget.Resize(size)

	if heightChanged && watcher.onChange != nil {
		watcher.onChange()
	}
}

// CreateRenderer lays the wrapped content out at the watcher's size.
func (watcher *growWatcher) CreateRenderer() fyne.WidgetRenderer {
	return widget.NewSimpleRenderer(watcher.inner)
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

		// An empty status takes no space above the input bar.
		if text == "" {
			ui.statusLabel.Hide()
		} else {
			ui.statusLabel.Show()
		}
	})
}

package main

import (
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/driver/desktop"
	"fyne.io/fyne/v2/widget"
)

// completionPopupMaxRows is how many suggestions are visible at once; the
// rest scroll.
const completionPopupMaxRows = 8

// completionPopupMaxWidth keeps the popup readable on wide windows.
const completionPopupMaxWidth float32 = 420

// composerState is the input line's own state: the outgoing typing
// throttle and the autocomplete popup. It hangs off commandEntry so no
// chatUI fields are needed.
type composerState struct {
	ui    *chatUI
	entry *commandEntry

	typing typingThrottle

	popup *widget.PopUp
	list  *widget.List
	proxy *keyboardProxy

	items       []completionItem
	highlighted int
	token       completionToken

	// replacing is set while a pick rewrites the text, so the resulting
	// change event does not reopen the popup.
	replacing bool
}

// ensureComposer wires typing indicators and autocomplete into the input
// line once. It is called lazily from setPrompt (which newChatUI calls right
// after building the entry), so it needs no hook in chat.go. Must run on
// the UI thread.
func (ui *chatUI) ensureComposer() *composerState {
	entry := ui.composerEntry
	if entry == nil {
		return nil
	}

	if entry.composer != nil {
		return entry.composer
	}

	composer := &composerState{ui: ui, entry: entry}
	entry.composer = composer

	previousOnChanged := entry.OnChanged
	entry.OnChanged = func(text string) {
		if previousOnChanged != nil {
			previousOnChanged(text)
		}

		composer.onTextChanged(text)
	}

	entry.onCompletionKey = composer.handleKey
	entry.onCursorMoved = composer.refresh

	return composer
}

// onTextChanged announces typing and updates the suggestions.
func (composer *composerState) onTextChanged(text string) {
	if composer.replacing {
		return
	}

	composer.ui.announceTyping(text, &composer.typing)
	composer.refresh()
}

// refresh recomputes the token at the cursor and shows, updates or hides
// the popup to match.
func (composer *composerState) refresh() {
	if composer.replacing {
		return
	}

	text := []rune(composer.entry.Text)
	cursor := entryCursorOffset(composer.entry.Text, composer.entry.CursorRow, composer.entry.CursorColumn)

	// /commands keep their own syntax ("/#channel", "/@name"); completing
	// inside them would insert raw mention markup.
	isCommand := strings.HasPrefix(composer.entry.Text, "/") && !strings.HasPrefix(composer.entry.Text, "//")

	token, found := findCompletionToken(text, cursor)
	if !found || isCommand {
		composer.hide()

		return
	}

	items := composer.ui.completionsFor(token)
	if len(items) == 0 {
		composer.hide()

		return
	}

	composer.token = token
	composer.items = items
	composer.highlighted = 0
	composer.show()
}

// entryCursorOffset converts an Entry row/column cursor into a rune offset
// into its text.
func entryCursorOffset(text string, row, column int) int {
	lines := strings.Split(text, "\n")
	offset := 0

	for index := 0; index < row && index < len(lines); index++ {
		offset += len([]rune(lines[index])) + 1
	}

	return offset + column
}

// visible reports whether the popup is showing.
func (composer *composerState) visible() bool {
	return composer.popup != nil && composer.popup.Visible()
}

// show displays the popup above the input line, building it on first use.
func (composer *composerState) show() {
	window := composer.ui.window
	if window == nil {
		return
	}

	if composer.popup == nil {
		composer.build(window.Canvas())
	}

	composer.list.Refresh()
	composer.list.ScrollToTop()

	// Rows are label-high plus the list's separator line.
	rowHeight := widget.NewLabel("Xy").MinSize().Height + 1
	rows := min(len(composer.items), completionPopupMaxRows)
	size := fyne.NewSize(min(composer.entry.Size().Width, completionPopupMaxWidth), rowHeight*float32(rows))

	anchor := fyne.CurrentApp().Driver().AbsolutePositionForObject(composer.entry)

	composer.popup.ShowAtPosition(anchor)
	composer.popup.Resize(size)

	// The popup's final height includes its own padding, so it is only
	// known after sizing; then lift it to sit just above the input line.
	composer.popup.Move(fyne.NewPos(anchor.X, max(0, anchor.Y-composer.popup.Size().Height)))

	// The popup is an overlay with its own focus manager, so keys now go
	// to it; the proxy hands them back to the input line.
	window.Canvas().Focus(composer.proxy)
}

// build creates the popup, its list and the keyboard proxy.
func (composer *composerState) build(target fyne.Canvas) {
	composer.list = widget.NewList(
		func() int { return len(composer.items) },
		func() fyne.CanvasObject {
			label := widget.NewLabel("")
			label.Truncation = fyne.TextTruncateEllipsis

			return label
		},
		func(id widget.ListItemID, object fyne.CanvasObject) {
			label, ok := object.(*widget.Label)
			if !ok || id >= len(composer.items) {
				return
			}

			// The keyboard highlight is drawn by importance rather than
			// list selection, because selecting would fire OnSelected.
			label.Importance = widget.MediumImportance
			label.TextStyle = fyne.TextStyle{}
			if id == composer.highlighted {
				label.Importance = widget.HighImportance
				label.TextStyle = fyne.TextStyle{Bold: true}
			}

			label.SetText(composer.items[id].label)
		},
	)
	composer.list.OnSelected = func(id widget.ListItemID) {
		composer.list.UnselectAll()
		composer.pick(id)
	}

	composer.proxy = newKeyboardProxy(composer.entry)

	content := container.NewBorder(nil, composer.proxy, nil, nil, composer.list)
	composer.popup = widget.NewPopUp(content, target)
}

// hide dismisses the popup, if shown.
func (composer *composerState) hide() {
	if composer.visible() {
		composer.popup.Hide()
	}

	composer.items = nil
}

// moveHighlight steps the keyboard highlight, wrapping at both ends.
func (composer *composerState) moveHighlight(delta int) {
	count := len(composer.items)
	if count == 0 {
		return
	}

	composer.highlighted = ((composer.highlighted+delta)%count + count) % count
	composer.list.Refresh()
	composer.list.ScrollTo(composer.highlighted)
}

// handleKey takes navigation keys while the popup is open and reports
// whether it consumed the key.
func (composer *composerState) handleKey(event *fyne.KeyEvent) bool {
	if !composer.visible() {
		return false
	}

	switch event.Name {
	case fyne.KeyUp:
		composer.moveHighlight(-1)
	case fyne.KeyDown:
		composer.moveHighlight(1)
	case fyne.KeyTab, fyne.KeyReturn, fyne.KeyEnter:
		composer.pick(composer.highlighted)
	case fyne.KeyEscape:
		composer.hide()
	default:
		return false
	}

	return true
}

// pick replaces the token with the chosen item plus a space and closes
// the popup.
func (composer *composerState) pick(index int) {
	if index < 0 || index >= len(composer.items) {
		return
	}

	item := composer.items[index]
	token := composer.token
	composer.hide()

	text := []rune(composer.entry.Text)
	if token.end > len(text) || token.start > token.end {
		return
	}

	insert := []rune(item.insert + " ")

	replaced := make([]rune, 0, len(text)+len(insert))
	replaced = append(replaced, text[:token.start]...)
	replaced = append(replaced, insert...)
	replaced = append(replaced, text[token.end:]...)

	composer.replacing = true
	composer.entry.SetText(string(replaced))
	composer.replacing = false

	// SetText leaves the cursor clamped wherever it was; put it after the
	// inserted text instead.
	cursor := token.start + len(insert)
	before := string(replaced[:cursor])
	composer.entry.CursorRow = strings.Count(before, "\n")
	composer.entry.CursorColumn = len([]rune(before[strings.LastIndex(before, "\n")+1:]))
	composer.entry.Refresh()

	composer.ui.announceTyping(composer.entry.Text, &composer.typing)
}

// keyboardProxy is an invisible focusable widget inside the popup. Fyne
// gives each overlay its own focus manager, so while the popup is open the
// input line would get no keys; the proxy forwards them so typing goes on
// and navigation keys reach commandEntry.TypedKey.
type keyboardProxy struct {
	widget.BaseWidget

	target *commandEntry
}

// newKeyboardProxy builds a proxy that forwards keys to target.
func newKeyboardProxy(target *commandEntry) *keyboardProxy {
	proxy := &keyboardProxy{target: target}
	proxy.ExtendBaseWidget(proxy)

	return proxy
}

// CreateRenderer draws nothing; the proxy only exists to hold focus.
func (proxy *keyboardProxy) CreateRenderer() fyne.WidgetRenderer {
	return widget.NewSimpleRenderer(canvas.NewRectangle(nil))
}

// MinSize is zero so the proxy takes no room in the popup.
func (proxy *keyboardProxy) MinSize() fyne.Size {
	return fyne.Size{}
}

// FocusGained is required by fyne.Focusable; the input line keeps showing
// its own cursor, so nothing changes visually.
func (proxy *keyboardProxy) FocusGained() {}

// FocusLost is required by fyne.Focusable.
func (proxy *keyboardProxy) FocusLost() {}

// TypedRune forwards typed characters to the input line.
func (proxy *keyboardProxy) TypedRune(character rune) {
	proxy.target.TypedRune(character)
}

// TypedKey forwards keys to the input line, which offers them to the popup
// first.
func (proxy *keyboardProxy) TypedKey(event *fyne.KeyEvent) {
	proxy.target.TypedKey(event)
}

// TypedShortcut forwards shortcuts (paste, app shortcuts) to the input line.
func (proxy *keyboardProxy) TypedShortcut(shortcut fyne.Shortcut) {
	proxy.target.TypedShortcut(shortcut)
}

// KeyDown forwards raw key presses so Shift-selection keeps working.
func (proxy *keyboardProxy) KeyDown(event *fyne.KeyEvent) {
	proxy.target.KeyDown(event)
}

// KeyUp forwards raw key releases.
func (proxy *keyboardProxy) KeyUp(event *fyne.KeyEvent) {
	proxy.target.KeyUp(event)
}

// AcceptsTab keeps Tab from moving focus, so it can pick a suggestion.
func (proxy *keyboardProxy) AcceptsTab() bool {
	return true
}

// The proxy must satisfy these for the driver to route keys to it.
var (
	_ fyne.Focusable    = (*keyboardProxy)(nil)
	_ fyne.Shortcutable = (*keyboardProxy)(nil)
	_ desktop.Keyable   = (*keyboardProxy)(nil)
	_ fyne.Tabbable     = (*keyboardProxy)(nil)
)

// setComposerTextQuietly replaces the input line's text without announcing
// typing or opening suggestions, for text the user did not just type.
// Must run on the UI thread.
func (ui *chatUI) setComposerTextQuietly(text string) {
	composer := ui.ensureComposer()
	if composer == nil {
		return
	}

	composer.replacing = true
	ui.composerEntry.SetText(text)
	composer.replacing = false
}

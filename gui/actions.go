package main

import (
	"fmt"
	"strings"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/driver/desktop"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"github.com/ayn2op/arikawa/v3/discord"
)

// rowHoverGrace delays hiding a row's actions so the pointer can travel
// from the row onto its buttons, which takes hover away from the row.
const rowHoverGrace = 120 * time.Millisecond

// rowEdgeMargin is how close to a row's edge, in pixels, the pointer's
// predicted position may come before a MouseOut counts as leaving the row
// rather than moving onto one of its hoverable children.
const rowEdgeMargin = 2

// messageRow wraps one message's line. Hovering highlights it and shows
// its action buttons; right-clicking opens its context menu. While the
// message is keyboard-selected the row holds focus and handles keys.
type messageRow struct {
	widget.BaseWidget

	messageID discord.MessageID

	content    fyne.CanvasObject
	actions    fyne.CanvasObject
	background *canvas.Rectangle

	// tracker makes sure only one row shows hover at a time.
	tracker *messageActionState

	rowHovered     bool
	actionsHovered bool

	// childHovered is set when the pointer left the row for one of its own
	// hoverable children (reaction chips, link cards). Fyne hands hover to
	// the topmost Hoverable only, so the row sees a MouseOut even though
	// the pointer is still inside it.
	childHovered bool

	// lastPointer and previousPointer are the two most recent pointer
	// positions inside the row, used to predict where a MouseOut went.
	lastPointer     fyne.Position
	previousPointer fyne.Position
	pointerSamples  int

	// selected marks the keyboard-selected message.
	selected bool

	onMenu      func(position fyne.Position)
	onKey       func(event *fyne.KeyEvent)
	onRune      func(character rune)
	onFocusLost func(row *messageRow)
}

var (
	_ desktop.Hoverable      = (*messageRow)(nil)
	_ fyne.SecondaryTappable = (*messageRow)(nil)
	_ fyne.Focusable         = (*messageRow)(nil)
	_ fyne.Disableable       = (*messageRow)(nil)
	_ desktop.Hoverable      = (*actionButton)(nil)
)

// newMessageRow builds the hover and menu wrapper for a message line.
func (ui *chatUI) newMessageRow(content fyne.CanvasObject, message discord.Message) *messageRow {
	state := ui.messageActions()

	row := &messageRow{
		messageID:  message.ID,
		content:    content,
		background: canvas.NewRectangle(theme.Color(theme.ColorNameHover)),
		tracker:    state,
	}

	buttons := []fyne.CanvasObject{
		newActionButton("reply", theme.MailReplyIcon(), func() { ui.startReply(message) }, row.setActionsHovered),
		newActionButton("copy", theme.ContentCopyIcon(), func() { ui.copyMessageText(message) }, row.setActionsHovered),
		newActionButton("react", theme.ContentAddIcon(), func() { ui.showReactionPicker(message) }, row.setActionsHovered),
	}

	if ui.isOwnMessage(message) {
		buttons = append(buttons,
			newActionButton("edit", theme.DocumentCreateIcon(), func() { ui.showEditMessage(message) }, row.setActionsHovered),
			newActionButton("delete", theme.DeleteIcon(), func() { ui.confirmDeleteMessage(message) }, row.setActionsHovered),
		)
	}

	row.actions = newActionStrip(buttons...)

	row.onMenu = func(position fyne.Position) {
		ui.showMessageMenu(message, position)
	}
	row.onKey = ui.selectionTypedKey
	row.onRune = ui.selectionTypedRune
	row.onFocusLost = ui.selectionFocusLost

	if state.rows != nil {
		state.rows[message.ID] = row
	}

	row.selected = state.selecting && state.selectedID == message.ID

	row.ExtendBaseWidget(row)
	row.applyHover()

	return row
}

// MouseIn highlights the row and shows its actions.
func (row *messageRow) MouseIn(event *desktop.MouseEvent) {
	row.rowHovered = true
	row.childHovered = false
	row.pointerSamples = 0
	row.recordPointer(event.Position)
	row.tracker.activateHover(row)
	row.applyHover()
}

// MouseMoved records the pointer so MouseOut can tell where it went.
func (row *messageRow) MouseMoved(event *desktop.MouseEvent) {
	row.recordPointer(event.Position)
}

// MouseOut hides the actions after a grace period, unless the pointer only
// moved onto one of the row's own hoverable children.
func (row *messageRow) MouseOut() {
	row.rowHovered = false
	row.childHovered = pointerLikelyInside(row.previousPointer, row.lastPointer, row.pointerSamples, row.Size())
	row.applyHoverLater()
}

// recordPointer keeps the last two pointer positions.
func (row *messageRow) recordPointer(position fyne.Position) {
	row.previousPointer = row.lastPointer
	row.lastPointer = position
	row.pointerSamples++
}

// pointerLikelyInside predicts the pointer's next position from its last
// movement and reports whether that is still well inside a row of size.
// A MouseOut with the pointer predicted inside means a child took hover.
func pointerLikelyInside(previous, last fyne.Position, samples int, size fyne.Size) bool {
	if samples == 0 {
		return false
	}

	predicted := last
	if samples >= 2 {
		predicted = fyne.NewPos(2*last.X-previous.X, 2*last.Y-previous.Y)
	}

	return predicted.X > rowEdgeMargin && predicted.Y > rowEdgeMargin &&
		predicted.X < size.Width-rowEdgeMargin && predicted.Y < size.Height-rowEdgeMargin
}

// TappedSecondary opens the message's context menu.
func (row *messageRow) TappedSecondary(event *fyne.PointEvent) {
	row.onMenu(event.AbsolutePosition)
}

// FocusGained is required by fyne.Focusable; selection drives the visuals.
func (row *messageRow) FocusGained() {}

// FocusLost tells the selection that focus moved elsewhere.
func (row *messageRow) FocusLost() {
	if row.onFocusLost != nil {
		row.onFocusLost(row)
	}
}

// TypedRune forwards selection-mode letter commands.
func (row *messageRow) TypedRune(character rune) {
	if row.onRune != nil {
		row.onRune(character)
	}
}

// TypedKey forwards selection-mode navigation keys.
func (row *messageRow) TypedKey(event *fyne.KeyEvent) {
	if row.onKey != nil {
		row.onKey(event)
	}
}

// Disabled keeps unselected rows out of Tab focus traversal; only the
// keyboard-selected row may take focus.
func (row *messageRow) Disabled() bool {
	return !row.selected
}

// Enable is required by fyne.Disableable; selection controls the state.
func (row *messageRow) Enable() {}

// Disable is required by fyne.Disableable; selection controls the state.
func (row *messageRow) Disable() {}

// setSelected marks the row as the keyboard selection. UI thread only.
func (row *messageRow) setSelected(selected bool) {
	row.selected = selected
	row.applyHover()
}

// clearHover drops every hover flag, e.g. when another row takes hover.
func (row *messageRow) clearHover() {
	row.rowHovered = false
	row.actionsHovered = false
	row.childHovered = false
	row.applyHover()
}

// setActionsHovered tracks the pointer over the action buttons.
func (row *messageRow) setActionsHovered(hovered bool) {
	row.actionsHovered = hovered
	if hovered {
		row.tracker.activateHover(row)
		row.applyHover()

		return
	}

	// Leaving a button goes either back into the row, which sends the row
	// a MouseIn, or out of it; a child-hover guess no longer applies.
	row.childHovered = false
	row.applyHoverLater()
}

// applyHoverLater re-evaluates hover after the grace period.
func (row *messageRow) applyHoverLater() {
	time.AfterFunc(rowHoverGrace, func() {
		fyne.Do(row.applyHover)
	})
}

// applyHover shows or hides the highlight and actions. UI thread only.
func (row *messageRow) applyHover() {
	if row.selected {
		row.background.FillColor = theme.Color(theme.ColorNameSelection)
	} else {
		row.background.FillColor = theme.Color(theme.ColorNameHover)
	}

	if row.selected || row.rowHovered || row.actionsHovered || row.childHovered {
		row.background.Show()
		row.actions.Show()
	} else {
		row.background.Hide()
		row.actions.Hide()
	}

	row.background.Refresh()
}

// CreateRenderer stacks highlight, content and the top-right actions.
func (row *messageRow) CreateRenderer() fyne.WidgetRenderer {
	return &messageRowRenderer{row: row}
}

// messageRowRenderer lays the highlight under the content and pins the
// action strip to the top-right corner.
type messageRowRenderer struct {
	row *messageRow
}

// Layout sizes the highlight and content to the row and places the actions.
func (renderer *messageRowRenderer) Layout(size fyne.Size) {
	row := renderer.row
	row.background.Resize(size)
	row.content.Resize(size)

	actionsSize := row.actions.MinSize()
	row.actions.Resize(actionsSize)
	row.actions.Move(fyne.NewPos(size.Width-actionsSize.Width, 0))
}

// MinSize is the content's; the actions float over it.
func (renderer *messageRowRenderer) MinSize() fyne.Size {
	return renderer.row.content.MinSize()
}

// Objects lists highlight, content and actions bottom to top.
func (renderer *messageRowRenderer) Objects() []fyne.CanvasObject {
	return []fyne.CanvasObject{renderer.row.background, renderer.row.content, renderer.row.actions}
}

// Refresh re-reads theme colors and redraws the content.
func (renderer *messageRowRenderer) Refresh() {
	renderer.row.applyHover()
	renderer.row.content.Refresh()
}

// Destroy is required by fyne.WidgetRenderer.
func (renderer *messageRowRenderer) Destroy() {}

// actionButton is a flat button that reports hover to its row.
type actionButton struct {
	widget.Button

	onHover func(hovered bool)
}

// newActionButton builds a flat icon+label button.
func newActionButton(label string, icon fyne.Resource, onTapped func(), onHover func(bool)) *actionButton {
	button := &actionButton{onHover: onHover}
	button.Text = label
	button.Icon = icon
	button.OnTapped = onTapped
	button.Importance = widget.LowImportance
	button.ExtendBaseWidget(button)

	return button
}

// MouseIn keeps the row's actions visible.
func (button *actionButton) MouseIn(event *desktop.MouseEvent) {
	button.Button.MouseIn(event)
	button.onHover(true)
}

// MouseOut lets the row hide its actions.
func (button *actionButton) MouseOut() {
	button.Button.MouseOut()
	button.onHover(false)
}

// newActionStrip lays buttons side by side on a framed background so they
// stay readable over message text.
func newActionStrip(buttons ...fyne.CanvasObject) fyne.CanvasObject {
	background := canvas.NewRectangle(theme.Color(theme.ColorNameHeaderBackground))
	background.StrokeColor = theme.Color(theme.ColorNameInputBorder)
	background.StrokeWidth = 1

	return container.NewStack(background, container.NewHBox(buttons...))
}

// showMessageMenu opens the right-click menu for a message.
func (ui *chatUI) showMessageMenu(message discord.Message, position fyne.Position) {
	items := []*fyne.MenuItem{
		fyne.NewMenuItem("Reply", func() { ui.startReply(message) }),
		fyne.NewMenuItem("Copy text", func() { ui.copyMessageText(message) }),
		fyne.NewMenuItem("Add reaction", func() { ui.showReactionPicker(message) }),
		fyne.NewMenuItem("Copy link", func() {
			fyne.CurrentApp().Clipboard().SetContent(messageLink(message))
			ui.setStatus("link copied")
		}),
	}

	if ui.isOwnMessage(message) {
		items = append(items,
			fyne.NewMenuItemSeparator(),
			fyne.NewMenuItem("Edit", func() { ui.showEditMessage(message) }),
			fyne.NewMenuItem("Delete", func() { ui.confirmDeleteMessage(message) }),
		)
	}

	widget.ShowPopUpMenuAtPosition(fyne.NewMenu("", items...), ui.window.Canvas(), position)
}

// copyMessageText puts a message's plain text on the clipboard.
func (ui *chatUI) copyMessageText(message discord.Message) {
	fyne.CurrentApp().Clipboard().SetContent(messagePlainText(message))
	ui.setStatus("message copied")
}

// startReply makes the next sent message a reply to message. UI thread.
func (ui *chatUI) startReply(message discord.Message) {
	ui.replyTo = &message
	ui.setPrompt("")
	ui.setStatus(fmt.Sprintf("replying to %s: %s (Esc cancels)", message.Author.Username, truncateRunes(firstLine(message.Content), 60)))
	ui.window.Canvas().Focus(ui.composerEntry)
}

// cancelReply drops a pending reply; it reports whether one was pending.
func (ui *chatUI) cancelReply() bool {
	if ui.replyTo == nil {
		return false
	}

	ui.replyTo = nil
	ui.setPrompt("")
	ui.setStatus("")

	return true
}

// messageLink is the discord.com URL that opens a message.
func messageLink(message discord.Message) string {
	guild := "@me"
	if message.GuildID.IsValid() {
		guild = message.GuildID.String()
	}

	return fmt.Sprintf("https://discord.com/channels/%s/%s/%s", guild, message.ChannelID, message.ID)
}

// messagePlainText is a message's content plus its attachment URLs.
func messagePlainText(message discord.Message) string {
	parts := []string{}
	if message.Content != "" {
		parts = append(parts, message.Content)
	}

	for _, attachment := range message.Attachments {
		parts = append(parts, attachment.URL)
	}

	return strings.Join(parts, "\n")
}

// firstLine returns text up to its first newline.
func firstLine(text string) string {
	line, _, _ := strings.Cut(text, "\n")

	return line
}

// truncateRunes shortens text to limit runes, adding an ellipsis.
func truncateRunes(text string, limit int) string {
	runes := []rune(text)
	if len(runes) <= limit {
		return text
	}

	return string(runes[:limit-1]) + "…"
}

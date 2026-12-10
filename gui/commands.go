package main

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/driver/desktop"
	"fyne.io/fyne/v2/widget"

	"github.com/ayn2op/arikawa/v3/api"
	"github.com/ayn2op/arikawa/v3/discord"
	"github.com/ayn2op/arikawa/v3/utils/sendpart"
)

// toggleSidebarsShortcut (Ctrl+B) hides or shows every sidebar.
var toggleSidebarsShortcut = &desktop.CustomShortcut{KeyName: fyne.KeyB, Modifier: fyne.KeyModifierShortcutDefault}

// commandHelp is shown by /help.
const commandHelp = "/name open DM · /#channel jump · /attach [path] or Ctrl+V or drop to add files · /clear drop files · /sidebar (Ctrl+B) · /select (Ctrl+Shift+S) · /notify [on|off] · /last · /pins · /threads · /search text · /switch (Ctrl+K) · /logout · //text sends a literal /"

// commandEntry is the input line. A focused Entry swallows shortcuts it
// does not know, so app shortcuts are offered to onShortcut first.
type commandEntry struct {
	widget.Entry

	onShortcut func(fyne.Shortcut) bool

	// onEscape reports whether it consumed an Escape press.
	onEscape func() bool

	// onEmptyUp reports whether it consumed Up pressed in an empty line.
	onEmptyUp func() bool

	// onCompletionKey offers keys to the autocomplete popup first; it
	// reports whether the popup consumed the key.
	onCompletionKey func(*fyne.KeyEvent) bool

	// onCursorMoved runs after a key that may move the cursor without
	// changing the text, so suggestions follow the cursor.
	onCursorMoved func()

	// composer holds typing and autocomplete state; see ensureComposer.
	composer *composerState
}

// newCommandEntry builds the input line; onShortcut reports whether it
// handled a shortcut.
func newCommandEntry(onShortcut func(fyne.Shortcut) bool) *commandEntry {
	entry := &commandEntry{onShortcut: onShortcut}
	entry.ExtendBaseWidget(entry)

	return entry
}

// TypedKey offers Up/Down/Tab/Enter/Escape to an open autocomplete popup,
// then lets Escape cancel a pending reply, before the Entry sees the key.
func (entry *commandEntry) TypedKey(event *fyne.KeyEvent) {
	if entry.onCompletionKey != nil && entry.onCompletionKey(event) {
		return
	}

	// Up in an empty input line starts keyboard message selection.
	if event.Name == fyne.KeyUp && entry.Text == "" && entry.onEmptyUp != nil && entry.onEmptyUp() {
		return
	}

	if event.Name == fyne.KeyEscape && entry.onEscape != nil && entry.onEscape() {
		return
	}

	entry.Entry.TypedKey(event)

	switch event.Name {
	case fyne.KeyLeft, fyne.KeyRight, fyne.KeyHome, fyne.KeyEnd:
		if entry.onCursorMoved != nil {
			entry.onCursorMoved()
		}
	}
}

// TypedShortcut handles app shortcuts before the Entry's own.
func (entry *commandEntry) TypedShortcut(shortcut fyne.Shortcut) {
	if entry.onShortcut != nil && entry.onShortcut(shortcut) {
		return
	}

	entry.Entry.TypedShortcut(shortcut)
}

// handleShortcut runs app shortcuts typed while the input line has focus.
func (ui *chatUI) handleShortcut(shortcut fyne.Shortcut) bool {
	if ui.handleNavShortcut(shortcut) || ui.handleMessageSelectionShortcut(shortcut) {
		return true
	}

	if shortcut.ShortcutName() == toggleSidebarsShortcut.ShortcutName() {
		ui.toggleSidebars()

		return true
	}

	if shortcut.ShortcutName() == toggleSelectModeShortcut.ShortcutName() {
		ui.toggleSelectMode()

		return true
	}

	// Ctrl+V attaches clipboard images and copied files; plain text falls
	// through to the Entry's own paste.
	if _, isPaste := shortcut.(*fyne.ShortcutPaste); isPaste {
		return ui.pasteFiles()
	}

	return false
}

// toggleSidebars hides every sidebar, or shows them all again.
func (ui *chatUI) toggleSidebars() {
	hide := slices.ContainsFunc(ui.sidebars, fyne.CanvasObject.Visible)

	for _, sidebar := range ui.sidebars {
		if hide {
			sidebar.Hide()
		} else {
			sidebar.Show()
		}
	}

	appSettings.SetSidebarsHidden(hide)
	ui.window.Content().Refresh()
}

// setPrompt shows the open channel in front of the input line, plus a
// count of files waiting to be sent. Must run on the UI thread.
func (ui *chatUI) setPrompt(channel string) {
	// newChatUI calls this right after building the input line, which makes
	// it the place to wire the composer without touching chat.go.
	ui.ensureComposer()

	if channel != "" {
		ui.promptChannel = channel
	}

	text := "[" + ui.promptChannel + "]"
	if ui.promptChannel == "" {
		text = "[no channel]"
	}

	if ui.replyTo != nil {
		text += " ↳ " + ui.replyTo.Author.Username
	}

	if count := len(ui.pendingFiles); count > 0 {
		text += fmt.Sprintf(" +%d file", count)
		if count > 1 {
			text += "s"
		}
	}

	segment, ok := ui.promptText.Segments[0].(*widget.TextSegment)
	if !ok {
		return
	}

	segment.Text = text
	ui.promptText.Refresh()
}

// runCommand executes a "/..." line. Must run on the UI thread.
func (ui *chatUI) runCommand(line string) {
	command, argument, _ := strings.Cut(strings.TrimPrefix(line, "/"), " ")
	argument = strings.TrimSpace(argument)

	switch strings.ToLower(command) {
	case "":
		ui.setStatus(commandHelp)
	case "help", "?":
		ui.setStatus(commandHelp)
	case "sidebar", "sb":
		ui.toggleSidebars()
	case "select":
		ui.toggleSelectMode()
	case "notify":
		ui.setNotifications(argument)
	case "last":
		ui.jumpToLastNotified()
	case "logout":
		ui.logout()
	case "pins":
		ui.showPins()
	case "threads":
		ui.showThreads()
	case "search":
		if argument == "" {
			ui.setStatus("usage: /search <text>")
		} else {
			ui.showSearch(argument)
		}
	case "switch", "k":
		ui.showQuickSwitcher()
	case "attach", "a":
		if argument == "" {
			ui.pickAttachment()
		} else {
			ui.addAttachment(argument)
		}
	case "clear":
		ui.pendingFiles = nil
		ui.setPrompt("")
		ui.setStatus("attachments cleared")
	default:
		if strings.HasPrefix(command, "#") {
			ui.jumpToChannelNamed(strings.TrimPrefix(command, "#"))

			return
		}

		ui.openDMNamed(strings.TrimPrefix(command, "@"))
	}
}

// jumpToChannel opens a channel and moves the rail and channel list to
// it. Must run on the UI thread.
func (ui *chatUI) jumpToChannel(entry sidebarEntry) {
	railIndex := slices.IndexFunc(ui.railEntries, func(rail railEntry) bool {
		return rail.GuildID == entry.guildID
	})
	if railIndex >= 0 {
		ui.selectedRail = ui.railEntries[railIndex]
		ui.rail.SetSelectedIndex(railIndex)
	}

	ui.openChannel(entry)
	ui.showRailChannels()
	ui.setStatus("")
}

// jumpToChannelNamed opens the channel with that name, preferring the
// current server over the others.
func (ui *chatUI) jumpToChannelNamed(name string) {
	groups := [][]sidebarEntry{ui.sidebarChannels[ui.selectedRail.GuildID]}
	for guildID, entries := range ui.sidebarChannels {
		if guildID != ui.selectedRail.GuildID {
			groups = append(groups, entries)
		}
	}

	for _, entries := range groups {
		if entry, found := findSidebarEntry(entries, "# "+name); found {
			ui.jumpToChannel(entry)

			return
		}
	}

	ui.setStatus("no channel #" + name)
}

// openDMNamed opens the DM with a user. An existing DM matches by name or
// name prefix; otherwise a cached server member with exactly that name
// gets a new DM.
func (ui *chatUI) openDMNamed(name string) {
	if name == "" {
		ui.setStatus(commandHelp)

		return
	}

	if entry, found := findSidebarEntry(ui.sidebarChannels[0], "@"+name); found {
		ui.jumpToChannel(entry)

		return
	}

	ui.setStatus("opening DM with " + name + "…")

	go func() {
		userID, found := ui.findMemberNamed(name)
		if !found {
			ui.setStatus("no user or command \"" + name + "\" (/help)")

			return
		}

		channel, err := ui.session.Client.CreatePrivateChannel(userID)
		if err != nil {
			ui.setStatus(fmt.Sprintf("could not open DM with %s: %v", name, err))

			return
		}

		entry := sidebarEntry{isDM: true, channelID: channel.ID, name: dmChannelName(*channel)}
		fyne.Do(func() {
			// The new DM is not in the sidebar map until the next sync.
			ui.sidebarChannels[0] = append(ui.sidebarChannels[0], entry)
			ui.jumpToChannel(entry)
		})

		ui.requestSidebarSync()
	}()
}

// findMemberNamed searches cached server members for an exact username
// or display name match. Runs off the UI thread.
func (ui *chatUI) findMemberNamed(name string) (discord.UserID, bool) {
	guilds, err := ui.state.Guilds()
	if err != nil {
		return 0, false
	}

	for _, guild := range guilds {
		members, err := ui.state.Members(guild.ID)
		if err != nil {
			continue
		}

		for _, member := range members {
			if strings.EqualFold(member.User.Username, name) ||
				strings.EqualFold(member.User.DisplayName, name) ||
				strings.EqualFold(member.Nick, name) {
				return member.User.ID, true
			}
		}
	}

	return 0, false
}

// findSidebarEntry matches a channel row by exact name, then by prefix,
// ignoring case. Category rows never match.
func findSidebarEntry(entries []sidebarEntry, name string) (sidebarEntry, bool) {
	name = strings.ToLower(name)

	for _, exact := range []bool{true, false} {
		for _, entry := range entries {
			if entry.category {
				continue
			}

			entryName := strings.ToLower(entry.name)
			if exact && entryName == name || !exact && strings.HasPrefix(entryName, name) {
				return entry, true
			}
		}
	}

	return sidebarEntry{}, false
}

// pickAttachment opens a file dialog and attaches the chosen file.
func (ui *chatUI) pickAttachment() {
	picker := dialog.NewFileOpen(func(reader fyne.URIReadCloser, err error) {
		if err != nil || reader == nil {
			return
		}

		path := reader.URI().Path()
		_ = reader.Close()

		ui.addAttachment(path)
	}, ui.window)

	windowSize := ui.window.Canvas().Size()
	picker.Resize(fyne.NewSize(windowSize.Width*previewWindowFraction, windowSize.Height*previewWindowFraction))
	picker.Show()
}

// onFilesDropped attaches files dragged onto the window.
func (ui *chatUI) onFilesDropped(_ fyne.Position, uris []fyne.URI) {
	for _, uri := range uris {
		if uri.Scheme() == "file" {
			ui.addAttachment(uri.Path())
		}
	}
}

// addAttachment queues a local file for the next message. Must run on the
// UI thread.
func (ui *chatUI) addAttachment(path string) {
	if strings.HasPrefix(path, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			path = filepath.Join(home, path[2:])
		}
	}

	info, err := os.Stat(path)
	if err != nil {
		ui.setStatus(fmt.Sprintf("cannot attach %s: %v", path, err))

		return
	}

	if info.IsDir() {
		ui.setStatus("cannot attach a folder: " + path)

		return
	}

	ui.pendingFiles = append(ui.pendingFiles, path)
	ui.setPrompt("")
	ui.setStatus("attached " + filepath.Base(path) + ": Enter sends, /clear drops")
}

// sendComplex sends content with any queued files, as a reply when
// reference is set. Runs off the UI thread; the caller already cleared the
// queue.
func (ui *chatUI) sendComplex(channelID discord.ChannelID, content string, paths []string, reference *discord.MessageReference) error {
	files := make([]sendpart.File, 0, len(paths))

	for _, path := range paths {
		file, err := os.Open(path)
		if err != nil {
			return err
		}
		defer file.Close()

		files = append(files, sendpart.File{Name: filepath.Base(path), Reader: file})
	}

	_, err := ui.session.Client.SendMessageComplex(channelID, api.SendMessageData{Content: content, Files: files, Reference: reference})
	if err == nil {
		removePastedFiles(paths)
	}

	return err
}

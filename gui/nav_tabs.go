package main

import (
	"strconv"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/layout"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"github.com/ayn2op/arikawa/v3/discord"
)

// maxBufferTabs is how many recently opened channels keep a tab; it
// matches the Alt+1…Alt+9 shortcuts.
const maxBufferTabs = 9

// navTab is one open buffer.
type navTab struct {
	entry sidebarEntry

	// lastUsed orders tabs by recency for eviction, while the visible
	// order stays the order in which they were first opened.
	lastUsed uint64
}

// navTabList is the ordered set of buffer tabs. It is pure data so the
// ordering rules can be unit tested.
type navTabList struct {
	tabs    []navTab
	current discord.ChannelID
	clock   uint64
}

// note records that a channel was opened: an existing tab becomes current
// in place, a new one is appended, and past the limit the least recently
// used other tab is dropped.
func (list *navTabList) note(entry sidebarEntry) {
	list.clock++
	list.current = entry.channelID

	for index := range list.tabs {
		if list.tabs[index].entry.channelID == entry.channelID {
			// Refresh the entry too: channel names can change.
			list.tabs[index].entry = entry
			list.tabs[index].lastUsed = list.clock

			return
		}
	}

	list.tabs = append(list.tabs, navTab{entry: entry, lastUsed: list.clock})
	if len(list.tabs) <= maxBufferTabs {
		return
	}

	oldest := -1
	for index, tab := range list.tabs {
		if tab.entry.channelID == list.current {
			continue
		}

		if oldest < 0 || tab.lastUsed < list.tabs[oldest].lastUsed {
			oldest = index
		}
	}

	list.tabs = append(list.tabs[:oldest], list.tabs[oldest+1:]...)
}

// close removes the tab at a 0-based index.
func (list *navTabList) close(index int) {
	if index < 0 || index >= len(list.tabs) {
		return
	}

	list.tabs = append(list.tabs[:index], list.tabs[index+1:]...)
}

// at returns the tab with a 1-based number.
func (list *navTabList) at(number int) (sidebarEntry, bool) {
	if number < 1 || number > len(list.tabs) {
		return sidebarEntry{}, false
	}

	return list.tabs[number-1].entry, true
}

// numberOf returns the 1-based tab number of a channel, or 0.
func (list *navTabList) numberOf(channelID discord.ChannelID) int {
	for index, tab := range list.tabs {
		if tab.entry.channelID == channelID {
			return index + 1
		}
	}

	return 0
}

// newNavTabsBar builds the top bar of numbered buffer tabs with the
// shortcut hint on the right.
func (ui *chatUI) newNavTabsBar() fyne.CanvasObject {
	nav := ui.navigation()
	nav.tabsBox = container.NewHBox()

	hint := columnText("Alt+1…9 switch · Ctrl+K jump", theme.ColorNamePlaceHolder, fyne.TextAlignTrailing)
	hint.Truncation = fyne.TextTruncateOff

	background := canvas.NewRectangle(theme.Color(theme.ColorNameHeaderBackground))
	separator := canvas.NewRectangle(theme.Color(theme.ColorNameSeparator))
	separator.SetMinSize(fyne.NewSize(1, 1))

	row := container.NewHBox(nav.tabsBox, layout.NewSpacer(), hint)
	ui.refreshNavTabs()

	return container.NewStack(background, container.NewBorder(nil, separator, nil, nil, row))
}

// noteChannelOpened records a channel switch for the tabs and status bar.
// Call it from openChannel. Must run on the UI thread.
func (ui *chatUI) noteChannelOpened(entry sidebarEntry) {
	if entry.category || !entry.channelID.IsValid() {
		return
	}

	ui.navigation().tabs.note(entry)
	ui.refreshNavTabs()
	ui.refreshNavStatus()
}

// switchToTab opens the buffer with a 1-based tab number. Must run on the
// UI thread.
func (ui *chatUI) switchToTab(number int) {
	entry, ok := ui.navigation().tabs.at(number)
	if !ok || entry.channelID == ui.selectedChannelID {
		return
	}

	ui.jumpToChannel(entry)
}

// closeTab drops a tab; closing the current buffer leaves it open but
// untabbed until it is opened again. Must run on the UI thread.
func (ui *chatUI) closeTab(number int) {
	ui.navigation().tabs.close(number - 1)
	ui.refreshNavTabs()
	ui.refreshNavStatus()
}

// refreshNavActivity redraws everything that shows unread activity. Call
// it after read states change. Must run on the UI thread.
func (ui *chatUI) refreshNavActivity() {
	ui.refreshNavTabs()
	ui.refreshNavStatus()
}

// refreshNavTabs rebuilds the tab buttons. Must run on the UI thread.
func (ui *chatUI) refreshNavTabs() {
	nav := ui.navigation()
	if nav.tabsBox == nil {
		return
	}

	objects := make([]fyne.CanvasObject, 0, len(nav.tabs.tabs))
	for index, tab := range nav.tabs.tabs {
		number := index + 1
		current := tab.entry.channelID == nav.tabs.current
		activity := nav.activityFor(tab.entry)

		objects = append(objects, ui.newNavTabButton(number, tab.entry, current, activity))
	}

	nav.tabsBox.Objects = objects
	nav.tabsBox.Refresh()
}

// newNavTabButton draws one tab: a flat button for hover and taps under a
// styled label, with an amber underline on the current buffer. A
// secondary (right) click closes the tab.
func (ui *chatUI) newNavTabButton(number int, entry sidebarEntry, current bool, activity navActivity) fyne.CanvasObject {
	button := &navTabButton{onSecondary: func() { ui.closeTab(number) }}
	button.OnTapped = func() { ui.switchToTab(number) }
	button.Importance = widget.LowImportance
	button.ExtendBaseWidget(button)

	label := widget.NewRichText(navTabSegments(number, entry, current, activity)...)
	label.Truncation = fyne.TextTruncateOff

	underline := canvas.NewRectangle(theme.Color(theme.ColorNamePrimary))
	underline.SetMinSize(fyne.NewSize(1, 2))
	if !current {
		underline.Hide()
	}

	// The label is not tappable, so taps and hovers reach the button
	// stacked beneath it.
	return container.NewStack(button, container.NewBorder(nil, underline, nil, nil, label))
}

// navTabSegments styles a tab label like the mockup: dim number, the
// name in white when current, amber when unread, then a mention count.
func navTabSegments(number int, entry sidebarEntry, current bool, activity navActivity) []widget.RichTextSegment {
	nameColor := theme.ColorNameForeground
	nameBold := current
	if !current && activity.hasActivity() {
		nameColor = theme.ColorNamePrimary
		nameBold = true
	}

	segments := []widget.RichTextSegment{
		navInlineSegment(strconv.Itoa(number)+" ", theme.ColorNamePlaceHolder, false),
		navInlineSegment(navChannelLabel(entry), nameColor, nameBold),
	}

	if activity.mentions > 0 {
		segments = append(segments, navInlineSegment(" ("+strconv.Itoa(activity.mentions)+")", theme.ColorNameError, false))
	}

	return segments
}

// navInlineSegment is a text run that flows on the same line as its
// neighbours.
func navInlineSegment(text string, colorName fyne.ThemeColorName, bold bool) *widget.TextSegment {
	style := widget.RichTextStyleInline
	style.ColorName = colorName
	style.TextStyle = fyne.TextStyle{Bold: bold}

	return &widget.TextSegment{Text: text, Style: style}
}

// navTabButton is a flat button that also reports secondary taps, used
// to close a tab with a right click.
type navTabButton struct {
	widget.Button

	onSecondary func()
}

// TappedSecondary closes the tab.
func (button *navTabButton) TappedSecondary(*fyne.PointEvent) {
	if button.onSecondary != nil {
		button.onSecondary()
	}
}

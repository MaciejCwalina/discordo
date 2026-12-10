package main

import (
	"slices"
	"strings"
	"unicode"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/driver/desktop"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"github.com/ayn2op/arikawa/v3/discord"
)

// Geometry of the server rail. Colours come from the buffer theme so the
// rail matches the rest of the window; the selected icon is amber.
const (
	railWidth          = 64
	railIconSize       = 44
	railIconSpacing    = 10
	railPaddingTop     = 12
	railSelectedRadius = 14
	railIconTextSize   = 14
	maxRailInitials    = 2
)

// Unread markers: a dot left of the icon for unread messages, a red count
// badge on its lower right corner for mentions, as in Discord's rail.
const (
	railUnreadDotSize    = 6
	railUnreadDotGap     = 3
	railBadgeHeight      = 14
	railBadgeMinWidth    = 14
	railBadgeOverhang    = 4
	railBadgeTextSize    = 10
	railBadgeTextPadding = 6
)

// railBadge is the unread state drawn on a rail icon.
type railBadge struct {
	unread   bool
	mentions int
}

// railEntry identifies one icon in the server rail: either the Direct
// Messages pseudo-entry or a guild.
type railEntry struct {
	IsDM    bool
	Name    string
	GuildID discord.GuildID
}

// railInitials returns the centered label for an icon: "DM" for the direct
// messages entry, otherwise the first letters of up to two words of the name.
func railInitials(entry railEntry) string {
	if entry.IsDM {
		return "DM"
	}

	var initials []rune
	for _, word := range strings.Fields(entry.Name) {
		if len(initials) == maxRailInitials {
			break
		}

		letters := []rune(word)
		if len(letters) > 0 {
			initials = append(initials, unicode.ToUpper(letters[0]))
		}
	}

	if len(initials) == 0 {
		return "?"
	}

	return string(initials)
}

// serverRail is the narrow vertical column of server icons on the left edge
// of the window. Clicking an icon reports its index through the callback set
// with SetOnSelected.
type serverRail struct {
	*widget.BaseWidget

	entries       []railEntry
	selectedIndex int
	onSelect      func(index int)

	// badgeSource supplies each icon's unread markers when icons are
	// rebuilt; nil draws none.
	badgeSource func(entry railEntry) railBadge
}

var _ fyne.Widget = (*serverRail)(nil)

// newServerRail creates an empty rail with no entry selected.
func newServerRail() *serverRail {
	rail := &serverRail{
		BaseWidget:    &widget.BaseWidget{},
		selectedIndex: -1,
	}
	rail.ExtendBaseWidget(rail)

	return rail
}

// SetEntries replaces the rail contents. The previously selected index is
// dropped when it no longer exists in the new entries.
func (rail *serverRail) SetEntries(entries []railEntry) {
	rail.entries = slices.Clone(entries)
	if rail.selectedIndex >= len(rail.entries) {
		rail.selectedIndex = -1
	}

	rail.Refresh()
}

// SetSelectedIndex highlights the entry at index, or clears the highlight
// when index is out of range.
func (rail *serverRail) SetSelectedIndex(index int) {
	if index < -1 || index >= len(rail.entries) {
		index = -1
	}

	if rail.selectedIndex == index {
		return
	}

	rail.selectedIndex = index
	rail.Refresh()
}

// SetOnSelected registers the callback invoked with the clicked icon's index.
func (rail *serverRail) SetOnSelected(onSelect func(index int)) {
	rail.onSelect = onSelect
}

// SetBadgeSource registers the function that reports an entry's unread
// markers. They are re-read on every Refresh.
func (rail *serverRail) SetBadgeSource(badgeSource func(entry railEntry) railBadge) {
	rail.badgeSource = badgeSource
}

// handleIconTap updates the selection highlight and notifies the listener.
func (rail *serverRail) handleIconTap(index int) {
	if index < 0 || index >= len(rail.entries) {
		return
	}

	rail.selectedIndex = index
	rail.Refresh()
	if rail.onSelect != nil {
		rail.onSelect(index)
	}
}

// CreateRenderer builds the rail renderer, which owns the background and one
// icon widget per entry.
func (rail *serverRail) CreateRenderer() fyne.WidgetRenderer {
	return newServerRailRenderer(rail)
}

// serverRailRenderer draws the rail background and a vertically scrolling
// column of icon widgets. The column scrolls so dozens of servers do not
// force a window taller than the screen.
type serverRailRenderer struct {
	rail       *serverRail
	background *canvas.Rectangle
	column     *fyne.Container
	scroll     *container.Scroll
}

var _ fyne.WidgetRenderer = (*serverRailRenderer)(nil)

func newServerRailRenderer(rail *serverRail) *serverRailRenderer {
	column := container.New(railColumnLayout{})
	renderer := &serverRailRenderer{
		rail:       rail,
		background: &canvas.Rectangle{FillColor: theme.Color(theme.ColorNameHeaderBackground)},
		column:     column,
		scroll:     container.NewVScroll(column),
	}
	renderer.rebuildIcons()

	return renderer
}

// rebuildIcons recreates the icon widgets from the current entries.
func (renderer *serverRailRenderer) rebuildIcons() {
	icons := make([]fyne.CanvasObject, len(renderer.rail.entries))
	for index, entry := range renderer.rail.entries {
		icon := newServerRailIcon(entry, index, index == renderer.rail.selectedIndex, renderer.rail.handleIconTap)
		if renderer.rail.badgeSource != nil {
			icon.badge = renderer.rail.badgeSource(entry)
		}

		icons[index] = icon
	}

	renderer.column.Objects = icons
	renderer.column.Refresh()
}

// Layout stretches the background and the scroller over the rail.
func (renderer *serverRailRenderer) Layout(size fyne.Size) {
	renderer.background.Resize(size)
	renderer.scroll.Resize(size)
}

// MinSize returns the fixed rail width and room for one icon; the rest of
// the icons scroll.
func (renderer *serverRailRenderer) MinSize() fyne.Size {
	return fyne.NewSize(railWidth, railIconSize+railPaddingTop*2)
}

// Objects returns the background followed by the scrolling icon column.
func (renderer *serverRailRenderer) Objects() []fyne.CanvasObject {
	return []fyne.CanvasObject{renderer.background, renderer.scroll}
}

// Refresh rebuilds the icons so selection, entry and badge changes are
// applied, and picks up theme colour changes.
func (renderer *serverRailRenderer) Refresh() {
	renderer.background.FillColor = theme.Color(theme.ColorNameHeaderBackground)
	renderer.background.Refresh()
	renderer.rebuildIcons()
}

// Destroy releases nothing; the rail keeps no external resources.
func (renderer *serverRailRenderer) Destroy() {
}

// railColumnLayout stacks rail icons top to bottom, centered in the rail.
type railColumnLayout struct{}

var _ fyne.Layout = railColumnLayout{}

// Layout centers each icon horizontally at its slot in the column.
func (railColumnLayout) Layout(icons []fyne.CanvasObject, size fyne.Size) {
	iconX := max((size.Width-railIconSize)/2, 0)

	for index, icon := range icons {
		iconY := float32(railPaddingTop) + float32(index)*(railIconSize+railIconSpacing)
		icon.Resize(fyne.NewSize(railIconSize, railIconSize))
		icon.Move(fyne.NewPos(iconX, iconY))
	}
}

// MinSize is the rail width and the height of all icons with padding.
func (railColumnLayout) MinSize(icons []fyne.CanvasObject) fyne.Size {
	height := float32(railPaddingTop * 2)
	if count := len(icons); count > 0 {
		height += float32(count*railIconSize + (count-1)*railIconSpacing)
	}

	return fyne.NewSize(railWidth, height)
}

// serverRailIcon is one clickable circle (or rounded square when selected)
// showing the entry's initials.
type serverRailIcon struct {
	*widget.BaseWidget

	entry    railEntry
	selected bool
	hovered  bool
	onTap    func(index int)
	index    int
	badge    railBadge
}

var (
	_ fyne.Widget       = (*serverRailIcon)(nil)
	_ fyne.Tappable     = (*serverRailIcon)(nil)
	_ desktop.Hoverable = (*serverRailIcon)(nil)
)

func newServerRailIcon(entry railEntry, index int, selected bool, onTap func(index int)) *serverRailIcon {
	icon := &serverRailIcon{
		BaseWidget: &widget.BaseWidget{},
		entry:      entry,
		index:      index,
		selected:   selected,
		onTap:      onTap,
	}
	icon.ExtendBaseWidget(icon)

	return icon
}

// Tapped reports this icon's index to the rail handler.
func (icon *serverRailIcon) Tapped(*fyne.PointEvent) {
	if icon.onTap != nil {
		icon.onTap(icon.index)
	}
}

// MouseIn marks the icon hovered so it lightens.
func (icon *serverRailIcon) MouseIn(*desktop.MouseEvent) {
	icon.setHovered(true)
}

// MouseMoved keeps hover state unchanged while the pointer stays inside.
func (icon *serverRailIcon) MouseMoved(*desktop.MouseEvent) {
}

// MouseOut clears the hover highlight.
func (icon *serverRailIcon) MouseOut() {
	icon.setHovered(false)
}

// setHovered refreshes the icon only when its hover state actually changed.
func (icon *serverRailIcon) setHovered(hovered bool) {
	if icon.hovered == hovered {
		return
	}

	icon.hovered = hovered
	icon.Refresh()
}

// CreateRenderer builds the icon renderer with the icon's background shape
// and centered initials label.
func (icon *serverRailIcon) CreateRenderer() fyne.WidgetRenderer {
	return newServerRailIconRenderer(icon)
}

// serverRailIconRenderer draws one icon: an amber rounded square when
// selected, a button-coloured circle otherwise, with the initials centered
// on top, plus the unread dot and mention badge.
type serverRailIconRenderer struct {
	icon       *serverRailIcon
	background fyne.CanvasObject
	label      *canvas.Text
	unreadDot  *canvas.Circle
	badge      *canvas.Rectangle
	badgeText  *canvas.Text
	size       fyne.Size
}

var _ fyne.WidgetRenderer = (*serverRailIconRenderer)(nil)

func newServerRailIconRenderer(icon *serverRailIcon) *serverRailIconRenderer {
	var background fyne.CanvasObject
	if icon.selected {
		background = &canvas.Rectangle{CornerRadius: railSelectedRadius}
	} else {
		background = &canvas.Circle{}
	}

	renderer := &serverRailIconRenderer{
		icon:       icon,
		background: background,
		label: &canvas.Text{
			Text:      railInitials(icon.entry),
			Alignment: fyne.TextAlignCenter,
			TextSize:  railIconTextSize,
			TextStyle: fyne.TextStyle{Bold: true},
		},
		unreadDot: &canvas.Circle{},
		badge:     &canvas.Rectangle{CornerRadius: railBadgeHeight / 2},
		badgeText: &canvas.Text{
			Alignment: fyne.TextAlignCenter,
			TextSize:  railBadgeTextSize,
			TextStyle: fyne.TextStyle{Bold: true},
		},
	}
	renderer.applyColors()

	return renderer
}

// applyColors fills the icon from the theme for its selection and hover
// state, and shows the markers its badge calls for. The selected shape
// keeps the amber fill while hovered.
func (renderer *serverRailIconRenderer) applyColors() {
	labelColor := theme.Color(theme.ColorNameForeground)

	switch shape := renderer.background.(type) {
	case *canvas.Rectangle:
		shape.FillColor = theme.Color(theme.ColorNamePrimary)
		labelColor = theme.Color(theme.ColorNameForegroundOnPrimary)
	case *canvas.Circle:
		if renderer.icon.hovered {
			shape.FillColor = theme.Color(theme.ColorNameHover)
		} else {
			shape.FillColor = theme.Color(theme.ColorNameButton)
		}
	}

	renderer.label.Color = labelColor
	renderer.unreadDot.FillColor = theme.Color(theme.ColorNameForeground)
	renderer.badge.FillColor = theme.Color(theme.ColorNameError)
	renderer.badgeText.Color = theme.Color(theme.ColorNameForegroundOnError)

	badge := renderer.icon.badge
	if badge.unread && !renderer.icon.selected {
		renderer.unreadDot.Show()
	} else {
		renderer.unreadDot.Hide()
	}

	if badge.mentions > 0 {
		renderer.badgeText.Text = mentionCountText(badge.mentions)
		renderer.badge.Show()
		renderer.badgeText.Show()
	} else {
		renderer.badge.Hide()
		renderer.badgeText.Hide()
	}
}

// Layout fills the icon bounds, centers the initials label, puts the
// unread dot in the rail margin left of the icon and the mention badge
// over the lower right corner.
func (renderer *serverRailIconRenderer) Layout(size fyne.Size) {
	renderer.size = size
	renderer.background.Resize(size)

	labelSize := renderer.label.MinSize()
	renderer.label.Move(fyne.NewPos(
		(size.Width-labelSize.Width)/2,
		(size.Height-labelSize.Height)/2,
	))

	renderer.unreadDot.Resize(fyne.NewSize(railUnreadDotSize, railUnreadDotSize))
	renderer.unreadDot.Move(fyne.NewPos(-railUnreadDotSize-railUnreadDotGap, (size.Height-railUnreadDotSize)/2))

	textSize := renderer.badgeText.MinSize()
	badgeWidth := max(float32(railBadgeMinWidth), textSize.Width+railBadgeTextPadding)
	badgePosition := fyne.NewPos(size.Width-badgeWidth+railBadgeOverhang, size.Height-railBadgeHeight+railBadgeOverhang)
	renderer.badge.Resize(fyne.NewSize(badgeWidth, railBadgeHeight))
	renderer.badge.Move(badgePosition)
	renderer.badgeText.Resize(fyne.NewSize(badgeWidth, railBadgeHeight))
	renderer.badgeText.Move(fyne.NewPos(badgePosition.X, badgePosition.Y+(railBadgeHeight-textSize.Height)/2))
}

// MinSize returns the fixed icon diameter.
func (renderer *serverRailIconRenderer) MinSize() fyne.Size {
	return fyne.NewSize(railIconSize, railIconSize)
}

// Objects returns the background shape, the label and the markers on top.
func (renderer *serverRailIconRenderer) Objects() []fyne.CanvasObject {
	return []fyne.CanvasObject{renderer.background, renderer.label, renderer.unreadDot, renderer.badge, renderer.badgeText}
}

// Refresh re-applies colors and re-centers the label.
func (renderer *serverRailIconRenderer) Refresh() {
	renderer.applyColors()
	renderer.Layout(renderer.size)
}

// Destroy releases nothing; the icon keeps no external resources.
func (renderer *serverRailIconRenderer) Destroy() {
}

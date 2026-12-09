package main

import (
	"image/color"
	"slices"
	"strings"
	"unicode"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/driver/desktop"
	"fyne.io/fyne/v2/widget"

	"github.com/ayn2op/arikawa/v3/discord"
)

// Geometry and palette values for the Discord-style server rail, taken from
// the .rail block of docs/ui-mockup.html.
const (
	railWidth          = 64
	railIconSize       = 44
	railIconSpacing    = 10
	railPaddingTop     = 12
	railSelectedRadius = 14
	railIconTextSize   = 14
	maxRailInitials    = 2
)

// Colors mirror the mockup CSS variables: --bg-rail, the .server background
// (--bg-selected), a slightly lighter hover variant, blurple for the selected
// icon, and --text-header for the initials.
var (
	railBackgroundColor = color.NRGBA{R: 0x1e, G: 0x1f, B: 0x22, A: 0xff}
	railIconColor       = color.NRGBA{R: 0x40, G: 0x42, B: 0x49, A: 0xff}
	railIconHoverColor  = color.NRGBA{R: 0x4e, G: 0x51, B: 0x5a, A: 0xff}
	railSelectedColor   = color.NRGBA{R: 0x58, G: 0x65, B: 0xf2, A: 0xff}
	railTextColor       = color.NRGBA{R: 0xf2, G: 0xf3, B: 0xf5, A: 0xff}
)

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

// serverRailRenderer draws the rail background and lays out the icon widgets.
type serverRailRenderer struct {
	rail       *serverRail
	background *canvas.Rectangle
	icons      []*serverRailIcon
	size       fyne.Size
}

var _ fyne.WidgetRenderer = (*serverRailRenderer)(nil)

func newServerRailRenderer(rail *serverRail) *serverRailRenderer {
	renderer := &serverRailRenderer{
		rail:       rail,
		background: &canvas.Rectangle{FillColor: railBackgroundColor},
	}
	renderer.rebuildIcons()

	return renderer
}

// rebuildIcons recreates the icon widgets from the current entries.
func (renderer *serverRailRenderer) rebuildIcons() {
	renderer.icons = make([]*serverRailIcon, len(renderer.rail.entries))
	for index, entry := range renderer.rail.entries {
		renderer.icons[index] = newServerRailIcon(entry, index, index == renderer.rail.selectedIndex, renderer.rail.handleIconTap)
	}
}

// Layout positions the background and stacks the icons vertically.
func (renderer *serverRailRenderer) Layout(size fyne.Size) {
	renderer.size = size
	renderer.background.Resize(size)

	iconX := (size.Width - railIconSize) / 2
	if iconX < 0 {
		iconX = 0
	}

	for index, icon := range renderer.icons {
		iconY := float32(railPaddingTop) + float32(index)*(railIconSize+railIconSpacing)
		icon.Resize(fyne.NewSize(railIconSize, railIconSize))
		icon.Move(fyne.NewPos(iconX, iconY))
	}
}

// MinSize returns the fixed rail width and the height needed for all icons.
func (renderer *serverRailRenderer) MinSize() fyne.Size {
	height := float32(railPaddingTop * 2)
	if count := len(renderer.rail.entries); count > 0 {
		height += float32(count*railIconSize + (count-1)*railIconSpacing)
	}

	return fyne.NewSize(railWidth, height)
}

// Objects returns the background followed by the icons, in draw order.
func (renderer *serverRailRenderer) Objects() []fyne.CanvasObject {
	objects := make([]fyne.CanvasObject, 0, len(renderer.icons)+1)
	objects = append(objects, renderer.background)
	for _, icon := range renderer.icons {
		objects = append(objects, icon)
	}

	return objects
}

// Refresh rebuilds the icons so selection and entry changes are applied.
func (renderer *serverRailRenderer) Refresh() {
	renderer.rebuildIcons()
	renderer.Layout(renderer.size)
}

// Destroy releases nothing; the rail keeps no external resources.
func (renderer *serverRailRenderer) Destroy() {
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

// serverRailIconRenderer draws one icon: a rounded-square blurple background
// when selected, a dark circle otherwise, with the initials centered on top.
type serverRailIconRenderer struct {
	icon       *serverRailIcon
	background fyne.CanvasObject
	label      *canvas.Text
	size       fyne.Size
}

var _ fyne.WidgetRenderer = (*serverRailIconRenderer)(nil)

func newServerRailIconRenderer(icon *serverRailIcon) *serverRailIconRenderer {
	var background fyne.CanvasObject
	if icon.selected {
		background = &canvas.Rectangle{FillColor: railSelectedColor, CornerRadius: railSelectedRadius}
	} else {
		background = &canvas.Circle{FillColor: railIconColor}
	}

	renderer := &serverRailIconRenderer{
		icon:       icon,
		background: background,
		label: &canvas.Text{
			Text:      railInitials(icon.entry),
			Color:     railTextColor,
			Alignment: fyne.TextAlignCenter,
			TextSize:  railIconTextSize,
			TextStyle: fyne.TextStyle{Bold: true},
		},
	}
	renderer.applyColors()

	return renderer
}

// applyColors updates the background fill for the current selection/hover
// state. The selected shape keeps the blurple fill in both states.
func (renderer *serverRailIconRenderer) applyColors() {
	switch shape := renderer.background.(type) {
	case *canvas.Rectangle:
		shape.FillColor = railSelectedColor
	case *canvas.Circle:
		if renderer.icon.hovered {
			shape.FillColor = railIconHoverColor
		} else {
			shape.FillColor = railIconColor
		}
	}
}

// Layout fills the icon bounds and centers the initials label.
func (renderer *serverRailIconRenderer) Layout(size fyne.Size) {
	renderer.size = size
	renderer.background.Resize(size)

	labelSize := renderer.label.MinSize()
	renderer.label.Move(fyne.NewPos(
		(size.Width-labelSize.Width)/2,
		(size.Height-labelSize.Height)/2,
	))
}

// MinSize returns the fixed icon diameter.
func (renderer *serverRailIconRenderer) MinSize() fyne.Size {
	return fyne.NewSize(railIconSize, railIconSize)
}

// Objects returns the background shape followed by the label.
func (renderer *serverRailIconRenderer) Objects() []fyne.CanvasObject {
	return []fyne.CanvasObject{renderer.background, renderer.label}
}

// Refresh re-applies colors and re-centers the label.
func (renderer *serverRailIconRenderer) Refresh() {
	renderer.applyColors()
	renderer.Layout(renderer.size)
}

// Destroy releases nothing; the icon keeps no external resources.
func (renderer *serverRailIconRenderer) Destroy() {
}

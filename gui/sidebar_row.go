package main

import (
	"strconv"
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"
)

// Buffer tree geometry: indentation is counted in monospace cells so rows
// line up like the mockup's "─ server" / "  #channel" text.
const (
	sidebarRowPadding       = 8
	sidebarMarkerWidth      = 2
	sidebarCategoryIndent   = 1
	sidebarChannelIndent    = 2
	sidebarCountGap         = 1
	sidebarMaxMentionsShown = 99
)

// sidebarRowLook is how one buffer tree row is drawn, computed from the
// entry and its read state so it can be tested without a window.
type sidebarRowLook struct {
	text   string
	indent int
	color  fyne.ThemeColorName
	bold   bool
	count  int

	// marked draws the amber bar of the open channel.
	marked bool
}

// lookForSidebarRow styles a row: headers read "─ name" or "+ name" when
// collapsed (with the section's mention count), channels are dim when
// read, bright and bold when unread, amber with a red count when they
// mention you, and bright with an amber bar when open.
func lookForSidebarRow(entry sidebarEntry, expanded bool, status channelReadStatus, summary readSummary, open bool) sidebarRowLook {
	switch {
	case entry.header:
		look := sidebarRowLook{text: "─ " + entry.name, color: theme.ColorNamePlaceHolder}
		if !expanded {
			look.text = "+ " + entry.name
			look.count = summary.mentions
			if summary.unread {
				look.color = theme.ColorNameForeground
				look.bold = true
			}
		}

		return look
	case entry.category:
		return sidebarRowLook{text: strings.ToLower(entry.name), indent: sidebarCategoryIndent, color: theme.ColorNameDisabled}
	}

	look := sidebarRowLook{
		text:   strings.Replace(entry.name, "# ", "#", 1),
		indent: sidebarChannelIndent,
		color:  theme.ColorNamePlaceHolder,
		count:  status.mentions,
	}

	switch {
	case open:
		look.color = theme.ColorNameForeground
		look.bold = true
		look.marked = true
	case status.mentions > 0:
		look.color = theme.ColorNamePrimary
		look.bold = true
	case status.unread:
		look.color = theme.ColorNameForeground
		look.bold = true
	case status.muted:
		look.color = theme.ColorNameDisabled
	}

	return look
}

// mentionCountText renders a mention count, capped like Discord's badges.
func mentionCountText(count int) string {
	if count > sidebarMaxMentionsShown {
		return strconv.Itoa(sidebarMaxMentionsShown) + "+"
	}

	return strconv.Itoa(count)
}

// sidebarRow is one buffer tree row: an optional open-channel marker, the
// name and a red mention count right after it. It uses raw canvas text
// rather than labels to stay cheap with hundreds of pooled rows.
type sidebarRow struct {
	widget.BaseWidget

	look   sidebarRowLook
	marker *canvas.Rectangle
	name   *canvas.Text
	count  *canvas.Text
}

// newSidebarRow creates an empty row for the list's item pool.
func newSidebarRow() *sidebarRow {
	row := &sidebarRow{
		marker: canvas.NewRectangle(theme.Color(theme.ColorNamePrimary)),
		name:   canvas.NewText("", theme.Color(theme.ColorNameForeground)),
		count:  canvas.NewText("", theme.Color(theme.ColorNameError)),
	}
	row.count.TextStyle = fyne.TextStyle{Bold: true}
	row.ExtendBaseWidget(row)

	return row
}

// setLook applies a computed look and relayouts the row.
func (row *sidebarRow) setLook(look sidebarRowLook) {
	row.look = look

	row.name.Color = theme.Color(look.color)
	row.name.TextStyle = fyne.TextStyle{Bold: look.bold}
	row.marker.FillColor = theme.Color(theme.ColorNamePrimary)
	row.count.Color = theme.Color(theme.ColorNameError)

	if look.count > 0 {
		row.count.Text = mentionCountText(look.count)
	} else {
		row.count.Text = ""
	}

	row.Refresh()
}

// CreateRenderer lays the marker, name and count out on one line.
func (row *sidebarRow) CreateRenderer() fyne.WidgetRenderer {
	return &sidebarRowRenderer{row: row}
}

// sidebarRowRenderer positions a sidebarRow's parts and truncates the name
// to the width left beside the mention count.
type sidebarRowRenderer struct {
	row  *sidebarRow
	size fyne.Size
}

var _ fyne.WidgetRenderer = (*sidebarRowRenderer)(nil)

// cellWidth is the width of one monospace character at the row's size.
func (renderer *sidebarRowRenderer) cellWidth() float32 {
	return fyne.MeasureText("m", theme.TextSize(), fyne.TextStyle{Monospace: true}).Width
}

// Layout places the name at its indent, truncating it with an ellipsis
// when it would run under the count or off the row.
func (renderer *sidebarRowRenderer) Layout(size fyne.Size) {
	renderer.size = size
	row := renderer.row
	cell := renderer.cellWidth()

	row.marker.Resize(fyne.NewSize(sidebarMarkerWidth, size.Height))
	row.marker.Move(fyne.NewPos(0, 0))
	if row.look.marked {
		row.marker.Show()
	} else {
		row.marker.Hide()
	}

	nameX := float32(sidebarRowPadding) + float32(row.look.indent)*cell

	countWidth := float32(0)
	if row.count.Text != "" {
		countWidth = row.count.MinSize().Width + sidebarCountGap*cell
	}

	available := size.Width - nameX - countWidth - sidebarRowPadding
	row.name.Text = truncateToCells(row.look.text, int(available/max(cell, 1)))

	nameSize := row.name.MinSize()
	row.name.Move(fyne.NewPos(nameX, (size.Height-nameSize.Height)/2))
	row.name.Resize(nameSize)

	if row.count.Text != "" {
		countSize := row.count.MinSize()
		row.count.Move(fyne.NewPos(nameX+nameSize.Width+sidebarCountGap*cell, (size.Height-countSize.Height)/2))
		row.count.Resize(countSize)
	}
}

// MinSize is one line of text plus padding; the width is left to the list.
func (renderer *sidebarRowRenderer) MinSize() fyne.Size {
	lineHeight := fyne.MeasureText("M", theme.TextSize(), fyne.TextStyle{Monospace: true}).Height

	return fyne.NewSize(sidebarRowPadding*2, lineHeight+theme.Padding()*2)
}

// Objects returns the marker, name and count in draw order.
func (renderer *sidebarRowRenderer) Objects() []fyne.CanvasObject {
	return []fyne.CanvasObject{renderer.row.marker, renderer.row.name, renderer.row.count}
}

// Refresh re-runs layout so new text is truncated and placed, then redraws.
func (renderer *sidebarRowRenderer) Refresh() {
	renderer.Layout(renderer.size)
	canvas.Refresh(renderer.row.marker)
	canvas.Refresh(renderer.row.name)
	canvas.Refresh(renderer.row.count)
}

// Destroy releases nothing; the row holds no external resources.
func (renderer *sidebarRowRenderer) Destroy() {
}

// truncateToCells shortens text to at most cells characters, ending with
// an ellipsis when cut. Monospace makes characters a fair width proxy.
func truncateToCells(text string, cells int) string {
	runes := []rune(text)
	if len(runes) <= cells {
		return text
	}

	if cells <= 1 {
		return "…"
	}

	return string(runes[:cells-1]) + "…"
}

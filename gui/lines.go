package main

import (
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"github.com/ayn2op/arikawa/v3/discord"
)

const (
	// lineTimeFormat is the 24-hour clock shown in the time column.
	lineTimeFormat = "15:04"

	// lineNickColumnChars is how many characters the nick column fits
	// before truncating.
	lineNickColumnChars = 14

	// lineGroupWindow is how long consecutive messages from one author
	// keep sharing a single nick cell.
	lineGroupWindow = 5 * time.Minute
)

// bufferColumnsLayout places three objects side by side: a fixed-width time
// column, a fixed-width right-aligned nick column, and the body filling the
// rest. Every message row uses the same widths so the columns line up.
type bufferColumnsLayout struct{}

// bufferColumnWidths measures the time and nick columns for the current
// theme, including the inner padding RichText adds on both sides.
func bufferColumnWidths() (timeWidth float32, nickWidth float32) {
	textSize := theme.TextSize()
	padding := 2 * theme.InnerPadding()
	monospace := fyne.TextStyle{Monospace: true}

	// One spare character keeps the exact-fit text from being ellipsized.
	timeWidth = fyne.MeasureText("00:00 ", textSize, monospace).Width + padding

	nickSample := make([]byte, lineNickColumnChars+1)
	for position := range nickSample {
		nickSample[position] = 'm'
	}

	nickWidth = fyne.MeasureText(string(nickSample), textSize, monospace).Width + padding

	return timeWidth, nickWidth
}

// Layout positions the time, nick and body objects.
func (bufferColumnsLayout) Layout(objects []fyne.CanvasObject, size fyne.Size) {
	if len(objects) != 3 {
		return
	}

	timeWidth, nickWidth := bufferColumnWidths()
	bodyX := timeWidth + nickWidth + theme.Padding()

	objects[0].Move(fyne.NewPos(0, 0))
	objects[0].Resize(fyne.NewSize(timeWidth, objects[0].MinSize().Height))

	objects[1].Move(fyne.NewPos(timeWidth, 0))
	objects[1].Resize(fyne.NewSize(nickWidth, objects[1].MinSize().Height))

	objects[2].Move(fyne.NewPos(bodyX, 0))
	objects[2].Resize(fyne.NewSize(max(0, size.Width-bodyX), size.Height))
}

// MinSize is the fixed columns plus the body, as tall as the tallest cell.
func (bufferColumnsLayout) MinSize(objects []fyne.CanvasObject) fyne.Size {
	if len(objects) != 3 {
		return fyne.NewSize(0, 0)
	}

	timeWidth, nickWidth := bufferColumnWidths()
	bodyMin := objects[2].MinSize()

	height := max(objects[0].MinSize().Height, objects[1].MinSize().Height, bodyMin.Height)

	return fyne.NewSize(timeWidth+nickWidth+theme.Padding()+bodyMin.Width, height)
}

// bufferLine assembles one three-column row.
func bufferLine(timeCell fyne.CanvasObject, nickCell fyne.CanvasObject, body fyne.CanvasObject) fyne.CanvasObject {
	return container.New(bufferColumnsLayout{}, timeCell, nickCell, body)
}

// columnText renders a single-line cell with the given color and alignment.
func columnText(text string, colorName fyne.ThemeColorName, alignment fyne.TextAlign) *widget.RichText {
	cell := widget.NewRichText(&widget.TextSegment{
		Text:  text,
		Style: widget.RichTextStyle{ColorName: colorName, Alignment: alignment},
	})
	cell.Truncation = fyne.TextTruncateEllipsis

	return cell
}

// continuesGroup reports whether message should share the previous
// message's nick cell: same author, same day, close in time, not a reply.
func continuesGroup(previous *discord.Message, message discord.Message) bool {
	if previous == nil || previous.Author.ID != message.Author.ID || message.ReferencedMessage != nil {
		return false
	}

	gap := message.Timestamp.Time().Sub(previous.Timestamp.Time())

	return gap >= 0 && gap < lineGroupWindow && !startsNewDay(previous, message)
}

// startsNewDay reports whether message falls on a different local calendar
// day than the previous one, or is the first message shown.
func startsNewDay(previous *discord.Message, message discord.Message) bool {
	if previous == nil {
		return true
	}

	previousYear, previousMonth, previousDay := previous.Timestamp.Time().Local().Date()
	year, month, day := message.Timestamp.Time().Local().Date()

	return previousYear != year || previousMonth != month || previousDay != day
}

// daySeparatorLine renders the "── Thursday, 10 December 2026" row.
func daySeparatorLine(day time.Time) fyne.CanvasObject {
	return bufferLine(
		columnText("──", theme.ColorNamePlaceHolder, fyne.TextAlignLeading),
		columnText("──", theme.ColorNamePlaceHolder, fyne.TextAlignTrailing),
		columnText(day.Local().Format("Monday, 2 January 2006"), theme.ColorNamePlaceHolder, fyne.TextAlignLeading),
	)
}

// newMessagesDividerLine renders the red "new since you left" row.
func newMessagesDividerLine() fyne.CanvasObject {
	return bufferLine(
		columnText("──", theme.ColorNameError, fyne.TextAlignLeading),
		columnText("──", theme.ColorNameError, fyne.TextAlignTrailing),
		columnText("new since you left ──────────", theme.ColorNameError, fyne.TextAlignLeading),
	)
}

// startsUnread reports whether message is the first one after the read
// marker lastRead. A zero marker means unknown, so no divider is drawn;
// neither is one above the very first loaded message, where the marker
// may predate everything loaded.
func startsUnread(previous *discord.Message, message discord.Message, lastRead discord.MessageID) bool {
	if !lastRead.IsValid() || previous == nil {
		return false
	}

	return previous.ID <= lastRead && message.ID > lastRead
}

// messageBodyWidgets renders the message content plus its images, file
// attachments, embeds and reaction chips, top to bottom.
func (ui *chatUI) messageBodyWidgets(message discord.Message) []fyne.CanvasObject {
	body := markdownWidgetsFor(message.Content, ui.mentionResolverFor(message))

	if message.EditedTimestamp.IsValid() {
		body = appendEditedMarker(body)
	}

	if message.ReferencedMessage != nil {
		body = prependReplyMarker(body, message.ReferencedMessage.Author.Username)
	}

	if images := messageImageWidgets(message, ui.showImagePreview); len(images) > 0 {
		// Thumbnails flow onto new rows; an HBox would demand their summed
		// width and push the window wider than the screen.
		body = append(body, container.New(&flowLayout{}, images...))
	}

	body = append(body, messageAttachmentWidgets(message)...)
	body = append(body, embedWidgets(message.Embeds)...)
	body = append(body, ui.reactionRowWidgets(message)...)

	if len(body) == 0 {
		// Attachment-only or empty messages still need a row.
		body = append(body, widget.NewRichText())
	}

	return body
}

// appendEditedMarker adds a dim "(edited)" after the last text line, or
// as its own line when the content does not end with text.
func appendEditedMarker(body []fyne.CanvasObject) []fyne.CanvasObject {
	edited := &widget.TextSegment{
		Text:  " (edited)",
		Style: widget.RichTextStyle{Inline: true, ColorName: theme.ColorNamePlaceHolder},
	}

	if len(body) > 0 {
		if lastLine, ok := body[len(body)-1].(*widget.RichText); ok {
			lastLine.Segments = append(lastLine.Segments, edited)
			lastLine.Refresh()

			return body
		}
	}

	return append(body, widget.NewRichText(edited))
}

// prependReplyMarker adds a dim "↳ author:" in front of the first text line,
// or as its own line when the content does not start with text.
func prependReplyMarker(body []fyne.CanvasObject, author string) []fyne.CanvasObject {
	marker := &widget.TextSegment{
		Text:  "↳ " + author + ": ",
		Style: widget.RichTextStyle{Inline: true, ColorName: theme.ColorNamePlaceHolder},
	}

	if len(body) > 0 {
		firstLine, ok := body[0].(*widget.RichText)
		if spoiler, isSpoiler := body[0].(*spoilerLine); isSpoiler {
			firstLine, ok = spoiler.richText, true
		}

		if ok {
			firstLine.Segments = append([]widget.RichTextSegment{marker}, firstLine.Segments...)
			firstLine.Refresh()

			return body
		}
	}

	return append([]fyne.CanvasObject{widget.NewRichText(marker)}, body...)
}

// messageLines renders one message as buffer rows. The first row carries
// the time and nick; a grouped continuation shows a dim "│" instead.
func (ui *chatUI) messageLines(previous *discord.Message, message discord.Message) []fyne.CanvasObject {
	lines := []fyne.CanvasObject{}

	if startsNewDay(previous, message) {
		lines = append(lines, daySeparatorLine(message.Timestamp.Time()))
	}

	nickColor := nickColorName(message.Author.ID)

	var timeCell, nickCell fyne.CanvasObject
	if continuesGroup(previous, message) {
		timeCell = columnText("", theme.ColorNamePlaceHolder, fyne.TextAlignLeading)
		nickCell = columnText("│", nickColor, fyne.TextAlignTrailing)
	} else {
		timeCell = columnText(message.Timestamp.Time().Local().Format(lineTimeFormat), theme.ColorNamePlaceHolder, fyne.TextAlignLeading)
		nickCell = columnText(message.Author.Username, nickColor, fyne.TextAlignTrailing)
	}

	body := container.NewVBox(ui.messageBodyWidgets(message)...)
	lines = append(lines, ui.newMessageRow(bufferLine(timeCell, nickCell, body), message))

	return lines
}

// codeBlockWidget frames monospace code on the input background so fenced
// blocks stand apart from chat text.
func codeBlockWidget(code fyne.CanvasObject) fyne.CanvasObject {
	background := canvas.NewRectangle(theme.Color(theme.ColorNameInputBackground))
	background.StrokeColor = theme.Color(theme.ColorNameInputBorder)
	background.StrokeWidth = 1

	return container.NewStack(background, code)
}

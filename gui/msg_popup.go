package main

import (
	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/layout"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"github.com/ayn2op/arikawa/v3/discord"
)

// messageListTimeFormat is the full date shown in popup message lists,
// whose results span days.
const messageListTimeFormat = "2006-01-02 15:04"

// messageListItem is one message in a popup list, with optional context
// (such as the channel name) and an optional open action.
type messageListItem struct {
	message discord.Message
	context string
	onOpen  func()
}

// pickerItem is one choice in a popup picker.
type pickerItem struct {
	label  string
	detail string
	onPick func()
}

// showListPopup opens a modal popup with a title, a scrolling body, an
// optional footer note and a Close button; Escape also closes it. It
// returns the close function so row actions can dismiss the popup.
func (ui *chatUI) showListPopup(title string, rows []fyne.CanvasObject, footer string) func() {
	windowCanvas := ui.window.Canvas()
	previousKeyHandler := windowCanvas.OnTypedKey()

	var popup *widget.PopUp
	closed := false
	closePopup := func() {
		if closed {
			return
		}

		closed = true
		popup.Hide()
		windowCanvas.SetOnTypedKey(previousKeyHandler)
		windowCanvas.Focus(ui.composerEntry)
	}

	heading := widget.NewLabelWithStyle(title, fyne.TextAlignLeading, fyne.TextStyle{Bold: true})
	closeButton := widget.NewButton("Close", closePopup)

	footerLabel := widget.NewLabel(footer)
	footerLabel.Importance = widget.LowImportance
	footerLabel.Wrapping = fyne.TextWrapWord

	if len(rows) == 0 {
		empty := widget.NewLabel("nothing to show")
		empty.Importance = widget.LowImportance
		rows = []fyne.CanvasObject{empty}
	}

	body := container.NewVScroll(container.NewVBox(rows...))
	content := container.NewBorder(
		heading,
		container.NewBorder(nil, nil, nil, closeButton, footerLabel),
		nil, nil,
		body,
	)

	popup = widget.NewModalPopUp(content, windowCanvas)

	windowSize := windowCanvas.Size()
	popup.Resize(fyne.NewSize(windowSize.Width*0.7, windowSize.Height*0.8))

	// Escape reaches the canvas handler only while nothing is focused,
	// which is the case in a fresh popup.
	windowCanvas.Unfocus()
	windowCanvas.SetOnTypedKey(func(event *fyne.KeyEvent) {
		if event.Name == fyne.KeyEscape {
			closePopup()

			return
		}

		if previousKeyHandler != nil {
			previousKeyHandler(event)
		}
	})

	popup.Show()

	return closePopup
}

// showMessageListPopup lists messages with author, time, optional context
// and selectable text; each has copy and, if given, open buttons.
func (ui *chatUI) showMessageListPopup(title string, items []messageListItem, footer string) {
	var closePopup func()

	rows := make([]fyne.CanvasObject, 0, len(items))
	for _, item := range items {
		rows = append(rows, ui.messageListRow(item, func() { closePopup() }))
	}

	closePopup = ui.showListPopup(title, rows, footer)
}

// messageListRow renders one popup message: a dim header line, the text as
// a selectable label so it can be partially copied, and its buttons.
func (ui *chatUI) messageListRow(item messageListItem, closePopup func()) fyne.CanvasObject {
	message := item.message

	header := []widget.RichTextSegment{
		&widget.TextSegment{
			Text:  message.Author.Username,
			Style: widget.RichTextStyle{Inline: true, ColorName: nickColorName(message.Author.ID), TextStyle: fyne.TextStyle{Bold: true}},
		},
		&widget.TextSegment{
			Text:  "  " + message.Timestamp.Time().Local().Format(messageListTimeFormat),
			Style: widget.RichTextStyle{Inline: true, ColorName: theme.ColorNamePlaceHolder},
		},
	}

	if item.context != "" {
		header = append(header, &widget.TextSegment{
			Text:  "  " + item.context,
			Style: widget.RichTextStyle{Inline: true, ColorName: theme.ColorNamePlaceHolder},
		})
	}

	text := widget.NewLabel(messagePlainText(message))
	text.Wrapping = fyne.TextWrapWord
	text.Selectable = true

	buttons := []fyne.CanvasObject{layout.NewSpacer()}
	copyButton := widget.NewButtonWithIcon("copy", theme.ContentCopyIcon(), func() { ui.copyMessageText(message) })
	copyButton.Importance = widget.LowImportance
	buttons = append(buttons, copyButton)

	if item.onOpen != nil {
		openButton := widget.NewButtonWithIcon("open", theme.NavigateNextIcon(), func() {
			closePopup()
			item.onOpen()
		})
		openButton.Importance = widget.LowImportance
		buttons = append(buttons, openButton)
	}

	separator := canvas.NewRectangle(theme.Color(theme.ColorNameSeparator))
	separator.SetMinSize(fyne.NewSize(0, 1))

	return container.NewVBox(
		container.NewBorder(nil, nil, nil, container.NewHBox(buttons...), widget.NewRichText(header...)),
		text,
		separator,
	)
}

// showPickerPopup lists choices as buttons; picking one closes the popup
// and runs its action.
func (ui *chatUI) showPickerPopup(title string, items []pickerItem, footer string) {
	var closePopup func()

	rows := make([]fyne.CanvasObject, 0, len(items))
	for _, item := range items {
		button := widget.NewButton(item.label, func() {
			closePopup()
			item.onPick()
		})
		button.Alignment = widget.ButtonAlignLeading
		button.Importance = widget.LowImportance

		if item.detail == "" {
			rows = append(rows, button)

			continue
		}

		detail := widget.NewLabel(item.detail)
		detail.Importance = widget.LowImportance
		rows = append(rows, container.NewBorder(nil, nil, nil, detail, button))
	}

	closePopup = ui.showListPopup(title, rows, footer)
}

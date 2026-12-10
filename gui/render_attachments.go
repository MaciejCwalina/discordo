package main

import (
	"fmt"
	"math"
	"path"
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"github.com/ayn2op/arikawa/v3/discord"
)

// imageAttachmentExtensions are file types shown as thumbnails when an
// attachment arrives without a content type.
var imageAttachmentExtensions = map[string]bool{
	".png": true, ".jpg": true, ".jpeg": true, ".gif": true, ".webp": true,
}

// isImageAttachment reports whether attachment renders as an inline
// thumbnail rather than a file row.
func isImageAttachment(attachment discord.Attachment) bool {
	if attachment.ContentType != "" {
		return strings.HasPrefix(attachment.ContentType, "image/")
	}

	return imageAttachmentExtensions[strings.ToLower(path.Ext(attachment.Filename))]
}

// messageAttachmentWidgets renders every attachment that is not shown as
// an image thumbnail as a compact clickable file row.
func messageAttachmentWidgets(message discord.Message) []fyne.CanvasObject {
	var rows []fyne.CanvasObject

	for _, attachment := range message.Attachments {
		if isImageAttachment(attachment) {
			continue
		}

		rows = append(rows, attachmentRowWidget(attachment))
	}

	return rows
}

// attachmentRowWidget draws "[icon] filename · size": the filename is a
// link opening the file in the browser.
func attachmentRowWidget(attachment discord.Attachment) fyne.CanvasObject {
	target := string(attachment.URL)
	if target == "" {
		target = string(attachment.Proxy)
	}

	label := attachmentLabel(attachment)

	var nameSegment widget.RichTextSegment = &widget.TextSegment{Text: label, Style: widget.RichTextStyle{Inline: true}}
	if hyperlink := hyperlinkSegmentFor(label, target); hyperlink != nil {
		nameSegment = hyperlink
	}

	details := &widget.TextSegment{
		Text:  "  " + attachmentDetails(attachment),
		Style: widget.RichTextStyle{Inline: true, ColorName: theme.ColorNamePlaceHolder},
	}

	text := widget.NewRichText(nameSegment, details)

	// Wrapping keeps a long filename from widening the whole window.
	text.Wrapping = fyne.TextWrapBreak

	return container.NewBorder(nil, nil, widget.NewIcon(attachmentIcon(attachment)), nil, text)
}

// attachmentLabel is the visible name of an attachment; voice messages
// have a generic filename, so they get a descriptive one.
func attachmentLabel(attachment discord.Attachment) string {
	if attachment.DurationSecs > 0 && strings.HasPrefix(attachment.ContentType, "audio/") {
		return "voice message"
	}

	if attachment.Filename == "" {
		return "attachment"
	}

	return attachment.Filename
}

// attachmentDetails is the dim "1.2 MB" or "0:12 · 48.0 KB" after the name.
func attachmentDetails(attachment discord.Attachment) string {
	size := humanSize(attachment.Size)

	if attachment.DurationSecs > 0 {
		return formatDuration(attachment.DurationSecs) + " · " + size
	}

	return size
}

// attachmentIcon picks a file icon by media type.
func attachmentIcon(attachment discord.Attachment) fyne.Resource {
	contentType := attachment.ContentType

	switch {
	case strings.HasPrefix(contentType, "video/"):
		return theme.FileVideoIcon()
	case strings.HasPrefix(contentType, "audio/"):
		return theme.FileAudioIcon()
	case strings.HasPrefix(contentType, "image/"):
		return theme.FileImageIcon()
	case strings.HasPrefix(contentType, "text/"):
		return theme.FileTextIcon()
	case strings.HasPrefix(contentType, "application/"):
		return theme.FileApplicationIcon()
	default:
		return theme.FileIcon()
	}
}

// humanSize formats a byte count with binary units: "512 B", "1.5 KB".
func humanSize(size uint64) string {
	const unit = 1024

	if size < unit {
		return fmt.Sprintf("%d B", size)
	}

	units := []string{"KB", "MB", "GB", "TB"}
	value := float64(size) / unit

	unitIndex := 0
	for value >= unit && unitIndex < len(units)-1 {
		value /= unit
		unitIndex++
	}

	return fmt.Sprintf("%.1f %s", value, units[unitIndex])
}

// formatDuration renders seconds as m:ss, rounding to the nearest second.
func formatDuration(seconds float64) string {
	total := int(math.Round(seconds))

	return fmt.Sprintf("%d:%02d", total/60, total%60)
}

package main

import (
	"fmt"
	"strings"

	"fyne.io/fyne/v2"

	"github.com/ayn2op/arikawa/v3/discord"
)

// sendMessage posts the composer text to the selected channel.
func (ui *chatUI) sendMessage() {
	content := strings.TrimSpace(ui.composerEntry.Text)
	if content == "" && len(ui.pendingFiles) == 0 {
		return
	}

	// "/" starts a command; "//" escapes it to send a literal slash.
	if strings.HasPrefix(content, "/") && !strings.HasPrefix(content, "//") {
		ui.composerEntry.SetText("")
		ui.runCommand(content)

		return
	}

	content = strings.TrimPrefix(content, "/")

	if ui.selectedChannelID == 0 {
		ui.setStatus("no channel open: pick one, or /name to open a DM")

		return
	}

	ui.composerEntry.SetText("")

	// Sending jumps back to the newest messages even when scrolled up, so
	// the sent message is seen arriving.
	ui.scrollToLatest()

	channelID := ui.selectedChannelID

	files := ui.pendingFiles
	ui.pendingFiles = nil

	// The original message is kept so a failed send can restore the reply.
	replyTo := ui.replyTo
	ui.replyTo = nil

	var reference *discord.MessageReference
	if replyTo != nil {
		reference = &discord.MessageReference{MessageID: replyTo.ID, ChannelID: replyTo.ChannelID}
	}

	// Discord clears the typing indicator when a message arrives, so the
	// next keystroke should announce typing again right away.
	if composer := ui.ensureComposer(); composer != nil {
		composer.typing.reset()
		composer.hide()
	}

	ui.setPrompt("")

	parts := splitMessageContent(content, messageLengthLimit)

	go func() {
		if len(files) > 0 {
			ui.setStatus(fmt.Sprintf("uploading %d file(s)…", len(files)))
		}

		for index, part := range parts {
			// Files and the reply reference ride on the first part only.
			var partFiles []string
			partReference := (*discord.MessageReference)(nil)
			if index == 0 {
				partFiles, partReference = files, reference
			}

			if len(parts) > 1 {
				ui.setStatus(fmt.Sprintf("sending part %d of %d…", index+1, len(parts)))
			}

			if err := ui.sendComplex(channelID, part, partFiles, partReference); err != nil {
				ui.logger.Printf("send failed (part %d of %d): %v", index+1, len(parts), err)
				ui.setStatus(fmt.Sprintf("failed to send: %v", err))
				ui.restoreFailedSend(index == 0, files, replyTo, parts[index:])

				return
			}
		}

		// The sent message arrives back through MESSAGE_CREATE.
		ui.setStatus("")
	}()
}

// restoreFailedSend puts back what a failed send did not deliver, so a
// retry needs no retyping: the unsent text (when the input line is still
// empty) and, if nothing went out yet, the queued files and reply target.
// Runs off the UI thread.
func (ui *chatUI) restoreFailedSend(nothingSent bool, files []string, replyTo *discord.Message, unsent []string) {
	fyne.Do(func() {
		if nothingSent {
			ui.pendingFiles = append(files, ui.pendingFiles...)

			// A reply picked meanwhile wins over the failed one.
			if replyTo != nil && ui.replyTo == nil && ui.selectedChannelID == replyTo.ChannelID {
				ui.replyTo = replyTo
			}
		}

		if ui.composerEntry.Text == "" {
			text := strings.Join(unsent, "\n")

			// The "//" escape was stripped before sending; restore it so
			// the text is not run as a command on retry.
			if strings.HasPrefix(text, "/") {
				text = "/" + text
			}

			ui.setComposerTextQuietly(text)
		}

		ui.setPrompt("")
	})
}

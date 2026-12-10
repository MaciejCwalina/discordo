package main

import (
	"bytes"
	"context"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// pastedFilePrefix names temp files holding pasted images, so they can be
// removed once sent.
const pastedFilePrefix = "discord-gui-paste-"

// clipboardImageTypes are the image formats taken from the clipboard, in
// order of preference, with the file extension each is saved under.
var clipboardImageTypes = []struct {
	mimeType  string
	extension string
}{
	{"image/png", ".png"},
	{"image/jpeg", ".jpg"},
	{"image/gif", ".gif"},
	{"image/webp", ".webp"},
}

// pasteFiles attaches files or an image from the system clipboard. It
// reports false when the clipboard holds neither, so the caller can paste
// text as usual. Fyne's clipboard only carries text, so this asks
// wl-paste (Wayland) or xclip (X11) directly.
func (ui *chatUI) pasteFiles() bool {
	types, err := readClipboard("")
	if err != nil {
		return false
	}

	available := strings.Fields(string(types))
	has := func(mimeType string) bool {
		for _, candidate := range available {
			if candidate == mimeType {
				return true
			}
		}

		return false
	}

	// File managers put copied files on the clipboard as a URI list.
	if has("text/uri-list") {
		uris, err := readClipboard("text/uri-list")
		if err == nil {
			attached := false
			for _, path := range fileURIPaths(string(uris)) {
				ui.addAttachment(path)
				attached = true
			}

			if attached {
				return true
			}
		}
	}

	for _, imageType := range clipboardImageTypes {
		if !has(imageType.mimeType) {
			continue
		}

		data, err := readClipboard(imageType.mimeType)
		if err != nil || len(data) == 0 {
			continue
		}

		path := filepath.Join(os.TempDir(), fmt.Sprintf("%s%d%s", pastedFilePrefix, time.Now().UnixMilli(), imageType.extension))
		if err := os.WriteFile(path, data, 0o600); err != nil {
			ui.setStatus(fmt.Sprintf("could not save pasted image: %v", err))

			return true
		}

		ui.addAttachment(path)

		return true
	}

	return false
}

// readClipboard returns the clipboard contents of mimeType, or the list of
// available types when mimeType is empty.
func readClipboard(mimeType string) ([]byte, error) {
	commandContext, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	var command *exec.Cmd

	if os.Getenv("WAYLAND_DISPLAY") != "" {
		if mimeType == "" {
			command = exec.CommandContext(commandContext, "wl-paste", "--list-types")
		} else {
			command = exec.CommandContext(commandContext, "wl-paste", "--no-newline", "--type", mimeType)
		}
	} else {
		if mimeType == "" {
			mimeType = "TARGETS"
		}

		command = exec.CommandContext(commandContext, "xclip", "-selection", "clipboard", "-target", mimeType, "-out")
	}

	var output bytes.Buffer
	command.Stdout = &output

	if err := command.Run(); err != nil {
		return nil, err
	}

	return output.Bytes(), nil
}

// fileURIPaths extracts local paths from a text/uri-list, skipping
// comments and non-file URIs.
func fileURIPaths(uriList string) []string {
	var paths []string

	for _, line := range strings.Split(uriList, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}

		parsed, err := url.Parse(line)
		if err != nil || parsed.Scheme != "file" || parsed.Path == "" {
			continue
		}

		paths = append(paths, parsed.Path)
	}

	return paths
}

// removePastedFiles deletes temp files that held pasted images.
func removePastedFiles(paths []string) {
	for _, path := range paths {
		if filepath.Dir(path) == filepath.Clean(os.TempDir()) && strings.HasPrefix(filepath.Base(path), pastedFilePrefix) {
			_ = os.Remove(path)
		}
	}
}

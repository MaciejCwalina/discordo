// Command gui is a lightweight graphical Discord client built on top of
// discordo's protocol stack (arikawa v3 session/state plus the TLS-spoofed
// HTTP client from internal/http). It targets text chat only for now.
package main

import (
	"log"
	"os"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/app"
)

// appID is the unique application ID. Fyne needs one for preferences and
// storage, and on Linux it is the app name sent with desktop notifications;
// without it Fyne logs a warning and uses a generated placeholder.
const appID = "io.github.discordo.gui"

// defaultWindowWidth and defaultWindowHeight size the window on first run.
const (
	defaultWindowWidth  = 1000
	defaultWindowHeight = 650
)

// main loads settings, opens the window and signs in.
func main() {
	logger := log.New(os.Stderr, "", log.LstdFlags)

	loadAppSettings(logger)

	application := app.NewWithID(appID)
	application.Settings().SetTheme(bufferTheme{})
	window := application.NewWindow("Discord")
	window.Resize(savedWindowSize())

	// Fyne has no resize callback, so the size is captured on close.
	window.SetCloseIntercept(func() {
		size := window.Canvas().Size()
		if err := appSettings.SetWindowSize(size.Width, size.Height); err != nil {
			logger.Printf("save settings: %v", err)
		}

		window.Close()
	})

	login := newLoginUI(window, logger)
	window.Show()

	// Skip the login form when a token was saved by a previous run.
	// Otherwise open on the QR tab with a live code.
	if savedToken := loadSavedToken(); savedToken != "" {
		login.startConnection(savedToken)
	} else {
		login.startQRLogin()
	}

	application.Run()
}

// loadAppSettings replaces the in-memory default settings with the file
// backed store. Failures fall back to defaults: preferences are never
// worth refusing to start over.
func loadAppSettings(logger *log.Logger) {
	path, err := defaultSettingsPath()
	if err != nil {
		logger.Printf("settings: %v", err)

		return
	}

	store, err := loadSettingsStore(path)
	if err != nil {
		logger.Printf("settings: %s unreadable, using defaults: %v", path, err)
	}

	appSettings = store
}

// savedWindowSize returns last run's window size, or the default.
func savedWindowSize() fyne.Size {
	if width, height, ok := appSettings.WindowSize(); ok {
		return fyne.NewSize(width, height)
	}

	return fyne.NewSize(defaultWindowWidth, defaultWindowHeight)
}

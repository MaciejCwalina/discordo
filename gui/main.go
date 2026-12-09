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

func main() {
	logger := log.New(os.Stderr, "", log.LstdFlags)

	application := app.New()
	window := application.NewWindow("Discord")
	window.Resize(fyne.NewSize(1000, 650))

	login := newLoginUI(window, logger)
	window.Show()

	// Skip the login form when a token was saved by a previous run.
	if savedToken := loadSavedToken(); savedToken != "" {
		login.startConnection(savedToken)
	}

	application.Run()
}

package main

import (
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/widget"

	"github.com/ayn2op/arikawa/v3/api"
	discohttp "github.com/ayn2op/discordo/internal/http"
)

// tokenStoragePath returns where the account token is persisted between runs.
func tokenStoragePath() (string, error) {
	configDir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}

	return filepath.Join(configDir, "discord-gui", "token"), nil
}

// loadSavedToken returns a previously saved token, or an empty string.
func loadSavedToken() string {
	path, err := tokenStoragePath()
	if err != nil {
		return ""
	}

	tokenBytes, err := os.ReadFile(path)
	if err != nil {
		return ""
	}

	return strings.TrimSpace(string(tokenBytes))
}

// saveToken persists the token with owner-only permissions.
func saveToken(token string) {
	path, err := tokenStoragePath()
	if err != nil {
		return
	}

	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return
	}

	_ = os.WriteFile(path, []byte(token), 0600)
}

// loginUI is the sign-in screen shown before a session exists.
type loginUI struct {
	window             fyne.Window
	logger             *log.Logger
	tokenEntry         *widget.Entry
	emailEntry         *widget.Entry
	passwordEntry      *widget.Entry
	codeEntry          *widget.Entry
	statusLabel        *widget.Label
	connectButton      *widget.Button
	submitCodeButton   *widget.Button
	mfaTicket          string
	mfaLoginInstanceID string
	mfaViaSMS          bool
}

// newLoginUI installs the login form as the window content.
func newLoginUI(window fyne.Window, logger *log.Logger) *loginUI {
	ui := &loginUI{
		window: window,
		logger: logger,
	}

	ui.tokenEntry = widget.NewPasswordEntry()
	ui.tokenEntry.SetPlaceHolder("Token (leave empty to use email/password)")
	if savedToken := loadSavedToken(); savedToken != "" {
		ui.tokenEntry.SetText(savedToken)
	}

	ui.emailEntry = widget.NewEntry()
	ui.emailEntry.SetPlaceHolder("Email")

	ui.passwordEntry = widget.NewPasswordEntry()
	ui.passwordEntry.SetPlaceHolder("Password")

	ui.codeEntry = widget.NewEntry()
	ui.codeEntry.SetPlaceHolder("Verification code")

	ui.statusLabel = widget.NewLabel("")
	ui.statusLabel.Wrapping = fyne.TextWrapWord

	ui.connectButton = widget.NewButton("Connect", ui.onConnect)
	ui.submitCodeButton = widget.NewButton("Submit", ui.onSubmitCode)

	form := container.NewVBox(
		widget.NewLabel("Sign in to Discord"),
		ui.tokenEntry,
		widget.NewLabel("— or —"),
		ui.emailEntry,
		ui.passwordEntry,
		ui.connectButton,
		ui.statusLabel,
	)

	window.SetContent(container.NewCenter(form))

	return ui
}

// setStatus updates the status label from any goroutine.
func (ui *loginUI) setStatus(text string) {
	fyne.Do(func() {
		ui.statusLabel.SetText(text)
	})
}

// onConnect starts the login attempt in the background.
func (ui *loginUI) onConnect() {
	token := strings.TrimSpace(ui.tokenEntry.Text)
	email := strings.TrimSpace(ui.emailEntry.Text)
	password := ui.passwordEntry.Text

	if token == "" && (email == "" || password == "") {
		ui.setStatus("Enter a token, or both email and password.")

		return
	}

	ui.connectButton.Disable()
	ui.setStatus("Connecting...")

	go func() {
		if token == "" {
			client := discohttp.NewClient("")
			response, err := client.Login(email, password)
			if err != nil {
				ui.fail(fmt.Errorf("login: %w", err))

				return
			}

			if response.MFA {
				ui.enterMFAMode(client, response)

				return
			}

			token = response.Token
		}

		ui.openSession(token)
	}()
}

// enterMFAMode swaps the form for a verification-code prompt. It is called
// from the login goroutine, so all UI mutations go through fyne.Do.
func (ui *loginUI) enterMFAMode(client *api.Client, response *api.LoginResponse) {
	ui.mfaTicket = response.Ticket
	ui.mfaLoginInstanceID = response.LoginInstanceID
	ui.mfaViaSMS = response.SMS

	prompt := "Enter the 6-digit code from your authenticator app."
	if ui.mfaViaSMS {
		phone, err := client.SendMFASMS(ui.mfaTicket)
		if err != nil {
			ui.fail(fmt.Errorf("send sms code: %w", err))

			return
		}

		prompt = fmt.Sprintf("Enter the code sent to %s.", phone)
	}

	ui.codeEntry.SetText("")

	fyne.Do(func() {
		form := container.NewVBox(
			widget.NewLabel(prompt),
			ui.codeEntry,
			ui.submitCodeButton,
			ui.statusLabel,
		)

		ui.window.SetContent(container.NewCenter(form))
		ui.submitCodeButton.Enable()
	})
}

// onSubmitCode verifies the entered MFA code in the background.
func (ui *loginUI) onSubmitCode() {
	code := strings.TrimSpace(ui.codeEntry.Text)
	if code == "" {
		ui.setStatus("Enter the verification code.")

		return
	}

	ui.submitCodeButton.Disable()
	ui.setStatus("Verifying...")

	go func() {
		client := discohttp.NewClient("")

		var response *api.LoginResponse
		var err error
		if ui.mfaViaSMS {
			response, err = client.SMS(code, ui.mfaTicket, ui.mfaLoginInstanceID)
		} else {
			response, err = client.TOTP(code, ui.mfaTicket, ui.mfaLoginInstanceID)
		}
		if err != nil {
			ui.fail(fmt.Errorf("mfa: %w", err))

			return
		}

		ui.openSession(response.Token)
	}()
}

// startConnection connects directly with a known token, used for the saved
// token on startup.
func (ui *loginUI) startConnection(token string) {
	ui.connectButton.Disable()
	ui.setStatus("Connecting...")

	go ui.openSession(token)
}

// openSession establishes the gateway session and swaps in the chat window.
func (ui *loginUI) openSession(token string) {
	discordSession, discordState, err := connect(token)
	if err != nil {
		ui.fail(err)

		return
	}

	saveToken(token)

	fyne.Do(func() {
		chat := newChatUI(ui.window, ui.logger, discordSession, discordState)
		chat.start()
	})
}

// fail reports an error and re-enables the visible login buttons so the user
// can retry.
func (ui *loginUI) fail(err error) {
	ui.logger.Printf("login failed: %v", err)
	ui.setStatus(fmt.Sprintf("Failed: %v", err))
	fyne.Do(func() {
		ui.connectButton.Enable()
		ui.submitCodeButton.Enable()
	})
}

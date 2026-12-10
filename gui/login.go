package main

import (
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/layout"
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

// deleteSavedToken removes the saved token so the next start shows the
// login screen. A token that was never saved is not an error.
func deleteSavedToken() error {
	path, err := tokenStoragePath()
	if err != nil {
		return err
	}

	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}

	return nil
}

// loginUI is the sign-in screen shown before a session exists.
type loginUI struct {
	window           fyne.Window
	logger           *log.Logger
	tokenEntry       *widget.Entry
	emailEntry       *widget.Entry
	passwordEntry    *widget.Entry
	codeEntry        *widget.Entry
	statusLabel      *widget.Label
	connectButton    *widget.Button
	tokenButton      *widget.Button
	submitCodeButton *widget.Button
	mfaTicket        string

	// QR login tab: the code, its status and a cancel for the attempt.
	qrImage            *canvas.Image
	qrStatus           *widget.Label
	qrRefresh          *widget.Button
	qrCancel           context.CancelFunc
	qrGeneration       int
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
	ui.tokenEntry.SetPlaceHolder("Token")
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
	ui.connectButton.Importance = widget.HighImportance
	ui.tokenButton = widget.NewButton("Connect", ui.onConnectToken)
	ui.tokenButton.Importance = widget.HighImportance
	ui.submitCodeButton = widget.NewButton("Submit", ui.onSubmitCode)
	ui.passwordEntry.OnSubmitted = func(string) { ui.onConnect() }
	ui.tokenEntry.OnSubmitted = func(string) { ui.onConnectToken() }

	tabs := container.NewAppTabs(
		container.NewTabItem("QR", ui.qrTab()),
		container.NewTabItem("Password", newMinSizeWrap(container.NewVBox(ui.emailEntry, ui.passwordEntry, ui.connectButton), fyne.NewSize(loginFormWidth, 0))),
		container.NewTabItem("Token", newMinSizeWrap(container.NewVBox(ui.tokenEntry, ui.tokenButton), fyne.NewSize(loginFormWidth, 0))),
	)
	tabs.OnSelected = func(tab *container.TabItem) {
		// Only the QR tab holds a live gateway connection.
		if tab.Text == "QR" {
			ui.startQRLogin()
		} else {
			ui.stopQRLogin()
		}
	}

	form := container.NewVBox(
		widget.NewLabelWithStyle("Sign in to Discord", fyne.TextAlignCenter, fyne.TextStyle{}),
		tabs,
		ui.statusLabel,
	)

	window.SetContent(container.NewCenter(form))

	return ui
}

// loginFormWidth is the width of the sign-in form.
const loginFormWidth = 360

// qrCodeSize is the drawn size of the QR code, quiet zone included.
const qrCodeSize = 280

// qrTab builds the QR login tab: the code on a white quiet zone, a status
// line and a button to fetch a fresh code.
func (ui *loginUI) qrTab() fyne.CanvasObject {
	ui.qrImage = &canvas.Image{FillMode: canvas.ImageFillContain, ScaleMode: canvas.ImageScalePixels}

	quietZone := canvas.NewRectangle(color.White)
	code := container.NewStack(quietZone, container.New(layout.NewCustomPaddedLayout(16, 16, 16, 16), ui.qrImage))

	ui.qrStatus = widget.NewLabel("")
	ui.qrStatus.Wrapping = fyne.TextWrapWord
	ui.qrStatus.Alignment = fyne.TextAlignCenter

	ui.qrRefresh = widget.NewButton("New code", ui.startQRLogin)
	ui.qrRefresh.Hide()

	return newMinSizeWrap(
		container.NewVBox(container.NewCenter(newFixedSizeBox(code, fyne.NewSize(qrCodeSize, qrCodeSize))), ui.qrStatus, ui.qrRefresh),
		fyne.NewSize(loginFormWidth, qrCodeSize+96),
	)
}

// startQRLogin begins a fresh QR login, replacing any running attempt.
// Must run on the UI thread.
func (ui *loginUI) startQRLogin() {
	ui.stopQRLogin()

	ui.qrGeneration++
	generation := ui.qrGeneration

	ctx, cancel := context.WithCancel(context.Background())
	ui.qrCancel = cancel

	ui.qrImage.Image = nil
	ui.qrImage.Refresh()
	ui.qrRefresh.Hide()

	// Each callback checks the generation so a replaced attempt cannot
	// draw over the current one.
	current := func(apply func()) {
		fyne.Do(func() {
			if generation == ui.qrGeneration {
				apply()
			}
		})
	}

	events := qrLoginEvents{
		onQRCode: func(code image.Image) {
			current(func() {
				ui.qrImage.Image = code
				ui.qrImage.Refresh()
			})
		},
		onStatus: func(status string) {
			current(func() { ui.qrStatus.SetText(status) })
		},
	}

	go func() {
		token, err := ui.runQRLoginUntilApproved(ctx, events)
		if errors.Is(err, context.Canceled) {
			return
		}

		if err != nil {
			ui.logger.Printf("qr login: %v", err)
			current(func() {
				ui.qrStatus.SetText(err.Error())
				ui.qrRefresh.Show()
			})

			return
		}

		current(func() { ui.qrStatus.SetText("Connecting…") })

		if err := ui.connectAndShowChat(token); err != nil {
			ui.logger.Printf("qr login: connect: %v", err)
			current(func() {
				ui.qrStatus.SetText(fmt.Sprintf("Failed: %v", err))
				ui.qrRefresh.Show()
			})
		}
	}()
}

// qrRefreshDelay spaces automatic code refreshes so a server that keeps
// closing at once cannot make us reconnect in a tight loop.
const qrRefreshDelay = time.Second

// runQRLoginUntilApproved repeats QR login attempts while codes expire or
// are canceled on the phone, so the tab always shows a scannable code
// without a click. Other errors and ctx cancellation end it.
func (ui *loginUI) runQRLoginUntilApproved(ctx context.Context, events qrLoginEvents) (string, error) {
	for {
		token, err := runQRLogin(ctx, events)
		if !errors.Is(err, errQRExpired) && !errors.Is(err, errQRCanceled) {
			return token, err
		}

		if errors.Is(err, errQRCanceled) {
			events.onStatus("Login canceled on your phone. Fetching a new code…")
		} else {
			events.onStatus("Code expired. Fetching a new one…")
		}

		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(qrRefreshDelay):
		}
	}
}

// stopQRLogin cancels a running QR login attempt. Must run on the UI thread.
func (ui *loginUI) stopQRLogin() {
	if ui.qrCancel != nil {
		ui.qrCancel()
		ui.qrCancel = nil
	}
}

// onConnectToken connects with the token typed on the Token tab.
func (ui *loginUI) onConnectToken() {
	token := strings.TrimSpace(ui.tokenEntry.Text)
	if token == "" {
		ui.setStatus("Paste a token first.")

		return
	}

	ui.tokenButton.Disable()
	ui.setStatus("Connecting...")

	go ui.openSession(token)
}

// setStatus updates the status label from any goroutine.
func (ui *loginUI) setStatus(text string) {
	fyne.Do(func() {
		ui.statusLabel.SetText(text)
	})
}

// onConnect starts the login attempt in the background.
func (ui *loginUI) onConnect() {
	token := ""
	email := strings.TrimSpace(ui.emailEntry.Text)
	password := ui.passwordEntry.Text

	if email == "" || password == "" {
		ui.setStatus("Enter both email and password.")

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

	go func() {
		err := ui.connectAndShowChat(token)
		if err == nil {
			return
		}

		// A saved token can be revoked (e.g. logged out elsewhere); offer
		// a live QR code instead of leaving an empty tab.
		ui.fail(err)
		fyne.Do(ui.startQRLogin)
	}()
}

// openSession establishes the gateway session and swaps in the chat window,
// reporting failures on the login form.
func (ui *loginUI) openSession(token string) {
	if err := ui.connectAndShowChat(token); err != nil {
		ui.fail(err)
	}
}

// connectAndShowChat connects with token, saves it, and replaces the login
// screen with the chat UI. Runs off the UI thread.
func (ui *loginUI) connectAndShowChat(token string) error {
	discordSession, discordState, err := connect(token)
	if err != nil {
		return err
	}

	saveToken(token)

	fyne.Do(func() {
		ui.stopQRLogin()

		chat := newChatUI(ui.window, ui.logger, discordSession, discordState)
		chat.start()
	})

	return nil
}

// fail reports an error and re-enables the visible login buttons so the user
// can retry.
func (ui *loginUI) fail(err error) {
	ui.logger.Printf("login failed: %v", err)
	ui.setStatus(fmt.Sprintf("Failed: %v", err))
	fyne.Do(func() {
		ui.connectButton.Enable()
		ui.tokenButton.Enable()
		ui.submitCodeButton.Enable()
	})
}

package main

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"net"
	"strings"
	"sync"
	"time"

	"github.com/ayn2op/arikawa/v3/utils/httputil"
	"github.com/gorilla/websocket"
	"github.com/skip2/go-qrcode"

	clientgateway "github.com/ayn2op/discordo/internal/gateway"
	discohttp "github.com/ayn2op/discordo/internal/http"
)

// remoteAuthGatewayURL is Discord's QR ("remote auth") login gateway. The
// protocol mirrors discordo's internal/ui/login/qr.
const remoteAuthGatewayURL = "wss://remote-auth-gateway.discord.gg/?v=2"

// errQRCanceled reports that the login was canceled on the phone.
var errQRCanceled = errors.New("login canceled on mobile")

// errQRExpired reports that the shown code timed out. Both this and
// errQRCanceled are routine: the caller just shows a fresh code.
var errQRExpired = errors.New("QR code expired")

// remoteAuthExpiryGrace is added to the server's timeout_ms before we stop
// waiting on our own, in case the server never closes the socket.
const remoteAuthExpiryGrace = 10 * time.Second

// qrLoginEvents receives progress from runQRLogin. Callbacks run on the
// login goroutine.
type qrLoginEvents struct {
	onQRCode func(code image.Image)
	onStatus func(status string)
}

// remoteAuthMessage is any message from the remote auth gateway.
type remoteAuthMessage struct {
	Op                   string `json:"op"`
	HeartbeatInterval    int    `json:"heartbeat_interval"`
	TimeoutMS            int    `json:"timeout_ms"`
	EncryptedNonce       string `json:"encrypted_nonce"`
	Fingerprint          string `json:"fingerprint"`
	EncryptedUserPayload string `json:"encrypted_user_payload"`
	Ticket               string `json:"ticket"`
}

// runQRLogin runs one QR login attempt and returns the account token once
// the user approves it on their phone. Canceling ctx closes the connection.
// The QR code expires after a few minutes (hello's timeout_ms); the gateway
// then closes and errQRExpired is returned so the caller can show a fresh
// code.
func runQRLogin(ctx context.Context, events qrLoginEvents) (string, error) {
	events.onStatus("Connecting…")

	headers := discohttp.Headers()
	headers.Set("User-Agent", discohttp.BrowserUserAgent())

	dialer := clientgateway.NewDialer()
	conn, _, err := dialer.DialContext(ctx, remoteAuthGatewayURL, headers)
	if err != nil {
		return "", fmt.Errorf("connect to QR login: %w", err)
	}

	var writeMutex sync.Mutex
	writeJSON := func(value any) error {
		writeMutex.Lock()
		defer writeMutex.Unlock()

		return conn.WriteJSON(value)
	}

	done := make(chan struct{})
	defer close(done)

	// Closing the socket unblocks ReadMessage on cancellation.
	go func() {
		select {
		case <-ctx.Done():
		case <-done:
		}

		_ = conn.Close()
	}()

	privateKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		return "", err
	}

	var fingerprint string
	heartbeatStarted := false

	for {
		_, data, err := conn.ReadMessage()
		if err != nil {
			if ctx.Err() != nil {
				return "", ctx.Err()
			}

			// Once a code was shown, the server closing the socket (or our
			// own expiry deadline passing) means the code timed out. Before
			// that, a close is a real failure worth reporting.
			if fingerprint != "" && remoteAuthClosedOrTimedOut(err) {
				return "", errQRExpired
			}

			return "", fmt.Errorf("QR login connection: %w", err)
		}

		message, err := decodeRemoteAuthMessage(data)
		if err != nil {
			return "", err
		}

		switch message.Op {
		case "hello":
			if !heartbeatStarted {
				heartbeatStarted = true
				go remoteAuthHeartbeat(time.Duration(message.HeartbeatInterval)*time.Millisecond, writeJSON, done)
			}

			if message.TimeoutMS > 0 {
				deadline := time.Now().Add(time.Duration(message.TimeoutMS)*time.Millisecond + remoteAuthExpiryGrace)
				_ = conn.SetReadDeadline(deadline)
			}

			publicKey, err := x509.MarshalPKIXPublicKey(privateKey.Public())
			if err != nil {
				return "", err
			}

			if err := writeJSON(map[string]string{"op": "init", "encoded_public_key": base64.StdEncoding.EncodeToString(publicKey)}); err != nil {
				return "", err
			}

		case "nonce_proof":
			nonce, err := decryptBase64(privateKey, message.EncryptedNonce)
			if err != nil {
				return "", fmt.Errorf("decrypt nonce: %w", err)
			}

			if err := writeJSON(map[string]string{"op": "nonce_proof", "nonce": encodeNonceProof(nonce)}); err != nil {
				return "", err
			}

		case "pending_remote_init":
			fingerprint = message.Fingerprint

			code, err := qrcode.New(remoteAuthQRContent(fingerprint), qrcode.Low)
			if err != nil {
				return "", err
			}

			code.DisableBorder = true
			events.onQRCode(code.Image(-1))
			events.onStatus("Scan this with the Discord mobile app to log in instantly.")

		case "pending_ticket":
			// The user payload only feeds a friendlier status line; a bad
			// one must not abort a login the phone is about to approve.
			status := "Check your phone!"
			if payload, err := decryptBase64(privateKey, message.EncryptedUserPayload); err == nil {
				if name, err := parseRemoteAuthUser(payload); err == nil {
					status += " Logging in as " + name
				}
			}

			events.onStatus(status)

		case "pending_login":
			events.onStatus("Authenticating…")

			return exchangeRemoteAuthTicket(fingerprint, privateKey, message.Ticket)

		case "cancel":
			return "", errQRCanceled
		}
	}
}

// decodeRemoteAuthMessage parses one gateway message. Ops this client does
// not act on (heartbeat_ack, ...) decode fine and are ignored by the caller.
func decodeRemoteAuthMessage(data []byte) (remoteAuthMessage, error) {
	var message remoteAuthMessage
	if err := json.Unmarshal(data, &message); err != nil {
		return remoteAuthMessage{}, fmt.Errorf("decode QR login message: %w", err)
	}

	return message, nil
}

// remoteAuthClosedOrTimedOut reports whether a read error is the socket
// being closed by the server or our read deadline expiring.
func remoteAuthClosedOrTimedOut(err error) bool {
	if closeError := (*websocket.CloseError)(nil); errors.As(err, &closeError) {
		return true
	}

	var netError net.Error

	return errors.As(err, &netError) && netError.Timeout()
}

// remoteAuthQRContent is the URL the mobile app expects in the QR code.
func remoteAuthQRContent(fingerprint string) string {
	return "https://discord.com/ra/" + fingerprint
}

// encodeNonceProof encodes the decrypted nonce the way the gateway checks
// it: unpadded base64url, unlike the padded std base64 it sends.
func encodeNonceProof(nonce []byte) string {
	return base64.RawURLEncoding.EncodeToString(nonce)
}

// parseRemoteAuthUser turns the decrypted user payload
// "id:discriminator:avatar:username" into a display name: the username,
// plus "#discriminator" for legacy accounts.
func parseRemoteAuthUser(payload []byte) (string, error) {
	// SplitN keeps any colon in the last field (the username) intact.
	parts := strings.SplitN(string(payload), ":", 4)
	if len(parts) != 4 || parts[3] == "" {
		return "", errors.New("invalid user payload")
	}

	name := parts[3]
	if discriminator := parts[1]; discriminator != "" && discriminator != "0" && discriminator != "0000" {
		name += "#" + discriminator
	}

	return name, nil
}

// remoteAuthHeartbeat keeps the remote auth connection alive until done.
func remoteAuthHeartbeat(interval time.Duration, writeJSON func(any) error, done <-chan struct{}) {
	if interval <= 0 {
		return
	}

	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	for {
		select {
		case <-done:
			return
		case <-ticker.C:
			if writeJSON(map[string]string{"op": "heartbeat"}) != nil {
				return
			}
		}
	}
}

// exchangeRemoteAuthTicket trades the approved ticket for the encrypted
// account token and decrypts it.
func exchangeRemoteAuthTicket(fingerprint string, privateKey *rsa.PrivateKey, ticket string) (string, error) {
	headers := discohttp.Headers()
	headers.Set("Referer", "https://discord.com/login")
	if fingerprint != "" {
		headers.Set("X-Fingerprint", fingerprint)
	}

	client := discohttp.NewClient("")
	client.OnRequest = append(client.OnRequest, httputil.WithHeaders(headers))

	encryptedToken, err := client.ExchangeRemoteAuthTicket(ticket)
	if err != nil {
		return "", fmt.Errorf("exchange login ticket: %w", err)
	}

	token, err := decryptBase64(privateKey, encryptedToken)
	if err != nil {
		return "", err
	}

	return string(token), nil
}

// decryptBase64 decodes and RSA-OAEP decrypts a gateway payload.
func decryptBase64(privateKey *rsa.PrivateKey, encoded string) ([]byte, error) {
	decoded, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return nil, err
	}

	return rsa.DecryptOAEP(sha256.New(), nil, privateKey, decoded, nil)
}

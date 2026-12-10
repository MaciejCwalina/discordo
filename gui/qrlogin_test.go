package main

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"testing"

	"github.com/gorilla/websocket"
)

// encryptForTest RSA-OAEP encrypts plaintext for privateKey and base64
// encodes it, the way the remote auth gateway sends nonces, user payloads
// and tokens.
func encryptForTest(t *testing.T, privateKey *rsa.PrivateKey, plaintext []byte) string {
	t.Helper()

	ciphertext, err := rsa.EncryptOAEP(sha256.New(), rand.Reader, &privateKey.PublicKey, plaintext, nil)
	if err != nil {
		t.Fatalf("encrypt: %v", err)
	}

	return base64.StdEncoding.EncodeToString(ciphertext)
}

// TestDecryptBase64RoundTrip checks the nonce, payload and token decoding
// path against a locally generated key.
func TestDecryptBase64RoundTrip(t *testing.T) {
	privateKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}

	nonce := []byte{0x00, 0xff, 0x10, 0x20, 0xfe, 0x7f}
	decrypted, err := decryptBase64(privateKey, encryptForTest(t, privateKey, nonce))
	if err != nil {
		t.Fatalf("decryptBase64: %v", err)
	}

	if string(decrypted) != string(nonce) {
		t.Fatalf("decrypted %x, want %x", decrypted, nonce)
	}

	// The proof is unpadded base64url, not the std base64 it arrived in.
	if got, want := encodeNonceProof(decrypted), "AP8QIP5_"; got != want {
		t.Fatalf("encodeNonceProof = %q, want %q", got, want)
	}

	if _, err := decryptBase64(privateKey, "not base64!"); err == nil {
		t.Fatal("decryptBase64 accepted invalid base64")
	}

	otherKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}

	if _, err := decryptBase64(otherKey, encryptForTest(t, privateKey, nonce)); err == nil {
		t.Fatal("decryptBase64 decrypted with the wrong key")
	}
}

// TestParseRemoteAuthUser checks the "id:discriminator:avatar:username"
// payload in its legacy and pomelo forms.
func TestParseRemoteAuthUser(t *testing.T) {
	cases := []struct {
		payload string
		want    string
		wantErr bool
	}{
		{"123456789:0:abcdef:alice", "alice", false},
		{"123456789:0042:abcdef:bob", "bob#0042", false},
		{"123456789:0000:abcdef:carol", "carol", false},
		{"123456789:0::dave", "dave", false},
		{"123456789:0:abcdef:odd:name", "odd:name", false},
		{"123456789:0:abcdef", "", true},
		{"123456789:0:abcdef:", "", true},
		{"", "", true},
	}

	for _, testCase := range cases {
		got, err := parseRemoteAuthUser([]byte(testCase.payload))
		if testCase.wantErr {
			if err == nil {
				t.Errorf("%q: expected an error, got %q", testCase.payload, got)
			}

			continue
		}

		if err != nil || got != testCase.want {
			t.Errorf("%q: got %q, %v; want %q", testCase.payload, got, err, testCase.want)
		}
	}
}

// TestDecryptedUserPayload runs the full pending_ticket path: decrypt then
// parse.
func TestDecryptedUserPayload(t *testing.T) {
	privateKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}

	encrypted := encryptForTest(t, privateKey, []byte("80351110224678912:0:0123456789abcdef:erin"))

	payload, err := decryptBase64(privateKey, encrypted)
	if err != nil {
		t.Fatalf("decryptBase64: %v", err)
	}

	name, err := parseRemoteAuthUser(payload)
	if err != nil || name != "erin" {
		t.Fatalf("got %q, %v; want erin", name, err)
	}
}

// TestDecodeRemoteAuthMessage checks every op the login reacts to.
func TestDecodeRemoteAuthMessage(t *testing.T) {
	hello, err := decodeRemoteAuthMessage([]byte(`{"op":"hello","heartbeat_interval":41250,"timeout_ms":120000}`))
	if err != nil || hello.Op != "hello" || hello.HeartbeatInterval != 41250 || hello.TimeoutMS != 120000 {
		t.Fatalf("hello = %+v, %v", hello, err)
	}

	nonce, err := decodeRemoteAuthMessage([]byte(`{"op":"nonce_proof","encrypted_nonce":"abc="}`))
	if err != nil || nonce.EncryptedNonce != "abc=" {
		t.Fatalf("nonce_proof = %+v, %v", nonce, err)
	}

	init, err := decodeRemoteAuthMessage([]byte(`{"op":"pending_remote_init","fingerprint":"fp123"}`))
	if err != nil || init.Fingerprint != "fp123" {
		t.Fatalf("pending_remote_init = %+v, %v", init, err)
	}

	if got := remoteAuthQRContent(init.Fingerprint); got != "https://discord.com/ra/fp123" {
		t.Fatalf("remoteAuthQRContent = %q", got)
	}

	ticket, err := decodeRemoteAuthMessage([]byte(`{"op":"pending_ticket","encrypted_user_payload":"xyz"}`))
	if err != nil || ticket.EncryptedUserPayload != "xyz" {
		t.Fatalf("pending_ticket = %+v, %v", ticket, err)
	}

	login, err := decodeRemoteAuthMessage([]byte(`{"op":"pending_login","ticket":"t1"}`))
	if err != nil || login.Ticket != "t1" {
		t.Fatalf("pending_login = %+v, %v", login, err)
	}

	if ack, err := decodeRemoteAuthMessage([]byte(`{"op":"heartbeat_ack"}`)); err != nil || ack.Op != "heartbeat_ack" {
		t.Fatalf("heartbeat_ack = %+v, %v", ack, err)
	}

	if _, err := decodeRemoteAuthMessage([]byte(`{"op":`)); err == nil {
		t.Fatal("decodeRemoteAuthMessage accepted truncated JSON")
	}
}

// timeoutError is a net.Error reporting a timeout, like an expired read
// deadline.
type timeoutError struct{}

// Error describes the fake timeout.
func (timeoutError) Error() string { return "i/o timeout" }

// Timeout marks the error as a timeout.
func (timeoutError) Timeout() bool { return true }

// Temporary satisfies net.Error.
func (timeoutError) Temporary() bool { return true }

// TestRemoteAuthClosedOrTimedOut checks which read errors count as the
// code expiring.
func TestRemoteAuthClosedOrTimedOut(t *testing.T) {
	if !remoteAuthClosedOrTimedOut(&websocket.CloseError{Code: 1000}) {
		t.Error("close frame not treated as expiry")
	}

	if !remoteAuthClosedOrTimedOut(timeoutError{}) {
		t.Error("read deadline not treated as expiry")
	}

	if remoteAuthClosedOrTimedOut(errors.New("connection reset")) {
		t.Error("generic error treated as expiry")
	}
}

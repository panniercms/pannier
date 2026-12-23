// Package receiver verifies the requests Pannier's webhooks send (ADR 0045),
// for a receiver written in Go. It imports the standard library only, so a
// receiver can use it without the rest of Pannier:
//
//	func handle(w http.ResponseWriter, r *http.Request) {
//		body, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
//		if err != nil {
//			http.Error(w, "unreadable", http.StatusBadRequest)
//			return
//		}
//		if err := receiver.Verify(os.Getenv("PANNIER_WEBHOOK_SECRET"), r.Header, body, time.Now()); err != nil {
//			http.Error(w, "bad signature", http.StatusUnauthorized)
//			return
//		}
//		// Skip the request if its webhook-id was handled in the last five
//		// minutes, then act on body.
//	}
//
// Pannier signs with Standard Webhooks v1
// (https://github.com/standard-webhooks/standard-webhooks): the
// webhook-signature header is "v1," followed by the base64 of HMAC-SHA256
// over webhook-id + "." + webhook-timestamp + "." + the body's exact bytes,
// with the secret's bytes as the key. During a secret's rotation the
// header carries two signatures separated by a space. Any Standard
// Webhooks library verifies Pannier's requests too.
package receiver

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// The headers of a request.
const (
	// HeaderID is the message's ID, the same on every retry and on a
	// redelivery: deduplicate on it.
	HeaderID = "webhook-id"
	// HeaderTimestamp is when this attempt was signed, in Unix seconds.
	HeaderTimestamp = "webhook-timestamp"
	// HeaderSignature holds one signature, or two during a rotation.
	HeaderSignature = "webhook-signature"
	// HeaderEvent is the event's type, such as "record.published".
	HeaderEvent = "Pannier-Event"
	// HeaderWebhook is the ID of the webhook that sent the request.
	HeaderWebhook = "Pannier-Webhook"
	// HeaderAttempt counts the attempts at this message from 1.
	HeaderAttempt = "Pannier-Attempt"
)

// SecretPrefix starts every secret Pannier shows.
const SecretPrefix = "whsec_"

// SecretBytes is how many random bytes a secret has.
const SecretBytes = 32

// Tolerance is how far a request's timestamp may be from the receiver's
// clock, either way, before Verify refuses it.
const Tolerance = 5 * time.Minute

// The errors of Verify.
var (
	ErrSecret    = errors.New("webhook: the secret is not a whsec_ secret")
	ErrTimestamp = errors.New("webhook: the webhook-timestamp header is missing or not a number")
	ErrTooOld    = errors.New("webhook: the timestamp is outside the five-minute window")
	ErrSignature = errors.New("webhook: no valid signature")
)

// Verify checks a request's signature with secret ("whsec_…"): its
// timestamp must be within Tolerance of now and one of its v1 signatures
// must match body, which must be the exact bytes received, read before any
// JSON parsing. It returns nil for a genuine request. A receiver should
// also refuse a webhook-id it handled in the last five minutes.
func Verify(secret string, h http.Header, body []byte, now time.Time) error {
	key, err := decodeSecret(secret)
	if err != nil {
		return err
	}
	id, ts := h.Get(HeaderID), h.Get(HeaderTimestamp)
	sec, err := strconv.ParseInt(ts, 10, 64)
	if err != nil {
		return ErrTimestamp
	}
	if d := now.Sub(time.Unix(sec, 0)); d > Tolerance || d < -Tolerance {
		return ErrTooOld
	}
	want := mac(key, id, ts, body)
	for _, sig := range strings.Fields(h.Get(HeaderSignature)) {
		version, value, ok := strings.Cut(sig, ",")
		if !ok || version != "v1" {
			continue
		}
		got, err := base64.StdEncoding.DecodeString(value)
		if err == nil && hmac.Equal(got, want) {
			return nil
		}
	}
	return ErrSignature
}

// Sign returns the webhook-signature header's value for a message signed
// with each of secrets, the current one first: "v1,<base64>", separated by
// spaces. Pannier signs with it; tests of a receiver may too.
func Sign(secrets []string, id string, timestamp int64, body []byte) (string, error) {
	ts := strconv.FormatInt(timestamp, 10)
	parts := make([]string, 0, len(secrets))
	for _, s := range secrets {
		key, err := decodeSecret(s)
		if err != nil {
			return "", err
		}
		parts = append(parts, "v1,"+base64.StdEncoding.EncodeToString(mac(key, id, ts, body)))
	}
	return strings.Join(parts, " "), nil
}

// NewSecret returns a new random secret, "whsec_" and the base64 of
// SecretBytes bytes from crypto/rand.
func NewSecret() string {
	b := make([]byte, SecretBytes)
	_, _ = rand.Read(b) // crypto/rand.Read never fails (Go 1.24).
	return SecretPrefix + base64.StdEncoding.EncodeToString(b)
}

// CheckSecret reports whether secret is one a webhook may sign with:
// "whsec_" and the base64 of 24 to 64 bytes, as Standard Webhooks asks.
// NewSecret makes one.
func CheckSecret(secret string) error {
	if !strings.HasPrefix(secret, SecretPrefix) {
		return ErrSecret
	}
	key, err := decodeSecret(secret)
	if err != nil || len(key) < 24 || len(key) > 64 {
		return ErrSecret
	}
	return nil
}

func decodeSecret(secret string) ([]byte, error) {
	key, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(secret, SecretPrefix))
	if err != nil || len(key) == 0 {
		return nil, ErrSecret
	}
	return key, nil
}

func mac(key []byte, id, ts string, body []byte) []byte {
	m := hmac.New(sha256.New, key)
	m.Write([]byte(id + "." + ts + "."))
	m.Write(body)
	return m.Sum(nil)
}

// Package mailer holds the mail transports Pannier ships (ADR 0035): types
// that satisfy Laravel Go's mail.Transport and nothing else. Laravel Go
// builds and checks every message; a transport only delivers it.
//
// SMTP sends through any mail server, on the standard library's net/smtp.
// An application may use it on its own, without Pannier's admin, in
// laravel.Options.Mailers:
//
//	Mailers: map[string]mail.Transport{
//		"smtp": &mailer.SMTP{
//			Host: env.String("MAIL_HOST", ""), Port: 587,
//			Encryption: mailer.StartTLS,
//			Username:   env.String("MAIL_USERNAME", ""),
//			Password:   mailer.NewSecret(env.String("MAIL_PASSWORD", "")),
//		},
//	},
//
// The package imports nothing of Pannier's, so it can be used without it.
package mailer

import (
	"errors"
	"fmt"
	"io"
	"log/slog"
)

// hidden is what a secret prints as, everywhere.
const hidden = "[hidden]"

// ErrSecretEncoding is returned when something tries to encode a Secret as
// JSON or text, so a secret cannot reach a response, a log line or a page
// by accident.
var ErrSecretEncoding = errors.New("mailer: a secret cannot be encoded; read it with Reveal where it is used")

// Secret holds a password or an API key. It prints as "[hidden]" with
// every fmt verb and in slog, and refuses to be encoded as JSON or text, so
// it cannot leak into a log, an error, a version or an Inertia prop by
// accident. Reveal returns the value for the one place that sends it.
type Secret struct {
	value string
}

// NewSecret wraps a password or an API key.
func NewSecret(value string) Secret { return Secret{value: value} }

// Reveal returns the secret's value. Call it only where the value is sent
// to the mail server or provider.
func (s Secret) Reveal() string { return s.value }

// IsSet reports whether the secret holds a value.
func (s Secret) IsSet() bool { return s.value != "" }

// String returns "[hidden]".
func (s Secret) String() string { return hidden }

// GoString returns "[hidden]", for %#v.
func (s Secret) GoString() string { return hidden }

// Format writes "[hidden]" for every verb, so %x or %q cannot print the
// value either.
func (s Secret) Format(f fmt.State, _ rune) { _, _ = io.WriteString(f, hidden) }

// LogValue keeps the secret out of structured logs.
func (s Secret) LogValue() slog.Value { return slog.StringValue(hidden) }

// MarshalJSON refuses, with ErrSecretEncoding.
func (Secret) MarshalJSON() ([]byte, error) { return nil, ErrSecretEncoding }

// MarshalText refuses, with ErrSecretEncoding.
func (Secret) MarshalText() ([]byte, error) { return nil, ErrSecretEncoding }

// scrubbed returns err with the secret and its base64 forms removed from
// its text, for errors that may quote a request, such as an HTTP client's.
func (s Secret) scrubbed(err error) error {
	if err == nil || s.value == "" {
		return err
	}
	text := scrubber("", s.value)(err.Error())
	if text == err.Error() {
		return err
	}
	return errors.New(text)
}

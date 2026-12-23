// Package mailer holds the mail transports Pannier ships: SMTP, Postmark and
// Mailgun, for laravel.Options.Mailers. Each satisfies Laravel Go's
// mail.Transport and works without Pannier's admin:
//
//	Mailers: map[string]mail.Transport{
//		"smtp": &mailer.SMTP{
//			Host: env.String("MAIL_HOST", ""), Port: 587,
//			Encryption: mailer.StartTLS,
//			Username:   env.String("MAIL_USERNAME", ""),
//			Password:   mailer.NewSecret(env.String("MAIL_PASSWORD", "")),
//		},
//	},
package mailer

import (
	"go.laravel.com/mail"

	"github.com/panniercms/pannier/internal/mailer"
)

// SMTPError is what SMTP returns when a send fails. It carries the
// server's reply when there was one, with any secret removed.
type SMTPError = mailer.SMTPError

// Logger is an email log that transports report to: Pannier registers one
// (ADR 0035, section 5). Send logs the email as connection and calls send
// to deliver it, or holds it back over the site's sending cap.
type Logger = mailer.Logger

// Mailgun sends email through Mailgun's API (ADR 0035, section 1), as the
// full message Laravel Go built. The region is a choice, not a URL: the
// endpoints are fixed in code. Its errors are mail.RejectedError, so 4xx
// answers other than 408, 409 and 429 fail at once and the rest are tried
// again.
type Mailgun = mailer.Mailgun

// Postmark sends email through Postmark's API (ADR 0035, section 1), with
// a server token. The endpoint is fixed in code: the admin never takes a
// URL for it. Its errors are mail.RejectedError, so 4xx answers other than
// 408, 409 and 429 fail at once and the rest are tried again.
type Postmark = mailer.Postmark

// Secret holds a password or an API key. It prints as "[hidden]" with
// every fmt verb and in slog, and refuses to be encoded as JSON or text, so
// it cannot leak into a log, an error, a version or an Inertia prop by
// accident. Reveal returns the value for the one place that sends it.
type Secret = mailer.Secret

// Encryption is how SMTP protects the connection.
type Encryption = mailer.Encryption

// Auth is how SMTP signs in.
type Auth = mailer.Auth

// SMTP is a mail.Transport that sends each email over its own connection
// to an SMTP server. The message is Laravel Go's (email.MIME); SMTP writes
// it after DATA. The envelope sender is the From address, and the envelope
// recipients are To, Cc and Bcc.
type SMTP = mailer.SMTP

// Mailgun's regions.
const (
	MailgunUS = mailer.MailgunUS
	MailgunEU = mailer.MailgunEU
)

// The encryptions. There is no opportunistic TLS: StartTLS means TLS or no
// mail, so a server (or someone on the path) that drops the STARTTLS offer
// cannot make Pannier send a password in the clear.
const (
	// StartTLS connects in plain text and upgrades with STARTTLS, usually
	// on port 587. A server that does not offer it is refused.
	StartTLS = mailer.StartTLS
	// TLS speaks TLS from the first byte, usually on port 465.
	TLS = mailer.TLS
	// NoEncryption sends in plain text, for a relay on the same machine
	// or network, usually on port 25. SMTP then refuses to send a password
	// unless the host is a loopback address.
	NoEncryption = mailer.NoEncryption
)

// The sign-in mechanisms.
const (
	// AuthAuto chooses among the mechanisms the server offers: PLAIN, then
	// LOGIN, then CRAM-MD5 over an encrypted connection (where the password
	// is protected anyway and PLAIN is the standard), and CRAM-MD5 first
	// over a plain one, since it does not send the password. Without a
	// username it does not sign in.
	AuthAuto    = mailer.AuthAuto
	AuthPlain   = mailer.AuthPlain
	AuthLogin   = mailer.AuthLogin
	AuthCRAMMD5 = mailer.AuthCRAMMD5
	AuthNone    = mailer.AuthNone
)

// Logged wraps any transport so its emails appear in Pannier's email log
// as "mailer:" and name, with the site's sending cap applied.
func Logged(name string, t mail.Transport) mail.Transport {
	return mailer.Logged(name, t)
}

// NewSecret wraps a password or an API key.
func NewSecret(value string) mailer.Secret {
	return mailer.NewSecret(value)
}

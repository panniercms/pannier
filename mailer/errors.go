package mailer

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"net/textproto"
	"regexp"
	"strings"
)

// The stages of an SMTP conversation, in the order they happen. An
// SMTPError names the one that failed, and a Trace has a Step for each
// that was reached.
const (
	StageConnect = "connect"
	StageTLS     = "tls"
	StageAuth    = "auth"
	StageFrom    = "from"
	StageRcpt    = "rcpt"
	StageData    = "data"
)

// The kinds of SMTPError: why the conversation stopped.
const (
	// KindReply is a reply from the server that refused a command; Code,
	// Enhanced and Message hold it.
	KindReply = "reply"
	// KindTimeout is a server that did not answer in time.
	KindTimeout = "timeout"
	// KindUnreachable is a connection that was refused or could not be
	// made.
	KindUnreachable = "unreachable"
	// KindUnknownHost is a host name that does not resolve: no server goes
	// by that name.
	KindUnknownHost = "unknown_host"
	// KindCertificate is a certificate that is not valid for the host
	// name, has expired, or is not signed by a trusted authority.
	KindCertificate = "certificate"
	// KindHandshake is a TLS handshake that failed for another reason.
	KindHandshake = "handshake"
	// KindNoStartTLS is a server that does not offer STARTTLS, which the
	// starttls encryption requires.
	KindNoStartTLS = "no_starttls"
	// KindNotSMTP is a service that did not greet like a mail server; none
	// of its bytes are kept.
	KindNotSMTP = "not_smtp"
	// KindPlainText is a password Pannier refused to send over a connection
	// that is not encrypted to a host that is not on this machine.
	KindPlainText = "plain_text"
	// KindNoMechanism is a server that offers no sign-in method Pannier
	// knows, or not the one chosen.
	KindNoMechanism = "no_mechanism"
	// KindTooLarge is a message larger than the server's SIZE.
	KindTooLarge = "too_large"
	// KindRecipients is an email that some recipients refused while others
	// accepted it; it went to the ones who accepted.
	KindRecipients = "recipients"
	// KindAddress is an address the guard refused before connecting
	// (private, loopback, link-local or cloud metadata).
	KindAddress = "address"
	// KindConfig is a setting that is missing or wrong, such as no host.
	KindConfig = "config"
)

// SMTPError is what SMTP returns when a send fails. It carries the
// server's reply when there was one, with any secret removed.
//
// Permanent reports whether sending again cannot help, so Laravel Go's
// queue fails the job at once: a 5xx reply, a certificate that is not
// valid, a server without STARTTLS, a refused setting. 4xx replies,
// timeouts and refused connections are temporary.
type SMTPError struct {
	// Stage is connect, tls, auth, from, rcpt or data.
	Stage string
	// Kind says why it stopped (KindReply, KindTimeout, …).
	Kind string
	// Code is the reply code, such as 535, or 0 without a reply.
	Code int
	// Enhanced is the enhanced status code, such as 5.7.8, when the reply
	// has one.
	Enhanced string
	// Message is the reply's text, or a description, secrets removed.
	Message string
	// Refused lists the recipients the server refused, for KindRecipients
	// and a rcpt failure.
	Refused []string

	permanent bool
	err       error
}

// Error describes the failure, such as "smtp: auth: 535 5.7.8
// Authentication failed".
func (e *SMTPError) Error() string {
	var b strings.Builder
	b.WriteString("smtp: ")
	b.WriteString(e.Stage)
	b.WriteString(": ")
	if e.Code != 0 {
		fmt.Fprintf(&b, "%d ", e.Code)
		if e.Enhanced != "" {
			b.WriteString(e.Enhanced + " ")
		}
	}
	b.WriteString(e.Message)
	if len(e.Refused) > 0 && e.Kind == KindRecipients {
		b.WriteString(" (refused: " + strings.Join(e.Refused, ", ") + ")")
	}
	return b.String()
}

// Permanent reports whether sending again cannot help.
func (e *SMTPError) Permanent() bool { return e.permanent }

// Unwrap returns the underlying network or TLS error, if any.
func (e *SMTPError) Unwrap() error { return e.err }

var enhancedCode = regexp.MustCompile(`^([245]\.\d{1,3}\.\d{1,3})\s+`)

// replyError turns a reply that refused a command into an SMTPError.
func replyError(stage string, code int, msg string, scrub func(string) string) *SMTPError {
	msg = scrub(strings.Join(strings.Fields(strings.ReplaceAll(msg, "\n", " ")), " "))
	e := &SMTPError{Stage: stage, Kind: KindReply, Code: code, Message: msg, permanent: code >= 500}
	if m := enhancedCode.FindStringSubmatch(msg); m != nil {
		e.Enhanced = m[1]
		e.Message = strings.TrimSpace(msg[len(m[0]):])
	}
	return e
}

// classify turns what net/smtp, net or crypto/tls returned into an
// SMTPError for the stage.
func classify(stage string, err error, scrub func(string) string) *SMTPError {
	if err == nil {
		return nil
	}
	var already *SMTPError
	if errors.As(err, &already) {
		return already
	}
	var reply *textproto.Error
	if errors.As(err, &reply) {
		return replyError(stage, reply.Code, reply.Msg, scrub)
	}
	if certificateError(err) {
		return &SMTPError{Stage: StageTLS, Kind: KindCertificate, Message: scrub(err.Error()), permanent: true, err: err}
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return &SMTPError{Stage: stage, Kind: KindTimeout, Message: "the server did not answer in time", err: err}
	}
	var dnsErr *net.DNSError
	if errors.As(err, &dnsErr) && dnsErr.IsNotFound {
		return &SMTPError{Stage: stage, Kind: KindUnknownHost, Message: scrub(err.Error()), permanent: true, err: err}
	}
	var opErr *net.OpError
	if errors.As(err, &dnsErr) || (errors.As(err, &opErr) && opErr.Op == "dial") {
		return &SMTPError{Stage: stage, Kind: KindUnreachable, Message: scrub(err.Error()), err: err}
	}
	var alert tls.AlertError
	var recordErr tls.RecordHeaderError
	if stage == StageTLS || errors.As(err, &alert) || errors.As(err, &recordErr) {
		return &SMTPError{Stage: StageTLS, Kind: KindHandshake, Message: scrub(err.Error()), err: err}
	}
	return &SMTPError{Stage: stage, Kind: KindUnreachable, Message: scrub(err.Error()), err: err}
}

// certificateError reports whether err says the server's certificate is
// not valid.
func certificateError(err error) bool {
	var verify *tls.CertificateVerificationError
	var hostname x509.HostnameError
	var authority x509.UnknownAuthorityError
	var invalid x509.CertificateInvalidError
	return errors.As(err, &verify) || errors.As(err, &hostname) || errors.As(err, &authority) || errors.As(err, &invalid)
}

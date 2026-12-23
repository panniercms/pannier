package mailer

import (
	"context"
	"crypto/hmac"
	"crypto/md5"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"net/smtp"
	"net/textproto"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/mail"
)

// Encryption is how SMTP protects the connection.
type Encryption string

// The encryptions. There is no opportunistic TLS: StartTLS means TLS or no
// mail, so a server (or someone on the path) that drops the STARTTLS offer
// cannot make Pannier send a password in the clear.
const (
	// StartTLS connects in plain text and upgrades with STARTTLS, usually
	// on port 587. A server that does not offer it is refused.
	StartTLS Encryption = "starttls"
	// TLS speaks TLS from the first byte, usually on port 465.
	TLS Encryption = "tls"
	// NoEncryption sends in plain text, for a relay on the same machine
	// or network, usually on port 25. SMTP then refuses to send a password
	// unless the host is a loopback address.
	NoEncryption Encryption = "none"
)

// Encryptions lists the encryptions, the default first.
var Encryptions = []Encryption{StartTLS, TLS, NoEncryption}

// DefaultPort is the usual port for an encryption: 587, 465 or 25.
func (e Encryption) DefaultPort() int {
	switch e {
	case TLS:
		return 465
	case NoEncryption:
		return 25
	}
	return 587
}

// Valid reports whether e is one of the encryptions.
func (e Encryption) Valid() bool { return slices.Contains(Encryptions, e) }

// Auth is how SMTP signs in.
type Auth string

// The sign-in mechanisms.
const (
	// AuthAuto chooses among the mechanisms the server offers: PLAIN, then
	// LOGIN, then CRAM-MD5 over an encrypted connection (where the password
	// is protected anyway and PLAIN is the standard), and CRAM-MD5 first
	// over a plain one, since it does not send the password. Without a
	// username it does not sign in.
	AuthAuto    Auth = "auto"
	AuthPlain   Auth = "plain"
	AuthLogin   Auth = "login"
	AuthCRAMMD5 Auth = "cram-md5"
	AuthNone    Auth = "none"
)

// Auths lists the sign-in mechanisms, the default first.
var Auths = []Auth{AuthAuto, AuthPlain, AuthLogin, AuthCRAMMD5, AuthNone}

// Valid reports whether a is one of the mechanisms.
func (a Auth) Valid() bool { return slices.Contains(Auths, a) }

// The default timeouts.
const (
	DefaultConnectTimeout = 10 * time.Second
	DefaultReplyTimeout   = 30 * time.Second
	DefaultTimeout        = 2 * time.Minute
)

// SMTP is a mail.Transport that sends each email over its own connection
// to an SMTP server. The message is Laravel Go's (email.MIME); SMTP writes
// it after DATA. The envelope sender is the From address, and the envelope
// recipients are To, Cc and Bcc.
//
// Certificates are always checked against Host, with Go's defaults for TLS
// versions and ciphers; there is no switch to skip that. A server with a
// private certificate authority is trusted through RootCAs.
type SMTP struct {
	// Host is the server's name or address.
	Host string
	// Port defaults to the encryption's usual port.
	Port int
	// Encryption defaults to StartTLS.
	Encryption Encryption
	// Auth defaults to AuthAuto.
	Auth     Auth
	Username string
	Password Secret
	// HELO is the name Pannier gives in EHLO; empty is "localhost".
	HELO string
	// RootCAs are the certificate authorities trusted for the server's
	// certificate; nil uses the system's. See LoadCAFile.
	RootCAs *x509.CertPool
	// PublicOnly refuses loopback, private and link-local addresses, after
	// the host name is resolved. Cloud metadata addresses are refused
	// always. Pannier sets it for hosts typed in the admin (ADR 0035).
	PublicOnly bool
	// ConnectTimeout, ReplyTimeout and Timeout default to 10 seconds to
	// connect, 30 seconds for each reply, and 2 minutes for the whole
	// conversation. The context's deadline, if sooner, wins.
	ConnectTimeout, ReplyTimeout, Timeout time.Duration
}

// LoadCAFile reads PEM certificates from path (MAIL_CA_FILE) and returns
// the system's certificate authorities with them added.
func LoadCAFile(path string) (*x509.CertPool, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("mailer: read the certificate authority file: %w", err)
	}
	pool, err := x509.SystemCertPool()
	if err != nil || pool == nil {
		pool = x509.NewCertPool()
	}
	if !pool.AppendCertsFromPEM(data) {
		return nil, fmt.Errorf("mailer: %s holds no PEM certificate", path)
	}
	return pool, nil
}

// Send delivers email. Errors are *SMTPError, whose Permanent method tells
// Laravel Go's queue whether to try again.
func (s *SMTP) Send(ctx context.Context, email *mail.Email) error {
	return SendTrace(ctx, s, email, nil)
}

// SendTrace is Send that records each step and the conversation in trace,
// which may be nil.
func SendTrace(ctx context.Context, s *SMTP, email *mail.Email, trace *Trace) (err error) {
	scrub := scrubber(s.Username, s.Password.Reveal())
	fail := func(stage string, cause error) error {
		e := classify(stage, cause, scrub)
		trace.step(Step{Stage: e.Stage, Err: e})
		return e
	}
	if strings.TrimSpace(s.Host) == "" {
		return fail(StageConnect, &SMTPError{Stage: StageConnect, Kind: KindConfig, Message: "no host is set", permanent: true})
	}
	encryption := s.Encryption
	if encryption == "" {
		encryption = StartTLS
	}
	if !encryption.Valid() {
		return fail(StageConnect, &SMTPError{Stage: StageConnect, Kind: KindConfig, Message: fmt.Sprintf("%q is not an encryption; use starttls, tls or none", encryption), permanent: true})
	}
	port := s.Port
	if port == 0 {
		port = encryption.DefaultPort()
	}
	auth := s.Auth
	if auth == "" {
		auth = AuthAuto
	}
	if !auth.Valid() {
		return fail(StageAuth, &SMTPError{Stage: StageAuth, Kind: KindConfig, Message: fmt.Sprintf("%q is not a sign-in mechanism", auth), permanent: true})
	}
	helo := s.HELO
	if helo == "" {
		helo = "localhost"
	}

	// The message first, so an attachment that cannot be read fails
	// before a connection is opened.
	message, err := email.MIME(ctx)
	if err != nil {
		return err
	}
	var recipients []string
	for _, list := range [][]mail.Address{email.To, email.CC, email.BCC} {
		for _, a := range list {
			recipients = append(recipients, a.Email)
		}
	}

	timeout := cmpDuration(s.Timeout, DefaultTimeout)
	end := time.Now().Add(timeout)
	if d, ok := ctx.Deadline(); ok && d.Before(end) {
		end = d
	}
	dialCtx, cancelDial := context.WithDeadline(ctx, end)
	defer cancelDial()
	address := net.JoinHostPort(s.Host, strconv.Itoa(port))
	raw, err := dial(dialCtx, address, cmpDuration(s.ConnectTimeout, DefaultConnectTimeout), s.PublicOnly)
	if err != nil {
		return fail(StageConnect, err)
	}
	conn := &timedConn{Conn: raw, reply: cmpDuration(s.ReplyTimeout, DefaultReplyTimeout), end: end}
	stop := context.AfterFunc(ctx, conn.cancel)
	defer stop()
	defer func() { _ = raw.Close() }()
	trace.step(Step{Stage: StageConnect, OK: true, Host: s.Host, Address: raw.RemoteAddr().String()})

	tlsConfig := &tls.Config{ServerName: s.Host, RootCAs: s.RootCAs}
	var plain net.Conn = conn
	encrypted := false
	if encryption == TLS {
		tc := tls.Client(conn, tlsConfig)
		if err := tc.HandshakeContext(dialCtx); err != nil {
			return fail(StageTLS, err)
		}
		trace.step(tlsStep(tc))
		plain, encrypted = tc, true
	}

	rec := &recorder{Conn: plain, trace: trace, scrub: scrub}
	c, err := smtp.NewClient(rec, s.Host)
	if err != nil {
		var proto textproto.ProtocolError
		var reply *textproto.Error
		if errors.As(err, &proto) || (!errors.As(err, &reply) && !isNetError(err)) {
			trace.forgetServer()
			return fail(StageConnect, &SMTPError{Stage: StageConnect, Kind: KindNotSMTP, Message: "this address did not answer like a mail server", permanent: true})
		}
		return fail(StageConnect, err)
	}
	if err := c.Hello(helo); err != nil {
		return fail(StageConnect, err)
	}

	if encryption == StartTLS {
		if ok, _ := c.Extension("STARTTLS"); !ok {
			return fail(StageTLS, &SMTPError{Stage: StageTLS, Kind: KindNoStartTLS, Message: "the server does not offer STARTTLS on this port", permanent: true})
		}
		// net/smtp's own StartTLS would hide the rest of the conversation
		// from the recorder, so Pannier sends the command itself, then
		// starts a new client on the encrypted connection. Anything the
		// server sent before the handshake is dropped with the old client.
		id, err := c.Text.Cmd("STARTTLS")
		if err != nil {
			return fail(StageTLS, err)
		}
		c.Text.StartResponse(id)
		_, _, err = c.Text.ReadResponse(220)
		c.Text.EndResponse(id)
		if err != nil {
			return fail(StageTLS, err)
		}
		tc := tls.Client(conn, tlsConfig)
		if err := tc.HandshakeContext(dialCtx); err != nil {
			return fail(StageTLS, err)
		}
		trace.step(tlsStep(tc))
		encrypted = true
		rec = &recorder{Conn: tc, trace: trace, scrub: scrub}
		c, err = smtp.NewClient(&greeting{Conn: rec, pending: []byte("220 TLS\r\n")}, s.Host)
		if err != nil {
			return fail(StageTLS, err)
		}
		if err := c.Hello(helo); err != nil {
			return fail(StageTLS, err)
		}
	}

	if auth != AuthNone && s.Username != "" {
		if !encrypted && !isLoopback(s.Host) {
			return fail(StageAuth, &SMTPError{Stage: StageAuth, Kind: KindPlainText,
				Message: "the connection is not encrypted, so the password is not sent to a host that is not on this machine", permanent: true})
		}
		offered, params := c.Extension("AUTH")
		var mechanisms []string
		if offered {
			mechanisms = strings.Fields(strings.ToUpper(params))
		}
		mechanism, a := chooseAuth(auth, mechanisms, encrypted, s.Username, s.Password.Reveal())
		if a == nil {
			msg := "the server offers no sign-in method Pannier knows"
			if !offered {
				msg = "the server does not offer to sign in"
			} else if auth != AuthAuto {
				msg = "the server does not offer " + strings.ToUpper(string(auth))
			}
			return fail(StageAuth, &SMTPError{Stage: StageAuth, Kind: KindNoMechanism, Message: msg, permanent: true})
		}
		rec.hide.Store(true)
		err := c.Auth(a)
		rec.hide.Store(false)
		if err != nil {
			return fail(StageAuth, err)
		}
		trace.step(Step{Stage: StageAuth, OK: true, Mechanism: mechanism, Username: s.Username})
	}

	if ok, param := c.Extension("SIZE"); ok {
		if limit, err := strconv.Atoi(strings.TrimSpace(param)); err == nil && limit > 0 && len(message) > limit {
			return fail(StageFrom, &SMTPError{Stage: StageFrom, Kind: KindTooLarge,
				Message: fmt.Sprintf("the message is %d bytes and the server accepts at most %d", len(message), limit), permanent: true})
		}
	}

	if err := c.Mail(email.From.Email); err != nil {
		return fail(StageFrom, err)
	}
	trace.step(Step{Stage: StageFrom, OK: true})

	var accepted, refused []string
	var firstRefusal *SMTPError
	allPermanent := true
	for _, to := range recipients {
		if err := c.Rcpt(to); err != nil {
			e := classify(StageRcpt, err, scrub)
			if e.Kind != KindReply {
				return fail(StageRcpt, e)
			}
			refused = append(refused, to)
			if firstRefusal == nil {
				firstRefusal = e
			}
			allPermanent = allPermanent && e.permanent
			continue
		}
		accepted = append(accepted, to)
	}
	if len(accepted) == 0 {
		firstRefusal.Refused = refused
		firstRefusal.permanent = allPermanent
		return fail(StageRcpt, firstRefusal)
	}
	trace.step(Step{Stage: StageRcpt, OK: len(refused) == 0, Accepted: accepted, Refused: refused})

	w, err := c.Data()
	if err != nil {
		return fail(StageData, err)
	}
	rec.mute.Store(true)
	_, werr := w.Write(message)
	if werr == nil {
		werr = w.Close()
	}
	rec.mute.Store(false)
	trace.line(true, fmt.Sprintf("[the message, %d bytes]", len(message)))
	if werr != nil {
		return fail(StageData, werr)
	}
	trace.step(Step{Stage: StageData, OK: true, Size: len(message)})
	_ = c.Quit()

	if len(refused) > 0 {
		// It went to the others; sending again would send it twice.
		e := &SMTPError{Stage: StageRcpt, Kind: KindRecipients, Code: firstRefusal.Code, Enhanced: firstRefusal.Enhanced,
			Message: firstRefusal.Message, Refused: refused, permanent: true}
		return e
	}
	return nil
}

func cmpDuration(d, fallback time.Duration) time.Duration {
	if d > 0 {
		return d
	}
	return fallback
}

func isNetError(err error) bool {
	var netErr net.Error
	return errors.As(err, &netErr)
}

func tlsStep(tc *tls.Conn) Step {
	state := tc.ConnectionState()
	step := Step{Stage: StageTLS, OK: true, TLSVersion: tls.VersionName(state.Version)}
	if len(state.PeerCertificates) > 0 {
		step.CertExpires = state.PeerCertificates[0].NotAfter
	}
	return step
}

// chooseAuth picks the mechanism to sign in with, or returns nil when the
// server offers none that fits.
func chooseAuth(auth Auth, offered []string, encrypted bool, username, password string) (string, smtp.Auth) {
	order := []Auth{AuthPlain, AuthLogin, AuthCRAMMD5}
	if !encrypted {
		order = []Auth{AuthCRAMMD5, AuthPlain, AuthLogin}
	}
	if auth != AuthAuto {
		order = []Auth{auth}
	}
	for _, a := range order {
		name := strings.ToUpper(string(a))
		if !slices.Contains(offered, name) {
			continue
		}
		switch a {
		case AuthPlain:
			return name, plainAuth{username, password}
		case AuthLogin:
			return name, &loginAuth{username: username, password: password}
		case AuthCRAMMD5:
			return name, cramAuth{username, password}
		}
	}
	return "", nil
}

// plainAuth is PLAIN (RFC 4616). SendTrace has already refused to sign in
// over a plain connection to a remote host, so it does not check again.
type plainAuth struct{ username, password string }

func (a plainAuth) Start(*smtp.ServerInfo) (string, []byte, error) {
	return "PLAIN", []byte("\x00" + a.username + "\x00" + a.password), nil
}

func (a plainAuth) Next(_ []byte, more bool) ([]byte, error) {
	if more {
		return nil, errors.New("unexpected server challenge")
	}
	return nil, nil
}

// loginAuth is LOGIN, which Microsoft 365 and many hosts offer instead of
// PLAIN: the server asks for the username and then the password.
type loginAuth struct {
	username, password string
	asked              int
}

func (a *loginAuth) Start(*smtp.ServerInfo) (string, []byte, error) {
	return "LOGIN", nil, nil
}

func (a *loginAuth) Next(fromServer []byte, more bool) ([]byte, error) {
	if !more {
		return nil, nil
	}
	a.asked++
	prompt := strings.ToLower(strings.TrimSpace(string(fromServer)))
	switch {
	case strings.HasPrefix(prompt, "username"):
		return []byte(a.username), nil
	case strings.HasPrefix(prompt, "password"):
		return []byte(a.password), nil
	case a.asked == 1:
		return []byte(a.username), nil
	case a.asked == 2:
		return []byte(a.password), nil
	}
	return nil, errors.New("unexpected server challenge")
}

// cramAuth is CRAM-MD5 (RFC 2195), as net/smtp's CRAMMD5Auth.
type cramAuth struct{ username, secret string }

func (a cramAuth) Start(*smtp.ServerInfo) (string, []byte, error) {
	return "CRAM-MD5", nil, nil
}

func (a cramAuth) Next(fromServer []byte, more bool) ([]byte, error) {
	if !more {
		return nil, nil
	}
	d := hmac.New(md5.New, []byte(a.secret))
	d.Write(fromServer)
	return fmt.Appendf(nil, "%s %x", a.username, d.Sum(nil)), nil
}

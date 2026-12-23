package mailer

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"net"
	"net/netip"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/panniercms/pannier/internal/netguard"
)

// Trace records what happened during one send, for the admin's test email
// and pannier:mail test. It is shown, never stored.
type Trace struct {
	// Steps has one entry per stage reached, in order; the last one failed
	// when the send failed.
	Steps []Step
	// Conversation is what Pannier and the server wrote, with every
	// credential replaced by [hidden], the secret and its base64 form
	// removed from the server's replies, and the message itself left out.
	Conversation []Line

	mu sync.Mutex
}

// Step is one stage of a send and its outcome.
type Step struct {
	// Stage is connect, tls, auth, from, rcpt or data.
	Stage string
	OK    bool
	// Host and Address are the host name typed and the address connected
	// to (connect).
	Host    string
	Address string
	// TLSVersion, such as "TLS 1.3", and the certificate's expiry (tls).
	TLSVersion  string
	CertExpires time.Time
	// Mechanism and Username of the sign-in (auth).
	Mechanism string
	Username  string
	// Accepted and Refused recipients (rcpt), and the message's size in
	// bytes (data).
	Accepted []string
	Refused  []string
	Size     int
	// Err is why the stage failed.
	Err *SMTPError
}

// Line is one line of the conversation.
type Line struct {
	// Client is true for what Pannier wrote, false for the server's reply.
	Client bool
	Text   string
}

// maxLines and maxLineLength keep a talkative server from filling memory.
const (
	maxLines      = 200
	maxLineLength = 500
)

func (t *Trace) step(s Step) {
	if t == nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.Steps = append(t.Steps, s)
}

func (t *Trace) line(client bool, text string) {
	if t == nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if len(t.Conversation) >= maxLines {
		return
	}
	if len(text) > maxLineLength {
		text = text[:maxLineLength] + "…"
	}
	t.Conversation = append(t.Conversation, Line{Client: client, Text: text})
}

// forgetServer drops what the server wrote, for a service that did not
// answer like a mail server.
func (t *Trace) forgetServer() {
	if t == nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	kept := t.Conversation[:0]
	for _, l := range t.Conversation {
		if l.Client {
			kept = append(kept, l)
		}
	}
	t.Conversation = kept
}

// scrubber removes the password and its base64 forms from text a server
// wrote. Servers sometimes echo what they received.
func scrubber(username, password string) func(string) string {
	var hide []string
	if password != "" {
		hide = append(hide,
			base64.StdEncoding.EncodeToString([]byte("\x00"+username+"\x00"+password)),
			base64.StdEncoding.EncodeToString([]byte(password)),
			base64.RawStdEncoding.EncodeToString([]byte(password)),
			password,
		)
	}
	return func(s string) string {
		for _, h := range hide {
			if h != "" {
				s = strings.ReplaceAll(s, h, hidden)
			}
		}
		return s
	}
}

// recorder writes a connection's lines to a Trace. While hide is set (the
// sign-in), Pannier's lines are replaced by [hidden], keeping the AUTH
// command's mechanism; while mute is set (the message), they are left out.
type recorder struct {
	net.Conn
	trace      *Trace
	scrub      func(string) string
	hide, mute atomic.Bool
	in, out    []byte
}

func (r *recorder) Read(p []byte) (int, error) {
	n, err := r.Conn.Read(p)
	if n > 0 && r.trace != nil {
		r.in = r.feed(r.in, p[:n], false)
	}
	return n, err
}

func (r *recorder) Write(p []byte) (int, error) {
	if r.trace != nil && !r.mute.Load() {
		r.out = r.feed(r.out, p, true)
	}
	return r.Conn.Write(p)
}

func (r *recorder) feed(buf, p []byte, client bool) []byte {
	buf = append(buf, p...)
	for {
		i := bytes.IndexByte(buf, '\n')
		if i < 0 {
			if len(buf) > 4*maxLineLength {
				buf = buf[:0]
			}
			return buf
		}
		text := strings.TrimRight(string(buf[:i]), "\r")
		buf = buf[i+1:]
		if client {
			if r.hide.Load() {
				text = hiddenCommand(text)
			}
		} else {
			text = r.scrub(text)
		}
		r.trace.line(client, text)
	}
}

// hiddenCommand is what the conversation shows of a line Pannier wrote while
// signing in: "AUTH PLAIN [hidden]", or "[hidden]".
func hiddenCommand(line string) string {
	if line == "*" || strings.EqualFold(line, "QUIT") {
		// Cancelling the sign-in, and leaving after a refusal.
		return line
	}
	fields := strings.Fields(line)
	if len(fields) >= 2 && strings.EqualFold(fields[0], "AUTH") {
		if len(fields) > 2 {
			return fields[0] + " " + fields[1] + " " + hidden
		}
		return fields[0] + " " + fields[1]
	}
	return hidden
}

// timedConn gives each read and write a deadline: reply after now, but
// never after end, and at once after cancel.
type timedConn struct {
	net.Conn
	reply     time.Duration
	end       time.Time
	cancelled atomic.Bool
}

func (c *timedConn) deadline() time.Time {
	if c.cancelled.Load() {
		return time.Unix(1, 0)
	}
	d := time.Now().Add(c.reply)
	if d.After(c.end) {
		d = c.end
	}
	return d
}

func (c *timedConn) Read(p []byte) (int, error) {
	_ = c.SetReadDeadline(c.deadline())
	if c.cancelled.Load() {
		_ = c.SetReadDeadline(time.Unix(1, 0))
	}
	return c.Conn.Read(p)
}

func (c *timedConn) Write(p []byte) (int, error) {
	_ = c.SetWriteDeadline(c.deadline())
	if c.cancelled.Load() {
		_ = c.SetWriteDeadline(time.Unix(1, 0))
	}
	return c.Conn.Write(p)
}

// cancel ends every read and write now; the send's context calls it.
func (c *timedConn) cancel() {
	c.cancelled.Store(true)
	_ = c.SetDeadline(time.Unix(1, 0))
}

// guard returns the dialer's Control function, which checks the address
// after the host name was resolved, so DNS rebinding cannot get past it
// (internal/netguard, shared with webhooks). Cloud metadata, unspecified
// and multicast addresses are always refused; with publicOnly, so are
// loopback, private (RFC 1918, unique local), link-local and shared
// addresses.
func guard(publicOnly bool) func(network, address string, _ syscall.RawConn) error {
	check := netguard.Control(!publicOnly)
	return func(network, address string, c syscall.RawConn) error {
		err := check(network, address, c)
		var refused *netguard.Error
		if errors.As(err, &refused) {
			return &SMTPError{Stage: StageConnect, Kind: KindAddress, Message: refused.Error(), permanent: true}
		}
		return err
	}
}

// isLoopback reports whether host names this machine: "localhost" or a
// loopback address.
func isLoopback(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	addr, err := netip.ParseAddr(host)
	return err == nil && addr.IsLoopback()
}

// greeting lets net/smtp start a client on a connection that has already
// been greeted, after STARTTLS: it reads a made-up 220 before the server's
// bytes. The made-up line is not recorded.
type greeting struct {
	net.Conn
	pending []byte
}

func (g *greeting) Read(p []byte) (int, error) {
	if len(g.pending) > 0 {
		n := copy(p, g.pending)
		g.pending = g.pending[n:]
		return n, nil
	}
	return g.Conn.Read(p)
}

// dial connects to address with the guard and the connect timeout.
func dial(ctx context.Context, address string, timeout time.Duration, publicOnly bool) (net.Conn, error) {
	d := net.Dialer{Timeout: timeout, Control: guard(publicOnly)}
	return d.DialContext(ctx, "tcp", address)
}

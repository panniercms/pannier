package webhooks

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/panniercms/pannier/internal/netguard"
	"github.com/panniercms/pannier/webhooks/receiver"
)

// The failure codes of an attempt (ADR 0045, section 5).
const (
	ErrTimeout   = "timeout"
	ErrRefused   = "refused"
	ErrDNS       = "dns"
	ErrTLS       = "tls"
	ErrRedirect  = "redirect"
	Err4xx       = "status_4xx"
	Err5xx       = "status_5xx"
	ErrTooLarge  = "too_large"
	ErrBlocked   = "blocked_address"
	ErrSecret    = "secret_unreadable"
	ErrOther     = "other"
	ErrPaused    = "paused"
	ErrNoBody    = "no_body"
	ErrSignature = "signature"
)

// Defaults of the sender.
const (
	DefaultTimeout     = 10 * time.Second
	MaxTimeout         = 30 * time.Second
	ConnectTimeout     = 5 * time.Second
	DefaultMaxBodySize = 256 << 10
	// ResponseRead is how much of a response is read before the
	// connection is closed, and ResponseKept how much the log keeps.
	ResponseRead = 64 << 10
	ResponseKept = 1 << 10
)

// Sender sends webhooks' requests.
type Sender struct {
	// AllowPrivate is PANNIER_WEBHOOKS_PRIVATE_HOSTS=allow: private and
	// loopback addresses, and http:// URLs, for local development.
	AllowPrivate bool
	// Proxy sends every request through an egress proxy, which then owns
	// the address policy (PANNIER_WEBHOOKS_PROXY).
	Proxy *url.URL
	// Timeout is the whole attempt's limit.
	Timeout time.Duration
	// UserAgent is "Pannier/<version>".
	UserAgent string
	// RootCAs replaces the system's certificate authorities, for tests
	// with an httptest TLS server.
	RootCAs *x509.CertPool

	clientOnce sync.Once
	client     *http.Client
}

// Request is one attempt to send.
type Request struct {
	URL       string
	MessageID string
	Event     string
	WebhookID string
	Attempt   int
	Body      []byte
	Secrets   []string
	Headers   map[string]string
}

// Result is how an attempt went.
type Result struct {
	// Status is the response's code, 0 without a response.
	Status int
	// Error is the failure's code, "" for a 2xx.
	Error string
	// Detail adds a few words: a redirect's Location, the address
	// refused.
	Detail string
	// Response is the first 1 KB of the response's body, as text.
	Response   string
	Duration   time.Duration
	RetryAfter time.Duration
}

// OK reports a 2xx.
func (r Result) OK() bool { return r.Error == "" && r.Status >= 200 && r.Status < 300 }

// httpClient builds the client once: deliveries run in parallel.
func (s *Sender) httpClient() *http.Client {
	s.clientOnce.Do(s.buildClient)
	return s.client
}

func (s *Sender) buildClient() {
	dialer := &net.Dialer{Timeout: ConnectTimeout, Control: netguard.Control(s.AllowPrivate)}
	transport := &http.Transport{
		DialContext:           dialer.DialContext,
		TLSHandshakeTimeout:   ConnectTimeout,
		ResponseHeaderTimeout: s.timeout(),
		MaxIdleConnsPerHost:   2,
		IdleConnTimeout:       30 * time.Second,
		ForceAttemptHTTP2:     true,
	}
	if s.RootCAs != nil {
		transport.TLSClientConfig = &tls.Config{RootCAs: s.RootCAs, MinVersion: tls.VersionTLS12}
	}
	if s.Proxy != nil {
		// The proxy owns the address policy: Pannier dials only the proxy,
		// which the operator chose.
		transport.Proxy = http.ProxyURL(s.Proxy)
		transport.DialContext = (&net.Dialer{Timeout: ConnectTimeout}).DialContext
	}
	s.client = &http.Client{
		Transport: transport,
		Timeout:   s.timeout(),
		// Redirects are failures that show their Location.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

func (s *Sender) timeout() time.Duration {
	switch {
	case s.Timeout <= 0:
		return DefaultTimeout
	case s.Timeout > MaxTimeout:
		return MaxTimeout
	}
	return s.Timeout
}

// Reserved are the headers a custom header may not replace, by prefix.
var Reserved = []string{"webhook-", "pannier-", "host", "content-", "user-agent"}

// IsReserved reports whether a custom header's name is one Pannier sets.
func IsReserved(name string) bool {
	n := strings.ToLower(name)
	for _, r := range Reserved {
		if n == r || (strings.HasSuffix(r, "-") && strings.HasPrefix(n, r)) {
			return true
		}
	}
	return false
}

// CheckURL returns a failure code when u may not be a webhook's URL:
// "scheme" (not https, or not http with private hosts allowed),
// "credentials", "host" or "address" (a literal private or metadata
// address); "" when it may.
func CheckURL(raw string, allowPrivate bool) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" || u.Hostname() == "" {
		return "host"
	}
	switch {
	case u.Scheme == "https":
	case u.Scheme == "http" && allowPrivate:
	default:
		return "scheme"
	}
	if u.User != nil {
		return "credentials"
	}
	if u.Fragment != "" {
		return "fragment"
	}
	if ip := net.ParseIP(u.Hostname()); ip != nil {
		if addr, ok := netipFrom(ip); ok {
			if e := netguard.Check(addr, allowPrivate); e != nil {
				return "address"
			}
		}
	}
	if strings.EqualFold(u.Hostname(), "localhost") && !allowPrivate {
		return "address"
	}
	return ""
}

// Send makes one attempt, signed afresh at now.
func (s *Sender) Send(ctx context.Context, req Request, now time.Time) Result {
	started := time.Now()
	result := s.send(ctx, req, now)
	result.Duration = time.Since(started)
	return result
}

func (s *Sender) send(ctx context.Context, req Request, now time.Time) Result {
	if code := CheckURL(req.URL, s.AllowPrivate); code != "" {
		if code == "address" {
			return Result{Error: ErrBlocked, Detail: hostOf(req.URL)}
		}
		return Result{Error: ErrBlocked, Detail: code}
	}
	ts := now.Unix()
	sig, err := receiver.Sign(req.Secrets, req.MessageID, ts, req.Body)
	if err != nil {
		return Result{Error: ErrSecret}
	}
	ctx, cancel := context.WithTimeout(ctx, s.timeout())
	defer cancel()
	hr, err := http.NewRequestWithContext(ctx, http.MethodPost, req.URL, bytes.NewReader(req.Body))
	if err != nil {
		return Result{Error: ErrOther, Detail: "the URL cannot be requested"}
	}
	for name, value := range req.Headers {
		if !IsReserved(name) {
			hr.Header.Set(name, value)
		}
	}
	hr.Header.Set("Content-Type", "application/json")
	hr.Header.Set(receiver.HeaderID, req.MessageID)
	hr.Header.Set(receiver.HeaderTimestamp, strconv.FormatInt(ts, 10))
	hr.Header.Set(receiver.HeaderSignature, sig)
	hr.Header.Set(receiver.HeaderEvent, req.Event)
	hr.Header.Set(receiver.HeaderWebhook, req.WebhookID)
	hr.Header.Set(receiver.HeaderAttempt, strconv.Itoa(req.Attempt))
	hr.Header.Set("User-Agent", s.UserAgent)
	resp, err := s.httpClient().Do(hr)
	if err != nil {
		code, detail := classify(err)
		return Result{Error: code, Detail: detail}
	}
	defer func() { _ = resp.Body.Close() }()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, ResponseRead))
	r := Result{Status: resp.StatusCode, Response: excerpt(data)}
	switch {
	case resp.StatusCode >= 200 && resp.StatusCode < 300:
	case resp.StatusCode >= 300 && resp.StatusCode < 400:
		r.Error, r.Detail = ErrRedirect, clip(resp.Header.Get("Location"), 500)
	case resp.StatusCode >= 500:
		r.Error = Err5xx
	default:
		r.Error = Err4xx
	}
	if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode == http.StatusServiceUnavailable {
		if d, ok := retryAfter(resp.Header.Get("Retry-After"), now); ok {
			r.RetryAfter = min(d, MaxRetryAfter)
			r.Detail = "Retry-After: " + resp.Header.Get("Retry-After")
		}
	}
	return r
}

// classify turns a transport error into a failure code.
func classify(err error) (string, string) {
	var refused *netguard.Error
	if errors.As(err, &refused) {
		return ErrBlocked, refused.Address
	}
	var dnsErr *net.DNSError
	if errors.As(err, &dnsErr) {
		return ErrDNS, dnsErr.Name
	}
	var certErr *tls.CertificateVerificationError
	var unknownAuth x509.UnknownAuthorityError
	var hostErr x509.HostnameError
	var invalid x509.CertificateInvalidError
	var recordErr tls.RecordHeaderError
	if errors.As(err, &certErr) || errors.As(err, &unknownAuth) || errors.As(err, &hostErr) || errors.As(err, &invalid) || errors.As(err, &recordErr) {
		return ErrTLS, ""
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, os.ErrDeadlineExceeded) {
		return ErrTimeout, ""
	}
	var ne net.Error
	if errors.As(err, &ne) && ne.Timeout() {
		return ErrTimeout, ""
	}
	if errors.Is(err, syscall.ECONNREFUSED) || errors.Is(err, syscall.ECONNRESET) {
		return ErrRefused, ""
	}
	var opErr *net.OpError
	if errors.As(err, &opErr) && opErr.Op == "dial" {
		return ErrRefused, ""
	}
	if strings.Contains(err.Error(), "tls:") || strings.Contains(err.Error(), "x509:") {
		return ErrTLS, ""
	}
	return ErrOther, ""
}

// retryAfter reads a Retry-After header: seconds, or an HTTP date.
func retryAfter(v string, now time.Time) (time.Duration, bool) {
	v = strings.TrimSpace(v)
	if v == "" {
		return 0, false
	}
	if n, err := strconv.Atoi(v); err == nil && n >= 0 {
		return time.Duration(n) * time.Second, true
	}
	if t, err := http.ParseTime(v); err == nil {
		return max(0, t.Sub(now)), true
	}
	return 0, false
}

// excerpt is the first ResponseKept bytes of a response as text, with
// control characters other than newlines and tabs removed.
func excerpt(data []byte) string {
	if len(data) > ResponseKept {
		data = data[:ResponseKept]
	}
	s := strings.ToValidUTF8(string(data), "")
	for !utf8.ValidString(s) && s != "" {
		s = s[:len(s)-1]
	}
	return strings.Map(func(r rune) rune {
		if r == '\n' || r == '\t' {
			return r
		}
		if unicode.IsControl(r) || r == ' ' || r == ' ' || unicode.Is(unicode.Bidi_Control, r) {
			return -1
		}
		return r
	}, s)
}

func hostOf(raw string) string {
	if u, err := url.Parse(raw); err == nil {
		return u.Hostname()
	}
	return ""
}

// Describe says in English what a failure code means, for logs and the
// command line.
func Describe(code string, status int) string {
	switch code {
	case "":
		return fmt.Sprintf("delivered (%d)", status)
	case Err4xx, Err5xx:
		return fmt.Sprintf("the receiver answered %d", status)
	case ErrRedirect:
		return fmt.Sprintf("the receiver redirected (%d); update the URL", status)
	case ErrTimeout:
		return "the receiver did not answer in time"
	case ErrRefused:
		return "the connection was refused"
	case ErrDNS:
		return "the host name could not be resolved"
	case ErrTLS:
		return "the receiver's certificate could not be verified"
	case ErrBlocked:
		return "the address is private or local, which webhooks may not call"
	case ErrTooLarge:
		return "the message is too large to send"
	case ErrSecret:
		return "the URL, signing secret or headers cannot be read with this server's key"
	}
	return "the request failed"
}

func netipFrom(ip net.IP) (netip.Addr, bool) {
	return netip.AddrFromSlice(ip)
}

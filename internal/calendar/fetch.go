package calendar

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/panniercms/pannier/internal/netguard"
)

// Fetching an imported calendar goes through the same guard as webhooks
// (internal/netguard, checked at dial time after the name is resolved):
// never a cloud metadata, private or loopback address, never a redirect,
// https only, at most MaxBody bytes in at most Timeout. Nothing here can
// open the guard; tests give the Fetcher a client of their own.

const (
	// Timeout is a whole fetch's limit.
	Timeout = 20 * time.Second
	// MaxBody is how large a calendar may be.
	MaxBody = 2 << 20
)

// The failure codes of a fetch, which the admin words.
const (
	ErrScheme    = "scheme"
	ErrAddress   = "blocked_address"
	ErrRedirect  = "redirect"
	ErrStatus    = "status"
	ErrTooLarge  = "too_large"
	ErrTimeout   = "timeout"
	ErrNetwork   = "network"
	ErrNotICal   = "not_calendar"
	ErrTooMany   = "too_many"
	ErrUnreadURL = "url_unreadable"
	ErrDamaged   = "malformed"
	// ErrNotSaved is a calendar fetched and read whose copy could not be
	// stored: the last good copy is kept.
	ErrNotSaved = "not_saved"
)

// FetchError is a failed fetch: a code and a detail (the status, the
// scheme and host a redirect pointed to, the address refused). A detail
// never holds a path or a query, where booking sites put their tokens.
type FetchError struct {
	Code   string
	Detail string
}

func (e *FetchError) Error() string {
	if e.Detail == "" {
		return "calendar: fetch failed: " + e.Code
	}
	return "calendar: fetch failed: " + e.Code + ": " + e.Detail
}

// Fetcher fetches calendars.
type Fetcher struct {
	// UserAgent is "Pannier/<version>".
	UserAgent string
	// Client replaces the guarded client. Production code never sets it;
	// tests set it to reach an httptest server on loopback.
	Client *http.Client

	once    sync.Once
	guarded *http.Client
}

func (f *Fetcher) client() *http.Client {
	if f.Client != nil {
		return f.Client
	}
	f.once.Do(func() {
		dialer := &net.Dialer{Timeout: 5 * time.Second, Control: netguard.Control(false)}
		f.guarded = &http.Client{
			Transport: &http.Transport{
				DialContext:           dialer.DialContext,
				TLSHandshakeTimeout:   5 * time.Second,
				ResponseHeaderTimeout: Timeout,
				MaxIdleConnsPerHost:   2,
				IdleConnTimeout:       30 * time.Second,
				ForceAttemptHTTP2:     true,
				// The environment's proxy would own the address policy;
				// calendars are fetched directly, as webhooks are without
				// PANNIER_WEBHOOKS_PROXY.
				Proxy: nil,
			},
			Timeout: Timeout,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		}
	})
	return f.guarded
}

// Fetched is a calendar's body, or NotModified when the conditional
// request found it unchanged.
type Fetched struct {
	Body         []byte
	ETag         string
	LastModified string
	NotModified  bool
}

// Fetch gets raw, sending etag and lastModified for a conditional request.
func (f *Fetcher) Fetch(ctx context.Context, raw, etag, lastModified string) (Fetched, error) {
	u, code := NormalizeURL(raw)
	if code != "" {
		return Fetched{}, &FetchError{Code: code}
	}
	ctx, cancel := context.WithTimeout(ctx, Timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return Fetched{}, &FetchError{Code: ErrUnreadURL}
	}
	req.Header.Set("Accept", "text/calendar, */*;q=0.5")
	if f.UserAgent != "" {
		req.Header.Set("User-Agent", f.UserAgent)
	}
	if etag != "" {
		req.Header.Set("If-None-Match", etag)
	}
	if lastModified != "" {
		req.Header.Set("If-Modified-Since", lastModified)
	}
	res, err := f.client().Do(req)
	if err != nil {
		return Fetched{}, classify(err)
	}
	defer func() { _ = res.Body.Close() }()
	switch {
	case res.StatusCode == http.StatusNotModified:
		return Fetched{NotModified: true, ETag: etag, LastModified: lastModified}, nil
	case res.StatusCode >= 300 && res.StatusCode < 400:
		return Fetched{}, &FetchError{Code: ErrRedirect, Detail: originOf(u, res.Header.Get("Location"))}
	case res.StatusCode < 200 || res.StatusCode >= 300:
		return Fetched{}, &FetchError{Code: ErrStatus, Detail: fmt.Sprint(res.StatusCode)}
	}
	body, err := io.ReadAll(io.LimitReader(res.Body, MaxBody+1))
	if err != nil {
		return Fetched{}, classify(err)
	}
	if len(body) > MaxBody {
		return Fetched{}, &FetchError{Code: ErrTooLarge}
	}
	return Fetched{Body: body, ETag: validator(res.Header.Get("ETag"), maxETag), LastModified: validator(res.Header.Get("Last-Modified"), maxLastModified)}, nil
}

// The longest validators kept, as the imports table's columns hold them.
const (
	maxETag         = 255
	maxLastModified = 64
)

// validator returns a response's ETag or Last-Modified to send back, or ""
// for one too long to store or with anything but visible ASCII: a control
// character a header may not carry, or bytes PostgreSQL's text would
// refuse as not UTF-8. The next fetch is then a whole one.
func validator(v string, limit int) string {
	if len(v) > limit {
		return ""
	}
	for i := 0; i < len(v); i++ {
		if v[i] < 0x20 || v[i] > 0x7e {
			return ""
		}
	}
	return v
}

// maxDetail is the longest failure detail kept, as the imports table's
// column holds it.
const maxDetail = 255

// bounded cuts s to at most n bytes of valid UTF-8, never inside a
// character: invalid bytes are dropped, as PostgreSQL's text refuses them.
func bounded(s string, n int) string {
	s = strings.ToValidUTF8(s, "")
	if len(s) <= n {
		return s
	}
	cut := n
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut]
}

// originOf is where a redirect pointed, as scheme and host only, resolved
// against the address asked for: its path and query may hold a token.
func originOf(from, location string) string {
	base, err := url.Parse(from)
	if err != nil {
		return ""
	}
	to, err := base.Parse(strings.TrimSpace(location))
	if err != nil || to.Host == "" {
		return ""
	}
	return to.Scheme + "://" + to.Host
}

func classify(err error) *FetchError {
	var guard *netguard.Error
	if errors.As(err, &guard) {
		return &FetchError{Code: ErrAddress, Detail: guard.Address}
	}
	var ne net.Error
	if errors.Is(err, context.DeadlineExceeded) || (errors.As(err, &ne) && ne.Timeout()) {
		return &FetchError{Code: ErrTimeout}
	}
	return &FetchError{Code: ErrNetwork}
}

// NormalizeURL returns the address to fetch, with webcal:// read as
// https://, or a failure code: "scheme" for anything but https,
// "credentials" for a user in the address, "address" for a literal
// private or metadata address or localhost.
func NormalizeURL(raw string) (string, string) {
	raw = strings.TrimSpace(raw)
	if rest, ok := cutPrefixFold(raw, "webcal://"); ok {
		raw = "https://" + rest
	}
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" {
		return "", ErrUnreadURL
	}
	if !strings.EqualFold(u.Scheme, "https") {
		return "", ErrScheme
	}
	if u.User != nil {
		return "", "credentials"
	}
	if addr, err := netip.ParseAddr(u.Hostname()); err == nil && netguard.Check(addr, false) != nil {
		return "", ErrAddress
	}
	if strings.EqualFold(u.Hostname(), "localhost") || strings.HasSuffix(strings.ToLower(u.Hostname()), ".localhost") {
		return "", ErrAddress
	}
	u.Fragment = ""
	return u.String(), ""
}

func cutPrefixFold(s, prefix string) (string, bool) {
	if len(s) >= len(prefix) && strings.EqualFold(s[:len(prefix)], prefix) {
		return s[len(prefix):], true
	}
	return s, false
}

// MaskURL shows a calendar's address without its secret: booking sites
// put a token in the path or the query, which may be short, so only the
// scheme and host are shown, with "/…" when there is more.
func MaskURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return ""
	}
	out := u.Scheme + "://" + u.Host
	if (u.Path != "" && u.Path != "/") || u.RawQuery != "" {
		out += "/…"
	}
	return out
}

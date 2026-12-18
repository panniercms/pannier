package calendar

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func day(s string) time.Time {
	t, _ := time.Parse(time.DateOnly, s)
	return t
}

// A small feed, written whole: an all-day and a timed event, text that
// needs escaping, and a line long enough to fold inside a character.
func TestWriteFeed(t *testing.T) {
	stamp := time.Date(2026, 12, 1, 9, 30, 0, 0, time.UTC)
	got := Write(Feed{Name: "Bookings: Garden Room", Events: []Event{
		{UID: "a@bookings.pannier", Start: day("2026-12-19"), End: day("2026-12-21"), AllDay: true, Stamp: stamp,
			Summary: "BK-2026-0001", Description: "2 guests; late, arrival\nby train\\bus", Location: "Garden Room"},
		{UID: "b@bookings.pannier", Start: time.Date(2026, 12, 19, 14, 0, 0, 0, time.FixedZone("x", 2*3600)), End: time.Date(2026, 12, 19, 16, 0, 0, 0, time.UTC), Stamp: stamp,
			Summary: strings.Repeat("Ελληνικά ", 12)},
	}})
	want, err := os.ReadFile("testdata/feed.ics")
	if os.Getenv("UPDATE_GOLDEN") != "" {
		if err := os.WriteFile("testdata/feed.ics", got, 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(want) {
		t.Fatalf("feed differs from testdata/feed.ics (UPDATE_GOLDEN=1 to rewrite):\n%s", got)
	}
	for _, line := range strings.Split(strings.TrimSuffix(string(got), "\r\n"), "\r\n") {
		if len(line) > 75 {
			t.Fatalf("line longer than 75 octets: %q", line)
		}
		if !utf8.ValidString(line) {
			t.Fatalf("a fold split a character: %q", line)
		}
	}
	// It reads back: the parser and the writer agree.
	parsed, err := Parse(context.Background(), strings.NewReader(string(got)), time.UTC)
	if err != nil || len(parsed.Busy) != 2 {
		t.Fatalf("read back %+v, %v", parsed, err)
	}
	if !parsed.Busy[0].AllDay || !parsed.Busy[0].Start.Equal(day("2026-12-19")) || !parsed.Busy[1].Start.Equal(time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)) {
		t.Fatalf("read back %+v", parsed.Busy)
	}
}

func TestEscape(t *testing.T) {
	if got := Escape("a,b;c\\d\r\ne\x07"); got != `a\,b\;c\\d\ne` {
		t.Fatalf("escape %q", got)
	}
}

func TestParse(t *testing.T) {
	athens, _ := time.LoadLocation("Europe/Athens")
	body := "BEGIN:VCALENDAR\r\nVERSION:2.0\r\n" +
		// All-day, as booking sites write stays.
		"BEGIN:VEVENT\r\nUID:1\r\nDTSTART;VALUE=DATE:20261219\r\nDTEND;VALUE=DATE:20261221\r\nSUMMARY:Reserved\r\nEND:VEVENT\r\n" +
		// A time zone from Go's database, a folded line, and an alarm.
		"BEGIN:VEVENT\r\nUID:2\r\nDTSTART;TZID=\"Europe/London\":20260710T150000\r\nDTEND;TZID=Europe/London:2026071\r\n 0T170000\r\nBEGIN:VALARM\r\nTRIGGER:-PT15M\r\nEND:VALARM\r\nEND:VEVENT\r\n" +
		// UTC, with a duration.
		"BEGIN:VEVENT\r\nUID:3\r\nDTSTART:20261224T100000Z\r\nDURATION:PT1H30M\r\nEND:VEVENT\r\n" +
		// Floating: the site's zone.
		"BEGIN:VEVENT\r\nUID:4\r\nDTSTART:20261225T100000\r\nDTEND:20261225T110000\r\nEND:VEVENT\r\n" +
		// An all-day event without an end takes its day.
		"BEGIN:VEVENT\r\nUID:5\r\nDTSTART;VALUE=DATE:20261230\r\nEND:VEVENT\r\n" +
		// Left out: cancelled, free, repeating, unreadable, no time.
		"BEGIN:VEVENT\r\nUID:6\r\nSTATUS:CANCELLED\r\nDTSTART;VALUE=DATE:20261201\r\nDTEND;VALUE=DATE:20261202\r\nEND:VEVENT\r\n" +
		"BEGIN:VEVENT\r\nUID:7\r\nTRANSP:TRANSPARENT\r\nDTSTART;VALUE=DATE:20261201\r\nDTEND;VALUE=DATE:20261202\r\nEND:VEVENT\r\n" +
		"BEGIN:VEVENT\r\nUID:8\r\nDTSTART;VALUE=DATE:20261201\r\nDTEND;VALUE=DATE:20261202\r\nRRULE:FREQ=WEEKLY\r\nEND:VEVENT\r\n" +
		"BEGIN:VEVENT\r\nUID:9\r\nDTSTART:yesterday\r\nEND:VEVENT\r\n" +
		"BEGIN:VEVENT\r\nUID:10\r\nDTSTART:20261201T100000Z\r\nDTEND:20261201T100000Z\r\nEND:VEVENT\r\n" +
		"END:VCALENDAR\r\n"
	got, err := Parse(context.Background(), strings.NewReader(body), athens)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Busy) != 5 || got.Recurring != 1 || got.Skipped != 2 {
		t.Fatalf("parsed %+v", got)
	}
	want := []Busy{
		{Start: day("2026-12-19"), End: day("2026-12-21"), AllDay: true},
		{Start: time.Date(2026, 7, 10, 14, 0, 0, 0, time.UTC), End: time.Date(2026, 7, 10, 16, 0, 0, 0, time.UTC)},
		{Start: time.Date(2026, 12, 24, 10, 0, 0, 0, time.UTC), End: time.Date(2026, 12, 24, 11, 30, 0, 0, time.UTC)},
		{Start: time.Date(2026, 12, 25, 8, 0, 0, 0, time.UTC), End: time.Date(2026, 12, 25, 9, 0, 0, 0, time.UTC)},
		{Start: day("2026-12-30"), End: day("2026-12-31"), AllDay: true},
	}
	for i, w := range want {
		g := got.Busy[i]
		if !g.Start.Equal(w.Start) || !g.End.Equal(w.End) || g.AllDay != w.AllDay {
			t.Fatalf("event %d: %+v, want %+v", i, g, w)
		}
	}
}

func TestParseRefuses(t *testing.T) {
	for name, body := range map[string]string{
		"html":      "<!doctype html><title>Sign in</title>",
		"empty":     "",
		"unclosed":  "BEGIN:VCALENDAR\r\nBEGIN:VEVENT\r\nDTSTART;VALUE=DATE:20261219\r\n",
		"long line": "BEGIN:VCALENDAR\r\nX:" + strings.Repeat("x", 2<<20) + "\r\nEND:VCALENDAR\r\n",
	} {
		if _, err := Parse(context.Background(), strings.NewReader(body), time.UTC); err == nil {
			t.Errorf("%s: parsed", name)
		}
	}
	var many strings.Builder
	many.WriteString("BEGIN:VCALENDAR\r\n")
	for range MaxEvents + 1 {
		many.WriteString("BEGIN:VEVENT\r\nDTSTART;VALUE=DATE:20261219\r\nEND:VEVENT\r\n")
	}
	many.WriteString("END:VCALENDAR\r\n")
	if _, err := Parse(context.Background(), strings.NewReader(many.String()), time.UTC); !errors.Is(err, ErrTooManyEvents) {
		t.Fatalf("too many events: %v", err)
	}
}

func TestDuration(t *testing.T) {
	type want struct {
		days int
		d    time.Duration
	}
	for in, w := range map[string]want{
		"P1D": {1, 0}, "PT2H30M": {0, 150 * time.Minute}, "P1W": {7, 0}, "-PT5S": {0, -5 * time.Second},
		"P1DT1H": {1, time.Hour}, "-P2D": {-2, 0}, "P1W2D": {9, 0},
	} {
		if days, d, err := parseDuration(in); err != nil || days != w.days || d != w.d {
			t.Errorf("%s: %d %v %v", in, days, d, err)
		}
	}
	for _, in := range []string{"", "P", "1D", "PT1D", "P1H", "P1", "PD", "PTH", "P1DT", "P" + strings.Repeat("9", 40) + "D", "PT1H2"} {
		if _, _, err := parseDuration(in); err == nil {
			t.Errorf("%s: read", in)
		}
	}
}

func TestNormalizeURL(t *testing.T) {
	for in, want := range map[string][2]string{
		"https://www.airbnb.com/calendar/ical/1.ics?s=abc#x": {"https://www.airbnb.com/calendar/ical/1.ics?s=abc", ""},
		"webcal://example.com/c.ics":                         {"https://example.com/c.ics", ""},
		"http://example.com/c.ics":                           {"", ErrScheme},
		"ftp://example.com/c.ics":                            {"", ErrScheme},
		"https://user:pw@example.com/c.ics":                  {"", "credentials"},
		"https://127.0.0.1/c.ics":                            {"", ErrAddress},
		"https://169.254.169.254/latest":                     {"", ErrAddress},
		"https://[::1]/c.ics":                                {"", ErrAddress},
		"https://localhost/c.ics":                            {"", ErrAddress},
		"not a url":                                          {"", ErrUnreadURL},
	} {
		got, code := NormalizeURL(in)
		if got != want[0] || code != want[1] {
			t.Errorf("%s: %q %q", in, got, code)
		}
	}
	// Only the scheme and host: a short token in the path is a token
	// all the same (review finding 7).
	for in, want := range map[string]string{
		"https://www.airbnb.com/calendar/ical/123456.ics?s=secret": "https://www.airbnb.com/…",
		"https://example.com/abc123.ics":                           "https://example.com/…",
		"https://example.com/?t=1":                                 "https://example.com/…",
		"https://example.com/":                                     "https://example.com",
		"https://example.com/cal/secret-…":                         "https://example.com/…",
	} {
		if got := MaskURL(in); got != want {
			t.Errorf("masked %s: %q", in, got)
		}
	}
}

// The guarded client refuses loopback at dial time, so a host name that
// resolves to a private address is refused all the same; a test client
// reaches an httptest server, conditional requests and limits work.
func TestFetch(t *testing.T) {
	calls := 0
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		switch r.URL.Path {
		case "/moved":
			http.Redirect(w, r, "https://elsewhere.example/c.ics?sig=s3cret", http.StatusFound)
		case "/relative":
			w.Header().Set("Location", "/other/t0ken.ics")
			w.WriteHeader(http.StatusFound)
		case "/long-etag":
			w.Header().Set("ETag", `"`+strings.Repeat("e", 300)+`"`)
			w.Header().Set("Last-Modified", strings.Repeat("m", 80))
			_, _ = w.Write([]byte("BEGIN:VCALENDAR\r\nEND:VCALENDAR\r\n"))
		case "/big":
			_, _ = w.Write([]byte(strings.Repeat("x", MaxBody+10)))
		case "/gone":
			w.WriteHeader(http.StatusNotFound)
		default:
			if r.Header.Get("If-None-Match") == `"v1"` {
				w.WriteHeader(http.StatusNotModified)
				return
			}
			w.Header().Set("ETag", `"v1"`)
			_, _ = w.Write([]byte("BEGIN:VCALENDAR\r\nEND:VCALENDAR\r\n"))
		}
	}))
	defer srv.Close()
	ctx := context.Background()
	// Through the guard: a literal loopback address is refused before
	// any request, and a dial to loopback by the guard itself.
	guarded := &Fetcher{}
	var fe *FetchError
	if _, err := guarded.Fetch(ctx, srv.URL+"/c.ics", "", ""); !errors.As(err, &fe) || fe.Code != ErrAddress {
		t.Fatalf("a literal loopback address: %v", err)
	}
	res, err := guarded.client().Get(srv.URL)
	if err == nil {
		_ = res.Body.Close()
	}
	if err == nil || !strings.Contains(err.Error(), "private or local") {
		t.Fatalf("the guard let a dial to loopback through: %v", err)
	}
	if calls != 0 {
		t.Fatalf("the server was reached %d times through the guard", calls)
	}

	// With a test client of its own, which dials the server for
	// example.com (its certificate's name).
	f := &Fetcher{Client: testClient(srv)}
	got, err := f.Fetch(ctx, "https://example.com/c.ics", "", "")
	if err != nil || got.ETag != `"v1"` || !strings.HasPrefix(string(got.Body), "BEGIN:VCALENDAR") {
		t.Fatalf("fetched %+v %v", got, err)
	}
	if got, err := f.Fetch(ctx, "webcal://example.com/c.ics", `"v1"`, ""); err != nil || !got.NotModified {
		t.Fatalf("conditional %+v %v", got, err)
	}
	for path, code := range map[string]string{"/moved": ErrRedirect, "/big": ErrTooLarge, "/gone": ErrStatus} {
		if _, err := f.Fetch(ctx, "https://example.com"+path, "", ""); !errors.As(err, &fe) || fe.Code != code {
			t.Errorf("%s: %v", path, err)
		}
	}
	// A redirect names where it pointed by scheme and host only: its path
	// and query may hold a signed token (review finding 7).
	for path, want := range map[string]string{"/moved": "https://elsewhere.example", "/relative": "https://example.com"} {
		if _, err := f.Fetch(ctx, "https://example.com"+path, "", ""); !errors.As(err, &fe) || fe.Detail != want {
			t.Errorf("%s: detail %v", path, err)
		}
	}
	// Validators too long for their columns are not kept, so the next
	// fetch is a whole one rather than a failed write (review finding 18).
	if got, err := f.Fetch(ctx, "https://example.com/long-etag", "", ""); err != nil || got.ETag != "" || got.LastModified != "" {
		t.Fatalf("long validators: %+v %v", got, err)
	}
}

// testClient dials srv whatever host an address names (see
// testkit.CalendarClient).
func testClient(srv *httptest.Server) *http.Client {
	transport := srv.Client().Transport.(*http.Transport).Clone()
	addr := srv.Listener.Addr().String()
	transport.DialContext = func(ctx context.Context, network, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, addr)
	}
	return &http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

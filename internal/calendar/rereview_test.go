package calendar

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

// The fixes after the second review of calendar sync (docs/adr/0050, "After
// the second review"): each test names the finding it covers.

const dates = "DTSTART;VALUE=DATE:20261219\r\nDTEND;VALUE=DATE:20261221\r\n"

// Finding 7: an event that is not directly inside the calendar, or a BEGIN
// or END that cannot be read, makes the file damaged: the event's dates
// would otherwise be lost and the replacement could free them.
func TestParseRefusesMisplacedComponents(t *testing.T) {
	event := "BEGIN:VEVENT\r\n" + dates + "END:VEVENT\r\n"
	for name, body := range map[string]string{
		"event in an event":       cal("BEGIN:VEVENT\r\nUID:a\r\n" + event + "END:VEVENT\r\n"),
		"event in a wrapper":      cal("BEGIN:X-WRAPPER\r\n" + event + "END:X-WRAPPER\r\n"),
		"event in an alarm":       cal("BEGIN:VEVENT\r\n" + dates + "BEGIN:VALARM\r\n" + event + "END:VALARM\r\nEND:VEVENT\r\n"),
		"time zone in an event":   cal("BEGIN:VEVENT\r\n" + dates + "BEGIN:VTIMEZONE\r\nEND:VTIMEZONE\r\nEND:VEVENT\r\n"),
		"alarm in the calendar":   cal("BEGIN:VALARM\r\nEND:VALARM\r\n" + event),
		"standard outside a zone": cal("BEGIN:STANDARD\r\nEND:STANDARD\r\n" + event),
		"begin without a colon":   cal("BEGIN VEVENT\r\n" + dates + "END:VEVENT\r\n"),
		"end without a colon":     cal("BEGIN:VEVENT\r\n" + dates + "END VEVENT\r\nEND:VEVENT\r\n"),
		"begin without a name":    cal("BEGIN:\r\nEND:\r\n" + event),
	} {
		if _, err := parse(t, body, time.UTC); !errors.Is(err, ErrMalformed) {
			t.Errorf("%s: %v", name, err)
		}
	}
	// What may be nested still is: an alarm in an event, a zone's parts,
	// an extension's component beside the events.
	ok := cal("BEGIN:VTIMEZONE\r\nTZID:X\r\nBEGIN:STANDARD\r\nEND:STANDARD\r\nEND:VTIMEZONE\r\n",
		"BEGIN:VEVENT\r\n"+dates+"BEGIN:VALARM\r\nTRIGGER:-PT1H\r\nEND:VALARM\r\nEND:VEVENT\r\n",
		"BEGIN:X-THING\r\nX-A:b\r\nEND:X-THING\r\n")
	if got, err := parse(t, ok, time.UTC); err != nil || len(got.Busy) != 1 {
		t.Fatalf("a well-formed calendar: %+v %v", got, err)
	}
}

// Finding 13: the deadline covers the whole parse, a small file included;
// every event counts toward MaxEvents, those left out too; a duration's
// units come once each, in order.
func TestParseLimitsCoverTheWholeParse(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := Parse(ctx, strings.NewReader(cal("BEGIN:VEVENT\r\n"+dates+"END:VEVENT\r\n")), time.UTC); !errors.Is(err, context.Canceled) {
		t.Fatalf("a small file past its deadline: %v", err)
	}

	var b strings.Builder
	for i := range MaxEvents + 1 {
		if i%2 == 0 {
			b.WriteString("BEGIN:VEVENT\r\nSTATUS:CANCELLED\r\n" + dates + "END:VEVENT\r\n")
		} else {
			b.WriteString("BEGIN:VEVENT\r\n" + dates + "END:VEVENT\r\n")
		}
	}
	if _, err := parse(t, cal(b.String()), time.UTC); !errors.Is(err, ErrTooManyEvents) {
		t.Fatalf("%d events, half cancelled: %v", MaxEvents+1, err)
	}

	for _, bad := range []string{"PT1H1H", "P1D1W", "PT1M1H", "P1H", "PT1D", "P1DT", "PT999999H999999H999999H"} {
		if _, _, err := parseDuration(bad); err == nil {
			t.Errorf("duration %q was read", bad)
		}
	}
	for in, want := range map[string]time.Duration{"PT1H30M": 90 * time.Minute, "PT1H1M1S": time.Hour + time.Minute + time.Second} {
		if _, d, err := parseDuration(in); err != nil || d != want {
			t.Errorf("duration %q: %v %v", in, d, err)
		}
	}
	if days, _, err := parseDuration("P1W"); err != nil || days != 7 {
		t.Errorf("P1W: %d %v", days, err)
	}
}

// Finding 14: a validator with anything but visible ASCII is dropped, and
// a detail is cut on a character's boundary, as valid UTF-8.
func TestValidatorsAndDetailsAreValidText(t *testing.T) {
	for _, v := range []string{"\"\xff\xfe\"", "\"caf\u00e9\"", "\"a\x01\""} {
		if got := validator(v, maxETag); got != "" {
			t.Errorf("validator %q kept as %q", v, got)
		}
	}
	if got := validator(`W/"abc-123"`, maxETag); got != `W/"abc-123"` {
		t.Errorf("a plain validator: %q", got)
	}
	long := "https://" + strings.Repeat("é", 200) + ".example"
	got := bounded(long, maxDetail)
	if len(got) > maxDetail || !utf8.ValidString(got) {
		t.Fatalf("bounded: %d bytes, valid %v", len(got), utf8.ValidString(got))
	}
	if got := bounded("ok\xffok", maxDetail); got != "okok" {
		t.Fatalf("invalid bytes: %q", got)
	}
}

// Finding 3: a stored redirect's detail, written before the fix with its
// path and query, is cut to scheme and host by the upgrade; one whose
// scheme and host cannot be read (a relative target, all secret) is
// cleared (third review, finding 3). Statuses and refused addresses stay.
func TestCleanDetail(t *testing.T) {
	for _, c := range []struct{ code, in, want string }{
		{ErrRedirect, "https://cdn.example.com/feeds/abc.ics?sig=SECRET", "https://cdn.example.com"},
		{ErrRedirect, "https://cdn.example.com", "https://cdn.example.com"},
		{ErrRedirect, "private-token.ics", ""},
		{ErrRedirect, "/feeds/private-token.ics", ""},
		{ErrRedirect, "//cdn.example.com/x?sig=SECRET", ""},
		{ErrRedirect, "cdn.example.com/abc?sig=SECRET", ""},
		{ErrRedirect, "502", ""},
		{ErrStatus, "502", "502"},
		{ErrStatus, "502 private-token", ""},
		{ErrAddress, "203.0.113.9", "203.0.113.9"},
		{ErrAddress, "[::1]:443", "[::1]:443"},
		{ErrAddress, "private-token.ics", ""},
		{ErrNetwork, "private-token.ics", ""},
		{"", "private-token.ics", ""},
	} {
		if got := cleanDetail(c.code, c.in); got != c.want {
			t.Errorf("cleanDetail(%q, %q) = %q, want %q", c.code, c.in, got, c.want)
		}
	}
}

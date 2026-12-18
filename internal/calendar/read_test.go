package calendar

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

func cal(events ...string) string {
	return "BEGIN:VCALENDAR\r\nVERSION:2.0\r\n" + strings.Join(events, "") + "END:VCALENDAR\r\n"
}

func parse(t *testing.T, body string, local *time.Location) (Parsed, error) {
	t.Helper()
	return Parse(context.Background(), strings.NewReader(body), local)
}

// A file whose components do not close in order is damaged, not empty:
// it must not replace the last good copy with nothing (review finding 9).
func TestParseRefusesDamaged(t *testing.T) {
	event := "BEGIN:VEVENT\r\nDTSTART;VALUE=DATE:20261219\r\nDTEND;VALUE=DATE:20261221\r\nEND:VEVENT\r\n"
	for name, body := range map[string]string{
		"calendar ends inside an event": "BEGIN:VCALENDAR\r\n" + event + "BEGIN:VEVENT\r\nDTSTART;VALUE=DATE:20261219\r\nEND:VCALENDAR\r\n",
		"event ends as an alarm":        "BEGIN:VCALENDAR\r\nBEGIN:VEVENT\r\nBEGIN:VALARM\r\nEND:VEVENT\r\nEND:VALARM\r\nEND:VCALENDAR\r\n",
		"end without a begin":           "BEGIN:VCALENDAR\r\nEND:VEVENT\r\nEND:VCALENDAR\r\n",
		"cut off":                       "BEGIN:VCALENDAR\r\n" + event + "BEGIN:VEVENT\r\nDTSTART;VALUE=DATE:2026",
		"component outside":             cal(event) + "BEGIN:VEVENT\r\nEND:VEVENT\r\n",
		"calendar in a calendar":        "BEGIN:VCALENDAR\r\nBEGIN:VCALENDAR\r\nEND:VCALENDAR\r\nEND:VCALENDAR\r\n",
		"too deep":                      "BEGIN:VCALENDAR\r\n" + strings.Repeat("BEGIN:X\r\n", 10) + strings.Repeat("END:X\r\n", 10) + "END:VCALENDAR\r\n",
	} {
		if _, err := parse(t, body, time.UTC); !errors.Is(err, ErrMalformed) {
			t.Errorf("%s: %v", name, err)
		}
	}
	// Two calendars one after the other are a stream RFC 5545 allows.
	got, err := parse(t, cal(event)+cal(event), time.UTC)
	if err != nil || len(got.Busy) != 2 {
		t.Fatalf("a stream of two: %+v %v", got, err)
	}
}

// Within the body's 2 MB limit, the work stays linear and bounded: a line
// folded many times, a long run of digits, too many components, and a
// deadline (review finding 10).
func TestParseLimits(t *testing.T) {
	// 200,000 folds of one character: quadratic if joined with +=.
	var folded strings.Builder
	folded.WriteString("BEGIN:VCALENDAR\r\nX-LONG:")
	for range 200_000 {
		folded.WriteString("\r\n x")
	}
	folded.WriteString("\r\nEND:VCALENDAR\r\n")
	start := time.Now()
	if _, err := parse(t, folded.String(), time.UTC); err != nil {
		t.Fatalf("a folded line within the limit: %v", err)
	}
	if took := time.Since(start); took > 2*time.Second {
		t.Fatalf("200,000 folds took %v", took)
	}
	// Past maxLine once unfolded.
	var long strings.Builder
	long.WriteString("BEGIN:VCALENDAR\r\nX-LONG:")
	for range maxLine/1000 + 2 {
		long.WriteString("\r\n " + strings.Repeat("x", 1000))
	}
	long.WriteString("\r\nEND:VCALENDAR\r\n")
	if _, err := parse(t, long.String(), time.UTC); !errors.Is(err, ErrTooManyEvents) {
		t.Fatalf("an unfolded line past the limit: %v", err)
	}
	// A duration of a million digits is refused at once.
	if _, _, err := parseDuration("P" + strings.Repeat("1", 1_000_000) + "D"); err == nil {
		t.Fatal("a huge duration was read")
	}
	// Components that are not events count too.
	var alarms strings.Builder
	alarms.WriteString("BEGIN:VCALENDAR\r\nBEGIN:VEVENT\r\nDTSTART;VALUE=DATE:20261219\r\n")
	for range maxComponents + 1 {
		alarms.WriteString("BEGIN:VALARM\r\nEND:VALARM\r\n")
	}
	alarms.WriteString("END:VEVENT\r\nEND:VCALENDAR\r\n")
	if _, err := parse(t, alarms.String(), time.UTC); !errors.Is(err, ErrTooManyEvents) {
		t.Fatalf("too many components: %v", err)
	}
	// A deadline that has passed stops the reading.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	var lines strings.Builder
	lines.WriteString("BEGIN:VCALENDAR\r\n")
	for range 2000 {
		lines.WriteString("X-A:b\r\n")
	}
	lines.WriteString("END:VCALENDAR\r\n")
	if _, err := Parse(ctx, strings.NewReader(lines.String()), time.UTC); !errors.Is(err, context.Canceled) {
		t.Fatalf("a cancelled read: %v", err)
	}
}

// Days and weeks of a DURATION are nominal: across the change of the
// clocks they end at the same time of day (review finding 17).
func TestParseDurationAcrossClockChange(t *testing.T) {
	amsterdam, err := time.LoadLocation("Europe/Amsterdam")
	if err != nil {
		t.Skip(err)
	}
	got, err := parse(t, cal(
		"BEGIN:VEVENT\r\nDTSTART;TZID=Europe/Amsterdam:20260329T000000\r\nDURATION:P1D\r\nEND:VEVENT\r\n",
		"BEGIN:VEVENT\r\nDTSTART;TZID=Europe/Amsterdam:20261024T120000\r\nDURATION:P1W\r\nEND:VEVENT\r\n",
		"BEGIN:VEVENT\r\nDTSTART;TZID=Europe/Amsterdam:20260328T230000\r\nDURATION:PT2H\r\nEND:VEVENT\r\n",
	), time.UTC)
	if err != nil {
		t.Fatal(err)
	}
	for i, want := range []time.Time{
		time.Date(2026, 3, 30, 0, 0, 0, 0, amsterdam),
		time.Date(2026, 10, 31, 12, 0, 0, 0, amsterdam),
		// Hours are exact: two hours after 23:00 is 01:00, an hour
		// before the clocks change.
		time.Date(2026, 3, 29, 1, 0, 0, 0, amsterdam),
	} {
		if !got.Busy[i].End.Equal(want) {
			t.Errorf("event %d ends %v, want %v", i, got.Busy[i].End.In(amsterdam), want)
		}
	}
	// With date fields, the midnight-to-midnight day blocks one date.
	s := &Service{Local: amsterdam}
	blocks := s.blocksOf(Parsed{Busy: got.Busy[:1]}, "date")
	if len(blocks) != 1 || blocks[0].Start != "2026-03-29" || blocks[0].End != "2026-03-30" {
		t.Fatalf("blocks %+v", blocks)
	}
}

// Time zones Outlook writes by their Windows names, a VTIMEZONE naming
// its IANA zone, an IANA name at the end of a path, and an unknown zone,
// read in the site's zone and counted (gap 3).
func TestParseTimeZones(t *testing.T) {
	athens, err := time.LoadLocation("Europe/Athens")
	if err != nil {
		t.Skip(err)
	}
	got, err := parse(t, cal(
		"BEGIN:VTIMEZONE\r\nTZID:Custom Paris\r\nX-LIC-LOCATION:Europe/Paris\r\nBEGIN:STANDARD\r\nTZOFFSETFROM:+0200\r\nTZOFFSETTO:+0100\r\nEND:STANDARD\r\nEND:VTIMEZONE\r\n",
		"BEGIN:VEVENT\r\nDTSTART;TZID=\"GMT Standard Time\":20260710T150000\r\nDTEND;TZID=\"GMT Standard Time\":20260710T160000\r\nEND:VEVENT\r\n",
		"BEGIN:VEVENT\r\nDTSTART;TZID=W. Europe Standard Time:20261210T150000\r\nDTEND;TZID=W. Europe Standard Time:20261210T160000\r\nEND:VEVENT\r\n",
		"BEGIN:VEVENT\r\nDTSTART;TZID=Pacific Standard Time:20261210T080000\r\nDTEND;TZID=Pacific Standard Time:20261210T090000\r\nEND:VEVENT\r\n",
		"BEGIN:VEVENT\r\nDTSTART;TZID=Custom Paris:20261210T150000\r\nDTEND;TZID=Custom Paris:20261210T160000\r\nEND:VEVENT\r\n",
		"BEGIN:VEVENT\r\nDTSTART;TZID=/mozilla.org/20050126_1/America/New_York:20261210T100000\r\nDTEND;TZID=/mozilla.org/20050126_1/America/New_York:20261210T110000\r\nEND:VEVENT\r\n",
		"BEGIN:VEVENT\r\nDTSTART;TZID=Atlantis Standard Time:20261210T150000\r\nDTEND;TZID=Atlantis Standard Time:20261210T160000\r\nEND:VEVENT\r\n",
		"BEGIN:VEVENT\r\nDTSTART;TZID=Local:20261210T150000\r\nDTEND;TZID=Local:20261210T160000\r\nEND:VEVENT\r\n",
	), athens)
	if err != nil {
		t.Fatal(err)
	}
	want := []time.Time{
		time.Date(2026, 7, 10, 14, 0, 0, 0, time.UTC),  // London, summer
		time.Date(2026, 12, 10, 14, 0, 0, 0, time.UTC), // Berlin
		time.Date(2026, 12, 10, 16, 0, 0, 0, time.UTC), // Los Angeles
		time.Date(2026, 12, 10, 14, 0, 0, 0, time.UTC), // Paris, by the VTIMEZONE
		time.Date(2026, 12, 10, 15, 0, 0, 0, time.UTC), // New York, by the path
		time.Date(2026, 12, 10, 13, 0, 0, 0, time.UTC), // unknown: Athens
		time.Date(2026, 12, 10, 13, 0, 0, 0, time.UTC), // "Local" is not the server's: Athens
	}
	if len(got.Busy) != len(want) {
		t.Fatalf("parsed %+v", got)
	}
	for i, w := range want {
		if !got.Busy[i].Start.Equal(w) {
			t.Errorf("event %d starts %v, want %v", i, got.Busy[i].Start.UTC(), w)
		}
	}
	if got.UnknownZone != 2 || got.Skipped != 0 {
		t.Fatalf("unknown zones %d, skipped %d", got.UnknownZone, got.Skipped)
	}
	if len(windowsZones) < 100 || windowsZones["GMT Standard Time"] != "Europe/London" {
		t.Fatalf("the CLDR map: %d zones", len(windowsZones))
	}
}

// The feed is a snapshot, not a scheduling message: no METHOD (review
// finding 25).
func TestWriteNoMethod(t *testing.T) {
	if got := string(Write(Feed{Name: "x"})); strings.Contains(got, "METHOD") {
		t.Fatalf("feed:\n%s", got)
	}
}

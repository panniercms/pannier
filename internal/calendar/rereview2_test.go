package calendar

import (
	"errors"
	"testing"
	"time"
)

// The fixes after the third review of calendar sync (docs/adr/0050,
// "After the third review"): each test names the review's finding.

// Finding 4: a BEGIN or END line is exactly BEGIN:<name> or END:<name>.
// Anything else on one is a damaged file: read as a property, it would
// leave its event's dates at the calendar's depth, ignored, and the
// replacement would free them.
func TestParseRefusesInexactBoundaries(t *testing.T) {
	for name, body := range map[string]string{
		"space before the colon, begin": cal("BEGIN :VEVENT\r\n" + dates + "END:VEVENT\r\n"),
		"space before the colon, both":  cal("BEGIN :VEVENT\r\n" + dates + "END :VEVENT\r\n"),
		"tab before the colon":          cal("BEGIN:VEVENT\r\n" + dates + "END\t:VEVENT\r\n"),
		"space after the name":          cal("BEGIN:VEVENT \r\n" + dates + "END:VEVENT\r\n"),
		"space before the name":         cal("BEGIN: VEVENT\r\n" + dates + "END:VEVENT\r\n"),
		"a parameter":                   cal("BEGIN;X=1:VEVENT\r\n" + dates + "END:VEVENT\r\n"),
		"a name with a space":           cal("BEGIN:V EVENT\r\n" + dates + "END:V EVENT\r\n"),
		"the calendar's end":            "BEGIN:VCALENDAR\r\nBEGIN:VEVENT\r\n" + dates + "END:VEVENT\r\nEND :VCALENDAR\r\n",
		"no colons":                     cal("BEGINVEVENT\r\n" + dates + "ENDVEVENT\r\n"),
		"a space for the colon":         cal("BEGIN VEVENT\r\n" + dates + "END VEVENT\r\n"),
		"the keyword alone":             cal("BEGIN\r\n" + dates + "END\r\n"),
	} {
		if _, err := parse(t, body, time.UTC); !errors.Is(err, ErrMalformed) {
			t.Errorf("%s: %v", name, err)
		}
	}
	// Names are read in any case, and a property whose name only starts
	// with the word is a property.
	ok := cal("begin:vevent\r\n" + dates + "X-BEGINNING:a\r\nEND-NOTE:b\r\nend:VEvent\r\n")
	if got, err := parse(t, ok, time.UTC); err != nil || len(got.Busy) != 1 {
		t.Fatalf("a well-formed calendar: %+v %v", got, err)
	}
}

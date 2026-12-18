// Package calendar is calendar sync (ADR 0050, note of 2026-12-15;
// docs/calendar-sync.md): iCal feeds of a timeline's records, and calendars
// a lane imports, whose events are blocked ranges the collection's
// NoOverlap rule refuses like records in the way. It writes and reads RFC
// 5545 with the standard library, keeps the feeds' hashed tokens and the
// imported calendars, and fetches them through the outbound guard webhooks
// use. The root package wires it; it imports no HTTP routing.
package calendar

import (
	"bytes"
	"strings"
	"time"
	"unicode/utf8"
)

// --- Writing ---------------------------------------------------------------------

// Event is one VEVENT of a feed.
type Event struct {
	// UID is stable per record, so a calendar updates the event rather
	// than adding another.
	UID string
	// Start and End are the range [Start, End). AllDay writes them as
	// dates (VALUE=DATE), from the collection's date fields; otherwise as
	// UTC date-times.
	Start, End time.Time
	AllDay     bool
	Summary    string
	// Description and Location are left out when empty.
	Description string
	Location    string
	// Stamp is DTSTAMP and LAST-MODIFIED: when the record last changed.
	Stamp time.Time
}

// Feed is a whole iCal feed.
type Feed struct {
	// Name is X-WR-CALNAME, what a calendar app calls the subscription.
	Name   string
	Events []Event
}

// ProductID is the feed's PRODID.
const ProductID = "-//Pannier//Calendar sync//EN"

// Write writes f as an iCal object (RFC 5545): CRLF line endings, lines
// folded at 75 octets without splitting a character, text escaped.
func Write(f Feed) []byte {
	var b bytes.Buffer
	line := func(name, value string) { writeLine(&b, name+":"+value) }
	line("BEGIN", "VCALENDAR")
	line("VERSION", "2.0")
	line("PRODID", ProductID)
	line("CALSCALE", "GREGORIAN")
	// No METHOD: a subscription is a snapshot, not a scheduling message
	// (RFC 5546), so DTSTAMP is when the record last changed (RFC 5545,
	// 3.8.7.2), and the response's media type needs no method parameter.
	if f.Name != "" {
		line("X-WR-CALNAME", Escape(f.Name))
	}
	for _, e := range f.Events {
		line("BEGIN", "VEVENT")
		line("UID", Escape(e.UID))
		line("DTSTAMP", utc(e.Stamp))
		line("LAST-MODIFIED", utc(e.Stamp))
		if e.AllDay {
			writeLine(&b, "DTSTART;VALUE=DATE:"+e.Start.Format("20060102"))
			writeLine(&b, "DTEND;VALUE=DATE:"+e.End.Format("20060102"))
		} else {
			line("DTSTART", utc(e.Start))
			line("DTEND", utc(e.End))
		}
		line("SUMMARY", Escape(e.Summary))
		if e.Description != "" {
			line("DESCRIPTION", Escape(e.Description))
		}
		if e.Location != "" {
			line("LOCATION", Escape(e.Location))
		}
		line("TRANSP", "OPAQUE")
		line("END", "VEVENT")
	}
	line("END", "VCALENDAR")
	return b.Bytes()
}

func utc(t time.Time) string { return t.UTC().Format("20060102T150405Z") }

// Escape escapes a TEXT value (RFC 5545, 3.3.11): backslash, semicolon,
// comma and newlines; other control characters are dropped.
func Escape(s string) string {
	var b strings.Builder
	for _, r := range strings.ReplaceAll(s, "\r\n", "\n") {
		switch {
		case r == '\\':
			b.WriteString(`\\`)
		case r == ';':
			b.WriteString(`\;`)
		case r == ',':
			b.WriteString(`\,`)
		case r == '\n':
			b.WriteString(`\n`)
		case r < 0x20 || r == 0x7f:
			if r == '\t' {
				b.WriteRune(' ')
			}
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// writeLine writes a content line folded at 75 octets: each line after
// the first starts with a space, and no character is split.
func writeLine(b *bytes.Buffer, s string) {
	limit := 75
	for len(s) > limit {
		cut := limit
		for cut > 0 && !utf8.RuneStart(s[cut]) {
			cut--
		}
		b.WriteString(s[:cut])
		b.WriteString("\r\n ")
		s = s[cut:]
		limit = 74 // the space counts
	}
	b.WriteString(s)
	b.WriteString("\r\n")
}

package calendar

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"
)

// Reading an imported calendar (RFC 5545). The reader is strict about the
// file's structure, so a damaged download never replaces a lane's last
// good copy with less, and bounded in the work it does, since the file
// is someone else's: an unfolded line, the components, their nesting and
// the time it takes are all limited.

// Busy is the time an imported event takes: [Start, End). AllDay events
// hold dates, as midnights in UTC.
type Busy struct {
	Start, End time.Time
	AllDay     bool
}

// Parsed is what Parse found.
type Parsed struct {
	Busy []Busy
	// Recurring counts the events left out because they repeat (RRULE,
	// RDATE or a RECURRENCE-ID); Skipped those left out because a date
	// could not be read or the event takes no time. Cancelled and free
	// (TRANSP:TRANSPARENT) events are left out without being counted.
	Recurring, Skipped int
	// UnknownZone counts the events kept whose TZID names a time zone
	// Pannier could not find (in Go's time zone database, as a Windows
	// name, or through the file's VTIMEZONE): their times are read in the
	// site's zone.
	UnknownZone int
}

var (
	// ErrNotCalendar is a body that is not an iCal object.
	ErrNotCalendar = errors.New("calendar: not an iCalendar file")
	// ErrMalformed is an iCal object whose components do not close in
	// order, that ends before they close, that has a component where none
	// may be (an event inside another event or inside anything but the
	// calendar), or a BEGIN or END line that cannot be read: a damaged or
	// cut-off file.
	ErrMalformed = errors.New("calendar: a component of the iCalendar file is not closed, or not where it may be")
	// ErrTooManyEvents is a calendar past MaxEvents, or past the limits
	// on its components, lines and nesting.
	ErrTooManyEvents = errors.New("calendar: the iCalendar file is too large to read")
)

const (
	// MaxEvents is how many events one calendar may hold, counting every
	// event, those it leaves out too.
	MaxEvents = 10000
	// maxLine is how long an unfolded content line may be.
	maxLine = 256 << 10
	// maxComponents is how many components (events, alarms, time zones
	// and their parts) one calendar may hold.
	maxComponents = 8 * MaxEvents
	// maxDepth is how deep components may nest.
	maxDepth = 8
	// ParseTimeout is how long reading one calendar may take.
	ParseTimeout = 10 * time.Second
)

// kept are the properties of an event the reader uses.
var kept = map[string]bool{
	"DTSTART": true, "DTEND": true, "DURATION": true, "STATUS": true, "TRANSP": true,
	"RRULE": true, "RDATE": true, "RECURRENCE-ID": true,
}

// Parse reads the events of an iCal object, within ctx's deadline. Dates
// and times in a TZID are read in that zone; a TZID it cannot resolve,
// and a floating time, in local, the site's zone. Repeating events are
// left out and counted: booking sites write each stay as its own event,
// and expanding RRULE would let one line of a calendar block a lane for
// ever.
func Parse(ctx context.Context, r io.Reader, local *time.Location) (Parsed, error) {
	if err := ctx.Err(); err != nil {
		return Parsed{}, fmt.Errorf("calendar: reading took too long: %w", err)
	}
	p := parser{ctx: ctx, zones: map[string]string{}}
	if err := p.read(r); err != nil {
		return Parsed{}, err
	}
	res := &resolver{local: local, cache: map[string]resolved{}, declared: p.zones}
	var out Parsed
	for _, ev := range p.events {
		// Each event may load time zones: the deadline is checked for
		// each, not only while lines are read.
		if err := ctx.Err(); err != nil {
			return Parsed{}, fmt.Errorf("calendar: reading took too long: %w", err)
		}
		out.add(ev, res)
		if len(out.Busy) > MaxEvents {
			return Parsed{}, fmt.Errorf("%w: more than %d events", ErrTooManyEvents, MaxEvents)
		}
	}
	return out, nil
}

// parser reads content lines into events and the file's time zones.
type parser struct {
	ctx    context.Context
	events []map[string]prop
	// zones are the VTIMEZONEs' TZIDs with the IANA zone they name
	// (X-LIC-LOCATION), when they do.
	zones map[string]string

	stack      []string
	components int
	lines      int
	seen       bool // a VCALENDAR began
	open       bool // inside a VCALENDAR
	event      map[string]prop
	tzid, tzAt string
}

func (p *parser) read(r io.Reader) error {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64<<10), maxLine)
	var cur []byte
	have, first := false, true
	for sc.Scan() {
		l := bytes.TrimRight(sc.Bytes(), "\r")
		if first {
			l = bytes.TrimPrefix(l, []byte("\ufeff"))
			first = false
		}
		if have && len(l) > 0 && (l[0] == ' ' || l[0] == '\t') {
			if len(cur)+len(l)-1 > maxLine {
				return fmt.Errorf("%w: a line longer than %d bytes", ErrTooManyEvents, maxLine)
			}
			cur = append(cur, l[1:]...)
			continue
		}
		if have {
			if err := p.line(string(cur)); err != nil {
				return err
			}
		}
		have = len(l) > 0
		cur = append(cur[:0], l...)
	}
	if err := sc.Err(); err != nil {
		if errors.Is(err, bufio.ErrTooLong) {
			return fmt.Errorf("%w: a line longer than %d bytes", ErrTooManyEvents, maxLine)
		}
		return fmt.Errorf("calendar: %w", err)
	}
	if have {
		if err := p.line(string(cur)); err != nil {
			return err
		}
	}
	if err := p.ctx.Err(); err != nil {
		return fmt.Errorf("calendar: reading took too long: %w", err)
	}
	switch {
	case !p.seen:
		return ErrNotCalendar
	case p.open || len(p.stack) > 0:
		return ErrMalformed
	}
	return nil
}

// line takes one unfolded content line.
func (p *parser) line(raw string) error {
	p.lines++
	if p.lines%64 == 0 && p.ctx.Err() != nil {
		return fmt.Errorf("calendar: reading took too long: %w", p.ctx.Err())
	}
	if !p.seen && !strings.EqualFold(strings.TrimSpace(raw), "BEGIN:VCALENDAR") {
		return ErrNotCalendar
	}
	// A BEGIN or END line decides where everything after it lands: it
	// must be exactly BEGIN:<name> or END:<name>, with nothing trimmed.
	// Anything else on such a line ("BEGIN :VEVENT", "END:VEVENT ", a
	// parameter) is a damaged file, never a property to ignore.
	if keyword, ok := structural(raw); ok {
		name, ok := componentName(raw, keyword)
		if !ok {
			return ErrMalformed
		}
		if keyword == "BEGIN" {
			return p.begin(name)
		}
		return p.end(name)
	}
	l, ok := parseLine(raw)
	if !ok {
		// A line without a value is ignored, unless it may have been a
		// boundary that lost its colon ("BEGINVEVENT", "END VEVENT"):
		// ignoring that would drop a component and, with it, booked dates.
		if u := strings.ToUpper(strings.TrimLeft(raw, " \t")); strings.HasPrefix(u, "BEGIN") || strings.HasPrefix(u, "END") {
			return ErrMalformed
		}
		return nil
	}
	switch {
	case len(p.stack) == 2 && p.stack[1] == "VEVENT" && p.event != nil && kept[l.name]:
		if _, seen := p.event[l.name]; !seen {
			p.event[l.name] = l
		}
	case len(p.stack) == 2 && p.stack[1] == "VTIMEZONE" && l.name == "TZID":
		p.tzid = strings.TrimSpace(l.value)
	case len(p.stack) == 2 && p.stack[1] == "VTIMEZONE" && l.name == "X-LIC-LOCATION":
		p.tzAt = strings.TrimSpace(l.value)
	}
	return nil
}

// begin opens a component called name.
func (p *parser) begin(name string) error {
	if len(p.stack) == 0 && name != "VCALENDAR" {
		return ErrMalformed
	}
	p.components++
	if p.components > maxComponents {
		return fmt.Errorf("%w: more than %d components", ErrTooManyEvents, maxComponents)
	}
	if !placed(name, p.stack) {
		return ErrMalformed
	}
	p.stack = append(p.stack, name)
	if len(p.stack) > maxDepth {
		return ErrMalformed
	}
	switch name {
	case "VCALENDAR":
		p.seen, p.open = true, true
	case "VEVENT":
		p.event = map[string]prop{}
		if len(p.events) >= MaxEvents {
			return fmt.Errorf("%w: more than %d events", ErrTooManyEvents, MaxEvents)
		}
	case "VTIMEZONE":
		p.tzid, p.tzAt = "", ""
	}
	return nil
}

// end closes the innermost component, which must be called name.
func (p *parser) end(name string) error {
	if len(p.stack) == 0 || p.stack[len(p.stack)-1] != name {
		return ErrMalformed
	}
	p.stack = p.stack[:len(p.stack)-1]
	switch {
	case name == "VCALENDAR":
		p.open = false
	case name == "VEVENT" && len(p.stack) == 1:
		p.events = append(p.events, p.event)
		p.event = nil
	case name == "VTIMEZONE" && len(p.stack) == 1:
		if p.tzid != "" && p.tzAt != "" {
			p.zones[p.tzid] = p.tzAt
		}
	}
	return nil
}

// structural reports whether raw is a BEGIN or END line, and which: its
// name, up to the first character a property's name may not hold, is
// BEGIN or END in any case, after any leading white space ("BEGIN:",
// "BEGIN :", "BEGIN;X=1:" and "BEGIN" alone are; "BEGINNING:" is not).
func structural(raw string) (string, bool) {
	l := strings.TrimLeft(raw, " \t")
	for _, keyword := range []string{"BEGIN", "END"} {
		if len(l) >= len(keyword) && strings.EqualFold(l[:len(keyword)], keyword) &&
			(len(l) == len(keyword) || !nameByte(l[len(keyword)])) {
			return keyword, true
		}
	}
	return "", false
}

// componentName returns the component a BEGIN or END line names, upper
// case, when the line is exactly the keyword, a colon and a name of
// letters, digits and dashes (RFC 5545, 3.6: an iana-token or x-name),
// with nothing before, between or after.
func componentName(raw, keyword string) (string, bool) {
	if len(raw) <= len(keyword)+1 || !strings.EqualFold(raw[:len(keyword)], keyword) || raw[len(keyword)] != ':' {
		return "", false
	}
	name := raw[len(keyword)+1:]
	for i := 0; i < len(name); i++ {
		if !nameByte(name[i]) {
			return "", false
		}
	}
	return strings.ToUpper(name), true
}

// nameByte reports whether c may be in a property's or component's name.
func nameByte(c byte) bool {
	return c == '-' || c >= '0' && c <= '9' || c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z'
}

// placed reports whether a component called name may begin inside stack
// (RFC 5545, 3.4 and 3.6): the calendar only at the top; an event, a to-do,
// a journal entry, free/busy time and a time zone only directly inside the
// calendar; an alarm only inside an event or a to-do; a time zone's
// STANDARD and DAYLIGHT only inside a time zone. Other components (an
// extension's) may not hold any of those, and the calendar may not hold an
// alarm or a time zone's part directly.
func placed(name string, stack []string) bool {
	if len(stack) == 0 {
		return name == "VCALENDAR"
	}
	parent := stack[len(stack)-1]
	switch name {
	case "VCALENDAR":
		return false
	case "VEVENT", "VTODO", "VJOURNAL", "VFREEBUSY", "VTIMEZONE":
		return len(stack) == 1
	case "VALARM":
		return parent == "VEVENT" || parent == "VTODO"
	case "STANDARD", "DAYLIGHT":
		return parent == "VTIMEZONE"
	}
	return true
}

func (out *Parsed) add(ev map[string]prop, res *resolver) {
	if p, ok := ev["STATUS"]; ok && strings.EqualFold(strings.TrimSpace(p.value), "CANCELLED") {
		return
	}
	if p, ok := ev["TRANSP"]; ok && strings.EqualFold(strings.TrimSpace(p.value), "TRANSPARENT") {
		return
	}
	for _, name := range []string{"RRULE", "RDATE", "RECURRENCE-ID"} {
		if _, ok := ev[name]; ok {
			out.Recurring++
			return
		}
	}
	sp, ok := ev["DTSTART"]
	if !ok {
		out.Skipped++
		return
	}
	start, allDay, known, err := sp.time(res)
	if err != nil {
		out.Skipped++
		return
	}
	var end time.Time
	if ep, ok := ev["DTEND"]; ok {
		var endAllDay, endKnown bool
		end, endAllDay, endKnown, err = ep.time(res)
		if err != nil || endAllDay != allDay {
			out.Skipped++
			return
		}
		known = known && endKnown
	} else if dp, ok := ev["DURATION"]; ok {
		days, d, err := parseDuration(dp.value)
		if err != nil {
			out.Skipped++
			return
		}
		// Days and weeks are nominal: a day across a change of the clocks
		// ends at the same time of day (RFC 5545, 3.3.6).
		end = start.AddDate(0, 0, days).Add(d)
	} else if allDay {
		end = start.AddDate(0, 0, 1)
	} else {
		end = start
	}
	if !end.After(start) {
		out.Skipped++
		return
	}
	if !known {
		out.UnknownZone++
	}
	out.Busy = append(out.Busy, Busy{Start: start, End: end, AllDay: allDay})
}

// prop is a content line: its name, parameters and value.
type prop struct {
	name   string
	params map[string]string
	value  string
}

// parseLine splits name;param=value;…:value, with quoted parameter values.
func parseLine(l string) (prop, bool) {
	p := prop{params: map[string]string{}}
	i, quoted := 0, false
	nameEnd := -1
	for ; i < len(l); i++ {
		c := l[i]
		if c == '"' {
			quoted = !quoted
			continue
		}
		if quoted {
			continue
		}
		if (c == ';' || c == ':') && nameEnd < 0 {
			nameEnd = i
		}
		if c == ':' {
			break
		}
	}
	if i >= len(l) || nameEnd <= 0 {
		return p, false
	}
	p.name = strings.ToUpper(l[:nameEnd])
	p.value = l[i+1:]
	for _, part := range splitParams(l[nameEnd:i]) {
		k, v, ok := strings.Cut(part, "=")
		if ok {
			p.params[strings.ToUpper(k)] = strings.Trim(v, `"`)
		}
	}
	return p, true
}

func splitParams(s string) []string {
	var out []string
	quoted, from := false, 0
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '"':
			quoted = !quoted
		case ';':
			if !quoted {
				if i > from {
					out = append(out, s[from:i])
				}
				from = i + 1
			}
		}
	}
	if from < len(s) {
		out = append(out, s[from:])
	}
	return out
}

// time reads a DATE or DATE-TIME value: a date as midnight UTC with
// allDay; a time ending in Z in UTC; one with a TZID in that zone; a
// floating one in the site's. known is false when a TZID could not be
// resolved and the site's zone stood in.
func (p prop) time(res *resolver) (t time.Time, allDay, known bool, err error) {
	v := strings.TrimSpace(p.value)
	if strings.EqualFold(p.params["VALUE"], "DATE") || len(v) == 8 {
		t, err = time.Parse("20060102", v)
		return t, true, true, err
	}
	if strings.HasSuffix(v, "Z") {
		t, err = time.Parse("20060102T150405Z", v)
		return t, false, true, err
	}
	loc, known := res.local, true
	if tz := strings.TrimSpace(p.params["TZID"]); tz != "" {
		loc, known = res.zone(tz)
	}
	t, err = time.ParseInLocation("20060102T150405", v, loc)
	return t, false, known, err
}

// resolver finds the zone a TZID names, once per name.
type resolver struct {
	local    *time.Location
	cache    map[string]resolved
	declared map[string]string
}

type resolved struct {
	loc   *time.Location
	known bool
}

// zone resolves tzid: an IANA name of Go's time zone database; a Windows
// name, through CLDR's mapping (windows_zones.go); the IANA zone the
// file's VTIMEZONE of that TZID names (X-LIC-LOCATION); or the IANA name
// at the end of a path such as "/mozilla.org/20050126_1/Europe/Paris".
// Anything else is the site's zone, and known is false.
func (r *resolver) zone(tzid string) (*time.Location, bool) {
	if z, ok := r.cache[tzid]; ok {
		return z.loc, z.known
	}
	z := resolved{loc: r.local}
	try := []string{tzid, windowsZones[tzid], r.declared[tzid]}
	if parts := strings.Split(strings.Trim(tzid, "/"), "/"); len(parts) > 2 {
		try = append(try, strings.Join(parts[len(parts)-3:], "/"), strings.Join(parts[len(parts)-2:], "/"))
	}
	for _, name := range try {
		if loc, ok := ianaZone(name); ok {
			z = resolved{loc: loc, known: true}
			break
		}
	}
	r.cache[tzid] = z
	return z.loc, z.known
}

// ianaZone loads name from Go's time zone database, refusing "Local" (the
// server's, whatever it is) and anything that is not a zone's name.
func ianaZone(name string) (*time.Location, bool) {
	name = strings.TrimPrefix(strings.TrimSpace(name), "/")
	if name == "" || name == "Local" || len(name) > 64 || strings.Contains(name, "..") || strings.ContainsAny(name, "\\:") {
		return nil, false
	}
	loc, err := time.LoadLocation(name)
	return loc, err == nil
}

// maxDurationUnit is the largest number a duration's part may hold, far
// past any real event.
const maxDurationUnit = 1_000_000

// parseDuration reads an RFC 5545 duration: P1D, PT2H30M, P1W, -P1D. It
// returns the nominal days (weeks are seven) apart from the exact time,
// both negative for a negative duration.
func parseDuration(s string) (days int, d time.Duration, err error) {
	s = strings.TrimSpace(strings.ToUpper(s))
	neg := strings.HasPrefix(s, "-")
	s = strings.TrimLeft(s, "+-")
	bad := fmt.Errorf("calendar: duration %q", s)
	if !strings.HasPrefix(s, "P") || len(s) < 3 {
		return 0, 0, bad
	}
	// Each unit at most once, in the order W, D, then T and H, M, S, so
	// no sum can pass what its parts may hold.
	const order = "WDHMS"
	inTime, timeParts, last := false, 0, -1
	n, digits := 0, 0
	for _, r := range s[1:] {
		switch {
		case r == 'T':
			if inTime || digits > 0 {
				return 0, 0, bad
			}
			inTime = true
		case r >= '0' && r <= '9':
			n = n*10 + int(r-'0')
			digits++
			if n > maxDurationUnit {
				return 0, 0, bad
			}
		default:
			at := strings.IndexRune(order, r)
			if digits == 0 || at <= last || (at >= 2) != inTime {
				return 0, 0, bad
			}
			last = at
			if inTime {
				timeParts++
			}
			switch r {
			case 'W':
				days += 7 * n
			case 'D':
				days += n
			case 'H':
				d += time.Duration(n) * time.Hour
			case 'M':
				d += time.Duration(n) * time.Minute
			case 'S':
				d += time.Duration(n) * time.Second
			}
			n, digits = 0, 0
		}
	}
	if digits != 0 || (inTime && timeParts == 0) {
		return 0, 0, bad
	}
	if neg {
		days, d = -days, -d
	}
	return days, d, nil
}

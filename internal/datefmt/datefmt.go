// Package datefmt writes dates and numbers as the browser's Intl does, from
// i18n/formats.json, which admin/scripts/formats.mjs writes from Node's Intl
// for each language of the admin's registry and the regions most often
// paired with them (ADR 0036; ADR 0055, section 2).
//
// Package i18n embeds the file and loads it here (Load), and writes its
// styles with i18n.FormatDate; the admin's server messages and timeline
// cards write their dates and numbers with For. It holds no data of its own
// and imports nothing of Pannier's, so both can call it.
package datefmt

import (
	"encoding/json"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

// Format is how one locale writes a date (dateStyle medium), a date and
// time (with timeStyle short) and a number, for the admin's messages, and
// its styles for i18n.FormatDate.
type Format struct {
	// Date and DateTime are templates: literals and the fields {day},
	// {month}, {year}, {hour}, {minute} and {period}.
	Date     []string `json:"date"`
	DateTime []string `json:"dateTime"`
	// Months are the months as a date names them; none when it writes
	// their number, padded to two digits with MonthPad.
	Months   []string  `json:"months"`
	MonthPad bool      `json:"monthPad"`
	DayPad   bool      `json:"dayPad"`
	HourPad  bool      `json:"hourPad"`
	Hour12   bool      `json:"hour12"`
	Periods  [2]string `json:"periods"`
	// Decimal and Group are the number's separators; GroupFour says
	// whether 1234 is grouped already (not in Spanish: 1234, 12.345).
	Decimal   string `json:"decimal"`
	Group     string `json:"group"`
	GroupFour bool   `json:"groupFour"`
	// Styles are i18n.DateStyle's, by name.
	Styles map[string]*Style `json:"styles"`
}

// Style is one way of writing a moment: a template of literals and the
// fields {day}, {month}, {year}, {weekday}, {hour}, {minute} and {period},
// with the names as this style writes them (a Greek long date's months are
// in the genitive, its month style's in the nominative).
type Style struct {
	Pattern []string `json:"pattern"`
	// Months are the months' names, January first, or none when the
	// style writes the month's number.
	Months []string `json:"months"`
	// Weekdays are the days' names, Sunday first, as time.Weekday counts.
	Weekdays []string `json:"weekdays"`
	MonthPad bool     `json:"monthPad"`
	DayPad   bool     `json:"dayPad"`
	// Year2 writes the year with its last two digits.
	Year2   bool     `json:"year2"`
	HourPad bool     `json:"hourPad"`
	Hour12  bool     `json:"hour12"`
	Periods []string `json:"periods"`
}

var formats atomic.Pointer[map[string]*Format]

// Load reads the file's data. Package i18n calls it once, when it starts.
func Load(data []byte) {
	out := map[string]*Format{}
	if err := json.Unmarshal(data, &out); err != nil {
		panic("datefmt: i18n/formats.json: " + err.Error())
	}
	if out["en"] == nil {
		panic("datefmt: i18n/formats.json has no English")
	}
	formats.Store(&out)
}

func loaded() map[string]*Format {
	m := formats.Load()
	if m == nil {
		panic("datefmt: no formats loaded; import package i18n, which loads them")
	}
	return *m
}

// For is the format of a locale: its own, its canonical tag's (pt_br is
// pt-BR, EL is el), its base language's (de-LU without its own is de), or
// else English's.
func For(locale string) *Format {
	f, _ := find(locale)
	return f
}

// Has reports whether a locale has a format of its own or its language's,
// rather than English's in its place.
func Has(locale string) bool {
	_, ok := find(locale)
	return ok
}

func find(locale string) (*Format, bool) {
	all := loaded()
	if f, ok := all[locale]; ok {
		return f, true
	}
	tag := canonical(locale)
	if f, ok := all[tag]; ok {
		return f, true
	}
	if base, _, _ := strings.Cut(tag, "-"); all[base] != nil {
		return all[base], true
	}
	return all["en"], false
}

// canonical writes a language tag as the file's keys are: "-" between its
// parts, the language in lower case, a region in capitals and a script
// capitalized (pt_br is pt-BR, ZH-hant-tw is zh-Hant-TW).
func canonical(locale string) string {
	parts := strings.FieldsFunc(strings.TrimSpace(locale), func(r rune) bool { return r == '-' || r == '_' })
	for i, p := range parts {
		switch {
		case i == 0:
			parts[i] = strings.ToLower(p)
		case len(p) == 2:
			parts[i] = strings.ToUpper(p)
		case len(p) == 4:
			parts[i] = strings.ToUpper(p[:1]) + strings.ToLower(p[1:])
		default:
			parts[i] = strings.ToLower(p)
		}
	}
	return strings.Join(parts, "-")
}

// Day writes a day ("2026-12-18") as the admin's table does; anything
// else as it is.
func (f *Format) Day(day string) string {
	t, err := time.Parse(time.DateOnly, day)
	if err != nil {
		return day
	}
	return f.fill(f.Date, t)
}

// Instant writes a moment as a date and time in UTC, which it says: the
// server does not know the browser's time zone.
func (f *Format) Instant(t time.Time) string {
	return f.fill(f.DateTime, t.UTC()) + " UTC"
}

// Dates writes a date parameter of a message (i18n.Date): a day or an
// instant, or the value as it is when it is neither.
func (f *Format) Dates(s string) string {
	if len(s) == len(time.DateOnly) {
		return f.Day(s)
	}
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return f.Instant(t)
	}
	return s
}

func (f *Format) fill(template []string, t time.Time) string {
	return (&Style{
		Pattern: template, Months: f.Months, MonthPad: f.MonthPad, DayPad: f.DayPad,
		HourPad: f.HourPad, Hour12: f.Hour12, Periods: f.Periods[:],
	}).Write(t)
}

// Style writes t in the style name, in t's own location, or "" when the
// locale has no such style.
func (f *Format) Style(name string, t time.Time) string {
	s := f.Styles[name]
	if s == nil {
		return ""
	}
	return s.Write(t)
}

// Write writes t in the style, in t's own location.
func (s *Style) Write(t time.Time) string {
	var b strings.Builder
	pad := func(n int, two bool) string {
		if two && n < 10 {
			return "0" + strconv.Itoa(n)
		}
		return strconv.Itoa(n)
	}
	for _, part := range s.Pattern {
		switch part {
		case "{day}":
			b.WriteString(pad(t.Day(), s.DayPad))
		case "{month}":
			if len(s.Months) == 12 {
				b.WriteString(s.Months[t.Month()-1])
			} else {
				b.WriteString(pad(int(t.Month()), s.MonthPad))
			}
		case "{year}":
			if s.Year2 {
				b.WriteString(pad(t.Year()%100, true))
			} else {
				b.WriteString(strconv.Itoa(t.Year()))
			}
		case "{weekday}":
			if len(s.Weekdays) == 7 {
				b.WriteString(s.Weekdays[t.Weekday()])
			}
		case "{hour}":
			h := t.Hour()
			if s.Hour12 {
				h %= 12
				if h == 0 {
					h = 12
				}
			}
			b.WriteString(pad(h, s.HourPad))
		case "{minute}":
			b.WriteString(pad(t.Minute(), true))
		case "{period}":
			if len(s.Periods) == 2 {
				b.WriteString(s.Periods[t.Hour()/12])
			}
		default:
			b.WriteString(part)
		}
	}
	return b.String()
}

// Number writes a whole or decimal number given in digits ("-1290.5") with
// the locale's separators and places decimal places, as the table does.
func (f *Format) Number(digits string, places int) string {
	sign := ""
	if strings.HasPrefix(digits, "-") {
		sign, digits = "-", digits[1:]
	}
	whole, frac, _ := strings.Cut(digits, ".")
	if whole == "" {
		whole = "0"
	}
	if len(frac) < places {
		frac += strings.Repeat("0", places-len(frac))
	} else if places > 0 {
		frac = frac[:places]
	}
	if f.Group != "" && (len(whole) > 4 || (len(whole) == 4 && f.GroupFour)) {
		var b strings.Builder
		for i, ch := range whole {
			if i > 0 && (len(whole)-i)%3 == 0 {
				b.WriteString(f.Group)
			}
			b.WriteRune(ch)
		}
		whole = b.String()
	}
	if frac != "" {
		return sign + whole + f.Decimal + frac
	}
	return sign + whole
}

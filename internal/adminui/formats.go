package adminui

import (
	_ "embed"
	"encoding/json"
	"strconv"
	"strings"
	"time"

	"golang.org/x/text/language"

	"github.com/panniercms/pannier/i18n"
)

// Dates and numbers as the admin writes them. The browser writes them with
// Intl in the person's format locale (FormatLocale); the server writes the
// dates inside its messages ("Hayloft is already taken from Dec 18, 2026
// to …") and the values on the timeline's cards the same way, from
// formats.json, which admin/scripts/formats.mjs writes from Intl for each
// language of the registry and the regions most often paired with them.

//go:embed formats.json
var formatsJSON []byte

// localeFormat is how one locale writes a date (dateStyle medium), a date
// and time (with timeStyle short) and a number.
type localeFormat struct {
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
}

var localeFormats = func() map[string]*localeFormat {
	out := map[string]*localeFormat{}
	if err := json.Unmarshal(formatsJSON, &out); err != nil {
		panic("adminui: formats.json: " + err.Error())
	}
	return out
}()

// formatFor is the format of a locale: its own, its language's, or
// English's.
func formatFor(locale string) *localeFormat {
	if f, ok := localeFormats[locale]; ok {
		return f
	}
	tag, err := language.Parse(locale)
	if err == nil {
		if f, ok := localeFormats[tag.String()]; ok {
			return f
		}
		if base, _ := tag.Base(); localeFormats[base.String()] != nil {
			return localeFormats[base.String()]
		}
	}
	return localeFormats["en"]
}

// date writes a day ("2026-12-18") as the admin's table does; anything
// else as it is.
func (f *localeFormat) date(day string) string {
	t, err := time.Parse(time.DateOnly, day)
	if err != nil {
		return day
	}
	return f.fill(f.Date, t)
}

// instant writes a moment as a date and time in UTC, which it says: the
// server does not know the browser's time zone.
func (f *localeFormat) instant(t time.Time) string {
	return f.fill(f.DateTime, t.UTC()) + " UTC"
}

func (f *localeFormat) fill(template []string, t time.Time) string {
	var b strings.Builder
	pad := func(n int, two bool) string {
		if two && n < 10 {
			return "0" + strconv.Itoa(n)
		}
		return strconv.Itoa(n)
	}
	for _, part := range template {
		switch part {
		case "{day}":
			b.WriteString(pad(t.Day(), f.DayPad))
		case "{month}":
			if len(f.Months) == 12 {
				b.WriteString(f.Months[t.Month()-1])
			} else {
				b.WriteString(pad(int(t.Month()), f.MonthPad))
			}
		case "{year}":
			b.WriteString(strconv.Itoa(t.Year()))
		case "{hour}":
			h := t.Hour()
			if f.Hour12 {
				h %= 12
				if h == 0 {
					h = 12
				}
			}
			b.WriteString(pad(h, f.HourPad))
		case "{minute}":
			b.WriteString(pad(t.Minute(), true))
		case "{period}":
			b.WriteString(f.Periods[t.Hour()/12])
		default:
			b.WriteString(part)
		}
	}
	return b.String()
}

// dates writes an i18n.Date parameter: a day or an instant, or the value
// as it is when it is neither.
func (f *localeFormat) dates(d i18n.Date) string {
	s := string(d)
	if len(s) == len(time.DateOnly) {
		return f.date(s)
	}
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return f.instant(t)
	}
	return s
}

// number writes a whole or decimal number given in digits ("-1290.5") with
// the locale's separators and places decimal places, as the table does.
func (f *localeFormat) number(digits string, places int) string {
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

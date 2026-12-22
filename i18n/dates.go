package i18n

import (
	_ "embed"
	"time"

	"github.com/panniercms/pannier/internal/datefmt"
)

// Dates in the reader's language (ADR 0055, section 2). Go's time writes
// English names; FormatDate writes a date as the browser's Intl does in a
// locale, from formats.json, which admin/scripts/formats.mjs writes from
// Node's Intl (CLDR) for the admin's languages and the regions most often
// paired with them. The same file gives the dates in the admin's server
// messages.

//go:embed formats.json
var formatsJSON []byte

func init() { datefmt.Load(formatsJSON) }

// DateStyle is how FormatDate writes a moment. The cells below are what the
// file holds for 22 May 2026, 14:30, in British English and in Greek:
//
//	DateShort   22/05/2026            22/5/26
//	DateMedium  22 May 2026           22 Μαΐ 2026
//	DateLong    22 May 2026           22 Μαΐου 2026
//	DateFull    Friday, 22 May 2026   Παρασκευή 22 Μαΐου 2026
//	DateDay     Fri 22 May            Παρ 22 Μαΐ
//	DateMonth   May 2026              Μάιος 2026
//	TimeShort   14:30                 2:30 μ.μ.
//
// Each style takes the month and weekday names as Intl writes them in that
// style, so a long date in Greek, Polish, Czech, Russian or Ukrainian has
// the month in the genitive and DateMonth has it in the nominative.
type DateStyle string

// The styles, by the names the localdate view function takes.
const (
	DateShort  DateStyle = "short"  // Intl's dateStyle short
	DateMedium DateStyle = "medium" // dateStyle medium, the default
	DateLong   DateStyle = "long"   // dateStyle long
	DateFull   DateStyle = "full"   // dateStyle full
	DateDay    DateStyle = "day"    // a weekday, a day and a short month: what a booking shows
	DateMonth  DateStyle = "month"  // a month and a year: what an archive's heading shows
	TimeShort  DateStyle = "time"   // timeStyle short
)

// FormatDate writes t in style as locale writes it, such as "22 Μαΐου 2026"
// for el and DateLong. t is written in its own location: a date field's
// value is midnight UTC, and a moment that should read in a time zone is
// moved there first with t.In(loc). A zero t is "". A locale is matched
// whatever its case and with "-" or "_" (pt_BR is pt-BR), then by its base
// language (de-AT without its own is de), and a locale outside the file is
// written in English (en). A style that is none of the above is DateMedium.
func FormatDate(locale string, t time.Time, style DateStyle) string {
	if t.IsZero() {
		return ""
	}
	f := datefmt.For(locale)
	if out := f.Style(string(style), t); out != "" {
		return out
	}
	return f.Style(string(DateMedium), t)
}

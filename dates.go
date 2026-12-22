package pannier

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/panniercms/pannier/i18n"
)

// Dates in the reader's language (ADR 0055, section 2): the localdate view
// function, over i18n.FormatDate.

// dateStyles are the styles localdate takes, by name.
var dateStyles = []i18n.DateStyle{i18n.DateShort, i18n.DateMedium, i18n.DateLong, i18n.DateFull, i18n.DateDay, i18n.DateMonth, i18n.TimeShort}

// localdateFunc is the localdate view function:
//
//	{{localdate .arrival}}              22 May 2026, in the view's language
//	{{localdate .arrival "day"}}        Fri 22 May
//	{{localdate .arrival "long" "el"}}  22 Μαΐου 2026
//
// The value is a time.Time, or a date field's value ("2026-05-22", read as
// midnight UTC) or a date-time's (RFC 3339, written in its own offset); nil,
// "" and a zero time give "". The style is one of i18n.DateStyle's names,
// medium without one. The locale is the view's language (LocaleOf), or on
// a site without locales Laravel Go's current language (APP_LOCALE unless
// set), and a locale given as the third argument wins.
func (g *Pannier) localdateFunc(ctx context.Context) func(v any, args ...string) (string, error) {
	return func(v any, args ...string) (string, error) {
		if len(args) > 2 {
			return "", fmt.Errorf("localdate takes a date, a style and a locale; it was given %d arguments", len(args)+1)
		}
		t, err := dateArg(v)
		if err != nil || t.IsZero() {
			return "", err
		}
		style := i18n.DateMedium
		if len(args) > 0 && args[0] != "" {
			style = i18n.DateStyle(args[0])
			if !slices.Contains(dateStyles, style) {
				names := make([]string, len(dateStyles))
				for i, s := range dateStyles {
					names[i] = string(s)
				}
				return "", fmt.Errorf("localdate: %q is not a style; use %s", args[0], strings.Join(names, ", "))
			}
		}
		locale := ""
		if len(args) > 1 && args[1] != "" {
			locale = args[1]
			if code, ok := g.siteLocale(locale); ok {
				locale = code
			}
		} else if locale = g.localeOf(ctx); locale == "" {
			locale = currentLanguage(ctx)
		}
		return i18n.FormatDate(locale, t, style), nil
	}
}

// dateArg is the moment localdate writes.
func dateArg(v any) (time.Time, error) {
	switch d := v.(type) {
	case nil:
		return time.Time{}, nil
	case time.Time:
		return d, nil
	case *time.Time:
		if d == nil {
			return time.Time{}, nil
		}
		return *d, nil
	case string:
		if d == "" {
			return time.Time{}, nil
		}
		if t, err := time.Parse(time.DateOnly, d); err == nil {
			return t, nil
		}
		if t, err := time.Parse(time.RFC3339Nano, d); err == nil {
			return t, nil
		}
		return time.Time{}, fmt.Errorf("localdate: %q is not a date (2026-05-22) or a date and time (RFC 3339)", d)
	}
	return time.Time{}, fmt.Errorf("localdate: a %T is not a date", v)
}

package adminui

import (
	"github.com/panniercms/pannier/i18n"
	"github.com/panniercms/pannier/internal/datefmt"
)

// Dates and numbers as the admin writes them. The browser writes them with
// Intl in the person's format locale (FormatLocale); the server writes the
// dates inside its messages ("Hayloft is already taken from Dec 18, 2026
// to …") and the values on the timeline's cards the same way, from
// i18n/formats.json (internal/datefmt), which admin/scripts/formats.mjs
// writes from Intl for each language of the registry and the regions most
// often paired with them.

// formatFor is the format of a locale: its own, its language's, or
// English's.
func formatFor(locale string) *datefmt.Format { return datefmt.For(locale) }

// messageDates writes a message's i18n.Date parameters in a locale.
func messageDates(locale string) i18n.Dates {
	f := formatFor(locale)
	return func(d i18n.Date) string { return f.Dates(string(d)) }
}

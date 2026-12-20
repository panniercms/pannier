package adminui

import (
	"testing"
	"time"

	"github.com/panniercms/pannier/i18n"
)

// The server writes dates and numbers as the browser's Intl does in the
// person's format locale (formats.json, from admin/scripts/formats.mjs).
func TestFormats(t *testing.T) {
	for _, c := range []struct{ locale, day, number string }{
		{"en", "Dec 8, 2026", "1,290.50"},
		{"en-GB", "8 Dec 2026", "1,290.50"},
		{"de", "08.12.2026", "1.290,50"},
		{"de-DE", "08.12.2026", "1.290,50"},
		{"fr", "8 d\u00e9c. 2026", "1\u202f290,50"},
		{"el", "8 \u0394\u03b5\u03ba 2026", "1.290,50"},
		{"es", "8 dic 2026", "1290,50"},
		{"xx", "Dec 8, 2026", "1,290.50"},
	} {
		f := formatFor(c.locale)
		if got := f.date("2026-12-08"); got != c.day {
			t.Errorf("%s: date = %q, want %q", c.locale, got, c.day)
		}
		if got := f.number("1290.5", 2); got != c.number {
			t.Errorf("%s: number = %q, want %q", c.locale, got, c.number)
		}
	}
	en := formatFor("en")
	if got := en.instant(time.Date(2026, 12, 18, 14, 32, 0, 0, time.UTC)); got != "Dec 18, 2026, 2:32\u202fPM UTC" {
		t.Errorf("instant = %q", got)
	}
	if got := formatFor("de").instant(time.Date(2026, 12, 18, 9, 5, 0, 0, time.UTC)); got != "18.12.2026, 09:05 UTC" {
		t.Errorf("de instant = %q", got)
	}
	for in, want := range map[string]string{"-12345": "-12,345", "7": "7", "0.5": "0.50", "": "0.00"} {
		places := 0
		if want == "0.50" || want == "0.00" {
			places = 2
		}
		if got := en.number(in, places); got != want {
			t.Errorf("number(%q) = %q, want %q", in, got, want)
		}
	}
	if got := en.date("not a day"); got != "not a day" {
		t.Errorf("a value that is not a day: %q", got)
	}
}

// A message's dates are written in the reader's format locale; English
// for the API keeps them as they are.
func TestMessageDatesInTheFormatLocale(t *testing.T) {
	m := i18n.M("server.rules.overlap", "group", "Hayloft", "start", i18n.Date("2026-12-18"), "end", i18n.Date("2026-12-21"), "record", "BK-1")
	if got := i18n.English(m); got != "Hayloft is already taken from 2026-12-18 to 2026-12-21 by BK-1." {
		t.Errorf("English = %q", got)
	}
	l := NewLanguages(LanguageRegistry(built), "", nil, built)
	if got := l.RenderIn("en", "en-GB", m); got != "Hayloft is already taken from 18 Dec 2026 to 21 Dec 2026 by BK-1." {
		t.Errorf("en-GB = %q", got)
	}
	if got := l.Render("en", m); got != "Hayloft is already taken from Dec 18, 2026 to Dec 21, 2026 by BK-1." {
		t.Errorf("en = %q", got)
	}
}

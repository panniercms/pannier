package i18n

import (
	"encoding/json"
	"os"
	"testing"
	"time"
)

// sample is the i-th moment of testdata/dates.json, as
// admin/scripts/formats.mjs makes it (samples).
func sample(i int) time.Time {
	year := 2026
	if i == 13 {
		year = 2009
	}
	return time.Date(year, time.Month(i%12+1), 1+(i*9)%28, (i*7)%24, (i*13)%60, 0, 0, time.UTC)
}

var styles = []DateStyle{DateShort, DateMedium, DateLong, DateFull, DateDay, DateMonth, TimeShort}

// Every style of every locale in formats.json writes the samples as Node's
// Intl does (testdata/dates.json, written with formats.json by
// admin/scripts/formats.mjs; the admin's formats test keeps both current).
func TestFormatDateMatchesIntl(t *testing.T) {
	b, err := os.ReadFile("testdata/dates.json")
	if err != nil {
		t.Fatal(err)
	}
	var golden map[string]map[string][]string
	if err := json.Unmarshal(b, &golden); err != nil {
		t.Fatal(err)
	}
	if len(golden) != 34 {
		t.Errorf("%d locales; want the 34 of formats.json", len(golden))
	}
	for tag, byStyle := range golden {
		for _, style := range styles {
			want := byStyle[string(style)]
			if len(want) != 14 {
				t.Fatalf("%s %s: %d samples", tag, style, len(want))
			}
			for i, w := range want {
				if got := FormatDate(tag, sample(i), style); got != w {
					t.Errorf("%s %s %s: %q, Intl writes %q", tag, style, sample(i).Format(time.RFC3339), got, w)
				}
			}
		}
	}
}

// Greek, Polish, Czech, Russian and Ukrainian write a long date's month in
// the genitive and a month on its own in the nominative.
func TestMonthsInTheirCase(t *testing.T) {
	may := time.Date(2026, 5, 22, 14, 30, 0, 0, time.UTC)
	for _, c := range []struct{ locale, long, month string }{
		{"el", "22 Μαΐου 2026", "Μάιος 2026"},
		{"pl", "22 maja 2026", "maj 2026"},
		{"cs", "22. května 2026", "květen 2026"},
		{"ru", "22 мая 2026 г.", "май 2026 г."},
		{"uk", "22 травня 2026 р.", "травень 2026 р."},
	} {
		if got := FormatDate(c.locale, may, DateLong); got != c.long {
			t.Errorf("%s long = %q, want %q", c.locale, got, c.long)
		}
		if got := FormatDate(c.locale, may, DateMonth); got != c.month {
			t.Errorf("%s month = %q, want %q", c.locale, got, c.month)
		}
	}
	// The ADR's table: British English and Greek.
	for style, want := range map[DateStyle][2]string{
		DateShort:  {"22/05/2026", "22/5/26"},
		DateMedium: {"22 May 2026", "22 Μαΐ 2026"},
		DateLong:   {"22 May 2026", "22 Μαΐου 2026"},
		DateFull:   {"Friday, 22 May 2026", "Παρασκευή 22 Μαΐου 2026"},
		DateDay:    {"Fri 22 May", "Παρ 22 Μαΐ"},
		DateMonth:  {"May 2026", "Μάιος 2026"},
		TimeShort:  {"14:30", "2:30 μ.μ."},
	} {
		if got := FormatDate("en-GB", may, style); got != want[0] {
			t.Errorf("en-GB %s = %q, want %q", style, got, want[0])
		}
		if got := FormatDate("el", may, style); got != want[1] {
			t.Errorf("el %s = %q, want %q", style, got, want[1])
		}
	}
}

// How a locale is found, and what a zero time, a time zone and an unknown
// style give.
func TestFormatDateLocalesAndEdges(t *testing.T) {
	may := time.Date(2026, 5, 22, 14, 30, 0, 0, time.UTC)
	for locale, want := range map[string]string{
		"de":    "22.05.26",
		"de-AT": "22.05.26", // its own
		"de-LU": "22.05.26", // its base language, de
		"DE_at": "22.05.26", // any case, with "_"
		"pt_BR": "22/05/2026",
		"pt-PT": "22/05/26",
		"sv":    "5/22/26", // outside the file: English
		"":      "5/22/26",
		"x-bad": "5/22/26",
	} {
		if got := FormatDate(locale, may, DateShort); got != want {
			t.Errorf("%q short = %q, want %q", locale, got, want)
		}
	}
	if got := FormatDate("en", time.Time{}, DateLong); got != "" {
		t.Errorf("a zero time = %q", got)
	}
	if got := FormatDate("en", may, DateStyle("weekly")); got != "May 22, 2026" {
		t.Errorf("an unknown style = %q; want medium", got)
	}
	// A moment is written in its own location: 23:30 in UTC is the next
	// day in Athens.
	late := time.Date(2026, 5, 22, 23, 30, 0, 0, time.UTC)
	athens := time.FixedZone("EEST", 3*3600)
	if got := FormatDate("el", late, DateDay); got != "Παρ 22 Μαΐ" {
		t.Errorf("UTC = %q", got)
	}
	if got := FormatDate("el", late.In(athens), DateDay); got != "Σάβ 23 Μαΐ" {
		t.Errorf("Athens = %q", got)
	}
	if got := FormatDate("el", late.In(athens), TimeShort); got != "2:30 π.μ." {
		t.Errorf("Athens time = %q", got)
	}
}

package content

import (
	"cmp"
	"slices"
	"strings"
	"time"

	"github.com/panniercms/pannier/i18n"
	"github.com/panniercms/pannier/schema"
	"github.com/panniercms/pannier/store"
)

// Languages are the site's, the first its default. To add one, list it here,
// translate the content in the admin, and give sterling its marks below.
var Languages = []schema.Locale{
	{Code: "en", Label: "English"},
	{Code: "fr", Label: "Français"},
	{Code: "de", Label: "Deutsch"},
}

func languageCodes() []string {
	var codes []string
	for _, l := range Languages {
		codes = append(codes, l.Code)
	}
	return codes
}

// LanguageOf is the language a booking was made in, or the site's first.
func LanguageOf(b store.Record) string {
	if code, _ := b["language"].(string); slices.Contains(languageCodes(), code) {
		return code
	}
	return Languages[0].Code
}

// Date writes a date as a language does: "Friday, 22 May 2026" for i18n.DateFull
// in English, as in Britain, where the house is; "vendredi 22 mai 2026" in
// French.
func Date(language string, t time.Time, style i18n.DateStyle) string {
	if language == "en" {
		language = "en-GB"
	}
	return i18n.FormatDate(language, t, style)
}

// marks are how a language writes an amount: between thousands, before the
// pence, and whether the sign comes after.
var marks = map[string]struct {
	thousands, decimal string
	after              bool
}{
	"en": {thousands: ",", decimal: "."},
	"fr": {thousands: "\u202f", decimal: ",", after: true},
	"de": {thousands: ".", decimal: ",", after: true},
}

// Pounds writes a decimal amount in pounds as a language does, without pence
// when there are none: "£1,450" and "£92.50" in English, "1 450 £" and
// "92,50 £" in French.
func Pounds(language, amount string) string {
	if amount == "" {
		return ""
	}
	m := marks[language]
	m.thousands, m.decimal = cmp.Or(m.thousands, ","), cmp.Or(m.decimal, ".")
	sign := ""
	if strings.HasPrefix(amount, "-") {
		sign, amount = "-", amount[1:]
	}
	whole, pence, _ := strings.Cut(amount, ".")
	var b strings.Builder
	for i, c := range whole {
		if i > 0 && (len(whole)-i)%3 == 0 {
			b.WriteString(m.thousands)
		}
		b.WriteRune(c)
	}
	if strings.Trim(pence, "0") != "" {
		b.WriteString(m.decimal + (pence + "0")[:2])
	}
	if m.after {
		return sign + b.String() + "\u00a0£"
	}
	return sign + "£" + b.String()
}

// Quoted puts words in a language's quotation marks: “so”, « ainsi », „so“.
func Quoted(language, words string) string {
	switch language {
	case "fr":
		return "«\u00a0" + words + "\u00a0»"
	case "de":
		return "„" + words + "“"
	}
	return "“" + words + "”"
}

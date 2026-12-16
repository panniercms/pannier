package i18n

import "strings"

// Plural rules for whole numbers in the admin's languages (ADR 0036,
// section 4), as the browsers' Intl.PluralRules give them. They are
// written out rather than taken from golang.org/x/text/feature/plural,
// whose CLDR 32 tables lack the "many" form French, Italian, Spanish and
// Portuguese now have: Go and the browser would pick different forms of
// the same message. internal/adminui/testdata/plurals.json, written from
// Node's Intl.PluralRules (admin/scripts/plurals.mjs), keeps them in step.
// The admin's server messages and the forms' visitor messages use them.

// PluralRule returns the plural rule of the language tag, by its base
// language ("pt-PT" and "pt_BR" are "pt"); English's for a language it
// does not know.
func PluralRule(tag string) Plural {
	base, _, _ := strings.Cut(strings.ToLower(strings.ReplaceAll(tag, "_", "-")), "-")
	if rule, ok := pluralRules[base]; ok {
		return rule
	}
	return EnglishPlural
}

var pluralRules = map[string]Plural{
	"en": EnglishPlural,
	"de": EnglishPlural,
	"nl": EnglishPlural,
	"el": EnglishPlural,
	"hu": EnglishPlural,
	"fr": func(n int64) string {
		switch {
		case n == 0 || n == 1:
			return "one"
		case n%1000000 == 0:
			return "many"
		}
		return "other"
	},
	"it": oneManyOther,
	"es": oneManyOther,
	"pt": oneManyOther,
	"ro": func(n int64) string {
		switch {
		case n == 1:
			return "one"
		case n == 0 || (n%100 >= 1 && n%100 <= 19):
			return "few"
		}
		return "other"
	},
	"pl": func(n int64) string {
		switch {
		case n == 1:
			return "one"
		case n%10 >= 2 && n%10 <= 4 && (n%100 < 12 || n%100 > 14):
			return "few"
		}
		return "many"
	},
	"ru": slavic,
	"uk": slavic,
	"cs": func(n int64) string {
		switch {
		case n == 1:
			return "one"
		case n >= 2 && n <= 4:
			return "few"
		}
		return "other"
	},
}

// oneManyOther is the rule of Italian, Spanish and European Portuguese:
// "many" for a non-zero multiple of a million.
func oneManyOther(n int64) string {
	switch {
	case n == 1:
		return "one"
	case n != 0 && n%1000000 == 0:
		return "many"
	}
	return "other"
}

// slavic is the rule of Russian and Ukrainian.
func slavic(n int64) string {
	switch {
	case n%10 == 1 && n%100 != 11:
		return "one"
	case n%10 >= 2 && n%10 <= 4 && (n%100 < 12 || n%100 > 14):
		return "few"
	}
	return "many"
}

package forms_test

import (
	"maps"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/panniercms/pannier/i18n"
	"github.com/panniercms/pannier/internal/forms"
)

// pluralCategories are Intl.PluralRules(tag).resolvedOptions().pluralCategories
// for each shipped language, as the admin's catalogues are checked against
// them: every plural message has every one of these forms.
var pluralCategories = map[string][]string{
	"en": {"one", "other"},
	"de": {"one", "other"},
	"fr": {"one", "many", "other"},
	"it": {"one", "many", "other"},
	"es": {"one", "many", "other"},
	"pl": {"one", "few", "many", "other"},
	"ro": {"one", "few", "other"},
	"nl": {"one", "other"},
	"ru": {"one", "few", "many", "other"},
	"uk": {"one", "few", "many", "other"},
	"el": {"one", "other"},
	"pt": {"one", "many", "other"},
	"hu": {"one", "other"},
	"cs": {"one", "few", "many", "other"},
}

var placeholderPattern = regexp.MustCompile(`\{(\w+)\}`)

func placeholders(text string) string {
	var names []string
	for _, m := range placeholderPattern.FindAllStringSubmatch(text, -1) {
		names = append(names, m[1])
	}
	slices.Sort(names)
	return strings.Join(slices.Compact(names), ",")
}

// messageCode is the DefaultMessages code an admin language tag finds
// first: the tag, or its base language ("pt-PT" → "pt").
func messageCode(tag string) string {
	if _, ok := forms.DefaultMessages[tag]; ok {
		return tag
	}
	base, _, _ := strings.Cut(tag, "-")
	return base
}

// Every language of the admin (admin/src/locales/languages.ts) has visitor
// messages too.
func TestEveryAdminLanguageHasVisitorMessages(t *testing.T) {
	data, err := os.ReadFile("../../admin/src/locales/languages.ts")
	if err != nil {
		t.Fatal(err)
	}
	tags := regexp.MustCompile(`tag: '([^']+)'`).FindAllStringSubmatch(string(data), -1)
	if len(tags) < 14 {
		t.Fatalf("found %d languages in languages.ts", len(tags))
	}
	for _, m := range tags {
		code := messageCode(m[1])
		if forms.DefaultMessages[code] == nil {
			t.Errorf("%s: no visitor messages", m[1])
		}
		if pluralCategories[code] == nil {
			t.Errorf("%s: add its plural categories to this test", m[1])
		}
	}
	for code := range forms.DefaultMessages {
		if pluralCategories[code] == nil {
			t.Errorf("%s: add its plural categories to this test", code)
		}
	}
}

// Each shipped language has every message English has, with the same
// placeholders, and a plural message has every form its language needs.
func TestEveryLanguageHasEveryVisitorMessage(t *testing.T) {
	en := forms.DefaultMessages["en"]
	// The English keys by base key, with their placeholders; plural
	// messages are those with a ".one" form.
	want := map[string]string{}
	plural := map[string]bool{}
	for key, text := range en {
		base, form, isPlural := strings.Cut(key, ".")
		if isPlural {
			plural[base] = true
			if form != "one" && form != "other" {
				t.Fatalf("en: unexpected form %s", key)
			}
		}
		if p, seen := want[base]; seen && p != placeholders(text) {
			t.Fatalf("en: %s has different placeholders in its forms", base)
		}
		want[base] = placeholders(text)
	}
	for _, code := range slices.Sorted(maps.Keys(forms.DefaultMessages)) {
		msgs := forms.DefaultMessages[code]
		categories := pluralCategories[code]
		// The rule never picks a category the language lacks.
		for n := int64(0); n <= 1000; n++ {
			if c := i18n.PluralRule(code)(n); !slices.Contains(categories, c) {
				t.Fatalf("%s: %d is %q, not one of %v", code, n, c, categories)
			}
		}
		for base, p := range want {
			keys := []string{base}
			if plural[base] {
				keys = nil
				for _, c := range categories {
					keys = append(keys, base+"."+c)
				}
			}
			for _, key := range keys {
				text, ok := msgs[key]
				switch {
				case !ok || strings.TrimSpace(text) == "":
					t.Errorf("%s lacks %s", code, key)
				case placeholders(text) != p:
					t.Errorf("%s %s: placeholders {%s}, English has {%s}", code, key, placeholders(text), p)
				}
			}
		}
		for key := range msgs {
			base, form, isPlural := strings.Cut(key, ".")
			if _, known := want[base]; !known || isPlural != plural[base] || (isPlural && !slices.Contains(categories, form)) {
				t.Errorf("%s has %s, which English does not", code, key)
			}
		}
	}
}

func TestTextPicksTheLanguagesPluralForm(t *testing.T) {
	m := forms.DefaultMessages
	cases := []struct {
		chain []string
		count any
		want  string
	}{
		{[]string{"en"}, 1, "Too many submissions. Try again in 1 minute."},
		{[]string{"en"}, 5, "Too many submissions. Try again in 5 minutes."},
		{[]string{"pl"}, 1, "Zbyt wiele zgłoszeń. Proszę spróbować ponownie za 1 minutę."},
		{[]string{"pl"}, 2, "Zbyt wiele zgłoszeń. Proszę spróbować ponownie za 2 minuty."},
		{[]string{"pl"}, 5, "Zbyt wiele zgłoszeń. Proszę spróbować ponownie za 5 minut."},
		{[]string{"pl"}, 22, "Zbyt wiele zgłoszeń. Proszę spróbować ponownie za 22 minuty."},
		{[]string{"ru"}, 21, "Слишком много отправок. Попробуйте снова через 21 минуту."},
		{[]string{"ru"}, 11, "Слишком много отправок. Попробуйте снова через 11 минут."},
		{[]string{"uk-UA"}, 3, "Забагато надсилань. Спробуйте знову через 3 хвилини."},
		{[]string{"cs"}, 4, "Příliš mnoho odeslání. Zkuste to znovu za 4 minuty."},
		{[]string{"cs"}, 5, "Příliš mnoho odeslání. Zkuste to znovu za 5 minut."},
		{[]string{"ro"}, 19, "Prea multe trimiteri. Încercați din nou peste 19 minute."},
		{[]string{"ro"}, 20, "Prea multe trimiteri. Încercați din nou peste 20 de minute."},
		{[]string{"fr"}, 0, "Trop d’envois. Réessayez dans 0 minute."},
		{[]string{"fr"}, 1000000, "Trop d’envois. Réessayez dans 1000000 de minutes."},
		{[]string{"pt-PT"}, 2, "Demasiados envios. Tente novamente daqui a 2 minutos."},
		{[]string{"pt-BR"}, 1, "Demasiados envios. Tente novamente daqui a 1 minuto."},
		{[]string{"de"}, "3", "Zu viele Einsendungen. Bitte versuchen Sie es in 3 Minuten erneut."},
	}
	for _, c := range cases {
		if got := m.Text(c.chain, forms.MsgTooMany, "count", c.count); got != c.want {
			t.Errorf("%v %v: %q, want %q", c.chain, c.count, got, c.want)
		}
	}
}

// A form a language lacks falls back to ".other", then to the bare key, in
// the same language, before the next locale of the chain.
func TestTextFallsBackToOtherThenTheBareKey(t *testing.T) {
	m := forms.Messages{
		"pl": {"left.one": "jedna", "left.other": "inne"},
		"ru": {"left": "осталось {count}"},
		"en": {"left.one": "one left", "left.other": "{count} left"},
	}
	if got := m.Text([]string{"pl"}, "left", "count", 5); got != "inne" {
		t.Errorf("pl 5: %q, want the other form", got)
	}
	if got := m.Text([]string{"ru"}, "left", "count", 5); got != "осталось 5" {
		t.Errorf("ru 5: %q, want the bare key", got)
	}
	if got := m.Text([]string{"de"}, "left", "count", 1); got != "one left" {
		t.Errorf("de 1: %q, want English", got)
	}
}

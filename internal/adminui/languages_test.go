package adminui

import (
	"testing"
	"testing/fstest"
)

// The registry as the admin's build writes it (ADR 0036).
var built = fstest.MapFS{
	"locales/index.json": {Data: []byte(`[
		{"tag":"en","name":"English","dir":"ltr"},
		{"tag":"de","name":"Deutsch","dir":"ltr"},
		{"tag":"el","name":"Ελληνικά","dir":"ltr"},
		{"tag":"pt-PT","name":"Português","dir":"ltr"},
		{"tag":"uk","name":"Українська","dir":"ltr"},
		{"tag":"ru","name":"Русский","dir":"ltr"}
	]`)},
	"locales/de.json":    {Data: []byte(`{}`)},
	"locales/el.json":    {Data: []byte(`{"shell.home":"Αρχική"}`)},
	"locales/pt-PT.json": {Data: []byte(`{}`)},
}

func TestLanguageRegistry(t *testing.T) {
	reg := LanguageRegistry(built)
	if len(reg) != 6 || reg[0] != English || reg[2].Name != "Ελληνικά" || reg[3].Tag != "pt-PT" {
		t.Fatalf("registry = %+v", reg)
	}
	// An admin built without the list, or with a broken one, has English.
	for _, fsys := range []fstest.MapFS{{}, {"locales/index.json": {Data: []byte(`{`)}}} {
		if reg := LanguageRegistry(fsys); len(reg) != 1 || reg[0] != English {
			t.Errorf("registry = %+v, want English alone", reg)
		}
	}
}

// A right-to-left language keeps its direction, for <html dir> (ADR 0036,
// section 7); a direction that is neither is read as left to right.
func TestLanguageRegistryDirection(t *testing.T) {
	reg := LanguageRegistry(fstest.MapFS{"locales/index.json": {Data: []byte(`[
		{"tag":"ar","name":"العربية","dir":"rtl"},
		{"tag":"he","name":"עברית","dir":"RTL"},
		{"tag":"fa","name":"فارسی"}
	]`)}})
	got := map[string]string{}
	for _, l := range reg {
		got[l.Tag] = l.Dir
	}
	want := map[string]string{"en": "ltr", "ar": "rtl", "he": "ltr", "fa": "ltr"}
	for tag, dir := range want {
		if got[tag] != dir {
			t.Errorf("%s: dir = %q, want %q", tag, got[tag], dir)
		}
	}
}

func TestLanguagesMatchAcceptLanguage(t *testing.T) {
	l := NewLanguages(LanguageRegistry(built), "", nil, built)
	for header, want := range map[string]string{
		"el":                      "el",
		"el-GR,el;q=0.9,en;q=0.8": "el",
		"de-AT":                   "de",
		"de-CH, en;q=0.5":         "de",
		"pt-BR":                   "pt-PT",
		"pt":                      "pt-PT",
		"en-US,en;q=0.9,el;q=0.8": "en",
		"sv, el;q=0.7":            "el",
		"el;q=0, de;q=0.1":        "de",
		"UK":                      "uk",
		// No match: these fall to the site's default.
		"":                   "",
		"*":                  "",
		"sv-SE":              "",
		"el;q=0":             "",
		"not;; a header":     "",
		"zh-Hant, *;q=0.1":   "",
		"x-klingon, i-enoch": "",
	} {
		got, ok := l.Match(header)
		if !ok {
			got.Tag = ""
		}
		if got.Tag != want {
			t.Errorf("Match(%q) = %q, want %q", header, got.Tag, want)
		}
	}
}

func TestLanguagesResolveInOrder(t *testing.T) {
	l := NewLanguages(LanguageRegistry(built), "pt-PT", nil, built)
	cases := []struct {
		name, choice, cookie, accept, want string
	}{
		{"the user's choice first", "el", "de", "uk", "el"},
		{"then the sign-in page's cookie", "", "de", "uk", "de"},
		{"then the browser", "", "", "uk", "uk"},
		{"then the site's default", "", "", "sv", "pt-PT"},
		{"an unknown choice is skipped", "xx", "", "uk", "uk"},
		{"an unknown cookie is skipped", "", "tlh", "", "pt-PT"},
		{"a tag in another case still counts", "EL", "", "", "el"},
	}
	for _, c := range cases {
		if got := l.Resolve(c.choice, c.cookie, c.accept); got.Tag != c.want {
			t.Errorf("%s: Resolve(%q, %q, %q) = %q, want %q", c.name, c.choice, c.cookie, c.accept, got.Tag, c.want)
		}
	}
	// With no site default, English.
	if got := NewLanguages(LanguageRegistry(built), "", nil, built).Resolve("", "", "sv"); got.Tag != "en" {
		t.Errorf("no default = %q, want en", got.Tag)
	}
}

func TestLanguagesOffered(t *testing.T) {
	// AdminLanguages limits what is offered; English always is.
	l := NewLanguages(LanguageRegistry(built), "de", []string{"el", "pt-pt", "xx"}, built)
	var tags []string
	for _, lang := range l.Available() {
		tags = append(tags, lang.Tag)
	}
	if len(tags) != 3 || tags[0] != "en" || tags[1] != "el" || tags[2] != "pt-PT" {
		t.Errorf("offered %v, want en, el, pt-PT", tags)
	}
	// A language left out is not chosen, whoever asks for it; the default
	// it names is not offered, so the default is English.
	if got := l.Resolve("de", "de", "de"); got.Tag != "en" {
		t.Errorf("de = %q, want en", got.Tag)
	}
	if got := l.Resolve("", "", "ru, el;q=0.5"); got.Tag != "el" {
		t.Errorf("ru, el = %q, want el (ru is not offered)", got.Tag)
	}
	if unknown := l.Unknown("el", "pt", "pt-pt", "xx"); len(unknown) != 2 || unknown[0] != "pt" || unknown[1] != "xx" {
		t.Errorf("unknown = %v, want pt and xx", unknown)
	}
}

func TestFormatLocale(t *testing.T) {
	en, el, pt := English, Language{Tag: "el"}, Language{Tag: "pt-PT"}
	for _, c := range []struct {
		lang   Language
		accept string
		want   string
	}{
		{en, "en-GB,en;q=0.9", "en-GB"},
		{en, "de-DE, en-AU;q=0.5", "en-AU"},
		{en, "", "en"},
		{en, "*", "en"},
		{pt, "pt-BR", "pt-BR"},
		{el, "el-CY", "el-CY"},
		{el, "de", "el"},
	} {
		if got := FormatLocale(c.lang, c.accept); got != c.want {
			t.Errorf("FormatLocale(%s, %q) = %q, want %q", c.lang.Tag, c.accept, got, c.want)
		}
	}
}

func TestCatalogueURL(t *testing.T) {
	h := &Handlers{Languages: NewLanguages(LanguageRegistry(built), "", nil, built)}
	if got := h.catalogueURL("en"); got != "" {
		t.Errorf("English = %q, want no catalogue", got)
	}
	if got := h.catalogueURL("el"); got != "/vendor/pannier/locales/el.json?id="+h.Languages.ids["el"] || len(h.Languages.ids["el"]) != 16 {
		t.Errorf("el = %q", got)
	}
	// A language whose file is missing has no URL, so the admin stays in
	// English rather than fetching a 404.
	if got := h.catalogueURL("uk"); got != "" {
		t.Errorf("uk = %q, want none", got)
	}
	h.DevURL = "http://localhost:5173/"
	if got := h.catalogueURL("el"); got != "http://localhost:5173/vendor/pannier/locales/el.json" {
		t.Errorf("dev = %q", got)
	}
}

func TestDirection(t *testing.T) {
	for code, want := range map[string]string{"en": "ltr", "el": "ltr", "ar": "rtl", "he": "rtl", "fa-IR": "rtl", "ur": "rtl", "": "ltr", "sr-Latn": "ltr"} {
		if got := direction(code); got != want {
			t.Errorf("direction(%q) = %q, want %q", code, got, want)
		}
	}
}

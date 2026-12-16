package ai

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/panniercms/pannier/schema"
)

// cutRunes keeps a search field within its limit, at a word when it can,
// counting characters rather than bytes.
func TestCutRunes(t *testing.T) {
	cases := []struct {
		in   string
		n    int
		want string
	}{
		{"A walk along the harbour.", 100, "A walk along the harbour."},
		{"A walk along the harbour.", 14, "A walk along"},
		{"Ένας περίπατος στο λιμάνι", 15, "Ένας περίπατος"},
		{"Averylongwordwithoutspaces", 10, "Averylongw"},
	}
	for _, c := range cases {
		got := cutRunes(c.in, c.n)
		if got != c.want || utf8.RuneCountInString(got) > c.n {
			t.Errorf("cutRunes(%q, %d) = %q, want %q", c.in, c.n, got, c.want)
		}
	}
}

// The main text Search engine fields reads: the field SEO.Description
// names, else the first rich text, else the first long text that is not a
// search engine field.
func TestMainTextField(t *testing.T) {
	notes := schema.LongText("notes")
	body := schema.RichText("body")
	c := &schema.Collection{Name: "pages", SEO: &schema.SEO{}, Fields: []*schema.Field{
		schema.Text("title"), schema.LongText(schema.SEODescription), notes, body,
	}}
	if f := mainTextField(c); f != body {
		t.Fatalf("main text = %v, want body", f)
	}
	c.SEO.Description = "notes"
	if f := mainTextField(c); f != notes {
		t.Fatalf("with SEO.Description, main text = %v, want notes", f)
	}
	c = &schema.Collection{Name: "pages", Fields: []*schema.Field{schema.Text("title"), schema.LongText(schema.SEODescription)}}
	if f := mainTextField(c); f != nil {
		t.Fatalf("main text = %v, want none", f)
	}
}

// Each text task's instructions say what to do and keep the language.
func TestTextTaskIntro(t *testing.T) {
	reg, err := schema.NewRegistryWith(schema.LocaleSettings{Locales: []schema.Locale{{Code: "en", Label: "English"}, {Code: "fr", Label: "Français"}}})
	if err != nil {
		t.Fatal(err)
	}
	title := schema.Text("title")
	for task, want := range map[string]string{
		TaskShorten:  "You shorten a title or another short text on a website, to about half",
		TaskRewrite:  "You rewrite a title or another short text on a website so it reads better",
		TaskSpelling: "You correct the spelling, grammar and punctuation of a title or another short text",
	} {
		got := textTaskIntro(task, title, "fr", reg)
		if !strings.HasPrefix(got, want) || !strings.Contains(got, "Français (fr): keep it in that language.") {
			t.Errorf("%s: %q", task, got)
		}
	}
	if got := textTaskIntro(TaskShorten, title, "", reg); !strings.Contains(got, "Keep it in the language it is written in.") {
		t.Errorf("without a locale: %q", got)
	}
}

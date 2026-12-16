package i18n_test

import (
	"context"
	"testing"

	"github.com/panniercms/pannier/i18n"
)

func TestLabelsAreWrittenInTheLanguage(t *testing.T) {
	title := i18n.Label{Key: "articles.title", Text: "Title"}
	m := i18n.M("server.validation.required", "field", title.InSentence())
	if got := i18n.English(m); got != "The title field is required." {
		t.Errorf("English = %q", got)
	}
	greek := func(l i18n.Label) (string, bool) {
		if l.Key == "articles.title" {
			return "Τίτλος", true
		}
		return "", false
	}
	if got := i18n.RenderWith(m, nil, nil, greek); got != "The Τίτλος field is required." {
		t.Errorf("translated label = %q, want it as the translator wrote it", got)
	}
	// A nested message's labels are written too; a label without a
	// translation is the English, in lower case inside a sentence.
	nested := i18n.M("server.rule.not", "rule", i18n.M("server.rule.empty", "field", title))
	if got := i18n.RenderWith(nested, nil, nil, greek); got != "not (Τίτλος is empty)" {
		t.Errorf("nested = %q", got)
	}
	slug := i18n.Label{Key: "articles.slug", Text: "Slug", Lower: true}
	if got := i18n.RenderWith(i18n.M("server.rule.empty", "field", slug), nil, nil, greek); got != "slug is empty" {
		t.Errorf("untranslated = %q", got)
	}
}

func TestStoredLabelsKeepTheirKey(t *testing.T) {
	l := i18n.Label{Key: "articles.singular", Text: "Article", Builtin: "", Lower: true}
	data, err := i18n.Encode(i18n.M("server.schedule.failed.gone", "document", l))
	if err != nil {
		t.Fatal(err)
	}
	m, err := i18n.Decode(data)
	if err != nil {
		t.Fatal(err)
	}
	if got, ok := m.Params["document"].(i18n.Label); !ok || got != l {
		t.Errorf("decoded = %#v, want %#v", m.Params["document"], l)
	}
}

func TestLanguageOf(t *testing.T) {
	if got := i18n.LanguageOf(context.Background()); got != "en" {
		t.Errorf("no language = %q, want en", got)
	}
	if got := i18n.LanguageOf(i18n.WithLanguage(context.Background(), "el")); got != "el" {
		t.Errorf("el = %q", got)
	}
}

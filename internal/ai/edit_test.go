package ai

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/panniercms/pannier/richtext"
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

// A rich text answer read back from Markdown keeps the source's link
// addresses exactly, a closing parenthesis included (Markdown writes it as
// %29), and keeps a decorative image decorative (alt ""), apart from one
// that takes the library's alt text (alt null).
func TestReadBackKeepsLinksAndDecorativeImages(t *testing.T) {
	const decorative, inherited = "0193a4b2-0000-7000-8000-000000000001", "0193a4b2-0000-7000-8000-000000000002"
	source := &richtext.Node{Type: "doc", Content: []*richtext.Node{
		{Type: "paragraph", Content: []*richtext.Node{
			{Type: "text", Text: "See "},
			{Type: "text", Text: "the topic", Marks: []richtext.Mark{{Type: "link", Attrs: map[string]any{"href": "/article_(topic)"}}}},
		}},
		{Type: "image", Attrs: map[string]any{"media": decorative, "alt": "", "caption": nil}},
		{Type: "image", Attrs: map[string]any{"media": inherited, "alt": nil, "caption": nil}},
	}}
	answer := richtext.Markdown(source) + "\n\nMore."
	got, ok := readTranslation(schema.RichText("body", schema.AllowImages), answer, source)
	if !ok {
		t.Fatalf("the answer %q was not read", answer)
	}
	doc := got.(*richtext.Node)
	_, links := identifiers(doc)
	if len(links) != 1 || links[0] != "/article_(topic)" {
		t.Fatalf("links = %v, want the source's address", links)
	}
	var alts []any
	for _, n := range doc.Content {
		if n.Type == "image" {
			alts = append(alts, n.Attrs["alt"])
		}
	}
	if len(alts) != 2 || alts[0] != "" || alts[1] != nil {
		t.Fatalf("alts = %#v, want the decorative one kept and the other inherited", alts)
	}
}

// A model may copy the quotation marks of the JSON string the content went
// in. They go; quotation marks that belong to the text stay.
func TestUnwrapEcho(t *testing.T) {
	for _, c := range []struct{ answer, sent, want string }{
		{`"Hello harbour."`, "Helo harbour.", "Hello harbour."},
		{"\"First line.\n\n## Heading\n\nLast \\\"quoted\\\" line.\"", "x", "First line.\n\n## Heading\n\nLast \"quoted\" line."},
		{`"First line.\n\nSecond line."`, "x", "First line.\n\nSecond line."},
		{`"A" and "B"`, "A and B", `"A" and "B"`},
		{`"Hello," she said, "goodbye."`, `"Hello," she said, "goodbye."`, `"Hello," she said, "goodbye."`},
		{`"Quoted."`, `"Quoted."`, `"Quoted."`},
		{"Plain text.", "Plain text.", "Plain text."},
		{`"`, "x", `"`},
	} {
		if got := unwrapEcho(c.answer, c.sent); got != c.want {
			t.Errorf("unwrapEcho(%q, %q) = %q, want %q", c.answer, c.sent, got, c.want)
		}
	}
}

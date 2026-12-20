package pannier

import (
	"context"
	"encoding/json"
	"html/template"
	"strings"
	"testing"

	"github.com/panniercms/pannier/internal/golden"
	"github.com/panniercms/pannier/schema"
	"github.com/panniercms/pannier/seo"
)

// The head tags {{seo}} writes (ADR 0033), compared with
// testdata/seo_head.golden.html. A title holding "</title><script>" stays
// text, and each value is escaped for where it goes.
func TestSEOHeadGolden(t *testing.T) {
	s := &seo.Meta{
		Title:       `</title><script>alert("x")</script> & more · Gazette`,
		Description: `Quotes "here" and <b>tags</b>.`,
		Image:       &seo.Image{URL: "https://example.com/storage/media/a/share.jpg?v=1&x=2", Width: 1200, Height: 630, Alt: `An "engine"`},
		Canonical:   "https://example.com/fr/posts/bonjour",
		Robots:      "noindex, follow",
		Locale:      "fr",
		Alternates: []seo.Alternate{
			{HrefLang: "en", URL: "https://example.com/posts/hello"},
			{HrefLang: "fr", URL: "https://example.com/fr/posts/bonjour"},
			{HrefLang: "x-default", URL: "https://example.com/posts/hello"},
		},
		OG:      seo.OpenGraph{Type: "article", Title: `</title><script>`, Description: `Quotes "here" and <b>tags</b>.`, SiteName: "Gazette", Locale: "fr_FR"},
		Twitter: seo.Twitter{Card: "summary_large_image", Site: "@gazette"},
		// As a record decoded from JSON holds it: without \u escapes.
		JSONLD: json.RawMessage(`{"@context": "https://schema.org", "@type": "Article", "headline": "</script><script>alert(1)</script> <!-- & more"}`),
	}
	out, err := renderHead(s, []seo.MetaTag{{Name: "google-site-verification", Content: `abc"><script>`}})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(out), "<script>") || strings.Count(string(out), "</script>") != 1 || strings.Contains(string(out), "<!--") {
		t.Fatalf("a value was not escaped:\n%s", out)
	}
	golden.Assert(t, "seo_head.golden.html", []byte(out))

	// The least a page has: a title, robots left out as the default, and
	// a summary card.
	out, err = renderHead(&seo.Meta{Title: "Hello", Robots: "index, follow", OG: seo.OpenGraph{Type: "website", Title: "Hello"}, Twitter: seo.Twitter{Card: "summary"}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	want := `<title>Hello</title>
<meta property="og:type" content="website">
<meta property="og:title" content="Hello">
<meta name="twitter:card" content="summary">
`
	if string(out) != want {
		t.Fatalf("minimal head:\n%s\nwant:\n%s", out, want)
	}
	if out, _ := renderHead(nil, nil); out != "" {
		t.Fatalf("nil SEO = %q", out)
	}
}

// {{seo}} in a view takes a record's _seo as it comes: a *seo.Meta from the
// local API, or a map from JSON.
func TestSEOViewFunction(t *testing.T) {
	g, err := New(Config{Collections: []*schema.Collection{{Name: "notes", Fields: []*schema.Field{schema.Text("title")}}}})
	if err != nil {
		t.Fatal(err)
	}
	tmpl := template.Must(template.New("view").Funcs(g.viewFuncs(context.Background())).Parse(`<head>{{seo .}}</head>`))
	for _, data := range []any{
		&seo.Meta{Title: "A <b>", Robots: "index, follow"},
		map[string]any{"title": "A <b>", "robots": "index, follow"},
	} {
		var b strings.Builder
		if err := tmpl.Execute(&b, data); err != nil {
			t.Fatal(err)
		}
		if !strings.HasPrefix(b.String(), "<head><title>A &lt;b&gt;</title>") {
			t.Errorf("%T: %s", data, b.String())
		}
	}
}

package seo_test

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/panniercms/pannier/internal/golden"
	"github.com/panniercms/pannier/seo"
)

var athens = time.FixedZone("EET", 2*60*60)

func article() seo.Article {
	return seo.Article{
		Type:          seo.TypeBlogPosting,
		Headline:      `The engine </script><script>alert(1)</script> & <!-- more`,
		Description:   "Babbage's design, line\u2028by line.",
		URL:           "https://example.com/articles/the-engine",
		Images:        []string{"https://example.com/storage/media/a/share.jpg?v=1&x=2"},
		DatePublished: time.Date(1843, 10, 5, 9, 30, 0, 0, time.UTC),
		DateModified:  time.Date(2026, 12, 8, 10, 0, 0, 0, athens),
		Authors:       []seo.Person{{Name: "Ada Lovelace", URL: "https://example.com/authors/ada"}},
		Publisher:     &seo.Organization{ID: "https://example.com/#organization", Name: "The Journal", URL: "https://example.com/", Logo: "https://example.com/logo.png"},
		InLanguage:    "en",
	}
}

// The JSON-LD of each type, compared with testdata/jsonld.golden.json.
func TestDocumentGolden(t *testing.T) {
	org := seo.Organization{ID: "https://example.com/#organization", Name: "The Journal", URL: "https://example.com/",
		Logo: "https://example.com/logo.png", SameAs: []string{"https://mastodon.social/@journal", "https://github.com/journal"}}
	var out bytes.Buffer
	for _, things := range [][]any{
		{article()},
		{seo.WebSite{ID: "https://example.com/#website", Name: "The Journal", URL: "https://example.com/", InLanguage: "en", Publisher: org.ID}, org},
		{seo.Thing{"@type": "ProfilePage", "mainEntity": seo.Person{Name: "Ada Lovelace", URL: "https://example.com/authors/ada", SameAs: []string{"https://example.org/ada"}}}},
		{seo.BreadcrumbList{Items: []seo.Crumb{{Name: "Articles", URL: "https://example.com/articles"}, {Name: "The engine"}}}},
		{seo.Thing{"@context": "https://schema.org", "@type": "Event", "name": "Launch"}},
	} {
		doc, err := seo.Document(things...)
		if err != nil {
			t.Fatal(err)
		}
		if !json.Valid(doc) {
			t.Fatalf("not JSON: %s", doc)
		}
		var pretty bytes.Buffer
		if err := json.Indent(&pretty, doc, "", "  "); err != nil {
			t.Fatal(err)
		}
		out.Write(pretty.Bytes())
		out.WriteString("\n")
	}
	golden.Assert(t, "jsonld.golden.json", out.Bytes())
}

// Dates are RFC 3339 with their offset, and the zero time is left out.
func TestDates(t *testing.T) {
	doc, err := seo.Document(article())
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(doc, &m); err != nil {
		t.Fatal(err)
	}
	if m["datePublished"] != "1843-10-05T09:30:00Z" || m["dateModified"] != "2026-12-08T10:00:00+02:00" {
		t.Fatalf("dates: %v, %v", m["datePublished"], m["dateModified"])
	}
	doc, _ = seo.Document(seo.Article{Headline: "No dates"})
	if strings.Contains(string(doc), `"date`) || !strings.Contains(string(doc), `"@type":"Article"`) {
		t.Fatalf("empty article: %s", doc)
	}
}

// No text in the content can end the <script> or open an HTML comment,
// and what is escaped is still the same JSON.
func TestJSONLDEscapes(t *testing.T) {
	out := string(seo.JSONLD(article(), seo.Thing{"@type": "Thing", "name": "</SCRIPT> <!-- -->"}))
	if !strings.HasPrefix(out, `<script type="application/ld+json">{"@context":"https://schema.org","@graph":[`) || !strings.HasSuffix(out, "</script>") {
		t.Fatalf("script: %s", out)
	}
	inner := strings.TrimSuffix(strings.TrimPrefix(out, `<script type="application/ld+json">`), "</script>")
	for _, bad := range []string{"<", ">", "&", " "} {
		if strings.Contains(inner, bad) {
			t.Errorf("%q is in the script: %s", bad, inner)
		}
	}
	var doc struct {
		Graph []map[string]any `json:"@graph"`
	}
	if err := json.Unmarshal([]byte(inner), &doc); err != nil {
		t.Fatal(err)
	}
	if doc.Graph[0]["headline"] != article().Headline || doc.Graph[1]["name"] != "</SCRIPT> <!-- -->" {
		t.Fatalf("the text changed: %v", doc.Graph)
	}

	// A document from elsewhere, such as a record's _seo.jsonld read back
	// from JSON without escapes, is escaped again.
	got := string(seo.Script(json.RawMessage(`{"@type": "Thing", "name": "</script><!--"}`)))
	if want := `<script type="application/ld+json">{"@type":"Thing","name":"\u003c/script\u003e\u003c!--"}</script>`; got != want {
		t.Fatalf("Script: %q", got)
	}
	if seo.JSONLD() != "" || seo.Script(nil) != "" || seo.Script(json.RawMessage("null")) != "" {
		t.Fatal("nothing should give nothing")
	}
}

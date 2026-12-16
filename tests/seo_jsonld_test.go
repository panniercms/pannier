package tests

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/panniercms/pannier"
	"github.com/panniercms/pannier/internal/testkit"
	"github.com/panniercms/pannier/schema"
	"github.com/panniercms/pannier/seo"
)

// Structured data (ADR 0033, phase 5): _seo.jsonld of a collection with
// SEO.Type, and the WebSite and Organization of the home page.

func withJSONLD(cfg *pannier.Config) {
	cfg.Locales = []schema.Locale{{Code: "en", Label: "English"}, {Code: "fr", Label: "Français"}}
	cfg.Collections = append(cfg.Collections,
		&schema.Collection{Name: "people", Singular: "Person", Fields: []*schema.Field{
			schema.Text("name", schema.Required),
			schema.Slug("slug", "name", schema.Unique),
		}},
		&schema.Collection{Name: "stories", Singular: "Story", Drafts: true,
			SEO: &schema.SEO{Description: "intro", Image: "cover", Type: "BlogPosting", Published: "date", Author: "authors"},
			Fields: []*schema.Field{
				schema.Text("title", schema.Required, schema.Localized),
				schema.Slug("slug", "title", schema.Unique, schema.Localized),
				schema.LongText("intro", schema.Localized),
				schema.Media("cover", schema.Accept("image/*")),
				schema.DateTime("date"),
				schema.Relations("authors", "people"),
			}},
		&schema.Collection{Name: "home", Single: true, SEO: &schema.SEO{}, Fields: []*schema.Field{
			schema.Text("title", schema.Localized),
		}},
		&schema.Collection{Name: "settings", Single: true, SiteSEO: &schema.SiteSEO{Name: "site_name", SameAs: []string{"mastodon"}}, Fields: []*schema.Field{
			schema.Text("site_name", schema.Localized),
			schema.URL("mastodon"),
		}},
	)
	cfg.Site = pannier.Site{
		URL: "https://example.com",
		Routes: map[string]pannier.Route{
			"stories": {Path: "/stories/{slug}"},
			"people":  {Path: "/people/{slug}"},
			"home":    {Path: "/"},
		},
		Index: new(true),
	}
}

// jsonld decodes a record's or the site's jsonld.
func jsonld(t *testing.T, v any) map[string]any {
	t.Helper()
	var raw []byte
	switch v := v.(type) {
	case json.RawMessage:
		raw = v
	default:
		var err error
		if raw, err = json.Marshal(v); err != nil {
			t.Fatal(err)
		}
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatalf("jsonld %s: %v", raw, err)
	}
	return m
}

func TestStructuredData(t *testing.T) {
	client, cms := newApp(t, withJSONLD, nil)
	ctx := client.Context()
	sys := cms.System("test")
	api := client.WithToken(testkit.Token(t, client, "ada@example.com", "admin"))
	api.PostJSON("/api/v1/settings?locale=*", map[string]any{
		"site_name": map[string]any{"en": "Gazette", "fr": "La Gazette"}, "mastodon": "https://mastodon.social/@gazette",
	}).AssertCreated()
	ada, err := sys.Collection("people").Create(ctx, map[string]any{"name": "Ada Lovelace"})
	if err != nil {
		t.Fatal(err)
	}
	grace, err := sys.Collection("people").Create(ctx, map[string]any{"name": "Grace Hopper"})
	if err != nil {
		t.Fatal(err)
	}
	stories := sys.Collection("stories")
	story, err := stories.Create(ctx, map[string]any{
		"title": "The engine </script><!--", "slug": "the-engine", "intro": "On Babbage's engine.",
		"date": "1843-10-05T09:30:00Z", "authors": []any{grace["id"], ada["id"]},
	})
	if err != nil {
		t.Fatal(err)
	}
	id := story["id"].(string)
	if _, err := stories.Publish(ctx, id); err != nil {
		t.Fatal(err)
	}

	r, err := cms.Site().Collection("stories").Get(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	s := r[pannier.SEOKey].(*pannier.SEO)
	doc := jsonld(t, s.JSONLD)
	if doc["@context"] != "https://schema.org" || doc["@type"] != "BlogPosting" ||
		doc["headline"] != "The engine </script><!--" || doc["description"] != "On Babbage's engine." ||
		doc["url"] != "https://example.com/stories/the-engine" || doc["datePublished"] != "1843-10-05T09:30:00Z" ||
		doc["inLanguage"] != "en" {
		t.Fatalf("jsonld = %v", doc)
	}
	if _, err := time.Parse(time.RFC3339, doc["dateModified"].(string)); err != nil {
		t.Errorf("dateModified %v: %v", doc["dateModified"], err)
	}
	authors, _ := doc["author"].([]any)
	if len(authors) != 2 || authors[0].(map[string]any)["name"] != "Grace Hopper" ||
		authors[1].(map[string]any)["url"] != "https://example.com/people/ada-lovelace" {
		t.Fatalf("authors = %v", doc["author"])
	}
	if pub, _ := doc["publisher"].(map[string]any); pub["name"] != "Gazette" || pub["url"] != "https://example.com/" {
		t.Fatalf("publisher = %v", doc["publisher"])
	}
	// The content's text cannot end the script in a view.
	head := string(seo.Script(s.JSONLD))
	if strings.Count(head, "</script>") != 1 || strings.Contains(head, "<!--") {
		t.Fatalf("head: %s", head)
	}

	// The same over HTTP, and nothing without SEO.Type.
	api.GetJSON("/api/v1/stories/"+id).AssertOK().
		AssertJSONPath("_seo.jsonld.@type", "BlogPosting").
		AssertJSONPath("_seo.jsonld.author.0.@type", "Person")

	// Without the date field, the date it was first published.
	if _, err := stories.Update(ctx, id, map[string]any{"date": nil}); err != nil {
		t.Fatal(err)
	}
	if _, err := stories.Publish(ctx, id); err != nil {
		t.Fatal(err)
	}
	r, _ = cms.Site().Collection("stories").Get(ctx, id)
	if d, _ := jsonld(t, r[pannier.SEOKey].(*pannier.SEO).JSONLD)["datePublished"].(string); !strings.HasPrefix(d, time.Now().UTC().Format("2006-01-02")) && !strings.HasPrefix(d, time.Now().Format("2006-01-02")) {
		t.Errorf("datePublished without a date = %q", d)
	}

	// The home page: the WebSite and the Organization behind it.
	home := api.PostJSON("/api/v1/home?locale=*", map[string]any{"title": map[string]any{"en": "Home", "fr": "Accueil"}}).AssertCreated().
		JSON[map[string]any]()["id"].(string)
	api.GetJSON("/api/v1/home/"+home+"?locale=fr").AssertOK().
		AssertJSONPath("_seo.jsonld.@graph.0.@type", "WebSite").
		AssertJSONPath("_seo.jsonld.@graph.0.name", "La Gazette").
		AssertJSONPath("_seo.jsonld.@graph.0.url", "https://example.com/fr").
		AssertJSONPath("_seo.jsonld.@graph.0.inLanguage", "fr").
		AssertJSONPath("_seo.jsonld.@graph.1.@type", "Organization").
		AssertJSONPath("_seo.jsonld.@graph.1.url", "https://example.com/").
		AssertJSONPath("_seo.jsonld.@graph.1.sameAs.0", "https://mastodon.social/@gazette")
	client.GetJSON("/api/v1/seo/site").AssertOK().
		AssertJSONPath("jsonld.@graph.0.@type", "WebSite").
		AssertJSONPath("jsonld.@graph.1.name", "Gazette")

	// A page that is not a record: the home page gets the site's nodes,
	// and any page what it describes itself.
	page, err := cms.Site().SEOPage(ctx, pannier.SEOPage{Path: "/?page=2"})
	if err != nil {
		t.Fatal(err)
	}
	if g, _ := jsonld(t, page.JSONLD)["@graph"].([]any); len(g) != 2 {
		t.Fatalf("home page jsonld = %s", page.JSONLD)
	}
	page, err = cms.Site().SEOPage(ctx, pannier.SEOPage{Path: "/people/ada", Title: "Ada", JSONLD: []any{map[string]any{"@type": "Person", "name": "Ada"}}})
	if err != nil {
		t.Fatal(err)
	}
	if d := jsonld(t, page.JSONLD); d["@type"] != "Person" || d["@context"] != "https://schema.org" {
		t.Fatalf("author page jsonld = %s", page.JSONLD)
	}
	page, _ = cms.Site().SEOPage(ctx, pannier.SEOPage{Path: "/stories"})
	if page.JSONLD != nil {
		t.Fatalf("a list has no jsonld: %s", page.JSONLD)
	}
}

func TestStructuredDataIsChecked(t *testing.T) {
	for _, c := range []struct {
		seo  *schema.SEO
		want string
	}{
		{&schema.SEO{Type: "Recipe"}, "SEO.Type"},
		{&schema.SEO{Type: "Article", Published: "title"}, "SEO.Published"},
		{&schema.SEO{Type: "Article", Author: "title"}, "SEO.Author"},
		{&schema.SEO{Published: "date"}, "set it too"},
	} {
		_, err := pannier.New(pannier.Config{Collections: []*schema.Collection{{Name: "notes", SEO: c.seo, Fields: []*schema.Field{
			schema.Text("title"), schema.Date("date"),
		}}}})
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%+v: got %v, want %q", c.seo, err, c.want)
		}
	}
}

// The authors in _seo.jsonld are read as the record's reader: a reader
// that may not read them, or not their names, gets none, where the site's
// own pages, which read as the site, name them.
func TestStructuredDataNamesOnlyAuthorsTheReaderReads(t *testing.T) {
	client, cms := newApp(t, withJSONLD, nil)
	ctx := client.Context()
	sys := cms.System("test")
	ada, err := sys.Collection("people").Create(ctx, map[string]any{"name": "Ada Lovelace"})
	if err != nil {
		t.Fatal(err)
	}
	story, err := sys.Collection("stories").Create(ctx, map[string]any{
		"title": "The engine", "slug": "the-engine", "authors": []any{ada["id"]}, "_publish": true,
	})
	if err != nil {
		t.Fatal(err)
	}
	id := story["id"].(string)
	client.Command("pannier:role public --allow stories=read").AssertSuccessful()

	r, err := cms.Site().Collection("stories").Get(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if author, _ := jsonld(t, r[pannier.SEOKey].(*pannier.SEO).JSONLD)["author"].(map[string]any); author["name"] != "Ada Lovelace" {
		t.Fatalf("the site's author = %v", author)
	}
	res := client.GetJSON("/api/v1/stories/"+id).AssertOK().AssertJSONPath("_seo.jsonld.@type", "BlogPosting")
	if strings.Contains(res.Body, "Ada Lovelace") {
		t.Fatalf("a visitor who may not read people got the author's name: %s", res.Body)
	}
}

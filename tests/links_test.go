package tests

import (
	"context"
	"encoding/json"
	"net/url"
	"testing"

	"github.com/panniercms/pannier"
	"github.com/panniercms/pannier/internal/testkit"
	"github.com/panniercms/pannier/schema"
)

// Links (ADR 0040) through the REST API and the local API.

func linkSite(cfg *pannier.Config) {
	cfg.Collections = append(cfg.Collections,
		&schema.Collection{Name: "pages", Singular: "Page", Drafts: true, Fields: []*schema.Field{
			schema.Text("title", schema.Required), schema.Slug("slug", "title", schema.Unique),
		}},
		&schema.Collection{Name: "banners", Singular: "Banner", Fields: []*schema.Field{
			schema.Text("title", schema.Required),
			schema.Link("cta"),
		}},
	)
	cfg.Site = pannier.Site{URL: "https://example.com", Routes: map[string]pannier.Route{"pages": {Path: "/{slug}"}}}
}

func TestLinksThroughTheAPI(t *testing.T) {
	client, g := newApp(t, linkSite, nil)
	api := client.WithToken(testkit.Token(t, client, "ada@example.com", "editor"))
	client.Command("pannier:role public --allow banners=read --allow pages=read").AssertSuccessful()
	id := func(path string, input map[string]any) string {
		return api.PostJSON(path, input).AssertCreated().JSON[map[string]any]()["id"].(string)
	}
	about := id("/api/v1/pages", map[string]any{"title": "About", "_publish": true})
	soon := id("/api/v1/pages", map[string]any{"title": "Soon"})

	// Without Targets a link points at the routed collections only.
	api.PostJSON("/api/v1/banners", map[string]any{"title": "x", "cta": map[string]any{"type": "record", "collection": "articles", "id": about}}).
		AssertUnprocessable().AssertJSONPath("errors.cta.0", "The cta field can only link to records in: pages.")
	api.PostJSON("/api/v1/banners", map[string]any{"title": "x", "cta": map[string]any{"type": "url", "url": "javascript:alert(1)"}}).
		AssertUnprocessable()

	one := id("/api/v1/banners", map[string]any{"title": "One", "cta": map[string]any{"type": "record", "collection": "pages", "id": about, "fragment": "team"}})
	id("/api/v1/banners", map[string]any{"title": "Two", "cta": map[string]any{"type": "record", "collection": "pages", "id": soon, "label": "Soon"}})
	id("/api/v1/banners", map[string]any{"title": "Three", "cta": map[string]any{"type": "url", "url": "/search"}})

	q := url.Values{"sort": {"title"}}
	client.GetJSON("/api/v1/banners?"+q.Encode()).AssertOK().
		AssertJSONPath("data.0.title", "One").
		AssertJSONPath("data.0.cta._url", "https://example.com/about#team").
		AssertJSONPath("data.0.cta._label", "About").
		AssertJSONPath("data.1.cta._url", "https://example.com/search").
		AssertJSONPath("data.2.cta._url", nil).
		AssertJSONPath("data.2.cta._label", nil).
		AssertJSONMissing("data.2.cta._state").
		AssertJSONPath("data.2.cta.id", soon)
	api.GetJSON("/api/v1/banners?"+q.Encode()).AssertOK().AssertJSONPath("data.2.cta._state", "draft")

	// What links to a page, and expand.
	q = url.Values{"filter[cta][eq]": {"pages:" + about}, "expand": {"cta"}, "fields": {"title,cta.slug"}}
	client.GetJSON("/api/v1/banners?"+q.Encode()).AssertOK().
		AssertJSONPath("total", float64(1)).
		AssertJSONPath("data.0.cta._record.slug", "about")

	// A linked page cannot be deleted.
	api.Delete("/api/v1/pages/" + about).AssertStatus(409)

	// The local API reads links into pannier.Link.
	type banner struct {
		Title string        `json:"title"`
		CTA   *pannier.Link `json:"cta"`
	}
	record, err := g.Public().Collection("banners").Get(context.WithoutCancel(client.Context()), one)
	if err != nil {
		t.Fatal(err)
	}
	data, _ := json.Marshal(record)
	var got banner
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatal(err)
	}
	if got.CTA == nil || got.CTA.Href() != "https://example.com/about#team" || got.CTA.Text() != "About" || got.CTA.Collection != "pages" {
		t.Fatalf("typed link = %+v", got.CTA)
	}
}

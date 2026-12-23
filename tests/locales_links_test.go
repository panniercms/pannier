package tests

import (
	"slices"
	"strings"
	"testing"

	"github.com/panniercms/pannier"
	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/internal/testkit"
	"github.com/panniercms/pannier/schema"
)

// Localized many-to-many fields (ADR 0029) over HTTP, through the local API
// and typed queries.

// withLocalizedTopics is withLocales with topics, which pages link to per
// locale.
func withLocalizedTopics(cfg *pannier.Config) {
	withLocales(cfg)
	cfg.Collections = append(cfg.Collections, &schema.Collection{Name: "topics", Singular: "Topic", Fields: []*schema.Field{
		schema.Text("name", schema.Required),
	}})
	for _, c := range cfg.Collections {
		if c.Name == "pages" {
			c.Fields = append(c.Fields, schema.Relations("topics", "topics", schema.Localized))
		}
	}
}

type topic struct {
	pannier.Meta
	Name string `json:"name"`
}

func (topic) CollectionName() string { return "topics" }

type topicPage struct {
	pannier.Meta
	Title  string              `json:"title"`
	Topics pannier.Refs[topic] `json:"topics"`
}

func (topicPage) CollectionName() string { return "pages" }

func TestAPILocalizedManyToMany(t *testing.T) {
	client, cms := newApp(t, withLocalizedTopics, nil)
	api := client.WithToken(testkit.Token(t, client, "ada@example.com", "admin"))
	topic := func(name string) string {
		return api.PostJSON("/api/v1/topics", map[string]any{"name": name}).AssertCreated().JSON[map[string]any]()["id"].(string)
	}
	design, dessin := topic("Design"), topic("Dessin")

	id := api.PostJSON("/api/v1/pages", map[string]any{"title": "Hello", "topics": []string{design}}).
		AssertCreated().
		AssertJSONPath("topics", []any{design}).
		JSON[map[string]any]()["id"].(string)
	api.GetJSON("/api/v1/pages/"+id+"?locale=fr").AssertOK().
		AssertJSONPath("topics", []any{design}).
		AssertJSONPath("_fallback.topics", "en")
	api.GetJSON("/api/v1/pages/"+id+"?locale=fr&fallback=false").AssertOK().AssertJSONPath("topics", []any{})
	api.PatchJSON("/api/v1/pages/"+id+"?locale=fr", map[string]any{"topics": []string{dessin}}).AssertOK().
		AssertJSONPath("topics", []any{dessin}).
		AssertJSONPath("_locales", []any{"en", "fr"})
	all := api.GetJSON("/api/v1/pages/" + id + "?locale=*").AssertOK()
	if body := all.Body; !strings.Contains(body, `"topics":{"en":["`+design+`"],"fr":["`+dessin+`"],"de":null}`) {
		t.Fatalf("every locale: %s", body)
	}
	api.GetJSON("/api/v1/pages/"+id+"?locale=fr&expand=topics").AssertOK().AssertJSONPath("topics.0.name", "Dessin")
	api.GetJSON("/api/v1/pages?locale=fr&filter[topics.name]=Dessin").AssertOK().AssertJSONCount("data", 1)
	api.GetJSON("/api/v1/pages?locale=fr&filter[topics][any]="+design).AssertOK().AssertJSONCount("data", 0)
	api.GetJSON("/api/v1/pages?locale=de&filter[topics][any]="+design).AssertOK().AssertJSONCount("data", 1)
	api.GetJSON("/api/v1/pages/" + id + "?locale=*&expand=topics").AssertUnprocessable()
	api.PatchJSON("/api/v1/pages/"+id+"?locale=*", map[string]any{"topics": map[string]any{"de": []string{}}}).AssertOK()
	api.GetJSON("/api/v1/pages/"+id+"?locale=de").AssertOK().AssertJSONPath("topics", []any{})
	api.GetJSON("/api/v1/pages/"+id+"/versions").AssertOK().AssertJSONPath("data.0.changed", []any{"topics.de"})
	// A topic in use in any locale cannot be deleted.
	api.DeleteJSON("/api/v1/topics/" + dessin).AssertConflict()

	// The local API.
	ctx := client.Context()
	pages := cms.System("test").Collection("pages")
	r, err := pages.Locale("fr").Expand("topics").Get(ctx, id)
	if err != nil || r["topics"].([]store.Record)[0]["name"] != "Dessin" {
		t.Fatalf("in French = %v, %v", r, err)
	}
	found, err := pages.Locale("fr").Where("topics", pannier.Any, dessin).List(ctx)
	if err != nil || found.Total != 1 {
		t.Fatalf("filtered in French = %v, %v", found, err)
	}
	r, err = pages.Locale("*").Update(ctx, id, map[string]any{"topics": map[string]any{"fr": []string{design, dessin}}})
	if err != nil || !slices.Equal(r["topics"].(store.ByLocale)["fr"].([]string), []string{design, dessin}) {
		t.Fatalf("written in every locale = %v, %v", r, err)
	}

	// Typed queries.
	typedPage, err := pannier.Of[topicPage](cms.System("test")).Locale("fr").Expand("topics").Get(ctx, id)
	if err != nil || !slices.Equal(typedPage.Topics.IDs(), []string{design, dessin}) || typedPage.Topics[1].Value.Name != "Dessin" {
		t.Fatalf("typed in French = %+v, %v", typedPage, err)
	}
	typedPage, err = pannier.Of[topicPage](cms.System("test")).Locale("de").Get(ctx, id)
	if err != nil || len(typedPage.Topics) != 0 {
		t.Fatalf("typed in German = %+v, %v", typedPage, err)
	}
}

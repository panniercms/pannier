package schema_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/panniercms/pannier/schema"
)

// Search engine fields (ADR 0033).

func TestSEOAddsItsFields(t *testing.T) {
	articles := &schema.Collection{Name: "articles", SEO: &schema.SEO{Description: "body"}, Fields: []*schema.Field{
		schema.Text("title", schema.Localized),
		schema.RichText("body", schema.Localized),
		// A field written by hand is kept as declared.
		schema.Text("seo_title", schema.Max(70), schema.Label("Title in results")),
	}}
	settings := &schema.Collection{Name: "settings", Single: true, SiteSEO: &schema.SiteSEO{Name: "site_name"},
		Fields: []*schema.Field{schema.Text("site_name")}}
	reg, err := schema.NewRegistryWith(locales(schema.Locale{Code: "en"}, schema.Locale{Code: "fr"}), articles, settings)
	if err != nil {
		t.Fatal(err)
	}
	c := reg.Collection("articles")
	want := []string{"seo_title", "seo_description", "seo_image", "seo_canonical", "seo_noindex", "seo_nofollow"}
	if got := c.SEOFields(); !slices.Equal(got, want) {
		t.Fatalf("SEO fields = %v, want %v", got, want)
	}
	title := c.Field("seo_title")
	if title.Builtin() || title.MaxLength != 70 || title.Label != "Title in results" {
		t.Fatalf("the hand-written seo_title was changed: %+v", title)
	}
	desc := c.Field("seo_description")
	if !desc.Builtin() || !desc.Localized || desc.Section != schema.SEOSection || !desc.Collapsed {
		t.Fatalf("seo_description = %+v", desc)
	}
	if c.Field("seo_noindex").Localized || c.Field("seo_image").Kind != schema.KindMedia {
		t.Fatal("seo_noindex is one value for every locale and seo_image an image")
	}
	if reg.SiteSEO() != reg.Collection("settings") {
		t.Fatal("the settings hold the site's defaults")
	}
	tmpl := reg.Collection("settings").Field("seo_title_template")
	if tmpl == nil || tmpl.Default != schema.DefaultTitleTemplate {
		t.Fatalf("seo_title_template = %+v", tmpl)
	}

	// Checking the same collections again adds nothing.
	if _, err := schema.NewRegistryWith(locales(schema.Locale{Code: "en"}, schema.Locale{Code: "fr"}), articles, settings); err != nil {
		t.Fatal(err)
	}
	if got := reg.Collection("articles").SEOFields(); len(got) != len(want) {
		t.Fatalf("fields added twice: %v", got)
	}
}

func TestSEOIsChecked(t *testing.T) {
	notes := func(seo *schema.SEO, fields ...*schema.Field) *schema.Collection {
		return &schema.Collection{Name: "notes", SEO: seo, Fields: append([]*schema.Field{schema.Text("title")}, fields...)}
	}
	for _, c := range []struct {
		cs   []*schema.Collection
		want string
	}{
		{[]*schema.Collection{notes(&schema.SEO{}, schema.Integer("seo_title"))},
			"with SEO this name is the text field"},
		{[]*schema.Collection{notes(&schema.SEO{}, schema.Text("seo_noindex"))},
			"with SEO this name is the boolean field"},
		{[]*schema.Collection{notes(&schema.SEO{Description: "rank"}, schema.Integer("rank"))},
			"SEO.Description"},
		{[]*schema.Collection{notes(&schema.SEO{Description: "missing"})},
			"SEO.Description"},
		{[]*schema.Collection{notes(&schema.SEO{Image: "title"})},
			"SEO.Image"},
		{[]*schema.Collection{notes(&schema.SEO{Description: "secret"}, schema.Text("secret", schema.Private))},
			"private"},
		{[]*schema.Collection{{Name: "notes", SiteSEO: &schema.SiteSEO{}, Fields: []*schema.Field{schema.Text("title")}}},
			"single"},
		{[]*schema.Collection{
			{Name: "settings", Single: true, SiteSEO: &schema.SiteSEO{}, Fields: []*schema.Field{schema.Text("name")}},
			{Name: "other", Single: true, SiteSEO: &schema.SiteSEO{}, Fields: []*schema.Field{schema.Text("name")}},
		}, "SiteSEO"},
		{[]*schema.Collection{{Name: "settings", Single: true, SiteSEO: &schema.SiteSEO{Logo: "name"}, Fields: []*schema.Field{schema.Text("name")}}},
			"SiteSEO.Logo"},
		{[]*schema.Collection{{Name: "seo", Fields: []*schema.Field{schema.Text("name")}}},
			"seo"},
	} {
		_, err := schema.NewRegistry(c.cs...)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("got %v, want %q", err, c.want)
		}
	}
}

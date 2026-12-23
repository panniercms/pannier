package openapi_test

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/panniercms/pannier/internal/fixture"
	"github.com/panniercms/pannier/internal/golden"
	"github.com/panniercms/pannier/internal/openapi"
	"github.com/panniercms/pannier/schema"
)

func TestDocumentMatchesGolden(t *testing.T) {
	out, err := openapi.JSON(fixture.Registry(), openapi.Options{Version: "1.0.0", ImagePresets: []string{"thumbnail", "card", "share"}, Routed: fixture.Routed, Redirects: fixture.Redirects, Menus: fixture.Menus, Forms: true, Actions: fixture.Actions})
	if err != nil {
		t.Fatal(err)
	}
	golden.Assert(t, "blog.openapi.json", out)
}

func TestLocalizedDocumentMatchesGolden(t *testing.T) {
	out, err := openapi.JSON(fixture.LocalizedRegistry(), openapi.Options{Version: "1.0.0"})
	if err != nil {
		t.Fatal(err)
	}
	golden.Assert(t, "locales.openapi.json", out)
}

func TestDocumentShape(t *testing.T) {
	doc := openapi.Build(fixture.Registry(), openapi.Options{})
	paths := doc["paths"].(openapi.Object)
	for _, path := range []string{"/api/v1/articles", "/api/v1/articles/{id}", "/api/v1/articles/{id}/versions", "/api/v1/authors",
		"/api/v1/authors/{id}/publish", "/api/v1/authors/{id}/unpublish", "/api/v1/authors/{id}/schedule"} {
		if paths[path] == nil {
			t.Errorf("missing path %s", path)
		}
	}
	// Only collections with drafts are published.
	if paths["/api/v1/articles/{id}/publish"] != nil {
		t.Error("articles have no drafts, so nothing to publish")
	}
	schemas := doc["components"].(openapi.Object)["schemas"].(openapi.Object)
	input := schemas["ArticleInput"].(openapi.Object)
	if got, _ := json.Marshal(input["required"]); string(got) != `["title"]` {
		t.Errorf("ArticleInput.required = %s; fields with defaults or slug sources should be optional", got)
	}
}

// A field the application's code sets (schema.SetByCode, ADR 0050) is read
// only: in the record, marked readOnly and said so; not in the input.
func TestSetByCodeIsReadOnly(t *testing.T) {
	reg, err := schema.NewRegistry(&schema.Collection{Name: "bookings", Singular: "Booking", Fields: []*schema.Field{
		schema.Text("guest", schema.Required), schema.Decimal("total", 2, schema.SetByCode),
	}})
	if err != nil {
		t.Fatal(err)
	}
	schemas := openapi.Build(reg, openapi.Options{})["components"].(openapi.Object)["schemas"].(openapi.Object)
	total := schemas["Booking"].(openapi.Object)["properties"].(openapi.Object)["total"].(openapi.Object)
	if total["readOnly"] != true || !strings.Contains(fmt.Sprint(total["description"]), openapi.SetByCodeNote) {
		t.Errorf("record's total = %v", total)
	}
	if _, ok := schemas["BookingInput"].(openapi.Object)["properties"].(openapi.Object)["total"]; ok {
		t.Error("the input should leave the total out")
	}
}

// A localized field the application's code sets (schema.SetByCode) is
// in the records, read-only, and in no input, the every-locale input
// included. It used to stop the document with a panic.
func TestLocalizedFieldSetByCode(t *testing.T) {
	reg, err := schema.NewRegistryWith(schema.LocaleSettings{Locales: []schema.Locale{{Code: "en", Label: "English"}, {Code: "de", Label: "Deutsch"}}},
		&schema.Collection{Name: "tours", Singular: "Tour", Fields: []*schema.Field{
			schema.Text("title", schema.Required, schema.Localized),
			schema.LongText("summary", schema.Localized, schema.SetByCode),
		}})
	if err != nil {
		t.Fatal(err)
	}
	doc := openapi.Build(reg, openapi.Options{})
	schemas := doc["components"].(openapi.Object)["schemas"].(openapi.Object)
	for _, name := range []string{"TourInput", "TourAllLocalesInput"} {
		if _, ok := schemas[name].(openapi.Object)["properties"].(openapi.Object)["summary"]; ok {
			t.Errorf("%s takes summary, which code sets", name)
		}
	}
	for _, name := range []string{"Tour", "TourAllLocales"} {
		s, ok := schemas[name].(openapi.Object)["properties"].(openapi.Object)["summary"].(openapi.Object)
		if !ok {
			t.Fatalf("%s lacks summary", name)
		}
		if name == "Tour" && s["readOnly"] != true {
			t.Errorf("%s.summary is not read-only: %v", name, s)
		}
	}
}

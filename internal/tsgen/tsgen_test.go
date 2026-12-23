package tsgen_test

import (
	"strings"
	"testing"

	"github.com/panniercms/pannier/internal/fixture"
	"github.com/panniercms/pannier/internal/golden"
	"github.com/panniercms/pannier/internal/tsgen"
	"github.com/panniercms/pannier/schema"
)

func TestTypesMatchGolden(t *testing.T) {
	golden.Assert(t, "blog.ts", []byte(tsgen.GenerateWith(fixture.Registry(), tsgen.Options{ImagePresets: []string{"thumbnail", "card", "share"}, Routed: fixture.Routed, Redirects: fixture.Redirects, Menus: fixture.Menus, Forms: true, Actions: fixture.Actions})))
}

func TestLocalizedTypesMatchGolden(t *testing.T) {
	golden.Assert(t, "locales.ts", []byte(tsgen.Generate(fixture.LocalizedRegistry())))
}

func TestSelectBecomesUnion(t *testing.T) {
	out := tsgen.Generate(fixture.Registry())
	if !strings.Contains(out, `status: "draft" | "published";`) {
		t.Fatalf("select field should be a string union:\n%s", out)
	}
}

// A field the application's code sets (schema.SetByCode, ADR 0050) is
// readonly in the record's type and not in its input.
func TestSetByCodeIsReadOnly(t *testing.T) {
	reg, err := schema.NewRegistry(&schema.Collection{Name: "bookings", Singular: "Booking", Fields: []*schema.Field{
		schema.Text("guest", schema.Required), schema.Decimal("total", 2, schema.SetByCode),
	}})
	if err != nil {
		t.Fatal(err)
	}
	out := tsgen.Generate(reg)
	input := out[strings.Index(out, "export interface BookingInput"):]
	if !strings.Contains(out, "readonly total") || strings.Contains(input[:strings.Index(input, "}")], "total") {
		t.Fatalf("got:\n%s", out)
	}
}

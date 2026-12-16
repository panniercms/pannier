package schema_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/panniercms/pannier/schema"
)

func bookings() *schema.Collection {
	return &schema.Collection{
		Name: "bookings", Kind: schema.Data,
		Fields: []*schema.Field{
			schema.Sequence("reference", "BK-{yyyy}-{n:4}"),
			schema.Text("room", schema.Required),
			schema.Date("check_in", schema.Required),
			schema.Date("check_out", schema.Required),
			schema.Select("status", []string{"held", "cancelled"}),
			schema.Text("guest_name", schema.Localized),
		},
		Rules: []schema.WriteRule{schema.NoOverlap("room", "check_in", "check_out", schema.Unless(schema.Eq("status", "cancelled")))},
	}
}

func TestDataCollectionDefaults(t *testing.T) {
	c := bookings()
	c.Fields = c.Fields[:5]
	if _, err := schema.NewRegistry(c); err != nil {
		t.Fatal(err)
	}
	if !c.IsData() || c.HistoryKept() != schema.ChangesOnly || c.KeepsSnapshots() {
		t.Fatalf("got kind %q, history %q", c.Kind, c.HistoryKept())
	}
	// The first text field is the title: the reference.
	if c.TitleField != "reference" || !c.Field("reference").Unique {
		t.Fatalf("got title %q", c.TitleField)
	}
	content := &schema.Collection{Name: "pages", Fields: []*schema.Field{schema.Text("title")}}
	if _, err := schema.NewRegistry(content); err != nil {
		t.Fatal(err)
	}
	if content.IsData() || content.HistoryKept() != schema.FullHistory {
		t.Fatalf("got %q", content.HistoryKept())
	}
}

func TestDataCollectionsRefuseContentOptions(t *testing.T) {
	cases := []struct {
		name   string
		change func(c *schema.Collection)
		want   string
	}{
		{"drafts", func(c *schema.Collection) { c.Drafts = true }, "a data collection (Kind: schema.Data) holds records that are not content, so it cannot have Drafts"},
		{"seo", func(c *schema.Collection) { c.SEO = &schema.SEO{} }, "so it cannot have SEO"},
		{"site seo", func(c *schema.Collection) { c.SiteSEO = &schema.SiteSEO{} }, "so it cannot have SiteSEO"},
		{"tree", func(c *schema.Collection) { c.Tree = true }, "so it cannot have Tree"},
		{"single", func(c *schema.Collection) { c.Single = true }, "so it cannot have Single"},
		{"unknown kind", func(c *schema.Collection) { c.Kind = "app" }, `unknown Kind "app"`},
		{"unknown history", func(c *schema.Collection) { c.History = "none" }, `unknown History "none"`},
		{"changes only with drafts", func(c *schema.Collection) {
			c.Kind = schema.Content
			c.Drafts = true
			c.History = schema.ChangesOnly
			c.Rules = nil
			c.Fields = c.Fields[1:]
		},
			"its History cannot be schema.ChangesOnly"},
		{"rules with drafts", func(c *schema.Collection) { c.Kind = schema.Content; c.Drafts = true; c.Fields = c.Fields[1:] },
			"Rules need a collection without Drafts"},
		{"sequence with drafts", func(c *schema.Collection) { c.Kind = schema.Content; c.Drafts = true; c.Rules = nil },
			"a sequence numbers records as they are created, which needs a collection without drafts"},
		{"unnamed check", func(c *schema.Collection) {
			c.Rules = append(c.Rules, schema.CheckFunc(" ", func(context.Context, schema.Row) error { return nil }))
		}, "a rule needs a name"},
		{"empty rule", func(c *schema.Collection) { c.Rules = []schema.WriteRule{{}} }, "make rules with schema.NoOverlap or schema.CheckFunc"},
		{"group missing", func(c *schema.Collection) {
			c.Rules = []schema.WriteRule{schema.NoOverlap("table", "check_in", "check_out")}
		},
			`its group "table" is not a field of the collection`},
		{"localized group", func(c *schema.Collection) {
			c.Rules = []schema.WriteRule{schema.NoOverlap("guest_name", "check_in", "check_out")}
		}, `its group "guest_name" is localized`},
		{"mixed range", func(c *schema.Collection) {
			c.Fields = append(c.Fields, schema.DateTime("leaves_at"))
			c.Rules = []schema.WriteRule{schema.NoOverlap("room", "check_in", "leaves_at")}
		}, "must both be date, both date and time, or both whole number fields"},
		{"same field twice", func(c *schema.Collection) {
			c.Rules = []schema.WriteRule{schema.NoOverlap("room", "check_in", "check_in")}
		},
			"three different fields"},
		{"bad unless", func(c *schema.Collection) {
			c.Rules = []schema.WriteRule{schema.NoOverlap("room", "check_in", "check_out", schema.Unless(schema.Eq("colour", "red")))}
		}, `Unless: the rule names "colour"`},
		{"pattern without number", func(c *schema.Collection) { c.Fields[0] = schema.Sequence("reference", "BK-{yyyy}") },
			"must hold {n} or {n:W} once"},
		{"pattern with two numbers", func(c *schema.Collection) { c.Fields[0] = schema.Sequence("reference", "{n}-{n:3}") },
			"must hold {n} or {n:W} once"},
		{"unknown placeholder", func(c *schema.Collection) { c.Fields[0] = schema.Sequence("reference", "{n}-{month}") },
			"is not {n}, {n:W}, {yyyy} or {yy}"},
		{"too wide", func(c *schema.Collection) { c.Fields[0] = schema.Sequence("reference", "{n:20}") }, "pads to 1 to 12 digits"},
		{"stray brace", func(c *schema.Collection) { c.Fields[0] = schema.Sequence("reference", "BK}{n}") }, "has a brace outside a placeholder"},
		{"localized sequence", func(c *schema.Collection) {
			c.Fields[0] = schema.Sequence("reference", "{n}", schema.Localized)
		}, "cannot be localized"},
		{"sequence with a default", func(c *schema.Collection) { c.Fields[0] = schema.Sequence("reference", "{n}", schema.Default("1")) },
			"cannot have a default"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := bookings()
			tc.change(c)
			_, err := schema.NewRegistryWith(schema.LocaleSettings{Locales: []schema.Locale{{Code: "en"}, {Code: "fr"}}}, c)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("got %v, want %q", err, tc.want)
			}
		})
	}
}

func TestSequenceValues(t *testing.T) {
	at := time.Date(2026, 5, 12, 23, 30, 0, 0, time.FixedZone("", -2*3600))
	cases := map[string]string{
		"BK-{yyyy}-{n:4}": "BK-2026-0042",
		"{yy}/{n}":        "26/42",
		"INV{n:2}":        "INV42",
		"{n:1}":           "42",
	}
	for pattern, want := range cases {
		f := schema.Sequence("reference", pattern)
		if got := f.SequenceValue(42, at.Add(-24*time.Hour)); got != want {
			t.Errorf("%s: got %q, want %q", pattern, got, want)
		}
	}
	c := &schema.Collection{Name: "orders", Fields: []*schema.Field{schema.Sequence("number", "{n}"), schema.Sequence("invoice", "{yyyy}-{n}")}}
	if _, err := schema.NewRegistry(c); err != nil {
		t.Fatal(err)
	}
	// The year is UTC's: 23:30 at -02:00 is the next day, in 2027 here.
	newYear := time.Date(2026, 12, 31, 23, 30, 0, 0, time.FixedZone("", -2*3600))
	if got := c.SequenceCounter(c.Field("invoice"), newYear); got != "orders.invoice.2027" {
		t.Fatalf("got %q", got)
	}
	if got := c.SequenceCounter(c.Field("number"), newYear); got != "orders.number" {
		t.Fatalf("got %q", got)
	}
}

// A field set by actions or by code (ADR 0050) and a value used in code
// are checked at start: where they apply, and that a new record has a value to take.
func TestSetByActionsSetByCodeAndUsedInCodeAreChecked(t *testing.T) {
	ok := bookings()
	ok.Fields[4] = schema.Select("status", []string{"held", "cancelled"}, schema.Default("held"), schema.Required, schema.SetByActions)
	ok.Fields = append(ok.Fields, schema.Slug("key", "room", schema.UsedInCode), schema.Decimal("total", 2, schema.SetByCode))
	if _, err := schema.NewRegistryWith(schema.LocaleSettings{Locales: []schema.Locale{{Code: "en"}, {Code: "fr"}}}, ok); err != nil {
		t.Fatal(err)
	}
	if got := ok.ActionFields(); len(got) != 1 || got[0].Name != "status" {
		t.Fatalf("got %v", got)
	}
	if got := ok.CodeFields(); len(got) != 1 || got[0].Name != "total" {
		t.Fatalf("got %v", got)
	}

	cases := []struct {
		name   string
		change func(c *schema.Collection)
		want   string
	}{
		{"required without a default", func(c *schema.Collection) {
			c.Fields[4] = schema.Select("status", []string{"held", "cancelled"}, schema.Required, schema.SetByActions)
		}, "a required field set by actions needs a Default"},
		{"on a sequence", func(c *schema.Collection) {
			c.Fields[0] = schema.Sequence("reference", "{n}", schema.SetByActions)
		}, "a sequence is filled in by Pannier, so SetByActions does not apply"},
		{"on a sub-field", func(c *schema.Collection) {
			c.Fields = append(c.Fields, schema.Group("extras", []*schema.Field{schema.Text("name", schema.SetByActions)}))
		}, "SetByActions applies to a collection's own fields"},
		{"set by code, required without a default", func(c *schema.Collection) {
			c.Fields = append(c.Fields, schema.Decimal("total", 2, schema.Required, schema.SetByCode))
		}, "a required field set by code needs a Default"},
		{"set by code on a sequence", func(c *schema.Collection) {
			c.Fields[0] = schema.Sequence("reference", "{n}", schema.SetByCode)
		}, "a sequence is filled in by Pannier, so SetByCode does not apply"},
		{"set by code and by actions", func(c *schema.Collection) {
			c.Fields[4] = schema.Select("status", []string{"held", "cancelled"}, schema.SetByActions, schema.SetByCode)
		}, "set by actions or by code, not both"},
		{"set by code on a sub-field", func(c *schema.Collection) {
			c.Fields = append(c.Fields, schema.Group("extras", []*schema.Field{schema.Text("name", schema.SetByCode)}))
		}, "SetByCode applies to a collection's own fields"},
		{"used in code on a number", func(c *schema.Collection) {
			c.Fields = append(c.Fields, schema.Integer("code", schema.UsedInCode))
		}, "UsedInCode applies to text and slug fields, not to integer fields"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := bookings()
			tc.change(c)
			_, err := schema.NewRegistryWith(schema.LocaleSettings{Locales: []schema.Locale{{Code: "en"}, {Code: "fr"}}}, c)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("got %v, want %q", err, tc.want)
			}
		})
	}
	single := &schema.Collection{Name: "site", Single: true, Fields: []*schema.Field{
		schema.Text("title"), schema.Select("mode", []string{"a", "b"}, schema.SetByActions),
	}}
	if _, err := schema.NewRegistry(single); err == nil || !strings.Contains(err.Error(), "SetByActions needs a collection of records") {
		t.Fatalf("got %v", err)
	}
}

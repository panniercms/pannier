package schema_test

import (
	"strings"
	"testing"

	"github.com/panniercms/pannier/schema"
)

// The admin layout options: Section, Sidebar and Collapsed.

func TestLayoutOptionsAreKept(t *testing.T) {
	c := &schema.Collection{Name: "products", Fields: []*schema.Field{
		schema.Text("title", schema.Required, schema.Section("Content")),
		schema.Decimal("price", 2, schema.Section("Pricing")),
		schema.Decimal("compare_at", 2, schema.Section("Pricing"), schema.Collapsed),
		schema.Text("vendor", schema.Sidebar),
		schema.Text("type", schema.Sidebar, schema.Section("Organisation")),
	}}
	if _, err := schema.NewRegistry(c); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]struct {
		section            string
		sidebar, collapsed bool
	}{
		"title":      {section: "Content"},
		"price":      {section: "Pricing"},
		"compare_at": {section: "Pricing", collapsed: true},
		"vendor":     {sidebar: true},
		"type":       {section: "Organisation", sidebar: true},
	} {
		f := c.Field(name)
		if f.Section != want.section || f.Sidebar != want.sidebar || f.Collapsed != want.collapsed {
			t.Errorf("%s: section %q, sidebar %v, collapsed %v; want %+v", name, f.Section, f.Sidebar, f.Collapsed, want)
		}
	}
}

func TestLayoutOptionsAreChecked(t *testing.T) {
	cases := map[string]*schema.Collection{
		"a required field cannot be collapsed": {Name: "things", Fields: []*schema.Field{
			schema.Text("title"), schema.Text("code", schema.Required, schema.Collapsed),
		}},
		"a sidebar field cannot be collapsed": {Name: "things", Fields: []*schema.Field{
			schema.Text("title"), schema.Text("note", schema.Sidebar, schema.Collapsed),
		}},
		"a section needs a title": {Name: "things", Fields: []*schema.Field{
			schema.Text("title"), schema.Text("note", schema.Section("  ")),
		}},
		"the title field is the editor's heading": {Name: "things", Fields: []*schema.Field{
			schema.Text("title", schema.Sidebar),
		}},
		"a sub-field of an item cannot have them": {Name: "things", Fields: []*schema.Field{
			schema.Text("title"),
			schema.Group("faq", []*schema.Field{schema.Text("question", schema.Section("FAQ"))}),
		}},
	}
	for want, c := range cases {
		_, err := schema.NewRegistry(c)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: got error %v", want, err)
		}
	}

	// A title that is not text is not the heading, so it may go anywhere.
	c := &schema.Collection{Name: "events", TitleField: "day", Fields: []*schema.Field{
		schema.Date("day", schema.Sidebar),
	}}
	if _, err := schema.NewRegistry(c); err != nil {
		t.Fatal(err)
	}
}

// The admin table's columns option.

func TestColumnsAreChecked(t *testing.T) {
	fields := func() []*schema.Field {
		return []*schema.Field{
			schema.Text("title"),
			schema.RichText("body"),
			schema.Select("status", []string{"draft", "live"}),
			schema.Group("faq", []*schema.Field{schema.Text("question")}),
			schema.Integer("rank"),
		}
	}
	cases := map[string][]string{
		"is not a field of the collection": {"status", "price"},
		"is listed twice":                  {"status", "status"},
		"is the title field":               {"title"},
		"a richtext field":                 {"body"},
		"a group field":                    {"faq"},
	}
	for want, columns := range cases {
		_, err := schema.NewRegistry(&schema.Collection{Name: "things", Fields: fields(), Columns: columns})
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: got error %v", want, err)
		}
	}
	c := &schema.Collection{Name: "things", Fields: fields(), Columns: []string{"rank", "status"}}
	if _, err := schema.NewRegistry(c); err != nil {
		t.Fatal(err)
	}
	if got := c.DefaultColumns(); strings.Join(got, ",") != "rank,status" {
		t.Errorf("columns %v, want the ones given, in their order", got)
	}
}

func TestDefaultColumnsAreShortFieldsInOrder(t *testing.T) {
	c := &schema.Collection{Name: "things", Fields: []*schema.Field{
		schema.Text("title"),
		schema.Text("subtitle"),
		schema.Relations("tags", "tags"),
		schema.RichText("body"),
		schema.Boolean("featured"),
		schema.Date("day"),
		schema.Integer("rank"),
	}}
	tags := &schema.Collection{Name: "tags", Fields: []*schema.Field{schema.Text("name")}}
	if _, err := schema.NewRegistry(c, tags); err != nil {
		t.Fatal(err)
	}
	if got := c.DefaultColumns(); strings.Join(got, ",") != "tags,featured,day" {
		t.Errorf("columns %v, want tags, featured and day", got)
	}
	if got := tags.DefaultColumns(); len(got) != 0 {
		t.Errorf("columns %v, want none", got)
	}
}

// Tabs and half widths (ADR 0041, phase 1).

func TestTabsAndHalvesAreKept(t *testing.T) {
	c := &schema.Collection{Name: "products", FirstTab: "Product", Fields: []*schema.Field{
		schema.Text("title", schema.Required),
		schema.Text("first", schema.Half),
		schema.Text("last", schema.Half),
		schema.Decimal("price", 2, schema.Tab("Pricing"), schema.Section("Regular"), schema.Half),
		schema.Text("currency", schema.Tab("Pricing"), schema.Section("Regular"), schema.Half),
		schema.Decimal("sale_price", 2, schema.Tab("Pricing"), schema.Section("Offer"), schema.Collapsed),
		schema.Group("contacts", []*schema.Field{
			schema.Text("name", schema.Half), schema.Email("email", schema.Half),
		}),
		schema.Relations("tags", "tags", schema.Sidebar),
	}}
	tags := &schema.Collection{Name: "tags", Fields: []*schema.Field{schema.Text("name")}}
	if _, err := schema.NewRegistry(c, tags); err != nil {
		t.Fatal(err)
	}
	if !c.UsesTabs() || tags.UsesTabs() {
		t.Errorf("UsesTabs: products %v, tags %v; want true, false", c.UsesTabs(), tags.UsesTabs())
	}
	if f := c.Field("price"); f.Tab != "Pricing" || f.Section != "Regular" || !f.Half {
		t.Errorf("price: tab %q, section %q, half %v", f.Tab, f.Section, f.Half)
	}
	if f := c.Field("contacts").Fields[1]; !f.Half {
		t.Error("a group's sub-field lost Half")
	}
	if c.FirstTab != "Product" {
		t.Errorf("FirstTab %q", c.FirstTab)
	}
}

func TestTabsAndHalvesAreChecked(t *testing.T) {
	tags := func() *schema.Collection {
		return &schema.Collection{Name: "tags", Fields: []*schema.Field{schema.Text("name")}}
	}
	cases := map[string]*schema.Collection{
		"a sidebar field cannot have a tab": {Name: "things", Fields: []*schema.Field{
			schema.Text("title"), schema.Text("note", schema.Sidebar, schema.Tab("Extra")),
		}},
		"a tab needs a title": {Name: "things", Fields: []*schema.Field{
			schema.Text("title"), schema.Text("note", schema.Tab(" ")),
		}},
		"FirstTab needs a title": {Name: "things", FirstTab: " ", Fields: []*schema.Field{
			schema.Text("title"), schema.Text("note", schema.Tab("Extra")),
		}},
		"but no field has a tab": {Name: "things", FirstTab: "Main", Fields: []*schema.Field{
			schema.Text("title"), schema.Text("note"),
		}},
		"a sub-field of an item cannot have them": {Name: "things", Fields: []*schema.Field{
			schema.Text("title"),
			schema.Group("faq", []*schema.Field{schema.Text("question", schema.Tab("FAQ"))}),
		}},
		"a richtext field is always full width": {Name: "things", Fields: []*schema.Field{
			schema.Text("title"), schema.RichText("body", schema.Half),
		}},
		"a json field is always full width": {Name: "things", Fields: []*schema.Field{
			schema.Text("title"), schema.JSON("data", schema.Half),
		}},
		"a group field is always full width": {Name: "things", Fields: []*schema.Field{
			schema.Text("title"), schema.Group("faq", []*schema.Field{schema.Text("question")}, schema.Half),
		}},
		"a blocks field is always full width": {Name: "things", Fields: []*schema.Field{
			schema.Text("title"),
			schema.Blocks("sections", []*schema.Block{{Name: "text", Fields: []*schema.Field{schema.Text("heading")}}}, schema.Half),
		}},
		"a richtext field is always full width, so it cannot be half width": {Name: "things", Fields: []*schema.Field{
			schema.Text("title"),
			schema.Group("faq", []*schema.Field{schema.RichText("answer", schema.Half)}),
		}},
		"a sidebar field is always full width": {Name: "things", Fields: []*schema.Field{
			schema.Text("title"), schema.Text("note", schema.Sidebar, schema.Half),
		}},
		"the search engine fields have a tab of their own": {Name: "things", SEO: &schema.SEO{}, Fields: []*schema.Field{
			schema.Text("title"), schema.Text("seo_title", schema.Tab("Search")),
		}},
	}
	for want, c := range cases {
		_, err := schema.NewRegistry(c, tags())
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: got error %v", want, err)
		}
	}
}

// PageLayout (ADR 0032, phase 3) marks one blocks field as a page's main
// content.

func TestPageLayoutIsChecked(t *testing.T) {
	hero := &schema.Block{Name: "hero", Fields: []*schema.Field{schema.Text("heading")}}
	blocks := func(name string, opts ...schema.Option) *schema.Field {
		return schema.Blocks(name, []*schema.Block{hero}, opts...)
	}
	c := &schema.Collection{Name: "pages", Fields: []*schema.Field{
		schema.Text("title"), blocks("sections", schema.PageLayout), blocks("aside"),
	}}
	if _, err := schema.NewRegistry(c); err != nil {
		t.Fatal(err)
	}
	if !c.Field("sections").PageLayout || c.Field("aside").PageLayout {
		t.Error("PageLayout should mark sections only")
	}

	cases := map[string]*schema.Collection{
		"PageLayout marks a blocks field, not a text field": {Name: "things", Fields: []*schema.Field{
			schema.Text("title", schema.PageLayout),
		}},
		"both have PageLayout": {Name: "things", Fields: []*schema.Field{
			schema.Text("title"), blocks("a", schema.PageLayout), blocks("b", schema.PageLayout),
		}},
		"cannot be in the sidebar or collapsed": {Name: "things", Fields: []*schema.Field{
			schema.Text("title"), blocks("a", schema.PageLayout, schema.Collapsed),
		}},
		"a rule cannot hide it": {Name: "things", Fields: []*schema.Field{
			schema.Boolean("built"), schema.Text("title"),
			blocks("a", schema.PageLayout, schema.When(schema.Eq("built", true))),
		}},
		"a sub-field of an item cannot have it": {Name: "things", Fields: []*schema.Field{
			schema.Text("title"),
			schema.Group("parts", []*schema.Field{blocks("inner", schema.PageLayout)}),
		}},
	}
	for want, c := range cases {
		_, err := schema.NewRegistry(c)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: got error %v", want, err)
		}
	}
}

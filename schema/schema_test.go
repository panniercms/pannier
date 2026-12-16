package schema_test

import (
	"encoding/json"
	"math"
	"strings"
	"testing"

	"github.com/panniercms/pannier/schema"
)

func articles() (*schema.Registry, *schema.Collection) {
	authors := &schema.Collection{Name: "authors", Fields: []*schema.Field{schema.Text("name", schema.Required)}}
	articles := &schema.Collection{
		Name:     "articles",
		Singular: "Article",
		Fields: []*schema.Field{
			schema.Text("title", schema.Required, schema.Max(20)),
			schema.Slug("slug", "title", schema.Unique),
			schema.LongText("body"),
			schema.Select("status", []string{"draft", "published"}, schema.Default("draft"), schema.Required),
			schema.Boolean("featured"),
			schema.Integer("reading_minutes"),
			schema.Relation("author", "authors"),
		},
	}
	reg, err := schema.NewRegistry(authors, articles)
	if err != nil {
		panic(err)
	}
	return reg, articles
}

func TestRegistryFillsDefaults(t *testing.T) {
	_, c := articles()
	if c.Label != "Articles" || c.TitleField != "title" {
		t.Fatalf("got label %q, title field %q", c.Label, c.TitleField)
	}
	if c.Field("reading_minutes").Label != "Reading minutes" {
		t.Fatalf("got field label %q", c.Field("reading_minutes").Label)
	}
}

func TestRegistryAcceptsSingleCollections(t *testing.T) {
	settings := &schema.Collection{Name: "settings", Label: "Site settings", Single: true, Fields: []*schema.Field{
		schema.Text("site_name", schema.Required),
	}}
	// Relations may point at a single collection.
	pages := &schema.Collection{Name: "pages", Fields: []*schema.Field{
		schema.Text("title"), schema.Relation("settings", "settings"),
	}}
	reg, err := schema.NewRegistry(settings, pages)
	if err != nil {
		t.Fatal(err)
	}
	c := reg.Collection("settings")
	if !c.Single || c.Singular != "Site settings" || c.TitleField != "site_name" {
		t.Fatalf("got single %v, singular %q, title field %q", c.Single, c.Singular, c.TitleField)
	}
	if reg.Collection("pages").Single {
		t.Fatal("collections are not single unless they say so")
	}
}

func TestRegistryRejectsBadDefinitions(t *testing.T) {
	cases := map[string]*schema.Collection{
		"snake_case":   {Name: "Articles", Fields: []*schema.Field{schema.Text("title")}},
		"reserved":     {Name: "pannier_things", Fields: []*schema.Field{schema.Text("title")}},
		"system field": {Name: "things", Fields: []*schema.Field{schema.Text("created_at")}},
		// A system key starts with "_", which no field name can.
		"start with a letter": {Name: "things", Fields: []*schema.Field{schema.Text("_created_at")}},
		"defined twice":       {Name: "things", Fields: []*schema.Field{schema.Text("a"), schema.Text("a")}},
		"target":              {Name: "things", Fields: []*schema.Field{schema.Relation("owner", "people")}},
		"slug source":         {Name: "things", Fields: []*schema.Field{schema.Slug("slug", "missing")}},
		"at least one option": {Name: "things", Fields: []*schema.Field{schema.Select("status", nil)}},
		"default value":       {Name: "things", Fields: []*schema.Field{schema.Select("status", []string{"a"}, schema.Default("b"))}},
		"cannot be unique":    {Name: "settings", Single: true, Fields: []*schema.Field{schema.Text("site_name", schema.Unique)}},
	}
	for want, c := range cases {
		_, err := schema.NewRegistry(c)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: got error %v", want, err)
		}
	}
}

func TestValidateCreateAppliesDefaultsAndSlugs(t *testing.T) {
	_, c := articles()
	values, errs := c.Validate(map[string]any{"title": "Hello, World!", "reading_minutes": float64(4)}, schema.Create, nil)
	if len(errs) > 0 {
		t.Fatalf("unexpected errors: %v", errs)
	}
	want := map[string]any{"title": "Hello, World!", "slug": "hello-world", "status": "draft", "featured": false, "reading_minutes": int64(4)}
	for key, v := range want {
		if values[key] != v {
			t.Errorf("%s: got %#v, want %#v", key, values[key], v)
		}
	}
}

func TestValidateReportsEachProblem(t *testing.T) {
	_, c := articles()
	_, errs := c.Validate(map[string]any{
		"title":    strings.Repeat("x", 21),
		"slug":     "Not A Slug",
		"status":   "archived",
		"featured": "maybe",
		"author":   "42",
		"id":       "abc",
		"colour":   "red",
	}, schema.Create, nil)

	want := map[string]string{
		"title":    "must not be longer than 20 characters",
		"slug":     "lower-case letters",
		"status":   "must be one of: draft, published",
		"featured": "true or false",
		"author":   "ID of a record",
		"id":       "managed by Pannier",
		"colour":   "does not exist in articles",
	}
	for field, text := range want {
		messages := errs.Messages(field)
		if len(messages) != 1 || !strings.Contains(messages[0], text) {
			t.Errorf("%s: got %v, want a message containing %q", field, messages, text)
		}
	}
}

func TestValidateRequired(t *testing.T) {
	_, c := articles()
	_, errs := c.Validate(map[string]any{"title": "  "}, schema.Create, nil)
	if got := errs.Messages("title"); len(got) != 1 || got[0] != "The title field is required." {
		t.Fatalf("got %v", got)
	}
}

func TestValidateUpdateIsPartial(t *testing.T) {
	_, c := articles()
	current := map[string]any{"title": "Old title", "slug": "old-title", "status": "draft"}

	values, errs := c.Validate(map[string]any{"body": "New body"}, schema.Update, current)
	if len(errs) > 0 || len(values) != 1 || values["body"] != "New body" {
		t.Fatalf("got values %v, errors %v", values, errs)
	}

	values, errs = c.Validate(map[string]any{"slug": ""}, schema.Update, current)
	if len(errs) > 0 || values["slug"] != "old-title" {
		t.Fatalf("emptied slug should regenerate from the current title, got %v %v", values, errs)
	}

	_, errs = c.Validate(map[string]any{"title": nil}, schema.Update, current)
	if errs.Messages("title") == nil {
		t.Fatal("emptying a required field should fail")
	}
}

func TestSlugify(t *testing.T) {
	cases := map[string]string{
		"Hello, World!":        "hello-world",
		"Crème Brûlée, Again!": "creme-brulee-again",
		"  --Already-a-slug--": "already-a-slug",
		"Ελληνικά":             "",
		"Go 1.27 is out":       "go-1-27-is-out",
	}
	for in, want := range cases {
		if got := schema.Slugify(in); got != want {
			t.Errorf("Slugify(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestReferencesTo(t *testing.T) {
	reg, _ := articles()
	refs := reg.ReferencesTo("authors")
	if len(refs) != 1 || refs[0].Collection.Name != "articles" || refs[0].Field.Name != "author" {
		t.Fatalf("got %v", refs)
	}
}

func TestValidateDecimalsAndDates(t *testing.T) {
	c := &schema.Collection{Name: "products", Fields: []*schema.Field{
		schema.Text("name"),
		schema.Decimal("price", 2),
		schema.Decimal("stock", 0),
		schema.Date("launch"),
		schema.DateTime("published_at"),
	}}
	if _, err := schema.NewRegistry(c); err != nil {
		t.Fatal(err)
	}

	good := []struct {
		field string
		in    any
		want  any
	}{
		{"price", "19.9", "19.90"},
		{"price", float64(5), "5.00"},
		{"price", "-0.50", "-0.50"},
		{"price", "-0", "0.00"},
		{"price", "007.10", "7.10"},
		{"price", ".5", "0.50"},
		{"price", "", nil},
		{"stock", "12", "12"},
		{"stock", "12.000", "12"},
		{"launch", "2026-03-01", "2026-03-01"},
		{"published_at", "2026-03-01T09:30:00.75+02:00", "2026-03-01T07:30:00Z"},
		{"published_at", nil, nil},
	}
	for _, tc := range good {
		values, errs := c.Validate(map[string]any{tc.field: tc.in}, schema.Update, schema.Values{})
		if errs != nil {
			t.Errorf("%s=%v: unexpected error %v", tc.field, tc.in, errs.All())
			continue
		}
		if values[tc.field] != tc.want {
			t.Errorf("%s=%v: got %#v, want %#v", tc.field, tc.in, values[tc.field], tc.want)
		}
	}

	bad := []struct {
		field string
		in    any
		text  string
	}{
		{"price", "19.999", "at most 2 digits after the point"},
		{"price", "abc", "must be a number, such as 19.99"},
		{"price", "1e5", "must be a number"},
		{"price", strings.Repeat("9", 17), "at most 16 digits before the point"},
		{"price", true, "must be a number"},
		{"stock", "1.5", "must be a whole number"},
		{"launch", "2026-02-30", "must be a date"},
		{"launch", "01/03/2026", "must be a date"},
		{"published_at", "2026-03-01T09:30", "UTC offset"},
	}
	for _, tc := range bad {
		_, errs := c.Validate(map[string]any{tc.field: tc.in}, schema.Update, schema.Values{})
		messages := errs.Messages(tc.field)
		if len(messages) != 1 || !strings.Contains(messages[0], tc.text) {
			t.Errorf("%s=%v: got %v, want a message containing %q", tc.field, tc.in, messages, tc.text)
		}
	}
}

func TestRegistryRejectsTooManyPlaces(t *testing.T) {
	c := &schema.Collection{Name: "products", Fields: []*schema.Field{schema.Decimal("price", 11)}}
	if _, err := schema.NewRegistry(c); err == nil || !strings.Contains(err.Error(), "0 to 10 places") {
		t.Fatalf("got %v", err)
	}
}

func TestValidateJSONEmailURLAndColor(t *testing.T) {
	c := &schema.Collection{Name: "sites", Fields: []*schema.Field{
		schema.Text("name"),
		schema.JSON("settings"),
		schema.Email("contact", schema.Max(30)),
		schema.URL("website"),
		schema.Color("brand"),
	}}
	if _, err := schema.NewRegistry(c); err != nil {
		t.Fatal(err)
	}

	good := []struct {
		field string
		in    any
		want  any
	}{
		{"contact", "  Ada@Example.com ", "Ada@Example.com"},
		{"contact", "", nil},
		{"website", " https://example.com/a?b=1 ", "https://example.com/a?b=1"},
		{"website", "HTTP://example.com", "HTTP://example.com"},
		{"brand", "#ABC", "#aabbcc"},
		{"brand", "#1A2b3C", "#1a2b3c"},
		{"brand", " #fff ", "#ffffff"},
		{"brand", nil, nil},
	}
	for _, tc := range good {
		values, errs := c.Validate(map[string]any{tc.field: tc.in}, schema.Update, schema.Values{})
		if errs != nil {
			t.Errorf("%s=%v: unexpected error %v", tc.field, tc.in, errs.All())
			continue
		}
		if values[tc.field] != tc.want {
			t.Errorf("%s=%v: got %#v, want %#v", tc.field, tc.in, values[tc.field], tc.want)
		}
	}

	bad := []struct {
		field string
		in    any
		text  string
	}{
		{"contact", "Ada <ada@example.com>", "must be an email address"},
		{"contact", "ada", "must be an email address"},
		{"contact", "a@b.co, c@d.co", "must be an email address"},
		{"contact", "someone.with.a.long.name@example.com", "not be longer than 30"},
		{"contact", 5, "must be text"},
		{"website", "example.com", "must be a full address starting with http:// or https://"},
		{"website", "ftp://example.com", "starting with http:// or https://"},
		{"website", "https://", "starting with http:// or https://"},
		{"website", "/relative/path", "starting with http:// or https://"},
		{"website", "javascript:alert(1)", "starting with http:// or https://"},
		{"website", "https://exa mple.com", "starting with http:// or https://"},
		{"brand", "red", "must be a colour"},
		{"brand", "#12345", "must be a colour"},
		{"brand", "123456", "must be a colour"},
		{"brand", "#ggg", "must be a colour"},
	}
	for _, tc := range bad {
		_, errs := c.Validate(map[string]any{tc.field: tc.in}, schema.Update, schema.Values{})
		messages := errs.Messages(tc.field)
		if len(messages) != 1 || !strings.Contains(messages[0], tc.text) {
			t.Errorf("%s=%v: got %v, want a message containing %q", tc.field, tc.in, messages, tc.text)
		}
	}

	for _, in := range []any{
		map[string]any{"a": []any{1.5, "x", nil, true}},
		[]any{},
		float64(3),
		"text",
		true,
	} {
		values, errs := c.Validate(map[string]any{"settings": in}, schema.Update, schema.Values{})
		if errs != nil {
			t.Errorf("settings=%v: unexpected error %v", in, errs.All())
			continue
		}
		want, _ := json.Marshal(in)
		if got, _ := values["settings"].(json.RawMessage); string(got) != string(want) {
			t.Errorf("settings=%v: got %s, want %s", in, got, want)
		}
	}
	// A value JSON cannot hold is rejected with a plain message.
	_, errs := c.Validate(map[string]any{"settings": math.NaN()}, schema.Update, schema.Values{})
	if m := errs.Messages("settings"); len(m) != 1 || !strings.Contains(m[0], "The settings field is not valid JSON") {
		t.Errorf("got %v", m)
	}
}

func TestRegistryChecksNewKindDefaults(t *testing.T) {
	for name, f := range map[string]*schema.Field{
		"email":      schema.Email("contact", schema.Default("nope")),
		"http":       schema.URL("website", schema.Default("example.com")),
		"colour":     schema.Color("brand", schema.Default("blue")),
		"unique":     schema.JSON("settings", schema.Unique),
		"colour max": schema.Color("brand", schema.Max(3)),
	} {
		c := &schema.Collection{Name: "sites", Fields: []*schema.Field{f}}
		if _, err := schema.NewRegistry(c); err == nil {
			t.Errorf("%s: expected the registry to refuse the field", name)
		}
	}
	ok := &schema.Collection{Name: "sites", Fields: []*schema.Field{
		schema.Color("brand", schema.Default("#FFF")), schema.JSON("settings", schema.Default(map[string]any{"a": 1})),
	}}
	if _, err := schema.NewRegistry(ok); err != nil {
		t.Fatal(err)
	}
}

// UploadFolder (ADR 0044) suits fields that upload files, and needs a path
// the media library takes.
func TestUploadFolder(t *testing.T) {
	ok := &schema.Collection{Name: "things", Fields: []*schema.Field{
		schema.Media("cover", schema.UploadFolder("Covers")),
		schema.RichText("body", schema.AllowImages, schema.UploadFolder("Campaigns / Spring")),
		schema.Link("file", schema.LinkKinds(schema.LinkMedia), schema.UploadFolder("Files")),
		schema.Group("gallery", []*schema.Field{schema.Media("image", schema.UploadFolder("Gallery"))}),
	}}
	if _, err := schema.NewRegistry(ok); err != nil {
		t.Fatal(err)
	}
	bad := map[string]*schema.Field{
		"has an upload folder":    schema.Text("title", schema.UploadFolder("X")),
		"has an upload folder ":   schema.RichText("body", schema.UploadFolder("X")),
		"has an upload folder  ":  schema.Link("cta", schema.LinkKinds(schema.LinkURL), schema.UploadFolder("X")),
		"empty folder name":       schema.Media("a", schema.UploadFolder("Covers//2027")),
		"more than 8 folders":     schema.Media("b", schema.UploadFolder(strings.Repeat("a/", 8)+"a")),
		"longer than 100":         schema.Media("c", schema.UploadFolder(strings.Repeat("x", 101))),
		"has a control character": schema.Media("d", schema.UploadFolder("Co\nvers")),
	}
	for want, f := range bad {
		_, err := schema.NewRegistry(&schema.Collection{Name: "things", Fields: []*schema.Field{f}})
		if err == nil || !strings.Contains(err.Error(), strings.TrimSpace(want)) {
			t.Errorf("%s: got error %v", want, err)
		}
	}
	names, err := schema.SplitFolderPath(" Campaigns / Spring ")
	if err != nil || strings.Join(names, "|") != "Campaigns|Spring" {
		t.Errorf("SplitFolderPath = %v, %v", names, err)
	}
}

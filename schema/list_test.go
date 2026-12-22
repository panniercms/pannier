package schema_test

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/panniercms/pannier/richtext"
	"github.com/panniercms/pannier/schema"
)

var (
	hero = &schema.Block{Name: "hero", Fields: []*schema.Field{
		schema.Text("heading", schema.Required, schema.Max(20)),
		schema.Slug("anchor", "heading"),
		schema.Media("image", schema.Accept("image/*")),
	}}
	gallery = &schema.Block{Name: "gallery", Fields: []*schema.Field{
		schema.Group("images", []*schema.Field{
			schema.Media("image", schema.Required),
			schema.Text("caption"),
		}, schema.MaxItems(2)),
	}}
	featured = &schema.Block{Name: "featured", Fields: []*schema.Field{
		schema.Relations("articles", "articles", schema.Required),
	}}
)

func pages(t *testing.T) *schema.Collection {
	t.Helper()
	pages := &schema.Collection{Name: "pages", Fields: []*schema.Field{
		schema.Text("title", schema.Required),
		schema.Blocks("sections", []*schema.Block{hero, gallery, featured}, schema.MaxItems(5)),
		schema.Group("faq", []*schema.Field{
			schema.Text("question", schema.Required),
			schema.RichText("answer"),
			schema.Integer("position", schema.Default(1)),
			schema.Decimal("price", 2),
		}, schema.MinItems(2)),
	}}
	articles := &schema.Collection{Name: "articles", Fields: []*schema.Field{schema.Text("title")}}
	if _, err := schema.NewRegistry(articles, pages); err != nil {
		t.Fatal(err)
	}
	return pages
}

const (
	id1 = "0193a1b2-c3d4-7e5f-8a9b-0c1d2e3f4a5b"
	id2 = "0193a1b2-c3d4-7e5f-8a9b-0c1d2e3f4a5c"
)

func TestListsAreDeclaredWithSubFieldsAndBlocks(t *testing.T) {
	c := pages(t)
	sections := c.Field("sections")
	if !sections.IsList() || sections.Sortable() || !sections.HasColumn() || sections.ItemLimit() != 5 {
		t.Fatalf("sections: list %v, sortable %v, column %v, limit %d", sections.IsList(), sections.Sortable(), sections.HasColumn(), sections.ItemLimit())
	}
	if c.Field("faq").ItemLimit() != schema.DefaultMaxItems || hero.Label != "Hero" {
		t.Fatalf("defaults: limit %d, label %q", c.Field("faq").ItemLimit(), hero.Label)
	}
	var paths []string
	for _, it := range c.ItemReferences() {
		paths = append(paths, it.Path)
	}
	if got := strings.Join(paths, ","); got != "sections.image,sections.images.image,sections.articles" {
		t.Fatalf("item references = %s", got)
	}
}

func TestRegistryRejectsBadLists(t *testing.T) {
	text := func() *schema.Field { return schema.Text("label") }
	deep := schema.Group("level2", []*schema.Field{schema.Group("level3", []*schema.Field{text()})})
	cases := map[string]*schema.Field{
		"cannot hold another list":                        schema.Group("level1", []*schema.Field{deep}),
		"cannot be unique":                                schema.Group("faq", []*schema.Field{schema.Text("q", schema.Unique)}),
		"cannot be private":                               schema.Group("faq", []*schema.Field{schema.Text("q", schema.Private)}),
		"needs at least one sub":                          schema.Group("faq", nil),
		"needs at least one block":                        schema.Blocks("sections", nil),
		"is used twice":                                   schema.Blocks("sections", []*schema.Block{hero, hero}),
		"is defined twice":                                schema.Group("faq", []*schema.Field{text(), text()}),
		"MaxItems must be 1 to 1000":                      schema.Group("faq", []*schema.Field{text()}, schema.MaxItems(1001)),
		"MinItems must be 0 to 3":                         schema.Group("faq", []*schema.Field{text()}, schema.MaxItems(3), schema.MinItems(4)),
		"only a group, blocks, multi-select or relations": schema.Text("subtitle", schema.MaxItems(3)),
		"same item":                                       schema.Group("faq", []*schema.Field{schema.Slug("slug", "missing")}),
		"cannot be unique or have a":                      schema.Group("faq", []*schema.Field{text()}, schema.Unique),
		"does not exist":                                  schema.Group("faq", []*schema.Field{schema.Relation("author", "nobody")}),
		"block \"Bad\": name must be":                     schema.Blocks("sections", []*schema.Block{{Name: "Bad"}}),
		"preview is blank":                                schema.Blocks("sections", []*schema.Block{{Name: "a", Preview: "  "}}),
		"not a data: URL":                                 schema.Blocks("sections", []*schema.Block{{Name: "a", Preview: "data:image/svg+xml,<svg/>"}}),
		"not a javascript: URL":                           schema.Blocks("sections", []*schema.Block{{Name: "a", Preview: "JavaScript:alert(1)"}}),
	}
	for want, f := range cases {
		c := &schema.Collection{Name: "pages", Fields: []*schema.Field{schema.Text("title"), f}}
		_, err := schema.NewRegistry(c)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: got %v, want an error containing %q", f.Name, err, want)
		}
	}

	// Two different blocks may not share a name: each is one TypeScript type.
	other := &schema.Block{Name: "hero", Fields: []*schema.Field{schema.Text("title")}}
	_, err := schema.NewRegistry(
		&schema.Collection{Name: "pages", Fields: []*schema.Field{schema.Text("title"), schema.Blocks("sections", []*schema.Block{hero})}},
		&schema.Collection{Name: "posts", Fields: []*schema.Field{schema.Text("title"), schema.Blocks("body", []*schema.Block{other})}},
	)
	if err == nil || !strings.Contains(err.Error(), `two different blocks are called "hero"`) {
		t.Fatalf("got %v, want two blocks with one name refused", err)
	}
	// The same block value in two fields is fine.
	if _, err := schema.NewRegistry(
		&schema.Collection{Name: "pages", Fields: []*schema.Field{schema.Text("title"), schema.Blocks("sections", []*schema.Block{hero})}},
		&schema.Collection{Name: "posts", Fields: []*schema.Field{schema.Text("title"), schema.Blocks("body", []*schema.Block{hero})}},
	); err != nil {
		t.Fatal(err)
	}
	// A list cannot be the title field.
	_, err = schema.NewRegistry(&schema.Collection{Name: "pages", TitleField: "faq", Fields: []*schema.Field{schema.Group("faq", []*schema.Field{schema.Text("q")})}})
	if err == nil || !strings.Contains(err.Error(), "title field") {
		t.Fatalf("got %v, want a list refused as title field", err)
	}
}

func TestValidateListsGivesKeysAndDefaults(t *testing.T) {
	c := pages(t)
	out, errs := c.Validate(map[string]any{
		"title": "Home",
		"sections": []any{
			map[string]any{"_type": "hero", "heading": "Spring Menu"},
			map[string]any{"_key": "keep-me", "_type": "featured", "articles": []any{id1, strings.ToUpper(id2), id1}},
			map[string]any{"_type": "gallery", "images": []any{map[string]any{"image": id1}}},
		},
		"faq": []any{
			map[string]any{"question": "Open?", "answer": "Yes.\n\nDaily.", "price": 4.5},
			map[string]any{"_key": "q2", "question": "Where?", "position": float64(7)},
		},
	}, schema.Create, nil)
	if len(errs) > 0 {
		t.Fatalf("errors: %v", errs)
	}
	sections := out["sections"].([]map[string]any)
	if len(sections) != 3 {
		t.Fatalf("sections = %v", sections)
	}
	key, _ := sections[0]["_key"].(string)
	if len(key) != 8 || sections[1]["_key"] != "keep-me" {
		t.Fatalf("keys = %q, %v", key, sections[1]["_key"])
	}
	if sections[0]["anchor"] != "spring-menu" || sections[0]["image"] != nil {
		t.Fatalf("hero = %v", sections[0])
	}
	if got := sections[1]["articles"].([]string); !slices.Equal(got, []string{id1, id2}) {
		t.Fatalf("articles = %v", got)
	}
	images := sections[2]["images"].([]map[string]any)
	if len(images) != 1 || images[0]["image"] != id1 || images[0]["_key"] == nil {
		t.Fatalf("images = %v", images)
	}
	faq := out["faq"].([]map[string]any)
	if faq[0]["position"] != int64(1) || faq[1]["position"] != int64(7) || faq[0]["price"] != "4.50" {
		t.Fatalf("faq = %v", faq)
	}
	if _, ok := faq[0]["answer"].(*richtext.Node); !ok {
		t.Fatalf("answer = %T", faq[0]["answer"])
	}
	// The default fills only new items: an item with a key keeps what it
	// was sent.
	out, _ = c.Validate(map[string]any{"faq": []any{
		map[string]any{"_key": "a", "question": "Q"}, map[string]any{"question": "R"},
	}}, schema.Update, nil)
	if got := out["faq"].([]map[string]any); got[0]["position"] != nil || got[1]["position"] != int64(1) {
		t.Fatalf("faq = %v", got)
	}
	// An empty list is no value.
	out, errs = c.Validate(map[string]any{"sections": []any{}}, schema.Update, nil)
	if len(errs) > 0 || out["sections"] != nil {
		t.Fatalf("got %v %v, want nil", out["sections"], errs)
	}
}

func TestValidateListsReportsDottedPaths(t *testing.T) {
	c := pages(t)
	_, errs := c.Validate(map[string]any{
		"title": "Home",
		"sections": []any{
			map[string]any{"_type": "hero", "heading": "This heading is far too long"},
			map[string]any{"_type": "video"},
			map[string]any{"_type": "hero", "headline": "Typo"},
			"not an object",
			map[string]any{"_type": "gallery", "images": []any{
				map[string]any{"caption": "No image"}, map[string]any{"image": "nope"}, map[string]any{"image": id1},
			}},
		},
		"faq": []any{map[string]any{"_key": "same", "question": "Q"}, map[string]any{"_key": "same", "question": "R"}, map[string]any{"_key": "bad key!"}},
	}, schema.Create, nil)
	want := map[string]string{
		"sections.0.heading":  "The heading field must not be longer than 20 characters.",
		"sections.1._type":    "Each item of the sections field needs a _type: one of hero, gallery, featured.",
		"sections.2.headline": "The headline field does not exist in hero blocks.",
		"sections.2.heading":  "The heading field is required.",
		"sections.3":          "Each item of the sections field must be an object.",
		"sections.4.images":   "The images field may hold at most 2 items.",
		"faq.1._key":          "Two items of the faq field have the key same. Leave _key out of a new item.",
		"faq.2._key":          "An item's _key must be 1 to 32 letters, digits, hyphens or underscores. Leave it out of a new item.",
		"faq.2.question":      "The question field is required.",
	}
	got := map[string]string{}
	for path, messages := range errs.All() {
		got[path] = messages[0]
	}
	for path, message := range want {
		if got[path] != message {
			t.Errorf("%s: got %q, want %q", path, got[path], message)
		}
	}
	for path := range got {
		if _, ok := want[path]; !ok {
			t.Errorf("unexpected error at %s: %q", path, got[path])
		}
	}

	_, errs = c.Validate(map[string]any{"title": "x", "sections": "a string", "faq": []any{map[string]any{"question": "Only one"}}}, schema.Create, nil)
	if m := errs.Messages("sections"); len(m) != 1 || m[0] != "The sections field must be a list of items." {
		t.Fatalf("sections: %v", m)
	}
	if m := errs.Messages("faq"); len(m) != 1 || m[0] != "The faq field needs at least 2 items." {
		t.Fatalf("faq: %v", m)
	}

	// Inside a nested list, a bad value is keyed by its full path.
	_, errs = c.Validate(map[string]any{"sections": []any{
		map[string]any{"_type": "gallery", "images": []any{map[string]any{"image": "nope"}}},
	}}, schema.Update, nil)
	if m := errs.Messages("sections.0.images.0.image"); len(m) != 1 || !strings.Contains(m[0], "media library") {
		t.Fatalf("nested: %v", errs)
	}
}

func TestValidateDraftSkipsRequiredInsideItems(t *testing.T) {
	c := pages(t)
	_, errs := c.ValidateDraft(map[string]any{"sections": []any{map[string]any{"_type": "hero"}}}, schema.Create, nil)
	if len(errs) > 0 {
		t.Fatalf("a draft keeps half-written items: %v", errs)
	}
}

func TestReadItemsFollowsTheSchema(t *testing.T) {
	sections := &schema.Field{}
	*sections = *schema.Blocks("sections", []*schema.Block{
		{Name: "hero", Fields: []*schema.Field{schema.Text("heading", schema.RenamedFrom("title")), schema.Integer("size")}},
		{Name: "quote", RenamedFrom: "citation", Fields: []*schema.Field{schema.Text("text")}},
	})
	stored := `[
		{"_key":"a","_type":"hero","title":"Old name","size":3,"removed":"gone"},
		{"_key":"b","_type":"citation","text":"Renamed type"},
		{"_key":"c","_type":"video","url":"Removed type"},
		{"_key":"d","_type":"hero","heading":"New","title":"Stale"}
	]`
	items := sections.ReadItems(stored)
	if len(items) != 3 {
		t.Fatalf("items = %v", items)
	}
	want := []map[string]any{
		{"_key": "a", "_type": "hero", "heading": "Old name", "size": int64(3)},
		{"_key": "b", "_type": "quote", "text": "Renamed type"},
		{"_key": "d", "_type": "hero", "heading": "New", "size": nil},
	}
	for i := range want {
		if !maps.Equal(items[i], want[i]) {
			t.Errorf("item %d = %v, want %v", i, items[i], want[i])
		}
	}
	// A version snapshot holds what JSON decoding made of the list.
	var decoded any
	if err := json.Unmarshal([]byte(stored), &decoded); err != nil {
		t.Fatal(err)
	}
	if again := sections.ReadItems(decoded); len(again) != 3 || again[0]["size"] != int64(3) {
		t.Fatalf("from a snapshot: %v", again)
	}
	if got := sections.ReadItems(nil); got == nil || len(got) != 0 {
		t.Fatalf("no value reads as %#v, want an empty list", got)
	}
}

// Normalize reads a list as a write does, which the live preview relies on
// to lay unsaved items over a page (ADR 0032).
func TestNormalizeList(t *testing.T) {
	hero := &schema.Block{Name: "hero", Fields: []*schema.Field{
		schema.Text("heading", schema.Required, schema.Max(10)),
		schema.Date("on"),
	}}
	f := schema.Blocks("sections", []*schema.Block{hero}, schema.MaxItems(2))
	if _, err := schema.NewRegistry(&schema.Collection{Name: "pages", Fields: []*schema.Field{schema.Text("title"), f}}); err != nil {
		t.Fatal(err)
	}

	got, err := f.Normalize([]any{
		map[string]any{"_key": "b", "_type": "hero", "heading": " Second ", "on": nil},
		map[string]any{"_key": "a", "_type": "hero", "heading": ""},
	})
	if err != nil {
		t.Fatal(err)
	}
	items := got.([]map[string]any)
	if len(items) != 2 || items[0]["_key"] != "b" || items[0]["heading"] != "Second" || items[1]["heading"] != nil {
		t.Errorf("got %v", items)
	}
	if v, err := f.Normalize([]any{}); err != nil || v != nil {
		t.Errorf("an empty list: %v, %v", v, err)
	}

	for name, raw := range map[string]any{
		"an unknown block type": []any{map[string]any{"_key": "a", "_type": "quote"}},
		"half a date":           []any{map[string]any{"_key": "a", "_type": "hero", "on": "2026-1"}},
		"too many items": []any{
			map[string]any{"_type": "hero"}, map[string]any{"_type": "hero"}, map[string]any{"_type": "hero"},
		},
		"not a list": "hero",
	} {
		if _, err := f.Normalize(raw); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}

// Finding the duplicates in a long list costs what reading it does, not
// its square: anyone who may write the field chooses its length.
func TestRelationsWithManyIDsAreQuick(t *testing.T) {
	f := schema.Relations("rooms", "rooms", schema.MaxItems(3))
	ids := make([]any, 60000)
	for i := range ids {
		ids[i] = fmt.Sprintf("0193f2a0-0000-7000-8000-%012x", i)
	}
	start := time.Now()
	if _, err := f.Normalize(ids); err == nil || time.Since(start) > time.Second {
		t.Errorf("60,000 IDs took %s, %v; want a quick refusal", time.Since(start), err)
	}
}

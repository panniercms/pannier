package schema

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/panniercms/pannier/i18n"
)

func rulesCollection(extra ...*Field) *Collection {
	fields := []*Field{
		Text("title", Required),
		Select("type", []string{"article", "video", "gallery"}, Required),
		URL("video_url", Required, When(Eq("type", "video"))),
		Boolean("multi_day"),
		Date("ends_on", When(Eq("multi_day", true))),
		Decimal("price", 2),
		Text("offer_code", RequiredWhen(Gt("price", "0"))),
		Decimal("sale_price", 2, When(Eq("multi_day", true)), KeepWhenHidden),
		Group("links", []*Field{
			Text("label"),
			URL("href", RequiredWhen(NotNull("label"))),
			Text("video_note", When(Eq("/type", "video"))),
		}),
	}
	return &Collection{Name: "events", Fields: append(fields, extra...)}
}

func mustRules(t *testing.T, extra ...*Field) *Collection {
	t.Helper()
	c := rulesCollection(extra...)
	if _, err := NewRegistry(c); err != nil {
		t.Fatal(err)
	}
	return c
}

func TestRuleChecksAtStartup(t *testing.T) {
	cases := []struct {
		name  string
		field *Field
		want  string
	}{
		{"unknown name", Text("x", When(Eq("nope", "a"))), `names "nope", which is not a field`},
		{"operator the kind does not allow", Text("x", When(Gt("type", "a"))), `uses "gt" on "type", a select field, which allows eq, ne, in, nin, null`},
		{"an option the select does not have", Text("x", When(Eq("type", "podcast"))), "must be one of"},
		{"a boolean compared with text", Text("x", When(Eq("multi_day", "yes"))), "true or false"},
		{"a decimal as a float", Text("x", When(Gt("price", 1.5))), "write a decimal as text"},
		{"null needs true or false", Text("x", When(&Rule{Field: "title", Op: "null", Value: "yes"})), "takes true"},
		{"in needs a list", Text("x", When(&Rule{Field: "title", Op: "in", Value: "a"})), "takes a list"},
		{"its own field", Text("x", When(Null("x"))), "names the field it is on"},
		{"rich text with eq", RichText("x", When(&Rule{Field: "title", Op: "eq", Value: "a"})), ""},
		{"too deep", Text("x", When(Not(Not(Not(Not(Not(Null("title")))))))), "at most 4 deep"},
		{"two shapes", Text("x", When(&Rule{Field: "title", Op: "null", Value: true, Not: Null("title")})), "exactly one"},
		{"KeepWhenHidden without When", Text("x", KeepWhenHidden), "has no When"},
		{"collapsed and required when", Text("x", Collapsed, RequiredWhen(Null("title"))), "cannot be collapsed"},
		{"required unique", Text("x", Required, Unique, When(Null("price"))), "required unique field"},
		{"an item names a top-level field without /", Group("g", []*Field{Text("a", When(Eq("type", "video")))}), "leading /"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := NewRegistry(rulesCollection(tc.field))
			if tc.want == "" {
				if err != nil {
					t.Fatalf("refused: %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want it to mention %q", err, tc.want)
			}
		})
	}
}

func TestRuleChecksRefuseCycles(t *testing.T) {
	c := &Collection{Name: "things", Fields: []*Field{
		Text("name"),
		Text("a", When(NotNull("b"))),
		Text("b", When(NotNull("c"))),
		Text("c", When(NotNull("/a"))),
	}}
	_, err := NewRegistry(c)
	if err == nil || !strings.Contains(err.Error(), "a → b → c → a") {
		t.Fatalf("err = %v, want a cycle", err)
	}
}

func TestRuleChecksRefuseTitleAndSlugSource(t *testing.T) {
	title := &Collection{Name: "things", Fields: []*Field{Text("name", When(NotNull("kind"))), Text("kind")}}
	if _, err := NewRegistry(title); err == nil || !strings.Contains(err.Error(), "title field") {
		t.Fatalf("title: err = %v", err)
	}
	source := &Collection{Name: "things", Fields: []*Field{
		Text("name"), Text("heading", RequiredWhen(NotNull("name"))), Slug("slug", "heading"),
	}}
	if _, err := NewRegistry(source); err == nil || !strings.Contains(err.Error(), "source of slug") {
		t.Fatalf("slug source: err = %v", err)
	}
}

func messages(problems i18n.Problems, key string) []string {
	return problems.Messages(key)
}

func TestRulesOnCreate(t *testing.T) {
	c := mustRules(t)

	// A hidden required field passes; a shown one is required.
	_, errs := c.Validate(map[string]any{"title": "Talk", "type": "article"}, Create, nil)
	if len(errs) != 0 {
		t.Fatalf("hidden required field: %v", errs)
	}
	_, errs = c.Validate(map[string]any{"title": "Talk", "type": "video"}, Create, nil)
	if got := messages(errs, "video_url"); len(got) != 1 || got[0] != "The video url field is required." {
		t.Fatalf("shown required field: %v", got)
	}

	// Input to a hidden field is refused; null is fine.
	_, errs = c.Validate(map[string]any{"title": "Talk", "type": "article", "video_url": "https://example.com/v"}, Create, nil)
	want := "The video url field is only used when type is video. Leave it out, or send null."
	if got := messages(errs, "video_url"); len(got) != 1 || got[0] != want {
		t.Fatalf("hidden input: %v", got)
	}
	out, errs := c.Validate(map[string]any{"title": "Talk", "type": "article", "video_url": nil}, Create, nil)
	if len(errs) != 0 || out["video_url"] != nil {
		t.Fatalf("null to a hidden field: %v %v", out, errs)
	}

	// RequiredWhen.
	_, errs = c.Validate(map[string]any{"title": "Talk", "type": "article", "price": "10"}, Create, nil)
	if got := messages(errs, "offer_code"); len(got) != 1 {
		t.Fatalf("required when: %v", errs)
	}
	_, errs = c.Validate(map[string]any{"title": "Talk", "type": "article", "price": "0"}, Create, nil)
	if len(errs) != 0 {
		t.Fatalf("not required when: %v", errs)
	}

	// Drafts skip Required, conditional or not, but still refuse hidden input.
	_, errs = c.ValidateDraft(map[string]any{"type": "video", "price": "10"}, Create, nil)
	if len(errs) != 0 {
		t.Fatalf("draft: %v", errs)
	}
	_, errs = c.ValidateDraft(map[string]any{"type": "article", "ends_on": "2026-01-02"}, Create, nil)
	if len(messages(errs, "ends_on")) != 1 {
		t.Fatalf("draft hidden input: %v", errs)
	}

	// KeepWhenHidden accepts and keeps a value.
	out, errs = c.Validate(map[string]any{"title": "Talk", "type": "article", "sale_price": "5"}, Create, nil)
	if len(errs) != 0 || out["sale_price"] != "5.00" {
		t.Fatalf("keep when hidden: %v %v", out, errs)
	}
}

func TestRulesOnUpdateClearHiddenValues(t *testing.T) {
	c := mustRules(t)
	current := Values{
		"title": "Talk", "type": "video", "video_url": "https://example.com/v", "multi_day": true,
		"ends_on": "2026-05-02", "sale_price": "5.00",
	}

	// Changing the type clears the field it hid.
	out, errs := c.Validate(map[string]any{"type": "article"}, Update, current)
	if len(errs) != 0 {
		t.Fatal(errs)
	}
	if v, ok := out["video_url"]; !ok || v != nil {
		t.Fatalf("video_url = %v, %v; want cleared", v, ok)
	}

	// A value the record has already, sent back unchanged, is not refused:
	// a client may send a whole record back. It is still cleared.
	out, errs = c.Validate(map[string]any{"type": "article", "video_url": "https://example.com/v"}, Update, current)
	if len(errs) != 0 || out["video_url"] != nil {
		t.Fatalf("unchanged value: %v %v", out, errs)
	}
	_, errs = c.Validate(map[string]any{"type": "article", "video_url": "https://example.com/other"}, Update, current)
	if len(messages(errs, "video_url")) != 1 {
		t.Fatalf("changed value: %v", errs)
	}

	// Unticking multi_day hides ends_on, cleared, and sale_price, kept.
	out, errs = c.Validate(map[string]any{"multi_day": false}, Update, current)
	if len(errs) != 0 || out["ends_on"] != nil {
		t.Fatalf("ends_on: %v %v", out, errs)
	}
	if _, ok := out["sale_price"]; ok {
		t.Fatalf("sale_price changed: %v", out)
	}

	// Showing a required field that is empty asks for it.
	_, errs = c.Validate(map[string]any{"type": "video"}, Update, Values{"title": "Talk", "type": "article"})
	if len(messages(errs, "video_url")) != 1 {
		t.Fatalf("shown required: %v", errs)
	}

	// Stored input (publish, restore) is cleared, never refused.
	out, errs = c.ValidateWith(map[string]any{"title": "Talk", "type": "article", "video_url": "https://example.com/v"}, Create, nil, Check{Stored: true})
	if len(errs) != 0 {
		t.Fatalf("stored: %v", errs)
	}
	if _, ok := out["video_url"]; ok {
		t.Fatalf("stored: video_url kept: %v", out)
	}
}

func TestRulesInItems(t *testing.T) {
	c := mustRules(t)
	input := map[string]any{"title": "Talk", "type": "article", "links": []any{
		map[string]any{"label": "Slides"},
		map[string]any{"label": nil, "href": nil},
	}}
	_, errs := c.Validate(input, Create, nil)
	if got := messages(errs, "links.0.href"); len(got) != 1 {
		t.Fatalf("required when in an item: %v", errs)
	}
	if len(errs) != 1 {
		t.Fatalf("errors: %v", errs)
	}

	// A sub-field that follows the record's type.
	input = map[string]any{"title": "Talk", "type": "article", "links": []any{map[string]any{"video_note": "x"}}}
	_, errs = c.Validate(input, Create, nil)
	if len(messages(errs, "links.0.video_note")) != 1 {
		t.Fatalf("hidden sub-field: %v", errs)
	}

	// Changing the type clears it in stored items, without the list in the
	// input.
	current := Values{"title": "Talk", "type": "video", "video_url": "https://example.com/v",
		"links": []map[string]any{{"_key": "k1", "label": nil, "href": nil, "video_note": "Watch"}}}
	out, errs := c.Validate(map[string]any{"type": "article"}, Update, current)
	if len(errs) != 0 {
		t.Fatal(errs)
	}
	items, _ := out["links"].([]map[string]any)
	if len(items) != 1 || items[0]["video_note"] != nil {
		t.Fatalf("links = %v", out["links"])
	}
	if current["links"].([]map[string]any)[0]["video_note"] != "Watch" {
		t.Fatal("the stored record was changed")
	}
}

func TestHiddenValues(t *testing.T) {
	c := mustRules(t)
	record := Values{"title": "Talk", "type": "article", "video_url": "https://example.com/v", "sale_price": "5.00",
		"links": []map[string]any{{"_key": "k", "video_note": "Watch"}}}
	got := c.HiddenValues(record)
	if strings.Join(got, ",") != "video_url,links.0.video_note" {
		t.Fatalf("HiddenValues = %v", got)
	}
	if got := c.HiddenFields(record); strings.Join(got, ",") != "video_url,ends_on,sale_price" {
		t.Fatalf("HiddenFields = %v", got)
	}
}

func TestRuleWords(t *testing.T) {
	c := &Collection{Name: "things", Fields: []*Field{
		Text("name"), Select("type", []string{"a", "b"}), Boolean("on"), Integer("n"),
		Text("x", When(And(Eq("type", "a"), Or(Eq("on", true), Gte("n", 3)), Not(Null("name"))))),
	}}
	if _, err := NewRegistry(c); err != nil {
		t.Fatal(err)
	}
	got := i18n.English(c.Field("x").WhenMessage())
	want := "type is a and (on is on or n is at least 3) and not (name is empty)"
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestRuleJSON(t *testing.T) {
	r := And(In("type", "video", "gallery"), NotNull("/published_on"), Not(Eq("n", 2)))
	data, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	want := `{"and":[{"field":"type","op":"in","value":["video","gallery"]},{"field":"/published_on","op":"null","value":false},{"not":{"field":"n","op":"eq","value":2}}]}`
	if string(data) != want {
		t.Fatalf("got %s", data)
	}
	var back Rule
	if err := json.Unmarshal(data, &back); err != nil {
		t.Fatal(err)
	}
	again, _ := json.Marshal(&back)
	if string(again) != want {
		t.Fatalf("round trip: %s", again)
	}
}

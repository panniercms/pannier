package schema_test

import (
	"slices"
	"testing"
	"testing/fstest"

	"github.com/panniercms/pannier/i18n"
	"github.com/panniercms/pannier/internal/labels"
	"github.com/panniercms/pannier/schema"
)

// Labels are named by schema path (ADR 0036, section 4a).
func TestLabelKeys(t *testing.T) {
	quote := &schema.Block{Name: "quote", Help: "A quotation.", Fields: []*schema.Field{schema.Text("text")}}
	pages := &schema.Collection{Name: "pages", Singular: "Page", FirstTab: "Writing", Fields: []*schema.Field{
		schema.Text("title", schema.Help("The page's title."), schema.Section("Main")),
		schema.Select("status", []string{"draft", "live"}, schema.Tab("Publishing")),
		schema.Blocks("sections", []*schema.Block{quote}),
		schema.Group("links", []*schema.Field{schema.URL("url")}),
	}, SEO: &schema.SEO{}}
	// The same block in another collection has keys of its own there.
	posts := &schema.Collection{Name: "posts", Fields: []*schema.Field{schema.Text("title"), schema.Blocks("body", []*schema.Block{quote})}}
	if _, err := schema.NewRegistry(pages, posts); err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	builtin := map[string]bool{}
	for _, l := range pages.Labels() {
		got[l.Key] = l.Text
		builtin[l.Key] = l.Builtin
	}
	want := map[string]string{
		"pages": "Pages", "pages.singular": "Page", "pages.title": "Title", "pages.title.help": "The page's title.",
		"pages.status": "Status", "pages.status.option.draft": "draft", "pages.status.option.live": "live",
		"pages.sections": "Sections", "pages.sections.quote": "Quote", "pages.sections.quote.help": "A quotation.",
		"pages.sections.quote.text": "Text", "pages.links": "Links", "pages.links.url": "Url",
		"pages.section.Main": "Main", "pages.tab.Publishing": "Publishing", "pages.tab.Writing": "Writing",
		"pages.seo_title": "Search title",
	}
	for key, text := range want {
		if got[key] != text {
			t.Errorf("%s = %q, want %q", key, got[key], text)
		}
	}
	if !builtin["pages.seo_title"] || builtin["pages.title"] {
		t.Errorf("builtin = %v, want only Pannier's fields", builtin)
	}
	if l := posts.BlockLabel(quote); l.Key != "posts.body.quote" {
		t.Errorf("shared block in posts = %q", l.Key)
	}
	if l := pages.BlockLabel(quote); l.Key != "pages.sections.quote" {
		t.Errorf("shared block in pages = %q", l.Key)
	}
	// Pannier's own fields name the message that translates them.
	if l := pages.FieldLabel(pages.Field("seo_title")); l.Builtin != "server.seo.field.title" || l.Text != "Search title" {
		t.Errorf("seo_title = %+v", l)
	}
	if l := pages.FieldHelp(pages.Field("seo_title")); l.Builtin != "server.seo.field.titleHelp" {
		t.Errorf("seo_title help = %+v", l)
	}
}

// Validation names a field by its label, with the key, so the admin can
// write it in the editor's language.
func TestValidationNamesTheLabel(t *testing.T) {
	c := &schema.Collection{Name: "notes", Fields: []*schema.Field{schema.Text("title", schema.Required)}}
	if _, err := schema.NewRegistry(c); err != nil {
		t.Fatal(err)
	}
	_, problems := c.Validate(map[string]any{}, schema.Create, nil)
	if len(problems) != 1 {
		t.Fatalf("problems = %v", problems)
	}
	l, ok := problems[0].Message.Params["field"].(i18n.Label)
	if !ok || l.Key != "notes.title" || !l.Lower || l.String() != "title" {
		t.Errorf("field = %#v", problems[0].Message.Params["field"])
	}
}

// A sidebar group (Collection.Group) is a label with a key of its own,
// listed once by the first collection in it, before that collection's
// names; the default group has none (the admin names it).
func TestGroupLabelKeys(t *testing.T) {
	menus := (&schema.Collection{Name: "menus", Fields: []*schema.Field{schema.Text("title")}}).InGroup("Site")
	forms := &schema.Collection{Name: "forms", Group: "Site", Fields: []*schema.Field{schema.Text("title")}}
	pages := &schema.Collection{Name: "pages", Fields: []*schema.Field{schema.Text("title")}}
	if _, err := schema.NewRegistry(pages, menus, forms); err != nil {
		t.Fatal(err)
	}
	if menus.Group != "Site" {
		t.Fatalf("InGroup: Group = %q", menus.Group)
	}
	if l := menus.GroupLabel(); l.Key != "_group.Site" || l.Text != "Site" {
		t.Errorf("GroupLabel = %+v", l)
	}
	if l := pages.GroupLabel(); l != (i18n.Label{}) {
		t.Errorf("default group's label = %+v, want none", l)
	}
	if first := menus.Labels()[0]; first.Key != "_group.Site" {
		t.Errorf("first label of menus = %+v, want the group", first)
	}
	var keys []string
	for _, l := range labels.Keys([]*schema.Collection{pages, menus, forms}) {
		keys = append(keys, l.Key)
	}
	want := []string{"pages", "pages.singular", "pages.title", "_group.Site", "menus", "menus.singular", "menus.title", "forms", "forms.singular", "forms.title"}
	if !slices.Equal(keys, want) {
		t.Errorf("keys = %v, want %v", keys, want)
	}

	// A translation file without the group's key is reported missing.
	tr, err := labels.Load(fstest.MapFS{"el.json": {Data: []byte(`{"menus": "Μενού"}`)}})
	if err != nil {
		t.Fatal(err)
	}
	if missing := tr.Check([]*schema.Collection{menus})[0].Missing; !slices.Contains(missing, "_group.Site") {
		t.Errorf("missing = %v, want _group.Site among them", missing)
	}
}

func TestGroupMustBeALabel(t *testing.T) {
	for _, group := range []string{" Site", "Site ", "Si\nte"} {
		c := &schema.Collection{Name: "menus", Group: group, Fields: []*schema.Field{schema.Text("title")}}
		if _, err := schema.NewRegistry(c); err == nil {
			t.Errorf("Group %q: no error", group)
		}
	}
}

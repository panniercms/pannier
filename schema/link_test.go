package schema

import (
	"reflect"
	"strings"
	"testing"
)

func TestLinkFieldDeclarations(t *testing.T) {
	pages := func() *Collection { return &Collection{Name: "pages", Fields: []*Field{Text("title")}} }
	for name, tc := range map[string]struct {
		field *Field
		want  string
	}{
		"unique":            {Link("cta", Unique), "cannot be unique"},
		"default":           {Link("cta", Default(map[string]any{"type": "url", "url": "/"})), "cannot have a default"},
		"unknown kind":      {Link("cta", LinkKinds("page")), "unknown link kind"},
		"twice":             {Link("cta", LinkKinds(LinkURL, LinkURL)), "listed twice"},
		"accept no media":   {Link("cta", LinkKinds(LinkURL), Accept("application/pdf")), "does not allow them"},
		"targets no record": {Link("cta", LinkKinds(LinkURL), Targets("pages")), "does not allow them"},
		"missing target":    {Link("cta", Targets("posts")), `link target "posts" is not a collection`},
		"targets on text":   {Text("cta", Targets("pages")), "only a link field has Targets"},
		"accept on text":    {Text("cta", Accept("image/*")), "only a media or link field"},
	} {
		_, err := NewRegistry(pages(), &Collection{Name: "menus", Fields: []*Field{Text("title"), tc.field}})
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: %v, want %q", name, err, tc.want)
		}
	}

	// Without Targets a link may point at every collection, or with routes
	// at the routed ones; in items too.
	cta := Link("cta")
	inItems := Link("link")
	reg, err := NewRegistry(pages(), &Collection{Name: "menus", Fields: []*Field{
		Text("title"), cta, Group("items", []*Field{inItems}),
	}})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(cta.Targets, []string{"pages", "menus"}) || !reflect.DeepEqual(inItems.Targets, cta.Targets) {
		t.Fatalf("default targets %v, %v", cta.Targets, inItems.Targets)
	}
	reg.RouteLinks(func(name string) bool { return name == "pages" })
	if !reflect.DeepEqual(cta.Targets, []string{"pages"}) || !reflect.DeepEqual(inItems.Targets, []string{"pages"}) {
		t.Fatalf("routed targets %v, %v", cta.Targets, inItems.Targets)
	}
	if got := len(reg.LinksTo("pages")); got != 2 {
		t.Fatalf("links to pages: %d", got)
	}
	if got := len(reg.LinksTo(MediaName)); got != 2 {
		t.Fatalf("links to media: %d", got)
	}
	if Operators(KindLink)[0] != "eq" || !cta.AllowsLink(LinkMedia) || cta.Sortable() || cta.Columnable() {
		t.Fatal("a link's operators, kinds or table use")
	}
}

func TestLinkRefs(t *testing.T) {
	id := "0193f1c2-0000-7000-8000-000000000001"
	if got := LinkRef(`{"type":"record","collection":"pages","id":"` + id + `"}`); got != "pages:"+id {
		t.Errorf("from JSON: %q", got)
	}
	if got := LinkRef(map[string]any{"type": "media", "id": strings.ToUpper(id)}); got != "media:"+id {
		t.Errorf("media: %q", got)
	}
	if got := LinkRef(map[string]any{"type": "url", "url": "/"}); got != "" {
		t.Errorf("url: %q", got)
	}
	if c, got, ok := ParseLinkRef("media:" + id); !ok || c != "" || got != id {
		t.Errorf("parse media: %q %q %v", c, got, ok)
	}
	if _, _, ok := ParseLinkRef("pages:42"); ok {
		t.Error("a bad ID parsed")
	}
}

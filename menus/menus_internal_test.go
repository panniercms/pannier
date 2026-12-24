package menus

import (
	"net/http/httptest"
	"testing"

	internalmenus "github.com/panniercms/pannier/internal/menus"
)

// The names the root, the store's fixture and the generators read from
// internal/menus are the public ones.
func TestNamesMatchTheInternalOnes(t *testing.T) {
	if Name != internalmenus.Name || Key != internalmenus.Key {
		t.Errorf("Name, Key = %q, %q; internal/menus has %q, %q", Name, Key, internalmenus.Name, internalmenus.Key)
	}
	if c := Collection(); c.Name != Name || !internalmenus.Provided(c) {
		t.Errorf("Collection() = %q, provided %v", c.Name, internalmenus.Provided(c))
	}
}

// An entry that leads to a page of a page tree or to an address is active on
// the pages under it (ADR 0040, notes of phase 2 and 2026-12-24); one to a
// home page, to another site or to any other record is not.
func TestEntriesAreActiveInTheirSection(t *testing.T) {
	isTree := func(collection string) bool { return collection == "pages" }
	isHome := func(address string) bool { return address == "/" || address == "/fr" }
	address := func(url, resolved string) map[string]any {
		return map[string]any{"link": map[string]any{"type": "url", "url": url, "_url": resolved, "_label": url}}
	}
	items := []any{
		map[string]any{"link": map[string]any{"type": "record", "collection": "pages", "id": "1", "_url": "https://example.com/pages/about", "_label": "About"}},
		address("/articles", "https://example.com/articles"),
		address("/", "https://example.com/"),
		address("/fr", "https://example.com/fr"),
		address("https://github.com/articles", "https://github.com/articles"),
		map[string]any{"link": map[string]any{"type": "record", "collection": "posts", "id": "2", "_url": "https://example.com/articles", "_label": "A post"}},
		address("//cdn.example.com/x", "https://example.com//cdn.example.com/x"),
	}
	menu := build(items, 0, isTree, isHome)
	if len(menu) != 7 {
		t.Fatalf("menu = %+v", menu)
	}
	about, articles, home, french, elsewhere, post := menu[0], menu[1], menu[2], menu[3], menu[4], menu[5]
	// On the site a path stays a path; a front end elsewhere gets it whole.
	if articles.address() != "/articles" || articles.URL != "https://example.com/articles" || about.address() != about.URL || menu[6].address() != menu[6].URL {
		t.Errorf("addresses = %q, %q, %q, %q", articles.address(), articles.URL, about.address(), menu[6].address())
	}
	for _, tc := range []struct {
		target  string
		item    Item
		current bool
		active  bool
	}{
		{"https://example.com/pages/about", about, true, true},
		{"https://example.com/pages/about/team", about, false, true},
		{"https://example.com/pages/about/team/people", about, false, true},
		// A sibling whose path only starts the same is not under it.
		{"https://example.com/pages/about-us", about, false, false},
		{"https://example.com/pages/about/team", articles, false, false},
		{"https://example.com/articles/", articles, true, true},
		{"https://example.com/articles/notes", articles, false, true},
		{"https://example.com/articles-old", articles, false, false},
		// On another of the site's addresses, such as while developing.
		{"http://127.0.0.1:8000/articles/notes", articles, false, true},
		{"https://example.com/articles", home, false, false},
		{"https://example.com/fr", french, true, true},
		{"https://example.com/fr/articles", french, false, false},
		{"https://example.com/articles/notes", elsewhere, false, false},
		{"https://example.com/articles/notes", post, false, false},
	} {
		r := httptest.NewRequest("GET", tc.target, nil)
		if got := tc.item.Current(r); got != tc.current {
			t.Errorf("%s at %s: Current = %v, want %v", tc.item.Label, tc.target, got, tc.current)
		}
		if got := tc.item.Active(r); got != tc.active {
			t.Errorf("%s at %s: Active = %v, want %v", tc.item.Label, tc.target, got, tc.active)
		}
	}
}

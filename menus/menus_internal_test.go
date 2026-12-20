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

// An entry that leads to a page of a page tree is active on the pages under
// it (ADR 0040 phase 2); an entry to any other address is not, since its
// path says nothing about ancestry.
func TestTreeEntriesAreActiveUnderTheirPage(t *testing.T) {
	isTree := func(collection string) bool { return collection == "pages" }
	items := []any{
		map[string]any{"link": map[string]any{"type": "record", "collection": "pages", "id": "1", "_url": "https://example.com/pages/about", "_label": "About"}},
		map[string]any{"link": map[string]any{"type": "url", "url": "/articles", "_url": "https://example.com/articles", "_label": "Articles"}},
	}
	menu := build(items, 0, isTree)
	if len(menu) != 2 {
		t.Fatalf("menu = %+v", menu)
	}
	about, articles := menu[0], menu[1]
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
		// An address entry gains no ancestry.
		{"https://example.com/articles/notes", articles, false, false},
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

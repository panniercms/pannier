package tests

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"testing"

	"github.com/panniercms/pannier"
	"github.com/panniercms/pannier/menus"
	"github.com/panniercms/pannier/redirects"
	"github.com/panniercms/pannier/schema"
	"github.com/panniercms/pannier/sitestrings"
)

// The names that moved out of the root package (ADR 0054) still work for
// one release, as deprecated aliases. Each step's names are added here,
// and removed with their aliases in the release after.
//
// This file uses the old names on purpose, so go fix -inline -diff ./...
// lists it and nothing else in this module, and .golangci.yml lets its
// inline findings pass. Do not run go fix -inline on it.

// Step 1: menus.
func TestDeprecatedMenusNamesStillWork(t *testing.T) {
	if pannier.MenusCollection != menus.Name || pannier.MenuKey != menus.Key {
		t.Errorf("MenusCollection, MenuKey = %q, %q, want %q, %q", pannier.MenusCollection, pannier.MenuKey, menus.Name, menus.Key)
	}

	// An old option builds the same collection as the new one, and the
	// root still knows it as the menus collection.
	options := []pannier.MenusOption{pannier.LocalizedMenus}
	old, current := pannier.Menus(options...), menus.Collection(menus.Localized)
	if old.Name != current.Name || len(old.Fields) != len(current.Fields) || !old.Field("items").Localized {
		t.Errorf("Menus(LocalizedMenus) = %+v, want %+v", old, current)
	}
	if plain := pannier.Menus(); plain.Field("items").Localized {
		t.Error("Menus() made a localized menu")
	}
	// A site that still lists pannier.Menus() has its menus.
	client, cms := newApp(t, func(cfg *pannier.Config) {
		cfg.Collections = append(cfg.Collections, pannier.Menus())
	}, nil)
	var none []pannier.MenuItem
	none, err := cms.Site().Menu(context.WithoutCancel(client.Context()), "main")
	if err != nil || none != nil {
		t.Errorf("Menu = %v, %v; want no entries and no error", none, err)
	}

	// The types are the new ones: a value of one is a value of the other.
	item := pannier.MenuItem{Label: "Home", URL: "/"}
	items := append([]pannier.MenuItem{item}, menus.Item{Label: "About", URL: "/about"})
	if !item.Current(httptest.NewRequest("GET", "https://example.com/", nil)) {
		t.Error("MenuItem.Current is false on its own page")
	}
	b, err := json.Marshal(items)
	if err != nil || string(b) != `[{"label":"Home","url":"/","new_tab":false},{"label":"About","url":"/about","new_tab":false}]` {
		t.Errorf("json = %s, %v", b, err)
	}
	link := pannier.MenuLink{Label: "Home", Current: true}
	if links := []menus.Link{link}; !links[0].Current {
		t.Error("MenuLink lost a field")
	}
}

// Step 2: redirects.
func TestDeprecatedRedirectsNamesStillWork(t *testing.T) {
	if pannier.RedirectsCollection != redirects.Name || pannier.DefaultMaxRegexRedirects != redirects.DefaultMaxRegex {
		t.Errorf("RedirectsCollection, DefaultMaxRegexRedirects = %q, %d, want %q, %d", pannier.RedirectsCollection, pannier.DefaultMaxRegexRedirects, redirects.Name, redirects.DefaultMaxRegex)
	}
	if old, current := pannier.Redirects(), redirects.Collection(); old.Name != current.Name || old.Icon != current.Icon || len(old.Fields) != len(current.Fields) {
		t.Errorf("Redirects() = %+v, want %+v", old, current)
	}
	// A site that still lists pannier.Redirects() has its redirects, and
	// the old context still skips the automatic one.
	s := newRedirectSite(t, func(cfg *pannier.Config) {
		cfg.Collections[len(cfg.Collections)-1] = pannier.Redirects()
	})
	note := s.create("notes", map[string]any{"title": "Note"})
	if _, err := s.q("notes").Update(pannier.WithoutAutoRedirects(s.ctx), note, map[string]any{"slug": "quiet"}); err != nil {
		t.Fatal(err)
	}
	s.wantRules()
	s.update("notes", note, map[string]any{"slug": "loud"})
	s.wantRules("/notes/quiet → notes:" + note + " (automatic, en)")
}

// Step 2: site strings.
func TestDeprecatedStringsNamesStillWork(t *testing.T) {
	if pannier.StringsCollection != sitestrings.Name {
		t.Errorf("StringsCollection = %q, want %q", pannier.StringsCollection, sitestrings.Name)
	}
	// An old entry is a new one, and the old option is the new one's
	// value: both lists build the same collection.
	list := []pannier.SiteString{
		pannier.String("read_more", "Read more"),
		sitestrings.String("footer", "Made with care.", pannier.Long),
	}
	old := pannier.Strings(list...)
	current := sitestrings.Collection(sitestrings.String("read_more", "Read more"), sitestrings.String("footer", "Made with care.", sitestrings.Long))
	if old.Name != current.Name || len(old.Fields) != len(current.Fields) || old.Field("footer").Kind != schema.KindLongText || old.Field("footer").Kind != current.Field("footer").Kind {
		t.Errorf("Strings = %+v, want %+v", old, current)
	}
	// A site that still lists pannier.Strings() reads its strings.
	client, cms := newApp(t, func(cfg *pannier.Config) {
		cfg.Collections = append(cfg.Collections, pannier.Strings(pannier.String("read_more", "Read more")))
	}, nil)
	got, err := cms.Site().String(context.WithoutCancel(client.Context()), "read_more")
	if err != nil || got != "Read more" {
		t.Errorf("String = %q, %v; want the default", got, err)
	}
}

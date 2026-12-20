package tests

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"testing"

	"github.com/panniercms/pannier"
	"github.com/panniercms/pannier/menus"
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

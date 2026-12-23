package pannier

import (
	"strings"
	"testing"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/schema"
	"github.com/panniercms/pannier/sitestrings"
)

// A string added in Go after the strings were saved reads as its default
// at once, in every locale, once pannier:migrate has added its column (a
// safe step); one removed from Go is a destructive step that drops its
// translations (ADR 0040, phase 4).
func TestAStringAddedInGoReadsItsDefaultAfterTheStringsWereSaved(t *testing.T) {
	e := doctorTestEnv(t)
	build := func(list ...sitestrings.Entry) *Pannier {
		t.Helper()
		g, err := New(Config{
			Collections: []*schema.Collection{sitestrings.Collection(list...)},
			Locales:     []schema.Locale{{Code: "en", Label: "English"}, {Code: "fr", Label: "Français"}},
		})
		if err != nil {
			t.Fatal(err)
		}
		return g
	}
	plan := func(g *Pannier) store.Plan {
		t.Helper()
		p, err := store.PlanMigration(e.Ctx, g.Registry())
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	apply := func(p store.Plan) {
		t.Helper()
		if err := p.Apply(e.Ctx, true); err != nil {
			t.Fatal(err)
		}
	}

	g := build(sitestrings.String("read_more", "Read more"), sitestrings.String("search", "Search"))
	apply(plan(g))
	sys := access.SystemPrincipal("test")
	r, err := g.store.Create(e.Ctx, sys, sitestrings.Name, map[string]any{"read_more": "Continue"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := g.store.UpdateIn(e.Ctx, sys, sitestrings.Name, r["id"].(string), "fr", map[string]any{"search": "Recherche"}); err != nil {
		t.Fatal(err)
	}

	// A third string: its column is a safe step, and it reads as its
	// default in both languages without anyone saving the strings again.
	g = build(sitestrings.String("read_more", "Read more"), sitestrings.String("search", "Search"), sitestrings.String("cookies", "We use one cookie.", sitestrings.Long))
	p := plan(g)
	if p.Destructive() || !strings.Contains(p.String(), "cookies") {
		t.Fatalf("adding a string:\n%s", p)
	}
	apply(p)
	for _, code := range []string{"en", "fr"} {
		got, err := g.Site().StringIn(e.Ctx, "cookies", code)
		if err != nil || got != "We use one cookie." {
			t.Fatalf("%s: %q, %v", code, got, err)
		}
	}
	if got, _ := g.Site().StringIn(e.Ctx, "search", "fr"); got != "Recherche" {
		t.Fatalf("fr search = %q", got)
	}
	// A changed default changes every locale that has no value of its own.
	g = build(sitestrings.String("read_more", "Read on"), sitestrings.String("search", "Find"), sitestrings.String("cookies", "We use one cookie.", sitestrings.Long))
	if p := plan(g); !p.Empty() {
		t.Fatalf("a changed default planned:\n%s", p)
	}
	if got, _ := g.Site().StringIn(e.Ctx, "search", "en"); got != "Find" {
		t.Fatalf("en search = %q", got)
	}
	if got, _ := g.Site().StringIn(e.Ctx, "read_more", "fr"); got != "Continue" {
		t.Fatalf("fr read_more = %q, want the English written", got)
	}

	// Removing a string drops its column, with its translations.
	g = build(sitestrings.String("read_more", "Read on"), sitestrings.String("cookies", "We use one cookie.", sitestrings.Long))
	if p := plan(g); !p.Destructive() || !strings.Contains(p.String(), "search") {
		t.Fatalf("removing a string:\n%s", p)
	}
}

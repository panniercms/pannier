package pannier

import (
	"strings"
	"testing"

	"go.laravel.com/db"
	lschema "go.laravel.com/schema"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/internal/doctor"
	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/redirects"
	"github.com/panniercms/pannier/schema"
)

// pannier:doctor describes the redirects and warns about chains and pages
// that are not published (ADR 0033).
func TestDoctorChecksRedirects(t *testing.T) {
	e := doctorTestEnv(t)
	if r := e.g.checkRedirects(e.sync()); len(r) != 1 || !strings.HasPrefix(r[0].Message, "none") {
		t.Fatalf("without redirects: %+v", r)
	}
	g, err := New(Config{
		Collections: []*schema.Collection{
			{Name: "pages", Singular: "Page", Drafts: true, Fields: []*schema.Field{schema.Text("title", schema.Required), schema.Slug("slug", "title")}},
			redirects.Collection(),
		},
		Site: Site{URL: "https://example.com", Routes: map[string]Route{"pages": {Path: "/{slug}"}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	g.siteURL = "https://example.com"
	e.g = g
	plan, err := store.PlanMigration(e.Ctx, g.Registry())
	if err != nil {
		t.Fatal(err)
	}
	if err := plan.Apply(e.Ctx, false); err != nil {
		t.Fatal(err)
	}
	sys := access.SystemPrincipal("test")
	create := func(collection string, values map[string]any) string {
		t.Helper()
		r, err := g.store.Create(e.Ctx, sys, collection, values)
		if err != nil {
			t.Fatal(err)
		}
		return r["id"].(string)
	}
	page := create("pages", map[string]any{"title": "Draft"})
	create("redirects", map[string]any{"from": "/a", "to": "/b"})
	create("redirects", map[string]any{"from": "/b", "to": "https://example.com/c"})
	create("redirects", map[string]any{"from": "/c", "to": "/d"})
	create("redirects", map[string]any{"from": "/draft", "to_record": "pages:" + page})
	create("redirects", map[string]any{"from": `/x/(\d+)`, "match": "regex", "to": "/y/$1"})

	r := e.g.checkRedirects(e.sync())
	if got := find(r, "redirects"); got == nil || got.Message != "5 (0 automatic, 1 of at most 200 by regular expression); automatic redirects on" {
		t.Errorf("summary: %+v", r)
	}
	if got := find(r, "redirect chains"); got == nil || got.Status != doctor.StatusWarn ||
		!strings.Contains(got.Message, "/a → /b → /c") || !strings.Contains(got.Message, "/b → /c") {
		t.Errorf("chains: %+v", r)
	}
	if got := find(r, "redirects to pages"); got == nil || !strings.Contains(got.Message, "/draft") {
		t.Errorf("pages: %+v", r)
	}
}

// redirectLocaleEnv is a Pannier in English, Spanish (under /es) and German
// (on a host of its own, or under /de with sameHost) with pages and
// redirects, its tables made.
func redirectLocaleEnv(t *testing.T, sameHost bool) (*doctorEnv, *Pannier) {
	t.Helper()
	e := doctorTestEnv(t)
	hosts := map[string]string{"de": "https://example.de"}
	if sameHost {
		hosts = nil
	}
	g, err := New(Config{
		Collections: []*schema.Collection{
			{Name: "pages", Singular: "Page", Drafts: true, Fields: []*schema.Field{schema.Text("title", schema.Required, schema.Localized), schema.Slug("slug", "title", schema.Localized)}},
			{Name: "notes", Singular: "Note", Fields: []*schema.Field{schema.Text("title", schema.Required), schema.Slug("slug", "title")}},
			redirects.Collection(),
		},
		Locales: []schema.Locale{{Code: "en", Label: "English"}, {Code: "es", Label: "Español"}, {Code: "de", Label: "Deutsch"}},
		Site: Site{URL: "https://example.com", Locales: hosts,
			Routes: map[string]Route{"pages": {Path: "/{slug}"}, "notes": {Path: "/notes/{slug}"}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	g.siteURL = "https://example.com"
	e.g = g
	plan, err := store.PlanMigration(e.Ctx, g.Registry())
	if err != nil {
		t.Fatal(err)
	}
	if err := plan.Apply(e.Ctx, false); err != nil {
		t.Fatal(err)
	}
	return e, g
}

// pannier:migrate gives the automatic redirects made before redirects had
// a Language the language of their address, where that is certain: by
// the path's prefix, or the default locale for a collection that is the
// same in every language. Where German has a host of its own, any path
// could be on either host, so a localized page's redirect stays for every
// language; manual redirects stay as they are.
func TestMigrateGivesAutomaticRedirectsTheirLanguage(t *testing.T) {
	t.Run("one host", func(t *testing.T) {
		testFillRedirectLocales(t, true, map[string]string{"/es/puerto": "es", "/harbour": "en", "/notes/old": "en", "/es/manual": ""})
	})
	t.Run("a host per locale", func(t *testing.T) {
		testFillRedirectLocales(t, false, map[string]string{"/es/puerto": "", "/harbour": "", "/notes/old": "en", "/es/manual": ""})
	})
}

func testFillRedirectLocales(t *testing.T, sameHost bool, want map[string]string) {
	e, g := redirectLocaleEnv(t, sameHost)
	sys := access.SystemPrincipal("test")
	create := func(collection string, values map[string]any) string {
		t.Helper()
		r, err := g.store.Create(e.Ctx, sys, collection, values)
		if err != nil {
			t.Fatal(err)
		}
		return r["id"].(string)
	}
	if need, err := g.redirectsNeedLocales(e.Ctx); err != nil || need {
		t.Fatalf("with the column: need = %v, %v", need, err)
	}
	page := create("pages", map[string]any{"title": "Harbour"})
	note := create("notes", map[string]any{"title": "Note"})
	create("redirects", map[string]any{"from": "/es/puerto", "to_record": "pages:" + page, "source": "automatic"})
	create("redirects", map[string]any{"from": "/harbour", "to_record": "pages:" + page, "source": "automatic"})
	create("redirects", map[string]any{"from": "/notes/old", "to_record": "notes:" + note, "source": "automatic"})
	create("redirects", map[string]any{"from": "/es/manual", "to": "/x"})
	if err := lschema.Alter(e.Ctx, "redirects", func(t *lschema.Blueprint) { t.DropColumn("locale") }); err != nil {
		t.Fatal(err)
	}
	need, err := g.redirectsNeedLocales(e.Ctx)
	if err != nil || !need {
		t.Fatalf("without the column: need = %v, %v", need, err)
	}
	plan, err := store.PlanMigration(e.Ctx, g.Registry())
	if err != nil {
		t.Fatal(err)
	}
	if err := plan.Apply(e.Ctx, false); err != nil {
		t.Fatal(err)
	}
	filled := 0
	for _, locale := range want {
		if locale != "" {
			filled++
		}
	}
	n, err := g.fillRedirectLocales(e.Ctx)
	if err != nil || n != filled {
		t.Fatalf("filled %d, %v; want %d", n, err, filled)
	}
	var rows []struct {
		From   string  `db:"from"`
		Locale *string `db:"locale"`
	}
	if err := db.Table("redirects").Select("from", "locale").GetInto(e.Ctx, &rows); err != nil {
		t.Fatal(err)
	}
	for _, r := range rows {
		if got := deref(r.Locale); got != want[r.From] {
			t.Errorf("%s: locale = %q, want %q", r.From, got, want[r.From])
		}
	}
}

// The doctor names a rule's language, and warns about rules for a
// language the site no longer has.
func TestDoctorChecksRedirectLanguages(t *testing.T) {
	e, g := redirectLocaleEnv(t, false)
	sys := access.SystemPrincipal("test")
	for _, values := range []map[string]any{
		{"from": "/a", "to": "/b", "locale": "de"},
		{"from": "/b", "to": "/c", "locale": "de"},
		{"from": "/b", "to": "/elsewhere"},
		{"from": "/gone-language", "to": "/x", "locale": "es"},
	} {
		if _, err := g.store.Create(e.Ctx, sys, "redirects", values); err != nil {
			t.Fatal(err)
		}
	}
	// Spanish is no longer one of the site's locales.
	if _, err := db.Table("redirects").WhereEq("from", "/gone-language").Update(e.Ctx, map[string]any{"locale": "fr"}); err != nil {
		t.Fatal(err)
	}
	r := e.g.checkRedirects(e.sync())
	if got := find(r, "redirect chains"); got == nil || !strings.Contains(got.Message, "/a (de) → /b") {
		t.Errorf("chains: %+v", r)
	}
	if got := find(r, "redirect languages"); got == nil || !strings.Contains(got.Message, "/gone-language (fr)") {
		t.Errorf("languages: %+v", r)
	}
}

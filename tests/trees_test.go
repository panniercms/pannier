package tests

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"

	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/routing"
	"go.laravel.com/web"

	"github.com/panniercms/pannier"
	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/internal/testkit"
	"github.com/panniercms/pannier/redirects"
	"github.com/panniercms/pannier/schema"
)

// Page trees (ADR 0040, phase 2): routes, redirects, sitemaps, links and
// breadcrumbs follow the tree.

// withTree is a site in English and French (under /fr) with a tree of pages
// that have drafts and a localized slug, at {_path}; articles link to
// them; and redirects.
func withTree(cfg *pannier.Config) {
	cfg.Locales = []schema.Locale{{Code: "en", Label: "English"}, {Code: "fr", Label: "Français"}}
	cfg.Collections = append(cfg.Collections,
		&schema.Collection{Name: "pages", Singular: "Page", Drafts: true, Tree: true, Fields: []*schema.Field{
			schema.Text("title", schema.Required, schema.Localized),
			schema.Slug("slug", "title", schema.Localized),
		}},
		&schema.Collection{Name: "promos", Singular: "Promo", Fields: []*schema.Field{
			schema.Text("title", schema.Required), schema.Link("cta", schema.Targets("pages")),
		}},
		redirects.Collection(),
	)
	cfg.Site = pannier.Site{URL: "https://example.com", Routes: map[string]pannier.Route{"pages": {Path: "{_path}"}}}
}

// treeRoutes serve a page at its path, as a monolith's catch-all does.
func treeRoutes(route *routing.Router, _ *config.Config) {
	route.Get("/{path...}", func(r *web.Request) *web.Response {
		page, err := pannier.From(r).Site().Collection("pages").AtPath(r, r.PathValue("path"))
		if errors.Is(err, store.ErrNotFound) {
			return web.Abort(http.StatusNotFound)
		}
		if err != nil {
			return web.Fail(err)
		}
		return web.Text("Page: " + page["title"].(string))
	})
}

func newTreeSite(t *testing.T) redirectSite {
	t.Helper()
	client, cms := testkit.NewAppWith(t, withTree, laravel.Options{Routes: laravel.Routes{Web: treeRoutes}}, nil)
	return redirectSite{t: t, client: client.WithoutRedirects(), cms: cms, ctx: client.Context()}
}

func TestTreeRoutesRedirectsAndSitemap(t *testing.T) {
	s := newTreeSite(t)
	about := s.create("pages", map[string]any{"title": "About", "_publish": true})
	team := s.create("pages", map[string]any{"title": "Team", "parent": about, "_publish": true})
	ada := s.create("pages", map[string]any{"title": "Ada", "parent": team, "_publish": true})
	if _, err := s.q("pages").Locale("fr").Update(s.ctx, team, map[string]any{"title": "Équipe", "slug": "equipe", "_publish": true}); err != nil {
		t.Fatal(err)
	}
	s.client.Get("/about/team/ada").AssertOK().AssertSee("Page: Ada")
	s.client.Get("/about/team/").AssertOK().AssertSee("Page: Team")
	s.client.Get("/about/equipe").AssertNotFound()

	rec, err := s.q("pages").Locale("fr").Get(s.ctx, ada)
	if err != nil {
		t.Fatal(err)
	}
	if rec[pannier.URLKey] != "https://example.com/fr/about/equipe/ada" || rec[pannier.PathKey] != "/about/equipe/ada" {
		t.Fatalf("French record = %v", rec)
	}
	// Breadcrumbs: the ancestors and the page, root first, in the locale.
	data, _ := json.Marshal(rec[pannier.BreadcrumbsKey])
	if want := `[{"id":"` + about + `","title":"About","url":"https://example.com/fr/about"},{"id":"` + team + `","title":"Équipe","url":"https://example.com/fr/about/equipe"},{"id":"` + ada + `","title":"Ada","url":"https://example.com/fr/about/equipe/ada"}]`; string(data) != want {
		t.Fatalf("breadcrumbs =\n%s\nwant\n%s", data, want)
	}

	// A link to Ada follows her to her new address.
	promo := s.create("promos", map[string]any{"title": "Meet Ada", "cta": map[string]any{"type": "record", "collection": "pages", "id": ada}})

	// Team's French slug moved Team in French. Ada has no French of her own:
	// her French address is a fallback, which gets no redirect (ADR 0033).
	movedInFrench := []string{"/fr/about/team → pages:" + team + " (automatic, fr)"}
	s.wantRules(movedInFrench...)
	// A save moves the working copies only: nothing on the site moves.
	s.update("pages", about, map[string]any{"slug": "about-us"})
	s.wantRules(movedInFrench...)
	// Publishing it moves three pages: one redirect for each, in each
	// language it has, pointing at the page, so none chains.
	s.publish("pages", about)
	s.wantRules(append([]string{
		"/about → pages:" + about + " (automatic, en)",
		"/about/team → pages:" + team + " (automatic, en)",
		"/about/team/ada → pages:" + ada + " (automatic, en)",
		"/fr/about/equipe → pages:" + team + " (automatic, fr)",
	}, movedInFrench...)...)
	s.client.Get("/about/team/ada").AssertStatus(http.StatusMovedPermanently).AssertHeader("Location", "https://example.com/about-us/team/ada")
	s.client.Get("/about-us/team/ada").AssertOK()

	got, err := s.q("promos").Get(s.ctx, promo)
	if err != nil {
		t.Fatal(err)
	}
	if cta := got["cta"].(map[string]any); cta["_url"] != "https://example.com/about-us/team/ada" {
		t.Fatalf("cta = %v", cta)
	}

	// Moving Team to the top and back leaves no redirect over a page.
	s.update("pages", team, map[string]any{"parent": nil})
	s.publish("pages", team)
	s.client.Get("/team/ada").AssertOK()
	s.client.Get("/about-us/team/ada").AssertStatus(http.StatusMovedPermanently).AssertHeader("Location", "https://example.com/team/ada")
	s.update("pages", team, map[string]any{"parent": about})
	s.publish("pages", team)
	s.client.Get("/about-us/team/ada").AssertOK()
	for _, r := range s.rules() {
		if strings.HasPrefix(r, "/about-us/team") {
			t.Errorf("a redirect over a page: %s", r)
		}
	}

	// A page under a page that is not published is not on the site, nor
	// in the sitemap.
	draft := s.create("pages", map[string]any{"title": "Draft section"})
	hidden := s.create("pages", map[string]any{"title": "Hidden", "parent": draft, "_publish": true})
	rec, err = s.q("pages").Get(s.ctx, hidden)
	if err != nil {
		t.Fatal(err)
	}
	if rec[pannier.URLKey] != nil || rec[pannier.PathKey] != nil || rec[pannier.BreadcrumbsKey] != nil {
		t.Fatalf("a page under a draft = %v", rec)
	}
	_, urls := readSitemap(t, s.client, "")
	var locs []string
	for _, u := range urls {
		locs = append(locs, u.Loc)
	}
	// Each page in the languages it has: Team alone has French.
	if strings.Contains(strings.Join(locs, " "), "hidden") || len(locs) != 4 {
		t.Fatalf("sitemap = %v", locs)
	}
	s.client.Get("/draft-section/hidden").AssertNotFound()
}

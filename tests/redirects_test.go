package tests

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"testing"

	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/db"
	"go.laravel.com/laraveltest"
	"go.laravel.com/routing"
	"go.laravel.com/web"
	"go.laravel.com/webtest"

	"github.com/panniercms/pannier"
	"github.com/panniercms/pannier/internal/engine"
	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/internal/testkit"
	"github.com/panniercms/pannier/internal/version"
	"github.com/panniercms/pannier/redirects"
	"github.com/panniercms/pannier/schema"
)

// Redirects (ADR 0033, phase 3).

// withRedirects is a site in English and Spanish (under /es) and German (on
// a host of its own), with posts that have drafts and a localized slug,
// notes without drafts in one language, and the redirects collection.
func withRedirects(cfg *pannier.Config) {
	cfg.Locales = []schema.Locale{{Code: "en", Label: "English"}, {Code: "es", Label: "Español"}, {Code: "de", Label: "Deutsch"}}
	cfg.Collections = append(cfg.Collections,
		&schema.Collection{Name: "posts", Singular: "Post", Drafts: true, Fields: []*schema.Field{
			schema.Text("title", schema.Required, schema.Localized),
			schema.Slug("slug", "title", schema.Unique, schema.Localized),
		}},
		&schema.Collection{Name: "notes", Singular: "Note", Fields: []*schema.Field{
			schema.Text("title", schema.Required), schema.Slug("slug", "title", schema.Unique),
		}},
		redirects.Collection(),
	)
	cfg.Site = pannier.Site{
		URL:     "https://example.com",
		Locales: map[string]string{"de": "https://example.de"},
		Routes: map[string]pannier.Route{
			"posts": {Path: "/posts/{slug}"},
			"notes": {Path: "/notes/{slug}"},
		},
		MaxRegexRedirects: 2,
	}
}

// pageRoutes are the site's pages, as an application renders them: a post
// or a note by its slug, 404 when there is none.
func pageRoutes(route *routing.Router, _ *config.Config) {
	page := func(collection, locale string) func(r *web.Request) *web.Response {
		return func(r *web.Request) *web.Response {
			q := pannier.From(r).Site().Collection(collection)
			if locale == "en" && r.Host == "example.de" {
				q = q.Locale("de")
			} else if locale != "" {
				q = q.Locale(locale)
			}
			rec, err := q.Where("slug", pannier.Eq, r.PathValue("slug")).First(r)
			if err != nil {
				return web.Fail(err)
			}
			return web.Text("Page: " + rec["title"].(string))
		}
	}
	route.Get("/posts/{slug}", page("posts", "en"))
	route.Get("/es/posts/{slug}", page("posts", "es"))
	route.Get("/notes/{slug}", page("notes", ""))
	route.Get("/live", func(*web.Request) *web.Response { return web.Text("Live") })
	route.Fallback(func(*web.Request) *web.Response { return web.Abort(http.StatusNotFound) })
}

type redirectSite struct {
	t      *testing.T
	client *laraveltest.Client
	cms    *pannier.Pannier
	ctx    context.Context
}

func newRedirectSite(t *testing.T, configure ...func(*pannier.Config)) redirectSite {
	t.Helper()
	client, cms := testkit.NewAppWith(t, func(cfg *pannier.Config) {
		withRedirects(cfg)
		for _, c := range configure {
			c(cfg)
		}
	}, laravel.Options{Routes: laravel.Routes{Web: pageRoutes}}, nil)
	return redirectSite{t: t, client: client.WithoutRedirects(), cms: cms, ctx: client.Context()}
}

func (s redirectSite) q(collection string) *pannier.Query {
	return s.cms.System("test").Collection(collection)
}

func (s redirectSite) create(collection string, values map[string]any) string {
	s.t.Helper()
	r, err := s.q(collection).Create(s.ctx, values)
	if err != nil {
		s.t.Fatalf("create %s: %v", collection, err)
	}
	return r["id"].(string)
}

func (s redirectSite) update(collection, id string, values map[string]any) {
	s.t.Helper()
	if _, err := s.q(collection).Update(s.ctx, id, values); err != nil {
		s.t.Fatalf("update %s: %v", collection, err)
	}
}

func (s redirectSite) publish(collection, id string) {
	s.t.Helper()
	if _, err := engine.Store(s.cms).Publish(s.ctx, s.cms.System("test").Principal(), collection, id, store.PublishOptions{}); err != nil {
		s.t.Fatalf("publish: %v", err)
	}
}

// rules returns the redirects as "from → target (source, locale)", sorted.
func (s redirectSite) rules() []string {
	s.t.Helper()
	page, err := s.q("redirects").Limit(100).List(s.ctx)
	if err != nil {
		s.t.Fatal(err)
	}
	var out []string
	for _, r := range page.Items {
		target, _ := r["to"].(string)
		if ref, _ := r["to_record"].(string); ref != "" {
			target = ref
		}
		source := r["source"].(string)
		if locale, _ := r["locale"].(string); locale != "" {
			source += ", " + locale
		}
		out = append(out, r["from"].(string)+" → "+target+" ("+source+")")
	}
	slices.Sort(out)
	return out
}

func (s redirectSite) wantRules(want ...string) {
	s.t.Helper()
	got := s.rules()
	if !slices.Equal(got, want) {
		s.t.Errorf("redirects =\n  %s\nwant\n  %s", strings.Join(got, "\n  "), strings.Join(want, "\n  "))
	}
}

func TestRedirectsCollectionIsChecked(t *testing.T) {
	s := newRedirectSite(t)
	note := s.create("notes", map[string]any{"title": "Hello"})
	invalid := func(values map[string]any, field, message string) {
		t.Helper()
		_, err := s.q("redirects").Create(s.ctx, values)
		var e *store.InvalidError
		if !errors.As(err, &e) {
			t.Fatalf("%v: err = %v, want a field error", values, err)
		}
		if got := strings.Join(e.Problems.Messages(field), " "); !strings.Contains(got, message) {
			t.Errorf("%v: %s = %q, want %q (all: %v)", values, field, got, message, e.Problems)
		}
	}
	invalid(map[string]any{"from": "old", "to": "/new"}, "from", "starts with /")
	invalid(map[string]any{"from": "/old"}, "to", "but not both")
	invalid(map[string]any{"from": "/old", "to": "/new", "to_record": "notes:" + note}, "to", "but not both")
	invalid(map[string]any{"from": "/old", "to": "new"}, "to", "starts with /")
	invalid(map[string]any{"from": "/old", "status": "410", "to": "/new"}, "to", "gone for good")
	invalid(map[string]any{"from": "/old", "to_record": "redirects:" + note}, "to_record", "has addresses on the site")
	invalid(map[string]any{"from": "/old", "to_record": "notes:0193f1c2-0000-7000-8000-000000000000"}, "to_record", "no longer exists")
	invalid(map[string]any{"from": "/old", "to": "/new", "match": "prefix", "force": true}, "force", "Only an exact")
	invalid(map[string]any{"from": "/blog", "to": "/blog/archive", "match": "prefix"}, "to", "again and again")
	invalid(map[string]any{"from": "/a/(", "to": "/b", "match": "regex"}, "from", "regular expression")
	invalid(map[string]any{"from": "/same", "to": "/same/"}, "to", "back to itself")

	// Paths are normalised: no host, no trailing slash, encoding canonical.
	id := s.create("redirects", map[string]any{"from": "https://example.com/Café/old/?x=1#top", "to": " /new "})
	rec, err := s.q("redirects").Get(s.ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if rec["from"] != "/Caf%C3%A9/old?x=1" || rec["to"] != "/new" || rec["status"] != "301" || rec["source"] != "manual" {
		t.Errorf("normalised = %v", rec)
	}
	// A 410 needs no target.
	s.create("redirects", map[string]any{"from": "/gone", "status": "410"})

	// Loops through other exact rules are refused, naming the way round.
	s.create("redirects", map[string]any{"from": "/a", "to": "/b"})
	s.create("redirects", map[string]any{"from": "/b", "to": "https://example.com/c"})
	invalid(map[string]any{"from": "/c", "to": "/a"}, "to", "This would send /c to /a to /b and back to /c.")
	// A chain is allowed.
	s.create("redirects", map[string]any{"from": "/c", "to": "/d"})

	// At most MaxRegexRedirects regex rules.
	s.create("redirects", map[string]any{"from": `/r1/(\d+)`, "match": "regex", "to": "/n/$1"})
	s.create("redirects", map[string]any{"from": `/r2/(.*)`, "match": "regex", "to": "/m/$1"})
	invalid(map[string]any{"from": `/r3/(.*)`, "match": "regex", "to": "/o/$1"}, "match", "at most 2")
}

func TestRedirectsAreServedWhereTheSiteHasNoPage(t *testing.T) {
	s := newRedirectSite(t)
	c := s.client
	note := s.create("notes", map[string]any{"title": "Live note"})
	s.create("redirects", map[string]any{"from": "/old", "to": "/notes/live-note"})
	s.create("redirects", map[string]any{"from": "/temp", "to": "https://elsewhere.example/x", "status": "302"})
	s.create("redirects", map[string]any{"from": "/blog", "match": "prefix", "to": "/archive"})
	s.create("redirects", map[string]any{"from": `/items/(\d+)`, "match": "regex", "to": "/notes/item-$1"})
	s.create("redirects", map[string]any{"from": "/gone", "status": "410"})
	s.create("redirects", map[string]any{"from": "/page", "to_record": "notes:" + note})
	// Live content wins: this rule never applies...
	s.create("redirects", map[string]any{"from": "/live", "to": "/elsewhere"})

	c.Get("/old").AssertStatus(http.StatusMovedPermanently).
		AssertHeader("Location", "/notes/live-note").
		AssertHeader("Cache-Control", "public, max-age=86400")
	c.Get("/old/?utm=x").AssertStatus(http.StatusMovedPermanently).AssertHeader("Location", "/notes/live-note?utm=x")
	c.Get("/temp").AssertStatus(http.StatusFound).
		AssertHeader("Location", "https://elsewhere.example/x").
		AssertHeader("Cache-Control", "no-cache")
	c.Get("/blog/2024/hello").AssertStatus(http.StatusMovedPermanently).AssertHeader("Location", "/archive/2024/hello")
	c.Get("/blog").AssertStatus(http.StatusMovedPermanently).AssertHeader("Location", "/archive")
	c.Get("/blogger").AssertStatus(http.StatusNotFound)
	c.Get("/items/42").AssertStatus(http.StatusMovedPermanently).AssertHeader("Location", "/notes/item-42")
	c.Get("/items/x").AssertStatus(http.StatusNotFound)
	c.Get("/gone").AssertStatus(http.StatusGone)
	c.Get("/page").AssertStatus(http.StatusMovedPermanently).AssertHeader("Location", "https://example.com/notes/live-note")
	c.Get("/live").AssertOK().AssertSee("Live")
	c.Get("/notes/live-note").AssertOK().AssertSee("Page: Live note")
	c.Get("/nothing").AssertStatus(http.StatusNotFound)
	// Not for the admin, the API or the media.
	s.create("redirects", map[string]any{"from": "/api/v1/nothing", "to": "/old"})
	c.GetJSON("/api/v1/nothing").AssertStatus(http.StatusNotFound)
}

// A prefix or regex rule to a path answers with a path on this site, never
// "//host" or "/\\host", however the request's path begins, encoded or not
// (security review M2).
func TestServedRedirectsStayOnSite(t *testing.T) {
	s := newRedirectSite(t)
	c := s.client
	s.create("redirects", map[string]any{"from": "/old", "match": "prefix", "to": "/"})
	s.create("redirects", map[string]any{"from": `/go/(.*)`, "match": "regex", "to": "/$1"})
	for _, path := range []string{
		"/old//evil.example/x", "/old/%2Fevil.example/x", "/old/%2F%2Fevil.example/x", "/old/%5Cevil.example/x",
		"/old/%09/evil.example/x", "/go//evil.example/x", "/go/%2Fevil.example/x", "/go/%5Cevil.example/x",
	} {
		res := c.Get(path).AssertStatus(http.StatusMovedPermanently)
		loc := res.Header.Get("Location")
		if !strings.HasPrefix(loc, "/") || strings.HasPrefix(loc, "//") || strings.HasPrefix(loc, "/\\") ||
			strings.ContainsAny(loc[:min(len(loc), 2)], "\t\r\n") || !strings.HasSuffix(loc, "evil.example/x") {
			t.Errorf("GET %s: Location %q", path, loc)
		}
	}
	c.Get("/old/fine").AssertStatus(http.StatusMovedPermanently).AssertHeader("Location", "/fine")
}

func TestForcedRedirectsComeBeforeTheSitesPages(t *testing.T) {
	s := newRedirectSite(t)
	s.create("redirects", map[string]any{"from": "/live", "to": "/new-home", "force": true, "status": "308"})
	s.client.Get("/live").AssertStatus(http.StatusPermanentRedirect).AssertHeader("Location", "/new-home")
}

func TestServedChainsAreFollowed(t *testing.T) {
	s := newRedirectSite(t)
	note := s.create("notes", map[string]any{"title": "End"})
	s.create("redirects", map[string]any{"from": "/one", "to": "/two"})
	s.create("redirects", map[string]any{"from": "/two", "to": "https://example.com/three"})
	s.create("redirects", map[string]any{"from": "/three", "to_record": "notes:" + note})
	// One redirect, straight to the end.
	s.client.Get("/one").AssertStatus(http.StatusMovedPermanently).AssertHeader("Location", "https://example.com/notes/end")
	s.client.Get("/two").AssertStatus(http.StatusMovedPermanently).AssertHeader("Location", "https://example.com/notes/end")
}

func TestAutomaticRedirectsOnPublish(t *testing.T) {
	s := newRedirectSite(t)
	post := s.create("posts", map[string]any{"title": "First"})
	// A draft's slug changes as often as it likes: nothing was public.
	s.update("posts", post, map[string]any{"title": "Second", "slug": "second"})
	s.update("posts", post, map[string]any{"title": "Third", "slug": "third"})
	s.publish("posts", post)
	s.wantRules()

	// The published slug changes in a draft: nothing until it is published.
	s.update("posts", post, map[string]any{"slug": "fourth"})
	s.wantRules()
	s.publish("posts", post)
	ref := "posts:" + post
	s.wantRules("/posts/third → " + ref + " (automatic, en)")

	// Renamed twice more: every old address points at the record, no chain.
	s.update("posts", post, map[string]any{"slug": "fifth"})
	s.publish("posts", post)
	s.update("posts", post, map[string]any{"slug": "sixth"})
	s.publish("posts", post)
	s.wantRules(
		"/posts/fifth → "+ref+" (automatic, en)",
		"/posts/fourth → "+ref+" (automatic, en)",
		"/posts/third → "+ref+" (automatic, en)",
	)
	s.client.Get("/posts/third").AssertStatus(http.StatusMovedPermanently).AssertHeader("Location", "https://example.com/posts/sixth")
	s.client.Get("/posts/sixth").AssertOK()

	// Back to an old address: its redirect goes, the one from sixth comes.
	s.update("posts", post, map[string]any{"slug": "fourth"})
	s.publish("posts", post)
	s.wantRules(
		"/posts/fifth → "+ref+" (automatic, en)",
		"/posts/sixth → "+ref+" (automatic, en)",
		"/posts/third → "+ref+" (automatic, en)",
	)

	// Every automatic redirect is in the publish's changeset.
	history, err := engine.Store(s.cms).History(s.ctx, s.cms.System("test").Principal(), "posts", post)
	if err != nil {
		t.Fatal(err)
	}
	changeset := history[0].ChangesetID
	n, err := db.Table(version.Table).WhereEq("subject", "redirects").WhereEq("changeset_id", changeset).Count(s.ctx)
	if err != nil || n != 2 {
		t.Errorf("redirect versions in the publish's changeset = %d, %v; want 2 (one deleted, one added)", n, err)
	}

	// Unpublished: its redirects answer 404 until it is back.
	if _, err := engine.Store(s.cms).Unpublish(s.ctx, s.cms.System("test").Principal(), "posts", post); err != nil {
		t.Fatal(err)
	}
	s.client.Get("/posts/third").AssertStatus(http.StatusNotFound)
	s.publish("posts", post)
	s.client.Get("/posts/third").AssertStatus(http.StatusMovedPermanently)
}

func TestAutomaticRedirectsPerLocale(t *testing.T) {
	s := newRedirectSite(t)
	post := s.create("posts", map[string]any{"title": "Harbour", "_publish": true})
	if _, err := s.q("posts").Locale("es").Update(s.ctx, post, map[string]any{"title": "Puerto", "slug": "puerto", "_publish": true}); err != nil {
		t.Fatal(err)
	}
	s.wantRules()
	if _, err := s.q("posts").Locale("es").Update(s.ctx, post, map[string]any{"slug": "to-puerto", "_publish": true}); err != nil {
		t.Fatal(err)
	}
	ref := "posts:" + post
	s.wantRules("/es/posts/puerto → " + ref + " (automatic, es)")
	// The Spanish address leads to the Spanish page.
	s.client.Get("/es/posts/puerto").AssertStatus(http.StatusMovedPermanently).
		AssertHeader("Location", "https://example.com/es/posts/to-puerto")

	// The English slug changes: the redirect is for English, the language
	// whose address moved. The record has no German translation, so it has
	// no German page of its own, and the same path on the German host is
	// not this redirect's.
	s.update("posts", post, map[string]any{"slug": "the-harbour", "_publish": true})
	s.wantRules(
		"/es/posts/puerto → "+ref+" (automatic, es)",
		"/posts/harbour → "+ref+" (automatic, en)",
	)
	s.client.Get("/posts/harbour").AssertStatus(http.StatusMovedPermanently).
		AssertHeader("Location", "https://example.com/posts/the-harbour")
	s.client.Get("https://example.de/posts/harbour").AssertStatus(http.StatusNotFound)
	// The Spanish address leads to the Spanish page.
	s.client.Get("/es/posts/puerto").AssertStatus(http.StatusMovedPermanently).
		AssertHeader("Location", "https://example.com/es/posts/to-puerto")
}

// German is on a host of its own, so its pages have the same paths as the
// English ones: a German page that moves gets a German redirect beside the
// English one, from the same path, and each host answers with its own.
func TestAutomaticRedirectsOnAHostPerLocale(t *testing.T) {
	s := newRedirectSite(t)
	post := s.create("posts", map[string]any{"title": "Harbour", "_publish": true})
	if _, err := s.q("posts").Locale("de").Update(s.ctx, post, map[string]any{"title": "Hafen", "slug": "harbour", "_publish": true}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.q("posts").Locale("de").Update(s.ctx, post, map[string]any{"slug": "hafen", "_publish": true}); err != nil {
		t.Fatal(err)
	}
	ref := "posts:" + post
	s.wantRules("/posts/harbour → " + ref + " (automatic, de)")
	// The English page is still at /posts/harbour; the German one moved.
	s.client.Get("https://example.de/posts/harbour").AssertStatus(http.StatusMovedPermanently).
		AssertHeader("Location", "https://example.de/posts/hafen")

	s.update("posts", post, map[string]any{"slug": "the-harbour", "_publish": true})
	s.wantRules(
		"/posts/harbour → "+ref+" (automatic, de)",
		"/posts/harbour → "+ref+" (automatic, en)",
	)
	s.client.Get("/posts/harbour").AssertStatus(http.StatusMovedPermanently).
		AssertHeader("Location", "https://example.com/posts/the-harbour")
	s.client.Get("https://example.de/posts/harbour").AssertStatus(http.StatusMovedPermanently).
		AssertHeader("Location", "https://example.de/posts/hafen")

	// The German page moves back: only the German redirect goes.
	if _, err := s.q("posts").Locale("de").Update(s.ctx, post, map[string]any{"slug": "harbour", "_publish": true}); err != nil {
		t.Fatal(err)
	}
	s.wantRules(
		"/posts/hafen → "+ref+" (automatic, de)",
		"/posts/harbour → "+ref+" (automatic, en)",
	)
}

// RecordMoved, as a page tree calls it, gives each redirect the locale
// whose path moved, and the default locale for a collection that is the
// same in every language.
func TestRecordMovedSetsTheLanguage(t *testing.T) {
	s := newRedirectSite(t)
	note := s.create("notes", map[string]any{"title": "Tree"})
	err := db.Transaction(s.ctx, func(ctx context.Context) error {
		return s.cms.RecordMoved(ctx, "notes", note,
			map[string]string{"": "/notes/old", "es": "/es/notes/antiguo"},
			map[string]string{"": "/notes/tree", "es": "/es/notes/dentro"})
	})
	if err != nil {
		t.Fatal(err)
	}
	ref := "notes:" + note
	s.wantRules("/es/notes/antiguo → "+ref+" (automatic, es)", "/notes/old → "+ref+" (automatic, en)")
}

func TestAutomaticRedirectsWithoutDrafts(t *testing.T) {
	s := newRedirectSite(t)
	note := s.create("notes", map[string]any{"title": "Note"})
	s.update("notes", note, map[string]any{"slug": "renamed"})
	s.wantRules("/notes/note → notes:" + note + " (automatic, en)")
	// A restore is a save too.
	history, err := engine.Store(s.cms).History(s.ctx, s.cms.System("test").Principal(), "notes", note)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := engine.Store(s.cms).Restore(s.ctx, s.cms.System("test").Principal(), "notes", note, history[len(history)-1].Number); err != nil {
		t.Fatal(err)
	}
	s.wantRules("/notes/renamed → notes:" + note + " (automatic, en)")
}

func TestAutomaticRedirectsCanBeSkipped(t *testing.T) {
	s := newRedirectSite(t)
	note := s.create("notes", map[string]any{"title": "Note"})
	if _, err := s.q("notes").Update(redirects.WithoutAuto(s.ctx), note, map[string]any{"slug": "quiet"}); err != nil {
		t.Fatal(err)
	}
	s.wantRules()
}

func TestAutomaticRedirectsCanBeTurnedOff(t *testing.T) {
	off := newRedirectSite(t, func(cfg *pannier.Config) { cfg.Site.AutoRedirects = new(false) })
	other := off.create("notes", map[string]any{"title": "Note"})
	off.update("notes", other, map[string]any{"slug": "loud"})
	off.wantRules()
}

func TestAutomaticRedirectRollsBackWithItsWrite(t *testing.T) {
	stop := errors.New("stop")
	s := newRedirectSite(t, func(cfg *pannier.Config) {
		cfg.Hooks = append(cfg.Hooks, pannier.Hook{Collection: "notes", BeforeCommit: func(ctx context.Context, e store.Event) error {
			if e.Op == version.Updated && e.Record["slug"] == "fails" {
				return stop
			}
			return nil
		}})
	})
	note := s.create("notes", map[string]any{"title": "Note"})
	if _, err := s.q("notes").Update(s.ctx, note, map[string]any{"slug": "fails"}); !errors.Is(err, stop) {
		t.Fatalf("err = %v", err)
	}
	s.wantRules()
	s.client.Get("/notes/note").AssertOK()
}

func TestRedirectsAPI(t *testing.T) {
	s := newRedirectSite(t)
	note := s.create("notes", map[string]any{"title": "Note"})
	s.create("redirects", map[string]any{"from": "/old", "to": "/notes/note"})
	s.create("redirects", map[string]any{"from": "/page", "to_record": "notes:" + note})
	s.create("redirects", map[string]any{"from": "/gone", "status": "410"})

	// Guests may not read redirects unless the Public role may.
	s.client.GetJSON("/api/v1/seo/redirect?path=/old").AssertStatus(http.StatusForbidden)
	bearer := testkit.Token(t, s.client, "reader@example.com", "admin")
	get := func(path string) *webtest.Response {
		return s.client.WithHeader("Authorization", "Bearer "+bearer).GetJSON(path)
	}
	get("/api/v1/seo/redirect?path=/old/").AssertOK().
		AssertJSONPath("to", "https://example.com/notes/note").
		AssertJSONPath("status", float64(301))
	get("/api/v1/seo/redirect?path=/page").AssertOK().AssertJSONPath("to", "https://example.com/notes/note")
	get("/api/v1/seo/redirect?path=/gone").AssertOK().AssertJSONPath("status", float64(410)).AssertJSONPath("to", nil)
	get("/api/v1/seo/redirect?path=/nothing").AssertStatus(http.StatusNotFound)
	get("/api/v1/seo/redirect").AssertStatus(http.StatusUnprocessableEntity)

	res := get("/api/v1/seo/redirects").AssertOK().
		AssertJSONPath("data.0.from", "/gone").
		AssertJSONPath("data.1.from", "/old").
		AssertJSONPath("data.1.to", "https://example.com/notes/note").
		AssertJSONPath("data.2.to", "https://example.com/notes/note").
		AssertJSONPath("data.2.to_record", "notes:"+note)
	etag := res.Header.Get("ETag")
	s.client.WithHeader("Authorization", "Bearer "+bearer).WithHeader("If-None-Match", etag).
		GetJSON("/api/v1/seo/redirects").AssertStatus(http.StatusNotModified)
}

func TestAdminSaysWherePublishingMovesAPage(t *testing.T) {
	s := newRedirectSite(t)
	post := s.create("posts", map[string]any{"title": "Harbour", "_publish": true})
	b := browser(t, s.client, "eve@example.com", "admin")

	// The editor knows to ask, and the redirects' editor picks pages.
	b.Get("/admin/collections/posts/" + post).AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("collection.autoRedirects", true).Etc()
	})
	b.Get("/admin/collections/redirects/new").AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("collection.fields.3.name", "to_record").
			Equals("collection.fields.3.input", "recordRef").
			Equals("collection.fields.3.targets.0.name", "posts").
			Equals("collection.fields.3.targets.1.name", "notes").
			Equals("collection.fields.4.name", "locale").
			Equals("collection.fields.4.input", "locale").
			Equals("collection.fields.4.kind", "select").
			Equals("collection.fields.4.options", []any{"en", "es", "de"}).
			Equals("collection.fields.4.optionLabels.es", "Español").
			Equals("collection.fields.6.name", "source").
			Equals("collection.fields.6.readOnly", true).
			Equals("collection.columns", []any{"match", "locale", "status", "source"}).Etc()
	})

	// Nothing moves yet; an unsaved slug, or a saved one, moves the page.
	b.PostJSON("/admin/collections/posts/"+post+"/moves", map[string]any{"locale": "en"}).AssertOK().AssertJSONPath("moves", []any{})
	b.PostJSON("/admin/collections/posts/"+post+"/moves", map[string]any{"locale": "en", "values": map[string]any{"slug": "the-harbour"}}).AssertOK().
		AssertJSONPath("moves.0.locale", "en").
		AssertJSONPath("moves.0.from", "/posts/harbour").
		AssertJSONPath("moves.0.to", "/posts/the-harbour").
		// German has no translation: its page falls back to English, and
		// only the locales a record has count.
		AssertJSONMissing("moves.1")
	// The Spanish slug in Spanish moves the Spanish page only; it falls back to
	// the English one until it has its own, so the record has no Spanish page.
	b.PostJSON("/admin/collections/posts/"+post+"/moves", map[string]any{"locale": "es", "values": map[string]any{"slug": "puerto"}}).AssertOK().
		AssertJSONPath("moves", []any{})

	// Publishing with "Add a redirect" unticked adds none.
	s.update("posts", post, map[string]any{"slug": "quiet"})
	b.PostJSON("/admin/collections/posts/"+post+"/publish", map[string]any{"redirect": false})
	s.wantRules()
	// Save and publish, ticked.
	b.PatchJSON("/admin/collections/posts/"+post, map[string]any{"slug": "loud", "_publish": true})
	s.wantRules("/posts/quiet → posts:" + post + " (automatic, en)")
	// Save and publish, unticked.
	b.PatchJSON("/admin/collections/posts/"+post, map[string]any{"slug": "hushed", "_publish": true, "_redirect": false})
	s.wantRules("/posts/quiet → posts:" + post + " (automatic, en)")
}

func TestAdminShowsARedirectChain(t *testing.T) {
	s := newRedirectSite(t)
	first := s.create("redirects", map[string]any{"from": "/a", "to": "/b"})
	s.create("redirects", map[string]any{"from": "/b", "to": "/c"})
	note := s.create("notes", map[string]any{"title": "Note"})
	page := s.create("redirects", map[string]any{"from": "/p", "to_record": "notes:" + note})
	b := browser(t, s.client, "eve@example.com", "admin")
	b.Get("/admin/collections/redirects/" + first).AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("document.redirectChain", []any{"/b"}).Etc()
	})
	b.Get("/admin/collections/redirects/" + page).AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("document.redirectChain", []any{}).
			Equals("document.titles.to_record.notes:"+note, "Note").Etc()
	})
}

// A record published before its collection had drafts has a published copy
// but no publish version: its old address still counts.
func TestAutomaticRedirectsForARecordPublishedBeforeDrafts(t *testing.T) {
	s := newRedirectSite(t)
	post := s.create("posts", map[string]any{"title": "Old", "_publish": true})
	if _, err := db.Table(version.Table).WhereEq("subject", "posts").WhereEq("subject_id", post).WhereEq("op", "publish").Delete(s.ctx); err != nil {
		t.Fatal(err)
	}
	s.update("posts", post, map[string]any{"slug": "new", "_publish": true})
	s.wantRules("/posts/old → posts:" + post + " (automatic, en)")
}

// A redirect with a Language applies to requests in that language only:
// by path prefix (Spanish under /es) and by host (German on its own), and
// wins over a redirect for every language from the same path.
func TestRedirectsForOneLanguage(t *testing.T) {
	s := newRedirectSite(t)
	c := s.client
	s.create("redirects", map[string]any{"from": "/shop", "to": "/store"})
	s.create("redirects", map[string]any{"from": "/shop", "to": "/laden", "locale": "de"})
	s.create("redirects", map[string]any{"from": "/es/shop", "to": "/es/tienda", "locale": "es"})
	s.create("redirects", map[string]any{"from": "/only-german", "to": "/nur-deutsch", "locale": "de"})
	s.create("redirects", map[string]any{"from": "/docs", "match": "prefix", "to": "/dokumente", "locale": "de"})
	s.create("redirects", map[string]any{"from": `/item/(\d+)`, "match": "regex", "to": "/es/eidos/$1", "locale": "es"})

	c.Get("/shop").AssertStatus(http.StatusMovedPermanently).AssertHeader("Location", "/store")
	c.Get("https://example.de/shop").AssertStatus(http.StatusMovedPermanently).AssertHeader("Location", "/laden")
	c.Get("/es/shop").AssertStatus(http.StatusMovedPermanently).AssertHeader("Location", "/es/tienda")
	c.Get("/only-german").AssertStatus(http.StatusNotFound)
	c.Get("https://example.de/only-german").AssertStatus(http.StatusMovedPermanently).AssertHeader("Location", "/nur-deutsch")
	c.Get("/docs/install").AssertStatus(http.StatusNotFound)
	c.Get("https://example.de/docs/install").AssertStatus(http.StatusMovedPermanently).AssertHeader("Location", "/dokumente/install")
	// A regex for Spanish: /item/4 is an English address, so it does not apply.
	c.Get("/item/4").AssertStatus(http.StatusNotFound)

	// force keeps working for a rule with a language.
	s.create("redirects", map[string]any{"from": "/live", "to": "/leben", "force": true, "locale": "de"})
	c.Get("/live").AssertOK().AssertSee("Live")
	c.Get("https://example.de/live").AssertStatus(http.StatusMovedPermanently).AssertHeader("Location", "/leben")
}

func TestRedirectLanguageIsChecked(t *testing.T) {
	s := newRedirectSite(t)
	invalid := func(values map[string]any, field, message string) {
		t.Helper()
		_, err := s.q("redirects").Create(s.ctx, values)
		var e *store.InvalidError
		if !errors.As(err, &e) {
			t.Fatalf("%v: err = %v, want a field error", values, err)
		}
		if got := strings.Join(e.Problems.Messages(field), " "); !strings.Contains(got, message) {
			t.Errorf("%v: %s = %q, want %q (all: %v)", values, field, got, message, e.Problems)
		}
	}
	invalid(map[string]any{"from": "/old", "to": "/new", "locale": "fr"}, "locale", "one of the site's languages")

	// From is unique per language.
	s.create("redirects", map[string]any{"from": "/old", "to": "/new"})
	s.create("redirects", map[string]any{"from": "/old", "to": "/neu", "locale": "de"})
	invalid(map[string]any{"from": "/old", "to": "/other"}, "from", "already been taken")
	invalid(map[string]any{"from": "/old/", "to": "/other", "locale": "de"}, "from", "already been taken in Deutsch")
	// An empty Language is every language.
	id := s.create("redirects", map[string]any{"from": "/empty", "to": "/new", "locale": ""})
	if rec, _ := s.q("redirects").Get(s.ctx, id); rec["locale"] != nil {
		t.Errorf("locale = %#v, want nil", rec["locale"])
	}

	// Loops count per language: a German rule back to /a is no loop for an
	// English /a, but one for every language is.
	s.create("redirects", map[string]any{"from": "/a", "to": "/b", "locale": "en"})
	s.create("redirects", map[string]any{"from": "/b", "to": "/a", "locale": "de"})
	s.create("redirects", map[string]any{"from": "/c", "to": "/d", "locale": "de"})
	invalid(map[string]any{"from": "/d", "to": "/c"}, "to", "This would send /d to /c and back to /d.")
	invalid(map[string]any{"from": "/d", "to": "/c", "locale": "de"}, "to", "back to /d")
	s.create("redirects", map[string]any{"from": "/d", "to": "/c", "locale": "en"})
	// A prefix rule for German into itself on the English host is no loop.
	s.create("redirects", map[string]any{"from": "/blog", "match": "prefix", "to": "https://example.com/blog/archive", "locale": "de"})
	invalid(map[string]any{"from": "/blog", "match": "prefix", "to": "/blog/archive", "locale": "de"}, "from", "already been taken")
	invalid(map[string]any{"from": "/news", "match": "prefix", "to": "/news/archive", "locale": "de"}, "to", "again and again")
}

// The API answers for the locale asked, and lists each rule's language.
func TestRedirectsAPIPerLanguage(t *testing.T) {
	s := newRedirectSite(t)
	s.create("redirects", map[string]any{"from": "/shop", "to": "/store"})
	s.create("redirects", map[string]any{"from": "/shop", "to": "/laden", "locale": "de"})
	s.create("redirects", map[string]any{"from": "/es/shop", "to": "/es/tienda", "locale": "es"})
	bearer := testkit.Token(t, s.client, "reader@example.com", "admin")
	get := func(path string) *webtest.Response {
		return s.client.WithHeader("Authorization", "Bearer "+bearer).GetJSON(path)
	}
	get("/api/v1/seo/redirect?path=/shop").AssertOK().AssertJSONPath("to", "https://example.com/store")
	get("/api/v1/seo/redirect?path=/shop&locale=de").AssertOK().AssertJSONPath("to", "https://example.de/laden")
	get("/api/v1/seo/redirect?path=/es/shop").AssertOK().AssertJSONPath("to", "https://example.com/es/tienda")
	get("/api/v1/seo/redirect?path=/es/shop&locale=de").AssertStatus(http.StatusNotFound)
	get("/api/v1/seo/redirects").AssertOK().
		AssertJSONPath("data.0.from", "/es/shop").
		AssertJSONPath("data.0.locale", "es").
		AssertJSONPath("data.1.from", "/shop").
		AssertJSONPath("data.1.locale", nil).
		AssertJSONPath("data.2.from", "/shop").
		AssertJSONPath("data.2.locale", "de").
		AssertJSONPath("data.2.to", "https://example.de/laden")
}

// In a site without locales the Language is ignored.
func TestRedirectLanguageWithoutLocales(t *testing.T) {
	client, cms := testkit.NewAppWith(t, func(cfg *pannier.Config) {
		cfg.Collections = append(cfg.Collections, redirects.Collection())
		cfg.Site = pannier.Site{URL: "https://example.com"}
	}, laravel.Options{Routes: laravel.Routes{Web: pageRoutes}}, nil)
	ctx := client.Context()
	r, err := cms.System("test").Collection("redirects").Create(ctx, map[string]any{"from": "/x", "to": "/y", "locale": "fr"})
	if err != nil {
		t.Fatal(err)
	}
	if r["locale"] != nil {
		t.Errorf("locale = %#v, want nil", r["locale"])
	}
	client.WithoutRedirects().Get("/x").AssertStatus(http.StatusMovedPermanently).AssertHeader("Location", "/y")
}

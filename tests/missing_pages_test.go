package tests

import (
	"net/http"
	"net/url"
	"os"
	"sort"
	"strconv"
	"strings"
	"testing"

	"go.laravel.com/db"
	"go.laravel.com/webtest"

	"github.com/panniercms/pannier"
	"github.com/panniercms/pannier/internal/audit"
	"github.com/panniercms/pannier/internal/missingpages"
)

// The log of missing pages (ADR 0033, note of 2026-12-20, section 2).

// newMissingSite is the redirects' site, indexed, so it logs its 404s.
func newMissingSite(t *testing.T, configure ...func(*pannier.Config)) redirectSite {
	t.Helper()
	s := newRedirectSite(t, append([]func(*pannier.Config){func(cfg *pannier.Config) { cfg.Site.Index = new(true) }}, configure...)...)
	missingTableShared(t, s)
	return s
}

// missingTableShared creates the log's table in PostgreSQL's shared test
// database, migrated once for the first test's application, which may have
// no redirects: inside the test's transaction, which rolls it back. On
// SQLite each test's database is migrated with its own application already.
func missingTableShared(t *testing.T, s redirectSite) {
	t.Helper()
	if os.Getenv("PANNIER_TEST_DATABASE_URL") != "" && !hasTable(t, s.client, missingpages.Table) {
		if err := missingpages.Migration.Run(s.client.Context()); err != nil {
			t.Fatal(err)
		}
	}
}

// flush writes what the server counted, as the tick does once a minute.
func (s redirectSite) flush() {
	s.t.Helper()
	if err := s.client.Tick("pannier:missing-pages"); err != nil {
		s.t.Fatal(err)
	}
}

// missing returns the log as "path locale hits", sorted.
func (s redirectSite) missing() []string {
	s.t.Helper()
	var rows []missingpages.Row
	if err := db.Table(missingpages.Table).GetInto(s.ctx, &rows); err != nil {
		s.t.Fatal(err)
	}
	var out []string
	for _, r := range rows {
		out = append(out, strings.TrimSpace(r.Path+" "+r.Locale+" "+itoa(r.Hits)))
	}
	sort.Strings(out)
	return out
}

func itoa(n int64) string { return strconv.FormatInt(n, 10) }

func (s redirectSite) wantMissing(want ...string) {
	s.t.Helper()
	got := s.missing()
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		s.t.Errorf("missing pages:\n  %s\nwant:\n  %s", strings.Join(got, "\n  "), strings.Join(want, "\n  "))
	}
}

func (s redirectSite) row(path, locale string) missingpages.Row {
	s.t.Helper()
	var rows []missingpages.Row
	if err := db.Table(missingpages.Table).WhereEq("path", path).WhereEq("locale", locale).GetInto(s.ctx, &rows); err != nil || len(rows) != 1 {
		s.t.Fatalf("row %s %q: %v, %d rows", path, locale, err, len(rows))
	}
	return rows[0]
}

func TestMissingPagesAreCountedAndWrittenOnce(t *testing.T) {
	s := newMissingSite(t)
	for range 3 {
		s.client.Get("/gone?email=jane%40example.com&token=abc").AssertStatus(http.StatusNotFound)
	}
	// Nothing is written in the request: the tick writes it.
	s.wantMissing()
	s.flush()
	s.wantMissing("/gone en 3")
	s.flush() // nothing new: nothing changes
	s.wantMissing("/gone en 3")
	// No query string anywhere in the row.
	r := s.row("/gone", "en")
	for _, v := range []string{r.Path, deref(r.ReferrerHost), deref(r.ReferrerPath)} {
		if strings.Contains(v, "jane") || strings.Contains(v, "token") || strings.Contains(v, "?") {
			t.Errorf("the row holds %q", v)
		}
	}

	// The locale is the request's, as redirects work it out; the trailing
	// slash and the encoding are as redirects store From.
	s.client.Get("/es/posts/nada/").AssertStatus(http.StatusNotFound)
	s.client.Get("https://example.de/caf%C3%A9").AssertStatus(http.StatusNotFound)
	s.flush()
	s.wantMissing("/caf%C3%A9 de 1", "/es/posts/nada es 1", "/gone en 3")
}

func TestMissingPagesKeepTheReferrersHostOrOwnPath(t *testing.T) {
	s := newMissingSite(t)
	s.client.WithHeader("Referer", "https://www.Google.com:443/search?q=villa").Get("/from-google").AssertStatus(http.StatusNotFound)
	s.client.WithHeader("Referer", "https://example.com/our-rooms?utm=1#x").Get("/from-us").AssertStatus(http.StatusNotFound)
	s.client.WithHeader("Referer", "https://example.com/reset/3f9a0c2b7d1e4a5f8b6c9d0e1f2a3b4c").Get("/from-a-secret").AssertStatus(http.StatusNotFound)
	s.flush()
	if r := s.row("/from-google", "en"); deref(r.ReferrerHost) != "www.google.com" || r.ReferrerPath != nil {
		t.Errorf("from google: host %v, path %v", deref(r.ReferrerHost), r.ReferrerPath)
	}
	if r := s.row("/from-us", "en"); deref(r.ReferrerPath) != "/our-rooms" || r.ReferrerHost != nil {
		t.Errorf("from us: host %v, path %v", r.ReferrerHost, deref(r.ReferrerPath))
	}
	if r := s.row("/from-a-secret", "en"); r.ReferrerPath != nil || r.ReferrerHost != nil {
		t.Errorf("a private referrer was kept: %v %v", r.ReferrerHost, r.ReferrerPath)
	}
}

func deref(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

func TestMissingPagesLeaveOutWhatIsNotAMissingPage(t *testing.T) {
	s := newMissingSite(t)
	s.create("redirects", map[string]any{"from": "/moved", "to": "/live", "status": "301"})
	s.create("redirects", map[string]any{"from": "/gone-for-good", "status": "410"})
	for _, path := range []string{
		"/admin/nothing", "/api/nothing", "/storage/nothing.jpg", "/pannier/preview/x", "/build/assets/app.js",
		"/wp-login.php", "/wp-admin/", "/.env", "/.git/config", "/cgi-bin/x",
		"/unsubscribe/jane@example.com", "/reset/3f9a0c2b7d1e4a5f8b6c9d0e1f2a3b4c",
	} {
		res := s.client.Get(path)
		if res.Status == http.StatusOK {
			t.Errorf("%s answered 200", path)
		}
	}
	s.client.Get("/moved").AssertStatus(http.StatusMovedPermanently)
	s.client.Get("/gone-for-good").AssertStatus(http.StatusGone)
	s.client.Get("/live").AssertOK()
	s.client.Post("/not-here", nil).AssertStatus(http.StatusNotFound)
	s.flush()
	s.wantMissing()

	// A file a move most needs is kept, as is /index.php.
	s.client.Get("/wp-content/uploads/2024/05/pool.jpg").AssertStatus(http.StatusNotFound)
	s.client.Get("/index.php").AssertStatus(http.StatusNotFound)
	s.client.Head("/old-page").AssertStatus(http.StatusNotFound)
	s.flush()
	s.wantMissing("/index.php en 1", "/old-page en 1", "/wp-content/uploads/2024/05/pool.jpg en 1")
}

func TestMissingPagesAreNotLoggedUnindexed(t *testing.T) {
	// Outside production a site is not indexed: nothing is logged.
	s := newRedirectSite(t)
	missingTableShared(t, s)
	s.client.Get("/gone").AssertStatus(http.StatusNotFound)
	s.flush()
	s.wantMissing()

	// The page says why it stays empty.
	b := browser(t, s.client, "eve@example.com", "admin")
	b.Get("/admin/collections/redirects/missing").AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("logging", "notIndexed").Equals("total", float64(0)).Etc()
	})

}

// A test of its own: on PostgreSQL, a second site in the same test would
// wait on the first one's table, created in its transaction.
func TestMissingPagesAreNotLoggedOff(t *testing.T) {
	// Site.NoMissingPages: no counter, no page, no button.
	off := newMissingSite(t, func(cfg *pannier.Config) { cfg.Site.NoMissingPages = true })
	off.client.Get("/gone").AssertStatus(http.StatusNotFound)
	off.wantMissing()
	ob := browser(t, off.client, "eve@example.com", "admin")
	ob.Get("/admin/collections/redirects/missing").AssertNotFound()
	ob.Get("/admin/collections/redirects").AssertInertiaMatches(func(props *webtest.JSON) {
		props.Missing("missingPages").Etc()
	})
}

func TestMissingPagesLimitNewPathsButCountKnownOnes(t *testing.T) {
	s := newMissingSite(t)
	// The test client has one address: /known is its first new path of
	// the minute.
	s.client.Get("/known").AssertStatus(http.StatusNotFound)
	s.flush()
	// It scans: ten new paths a minute in all, then they are dropped.
	for i := range 30 {
		s.client.Get("/scan-" + itoa(int64(i))).AssertStatus(http.StatusNotFound)
	}
	// A path already in the log still counts.
	for range 5 {
		s.client.Get("/known").AssertStatus(http.StatusNotFound)
	}
	s.flush()
	got := s.missing()
	if len(got) != missingpages.NewPerAddress {
		t.Errorf("%d rows after a scan, want %d: %v", len(got), missingpages.NewPerAddress, got)
	}
	if r := s.row("/known", "en"); r.Hits != 6 {
		t.Errorf("/known hits = %d, want 6", r.Hits)
	}
}

func TestMissingPagesGoWhenARedirectOrAPageTakesThePath(t *testing.T) {
	s := newMissingSite(t)
	for _, p := range []string{"/old-a", "/old-b", "/es/viejo", "/posts/harbour", "/notes/note", "/prefixed/x"} {
		s.client.Get(p).AssertStatus(http.StatusNotFound)
	}
	s.flush()
	s.wantMissing("/es/viejo es 1", "/notes/note en 1", "/old-a en 1", "/old-b en 1", "/posts/harbour en 1", "/prefixed/x en 1")

	// A rule saved by hand for every language, one for Spanish, and a
	// prefix rule, which leaves its row to the prune.
	s.create("redirects", map[string]any{"from": "/old-a", "to": "/live", "status": "301"})
	s.create("redirects", map[string]any{"from": "/es/viejo", "to": "/live", "status": "301", "locale": "es"})
	s.create("redirects", map[string]any{"from": "/prefixed", "match": "prefix", "to": "/live", "status": "301"})
	s.wantMissing("/notes/note en 1", "/old-b en 1", "/posts/harbour en 1", "/prefixed/x en 1")

	// A rule saved with the address as the page shows it (Create redirect)
	// meets the row stored percent-encoded.
	s.client.Get("/caf%C3%A9-menu").AssertStatus(http.StatusNotFound)
	s.flush()
	s.create("redirects", map[string]any{"from": "/café-menu", "to": "/live", "status": "301"})
	s.wantMissing("/notes/note en 1", "/old-b en 1", "/posts/harbour en 1", "/prefixed/x en 1")

	// A page published at a path, with and without drafts.
	post := s.create("posts", map[string]any{"title": "Harbour"})
	s.wantMissing("/notes/note en 1", "/old-b en 1", "/posts/harbour en 1", "/prefixed/x en 1")
	s.publish("posts", post)
	s.create("notes", map[string]any{"title": "Note"})
	s.wantMissing("/old-b en 1", "/prefixed/x en 1")

	// An automatic redirect (RecordMoved) for an old path.
	if err := s.cms.RecordMoved(s.ctx, "posts", post, map[string]string{"en": "/old-b"}, map[string]string{"en": "/posts/harbour"}); err != nil {
		t.Fatal(err)
	}
	s.wantMissing("/prefixed/x en 1")

	// The prune removes the row a prefix rule now matches.
	s.client.Command("pannier:missing-pages prune").AssertSuccessful()
	s.wantMissing()
}

func TestMissingPagesPageAndItsActions(t *testing.T) {
	s := newMissingSite(t)
	s.client.WithHeader("Referer", "https://www.google.com/").Get("/caf%C3%A9").AssertStatus(http.StatusNotFound)
	s.client.Get("/x/%E2%80%AEevil").AssertStatus(http.StatusNotFound)
	s.client.Get("/es/viejo").AssertStatus(http.StatusNotFound)
	s.create("redirects", map[string]any{"from": "/x", "match": "prefix", "to": "/live", "status": "301"})
	s.flush()
	b := browser(t, s.client, "eve@example.com", "admin")

	// The redirects' table leads to it, with the paths of the last week.
	b.Get("/admin/collections/redirects").AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("missingPages.href", "/admin/collections/redirects/missing").Equals("missingPages.count", float64(3)).Etc()
	})
	// A search that is not whole characters is still a page: invalid bytes,
	// and one cut at the length limit in the middle of a character.
	for _, q := range []string{"caf%C3", strings.Repeat("%C3%A9", 101) + "a", "a" + strings.Repeat("%C3%A9", 101)} {
		b.Get("/admin/collections/redirects/missing?q=" + q).AssertOK()
	}
	var ids []string
	b.Get("/admin/collections/redirects/missing?sort=recent").AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("logging", "on").Equals("total", float64(3)).Equals("can.create", true).Equals("can.delete", true).
			Equals("filters.sort", "recent").Equals("locales.1.code", "es").
			Where("rows", func(rows []any) bool {
				for _, r := range rows {
					row := r.(map[string]any)
					ids = append(ids, row["id"].(string))
					switch row["path"] {
					case "/caf%C3%A9":
						if row["shown"] != "/café" || row["referrerHost"] != "www.google.com" || row["rule"] != nil {
							t.Errorf("café row = %v", row)
						}
					case "/x/%E2%80%AEevil":
						// A right-to-left override is shown encoded, and a prefix
						// rule now matches the path.
						if rule, _ := row["rule"].(map[string]any); row["shown"] != "/x/%E2%80%AEevil" || rule["status"] != float64(301) {
							t.Errorf("hostile row = %v", row)
						}
					case "/es/viejo":
						if row["locale"] != "es" {
							t.Errorf("Spanish row = %v", row)
						}
					}
				}
				return len(rows) == 3
			}).Etc()
	})
	b.Get("/admin/collections/redirects/missing?q=caf%C3%A9").AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("total", float64(1)).Equals("rows.0.path", "/caf%C3%A9").Etc()
	})

	// Create redirect: the redirects' editor with from and the language.
	b.Get("/admin/collections/redirects/new?prefill[from]=" + url.QueryEscape("/caf%C3%A9") + "&prefill[locale]=es").
		AssertInertiaMatches(func(props *webtest.JSON) {
			props.Equals("document.prefill.from", "/caf%C3%A9").Equals("document.prefill.locale", "es").Etc()
		})
	// A control character is not carried into the editor.
	b.Get("/admin/collections/redirects/new?prefill[from]=" + url.QueryEscape("/a\x00b")).AssertInertiaMatches(func(props *webtest.JSON) {
		props.Missing("document.prefill").Etc()
	})

	// Ignore hides a row, the filter shows it, and it can come back.
	b.From("/admin/collections/redirects/missing").PostJSON("/admin/collections/redirects/missing/ignore", map[string]any{"ids": ids[:1]}).AssertRedirect("/admin/collections/redirects/missing")
	b.Get("/admin/collections/redirects/missing").AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("total", float64(2)).Etc()
	})
	b.Get("/admin/collections/redirects/missing?show=ignored").AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("total", float64(1)).Equals("rows.0.ignored", true).Etc()
	})
	b.From("/admin/collections/redirects/missing").PostJSON("/admin/collections/redirects/missing/ignore", map[string]any{"ids": ids[:1], "ignored": false}).AssertRedirect("/admin/collections/redirects/missing")

	// Remove deletes rows and records how many, never which paths.
	b.From("/admin/collections/redirects/missing").DeleteJSON("/admin/collections/redirects/missing", map[string]any{"ids": ids[1:]}).AssertRedirect("/admin/collections/redirects/missing")
	if len(s.missing()) != 1 {
		t.Errorf("rows after remove = %v", s.missing())
	}
	removed := events(t, s.client, audit.MissingPagesRemoved)
	if len(removed) != 1 || removed[0].Data["count"] != float64(2) || removed[0].Subject != "redirects" {
		t.Errorf("missing_pages.removed = %+v", removed)
	}
}

func TestMissingPagesHaveTheRedirectsPermissions(t *testing.T) {
	s := newMissingSite(t)
	s.client.Get("/gone").AssertStatus(http.StatusNotFound)
	s.flush()
	id := s.row("/gone", "en").ID
	s.client.Command("pannier:role reader --label Reader --allow redirects=read").AssertSuccessful()
	s.client.Command("pannier:role nobody --label Nobody --allow posts=read").AssertSuccessful()
	reader := browser(t, s.client, "rita@example.com", "reader")
	nobody := browser(t, s.client, "noah@example.com", "nobody")

	nobody.Get("/admin/collections/redirects/missing").AssertForbidden()
	nobody.Get("/admin/collections/redirects").AssertInertiaMatches(func(props *webtest.JSON) {
		props.Missing("missingPages").Etc()
	})
	reader.Get("/admin/collections/redirects/missing").AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("can.create", false).Equals("can.delete", false).Equals("total", float64(1)).Etc()
	})
	// Ignore and Remove need delete on the redirects: refused, as the
	// admin refuses, back on the page with the reason.
	refused := func(props *webtest.JSON) {
		props.Equals("flash.error", "The Reader role may not delete redirects.").Etc()
	}
	reader.From("/admin/collections/redirects/missing").PostJSON("/admin/collections/redirects/missing/ignore", map[string]any{"ids": []string{id}}).AssertInertiaMatches(refused)
	reader.From("/admin/collections/redirects/missing").DeleteJSON("/admin/collections/redirects/missing", map[string]any{"ids": []string{id}}).AssertInertiaMatches(refused)
	if s.row("/gone", "en").IgnoredAt != nil {
		t.Error("a reader ignored a row")
	}
	s.wantMissing("/gone en 1")
	// Another collection has no such page.
	reader.Get("/admin/collections/posts/missing").AssertStatus(http.StatusNotFound)
}

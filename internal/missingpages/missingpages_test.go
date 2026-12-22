package missingpages

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"go.laravel.com/db"

	"github.com/panniercms/pannier/internal/testdb"
)

var t0 = time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)

func TestPathIsKeptAsRedirectsStoreFrom(t *testing.T) {
	for decoded, want := range map[string]string{
		"/our-story":                           "/our-story",
		"/our-story/":                          "/our-story",
		"/":                                    "/",
		"/café":                                "/caf%C3%A9",
		"/a b":                                 "/a%20b",
		"/\xff":                                "/%FF",
		"/wp-content/uploads/2024/05/pool.jpg": "/wp-content/uploads/2024/05/pool.jpg",
		"/index.php":                           "/index.php",
		"/rooms/orchard":                       "/rooms/orchard",
		"/x\u202Eevil":                         "/x%E2%80%AEevil",
	} {
		got, ok := Path(decoded)
		if !ok || got != want {
			t.Errorf("Path(%q) = %q, %v; want %q", decoded, got, ok, want)
		}
	}
}

func TestPathLeavesOutProbesPrivatePathsAndLongOnes(t *testing.T) {
	for _, decoded := range []string{
		"", "relative",
		// Probes no Pannier site serves.
		"/wp-login.php", "/xmlrpc.php", "/blog/wp-config.PHP", "/admin.php/x",
		"/wp-admin", "/wp-admin/install.php", "/WP-Includes/js/x.js", "/.env", "/.env.production",
		"/.git", "/.git/config", "/cgi-bin/test.cgi",
		// Personal: an email address, a handle, a token, a hash.
		"/unsubscribe/jane@example.com", "/@jane",
		"/reset/3f9a0c2b7d1e4a5f8b6c9d0e1f2a3b4c",
		"/confirm/dGhpc2lzYXRva2VuMTIzNDU2Nzg5",
		"/files/" + strings.Repeat("a1", 12),
		"/book/stay/01a29acb-2939-7518-bf41-5a47e4fc009a", "/orders/01A29ACB-2939-7518-BF41-5A47E4FC009A/invoice.pdf",
		// Longer than MaxPath once encoded.
		"/" + strings.Repeat("é", MaxPath/6+1),
	} {
		if got, ok := Path(decoded); ok {
			t.Errorf("Path(%q) = %q, kept; want it left out", decoded, got)
		}
	}
	// A slug, a date and a long word are not tokens.
	for _, decoded := range []string{"/2024/05/a-very-long-article-title-about-the-pool-2024", "/news/20240512", "/supercalifragilisticexpialidocious"} {
		if _, ok := Path(decoded); !ok {
			t.Errorf("Path(%q) left out; want it kept", decoded)
		}
	}
}

func TestShownIsSafeText(t *testing.T) {
	for stored, want := range map[string]string{
		"/caf%C3%A9":      "/café",
		"/a%20b":          "/a%20b",          // a space would hide where the path ends
		"/%FF":            "/%FF",            // not UTF-8
		"/x%E2%80%AEevil": "/x%E2%80%AEevil", // right-to-left override
		"/x%E2%81%A6y":    "/x%E2%81%A6y",    // isolate
		"/x%00y":          "/x%00y",          // NUL
		"/x%0Ay":          "/x%0Ay",          // line break
		"/x%E2%80%8By":    "/x%E2%80%8By",    // zero-width space (format)
		"/%3Cscript%3E":   "/<script>",       // text; React escapes it
		"/%":              "/%",              // not an escape: kept
		"/a%3Fb":          "/a%3Fb",          // a From would read "?" as a query
		"/a%23b":          "/a%23b",          // or "#" as a fragment
		"/100%25":         "/100%25",         // or "%" as an escape
	} {
		if got := Shown(stored); got != want {
			t.Errorf("Shown(%q) = %q, want %q", stored, got, want)
		}
	}
}

func TestCounterLimitsNewPathsButCountsKnownOnes(t *testing.T) {
	c := NewCounter()
	c.known[Key{Path: "/known"}] = struct{}{}
	added := 0
	for i := range 100 {
		if c.Add(Key{Path: fmt.Sprintf("/new-%d", i)}, Hit{At: t0, Client: fmt.Sprintf("10.0.0.%d", i%20)}) {
			added++
		}
	}
	if added != NewPerMinute {
		t.Errorf("added %d new paths in a minute, want %d", added, NewPerMinute)
	}
	// Past the site's limit, a known path and a pending one still count.
	if !c.Add(Key{Path: "/known"}, Hit{At: t0, Client: "10.9.9.9"}) || !c.Add(Key{Path: "/new-0"}, Hit{At: t0, Client: "10.9.9.9"}) {
		t.Error("a known or pending path was dropped past the limit")
	}
	if c.pending[Key{Path: "/new-0"}].hits != 2 {
		t.Errorf("/new-0 hits = %d, want 2", c.pending[Key{Path: "/new-0"}].hits)
	}

	// One address adds at most NewPerAddress a minute; a minute later, more.
	c = NewCounter()
	n := 0
	for i := range 30 {
		if c.Add(Key{Path: fmt.Sprintf("/scan-%d", i)}, Hit{At: t0.Add(time.Duration(i) * time.Second), Client: "10.0.0.1"}) {
			n++
		}
	}
	if n != NewPerAddress {
		t.Errorf("one address added %d new paths, want %d", n, NewPerAddress)
	}
	if !c.Add(Key{Path: "/scan-later"}, Hit{At: t0.Add(61 * time.Second), Client: "10.0.0.1"}) {
		t.Error("the address's limit did not start again after a minute")
	}
}

func TestCounterMemoryIsBounded(t *testing.T) {
	c := NewCounter()
	// Every path is known, so the limits on new ones do not apply: the
	// bound on pending paths does.
	for i := range maxPending + 100 {
		c.known[Key{Path: fmt.Sprintf("/p%d", i)}] = struct{}{}
	}
	for i := range maxPending + 100 {
		c.Add(Key{Path: fmt.Sprintf("/p%d", i)}, Hit{At: t0})
	}
	if c.Pending() != maxPending {
		t.Errorf("pending = %d, want the bound %d", c.Pending(), maxPending)
	}
	// A flood of addresses: the minute remembers at most maxClients.
	c = NewCounter()
	for i := range maxClients + 500 {
		c.Add(Key{Path: "/x"}, Hit{At: t0, Client: fmt.Sprintf("client-%d", i)})
	}
	if len(c.clients) > maxClients {
		t.Errorf("remembered %d clients, want at most %d", len(c.clients), maxClients)
	}
}

func open(t *testing.T) context.Context {
	t.Helper()
	return testdb.Open(t, Migration)
}

func rowOf(t *testing.T, ctx context.Context, path, locale string) Row {
	t.Helper()
	var rows []Row
	if err := db.Table(Table).WhereEq("path", path).WhereEq("locale", locale).GetInto(ctx, &rows); err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 {
		t.Fatalf("%d rows for %s (%q), want 1", len(rows), path, locale)
	}
	return rows[0]
}

func TestFlushWritesCountsOnceAndTwoServersAddUp(t *testing.T) {
	ctx := open(t)
	a, b := NewCounter(), NewCounter()
	for range 3 {
		a.Add(Key{Path: "/old", Locale: "en"}, Hit{At: t0, Client: "1", ReferrerHost: "www.google.com"})
	}
	b.Add(Key{Path: "/old", Locale: "en"}, Hit{At: t0.Add(time.Minute), Client: "2", ReferrerPath: "/our-rooms"})
	if _, err := a.Flush(ctx, nil); err != nil {
		t.Fatal(err)
	}
	// b did not know the path when the hit came: its flush meets a's row.
	if _, err := b.Flush(ctx, nil); err != nil {
		t.Fatal(err)
	}
	r := rowOf(t, ctx, "/old", "en")
	if r.Hits != 4 || !r.FirstSeenAt.Equal(t0) || !r.LastSeenAt.Equal(t0.Add(time.Minute)) {
		t.Errorf("row = %+v; want 4 hits, first %v, last %v", r, t0, t0.Add(time.Minute))
	}
	if r.ReferrerHost == nil || *r.ReferrerHost != "www.google.com" || r.ReferrerPath == nil || *r.ReferrerPath != "/our-rooms" {
		t.Errorf("referrers = %v, %v", r.ReferrerHost, r.ReferrerPath)
	}
	// Both know it now: the next hits are updates, an earlier time does
	// not move last_seen_at back.
	a.Add(Key{Path: "/old", Locale: "en"}, Hit{At: t0.Add(-time.Hour)})
	b.Add(Key{Path: "/old", Locale: "en"}, Hit{At: t0.Add(2 * time.Minute)})
	if f, err := a.Flush(ctx, nil); err != nil || f.Updated != 1 {
		t.Fatalf("flush = %+v, %v; want one update", f, err)
	}
	if _, err := b.Flush(ctx, nil); err != nil {
		t.Fatal(err)
	}
	r = rowOf(t, ctx, "/old", "en")
	if r.Hits != 6 || !r.LastSeenAt.Equal(t0.Add(2*time.Minute)) {
		t.Errorf("row = %+v; want 6 hits, last seen %v", r, t0.Add(2*time.Minute))
	}
	// Nothing pending: nothing written.
	if f, err := a.Flush(ctx, nil); err != nil || f != (Flushed{}) {
		t.Errorf("an empty flush did %+v, %v", f, err)
	}
}

func TestFlushAsksTheSharedLimitsForNewPathsOnly(t *testing.T) {
	ctx := open(t)
	c := NewCounter()
	c.Add(Key{Path: "/a"}, Hit{At: t0, Client: "1"})
	c.Add(Key{Path: "/b"}, Hit{At: t0, Client: "2"})
	var asked []string
	f, err := c.Flush(ctx, func(_ context.Context, client string) bool {
		asked = append(asked, client)
		return client == "1"
	})
	if err != nil || f.Added != 1 || f.Dropped != 1 {
		t.Fatalf("flush = %+v, %v", f, err)
	}
	c.Add(Key{Path: "/a"}, Hit{At: t0})
	asked = nil
	if _, err := c.Flush(ctx, func(context.Context, string) bool { asked = append(asked, "x"); return false }); err != nil {
		t.Fatal(err)
	}
	if len(asked) != 0 || rowOf(t, ctx, "/a", "").Hits != 2 {
		t.Errorf("a known path asked the limits (%v) or was not counted", asked)
	}
}

func TestFlushStopsAtMaxRows(t *testing.T) {
	ctx := open(t)
	rows := make([]db.Values, 0, MaxRows)
	for i := range MaxRows - 1 {
		rows = append(rows, db.Values{"id": fmt.Sprintf("id-%05d", i), "path": fmt.Sprintf("/p%d", i), "locale": "", "hits": 1, "first_seen_at": t0, "last_seen_at": t0})
	}
	for chunk := range chunks(rows, 200) {
		if err := db.Table(Table).Insert(ctx, chunk...); err != nil {
			t.Fatal(err)
		}
	}
	c := NewCounter()
	c.Add(Key{Path: "/p0"}, Hit{At: t0})
	for _, p := range []string{"/new-1", "/new-2", "/new-3"} {
		c.Add(Key{Path: p}, Hit{At: t0, Client: p})
	}
	c.Add(Key{Path: "/new-2"}, Hit{At: t0, Client: "x"}) // the most asked for gets the last place
	// The counter has not read the table yet: /p0 looks new to it.
	f, err := c.Flush(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	n, _ := Count(ctx)
	if n != MaxRows || f.Updated != 1 || f.Added != 1 || f.Dropped != 2 {
		t.Errorf("rows = %d, flush = %+v; want %d rows, /p0 updated, one added, two dropped", n, f, MaxRows)
	}
	if rowOf(t, ctx, "/p0", "").Hits != 2 {
		t.Error("/p0, in the table but not yet known to the counter, was not counted")
	}
	rowOf(t, ctx, "/new-2", "")
}

func chunks(rows []db.Values, n int) func(func([]db.Values) bool) {
	return func(yield func([]db.Values) bool) {
		for i := 0; i < len(rows); i += n {
			if !yield(rows[i:min(i+n, len(rows))]) {
				return
			}
		}
	}
}

func insert(t *testing.T, ctx context.Context, path, locale string, hits int, last time.Time) string {
	t.Helper()
	id := fmt.Sprintf("id-%s-%s", locale, path)
	if err := db.Table(Table).Insert(ctx, db.Values{"id": id, "path": path, "locale": locale, "hits": hits, "first_seen_at": last, "last_seen_at": last}); err != nil {
		t.Fatal(err)
	}
	return id
}

func TestPruneDeletesOldSeenOnceAndRedirectedRows(t *testing.T) {
	ctx := open(t)
	insert(t, ctx, "/old", "", 50, t0.Add(-Retention-time.Hour))
	insert(t, ctx, "/recent", "", 1, t0.Add(-time.Hour))
	insert(t, ctx, "/once-last-month", "", 1, t0.Add(-30*24*time.Hour))
	insert(t, ctx, "/twice-last-month", "", 2, t0.Add(-30*24*time.Hour))
	insert(t, ctx, "/caf%C3%A9", "es", 9, t0)
	redirected := func(decoded, locale string) bool { return decoded == "/café" && locale == "es" }
	p, err := Prune(ctx, t0, redirected)
	if err != nil {
		t.Fatal(err)
	}
	// The log is small: rows seen once stay.
	if p.Old != 1 || p.SeenOnce != 0 || p.Redirected != 1 {
		t.Errorf("pruned %+v; want one old and one redirected", p)
	}
	// Over PruneAbove rows, those seen once and not in the last week go.
	var rows []db.Values
	for i := range PruneAbove {
		rows = append(rows, db.Values{"id": fmt.Sprintf("f-%05d", i), "path": fmt.Sprintf("/f%d", i), "locale": "", "hits": 3, "first_seen_at": t0, "last_seen_at": t0})
	}
	for chunk := range chunks(rows, 200) {
		if err := db.Table(Table).Insert(ctx, chunk...); err != nil {
			t.Fatal(err)
		}
	}
	if p, err = Prune(ctx, t0, nil); err != nil || p.SeenOnce != 1 {
		t.Fatalf("pruned %+v, %v; want the row seen once last month", p, err)
	}
	for _, kept := range []string{"/recent", "/twice-last-month"} {
		rowOf(t, ctx, kept, "")
	}
}

func TestListSearchesSortsAndHidesIgnoredRows(t *testing.T) {
	ctx := open(t)
	a := insert(t, ctx, "/wp-content/uploads/pool.jpg", "", 30, t0.Add(-time.Hour))
	insert(t, ctx, "/caf%C3%A9", "", 5, t0)
	c := insert(t, ctx, "/100%25_off", "", 1, t0.Add(-2*time.Hour))
	if n, err := Ignore(ctx, []string{c}, true, t0); err != nil || n != 1 {
		t.Fatalf("ignore = %d, %v", n, err)
	}
	paths := func(q Query) []string {
		rows, _, err := List(ctx, q)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, r := range rows {
			out = append(out, r.Path)
		}
		return out
	}
	if got := paths(Query{}); strings.Join(got, " ") != "/wp-content/uploads/pool.jpg /caf%C3%A9" {
		t.Errorf("by hits = %v", got)
	}
	if got := paths(Query{Sort: ByRecent}); strings.Join(got, " ") != "/caf%C3%A9 /wp-content/uploads/pool.jpg" {
		t.Errorf("by recent = %v", got)
	}
	if got := paths(Query{Search: "café"}); strings.Join(got, " ") != "/caf%C3%A9" {
		t.Errorf("search café = %v", got)
	}
	if got := paths(Query{Search: "UPLOADS"}); len(got) != 1 {
		t.Errorf("search UPLOADS = %v", got)
	}
	// LIKE's own characters are searched for as written.
	if got := paths(Query{Search: "_", Ignored: true}); strings.Join(got, " ") != "/100%25_off" {
		t.Errorf("search _ in ignored = %v", got)
	}
	if got := paths(Query{Search: "%", Ignored: true}); strings.Join(got, " ") != "/100%25_off" {
		t.Errorf("search %% in ignored = %v", got)
	}
	if got := paths(Query{Search: "%"}); len(got) != 0 {
		t.Errorf("search %% = %v; want none: café's escapes are not what the admin shows", got)
	}
	if got := paths(Query{Search: "%c3%a9"}); strings.Join(got, " ") != "/caf%C3%A9" {
		t.Errorf("search %%c3%%a9 = %v", got)
	}
	if n, err := Recent(ctx, t0.Add(-90*time.Minute)); err != nil || n != 2 {
		t.Errorf("recent = %d, %v; want 2 (the ignored row is not counted)", n, err)
	}
	if n, err := Remove(ctx, []string{a}); err != nil || n != 1 {
		t.Errorf("remove = %d, %v", n, err)
	}
	if err := DeleteAt(ctx, "/caf%C3%A9", "el", false); err != nil {
		t.Fatal(err)
	}
	rowOf(t, ctx, "/caf%C3%A9", "")
	if err := DeleteAt(ctx, "/caf%C3%A9", "", true); err != nil {
		t.Fatal(err)
	}
	if n, _ := Count(ctx); n != 1 {
		t.Errorf("rows = %d, want the ignored one", n)
	}
}

// Requests add hits while the tick flushes: none is lost or counted twice.
func TestCounterAddsWhileItFlushes(t *testing.T) {
	ctx := open(t)
	c := NewCounter()
	if err := c.Load(ctx); err != nil {
		t.Fatal(err)
	}
	const workers, each = 8, 200
	var wg sync.WaitGroup
	for w := range workers {
		wg.Go(func() {
			for i := range each {
				c.Add(Key{Path: fmt.Sprintf("/p%d", i%5)}, Hit{At: t0, Client: fmt.Sprintf("c%d", w)})
			}
		})
	}
	for range 5 {
		if _, err := c.Flush(ctx, nil); err != nil {
			t.Fatal(err)
		}
	}
	wg.Wait()
	if _, err := c.Flush(ctx, nil); err != nil {
		t.Fatal(err)
	}
	var total int64
	for i := range 5 {
		total += rowOf(t, ctx, fmt.Sprintf("/p%d", i), "").Hits
	}
	if total != workers*each {
		t.Errorf("counted %d hits, want %d", total, workers*each)
	}
}

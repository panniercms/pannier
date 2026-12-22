package pannier

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/url"
	"strings"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/console"
	"go.laravel.com/db"
	"go.laravel.com/rate"
	"go.laravel.com/schedule"
	lschema "go.laravel.com/schema"
	"go.laravel.com/web"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/audit"
	"github.com/panniercms/pannier/internal/adminui"
	"github.com/panniercms/pannier/internal/brand"
	"github.com/panniercms/pannier/internal/cli"
	"github.com/panniercms/pannier/internal/clock"
	"github.com/panniercms/pannier/internal/doctor"
	"github.com/panniercms/pannier/internal/missingpages"
	internalredirects "github.com/panniercms/pannier/internal/redirects"
	"github.com/panniercms/pannier/store"
	"github.com/panniercms/pannier/version"
)

// The log of missing pages (ADR 0033, note of 2026-12-20, section 2): the
// paths of the rendered site that answered 404 when no redirect matched,
// counted in memory by the redirects middleware and written once a minute
// by a tick, shown beside the redirects with Create redirect. Kept while
// the site is indexed and has redirects.Collection(), unless
// Site.NoMissingPages. internal/missingpages holds the table, the counter
// and what is logged.

// MissingPagesPruneTask names the scheduled task that prunes the log of
// missing pages, and the command that does the same by hand: rows not
// asked for in 90 days, rows asked for once and not in the last week while
// the log holds more than 4,000, and rows a redirect now matches.
const MissingPagesPruneTask = brand.Slug + ":missing-pages prune"

// missingPagesTick names the tick that writes the counts once a minute,
// and once more when the server stops.
const missingPagesTick = brand.Slug + ":missing-pages"

// missingRateKey is the rate-limit key of the new paths the whole site
// logs; a client address's key adds a hash of the address.
const missingRateKey = brand.Slug + "-missing-pages"

// missingPagesKept reports whether the site keeps the log: it has the
// redirects collection, and Site.NoMissingPages is not set.
func (g *Pannier) missingPagesKept() bool {
	return g.redirectsName != "" && !g.cfg.Site.NoMissingPages
}

// registerMissingPages installs the log: the counter, the admin's page, the
// tick that writes the counts and the daily prune.
func (g *Pannier) registerMissingPages(app *laravel.Registrar) {
	app.Commands(&missingPagesCommand{g: g})
	if !g.missingPagesKept() {
		return
	}
	g.missing = missingpages.NewCounter()
	g.admin.Missing = adminMissing{g}
	app.Ticks(laravel.Tick{
		Name: missingPagesTick, Every: time.Minute, Jitter: 5 * time.Second, Immediately: true,
		// The counts held in memory are written when the server stops,
		// after the requests in flight.
		RunOnShutdown: true,
		When:          func(h laravel.Host) bool { return h.IsServer() },
		Run:           g.flushMissingPages,
	})
	app.Schedule(func(_ context.Context, s *schedule.Schedule) {
		s.Call(MissingPagesPruneTask, g.PruneMissingPages).DailyAt("03:55").OnOneRunner().WithoutOverlappingFor(time.Hour)
	})
}

// --- Counting -------------------------------------------------------------------------

// noteMissing counts a request the application answered 404 and no
// redirect matched. It writes nothing: the tick does, once a minute.
func (g *Pannier) noteMissing(r *web.Request) {
	if g.missing == nil || !g.indexed || g.notLogged(r.URL.Path) {
		return
	}
	path, ok := missingpages.Path(r.URL.Path)
	if !ok {
		return
	}
	locale := ""
	if g.redirectsByLocale() {
		locale = g.requestLocale(r.Host, path)
	}
	hit := missingpages.Hit{At: clock.Now(r), Client: r.IPNetwork()}
	hit.ReferrerHost, hit.ReferrerPath = g.missingReferrer(r)
	g.missing.Add(missingpages.Key{Path: path, Locale: locale}, hit)
}

// notLogged reports whether a path is one of Pannier's own or the build's,
// which the log leaves out besides the admin, the API and the media files
// (which the redirects middleware never sees): preview, form posts, the
// agents' endpoint and the Vite build directory.
func (g *Pannier) notLogged(path string) bool {
	if g.notAPage(path) {
		return true
	}
	prefixes := []string{"/build"}
	if a := g.agents(); a != nil {
		prefixes = append(prefixes, a.Path)
	}
	for _, prefix := range prefixes {
		if path == prefix || strings.HasPrefix(path, prefix+"/") {
			return true
		}
	}
	return false
}

// missingReferrer returns what the log keeps of a request's referrer:
// another site's host, or the path (without its query) of a page on one of
// this site's hosts. Never the full address.
func (g *Pannier) missingReferrer(r *web.Request) (host, path string) {
	ref := r.Referer()
	if ref == "" || len(ref) > 4096 {
		return "", ""
	}
	u, err := url.Parse(ref)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" {
		return "", ""
	}
	name := u.Hostname()
	if !g.ownHost(name, r.Host) {
		return missingpages.Host(name), ""
	}
	p := u.Path
	if p == "" {
		p = "/"
	}
	if kept, ok := missingpages.Path(p); ok {
		return "", kept
	}
	return "", ""
}

// ownHost reports whether a host name is the site's: the request's own
// host, or the host of one of its locales.
func (g *Pannier) ownHost(name, requestHost string) bool {
	if strings.EqualFold(name, hostName(requestHost)) {
		return true
	}
	for _, b := range g.localeBases() {
		if strings.EqualFold(name, hostName(b.host)) {
			return true
		}
	}
	return false
}

// hostName is a host without its port.
func hostName(host string) string {
	if h, _, err := net.SplitHostPort(host); err == nil {
		return strings.Trim(h, "[]")
	}
	return strings.Trim(host, "[]")
}

// flushMissingPages writes the counts held in memory (the tick).
func (g *Pannier) flushMissingPages(ctx context.Context) error {
	if g.missing == nil || !g.missingTable(ctx) {
		return nil // no table yet: migrated.go says what to run
	}
	done, err := g.missing.Flush(ctx, admitMissing)
	if err != nil {
		return fmt.Errorf("pannier: write the missing pages: %w", err)
	}
	if done.Dropped > 0 {
		slog.InfoContext(ctx, "pannier: new missing pages were not logged, past the limits or with the log full", "dropped", done.Dropped)
	}
	return nil
}

// admitMissing applies the limits every server shares, in the rate-limit
// store the forms use: at most MissingPagesPerMinute new paths a minute for
// the site, and MissingPagesPerAddress for one client address, whose key
// holds a hash of the address, never the address. It runs in the tick, not
// the request, since that store may be the database. A store that fails
// lets the path in: each server's own limits still hold.
func admitMissing(ctx context.Context, client string) (ok bool) {
	defer func() {
		if recover() != nil {
			ok = true // a context without a cache store, as in some tests
		}
	}()
	refused := func(err error) bool {
		var tooMany *rate.TooManyAttemptsError
		return errors.As(err, &tooMany)
	}
	if client != "" {
		sum := sha256.Sum256([]byte(client))
		if _, err := rate.Attempt(ctx, missingRateKey+":"+hex.EncodeToString(sum[:12]), rate.PerMinute(missingpages.NewPerAddress)); refused(err) {
			return false
		}
	}
	_, err := rate.Attempt(ctx, missingRateKey, rate.PerMinute(missingpages.NewPerMinute))
	return !refused(err)
}

// --- Rows that are no longer missing ------------------------------------------------

// missingPagesHooks delete a row once its path is not missing any more, in
// the transaction of the write that says so: a redirect saved for it, by
// hand, through Create redirect or by RecordMoved, and a page published at
// it.
func (g *Pannier) missingPagesHooks() []store.Option {
	if !g.missingPagesKept() {
		return nil
	}
	return []store.Option{
		store.WithHooks(g.redirectsName, store.Hooks{
			Name: "pannier: missing pages redirected", Ops: []version.Op{version.Created, version.Updated},
			BeforeCommit: g.missingRedirected,
		}),
		store.WithHooks("", store.Hooks{
			Name: "pannier: missing pages published", Ops: []version.Op{version.Created, version.Updated, version.Published},
			BeforeCommit: g.missingPublished,
		}),
	}
}

// missingTable reports whether the log's table exists: a site that has
// not run pannier:migrate since upgrading has none, and its saves and
// publishes must not fail for it. Once found, it is not looked for again.
func (g *Pannier) missingTable(ctx context.Context) bool {
	if g.missingReady.Load() {
		return true
	}
	ok, err := lschema.HasTable(ctx, missingpages.Table)
	if err == nil && ok {
		g.missingReady.Store(true)
	}
	return ok
}

// missingRedirected deletes the row of an exact rule's From, in its
// language or, for a rule for every language, in each. Prefix and regex
// rules show their rows as redirected until the prune removes them.
func (g *Pannier) missingRedirected(ctx context.Context, e store.Event) error {
	rule, ok := g.ruleFrom(e.ID, e.Record)
	if !ok || rule.Match != internalredirects.Exact || strings.Contains(rule.From, "?") || !g.missingTable(ctx) {
		return nil
	}
	return missingpages.DeleteAt(ctx, rule.From, rule.Locale, rule.Locale == "")
}

// missingPublished deletes the rows of a page's paths when it is published
// (a save, in a collection without drafts), each in its locale.
func (g *Pannier) missingPublished(ctx context.Context, e store.Event) error {
	c := e.Collection
	if g.routes[c.Name] == nil || e.ID == "" || c.Drafts != (e.Op == version.Published) || !g.missingTable(ctx) {
		return nil
	}
	paths, err := g.publicPaths(ctx, c, e.ID, e.Version)
	if err != nil {
		return err
	}
	for code, path := range paths {
		bare, _, _ := strings.Cut(path, "?")
		if err := missingpages.DeleteAt(ctx, bare, g.redirectLocale(code), false); err != nil {
			return err
		}
	}
	return nil
}

// --- The prune ---------------------------------------------------------------------------

// PruneMissingPages prunes the log of missing pages: rows not asked for in
// 90 days, rows asked for once and not in the last week while the log
// holds more than 4,000, and rows a redirect now matches. The scheduler
// runs it daily.
func (g *Pannier) PruneMissingPages(ctx context.Context) error {
	pruned, err := g.pruneMissingPages(ctx)
	if err == nil && pruned.Total() > 0 {
		slog.InfoContext(ctx, "pannier: pruned the log of missing pages", "old", pruned.Old, "seen_once", pruned.SeenOnce, "redirected", pruned.Redirected)
	}
	return err
}

func (g *Pannier) pruneMissingPages(ctx context.Context) (missingpages.Pruned, error) {
	if !g.missingPagesKept() {
		return missingpages.Pruned{}, nil
	}
	t, err := g.redirectTable(ctx)
	if err != nil {
		return missingpages.Pruned{}, err
	}
	return missingpages.Prune(ctx, clock.Now(ctx), func(decoded, locale string) bool {
		_, ok := t.Match(decoded, "", locale)
		return ok
	})
}

// missingPagesCommand is pannier:missing-pages prune.
type missingPagesCommand struct{ g *Pannier }

func (*missingPagesCommand) Name() string { return brand.Slug + ":missing-pages" }
func (*missingPagesCommand) Description() string {
	return "Prune the log of missing pages: paths not asked for in 90 days, and paths a redirect now matches (the scheduler prunes daily)"
}
func (*missingPagesCommand) Arguments() []laravel.Argument {
	return []laravel.Argument{{Name: "action", Description: "prune", Required: true}}
}

func (mc *missingPagesCommand) Run(ctx context.Context, c *console.Console) error {
	if len(c.Args) != 1 || c.Args[0] != "prune" {
		return console.Usagef("give an action: %s:missing-pages prune", brand.Slug)
	}
	if !mc.g.missingPagesKept() {
		c.Info("The site keeps no log of missing pages (it needs redirects.Collection(), and Site.NoMissingPages turns it off).")
		return nil
	}
	pruned, err := mc.g.pruneMissingPages(ctx)
	if err != nil {
		return err
	}
	c.Successf("Removed %s from the log of missing pages.", cli.Counted(int(pruned.Total()), "path", "paths"))
	return nil
}

// --- pannier:doctor -------------------------------------------------------------------

// checkMissingPages says whether the site logs its missing pages, and warns
// when the log is full, as new paths are then dropped.
func (g *Pannier) checkMissingPages(e *doctor.Env) []doctor.Result {
	const name = "missing pages"
	switch {
	case g.redirectsName == "":
		return []doctor.Result{doctor.OK(name, "none: the log is kept beside redirects.Collection()")}
	case g.cfg.Site.NoMissingPages:
		return []doctor.Result{doctor.OK(name, "off: Site.NoMissingPages")}
	}
	if e.Reach() != nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(e.Ctx, e.Wait)
	defer cancel()
	n, err := missingpages.Count(ctx)
	if err != nil {
		return []doctor.Result{doctor.Warn(name, "could not read the log: "+err.Error(), "run pannier:migrate, which creates the "+missingpages.Table+" table")}
	}
	switch {
	case n >= missingpages.MaxRows:
		return []doctor.Result{doctor.Warn(name, fmt.Sprintf("the log is full (%d paths), so new missing pages are not logged", n),
			"redirect, ignore or remove paths on the redirects' Missing pages page; the daily prune also makes room")}
	case !g.indexed:
		return []doctor.Result{doctor.OK(name, "%d paths; none are logged while the site is not indexed (Site.Index)", n)}
	}
	return []doctor.Result{doctor.OK(name, "%d paths of at most %d", n, missingpages.MaxRows)}
}

// --- The admin --------------------------------------------------------------------------

// adminMissing is what the admin's Missing pages page needs
// (adminui.MissingPages).
type adminMissing struct{ g *Pannier }

func (a adminMissing) Logging() string {
	if a.g.indexed {
		return "on"
	}
	return "notIndexed"
}

func (a adminMissing) List(ctx context.Context, q adminui.MissingQuery) ([]adminui.MissingRow, int, error) {
	sort := missingpages.ByHits
	if q.Sort == "recent" {
		sort = missingpages.ByRecent
	}
	rows, total, err := missingpages.List(ctx, missingpages.Query{Search: q.Search, Sort: sort, Ignored: q.Ignored, Offset: q.Offset, Limit: q.Limit})
	if err != nil {
		return nil, 0, err
	}
	// The rows a redirect now matches say so, with the rule, until the
	// prune removes them.
	t, err := a.g.redirectTable(ctx)
	if err != nil {
		return nil, 0, err
	}
	out := make([]adminui.MissingRow, 0, len(rows))
	for _, r := range rows {
		row := adminui.MissingRow{
			ID: r.ID, Path: r.Path, Shown: missingpages.Shown(r.Path), Locale: r.Locale, Hits: r.Hits,
			FirstSeen: r.FirstSeenAt.UTC(), LastSeen: r.LastSeenAt.UTC(),
			ReferrerHost: deref(r.ReferrerHost), Ignored: r.IgnoredAt != nil,
		}
		if p := deref(r.ReferrerPath); p != "" {
			row.ReferrerPath = missingpages.Shown(p)
		}
		if decoded, err := url.PathUnescape(r.Path); err == nil {
			if hit, ok := t.Match(decoded, "", r.Locale); ok {
				row.Rule = &adminui.MissingRule{ID: hit.Rule.ID, Status: hit.Rule.Status}
			}
		}
		out = append(out, row)
	}
	return out, total, nil
}

func (a adminMissing) Recent(ctx context.Context) (int, error) {
	return missingpages.Recent(ctx, clock.Now(ctx).Add(-missingpages.RecentFor))
}

func (a adminMissing) Ignore(ctx context.Context, ids []string, ignore bool) (int, error) {
	n, err := missingpages.Ignore(ctx, ids, ignore, clock.Now(ctx))
	return int(n), err
}

// Remove deletes rows and records missing_pages.removed with the count, in
// one transaction.
func (a adminMissing) Remove(ctx context.Context, p access.Principal, ids []string) (int, error) {
	var n int64
	err := db.Transaction(ctx, func(ctx context.Context) error {
		var err error
		if n, err = missingpages.Remove(ctx, ids); err != nil || n == 0 {
			return err
		}
		_, err = audit.Record(ctx, audit.Event{
			Event: audit.MissingPagesRemoved, Subject: a.g.redirectsName, Data: map[string]any{"count": n},
		}.Actor(p))
		return err
	})
	return int(n), err
}

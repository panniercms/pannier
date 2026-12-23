package pannier

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"time"

	"go.laravel.com/config"
	"go.laravel.com/web"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"

	"github.com/panniercms/pannier/calendars"
	"github.com/panniercms/pannier/internal/audit"
	"github.com/panniercms/pannier/internal/brand"
	"github.com/panniercms/pannier/internal/buildinfo"
	"github.com/panniercms/pannier/internal/calendar"
	"github.com/panniercms/pannier/internal/cli"
	"github.com/panniercms/pannier/internal/clock"
	"github.com/panniercms/pannier/internal/doctor"
	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/internal/version"
)

// Calendar sync (ADR 0050, note of 2026-12-15; docs/calendar-sync.md): the
// iCal feeds of collections with a timeline, at private addresses under
// the API, and the calendars their lanes import, fetched by the scheduler
// through the outbound guard. The public names are in package calendars,
// the work in internal/calendar; this file wires them.

// hasCalendars reports whether any collection offers feeds or imports.
func (g *Pannier) hasCalendars() bool {
	for _, c := range g.Registry().Collections() {
		if t := c.TimelineOf(); t != nil && (t.Feeds != nil || t.Imports) {
			return true
		}
	}
	return false
}

// newCalendars makes the calendar sync service.
func (g *Pannier) newCalendars() *calendar.Service {
	return &calendar.Service{
		Store:   g.store,
		Fetcher: &calendar.Fetcher{UserAgent: brand.Name + "/" + buildinfo.Version()},
		Local:   time.Local,
		FeedURL: func(ctx context.Context, token string) string {
			return appURLOf(ctx) + "/api/v1" + strings.Replace(calendars.FeedPath, "{token}", token, 1) + ".ics"
		},
	}
}

// fetchCalendars fetches every imported calendar due, keeping the last
// good copy of each that fails. The scheduler runs it every five minutes;
// each calendar is fetched at most every fifteen.
func (g *Pannier) fetchCalendars(ctx context.Context) error {
	ctx = audit.WithOriginIfNone(ctx, audit.Origin{Via: audit.Schedule, Host: audit.Machine()})
	return g.calendars.FetchAll(ctx)
}

// serveCalendarFeed answers a feed's address: the iCal body, with an ETag
// and Last-Modified so a calendar that asks again gets 304. An unknown,
// rotated or revoked token is a 404 that says nothing more, as is any
// token while no collection offers feeds or the tables are not ready.
func (g *Pannier) serveCalendarFeed(r *web.Request) *web.Response {
	// feedPaths took the token out of the path before routing; the
	// path's own value is a fallback for a handler called without it.
	token, _ := r.Value(feedTokenKey{}).(string)
	if token == "" {
		token = strings.TrimSuffix(r.PathValue("token"), ".ics")
		redactPath(r)
	}
	out, err := g.calendars.Feed(r, token)
	if errors.Is(err, calendar.ErrNoFeed) {
		res := web.Text("Not found\n")
		res.Status = http.StatusNotFound
		res.Header.Set("Cache-Control", "no-store")
		return res
	}
	if err != nil {
		return web.Abort(http.StatusInternalServerError)
	}
	sum := sha256.Sum256(out.Body)
	etag := `"` + hex.EncodeToString(sum[:12]) + `"`
	modified := out.Modified.UTC().Truncate(time.Second)
	res := &web.Response{Status: http.StatusOK, Header: http.Header{}, Body: out.Body}
	res.Header.Set("Content-Type", "text/calendar; charset=utf-8")
	res.Header.Set("Content-Disposition", `inline; filename="calendar.ics"`)
	// The address is a secret: no shared cache keeps it, and calendar
	// apps that ask again within five minutes get it from their own.
	res.Header.Set("Cache-Control", "private, max-age=300")
	res.Header.Set("Referrer-Policy", "no-referrer")
	res.Header.Set("ETag", etag)
	res.Header.Set("Last-Modified", modified.Format(http.TimeFormat))
	// Only the ETag decides a 304: a record deleted since leaves
	// Last-Modified as it was, but changes the body.
	if match := r.Header.Get("If-None-Match"); match != "" && (match == etag || match == "*") {
		res.Status, res.Body = http.StatusNotModified, nil
		res.Header.Del("Content-Type")
		res.Header.Del("Content-Disposition")
	}
	return res
}

// feedTokenKey keeps, in a request's context, the feed token feedPaths
// took out of its path.
type feedTokenKey struct{}

// feedRoute is the path of a feed's address before its token.
const feedRoute = "/api/v1/calendars/"

// feedToken matches a feed's token in a path: its prefix and the 43
// characters of its 32 random bytes in base64url, and no more (a longer
// run of those characters is something else, such as a collection's
// name, and is left as it is).
var feedToken = regexp.MustCompile(regexp.QuoteMeta(calendar.TokenPrefix) + `[A-Za-z0-9_-]{43}`)

// redactTokens writes each feed token in path as calendar.Redact does.
func redactTokens(path string) string {
	var b strings.Builder
	last := 0
	for _, m := range feedToken.FindAllStringIndex(path, -1) {
		if m[1] < len(path) && tokenByte(path[m[1]]) || m[0] > 0 && tokenByte(path[m[0]-1]) {
			continue
		}
		b.WriteString(path[last:m[0]])
		b.WriteString(calendar.Redact(path[m[0]:m[1]]))
		last = m[1]
	}
	if last == 0 {
		return path
	}
	b.WriteString(path[last:])
	return b.String()
}

// tokenByte reports whether c may be in a token's random part.
func tokenByte(c byte) bool {
	return c == '-' || c == '_' || c >= '0' && c <= '9' || c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z'
}

// feedPaths is the first global middleware: it takes feed tokens out of a
// request's path before anything else runs, routing included, so neither
// the request log (the kernel writes the path once the response is sent,
// whatever answered: the handler, a 404, a 405 for another method, a 429
// when throttled, an error), nor the span events Laravel Go makes of log
// lines, nor an application's own log handler ever sees one. The kernel
// starts the request's OpenTelemetry span before any middleware, with the
// path as it arrived in url.path; feedPaths writes the redacted path over
// that attribute, before the span is exported. The token is passed to the
// feed's handler in the request's context. It runs on every request,
// whether or not a collection offers feeds today: an address given out
// while one did keeps being polled.
type feedPaths struct{}

func (feedPaths) Handle(r *web.Request, next web.Next) *web.Response {
	if !strings.Contains(r.URL.Path, calendar.TokenPrefix) {
		return next(r)
	}
	var token string
	if rest, ok := strings.CutPrefix(r.URL.Path, feedRoute); ok && !strings.Contains(rest, "/") {
		token = strings.TrimSuffix(rest, ".ics")
	}
	redactPath(r)
	if span := trace.SpanFromContext(r.Context()); span.IsRecording() {
		span.SetAttributes(attribute.String("url.path", r.URL.Path))
	}
	if token == "" {
		return next(r)
	}
	return next(r.WithContext(context.WithValue(r.Context(), feedTokenKey{}, token)))
}

// redactPath writes every feed token in r's path as calendar.Redact does
// (its prefix and last four characters, as the admin shows them); on the
// feed's own route it also drops the query, which a feed never reads.
// Any other request keeps its path and query unless they held a token.
// The URL is shared with the request the kernel logs. Proxies and load
// balancers in front keep their own logs (docs/calendar-sync.md).
func redactPath(r *web.Request) {
	if !strings.Contains(r.URL.Path, calendar.TokenPrefix) {
		return
	}
	feed := strings.HasPrefix(r.URL.Path, feedRoute)
	path := redactTokens(r.URL.Path)
	// On the feed's route the segment is a token however it is written,
	// a guessed or cut one included.
	if rest := strings.TrimPrefix(r.URL.Path, feedRoute); feed && !strings.Contains(rest, "/") && strings.HasPrefix(rest, calendar.TokenPrefix) {
		ext := ""
		if strings.HasSuffix(rest, ".ics") {
			rest, ext = strings.TrimSuffix(rest, ".ics"), ".ics"
		}
		path = feedRoute + calendar.Redact(rest) + ext
	}
	if path == r.URL.Path && !feed {
		return
	}
	r.URL.Path = path
	r.URL.RawPath = ""
	if feed {
		r.URL.RawQuery = ""
	}
	r.RequestURI = r.URL.RequestURI()
}

// calendarHooks remove a lane's feeds and imported calendars with the lane
// (ADR 0050, calendar sync), in the transaction that deletes it. They run
// on every collection, whatever the timelines declare today: a timeline
// whose calendar options were taken out, or a timeline taken out, leaves
// its feeds and calendars in their tables, and a lane deleted meanwhile
// must not let them come back when the options do (LaneDeleted).
func (g *Pannier) calendarHooks() []store.Option {
	return []store.Option{store.WithHooks("", store.Hooks{
		Name: "pannier: calendar sync of deleted lanes", Ops: []version.Op{version.Deleted},
		BeforeCommit: func(ctx context.Context, e store.Event) error {
			if g.calendars == nil {
				return nil
			}
			return g.calendars.LaneDeleted(ctx, e)
		},
	})}
}

// checkCalendars is pannier:doctor's look at calendar sync (ADR 0050): an
// imported calendar's address that only an old key, or no key, decrypts,
// and calendars that have failed for calendar.FailingFor.
func (g *Pannier) checkCalendars(e *doctor.Env) []doctor.Result {
	if !g.hasCalendars() || e.DB == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(e.Ctx, e.Wait)
	defer cancel()
	migrate := "run `" + brand.Slug + ":migrate`"
	st, err := calendar.TablesState(ctx)
	switch {
	case err != nil:
		return []doctor.Result{doctor.Fail("calendars", "calendar sync's tables could not be checked: "+err.Error(), "check the database connection")}
	case st == calendar.TablesAbsent:
		return []doctor.Result{doctor.Fail("calendars", "calendar sync's tables are not made yet, so no feed is served and no calendar is fetched", migrate)}
	case st == calendar.TablesPending:
		return []doctor.Result{doctor.Fail("calendars", "calendar sync's migrations are incomplete, so no feed is served, no calendar is fetched, and lanes and roles cannot be deleted", migrate)}
	}
	if ready, err := store.BlocksReady(ctx); err != nil || !ready {
		return []doctor.Result{doctor.Fail("calendars", "the blocked dates' table is missing, its migrations have not all run, or it could not be checked, so bookings of collections that import calendars are refused", migrate)}
	}
	var results []doctor.Result
	previous, unreadable, err := calendar.KeyStates(ctx)
	if err != nil {
		return []doctor.Result{doctor.Warn("calendars", "could not be read: "+err.Error(), "run `"+brand.Slug+":migrate`")}
	}
	if len(previous) > 0 {
		results = append(results, doctor.Warn("calendar addresses", cli.Counted(len(previous), "imported calendar's address needs", "imported calendars' addresses need")+" a key of APP_PREVIOUS_KEYS: "+strings.Join(previous, ", "),
			"run `"+brand.Slug+":reencrypt`, then remove the old key from APP_PREVIOUS_KEYS"))
	}
	if len(unreadable) > 0 {
		results = append(results, doctor.Fail("calendar addresses", cli.Counted(len(unreadable), "imported calendar's address cannot", "imported calendars' addresses cannot")+" be read with APP_KEY or APP_PREVIOUS_KEYS, so they are not fetched: "+strings.Join(unreadable, ", "),
			"remove them on Calendar sync and add them again, or add the old key to APP_PREVIOUS_KEYS and run `"+brand.Slug+":reencrypt`"))
	}
	// A seed's calendars made without an address (ADR 0055) are never
	// fetched: in production, a booking site's dates are not blocked.
	waiting, err := calendar.WithoutAddress(ctx)
	if err != nil {
		return append(results, doctor.Warn("calendars", "could not be read: "+err.Error(), "run `"+brand.Slug+":migrate`"))
	}
	if len(waiting) > 0 {
		what := cli.Counted(len(waiting), "imported calendar has", "imported calendars have") + " no address yet, so " + cli.Plural(len(waiting), "it is", "they are") + " not fetched: " + strings.Join(waiting, ", ")
		if e.Config != nil && e.Config.App.Env == config.Production {
			results = append(results, doctor.Warn("calendar addresses", what, "open Calendar sync and give each its address"))
		} else {
			results = append(results, doctor.OK("calendar addresses", "%s", what))
		}
	}
	failing, err := calendar.Failing(ctx, clock.Now(ctx))
	if err != nil {
		return append(results, doctor.Warn("calendars", "could not be read: "+err.Error(), "run `"+brand.Slug+":migrate`"))
	}
	for _, r := range failing {
		results = append(results, doctor.Warn("calendar "+r.Name, fmt.Sprintf("has failed to fetch since %s (%s); its last good copy is kept", r.FailingSince.UTC().Format("2006-01-02 15:04 UTC"), cmpOr(deref(r.Error), "unknown")),
			"open Calendar sync for the reason, and fix or replace the calendar's address"))
	}
	if len(results) == 0 {
		results = append(results, doctor.OK("calendars", "every imported calendar fetches"))
	}
	return results
}

// calendarFeeds is the API's handler of feed addresses. It is routed
// whether or not a collection offers feeds today: an address given out
// while one did is answered with a 404 like any unknown one, and its path
// redacted (feedPaths).
func (g *Pannier) calendarFeeds() func(r *web.Request) *web.Response {
	return g.serveCalendarFeed
}

// CalendarBlocks returns the ranges the imported calendars block in
// collection that overlap [from, to), in the form of the collection's
// start and end fields, by start. A site's own availability (a booking
// page's free rooms) reads them beside the records, since NoOverlap
// refuses both. They name only dates and the calendar's name.
func (g *Pannier) CalendarBlocks(ctx context.Context, collection, from, to string) ([]calendars.Block, error) {
	c := g.Registry().Collection(collection)
	if c == nil {
		return nil, store.ErrUnknownCollection
	}
	if !c.ImportsCalendars() {
		return nil, nil
	}
	return store.Blocks(ctx, collection, nil, from, to)
}

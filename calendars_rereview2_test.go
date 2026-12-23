package pannier_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/db"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"

	"github.com/panniercms/pannier"
	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/i18n"
	"github.com/panniercms/pannier/internal/calendar"
	"github.com/panniercms/pannier/internal/notifications"
	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/internal/version"
	"github.com/panniercms/pannier/schema"
)

// The fixes after the third review of calendar sync (docs/adr/0050,
// "After the third review"): each test names the review's finding.

// Finding 1: no span the application exports, no span event Laravel Go
// makes of a log line, and no log handler of the application's own, outer
// to Pannier's, receives a feed's token, for any answer its address gives:
// the feed (200), an unknown token (404), another method (405), a throttled
// request (429), and a token anywhere else in a path.
func TestCalendarFeedTokenStaysOutOfTraces(t *testing.T) {
	spans := tracetest.NewInMemoryExporter()
	provider := sdktrace.NewTracerProvider(sdktrace.WithSyncer(spans))
	t.Cleanup(func() { _ = provider.Shutdown(context.Background()) })
	var logs, outer lockedBuffer
	debug := &slog.HandlerOptions{Level: slog.LevelDebug}
	client, g := berths(t, nil, func(cfg *pannier.Config) { cfg.PublicRateLimit = 1 }, laravel.Options{
		Logger:         slog.New(slog.NewTextHandler(&logs, debug)),
		TracerProvider: provider,
		LogHandler: func(next slog.Handler, _ *config.Env) (slog.Handler, error) {
			return slog.NewMultiHandler(next, slog.NewJSONHandler(&outer, debug)), nil
		},
	}, nil)
	f := newFixture(t, client, g)
	f.role("purser", map[string][]access.Action{"sailings": {access.Read}, "cabins": {access.Read}}, nil)
	_, address := f.feed(f.cabin("Fore"), "purser")
	feedPath := path(t, address)
	token := strings.TrimSuffix(strings.TrimPrefix(feedPath, "/api/v1/calendars/"), ".ics")
	unknown := calendar.TokenPrefix + strings.Repeat("Z", 43)
	spans.Reset()

	client.NewBrowser().WithIP("198.51.100.1").Get(feedPath).AssertOK()
	client.NewBrowser().WithIP("198.51.100.1").Get(feedPath).AssertStatus(http.StatusTooManyRequests)
	client.NewBrowser().WithIP("198.51.100.2").Post(feedPath, nil).AssertStatus(http.StatusMethodNotAllowed)
	client.NewBrowser().WithIP("198.51.100.3").Get("/api/v1/calendars/" + unknown + ".ics").AssertNotFound()
	client.NewBrowser().WithIP("198.51.100.4").Get("/api/v1/calendars/x/" + token + ".ics").AssertNotFound()
	client.NewBrowser().WithIP("198.51.100.5").Get("/" + token).AssertNotFound()

	statuses := map[int64]bool{}
	var feedSpans int
	for _, s := range spans.GetSpans() {
		text := s.Name
		for _, a := range s.Attributes {
			text += " " + string(a.Key) + "=" + a.Value.String()
			if a.Key == "http.response.status_code" {
				statuses[a.Value.AsInt64()] = true
			}
			if a.Key == "url.path" && a.Value.AsString() == "/api/v1/calendars/"+calendar.Redact(token)+".ics" {
				feedSpans++
			}
		}
		for _, e := range s.Events {
			text += " event " + e.Name
			for _, a := range e.Attributes {
				text += " " + string(a.Key) + "=" + a.Value.String()
			}
		}
		if strings.Contains(text, token) || strings.Contains(text, unknown) {
			t.Errorf("a span holds a token: %s", text)
		}
	}
	for _, want := range []int64{200, 404, 405, 429} {
		if !statuses[want] {
			t.Errorf("no span answered %d: %v", want, statuses)
		}
	}
	if feedSpans < 3 {
		t.Errorf("the feed's spans do not show the redacted path (%d)", feedSpans)
	}
	for name, out := range map[string]string{"log": logs.String(), "outer log handler": outer.String()} {
		if strings.Contains(out, token) || strings.Contains(out, unknown) {
			t.Errorf("the %s holds a token:\n%s", name, out)
		}
		if !strings.Contains(out, calendar.Redact(token)) {
			t.Errorf("the %s has no request of the feed:\n%s", name, out)
		}
	}
}

// Finding 2: until Laravel Go records the migration that puts old rows
// right, its columns existing is not enough: calendar sync is not ready,
// the blocked dates are unavailable, and a booking is refused rather than
// let through past a range whose lane is still upper case.
func TestCalendarUpgradeMustBeRecorded(t *testing.T) {
	client, g := berths(t, nil, nil, laravel.Options{}, nil)
	f := newFixture(t, client, g)
	newCalServer(t, g)
	f.role("purser", map[string][]access.Action{"sailings": {access.Read}, "cabins": {access.Read}}, nil)
	fore := f.cabin("Fore")
	_, address := f.feed(fore, "purser")
	f.importOn(fore, "Seaways", "https://example.com/c.ics")
	upper := strings.ToUpper(fore)
	for _, table := range []string{calendar.FeedsTable, calendar.ImportsTable, store.BlocksTable} {
		if _, err := db.Table(table).WhereEq("lane", fore).Update(f.ctx, db.Values{"lane": upper}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.Table(calendar.ImportsTable).Update(f.ctx, db.Values{"error": calendar.ErrRedirect, "error_detail": "private-token.ics"}); err != nil {
		t.Fatal(err)
	}
	// As after StateMigration, or an UpgradeMigration rolled back.
	if _, err := db.Table("migrations").WhereEq("migration", calendar.UpgradeMigration.Name).Delete(f.ctx); err != nil {
		t.Fatal(err)
	}

	if st, err := calendar.TablesState(f.ctx); err != nil || st != calendar.TablesPending {
		t.Fatalf("the tables' state: %v %v", st, err)
	}
	var conflict *store.ConflictError
	if _, err := g.CalendarService().Overview(f.ctx, f.sys, "sailings"); !errors.As(err, &conflict) {
		t.Fatalf("the page's overview: %v", err)
	}
	client.NewBrowser().Get(path(t, address)).AssertNotFound()
	if _, err := g.CalendarBlocks(f.ctx, "sailings", "2027-01-01", "2028-01-01"); !errors.Is(err, store.ErrBlocksUnavailable) {
		t.Fatalf("availability: %v", err)
	}
	_, err := g.System("Test").Collection("sailings").Create(f.ctx, map[string]any{
		"guest": "Ada", "cabin": fore, "boards": "2027-12-19", "leaves": "2027-12-20",
	})
	if !errors.As(err, &conflict) {
		t.Fatalf("a booking on a range whose lane is upper case: %v", err)
	}
	if err := g.System("Test").Collection("cabins").Delete(f.ctx, fore); err == nil {
		t.Fatal("a lane was deleted before the upgrade")
	}
	doctorSays(t, g, f.ctx, "calendar sync's migrations are incomplete")

	// Once it has run and is recorded, all of it works on the rows it
	// put right.
	if err := calendar.UpgradeMigration.Run(f.ctx); err != nil {
		t.Fatal(err)
	}
	if err := db.Table("migrations").Insert(f.ctx, db.Values{"migration": calendar.UpgradeMigration.Name, "batch": 9}); err != nil {
		t.Fatal(err)
	}
	ov, err := g.CalendarService().Overview(f.ctx, f.sys, "sailings")
	if err != nil || len(ov.Imports) != 1 || ov.Imports[0].Lane != fore || ov.Imports[0].ErrorDetail != nil {
		t.Fatalf("after the upgrade: %+v %v", ov.Imports, err)
	}
	_, err = g.System("Test").Collection("sailings").Create(f.ctx, map[string]any{
		"guest": "Ada", "cabin": fore, "boards": "2027-12-19", "leaves": "2027-12-20",
	})
	var invalid *store.InvalidError
	if !errors.As(err, &invalid) || !strings.Contains(fmt.Sprint(invalid.Errors.Messages("boards")), "is blocked by Seaways") {
		t.Fatalf("a booking on a blocked date: %v", err)
	}
}

// Finding 4: an event whose BEGIN or END line has anything but the name
// makes the calendar damaged, and the last good copy stays.
func TestCalendarInexactBoundaryKeepsTheCopy(t *testing.T) {
	client, g := berths(t, nil, nil, laravel.Options{}, nil)
	f := newFixture(t, client, g)
	srv := newCalServer(t, g)
	id := f.importOn(f.cabin("Fore"), "Seaways", "https://example.com/c.ics")
	if len(blocksOf(t, f.ctx)) != 1 {
		t.Fatal("no first copy")
	}
	srv.body.Store("BEGIN:VCALENDAR\r\nVERSION:2.0\r\nBEGIN :VEVENT\r\nDTSTART;VALUE=DATE:20271201\r\nDTEND;VALUE=DATE:20271202\r\nEND :VEVENT\r\nEND:VCALENDAR\r\n")
	r, err := g.CalendarService().FetchNow(f.ctx, f.sys, "sailings", id)
	if err != nil || r.Error == nil || *r.Error != calendar.ErrDamaged {
		t.Fatalf("an inexact boundary: %+v %v", r, err)
	}
	if got := blocksOf(t, f.ctx); len(got) != 1 || got[0].Start != "2027-12-19" {
		t.Fatalf("the last good copy: %+v", got)
	}
}

// Finding 5: with calendar sync taken out of the collection while its
// feeds and calendars stay in their tables, the feed's address is still
// a 404 with its token kept out of the log, and deleting a lane still
// removes the lane's feed and calendars, so turning sync on again does not
// bring back an address or a calendar of a lane deleted meanwhile.
func TestCalendarSyncTakenOutKeepsItsProtection(t *testing.T) {
	var logs lockedBuffer
	logger := slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	client, g := berths(t, func(_, sailings *schema.Collection) {
		sailings.Views = []schema.View{schema.Timeline("boards", "leaves", schema.Lanes("cabin"))}
	}, nil, laravel.Options{Logger: logger}, nil)
	ctx := client.Context()
	if g.CalendarService().Offers("sailings") {
		t.Fatal("the collection still offers calendar sync")
	}
	cabins := g.System("Test").Collection("cabins")
	rec, err := cabins.Create(ctx, map[string]any{"name": "Fore"})
	if err != nil {
		t.Fatal(err)
	}
	fore := rec["id"].(string)
	// A feed and a calendar made while sync was on.
	token := calendar.TokenPrefix + strings.Repeat("Q", 39) + "Ab3x"
	feedID, importID := "01a00000-0000-7000-8000-0000000000f1", "01a00000-0000-7000-8000-0000000000f2"
	now := time.Now().UTC()
	if err := db.Table(calendar.FeedsTable).Insert(ctx, db.Values{
		"id": feedID, "collection": "sailings", "lane": fore, "reads_as": "viewer", "token_hash": digest(token), "hint": "Ab3x", "created_at": now,
	}); err != nil {
		t.Fatal(err)
	}
	if err := db.Table(calendar.ImportsTable).Insert(ctx, db.Values{
		"id": importID, "collection": "sailings", "lane": fore, "name": "Seaways", "url": "sealed", "url_masked": "https://example.com/…", "created_at": now, "updated_at": now,
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.ReplaceBlocks(ctx, importID, "Seaways", "sailings", "cabins", fore, []store.Block{{Start: "2027-12-19", End: "2027-12-21"}}); err != nil {
		t.Fatal(err)
	}

	client.NewBrowser().Get("/api/v1/calendars/" + token + ".ics").AssertNotFound()
	client.NewBrowser().Post("/api/v1/calendars/"+token+".ics", nil)
	if out := logs.String(); strings.Contains(out, token) || !strings.Contains(out, calendar.Redact(token)) {
		t.Fatalf("the log of a feed's address with sync taken out:\n%s", out)
	}

	if err := cabins.Delete(ctx, fore); err != nil {
		t.Fatal(err)
	}
	for _, table := range []string{calendar.FeedsTable, calendar.ImportsTable, store.BlocksTable} {
		if n, err := db.Table(table).Count(ctx); err != nil || n != 0 {
			t.Fatalf("%s after the lane's deletion: %d %v", table, n, err)
		}
	}
	if vs, err := version.List(ctx, access.CalendarFeeds, feedID); err != nil || len(vs) != 1 || vs[0].Op != version.Deleted {
		t.Fatalf("the feed's versions %+v %v", vs, err)
	}
}

// digest is a token's hash, as the feeds' table keeps it.
func digest(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// hideAft hides the Aft cabin from every person until open is set: an
// application's rule, which leaves no one who may manage Aft's calendar.
type hideAft struct {
	access.Authorizer
	open *atomic.Bool
}

func (h hideAft) DecideRecords(_ context.Context, p access.Principal, _ access.Action, subject string) (*schema.Rule, access.Decision) {
	if subject == "cabins" && p.Kind == access.User && !h.open.Load() {
		return schema.Ne("name", "Aft"), access.Allow(i18n.M("Aft is hidden."))
	}
	return nil, access.Unrestricted
}

// Finding 8: a calendar failing for a day while no one may manage it is
// not marked as told; once someone may, the next failure tells them.
func TestCalendarFailingWithNoOneToTell(t *testing.T) {
	var open atomic.Bool
	client, g := berths(t, nil, func(cfg *pannier.Config) {
		cfg.Authorization = func(roles access.Authorizer) access.Authorizer { return hideAft{roles, &open} }
	}, laravel.Options{}, nil)
	f := newFixture(t, client, g)
	srv := newCalServer(t, g)
	id := f.importOn(f.cabin("Aft"), "Seaways", "https://example.com/c.ics")
	fetch := func() {
		t.Helper()
		if _, err := g.CalendarService().FetchNow(f.ctx, f.sys, "sailings", id); err != nil {
			t.Fatal(err)
		}
	}
	state := func() (*time.Time, int) {
		t.Helper()
		var rows []struct {
			At *time.Time `db:"failing_notified_at"`
		}
		if err := db.Table(calendar.ImportsTable).Select("failing_notified_at").WhereEq("id", id).GetInto(f.ctx, &rows); err != nil || len(rows) != 1 {
			t.Fatalf("%v %v", rows, err)
		}
		n, err := db.Table(notifications.Table).WhereEq("kind", notifications.CalendarFailing).Count(f.ctx)
		if err != nil {
			t.Fatal(err)
		}
		return rows[0].At, n
	}

	srv.fail.Store(true)
	client.Travel(25 * time.Hour)
	fetch()
	if at, n := state(); at != nil || n != 0 {
		t.Fatalf("with no one to tell: marked %v, %d notices", at, n)
	}
	open.Store(true)
	client.Travel(time.Hour)
	fetch()
	if at, n := state(); at == nil || n == 0 {
		t.Fatalf("once someone may manage it: marked %v, %d notices", at, n)
	}
}

// The fourth review: a timeline taken out entirely while the upgrade has
// not run. Its lanes are no longer any timeline's, yet a feed still names
// one (in upper case, as before the upgrade); deleting that record is
// refused until pannier:migrate has run, then removes the feed.
func TestCalendarFormerLaneWaitsForTheUpgrade(t *testing.T) {
	client, g := berths(t, func(_, sailings *schema.Collection) {
		sailings.Views = nil
	}, nil, laravel.Options{}, nil)
	ctx := client.Context()
	cabins := g.System("Test").Collection("cabins")
	rec, err := cabins.Create(ctx, map[string]any{"name": "Fore"})
	if err != nil {
		t.Fatal(err)
	}
	fore := rec["id"].(string)
	feedID := "01a00000-0000-7000-8000-0000000000f3"
	if err := db.Table(calendar.FeedsTable).Insert(ctx, db.Values{
		"id": feedID, "collection": "sailings", "lane": strings.ToUpper(fore), "reads_as": "viewer",
		"token_hash": digest(calendar.TokenPrefix + strings.Repeat("R", 43)), "hint": "RRRR", "created_at": time.Now().UTC(),
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Table("migrations").WhereEq("migration", calendar.UpgradeMigration.Name).Delete(ctx); err != nil {
		t.Fatal(err)
	}
	var conflict *store.ConflictError
	if err := cabins.Delete(ctx, fore); !errors.As(err, &conflict) {
		t.Fatalf("deleting a former lane mid-upgrade: %v", err)
	}
	if n, err := db.Table(calendar.FeedsTable).Count(ctx); err != nil || n != 1 {
		t.Fatalf("the feed after a refused deletion: %d %v", n, err)
	}
	// Another record, which no feed names, is deleted as before.
	other, err := cabins.Create(ctx, map[string]any{"name": "Aft"})
	if err != nil {
		t.Fatal(err)
	}
	if err := cabins.Delete(ctx, other["id"].(string)); err != nil {
		t.Fatalf("a record no feed names: %v", err)
	}
}

// A seed's imported calendar is removed with its blocked ranges even when
// the timeline no longer imports calendars, and only a calendar that was
// there counts as removed (the final recheck).
func TestDeleteSeededIgnoresTheTimelinesOptions(t *testing.T) {
	client, g := berths(t, func(_, sailings *schema.Collection) {
		sailings.Views = nil
	}, nil, laravel.Options{}, nil)
	ctx := client.Context()
	cabins := g.System("Test").Collection("cabins")
	rec, err := cabins.Create(ctx, map[string]any{"name": "Fore"})
	if err != nil {
		t.Fatal(err)
	}
	fore := rec["id"].(string)
	importID := "01a00000-0000-7000-8000-0000000000f4"
	now := time.Now().UTC()
	if err := db.Table(calendar.ImportsTable).Insert(ctx, db.Values{
		"id": importID, "collection": "sailings", "lane": fore, "name": "Seaways", "url": "sealed", "url_masked": "https://example.com/…", "created_at": now, "updated_at": now,
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.ReplaceBlocks(ctx, importID, "Seaways", "sailings", "cabins", fore, []store.Block{{Start: "2027-12-19", End: "2027-12-21"}}); err != nil {
		t.Fatal(err)
	}
	removed, err := g.CalendarService().DeleteSeeded(ctx, g.System("Test").Principal(), importID)
	if err != nil || !removed {
		t.Fatalf("DeleteSeeded: %v %v; want removed", removed, err)
	}
	for _, table := range []string{calendar.ImportsTable, store.BlocksTable} {
		if n, err := db.Table(table).Count(ctx); err != nil || n != 0 {
			t.Fatalf("%s after DeleteSeeded: %d %v", table, n, err)
		}
	}
	if removed, err := g.CalendarService().DeleteSeeded(ctx, g.System("Test").Principal(), importID); err != nil || removed {
		t.Fatalf("a second DeleteSeeded: %v %v; want nothing removed", removed, err)
	}
}

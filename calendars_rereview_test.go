package pannier_test

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/crypt"
	"go.laravel.com/db"
	lschema "go.laravel.com/schema"

	"github.com/panniercms/pannier"
	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/i18n"
	"github.com/panniercms/pannier/internal/accounts"
	"github.com/panniercms/pannier/internal/calendar"
	"github.com/panniercms/pannier/internal/engine"
	"github.com/panniercms/pannier/internal/notifications"
	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/internal/testkit"
	"github.com/panniercms/pannier/internal/version"
	"github.com/panniercms/pannier/schema"
)

// The fixes after the second review of calendar sync (docs/adr/0050,
// "After the second review"): each test names the re-review's finding.

// narrowRules lets the steward reach the Fore cabin only, and hides the
// sailings' reference from the deckhand: rules of the application, which
// the roles' stored permissions do not show.
type narrowRules struct{ access.Authorizer }

func (narrowRules) DecideRecords(_ context.Context, p access.Principal, _ access.Action, subject string) (*schema.Rule, access.Decision) {
	if subject == "cabins" && p.Role == "steward" {
		return schema.Eq("name", "Fore"), access.Allow(i18n.M("Stewards look after Fore only."))
	}
	return nil, access.Unrestricted
}

func (narrowRules) DecideFields(_ context.Context, p access.Principal, subject string) access.FieldRules {
	if subject == "sailings" && p.Role == "deckhand" {
		return access.FieldRules{"ref": access.FieldHidden}
	}
	return nil
}

// Finding 1: a feed reads as a role's stored permissions, so someone whom
// the application reads less to may not make or rotate one that would
// show them more: the whole collection's when their lanes are limited, any
// when the collection's records or fields are.
func TestCalendarFeedsKeepApplicationRules(t *testing.T) {
	client, g := berths(t, nil, func(cfg *pannier.Config) {
		cfg.Authorization = func(roles access.Authorizer) access.Authorizer { return narrowRules{roles} }
	}, laravel.Options{}, nil)
	f := newFixture(t, client, g)
	read := map[string][]access.Action{"sailings": {access.Read}, "cabins": {access.Read}}
	manage := map[string][]access.Action{"sailings": {access.Read}, "cabins": {access.Read}, access.Calendars: {access.Read, access.Update}}
	f.role("purser", read, nil)
	f.role("steward", manage, nil)
	f.role("deckhand", manage, nil)
	fore, aft := f.cabin("Fore"), f.cabin("Aft")
	f.sailing("Bo", aft, 3, 5, "confirmed")
	whole, wholeAddress := f.feed("", "purser")

	steward := calendarBrowser(t, client, "sam@example.com", "steward")
	steward.From(f.base).PostJSON(f.base+"/feeds", map[string]any{"lane": "", "reads_as": "purser"}).AssertOK().
		AssertFlashMissing("calendarAddress")
	if n, err := db.Table(calendar.FeedsTable).WhereEq("lane", "").Count(f.ctx); err != nil || n != 1 {
		t.Fatalf("whole-collection feeds: %d %v", n, err)
	}
	page := steward.From(f.base).Post(f.base+"/feeds/"+whole+"/rotate", nil).AssertOK().AssertFlashMissing("calendarAddress")
	if msg := page.Prop[string]("flash.error"); !strings.Contains(msg, "limited to some records or fields") {
		t.Fatalf("the refusal: %v", msg)
	}
	client.NewBrowser().Get(path(t, wholeAddress)).AssertOK() // not rotated
	// Fore alone is the steward's to share.
	steward.From(f.base).PostJSON(f.base+"/feeds", map[string]any{"lane": fore, "reads_as": "purser"}).AssertOK().
		AssertProp("flash.error", "")

	// The deckhand may not read the reference, which the feed's title is:
	// no feed at all.
	deckhand := calendarBrowser(t, client, "dee@example.com", "deckhand")
	deckhand.From(f.base).PostJSON(f.base+"/feeds", map[string]any{"lane": aft, "reads_as": "purser"}).AssertOK().
		AssertFlashMissing("calendarAddress")
	if n, err := db.Table(calendar.FeedsTable).WhereEq("lane", aft).Count(f.ctx); err != nil || n != 0 {
		t.Fatalf("Aft's feeds: %d %v", n, err)
	}
}

// Finding 2: the request log keeps no token for any answer the feed's
// route gives, those middleware gives before the handler included.
func TestCalendarFeedTokenStaysOutOfRefusalLogs(t *testing.T) {
	var logs lockedBuffer
	logger := slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	client, g := berths(t, nil, func(cfg *pannier.Config) { cfg.PublicRateLimit = 1 }, laravel.Options{Logger: logger}, nil)
	f := newFixture(t, client, g)
	f.role("purser", map[string][]access.Action{"sailings": {access.Read}, "cabins": {access.Read}}, nil)
	_, address := f.feed(f.cabin("Fore"), "purser")
	token := strings.TrimSuffix(strings.TrimPrefix(path(t, address), "/api/v1/calendars/"), ".ics")
	guest := client.NewBrowser()
	guest.Get(path(t, address)).AssertOK()
	guest.Get(path(t, address)).AssertStatus(http.StatusTooManyRequests)
	other := client.NewBrowser()
	other.Post(path(t, address), nil)
	out := logs.String()
	if !strings.Contains(out, "429") {
		t.Fatalf("no throttled request in the log:\n%s", out)
	}
	if strings.Contains(out, token) {
		t.Fatalf("the log holds the token:\n%s", out)
	}
	if strings.Count(out, "/api/v1/calendars/"+calendar.Redact(token)+".ics") < 3 {
		t.Fatalf("the requests were not logged with the token's hint:\n%s", out)
	}
}

// Findings 3 and 4: the upgrade cuts an old redirect's detail to scheme
// and host, and lowers every lane's ID, revoking a feed whose lowered lane
// has one already.
func TestCalendarUpgradeCleansOldRows(t *testing.T) {
	client, g := berths(t, nil, nil, laravel.Options{}, nil)
	f := newFixture(t, client, g)
	newCalServer(t, g)
	f.role("purser", map[string][]access.Action{"sailings": {access.Read}, "cabins": {access.Read}}, nil)
	fore := f.cabin("Fore")
	feedID, _ := f.feed(fore, "purser")
	id := f.importOn(fore, "Seaways", "https://example.com/c.ics")
	upper := strings.ToUpper(fore)
	for table, values := range map[string]db.Values{
		calendar.ImportsTable: {"lane": upper, "error": calendar.ErrRedirect, "error_detail": "https://cdn.example.com/feeds/abc.ics?sig=SECRET"},
		store.BlocksTable:     {"lane": upper},
	} {
		if _, err := db.Table(table).WhereEq("collection", "sailings").Update(f.ctx, values); err != nil {
			t.Fatal(err)
		}
	}
	// A second feed of the same lane, as an uppercase ID let one be made.
	dup := "01a00000-0000-7000-8000-0000000000aa"
	if err := db.Table(calendar.FeedsTable).Insert(f.ctx, db.Values{
		"id": dup, "collection": "sailings", "lane": upper, "reads_as": "purser", "token_hash": strings.Repeat("a", 64), "hint": "abcd", "created_at": time.Now().UTC(),
	}); err != nil {
		t.Fatal(err)
	}
	if err := calendar.UpgradeMigration.Run(f.ctx); err != nil {
		t.Fatal(err)
	}
	f.admin.Get(f.base).AssertOK().AssertProp("imports.0.errorDetail", "https://cdn.example.com").
		AssertProp("imports.0.lane", fore).AssertPropCount("feeds", 1).AssertProp("feeds.0.id", feedID)
	if got := blocksOf(t, f.ctx); len(got) != 1 || got[0].Lane != fore {
		t.Fatalf("blocks %+v", got)
	}
	if vs, err := version.List(f.ctx, access.CalendarFeeds, dup); err != nil || len(vs) != 1 || vs[0].Op != version.Deleted {
		t.Fatalf("the duplicate's versions %+v %v", vs, err)
	}
	// And the lane's deletion now finds them all.
	if err := g.System("Test").Collection("cabins").Delete(f.ctx, fore); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Table(calendar.ImportsTable).WhereEq("id", id).Count(f.ctx); err != nil {
		t.Fatal(err)
	}
	f.admin.Get(f.base).AssertOK().AssertPropCount("feeds", 0).AssertPropCount("imports", 0)
}

// Finding 4: a lane's ID in another case is stored and compared lowered,
// so it neither makes a second feed nor escapes a lane's deletion; on
// PostgreSQL, which reads it as the same lane, a booking with it is
// refused by the lane's blocked dates.
func TestCalendarLaneIDCase(t *testing.T) {
	client, g := berths(t, nil, nil, laravel.Options{}, nil)
	f := newFixture(t, client, g)
	newCalServer(t, g)
	f.role("purser", map[string][]access.Action{"sailings": {access.Read}, "cabins": {access.Read}}, nil)
	fore := f.cabin("Fore")
	upper := strings.ToUpper(fore)
	svc := g.CalendarService()
	feed, _, err := svc.CreateFeed(f.ctx, f.sys, "sailings", calendar.FeedInput{Lane: upper, ReadsAs: "purser"})
	if err != nil || feed.Lane != fore {
		t.Fatalf("a feed for %s: %+v %v", upper, feed, err)
	}
	var conflict *store.ConflictError
	if _, _, err := svc.CreateFeed(f.ctx, f.sys, "sailings", calendar.FeedInput{Lane: fore, ReadsAs: "purser"}); !errors.As(err, &conflict) {
		t.Fatalf("a second feed for the lane: %v", err)
	}
	r, err := svc.AddImport(f.ctx, f.sys, "sailings", calendar.ImportInput{Lane: upper, Name: "Seaways", URL: "https://example.com/c.ics"})
	if err != nil || r.Lane != fore {
		t.Fatalf("a calendar for %s: %+v %v", upper, r, err)
	}
	if got, err := store.Blocks(f.ctx, "sailings", []string{upper}, "2000-01-01", "2100-01-01"); err != nil || len(got) != 1 || got[0].Lane != fore {
		t.Fatalf("blocks of %s: %+v %v", upper, got, err)
	}
	if os.Getenv("PANNIER_TEST_DATABASE_URL") != "" {
		_, err := g.System("Test").Collection("sailings").Create(f.ctx, map[string]any{
			"guest": "Ada", "cabin": upper, "boards": "2027-12-19", "leaves": "2027-12-20",
		})
		var invalid *store.InvalidError
		if !errors.As(err, &invalid) || !strings.Contains(fmt.Sprint(invalid.Errors.Messages("boards")), "is blocked by Seaways") {
			t.Fatalf("a booking of %s on a blocked date: %v", upper, err)
		}
	}
	if err := g.System("Test").Collection("cabins").Delete(f.ctx, fore); err != nil {
		t.Fatal(err)
	}
	for _, table := range []string{calendar.FeedsTable, calendar.ImportsTable, store.BlocksTable} {
		if n, err := db.Table(table).Count(f.ctx); err != nil || n != 0 {
			t.Fatalf("%s after the lane's deletion: %d %v", table, n, err)
		}
	}
}

// queryLog keeps the SQL a test's app runs while it is on.
type queryLog struct {
	mu  sync.Mutex
	on  bool
	sql []string
}

func (l *queryLog) listen(_ context.Context, q db.ExecutedQuery) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.on {
		l.sql = append(l.sql, q.SQL)
	}
}

// during returns the SQL run by fn.
func (l *queryLog) during(fn func()) []string {
	l.mu.Lock()
	l.on, l.sql = true, nil
	l.mu.Unlock()
	fn()
	l.mu.Lock()
	defer l.mu.Unlock()
	l.on = false
	return l.sql
}

// Finding 5: making a feed or adding a calendar locks the lane's row and
// the feed's role's row before it writes, in the order their deletions
// take them, so a deletion running meanwhile either waits and then removes
// what was made, or comes first and the making is refused. Each test runs
// in one transaction, so two cannot race here: the test checks the locks
// in the SQL on PostgreSQL (SQLite has no row locks and runs one write at
// a time), and that what is made for a lane or role that is gone is
// refused.
func TestCalendarCreationLocksItsParents(t *testing.T) {
	var log queryLog
	client, g := berths(t, nil, nil, laravel.Options{QueryListener: log.listen}, nil)
	f := newFixture(t, client, g)
	newCalServer(t, g)
	f.role("purser", map[string][]access.Action{"sailings": {access.Read}, "cabins": {access.Read}}, nil)
	svc := g.CalendarService()
	fore, aft := f.cabin("Fore"), f.cabin("Aft")
	roles := accounts.RoleRecord{}.TableName()

	// first is the index of the first statement that has every part, or -1.
	first := func(sql []string, parts ...string) int {
		for i, q := range sql {
			q = strings.ToLower(q)
			ok := true
			for _, p := range parts {
				ok = ok && strings.Contains(q, strings.ToLower(p))
			}
			if ok {
				return i
			}
		}
		return -1
	}
	postgres := os.Getenv("PANNIER_TEST_DATABASE_URL") != ""

	sql := log.during(func() {
		if _, _, err := svc.CreateFeed(f.ctx, f.sys, "sailings", calendar.FeedInput{Lane: fore, ReadsAs: "purser"}); err != nil {
			t.Fatal(err)
		}
	})
	insert := first(sql, `insert into "`+calendar.FeedsTable+`"`)
	if insert < 0 {
		t.Fatalf("no insert:\n%s", strings.Join(sql, "\n"))
	}
	if postgres {
		lane, role := first(sql, `from "cabins"`, "for update"), first(sql, `from "`+roles+`"`, "for update")
		if lane < 0 || role < 0 || lane > role || role > insert {
			t.Fatalf("the feed's lane and role are not locked first (lane %d, role %d, insert %d):\n%s", lane, role, insert, strings.Join(sql, "\n"))
		}
	}
	sql = log.during(func() {
		if _, err := svc.AddImport(f.ctx, f.sys, "sailings", calendar.ImportInput{Lane: fore, Name: "Seaways", URL: "https://example.com/c.ics"}); err != nil {
			t.Fatal(err)
		}
	})
	if insert := first(sql, `insert into "`+calendar.ImportsTable+`"`); postgres {
		if lane := first(sql, `from "cabins"`, "for update"); insert < 0 || lane < 0 || lane > insert {
			t.Fatalf("the calendar's lane is not locked first (lane %d, insert %d):\n%s", lane, insert, strings.Join(sql, "\n"))
		}
	}

	// A lane or role that is gone by the time the row would be written.
	if err := g.System("Test").Collection("cabins").Delete(f.ctx, aft); err != nil {
		t.Fatal(err)
	}
	var invalid *store.InvalidError
	if _, _, err := svc.CreateFeed(f.ctx, f.sys, "sailings", calendar.FeedInput{Lane: aft, ReadsAs: "purser"}); !errors.As(err, &invalid) {
		t.Fatalf("a feed of a deleted lane: %v", err)
	}
	if _, err := svc.AddImport(f.ctx, f.sys, "sailings", calendar.ImportInput{Lane: aft, Name: "Tides", URL: "https://example.com/c.ics"}); !errors.As(err, &invalid) {
		t.Fatalf("a calendar of a deleted lane: %v", err)
	}
	if _, _, err := svc.CreateFeed(f.ctx, f.sys, "sailings", calendar.FeedInput{ReadsAs: "nobody"}); !errors.As(err, &invalid) {
		t.Fatalf("a feed of a missing role: %v", err)
	}
}

// Finding 6: with the calendar tables in place but a later migration
// pending, a lane's or role's deletion is refused rather than leaving its
// feeds behind, the scheduler says so, pannier:doctor fails, and
// pannier:reencrypt still moves the addresses.
func TestCalendarPendingMigration(t *testing.T) {
	otherKey := "base64:ICEiIyQlJicoKSorLC0uLzAxMjM0NTY3ODk6Ozw9Pj8="
	client, g := berths(t, nil, nil, laravel.Options{}, map[string]string{"APP_PREVIOUS_KEYS": otherKey})
	f := newFixture(t, client, g)
	newCalServer(t, g)
	f.role("purser", map[string][]access.Action{"sailings": {access.Read}, "cabins": {access.Read}}, nil)
	fore := f.cabin("Fore")
	feedID, address := f.feed(fore, "purser")
	id := f.importOn(fore, "Seaways", "https://example.com/c.ics")
	other, err := crypt.New(otherKey, crypt.AES256GCM)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Table(calendar.ImportsTable).WhereEq("id", id).Update(f.ctx, db.Values{"url": other.EncryptString("https://example.com/c.ics")}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(f.ctx, `ALTER TABLE `+calendar.ImportsTable+` DROP COLUMN generation`); err != nil {
		t.Fatal(err)
	}

	if err := g.System("Test").Collection("cabins").Delete(f.ctx, fore); err == nil {
		t.Fatal("a lane was deleted while calendar sync's migration is pending")
	}
	if err := accounts.DeleteRole(f.ctx, f.sys, "purser"); err == nil {
		t.Fatal("a role was deleted while calendar sync's migration is pending")
	}
	if n, err := db.Table(calendar.FeedsTable).WhereEq("id", feedID).Count(f.ctx); err != nil || n != 1 {
		t.Fatalf("the feed: %d %v", n, err)
	}
	client.NewBrowser().Get(path(t, address)).AssertNotFound()
	if err := engine.Of(g).FetchCalendars(f.ctx); err == nil {
		t.Fatal("the scheduler fetched nothing and said nothing")
	}
	doctorSays(t, g, f.ctx, "calendar sync's migrations are incomplete")
	client.Command("pannier:reencrypt").AssertSuccessful().AssertErrorOutputContains("Moved 1 value(s)")
}

// Finding 6, continued: without the blocked dates' table, a site's
// availability is an error, not every lane free (finding 12 too).
func TestCalendarBlocksUnavailable(t *testing.T) {
	client, g := berths(t, nil, nil, laravel.Options{}, nil)
	f := newFixture(t, client, g)
	if err := lschema.Drop(f.ctx, store.BlocksTable); err != nil {
		t.Fatal(err)
	}
	if _, err := g.CalendarBlocks(f.ctx, "sailings", "2027-01-01", "2027-02-01"); !errors.Is(err, store.ErrBlocksUnavailable) {
		t.Fatalf("availability without the table: %v", err)
	}
	doctorSays(t, g, f.ctx, "the blocked dates' table is missing")
}

// Finding 7: a calendar whose event sits inside another component is
// damaged, and the last good copy stays.
func TestCalendarMisplacedEventKeepsTheCopy(t *testing.T) {
	client, g := berths(t, nil, nil, laravel.Options{}, nil)
	f := newFixture(t, client, g)
	srv := newCalServer(t, g)
	id := f.importOn(f.cabin("Fore"), "Seaways", "https://example.com/c.ics")
	if len(blocksOf(t, f.ctx)) != 1 {
		t.Fatal("no first copy")
	}
	srv.body.Store("BEGIN:VCALENDAR\r\nBEGIN:X-WRAPPER\r\nBEGIN:VEVENT\r\nDTSTART;VALUE=DATE:20271201\r\nDTEND;VALUE=DATE:20271202\r\nEND:VEVENT\r\nEND:X-WRAPPER\r\nEND:VCALENDAR\r\n")
	r, err := g.CalendarService().FetchNow(f.ctx, f.sys, "sailings", id)
	if err != nil || r.Error == nil || *r.Error != calendar.ErrDamaged {
		t.Fatalf("a misplaced event: %+v %v", r, err)
	}
	if got := blocksOf(t, f.ctx); len(got) != 1 || got[0].Start != "2027-12-19" {
		t.Fatalf("the last good copy: %+v", got)
	}
}

// Finding 8: Activity names a feed's lane as the reader reads it; a lane
// whose published title is blank is named by its ID, never by the title of
// a draft the reader may not see.
func TestCalendarActivityNeverShowsADraftName(t *testing.T) {
	client, g := berths(t, func(cabins, _ *schema.Collection) {
		cabins.Drafts = true
		cabins.Fields[0] = schema.Text("name")
	}, nil, laravel.Options{}, nil)
	f := newFixture(t, client, g)
	f.role("purser", map[string][]access.Action{"sailings": {access.Read}, "cabins": {access.Read}}, nil)
	// Preview on their own cabins passes the collection's history check;
	// published read on the others.
	f.role("bosun", map[string][]access.Action{"sailings": {access.Read}, "cabins": {access.Read, access.Own(access.Preview)}, access.Calendars: {access.Read}}, nil)
	cabins := g.System("Test").Collection("cabins")
	r, err := cabins.Create(f.ctx, map[string]any{"name": ""})
	if err != nil {
		t.Fatal(err)
	}
	lane := r["id"].(string)
	if _, err := cabins.Publish(f.ctx, lane); err != nil {
		t.Fatal(err)
	}
	if _, err := cabins.Update(f.ctx, lane, map[string]any{"name": "Owner's hideaway"}); err != nil {
		t.Fatal(err)
	}
	feedID, _ := f.feed(lane, "purser")
	calendarBrowser(t, client, "bo@example.com", "bosun")
	bo, err := accounts.FindUserByEmail(f.ctx, "bo@example.com")
	if err != nil {
		t.Fatal(err)
	}
	log, err := engine.Store(g).Log(f.ctx, bo.Principal(), store.LogQuery{Limit: 50})
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, e := range log.Data {
		if e.Subject == access.CalendarFeeds && e.SubjectID == feedID {
			found = true
			if strings.Contains(e.Title, "hideaway") || e.Title != lane {
				t.Fatalf("the feed's entry is titled %q", e.Title)
			}
		}
	}
	if !found {
		t.Fatal("no entry for the feed")
	}
}

// Findings 9 and 10: a calendar failing for a day since its last good copy
// is told at once, only to those who may read its lane, without its name;
// a notice that cannot be written leaves the marker unset, so the next
// failure tells.
func TestCalendarFailingIsToldToLaneReaders(t *testing.T) {
	client, g := berths(t, nil, func(cfg *pannier.Config) {
		cfg.Authorization = func(roles access.Authorizer) access.Authorizer { return narrowRules{roles} }
	}, laravel.Options{}, nil)
	f := newFixture(t, client, g)
	srv := newCalServer(t, g)
	f.role("steward", map[string][]access.Action{"sailings": {access.Read}, "cabins": {access.Read}, access.Calendars: {access.Read, access.Update}}, nil)
	calendarBrowser(t, client, "sam@example.com", "steward")
	f.cabin("Fore")
	id := f.importOn(f.cabin("Aft"), "Aft staff rota", "https://example.com/c.ics")
	fetch := func() {
		t.Helper()
		if _, err := g.CalendarService().FetchNow(f.ctx, f.sys, "sailings", id); err != nil {
			t.Fatal(err)
		}
	}
	notified := func() *time.Time {
		var rows []struct {
			At *time.Time `db:"failing_notified_at"`
		}
		if err := db.Table(calendar.ImportsTable).Select("failing_notified_at").WhereEq("id", id).GetInto(f.ctx, &rows); err != nil || len(rows) != 1 {
			t.Fatalf("%v %v", rows, err)
		}
		return rows[0].At
	}

	// No notice can be written: the failure is recorded, the marker not.
	client.Travel(25 * time.Hour)
	srv.fail.Store(true)
	if err := lschema.Drop(f.ctx, notifications.Table); err != nil {
		t.Fatal(err)
	}
	fetch()
	if notified() != nil {
		t.Fatal("marked as told without a notice")
	}
	if err := notifications.Migration.Run(f.ctx); err != nil {
		t.Fatal(err)
	}
	// A day since the last good copy: told at the next failure.
	fetch()
	if notified() == nil {
		t.Fatal("not told after a day without a good copy")
	}
	var rows []struct {
		UserID string `db:"user_id"`
		Data   string `db:"data"`
	}
	if err := db.Table(notifications.Table).Select("user_id", "data").WhereEq("kind", notifications.CalendarFailing).GetInto(f.ctx, &rows); err != nil {
		t.Fatal(err)
	}
	sam, err := accounts.FindUserByEmail(f.ctx, "sam@example.com")
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 {
		t.Fatalf("told %d people", len(rows))
	}
	for _, r := range rows {
		if r.UserID == sam.ID {
			t.Fatal("the Fore-only steward was told about Aft's calendar")
		}
		if strings.Contains(r.Data, "rota") {
			t.Fatalf("the notice holds the calendar's name: %s", r.Data)
		}
	}
}

// Finding 11: the scheduler fetches with the row its claim locked, so a
// Fetch now that stored a newer copy meanwhile is not answered with the
// older copy's validators, and the calendar is not fetched again at once.
func TestCalendarSchedulerUsesTheClaimedRow(t *testing.T) {
	client, g := berths(t, nil, nil, laravel.Options{}, nil)
	f := newFixture(t, client, g)
	var mu sync.Mutex
	etag := `"A"`
	var hold, held chan struct{}
	var asked []string // If-None-Match sent for y
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		h, d := hold, held
		if strings.HasSuffix(r.URL.Path, "/x.ics") {
			hold, held = nil, nil
		} else {
			h, d = nil, nil
			asked = append(asked, r.Header.Get("If-None-Match"))
		}
		tag := etag
		mu.Unlock()
		if h != nil {
			close(d)
			<-h
		}
		w.Header().Set("ETag", tag)
		if r.Header.Get("If-None-Match") == tag {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		_, _ = w.Write([]byte(event("20271219", "20271221")))
	}))
	t.Cleanup(srv.Close)
	g.SetCalendarClient(testkit.CalendarClient(srv))
	fore := f.cabin("Fore")
	f.importOn(fore, "X", "https://example.com/x.ics")
	y := f.importOn(fore, "Y", "https://example.com/y.ics")
	client.Travel(16 * time.Minute)

	mu.Lock()
	etag = `"B"`
	hold, held = make(chan struct{}), make(chan struct{})
	release, arrived := hold, held
	mu.Unlock()
	done := make(chan error)
	go func() { done <- engine.Of(g).FetchCalendars(f.ctx) }()
	<-arrived // the scheduler has listed both and waits on X
	if r, err := g.CalendarService().FetchNow(f.ctx, f.sys, "sailings", y); err != nil || r.Error != nil {
		t.Fatalf("Fetch now: %+v %v", r, err)
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(asked) != 2 || asked[0] != "" || asked[1] != `"A"` {
		t.Fatalf("y was asked with %q", asked)
	}
}

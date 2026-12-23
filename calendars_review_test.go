package pannier_test

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/laraveltest"
	lschema "go.laravel.com/schema"
	"go.laravel.com/webtest"

	"github.com/panniercms/pannier"
	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/i18n"
	"github.com/panniercms/pannier/internal/accounts"
	"github.com/panniercms/pannier/internal/calendar"
	"github.com/panniercms/pannier/internal/doctor"
	"github.com/panniercms/pannier/internal/engine"
	"github.com/panniercms/pannier/internal/notifications"
	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/internal/testkit"
	"github.com/panniercms/pannier/internal/version"
	"github.com/panniercms/pannier/schema"
)

// The fixes after the review of calendar sync (docs/adr/0050, note of
// 2026-12-17, "after review"): each test names the finding it covers.

// berths is berthsApp with changes: tweak changes the collections, and
// configure the rest of the configuration.
func berths(t *testing.T, tweak func(cabins, sailings *schema.Collection), configure func(*pannier.Config), opts laravel.Options, env map[string]string) (*laraveltest.Client, *pannier.Pannier) {
	t.Helper()
	all := map[string]string{"APP_URL": "https://site.example"}
	for k, v := range env {
		all[k] = v
	}
	return testkit.NewAppWith(t, func(cfg *pannier.Config) {
		cabins := &schema.Collection{Name: "cabins", Singular: "Cabin", Fields: []*schema.Field{
			schema.Text("name", schema.Required),
		}}
		sailings := &schema.Collection{Name: "sailings", Singular: "Sailing", Kind: schema.Data, TitleField: "guest", Fields: []*schema.Field{
			schema.Text("guest", schema.Required),
			schema.Relation("cabin", "cabins", schema.Required),
			schema.Date("boards", schema.Required, schema.Indexed),
			schema.Date("leaves", schema.Required, schema.Indexed),
			schema.Integer("party"),
			schema.Text("ref"),
			schema.Email("email", schema.Private),
			schema.Select("status", []string{"confirmed", "cancelled"}, schema.Default("confirmed")),
		}, Rules: []schema.WriteRule{
			schema.NoOverlap("cabin", "boards", "leaves", schema.Unless(schema.Eq("status", "cancelled"))),
		}, Views: []schema.View{
			schema.Timeline("boards", "leaves", schema.Lanes("cabin"),
				schema.CalendarFeeds(schema.FeedTitle("{ref}"), schema.FeedRole("purser")),
				schema.CalendarImports),
		}}
		if tweak != nil {
			tweak(cabins, sailings)
		}
		cfg.Collections = []*schema.Collection{cabins, sailings}
		if configure != nil {
			configure(cfg)
		}
	}, opts, all)
}

// fixture makes roles, cabins and a sailing, and signs the administrator in.
type fixture struct {
	t      *testing.T
	client *laraveltest.Client
	g      *pannier.Pannier
	ctx    context.Context
	sys    access.Principal
	admin  *laraveltest.Client
	base   string
}

func newFixture(t *testing.T, client *laraveltest.Client, g *pannier.Pannier) *fixture {
	t.Helper()
	f := &fixture{t: t, client: client, g: g, ctx: client.Context(), sys: access.SystemPrincipal("Test"),
		base: "/admin/collections/sailings/calendar-sync"}
	f.admin = calendarBrowser(t, client, "ada@example.com", "admin")
	return f
}

func (f *fixture) role(name string, perms map[string][]access.Action, fields map[string]access.FieldRules) {
	f.t.Helper()
	if _, err := accounts.CreateRole(f.ctx, f.sys, accounts.RoleInput{Name: name, Label: strings.ToUpper(name[:1]) + name[1:], Permissions: perms, Fields: fields}); err != nil {
		f.t.Fatal(err)
	}
}

func (f *fixture) cabin(name string) string {
	f.t.Helper()
	r, err := f.g.System("Test").Collection("cabins").Create(f.ctx, map[string]any{"name": name})
	if err != nil {
		f.t.Fatal(err)
	}
	return r["id"].(string)
}

func (f *fixture) sailing(guest, cabin string, from, to int, status string) string {
	f.t.Helper()
	day := func(n int) string { return time.Now().AddDate(0, 0, n).Format(time.DateOnly) }
	r, err := f.g.System("Test").Collection("sailings").Create(f.ctx, map[string]any{
		"guest": guest, "cabin": cabin, "boards": day(from), "leaves": day(to), "party": 2,
		"ref": "SL-" + guest, "email": strings.ToLower(guest) + "@example.com", "status": status,
	})
	if err != nil {
		f.t.Fatal(err)
	}
	return r["id"].(string)
}

// feed makes a feed for lane as the administrator, reading as role, and
// returns its ID and address.
func (f *fixture) feed(lane, role string) (string, string) {
	f.t.Helper()
	page := f.admin.From(f.base).PostJSON(f.base+"/feeds", map[string]any{"lane": lane, "reads_as": role}).AssertOK()
	return page.Flash[string]("calendarAddress.feed"), page.Flash[string]("calendarAddress.url")
}

func (f *fixture) importOn(lane, name, url string) string {
	f.t.Helper()
	r, err := f.g.CalendarService().AddImport(f.ctx, f.sys, "sailings", calendar.ImportInput{Lane: lane, Name: name, URL: url})
	if err != nil {
		f.t.Fatal(err)
	}
	return r.ID
}

// calServer serves a calendar with one all-day event, from body.
type calServer struct {
	srv   *httptest.Server
	body  atomic.Value
	fail  atomic.Bool
	calls atomic.Int32
	// hold, when set, holds the next request until it is closed, and
	// held is closed when that request arrives.
	mu   sync.Mutex
	hold chan struct{}
	held chan struct{}
}

func event(start, end string) string {
	return "BEGIN:VCALENDAR\r\nVERSION:2.0\r\nBEGIN:VEVENT\r\nUID:x\r\nDTSTART;VALUE=DATE:" + start + "\r\nDTEND;VALUE=DATE:" + end + "\r\nEND:VEVENT\r\nEND:VCALENDAR\r\n"
}

func newCalServer(t *testing.T, g *pannier.Pannier) *calServer {
	t.Helper()
	s := &calServer{}
	s.body.Store(event("20271219", "20271221"))
	s.srv = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.calls.Add(1)
		s.mu.Lock()
		hold, held := s.hold, s.held
		s.hold, s.held = nil, nil
		body := s.body.Load().(string)
		s.mu.Unlock()
		if hold != nil {
			close(held)
			<-hold
		}
		if s.fail.Load() {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(s.srv.Close)
	g.SetCalendarClient(testkit.CalendarClient(s.srv))
	return s
}

// holdNext holds the next request, and returns a channel closed once it
// has arrived and a function that lets it go on.
func (s *calServer) holdNext() (arrived chan struct{}, release func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.hold, s.held = make(chan struct{}), make(chan struct{})
	hold := s.hold
	return s.held, func() { close(hold) }
}

func blocksOf(t *testing.T, ctx context.Context) []store.Block {
	t.Helper()
	got, err := store.Blocks(ctx, "sailings", nil, "2000-01-01", "2100-01-01")
	if err != nil {
		t.Fatal(err)
	}
	return got
}

// Finding 1: rotating a feed needs a role that covers the feed's role, as
// making one does; revoking does not.
func TestCalendarRotateKeepsTheRoleCeiling(t *testing.T) {
	client, g := berths(t, nil, nil, laravel.Options{}, nil)
	f := newFixture(t, client, g)
	read := map[string][]access.Action{"sailings": {access.Read}, "cabins": {access.Read}}
	f.role("purser", read, nil)
	f.role("steward", map[string][]access.Action{"sailings": {access.Read}, "cabins": {access.Read}, access.Calendars: {access.Read, access.Update}},
		map[string]access.FieldRules{"sailings": {"party": access.FieldHidden}})
	fore := f.cabin("Fore")
	id, address := f.feed(fore, "purser")

	steward := calendarBrowser(t, client, "sam@example.com", "steward")
	steward.From(f.base).Post(f.base+"/feeds/"+id+"/rotate", nil).AssertOK().
		AssertProp("flash.error", "This feed reads as purser, which your role does not cover, so you may not give it a new address. Revoke it, or ask someone whose role covers purser.").
		AssertFlashMissing("calendarAddress")
	client.NewBrowser().Get(path(t, address)).AssertOK() // unchanged
	steward.From(f.base).Delete(f.base+"/feeds/"+id).AssertOK().AssertProp("flash.status", "The feed's address no longer works.")
	client.NewBrowser().Get(path(t, address)).AssertNotFound()
}

// Finding 2: a feed never falls back to a field its pattern left out, nor
// shows a private title or lane name.
func TestCalendarFeedShowsNothingImplicit(t *testing.T) {
	client, g := berths(t, nil, nil, laravel.Options{}, nil)
	f := newFixture(t, client, g)
	// The purser may not read the reference: the title is empty, and the
	// guest's name must not stand in for it.
	f.role("purser", map[string][]access.Action{"sailings": {access.Read}, "cabins": {access.Read}},
		map[string]access.FieldRules{"sailings": {"ref": access.FieldHidden}})
	fore := f.cabin("Fore")
	f.sailing("Ada", fore, 3, 5, "confirmed")
	_, address := f.feed(fore, "purser")
	body := client.NewBrowser().Get(path(t, address)).AssertOK().Body
	if !strings.Contains(body, "SUMMARY:Sailing\r\n") || strings.Contains(body, "Ada") {
		t.Fatalf("a hidden pattern field:\n%s", body)
	}

}

// Finding 2, continued: without a FeedTitle, a private title and private
// lane names are left out: the events say "Sailing", without LOCATION. (An
// app of its own: on PostgreSQL, tests share one database, so a test makes
// one app.)
func TestCalendarFeedShowsNoPrivateTitles(t *testing.T) {
	client2, g2 := berths(t, func(cabins, sailings *schema.Collection) {
		cabins.Fields[0] = schema.Text("name", schema.Required, schema.Private)
		sailings.Fields[0] = schema.Text("guest", schema.Required, schema.Private)
		sailings.Views = []schema.View{schema.Timeline("boards", "leaves", schema.Lanes("cabin"), schema.CalendarFeeds(schema.FeedRole("purser")))}
	}, nil, laravel.Options{}, nil)
	f2 := newFixture(t, client2, g2)
	f2.role("purser", map[string][]access.Action{"sailings": {access.Read}, "cabins": {access.Read}}, nil)
	aft := f2.cabin("Aft")
	f2.sailing("Bo", aft, 3, 5, "confirmed")
	_, lane := f2.feed(aft, "purser")
	body := client2.NewBrowser().Get(path(t, lane)).AssertOK().Body
	if !strings.Contains(body, "SUMMARY:Sailing\r\n") || !strings.Contains(body, "X-WR-CALNAME:Sailings\r\n") ||
		strings.Contains(body, "Bo") || strings.Contains(body, "Aft") || strings.Contains(body, "LOCATION") {
		t.Fatalf("private title and lane:\n%s", body)
	}
}

// Finding 3: a feed's role is looked up by name each time; one made a
// full-access role since is refused, and a role deleted takes its feeds
// with it, so one made again under its name opens no old address.
func TestCalendarFeedFollowsItsRole(t *testing.T) {
	client, g := berths(t, nil, nil, laravel.Options{}, nil)
	f := newFixture(t, client, g)
	read := map[string][]access.Action{"sailings": {access.Read}, "cabins": {access.Read}}
	f.role("purser", read, nil)
	fore := f.cabin("Fore")
	id, address := f.feed(fore, "purser")
	guest := client.NewBrowser()
	guest.Get(path(t, address)).AssertOK()

	if _, err := accounts.UpdateRole(f.ctx, f.sys, "purser", accounts.RoleInput{Label: "Purser", Super: true}); err != nil {
		t.Fatal(err)
	}
	guest.Get(path(t, address)).AssertNotFound()
	if _, err := accounts.UpdateRole(f.ctx, f.sys, "purser", accounts.RoleInput{Label: "Purser", Permissions: read}); err != nil {
		t.Fatal(err)
	}
	guest.Get(path(t, address)).AssertOK()

	if err := accounts.DeleteRole(f.ctx, f.sys, "purser"); err != nil {
		t.Fatal(err)
	}
	f.role("purser", map[string][]access.Action{access.AllCollections: {access.Read}}, nil)
	guest.Get(path(t, address)).AssertNotFound()
	versions, err := version.List(f.ctx, access.CalendarFeeds, id)
	if err != nil || len(versions) != 2 || versions[0].Op != version.Deleted || versions[0].Snapshot["name"] != "Fore" {
		t.Fatalf("versions %+v %v", versions, err)
	}
}

// stewardRules lets the steward reach the Fore cabin only.
type stewardRules struct{ access.Authorizer }

func (stewardRules) DecideRecords(_ context.Context, p access.Principal, _ access.Action, subject string) (*schema.Rule, access.Decision) {
	if subject == "cabins" && p.Role == "steward" {
		return schema.Eq("name", "Fore"), access.Allow(i18n.M("Stewards look after Fore only."))
	}
	return nil, access.Unrestricted
}

// Findings 4 and 5: a lane the person may not read is neither listed nor
// changed through calendar sync, and Activity does not name it.
func TestCalendarHiddenLanes(t *testing.T) {
	client, g := berths(t, nil, func(cfg *pannier.Config) {
		cfg.Authorization = func(roles access.Authorizer) access.Authorizer { return stewardRules{roles} }
	}, laravel.Options{}, nil)
	f := newFixture(t, client, g)
	newCalServer(t, g)
	f.role("purser", map[string][]access.Action{"sailings": {access.Read}, "cabins": {access.Read}}, nil)
	f.role("steward", map[string][]access.Action{"sailings": {access.Read}, "cabins": {access.Read}, access.Calendars: {access.Read, access.Update}}, nil)
	fore, aft := f.cabin("Fore"), f.cabin("Aft")
	foreFeed, _ := f.feed(fore, "purser")
	aftFeed, aftAddress := f.feed(aft, "purser")
	f.importOn(fore, "Seaways", "https://example.com/fore.ics")
	aftImport := f.importOn(aft, "Tides", "https://example.com/aft.ics")
	f.admin.From(f.base).Post(f.base+"/feeds/"+aftFeed+"/rotate", nil).AssertOK()

	steward := calendarBrowser(t, client, "sam@example.com", "steward")
	page := steward.Get(f.base).AssertOK().AssertPropCount("lanes", 1).AssertPropCount("feeds", 1).AssertPropCount("imports", 1).
		AssertProp("feeds.0.id", foreFeed).AssertProp("imports.0.name", "Seaways")
	if strings.Contains(page.Body, aft) || strings.Contains(page.Body, "Tides") {
		t.Fatal("the page names Aft's feed or calendar")
	}
	// Aft's feed and calendar, by ID, are not found.
	for _, req := range []func() *webtest.Response{
		func() *webtest.Response { return steward.From(f.base).Post(f.base+"/feeds/"+aftFeed+"/rotate", nil) },
		func() *webtest.Response { return steward.From(f.base).Delete(f.base + "/feeds/" + aftFeed) },
		func() *webtest.Response { return steward.From(f.base).Post(f.base+"/imports/"+aftImport+"/fetch", nil) },
		func() *webtest.Response { return steward.From(f.base).Delete(f.base + "/imports/" + aftImport) },
	} {
		req().AssertNotFound()
	}
	if got := blocksOf(t, f.ctx); len(got) != 2 {
		t.Fatalf("blocks %+v", got)
	}
	client.NewBrowser().Get(path(t, aftAddress)).AssertNotFound() // rotated by the administrator

	// Activity: Fore's feed by name, Aft's without one.
	sam, err := accounts.FindUserByEmail(f.ctx, "sam@example.com")
	if err != nil {
		t.Fatal(err)
	}
	log, err := engine.Store(g).Log(f.ctx, sam.Principal(), store.LogQuery{Limit: 50})
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]string{}
	for _, e := range log.Data {
		if e.Subject == access.CalendarFeeds || e.Subject == access.CalendarImports {
			seen[e.SubjectID+":"+string(e.Op)] += e.Title + ";"
			if hidden, _ := e.Data["hidden"].(bool); hidden != (e.Title == "") {
				t.Fatalf("an entry hidden %v with title %q", hidden, e.Title)
			}
		}
	}
	if seen[foreFeed+":create"] != "Fore;" || seen[aftFeed+":create"] != ";" || seen[aftFeed+":update"] != ";" {
		t.Fatalf("activity titles %v", seen)
	}
	for k, v := range seen {
		if strings.Contains(v, "Aft") || strings.Contains(v, "Tides") {
			t.Fatalf("activity names Aft: %s %s", k, v)
		}
	}
}

// lockedBuffer is a log written from several goroutines.
type lockedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

// Finding 6: the request log shows a feed's address without its token.
func TestCalendarFeedTokenStaysOutOfTheLog(t *testing.T) {
	var logs lockedBuffer
	logger := slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	client, g := berths(t, nil, nil, laravel.Options{Logger: logger}, nil)
	f := newFixture(t, client, g)
	f.role("purser", map[string][]access.Action{"sailings": {access.Read}, "cabins": {access.Read}}, nil)
	_, address := f.feed(f.cabin("Fore"), "purser")
	token := strings.TrimSuffix(strings.TrimPrefix(path(t, address), "/api/v1/calendars/"), ".ics")
	client.NewBrowser().Get(path(t, address)).AssertOK()
	client.NewBrowser().Get("/api/v1/calendars/" + calendar.TokenPrefix + "nothing-at-all-here.ics").AssertNotFound()
	out := logs.String()
	if !strings.Contains(out, "/api/v1/calendars/"+calendar.Redact(token)+".ics") {
		t.Fatalf("the request was not logged with the token's hint:\n%s", out)
	}
	if strings.Contains(out, token) || strings.Contains(out, "nothing-at-all-here") {
		t.Fatalf("the log holds a token:\n%s", out)
	}
}

// Finding 8: a fetch that a removal or a newer fetch overtook stores
// nothing.
func TestCalendarLateFetchStoresNothing(t *testing.T) {
	client, g := berths(t, nil, nil, laravel.Options{}, nil)
	f := newFixture(t, client, g)
	srv := newCalServer(t, g)
	svc := g.CalendarService()
	fore := f.cabin("Fore")
	id := f.importOn(fore, "Seaways", "https://example.com/c.ics")

	// Removed while its fetch waits: the fetch's blocks never land.
	arrived, release := srv.holdNext()
	done := make(chan error)
	go func() {
		_, err := svc.FetchNow(f.ctx, f.sys, "sailings", id)
		done <- err
	}()
	<-arrived
	if err := svc.RemoveImport(f.ctx, f.sys, "sailings", id); err != nil {
		t.Fatal(err)
	}
	release()
	if err := <-done; !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("the late fetch: %v", err)
	}
	if got := blocksOf(t, f.ctx); len(got) != 0 {
		t.Fatalf("a removed calendar's blocks came back: %+v", got)
	}

	// A slow fetch finishing after a newer one keeps the newer's copy.
	id = f.importOn(fore, "Tides", "https://example.com/c.ics")
	arrived, release = srv.holdNext()
	srv.body.Store(event("20271201", "20271203")) // what the slow one reads
	go func() {
		_, err := svc.FetchNow(f.ctx, f.sys, "sailings", id)
		done <- err
	}()
	<-arrived
	srv.body.Store(event("20271224", "20271226"))
	if r, err := svc.FetchNow(f.ctx, f.sys, "sailings", id); err != nil || r.Error != nil {
		t.Fatalf("the newer fetch: %+v %v", r, err)
	}
	release()
	if err := <-done; err != nil {
		t.Fatalf("the slow fetch: %v", err)
	}
	if got := blocksOf(t, f.ctx); len(got) != 1 || got[0].Start != "2027-12-24" {
		t.Fatalf("the slow fetch replaced the newer copy: %+v", got)
	}
}

// Finding 12 and gap 1: deleting a lane removes its feeds and calendars
// with their blocks in the same transaction, with versions; the calendar
// is not fetched again, and restoring the lane brings back the lane alone.
func TestCalendarLaneDeleted(t *testing.T) {
	client, g := berths(t, nil, nil, laravel.Options{}, nil)
	f := newFixture(t, client, g)
	srv := newCalServer(t, g)
	f.role("purser", map[string][]access.Action{"sailings": {access.Read}, "cabins": {access.Read}}, nil)
	fore := f.cabin("Fore")
	feedID, address := f.feed(fore, "purser")
	importID := f.importOn(fore, "Seaways", "https://example.com/c.ics")
	if len(blocksOf(t, f.ctx)) != 1 {
		t.Fatal("no blocks")
	}
	calls := srv.calls.Load()

	if err := g.System("Test").Collection("cabins").Delete(f.ctx, fore); err != nil {
		t.Fatal(err)
	}
	client.NewBrowser().Get(path(t, address)).AssertNotFound()
	if got := blocksOf(t, f.ctx); len(got) != 0 {
		t.Fatalf("blocks %+v", got)
	}
	f.admin.Get(f.base).AssertOK().AssertPropCount("feeds", 0).AssertPropCount("imports", 0)
	for subject, id := range map[string]string{access.CalendarFeeds: feedID, access.CalendarImports: importID} {
		vs, err := version.List(f.ctx, subject, id)
		if err != nil || len(vs) == 0 || vs[0].Op != version.Deleted || vs[0].ActorName != "Test" {
			t.Fatalf("%s versions %+v %v", subject, vs, err)
		}
	}
	client.Travel(time.Hour)
	if err := engine.Of(g).FetchCalendars(f.ctx); err != nil {
		t.Fatal(err)
	}
	if srv.calls.Load() != calls {
		t.Fatal("a deleted lane's calendar was fetched")
	}

	// Restored, the lane is back; its feed and calendar are not, and the
	// old address stays dead.
	if _, err := engine.Store(g).Restore(f.ctx, f.sys, "cabins", fore, 1); err != nil {
		t.Fatal(err)
	}
	f.admin.Get(f.base).AssertOK().AssertPropCount("lanes", 1).AssertPropCount("feeds", 0).AssertPropCount("imports", 0)
	client.NewBrowser().Get(path(t, address)).AssertNotFound()

	// A lane gone before a fetch stores is refused, not filled.
	if err := store.ReplaceBlocks(f.ctx, "x", "X", "sailings", "cabins", "01a00000-0000-7000-8000-000000000000", []store.Block{{Start: "2027-01-01", End: "2027-01-02"}}); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("blocks for a missing lane: %v", err)
	}
}

// Finding 14: a lane read as published (no preview) can be chosen, as the
// page lists it.
func TestCalendarPublishedLane(t *testing.T) {
	client, g := berths(t, func(cabins, _ *schema.Collection) { cabins.Drafts = true }, nil, laravel.Options{}, nil)
	f := newFixture(t, client, g)
	newCalServer(t, g)
	f.role("purser", map[string][]access.Action{"sailings": {access.Read}, "cabins": {access.Read}}, nil)
	f.role("deckhand", map[string][]access.Action{"sailings": {access.Read}, "cabins": {access.Read}, access.Calendars: {access.Read, access.Update}}, nil)
	fore := f.cabin("Fore")
	if _, err := g.System("Test").Collection("cabins").Publish(f.ctx, fore); err != nil {
		t.Fatal(err)
	}
	deckhand := calendarBrowser(t, client, "dee@example.com", "deckhand")
	deckhand.Get(f.base).AssertOK().AssertPropCount("lanes", 1).AssertProp("lanes.0.id", fore)
	deckhand.From(f.base).PostJSON(f.base+"/feeds", map[string]any{"lane": fore, "reads_as": "purser"}).AssertOK().
		AssertProp("flash.error", "")
	deckhand.From(f.base).PostJSON(f.base+"/imports", map[string]any{"lane": fore, "name": "Seaways", "url": "https://example.com/c.ics"}).AssertOK().
		AssertProp("imports.0.name", "Seaways")
}

// Finding 15: a site's availability sees every blocked range, past 5,000.
func TestCalendarBlocksAreAllRead(t *testing.T) {
	client, g := berths(t, nil, nil, laravel.Options{}, nil)
	f := newFixture(t, client, g)
	fore := f.cabin("Fore")
	var blocks []store.Block
	day := time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)
	for i := range 5001 {
		d := day.Add(time.Duration(i) * time.Hour)
		blocks = append(blocks, store.Block{Start: d.Format(time.RFC3339), End: d.Add(time.Hour).Format(time.RFC3339)})
	}
	if err := store.ReplaceBlocks(f.ctx, "many", "Many", "sailings", "cabins", fore, blocks); err != nil {
		t.Fatal(err)
	}
	got, err := g.CalendarBlocks(f.ctx, "sailings", "2029-12-31", "2031-01-01")
	if err != nil || len(got) != 5001 {
		t.Fatalf("%d blocks, %v", len(got), err)
	}
}

// Finding 16: with date-times, the timeline reads a day either side, so a
// block in the first local hours of its first day is not missed.
func TestCalendarTimelineReadsAroundItsDays(t *testing.T) {
	client, g := berths(t, func(_, sailings *schema.Collection) {
		sailings.Fields[2] = schema.DateTime("boards", schema.Required, schema.Indexed)
		sailings.Fields[3] = schema.DateTime("leaves", schema.Required, schema.Indexed)
	}, nil, laravel.Options{}, nil)
	f := newFixture(t, client, g)
	fore := f.cabin("Fore")
	// 00:15–00:45 in Amsterdam on Monday 4 January 2027 is Sunday in UTC.
	if err := store.ReplaceBlocks(f.ctx, "s", "Seaways", "sailings", "cabins", fore, []store.Block{{Start: "2027-01-03T23:15:00Z", End: "2027-01-03T23:45:00Z"}}); err != nil {
		t.Fatal(err)
	}
	f.admin.Get("/admin/collections/sailings?view=timeline&from=2027-01-04").AssertOK().
		AssertProp("list.timeline.blocks.0.start", "2027-01-03T23:15:00Z")
}

// Findings 18 and 23: a copy that cannot be stored is reported, not shown
// as current; and without the blocks' table writes are refused, not let
// through.
func TestCalendarStorageFailures(t *testing.T) {
	client, g := berths(t, nil, nil, laravel.Options{}, nil)
	f := newFixture(t, client, g)
	newCalServer(t, g)
	fore := f.cabin("Fore")
	id := f.importOn(fore, "Seaways", "https://example.com/c.ics")
	if err := lschema.Drop(f.ctx, store.BlocksTable); err != nil {
		t.Fatal(err)
	}
	r, err := g.CalendarService().FetchNow(f.ctx, f.sys, "sailings", id)
	if err != nil || r.Error == nil || *r.Error != calendar.ErrNotSaved {
		t.Fatalf("a copy not stored: %+v %v", r, err)
	}
	_, err = g.System("Test").Collection("sailings").Create(f.ctx, map[string]any{"guest": "Ada", "cabin": fore, "boards": "2028-01-01", "leaves": "2028-01-02"})
	var conflict *store.ConflictError
	if !errors.As(err, &conflict) {
		t.Fatalf("a write without the blocks' table: %v", err)
	}
}

// Finding 19: a seed does not take a calendar someone added as its own.
func TestCalendarSeedLeavesOthersCalendars(t *testing.T) {
	client, g := berths(t, nil, nil, laravel.Options{}, nil)
	f := newFixture(t, client, g)
	newCalServer(t, g)
	fore := f.cabin("Fore")
	mine := f.importOn(fore, "Moorland", "https://example.com/c.ics")
	id, created, err := g.CalendarService().SeedImport(f.ctx, f.sys, "sailings", calendar.ImportInput{Lane: fore, Name: "Moorland", URL: "/calendars/moorland.ics"}, nil)
	if err != nil || created || id != mine {
		t.Fatalf("seeded %s %v %v", id, created, err)
	}
}

// Finding 22: cancelled records do not count toward a feed's limit.
func TestCalendarFeedLimitCountsHoldingRecords(t *testing.T) {
	client, g := berths(t, nil, nil, laravel.Options{}, nil)
	f := newFixture(t, client, g)
	f.role("purser", map[string][]access.Action{"sailings": {access.Read}, "cabins": {access.Read}}, nil)
	fore := f.cabin("Fore")
	for i, guest := range []string{"Gone1", "Gone2", "Gone3"} {
		f.sailing(guest, fore, 2+i, 3+i, "cancelled")
	}
	f.sailing("Here", fore, 10, 12, "confirmed")
	was := calendar.FeedMax
	calendar.FeedMax = 2
	t.Cleanup(func() { calendar.FeedMax = was })
	_, address := f.feed(fore, "purser")
	body := client.NewBrowser().Get(path(t, address)).AssertOK().Body
	if !strings.Contains(body, "SUMMARY:SL-Here") {
		t.Fatalf("the feed:\n%s", body)
	}
}

// doctorSays runs pannier:doctor's calendar check and wants one result,
// "name: message", to contain want.
func doctorSays(t *testing.T, g *pannier.Pannier, ctx context.Context, want string) {
	t.Helper()
	var got []string
	for _, r := range g.CheckCalendars(&doctor.Env{Ctx: ctx, DB: db.From(ctx), Wait: 5 * time.Second}) {
		line := r.Name + ": " + r.Message
		if strings.Contains(line, want) {
			return
		}
		got = append(got, line)
	}
	t.Fatalf("doctor does not say %q:\n%s", want, strings.Join(got, "\n"))
}

// Gap 2: pannier:reencrypt moves imported calendars' addresses to the
// current key, and pannier:doctor reports one only an old key, or none,
// reads.
func TestCalendarAddressesUnderAnotherKey(t *testing.T) {
	otherKey := "base64:ICEiIyQlJicoKSorLC0uLzAxMjM0NTY3ODk6Ozw9Pj8="
	other, err := crypt.New(otherKey, crypt.AES256GCM)
	if err != nil {
		t.Fatal(err)
	}
	client, g := berths(t, nil, nil, laravel.Options{}, map[string]string{"APP_PREVIOUS_KEYS": otherKey})
	f := newFixture(t, client, g)
	srv := newCalServer(t, g)
	id := f.importOn(f.cabin("Fore"), "Seaways", "https://example.com/c.ics")
	seal := func(c interface{ EncryptString(string) string }) {
		if _, err := db.Table(calendar.ImportsTable).WhereEq("id", id).Update(f.ctx, db.Values{"url": c.EncryptString("https://example.com/c.ics")}); err != nil {
			t.Fatal(err)
		}
	}
	seal(other)
	doctorSays(t, g, f.ctx, "imported calendar's address needs a key of APP_PREVIOUS_KEYS: Seaways")
	client.Command("pannier:reencrypt").AssertSuccessful().AssertErrorOutputContains("Moved 1 value(s)")
	if previous, unreadable, err := calendar.KeyStates(f.ctx); err != nil || len(previous)+len(unreadable) != 0 {
		t.Fatalf("after reencrypt: %v %v %v", previous, unreadable, err)
	}
	calls := srv.calls.Load()
	if r, err := g.CalendarService().FetchNow(f.ctx, f.sys, "sailings", id); err != nil || r.Error != nil || srv.calls.Load() != calls+1 {
		t.Fatalf("a fetch after reencrypt: %+v %v", r, err)
	}

	stranger, _ := crypt.New("base64:"+strings.Repeat("A", 43)+"=", crypt.AES256GCM)
	seal(stranger)
	doctorSays(t, g, f.ctx, "imported calendar's address cannot be read with APP_KEY or APP_PREVIOUS_KEYS, so they are not fetched: Seaways")
	client.Command("pannier:reencrypt").AssertErrorOutputContains("remove those calendars on Calendar sync and add them again")
}

// Gap 4: a calendar failing for a day is reported by pannier:doctor and
// told once to the people who manage calendars, again only after it has
// recovered and failed for a day once more.
func TestCalendarFailingIsToldOnce(t *testing.T) {
	client, g := berths(t, nil, nil, laravel.Options{}, nil)
	f := newFixture(t, client, g)
	srv := newCalServer(t, g)
	// Someone who may not manage calendars is not told.
	calendarBrowser(t, client, "ed@example.com", "editor")
	id := f.importOn(f.cabin("Fore"), "Seaways", "https://example.com/c.ics")
	told := func() int {
		n, err := db.Table(notifications.Table).WhereEq("kind", notifications.CalendarFailing).Count(f.ctx)
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	fetch := func() {
		t.Helper()
		if _, err := g.CalendarService().FetchNow(f.ctx, f.sys, "sailings", id); err != nil {
			t.Fatal(err)
		}
	}

	srv.fail.Store(true)
	fetch()
	client.Travel(23 * time.Hour)
	fetch()
	if told() != 0 {
		t.Fatal("told before a day")
	}
	doctorSays(t, g, f.ctx, "every imported calendar fetches")
	client.Travel(2 * time.Hour)
	fetch()
	fetch()
	if told() != 1 {
		t.Fatalf("told %d times", told())
	}
	doctorSays(t, g, f.ctx, "calendar Seaways: has failed to fetch since")
	// Signed in again: a day has passed.
	again := client.NewBrowser()
	again.From("/admin/login").PostJSON("/admin/login", map[string]any{"email": "ada@example.com", "password": testkit.Password})
	again.Get("/admin/notifications").AssertOK().AssertProp("items.0.text", "An imported calendar has not been fetched for over a day. Its last good copy is kept; Calendar sync says which, and why.").
		AssertProp("items.0.href", "/admin/collections/sailings/calendar-sync")

	// Recovered, then failing for a day again: told again.
	srv.fail.Store(false)
	fetch()
	srv.fail.Store(true)
	fetch()
	client.Travel(25 * time.Hour)
	fetch()
	if told() != 2 {
		t.Fatalf("told %d times", told())
	}
}

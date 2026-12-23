package pannier_test

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/laraveltest"
	"go.laravel.com/webtest"

	"github.com/panniercms/pannier"
	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/internal/accounts"
	"github.com/panniercms/pannier/internal/engine"
	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/internal/testkit"
	"github.com/panniercms/pannier/internal/version"
	"github.com/panniercms/pannier/schema"
)

// Calendar sync (ADR 0050, docs/calendar-sync.md): iCal feeds of a
// timeline's records at private addresses, and calendars a lane imports,
// whose events block dates as records in the way do.

// berthsApp has cabins and their sailings on a timeline by cabin, with
// feeds and imports.
func berthsApp(t *testing.T) (*laraveltest.Client, *pannier.Pannier) {
	t.Helper()
	return testkit.NewAppWith(t, func(cfg *pannier.Config) {
		cfg.Collections = []*schema.Collection{
			{Name: "cabins", Singular: "Cabin", Fields: []*schema.Field{
				schema.Text("name", schema.Required),
			}},
			{Name: "sailings", Singular: "Sailing", Kind: schema.Data, TitleField: "guest", Fields: []*schema.Field{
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
					schema.CalendarFeeds(schema.FeedTitle("{ref}"), schema.FeedDescription("Party of {party}, {status}"), schema.FeedRole("purser")),
					schema.CalendarImports),
			}},
		}
	}, laravel.Options{}, map[string]string{"APP_URL": "https://site.example"})
}

func calendarBrowser(t *testing.T, client *laraveltest.Client, email, role string) *laraveltest.Client {
	t.Helper()
	client.Command("pannier:user " + email + " --role " + role + " --password " + testkit.Password).AssertSuccessful()
	b := client.NewBrowser()
	b.From("/admin/login").PostJSON("/admin/login", map[string]any{"email": email, "password": testkit.Password})
	b.Get("/admin/").AssertOK()
	return b
}

// path is a feed's address without its host.
func path(t *testing.T, address string) string {
	t.Helper()
	u, err := url.Parse(address)
	if err != nil || u.Host != "site.example" || !strings.HasPrefix(u.Path, "/api/v1/calendars/pannier_cal_1_") || !strings.HasSuffix(u.Path, ".ics") {
		t.Fatalf("address %q", address)
	}
	return u.Path
}

func TestCalendarFeeds(t *testing.T) {
	client, g := berthsApp(t)
	ctx := client.Context()
	// The purser reads sailings, but the party is hidden from them.
	if _, err := accounts.CreateRole(ctx, access.SystemPrincipal("Test"), accounts.RoleInput{
		Name: "purser", Label: "Purser",
		Permissions: map[string][]access.Action{"sailings": {access.Read}, "cabins": {access.Read}},
		Fields:      map[string]access.FieldRules{"sailings": {"party": access.FieldHidden}},
	}); err != nil {
		t.Fatal(err)
	}
	sys := g.System("Test")
	cabin := func(name string) string {
		r, err := sys.Collection("cabins").Create(ctx, map[string]any{"name": name})
		if err != nil {
			t.Fatal(err)
		}
		return r["id"].(string)
	}
	fore, aft := cabin("Fore"), cabin("Aft")
	day := func(n int) string { return time.Now().AddDate(0, 0, n).Format(time.DateOnly) }
	sailing := func(guest, cabin string, from, to int, status string) string {
		r, err := sys.Collection("sailings").Create(ctx, map[string]any{
			"guest": guest, "cabin": cabin, "boards": day(from), "leaves": day(to), "party": 2,
			"ref": "SL-" + guest, "email": guest + "@example.com", "status": status,
		})
		if err != nil {
			t.Fatal(err)
		}
		return r["id"].(string)
	}
	ada := sailing("Ada", fore, 3, 5, "confirmed")
	sailing("Gone", fore, 6, 8, "cancelled")
	sailing("Bo", aft, 3, 4, "confirmed")
	sailing("Old", aft, -400, -398, "confirmed") // too long ago for a feed

	admin := calendarBrowser(t, client, "ada@example.com", "admin")
	base := "/admin/collections/sailings/calendar-sync"
	admin.Get(base).AssertOK().AssertInertia("CalendarSync").AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("feedsOn", true).Equals("importsOn", true).Count("feeds", 0).
			Equals("defaultRole", "purser").Equals("can.update.allowed", true).Count("lanes", 2).Etc()
	})
	// The timeline links to it.
	admin.Get("/admin/collections/sailings?view=timeline").AssertOK().
		AssertProp("list.timeline.calendarSync", base)

	// A feed for one cabin: its address is shown once.
	page := admin.From(base).PostJSON(base+"/feeds", map[string]any{"lane": fore}).AssertOK()
	address := page.Flash[string]("calendarAddress.url")
	feedID := page.Flash[string]("calendarAddress.feed")
	admin.Get(base).AssertOK().AssertFlashMissing("calendarAddress").AssertPropMissing("address").AssertProp("feeds.0.readsAs", "purser").AssertProp("feeds.0.lane", fore)
	// One per lane.
	admin.From(base).PostJSON(base+"/feeds", map[string]any{"lane": fore}).AssertOK().AssertProp("flash.error", "This already has a feed. Rotate its address to get a new one.")

	guest := client.NewBrowser()
	res := guest.Get(path(t, address)).AssertOK()
	if res.Header.Get("Content-Type") != "text/calendar; charset=utf-8" || res.Header.Get("ETag") == "" ||
		!strings.Contains(res.Header.Get("Cache-Control"), "private") || res.Header.Get("Last-Modified") == "" {
		t.Fatalf("headers %v", res.Header)
	}
	body := res.Body
	for _, want := range []string{
		"BEGIN:VCALENDAR\r\n", "X-WR-CALNAME:Sailings: Fore\r\n",
		"UID:" + ada + "@sailings.pannier\r\n",
		"DTSTART;VALUE=DATE:" + strings.ReplaceAll(day(3), "-", "") + "\r\n",
		"DTEND;VALUE=DATE:" + strings.ReplaceAll(day(5), "-", "") + "\r\n",
		"SUMMARY:SL-Ada\r\n", "LOCATION:Fore\r\n",
		// The party is hidden from the purser: it reads empty.
		"DESCRIPTION:Party of \\, confirmed\r\n",
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("the feed lacks %q:\n%s", want, body)
		}
	}
	// Cancelled sailings, other cabins and private fields are left out.
	for _, not := range []string{"SL-Gone", "SL-Bo", "example.com", "Ada@"} {
		if strings.Contains(body, not) {
			t.Fatalf("the feed holds %q:\n%s", not, body)
		}
	}
	// Asked again with its ETag, it has not changed.
	guest.WithHeader("If-None-Match", res.Header.Get("ETag")).Get(path(t, address)).AssertNotModified()

	// The whole collection's feed holds every cabin, not what is too old.
	whole := admin.From(base).PostJSON(base+"/feeds", map[string]any{"lane": ""}).AssertOK().Flash[string]("calendarAddress.url")
	all := guest.Get(path(t, whole)).AssertOK().Body
	if !strings.Contains(all, "SUMMARY:SL-Ada") || !strings.Contains(all, "SUMMARY:SL-Bo") || strings.Contains(all, "SL-Old") || !strings.Contains(all, "LOCATION:Aft") {
		t.Fatalf("the whole feed:\n%s", all)
	}

	// Rotating gives a new address; the old one stops.
	rotated := admin.From(base).Post(base+"/feeds/"+feedID+"/rotate", nil).AssertOK().Flash[string]("calendarAddress.url")
	if rotated == address {
		t.Fatal("rotating kept the address")
	}
	guest.Get(path(t, address)).AssertNotFound()
	guest.Get(path(t, rotated)).AssertOK()
	// Revoking stops it.
	admin.From(base).Delete(base + "/feeds/" + feedID).AssertOK()
	guest.Get(path(t, rotated)).AssertNotFound()
	guest.Get("/api/v1/calendars/pannier_cal_1_nothing.ics").AssertNotFound()

	// A feed may read only as a role the person's covers, never full
	// access; each change is in the activity log.
	admin.From(base).PostJSON(base+"/feeds", map[string]any{"lane": aft, "reads_as": "admin"}).AssertStatus(http.StatusUnprocessableEntity).
		AssertJSONPath("errors.reads_as.0", "Choose a role from the list; you may not give a feed the role admin.")
	versions, err := version.List(ctx, access.CalendarFeeds, feedID)
	if err != nil || len(versions) != 3 || versions[0].Op != version.Deleted || versions[1].Changed[1] != "token" || versions[2].Snapshot["name"] != "Fore" {
		t.Fatalf("versions %+v %v", versions, err)
	}
	if strings.Contains(fmt.Sprint(versions), "pannier_cal_1_") {
		t.Fatal("a version holds a token")
	}

	// The editor (every collection) may not open it; @calendars is its own.
	editor := calendarBrowser(t, client, "ed@example.com", "editor")
	editor.Get(base).AssertForbidden()
	editor.Get("/admin/collections/sailings?view=timeline").AssertOK().AssertPropMissing("list.timeline.calendarSync")
	editor.From("/admin/collections/sailings").PostJSON(base+"/feeds", map[string]any{"lane": aft}).AssertOK().AssertProp("flash.error", "The Editor role may not update calendar sync.")
}

func TestCalendarImports(t *testing.T) {
	client, g := berthsApp(t)
	ctx := client.Context()
	var fail atomic.Bool
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if fail.Load() {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "text/calendar")
		_, _ = w.Write([]byte("BEGIN:VCALENDAR\r\nVERSION:2.0\r\n" +
			"BEGIN:VEVENT\r\nUID:x1\r\nDTSTART;VALUE=DATE:20271219\r\nDTEND;VALUE=DATE:20271221\r\nSUMMARY:Reserved\r\nEND:VEVENT\r\n" +
			"BEGIN:VEVENT\r\nUID:x2\r\nDTSTART;VALUE=DATE:20271201\r\nDTEND;VALUE=DATE:20271202\r\nRRULE:FREQ=WEEKLY\r\nEND:VEVENT\r\n" +
			"END:VCALENDAR\r\n"))
	}))
	defer srv.Close()
	g.SetCalendarClient(testkit.CalendarClient(srv))

	sys := g.System("Test")
	r, err := sys.Collection("cabins").Create(ctx, map[string]any{"name": "Fore"})
	if err != nil {
		t.Fatal(err)
	}
	fore := r["id"].(string)
	admin := calendarBrowser(t, client, "ada@example.com", "admin")
	base := "/admin/collections/sailings/calendar-sync"

	// The guard: an address that is private, or not https, is refused.
	admin.From(base).PostJSON(base+"/imports", map[string]any{"lane": fore, "name": "Local", "url": "https://127.0.0.1/c.ics"}).
		AssertStatus(http.StatusUnprocessableEntity).AssertJSONPath("errors.url.0", "This address is private or local. Calendars are fetched only from the internet.")
	admin.From(base).PostJSON(base+"/imports", map[string]any{"lane": fore, "name": "Plain", "url": "http://example.com/c.ics"}).
		AssertStatus(http.StatusUnprocessableEntity).AssertJSONPath("errors.url.0", "Use the calendar's address that starts with https:// or webcal://.")

	// Added, it is fetched at once: one range, the repeating event left
	// out and counted.
	page := admin.From(base).PostJSON(base+"/imports", map[string]any{"lane": fore, "name": "Seaways", "url": "https://example.com/cal/secret-token.ics"}).AssertOK()
	page.AssertProp("flash.status", "Seaways is added and its dates are blocked.").
		AssertProp("imports.0.events", float64(1)).AssertProp("imports.0.recurring", float64(1)).
		AssertProp("imports.0.urlMasked", "https://example.com/…").AssertPropMissing("imports.0.url")
	importID := page.Prop[string]("imports.0.id")
	copied := page.Prop[string]("imports.0.copiedAt")

	// NoOverlap refuses a sailing in the blocked dates, naming the source.
	_, err = sys.Collection("sailings").Create(ctx, map[string]any{"guest": "Ada", "cabin": fore, "boards": "2027-12-20", "leaves": "2027-12-23"})
	var invalid *store.InvalidError
	if !errors.As(err, &invalid) || fmt.Sprint(invalid.Errors.Messages("boards")) != "["+"Fore is blocked by Seaways from 2027-12-19 to 2027-12-21.]" {
		t.Fatalf("a sailing in blocked dates: %v", err)
	}
	// Up to the day it ends, and from it, the cabin is free.
	if _, err := sys.Collection("sailings").Create(ctx, map[string]any{"guest": "Bo", "cabin": fore, "boards": "2027-12-21", "leaves": "2027-12-22"}); err != nil {
		t.Fatal(err)
	}
	// The timeline shows the range.
	admin.Get("/admin/collections/sailings?view=timeline&from=2027-12-13").AssertOK().AssertInertiaMatches(func(props *webtest.JSON) {
		props.Count("list.timeline.blocks", 1).Equals("list.timeline.blocks.0.source", "Seaways").
			Equals("list.timeline.blocks.0.start", "2027-12-19").Equals("list.timeline.blocks.0.end", "2027-12-21").
			Equals("list.timeline.blocks.0.lane", fore).Etc()
	})

	// A failed fetch keeps the last good copy and says why.
	fail.Store(true)
	admin.From(base).Post(base+"/imports/"+importID+"/fetch", nil).AssertOK().
		AssertProp("flash.error", "Seaways could not be fetched. Its last good copy is kept; the page says why.").
		AssertProp("imports.0.error", "status").AssertProp("imports.0.errorDetail", "500").
		AssertProp("imports.0.copiedAt", copied).AssertProp("imports.0.events", float64(1))
	if _, err := sys.Collection("sailings").Create(ctx, map[string]any{"guest": "Cy", "cabin": fore, "boards": "2027-12-19", "leaves": "2027-12-20"}); err == nil {
		t.Fatal("the dates were freed by a failed fetch")
	}
	// The scheduled task fetches only what is due.
	if err := engine.Of(g).FetchCalendars(ctx); err != nil {
		t.Fatal(err)
	}

	// Removed, its dates are free.
	admin.From(base).Delete(base+"/imports/"+importID).AssertOK().AssertPropCount("imports", 0)
	if _, err := sys.Collection("sailings").Create(ctx, map[string]any{"guest": "Cy", "cabin": fore, "boards": "2027-12-19", "leaves": "2027-12-20"}); err != nil {
		t.Fatal(err)
	}
}

package feature_test

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"go.laravel.com/webtest"

	"github.com/panniercms/pannier"
	"github.com/panniercms/pannier/store"

	"github.com/panniercms/pannier/starters/fernhallow/content"
	"github.com/panniercms/pannier/starters/fernhallow/tests"
)

// Calendar sync (content/bookings.go, ADR 0050 phase 4): the demo's
// Riverside room imports a made-up booking site's calendar, Moorland
// Stays, whose last good copy the seed stores; its dates are blocked on
// the timeline, on the site's booking pages and for every write. Each room
// can have a private iCal feed.

// soon is n days from today, a UTC date as the booking pages and the seed
// count them.
func soon(n int) string { return time.Now().UTC().AddDate(0, 0, n).Format(time.DateOnly) }

func TestRiversideImportsACalendar(t *testing.T) {
	client := tests.Seeded(t)
	ctx := client.Context()
	sys := pannier.From(ctx).System("Feature test")
	riverside, err := sys.Collection(content.Rooms.Name).Where("slug", pannier.Eq, "riverside").First(ctx)
	if err != nil {
		t.Fatal(err)
	}
	blocks, err := pannier.From(ctx).CalendarBlocks(ctx, content.Bookings.Name, soon(0), soon(30))
	if err != nil || len(blocks) != 3 || blocks[0].Source != "Moorland Stays" || blocks[0].Lane != riverside["id"] ||
		blocks[0].Start != soon(2) || blocks[0].End != soon(5) {
		t.Fatalf("blocks %+v %v", blocks, err)
	}

	// A stay in the blocked nights is refused, naming the booking site.
	_, err = sys.Collection(content.Bookings.Name).Create(ctx, map[string]any{
		"room": riverside["id"], "check_in": soon(3), "check_out": soon(4), "guests": 2,
		"guest_name": "Ann Example", "guest_email": "ann@example.com",
	})
	var invalid *store.InvalidError
	want := fmt.Sprintf("[Riverside is blocked by Moorland Stays from %s to %s.]", soon(2), soon(5))
	if !errors.As(err, &invalid) || fmt.Sprint(invalid.Errors.Messages("check_in")) != want {
		t.Fatalf("a stay in blocked dates: %v", err)
	}
	// The booking pages do not offer Riverside for those nights.
	client.Get("/book/rooms?check_in=" + soon(3) + "&check_out=" + soon(4) + "&guests=2").AssertOK().
		AssertSee("Riverside").AssertSee("Free from " + mustDay(soon(5)))

	// The timeline shows them to the owner, with the link to Calendar sync.
	client.Command("pannier:user owner@example.com --role admin --password long-enough-password").AssertSuccessful()
	owner := client.NewBrowser()
	owner.From("/admin/login").PostJSON("/admin/login", map[string]any{"email": "owner@example.com", "password": "long-enough-password"})
	owner.Get("/admin/collections/bookings").AssertOK().AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("list.timeline.calendarSync", "/admin/collections/bookings/calendar-sync").
			Where("list.timeline.blocks", func(b []any) bool { return len(b) >= 1 }).
			Equals("list.timeline.blocks.0.source", "Moorland Stays").Etc()
	})
	owner.Get("/admin/collections/bookings/calendar-sync").AssertOK().AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("imports.0.name", "Moorland Stays").Equals("imports.0.events", float64(3)).
			Equals("imports.0.urlMasked", "http://example.com/…").Count("lanes", 6).Etc()
	})
	// The demo's sample calendar is served for production.
	res := client.Get("/calendars/moorland-stays.ics").AssertOK()
	if !strings.Contains(res.Body, "DTSTART;VALUE=DATE:"+strings.ReplaceAll(soon(2), "-", "")) {
		t.Fatalf("sample calendar:\n%s", res.Body)
	}

	// A room's feed carries its stays by reference, without the guests'
	// names or emails.
	page := owner.From("/admin/collections/bookings/calendar-sync").
		PostJSON("/admin/collections/bookings/calendar-sync/feeds", map[string]any{"lane": riverside["id"]}).AssertOK()
	address, err := url.Parse(page.Flash[string]("calendarAddress.url"))
	if err != nil {
		t.Fatal(err)
	}
	stay, err := sys.Collection(content.Bookings.Name).Where("room", pannier.Eq, riverside["id"]).
		Where("status", pannier.Eq, "confirmed").Sort("check_in").First(ctx)
	if err != nil {
		t.Fatal(err)
	}
	feed := client.NewBrowser().Get(address.Path).AssertOK().Body
	if !strings.Contains(feed, "SUMMARY:"+stay["reference"].(string)) || !strings.Contains(feed, "LOCATION:Riverside") ||
		strings.Contains(feed, stay["guest_name"].(string)) || strings.Contains(feed, "@example") {
		t.Fatalf("the feed:\n%s", feed)
	}
}

// The seed's blocked nights, the stays and the booking pages count days
// the same way when the server's zone is ahead of UTC and its date is
// already tomorrow's (the review of 2026-12-18): 20:00 UTC is 05:00 the
// next day in Tokyo.
func TestCalendarDaysAheadOfUTC(t *testing.T) {
	tokyo, err := time.LoadLocation("Asia/Tokyo")
	if err != nil {
		t.Skip(err)
	}
	was := time.Local
	time.Local = tokyo
	t.Cleanup(func() { time.Local = was })
	now := time.Now().UTC()
	evening := time.Date(now.Year(), now.Month(), now.Day(), 20, 0, 0, 0, time.UTC)
	client := tests.New(t)
	client.TravelTo(evening)
	if _, err := os.Stat("../../seed/seed.json"); err != nil {
		t.Skip("no demo content in seed/")
	}
	client.Command("pannier:seed fernhallow").AssertSuccessful()
	ctx := client.Context()
	day := func(n int) string { return evening.AddDate(0, 0, n).Format(time.DateOnly) }
	blocks, err := pannier.From(ctx).CalendarBlocks(ctx, content.Bookings.Name, day(0), day(30))
	if err != nil || len(blocks) != 3 || blocks[0].Start != day(2) || blocks[0].End != day(5) {
		t.Fatalf("blocks %+v %v", blocks, err)
	}
	client.Get("/book/rooms?check_in=" + day(3) + "&check_out=" + day(4) + "&guests=2").AssertOK().
		AssertSee("Riverside").AssertSee("Free from " + mustDay(day(5)))
}

// The 0.3 final review, medium 6: `pannier:seed fernhallow --forget` keeps
// the demo's records as the owner's own, but removes Moorland Stays, the
// demo's imported calendar, which would otherwise go on blocking
// Riverside's nights after the demo code is gone.
func TestForgettingTheSeedRemovesTheDemoCalendar(t *testing.T) {
	client := tests.Seeded(t)
	ctx := client.Context()
	client.Command("pannier:seed fernhallow --forget").AssertSuccessful().
		AssertErrorOutputContains("Removed 1 imported calendar of the fernhallow seed")
	blocks, err := pannier.From(ctx).CalendarBlocks(ctx, content.Bookings.Name, soon(0), soon(30))
	if err != nil || len(blocks) != 0 {
		t.Fatalf("blocks after --forget: %+v %v; want none", blocks, err)
	}
	// The rooms and bookings stay.
	rooms, err := pannier.From(ctx).System("Feature test").Collection(content.Rooms.Name).List(ctx)
	if err != nil || rooms.Total == 0 {
		t.Fatalf("rooms after --forget: %v %v", rooms.Total, err)
	}
}

// A dry run of --forget changes nothing: the demo calendar keeps blocking
// and the seed still tracks its records (the final recheck).
func TestForgettingTheSeedDryRunChangesNothing(t *testing.T) {
	client := tests.Seeded(t)
	ctx := client.Context()
	before, err := pannier.From(ctx).CalendarBlocks(ctx, content.Bookings.Name, soon(0), soon(30))
	if err != nil || len(before) == 0 {
		t.Fatalf("blocks before: %+v %v", before, err)
	}
	client.Command("pannier:seed fernhallow --forget --dry-run").AssertSuccessful().
		AssertErrorOutputContains("Nothing was changed")
	after, err := pannier.From(ctx).CalendarBlocks(ctx, content.Bookings.Name, soon(0), soon(30))
	if err != nil || len(after) != len(before) {
		t.Fatalf("blocks after a dry run: %d, want %d (%v)", len(after), len(before), err)
	}
	client.Command("pannier:seed fernhallow --forget").AssertSuccessful().
		AssertErrorOutputContains("Removed 1 imported calendar of the fernhallow seed")
}

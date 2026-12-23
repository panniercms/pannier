package tests

import (
	"testing"
	"time"

	"go.laravel.com/webtest"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/internal/testkit"
)

// The Today widget (ADR 0050, phase 3, note of 2026-12-15): today on a
// collection's timeline, read through the list query as its reader may.

func TestTodayWidgetShowsTheDay(t *testing.T) {
	client, g := cabinsApp(t)
	ctx := client.Context()
	// Half past eleven at night on 18 May 2027 in the server's zone, which
	// date.Now gives.
	client.TravelTo(time.Date(2027, 5, 18, 23, 30, 0, 0, time.Local))
	sys := g.System("Test")
	cabin := func(name string, position int) string {
		t.Helper()
		r, err := sys.Collection("cabins").Create(ctx, map[string]any{"name": name, "berths": 2, "position": position})
		if err != nil {
			t.Fatal(err)
		}
		return r["id"].(string)
	}
	sailing := func(guest, cabin, boards, leaves, status string) string {
		t.Helper()
		r, err := sys.Collection("sailings").Create(ctx, map[string]any{
			"guest": guest, "cabin": cabin, "boards": boards, "leaves": leaves, "party": 3, "status": status,
		})
		if err != nil {
			t.Fatal(err)
		}
		return r["id"].(string)
	}
	fore, mid, aft, stern := cabin("Fore", 1), cabin("Mid", 2), cabin("Aft", 3), cabin("Stern", 4)
	ada := sailing("Ada", aft, "2027-05-18", "2027-05-20", "confirmed")
	bea := sailing("Bea", fore, "2027-05-18", "2027-05-21", "confirmed")
	cal := sailing("Cal", mid, "2027-05-15", "2027-05-18", "confirmed")
	dee := sailing("Dee", stern, "2027-05-16", "2027-05-22", "confirmed")
	sailing("Gone", mid, "2027-05-18", "2027-05-19", "cancelled")
	sailing("Later", mid, "2027-05-19", "2027-05-23", "confirmed")
	admin := browser(t, client, "ada@example.com", "admin")

	// The sailings open in their timeline, so the built-in layout starts
	// with their day; the gallery offers it for them.
	ids, _ := widgetIDs(t, admin, "/admin/")
	if len(ids) == 0 || ids[0] != "today" || ids[1] != "continue" {
		t.Fatalf("the built-in layout: %v", ids)
	}
	if g := galleryOf(t, admin)["today"]; g == nil || g["title"] != "Today" || g["size"] != "full" {
		t.Fatalf("the gallery offers %v", g)
	}

	admin.Get("/admin/").AssertOK().AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("layout.widgets.0.id", "today-sailings").
			Equals("layout.widgets.0.settings.collection", "sailings").
			Equals("widgets.today-sailings.data.collection", "sailings").
			Equals("widgets.today-sailings.data.label", "Sailings").
			Equals("widgets.today-sailings.data.laneCollection", "cabins").
			Equals("widgets.today-sailings.data.laneLabel", "Cabin").
			Equals("widgets.today-sailings.data.day", "2027-05-18").
			Equals("widgets.today-sailings.data.from", "2027-05-17").
			Equals("widgets.today-sailings.data.dateTime", false).
			// Arriving, in the lanes' order: Fore before Aft; the
			// cancelled sailing is left out, as the agenda leaves it out.
			Equals("widgets.today-sailings.data.arriving.count", float64(2)).
			Equals("widgets.today-sailings.data.arriving.items.0.id", bea).
			Equals("widgets.today-sailings.data.arriving.items.0.title", "Bea").
			Equals("widgets.today-sailings.data.arriving.items.0.laneTitle", "Fore").
			Equals("widgets.today-sailings.data.arriving.items.0.text", "Bea · 3").
			Equals("widgets.today-sailings.data.arriving.items.1.id", ada).
			Equals("widgets.today-sailings.data.leaving.count", float64(1)).
			Equals("widgets.today-sailings.data.leaving.items.0.id", cal).
			Equals("widgets.today-sailings.data.leaving.items.0.laneTitle", "Mid").
			Equals("widgets.today-sailings.data.staying.count", float64(1)).
			Equals("widgets.today-sailings.data.staying.items.0.id", dee).
			// Mid is left this morning and the cancelled sailing does not
			// take it: it is free tonight.
			Equals("widgets.today-sailings.data.free.count", float64(1)).
			Equals("widgets.today-sailings.data.free.items.0.id", mid).
			Equals("widgets.today-sailings.data.free.items.0.title", "Mid").
			Equals("widgets.today-sailings.data.free.items.0.note", "2 berths").Etc()
	})

	// At midnight the next day begins: Ada and Bea are staying, nobody
	// leaves, and Later takes Mid.
	client.TravelTo(time.Date(2027, 5, 19, 0, 0, 0, 0, time.Local))
	admin.Get("/admin/").AssertOK().AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("widgets.today-sailings.data.day", "2027-05-19").
			Equals("widgets.today-sailings.data.arriving.count", float64(1)).
			Equals("widgets.today-sailings.data.leaving.count", float64(0)).
			Count("widgets.today-sailings.data.leaving.items", 0).
			Equals("widgets.today-sailings.data.staying.count", float64(3)).
			Equals("widgets.today-sailings.data.free.count", float64(0)).Etc()
	})

	// Only a collection with a timeline can be chosen.
	admin.PutJSON("/admin/dashboard", layout(placed("today-1", "today", "full", map[string]any{"collection": "cabins"}))).
		AssertInvalid("widgets.0.settings.collection")
	admin.PutJSON("/admin/dashboard", layout(placed("today-1", "today", "small", map[string]any{"collection": "sailings"}))).
		AssertInvalid("widgets.0.size")
}

// The widget reads as its reader may: nothing for someone who may not read
// the collection, and only their own records under an own grant.
func TestTodayWidgetKeepsPermissions(t *testing.T) {
	client, g := cabinsApp(t)
	ctx := client.Context()
	client.TravelTo(time.Date(2027, 5, 18, 9, 0, 0, 0, time.Local))
	makeRole(t, client, "steward", "Steward", map[string][]access.Action{
		"sailings": {access.Own(access.Read)}, "cabins": {access.Read},
	})
	makeRole(t, client, "purser", "Purser", map[string][]access.Action{"cabins": {access.Read}})
	mary := makeUser(t, client, "mary@example.com", "Mary", "steward")
	makeUser(t, client, "pat@example.com", "Pat", "purser")
	sys := g.System("Test")
	c, err := sys.Collection("cabins").Create(ctx, map[string]any{"name": "Fore", "berths": 2})
	if err != nil {
		t.Fatal(err)
	}
	mine, err := sys.Collection("sailings").Create(ctx, map[string]any{
		"guest": "Mine", "cabin": c["id"], "boards": "2027-05-18", "leaves": "2027-05-20",
	}, store.CreateOptions{Owner: mary.ID})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := sys.Collection("sailings").Create(ctx, map[string]any{
		"guest": "Theirs", "cabin": c["id"], "boards": "2027-05-16", "leaves": "2027-05-18",
	}); err != nil {
		t.Fatal(err)
	}

	testkit.SignIn(client, "mary@example.com", testkit.Password)
	client.Get("/admin/").AssertOK().AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("layout.widgets.0.widget", "today").
			Equals("widgets.today-sailings.data.arriving.count", float64(1)).
			Equals("widgets.today-sailings.data.arriving.items.0.id", mine["id"]).
			Equals("widgets.today-sailings.data.leaving.count", float64(0)).Etc()
	})
	client.Post("/admin/logout", nil)

	// The purser may not read the sailings: no widget, none offered, and
	// a layout that holds it is refused as if it did not exist.
	testkit.SignIn(client, "pat@example.com", testkit.Password)
	ids, _ := widgetIDs(t, client, "/admin/")
	if len(ids) == 0 || ids[0] == "today" {
		t.Errorf("the purser sees %v", ids)
	}
	if galleryOf(t, client)["today"] != nil {
		t.Error("the purser is offered the Today widget")
	}
	client.PutJSON("/admin/dashboard", layout(placed("today-1", "today", "full", map[string]any{"collection": "sailings"}))).
		AssertInvalid("widgets.0.settings.collection")
}

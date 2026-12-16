package feature_test

import (
	"testing"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/webtest"

	"github.com/panniercms/pannier"

	"github.com/panniercms/pannier/starters/fernhallow/content"
	"github.com/panniercms/pannier/starters/fernhallow/tests"
)

// Home opens on today (ADR 0050 phase 3, note of 2026-12-15): the
// bookings open on their timeline, so the built-in dashboard starts with
// their Today widget, who arrives, leaves and stays, and the rooms free
// tonight.

func TestHomeOpensOnToday(t *testing.T) {
	client := tests.Seeded(t)
	ctx := client.Context()
	client.Freeze()
	today := date.Now(ctx).Format(time.DateOnly)
	frontDesk(t, client)
	client.Command("pannier:user desk@example.com --role front-desk --password long-enough-password").AssertSuccessful()
	desk := client.NewBrowser()
	desk.From("/admin/login").PostJSON("/admin/login", map[string]any{"email": "desk@example.com", "password": "long-enough-password"})

	var free []any
	var arriving, freeCount float64
	desk.Get("/admin/").AssertOK().AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("layout.widgets.0.widget", "today").
			Equals("layout.widgets.0.settings.collection", content.Bookings.Name).
			Equals("layout.widgets.1.widget", "continue").
			Equals("widgets.today-bookings.data.label", "Bookings").
			Equals("widgets.today-bookings.data.laneLabel", "Room").
			Equals("widgets.today-bookings.data.day", today).
			// The seed has a guest in Orchard since yesterday.
			Where("widgets.today-bookings.data.staying.count", func(n float64) bool { return n >= 1 }).
			Where("widgets.today-bookings.data.arriving.count", func(n float64) bool { arriving = n; return true }).
			Where("widgets.today-bookings.data.free.count", func(n float64) bool { freeCount = n; return n >= 1 }).
			Where("widgets.today-bookings.data.free.items", func(items []any) bool { free = items; return len(items) > 0 }).Etc()
	})
	if len(free) == 0 {
		t.Fatal("no room is free tonight")
	}

	// A guest arriving today in a free room is listed under Arriving, with
	// the bar's text, and the room is no longer free.
	room := free[0].(map[string]any)
	tomorrow := date.Now(ctx).AddDate(0, 0, 1).Format(time.DateOnly)
	b, err := pannier.From(ctx).System("Feature test").Collection(content.Bookings.Name).Create(ctx, map[string]any{
		"room": room["id"], "check_in": today, "check_out": tomorrow, "guests": 1,
		"guest_name": "Ada Lovelace", "guest_email": "ada@example.com",
	})
	if err != nil {
		t.Fatal(err)
	}
	desk.Get("/admin/").AssertOK().AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("widgets.today-bookings.data.arriving.count", arriving+1).
			Equals("widgets.today-bookings.data.free.count", freeCount-1).
			Where("widgets.today-bookings.data.arriving.items", func(items []any) bool {
				for _, it := range items {
					it := it.(map[string]any)
					if it["id"] == b["id"] {
						return it["title"] == "Ada Lovelace" && it["code"] == b["reference"] && it["laneTitle"] == room["title"] && it["text"] == "Ada Lovelace · 1"
					}
				}
				return false
			}).Etc()
	})
}

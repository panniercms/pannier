package feature_test

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"go.laravel.com/webtest"

	"github.com/panniercms/pannier"

	"github.com/panniercms/pannier/starters/fernhallow/content"
	"github.com/panniercms/pannier/starters/fernhallow/tests"
)

// The bookings calendar (content/bookings.go, ADR 0050 phase 3): the
// front desk opens Bookings on the timeline, rooms down the side in their
// order with how many each sleeps, a bar per stay coloured by its status,
// and moves a stay as an ordinary update, which NoOverlap may refuse.

func TestBookingsOpenOnTheTimeline(t *testing.T) {
	client := tests.Seeded(t)
	ctx := client.Context()
	frontDesk(t, client)
	client.Command("pannier:user desk@example.com --role front-desk --password long-enough-password").AssertSuccessful()
	desk := client.NewBrowser()
	desk.From("/admin/login").PostJSON("/admin/login", map[string]any{"email": "desk@example.com", "password": "long-enough-password"})

	rooms, err := pannier.From(ctx).System("Feature test").Collection(content.Rooms.Name).Sort("position").List(ctx)
	if err != nil || len(rooms.Items) < 2 {
		t.Fatalf("rooms: %v %v", rooms, err)
	}
	monday := time.Now()
	monday = monday.AddDate(0, 0, -((int(monday.Weekday()) + 6) % 7))
	desk.Get("/admin/collections/bookings").AssertOK().AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("collection.defaultView", "timeline").Equals("list.view", "timeline").
			Equals("list.timeline.from", monday.Format(time.DateOnly)).
			Equals("list.timeline.lanes.0.id", rooms.Items[0]["id"]).
			Equals("list.timeline.lanes.0.note", fmt.Sprint("Sleeps ", rooms.Items[0]["sleeps"])).
			Equals("list.timeline.canMove", true).
			Where("list.timeline.bars", func(bars []any) bool { return len(bars) > 0 }).
			Equals("collection.fields.5.tones.checked_in", "strong").
			Equals("collection.fields.5.tones.cancelled", "danger").Etc()
	})

	// A stay moved on to another's nights is refused by NoOverlap, with
	// its message on the arrival date; moved to free nights it is saved.
	first := bookingWith(t, client, "confirmed")
	other, err := pannier.From(ctx).System("Feature test").Collection(content.Bookings.Name).
		Where("status", pannier.Eq, "confirmed").Where("room", pannier.Ne, first["room"]).Sort("reference").First(ctx)
	if err != nil {
		t.Fatal(err)
	}
	desk.PostJSON("/admin/collections/bookings/"+first["id"].(string)+"/timeline", map[string]any{
		"start": other["check_in"], "end": other["check_out"], "lane": other["room"],
	}).AssertStatus(422).AssertJSONPathWhere("errors.check_in.0", func(s string) bool {
		return strings.Contains(s, "already taken") && strings.Contains(s, other["guest_name"].(string))
	})
	desk.PostJSON("/admin/collections/bookings/"+first["id"].(string)+"/timeline", map[string]any{
		"start": "2031-01-05", "end": "2031-01-07",
	}).AssertOK()
}

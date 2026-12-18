package content

import (
	"context"
	"fmt"
	"time"

	"go.laravel.com/db"

	"github.com/panniercms/pannier"
	"github.com/panniercms/pannier/audit"
	"github.com/panniercms/pannier/schema"
	"github.com/panniercms/pannier/store"
	"github.com/panniercms/pannier/version"
)

// Rooms and their reservations show what an application keeps besides
// content (ADR 0050, docs/applications.md): reservations are a data
// collection, with no drafts or publishing, a history that keeps who
// changed which fields and when but not the guests' details, a reference
// from a sequence, and rules checked in each write's transaction.

// Rooms are what guests reserve.
var Rooms = &schema.Collection{
	Name:     "rooms",
	Icon:     "house",
	Singular: "Room",
	Group:    "Bookings",
	Fields: []*schema.Field{
		schema.Text("name", schema.Required, schema.Max(100)),
		schema.Integer("sleeps", schema.Required, schema.Help("How many guests the room takes.")),
	},
}

// Reservations are stays in a room. NoOverlap refuses a second stay in a
// room on the same nights (a cancelled one does not count), and a check in
// Go that the guests fit the room. Besides the table, the admin shows them
// on a timeline by room.
var Reservations = &schema.Collection{
	Name:       "reservations",
	Icon:       "calendar-days",
	Singular:   "Reservation",
	Group:      "Bookings",
	Kind:       schema.Data,
	TitleField: "reference",
	Fields: []*schema.Field{
		schema.Sequence("reference", "RS-{yyyy}-{n:4}"),
		schema.Relation("room", "rooms", schema.Required),
		schema.Date("check_in", schema.Required, schema.Indexed, schema.Half),
		schema.Date("check_out", schema.Required, schema.Indexed, schema.Half),
		schema.Integer("guests", schema.Required, schema.Half),
		// Worked out by the "reservation nights" hook (ReservationHooks):
		// the admin shows it as a value, and nobody types it.
		schema.Integer("nights", schema.Half, schema.SetByCode, schema.Help("From the check-in and check-out dates.")),
		schema.Select("status", []string{"held", "confirmed", "cancelled"}, schema.Default("held"), schema.Required, schema.Half,
			schema.OptionTones(map[string]schema.Tone{"held": schema.ToneWarning, "confirmed": schema.ToneSuccess, "cancelled": schema.ToneDanger})),
		schema.Text("guest_name", schema.Required, schema.Max(120)),
		schema.Email("guest_email", schema.Required, schema.Private),
	},
	Columns: []string{"room", "check_in", "check_out", "status"},
	Rules: []schema.WriteRule{
		schema.NoOverlap("room", "check_in", "check_out", schema.Unless(schema.Eq("status", "cancelled"))),
		schema.CheckFunc("guests fit the room", guestsFit),
	},
	// The timeline (ADR 0050, section 4): rooms down the side, a bar per
	// stay. The table stays the default view here. Calendar sync gives
	// each room an iCal feed and lets it import a booking site's
	// calendar, whose dates NoOverlap refuses.
	Views: []schema.View{
		schema.Timeline("check_in", "check_out", schema.Lanes("room"), schema.LaneNote("Sleeps {sleeps}"),
			schema.BarText("{guest_name} · {guests}"), schema.ToneBy("status"),
			schema.CalendarFeeds(schema.FeedTitle("{reference}"), schema.FeedDescription("{guests} guests")),
			schema.CalendarImports),
	},
}

// ReservationHooks fill in a reservation's nights from its dates on every
// write that sets them (schema.SetByCode keeps people from typing them).
var ReservationHooks = []pannier.Hook{{
	Name:        "reservation nights",
	Collection:  Reservations.Name,
	Ops:         []version.Op{version.Created, version.Updated},
	BeforeWrite: fillNights,
}}

// fillNights sets nights to the days from check-in to check-out, from the
// write's values over the record as it was.
func fillNights(_ context.Context, e *store.Event) error {
	day := func(name string) (time.Time, bool) {
		v, ok := e.Values[name]
		if !ok && e.Previous != nil {
			v = e.Previous[name]
		}
		t, err := time.Parse(time.DateOnly, fmt.Sprint(v))
		return t, err == nil
	}
	in, okIn := day("check_in")
	out, okOut := day("check_out")
	if okIn && okOut && out.After(in) {
		e.Values["nights"] = int64(out.Sub(in).Hours() / 24)
	}
	return nil
}

// guestsFit refuses more guests than the room sleeps. It reads the room in
// the write's transaction.
func guestsFit(ctx context.Context, row schema.Row) error {
	guests, _ := row.Values["guests"].(int64)
	var rooms []struct {
		Name   string `db:"name"`
		Sleeps int64  `db:"sleeps"`
	}
	if err := db.Table(Rooms.Name).Select("name", "sleeps").WhereEq("id", row.Values["room"]).GetInto(ctx, &rooms); err != nil {
		return err
	}
	if len(rooms) == 1 && guests > rooms[0].Sleeps {
		return store.Invalid("guests", fmt.Sprintf("%s sleeps %d.", rooms[0].Name, rooms[0].Sleeps))
	}
	return nil
}

// ReservationActions are the reservations' record actions (ADR 0050,
// section 3): Confirm, the main button while a reservation is held, also
// for a selection; and Cancel, which asks first, with a reason.
// Roles grant each as "@actions/<ID>"; their writes go through the
// person's own permissions and the rules above.
var ReservationActions = []pannier.Action{
	{
		ID: "app.confirm", Collection: Reservations.Name, Label: "Confirm", Icon: "check",
		Tone: pannier.ActionPrimary, Bulk: true, Done: "Reservation confirmed",
		When: func(_ context.Context, _ *pannier.Content, rec store.Record) bool { return rec["status"] == "held" },
		Run: func(ctx context.Context, c *pannier.Content, rec store.Record, _ pannier.ActionInput) (pannier.ActionResult, error) {
			_, err := c.Collection(Reservations.Name).Update(ctx, rec["id"].(string), map[string]any{"status": "confirmed"})
			return pannier.ActionResult{}, err
		},
	},
	{
		ID: "app.cancel", Collection: Reservations.Name, Label: "Cancel reservation…", Icon: "circle-x",
		Tone:    pannier.ActionDanger,
		Confirm: "Cancel {reference} for {guest_name} in {room.name}? The room is free again for those nights.",
		Fields:  []*schema.Field{schema.LongText("reason", schema.Required, schema.Max(300), schema.Help("Kept in the reservation's history."))},
		Done:    "Reservation cancelled",
		When: func(_ context.Context, _ *pannier.Content, rec store.Record) bool {
			return rec["status"] != "cancelled"
		},
		Run: func(ctx context.Context, c *pannier.Content, rec store.Record, in pannier.ActionInput) (pannier.ActionResult, error) {
			if reason := in.String("reason"); reason != "" {
				// The reason goes with the change, as its note.
				o, _ := audit.OriginOf(ctx)
				o.Note = reason
				ctx = audit.WithOrigin(ctx, o)
			}
			_, err := c.Collection(Reservations.Name).Update(ctx, rec["id"].(string), map[string]any{"status": "cancelled"})
			return pannier.ActionResult{}, err
		},
	},
}

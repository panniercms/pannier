package content

import (
	"context"
	"errors"
	"fmt"
	"math/big"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/panniercms/pannier"
	"github.com/panniercms/pannier/audit"
	"github.com/panniercms/pannier/schema"
	"github.com/panniercms/pannier/seo"
	"github.com/panniercms/pannier/store"
	"github.com/panniercms/pannier/version"
)

// Rooms are what guests book. Each has a page at /rooms/{slug}, with drafts
// so an editor can rework a room before the site shows the change.
var Rooms = &schema.Collection{
	Name:     "rooms",
	Icon:     "bed-double",
	Singular: "Room",
	Drafts:   true,
	Fields: []*schema.Field{
		schema.Text("name", schema.Required, schema.Max(80)),
		schema.Slug("slug", "name", schema.Unique, schema.Help("Used in the room's address. Leave empty to make one from the name.")),
		schema.Text("summary", schema.Required, schema.Max(200), schema.Help("A line in the list of rooms and on the booking pages.")),
		schema.RichText("description", schema.Help("The room's page, under its photographs.")),
		schema.Media("photo", schema.Required, schema.Accept("image/*"), schema.UploadFolder("Rooms"),
			schema.Help("The room's picture in lists, on the booking pages and at the top of its page.")),
		schema.Group("gallery", []*schema.Field{
			schema.Media("image", schema.Required, schema.Accept("image/*"), schema.UploadFolder("Rooms")),
		}, schema.Label("More photographs"), schema.MaxItems(8), schema.Help("Shown under the first on the room's page.")),
		schema.Integer("sleeps", schema.Required, schema.Sidebar, schema.Help("How many guests the room takes. A booking for more is refused.")),
		schema.Text("beds", schema.Max(80), schema.Sidebar, schema.Help("Such as “King and a single”.")),
		schema.Decimal("nightly_rate", 2, schema.Required, schema.Label("Nightly rate (£)"), schema.Sidebar,
			schema.Help("The price of a night, breakfast included. A booking's total is the rate times the nights.")),
		schema.LongText("features", schema.Max(400), schema.Help("One per line, shown as small tags, such as “Step-free” or “Own terrace”.")),
		schema.Integer("position", schema.Sidebar, schema.Help("Lists show rooms from the lowest number up.")),
	},
	Columns: []string{"sleeps", "nightly_rate", "position"},
	SEO:     &schema.SEO{Description: "summary", Image: "photo", Type: seo.TypeWebPage},
}

// Statuses are a booking's states. Phase 1 takes no payment, so a booking
// from the site is confirmed at once; holds and payments come with ADR 0050's
// phase 4.
var Statuses = []string{"confirmed", "checked_in", "checked_out", "cancelled"}

// StatusTones colour the statuses wherever the admin shows them: in the
// table, on the timeline's bars and in its legend.
var StatusTones = map[string]schema.Tone{
	"confirmed":   schema.ToneSuccess,
	"checked_in":  schema.ToneStrong,
	"checked_out": schema.ToneNeutral,
	"cancelled":   schema.ToneDanger,
}

// Bookings are stays in a room. They are data, not content: no drafts and
// no publishing, and a history that keeps who changed which fields and when,
// but not the guests' details (schema.ChangesOnly, the default for data).
//
// NoOverlap refuses a second stay in a room on the same nights, unless one
// of them is cancelled; the "stay fits the room" check refuses more guests
// than the room sleeps and a total that is not the room's rate times the
// nights. The status is set by the actions only (schema.SetByActions), so
// a role that may edit bookings but not run Cancel booking cannot cancel
// one by editing, and only Cancel booking cancels. The "booking total" hook
// (Hooks) fills the total in, and schema.SetByCode keeps it that way: the
// admin shows it as a value, and neither an editor, the API nor an agent
// may type one.
//
// Owners think in guests ("the Whitlocks arrive today"), so a booking goes by
// its guest's name; the reference is a chip beside it and a column of the
// table.
var Bookings = &schema.Collection{
	Name:       "bookings",
	Icon:       "calendar-days",
	Singular:   "Booking",
	Kind:       schema.Data,
	History:    schema.ChangesOnly,
	TitleField: "guest_name",
	Fields: []*schema.Field{
		schema.Sequence("reference", "BK-{yyyy}-{n:4}"),
		schema.Relation("room", Rooms.Name, schema.Required),
		schema.Date("check_in", schema.Required, schema.Indexed, schema.Half),
		schema.Date("check_out", schema.Required, schema.Indexed, schema.Half),
		schema.Integer("guests", schema.Required, schema.Half),
		// The actions (actions.go) change the status, not the form: the
		// editor shows it as a badge, and a new booking is confirmed.
		schema.Select("status", Statuses, schema.Default("confirmed"), schema.Required, schema.Half,
			schema.OptionTones(StatusTones), schema.SetByActions),
		schema.Text("guest_name", schema.Required, schema.Max(120), schema.Section("Guest")),
		schema.Email("guest_email", schema.Required, schema.Private, schema.Section("Guest"),
			schema.Help("Private: only people whose role may see private details can read it.")),
		schema.LongText("arrival_note", schema.Max(600), schema.Section("Guest"), schema.Help("What the guest wrote about their arrival.")),
		schema.Decimal("total", 2, schema.Label("Total (£)"), schema.Sidebar, schema.SetByCode,
			schema.Help("The room's nightly rate times the nights, worked out again when the room or the dates change.")),
	},
	Columns: []string{"reference", "room", "check_in", "check_out", "status", "total"},
	Rules: []schema.WriteRule{
		// First, so a cancelled booking brought back by hand hears why
		// rather than whose stay it now overlaps.
		schema.CheckFunc("cancelled by Cancel booking only", cancelledByAction),
		schema.NoOverlap("room", "check_in", "check_out", schema.Unless(schema.Eq("status", "cancelled"))),
		schema.CheckFunc("stay fits the room", stayFits),
	},
	// The bookings calendar (ADR 0050, section 4): the rooms down the side
	// in their order, two weeks across, a bar per stay in its status's
	// colour. It is the page the front desk opens; the table is one click
	// away.
	//
	// Calendar sync (ADR 0050, phase 4): each room, and the house as a
	// whole, can have a private iCal feed for a calendar app or a booking
	// site, whose events carry the reference and the number of guests,
	// never the guest's name or email; and each room can import a booking
	// site's calendar, whose dates NoOverlap then refuses like a stay.
	Views: []schema.View{
		schema.Timeline("check_in", "check_out",
			schema.Lanes("room"), schema.LaneSort("position"), schema.LaneNote("Sleeps {sleeps}"),
			schema.BarText("{guest_name} · {guests}"), schema.ToneBy("status"),
			schema.CalendarFeeds(schema.FeedTitle("{reference}"), schema.FeedDescription("{guests} guests")),
			schema.CalendarImports),
	},
	DefaultView: schema.TimelineView,
}

// Hooks are Fernhallow's own hooks (docs/hooks.md in Pannier's repository).
var Hooks = []pannier.Hook{{
	Name:        "booking total",
	Collection:  Bookings.Name,
	Ops:         []version.Op{version.Created, version.Updated},
	BeforeWrite: fillTotal,
}}

// fillTotal sets a booking's total to the room's rate times the nights, on
// a create and whenever the room or the dates change, so an old booking
// keeps the price it was made at when the rates change.
func fillTotal(ctx context.Context, e *store.Event) error {
	v := e.Values
	if e.Op == version.Updated && !anyOf(v, "room", "check_in", "check_out") {
		return nil
	}
	stay, err := stayOf(ctx, e, v)
	if err != nil || stay.Room == nil {
		return err // a missing room is the database checks' to refuse
	}
	if stay.Nights > 0 {
		v["total"] = stay.Total()
	}
	return nil
}

// anyOf reports whether values names one of the fields.
func anyOf(values schema.Values, names ...string) bool {
	return slices.ContainsFunc(names, func(n string) bool { _, ok := values[n]; return ok })
}

// stayFits is the "stay fits the room" rule: the guests fit the room, and
// the total is the room's rate times the nights. It runs in the write's
// transaction, after NoOverlap, for every caller: the site, the admin and
// the API.
func stayFits(ctx context.Context, row schema.Row) error {
	room, err := RoomOf(ctx, fmt.Sprint(row.Values["room"]))
	if err != nil || room == nil {
		return err
	}
	if guests := toInt(row.Values["guests"]); guests < 1 {
		return store.Invalid("guests", "A booking is for one guest or more.")
	} else if guests > room.Sleeps {
		return store.Invalid("guests", fmt.Sprintf("%s sleeps %d.", room.Name, room.Sleeps))
	}
	if row.Mode == schema.Update && !slices.ContainsFunc([]string{"room", "check_in", "check_out", "total"}, func(n string) bool { return slices.Contains(row.Changed, n) }) {
		return nil
	}
	nights := Nights(ToDate(row.Values["check_in"]), ToDate(row.Values["check_out"]))
	if nights < 1 {
		return nil // NoOverlap refuses a range that ends before it starts
	}
	want := Stay{Room: room, Nights: nights}.Total()
	if got := Money(row.Values["total"]); got != want {
		return store.Invalid("total", fmt.Sprintf("The total for %d nights at £%s is £%s.", nights, room.Rate, want))
	}
	return nil
}

// cancelledByAction refuses a change of a booking's status to or from
// cancelled unless the Cancel booking action makes it, whoever runs it,
// or the application's own code, the seed or a command does. Another
// action may not cancel or bring back a booking, so the grant on Cancel
// booking decides who may cancel, and a cancelled booking is not brought
// back over another guest's stay. Editing the status in the admin, through
// the API or by an agent is refused before this rule, by SetByActions; it
// stays here too, so the rule holds on its own.
func cancelledByAction(ctx context.Context, row schema.Row) error {
	before, _ := row.Previous["status"].(string)
	after, _ := row.Values["status"].(string)
	if before == after || (before != "cancelled" && after != "cancelled") {
		return nil
	}
	o, _ := audit.OriginOf(ctx)
	switch o.Via {
	case audit.Admin, audit.API, audit.Agent:
		// A person editing the booking.
	case audit.Action:
		if o.ActionID == CancelBooking && after == "cancelled" {
			return nil
		}
	default:
		return nil // the application's own code, the seed or a command
	}
	if after == "cancelled" {
		return store.Invalid("status", "Use Cancel booking to cancel a booking: it frees the room and records why.")
	}
	return store.Invalid("status", "A cancelled booking stays cancelled. Make a new booking for the guest instead.")
}

// RoomRate is what the booking rules and pages need of a room: its name, who
// it sleeps and its nightly rate.
type RoomRate struct {
	ID, Name, Slug string
	Sleeps         int
	// Rate is the nightly rate as written, such as "145.00".
	Rate string
}

// RoomOf reads a published room, or nil when there is none with that ID.
// In a hook or rule its query joins the write's transaction.
func RoomOf(ctx context.Context, id string) (*RoomRate, error) {
	if id == "" || id == "<nil>" {
		return nil, nil
	}
	rec, err := pannier.From(ctx).System("Bookings").Collection(Rooms.Name).
		Fields("id", "name", "slug", "sleeps", "nightly_rate").Get(ctx, id)
	if errors.Is(err, store.ErrNotFound) {
		return nil, nil
	} else if err != nil {
		return nil, err
	}
	return &RoomRate{ID: id, Name: fmt.Sprint(rec["name"]), Slug: fmt.Sprint(rec["slug"]), Sleeps: toInt(rec["sleeps"]), Rate: Money(rec["nightly_rate"])}, nil
}

// Stay is a room for some nights.
type Stay struct {
	Room   *RoomRate
	Nights int
}

// Total is the rate times the nights, with two decimals.
func (s Stay) Total() string {
	if s.Room == nil {
		return ""
	}
	r, ok := new(big.Rat).SetString(s.Room.Rate)
	if !ok {
		return ""
	}
	return r.Mul(r, big.NewRat(int64(s.Nights), 1)).FloatString(2)
}

// stayOf reads the room and nights of a write: the values it changes over
// the record as it was.
func stayOf(ctx context.Context, e *store.Event, v schema.Values) (Stay, error) {
	get := func(name string) any {
		if x, ok := v[name]; ok {
			return x
		}
		return e.Previous[name]
	}
	room, err := RoomOf(ctx, idOf(get("room")))
	if err != nil {
		return Stay{}, err
	}
	return Stay{Room: room, Nights: Nights(ToDate(get("check_in")), ToDate(get("check_out")))}, nil
}

// idOf reads a relation's value: an ID, or an expanded record.
func idOf(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case map[string]any:
		id, _ := x["id"].(string)
		return id
	}
	return fmt.Sprint(v)
}

// Nights counts the nights between two dates, or 0.
func Nights(in, out time.Time) int {
	if in.IsZero() || out.IsZero() || !out.After(in) {
		return 0
	}
	return int(out.Sub(in).Hours()+12) / 24
}

// ToDate reads a date field's value: "2026-05-12", or a time.
func ToDate(v any) time.Time {
	switch x := v.(type) {
	case time.Time:
		return time.Date(x.Year(), x.Month(), x.Day(), 0, 0, 0, 0, time.UTC)
	case *time.Time:
		if x != nil {
			return ToDate(*x)
		}
	case string:
		if len(x) >= 10 {
			if t, err := time.Parse(time.DateOnly, x[:10]); err == nil {
				return t
			}
		}
	}
	return time.Time{}
}

// Money writes a decimal value with two places: "145.00", or "" for none.
func Money(v any) string {
	var s string
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		s = x
	case *big.Rat:
		return x.FloatString(2)
	case float64:
		s = strconv.FormatFloat(x, 'f', -1, 64)
	default:
		s = fmt.Sprint(x)
	}
	r, ok := new(big.Rat).SetString(strings.TrimSpace(s))
	if !ok {
		return ""
	}
	return r.FloatString(2)
}

// toInt reads an integer field, which the store gives as a number of one
// type or another.
func toInt(v any) int {
	switch x := v.(type) {
	case int:
		return x
	case int64:
		return int(x)
	case float64:
		return int(x)
	case *int64:
		if x != nil {
			return int(*x)
		}
	case string:
		n, _ := strconv.Atoi(x)
		return n
	}
	return 0
}

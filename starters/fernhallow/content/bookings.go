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
		schema.Text("summary", schema.Required, schema.Max(200), schema.Localized, schema.Help("A line in the list of rooms and on the booking pages.")),
		schema.RichText("description", schema.Localized, schema.Help("The room's page, under its photographs.")),
		schema.Media("photo", schema.Required, schema.Accept("image/*"), schema.UploadFolder("Rooms"),
			schema.Help("The room's picture in lists, on the booking pages and at the top of its page.")),
		schema.Group("gallery", []*schema.Field{
			schema.Media("image", schema.Required, schema.Accept("image/*"), schema.UploadFolder("Rooms")),
		}, schema.Label("More photographs"), schema.MaxItems(8), schema.Help("Shown under the first on the room's page.")),
		schema.Integer("sleeps", schema.Required, schema.Sidebar, schema.Help("How many guests the room takes. A booking for more is refused.")),
		schema.Text("beds", schema.Max(80), schema.Localized, schema.Sidebar, schema.Help("Such as “King and a single”.")),
		schema.Decimal("nightly_rate", 2, schema.Required, schema.Label("Nightly rate (£)"), schema.Sidebar,
			schema.Help("The price of a night, breakfast included. A booking's total is the rate times the nights.")),
		schema.Color("colour", schema.Default("#22382c"), schema.Sidebar, schema.Help("The room's own colour on the site: a line under its photograph and its page's accents. The demo takes it from the blanket on the bed.")),
		schema.LongText("features", schema.Max(400), schema.Localized, schema.Help("One per line, shown as small tags, such as “Step-free” or “Own terrace”.")),
		schema.Integer("position", schema.Sidebar, schema.Help("Lists show rooms from the lowest number up.")),
	},
	Columns: []string{"sleeps", "nightly_rate", "position"},
	SEO:     &schema.SEO{Description: "summary", Image: "photo", Type: seo.TypeWebPage},
}

// Statuses are a booking's states. A booking from the site starts held:
// the room is the guest's while they pay the deposit, for
// BookingPayments.HoldFor (holds.go).
// Paid, it is confirmed; not paid in time, or given up by the guest, it is
// released and the room is free again. A booking made in the admin is
// confirmed at once. Then the actions move it on (actions.go).
var Statuses = []string{"held", "confirmed", "checked_in", "checked_out", "cancelled", "released"}

// StatusTones colour the statuses wherever the admin shows them: in the
// table, on the timeline's bars and in its legend.
var StatusTones = map[string]schema.Tone{
	"held":        schema.ToneWarning,
	"confirmed":   schema.ToneSuccess,
	"checked_in":  schema.ToneStrong,
	"checked_out": schema.ToneNeutral,
	"cancelled":   schema.ToneDanger,
	"released":    schema.ToneNeutral,
}

// Free are the statuses of a booking that does not hold its room: NoOverlap
// leaves them out, and so do the booking pages' free nights.
var Free = []string{"cancelled", "released"}

// Bookings are stays in a room. They are data, not content: no drafts and
// no publishing, and a history that keeps who changed which fields and when,
// but not the guests' details (schema.ChangesOnly, the default for data).
//
// NoOverlap refuses a second stay in a room on the same nights, held ones
// included, unless one of them is cancelled or released; the "stay fits the room" check refuses more guests
// than the room sleeps and a total that is not the room's rate times the
// nights. The status is set by the actions only (schema.SetByActions), so
// a role that may edit bookings but not run Cancel booking cannot cancel
// one by editing, and only Cancel booking cancels. The "booking quote" hook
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
		schema.Select("language", languageCodes(), schema.Default("en"), schema.Required, schema.Section("Guest"), schema.Half,
			schema.Help("The language the guest booked in: their emails and their booking's page are in it.")),
		schema.Email("guest_email", schema.Required, schema.Private, schema.Section("Guest"),
			schema.Help("Private: only people whose role may see private details can read it.")),
		schema.LongText("arrival_note", schema.Max(600), schema.Section("Guest"), schema.Help("What the guest wrote about their arrival.")),
		schema.Decimal("total", 2, schema.Label("Total (£)"), schema.Sidebar, schema.SetByCode,
			schema.Help("The room's nightly rate times the nights, worked out again when the room or the dates change.")),
		// The quote (holds.go): the rate and, for a booking from the site,
		// the deposit due, kept as they were when the booking was made, so
		// a rate changed meanwhile changes neither what the guest pays nor
		// what their emails say. Worked out again with the total.
		schema.Decimal("rate", 2, schema.Label("Nightly rate (£)"), schema.Sidebar, schema.SetByCode,
			schema.Help("The room's rate when the booking was made, or when its room or dates last changed.")),
		schema.Decimal("deposit_due", 2, schema.Label("Deposit due (£)"), schema.Private, schema.SetByCode, schema.Section("Payment"),
			schema.Help("What the guest pays online to confirm a booking from the site: the first night.")),
		// The deposit (holds.go): what the payment provider says, never a
		// card's details. Private, so only roles that may see private
		// details read the references and amounts; set by the
		// application's code, so nobody types them.
		schema.DateTime("hold_expires_at", schema.Label("Held until"), schema.Section("Payment"), schema.SetByCode,
			schema.Help("A booking from the site is the guest's until then while they pay the deposit, and released if they do not.")),
		schema.Decimal("deposit", 2, schema.Label("Deposit paid (£)"), schema.Private, schema.SetByCode, schema.Section("Payment"),
			schema.Help("Taken online when the guest booked: the first night. The rest is paid on arrival.")),
		schema.Text("payment_ref", schema.Label("Payment reference"), schema.Max(80), schema.Private, schema.SetByCode, schema.Section("Payment"),
			schema.Help("The payment provider's reference for the deposit.")),
		schema.Text("refund_ref", schema.Label("Refund reference"), schema.Max(80), schema.Private, schema.SetByCode, schema.Section("Payment"),
			schema.Help("The provider's reference for the deposit's refund: after Refund deposit, or a payment that came too late.")),
		// The booking's revision (holds.go, links.go): it counts the
		// changes to the guest and the stay, so a change ends the guest's
		// earlier links and the payment pages opened before it.
		schema.Integer("revision", schema.Private, schema.SetByCode, schema.Section("Payment"),
			schema.Help("Counts the changes to the guest, the room, the dates and the guests. Each ends the booking's earlier links and payment pages: Resend confirmation sends the guest a new link.")),
		// When the emails went (mail.go, arrivals.go), which the jobs that
		// send them record, so the history shows them and a second run of
		// the schedule sends nothing twice.
		schema.DateTime("confirmation_sent", schema.Label("Confirmation sent"), schema.Section("Emails"), schema.SetByCode),
		schema.DateTime("pre_arrival_sent", schema.Label("Pre-arrival email sent"), schema.Section("Emails"), schema.SetByCode,
			schema.Help("Two days before the stay, at 9 in the morning. Cleared when the stay moves to another day.")),
	},
	Columns: []string{"reference", "room", "check_in", "check_out", "status", "total"},
	Rules: []schema.WriteRule{
		// First, so a cancelled booking brought back by hand hears why
		// rather than whose stay it now overlaps.
		schema.CheckFunc("cancelled by Cancel booking only", cancelledByAction),
		schema.CheckFunc("holds belong to payments", holdsByPayments),
		schema.NoOverlap("room", "check_in", "check_out", schema.Unless(schema.In("status", "cancelled", "released"))),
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
	Name:        "booking quote",
	Collection:  Bookings.Name,
	Ops:         []version.Op{version.Created, version.Updated},
	BeforeWrite: quote,
}}

// Pannier's payments add their own hooks on bookings (holds.go): a booking
// created held gets its hold_expires_at and its hold's process, and one
// changed, or held no more, has its open payment pages expired at the
// provider.

// terms are what a booking's revision covers: the guest, and the stay its
// quote is for.
type terms struct {
	Room, CheckIn, CheckOut string
	Guests                  int
	Name, Email             string
}

// termsOf reads a booking's terms, from values over the record as it was,
// in one form whatever form each value comes in (an ID or an expanded
// room, a date or a time, an email in any case).
func termsOf(previous store.Record, values schema.Values) terms {
	get := func(name string) any {
		if v, ok := values[name]; ok {
			return v
		}
		return previous[name]
	}
	day := func(name string) string {
		if d := ToDate(get(name)); !d.IsZero() {
			return d.Format(time.DateOnly)
		}
		return ""
	}
	return terms{
		Room: idOf(get("room")), CheckIn: day("check_in"), CheckOut: day("check_out"), Guests: toInt(get("guests")),
		Name: strings.TrimSpace(str(get("guest_name"))), Email: strings.ToLower(strings.TrimSpace(str(get("guest_email")))),
	}
}

// Matches reports whether booking b is now the guest and the stay that
// values (a booking form's) ask for: the booking form, sent again with its
// key, shows the booking it made only then (handlers/booking.go).
func Matches(b store.Record, values map[string]any) bool {
	return termsOf(b, nil) == termsOf(nil, values)
}

// quote keeps a booking's revision and price. A new booking gets revision
// 1 and its quote: the total, the room's rate times the nights, with the
// rate and, for a booking held for its deposit, the deposit due. An update
// that changes the guest or the stay, compared with the record as it was
// (the admin sends every field it shows, changed or not), counts a new
// revision; one that changes the room or the dates also gets a new quote.
// Anything else keeps both, so a note edited after a rate rise leaves the
// price the booking was made at. A stay moved to another day is due its
// pre-arrival email again. e.Previous is the booking as the write found it
// under its row's lock (Pannier's store takes it before reading), so two
// edits at once on PostgreSQL count one revision each, in turn.
func quote(ctx context.Context, e *store.Event) error {
	v := e.Values
	before, after := termsOf(e.Previous, nil), termsOf(e.Previous, v)
	switch {
	case e.Op == version.Created:
		v["revision"] = 1
	case before == after:
		return nil
	default:
		v["revision"] = toInt(e.Previous["revision"]) + 1
		if before.Room == after.Room && before.CheckIn == after.CheckIn && before.CheckOut == after.CheckOut {
			return nil
		}
		if before.CheckIn != after.CheckIn {
			v["pre_arrival_sent"] = nil
		}
	}
	stay, err := stayOf(ctx, e, v)
	if err != nil || stay.Room == nil {
		return err // a missing room is the database checks' to refuse
	}
	if stay.Nights > 0 {
		v["total"], v["rate"] = stay.Total(), stay.Room.Rate
		if status, ok := v["status"]; ok && status == "held" || !ok && e.Previous["status"] == "held" {
			v["deposit_due"] = stay.Deposit()
		}
	}
	return nil
}

// stayFits is the "stay fits the room" rule: the guests fit the room, and
// the total is the room's rate times the nights. It runs in the write's
// transaction, after NoOverlap, for every caller: the site, the admin and
// the API. It checks a new stay, and a stay whose room, guests or nights
// change; a hold being confirmed is checked again for its guests, as the
// room may sleep fewer since (its total is its frozen quote, and stays).
// Never a change of status otherwise, or of anything else, so a room made
// smaller since never stops a booking being released, cancelled or
// checked out.
func stayFits(ctx context.Context, row schema.Row) error {
	changed := func(names ...string) bool {
		return row.Mode != schema.Update || slices.ContainsFunc(names, func(n string) bool { return slices.Contains(row.Changed, n) })
	}
	confirming := row.Mode == schema.Update && row.Previous["status"] == "held" && row.Values["status"] == "confirmed"
	if !changed("room", "guests", "check_in", "check_out", "total") && !confirming {
		return nil
	}
	room, err := RoomOf(ctx, fmt.Sprint(row.Values["room"]))
	if err != nil || room == nil {
		return err
	}
	if guests := toInt(row.Values["guests"]); guests < 1 {
		return store.Invalid("guests", "A booking is for one guest or more.")
	} else if guests > room.Sleeps && (changed("room", "guests") || confirming) {
		return store.Invalid("guests", fmt.Sprintf("%s sleeps %d.", room.Name, room.Sleeps))
	}
	if !changed("room", "check_in", "check_out", "total") {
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

// holdsByPayments keeps a hold's way out to the payments' code: a booking
// is released only from held, and only by code (Pannier's payments),
// never by a person or an action; a released
// booking stays released, and nobody but that code confirms a hold.
// Editing the status in the admin, the API or by an agent is refused
// before this rule, by SetByActions; it stays here too, so the rule holds
// on its own.
func holdsByPayments(ctx context.Context, row schema.Row) error {
	before, _ := row.Previous["status"].(string)
	after, _ := row.Values["status"].(string)
	if before == after || (before != "held" && before != "released" && after != "released") {
		return nil
	}
	o, _ := audit.OriginOf(ctx)
	switch o.Via {
	case audit.Admin, audit.API, audit.Agent, audit.Action:
		// A person, editing or running an action.
	default:
		if before == "released" || (after == "released" && before != "held") {
			return store.Invalid("status", "A booking is released only from held, and stays released.")
		}
		return nil // the payments' process, the seed or a command
	}
	if before == "released" {
		return store.Invalid("status", "A released hold stays released. Make a new booking for the guest instead.")
	}
	return store.Invalid("status", "A held booking is confirmed when its deposit is paid, and released when it is not.")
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

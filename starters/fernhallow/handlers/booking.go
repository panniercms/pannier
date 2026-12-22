package handlers

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/urls"
	"go.laravel.com/web"

	"github.com/panniercms/pannier"
	"github.com/panniercms/pannier/payments"
	"github.com/panniercms/pannier/store"

	"github.com/panniercms/pannier/starters/fernhallow/content"
)

// The booking pages: five steps, each a plain HTML form that works
// without JavaScript.
//
//  1. GET /book: the dates and the number of guests.
//  2. GET /book/rooms: the rooms, each free or not for those dates.
//  3. GET /book/details: the guest's name, email and a note; the form
//     carries a random key.
//  4. POST /book writes the booking held, through Pannier's local API, as
//     the system, with that key as its IdempotencyKey, so a form sent twice
//     makes one booking. Then GET /book/stay/{reference}, at a signed
//     address only the guest has, shows the hold and its
//     deposit; its Pay button creates a checkout with the payment provider
//     and sends the guest there (Pay). Back from the provider, the same
//     page says the payment is being confirmed, or that it failed, with
//     Try again and Choose other dates (Release).
//  5. Once the provider's payment is recorded and the booking confirmed
//     (handlers/payments.go, content/holds.go), the page is the
//     confirmation with the reference; once the hold has run out, it says
//     so and offers to book again. The page's addresses follow the guest
//     and last 30 days (content/links.go).
//
// Each step carries the earlier ones' answers in its address or hidden
// fields, so Back and a reload keep them. The rules that matter are the
// collection's, checked in the write's transaction whoever writes: a room
// already taken, or held by a guest who is paying, is refused by NoOverlap
// and shown on the room step, too many guests by the "stay fits the room"
// check, shown on the first step.

// maxNights is the longest stay the site takes.
const maxNights = 28

// maxPerEmail is how many bookings the site takes for one guest email in a
// day: enough for a family's rooms, and a check on someone filling the
// calendar with another person's address. Beyond it the guest is asked to
// write or call.
const maxPerEmail = 3

// Step is one of the five steps in the progress bar.
type Step struct {
	N     int
	Label string
	// State is "done", "current" or "todo".
	State string
	// Href goes back to a step that is done, with the stay so far; empty
	// once the booking is made.
	Href string
}

// Ask is what the visitor has chosen so far.
type Ask struct {
	CheckIn, CheckOut time.Time
	Guests            int
	// Room is the chosen room's slug, and Chosen the room.
	Room   string
	Chosen store.Record
	// Quote is a booking's own price, from the fourth step on: the rate,
	// total and deposit it was made at, whatever the room's rate is now.
	Quote *content.Quote
}

// Nights counts the nights of the stay.
func (a Ask) Nights() int { return content.Nights(a.CheckIn, a.CheckOut) }

// Query is the stay as an address's query, for links and hidden fields.
func (a Ask) Query() url.Values {
	q := url.Values{}
	if !a.CheckIn.IsZero() {
		q.Set("check_in", a.CheckIn.Format(time.DateOnly))
	}
	if !a.CheckOut.IsZero() {
		q.Set("check_out", a.CheckOut.Format(time.DateOnly))
	}
	if a.Guests > 0 {
		q.Set("guests", strconv.Itoa(a.Guests))
	}
	if a.Room != "" {
		q.Set("room", a.Room)
	}
	return q
}

// Link is a step's address with the stay so far.
func (a Ask) Link(path string) string {
	if q := a.Query().Encode(); q != "" {
		return path + "?" + q
	}
	return path
}

// Rate is the chosen room's nightly rate, or the booking's.
func (a Ask) Rate() string {
	if a.Quote != nil {
		return a.Quote.Rate
	}
	return content.Money(a.Chosen["nightly_rate"])
}

// Total is the price of the chosen room for the stay, or the booking's.
func (a Ask) Total() string {
	if a.Quote != nil {
		return a.Quote.Total
	}
	return a.stay().Total()
}

// Deposit is what the stay takes online: the first night.
func (a Ask) Deposit() string {
	if a.Quote != nil {
		return a.Quote.Deposit
	}
	return a.stay().Deposit()
}

// Balance is what is left to pay on arrival.
func (a Ask) Balance() string {
	if a.Total() == "" {
		return ""
	}
	return content.Balance(a.Total(), a.Deposit())
}

func (a Ask) stay() content.Stay {
	if a.Chosen == nil || a.Nights() < 1 {
		return content.Stay{}
	}
	return content.Stay{Room: &content.RoomRate{Rate: content.Money(a.Chosen["nightly_rate"])}, Nights: a.Nights()}
}

// Option is a room on the room step.
type Option struct {
	Room store.Record
	// Free says the room is free for the stay and sleeps the guests.
	Free bool
	// FreeFrom is the first day a stay of the same length fits, when the
	// room is booked these dates; TooSmall says it sleeps fewer guests.
	FreeFrom time.Time
	TooSmall bool
	Total    string
	// Deposit and Balance split Total into what is paid online and on
	// arrival.
	Deposit, Balance string
	Chosen           bool
	// Later is the room step for a stay as long from FreeFrom, in this
	// room.
	Later string
}

// BookPage is the data of every booking step.
type BookPage struct {
	Layout
	Steps []Step
	Ask   Ask
	// Errors are messages by field; Notice a message above the form.
	Errors map[string]string
	Notice string
	// Options are the rooms, on the room step.
	Options []Option
	// Form is what the details step's fields hold, and Key the
	// idempotency key its form carries.
	Form map[string]string
	Key  string
	// Today and Latest bound the date fields.
	Today, Latest string
	// Step is the step shown, 1 to 5.
	Step int
	// Calendar is what the first step's calendar shows, and MaxGuests
	// the most guests one room sleeps; on the first step only.
	Calendar  *Calendar
	MaxGuests int
	// Booking is the booking made, from the fourth step on.
	Booking store.Record
	// Stay is the booking's page from the fourth step on.
	Stay *StayState
	// Around are the cards "around the house" from the home page.
	Around []any
}

// newBookPage reads what every step shows.
func newBookPage(r *web.Request, step int, title string, ask Ask) (BookPage, error) {
	s, err := seoPage(r, title, "", true)
	if err != nil {
		return BookPage{}, err
	}
	p := BookPage{Ask: ask, Errors: map[string]string{}, Form: map[string]string{}, Around: around(r)}
	if p.Layout, err = newLayout(r, s, false); err != nil {
		return p, err
	}
	p.Section = "book"
	p.Step = step
	today := date.Now(r).UTC()
	p.Today = today.Format(time.DateOnly)
	p.Latest = today.AddDate(1, 0, 0).Format(time.DateOnly)
	if step == 1 {
		rooms, err := allRooms(r)
		if err != nil {
			return p, err
		}
		if p.Calendar, err = calendar(r, rooms); err != nil {
			return p, err
		}
		for _, room := range rooms {
			p.MaxGuests = max(p.MaxGuests, int(toNumber(room["sleeps"])))
		}
		if p.MaxGuests == 0 {
			p.MaxGuests = 6
		}
	}
	page := pannier.From(r).Site().PagePath
	links := []string{page(ask.Link("/book")), page(ask.Link("/book/rooms")), page(ask.Link("/book/details"))}
	for i, name := range []string{"step_dates", "step_room", "step_details", "step_deposit", "step_confirmed"} {
		label, err := text(r, name)
		if err != nil {
			return p, err
		}
		state := "todo"
		if i+1 < step {
			state = "done"
		} else if i+1 == step {
			state = "current"
		}
		href := ""
		if state == "done" && step < 4 {
			href = links[i]
		}
		p.Steps = append(p.Steps, Step{N: i + 1, Label: label, State: state, Href: href})
	}
	return p, nil
}

// parseAsk reads the stay from a query or a form. problems are messages by
// field, for the first step; none when the stay can be booked.
func parseAsk(r *web.Request, get func(string) string) (Ask, map[string]string, error) {
	ask := Ask{Room: strings.TrimSpace(get("room"))}
	problems := map[string]string{}
	add := func(field, name string, args ...any) error {
		msg, err := text(r, name, args...)
		problems[field] = msg
		return err
	}
	today := date.Now(r).UTC().Truncate(24 * time.Hour)
	var err error
	if ask.CheckIn, err = time.Parse(time.DateOnly, get("check_in")); err != nil {
		if err := add("check_in", "error_date"); err != nil {
			return ask, nil, err
		}
	} else if ask.CheckIn.Before(today) {
		if err := add("check_in", "error_past"); err != nil {
			return ask, nil, err
		}
	} else if ask.CheckIn.After(today.AddDate(1, 0, 0)) {
		if err := add("check_in", "error_far"); err != nil {
			return ask, nil, err
		}
	}
	if ask.CheckOut, err = time.Parse(time.DateOnly, get("check_out")); err != nil {
		if err := add("check_out", "error_date"); err != nil {
			return ask, nil, err
		}
	} else if !ask.CheckIn.IsZero() && !ask.CheckOut.After(ask.CheckIn) {
		if err := add("check_out", "error_order"); err != nil {
			return ask, nil, err
		}
	} else if ask.Nights() > maxNights {
		if err := add("check_out", "error_long", "nights", maxNights); err != nil {
			return ask, nil, err
		}
	}
	ask.Guests, err = strconv.Atoi(get("guests"))
	if err != nil || ask.Guests < 1 || ask.Guests > 12 {
		ask.Guests = max(0, min(ask.Guests, 12))
		if err := add("guests", "error_guests"); err != nil {
			return ask, nil, err
		}
	}
	if ask.Room != "" {
		room, err := pannier.From(r).Site().Collection("rooms").Where("slug", pannier.Eq, ask.Room).Expand("photo").First(r)
		if err == nil {
			ask.Chosen = room
		} else if !errors.Is(err, store.ErrNotFound) {
			return ask, nil, err
		} else {
			ask.Room = ""
		}
	}
	return ask, problems, nil
}

// Book is the first step: the dates and the number of guests. It shows
// what an earlier step left in the address, so Back keeps it.
func Book(r *web.Request) *web.Response {
	q := r.URL.Query()
	ask, problems, err := parseAsk(r, q.Get)
	if err != nil {
		return web.Fail(err)
	}
	return datesStep(r, ask, nil, len(q) > 0 && q.Has("check_in"), problems, http.StatusOK)
}

// datesStep renders the first step, with problems shown when shown is
// true (a stay sent back to it).
func datesStep(r *web.Request, ask Ask, notice *string, shown bool, problems map[string]string, status int) *web.Response {
	title, err := text(r, "step_dates")
	if err != nil {
		return web.Fail(err)
	}
	p, err := newBookPage(r, 1, title, ask)
	if err != nil {
		return web.Fail(err)
	}
	if shown {
		p.Errors = problems
	}
	if notice != nil {
		p.Notice = *notice
	}
	return web.View("book.dates", p).WithStatus(status)
}

// BookRooms is the second step: every room, free or booked for the stay.
func BookRooms(r *web.Request) *web.Response {
	ask, problems, err := parseAsk(r, r.URL.Query().Get)
	if err != nil {
		return web.Fail(err)
	}
	if len(problems) > 0 {
		return datesStep(r, ask, nil, true, problems, http.StatusUnprocessableEntity)
	}
	return roomsStep(r, ask, "", nil, http.StatusOK)
}

// roomsStep renders the second step, with a notice above the rooms.
func roomsStep(r *web.Request, ask Ask, notice string, errs map[string]string, status int) *web.Response {
	title, err := text(r, "step_room")
	if err != nil {
		return web.Fail(err)
	}
	p, err := newBookPage(r, 2, title, ask)
	if err != nil {
		return web.Fail(err)
	}
	p.Notice = notice
	for k, v := range errs {
		p.Errors[k] = v
	}
	if p.Options, err = options(r, ask); err != nil {
		return web.Fail(err)
	}
	// A room chosen earlier (from its page) that is not free for these
	// dates is not the stay's: the summary leaves it out.
	if ask.Chosen != nil && !slices.ContainsFunc(p.Options, func(o Option) bool { return o.Chosen }) {
		p.Ask.Room, p.Ask.Chosen = "", nil
	}
	return web.View("book.rooms", p).WithStatus(status)
}

// options lists the rooms for a stay: free or not, and the first day a
// stay as long fits in a room booked these dates.
func options(r *web.Request, ask Ask) ([]Option, error) {
	rooms, err := allRooms(r)
	if err != nil {
		return nil, err
	}
	// The stays that hold their room (held ones too: a guest is paying)
	// from the stay's first night to four months after it.
	horizon := ask.CheckIn.AddDate(0, 4, 0)
	taken := map[string][][2]time.Time{}
	for b, err := range pannier.From(r).Site().Collection("bookings").
		Where("check_in", pannier.Lt, horizon.Format(time.DateOnly)).
		Where("check_out", pannier.Gt, ask.CheckIn.Format(time.DateOnly)).
		Where("status", pannier.Nin, content.Free).
		Fields("id", "room", "check_in", "check_out").Sort("check_in").All(r) {
		if err != nil {
			return nil, err
		}
		room := fmt.Sprint(b["room"])
		if m, ok := b["room"].(map[string]any); ok {
			room = fmt.Sprint(m["id"])
		}
		taken[room] = append(taken[room], [2]time.Time{content.ToDate(b["check_in"]), content.ToDate(b["check_out"])})
	}
	// Dates a booking site's calendar blocks are taken too: NoOverlap
	// refuses them as it refuses another stay (content/bookings.go).
	blocks, err := pannier.From(r).CalendarBlocks(r, content.Bookings.Name, ask.CheckIn.Format(time.DateOnly), horizon.Format(time.DateOnly))
	if err != nil {
		return nil, err
	}
	for _, b := range blocks {
		taken[b.Lane] = append(taken[b.Lane], [2]time.Time{content.ToDate(b.Start), content.ToDate(b.End)})
	}
	for room := range taken {
		slices.SortFunc(taken[room], func(a, b [2]time.Time) int { return a[0].Compare(b[0]) })
	}
	nights := ask.Nights()
	var out []Option
	for _, room := range rooms {
		o := Option{Room: room, Chosen: room["slug"] == ask.Room}
		stays := taken[fmt.Sprint(room["id"])]
		start := freeFrom(stays, ask.CheckIn, nights)
		o.TooSmall = int(toNumber(room["sleeps"])) < ask.Guests
		o.Free = start.Equal(ask.CheckIn) && !o.TooSmall
		if !start.Equal(ask.CheckIn) && start.Before(horizon) {
			o.FreeFrom = start
			if !o.TooSmall {
				later := Ask{CheckIn: start, CheckOut: start.AddDate(0, 0, nights), Guests: ask.Guests, Room: fmt.Sprint(room["slug"])}
				o.Later = pannier.From(r).Site().PagePath(later.Link("/book/rooms"))
			}
		}
		o.Chosen = o.Chosen && o.Free
		stay := content.Stay{Room: &content.RoomRate{Rate: content.Money(room["nightly_rate"])}, Nights: nights}
		o.Total, o.Deposit = stay.Total(), stay.Deposit()
		o.Balance = content.Balance(o.Total, o.Deposit)
		out = append(out, o)
	}
	// The rooms that are free first, each group in the rooms' order.
	slices.SortStableFunc(out, func(a, b Option) int {
		switch {
		case a.Free == b.Free:
			return 0
		case a.Free:
			return -1
		}
		return 1
	})
	return out, nil
}

// Calendar is the first step's calendar (public/js/booking.js), written
// into the page as JSON: from From, a night a character for each room,
// "1" when the room is free that night, up to Last plus the longest stay,
// so a stay that starts on the last day it takes can be shown. Without
// JavaScript the page shows the two date fields instead; the rooms step
// checks the dates whatever the calendar showed.
type Calendar struct {
	From  string    `json:"from"`
	Last  string    `json:"last"`
	Max   int       `json:"max"`
	Rooms []CalRoom `json:"rooms"`
}

// CalRoom is a room in the calendar: who it sleeps, and its nights.
type CalRoom struct {
	Sleeps int    `json:"s"`
	Free   string `json:"f"`
}

// LastOut is the last day a stay may end: a stay of the longest length
// from the last day the site takes.
func (c *Calendar) LastOut() string {
	last, _ := time.Parse(time.DateOnly, c.Last)
	return last.AddDate(0, 0, c.Max).Format(time.DateOnly)
}

// FreeCount is how many rooms on the room step are free for the stay.
func (p BookPage) FreeCount() int {
	n := 0
	for _, o := range p.Options {
		if o.Free {
			n++
		}
	}
	return n
}

// GuestChoices are the first step's numbers of guests: up to the most
// one room sleeps, or the number asked when it is more.
func (p BookPage) GuestChoices() []int {
	n := max(p.MaxGuests, p.Ask.Guests, 1)
	out := make([]int, n)
	for i := range out {
		out[i] = i + 1
	}
	return out
}

// calendar reads which rooms are free on each night the site takes.
func calendar(r *web.Request, rooms []store.Record) (*Calendar, error) {
	from := date.Now(r).UTC().Truncate(24 * time.Hour)
	last := from.AddDate(1, 0, 0)
	end := last.AddDate(0, 0, maxNights)
	nights := content.Nights(from, end)
	taken := map[string][]bool{}
	take := func(room string, in, out time.Time) {
		if taken[room] == nil {
			taken[room] = make([]bool, nights)
		}
		for i := max(0, content.Nights(from, in)); i < nights && from.AddDate(0, 0, i).Before(out); i++ {
			taken[room][i] = true
		}
	}
	for b, err := range pannier.From(r).Site().Collection("bookings").
		Where("check_in", pannier.Lt, end.Format(time.DateOnly)).
		Where("check_out", pannier.Gt, from.Format(time.DateOnly)).
		Where("status", pannier.Nin, content.Free).
		Fields("id", "room", "check_in", "check_out").All(r) {
		if err != nil {
			return nil, err
		}
		room := fmt.Sprint(b["room"])
		if m, ok := b["room"].(map[string]any); ok {
			room = fmt.Sprint(m["id"])
		}
		take(room, content.ToDate(b["check_in"]), content.ToDate(b["check_out"]))
	}
	// Dates a booking site's calendar blocks are taken too.
	blocks, err := pannier.From(r).CalendarBlocks(r, content.Bookings.Name, from.Format(time.DateOnly), end.Format(time.DateOnly))
	if err != nil {
		return nil, err
	}
	for _, b := range blocks {
		take(b.Lane, content.ToDate(b.Start), content.ToDate(b.End))
	}
	c := &Calendar{From: from.Format(time.DateOnly), Last: last.Format(time.DateOnly), Max: maxNights}
	for _, room := range rooms {
		t := taken[fmt.Sprint(room["id"])]
		free := make([]byte, nights)
		for i := range free {
			free[i] = '1'
			if t != nil && t[i] {
				free[i] = '0'
			}
		}
		c.Rooms = append(c.Rooms, CalRoom{Sleeps: int(toNumber(room["sleeps"])), Free: string(free)})
	}
	return c, nil
}

// freeFrom is the first day from start on which a stay of nights nights
// overlaps none of stays, which are sorted by their first night.
func freeFrom(stays [][2]time.Time, start time.Time, nights int) time.Time {
	for moved := true; moved; {
		moved = false
		end := start.AddDate(0, 0, nights)
		for _, s := range stays {
			if s[0].Before(end) && s[1].After(start) {
				start, moved = s[1], true
				break
			}
		}
	}
	return start
}

func toNumber(v any) float64 {
	switch x := v.(type) {
	case int64:
		return float64(x)
	case int:
		return float64(x)
	case float64:
		return x
	}
	return 0
}

// BookDetails is the third step: the guest's details.
func BookDetails(r *web.Request) *web.Response {
	ask, problems, err := parseAsk(r, r.URL.Query().Get)
	if err != nil {
		return web.Fail(err)
	}
	if len(problems) > 0 {
		return datesStep(r, ask, nil, true, problems, http.StatusUnprocessableEntity)
	}
	if ask.Chosen == nil {
		msg, err := text(r, "error_choose")
		if err != nil {
			return web.Fail(err)
		}
		return roomsStep(r, ask, "", map[string]string{"room": msg}, http.StatusUnprocessableEntity)
	}
	return detailsStep(r, ask, nil, nil, "", http.StatusOK)
}

// detailsStep renders the third step with a new idempotency key, or the
// form's own when it is sent back with a problem, so a corrected form is
// still the same booking.
func detailsStep(r *web.Request, ask Ask, form, errs map[string]string, notice string, status int) *web.Response {
	title, err := text(r, "step_details")
	if err != nil {
		return web.Fail(err)
	}
	p, err := newBookPage(r, 3, title, ask)
	if err != nil {
		return web.Fail(err)
	}
	for k, v := range form {
		p.Form[k] = v
	}
	for k, v := range errs {
		p.Errors[k] = v
	}
	p.Notice = notice
	p.Key = form["key"]
	if p.Key == "" {
		p.Key = newKey()
	}
	return web.View("book.details", p).WithStatus(status)
}

// newKey returns a random idempotency key.
func newKey() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// CreateBooking makes the booking from the details form, held, as the
// system, with the form's key as its IdempotencyKey: the same form sent
// twice returns the first booking, and goes on to its page only while it
// is still the guest and the stay the form asks for. Refusals go back to
// the step they are about. The guest goes on to the booking's page, to pay
// the deposit.
func CreateBooking(r *web.Request) *web.Response {
	ask, problems, err := parseAsk(r, r.FormValue)
	if err != nil {
		return web.Fail(err)
	}
	if len(problems) > 0 {
		return datesStep(r, ask, nil, true, problems, http.StatusUnprocessableEntity)
	}
	if ask.Chosen == nil {
		msg, err := text(r, "error_choose")
		if err != nil {
			return web.Fail(err)
		}
		return roomsStep(r, ask, "", map[string]string{"room": msg}, http.StatusUnprocessableEntity)
	}
	form := map[string]string{
		"guest_name":   strings.TrimSpace(r.FormValue("guest_name")),
		"guest_email":  strings.TrimSpace(r.FormValue("guest_email")),
		"arrival_note": strings.TrimSpace(r.FormValue("arrival_note")),
		"key":          strings.TrimSpace(r.FormValue("key")),
	}
	errs := map[string]string{}
	for _, f := range []string{"guest_name", "guest_email"} {
		if form[f] == "" {
			if errs[f], err = text(r, "error_"+f); err != nil {
				return web.Fail(err)
			}
		}
	}
	if len(form["key"]) < 16 || len(form["key"]) > 200 {
		form["key"] = "" // a form not made by the details step gets a new one
		if errs["form"], err = text(r, "error_expired"); err != nil {
			return web.Fail(err)
		}
	}
	if len(errs) > 0 {
		return detailsStep(r, ask, form, errs, errs["form"], http.StatusUnprocessableEntity)
	}
	if many, err := tooManyFor(r, form["guest_email"]); err != nil {
		return web.Fail(err)
	} else if many {
		msg, err := text(r, "error_too_many")
		if err != nil {
			return web.Fail(err)
		}
		return detailsStep(r, ask, form, nil, msg, http.StatusTooManyRequests)
	}
	values := map[string]any{
		"room":      ask.Chosen["id"],
		"check_in":  ask.CheckIn.Format(time.DateOnly),
		"check_out": ask.CheckOut.Format(time.DateOnly),
		"guests":    ask.Guests,
		// Held while the guest pays the deposit: the "hold for payment"
		// hook gives it its expiry and starts its process
		// (content/holds.go).
		"status":      "held",
		"guest_name":  form["guest_name"],
		"guest_email": form["guest_email"],
	}
	if form["arrival_note"] != "" {
		values["arrival_note"] = form["arrival_note"]
	}
	rec, err := pannier.From(r).System("Booking page").Collection("bookings").
		Create(r, values, store.CreateOptions{IdempotencyKey: form["key"]})
	var (
		invalid  *store.InvalidError
		conflict *store.ConflictError
	)
	switch {
	case errors.As(err, &invalid):
		return refused(r, ask, form, invalid)
	case errors.As(err, &conflict):
		// The key was used for other details: this form was sent before,
		// then changed. Its booking stands; a new key makes another.
		form["key"] = ""
		msg, err := text(r, "error_changed")
		if err != nil {
			return web.Fail(err)
		}
		return detailsStep(r, ask, form, nil, msg, http.StatusConflict)
	case err != nil:
		return web.Fail(err)
	case !content.Matches(rec, values):
		// The form was sent before, and its booking has changed since:
		// given to another guest, or moved. Its page is not this form's
		// to show; a new key makes another booking.
		form["key"] = ""
		msg, err := text(r, "error_replaced")
		if err != nil {
			return web.Fail(err)
		}
		return detailsStep(r, ask, form, nil, msg, http.StatusConflict)
	}
	link, err := content.GuestLink(r, "book.stay", rec)
	if err != nil {
		return web.Fail(err)
	}
	return web.Redirect(link).WithStatus(http.StatusSeeOther)
}

// tooManyFor reports whether the site has taken maxPerEmail bookings or
// more for email in the last day.
func tooManyFor(r *web.Request, email string) (bool, error) {
	since := date.Now(r).Add(-24 * time.Hour)
	page, err := pannier.From(r).System("Booking page").Collection("bookings").
		Where("guest_email", pannier.Eq, email).Where("_created_at", pannier.Gt, since).
		Fields("id").Limit(1).List(r)
	if err != nil {
		return false, err
	}
	return page.Total >= maxPerEmail, nil
}

// refused sends a refused booking back to the step it is about: a room
// taken meanwhile to the rooms, too many guests or wrong dates to the
// first step, a guest's detail to the details.
func refused(r *web.Request, ask Ask, form map[string]string, invalid *store.InvalidError) *web.Response {
	errs := map[string]string{}
	for field, msgs := range invalid.Errors.All() {
		if len(msgs) > 0 {
			errs[field] = msgs[0]
		}
	}
	name, _ := ask.Chosen["name"].(string)
	switch {
	case errs["check_in"] != "":
		// NoOverlap: someone else booked the room for these nights.
		msg, err := text(r, "error_taken", "room", name)
		if err != nil {
			return web.Fail(err)
		}
		ask.Room, ask.Chosen = "", nil
		return roomsStep(r, ask, msg, nil, http.StatusUnprocessableEntity)
	case errs["guests"] != "":
		msg, err := text(r, "error_capacity", "room", name, "sleeps", toNumber(ask.Chosen["sleeps"]))
		if err != nil {
			return web.Fail(err)
		}
		return datesStep(r, ask, nil, true, map[string]string{"guests": msg}, http.StatusUnprocessableEntity)
	case errs["check_out"] != "" || errs["room"] != "":
		return datesStep(r, ask, nil, true, map[string]string{"check_out": firstOf(errs["check_out"], errs["room"])}, http.StatusUnprocessableEntity)
	}
	return detailsStep(r, ask, form, errs, "", http.StatusUnprocessableEntity)
}

func firstOf(s ...string) string {
	for _, x := range s {
		if x != "" {
			return x
		}
	}
	return ""
}

// StayState is what the booking's page shows, from the fourth step on.
type StayState struct {
	// State is "pay" (held: pay the deposit), "paying" (back from the
	// provider, or a payment recorded and not yet settled), "failed" (the
	// payment failed; still held), "refunded" (the payment on the latest
	// payment page was refunded; still held, pay again), "refunding" (a
	// payment's refund is not done yet; no Pay meanwhile), "refund_failed"
	// (the provider could not refund a payment: the house will), "ending"
	// (the hold's time is up, and a payment taken in time may still be on
	// its way), "expired" (released), "cancelled" or "confirmed".
	State string
	// Refund is how a payment's refund stands on a hold that ended:
	// payments.Refunding (a payment not yet settled, which will be
	// refunded, counts too), payments.Unrefundable or payments.Refunded;
	// "maybe" when none has reached the site but one may still come
	// (payments.State's Unheard); "" when nothing was taken.
	Refund payments.RefundState
	// DepositRefund is how the refund of the deposit stands, or "": the
	// deposit counts as paid until it is payments.Refunded.
	DepositRefund payments.RefundState
	// Until is when the hold ends.
	Until time.Time
	// Pay and Release are the signed addresses of the Pay and Choose
	// other dates forms; Self the page's own, for Check again.
	Pay, Release, Self string
	// Deposit, Balance and PaymentRef are the payment's: Deposit is
	// empty when none was taken, or it was refunded, and Balance is then
	// the whole price.
	Deposit, Balance, PaymentRef string
}

// stayFields are what the booking's page reads of a booking, as the
// system: its payment's fields and the guest's email, for the guest's key,
// are private.
var stayFields = []string{"id", "reference", "room", "check_in", "check_out", "guests", "guest_name", "guest_email", "total", "rate", "status",
	"hold_expires_at", "deposit_due", "deposit", "payment_ref", "refund_ref", "revision"}

// stayBooking reads the booking of a signed booking's address, for the
// booking as it is now (its revision), or answers: with the 404 page for
// an address that is not one, or for the booking as it was before a
// change; with the expired link's page for an address that has run out.
func stayBooking(r *web.Request) (store.Record, *web.Response) {
	err := urls.Verify(r, r.URL)
	if err != nil && !errors.Is(err, urls.ErrExpired) {
		return nil, NotFound(r)
	}
	b, err2 := pannier.From(r).System("Booking page").Collection("bookings").Where("reference", pannier.Eq, r.PathValue("reference")).
		Fields(stayFields...).Expand("room", "room.photo").First(r)
	if err2 != nil {
		return nil, failed(r, err2)
	}
	if key, err2 := content.GuestKey(r, b); err2 != nil {
		return nil, web.Fail(err2)
	} else if r.URL.Query().Get("guest") != key {
		return nil, NotFound(r)
	}
	if err != nil {
		return b, linkExpired(r, b, false)
	}
	return b, nil
}

// BookingPage is the booking's page, at the signed address CreateBooking
// redirects to and the guest's emails link to. It shows the hold and its
// deposit, the payment on its way or failed, the confirmation once paid,
// or that the hold ended. What it says of payments comes from what is
// recorded (payments.Collection.State): it waits while a payment is recorded and
// not settled, or may still be on its way within the hold's grace, and
// never once a refund has ruled it out.
func BookingPage(r *web.Request) *web.Response {
	b, res := stayBooking(r)
	if res != nil {
		return res
	}
	q := content.QuoteOf(b)
	ask := Ask{CheckIn: content.ToDate(b["check_in"]), CheckOut: content.ToDate(b["check_out"]), Guests: int(toNumber(b["guests"])), Quote: &q}
	if room, ok := b["room"].(map[string]any); ok {
		ask.Chosen = room
		ask.Room, _ = room["slug"].(string)
	}
	pays, err := content.BookingPayments.State(r, b)
	if err != nil {
		return web.Fail(err)
	}
	st := &StayState{Until: content.ToTime(b["hold_expires_at"]).In(time.Local), Refund: pays.Refund, DepositRefund: pays.OwnRefund}
	switch {
	case pays.Undecided && (st.Refund == "" || st.Refund == payments.Refunded):
		st.Refund = payments.Refunding
	case st.Refund == "" && pays.Unheard:
		st.Refund = "maybe"
	}
	// The deposit counts as paid until the provider says it is refunded.
	st.Deposit, st.PaymentRef = content.Money(b["deposit"]), fmt.Sprint(orNil(b["payment_ref"]))
	if refunded, _ := b["refund_ref"].(string); refunded != "" || pays.OwnRefund == payments.Refunded {
		st.Deposit, st.PaymentRef, st.DepositRefund = "", "", ""
	}
	st.Balance = content.Balance(q.Total, st.Deposit)
	step, title := 4, "step_deposit"
	switch b["status"] {
	case "held":
		switch payment := r.URL.Query().Get("payment"); {
		case pays.Undecided:
			st.State = "paying"
		case pays.Refund == payments.Unrefundable:
			st.State = "refund_failed"
		case pays.Refund == payments.Refunding:
			st.State = "refunding"
		case pays.Unresolved():
			// A payment page known to be paid whose payment is not
			// recorded yet: waiting, never Pay or "Nothing was taken".
			st.State = "paying"
		case !date.Now(r).Before(st.Until):
			st.State = "ending"
		case pays.LatestRefunded:
			st.State = "refunded"
		case payment == "done":
			st.State = "paying"
		case payment == "failed":
			st.State = "failed"
		default:
			st.State = "pay"
		}
	case "released":
		st.State, title = "expired", "expired_title"
	case "cancelled":
		st.State, title = "cancelled", "cancelled_title"
	default:
		st.State, step, title = "confirmed", 5, "step_confirmed"
	}
	if slices.Contains([]string{"pay", "failed", "paying", "refunded", "ending", "refunding"}, st.State) {
		if st.Pay, err = content.GuestLink(r, "book.pay", b); err != nil {
			return web.Fail(err)
		}
		if st.Release, err = content.GuestLink(r, "book.release", b); err != nil {
			return web.Fail(err)
		}
		if st.Self, err = content.GuestLink(r, "book.stay", b, "payment", "done"); err != nil {
			return web.Fail(err)
		}
	}
	if title, err = text(r, title); err != nil {
		return web.Fail(err)
	}
	p, err := newBookPage(r, step, title, ask)
	if err != nil {
		return web.Fail(err)
	}
	p.Booking, p.Stay = b, st
	view := "book.stay"
	if st.State == "confirmed" {
		view = "book.confirmed"
	}
	return web.View(view, p).WithHeader("Cache-Control", "no-store").WithHeader("Referrer-Policy", "no-referrer")
}

func orNil(v any) any {
	if v == nil {
		return ""
	}
	return v
}

// backToStay sends the guest to the booking's page.
func backToStay(r *web.Request, b store.Record, params ...any) *web.Response {
	link, err := content.GuestLink(r, "book.stay", b, params...)
	if err != nil {
		return web.Fail(err)
	}
	return web.Redirect(link).WithStatus(http.StatusSeeOther)
}

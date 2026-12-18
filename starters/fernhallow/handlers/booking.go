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
	"github.com/panniercms/pannier/store"

	"github.com/panniercms/pannier/starters/fernhallow/content"
)

// The booking pages: four steps, each a plain HTML form that works
// without JavaScript.
//
//  1. GET /book: the dates and the number of guests.
//  2. GET /book/rooms: the rooms, each free or not for those dates.
//  3. GET /book/details: the guest's name, email and a note; the form
//     carries a random key.
//  4. POST /book writes the booking through Pannier's local API, as the
//     system, with that key as its IdempotencyKey, so a form sent twice
//     makes one booking. Then GET /book/confirmed/{reference}, at a signed
//     address only the guest's browser has, shows the reference.
//
// Each step carries the earlier ones' answers in its address or hidden
// fields, so Back and a reload keep them. The rules that matter are the
// collection's, checked in the write's transaction whoever writes: a room
// already taken is refused by NoOverlap and shown on the room step, too
// many guests by the "stay fits the room" check, shown on the first step.
// No payment is taken in this phase: a booking is confirmed at once.

// maxNights is the longest stay the site takes.
const maxNights = 28

// maxPerEmail is how many bookings the site takes for one guest email in a
// day: enough for a family's rooms, and a check on someone filling the
// calendar with another person's address. Beyond it the guest is asked to
// write or call.
const maxPerEmail = 3

// Step is one of the four steps in the progress bar.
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

// Total is the price of the chosen room for the stay.
func (a Ask) Total() string {
	if a.Chosen == nil || a.Nights() < 1 {
		return ""
	}
	return content.Stay{Room: &content.RoomRate{Rate: content.Money(a.Chosen["nightly_rate"])}, Nights: a.Nights()}.Total()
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
	Chosen   bool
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
	// Step is the step shown, 1 to 4.
	Step int
	// Calendar is what the first step's calendar shows, and MaxGuests
	// the most guests one room sleeps; on the first step only.
	Calendar  *Calendar
	MaxGuests int
	// Booking is the booking made, on the confirmation.
	Booking store.Record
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
	links := []string{ask.Link("/book"), ask.Link("/book/rooms"), ask.Link("/book/details")}
	for i, name := range []string{"step_dates", "step_room", "step_details", "step_confirmed"} {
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
	// The stays that are not cancelled from the stay's first night to
	// four months after it.
	horizon := ask.CheckIn.AddDate(0, 4, 0)
	taken := map[string][][2]time.Time{}
	for b, err := range pannier.From(r).Site().Collection("bookings").
		Where("check_in", pannier.Lt, horizon.Format(time.DateOnly)).
		Where("check_out", pannier.Gt, ask.CheckIn.Format(time.DateOnly)).
		Where("status", pannier.Ne, "cancelled").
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
				o.Later = later.Link("/book/rooms")
			}
		}
		o.Chosen = o.Chosen && o.Free
		o.Total = content.Stay{Room: &content.RoomRate{Rate: content.Money(room["nightly_rate"])}, Nights: nights}.Total()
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
		Where("status", pannier.Ne, "cancelled").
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

// CreateBooking makes the booking from the details form, as the system,
// with the form's key as its IdempotencyKey: the same form sent twice
// returns the first booking. Refusals go back to the step they are about.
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
		"room":        ask.Chosen["id"],
		"check_in":    ask.CheckIn.Format(time.DateOnly),
		"check_out":   ask.CheckOut.Format(time.DateOnly),
		"guests":      ask.Guests,
		"status":      "confirmed",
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
	}
	ref, _ := rec["reference"].(string)
	link, err := urls.SignedRoute(r, "book.confirmed", "reference", ref)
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

// Confirmed is the confirmation, at the signed address CreateBooking
// redirects to: only the guest's browser has it.
func Confirmed(r *web.Request) *web.Response {
	if !r.HasValidSignature() {
		return NotFound(r)
	}
	b, err := pannier.From(r).Site().Collection("bookings").Where("reference", pannier.Eq, r.PathValue("reference")).
		Fields("id", "reference", "room", "check_in", "check_out", "guests", "guest_name", "total", "status").Expand("room", "room.photo").First(r)
	if err != nil {
		return failed(r, err)
	}
	title, err := text(r, "step_confirmed")
	if err != nil {
		return web.Fail(err)
	}
	ask := Ask{CheckIn: content.ToDate(b["check_in"]), CheckOut: content.ToDate(b["check_out"]), Guests: int(toNumber(b["guests"]))}
	if room, ok := b["room"].(map[string]any); ok {
		ask.Chosen = room
		ask.Room, _ = room["slug"].(string)
	}
	p, err := newBookPage(r, 4, title, ask)
	if err != nil {
		return web.Fail(err)
	}
	p.Booking = b
	return web.View("book.confirmed", p).WithHeader("Cache-Control", "no-store")
}

package feature_test

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"go.laravel.com/laraveltest"
	"go.laravel.com/mail"
	"go.laravel.com/mailtest"
	"go.laravel.com/queuetest"
	"go.laravel.com/webtest"

	"github.com/panniercms/pannier"
	"github.com/panniercms/pannier/store"

	"github.com/panniercms/pannier/starters/fernhallow/content"
	"github.com/panniercms/pannier/starters/fernhallow/tests"
)

// day is a date some days from today, past the demo bookings (which reach
// five weeks ahead), as the date fields send it.
func day(n int) string { return time.Now().UTC().AddDate(0, 0, 60+n).Format(time.DateOnly) }

// details is the details form for a stay, as the third step sends it.
func details(room, in, out, guests, key string) url.Values {
	return url.Values{
		"check_in": {in}, "check_out": {out}, "guests": {guests}, "room": {room}, "key": {key},
		"guest_name": {"Ada Lovelace"}, "guest_email": {"ada@example.com"}, "arrival_note": {"By train, at four."},
	}
}

// booking reads a booking by its reference, as the system.
func booking(t *testing.T, client *laraveltest.Client, ref string) store.Record {
	t.Helper()
	ctx := client.Context()
	b, err := pannier.From(ctx).System("Feature test").Collection("bookings").Where("reference", pannier.Eq, ref).First(ctx)
	if err != nil {
		t.Fatalf("booking %s: %v", ref, err)
	}
	return b
}

// referenceOf reads the reference from the confirmation's address.
func referenceOf(t *testing.T, res *webtest.Response) string {
	t.Helper()
	loc := res.Header.Get("Location")
	u, err := url.Parse(loc)
	if err != nil || !strings.HasPrefix(u.Path, "/book/confirmed/") || u.Query().Get("signature") == "" {
		t.Fatalf("not a signed confirmation address: %q", loc)
	}
	return strings.TrimPrefix(u.Path, "/book/confirmed/")
}

// A guest books from the first step to the confirmation, with plain
// forms: dates and guests, a room, their details. The booking is
// confirmed, its total is the room's rate times the nights, and its
// reference is BK-<year>-<n>.
func TestBookingAStay(t *testing.T) {
	client := tests.Seeded(t)
	in, out := day(0), day(3)
	client.Get("/book").AssertOK().
		AssertSee(`<form class="stepform datesform" method="get" action="/book/rooms"`).
		AssertSee(`aria-current="step"`).AssertSee("Dates and guests")
	client.Get("/book/rooms?check_in=" + in + "&check_out=" + out + "&guests=2").AssertOK().
		AssertSee("Choose a room").AssertSee("3 nights, 2 guests").
		AssertSee(`value="orchard"`).AssertSee("£435").AssertSee("£585") // Orchard and Riverside for 3 nights
	page := client.Get("/book/details?check_in=" + in + "&check_out=" + out + "&guests=2&room=orchard").AssertOK().
		AssertSee(`method="post" action="/book"`).AssertSee(`name="key"`).AssertSee("Your stay").
		AssertSee("3 × £145").AssertSee("Pay on arrival")
	key := between(page.Body, `name="key" value="`, `"`)
	if len(key) < 16 {
		t.Fatalf("the details form has no key: %q", key)
	}
	browser := client.WithoutRedirects()
	res := browser.Post("/book", details("orchard", in, out, "2", key)).AssertStatus(http.StatusSeeOther)
	ref := referenceOf(t, res)
	if !strings.HasPrefix(ref, "BK-"+time.Now().UTC().Format("2006")+"-") {
		t.Errorf("reference %q, want BK-<year>-<n>", ref)
	}
	b := booking(t, client, ref)
	if b["status"] != "confirmed" || b["total"] != "435.00" || b["guest_email"] != "ada@example.com" {
		t.Errorf("booking %v: want confirmed, 435.00, the guest's email", b)
	}
	client.Get(res.Header.Get("Location")).AssertOK().
		AssertSee(ref).AssertSee("Thank you, Ada Lovelace").AssertSee("Your room is booked").AssertSee("£435")
	// The confirmation is only at its signed address.
	client.Get("/book/confirmed/" + ref).AssertNotFound()
}

// The same form sent twice makes one booking: the second send gets the
// first booking's confirmation.
func TestADoubleSubmitMakesOneBooking(t *testing.T) {
	client := tests.Seeded(t)
	browser := client.WithoutRedirects()
	form := details("hayloft", day(10), day(12), "2", "a-key-for-the-double-submit-test")
	first := referenceOf(t, browser.Post("/book", form).AssertStatus(http.StatusSeeOther))
	second := referenceOf(t, browser.Post("/book", form).AssertStatus(http.StatusSeeOther))
	if first != second {
		t.Errorf("the second send made %s, not the first booking %s", second, first)
	}
	ctx := client.Context()
	page, err := pannier.From(ctx).System("Feature test").Collection("bookings").Where("check_in", pannier.Eq, day(10)).List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if page.Total != 1 {
		t.Errorf("%d bookings for the stay; want 1", page.Total)
	}
	// The same key with other details is refused, and the form gets a new key.
	form.Set("guest_name", "Someone Else")
	browser.Post("/book", form).AssertStatus(http.StatusConflict).AssertSee("This form was sent before with other details")
}

// A room booked between choosing it and confirming is refused by the
// collection's NoOverlap rule, and the guest is back on the room step with
// a friendly message, the room shown as booked.
func TestAnOverlappingBookingIsRefused(t *testing.T) {
	client := tests.Seeded(t)
	browser := client.WithoutRedirects()
	referenceOf(t, browser.Post("/book", details("mill", day(20), day(23), "2", "first-guest-key-0001")).AssertStatus(http.StatusSeeOther))
	res := browser.Post("/book", details("mill", day(22), day(25), "2", "second-guest-key-0002")).AssertUnprocessable()
	res.AssertSee("Sorry, Mill has just been booked by someone else for these dates. Please choose another room.").
		AssertSee("Choose a room").AssertSee("Booked these dates")
	// The room step says so before anyone tries, and when it is free again.
	client.Get("/book/rooms?check_in=" + day(22) + "&check_out=" + day(25) + "&guests=2").AssertOK().
		AssertSee("Booked these dates").AssertSee("Free from " + mustDay(day(23)))
	// A cancelled booking does not hold the room.
	ctx := client.Context()
	sys := pannier.From(ctx).System("Feature test").Collection("bookings")
	first, err := sys.Where("check_in", pannier.Eq, day(20)).First(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := sys.Update(ctx, first["id"].(string), map[string]any{"status": "cancelled"}); err != nil {
		t.Fatal(err)
	}
	referenceOf(t, browser.Post("/book", details("mill", day(22), day(25), "2", "second-guest-key-0003")).AssertStatus(http.StatusSeeOther))
}

func mustDay(s string) string {
	d, _ := time.Parse(time.DateOnly, s)
	return d.Format("Mon 2 Jan")
}

// More guests than the room sleeps is refused by the "stay fits the room"
// check, and shown on the first step; so are dates in the wrong order.
func TestCapacityAndDatesAreChecked(t *testing.T) {
	client := tests.Seeded(t)
	client.WithoutRedirects().Post("/book", details("dovecote", day(30), day(32), "3", "too-many-guests-key-01")).AssertUnprocessable().
		AssertSee("Dovecote sleeps 2. Choose fewer guests, or another room.").
		AssertSee("When would you like to stay?").AssertSee(`id="guests" name="guests" aria-invalid="true"`)
	client.Get("/book/rooms?check_in=" + day(5) + "&check_out=" + day(3) + "&guests=2").AssertUnprocessable().
		AssertSee("Choose a day after check-in.")
	client.Get("/book/rooms?check_in=2020-01-01&check_out=2020-01-03&guests=2").AssertUnprocessable().
		AssertSee("Choose today or a later day.")
	// The room step shows a room too small for the party as such.
	client.Get("/book/rooms?check_in=" + day(40) + "&check_out=" + day(42) + "&guests=4").AssertOK().
		AssertSee("Sleeps 2: too small for your party")
	// The rule holds for every writer, not only the site.
	ctx := client.Context()
	room, err := pannier.From(ctx).System("Feature test").Collection("rooms").Where("slug", pannier.Eq, "dovecote").First(ctx)
	if err != nil {
		t.Fatal(err)
	}
	_, err = pannier.From(ctx).System("Feature test").Collection("bookings").Create(ctx, map[string]any{
		"room": room["id"], "check_in": day(50), "check_out": day(52), "guests": 3,
		"guest_name": "Too Many", "guest_email": "many@example.com",
	})
	var invalid *store.InvalidError
	if !errors.As(err, &invalid) || len(invalid.Errors.Messages("guests")) == 0 {
		t.Errorf("a booking for 3 in a room for 2 gave %v; want a field error on guests", err)
	}
}

// The total is the room's rate times the nights, filled in by the
// "booking total" hook whoever writes; a total typed by hand that is not
// that is refused by the check. Changing the room's rate leaves earlier
// bookings at their price.
func TestTheTotalIsComputed(t *testing.T) {
	client := tests.Seeded(t)
	ctx := client.Context()
	sys := pannier.From(ctx).System("Feature test")
	room, err := sys.Collection("rooms").Where("slug", pannier.Eq, "riverside").First(ctx)
	if err != nil {
		t.Fatal(err)
	}
	b, err := sys.Collection("bookings").Create(ctx, map[string]any{
		"room": room["id"], "check_in": day(70), "check_out": day(74), "guests": 4,
		"guest_name": "The Lovelace family", "guest_email": "family@example.com",
	})
	if err != nil {
		t.Fatal(err)
	}
	if b["total"] != "780.00" {
		t.Errorf("total %v for 4 nights at £195; want 780.00", b["total"])
	}
	if _, err := sys.Collection("bookings").Update(ctx, b["id"].(string), map[string]any{"total": "1.00"}); err == nil {
		t.Error("a total that is not the rate times the nights was accepted")
	}
	if _, err := sys.Collection("rooms").Update(ctx, room["id"].(string), map[string]any{"nightly_rate": "210.00"}); err != nil {
		t.Fatal(err)
	}
	if _, err := sys.Collection("rooms").Publish(ctx, room["id"].(string)); err != nil {
		t.Fatal(err)
	}
	b, err = sys.Collection("bookings").Update(ctx, b["id"].(string), map[string]any{"guest_name": "The Byron family"})
	if err != nil {
		t.Fatal(err)
	}
	if b["total"] != "780.00" {
		t.Errorf("renaming the guest changed the total to %v", b["total"])
	}
	b, err = sys.Collection("bookings").Update(ctx, b["id"].(string), map[string]any{"check_out": day(73)})
	if err != nil {
		t.Fatal(err)
	}
	if b["total"] != "630.00" {
		t.Errorf("total %v for 3 nights at the new £210; want 630.00", b["total"])
	}
}

// A new booking queues the confirmation email, which carries only the
// booking's ID; the job sends it to the guest with the reference and the
// stay. The demo's seeded bookings send nothing.
func TestTheConfirmationEmailIsQueuedAndSent(t *testing.T) {
	client := tests.Seeded(t)
	jobs := queuetest.New(client, queuetest.Only(content.SendConfirmation{}))
	jobs.AssertNothingPushed()
	ref := referenceOf(t, client.WithoutRedirects().Post("/book", details("garden", day(80), day(82), "2", "mail-test-key-000001")).AssertStatus(http.StatusSeeOther))
	b := booking(t, client, ref)
	jobs.AssertPushedTimes[content.SendConfirmation](1)
	jobs.AssertPushed(func(j queuetest.Job[content.SendConfirmation]) bool { return j.Job.BookingID == b["id"] })

	sent := mailtest.New(client)
	client.Attempt(content.SendConfirmation{BookingID: b["id"].(string)}).AssertSucceeded()
	sent.AssertSent(func(m content.Confirmation, e *mail.Email) bool {
		return e.HasTo("ada@example.com") && m.Reference == ref && m.Room == "Garden" && m.Total == "270.00" &&
			strings.Contains(e.Subject, ref) && strings.Contains(e.HTML, "Your stay is booked</h1>") &&
			// Amounts as the site writes them, and where the house is.
			strings.Contains(e.HTML, "2 nights at £135") && strings.Contains(e.HTML, ">£270<") &&
			strings.Contains(e.HTML, "Find us at Mill Lane, Combe Ashley, Devon.") &&
			// The heading greets no one by name: a form filled in with
			// someone else's address does not put words in the house's mouth.
			!strings.Contains(e.HTML, "Ada Lovelace")
	})
}

// One guest email gets maxPerEmail bookings a day; the next is asked to
// write or call, and another email still books.
func TestOneEmailBooksAFewStaysADay(t *testing.T) {
	client := tests.Seeded(t)
	browser := client.WithoutRedirects()
	for i, room := range []string{"garden", "orchard", "hayloft"} {
		browser.Post("/book", details(room, day(100), day(102), "1", "per-email-key-00000"+string(rune('a'+i)))).AssertStatus(http.StatusSeeOther)
	}
	browser.Post("/book", details("riverside", day(100), day(102), "1", "per-email-key-00000d")).
		AssertStatus(http.StatusTooManyRequests).AssertSee("We have already taken several bookings for this email today")
	other := details("riverside", day(100), day(102), "1", "per-email-key-00000e")
	other.Set("guest_email", "grace@example.com")
	browser.Post("/book", other).AssertStatus(http.StatusSeeOther)
	// A day later the first email books again.
	client.Travel(25 * time.Hour)
	browser.Post("/book", details("garden", day(110), day(112), "1", "per-email-key-00000f")).AssertStatus(http.StatusSeeOther)
}

// One address may send the booking form thirty times a day, at ten a
// minute: after thirty sends in a few minutes the next is refused, though
// the minute's limit would let it through.
func TestTheBookingFormHasADailyLimit(t *testing.T) {
	client := tests.Seeded(t)
	form := details("garden", day(0), day(2), "1", "short") // refused by the handler: no booking made
	for i := range 30 {
		client.Post("/book", form).AssertStatus(http.StatusUnprocessableEntity)
		if i%5 == 4 {
			client.Travel(time.Minute)
		}
	}
	client.Post("/book", form).AssertStatus(http.StatusTooManyRequests)
	client.Travel(24 * time.Hour)
	client.Post("/book", form).AssertStatus(http.StatusUnprocessableEntity)
}

// The first step works without JavaScript, as two date fields, and
// carries what the calendar (public/js/booking.js) needs: each room's
// free nights from today, as JSON, and the words it uses. A booked night is
// "0" in its room's nights and in no other.
func TestTheDatesStepCarriesTheCalendar(t *testing.T) {
	client := tests.Seeded(t)
	browser := client.WithoutRedirects()
	referenceOf(t, browser.Post("/book", details("mill", day(20), day(23), "2", "calendar-test-key-0001")).AssertStatus(http.StatusSeeOther))
	page := client.Get("/book").AssertOK().
		AssertSee(`data-calendar`).
		AssertSee(`id="check_in" name="check_in" type="date"`).AssertSee(`id="check_out" name="check_out" type="date"`).
		AssertSee(`<option value="2" selected>2</option>`).AssertSee(`<option value="4">4</option>`).AssertDontSee(`<option value="5">`).
		AssertSee(`data-s-full="fully booked"`).AssertSee(`data-s-range="{in} to {out}: {nights}."`).
		AssertSee(`/js/booking.js?v=`).
		AssertSee("Stays of one to 28 nights, up to a year ahead.").AssertSee("More than 4 of you?")
	var cal struct {
		From  string `json:"from"`
		Last  string `json:"last"`
		Max   int    `json:"max"`
		Rooms []struct {
			Sleeps int    `json:"s"`
			Free   string `json:"f"`
		} `json:"rooms"`
	}
	if err := json.Unmarshal([]byte(between(page.Body, `<script type="application/json" class="cal-data">`, `</script>`)), &cal); err != nil {
		t.Fatalf("the calendar's data: %v", err)
	}
	today := time.Now().UTC().Format(time.DateOnly)
	if cal.From != today || cal.Max != 28 || len(cal.Rooms) != 6 {
		t.Fatalf("calendar from %s, max %d, %d rooms; want %s, 28, 6", cal.From, cal.Max, len(cal.Rooms), today)
	}
	// The rooms are in their order: Mill is the third, and sleeps three.
	mill := cal.Rooms[2]
	if mill.Sleeps != 3 || len(mill.Free) != 366+28 && len(mill.Free) != 365+28 {
		t.Fatalf("Mill sleeps %d with %d nights; want 3, a year and four weeks", mill.Sleeps, len(mill.Free))
	}
	if got := mill.Free[80:83]; got != "000" {
		t.Errorf("Mill's three booked nights are %q; want 000", got)
	}
	if mill.Free[79] != '1' || mill.Free[83] != '1' {
		t.Errorf("Mill's nights around the stay are %q; want free on either side", mill.Free[78:85])
	}
	if cal.Rooms[0].Free[80:83] != "111" {
		t.Errorf("Orchard's nights %q are booked by Mill's stay", cal.Rooms[0].Free[80:83])
	}
}

// The room step lists the rooms free for the stay first, with the price
// of the stay and of a night, then the others with why, and a link to the
// first stay as long that fits in a booked room. The steps that are done
// link back with the stay, and "Your stay" offers to change it.
func TestTheRoomStepPutsTheFreeRoomsFirst(t *testing.T) {
	client := tests.Seeded(t)
	browser := client.WithoutRedirects()
	referenceOf(t, browser.Post("/book", details("orchard", day(20), day(23), "2", "free-first-key-00001")).AssertStatus(http.StatusSeeOther))
	q := "check_in=" + day(21) + "&check_out=" + day(23) + "&guests=2"
	page := client.Get("/book/rooms?" + q).AssertOK().
		AssertSee("5 of 6 rooms free").AssertSee("Not free for your dates").
		AssertSee("£270</b> for 2 nights").AssertSee("£135 a night").
		AssertSee(`<a class="step-link" href="/book?` + strings.ReplaceAll(q, "&", "&amp;") + `"`)
	if free, off := strings.Index(page.Body, `value="garden"`), strings.Index(page.Body, `value="orchard"`); free < 0 || off < free {
		t.Errorf("Orchard, booked, is listed before Garden, free")
	}
	later := "/book/rooms?check_in=" + day(23) + "&amp;check_out=" + day(25) + "&amp;guests=2&amp;room=orchard"
	page.AssertSee(`<a href="` + later + `">Free from ` + mustDay(day(23)) + `</a>`).
		AssertSee(`id="room-orchard" name="room" value="orchard" disabled`)
	// That link shows Orchard chosen for the later stay.
	client.Get("/book/rooms?check_in=" + day(23) + "&check_out=" + day(25) + "&guests=2&room=orchard").AssertOK().
		AssertSee(`value="orchard" checked`).AssertSee("6 of 6 rooms free")
	client.Get("/book/details?" + q + "&room=garden").AssertOK().
		AssertSee("Change the dates").AssertSee("Change the room").
		AssertSee(`<p class="bar-sum"><b>Garden</b> · £270</p>`)
	// No room free at all says what to do.
	for i, room := range []string{"garden", "mill", "hayloft", "dovecote", "riverside"} {
		f := details(room, day(20), day(23), "2", "fill-the-house-key-"+string(rune('a'+i)))
		f.Set("guest_email", room+"@example.com")
		referenceOf(t, browser.Post("/book", f).AssertStatus(http.StatusSeeOther))
	}
	client.Get("/book/rooms?" + q).AssertOK().AssertSee("0 of 6 rooms free").AssertSee("No room is free for all of these nights.")
}

// The confirmation says what happens next: when the room is ready, where
// the house is, and how to change the stay.
func TestTheConfirmationSaysWhatHappensNext(t *testing.T) {
	client := tests.Seeded(t)
	res := client.WithoutRedirects().Post("/book", details("hayloft", day(30), day(32), "2", "what-next-key-000001")).AssertStatus(http.StatusSeeOther)
	in, _ := time.Parse(time.DateOnly, day(30))
	client.Get(res.Header.Get("Location")).AssertOK().
		AssertSee("What happens next").
		AssertSee("We look forward to seeing you on " + in.Format("Monday 2 January 2006") + ". Your room is ready from 3pm.").
		AssertSee("You will find us at Mill Lane, Combe Ashley, Devon.").
		AssertSee(`<a href="mailto:stay@fernhallow.example">`).
		AssertDontSee(`class="step-link"`).AssertDontSee("Change the dates")
}

// between returns the text of s between the first from and the next to.
func between(s, from, to string) string {
	_, rest, ok := strings.Cut(s, from)
	if !ok {
		return ""
	}
	out, _, _ := strings.Cut(rest, to)
	return out
}

// With a worker's queue, the confirmation email waits in Settings → Jobs
// as the job it is (ADR 0050, section 6), by name and never by what it
// carries, until a worker sends it.
func TestTheConfirmationEmailWaitsInTheJobsTool(t *testing.T) {
	client := tests.Seeded(t, laraveltest.Env(map[string]string{"QUEUE_CONNECTION": "database"}))
	ref := referenceOf(t, client.WithoutRedirects().Post("/book", details("garden", day(84), day(86), "2", "jobs-tool-key-000001")).AssertStatus(http.StatusSeeOther))
	b := booking(t, client, ref)

	client.Command("pannier:user owner3@example.com --role admin --password long-enough-password").AssertSuccessful()
	browser := client.NewBrowser()
	browser.From("/admin/login").PostJSON("/admin/login", map[string]any{"email": "owner3@example.com", "password": "long-enough-password"})
	res := browser.Get("/admin/jobs").AssertOK().AssertInertiaMatches(func(props *webtest.JSON) {
		props.Where("overview.queued", func(queued []any) bool {
			for _, q := range queued {
				if m := q.(map[string]any); m["title"] == "content.SendConfirmation" && m["state"] == "ready" {
					return true
				}
			}
			return false
		})
	})
	if strings.Contains(res.Body, b["id"].(string)) {
		t.Fatal("the Jobs tool shows what the job carries")
	}
}

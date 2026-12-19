package feature_test

import (
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/laraveltest"
	"go.laravel.com/mail"
	"go.laravel.com/mailtest"
	"go.laravel.com/webtest"
	"go.laravel.com/workflow"

	"github.com/panniercms/pannier"
	"github.com/panniercms/pannier/payments"
	"github.com/panniercms/pannier/store"

	"github.com/panniercms/pannier/starters/fernhallow/content"
	"github.com/panniercms/pannier/starters/fernhallow/tests"
)

// Held bookings and their deposit (content/holds.go, ADR 0050 phase 4): a
// booking from the site is held while the guest pays the first night on
// the pretend provider's page; its hold's process (Pannier's payments) confirms it when
// the provider's webhook comes, or releases it when the hold runs out.

// release moves the clock past the hold and its grace and runs
// workflow:recover, as the scheduler does every minute: the booking's
// process wakes and releases it.
func release(client *laraveltest.Client) {
	client.Travel(content.BookingPayments.HoldFor + payments.Grace + time.Minute)
	client.Command("workflow:recover").AssertSuccessful()
}

// note is the note of the booking's latest change, and who made it.
func latestChange(t *testing.T, client *laraveltest.Client, id string) (actor, via, job, note string) {
	t.Helper()
	var rows []struct {
		Actor string  `db:"actor_name"`
		Via   string  `db:"via"`
		Job   *string `db:"job"`
		Note  *string `db:"note"`
	}
	err := db.Table("pannier_versions").Join("pannier_changesets", "pannier_changesets.id", "=", "pannier_versions.changeset_id").
		Select("pannier_versions.actor_name", "pannier_changesets.via", "pannier_changesets.job", "pannier_changesets.note").
		WhereEq("pannier_versions.subject_id", id).OrderByDesc("pannier_versions.number").Limit(1).GetInto(client.Context(), &rows)
	if err != nil || len(rows) != 1 {
		t.Fatalf("the booking's latest change: %v, %v", rows, err)
	}
	r := rows[0]
	if r.Job != nil {
		job = *r.Job
	}
	if r.Note != nil {
		note = *r.Note
	}
	return r.Actor, r.Via, job, note
}

// A payment that fails leaves the booking held, and the page says so, with
// Try again and Choose other dates; trying again and paying confirms it.
func TestAFailedPaymentCanBeTriedAgain(t *testing.T) {
	client := tests.Seeded(t)
	ref, page := hold(t, client, details("garden", day(10), day(12), "2", "failed-payment-key-01"))
	back := payOn(t, client, page, false)
	if !strings.Contains(back, "payment=failed") {
		t.Fatalf("a failed payment came back to %q", back)
	}
	if b := booking(t, client, ref); b["status"] != "held" || b["payment_ref"] != nil {
		t.Fatalf("after a failed payment: %v; want still held, unpaid", b)
	}
	client.Get(back).AssertOK().
		AssertSee("Your payment did not go through").
		AssertSee(`role="alert">Nothing was taken. Garden is still held for you until `).
		AssertSee("Choose other dates").AssertSee("Try again")
	payOn(t, client, back, true)
	if b := booking(t, client, ref); b["status"] != "confirmed" || b["deposit"] != "135.00" {
		t.Fatalf("after trying again: %v; want confirmed with the deposit", b)
	}
	client.Get(page).AssertOK().AssertSee("Your room is booked")
}

// notes are the notes of a booking's changes, oldest first.
func notes(t *testing.T, client *laraveltest.Client, id string) []string {
	t.Helper()
	rows, err := db.Table("pannier_versions").Join("pannier_changesets", "pannier_changesets.id", "=", "pannier_versions.changeset_id").
		WhereEq("pannier_versions.subject_id", id).OrderBy("pannier_versions.number").Pluck[*string](client.Context(), "pannier_changesets.note")
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, n := range rows {
		if n != nil {
			out = append(out, *n)
		}
	}
	return out
}

// A hold nobody pays is released once it runs out, by the booking's
// process: the room is free again, the page says the hold has ended, Pay
// sends nobody to the provider, and the provider's page itself has closed.
func TestAnUnpaidHoldIsReleased(t *testing.T) {
	client := tests.Seeded(t)
	ref, page := hold(t, client, details("mill", day(20), day(23), "2", "unpaid-hold-key-00001"))
	// The provider's page, opened and left.
	body := client.Get(page).AssertOK().Body
	action := unescape(between(body, `<form class="stepform" method="post" action="`, `"`))
	checkout := client.WithoutRedirects().Post(action, nil).AssertStatus(http.StatusSeeOther).Header.Get("Location")
	// Someone else cannot have the room meanwhile.
	other := details("mill", day(21), day(24), "2", "unpaid-hold-key-00002")
	other.Set("guest_email", "grace@example.com")
	client.WithoutRedirects().Post("/book", other).AssertUnprocessable().AssertSee("Sorry, Mill has just been booked by someone else")

	release(client)
	b := booking(t, client, ref)
	if b["status"] != "released" {
		t.Fatalf("after the hold ran out: %v; want released", b)
	}
	actor, via, job, note := latestChange(t, client, b["id"].(string))
	if actor != "Payments" || via != "workflow" || job != "pannier.payments.hold" || note != "Not paid within 30 minutes." {
		t.Errorf("the release was recorded as %q via %q (%q), note %q", actor, via, job, note)
	}
	client.Get(page).AssertOK().
		AssertSee("Your hold has ended").AssertSee("We held Mill for you for a while, but the deposit did not reach us in time, so we have let the room go. Nothing was taken.").
		AssertSee("Book again").AssertDontSee("Pay the").AssertDontSee("Deposit today").AssertDontSee("Pay on arrival")
	if back := client.WithoutRedirects().Post(action, nil).AssertStatus(http.StatusSeeOther).Header.Get("Location"); !strings.HasPrefix(back, "http://example.com/book/stay/"+ref+"?") {
		t.Errorf("Pay after the hold went to %q", back)
	}
	u, _ := url.Parse(checkout)
	client.Get(u.RequestURI()).AssertStatus(http.StatusGone).AssertSee("This payment page has expired")
	// The room is free again.
	hold(t, client, other)
}

// Two guests after one room: the first holds it while paying, so the
// second is told it has just been taken, before and after the first pays.
func TestTwoGuestsRaceForOneRoom(t *testing.T) {
	client := tests.Seeded(t)
	_, first := hold(t, client, details("hayloft", day(30), day(33), "2", "race-first-key-00001"))
	second := details("hayloft", day(31), day(34), "2", "race-second-key-0001")
	second.Set("guest_email", "grace@example.com")
	client.WithoutRedirects().Post("/book", second).AssertUnprocessable().
		AssertSee("Sorry, Hayloft has just been booked by someone else for these dates.")
	// The room step shows it booked while it is held.
	client.Get("/book/rooms?check_in=" + day(31) + "&check_out=" + day(34) + "&guests=2").AssertOK().
		AssertSee(`id="room-hayloft" name="room" value="hayloft" disabled`)
	payOn(t, client, first, true)
	second.Set("key", "race-second-key-0002")
	client.WithoutRedirects().Post("/book", second).AssertUnprocessable()
}

// Choose other dates gives the room up at once: the process releases it,
// saying why, and the guest is back on the first step with the same stay.
func TestChoosingOtherDatesReleasesTheHold(t *testing.T) {
	client := tests.Seeded(t)
	ref, page := hold(t, client, details("dovecote", day(40), day(42), "2", "other-dates-key-00001"))
	back := payOn(t, client, page, false)
	body := client.Get(back).AssertOK().Body
	action := ""
	for _, part := range strings.Split(body, `action="`)[1:] {
		if a, _, _ := strings.Cut(part, `"`); strings.Contains(a, "/release?") {
			action = unescape(a)
		}
	}
	client.WithoutRedirects().Post(action, nil).AssertStatus(http.StatusSeeOther).
		AssertHeader("Location", "/book?check_in="+day(40)+"&check_out="+day(42)+"&guests=2")
	b := booking(t, client, ref)
	if b["status"] != "released" {
		t.Fatalf("after Choose other dates: %v; want released", b)
	}
	if _, _, _, note := latestChange(t, client, b["id"].(string)); note != "The guest chose other dates." {
		t.Errorf("note %q", note)
	}
}

// A payment that reaches the site after the hold was released, such as
// one from a second tab, is refunded, and the booking records both
// references.
func TestALatePaymentIsRefunded(t *testing.T) {
	client := tests.Seeded(t)
	ref, _ := hold(t, client, details("orchard", day(50), day(52), "2", "late-payment-key-0001"))
	release(client)
	b := booking(t, client, ref)
	paid := providerPaid(t, client, b, "145.00", time.Now())
	sendEvent(t, client, paid).AssertNoContent()
	b = booking(t, client, ref)
	if b["status"] != "released" || b["payment_ref"] != paid || !strings.HasPrefix(stringOf(b["refund_ref"]), "fr_") {
		t.Fatalf("after a late payment: %v; want released, paid and refunded", b)
	}
	if n := notes(t, client, b["id"].(string)); !slices.Contains(n, "Paid after the hold had ended, and refunded.") {
		t.Errorf("notes %q", n)
	}
	client.Get(guestLink(t, client, ref)).AssertOK().
		AssertSee("A payment reached us when the room could no longer be held for you, so we have refunded it in full.")
}

// A hold whose process is gone (cancelled in Settings → Jobs, say) is not
// left on the room: Choose other dates releases it itself, and the
// schedule's sweep releases one nobody gives up.
func TestAHoldWithoutItsProcessIsReleased(t *testing.T) {
	client := tests.Seeded(t)
	first, page := hold(t, client, details("orchard", day(120), day(122), "2", "no-process-key-000001"))
	cancelProcess(t, client, first)
	back := payOn(t, client, page, false)
	body := client.Get(back).AssertOK().Body
	action := ""
	for _, part := range strings.Split(body, `action="`)[1:] {
		if a, _, _ := strings.Cut(part, `"`); strings.Contains(a, "/release?") {
			action = unescape(a)
		}
	}
	client.WithoutRedirects().Post(action, nil).AssertStatus(http.StatusSeeOther)
	if b := booking(t, client, first); b["status"] != "released" {
		t.Fatalf("Choose other dates without a process left %v", b["status"])
	}

	other := details("garden", day(120), day(122), "2", "no-process-key-000002")
	other.Set("guest_email", "grace@example.com")
	second, _ := hold(t, client, other)
	cancelProcess(t, client, second)
	client.Travel(content.BookingPayments.HoldFor + payments.Grace + 5*time.Minute)
	if err := payments.Sweep(client.Context()); err != nil {
		t.Fatal(err)
	}
	if b := booking(t, client, second); b["status"] != "held" {
		t.Fatalf("released %v before the sweep's margin", b["status"])
	}
	client.Travel(10 * time.Minute)
	if err := payments.Sweep(client.Context()); err != nil {
		t.Fatal(err)
	}
	b := booking(t, client, second)
	if actor, _, _, _ := latestChange(t, client, b["id"].(string)); b["status"] != "released" || actor != "Holds sweep" {
		t.Fatalf("the sweep left %v, by %q", b["status"], actor)
	}
}

// cancelProcess cancels a booking's process, as Cancel in Settings → Jobs.
func cancelProcess(t *testing.T, client *laraveltest.Client, ref string) {
	t.Helper()
	ctx := client.Context()
	runs, err := workflow.Runs(ctx, workflow.Filter{Workflow: "pannier.payments.hold", Attributes: map[string]string{"booking": ref}})
	if err != nil || len(runs) != 1 {
		t.Fatalf("the process of %s: %v, %v", ref, runs, err)
	}
	if ok, err := workflow.Cancel(ctx, runs[0].ID, "test"); !ok || err != nil {
		t.Fatalf("cancel: %v, %v", ok, err)
	}
}

func stringOf(v any) string {
	s, _ := v.(string)
	return s
}

func unescape(s string) string { return strings.ReplaceAll(s, "&amp;", "&") }

// Only the payments' process moves a hold: nobody confirms or releases one
// by editing it, and a released booking stays released.
func TestHoldsBelongToThePayments(t *testing.T) {
	client := tests.Seeded(t)
	owner := apiAs(t, client, "owner@example.com", "admin")
	ref, _ := hold(t, client, details("riverside", day(60), day(62), "2", "holds-rule-key-000001"))
	b := booking(t, client, ref)
	owner.PatchJSON("/api/v1/bookings/"+b["id"].(string), map[string]any{"status": "confirmed"}).AssertInvalid("status")
	release(client)
	ctx := client.Context()
	_, err := pannier.From(ctx).System("Feature test").Collection("bookings").Update(ctx, b["id"].(string), map[string]any{"status": "confirmed"})
	var invalid *store.InvalidError
	if !errors.As(err, &invalid) || !slices.Contains(invalid.Errors.Messages("status"), "A booking is released only from held, and stays released.") {
		t.Errorf("bringing back a released booking gave %v", err)
	}
	// No action applies to a held or released booking.
	run(owner, b, content.CancelBooking, nil).AssertStatus(409)
}

// Refund deposit gives the deposit back through the provider and records
// its reference; the booking is otherwise unchanged. It is the owner's,
// not the front desk's, and applies once, to a paid deposit.
func TestRefundDeposit(t *testing.T) {
	client := tests.Seeded(t)
	frontDesk(t, client)
	desk := apiAs(t, client, "desk@example.com", "front-desk")
	owner := apiAs(t, client, "owner@example.com", "admin")
	ref, _ := book(t, client, details("garden", day(70), day(73), "2", "refund-deposit-key-01"))
	b := booking(t, client, ref)

	run(desk, b, content.RefundDeposit, nil).AssertForbidden()
	run(owner, b, content.RefundDeposit, nil).AssertOK().AssertJSONPath("data.status", "confirmed")
	b = booking(t, client, ref)
	if !strings.HasPrefix(stringOf(b["refund_ref"]), "fr_") || b["deposit"] != "135.00" {
		t.Fatalf("after Refund deposit: %v", b)
	}
	run(owner, b, content.RefundDeposit, nil).AssertStatus(409)
	// A booking made in the admin took no deposit: nothing to refund.
	run(owner, bookingWith(t, client, "confirmed"), content.RefundDeposit, nil).AssertStatus(409)
}

// The pre-arrival email goes two days before a stay, at 09:00 in the
// house's time zone (the server's), once: the task run again, or the job
// tried again, sends nothing more.
func TestThePreArrivalEmailGoesOnce(t *testing.T) {
	client := tests.Seeded(t)
	ctx := client.Context()
	// Far from the seeded stays, at 09:00 the house's time.
	now := time.Now().In(time.Local).AddDate(0, 0, 200)
	nine := time.Date(now.Year(), now.Month(), now.Day(), 9, 0, 0, 0, time.Local)
	arrive := time.Date(now.Year(), now.Month(), now.Day()+2, 0, 0, 0, 0, time.UTC).Format(time.DateOnly)
	leave := time.Date(now.Year(), now.Month(), now.Day()+4, 0, 0, 0, 0, time.UTC).Format(time.DateOnly)
	room, err := pannier.From(ctx).System("Feature test").Collection("rooms").Where("slug", pannier.Eq, "orchard").First(ctx)
	if err != nil {
		t.Fatal(err)
	}
	b, err := pannier.From(ctx).System("Feature test").Collection("bookings").Create(ctx, map[string]any{
		"room": room["id"], "check_in": arrive, "check_out": leave, "guests": 2, "guest_name": "Ada Lovelace", "guest_email": "ada@example.com",
	})
	if err != nil {
		t.Fatal(err)
	}
	client.TravelTo(nine)
	sent := mailtest.New(client)
	if err := content.QueuePreArrivalMail(client.Context()); err != nil {
		t.Fatal(err)
	}
	sent.AssertSentTimes[content.PreArrival](1)
	sent.AssertSent(func(m content.PreArrival, e *mail.Email) bool {
		return e.HasTo("ada@example.com") && strings.HasPrefix(e.Subject, "See you on ") &&
			strings.Contains(e.HTML, "See you in two days</h1>") && strings.Contains(e.HTML, "Your stay in Orchard starts on") &&
			strings.Contains(e.HTML, "Your room is ready from 3pm, and we ask you to leave it by 11am") &&
			strings.Contains(e.HTML, "To pay on arrival: £290.")
	})
	actor, via, job, _ := latestChange(t, client, b["id"].(string))
	if actor != "Pre-arrival email" || via != "job" || !strings.HasSuffix(job, "/content.SendPreArrival") {
		t.Errorf("the email was recorded as %q via %q (%q)", actor, via, job)
	}
	// Again the same morning: nothing more.
	client.Travel(10 * time.Minute)
	if err := content.QueuePreArrivalMail(client.Context()); err != nil {
		t.Fatal(err)
	}
	client.Attempt(content.SendPreArrival{BookingID: b["id"].(string)}).AssertSucceeded()
	sent.AssertSentTimes[content.PreArrival](1)
}

// The arrivals report goes to the house at 06:00 with today's arrivals.
func TestTheArrivalsReport(t *testing.T) {
	client := tests.Seeded(t)
	ctx := client.Context()
	now := time.Now().In(time.Local).AddDate(0, 0, 220)
	six := time.Date(now.Year(), now.Month(), now.Day(), 6, 0, 0, 0, time.Local)
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	room, err := pannier.From(ctx).System("Feature test").Collection("rooms").Where("slug", pannier.Eq, "mill").First(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pannier.From(ctx).System("Feature test").Collection("bookings").Create(ctx, map[string]any{
		"room": room["id"], "check_in": today.Format(time.DateOnly), "check_out": today.AddDate(0, 0, 2).Format(time.DateOnly),
		"guests": 3, "guest_name": "The Byrons", "guest_email": "byron@example.com", "arrival_note": "After dark",
	}); err != nil {
		t.Fatal(err)
	}
	client.TravelTo(six)
	sent := mailtest.New(client)
	if err := content.AtHouseTime("arrivals", 6, 0, content.SendArrivalsReport)(client.Context()); err != nil {
		t.Fatal(err)
	}
	sent.AssertSent(func(m content.Arrivals, e *mail.Email) bool {
		return e.HasTo("stay@fernhallow.example") && len(m.Guests) == 1 && m.Guests[0].Room == "Mill" &&
			e.Subject == "Arrivals "+today.Format("Mon 2 Jan")+": 1 booking" &&
			strings.Contains(e.HTML, "The Byrons, 3 guests") && strings.Contains(e.HTML, "“After dark”")
	})
}

// A booking's history says which changes the process made and which the
// email jobs did, with the names they write under.
func TestHistoryNamesTheProcessAndTheJobs(t *testing.T) {
	client := tests.Seeded(t)
	ref, _ := book(t, client, details("orchard", day(110), day(112), "2", "history-names-key-001"))
	b := booking(t, client, ref)
	var rows []struct {
		Actor string  `db:"actor_name"`
		Via   string  `db:"via"`
		Job   *string `db:"job"`
	}
	if err := db.Table("pannier_versions").Join("pannier_changesets", "pannier_changesets.id", "=", "pannier_versions.changeset_id").
		Select("pannier_versions.actor_name", "pannier_changesets.via", "pannier_changesets.job").
		WhereEq("pannier_versions.subject_id", b["id"]).OrderBy("pannier_versions.number").GetInto(client.Context(), &rows); err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, r := range rows {
		job := ""
		if r.Job != nil {
			job = *r.Job
		}
		// A job is named by its package path, which is the site's own module
		// once the starter is installed: compare only the last part.
		got = append(got, r.Actor+"|"+r.Via+"|"+job[strings.LastIndex(job, "/")+1:])
	}
	want := []string{"Booking page|local|", "Payments|workflow|pannier.payments.hold", "Confirmation email|job|content.SendConfirmation"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("history %v; want %v", got, want)
	}
}

// Settings → Jobs lists the processes of held bookings, waiting for their
// deposit, and the timeline shows held bookings in their own colour.
func TestTheAdminShowsHolds(t *testing.T) {
	client := tests.Seeded(t)
	// In the timeline's two weeks, on nights the seeded stays leave free.
	soon := func(n int) string { return time.Now().UTC().AddDate(0, 0, n).Format(time.DateOnly) }
	hold(t, client, details("dovecote", soon(1), soon(2), "1", "admin-holds-key-00001"))
	client.Command("pannier:user owner4@example.com --role admin --password long-enough-password").AssertSuccessful()
	browser := client.NewBrowser()
	browser.From("/admin/login").PostJSON("/admin/login", map[string]any{"email": "owner4@example.com", "password": "long-enough-password"})
	browser.Get("/admin/jobs?tab=processes").AssertOK().AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("overview.workflows", true).Where("overview.runs", func(runs []any) bool {
			for _, r := range runs {
				if m := r.(map[string]any); m["workflow"] == "pannier.payments.hold" && m["status"] == "waiting" {
					return true
				}
			}
			return false
		}).Etc()
	})
	browser.Get("/admin/collections/bookings").AssertOK().AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("collection.fields.5.tones.held", "warning").
			Where("list.timeline.bars", func(bars []any) bool {
				for _, b := range bars {
					if m := b.(map[string]any); m["tone"] == "held" {
						return true
					}
				}
				return false
			}).Etc()
	})
}

package feature_test

import (
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/httpclienttest"
	"go.laravel.com/laraveltest"
	"go.laravel.com/mail"
	"go.laravel.com/mailtest"

	"github.com/panniercms/pannier"
	"github.com/panniercms/pannier/payments"

	"github.com/panniercms/pannier/starters/fernhallow/content"
	"github.com/panniercms/pannier/starters/fernhallow/tests"
)

// The payments' second re-review (2026-12-18): a kept email is never sent
// to an address corrected since; a refund counts only once the provider
// says it is done, and is recorded on the booking with its payment. Two
// edits of one booking at once on PostgreSQL are core's
// (store.TestConcurrentEditsReadTheRecordInTurn).

// keepUnsent puts an email back as kept and not sent, as if its job had
// stopped after the mailer failed.
func keepUnsent(t *testing.T, client *laraveltest.Client, e *mail.Email) {
	t.Helper()
	kept, err := json.Marshal(e)
	if err != nil {
		t.Fatal(err)
	}
	if n, err := db.Table("pannier_mail_deliveries").WhereEq("id", e.ID).Update(client.Context(), db.Values{"sent_at": nil, "email": string(kept)}); err != nil || n != 1 {
		t.Fatalf("keeping email %s: %d rows, %v", e.ID, n, err)
	}
}

// keptEmail is how an email's delivery stands: its ID, whether its words
// are kept, and whether it was given up.
func keptEmail(t *testing.T, client *laraveltest.Client, key string) (id string, kept, suppressed bool) {
	t.Helper()
	var row struct {
		ID         string     `db:"id"`
		Email      *string    `db:"email"`
		Suppressed *time.Time `db:"suppressed_at"`
	}
	if err := db.Table("pannier_mail_deliveries").Select("id", "email", "suppressed_at").WhereEq("key", key).FirstInto(client.Context(), &row); err != nil {
		t.Fatalf("email %s: %v", key, err)
	}
	return row.ID, row.Email != nil, row.Suppressed != nil
}

// sentTo lists the addresses of the emails sent since n.
func sentTo(sent *mailtest.Fake, n int) []string {
	var out []string
	for _, e := range sent.Emails()[n:] {
		for _, a := range e.To {
			out = append(out, a.Email)
		}
	}
	return out
}

// Re-review 2, finding 1: an email kept for a retry goes only to the
// address and the booking it was made for. The guest corrects their email
// while the confirmation waits: the retry sends a new email, with an ID
// of its own, to the corrected address, and nothing to the old one. A
// booking cancelled while its email waits gets none, and the words kept
// are dropped. The arrivals report kept for an address the house has
// changed since goes to the new one.
func TestAKeptEmailGoesOnlyWhereItIsMeant(t *testing.T) {
	client := tests.Seeded(t)
	ctx := client.Context()
	sys := pannier.From(ctx).System("Feature test")
	sent := mailtest.New(client)
	ref, _ := book(t, client, details("garden", day(100), day(102), "2", "kept-email-key-0000001"))
	id := booking(t, client, ref)["id"].(string)
	first := sent.Sent[content.Confirmation]()
	if len(first) != 1 {
		t.Fatalf("the confirmation: %d emails", len(first))
	}
	key := id + ".confirmation"
	keepUnsent(t, client, first[0].Email)
	if _, err := sys.Collection(content.Bookings.Name).Update(ctx, id, map[string]any{"guest_email": "ada.lovelace@example.org", "confirmation_sent": nil}); err != nil {
		t.Fatal(err)
	}
	n := len(sent.Emails())
	client.Attempt(content.SendConfirmation{BookingID: id}).AssertSucceeded()
	to := sentTo(sent, n)
	again := sent.Emails()[len(sent.Emails())-1]
	if len(to) != 1 || to[0] != "ada.lovelace@example.org" || again.ID == first[0].ID {
		t.Fatalf("the retry after the guest corrected their email went to %v, ID %s (the first was %s)", to, again.ID, first[0].ID)
	}
	if got, kept, _ := keptEmail(t, client, key); got != again.ID || kept {
		t.Errorf("the delivery after the retry: ID %s, words kept %v; want %s, none", got, kept, again.ID)
	}

	// Kept again, and the booking cancelled meanwhile: nothing goes, and
	// the words are dropped.
	keepUnsent(t, client, again)
	if _, err := sys.Collection(content.Bookings.Name).Update(ctx, id, map[string]any{"status": "cancelled", "confirmation_sent": nil}); err != nil {
		t.Fatal(err)
	}
	n = len(sent.Emails())
	client.Attempt(content.SendConfirmation{BookingID: id}).AssertSucceeded()
	if to := sentTo(sent, n); len(to) != 0 {
		t.Errorf("a cancelled booking's kept email went to %v", to)
	}
	if _, kept, suppressed := keptEmail(t, client, key); kept || !suppressed {
		t.Errorf("a cancelled booking's kept email: words kept %v, given up %v", kept, suppressed)
	}

	// The arrivals report, kept for the house's old address.
	now := time.Now().In(time.Local).AddDate(0, 0, 330)
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	room, err := sys.Collection(content.Rooms.Name).Where("slug", pannier.Eq, "mill").First(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := sys.Collection(content.Bookings.Name).Create(ctx, map[string]any{
		"room": room["id"], "check_in": today.Format(time.DateOnly), "check_out": today.AddDate(0, 0, 2).Format(time.DateOnly),
		"guests": 2, "guest_name": "The Byrons", "guest_email": "byron@example.com",
	}); err != nil {
		t.Fatal(err)
	}
	client.TravelTo(time.Date(now.Year(), now.Month(), now.Day(), 6, 0, 0, 0, time.Local))
	if err := content.SendArrivalsReport(client.Context()); err != nil {
		t.Fatal(err)
	}
	report := sent.Emails()[len(sent.Emails())-1]
	if !report.HasTo("stay@fernhallow.example") {
		t.Fatalf("the report went to %v", report.To)
	}
	keepUnsent(t, client, report)
	settings, err := sys.Single(content.Settings.Name).Get(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := sys.Collection(content.Settings.Name).Update(ctx, settings["id"].(string), map[string]any{"email": "desk@fernhallow.example"}); err != nil {
		t.Fatal(err)
	}
	n = len(sent.Emails())
	if err := content.SendArrivalsReport(client.Context()); err != nil {
		t.Fatal(err)
	}
	to = sentTo(sent, n)
	if len(to) != 1 || to[0] != "desk@fernhallow.example" || sent.Emails()[n].ID == report.ID {
		t.Errorf("the report kept for the old address went to %v", to)
	}
}

// refuseRefunds makes the pretend provider refuse refunds of a payment for
// now, as an outage would (a trigger refuses its refund's write), or, with
// amount "", lets it refund again. amount is kept for the callers' sake:
// any other value refuses.
func refuseRefunds(t *testing.T, client *laraveltest.Client, payment, amount string) {
	t.Helper()
	name := "refuse_" + strings.NewReplacer("-", "_", ".", "_").Replace(payment)
	var queries []string
	switch pg := os.Getenv("PANNIER_TEST_DATABASE_URL") != ""; {
	case amount != "" && pg:
		queries = []string{
			"CREATE FUNCTION " + name + "() RETURNS trigger AS $$ BEGIN RAISE EXCEPTION 'refused'; END $$ LANGUAGE plpgsql",
			"CREATE TRIGGER " + name + " BEFORE UPDATE OF refund_id ON fakepay_payments FOR EACH ROW WHEN (NEW.id = '" + payment + "') EXECUTE FUNCTION " + name + "()",
		}
	case amount != "":
		queries = []string{"CREATE TRIGGER " + name + " BEFORE UPDATE OF refund_id ON fakepay_payments WHEN NEW.id = '" + payment + "' BEGIN SELECT RAISE(ABORT, 'refused'); END"}
	case pg:
		queries = []string{"DROP TRIGGER " + name + " ON fakepay_payments", "DROP FUNCTION " + name + "()"}
	default:
		queries = []string{"DROP TRIGGER " + name}
	}
	for _, q := range queries {
		if _, err := db.Exec(client.Context(), q); err != nil {
			t.Fatal(err)
		}
	}
}

// Re-review 2, finding 3: the guest's page counts a refund only once the
// provider has made it. A payment for another amount whose refund the
// provider has not made says it is being refunded, offers no Pay, and Pay
// sends nobody to the provider; once it is made, the page says so and
// offers Pay. A refund the provider cannot make says so, with the house's
// address, and still no Pay. A deposit whose refund is not done still
// counts in the balance, on the page and in the emails.
func TestARefundCountsOnceItIsDone(t *testing.T) {
	client := tests.Seeded(t)
	ref, page := hold(t, client, details("orchard", day(110), day(112), "2", "refund-counts-key-00001"))
	cancelProcess(t, client, ref)
	b := booking(t, client, ref)
	wrong := providerPaid(t, client, b, "99.00", date.Now(client.Context()))
	refuseRefunds(t, client, wrong, "98.00")
	if res := sendEvent(t, client, wrong); res.Status != http.StatusInternalServerError {
		t.Errorf("a refund the provider refused: the webhook answered %d; want 500", res.Status)
	}
	back := guestLink(t, client, ref, "payment", "done")
	client.Get(back).AssertOK().AssertSee("We are refunding your payment").AssertSee(`data-state="refunding"`).
		AssertDontSee("We have refunded your payment").AssertDontSee("Pay the £145 deposit")
	payPage, err := content.GuestLink(client.Context(), "book.pay", booking(t, client, ref))
	if err != nil {
		t.Fatal(err)
	}
	if to := client.WithoutRedirects().Post(payPage, nil).AssertStatus(http.StatusSeeOther).Header.Get("Location"); strings.Contains(to, "/fakepay/") {
		t.Errorf("Pay while a refund is not done went to %q", to)
	}
	// The provider makes it: the page says so, and offers Pay again.
	refuseRefunds(t, client, wrong, "")
	client.Travel(2 * time.Minute)
	if err := payments.Sweep(client.Context()); err != nil {
		t.Fatal(err)
	}
	client.Get(back).AssertOK().AssertSee("We have refunded your payment").AssertSee("Pay the £145 deposit")

	// A refund the provider cannot make (it no longer knows the payment).
	other := providerPaid(t, client, booking(t, client, ref), "98.00", date.Now(client.Context()))
	// Recorded while the provider has it (its refund refused for now);
	// then it loses it, and the sweep's asking again is told so.
	refuseRefunds(t, client, other, "97.00")
	if res := sendEvent(t, client, other); res.Status != http.StatusInternalServerError {
		t.Errorf("a refund the provider refused: the webhook answered %d; want 500", res.Status)
	}
	if _, err := db.Table("fakepay_payments").WhereEq("id", other).Delete(client.Context()); err != nil {
		t.Fatal(err)
	}
	if err := payments.Sweep(client.Context()); !errors.Is(err, payments.ErrRefundNotMade) {
		t.Errorf("a refund the provider could not make: %v; want ErrRefundNotMade", err)
	}
	client.Get(page).AssertOK().AssertSee("We could not refund your payment").AssertSee("stay@fernhallow.example").
		AssertDontSee("Pay the £145 deposit")

	// A confirmed stay's deposit, its refund not done yet.
	ref2, page2 := book(t, client, details("garden", day(120), day(122), "2", "refund-counts-key-00002"))
	b2 := booking(t, client, ref2)
	paid := stringOf(b2["payment_ref"])
	refuseRefunds(t, client, paid, "1.00")
	owner := apiAs(t, client, "owner@example.com", "admin")
	run(owner, b2, content.RefundDeposit, nil).AssertOK()
	client.Get(page2).AssertOK().AssertSee("We are refunding your deposit").AssertSee("Deposit paid").AssertSee(">£135<")
	b2 = booking(t, client, ref2)
	if c := content.NewConfirmation(b2, nil); c.Deposit != "135.00" || c.Balance != "135.00" {
		t.Errorf("the email of a stay whose deposit's refund is not done: deposit %q, balance %q; want 135.00, 135.00", c.Deposit, c.Balance)
	}
	refuseRefunds(t, client, paid, "")
	if err := payments.Sweep(client.Context()); err != nil {
		t.Fatal(err)
	}
	client.Get(page2).AssertOK().AssertDontSee("We are refunding your deposit").AssertDontSee("Deposit paid").AssertSee(">£270<")
}

// Re-review 2, finding 3, the late delivery: a hold whose payment page was
// paid but whose payment has not reached the site when it is released
// does not say nothing was taken; a hold whose page was closed unpaid
// does.
func TestAReleasedHoldSaysNothingWasTakenOnlyWhenItKnows(t *testing.T) {
	client := tests.Seeded(t)
	ref, page := hold(t, client, details("hayloft", day(130), day(132), "2", "late-delivery-key-00001"))
	checkout := openCheckout(t, client, page)
	// The guest pays at the last moment; the webhook is held up: its
	// delivery fails, as an outage would, and nothing leaves the test.
	tests.HTTP(client).Respond("example.com/webhooks/fakepay", httpclienttest.Status(http.StatusServiceUnavailable))
	client.WithoutRedirects().Post("/fakepay/checkout/pay", map[string][]string{"id": {strings.TrimPrefix(checkout, "/fakepay/checkout?id=")}}).
		AssertStatus(http.StatusSeeOther)
	release(client)
	tests.HTTP(client).AssertSent(func(req *httpclienttest.Request) bool {
		return strings.HasSuffix(req.URL, "/webhooks/fakepay")
	})
	if b := booking(t, client, ref); b["status"] != "released" {
		t.Fatalf("the hold: %v", b["status"])
	}
	client.Get(page).AssertOK().AssertSee("Your hold has ended").AssertSee("No payment has reached us").AssertDontSee("Nothing was taken")
}

// Re-review 2, finding 4: a refund the provider has made is recorded on
// the payment and on its booking together, so the emails and the arrivals
// report never count a deposit that was returned. Recorded on the payment
// only (before both went in one transaction), the sweep records it on the
// booking.
func TestARefundIsRecordedOnTheBookingToo(t *testing.T) {
	client := tests.Seeded(t)
	ctx := client.Context()
	ref, _ := book(t, client, details("garden", day(140), day(142), "2", "refund-booking-key-0001"))
	b := booking(t, client, ref)
	paid := stringOf(b["payment_ref"])
	owner := apiAs(t, client, "owner@example.com", "admin")
	// The booking's write fails once the provider has refunded (a trigger
	// refuses it): the payment is not recorded as refunded either, so the
	// sweep asks again.
	refuse := []string{"CREATE TRIGGER refuse_refund BEFORE UPDATE OF refund_ref ON bookings BEGIN SELECT RAISE(ABORT, 'refused'); END"}
	allow := []string{"DROP TRIGGER refuse_refund"}
	if os.Getenv("PANNIER_TEST_DATABASE_URL") != "" {
		refuse = []string{
			"CREATE FUNCTION refuse_refund() RETURNS trigger AS $$ BEGIN RAISE EXCEPTION 'refused'; END $$ LANGUAGE plpgsql",
			"CREATE TRIGGER refuse_refund BEFORE UPDATE OF refund_ref ON bookings FOR EACH ROW EXECUTE FUNCTION refuse_refund()",
		}
		allow = []string{"DROP TRIGGER refuse_refund ON bookings", "DROP FUNCTION refuse_refund()"}
	}
	for _, q := range refuse {
		if _, err := db.Exec(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	run(owner, b, content.RefundDeposit, nil).AssertOK()
	made := refundOf(t, client, paid)
	var status string
	if err := db.Table("pannier_payments").Select("refund_status").WhereEq("id", paid).FirstInto(ctx, &status); err != nil {
		t.Fatal(err)
	}
	if b = booking(t, client, ref); made == "" || b["refund_ref"] != nil || status != "decided" {
		t.Fatalf("the booking's write refused: provider refund %q, booking's %v, payment's refund %q; want made, none, decided", made, b["refund_ref"], status)
	}
	for _, q := range allow {
		if _, err := db.Exec(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	if err := payments.Sweep(client.Context()); err != nil {
		t.Fatal(err)
	}
	if b = booking(t, client, ref); b["refund_ref"] != made {
		t.Fatalf("after the sweep: booking's refund %v; want %s", b["refund_ref"], made)
	}
	// The booking loses it, as when the two were written apart and the
	// second write failed.
	if _, err := db.Table(content.Bookings.Name).WhereEq("id", b["id"]).Update(ctx, db.Values{"refund_ref": nil}); err != nil {
		t.Fatal(err)
	}
	if c := content.NewConfirmation(booking(t, client, ref), nil); c.Balance != "135.00" {
		t.Fatalf("the setup: balance %q", c.Balance)
	}
	if err := payments.Sweep(client.Context()); err != nil {
		t.Fatal(err)
	}
	b = booking(t, client, ref)
	if c := content.NewConfirmation(b, nil); b["refund_ref"] != made || c.Balance != "270.00" || c.Deposit != "" {
		t.Errorf("after the sweep: booking's refund %v (want %s), balance %q (want 270.00), deposit %q", b["refund_ref"], made, c.Balance, c.Deposit)
	}
}

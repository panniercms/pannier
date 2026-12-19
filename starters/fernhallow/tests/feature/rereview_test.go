package feature_test

import (
	"encoding/json"
	"html"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/laraveltest"
	"go.laravel.com/mailtest"

	"github.com/panniercms/pannier"
	"github.com/panniercms/pannier/payments"
	"github.com/panniercms/pannier/store"

	"github.com/panniercms/pannier/starters/fernhallow/content"
	"github.com/panniercms/pannier/starters/fernhallow/tests"
)

// The payments re-review of 2026-12-18: a booking's links, checkouts and
// payments are bound to its revision; a refund is a decision recorded
// before the provider is asked; the hold's grace holds in either order and
// the guest's page says what is recorded; a confirmation checks the room
// again; each email delivery has its own ID and keeps its words.

// openCheckout presses the booking page's Pay button and returns the
// provider's page it leads to, without paying.
func openCheckout(t *testing.T, client *laraveltest.Client, page string) string {
	t.Helper()
	body := client.Get(page).AssertOK().Body
	action := ""
	for _, part := range strings.Split(body, `action="`)[1:] {
		if a, _, _ := strings.Cut(part, `"`); strings.Contains(a, "/pay?") {
			action = html.UnescapeString(a)
		}
	}
	checkout := client.WithoutRedirects().Post(action, nil).AssertStatus(http.StatusSeeOther).Header.Get("Location")
	u, err := url.Parse(checkout)
	if err != nil || u.Path != "/fakepay/checkout" {
		t.Fatalf("Pay went to %q", checkout)
	}
	return u.RequestURI()
}

// setRoom changes a room's published values.
func setRoom(t *testing.T, client *laraveltest.Client, slug string, values map[string]any) {
	t.Helper()
	ctx := client.Context()
	sys := pannier.From(ctx).System("Feature test")
	room, err := sys.Collection(content.Rooms.Name).Where("slug", pannier.Eq, slug).First(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := sys.Collection(content.Rooms.Name).Update(ctx, room["id"].(string), values); err != nil {
		t.Fatal(err)
	}
	if _, err := sys.Collection(content.Rooms.Name).Publish(ctx, room["id"].(string)); err != nil {
		t.Fatal(err)
	}
}

// Re-review 1: the booking form sent again with its key, after the house
// gave its booking to another guest, gets no link to it: it says the
// booking has changed, and shows nothing of the new guest.
func TestTheBookingFormSentAgainGetsNoLinkToAChangedBooking(t *testing.T) {
	client := tests.Seeded(t)
	form := details("garden", day(200), day(202), "2", "replay-reassigned-key-1")
	ref, _ := hold(t, client, form)
	owner := apiAs(t, client, "owner@example.com", "admin")
	owner.PatchJSON("/api/v1/bookings/"+booking(t, client, ref)["id"].(string), map[string]any{"guest_name": "Grace Hopper", "guest_email": "grace@example.com"}).AssertOK()
	res := client.WithoutRedirects().Post("/book", form).AssertStatus(http.StatusConflict).
		AssertSee("the booking it made has changed since").AssertDontSee("Grace Hopper").AssertDontSee("/book/stay/")
	if loc := res.Header.Get("Location"); loc != "" {
		t.Errorf("the form sent again went to %q", loc)
	}
	// Unchanged, the same form sent again still finds its booking.
	again := details("dovecote", day(200), day(202), "2", "replay-unchanged-key-01")
	first, _ := hold(t, client, again)
	if second, _ := hold(t, client, again); second != first {
		t.Errorf("the same form twice made %s and %s", first, second)
	}
}

// Re-review 2: a payment page opened before the house changed the guest and
// the stay takes no payment after it, and a payment it took anyway is
// refunded, never the deposit of the booking as it is now.
func TestAnOpenCheckoutCannotPayForAChangedBooking(t *testing.T) {
	client := tests.Seeded(t)
	ref, page := hold(t, client, details("garden", day(210), day(212), "2", "stale-checkout-key-0001"))
	webhooks(t, client)
	faked.Store(client, true)
	checkout := openCheckout(t, client, page)
	b := booking(t, client, ref)
	// The provider took a payment on a second page opened then, whose
	// webhook is on its way.
	stale := providerPaid(t, client, b, "135.00", date.Now(client.Context()))
	owner := apiAs(t, client, "owner@example.com", "admin")
	owner.PatchJSON("/api/v1/bookings/"+b["id"].(string), map[string]any{
		"guest_name": "Grace Hopper", "guest_email": "grace@example.com", "check_out": day(217),
	}).AssertOK()
	if b = booking(t, client, ref); b["total"] != "945.00" || b["deposit_due"] != "135.00" {
		t.Fatalf("the changed stay: %v", b)
	}
	// The provider has expired the page.
	client.Get(checkout).AssertStatus(http.StatusGone).AssertSee("This payment page has expired")
	id := strings.TrimPrefix(checkout, "/fakepay/checkout?id=")
	client.WithoutRedirects().Post("/fakepay/checkout/pay", url.Values{"id": {id}}).AssertStatus(http.StatusSeeOther)
	if n, err := db.Table("fakepay_payments").WhereEq("checkout", id).Count(client.Context()); err != nil || n != 0 {
		t.Fatalf("%d payments on the expired page (%v)", n, err)
	}
	// The payment taken before the change arrives: refunded, and the
	// booking stays held for the new guest to pay.
	sendEvent(t, client, stale).AssertNoContent()
	if b = booking(t, client, ref); b["status"] != "held" || b["payment_ref"] != nil {
		t.Fatalf("after the old page's payment: %v; want still held, unpaid", b)
	}
	if outcome, _ := outcomeOf(t, client, stale); outcome != "refunded" || refundOf(t, client, stale) == "" {
		t.Errorf("the old page's payment: %q, provider refund %q", outcome, refundOf(t, client, stale))
	}
	// The new guest pays the booking as it is.
	payOn(t, client, guestLink(t, client, ref), true)
	if b = booking(t, client, ref); b["status"] != "confirmed" || b["guest_name"] != "Grace Hopper" {
		t.Errorf("after the new guest paid: %v", b)
	}
}

// Re-review 3: saving a booking with its dates unchanged, as the admin
// does with every field, after a rate rise, keeps its quote and its links.
func TestSavingUnchangedDatesKeepsTheQuote(t *testing.T) {
	client := tests.Seeded(t)
	ref, page := hold(t, client, details("garden", day(220), day(222), "2", "unchanged-dates-key-001"))
	b := booking(t, client, ref)
	setRoom(t, client, "garden", map[string]any{"nightly_rate": "210.00"})
	owner := apiAs(t, client, "owner@example.com", "admin")
	owner.PatchJSON("/api/v1/bookings/"+b["id"].(string), map[string]any{
		"room": b["room"], "check_in": b["check_in"], "check_out": b["check_out"], "guests": b["guests"],
		"guest_name": b["guest_name"], "guest_email": "ADA@example.com", "arrival_note": "By car instead.",
	}).AssertOK()
	after := booking(t, client, ref)
	if after["deposit_due"] != "135.00" || after["total"] != "270.00" || after["rate"] != "135.00" || after["revision"] != b["revision"] {
		t.Fatalf("after a note edit: %v; want the quote of £135 a night and the same revision", after)
	}
	client.Get(page).AssertOK().AssertSee("Pay the £135 deposit")
	// Another guest, the same dates: a new revision, the same quote.
	owner.PatchJSON("/api/v1/bookings/"+b["id"].(string), map[string]any{
		"room": b["room"], "check_in": b["check_in"], "check_out": b["check_out"], "guests": b["guests"], "guest_name": "Ada King",
	}).AssertOK()
	if after = booking(t, client, ref); after["deposit_due"] != "135.00" || after["total"] != "270.00" || after["revision"] == b["revision"] {
		t.Fatalf("after changing the guest: %v; want the same quote, a new revision", after)
	}
	// A real change of dates prices the stay again, and ends the old links.
	owner.PatchJSON("/api/v1/bookings/"+b["id"].(string), map[string]any{"check_out": day(223)}).AssertOK()
	if after = booking(t, client, ref); after["total"] != "630.00" || after["deposit_due"] != "210.00" {
		t.Errorf("after moving the stay: %v", after)
	}
	client.Get(page).AssertNotFound()
}

// Re-review 4: a refund is decided, and recorded, before the provider is
// asked. A refund the provider has not done stays decided and is asked for
// again by the sweep; its payment never becomes the deposit, even once the
// nights that made it refunded are free again; and a refund whose answer
// was lost is found again with its key, not made twice.
func TestARefundIsADecisionBeforeItIsMade(t *testing.T) {
	client := tests.Seeded(t)
	ctx := client.Context()
	ref, _ := hold(t, client, details("dovecote", day(230), day(232), "2", "refund-decision-key-001"))
	b := booking(t, client, ref)
	cancelProcess(t, client, ref)
	room := b["room"].(string)
	feed := "00000000-0000-4000-8000-000000000002"
	if err := store.ReplaceBlocks(ctx, feed, "Moorland Stays", content.Bookings.Name, content.Rooms.Name, room, []store.Block{{Start: day(231), End: day(233)}}); err != nil {
		t.Fatal(err)
	}
	// The provider refuses its refund for now, as an outage would.
	paid := providerPaid(t, client, b, "120.00", date.Now(ctx))
	refuseRefunds(t, client, paid, "refused")
	// The webhook answers an error: the payment is recorded, its refund
	// still to do.
	if res := sendEvent(t, client, paid); res.Status != http.StatusInternalServerError {
		t.Errorf("a refund the provider refused: the webhook answered %d; want 500", res.Status)
	}
	if outcome, _ := outcomeOf(t, client, paid); outcome != "refunded" || refundOf(t, client, paid) != "" {
		t.Fatalf("after the provider refused: %q, provider refund %q; want refunded (decided), none made", outcome, refundOf(t, client, paid))
	}
	if b = booking(t, client, ref); b["status"] != "released" {
		t.Fatalf("the hold whose nights were taken: %v", b["status"])
	}
	// The nights are free again: the sweep still refunds, never confirms.
	if err := store.ReplaceBlocks(ctx, feed, "Moorland Stays", content.Bookings.Name, content.Rooms.Name, room, nil); err != nil {
		t.Fatal(err)
	}
	client.Travel(2 * time.Minute)
	if err := payments.Sweep(client.Context()); err == nil {
		t.Error("the sweep did not report the refund still to make")
	}
	refuseRefunds(t, client, paid, "")
	if err := payments.Sweep(client.Context()); err != nil {
		t.Fatal(err)
	}
	b = booking(t, client, ref)
	made := refundOf(t, client, paid)
	if b["status"] != "released" || made == "" || b["refund_ref"] != made {
		t.Fatalf("after the provider came back: %v, provider refund %q", b, made)
	}
	// The site loses the provider's answer: the sweep asks again with the
	// same key, and the provider gives the same refund.
	if _, err := db.Table("pannier_payments").WhereEq("id", paid).Update(ctx, db.Values{"refund_status": "decided", "refund_ref": nil}); err != nil {
		t.Fatal(err)
	}
	if err := payments.Sweep(client.Context()); err != nil {
		t.Fatal(err)
	}
	var row struct {
		Status string `db:"refund_status"`
		Ref    string `db:"refund_ref"`
	}
	if err := db.Table("pannier_payments").Select("refund_status", "refund_ref").WhereEq("id", paid).FirstInto(ctx, &row); err != nil || row.Status != "succeeded" || row.Ref != made {
		t.Errorf("after asking again: %+v, %v; want succeeded with %s", row, err, made)
	}
}

// Re-review 4, the provider's last word: a payment whose webhook never came
// (the provider gave up) is found by listing the provider's payments, and
// settled as any other.
func TestAPaymentTheWebhookNeverBroughtIsReconciled(t *testing.T) {
	client := tests.Seeded(t)
	ref, _ := hold(t, client, details("hayloft", day(240), day(242), "2", "reconcile-payment-key-01"))
	cancelProcess(t, client, ref)
	paid := providerPaid(t, client, booking(t, client, ref), "155.00", date.Now(client.Context()))
	if err := payments.Reconcile(client.Context()); err != nil {
		t.Fatal(err)
	}
	if b := booking(t, client, ref); b["status"] != "confirmed" || b["payment_ref"] != paid {
		t.Errorf("after reconciling: %v; want confirmed with %s", b, paid)
	}
}

// Re-review 5: the hold's grace. Just after the hold ends the page says a
// payment made in time may still be on its way, not that nothing was
// taken; a payment taken in time then confirms the booking, even after a
// late one arrived first, which alone is refunded.
func TestTheGraceHoldsInEitherOrder(t *testing.T) {
	client := tests.Seeded(t)
	ref, page := hold(t, client, details("mill", day(250), day(252), "2", "grace-order-key-0000001"))
	b := booking(t, client, ref)
	until := content.ToTime(b["hold_expires_at"])
	inTime := providerPaid(t, client, b, "170.00", until.Add(-time.Minute))
	late := providerPaid(t, client, b, "170.00", until.Add(5*time.Second))
	client.Travel(content.BookingPayments.HoldFor + 10*time.Second)
	client.Get(page).AssertOK().AssertSee("The time to pay has ended").AssertDontSee("Nothing was taken").AssertDontSee("Book again")
	sendEvent(t, client, late).AssertNoContent()
	client.Get(page).AssertOK().AssertSee("The time to pay has ended").AssertDontSee("Nothing was taken")
	sendEvent(t, client, inTime).AssertNoContent()
	if b = booking(t, client, ref); b["status"] != "confirmed" || b["payment_ref"] != inTime || refundOf(t, client, inTime) != "" {
		t.Fatalf("after the late payment, then the one in time: %v; want confirmed with %s", b, inTime)
	}
	if refundOf(t, client, late) == "" {
		t.Error("the late payment was not refunded")
	}
	client.Get(page).AssertOK().AssertSee("Your room is booked")
}

// Re-review 5, the guest's page: a payment refunded while the booking is
// held (another amount than the deposit) is said so at once, not
// "Confirming your payment"; once the hold has ended, the page says the
// payment was refunded, not that nothing was taken.
func TestTheGuestsPageSaysWhatIsRecorded(t *testing.T) {
	client := tests.Seeded(t)
	ref, page := hold(t, client, details("orchard", day(260), day(262), "2", "page-recorded-key-00001"))
	b := booking(t, client, ref)
	wrong := providerPaid(t, client, b, "99.00", date.Now(client.Context()))
	sendEvent(t, client, wrong).AssertNoContent()
	back := guestLink(t, client, ref, "payment", "done")
	client.Get(back).AssertOK().AssertSee("We have refunded your payment").AssertDontSee("Confirming your payment").
		AssertSee("Pay the £145 deposit")
	release(client)
	client.Get(page).AssertOK().AssertSee("Your hold has ended").AssertSee("so we have refunded it in full").AssertDontSee("Nothing was taken")
}

// Re-review 6: a hold is confirmed only if it still fits the room. Its room
// made smaller since, its payment is refunded and the hold released, with
// why in its history.
func TestAHoldIsConfirmedOnlyIfItStillFits(t *testing.T) {
	client := tests.Seeded(t)
	ref, page := hold(t, client, details("orchard", day(270), day(272), "2", "smaller-confirm-key-0001"))
	setRoom(t, client, "orchard", map[string]any{"sleeps": 1})
	payOn(t, client, page, true)
	b := booking(t, client, ref)
	paid := stringOf(b["payment_ref"])
	if b["status"] != "released" || paid == "" || refundOf(t, client, paid) == "" {
		t.Fatalf("a two-guest hold paid in a room that now sleeps one: %v", b)
	}
	if n := notes(t, client, b["id"].(string)); !strings.Contains(strings.Join(n, "|"), "Orchard sleeps 1.") {
		t.Errorf("notes %q", n)
	}
}

// Re-review 7: each email delivery has its own ID, two bookings' renewals
// at the same moment too; a delivery tried again after the email went
// sends the very same email, though the clock and its link have moved; and
// a guest asks for new links a few times a day at most, for a stay still
// to come.
func TestEachEmailDeliveryHasItsOwnIDAndWords(t *testing.T) {
	client := tests.Seeded(t)
	ref1, _ := book(t, client, details("garden", day(280), day(282), "2", "email-ids-key-00000001"))
	other := details("mill", day(280), day(282), "2", "email-ids-key-00000002")
	other.Set("guest_email", "grace@example.com")
	ref2, _ := book(t, client, other)
	// Ada's second stay, by the same email.
	ref3, _ := book(t, client, details("dovecote", day(290), day(292), "2", "email-ids-key-00000003"))
	links := []string{guestLink(t, client, ref1), guestLink(t, client, ref2)}
	link3 := guestLink(t, client, ref3)
	client.Travel(content.LinkFor + time.Hour)
	client.Freeze()
	sent := mailtest.New(client)
	for _, link := range links {
		client.Post(link, nil).AssertStatus(http.StatusGone).AssertSee("We have emailed a new link")
	}
	emails := sent.Sent[content.Confirmation]()
	if len(emails) != 2 || emails[0].ID == emails[1].ID {
		t.Fatalf("two renewals at one moment: %d emails, the same ID", len(emails))
	}

	// The first renewal's job again, as if it had stopped after the email
	// went and before it was recorded, a minute later.
	first := emails[0].Email
	kept, err := json.Marshal(first)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Table("pannier_mail_deliveries").WhereEq("id", first.ID).Update(client.Context(), db.Values{"sent_at": nil, "email": string(kept)}); err != nil {
		t.Fatal(err)
	}
	var key string
	if err := db.Table("pannier_mail_deliveries").Select("key").WhereEq("id", first.ID).FirstInto(client.Context(), &key); err != nil {
		t.Fatal(err)
	}
	id1 := booking(t, client, ref1)["id"].(string)
	client.Travel(time.Minute)
	client.Attempt(content.SendConfirmation{BookingID: id1, Resend: strings.TrimPrefix(key, id1+".resend.")}).AssertSucceeded()
	all := sent.Emails()
	again := all[len(all)-1]
	if again.ID != first.ID || again.HTML != first.HTML || again.Subject != first.Subject || !again.HasTo("ada@example.com") {
		t.Errorf("the delivery tried again: ID %s (want %s), the same words: %v", again.ID, first.ID, again.HTML == first.HTML)
	}

	// The limits: one every ten minutes and three a day for a booking, five
	// a day for an email address.
	count := func() int { return len(sent.Sent[content.Confirmation]()) }
	link := links[0]
	client.Post(link, nil).AssertStatus(http.StatusGone)
	if n := count(); n != 2 {
		t.Fatalf("again at once: %d renewals; want 2", n)
	}
	for range 4 {
		client.Travel(11 * time.Minute)
		client.Post(link, nil).AssertStatus(http.StatusGone).AssertSee("We have emailed a new link")
	}
	if n := count(); n != 4 {
		t.Errorf("five asks over 45 minutes for one booking: %d renewals in all; want 4 (three for it)", n)
	}
	// Ada's second stay: two more for her address that day, not three.
	before := count()
	for range 3 {
		client.Travel(11 * time.Minute)
		client.Post(link3, nil).AssertStatus(http.StatusGone)
	}
	if n := count() - before; n != 2 {
		t.Errorf("a second booking's renewals by the same email: %d; want 2 (five a day for the address)", n)
	}
	// A stay that has ended has no new link to offer.
	client.TravelTo(mustTime(day(300)).Add(24 * time.Hour))
	client.Get(link3).AssertStatus(http.StatusGone).AssertDontSee("Email me a new link")
	before = count()
	client.Post(link3, nil).AssertStatus(http.StatusGone)
	if count() != before {
		t.Error("a new link was sent for a stay that has ended")
	}
}

// mustTime reads a date.
func mustTime(s string) time.Time {
	t, err := time.Parse(time.DateOnly, s)
	if err != nil {
		panic(err)
	}
	return t
}

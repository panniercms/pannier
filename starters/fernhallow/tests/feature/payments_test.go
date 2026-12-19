package feature_test

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/httpclienttest"
	"go.laravel.com/laraveltest"
	"go.laravel.com/mail"
	"go.laravel.com/mailtest"
	"go.laravel.com/webtest"

	"github.com/panniercms/pannier"
	"github.com/panniercms/pannier/payments"
	"github.com/panniercms/pannier/store"

	"github.com/panniercms/pannier/payments/fakepay"
	"github.com/panniercms/pannier/starters/fernhallow/content"
	"github.com/panniercms/pannier/starters/fernhallow/tests"
)

// The payment path after the release review of 2026-12-18
// (content/holds.go): a payment is recorded once, then settled under the
// booking's lock, by the provider's time; refunds have one key per
// payment; the webhook is signed; the quote is frozen; links follow their
// guest and expire; the emails check again before they send.

// providerPaid makes the pretend provider take a payment for booking b at
// a time, on a checkout the site opened for b as it is (Pay records it so),
// without delivering its event: a payment whose webhook is still on its
// way.
func providerPaid(t *testing.T, client *laraveltest.Client, b store.Record, amount string, at time.Time) string {
	t.Helper()
	id := "fp_" + strings.ReplaceAll(b["reference"].(string), "-", "") + at.Format("150405.000")
	id = strings.ReplaceAll(id, ".", "")
	if err := content.BookingPayments.RecordCheckout(client.Context(), "cs_"+id, b, amount); err != nil {
		t.Fatal(err)
	}
	if err := db.Table("fakepay_payments").Insert(client.Context(), db.Values{
		"id": id, "event_id": "evt_" + id, "checkout": "cs_" + id, "site": "fernhallow", "collection": "bookings", "record": b["id"], "amount": amount, "currency": "GBP",
		"status": fakepay.Captured, "webhook": "http://example.com/webhooks/fakepay", "captured_at": at.UTC().Truncate(time.Second),
	}); err != nil {
		t.Fatal(err)
	}
	return id
}

// sendEvent posts a payment's event to the site's webhook, signed now, as
// the provider does on each delivery.
func sendEvent(t *testing.T, client *laraveltest.Client, payment string) *webtest.Response {
	t.Helper()
	body, signature := signedEvent(t, client, payment, date.Now(client.Context()))
	return client.WithHeader(fakepay.SignatureHeader, signature).PostJSON("/webhooks/fakepay", json.RawMessage(body))
}

func signedEvent(t *testing.T, client *laraveltest.Client, payment string, at time.Time) ([]byte, string) {
	t.Helper()
	ctx := client.Context()
	p, err := fakepay.Retrieve(ctx, payment)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := json.Marshal(fakepay.Event{ID: "evt_" + payment, Type: fakepay.Succeeded, Data: p})
	secret, err := fakepay.Secret(ctx)
	if err != nil {
		t.Fatal(err)
	}
	return body, fakepay.Signature(secret, body, at)
}

// refundOf is the provider's refund of a payment, or "".
func refundOf(t *testing.T, client *laraveltest.Client, payment string) string {
	t.Helper()
	var ref *string
	if err := db.Table("fakepay_payments").Select("refund_id").WhereEq("id", payment).FirstInto(client.Context(), &ref); err != nil {
		t.Fatal(err)
	}
	if ref == nil {
		return ""
	}
	return *ref
}

// outcomeOf is what the site decided for a payment it recorded.
func outcomeOf(t *testing.T, client *laraveltest.Client, payment string) (outcome, refund string) {
	t.Helper()
	var row struct {
		Outcome *string `db:"outcome"`
		Refund  *string `db:"refund_ref"`
	}
	if err := db.Table("pannier_payments").Select("outcome", "refund_ref").WhereEq("id", payment).FirstInto(client.Context(), &row); err != nil {
		t.Fatalf("payment %s: %v", payment, err)
	}
	if row.Outcome != nil {
		outcome = *row.Outcome
	}
	if row.Refund != nil {
		refund = *row.Refund
	}
	return outcome, refund
}

// Finding 1: nights taken by a booking site's calendar after the hold was
// made cannot strand a payment. The payment is recorded, the booking can
// no longer be confirmed, so the hold ends and the payment is refunded,
// once; the history says why.
func TestAPaymentForNightsTakenMeanwhileIsRefunded(t *testing.T) {
	client := tests.Seeded(t)
	ref, page := hold(t, client, details("dovecote", day(140), day(142), "2", "calendar-import-key-01"))
	b := booking(t, client, ref)
	room := b["room"].(string)
	if err := store.ReplaceBlocks(client.Context(), "00000000-0000-4000-8000-000000000001", "Moorland Stays", content.Bookings.Name,
		content.Rooms.Name, room, []store.Block{{Start: day(141), End: day(143)}}); err != nil {
		t.Fatal(err)
	}
	payOn(t, client, page, true)
	b = booking(t, client, ref)
	paid := stringOf(b["payment_ref"])
	if b["status"] != "released" || paid == "" || !strings.HasPrefix(stringOf(b["refund_ref"]), "fr_") {
		t.Fatalf("after paying for nights taken meanwhile: %v; want released, paid and refunded", b)
	}
	if outcome, refund := outcomeOf(t, client, paid); outcome != "refunded" || refund != b["refund_ref"] || refundOf(t, client, paid) != refund {
		t.Errorf("payment %s: %q, refund %q", paid, outcome, refund)
	}
	if n := notes(t, client, b["id"].(string)); !slices.ContainsFunc(n, func(s string) bool {
		return strings.HasPrefix(s, "Paid, but the stay could not be confirmed, so the payment was refunded: ")
	}) {
		t.Errorf("notes %q", n)
	}
	// The sweep finds nothing left to do.
	client.Travel(content.BookingPayments.HoldFor + payments.Grace + 20*time.Minute)
	if err := payments.Sweep(client.Context()); err != nil {
		t.Fatal(err)
	}
}

// Finding 2: a payment the booking already has is its deposit, whatever
// happened to the booking since: settling it again (a replayed step, the
// webhook again) never refunds it, even after the booking was cancelled.
func TestAnAcceptedPaymentIsNeverRefundedOnReplay(t *testing.T) {
	client := tests.Seeded(t)
	owner := apiAs(t, client, "owner@example.com", "admin")
	ref, _ := book(t, client, details("garden", day(150), day(152), "2", "replay-confirm-key-001"))
	b := booking(t, client, ref)
	paid := stringOf(b["payment_ref"])
	run(owner, b, content.CancelBooking, nil).AssertOK()
	// As if the decision had not been recorded: the step runs again.
	if _, err := db.Table("pannier_payments").WhereEq("id", paid).Update(client.Context(), db.Values{"outcome": nil}); err != nil {
		t.Fatal(err)
	}
	if _, err := content.BookingPayments.Settle(client.Context(), b["id"].(string)); err != nil {
		t.Fatal(err)
	}
	sendEvent(t, client, paid).AssertNoContent()
	b = booking(t, client, ref)
	if b["status"] != "cancelled" || b["refund_ref"] != nil || refundOf(t, client, paid) != "" {
		t.Fatalf("after a replay: %v, provider refund %q; want cancelled, not refunded", b, refundOf(t, client, paid))
	}
	if outcome, _ := outcomeOf(t, client, paid); outcome != "accepted" {
		t.Errorf("outcome %q", outcome)
	}
	// Refund deposit then refunds it, once, with the payment's own key.
	run(owner, b, content.RefundDeposit, nil).AssertOK()
	if b = booking(t, client, ref); b["refund_ref"] != refundOf(t, client, paid) || b["refund_ref"] == nil {
		t.Errorf("refund %v, provider %q", b["refund_ref"], refundOf(t, client, paid))
	}
}

// Finding 3: the same late payment delivered twice is refunded once, with
// one refund the provider knows; Refund deposit after it refunds nothing
// more, and asking the provider again, with the key or another, tells of
// that one refund (payments.Provider's Refund looks it up).
func TestDuplicateLateWebhooksRefundOnce(t *testing.T) {
	client := tests.Seeded(t)
	ref, _ := hold(t, client, details("hayloft", day(160), day(162), "2", "duplicate-late-key-001"))
	b := booking(t, client, ref)
	paid := providerPaid(t, client, b, "155.00", date.Now(client.Context()).Add(10*time.Minute))
	release(client)
	sendEvent(t, client, paid).AssertNoContent()
	first := refundOf(t, client, paid)
	sendEvent(t, client, paid).AssertNoContent()
	if first == "" || refundOf(t, client, paid) != first {
		t.Fatalf("refunds %q then %q", first, refundOf(t, client, paid))
	}
	if b = booking(t, client, ref); b["status"] != "released" || b["refund_ref"] != first {
		t.Fatalf("booking %v; want released with refund %s", b, first)
	}
	if again, err := fakepay.Refund(client.Context(), paid, "155.00", payments.RefundKey(paid)); err != nil || again.ID != first {
		t.Errorf("the same key again: %q, %v", again, err)
	}
	if again, err := fakepay.Refund(client.Context(), paid, "155.00", "another-key"); err != nil || again.ID != first || again.Status != payments.RefundSucceeded {
		t.Errorf("another key: %+v, %v; want the payment's one refund", again, err)
	}
}

// Finding 4: the hold's end is absolute. A payment the provider took after
// it is refunded even when it arrives before the process wakes (the hold
// is released once its grace is over, not before); one taken before it
// confirms the booking even when it arrives after it.
func TestTheDeadlineIsTheProvidersTime(t *testing.T) {
	client := tests.Seeded(t)
	late, _ := hold(t, client, details("mill", day(170), day(172), "2", "deadline-late-key-0001"))
	other := details("garden", day(170), day(172), "2", "deadline-ontime-key-01")
	other.Set("guest_email", "grace@example.com")
	onTime, _ := hold(t, client, other)
	lateB, onTimeB := booking(t, client, late), booking(t, client, onTime)
	until := content.ToTime(lateB["hold_expires_at"])
	tooLate := providerPaid(t, client, lateB, "170.00", until.Add(time.Minute))
	inTime := providerPaid(t, client, onTimeB, "135.00", until.Add(-time.Minute))
	// A minute after the hold, before workflow:recover has woken anything.
	client.Travel(content.BookingPayments.HoldFor + time.Minute)
	sendEvent(t, client, tooLate).AssertNoContent()
	sendEvent(t, client, inTime).AssertNoContent()
	if b := booking(t, client, late); b["status"] != "held" || refundOf(t, client, tooLate) == "" {
		t.Errorf("paid after the hold, within its grace: %v; want still held, the payment refunded", b)
	}
	if outcome, _ := outcomeOf(t, client, tooLate); outcome != "refunded" {
		t.Errorf("the late payment: %q", outcome)
	}
	if b := booking(t, client, onTime); b["status"] != "confirmed" || b["payment_ref"] != inTime {
		t.Errorf("paid before the hold ended: %v; want confirmed", b)
	}
	client.Travel(payments.Grace)
	client.Command("workflow:recover").AssertSuccessful()
	if b := booking(t, client, late); b["status"] != "released" || b["payment_ref"] != nil {
		t.Errorf("after the grace: %v; want released, with no payment of its own", b)
	}
}

// Finding 5: whoever settles first, a hold ends one way. A sweep after the
// booking was confirmed leaves it confirmed with its deposit; a payment
// after the sweep released the hold is refunded, never confirmed.
func TestTheSweepAndAPaymentAgree(t *testing.T) {
	client := tests.Seeded(t)
	paidFirst, _ := hold(t, client, details("orchard", day(180), day(182), "2", "sweep-race-key-000001"))
	other := details("riverside", day(180), day(182), "2", "sweep-race-key-000002")
	other.Set("guest_email", "grace@example.com")
	sweptFirst, _ := hold(t, client, other)
	a, bb := booking(t, client, paidFirst), booking(t, client, sweptFirst)
	cancelProcess(t, client, paidFirst)
	cancelProcess(t, client, sweptFirst)
	early := date.Now(client.Context()).Add(5 * time.Minute)
	p1 := providerPaid(t, client, a, "145.00", early)
	sendEvent(t, client, p1).AssertNoContent()
	client.Travel(content.BookingPayments.HoldFor + payments.Grace + 15*time.Minute)
	if err := payments.Sweep(client.Context()); err != nil {
		t.Fatal(err)
	}
	p2 := providerPaid(t, client, bb, "195.00", early)
	sendEvent(t, client, p2).AssertNoContent()
	if b := booking(t, client, paidFirst); b["status"] != "confirmed" || b["payment_ref"] != p1 || b["refund_ref"] != nil {
		t.Errorf("confirmed, then swept: %v", b)
	}
	if b := booking(t, client, sweptFirst); b["status"] != "released" || b["payment_ref"] != p2 || b["refund_ref"] == nil {
		t.Errorf("swept, then paid: %v", b)
	}
}

// Finding 6: the quote is frozen when the booking is made. A rate raised
// while the guest pays changes neither the checkout, the page nor the
// email; a confirmed stay whose deposit was refunded shows all of it to
// pay on arrival.
func TestARateChangedDuringTheHoldChangesNothing(t *testing.T) {
	client := tests.Seeded(t)
	ref, page := hold(t, client, details("orchard", day(190), day(191), "2", "frozen-quote-key-00001"))
	b := booking(t, client, ref)
	if b["rate"] != "145.00" || b["deposit_due"] != "145.00" || b["total"] != "145.00" {
		t.Fatalf("the quote %v", b)
	}
	ctx := client.Context()
	sys := pannier.From(ctx).System("Feature test")
	room, err := sys.Collection(content.Rooms.Name).Where("slug", pannier.Eq, "orchard").First(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := sys.Collection(content.Rooms.Name).Update(ctx, room["id"].(string), map[string]any{"nightly_rate": "210.00"}); err != nil {
		t.Fatal(err)
	}
	if _, err := sys.Collection(content.Rooms.Name).Publish(ctx, room["id"].(string)); err != nil {
		t.Fatal(err)
	}
	sent := mailtest.New(client)
	client.Get(page).AssertOK().AssertSee("Pay the £145 deposit").AssertSee("1 × £145").AssertDontSee("£210")
	payOn(t, client, page, true)
	b = booking(t, client, ref)
	if b["status"] != "confirmed" || b["deposit"] != "145.00" || b["total"] != "145.00" {
		t.Fatalf("after paying: %v; want £145 taken of £145", b)
	}
	sent.AssertSent(func(m content.Confirmation, e *mail.Email) bool {
		return m.Rate == "145.00" && m.Total == "145.00" && m.Balance == "0.00" && !strings.Contains(e.HTML, "£210")
	})
	owner := apiAs(t, client, "owner@example.com", "admin")
	run(owner, b, content.RefundDeposit, nil).AssertOK()
	client.Get(guestLink(t, client, ref)).AssertOK().AssertSee("Pay on arrival").AssertDontSee("Deposit today").
		AssertDontSee("Deposit paid")
}

// A payment for another amount than the deposit due (a checkout opened
// before the stay changed) is refunded and leaves the hold open, with no
// payment on the booking; paying the deposit due then confirms it, and its
// page shows that deposit, not a refund.
func TestAPaymentForAnotherAmountLeavesTheHoldOpen(t *testing.T) {
	client := tests.Seeded(t)
	ref, page := hold(t, client, details("garden", day(195), day(197), "2", "other-amount-key-00001"))
	b := booking(t, client, ref)
	wrong := providerPaid(t, client, b, "99.00", date.Now(client.Context()))
	sendEvent(t, client, wrong).AssertNoContent()
	b = booking(t, client, ref)
	if b["status"] != "held" || b["payment_ref"] != nil || b["refund_ref"] != nil || refundOf(t, client, wrong) == "" {
		t.Fatalf("after paying another amount: %v; want still held, nothing on it, the payment refunded", b)
	}
	payOn(t, client, page, true)
	b = booking(t, client, ref)
	if b["status"] != "confirmed" || b["deposit"] != "135.00" || b["refund_ref"] != nil {
		t.Fatalf("after paying the deposit due: %v", b)
	}
	client.Get(page).AssertOK().AssertSee("Deposit paid").AssertSee("We have taken your deposit of £135")
}

// Finding 7: the provider's event is kept until the site acknowledges it.
// A delivery that fails is sent again by DeliverPending; a booking whose
// process was cancelled is settled by the webhook itself; duplicates are
// harmless; and an event sent long after (signed afresh) is still taken.
func TestAPaymentsEventGetsThrough(t *testing.T) {
	client := tests.Seeded(t)
	down := true
	fake := tests.HTTP(client)
	fake.Respond("example.com/webhooks/fakepay", httpclienttest.AnswerFunc(func(req *httpclienttest.Request) httpclienttest.Answer {
		if down {
			return httpclienttest.Status(http.StatusServiceUnavailable)
		}
		res := client.WithHeader(fakepay.SignatureHeader, req.Header.Get(fakepay.SignatureHeader)).
			PostJSON("/webhooks/fakepay", json.RawMessage(req.Body))
		return httpclienttest.Status(res.Status)
	}))
	faked.Store(client, true)
	ref, page := hold(t, client, details("garden", day(200), day(202), "2", "delivery-retry-key-001"))
	cancelProcess(t, client, ref)
	payOn(t, client, page, true)
	if b := booking(t, client, ref); b["status"] != "held" {
		t.Fatalf("with the site down: %v", b["status"])
	}
	down = false
	client.Travel(2 * time.Minute)
	if err := fakepay.DeliverPending(client.Context()); err != nil {
		t.Fatal(err)
	}
	b := booking(t, client, ref)
	paid := stringOf(b["payment_ref"])
	if b["status"] != "confirmed" || paid == "" {
		t.Fatalf("after the provider sent it again: %v; want confirmed", b)
	}
	for range 6 {
		sendEvent(t, client, paid).AssertNoContent()
	}
	client.Travel(2 * time.Hour)
	sendEvent(t, client, paid).AssertNoContent()
	n, err := db.Table("pannier_payments").WhereEq("record_id", b["id"]).Count(client.Context())
	if err != nil || n != 1 || refundOf(t, client, paid) != "" {
		t.Errorf("%d payments recorded (%v), refund %q; want one, kept", n, err, refundOf(t, client, paid))
	}
	if b = booking(t, client, ref); b["status"] != "confirmed" || b["refund_ref"] != nil {
		t.Errorf("after the duplicates: %v", b)
	}
}

// Finding 8: the webhook believes only what the provider signed and has.
// An unsigned body, one signed with another secret or too long ago, and a
// signed event that says other than the provider's payment are refused,
// and nothing is recorded.
func TestTheWebhookChecksTheProvider(t *testing.T) {
	client := tests.Seeded(t)
	ref, _ := hold(t, client, details("mill", day(210), day(212), "2", "webhook-checks-key-001"))
	b := booking(t, client, ref)
	paid := providerPaid(t, client, b, "170.00", date.Now(client.Context()))
	body, signature := signedEvent(t, client, paid, date.Now(client.Context()))

	client.PostJSON("/webhooks/fakepay", json.RawMessage(body)).AssertStatus(http.StatusBadRequest)
	client.WithHeader(fakepay.SignatureHeader, fakepay.Signature([]byte("not the secret"), body, date.Now(client.Context()))).
		PostJSON("/webhooks/fakepay", json.RawMessage(body)).AssertStatus(http.StatusBadRequest)
	_, stale := signedEvent(t, client, paid, date.Now(client.Context()).Add(-10*time.Minute))
	client.WithHeader(fakepay.SignatureHeader, stale).PostJSON("/webhooks/fakepay", json.RawMessage(body)).AssertStatus(http.StatusBadRequest)
	// A body changed after signing.
	forged := []byte(strings.Replace(string(body), `"170.00"`, `"1.00"`, 1))
	client.WithHeader(fakepay.SignatureHeader, signature).PostJSON("/webhooks/fakepay", json.RawMessage(forged)).AssertStatus(http.StatusBadRequest)
	// Signed, but not what the provider has.
	var e fakepay.Event
	_ = json.Unmarshal(body, &e)
	e.Data.Amount = "1.00"
	lie, _ := json.Marshal(e)
	secret, _ := fakepay.Secret(client.Context())
	client.WithHeader(fakepay.SignatureHeader, fakepay.Signature(secret, lie, date.Now(client.Context()))).
		PostJSON("/webhooks/fakepay", json.RawMessage(lie)).AssertStatus(http.StatusBadRequest)

	if n, err := db.Table("pannier_payments").Count(client.Context()); err != nil || n != 0 {
		t.Fatalf("%d payments recorded (%v); want none", n, err)
	}
	client.WithHeader(fakepay.SignatureHeader, signature).PostJSON("/webhooks/fakepay", json.RawMessage(body)).AssertNoContent()
	if b := booking(t, client, ref); b["status"] != "confirmed" {
		t.Errorf("the genuine event: %v", b["status"])
	}
}

// Finding 10: a booking's links follow its guest. Given to another guest,
// the earlier links, the page's and its Pay and Release forms', open
// nothing; links run out after 30 days, and the page then offers a
// confirmed stay's guest a new one by email, at most every ten minutes.
func TestLinksFollowTheGuestAndExpire(t *testing.T) {
	client := tests.Seeded(t)
	ref, page := hold(t, client, details("dovecote", day(220), day(222), "2", "guest-links-key-000001"))
	body := client.Get(page).AssertOK().Body
	pay := unescape(between(body, `<form class="stepform" method="post" action="`, `"`))
	owner := apiAs(t, client, "owner@example.com", "admin")
	b := booking(t, client, ref)
	owner.PatchJSON("/api/v1/bookings/"+b["id"].(string), map[string]any{"guest_name": "Grace Hopper", "guest_email": "grace@example.com"}).AssertOK()
	client.Get(page).AssertNotFound().AssertDontSee("Grace Hopper")
	client.WithoutRedirects().Post(pay, nil).AssertNotFound()
	client.Get(guestLink(t, client, ref)).AssertOK().AssertSee("Your room is held, Grace Hopper")

	payOn(t, client, guestLink(t, client, ref), true)
	link := guestLink(t, client, ref)
	client.Travel(content.LinkFor + time.Hour)
	res := client.Get(link).AssertStatus(http.StatusGone).AssertSee("This link has expired").AssertSee(ref).
		AssertSee("Email me a new link").AssertDontSee("Grace Hopper").AssertDontSee("Dovecote")
	action := unescape(between(res.Body, `<form method="post" action="`, `"`))
	sent := mailtest.New(client)
	client.Post(action, nil).AssertStatus(http.StatusGone).AssertSee("We have emailed a new link")
	client.Post(action, nil).AssertStatus(http.StatusGone)
	sent.AssertSentTimes[content.Confirmation](1)
	sent.AssertSent(func(m content.Confirmation, e *mail.Email) bool {
		return e.HasTo("grace@example.com") && strings.Contains(m.Link, "/book/stay/"+ref+"?") && strings.Contains(e.HTML, "See your booking online")
	})
	fresh := sent.Sent[content.Confirmation]()[0].Mailable.Link
	client.Get(fresh).AssertOK().AssertSee("Your room is booked")
	// A link that is not genuine is not found, expired or not.
	client.Get(strings.Replace(link, "signature=", "signature=00", 1)).AssertNotFound()
}

// Finding 11: a room made smaller since never stops its holds being
// released, and the sweep goes on past a booking it cannot settle, saying
// which.
func TestAHoldIsReleasedWhateverTheRoomSleepsNow(t *testing.T) {
	client := tests.Seeded(t)
	broken, _ := hold(t, client, details("orchard", day(230), day(232), "2", "smaller-room-key-00001"))
	other := details("orchard", day(234), day(236), "2", "smaller-room-key-00002")
	other.Set("guest_email", "grace@example.com")
	stuck, _ := hold(t, client, other)
	cancelProcess(t, client, broken)
	cancelProcess(t, client, stuck)
	ctx := client.Context()
	sys := pannier.From(ctx).System("Feature test")
	room, err := sys.Collection(content.Rooms.Name).Where("slug", pannier.Eq, "orchard").First(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := sys.Collection(content.Rooms.Name).Update(ctx, room["id"].(string), map[string]any{"sleeps": 1}); err != nil {
		t.Fatal(err)
	}
	if _, err := sys.Collection(content.Rooms.Name).Publish(ctx, room["id"].(string)); err != nil {
		t.Fatal(err)
	}
	// A payment the provider does not know, which cannot be refunded: the
	// sweep reports it and goes on.
	bb := booking(t, client, broken)
	if err := db.Table("pannier_payments").Insert(ctx, db.Values{
		"id": "fp_unknown", "event_id": "evt_unknown", "checkout": "cs_unknown", "collection": "bookings", "record_id": bb["id"], "amount": "145.00",
		"currency": "GBP", "received_at": date.Now(ctx).Add(time.Hour).UTC(), "recorded_at": date.Now(ctx).UTC(),
	}); err != nil {
		t.Fatal(err)
	}
	client.Travel(content.BookingPayments.HoldFor + payments.Grace + 15*time.Minute)
	err = payments.Sweep(client.Context())
	if err == nil || !strings.Contains(err.Error(), bb["id"].(string)) {
		t.Errorf("the sweep: %v; want the booking it could not settle", err)
	}
	if b := booking(t, client, stuck); b["status"] != "released" {
		t.Errorf("a two-guest hold in a room that now sleeps one: %v", b["status"])
	}
}

// Finding 12: the confirmation goes once for a confirmed stay: not again
// when its job runs again, nor at all once the stay is cancelled; Resend
// confirmation sends it again on purpose. The pre-arrival email goes for
// the day it was queued for, not for a stay moved since.
func TestTheEmailsCheckBeforeTheySend(t *testing.T) {
	client := tests.Seeded(t)
	sent := mailtest.New(client)
	owner := apiAs(t, client, "owner@example.com", "admin")
	ref, _ := book(t, client, details("hayloft", day(240), day(243), "2", "emails-check-key-00001"))
	b := booking(t, client, ref)
	id := b["id"].(string)
	sent.AssertSentTimes[content.Confirmation](1)
	client.Attempt(content.SendConfirmation{BookingID: id}).AssertSucceeded()
	sent.AssertSentTimes[content.Confirmation](1)
	run(owner, b, content.ResendMail, nil).AssertOK()
	sent.AssertSentTimes[content.Confirmation](2)
	emails := sent.Sent[content.Confirmation]()
	if emails[0].ID == emails[1].ID {
		t.Error("the resent confirmation has the first one's ID")
	}
	// The first confirmation's job again, as if it had stopped after the
	// email went and before the booking recorded it: its delivery is
	// recorded as sent, so nothing more goes.
	if _, err := db.Table(content.Bookings.Name).WhereEq("id", id).Update(client.Context(), db.Values{"confirmation_sent": nil}); err != nil {
		t.Fatal(err)
	}
	client.Attempt(content.SendConfirmation{BookingID: id}).AssertSucceeded()
	sent.AssertSentTimes[content.Confirmation](2)
	run(owner, b, content.CancelBooking, nil).AssertOK()
	client.Attempt(content.SendConfirmation{BookingID: id, Resend: "after-cancel"}).AssertSucceeded()
	sent.AssertSentTimes[content.Confirmation](2)

	// The pre-arrival email, queued for a day the stay has left.
	ref2, _ := book(t, client, details("dovecote", day(250), day(252), "2", "emails-check-key-00002"))
	b2 := booking(t, client, ref2)
	owner.PatchJSON("/api/v1/bookings/"+b2["id"].(string), map[string]any{"check_in": day(251), "check_out": day(253)}).AssertOK()
	client.Attempt(content.SendPreArrival{BookingID: b2["id"].(string), CheckIn: day(250)}).AssertSucceeded()
	sent.AssertNotSent[content.PreArrival]()
	client.Attempt(content.SendPreArrival{BookingID: b2["id"].(string), CheckIn: day(251)}).AssertSucceeded()
	sent.AssertSentTimes[content.PreArrival](1)
}

// Finding 13: the house's tasks run at the house's time, not on the hour
// in UTC: at 09:00 in a zone half an hour off UTC too, once a house day,
// made up for later in the hour if a minute was missed, and not before.
func TestTheHousesTasksRunAtItsTime(t *testing.T) {
	client := tests.New(t)
	runs := 0
	task := content.AtHouseTime("test", 9, 0, func(context.Context) error { runs++; return nil })
	count := func(at time.Time) int {
		t.Helper()
		client.TravelTo(at)
		if err := task(client.Context()); err != nil {
			t.Fatal(err)
		}
		return runs
	}
	now := time.Now().In(time.Local).AddDate(0, 0, 3)
	nine := time.Date(now.Year(), now.Month(), now.Day(), 9, 0, 0, 0, time.Local)
	if count(nine.Add(-time.Minute)) != 0 {
		t.Error("ran at 08:59")
	}
	if count(nine) != 1 || count(nine.Add(time.Minute)) != 1 || count(nine.Add(30*time.Minute)) != 1 {
		t.Errorf("at 09:00 and after: %d runs; want 1", runs)
	}
	// The next day the scheduler missed 09:00: 09:20 makes up for it.
	if count(nine.AddDate(0, 0, 1).Add(20*time.Minute)) != 2 {
		t.Errorf("the next day at 09:20: %d runs; want 2", runs)
	}
	if count(nine.AddDate(0, 0, 2).Add(time.Hour)) != 2 {
		t.Error("ran at 10:00")
	}
}

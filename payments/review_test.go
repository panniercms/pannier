package payments_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/workflow"

	"github.com/panniercms/pannier/payments"
	"github.com/panniercms/pannier/schema"
)

// The fixes after the payments review of 2026-12-19, part A. Each test
// names its finding.

// Finding 1: only this site's payments are acted on. A payment without the
// site's mark is another site's or integration's: acknowledged, never
// recorded or refunded. One with the mark on no checkout the site recorded
// for its record is kept aside as unmatched, for a person, and neither
// accepted nor refunded. The webhook and reconciliation go the same way.
func TestOnlyThisSitesPaymentsAreActedOn(t *testing.T) {
	f := newFixture(t)
	r := f.hold("O-1", 1, "20.00")
	id := r["id"].(string)
	now := date.Now(f.ctx())

	f.providerHasFor("another.example", "fp_foreign", "cs_foreign", id, "20.00", now)
	f.deliver("fp_foreign").AssertNoContent()
	f.providerHas("fp_nocheckout", "cs_nocheckout", id, "20.00", now)
	f.deliver("fp_nocheckout").AssertNoContent()
	if n, err := db.Table("pannier_payments").WhereEq("id", "fp_foreign").Count(f.ctx()); err != nil || n != 0 {
		t.Errorf("another site's payment was recorded: %d, %v", n, err)
	}
	if l := f.ledger("fp_nocheckout"); str(l.Outcome) != "unmatched" || l.Refund != nil || !strings.Contains(str(l.Note), "Look at it at the provider") {
		t.Errorf("a payment on no checkout of the site's: %+v; want unmatched, no refund", l)
	}
	for _, p := range []string{"fp_foreign", "fp_nocheckout"} {
		if ref := f.refundOf(p); ref != "" {
			t.Errorf("%s was refunded at the provider: %s", p, ref)
		}
	}
	if got := f.order(id); got["status"] != "held" || got["payment_ref"] != nil {
		t.Errorf("the order: %v; want held, no payment", got)
	}
	if s, err := f.orders.State(f.ctx(), f.order(id)); err != nil || s.Unresolved() || s.Refund != "" {
		t.Errorf("state %+v, %v; the unmatched payment is not the order's", s, err)
	}

	// Reconciliation, the same.
	f.providerHasFor("another.example", "fp_foreign2", "cs_foreign2", id, "20.00", now)
	f.providerHas("fp_nocheckout2", "cs_nocheckout2", id, "20.00", now)
	if err := payments.Reconcile(f.ctx()); err != nil {
		t.Fatal(err)
	}
	if n, err := db.Table("pannier_payments").WhereEq("id", "fp_foreign2").Count(f.ctx()); err != nil || n != 0 {
		t.Errorf("reconciliation recorded another site's payment: %d, %v", n, err)
	}
	if l := f.ledger("fp_nocheckout2"); str(l.Outcome) != "unmatched" || f.refundOf("fp_nocheckout2") != "" {
		t.Errorf("reconciliation, a payment on no checkout of the site's: %+v, refund %q", l, f.refundOf("fp_nocheckout2"))
	}
	// The sweep leaves them be.
	f.client.Travel(2 * time.Minute)
	if err := payments.Sweep(f.ctx()); err != nil {
		t.Fatal(err)
	}
	if f.refundOf("fp_nocheckout") != "" || f.refundOf("fp_nocheckout2") != "" {
		t.Error("the sweep refunded an unmatched payment")
	}
	// A checkout the site recorded for the order before it changed is
	// still the site's: its payment is refunded (TestACheckoutIsBoundToTheRevision).
}

// Finding 2: "refunded already" is looked up, never taken for a failure.
// The provider says so once (its refund not found): the refund stays
// unresolved, and the sweep asks again and records it.
func TestAnAlreadyRefundedAnswerIsNotAFailure(t *testing.T) {
	f := newFixture(t)
	r := f.hold("O-1", 1, "20.00")
	p := f.pay(r, "20.00", date.Now(f.ctx()))
	f.deliver(p).AssertNoContent()
	once := true
	f.provider.hooks.refund = func(context.Context, string, string, string) (payments.Refund, error, bool) {
		if once {
			once = false
			return payments.Refund{}, payments.ErrRefunded, true
		}
		return payments.Refund{}, nil, false
	}
	rec := f.order(r["id"].(string))
	// Its error goes to the log: the action's transaction committed.
	if err := db.Transaction(f.ctx(), func(ctx context.Context) error {
		return f.orders.RefundPayment(ctx, rec, "Refunded on request.")
	}); err != nil {
		t.Fatal(err)
	}
	if l := f.ledger(p); str(l.Refund) != "decided" {
		t.Fatalf("after \"refunded already\": %+v; want decided, never failed", l)
	}
	if s, err := f.orders.State(f.ctx(), f.order(r["id"].(string))); err != nil || s.Refund != payments.Refunding {
		t.Errorf("state %+v, %v; want refunding", s, err)
	}
	if err := payments.Sweep(f.ctx()); err != nil {
		t.Fatal(err)
	}
	if l, got := f.ledger(p), f.order(r["id"].(string)); str(l.Refund) != payments.RefundSucceeded || got["refund_ref"] != f.refundOf(p) || f.refundOf(p) == "" {
		t.Errorf("after the sweep: %+v, record %v", l, got["refund_ref"])
	}
}

// Finding 3: a checkout is opened, recorded and given up only at the
// revision the payer was shown. A record changed before OpenCheckout, or
// while the provider made the checkout, takes no payment, and the new
// checkout is expired at the provider; GiveUp at an old revision leaves
// the record held, with or without its process.
func TestTheRevisionThePayerWasShownIsKept(t *testing.T) {
	f := newFixture(t)
	r := f.hold("O-1", 1, "20.00")
	id := r["id"].(string)
	co := payments.Checkout{SuccessURL: "http://example.com/ok", CancelURL: "http://example.com/no"}
	// The page read revision 1; the order was given to someone else since.
	if _, err := f.sys().Update(f.ctx(), id, map[string]any{"revision": 2, "quantity": 3}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.orders.OpenCheckout(f.ctx(), id, 1, co); !errors.Is(err, payments.ErrNotPayable) {
		t.Errorf("a checkout for revision 1 of an order at 2: %v; want ErrNotPayable", err)
	}
	if n, err := db.Table("fakepay_checkouts").WhereEq("record", id).Count(f.ctx()); err != nil || n != 0 {
		t.Errorf("%d checkouts made at the provider (%v); want none", n, err)
	}
	// Changed while the provider makes the checkout.
	var made string
	f.provider.hooks.newCheckout = func(ctx context.Context, c payments.Checkout, checkout string) {
		made = checkout
		if c.Revision != 2 || c.Site != site {
			t.Errorf("the provider was asked for revision %d of site %q", c.Revision, c.Site)
		}
		if _, err := f.sys().Update(ctx, id, map[string]any{"revision": 3, "quantity": 4}); err != nil {
			t.Error(err)
		}
	}
	if _, err := f.orders.OpenCheckout(f.ctx(), id, 2, co); !errors.Is(err, payments.ErrNotPayable) {
		t.Errorf("an order changed while its checkout was made: %v; want ErrNotPayable", err)
	}
	f.provider.hooks.newCheckout = nil
	var status string
	if err := db.Table("fakepay_checkouts").Select("status").WhereEq("id", made).FirstInto(f.ctx(), &status); err != nil || status != "expired" {
		t.Errorf("the checkout not recorded: %q, %v; want expired at the provider", status, err)
	}
	if n, err := db.Table("pannier_checkouts").WhereEq("record_id", id).Count(f.ctx()); err != nil || n != 0 {
		t.Errorf("%d checkouts recorded (%v); want none", n, err)
	}
	// Given up from the page of revision 2: still held, by its process.
	if err := f.orders.GiveUp(f.ctx(), id, 2); err != nil {
		t.Fatal(err)
	}
	if got := f.order(id); got["status"] != "held" {
		t.Errorf("given up at an old revision: %v; want held", got["status"])
	}
	// And with no process to tell.
	runs, err := workflow.Runs(f.ctx(), workflow.Filter{Workflow: "pannier.payments.hold", Attributes: map[string]string{"order": "O-1"}})
	if err != nil || len(runs) != 1 {
		t.Fatalf("runs %v, %v", runs, err)
	}
	if runs[0].Status.Ended() {
		t.Fatalf("the process ended: %v", runs[0].Status)
	}
	if ok, err := workflow.Cancel(f.ctx(), runs[0].ID, "test"); !ok || err != nil {
		t.Fatalf("cancel: %v, %v", ok, err)
	}
	if err := f.orders.GiveUp(f.ctx(), id, 2); err != nil {
		t.Fatal(err)
	}
	if got := f.order(id); got["status"] != "held" {
		t.Errorf("given up at an old revision, no process: %v; want held", got["status"])
	}
	// At the revision it is at, it is released, and a checkout opens.
	if _, err := f.orders.OpenCheckout(f.ctx(), id, 3, co); err != nil {
		t.Errorf("a checkout at the order's revision: %v", err)
	}
	if err := f.orders.GiveUp(f.ctx(), id, 3); err != nil {
		t.Fatal(err)
	}
	if got := f.order(id); got["status"] != "released" {
		t.Errorf("given up at its revision: %v; want released", got["status"])
	}
}

// Finding 4: payable collections cannot have drafts, three statuses must
// differ, and no field may serve two roles.
func TestDraftsAndAliasesAreRefused(t *testing.T) {
	drafted := ordersCollection()
	drafted.Name, drafted.Kind, drafted.Drafts, drafted.Rules = "drafted", schema.Content, true, nil
	reg, err := schema.NewRegistry(ordersCollection(), drafted)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		c    payments.Collection
		want string
	}{
		{payments.Collection{Name: "drafted", Currency: "EUR"}, "has drafts"},
		{payments.Collection{Name: "orders", Currency: "EUR", Confirmed: "held"}, "three different statuses"},
		{payments.Collection{Name: "orders", Currency: "EUR", Released: "confirmed"}, "three different statuses"},
		{payments.Collection{Name: "orders", Currency: "EUR", RefundRef: "payment_ref"}, `names the field "payment_ref" for both PaymentRef and RefundRef`},
		{payments.Collection{Name: "orders", Currency: "EUR", Paid: "amount_due"}, `names the field "amount_due" for both AmountDue and Paid`},
	} {
		c := tc.c
		p := payments.MustNew(payments.Config{Provider: provider{}, Site: site, Collections: []*payments.Collection{&c}})
		if err := p.PaymentsParts().Check(reg); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%+v: %v; want %q", tc.c, err, tc.want)
		}
	}
	if _, err := payments.New(payments.Config{Provider: provider{}, Collections: []*payments.Collection{{Name: "orders", Currency: "EUR"}}}); err == nil || !strings.Contains(err.Error(), "Config.Site") {
		t.Errorf("no site's mark: %v", err)
	}
}

// Finding 5: RefundPayment refunds only the record's own payment as the
// ledger has it: another record's reference, or another amount, is refused
// before the provider is asked.
func TestRefundPaymentChecksTheLedger(t *testing.T) {
	f := newFixture(t)
	// The same amount, so only the ledger's record tells them apart.
	a, b := f.hold("O-A", 1, "20.00"), f.hold("O-B", 1, "20.00")
	pa, pb := f.pay(a, "20.00", date.Now(f.ctx())), f.pay(b, "20.00", date.Now(f.ctx()))
	f.deliver(pa).AssertNoContent()
	f.deliver(pb).AssertNoContent()
	bid := b["id"].(string)
	refund := func() error {
		rec := f.order(bid)
		return db.Transaction(f.ctx(), func(ctx context.Context) error {
			return f.orders.RefundPayment(ctx, rec, "Refunded on request.")
		})
	}
	// B carries A's payment (bad data, an import).
	if _, err := db.Table("orders").WhereEq("id", bid).Update(f.ctx(), db.Values{"payment_ref": pa}); err != nil {
		t.Fatal(err)
	}
	if err := refund(); !errors.Is(err, payments.ErrNotItsPayment) {
		t.Errorf("B with A's payment: %v; want ErrNotItsPayment", err)
	}
	// B with its own payment, but another amount.
	if _, err := db.Table("orders").WhereEq("id", bid).Update(f.ctx(), db.Values{"payment_ref": pb, "amount_paid": "99.00"}); err != nil {
		t.Fatal(err)
	}
	if err := refund(); !errors.Is(err, payments.ErrNotItsPayment) {
		t.Errorf("B for another amount: %v; want ErrNotItsPayment", err)
	}
	if f.refundOf(pa) != "" || f.refundOf(pb) != "" {
		t.Errorf("the provider was asked: A %q, B %q", f.refundOf(pa), f.refundOf(pb))
	}
	for _, p := range []string{pa, pb} {
		if l := f.ledger(p); l.Refund != nil {
			t.Errorf("%s: a refund was decided: %+v", p, l)
		}
	}
	// As it should be, it is refunded.
	if _, err := db.Table("orders").WhereEq("id", bid).Update(f.ctx(), db.Values{"amount_paid": "20.00"}); err != nil {
		t.Fatal(err)
	}
	if err := refund(); err != nil {
		t.Fatal(err)
	}
	if f.refundOf(pb) == "" || f.refundOf(pa) != "" {
		t.Errorf("B's own refund: B %q, A %q", f.refundOf(pb), f.refundOf(pa))
	}
	// A payment the ledger never recorded (a seed's, an import's) is refused
	// too: TestAPaymentTheLedgerNeverRecordedIsNotRefunded.
}

// Finding 6: a stale answer never undoes a recorded refund. The provider's
// "pending" comes back after the sweep has recorded the refund done: the
// refund stays done, on the payment and the record.
func TestALateRefundAnswerNeverUndoesASuccess(t *testing.T) {
	f := newFixture(t)
	r := f.hold("O-1", 1, "20.00")
	id := r["id"].(string)
	p := f.pay(r, "20.00", date.Now(f.ctx()))
	f.deliver(p).AssertNoContent()
	first := true
	f.provider.hooks.refund = func(ctx context.Context, paymentID, _, _ string) (payments.Refund, error, bool) {
		if !first {
			return payments.Refund{}, nil, false
		}
		first = false
		// The first answer is held up; meanwhile the sweep asks, and the
		// provider says done.
		if err := payments.Sweep(ctx); err != nil {
			t.Error(err)
		}
		return payments.Refund{ID: f.refundOf(paymentID), Status: payments.RefundPending}, nil, true
	}
	rec := f.order(id)
	if err := db.Transaction(f.ctx(), func(ctx context.Context) error {
		return f.orders.RefundPayment(ctx, rec, "Refunded on request.")
	}); err != nil {
		t.Fatal(err)
	}
	l, got := f.ledger(p), f.order(id)
	if str(l.Refund) != payments.RefundSucceeded || got["refund_ref"] == nil || got["refund_ref"] != str(l.RefundRef) {
		t.Errorf("after a stale pending: %+v, record %v; want succeeded on both", l, got["refund_ref"])
	}
	if s, err := f.orders.State(f.ctx(), got); err != nil || s.OwnRefund != payments.Refunded || s.Unresolved() {
		t.Errorf("state %+v, %v; want refunded", s, err)
	}
}

// Finding 12: a payment is taken only once captured, with its time: one
// the provider has no time of capture for is refused by the webhook, and
// not recorded, so its corrected replay is.
func TestAPaymentWithoutACaptureTimeIsNotTaken(t *testing.T) {
	f := newFixture(t)
	r := f.hold("O-1", 1, "20.00")
	p := f.pay(r, "20.00", date.Now(f.ctx()))
	if _, err := db.Table("fakepay_payments").WhereEq("id", p).Update(f.ctx(), db.Values{"captured_at": time.Time{}}); err != nil {
		t.Fatal(err)
	}
	f.deliver(p).AssertBadRequest()
	if n, err := db.Table("pannier_payments").WhereEq("id", p).Count(f.ctx()); err != nil || n != 0 {
		t.Errorf("a payment with no time of capture was recorded: %d, %v", n, err)
	}
	if got := f.order(r["id"].(string)); got["status"] != "held" {
		t.Errorf("the order: %v; want held", got["status"])
	}
	if _, err := db.Table("fakepay_payments").WhereEq("id", p).Update(f.ctx(), db.Values{"captured_at": date.Now(f.ctx()).UTC().Truncate(time.Second)}); err != nil {
		t.Fatal(err)
	}
	f.deliver(p).AssertNoContent()
	if got := f.order(r["id"].(string)); got["status"] != "confirmed" {
		t.Errorf("the corrected replay: %v; want confirmed", got["status"])
	}
}

// Finding 14: a page's payment state is one snapshot. A payment recorded
// between State's two reads leaves its checkout unheard ("a payment may be
// on its way"), never "nothing was taken".
func TestAPagesPaymentStateIsOneSnapshot(t *testing.T) {
	f := newFixture(t)
	r := f.hold("O-1", 1, "20.00")
	id := r["id"].(string)
	page, err := f.orders.OpenCheckout(f.ctx(), id, 1, payments.Checkout{SuccessURL: "http://example.com/ok", CancelURL: "http://example.com/no"})
	if err != nil {
		t.Fatal(err)
	}
	checkout := page[strings.Index(page, "id=")+3:]
	restore := payments.BetweenStateReads(func(ctx context.Context) {
		if err := db.Table("pannier_payments").Insert(ctx, db.Values{
			"id": "fp_gap", "event_id": "evt_gap", "checkout": checkout, "collection": "orders", "record_id": id,
			"amount": "20.00", "currency": "EUR", "received_at": date.Now(ctx).UTC(), "recorded_at": date.Now(ctx).UTC(),
		}); err != nil {
			t.Error(err)
		}
	})
	s, err := f.orders.State(f.ctx(), f.order(id))
	restore()
	if err != nil {
		t.Fatal(err)
	}
	if !s.Unheard && !s.Undecided {
		t.Errorf("a payment recorded between the reads: %+v; want unheard (a payment may be on its way)", s)
	}
	if s, err := f.orders.State(f.ctx(), f.order(id)); err != nil || !s.Undecided || s.Unheard {
		t.Errorf("read again: %+v, %v; want undecided, heard", s, err)
	}
}

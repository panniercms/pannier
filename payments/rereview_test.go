package payments_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"go.laravel.com/date"
	"go.laravel.com/db"

	"github.com/panniercms/pannier/payments"
)

// The fixes after the payments re-review of 2026-12-19. Each test names its
// finding.

// Re-review 1: RefundPayment refunds only a payment the ledger recorded as
// the record's. Another site's payment, ignored when it came, then put on
// an order (bad data, an import), is refused before the provider is asked,
// and so is a payment of this site's that the ledger never recorded; the
// ledger gains no entry for either.
func TestAPaymentTheLedgerNeverRecordedIsNotRefunded(t *testing.T) {
	f := newFixture(t)
	a, b := f.hold("O-A", 1, "20.00"), f.hold("O-B", 1, "20.00")
	f.providerHasFor("other.example", "fp_foreign", "cs_other", a["id"].(string), "20.00", date.Now(f.ctx()))
	f.deliver("fp_foreign").AssertNoContent()
	f.providerHas("fp_imported", "cs_imported", b["id"].(string), "20.00", date.Now(f.ctx()))

	for _, p := range []string{"fp_foreign", "fp_imported"} {
		if _, err := db.Table("orders").WhereEq("id", b["id"]).Update(f.ctx(), db.Values{"status": "confirmed", "payment_ref": p, "amount_paid": "20.00"}); err != nil {
			t.Fatal(err)
		}
		rec := f.order(b["id"].(string))
		err := db.Transaction(f.ctx(), func(ctx context.Context) error { return f.orders.RefundPayment(ctx, rec, "Refunded on request.") })
		if !errors.Is(err, payments.ErrNotItsPayment) {
			t.Errorf("%s: %v; want ErrNotItsPayment", p, err)
		}
		if ref := f.refundOf(p); ref != "" {
			t.Errorf("%s was refunded at the provider: %s", p, ref)
		}
		if n, err := db.Table("pannier_payments").WhereEq("id", p).Count(f.ctx()); err != nil || n != 0 {
			t.Errorf("%s was entered in the ledger: %d, %v", p, n, err)
		}
	}
}

// Re-review 4: what is reported after a refund is what is recorded. The
// provider's first answer is held up while the sweep finds the refund done
// and records it; that stale answer then says "failed". The refund stays
// done, and nothing reports a failure (which would have someone repay it).
func TestAStaleFailedAnswerIsNotReported(t *testing.T) {
	f := newFixture(t)
	r := f.hold("O-1", 1, "20.00")
	id := r["id"].(string)
	p := f.pay(r, "20.00", date.Now(f.ctx()))
	f.deliver(p).AssertNoContent()
	// Decided, the provider out of reach: the sweep asks again.
	f.provider.down.Store(true)
	rec := f.order(id)
	if err := db.Transaction(f.ctx(), func(ctx context.Context) error { return f.orders.RefundPayment(ctx, rec, "Refunded on request.") }); err != nil {
		t.Fatal(err)
	}
	f.provider.down.Store(false)
	first := true
	f.provider.hooks.refund = func(ctx context.Context, _, _, _ string) (payments.Refund, error, bool) {
		if !first {
			return payments.Refund{}, nil, false
		}
		first = false
		if err := payments.Sweep(ctx); err != nil {
			t.Error(err)
		}
		return payments.Refund{ID: "re_failed", Status: payments.RefundFailed}, nil, true
	}
	if err := payments.Sweep(f.ctx()); err != nil {
		t.Errorf("the sweep with a stale failed answer: %v; want none, the refund is recorded done", err)
	}
	l, got := f.ledger(p), f.order(id)
	if str(l.Refund) != payments.RefundSucceeded || str(l.RefundRef) != f.refundOf(p) || got["refund_ref"] != f.refundOf(p) {
		t.Errorf("after a stale failed answer: %+v, record %v; want succeeded with %s", l, got["refund_ref"], f.refundOf(p))
	}
}

// Re-review 5: a payment whose amount or currency is malformed is not
// recorded, and its delivery stays retryable (400 to the webhook, an error
// to reconciliation), so the corrected one is. Meanwhile its checkout is
// marked paid: the order's page says a payment may have been taken, and no
// other payment is taken.
func TestAMalformedPaymentStaysRetryableAndBlocks(t *testing.T) {
	for _, tc := range []struct {
		name, amount, currency string
		reconcile              bool
	}{
		{"one decimal", "20.0", "EUR", false},
		{"no amount", "", "EUR", false},
		{"more digits than a record holds", strings.Repeat("9", 20) + ".00", "EUR", false},
		{"lower-case currency", "20.00", "eur", false},
		{"one decimal, reconciled", "20.0", "EUR", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t)
			r := f.hold("O-1", 1, "20.00")
			id := r["id"].(string)
			if err := f.orders.RecordCheckout(f.ctx(), "cs_match", r, "20.00"); err != nil {
				t.Fatal(err)
			}
			f.providerHas("fp_match", "cs_match", id, "20.00", date.Now(f.ctx()))
			if _, err := db.Table("fakepay_payments").WhereEq("id", "fp_match").Update(f.ctx(), db.Values{"amount": tc.amount, "currency": tc.currency}); err != nil {
				t.Fatal(err)
			}
			if tc.reconcile {
				if err := payments.Reconcile(f.ctx()); err == nil || !strings.Contains(err.Error(), "malformed") {
					t.Errorf("reconciliation of a malformed payment: %v; want an error", err)
				}
			} else {
				f.deliver("fp_match").AssertBadRequest()
			}
			if n, err := db.Table("pannier_payments").WhereEq("id", "fp_match").Count(f.ctx()); err != nil || n != 0 {
				t.Errorf("a malformed payment was recorded: %d, %v", n, err)
			}
			if f.refundOf("fp_match") != "" {
				t.Error("a malformed payment was refunded")
			}
			if s, err := f.orders.State(f.ctx(), f.order(id)); err != nil || !s.Unheard || !s.Unresolved() {
				t.Errorf("state %+v (unresolved %v), %v; want a payment that may have been taken, unresolved", s, s.Unresolved(), err)
			}
			if _, err := f.orders.OpenCheckout(f.ctx(), id, 1, payments.Checkout{SuccessURL: "http://example.com/ok", CancelURL: "http://example.com/no"}); !errors.Is(err, payments.ErrNotPayable) {
				t.Errorf("another checkout beside a malformed payment: %v; want ErrNotPayable", err)
			}

			// The adapter fixed: the next delivery, or reconciliation, records it.
			if _, err := db.Table("fakepay_payments").WhereEq("id", "fp_match").Update(f.ctx(), db.Values{"amount": "20.00", "currency": "EUR"}); err != nil {
				t.Fatal(err)
			}
			if tc.reconcile {
				if err := payments.Reconcile(f.ctx()); err != nil {
					t.Fatal(err)
				}
			} else {
				f.deliver("fp_match").AssertNoContent()
			}
			if got := f.order(id); got["status"] != "confirmed" || got["payment_ref"] != "fp_match" {
				t.Errorf("the corrected payment: %v, %v; want confirmed with fp_match", got["status"], got["payment_ref"])
			}
			if s, err := f.orders.State(f.ctx(), f.order(id)); err != nil || s.Unheard || s.Unresolved() {
				t.Errorf("state %+v, %v; want heard and resolved", s, err)
			}
		})
	}
}

// Re-review 5: a payment on a checkout the site recorded for one order but
// reported for another is kept aside, unmatched; the order whose checkout
// was paid takes no other payment, and its page never says nothing was
// taken.
func TestAPaymentOnAnotherOrdersCheckoutBlocksThatOrder(t *testing.T) {
	f := newFixture(t)
	a, b := f.hold("O-A", 1, "20.00"), f.hold("O-B", 1, "20.00")
	if err := f.orders.RecordCheckout(f.ctx(), "cs_a", a, "20.00"); err != nil {
		t.Fatal(err)
	}
	f.providerHas("fp_crossed", "cs_a", b["id"].(string), "20.00", date.Now(f.ctx()))
	f.deliver("fp_crossed").AssertNoContent()
	if l := f.ledger("fp_crossed"); str(l.Outcome) != "unmatched" || l.Refund != nil {
		t.Errorf("a payment on another order's checkout: %+v; want unmatched", l)
	}
	aid := a["id"].(string)
	if s, err := f.orders.State(f.ctx(), f.order(aid)); err != nil || !s.Unheard || !s.Unresolved() {
		t.Errorf("A's state %+v, %v; want a payment that may have been taken, unresolved", s, err)
	}
	if _, err := f.orders.OpenCheckout(f.ctx(), aid, 1, payments.Checkout{SuccessURL: "http://example.com/ok", CancelURL: "http://example.com/no"}); !errors.Is(err, payments.ErrNotPayable) {
		t.Errorf("another checkout for A: %v; want ErrNotPayable", err)
	}
	if got := f.order(b["id"].(string)); got["status"] != "held" || got["payment_ref"] != nil {
		t.Errorf("B: %v; want held, no payment", got)
	}
}

// Re-review 6: OpenCheckout reads the order's payments again under its
// lock. A payment for another amount is recorded while the provider makes
// the page, and its refund is pending: the page is refused and expired at
// the provider, and no checkout is recorded.
func TestOpenCheckoutRechecksThePaymentsUnderItsLock(t *testing.T) {
	f := newFixture(t)
	r := f.hold("O-1", 1, "20.00")
	id := r["id"].(string)
	p := f.pay(r, "15.00", date.Now(f.ctx()))
	f.provider.hooks.refund = func(context.Context, string, string, string) (payments.Refund, error, bool) {
		return payments.Refund{ID: "re_pending", Status: payments.RefundPending}, nil, true
	}
	var made string
	f.provider.hooks.newCheckout = func(_ context.Context, _ payments.Checkout, checkout string) {
		made = checkout
		f.deliver(p).AssertNoContent()
	}
	page, err := f.orders.OpenCheckout(f.ctx(), id, 1, payments.Checkout{SuccessURL: "http://example.com/ok", CancelURL: "http://example.com/no"})
	if !errors.Is(err, payments.ErrNotPayable) {
		t.Errorf("a checkout beside a refund not done: %q, %v; want ErrNotPayable", page, err)
	}
	var status string
	if err := db.Table("fakepay_checkouts").Select("status").WhereEq("id", made).FirstInto(f.ctx(), &status); err != nil || status != "expired" {
		t.Errorf("the refused checkout: %q, %v; want expired at the provider", status, err)
	}
	if n, err := db.Table("pannier_checkouts").WhereEq("id", made).Count(f.ctx()); err != nil || n != 0 {
		t.Errorf("the refused checkout was recorded: %d, %v", n, err)
	}
	if s, err := f.orders.State(f.ctx(), f.order(id)); err != nil || s.Refund != payments.Refunding {
		t.Errorf("state %+v, %v; want refunding", s, err)
	}
}

// The payments recheck of 2026-12-19, finding 3: a provider that reports a
// refund succeeded without saying which refund it is records nothing, and
// is asked again; once it names the refund, the payment and the record are
// recorded together.
func TestARefundWithoutItsIDIsAskedAgain(t *testing.T) {
	f := newFixture(t)
	r := f.hold("A", 1, "20.00")
	id := r["id"].(string)
	p := f.pay(r, "20.00", date.Now(f.ctx()))
	f.deliver(p).AssertNoContent()
	f.provider.hooks.refund = func(context.Context, string, string, string) (payments.Refund, error, bool) {
		return payments.Refund{Status: payments.RefundSucceeded}, nil, true
	}
	rec := f.order(id)
	_ = db.Transaction(f.ctx(), func(ctx context.Context) error { return f.orders.RefundPayment(ctx, rec, "refund") })
	if err := payments.Sweep(f.ctx()); !errors.Is(err, payments.ErrRefundWithoutID) {
		t.Errorf("sweep: %v; want ErrRefundWithoutID", err)
	}
	if got := str(f.ledger(p).Refund); got == payments.RefundSucceeded {
		t.Errorf("a refund without its ID was recorded as %q", got)
	}
	if ref := f.order(id)["refund_ref"]; ref != nil {
		t.Errorf("the record has a refund reference: %v", ref)
	}
	f.provider.hooks.refund = nil
	if err := payments.Sweep(f.ctx()); err != nil {
		t.Fatal(err)
	}
	if got, ref := str(f.ledger(p).Refund), f.order(id)["refund_ref"]; got != payments.RefundSucceeded || ref == nil {
		t.Errorf("after the provider names the refund: ledger %q, record %v; want succeeded on both", got, ref)
	}
}

package payments

import (
	"context"
	"time"

	"go.laravel.com/db"

	"github.com/panniercms/pannier/internal/store"
)

// How a refund stands, as a page says it to the payer.
type RefundState string

const (
	// Refunding: decided, or the provider is working on it.
	Refunding RefundState = "refunding"
	// Unrefundable: the provider could not return the money; someone
	// must, another way.
	Unrefundable RefundState = "failed"
	// Refunded: the provider says it is done. A refund counts (on a page,
	// in a balance, in an email) only once it is Refunded.
	Refunded RefundState = "refunded"
)

// refundState is a refund_status as a page says it, or "" for none.
func refundState(status *string) RefundState {
	switch {
	case status == nil || *status == "":
		return ""
	case *status == RefundSucceeded:
		return Refunded
	case *status == RefundFailed:
		return Unrefundable
	}
	return Refunding
}

// State is what a record's page says of its payments, from what is
// recorded.
type State struct {
	// Undecided says a payment is recorded but not yet settled.
	Undecided bool
	// Refund is how the refunds of the record's payments stand, the least
	// finished of them: Unrefundable, then Refunding, then Refunded; ""
	// with none. While one is not Refunded, the payer is not asked to pay
	// again.
	Refund RefundState
	// LatestRefunded says the payment taken on the record's latest
	// checkout was refunded (one for another amount, say): the payer may
	// pay again.
	LatestRefunded bool
	// OwnRefund is how the refund of the record's own payment (its
	// PaymentRef) stands, or "". The payment counts as paid until it is
	// Refunded.
	OwnRefund RefundState
	// Unheard says a payment may have been taken that has not reached the
	// site: a payment page of the record is still open, could not be
	// closed, or was paid, and no payment from it is recorded. Without
	// one, nothing was taken.
	Unheard bool

	// paidUnheard says a payment page of the record is known to be paid
	// (it could not be expired, or its payment came malformed or on
	// another record) and no payment from it is recorded.
	paidUnheard bool
}

// Unresolved says a refund is not done, a payment not settled, or a
// payment page of the record is known to be paid and its payment is not
// recorded: the payer is not asked to pay again meanwhile, and
// OpenCheckout refuses.
func (s State) Unresolved() bool {
	return s.Undecided || s.Refund == Refunding || s.Refund == Unrefundable || s.paidUnheard
}

// State reads what the payments recorded for a record say. record needs
// its id and PaymentRef.
//
// It is one snapshot: the record's payments are read first, then its
// checkouts, and a checkout counts as heard from only when its payment is
// among the payments read. A payment recorded between the two reads
// leaves its checkout unheard, which says "a payment may be on its way",
// never "nothing was taken".
func (c *Collection) State(ctx context.Context, record store.Record) (State, error) {
	id := str(record["id"])
	var rows []struct {
		ID       string  `db:"id"`
		Checkout string  `db:"checkout"`
		Outcome  *string `db:"outcome"`
		Refund   *string `db:"refund_status"`
	}
	if err := db.Table(paymentsTable).Select("id", "checkout", "outcome", "refund_status").
		WhereEq("collection", c.Name).WhereEq("record_id", id).GetInto(ctx, &rows); err != nil {
		return State{}, err
	}
	if betweenStateReads != nil {
		betweenStateReads(ctx)
	}
	var checkouts []struct {
		ID      string     `db:"id"`
		Created time.Time  `db:"created_at"`
		Closed  *time.Time `db:"closed_at"`
		Paid    bool       `db:"paid"`
	}
	if err := db.Table(checkoutsTable).Select("id", "created_at", "closed_at", "paid").WhereEq("collection", c.Name).WhereEq("record_id", id).
		OrderByDesc("created_at").OrderByDesc("id").GetInto(ctx, &checkouts); err != nil {
		return State{}, err
	}
	heard := map[string]bool{}
	for _, r := range rows {
		heard[r.Checkout] = true
	}
	var s State
	latest := ""
	for i, co := range checkouts {
		if i == 0 {
			latest = co.ID
		}
		if (co.Closed == nil || co.Paid) && !heard[co.ID] {
			s.Unheard = true
			s.paidUnheard = s.paidUnheard || co.Paid
		}
	}
	rank := map[RefundState]int{"": 0, Refunded: 1, Refunding: 2, Unrefundable: 3}
	for _, r := range rows {
		if r.Outcome != nil && *r.Outcome == outcomeUnmatched {
			continue // not the record's: a person looks at it
		}
		refund := refundState(r.Refund)
		s.Undecided = s.Undecided || r.Outcome == nil && refund == ""
		if rank[refund] > rank[s.Refund] {
			s.Refund = refund
		}
		s.LatestRefunded = s.LatestRefunded || refund == Refunded && latest != "" && r.Checkout == latest
		if r.ID == str(record[c.PaymentRef]) {
			s.OwnRefund = refund
		}
	}
	return s, nil
}

// betweenStateReads runs between State's two reads, in tests only
// (export_test.go), to record a payment in the gap.
var betweenStateReads func(context.Context)

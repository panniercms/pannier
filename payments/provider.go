package payments

import (
	"context"
	"errors"
	"net/http"
	"time"
)

// Provider is the application's payment provider, as the payments see it:
// six calls an adapter makes over the provider's own library (what each
// must do is in docs/payments.md; Pannier ships no real one, so no
// provider's library is Pannier's dependency). payments/fakepay is a
// pretend one, for development and tests.
//
// Amounts are decimal strings in the currency's main unit with two
// decimals, as "145.00" (digits, a point, two digits; no sign, no leading
// zero), and currencies ISO 4217 codes in capitals, as "GBP"; an adapter
// converts them to and from the provider's. A payment reported otherwise
// is not recorded until it is reported so. IDs are at most 191 bytes.
type Provider interface {
	// NewCheckout opens a payment page for c, and returns its ID and the
	// address to send the payer to.
	NewCheckout(ctx context.Context, c Checkout) (id, url string, err error)
	// ExpireCheckout closes a payment page nobody has paid, so it takes
	// no payment from then on. A page paid already is ErrCheckoutPaid.
	ExpireCheckout(ctx context.Context, id string) error
	// Payment fetches a payment from the provider, to check what a
	// webhook's event says. One the provider does not have is
	// ErrNoPayment.
	Payment(ctx context.Context, id string) (Payment, error)
	// Recent lists the payments the provider captured since a time, for
	// reconciliation: payments whose webhook never reached the site.
	Recent(ctx context.Context, since time.Time) ([]Payment, error)
	// Refund refunds a payment in full, once, and says how its refund
	// stands now. It looks the refund up first, at the provider: the one
	// made with key (carried in the refund's metadata), or one the payment
	// has already, made another way, such as in the provider's dashboard;
	// only when the payment has none does it create one, with key as the
	// provider's idempotency key and in its metadata. So asking again is
	// safe, tells how a refund the site is unsure of went, and never
	// relies on a replayed answer. The refund is done (RefundSucceeded)
	// once the payment's succeeded refunds cover it in full, in whatever
	// order the provider lists them; it is RefundFailed only when no
	// refund succeeded or is pending that could cover it, never beside a
	// success. A payment the provider does not have is ErrNoPayment. A
	// provider that says the payment is refunded already when no refund
	// can be found is ErrRefunded: the payments keep the refund unresolved
	// and ask again, never take it for a failure.
	Refund(ctx context.Context, paymentID, amount, key string) (Refund, error)
	// VerifyWebhook checks that a request to the webhook comes from the
	// provider (its signature on the raw body, recent enough) and reads
	// its event. Any error is answered 400 and nothing is recorded. The
	// body is at most 64 KiB.
	VerifyWebhook(r *http.Request) (Event, error)
}

// Checkout is a payment page the payments ask the provider for. The
// application gives the words and the addresses (Collection.OpenCheckout);
// the payments fill in the rest.
type Checkout struct {
	// Site is the site's mark (Config.Site), and Collection and Record are
	// what is paid for. The provider must carry the three back on the
	// payment, as its metadata, as Payment's: a payment without the site's
	// mark is another site's, or another integration's on the same
	// provider account, and is ignored.
	Site, Collection, Record string
	// Revision is the record's revision the checkout is for, which the
	// payments recorded with it. A provider may carry it in its metadata;
	// the payments go by their own record of it.
	Revision int
	// Amount and Currency are what the page takes: the record's amount
	// due, in the collection's currency.
	Amount, Currency string
	// Description is shown on the page, such as "Deposit for Orchard,
	// BK-2026-0042". Merchant is the site's name, for a provider whose
	// page shows one.
	Description, Merchant string
	// SuccessURL and CancelURL are where the payer's browser goes after
	// paying, or after the payment failed or was abandoned.
	SuccessURL, CancelURL string
	// Expires is when the page stops taking the payment: the hold's end.
	Expires time.Time
	// Webhook is the site's webhook address, for a provider that takes one
	// per checkout; most are given it once, in their dashboard.
	Webhook string
}

// Payment is a payment as the provider reports it.
type Payment struct {
	// ID is the provider's payment ID, and Checkout the page it was taken
	// on.
	ID, Checkout string
	// Site, Collection and Record are what it is for, from the checkout's
	// metadata (Checkout's).
	Site, Collection, Record string
	Amount, Currency         string
	// Status is Captured once the money is taken; any other value is not
	// a payment yet.
	Status string
	// CapturedAt is when the payment succeeded, from the provider's own
	// record: the time that counts against the hold, whenever the site
	// hears of it. Not when the payment was begun: a payment begun in time
	// that succeeds after the hold's end is late. Payment and Recent must
	// take it from the same verified field, so the webhook and
	// reconciliation decide a payment alike; with no such time yet, the
	// payment is not Captured.
	CapturedAt time.Time
	// Event is the event that told the site, if one did. The provider's
	// Payment and Recent leave it empty.
	Event string
}

// Captured is the status of a payment whose money is taken.
const Captured = "captured"

// Event is what the provider's webhook says happened.
type Event struct {
	// ID is the event's, the same on each delivery of it.
	ID string
	// Type is PaymentSucceeded for a captured payment. The payments act
	// on that type only, and acknowledge every other.
	Type string
	// Payment is the payment it is about, as the event says. The payments
	// fetch it from the provider and compare before believing it.
	Payment Payment
}

// PaymentSucceeded is the type of the event for a captured payment.
const PaymentSucceeded = "payment.succeeded"

// Refund is a refund as the provider reports it.
type Refund struct {
	ID string
	// Status is RefundPending, RefundSucceeded or RefundFailed.
	Status string
}

// How the provider says a refund stands.
const (
	// RefundPending: the provider is working on it; the sweep asks again.
	RefundPending = "pending"
	// RefundSucceeded: the money is on its way back.
	RefundSucceeded = "succeeded"
	// RefundFailed: the provider could not return it (a closed card):
	// someone must, another way.
	RefundFailed = "failed"
)

// The errors a Provider returns for answers the payments act on.
var (
	// ErrNoPayment: the provider does not have the payment.
	ErrNoPayment = errors.New("payments: the provider has no such payment")
	// ErrRefunded: the provider says the payment is refunded already, and
	// the refund could not be found. The payments keep the refund
	// unresolved and ask again; it is never taken for a failure.
	ErrRefunded = errors.New("payments: the provider says the payment is refunded already")
	// ErrCheckoutPaid: the payment page was paid already, so it cannot be
	// expired; its payment's event is on its way.
	ErrCheckoutPaid = errors.New("payments: the checkout is paid already")
)

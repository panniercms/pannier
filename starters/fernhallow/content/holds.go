package content

import (
	"context"
	"fmt"
	"math/big"
	"time"

	"github.com/panniercms/pannier/payments"
	"github.com/panniercms/pannier/payments/fakepay"
	"github.com/panniercms/pannier/store"
)

// Held bookings and their deposit, taken with Pannier's payments
// (github.com/panniercms/pannier/payments; docs/payments.md in Pannier's
// repository). Pannier keeps the bookkeeping: the hold's end and process,
// the checkouts and payments it records, the settlement under the
// booking's row lock, the refunds, the sweep and the reconciliation. This
// file says how bookings take part, and keeps what is Fernhallow's: the
// quote, its deposit and the check that a stay still fits its room.
//
//  1. A booking from the site is created held, with hold_expires_at
//     HoldFor ahead, and its quote frozen: the nightly rate, the total and
//     the deposit due (bookings.go). NoOverlap counts held bookings like
//     any other, so while one guest pays nobody else can book the room. Its
//     revision counts the changes to its guest and its stay.
//  2. Pay (handlers/payments.go) opens a checkout for the deposit due, at
//     the booking's revision the guest's page was for: Pannier records it
//     with that revision, under the booking's lock, only while the booking
//     is still at it, and a change to the booking expires the open ones.
//     "Choose other dates" gives the hold up at that revision too.
//  3. The provider's webhook, at /webhooks/fakepay, is Pannier's: it
//     checks the event, records the payment once, and settles.
//  4. A payment the provider took before the hold ended, on a checkout of
//     the booking as it is now, for the deposit due, confirms the booking
//     if the room still sleeps its guests (stillFits) and its rules allow
//     (NoOverlap, a calendar import since); any other payment is refunded.
//     A hold that has ended, payments.Grace after its end, or that the
//     guest gave up, is released.
//
// The provider here is fakepay, a pretend one, so the starter runs
// without an account anywhere. A real site gives its own provider instead
// (README, "Taking real payments").

// Currency is the deposits' currency.
const Currency = "GBP"

// BookingPayments is how bookings take part in payments: the deposit is
// the deposit due, written to deposit when paid. HoldFor is 30 minutes,
// or BOOKING_HOLD_MINUTES (bootstrap/app.go).
var BookingPayments = &payments.Collection{
	Name:        "bookings",
	AmountDue:   "deposit_due",
	Paid:        "deposit",
	Reference:   "reference",
	Currency:    Currency,
	HoldFor:     30 * time.Minute,
	Check:       stillFits,
	GaveUpNote:  "The guest chose other dates.",
	RefusedNote: "Paid, but the stay could not be confirmed, so the payment was refunded:",
}

// Payments is Pannier's Config.Payments (content.go): the pretend
// provider, and the bookings. Its webhook keeps the address it had. Site
// marks the site's payments at the provider: with a real provider account
// that other sites or tools also use, make it the site's domain (README,
// "Taking real payments").
var Payments = payments.MustNew(payments.Config{
	Provider:    fakepay.Package{},
	Site:        "fernhallow",
	Collections: []*payments.Collection{BookingPayments},
	WebhookPath: "/webhooks/fakepay",
})

// stillFits checks, before a deposit confirms a hold, that the room still
// sleeps the guests: a room made smaller since refunds the deposit and
// releases the hold. The "stay fits the room" rule checks the same on
// every confirmation (bookings.go), so a hold confirmed some other way is
// checked too.
func stillFits(ctx context.Context, b store.Record) error {
	room, err := RoomOf(ctx, idOf(b["room"]))
	if err != nil || room == nil {
		return err
	}
	if guests := toInt(b["guests"]); guests > room.Sleeps {
		return store.Invalid("guests", fmt.Sprintf("%s sleeps %d.", room.Name, room.Sleeps))
	}
	return nil
}

// Quote is a booking's price as it was when it was made, or when its stay
// last changed: what the booking pages, checkout and the emails show and
// take, whatever the room's rate is now.
type Quote struct {
	Rate, Total, Deposit string
}

// QuoteOf reads a booking's quote.
func QuoteOf(b store.Record) Quote {
	return Quote{Rate: Money(b["rate"]), Total: Money(b["total"]), Deposit: Money(b["deposit_due"])}
}

// Deposit is what a stay takes online: the first night. The rest is paid
// on arrival.
func (s Stay) Deposit() string {
	if s.Room == nil || s.Nights < 1 {
		return ""
	}
	return Money(s.Room.Rate)
}

// Balance is the total less the deposit.
func Balance(total, deposit string) string {
	t, ok1 := new(big.Rat).SetString(Money(total))
	d, ok2 := new(big.Rat).SetString(Money(deposit))
	if !ok1 {
		return ""
	}
	if !ok2 {
		return t.FloatString(2)
	}
	return t.Sub(t, d).FloatString(2)
}

// toTime reads a date and time field's value.
func toTime(v any) time.Time {
	switch x := v.(type) {
	case time.Time:
		return x
	case *time.Time:
		if x != nil {
			return *x
		}
	case string:
		for _, layout := range []string{time.RFC3339Nano, "2006-01-02 15:04:05", "2006-01-02T15:04:05"} {
			if t, err := time.Parse(layout, x); err == nil {
				return t
			}
		}
	}
	return time.Time{}
}

// ToTime is toTime for the booking pages.
func ToTime(v any) time.Time { return toTime(v) }

func str(v any) string {
	s, _ := v.(string)
	return s
}

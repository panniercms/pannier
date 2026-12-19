package content

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/queue"

	"github.com/panniercms/pannier"
	"github.com/panniercms/pannier/audit"
	"github.com/panniercms/pannier/payments"
	"github.com/panniercms/pannier/schema"
	"github.com/panniercms/pannier/store"
)

// The bookings' record actions (ADR 0050, section 3, docs/applications.md
// in Pannier's repository): the buttons the front desk uses, described here
// and drawn by the admin where Save is, in each booking's row menu and,
// for those that take a selection, in the table's selection bar.
//
// Each runs as the person who clicked, in one transaction, so a booking's
// rules and the person's role apply to what it writes, and its history
// says which action changed the booking and who ran it. Roles grant each
// one as "@actions/<ID>" (seed/seed.json gives the front desk all but
// Cancel booking); an administrator changes that under Settings, Roles.

// The actions' IDs.
const (
	CheckIn          = "fernhallow.check-in"
	CheckOut         = "fernhallow.check-out"
	CancelBooking    = "fernhallow.cancel"
	ResendMail       = "fernhallow.resend-confirmation"
	RefundDeposit    = "fernhallow.refund-deposit"
	cancelReasonName = "reason"
)

// Actions are Pannier's Config.Actions.
var Actions = []pannier.Action{
	{
		// The main button while the guest is expected.
		ID: CheckIn, Collection: Bookings.Name, Label: "Check in", Icon: "log-in",
		Tone: pannier.ActionPrimary, Bulk: true, Done: "Checked in",
		When: status("confirmed"),
		Ask:  earlyOrLate,
		Run:  setStatus("checked_in"),
	},
	{
		// The main button while the guest is staying.
		ID: CheckOut, Collection: Bookings.Name, Label: "Check out", Icon: "log-out",
		Tone: pannier.ActionPrimary, Bulk: true, Done: "Checked out",
		When: status("checked_in"),
		Run:  setStatus("checked_out"),
	},
	{
		// Before the guest arrives only, and asked first, with a reason
		// kept in the booking's history.
		ID: CancelBooking, Collection: Bookings.Name, Label: "Cancel booking…", Icon: "circle-x",
		Tone:    pannier.ActionDanger,
		Confirm: "Cancel {reference} for {guest_name} in {room.name}? The room is free again for those nights.",
		Fields: []*schema.Field{schema.LongText(cancelReasonName, schema.Max(300),
			schema.Help("Optional. Kept in the booking's history, not sent to the guest."))},
		Done: "Booking cancelled",
		When: status("confirmed"),
		Run: func(ctx context.Context, c *pannier.Content, rec store.Record, in pannier.ActionInput) (pannier.ActionResult, error) {
			ctx = withNote(ctx, in.String(cancelReasonName))
			_, err := c.Collection(Bookings.Name).Update(ctx, rec["id"].(string), map[string]any{"status": "cancelled"})
			return pannier.ActionResult{}, err
		},
	},
	{
		// The confirmation email again, such as when the guest cannot
		// find it, with a new link to their booking's page. It changes
		// nothing: the job goes on the queue once the run's transaction
		// commits, with a key of its own, so it sends though the email
		// went before.
		ID: ResendMail, Collection: Bookings.Name, Label: "Resend confirmation", Icon: "send",
		Done: "The confirmation is on its way to the guest",
		When: status("confirmed", "checked_in"),
		Run: func(ctx context.Context, _ *pannier.Content, rec store.Record, _ pannier.ActionInput) (pannier.ActionResult, error) {
			job := SendConfirmation{BookingID: rec["id"].(string), Resend: newKey()}
			return pannier.ActionResult{}, db.AfterCommit(ctx, func(ctx context.Context) error {
				_, err := queue.Dispatch(ctx, job)
				return err
			})
		},
	},
	{
		// The deposit back to the guest, such as after a cancellation
		// in good time. Pannier's payments record the refund as decided,
		// and once the run is saved ask the payment provider, then
		// record the refund's reference; the booking is otherwise
		// unchanged. The provider's idempotency key is the payment's
		// (payments.RefundKey), so a retry, the sweep asking again, or a
		// payment refunded automatically, refunds once. Not the front
		// desk's.
		ID: RefundDeposit, Collection: Bookings.Name, Label: "Refund deposit…", Icon: "rotate-ccw",
		Tone:    pannier.ActionDanger,
		Confirm: "Refund the deposit of £{deposit} for {reference} to {guest_name}? The booking itself does not change.",
		Done:    "The refund is on its way to the guest",
		When: func(ctx context.Context, c *pannier.Content, rec store.Record) bool {
			ref, _ := rec["payment_ref"].(string)
			refunded, _ := rec["refund_ref"].(string)
			if ref == "" || refunded != "" || !status("confirmed", "cancelled")(ctx, c, rec) {
				return false
			}
			decided, err := payments.RefundDecided(ctx, ref)
			return err == nil && !decided
		},
		Run: func(ctx context.Context, _ *pannier.Content, rec store.Record, _ pannier.ActionInput) (pannier.ActionResult, error) {
			err := BookingPayments.RefundPayment(ctx, rec, "Refunded with Refund deposit.")
			if errors.Is(err, payments.ErrNotItsPayment) {
				// A reference the site's payments did not take for this
				// booking: the demo content's, one imported, or one that
				// is another booking's. Nothing is refunded; the house
				// checks at the provider before refunding anything there.
				return pannier.ActionResult{}, store.Invalid("payment_ref", "This payment reference was not taken through the site's payments for this booking, so nothing was refunded. It may be another booking's. In the payment provider's dashboard, check that the payment is this booking's, for this amount, and not refunded already, before refunding it there.")
			}
			return pannier.ActionResult{}, err
		},
	},
}

// status is a When that holds while a booking's status is one of these.
func status(states ...string) func(context.Context, *pannier.Content, store.Record) bool {
	return func(_ context.Context, _ *pannier.Content, rec store.Record) bool {
		s, _ := rec["status"].(string)
		for _, a := range states {
			if s == a {
				return true
			}
		}
		return false
	}
}

// earlyOrLate asks before Check in on a day other than the stay's first:
// "This stay starts on 19 December. Check in now?" Today is the server's
// date. On the day itself it asks nothing.
func earlyOrLate(ctx context.Context, _ *pannier.Content, rec store.Record) string {
	in := ToDate(rec["check_in"])
	if in.IsZero() {
		return ""
	}
	now := date.Now(ctx)
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	day := in.Format("2 January")
	if in.Year() != today.Year() {
		day = in.Format("2 January 2006")
	}
	switch {
	case in.After(today):
		return fmt.Sprintf("This stay starts on %s. Check in now?", day)
	case in.Before(today):
		return fmt.Sprintf("This stay started on %s. Check in now?", day)
	}
	return ""
}

// setStatus is a Run that sets a booking's status, as the person.
func setStatus(to string) func(context.Context, *pannier.Content, store.Record, pannier.ActionInput) (pannier.ActionResult, error) {
	return func(ctx context.Context, c *pannier.Content, rec store.Record, _ pannier.ActionInput) (pannier.ActionResult, error) {
		_, err := c.Collection(Bookings.Name).Update(ctx, rec["id"].(string), map[string]any{"status": to})
		return pannier.ActionResult{}, err
	}
}

// newKey is a random key, such as a resent email's.
func newKey() string {
	b := make([]byte, 12)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// withNote adds a reason to the origin of the run's changes, which the
// booking's history and Activity show beside who ran the action.
func withNote(ctx context.Context, note string) context.Context {
	note = strings.TrimSpace(note)
	if note == "" {
		return ctx
	}
	o, _ := audit.OriginOf(ctx)
	o.Note = note
	return audit.WithOrigin(ctx, o)
}

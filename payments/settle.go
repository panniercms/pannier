package payments

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"

	"github.com/panniercms/pannier"
	"github.com/panniercms/pannier/internal/audit"
	"github.com/panniercms/pannier/internal/store"
)

// The names the payments write records as (pannier.Content.System): the
// history shows "Payments", "Payments (process)" in a hold's process, or
// "Holds sweep".
const (
	byPayments = "Payments"
	bySweep    = "Holds sweep"
)

// A payment's outcome on its row.
const (
	outcomeAccepted = "accepted"
	outcomeRefunded = "refunded"
)

// held is what Settle reads of a record, under its lock.
type held struct {
	ID, Status, PaymentRef, RefundRef, AmountDue string
	Revision                                     int
	Until                                        time.Time
}

// as is the collection's records as the system by, which names the changes
// in a record's history.
func (c *Collection) as(ctx context.Context, by string) *pannier.Query {
	return pannier.From(ctx).System(by).Collection(c.Name)
}

// lock locks a record's row until the transaction ends, then reads it:
// every change of a hold (confirm, release, refund, the sweep) takes this
// lock first, so each sees the one before it. Nil for a record that is
// gone.
func (c *Collection) lock(ctx context.Context, by, id string) (*held, error) {
	if !isUUID(id) {
		return nil, nil
	}
	var rows []struct {
		ID string `db:"id"`
	}
	if err := c.table().Select("id").WhereEq("id", id).LockForUpdate().GetInto(ctx, &rows); err != nil || len(rows) == 0 {
		return nil, err
	}
	r, err := c.as(ctx, by).Fields("id", c.Status, c.PaymentRef, c.RefundRef, c.AmountDue, c.Revision, c.HoldExpires).Get(ctx, id)
	if errors.Is(err, store.ErrNotFound) {
		return nil, nil
	} else if err != nil {
		return nil, err
	}
	return &held{
		ID: id, Status: str(r[c.Status]), PaymentRef: str(r[c.PaymentRef]), RefundRef: str(r[c.RefundRef]),
		AmountDue: money(r[c.AmountDue]), Revision: toInt(r[c.Revision]), Until: toTime(r[c.HoldExpires]),
	}, nil
}

// update writes the record as the system by, and keeps r in step.
func (c *Collection) update(ctx context.Context, by string, r *held, values map[string]any) error {
	if _, err := c.as(ctx, by).Update(ctx, r.ID, values); err != nil {
		return err
	}
	if s, ok := values[c.Status].(string); ok {
		r.Status = s
	}
	if s, ok := values[c.PaymentRef].(string); ok {
		r.PaymentRef = s
	}
	if s, ok := values[c.RefundRef].(string); ok {
		r.RefundRef = s
	}
	return nil
}

// Settle decides a record from what is recorded, in one transaction that
// holds the record's row: each payment not yet decided confirms it or is
// refunded, then a hold that has ended (with Grace) is released. Then it
// asks the provider for the refunds decided. It returns the record's
// status, or "" for a record that is gone; an error once the decisions are
// made is a refund the provider has not done yet, which the sweep asks for
// again. The hold's process, the webhook and the sweep call it; it is safe
// to call at any time, and gives the same answer however often, from what
// is recorded. Its changes are "Payments" in the history.
func (c *Collection) Settle(ctx context.Context, id string) (string, error) {
	return settle(ctx, c, c.Name, byPayments, id, nil)
}

// settle is Settle, by the system by, with the payer giving the hold up
// (gave, or nil), for a collection that may not be payable (c nil): a
// checkout recorded for a collection the application no longer declares,
// whose payments are for a record that, as far as the payments know, does
// not exist, and are refunded.
func settle(ctx context.Context, c *Collection, collection, by, id string, gave *giveUp) (string, error) {
	status, err := db.TransactionValue(ctx, func(ctx context.Context) (string, error) {
		var r *held
		if c != nil {
			var err error
			if r, err = c.lock(ctx, by, id); err != nil {
				return "", err
			}
		}
		var pending []struct {
			ID         string    `db:"id"`
			Checkout   string    `db:"checkout"`
			Amount     string    `db:"amount"`
			Currency   string    `db:"currency"`
			ReceivedAt time.Time `db:"received_at"`
		}
		if err := db.Table(paymentsTable).Select("id", "checkout", "amount", "currency", "received_at").
			WhereEq("collection", collection).WhereEq("record_id", id).WhereNull("outcome").WhereNull("refund_status").
			OrderBy("received_at").GetInto(ctx, &pending); err != nil {
			return "", err
		}
		for _, p := range pending {
			pay := Payment{ID: p.ID, Checkout: p.Checkout, Collection: collection, Record: id, Amount: p.Amount, Currency: p.Currency, CapturedAt: p.ReceivedAt}
			if c == nil {
				if err := decideRefund(ctx, p.ID, "Paid for a record that no longer exists, and refunded.", db.Values{"outcome": outcomeRefunded, "decided_at": date.Now(ctx).UTC()}); err != nil {
					return "", err
				}
				continue
			}
			if err := c.decide(ctx, by, r, pay); err != nil {
				return "", err
			}
		}
		if r == nil {
			return "", nil
		}
		// Given up only at the revision the payer was shown: a record
		// changed since is another payer's or another stay's hold.
		gaveUp := gave != nil && gave.revision == r.Revision
		if r.Status == c.Held && (gaveUp || !date.Now(ctx).Before(r.Until.Add(Grace))) {
			note := fmt.Sprintf("Not paid within %d minutes.", int(c.HoldFor.Minutes()))
			if gaveUp {
				note = c.GaveUpNote
			}
			if err := c.update(noted(ctx, note), by, r, map[string]any{c.Status: c.Released}); err != nil {
				return "", err
			}
		}
		return r.Status, nil
	})
	if err != nil {
		return "", err
	}
	// The refunds decided are made once the decisions commit: never before,
	// so a decision rolled back never leaves a refund behind it.
	return status, db.AfterCommit(ctx, func(ctx context.Context) error { return refundsDue(ctx, collection, id) })
}

// decide settles one recorded payment of r (nil when the record is gone).
func (c *Collection) decide(ctx context.Context, by string, r *held, p Payment) error {
	if r != nil && r.PaymentRef == p.ID {
		// The record's own payment: a step or a webhook replayed after the
		// record was confirmed with it, whatever happened since.
		return accept(ctx, p.ID)
	}
	var current bool
	if r != nil {
		var err error
		if current, err = c.checkoutFor(ctx, p.Checkout, r); err != nil {
			return err
		}
	}
	switch {
	case r == nil:
		return c.refund(ctx, by, r, p, fmt.Sprintf("Paid for a %s that no longer exists, and refunded.", c.singular), false)
	case r.Status != c.Held:
		return c.refund(ctx, by, r, p, "Paid after the hold had ended, and refunded.", false)
	case !p.CapturedAt.Before(r.Until):
		// The hold stays open until Grace has passed, for a payment taken
		// in time whose webhook is still on its way.
		return c.refund(ctx, by, r, p, "Paid after the hold had ended, and refunded.", false)
	case !current:
		// A checkout the site opened for the record before it changed: the
		// payer pays for the record as it is now instead.
		return c.refund(ctx, by, r, p, fmt.Sprintf("Paid on a payment page for the %s as it was before a change, and refunded.", c.singular), false)
	case p.Amount != r.AmountDue || p.Currency != c.Currency:
		return c.refund(ctx, by, r, p, fmt.Sprintf("Paid %s %s, not the %s, and refunded.", p.Amount, p.Currency, c.due), false)
	}
	var invalid *store.InvalidError
	if c.Check != nil {
		record, err := c.as(ctx, by).Get(ctx, r.ID)
		if err != nil {
			return err
		}
		if err := c.Check(ctx, record); errors.As(err, &invalid) {
			return c.refund(ctx, by, r, p, c.RefusedNote+" "+reasons(invalid), true)
		} else if err != nil {
			return err
		}
	}
	// In a savepoint, so a confirmation the record's rules refuse leaves
	// the transaction usable for the refund.
	err := db.Transaction(ctx, func(ctx context.Context) error {
		return c.update(ctx, by, r, map[string]any{c.Status: c.Confirmed, c.PaymentRef: p.ID, c.Paid: p.Amount, c.HoldExpires: nil})
	})
	switch {
	case err == nil:
		return accept(ctx, p.ID)
	case errors.As(err, &invalid):
		// The record can no longer be confirmed, such as nights a calendar
		// has taken since the hold, or a room made smaller. The hold ends
		// and the payment goes back; the note says why.
		return c.refund(ctx, by, r, p, c.RefusedNote+" "+reasons(invalid), true)
	}
	return err
}

// reasons are a refused write's messages, for a note: "Orchard sleeps 1."
func reasons(invalid *store.InvalidError) string {
	var out []string
	for _, msgs := range invalid.Errors.All() {
		out = append(out, msgs...)
	}
	if len(out) == 0 {
		return invalid.Error()
	}
	return strings.Join(out, " ")
}

// accept records a payment as its record's own.
func accept(ctx context.Context, id string) error {
	_, err := db.Table(paymentsTable).WhereEq("id", id).WhereNull("outcome").WhereNull("refund_status").Update(ctx, db.Values{
		"outcome": outcomeAccepted, "decided_at": date.Now(ctx).UTC(),
	})
	return err
}

// refund decides a payment's refund, which the provider makes once this
// transaction commits. end releases a record still held. A record no
// longer held, without a payment of its own, records this one (its refund
// reference follows once the refund is done), which its page and history
// show; a hold that stays open keeps none, so the payment that confirms it
// is its only one.
func (c *Collection) refund(ctx context.Context, by string, r *held, p Payment, note string, end bool) error {
	if err := decideRefund(ctx, p.ID, note, db.Values{"outcome": outcomeRefunded, "decided_at": date.Now(ctx).UTC()}); err != nil || r == nil {
		return err
	}
	values := map[string]any{}
	if end && r.Status == c.Held {
		values[c.Status] = c.Released
	}
	if r.PaymentRef == "" && (r.Status != c.Held || end) {
		values[c.PaymentRef], values[c.Paid] = p.ID, p.Amount
	}
	if len(values) == 0 {
		return nil
	}
	return c.update(noted(ctx, note), by, r, values)
}

// Sweep settles what no process did (Pannier schedules it every minute):
// the records with a payment recorded over a minute ago and not decided,
// and the holds ended well ago (Grace and ten minutes); then it asks the
// provider again about every refund it has not finished, and records on
// each record a refund its payment has and it lacks. It goes on past a
// record that fails, and returns every failure. Its changes are "Holds
// sweep" in the history.
func Sweep(ctx context.Context) error {
	p, err := From(ctx)
	if err != nil {
		return err
	}
	now := date.Now(ctx).UTC()
	var due []struct {
		Collection string `db:"collection"`
		Record     string `db:"record_id"`
	}
	if err := db.Table(paymentsTable).Select("collection", "record_id").WhereNull("outcome").WhereNull("refund_status").
		Where("recorded_at", "<", now.Add(-time.Minute)).Distinct().GetInto(ctx, &due); err != nil {
		return err
	}
	cutoff := now.Add(-Grace - staleAfter).Format(time.RFC3339)
	for _, c := range p.cfg.Collections {
		for r, err := range c.as(ctx, bySweep).Where(c.Status, pannier.Eq, c.Held).Where(c.HoldExpires, pannier.Lt, cutoff).Fields("id").All(ctx) {
			if err != nil {
				return err
			}
			due = append(due, struct {
				Collection string `db:"collection"`
				Record     string `db:"record_id"`
			}{c.Name, str(r["id"])})
		}
	}
	var errs []error
	for _, d := range due {
		c := p.collections[d.Collection]
		if _, err := settle(ctx, c, d.Collection, bySweep, d.Record, nil); err != nil {
			slog.ErrorContext(ctx, "payments: a hold could not be settled", "collection", d.Collection, "record", d.Record, "error", err)
			errs = append(errs, fmt.Errorf("%s %s: %w", d.Collection, d.Record, err))
		}
	}
	errs = append(errs, refundsDue(ctx, "", ""), p.repairRefunds(ctx))
	return errors.Join(errs...)
}

// noted adds a note to the origin of the changes made with ctx, which the
// record's history shows: in a job or a process's step, to the origin
// Pannier gives it (audit.BackgroundOrigin), so it stays theirs.
func noted(ctx context.Context, note string) context.Context {
	if o, ok := audit.BackgroundOrigin(ctx); ok {
		o.Note = note
		return audit.WithOrigin(ctx, o)
	}
	note = strings.TrimSpace(note)
	if note == "" {
		return ctx
	}
	o, _ := audit.OriginOf(ctx)
	o.Note = note
	return audit.WithOrigin(ctx, o)
}

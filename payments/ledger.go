package payments

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/schema"

	"github.com/panniercms/pannier/internal/store"
)

// The ledger: the site's own records of its payments, which Settle decides
// with. Each is a fact written once, so whoever reads it, and however
// often, reads the same.
//
//   - pannier_checkouts: each checkout the site opened with the provider,
//     for which record, at which revision of it, and for what amount. A
//     payment counts only for a checkout of its record at the record's
//     revision now: once the record changes, its open checkouts are
//     expired at the provider, and a payment one of them took anyway is
//     refunded.
//   - pannier_payments: each payment of the site's the provider took,
//     recorded once (receive), then decided: accepted, the record's own
//     payment, or refunded. A payment with the site's mark that matches
//     no checkout the site recorded for its record is kept as unmatched,
//     for a person to look at, and never decided. A refund is a decision
//     first: its key and reason are recorded in the transaction that
//     decides it, and only once that commits does the site ask the
//     provider (refundNow), which looks the refund up before it makes one.
//     The sweep asks again, with the same key, about every refund the
//     provider has not finished, so a refund whose answer was lost is
//     found, and a payment with a refund decided is never accepted.

const (
	paymentsTable  = "pannier_payments"
	checkoutsTable = "pannier_checkouts"
)

// A refund's states on its payment's row: decided (recorded, the provider
// not yet asked, or its answer lost), then the provider's RefundPending,
// RefundSucceeded or RefundFailed.
const refundDecided = "decided"

// migrations create the ledger. Pannier runs them for an application with
// Config.Payments.
var migrations = []db.Migration{
	{Name: "2026_12_18_000500_create_pannier_payments_table", Run: createPayments},
	{Name: "2026_12_18_000510_create_pannier_checkouts_table", Run: createCheckouts},
}

func createPayments(ctx context.Context) error {
	return schema.Create(ctx, paymentsTable, func(t *schema.Blueprint) {
		// The provider's payment ID.
		t.String("id").Length(191).Primary()
		t.String("event_id")
		t.String("checkout")
		t.String("collection").Length(100)
		t.String("record_id").Length(64)
		t.String("amount")
		t.String("currency").Length(16)
		// When the provider took it, and when the site recorded it.
		t.Timestamp("received_at")
		t.Timestamp("recorded_at")
		// accepted (the record's own payment) or refunded; empty until
		// Settle decides. unmatched: the site's mark, but no checkout the
		// site recorded for its record; left for a person.
		t.String("outcome").Nullable()
		t.Text("note").Nullable()
		t.Timestamp("decided_at").Nullable()
		// A refund: its idempotency key, its state (decided, pending,
		// succeeded or failed; empty with none), when it was decided, how
		// often the provider was asked, and the provider's reference.
		t.String("refund_key").Nullable()
		t.String("refund_status").Nullable()
		t.Timestamp("refund_decided_at").Nullable()
		t.Integer("refund_attempts").Default(0)
		t.String("refund_ref").Nullable()
		t.Index("collection", "record_id")
		t.Index("outcome", "recorded_at")
		t.Index("refund_status")
	})
}

func createCheckouts(ctx context.Context) error {
	return schema.Create(ctx, checkoutsTable, func(t *schema.Blueprint) {
		t.String("id").Length(191).Primary()
		t.String("collection").Length(100)
		t.String("record_id").Length(64)
		t.Integer("revision")
		t.String("amount")
		t.String("currency").Length(16)
		t.Timestamp("created_at")
		// When the site expired it at the provider: the record changed, or
		// was held no more. paid: the provider had taken a payment on it
		// already, whose event is on its way.
		t.Timestamp("closed_at").Nullable()
		t.Boolean("paid").Default(false)
		t.Index("collection", "record_id")
	})
}

// RecordCheckout records that the site opened checkout id at the provider
// for a record at its revision (record's id and Revision field), for
// amount: a payment on it is then the site's. It is a trusted, low-level
// call, for tests and an application that opens checkouts itself; it
// checks nothing. OpenCheckout records its checkouts itself, under the
// record's lock.
func (c *Collection) RecordCheckout(ctx context.Context, id string, record store.Record, amount string) error {
	return db.Table(checkoutsTable).Insert(ctx, db.Values{
		"id": id, "collection": c.Name, "record_id": str(record["id"]), "revision": toInt(record[c.Revision]),
		"amount": amount, "currency": c.Currency, "created_at": date.Now(ctx).UTC(),
	})
}

// checkoutFor reports whether a checkout is one the site opened for the
// record as it is now.
func (c *Collection) checkoutFor(ctx context.Context, checkout string, r *held) (bool, error) {
	n, err := db.Table(checkoutsTable).WhereEq("id", checkout).WhereEq("collection", c.Name).WhereEq("record_id", r.ID).
		WhereEq("revision", r.Revision).Count(ctx)
	return n > 0, err
}

// closeCheckouts expires at the provider the open checkouts of a record
// that has changed (its revision) or is held no more, so their pages take
// no payment. It runs after the change commits (an AfterWrite hook).
// Settle refunds a payment one of them took anyway, so a failure here is
// logged, not fatal.
func (c *Collection) closeCheckouts(ctx context.Context, e store.Event) {
	isHeld := e.Record[c.Status] == c.Held
	if toInt(e.Record[c.Revision]) == toInt(e.Previous[c.Revision]) && (isHeld || e.Previous[c.Status] != c.Held) {
		return
	}
	p, err := From(ctx)
	if err != nil {
		slog.ErrorContext(ctx, "payments: a record's checkouts could not be closed", "collection", c.Name, "record", e.ID, "error", err)
		return
	}
	q := db.Table(checkoutsTable).WhereEq("collection", c.Name).WhereEq("record_id", e.ID).WhereNull("closed_at")
	if isHeld {
		q = q.Where("revision", "<>", toInt(e.Record[c.Revision]))
	}
	ids, err := q.Pluck[string](ctx, "id")
	if err != nil {
		slog.ErrorContext(ctx, "payments: a record's checkouts could not be read", "collection", c.Name, "record", e.ID, "error", err)
		return
	}
	for _, id := range ids {
		err := p.cfg.Provider.ExpireCheckout(ctx, id)
		if err != nil && !errors.Is(err, ErrCheckoutPaid) {
			slog.ErrorContext(ctx, "payments: a checkout could not be expired", "collection", c.Name, "record", e.ID, "checkout", id, "error", err)
			continue
		}
		if _, err := db.Table(checkoutsTable).WhereEq("id", id).Update(ctx, db.Values{"closed_at": date.Now(ctx).UTC(), "paid": err != nil}); err != nil {
			slog.ErrorContext(ctx, "payments: a closed checkout could not be recorded", "checkout", id, "error", err)
		}
	}
}

// outcomeUnmatched is the outcome of a payment with the site's mark that
// matches no checkout the site recorded for its record.
const outcomeUnmatched = "unmatched"

// errNotCaptured is receive's answer for a payment the provider has not
// taken, or whose time of success it does not say: not a payment yet.
var errNotCaptured = errors.New("payments: the payment is not captured, or has no time of capture")

// errMalformed is receive's answer for a payment whose amount or currency
// is not as the payments keep them ("145.00", "GBP"): an adapter's fault.
// Nothing is recorded, so the provider's next delivery, or Reconcile, with
// the adapter fixed, records it.
var errMalformed = errors.New("payments: the payment's amount or currency is malformed")

// receive records a payment the provider confirmed, once whatever how
// often it is sent, then has its record settled: by the record's process,
// or here when it has none. The webhook calls it once the event is
// checked, and Reconcile for a payment whose webhook never came, so both
// follow one policy:
//
//   - a payment without the site's mark (Config.Site) is another site's or
//     another integration's: ignored, never recorded, never refunded;
//   - one not captured, or with no time of capture, is errNotCaptured;
//   - one whose amount or currency is malformed is errMalformed, and not
//     recorded, so a later delivery is; its checkout, if the site's, is
//     marked paid, so its record takes no other payment meanwhile and its
//     page never says nothing was taken;
//   - one with the site's mark on a checkout the site recorded for its
//     collection and record is recorded and settled;
//   - any other with the site's mark is recorded as unmatched, never
//     decided, and logged, for a person to look at at the provider; its
//     checkout too, if the site's, is marked paid.
//
// It records under the record's lock, which OpenCheckout takes to decide,
// so a checkout is never opened beside a payment recorded meanwhile. An
// error once the payment is recorded is a settlement or refund still to
// do, which the sweep does.
func (p *Payments) receive(ctx context.Context, pay Payment) error {
	if pay.Site != p.cfg.Site {
		return nil
	}
	if pay.Status != Captured || pay.CapturedAt.IsZero() {
		return errNotCaptured
	}
	if pay.ID == "" || len(pay.ID) > 191 {
		return fmt.Errorf("payments: a payment's ID %q is not one the ledger can keep", pay.ID)
	}
	if !isAmount(pay.Amount) || !isCurrency(pay.Currency) {
		slog.ErrorContext(ctx, "payments: a payment's amount or currency is not as the payments keep them (\"145.00\", \"GBP\"): it is not recorded until the provider's adapter reports it so",
			"payment", pay.ID, "checkout", pay.Checkout, "collection", pay.Collection, "record", pay.Record, "amount", pay.Amount, "currency", pay.Currency)
		if err := markPaid(ctx, pay.Checkout); err != nil {
			return err
		}
		return fmt.Errorf("%w: payment %s, amount %q, currency %q", errMalformed, pay.ID, pay.Amount, pay.Currency)
	}
	values := db.Values{
		"id": pay.ID, "event_id": clip(pay.Event, 191), "checkout": clip(pay.Checkout, 191), "collection": clip(pay.Collection, 100),
		"record_id": clip(pay.Record, 64), "amount": pay.Amount, "currency": pay.Currency,
		"received_at": pay.CapturedAt.UTC(), "recorded_at": date.Now(ctx).UTC(),
	}
	var ours bool
	err := db.Transaction(ctx, func(ctx context.Context) error {
		if c := p.collections[pay.Collection]; c != nil {
			if _, err := c.lock(ctx, byPayments, pay.Record); err != nil {
				return err
			}
		}
		var err error
		if ours, err = p.recorded(ctx, pay); err != nil {
			return err
		}
		if !ours {
			values["outcome"], values["decided_at"] = outcomeUnmatched, date.Now(ctx).UTC()
			values["note"] = "This site's mark, but on no checkout the site recorded for this record: neither accepted nor refunded. Look at it at the provider."
			if err := markPaid(ctx, pay.Checkout); err != nil {
				return err
			}
		}
		_, err = db.Table(paymentsTable).InsertOrIgnore(ctx, values)
		return err
	})
	if err != nil {
		return err
	}
	if !ours {
		slog.ErrorContext(ctx, "payments: a payment with this site's mark matches no checkout the site recorded: look at it at the provider; it is neither accepted nor refunded",
			"payment", pay.ID, "checkout", pay.Checkout, "collection", pay.Collection, "record", pay.Record, "amount", pay.Amount, "currency", pay.Currency)
		return nil
	}
	return nudge(ctx, pay.Collection, pay.Record, holdEvent{Type: paymentReceived})
}

// recorded reports whether a payment is on a checkout the site recorded
// for the payment's collection and record. Settle then compares its amount
// and currency with what is due.
func (p *Payments) recorded(ctx context.Context, pay Payment) (bool, error) {
	if pay.Checkout == "" || pay.Collection == "" || !isUUID(pay.Record) {
		return false, nil
	}
	n, err := db.Table(checkoutsTable).WhereEq("id", pay.Checkout).WhereEq("collection", pay.Collection).WhereEq("record_id", pay.Record).Count(ctx)
	return n > 0, err
}

// markPaid records that the provider took a payment on a checkout of the
// site's, if checkout is one, that the payments cannot take as its
// record's: its record's page then says a payment may have been taken
// (State.Unheard), and it takes no other payment (State.Unresolved) until
// one from that checkout is recorded.
func markPaid(ctx context.Context, checkout string) error {
	if checkout == "" || len(checkout) > 191 {
		return nil
	}
	if _, err := db.Table(checkoutsTable).WhereEq("id", checkout).Update(ctx, db.Values{"paid": true}); err != nil {
		return err
	}
	_, err := db.Table(checkoutsTable).WhereEq("id", checkout).WhereNull("closed_at").Update(ctx, db.Values{"closed_at": date.Now(ctx).UTC()})
	return err
}

// clip cuts s to n bytes, for a column of that length.
func clip(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}

// RefundKey is the refund's idempotency key for a payment: one per
// payment, so the process, the sweep and a refund on request refund it
// once between them.
func RefundKey(paymentID string) string { return "pannier.payments.refund." + paymentID }

// decideRefund records that a payment is to be refunded, and why, with
// more values for its row. Settle calls it under the record's lock, for a
// payment it does not accept, and RefundPayment on request; both in the
// transaction that decides, and both ask the provider only once that
// commits (refundsDue, refundNow); the sweep asks again until the provider
// answers. A payment with a refund decided already is left as it is.
func decideRefund(ctx context.Context, paymentID, why string, values db.Values) error {
	if values == nil {
		values = db.Values{}
	}
	values["refund_key"], values["refund_status"], values["refund_decided_at"], values["note"] = RefundKey(paymentID), refundDecided, date.Now(ctx).UTC(), why
	_, err := db.Table(paymentsTable).WhereEq("id", paymentID).WhereNull("refund_status").Update(ctx, values)
	return err
}

// ErrRefundWithoutID is refundNow's answer when the provider reports a
// refund succeeded or pending without saying which refund it is: nothing is
// recorded, and the sweep asks again.
var ErrRefundWithoutID = errors.New("payments: the provider reported a refund without its ID")

// ErrRefundNotMade is refundNow's answer when the provider could not
// return the money: someone must, another way.
var ErrRefundNotMade = errors.New("payments: the provider could not refund the payment")

// refundNow asks the provider for the refund decided for a payment, with
// the payment's key, and records how it stands (recordRefund): once it has
// succeeded, on the record too, as its refund reference. An error (the
// provider could not be reached, or its answer was lost) leaves the
// decision for the sweep to ask again; the key makes asking again safe.
func refundNow(ctx context.Context, paymentID string) error {
	p, err := From(ctx)
	if err != nil {
		return err
	}
	var rows []struct {
		Amount     string `db:"amount"`
		Key        string `db:"refund_key"`
		Collection string `db:"collection"`
		Record     string `db:"record_id"`
	}
	if err := db.Table(paymentsTable).Select("amount", "refund_key", "collection", "record_id").WhereEq("id", paymentID).
		WhereIn("refund_status", []any{refundDecided, RefundPending}).GetInto(ctx, &rows); err != nil || len(rows) == 0 {
		return err
	}
	row := rows[0]
	if _, err := db.Table(paymentsTable).WhereEq("id", paymentID).Increment(ctx, "refund_attempts", 1); err != nil {
		return err
	}
	res, err := p.cfg.Provider.Refund(ctx, paymentID, row.Amount, row.Key)
	refusal := err
	switch {
	case errors.Is(err, ErrNoPayment):
		// The provider does not have the payment, so it will never refund
		// it: someone must look.
		res = Refund{Status: RefundFailed}
	case errors.Is(err, ErrRefunded):
		// Refunded already, says the provider, though the refund was not
		// found: never a failure, which would have someone repay it. The
		// sweep asks again.
		slog.WarnContext(ctx, "payments: the provider says a payment is refunded already, but its refund was not found; asking again",
			"collection", row.Collection, "record", row.Record, "payment", paymentID)
		return fmt.Errorf("payment %s: %w", paymentID, err)
	case err != nil:
		slog.ErrorContext(ctx, "payments: a refund is not done yet", "collection", row.Collection, "record", row.Record, "payment", paymentID, "error", err)
		return fmt.Errorf("payment %s: %w", paymentID, err)
	}
	if res.ID == "" && (res.Status == RefundSucceeded || res.Status == RefundPending) {
		// A refund the provider calls done or under way must say which
		// refund it is (docs/payments.md, "What an adapter must do"):
		// without its ID nothing can be recorded on the record, so the
		// sweep asks again rather than leave the two apart.
		slog.ErrorContext(ctx, "payments: the provider reported a refund without its ID; asking again",
			"collection", row.Collection, "record", row.Record, "payment", paymentID, "status", res.Status)
		return fmt.Errorf("payment %s: %w", paymentID, ErrRefundWithoutID)
	}
	// What is recorded now, not this answer, says how the refund stands: a
	// run beside this one (the sweep) may have recorded it done meanwhile,
	// and a stale "failed" must never have someone repay it.
	got, err := p.recordRefund(ctx, row.Collection, row.Record, paymentID, res)
	if err != nil {
		return err
	}
	if got.Status != res.Status {
		slog.InfoContext(ctx, "payments: a refund was recorded meanwhile; the provider's answer is set aside",
			"collection", row.Collection, "record", row.Record, "payment", paymentID, "answer", res.Status, "recorded", got.Status)
	}
	switch got.Status {
	case RefundFailed:
		slog.ErrorContext(ctx, "payments: the provider could not refund a payment: refund it another way",
			"collection", row.Collection, "record", row.Record, "payment", paymentID, "refund", got.ID, "error", refusal)
		return fmt.Errorf("payment %s: %w", paymentID, ErrRefundNotMade)
	case RefundSucceeded:
		slog.InfoContext(ctx, "payments: a payment was refunded", "collection", row.Collection, "record", row.Record, "payment", paymentID, "refund", got.ID)
	}
	return nil
}

// recordRefund records the provider's answer about a payment's refund, in
// one transaction under the record's lock: on the payment, and once it has
// succeeded on the record too, as its refund reference, when the payment
// is the one the record keeps (its own, or the payment of a hold that
// ended). So the record never misses a refund its payment has. Only a
// refund not finished (decided or pending) takes an answer: one recorded
// succeeded or failed stays so, whatever a late or stale answer says, and
// the record is given the refund the payment has, not the answer's. It
// returns the refund as it is recorded once the answer is taken, or not.
func (p *Payments) recordRefund(ctx context.Context, collection, recordID, paymentID string, res Refund) (Refund, error) {
	return db.TransactionValue(ctx, func(ctx context.Context) (Refund, error) {
		c := p.collections[collection]
		var r *held
		if c != nil {
			var err error
			if r, err = c.lock(ctx, byPayments, recordID); err != nil {
				return Refund{}, err
			}
		}
		if _, err := db.Table(paymentsTable).WhereEq("id", paymentID).WhereIn("refund_status", []any{refundDecided, RefundPending}).
			Update(ctx, db.Values{"refund_ref": nullable(res.ID), "refund_status": res.Status}); err != nil {
			return Refund{}, err
		}
		var rows []struct {
			Status *string `db:"refund_status"`
			Ref    *string `db:"refund_ref"`
		}
		if err := db.Table(paymentsTable).Select("refund_status", "refund_ref").WhereEq("id", paymentID).GetInto(ctx, &rows); err != nil || len(rows) == 0 {
			return Refund{}, err
		}
		got := Refund{ID: deref(rows[0].Ref), Status: deref(rows[0].Status)}
		if got.Status != RefundSucceeded || got.ID == "" || r == nil || r.PaymentRef != paymentID || r.RefundRef != "" {
			return got, nil
		}
		return got, c.update(ctx, byPayments, r, map[string]any{c.RefundRef: got.ID})
	})
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// repairRefunds records on each record the refund its own payment has
// and it does not: the sweep runs it, for a record whose refund was
// recorded before both were written in one transaction, or changed by
// hand.
func (p *Payments) repairRefunds(ctx context.Context) error {
	var errs []error
	for _, c := range p.cfg.Collections {
		var rows []struct {
			ID     string `db:"id"`
			Record string `db:"record_id"`
			Ref    string `db:"refund_ref"`
		}
		if err := db.Table(paymentsTable).Select("id", "record_id", "refund_ref").WhereEq("collection", c.Name).WhereEq("refund_status", RefundSucceeded).
			WhereIn("id", c.table().Select(c.PaymentRef).WhereNull(c.RefundRef)).GetInto(ctx, &rows); err != nil {
			errs = append(errs, err)
			continue
		}
		for _, r := range rows {
			slog.WarnContext(ctx, "payments: a record's refund is recorded on it", "collection", c.Name, "record", r.Record, "payment", r.ID, "refund", r.Ref)
			if _, err := p.recordRefund(ctx, c.Name, r.Record, r.ID, Refund{ID: r.Ref, Status: RefundSucceeded}); err != nil {
				errs = append(errs, fmt.Errorf("payment %s: %w", r.ID, err))
			}
		}
	}
	return errors.Join(errs...)
}

// refundsDue asks the provider about every refund it has not finished, of
// one record, or of all with recordID "": decided ones (never asked, or
// the answer lost) and pending ones. Settle calls it for its record once
// its decisions commit, and the sweep for all.
func refundsDue(ctx context.Context, collection, recordID string) error {
	q := db.Table(paymentsTable).WhereIn("refund_status", []any{refundDecided, RefundPending})
	if recordID != "" {
		q = q.WhereEq("collection", collection).WhereEq("record_id", recordID)
	}
	ids, err := q.OrderBy("refund_decided_at").Pluck[string](ctx, "id")
	if err != nil {
		return err
	}
	var errs []error
	for _, id := range ids {
		if err := refundNow(ctx, id); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// ErrNotItsPayment is RefundPayment's answer when the record's payment
// reference does not match the ledger: the ledger has no such payment (one
// the site did not take itself, such as a seed's or an import's), or it is
// another record's, was not accepted, or was for another amount or
// currency.
var ErrNotItsPayment = errors.New("payments: the record's payment is not one the ledger accepted for it")

// RefundPayment decides the refund of a record's own payment (its
// PaymentRef), for an action such as Fernhallow's Refund deposit, with
// the same key as an automatic refund of that payment, so the two never
// refund it twice. note is the payment's note, such as "Refunded with
// Refund deposit.". Call it in the transaction of the action's run: it
// locks the record and reads it as it is, and the provider is asked once
// the transaction commits; the record records the refund's reference
// when the refund is done.
//
// Before anything is decided, the record and the ledger must agree: the
// payment is the record's, in this collection, accepted, for the record's
// Paid amount in the collection's currency; otherwise it is
// ErrNotItsPayment and the provider is not asked. A payment the ledger has
// never recorded, on the record only (a seed's, or one imported from
// elsewhere), is ErrNotItsPayment too: a reference alone never shows the
// payment is this site's, this record's, or for this amount, so it is
// refunded at the provider, not here. A record with no payment of its own
// is refused; one whose refund is decided already is left as it is.
func (c *Collection) RefundPayment(ctx context.Context, record store.Record, note string) error {
	id := str(record["id"])
	r, err := c.lock(ctx, byPayments, id)
	if err != nil {
		return err
	}
	if r == nil {
		return fmt.Errorf("payments: %s %s does not exist", c.Name, id)
	}
	paid := r.PaymentRef
	if paid == "" {
		return fmt.Errorf("payments: %s %s has no payment to refund", c.Name, id)
	}
	if given := str(record[c.PaymentRef]); given != "" && given != paid {
		return fmt.Errorf("%w: %s %s has the payment %s now, not %s", ErrNotItsPayment, c.Name, id, paid, given)
	}
	current, err := c.as(ctx, byPayments).Fields("id", c.Paid).Get(ctx, id)
	if err != nil {
		return err
	}
	amount := money(current[c.Paid])
	var rows []struct {
		Collection string  `db:"collection"`
		Record     string  `db:"record_id"`
		Amount     string  `db:"amount"`
		Currency   string  `db:"currency"`
		Outcome    *string `db:"outcome"`
		Refund     *string `db:"refund_status"`
	}
	if err := db.Table(paymentsTable).Select("collection", "record_id", "amount", "currency", "outcome", "refund_status").
		WhereEq("id", paid).GetInto(ctx, &rows); err != nil {
		return err
	}
	if len(rows) == 0 {
		return fmt.Errorf("%w: the ledger has no payment %s (%s %s's); a payment the site did not take itself is refunded at the provider", ErrNotItsPayment, paid, c.Name, id)
	}
	row := rows[0]
	if row.Collection != c.Name || row.Record != id {
		return fmt.Errorf("%w: payment %s is %s %s's", ErrNotItsPayment, paid, row.Collection, row.Record)
	}
	if row.Refund != nil {
		return nil // decided already
	}
	if row.Outcome == nil || *row.Outcome != outcomeAccepted || row.Amount != amount || row.Currency != c.Currency {
		return fmt.Errorf("%w: payment %s is %s %s, outcome %s; the record says %s %s", ErrNotItsPayment, paid, row.Amount, row.Currency, str(row.Outcome), amount, c.Currency)
	}
	if err := decideRefund(ctx, paid, note, nil); err != nil {
		return err
	}
	return db.AfterCommit(ctx, func(ctx context.Context) error { return refundNow(ctx, paid) })
}

// RefundDecided reports whether a payment has a refund decided, done or
// not: a refund on request is then offered no more.
func RefundDecided(ctx context.Context, paymentID string) (bool, error) {
	n, err := db.Table(paymentsTable).WhereEq("id", paymentID).WhereNotNull("refund_status").Count(ctx)
	return n > 0, err
}

// Reconcile records the payments the provider captured in the last week
// (ReconcileAfter) that the site has not heard of, as if their webhook had
// come: one whose deliveries all failed, or that the provider stopped
// sending. Pannier schedules it hourly. Each goes the webhook's way: one
// without the site's mark is ignored, one that matches no checkout the
// site recorded is kept aside for a person, and any other is settled as
// usual, so a late one is refunded. It goes on past a payment that fails,
// and returns every failure.
func Reconcile(ctx context.Context) error {
	p, err := From(ctx)
	if err != nil {
		return err
	}
	recent, err := p.cfg.Provider.Recent(ctx, date.Now(ctx).Add(-ReconcileAfter))
	if err != nil {
		return err
	}
	var errs []error
	for _, pay := range recent {
		if pay.Status != Captured || pay.Site != p.cfg.Site {
			continue
		}
		n, err := db.Table(paymentsTable).WhereEq("id", pay.ID).Count(ctx)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		if n > 0 {
			continue
		}
		slog.WarnContext(ctx, "payments: a payment the webhook never brought is recorded", "collection", pay.Collection, "record", pay.Record, "payment", pay.ID)
		pay.Event = ""
		if err := p.receive(ctx, pay); err != nil {
			errs = append(errs, fmt.Errorf("payment %s: %w", pay.ID, err))
		}
	}
	return errors.Join(errs...)
}

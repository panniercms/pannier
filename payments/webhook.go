package payments

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/urls"
	"go.laravel.com/web"

	"github.com/panniercms/pannier/internal/store"
)

// ErrNotPayable is OpenCheckout's answer for a record that takes no
// payment now: it is not held, its hold has ended, it has changed since
// the payer was shown it (its revision), or a payment of it is not
// settled or a refund not done. Its page should say how it stands.
var ErrNotPayable = errors.New("payments: the record takes no payment now")

// OpenCheckout opens a payment page at the provider for a held record's
// amount due, at revision, the record's revision the payer was shown, and
// returns the address to send the payer to. c gives the page's words and
// addresses (Description, Merchant, SuccessURL, CancelURL); the payments
// fill in the rest. The checkout is recorded with that revision, under
// the record's lock, only while the record is still at it and held; a
// record changed meanwhile has the new checkout expired at the provider.
// A record that takes no payment now, or not at that revision, is
// ErrNotPayable: never a payment for another payer or stay, nor a second
// payment while one is not settled, its refund not done, or one taken on a
// page of the record has not reached the site (State.Unresolved), checked
// again under the lock; the page the provider made is then expired.
func (c *Collection) OpenCheckout(ctx context.Context, id string, revision int, co Checkout) (string, error) {
	p, err := From(ctx)
	if err != nil {
		return "", err
	}
	record, err := c.as(ctx, byPayments).Fields("id", c.Status, c.HoldExpires, c.AmountDue, c.Revision, c.PaymentRef).Get(ctx, id)
	if err != nil {
		return "", err
	}
	until := toTime(record[c.HoldExpires])
	if record[c.Status] != c.Held || !date.Now(ctx).Before(until) || toInt(record[c.Revision]) != revision {
		return "", ErrNotPayable
	}
	if s, err := c.State(ctx, record); err != nil {
		return "", err
	} else if s.Unresolved() {
		return "", ErrNotPayable
	}
	if co.Webhook, err = urls.Route(ctx, WebhookRoute); err != nil {
		return "", err
	}
	co.Site, co.Collection, co.Record, co.Revision = p.cfg.Site, c.Name, id, revision
	co.Amount, co.Currency, co.Expires = money(record[c.AmountDue]), c.Currency, until
	checkout, page, err := p.cfg.Provider.NewCheckout(ctx, co)
	if err != nil {
		return "", err
	}
	// Recorded only for the record as the payer was shown it, under its
	// lock: a change that commits first is seen here, and one that
	// commits after expires this checkout with the others (closeCheckouts).
	// The payments are read again under the lock too, which receive takes
	// to record one: a payment recorded while the provider made the page,
	// not settled or its refund not done, refuses it.
	err = db.Transaction(ctx, func(ctx context.Context) error {
		r, err := c.lock(ctx, byPayments, id)
		if err != nil {
			return err
		}
		if r == nil || r.Status != c.Held || r.Revision != revision || r.AmountDue != co.Amount || !date.Now(ctx).Before(r.Until) {
			return ErrNotPayable
		}
		if s, err := c.State(ctx, store.Record{"id": id, c.PaymentRef: r.PaymentRef}); err != nil {
			return err
		} else if s.Unresolved() {
			return ErrNotPayable
		}
		return db.Table(checkoutsTable).Insert(ctx, db.Values{
			"id": checkout, "collection": c.Name, "record_id": id, "revision": revision,
			"amount": co.Amount, "currency": c.Currency, "created_at": date.Now(ctx).UTC(),
		})
	})
	if err != nil {
		// Not recorded: closed at the provider, so it takes no payment. A
		// payment it took anyway is the site's mark on no checkout the
		// site recorded, left for a person.
		if err := p.cfg.Provider.ExpireCheckout(ctx, checkout); err != nil {
			slog.ErrorContext(ctx, "payments: a checkout not recorded could not be expired", "collection", c.Name, "record", id, "checkout", checkout, "error", err)
		}
		return "", err
	}
	return page, nil
}

// maxWebhookBody is the largest webhook body read.
const maxWebhookBody = 64 << 10

// Webhook receives the provider's events, at Config.WebhookPath. The
// address is public, so nothing in a request is believed until it is
// checked:
//
//  1. the provider's signature: Provider.VerifyWebhook;
//  2. the site's mark (Config.Site): an event about a payment without it
//     is another site's or integration's, acknowledged and ignored;
//  3. the payment: fetched from the provider (Provider.Payment),
//     captured, and the same mark, checkout, record, amount and currency
//     as the event says;
//  4. then it goes as Reconcile's do: recorded, once whatever how often it
//     comes, and its record settled; or, on no checkout the site recorded
//     for its record, kept aside for a person. One whose amount or
//     currency is malformed is answered 400 and not recorded, so the
//     provider sends it again.
//
// A success tells the provider to stop sending the event; an error, that
// it should send it again. An event of another type is acknowledged and
// ignored.
func Webhook(r *web.Request) *web.Response {
	p, err := From(r)
	if err != nil {
		return web.Fail(err)
	}
	r.Body = io.NopCloser(io.LimitReader(r.Body, maxWebhookBody))
	e, err := p.cfg.Provider.VerifyWebhook(r.Request)
	if err != nil {
		return web.Abort(http.StatusBadRequest)
	}
	if e.Type != PaymentSucceeded || e.Payment.Site != p.cfg.Site {
		return web.NoContent()
	}
	pay, err := p.cfg.Provider.Payment(r, e.Payment.ID)
	said := e.Payment
	if errors.Is(err, ErrNoPayment) || errors.Is(err, store.ErrNotFound) || err == nil && (pay.ID != said.ID || pay.Status != Captured ||
		pay.Site != said.Site || pay.Checkout != said.Checkout || pay.Collection != said.Collection || pay.Record != said.Record ||
		pay.Amount != said.Amount || pay.Currency != said.Currency) {
		return web.Abort(http.StatusBadRequest)
	} else if err != nil {
		return web.Fail(err)
	}
	pay.Event = e.ID
	if err := p.receive(r, pay); errors.Is(err, errNotCaptured) || errors.Is(err, errMalformed) {
		return web.Abort(http.StatusBadRequest)
	} else if err != nil {
		return web.Fail(err)
	}
	return web.NoContent()
}

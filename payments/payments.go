// Package payments takes one-off payments for records, such as a booking's
// deposit, through the application's payment provider, and refunds them in
// full (ADR 0050, "the payment machinery moves into Pannier";
// docs/payments.md). It keeps the bookkeeping around the provider, which
// is where money is lost or a payer told the wrong thing; the provider
// itself, its account and its library stay the application's (Provider).
// Pannier takes no money and stores no card data.
//
// The package is experimental: its names, Provider's above all, may change in
// any minor release, after 1.0 too, until the CHANGELOG says otherwise
// (ADR 0056).
//
// How a payment goes:
//
//  1. A payable record is created held (Collection's Held status): a
//     hook gives it its hold's end (HoldFor ahead), and starts its hold's
//     process (Hold) once the write commits.
//  2. OpenCheckout asks the provider for a payment page for the record's
//     amount due, at the revision the payer was shown, and records the
//     checkout with that revision, under the record's lock, only if the
//     record is still at it. When the record changes (its revision) or is
//     held no more, its open checkouts are expired at the provider.
//  3. The provider's webhook (Webhook) believes nothing until it has
//     checked the event's signature and fetched the payment from the
//     provider. A payment without the site's mark (Config.Site) is
//     another's, and ignored; one with it but on no checkout the site
//     recorded for its record is kept aside for a person, never refunded
//     or accepted; any other is recorded, once, by the provider's payment
//     ID, before anything is decided.
//  4. Settle decides, in one transaction holding the record's row lock,
//     from what is recorded: a payment captured before the hold ended, on
//     a checkout of the record at its revision now, for the amount due,
//     confirms the record if its Check and its rules allow; any other is
//     refunded. A payment the record already has is a replay, never
//     refunded. A hold that ended (Grace after its end), or that was
//     given up, is released.
//  5. A refund is a decision first: its key (RefundKey, one per payment)
//     and reason are recorded in the transaction that decides it, and the
//     provider is asked only once that commits. Its answer is recorded on
//     the payment and the record together. The sweep asks again about
//     every refund not finished.
//
// Who calls Settle: the record's Hold process, which waits for a payment,
// the payer giving up, or the hold's end; the webhook itself when no
// process is there; and Sweep, every minute, for whatever either left. Each
// gives the same answer whoever calls it and how often. Reconcile, every
// hour, records payments whose webhook never came, by the same rules as
// the webhook.
//
// Only one-off payments and full refunds: not subscriptions, partial
// refunds, disputes or payouts; and not collections with drafts.
package payments

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"go.laravel.com/config"
	"go.laravel.com/db"
	"go.laravel.com/routing"
	"go.laravel.com/schedule"
	"go.laravel.com/web"

	"github.com/panniercms/pannier"
	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/schema"
)

// Config is how an application takes payments: its provider and the
// collections whose records are paid for.
type Config struct {
	// Provider is the application's payment provider (Provider).
	Provider Provider
	// Site marks this site's checkouts at the provider (Checkout.Site, in
	// the provider's metadata), such as the site's domain: a payment
	// without it is another site's, or another integration's on the same
	// provider account, and is ignored. Required. Keep it once payments
	// are taken: a payment made under another mark is not this site's.
	Site string
	// Collections are the payable collections, one declaration each.
	Collections []*Collection
	// WebhookPath is where the provider posts its events. It defaults to
	// /webhooks/payments. The route is named "pannier.payments.webhook".
	WebhookPath string
}

// Payments is an installed Config: give it to pannier.Config.Payments.
type Payments struct {
	cfg         Config
	collections map[string]*Collection
}

// New checks cfg and returns the payments to give pannier.Config.Payments.
// The collections are checked against the application's when Pannier
// starts.
func New(cfg Config) (*Payments, error) {
	if cfg.Provider == nil {
		return nil, errors.New("payments: Config.Provider is nil")
	}
	if len(cfg.Collections) == 0 {
		return nil, errors.New("payments: Config.Collections lists no collection")
	}
	if cfg.Site = strings.TrimSpace(cfg.Site); cfg.Site == "" || len(cfg.Site) > 100 {
		return nil, errors.New("payments: Config.Site must name this site (at most 100 characters), such as its domain: it marks the site's payments at the provider")
	}
	cfg.WebhookPath = "/" + strings.Trim(cmp.Or(cfg.WebhookPath, "/webhooks/payments"), "/")
	p := &Payments{cfg: cfg, collections: map[string]*Collection{}}
	for i, c := range cfg.Collections {
		if c == nil || c.Name == "" {
			return nil, fmt.Errorf("payments: Config.Collections[%d] has no Name", i)
		}
		if p.collections[c.Name] != nil {
			return nil, fmt.Errorf("payments: Config.Collections lists %q twice", c.Name)
		}
		c.defaults()
		p.collections[c.Name] = c
	}
	return p, nil
}

// MustNew is New for package-level setup: it panics on an error.
func MustNew(cfg Config) *Payments {
	p, err := New(cfg)
	if err != nil {
		panic(err)
	}
	return p
}

// From returns the payments of ctx's application. It fails when the
// application's Pannier has no Config.Payments, or another kind.
func From(ctx context.Context) (*Payments, error) {
	g := pannier.From(ctx)
	if p, ok := g.Payments().(*Payments); ok && p != nil {
		return p, nil
	}
	return nil, errors.New("payments: the application's pannier.Config has no Payments")
}

// Provider is the application's provider.
func (p *Payments) Provider() Provider { return p.cfg.Provider }

// Collection returns the declaration of a payable collection, or nil.
func (p *Payments) Collection(name string) *Collection { return p.collections[name] }

// PaymentsParts gives Pannier what it installs: the hooks, the hold's
// workflow, the ledger's migrations, the scheduled tasks and the
// webhook's route (pannier.PaymentsParts).
func (p *Payments) PaymentsParts() pannier.PaymentsParts {
	var hooks []pannier.Hook
	for _, c := range p.cfg.Collections {
		hooks = append(hooks, c.hooks()...)
	}
	return pannier.PaymentsParts{
		Check:      p.check,
		Hooks:      hooks,
		Workflows:  []any{Hold{}},
		Migrations: migrations,
		Schedule:   scheduleTasks,
		Routes: func(route *routing.Router, _ *config.Config) {
			route.Post(p.cfg.WebhookPath, Webhook).Name(WebhookRoute)
		},
	}
}

// WebhookRoute is the name of the webhook's route.
const WebhookRoute = "pannier.payments.webhook"

// The scheduled tasks' names, as `schedule:list` shows them.
const (
	SweepTask     = "pannier payments sweep"
	ReconcileTask = "pannier payments reconciled"
)

// scheduleTasks are the payments' scheduled tasks, which Pannier adds for an
// application with payments: Sweep every minute, Reconcile hourly, and
// Laravel Go's workflow:recover every minute and workflow:prune daily for
// the holds' processes. Run `go run . schedule:work` (or `schedule:run`
// from cron every minute) beside the server and `queue:work`. An
// application with payments need not schedule workflow:recover or
// workflow:prune itself.
func scheduleTasks(_ context.Context, s *schedule.Schedule) {
	s.Command("workflow:recover").EveryMinute().OnOneRunner()
	s.Command("workflow:prune").Daily().OnOneRunner()
	s.Call(SweepTask, Sweep).EveryMinute().OnOneRunner().WithoutOverlapping()
	s.Call(ReconcileTask, Reconcile).Hourly().OnOneRunner().WithoutOverlapping()
}

// check checks each declaration against its collection.
func (p *Payments) check(reg *schema.Registry) error {
	for _, c := range p.cfg.Collections {
		if err := c.check(reg); err != nil {
			return err
		}
	}
	return nil
}

// Grace is how long after a hold ends it is kept open for a payment
// already made to reach the site: a provider's webhook can take a moment.
// A payment counts by when the provider took it, never by when it arrives,
// so in either order a payment taken in time confirms and one taken late
// is refunded.
const Grace = 2 * time.Minute

// staleAfter is how long after its end and Grace the sweep leaves a hold
// to its process, which releases it otherwise.
const staleAfter = 10 * time.Minute

// ReconcileAfter is how far back Reconcile looks: past the days a provider
// retries a webhook.
const ReconcileAfter = 7 * 24 * time.Hour

// Collection says how a collection's records take part in payments: the
// fields the payments read and write. Each field must exist in the
// collection; mark them schema.Private and schema.SetByCode, so only the
// payments' code writes them and only roles that may see private details
// read them. Empty names take the defaults in brackets.
type Collection struct {
	// Name is the collection's.
	Name string
	// Status is the select field of the record's state [status], with
	// the values Held [held], Confirmed [confirmed] and Released
	// [released]. A record created Held waits for its payment; paid, it
	// becomes Confirmed; not paid in time, or given up, Released. Keep
	// the other values to the application's actions; a rule that keeps a
	// hold's way out to the payments is the application's (Fernhallow's
	// "holds belong to payments").
	Status                    string
	Held, Confirmed, Released string
	// HoldExpires is the date and time field of the hold's end
	// [hold_expires_at], which the payments set when a record is created
	// held and clear when it is confirmed.
	HoldExpires string
	// Revision is an integer field that the application counts up
	// whenever what a payment pays for changes [revision], such as the
	// payer or the stay. A checkout counts only at the revision it was
	// opened for, and OpenCheckout and GiveUp act only at the revision
	// the payer was shown.
	Revision string
	// AmountDue is the decimal field of what a payment must be [amount_due],
	// frozen when the record is made: the application sets it.
	AmountDue string
	// Paid is the decimal field the accepted payment's amount is written
	// to [amount_paid].
	Paid string
	// PaymentRef and RefundRef are the text fields of the provider's
	// references [payment_ref, refund_ref]: the record's own payment, and
	// its refund once done.
	PaymentRef, RefundRef string
	// Reference is a field that names a record for people, such as a
	// booking's reference, which the hold's process carries in Settings →
	// Jobs. Optional; the record's ID otherwise.
	Reference string
	// Currency is the payments' currency, such as "GBP". Required.
	Currency string
	// HoldFor is how long a record created held waits for its payment [30
	// minutes]. It may be changed before the application starts serving,
	// as from the environment.
	HoldFor time.Duration
	// Check runs before a payment is accepted, under the record's lock,
	// with the record as it is: a refusal (store.Invalid) refunds the
	// payment and releases the hold, with the refusal's words in the
	// note. Any other error stops the settlement, to be tried again.
	// Optional. The collection's rules also run on the confirmation, and a
	// refusal of theirs is treated the same.
	Check func(ctx context.Context, record store.Record) error
	// GaveUpNote is the history's note for a hold given up (GiveUp)
	// ["Given up before it was paid."]. RefusedNote begins the note for a
	// payment refunded because the record could not be confirmed, before
	// the reasons ["Paid, but the <singular> could not be confirmed, so the
	// payment was refunded:"].
	GaveUpNote, RefusedNote string

	// singular is the collection's Singular in lower case, and due the
	// AmountDue field's label, for notes (check).
	singular, due string
}

// defaults fills in the empty names.
func (c *Collection) defaults() {
	c.Status = cmp.Or(c.Status, "status")
	c.Held, c.Confirmed, c.Released = cmp.Or(c.Held, "held"), cmp.Or(c.Confirmed, "confirmed"), cmp.Or(c.Released, "released")
	c.HoldExpires = cmp.Or(c.HoldExpires, "hold_expires_at")
	c.Revision = cmp.Or(c.Revision, "revision")
	c.AmountDue, c.Paid = cmp.Or(c.AmountDue, "amount_due"), cmp.Or(c.Paid, "amount_paid")
	c.PaymentRef, c.RefundRef = cmp.Or(c.PaymentRef, "payment_ref"), cmp.Or(c.RefundRef, "refund_ref")
	if c.HoldFor <= 0 {
		c.HoldFor = 30 * time.Minute
	}
	c.GaveUpNote = cmp.Or(c.GaveUpNote, "Given up before it was paid.")
}

// check checks the declaration against the collection's fields.
func (c *Collection) check(reg *schema.Registry) error {
	col := reg.Collection(c.Name)
	if col == nil {
		return fmt.Errorf("payments: the collection %q does not exist", c.Name)
	}
	if col.Single {
		return fmt.Errorf("payments: %q is a single collection; payments are for a collection's records", c.Name)
	}
	if col.Drafts {
		// Settle reads what is published while the record's lock is on its
		// working copy, so a draft's price could be paid for another.
		return fmt.Errorf("payments: the collection %q has drafts; payable collections cannot have drafts", c.Name)
	}
	if c.Currency == "" {
		return fmt.Errorf("payments: the collection %q has no Currency", c.Name)
	}
	want := []struct {
		role, name string
		types      []schema.Kind
	}{
		{"Status", c.Status, []schema.Kind{schema.KindSelect}},
		{"HoldExpires", c.HoldExpires, []schema.Kind{schema.KindDateTime}},
		{"Revision", c.Revision, []schema.Kind{schema.KindInteger}},
		{"AmountDue", c.AmountDue, []schema.Kind{schema.KindDecimal}},
		{"Paid", c.Paid, []schema.Kind{schema.KindDecimal}},
		{"PaymentRef", c.PaymentRef, []schema.Kind{schema.KindText}},
		{"RefundRef", c.RefundRef, []schema.Kind{schema.KindText}},
	}
	if c.Reference != "" {
		want = append(want, struct {
			role, name string
			types      []schema.Kind
		}{"Reference", c.Reference, nil})
	}
	roles := map[string]string{}
	for _, w := range want {
		if other, ok := roles[w.name]; ok {
			return fmt.Errorf("payments: the collection %q names the field %q for both %s and %s; each needs its own field", c.Name, w.name, other, w.role)
		}
		roles[w.name] = w.role
		f := col.Field(w.name)
		if f == nil {
			return fmt.Errorf("payments: the collection %q has no field %q (%s)", c.Name, w.name, w.role)
		}
		if f.Localized {
			return fmt.Errorf("payments: the field %s.%s (%s) is localized; the payments' fields are not", c.Name, w.name, w.role)
		}
		if len(w.types) > 0 && !typeIn(f.Kind, w.types) {
			return fmt.Errorf("payments: the field %s.%s (%s) is a %s field; it must be a %s field", c.Name, w.name, w.role, f.Kind, w.types[0])
		}
	}
	if c.Held == c.Confirmed || c.Held == c.Released || c.Confirmed == c.Released {
		return fmt.Errorf("payments: the collection %q needs three different statuses for Held, Confirmed and Released (%q, %q, %q)", c.Name, c.Held, c.Confirmed, c.Released)
	}
	options := col.Field(c.Status).Options
	for _, v := range []string{c.Held, c.Confirmed, c.Released} {
		if !slices.Contains(options, v) {
			return fmt.Errorf("payments: the field %s.%s has no option %q", c.Name, c.Status, v)
		}
	}
	c.singular = strings.ToLower(cmp.Or(col.Singular, col.Name))
	due := col.Field(c.AmountDue).Label
	if i := strings.Index(due, " ("); i > 0 {
		due = due[:i] // "Deposit due (£)"
	}
	c.due = strings.ToLower(due[:1]) + due[1:]
	if c.RefusedNote == "" {
		c.RefusedNote = "Paid, but the " + c.singular + " could not be confirmed, so the payment was refunded:"
	}
	return nil
}

func typeIn(t schema.Kind, types []schema.Kind) bool {
	for _, x := range types {
		if t == x {
			return true
		}
	}
	return false
}

// Webhook is a web handler: Pannier routes it at Config.WebhookPath.
var _ web.Handler = Webhook

// table is the collection's table, for its row lock and the repair's
// query: Pannier keeps a collection's records in a table of its name.
func (c *Collection) table() *db.Query { return db.Table(c.Name) }

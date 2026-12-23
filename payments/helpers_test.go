package payments_test

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/httpclienttest"
	"go.laravel.com/laraveltest"
	"go.laravel.com/webtest"

	"github.com/panniercms/pannier"
	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/internal/testkit"
	"github.com/panniercms/pannier/payments"
	"github.com/panniercms/pannier/payments/fakepay"
	"github.com/panniercms/pannier/schema"
)

// The payments' tests use a collection of their own, orders, whose
// records are paid for in euros through the pretend provider. An order of
// more than ten items cannot be confirmed (its rules), nor one whose
// quantity the Check refuses.

func ordersCollection() *schema.Collection {
	return &schema.Collection{
		Name: "orders", Singular: "Order", Kind: schema.Data, TitleField: "number",
		Fields: []*schema.Field{
			schema.Text("number", schema.Required),
			schema.Integer("quantity"),
			schema.Select("status", []string{"held", "confirmed", "released", "cancelled"}, schema.Default("confirmed")),
			schema.DateTime("hold_expires_at"),
			schema.Integer("revision"),
			schema.Decimal("amount_due", 2, schema.Label("Amount due (€)")),
			schema.Decimal("amount_paid", 2),
			schema.Text("payment_ref"),
			schema.Text("refund_ref"),
		},
		Rules: []schema.WriteRule{schema.CheckFunc("at most ten", func(_ context.Context, row schema.Row) error {
			if row.Values["status"] == "confirmed" && row.Previous["status"] == "held" && toInt(row.Values["quantity"]) > 10 {
				return store.Invalid("quantity", "At most ten items.")
			}
			return nil
		})},
	}
}

// provider is the pretend provider, whose refunds a test can make fail,
// and which reports what the ledger said of a payment when it was asked
// to refund it.
type provider struct {
	fakepay.Package
	// down makes Refund fail as an outage would.
	down *atomic.Bool
	// asked records, for each refund asked for, the payment's refund
	// state in the ledger at that moment.
	asked map[string]string
	// hooks may answer a call in the provider's place: when one returns
	// true, its answer is the provider's.
	hooks *hooks
}

// hooks are a test's stand-ins for the provider's answers.
type hooks struct {
	refund      func(ctx context.Context, paymentID, amount, key string) (payments.Refund, error, bool)
	newCheckout func(ctx context.Context, c payments.Checkout, id string)
}

func (p provider) NewCheckout(ctx context.Context, c payments.Checkout) (string, string, error) {
	id, page, err := p.Package.NewCheckout(ctx, c)
	if err == nil && p.hooks.newCheckout != nil {
		p.hooks.newCheckout(ctx, c, id)
	}
	return id, page, err
}

func (p provider) Refund(ctx context.Context, paymentID, amount, key string) (payments.Refund, error) {
	if p.hooks.refund != nil {
		if res, err, ok := p.hooks.refund(ctx, paymentID, amount, key); ok {
			return res, err
		}
	}
	var status *string
	_ = db.Table("pannier_payments").Select("refund_status").WhereEq("id", paymentID).FirstInto(ctx, &status)
	if status != nil {
		p.asked[paymentID] = *status
	} else {
		p.asked[paymentID] = ""
	}
	if p.down.Load() {
		return payments.Refund{}, fmt.Errorf("provider unreachable")
	}
	return p.Package.Refund(ctx, paymentID, amount, key)
}

// fixture is a test application with orders paid for.
type fixture struct {
	t        *testing.T
	client   *laraveltest.Client
	orders   *payments.Collection
	provider provider
}

// newFixture starts the application; change adjusts the orders'
// declaration first.
func newFixture(t *testing.T, change ...func(*payments.Collection)) *fixture {
	t.Helper()
	c := &payments.Collection{Name: "orders", Reference: "number", Currency: "EUR"}
	for _, f := range change {
		f(c)
	}
	prov := provider{down: new(atomic.Bool), asked: map[string]string{}, hooks: &hooks{}}
	p := payments.MustNew(payments.Config{Provider: prov, Site: site, Collections: []*payments.Collection{c}})
	client, _ := testkit.NewAppWith(t, func(cfg *pannier.Config) {
		cfg.Collections = append(cfg.Collections, ordersCollection())
		cfg.Payments = p
	}, laravel.Options{Packages: []laravel.Package{fakepay.Package{}}}, map[string]string{"APP_URL": "http://example.com"})
	// Nothing leaves the test: the pretend provider's webhooks, were any
	// sent, fail here instead of reaching example.com.
	httpclienttest.New(client).PreventStrayRequests()
	return &fixture{t: t, client: client, orders: c, provider: prov}
}

// site is the test site's mark (payments.Config.Site).
const site = "orders.example"

func (f *fixture) ctx() context.Context { return f.client.Context() }

func (f *fixture) sys() *pannier.Query {
	return pannier.From(f.ctx()).System("Test").Collection("orders")
}

// hold creates an order held for its payment of amount.
func (f *fixture) hold(number string, quantity int, amount string) store.Record {
	f.t.Helper()
	r, err := f.sys().Create(f.ctx(), map[string]any{"number": number, "quantity": quantity, "status": "held", "amount_due": amount, "revision": 1})
	if err != nil {
		f.t.Fatal(err)
	}
	return r
}

// order reads an order as it is now.
func (f *fixture) order(id string) store.Record {
	f.t.Helper()
	r, err := f.sys().Get(f.ctx(), id)
	if err != nil {
		f.t.Fatal(err)
	}
	return r
}

var paid atomic.Int64

// pay makes the pretend provider take a payment for an order at a time,
// on a checkout recorded for the order as it is, without delivering its
// event: a payment whose webhook is still on its way. It returns the
// payment's ID.
func (f *fixture) pay(r store.Record, amount string, at time.Time) string {
	f.t.Helper()
	id := fmt.Sprintf("fp_test%d", paid.Add(1))
	if err := f.orders.RecordCheckout(f.ctx(), "cs_"+id, r, amount); err != nil {
		f.t.Fatal(err)
	}
	f.providerHas(id, "cs_"+id, r["id"].(string), amount, at)
	return id
}

// providerHas puts a payment with the site's mark in the pretend
// provider's records only.
func (f *fixture) providerHas(id, checkout, record, amount string, at time.Time) {
	f.t.Helper()
	f.providerHasFor(site, id, checkout, record, amount, at)
}

// providerHasFor puts a payment with a site's mark in the pretend
// provider's records only.
func (f *fixture) providerHasFor(mark, id, checkout, record, amount string, at time.Time) {
	f.t.Helper()
	if err := db.Table("fakepay_payments").Insert(f.ctx(), db.Values{
		"id": id, "event_id": "evt_" + id, "checkout": checkout, "site": mark, "collection": "orders", "record": record, "amount": amount,
		"currency": "EUR", "status": fakepay.Captured, "webhook": "http://example.com/webhooks/payments", "captured_at": at.UTC().Truncate(time.Second),
	}); err != nil {
		f.t.Fatal(err)
	}
}

// deliver posts a payment's event to the webhook, signed now.
func (f *fixture) deliver(payment string) *webtest.Response {
	f.t.Helper()
	body, signature := f.signed(payment, func(*fakepay.Event) {})
	return f.client.WithHeader(fakepay.SignatureHeader, signature).PostJSON("/webhooks/payments", json.RawMessage(body))
}

// signed is a payment's event, changed by change, and its signature now.
func (f *fixture) signed(payment string, change func(*fakepay.Event)) ([]byte, string) {
	f.t.Helper()
	p, err := fakepay.Retrieve(f.ctx(), payment)
	if err != nil {
		f.t.Fatal(err)
	}
	e := fakepay.Event{ID: "evt_" + payment, Type: fakepay.Succeeded, Data: p}
	change(&e)
	body, _ := json.Marshal(e)
	secret, err := fakepay.Secret(f.ctx())
	if err != nil {
		f.t.Fatal(err)
	}
	return body, fakepay.Signature(secret, body, date.Now(f.ctx()))
}

// ledger is a payment's row in pannier_payments.
type ledger struct {
	Outcome   *string `db:"outcome"`
	RefundKey *string `db:"refund_key"`
	Refund    *string `db:"refund_status"`
	RefundRef *string `db:"refund_ref"`
	Note      *string `db:"note"`
}

func (f *fixture) ledger(payment string) ledger {
	f.t.Helper()
	var row ledger
	if err := db.Table("pannier_payments").Select("outcome", "refund_key", "refund_status", "refund_ref", "note").WhereEq("id", payment).FirstInto(f.ctx(), &row); err != nil {
		f.t.Fatalf("payment %s: %v", payment, err)
	}
	return row
}

// refundOf is the provider's refund of a payment, or "".
func (f *fixture) refundOf(payment string) string {
	f.t.Helper()
	var ref *string
	if err := db.Table("fakepay_payments").Select("refund_id").WhereEq("id", payment).FirstInto(f.ctx(), &ref); err != nil {
		f.t.Fatal(err)
	}
	if ref == nil {
		return ""
	}
	return *ref
}

// latest is the latest change of a record: who made it, how, and its note.
func (f *fixture) latest(id string) (actor, via, job, note string) {
	f.t.Helper()
	var rows []struct {
		Actor string  `db:"actor_name"`
		Via   string  `db:"via"`
		Job   *string `db:"job"`
		Note  *string `db:"note"`
	}
	err := db.Table("pannier_versions").Join("pannier_changesets", "pannier_changesets.id", "=", "pannier_versions.changeset_id").
		Select("pannier_versions.actor_name", "pannier_changesets.via", "pannier_changesets.job", "pannier_changesets.note").
		WhereEq("pannier_versions.subject_id", id).OrderByDesc("pannier_versions.number").Limit(1).GetInto(f.ctx(), &rows)
	if err != nil || len(rows) != 1 {
		f.t.Fatalf("the latest change of %s: %v, %v", id, rows, err)
	}
	r := rows[0]
	if r.Job != nil {
		job = *r.Job
	}
	if r.Note != nil {
		note = *r.Note
	}
	return r.Actor, r.Via, job, note
}

func str(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

func toInt(v any) int {
	switch x := v.(type) {
	case int:
		return x
	case int64:
		return int(x)
	case float64:
		return int(x)
	}
	return 0
}

func holdEnd(r store.Record) time.Time {
	t, _ := time.Parse(time.RFC3339, strings.TrimSpace(fmt.Sprint(r["hold_expires_at"])))
	if v, ok := r["hold_expires_at"].(time.Time); ok {
		return v
	}
	return t
}

// registry is the orders alone, for checking declarations.
func registry(t *testing.T) *schema.Registry {
	t.Helper()
	reg, err := schema.NewRegistry(ordersCollection())
	if err != nil {
		t.Fatal(err)
	}
	return reg
}

// notes are the notes of a record's changes, oldest first.
func (f *fixture) notes(id string) []string {
	f.t.Helper()
	rows, err := db.Table("pannier_versions").Join("pannier_changesets", "pannier_changesets.id", "=", "pannier_versions.changeset_id").
		WhereEq("pannier_versions.subject_id", id).OrderBy("pannier_versions.number").Pluck[*string](f.ctx(), "pannier_changesets.note")
	if err != nil {
		f.t.Fatal(err)
	}
	var out []string
	for _, n := range rows {
		if n != nil {
			out = append(out, *n)
		}
	}
	return out
}

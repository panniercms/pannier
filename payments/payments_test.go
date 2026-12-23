package payments_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/date"
	"go.laravel.com/db"
	lschema "go.laravel.com/schema"
	"go.laravel.com/workflow"

	"github.com/panniercms/pannier"
	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/payments"
	"github.com/panniercms/pannier/payments/fakepay"
)

// A record created held gets its hold's end and its process, which
// releases it once the hold and its grace are over, as "Payments" in a
// workflow, with a note; giving the hold up releases it at once.
func TestAHoldIsReleasedByItsProcess(t *testing.T) {
	f := newFixture(t)
	r := f.hold("O-1", 1, "20.00")
	until := holdEnd(r)
	if want := date.Now(f.ctx()).Add(30 * time.Minute); until.Before(want.Add(-time.Minute)) || until.After(want.Add(time.Minute)) {
		t.Fatalf("hold_expires_at %v; want about %v", until, want)
	}
	runs, err := workflow.Runs(f.ctx(), workflow.Filter{Workflow: "pannier.payments.hold", Attributes: map[string]string{"order": "O-1"}})
	if err != nil || len(runs) != 1 {
		t.Fatalf("the hold's process: %v, %v", runs, err)
	}
	f.client.Travel(30*time.Minute + payments.Grace + time.Minute)
	f.client.Command("workflow:recover").AssertSuccessful()
	if got := f.order(r["id"].(string)); got["status"] != "released" {
		t.Fatalf("after the hold: %v", got["status"])
	}
	if actor, via, job, note := f.latest(r["id"].(string)); actor != "Payments" || via != "workflow" || job != "pannier.payments.hold" || note != "Not paid within 30 minutes." {
		t.Errorf("the release: %q via %q (%q), %q", actor, via, job, note)
	}

	given := f.hold("O-2", 1, "20.00")
	if err := f.orders.GiveUp(f.ctx(), given["id"].(string), 1); err != nil {
		t.Fatal(err)
	}
	if got := f.order(given["id"].(string)); got["status"] != "released" {
		t.Errorf("given up: %v", got["status"])
	}
	if _, _, _, note := f.latest(given["id"].(string)); note != "Given up before it was paid." {
		t.Errorf("given up: note %q", note)
	}
}

// A payment is recorded once by the provider's payment ID, however often
// its event comes, and confirms its record once; a replay after the record
// was cancelled never refunds it.
func TestAPaymentIsRecordedOnceAndNeverRefundedOnReplay(t *testing.T) {
	f := newFixture(t)
	r := f.hold("O-1", 1, "20.00")
	id := r["id"].(string)
	p := f.pay(r, "20.00", date.Now(f.ctx()))
	for range 3 {
		f.deliver(p).AssertNoContent()
	}
	n, err := db.Table("pannier_payments").WhereEq("record_id", id).Count(f.ctx())
	if err != nil || n != 1 {
		t.Fatalf("%d payments recorded (%v); want 1", n, err)
	}
	got := f.order(id)
	if got["status"] != "confirmed" || got["payment_ref"] != p || got["amount_paid"] != "20.00" || got["hold_expires_at"] != nil {
		t.Fatalf("after paying: %v", got)
	}
	if l := f.ledger(p); str(l.Outcome) != "accepted" {
		t.Errorf("outcome %q", str(l.Outcome))
	}
	// Cancelled, and the decision lost: settling again accepts it again.
	if _, err := f.sys().Update(f.ctx(), id, map[string]any{"status": "cancelled"}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Table("pannier_payments").WhereEq("id", p).Update(f.ctx(), db.Values{"outcome": nil}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.orders.Settle(f.ctx(), id); err != nil {
		t.Fatal(err)
	}
	f.deliver(p).AssertNoContent()
	if l := f.ledger(p); str(l.Outcome) != "accepted" || l.Refund != nil || f.refundOf(p) != "" {
		t.Errorf("a replay: %+v, provider refund %q", l, f.refundOf(p))
	}
}

// The deadline is the provider's capture time against the hold's end, in
// either order: a payment taken after the end is refunded even when it
// arrives first, and leaves the hold open for its grace; one taken before
// confirms though it arrives after the end.
func TestTheDeadlineIsTheProvidersTime(t *testing.T) {
	f := newFixture(t)
	late, onTime := f.hold("O-1", 1, "20.00"), f.hold("O-2", 1, "30.00")
	until := holdEnd(late)
	tooLate := f.pay(late, "20.00", until.Add(time.Minute))
	inTime := f.pay(onTime, "30.00", until.Add(-time.Minute))
	f.client.Travel(30*time.Minute + time.Minute)
	f.deliver(tooLate).AssertNoContent()
	f.deliver(inTime).AssertNoContent()
	if got := f.order(late["id"].(string)); got["status"] != "held" || f.refundOf(tooLate) == "" {
		t.Errorf("paid after the hold, within its grace: %v; want held, refunded", got["status"])
	}
	if l := f.ledger(tooLate); str(l.Note) != "Paid after the hold had ended, and refunded." || str(l.Refund) != payments.RefundSucceeded {
		t.Errorf("the late payment: %+v", l)
	}
	if got := f.order(onTime["id"].(string)); got["status"] != "confirmed" || got["payment_ref"] != inTime {
		t.Errorf("paid before the hold ended: %v", got)
	}
	f.client.Travel(payments.Grace)
	f.client.Command("workflow:recover").AssertSuccessful()
	if got := f.order(late["id"].(string)); got["status"] != "released" || got["payment_ref"] != nil {
		t.Errorf("after the grace: %v; want released, no payment of its own", got)
	}
}

// A refund is decided and stored, with its key, before the provider is
// asked; when the provider cannot be reached the decision stays for the
// sweep, which asks again with the same key, and the refund is then
// recorded on the payment and the record together.
func TestARefundIsDecidedBeforeTheProviderIsAsked(t *testing.T) {
	f := newFixture(t)
	r := f.hold("O-1", 1, "20.00")
	id := r["id"].(string)
	wrong := f.pay(r, "19.00", date.Now(f.ctx()))
	f.provider.down.Store(true)
	// The hold's process settles it, and its step fails with the provider
	// down; the webhook has recorded the payment, which is what it answers
	// for.
	f.deliver(wrong).AssertNoContent()
	if f.provider.asked[wrong] != "decided" {
		t.Errorf("the ledger when the provider was asked: %q; want decided", f.provider.asked[wrong])
	}
	l := f.ledger(wrong)
	if str(l.Refund) != "decided" || str(l.RefundKey) != payments.RefundKey(wrong) || str(l.Outcome) != "refunded" ||
		str(l.Note) != "Paid 19.00 EUR, not the amount due, and refunded." {
		t.Fatalf("with the provider down: %+v", l)
	}
	// A payment with a refund decided is never accepted, nor offered again.
	if s, err := f.orders.State(f.ctx(), f.order(id)); err != nil || s.Refund != payments.Refunding || !s.Unresolved() {
		t.Errorf("state %+v, %v; want refunding", s, err)
	}
	if _, err := f.orders.OpenCheckout(f.ctx(), id, 1, payments.Checkout{SuccessURL: "http://example.com/ok", CancelURL: "http://example.com/no"}); !errors.Is(err, payments.ErrNotPayable) {
		t.Errorf("a checkout while a refund is not done: %v", err)
	}
	f.provider.down.Store(false)
	f.client.Travel(2 * time.Minute)
	if err := payments.Sweep(f.ctx()); err != nil {
		t.Fatal(err)
	}
	if l := f.ledger(wrong); str(l.Refund) != payments.RefundSucceeded || str(l.RefundRef) != f.refundOf(wrong) || f.refundOf(wrong) == "" {
		t.Errorf("after the sweep: %+v", l)
	}
	if s, err := f.orders.State(f.ctx(), f.order(id)); err != nil || s.Refund != payments.Refunded || !s.LatestRefunded || s.Unresolved() {
		t.Errorf("state %+v, %v; want refunded, may pay again", s, err)
	}
}

// The provider's answer is written on the payment and the record in one
// transaction: when the record's write fails, the payment stays decided,
// and the sweep records both; a record that lost its refund reference is
// given it again by the sweep (the repair).
func TestARefundIsRecordedOnThePaymentAndTheRecordTogether(t *testing.T) {
	f := newFixture(t)
	r := f.hold("O-1", 1, "20.00")
	id := r["id"].(string)
	p := f.pay(r, "20.00", date.Now(f.ctx()))
	f.deliver(p).AssertNoContent()
	refuse := []string{"CREATE TRIGGER refuse_refund BEFORE UPDATE OF refund_ref ON orders BEGIN SELECT RAISE(ABORT, 'refused'); END"}
	allow := []string{"DROP TRIGGER refuse_refund"}
	if os.Getenv("PANNIER_TEST_DATABASE_URL") != "" {
		refuse = []string{
			"CREATE FUNCTION refuse_refund() RETURNS trigger AS $$ BEGIN RAISE EXCEPTION 'refused'; END $$ LANGUAGE plpgsql",
			"CREATE TRIGGER refuse_refund BEFORE UPDATE OF refund_ref ON orders FOR EACH ROW EXECUTE FUNCTION refuse_refund()",
		}
		allow = []string{"DROP TRIGGER refuse_refund ON orders", "DROP FUNCTION refuse_refund()"}
	}
	for _, q := range refuse {
		if _, err := db.Exec(f.ctx(), q); err != nil {
			t.Fatal(err)
		}
	}
	before := f.order(id)
	_ = db.Transaction(f.ctx(), func(ctx context.Context) error {
		return f.orders.RefundPayment(ctx, before, "Refunded on request.")
	})
	made := f.refundOf(p)
	if l, got := f.ledger(p), f.order(id); made == "" || str(l.Refund) != "decided" || got["refund_ref"] != nil || str(l.Note) != "Refunded on request." {
		t.Fatalf("with the record's write refused: provider %q, ledger %+v, record %v", made, l, got["refund_ref"])
	}
	for _, q := range allow {
		if _, err := db.Exec(f.ctx(), q); err != nil {
			t.Fatal(err)
		}
	}
	if err := payments.Sweep(f.ctx()); err != nil {
		t.Fatal(err)
	}
	if l, got := f.ledger(p), f.order(id); str(l.Refund) != payments.RefundSucceeded || got["refund_ref"] != made {
		t.Fatalf("after the sweep: ledger %+v, record %v", l, got["refund_ref"])
	}
	if decided, err := payments.RefundDecided(f.ctx(), p); err != nil || !decided {
		t.Errorf("RefundDecided: %v, %v", decided, err)
	}
	// The record loses it; the sweep gives it back.
	if _, err := db.Table("orders").WhereEq("id", id).Update(f.ctx(), db.Values{"refund_ref": nil}); err != nil {
		t.Fatal(err)
	}
	if err := payments.Sweep(f.ctx()); err != nil {
		t.Fatal(err)
	}
	if got := f.order(id); got["refund_ref"] != made {
		t.Errorf("after the repair: %v", got["refund_ref"])
	}
	if s, err := f.orders.State(f.ctx(), f.order(id)); err != nil || s.OwnRefund != payments.Refunded {
		t.Errorf("state %+v, %v", s, err)
	}
}

// A checkout counts only at the record's revision it was opened for: a
// change expires the open ones at the provider, and a payment one of them
// took anyway is refunded, leaving the hold open.
func TestACheckoutIsBoundToTheRevision(t *testing.T) {
	f := newFixture(t)
	r := f.hold("O-1", 1, "20.00")
	id := r["id"].(string)
	page, err := f.orders.OpenCheckout(f.ctx(), id, 1, payments.Checkout{Description: "Order O-1", SuccessURL: "http://example.com/ok", CancelURL: "http://example.com/no"})
	if err != nil || !strings.Contains(page, "/fakepay/checkout?id=") {
		t.Fatalf("OpenCheckout: %q, %v", page, err)
	}
	checkout := page[strings.Index(page, "id=")+3:]
	var webhook, status string
	if err := db.Table("fakepay_checkouts").Select("webhook").WhereEq("id", checkout).FirstInto(f.ctx(), &webhook); err != nil || webhook != "http://example.com/webhooks/payments" {
		t.Errorf("the checkout's webhook: %q, %v", webhook, err)
	}
	if _, err := f.sys().Update(f.ctx(), id, map[string]any{"revision": 2, "quantity": 2}); err != nil {
		t.Fatal(err)
	}
	if err := db.Table("fakepay_checkouts").Select("status").WhereEq("id", checkout).FirstInto(f.ctx(), &status); err != nil || status != "expired" {
		t.Errorf("the checkout after a change: %q, %v; want expired", status, err)
	}
	// One taken on the old revision anyway (a page left open elsewhere).
	old := "fp_oldrevision"
	f.providerHas(old, checkout, id, "20.00", date.Now(f.ctx()))
	f.deliver(old).AssertNoContent()
	if got := f.order(id); got["status"] != "held" || got["payment_ref"] != nil || f.refundOf(old) == "" {
		t.Errorf("paid on the old revision: %v", got)
	}
	if l := f.ledger(old); str(l.Note) != "Paid on a payment page for the order as it was before a change, and refunded." {
		t.Errorf("note %q", str(l.Note))
	}
	// Paying the order as it is now confirms it.
	p := f.pay(f.order(id), "20.00", date.Now(f.ctx()))
	f.deliver(p).AssertNoContent()
	if got := f.order(id); got["status"] != "confirmed" || got["payment_ref"] != p {
		t.Errorf("paid at the revision: %v", got)
	}
}

// The application's Check, and the collection's own rules, run before a
// payment is accepted: a refusal refunds it and releases the hold, with
// the refusal's words in the note.
func TestTheConfirmationIsCheckedFirst(t *testing.T) {
	f := newFixture(t, func(c *payments.Collection) {
		c.Check = func(_ context.Context, r store.Record) error {
			if toInt(r["quantity"]) == 7 {
				return store.Invalid("quantity", "Seven is sold out.")
			}
			return nil
		}
	})
	for _, tc := range []struct {
		quantity int
		note     string
	}{
		{7, "Paid, but the order could not be confirmed, so the payment was refunded: Seven is sold out."},
		{11, "Paid, but the order could not be confirmed, so the payment was refunded: At most ten items."},
	} {
		r := f.hold("O-"+string(rune('0'+tc.quantity%10)), tc.quantity, "20.00")
		p := f.pay(r, "20.00", date.Now(f.ctx()))
		f.deliver(p).AssertNoContent()
		got := f.order(r["id"].(string))
		if got["status"] != "released" || got["payment_ref"] != p || got["refund_ref"] != f.refundOf(p) || f.refundOf(p) == "" {
			t.Errorf("quantity %d: %v; want released, refunded", tc.quantity, got)
		}
		if n := f.notes(r["id"].(string)); !slices.Contains(n, tc.note) {
			t.Errorf("quantity %d: notes %q", tc.quantity, n)
		}
	}
}

// The webhook believes only what the provider signed and has.
func TestTheWebhookChecksTheProvider(t *testing.T) {
	f := newFixture(t)
	r := f.hold("O-1", 1, "20.00")
	p := f.pay(r, "20.00", date.Now(f.ctx()))
	body, signature := f.signed(p, func(*fakepay.Event) {})
	f.client.PostJSON("/webhooks/payments", json.RawMessage(body)).AssertStatus(http.StatusBadRequest)
	lie, lieSig := f.signed(p, func(e *fakepay.Event) { e.Data.Amount = "1.00" })
	f.client.WithHeader(fakepay.SignatureHeader, lieSig).PostJSON("/webhooks/payments", json.RawMessage(lie)).AssertStatus(http.StatusBadRequest)
	other, otherSig := f.signed(p, func(e *fakepay.Event) { e.Type = "payment.refunded" })
	f.client.WithHeader(fakepay.SignatureHeader, otherSig).PostJSON("/webhooks/payments", json.RawMessage(other)).AssertNoContent()
	if n, err := db.Table("pannier_payments").Count(f.ctx()); err != nil || n != 0 {
		t.Fatalf("%d payments recorded (%v); want none", n, err)
	}
	f.client.WithHeader(fakepay.SignatureHeader, signature).PostJSON("/webhooks/payments", json.RawMessage(body)).AssertNoContent()
	if got := f.order(r["id"].(string)); got["status"] != "confirmed" {
		t.Errorf("the genuine event: %v", got["status"])
	}
}

// Reconciliation records a payment whose webhook never came, and the
// sweep settles a recorded payment nobody decided and a hold well past its
// end, as "Holds sweep".
func TestReconciliationAndTheSweep(t *testing.T) {
	f := newFixture(t)
	unheard := f.hold("O-1", 1, "20.00")
	p := f.pay(unheard, "20.00", date.Now(f.ctx()))
	if err := payments.Reconcile(f.ctx()); err != nil {
		t.Fatal(err)
	}
	if got := f.order(unheard["id"].(string)); got["status"] != "confirmed" || got["payment_ref"] != p {
		t.Errorf("after reconciling: %v", got)
	}
	// A hold whose process is gone, left past its end.
	stale := f.hold("O-2", 1, "20.00")
	runs, err := workflow.Runs(f.ctx(), workflow.Filter{Workflow: "pannier.payments.hold", Attributes: map[string]string{"order": "O-2"}})
	if err != nil || len(runs) != 1 {
		t.Fatalf("runs %v, %v", runs, err)
	}
	if ok, err := workflow.Cancel(f.ctx(), runs[0].ID, "test"); !ok || err != nil {
		t.Fatalf("cancel: %v, %v", ok, err)
	}
	f.client.Travel(30*time.Minute + payments.Grace + 15*time.Minute)
	if err := payments.Sweep(f.ctx()); err != nil {
		t.Fatal(err)
	}
	if got := f.order(stale["id"].(string)); got["status"] != "released" {
		t.Errorf("a stale hold after the sweep: %v", got["status"])
	}
	if actor, _, _, _ := f.latest(stale["id"].(string)); actor != "Holds sweep" {
		t.Errorf("released by %q", actor)
	}
}

// A page says "nothing was taken" only when it knows: a hold with a
// checkout still open, or paid at the provider, with no payment recorded,
// is Unheard; one whose checkouts were closed unpaid is not.
func TestNothingWasTakenOnlyWhenKnown(t *testing.T) {
	f := newFixture(t)
	r := f.hold("O-1", 1, "20.00")
	id := r["id"].(string)
	co := payments.Checkout{SuccessURL: "http://example.com/ok", CancelURL: "http://example.com/no"}
	if _, err := f.orders.OpenCheckout(f.ctx(), id, 1, co); err != nil {
		t.Fatal(err)
	}
	if s, err := f.orders.State(f.ctx(), f.order(id)); err != nil || !s.Unheard {
		t.Fatalf("an open checkout: %+v, %v; want unheard", s, err)
	}
	if err := f.orders.GiveUp(f.ctx(), id, 1); err != nil {
		t.Fatal(err)
	}
	if s, err := f.orders.State(f.ctx(), f.order(id)); err != nil || s.Unheard {
		t.Errorf("closed unpaid: %+v, %v; want nothing taken", s, err)
	}

	// Paid at the provider as the hold ends, the event not yet here.
	r2 := f.hold("O-2", 1, "20.00")
	page, err := f.orders.OpenCheckout(f.ctx(), r2["id"].(string), 1, co)
	if err != nil {
		t.Fatal(err)
	}
	checkout := page[strings.Index(page, "id=")+3:]
	f.providerHas("fp_inflight", checkout, r2["id"].(string), "20.00", date.Now(f.ctx()))
	if _, err := db.Table("fakepay_checkouts").WhereEq("id", checkout).Update(f.ctx(), db.Values{"status": "paid"}); err != nil {
		t.Fatal(err)
	}
	if err := f.orders.GiveUp(f.ctx(), r2["id"].(string), 1); err != nil {
		t.Fatal(err)
	}
	if s, err := f.orders.State(f.ctx(), f.order(r2["id"].(string))); err != nil || !s.Unheard {
		t.Errorf("paid, unheard: %+v, %v; want unheard", s, err)
	}
	// It arrives: refunded, and the record says so.
	f.deliver("fp_inflight").AssertNoContent()
	if got := f.order(r2["id"].(string)); got["status"] != "released" || got["payment_ref"] != "fp_inflight" || got["refund_ref"] == nil {
		t.Errorf("the late payment: %v", got)
	}
	if s, err := f.orders.State(f.ctx(), f.order(r2["id"].(string))); err != nil || s.Unheard || s.Refund != payments.Refunded {
		t.Errorf("after it came: %+v, %v", s, err)
	}
}

// The declaration is checked against the collection when Pannier starts.
func TestTheDeclarationIsChecked(t *testing.T) {
	if _, err := payments.New(payments.Config{Collections: []*payments.Collection{{Name: "orders"}}}); err == nil {
		t.Error("no provider")
	}
	p := payments.MustNew(payments.Config{Provider: fakepay.Package{}, Site: site, Collections: []*payments.Collection{{Name: "orders", Currency: "EUR", Paid: "total"}}})
	if err := p.PaymentsParts().Check(registry(t)); err == nil || !strings.Contains(err.Error(), `no field "total"`) {
		t.Errorf("a missing field: %v", err)
	}
	p = payments.MustNew(payments.Config{Provider: fakepay.Package{}, Site: site, Collections: []*payments.Collection{{Name: "orders", Currency: "EUR", Held: "waiting"}}})
	if err := p.PaymentsParts().Check(registry(t)); err == nil || !strings.Contains(err.Error(), `no option "waiting"`) {
		t.Errorf("a missing status: %v", err)
	}
	p = payments.MustNew(payments.Config{Provider: fakepay.Package{}, Site: site, Collections: []*payments.Collection{{Name: "orders"}}})
	if err := p.PaymentsParts().Check(registry(t)); err == nil || !strings.Contains(err.Error(), "Currency") {
		t.Errorf("no currency: %v", err)
	}
}

// The ledger and the workflow tables are made only for an application with
// payments, and the scheduler gets the payments' tasks only then. The
// migrations are compared, not two databases: on PostgreSQL a test binary
// shares one database, migrated by its first application.
func TestTheTablesComeWithPayments(t *testing.T) {
	names := func(cfg pannier.Config) []string {
		t.Helper()
		cfg.Collections = append(cfg.Collections, ordersCollection())
		list, err := laravel.Migrations(laravel.Options{Packages: []laravel.Package{pannier.MustNew(cfg)}, Env: config.NewEnv(map[string]string{"APP_ENV": "testing"})})
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, m := range list {
			out = append(out, m.Name)
		}
		return out
	}
	without := names(pannier.Config{})
	with := names(pannier.Config{Payments: payments.MustNew(payments.Config{Provider: fakepay.Package{}, Site: site,
		Collections: []*payments.Collection{{Name: "orders", Currency: "EUR"}}})})
	for _, m := range []string{"_create_pannier_payments_table", "_create_pannier_checkouts_table", "_create_workflow_tables"} {
		has := func(list []string) bool {
			return slices.ContainsFunc(list, func(n string) bool { return strings.HasSuffix(n, m) })
		}
		if has(without) || !has(with) {
			t.Errorf("%s: without payments %v, with %v", m, has(without), has(with))
		}
	}
	f := newFixture(t)
	for _, table := range []string{"pannier_payments", "pannier_checkouts", "workflow_runs"} {
		if has, err := lschema.HasTable(f.ctx(), table); err != nil || !has {
			t.Errorf("with payments, %s: %v, %v", table, has, err)
		}
	}
	list := f.client.Command("schedule:list").AssertSuccessful().Stdout
	for _, task := range []string{payments.SweepTask, payments.ReconcileTask, "workflow:recover"} {
		if !strings.Contains(list, task) {
			t.Errorf("schedule:list has no %q:\n%s", task, list)
		}
	}
}

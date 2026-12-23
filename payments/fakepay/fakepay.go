// Package fakepay is a pretend payment provider, so a site takes payments
// with no account anywhere: in development, in tests and in the starters
// (docs/payments.md). It is experimental, as package payments is. It stands where a real provider's servers and
// library would, and behaves as they do on the points that matter to the
// site:
//
//   - the site creates a checkout for an amount, a currency and the record
//     it is for, with the site's mark, and sends the payer to its page; it can expire a
//     checkout nobody has paid, and the page then takes no payment;
//   - a payment is the provider's record, kept in its own table
//     (fakepay_payments), made once per checkout;
//   - the provider tells the site with a webhook: an event, signed with a
//     secret the two share (Signature), sent again and again until the
//     site answers with a success, with the same event ID each time, so
//     the site must take duplicates calmly; after three days it gives up,
//     and the site finds what it missed by listing the payments;
//   - the site can fetch a payment to check it, and refund it with an
//     idempotency key: a payment is refunded once, and asking again, with
//     the key or another, tells how its refund stands.
//
// Its page says it is a demonstration. It asks for no card and moves no
// money: the payer chooses whether the payment succeeds or fails.
//
// Package is both the provider (payments.Provider, for
// payments.Config.Provider) and a Laravel Go package (for
// laravel.Options.Packages), which brings its tables, page, routes,
// webhook job and scheduled task. With a real provider, remove it from
// both.
//
// Besides the provider's six methods, its exported functions (Retrieve,
// Refund, Secret, Signature, VerifyEvent, DeliverPending) stand for the
// provider's own API and servers, for tests: they trust their caller.
package fakepay

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"strconv"
	"strings"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/crypt"
	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/httpclient"
	"go.laravel.com/queue"
	"go.laravel.com/routing"
	"go.laravel.com/schedule"
	"go.laravel.com/schema"
	"go.laravel.com/urls"
	"go.laravel.com/web"

	"github.com/panniercms/pannier/payments"
)

// Package is the pretend provider: payments.Config's Provider, and, for
// laravel.Options.Packages, its tables, its payment page and its routes,
// the job that delivers its webhooks and the task that sends again the
// ones not acknowledged.
type Package struct{}

var _ payments.Provider = Package{}

//go:embed views
var files embed.FS

// Register registers the provider with the application.
func (Package) Register(app *laravel.Registrar) error {
	views, err := fs.Sub(files, "views")
	if err != nil {
		return err
	}
	app.Views("fakepay", views)
	app.Migrations(
		db.Migration{Name: "2026_12_18_000600_create_fakepay_payments_table", Run: createPayments},
		db.Migration{Name: "2026_12_18_000610_create_fakepay_checkouts_table", Run: createCheckouts},
	)
	app.Web(func(route *routing.Router, _ *config.Config) {
		route.Get("/fakepay/checkout", show).Name("fakepay.checkout")
		route.Post("/fakepay/checkout/pay", pay).Name("fakepay.pay")
		route.Post("/fakepay/checkout/decline", decline).Name("fakepay.decline")
	})
	app.Jobs(DeliverWebhook{})
	app.Schedule(func(_ context.Context, s *schedule.Schedule) {
		s.Call("fakepay deliveries", DeliverPending).EveryFiveMinutes().OnOneRunner().WithoutOverlapping()
	})
	return nil
}

// Succeeded is the type of the event the provider sends for a payment.
const Succeeded = payments.PaymentSucceeded

// Captured is the status of a payment whose money is taken.
const Captured = payments.Captured

// SignatureHeader carries an event's signature: "t=<unix time>,v1=<hex>".
const SignatureHeader = "Fakepay-Signature"

// Tolerance is how old a signature may be. Each delivery is signed afresh,
// so an event captured on its way cannot be replayed later.
const Tolerance = 5 * time.Minute

// The provider's own records: in real life they are on its servers.
const (
	table     = "fakepay_payments"
	checkouts = "fakepay_checkouts"
)

func createPayments(ctx context.Context) error {
	return schema.Create(ctx, table, func(t *schema.Blueprint) {
		t.String("id").Primary()
		t.String("event_id").Unique()
		// One payment per checkout: paying the page twice pays once.
		t.String("checkout").Unique()
		// What it is for: the site's mark, collection and record, as a
		// real provider's metadata.
		t.String("site").Default("")
		t.String("collection")
		t.String("record")
		t.String("amount")
		t.String("currency")
		t.String("status")
		t.Text("webhook")
		t.Timestamp("captured_at")
		// Until the site acknowledges the event, the payment is pending
		// delivery, and DeliverPending sends it again.
		t.Timestamp("delivered_at").Nullable()
		t.Integer("attempts").Default(0)
		t.String("refund_id").Nullable()
		t.String("refund_key").Nullable()
		t.Timestamp("refunded_at").Nullable()
		t.Index("delivered_at")
	})
}

func createCheckouts(ctx context.Context) error {
	return schema.Create(ctx, checkouts, func(t *schema.Blueprint) {
		t.String("id").Primary()
		t.String("site").Default("")
		t.String("collection")
		t.String("record")
		t.String("amount")
		t.String("currency")
		t.Text("description")
		t.String("merchant")
		t.Text("webhook")
		t.Text("success")
		t.Text("failure")
		t.Timestamp("expires_at")
		// open, paid or expired.
		t.String("status")
	})
}

// Checkout is a checkout as the provider keeps it.
type Checkout struct {
	ID          string    `db:"id"`
	Site        string    `db:"site"`
	Collection  string    `db:"collection"`
	Record      string    `db:"record"`
	Amount      string    `db:"amount"`
	Currency    string    `db:"currency"`
	Description string    `db:"description"`
	Merchant    string    `db:"merchant"`
	Webhook     string    `db:"webhook"`
	Success     string    `db:"success"`
	Failure     string    `db:"failure"`
	Expires     time.Time `db:"expires_at"`
	// Status is open, paid or expired.
	Status string `db:"status"`
}

// Payment is a payment as the provider keeps it, and as Retrieve and an
// event's data give it.
type Payment struct {
	ID         string    `json:"id" db:"id"`
	Checkout   string    `json:"checkout" db:"checkout"`
	Site       string    `json:"site" db:"site"`
	Collection string    `json:"collection" db:"collection"`
	Record     string    `json:"record" db:"record"`
	Amount     string    `json:"amount" db:"amount"`
	Currency   string    `json:"currency" db:"currency"`
	Status     string    `json:"status" db:"status"`
	CapturedAt time.Time `json:"captured_at" db:"captured_at"`
}

// payment is p as the payments see it.
func (p Payment) payment() payments.Payment {
	return payments.Payment{ID: p.ID, Checkout: p.Checkout, Site: p.Site, Collection: p.Collection, Record: p.Record,
		Amount: p.Amount, Currency: p.Currency, Status: p.Status, CapturedAt: p.CapturedAt}
}

// Event is the webhook's body: what happened, to which payment.
type Event struct {
	// ID is the event's, the same on every delivery of it.
	ID   string  `json:"id"`
	Type string  `json:"type"`
	Data Payment `json:"data"`
}

// NewCheckout creates a checkout and returns its ID and the address of its
// payment page, where the site sends the payer.
func (Package) NewCheckout(ctx context.Context, c payments.Checkout) (id, page string, err error) {
	if c.Amount == "" || c.Currency == "" || c.Site == "" || c.Record == "" || c.Webhook == "" || c.SuccessURL == "" || c.CancelURL == "" || c.Expires.IsZero() {
		return "", "", errors.New("fakepay: a checkout needs an amount, a currency, the site's mark, a record, a webhook, success and cancel addresses and an expiry")
	}
	id = "cs_" + random(12)
	if err := db.Table(checkouts).Insert(ctx, db.Values{
		"id": id, "site": c.Site, "collection": c.Collection, "record": c.Record, "amount": c.Amount, "currency": c.Currency,
		"description": c.Description, "merchant": c.Merchant, "webhook": c.Webhook, "success": c.SuccessURL,
		"failure": c.CancelURL, "expires_at": c.Expires.UTC(), "status": "open",
	}); err != nil {
		return "", "", err
	}
	page, err = urls.Route(ctx, "fakepay.checkout", "id", id)
	return id, page, err
}

// ExpireCheckout closes a checkout that is not paid, as real providers'
// "expire a checkout session" does: its page takes no payment from then
// on. A paid one is payments.ErrCheckoutPaid.
func (Package) ExpireCheckout(ctx context.Context, id string) error {
	return db.Transaction(ctx, func(ctx context.Context) error {
		var status string
		if err := db.Table(checkouts).Select("status").WhereEq("id", id).LockForUpdate().FirstInto(ctx, &status); err != nil {
			return fmt.Errorf("fakepay: no checkout %q: %w", id, err)
		}
		if status == "paid" {
			return payments.ErrCheckoutPaid
		}
		_, err := db.Table(checkouts).WhereEq("id", id).Update(ctx, db.Values{"status": "expired"})
		return err
	})
}

// Payment is the provider's API for one payment, which the site calls to
// check what an event says.
func (Package) Payment(ctx context.Context, id string) (payments.Payment, error) {
	p, err := Retrieve(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return payments.Payment{}, fmt.Errorf("%w: %q", payments.ErrNoPayment, id)
	}
	return p.payment(), err
}

// Retrieve reads one payment as the provider keeps it.
func Retrieve(ctx context.Context, id string) (Payment, error) {
	return db.Table(table).Select(paymentColumns...).WhereEq("id", id).First[Payment](ctx)
}

// Recent lists the payments captured since a time, oldest first, as real
// providers' "list payments" does: the site calls it to find a payment
// whose webhook never reached it.
func (Package) Recent(ctx context.Context, since time.Time) ([]payments.Payment, error) {
	var rows []Payment
	if err := db.Table(table).Select(paymentColumns...).WhereEq("status", Captured).Where("captured_at", ">=", since.UTC()).
		OrderBy("captured_at").GetInto(ctx, &rows); err != nil {
		return nil, err
	}
	out := make([]payments.Payment, len(rows))
	for i, p := range rows {
		out[i] = p.payment()
	}
	return out, nil
}

var paymentColumns = []string{"id", "checkout", "site", "collection", "record", "amount", "currency", "status", "captured_at"}

// ErrNoPayment is Refund's answer for a payment the provider does not have.
var ErrNoPayment = payments.ErrNoPayment

// Refund refunds a payment in full (payments.Provider).
func (Package) Refund(ctx context.Context, paymentID, amount, key string) (payments.Refund, error) {
	return Refund(ctx, paymentID, amount, key)
}

// Refund refunds a payment in full, once (payments.Provider's Refund): it
// looks the payment's refund up first, and returns it as it stands,
// whether made with key or another way (another key); only a payment with
// none is refunded, with key. Its refunds succeed at once; a real
// provider may say "pending" first, and "failed" later.
func Refund(ctx context.Context, paymentID, amount, key string) (payments.Refund, error) {
	if key == "" {
		return payments.Refund{}, errors.New("fakepay: a refund needs an idempotency key")
	}
	return db.TransactionValue(ctx, func(ctx context.Context) (payments.Refund, error) {
		var p struct {
			Amount    string  `db:"amount"`
			RefundID  *string `db:"refund_id"`
			RefundKey *string `db:"refund_key"`
		}
		err := db.Table(table).Select("amount", "refund_id", "refund_key").WhereEq("id", paymentID).LockForUpdate().FirstInto(ctx, &p)
		if errors.Is(err, sql.ErrNoRows) {
			return payments.Refund{}, fmt.Errorf("%w: %q", ErrNoPayment, paymentID)
		} else if err != nil {
			return payments.Refund{}, err
		}
		switch {
		case p.RefundID != nil:
			// Looked up, with this key or another: the payment's refund.
			return payments.Refund{ID: *p.RefundID, Status: payments.RefundSucceeded}, nil
		case amount != p.Amount:
			return payments.Refund{}, fmt.Errorf("fakepay: refund %s of a payment of %s: only whole refunds", amount, p.Amount)
		}
		sum := sha256.Sum256([]byte(key))
		id := "fr_" + hex.EncodeToString(sum[:8])
		_, err = db.Table(table).WhereEq("id", paymentID).Update(ctx, db.Values{"refund_id": id, "refund_key": key, "refunded_at": date.Now(ctx).UTC()})
		return payments.Refund{ID: id, Status: payments.RefundSucceeded}, err
	})
}

// Secret is the webhook's signing secret, which the provider and the site
// share. A real provider shows it in its dashboard, and the site keeps it
// in .env; the pretend one derives it from the application's key.
func Secret(ctx context.Context) ([]byte, error) {
	e, err := crypt.From(ctx)
	if err != nil {
		return nil, err
	}
	m := hmac.New(sha256.New, e.Keys()[0])
	m.Write([]byte("fakepay webhook secret"))
	return m.Sum(nil), nil
}

// Signature signs an event's body at a time, as the provider does on each
// delivery.
func Signature(secret, body []byte, at time.Time) string {
	t := strconv.FormatInt(at.Unix(), 10)
	return "t=" + t + ",v1=" + hex.EncodeToString(mac(secret, t, body))
}

func mac(secret []byte, t string, body []byte) []byte {
	m := hmac.New(sha256.New, secret)
	m.Write([]byte(t + "."))
	m.Write(body)
	return m.Sum(nil)
}

// ErrSignature is VerifyWebhook's answer for a body the provider did not
// sign, or signed too long ago.
var ErrSignature = errors.New("fakepay: the event's signature is not valid")

// VerifyWebhook checks an event's signature on the raw body and reads it:
// the site's first step with a webhook. Only then is the body the
// provider's.
func (Package) VerifyWebhook(r *http.Request) (payments.Event, error) {
	body, err := io.ReadAll(r.Body)
	if err != nil {
		return payments.Event{}, err
	}
	e, err := VerifyEvent(r.Context(), body, r.Header.Get(SignatureHeader))
	if err != nil {
		return payments.Event{}, err
	}
	return payments.Event{ID: e.ID, Type: e.Type, Payment: e.Data.payment()}, nil
}

// VerifyEvent checks an event's signature and reads it.
func VerifyEvent(ctx context.Context, body []byte, signature string) (Event, error) {
	secret, err := Secret(ctx)
	if err != nil {
		return Event{}, err
	}
	var t, v1 string
	for part := range strings.SplitSeq(signature, ",") {
		k, v, _ := strings.Cut(strings.TrimSpace(part), "=")
		switch k {
		case "t":
			t = v
		case "v1":
			v1 = v
		}
	}
	at, err := strconv.ParseInt(t, 10, 64)
	given, err2 := hex.DecodeString(v1)
	if err != nil || err2 != nil || !hmac.Equal(given, mac(secret, t, body)) {
		return Event{}, ErrSignature
	}
	if age := date.Now(ctx).Sub(time.Unix(at, 0)); age > Tolerance || age < -Tolerance {
		return Event{}, ErrSignature
	}
	var e Event
	if err := json.Unmarshal(body, &e); err != nil || e.ID == "" || e.Data.ID == "" {
		return Event{}, ErrSignature
	}
	return e, nil
}

// Page is the payment page's data.
type Page struct {
	Checkout
	// Closed says the page no longer takes the payment: its time has run
	// out, or the site expired it.
	Closed bool
}

// Price writes the amount with its currency: "£145", "€92.50", or
// "145.00 CHF" for a currency without a sign here.
func (p Page) Price() string {
	whole, cents, _ := strings.Cut(p.Amount, ".")
	n := whole
	if strings.Trim(cents, "0") != "" {
		n += "." + cents
	}
	switch strings.ToUpper(p.Currency) {
	case "GBP":
		return "£" + n
	case "EUR":
		return "€" + n
	case "USD":
		return "$" + n
	}
	return n + " " + p.Currency
}

// open reads a checkout and whether it still takes a payment.
func open(ctx context.Context, id string) (Page, bool) {
	if id == "" {
		return Page{}, false
	}
	c, err := db.Table(checkouts).WhereEq("id", id).First[Checkout](ctx)
	if err != nil {
		return Page{}, false
	}
	return Page{Checkout: c, Closed: c.Status != "open" || !date.Now(ctx).Before(c.Expires)}, true
}

// show is the payment page, GET /fakepay/checkout?id=….
func show(r *web.Request) *web.Response {
	p, ok := open(r, r.URL.Query().Get("id"))
	if !ok {
		return web.Abort(http.StatusNotFound)
	}
	status := http.StatusOK
	if p.Closed {
		status = http.StatusGone
	}
	return web.View("fakepay::checkout", p).WithStatus(status).
		WithHeader("Cache-Control", "no-store").WithHeader("Referrer-Policy", "no-referrer")
}

// pay takes the payment, POST /fakepay/checkout/pay, and returns the payer
// to the site. The checkout is locked while it is paid, so it is paid once
// and not after it was expired; the payment and its pending event are one
// row, written before anything is sent, so the event goes until the site
// acknowledges it, whatever fails on the way.
func pay(r *web.Request) *web.Response {
	id := r.FormValue("id")
	paid, err := db.TransactionValue(r, func(ctx context.Context) (string, error) {
		var c Checkout
		if err := db.Table(checkouts).WhereEq("id", id).LockForUpdate().FirstInto(ctx, &c); err != nil {
			return "", err
		}
		if c.Status != "open" || !date.Now(ctx).Before(c.Expires) {
			return "", nil
		}
		payment := "fp_" + random(8)
		if err := db.Table(table).Insert(ctx, db.Values{
			"id": payment, "event_id": "evt_" + random(8), "checkout": c.ID, "site": c.Site, "collection": c.Collection, "record": c.Record,
			"amount": c.Amount, "currency": c.Currency, "status": Captured, "webhook": c.Webhook,
			"captured_at": date.Now(ctx).UTC().Truncate(time.Second),
		}); err != nil {
			return "", err
		}
		_, err := db.Table(checkouts).WhereEq("id", c.ID).Update(ctx, db.Values{"status": "paid"})
		return payment, err
	})
	p, ok := open(r, id)
	switch {
	case !ok:
		return web.Abort(http.StatusNotFound)
	case err != nil:
		return web.Fail(err)
	case paid == "":
		// Closed meanwhile: nothing is taken.
		return web.Redirect(p.Failure).WithStatus(http.StatusSeeOther)
	}
	// Sent at once; if the queue fails now, DeliverPending sends it.
	if _, err := queue.Dispatch(r, DeliverWebhook{Payment: paid}); err != nil {
		r.Report(err)
	}
	return web.Redirect(p.Success).WithStatus(http.StatusSeeOther)
}

// decline fails the payment, POST /fakepay/checkout/decline, as a card a
// bank refuses: nothing is taken, and the payer returns to the site.
func decline(r *web.Request) *web.Response {
	p, ok := open(r, r.FormValue("id"))
	if !ok {
		return web.Abort(http.StatusNotFound)
	}
	return web.Redirect(p.Failure).WithStatus(http.StatusSeeOther)
}

// DeliverWebhook sends one payment's event to the site's webhook, signed
// at the moment it is sent. It records the delivery once the site answers
// with a success.
type DeliverWebhook struct {
	Payment string `json:"payment"`
}

// JobName names the job in Settings → Jobs.
func (DeliverWebhook) JobName() string { return "fakepay.webhook" }

// JobOptions tries a delivery three times, a little apart; after that,
// DeliverPending sends it again each few minutes.
func (DeliverWebhook) JobOptions() queue.Options {
	return queue.Options{Tries: 3, Backoff: []time.Duration{10 * time.Second, time.Minute}}
}

// Handle posts the event.
func (j DeliverWebhook) Handle(ctx context.Context) error {
	var row struct {
		EventID   string     `db:"event_id"`
		Webhook   string     `db:"webhook"`
		Delivered *time.Time `db:"delivered_at"`
	}
	if err := db.Table(table).Select("event_id", "webhook", "delivered_at").WhereEq("id", j.Payment).FirstInto(ctx, &row); err != nil {
		return queue.Fail(err)
	}
	if row.Delivered != nil {
		return nil
	}
	p, err := Retrieve(ctx, j.Payment)
	if err != nil {
		return err
	}
	body, err := json.Marshal(Event{ID: row.EventID, Type: Succeeded, Data: p})
	if err != nil {
		return err
	}
	secret, err := Secret(ctx)
	if err != nil {
		return err
	}
	if _, err := db.Table(table).WhereEq("id", j.Payment).Increment(ctx, "attempts", 1); err != nil {
		return err
	}
	if _, err := httpclient.EnsureSuccessful().Header(SignatureHeader, Signature(secret, body, date.Now(ctx))).
		Body(body, "application/json").Post(ctx, row.Webhook); err != nil {
		return err
	}
	_, err = db.Table(table).WhereEq("id", j.Payment).WhereNull("delivered_at").Update(ctx, db.Values{"delivered_at": date.Now(ctx).UTC()})
	return err
}

// GiveUpAfter is how long the provider keeps sending an event the site
// does not acknowledge.
const GiveUpAfter = 72 * time.Hour

// DeliverPending sends again the events the site has not acknowledged, as
// providers do for days: a delivery whose job failed, was never queued, or
// was cancelled in Settings → Jobs. Its scheduled task runs it every five
// minutes. A duplicate is harmless: the site records a payment once.
func DeliverPending(ctx context.Context) error {
	now := date.Now(ctx).UTC()
	ids, err := db.Table(table).WhereNull("delivered_at").
		Where("captured_at", "<", now.Add(-time.Minute)).Where("captured_at", ">", now.Add(-GiveUpAfter)).
		OrderBy("captured_at").Pluck[string](ctx, "id")
	if err != nil {
		return err
	}
	var errs []error
	for _, id := range ids {
		if _, err := queue.Dispatch(ctx, DeliverWebhook{Payment: id}); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

func random(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

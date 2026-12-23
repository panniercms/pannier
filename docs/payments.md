# Payments

`github.com/panniercms/pannier/payments` takes one-off payments for records, such as a
booking's deposit, a ticket or an order, through your payment provider, and refunds them in
full ([ADR 0050](adr/0050-applications.md#note-2026-12-18-the-payment-machinery-moves-into-pannier)).
It keeps the bookkeeping around the provider. That bookkeeping is where a site loses a
payer's money or tells them the wrong thing: a webhook that comes twice, or late, or
never; a refund that succeeds while the site's transaction rolls back; a payment page left
open while the record changed. Because the package is part of Pannier, an upgrade reaches
the fixes.

**It is experimental.** Its names, `payments.Provider` above all, may change in any minor
release, after 1.0 too, until the CHANGELOG says otherwise
([ADR 0056](adr/0056-what-1-0-promises.md)). The records it writes stay readable.

**What it does not do.** Pannier takes no money, stores no card data and ships no real
provider: your site talks to your provider through an adapter of six methods
([below](#the-provider)), over the provider's own library, which stays your site's
dependency. The guide says precisely what an adapter must do; a full Stripe example will
follow once it has run against a Stripe test account.

**Limits in 0.4.** One-off payments and full refunds only: not subscriptions, partial
refunds, disputes or payouts. Amounts in currencies with two decimals. A payable collection
cannot have drafts (Pannier refuses it at start-up): settlement locks the working copy, and a
draft's price could be paid for another. Only payments the site took itself are refunded
from the site: a payment imported or seeded onto a record, which the ledger never recorded,
is refunded at the provider.

## What happens to a payment

1. **A record is created held.** A hook gives it its hold's end (`hold_expires_at`,
   `HoldFor` ahead, 30 minutes by default), and starts its **hold's process** (a Laravel Go
   workflow, `pannier.payments.hold`) once the write commits; none starts for a write that
   rolls back.
2. **The payer pays.** `OpenCheckout` asks the provider for a payment page for the record's
   amount due, at the **revision** the payer's page showed, with the site's mark
   (`Config.Site`) and the record in the provider's metadata, and returns the page's
   address. It records the checkout with that revision under the record's row lock, and only
   while the record is still at it: a record changed meanwhile has the new page expired at
   the provider, and the payer is sent nowhere. When the record's revision changes, or it is
   held no more, its open checkouts are expired at the provider.
3. **The provider's webhook** (`POST /webhooks/payments`, a bare route: no session, no CSRF
   token) believes nothing until it has checked it: the provider's signature on the raw
   body, then the payment itself, fetched from the provider and compared with what the event
   says. Then **only this site's payments** count:
   - a payment without the site's mark is another site's, or another integration's on the
     same provider account: acknowledged and ignored, never recorded, never refunded;
   - one with the mark, captured, on a checkout the site recorded for that collection and
     record, is **recorded once**, by the provider's payment ID, in `pannier_payments`,
     under the record's row lock, before anything is decided;
   - one whose amount or currency is malformed ([formats](#the-provider)) is answered 400
     and not recorded, so the provider sends it again; its checkout is marked paid
     meanwhile;
   - one with the mark that matches no checkout the site recorded is kept aside as
     **unmatched** ([below](#a-payment-left-for-a-person)): neither accepted nor refunded.
4. **Settle decides**, in one transaction that holds the record's row lock, from what is
   recorded:
   - a payment captured **before the hold's end**, on a checkout recorded for the record **at
     its revision now**, for the **amount due** in the collection's currency, **confirms** the
     record, if your `Check` and the collection's rules allow it;
   - any other payment is **refunded**: taken after the hold, for a record as it was before a
     change, for another amount, or one the record can no longer take (the hold then ends,
     and the note says why);
   - a payment the record already has is its own: a replayed step or webhook never refunds
     it;
   - a hold that has ended, `Grace` (two minutes) after its end, or that the payer gave up
     (`GiveUp`, at the revision their page showed, rechecked under the lock), is
     **released**. A payment taken after the hold's end and delivered during
     the grace is refunded without ending the hold, so one taken in time and delivered later
     still confirms. The deadline is the provider's capture time, never when a worker gets
     to it.
5. **A refund is a decision first.** Its idempotency key (`RefundKey(paymentID)`, one per
   payment) and reason are written on the payment's row in the transaction that decides;
   the provider is asked only once that commits, and its answer is written on the payment
   and on the record (its refund reference) in one transaction under the record's lock. A
   payment with a refund decided is never accepted afterwards. A refund recorded succeeded,
   or failed by the provider's word, stays so: a late or stale answer changes only a refund
   not finished.

**Who settles.** The hold's process waits for a payment, the payer giving up, or the hold's
end, and settles each time. With no process to tell (cancelled in Settings → Jobs, or
finished), the webhook and `GiveUp` settle the record themselves. Every minute **the sweep**
(`Sweep`) settles any payment recorded and left undecided and any hold well past its end,
asks the provider again, with the same key, about every refund not finished (decided, or
pending), and writes on a record any refund its payment has and it lacks. Every hour
**reconciliation** (`Reconcile`) lists the provider's payments of the last week and records
any the site never heard of, for webhooks the provider stopped retrying, by the webhook's
rules (only the site's mark; unmatched kept aside). Each gives the same answer whoever calls
it and how often.

Every change to a record is written through Pannier's store as the system **Payments** (in
a hold's process, **Payments (process)**) or **Holds sweep**, so the collection's
permissions, validation, rules and history apply, and each release or refund carries a note
saying why.

## Enabling it

Give Pannier a `payments.Config`: your provider and the collections whose records are paid
for.

```go
import (
	"github.com/panniercms/pannier/payments"
	"github.com/panniercms/pannier/payments/fakepay"
)

var Orders = &payments.Collection{
	Name:      "orders",
	AmountDue: "total",
	Paid:      "paid",
	Reference: "number",
	Currency:  "EUR",
}

var Pannier = pannier.MustNew(pannier.Config{
	Collections: []*schema.Collection{orders /* … */},
	Payments: payments.MustNew(payments.Config{
		Provider:    fakepay.Package{}, // or your adapter
		Site:        "shop.example.com",
		Collections: []*payments.Collection{Orders},
	}),
})
```

`Site` is required: it marks the site's checkouts at the provider, in their metadata, so
payments of other sites or tools on the same provider account are ignored. Use the site's
domain, and keep it once payments are taken.

With `Config.Payments` set, Pannier

- creates the ledger, `pannier_payments` and `pannier_checkouts`, and Laravel Go's workflow
  tables in its migrations (`go run . migrate`); an application without payments has none
  of them;
- registers the hold's workflow, and adds its hooks on each payable collection after your
  own hooks;
- routes the webhook at `Config.WebhookPath` (default `/webhooks/payments`, named
  `pannier.payments.webhook`);
- schedules `workflow:recover` every minute, `workflow:prune` daily, the sweep every minute
  (`pannier payments sweep`) and reconciliation hourly (`pannier payments reconciled`). Do
  not schedule `workflow:recover` or `workflow:prune` again.

**Run three processes**: the server, `go run . queue:work` (the queue must be one that can
delay jobs, such as `QUEUE_CONNECTION=database`; the hold's process waits on it) and
`go run . schedule:work` (or `schedule:run` from cron every minute). Give them a shared
cache (`CACHE_STORE=database`) so the scheduler's tasks run once. With
`QUEUE_CONNECTION=sync` a hold moves on only when `workflow:recover` wakes it.

For development and tests, `payments/fakepay` is a pretend provider: list
`fakepay.Package{}` both as the `Provider` and in `laravel.Options.Packages`, which brings
its tables, its payment page (it asks for no card, and says it is a demonstration), its
routes, the job that delivers its webhooks and the task that sends them again for three
days, as real providers do. With a real provider, remove it from both.

## The collection

A payable collection's records carry these fields; `payments.Collection` names them (the
defaults in brackets). Each must exist; mark them `schema.Private` and `schema.SetByCode`
so only code writes them and only roles that may see private details read them.

| Field | Kind | What |
| --- | --- | --- |
| `Status` [status] | select | with the options `Held`, `Confirmed` and `Released` [held, confirmed, released] |
| `HoldExpires` [hold_expires_at] | date and time | the hold's end, set when a record is created held, cleared when it is confirmed |
| `Revision` [revision] | integer | your code counts it up whenever what is paid for changes |
| `AmountDue` [amount_due] | decimal | what a payment must be, frozen when the record is made |
| `Paid` [amount_paid] | decimal | the accepted payment's amount |
| `PaymentRef`, `RefundRef` [payment_ref, refund_ref] | text | the provider's references of the record's own payment and, once done, its refund |

Pannier refuses at start-up a payable collection with drafts, three statuses that are not
all different, or one field named for two of these.

`Reference` (optional) is a field that names a record for people, which the hold's runs carry
in Settings → Jobs. `Currency` is required. `HoldFor` may be changed from the environment
before the server starts serving. `GaveUpNote` and `RefusedNote` change the notes for a hold
given up and for a confirmation refused.

`Check` (optional) runs before a payment is accepted, under the record's lock, with the
record as it is: return `store.Invalid(field, message)` to refuse, and the payment is
refunded and the hold released with the message in the note; any other error stops the
settlement, to be tried again. The collection's own rules run on the confirmation too, and
their refusal is treated the same, so a rule such as "no two stays in a room" can refuse a
payment made while another booking took the room.

Your site keeps what is its own: how the amount due is worked out, the revision (a
`BeforeWrite` hook that counts it up from `e.Previous`), a rule that only code moves a hold
(see Fernhallow's `holds belong to payments`), the pages and the emails.

### Your code's calls

| Call | What |
| --- | --- |
| `c.OpenCheckout(ctx, id, revision, payments.Checkout{Description, Merchant, SuccessURL, CancelURL})` | a payment page for a held record at the revision the payer's page showed, or `ErrNotPayable` (not held, the hold over, changed since, or `State.Unresolved()`), checked again under the record's lock once the provider has made the page, which is then expired if refused. Bind the payer's page and its return address to that revision too, as Fernhallow's signed links do |
| `c.GiveUp(ctx, id, revision)` | the payer gives the hold up, at the revision their page showed; a record changed since stays held |
| `c.State(ctx, record)` | what a page says, from one snapshot: `Undecided`, `Refund` (`Refunding`, `Unrefundable`, `Refunded`), `LatestRefunded`, `OwnRefund`, `Unheard` (a payment may have been taken that has not reached the site: say "nothing was taken" only without it), `Unresolved()` (a payment not settled, a refund not done, or a page known to be paid whose payment is not recorded: do not ask the payer to pay again) |
| `c.RefundPayment(ctx, record, note)` | refund the record's own payment, for an action such as Refund deposit; call it in the action's transaction. It locks the record and refuses (`ErrNotItsPayment`) unless the ledger has the payment as this record's, accepted, for its `Paid` amount in the collection's currency. A payment the ledger never recorded (a seed's, an import's) is refused too: refund it at the provider. Fernhallow turns this into a message on the action |
| `payments.RefundDecided(ctx, paymentID)` | whether a refund is decided, so the action is offered no more |
| `c.Settle(ctx, id)`, `payments.Sweep`, `payments.Reconcile` | what the process and the scheduler call; safe to call at any time, from what is recorded |
| `c.RecordCheckout(ctx, checkoutID, record, amount)` | trusted and low-level: records that the site opened a checkout, checking nothing. For tests, and an application that opens checkouts itself |

### A payment left for a person

A payment with the site's mark that matches no checkout the site recorded for its record
(a page made by hand in the provider's dashboard with the site's metadata, or a checkout
whose recording failed after the provider made it) is neither accepted nor refunded. It is
logged as an error ("a payment with this site's mark matches no checkout the site
recorded"), with its provider ID, and kept in `pannier_payments` with the outcome
`unmatched`:

```sql
SELECT id, collection, record_id, amount, currency, received_at FROM pannier_payments WHERE outcome = 'unmatched';
```

Look at it in the provider's dashboard, and refund it there if it is not owed. If its page
was one of the site's checkouts (reported for another record), that checkout is marked paid:
its record takes no other payment, and its page says a payment may have been taken.

## The provider

```go
type Provider interface {
	NewCheckout(ctx context.Context, c Checkout) (id, url string, err error)
	ExpireCheckout(ctx context.Context, id string) error
	Payment(ctx context.Context, id string) (Payment, error)
	Recent(ctx context.Context, since time.Time) ([]Payment, error)
	Refund(ctx context.Context, paymentID, amount, key string) (Refund, error)
	VerifyWebhook(r *http.Request) (Event, error)
}
```

**Formats.** Amounts are decimal strings in the currency's main unit with two decimals:
digits, a point and two digits, `"145.00"` (not `"145"`, `"145.0"`, `"+145.00"` or
`"0145.00"`). Currencies are ISO 4217 codes in capitals, `"GBP"`. IDs are at most 191
bytes. A payment reported in another format is **not recorded**: the webhook answers 400 and
reconciliation returns an error, so the provider's next delivery, or the next hour's
reconciliation, records it once the adapter is fixed. Meanwhile its checkout, if the site's,
is marked paid, so its record takes no other payment and its page never says nothing was
taken. Convert to and from the provider's smallest unit in the adapter.

### What an adapter must do

Pannier ships no real adapter in 0.4. Write yours over your provider's own library, in your
site's code, and keep its keys in `.env`, read through Laravel Go's configuration
(`laravel.Options.Configure`) rather than `os.Getenv` at package level. Whatever the
provider, an adapter must:

1. **Set and return the site's mark.** `NewCheckout` writes the checkout's `Site`,
   `Collection` and `Record` into the provider's metadata of the payment page *and* of the
   payment it makes, and `Payment`, `Recent` and `VerifyWebhook` read them back from the
   provider's own record, so a payment without the site's mark is ignored. Return the page's
   ID as the provider will report it on the payment (`Payment.Checkout`); Pannier matches
   payments to the checkouts it recorded by that ID. `NewCheckout` should make the page stop
   taking payments at `Checkout.Expires`, or as soon as the provider allows after it;
   `ExpireCheckout` closes a page and returns `ErrCheckoutPaid` for one already paid.
2. **Report a payment captured only with a verified time of success.** `Status` is
   `Captured` only once the money is taken, and `CapturedAt` is when the payment
   succeeded, from one field of the provider's own record, taken **the same way** in
   `Payment` (which the webhook uses) and in `Recent` (which reconciliation uses), so both
   decide a payment alike. Not when the payment was begun, not when a webhook arrived, and
   not a time the provider fills in later (such as when funds are booked to a balance), which
   can fall after the hold for a payment made in time. With no such time yet, the payment is
   not captured; Pannier answers its webhook 400 and the provider sends it again. Offer only
   payment methods whose success the provider reports at once (cards), or a payment begun in
   time can succeed after the hold, and is refunded. `Payment` returns `ErrNoPayment` for a
   payment the provider does not have. `Recent` lists payments that succeeded since a time,
   however long ago their page was made.
3. **Look refunds up before making one.** `Refund` first lists the payment's refunds at the
   provider: the one made with `key` (write `key` into the refund's metadata as well as
   using it as the idempotency key, since providers forget idempotency keys after a while),
   and any made another way, such as in the provider's dashboard. Only when none covers the
   payment does it create one. Do not rely on the provider replaying its first answer to an
   idempotency key: that answer can be "pending" long after the refund succeeded.
4. **Treat a refund as done when succeeded refunds cover the payment.** Add up the payment's
   refunds that **succeeded**, whatever order the provider lists them in (newest first,
   oldest first, paged): when they cover the whole amount, the refund is `RefundSucceeded`,
   even if the keyed attempt failed. If succeeded and pending refunds together cover it, it
   is `RefundPending`. Report `RefundFailed` only when no succeeded or pending refunds could
   cover it, **never** beside a success. "Refunded already" with no refund found is
   `ErrRefunded`, which Pannier keeps unresolved and asks about again. `ErrNoPayment` for a
   payment the provider does not have.

   Return a **stable, non-empty** `Refund.ID` with `RefundSucceeded` and `RefundPending`:
   the keyed refund's ID when it is the one that covers the payment, otherwise the ID of
   the refund that completes the coverage, the same one every time you are asked (such as
   the earliest succeeded refund in the order the provider created them). Pannier records
   it on the record and the payment; a success without an ID is not recorded, and is asked
   about again. If succeeded refunds cover only **part** of the payment and nothing is
   pending (someone refunded part of it in the dashboard), report `RefundFailed` and create
   nothing: Pannier refunds whole payments only, and a person settles the rest.
   `RefundFailed` is final: Pannier stops asking, keeps the refund decided, shows it as
   unrefundable, and logs it for a person, who refunds in the provider's dashboard.
5. **Verify webhooks.** `VerifyWebhook` checks the provider's signature on the raw body
   (at most 64 KiB), that the event is recent (the provider's tolerance), and that it is
   of the **exact** API version your adapter was written for, compared in full, not by a
   prefix or release family the provider's library may accept. Return any error for a
   request that fails these: Pannier answers 400 and records nothing. Return an `Event` of
   type `PaymentSucceeded` for a captured payment, and any other type for events to
   acknowledge and ignore. Fill the event's `Payment` from the event itself, with its `ID`,
   `Site`, `Checkout`, `Collection`, `Record`, `Amount` and `Currency`. Pannier then fetches
   the payment with `Payment` and believes it only if the provider's own record is
   `Captured` and every one of those fields is the same as the event's; otherwise it answers
   400 and records nothing.

Pannier also asks again about a pending refund until the provider says how it ended, and
records refunds by what it has recorded, never by a stale answer. A refund that fails days
after it succeeded is not modelled: watch for it in your provider's dashboard, or add a
route of your own for the provider's refund-failed event. A payment taken after the hold's
end is refunded in full, but most providers keep their fee.

### Before taking money

A full Stripe example will follow in this guide once it has run against a Stripe test
account. Until then, whatever your provider, check at least this in its test mode, with test
keys and a test webhook endpoint at the API version your adapter speaks:

1. A payment confirms the record; the record's payment reference is the provider's payment
   ID, and the time Pannier recorded (`pannier_payments.received_at`) is when it succeeded.
2. A payment that needs the payer to confirm it (such as 3-D Secure), completed slowly near
   the hold's end: paid before the end confirms, after it is refunded. Check the time the
   webhook path and `Reconcile` record is the same.
3. A declined payment takes nothing, and the record stays held.
4. Changing the record while its payment page is open expires the page; paying it anyway
   (from a second tab, before it closed) is refunded.
5. The same event delivered twice (resend it from the provider's dashboard) records one
   payment.
6. Refund deposit refunds once; running the sweep again, and again after the provider has
   forgotten the idempotency key, finds the same refund and makes no second one.
7. A refund made in the provider's dashboard is found, not repeated, and recorded on the
   record; with a failed keyed attempt beside a later successful one, the refund is done.
8. A payment page made without the site's mark, on the same account, is ignored.
9. With the webhook endpoint disabled, a payment is recorded by `Reconcile` within the hour.
10. An event of another API version is refused (400), and an unsigned one too.

## Testing

With `fakepay`, a test can make the provider take a payment at a chosen time and deliver its
event late, twice or not at all: insert it into `fakepay_payments` (with the site's mark in
`site`) after recording a checkout with `c.RecordCheckout`, then post its event signed with
`fakepay.Signature`. `client.Travel` past the hold and `workflow:recover` release it.
fakepay delivers its webhooks over HTTP to `APP_URL`: install Laravel Go's HTTP fake with
`httpclienttest.New(client).PreventStrayRequests()`, and give it a pattern for the webhook
that a test wants delivered, so nothing leaves the test. See `payments/payments_test.go` and
Fernhallow's `tests/feature/payments_test.go`.

## Mail about a record that can change

A job that emails someone about a record can be tried again, and the record can change
meanwhile. `pannier.SendMailOnce` keeps each email with whom it is for and what it was made
from (its basis, such as the record's revision), and sends a kept one again, with the same
ID (which mailers such as Resend use as an idempotency key), only while both still match;
otherwise a new email replaces it. `pannier.GiveUpMail` and `pannier.GiveUpMailAbout` give
up a kept email that is no longer wanted.

One run at a time hands a delivery to the mailer. Once the email is made, the run **claims**
the row in one transaction, taking it only as it read it: a second run of the job, or giving
the email up, meanwhile makes it return an error, to be tried again. Giving an email up while
a run makes its replacement wins: the replacement is not claimed or sent. A later, fresh
request may replace a delivery given up, so `Check` (optional) is where the job says whether
the email is still wanted: it runs in the claiming transaction, after the row is claimed and
before the email goes, for the first email, a retry and a replacement alike, and an error
from it claims and sends nothing. Read the record again there, compare what the email was
made for, and lock the record's row if a change to it should wait for the claim, as
Fernhallow's guest emails do.

The claim lasts ten minutes from the claiming write, however long making the email took,
and the mailer is given what is left of it, less a minute: two runs never hand the same
email to the mailer at once. A run that stopped while sending leaves a claim that runs out,
and the next sends the same email with the same ID; a mailer that does not honour that ID,
or ignores its context's end, may then deliver it twice. The email goes to the delivery's
address alone: a mailable that names recipients of its own (To, Cc or Bcc) is refused. The
basis should cover everything the email says that can change, such as the amounts paid and
refunded, not only the revision. It needs no payments:

```go
went, err := pannier.SendMailOnce(ctx, pannier.MailDelivery{
	Key:   bookingID + ".confirmation",
	About: bookingID,
	To:    mail.Addr(email, name),
	Basis: fmt.Sprintf("revision %d", revision),
	Make:  func() (mail.Mailable, error) { return NewConfirmation(booking), nil },
	// Still confirmed, for the same guest and revision, when it is claimed.
	Check: func(ctx context.Context) error { return stillConfirmed(ctx, bookingID, email, revision) },
})
```

A `GiveUpMail` while a run holds the claim returns an error (its job tries again, and then
finds the email sent or given back); `GiveUpMailAbout` gives up those it can and returns an
error if any is being sent.

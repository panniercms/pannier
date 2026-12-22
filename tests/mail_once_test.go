package tests

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/db"
	"go.laravel.com/laraveltest"
	"go.laravel.com/mail"
	"go.laravel.com/mailtest"

	"github.com/panniercms/pannier"
	"github.com/panniercms/pannier/internal/testkit"
)

// note is an email about a record, for SendMailOnce's tests.
type note struct{ Says string }

func (n note) Build(ctx context.Context) mail.Message {
	return mail.Message{Subject: "A note", Text: n.Says}
}

// keepUnsent puts an email back as kept and not sent, as if its job had
// stopped after the mailer failed.
func keepUnsent(t *testing.T, client *laraveltest.Client, e *mail.Email) {
	t.Helper()
	kept, err := json.Marshal(e)
	if err != nil {
		t.Fatal(err)
	}
	if n, err := db.Table("pannier_mail_deliveries").WhereEq("id", e.ID).Update(client.Context(), db.Values{"sent_at": nil, "email": string(kept)}); err != nil || n != 1 {
		t.Fatalf("keeping email %s: %d rows, %v", e.ID, n, err)
	}
}

// delivery is how a delivery stands: its ID, whether its words are kept,
// and whether it was given up.
func delivery(t *testing.T, client *laraveltest.Client, key string) (id string, kept, givenUp bool) {
	t.Helper()
	var row struct {
		ID      string     `db:"id"`
		Email   *string    `db:"email"`
		GivenUp *time.Time `db:"suppressed_at"`
	}
	if err := db.Table("pannier_mail_deliveries").Select("id", "email", "suppressed_at").WhereEq("key", key).FirstInto(client.Context(), &row); err != nil {
		t.Fatalf("delivery %s: %v", key, err)
	}
	return row.ID, row.Email != nil, row.GivenUp != nil
}

// An email is sent once; a retry of a kept one sends the very same email
// while it is for the same address and basis, and a new one, with an ID of
// its own, once either changed; a delivery given up drops its words.
func TestMailIsSentOnceToWhomItIsMeant(t *testing.T) {
	client := newClient(t)
	ctx := client.Context()
	sent := mailtest.New(client)
	made := 0
	d := pannier.MailDelivery{Key: "rec-1.confirmation", About: "rec-1", To: mail.Addr("Ada@Example.com", "Ada"), Basis: "revision 1",
		Make: func() (mail.Mailable, error) { made++; return note{Says: "Hello"}, nil }}

	if went, err := pannier.SendMailOnce(ctx, d); err != nil || !went {
		t.Fatalf("the first send: %v, %v", went, err)
	}
	if went, err := pannier.SendMailOnce(ctx, d); err != nil || went {
		t.Fatalf("again once sent: %v, %v; want nothing sent", went, err)
	}
	first := sent.Emails()[0]
	if _, kept, _ := delivery(t, client, d.Key); kept {
		t.Error("a sent email's words are kept")
	}

	// Kept unsent, same address (in another case) and basis: the same email.
	keepUnsent(t, client, first)
	d.To = mail.Addr("ada@example.com", "Ada")
	if went, err := pannier.SendMailOnce(ctx, d); err != nil || !went || made != 1 {
		t.Fatalf("the retry: %v, %v, made %d times", went, err, made)
	}
	if again := sent.Emails()[1]; again.ID != first.ID {
		t.Errorf("the retry has ID %s; want the kept %s", again.ID, first.ID)
	}

	// Kept unsent, and the address corrected since: a new email goes to
	// the new address only.
	keepUnsent(t, client, first)
	d.To = mail.Addr("ada.lovelace@example.org", "Ada")
	if went, err := pannier.SendMailOnce(ctx, d); err != nil || !went || made != 2 {
		t.Fatalf("after the address changed: %v, %v, made %d times", went, err, made)
	}
	third := sent.Emails()[2]
	if third.ID == first.ID || !third.HasTo("ada.lovelace@example.org") || third.HasTo("ada@example.com") {
		t.Errorf("after the address changed: ID %s (kept %s), to %v", third.ID, first.ID, third.To)
	}

	// Kept unsent, and the record changed since (its basis): a new email.
	keepUnsent(t, client, third)
	d.Basis = "revision 2"
	if went, err := pannier.SendMailOnce(ctx, d); err != nil || !went || made != 3 || sent.Emails()[3].ID == third.ID {
		t.Fatalf("after the basis changed: %v, %v, made %d times", went, err, made)
	}

	// Kept unsent, then no longer wanted: given up, its words dropped.
	keepUnsent(t, client, sent.Emails()[3])
	if err := pannier.GiveUpMail(ctx, d.Key); err != nil {
		t.Fatal(err)
	}
	if _, kept, givenUp := delivery(t, client, d.Key); kept || !givenUp {
		t.Errorf("given up: words kept %v, given up %v", kept, givenUp)
	}

	// Every email about a record that is gone.
	other := pannier.MailDelivery{Key: "rec-2.reminder", About: "rec-2", To: mail.Addr("grace@example.com", ""), Basis: "1",
		Make: func() (mail.Mailable, error) { return note{Says: "Soon"}, nil }}
	if _, err := pannier.SendMailOnce(ctx, other); err != nil {
		t.Fatal(err)
	}
	keepUnsent(t, client, sent.Emails()[4])
	if err := pannier.GiveUpMailAbout(ctx, "rec-2"); err != nil {
		t.Fatal(err)
	}
	if _, kept, givenUp := delivery(t, client, other.Key); kept || !givenUp {
		t.Errorf("given up with its record: words kept %v, given up %v", kept, givenUp)
	}
	if n := len(sent.Emails()); n != 5 {
		t.Errorf("%d emails sent; want 5", n)
	}
}

// heldMailer is a mailer whose first send waits until let go, as a slow
// mailer does; every send is counted.
type heldMailer struct {
	mu      sync.Mutex
	sent    []*mail.Email
	in, let chan struct{}
	held    bool
}

func (h *heldMailer) Send(_ context.Context, e *mail.Email) error {
	h.mu.Lock()
	h.sent = append(h.sent, e)
	first := !h.held
	h.held = true
	h.mu.Unlock()
	if first {
		close(h.in)
		<-h.let
	}
	return nil
}

func (h *heldMailer) count() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.sent)
}

// While one run hands a delivery to the mailer, a second run of its job
// sends nothing (not even to an address corrected meanwhile) and giving it
// up is refused; both return an error, so their jobs try again, and then
// find it sent. The interleaving is fixed: the first send waits in the
// mailer until the test lets it go.
func TestMailIsHandedToTheMailerByOneRunAtATime(t *testing.T) {
	h := &heldMailer{in: make(chan struct{}), let: make(chan struct{})}
	client, _ := testkit.NewAppWith(t, nil, laravel.Options{Mailers: map[string]mail.Transport{"held": h}},
		map[string]string{"MAIL_MAILER": "held"})
	ctx := client.Context()
	d := pannier.MailDelivery{Key: "rec-1.confirmation", About: "rec-1", To: mail.Addr("ada@example.com", "Ada"), Basis: "revision 1",
		Make: func() (mail.Mailable, error) { return note{Says: "Hello"}, nil }}

	first := make(chan error, 1)
	go func() {
		went, err := pannier.SendMailOnce(ctx, d)
		if err == nil && !went {
			err = errors.New("the first run sent nothing")
		}
		first <- err
	}()
	var once sync.Once
	let := func() { once.Do(func() { close(h.let) }) }
	defer let() // a failing test lets the first run end
	<-h.in

	if went, err := pannier.SendMailOnce(ctx, d); err == nil || went {
		t.Errorf("a second run while the first sends: went %v, %v; want an error", went, err)
	}
	corrected := d
	corrected.To = mail.Addr("ada.lovelace@example.org", "Ada")
	if went, err := pannier.SendMailOnce(ctx, corrected); err == nil || went {
		t.Errorf("a run for a corrected address while the first sends: went %v, %v; want an error", went, err)
	}
	if err := pannier.GiveUpMail(ctx, d.Key); err == nil {
		t.Error("giving up an email being sent: no error")
	}
	if err := pannier.GiveUpMailAbout(ctx, d.About); err == nil {
		t.Error("giving up the emails about a record while one is sent: no error")
	}
	if _, kept, givenUp := delivery(t, client, d.Key); !kept || givenUp {
		t.Errorf("while it is sent: words kept %v, given up %v", kept, givenUp)
	}
	if n := h.count(); n != 1 {
		t.Fatalf("the mailer was handed %d emails while the first was sent; want 1", n)
	}

	let()
	if err := <-first; err != nil {
		t.Fatalf("the first run: %v", err)
	}
	// The jobs tried again: sent already, nothing more goes.
	for _, again := range []pannier.MailDelivery{d, corrected} {
		if went, err := pannier.SendMailOnce(ctx, again); err != nil || went {
			t.Errorf("a retry once sent: went %v, %v; want nothing sent", went, err)
		}
	}
	if err := pannier.GiveUpMail(ctx, d.Key); err != nil {
		t.Errorf("giving up an email sent: %v", err)
	}
	if n := h.count(); n != 1 || !h.sent[0].HasTo("ada@example.com") {
		t.Errorf("the mailer was handed %d emails; want 1, to ada@example.com", n)
	}
}

// otherRecipients is an email that names recipients of its own.
type otherRecipients struct{ to, cc, bcc string }

func (o otherRecipients) Build(ctx context.Context) mail.Message {
	m := mail.Message{Subject: "A note", Text: "Hello"}
	if o.to != "" {
		m.To = []mail.Address{mail.Addr(o.to, "")}
	}
	if o.cc != "" {
		m.CC = []mail.Address{mail.Addr(o.cc, "")}
	}
	if o.bcc != "" {
		m.BCC = []mail.Address{mail.Addr(o.bcc, "")}
	}
	return m
}

// SendMailOnce sends to the delivery's address and nobody else: a mailable
// that adds To, CC or BCC of its own is refused (with queue.Fail, so its
// job does not retry), and a kept email whose recipients are not the delivery's
// alone, as one kept before this check could be, is never sent: a new one
// replaces it.
func TestMailGoesToTheDeliveryAddressOnly(t *testing.T) {
	client := newClient(t)
	ctx := client.Context()
	sent := mailtest.New(client)
	for i, m := range []otherRecipients{{to: "old@example.com"}, {cc: "owner@example.com"}, {bcc: "audit@example.com"}} {
		d := pannier.MailDelivery{Key: fmt.Sprintf("rec-%d.confirmation", i), To: mail.Addr("ada@example.com", "Ada"), Basis: "1",
			Make: func() (mail.Mailable, error) { return m, nil }}
		went, err := pannier.SendMailOnce(ctx, d)
		if err == nil || went || !strings.Contains(err.Error(), "names recipients of its own") {
			t.Errorf("%+v: went %v, %v; want refused", m, went, err)
		}
		if n, err := db.Table("pannier_mail_deliveries").WhereEq("key", d.Key).Count(ctx); err != nil || n != 0 {
			t.Errorf("%+v: %d deliveries kept, %v", m, n, err)
		}
	}
	sent.AssertNothingSent()

	// An email kept with another recipient beside the delivery's.
	d := pannier.MailDelivery{Key: "rec-9.confirmation", To: mail.Addr("ada@example.com", "Ada"), Basis: "1",
		Make: func() (mail.Mailable, error) { return note{Says: "Hello"}, nil }}
	if _, err := pannier.SendMailOnce(ctx, d); err != nil {
		t.Fatal(err)
	}
	widened := *sent.Emails()[0]
	widened.To = append(widened.To, mail.Addr("old@example.com", ""))
	keepUnsent(t, client, &widened)
	if went, err := pannier.SendMailOnce(ctx, d); err != nil || !went {
		t.Fatalf("the retry: %v, %v", went, err)
	}
	again := sent.Emails()[1]
	if again.ID == widened.ID || len(again.To) != 1 || !again.HasTo("ada@example.com") {
		t.Errorf("the retry sent %s to %v; want a new email to ada@example.com alone", again.ID, again.To)
	}
}

// Giving an email up while a run makes its replacement wins (re-review 2):
// the replacement is not claimed, nothing is sent, the run returns an
// error, and the delivery stays given up with its words dropped. A later,
// fresh request may replace it.
func TestGivingUpWinsOverAReplacementBeingMade(t *testing.T) {
	client := newClient(t)
	ctx := client.Context()
	sent := mailtest.New(client)
	d := pannier.MailDelivery{Key: "rec-1.confirmation", About: "rec-1", To: mail.Addr("ada@example.org", "Ada"), Basis: "revision 1",
		Make: func() (mail.Mailable, error) { return note{Says: "Hello"}, nil }}
	if _, err := pannier.SendMailOnce(ctx, d); err != nil {
		t.Fatal(err)
	}
	first := sent.Emails()[0]
	keepUnsent(t, client, first)

	// The stay changed (a new basis), and while the new email is made the
	// booking is cancelled and the email given up.
	replaced := d
	replaced.Basis = "revision 2"
	replaced.Make = func() (mail.Mailable, error) {
		if err := pannier.GiveUpMail(ctx, d.Key); err != nil {
			t.Errorf("giving up while a replacement is made: %v", err)
		}
		return note{Says: "Guest details"}, nil
	}
	if went, err := pannier.SendMailOnce(ctx, replaced); err == nil || went {
		t.Errorf("a replacement made while the email was given up: went %v, %v; want an error", went, err)
	}
	if n := len(sent.Emails()); n != 1 {
		t.Errorf("%d emails sent; want only the first", n)
	}
	if id, kept, givenUp := delivery(t, client, d.Key); id != first.ID || kept || !givenUp {
		t.Errorf("after giving up won: ID %s (first %s), words kept %v, given up %v; want the first, dropped and given up", id, first.ID, kept, givenUp)
	}

	// Given up while an email given up already is made again: the same.
	again := replaced
	again.Make = func() (mail.Mailable, error) {
		if _, err := db.Table("pannier_mail_deliveries").WhereEq("key", d.Key).Update(ctx, db.Values{"id": "replaced-meanwhile"}); err != nil {
			t.Error(err)
		}
		return note{Says: "Guest details"}, nil
	}
	if went, err := pannier.SendMailOnce(ctx, again); err == nil || went {
		t.Errorf("a delivery replaced while it was made again: went %v, %v; want an error", went, err)
	}

	// A fresh request, later, replaces the delivery given up.
	fresh := replaced
	fresh.Make = func() (mail.Mailable, error) { return note{Says: "Hello again"}, nil }
	if went, err := pannier.SendMailOnce(ctx, fresh); err != nil || !went {
		t.Fatalf("a fresh request for a delivery given up: went %v, %v", went, err)
	}
	if n := len(sent.Emails()); n != 2 || sent.Emails()[1].ID == first.ID {
		t.Errorf("%d emails sent; want a new second one", n)
	}
}

// MailDelivery.Check runs where the delivery is claimed, for the first
// email, a retry and a replacement alike: an email no longer wanted when it
// is claimed is not claimed or sent, and the delivery is as it was.
func TestMailIsCheckedWhenItIsClaimed(t *testing.T) {
	client := newClient(t)
	ctx := client.Context()
	sent := mailtest.New(client)
	wanted := true
	notWanted := errors.New("the booking is cancelled")
	d := pannier.MailDelivery{Key: "rec-1.confirmation", About: "rec-1", To: mail.Addr("ada@example.org", "Ada"), Basis: "revision 1",
		Make: func() (mail.Mailable, error) {
			wanted = false // cancelled while the email is made
			return note{Says: "Hello"}, nil
		},
		Check: func(context.Context) error {
			if !wanted {
				return notWanted
			}
			return nil
		}}
	// The first email.
	if went, err := pannier.SendMailOnce(ctx, d); !errors.Is(err, notWanted) || went {
		t.Errorf("the first email, no longer wanted: went %v, %v; want the check's error", went, err)
	}
	if n, err := db.Table("pannier_mail_deliveries").WhereEq("key", d.Key).Count(ctx); err != nil || n != 0 {
		t.Errorf("%d deliveries kept (%v); want none", n, err)
	}

	// A retry of a kept email.
	wanted = true
	d.Make = func() (mail.Mailable, error) { return note{Says: "Hello"}, nil }
	if _, err := pannier.SendMailOnce(ctx, d); err != nil {
		t.Fatal(err)
	}
	keepUnsent(t, client, sent.Emails()[0])
	wanted = false
	if went, err := pannier.SendMailOnce(ctx, d); !errors.Is(err, notWanted) || went {
		t.Errorf("a retry, no longer wanted: went %v, %v; want the check's error", went, err)
	}
	var claim *time.Time
	if err := db.Table("pannier_mail_deliveries").Select("claimed_until").WhereEq("key", d.Key).FirstInto(ctx, &claim); err != nil || claim != nil {
		t.Errorf("a refused claim was kept: %v, %v", claim, err)
	}
	// A replacement.
	d.Basis = "revision 2"
	if went, err := pannier.SendMailOnce(ctx, d); !errors.Is(err, notWanted) || went {
		t.Errorf("a replacement, no longer wanted: went %v, %v; want the check's error", went, err)
	}
	if id, kept, _ := delivery(t, client, d.Key); id != sent.Emails()[0].ID || !kept {
		t.Errorf("after a refused replacement: ID %s, kept %v; want the kept email as it was", id, kept)
	}
	if n := len(sent.Emails()); n != 1 {
		t.Errorf("%d emails sent; want 1", n)
	}
}

// The claim starts at the write that claims it, not before the email is
// made (re-review 7): a run whose email took longer to make than a claim
// lasts still holds its claim while the mailer sends, so a second run
// sends nothing. A run whose claim has run out before it reaches the
// mailer sends nothing, and gives the claim back.
func TestTheMailClaimStartsWhenItIsWritten(t *testing.T) {
	h := &heldMailer{in: make(chan struct{}), let: make(chan struct{})}
	client, _ := testkit.NewAppWith(t, nil, laravel.Options{Mailers: map[string]mail.Transport{"held": h}},
		map[string]string{"MAIL_MAILER": "held"})
	ctx := client.Context()
	d := pannier.MailDelivery{Key: "rec-1.confirmation", About: "rec-1", To: mail.Addr("ada@example.org", "Ada"), Basis: "revision 1",
		Make: func() (mail.Mailable, error) {
			client.Travel(11 * time.Minute) // a slow render
			return note{Says: "Hello"}, nil
		}}
	first := make(chan error, 1)
	go func() {
		_, err := pannier.SendMailOnce(ctx, d)
		first <- err
	}()
	var once sync.Once
	let := func() { once.Do(func() { close(h.let) }) }
	defer let()
	<-h.in
	if went, err := pannier.SendMailOnce(ctx, d); err == nil || went {
		t.Errorf("a second run while the first sends after a slow render: went %v, %v; want an error", went, err)
	}
	if n := h.count(); n != 1 {
		t.Errorf("the mailer was handed %d emails; want 1", n)
	}
	let()
	if err := <-first; err != nil {
		t.Fatal(err)
	}

	// The claim runs out in Check, before the mailer.
	slow := pannier.MailDelivery{Key: "rec-2.confirmation", To: mail.Addr("grace@example.org", ""), Basis: "1",
		Make:  func() (mail.Mailable, error) { return note{Says: "Hello"}, nil },
		Check: func(context.Context) error { client.Travel(mailClaimFor); return nil }}
	if went, err := pannier.SendMailOnce(ctx, slow); err == nil || went || !strings.Contains(err.Error(), "ran out") {
		t.Errorf("a claim run out before the mailer: went %v, %v; want an error", went, err)
	}
	if n := h.count(); n != 1 {
		t.Errorf("the mailer was handed %d emails; want 1", n)
	}
	var claim *time.Time
	if err := db.Table("pannier_mail_deliveries").Select("claimed_until").WhereEq("key", slow.Key).FirstInto(ctx, &claim); err != nil || claim != nil {
		t.Errorf("the claim run out was not given back: %v, %v", claim, err)
	}
	slow.Check = nil
	if went, err := pannier.SendMailOnce(ctx, slow); err != nil || !went {
		t.Errorf("the retry: went %v, %v", went, err)
	}
}

// mailClaimFor is how long SendMailOnce's claim lasts.
const mailClaimFor = 10 * time.Minute

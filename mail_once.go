package pannier

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"maps"
	"strings"
	"time"

	"github.com/google/uuid"
	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/mail"
	"go.laravel.com/queue"
	lschema "go.laravel.com/schema"
)

// Mail sent once, to whom it is meant (ADR 0050, "the payment machinery
// moves into Pannier", question 4). A job that emails someone about a
// record can be tried again: after the mailer failed, or after the email
// went but before the job recorded it. Sent again as it was, with the same
// ID, a mailer such as Resend takes the ID as its idempotency key and
// sends it once. But the record can change while the email waits: the
// guest corrects their address, the stay moves. An email kept for an
// address or a version of the record that is no longer the one wanted must
// never go. SendMailOnce keeps each email with whom it is for and what it
// was made from, and sends a kept one again only while both still match.

// mailDeliveriesTable keeps one row per email an application means to send
// once (MailDelivery.Key), with the ID the mailer gave it, whom it is for,
// what it was made from, and, until it is sent, the email as it was made.
const mailDeliveriesTable = "pannier_mail_deliveries"

// mailDeliveriesMigration creates it; mailClaimsMigration adds the claim.
var mailDeliveriesMigration = db.Migration{
	Name: "2026_12_18_000400_create_pannier_mail_deliveries_table",
	Run: func(ctx context.Context) error {
		return lschema.Create(ctx, mailDeliveriesTable, func(t *lschema.Blueprint) {
			t.String("key").Length(191).Primary()
			t.String("id").Length(191)
			t.String("about").Length(191).Nullable()
			// The address it is for, in lower case, and what it was made from.
			t.String("recipient")
			t.String("basis")
			t.LongText("email").Nullable()
			t.Timestamp("created_at")
			t.Timestamp("sent_at").Nullable()
			// When it was given up unsent: whom or what it was for changed,
			// or it was no longer wanted.
			t.Timestamp("suppressed_at").Nullable()
			t.Index("about")
		})
	},
}

// mailClaimsMigration adds who is sending a delivery now, and until when
// (SendMailOnce's claim).
var mailClaimsMigration = db.Migration{
	Name: "2026_12_19_000100_add_claim_to_pannier_mail_deliveries_table",
	Run: func(ctx context.Context) error {
		return lschema.Alter(ctx, mailDeliveriesTable, func(t *lschema.Blueprint) {
			t.String("claim").Length(64).Nullable()
			t.Timestamp("claimed_until").Nullable()
		})
	},
}

// mailClaimFor is how long a run may take to hand a delivery to the
// mailer. Its claim lasts that long from the write that claims it (after
// the email is made), and the mailer's call ends mailSendMargin before the
// claim does, so a claim never runs out while its run is still sending: a
// run that stopped (the process died) leaves a claim that runs out, and a
// later run sends the same email again, with the same ID.
const (
	mailClaimFor   = 10 * time.Minute
	mailSendMargin = time.Minute
)

// MailDelivery is an email an application means to send once, such as a
// booking's confirmation.
type MailDelivery struct {
	// Key names the email, the same each time its job runs: such as
	// "<booking>.confirmation". A second email of the same kind on purpose
	// (a resend) has a key of its own.
	Key string
	// About is what the email is about, such as a record's ID, so
	// GiveUpMailAbout can give up every email of a record that is gone.
	// Optional.
	About string
	// To is whom it is for.
	To mail.Address
	// Basis is what the email is made from besides whom it is for, as a
	// string that changes whenever the email would say something else:
	// for an email about a record, its revision or version; for a report,
	// a hash of what it says.
	Basis string
	// Make makes the email, when none is kept for To and Basis.
	Make func() (mail.Mailable, error)
	// Check, when set, runs in the transaction that claims the delivery,
	// once the delivery's row is claimed (and locked) and before the email
	// is handed to the mailer, each time: for the first email, a retry or a
	// replacement. It reads again what the email depends on, such as the
	// record, and returns an error when the email is no longer wanted, or
	// no longer for To and Basis: nothing is claimed or sent, and the error
	// is SendMailOnce's, so the job, tried again, reads the record afresh.
	// A change that commits after Check is too late to stop the email, as
	// it would be had the email gone a moment sooner; lock the record in
	// Check to make such a change wait for the claim. Optional.
	Check func(ctx context.Context) error
}

// SendMailOnce sends a delivery's email once, and reports whether it sent
// it now.
//
// The first time, Make makes the email, which is rendered, given an ID and
// kept with its key, recipient and basis before it is sent. A retry sends
// that same email, with the same ID and words, but only while it is still
// for the same address (compared in lower case) and basis. One kept for
// another address or basis is never sent: a new email, with an ID of its
// own, replaces it. Once sent, the email's words are dropped, so the table
// keeps nobody's details. A delivery recorded as sent sends nothing more.
//
// One run at a time hands a delivery to the mailer. A run claims it first,
// once the email is made, in one conditional write that also checks it is
// still for d.To and d.Basis (or replaces it only as it was read), with
// d.Check in the same transaction, and holds the claim until the mailer
// answers: a run beside it, or GiveUpMail, finds the delivery claimed and
// returns an error, so its job is tried again and then finds the email
// sent, or the claim given back after the mailer failed. Giving a delivery
// up while a replacement is being made wins: the replacement is not
// claimed, and its run returns an error. A later run, for a fresh request,
// may replace a delivery given up; d.Check is what tells it whether the
// email is still wanted.
//
// The claim lasts ten minutes from the claiming write, and the mailer is
// given what is left of it, less a minute, so a claim never runs out while
// its run sends. A run that stopped while sending leaves its claim to run
// out; the next run sends the same email with the same ID, which a mailer
// such as Resend takes as its idempotency key. A mailer that does not, or
// that ignores its context's end, may then deliver it twice: the one case
// the table cannot rule out.
//
// The email goes to d.To and nobody else. A mailable that names recipients
// of its own (To, CC or BCC in its Message) is refused, with an error its
// job does not retry: the delivery tracks one address, and a copy to
// another would be sent again, or after it changed, without the table
// knowing.
//
// Call it from a job: an error means "try again later".
func SendMailOnce(ctx context.Context, d MailDelivery) (bool, error) {
	recipient := mailAddress(d.To.Email)
	if recipient == "" {
		return false, queue.Fail(fmt.Errorf("pannier: email %s has no recipient", d.Key))
	}
	var rows []struct {
		ID           string     `db:"id"`
		Recipient    string     `db:"recipient"`
		Basis        string     `db:"basis"`
		Email        *string    `db:"email"`
		Sent         *time.Time `db:"sent_at"`
		ClaimedUntil *time.Time `db:"claimed_until"`
	}
	if err := db.Table(mailDeliveriesTable).Select("id", "recipient", "basis", "email", "sent_at", "claimed_until").WhereEq("key", d.Key).GetInto(ctx, &rows); err != nil {
		return false, err
	}
	now := date.Now(ctx).UTC()
	switch {
	case len(rows) == 1 && rows[0].Sent != nil:
		return false, nil
	case len(rows) == 1 && rows[0].ClaimedUntil != nil && rows[0].ClaimedUntil.After(now):
		return false, fmt.Errorf("pannier: email %s is being sent by another run", d.Key)
	}

	// The email kept, while it is still for this address and basis.
	var email *mail.Email
	if len(rows) == 1 && rows[0].Email != nil && rows[0].Recipient == recipient && rows[0].Basis == d.Basis {
		kept := new(mail.Email)
		if err := json.Unmarshal([]byte(*rows[0].Email), kept); err == nil && onlyTo(kept, recipient) {
			email = kept
		}
	}
	reuse := email != nil
	var fresh db.Values
	if !reuse {
		m, err := d.Make()
		if err != nil {
			return false, err
		}
		if email, err = mail.To(d.To).Render(ctx, m); err != nil {
			return false, err
		}
		if !onlyTo(email, recipient) {
			return false, queue.Fail(fmt.Errorf("pannier: email %s names recipients of its own (To, CC or BCC); SendMailOnce sends it to MailDelivery.To only", d.Key))
		}
		kept, err := json.Marshal(email)
		if err != nil {
			return false, err
		}
		fresh = db.Values{"id": email.ID, "recipient": recipient, "basis": d.Basis, "email": string(kept), "suppressed_at": nil}
	}

	// The claim, in one transaction with Check: it starts at the write that
	// claims, however long making the email took, and the write takes the
	// delivery only as it was read, so whatever changed it meanwhile (a run
	// beside this one, GiveUpMail) wins, and this run returns an error for
	// its job to try again.
	claim := uuid.NewString()
	var until time.Time
	err := db.Transaction(ctx, func(ctx context.Context) error {
		at := date.Now(ctx).UTC()
		until = at.Add(mailClaimFor)
		values := db.Values{"claim": claim, "claimed_until": until}
		switch {
		case reuse:
			// The email kept: not sent, given up, replaced or claimed
			// meanwhile, and for the same address and basis.
			n, err := unclaimedMail(db.Table(mailDeliveriesTable).WhereEq("key", d.Key).WhereEq("id", rows[0].ID).
				WhereNull("sent_at").WhereNotNull("email").WhereEq("recipient", recipient).WhereEq("basis", d.Basis), at).
				Update(ctx, values)
			if err != nil {
				return err
			}
			if n == 0 {
				return fmt.Errorf("pannier: email %s changed while it was being claimed", d.Key)
			}
		case len(rows) == 0:
			maps.Copy(values, fresh)
			values["key"], values["created_at"] = d.Key, at
			if d.About != "" {
				values["about"] = d.About
			}
			if err := db.Table(mailDeliveriesTable).Insert(ctx, values); err != nil {
				return err // a run beside this one kept it first: the retry sends that
			}
		default:
			// The one kept is obsolete, or was given up: this one replaces
			// it, unless it changed since it was read. An ID is new each
			// time an email is made, so the same ID, and the words still
			// kept (or still dropped), mean nobody replaced it or gave it
			// up meanwhile: giving it up while this one was made wins.
			maps.Copy(values, fresh)
			values["created_at"] = at
			q := db.Table(mailDeliveriesTable).WhereEq("key", d.Key).WhereEq("id", rows[0].ID).WhereNull("sent_at")
			if rows[0].Email != nil {
				q = q.WhereNotNull("email")
			} else {
				q = q.WhereNull("email")
			}
			n, err := unclaimedMail(q, at).Update(ctx, values)
			if err != nil {
				return err
			}
			if n == 0 {
				return fmt.Errorf("pannier: email %s changed while it was being made again", d.Key)
			}
			if rows[0].Email != nil {
				slog.WarnContext(ctx, "pannier: an email kept for another address or basis was not sent; a new one replaces it",
					"key", d.Key, "about", d.About, "obsolete", rows[0].ID, "id", email.ID)
			}
		}
		if d.Check != nil {
			return d.Check(ctx)
		}
		return nil
	})
	if err != nil {
		return false, err
	}

	// Handed to the mailer only with time left on the claim, and for no
	// longer than it lasts, less a margin: two runs never send at once. A
	// mailer that ignores its context's end can still outlast the claim;
	// the email's ID, as an idempotency key, is then what sends it once.
	ours := db.Table(mailDeliveriesTable).WhereEq("key", d.Key).WhereEq("claim", claim)
	release := func() {
		// Give the claim back, so the retry need not wait for it to run out.
		if _, err := ours.Update(context.WithoutCancel(ctx), db.Values{"claim": nil, "claimed_until": nil}); err != nil {
			slog.WarnContext(ctx, "pannier: an email's claim was not given back", "key", d.Key, "error", err)
		}
	}
	left := until.Sub(date.Now(ctx)) - mailSendMargin
	if left <= 0 {
		release()
		return false, fmt.Errorf("pannier: email %s: its claim ran out before it was handed to the mailer", d.Key)
	}
	sendCtx, cancel := context.WithTimeout(ctx, left)
	err = mail.To(d.To).SendEmail(sendCtx, email)
	cancel()
	if err != nil {
		release()
		return false, err
	}
	sent := db.Values{"sent_at": date.Now(ctx).UTC(), "email": nil, "claim": nil, "claimed_until": nil}
	n, err := ours.Update(ctx, sent)
	if err == nil && n == 0 {
		// The claim ran out while the mailer was still answering: record
		// the email sent all the same, unless another run replaced it.
		slog.WarnContext(ctx, "pannier: an email's claim ran out before the mailer answered", "key", d.Key, "id", email.ID)
		_, err = db.Table(mailDeliveriesTable).WhereEq("key", d.Key).WhereEq("id", email.ID).WhereNull("sent_at").Update(ctx, sent)
	}
	return true, err
}

// mailAddress is an address as a delivery keeps it: trimmed, in lower case.
func mailAddress(email string) string { return strings.ToLower(strings.TrimSpace(email)) }

// onlyTo reports whether an email goes to recipient and nobody else.
func onlyTo(e *mail.Email, recipient string) bool {
	return len(e.To) == 1 && mailAddress(e.To[0].Email) == recipient && len(e.CC) == 0 && len(e.BCC) == 0
}

// unclaimedMail narrows q to deliveries no run holds a claim on at now.
func unclaimedMail(q *db.Query, now time.Time) *db.Query {
	return q.WhereGroup(func(w *db.Query) *db.Query {
		return w.WhereNull("claimed_until").OrWhere("claimed_until", "<=", now)
	})
}

// GiveUpMail gives up the delivery with the key if it is kept and not
// sent, for a job that finds its email no longer wanted (the booking
// cancelled, the stay moved): its words are dropped, and it is marked
// given up. A later SendMailOnce with the key makes a new email. While a
// run is handing it to the mailer (SendMailOnce's claim) it cannot be
// given up: GiveUpMail returns an error, and its job, tried again, finds
// it sent or given back.
func GiveUpMail(ctx context.Context, key string) error {
	return giveUpMail(ctx, "key", key)
}

// GiveUpMailAbout gives up every delivery kept and not sent about one
// thing (MailDelivery.About), such as a record that is gone, as GiveUpMail
// does: it gives up those it can, and returns an error if any is being
// sent.
func GiveUpMailAbout(ctx context.Context, about string) error {
	return giveUpMail(ctx, "about", about)
}

func giveUpMail(ctx context.Context, column, value string) error {
	now := date.Now(ctx).UTC()
	kept := func() *db.Query {
		return db.Table(mailDeliveriesTable).WhereEq(column, value).WhereNull("sent_at").WhereNotNull("email")
	}
	if _, err := unclaimedMail(kept(), now).Update(ctx, db.Values{"email": nil, "suppressed_at": now, "claim": nil, "claimed_until": nil}); err != nil {
		return err
	}
	n, err := kept().Count(ctx)
	if err != nil {
		return err
	}
	if n > 0 {
		return fmt.Errorf("pannier: %d email(s) with %s %q are being sent and were not given up", n, column, value)
	}
	return nil
}

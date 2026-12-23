package content

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/lang"
	"go.laravel.com/mail"
	"go.laravel.com/queue"

	"github.com/panniercms/pannier"
	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/i18n"
	"github.com/panniercms/pannier/store"
	"github.com/panniercms/pannier/version"
)

// The confirmation email (ADR 0050, "Background work"): a queued listener
// on pannier.Changed turns each booking that becomes confirmed into a
// SendConfirmation job, which Laravel Go pushes onto the queue once the
// change's transaction commits, and never for one that rolled back. A
// booking from the site becomes confirmed when its deposit is paid (the
// hold's process, Pannier's payments, holds.go); one made in the admin is confirmed when
// it is made. The job carries the booking's ID only, so the jobs table
// never holds a guest's details; it reads the booking when it runs, and
// records when it sent the email, which the booking's history shows as
// "Confirmation email (job)".
//
// Run `go run . queue:work` beside the server (.env.example's
// QUEUE_CONNECTION=database); with QUEUE_CONNECTION=sync the job runs right
// after the change instead. The email goes through the application's
// mailer: on your own computer that is the log, so development needs no
// mail server. Its words are site strings (strings.go), in the "Emails"
// section, which an editor may change under Site strings.

// Listeners are bootstrap.Options' Listeners.
var Listeners = []laravel.Listener{
	laravel.ListenQueued(ConfirmBooking),
}

// ConfirmBooking makes the job for a change: a SendConfirmation for a
// booking made confirmed, or confirmed from held, and a job that is not
// queued for anything else.
func ConfirmBooking(e pannier.Changed) SendConfirmation {
	if e.Collection != Bookings.Name || seeded(e.Actor) || e.Record["status"] != "confirmed" {
		return SendConfirmation{}
	}
	switch {
	case e.Op == version.Created:
	case e.Op == version.Updated && e.Previous["status"] == "held":
	default:
		return SendConfirmation{}
	}
	return SendConfirmation{BookingID: e.ID}
}

// seeded reports whether the demo content's seed made the change: its
// made-up guests get no email.
func seeded(p access.Principal) bool {
	return p.Kind == access.System && p.Name == pannier.Seed{Name: "fernhallow"}.ActorName()
}

// SendConfirmation emails a guest the confirmation of their booking.
type SendConfirmation struct {
	BookingID string `json:"booking_id"`
	// Resend is set by Resend confirmation and by a guest asking for a
	// new link, a random key of its own for each time someone asks: the
	// email goes again, though it went before. Without it the job is the
	// booking's first confirmation, which a replay of the job, or a second
	// change, does not send again.
	Resend string `json:"resend,omitempty"`
}

// ShouldQueue leaves out the jobs ConfirmBooking makes for other changes.
func (j SendConfirmation) ShouldQueue() bool { return j.BookingID != "" }

// JobOptions tries a failed send again three times, a minute, five and
// fifteen minutes later.
func (SendConfirmation) JobOptions() queue.Options {
	return queue.Options{Tries: 4, Backoff: []time.Duration{time.Minute, 5 * time.Minute, 15 * time.Minute}}
}

// Handle reads the booking, sends the email and records when. It sends
// nothing for a booking that is no longer confirmed (cancelled, say, while
// the job waited), or deleted, or whose first confirmation went already.
func (j SendConfirmation) Handle(ctx context.Context) error {
	g := pannier.From(ctx)
	if g == nil {
		return queue.Fail(errors.New("fernhallow: the confirmation email found no Pannier in the application"))
	}
	sys := g.System("Confirmation email")
	b, err := sys.Collection(Bookings.Name).Expand("room").Get(ctx, j.BookingID)
	if errors.Is(err, store.ErrNotFound) {
		return pannier.GiveUpMailAbout(ctx, j.BookingID)
	} else if err != nil {
		return err
	}
	// The email's words, dates and link are in the booking's language.
	ctx = lang.WithLocale(ctx, LanguageOf(b))
	key := j.BookingID + ".confirmation"
	if j.Resend != "" {
		key = j.BookingID + ".resend." + j.Resend
	}
	wanted := func(b store.Record) bool {
		s := b["status"]
		return (s == "confirmed" || s == "checked_in") && (j.Resend != "" || b["confirmation_sent"] == nil)
	}
	if !wanted(b) {
		return pannier.GiveUpMail(ctx, key)
	}
	settings, err := sys.Single(Settings.Name).Locale(LanguageOf(b)).Get(ctx)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return err
	}
	// Sent once, and only to the guest, the stay and the money it was made
	// for: a retry after the guest corrected their email, the stay changed
	// or the deposit was refunded makes a new one (pannier.SendMailOnce);
	// and only while the booking still wants it where it is claimed.
	to, basis := guest(b), basisOf(b, settings)
	went, err := pannier.SendMailOnce(ctx, pannier.MailDelivery{Key: key, About: j.BookingID, To: to, Basis: basis, Check: stillWanted(sys, j.BookingID, wanted, to, basis), Make: func() (mail.Mailable, error) {
		m := NewConfirmation(b, settings)
		if m.Subject, err = g.Site().StringIn(ctx, "mail_subject", m.Language, "site", m.Site, "reference", m.Reference); err != nil {
			return nil, err
		}
		m.Link, err = GuestLink(ctx, "book.stay", b)
		return m, err
	}})
	if err == nil && went {
		sent(ctx, sys, j.BookingID, "confirmation_sent")
	}
	return err
}

// basisOf is a guest's email's basis (pannier.MailDelivery): the
// booking's revision (bookings.go), which counts every change to its guest
// or stay, and a digest of what the email says, the money first: the
// deposit paid and its reference, which a refund clears, the total and
// the balance, with the stay and the house's details. So an email kept
// for a retry is never sent for a stay, or a balance, that has changed
// since; a refund does not change the revision, but changes this. The
// generated link is left out: it differs each time it is made.
func basisOf(b, settings store.Record) string {
	c := NewConfirmation(b, settings)
	c.Subject, c.Link = "", ""
	said, err := json.Marshal(c)
	if err != nil {
		said = []byte(fmt.Sprint(c))
	}
	sum := sha256.Sum256(said)
	return fmt.Sprintf("revision %d, %s", toInt(b["revision"]), hex.EncodeToString(sum[:12]))
}

// errBookingChanged is a guest email's Check refusing it: the booking
// changed since the job read it. The job is tried again, and reads it
// afresh: it gives the email up, or makes it for the booking as it is.
var errBookingChanged = errors.New("fernhallow: the booking changed while its email was being made; trying again")

// stillWanted is a guest email's Check (pannier.MailDelivery), which runs
// where the email is claimed, just before it goes. It locks the booking's
// row, so a change to the booking (a cancellation, a new address) waits for
// the claim, then reads the booking again: the email goes only while
// wanted still holds, and for the same guest and basis.
func stillWanted(sys *pannier.Content, id string, wanted func(store.Record) bool, to mail.Address, basis string) func(context.Context) error {
	return func(ctx context.Context) error {
		var rows []struct {
			ID string `db:"id"`
		}
		if err := db.Table(Bookings.Name).Select("id").WhereEq("id", id).LockForUpdate().GetInto(ctx, &rows); err != nil {
			return err
		}
		b, err := sys.Collection(Bookings.Name).Expand("room").Get(ctx, id)
		if err != nil {
			return err
		}
		settings, err := sys.Single(Settings.Name).Locale(LanguageOf(b)).Get(ctx)
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			return err
		}
		if !wanted(b) || !strings.EqualFold(strings.TrimSpace(guest(b).Email), strings.TrimSpace(to.Email)) || basisOf(b, settings) != basis {
			return errBookingChanged
		}
		return nil
	}
}

// guest is a booking's guest as a recipient.
func guest(b store.Record) mail.Address {
	return mail.Addr(fmt.Sprint(b["guest_email"]), fmt.Sprint(b["guest_name"]))
}

// sent records on a booking when one of its emails went. The email is
// gone whatever happens here, so a failure is logged, not retried, which
// would send it again.
func sent(ctx context.Context, sys *pannier.Content, id, field string) {
	if _, err := sys.Collection(Bookings.Name).Update(ctx, id, map[string]any{field: date.Now(ctx).UTC().Truncate(time.Second).Format(time.RFC3339)}); err != nil {
		slog.ErrorContext(ctx, "fernhallow: the email went, but the booking could not record it", "booking", id, "field", field, "error", err)
	}
}

// Confirmation is the email a guest gets once their booking is made
// (resources/views/mails/confirmation.html).
type Confirmation struct {
	// Subject is the mail_subject string, filled in by the job, and Language
	// the booking's, which the whole email is in.
	Subject, Language                     string
	Site, Reference, Guest, Room          string
	CheckIn, CheckOut                     time.Time
	Nights, Guests                        int
	Total, Rate                           string
	CheckInFrom, CheckOutBy               string
	Cancellation, Email, Phone, Breakfast string
	// Address is the house's, on one line.
	Address string
	// Deposit is what was paid online, with PaymentRef the provider's
	// reference, and Balance what is left to pay on arrival.
	Deposit, PaymentRef, Balance string
	// Link is the booking's page, at a signed address for the guest.
	Link string
}

// Pounds writes an amount for the email as the site does, in its language.
func (c Confirmation) Pounds(amount string) string { return Pounds(c.Language, amount) }

// On writes a date for the email in its language: "Friday, 22 May 2026".
func (c Confirmation) On(t time.Time) string { return Date(c.Language, t, i18n.DateFull) }

// NewConfirmation makes the email of booking b, with the house's details
// from settings.
func NewConfirmation(b, settings store.Record) Confirmation {
	str := func(r store.Record, k string) string {
		if s, ok := r[k].(string); ok {
			return s
		}
		return ""
	}
	c := Confirmation{
		Language: LanguageOf(b),
		Site:     str(settings, "site_name"), Reference: str(b, "reference"), Guest: str(b, "guest_name"),
		CheckIn: ToDate(b["check_in"]), CheckOut: ToDate(b["check_out"]), Guests: toInt(b["guests"]),
		Total: Money(b["total"]), CheckInFrom: str(settings, "check_in_from"), CheckOutBy: str(settings, "check_out_by"),
		Cancellation: str(settings, "cancellation"), Email: str(settings, "email"), Phone: str(settings, "phone"),
		Breakfast: str(settings, "breakfast"),
	}
	var lines []string
	for _, l := range strings.Split(str(settings, "address"), "\n") {
		if l = strings.TrimSpace(l); l != "" {
			lines = append(lines, l)
		}
	}
	c.Address = strings.Join(lines, ", ")
	if c.Site == "" {
		c.Site = "Fernhallow House"
	}
	if room, ok := b["room"].(map[string]any); ok {
		c.Room, _ = room["name"].(string)
	}
	c.Rate = QuoteOf(b).Rate // the rate the booking was made at
	c.Nights = Nights(c.CheckIn, c.CheckOut)
	c.Deposit, c.PaymentRef = Money(b["deposit"]), str(b, "payment_ref")
	if str(b, "refund_ref") != "" {
		c.Deposit, c.PaymentRef = "", "" // refunded: all of it on arrival
	}
	c.Balance = Balance(c.Total, c.Deposit)
	return c
}

// Build renders the email.
func (c Confirmation) Build(ctx context.Context) mail.Message {
	var replyTo []mail.Address
	if c.Email != "" {
		// Answers go to the house, whatever address the mailer sends from.
		replyTo = []mail.Address{mail.Addr(c.Email, c.Site)}
	}
	subject := c.Subject
	if subject == "" {
		subject = fmt.Sprintf("Your stay at %s: %s", c.Site, c.Reference)
	}
	return mail.Message{
		ReplyTo: replyTo,
		Subject: subject,
		View:    "mails.confirmation",
		Data:    c,
	}
}

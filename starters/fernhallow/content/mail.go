package content

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/mail"
	"go.laravel.com/queue"

	"github.com/panniercms/pannier"
	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/store"
	"github.com/panniercms/pannier/version"
)

// The confirmation email (ADR 0050, "Background work"): a queued listener
// on pannier.Changed turns each new booking into a SendConfirmation job,
// which Laravel Go pushes onto the queue once the booking's transaction
// commits, and never for a booking that rolled back. The job carries the
// booking's ID only, so the jobs table never holds a guest's details; it
// reads the booking when it runs.
//
// With QUEUE_CONNECTION=sync (.env.example) the job runs right after the
// commit, in the request. With a database or Redis queue, run
// `go run . queue:work` beside the server. The email goes through the
// application's mailer: on your own computer that is the log, so
// development needs no mail server.

// Listeners are bootstrap.Options' Listeners.
var Listeners = []laravel.Listener{
	laravel.ListenQueued(ConfirmBooking),
}

// ConfirmBooking makes the job for a change: a SendConfirmation for a new
// booking, and a job that is not queued for anything else.
func ConfirmBooking(e pannier.Changed) SendConfirmation {
	if e.Collection != Bookings.Name || e.Op != version.Created || seeded(e.Actor) {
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
}

// ShouldQueue leaves out the jobs ConfirmBooking makes for other changes.
func (j SendConfirmation) ShouldQueue() bool { return j.BookingID != "" }

// JobOptions tries a failed send again three times, a minute, five and
// fifteen minutes later.
func (SendConfirmation) JobOptions() queue.Options {
	return queue.Options{Tries: 4, Backoff: []time.Duration{time.Minute, 5 * time.Minute, 15 * time.Minute}}
}

// Handle reads the booking and sends the email. A booking deleted in the
// meantime sends nothing.
func (j SendConfirmation) Handle(ctx context.Context) error {
	g := pannier.From(ctx)
	if g == nil {
		return queue.Fail(errors.New("fernhallow: the confirmation email found no Pannier in the application"))
	}
	sys := g.System("Confirmation email")
	b, err := sys.Collection(Bookings.Name).Expand("room").Get(ctx, j.BookingID)
	if errors.Is(err, store.ErrNotFound) {
		return nil
	} else if err != nil {
		return err
	}
	settings, err := sys.Single(Settings.Name).Get(ctx)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return err
	}
	return mail.To(mail.Addr(fmt.Sprint(b["guest_email"]), fmt.Sprint(b["guest_name"]))).Send(ctx, NewConfirmation(b, settings))
}

// Confirmation is the email a guest gets once their booking is made
// (resources/views/mails/confirmation.html).
type Confirmation struct {
	Site, Reference, Guest, Room          string
	CheckIn, CheckOut                     time.Time
	Nights, Guests                        int
	Total, Rate                           string
	CheckInFrom, CheckOutBy               string
	Cancellation, Email, Phone, Breakfast string
	// Address is the house's, on one line.
	Address string
}

// Pounds writes an amount for the email as the site does: "£435",
// "£1,450", or "£92.50" when there are pence.
func (Confirmation) Pounds(amount string) string {
	if amount == "" {
		return ""
	}
	whole, pence, _ := strings.Cut(amount, ".")
	var b strings.Builder
	for i, c := range whole {
		if i > 0 && (len(whole)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(c)
	}
	if pence != "" && strings.Trim(pence, "0") != "" {
		return "£" + b.String() + "." + pence
	}
	return "£" + b.String()
}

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
		Site: str(settings, "site_name"), Reference: str(b, "reference"), Guest: str(b, "guest_name"),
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
		c.Rate = Money(room["nightly_rate"])
	}
	c.Nights = Nights(c.CheckIn, c.CheckOut)
	return c
}

// Build renders the email.
func (c Confirmation) Build() mail.Message {
	var replyTo []mail.Address
	if c.Email != "" {
		// Answers go to the house, whatever address the mailer sends from.
		replyTo = []mail.Address{mail.Addr(c.Email, c.Site)}
	}
	return mail.Message{
		ReplyTo: replyTo,
		Subject: fmt.Sprintf("Your stay at %s: %s", c.Site, c.Reference),
		View:    "mails.confirmation",
		Data:    c,
	}
}

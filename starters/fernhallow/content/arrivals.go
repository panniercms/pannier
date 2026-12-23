package content

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"go.laravel.com/cache"
	"go.laravel.com/date"
	"go.laravel.com/lang"
	"go.laravel.com/mail"
	"go.laravel.com/queue"
	"go.laravel.com/schedule"

	"github.com/panniercms/pannier"
	"github.com/panniercms/pannier/i18n"
	"github.com/panniercms/pannier/store"
)

// Work on the clock (ADR 0050, "Background work"): Laravel Go's scheduler
// runs Schedule's tasks, beside Pannier's own (`go run . schedule:work`, or
// `schedule:run` from cron every minute).
//
//   - 09:00: the pre-arrival email, two days before each stay. The task
//     queues one SendPreArrival job per booking arriving the day after
//     tomorrow; each job checks the booking again and records when it sent
//     its email on the booking, so the task run again that day, or the job
//     tried again, sends nothing twice.
//   - 06:00: the arrivals report, today's arrivals by email to the house
//     (Site settings' email).
//
// Pannier's payments schedule their own tasks (holds.go): the holds'
// sweep and workflow:recover every minute, the reconciliation with the
// provider hourly and workflow:prune daily; the pretend provider schedules
// its webhooks' retries.
//
// The times are the house's: the server's time zone (TZ), as Pannier's
// Today widget reads it. Laravel Go's scheduler counts in UTC, so the
// house's tasks are looked at every minute and run at the house's time
// (AtHouseTime), once for each of the house's days.

// Schedule is bootstrap.Options' Schedule.
func Schedule(_ context.Context, s *schedule.Schedule) {
	s.Call("fernhallow pre-arrival emails", AtHouseTime("pre-arrival", 9, 0, QueuePreArrivalMail)).EveryMinute().OnOneRunner().WithoutOverlapping()
	s.Call("fernhallow arrivals report", AtHouseTime("arrivals", 6, 0, SendArrivalsReport)).EveryMinute().OnOneRunner().WithoutOverlapping()
}

// AtHouseTime runs task once a day from h:m on the house's clock. Called
// every minute, it runs the task in the hour from h:m unless it ran that
// house's day already: a minute the scheduler missed, or a failure, is made
// up for the next minute, and the clocks changing neither skips nor repeats
// a day. Which days ran is kept in the cache, which the scheduler's runners
// share (CACHE_STORE=database).
func AtHouseTime(name string, h, m int, task func(context.Context) error) func(context.Context) error {
	return func(ctx context.Context) error {
		now := date.Now(ctx).In(time.Local)
		from := time.Date(now.Year(), now.Month(), now.Day(), h, m, 0, 0, time.Local)
		if now.Before(from) || !now.Before(from.Add(time.Hour)) {
			return nil
		}
		key := "fernhallow.daily." + name + "." + now.Format(time.DateOnly)
		if done, err := cache.Has(ctx, key); err != nil || done {
			return err
		}
		if err := task(ctx); err != nil {
			return err
		}
		return cache.Put(ctx, key, true, 48*time.Hour)
	}
}

// houseDay is the house's date n days from now, as a date field stores it.
func houseDay(ctx context.Context, n int) string {
	now := date.Now(ctx).In(time.Local)
	return time.Date(now.Year(), now.Month(), now.Day()+n, 0, 0, 0, 0, time.UTC).Format(time.DateOnly)
}

// QueuePreArrivalMail queues the pre-arrival email of each confirmed booking
// that arrives the day after tomorrow and has not had it.
func QueuePreArrivalMail(ctx context.Context) error {
	day := houseDay(ctx, 2)
	for b, err := range pannier.From(ctx).System("Pre-arrival email").Collection(Bookings.Name).
		Where("check_in", pannier.Eq, day).Where("status", pannier.Eq, "confirmed").
		Where("pre_arrival_sent", pannier.Null, true).Fields("id").All(ctx) {
		if err != nil {
			return err
		}
		if _, err := queue.Dispatch(ctx, SendPreArrival{BookingID: b["id"].(string), CheckIn: day}); err != nil {
			return err
		}
	}
	return nil
}

// SendPreArrival emails a guest two days before their stay, for the day
// they were to arrive when it was queued.
type SendPreArrival struct {
	BookingID string `json:"booking_id"`
	CheckIn   string `json:"check_in"`
}

// JobOptions tries a failed send three more times, and keeps one job per
// booking and day on the queue at a time.
func (SendPreArrival) JobOptions() queue.Options {
	return queue.Options{Tries: 4, Backoff: []time.Duration{time.Minute, 5 * time.Minute, 15 * time.Minute}, UniqueFor: 6 * time.Hour}
}

// UniqueID makes the job unique per booking and day.
func (j SendPreArrival) UniqueID() string { return j.BookingID + "." + j.CheckIn }

// Handle sends the email unless it went already, the booking is no longer
// confirmed, or the stay has moved to another day, and records when it
// went.
func (j SendPreArrival) Handle(ctx context.Context) error {
	g := pannier.From(ctx)
	sys := g.System("Pre-arrival email")
	b, err := sys.Collection(Bookings.Name).Expand("room").Get(ctx, j.BookingID)
	if errors.Is(err, store.ErrNotFound) {
		return pannier.GiveUpMailAbout(ctx, j.BookingID)
	} else if err != nil {
		return err
	}
	ctx = lang.WithLocale(ctx, LanguageOf(b))
	key := j.BookingID + ".pre-arrival." + j.CheckIn
	wanted := func(b store.Record) bool {
		return b["status"] == "confirmed" && b["pre_arrival_sent"] == nil && ToDate(b["check_in"]).Format(time.DateOnly) == j.CheckIn
	}
	if !wanted(b) {
		return pannier.GiveUpMail(ctx, key)
	}
	settings, err := sys.Single(Settings.Name).Locale(LanguageOf(b)).Get(ctx)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return err
	}
	to, basis := guest(b), basisOf(b, settings)
	went, err := pannier.SendMailOnce(ctx, pannier.MailDelivery{Key: key, About: j.BookingID, To: to, Basis: basis, Check: stillWanted(sys, j.BookingID, wanted, to, basis), Make: func() (mail.Mailable, error) {
		m := PreArrival{Confirmation: NewConfirmation(b, settings)}
		if m.Subject, err = g.Site().StringIn(ctx, "pre_subject", m.Language, "day", m.Day(), "site", m.Site); err != nil {
			return nil, err
		}
		m.Link, err = GuestLink(ctx, "book.stay", b)
		return m, err
	}})
	if err == nil && went {
		sent(ctx, sys, j.BookingID, "pre_arrival_sent")
	}
	return err
}

// PreArrival is the email two days before a stay
// (resources/views/mails/pre-arrival.html): the confirmation's details,
// with when the room is ready, the way and what is left to pay.
type PreArrival struct{ Confirmation }

// Day is the day of arrival, as the subject and the first line name it.
func (p PreArrival) Day() string { return Date(p.Language, p.CheckIn, i18n.DateFull) }

// Build renders the email.
func (p PreArrival) Build(ctx context.Context) mail.Message {
	m := p.Confirmation.Build(ctx)
	m.Subject, m.View, m.Data = p.Subject, "mails.pre-arrival", p
	return m
}

// SendArrivalsReport emails the house today's arrivals: who, in which
// room, how many, their note and what is left to pay. It sends nothing
// without an email in Site settings.
func SendArrivalsReport(ctx context.Context) error {
	sys := pannier.From(ctx).System("Arrivals report")
	settings, err := sys.Single(Settings.Name).Get(ctx)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return err
	}
	day := houseDay(ctx, 0)
	key := "arrivals." + day
	to, _ := settings["email"].(string)
	if to == "" {
		return pannier.GiveUpMail(ctx, key)
	}
	r := Arrivals{Day: ToDate(day), Site: "Fernhallow House"}
	if s, _ := settings["site_name"].(string); s != "" {
		r.Site = s
	}
	for b, err := range sys.Collection(Bookings.Name).Where("check_in", pannier.Eq, day).
		Where("status", pannier.In, []string{"confirmed", "checked_in"}).Expand("room").Sort("reference").All(ctx) {
		if err != nil {
			return err
		}
		c := NewConfirmation(b, nil)
		r.Guests = append(r.Guests, Arrival{
			Reference: c.Reference, Guest: c.Guest, Room: c.Room, Guests: c.Guests, Nights: c.Nights,
			Note: strings.TrimSpace(fmt.Sprint(orEmpty(b["arrival_note"]))), Balance: c.Balance,
		})
	}
	// Its basis is what it says: a report kept unsent while a stay
	// changed, or a balance, is made again.
	said, err := json.Marshal(r)
	if err != nil {
		return err
	}
	sum := sha256.Sum256(said)
	_, err = pannier.SendMailOnce(ctx, pannier.MailDelivery{Key: key, To: mail.Addr(to, r.Site), Basis: hex.EncodeToString(sum[:]), Make: func() (mail.Mailable, error) { return r, nil }})
	return err
}

func orEmpty(v any) any {
	if v == nil {
		return ""
	}
	return v
}

// Arrivals is the arrivals report (resources/views/mails/arrivals.html),
// for the house, not guests: its words are in its view, in English.
type Arrivals struct {
	Site   string
	Day    time.Time
	Guests []Arrival
}

// Arrival is a stay in the report.
type Arrival struct {
	Reference, Guest, Room string
	Guests, Nights         int
	Note, Balance          string
}

// Pounds writes an amount as the emails do.
func (Arrivals) Pounds(amount string) string { return Pounds(Languages[0].Code, amount) }

// Build renders the report.
func (a Arrivals) Build(ctx context.Context) mail.Message {
	subject := fmt.Sprintf("Arrivals %s: %d", a.Day.Format("Mon 2 Jan"), len(a.Guests))
	if len(a.Guests) == 1 {
		subject = fmt.Sprintf("Arrivals %s: 1 booking", a.Day.Format("Mon 2 Jan"))
	} else {
		subject += " bookings"
	}
	return mail.Message{Subject: subject, View: "mails.arrivals", Data: a}
}

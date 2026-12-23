package handlers

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/queue"
	"go.laravel.com/rate"
	"go.laravel.com/urls"
	"go.laravel.com/web"

	"github.com/panniercms/pannier"
	"github.com/panniercms/pannier/i18n"
	"github.com/panniercms/pannier/payments"
	"github.com/panniercms/pannier/store"

	"github.com/panniercms/pannier/starters/fernhallow/content"
)

// The payment's edge: the deposit's checkout and the guest's "Choose other
// dates". The provider's webhook, and what a payment leads to, are
// Pannier's payments' (content/holds.go).

// Pay opens a checkout with the payment provider for the deposit of a
// held booking, as its quote has it, at the booking's revision the guest's
// signed address is for (Pannier records the checkout with it, and refuses
// a booking changed since), and sends the guest to its page. The guest
// comes back to the booking's page, whose address is for that revision
// too, so a booking changed meanwhile shows them nothing. A booking no
// longer held, changed, or with a payment not settled or a refund not
// done, goes back to its page, which says why.
func Pay(r *web.Request) *web.Response {
	b, res := stayBooking(r)
	if res != nil {
		return res
	}
	ref, _ := b["reference"].(string)
	until := content.ToTime(b["hold_expires_at"])
	if b["status"] != "held" || !date.Now(r).Before(until) {
		return backToStay(r, b)
	}
	room, _ := b["room"].(map[string]any)
	success, err := content.GuestLink(r, "book.stay", b, "payment", "done")
	if err != nil {
		return web.Fail(err)
	}
	failure, err := content.GuestLink(r, "book.stay", b, "payment", "failed")
	if err != nil {
		return web.Fail(err)
	}
	site := "Fernhallow House"
	if l, err := newLayout(r, nil, false); err == nil {
		site = l.SiteName()
	}
	about, err := text(r, "pay_about", "room", room["name"], "reference", ref, "date", content.Date(pannier.LocaleOf(r), content.ToDate(b["check_in"]), i18n.DateMedium))
	if err != nil {
		return web.Fail(err)
	}
	checkout, err := content.BookingPayments.OpenCheckout(r, b["id"].(string), int(toNumber(b["revision"])), payments.Checkout{
		Merchant: site, SuccessURL: success, CancelURL: failure,
		Description: about,
	})
	if errors.Is(err, payments.ErrNotPayable) {
		// Never a second payment while one is not settled, or its refund
		// not done: the page says how it stands.
		return backToStay(r, b)
	} else if err != nil {
		return web.Fail(err)
	}
	return web.Redirect(checkout).WithStatus(http.StatusSeeOther)
}

// Release gives up a held booking for the guest who chooses other dates,
// at the booking's revision their address is for: it tells the booking's
// process, which releases the room (or releases it here, with no process
// to tell) if the booking is still at that revision, and sends the guest
// to the first step with the same stay.
func Release(r *web.Request) *web.Response {
	b, res := stayBooking(r)
	if res != nil {
		return res
	}
	if b["status"] == "held" {
		if err := content.BookingPayments.GiveUp(r, b["id"].(string), int(toNumber(b["revision"]))); err != nil {
			return web.Fail(err)
		}
	}
	ask := Ask{CheckIn: content.ToDate(b["check_in"]), CheckOut: content.ToDate(b["check_out"]), Guests: int(toNumber(b["guests"]))}
	return web.Redirect(ask.Link(sitePath(r, "/book"))).WithStatus(http.StatusSeeOther)
}

// LinkPage is the page of a booking's address that has run out.
type LinkPage struct {
	Layout
	Reference string
	// Renew says the guest may ask for a new link (a confirmed stay), at
	// Action; Sent that they just did.
	Renew, Sent bool
	Action      string
}

// linkExpired answers a booking's address that has run out, which says
// so, and offers to email a confirmed stay's guest a new one.
func linkExpired(r *web.Request, b store.Record, sent bool) *web.Response {
	title, err := text(r, "link_title")
	if err != nil {
		return web.Fail(err)
	}
	seo, err := seoPage(r, title, "", true)
	if err != nil {
		return web.Fail(err)
	}
	p := LinkPage{Reference: fmt.Sprint(b["reference"]), Sent: sent, Action: r.URL.RequestURI()}
	// From the page's own address only: an old Pay or Release form's is
	// signed for its own path.
	p.Renew = renewable(r, b) && strings.HasSuffix(r.URL.Path, "/book/stay/"+p.Reference)
	if p.Layout, err = newLayout(r, seo, false); err != nil {
		return web.Fail(err)
	}
	p.Section = "book"
	return web.View("book.link", p).WithStatus(http.StatusGone).
		WithHeader("Cache-Control", "no-store").WithHeader("Referrer-Policy", "no-referrer")
}

// renewable reports whether a booking's guest may ask for a new link: a
// confirmed stay's, whose confirmation carries one, until the day it ends.
func renewable(r *web.Request, b store.Record) bool {
	today := date.Now(r).In(time.Local).Format(time.DateOnly)
	return (b["status"] == "confirmed" || b["status"] == "checked_in") && content.ToDate(b["check_out"]).Format(time.DateOnly) >= today
}

// The new links a guest may ask for: for a booking, one every ten minutes
// and three a day; for an email address, five a day, whatever bookings it
// has.
var (
	renewPerBooking = []rate.Limit{rate.Per(1, 10*time.Minute), rate.PerDay(3)}
	renewPerEmail   = rate.PerDay(5)
)

// RenewLink emails a new link to a confirmed stay's guest, from the page of
// an address that has run out (POST to the same address): the
// confirmation again, to the email the booking has, within the limits
// above; beyond them the page says the same, and nothing is sent. Only a
// genuine address, for the booking as it is now, may ask.
func RenewLink(r *web.Request) *web.Response {
	if err := urls.Verify(r, r.URL); err == nil {
		return web.Redirect(r.URL.RequestURI()).WithStatus(http.StatusSeeOther)
	}
	b, res := stayBooking(r)
	if b == nil {
		return res
	}
	if !renewable(r, b) || !strings.HasSuffix(r.URL.Path, "/book/stay/"+fmt.Sprint(b["reference"])) {
		return linkExpired(r, b, false)
	}
	id := b["id"].(string)
	if ok, err := allowed(r, "fernhallow.renew.booking."+id, renewPerBooking[0], renewPerBooking[1:]...); err != nil || !ok {
		return orFail(err, linkExpired(r, b, true))
	}
	email := sha256.Sum256([]byte(strings.ToLower(strings.TrimSpace(fmt.Sprint(b["guest_email"])))))
	if ok, err := allowed(r, "fernhallow.renew.email."+hex.EncodeToString(email[:12]), renewPerEmail); err != nil || !ok {
		return orFail(err, linkExpired(r, b, true))
	}
	if _, err := queue.Dispatch(r, content.SendConfirmation{BookingID: id, Resend: "renew." + newKey()}); err != nil {
		return web.Fail(err)
	}
	return linkExpired(r, b, true)
}

// allowed counts an attempt against limits, and reports whether it is
// within them.
func allowed(r *web.Request, key string, limit rate.Limit, more ...rate.Limit) (bool, error) {
	_, err := rate.Attempt(r, key, limit, more...)
	if _, over := errors.AsType[*rate.TooManyAttemptsError](err); over {
		return false, nil
	}
	return err == nil, err
}

// orFail is res, or the error's page.
func orFail(err error, res *web.Response) *web.Response {
	if err != nil {
		return web.Fail(err)
	}
	return res
}

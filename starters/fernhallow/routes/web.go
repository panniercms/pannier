// Package routes holds the site's routes. Pannier adds its admin, API,
// sitemaps and robots.txt itself.
package routes

import (
	"go.laravel.com/config"
	"go.laravel.com/middleware"
	"go.laravel.com/rate"
	"go.laravel.com/routing"

	"github.com/panniercms/pannier/starters/fernhallow/content"
	"github.com/panniercms/pannier/starters/fernhallow/handlers"
)

// Web registers the site's pages: the home page, the rooms, the booking
// steps (handlers/booking.go) and, as the fallback, the pages at their
// slug, such as /breakfast. Records' _url leads here (Site in
// content/content.go), so canonical links and the sitemap match.
func Web(route *routing.Router, _ *config.Config) {
	// Each page exists in every language: LocalizedRoutes registers these
	// once per locale, English at /book and French at /fr/book, named fr.book
	// (Pannier's docs/localisation.md). A handler reads the page's language
	// with pannier.LocaleOf(r).
	content.Pannier.LocalizedRoutes(route, pages)
	// A made-up booking site's calendar for the demo's Riverside room,
	// which the seed imports (handlers/calendar.go). Remove it with the
	// demo content.
	route.Get("/calendars/moorland-stays.ics", handlers.SampleCalendar).Name("calendars.sample")
	// Pages are at their slug from the root, such as /breakfast, so they
	// are the fallback: a route like /{slug} would hide the files in
	// public/, which are served before the fallback. An address that is
	// not a page gets the site's 404 page, in the address's language.
	route.Fallback(handlers.Page)
}

// pages are the site's pages with routes of their own.
func pages(route *routing.Router) {
	route.Get("/", handlers.Home).Name("home")
	route.Get("/rooms", handlers.Rooms).Name("rooms")
	route.Get("/rooms/{slug}", handlers.Room).Name("room")
	route.Get("/book", handlers.Book).Name("book")
	route.Get("/book/rooms", handlers.BookRooms).Name("book.rooms")
	route.Get("/book/details", handlers.BookDetails).Name("book.details")
	// Ten booking attempts a minute and thirty a day from one address is
	// plenty for a guest and little for a script. The booking handler also
	// takes at most a few bookings a day for one email.
	route.Middleware(middleware.Throttle{Limit: rate.PerMinute(10), And: []rate.Limit{rate.PerDay(30)}, Bucket: "book"}).
		Post("/book", handlers.CreateBooking).Name("book.create")
	// A booking's page, at a signed address only the guest's browser has:
	// the hold and its deposit, then the confirmation (handlers/booking.go).
	route.Get("/book/stay/{reference}", handlers.BookingPage).Name("book.stay")
	route.Middleware(middleware.Throttle{Limit: rate.PerMinute(10), Bucket: "book-pay"}).Group(func(route *routing.Router) {
		route.Post("/book/stay/{reference}/pay", handlers.Pay).Name("book.pay")
		route.Post("/book/stay/{reference}/release", handlers.Release).Name("book.release")
		// An address that has run out asks here for a new one by email.
		route.Post("/book/stay/{reference}", handlers.RenewLink).Name("book.renew")
	})
	// The payment provider's webhook, POST /webhooks/fakepay, is Pannier's
	// payments' (content/holds.go): it is authenticated by the event's
	// signature, not a session.
}

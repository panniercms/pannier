// Package bootstrap configures the application, as in every Laravel Go app.
package bootstrap

import (
	"os"
	"strings"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/db/postgres"
	"go.laravel.com/db/sqlite"

	"github.com/panniercms/pannier/payments/fakepay"

	"github.com/panniercms/pannier/starters/fernhallow/content"
	"github.com/panniercms/pannier/starters/fernhallow/database/migrations"
	"github.com/panniercms/pannier/starters/fernhallow/handlers"
	"github.com/panniercms/pannier/starters/fernhallow/resources"
	"github.com/panniercms/pannier/starters/fernhallow/routes"
)

// Options returns the application's configuration.
func Options() laravel.Options {
	return laravel.Options{
		// Pannier, and the pretend payment provider with its tables, page,
		// routes, webhook job and scheduled task: with a real provider,
		// remove fakepay.Package{} here and in content/holds.go (README,
		// "Taking real payments").
		Packages: []laravel.Package{content.Pannier, fakepay.Package{}},
		// The confirmation email, from a queued listener on each booking
		// confirmed (content/mail.go).
		Listeners: content.Listeners,
		// The queued jobs besides the listener's: the pre-arrival email.
		Jobs: []any{content.SendPreArrival{}},
		// The pre-arrival emails at 09:00 and the arrivals report at 06:00
		// (content/arrivals.go); Pannier adds the payments' sweep and
		// reconciliation. Run `go run . schedule:work` beside the server.
		Schedule: content.Schedule,
		Routes: laravel.Routes{
			Web:    routes.Web,
			Health: "/up",
		},
		Middleware: middleware,
		Views:      resources.Views,
		ViewFuncs:  handlers.ViewFuncs,
		Configure:  configure,
		Drivers:    []db.Driver{sqlite.Driver, postgres.Driver},
		Migrations: migrations.All,
	}
}

// middleware trusts the proxies TRUSTED_PROXIES names, by address or network
// with commas between. Without it, a site behind a proxy takes every visitor
// for the proxy, and https for http.
func middleware(m *laravel.Middleware, _ *config.Config) {
	if proxies := os.Getenv("TRUSTED_PROXIES"); proxies != "" {
		m.TrustedProxies = strings.Split(proxies, ",")
	}
}

// configure fills in what an empty .env leaves out, so the site runs with
// no configuration at all.
func configure(cfg *config.Config, env *config.Env) {
	if cfg.Database.URL == "" {
		// SQLite in the storage directory: no database server needed.
		cfg.Database.URL = "sqlite:storage/fernhallow.sqlite"
	}
	// How long a booking from the site is held for its deposit (content/holds.go).
	if minutes := env.Int("BOOKING_HOLD_MINUTES", 30); minutes > 0 {
		content.BookingPayments.HoldFor = time.Duration(minutes) * time.Minute
	}
	if _, set := env.Lookup("APP_CIPHER"); !set {
		// AES-256-GCM: authenticated encryption with a 256-bit key.
		cfg.App.Cipher = crypt.AES256GCM
	}
}

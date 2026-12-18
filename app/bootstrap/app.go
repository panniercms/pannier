// Package bootstrap configures the application, as in every Laravel Go app.
package bootstrap

import (
	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/db"
	"go.laravel.com/db/postgres"
	"go.laravel.com/db/sqlite"

	"app/content"
	"app/database/migrations"
	"app/database/seeders"
	"app/handlers/site"
	"app/resources"
	"app/routes"
)

// Options returns the application's configuration.
func Options() laravel.Options {
	return laravel.Options{
		Packages: []laravel.Package{content.Pannier},
		Routes: laravel.Routes{
			Web:    routes.Web,
			Health: "/up",
		},
		Views:      resources.Views,
		ViewFuncs:  site.ViewFuncs,
		Configure:  configure,
		Drivers:    []db.Driver{sqlite.Driver, postgres.Driver},
		Migrations: migrations.All,
		Seeders:    seeders.All,
		// Background work (content/background.go, docs/background.md).
		Jobs:     content.Jobs,
		Commands: []laravel.Command{content.SampleJobs{}, content.SyncFailure{}},
	}
}

// configure fills in what an empty .env leaves out, so the application runs
// with no configuration at all.
func configure(cfg *config.Config, env *config.Env) {
	if cfg.Database.URL == "" {
		// SQLite in the storage directory: no database server needed.
		cfg.Database.URL = "sqlite:storage/pannier.sqlite"
	}
	if _, set := env.Lookup("APP_CIPHER"); !set {
		// AES-256-GCM: authenticated encryption with a 256-bit key. See
		// docs/security/cryptography.md.
		cfg.App.Cipher = cipherAES256GCM
	}
	if _, set := env.Lookup("MAIL_MAILER"); !set {
		// Mail is set up in the admin's Mail tool (ADR 0035), with fields
		// the environment sets locked. Until a connection is chosen, a
		// local environment writes emails to the log and others send none.
		cfg.Mail.Mailer = "pannier"
	}
	if cfg.App.Key == "" {
		if path := env.String("PANNIER_KEY_FILE", ""); path != "" {
			cfg.App.Key = keyFromFile(path, cfg.App.Cipher)
		}
	}
}

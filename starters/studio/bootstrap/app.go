// Package bootstrap configures the application, as in every Laravel Go app.
package bootstrap

import (
	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/db/postgres"
	"go.laravel.com/db/sqlite"

	"github.com/panniercms/pannier/starters/studio/content"
	"github.com/panniercms/pannier/starters/studio/database/migrations"
	"github.com/panniercms/pannier/starters/studio/handlers"
	"github.com/panniercms/pannier/starters/studio/resources"
	"github.com/panniercms/pannier/starters/studio/routes"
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
		ViewFuncs:  handlers.ViewFuncs,
		Configure:  configure,
		Drivers:    []db.Driver{sqlite.Driver, postgres.Driver},
		Migrations: migrations.All,
	}
}

// configure fills in what an empty .env leaves out, so the site runs with
// no configuration at all.
func configure(cfg *config.Config, env *config.Env) {
	if cfg.Database.URL == "" {
		// SQLite in the storage directory: no database server needed.
		cfg.Database.URL = "sqlite:storage/studio.sqlite"
	}
	if _, set := env.Lookup("APP_CIPHER"); !set {
		// AES-256-GCM: authenticated encryption with a 256-bit key.
		cfg.App.Cipher = crypt.AES256GCM
	}
}

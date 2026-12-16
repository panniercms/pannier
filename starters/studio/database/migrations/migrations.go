// Package migrations lists the application's own migrations.
//
// Pannier's tables (users, versions, seeds) come from the Pannier package,
// and collection tables from `pannier:migrate`, which plans changes from
// content/content.go. Add migrations here for tables of your own.
package migrations

import "go.laravel.com/db"

// All lists the application's migrations.
var All = []db.Migration{}

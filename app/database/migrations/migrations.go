// Package migrations lists the application's own migrations.
//
// Pannier's tables (users, tokens, versions) come from the Pannier package,
// and collection tables come from `pannier:migrate`, which plans changes from
// the models. Add migrations here for tables of your own.
package migrations

import "go.laravel.com/db"

// All lists the application's migrations.
var All = []db.Migration{}

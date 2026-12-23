package store

import (
	"database/sql/driver"
	"strings"

	"go.laravel.com/db"
	"modernc.org/sqlite"
)

// Text search ignores case in every script, on SQLite and PostgreSQL
// alike. SQLite's own lower() and LIKE fold only ASCII letters, so on
// SQLite both sides of a search are folded by pannier_fold, a function this
// package registers with the SQLite driver; PostgreSQL folds them with
// lower(), which follows the database's locale. Both then turn a final
// sigma (ς) into σ, since lower('Σ') is σ wherever the letter stands, so
// "ΛΌΓΟΣ" and "λόγος" match. Accents are kept: "é" does not match "e",
// nor "ή" "η", as PostgreSQL has no accent folding without the unaccent
// extension. Nothing is stored folded; the fold is in the query.

// foldFunction is the name of the SQLite function that folds text.
const foldFunction = "pannier_fold"

func init() {
	// The driver adds the function to every connection it opens from now
	// on, so it is registered before Pannier opens any.
	sqlite.MustRegisterDeterministicScalarFunction(foldFunction, 1, func(_ *sqlite.FunctionContext, args []driver.Value) (driver.Value, error) {
		switch v := args[0].(type) {
		case string:
			return foldText(v), nil
		case []byte:
			return foldText(string(v)), nil
		default: // NULL and numbers have no case
			return v, nil
		}
	})
}

// foldText is pannier_fold's fold: lower case, and σ for a final sigma.
func foldText(s string) string {
	return strings.ReplaceAll(strings.ToLower(s), "ς", "σ")
}

// foldSQL returns the SQL that folds expr, an expression or a placeholder,
// for dialect d.
func foldSQL(d db.Dialect, expr string) string {
	if d == db.SQLite {
		return foldFunction + "(" + expr + ")"
	}
	return "translate(lower(" + expr + "), 'ς', 'σ')"
}

// foldedLike returns a condition that expr matches pattern, ignoring case,
// for dialect d. The pattern escapes its wildcards with a backslash
// (escapeLike); SQLite's LIKE has no escape character unless it is given
// one.
func foldedLike(d db.Dialect, expr string) string {
	return foldSQL(d, expr) + " like " + foldSQL(d, "?") + ` escape '\'`
}

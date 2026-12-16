// Package lang holds the admin's labels for what the content package writes
// in Go, one JSON file per admin language, named by its tag. en.json gives
// the bookings' statuses English labels ("Checked in" for checked_in); the
// value stored and sent stays the same. Pannier reads them through
// Config.AdminTranslations (ADR 0036). Add a language with
// `go run . pannier:translations --lang fr`, which writes lang/fr.json with
// every label in English for a translator.
package lang

import "embed"

// Files are the translation files.
//
//go:embed *.json
var Files embed.FS

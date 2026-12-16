// Package lang holds the translations of the labels the content package
// writes in Go (collection and field names, help, section titles, select
// options), one JSON file per admin language, named by its tag: fr.json
// is French, de.json German and es.json Spanish. Pannier reads them
// through Config.AdminTranslations (ADR 0036); a label a file lacks shows
// as written. Add a language with `go run . pannier:translations --lang
// it`, which writes lang/it.json with every label in English for a
// translator; run it again after adding fields to add their keys.
package lang

import "embed"

// Files are the translation files.
//
//go:embed *.json
var Files embed.FS

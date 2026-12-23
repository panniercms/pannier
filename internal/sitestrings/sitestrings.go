// Package sitestrings keeps what the string translation screen (ADR 0046)
// needs beside the site strings themselves (ADR 0040): for each language
// and string, a hash of the source text its translation was saved
// against, so the screen can say "Source changed" once the source moves
// on. The strings stay in their single, with their versions, unchanged.
//
// The source of a string in a language is the default language's written
// text, or the string's default from Go when nothing is written; in the
// default language itself, and on a site without locales, it is the
// default from Go.
//
// It also records which collections pannier/sitestrings returned, which
// holds the public names. It does not import the HTTP layer: the admin
// (internal/adminui) and Pannier's write hook (the root package) both use
// it.
package sitestrings

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"maps"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"go.laravel.com/db"
	lschema "go.laravel.com/schema"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/internal/brand"
	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/internal/version"
	"github.com/panniercms/pannier/schema"
)

// Table holds the source hashes: one row per language and string that has
// a translation saved since the table was made.
var Table = brand.Table("string_sources")

// Migration creates Table. The key is the language's code and the string's
// name, joined by a colon, which neither may hold; the code is empty on a
// site without locales.
var Migration = db.Migration{
	Name: "2026_12_11_000200_create_pannier_string_sources_table",
	Run: func(ctx context.Context) error {
		return lschema.Create(ctx, Table, func(table *lschema.Blueprint) {
			table.String("id").Length(191).Primary()
			table.String("locale").Length(35)
			table.String("name").Length(150)
			table.String("source_hash").Length(64)
			table.Timestamp("updated_at")
		})
	},
}

// Hash is the hash of a source text, as Table keeps it.
func Hash(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:])
}

func key(locale, name string) string { return locale + ":" + name }

// AllSources returns every source hash kept, by locale and string name.
func AllSources(ctx context.Context) (map[string]map[string]string, error) {
	var rows []struct {
		Locale string `db:"locale"`
		Name   string `db:"name"`
		Hash   string `db:"source_hash"`
	}
	if err := db.Table(Table).Select("locale", "name", "source_hash").GetInto(ctx, &rows); err != nil {
		return nil, err
	}
	out := map[string]map[string]string{}
	for _, row := range rows {
		if out[row.Locale] == nil {
			out[row.Locale] = map[string]string{}
		}
		out[row.Locale][row.Name] = row.Hash
	}
	return out, nil
}

// Remember keeps, for each string in sources, the source text its
// translation in locale now stands on.
func Remember(ctx context.Context, locale string, sources map[string]string) error {
	if len(sources) == 0 {
		return nil
	}
	now := time.Now().UTC()
	rows := make([]db.Values, 0, len(sources))
	for _, name := range slices.Sorted(maps.Keys(sources)) {
		rows = append(rows, db.Values{
			"id": key(locale, name), "locale": locale, "name": name,
			"source_hash": Hash(sources[name]), "updated_at": now,
		})
	}
	_, err := db.Table(Table).Upsert(ctx, rows, []string{"id"}, []string{"source_hash", "updated_at"})
	return err
}

// Forget drops what is kept for names in locale: their translations were
// emptied.
func Forget(ctx context.Context, locale string, names []string) error {
	if len(names) == 0 {
		return nil
	}
	ids := make([]string, len(names))
	for i, name := range names {
		ids[i] = key(locale, name)
	}
	_, err := db.Table(Table).WhereIn("id", ids).Delete(ctx)
	return err
}

// --- What is written ------------------------------------------------------------

// Written is what the strings record holds, by locale and string name:
// only what an editor wrote, never a default. On a site without locales
// the one locale is "".
type Written struct {
	// Default is the default locale's code, "" without locales.
	Default string
	texts   map[string]map[string]string
}

// Text is what is written for name in locale, "" for nothing.
func (w Written) Text(locale, name string) string { return w.texts[locale][name] }

// Source is the text a translation of f into locale is made from: in the
// default locale the default from Go, in another the default locale's
// written text, else the default from Go.
func (w Written) Source(f *schema.Field, locale string) string {
	if locale != w.Default {
		if text := w.Text(w.Default, f.Name); text != "" {
			return text
		}
	}
	text, _ := f.ReadDefault.(string)
	return text
}

// Read reads what is written in the strings record id of c, in every
// locale, as p. An empty id, for a record not yet made, reads as nothing
// written.
func Read(ctx context.Context, st *store.Store, p access.Principal, c *schema.Collection, id string) (Written, error) {
	reg := st.Registry()
	w := Written{Default: reg.DefaultLocale(), texts: map[string]map[string]string{}}
	if id == "" {
		return w, nil
	}
	opts := store.ReadOptions{NoFallback: true}
	if c.IsLocalized() {
		opts = store.ReadOptions{Locale: schema.AllLocales}
	} else {
		w.Default = ""
	}
	record, err := st.Get(ctx, p, c.Name, id, opts)
	if err != nil {
		return w, err
	}
	put := func(locale, name string, v any) {
		text, _ := v.(string)
		if text == "" {
			return
		}
		if w.texts[locale] == nil {
			w.texts[locale] = map[string]string{}
		}
		w.texts[locale][name] = text
	}
	for _, f := range c.Fields {
		switch v := record[f.Name].(type) {
		case store.ByLocale:
			for code, text := range v {
				put(code, f.Name, text)
			}
		case map[string]any:
			for code, text := range v {
				put(code, f.Name, text)
			}
		default:
			put(w.Default, f.Name, v)
		}
	}
	return w, nil
}

// --- Keeping the hashes on every save ----------------------------------------

// AfterSave keeps the source hashes in step with a save of the strings
// record, whichever way it was made (the string screen, the record's form,
// the API, a restore): each string the save wrote in a locale now stands
// on its current source, and one it emptied has no translation to keep.
// It runs as a BeforeCommit hook, inside the save's transaction.
func AfterSave(ctx context.Context, st *store.Store, e store.Event) error {
	if e.Op != version.Created && e.Op != version.Updated {
		return nil
	}
	c := e.Collection
	id, _ := e.Record["id"].(string)
	if id == "" || len(e.Changed) == 0 {
		return nil
	}
	w, err := Read(ctx, st, access.SystemPrincipal("Pannier"), c, id)
	if err != nil {
		return err
	}
	keep := map[string]map[string]string{}
	drop := map[string][]string{}
	for _, entry := range e.Changed {
		name, locale := entry, w.Default
		if c.IsLocalized() {
			var ok bool
			if name, locale, ok = strings.Cut(entry, "."); !ok {
				continue
			}
		}
		f := c.Field(name)
		if f == nil {
			continue
		}
		if w.Text(locale, name) == "" {
			drop[locale] = append(drop[locale], name)
			continue
		}
		if keep[locale] == nil {
			keep[locale] = map[string]string{}
		}
		keep[locale][name] = w.Source(f, locale)
	}
	for _, locale := range slices.Sorted(maps.Keys(keep)) {
		if err := Remember(ctx, locale, keep[locale]); err != nil {
			return err
		}
	}
	for _, locale := range slices.Sorted(maps.Keys(drop)) {
		if err := Forget(ctx, locale, drop[locale]); err != nil {
			return err
		}
	}
	return nil
}

// --- Placeholders -----------------------------------------------------------------

var placeholder = regexp.MustCompile(`\{([A-Za-z_][A-Za-z0-9_]*)\}`)

// Placeholders lists the {name} placeholders of text, each once, in order.
func Placeholders(text string) []string {
	var out []string
	for _, m := range placeholder.FindAllStringSubmatch(text, -1) {
		if !slices.Contains(out, m[1]) {
			out = append(out, m[1])
		}
	}
	return out
}

// PlaceholderProblems compares a translation's placeholders with its
// source's: missing are in the source but not the translation, unknown in
// the translation but not the source (a misspelling, usually). An empty
// translation has none.
func PlaceholderProblems(source, translation string) (missing, unknown []string) {
	if translation == "" {
		return nil, nil
	}
	want, have := Placeholders(source), Placeholders(translation)
	for _, name := range want {
		if !slices.Contains(have, name) {
			missing = append(missing, name)
		}
	}
	for _, name := range have {
		if !slices.Contains(want, name) {
			unknown = append(unknown, name)
		}
	}
	return missing, unknown
}

// provided remembers the collections pannier/sitestrings returned, so an
// application may rename one and Pannier still knows it.
var provided sync.Map

// Provide records that c is a strings collection pannier/sitestrings
// returned.
func Provide(c *schema.Collection) { provided.Store(c, true) }

// Provided reports whether c is a collection Provide recorded.
func Provided(c *schema.Collection) bool {
	if c == nil {
		return false
	}
	_, ok := provided.Load(c)
	return ok
}

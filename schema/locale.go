package schema

import (
	"fmt"
	"slices"
	"strings"

	"golang.org/x/text/language"
)

// Content localisation (ADR 0029). A field marked Localized has a value per
// locale; every other field is shared by all locales. The default locale's
// values live in the collection's own columns, every other locale's in the
// collection's locales table (LocalesTable).

// Locale is a language, or a language in a region, that content is written
// in.
type Locale struct {
	// Code is a BCP 47 tag in its canonical form, such as "el", "de" or
	// "pt-BR". It appears in URLs (?locale=de) and in responses.
	Code string
	// Label names the locale for editors. It is shown as written, so the
	// locale's own name ("Deutsch", "Ελληνικά") is recommended. It
	// defaults to Code.
	Label string
	// Fallback is the code of the locale whose value a field shows while
	// it has none in this one. Empty means the default locale; NoFallback
	// means none, so an untranslated field reads as null.
	Fallback string
}

// NoFallback, as a Locale's Fallback, turns falling back off for that
// locale. A required field is then required in it too, once a record has
// it.
const NoFallback = "-"

// LocaleSettings are the content locales of an application. The pannier
// package fills them from pannier.Config.Locales and DefaultLocale.
type LocaleSettings struct {
	Locales []Locale
	// Default is the code of the locale whose values the collections' own
	// columns hold, and which reads return without ?locale. It defaults to
	// the first locale. Choose it once: changing it later rewrites data.
	Default string
}

// AllLocales is the locale of a read or write that takes every locale at
// once (?locale=*): localized fields are objects keyed by locale code.
const AllLocales = "*"

// maxFallbackHops is how many locales a chain may hold after the one asked
// for: de-AT, de, en is two.
const maxFallbackHops = 3

// MaxLocaleLength is the longest locale code, which the locales tables'
// locale column holds.
const MaxLocaleLength = 35

// Localized gives a field a value per locale (ADR 0029). Values of other
// locales fall back along each locale's chain while they are missing:
//
//	schema.Text("title", schema.Required, schema.Localized)
//
// A group or blocks field is localized as a whole: each locale has its
// own list. Fields inside its items cannot be localized on their own. A
// many-to-many field has its own links in each locale (LocalesLinkTable).
func Localized(f *Field) { f.Localized = true }

// IsLocalized reports whether c has a localized field, and so a locales
// table.
func (c *Collection) IsLocalized() bool {
	return slices.ContainsFunc(c.Fields, func(f *Field) bool { return f.Localized })
}

// LocalizedFields returns c's localized fields, in order.
func (c *Collection) LocalizedFields() []*Field {
	var out []*Field
	for _, f := range c.Fields {
		if f.Localized {
			out = append(out, f)
		}
	}
	return out
}

// LocalesTable returns the table that holds the values of c's localized
// fields in every locale but the default: the collection's name and
// "__locales". A drafts collection's published copies keep theirs in
// LocalesTableOf(PublishedTable(c)).
func LocalesTable(c *Collection) string { return LocalesTableOf(c.Name) }

// LocalesTableOf returns the locales table of the records in table.
func LocalesTableOf(table string) string { return table + localesSuffix }

const localesSuffix = "__locales"

// LocalesLinkTable returns the table that holds a localized many-to-many
// field's links in every locale but the default, whose links stay in
// LinkTable: the locales table's name, "__" and the field's, such as
// articles__locales__tags (ADR 0029). A row is a record, a locale, a
// target and its position. The field's column in the locales table marks
// the locales that have a list of their own, an empty one included.
func LocalesLinkTable(c *Collection, f *Field) string { return LocalesLinkTableOf(c.Name, f) }

// LocalesLinkTableOf returns the locales link table of a many-to-many
// field for the records in table: a drafts collection's published copies
// keep theirs in LocalesLinkTableOf(PublishedTable(c), f).
func LocalesLinkTableOf(table string, f *Field) string {
	return LocalesTableOf(table) + "__" + f.Name
}

// Locales returns the content locales in the order they were configured,
// or none.
func (r *Registry) Locales() []Locale { return slices.Clone(r.locales) }

// DefaultLocale returns the default locale's code, or "" when there are no
// locales.
func (r *Registry) DefaultLocale() string { return r.defaultLocale }

// LocaleCodes returns the locale codes in order.
func (r *Registry) LocaleCodes() []string {
	codes := make([]string, len(r.locales))
	for i, l := range r.locales {
		codes[i] = l.Code
	}
	return codes
}

// Locale returns the locale with this code.
func (r *Registry) Locale(code string) (Locale, bool) {
	for _, l := range r.locales {
		if l.Code == code {
			return l, true
		}
	}
	return Locale{}, false
}

// LocaleLabel returns the label of the locale with this code, or the code.
func (r *Registry) LocaleLabel(code string) string {
	if l, ok := r.Locale(code); ok {
		return l.Label
	}
	return code
}

// Chain returns the locales a localized field's value is looked up in for
// code, in order: code, then its fallbacks, ending at the default locale
// unless a locale on the way has NoFallback. Without fallback it is code
// alone. An unknown code has no chain.
func (r *Registry) Chain(code string, fallback bool) []string {
	l, ok := r.Locale(code)
	if !ok {
		return nil
	}
	chain := []string{code}
	for fallback && l.Code != r.defaultLocale && l.Fallback != NoFallback {
		next := l.Fallback
		if next == "" {
			next = r.defaultLocale
		}
		if l, ok = r.Locale(next); !ok || slices.Contains(chain, next) {
			break
		}
		chain = append(chain, next)
	}
	return chain
}

// setLocales checks the locales and keeps them.
func (r *Registry) setLocales(s LocaleSettings) error {
	if len(s.Locales) == 0 {
		if s.Default != "" {
			return fmt.Errorf("default locale %q is not one of the locales; list it in Locales", s.Default)
		}
		return nil
	}
	seen := map[string]bool{}
	for _, l := range s.Locales {
		tag, err := language.Parse(l.Code)
		switch {
		case l.Code == "" || err != nil:
			return fmt.Errorf("locale %q: the code must be a BCP 47 language tag, such as en, el or pt-BR", l.Code)
		case tag.String() != l.Code:
			return fmt.Errorf("locale %q: write the code as %s", l.Code, tag.String())
		case len(l.Code) > MaxLocaleLength:
			return fmt.Errorf("locale %q: the code may be at most %d characters long", l.Code, MaxLocaleLength)
		case seen[strings.ToLower(l.Code)]:
			return fmt.Errorf("locale %q is listed twice", l.Code)
		}
		seen[strings.ToLower(l.Code)] = true
		if l.Label == "" {
			l.Label = l.Code
		}
		r.locales = append(r.locales, l)
	}
	r.defaultLocale = s.Default
	if r.defaultLocale == "" {
		r.defaultLocale = r.locales[0].Code
	}
	if _, ok := r.Locale(r.defaultLocale); !ok {
		return fmt.Errorf("default locale %q is not one of the locales; list it in Locales", r.defaultLocale)
	}
	for _, l := range r.locales {
		switch {
		case l.Fallback == "" || l.Fallback == NoFallback:
		case l.Code == r.defaultLocale:
			return fmt.Errorf("locale %q is the default locale, which falls back to nothing; remove its Fallback", l.Code)
		case l.Fallback == l.Code:
			return fmt.Errorf("locale %q falls back to itself", l.Code)
		default:
			if _, ok := r.Locale(l.Fallback); !ok {
				return fmt.Errorf("locale %q falls back to %q, which is not one of the locales", l.Code, l.Fallback)
			}
		}
	}
	for _, l := range r.locales {
		chain := []string{l.Code}
		for at := l; at.Code != r.defaultLocale && at.Fallback != NoFallback; {
			next := cmpOr(at.Fallback, r.defaultLocale)
			if slices.Contains(chain, next) {
				return fmt.Errorf("locale %q: its fallbacks go round in a circle (%s)", l.Code, strings.Join(append(chain, next), " → "))
			}
			chain = append(chain, next)
			at, _ = r.Locale(next)
		}
		if len(chain)-1 > maxFallbackHops {
			return fmt.Errorf("locale %q falls back through %d locales (%s); at most %d are allowed", l.Code, len(chain)-1, strings.Join(chain, " → "), maxFallbackHops)
		}
	}
	return nil
}

// checkLocalized checks c's localized fields against the locales.
func (r *Registry) checkLocalized(c *Collection) error {
	for _, it := range c.ItemFields() {
		if it.Field.Localized {
			return fmt.Errorf("collection %q, field %q: a field inside the items of a group or blocks field cannot be localized on its own; localize the whole %s field", c.Name, it.Path, it.List.Name)
		}
	}
	if !c.IsLocalized() {
		return nil
	}
	if len(r.locales) == 0 {
		f := c.LocalizedFields()[0]
		return fmt.Errorf("collection %q, field %q: schema.Localized needs content locales; list them in pannier.Config.Locales", c.Name, f.Name)
	}
	if f := c.Field("locales"); f != nil {
		return fmt.Errorf("collection %q, field %q: in a collection with localized fields, %s is the locales table; call the field something else", c.Name, f.Name, LocalesTable(c))
	}
	if t := LocalesTable(c); len(t) > 63 {
		return fmt.Errorf("collection %q: its locales table %q would be longer than 63 characters; shorten the name", c.Name, t)
	}
	if t := LocalesTableOf(PublishedTable(c)); c.Drafts && len(t) > 63 {
		return fmt.Errorf("collection %q: its published locales table %q would be longer than 63 characters; shorten the name", c.Name, t)
	}
	for _, f := range c.Fields {
		// Its link table would be the locales link table of another field.
		if !f.HasColumn() && strings.HasPrefix(f.Name, "locales__") {
			return fmt.Errorf("collection %q, field %q: in a collection with localized fields, %s is the name of a locales link table; call the field something else", c.Name, f.Name, LinkTable(c, f))
		}
	}
	for _, f := range c.LocalizedFields() {
		where := fmt.Sprintf("collection %q, field %q", c.Name, f.Name)
		switch {
		case !f.HasColumn():
			if t := LocalesLinkTable(c, f); len(t) > 63 {
				return fmt.Errorf("%s: its locales link table %q would be longer than 63 characters; shorten the collection or field name", where, t)
			}
			if t := LocalesLinkTableOf(PublishedTable(c), f); c.Drafts && len(t) > 63 {
				return fmt.Errorf("%s: its published locales link table %q would be longer than 63 characters; shorten the collection or field name", where, t)
			}
		case f.Kind == KindSlug && f.Source != "":
			if source := c.Field(f.Source); source != nil && !source.Localized {
				return fmt.Errorf("%s: a localized slug needs a localized source; mark %s Localized too, or keep the slug shared", where, f.Source)
			}
		}
	}
	return nil
}

func cmpOr(s, fallback string) string {
	if s == "" {
		return fallback
	}
	return s
}

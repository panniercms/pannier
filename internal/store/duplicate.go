package store

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"unicode/utf8"

	"go.laravel.com/db"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/i18n"
	"github.com/panniercms/pannier/internal/version"
	"github.com/panniercms/pannier/schema"
)

// Duplicating records (docs/duplicating.md). A copy is an ordinary new
// record, made by the same create as one an editor types in: permission,
// validation, hooks, the write and its version, in the caller's
// transaction. In a collection with drafts it starts as a draft. What a
// copy cannot keep is changed so the create does not fail on it:
//
//   - the title gets the words of CopyTitle ("About (copy)"), in each
//     locale for a localized title;
//   - a unique slug, and a tree's slug (unique among siblings), get
//     "-copy", or "-copy-2" and so on, made from the original's slug so
//     it reads like it in every language and script;
//   - other unique values are left empty.
//
// Hooks see Event.CopyOf, so a collection whose records cannot have twins
// (redirects) can refuse a copy with a reason.

// MaxDuplicate is the most records one Duplicate copies: a page and its
// subpages.
const MaxDuplicate = 500

// DuplicateOptions say how Duplicate copies a record.
type DuplicateOptions struct {
	// Subpages copies, in a tree collection, the record's descendants
	// too, keeping their places under the new copy. They keep their titles
	// and slugs: under a new parent nothing else has their paths.
	Subpages bool
	// CopyTitle returns the copy's title in a locale: the locale's code
	// for a localized title, "" for one that is not. Nil writes
	// "<title> (copy)". Duplicate shortens title first when the result
	// would be longer than the field allows.
	CopyTitle func(locale, title string) string
}

// CopyTitle is the default DuplicateOptions.CopyTitle, in English.
func CopyTitle(_, title string) string {
	return i18n.English(i18n.M("server.document.copyTitle", "title", title))
}

// Duplicate copies the record id of collection, and with Subpages its
// descendants, in one transaction and one changeset, and returns the
// copies, the record's first and its descendants after their parents. It
// reads the working copies when p may preview the collection's drafts,
// else the published ones; a descendant p cannot read is left out with
// its own descendants. A localized record is copied in every locale.
func (s *Store) Duplicate(ctx context.Context, p access.Principal, collection, id string, opts DuplicateOptions) ([]Record, error) {
	c, err := s.allow(ctx, p, access.Create, collection)
	if err != nil {
		return nil, err
	}
	if c.Single {
		return nil, NewConflictError(i18n.M("server.document.singleNoDuplicate", "collection", c.PluralLabel()))
	}
	if opts.CopyTitle == nil {
		opts.CopyTitle = CopyTitle
	}
	// Working copies of the original when p may read them: of every
	// record, or of this one when p previews its own (ADR 0043).
	preview, rule, err := s.reach(ctx, p, access.Preview, c.Name)
	if err != nil {
		return nil, err
	}
	read := ReadOptions{Draft: c.Drafts && preview.Allowed}
	if read.Draft && rule != nil && s.reachesRecord(ctx, c, rule, id) != nil {
		read.Draft = false
	}
	locale := ""
	if c.IsLocalized() && len(s.reg.Locales()) > 0 {
		locale = schema.AllLocales
		read.Locale = locale
	}
	// A copy gets the default of every field the role may not change
	// (ADR 0043), as a new record would: a role never puts a value into a
	// field it cannot change.
	fv, err := s.writeFields(ctx, p, c)
	if err != nil {
		return nil, err
	}
	ctx = version.InChangeset(ctx)
	records, err := db.TransactionValue(ctx, func(ctx context.Context) ([]Record, error) {
		original, err := s.Get(ctx, p, c.Name, id, read)
		if err != nil {
			return nil, err
		}
		id := strings.ToLower(original["id"].(string))
		order, parentOf := []string{id}, map[string]string{id: ""}
		if opts.Subpages && c.Tree {
			t, err := readSubtree(ctx, readSource(c, read.Draft), []string{id}, map[string]string{id: ""})
			if err != nil {
				return nil, err
			}
			if len(t.order) > MaxDuplicate {
				return nil, invalidField(schema.ParentField, i18n.M("server.document.tooManyToCopy", "count", len(t.order), "max", MaxDuplicate))
			}
			order, parentOf = t.order, t.parentOf
		}
		input, err := s.copyInput(ctx, c, original, opts.CopyTitle, true)
		if err != nil {
			return nil, err
		}
		s.keepLocked(fv, input, nil, nil)
		first, err := s.create(ctx, p, c, input, "", 0, locale, id)
		if err != nil {
			return nil, err
		}
		copies := []Record{first}
		copyOf := map[string]string{id: first["id"].(string)}
		for _, d := range order[1:] {
			parent, ok := copyOf[parentOf[d]]
			if !ok {
				continue // Its parent was left out, so it is too.
			}
			record, err := s.Get(ctx, p, c.Name, d, read)
			if errors.Is(err, ErrNotFound) {
				continue
			} else if err != nil {
				return nil, err
			}
			input, err := s.copyInput(ctx, c, record, opts.CopyTitle, false)
			if err != nil {
				return nil, err
			}
			s.keepLocked(fv, input, nil, nil)
			input[schema.ParentField] = parent
			copied, err := s.create(ctx, p, c, input, "", 0, locale, d)
			if err != nil {
				return nil, err
			}
			copyOf[d] = copied["id"].(string)
			copies = append(copies, copied)
		}
		return copies, nil
	})
	if err != nil {
		return nil, err
	}
	for i, r := range records {
		if records[i], err = s.decorated(ctx, p, c, r); err != nil {
			return nil, err
		}
	}
	return records, nil
}

// copyInput returns the input that creates a copy of record. top is the
// record Duplicate was asked for: its title is marked and its tree slug
// made free among its siblings. A descendant copied with it keeps both.
func (s *Store) copyInput(ctx context.Context, c *schema.Collection, record Record, copyTitle func(locale, title string) string, top bool) (map[string]any, error) {
	input := map[string]any{}
	treeSlug := c.TreeSlug()
	for _, f := range c.Fields {
		value, ok := record[f.Name]
		if !ok || value == nil {
			continue
		}
		switch {
		case f.Sequence != "":
			// Pannier numbers the copy, as any new record (ADR 0050).
		case top && f.Name == c.TitleField && (f.Kind == schema.KindText || f.Kind == schema.KindLongText):
			var failed error
			input[f.Name] = mapTexts(value, func(locale, title string) string {
				if !f.Unique {
					return withCopyTitle(locale, title, f.MaxLen(), copyTitle)
				}
				// A unique title (a tag's name) gets a number after the
				// words when a copy has them already: "Go (copy) 2".
				for n := 1; ; n++ {
					numbered := copyTitle
					if n > 1 {
						numbered = func(locale, title string) string { return fmt.Sprintf("%s %d", copyTitle(locale, title), n) }
					}
					candidate := withCopyTitle(locale, title, f.MaxLen(), numbered)
					taken, err := s.valueTaken(ctx, c, f, candidate)
					if err != nil || !taken || n >= 100 {
						failed = cmpErr(failed, err)
						return candidate
					}
				}
			})
			if failed != nil {
				return nil, failed
			}
		case f == treeSlug && top:
			taken, err := s.siblingSlugs(ctx, c, record[schema.ParentField])
			if err != nil {
				return nil, err
			}
			if v := s.freeSlugs(c, f, record, value, taken); v != nil {
				input[f.Name] = v
			}
		case f == treeSlug:
			input[f.Name] = value
		case f.Unique && f.Kind == schema.KindSlug:
			taken, err := s.takenSlugs(ctx, c, f, value)
			if err != nil {
				return nil, err
			}
			if v := s.freeSlugs(c, f, record, value, taken); v != nil {
				input[f.Name] = v
			}
		case f.SetByActions || f.SetByCode:
			// A copy starts where a new record does, at the field's
			// default: its actions have not run on it, and the hooks
			// that fill a field set by code fill the copy's in.
		case f.Unique:
			// The copy cannot keep it, and nothing tells what it should be.
		default:
			input[f.Name] = value
		}
	}
	return input, nil
}

// mapTexts applies fn to a text value, or to each locale's of a localized
// value read in every locale, leaving empty ones as they are.
func mapTexts(value any, fn func(locale, text string) string) any {
	if byLocale, ok := value.(ByLocale); ok {
		out := ByLocale{}
		for code, v := range byLocale {
			out[code] = v
			if text, _ := v.(string); strings.TrimSpace(text) != "" {
				out[code] = fn(code, text)
			}
		}
		return out
	}
	text, _ := value.(string)
	if strings.TrimSpace(text) == "" {
		return value
	}
	return fn("", text)
}

// withCopyTitle returns copyTitle(locale, title), shortening title (at a
// space when it can) so the result has at most limit characters (no limit
// when limit is zero).
func withCopyTitle(locale, title string, limit int, copyTitle func(locale, title string) string) string {
	out := copyTitle(locale, title)
	if limit <= 0 || utf8.RuneCountInString(out) <= limit {
		return out
	}
	room := limit - utf8.RuneCountInString(copyTitle(locale, ""))
	if room < 1 {
		return title
	}
	return copyTitle(locale, shorten(title, room))
}

// shorten cuts s to at most n characters, at the last whole word that fits
// when there is one.
func shorten(s string, n int) string {
	runes := []rune(s)
	if len(runes) <= n {
		return s
	}
	cut := string(runes[:n+1])
	if at := strings.LastIndex(cut, " "); at > 0 {
		cut = cut[:at]
	} else {
		cut = string(runes[:n])
	}
	return strings.TrimSpace(cut)
}

// copySlug is what a copy's slug gets after the original's.
const copySlug = "-copy"

// freeSlugs returns a copy's value of the slug field f, whose value in the
// original is value (a string, or ByLocale): in each locale, the slug
// followed by "-copy", or "-copy-2" and so on, that taken does not hold.
// An original without a slug is given one from its title, so the copy does
// not take the slug its marked title would make (a second copy of "About"
// would). It returns nil when there is nothing to make one from.
func (s *Store) freeSlugs(c *schema.Collection, f *schema.Field, record Record, value any, taken map[string]bool) any {
	title := record[f.Source]
	pick := func(locale, slug string) string {
		base := strings.TrimSpace(slug)
		if base == "" {
			source, _ := title.(string)
			if byLocale, ok := title.(ByLocale); ok {
				source, _ = byLocale[locale].(string)
			}
			base = schema.Slugify(source)
		}
		if base == "" {
			return ""
		}
		return freeSlug(base, f.MaxLen(), taken)
	}
	if byLocale, ok := value.(ByLocale); ok {
		out := ByLocale{}
		for code, v := range byLocale {
			slug, _ := v.(string)
			if strings.TrimSpace(slug) == "" {
				out[code] = v
				continue
			}
			out[code] = pick(code, slug)
		}
		return out
	}
	slug, _ := value.(string)
	if v := pick("", slug); v != "" {
		return v
	}
	return nil
}

// freeSlug returns base followed by "-copy", or "-copy-2" and so on, the
// first that taken does not hold, shortening base so it has at most limit
// characters.
func freeSlug(base string, limit int, taken map[string]bool) string {
	for n := 1; ; n++ {
		suffix := copySlug
		if n > 1 {
			suffix = fmt.Sprintf("%s-%d", copySlug, n)
		}
		b := base
		if limit > 0 && len(b)+len(suffix) > limit {
			b = strings.TrimRight(b[:max(0, limit-len(suffix))], "-")
		}
		if candidate := b + suffix; !taken[candidate] {
			return candidate
		}
	}
}

// valueTaken reports whether a record of c holds value in the unique field
// f, in either copy or, for a localized field, any locale.
func (s *Store) valueTaken(ctx context.Context, c *schema.Collection, f *schema.Field, value string) (bool, error) {
	for _, src := range copiesOf(c) {
		tables := []string{src.table}
		if f.Localized {
			tables = append(tables, schema.LocalesTableOf(src.table))
		}
		for _, table := range tables {
			found, err := db.Table(table).WhereEq(f.Name, value).Exists(ctx)
			if err != nil || found {
				return found, err
			}
		}
	}
	return false, nil
}

func cmpErr(a, b error) error {
	if a != nil {
		return a
	}
	return b
}

// siblingSlugs returns the last segments of the paths of the records under
// parent (nil or "" for the top of the tree) in c, in any locale and copy:
// the slugs a new record beside them cannot have.
func (s *Store) siblingSlugs(ctx context.Context, c *schema.Collection, parent any) (map[string]bool, error) {
	q := db.Table(PathsTable).Select("path").WhereEq("collection", c.Name)
	if id, _ := parent.(string); id != "" {
		q = q.WhereEq("parent_id", strings.ToLower(id))
	} else {
		q = q.WhereNull("parent_id")
	}
	var rows []struct {
		Path string `db:"path"`
	}
	if err := q.GetInto(ctx, &rows); err != nil {
		return nil, err
	}
	out := map[string]bool{}
	for _, r := range rows {
		seg := r.Path[strings.LastIndex(r.Path, "/")+1:]
		if plain, err := url.PathUnescape(seg); err == nil {
			seg = plain
		}
		out[seg] = true
	}
	return out, nil
}

// takenSlugs returns the values of the unique slug field f that start
// with one of the original's slugs and "-copy", in any record, copy and
// locale: the values a copy's "-copy" slug cannot have.
func (s *Store) takenSlugs(ctx context.Context, c *schema.Collection, f *schema.Field, value any) (map[string]bool, error) {
	var bases []string
	switch v := value.(type) {
	case string:
		bases = append(bases, v)
	case ByLocale:
		for _, slug := range v {
			if s, ok := slug.(string); ok {
				bases = append(bases, s)
			}
		}
	}
	tables := []string{}
	for _, src := range copiesOf(c) {
		tables = append(tables, src.table)
		if f.Localized {
			tables = append(tables, schema.LocalesTableOf(src.table))
		}
	}
	out := map[string]bool{}
	for _, base := range bases {
		base = strings.TrimSpace(base)
		if base == "" {
			continue
		}
		// Slugs are letters, digits and hyphens, so LIKE's wildcards
		// cannot be in base; a wider match is harmless anyway.
		cut := base
		if limit := f.MaxLen(); limit > 0 && len(cut)+len(copySlug)+4 > limit {
			cut = cut[:max(0, limit-len(copySlug)-4)]
		}
		for _, table := range tables {
			rows, err := valueRows(ctx, db.Table(table).Select(f.Name+" as copy_slug").WhereLike(f.Name, cut+"%", true), "copy_slug")
			if err != nil {
				return nil, err
			}
			for _, r := range rows {
				if r.value != nil {
					out[*r.value] = true
				}
			}
		}
	}
	return out, nil
}

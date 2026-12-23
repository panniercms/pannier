package adminui

import (
	"slices"
	"strings"

	"go.laravel.com/web"
	"golang.org/x/text/language"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/internal/version"
	"github.com/panniercms/pannier/schema"
)

// Content localisation in the admin (ADR 0029, phase 2). The content
// locale is in the address, ?locale=el, beside the list's view (table.go),
// so the table, the editor, its previous and next and its way back all
// show the same language. Without it, or with a code that is not a
// locale, pages show the default locale. An application with one locale
// or none sees none of this: contentLocale is empty and no prop changes.

// localesOn reports whether the admin offers more than one content locale.
func (h *Handlers) localesOn() bool {
	return len(h.Store.Registry().Locales()) > 1
}

// contentLocale returns the content locale the page shows: ?locale= when
// it names a locale, else the default locale; empty when the application
// has fewer than two locales.
func (h *Handlers) contentLocale(r *web.Request) string {
	if !h.localesOn() {
		return ""
	}
	reg := h.Store.Registry()
	if code := r.URL.Query().Get("locale"); code != "" {
		if _, ok := reg.Locale(code); ok {
			return code
		}
	}
	return reg.DefaultLocale()
}

// sharedLocales lists the content locales for every page, in configured
// order, with which is the default; none for an application with fewer
// than two.
func (h *Handlers) sharedLocales() []map[string]any {
	out := []map[string]any{}
	if !h.localesOn() {
		return out
	}
	reg := h.Store.Registry()
	for _, l := range reg.Locales() {
		out = append(out, map[string]any{"code": l.Code, "label": l.Label, "default": l.Code == reg.DefaultLocale(), "dir": direction(l.Code)})
	}
	return out
}

// sharedContentLanguage is the language content is written in, for the
// lang and dir of inputs that edit it (ADR 0036, section 3): the default
// locale, for a site that lists one or more. A site that names none gets
// an empty code, so inputs say lang="": unknown, which is true, rather
// than the interface language.
func (h *Handlers) sharedContentLanguage() map[string]any {
	code := h.Store.Registry().DefaultLocale()
	return map[string]any{"code": code, "dir": direction(code)}
}

// direction is "rtl" for a language written right to left, judged from
// its script (Arabic, Hebrew and the like), else "ltr".
func direction(code string) string {
	if code == "" {
		return "ltr"
	}
	script, _ := language.Make(code).Script()
	switch script.String() {
	case "Arab", "Hebr", "Syrc", "Thaa", "Nkoo", "Adlm", "Rohg", "Mand", "Samr", "Mend", "Yezi":
		return "rtl"
	}
	return "ltr"
}

// canEditLocale returns whether the user may update c's values in locale
// code: the update permission, then the role's Locales (access.
// LocaleAuthorizer). Shared fields count as the default locale. Update on
// one's own records only (ADR 0043) counts: the record's own decision
// (canRecord) says whether this one is.
func (h *Handlers) canEditLocale(r *web.Request, c *schema.Collection, code string) access.Decision {
	p := principal(r)
	d, _, err := h.Store.Reach(r, p, access.Update, c.Name)
	if err != nil {
		d = h.Store.Can(r, p, access.Update, c.Name)
	}
	if !d.Allowed || !c.IsLocalized() {
		return d
	}
	if la, ok := h.Store.Authorizer().(access.LocaleAuthorizer); ok {
		return la.DecideLocale(r, p, access.Update, c.Name, access.ContentLocale{Code: code, Label: h.Store.Registry().LocaleLabel(code)})
	}
	return d
}

// localeProps returns what the editor needs to edit record in other
// locales, or nil when c has no localized field or the application one
// locale:
//
//	current  the locale shown
//	values   each localized field's value in every locale ({"title":
//	         {"en": "Hello", "el": null}}), null where untranslated, for
//	         compare and "Copy from English"
//	locales  by code: missing (no values in it), outdated (the localized
//	         fields whose default-locale value a later save changed, see
//	         outdatedFields), and whether the user may edit it, with the
//	         reason when not
//
// viewing is the version on view, or 0 for the current record.
func (h *Handlers) localeProps(r *web.Request, c *schema.Collection, record store.Record, history []version.Version, viewing int64) (map[string]any, error) {
	if !h.localesOn() || !c.IsLocalized() || record == nil {
		return nil, nil
	}
	if viewing > 0 && slices.ContainsFunc(history, func(v version.Version) bool { return v.Number == viewing && v.Snapshot == nil }) {
		// A version that keeps changes only (ADR 0050) has no values.
		return nil, nil
	}
	p := principal(r)
	id, _ := record["id"].(string)
	// Someone else's record, for a role that reads drafts of its own only,
	// is read as published, as the editor reads it (ADR 0043).
	every := store.ReadOptions{Draft: h.draftOf(r, c, id), Locale: schema.AllLocales}
	var all store.Record
	var err error
	if viewing > 0 {
		all, err = h.Store.GetVersion(r, p, c.Name, id, viewing, every)
	} else {
		all, err = h.Store.Get(r, p, c.Name, id, every)
	}
	if err != nil {
		return nil, err
	}
	values := map[string]any{}
	for _, f := range c.LocalizedFields() {
		if v, ok := all[f.Name]; ok {
			values[f.Name] = v
		}
	}
	has, _ := record[store.LocalesKey].([]string)
	if viewing > 0 {
		history = slices.DeleteFunc(slices.Clone(history), func(v version.Version) bool { return v.Number > viewing })
	}
	outdated := outdatedFields(h.Store.Registry(), c, history)
	locales := map[string]any{}
	for _, l := range h.Store.Registry().Locales() {
		d := h.canEditLocale(r, c, l.Code)
		missing := !slices.Contains(has, l.Code)
		stale := []string{}
		if !missing {
			stale = orEmpty(outdated[l.Code])
		}
		locales[l.Code] = map[string]any{"missing": missing, "outdated": stale, "canEdit": d.Allowed, "reason": h.reason(r, d)}
	}
	return map[string]any{"current": h.contentLocale(r), "values": values, "locales": locales}, nil
}

// outdatedFields returns, for each locale other than the default that a
// save has written, the localized fields whose default-locale value a
// later save changed: the locale's translation may be out of date (ADR
// 0029). history is a record's versions, newest first.
//
// It is derived from the versions, which name what each save changed
// ("title.en", "title.el"), rather than from the updated_at of the locale's
// row: version numbers order saves exactly, where a save that writes both
// English and Greek gives the two times a few microseconds apart. Publishing
// and unpublishing change no values, so only saves count.
func outdatedFields(reg *schema.Registry, c *schema.Collection, history []version.Version) map[string][]string {
	def := reg.DefaultLocale()
	localized := map[string]bool{}
	for _, f := range c.LocalizedFields() {
		localized[f.Name] = true
	}
	type change struct {
		number int64
		field  string
	}
	var english []change
	last := map[string]int64{}
	for _, v := range history {
		if !slices.Contains(version.Saves, v.Op) {
			continue
		}
		for _, name := range v.Changed {
			field, code, ok := strings.Cut(name, ".")
			if !ok || !localized[field] {
				continue
			}
			if code == def {
				english = append(english, change{v.Number, field})
			} else if v.Number > last[code] {
				last[code] = v.Number
			}
		}
	}
	out := map[string][]string{}
	for code, n := range last {
		var fields []string
		for _, ch := range english {
			if ch.number > n && !slices.Contains(fields, ch.field) {
				fields = append(fields, ch.field)
			}
		}
		if len(fields) > 0 {
			// In the collection's order.
			at := func(name string) int {
				return slices.IndexFunc(c.Fields, func(f *schema.Field) bool { return f.Name == name })
			}
			slices.SortFunc(fields, func(a, b string) int { return at(a) - at(b) })
			out[code] = fields
		}
	}
	return out
}

// --- Titles ------------------------------------------------------------------

// fillTitles gives each of items, records of c read in locale, a title
// when it has none there: its title in another locale (store.ValueIn), and
// in _fallback the locale it came from, so the admin can show it greyed.
// A record whose title exists in Greek only is not "Untitled" in English.
// It costs one read, of the records without a title, and only for a
// localized title field.
func (h *Handlers) fillTitles(r *web.Request, c *schema.Collection, items []store.Record, locale string) {
	f := c.Field(c.TitleField)
	if f == nil || !f.Localized || !h.localesOn() {
		return
	}
	var ids []string
	for _, item := range items {
		if _, kept := item[c.TitleField]; kept && empty(item[c.TitleField]) {
			ids = append(ids, item["id"].(string))
		}
	}
	if len(ids) == 0 {
		return
	}
	page, err := h.Store.List(r, principal(r), c.Name, store.ListOptions{
		Limit: len(ids), Locale: schema.AllLocales, Draft: h.draft(r, c), Fields: []string{c.TitleField},
		Filters: []store.Filter{{Path: "id", Op: "in", Values: ids}},
	})
	if err != nil {
		return
	}
	found := map[string]store.Record{}
	for _, item := range page.Items {
		found[item["id"].(string)] = item
	}
	for _, item := range items {
		other, ok := found[fmtID(item["id"])]
		if !ok || !empty(item[c.TitleField]) {
			continue
		}
		title, from := h.Store.ValueIn(other[c.TitleField], locale)
		if title == nil {
			continue
		}
		item[c.TitleField] = title
		fallback, _ := item[store.FallbackKey].(map[string]string)
		if fallback == nil {
			fallback = map[string]string{}
		}
		fallback[c.TitleField] = from
		item[store.FallbackKey] = fallback
	}
}

// recordTitle returns the title of record id of c for a page in locale,
// as fillTitles finds it, and whether the user may read the record.
func (h *Handlers) recordTitle(r *web.Request, c *schema.Collection, id, locale string) (any, bool) {
	record, err := h.Store.Get(r, principal(r), c.Name, id, store.ReadOptions{Draft: h.draftOf(r, c, id), Locale: locale})
	if err != nil {
		return nil, false
	}
	h.fillTitles(r, c, []store.Record{record}, locale)
	return record[c.TitleField], true
}

// snapshotTitle returns the title a version's snapshot holds, in the
// default locale or, for a record without one there, another locale's.
func (h *Handlers) snapshotTitle(c *schema.Collection, snapshot map[string]any) any {
	title, _ := h.Store.ValueIn(snapshot[c.TitleField], "")
	return title
}

func empty(v any) bool { return v == nil || v == "" }

func fmtID(v any) string {
	s, _ := v.(string)
	return s
}

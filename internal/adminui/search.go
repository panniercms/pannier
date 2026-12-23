package adminui

import (
	"errors"
	"strings"

	"go.laravel.com/web"

	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/schema"
)

// searchLimit is how many matches the command palette gets from each
// collection.
const searchLimit = 5

// pickerLimit is how many documents a record picker gets at a time.
const pickerLimit = 20

// search finds documents by title, as JSON.
//
// The command palette sends q alone: up to five matches from every
// collection the user may read, the most recently edited first. A record
// picker adds collection, and gets that collection's first twenty by
// title, all of them when q is empty.
//
// Every read goes through the store as the user, so permissions apply as
// everywhere else: a collection the user may not read gives nothing, a
// collection with drafts gives working copies only to someone who may
// preview it (published copies to anyone else), and a title field that is
// private, for someone whose read comes from the Public role, is neither
// searched nor sent. Only the title is sent, never other fields.
//
// In the palette a localized title matches in any locale (ADR 0029), as
// reads are not limited by locale: a Greek-only article is found by its
// Greek title from the English admin. Such a match has "locale", the
// locale whose title matched and is sent; the palette names it when it is
// not the page's, and opens the editor in it.
func (h *Handlers) search(r *web.Request) *web.Response {
	lb := h.labels(r)
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	only := r.URL.Query().Get("collection")
	results := []map[string]any{}
	if q == "" && only == "" {
		return web.JSON(map[string]any{"results": results})
	}
	p := principal(r)
	// The page's content locale, so titles match and show in the language
	// the user is working in (ADR 0029).
	locale := h.contentLocale(r)
	for _, c := range h.Store.Registry().Collections() {
		if only != "" && c.Name != only {
			continue
		}
		// Without a title field there is nothing to match the text
		// against, and the store would list every record.
		if c.TitleField == "" && q != "" {
			continue
		}
		opts := store.ListOptions{Limit: searchLimit, Search: q, Sort: "-" + schema.UpdatedAtKey, Fields: searchFields(c), Draft: h.draft(r, c), Locale: locale}
		// A picker of a routed collection gets each record's address too,
		// so a rich-text link to a page can be written with its path.
		withURL := only != "" && h.Routed[c.Name]
		if only != "" {
			opts.Limit, opts.Sort = pickerLimit, c.TitleField
		}
		if withURL {
			opts.Fields = append(opts.Fields, schema.URLKey)
		}
		// The palette reads a localized title in every locale, which
		// searches them all in the same query.
		everyLocale := only == "" && h.localesOn() && localizedTitle(c)
		if everyLocale {
			opts.Locale = schema.AllLocales
		}
		page, err := h.Store.List(r, p, c.Name, opts)
		var denied *store.DeniedError
		var invalid *store.InvalidError
		if errors.As(err, &denied) || errors.As(err, &invalid) {
			// Not readable, or its title is hidden from this user.
			continue
		}
		if err != nil {
			return web.Fail(err)
		}
		if !everyLocale {
			h.fillTitles(r, c, page.Items, locale)
		}
		for _, item := range page.Items {
			result := map[string]any{
				"collection": c.Name, "collectionLabel": lb.plural(c), "singular": lb.singular(c),
				"id": item["id"], "title": item[c.TitleField], "updatedAt": item[schema.UpdatedAtKey],
			}
			if everyLocale {
				result["title"], result["locale"] = h.matchedTitle(item[c.TitleField], q, locale)
			}
			if status, ok := item[store.StatusKey]; ok {
				result["status"] = status
			}
			if withURL {
				result["url"] = item[schema.URLKey]
			}
			results = append(results, result)
		}
	}
	return web.JSON(map[string]any{"results": results})
}

// searchFields are the fields a search reads: the title and when the
// record was last edited.
func searchFields(c *schema.Collection) []string {
	if c.TitleField == "" {
		return []string{schema.UpdatedAtKey}
	}
	return []string{c.TitleField, schema.UpdatedAtKey}
}

// localizedTitle reports whether c's title field holds a value per locale.
func localizedTitle(c *schema.Collection) bool {
	f := c.Field(c.TitleField)
	return f != nil && f.Localized
}

// matchedTitle returns the value of a title, held by locale, that the
// palette shows for the text q, and its locale: the first value that
// contains q, ignoring case, looking along the page's locale's chain and
// then in configured order. A record the database matched that no value
// matches here (databases fold case in their own ways) shows its title as
// the page's locale reads it.
func (h *Handlers) matchedTitle(title any, q, locale string) (any, string) {
	values, ok := title.(store.ByLocale)
	if !ok {
		return title, locale
	}
	reg := h.Store.Registry()
	needle := strings.ToLower(q)
	for _, codes := range [][]string{reg.Chain(locale, true), reg.LocaleCodes()} {
		for _, code := range codes {
			if s, ok := values[code].(string); ok && strings.Contains(strings.ToLower(s), needle) {
				return s, code
			}
		}
	}
	shown, from := h.Store.ValueIn(values, locale)
	if from == "" {
		from = locale
	}
	return shown, from
}

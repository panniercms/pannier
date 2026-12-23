package adminui

import (
	"net/http"
	"strconv"

	"go.laravel.com/web"

	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/schema"
)

// versionValues answers the editor's "Compare with live" (ADR 0024, note
// of 2026-12-11): one version's field values, in the language the editor
// shows (?locale=), with the titles of the records and the media items
// they point at, as JSON. The editor puts them beside its form, read-only.
//
// It reads the version as History does (store.GetVersion): a role that
// may not read drafts is refused, and the fields a role hides are left
// out. A localized field's value is that language's own, null where it is
// not translated, as the form starts from; not the fallback a site read
// gives.
func (h *Handlers) versionValues(r *web.Request) *web.Response {
	c, ok := h.collection(r)
	if !ok {
		return web.Abort(http.StatusNotFound)
	}
	n, err := strconv.ParseInt(r.PathValue("number"), 10, 64)
	if err != nil || n < 1 {
		return web.Abort(http.StatusNotFound)
	}
	id := r.PathValue("id")
	locale := h.contentLocale(r)
	opts := store.ReadOptions{Locale: locale}
	localized := locale != "" && c.IsLocalized()
	if localized {
		opts.Locale = schema.AllLocales
	}
	record, err := h.Store.GetVersion(r, principal(r), c.Name, id, n, opts)
	if err != nil {
		return h.fail(r, err)
	}
	reverse := map[string]bool{}
	for _, f := range c.ReverseFields() {
		reverse[f.Name] = true
	}
	values := store.Record{}
	for _, f := range c.Fields {
		v, ok := record[f.Name]
		if !ok || reverse[f.Name] {
			// Hidden from the role, or not a value (reverse fields).
			continue
		}
		if by, isBy := v.(store.ByLocale); isBy {
			v = by[locale]
		}
		values[f.Name] = v
	}
	titles, unreachable := h.relationTitles(r, c, []store.Record{values})
	return noStore(web.JSON(map[string]any{
		"number":      n,
		"values":      values,
		"titles":      titles,
		"unreachable": unreachable,
		"media":       h.documentMedia(r, c, values),
	}))
}

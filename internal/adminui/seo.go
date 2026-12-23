package adminui

import (
	"errors"
	"maps"
	"net/http"
	"strings"

	"go.laravel.com/web"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/i18n"
	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/schema"
)

// Search engines in the editor (ADR 0033): the search-result preview and
// "Open on site". What the preview shows comes from the server, which runs
// the resolver that gives records their _seo on the editor's unsaved
// values, so the editor sees what the site will get.

// seoInput is what the editor posts for its preview: the record, if saved,
// the locale it edits, and the form's values.
type seoInput struct {
	ID     string         `json:"id"`
	Locale string         `json:"locale"`
	Values map[string]any `json:"values"`
}

// SEOAnswer is what the Search engines card shows (ADR 0033, phase 4):
// the record's _url and _seo with the editor's unsaved values, what each
// empty field falls back to, and the checks. The root package works it
// out with the resolver that gives records their _seo.
type SEOAnswer struct {
	URL any
	SEO any
	// Fallbacks are what an empty field gives, by field name.
	Fallbacks map[string]SEOFallback
	Checks    []SEOCheck
}

// SEOFallback is the value an empty search engine field falls back to.
type SEOFallback struct {
	// Value is text, or a media library item's ID for an image.
	Value string
	// From says where it comes from: "generator" (the route's Title,
	// Description or Image), "title", "field" (Field names it), "site"
	// (the site's default image), "search_title" or "search_description"
	// (a shared link's title and description).
	From  string
	Field string
	// Suggest says "Use suggestion" may copy it into the field.
	Suggest bool
}

// SEOCheck is one of the editor's search engine checks that applies.
type SEOCheck struct {
	// Name is the check's name, as Site.Checks takes it.
	Name string
	// Level is "warning" or "info".
	Level string
	// Field is the field to go to, if any; its label in the editor's
	// language is the message's {field}.
	Field   string
	Message i18n.Message
}

// seoPreview returns the record's _url and _seo as they would be with the
// editor's unsaved values, with the fallbacks and the checks. Fields the
// role may not see (ADR 0043) are left out of what it works from, so
// neither the previews, the checks nor the suggestions show their values,
// and a suggestion is offered only for a field the role may change.
func (h *Handlers) seoPreview(r *web.Request) *web.Response {
	c, ok := h.collection(r)
	if !ok || h.SEOPreview == nil || c.SEO == nil {
		return web.Abort(http.StatusNotFound)
	}
	var in seoInput
	if err := r.BindInto(&in); err != nil {
		return web.Abort(http.StatusBadRequest)
	}
	p := principal(r)
	if d := h.Store.Can(r, p, access.Read, c.Name); !d.Allowed {
		return web.Abortf(http.StatusForbidden, "%s", h.reason(r, d))
	}
	view, err := h.Store.View(r, p, c.Name)
	if err != nil {
		return h.seoFailure(r, err)
	}
	rules := view.Rules()
	hidden := func(name string) bool { return rules.State(name) == access.FieldHidden }
	record := store.Record{}
	if in.ID != "" {
		saved, err := h.Store.Get(r, p, c.Name, in.ID, store.ReadOptions{Draft: h.draft(r, c), Locale: in.Locale})
		switch {
		case errors.Is(err, store.ErrNotFound):
			in.ID = ""
		case err != nil:
			return h.seoFailure(r, err)
		default:
			record = saved
		}
	}
	for _, f := range c.Fields {
		// A value the role may not change is the saved one.
		if v, ok := in.Values[f.Name]; ok && rules.State(f.Name) == "" {
			record[f.Name] = v
		}
	}
	// A slug left empty is made from its source when the record is saved.
	for _, f := range c.Fields {
		if f.Kind == schema.KindSlug && f.Source != "" {
			if s, _ := record[f.Name].(string); s == "" {
				if source, _ := record[f.Source].(string); source != "" {
					record[f.Name] = schema.Slugify(source)
				}
			}
		}
	}
	for _, f := range c.Fields {
		if hidden(f.Name) {
			delete(record, f.Name)
		}
	}
	answer, err := h.SEOPreview(r, p, c, in.ID, in.Locale, record, hidden)
	if err != nil {
		return h.seoFailure(r, err)
	}
	lb := h.labels(r)
	label := func(name string) string {
		if f := c.Field(name); f != nil {
			return lb.text(c.FieldLabel(f))
		}
		// A path through a relation, as SEO.Image may name: "Photo → Image".
		if relation, field, ok := strings.Cut(name, "."); ok {
			if f := c.Field(relation); f != nil {
				if target := h.Store.Registry().Collection(f.Target); target != nil {
					if tf := target.Field(field); tf != nil {
						return lb.text(c.FieldLabel(f)) + " → " + lb.text(target.FieldLabel(tf))
					}
				}
			}
		}
		return name
	}
	fallbacks := map[string]any{}
	var images []string
	for name, fb := range answer.Fallbacks {
		if hidden(name) || fb.Value == "" {
			continue
		}
		f := c.Field(name)
		suggest := fb.Suggest && f != nil && rules.State(name) == ""
		out := map[string]any{"value": fb.Value, "from": fb.From, "suggest": suggest}
		if fb.Field != "" {
			out["field"] = label(fb.Field)
		}
		fallbacks[name] = out
		if f != nil && f.Kind == schema.KindMedia {
			images = append(images, fb.Value)
		}
	}
	checks := make([]map[string]any, 0, len(answer.Checks))
	for _, ch := range answer.Checks {
		m := ch.Message
		if ch.Field != "" {
			params := map[string]any{}
			maps.Copy(params, m.Params)
			params["field"] = label(ch.Field)
			m.Params = params
		}
		checks = append(checks, map[string]any{"name": ch.Name, "level": ch.Level, "field": ch.Field, "message": h.text(r, m)})
	}
	// The library items a suggested image shows, as the role may see them.
	media := map[string]store.Record{}
	if len(images) > 0 {
		if items, err := h.Store.GetMediaItems(r, p, images, store.ReadOptions{Locale: in.Locale}); err == nil {
			media = items
		}
	}
	return web.JSON(map[string]any{
		"url": answer.URL, "seo": answer.SEO, "indexed": h.Indexed,
		"fallbacks": fallbacks, "checks": checks, "media": media,
	})
}

// seoFailure turns an error into the preview's JSON answer.
func (h *Handlers) seoFailure(r *web.Request, err error) *web.Response {
	var invalid *store.InvalidError
	if errors.As(err, &invalid) {
		return web.InvalidErrors(h.fieldErrors(r, invalid))
	}
	return h.presenceFailure(r, err)
}

// siteURL returns where the editor's "Open on site" goes: the published
// record's _url in locale, or nil when it is not published or has no URL.
func (h *Handlers) siteURL(r *web.Request, c *schema.Collection, id, locale string) any {
	if !h.Routed[c.Name] {
		return nil
	}
	rec, err := h.Store.Get(r, principal(r), c.Name, id, store.ReadOptions{Fields: []string{schema.URLKey}, Locale: locale})
	if err != nil {
		return nil
	}
	return rec[schema.URLKey]
}

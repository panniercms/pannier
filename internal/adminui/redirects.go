package adminui

import (
	"cmp"
	"context"
	"net/http"
	"slices"
	"strings"

	"go.laravel.com/web"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/i18n"
	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/schema"
)

// Redirects in the admin (ADR 0033, phase 3): the redirects collection's
// editor picks a page for to_record and shows source read-only, a rule
// that leads into a chain says so, and the publish dialog says when
// publishing moves a page and adds a redirect, with a box to skip it.

// Redirects is what the admin needs of the site's redirects. The root
// package implements it.
type Redirects interface {
	// Collection names the redirects collection.
	Collection() string
	// Moves lists the addresses publishing a record's working copy would
	// move, with values (the editor's unsaved changes in locale) on top:
	// one per locale whose path changes. It is empty when nothing moves,
	// the record was never published, or automatic redirects are off.
	Moves(ctx context.Context, c *schema.Collection, id, locale string, values map[string]any) ([]Move, error)
	// Skip returns a context whose publish adds no automatic redirect.
	Skip(ctx context.Context) context.Context
	// Chain lists the addresses a rule's to leads through after it, when
	// those redirect again; empty for a rule that does not chain.
	Chain(ctx context.Context, rule store.Record) ([]string, error)
}

// Move is a page whose address publishing changes.
type Move struct {
	// Locale is the locale's code, empty in a site without locales.
	Locale string `json:"locale"`
	From   string `json:"from"`
	To     string `json:"to"`
}

// isRedirects reports whether c is the redirects collection.
func (h *Handlers) isRedirects(c *schema.Collection) bool {
	return h.Redirects != nil && c.Name == h.Redirects.Collection()
}

// describe is describe for this admin: the redirects collection's to_record
// is a page picker over the routed collections, and its source read-only.
func (h *Handlers) describe(r *web.Request, c *schema.Collection) map[string]any {
	lb := h.labels(r)
	d := describe(lb, h.Store.Registry(), c)
	// The role's field rules (ADR 0043): hidden fields left out, read-only
	// ones locked.
	h.applyFieldRules(r, c, d)
	if h.isForms(c) {
		h.describeCaptcha(r, d)
	}
	// Data collections (ADR 0050): what history keeps, and the sequence
	// fields Pannier fills, shown like a field the role may not change.
	if c.IsData() {
		d["kind"] = string(schema.Data)
	}
	if !c.KeepsSnapshots() {
		d["history"] = string(schema.ChangesOnly)
	}
	// Fields the record's actions or the application's code set are shown
	// the same way, with where they come from; values the site's code asks
	// for are kept from a change by accident (ADR 0050).
	if fields, ok := d["fields"].([]map[string]any); ok {
		for _, f := range fields {
			sf := c.Field(fmtID(f["name"]))
			switch {
			case sf == nil:
			case sf.Sequence != "":
				f["locked"], f["lockedReason"] = true, h.text(r, i18n.M("server.store.sequenceLocked"))
				f["sequence"] = true
			case sf.SetByActions:
				f["setByActions"] = true
				if locked, _ := f["locked"].(bool); !locked {
					f["locked"], f["lockedReason"] = true, h.text(r, i18n.M("server.store.setByActionsLocked"))
				}
			case sf.SetByCode:
				// A value the application works out, such as a booking's
				// total: shown as the value, as the table shows it.
				f["setByCode"] = true
				if locked, _ := f["locked"].(bool); !locked {
					f["locked"], f["lockedReason"] = true, h.text(r, i18n.M("server.store.setByCodeLocked"))
				}
			}
			if sf != nil && sf.UsedInCode {
				f["usedInCode"] = true
			}
		}
	}
	// Whether who owns a record means something here (ADR 0043): the
	// table offers Mine only then.
	if used, err := h.ownersUsed(r, c); err == nil && used {
		d["owned"] = true
	}
	// Whether its records can be copied (docs/duplicating.md): a single has
	// one, and a redirect's From can have one redirect only.
	d["duplicable"] = !c.Single && !h.isRedirects(c)
	// Its views besides the table (ADR 0050, section 4).
	describeViews(lb, h.Store.Registry(), c, d)
	if c.Tree {
		d["tree"] = map[string]any{"depth": c.Depth(), "slug": c.TreeSlug().Name, "parent": schema.ParentField}
	}
	if h.Redirects != nil && h.Routed[c.Name] && c.Drafts {
		// Publishing may move its pages and add a redirect: the editor
		// asks where before it publishes.
		d["autoRedirects"] = true
	}
	if !h.isRedirects(c) {
		return d
	}
	targets := []map[string]any{}
	for _, other := range h.Store.Registry().Collections() {
		if h.Routed[other.Name] && !other.Single {
			targets = append(targets, map[string]any{"name": other.Name, "label": lb.plural(other), "singular": lb.singular(other)})
		}
	}
	// The Language is a choice of the content locales, or every language;
	// with one language or none there is nothing to choose.
	locales := h.Store.Registry().Locales()
	fields := d["fields"].([]map[string]any)
	kept := fields[:0]
	for _, f := range fields {
		switch f["name"] {
		case "to_record":
			f["input"], f["targets"] = "recordRef", targets
		case "source":
			f["readOnly"] = true
		case "locale":
			if len(locales) < 2 {
				continue
			}
			codes, labels := make([]string, 0, len(locales)), map[string]string{}
			for _, l := range locales {
				codes = append(codes, l.Code)
				labels[l.Code] = cmp.Or(l.Label, l.Code)
			}
			f["kind"], f["input"], f["options"], f["optionLabels"] = schema.KindSelect, "locale", codes, labels
		}
		kept = append(kept, f)
	}
	d["fields"] = kept
	if len(locales) < 2 {
		if columns, ok := d["columns"].([]string); ok {
			d["columns"] = slices.DeleteFunc(slices.Clone(columns), func(c string) bool { return c == "locale" })
		}
	}
	return d
}

// refTitles returns the title of a rule's page, keyed by its value
// ("collection:id"), as the editor's titles of to_record.
func (h *Handlers) refTitles(r *web.Request, record store.Record, unreachable *[]string) map[string]any {
	out := map[string]any{}
	ref, _ := record["to_record"].(string)
	collection, id, ok := splitRef(ref)
	if !ok {
		return out
	}
	target := h.Store.Registry().Collection(collection)
	if target == nil {
		return out
	}
	if title, found := h.recordTitle(r, target, id, h.contentLocale(r)); found {
		out[ref] = title
	} else if hidden, _ := h.Store.Unreachable(r, principal(r), target.Name, id); hidden {
		// Someone else's page, for a role that reaches only its own (ADR 0043).
		out[ref] = h.text(r, i18n.M("server.document.unreachable"))
		*unreachable = append(*unreachable, ref)
	}
	return out
}

func splitRef(ref string) (collection, id string, ok bool) {
	collection, id, ok = strings.Cut(ref, ":")
	return collection, id, ok && collection != "" && id != ""
}

// movesInput is what the editor sends before publishing: the locale it
// edits and its unsaved values, if any.
type movesInput struct {
	Locale string         `json:"locale"`
	Values map[string]any `json:"values"`
}

// moves answers the publish dialog: where publishing moves the record.
func (h *Handlers) moves(r *web.Request) *web.Response {
	c, ok := h.collection(r)
	if !ok || h.Redirects == nil || !h.Routed[c.Name] || !c.Drafts {
		return web.Abort(http.StatusNotFound)
	}
	var in movesInput
	if err := r.BindInto(&in); err != nil {
		return web.Abort(http.StatusBadRequest)
	}
	p := principal(r)
	if d := h.Store.Can(r, p, access.Publish, c.Name); !d.Allowed {
		return web.Abortf(http.StatusForbidden, "%s", h.reason(r, d))
	}
	if d := h.Store.Can(r, p, access.Preview, c.Name); !d.Allowed {
		return web.Abortf(http.StatusForbidden, "%s", h.reason(r, d))
	}
	values := map[string]any{}
	for _, f := range c.Fields {
		if v, ok := in.Values[f.Name]; ok {
			values[f.Name] = v
		}
	}
	moves, err := h.Redirects.Moves(r, c, r.PathValue("id"), in.Locale, values)
	if err != nil {
		return h.seoFailure(r, err)
	}
	slices.SortFunc(moves, func(a, b Move) int {
		if a.Locale < b.Locale {
			return -1
		}
		if a.Locale > b.Locale {
			return 1
		}
		return 0
	})
	if moves == nil {
		moves = []Move{}
	}
	return web.JSON(map[string]any{"moves": moves})
}

// withoutRedirect returns the request's context, without an automatic
// redirect when the editor unticked "Add a redirect" (redirect: false).
func (h *Handlers) withoutRedirect(r *web.Request, redirect *bool) context.Context {
	if h.Redirects != nil && redirect != nil && !*redirect {
		return h.Redirects.Skip(r)
	}
	return r
}

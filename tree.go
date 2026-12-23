package pannier

import (
	"context"
	"encoding/json"
	"fmt"
	"html/template"
	"slices"
	"strings"

	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/schema"
)

// Page trees (ADR 0040, docs/trees.md): _breadcrumbs, the breadcrumbs view
// function, and the redirects for pages a move takes elsewhere. The paths
// themselves are the store's (internal/store/tree.go).

// PathKey and BreadcrumbsKey are the keys of a tree record's path and
// breadcrumbs.
const (
	PathKey        = schema.PathKey
	BreadcrumbsKey = schema.BreadcrumbsKey
)

// Breadcrumb is a page in a record's _breadcrumbs: the pages above it and
// the page itself, root first, in the locale read.
type Breadcrumb struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	// URL is the page's _url, or empty when it has none.
	URL string `json:"url"`
}

// crumb is a Breadcrumb as JSON gives it, with null for what is missing.
type crumb struct {
	ID    string  `json:"id"`
	Title any     `json:"title"`
	URL   *string `json:"url"`
}

// breadcrumbs sets _breadcrumbs on the records of inputs, read in locale
// from working copies when draft is set: their ancestors from the paths
// table, then the ancestors' titles and URLs in one read.
func (g *Pannier) breadcrumbs(ctx context.Context, c *schema.Collection, locale string, draft bool, inputs []seoInput) error {
	ids := make([]string, 0, len(inputs))
	for _, in := range inputs {
		if id, _ := in.record["id"].(string); id != "" {
			ids = append(ids, id)
		}
	}
	places, err := g.store.Paths(ctx, c.Name, draft, locale, ids)
	if err != nil {
		return err
	}
	var above []string
	for _, p := range places {
		for _, a := range p.Ancestors {
			if !slices.Contains(above, a) {
				above = append(above, a)
			}
		}
	}
	slices.Sort(above)
	// _url only exists for a collection with a route; without one, the
	// crumbs have no URL.
	fields := []string{"id"}
	if g.routes[c.Name] != nil {
		fields = append(fields, URLKey)
	}
	if c.TitleField != "" {
		fields = append(fields, c.TitleField)
	}
	found := map[string]crumb{}
	for chunk := range slices.Chunk(above, 100) {
		page, err := g.store.List(ctx, siteReader, c.Name, store.ListOptions{
			Filters: []store.Filter{{Path: "id", Op: "in", Values: chunk}},
			Locale:  locale, Fields: fields, Draft: draft, Limit: 100,
		})
		if err != nil {
			return err
		}
		for _, r := range page.Items {
			id := strings.ToLower(r["id"].(string))
			found[id] = crumb{ID: id, Title: r[c.TitleField], URL: urlOf(r[URLKey])}
		}
	}
	for _, in := range inputs {
		id, _ := in.record["id"].(string)
		place, ok := places[id]
		if !ok {
			in.record[BreadcrumbsKey] = nil
			continue
		}
		list := make([]crumb, 0, len(place.Ancestors)+1)
		for _, a := range place.Ancestors {
			if cr, ok := found[a]; ok {
				list = append(list, cr)
			}
		}
		self := crumb{ID: id, URL: urlOf(in.url)}
		if c.TitleField != "" {
			self.Title = in.record[c.TitleField]
		}
		in.record[BreadcrumbsKey] = append(list, self)
	}
	return nil
}

func urlOf(v any) *string {
	if s, ok := v.(string); ok && s != "" {
		return &s
	}
	return nil
}

// pathFor returns the path a page of the tree collection c with record's
// values would have in locale: its parent's path in the copy draft names
// (working or published), then its slug; nil when it would have none (no
// slug, or a parent without a path there). It is how a preview shows an
// address that is not saved yet.
func (g *Pannier) pathFor(ctx context.Context, c *schema.Collection, locale string, draft bool, record store.Record) (any, error) {
	slug := c.TreeSlug()
	value, _ := record[slug.Name].(string)
	if value = strings.TrimSpace(value); value == "" {
		if source, _ := record[slug.Source].(string); slug.Source != "" && source != "" {
			value = schema.Slugify(source)
		}
	}
	if value == "" {
		return nil, nil
	}
	parent := ""
	switch p := record[schema.ParentField].(type) {
	case string:
		parent = p
	case map[string]any:
		parent, _ = p["id"].(string)
	}
	if parent == "" {
		return store.JoinPath("", value), nil
	}
	paths, err := g.store.Paths(ctx, c.Name, draft, locale, []string{parent})
	if err != nil {
		return nil, err
	}
	up, ok := paths[parent]
	if !ok {
		return nil, nil
	}
	return store.JoinPath(up.Path, value), nil
}

// breadcrumbsFunc is the breadcrumbs view function:
//
//	{{breadcrumbs ._breadcrumbs}}              <nav aria-label="Breadcrumb">…</nav>
//	{{breadcrumbs .page._breadcrumbs "Πλοήγηση"}}  with the nav's label in the page's language
//
// It renders an ordered list of links, root first, the last one (the page
// itself) with aria-current="page". A page without a URL is plain text. An
// empty value renders nothing, so a page outside the tree needs no check.
func breadcrumbsFunc(v any, label ...string) (template.HTML, error) {
	list, err := breadcrumbsArg(v)
	if err != nil || len(list) == 0 {
		return "", err
	}
	name := "Breadcrumb"
	if len(label) > 0 && strings.TrimSpace(label[0]) != "" {
		name = label[0]
	}
	var b strings.Builder
	fmt.Fprintf(&b, `<nav aria-label="%s"><ol>`, template.HTMLEscapeString(name))
	for i, c := range list {
		current := ""
		if i == len(list)-1 {
			current = ` aria-current="page"`
		}
		title := template.HTMLEscapeString(c.Title)
		if c.URL == "" {
			fmt.Fprintf(&b, `<li><span%s>%s</span></li>`, current, title)
			continue
		}
		fmt.Fprintf(&b, `<li><a href="%s"%s>%s</a></li>`, template.HTMLEscapeString(c.URL), current, title)
	}
	b.WriteString(`</ol></nav>`)
	return template.HTML(b.String()), nil
}

// breadcrumbsArg reads the breadcrumbs view function's argument: a
// record's _breadcrumbs as a read gives it, decoded from JSON, or typed.
func breadcrumbsArg(v any) ([]Breadcrumb, error) {
	switch v := v.(type) {
	case nil:
		return nil, nil
	case []Breadcrumb:
		return v, nil
	case []crumb, []any:
		data, err := json.Marshal(v)
		if err != nil {
			return nil, err
		}
		var raw []crumb
		if err := json.Unmarshal(data, &raw); err != nil {
			return nil, fmt.Errorf("pannier: breadcrumbs needs a record's _breadcrumbs: %w", err)
		}
		out := make([]Breadcrumb, len(raw))
		for i, c := range raw {
			out[i] = Breadcrumb{ID: c.ID, Title: fmt.Sprint(cmpAny(c.Title, "")), URL: deref(c.URL)}
		}
		return out, nil
	}
	return nil, fmt.Errorf("pannier: breadcrumbs needs a record's _breadcrumbs, not a %T", v)
}

func cmpAny(v, fallback any) any {
	if v == nil {
		return fallback
	}
	return v
}

// treeRedirects adds an automatic redirect for every page of a tree whose
// public URL a write moved: the page written and each of its descendants,
// per locale, pointing at the page (to_record), so none chains (ADR 0040,
// answering ADR 0033's question 8).
//
// A page's address in a language it has no translation in is a fallback,
// not one of its pages, so it gets no redirect (ADR 0033, note of
// 2026-12-09).
func (g *Pannier) treeRedirects(ctx context.Context, rt *route, e store.Event) error {
	has, err := g.pageLocales(ctx, rt.collection, e.Moves)
	if err != nil {
		return err
	}
	for _, m := range e.Moves {
		before, after := map[string]string{}, map[string]string{}
		keep := func(code string) bool { return has == nil || slices.Contains(has[strings.ToLower(m.ID)], code) }
		for code, path := range m.Before {
			if p := addressPath(g.treeAddress(rt, code, path)); p != "" && keep(code) {
				before[code] = p
			}
		}
		for code, path := range m.After {
			if p := addressPath(g.treeAddress(rt, code, path)); p != "" && keep(code) {
				after[code] = p
			}
		}
		if err := g.RecordMoved(ctx, rt.collection.Name, m.ID, before, after); err != nil {
			return err
		}
	}
	return nil
}

// pageLocales returns the locales each moved page of a localized collection
// has, by ID, from its public copy; nil for a collection that is the same
// in every language. A page no longer public (unpublished, deleted) has
// none: nothing redirects to it.
func (g *Pannier) pageLocales(ctx context.Context, c *schema.Collection, moves []store.PathMove) (map[string][]string, error) {
	if !c.IsLocalized() || len(moves) == 0 {
		return nil, nil
	}
	ids := make([]string, len(moves))
	for i, m := range moves {
		ids[i] = m.ID
	}
	out := map[string][]string{}
	for chunk := range slices.Chunk(ids, 100) {
		page, err := g.store.List(ctx, siteReader, c.Name, store.ListOptions{
			Filters: []store.Filter{{Path: "id", Op: "in", Values: chunk}}, Fields: []string{"id"}, Limit: 100,
		})
		if err != nil {
			return nil, err
		}
		for _, r := range page.Items {
			out[strings.ToLower(r["id"].(string))] = recordLocales(c, r)
		}
	}
	return out, nil
}

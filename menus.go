package pannier

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"sync"

	"go.laravel.com/web"

	"github.com/panniercms/pannier/internal/menus"
	"github.com/panniercms/pannier/schema"
	"github.com/panniercms/pannier/store"
)

// Menus (ADR 0040, phase 3). Each menu is a record of a collection Pannier
// provides, found by its key, so menus have versions, history, roles, REST
// and backups like any other content, and editors add one without a
// deploy. Entries are links: a page whose link does not resolve for the
// reader (unpublished, or not readable) drops out of the menu with the
// entries under it, and an entry without a label reads its page's title in
// the language read. See docs/menus.md.

// MenusCollection is the name of the collection Menus returns.
const MenusCollection = menus.Name

// MenuKey is the computed key of a menu record: the menu as the reader
// should see it, a list of MenuItem.
const MenuKey = menus.Key

// MenusOption changes the collection Menus returns.
type MenusOption struct{ localized bool }

// LocalizedMenus gives each language its own list of entries (ADR 0029):
// a menu's items are localized as a whole. Without it, every language
// shares one list, and only entries without a label change with the
// language, taking their page's title.
var LocalizedMenus = MenusOption{localized: true}

// Menus returns the menus collection (ADR 0040): add it to
// Config.Collections to let editors change the site's navigation.
//
//	Collections: []*schema.Collection{Articles, Pages, pannier.Menus()},
//
// Each record is a menu: a title, a key the templates ask for ("main",
// "footer") and its entries, two levels deep, each a link with an optional
// label. Templates render one with {{range menu "main"}}; Go code reads it
// with Content.Menu, and front ends elsewhere with
// GET /api/v1/menus?filter[key]=main&fields=_menu.
func Menus(options ...MenusOption) *schema.Collection {
	localized := false
	for _, o := range options {
		localized = localized || o.localized
	}
	c := menus.Collection(localized)
	c.Icon = "list-tree"
	providedMenus.Store(c, true)
	return c
}

// providedMenus remembers the collections Menus returned, so an
// application may rename one and Pannier still knows it.
var providedMenus sync.Map

// isMenus reports whether c is a collection Menus returned.
func isMenus(c *schema.Collection) bool {
	if c == nil {
		return false
	}
	_, ok := providedMenus.Load(c)
	return ok
}

// MenuItem is an entry of a menu as a reader sees it: its label (its
// link's label, else the page's title in the language read),
// where it leads, whether it opens in a new tab, and the entries under it.
type MenuItem struct {
	Label    string     `json:"label"`
	URL      string     `json:"url"`
	NewTab   bool       `json:"new_tab"`
	Children []MenuItem `json:"children,omitempty"`

	// tree is set when the entry leads to a page of a page tree: the
	// pages under that page then make it active.
	tree bool
}

// Current reports whether the entry leads to the page r asks for: the same
// path, on the request's host or the site's. A query string and fragment
// do not count.
func (m MenuItem) Current(r *http.Request) bool {
	if r == nil || r.URL == nil {
		return false
	}
	return samePage(m.URL, r.Host, r.URL.Path)
}

// Active reports whether the entry, or one of the entries under it, leads
// to the page r asks for, as for the parent of the current page in a menu
// that opens. A page that is not in the menu makes no entry active.
func (m MenuItem) Active(r *http.Request) bool {
	if m.Current(r) {
		return true
	}
	if m.tree && r != nil && r.URL != nil && underPage(m.URL, r.Host, r.URL.Path) {
		return true
	}
	for _, c := range m.Children {
		if c.Active(r) {
			return true
		}
	}
	return false
}

// samePage reports whether link leads to path on host: a path, or an
// address on host, whose path is path once both are decoded and lose a
// trailing slash.
//
// An entry that leads to a page of a page tree (ADR 0040 phase 2) is also
// active on the pages under it (underPage): a tree page's address is its
// parent's address and one more segment. Other addresses say nothing about
// ancestry, so for them only the page itself and the entry's children count.
func samePage(link, host, path string) bool {
	u, err := url.Parse(link)
	if err != nil || link == "" {
		return false
	}
	if u.Scheme != "" && u.Scheme != "http" && u.Scheme != "https" {
		return false // mailto:, tel:
	}
	if u.Host != "" && host != "" && !strings.EqualFold(u.Host, host) {
		return false
	}
	if u.Path == "" && u.Host == "" {
		return false // only a fragment or a query
	}
	return canonicalPath(u.Path) == canonicalPath(path)
}

// underPage reports whether path lies under the page link leads to on
// host: the link's path followed by one or more segments.
func underPage(link, host, path string) bool {
	u, err := url.Parse(link)
	if err != nil || link == "" || (u.Scheme != "" && u.Scheme != "http" && u.Scheme != "https") {
		return false
	}
	if u.Host != "" && host != "" && !strings.EqualFold(u.Host, host) {
		return false
	}
	base := canonicalPath(u.Path)
	if base == "/" {
		return false
	}
	return strings.HasPrefix(canonicalPath(path), base+"/")
}

// canonicalPath decodes a path and drops its trailing slash, except the
// root's.
func canonicalPath(p string) string {
	if d, err := url.PathUnescape(p); err == nil {
		p = d
	}
	p = strings.TrimRight(p, "/")
	if p == "" {
		return "/"
	}
	return p
}

// MenuLink is an entry of a menu as the menu view function gives it to a
// template: the entry, whether it is the page being rendered (Current,
// for aria-current="page"), and whether it or an entry under it is
// (Active).
type MenuLink struct {
	Label    string
	URL      string
	NewTab   bool
	Current  bool
	Active   bool
	Children []MenuLink
}

// menuLinks returns items as the menu view function gives them, for the
// page r renders (nil for none).
func menuLinks(items []MenuItem, r *http.Request) []MenuLink {
	if len(items) == 0 {
		return nil
	}
	out := make([]MenuLink, len(items))
	for i, it := range items {
		out[i] = MenuLink{
			Label: it.Label, URL: it.URL, NewTab: it.NewTab,
			Current: it.Current(r), Active: it.Active(r),
			Children: menuLinks(it.Children, r),
		}
	}
	return out
}

// buildMenu returns a menu's entries as a reader sees them, from its items
// as a read returns them, with their links resolved for that reader: an
// entry whose link does not resolve (no _url) is left out with its
// children, and an empty list of children is left out.
func buildMenu(items any, depth int, isTree func(collection string) bool) []MenuItem {
	out := []MenuItem{}
	for _, item := range listItems(items) {
		link, _ := item[menus.FieldLink].(map[string]any)
		href, _ := link[schema.LinkURLKey].(string)
		if href == "" {
			continue
		}
		label, _ := link[schema.LinkLabelKey].(string)
		if label == "" {
			label = href
		}
		newTab, _ := link["new_tab"].(bool)
		entry := MenuItem{Label: label, URL: href, NewTab: newTab}
		if link["type"] == "record" && isTree != nil {
			collection, _ := link["collection"].(string)
			entry.tree = isTree(collection)
		}
		if depth == 0 {
			if children := buildMenu(item[menus.FieldChildren], depth+1, isTree); len(children) > 0 {
				entry.Children = children
			}
		}
		out = append(out, entry)
	}
	return out
}

// listItems returns the items of a list value: the []map[string]any a read
// gives, or the []any of decoded JSON.
func listItems(v any) []map[string]any {
	switch v := v.(type) {
	case []map[string]any:
		return v
	case []any:
		out := make([]map[string]any, 0, len(v))
		for _, item := range v {
			if m, ok := item.(map[string]any); ok {
				out = append(out, m)
			}
		}
		return out
	}
	return nil
}

// computeMenus sets _menu on menu records whose items a read resolved.
func computeMenus(records []store.Record, isTree func(collection string) bool) {
	for _, r := range records {
		r[MenuKey] = buildMenu(r[menus.FieldItems], 0, isTree)
	}
}

// isTree reports whether collection is a page tree (ADR 0040 phase 2),
// whose pages' paths say where they sit.
func (g *Pannier) isTree(collection string) bool {
	c := g.Registry().Collection(collection)
	return c != nil && c.Tree
}

// --- Reading a menu -----------------------------------------------------------

// Menu returns the entries of the menu with key, as this content's reader
// sees them, in the language of the request ctx is (the locale whose
// address, host and path, it is on), or the default language when ctx is
// not a request. A key that no menu has gives no entries and no error, so
// a template does not fail while an editor renames a menu.
//
//	items, err := pannier.From(r).Site().Menu(r, "main")
//	for _, it := range items {
//		if it.Active(r.Request) { … }
//	}
func (c *Content) Menu(ctx context.Context, key string) ([]MenuItem, error) {
	return c.MenuIn(ctx, key, c.g.contextLocale(ctx))
}

// MenuIn is Menu in the language locale.
func (c *Content) MenuIn(ctx context.Context, key, locale string) ([]MenuItem, error) {
	if c.g.menusName == "" {
		return nil, errors.New("pannier: Menu needs pannier.Menus() in Config.Collections")
	}
	q := c.Collection(c.g.menusName).Where(menus.FieldKey, Eq, key).Fields(MenuKey)
	if locale != "" {
		q = q.Locale(locale)
	}
	r, err := q.First(ctx)
	if errors.Is(err, store.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	items, _ := r[MenuKey].([]MenuItem)
	return items, nil
}

// requestKey is the context key under which the request a view renders
// for is kept, for the menu view function.
type requestKey struct{}

// keepRequest is web middleware that keeps the request in its context, so
// the view functions of a page it renders know where the page is.
type keepRequest struct{}

func (keepRequest) Handle(r *web.Request, next web.Next) *web.Response {
	return next(r.WithContext(context.WithValue(r.Context(), requestKey{}, r.Request)))
}

// requestOf returns the request ctx is or carries, or nil.
func requestOf(ctx context.Context) *http.Request {
	if r, ok := ctx.(*web.Request); ok {
		return r.Request
	}
	r, _ := ctx.Value(requestKey{}).(*http.Request)
	return r
}

// contextLocale returns the locale of the request ctx is or carries, else
// the default locale ("" without locales).
func (g *Pannier) contextLocale(ctx context.Context) string {
	if r := requestOf(ctx); r != nil && r.URL != nil {
		return g.requestLocale(r.Host, r.URL.Path)
	}
	return g.defaultLocale()
}

// menuFunc is the menu view function: {{range menu "main"}} lists the
// entries of the menu with that key as the site's visitors see them, in the
// page's language, or in the locale a second argument names.
func (g *Pannier) menuFunc(ctx context.Context) func(key string, locale ...string) ([]MenuLink, error) {
	return func(key string, locale ...string) ([]MenuLink, error) {
		if g.menusName == "" {
			return nil, errors.New("pannier: the menu view function needs pannier.Menus() in Config.Collections")
		}
		code := ""
		if len(locale) > 0 {
			code = locale[0]
		} else {
			code = g.contextLocale(ctx)
		}
		items, err := g.Site().MenuIn(ctx, key, code)
		if err != nil {
			return nil, err
		}
		return menuLinks(items, requestOf(ctx)), nil
	}
}

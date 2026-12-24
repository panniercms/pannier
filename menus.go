package pannier

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"go.laravel.com/web"

	internalmenus "github.com/panniercms/pannier/internal/menus"
	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/menus"
	"github.com/panniercms/pannier/schema"
)

// Menus (ADR 0040, phase 3): what reads and renders the collection
// menus.Collection returns (package pannier/menus). See docs/menus.md.

// isMenus reports whether c is a collection menus.Collection returned.
func isMenus(c *schema.Collection) bool { return internalmenus.Provided(c) }

// menuLinks returns items as the menu view function gives them, for the
// page r renders (nil for none).
func menuLinks(items []menus.Item, r *http.Request) []menus.Link {
	if len(items) == 0 {
		return nil
	}
	out := make([]menus.Link, len(items))
	for i, it := range items {
		out[i] = menus.Link{
			Label: it.Label, URL: internalmenus.Address(it), NewTab: it.NewTab,
			Current: it.Current(r), Active: it.Active(r),
			Children: menuLinks(it.Children, r),
		}
	}
	return out
}

// computeMenus sets _menu on menu records whose items a read resolved.
func (g *Pannier) computeMenus(records []store.Record) {
	for _, r := range records {
		r[menus.Key] = internalmenus.Build(r[internalmenus.FieldItems], g.isTree, g.isLocaleHome).([]menus.Item)
	}
}

// isLocaleHome reports whether address, a path or a whole address, is the
// home page of one of the site's locales, such as /fr: every page in French
// is under it, so it is no section of the site.
func (g *Pannier) isLocaleHome(address string) bool {
	u, err := url.Parse(address)
	if err != nil {
		return false
	}
	path := strings.TrimRight(u.EscapedPath(), "/")
	return slices.ContainsFunc(g.localeBases(), func(b localeBase) bool {
		return path == b.prefix && (u.Host == "" || strings.EqualFold(u.Host, b.host))
	})
}

// isTree reports whether collection is a page tree (ADR 0040 phase 2),
// whose pages' paths say where they sit.
func (g *Pannier) isTree(collection string) bool {
	c := g.Registry().Collection(collection)
	return c != nil && c.Tree
}

// --- Reading a menu -----------------------------------------------------------

// Menu returns the entries of the menu with key, as this content's reader
// sees them, in ctx's language (LocaleOf: on a page, the locale of its
// address; in a job, the one it was dispatched in), or the default language
// when that is none of the site's. A key that no menu has gives no entries
// and no error, so a template does not fail while an editor renames a menu.
//
//	items, err := pannier.From(r).Site().Menu(r, "main")
//	for _, it := range items {
//		if it.Active(r.Request) { … }
//	}
func (c *Content) Menu(ctx context.Context, key string) ([]menus.Item, error) {
	return c.MenuIn(ctx, key, c.g.localeOf(ctx))
}

// MenuIn is Menu in the language locale.
func (c *Content) MenuIn(ctx context.Context, key, locale string) ([]menus.Item, error) {
	if c.g.menusName == "" {
		return nil, errors.New("pannier: Menu needs menus.Collection() in Config.Collections")
	}
	q := c.Collection(c.g.menusName).Where(internalmenus.FieldKey, Eq, key).Fields(menus.Key)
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
	items, _ := r[menus.Key].([]menus.Item)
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

// menuFunc is the menu view function: {{range menu "main"}} lists the
// entries of the menu with that key as the site's visitors see them, in the
// view's language (LocaleOf), or in the locale a second argument names.
func (g *Pannier) menuFunc(ctx context.Context) func(key string, locale ...string) ([]menus.Link, error) {
	return func(key string, locale ...string) ([]menus.Link, error) {
		if g.menusName == "" {
			return nil, errors.New("pannier: the menu view function needs menus.Collection() in Config.Collections")
		}
		items, err := g.Site().MenuIn(ctx, key, g.localeOr(ctx, locale))
		if err != nil {
			return nil, err
		}
		return menuLinks(items, requestOf(ctx)), nil
	}
}

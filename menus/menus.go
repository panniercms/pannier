// Package menus is the site's navigation (ADR 0040, phase 3). Each menu is a
// record of a collection Pannier provides, found by its key, so menus have
// versions, history, roles, REST and backups like any other content, and
// editors add one without a deploy. Entries are links: a page whose link
// does not resolve for the reader (unpublished, or not readable) drops out
// of the menu with the entries under it, and an entry without a label reads
// its page's title in the language read. See docs/menus.md.
//
// Add the collection to the site's configuration:
//
//	Collections: []*schema.Collection{Articles, Pages, menus.Collection()},
//
// Templates render a menu with {{range menu "main"}}, which gives each
// entry as a Link; Go code reads one with pannier's Content.Menu, which
// gives Items.
package menus

import (
	"net/http"
	"net/url"
	"strings"

	internalmenus "github.com/panniercms/pannier/internal/menus"
	"github.com/panniercms/pannier/schema"
)

// Name is the name of the collection Collection returns, unless the
// application renames it.
const Name = "menus"

// Key is the computed key of a menu record: the menu as the reader should
// see it, a list of Item.
const Key = "_menu"

// Option changes the collection Collection returns.
type Option struct{ localized bool }

// Localized gives each language its own list of entries (ADR 0029): a
// menu's items are localized as a whole. Without it, every language shares
// one list, and only entries without a label change with the language,
// taking their page's title.
var Localized = Option{localized: true}

// Collection returns the menus collection (ADR 0040): add it to
// Config.Collections to let editors change the site's navigation.
//
//	Collections: []*schema.Collection{Articles, Pages, menus.Collection()},
//
// Each record is a menu: a title, a key the templates ask for ("main",
// "footer") and its entries, two levels deep, each a link with an optional
// label. Templates render one with {{range menu "main"}}; Go code reads it
// with Content.Menu, and front ends elsewhere with
// GET /api/v1/menus?filter[key]=main&fields=_menu.
func Collection(options ...Option) *schema.Collection {
	localized := false
	for _, o := range options {
		localized = localized || o.localized
	}
	c := internalmenus.Collection(localized)
	c.Icon = "list-tree"
	internalmenus.Provide(c)
	return c
}

// Item is an entry of a menu as a reader sees it: its label (its link's
// label, else the page's title in the language read), where it leads,
// whether it opens in a new tab, and the entries under it.
type Item struct {
	Label    string `json:"label"`
	URL      string `json:"url"`
	NewTab   bool   `json:"new_tab"`
	Children []Item `json:"children,omitempty"`

	// path is the address as an editor wrote it, when it is a path: URL has
	// the site's own address before it, for a front end elsewhere.
	path string
	// section is set when the pages under the entry's address belong to it,
	// and so make it active: it leads to a page of a page tree, or to an
	// address an editor wrote, other than a home page.
	section bool
}

// address is where the entry leads from a page of the site itself: the path an
// editor wrote, such as /guides, which stays on whichever address the site is
// being visited at, or else URL. The menu view function gives it as Link.URL.
func (m Item) address() string {
	if m.path != "" {
		return m.path
	}
	return m.URL
}

// Current reports whether the entry leads to the page r asks for: the same
// path, on the request's host or the site's. A query string and fragment
// do not count.
func (m Item) Current(r *http.Request) bool {
	if r == nil || r.URL == nil {
		return false
	}
	return samePage(m.address(), r.Host, r.URL.Path)
}

// Active reports whether the page r asks for is in the entry's section: the
// entry, or one of the entries under it, leads to that page, or the page's
// address is under the entry's (/guides/forms under /guides). The second counts
// for an entry to a page of a page tree and to an address, other than a home
// page, and not for one to any other record.
func (m Item) Active(r *http.Request) bool {
	if m.Current(r) {
		return true
	}
	if m.section && r != nil && r.URL != nil && underPage(m.address(), r.Host, r.URL.Path) {
		return true
	}
	for _, c := range m.Children {
		if c.Active(r) {
			return true
		}
	}
	return false
}

// Link is an entry of a menu as the menu view function gives it to a
// template: the entry, whether it is the page being rendered (Current, for
// aria-current="page"), and whether that page is in its section (Active).
// URL is a path for an entry an editor wrote as one.
type Link struct {
	Label    string
	URL      string
	NewTab   bool
	Current  bool
	Active   bool
	Children []Link
}

// samePage reports whether link leads to path on host: a path, or an
// address on host, whose path is path once both are decoded and lose a
// trailing slash.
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

func init() {
	internalmenus.Build = func(items any, isTree, isHome func(string) bool) any {
		return build(items, 0, isTree, isHome)
	}
	internalmenus.Address = func(item any) string { return item.(Item).address() }
}

// build returns a menu's entries as a reader sees them, from its items as
// a read returns them, with their links resolved for that reader: an entry
// whose link does not resolve (no _url) is left out with its children, and
// an empty list of children is left out. The root sets _menu with it
// (internalmenus.Build), since only this package can mark an entry that
// leads to a section.
func build(items any, depth int, isTree, isHome func(string) bool) []Item {
	out := []Item{}
	for _, item := range listItems(items) {
		link, _ := item[internalmenus.FieldLink].(map[string]any)
		href, _ := link[schema.LinkURLKey].(string)
		if href == "" {
			continue
		}
		label, _ := link[schema.LinkLabelKey].(string)
		if label == "" {
			label = href
		}
		newTab, _ := link["new_tab"].(bool)
		entry := Item{Label: label, URL: href, NewTab: newTab}
		switch kind, _ := link["type"].(string); schema.LinkKind(kind) {
		case schema.LinkRecord:
			collection, _ := link["collection"].(string)
			entry.section = isTree(collection)
		case schema.LinkURL:
			written, _ := link["url"].(string)
			if strings.HasPrefix(written, "/") && !strings.HasPrefix(written, "//") {
				entry.path = written
			}
			entry.section = !isHome(written)
		}
		if depth == 0 {
			if children := build(item[internalmenus.FieldChildren], depth+1, isTree, isHome); len(children) > 0 {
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

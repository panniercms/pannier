package adminui

import (
	"errors"
	"net/http"
	"strconv"

	"go.laravel.com/web"

	"github.com/panniercms/pannier/i18n"
	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/schema"
)

// Page trees (ADR 0040): the collection's tree view, which loads the pages
// under a page as it is opened, moves a page under another, and the place
// of the open page that the editor shows (breadcrumbs, the parent picker,
// the publish dialogs' warnings).

// treePageSize is how many pages under one parent the tree view loads at a
// time; "Show more" loads the next ones.
const treePageSize = 100

// treeNodes answers the tree view: the pages directly under ?parent= (the
// top of the tree without it), by title, from ?offset=.
func (h *Handlers) treeNodes(r *web.Request) *web.Response {
	c, ok := h.collection(r)
	if !ok || !c.Tree {
		return web.Abort(http.StatusNotFound)
	}
	offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))
	nodes, total, err := h.Store.TreeChildren(r, principal(r), c.Name, r.URL.Query().Get("parent"), h.contentLocale(r), treePageSize, max(offset, 0))
	if err != nil {
		return h.fail(r, err)
	}
	return web.JSON(map[string]any{"nodes": nodes, "total": total})
}

// moveInput is what the tree view sends to move a page: its new parent, or
// null for the top of the tree.
type moveInput struct {
	Parent *string `json:"parent"`
}

// move puts a page under another (or at the top), as a save of its parent
// field: the same checks, one version, and its descendants follow.
func (h *Handlers) move(r *web.Request) *web.Response {
	c, ok := h.collection(r)
	if !ok || !c.Tree {
		return web.Abort(http.StatusNotFound)
	}
	var in moveInput
	if err := r.BindInto(&in); err != nil {
		return web.Abort(http.StatusBadRequest)
	}
	var parent any
	if in.Parent != nil && *in.Parent != "" {
		parent = *in.Parent
	}
	if _, err := h.Store.Update(r, principal(r), c.Name, r.PathValue("id"), map[string]any{schema.ParentField: parent}); err != nil {
		return h.fail(r, err)
	}
	h.flash(r, i18n.M("server.tree.moved", "document", c.SingularLabel()))
	return web.Back()
}

// treePlace returns what the editor shows of a tree page's place: its
// ancestors, its descendants and how many of them are published. A new
// page (id "") made inside parent is placed under it.
func (h *Handlers) treePlace(r *web.Request, c *schema.Collection, id, parent string) (map[string]any, error) {
	if id != "" {
		place, err := h.Store.Place(r, principal(r), c.Name, id, h.contentLocale(r))
		if err != nil {
			return nil, err
		}
		return map[string]any{"ancestors": place.Ancestors, "descendants": place.Descendants, "publishedBelow": place.PublishedBelow, "depth": c.Depth()}, nil
	}
	out := map[string]any{"ancestors": []store.TreeRecord{}, "descendants": []string{}, "publishedBelow": 0, "depth": c.Depth()}
	if parent == "" {
		return out, nil
	}
	rec, err := h.Store.Get(r, principal(r), c.Name, parent, store.ReadOptions{Draft: h.draft(r, c), Locale: h.contentLocale(r)})
	if errors.Is(err, store.ErrNotFound) {
		return out, nil // A parent that is not there: a page at the top.
	}
	if err != nil {
		return nil, err
	}
	place, err := h.Store.Place(r, principal(r), c.Name, parent, h.contentLocale(r))
	if err != nil {
		return nil, err
	}
	self := store.TreeRecord{ID: parent, Title: rec[c.TitleField], Published: !c.Drafts || rec[store.StatusKey] != store.StatusDraft}
	out["ancestors"] = append(place.Ancestors, self)
	out["parent"] = parent
	return out, nil
}

// pathInput is what the editor sends to learn the path a page would have:
// its parent (empty for the top) and slug as typed.
type pathInput struct {
	Parent string `json:"parent"`
	Slug   string `json:"slug"`
}

// treePath answers the parent picker: the path the page would have, under
// its parent's working path, in the content locale. Null when it would
// have none (no slug yet, or a parent without a path).
func (h *Handlers) treePath(r *web.Request) *web.Response {
	c, ok := h.collection(r)
	if !ok || !c.Tree {
		return web.Abort(http.StatusNotFound)
	}
	var in pathInput
	if err := r.BindInto(&in); err != nil {
		return web.Abort(http.StatusBadRequest)
	}
	if _, err := h.Store.List(r, principal(r), c.Name, store.ListOptions{Limit: 1, Draft: h.draft(r, c)}); err != nil {
		return h.fail(r, err)
	}
	slug := schema.Slugify(in.Slug)
	if slug == "" {
		return web.JSON(map[string]any{"path": nil})
	}
	if in.Parent == "" {
		return web.JSON(map[string]any{"path": store.JoinPath("", slug)})
	}
	paths, err := h.Store.Paths(r, c.Name, h.draft(r, c), h.contentLocale(r), []string{in.Parent})
	if err != nil {
		return h.fail(r, err)
	}
	up, ok := paths[in.Parent]
	if !ok {
		return web.JSON(map[string]any{"path": nil})
	}
	return web.JSON(map[string]any{"path": store.JoinPath(up.Path, slug)})
}

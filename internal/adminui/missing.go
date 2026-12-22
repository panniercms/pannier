package adminui

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/inertia"
	"go.laravel.com/web"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/i18n"
	"github.com/panniercms/pannier/internal/jsonbody"
	"github.com/panniercms/pannier/schema"
)

// Missing pages (ADR 0033, note of 2026-12-20, section 2) is a page of the
// redirects collection, at /collections/{redirects}/missing, as Calendar
// sync is beside its collection: the paths of the site that answered 404,
// with Create redirect (the redirects' new-record editor, with from and
// the language filled in), Ignore and Remove. It has the redirects'
// permissions: read opens it, create is needed for Create redirect, delete
// for Ignore and Remove.

// MissingPages is what the page needs of the log. The root package
// implements it.
type MissingPages interface {
	// Logging says whether the site logs its missing pages now: "on", or
	// "notIndexed" while it is not indexed (development, staging).
	Logging() string
	// List returns a page of the log and how many rows match.
	List(ctx context.Context, q MissingQuery) ([]MissingRow, int, error)
	// Recent counts the paths not ignored that were asked for in the last
	// seven days.
	Recent(ctx context.Context) (int, error)
	// Ignore hides the rows ids (or shows them again), keeping them so
	// their paths are not logged again; Remove deletes them, and records
	// missing_pages.removed for p. Each returns how many rows changed.
	Ignore(ctx context.Context, ids []string, ignore bool) (int, error)
	Remove(ctx context.Context, p access.Principal, ids []string) (int, error)
}

// MissingQuery is what the page asks the log for.
type MissingQuery struct {
	Search  string
	Sort    string // "hits" or "recent"
	Ignored bool
	Offset  int
	Limit   int
}

// MissingRow is a row of the log as the page shows it.
type MissingRow struct {
	ID string `json:"id"`
	// Path is the path as stored, percent-encoded; Shown is how the page
	// shows it, and what Create redirect fills From with.
	Path      string    `json:"path"`
	Shown     string    `json:"shown"`
	Locale    string    `json:"locale"`
	Hits      int64     `json:"hits"`
	FirstSeen time.Time `json:"firstSeen"`
	LastSeen  time.Time `json:"lastSeen"`
	// ReferrerHost is another site's host; ReferrerPath, shown, a page of
	// this site.
	ReferrerHost string `json:"referrerHost"`
	ReferrerPath string `json:"referrerPath"`
	Ignored      bool   `json:"ignored"`
	// Rule is the redirect that now matches the path, if any, until the
	// prune removes the row.
	Rule *MissingRule `json:"rule"`
}

// MissingRule is the rule that matches a row's path.
type MissingRule struct {
	ID     string `json:"id"`
	Status int    `json:"status"`
}

// prefilledText names the text fields of c that prefill[…] may fill: a
// redirect's from and language, for Create redirect.
func (h *Handlers) prefilledText(c *schema.Collection) []string {
	if h.isRedirects(c) {
		return []string{"from", "locale"}
	}
	return nil
}

// missingPerPage is how many rows the page shows at once.
const missingPerPage = 50

// missingCollection returns the redirects collection when the request is
// for its Missing pages page and the site keeps the log.
func (h *Handlers) missingCollection(r *web.Request) (*schema.Collection, bool) {
	c, ok := h.collection(r)
	if !ok || h.Missing == nil || !h.isRedirects(c) {
		return nil, false
	}
	return c, true
}

func (h *Handlers) missingURL(c *schema.Collection) string {
	return h.Path + "/collections/" + url.PathEscape(c.Name) + "/missing"
}

// missingButton is what the redirects table's header shows: the page's
// address and the paths asked for in the last seven days, for a person who
// may read the redirects; nil otherwise.
func (h *Handlers) missingButton(r *web.Request, c *schema.Collection) any {
	if h.Missing == nil || !h.isRedirects(c) || !h.Store.Can(r, principal(r), access.Read, c.Name).Allowed {
		return nil
	}
	n, err := h.Missing.Recent(r)
	if err != nil {
		// The button still leads to the page, which says what failed.
		n = 0
	}
	return map[string]any{"href": h.missingURL(c), "count": n}
}

// missingPage is the Missing pages page.
func (h *Handlers) missingPage(r *web.Request) *web.Response {
	c, ok := h.missingCollection(r)
	if !ok {
		return web.Abort(http.StatusNotFound)
	}
	if err := h.guard(r, access.Read, c.Name); err != nil {
		return h.fail(r, err)
	}
	p := principal(r)
	query := r.URL.Query()
	page, _ := strconv.Atoi(query.Get("page"))
	page = max(page, 1)
	sort := "hits"
	if query.Get("sort") == "recent" {
		sort = "recent"
	}
	show := ""
	if query.Get("show") == "ignored" {
		show = "ignored"
	}
	search := strings.TrimSpace(query.Get("q"))
	if len(search) > 200 {
		search = search[:200]
	}
	// Cut or sent in the middle of a character, it would not be text.
	search = strings.ToValidUTF8(search, "")
	rows, total, err := h.Missing.List(r, MissingQuery{
		Search: search, Sort: sort, Ignored: show == "ignored",
		Offset: (page - 1) * missingPerPage, Limit: missingPerPage,
	})
	if err != nil {
		return h.fail(r, err)
	}
	if rows == nil {
		rows = []MissingRow{}
	}
	lb := h.labels(r)
	locales := []map[string]any{}
	if all := h.Store.Registry().Locales(); len(all) > 1 {
		for _, l := range all {
			locales = append(locales, map[string]any{"code": l.Code, "label": cmpOr(l.Label, l.Code)})
		}
	}
	return inertia.Render("MissingPages", inertia.Props{
		"collection": map[string]any{"name": c.Name, "label": lb.plural(c), "singular": lb.singular(c)},
		"rows":       rows,
		"total":      total,
		"page":       page,
		"perPage":    missingPerPage,
		"filters":    map[string]any{"q": search, "sort": sort, "show": show},
		"locales":    locales,
		"logging":    h.Missing.Logging(),
		"can": map[string]any{
			"create": h.Store.Can(r, p, access.Create, c.Name).Allowed,
			"delete": h.Store.Can(r, p, access.Delete, c.Name).Allowed,
		},
	})
}

// missingIDs reads the rows an action is for.
func missingIDs(r *web.Request) ([]string, bool, error) {
	in, err := jsonbody.Decode[struct {
		IDs     []string `json:"ids"`
		Ignored *bool    `json:"ignored"`
	}](r)
	if err != nil {
		return nil, false, err
	}
	ids := make([]string, 0, len(in.IDs))
	for _, id := range in.IDs {
		if id = strings.TrimSpace(id); id != "" && len(id) <= 64 {
			ids = append(ids, id)
		}
	}
	if len(ids) > 500 {
		ids = ids[:500]
	}
	return ids, in.Ignored == nil || *in.Ignored, nil
}

// ignoreMissing is Ignore (and Show again) on rows: delete on the
// redirects.
func (h *Handlers) ignoreMissing(r *web.Request) *web.Response {
	c, ok := h.missingCollection(r)
	if !ok {
		return web.Abort(http.StatusNotFound)
	}
	ids, ignore, err := missingIDs(r)
	if err != nil {
		return web.Abort(http.StatusBadRequest)
	}
	if err := h.guard(r, access.Delete, c.Name); err != nil {
		return h.fail(r, err)
	}
	n, err := h.Missing.Ignore(r, ids, ignore)
	if err != nil {
		return h.fail(r, err)
	}
	if ignore {
		h.flash(r, i18n.M("server.missingPages.ignored", "count", n))
	} else {
		h.flash(r, i18n.M("server.missingPages.shownAgain", "count", n))
	}
	return web.Back()
}

// removeMissing is Remove on rows: delete on the redirects.
func (h *Handlers) removeMissing(r *web.Request) *web.Response {
	c, ok := h.missingCollection(r)
	if !ok {
		return web.Abort(http.StatusNotFound)
	}
	ids, _, err := missingIDs(r)
	if err != nil {
		return web.Abort(http.StatusBadRequest)
	}
	if err := h.guard(r, access.Delete, c.Name); err != nil {
		return h.fail(r, err)
	}
	n, err := h.Missing.Remove(r, principal(r), ids)
	if err != nil {
		return h.fail(r, err)
	}
	h.flash(r, i18n.M("server.missingPages.removed", "count", n))
	return web.Back()
}

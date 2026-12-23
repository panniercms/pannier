package adminui

import (
	"errors"
	"maps"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"go.laravel.com/db"
	"go.laravel.com/web"

	"github.com/panniercms/pannier/internal/api"
	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/internal/version"
	"github.com/panniercms/pannier/schema"
)

// The collection page is a table of records (docs/admin-layout.md). Its
// view lives in the query string, so a link or a reload opens the same
// one, and the document page keeps it for its previous and next buttons
// and its way back:
//
//	search=hello                 the title contains "hello"
//	sort=-_updated_at            as in the REST API
//	offset=50&limit=50           the page; limit is 25, 50 or 100
//	status=draft,changed         publishing status (collections with drafts)
//	filter[rank][gte]=3          ADR 0023's filters, as in the REST API
//	locale=el                    the content locale (locales.go), whose
//	                             values the table shows and compares;
//	                             filter[_locales][none]=el is "Missing in"
//	view=timeline                another view than the table (ADR 0050,
//	from=2027-05-17              timeline.go), and the first day it shows

// pageSizes are the page sizes the table offers. listLimit is the default.
var pageSizes = []int{25, 50, 100}

// listParams are the parameters of the list query besides the filters.
var listParams = []string{"search", "sort", "offset", "limit", "status", "locale", "view", "from"}

// isListParam reports whether a query parameter belongs to the list's
// view, which links inside a collection carry along.
func isListParam(key string) bool {
	return slices.Contains(listParams, key) || strings.HasPrefix(key, "filter[")
}

// listOptions reads the list's view from the page's query string. Filter
// parameters that are not written as filters are left out and described in
// problems.
func (h *Handlers) listOptions(r *web.Request, c *schema.Collection) (store.ListOptions, []string) {
	q := r.URL.Query()
	offset, _ := strconv.Atoi(q.Get("offset"))
	limit, _ := strconv.Atoi(q.Get("limit"))
	if !slices.Contains(pageSizes, limit) {
		limit = listLimit
	}
	filters, errs := api.ParseFilters(q)
	var problems []string
	for _, e := range errs {
		problems = append(problems, e.Messages...)
	}
	opts := store.ListOptions{
		Limit: limit, Offset: max(offset, 0), Sort: q.Get("sort"), Search: q.Get("search"),
		Filters: filters, Draft: h.draft(r, c), Locale: h.contentLocale(r),
	}
	if status := q.Get("status"); status != "" && opts.Draft {
		opts.Status = strings.Split(status, ",")
	}
	return opts, problems
}

// listPage lists one page of the table. A view the store refuses (a
// filter on a field that was removed since the link was made, say) is
// not an error page: the parts it refuses are left out and described in
// problems, and the rest applies.
func (h *Handlers) listPage(r *web.Request, c *schema.Collection) (store.ListOptions, store.Page, []string, error) {
	opts, page, problems, err := h.listPageAsStored(r, c)
	if err == nil {
		h.translateScheduleErrors(r, c, page.Items)
	}
	return opts, page, problems, err
}

func (h *Handlers) listPageAsStored(r *web.Request, c *schema.Collection) (store.ListOptions, store.Page, []string, error) {
	opts, problems := h.listOptions(r, c)
	page, err := h.Store.List(r, principal(r), c.Name, opts)
	var invalid *store.InvalidError
	if !errors.As(err, &invalid) {
		return opts, page, problems, err
	}
	for _, e := range invalid.Errors {
		problems = append(problems, e.Messages...)
		switch e.Field {
		case "filter":
			opts.Filters = nil
		case "sort":
			opts.Sort = ""
		case "search":
			opts.Search = ""
		case "status":
			opts.Status = nil
		default:
			opts.Filters = slices.DeleteFunc(opts.Filters, func(f store.Filter) bool { return f.Param() == e.Field })
		}
	}
	page, err = h.Store.List(r, principal(r), c.Name, opts)
	return opts, page, problems, err
}

// translateScheduleErrors writes why a listed record's schedule failed in
// the reader's language (ADR 0042), from the schedule's error_text: the
// store's _schedule keeps the English for the API. One query for the
// page; a schedule that failed before Pannier kept the key stays English.
func (h *Handlers) translateScheduleErrors(r *web.Request, c *schema.Collection, items []store.Record) {
	if !c.Drafts {
		return
	}
	failed := map[string]store.Record{}
	for _, item := range items {
		if sc, ok := item[store.ScheduleKey].(store.Record); ok && sc["error"] != nil {
			if id, ok := item["id"].(string); ok {
				failed[id] = sc
			}
		}
	}
	if len(failed) == 0 {
		return
	}
	var rows []struct {
		SubjectID string  `db:"subject_id"`
		ErrorText *string `db:"error_text"`
	}
	err := db.Table(store.ScheduleTable).Select("subject_id", "error_text").WhereEq("subject", c.Name).
		WhereIn("subject_id", slices.Collect(maps.Keys(failed))).WhereNotNull("failed_at").WhereNotNull("error_text").
		OrderBy("failed_at").GetInto(r, &rows)
	if err != nil {
		return
	}
	for _, row := range rows {
		if row.ErrorText == nil {
			continue
		}
		if m, ok := store.ScheduleReason(*row.ErrorText); ok {
			failed[row.SubjectID]["error"] = h.text(r, m)
		}
	}
}

// tableProps are what the table shows besides the records: the image of
// each row, who saved each record last, the titles of records that
// relation filters name, and the filters and statuses that apply.
func (h *Handlers) tableProps(r *web.Request, c *schema.Collection, opts store.ListOptions, page store.Page) map[string]any {
	ids := make([]string, 0, len(page.Items))
	for _, item := range page.Items {
		ids = append(ids, item["id"].(string))
	}
	savers, err := version.LatestSavers(r, c.Name, ids)
	if err != nil {
		savers = map[string]version.Saver{}
	}
	filters := make([]map[string]any, 0, len(opts.Filters))
	for _, f := range opts.Filters {
		filters = append(filters, map[string]any{"path": f.Path, "op": cmpOr(f.Op, "eq"), "values": f.Values})
	}
	return map[string]any{
		"filters":      filters,
		"status":       orEmpty(opts.Status),
		"media":        h.thumbnails(r, c, page.Items),
		"savers":       savers,
		"filterTitles": h.filterTitles(r, c, opts.Filters),
		"can":          h.can(r, c),
	}
}

// thumbnails returns the media items the rows show, by ID: those of the
// collection's top-level media fields. The first one is the row's image;
// others can be columns.
func (h *Handlers) thumbnails(r *web.Request, c *schema.Collection, items []store.Record) map[string]store.Record {
	var ids []string
	for _, f := range c.Fields {
		if f.Kind != schema.KindMedia {
			continue
		}
		for _, item := range items {
			ids = append(ids, linkedIDs(item[f.Name])...)
		}
	}
	if len(ids) == 0 {
		return map[string]store.Record{}
	}
	media, err := h.Store.GetMediaItems(r, principal(r), ids, store.ReadOptions{Locale: h.contentLocale(r)})
	if err != nil {
		return map[string]store.Record{}
	}
	return media
}

// filterTitles returns the titles of the records that filters on relation
// and many-to-many fields name, keyed by the field and then the ID, so a
// filter reads "Author is Ada Lovelace". Records the user may not read are
// left out.
func (h *Handlers) filterTitles(r *web.Request, c *schema.Collection, filters []store.Filter) map[string]map[string]any {
	out := map[string]map[string]any{}
	for _, f := range filters {
		field := c.Field(f.Path)
		if field == nil || (field.Kind != schema.KindRelation && field.Kind != schema.KindRelations) || f.Op == "null" {
			continue
		}
		target := h.Store.Registry().Collection(field.Target)
		if out[f.Path] == nil {
			out[f.Path] = map[string]any{}
		}
		for _, id := range f.Values {
			if related, err := h.Store.Get(r, principal(r), target.Name, id, store.ReadOptions{Draft: h.draft(r, target)}); err == nil {
				out[f.Path][id] = related[target.TitleField]
			}
		}
	}
	return out
}

// listQuery returns the list's view from the request's query string, to
// add to a link inside the collection, or "".
func listQuery(r *web.Request) string {
	out := url.Values{}
	for k, values := range r.URL.Query() {
		if !isListParam(k) {
			continue
		}
		for _, v := range values {
			if v = strings.TrimSpace(v); v != "" {
				out.Add(k, v)
			}
		}
	}
	if len(out) == 0 {
		return ""
	}
	return "?" + out.Encode()
}

func cmpOr(s, fallback string) string {
	if s == "" {
		return fallback
	}
	return s
}

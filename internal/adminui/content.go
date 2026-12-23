package adminui

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"time"

	"go.laravel.com/inertia"
	"go.laravel.com/validation"
	"go.laravel.com/web"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/i18n"
	"github.com/panniercms/pannier/internal/audit"
	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/internal/version"
	"github.com/panniercms/pannier/schema"

	"github.com/panniercms/pannier/internal/jsonbody"
)

// The content pages share one layout of two regions: a left column with
// the collections above the documents of the open collection, and the open
// document. Every page sends what its regions show, so a link or a reload
// opens the same view.

const listLimit = 50

// usedByLimit is how many of the records that point at a document its
// details rail lists; it says how many more there are.
const usedByLimit = 10

// collections returns the collections the user may read, with how many
// documents each holds, for the Content menu and the home page.
func (h *Handlers) collections(r *web.Request) []map[string]any {
	lb := h.labels(r)
	p := principal(r)
	cards := []map[string]any{}
	for _, c := range h.Store.Registry().Collections() {
		page, err := h.Store.List(r, p, c.Name, store.ListOptions{Limit: 1, Draft: h.draft(r, c)})
		if err != nil {
			continue // Collections the user may not read are left out.
		}
		cards = append(cards, map[string]any{
			"name": c.Name, "label": lb.plural(c), "singular": lb.singular(c), "single": c.Single, "icon": c.Icon, "drafts": c.Drafts, "count": page.Total,
			"canCreate": h.Store.Can(r, p, access.Create, c.Name).Allowed,
		})
	}
	return cards
}

func (h *Handlers) index(r *web.Request) *web.Response {
	c, ok := h.collection(r)
	if !ok {
		return web.Abort(http.StatusNotFound)
	}
	if h.isStrings(c) {
		// The site strings are edited on their own screen (ADR 0046).
		return web.Redirect(h.stringsURL(r.URL.Query().Get("locale")))
	}
	if c.Single {
		return h.openSingle(r, c)
	}
	list, err := h.list(r, c, "", true)
	if err != nil {
		return h.fail(r, err)
	}
	props := inertia.Props{
		"collection": h.describe(r, c), "list": list, "collections": h.collections(r),
	}
	if button := h.missingButton(r, c); button != nil {
		// The redirects' Missing pages, in the table's header (ADR 0033).
		props["missingPages"] = button
	}
	return inertia.Render("Collection", props)
}

// openSingle opens a single collection: its record when it has one, else
// the editor that creates it. A user who may not create it is told so.
// There is no document list; the column shows the collections only.
func (h *Handlers) openSingle(r *web.Request, c *schema.Collection) *web.Response {
	page, err := h.Store.List(r, principal(r), c.Name, store.ListOptions{Limit: 1, Draft: h.draft(r, c)})
	if err != nil {
		return h.fail(r, err)
	}
	if len(page.Items) > 0 {
		return web.Redirect(h.documentURL(r, c, page.Items[0]["id"]))
	}
	if h.Store.Can(r, principal(r), access.Create, c.Name).Allowed {
		return h.document(r, c, "", 0)
	}
	return inertia.Render("Collection", inertia.Props{"collection": h.describe(r, c), "collections": h.collections(r)})
}

func (h *Handlers) newRecord(r *web.Request) *web.Response {
	c, ok := h.collection(r)
	if !ok {
		return web.Abort(http.StatusNotFound)
	}
	if c.Single {
		// The record exists or it does not; either way the collection's
		// own URL shows the right thing.
		return web.Redirect(h.collectionURL(r, c))
	}
	return h.document(r, c, "", 0)
}

func (h *Handlers) edit(r *web.Request) *web.Response {
	c, ok := h.collection(r)
	if !ok {
		return web.Abort(http.StatusNotFound)
	}
	if h.isStrings(c) {
		// The record's form gives way to the string screen (ADR 0046); its
		// versions still open, read-only, to be compared and restored.
		return web.Redirect(h.stringsURL(r.URL.Query().Get("locale")))
	}
	return h.document(r, c, r.PathValue("id"), 0)
}

func (h *Handlers) showVersion(r *web.Request) *web.Response {
	c, ok := h.collection(r)
	if !ok {
		return web.Abort(http.StatusNotFound)
	}
	n, err := strconv.ParseInt(r.PathValue("number"), 10, 64)
	if err != nil || n < 1 {
		return web.Abort(http.StatusNotFound)
	}
	return h.document(r, c, r.PathValue("id"), n)
}

// document renders the editor. An empty id is a new record; a non-zero
// viewing shows that version read-only, which also works for a deleted
// record, so it can be restored.
func (h *Handlers) document(r *web.Request, c *schema.Collection, id string, viewing int64) *web.Response {
	p := principal(r)
	// A single collection has no document list; it still needs the read
	// check that listing makes.
	var list map[string]any
	var err error
	if c.Single {
		_, err = h.Store.List(r, p, c.Name, store.ListOptions{Limit: 1, Draft: h.draft(r, c)})
	} else {
		list, err = h.list(r, c, id, false)
	}
	if err != nil {
		return h.fail(r, err)
	}
	options, err := h.relationOptions(r, c)
	if err != nil {
		return h.fail(r, err)
	}
	locale := h.contentLocale(r)
	doc := map[string]any{
		"record": nil, "history": []any{}, "viewing": viewing, "deleted": false, "latest": 0,
		"options": options, "can": h.can(r, c), "media": map[string]store.Record{},
		"library": h.libraryProps(r, c),
	}
	if targets := h.linkTargets(r, c); targets != nil {
		doc["linkTargets"] = targets
	}
	if id != "" && viewing == 0 {
		// The fields whose menu offers AI's text tasks, and the search
		// engine fields Suggest fills (ADR 0053, phase 2).
		if fields := h.aiDocument(r, c); fields != nil {
			doc["ai"] = fields
		}
	}
	if id != "" {
		// In a collection with drafts, history holds working copies, so a
		// user who may not preview sees the published copy without it, as
		// does one who previews only their own records, on someone else's.
		draft := h.draftOf(r, c, id)
		if c.Drafts && !draft {
			if doc["can"], err = h.withoutDrafts(r, c, id); err != nil {
				return h.fail(r, err)
			}
		}
		var history []version.Version
		if !c.Drafts || draft || viewing > 0 {
			history, err = h.Store.History(r, p, c.Name, id)
			if err != nil {
				return h.fail(r, err)
			}
		}
		// What the versions' causes name (ADR 0052): a release, the
		// record a copy was made from.
		var causes store.CauseTitles
		if slices.ContainsFunc(history, func(v version.Version) bool { return !v.Cause.IsZero() }) {
			if causes, err = h.Store.CauseTitles(r, p, c.Name, history); err != nil {
				return h.fail(r, err)
			}
		}
		entries := make([]map[string]any, 0, len(history))
		vias, err := backgroundVias(r, history)
		if err != nil {
			return h.fail(r, err)
		}
		for _, v := range history {
			e := historyEntry(v)
			if via, ok := vias[v.ChangesetID]; ok {
				e["via"] = via
			}
			if cause := historyCause(v.Cause, causes); cause != nil {
				if v.Cause.RemovedLocale != "" {
					cause["removedLocaleLabel"] = h.Store.Registry().LocaleLabel(v.Cause.RemovedLocale)
				}
				e["cause"] = cause
			}
			entries = append(entries, e)
		}
		deleted := len(history) > 0 && history[0].Op == version.Deleted
		doc["history"], doc["deleted"] = entries, deleted
		if len(history) > 0 {
			doc["latest"] = history[0].Number
		}

		// A version that keeps changes only (ADR 0050) has no values to
		// open: an old one leads to the record, a deleted record shows
		// what its history says.
		if viewing > 0 && len(history) > 0 && !deleted {
			if i := slices.IndexFunc(history, func(v version.Version) bool { return v.Number == viewing }); i >= 0 && history[i].Snapshot == nil {
				return web.Redirect(h.documentURL(r, c, id))
			}
		}
		var record store.Record
		switch {
		case deleted && history[0].Snapshot == nil:
			viewing = history[0].Number
			doc["viewing"] = viewing
			record = store.Record{"id": id, schema.VersionKey: viewing}
		case viewing > 0:
			record, err = h.Store.GetVersion(r, p, c.Name, id, viewing, store.ReadOptions{Locale: locale})
		case deleted:
			// A deleted record opens at its last version, read-only.
			viewing = history[0].Number
			doc["viewing"] = viewing
			record, err = h.Store.GetVersion(r, p, c.Name, id, viewing, store.ReadOptions{Locale: locale})
		default:
			record, err = h.Store.Get(r, p, c.Name, id, store.ReadOptions{Draft: draft, Locale: locale})
		}
		if err != nil {
			return h.fail(r, err)
		}
		doc["record"] = record
		if viewing == 0 && !deleted {
			// What this record allows, own grants included (ADR 0043): a
			// role that may change only its own records sees why not here.
			if doc["can"], err = h.canRecord(r, c, record, doc["can"].(map[string]any)); err != nil {
				return h.fail(r, err)
			}
			// Only where owners mean something (ownersUsed): nil would
			// reach the page as an empty owner.
			owner, err := h.ownerProps(r, c, record)
			if err != nil {
				return h.fail(r, err)
			}
			if owner != nil {
				doc["owner"] = owner
			}
		}
		if len(history) == 0 {
			// The published copy's version, so a save names it.
			doc["latest"] = record[schema.VersionKey]
		}
		if c.Drafts && viewing == 0 && !deleted {
			publication, err := h.publication(r, c, id)
			if err != nil {
				return h.fail(r, err)
			}
			doc["publication"] = publication
			// The review workflow (ADR 0031), for whoever reads the
			// working copy.
			if h.draftOf(r, c, id) {
				review, err := h.reviewProps(r, c, id, record)
				if err != nil {
					return h.fail(r, err)
				}
				if review != nil {
					doc["review"] = review
				}
				// Releases (ADR 0031): those that hold it, and "Add to
				// release…".
				releases, err := h.documentReleases(r, c, id)
				if err != nil {
					return h.fail(r, err)
				}
				if releases != nil {
					doc["releases"] = releases
				}
			}
		}
		// Only for a localized record: an empty value would reach the
		// editor as {} and read as one.
		localeProps, err := h.localeProps(r, c, record, history, viewing)
		if err != nil {
			return h.fail(r, err)
		}
		if localeProps != nil {
			doc["locale"] = localeProps
		}
		if viewing == 0 && !deleted {
			// "Open on site" (ADR 0033): the published record's address.
			doc["siteURL"] = h.siteURL(r, c, id, r.URL.Query().Get("locale"))
			// Live preview (ADR 0032), when the collection has a template.
			if p := h.previewProps(c); p != nil {
				doc["preview"] = p
			}
		}
		// Titles of the related records in every locale too, for the
		// fallback hints and compare of localized relations.
		titled := []store.Record{record}
		if localeProps != nil {
			if values, ok := localeProps["values"].(map[string]any); ok {
				titled = append(titled, values)
			}
		}
		titles, unreachable := h.relationTitles(r, c, titled)
		if h.isRedirects(c) {
			// The rule's page, and the addresses its target redirects
			// through, which the editor suggests pointing past.
			titles["to_record"] = h.refTitles(r, record, &unreachable)
			if viewing == 0 && !deleted {
				chain, err := h.Redirects.Chain(r, record)
				if err != nil {
					return h.fail(r, err)
				}
				doc["redirectChain"] = orEmpty(chain)
			}
		}
		doc["titles"] = titles
		doc["unreachable"] = unreachable
		doc["media"] = h.documentMedia(r, c, titled...)
		if h.isForms(c) && !deleted {
			// "42 submissions, 3 new" in the details rail (ADR 0034).
			doc["submissions"] = h.formSubmissionsProps(r, id)
		}
		// Reverse fields (ADR 0041) are not form values: the editor shows
		// them as cards, from reverse.
		for _, f := range c.ReverseFields() {
			delete(record, f.Name)
		}
		if viewing == 0 && !deleted && len(c.ReverseFields()) > 0 {
			reverse, err := h.reverseProps(r, c, id, locale)
			if err != nil {
				return h.fail(r, err)
			}
			doc["reverse"] = reverse
		}
		if !deleted {
			// What points at the record, for the details rail.
			usedBy, err := h.Store.UsedByIn(r, p, c.Name, id, locale, usedByLimit)
			if err != nil {
				return h.fail(r, err)
			}
			doc["usedBy"] = usedBy
		}
		if viewing == 0 && !deleted {
			// The application's actions that apply to it (ADR 0050).
			doc["actions"] = h.documentActions(r, c, record)
		}
	} else if values := prefill(r, c, h.prefilledText(c)...); len(values) > 0 {
		// "New article with this author" (ADR 0041): the new record starts
		// pointing at the record it came from, whose title the input shows.
		doc["prefill"] = values
		doc["titles"], doc["unreachable"] = h.relationTitles(r, c, []store.Record{values})
	}
	if id == "" && c.Single {
		// Creating a single collection's record again after it was deleted
		// is allowed; the editor offers the deleted one, to restore instead.
		latest, err := version.Recent(r, []string{c.Name}, 1)
		if err != nil {
			return h.fail(r, err)
		}
		if len(latest) == 1 && latest[0].Op == version.Deleted {
			doc["restorable"] = map[string]any{"id": latest[0].SubjectID, "number": latest[0].Number}
		}
	}
	// The review workflow's publish gate (ADR 0031): new and existing
	// documents alike publish an approved save only, or with a full-access
	// role's reason.
	if c.Drafts && h.draft(r, c) {
		if w, err := h.Store.WorkflowOf(r, c.Name); err != nil {
			return h.fail(r, err)
		} else if w != nil {
			doc["gate"] = map[string]any{"workflow": w.Label, "bypass": h.decision(r, h.Store.BypassDecision(r, p))}
		}
	}
	if c.Tree && viewing == 0 && doc["deleted"] != true {
		place, err := h.treePlace(r, c, id, r.URL.Query().Get("parent"))
		if err != nil {
			return h.fail(r, err)
		}
		doc["tree"] = place
	}
	props := inertia.Props{"collection": h.describe(r, c), "document": doc, "collections": h.collections(r)}
	if list != nil {
		props["list"] = list
	}
	return inertia.Render("Document", props)
}

// backgroundVias returns, by changeset, the versions of history made by a
// queued job or a workflow step (ADR 0050, section 6), which History marks
// "(job)" or "(process)" beside the name they were saved under. The
// other changesets are left out.
func backgroundVias(ctx context.Context, history []version.Version) (map[string]audit.Via, error) {
	ids := make([]string, 0, len(history))
	for _, v := range history {
		if v.ChangesetID != "" {
			ids = append(ids, v.ChangesetID)
		}
	}
	changesets, err := audit.Changesets(ctx, ids)
	if err != nil {
		return nil, err
	}
	out := map[string]audit.Via{}
	for id, c := range changesets {
		if c.Via == audit.Job || c.Via == audit.Workflow {
			out[id] = c.Via
		}
	}
	return out, nil
}

func historyEntry(v version.Version) map[string]any {
	e := map[string]any{
		"number": v.Number, "op": v.Op, "actor": v.ActorName, "actorKind": v.ActorKind,
		"changed": orEmpty(v.Changed), "createdAt": v.CreatedAt,
	}
	if v.Snapshot == nil {
		// It keeps which fields changed, not their values (ADR 0050): it
		// cannot be opened, compared or restored.
		e["changesOnly"] = true
	}
	return e
}

// historyCause is why a version was saved (ADR 0052), as History says it,
// or nil for a plain edit: the version restored, the original a copy was
// made from (its title, and whether it still exists and may be opened),
// the release that published it (its title now, empty once deleted).
func historyCause(cause version.Cause, titles store.CauseTitles) map[string]any {
	if cause.IsZero() {
		return nil
	}
	out := map[string]any{}
	if cause.RestoredFrom > 0 {
		out["restoredFrom"] = cause.RestoredFrom
	}
	if cause.CopyOf != "" {
		out["copyOf"] = cause.CopyOf
		if title, ok := titles.Originals[cause.CopyOf]; ok {
			out["original"] = title
		}
	}
	if cause.Release != "" {
		out["release"] = cause.Release
		out["releaseTitle"] = titles.Releases[cause.Release]
		out["reverted"] = cause.Reverted
	}
	if cause.WithoutApproval {
		out["withoutApproval"] = true
	}
	if cause.RemovedLocale != "" {
		out["removedLocale"] = cause.RemovedLocale
	}
	if cause.AI != nil {
		// Which tasks and model; the fields stay with the API (ADR 0053).
		out["ai"] = map[string]any{"tasks": cause.AI.Tasks, "model": cause.AI.Model}
	}
	return out
}

// list returns one page of the collection's records. Its view (search,
// sort, page, filters, status) comes from the page's query string, which
// the admin keeps on every link inside the collection (see table.go). On
// the collection page (table) it also has what the table shows besides the
// records. With the ID of the open document, it says which documents come
// before and after it in the list.
func (h *Handlers) list(r *web.Request, c *schema.Collection, open string, table bool) (map[string]any, error) {
	opts, page, problems, err := h.listPage(r, c)
	if err != nil {
		return nil, err
	}
	h.fillTitles(r, c, page.Items, opts.Locale)
	// A table shows titles only, with no way to open a related record, so
	// it needs no list of unreachable ones.
	titles, _ := h.relationTitles(r, c, page.Items)
	out := map[string]any{
		"page":      page,
		"titles":    titles,
		"presence":  h.pagePresence(r, c, page.Items),
		"search":    opts.Search,
		"sort":      opts.Sort,
		"problems":  orEmpty(problems),
		"canCreate": h.Store.Can(r, principal(r), access.Create, c.Name).Allowed,
	}
	if table {
		maps.Copy(out, h.tableProps(r, c, opts, page))
		// The application's actions (ADR 0050): for the row menus and
		// the selection.
		out["actions"], out["actionsFor"], out["actionConfirms"] = h.tableActions(r, c, page.Items)
		// The view shown (ADR 0050, section 4), and the timeline's records
		// when it is the timeline.
		out["view"] = string(viewOf(r, c))
		if viewOf(r, c) == schema.TimelineView {
			out["timeline"] = h.timeline(r, c, opts)
		}
	}
	if open != "" {
		neighbours, err := h.neighbours(r, c, opts, page, open)
		if err != nil {
			return nil, err
		}
		out["neighbours"] = neighbours
	}
	return out, nil
}

// neighbours returns the documents before and after the open one in the
// list pane, for the editor's previous and next buttons, or nil for each
// end. Each has its ID, its title and the list offset that shows it.
//
// They come from the page the list already loaded: the same options, so
// the same search and order, ties and empty values included, on SQLite
// and PostgreSQL alike. Only at the edge of the page does it ask for one
// more record, from the page before or after, and then the offset moves
// the list to that page. A document that is not on the list's page (one
// the search leaves out, say) has no neighbours.
func (h *Handlers) neighbours(r *web.Request, c *schema.Collection, opts store.ListOptions, page store.Page, open string) (map[string]any, error) {
	at := slices.IndexFunc(page.Items, func(item store.Record) bool { return item["id"] == open })
	out := map[string]any{"previous": nil, "next": nil}
	if at < 0 {
		return out, nil
	}
	link := func(item store.Record, offset int) map[string]any {
		return map[string]any{"id": item["id"], "title": item[c.TitleField], "offset": offset}
	}
	// one reads the record at position n of the whole list.
	one := func(n int) (store.Record, error) {
		more := opts
		more.Limit, more.Offset = 1, n
		p, err := h.Store.List(r, principal(r), c.Name, more)
		if err != nil || len(p.Items) == 0 {
			return nil, err
		}
		h.fillTitles(r, c, p.Items, opts.Locale)
		return p.Items[0], nil
	}
	switch {
	case at > 0:
		out["previous"] = link(page.Items[at-1], page.Offset)
	case page.Offset > 0:
		item, err := one(page.Offset - 1)
		if err != nil {
			return nil, err
		}
		if item != nil {
			out["previous"] = link(item, max(page.Offset-page.Limit, 0))
		}
	}
	switch end := page.Offset + len(page.Items); {
	case at < len(page.Items)-1:
		out["next"] = link(page.Items[at+1], page.Offset)
	case end < page.Total:
		item, err := one(end)
		if err != nil {
			return nil, err
		}
		if item != nil {
			out["next"] = link(item, end)
		}
	}
	return out, nil
}

// relationPath is a relation or many-to-many field: at the top level, keyed
// by its name, or inside the items of a group or blocks field, keyed by its
// path without item positions (sections.articles).
type relationPath struct {
	key    string
	target string
	// list is the top-level list field the path goes through, or nil.
	list *schema.Field
}

// relationPaths returns c's relation and many-to-many fields, those inside
// items included. A path that block types share is listed once.
func relationPaths(c *schema.Collection) []relationPath {
	var out []relationPath
	seen := map[string]bool{}
	for _, f := range c.Fields {
		if f.Kind == schema.KindRelation || f.Kind == schema.KindRelations {
			out = append(out, relationPath{key: f.Name, target: f.Target})
		}
	}
	for _, it := range c.ItemReferences() {
		if it.Field.Kind != schema.KindMedia && !seen[it.Path] {
			seen[it.Path] = true
			out = append(out, relationPath{key: it.Path, target: it.Field.Target, list: it.List})
		}
	}
	return out
}

// ids returns the IDs a record holds at the path.
func (rp relationPath) ids(record store.Record) []string {
	if rp.list == nil {
		return linkedIDs(record[rp.key])
	}
	var ids []string
	lists := []any{record[rp.list.Name]}
	if by, ok := record[rp.list.Name].(store.ByLocale); ok {
		// A localized list read in every locale: each locale's items.
		lists = nil
		for _, code := range slices.Sorted(maps.Keys(by)) {
			lists = append(lists, by[code])
		}
	}
	for _, list := range lists {
		schema.WalkItems(rp.list, list, rp.list.Name, func(sf *schema.Field, item map[string]any, _, path string) {
			if path == rp.key && sf.Target == rp.target && (sf.Kind == schema.KindRelation || sf.Kind == schema.KindRelations) {
				ids = append(ids, linkedIDs(item[sf.Name])...)
			}
		})
	}
	return ids
}

// relationTitles returns, for each relation field, the title of every
// related record in items, so the admin shows "Ada Lovelace" rather than an
// ID. Fields inside the items of groups and blocks are keyed by their path,
// such as sections.articles. A record the user may not read, or that no
// longer exists, is left out and the admin falls back to its ID.
//
// unreachable lists the records that exist but the user cannot open,
// because their role reaches only its own records there (ADR 0043): a
// relation's IDs, and a link's "collection:id". Their title is "A record
// you cannot open", and the admin offers no way to open them.
func (h *Handlers) relationTitles(r *web.Request, c *schema.Collection, items []store.Record) (titles map[string]map[string]any, unreachable []string) {
	titles = map[string]map[string]any{}
	unreachable = []string{}
	locale := h.contentLocale(r)
	for _, rp := range relationPaths(c) {
		target := h.Store.Registry().Collection(rp.target)
		found := map[string]any{}
		for _, item := range items {
			for _, id := range rp.ids(item) {
				if _, done := found[id]; done {
					continue
				}
				if title, ok := h.recordTitle(r, target, id, locale); ok {
					found[id] = title
				} else if hidden, _ := h.Store.Unreachable(r, principal(r), target.Name, id); hidden {
					// Someone else's, for a role that reaches only its own
					// (ADR 0043): the ID stays, with no title.
					found[id] = h.text(r, i18n.M("server.document.unreachable"))
					if !slices.Contains(unreachable, id) {
						unreachable = append(unreachable, id)
					}
				}
			}
		}
		titles[rp.key] = found
	}
	h.linkTitles(r, c, items, titles, &unreachable)
	return titles, unreachable
}

// linkTitles adds, for each link field (ADR 0040), the title of every
// record its links point at, keyed by its path and then by
// "collection:id", so the link input shows the page's title as its
// label's placeholder. A record the user cannot open (ADR 0043) is titled
// so and added to unreachable.
func (h *Handlers) linkTitles(r *web.Request, c *schema.Collection, items []store.Record, titles map[string]map[string]any, unreachable *[]string) {
	locale := h.contentLocale(r)
	add := func(path string, v any) {
		kind, collection, id, ok := schema.LinkTarget(v)
		if !ok || kind != schema.LinkRecord {
			return
		}
		found := titles[path]
		if found == nil {
			found = map[string]any{}
			titles[path] = found
		}
		ref := collection + ":" + id
		if _, done := found[ref]; done {
			return
		}
		if target := h.Store.Registry().Collection(collection); target != nil {
			if title, ok := h.recordTitle(r, target, id, locale); ok {
				found[ref] = title
			} else if hidden, _ := h.Store.Unreachable(r, principal(r), target.Name, id); hidden {
				found[ref] = h.text(r, i18n.M("server.document.unreachable"))
				if !slices.Contains(*unreachable, ref) {
					*unreachable = append(*unreachable, ref)
				}
			}
		}
	}
	for _, item := range items {
		for _, f := range c.Fields {
			values := []any{item[f.Name]}
			if by, ok := item[f.Name].(store.ByLocale); ok {
				values = nil
				for _, code := range slices.Sorted(maps.Keys(by)) {
					values = append(values, by[code])
				}
			}
			for _, v := range values {
				switch {
				case f.Kind == schema.KindLink:
					add(f.Name, v)
				case f.IsList():
					schema.WalkItems(f, v, f.Name, func(sf *schema.Field, it map[string]any, _, path string) {
						if sf.Kind == schema.KindLink {
							add(path, it[sf.Name])
						}
					})
				}
			}
		}
	}
}

// relationOptions lists, for each relation field, the records a picker
// shows before anything is typed: the first 20 by title. Typing searches
// the whole collection through search. Fields inside items are keyed by
// their path, as in relationTitles.
func (h *Handlers) relationOptions(r *web.Request, c *schema.Collection) (map[string][]map[string]any, error) {
	options := map[string][]map[string]any{}
	locale := h.contentLocale(r)
	for _, rp := range relationPaths(c) {
		target := h.Store.Registry().Collection(rp.target)
		list := []map[string]any{}
		page, err := h.Store.List(r, principal(r), target.Name, store.ListOptions{Limit: 20, Sort: target.TitleField, Draft: h.draft(r, target), Locale: locale})
		if err == nil {
			h.fillTitles(r, target, page.Items, locale)
			for _, item := range page.Items {
				list = append(list, map[string]any{"id": item["id"], "title": item[target.TitleField]})
			}
		}
		options[rp.key] = list
	}
	return options, nil
}

// --- Writes ----------------------------------------------------------------

func (h *Handlers) store(r *web.Request) *web.Response {
	c, ok := h.collection(r)
	if !ok {
		return web.Abort(http.StatusNotFound)
	}
	input, err := jsonbody.Decode[map[string]any](r)
	if err != nil {
		return web.Abort(http.StatusBadRequest)
	}
	// AI fills only records already saved (ADR 0053): nothing to keep.
	delete(input, "_ai")
	record, err := h.Store.Create(r, principal(r), c.Name, input)
	if err != nil {
		return h.fail(r, err)
	}
	if c.Drafts && !h.draft(r, c) && record[store.StatusKey] == store.StatusDraft {
		// They see published copies only, so the new draft would be a 404.
		h.flash(r, i18n.M("server.document.createdHidden", "document", c.SingularLabel()))
		return web.Redirect(h.collectionURL(r, c))
	}
	h.flash(r, savedAs(c, input, "server.document.created", "server.document.createdPublished"))
	return web.Redirect(h.documentURL(r, c, record["id"]))
}

func (h *Handlers) update(r *web.Request) *web.Response {
	c, ok := h.collection(r)
	if !ok {
		return web.Abort(http.StatusNotFound)
	}
	if c.Drafts && !h.draft(r, c) {
		// The editor showed them the published copy. Saving its values
		// would overwrite the working copy with changes they cannot see.
		h.flashError(r, h.text(r, seesPublished(c)))
		return web.Back()
	}
	input, err := jsonbody.Decode[map[string]any](r)
	if err != nil {
		return web.Abort(http.StatusBadRequest)
	}
	// "Add a redirect" unticked in the publish dialog (ADR 0033).
	var redirect *bool
	if v, ok := input["_redirect"].(bool); ok {
		redirect = &v
	}
	delete(input, "_redirect")
	// The fields AI filled that the person saved unedited (ADR 0053).
	ctx := withAI(h.withoutRedirect(r, redirect), c.Name, r.PathValue("id"), aiNote(input))
	// In another locale, localized fields in input are that locale's
	// values; shared fields are shared (ADR 0029).
	if _, err := h.Store.UpdateIn(ctx, principal(r), c.Name, r.PathValue("id"), h.contentLocale(r), input); err != nil {
		return h.fail(r, err)
	}
	h.flash(r, savedAs(c, input, "server.document.saved", "server.document.savedPublished"))
	return web.Back()
}

// savedAs is the message for a create or update: the key saved, or the key
// published when the save was published too.
func savedAs(c *schema.Collection, input map[string]any, saved, published string) i18n.Message {
	if publish, _ := input["_publish"].(bool); publish && c.Drafts {
		return i18n.M(published, "document", c.SingularLabel())
	}
	return i18n.M(saved, "document", c.SingularLabel())
}

func (h *Handlers) destroy(r *web.Request) *web.Response {
	c, ok := h.collection(r)
	if !ok {
		return web.Abort(http.StatusNotFound)
	}
	ctx := context.Context(r)
	if h.isForms(c) && r.URL.Query().Get("with_submissions") == "1" {
		// "Delete the form and its submissions" (ADR 0034, section 1).
		ctx = store.WithFormSubmissions(r)
	}
	if err := h.Store.Delete(ctx, principal(r), c.Name, r.PathValue("id")); err != nil {
		return h.fail(r, err)
	}
	h.flash(r, i18n.M("server.document.deleted", "document", c.SingularLabel()))
	return web.Redirect(h.collectionURL(r, c))
}

func (h *Handlers) restore(r *web.Request) *web.Response {
	c, ok := h.collection(r)
	if !ok {
		return web.Abort(http.StatusNotFound)
	}
	n, err := strconv.ParseInt(r.PathValue("number"), 10, 64)
	if err != nil {
		return web.Abort(http.StatusNotFound)
	}
	// "Restore and publish" is a restore and a publish in one changeset
	// (ADR 0024). They are two writes: when publishing is refused, the
	// restore stays, as a draft.
	publish := c.Drafts && r.URL.Query().Get("publish") == "1"
	ctx := r.Context()
	if publish {
		ctx = version.InChangeset(ctx)
	}
	restored, err := h.Store.RestoreVersion(ctx, principal(r), c.Name, r.PathValue("id"), n)
	if err != nil {
		return h.fail(r, err)
	}
	record := restored.Record
	current := record[schema.VersionKey]
	message := i18n.M("server.document.restored", "version", n, "current", current)
	if len(restored.Message) > 0 {
		// Fields the role may not change kept their values (ADR 0043).
		message = i18n.M("server.document.restoredKept", "version", n, "current", current, "kept", restored.Message)
	}
	if publish {
		if _, err := h.Store.Publish(ctx, principal(r), c.Name, record["id"].(string), store.PublishOptions{Expect: record[schema.VersionKey].(int64)}); err != nil {
			h.flashError(r, h.text(r, i18n.M("server.document.restoredNotPublished", "version", n, "current", current, "reason", h.refusal(r, err))))
			return web.Redirect(h.documentURL(r, c, record["id"]))
		}
		message = i18n.M("server.document.restoredPublished", "version", n, "current", current)
	}
	h.flash(r, message)
	return web.Redirect(h.documentURL(r, c, record["id"]))
}

// seesPublished is why a user who may not preview c may not save from the
// admin: the editor shows them the published copy.
func seesPublished(c *schema.Collection) i18n.Message {
	return i18n.M("server.document.seesPublished", "document", c.SingularLabel().InSentence())
}

// refusal says in one sentence why a write was refused, for a flash
// message, in the editor's language.
func (h *Handlers) refusal(r *web.Request, err error) string {
	var (
		invalid  *store.InvalidError
		denied   *store.DeniedError
		conflict *store.ConflictError
	)
	switch {
	case errors.As(err, &invalid):
		for _, e := range h.fieldErrors(r, invalid) {
			if len(e.Messages) > 0 {
				return e.Messages[0]
			}
		}
	case errors.As(err, &denied):
		return h.reason(r, denied.Decision)
	case errors.As(err, &conflict):
		return h.conflictText(r, conflict)
	case hookFailed(err):
		return h.text(r, notSaved)
	}
	return err.Error()
}

// --- Publishing (collections with drafts) ---------------------------------

// publication returns what the editor shows about publishing a record,
// besides the _status, _published_version, _published_at,
// _first_published_at and _schedule its working copy carries: its schedules in full, and the records it
// links to that are not published, to offer publishing them with it.
func (h *Handlers) publication(r *web.Request, c *schema.Collection, id string) (map[string]any, error) {
	p := principal(r)
	out := map[string]any{"schedules": []store.Schedule{}, "unpublishedLinks": []store.LinkedRecord{}}
	if !h.draftOf(r, c, id) {
		return out, nil
	}
	schedules, err := h.Store.Schedules(r, p, c.Name, id)
	if err != nil {
		return nil, err
	}
	links, err := h.Store.UnpublishedLinks(r, p, c.Name, id)
	if err != nil {
		return nil, err
	}
	// Each linked record says whether the user may publish it, so the
	// editor offers only those.
	offered := make([]map[string]any, 0, len(links))
	for _, l := range links {
		offered = append(offered, map[string]any{
			"field": l.Field, "collection": l.Collection, "id": l.ID, "title": l.Title,
			"canPublish": h.Store.Can(r, p, access.Publish, l.Collection).Allowed,
		})
	}
	// Why a schedule failed, in the reader's language (ADR 0042): Error
	// keeps the English for the API; a schedule that failed before Pannier
	// kept the key shows it as it is.
	for i := range schedules {
		if !schedules[i].Text.IsZero() {
			schedules[i].Error = h.text(r, schedules[i].Text)
		}
	}
	out["schedules"], out["unpublishedLinks"] = schedules, offered
	return out, nil
}

// publishInput is what the editor sends to publish: the version the editor
// shows, and other records to publish with it, such as an author created
// alongside the article. Version publishes an earlier save instead of the
// working copy ("Publish v12" on an old version).
type publishInput struct {
	Expect  int64               `json:"_version"`
	Version int64               `json:"version"`
	With    []store.PublishItem `json:"with"`
	// Bypass is a full-access role's reason for publishing a version that
	// is not approved, in a collection with a review workflow (ADR 0031).
	Bypass string `json:"bypass_reason"`
	// Redirect false skips the automatic redirect when publishing moves
	// the record (ADR 0033).
	Redirect *bool `json:"redirect"`
}

func (h *Handlers) publish(r *web.Request) *web.Response {
	c, ok := h.collection(r)
	if !ok {
		return web.Abort(http.StatusNotFound)
	}
	in, err := jsonbody.Decode[publishInput](r)
	if err != nil {
		return web.Abort(http.StatusBadRequest)
	}
	items := append([]store.PublishItem{{Collection: c.Name, ID: r.PathValue("id"), Options: store.PublishOptions{Expect: in.Expect, Version: in.Version, Bypass: in.Bypass}}}, in.With...)
	if _, err := h.Store.PublishAll(h.withoutRedirect(r, in.Redirect), principal(r), items); err != nil {
		return h.fail(r, err)
	}
	message := i18n.M("server.document.published", "document", c.SingularLabel())
	if in.Version != 0 {
		message = i18n.M("server.document.versionPublished", "version", in.Version)
	}
	if len(in.With) > 0 {
		message = i18n.M("server.document.publishedWith", "document", c.SingularLabel(), "count", len(in.With))
	}
	h.flash(r, message)
	return web.Back()
}

func (h *Handlers) unpublish(r *web.Request) *web.Response {
	c, ok := h.collection(r)
	if !ok {
		return web.Abort(http.StatusNotFound)
	}
	if _, err := h.Store.Unpublish(r, principal(r), c.Name, r.PathValue("id")); err != nil {
		return h.fail(r, err)
	}
	h.flash(r, i18n.M("server.document.unpublished", "document", c.SingularLabel()))
	return web.Back()
}

// scheduleInput sets a record's schedules. Times are RFC 3339; an empty
// one is left as it is.
type scheduleInput struct {
	PublishAt   string `json:"publish_at"`
	UnpublishAt string `json:"unpublish_at"`
	Version     int64  `json:"_version"`
}

func (h *Handlers) schedule(r *web.Request) *web.Response {
	c, ok := h.collection(r)
	if !ok {
		return web.Abort(http.StatusNotFound)
	}
	in, err := jsonbody.Decode[scheduleInput](r)
	if err != nil {
		return web.Abort(http.StatusBadRequest)
	}
	set := store.ScheduleInput{Expect: in.Version}
	var errs validation.Errors
	for key, pair := range map[string]struct {
		text   string
		target **time.Time
	}{"publish_at": {in.PublishAt, &set.PublishAt}, "unpublish_at": {in.UnpublishAt, &set.UnpublishAt}} {
		if pair.text == "" {
			continue
		}
		t, err := time.Parse(time.RFC3339Nano, pair.text)
		if err != nil {
			errs.Add(key, h.text(r, i18n.M("server.document.chooseDateTime")))
			continue
		}
		*pair.target = &t
	}
	if len(errs) > 0 {
		return web.InvalidErrors(errs)
	}
	if _, err := h.Store.SetSchedule(r, principal(r), c.Name, r.PathValue("id"), set); err != nil {
		return h.fail(r, err)
	}
	h.flash(r, i18n.M("server.document.scheduled"))
	return web.Back()
}

func (h *Handlers) unschedule(r *web.Request) *web.Response {
	c, ok := h.collection(r)
	if !ok {
		return web.Abort(http.StatusNotFound)
	}
	action := store.ScheduleAction(r.URL.Query().Get("action"))
	if err := h.Store.CancelSchedule(r, principal(r), c.Name, r.PathValue("id"), action); err != nil {
		return h.fail(r, err)
	}
	h.flash(r, i18n.M("server.document.scheduleCancelled"))
	return web.Back()
}

// collectionURL and documentURL keep the list's search and sort, sent by
// the admin as the list query string, so the list pane stays as it was.
func (h *Handlers) collectionURL(r *web.Request, c *schema.Collection) string {
	return h.Path + "/collections/" + c.Name + listQuery(r)
}

func (h *Handlers) documentURL(r *web.Request, c *schema.Collection, id any) string {
	return fmt.Sprintf("%s/collections/%s/%v%s", h.Path, c.Name, id, listQuery(r))
}

func orEmpty(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

// linkedIDs returns the IDs a relation or relations value points at. A
// value read from an old version holds a JSON list; a localized one read
// in every locale (store.ByLocale), the IDs of each locale.
func linkedIDs(value any) []string {
	switch v := value.(type) {
	case store.ByLocale:
		var ids []string
		for _, code := range slices.Sorted(maps.Keys(v)) {
			for _, id := range linkedIDs(v[code]) {
				if !slices.Contains(ids, id) {
					ids = append(ids, id)
				}
			}
		}
		return ids
	case string:
		if v != "" {
			return []string{v}
		}
	case []string:
		return v
	case []any:
		ids := make([]string, 0, len(v))
		for _, item := range v {
			if id, ok := item.(string); ok {
				ids = append(ids, id)
			}
		}
		return ids
	}
	return nil
}

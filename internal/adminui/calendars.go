package adminui

import (
	"context"
	"net/http"
	"net/url"
	"strings"

	"go.laravel.com/inertia"
	"go.laravel.com/web"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/i18n"
	"github.com/panniercms/pannier/internal/calendar"
	"github.com/panniercms/pannier/internal/jsonbody"
	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/schema"
)

// Calendars is what the Calendar sync page and the timeline need of
// calendar sync (ADR 0050): *calendar.Service.
type Calendars interface {
	Offers(collection string) bool
	MayRead(ctx context.Context, p access.Principal, collection string) bool
	Overview(ctx context.Context, p access.Principal, collection string) (calendar.Overview, error)
	CreateFeed(ctx context.Context, p access.Principal, collection string, in calendar.FeedInput) (calendar.FeedRow, string, error)
	RotateFeed(ctx context.Context, p access.Principal, collection, id string) (string, error)
	RevokeFeed(ctx context.Context, p access.Principal, collection, id string) error
	AddImport(ctx context.Context, p access.Principal, collection string, in calendar.ImportInput) (calendar.ImportRow, error)
	UpdateImport(ctx context.Context, p access.Principal, collection, id string, in calendar.ImportInput) (calendar.ImportRow, error)
	RemoveImport(ctx context.Context, p access.Principal, collection, id string) error
	FetchNow(ctx context.Context, p access.Principal, collection, id string) (calendar.ImportRow, error)
}

// Calendar sync (ADR 0050, docs/calendar-sync.md) is a page of the
// collection with the timeline, at /collections/{collection}/calendar-sync,
// opened from the timeline's toolbar: the collection's feeds (one for the
// whole collection and one per lane, each with Make address, Rotate and
// Revoke) and each lane's imported calendars (Add, Fetch now, Remove, and
// Give its address for a seed's calendar made without one, ADR 0055).
// Reading needs read on @calendars and on the collection, every change
// update on @calendars; a lane's feed and calendars need that lane to be
// one the person may read. A new or rotated address is flashed once, like
// an API token, and never sent again.

// calendarAddressFlash holds a feed's new address for the next page only,
// in the page's flash rather than its props, so going back through the
// browser's history does not bring it back.
const calendarAddressFlash = "calendarAddress"

// blocksShown is how many blocked ranges the timeline shows at most; past
// it, it says the list is cut.
const blocksShown = 5000

func (h *Handlers) calendarCollection(r *web.Request) (*schema.Collection, bool) {
	c, ok := h.collection(r)
	if !ok || h.Calendars == nil || !h.Calendars.Offers(c.Name) {
		return nil, false
	}
	return c, true
}

func (h *Handlers) calendarSyncURL(c *schema.Collection) string {
	return h.Path + "/collections/" + url.PathEscape(c.Name) + "/calendar-sync"
}

// calendarSyncPage is the Calendar sync page.
func (h *Handlers) calendarSyncPage(r *web.Request) *web.Response {
	c, ok := h.calendarCollection(r)
	if !ok {
		return web.Abort(http.StatusNotFound)
	}
	p := principal(r)
	ov, err := h.Calendars.Overview(r, p, c.Name)
	if err != nil {
		return h.fail(r, err)
	}
	lb := h.labels(r)
	t := c.TimelineOf()
	target := h.Store.Registry().Collection(c.Field(t.Lanes).Target)
	// The lanes to offer, at most the timeline's limit of them or those a
	// search finds, and every lane with a feed or calendar besides, so
	// Rotate, Revoke, Fetch now and Remove stay within reach however many
	// lanes sort before it. Overview keeps only lanes p may read.
	search := strings.TrimSpace(r.URL.Query().Get("q"))
	var kept []map[string]any
	for _, f := range ov.Feeds {
		if f.Lane != "" {
			kept = append(kept, map[string]any{"lane": f.Lane})
		}
	}
	for _, im := range ov.Imports {
		kept = append(kept, map[string]any{"lane": im.Lane})
	}
	lanes, cut := h.lanesMatching(r, c, t, nil, kept, search)
	feeds := make([]map[string]any, 0, len(ov.Feeds))
	for _, f := range ov.Feeds {
		feeds = append(feeds, map[string]any{
			"id": f.ID, "lane": f.Lane, "readsAs": f.ReadsAs, "roleLabel": h.roleLabel(r, access.Role(f.ReadsAs)), "hint": f.Hint,
			"createdAt": f.CreatedAt, "rotatedAt": f.RotatedAt, "lastReadAt": f.LastReadAt,
		})
	}
	roles := make([]map[string]any, 0, len(ov.Roles))
	for _, role := range ov.Roles {
		roles = append(roles, map[string]any{"name": role.Name, "label": cmpOr(role.Label, string(role.Name))})
	}
	imported := make([]map[string]any, 0, len(ov.Imports))
	for _, im := range ov.Imports {
		imported = append(imported, importRow(im))
	}
	props := inertia.Props{
		"collection": map[string]any{
			"name": c.Name, "label": lb.plural(c), "singular": lb.singular(c),
			"laneLabel": lb.singular(target), "laneField": lb.text(c.FieldLabel(c.Field(t.Lanes))),
		},
		"lanes":       lanes,
		"lanesCut":    cut,
		"search":      search,
		"feedsOn":     c.CalendarFeedsOf() != nil,
		"importsOn":   c.ImportsCalendars(),
		"feeds":       feeds,
		"roles":       roles,
		"defaultRole": ov.DefaultRole,
		"imports":     imported,
		"can":         map[string]any{"update": h.decision(r, h.Store.Can(r, p, access.Update, access.Calendars))},
	}
	return inertia.Render("CalendarSync", props)
}

func importRow(im calendar.ImportRow) map[string]any {
	return map[string]any{
		"id": im.ID, "lane": im.Lane, "name": im.Name, "urlMasked": im.URLMasked, "hasAddress": im.HasAddress(),
		"fetchedAt": im.FetchedAt, "copiedAt": im.CopiedAt, "error": im.Error, "errorDetail": im.ErrorDetail,
		"events": im.Events, "recurring": im.Recurring, "skipped": im.Skipped, "unknownZone": im.UnknownZone,
		"failingSince": im.FailingSince,
	}
}

func (h *Handlers) storeCalendarFeed(r *web.Request) *web.Response {
	c, ok := h.calendarCollection(r)
	if !ok {
		return web.Abort(http.StatusNotFound)
	}
	in, err := jsonbody.Decode[calendar.FeedInput](r)
	if err != nil {
		return web.Abort(http.StatusBadRequest)
	}
	f, address, err := h.Calendars.CreateFeed(r, principal(r), c.Name, in)
	if err != nil {
		return h.fail(r, err)
	}
	inertia.Flash(r, calendarAddressFlash, map[string]any{"feed": f.ID, "url": address})
	h.flash(r, i18n.M("server.calendars.feedMade"))
	return web.Redirect(h.calendarSyncURL(c))
}

func (h *Handlers) rotateCalendarFeed(r *web.Request) *web.Response {
	c, ok := h.calendarCollection(r)
	if !ok {
		return web.Abort(http.StatusNotFound)
	}
	id := r.PathValue("id")
	address, err := h.Calendars.RotateFeed(r, principal(r), c.Name, id)
	if err != nil {
		return h.fail(r, err)
	}
	inertia.Flash(r, calendarAddressFlash, map[string]any{"feed": id, "url": address})
	h.flash(r, i18n.M("server.calendars.feedRotated"))
	return web.Redirect(h.calendarSyncURL(c))
}

func (h *Handlers) destroyCalendarFeed(r *web.Request) *web.Response {
	c, ok := h.calendarCollection(r)
	if !ok {
		return web.Abort(http.StatusNotFound)
	}
	if err := h.Calendars.RevokeFeed(r, principal(r), c.Name, r.PathValue("id")); err != nil {
		return h.fail(r, err)
	}
	h.flash(r, i18n.M("server.calendars.feedRevoked"))
	return web.Redirect(h.calendarSyncURL(c))
}

func (h *Handlers) storeCalendarImport(r *web.Request) *web.Response {
	c, ok := h.calendarCollection(r)
	if !ok {
		return web.Abort(http.StatusNotFound)
	}
	in, err := jsonbody.Decode[calendar.ImportInput](r)
	if err != nil {
		return web.Abort(http.StatusBadRequest)
	}
	im, err := h.Calendars.AddImport(r, principal(r), c.Name, in)
	if err != nil {
		return h.fail(r, err)
	}
	h.flashFetch(r, im, i18n.M("server.calendars.importAdded", "name", im.Name))
	return web.Redirect(h.calendarSyncURL(c))
}

// updateCalendarImport saves an imported calendar's name and address,
// then fetches it once.
func (h *Handlers) updateCalendarImport(r *web.Request) *web.Response {
	c, ok := h.calendarCollection(r)
	if !ok {
		return web.Abort(http.StatusNotFound)
	}
	in, err := jsonbody.Decode[calendar.ImportInput](r)
	if err != nil {
		return web.Abort(http.StatusBadRequest)
	}
	im, err := h.Calendars.UpdateImport(r, principal(r), c.Name, r.PathValue("id"), in)
	if err != nil {
		return h.fail(r, err)
	}
	h.flashFetch(r, im, i18n.M("server.calendars.importUpdated", "name", im.Name))
	return web.Redirect(h.calendarSyncURL(c))
}

func (h *Handlers) fetchCalendarImport(r *web.Request) *web.Response {
	c, ok := h.calendarCollection(r)
	if !ok {
		return web.Abort(http.StatusNotFound)
	}
	im, err := h.Calendars.FetchNow(r, principal(r), c.Name, r.PathValue("id"))
	if err != nil {
		return h.fail(r, err)
	}
	h.flashFetch(r, im, i18n.M("server.calendars.fetched", "name", im.Name, "count", im.Events))
	return web.Redirect(h.calendarSyncURL(c))
}

// flashFetch says how a fetch went: ok, or that it failed and the last
// good copy is kept.
func (h *Handlers) flashFetch(r *web.Request, im calendar.ImportRow, ok i18n.Message) {
	if im.Error != nil {
		h.flashError(r, h.text(r, i18n.M("server.calendars.fetchFailed", "name", im.Name)))
		return
	}
	h.flash(r, ok)
}

func (h *Handlers) destroyCalendarImport(r *web.Request) *web.Response {
	c, ok := h.calendarCollection(r)
	if !ok {
		return web.Abort(http.StatusNotFound)
	}
	if err := h.Calendars.RemoveImport(r, principal(r), c.Name, r.PathValue("id")); err != nil {
		return h.fail(r, err)
	}
	h.flash(r, i18n.M("server.calendars.importRemoved"))
	return web.Redirect(h.calendarSyncURL(c))
}

// timelineBlocks adds the timeline's blocked ranges, in the lanes it
// shows, and the link to Calendar sync for whoever may open it.
func (h *Handlers) timelineBlocks(r *web.Request, c *schema.Collection, from, to string, lanes []map[string]any, out map[string]any) {
	if h.Calendars == nil || !h.Calendars.Offers(c.Name) {
		return
	}
	if h.Calendars.MayRead(r, principal(r), c.Name) {
		out["calendarSync"] = h.calendarSyncURL(c)
	}
	if !c.ImportsCalendars() {
		return
	}
	ids := make([]string, 0, len(lanes))
	for _, l := range lanes {
		if id, ok := l["id"].(string); ok && id != "" && l["title"] != nil {
			ids = append(ids, id)
		}
	}
	blocks := []store.Block{}
	if len(ids) > 0 {
		found, err := store.Blocks(r, c.Name, ids, from, to)
		if err != nil {
			// Shown as unknown rather than free.
			out["blocksFailed"] = true
		}
		blocks = append(blocks, found...)
	}
	if len(blocks) > blocksShown {
		blocks = blocks[:blocksShown]
		out["blocksTruncated"] = true
	}
	out["blocks"] = blocks
}

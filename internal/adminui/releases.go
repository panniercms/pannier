package adminui

import (
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/inertia"
	"go.laravel.com/validation"
	"go.laravel.com/web"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/i18n"
	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/schema"

	"github.com/panniercms/pannier/internal/jsonbody"
)

// Releases (ADR 0031, section 3): the Releases tool lists them and makes
// new ones; a release's page lists its documents with what changed, its
// conflicts and blockers, and publishes, schedules and reverts it; the
// editor adds a document to a release ("Add to release…") and lists the
// releases that hold it.

// releasesPage lists the releases.
func (h *Handlers) releasesPage(r *web.Request) *web.Response {
	if err := h.guard(r, access.Read, access.Releases); err != nil {
		return h.fail(r, err)
	}
	p := principal(r)
	list, err := h.Store.Releases(r, p, store.ReleasesQuery{})
	if err != nil {
		return h.fail(r, err)
	}
	items := make([]map[string]any, 0, len(list))
	for _, rel := range list {
		items = append(items, h.releaseSummary(r, rel))
	}
	return inertia.Render("Releases", inertia.Props{
		"releases": items,
		"can":      map[string]any{"create": h.decision(r, h.Store.Can(r, p, access.Create, access.Releases))},
	})
}

// releaseSummary is a release as the admin lists it.
func (h *Handlers) releaseSummary(r *web.Request, rel store.Release) map[string]any {
	out := map[string]any{
		"id": rel.ID, "title": rel.Title, "description": rel.Description, "status": rel.Status,
		"revision": rel.Revision, "publishAt": rel.PublishAt, "publishedAt": rel.PublishedAt,
		"items": rel.Items, "createdBy": rel.CreatedBy, "createdAt": rel.CreatedAt, "updatedAt": rel.UpdatedAt,
		"error": "", "url": h.Path + "/releases/" + url.PathEscape(rel.ID),
	}
	if !rel.Text.IsZero() {
		out["error"] = h.text(r, rel.Text)
	} else if rel.Error != "" {
		out["error"] = rel.Error
	}
	return out
}

// releasePage shows one release: its documents, each with what is true of
// its record now and links to its versions, its blockers and warnings, and
// what the reader may do.
func (h *Handlers) releasePage(r *web.Request) *web.Response {
	if err := h.guard(r, access.Read, access.Releases); err != nil {
		return h.fail(r, err)
	}
	p := principal(r)
	d, err := h.Store.Release(r, p, r.PathValue("id"))
	if err != nil {
		return h.fail(r, err)
	}
	lb := h.labels(r)
	items := make([]map[string]any, 0, len(d.Items))
	collections := map[string]bool{}
	for _, it := range d.Items {
		collections[it.Collection] = true
		c := h.Store.Registry().Collection(it.Collection)
		label := it.Collection
		if c != nil {
			label = lb.singular(c)
		}
		base := h.Path + "/collections/" + url.PathEscape(it.Collection) + "/" + url.PathEscape(it.RecordID)
		item := map[string]any{
			"collection": it.Collection, "collectionLabel": label, "id": it.RecordID, "key": it.Collection + "/" + it.RecordID,
			"title": it.Title, "action": it.Action, "version": it.Version, "base": it.Base, "previous": it.Previous,
			"latest": it.Latest, "live": it.Live, "missing": it.Missing, "changedSinceAdded": it.ChangedSinceAdded,
			"conflict": it.Conflict, "changedSincePublished": it.ChangedSincePublished,
			"addedBy": it.AddedBy, "addedAt": it.AddedAt, "url": base,
		}
		if it.Action == store.ReleasePublish && it.Version > 0 {
			// The version view shows the pinned version's diff with the one
			// before it.
			item["versionUrl"] = base + "/versions/" + url.PathEscape(itoa(it.Version))
		}
		items = append(items, item)
	}
	problems := func(list []store.ReleaseProblem) []map[string]any {
		out := make([]map[string]any, 0, len(list))
		for _, pr := range list {
			text := pr.Message
			if !pr.Text.IsZero() {
				text = h.text(r, pr.Text)
			}
			entry := map[string]any{"item": pr.Item, "code": pr.Code, "text": text}
			if pr.Linked != nil {
				entry["linked"] = map[string]any{
					"collection": pr.Linked.Collection, "id": pr.Linked.ID, "title": pr.Linked.Title,
				}
			}
			out = append(out, entry)
		}
		return out
	}
	// Publishing, scheduling and reverting need publish on every
	// collection in it.
	publish := h.Store.Can(r, p, access.Update, access.Releases)
	for name := range collections {
		if !publish.Allowed {
			break
		}
		if d, _, err := h.Store.Reach(r, p, access.Publish, name); err == nil && !d.Allowed {
			publish = d
		}
	}
	return inertia.Render("Release", inertia.Props{
		"release":  h.releaseSummary(r, d.Release),
		"items":    items,
		"hidden":   d.Hidden,
		"blockers": problems(d.Blockers),
		"warnings": problems(d.Warnings),
		// The site through the release (ADR 0032): the admin's preview of
		// the first document, when its collection has a template.
		"previewUrl": h.releasePreviewURL(r, d),
		"can": map[string]any{
			"update":  h.decision(r, h.Store.Can(r, p, access.Update, access.Releases)),
			"delete":  h.decision(r, h.Store.Can(r, p, access.Delete, access.Releases)),
			"publish": h.decision(r, publish),
		},
	})
}

func itoa(n int64) string { return strconv.FormatInt(n, 10) }

// releasePreviewURL is the address on the site of the first document the
// release publishes, read through the release, with ?release= so the
// site's pages show the release laid over what is published (ADR 0032's
// draft view); nil when the site renders none of its documents.
func (h *Handlers) releasePreviewURL(r *web.Request, d store.ReleaseDetail) any {
	for _, it := range d.Items {
		c := h.Store.Registry().Collection(it.Collection)
		if c == nil || it.Action != store.ReleasePublish || it.Missing || !h.Routed[c.Name] {
			continue
		}
		rec, err := h.Store.Get(r, principal(r), c.Name, it.RecordID, store.ReadOptions{Fields: []string{schema.URLKey}, Release: d.ID})
		if err != nil {
			continue
		}
		link, _ := rec[schema.URLKey].(string)
		if link == "" {
			continue
		}
		sep := "?"
		if strings.Contains(link, "?") {
			sep = "&"
		}
		return link + sep + "release=" + url.QueryEscape(d.ID)
	}
	return nil
}

// releaseInput is a release's title and description.
type releaseInput struct {
	Title       string `json:"title"`
	Description string `json:"description"`
	Revision    int64  `json:"_revision"`
}

func (h *Handlers) storeRelease(r *web.Request) *web.Response {
	in, err := jsonbody.Decode[releaseInput](r)
	if err != nil {
		return web.Abort(http.StatusBadRequest)
	}
	rel, err := h.Store.CreateRelease(r, principal(r), store.ReleaseInput{Title: in.Title, Description: in.Description})
	if err != nil {
		return h.fail(r, err)
	}
	h.flash(r, i18n.M("server.releases.created", "title", rel.Title))
	return web.Redirect(h.Path + "/releases/" + url.PathEscape(rel.ID))
}

func (h *Handlers) updateRelease(r *web.Request) *web.Response {
	in, err := jsonbody.Decode[releaseInput](r)
	if err != nil {
		return web.Abort(http.StatusBadRequest)
	}
	rel, err := h.Store.UpdateRelease(r, principal(r), r.PathValue("id"), store.ReleaseInput{Title: in.Title, Description: in.Description, Revision: in.Revision})
	if err != nil {
		return h.fail(r, err)
	}
	h.flash(r, i18n.M("server.releases.saved", "title", rel.Title))
	return web.Back()
}

func (h *Handlers) destroyRelease(r *web.Request) *web.Response {
	if err := h.Store.DeleteRelease(r, principal(r), r.PathValue("id")); err != nil {
		return h.fail(r, err)
	}
	h.flash(r, i18n.M("server.releases.deleted"))
	return web.Redirect(h.Path + "/releases")
}

// releaseItemInput adds a document to a release, from the editor.
type releaseItemInput struct {
	Collection string `json:"collection"`
	ID         string `json:"id"`
	Action     string `json:"action"`
	Version    int64  `json:"_version"`
	Revision   int64  `json:"_revision"`
}

func (h *Handlers) storeReleaseItem(r *web.Request) *web.Response {
	in, err := jsonbody.Decode[releaseItemInput](r)
	if err != nil {
		return web.Abort(http.StatusBadRequest)
	}
	d, err := h.Store.AddToRelease(r, principal(r), r.PathValue("id"), store.ReleaseItemInput{
		Collection: in.Collection, ID: in.ID, Action: store.ReleaseAction(in.Action), Expect: in.Version, Revision: in.Revision,
	})
	if err != nil {
		return h.fail(r, err)
	}
	h.flash(r, i18n.M("server.releases.added", "title", d.Title))
	return web.Back()
}

// releaseResolveInput updates a document of a release.
type releaseResolveInput struct {
	Resolve  string `json:"resolve"`
	Revision int64  `json:"_revision"`
}

func (h *Handlers) updateReleaseItem(r *web.Request) *web.Response {
	in, err := jsonbody.Decode[releaseResolveInput](r)
	if err != nil {
		return web.Abort(http.StatusBadRequest)
	}
	if _, err := h.Store.UpdateReleaseItem(r, principal(r), r.PathValue("id"), r.PathValue("collection"), r.PathValue("record"),
		store.ReleaseResolve(in.Resolve), in.Revision); err != nil {
		return h.fail(r, err)
	}
	if store.ReleaseResolve(in.Resolve) == store.ResolveKeep {
		h.flash(r, i18n.M("server.releases.kept"))
	} else {
		h.flash(r, i18n.M("server.releases.updated"))
	}
	return web.Back()
}

func (h *Handlers) destroyReleaseItem(r *web.Request) *web.Response {
	d, err := h.Store.RemoveFromRelease(r, principal(r), r.PathValue("id"), r.PathValue("collection"), r.PathValue("record"), 0)
	if err != nil {
		return h.fail(r, err)
	}
	h.flash(r, i18n.M("server.releases.removed", "title", d.Title))
	return web.Back()
}

// releaseRevisionInput carries the revision the reader saw, and for a
// schedule its time, for a revert the documents chosen.
type releaseRevisionInput struct {
	Revision  int64    `json:"_revision"`
	PublishAt string   `json:"publish_at"`
	Include   []string `json:"include"`
}

func (h *Handlers) publishReleaseNow(r *web.Request) *web.Response {
	in, err := jsonbody.Decode[releaseRevisionInput](r)
	if err != nil {
		return web.Abort(http.StatusBadRequest)
	}
	d, err := h.Store.PublishRelease(r, principal(r), r.PathValue("id"), in.Revision)
	if err != nil {
		return h.failRelease(r, err)
	}
	h.flash(r, i18n.M("server.releases.published", "title", d.Title, "count", len(d.Items)))
	return web.Back()
}

func (h *Handlers) scheduleReleaseAt(r *web.Request) *web.Response {
	in, err := jsonbody.Decode[releaseRevisionInput](r)
	if err != nil {
		return web.Abort(http.StatusBadRequest)
	}
	at, err := time.Parse(time.RFC3339, in.PublishAt)
	if err != nil {
		var errs validation.Errors
		errs.Add("publish_at", h.text(r, i18n.M("server.schedule.publishPast")))
		return web.InvalidErrors(errs)
	}
	d, err := h.Store.ScheduleRelease(r, principal(r), r.PathValue("id"), at, in.Revision)
	if err != nil {
		return h.failRelease(r, err)
	}
	h.flash(r, i18n.M("server.releases.scheduled", "title", d.Title))
	return web.Back()
}

func (h *Handlers) unscheduleRelease(r *web.Request) *web.Response {
	d, err := h.Store.UnscheduleRelease(r, principal(r), r.PathValue("id"))
	if err != nil {
		return h.fail(r, err)
	}
	h.flash(r, i18n.M("server.releases.unscheduled", "title", d.Title))
	return web.Back()
}

func (h *Handlers) revertReleaseNow(r *web.Request) *web.Response {
	in, err := jsonbody.Decode[releaseRevisionInput](r)
	if err != nil {
		return web.Abort(http.StatusBadRequest)
	}
	res, err := h.Store.RevertRelease(r, principal(r), r.PathValue("id"), in.Revision, in.Include)
	if err != nil {
		return h.fail(r, err)
	}
	if len(res.Skipped) > 0 {
		h.flash(r, i18n.M("server.releases.revertedSkipped", "title", res.Release.Title, "count", len(res.Skipped)))
	} else {
		h.flash(r, i18n.M("server.releases.reverted", "title", res.Release.Title))
	}
	return web.Back()
}

// failRelease is fail, with a release's blockers told as one message.
func (h *Handlers) failRelease(r *web.Request, err error) *web.Response {
	var blocked *store.ReleaseBlockedError
	if errors.As(err, &blocked) {
		sentences := i18n.Sentences{}
		for _, pr := range blocked.Problems {
			if pr.Text.IsZero() {
				sentences = append(sentences, i18n.M("server.schedule.failed.asWritten", "reason", pr.Message))
			} else {
				sentences = append(sentences, pr.Text)
			}
		}
		h.flashError(r, h.text(r, i18n.M("server.releases.failed", "problems", sentences)))
		return web.Back()
	}
	return h.fail(r, err)
}

// documentReleases is what the editor shows of releases for a document:
// the releases that hold it, and the open ones it may be added to, or nil
// when the reader may not read releases.
func (h *Handlers) documentReleases(r *web.Request, c *schema.Collection, id string) (map[string]any, error) {
	p := principal(r)
	if !c.Drafts || !h.Store.Can(r, p, access.Read, access.Releases).Allowed {
		return nil, nil
	}
	holding, err := h.Store.ReleasesOf(r, p, c.Name, id)
	if err != nil {
		return nil, err
	}
	in := make([]map[string]any, 0, len(holding))
	held := map[string]bool{}
	for _, d := range holding {
		held[d.ID] = true
		entry := h.releaseSummary(r, d.Release)
		if len(d.Items) == 1 {
			it := d.Items[0]
			entry["action"], entry["version"] = it.Action, it.Version
			entry["changedSinceAdded"], entry["conflict"] = it.ChangedSinceAdded, it.Conflict
		}
		in = append(in, entry)
	}
	open, err := h.Store.Releases(r, p, store.ReleasesQuery{Status: []store.ReleaseStatus{store.ReleaseOpen, store.ReleaseReverted}})
	if err != nil {
		return nil, err
	}
	candidates := []map[string]any{}
	for _, rel := range open {
		if !held[rel.ID] {
			candidates = append(candidates, map[string]any{"id": rel.ID, "title": rel.Title, "revision": rel.Revision})
		}
	}
	return map[string]any{
		"in": in, "open": candidates,
		"can": map[string]any{"add": h.decision(r, h.Store.Can(r, p, access.Update, access.Releases))},
	}, nil
}

// hasDrafts reports whether some collection has drafts: only those can be
// in releases.
func (h *Handlers) hasDrafts() bool {
	for _, c := range h.Store.Registry().Collections() {
		if c.Drafts {
			return true
		}
	}
	return false
}

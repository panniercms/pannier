package api

import (
	"net/http"
	"strconv"
	"time"

	"go.laravel.com/routing"
	"go.laravel.com/validation"
	"go.laravel.com/web"

	"github.com/panniercms/pannier/internal/store"
)

// Releases (ADR 0031, section 3). Reading needs read on access.Releases;
// creating create, deleting delete; changing a release and its documents
// update, and adding a document preview on its collection. Publishing,
// scheduling and reverting also need publish on every collection the
// release touches. Reading the site through a release is ?release=<id> on
// any read of records.
//
//	GET    /releases                                   every release (?status=open,scheduled)
//	POST   /releases                                   {"title": "…", "description": "…"}
//	GET    /releases/{id}                              a release, its documents, blockers and warnings
//	PATCH  /releases/{id}                              {"title": "…", "description": "…", "_revision": 3}
//	DELETE /releases/{id}
//	POST   /releases/{id}/items                        {"collection": "articles", "id": "…", "action": "publish", "_version": 4, "_revision": 3}
//	PATCH  /releases/{id}/items/{collection}/{record}  {"resolve": "latest" | "keep", "_revision": 3}
//	DELETE /releases/{id}/items/{collection}/{record}  ?_revision=3
//	POST   /releases/{id}/publish                      {"_revision": 3}
//	POST   /releases/{id}/schedule                     {"publish_at": "2027-01-01T09:00:00Z", "_revision": 3}
//	DELETE /releases/{id}/schedule
//	POST   /releases/{id}/revert                       {"_revision": 5, "include": ["articles/…"]}
func (h Handlers) releaseRoutes(authed *routing.Router) {
	authed.Get("/releases", h.releases).Name("releases")
	authed.Post("/releases", h.createRelease).Name("releases.create")
	authed.Get("/releases/{id}", h.release).Name("releases.show")
	authed.Patch("/releases/{id}", h.updateRelease).Name("releases.update")
	authed.Delete("/releases/{id}", h.deleteRelease).Name("releases.delete")
	authed.Post("/releases/{id}/items", h.addReleaseItem).Name("releases.items.create")
	authed.Patch("/releases/{id}/items/{collection}/{record}", h.updateReleaseItem).Name("releases.items.update")
	authed.Delete("/releases/{id}/items/{collection}/{record}", h.removeReleaseItem).Name("releases.items.delete")
	authed.Post("/releases/{id}/publish", h.publishRelease).Name("releases.publish")
	authed.Put("/releases/{id}/schedule", h.scheduleRelease).Name("releases.schedule")
	authed.Post("/releases/{id}/schedule", h.scheduleRelease).Name("releases.schedule.post") // its method until 0.7; goes in 0.8
	authed.Delete("/releases/{id}/schedule", h.unscheduleRelease).Name("releases.unschedule")
	authed.Post("/releases/{id}/revert", h.revertRelease).Name("releases.revert")
}

func (h Handlers) releases(r *web.Request) *web.Response {
	var q store.ReleasesQuery
	for _, st := range splitList(r.URL.Query()["status"]) {
		switch store.ReleaseStatus(st) {
		case store.ReleaseOpen, store.ReleaseScheduled, store.ReleasePublished, store.ReleaseReverted:
			q.Status = append(q.Status, store.ReleaseStatus(st))
		default:
			return web.Invalid("status", "The status parameter takes open, scheduled, published and reverted, separated by commas.")
		}
	}
	list, err := h.Store.Releases(r, principal(r), q)
	if err != nil {
		return Fail(err)
	}
	return web.JSON(map[string]any{"data": list})
}

func (h Handlers) release(r *web.Request) *web.Response {
	d, err := h.Store.Release(r, principal(r), r.PathValue("id"))
	if err != nil {
		return Fail(err)
	}
	return web.JSON(map[string]any{"data": d})
}

// releaseBody reads a request body whose keys must be among allowed.
func releaseBody(r *web.Request, allowed ...string) (map[string]any, validation.Errors, *web.Response) {
	input, ok := readBody(r)
	if !ok {
		return nil, nil, message(http.StatusBadRequest, "The request body must be a JSON object.")
	}
	var errs validation.Errors
	for key := range input {
		known := false
		for _, a := range allowed {
			known = known || a == key
		}
		if !known {
			errs.Add(key, "This request takes "+joinWords(allowed)+" only.")
		}
	}
	return input, errs, nil
}

func joinWords(words []string) string {
	out := ""
	for i, w := range words {
		switch {
		case i == 0:
		case i == len(words)-1:
			out += " and "
		default:
			out += ", "
		}
		out += w
	}
	return out
}

// textField reads an optional text field.
func textField(input map[string]any, key string, errs *validation.Errors) string {
	raw, ok := input[key]
	if !ok || raw == nil {
		return ""
	}
	s, isText := raw.(string)
	if !isText {
		errs.Add(key, "The "+key+" field must be text.")
	}
	return s
}

// revisionField reads _revision, the release's revision the caller saw.
func revisionField(input map[string]any, errs *validation.Errors) int64 {
	raw, ok := input["_revision"]
	if !ok || raw == nil {
		return 0
	}
	n, isNumber := raw.(float64)
	if !isNumber || n < 1 || n != float64(int64(n)) {
		errs.Add("_revision", "The _revision field must be the release's revision, a whole number.")
		return 0
	}
	return int64(n)
}

func (h Handlers) releaseInput(r *web.Request) (store.ReleaseInput, *web.Response) {
	input, errs, res := releaseBody(r, "title", "description", "_revision")
	if res != nil {
		return store.ReleaseInput{}, res
	}
	in := store.ReleaseInput{
		Title: textField(input, "title", &errs), Description: textField(input, "description", &errs),
		Revision: revisionField(input, &errs),
	}
	if len(errs) > 0 {
		return in, web.InvalidErrors(errs)
	}
	return in, nil
}

func (h Handlers) createRelease(r *web.Request) *web.Response {
	in, res := h.releaseInput(r)
	if res != nil {
		return res
	}
	rel, err := h.Store.CreateRelease(r, principal(r), in)
	if err != nil {
		return Fail(err)
	}
	return web.JSON(map[string]any{"data": rel}).WithStatus(http.StatusCreated)
}

func (h Handlers) updateRelease(r *web.Request) *web.Response {
	in, res := h.releaseInput(r)
	if res != nil {
		return res
	}
	rel, err := h.Store.UpdateRelease(r, principal(r), r.PathValue("id"), in)
	if err != nil {
		return Fail(err)
	}
	return web.JSON(map[string]any{"data": rel})
}

func (h Handlers) deleteRelease(r *web.Request) *web.Response {
	if err := h.Store.DeleteRelease(r, principal(r), r.PathValue("id")); err != nil {
		return Fail(err)
	}
	return web.NoContent()
}

func (h Handlers) addReleaseItem(r *web.Request) *web.Response {
	input, errs, res := releaseBody(r, "collection", "id", "action", "_version", "_revision")
	if res != nil {
		return res
	}
	expect, more := expectedVersion(input)
	errs = append(errs, more...)
	in := store.ReleaseItemInput{
		Collection: textField(input, "collection", &errs), ID: textField(input, "id", &errs),
		Action: store.ReleaseAction(textField(input, "action", &errs)), Expect: expect,
		Revision: revisionField(input, &errs),
	}
	if in.Collection == "" {
		errs.Add("collection", "Name the collection of the document to add.")
	}
	if in.ID == "" {
		errs.Add("id", "Give the ID of the document to add.")
	}
	if len(errs) > 0 {
		return web.InvalidErrors(errs)
	}
	d, err := h.Store.AddToRelease(r, principal(r), r.PathValue("id"), in)
	if err != nil {
		return Fail(err)
	}
	return web.JSON(map[string]any{"data": d})
}

func (h Handlers) updateReleaseItem(r *web.Request) *web.Response {
	input, errs, res := releaseBody(r, "resolve", "_revision")
	if res != nil {
		return res
	}
	how := store.ReleaseResolve(textField(input, "resolve", &errs))
	revision := revisionField(input, &errs)
	if len(errs) > 0 {
		return web.InvalidErrors(errs)
	}
	d, err := h.Store.UpdateReleaseItem(r, principal(r), r.PathValue("id"), r.PathValue("collection"), r.PathValue("record"), how, revision)
	if err != nil {
		return Fail(err)
	}
	return web.JSON(map[string]any{"data": d})
}

func (h Handlers) removeReleaseItem(r *web.Request) *web.Response {
	var revision int64
	if raw := r.URL.Query().Get("_revision"); raw != "" {
		n, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || n < 1 {
			return web.Invalid("_revision", "The _revision parameter must be the release's revision, a whole number.")
		}
		revision = n
	}
	d, err := h.Store.RemoveFromRelease(r, principal(r), r.PathValue("id"), r.PathValue("collection"), r.PathValue("record"), revision)
	if err != nil {
		return Fail(err)
	}
	return web.JSON(map[string]any{"data": d})
}

func (h Handlers) publishRelease(r *web.Request) *web.Response {
	input, errs, res := releaseBody(r, "_revision")
	if res != nil {
		return res
	}
	revision := revisionField(input, &errs)
	if len(errs) > 0 {
		return web.InvalidErrors(errs)
	}
	d, err := h.Store.PublishRelease(r, principal(r), r.PathValue("id"), revision)
	if err != nil {
		return Fail(err)
	}
	return web.JSON(map[string]any{"data": d})
}

func (h Handlers) scheduleRelease(r *web.Request) *web.Response {
	input, errs, res := releaseBody(r, "publish_at", "_revision")
	if res != nil {
		return res
	}
	revision := revisionField(input, &errs)
	raw := textField(input, "publish_at", &errs)
	at, err := time.Parse(time.RFC3339, raw)
	if err != nil {
		errs.Add("publish_at", "The publish_at field must be a time in RFC 3339, such as 2027-01-01T09:00:00Z.")
	}
	if len(errs) > 0 {
		return web.InvalidErrors(errs)
	}
	d, err := h.Store.ScheduleRelease(r, principal(r), r.PathValue("id"), at, revision)
	if err != nil {
		return Fail(err)
	}
	return web.JSON(map[string]any{"data": d})
}

func (h Handlers) unscheduleRelease(r *web.Request) *web.Response {
	d, err := h.Store.UnscheduleRelease(r, principal(r), r.PathValue("id"))
	if err != nil {
		return Fail(err)
	}
	return web.JSON(map[string]any{"data": d})
}

func (h Handlers) revertRelease(r *web.Request) *web.Response {
	input, errs, res := releaseBody(r, "_revision", "include")
	if res != nil {
		return res
	}
	revision := revisionField(input, &errs)
	var include []string
	if raw, ok := input["include"]; ok && raw != nil {
		list, isList := raw.([]any)
		if !isList {
			errs.Add("include", "The include field must be a list of documents, each as collection/id.")
		}
		for _, v := range list {
			s, isText := v.(string)
			if !isText {
				errs.Add("include", "The include field must be a list of documents, each as collection/id.")
				break
			}
			include = append(include, s)
		}
	}
	if len(errs) > 0 {
		return web.InvalidErrors(errs)
	}
	res2, err := h.Store.RevertRelease(r, principal(r), r.PathValue("id"), revision, include)
	if err != nil {
		return Fail(err)
	}
	return web.JSON(map[string]any{"data": res2.Release, "skipped": res2.Skipped})
}

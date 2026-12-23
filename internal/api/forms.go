package api

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"time"

	"go.laravel.com/routing"
	"go.laravel.com/web"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/internal/store"

	"github.com/panniercms/pannier/internal/jsonbody"
)

// Forms answers the forms' public endpoints (ADR 0034), which the root
// package serves: a published form's definition, and a visitor's
// submission.
type Forms interface {
	// Definition answers GET /forms/{form}/definition.
	Definition(r *web.Request, key string) *web.Response
	// Submit answers POST /forms/{form}/submissions, as p: a guest or a
	// token.
	Submit(r *web.Request, p access.Principal, key string) *web.Response
	// Limits are the submit route's limits: the most any form may take,
	// lowered for each form before the body is read.
	Limits() web.Limits
	// BeforeBody runs on the submit route before its body is read, as p:
	// the rate limits, then the body itself. It returns the response that
	// ends the request, or nil to go on.
	BeforeBody(r *web.Request, p access.Principal) *web.Response
	// DownloadFile answers a download of a file a visitor sent with a
	// submission, for p, who needs read on its form's submissions.
	DownloadFile(r *web.Request, p access.Principal, submissionID, fileID string) (*web.Response, error)
	// FormID finds a form's ID by its ID or slug, published or not.
	FormID(ctx context.Context, key string) (string, error)
}

// formRoutes registers the forms' endpoints: the definition and submit are
// public for a published form, whatever the Public role says; reading and
// changing submissions needs a token with @submissions.
func (h Handlers) formRoutes(v1, read, authed *routing.Router) {
	if h.Forms == nil {
		return
	}
	read.Get("/forms/{form}/definition", func(r *web.Request) *web.Response {
		return h.Forms.Definition(r, r.PathValue("form"))
	}).Name("forms.definition")
	// No caching middleware: a submission is never cached. The submit
	// ignores any session cookie: it acts as the token or a guest only.
	v1.Middleware(optionalToken{}, guestLimit{perMinute: h.PublicRateLimit}, tokenLimit{perMinute: h.TokenRateLimit}, beforeSubmitBody{h.Forms}).
		Post("/forms/{form}/submissions", func(r *web.Request) *web.Response {
			return h.Forms.Submit(r, principal(r), r.PathValue("form"))
		}).Name("forms.submit").Limits(h.Forms.Limits())

	authed.Get("/forms/{form}/submissions", h.listSubmissions).Name("submissions.list")
	authed.Get("/submissions/{id}", h.showSubmission).Name("submissions.show")
	authed.Patch("/submissions/{id}", h.updateSubmission).Name("submissions.update")
	authed.Delete("/submissions/{id}", h.destroySubmission).Name("submissions.delete")
	authed.Get("/submissions/{id}/files/{file}", h.downloadSubmissionFile).Name("submissions.files.download")
}

// beforeSubmitBody runs Forms.BeforeBody once the token is known and
// before the body is read, so a visitor over the rate limits never has a
// byte of a file written.
type beforeSubmitBody struct{ forms Forms }

func (m beforeSubmitBody) Handle(r *web.Request, next web.Next) *web.Response {
	if res := m.forms.BeforeBody(r, principal(r)); res != nil {
		return res
	}
	return next(r)
}

// downloadSubmissionFile answers GET /submissions/{id}/files/{file}.
func (h Handlers) downloadSubmissionFile(r *web.Request) *web.Response {
	res, err := h.Forms.DownloadFile(r, principal(r), r.PathValue("id"), r.PathValue("file"))
	if errors.Is(err, store.ErrSubmissionFileMissing) {
		return web.Fail(&web.Error{Status: http.StatusNotFound, Message: "This file is not kept: the spam trap caught its submission, or a restore left it out.", Err: err})
	}
	if err != nil {
		return web.Fail(err)
	}
	return res
}

// listSubmissions answers GET /forms/{form}/submissions?status=&since=
// &until=&search=&limit=&offset=, newest first.
func (h Handlers) listSubmissions(r *web.Request) *web.Response {
	p := principal(r)
	id, err := h.Forms.FormID(r, r.PathValue("form"))
	if err != nil {
		return web.Fail(err)
	}
	q := r.URL.Query()
	query := store.SubmissionQuery{Form: id, Search: q.Get("search"), Limit: 25}
	if s := q.Get("status"); s != "" {
		query.Status = []string{s}
	}
	if n, err := strconv.Atoi(q.Get("limit")); err == nil && n > 0 {
		query.Limit = min(n, 100)
	}
	if n, err := strconv.Atoi(q.Get("offset")); err == nil && n > 0 {
		query.Offset = n
	}
	for key, dst := range map[string]*time.Time{"since": &query.Since, "until": &query.Until} {
		if v := q.Get(key); v != "" {
			t, err := time.Parse(time.RFC3339, v)
			if err != nil {
				return web.Invalid(key, "Give a time such as 2026-12-09T10:00:00Z.")
			}
			*dst = t
		}
	}
	page, err := h.Store.Submissions(r, p, query)
	if err != nil {
		return web.Fail(err)
	}
	if err := h.Store.RecordSubmissionRead(r, p, store.AuditSubmissionListed, id, ""); err != nil {
		return web.Fail(err)
	}
	return web.JSON(page)
}

func (h Handlers) showSubmission(r *web.Request) *web.Response {
	p := principal(r)
	sub, err := h.Store.GetSubmission(r, p, r.PathValue("id"))
	if err != nil {
		return web.Fail(err)
	}
	if err := h.Store.RecordSubmissionRead(r, p, store.AuditSubmissionViewed, sub.FormID, sub.ID); err != nil {
		return web.Fail(err)
	}
	return web.JSON(sub)
}

// updateSubmission answers PATCH /submissions/{id} with {"status": "done"}.
func (h Handlers) updateSubmission(r *web.Request) *web.Response {
	p := principal(r)
	input, err := jsonbody.Decode[struct {
		Status string `json:"status"`
	}](r)
	if err != nil {
		return web.Fail(err)
	}
	sub, err := h.Store.GetSubmission(r, p, r.PathValue("id"))
	if err != nil {
		return web.Fail(err)
	}
	if _, err := h.Store.SetSubmissionStatus(r, p, store.SubmissionChange{Form: sub.FormID, IDs: []string{sub.ID}, Status: input.Status}); err != nil {
		return web.Fail(err)
	}
	sub, err = h.Store.GetSubmission(r, p, sub.ID)
	if err != nil {
		return web.Fail(err)
	}
	return web.JSON(sub)
}

func (h Handlers) destroySubmission(r *web.Request) *web.Response {
	p := principal(r)
	sub, err := h.Store.GetSubmission(r, p, r.PathValue("id"))
	if err != nil {
		return web.Fail(err)
	}
	if _, err := h.Store.DeleteSubmissions(r, p, store.SubmissionChange{Form: sub.FormID, IDs: []string{sub.ID}}); err != nil {
		return web.Fail(err)
	}
	return web.NoContent().WithStatus(http.StatusNoContent)
}

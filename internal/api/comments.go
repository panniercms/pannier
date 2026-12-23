package api

import (
	"net/http"

	"go.laravel.com/routing"
	"go.laravel.com/validation"
	"go.laravel.com/web"

	"github.com/panniercms/pannier/internal/store"
)

// Comments (ADR 0031, phase 3a): threads on a record, each optionally
// about one of its fields. They need a token whose role may read the
// record's working copies and history (preview on a collection with
// drafts, read on any other).
//
//	GET    /{collection}/{id}/comments                  ?status=open|resolved
//	POST   /{collection}/{id}/comments                  a new thread, or a reply with thread_id
//	PATCH  /{collection}/{id}/comments/{comment}        your own comment's text
//	DELETE /{collection}/{id}/comments/{comment}        a thread's first comment deletes the thread
//	POST   /{collection}/{id}/comments/{thread}/resolve
//	POST   /{collection}/{id}/comments/{thread}/reopen
func (h Handlers) commentRoutes(authed *routing.Router) {
	authed.Get("/{collection}/{id}/comments", h.threads).Name("comments")
	authed.Post("/{collection}/{id}/comments", h.comment).Name("comments.create")
	authed.Patch("/{collection}/{id}/comments/{comment}", h.editComment).Name("comments.update")
	authed.Delete("/{collection}/{id}/comments/{comment}", h.deleteComment).Name("comments.delete")
	authed.Post("/{collection}/{id}/comments/{thread}/resolve", h.resolveThread).Name("comments.resolve")
	authed.Post("/{collection}/{id}/comments/{thread}/reopen", h.reopenThread).Name("comments.reopen")
}

func (h Handlers) threads(r *web.Request) *web.Response {
	q := r.URL.Query()
	threads, err := h.Store.Threads(r, principal(r), r.PathValue("collection"), r.PathValue("id"),
		store.ThreadsQuery{Status: q.Get("status"), Path: q.Get("path")})
	if err != nil {
		return Fail(err)
	}
	return web.JSON(map[string]any{"data": threads})
}

// commentInput reads a comment's body: body and mentions always; path,
// quote and version for a new thread; thread_id for a reply.
func commentInput(r *web.Request, allowed map[string]bool) (store.CommentInput, string, *web.Response) {
	input, ok := readBody(r)
	if !ok {
		return store.CommentInput{}, "", message(http.StatusBadRequest, "The request body must be a JSON object.")
	}
	var in store.CommentInput
	var thread string
	var errs validation.Errors
	text := func(key string) string {
		raw, present := input[key]
		if !present || raw == nil {
			return ""
		}
		s, isText := raw.(string)
		if !isText {
			errs.Add(key, "The "+key+" field must be text.")
		}
		return s
	}
	for key := range input {
		if !allowed[key] {
			errs.Add(key, "A comment takes body and mentions; a new thread also path, quote and version; a reply thread_id.")
		}
	}
	in.Body, in.Path, in.Quote, thread = text("body"), text("path"), text("quote"), text("thread_id")
	if raw, present := input["version"]; present && raw != nil {
		n, isNumber := raw.(float64)
		if !isNumber || n < 1 || n != float64(int64(n)) {
			errs.Add("version", "The version field must be the number of a version of this record.")
		} else {
			in.Version = int64(n)
		}
	}
	if raw, present := input["mentions"]; present && raw != nil {
		list, isList := raw.([]any)
		if !isList {
			errs.Add("mentions", "The mentions field must be a list of user IDs.")
		}
		for _, item := range list {
			id, isText := item.(string)
			if !isText {
				errs.Add("mentions", "The mentions field must be a list of user IDs.")
				break
			}
			in.Mentions = append(in.Mentions, id)
		}
	}
	if len(errs) > 0 {
		return in, thread, web.InvalidErrors(errs)
	}
	return in, thread, nil
}

var (
	newCommentKeys  = map[string]bool{"body": true, "mentions": true, "path": true, "quote": true, "version": true, "thread_id": true}
	editCommentKeys = map[string]bool{"body": true, "mentions": true}
)

func (h Handlers) comment(r *web.Request) *web.Response {
	in, thread, res := commentInput(r, newCommentKeys)
	if res != nil {
		return res
	}
	var (
		t   store.Thread
		err error
	)
	if thread != "" {
		t, err = h.Store.Reply(r, principal(r), r.PathValue("collection"), r.PathValue("id"), thread, in)
	} else {
		t, err = h.Store.StartThread(r, principal(r), r.PathValue("collection"), r.PathValue("id"), in)
	}
	if err != nil {
		return Fail(err)
	}
	return web.JSON(map[string]any{"data": t}).WithStatus(http.StatusCreated)
}

func (h Handlers) editComment(r *web.Request) *web.Response {
	in, _, res := commentInput(r, editCommentKeys)
	if res != nil {
		return res
	}
	t, err := h.Store.EditComment(r, principal(r), r.PathValue("collection"), r.PathValue("id"), r.PathValue("comment"), in)
	if err != nil {
		return Fail(err)
	}
	return web.JSON(map[string]any{"data": t})
}

func (h Handlers) deleteComment(r *web.Request) *web.Response {
	if err := h.Store.DeleteComment(r, principal(r), r.PathValue("collection"), r.PathValue("id"), r.PathValue("comment")); err != nil {
		return Fail(err)
	}
	return web.NoContent()
}

func (h Handlers) resolveThread(r *web.Request) *web.Response {
	t, err := h.Store.ResolveThread(r, principal(r), r.PathValue("collection"), r.PathValue("id"), r.PathValue("thread"))
	if err != nil {
		return Fail(err)
	}
	return web.JSON(map[string]any{"data": t})
}

func (h Handlers) reopenThread(r *web.Request) *web.Response {
	t, err := h.Store.ReopenThread(r, principal(r), r.PathValue("collection"), r.PathValue("id"), r.PathValue("thread"))
	if err != nil {
		return Fail(err)
	}
	return web.JSON(map[string]any{"data": t})
}

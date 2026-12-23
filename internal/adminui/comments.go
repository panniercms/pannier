package adminui

import (
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"go.laravel.com/model"
	"go.laravel.com/web"

	"github.com/panniercms/pannier/i18n"
	"github.com/panniercms/pannier/internal/accounts"
	"github.com/panniercms/pannier/internal/notifications"
	"github.com/panniercms/pannier/internal/store"
)

// Comments in the editor (ADR 0031, phase 3a). The details rail asks for a
// document's threads with JSON and writes through the same routes; every
// answer is the thread as the store returns it, with refusals and problems
// in the editor's language. The mention picker lists the people who may
// read the document, by name only.

// commentInput is a comment as the editor sends it.
type commentInput struct {
	Body     string   `json:"body"`
	Mentions []string `json:"mentions"`
	Thread   string   `json:"thread_id"`
	Path     string   `json:"path"`
	Quote    string   `json:"quote"`
	Version  int64    `json:"version"`
}

func (in commentInput) store() store.CommentInput {
	return store.CommentInput{Body: in.Body, Mentions: in.Mentions, Path: in.Path, Quote: in.Quote, Version: in.Version}
}

// commentsFail answers a failed comment request with JSON in the editor's
// language.
func (h *Handlers) commentsFail(r *web.Request, err error) *web.Response {
	var (
		invalid *store.InvalidError
		denied  *store.DeniedError
	)
	switch {
	case errors.Is(err, store.ErrUnknownCollection), errors.Is(err, store.ErrNotFound):
		return noStore(web.JSON(map[string]any{"message": h.text(r, i18n.M("server.comments.gone"))}).WithStatus(http.StatusNotFound))
	case errors.As(err, &invalid):
		errs := map[string][]string{}
		first := ""
		for field, messages := range h.fieldErrors(r, invalid).All() {
			errs[field] = append(errs[field], messages...)
			if first == "" && len(messages) > 0 {
				first = messages[0]
			}
		}
		return noStore(web.JSON(map[string]any{"message": first, "errors": errs}).WithStatus(http.StatusUnprocessableEntity))
	case errors.As(err, &denied):
		return noStore(web.JSON(map[string]any{"message": h.reason(r, denied.Decision)}).WithStatus(http.StatusForbidden))
	}
	return web.Fail(err)
}

func (h *Handlers) threadAnswer(r *web.Request, t store.Thread, err error, status int) *web.Response {
	if err != nil {
		return h.commentsFail(r, err)
	}
	return noStore(web.JSON(map[string]any{"thread": t}).WithStatus(status))
}

// threads lists a document's threads, open and resolved.
func (h *Handlers) threads(r *web.Request) *web.Response {
	threads, err := h.Store.Threads(r, principal(r), r.PathValue("collection"), r.PathValue("id"), store.ThreadsQuery{})
	if err != nil {
		return h.commentsFail(r, err)
	}
	return noStore(web.JSON(map[string]any{"threads": threads}))
}

// comment starts a thread, or replies to one.
func (h *Handlers) comment(r *web.Request) *web.Response {
	var in commentInput
	if err := r.BindInto(&in); err != nil {
		return web.Abort(http.StatusBadRequest)
	}
	p, collection, id := principal(r), r.PathValue("collection"), r.PathValue("id")
	if in.Thread != "" {
		t, err := h.Store.Reply(r, p, collection, id, in.Thread, in.store())
		return h.threadAnswer(r, t, err, http.StatusCreated)
	}
	t, err := h.Store.StartThread(r, p, collection, id, in.store())
	return h.threadAnswer(r, t, err, http.StatusCreated)
}

func (h *Handlers) editComment(r *web.Request) *web.Response {
	var in commentInput
	if err := r.BindInto(&in); err != nil {
		return web.Abort(http.StatusBadRequest)
	}
	t, err := h.Store.EditComment(r, principal(r), r.PathValue("collection"), r.PathValue("id"), r.PathValue("comment"),
		store.CommentInput{Body: in.Body, Mentions: in.Mentions})
	return h.threadAnswer(r, t, err, http.StatusOK)
}

func (h *Handlers) deleteComment(r *web.Request) *web.Response {
	if err := h.Store.DeleteComment(r, principal(r), r.PathValue("collection"), r.PathValue("id"), r.PathValue("comment")); err != nil {
		return h.commentsFail(r, err)
	}
	return noStore(web.JSON(map[string]any{"deleted": true}))
}

func (h *Handlers) resolveThread(r *web.Request) *web.Response {
	t, err := h.Store.ResolveThread(r, principal(r), r.PathValue("collection"), r.PathValue("id"), r.PathValue("thread"))
	return h.threadAnswer(r, t, err, http.StatusOK)
}

func (h *Handlers) reopenThread(r *web.Request) *web.Response {
	t, err := h.Store.ReopenThread(r, principal(r), r.PathValue("collection"), r.PathValue("id"), r.PathValue("thread"))
	return h.threadAnswer(r, t, err, http.StatusOK)
}

// mentionLimit is how many people the mention picker offers at once.
const mentionLimit = 8

// mentionable lists the people a comment on the document may mention: the
// active people, other than the writer, who may read this document's
// comments (this record, when they reach only their own, ADR 0043), whose
// name contains q. Names only: the picker never shows an email address.
func (h *Handlers) mentionable(r *web.Request) *web.Response {
	c, ok := h.collection(r)
	if !ok {
		return web.Abort(http.StatusNotFound)
	}
	me := accounts.Current(r)
	if d := h.Store.CommentDecision(r, me.Principal(), c.Name); !d.Allowed {
		return noStore(web.JSON(map[string]any{"message": h.reason(r, d)}).WithStatus(http.StatusForbidden))
	}
	id := r.PathValue("id")
	if ok, err := h.Store.MayComment(r, me.Principal(), c.Name, id); err != nil {
		return web.Fail(err)
	} else if !ok {
		return web.Abort(http.StatusNotFound)
	}
	users, err := model.Query[accounts.User]().WhereNull("deactivated_at").Where("kind", "<>", accounts.KindService).
		OrderBy("name").OrderBy("id").Get(r)
	if err != nil {
		return web.Fail(err)
	}
	q := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("q")))
	people := []map[string]string{}
	for _, u := range users {
		if len(people) == mentionLimit {
			break
		}
		if u.ID == me.ID || (q != "" && !strings.Contains(strings.ToLower(u.Name), q)) {
			continue
		}
		if ok, err := h.Store.MayComment(r, u.Principal(), c.Name, id); err != nil {
			return web.Fail(err)
		} else if !ok {
			continue
		}
		people = append(people, map[string]string{"id": u.ID, "name": u.Name})
	}
	return noStore(web.JSON(map[string]any{"people": people}))
}

// commentLink is where a notification about a comment leads: the document,
// with its thread open in the details rail.
func (h *Handlers) commentLink(it notifications.Item) (string, bool) {
	if !slices.Contains([]string{notifications.CommentMentioned, notifications.CommentReplied}, it.Kind) {
		return "", false
	}
	subject, id := it.SubjectName(), it.SubjectRecord()
	if subject == "" || id == "" {
		return h.Path + "/notifications", true
	}
	link := h.Path + "/collections/" + url.PathEscape(subject) + "/" + url.PathEscape(id)
	if thread := notifications.CommentThread(it); thread != "" {
		link += "?" + url.Values{"comment": {thread}}.Encode()
	}
	return link, true
}

// commentCan is whether the editor may comment on c's records, with the
// reason when not.
func (h *Handlers) commentCan(r *web.Request, collection string) map[string]any {
	d := h.Store.CommentDecision(r, principal(r), collection)
	return map[string]any{"allowed": d.Allowed, "reason": h.reason(r, d)}
}

package adminui

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"slices"
	"time"

	"go.laravel.com/inertia"
	"go.laravel.com/web"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/internal/store"

	"github.com/panniercms/pannier/internal/jsonbody"
)

// The Submissions tool (ADR 0034, section 13, phase 2): every form whose
// submissions the reader may read, with its new and total counts, and Find
// a person, with export and erase (section 7). Find, export and erase are
// JSON requests, so the address typed never goes into a URL, the
// browser's history or a server's access log.

// canReadSubmissions reports whether p may read the submissions of any
// form, which opens the tool.
func (h *Handlers) readableForms(r *web.Request) ([]FormInfo, error) {
	if h.Forms == nil {
		return nil, nil
	}
	all, err := h.Forms.Forms(r)
	if err != nil {
		return nil, err
	}
	p := principal(r)
	var out []FormInfo
	for _, f := range all {
		if h.Store.AllowSubmissions(r, p, access.Read, f.ID) == nil {
			out = append(out, f)
		}
	}
	return out, nil
}

// submissionsTool is the Submissions tool's page.
func (h *Handlers) submissionsTool(r *web.Request) *web.Response {
	if h.Forms == nil {
		return web.Abort(http.StatusNotFound)
	}
	readable, err := h.readableForms(r)
	if err != nil {
		return h.fail(r, err)
	}
	if len(readable) == 0 {
		return h.fail(r, h.Store.AllowSubmissions(r, principal(r), access.Read, ""))
	}
	ids := make([]string, 0, len(readable))
	for _, f := range readable {
		ids = append(ids, f.ID)
	}
	counts, err := h.Store.CountSubmissions(r, ids)
	if err != nil {
		return h.fail(r, err)
	}
	p := principal(r)
	rows := make([]map[string]any, 0, len(readable))
	canErase := false
	for _, f := range readable {
		c := counts[f.ID]
		del := h.Store.AllowSubmissions(r, p, access.Delete, f.ID) == nil
		canErase = canErase || del
		rows = append(rows, map[string]any{
			"id": f.ID, "title": f.Title, "slug": f.Slug, "new": c.New, "total": c.Total, "spam": c.Spam,
			"href": h.Path + "/forms/" + url.PathEscape(f.ID) + "/submissions",
		})
	}
	return inertia.Render("SubmissionsTool", inertia.Props{
		"forms": rows,
		"can":   map[string]bool{"erase": canErase, "mailLog": h.Store.Can(r, p, access.Read, access.Mail).Allowed},
	})
}

// personInput is what Find a person, its export and its erasure send.
type personInput struct {
	Email string   `json:"email"`
	IDs   []string `json:"ids"`
	Note  string   `json:"note"`
}

// personMatch is a submission found, as the page shows it.
type personMatch struct {
	ID        string    `json:"id"`
	Form      string    `json:"form"`
	FormTitle string    `json:"formTitle"`
	Status    string    `json:"status"`
	Locale    string    `json:"locale"`
	CreatedAt time.Time `json:"createdAt"`
	Href      string    `json:"href"`
	CanErase  bool      `json:"canErase"`
	// Files are the files sent with it, each with its download, so they
	// can be handed over one by one (ADR 0034, phase 4).
	Files []paneFile `json:"files"`
}

// findPerson answers Find a person with the submissions found.
func (h *Handlers) findPerson(r *web.Request) *web.Response {
	if h.Forms == nil {
		return web.Abort(http.StatusNotFound)
	}
	in, err := jsonbody.Decode[personInput](r)
	if err != nil {
		return web.Abort(http.StatusBadRequest)
	}
	found, err := h.Forms.FindPerson(r, principal(r), in.Email)
	if err != nil {
		return h.personFail(r, err)
	}
	p := principal(r)
	var ids []string
	for _, m := range append(slices.Clone(found.Result.Exact), found.Result.Text...) {
		ids = append(ids, m.ID)
	}
	files, err := store.SubmissionFilesOf(r, ids)
	if err != nil {
		return h.personFail(r, err)
	}
	erasable := map[string]bool{}
	list := func(ms []store.PersonMatch) []personMatch {
		out := make([]personMatch, 0, len(ms))
		for _, m := range ms {
			del, ok := erasable[m.FormID]
			if !ok {
				del = h.Store.AllowSubmissions(r, p, access.Delete, m.FormID) == nil
				erasable[m.FormID] = del
			}
			out = append(out, personMatch{
				ID: m.ID, Form: m.FormID, FormTitle: found.Forms[m.FormID].Title, Status: m.Status, Locale: m.Locale, CreatedAt: m.CreatedAt,
				Href:     h.Path + "/forms/" + url.PathEscape(m.FormID) + "/submissions?status=all&open=" + url.QueryEscape(m.ID),
				CanErase: del, Files: []paneFile{},
			})
			for _, f := range files[m.ID] {
				out[len(out)-1].Files = append(out[len(out)-1].Files, h.paneFile(m.ID, f))
			}
		}
		return out
	}
	return web.JSON(map[string]any{
		"email": found.Result.Email, "exact": list(found.Result.Exact), "text": list(found.Result.Text),
		"more": found.Result.More, "mailLog": found.MailLog,
	})
}

// exportPerson downloads the chosen submissions as JSON.
func (h *Handlers) exportPerson(r *web.Request) *web.Response {
	if h.Forms == nil {
		return web.Abort(http.StatusNotFound)
	}
	in, err := jsonbody.Decode[personInput](r)
	if err != nil {
		return web.Abort(http.StatusBadRequest)
	}
	out, err := h.Forms.ExportPerson(r, principal(r), in.Email, in.IDs)
	if err != nil {
		return h.personFail(r, err)
	}
	body, err := json.MarshalIndent(out, "", "  ")
	if err != nil {
		return web.Fail(err)
	}
	res := web.StreamDownload("person-export-"+time.Now().UTC().Format("2006-01-02")+".json", func(w io.Writer) error {
		_, err := w.Write(append(body, '\n'))
		return err
	})
	res.Header.Set("Content-Type", "application/json; charset=utf-8")
	res.Header.Set("X-Content-Type-Options", "nosniff")
	res.Header.Set("Cache-Control", "no-store")
	return res
}

// erasePerson erases the chosen submissions and the email log's rows of
// the address, with the note.
func (h *Handlers) erasePerson(r *web.Request) *web.Response {
	if h.Forms == nil {
		return web.Abort(http.StatusNotFound)
	}
	in, err := jsonbody.Decode[personInput](r)
	if err != nil {
		return web.Abort(http.StatusBadRequest)
	}
	erased, err := h.Forms.ErasePerson(r, principal(r), in.Email, in.IDs, in.Note)
	if err != nil {
		return h.personFail(r, err)
	}
	return web.JSON(erased)
}

// personFail answers a JSON request's error: a 422 with the messages by
// field, a 403 or 409 with the reason, in the editor's language.
func (h *Handlers) personFail(r *web.Request, err error) *web.Response {
	var (
		invalid  *store.InvalidError
		denied   *store.DeniedError
		conflict *store.ConflictError
	)
	switch {
	case errors.As(err, &invalid):
		errs := map[string][]string{}
		first := ""
		for _, f := range h.fieldErrors(r, invalid) {
			errs[f.Field] = f.Messages
			if first == "" && len(f.Messages) > 0 {
				first = f.Messages[0]
			}
		}
		return web.JSON(map[string]any{"message": first, "errors": errs}).WithStatus(http.StatusUnprocessableEntity)
	case errors.As(err, &denied):
		return web.JSON(map[string]any{"message": h.reason(r, denied.Decision)}).WithStatus(http.StatusForbidden)
	case errors.As(err, &conflict):
		return web.JSON(map[string]any{"message": h.conflictText(r, conflict)}).WithStatus(http.StatusConflict)
	case errors.Is(err, store.ErrNotFound):
		return web.Abort(http.StatusNotFound)
	}
	return web.Fail(err)
}

// mayReadSubmissions reports whether p may read the submissions of any
// form: all of them, or one form's.
func (h *Handlers) mayReadSubmissions(r *web.Request, p access.Principal) bool {
	if h.Forms == nil {
		return false
	}
	if h.Store.Can(r, p, access.Read, access.Submissions).Allowed {
		return true
	}
	forms, err := h.readableForms(r)
	return err == nil && len(forms) > 0
}

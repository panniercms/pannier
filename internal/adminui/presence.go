package adminui

import (
	"errors"
	"net/http"
	"regexp"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/web"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/internal/accounts"
	"github.com/panniercms/pannier/internal/presence"
	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/schema"
)

// Presence (ADR 0028): each open editor posts a heartbeat, and learns who
// else has the document open and the document's newest version. The
// document list shows a dot on the records others have open.

// presenceLimit is how many heartbeats and leaves a minute one user may
// send, across all their tabs: four beats a minute per tab, plus the beats
// sent on focus and when unsaved changes start or end.
const presenceLimit = 120

// sessionPattern is what a tab's session ID looks like: the browser makes
// it with crypto.randomUUID.
var sessionPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{8,64}$`)

// presenceInput is a heartbeat from an open editor: the tab's session,
// whether it has unsaved changes, and the version it is based on.
type presenceInput struct {
	Session string `json:"session"`
	Editing bool   `json:"editing"`
	Base    int64  `json:"base"`
}

// person is someone on a document, as the editor shows them. Only the name:
// e-mail addresses stay on the Users page, for those who may read users.
type person struct {
	Name    string    `json:"name"`
	Editing bool      `json:"editing"`
	Since   time.Time `json:"since"`
	// Self marks the user's own other tabs.
	Self bool `json:"self"`
}

// listed is someone on a record of the document list.
type listed struct {
	Name    string `json:"name"`
	Editing bool   `json:"editing"`
}

func (h *Handlers) heartbeat(r *web.Request) *web.Response {
	c, ok := h.collection(r)
	if !ok {
		return web.Abort(http.StatusNotFound)
	}
	var in presenceInput
	if err := r.BindInto(&in); err != nil || !sessionPattern.MatchString(in.Session) {
		return web.Abort(http.StatusBadRequest)
	}
	p := principal(r)
	if d := h.Store.Can(r, p, access.Read, c.Name); !d.Allowed {
		return web.Abortf(http.StatusForbidden, "%s", h.reason(r, d))
	}
	// Checking the record also keeps rows from naming records the user
	// cannot see.
	id := r.PathValue("id")
	latest, saved, err := h.Store.Newest(r, p, c.Name, id)
	if err != nil {
		return h.presenceFailure(r, err)
	}
	now := date.Now(r)
	user := accounts.Current(r)
	err = presence.Beat(r, presence.Visit{
		UserID: user.ID, Session: in.Session, Collection: c.Name, RecordID: id,
		Editing: in.Editing, BasedOn: in.Base,
	}, now)
	if err != nil {
		return web.Fail(err)
	}
	rows, err := presence.On(r, c.Name, nil, now)
	if err != nil {
		return web.Fail(err)
	}
	out := map[string]any{"people": peopleOn(rows, id, user.ID, in.Session), "latest": latest, "saved": saved}
	// The list's dots name records; in a collection with drafts, someone
	// who sees published copies only gets them with the list page, for the
	// records on it.
	if h.seesWorkingCopies(r, c) {
		out["list"] = listPresence(rows, user.ID)
	}
	return web.JSON(out)
}

// leaveInput names the tab that leaves. The browser sends it with
// navigator.sendBeacon, as a form.
type leaveInput struct {
	Session string `json:"session"`
}

func (h *Handlers) leave(r *web.Request) *web.Response {
	var in leaveInput
	if err := r.BindInto(&in); err != nil || !sessionPattern.MatchString(in.Session) {
		return web.Abort(http.StatusBadRequest)
	}
	if err := presence.Leave(r, accounts.Current(r).ID, in.Session); err != nil {
		return web.Fail(err)
	}
	return web.NoContent()
}

// seesWorkingCopies reports whether the admin shows the user every record
// of c: always, unless c has drafts and the user may not preview it.
func (h *Handlers) seesWorkingCopies(r *web.Request, c *schema.Collection) bool {
	return !c.Drafts || h.draft(r, c)
}

// pagePresence returns who else has the records of a list page open, keyed
// by record ID. Presence is a nicety, so a failure leaves the dots out
// rather than the list.
func (h *Handlers) pagePresence(r *web.Request, c *schema.Collection, items []store.Record) map[string][]listed {
	ids := make([]string, 0, len(items))
	for _, item := range items {
		if id, ok := item["id"].(string); ok {
			ids = append(ids, id)
		}
	}
	rows, err := presence.On(r, c.Name, ids, date.Now(r))
	if err != nil {
		return map[string][]listed{}
	}
	return listPresence(rows, accounts.Current(r).ID)
}

// peopleOn returns who is on the record besides the tab asking: other
// users first, in the order they opened it, one entry per user, then the
// user's own other tabs as one entry.
func peopleOn(rows []presence.Row, recordID, userID, session string) []person {
	people := []person{}
	at := map[string]int{}
	var self *person
	for _, row := range rows {
		if row.RecordID != recordID || (row.UserID == userID && row.Session == session) {
			continue
		}
		if row.UserID == userID {
			if self == nil {
				self = &person{Name: row.Name, Since: row.StartedAt, Self: true}
			}
			self.Editing = self.Editing || row.Editing
			continue
		}
		if i, seen := at[row.UserID]; seen {
			people[i].Editing = people[i].Editing || row.Editing
			continue
		}
		at[row.UserID] = len(people)
		people = append(people, person{Name: row.Name, Editing: row.Editing, Since: row.StartedAt})
	}
	if self != nil {
		people = append(people, *self)
	}
	return people
}

// listPresence groups rows by record, one entry per user, leaving out the
// user's own tabs.
func listPresence(rows []presence.Row, userID string) map[string][]listed {
	out := map[string][]listed{}
	seen := map[string]int{}
	for _, row := range rows {
		if row.UserID == userID {
			continue
		}
		key := row.RecordID + "/" + row.UserID
		if i, ok := seen[key]; ok {
			out[row.RecordID][i].Editing = out[row.RecordID][i].Editing || row.Editing
			continue
		}
		seen[key] = len(out[row.RecordID])
		out[row.RecordID] = append(out[row.RecordID], listed{Name: row.Name, Editing: row.Editing})
	}
	return out
}

// presenceFailure answers a heartbeat for a record that cannot be read.
func (h *Handlers) presenceFailure(r *web.Request, err error) *web.Response {
	var denied *store.DeniedError
	switch {
	case errors.Is(err, store.ErrUnknownCollection), errors.Is(err, store.ErrNotFound):
		return web.Abort(http.StatusNotFound)
	case errors.As(err, &denied):
		return web.Abortf(http.StatusForbidden, "%s", h.reason(r, denied.Decision))
	}
	return web.Fail(err)
}

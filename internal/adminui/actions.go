package adminui

import (
	"errors"
	"net/http"

	laravel "go.laravel.com"
	"go.laravel.com/web"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/i18n"
	"github.com/panniercms/pannier/internal/actions"
	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/schema"

	"github.com/panniercms/pannier/internal/jsonbody"
)

// Record actions (ADR 0050, section 3): the application's buttons on a
// collection's records, drawn where the admin's own actions are. The
// editor gets the actions that apply to its record, with their
// confirmations filled in; the table gets the actions the person may run,
// and for each row those that apply to it. Running one is a JSON request,
// as the table's bulk actions are, so the page stays where it is and says
// what happened in a toast, or shows the form's errors in its dialog.

// actionProps describes a for the admin: its label, icon and tone, and
// the fields of its form.
func (h *Handlers) actionProps(lb labeller, a actions.Action) map[string]any {
	out := map[string]any{
		"id": a.ID, "label": lb.text(a.Label), "icon": a.Icon, "tone": a.Tone, "bulk": a.Bulk,
		"confirm": a.Confirm.Text != "" || a.Asks, "fields": []map[string]any{},
	}
	if a.Form != nil {
		out["fields"] = describeFields(lb, h.Store.Registry(), a.Form, a.Form.Fields)
	}
	return out
}

// documentActions are the actions that apply to the editor's record, in
// the order the application declared them, each with its confirmation in
// the person's language.
func (h *Handlers) documentActions(r *web.Request, c *schema.Collection, rec store.Record) []map[string]any {
	out := []map[string]any{}
	if h.Actions == nil || rec == nil {
		return out
	}
	p, lb := principal(r), h.labels(r)
	for _, a := range h.Actions.Of(r, p, c.Name) {
		if !h.Actions.Available(r, p, a, rec) {
			continue
		}
		props := h.actionProps(lb, a)
		question := h.question(r, a, rec, lb)
		props["confirm"] = question != ""
		if question != "" {
			props["confirmText"] = question
		}
		out = append(out, props)
	}
	return out
}

// tableActions are the actions of the table: those the person may run;
// by record, the IDs of those that apply to it, for its row menu; and by
// record and action, the confirmations its row menu asks.
func (h *Handlers) tableActions(r *web.Request, c *schema.Collection, items []store.Record) (list []map[string]any, applies map[string][]string, confirms map[string]map[string]string) {
	list, applies, confirms = []map[string]any{}, map[string][]string{}, map[string]map[string]string{}
	if h.Actions == nil {
		return list, applies, confirms
	}
	p, lb := principal(r), h.labels(r)
	for _, a := range h.Actions.Of(r, p, c.Name) {
		list = append(list, h.actionProps(lb, a))
		for _, rec := range items {
			id, _ := rec["id"].(string)
			if !h.Actions.Available(r, p, a, rec) {
				continue
			}
			applies[id] = append(applies[id], a.ID)
			if question := h.question(r, a, rec, lb); question != "" {
				if confirms[id] == nil {
					confirms[id] = map[string]string{}
				}
				confirms[id][a.ID] = question
			}
		}
	}
	return list, applies, confirms
}

// question is what a asks before it runs on rec, in the person's
// language: the application's own question for the record (Ask), or its
// confirmation filled in, or "" when it asks nothing.
func (h *Handlers) question(r *web.Request, a actions.Action, rec store.Record, lb labeller) string {
	p := principal(r)
	if a.Asks {
		if q := h.Actions.Ask(r, p, a, rec); q != "" {
			return q
		}
	}
	if a.Confirm.Text == "" {
		return ""
	}
	return h.Actions.Confirmation(r, p, a, rec, lb.text(a.Confirm))
}

// actionInput is what the admin sends to run an action: its form's
// values.
type actionInput struct {
	Input map[string]any `json:"input"`
}

// runAction runs one action on one record and answers with its message,
// or with why it did not run: the form's errors (422), a refusal (403,
// 409) or nothing found (404).
func (h *Handlers) runAction(r *web.Request) *web.Response {
	c, ok := h.collection(r)
	if !ok || h.Actions == nil {
		return web.Abort(http.StatusNotFound)
	}
	in, err := jsonbody.Decode[actionInput](r)
	if err != nil {
		return web.Abort(http.StatusBadRequest)
	}
	id, name := r.PathValue("id"), r.PathValue("action")
	a, ok := h.findAction(r, c, name)
	if !ok {
		// Not declared here, or not the person's to run: they learn why.
		if h.declared(r, c, name) {
			return h.actionRefused(r, &store.DeniedError{Decision: access.Deny(
				i18n.M("server.actions.notAllowed", "action", access.ActionLabel(name)))})
		}
		return web.Abort(http.StatusNotFound)
	}
	res, err := h.Actions.Run(r, principal(r), c.Name, id, a.ID, in.Input)
	if err != nil {
		return h.actionRefused(r, err)
	}
	return web.JSON(map[string]any{"message": h.actionMessage(r, a, res)})
}

// findAction is the action name of c that the person may run.
func (h *Handlers) findAction(r *web.Request, c *schema.Collection, name string) (actions.Action, bool) {
	for _, a := range h.Actions.Of(r, principal(r), c.Name) {
		if a.ID == name {
			return a, true
		}
	}
	return actions.Action{}, false
}

// declared reports whether the application declares name on c, whoever
// may run it.
func (h *Handlers) declared(r *web.Request, c *schema.Collection, name string) bool {
	for _, a := range h.Actions.Of(r, systemReader, c.Name) {
		if a.ID == name {
			return true
		}
	}
	return false
}

// systemReader lists every action, whatever the roles say.
var systemReader = access.SystemPrincipal("Actions")

// actionMessage is what the toast says after a run: the action's own
// message, its Done, or "Check in: done."
func (h *Handlers) actionMessage(r *web.Request, a actions.Action, res actions.Result) string {
	switch {
	case res.Message != "":
		return res.Message
	case a.Done.Text != "":
		return h.labels(r).text(a.Done)
	}
	return h.text(r, i18n.M("server.actions.done", "action", a.Label))
}

// actionRefused answers a run that did not happen: field errors for its
// form or a write's validation, otherwise one sentence.
func (h *Handlers) actionRefused(r *web.Request, err error) *web.Response {
	var (
		invalid  *store.InvalidError
		denied   *store.DeniedError
		conflict *store.ConflictError
	)
	switch {
	case errors.Is(err, store.ErrNotFound):
		return bulkProblem(http.StatusNotFound, h.text(r, i18n.M("server.bulk.gone")))
	case errors.As(err, &invalid):
		return web.JSON(map[string]any{"message": h.refusal(r, err), "errors": h.fieldErrors(r, invalid)}).
			WithStatus(http.StatusUnprocessableEntity)
	case errors.As(err, &denied):
		return bulkProblem(http.StatusForbidden, h.reason(r, denied.Decision))
	case errors.As(err, &conflict):
		return bulkProblem(http.StatusConflict, h.conflictText(r, conflict))
	}
	laravel.Report(r, err)
	if hookFailed(err) {
		return bulkProblem(http.StatusInternalServerError, h.text(r, notSaved))
	}
	return bulkProblem(http.StatusInternalServerError, h.text(r, i18n.M("server.error.server")))
}

// bulkAction runs action name on each record of a selection, on its own,
// as the other bulk actions do: a record it does not apply to, or whose
// run is refused, is reported and does not stop the others.
func (h *Handlers) bulkAction(r *web.Request, c *schema.Collection, in bulkInput) *web.Response {
	if h.Actions == nil {
		return bulkProblem(http.StatusUnprocessableEntity, h.text(r, i18n.M("server.actions.bulkNone")))
	}
	a, ok := h.findAction(r, c, in.Run)
	if !ok || !a.Bulk {
		if ok || h.declared(r, c, in.Run) {
			return bulkProblem(http.StatusForbidden, h.text(r, i18n.M("server.actions.notAllowed", "action", access.ActionLabel(in.Run))))
		}
		return bulkProblem(http.StatusUnprocessableEntity, h.text(r, i18n.M("server.actions.bulkNone")))
	}
	records, missing, err := h.bulkRecords(r, c, in)
	if err != nil {
		var denied *store.DeniedError
		if errors.As(err, &denied) {
			return bulkProblem(http.StatusForbidden, h.reason(r, denied.Decision))
		}
		var invalid *store.InvalidError
		if errors.As(err, &invalid) {
			return bulkProblem(http.StatusUnprocessableEntity, h.refusal(r, err))
		}
		return web.Fail(err)
	}
	p := principal(r)
	result := bulkResult{Action: bulkRun, Refused: []bulkRefusal{}}
	for _, id := range missing {
		result.Refused = append(result.Refused, bulkRefusal{ID: id, Reason: h.text(r, i18n.M("server.bulk.hidden"))})
	}
	for _, record := range records {
		id := record["id"].(string)
		if _, err := h.Actions.Run(r, p, c.Name, id, a.ID, in.Input); err != nil {
			result.Refused = append(result.Refused, bulkRefusal{ID: id, Title: record[c.TitleField], Reason: h.bulkReason(r, err)})
			continue
		}
		result.Done++
	}
	return web.JSON(result)
}

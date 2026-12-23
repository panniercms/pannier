package adminui

import (
	"errors"
	"net/http"
	"net/url"

	"go.laravel.com/inertia"
	"go.laravel.com/web"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/i18n"
	"github.com/panniercms/pannier/internal/accounts"
	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/schema"

	"github.com/panniercms/pannier/internal/jsonbody"
)

// Review workflows (ADR 0031, phase 3b): the Workflows tool, where people
// with update on @workflows set up stages for collections with drafts; the
// review panel of a document (its stage, approvals, Approve and Request
// changes); and My reviews, the documents waiting for an approval the
// signed-in person may give.

// workflowsPage lists the workflows, with the collections they may hold
// and the roles their stages may name.
func (h *Handlers) workflowsPage(r *web.Request) *web.Response {
	if err := h.guard(r, access.Read, access.Workflows); err != nil {
		return h.fail(r, err)
	}
	p := principal(r)
	workflows, err := h.Store.Workflows(r, p)
	if err != nil {
		return h.fail(r, err)
	}
	lb := h.labels(r)
	collections := []map[string]any{}
	for _, c := range h.Store.Registry().Collections() {
		if c.Drafts {
			collections = append(collections, map[string]any{"name": c.Name, "label": lb.plural(c)})
		}
	}
	roles := []map[string]any{}
	if list, err := accounts.ListRoles(r); err == nil {
		for _, role := range list {
			if access.Role(role.Name) == access.Public {
				continue
			}
			def := role.Def()
			roles = append(roles, map[string]any{
				"name": role.Name, "label": def.Label,
				// Whether the role holds approve anywhere, so the editor
				// warns about an approver who can never approve.
				"approves": def.Super || h.rolesApprove(def),
			})
		}
	}
	return inertia.Render("Workflows", inertia.Props{
		"workflows": workflows, "collections": collections, "roles": roles,
		"can": map[string]any{"update": h.decision(r, h.Store.Can(r, p, access.Update, access.Workflows))},
	})
}

// rolesApprove reports whether a role holds approve on any collection.
func (h *Handlers) rolesApprove(def access.RoleDef) bool {
	if def.Allows(access.Approve, access.AllCollections) {
		return true
	}
	for _, c := range h.Store.Registry().Collections() {
		if def.Allows(access.Approve, c.Name) {
			return true
		}
	}
	return false
}

func (h *Handlers) storeWorkflow(r *web.Request) *web.Response {
	in, err := jsonbody.Decode[store.WorkflowInput](r)
	if err != nil {
		return web.Abort(http.StatusBadRequest)
	}
	w, err := h.Store.CreateWorkflow(r, principal(r), in)
	if err != nil {
		return h.fail(r, err)
	}
	h.flash(r, i18n.M("server.workflows.created", "workflow", w.Label))
	return web.Redirect(h.Path + "/workflows?open=" + url.QueryEscape(w.ID))
}

func (h *Handlers) updateWorkflow(r *web.Request) *web.Response {
	in, err := jsonbody.Decode[store.WorkflowInput](r)
	if err != nil {
		return web.Abort(http.StatusBadRequest)
	}
	w, err := h.Store.UpdateWorkflow(r, principal(r), r.PathValue("id"), in)
	if err != nil {
		return h.fail(r, err)
	}
	h.flash(r, i18n.M("server.workflows.saved", "workflow", w.Label))
	return web.Redirect(h.Path + "/workflows?open=" + url.QueryEscape(w.ID))
}

func (h *Handlers) destroyWorkflow(r *web.Request) *web.Response {
	if err := h.Store.DeleteWorkflow(r, principal(r), r.PathValue("id")); err != nil {
		return h.fail(r, err)
	}
	h.flash(r, i18n.M("server.workflows.deleted"))
	return web.Redirect(h.Path + "/workflows")
}

// reviewProps is what the editor shows of a document's review, or nil
// when its collection has no workflow: the stage, the approvals, every
// review, and what the editor may do.
func (h *Handlers) reviewProps(r *web.Request, c *schema.Collection, id string, record store.Record) (map[string]any, error) {
	p := principal(r)
	review, err := h.Store.ReviewOf(r, p, c.Name, id)
	if errors.Is(err, store.ErrNoWorkflow) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	move, err := h.Store.CanRecord(r, p, access.Update, c.Name, record)
	if err != nil {
		return nil, err
	}
	approve, err := h.Store.ApproveDecision(r, p, c.Name, id)
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"workflow": review.Workflow, "stage": review.Stage, "version": review.Version,
		"movedBy": review.MovedBy, "movedAt": review.MovedAt, "approved": review.Approved,
		"approvals": review.Approvals, "needed": review.Needed, "next": review.Next,
		"reviews": review.Reviews, "me": map[string]any{"kind": p.Kind, "id": p.ID},
		"can": map[string]any{
			"move":    h.decision(r, move),
			"approve": h.decision(r, approve),
			"bypass":  h.decision(r, h.Store.BypassDecision(r, p)),
		},
	}, nil
}

// moveStageInput moves a document to a stage.
type moveStageInput struct {
	Stage   string `json:"stage"`
	Version int64  `json:"_version"`
}

func (h *Handlers) moveStage(r *web.Request) *web.Response {
	c, ok := h.collection(r)
	if !ok {
		return web.Abort(http.StatusNotFound)
	}
	in, err := jsonbody.Decode[moveStageInput](r)
	if err != nil {
		return web.Abort(http.StatusBadRequest)
	}
	review, err := h.Store.MoveStage(r, principal(r), c.Name, r.PathValue("id"), store.MoveInput{Stage: in.Stage, Expect: in.Version})
	if err != nil {
		return h.fail(r, err)
	}
	label := in.Stage
	if st, _, ok := review.Workflow.Stage(review.Stage); ok {
		label = st.Label
	}
	h.flash(r, i18n.M("server.workflows.moved", "stage", label))
	return web.Back()
}

// reviewInput is an approval or a request for changes.
type reviewInput struct {
	Verdict string `json:"verdict"`
	Body    string `json:"body"`
	Version int64  `json:"_version"`
}

func (h *Handlers) storeReview(r *web.Request) *web.Response {
	c, ok := h.collection(r)
	if !ok {
		return web.Abort(http.StatusNotFound)
	}
	in, err := jsonbody.Decode[reviewInput](r)
	if err != nil {
		return web.Abort(http.StatusBadRequest)
	}
	review, err := h.Store.Review(r, principal(r), c.Name, r.PathValue("id"),
		store.ReviewInput{Verdict: store.Verdict(in.Verdict), Body: in.Body, Expect: in.Version})
	if err != nil {
		return h.fail(r, err)
	}
	switch {
	case store.Verdict(in.Verdict) == store.RequestChanges:
		h.flash(r, i18n.M("server.workflows.changesRequested"))
	case review.Approved:
		h.flash(r, i18n.M("server.workflows.approvedReady"))
	default:
		h.flash(r, i18n.M("server.workflows.approvedWaiting", "count", max(review.Needed-review.Approvals, 0)))
	}
	return web.Back()
}

func (h *Handlers) withdrawReview(r *web.Request) *web.Response {
	c, ok := h.collection(r)
	if !ok {
		return web.Abort(http.StatusNotFound)
	}
	if _, err := h.Store.WithdrawReview(r, principal(r), c.Name, r.PathValue("id"), r.PathValue("review")); err != nil {
		return h.fail(r, err)
	}
	h.flash(r, i18n.M("server.workflows.withdrawn"))
	return web.Back()
}

// reviewsPage is My reviews: the documents waiting for an approval the
// signed-in person may give.
func (h *Handlers) reviewsPage(r *web.Request) *web.Response {
	waiting, err := h.Store.WaitingReviews(r, principal(r))
	if err != nil {
		return h.fail(r, err)
	}
	lb := h.labels(r)
	items := make([]map[string]any, 0, len(waiting))
	for _, w := range waiting {
		c := h.Store.Registry().Collection(w.Collection)
		if c == nil {
			continue
		}
		items = append(items, map[string]any{
			"collection": w.Collection, "collectionLabel": lb.singular(c), "id": w.ID, "title": w.Title,
			"stage": w.Stage, "approval": w.Approval, "version": w.Version, "approvals": w.Approvals,
			"needed": w.Needed, "movedBy": w.MovedBy, "movedAt": w.MovedAt,
			"url": h.Path + "/collections/" + url.PathEscape(w.Collection) + "/" + url.PathEscape(w.ID),
		})
	}
	return inertia.Render("Reviews", inertia.Props{"items": items})
}

// mayReview reports whether p may approve in any collection with a
// workflow, which offers My reviews.
func (h *Handlers) mayReview(r *web.Request, p access.Principal) bool {
	with, err := h.Store.WorkflowCollections(r)
	if err != nil {
		return false
	}
	for name := range with {
		if c := h.Store.Registry().Collection(name); c != nil && c.Drafts && h.Store.Can(r, p, access.Approve, c.Name).Allowed {
			return true
		}
	}
	return false
}

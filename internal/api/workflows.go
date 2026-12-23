package api

import (
	"bytes"
	"encoding/json"
	"net/http"

	"go.laravel.com/routing"
	"go.laravel.com/validation"
	"go.laravel.com/web"

	"github.com/panniercms/pannier/internal/store"
)

// Review workflows (ADR 0031, phase 3b). Workflows need a token whose role
// may read access.Workflows, and update it to change them. A document's
// review needs what reading its working copy needs (preview); moving it
// needs update; reviewing needs approve.
//
//	GET    /workflows                          every workflow
//	POST   /workflows                          a new workflow
//	GET    /workflows/reviews                  documents waiting for the token's approval
//	GET    /workflows/{id}                     one workflow, by ID or name
//	PATCH  /workflows/{id}                     all of a workflow's settings
//	DELETE /workflows/{id}
//	GET    /{collection}/{id}/workflow         the document's stage, approvals and reviews
//	POST   /{collection}/{id}/workflow/stage   {"stage": "in_review", "_version": 12}
//	POST   /{collection}/{id}/reviews          {"verdict": "approve" | "request_changes", "body": "…", "_version": 12}
//	DELETE /{collection}/{id}/reviews/{review} withdraws one of the token's own reviews
func (h Handlers) workflowRoutes(authed *routing.Router) {
	authed.Get("/workflows", h.workflows).Name("workflows")
	authed.Post("/workflows", h.createWorkflow).Name("workflows.create")
	authed.Get("/workflows/reviews", h.waitingReviews).Name("workflows.reviews")
	authed.Get("/workflows/{id}", h.workflow).Name("workflows.show")
	authed.Patch("/workflows/{id}", h.updateWorkflow).Name("workflows.update")
	authed.Delete("/workflows/{id}", h.deleteWorkflow).Name("workflows.delete")
}

// documentWorkflowRoutes are a record's review routes, registered with the
// record's other routes.
func (h Handlers) documentWorkflowRoutes(authed *routing.Router) {
	authed.Get("/{collection}/{id}/workflow", h.documentReview).Name("workflow")
	authed.Post("/{collection}/{id}/workflow/stage", h.moveStage).Name("workflow.stage")
	authed.Post("/{collection}/{id}/reviews", h.review).Name("reviews.create")
	authed.Delete("/{collection}/{id}/reviews/{review}", h.withdrawReview).Name("reviews.delete")
}

func (h Handlers) workflows(r *web.Request) *web.Response {
	list, err := h.Store.Workflows(r, principal(r))
	if err != nil {
		return Fail(err)
	}
	return web.JSON(map[string]any{"data": list})
}

func (h Handlers) workflow(r *web.Request) *web.Response {
	w, err := h.Store.Workflow(r, principal(r), r.PathValue("id"))
	if err != nil {
		return Fail(err)
	}
	return web.JSON(map[string]any{"data": w})
}

// workflowInput reads a workflow's body: name, label, collections and
// stages, all of them.
func workflowInput(r *web.Request) (store.WorkflowInput, *web.Response) {
	input, ok := readBody(r)
	if !ok {
		return store.WorkflowInput{}, message(http.StatusBadRequest, "The request body must be a JSON object.")
	}
	var errs validation.Errors
	for key := range input {
		switch key {
		case "name", "label", "collections", "stages":
		default:
			errs.Add(key, "A workflow takes name, label, collections and stages.")
		}
	}
	if len(errs) > 0 {
		return store.WorkflowInput{}, web.InvalidErrors(errs)
	}
	in, err := decodeInto[store.WorkflowInput](input)
	if err != nil {
		return store.WorkflowInput{}, web.Invalid("stages", "A workflow is a name, a label, a list of collections and a list of stages, each with key and label, and for a stage that may be published approvals, approvers and self_approval.")
	}
	return in, nil
}

func (h Handlers) createWorkflow(r *web.Request) *web.Response {
	in, res := workflowInput(r)
	if res != nil {
		return res
	}
	w, err := h.Store.CreateWorkflow(r, principal(r), in)
	if err != nil {
		return Fail(err)
	}
	return web.JSON(map[string]any{"data": w}).WithStatus(http.StatusCreated)
}

func (h Handlers) updateWorkflow(r *web.Request) *web.Response {
	in, res := workflowInput(r)
	if res != nil {
		return res
	}
	w, err := h.Store.UpdateWorkflow(r, principal(r), r.PathValue("id"), in)
	if err != nil {
		return Fail(err)
	}
	return web.JSON(map[string]any{"data": w})
}

func (h Handlers) deleteWorkflow(r *web.Request) *web.Response {
	if err := h.Store.DeleteWorkflow(r, principal(r), r.PathValue("id")); err != nil {
		return Fail(err)
	}
	return web.NoContent()
}

func (h Handlers) waitingReviews(r *web.Request) *web.Response {
	list, err := h.Store.WaitingReviews(r, principal(r))
	if err != nil {
		return Fail(err)
	}
	return web.JSON(map[string]any{"data": list})
}

func (h Handlers) documentReview(r *web.Request) *web.Response {
	review, err := h.Store.ReviewOf(r, principal(r), r.PathValue("collection"), r.PathValue("id"))
	if err != nil {
		return Fail(err)
	}
	return web.JSON(map[string]any{"data": review})
}

func (h Handlers) moveStage(r *web.Request) *web.Response {
	input, ok := readBody(r)
	if !ok {
		return message(http.StatusBadRequest, "The request body must be a JSON object.")
	}
	expect, errs := expectedVersion(input)
	in := store.MoveInput{Expect: expect}
	for key, raw := range input {
		switch key {
		case "_version":
		case "stage":
			s, isText := raw.(string)
			if !isText || s == "" {
				errs.Add("stage", "The stage field must be the key of one of the workflow's stages.")
			}
			in.Stage = s
		default:
			errs.Add(key, "Moving a document takes stage and _version only.")
		}
	}
	if in.Stage == "" && len(errs) == 0 {
		errs.Add("stage", "Give the key of the stage to move to.")
	}
	if len(errs) > 0 {
		return web.InvalidErrors(errs)
	}
	review, err := h.Store.MoveStage(r, principal(r), r.PathValue("collection"), r.PathValue("id"), in)
	if err != nil {
		return Fail(err)
	}
	return web.JSON(map[string]any{"data": review})
}

func (h Handlers) review(r *web.Request) *web.Response {
	input, ok := readBody(r)
	if !ok {
		return message(http.StatusBadRequest, "The request body must be a JSON object.")
	}
	expect, errs := expectedVersion(input)
	in := store.ReviewInput{Expect: expect}
	for key, raw := range input {
		switch key {
		case "_version":
		case "verdict", "body":
			s, isText := raw.(string)
			if !isText && raw != nil {
				errs.Add(key, "The "+key+" field must be text.")
			}
			if key == "verdict" {
				in.Verdict = store.Verdict(s)
			} else {
				in.Body = s
			}
		default:
			errs.Add(key, "A review takes verdict, body and _version only.")
		}
	}
	if len(errs) > 0 {
		return web.InvalidErrors(errs)
	}
	review, err := h.Store.Review(r, principal(r), r.PathValue("collection"), r.PathValue("id"), in)
	if err != nil {
		return Fail(err)
	}
	return web.JSON(map[string]any{"data": review}).WithStatus(http.StatusCreated)
}

func (h Handlers) withdrawReview(r *web.Request) *web.Response {
	review, err := h.Store.WithdrawReview(r, principal(r), r.PathValue("collection"), r.PathValue("id"), r.PathValue("review"))
	if err != nil {
		return Fail(err)
	}
	return web.JSON(map[string]any{"data": review})
}

// decodeInto turns a decoded JSON object into a T, strictly: an unknown
// key inside it, or a value of the wrong type, is an error.
func decodeInto[T any](input map[string]any) (T, error) {
	var out T
	data, err := json.Marshal(input)
	if err != nil {
		return out, err
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	err = dec.Decode(&out)
	return out, err
}

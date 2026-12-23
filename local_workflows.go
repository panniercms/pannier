package pannier

import (
	"context"

	"github.com/panniercms/pannier/internal/store"
)

// Review workflows through the local API (ADR 0031, phase 3b). The site
// reader has none of these: reviews are about working copies.

// WorkflowService reads and changes the review workflows, as its
// Content's actor, who needs read, or update, on access.Workflows.
type WorkflowService struct{ c *Content }

// Workflows returns the review workflows.
func (c *Content) Workflows() *WorkflowService { return &WorkflowService{c: c} }

// List returns every workflow, by label.
func (w *WorkflowService) List(ctx context.Context) ([]store.Workflow, error) {
	if err := w.c.canRead(true); err != nil {
		return nil, err
	}
	return w.c.g.store.Workflows(ctx, w.c.p)
}

// Get returns one workflow, by ID or name.
func (w *WorkflowService) Get(ctx context.Context, id string) (store.Workflow, error) {
	if err := w.c.canRead(true); err != nil {
		return store.Workflow{}, err
	}
	return w.c.g.store.Workflow(ctx, w.c.p, id)
}

// Create adds a workflow.
func (w *WorkflowService) Create(ctx context.Context, in store.WorkflowInput) (store.Workflow, error) {
	if err := w.c.canWrite(); err != nil {
		return store.Workflow{}, err
	}
	return w.c.g.store.CreateWorkflow(w.c.origin(ctx), w.c.p, in)
}

// Update replaces all of a workflow's settings.
func (w *WorkflowService) Update(ctx context.Context, id string, in store.WorkflowInput) (store.Workflow, error) {
	if err := w.c.canWrite(); err != nil {
		return store.Workflow{}, err
	}
	return w.c.g.store.UpdateWorkflow(w.c.origin(ctx), w.c.p, id, in)
}

// Delete deletes a workflow: its collections publish without approval
// again.
func (w *WorkflowService) Delete(ctx context.Context, id string) error {
	if err := w.c.canWrite(); err != nil {
		return err
	}
	return w.c.g.store.DeleteWorkflow(w.c.origin(ctx), w.c.p, id)
}

// Waiting returns the documents waiting for an approval the actor may
// give ("My reviews").
func (w *WorkflowService) Waiting(ctx context.Context) ([]store.WaitingReview, error) {
	if err := w.c.canRead(true); err != nil {
		return nil, err
	}
	return w.c.g.store.WaitingReviews(ctx, w.c.p)
}

// Review returns where the record with this ID stands in its collection's
// workflow: its stage, approvals and reviews. It is store.ErrNoWorkflow
// when the collection has none.
func (q *Query) Review(ctx context.Context, id string) (store.DocumentReview, error) {
	if err := q.c.canRead(true); err != nil {
		return store.DocumentReview{}, err
	}
	return q.c.g.store.ReviewOf(ctx, q.c.p, q.collection, id)
}

// MoveStage moves the record with this ID to a stage of its workflow.
func (q *Query) MoveStage(ctx context.Context, id string, in store.MoveInput) (store.DocumentReview, error) {
	if err := q.c.canWrite(); err != nil {
		return store.DocumentReview{}, err
	}
	return q.c.g.store.MoveStage(q.c.origin(ctx), q.c.p, q.collection, id, in)
}

// Approve approves the latest save of the record with this ID, and
// RequestChanges asks for changes to it, with a comment for its author.
func (q *Query) Approve(ctx context.Context, id string, in store.ReviewInput) (store.DocumentReview, error) {
	in.Verdict = store.Approve
	return q.review(ctx, id, in)
}

// RequestChanges: see Approve.
func (q *Query) RequestChanges(ctx context.Context, id string, in store.ReviewInput) (store.DocumentReview, error) {
	in.Verdict = store.RequestChanges
	return q.review(ctx, id, in)
}

func (q *Query) review(ctx context.Context, id string, in store.ReviewInput) (store.DocumentReview, error) {
	if err := q.c.canWrite(); err != nil {
		return store.DocumentReview{}, err
	}
	return q.c.g.store.Review(q.c.origin(ctx), q.c.p, q.collection, id, in)
}

// WithdrawReview deletes one of the actor's own reviews of the record with
// this ID.
func (q *Query) WithdrawReview(ctx context.Context, id, review string) (store.DocumentReview, error) {
	if err := q.c.canWrite(); err != nil {
		return store.DocumentReview{}, err
	}
	return q.c.g.store.WithdrawReview(q.c.origin(ctx), q.c.p, q.collection, id, review)
}

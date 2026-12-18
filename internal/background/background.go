// Package background tells the core packages, which may not import
// Laravel Go's queue (internal/archtest), which queued job or workflow step
// a context runs in (ADR 0050, section 6). It imports nothing; the root
// package sets Of and WorkflowName when it is linked in, from what Laravel
// Go puts in a job's and a step's ctx.
package background

import "context"

// Run is the job or workflow step a context runs in.
type Run struct {
	// Workflow is set for a workflow's step, and unset for a job.
	Workflow bool
	// Name is the job's name as Laravel Go records it. A step's is empty:
	// WorkflowName reads its workflow's, only when it is needed.
	Name string
	// ID is the job's ID, or the workflow run's.
	ID string
	// Attempt identifies the job's attempt (for a step, the attempt of the
	// job advancing its run): equal for every ctx of one attempt and
	// different between attempts, so an origin or a changeset can tell
	// whether it was set inside the job or inherited from where the job
	// was dispatched.
	Attempt any
}

// Of returns the job or step ctx runs in, and false outside one. It reads
// nothing from a database. It always returns false until the root package
// sets it.
var Of = func(ctx context.Context) (Run, bool) { return Run{}, false }

// WorkflowName returns the name of the workflow of the run id, or "" when
// it cannot be read. Inside a transaction it reads through the
// transaction, never from a second connection the transaction may be
// holding (SQLite has one). It always returns "" until the root package
// sets it.
var WorkflowName = func(ctx context.Context, id string) string { return "" }

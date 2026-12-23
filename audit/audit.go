// Package audit says where a change came from: through the admin, the API, an
// agent, a job, and for whom. A hook reads it with OriginOf, and code that
// writes for something of its own names it with WithOrigin. IPMode is how much
// of an address Pannier keeps (Config.AuditIPs, forms.Config.IPs).
//
// The activity log itself is read in the admin, through the API's /audit, or
// with pannier:audit export.
package audit

import (
	"context"

	"github.com/panniercms/pannier/internal/audit"
)

// Via says where a changeset or an event came from.
type Via = audit.Via

// Origin describes where a request or command came from. The admin and the
// API attach one to every request; commands and the scheduler attach their
// own.
type Origin = audit.Origin

// IPMode is how much of a client's IP address Pannier keeps
// (Config.AuditIPs).
type IPMode = audit.IPMode

// The origins.
const (
	// Admin is the admin interface.
	Admin = audit.Admin
	// API is the REST API.
	API = audit.API
	// CLI is one of Pannier's commands, such as pannier:user.
	CLI = audit.CLI
	// Schedule is the scheduler carrying out a schedule.
	Schedule = audit.Schedule
	// Agent is an AI agent calling Pannier's MCP tools with an agent token
	// (ADR 0039), over HTTP or pannier:mcp.
	Agent = audit.Agent
	// Release is a release published or reverted as a whole (ADR 0031,
	// section 3): the changeset's row names the release.
	Release = audit.Release
	// Action is a record action an application declared (ADR 0050,
	// section 3), run by the person the changeset's ActionBy names: the
	// changeset's row names the action.
	Action = audit.Action
	// Job is a queued job of Laravel Go's (ADR 0050, section 6), the
	// application's or Pannier's, on a worker or the sync connection: the
	// changeset's row names the job.
	Job = audit.Job
	// Workflow is a step of one of Laravel Go's workflows (ADR 0050,
	// section 6): the changeset's row names the workflow and its run.
	Workflow = audit.Workflow
	// System is anything else: a migration, a seeder, a program that calls
	// the store with a plain context.
	System = audit.System
)

// The IP settings.
const (
	// IPFull keeps the whole address. It is the default.
	IPFull = audit.IPFull
	// IPTruncated keeps an IPv4 address's first three bytes (a /24) and an
	// IPv6 address's first six (a /48), zeroing the rest.
	IPTruncated = audit.IPTruncated
	// IPOff keeps no address.
	IPOff = audit.IPOff
)

// WithOrigin returns a context whose changesets and events come from o.
func WithOrigin(ctx context.Context, o audit.Origin) context.Context {
	return audit.WithOrigin(ctx, o)
}

// OriginOf returns the origin in ctx, and whether there was one.
func OriginOf(ctx context.Context) (audit.Origin, bool) {
	return audit.OriginOf(ctx)
}

// BackgroundOrigin returns the origin of the queued job or workflow step
// ctx runs in (ADR 0050, section 6): Via Workflow with the workflow's name
// and run in a step's ctx, Via Job with the job's name and ID in a job's,
// and the worker's machine. It returns false outside a job, and in a job
// that set an origin of its own, as a record action run from a job does.
// An origin ctx carries from before the job, as from a request that
// dispatched it on the sync connection, gives way to the job's: the job
// made the change, whichever connection ran it.
func BackgroundOrigin(ctx context.Context) (audit.Origin, bool) {
	return audit.BackgroundOrigin(ctx)
}

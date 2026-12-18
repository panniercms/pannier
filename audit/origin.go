// Package audit records what happened that is not a change to a versioned
// subject, and where every change came from (ADR 0031).
//
// Versions (package version) stay the record of every change to something
// that has state. This package adds two tables beside them:
//
//   - pannier_changesets: one row per changeset, written by version.Append
//     with the changeset's first version. It says where the change came
//     from: the admin, the API, the local API, a command, the scheduler or
//     the system, with the IP address, user agent and request ID of a web
//     request, or the operating-system user and host of a command.
//   - pannier_audit: events that change nothing versioned, such as sign-ins,
//     token use, schema applies, backups, restores and exports. They are
//     kept for Config.AuditRetention and also written to the application
//     log as structured lines, for a log shipper or SIEM.
//
// The HTTP layer puts an Origin into the request's context; this package
// and version read it from there, and import nothing from the web layer.
package audit

import (
	"context"
	"net/netip"
	"os"
	"os/user"
	"strings"
	"unicode/utf8"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/internal/background"
)

// Via says where a changeset or an event came from.
type Via string

// The origins.
const (
	// Admin is the admin interface.
	Admin Via = "admin"
	// API is the REST API.
	API Via = "api"
	// Local is the application's own code, through the local API.
	Local Via = "local"
	// CLI is one of Pannier's commands, such as pannier:user.
	CLI Via = "cli"
	// Schedule is the scheduler carrying out a schedule.
	Schedule Via = "schedule"
	// Agent is an AI agent calling Pannier's MCP tools with an agent token
	// (ADR 0039), over HTTP or pannier:mcp.
	Agent Via = "agent"
	// Release is a release published or reverted as a whole (ADR 0031,
	// section 3): the changeset's row names the release.
	Release Via = "release"
	// Action is a record action an application declared (ADR 0050,
	// section 3), run by the person the changeset's ActionBy names: the
	// changeset's row names the action.
	Action Via = "action"
	// Job is a queued job of Laravel Go's (ADR 0050, section 6), the
	// application's or Pannier's, on a worker or the sync connection: the
	// changeset's row names the job.
	Job Via = "job"
	// Workflow is a step of one of Laravel Go's workflows (ADR 0050,
	// section 6): the changeset's row names the workflow and its run.
	Workflow Via = "workflow"
	// System is anything else: a migration, a seeder, a program that calls
	// the store with a plain context.
	System Via = "system"
)

// Origin describes where a request or command came from. The admin and the
// API attach one to every request; commands and the scheduler attach their
// own.
type Origin struct {
	Via Via
	// IP is the client's address as Laravel Go resolves it through its
	// trusted proxies, already reduced by the IP setting (MaskIP).
	IP string
	// UserAgent is the client's User-Agent header.
	UserAgent string
	// RequestID is the web request's ID, as sent in X-Request-Id.
	RequestID string
	// Host is the operating-system user and host that ran a command, such
	// as "deploy@web-1".
	Host string
	// Note is a reason given for the change, shown in Activity.
	Note string
	// Client is an agent's own name and version, such as "Claude Code
	// 2.4", as the agent reported it (ADR 0039). It is self-reported and
	// shown as such.
	Client string
	// Release is the ID of the release a changeset publishes or reverts
	// (ADR 0031), with Via Release; empty for any other change.
	Release string
	// ActionID is the record action a changeset was made by (ADR 0050),
	// with Via Action; empty for any other change.
	ActionID string
	// ActionBy is the person who ran the action. A write the action makes
	// as the system (Content.System) is the system's, and the person is
	// kept here.
	ActionBy *access.Principal
	// Job is the name of the job a changeset was made in, as Laravel Go
	// names it ("app/jobs.ReleaseHolds", or its JobName), with Via Job;
	// the workflow's name with Via Workflow (ADR 0050, section 6).
	Job string
	// JobID is the job's ID, or the workflow run's, with Via Job or
	// Workflow.
	JobID string
}

type originKey struct{}

// stored is an origin as a context keeps it, with the job attempt it was
// set in (nil outside a job), so BackgroundOrigin can tell an origin the
// job set from one it inherited from the request that dispatched it on
// the sync connection.
type stored struct {
	o       Origin
	attempt any
}

// WithOrigin returns a context whose changesets and events come from o.
func WithOrigin(ctx context.Context, o Origin) context.Context {
	s := stored{o: o}
	if run, ok := background.Of(ctx); ok {
		s.attempt = run.Attempt
	}
	return context.WithValue(ctx, originKey{}, s)
}

// WithOriginIfNone returns ctx when it carries an origin already, and
// WithOrigin(ctx, o) otherwise. The local API uses it, so a hook that
// writes during an admin request keeps the request's origin.
func WithOriginIfNone(ctx context.Context, o Origin) context.Context {
	if _, ok := OriginOf(ctx); ok {
		return ctx
	}
	return WithOrigin(ctx, o)
}

// OriginOf returns the origin in ctx, and whether there was one.
func OriginOf(ctx context.Context) (Origin, bool) {
	s, ok := ctx.Value(originKey{}).(stored)
	return s.o, ok
}

// BackgroundOrigin returns the origin of the queued job or workflow step
// ctx runs in (ADR 0050, section 6): Via Workflow with the workflow's name
// and run in a step's ctx, Via Job with the job's name and ID in a job's,
// and the worker's machine. It returns false outside a job, and in a job
// that set an origin of its own, as a record action run from a job does.
// An origin ctx carries from before the job, as from a request that
// dispatched it on the sync connection, gives way to the job's: the job
// made the change, whichever connection ran it.
//
// Nothing has to opt in: Laravel Go puts the attempt in every job's ctx
// and the step in every step's, which is all this reads.
func BackgroundOrigin(ctx context.Context) (Origin, bool) {
	run, ok := background.Of(ctx)
	if !ok {
		return Origin{}, false
	}
	if s, ok := ctx.Value(originKey{}).(stored); ok && s.attempt == run.Attempt {
		return Origin{}, false
	}
	o := Origin{Via: Job, Job: run.Name, JobID: run.ID, Host: Machine()}
	if run.Workflow {
		// Read only now, when no origin of this attempt carries it: the
		// local API puts it in the origin before it opens a write's
		// transaction, and the reading never leaves the transaction.
		o.Via, o.Job = Workflow, background.WorkflowName(ctx, run.ID)
	}
	return o, true
}

// Viewing is an administrator viewing the admin as another user, read
// only (ADR 0043, "View as"): the requests are made as the user, but
// whatever they record is the administrator's doing.
type Viewing struct {
	// Real is the administrator.
	Real access.Principal
	// ShownID and ShownName are the user viewed as.
	ShownID, ShownName string
}

type viewingKey struct{}

// WithViewing returns a context whose events, recorded as the user viewed
// as, are recorded as the administrator instead, with "viewing_as" (the
// user's name) and "viewing_as_id" in their data.
func WithViewing(ctx context.Context, v Viewing) context.Context {
	return context.WithValue(ctx, viewingKey{}, v)
}

// ViewingOf returns the View as of ctx, and whether there is one.
func ViewingOf(ctx context.Context) (Viewing, bool) {
	v, ok := ctx.Value(viewingKey{}).(Viewing)
	return v, ok
}

// ActorFor is who an event recorded as p in ctx is attributed to: the
// administrator when p is the user they view the admin as, otherwise p.
func ActorFor(ctx context.Context, p access.Principal) access.Principal {
	if v, ok := ViewingOf(ctx); ok && p.Kind == access.User && p.ID == v.ShownID {
		return v.Real
	}
	return p
}

// originOrSystem returns the origin of the job ctx runs in
// (BackgroundOrigin), else the origin in ctx, else System.
func originOrSystem(ctx context.Context) Origin {
	if o, ok := BackgroundOrigin(ctx); ok {
		return o
	}
	o, ok := OriginOf(ctx)
	if !ok || o.Via == "" {
		o.Via = System
	}
	return o
}

// CommandOrigin is the origin of one of Pannier's commands: the
// operating-system user and host that ran it.
func CommandOrigin() Origin {
	return Origin{Via: CLI, Host: Machine()}
}

// Machine returns "user@host" for the process, as far as it can tell.
func Machine() string {
	host, _ := os.Hostname()
	name := ""
	if u, err := user.Current(); err == nil {
		name = u.Username
	}
	switch {
	case name != "" && host != "":
		return name + "@" + host
	case host != "":
		return host
	}
	return name
}

// IPMode is how much of a client's IP address Pannier keeps
// (Config.AuditIPs).
type IPMode string

// The IP settings.
const (
	// IPFull keeps the whole address. It is the default.
	IPFull IPMode = "full"
	// IPTruncated keeps an IPv4 address's first three bytes (a /24) and an
	// IPv6 address's first six (a /48), zeroing the rest.
	IPTruncated IPMode = "truncated"
	// IPOff keeps no address.
	IPOff IPMode = "off"
)

// Valid reports whether m is one of the settings, the empty default
// included.
func (m IPMode) Valid() bool {
	switch m {
	case "", IPFull, IPTruncated, IPOff:
		return true
	}
	return false
}

// MaskIP returns ip as the setting keeps it: whole, truncated, or "". A
// value that is not an address is kept only when the setting is full.
func MaskIP(ip string, mode IPMode) string {
	ip = strings.TrimSpace(ip)
	switch mode {
	case IPOff:
		return ""
	case IPTruncated:
		addr, err := netip.ParseAddr(ip)
		if err != nil {
			return ""
		}
		addr = addr.Unmap()
		bits := 48
		if addr.Is4() {
			bits = 24
		}
		prefix, err := addr.Prefix(bits)
		if err != nil {
			return ""
		}
		return prefix.Addr().String()
	}
	return ip
}

// truncate shortens s to at most n bytes, on a rune boundary.
func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	s = s[:n]
	for len(s) > 0 && !utf8.ValidString(s) {
		s = s[:len(s)-1]
	}
	return s
}

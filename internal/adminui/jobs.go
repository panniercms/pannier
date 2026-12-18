package adminui

import (
	"errors"
	"net/http"
	"slices"
	"strconv"

	"go.laravel.com/inertia"
	"go.laravel.com/web"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/i18n"
	"github.com/panniercms/pannier/internal/jobs"
)

// The Jobs tool (ADR 0050, section 6; docs/ideas.md #34): Laravel Go's
// queued and failed jobs and its workflow runs, which the admin calls
// processes, so they are not taken for the review workflows. Read on
// access.Jobs opens it; update retries and cancels. Nothing of a job's
// payload is shown.

// jobsTabs are the tool's tabs.
var jobsTabs = []string{"queued", "failed", "processes"}

// jobsPage shows one tab of the tool.
func (h *Handlers) jobsPage(r *web.Request) *web.Response {
	if err := h.guard(r, access.Read, access.Jobs); err != nil {
		return h.fail(r, err)
	}
	tab := r.URL.Query().Get("tab")
	if !slices.Contains(jobsTabs, tab) {
		tab = "queued"
	}
	status := r.URL.Query().Get("status")
	if !slices.Contains([]string{"", jobs.Unfinished, "pending", "running", "waiting", "completed", "failed", "cancelled"}, status) {
		status = ""
	}
	o, err := jobs.Read(r, jobs.Options{Workflows: h.Workflows, Runs: status})
	if err != nil {
		return h.fail(r, err)
	}
	// Why a job cannot be cancelled or retried, in the admin's language.
	for i, q := range o.Queued {
		if q.Kept != nil {
			o.Queued[i].Why = h.text(r, *q.Kept)
		}
	}
	for i, f := range o.Failed {
		if f.Kept != nil {
			o.Failed[i].Why = h.text(r, *f.Kept)
		}
	}
	return inertia.Render("Jobs", inertia.Props{
		"tab": tab, "status": status, "overview": o, "limit": jobs.Limit,
		// Whether the application lists workflows at all, apart from
		// whether their tables exist yet.
		"hasWorkflows": h.Workflows,
		"can":          map[string]any{"update": h.decision(r, h.Store.Can(r, principal(r), access.Update, access.Jobs))},
	})
}

// jobsRefused answers an action the job or run was not in a state for,
// and one that was done but not recorded.
func (h *Handlers) jobsRefused(r *web.Request, err error) *web.Response {
	if refused, ok := jobs.IsRefused(err); ok {
		h.flashError(r, h.text(r, refused.Message))
		return web.Back()
	}
	if _, ok := errors.AsType[*jobs.UnrecordedError](err); ok {
		h.flashError(r, h.text(r, i18n.M("server.jobs.unrecorded")))
		return web.Back()
	}
	return h.fail(r, err)
}

// retryJob pushes a failed job back onto its queue, or runs it at once on
// the sync connection, and says which, or that it cannot tell: the
// failure the page showed in the row, whose job ID it sends.
func (h *Handlers) retryJob(r *web.Request) *web.Response {
	if err := h.guard(r, access.Update, access.Jobs); err != nil {
		return h.fail(r, err)
	}
	row, err := strconv.ParseInt(r.PathValue("row"), 10, 64)
	if err != nil {
		return web.Abort(http.StatusNotFound)
	}
	f, err := jobs.Retry(r, principal(r), row, r.URL.Query().Get("id"))
	if retryErr, ok := errors.AsType[*jobs.RetryError](err); ok {
		// The error does not say whether the job was queued, or ran.
		h.flashError(r, h.text(r, i18n.M("server.jobs.retryUncertain", "title", f.Title, "ref", retryErr.Problem.Ref)))
		return web.Back()
	}
	switch {
	case errors.Is(err, jobs.ErrNotFound):
		return h.fail(r, err)
	case err != nil:
		return h.jobsRefused(r, err)
	case f.Unsettled:
		h.flashError(r, h.text(r, i18n.M("server.jobs.retriedUnsettled", "title", f.Title)))
	case f.Sync:
		h.flash(r, i18n.M("server.jobs.ranAgain", "title", f.Title))
	default:
		h.flash(r, i18n.M("server.jobs.retried", "title", f.Title))
	}
	return web.Back()
}

// dismissJob takes a failed job whose retry did not confirm off the list,
// with its retry's claim, once an administrator checked what became of
// it: the failure the page showed, with its job ID and the claim's token.
func (h *Handlers) dismissJob(r *web.Request) *web.Response {
	if err := h.guard(r, access.Update, access.Jobs); err != nil {
		return h.fail(r, err)
	}
	row, err := strconv.ParseInt(r.PathValue("row"), 10, 64)
	if err != nil {
		return web.Abort(http.StatusNotFound)
	}
	q := r.URL.Query()
	f, err := jobs.Dismiss(r, principal(r), row, q.Get("id"), q.Get("token"))
	if errors.Is(err, jobs.ErrNotFound) {
		return h.fail(r, err)
	}
	if err != nil {
		return h.jobsRefused(r, err)
	}
	h.flash(r, i18n.M("server.jobs.dismissed", "title", f.Title))
	return web.Back()
}

// cancelJob deletes a queued job before a worker takes it: the job the
// page showed in the row, whose ID it sends.
func (h *Handlers) cancelJob(r *web.Request) *web.Response {
	if err := h.guard(r, access.Update, access.Jobs); err != nil {
		return h.fail(r, err)
	}
	row, err := strconv.ParseInt(r.PathValue("row"), 10, 64)
	if err != nil {
		return web.Abort(http.StatusNotFound)
	}
	q, err := jobs.Cancel(r, principal(r), r.PathValue("connection"), row, r.URL.Query().Get("id"))
	if err != nil {
		return h.jobsRefused(r, err)
	}
	h.flash(r, i18n.M("server.jobs.cancelled", "title", q.Title))
	return web.Back()
}

// retryRun continues a failed workflow run.
func (h *Handlers) retryRun(r *web.Request) *web.Response {
	if !h.Workflows {
		return web.Abort(http.StatusNotFound)
	}
	if err := h.guard(r, access.Update, access.Jobs); err != nil {
		return h.fail(r, err)
	}
	run, err := jobs.RetryRun(r, principal(r), r.PathValue("id"))
	if err != nil {
		return h.jobsRefused(r, err)
	}
	h.flash(r, i18n.M("server.jobs.runRetried", "title", run.Title))
	return web.Back()
}

// cancelRun stops an unfinished workflow run.
func (h *Handlers) cancelRun(r *web.Request) *web.Response {
	if !h.Workflows {
		return web.Abort(http.StatusNotFound)
	}
	if err := h.guard(r, access.Update, access.Jobs); err != nil {
		return h.fail(r, err)
	}
	p := principal(r)
	reason := i18n.English(i18n.M("server.jobs.cancelReason", "name", p.Name))
	run, err := jobs.CancelRun(r, p, r.PathValue("id"), reason)
	if err != nil {
		return h.jobsRefused(r, err)
	}
	h.flash(r, i18n.M("server.jobs.runCancelled", "title", run.Title))
	return web.Back()
}

package adminui

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/cache"
	"go.laravel.com/inertia"
	"go.laravel.com/model"
	"go.laravel.com/rate"
	"go.laravel.com/web"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/i18n"
	"github.com/panniercms/pannier/internal/accounts"
	"github.com/panniercms/pannier/internal/api"
	"github.com/panniercms/pannier/internal/audit"
	"github.com/panniercms/pannier/internal/store"
)

// The Activity tool (ADR 0031) shows the activity log: every change the
// signed-in user may read, one line per changeset, and with @audit the
// events that are not changes (sign-ins, token use, schema applies,
// backups). Its filters live in the URL, so a link from a user, a token
// or a record opens it already filtered, and the export downloads what
// the filters show.

// activityLimits are the page sizes Activity offers, and activityLimit its
// default: the collection tables' own.
var activityLimits = []int{25, 50, 100}

const activityLimit = 50

// activityCountUpTo is where Activity stops counting entries. It pages with
// cursors (newer and older than an entry), which cost the same on the
// thousandth page as on the first, and counts for "Page 3 of 12": past
// this many, it says "more than", so a long log is never counted in full.
const activityCountUpTo = 10000

// report records an audit event. A failure to record is reported to the
// application's error handler, not to the person: signing in must not
// fail because the log could not be written.
func report(ctx context.Context, e audit.Event) {
	if _, err := audit.Record(ctx, e); err != nil {
		laravel.Report(ctx, err)
	}
}

// recordSignIn records a sign-in or a failed one. A failed sign-in names
// the user only when the email address belongs to one; otherwise it is an
// "unknown account", and the text typed is never stored, because people
// type passwords into the email field.
func recordSignIn(r *web.Request, email string, outcome audit.Outcome, reason string) {
	e := audit.Event{Event: audit.SignedIn, Outcome: outcome, Data: map[string]any{}}
	if outcome != audit.OK {
		e.Event = audit.SignInFailed
		e.Data["reason"] = reason
	}
	if u, err := accounts.FindUserByEmail(r, email); err == nil {
		e = e.Actor(u.Principal())
		e.Subject, e.SubjectID, e.Data["title"] = u.TableName(), u.ID, u.Name
	} else if outcome != audit.OK {
		e.Data["reason"] = "unknown_account"
		if reason == "throttled" {
			e.Data["throttled"] = true
		}
	}
	report(r, e)
}

// recordLockout records a throttled sign-in once per lockout: the first
// refused attempt of each lockout, not every request while it lasts.
func (h *Handlers) recordLockout(r *web.Request, email, key string, tooMany *rate.TooManyAttemptsError) {
	ttl := max(tooMany.RetryAfter, time.Second)
	first, err := cache.Add(r, "pannier-sign-in-lockout:"+key, true, ttl)
	if err != nil {
		laravel.Report(r, err)
		return
	}
	if first {
		recordSignIn(r, email, audit.Denied, "throttled")
	}
}

// recordDenied records a refused change to users, roles or the audit log.
func recordDenied(r *web.Request, action access.Action, subject, reason string) {
	report(r, audit.Event{
		Event: audit.AccessDenied, Outcome: audit.Denied, Subject: subject,
		Data: map[string]any{"action": string(action), "reason": reason, "path": r.URL.Path},
	}.Actor(principal(r)))
}

// actionOf names the action an admin request attempts, by its method.
func actionOf(r *web.Request) access.Action {
	switch r.Method {
	case http.MethodPost:
		return access.Create
	case http.MethodDelete:
		return access.Delete
	case http.MethodGet, http.MethodHead:
		return access.Read
	}
	return access.Update
}

func (h *Handlers) activity(r *web.Request) *web.Response {
	lb := h.labels(r)
	values := r.URL.Query()
	q, errs := api.ParseLogQuery(values)
	if len(errs) == 0 {
		// Back a page: the entries just newer than one (admin only).
		q.After = values.Get("after")
		if q.After != "" {
			q.Cursor = ""
		}
		if field, _ := q.Check(); field != "" {
			q.After = ""
		}
	}
	if len(errs) > 0 {
		// A bad link shows the newest activity rather than an error page.
		q = store.LogQuery{}
	}
	limit := activityLimit
	if n, err := strconv.Atoi(values.Get("limit")); err == nil && slices.Contains(activityLimits, n) {
		limit = n
	}
	q.Limit = limit
	p := principal(r)
	scope := h.Store.LogScope(r, p)
	if !scope.Any() {
		return h.fail(r, &store.DeniedError{Decision: access.Deny(i18n.M("server.access.noActivity"))})
	}
	page, err := h.Store.Log(r, p, q)
	if err != nil {
		return h.fail(r, err)
	}
	// Where the page is: how many entries there are, and how many are
	// newer than its first.
	first := ""
	if len(page.Data) > 0 && (q.Cursor != "" || q.After != "") {
		e := page.Data[0]
		first = audit.Cursor{At: e.CreatedAt, ID: e.ID}.String()
	}
	total, newer, err := h.Store.LogCount(r, p, q, first, activityCountUpTo)
	if err != nil {
		return h.fail(r, err)
	}

	collections := []map[string]any{}
	for _, c := range h.Store.Registry().Collections() {
		if slices.Contains(scope.Collections, c.Name) {
			option := h.fieldNames(r, lb, c)
			option["name"], option["label"], option["singular"], option["titleField"] = c.Name, lb.plural(c), lb.singular(c), c.TitleField
			collections = append(collections, option)
		}
	}
	groups := []string{"content", "publishing"}
	if scope.Media {
		groups = append(groups, "media")
	}
	if scope.Audit {
		groups = append(groups, "people", "auth", "schema")
	}
	if scope.Comments || scope.Workflows {
		groups = append(groups, "reviews")
	}
	if scope.SeesSubmissions() {
		groups = append(groups, "submissions")
	}
	people := []map[string]any{}
	var inactive []string // deactivated users among people
	if scope.Audit {
		users, err := accounts.ListUsers(r)
		if err != nil {
			return h.fail(r, err)
		}
		for _, u := range users {
			people = append(people, map[string]any{"value": "user:" + u.ID, "label": u.Name})
			if !u.Active() {
				inactive = append(inactive, u.ID)
			}
		}
	}

	// The users among the actors who are deactivated now, so the page
	// writes "Ada Lovelace (deactivated)" (ADR 0038).
	var actors []string
	for _, e := range page.Data {
		if e.Actor.Kind == access.User && e.Actor.ID != "" && !slices.Contains(actors, e.Actor.ID) {
			actors = append(actors, e.Actor.ID)
		}
	}
	deactivated, err := deactivatedUsers(r, actors)
	if err != nil {
		return h.fail(r, err)
	}
	for _, id := range inactive {
		if !slices.Contains(deactivated, id) {
			deactivated = append(deactivated, id)
		}
	}

	var next, prev any
	if page.NextCursor != "" {
		next = page.NextCursor
	}
	if page.PrevCursor != "" {
		prev = page.PrevCursor
	}
	return inertia.Render("Activity", inertia.Props{
		"deactivated": deactivated,
		"groups":      h.actionLabels(r, groupEntries(page.Data)),
		"nextCursor":  next,
		"prevCursor":  prev,
		"paging": map[string]any{
			"limit":  limit,
			"limits": activityLimits,
			"total":  total,
			"newer":  newer,
			// A count that reached activityCountUpTo is "at least".
			"upTo": activityCountUpTo,
		},
		"filters":     activityFilters(r),
		"labels":      h.filterLabels(r, q, page.Data),
		"collections": collections,
		"whatOptions": groups,
		"people":      people,
		"canAudit":    scope.Audit,
		// The "AI assisted" filter (ADR 0053), once AI has a key or a
		// link asks for it.
		"aiFilter": h.aiFilter(r),
	})
}

func (h *Handlers) activityExport(r *web.Request) *web.Response {
	values := r.URL.Query()
	format := values.Get("format")
	if format == "" {
		format = "csv"
	}
	q, errs := api.ParseLogQuery(values)
	if len(errs) > 0 || !slices.Contains(api.LogFormats, format) {
		return web.Abort(http.StatusBadRequest)
	}
	q.Cursor = ""
	if !h.Store.LogScope(r, principal(r)).Any() {
		return web.Abort(http.StatusForbidden)
	}
	return api.ExportLog(r, h.Store, principal(r), q, format)
}

// activityFilters returns the filters in the URL, as the page's form
// holds them.
func activityFilters(r *web.Request) map[string]any {
	q := r.URL.Query()
	out := map[string]any{}
	for _, k := range []string{"actor", "group", "subject", "subject_id", "since", "until", "event", "changeset", "cursor", "after", "limit"} {
		out[k] = q.Get(k)
	}
	out["failed"] = q.Get("failed") == "true" || q.Get("failed") == "1"
	out["ai"] = q.Get("ai") == "true" || q.Get("ai") == "1"
	return out
}

// filterLabels names the actor and record a link filtered by, which the
// page's selects cannot show: a token, or one record.
func (h *Handlers) filterLabels(r *web.Request, q store.LogQuery, entries []store.LogEntry) map[string]string {
	labels := map[string]string{}
	kind, id, _ := strings.Cut(q.Actor, ":")
	if id != "" {
		for _, e := range entries {
			if string(e.Actor.Kind) == kind && e.Actor.ID == id {
				labels["actor"] = e.Actor.Name
				break
			}
		}
		if labels["actor"] == "" {
			switch access.PrincipalKind(kind) {
			case access.User:
				if u, err := accounts.FindUser(r, id); err == nil {
					labels["actor"] = u.Name
				}
			case access.Token:
				if t, err := model.Query[accounts.Token]().WhereEq("id", id).First(r); err == nil {
					labels["actor"] = t.Name
				}
			}
		}
	}
	if q.SubjectID != "" {
		for _, e := range entries {
			if e.SubjectID == q.SubjectID && e.Title != "" {
				labels["record"] = e.Title
				break
			}
		}
	}
	return labels
}

// actionLabels names the record action of each group made by one (ADR
// 0050), in the person's language.
func (h *Handlers) actionLabels(r *web.Request, groups []map[string]any) []map[string]any {
	lb := h.labels(r)
	for _, g := range groups {
		if id, _ := g["action"].(string); id != "" {
			g["actionLabel"] = lb.text(access.ActionLabel(id))
		}
	}
	return groups
}

// groupEntries puts the versions of one changeset on one line, keeping
// the order; every audit event is a line of its own.
func groupEntries(entries []store.LogEntry) []map[string]any {
	groups := []map[string]any{}
	var current []store.LogEntry
	flush := func() {
		if len(current) == 0 {
			return
		}
		first := current[0]
		groups = append(groups, map[string]any{
			"key": first.ID, "kind": first.Kind, "changesetId": first.ChangesetID,
			"createdAt": first.CreatedAt, "actor": first.Actor, "via": first.Via, "ip": first.IP,
			"userAgent": first.UserAgent, "host": first.Host, "note": first.Note, "client": first.Client, "entries": current,
			"action": first.Action, "actionBy": first.ActionBy, "job": first.Job,
		})
		current = nil
	}
	for _, e := range entries {
		if len(current) > 0 && (e.Kind != "version" || current[0].Kind != "version" || e.ChangesetID != current[0].ChangesetID) {
			flush()
		}
		current = append(current, e)
		if e.Kind != "version" {
			flush()
		}
	}
	flush()
	return groups
}

// accountActivity returns the user's own recent sign-ins, which everyone
// may see on their Account page whatever their role (ADR 0031).
func accountActivity(r *web.Request, u *accounts.User) []audit.Event {
	events, err := audit.List(r, audit.Query{
		Events: []string{"auth.*"}, ActorKind: access.User, ActorID: u.ID, Limit: 10,
	})
	if err != nil && !errors.Is(err, context.Canceled) {
		laravel.Report(r, err)
	}
	// Signing someone else out everywhere is the administrator's action,
	// not one of their own sign-ins.
	events = slices.DeleteFunc(events, func(e audit.Event) bool {
		return e.Event == audit.SignedOutEverywhere && e.SubjectID != u.ID
	})
	if events == nil {
		events = []audit.Event{}
	}
	return events
}

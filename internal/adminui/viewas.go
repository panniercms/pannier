package adminui

import (
	"context"
	"net/http"
	"slices"
	"strings"

	"go.laravel.com/auth"
	"go.laravel.com/inertia"
	"go.laravel.com/web"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/i18n"
	"github.com/panniercms/pannier/internal/accounts"
	"github.com/panniercms/pannier/internal/audit"
	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/schema"
)

// "View as" (ADR 0043, section 4 and phase 4). A full-access administrator
// opens a user's access (what each role and rule gives them, with reasons),
// then "Open as" that user: the admin is shown as the user sees it, read
// only, under a banner, until "Stop viewing as". It needs nothing new in
// the store: each request is made as a principal built from the user. The
// administrator never acts as the user: every route that changes anything
// is refused, and the pages that hold the user's own secrets (their
// account, tokens and passkeys) and personal inbox are not shown.

// viewAsKey holds, in the session, the ID of the user being viewed as.
const viewAsKey = "pannier.viewAs"

// realUserKey carries the administrator in a request made as the user.
type realUserKey struct{}

// realUser returns the administrator of a request made as another user,
// or nil when the request is not simulated.
func realUser(ctx context.Context) *accounts.User {
	u, _ := ctx.Value(realUserKey{}).(*accounts.User)
	return u
}

// mayViewAs reports whether u may view the admin as someone else: a user
// whose role has full access.
func mayViewAs(ctx context.Context, u *accounts.User) bool {
	if u == nil {
		return false
	}
	role, err := accounts.FindRole(ctx, u.Role)
	return err == nil && role.Super
}

// viewing returns the user an administrator views the admin as, and the
// administrator; nil and nil when the session views as nobody, or no
// longer may (the administrator lost full access, the user is gone).
func (h *Handlers) viewing(r *web.Request) (shown, real *accounts.User) {
	if real := realUser(r.Context()); real != nil {
		return accounts.Current(r), real
	}
	if !r.HasSession() {
		return nil, nil
	}
	id, _ := r.Session().Get(viewAsKey).(string)
	if id == "" {
		return nil, nil
	}
	real = accounts.Current(r)
	if real == nil || real.ID == id || !mayViewAs(r, real) {
		return nil, nil
	}
	target, err := accounts.FindUser(r, id)
	if err != nil {
		return nil, nil
	}
	return &target, real
}

// viewAsRoutes are the routes a simulated request may take besides reading:
// signing out, stopping, three that only work something out for the form
// (the search preview, a page's path, where publishing moves pages), and
// the live preview (ADR 0032), which reads the record as the user and keeps
// the editor's values for its own token only, never in the store.
var viewAsRoutes = []string{"logout", "viewAs.stop", "seo", "tree.path", "moves", "preview.open", "preview.save"}

// viewAsHidden are the pages a simulated request may not read: the user's
// own account (tokens, passkeys, sign-ins), their notifications, and
// exports, which are audited as whoever downloads them.
var viewAsHidden = []string{"account", "notifications", "activity.export", "submissions.export", "submissions.person"}

// viewAs makes each request of a session that views as a user as that
// user, read-only. It runs last of Pannier's own steps, so the sign-in
// checks and the interface language are the administrator's.
type viewAs struct{ h *Handlers }

func (m viewAs) Handle(r *web.Request, next web.Next) *web.Response {
	if !r.HasSession() || r.Session().Get(viewAsKey) == nil {
		return next(r)
	}
	shown, real := m.h.viewing(r)
	if shown == nil {
		r.Session().Forget(viewAsKey)
		return next(r)
	}
	name := strings.TrimPrefix(r.Route().Name, "pannier.admin.")
	if slices.Contains(viewAsRoutes, name) {
		return next(r)
	}
	read := r.Method == http.MethodGet || r.Method == http.MethodHead
	hidden := slices.ContainsFunc(viewAsHidden, func(prefix string) bool { return name == prefix || strings.HasPrefix(name, prefix+".") })
	if !read || hidden {
		key := "server.viewAs.readOnly"
		if read {
			key = "server.viewAs.hidden"
		}
		message := m.h.text(r, i18n.M(key, "name", shown.Name))
		if r.ExpectsJSON() || r.Header.Get("X-Inertia") == "" && !read {
			return web.Fail(&web.Error{Status: http.StatusForbidden, Message: message})
		}
		m.h.flashError(r, message)
		if read {
			return web.Redirect(m.h.Path + "/")
		}
		return web.Back()
	}
	ctx := context.WithValue(auth.WithUser(r.Context(), shown), realUserKey{}, real)
	// Whatever a request records, it records as the administrator, viewing
	// as the user: never as the user, who did nothing.
	ctx = audit.WithViewing(ctx, audit.Viewing{Real: real.Principal(), ShownID: shown.ID, ShownName: shown.Name})
	return next(r.WithContext(ctx))
}

// sharedViewing is the banner's props, or nil when the session views as
// nobody.
func (h *Handlers) sharedViewing(r *web.Request) map[string]any {
	shown, real := h.viewing(r)
	if shown == nil {
		return nil
	}
	label := shown.Role
	if role, err := accounts.FindRole(r, shown.Role); err == nil {
		label = role.Label
	}
	return map[string]any{"id": shown.ID, "name": shown.Name, "roleLabel": label, "by": real.Name}
}

// startViewAs starts viewing the admin as the user, and records it.
func (h *Handlers) startViewAs(r *web.Request) *web.Response {
	target, err := h.viewAsTarget(r)
	if err != nil {
		return h.fail(r, err)
	}
	me := accounts.Current(r)
	r.Session().Put(viewAsKey, target.ID)
	report(r, audit.Event{
		Event: audit.AccessSimulated, Subject: target.TableName(), SubjectID: target.ID,
		Data: map[string]any{"title": target.Name, "role": target.Role},
	}.Actor(me.Principal()))
	return web.Redirect(h.Path + "/")
}

// stopViewAs ends viewing as a user and goes back to their access.
func (h *Handlers) stopViewAs(r *web.Request) *web.Response {
	shown, _ := h.viewing(r)
	r.Session().Forget(viewAsKey)
	if shown == nil {
		return web.Redirect(h.Path + "/")
	}
	h.flash(r, i18n.M("server.viewAs.stopped", "name", shown.Name))
	return web.Redirect(h.Path + "/view-as/" + shown.ID)
}

// viewAsTarget returns the user of the route when the signed-in user may
// view the admin as them.
func (h *Handlers) viewAsTarget(r *web.Request) (accounts.User, error) {
	me := accounts.Current(r)
	if !mayViewAs(r, me) {
		return accounts.User{}, &store.DeniedError{Decision: access.Deny(i18n.M("server.viewAs.notAllowed"))}
	}
	target, err := accounts.FindUser(r, r.PathValue("id"))
	if err != nil {
		return accounts.User{}, store.ErrNotFound
	}
	if target.ID == me.ID {
		return accounts.User{}, &store.DeniedError{Decision: access.Deny(i18n.M("server.viewAs.self"))}
	}
	return target, nil
}

// userAccess is a user's access, explained: every collection and tool,
// each action with whether it reaches no, own or every record and why,
// and the fields the user may not change, with the reason of each. It is
// what "View as" shows before "Open as".
func (h *Handlers) userAccess(r *web.Request) *web.Response {
	me := accounts.Current(r)
	if !mayViewAs(r, me) {
		return h.fail(r, &store.DeniedError{Decision: access.Deny(i18n.M("server.viewAs.notAllowed"))})
	}
	target, err := accounts.FindUser(r, r.PathValue("id"))
	if err != nil {
		return web.Abort(http.StatusNotFound)
	}
	p := target.Principal()
	label := target.Role
	super := false
	if role, err := accounts.FindRole(r, target.Role); err == nil {
		label, super = role.Label, role.Super
	}
	lb := h.labels(r)
	collections := []map[string]any{}
	for _, c := range h.Store.Registry().Collections() {
		entry, err := h.collectionAccess(r, lb, p, c)
		if err != nil {
			return h.fail(r, err)
		}
		collections = append(collections, entry)
	}
	tools := []map[string]any{}
	for _, tool := range []struct {
		subject string
		actions []access.Action
	}{
		{access.Media, []access.Action{access.Read, access.Create, access.Update, access.Delete}},
		{access.Users, []access.Action{access.Read, access.Create, access.Update, access.Delete}},
		{access.Roles, []access.Action{access.Read, access.Create, access.Update, access.Delete}},
		{access.Audit, []access.Action{access.Read}},
		{access.Mail, access.MailActions},
		{access.Workflows, access.WorkflowActions},
		{access.Webhooks, access.WebhookActions},
		{access.Calendars, access.CalendarActions},
		{access.Jobs, access.JobActions},
		{access.Dashboard, access.DashboardActions},
		{access.AI, access.AIActions},
		{access.Submissions, access.SubmissionActions},
	} {
		var actions []map[string]any
		for _, a := range tool.actions {
			d := h.Store.Can(r, p, a, tool.subject)
			actions = append(actions, map[string]any{"action": string(a), "allowed": d.Allowed, "reason": h.reason(r, d)})
		}
		tools = append(tools, map[string]any{"subject": tool.subject, "label": h.text(r, subjectMessage(tool.subject)), "actions": actions})
	}
	return inertia.Render("ViewAs", inertia.Props{
		"person": map[string]any{
			"id": target.ID, "name": target.Name, "email": target.ContactEmail(), "role": target.Role, "roleLabel": label,
			"super": super, "active": target.Active(), "service": target.IsService(),
		},
		"collections": collections,
		"tools":       tools,
		"canOpen":     target.ID != me.ID,
	})
}

// subjectMessage names one of Pannier's own subjects.
func subjectMessage(subject string) i18n.Message {
	m, _ := access.SubjectText(subject).(i18n.Message)
	return m
}

// collectionAccess is one collection's row of userAccess.
func (h *Handlers) collectionAccess(r *web.Request, lb labeller, p access.Principal, c *schema.Collection) (map[string]any, error) {
	view, err := h.Store.View(r, p, c.Name)
	if err != nil {
		return nil, err
	}
	reach := map[access.Reach]string{access.ReachNone: "none", access.ReachOwn: "own", access.ReachAll: "all"}
	actions := []map[string]any{}
	create := h.Store.Can(r, p, access.Create, c.Name)
	for _, rr := range view.Records {
		entry := map[string]any{
			"action": string(rr.Action), "allowed": rr.Decision.Allowed, "reach": reach[rr.Reach],
			"reason": h.reason(r, rr.Decision), "narrowed": rr.Rule != nil,
		}
		if rr.Rule != nil {
			entry["outside"] = h.reason(r, rr.Outside)
		}
		actions = append(actions, entry)
		if rr.Action == access.Read {
			actions = append(actions, map[string]any{"action": string(access.Create), "allowed": create.Allowed, "reach": map[bool]string{true: "all", false: "none"}[create.Allowed], "reason": h.reason(r, create)})
		}
	}
	fields := []map[string]any{}
	read := view.Reach(access.Read).Decision.Allowed
	for _, f := range view.Fields {
		if !read {
			break
		}
		fields = append(fields, map[string]any{
			"path": f.Path, "label": fieldPathLabel(lb, c, f.Path), "state": string(f.State),
			"application": f.Application, "reason": h.text(r, f.Reason),
		})
	}
	return map[string]any{
		"name": c.Name, "label": lb.plural(c), "drafts": c.Drafts, "single": c.Single,
		"actions": actions, "fields": fields,
	}, nil
}

// fieldPathLabel names a field rule path: "Sections › Caption".
func fieldPathLabel(lb labeller, c *schema.Collection, path string) string {
	parts := strings.Split(path, ".")
	f := c.Field(parts[0])
	if f == nil {
		return path
	}
	out := []string{lb.text(c.FieldLabel(f))}
	if len(parts) == 2 {
		for _, sf := range f.Fields {
			if sf.Name == parts[1] {
				out = append(out, lb.text(c.FieldLabel(sf)))
			}
		}
	}
	if len(parts) == 3 {
		for _, b := range f.Blocks {
			if b.Name != parts[1] {
				continue
			}
			out = append(out, lb.text(c.BlockLabel(b)))
			if sf := b.Field(parts[2]); sf != nil {
				out = append(out, lb.text(c.FieldLabel(sf)))
			}
		}
	}
	return strings.Join(out, " › ")
}

// viewAsPeople lists whom the signed-in user may view the admin as, for
// "View as…" on Roles: every other user, by name, with their role; nil for
// anyone who may not.
func (h *Handlers) viewAsPeople(r *web.Request) []map[string]any {
	me := accounts.Current(r)
	if realUser(r.Context()) != nil || !mayViewAs(r, me) {
		return nil
	}
	users, err := accounts.ListUsers(r)
	if err != nil {
		return nil
	}
	out := []map[string]any{}
	for _, u := range users {
		if u.ID == me.ID {
			continue
		}
		out = append(out, map[string]any{"id": u.ID, "name": u.Name, "role": u.Role, "active": u.Active()})
	}
	return out
}

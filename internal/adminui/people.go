package adminui

import (
	"errors"
	"net/http"
	"slices"
	"strings"

	"go.laravel.com/auth"
	"go.laravel.com/hash"
	"go.laravel.com/inertia"
	"go.laravel.com/web"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/i18n"
	"github.com/panniercms/pannier/internal/accounts"
	"github.com/panniercms/pannier/internal/store"

	"github.com/panniercms/pannier/internal/jsonbody"
)

// The people pages manage users, roles and API tokens. Besides the
// permission on @users or @roles, each change must stay within the actor's
// own role: nobody can give, edit or remove a role that may do more than
// theirs, so a permission to manage users never becomes a way to gain
// more access.

// guard returns a DeniedError unless the signed-in user may act on subject.
//
// A refused change to users or roles is recorded as access.denied (ADR
// 0031): it is what a security review asks for.
func (h *Handlers) guard(r *web.Request, action access.Action, subject string) error {
	if d := h.Store.Can(r, principal(r), action, subject); !d.Allowed {
		if action != access.Read {
			recordDenied(r, action, subject, d.Reason)
		}
		return &store.DeniedError{Decision: d}
	}
	return nil
}

// within returns a DeniedError unless the actor's role covers every one of
// the given roles, and records the refusal.
func within(r *web.Request, roles ...access.RoleDef) error {
	err := covers(r, roles...)
	var denied *store.DeniedError
	if errors.As(err, &denied) {
		subject := access.Users
		if strings.Contains(r.URL.Path, "/roles") {
			subject = access.Roles
		}
		recordDenied(r, actionOf(r), subject, denied.Decision.Reason)
	}
	return err
}

// covers is within without the record, for pages that only ask what the
// actor could do.
func covers(r *web.Request, roles ...access.RoleDef) error {
	policy, err := accounts.LoadPolicy(r)
	if err != nil {
		return err
	}
	mine, ok := policy.Role(principal(r).Role)
	for _, role := range roles {
		if !ok || !mine.Covers(role) {
			label := role.Label
			if label == "" {
				label = string(role.Name)
			}
			return &store.DeniedError{Decision: access.Deny(i18n.M("server.roles.allowsMore", "role", label))}
		}
	}
	return nil
}

// withinNamed is within for role names. Unknown names are left to the
// accounts package to report as a field error.
func withinNamed(r *web.Request, names ...string) error {
	policy, err := accounts.LoadPolicy(r)
	if err != nil {
		return err
	}
	var roles []access.RoleDef
	for _, n := range names {
		if role, ok := policy.Role(access.Role(n)); ok {
			roles = append(roles, role)
		}
	}
	return within(r, roles...)
}

func (h *Handlers) decision(r *web.Request, d access.Decision) map[string]any {
	return map[string]any{"allowed": d.Allowed, "reason": h.reason(r, d)}
}

func (h *Handlers) decisions(r *web.Request, subject string) map[string]any {
	p := principal(r)
	out := map[string]any{}
	for _, a := range access.Actions {
		out[string(a)] = h.decision(r, h.Store.Can(r, p, a, subject))
	}
	return out
}

// roleOptions lists the roles that users and tokens may have, marking the
// ones the actor may give. The Public role is never one of them.
func roleOptions(r *web.Request) ([]map[string]any, error) {
	roles, err := accounts.ListRoles(r)
	if err != nil {
		return nil, err
	}
	out := make([]map[string]any, 0, len(roles))
	for _, role := range roles {
		if !accounts.NotAssignable(access.Role(role.Name)).IsZero() {
			continue
		}
		def := role.Def()
		out = append(out, map[string]any{
			"name": role.Name, "label": role.Label, "description": role.Description,
			"assignable": covers(r, def) == nil,
			// The content locales the role writes (ADR 0029), shown on the
			// invite form as a reminder: none is every locale.
			"locales": orEmpty(def.Locales), "super": def.Super,
			// What a token of the role may be narrowed to (ADR 0031).
			"permissions": def.Permissions,
		})
	}
	return out, nil
}

// --- Users -----------------------------------------------------------------

// userInput is the Users form. It sets no password: administrators never
// know another person's password, and send a reset link instead (ADR 0038,
// section 2).
type userInput struct {
	Name  string `json:"name"`
	Email string `json:"email"`
	Role  string `json:"role"`
	// Language is the user's admin language (ADR 0036): "" for
	// "Automatic", left out to keep it as it is.
	Language *string `json:"language"`
}

// language checks the input's language: nil when left out.
func (h *Handlers) inputLanguage(in userInput) (*string, error) {
	if in.Language == nil {
		return nil, nil
	}
	tag, err := h.checkLanguage(*in.Language)
	return &tag, err
}

func (h *Handlers) users(r *web.Request) *web.Response { return h.usersPage(r, nil, nil) }

func (h *Handlers) newUser(r *web.Request) *web.Response {
	if err := h.guard(r, access.Create, access.Users); err != nil {
		return h.fail(r, err)
	}
	// ?kind=service opens the service account form (ADR 0031).
	return h.usersPage(r, nil, map[string]any{"user": nil, "tokens": []any{}, "service": r.URL.Query().Get("kind") == "service"})
}

func (h *Handlers) editUser(r *web.Request) *web.Response {
	u, err := accounts.FindUser(r, r.PathValue("id"))
	if err != nil {
		return h.fail(r, err)
	}
	tokens, err := accounts.ListTokens(r, u.ID)
	if err != nil {
		return h.fail(r, err)
	}
	props := userProps(r, u)
	// What the user's menu offers (ADR 0038): changing them needs a role
	// that covers theirs, and the Deactivate dialog names the schedules
	// that will not run.
	props["manageable"] = withinRole(r, u.Role)
	// Their passkeys, which an administrator may remove (a lost device),
	// and whether they still have a password (ADR 0038, phase 2a).
	if props["passkeys"], err = passkeyList(r, u.ID); err != nil {
		return h.fail(r, err)
	}
	props["hasPassword"] = u.HasPassword()
	// Whether they have a second factor, which an administrator may remove
	// (ADR 0038, phase 2b); never the secret.
	if props["secondFactor"], err = accounts.HasSecondFactor(r, u.ID); err != nil {
		return h.fail(r, err)
	}
	if props["schedules"], err = pendingSchedules(r, u); err != nil {
		return h.fail(r, err)
	}
	// What they own, for Transfer records… and the delete dialog (ADR
	// 0043), and whom it can go to.
	if props["owned"], err = h.ownedRecords(r, u.ID); err != nil {
		return h.fail(r, err)
	}
	if props["owners"], err = ownerOptions(r, u.ID); err != nil {
		return h.fail(r, err)
	}
	return h.usersPage(r, &u, map[string]any{"user": props, "tokens": tokenProps(r, tokens)})
}

// withinRole reports whether the actor's role covers the named role.
func withinRole(r *web.Request, name string) bool {
	policy, err := accounts.LoadPolicy(r)
	if err != nil {
		return false
	}
	role, ok := policy.Role(access.Role(name))
	return ok && covers(r, role) == nil
}

// usersPage renders Users: the list of the users with the status the
// filter chooses (ADR 0038), and the selected user, if any.
func (h *Handlers) usersPage(r *web.Request, selectedUser *accounts.User, selected map[string]any) *web.Response {
	if err := h.guard(r, access.Read, access.Users); err != nil {
		return h.fail(r, err)
	}
	status := userStatus(r, selectedUser)
	if selected != nil && selected["invite"] != nil && r.URL.Query().Get("status") == "" {
		status = accounts.StatusInvited
	}
	var list []accounts.User
	invites := []map[string]any{}
	if status == accounts.StatusInvited {
		pending, err := accounts.PendingInvites(r)
		if err != nil {
			return h.fail(r, err)
		}
		for _, l := range pending {
			invites = append(invites, h.inviteProps(r, l))
		}
	} else {
		var err error
		if list, err = accounts.ListUsersWith(r, status); err != nil {
			return h.fail(r, err)
		}
	}
	statuses, err := statusOptions(r)
	if err != nil {
		return h.fail(r, err)
	}
	roles, err := roleOptions(r)
	if err != nil {
		return h.fail(r, err)
	}
	// "No two-step sign-in" next to people whose role requires it and who
	// have not set it up yet (ADR 0038, note of 2026-12-11).
	missing, err := h.missingSecondFactor(r)
	if err != nil {
		return h.fail(r, err)
	}
	users := make([]map[string]any, 0, len(list))
	for _, u := range list {
		props := userProps(r, u)
		props["missingSecondFactor"] = missing[u.ID]
		if !u.Active() {
			props["deactivatedBy"] = deactivatedBy(r, u)
		}
		users = append(users, props)
	}
	if selected != nil && selectedUser != nil && !selectedUser.Active() {
		selected["user"].(map[string]any)["deactivatedBy"] = deactivatedBy(r, *selectedUser)
	}
	return inertia.Render("Users", inertia.Props{
		"users": users, "roles": roles, "selected": optional(selected), "can": h.decisions(r, access.Users),
		"languages": h.languageOptions(), "status": string(status), "statuses": statuses, "invites": invites,
		// Whether invites and reset links can be emailed, or only shown to
		// copy (ADR 0038).
		"mail": h.MailReady(r),
		// What the token form offers, for service accounts (ADR 0031).
		"tokenForm": h.tokenForm(r),
	})
}

// optional returns m, or an untyped nil when m is nil. Inertia resolves a map
// prop as nested props, so a nil map reaches the page as {} instead of null.
func optional(m map[string]any) any {
	if m == nil {
		return nil
	}
	return m
}

func userProps(r *web.Request, u accounts.User) map[string]any {
	language := ""
	if u.Language != nil {
		language = *u.Language
	}
	return map[string]any{
		"id": u.ID, "name": u.Name, "email": u.ContactEmail(), "role": u.Role, "language": language,
		"isSelf": u.ID == principal(r).ID, "createdAt": u.CreatedAt, "deactivatedAt": u.DeactivatedAt,
		"service": u.IsService(),
	}
}

func (h *Handlers) updateUser(r *web.Request) *web.Response {
	in, err := jsonbody.Decode[userInput](r)
	if err != nil {
		return web.Abort(http.StatusBadRequest)
	}
	if err := h.guard(r, access.Update, access.Users); err != nil {
		return h.fail(r, err)
	}
	u, err := accounts.FindUser(r, r.PathValue("id"))
	if err != nil {
		return h.fail(r, err)
	}
	if err := withinNamed(r, u.Role, in.Role); err != nil {
		return h.fail(r, err)
	}
	language, err := h.inputLanguage(in)
	if err != nil {
		return h.fail(r, err)
	}
	if _, err := accounts.UpdateUser(r, principal(r), u.ID, accounts.UserChanges{
		Name: in.Name, Email: in.Email, Role: access.Role(in.Role), Language: language,
	}); err != nil {
		return h.fail(r, err)
	}
	h.flash(r, i18n.M("server.users.saved"))
	return web.Back()
}

func (h *Handlers) destroyUser(r *web.Request) *web.Response {
	if err := h.guard(r, access.Delete, access.Users); err != nil {
		return h.fail(r, err)
	}
	u, err := accounts.FindUser(r, r.PathValue("id"))
	if err != nil {
		return h.fail(r, err)
	}
	if u.ID == principal(r).ID {
		return h.deleteSelf(r, u)
	}
	if err := withinNamed(r, u.Role); err != nil {
		return h.fail(r, err)
	}
	// Their records go where the dialog chose (ADR 0043).
	if err := h.deleteWithRecords(r, u); err != nil {
		return h.fail(r, err)
	}
	h.flash(r, i18n.M("server.users.removed", "user", u.Name))
	return web.Redirect(h.Path + "/users")
}

// destroyAccount lets the signed-in user delete their own account from the
// Account page, if their role may delete users.
func (h *Handlers) destroyAccount(r *web.Request) *web.Response {
	if err := h.guard(r, access.Delete, access.Users); err != nil {
		return h.fail(r, err)
	}
	return h.deleteSelf(r, *accounts.Current(r))
}

// deleteSelf deletes the signed-in user's own account. The accounts package
// refuses when they are the only administrator. Afterwards the session ends
// and they land on the sign-in page.
func (h *Handlers) deleteSelf(r *web.Request, u accounts.User) *web.Response {
	shown := h.language(r)
	if err := h.deleteWithRecords(r, u); err != nil {
		return h.fail(r, err)
	}
	if err := auth.Logout(r); err != nil {
		return web.Fail(err)
	}
	// In the language of the page it lands on, the sign-in page's.
	r.Session().Flash("pannier.status", h.Languages.Render(h.guestLanguage(r).Tag, i18n.M("server.account.deleted")))
	return h.redirectIn(shown, h.guestLanguage(r), h.Path+"/login")
}

func (h *Handlers) revokeUserToken(r *web.Request) *web.Response {
	if err := h.guard(r, access.Update, access.Users); err != nil {
		return h.fail(r, err)
	}
	u, err := accounts.FindUser(r, r.PathValue("id"))
	if err != nil {
		return h.fail(r, err)
	}
	if err := withinNamed(r, u.Role); err != nil {
		return h.fail(r, err)
	}
	return h.revoke(r, u)
}

// --- Roles -----------------------------------------------------------------

type roleInput struct {
	Name        string                     `json:"name"`
	Label       string                     `json:"label"`
	Description string                     `json:"description"`
	Super       bool                       `json:"super"`
	Permissions map[string][]access.Action `json:"permissions"`
	// Locales are the content locales the role may write (ADR 0029):
	// empty for every one, left out to keep them as they are.
	Locales *[]string `json:"locales"`
	// Fields are the role's field rules (ADR 0043): collection to field
	// paths and "read" or "hidden"; left out to keep them as they are.
	Fields *map[string]access.FieldRules `json:"fields"`
	// RequireSecondFactor is "Require two-step sign-in" (ADR 0038, note of
	// 2026-12-11); left out to keep it as it is.
	RequireSecondFactor *bool `json:"require_second_factor"`
}

// fields returns Fields: nil when left out, else the rules, perhaps none.
func (in roleInput) fields() map[string]access.FieldRules {
	if in.Fields == nil {
		return nil
	}
	if *in.Fields == nil {
		return map[string]access.FieldRules{}
	}
	return *in.Fields
}

// locales returns Locales: nil when left out, else a list, perhaps empty.
func (in roleInput) locales() []string {
	if in.Locales == nil {
		return nil
	}
	return append([]string{}, *in.Locales...)
}

func (in roleInput) accounts() accounts.RoleInput {
	return accounts.RoleInput{
		Name: in.Name, Label: in.Label, Description: in.Description, Super: in.Super, Permissions: in.Permissions,
		Locales: in.locales(), Fields: in.fields(), RequireSecondFactor: in.RequireSecondFactor,
	}
}

func (in roleInput) def() access.RoleDef {
	return access.RoleDef{Name: access.Role(in.Name), Label: in.Label, Super: in.Super, Permissions: in.Permissions, Locales: in.locales(), Fields: in.fields()}.Normalize()
}

// checkFields refuses field rules that name no field, hide what may not be
// hidden, or lock a required field of a role that creates (ADR 0043).
func (h *Handlers) checkFields(def access.RoleDef) error {
	if errs := h.Store.CheckRoleFields(def); len(errs) > 0 {
		return store.NewInvalidError(errs)
	}
	return nil
}

// checkLocales refuses a locale that is not one of the application's.
func (h *Handlers) checkLocales(in roleInput) error {
	for _, code := range in.locales() {
		if _, ok := h.Store.Registry().Locale(code); !ok {
			var errs i18n.Problems
			errs.Add("locales", i18n.M("server.roles.unknownLocale", "locale", code, "locales", strings.Join(h.Store.Registry().LocaleCodes(), ", ")))
			return store.NewInvalidError(errs)
		}
	}
	return nil
}

func (h *Handlers) roles(r *web.Request) *web.Response { return h.rolesPage(r, nil) }

func (h *Handlers) newRole(r *web.Request) *web.Response {
	if err := h.guard(r, access.Create, access.Roles); err != nil {
		return h.fail(r, err)
	}
	return h.rolesPage(r, map[string]any{"role": nil})
}

func (h *Handlers) editRole(r *web.Request) *web.Response {
	role, err := accounts.FindRole(r, r.PathValue("name"))
	if err != nil {
		return h.fail(r, err)
	}
	return h.rolesPage(r, map[string]any{"role": roleProps(role, nil)})
}

func (h *Handlers) rolesPage(r *web.Request, selected map[string]any) *web.Response {
	if err := h.guard(r, access.Read, access.Roles); err != nil {
		return h.fail(r, err)
	}
	list, err := accounts.ListRoles(r)
	if err != nil {
		return h.fail(r, err)
	}
	usage, err := accounts.RoleUsage(r)
	if err != nil {
		return h.fail(r, err)
	}
	roles := make([]map[string]any, 0, len(list))
	without, err := accounts.WithoutSecondFactor(r)
	if err != nil {
		return h.fail(r, err)
	}
	for _, role := range list {
		props := roleProps(role, usage)
		props["editable"] = covers(r, role.Def()) == nil
		// How many of its people have no second factor yet: turning
		// "Require two-step sign-in" on sends them to set one up.
		n := 0
		for _, name := range without {
			if name == role.Name {
				n++
			}
		}
		props["withoutSecondFactor"] = n
		roles = append(roles, props)
		if selected != nil && selected["role"] != nil && role.Name == r.PathValue("name") {
			selected["role"] = props
		}
	}
	subjects := h.permissionSubjects(r)
	return inertia.Render("Roles", inertia.Props{
		"roles": roles, "subjects": subjects, "selected": optional(selected), "can": h.decisions(r, access.Roles),
		"people": h.viewAsPeople(r),
	})
}

// permissionSubjects are the rows of the permission matrix: "Every
// collection", each collection, media, then Pannier's own subjects. Roles
// and token scopes share it. drafts says whether publish and preview apply
// to a subject: every collection with drafts, and "Every collection",
// which covers them.
func (h *Handlers) permissionSubjects(r *web.Request) []map[string]any {
	lb := h.labels(r)
	// owned says the subject's records have owners, so its actions may be
	// given for own records only (ADR 0043): collections, not a single one.
	subjects := []map[string]any{{"name": access.AllCollections, "label": h.text(r, i18n.M("server.roles.subject.all")), "group": "content", "drafts": true, "owned": true}}
	for _, c := range h.Store.Registry().Collections() {
		// The fields a role's rules may restrict (ADR 0043).
		subjects = append(subjects, map[string]any{"name": c.Name, "label": lb.plural(c), "group": "content", "drafts": c.Drafts, "owned": !c.Single, "fields": h.matrixFields(lb, c)})
	}
	subjects = append(subjects, map[string]any{"name": access.Media, "label": h.text(r, i18n.M("server.roles.subject.media")), "group": "content", "drafts": false})
	subjects = append(subjects,
		map[string]any{"name": access.Users, "label": h.text(r, i18n.M("server.roles.subject.users")), "group": "system", "drafts": false},
		map[string]any{"name": access.Roles, "label": h.text(r, i18n.M("server.roles.subject.roles")), "group": "system", "drafts": false},
		map[string]any{"name": access.Audit, "label": h.text(r, i18n.M("server.roles.subject.audit")), "group": "system", "drafts": false},
		map[string]any{"name": access.Mail, "label": h.text(r, i18n.M("server.roles.subject.mail")), "group": "system", "drafts": false},
		map[string]any{"name": access.Workflows, "label": h.text(r, i18n.M("server.roles.subject.workflows")), "group": "system", "drafts": false},
		map[string]any{"name": access.Webhooks, "label": h.text(r, i18n.M("server.roles.subject.webhooks")), "group": "system", "drafts": false},
		map[string]any{"name": access.Calendars, "label": h.text(r, i18n.M("server.roles.subject.calendars")), "group": "system", "drafts": false},
		map[string]any{"name": access.Jobs, "label": h.text(r, i18n.M("server.roles.subject.jobs")), "group": "system", "drafts": false},
		map[string]any{"name": access.Releases, "label": h.text(r, i18n.M("server.roles.subject.releases")), "group": "system", "drafts": false},
		map[string]any{"name": access.Dashboard, "label": h.text(r, i18n.M("server.roles.subject.dashboard")), "group": "system", "drafts": false},
	)
	subjects = append(subjects, h.submissionSubjects(r)...)
	subjects = append(subjects, h.actionSubjects(r)...)
	// AI in the editor (ADR 0053): one row, Use, which full access does
	// not include.
	return append(subjects, map[string]any{"name": access.AI, "label": h.text(r, i18n.M("server.roles.subject.ai")), "group": "ai", "drafts": false})
}

// actionSubjects are the Roles editor's rows under Actions (ADR 0050):
// every action, then each by its label and collection, so an
// administrator can take one away from a role without code.
func (h *Handlers) actionSubjects(r *web.Request) []map[string]any {
	if h.Actions == nil {
		return nil
	}
	lb := h.labels(r)
	out := []map[string]any{{"name": access.RecordActions, "label": h.text(r, i18n.M("server.roles.subject.actions")), "group": "actions", "drafts": false}}
	for _, c := range h.Store.Registry().Collections() {
		for _, a := range h.Actions.Of(r, systemReader, c.Name) {
			out = append(out, map[string]any{
				"name": access.RecordActionOf(a.ID), "group": "actions", "drafts": false,
				"label": h.text(r, i18n.M("server.roles.subject.action", "action", a.Label, "collection", lb.plural(c))),
			})
		}
	}
	return out
}

func roleProps(role accounts.RoleRecord, usage map[string]int) map[string]any {
	d := role.Def()
	return map[string]any{
		"name": role.Name, "label": d.Label, "description": d.Description, "super": d.Super,
		"permissions": d.Permissions, "users": usage[role.Name], "builtIn": slices.Contains(
			[]access.Role{access.Admin, access.Editor, access.Viewer, access.Public}, d.Name),
		"public": d.Name == access.Public, "locales": orEmpty(d.Locales),
		"fields": fieldsOrEmpty(d.Fields), "requireSecondFactor": role.RequireSecondFactor,
	}
}

// fieldsOrEmpty is a role's field rules for the admin: an object, never
// null.
func fieldsOrEmpty(fields map[string]access.FieldRules) map[string]access.FieldRules {
	if fields == nil {
		return map[string]access.FieldRules{}
	}
	return fields
}

func (h *Handlers) storeRole(r *web.Request) *web.Response {
	in, err := jsonbody.Decode[roleInput](r)
	if err != nil {
		return web.Abort(http.StatusBadRequest)
	}
	if err := h.guard(r, access.Create, access.Roles); err != nil {
		return h.fail(r, err)
	}
	if err := h.checkLocales(in); err != nil {
		return h.fail(r, err)
	}
	if err := h.checkFields(in.def()); err != nil {
		return h.fail(r, err)
	}
	if err := within(r, in.def()); err != nil {
		return h.fail(r, err)
	}
	role, err := accounts.CreateRole(r, principal(r), in.accounts())
	if err != nil {
		return h.fail(r, err)
	}
	h.flash(r, i18n.M("server.roles.created", "role", role.Label))
	return web.Redirect(h.Path + "/roles/" + role.Name)
}

// duplicateRole creates a role with the permissions, locales and
// description of another, named "<name>-copy" (or "-copy-2" and so on) and
// labelled "<label> (copy)" in the person's language, and opens it. It is
// an ordinary new role: the same permission check, the same check that the
// person's own role covers it, and a version, as one made with the form.
func (h *Handlers) duplicateRole(r *web.Request) *web.Response {
	if err := h.guard(r, access.Create, access.Roles); err != nil {
		return h.fail(r, err)
	}
	role, err := accounts.FindRole(r, r.PathValue("name"))
	if err != nil {
		return h.fail(r, err)
	}
	if err := within(r, role.Def()); err != nil {
		return h.fail(r, err)
	}
	copied, err := accounts.DuplicateRole(r, principal(r), role.Name, h.Languages.CopyTitle(h.language(r).Tag))
	if err != nil {
		return h.fail(r, err)
	}
	h.flash(r, i18n.M("server.roles.duplicated", "role", copied.Label))
	return web.Redirect(h.Path + "/roles/" + copied.Name)
}

func (h *Handlers) updateRole(r *web.Request) *web.Response {
	in, err := jsonbody.Decode[roleInput](r)
	if err != nil {
		return web.Abort(http.StatusBadRequest)
	}
	if err := h.guard(r, access.Update, access.Roles); err != nil {
		return h.fail(r, err)
	}
	current, err := accounts.FindRole(r, r.PathValue("name"))
	if err != nil {
		return h.fail(r, err)
	}
	in.Name = current.Name
	if err := h.checkLocales(in); err != nil {
		return h.fail(r, err)
	}
	if in.Locales == nil {
		// A form without locales keeps the role's, also for the check below.
		kept := append([]string{}, current.Locales.V...)
		in.Locales = &kept
	}
	if in.Fields == nil {
		kept := current.Def().Fields
		in.Fields = &kept
	}
	if err := h.checkFields(in.def()); err != nil {
		return h.fail(r, err)
	}
	if err := within(r, current.Def(), in.def()); err != nil {
		return h.fail(r, err)
	}
	if _, err := accounts.UpdateRole(r, principal(r), current.Name, in.accounts()); err != nil {
		return h.fail(r, err)
	}
	h.flash(r, i18n.M("server.roles.saved"))
	return web.Back()
}

func (h *Handlers) destroyRole(r *web.Request) *web.Response {
	if err := h.guard(r, access.Delete, access.Roles); err != nil {
		return h.fail(r, err)
	}
	role, err := accounts.FindRole(r, r.PathValue("name"))
	if err != nil {
		return h.fail(r, err)
	}
	if err := within(r, role.Def()); err != nil {
		return h.fail(r, err)
	}
	if err := accounts.DeleteRole(r, principal(r), role.Name); err != nil {
		return h.fail(r, err)
	}
	h.flash(r, i18n.M("server.roles.deleted", "role", role.Label))
	return web.Redirect(h.Path + "/roles")
}

// --- Your account ----------------------------------------------------------

type accountInput struct {
	Name            string `json:"name"`
	Email           string `json:"email"`
	Password        string `json:"password"`
	CurrentPassword string `json:"current_password"`
}

func (h *Handlers) account(r *web.Request) *web.Response {
	u := accounts.Current(r)
	tokens, err := accounts.ListTokens(r, u.ID)
	if err != nil {
		return h.fail(r, err)
	}
	roles, err := roleOptions(r)
	if err != nil {
		return h.fail(r, err)
	}
	passkeys, err := h.accountPasskeys(r, u)
	if err != nil {
		return h.fail(r, err)
	}
	secondFactor, err := h.accountSecondFactor(r, u)
	if err != nil {
		return h.fail(r, err)
	}
	user := userProps(r, *u)
	// What you own, for the delete dialog (ADR 0043).
	if user["owned"], err = h.ownedRecords(r, u.ID); err != nil {
		return h.fail(r, err)
	}
	if user["owners"], err = ownerOptions(r, u.ID); err != nil {
		return h.fail(r, err)
	}
	return inertia.Render("Account", inertia.Props{
		"user": user, "tokens": tokenProps(r, tokens), "roles": roles, "signIns": accountActivity(r, u),
		"passkeys": passkeys, "secondFactor": secondFactor,
		"tokenForm": h.tokenForm(r),
		"canDelete": h.Store.Can(r, principal(r), access.Delete, access.Users).Allowed,
		// The language picker: what "Automatic" gives now, and the choices.
		"languages": h.languageOptions(), "automaticLanguage": h.Languages.Automatic(r.Header.Get("Accept-Language")).Tag,
	})
}

func (h *Handlers) updateAccount(r *web.Request) *web.Response {
	in, err := jsonbody.Decode[accountInput](r)
	if err != nil {
		return web.Abort(http.StatusBadRequest)
	}
	u := accounts.Current(r)
	// Changing how you sign in needs your current password, so a session
	// left open on a shared computer cannot take the account over. Someone
	// without a password (ADR 0038) proves who they are with a passkey
	// instead, in the last 5 minutes.
	if in.Password != "" || !strings.EqualFold(strings.TrimSpace(in.Email), u.Email) {
		switch {
		case !u.HasPassword() && confirmedUntil(r, u).IsZero():
			return web.Invalid("current_password", h.text(r, i18n.M("server.passkeys.confirmFirst")))
		case u.HasPassword() && !hash.Check(in.CurrentPassword, u.Password):
			return web.Invalid("current_password", h.text(r, i18n.M("server.account.currentPassword")))
		}
	}
	saved, err := accounts.UpdateUser(r, principal(r), u.ID, accounts.UserChanges{
		Name: in.Name, Email: in.Email, Password: in.Password, Role: access.Role(u.Role),
	})
	if err != nil {
		return h.fail(r, err)
	}
	// The owner hears of a new password, and the old address of a new
	// address: the usual first step of taking an account over (ADR 0038).
	if in.Password != "" {
		// The new password's fingerprint ends every session, this one too;
		// this browser signs in again under it, as auth.UpdatePassword does.
		if err := auth.Login(r, &saved, false); err != nil {
			return web.Fail(err)
		}
		accounts.StampSession(r.Session(), &saved)
		markConfirmed(r, &saved)
		h.notify(r, NewNotice(r, NoticePasswordChanged, saved))
	}
	if saved.Email != u.Email {
		n := NewNotice(r, NoticeEmailChanged, saved)
		n.To, n.NewEmail = u.Email, MaskEmail(saved.Email)
		h.notify(r, n)
	}
	h.flash(r, i18n.M("server.account.saved"))
	return web.Back()
}

// missingSecondFactor returns the IDs of the people whose role requires
// two-step sign-in and who have not set it up (ADR 0038, note of
// 2026-12-11), for Users' note. It reads nothing more when no role
// requires it.
func (h *Handlers) missingSecondFactor(r *web.Request) (map[string]bool, error) {
	roles, err := accounts.ListRoles(r)
	if err != nil {
		return nil, err
	}
	required := map[string]bool{}
	for _, role := range roles {
		if role.RequireSecondFactor {
			required[role.Name] = true
		}
	}
	if len(required) == 0 {
		return map[string]bool{}, nil
	}
	without, err := accounts.WithoutSecondFactor(r)
	if err != nil {
		return nil, err
	}
	out := map[string]bool{}
	for id, role := range without {
		if required[role] {
			out[id] = true
		}
	}
	return out, nil
}

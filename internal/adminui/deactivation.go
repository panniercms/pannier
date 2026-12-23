package adminui

import (
	"net/http"
	"slices"

	"go.laravel.com/db"
	"go.laravel.com/web"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/i18n"
	"github.com/panniercms/pannier/internal/accounts"
	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/internal/version"

	"github.com/panniercms/pannier/internal/jsonbody"
)

// Deactivating, reactivating and signing people out everywhere (ADR 0038,
// sections 4 and 5). On Users each needs @users update and a role that
// covers the user's, as other changes to a user do; on Account anyone
// signed in may sign out their other devices.

// manageUser returns the user named by the {id} path value when the
// signed-in user may change them, or an error for h.fail.
func (h *Handlers) manageUser(r *web.Request) (accounts.User, error) {
	if err := h.guard(r, access.Update, access.Users); err != nil {
		return accounts.User{}, err
	}
	u, err := accounts.FindUser(r, r.PathValue("id"))
	if err != nil {
		return accounts.User{}, err
	}
	return u, withinNamed(r, u.Role)
}

// deactivateInput is the Deactivate dialog: Notify is "Tell them by
// email", off by default (ADR 0038, section 6).
type deactivateInput struct {
	Notify bool `json:"notify"`
}

func (h *Handlers) deactivateUser(r *web.Request) *web.Response {
	var in deactivateInput
	if r.ContentLength > 0 {
		var err error
		if in, err = jsonbody.Decode[deactivateInput](r); err != nil {
			return web.Abort(http.StatusBadRequest)
		}
	}
	u, err := h.manageUser(r)
	if err != nil {
		return h.fail(r, err)
	}
	wasActive := u.Active()
	if u, err = accounts.DeactivateUser(r, principal(r), u.ID); err != nil {
		return h.fail(r, err)
	}
	if in.Notify && wasActive {
		n := NewNotice(r, NoticeDeactivated, u)
		n.Actor = principal(r).Name
		h.notify(r, n)
	}
	h.flash(r, i18n.M("server.users.deactivated", "user", u.Name))
	return web.Back()
}

func (h *Handlers) reactivateUser(r *web.Request) *web.Response {
	u, err := h.manageUser(r)
	if err != nil {
		return h.fail(r, err)
	}
	if _, err := accounts.ReactivateUser(r, principal(r), u.ID); err != nil {
		return h.fail(r, err)
	}
	h.flash(r, i18n.M("server.users.reactivated", "user", u.Name))
	return web.Back()
}

// signOutUser signs a user out everywhere. For yourself it is Account's
// "Sign out everywhere else", so this browser stays signed in.
func (h *Handlers) signOutUser(r *web.Request) *web.Response {
	u, err := h.manageUser(r)
	if err != nil {
		return h.fail(r, err)
	}
	if u.ID == principal(r).ID {
		return h.signOutOthers(r)
	}
	if _, err := accounts.SignOutEverywhere(r, principal(r), u.ID, false); err != nil {
		return h.fail(r, err)
	}
	h.flash(r, i18n.M("server.users.signedOut", "user", u.Name))
	return web.Back()
}

// signOutOthers ends every other session and "remember me" cookie of the
// signed-in user, and keeps this one by stamping it with the new epoch. No
// password is asked: it only removes access.
func (h *Handlers) signOutOthers(r *web.Request) *web.Response {
	me := accounts.Current(r)
	u, err := accounts.SignOutEverywhere(r, me.Principal(), me.ID, true)
	if err != nil {
		return h.fail(r, err)
	}
	accounts.StampSession(r.Session(), &u)
	h.flash(r, i18n.M("server.account.signedOutOthers"))
	return web.Back()
}

// userStatus is the Users list's status filter: the ?status= query value
// when it is one, else the selected user's, else active.
func userStatus(r *web.Request, selected *accounts.User) accounts.UserStatus {
	if s := accounts.UserStatus(r.URL.Query().Get("status")); slices.Contains(accounts.UserStatuses, s) {
		return s
	}
	if selected != nil && !selected.Active() {
		return accounts.StatusDeactivated
	}
	return accounts.StatusActive
}

// statusOptions are the Users list's filters with their counts.
func statusOptions(r *web.Request) ([]map[string]any, error) {
	counts, err := accounts.CountUsersByStatus(r)
	if err != nil {
		return nil, err
	}
	out := make([]map[string]any, 0, len(accounts.UserStatuses))
	for _, s := range accounts.UserStatuses {
		out = append(out, map[string]any{"name": string(s), "count": counts[s]})
	}
	return out, nil
}

// deactivatedBy returns who deactivated u: the actor of the latest version
// that changed "deactivated".
func deactivatedBy(r *web.Request, u accounts.User) string {
	versions, err := version.List(r, u.TableName(), u.ID)
	if err != nil {
		return ""
	}
	for _, v := range versions { // newest first
		if slices.Contains(v.Changed, "deactivated") {
			return v.ActorName
		}
	}
	return ""
}

// pendingSchedules counts the schedules u set that have not run or failed
// yet: they will fail when due if u is deactivated.
func pendingSchedules(r *web.Request, u accounts.User) (int, error) {
	return db.Table(store.ScheduleTable).WhereEq("actor_kind", string(access.User)).WhereEq("actor_id", u.ID).
		WhereNull("failed_at").Count(r)
}

// deactivatedUsers returns the IDs of the deactivated users among ids, so
// Activity can write "Ada Lovelace (deactivated)".
func deactivatedUsers(r *web.Request, ids []string) ([]string, error) {
	if len(ids) == 0 {
		return []string{}, nil
	}
	out, err := db.Table(accounts.User{}.TableName()).WhereIn("id", ids).WhereNotNull("deactivated_at").Pluck[string](r, "id")
	if out == nil {
		out = []string{}
	}
	return out, err
}

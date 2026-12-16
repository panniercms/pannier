package adminui

import (
	"net/http"
	"slices"
	"strings"

	"go.laravel.com/inertia"
	"go.laravel.com/web"

	"github.com/panniercms/pannier/i18n"
	"github.com/panniercms/pannier/internal/accounts"
)

// Requiring a second factor per role (ADR 0038, note of 2026-12-11). A
// role's "Require two-step sign-in" is off unless someone turns it on. When
// it is on, a person of that role with neither an authenticator app nor a
// passkey is sent to set one up before anything else, after their password
// or at their next request if they were signed in already: turning it on
// for your own role sends you there too, never locks you out. API tokens
// are a separate credential and are not affected.

// requiredSetupPath is the page that asks for a second factor.
const requiredSetupPath = "/two-factor/required"

// setupRoutes are what a person sent to set up a second factor may still
// reach: the page itself, setting up an app (its recovery codes are shown
// on the page), adding and naming a passkey, proving who they are for
// those, and signing out.
var setupRoutes = []string{
	"twoFactor.required",
	"account.twoFactor.setup", "account.twoFactor.store",
	"account.passkeys.options", "account.passkeys.store", "account.passkeys.update",
	"account.confirm.options", "account.confirm",
	"logout",
}

// requireSecondFactor sends a signed-in person whose role requires two-step
// sign-in, and who has not set it up, to requiredSetupPath. It runs after
// sessionEpoch, with the person really signed in (before "View as").
type requireSecondFactor struct{ h *Handlers }

func (m requireSecondFactor) Handle(r *web.Request, next web.Next) *web.Response {
	u := accounts.Current(r)
	if u == nil {
		return next(r)
	}
	missing, err := accounts.MissingSecondFactor(r, *u)
	if err != nil {
		return web.Fail(err)
	}
	if !missing {
		return next(r)
	}
	if r.HasSession() {
		// Setting up is the person's own: never as someone viewed.
		r.Session().Forget(viewAsKey)
	}
	if slices.Contains(setupRoutes, strings.TrimPrefix(r.Route().Name, "pannier.admin.")) {
		return next(r)
	}
	if r.ExpectsJSON() {
		return web.Fail(&web.Error{Status: http.StatusForbidden, Message: m.h.text(r, m.h.setUpFirst(r, *u))})
	}
	return web.Redirect(m.h.Path + requiredSetupPath)
}

// setUpFirst says that u's role requires two-step sign-in.
func (h *Handlers) setUpFirst(r *web.Request, u accounts.User) i18n.Message {
	label := u.Role
	if role, err := accounts.FindRole(r, u.Role); err == nil {
		label = role.Label
	}
	return i18n.M("server.totp.setUpRequired", "role", label)
}

// requiredSecondFactorPage asks for a second factor: an authenticator app
// or a passkey. Once one is set up, it shows the recovery codes (for an
// app) and a way on.
func (h *Handlers) requiredSecondFactorPage(r *web.Request) *web.Response {
	u := accounts.Current(r)
	required, err := accounts.RoleRequiresSecondFactor(r, u.Role)
	if err != nil {
		return web.Fail(err)
	}
	missing, err := accounts.MissingSecondFactor(r, *u)
	if err != nil {
		return web.Fail(err)
	}
	codes, _ := r.Session().Get(recoveryCodesFlash).(string)
	if !missing && codes == "" {
		return web.Redirect(h.Path + "/")
	}
	passkeys, err := h.accountPasskeys(r, u)
	if err != nil {
		return web.Fail(err)
	}
	factor, err := h.accountSecondFactor(r, u)
	if err != nil {
		return web.Fail(err)
	}
	label := u.Role
	if role, err := accounts.FindRole(r, u.Role); err == nil {
		label = role.Label
	}
	return noStore(inertia.Render("SecondFactorRequired", inertia.Props{
		"role": label, "required": required, "done": !missing,
		"passkeys": passkeys, "secondFactor": factor,
	}))
}

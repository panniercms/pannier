package adminui

import (
	"cmp"
	"net/http"
	"net/url"
	"slices"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/web"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/i18n"
	"github.com/panniercms/pannier/internal/accounts"
	"github.com/panniercms/pannier/internal/brand"
	"github.com/panniercms/pannier/internal/notifications"
	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/schema"

	"github.com/panniercms/pannier/internal/jsonbody"
)

// API tokens in the admin (ADR 0031, phase 2). People create, rotate and
// revoke their own on Account; creating and rotating, which show a new
// secret, need "Confirm it's you" first. On Users, someone who may update users and
// whose role covers the owner's revokes anyone's tokens, and creates and
// rotates the tokens of service accounts, which cannot sign in to do it
// themselves. Nobody is ever shown the secret of a person's token but that
// person.

// tokenInput is the token form.
type tokenInput struct {
	Name string `json:"name"`
	Role string `json:"role"`
	// ExpiresIn is the lifetime in days; 0 is never. Left out, it is
	// DefaultTokenLifetime.
	ExpiresIn *int `json:"expires_in"`
	// Scoped says the token is narrower than its role, with Permissions as
	// its scopes.
	Scoped      bool                       `json:"scoped"`
	Permissions map[string][]access.Action `json:"permissions"`
	// RateLimit is requests a minute; 0 or left out uses the site's.
	RateLimit int `json:"rate_limit"`
	// Audience is "api" (the default) or "agent" (ADR 0039); Private lists
	// the collections whose private fields an agent token reads.
	Audience string   `json:"audience"`
	Private  []string `json:"private"`
}

func (in tokenInput) accounts(u accounts.User) accounts.TokenInput {
	role := in.Role
	if role == "" {
		role = u.Role
	}
	lifetime := accounts.DefaultTokenLifetime
	if in.ExpiresIn != nil {
		lifetime = *in.ExpiresIn
	}
	out := accounts.TokenInput{Name: in.Name, Role: access.Role(role), ExpiresIn: lifetime, RateLimit: in.RateLimit, Audience: in.Audience, Private: in.Private}
	if in.Scoped || in.Audience == accounts.AudienceAgent {
		out.Scopes = in.Permissions
		if out.Scopes == nil {
			out.Scopes = map[string][]access.Action{}
		}
	}
	return out
}

// rotateInput is the Rotate dialog.
type rotateInput struct {
	// GraceHours is how long the old secret keeps working; left out, 24.
	GraceHours *int `json:"grace_hours"`
	// ExpiresIn is the new lifetime in days, 0 for never; left out, the
	// token keeps its lifetime.
	ExpiresIn *int `json:"expires_in"`
}

func (in rotateInput) rotation() accounts.Rotation {
	r := accounts.Rotation{Grace: accounts.DefaultRotationGrace, ExpiresIn: in.ExpiresIn}
	if in.GraceHours != nil {
		r.Grace = time.Duration(*in.GraceHours) * time.Hour
	}
	return r
}

// tokenForm is what the token form offers: the lifetimes, the default, the
// rotation grace periods, the site's rate limit and the permission matrix's
// rows for scopes.
func (h *Handlers) tokenForm(r *web.Request) map[string]any {
	form := map[string]any{
		"lifetimes": accounts.TokenLifetimes, "defaultLifetime": accounts.DefaultTokenLifetime,
		"graces": []int{0, 1, 24, 168}, "defaultGrace": int(accounts.DefaultRotationGrace / time.Hour),
		"rateLimit": h.TokenRateLimit, "subjects": h.permissionSubjects(r), "agents": nil,
		"identity": h.confirmIdentity(r),
	}
	if h.Agents != "" {
		// Agent tokens (ADR 0039): where to connect, their default
		// lifetime and the collections that have private fields.
		var private []string
		for _, c := range h.Store.Registry().Collections() {
			if slices.ContainsFunc(c.Fields, func(f *schema.Field) bool { return f.Private }) {
				private = append(private, c.Name)
			}
		}
		form["agents"] = map[string]any{
			"endpoint": h.Agents, "command": "go run . " + brand.Slug + ":mcp",
			"defaultLifetime": accounts.DefaultAgentTokenLifetime, "private": orEmpty(private),
		}
	}
	return form
}

// confirmIdentity is what "Confirm it's you" needs to know about the
// signed-in person: until when they need not confirm again, and whether
// they can with a password or a passkey.
func (h *Handlers) confirmIdentity(r *web.Request) map[string]any {
	u := accounts.Current(r)
	if u == nil {
		return map[string]any{"confirmedUntil": nil, "hasPassword": false, "hasPasskeys": false}
	}
	var until any
	if t := confirmedUntil(r, u); !t.IsZero() {
		until = t.UTC()
	}
	hasPasskeys := false
	if h.PasskeysAvailable(r) {
		if list, err := passkeyList(r, u.ID); err == nil {
			hasPasskeys = len(list) > 0
		}
	}
	return map[string]any{"confirmedUntil": until, "hasPassword": u.HasPassword(), "hasPasskeys": hasPasskeys}
}

// confirmedForTokens refuses a new token secret, created or rotated,
// unless the signed-in person proved who they are in the last
// ConfirmWindow (ADR 0038, note of 2026-12-11): a token outlives the
// session, so a borrowed session must not be able to mint one. The admin
// gets "confirm" as a form error, so the dialog stays open and asks.
// Revoking only removes access and asks for nothing.
func (h *Handlers) confirmedForTokens(r *web.Request) *web.Response {
	if u := accounts.Current(r); u != nil && !confirmedUntil(r, u).IsZero() {
		return nil
	}
	if r.Header.Get("X-Inertia") != "" {
		return web.Invalid("confirm", h.text(r, i18n.M("server.passkeys.confirmFirst")))
	}
	return h.needsConfirmation(r)
}

// tokenProps are tokens as the admin shows them: the stored fields, and
// whether each has expired and is still in a rotation's grace period.
func tokenProps(r *web.Request, tokens []accounts.Token) []map[string]any {
	now := date.Now(r)
	out := make([]map[string]any, 0, len(tokens))
	for _, t := range tokens {
		var permissions any
		if t.Scoped() {
			permissions = t.Permissions.V
		}
		var previousUntil any
		if t.PreviousExpiresAt != nil && now.Before(*t.PreviousExpiresAt) {
			previousUntil = t.PreviousExpiresAt.UTC()
		}
		var private any
		if t.Private != nil {
			private = t.Private.V
		}
		out = append(out, map[string]any{
			"id": t.ID, "user_id": t.UserID, "name": t.Name, "role": t.Role,
			"audience": cmp.Or(t.Audience, accounts.AudienceAPI), "private": private,
			"permissions": permissions, "expires_at": utc(t.ExpiresAt), "expired": t.Expired(now),
			"lifetime_days": t.LifetimeDays(), "rate_limit": t.RateLimit,
			"rotated_at": utc(t.RotatedAt), "previous_until": previousUntil,
			"last_used_at": utc(t.LastUsedAt), "last_used_ip": t.LastUsedIP, "created_at": t.CreatedAt.UTC(),
		})
	}
	return out
}

func utc(t *time.Time) any {
	if t == nil {
		return nil
	}
	return t.UTC()
}

// --- Your own tokens ------------------------------------------------------

func (h *Handlers) storeToken(r *web.Request) *web.Response {
	in, err := jsonbody.Decode[tokenInput](r)
	if err != nil {
		return web.Abort(http.StatusBadRequest)
	}
	u := accounts.Current(r)
	return h.createToken(r, *u, in, h.Path+"/account")
}

func (h *Handlers) rotateToken(r *web.Request) *web.Response {
	return h.rotate(r, *accounts.Current(r))
}

func (h *Handlers) revokeToken(r *web.Request) *web.Response {
	return h.revoke(r, *accounts.Current(r))
}

// --- A service account's tokens, on Users --------------------------------

// serviceInput is the "New service account" form.
type serviceInput struct {
	Name  string `json:"name"`
	Email string `json:"email"`
	Role  string `json:"role"`
}

func (h *Handlers) storeServiceAccount(r *web.Request) *web.Response {
	in, err := jsonbody.Decode[serviceInput](r)
	if err != nil {
		return web.Abort(http.StatusBadRequest)
	}
	if err := h.guard(r, access.Create, access.Users); err != nil {
		return h.fail(r, err)
	}
	if err := withinNamed(r, in.Role); err != nil {
		return h.fail(r, err)
	}
	u, err := accounts.CreateServiceAccount(r, principal(r), accounts.NewServiceAccount{
		Name: in.Name, Email: in.Email, Role: access.Role(in.Role),
	})
	if err != nil {
		return h.fail(r, err)
	}
	h.flash(r, i18n.M("server.users.serviceCreated", "user", u.Name))
	return web.Redirect(h.Path + "/users/" + u.ID)
}

// serviceAccount returns the user named by the {id} path value, if the
// actor may manage their tokens: update on users, a role that covers
// theirs, and a service account, since a person's secrets are theirs alone.
func (h *Handlers) serviceAccount(r *web.Request) (accounts.User, error) {
	if err := h.guard(r, access.Update, access.Users); err != nil {
		return accounts.User{}, err
	}
	u, err := accounts.FindUser(r, r.PathValue("id"))
	if err != nil {
		return accounts.User{}, err
	}
	if err := withinNamed(r, u.Role); err != nil {
		return accounts.User{}, err
	}
	if !u.IsService() {
		return accounts.User{}, &store.DeniedError{Decision: access.Deny(i18n.M("server.tokens.notService"))}
	}
	return u, nil
}

func (h *Handlers) storeUserToken(r *web.Request) *web.Response {
	in, err := jsonbody.Decode[tokenInput](r)
	if err != nil {
		return web.Abort(http.StatusBadRequest)
	}
	u, err := h.serviceAccount(r)
	if err != nil {
		return h.fail(r, err)
	}
	return h.createToken(r, u, in, h.Path+"/users/"+u.ID)
}

func (h *Handlers) rotateUserToken(r *web.Request) *web.Response {
	u, err := h.serviceAccount(r)
	if err != nil {
		return h.fail(r, err)
	}
	return h.rotate(r, u)
}

// --- Shared ----------------------------------------------------------------

// createToken issues a token for u and flashes its text, shown once.
func (h *Handlers) createToken(r *web.Request, u accounts.User, in tokenInput, back string) *web.Response {
	if res := h.confirmedForTokens(r); res != nil {
		return res
	}
	plain, t, err := accounts.CreateToken(r, principal(r), u, in.accounts(u))
	if err != nil {
		return h.fail(r, err)
	}
	r.Session().Flash("pannier.token", plain)
	if t.Agent() {
		// The panel that shows the secret then shows how to connect.
		r.Session().Flash("pannier.tokenAudience", accounts.AudienceAgent)
	}
	h.flash(r, i18n.M("server.tokens.created", "token", t.Name))
	return web.Redirect(back)
}

// rotate gives one of u's tokens, named by the {token} path value, a new
// secret, and flashes it.
func (h *Handlers) rotate(r *web.Request, u accounts.User) *web.Response {
	in, err := jsonbody.Decode[rotateInput](r)
	if err != nil {
		return web.Abort(http.StatusBadRequest)
	}
	if res := h.confirmedForTokens(r); res != nil {
		return res
	}
	t, ok, err := ownToken(r, u)
	if err != nil {
		return h.fail(r, err)
	}
	if !ok {
		return web.Abort(http.StatusNotFound)
	}
	plain, t, err := accounts.RotateToken(r, principal(r), t.ID, in.rotation())
	if err != nil {
		return h.fail(r, err)
	}
	r.Session().Flash("pannier.token", plain)
	if t.PreviousExpiresAt != nil {
		h.flash(r, i18n.M("server.tokens.rotatedGrace", "token", t.Name, "date", t.PreviousExpiresAt.UTC().Format("2006-01-02 15:04 UTC")))
	} else {
		h.flash(r, i18n.M("server.tokens.rotated", "token", t.Name))
	}
	return web.Back()
}

// revoke deletes one of u's tokens, named by the {token} path value.
func (h *Handlers) revoke(r *web.Request, u accounts.User) *web.Response {
	t, ok, err := ownToken(r, u)
	if err != nil {
		return h.fail(r, err)
	}
	if !ok {
		return web.Abort(http.StatusNotFound)
	}
	if err := accounts.RevokeToken(r, principal(r), t.ID); err != nil {
		return h.fail(r, err)
	}
	h.flash(r, i18n.M("server.tokens.revoked", "token", t.Name))
	return web.Back()
}

// ownToken finds the {token} path value among u's tokens, so nobody acts
// on a token of another user through a path they may use.
func ownToken(r *web.Request, u accounts.User) (accounts.Token, bool, error) {
	tokens, err := accounts.ListTokens(r, u.ID)
	if err != nil {
		return accounts.Token{}, false, err
	}
	i := slices.IndexFunc(tokens, func(t accounts.Token) bool { return t.ID == r.PathValue("token") })
	if i < 0 {
		return accounts.Token{}, false, nil
	}
	return tokens[i], true, nil
}

// tokenNotificationLink is where a token expiry notification leads (ADR
// 0042): the service account on Users, or the reader's Account, where the
// tokens are.
func (h *Handlers) tokenNotificationLink(it notifications.Item) (string, bool) {
	if it.Kind != notifications.TokenExpiring && it.Kind != notifications.TokenExpired {
		return "", false
	}
	if owner := notifications.TokenOwner(it); owner != "" {
		return h.Path + "/users/" + url.PathEscape(owner), true
	}
	return h.Path + "/account", true
}

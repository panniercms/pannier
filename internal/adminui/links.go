package adminui

import (
	"context"
	"errors"
	"math"
	"net/http"
	"strings"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/auth"
	"go.laravel.com/db"
	"go.laravel.com/hash"
	"go.laravel.com/inertia"
	"go.laravel.com/rate"
	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/i18n"
	"github.com/panniercms/pannier/internal/accounts"
	"github.com/panniercms/pannier/internal/audit"
	"github.com/panniercms/pannier/internal/store"

	"github.com/panniercms/pannier/internal/jsonbody"
)

// Invites and password reset (ADR 0038, phase 1b): the link pages a person
// opens from an email or a copied link, "Forgot password?", and what Users
// does with invites and reset links.
//
// Opening a link changes nothing, because mail scanners and link previews
// open links before people do: GET checks the link, puts its secret in the
// session and redirects to the same page without it, so the secret stays
// out of the browser's history and any Referer. Only the form's POST spends
// the link.

// The session keys that hold an opened link's secret.
const (
	inviteSecretKey = "pannier.link.invite"
	resetSecretKey  = "pannier.link.reset"
	// linkFlash is the flash that shows a new link once, to copy.
	linkFlash = "pannier.link"
)

// Limits (ADR 0038, section 3). "Forgot password?" is limited per address,
// counted whether or not the address belongs to anyone, silently, and per
// IP address with a 429. Invites and reset links an administrator makes are
// limited per administrator, so a stolen session cannot use Pannier to mail
// strangers in bulk.
var (
	forgotPerAddressMinute = rate.PerMinute(1)
	forgotPerAddressHour   = rate.PerHour(5)
	forgotPerIP            = rate.PerHour(10)
	linksPerAdministrator  = rate.PerHour(30)
	// LinkPagesPerMinute is how many times one IP address may open or
	// submit the invite and reset pages a minute, as the setup link.
	LinkPagesPerMinute = 10
)

// linkHeaders keeps link pages out of caches and Referer headers.
type linkHeaders struct{}

func (linkHeaders) Handle(r *web.Request, next web.Next) *web.Response {
	res := next(r)
	if res == nil {
		return res
	}
	if res.Header == nil {
		res.Header = http.Header{}
	}
	res.Header.Set("Referrer-Policy", "no-referrer")
	res.Header.Set("Cache-Control", "no-store")
	return res
}

// linkExpired is the one page for a link that does not work: spent,
// revoked or expired look the same (ADR 0038, section 1).
func (h *Handlers) linkExpired(r *web.Request, err error) *web.Response {
	accounts.RecordRefusal(r, err)
	message := i18n.M("server.links.expired")
	var refused *accounts.LinkRefusedError
	if errors.As(err, &refused) && (refused.Reason == accounts.RefusedInviter || refused.Reason == accounts.RefusedTaken) {
		message = i18n.M("server.links.invalidInvite")
	}
	return inertia.Render("LinkExpired", inertia.Props{
		"message": h.text(r, message), "forgot": h.MailReady(r), "languages": h.languageOptions(),
	}).WithStatus(http.StatusGone)
}

// openLink checks the link in the path and, when it works, keeps its
// secret in the session and redirects to the page without it.
func (h *Handlers) openLink(r *web.Request, purpose, key string) *web.Response {
	secret := r.PathValue("secret")
	if _, err := accounts.FindLiveLink(r, purpose, secret); err != nil {
		var refused *accounts.LinkRefusedError
		if !errors.As(err, &refused) {
			return web.Fail(err)
		}
		r.Session().Forget(key)
		return h.linkExpired(r, err)
	}
	r.Session().Put(key, secret)
	return web.Redirect(h.Path + "/" + purpose)
}

// openedLink returns the link whose secret the session holds.
func (h *Handlers) openedLink(r *web.Request, purpose, key string) (accounts.Link, string, error) {
	secret, _ := r.Session().Get(key).(string)
	l, err := accounts.FindLiveLink(r, purpose, secret)
	return l, secret, err
}

// --- Accepting an invite -------------------------------------------------------

type acceptForm struct {
	Name     string `json:"name"`
	Password string `json:"password"`
}

func (f *acceptForm) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.Name,
			rule.Required.Message(formKey("server.form.nameRequired")),
			rule.Max(255).Message(formKey("server.form.nameMax", "count=:max"))),
		rule.Field(&f.Password,
			rule.Required.Message(formKey("server.form.passwordRequired")),
			rule.Min(accounts.MinPasswordLength).Message(formKey("server.form.passwordMin", "count=:min")),
			hash.Password.Message(formKey("server.form.passwordBytes", "count=:max"))),
	)
}

func (h *Handlers) openInvite(r *web.Request) *web.Response {
	return h.openLink(r, accounts.PurposeInvite, inviteSecretKey)
}

func (h *Handlers) invitePage(r *web.Request) *web.Response {
	l, _, err := h.openedLink(r, accounts.PurposeInvite, inviteSecretKey)
	if err != nil {
		return h.refusedLink(r, err)
	}
	inviter, ok, err := accounts.Inviter(r, l)
	if err != nil {
		return web.Fail(err)
	}
	if !ok {
		return h.linkExpired(r, &accounts.LinkRefusedError{Link: &l, Reason: accounts.RefusedInviter})
	}
	role := l.InvitedRole()
	if found, err := accounts.FindRole(r, role); err == nil {
		role = found.Label
	}
	// Only a person is named as the inviter: an invitation made on the
	// command line reads "You're invited to join …".
	name := inviter.Name
	if inviter.Kind != access.User {
		name = ""
	}
	return inertia.Render("AcceptInvite", inertia.Props{
		"site": siteName(r), "inviter": name, "role": role, "email": l.Email, "name": l.SuggestedName(),
		"languages": h.languageOptions(), "minPassword": accounts.MinPasswordLength,
	})
}

// refusedLink answers a link page whose session holds no working link.
func (h *Handlers) refusedLink(r *web.Request, err error) *web.Response {
	var refused *accounts.LinkRefusedError
	if !errors.As(err, &refused) {
		return web.Fail(err)
	}
	return h.linkExpired(r, err)
}

func (h *Handlers) acceptInvite(r *web.Request) *web.Response {
	form, err := r.Validate[acceptForm]()
	if err != nil {
		return h.failForm(r, err)
	}
	secret, _ := r.Session().Get(inviteSecretKey).(string)
	shown := h.language(r)
	u, _, err := accounts.AcceptInvite(r, secret, form.Name, form.Password)
	if err != nil {
		var refused *accounts.LinkRefusedError
		if errors.As(err, &refused) {
			r.Session().Forget(inviteSecretKey)
			return h.linkExpired(r, err)
		}
		return h.fail(r, err)
	}
	r.Session().Forget(inviteSecretKey)
	if err := auth.Login(r, &u, false); err != nil {
		return web.Fail(err)
	}
	accounts.StampSession(r.Session(), &u)
	markConfirmed(r, &u)
	report(r, audit.Event{
		Event: audit.SignedIn, Subject: u.TableName(), SubjectID: u.ID,
		Data: map[string]any{"title": u.Name, "invite": true},
	}.Actor(u.Principal()))
	after := h.userLanguage(r, &u)
	r.Session().Flash("pannier.status", h.Languages.Render(after.Tag, i18n.M("server.invites.welcome", "name", siteName(r))))
	return h.redirectIn(shown, after, h.Path+"/")
}

// --- Resetting a password ------------------------------------------------------

type resetForm struct {
	Password string `json:"password"`
}

func (f *resetForm) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.Password,
			rule.Required.Message(formKey("server.form.passwordRequired")),
			rule.Min(accounts.MinPasswordLength).Message(formKey("server.form.passwordMin", "count=:min")),
			hash.Password.Message(formKey("server.form.passwordBytes", "count=:max"))),
	)
}

func (h *Handlers) openReset(r *web.Request) *web.Response {
	return h.openLink(r, accounts.PurposeReset, resetSecretKey)
}

func (h *Handlers) resetPage(r *web.Request) *web.Response {
	l, _, err := h.openedLink(r, accounts.PurposeReset, resetSecretKey)
	if err != nil {
		return h.refusedLink(r, err)
	}
	return inertia.Render("ResetPassword", inertia.Props{
		"email": l.Email, "languages": h.languageOptions(), "minPassword": accounts.MinPasswordLength,
	})
}

func (h *Handlers) resetPassword(r *web.Request) *web.Response {
	form, err := r.Validate[resetForm]()
	if err != nil {
		return h.failForm(r, err)
	}
	secret, _ := r.Session().Get(resetSecretKey).(string)
	shown := h.language(r)
	u, err := accounts.ResetPassword(r, secret, form.Password)
	if err != nil {
		var refused *accounts.LinkRefusedError
		if errors.As(err, &refused) {
			r.Session().Forget(resetSecretKey)
			return h.linkExpired(r, err)
		}
		return h.fail(r, err)
	}
	r.Session().Forget(resetSecretKey)
	// A reset does not skip the second factor (ADR 0038, section 7): the
	// new password is set, and the code is asked for before signing in.
	if on, err := accounts.HasSecondFactor(r, u.ID); err != nil {
		return web.Fail(err)
	} else if on {
		h.notify(r, NewNotice(r, NoticePasswordChanged, u))
		res := h.holdSecondStep(r, &u, false, "reset")
		r.Session().Flash("pannier.status", h.text(r, i18n.M("server.totp.afterReset")))
		return res
	}
	// The new password's fingerprint ends every other session; this one
	// signs in with it (ADR 0038, question 11).
	if err := auth.Login(r, &u, false); err != nil {
		return web.Fail(err)
	}
	accounts.StampSession(r.Session(), &u)
	markConfirmed(r, &u)
	report(r, audit.Event{
		Event: audit.SignedIn, Subject: u.TableName(), SubjectID: u.ID,
		Data: map[string]any{"title": u.Name, "reset": true},
	}.Actor(u.Principal()))
	h.notify(r, NewNotice(r, NoticePasswordChanged, u))
	after := h.userLanguage(r, &u)
	r.Session().Flash("pannier.status", h.Languages.Render(after.Tag, i18n.M("server.reset.done")))
	return h.redirectIn(shown, after, h.Path+"/")
}

// --- Forgot password -------------------------------------------------------------

type forgotForm struct {
	Email string `json:"email"`
}

func (f *forgotForm) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.Email,
			rule.Required.Message(formKey("server.form.emailRequired")),
			rule.Email.Message(formKey("server.form.emailInvalid")),
			rule.Max(255).Message(formKey("server.form.emailMax", "count=:max"))),
	)
}

// forgotPage asks for the address to send a reset link to. Without mail
// there is no such page: the sign-in page says to ask an administrator.
func (h *Handlers) forgotPage(r *web.Request) *web.Response {
	if !h.MailReady(r) {
		return web.Redirect(h.Path + "/login")
	}
	return inertia.Render("ForgotPassword", inertia.Props{"languages": h.languageOptions()})
}

// forgot answers the same, with the same status, after the same lookup,
// whether or not the address belongs to an account (ADR 0038, section 3).
// The email is queued, so the mail server's time never shows. Only the
// limit per IP address, which does not depend on the address, answers
// differently: 429 with Retry-After.
func (h *Handlers) forgot(r *web.Request) *web.Response {
	form, err := r.Validate[forgotForm]()
	if err != nil {
		return h.failForm(r, err)
	}
	if _, err := rate.Attempt(r, "pannier-forgot-ip:"+r.IPNetwork(), forgotPerIP); err != nil {
		var tooMany *rate.TooManyAttemptsError
		if !errors.As(err, &tooMany) {
			return web.Fail(err)
		}
		minutes := max(int(math.Ceil(tooMany.RetryAfter.Minutes())), 1)
		message := h.text(r, i18n.M("server.reset.throttled", "count", minutes))
		res := inertia.Render("ForgotPassword", inertia.Props{
			"languages": h.languageOptions(), "errors": map[string]string{"email": message},
		}).WithStatus(http.StatusTooManyRequests)
		for k, v := range tooMany.Header() {
			res.Header[k] = v
		}
		return res
	}
	email := strings.ToLower(strings.TrimSpace(form.Email))
	u, lookup := accounts.FindUserByEmail(r, email)
	_, limited := rate.Attempt(r, "pannier-forgot:"+email, forgotPerAddressMinute, forgotPerAddressHour)
	var tooMany *rate.TooManyAttemptsError
	if limited != nil && !errors.As(limited, &tooMany) {
		return web.Fail(limited)
	}
	switch {
	case lookup == nil && u.Active() && !u.IsService() && limited == nil && h.MailReady(r):
		err := db.Transaction(r, func(ctx context.Context) error {
			_, secret, err := accounts.RequestReset(ctx, u)
			if err != nil {
				return err
			}
			return h.QueueReset(ctx, u, secret)
		})
		if err != nil {
			return web.Fail(err)
		}
	case lookup == nil:
		// Recorded for the address's user, without sending anything.
		reason := "limit"
		if !u.Active() {
			reason = "deactivated"
		} else if u.IsService() {
			reason = "service"
		} else if limited == nil {
			reason = "mail"
		}
		report(r, audit.Event{
			Event: audit.PasswordResetRequested, Outcome: audit.Denied, Subject: u.TableName(), SubjectID: u.ID,
			Data: map[string]any{"title": u.Name, "reason": reason},
		})
	case !errors.Is(lookup, store.ErrNotFound):
		return web.Fail(lookup)
	}
	h.flash(r, i18n.M("server.reset.sent"))
	return web.Redirect(h.Path + "/forgot-password")
}

// --- Users: invites and reset links ------------------------------------------------

type inviteInput struct {
	Email    string `json:"email"`
	Role     string `json:"role"`
	Name     string `json:"name"`
	Language string `json:"language"`
}

// withinLinkLimit counts one more invite or reset link for the signed-in
// administrator, or returns the refusal to flash.
func (h *Handlers) withinLinkLimit(r *web.Request) (bool, error) {
	_, err := rate.Attempt(r, "pannier-account-links:"+principal(r).ID, linksPerAdministrator)
	var tooMany *rate.TooManyAttemptsError
	if errors.As(err, &tooMany) {
		minutes := max(int(math.Ceil(tooMany.RetryAfter.Minutes())), 1)
		h.flashError(r, h.text(r, i18n.M("server.invites.limit", "count", minutes)))
		return false, nil
	}
	return err == nil, err
}

func (h *Handlers) storeInvite(r *web.Request) *web.Response {
	in, err := jsonbody.Decode[inviteInput](r)
	if err != nil {
		return web.Abort(http.StatusBadRequest)
	}
	if err := h.guard(r, access.Create, access.Users); err != nil {
		return h.fail(r, err)
	}
	if err := withinNamed(r, in.Role); err != nil {
		return h.fail(r, err)
	}
	language, err := h.checkLanguage(in.Language)
	if err != nil {
		return h.fail(r, err)
	}
	if ok, err := h.withinLinkLimit(r); !ok {
		if err != nil {
			return web.Fail(err)
		}
		return web.Back()
	}
	delivery := accounts.DeliveryShown
	if h.MailReady(r) {
		delivery = accounts.DeliveryMail
	}
	me := principal(r)
	var (
		link   accounts.Link
		secret string
	)
	err = db.Transaction(r, func(ctx context.Context) error {
		link, secret, err = accounts.CreateInvite(ctx, me, accounts.Invite{
			Email: in.Email, Role: access.Role(in.Role), Name: in.Name, Language: language, Delivery: delivery,
		})
		if err != nil || delivery != accounts.DeliveryMail {
			return err
		}
		return h.QueueInvitation(ctx, link, secret, me.Name)
	})
	var taken *accounts.TakenError
	if errors.As(err, &taken) {
		key := "server.invites.taken"
		if !taken.User.Active() {
			key = "server.invites.takenInactive"
		}
		return web.Invalid("email", h.text(r, i18n.M(key, "user", taken.User.Name)))
	}
	if err != nil {
		return h.fail(r, err)
	}
	if delivery == accounts.DeliveryMail {
		h.flash(r, i18n.M("server.invites.sent", "email", link.Email))
	} else {
		r.Session().Flash(linkFlash, h.LinkURL(r, accounts.PurposeInvite, secret))
		h.flash(r, i18n.M("server.invites.shown", "email", link.Email))
	}
	return web.Redirect(h.Path + "/users/invites/" + link.ID)
}

// manageInvite returns the pending invite named by the {invite} path value
// when the signed-in user may invite someone with its role.
func (h *Handlers) manageInvite(r *web.Request) (accounts.Link, error) {
	if err := h.guard(r, access.Create, access.Users); err != nil {
		return accounts.Link{}, err
	}
	l, err := accounts.FindInvite(r, r.PathValue("invite"))
	if err != nil {
		return accounts.Link{}, err
	}
	return l, withinNamed(r, l.InvitedRole())
}

func (h *Handlers) showInvite(r *web.Request) *web.Response {
	if err := h.guard(r, access.Read, access.Users); err != nil {
		return h.fail(r, err)
	}
	l, err := accounts.FindInvite(r, r.PathValue("invite"))
	if err != nil {
		return h.fail(r, err)
	}
	return h.usersPage(r, nil, map[string]any{"invite": h.inviteProps(r, l)})
}

// inviteProps describes a pending invite for Users.
func (h *Handlers) inviteProps(r *web.Request, l accounts.Link) map[string]any {
	return map[string]any{
		"id": l.ID, "email": l.Email, "role": l.InvitedRole(), "name": l.SuggestedName(), "language": l.ChosenLanguage(),
		"invitedBy": l.CreatedByName, "createdAt": l.CreatedAt, "updatedAt": l.UpdatedAt, "expiresAt": l.ExpiresAt,
		"expired": l.Expired(time.Now()), "delivery": l.Delivery, "manageable": withinRole(r, l.InvitedRole()),
	}
}

// reissueInvite gives an invite a new link, emailed or shown once.
func (h *Handlers) reissueInvite(r *web.Request, delivery string) *web.Response {
	l, err := h.manageInvite(r)
	if err != nil {
		return h.fail(r, err)
	}
	if delivery == accounts.DeliveryMail && !h.MailReady(r) {
		h.flashError(r, h.text(r, i18n.M("server.invites.notSetUp")))
		return web.Back()
	}
	if ok, err := h.withinLinkLimit(r); !ok {
		if err != nil {
			return web.Fail(err)
		}
		return web.Back()
	}
	var secret string
	err = db.Transaction(r, func(ctx context.Context) error {
		l, secret, err = accounts.ReissueInvite(ctx, principal(r), l.ID, delivery)
		if err != nil || delivery != accounts.DeliveryMail {
			return err
		}
		inviter := l.CreatedByName
		if l.CreatedByKind != string(access.User) {
			inviter = ""
		}
		return h.QueueInvitation(ctx, l, secret, inviter)
	})
	if err != nil {
		return h.fail(r, err)
	}
	if delivery == accounts.DeliveryMail {
		h.flash(r, i18n.M("server.invites.resent", "email", l.Email))
	} else {
		r.Session().Flash(linkFlash, h.LinkURL(r, accounts.PurposeInvite, secret))
		h.flash(r, i18n.M("server.invites.newLink", "email", l.Email))
	}
	return web.Redirect(h.Path + "/users/invites/" + l.ID)
}

func (h *Handlers) resendInvite(r *web.Request) *web.Response {
	return h.reissueInvite(r, accounts.DeliveryMail)
}

func (h *Handlers) inviteLink(r *web.Request) *web.Response {
	return h.reissueInvite(r, accounts.DeliveryShown)
}

func (h *Handlers) revokeInvite(r *web.Request) *web.Response {
	l, err := h.manageInvite(r)
	if err != nil {
		return h.fail(r, err)
	}
	if _, err := accounts.RevokeInvite(r, principal(r), l.ID); err != nil {
		return h.fail(r, err)
	}
	h.flash(r, i18n.M("server.invites.revoked", "email", l.Email))
	return web.Redirect(h.Path + "/users?status=invited")
}

type resetLinkInput struct {
	// Delivery is "mail" to email the link, or "shown" to show it once.
	Delivery string `json:"delivery"`
}

// resetLink makes a reset link for a user on Users: shown once to copy
// (24 hours) or emailed (60 minutes). Never for yourself, and never for a
// deactivated user.
func (h *Handlers) resetLink(r *web.Request) *web.Response {
	in, err := jsonbody.Decode[resetLinkInput](r)
	if err != nil {
		return web.Abort(http.StatusBadRequest)
	}
	u, err := h.manageUser(r)
	if err != nil {
		return h.fail(r, err)
	}
	switch {
	case u.ID == principal(r).ID:
		h.flashError(r, h.text(r, i18n.M("server.reset.self")))
		return web.Back()
	case !u.Active():
		h.flashError(r, h.text(r, i18n.M("server.reset.deactivated", "user", u.Name)))
		return web.Back()
	case in.Delivery == accounts.DeliveryMail && !h.MailReady(r):
		h.flashError(r, h.text(r, i18n.M("server.invites.notSetUp")))
		return web.Back()
	case in.Delivery != accounts.DeliveryMail:
		in.Delivery = accounts.DeliveryShown
	}
	if ok, err := h.withinLinkLimit(r); !ok {
		if err != nil {
			return web.Fail(err)
		}
		return web.Back()
	}
	var secret string
	err = db.Transaction(r, func(ctx context.Context) error {
		_, secret, err = accounts.CreateResetLink(ctx, principal(r), u, in.Delivery)
		if err != nil || in.Delivery != accounts.DeliveryMail {
			return err
		}
		return h.QueueReset(ctx, u, secret)
	})
	if errors.Is(err, accounts.ErrDeactivated) {
		h.flashError(r, h.text(r, i18n.M("server.reset.deactivated", "user", u.Name)))
		return web.Back()
	}
	if err != nil {
		return h.fail(r, err)
	}
	if in.Delivery == accounts.DeliveryMail {
		h.flash(r, i18n.M("server.reset.emailed", "user", u.Name))
	} else {
		r.Session().Flash(linkFlash, h.LinkURL(r, accounts.PurposeReset, secret))
		h.flash(r, i18n.M("server.reset.created", "user", u.Name))
	}
	return web.Back()
}

// reportErr reports an error that must not fail the request.
func reportErr(ctx context.Context, err error) { laravel.Report(ctx, err) }

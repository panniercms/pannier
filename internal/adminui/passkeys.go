package adminui

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/auth"
	"go.laravel.com/cache"
	"go.laravel.com/config"
	"go.laravel.com/date"
	"go.laravel.com/hash"
	"go.laravel.com/rate"
	"go.laravel.com/web"

	"github.com/panniercms/pannier/i18n"
	"github.com/panniercms/pannier/internal/accounts"
	"github.com/panniercms/pannier/internal/audit"
	"github.com/panniercms/pannier/internal/store"

	"github.com/panniercms/pannier/internal/jsonbody"
)

// Passkeys in the admin (ADR 0038, phase 2a): signing in with one on the
// sign-in page (a button, and the email field's autofill), adding, naming
// and removing them on Account after proving who you are, removing your
// password once you have two, and administrators removing a user's
// passkeys on Users.
//
// The browser talks WebAuthn, so these routes answer JSON to the admin's
// fetch calls rather than Inertia pages, except the plain changes (rename,
// remove), which are ordinary Inertia visits.

// PasskeySettings is Config.Passkeys: the relying party ID and the admin's
// origins, when they are not APP_URL's.
type PasskeySettings struct {
	RPID    string
	Origins []string
}

// relyingParty is the site passkeys are made for, from APP_URL and
// Config.Passkeys, or accounts.ErrPasskeysUnavailable.
func (h *Handlers) relyingParty(r *web.Request) (accounts.RelyingParty, error) {
	rp, err := accounts.NewRelyingParty(config.From(r).App.URL, h.Passkeys.RPID, h.Passkeys.Origins)
	if err != nil {
		return accounts.RelyingParty{}, err
	}
	rp.Name = siteName(r)
	return rp, nil
}

// PasskeysAvailable reports whether passkeys can be used: APP_URL, or
// Config.Passkeys, names a host they can be made for.
func (h *Handlers) PasskeysAvailable(r *web.Request) bool {
	_, err := h.relyingParty(r)
	return err == nil
}

// The session keys of passkey ceremonies, one per purpose, and of the
// last time the signed-in person proved who they are.
const (
	ceremonyKeyPrefix = "pannier.passkey."
	confirmedKey      = "pannier.confirmed"
)

// ConfirmWindow is how long proving who you are (a password, a passkey, a
// sign-in) lets you change how you sign in: add a passkey, remove your
// password (ADR 0038, section 7).
const ConfirmWindow = 5 * time.Minute

// passkeyLimit is how many passkey requests (options and answers) an IP
// address may send a minute on the sign-in page.
const passkeyLimit = 30

// markConfirmed records in the session that its user proved who they are
// now. Every sign-in Pannier performs calls it, and so does Account's
// confirmation.
func markConfirmed(r *web.Request, u *accounts.User) {
	r.Session().Put(confirmedKey, u.ID+"|"+strconv.FormatInt(date.Now(r).Unix(), 10))
}

// confirmedUntil returns until when the signed-in user may change how they
// sign in without proving who they are again, or the zero time.
func confirmedUntil(r *web.Request, u *accounts.User) time.Time {
	value, _ := r.Session().Get(confirmedKey).(string)
	id, at, ok := strings.Cut(value, "|")
	if !ok || id != u.ID {
		return time.Time{}
	}
	secs, err := strconv.ParseInt(at, 10, 64)
	if err != nil {
		return time.Time{}
	}
	until := time.Unix(secs, 0).Add(ConfirmWindow)
	if !date.Now(r).Before(until) {
		return time.Time{}
	}
	return until
}

// needsConfirmation answers a change that needs proof of who you are when
// there is none recent: 403 with "confirm": true, so the admin asks and
// tries again.
func (h *Handlers) needsConfirmation(r *web.Request) *web.Response {
	message := h.text(r, i18n.M("server.passkeys.confirmFirst"))
	if r.ExpectsJSON() && r.Header.Get("X-Inertia") == "" {
		return web.JSON(map[string]any{"message": message, "confirm": true}).WithStatus(http.StatusForbidden)
	}
	h.flashError(r, message)
	return web.Back()
}

// keepCeremony puts c in the session, replacing any earlier one for the
// same purpose.
func keepCeremony(r *web.Request, c accounts.Ceremony) {
	// The application's clock decides when it expires, so it is the same
	// clock takeCeremony asks.
	c.Data.Expires = date.Now(r).Add(accounts.CeremonyLifetime)
	r.Session().Put(ceremonyKeyPrefix+c.Purpose, c.Encode())
}

// takeCeremony takes the ceremony for purpose out of the session: it works
// once. Its challenge is also claimed in the cache store, so a session
// cookie saved from before (the default cookie driver keeps the session in
// the browser) cannot bring it back.
func takeCeremony(r *web.Request, purpose string) (accounts.Ceremony, error) {
	text, _ := r.Session().Get(ceremonyKeyPrefix + purpose).(string)
	r.Session().Forget(ceremonyKeyPrefix + purpose)
	c, err := accounts.DecodeCeremony(text, purpose, date.Now(r))
	if err != nil {
		return accounts.Ceremony{}, err
	}
	first, err := cache.Add(r, "pannier-passkey-challenge:"+c.Challenge(), true, accounts.CeremonyLifetime)
	if err != nil {
		return accounts.Ceremony{}, err
	}
	if !first {
		return accounts.Ceremony{}, &accounts.PasskeyError{Reason: accounts.PasskeyExpired}
	}
	return c, nil
}

// jsonOptions answers with the options for navigator.credentials, never
// cached.
func jsonOptions(options []byte) *web.Response {
	return noStore(web.JSON(json.RawMessage(options)))
}

// passkeyFailed answers a refused passkey with 422 and the reason in the
// person's language.
func (h *Handlers) passkeyFailed(r *web.Request, refused *accounts.PasskeyError) *web.Response {
	return web.JSON(map[string]any{"message": h.text(r, refused.Message())}).WithStatus(http.StatusUnprocessableEntity)
}

// jsonFail answers a fetch call's error: a store refusal as 422 or 403 with
// its message, anything else as it is.
func (h *Handlers) jsonFail(r *web.Request, err error) *web.Response {
	var (
		refused  *accounts.PasskeyError
		conflict *store.ConflictError
		invalid  *store.InvalidError
	)
	switch {
	case errors.As(err, &refused):
		return h.passkeyFailed(r, refused)
	case errors.As(err, &conflict):
		return web.JSON(map[string]any{"message": h.conflictText(r, conflict)}).WithStatus(http.StatusConflict)
	case errors.As(err, &invalid):
		return web.JSON(map[string]any{"errors": h.fieldErrors(r, invalid)}).WithStatus(http.StatusUnprocessableEntity)
	case errors.Is(err, accounts.ErrPasskeysUnavailable):
		return web.JSON(map[string]any{"message": h.text(r, i18n.M("server.passkeys.unavailable"))}).WithStatus(http.StatusNotFound)
	}
	return web.Fail(err)
}

// --- Signing in --------------------------------------------------------------

type signInOptionsInput struct {
	// Conditional asks for the email field's autofill instead of a dialog.
	Conditional bool `json:"conditional"`
}

// passkeySignInOptions starts signing in with a passkey: the challenge is
// kept in the session for 5 minutes. The autofill and the button share one
// place, so the newest request wins.
func (h *Handlers) passkeySignInOptions(r *web.Request) *web.Response {
	in, _ := jsonbody.Decode[signInOptionsInput](r)
	rp, err := h.relyingParty(r)
	if err != nil {
		return h.jsonFail(r, err)
	}
	options, c, err := accounts.BeginSignIn(rp, in.Conditional)
	if err != nil {
		return web.Fail(err)
	}
	keepCeremony(r, c)
	return jsonOptions(options)
}

type passkeyAnswer struct {
	// Credential is the PublicKeyCredential as JSON (its toJSON()).
	Credential json.RawMessage `json:"credential"`
	Remember   bool            `json:"remember"`
}

// passkeySignIn checks the browser's answer and signs its user in. Failures
// count towards the per-address sign-in limit, as wrong passwords do; there
// is no address to count per account.
func (h *Handlers) passkeySignIn(r *web.Request) *web.Response {
	in, err := jsonbody.Decode[passkeyAnswer](r)
	if err != nil || len(in.Credential) == 0 {
		return web.Abort(http.StatusBadRequest)
	}
	// Taken before the answer is checked, atomically, as a password's is.
	addressKey := "pannier-sign-in-ip:" + r.IPNetwork()
	if _, err := rate.Attempt(r, addressKey, signInPerAddress); err != nil {
		var tooMany *rate.TooManyAttemptsError
		if errors.As(err, &tooMany) {
			return h.tooManySignIns(r, tooMany)
		}
		return web.Fail(err)
	}
	rp, err := h.relyingParty(r)
	if err != nil {
		return h.jsonFail(r, err)
	}
	c, err := takeCeremony(r, accounts.CeremonySignIn)
	var user accounts.User
	if err == nil {
		user, _, err = accounts.FinishSignIn(r, rp, c, in.Credential, h.lastUsedIP(r))
	}
	var refused *accounts.PasskeyError
	if errors.As(err, &refused) {
		if _, err := accounts.RecordPasskeyFailure(r, refused, accounts.CeremonySignIn); err != nil {
			laravel.Report(r, err)
		}
		return h.passkeyFailed(r, refused)
	}
	if err != nil {
		return web.Fail(err)
	}
	// A service account has no passkeys; this keeps it so whatever the
	// table holds.
	if user.IsService() {
		return h.passkeyFailed(r, &accounts.PasskeyError{Reason: accounts.PasskeyUnknown})
	}
	// Only someone holding the passkey learns that the account is
	// deactivated.
	if !user.Active() {
		reportSignIn(r, &user, audit.Failed, "deactivated", "passkey")
		return web.JSON(map[string]any{"message": h.text(r, i18n.M("server.auth.deactivated"))}).WithStatus(http.StatusUnprocessableEntity)
	}
	shown := h.language(r)
	// A passkey is two factors on its own: a code asked for after a
	// password on this browser is no longer waited for.
	r.Session().Forget(secondStepKey)
	if err := auth.Login(r, &user, in.Remember); err != nil {
		return web.Fail(err)
	}
	accounts.StampSession(r.Session(), &user)
	markConfirmed(r, &user)
	after, err := h.keepChosenLanguage(r, user)
	if err != nil {
		return web.Fail(err)
	}
	reportSignIn(r, &user, audit.OK, "", "passkey")
	return noStore(web.JSON(map[string]any{"location": h.Path + "/", "reload": shown.Tag != after.Tag}))
}

// reportSignIn records a sign-in of u, or a refused one, with how they
// signed in.
func reportSignIn(r *web.Request, u *accounts.User, outcome audit.Outcome, reason, method string) {
	e := audit.Event{Event: audit.SignedIn, Outcome: outcome, Subject: u.TableName(), SubjectID: u.ID,
		Data: map[string]any{"title": u.Name, "method": method}}
	if outcome != audit.OK {
		e.Event = audit.SignInFailed
		e.Data["reason"] = reason
	}
	report(r, e.Actor(u.Principal()))
}

// lastUsedIP is the request's address as the IP setting keeps it, for a
// passkey's last use.
func (h *Handlers) lastUsedIP(r *web.Request) string {
	o, _ := audit.OriginOf(r)
	return o.IP
}

// --- Proving who you are ---------------------------------------------------------

type confirmInput struct {
	Password   string          `json:"password"`
	Credential json.RawMessage `json:"credential"`
}

// confirmLimit is how many wrong passwords or passkeys Account's
// confirmation takes a minute per user, as sign-in does per account.
var confirmLimit = rate.PerMinute(5)

// confirmOptions starts proving who you are with one of your passkeys.
func (h *Handlers) confirmOptions(r *web.Request) *web.Response {
	u := accounts.Current(r)
	rp, err := h.relyingParty(r)
	if err != nil {
		return h.jsonFail(r, err)
	}
	options, c, err := accounts.BeginConfirm(r, rp, *u)
	if err != nil {
		return h.jsonFail(r, err)
	}
	keepCeremony(r, c)
	return jsonOptions(options)
}

// confirm proves who the signed-in person is, with their password or one of
// their passkeys, for the next 5 minutes.
func (h *Handlers) confirm(r *web.Request) *web.Response {
	in, err := jsonbody.Decode[confirmInput](r)
	if err != nil {
		return web.Abort(http.StatusBadRequest)
	}
	u := accounts.Current(r)
	// Taken before the password or passkey is checked, atomically, so a
	// parallel burst cannot pass it; cleared on success.
	key := "pannier-confirm:" + u.ID
	if _, err := rate.Attempt(r, key, confirmLimit); err != nil {
		var tooMany *rate.TooManyAttemptsError
		if errors.As(err, &tooMany) {
			return h.tooManySignIns(r, tooMany)
		}
		return web.Fail(err)
	}
	if len(in.Credential) > 0 {
		rp, err := h.relyingParty(r)
		if err != nil {
			return h.jsonFail(r, err)
		}
		c, err := takeCeremony(r, accounts.CeremonyConfirm)
		if err == nil {
			_, err = accounts.FinishConfirm(r, rp, c, *u, in.Credential, h.lastUsedIP(r))
		}
		var refused *accounts.PasskeyError
		if errors.As(err, &refused) {
			if refused.User == nil {
				refused.User = u
			}
			if _, err := accounts.RecordPasskeyFailure(r, refused, accounts.CeremonyConfirm); err != nil {
				laravel.Report(r, err)
			}
			return h.passkeyFailed(r, refused)
		}
		if err != nil {
			return web.Fail(err)
		}
	} else if !u.HasPassword() || !hash.Check(in.Password, u.Password) {
		return web.JSON(map[string]any{"errors": map[string][]string{
			"password": {h.text(r, i18n.M("server.passkeys.wrongPassword"))},
		}}).WithStatus(http.StatusUnprocessableEntity)
	}
	if err := rate.Clear(r, key); err != nil {
		return web.Fail(err)
	}
	markConfirmed(r, u)
	return noStore(web.JSON(map[string]any{"confirmedUntil": confirmedUntil(r, u).UTC()}))
}

// --- Your passkeys --------------------------------------------------------------------

// registrationOptions starts adding a passkey, after proving who you are.
func (h *Handlers) registrationOptions(r *web.Request) *web.Response {
	u := accounts.Current(r)
	if confirmedUntil(r, u).IsZero() {
		return h.needsConfirmation(r)
	}
	rp, err := h.relyingParty(r)
	if err != nil {
		return h.jsonFail(r, err)
	}
	options, c, err := accounts.BeginRegistration(r, rp, *u)
	if err != nil {
		return h.jsonFail(r, err)
	}
	keepCeremony(r, c)
	return jsonOptions(options)
}

// storePasskey checks the browser's new passkey and keeps it, named after
// its authenticator when Pannier knows it. The admin then offers to rename
// it.
func (h *Handlers) storePasskey(r *web.Request) *web.Response {
	in, err := jsonbody.Decode[passkeyAnswer](r)
	if err != nil || len(in.Credential) == 0 {
		return web.Abort(http.StatusBadRequest)
	}
	u := accounts.Current(r)
	if confirmedUntil(r, u).IsZero() {
		return h.needsConfirmation(r)
	}
	rp, err := h.relyingParty(r)
	if err != nil {
		return h.jsonFail(r, err)
	}
	c, err := takeCeremony(r, accounts.CeremonyRegister)
	if err != nil {
		return h.jsonFail(r, err)
	}
	p, err := accounts.FinishRegistration(r, u.Principal(), rp, c, u.ID, in.Credential, "", h.text(r, i18n.M("server.passkeys.defaultName")))
	if err != nil {
		return h.jsonFail(r, err)
	}
	h.flash(r, i18n.M("server.passkeys.added", "name", p.Name))
	return noStore(web.JSON(map[string]any{"passkey": passkeyProps(p)}))
}

type renameInput struct {
	Name string `json:"name"`
}

func (h *Handlers) renamePasskey(r *web.Request) *web.Response {
	in, err := jsonbody.Decode[renameInput](r)
	if err != nil {
		return web.Abort(http.StatusBadRequest)
	}
	u := accounts.Current(r)
	p, err := accounts.RenamePasskey(r, u.Principal(), u.ID, r.PathValue("passkey"), in.Name)
	if err != nil {
		return h.fail(r, err)
	}
	h.flash(r, i18n.M("server.passkeys.renamed", "name", p.Name))
	return web.Back()
}

// destroyPasskey removes one of your passkeys. It asks for nothing more: it
// only takes a way in away, and the rule on passkeys without a password
// keeps you from locking yourself out.
func (h *Handlers) destroyPasskey(r *web.Request) *web.Response {
	u := accounts.Current(r)
	p, err := accounts.DeletePasskey(r, u.Principal(), u.ID, r.PathValue("passkey"))
	if err != nil {
		return h.fail(r, err)
	}
	h.flash(r, i18n.M("server.passkeys.removed", "name", p.Name))
	return web.Back()
}

// removePassword removes your password, once you have two passkeys and
// proved who you are. Like any password change it ends your other
// sessions; this one signs in again under the new fingerprint.
func (h *Handlers) removePassword(r *web.Request) *web.Response {
	u := accounts.Current(r)
	if confirmedUntil(r, u).IsZero() {
		return h.needsConfirmation(r)
	}
	saved, err := accounts.RemovePassword(r, u.Principal(), u.ID)
	if err != nil {
		return h.fail(r, err)
	}
	if err := auth.Login(r, &saved, false); err != nil {
		return web.Fail(err)
	}
	accounts.StampSession(r.Session(), &saved)
	markConfirmed(r, &saved)
	h.notify(r, NewNotice(r, NoticePasswordChanged, saved))
	h.flash(r, i18n.M("server.passkeys.passwordRemoved"))
	return web.Back()
}

// passkeyProps describes a passkey for Account and Users, without its key.
func passkeyProps(p accounts.Passkey) map[string]any {
	return map[string]any{
		"id": p.ID, "name": p.Name, "createdAt": p.CreatedAt, "lastUsedAt": p.LastUsedAt, "lastUsedIp": p.LastUsedIP,
		"synced": p.BackupState,
	}
}

func passkeyList(r *web.Request, userID string) ([]map[string]any, error) {
	keys, err := accounts.ListPasskeys(r, userID)
	if err != nil {
		return nil, err
	}
	out := make([]map[string]any, 0, len(keys))
	for _, p := range keys {
		out = append(out, passkeyProps(p))
	}
	return out, nil
}

// accountPasskeys is what Account shows about passkeys: whether they can be
// used here, yours, whether you have a password, and until when you may
// change them without proving who you are again.
func (h *Handlers) accountPasskeys(r *web.Request, u *accounts.User) (map[string]any, error) {
	list, err := passkeyList(r, u.ID)
	if err != nil {
		return nil, err
	}
	var until any
	if t := confirmedUntil(r, u); !t.IsZero() {
		until = t.UTC()
	}
	return map[string]any{
		"available": h.PasskeysAvailable(r), "list": list, "hasPassword": u.HasPassword(),
		"confirmedUntil": until, "minimum": accounts.MinPasskeysWithoutPassword,
	}, nil
}

// --- On Users ------------------------------------------------------------------

// destroyUserPasskey removes a user's passkey, such as one on a lost
// device, for someone whose role covers the user's (ADR 0038).
func (h *Handlers) destroyUserPasskey(r *web.Request) *web.Response {
	u, err := h.manageUser(r)
	if err != nil {
		return h.fail(r, err)
	}
	p, err := accounts.DeletePasskey(r, principal(r), u.ID, r.PathValue("passkey"))
	if err != nil {
		return h.fail(r, err)
	}
	h.flash(r, i18n.M("server.passkeys.removedUser", "name", p.Name, "user", u.Name))
	return web.Back()
}

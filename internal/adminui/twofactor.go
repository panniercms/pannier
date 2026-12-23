package adminui

import (
	"errors"
	"maps"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/auth"
	"go.laravel.com/cache"
	"go.laravel.com/date"
	"go.laravel.com/inertia"
	"go.laravel.com/rate"
	"go.laravel.com/web"

	"github.com/panniercms/pannier/i18n"
	"github.com/panniercms/pannier/internal/accounts"
	"github.com/panniercms/pannier/internal/audit"
	"github.com/panniercms/pannier/internal/qrcode"

	"github.com/panniercms/pannier/internal/jsonbody"
)

// A second factor in the admin (ADR 0038, phase 2b): the code asked for
// after a correct password, setting TOTP up on Account, recovery codes, and
// administrators removing a user's second factor on Users.
//
// After a correct password, a user with TOTP is not signed in: the session
// holds "password checked for this user" for 5 minutes (auth.Validate, not
// auth.Login) and the browser goes to the code page. A code, a recovery
// code or a passkey then signs in. A passkey is two factors on its own, so
// signing in with one never asks for a code; a password reset does.

const (
	// secondStepKey holds the pending sign-in: "userID|unix|remember|via".
	secondStepKey = "pannier.second_step"
	// recoveryCodesFlash shows new recovery codes once.
	recoveryCodesFlash = "pannier.recoveryCodes"
)

// SecondStepWindow is how long a checked password waits for its code.
const SecondStepWindow = 5 * time.Minute

// factorLimit is 5 wrong codes per user, then one try every 30 seconds (ADR
// 0038, section 7), refilling steadily like the sign-in limits.
var factorLimit = rate.Per(5, 5*30*time.Second)

// secondStepPagesPerMinute limits the code page per IP address as well, so
// many pending sign-ins cannot be tried from one address.
const secondStepPagesPerMinute = 30

// holdSecondStep keeps "password checked for u" in the session and returns
// the redirect to the code page. via is "password" or "reset".
func (h *Handlers) holdSecondStep(r *web.Request, u *accounts.User, remember bool, via string) *web.Response {
	r.Session().Put(secondStepKey, strings.Join([]string{
		u.ID, strconv.FormatInt(date.Now(r).Unix(), 10), strconv.FormatBool(remember), via,
	}, "|"))
	return web.Redirect(h.Path + "/two-factor")
}

// pendingSignIn is a sign-in waiting for its second factor.
type pendingSignIn struct {
	user     accounts.User
	remember bool
	via      string
}

// pendingSecondStep reads the pending sign-in from the session: false when
// there is none, it is older than SecondStepWindow, or its user is gone,
// deactivated or no longer has a second factor.
func (h *Handlers) pendingSecondStep(r *web.Request) (pendingSignIn, bool) {
	value, _ := r.Session().Get(secondStepKey).(string)
	parts := strings.Split(value, "|")
	if len(parts) != 4 {
		return pendingSignIn{}, false
	}
	at, err := strconv.ParseInt(parts[1], 10, 64)
	if err != nil || !date.Now(r).Before(time.Unix(at, 0).Add(SecondStepWindow)) {
		return pendingSignIn{}, false
	}
	u, err := accounts.FindUser(r, parts[0])
	if err != nil || !u.Active() || u.IsService() {
		return pendingSignIn{}, false
	}
	return pendingSignIn{user: u, remember: parts[2] == "true", via: parts[3]}, true
}

// secondStepExpired sends the browser back to the sign-in page.
func (h *Handlers) secondStepExpired(r *web.Request) *web.Response {
	r.Session().Forget(secondStepKey)
	h.flash(r, i18n.M("server.totp.expired"))
	return web.Redirect(h.Path + "/login")
}

func (h *Handlers) secondStepProps(r *web.Request, p pendingSignIn) (inertia.Props, error) {
	f, _, err := accounts.FindFactors(r, p.user.ID)
	if err != nil {
		return nil, err
	}
	return inertia.Props{
		"email": p.user.Email, "languages": h.languageOptions(),
		// The secret cannot be read under this APP_KEY: only a recovery
		// code or a passkey works, so the page starts with recovery codes.
		"unreadable": f.SecretState(r) == accounts.SecretUnreadable,
		"passkeys":   h.PasskeysAvailable(r),
		"digits":     accounts.TOTPDigits,
	}, nil
}

// secondStepPage asks for the code.
func (h *Handlers) secondStepPage(r *web.Request) *web.Response {
	p, ok := h.pendingSecondStep(r)
	if !ok {
		if accounts.Current(r) != nil {
			return web.Redirect(h.Path + "/")
		}
		return h.secondStepExpired(r)
	}
	props, err := h.secondStepProps(r, p)
	if err != nil {
		return web.Fail(err)
	}
	return noStore(inertia.Render("TwoFactor", props))
}

type secondStepInput struct {
	Code     string `json:"code"`
	Recovery bool   `json:"recovery"`
}

// secondStep checks a code or a recovery code and signs the person in.
func (h *Handlers) secondStep(r *web.Request) *web.Response {
	in, err := jsonbody.Decode[secondStepInput](r)
	if err != nil {
		return web.Abort(http.StatusBadRequest)
	}
	p, ok := h.pendingSecondStep(r)
	if !ok {
		return h.secondStepExpired(r)
	}
	method := "totp"
	if in.Recovery {
		method = "recovery_code"
	}
	if strings.TrimSpace(in.Code) == "" {
		key := "server.totp.codeRequired"
		if in.Recovery {
			key = "server.totp.recoveryRequired"
		}
		return web.Invalid("code", h.text(r, i18n.M(key)))
	}
	// The attempt is taken before the code is checked, atomically, so a
	// burst of parallel codes cannot all pass a check made before any of
	// them counted; a right code clears it.
	limitKey := "pannier-second-factor:" + p.user.ID
	if _, err := rate.Attempt(r, limitKey, factorLimit); err != nil {
		var tooMany *rate.TooManyAttemptsError
		if !errors.As(err, &tooMany) {
			return web.Fail(err)
		}
		// Recorded once per lockout, as sign-in throttling is.
		if first, err := cache.Add(r, "pannier-second-factor-lockout:"+p.user.ID, true, max(tooMany.RetryAfter, time.Second)); err == nil && first {
			if _, err := accounts.RecordFactorFailure(r, p.user, nil, method, true); err != nil {
				laravel.Report(r, err)
			}
		}
		return h.tooManyCodes(r, p, tooMany)
	}
	left := -1
	if in.Recovery {
		left, err = accounts.UseRecoveryCode(r, p.user.ID, in.Code, date.Now(r))
	} else {
		err = accounts.VerifyTOTP(r, p.user.ID, in.Code, date.Now(r))
	}
	var refused *accounts.FactorError
	if errors.As(err, &refused) {
		if refused.Reason == accounts.FactorNone {
			// Removed by an administrator meanwhile: sign in again.
			return h.secondStepExpired(r)
		}
		if _, err := accounts.RecordFactorFailure(r, p.user, refused, method, false); err != nil {
			laravel.Report(r, err)
		}
		return web.Invalid("code", h.text(r, refused.Message()))
	}
	if err != nil {
		return web.Fail(err)
	}
	if err := rate.Clear(r, limitKey); err != nil {
		return web.Fail(err)
	}
	r.Session().Forget(secondStepKey)
	shown := h.language(r)
	u := p.user
	if err := auth.Login(r, &u, p.remember); err != nil {
		return web.Fail(err)
	}
	accounts.StampSession(r.Session(), &u)
	markConfirmed(r, &u)
	after, err := h.keepChosenLanguage(r, u)
	if err != nil {
		return web.Fail(err)
	}
	e := audit.Event{Event: audit.SignedIn, Outcome: audit.OK, Subject: u.TableName(), SubjectID: u.ID,
		Data: map[string]any{"title": u.Name, "method": "password", "second_factor": method}}
	if p.via == "reset" {
		e.Data["reset"] = true
	}
	report(r, e.Actor(u.Principal()))
	if in.Recovery {
		f, _, err := accounts.FindFactors(r, u.ID)
		if err != nil {
			return web.Fail(err)
		}
		message := i18n.M("server.totp.recoveryUsed", "count", left)
		if f.SecretState(r) == accounts.SecretUnreadable {
			message = i18n.M("server.totp.setUpAgain")
		}
		r.Session().Flash("pannier.status", h.Languages.Render(after.Tag, message))
		return h.redirectIn(shown, after, h.Path+"/account#two-factor")
	}
	return h.redirectIn(shown, after, h.Path+"/")
}

// tooManyCodes answers a throttled code with 429 and Retry-After, and the
// page again with the message under the field.
func (h *Handlers) tooManyCodes(r *web.Request, p pendingSignIn, tooMany *rate.TooManyAttemptsError) *web.Response {
	seconds := max(int(math.Ceil(tooMany.RetryAfter.Seconds())), 1)
	props, err := h.secondStepProps(r, p)
	if err != nil {
		return web.Fail(err)
	}
	props["errors"] = map[string]string{"code": h.text(r, i18n.M("server.auth.throttled", "count", seconds))}
	res := noStore(inertia.Render("TwoFactor", props)).WithStatus(http.StatusTooManyRequests)
	maps.Copy(res.Header, tooMany.Header())
	return res
}

// --- On Account ----------------------------------------------------------------

// accountSecondFactor is what Account shows about the second factor: never
// the secret or a code.
func (h *Handlers) accountSecondFactor(r *web.Request, u *accounts.User) (map[string]any, error) {
	f, ok, err := accounts.FindFactors(r, u.ID)
	if err != nil {
		return nil, err
	}
	out := map[string]any{
		"on": ok && f.TOTP(), "confirmedAt": nil, "recoveryLeft": 0, "state": accounts.SecretOK,
		"recoveryTotal": accounts.RecoveryCodeCount, "digits": accounts.TOTPDigits,
	}
	if ok && f.TOTP() {
		out["confirmedAt"], out["recoveryLeft"], out["state"] = f.ConfirmedAt, f.RecoveryCodesLeft(), f.SecretState(r)
	}
	return out, nil
}

// beginTOTP starts setting TOTP up, after proving who you are: a new secret
// for the QR code and to type, kept until a code from it is entered.
func (h *Handlers) beginTOTP(r *web.Request) *web.Response {
	u := accounts.Current(r)
	if confirmedUntil(r, u).IsZero() {
		return h.needsConfirmation(r)
	}
	secret, err := accounts.BeginTOTP(r, *u, date.Now(r))
	if err != nil {
		return h.jsonFail(r, err)
	}
	uri := accounts.OTPAuthURI(siteName(r), u.Email, secret)
	code, err := qrcode.Encode(uri)
	if err != nil {
		return web.Fail(err)
	}
	return noStore(web.JSON(map[string]any{
		"secret": secret, "grouped": accounts.GroupSecret(secret), "uri": uri,
		"qr": map[string]any{"size": code.Size + 2*qrcode.QuietZone, "path": code.SVGPath()},
	}))
}

type codeInput struct {
	Code string `json:"code"`
}

// totpSetupLimit is how many wrong codes setting TOTP up takes a minute.
var totpSetupLimit = rate.PerMinute(5)

// confirmTOTP turns TOTP on with a code from the new secret, and shows the
// recovery codes once.
func (h *Handlers) confirmTOTP(r *web.Request) *web.Response {
	in, err := jsonbody.Decode[codeInput](r)
	if err != nil {
		return web.Abort(http.StatusBadRequest)
	}
	u := accounts.Current(r)
	if strings.TrimSpace(in.Code) == "" {
		return web.Invalid("code", h.text(r, i18n.M("server.totp.codeRequired")))
	}
	key := "pannier-totp-setup:" + u.ID
	// Taken before the code is checked, atomically; cleared on success.
	if _, err := rate.Attempt(r, key, totpSetupLimit); err != nil {
		var tooMany *rate.TooManyAttemptsError
		if errors.As(err, &tooMany) {
			seconds := max(int(math.Ceil(tooMany.RetryAfter.Seconds())), 1)
			return web.Invalid("code", h.text(r, i18n.M("server.auth.throttled", "count", seconds)))
		}
		return web.Fail(err)
	}
	codes, err := accounts.ConfirmTOTP(r, u.Principal(), *u, in.Code, date.Now(r))
	var refused *accounts.FactorError
	if errors.As(err, &refused) {
		return web.Invalid("code", h.text(r, refused.Message()))
	}
	if err != nil {
		return h.fail(r, err)
	}
	if err := rate.Clear(r, key); err != nil {
		return web.Fail(err)
	}
	r.Session().Flash(recoveryCodesFlash, strings.Join(codes, "\n"))
	h.flash(r, i18n.M("server.totp.on"))
	return web.Back()
}

// regenerateRecoveryCodes replaces your recovery codes, after proving who
// you are, and shows the new ones once.
func (h *Handlers) regenerateRecoveryCodes(r *web.Request) *web.Response {
	u := accounts.Current(r)
	if confirmedUntil(r, u).IsZero() {
		return h.needsConfirmation(r)
	}
	codes, err := accounts.RegenerateRecoveryCodes(r, u.Principal(), *u, date.Now(r))
	if err != nil {
		return h.fail(r, err)
	}
	r.Session().Flash(recoveryCodesFlash, strings.Join(codes, "\n"))
	h.flash(r, i18n.M("server.totp.newRecoveryCodes"))
	return web.Back()
}

// removeTOTP turns your second factor off, after proving who you are.
func (h *Handlers) removeTOTP(r *web.Request) *web.Response {
	u := accounts.Current(r)
	if confirmedUntil(r, u).IsZero() {
		return h.needsConfirmation(r)
	}
	if _, _, err := accounts.RemoveSecondFactor(r, u.Principal(), u.ID); err != nil {
		return h.fail(r, err)
	}
	h.flash(r, i18n.M("server.totp.off"))
	return web.Back()
}

// --- On Users ------------------------------------------------------------------

// removeUserSecondFactor removes a user's second factor, such as after a
// lost phone and lost recovery codes, for someone whose role covers the
// user's (ADR 0038). Your own is removed on Account.
func (h *Handlers) removeUserSecondFactor(r *web.Request) *web.Response {
	u, err := h.manageUser(r)
	if err != nil {
		return h.fail(r, err)
	}
	if u.ID == accounts.Current(r).ID {
		h.flashError(r, h.text(r, i18n.M("server.totp.ownOnAccount")))
		return web.Back()
	}
	if _, _, err := accounts.RemoveSecondFactor(r, principal(r), u.ID); err != nil {
		return h.fail(r, err)
	}
	h.flash(r, i18n.M("server.totp.removedUser", "user", u.Name))
	return web.Back()
}

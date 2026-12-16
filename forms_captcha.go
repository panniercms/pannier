package pannier

import (
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"go.laravel.com/config"
	"go.laravel.com/httpclient"
	"go.laravel.com/web"

	"github.com/panniercms/pannier/forms"
)

// Captcha for forms (ADR 0034, section 4, phase 3). Off by default: with
// no provider in FormsConfig.Captcha, no form shows one, the admin hides
// the form's captcha box, and nothing talks to a third party. With one,
// a form whose captcha box is ticked puts the provider and its site key in
// its definition, pannier::form draws the provider's widget, and the submit
// handler checks the widget's token with the provider before the answers
// are validated. A failed check is a 422 on _captcha and stores nothing;
// a provider that cannot be reached stores the submission as spam, with
// the reason "captcha unavailable", rather than lose it.

// Captcha is a captcha provider. Pannier has Turnstile, HCaptcha and
// ReCAPTCHA; any other provider implements this interface, and the site
// draws its widget with its own copy of the pannier::captcha view.
type Captcha interface {
	// Provider is the provider's name in a form's definition, such as
	// "turnstile".
	Provider() string
	// PublicKey is the site key the widget is drawn with. It is public:
	// it is in every page that shows the widget.
	PublicKey() string
	// Field is the key the widget's token is sent under, such as
	// "cf-turnstile-response".
	Field() string
	// Verify asks the provider whether token, sent by a visitor from the
	// IP address ip, is a pass. An error means the provider could not
	// answer (it is down, or the site's secret is wrong): the submission
	// is kept as spam rather than lost.
	Verify(ctx context.Context, token, ip string) (bool, error)
}

// Turnstile is Cloudflare Turnstile, the provider the docs show. Empty
// fields are read from TURNSTILE_SITE_KEY and TURNSTILE_SECRET.
type Turnstile struct {
	SiteKey string
	Secret  string
}

// HCaptcha is hCaptcha. Empty fields are read from HCAPTCHA_SITE_KEY and
// HCAPTCHA_SECRET.
type HCaptcha struct {
	SiteKey string
	Secret  string
}

// ReCAPTCHA is Google reCAPTCHA: version 2 (the "I'm not a robot" box),
// or version 3 (no box; a score for each submission) when MinScore is
// set, from 0.1 to 1. Empty fields are read from RECAPTCHA_SITE_KEY,
// RECAPTCHA_SECRET and RECAPTCHA_MIN_SCORE. reCAPTCHA sends visitors'
// data to Google: a site that uses it names it in its privacy notice.
type ReCAPTCHA struct {
	SiteKey  string
	Secret   string
	MinScore float64
}

// The providers' verification endpoints, fixed in code.
const (
	TurnstileVerifyURL = "https://challenges.cloudflare.com/turnstile/v0/siteverify"
	HCaptchaVerifyURL  = "https://api.hcaptcha.com/siteverify"
	ReCAPTCHAVerifyURL = "https://www.google.com/recaptcha/api/siteverify"
)

// The limits of a verification: each try waits at most captchaTimeout for
// the provider (ADR 0034: 5 seconds), a try that cannot reach it or gets a
// 5xx is made again once, and the whole check ends after captchaTotal.
const (
	captchaTimeout  = 5 * time.Second
	captchaTotal    = 8 * time.Second
	captchaAttempts = 2
	captchaWait     = 250 * time.Millisecond
	// maxCaptchaToken is the longest token sent on: Turnstile's are at
	// most 2,048 characters, the others' shorter.
	maxCaptchaToken = 4096
)

func (t Turnstile) Provider() string  { return "turnstile" }
func (t Turnstile) PublicKey() string { return t.SiteKey }
func (t Turnstile) Field() string     { return "cf-turnstile-response" }

// Verify checks a Turnstile token. The idempotency key lets a second try
// after a lost answer get the first try's outcome, not "already used".
func (t Turnstile) Verify(ctx context.Context, token, ip string) (bool, error) {
	form := url.Values{"secret": {t.Secret}, "response": {token}, "idempotency_key": {uuid.NewString()}}
	if ip != "" {
		form.Set("remoteip", ip)
	}
	a, err := siteVerify(ctx, "Turnstile", TurnstileVerifyURL, form)
	if err != nil {
		return false, err
	}
	return a.outcome("Turnstile")
}

func (h HCaptcha) Provider() string  { return "hcaptcha" }
func (h HCaptcha) PublicKey() string { return h.SiteKey }
func (h HCaptcha) Field() string     { return "h-captcha-response" }

// Verify checks an hCaptcha token, for this site key.
func (h HCaptcha) Verify(ctx context.Context, token, ip string) (bool, error) {
	form := url.Values{"secret": {h.Secret}, "response": {token}, "sitekey": {h.SiteKey}}
	if ip != "" {
		form.Set("remoteip", ip)
	}
	a, err := siteVerify(ctx, "hCaptcha", HCaptchaVerifyURL, form)
	if err != nil {
		return false, err
	}
	return a.outcome("hCaptcha")
}

// Provider is "recaptcha" for version 2 and "recaptcha-v3" for version 3,
// which a front end draws differently.
func (c ReCAPTCHA) Provider() string {
	if c.MinScore > 0 {
		return "recaptcha-v3"
	}
	return "recaptcha"
}
func (c ReCAPTCHA) PublicKey() string { return c.SiteKey }
func (c ReCAPTCHA) Field() string     { return "g-recaptcha-response" }

// Verify checks a reCAPTCHA token; for version 3, its score must be at
// least MinScore.
func (c ReCAPTCHA) Verify(ctx context.Context, token, ip string) (bool, error) {
	form := url.Values{"secret": {c.Secret}, "response": {token}}
	if ip != "" {
		form.Set("remoteip", ip)
	}
	a, err := siteVerify(ctx, "reCAPTCHA", ReCAPTCHAVerifyURL, form)
	if err != nil {
		return false, err
	}
	ok, err := a.outcome("reCAPTCHA")
	if !ok || err != nil || c.MinScore <= 0 {
		return ok, err
	}
	// Version 3: a pass with no score is a version 2 key used as version 3.
	if a.Score == nil {
		return false, &CaptchaError{Provider: "reCAPTCHA", Reason: "the answer has no score: is the site key a version 3 key?"}
	}
	return *a.Score >= c.MinScore, nil
}

// CaptchaError is a provider that could not answer, or answered that the
// site's own settings are wrong. Its text never holds the secret or the
// visitor's token.
type CaptchaError struct {
	Provider string
	Reason   string
	Err      error
}

func (e *CaptchaError) Error() string {
	if e.Err != nil {
		return "captcha: " + e.Provider + ": " + e.Reason + ": " + e.Err.Error()
	}
	return "captcha: " + e.Provider + ": " + e.Reason
}

func (e *CaptchaError) Unwrap() error { return e.Err }

// siteAnswer is a siteverify answer, the shape the three providers share.
type siteAnswer struct {
	Success    bool     `json:"success"`
	ErrorCodes []string `json:"error-codes"`
	Score      *float64 `json:"score"`
	retried    bool
}

// The error codes that mean the site's settings are wrong, not the
// visitor's token: the check cannot work for anyone until they are fixed.
var siteErrorCodes = []string{
	"missing-input-secret", "invalid-input-secret", "sitekey-secret-mismatch", "invalid-sitekey",
	"missing-remoteip", "invalid-remoteip", "bad-request", "internal-error", "not-using-dummy-passcode",
	"not-using-dummy-secret",
}

// outcome reads an answer: a pass, a token refused, or an error when the
// codes blame the site's settings or the provider. A token reported as
// already used on a second try is the first try's answer, lost on the
// way: the provider's outcome is unknown, so it is an error too.
func (a siteAnswer) outcome(provider string) (bool, error) {
	if a.Success {
		return true, nil
	}
	for _, code := range a.ErrorCodes {
		if slices.Contains(siteErrorCodes, code) {
			return false, &CaptchaError{Provider: provider, Reason: "the provider refused the site's settings (" + code + ")"}
		}
		if a.retried && (code == "timeout-or-duplicate" || code == "already-seen-response" || code == "invalid-or-already-seen-response") {
			return false, &CaptchaError{Provider: provider, Reason: "the first try's answer was lost (" + code + ")"}
		}
	}
	return false, nil
}

// siteVerify posts form to a provider's siteverify endpoint with Laravel
// Go's HTTP client, trying again once when the provider cannot be reached
// or answers with a 5xx or 429.
func siteVerify(ctx context.Context, provider, endpoint string, form url.Values) (siteAnswer, error) {
	ctx, cancel := context.WithTimeout(ctx, captchaTotal)
	defer cancel()
	var last error
	for attempt := 1; attempt <= captchaAttempts; attempt++ {
		if attempt > 1 {
			select {
			case <-ctx.Done():
				return siteAnswer{}, &CaptchaError{Provider: provider, Reason: "no answer in time", Err: last}
			case <-time.After(captchaWait):
			}
		}
		res, err := httpclient.Timeout(captchaTimeout).AcceptJSON().Form(form).Post(ctx, endpoint)
		if err != nil {
			last = err
			continue
		}
		if res.Status >= 500 || res.Status == http.StatusTooManyRequests {
			last = fmt.Errorf("HTTP %d", res.Status)
			continue
		}
		var a siteAnswer
		if !res.Successful() || json.Unmarshal(res.Body, &a) != nil {
			return siteAnswer{}, &CaptchaError{Provider: provider, Reason: fmt.Sprintf("an answer that is not a verification (HTTP %d)", res.Status)}
		}
		a.retried = attempt > 1
		return a, nil
	}
	return siteAnswer{}, &CaptchaError{Provider: provider, Reason: "the provider could not be reached", Err: last}
}

// captchaKeys are the keys the built-in widgets add to a form. A form's
// own fields are snake_case, so they never collide; the submit handler
// takes them out of the answers whichever provider the site has.
var captchaKeys = []string{"cf-turnstile-response", "h-captcha-response", "g-recaptcha-response"}

// resolveCaptcha fills a built-in provider's empty fields from the
// environment. A provider with no site key or secret after that is no
// provider: forms take submissions without a captcha, and pannier:doctor
// says why.
func resolveCaptcha(c Captcha, env *config.Env) (Captcha, captchaSetup) {
	lookup := func(name string) string {
		if env == nil {
			return ""
		}
		v, _ := env.Lookup(name)
		return strings.TrimSpace(v)
	}
	setup := captchaSetup{}
	switch p := c.(type) {
	case nil:
		return nil, setup
	case Turnstile:
		setup = fillKeys(&p.SiteKey, &p.Secret, "TURNSTILE_SITE_KEY", "TURNSTILE_SECRET", lookup)
		c = p
	case *Turnstile:
		return resolveCaptcha(*p, env)
	case HCaptcha:
		setup = fillKeys(&p.SiteKey, &p.Secret, "HCAPTCHA_SITE_KEY", "HCAPTCHA_SECRET", lookup)
		c = p
	case *HCaptcha:
		return resolveCaptcha(*p, env)
	case ReCAPTCHA:
		setup = fillKeys(&p.SiteKey, &p.Secret, "RECAPTCHA_SITE_KEY", "RECAPTCHA_SECRET", lookup)
		if p.MinScore == 0 {
			if v := lookup("RECAPTCHA_MIN_SCORE"); v != "" {
				if f, err := strconv.ParseFloat(v, 64); err == nil && f > 0 && f <= 1 {
					p.MinScore, setup.scoreFrom = f, "RECAPTCHA_MIN_SCORE"
				}
			}
		}
		c = p
	case *ReCAPTCHA:
		return resolveCaptcha(*p, env)
	default:
		setup.custom = true
	}
	setup.provider = c.Provider()
	if c.PublicKey() == "" || (!setup.custom && !setup.secretSet) {
		setup.missing = true
		return nil, setup
	}
	return c, setup
}

// captchaSetup says how the provider was configured, for pannier:doctor and
// the System page; it never holds the secret.
type captchaSetup struct {
	provider string
	// keyFrom and secretFrom name the environment variables the site key
	// and secret came from, or "" when the code set them.
	keyFrom, secretFrom, scoreFrom string
	// keyVar and secretVar are the variables a built-in provider reads.
	keyVar, secretVar string
	secretSet         bool
	// missing says the site key or secret is empty, so there is no captcha.
	missing bool
	custom  bool
}

func fillKeys(key, secret *string, keyVar, secretVar string, lookup func(string) string) captchaSetup {
	s := captchaSetup{keyVar: keyVar, secretVar: secretVar}
	if *key == "" {
		*key = lookup(keyVar)
		if *key != "" {
			s.keyFrom = keyVar
		}
	}
	if *secret == "" {
		*secret = lookup(secretVar)
		if *secret != "" {
			s.secretFrom = secretVar
		}
	}
	s.secretSet = *secret != ""
	return s
}

// captchaName is a provider's name for people.
func captchaName(provider string) string {
	switch provider {
	case "turnstile":
		return "Cloudflare Turnstile"
	case "hcaptcha":
		return "hCaptcha"
	case "recaptcha":
		return "Google reCAPTCHA v2"
	case "recaptcha-v3":
		return "Google reCAPTCHA v3"
	}
	return provider
}

// captchaCSP lists the sources a site's Content Security Policy must allow
// for a built-in provider's widget, as each provider documents them.
func captchaCSP(provider string) []string {
	switch provider {
	case "turnstile":
		return []string{"script-src https://challenges.cloudflare.com", "frame-src https://challenges.cloudflare.com"}
	case "hcaptcha":
		return []string{"script-src https://hcaptcha.com https://*.hcaptcha.com", "frame-src https://hcaptcha.com https://*.hcaptcha.com",
			"style-src https://hcaptcha.com https://*.hcaptcha.com", "connect-src https://hcaptcha.com https://*.hcaptcha.com"}
	case "recaptcha", "recaptcha-v3":
		return []string{"script-src https://www.google.com/recaptcha/ https://www.gstatic.com/recaptcha/",
			"frame-src https://www.google.com/recaptcha/ https://recaptcha.google.com/recaptcha/"}
	}
	return nil
}

// settleCaptcha gives a definition the site's captcha when the form asks
// for one.
func (g *Pannier) settleCaptcha(d *forms.Definition) {
	d.Captcha = nil
	if d.AsksCaptcha && g.captcha != nil {
		d.Captcha = &forms.Captcha{Provider: g.captcha.Provider(), SiteKey: g.captcha.PublicKey(), Field: g.captcha.Field()}
	}
}

// captchaUnavailable is the spam reason of a submission whose captcha
// could not be checked.
const captchaUnavailable = "captcha unavailable"

// checkCaptcha checks the token a submission carries, when its form asks
// for a captcha. It returns the spam reason when the provider could not
// answer, or a refusal message (in the visitor's language) when the check
// failed.
func (g *Pannier) checkCaptcha(ctx context.Context, d *forms.Definition, input map[string]any, ip string, text func(string) string) (spam, refusal string) {
	if d.Captcha == nil || g.captcha == nil {
		return "", ""
	}
	token, _ := input[g.captcha.Field()].(string)
	token = strings.TrimSpace(token)
	if token == "" {
		return "", text(forms.MsgCaptchaMissing)
	}
	if len(token) > maxCaptchaToken {
		return "", text(forms.MsgCaptchaFailed)
	}
	ok, err := g.captcha.Verify(ctx, token, ip)
	if err != nil {
		// The error names the provider and the reason, never the token or
		// the secret; the answers are not logged.
		slog.WarnContext(ctx, "pannier: the captcha could not be checked; the submission is kept as spam", "form", d.Slug, "error", err)
		return captchaUnavailable, ""
	}
	if !ok {
		return "", text(forms.MsgCaptchaFailed)
	}
	return "", ""
}

//go:embed assets/captcha.js
var captchaScript []byte

// captchaScriptPath is where the site's pages load Pannier's captcha
// script from, under Forms.Path.
func (g *Pannier) captchaScriptPath() string { return g.formsCfg.Path + "/captcha/v1.js" }

// serveCaptchaScript answers GET {Forms.Path}/captcha/v1.js: the small
// script that draws a built-in provider's widget in each form that asks
// for one, loads the provider's script once per page, and says so in the
// form when it cannot load.
func serveCaptchaScript(r *web.Request) *web.Response {
	return web.Text(string(captchaScript)).
		WithHeader("Content-Type", "text/javascript; charset=utf-8").
		WithHeader("Cache-Control", "public, max-age=86400").
		WithHeader("X-Content-Type-Options", "nosniff")
}

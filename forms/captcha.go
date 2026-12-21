package forms

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"time"

	"github.com/google/uuid"
	"go.laravel.com/httpclient"
)

// Captcha for forms (ADR 0034, section 4, phase 3). Off by default: with
// no provider in Config.Captcha, no form shows one, the admin hides the
// form's captcha box, and nothing talks to a third party. With one, a form
// whose captcha box is ticked puts the provider and its site key in its
// definition, pannier::form draws the provider's widget, and the submit
// handler checks the widget's token with the provider before the answers
// are validated. A failed check is a 422 on _captcha and stores nothing; a
// provider that cannot be reached stores the submission as spam, with the
// reason "captcha unavailable", rather than lose it.

// CaptchaProvider is a captcha provider. Pannier has Turnstile, HCaptcha
// and ReCAPTCHA; any other provider implements this interface, and the
// site draws its widget with its own copy of the pannier::captcha view.
type CaptchaProvider interface {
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

package pannier

import (
	"context"
	_ "embed"
	"log/slog"
	"strconv"
	"strings"

	"go.laravel.com/config"
	"go.laravel.com/web"

	"github.com/panniercms/pannier/forms"
	internalforms "github.com/panniercms/pannier/internal/forms"
)

// Captcha for forms (ADR 0034, section 4, phase 3). Off by default: with
// no provider in forms.Config.Captcha, no form shows one, the admin hides
// the form's captcha box, and nothing talks to a third party. With one,
// a form whose captcha box is ticked puts the provider and its site key in
// its definition, pannier::form draws the provider's widget, and the submit
// handler checks the widget's token with the provider before the answers
// are validated. A failed check is a 422 on _captcha and stores nothing;
// a provider that cannot be reached stores the submission as spam, with
// the reason "captcha unavailable", rather than lose it.

// The providers (forms.CaptchaProvider, forms.Turnstile, forms.HCaptcha,
// forms.ReCAPTCHA) and their checks are in package pannier/forms. What
// follows reads their keys from the environment, tells pannier:doctor how
// they were set up, and checks a submission's token.

// maxCaptchaToken is the longest token sent on: Turnstile's are at most
// 2,048 characters, the others' shorter.
const maxCaptchaToken = 4096

// captchaKeys are the keys the built-in widgets add to a form. A form's
// own fields are snake_case, so they never collide; the submit handler
// takes them out of the answers whichever provider the site has.
var captchaKeys = []string{"cf-turnstile-response", "h-captcha-response", "g-recaptcha-response"}

// resolveCaptcha fills a built-in provider's empty fields from the
// environment. A provider with no site key or secret after that is no
// provider: forms take submissions without a captcha, and pannier:doctor
// says why.
func resolveCaptcha(c forms.CaptchaProvider, env *config.Env) (forms.CaptchaProvider, captchaSetup) {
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
	case forms.Turnstile:
		setup = fillKeys(&p.SiteKey, &p.Secret, "TURNSTILE_SITE_KEY", "TURNSTILE_SECRET", lookup)
		c = p
	case *forms.Turnstile:
		return resolveCaptcha(*p, env)
	case forms.HCaptcha:
		setup = fillKeys(&p.SiteKey, &p.Secret, "HCAPTCHA_SITE_KEY", "HCAPTCHA_SECRET", lookup)
		c = p
	case *forms.HCaptcha:
		return resolveCaptcha(*p, env)
	case forms.ReCAPTCHA:
		setup = fillKeys(&p.SiteKey, &p.Secret, "RECAPTCHA_SITE_KEY", "RECAPTCHA_SECRET", lookup)
		if p.MinScore == 0 {
			if v := lookup("RECAPTCHA_MIN_SCORE"); v != "" {
				if f, err := strconv.ParseFloat(v, 64); err == nil && f > 0 && f <= 1 {
					p.MinScore, setup.scoreFrom = f, "RECAPTCHA_MIN_SCORE"
				}
			}
		}
		c = p
	case *forms.ReCAPTCHA:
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
func (g *Pannier) settleCaptcha(d *internalforms.Definition) {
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
func (g *Pannier) checkCaptcha(ctx context.Context, d *internalforms.Definition, input map[string]any, ip string, text func(string) string) (spam, refusal string) {
	if d.Captcha == nil || g.captcha == nil {
		return "", ""
	}
	token, _ := input[g.captcha.Field()].(string)
	token = strings.TrimSpace(token)
	if token == "" {
		return "", text(internalforms.MsgCaptchaMissing)
	}
	if len(token) > maxCaptchaToken {
		return "", text(internalforms.MsgCaptchaFailed)
	}
	ok, err := g.captcha.Verify(ctx, token, ip)
	if err != nil {
		// The error names the provider and the reason, never the token or
		// the secret; the answers are not logged.
		slog.WarnContext(ctx, "pannier: the captcha could not be checked; the submission is kept as spam", "form", d.Slug, "error", err)
		return captchaUnavailable, ""
	}
	if !ok {
		return "", text(internalforms.MsgCaptchaFailed)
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
func serveCaptchaScript(r *web.Request) *web.Response { return serveScript(captchaScript) }

//go:embed assets/files.js
var filesScript []byte

// filesScriptPath is where the site's pages load Pannier's files script,
// under Forms.Path.
func (g *Pannier) filesScriptPath() string { return g.formsCfg.Path + "/files/v1.js" }

// serveFilesScript answers GET {Forms.Path}/files/v1.js: the small script
// that checks the number and size of the files a visitor chooses before a
// form with a file field is sent (ADR 0034, phase 4).
func serveFilesScript(r *web.Request) *web.Response { return serveScript(filesScript) }

// serveScript answers a request for one of the forms' scripts.
func serveScript(script []byte) *web.Response {
	return web.Text(string(script)).
		WithHeader("Content-Type", "text/javascript; charset=utf-8").
		WithHeader("Cache-Control", "public, max-age=86400").
		WithHeader("X-Content-Type-Options", "nosniff")
}

package content

import (
	"context"
	"errors"
	"os"

	"github.com/panniercms/pannier/forms"
)

// captcha is the forms' captcha: Cloudflare Turnstile, with its keys from
// the environment. The browser tests set PANNIER_E2E_CAPTCHA, which swaps
// in e2eCaptcha so no test reaches Cloudflare.
func captcha() forms.CaptchaProvider {
	if os.Getenv("PANNIER_E2E_CAPTCHA") == "1" {
		return e2eCaptcha{}
	}
	return forms.Turnstile{}
}

// e2eCaptcha looks like Turnstile to the page, with Cloudflare's
// documented test site key, so pannier::form and Pannier's captcha script
// draw it as they would the real one; the browser tests answer the
// widget's script themselves. Verify asks no one: Cloudflare's dummy
// token passes, "unavailable" plays a provider that cannot be reached, and
// anything else fails.
type e2eCaptcha struct{}

// E2EPassToken is the token that passes: Cloudflare's dummy token.
const E2EPassToken = "XXXX.DUMMY.TOKEN.XXXX"

func (e2eCaptcha) Provider() string  { return "turnstile" }
func (e2eCaptcha) PublicKey() string { return "1x00000000000000000000AA" }
func (e2eCaptcha) Field() string     { return "cf-turnstile-response" }

func (e2eCaptcha) Verify(_ context.Context, token, _ string) (bool, error) {
	switch token {
	case E2EPassToken:
		return true, nil
	case "unavailable":
		return false, errors.New("the test provider plays an outage")
	}
	return false, nil
}

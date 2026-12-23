package tests

import (
	"context"
	"net/url"
	"strings"
	"testing"
	"testing/fstest"

	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/db"
	"go.laravel.com/httpclienttest"
	"go.laravel.com/laraveltest"
	"go.laravel.com/routing"
	"go.laravel.com/web"

	"github.com/panniercms/pannier"
	"github.com/panniercms/pannier/admin"
	"github.com/panniercms/pannier/forms"
	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/internal/testkit"
)

// Captcha for forms (ADR 0034, phase 3). No test reaches a provider: the
// verification requests are answered by Laravel Go's HTTP fake.

// captchaSite adds the forms collection and a captcha provider.
func captchaSite(c forms.CaptchaProvider) func(cfg *pannier.Config) {
	return func(cfg *pannier.Config) {
		formSite(false)(cfg)
		cfg.Forms.Captcha = c
	}
}

var testTurnstile = forms.Turnstile{SiteKey: "0x4AAAAAAA-site", Secret: "0x4AAAAAAA-secret-value"}

// captchaApp is a site with provider c and the contact form published, with
// its Captcha box ticked when asks is true.
func captchaApp(t *testing.T, c forms.CaptchaProvider, asks bool) (*laraveltest.Client, *httpclienttest.Fake, string) {
	t.Helper()
	client, _ := newApp(t, captchaSite(c), nil)
	fake := httpclienttest.New(client).PreventStrayRequests()
	api := client.WithToken(testkit.Token(t, client, "ada@example.com", "admin"))
	id := publishContact(t, api, map[string]any{"captcha": asks})
	return client, fake, id
}

func withToken(field, token string) map[string]any {
	answers := validAnswers()
	answers[field] = token
	return answers
}

// Each test below starts one app: two Pannier apps in one test do not work
// on PostgreSQL.

func TestNoProviderNoCaptchaInTheDefinition(t *testing.T) {
	// No provider: a ticked box shows nothing.
	client, _ := newApp(t, formSite(false), nil)
	publishContact(t, client.WithToken(testkit.Token(t, client, "ada@example.com", "admin")), map[string]any{"captcha": true})
	body := client.GetJSON("/api/v1/forms/contact/definition").AssertOK().Body
	if strings.Contains(body, `"captcha"`) {
		t.Fatalf("a site without a provider names a captcha: %s", body)
	}
}

func TestAFormThatDoesNotAskHasNoCaptcha(t *testing.T) {
	// A provider, and a form that does not ask: nothing either.
	client, _, _ := captchaApp(t, testTurnstile, false)
	if body := client.GetJSON("/api/v1/forms/contact/definition").AssertOK().Body; strings.Contains(body, `"captcha"`) {
		t.Fatalf("a form that does not ask names a captcha: %s", body)
	}
}

func TestTheDefinitionNamesTheCaptcha(t *testing.T) {
	// A provider and a form that asks: the provider, its public key and
	// the token's key; never the secret.
	client, _, _ := captchaApp(t, testTurnstile, true)
	res := client.GetJSON("/api/v1/forms/contact/definition").AssertOK().
		AssertJSONPath("captcha.provider", "turnstile").
		AssertJSONPath("captcha.site_key", "0x4AAAAAAA-site").
		AssertJSONPath("captcha.field", "cf-turnstile-response")
	if strings.Contains(res.Body, testTurnstile.Secret) {
		t.Fatalf("the definition holds the secret: %s", res.Body)
	}
	if !strings.Contains(res.Header.Get("ETag"), "turnstile") {
		t.Fatalf("the ETag does not change with the provider: %s", res.Header.Get("ETag"))
	}
}

func TestTurnstileVerification(t *testing.T) {
	client, fake, _ := captchaApp(t, testTurnstile, true)
	fake.Respond("challenges.cloudflare.com/turnstile/v0/siteverify", httpclienttest.AnswerFunc(func(req *httpclienttest.Request) httpclienttest.Answer {
		if req.Data()["response"] == "good-token" {
			return httpclienttest.JSON(map[string]any{"success": true})
		}
		return httpclienttest.JSON(map[string]any{"success": false, "error-codes": []string{"invalid-input-response"}})
	}))

	// A pass: stored as new, the token is not an answer.
	sub := client.PostJSON("/api/v1/forms/contact/submissions", withToken("cf-turnstile-response", "good-token")).
		AssertCreated().JSON[map[string]any]()
	client.AssertDatabaseHas(store.SubmissionsTable, db.Values{"id": sub["id"], "status": "new"})
	fake.AssertSent(func(req *httpclienttest.Request) bool {
		d := req.Data()
		return req.Method == "POST" && req.URL == forms.TurnstileVerifyURL &&
			d["secret"] == testTurnstile.Secret && d["response"] == "good-token" && d["remoteip"] != nil && d["idempotency_key"] != ""
	})

	// A refused token: a 422 on _captcha, nothing stored.
	res := client.PostJSON("/api/v1/forms/contact/submissions", withToken("cf-turnstile-response", "bad-token")).AssertUnprocessable()
	if errs := errorsOf(t, res); len(errs["_captcha"]) != 1 || errs["_captcha"][0] != "We could not confirm you are not a robot. Please try the check again." {
		t.Fatalf("errors: %v", errs)
	}
	client.AssertDatabaseCount(store.SubmissionsTable, 1)

	// No token at all: a 422 without asking the provider, with the
	// answers' own errors beside it.
	before := len(fake.Sent())
	answers := validAnswers()
	delete(answers, "name")
	res = client.PostJSON("/api/v1/forms/contact/submissions", answers).AssertUnprocessable()
	errs := errorsOf(t, res)
	if errs["_captcha"][0] != "Please confirm you are not a robot." || len(errs["name"]) != 1 {
		t.Fatalf("errors: %v", errs)
	}
	if len(fake.Sent()) != before {
		t.Fatal("an empty token was sent to the provider")
	}
	client.AssertDatabaseCount(store.SubmissionsTable, 1)
}

func TestACaptchaOutageKeepsTheSubmissionAsSpam(t *testing.T) {
	client, fake, _ := captchaApp(t, testTurnstile, true)
	fake.Respond("challenges.cloudflare.com/*", httpclienttest.FailedConnection())

	sub := client.PostJSON("/api/v1/forms/contact/submissions", withToken("cf-turnstile-response", "any")).
		AssertCreated().JSON[map[string]any]()
	client.AssertDatabaseHas(store.SubmissionsTable, db.Values{"id": sub["id"], "status": "spam", "spam_reason": "captcha unavailable"})
	// It was tried twice, and spam sends no email.
	if n := len(fake.Sent()); n != 2 {
		t.Fatalf("%d tries, want 2", n)
	}
	client.AssertDatabaseCount(store.SubmissionMailTable, 0)
}

func TestACaptchaCheckIsTriedAgainAfterA5xx(t *testing.T) {
	client, fake, _ := captchaApp(t, testTurnstile, true)
	fake.Respond("challenges.cloudflare.com/*", httpclienttest.NewSequence(
		httpclienttest.Status(503),
		httpclienttest.JSON(map[string]any{"success": true}),
	))
	sub := client.PostJSON("/api/v1/forms/contact/submissions", withToken("cf-turnstile-response", "t")).
		AssertCreated().JSON[map[string]any]()
	client.AssertDatabaseHas(store.SubmissionsTable, db.Values{"id": sub["id"], "status": "new"})
	// The same idempotency key both times, so the second try gets the
	// first's outcome.
	sent := fake.Sent()
	if len(sent) != 2 || sent[0].Data()["idempotency_key"] != sent[1].Data()["idempotency_key"] {
		t.Fatalf("tries: %d", len(sent))
	}
}

func TestACaptchaWithWrongSettingsKeepsSubmissions(t *testing.T) {
	client, fake, _ := captchaApp(t, testTurnstile, true)
	fake.Respond("challenges.cloudflare.com/*", httpclienttest.JSON(map[string]any{"success": false, "error-codes": []string{"invalid-input-secret"}}))
	sub := client.PostJSON("/api/v1/forms/contact/submissions", withToken("cf-turnstile-response", "t")).
		AssertCreated().JSON[map[string]any]()
	client.AssertDatabaseHas(store.SubmissionsTable, db.Values{"id": sub["id"], "status": "spam", "spam_reason": "captcha unavailable"})
}

func TestHCaptchaVerification(t *testing.T) {
	h := forms.HCaptcha{SiteKey: "10000000-ffff-ffff-ffff-000000000001", Secret: "0x-hcaptcha-secret"}
	client, fake, _ := captchaApp(t, h, true)
	fake.Respond("api.hcaptcha.com/siteverify", httpclienttest.AnswerFunc(func(req *httpclienttest.Request) httpclienttest.Answer {
		return httpclienttest.JSON(map[string]any{"success": req.Data()["response"] == "pass"})
	}))
	client.GetJSON("/api/v1/forms/contact/definition").AssertJSONPath("captcha.provider", "hcaptcha").
		AssertJSONPath("captcha.field", "h-captcha-response")
	client.PostJSON("/api/v1/forms/contact/submissions", withToken("h-captcha-response", "pass")).AssertCreated()
	fake.AssertSent(func(req *httpclienttest.Request) bool {
		return req.URL == forms.HCaptchaVerifyURL && req.Data()["sitekey"] == h.SiteKey && req.Data()["secret"] == h.Secret
	})
	client.PostJSON("/api/v1/forms/contact/submissions", withToken("h-captcha-response", "fail")).AssertUnprocessable()
	client.AssertDatabaseCount(store.SubmissionsTable, 1)

}

func TestHCaptchaOutage(t *testing.T) {
	h := forms.HCaptcha{SiteKey: "10000000-ffff-ffff-ffff-000000000001", Secret: "0x-hcaptcha-secret"}
	down, downFake, _ := captchaApp(t, h, true)
	downFake.Respond("hcaptcha.com/*", httpclienttest.Status(500))
	down.PostJSON("/api/v1/forms/contact/submissions", withToken("h-captcha-response", "pass")).AssertCreated()
	down.AssertDatabaseHas(store.SubmissionsTable, db.Values{"status": "spam", "spam_reason": "captcha unavailable"})
}

func TestReCAPTCHAVersionTwo(t *testing.T) {
	v2 := forms.ReCAPTCHA{SiteKey: "6Lv2-site", Secret: "6Lv2-secret"}
	client, fake, _ := captchaApp(t, v2, true)
	fake.Respond("www.google.com/recaptcha/api/siteverify", httpclienttest.AnswerFunc(func(req *httpclienttest.Request) httpclienttest.Answer {
		return httpclienttest.JSON(map[string]any{"success": req.Data()["response"] == "pass"})
	}))
	client.GetJSON("/api/v1/forms/contact/definition").AssertJSONPath("captcha.provider", "recaptcha")
	client.PostJSON("/api/v1/forms/contact/submissions", withToken("g-recaptcha-response", "pass")).AssertCreated()
	client.PostJSON("/api/v1/forms/contact/submissions", withToken("g-recaptcha-response", "fail")).AssertUnprocessable()
}

func TestReCAPTCHAVersionThreeScores(t *testing.T) {
	// Version 3: a score under MinScore is refused, at or over it passes.
	v3 := forms.ReCAPTCHA{SiteKey: "6Lv3-site", Secret: "6Lv3-secret", MinScore: 0.5}
	client, fake, _ := captchaApp(t, v3, true)
	fake.Respond("www.google.com/recaptcha/api/siteverify", httpclienttest.AnswerFunc(func(req *httpclienttest.Request) httpclienttest.Answer {
		switch req.Data()["response"] {
		case "human":
			return httpclienttest.JSON(map[string]any{"success": true, "score": 0.9, "action": "submit"})
		case "bot":
			return httpclienttest.JSON(map[string]any{"success": true, "score": 0.1, "action": "submit"})
		}
		// A version 2 key used as version 3: a pass with no score.
		return httpclienttest.JSON(map[string]any{"success": true})
	}))
	client.GetJSON("/api/v1/forms/contact/definition").AssertJSONPath("captcha.provider", "recaptcha-v3")
	client.PostJSON("/api/v1/forms/contact/submissions", withToken("g-recaptcha-response", "human")).AssertCreated()
	client.PostJSON("/api/v1/forms/contact/submissions", withToken("g-recaptcha-response", "bot")).AssertUnprocessable()
	client.AssertDatabaseCount(store.SubmissionsTable, 1)
	client.PostJSON("/api/v1/forms/contact/submissions", withToken("g-recaptcha-response", "noscore")).AssertCreated()
	client.AssertDatabaseHas(store.SubmissionsTable, db.Values{"status": "spam", "spam_reason": "captcha unavailable"})
}

func TestBuiltInProvidersReadTheirKeysFromTheEnvironment(t *testing.T) {
	// Keys in the environment: the provider works.
	client, _ := testkit.NewAppWith(t, captchaSite(forms.Turnstile{}), laravel.Options{}, map[string]string{
		"TURNSTILE_SITE_KEY": "0x4-from-env", "TURNSTILE_SECRET": "0x4-secret-from-env",
	})
	publishContact(t, client.WithToken(testkit.Token(t, client, "ada@example.com", "admin")), map[string]any{"captcha": true})
	client.GetJSON("/api/v1/forms/contact/definition").AssertJSONPath("captcha.site_key", "0x4-from-env")
	client.Command("pannier:doctor").AssertOutputContains("forms may ask for Cloudflare Turnstile")
}

func TestABuiltInProviderWithoutKeysIsNoCaptcha(t *testing.T) {
	// No keys: no captcha, and the doctor says why.
	client, _ := newApp(t, captchaSite(forms.Turnstile{}), nil)
	publishContact(t, client.WithToken(testkit.Token(t, client, "ada@example.com", "admin")), map[string]any{"captcha": true})
	if body := client.GetJSON("/api/v1/forms/contact/definition").Body; strings.Contains(body, `"captcha"`) {
		t.Fatalf("a provider without keys names a captcha: %s", body)
	}
	client.PostJSON("/api/v1/forms/contact/submissions", validAnswers()).AssertCreated()
	client.Command("pannier:doctor").
		AssertOutputContains("its site key or secret is empty, so no form asks for a captcha").
		AssertOutputContains("set TURNSTILE_SITE_KEY and TURNSTILE_SECRET")
}

func TestATokenThatMayCreateSubmissionsPassesNoCaptcha(t *testing.T) {
	client, fake, _ := captchaApp(t, testTurnstile, true)
	importer := client.WithToken(testkit.Token(t, client, "bo@example.com", "admin"))
	importer.PostJSON("/api/v1/forms/contact/submissions", validAnswers()).AssertCreated()
	fake.AssertNothingSent()
}

// inertiaProps reads a page's Inertia props as JSON.
func inertiaProps(t *testing.T, client *laraveltest.Client, path string) (map[string]any, string) {
	t.Helper()
	res := client.WithHeader("X-Inertia", "true").WithHeader("X-Inertia-Version", admin.Version()).Get(path).AssertOK()
	page := res.JSON[struct {
		Props map[string]any `json:"props"`
	}]()
	return page.Props, res.Body
}

// captchaBox finds the forms collection's captcha box in the admin, and
// its help.
func captchaBox(t *testing.T, client *laraveltest.Client) (bool, string) {
	t.Helper()
	ada := browser(t, client, "ada@example.com", "admin")
	props, _ := inertiaProps(t, ada, "/admin/collections/forms")
	for _, f := range props["collection"].(map[string]any)["fields"].([]any) {
		if m := f.(map[string]any); m["name"] == "captcha" {
			help, _ := m["help"].(string)
			return true, help
		}
	}
	return false, ""
}

func TestTheAdminHidesTheCaptchaBoxWithoutAProvider(t *testing.T) {
	client, _ := newApp(t, formSite(false), nil)
	if found, _ := captchaBox(t, client); found {
		t.Fatal("the captcha box is shown without a provider")
	}
}

func TestTheAdminShowsTheCaptchaBoxWithAProvider(t *testing.T) {
	client, _ := newApp(t, captchaSite(testTurnstile), nil)
	found, help := captchaBox(t, client)
	if !found || !strings.Contains(help, "Cloudflare Turnstile") {
		t.Fatalf("the captcha box: %v %q", found, help)
	}
}

func TestTheSystemPageDescribesTheCaptchaWithoutItsSecret(t *testing.T) {
	client, _ := newApp(t, captchaSite(testTurnstile), nil)
	ada := browser(t, client, "ada@example.com", "admin")
	props, body := inertiaProps(t, ada, "/admin/system")
	if strings.Contains(body, testTurnstile.Secret) {
		t.Fatal("the System page holds the captcha's secret")
	}
	items := map[string]any{}
	for _, s := range props["sections"].([]any) {
		if s.(map[string]any)["id"] != "forms" {
			continue
		}
		for _, i := range s.(map[string]any)["items"].([]any) {
			items[i.(map[string]any)["id"].(string)] = i.(map[string]any)["value"]
		}
	}
	if items["captchaProvider"] != "Cloudflare Turnstile" || items["captchaSiteKey"] != testTurnstile.SiteKey || items["captchaSecret"] != true || items["captchaCSP"] == nil {
		t.Fatalf("items: %v", items)
	}
}

// captchaPage is a page that shows the contact form twice, on a site with
// Turnstile, the form asking for it.
func captchaPage(t *testing.T) (*laraveltest.Client, *httpclienttest.Fake) {
	t.Helper()
	views := fstest.MapFS{"page.html": {Data: []byte(`<main>{{with form "contact"}}{{template "pannier::form" .}}{{end}}</main>` +
		`<footer>{{with form "contact"}}{{template "pannier::form" .}}{{end}}</footer>`)}}
	client, _ := testkit.NewAppWith(t, captchaSite(testTurnstile), laravel.Options{
		Views: views,
		Routes: laravel.Routes{Web: func(route *routing.Router, _ *config.Config) {
			route.Get("/page", func(r *web.Request) *web.Response { return web.View("page", nil) })
		}},
	}, nil)
	fake := httpclienttest.New(client).PreventStrayRequests()
	publishContact(t, client.WithToken(testkit.Token(t, client, "ada@example.com", "admin")), map[string]any{"captcha": true})
	return client, fake
}

func TestPannierFormDrawsTheCaptchaInEachCopy(t *testing.T) {
	client, fake := captchaPage(t)
	fake.Respond("challenges.cloudflare.com/*", httpclienttest.AnswerFunc(func(req *httpclienttest.Request) httpclienttest.Answer {
		return httpclienttest.JSON(map[string]any{"success": req.Data()["response"] == "ok"})
	}))
	first, second := copiesOf(t, client.Get("/page").AssertOK().Body)
	for _, want := range []string{`id="pannier-form-contact-_captcha"`, `data-pannier-captcha="turnstile"`, `data-sitekey="0x4AAAAAAA-site"`,
		`data-field="cf-turnstile-response"`, `<script src="/forms/captcha/v1.js" defer></script>`, "Check that you are not a robot"} {
		if !strings.Contains(first, want) {
			t.Errorf("the first copy lacks %s:\n%s", want, first)
		}
	}
	if !strings.Contains(second, `id="pannier-form-contact--2-_captcha"`) {
		t.Errorf("the second copy lacks its own captcha:\n%s", second)
	}
	// Pannier's script, from the site itself.
	client.Get("/forms/captcha/v1.js").AssertOK().AssertHeaderContains("Content-Type", "javascript").AssertSee("pannierCaptcha")

	// No token from the second copy: its error, linked from the list and
	// tied to the captcha, with the focus on it when it is the first.
	page := client.From("/page")
	res := page.Post("/forms/contact", url.Values{
		"_form": {"pannier-form-contact--2"}, "name": {"Ada"}, "email": {"ada@example.com"}, "message": {"Hi"}, "privacy": {"0", "1"},
		"cf-turnstile-response": {""},
	}).AssertRedirect("/page")
	first, second = copiesOf(t, res.Body)
	for _, want := range []string{`href="#pannier-form-contact--2-_captcha"`, `id="pannier-form-contact--2-_captcha-error"`,
		`aria-describedby="pannier-form-contact--2-_captcha-error"`, "Please confirm you are not a robot.", "autofocus"} {
		if !strings.Contains(second, want) {
			t.Errorf("the second copy lacks %s:\n%s", want, second)
		}
	}
	if strings.Contains(first, "pannier-error") {
		t.Errorf("the first copy shows the second's error:\n%s", first)
	}

	// With a passing token, the confirmation, and no captcha script for
	// the copy that no longer shows its form.
	res = page.Post("/forms/contact", url.Values{
		"_form": {"pannier-form-contact--2"}, "name": {"Ada"}, "email": {"ada@example.com"}, "message": {"Hi"}, "privacy": {"0", "1"},
		"cf-turnstile-response": {"ok"},
	}).AssertRedirect("/page").AssertSessionHas("pannier_form_sent", "contact--2")
	first, second = copiesOf(t, res.Body)
	if strings.Contains(second, "captcha") || !strings.Contains(first, "data-pannier-captcha") {
		t.Errorf("the confirmation still draws a captcha, or the other copy lost it:\n%s\n%s", first, second)
	}
}

func TestPagesWithoutACaptchaLoadNoCaptchaScript(t *testing.T) {
	client, _ := testkit.NewAppWith(t, captchaSite(testTurnstile), laravel.Options{
		Views: fstest.MapFS{"page.html": {Data: []byte(`{{with form "contact"}}{{template "pannier::form" .}}{{end}}`)}},
		Routes: laravel.Routes{Web: func(route *routing.Router, _ *config.Config) {
			route.Get("/page", func(r *web.Request) *web.Response { return web.View("page", nil) })
		}},
	}, nil)
	api := client.WithToken(testkit.Token(t, client, "ada@example.com", "admin"))
	id := publishContact(t, api, nil)
	if body := client.Get("/page").AssertOK().Body; strings.Contains(body, "captcha") {
		t.Fatalf("a form that does not ask loads the captcha:\n%s", body)
	}
	// A closed form that asks shows its message, and no captcha.
	api.PatchJSON("/api/v1/forms/"+id, map[string]any{"captcha": true, "status": "closed", "_publish": true}).AssertOK()
	if body := client.Get("/page").AssertOK().Body; strings.Contains(body, "captcha") {
		t.Fatalf("a closed form loads the captcha:\n%s", body)
	}
}

// A provider of the application's own: the interface is enough.
type cookieCaptcha struct{ calls *int }

func (cookieCaptcha) Provider() string  { return "house" }
func (cookieCaptcha) PublicKey() string { return "house-key" }
func (cookieCaptcha) Field() string     { return "house_token" }
func (c cookieCaptcha) Verify(_ context.Context, token, _ string) (bool, error) {
	*c.calls++
	return token == "yes", nil
}

func TestAnApplicationsOwnCaptchaProvider(t *testing.T) {
	calls := 0
	client, _ := newApp(t, captchaSite(cookieCaptcha{calls: &calls}), nil)
	publishContact(t, client.WithToken(testkit.Token(t, client, "ada@example.com", "admin")), map[string]any{"captcha": true})
	client.GetJSON("/api/v1/forms/contact/definition").AssertJSONPath("captcha.provider", "house").AssertJSONPath("captcha.field", "house_token")
	client.PostJSON("/api/v1/forms/contact/submissions", withToken("house_token", "yes")).AssertCreated()
	client.PostJSON("/api/v1/forms/contact/submissions", withToken("house_token", "no")).AssertUnprocessable()
	if calls != 2 {
		t.Fatalf("%d calls", calls)
	}
}

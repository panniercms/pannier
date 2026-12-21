package tests

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	laravel "go.laravel.com"

	"github.com/panniercms/pannier"
	"github.com/panniercms/pannier/agents"
	"github.com/panniercms/pannier/calendars"
	"github.com/panniercms/pannier/forms"
	"github.com/panniercms/pannier/internal/testkit"
	"github.com/panniercms/pannier/menus"
	"github.com/panniercms/pannier/redirects"
	"github.com/panniercms/pannier/schema"
	"github.com/panniercms/pannier/seo"
	"github.com/panniercms/pannier/sitestrings"
	"github.com/panniercms/pannier/webhook"
	"github.com/panniercms/pannier/webhooks"
)

// The names that moved out of the root package (ADR 0054) still work for
// one release, as deprecated aliases. Each step's names are added here,
// and removed with their aliases in the release after.
//
// This file uses the old names on purpose, so go fix -inline -diff ./...
// lists it and nothing else in this module, and .golangci.yml lets its
// inline findings pass. Do not run go fix -inline on it.

// Step 1: menus.
func TestDeprecatedMenusNamesStillWork(t *testing.T) {
	if pannier.MenusCollection != menus.Name || pannier.MenuKey != menus.Key {
		t.Errorf("MenusCollection, MenuKey = %q, %q, want %q, %q", pannier.MenusCollection, pannier.MenuKey, menus.Name, menus.Key)
	}

	// An old option builds the same collection as the new one, and the
	// root still knows it as the menus collection.
	options := []pannier.MenusOption{pannier.LocalizedMenus}
	old, current := pannier.Menus(options...), menus.Collection(menus.Localized)
	if old.Name != current.Name || len(old.Fields) != len(current.Fields) || !old.Field("items").Localized {
		t.Errorf("Menus(LocalizedMenus) = %+v, want %+v", old, current)
	}
	if plain := pannier.Menus(); plain.Field("items").Localized {
		t.Error("Menus() made a localized menu")
	}
	// A site that still lists pannier.Menus() has its menus.
	client, cms := newApp(t, func(cfg *pannier.Config) {
		cfg.Collections = append(cfg.Collections, pannier.Menus())
	}, nil)
	var none []pannier.MenuItem
	none, err := cms.Site().Menu(context.WithoutCancel(client.Context()), "main")
	if err != nil || none != nil {
		t.Errorf("Menu = %v, %v; want no entries and no error", none, err)
	}

	// The types are the new ones: a value of one is a value of the other.
	item := pannier.MenuItem{Label: "Home", URL: "/"}
	items := append([]pannier.MenuItem{item}, menus.Item{Label: "About", URL: "/about"})
	if !item.Current(httptest.NewRequest("GET", "https://example.com/", nil)) {
		t.Error("MenuItem.Current is false on its own page")
	}
	b, err := json.Marshal(items)
	if err != nil || string(b) != `[{"label":"Home","url":"/","new_tab":false},{"label":"About","url":"/about","new_tab":false}]` {
		t.Errorf("json = %s, %v", b, err)
	}
	link := pannier.MenuLink{Label: "Home", Current: true}
	if links := []menus.Link{link}; !links[0].Current {
		t.Error("MenuLink lost a field")
	}
}

// Step 2: redirects.
func TestDeprecatedRedirectsNamesStillWork(t *testing.T) {
	if pannier.RedirectsCollection != redirects.Name || pannier.DefaultMaxRegexRedirects != redirects.DefaultMaxRegex {
		t.Errorf("RedirectsCollection, DefaultMaxRegexRedirects = %q, %d, want %q, %d", pannier.RedirectsCollection, pannier.DefaultMaxRegexRedirects, redirects.Name, redirects.DefaultMaxRegex)
	}
	if old, current := pannier.Redirects(), redirects.Collection(); old.Name != current.Name || old.Icon != current.Icon || len(old.Fields) != len(current.Fields) {
		t.Errorf("Redirects() = %+v, want %+v", old, current)
	}
	// A site that still lists pannier.Redirects() has its redirects, and
	// the old context still skips the automatic one.
	s := newRedirectSite(t, func(cfg *pannier.Config) {
		cfg.Collections[len(cfg.Collections)-1] = pannier.Redirects()
	})
	note := s.create("notes", map[string]any{"title": "Note"})
	if _, err := s.q("notes").Update(pannier.WithoutAutoRedirects(s.ctx), note, map[string]any{"slug": "quiet"}); err != nil {
		t.Fatal(err)
	}
	s.wantRules()
	s.update("notes", note, map[string]any{"slug": "loud"})
	s.wantRules("/notes/quiet → notes:" + note + " (automatic, en)")
}

// Step 2: site strings.
func TestDeprecatedStringsNamesStillWork(t *testing.T) {
	if pannier.StringsCollection != sitestrings.Name {
		t.Errorf("StringsCollection = %q, want %q", pannier.StringsCollection, sitestrings.Name)
	}
	// An old entry is a new one, and the old option is the new one's
	// value: both lists build the same collection.
	list := []pannier.SiteString{
		pannier.String("read_more", "Read more"),
		sitestrings.String("footer", "Made with care.", pannier.Long),
	}
	old := pannier.Strings(list...)
	current := sitestrings.Collection(sitestrings.String("read_more", "Read more"), sitestrings.String("footer", "Made with care.", sitestrings.Long))
	if old.Name != current.Name || len(old.Fields) != len(current.Fields) || old.Field("footer").Kind != schema.KindLongText || old.Field("footer").Kind != current.Field("footer").Kind {
		t.Errorf("Strings = %+v, want %+v", old, current)
	}
	// A site that still lists pannier.Strings() reads its strings.
	client, cms := newApp(t, func(cfg *pannier.Config) {
		cfg.Collections = append(cfg.Collections, pannier.Strings(pannier.String("read_more", "Read more")))
	}, nil)
	got, err := cms.Site().String(context.WithoutCancel(client.Context()), "read_more")
	if err != nil || got != "Read more" {
		t.Errorf("String = %q, %v; want the default", got, err)
	}
}

// Step 3: calendars.
func TestDeprecatedCalendarsNamesStillWork(t *testing.T) {
	if pannier.CalendarsFetchTask != calendars.FetchTask || pannier.CalendarFeedPath != calendars.FeedPath {
		t.Errorf("CalendarsFetchTask, CalendarFeedPath = %q, %q, want %q, %q", pannier.CalendarsFetchTask, pannier.CalendarFeedPath, calendars.FetchTask, calendars.FeedPath)
	}
	// The task keeps its name, so the scheduler's lock is the same.
	if pannier.CalendarsFetchTask != "pannier:calendars fetch" {
		t.Errorf("CalendarsFetchTask = %q", pannier.CalendarsFetchTask)
	}
	// An old block is a new one: CalendarBlocks' result fits either.
	first := func(blocks []pannier.CalendarBlock) calendars.Block { return blocks[0] }
	if b := first([]calendars.Block{{Source: "Airbnb", Lane: "room-3", Start: "2026-12-19", End: "2026-12-21"}}); b.Source != "Airbnb" || b.Start != "2026-12-19" {
		t.Errorf("CalendarBlock lost a field: %+v", b)
	}
}

// Step 3: agents.
func TestDeprecatedAgentsNamesStillWork(t *testing.T) {
	if pannier.DefaultAgentsPath != agents.DefaultPath ||
		pannier.DefaultAgentCallsPerMinute != agents.DefaultCallsPerMinute ||
		pannier.DefaultAgentWritesPerMinute != agents.DefaultWritesPerMinute ||
		pannier.DefaultAgentWritesPerDay != agents.DefaultWritesPerDay ||
		pannier.DefaultAgentMaxUpload != agents.DefaultMaxUpload ||
		pannier.DefaultAgentMaxResult != agents.DefaultMaxResult ||
		pannier.DefaultAgentCallTimeout != agents.DefaultCallTimeout {
		t.Error("an agents default changed in its move")
	}
	// A configuration written with the old name is the new one.
	cfg := pannier.Config{Agents: &pannier.Agents{Origins: []string{"https://studio.example.com"}, CallsPerMinute: pannier.DefaultAgentCallsPerMinute}}
	current := func(a *agents.Config) *agents.Config { return a }(cfg.Agents)
	if current.CallsPerMinute != agents.DefaultCallsPerMinute || len(current.Origins) != 1 {
		t.Errorf("Agents = %+v", current)
	}
	// A site that still sets &pannier.Agents{} serves the agent tools.
	client, _ := newApp(t, func(cfg *pannier.Config) {
		cfg.Agents = &pannier.Agents{}
	}, nil)
	token := testkit.AgentToken(t, client, "ada@example.com", "editor", "")
	res, err := testkit.Connect(t, client, token, "").ListTools(context.Background(), nil)
	if err != nil || len(res.Tools) == 0 {
		t.Errorf("ListTools = %v, %v; want the agent tools", res, err)
	}
}

// Step 4: search engines.
func TestDeprecatedSEONamesStillWork(t *testing.T) {
	// The checks keep their names, which Site.Checks and the admin use.
	for old, want := range map[string]string{
		pannier.CheckTitle: "title", pannier.CheckDuplicateTitle: "duplicate_title",
		pannier.CheckDuplicateDescription: "duplicate_description", pannier.CheckDescription: "description",
		pannier.CheckShareImage: "share_image", pannier.CheckAltText: "alt_text", pannier.CheckHidden: "hidden",
		pannier.CheckCanonical: "canonical", pannier.CheckURLChange: "url_change", pannier.CheckSameURL: "same_url",
	} {
		if old != want {
			t.Errorf("check %q, want %q", old, want)
		}
	}
	if !slices.Equal(pannier.SEOChecks, seo.Checks) || len(pannier.SEOChecks) != 10 || pannier.SEOChecks[0] != seo.CheckTitle {
		t.Errorf("SEOChecks = %v, want %v", pannier.SEOChecks, seo.Checks)
	}

	// The types are the new ones, and write the same JSON.
	old := pannier.SEO{
		Title: "Hello", Robots: "index, follow",
		Image:      &pannier.SEOImage{URL: "https://example.com/a.jpg", Width: 1200, Height: 630},
		Alternates: []pannier.SEOAlternate{{HrefLang: "en", URL: "https://example.com/"}},
		OG:         pannier.SEOOpenGraph{Type: "website", Title: "Hello"},
		Twitter:    pannier.SEOTwitter{Card: "summary_large_image"},
	}
	current := func(m seo.Meta) seo.Meta { return m }(old)
	a, errA := json.Marshal(old)
	b, errB := json.Marshal(current)
	if errA != nil || errB != nil || string(a) != string(b) || !strings.Contains(string(a), `"description":null`) {
		t.Errorf("SEO JSON = %s, %v; seo.Meta JSON = %s, %v", a, errA, b, errB)
	}
	site := pannier.SiteSEO{Name: "Gazette", Verification: []pannier.SEOMeta{{Name: "google-site-verification", Content: "abc"}}}
	if b, err := json.Marshal(func(m seo.SiteMeta) seo.SiteMeta { return m }(site)); err != nil || !strings.Contains(string(b), `"url":null`) || !strings.Contains(string(b), `"verification":[{"name":"google-site-verification","content":"abc"}]`) {
		t.Errorf("SiteSEO JSON = %s, %v", b, err)
	}

	// A site that still writes the old names reads its metadata, and
	// still turns a check off by its old name.
	client, cms := newApp(t, func(cfg *pannier.Config) {
		withSEO(cfg)
		cfg.Site.Checks = map[string]bool{pannier.CheckDescription: false}
	}, nil)
	ctx := context.WithoutCancel(client.Context())
	var page *pannier.SEO
	page, err := cms.Site().SEOPage(ctx, pannier.SEOPage{Title: "Articles", Path: "/articles"})
	if err != nil || page.Canonical != "https://example.com/articles" || page.Title != "Articles" {
		t.Errorf("SEOPage = %+v, %v", page, err)
	}
	var meta pannier.SiteSEO
	meta, err = cms.SiteSEO(ctx, "")
	if err != nil || meta.URL != "https://example.com/" {
		t.Errorf("SiteSEO = %+v, %v", meta, err)
	}
}

// Step 5: webhooks.
func TestDeprecatedWebhooksNamesStillWork(t *testing.T) {
	// The tasks keep their names, which the scheduler's lock uses.
	for old, want := range map[string]string{
		pannier.WebhooksDeliverTask: "pannier:webhooks deliver", pannier.WebhooksPruneTask: "pannier:webhooks prune",
	} {
		if old != want {
			t.Errorf("task %q, want %q", old, want)
		}
	}
	for old, want := range map[time.Duration]time.Duration{
		pannier.MaxWebhookHeaders: 10, pannier.MaxWebhookConcurrency: 8, pannier.DefaultRotationOverlap: 24 * time.Hour,
	} {
		if old != want {
			t.Errorf("limit %v, want %v", old, want)
		}
	}
	if !slices.Equal(pannier.WebhookEvents, webhooks.Events) || !slices.Contains(pannier.WebhookEvents, "record.published") ||
		!slices.Equal(pannier.WebhookFamilies, webhooks.Families) || !slices.Equal(pannier.RotationOverlaps, webhooks.RotationOverlaps) {
		t.Errorf("lists %v, %v, %v", pannier.WebhookEvents, pannier.WebhookFamilies, pannier.RotationOverlaps)
	}
	pass := pannier.PassResult{Events: 1, Delivered: 1}
	if current := func(r webhooks.PassResult) webhooks.PassResult { return r }(pass); current.Events != 1 {
		t.Errorf("PassResult = %+v", current)
	}

	// The input writes the same JSON as before.
	in := pannier.WebhookInput{Name: "CDN", Events: []string{"record.created"}, ReadsAs: "admin", Headers: []pannier.WebhookHeader{{Name: "Authorization", Value: "Bearer t0k"}}}
	if b, err := json.Marshal(in); err != nil || !strings.Contains(string(b), `"reads_as":"admin"`) || !strings.Contains(string(b), `"headers":[{"name":"Authorization","value":"Bearer t0k"}]`) {
		t.Errorf("WebhookInput JSON = %s, %v", b, err)
	}

	// A site that still writes the old names declares webhooks, and
	// creates, tests and reads them through the local API.
	rec := testkit.NewReceiver(t)
	client, cms, api := testkit.WebhookApp(t, func(cfg *pannier.Config) {
		cfg.Webhooks = pannier.WebhooksConfig{Declared: []pannier.DeclaredWebhook{{
			Name: "Declared", URL: rec.Srv.URL, Events: []string{"record.created"}, ReadsAs: "admin", SecretEnv: "DECLARED_SECRET",
		}}}
	}, "DECLARED_SECRET", webhook.NewSecret())
	ctx := client.Context()
	var synced pannier.DeclaredSync
	synced, err := cms.SyncDeclaredWebhooks(ctx)
	if err != nil || synced.Added+synced.Updated > 1 {
		t.Fatalf("SyncDeclaredWebhooks = %+v, %v", synced, err)
	}
	hooks := cms.System("Tests").Webhooks()
	in.URL = rec.Srv.URL
	var w pannier.Webhook
	w, secret, err := hooks.Create(ctx, in)
	if err != nil || secret == "" || w.Name != "CDN" {
		t.Fatalf("Create = %+v, %v", w, err)
	}
	var result pannier.WebhookTestResult
	if result, err = hooks.Test(ctx, w.ID); err != nil || !result.Delivered {
		t.Fatalf("Test = %+v, %v", result, err)
	}
	api.PostJSON("/api/v1/articles", map[string]any{"title": "One"}).AssertCreated()
	testkit.Deliver(t, client, cms)
	var messages []pannier.WebhookMessage
	messages, total, err := hooks.Messages(ctx, w.ID, pannier.WebhookMessageQuery{Type: "record.created"})
	if err != nil || total != 1 || len(messages) != 1 {
		t.Fatalf("Messages = %d %+v, %v", total, messages, err)
	}
	var attempts []pannier.WebhookAttempt
	if attempts, err = hooks.Attempts(ctx, messages[0].ID); err != nil || len(attempts) != 1 {
		t.Fatalf("Attempts = %+v, %v", attempts, err)
	}
}

// WebhookFailed and webhooks.Failed are one type, so one event: a listener
// under either name hears every failure, as WebhookDisabled and
// webhooks.Disabled.
func TestDeprecatedWebhookEventsAreTheSameEvents(t *testing.T) {
	var mu sync.Mutex
	heard := map[string][]any{}
	hear := func(name string, e any) error {
		mu.Lock()
		defer mu.Unlock()
		heard[name] = append(heard[name], e)
		return nil
	}
	listeners := []laravel.Listener{
		laravel.Listen(func(_ context.Context, e pannier.WebhookFailed) error { return hear("old failed", e) }),
		laravel.Listen(func(_ context.Context, e webhooks.Failed) error { return hear("new failed", e) }),
		laravel.Listen(func(_ context.Context, e pannier.WebhookDisabled) error { return hear("old disabled", e) }),
		laravel.Listen(func(_ context.Context, e webhooks.Disabled) error { return hear("new disabled", e) }),
	}
	client, cms := testkit.NewAppWith(t, nil, laravel.Options{Listeners: listeners},
		map[string]string{"PANNIER_WEBHOOKS_PRIVATE_HOSTS": "allow", "APP_URL": testkit.SiteURL})
	api := client.WithToken(testkit.Token(t, client, "api@example.com", "admin"))

	// A 410 fails the message for good and turns the webhook off.
	gone := testkit.NewReceiver(t)
	gone.AnswerWith(func(_ int, w http.ResponseWriter) { w.WriteHeader(http.StatusGone) })
	w, _ := testkit.CreateWebhook(t, client, cms, webhooks.Input{Name: "Gone", URL: gone.Srv.URL, Events: []string{"record.created"}, ReadsAs: "admin"})
	api.PostJSON("/api/v1/articles", map[string]any{"title": "One"}).AssertCreated()
	testkit.Deliver(t, client, cms)

	mu.Lock()
	defer mu.Unlock()
	for _, kind := range []string{"failed", "disabled"} {
		old, current := heard["old "+kind], heard["new "+kind]
		if len(old) != 1 || len(current) != 1 || old[0] != current[0] {
			t.Errorf("%s: old listener heard %+v, new one %+v; want the same one event", kind, old, current)
		}
	}
	if f, ok := heard["new failed"][0].(webhooks.Failed); !ok || f.Webhook != w.ID || !f.Final {
		t.Errorf("failed = %+v", heard["new failed"][0])
	}
	if d, ok := heard["new disabled"][0].(pannier.WebhookDisabled); !ok || d.Webhook != w.ID || d.Reason == "" {
		t.Errorf("disabled = %+v", heard["new disabled"][0])
	}
}

// Step 6: forms.
func TestDeprecatedFormsNamesStillWork(t *testing.T) {
	if pannier.FormsCollection != forms.Name || pannier.DefaultFormsPath != "/forms" || pannier.DefaultFormMaxBody != 64<<10 {
		t.Errorf("FormsCollection, DefaultFormsPath, DefaultFormMaxBody = %q, %q, %d", pannier.FormsCollection, pannier.DefaultFormsPath, pannier.DefaultFormMaxBody)
	}
	// The task keeps its name, which the scheduler's lock uses.
	if pannier.FormsPruneTask != "pannier:forms prune" || forms.PruneTask != pannier.FormsPruneTask {
		t.Errorf("FormsPruneTask = %q", pannier.FormsPruneTask)
	}
	// The providers are asked at the same addresses.
	for old, want := range map[string]string{
		pannier.TurnstileVerifyURL: "https://challenges.cloudflare.com/turnstile/v0/siteverify",
		pannier.HCaptchaVerifyURL:  "https://api.hcaptcha.com/siteverify",
		pannier.ReCAPTCHAVerifyURL: "https://www.google.com/recaptcha/api/siteverify",
	} {
		if old != want {
			t.Errorf("verify URL %q, want %q", old, want)
		}
	}

	// An old option builds the same collection as the new one.
	options := []pannier.FormsOption{pannier.LocalizedForms}
	if old := pannier.Forms(options...); old.Name != forms.Name || !old.Field("fields").Localized || old.Icon != "clipboard-list" {
		t.Errorf("Forms(LocalizedForms) = %+v", old)
	}
	if pannier.Forms().Field("fields").Localized {
		t.Error("Forms() made localized forms")
	}

	// The old provider types are the new ones, behind the old interface.
	for _, c := range []struct {
		provider pannier.Captcha
		name     string
	}{{pannier.Turnstile{SiteKey: "k"}, "turnstile"}, {pannier.HCaptcha{SiteKey: "k"}, "hcaptcha"}, {pannier.ReCAPTCHA{SiteKey: "k", MinScore: 0.5}, "recaptcha-v3"}} {
		ask := func(p forms.CaptchaProvider) (string, string) { return p.Provider(), p.PublicKey() }
		if name, key := ask(c.provider); name != c.name || key != "k" {
			t.Errorf("%T: %q, %q", c.provider, name, key)
		}
	}
	var err error = &pannier.CaptchaError{Provider: "Turnstile", Reason: "the provider could not be reached", Err: context.DeadlineExceeded}
	var current *forms.CaptchaError
	if !errors.As(err, &current) || !errors.Is(err, context.DeadlineExceeded) || current.Provider != "Turnstile" {
		t.Errorf("CaptchaError: %v", err)
	}

	// The emails render the same views, and the export writes the same JSON.
	answers := []pannier.SubmissionAnswer{{Label: "Name", Value: "Ada"}}
	if v := (pannier.ConfirmationEmail{Subject: "Thanks", Answers: answers}).Build().View; v != "pannier::mails.confirmation" {
		t.Errorf("ConfirmationEmail view = %q", v)
	}
	if v := (pannier.SubmissionEmail{Subject: "New", Answers: answers}).Build().View; v != "pannier::mails.submission" {
		t.Errorf("SubmissionEmail view = %q", v)
	}
	export := pannier.PersonExport{Email: "ada@example.com", Submissions: []pannier.PersonSubmission{{FormTitle: "Contact", FormSlug: "contact"}}}
	if b, err := json.Marshal(export); err != nil || !strings.Contains(string(b), `"email":"ada@example.com"`) || !strings.Contains(string(b), `"form_title":"Contact","form_slug":"contact"`) {
		t.Errorf("PersonExport JSON = %s, %v", b, err)
	}

	// A site that still lists pannier.Forms() and sets pannier.FormsConfig
	// has its forms, and reads them as pannier.Form and pannier.FormField.
	client, cms := newApp(t, func(cfg *pannier.Config) {
		cfg.Collections = append(cfg.Collections, pannier.Forms())
		cfg.Forms = pannier.FormsConfig{Path: "/send", RateLimits: pannier.FormRateLimits{PerAddressMinute: 2}}
	}, nil)
	publishContact(t, client.WithToken(testkit.Token(t, client, "ada@example.com", "admin")), nil)
	ctx := context.WithoutCancel(client.Context())
	var def *pannier.FormDefinition
	def, err = cms.Forms().Definition(ctx, "contact", "")
	if err != nil || def.Slug != "contact" {
		t.Fatalf("Definition = %+v, %v", def, err)
	}
	var form *pannier.Form
	form, err = cms.Forms().Get(ctx, "contact")
	if err != nil || form.Action != "/send/contact" || form.Button() != "Send" || form.CaptchaScript() != "/send/captcha/v1.js" {
		t.Fatalf("Get = %+v, %v", form, err)
	}
	field := func(fields []pannier.FormField) pannier.FormField { return fields[1] }(form.Fields)
	if field.Name != "email" || field.InputType() != "email" || field.Text(forms.MsgSend) != "Send" || field.ID != "pannier-form-contact-email" {
		t.Errorf("field = %+v", field)
	}
}

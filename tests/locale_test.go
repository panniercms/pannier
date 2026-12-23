package tests

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/config"
	laravelconsole "go.laravel.com/console"
	"go.laravel.com/lang"
	"go.laravel.com/laraveltest"
	"go.laravel.com/queue"
	"go.laravel.com/routing"
	"go.laravel.com/view"
	"go.laravel.com/web"

	"github.com/panniercms/pannier"
	"github.com/panniercms/pannier/forms"
	"github.com/panniercms/pannier/i18n"
	"github.com/panniercms/pannier/internal/fakesmtp"
	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/internal/testkit"
	"github.com/panniercms/pannier/menus"
	"github.com/panniercms/pannier/schema"
	"github.com/panniercms/pannier/sitestrings"
)

// The current language (ADR 0055, section 1, and its note of 2026-12-22):
// Laravel Go's lang.WithLocale and lang.Locale, which Pannier sets for a
// page of the site from its address, and which str, menu, form,
// Content.String and Content.Menu read.

// languageSite has English (the default), French, German falling back to
// French, and Brazilian Portuguese, with French pages under /fr, German
// under /de and Portuguese under /pt-BR; site strings, a localized menu and
// localized forms.
func languageSite(cfg *pannier.Config) {
	cfg.Locales = []schema.Locale{
		{Code: "en", Label: "English"}, {Code: "fr", Label: "Français"},
		{Code: "de", Label: "Deutsch", Fallback: "fr"}, {Code: "pt-BR", Label: "Português (Brasil)"},
	}
	cfg.Collections = append(cfg.Collections,
		sitestrings.Collection(sitestrings.String("read_more", "Read more")),
		menus.Collection(menus.Localized),
		forms.Collection(forms.Localized),
	)
	cfg.Site = pannier.Site{URL: "https://example.com"}
}

// languagePage shows what a view reads: Laravel Go's language, a string, a
// menu, a form's locale, and a menu and form in a locale given to them.
const languagePage = `{{htmlLang}}|{{str "read_more"}}|{{range menu "main"}}{{.Label}}{{end}}|` +
	`{{with form "contact"}}{{.Locale}}{{end}}|{{range menu "main" "en"}}{{.Label}}{{end}}|{{with form "contact" "pt_br"}}{{.Locale}}{{end}}`

// languageProbe is what a request, a job or a command saw.
type languageProbe struct {
	mu   sync.Mutex
	seen map[string]string
}

var languageProbes = &languageProbe{seen: map[string]string{}}

func (p *languageProbe) note(key, value string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.seen[key] = value
}

func (p *languageProbe) get(key string) string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.seen[key]
}

// seen is what ctx's languages are: Laravel Go's, the content locale and
// the editor's interface language.
func seen(ctx context.Context) string {
	return lang.Locale(ctx) + " " + pannier.LocaleOf(ctx) + " " + i18n.LanguageOf(ctx)
}

// localeJob notes the languages it runs in.
type localeJob struct {
	Key string `json:"key"`
}

func (j localeJob) Handle(ctx context.Context) error {
	text, err := view.Render(ctx, "page", nil)
	languageProbes.note(j.Key, seen(ctx)+" "+string(text))
	return err
}

// localeCommand notes the languages a command runs in.
type localeCommand struct{}

func (localeCommand) Name() string        { return "test:locale" }
func (localeCommand) Description() string { return "Notes the current language." }
func (localeCommand) Run(ctx context.Context, c *laravelconsole.Console) error {
	languageProbes.note("command", seen(ctx))
	return nil
}

// languageApp runs languageSite with the page at /page in each language,
// a page whose own middleware chooses German, probes on the API and in the
// admin's hooks, and the job and command above. env replaces the tests'
// environment.
func languageApp(t *testing.T, env map[string]string) (*laraveltest.Client, *pannier.Pannier) {
	t.Helper()
	page := func(r *web.Request) *web.Response { return web.View("page", nil) }
	german := web.MiddlewareFunc(func(r *web.Request, next web.Next) *web.Response {
		return next(r.WithContext(lang.WithLocale(r, "de")))
	})
	client, cms := testkit.NewAppWith(t, func(cfg *pannier.Config) {
		languageSite(cfg)
		cfg.Hooks = append(cfg.Hooks, pannier.Hook{Collection: "articles", BeforeCommit: func(ctx context.Context, e store.Event) error {
			languageProbes.note("hook "+t.Name(), seen(ctx))
			_, err := queue.Dispatch(ctx, localeJob{Key: "admin job " + t.Name()})
			return err
		}})
	}, laravel.Options{
		Views:    fstest.MapFS{"page.html": {Data: []byte(languagePage)}},
		Jobs:     []any{localeJob{}},
		Commands: []laravel.Command{localeCommand{}},
		Routes: laravel.Routes{
			Web: func(route *routing.Router, _ *config.Config) {
				for _, prefix := range []string{"", "/fr", "/de", "/pt-BR"} {
					route.Get(prefix+"/page", page)
				}
				route.Get("/fr/chosen", page).Middleware(german)
			},
			API: func(route *routing.Router, _ *config.Config) {
				route.Get("/languageProbe", func(r *web.Request) *web.Response { return web.Text(seen(r)) })
			},
		},
	}, env)
	api := client.WithToken(testkit.Token(t, client, "ada@example.com", "admin"))
	id := api.PostJSON("/api/v1/strings", map[string]any{"read_more": "Read more"}).AssertCreated().JSON[map[string]any]()["id"].(string)
	api.PatchJSON("/api/v1/strings/"+id+"?locale=fr", map[string]any{"read_more": "La suite"}).AssertOK()
	api.PatchJSON("/api/v1/strings/"+id+"?locale=pt-BR", map[string]any{"read_more": "Leia mais"}).AssertOK()
	menu := api.PostJSON("/api/v1/menus", map[string]any{"title": "Main", "key": "main", "items": []any{
		map[string]any{"link": map[string]any{"type": "url", "url": "/articles", "label": "Articles"}},
	}}).AssertCreated().JSON[map[string]any]()["id"].(string)
	api.PatchJSON("/api/v1/menus/"+menu+"?locale=fr", map[string]any{"items": []any{
		map[string]any{"link": map[string]any{"type": "url", "url": "/fr/articles", "label": "Les articles"}},
	}}).AssertOK()
	publishContact(t, api, nil)
	return client, cms
}

func TestAPageIsInTheLanguageOfItsAddress(t *testing.T) {
	client, cms := languageApp(t, nil)
	// The default locale's page, then French, German (whose string and
	// menu fall back to French) and Portuguese. A locale given to menu and
	// form wins over the page's; codes match with "_" and in any case.
	client.Get("/page").AssertOK().AssertSee("en|Read more|Articles|en|Articles|pt-BR")
	client.Get("/fr/page").AssertOK().AssertSee("fr|La suite|Les articles|fr|Articles|pt-BR")
	client.Get("/de/page").AssertOK().AssertSee("de|La suite|Les articles|de|Articles|pt-BR")
	client.Get("/pt-BR/page").AssertOK().AssertSee("pt-BR|Leia mais|Articles|pt-BR|Articles|pt-BR")
	// A language the application sets afterwards wins over the address.
	client.Get("/fr/chosen").AssertOK().AssertSee("de|La suite|Les articles|de|")

	// Nothing leaks between requests, one after the other or at once.
	client.Get("/page").AssertOK().AssertSee("en|Read more|")
	var wg sync.WaitGroup
	for i := range 24 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			prefix, want := []string{"", "/fr", "/de"}[i%3], []string{"en|Read more|", "fr|La suite|", "de|La suite|"}[i%3]
			if body := client.Get(prefix + "/page").Body; !strings.HasPrefix(body, want) {
				t.Errorf("%s/page = %q; want %q…", prefix, body, want)
			}
		}()
	}
	wg.Wait()

	// From Go: Content.String and Content.Menu read ctx's language.
	ctx := lang.WithLocale(context.WithoutCancel(client.Context()), "FR")
	if got, err := cms.Site().String(ctx, "read_more"); err != nil || got != "La suite" {
		t.Errorf("String under FR = %q, %v", got, err)
	}
	if items, err := cms.Site().Menu(ctx, "main"); err != nil || len(items) != 1 || items[0].Label != "Les articles" {
		t.Errorf("Menu under FR = %+v, %v", items, err)
	}
}

// What LocaleOf gives for each current language. Each app is a subtest,
// so on PostgreSQL the first is gone before the second migrates.
func TestLocaleOfMatchesTheSitesLocales(t *testing.T) {
	t.Run("with locales", func(t *testing.T) {
		client, _ := languageApp(t, nil)
		base := context.WithoutCancel(client.Context())
		for current, want := range map[string]string{
			"":      "en",    // nothing chosen: APP_LOCALE, en
			"fr":    "fr",    // one of the site's
			"FR":    "fr",    // whatever its case
			"pt_BR": "pt-BR", // with "_"
			"pt-br": "pt-BR",
			"pt":    "pt-BR", // a base language the site has only with a region
			"de-AT": "de",    // a region the site lacks reads its language
			"fr_CA": "fr",
			"el":    "en", // none of the site's: the default, not an error
			"x-bad": "en",
		} {
			if got := pannier.LocaleOf(lang.WithLocale(base, current)); got != want {
				t.Errorf("LocaleOf under %q = %q; want %q", current, got, want)
			}
		}
		// A string read under a language the site lacks is the default's.
		if got, err := pannier.From(base).Site().String(lang.WithLocale(base, "el"), "read_more"); err != nil || got != "Read more" {
			t.Errorf("String under el = %q, %v", got, err)
		}
		// A locale given to the functions that is none of the site's is an
		// error naming locale, as before, so a typo fails in tests.
		if _, err := pannier.From(base).Site().MenuIn(base, "main", "el"); err == nil || !strings.Contains(err.Error(), "locale") {
			t.Errorf("MenuIn in el: %v; want an error naming locale", err)
		}
	})
	t.Run("without locales", func(t *testing.T) {
		// On a site without locales LocaleOf is "", whatever the language.
		plain, _ := newApp(t, nil, nil)
		if got := pannier.LocaleOf(lang.WithLocale(plain.Context(), "fr")); got != "" {
			t.Errorf("LocaleOf without locales = %q", got)
		}
	})
}

// The admin, the API, jobs and commands: Pannier sets no language for them.
func TestTheAdminTheAPIJobsAndCommandsKeepTheirLanguage(t *testing.T) {
	// APP_LOCALE is French here, so "left alone" (fr) differs from "set to
	// the page's" (en for /page).
	client, _ := languageApp(t, map[string]string{"APP_LOCALE": "fr"})
	client.Get("/page").AssertOK().AssertSee("en|Read more|")
	// The API is left alone: APP_LOCALE, and the interface language is
	// English as for any API request.
	client.Get("/api/languageProbe").AssertOK().AssertSee("fr fr en")

	// An editor whose admin language is German saves an article: the hook
	// runs with the editor's interface language, and the content's
	// language is APP_LOCALE's, not German; a job it dispatches too.
	editor := browserIn(t, client, "grace@example.com", "admin", "de")
	editor.PostJSON("/admin/collections/articles", map[string]any{"title": "Hello"}).AssertRedirectContains("/admin/collections/articles/")
	if got := languageProbes.get("hook " + t.Name()); got != "fr fr de" {
		t.Errorf("an admin save's hook saw %q; want fr fr de", got)
	}
	// (The tests' sync queue runs the job with the request's context, so
	// it keeps the editor's interface language too; a worker would not.)
	if got := languageProbes.get("admin job " + t.Name()); !strings.HasPrefix(got, "fr fr ") || !strings.HasSuffix(got, " fr|La suite|Les articles|fr|Articles|pt-BR") {
		t.Errorf("a job queued from the admin saw %q", got)
	}

	// A job dispatched in a language runs in it, and renders in it.
	ctx := context.WithoutCancel(client.Context())
	key := "job " + t.Name()
	if _, err := queue.Dispatch(lang.WithLocale(ctx, "pt_BR"), localeJob{Key: key}); err != nil {
		t.Fatal(err)
	}
	if got := languageProbes.get(key); got != "pt_BR pt-BR en pt-BR|Leia mais|Articles|pt-BR|Articles|pt-BR" {
		t.Errorf("a job in pt_BR saw %q", got)
	}
	// A command runs in APP_LOCALE.
	client.Command("test:locale").AssertSuccessful()
	if got := languageProbes.get("command"); got != "fr fr en" {
		t.Errorf("a command saw %q; want fr fr en", got)
	}

	// The editor's interface language and the content's never set each
	// other.
	both := i18n.WithLanguage(lang.WithLocale(ctx, "de"), "el")
	if got := seen(both); got != "de de el" {
		t.Errorf("both set: %q", got)
	}
	if got := seen(i18n.WithLanguage(ctx, "de")); got != "fr fr de" {
		t.Errorf("only the interface language: %q", got)
	}
}

// A form's confirmation is written in the submission's language, Laravel Go's
// words in its layout too.
func TestAConfirmationIsInTheSubmissionsLanguage(t *testing.T) {
	for _, tc := range []struct{ locale, lang, body string }{
		{"", "en", "Thank you. We received"},
		{"el", "el", "Σας ευχαριστούμε."},
	} {
		t.Run(cmpOr(tc.locale, "default"), func(t *testing.T) {
			fake, client, api := confirmationApp(t)
			publishContact(t, api, map[string]any{"notifications": []any{}, "send_confirmation": true})
			path := "/api/v1/forms/contact/submissions"
			if tc.locale != "" {
				path += "?locale=" + tc.locale
			}
			client.PostJSON(path, validAnswers()).AssertCreated()
			msgs := fake.Messages()
			if len(msgs) != 1 {
				t.Fatalf("sent %d emails", len(msgs))
			}
			html := htmlPart(t, msgs[0].Data)
			if !strings.Contains(html, fmt.Sprintf(`<html lang="%s">`, tc.lang)) {
				t.Errorf("the confirmation's html lang is not %s:\n%s", tc.lang, html)
			}
			if !strings.Contains(html, tc.body) {
				t.Errorf("the confirmation does not say %q:\n%s", tc.body, html)
			}
		})
	}
}

// confirmationApp is a site with forms in English and Greek that sends
// mail to a fake SMTP server.
func confirmationApp(t *testing.T) (*fakesmtp.Server, *laraveltest.Client, *laraveltest.Client) {
	t.Helper()
	fake := &fakesmtp.Server{Auth: []string{"PLAIN", "LOGIN"}, User: "hello@example.com", Pass: testkit.MailPassword}
	port := fake.Start(t)
	vars := testkit.OnPort(port)
	vars["MAIL_MAILER"], vars["PANNIER_MAIL_PRIVATE_HOSTS"] = "pannier", "allow"
	client, _ := testkit.NewAppWith(t, formSite(true), laravel.Options{}, vars)
	client.Command("pannier:user ada@example.com --name Ada --role admin --password long-enough-password").AssertSuccessful()
	testkit.SignIn(client, "ada@example.com", "long-enough-password").AssertRedirect("/admin/")
	client.From("/admin/mail").PutJSON("/admin/mail", testkit.SMTPSettings(port)).AssertRedirect("/admin/mail")
	return fake, client, client.WithToken(testkit.Token(t, client, "api@example.com", "admin"))
}

func cmpOr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// localdate writes a date in the view's language (ADR 0055, section 2).
func TestLocaldateWritesInTheViewsLanguage(t *testing.T) {
	const dates = `{{localdate .t}}|{{localdate .day "day"}}|{{localdate .day "long" "el"}}|{{localdate .at "time"}}|{{localdate .none}}{{localdate .empty}}|{{localdate .day "month"}}`
	data := map[string]any{
		"t": time.Date(2026, 5, 22, 14, 30, 0, 0, time.UTC), "day": "2026-05-22", "at": "2026-05-22T14:30:00+03:00",
		"none": nil, "empty": "",
	}
	page := func(r *web.Request) *web.Response { return web.View("dates", data) }
	client, _ := testkit.NewAppWith(t, languageSite, laravel.Options{
		Views: fstest.MapFS{"dates.html": {Data: []byte(dates)}, "bad.html": {Data: []byte(`{{localdate .v .style}}`)}},
		Routes: laravel.Routes{Web: func(route *routing.Router, _ *config.Config) {
			route.Get("/dates", page)
			route.Get("/fr/dates", page)
		}},
	}, nil)
	client.Get("/dates").AssertOK().AssertSee("May 22, 2026|Fri, May 22|22 Μαΐου 2026|2:30 PM||May 2026")
	client.Get("/fr/dates").AssertOK().AssertSee("22 mai 2026|ven. 22 mai|22 Μαΐου 2026|14:30||mai 2026")
	// In a job, or an email, the current language.
	ctx := lang.WithLocale(context.WithoutCancel(client.Context()), "pt_BR")
	got, err := view.Render(ctx, "dates", data)
	if err != nil || string(got) != "22 de mai. de 2026|sex., 22 de mai.|22 Μαΐου 2026|14:30||maio de 2026" {
		t.Errorf("under pt_BR: %q, %v", got, err)
	}
	// Mistakes fail the render, naming what is wrong.
	for _, c := range []struct {
		v     any
		style string
		want  string
	}{
		{"2026-05-22", "weekly", `"weekly" is not a style; use short, medium, long, full, day, month, time`},
		{"22/05/2026", "", `"22/05/2026" is not a date`},
		{42, "", "a int is not a date"},
	} {
		if _, err := view.Render(ctx, "bad", map[string]any{"v": c.v, "style": c.style}); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("localdate %v %q: %v; want %q", c.v, c.style, err, c.want)
		}
	}
}

// Laravel Go's default language is English. A site in Greek first that does
// not set APP_LOCALE has Greek where no language is set, as it had before;
// one that sets it has its word, and doctor's warning.
func TestTheDefaultLanguageIsTheSitesUnlessSet(t *testing.T) {
	for _, c := range []struct{ appLocale, want, doctor string }{
		{"", "el", "el, for jobs, commands and emails that set none"},
		{"el", "el", "el, for jobs, commands and emails that set none"},
		{"en", "en", "APP_LOCALE is en, and the site's default locale is el"},
		{"ja", "el", "APP_LOCALE is ja, which is none of the site's locales"},
	} {
		t.Run(cmpOr(c.appLocale, "unset"), func(t *testing.T) {
			env := map[string]string{}
			if c.appLocale != "" {
				env["APP_LOCALE"] = c.appLocale
			}
			client, _ := testkit.NewAppWith(t, func(cfg *pannier.Config) {
				cfg.Locales = []schema.Locale{{Code: "el", Label: "Ελληνικά"}, {Code: "en", Label: "English"}}
			}, laravel.Options{}, env)
			ctx := context.WithoutCancel(client.Context())
			if got := pannier.LocaleOf(ctx); got != c.want {
				t.Errorf("LocaleOf = %q, want %q", got, c.want)
			}
			// A guest's own language still wins, English on a Greek site too.
			if got := pannier.LocaleOf(lang.WithLocale(ctx, "en")); got != "en" {
				t.Errorf("under en: %q", got)
			}
			client.Command("pannier:doctor").AssertOutputContains(c.doctor)
		})
	}
}

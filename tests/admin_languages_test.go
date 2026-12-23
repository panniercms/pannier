package tests

import (
	"bufio"
	"os"
	"regexp"
	"slices"
	"testing"
	"time"

	"go.laravel.com/webtest"

	"github.com/panniercms/pannier"
	"github.com/panniercms/pannier/internal/accounts"
	"github.com/panniercms/pannier/internal/version"
)

// The admin's interface language (ADR 0036, phase 1). The catalogues come
// from the committed admin build (admin/dist/locales).

// language asserts a full page load's <html lang dir>, the catalogue it
// preloads (none for English) and the pannier.language prop.
func language(t *testing.T, res *webtest.Response, tag string) {
	t.Helper()
	res.AssertOK().AssertSee(`<html lang="` + tag + `" dir="ltr">`)
	if tag == "en" {
		res.AssertDontSee(`data-pannier-catalogue`)
	} else {
		res.AssertSee(`href="/vendor/pannier/locales/` + tag + `.json?id=`)
	}
	res.AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("pannier.language.tag", tag).Equals("pannier.language.dir", "ltr").Etc()
	})
}

func TestAdminLanguageFromTheBrowser(t *testing.T) {
	client := newClient(t)
	guest := func(accept string) *webtest.Response {
		c := client.NewBrowser()
		if accept != "" {
			c = c.WithHeader("Accept-Language", accept)
		}
		return c.Get("/admin/login")
	}
	// No preference anywhere: English, with nothing to fetch.
	language(t, guest(""), "en")
	language(t, guest("el-GR,el;q=0.9,en;q=0.8"), "el")
	// A region finds its language, and Brazilian Portuguese the European
	// catalogue.
	language(t, guest("de-AT"), "de")
	language(t, guest("pt-BR,pt;q=0.9"), "pt-PT")
	// q=0 means "not this one"; "*" and a language Pannier does not have
	// match nothing; a header that cannot be read is ignored.
	language(t, guest("el;q=0, de;q=0.5"), "de")
	language(t, guest("*"), "en")
	language(t, guest("sv-SE, nb"), "en")
	language(t, guest("this is ;; not a header"), "en")
	// The first available language in the browser's order wins.
	language(t, guest("sv, fr-CA;q=0.9, el;q=0.8"), "fr")

	// The format locale keeps the browser's region.
	guest("en-GB,en;q=0.9").AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("pannier.language.format", "en-GB").Etc()
	})
	guest("pt-BR").AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("pannier.language.format", "pt-BR").Equals("languages.0.tag", "en").Etc()
	})
	guest("el").AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("pannier.language.format", "el").Etc()
	})
}

func TestAdminLanguageSiteDefaultAndLimit(t *testing.T) {
	client := newClientWith(t, func(cfg *pannier.Config) {
		cfg.AdminLanguage = "el"
		cfg.AdminLanguages = []string{"el", "pt-pt"}
	})
	guest := func(accept string) *webtest.Response {
		return client.NewBrowser().WithHeader("Accept-Language", accept).Get("/admin/login")
	}
	// The browser comes before the site's default ...
	language(t, guest("pt-BR"), "pt-PT")
	// ... English is always offered ...
	language(t, guest("en-US"), "en")
	// ... and a language the site does not offer falls to the default.
	language(t, guest("de-DE"), "el")
	language(t, guest(""), "el")
	guest("").AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("languages.0.tag", "en").Equals("languages.1.tag", "el").
			Equals("languages.1.name", "Ελληνικά").Missing("languages.1.draft").
			Equals("languages.2.tag", "pt-PT").Missing("languages.3").Etc()
	})
}

// A site default the site does not offer is no default. (A test of its
// own: two applications in one test wait for each other's database on
// PostgreSQL.)
func TestAdminLanguageDefaultMustBeOffered(t *testing.T) {
	other := newClientWith(t, func(cfg *pannier.Config) {
		cfg.AdminLanguage = "de"
		cfg.AdminLanguages = []string{"el"}
	})
	language(t, other.Get("/admin/login"), "en")
}

func TestAdminLanguageChosenOnTheSignInPage(t *testing.T) {
	client := newClient(t)
	client.Command("pannier:user ada@example.com --role admin --password long-enough-password").AssertSuccessful()
	b := client.NewBrowser().WithHeader("Accept-Language", "de")

	// The picker keeps the choice in a cookie and loads the page again
	// in full.
	b.From("/admin/login").WithHeader("X-Inertia", "true").PostJSON("/admin/language", map[string]any{"language": "el"}).
		AssertConflict().AssertHeader("X-Inertia-Location", "/admin/login").AssertCookie(adminuiLanguageCookie, "el")
	// A language Pannier does not have is refused.
	b.From("/admin/login").PostJSON("/admin/language", map[string]any{"language": "tlh"}).AssertInvalid("language")
	// The cookie comes before the browser.
	language(t, b.Get("/admin/login"), "el")
	language(t, client.NewBrowser().WithHeader("Accept-Language", "de").WithCookie(adminuiLanguageCookie, "el").Get("/admin/login"), "el")
	// An unknown language in the cookie is ignored.
	language(t, client.NewBrowser().WithHeader("Accept-Language", "de").WithCookie(adminuiLanguageCookie, "xx").Get("/admin/login"), "de")

	// Signing in keeps the explicit choice as Ada's preference, without a
	// version (a preference, not a change to her account, so not in
	// Activity), and loads the admin in full (the language stays the same
	// here, so a plain redirect).
	b.PostJSON("/admin/login", map[string]any{"email": "ada@example.com", "password": "long-enough-password"}).
		AssertRedirect("/admin/")
	ada, err := accounts.FindUserByEmail(client.Context(), "ada@example.com")
	if err != nil || ada.Language == nil || *ada.Language != "el" {
		t.Fatalf("Ada's language: %v, %v; want el", ada.Language, err)
	}
	history, err := version.List(client.Context(), "pannier_users", ada.ID)
	if err != nil || len(history) != 1 || history[0].Op != version.Created {
		t.Fatalf("history %+v, %v; want only the account's creation", history, err)
	}
	language(t, b.Get("/admin/"), "el")

	// A choice made later on the sign-in page does not replace it.
	other := client.NewBrowser().WithCookie(adminuiLanguageCookie, "fr")
	other.PostJSON("/admin/login", map[string]any{"email": "ada@example.com", "password": "long-enough-password"}).
		AssertRedirect("/admin/")
	language(t, other.Get("/admin/"), "el")

	// Signing out to a page in another language loads it in full; to one
	// in the same language, it is an ordinary redirect.
	other.WithoutRedirects().WithHeader("X-Inertia", "true").Post("/admin/logout", nil).
		AssertConflict().AssertHeader("X-Inertia-Location", "/admin/login")
	language(t, other.Get("/admin/login"), "fr")
	b.WithoutRedirects().Post("/admin/logout", nil).AssertRedirect("/admin/login").AssertHeaderMissing("X-Inertia-Location")
}

func TestAdminLanguageOfTheUser(t *testing.T) {
	client := newClientWith(t, func(cfg *pannier.Config) { cfg.AdminLanguages = []string{"el", "de", "fr"} })
	ada := browser(t, client, "ada@example.com", "admin").WithHeader("Accept-Language", "fr-FR")
	id := func(email string) string {
		u, err := accounts.FindUserByEmail(client.Context(), email)
		if err != nil {
			t.Fatal(err)
		}
		return u.ID
	}

	// Automatic: the browser's language.
	language(t, ada.Get("/admin/account"), "fr")
	ada.Get("/admin/account").AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("user.language", "").Equals("automaticLanguage", "fr").Etc()
	})

	// The Account card saves it and loads the page again in full.
	ada.WithHeader("X-Inertia", "true").PutJSON("/admin/account/language", map[string]any{"language": "EL"}).
		AssertConflict().AssertHeader("X-Inertia-Location", "/admin/account")
	language(t, ada.Get("/admin/account"), "el")
	// The user's choice comes before a cookie and the browser.
	language(t, ada.WithCookie(adminuiLanguageCookie, "de").Get("/admin/"), "el")
	// A preference: no version, so nothing in Activity or History.
	history, err := version.List(client.Context(), "pannier_users", id("ada@example.com"))
	if err != nil || len(history) != 1 || history[0].Op != version.Created {
		t.Fatalf("history %+v, %v; want only the account's creation", history, err)
	}
	if _, in := history[0].Snapshot["language"]; in {
		t.Fatalf("snapshot %v holds the language, a preference", history[0].Snapshot)
	}

	// Unknown tags, and tags the site does not offer, are refused.
	ada.PutJSON("/admin/account/language", map[string]any{"language": "xx"}).AssertInvalid("language")
	ada.PutJSON("/admin/account/language", map[string]any{"language": "pl"}).AssertInvalid("language")
	ada.PutJSON("/admin/account/language", map[string]any{"language": "not a tag at all"}).AssertInvalid("language")

	// Back to Automatic: NULL, still without a version.
	ada.PutJSON("/admin/account/language", map[string]any{"language": ""}).AssertRedirect("/admin/account")
	language(t, ada.Get("/admin/account"), "fr")
	history, _ = version.List(client.Context(), "pannier_users", id("ada@example.com"))
	if len(history) != 1 {
		t.Fatalf("history %+v; want no version for going back to Automatic", history)
	}
	// Saving the same language again records nothing.
	before := len(history)
	ada.PutJSON("/admin/account/language", map[string]any{"language": ""}).AssertRedirect("/admin/account")
	if history, _ = version.List(client.Context(), "pannier_users", id("ada@example.com")); len(history) != before {
		t.Fatalf("%d versions; want %d", len(history), before)
	}

	// An administrator sets another user's language on the Users form,
	// for someone invited too (ADR 0038); leaving it out keeps it.
	link := invite(t, ada, map[string]any{"name": "Grace", "email": "grace@example.com", "role": "editor", "language": "de"})
	ada.Get("/admin/users?status=invited").AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("invites.0.language", "de").Equals("languages.0.tag", "en").Etc()
	})
	ada.PostJSON("/admin/users/invites", map[string]any{"email": "tlh@example.com", "role": "editor", "language": "tlh"}).
		AssertInvalid("language")
	acceptInvite(t, client.NewBrowser(), link, "Grace")
	grace := id("grace@example.com")
	ada.Get("/admin/users/" + grace).AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("selected.user.language", "de").Equals("languages.0.tag", "en").Etc()
	})
	history, _ = version.List(client.Context(), "pannier_users", grace)
	if _, in := history[0].Snapshot["language"]; history[0].Op != version.Created || in {
		t.Fatalf("created %+v; want the language, a preference, left out", history[0])
	}
	form := ada.From("/admin/users/" + grace)
	form.PatchJSON("/admin/users/"+grace, map[string]any{"name": "Grace Hopper", "email": "grace@example.com", "role": "editor"}).AssertRedirectBack()
	ada.Get("/admin/users/" + grace).AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("selected.user.language", "de").Equals("selected.user.name", "Grace Hopper").Etc()
	})
	form.PatchJSON("/admin/users/"+grace, map[string]any{"name": "Grace Hopper", "email": "grace@example.com", "role": "editor", "language": "tlh"}).
		AssertInvalid("language")
	form.PatchJSON("/admin/users/"+grace, map[string]any{"name": "Grace Hopper", "email": "grace@example.com", "role": "editor", "language": ""}).
		AssertRedirectBack()
	ada.Get("/admin/users/" + grace).AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("selected.user.language", "").Etc()
	})
	// Her name changed (a version); her language alone did not make one.
	history, _ = version.List(client.Context(), "pannier_users", grace)
	if len(history) != 2 || !slices.Equal(history[0].Changed, []string{"name"}) {
		t.Fatalf("history %+v; want the creation and the name change only", history)
	}
}

// The setup page's picker sets the same cookie, and the first
// administrator's account keeps it.
func TestAdminLanguageChosenOnTheSetupPage(t *testing.T) {
	client := newClient(t)
	link := setupLink(t, func() { client.Get("/admin/login").AssertOK() })
	b := client.NewBrowser()
	b.From(link).PostJSON("/admin/language", map[string]any{"language": "uk"}).AssertRedirect(link)
	language(t, b.Get(link), "uk")
	b.PostJSON(link, map[string]any{
		"name": "Ada", "email": "ada@example.com", "password": "long-enough-password", "password_confirmation": "long-enough-password",
	}).AssertRedirect("/admin/")
	ada, err := accounts.FindUserByEmail(client.Context(), "ada@example.com")
	if err != nil || ada.Language == nil || *ada.Language != "uk" {
		t.Fatalf("Ada's language: %v, %v; want uk", ada.Language, err)
	}
	// The language is a preference, kept out of the account's history.
	history, _ := version.List(client.Context(), "pannier_users", ada.ID)
	if _, in := history[0].Snapshot["language"]; in || slices.Contains(history[0].Changed, "language") {
		t.Fatalf("created %+v; want the language left out", history[0])
	}
}

// The API ignores Accept-Language (ADR 0036, question 12).
func TestAdminLanguageLeavesTheAPIInEnglish(t *testing.T) {
	client := newClient(t)
	client.WithHeader("Accept-Language", "el").GetJSON("/api/v1/articles").
		AssertForbidden().AssertJSONPath("message", "The Public role may not read articles.")
}

// adminuiLanguageCookie is the sign-in page's cookie.
const adminuiLanguageCookie = "pannier_language"

var setupPattern = regexp.MustCompile(`/admin/setup/[A-Za-z0-9_-]+`)

// setupLink runs open, which makes the server print the setup link to its
// standard error, and returns the link's path.
func setupLink(t *testing.T, open func()) string {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	stderr := os.Stderr
	os.Stderr = w
	found := make(chan string, 1)
	go func() {
		scan := bufio.NewScanner(r)
		for scan.Scan() {
			if m := setupPattern.FindString(scan.Text()); m != "" {
				found <- m
				break
			}
		}
		for scan.Scan() {
		}
	}()
	open()
	os.Stderr = stderr
	_ = w.Close()
	select {
	case link := <-found:
		return link
	case <-time.After(5 * time.Second):
		t.Fatal("the server printed no setup link")
		return ""
	}
}

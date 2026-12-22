package pannier

import (
	"context"
	"strings"

	"go.laravel.com/lang"
	"go.laravel.com/web"
)

// The current language (ADR 0055, section 1, as its note of 2026-12-22
// changed it). Laravel Go's lang.WithLocale and lang.Locale are the one
// current language of a request, a job, a workflow or an email. Pannier
// sets it for a page of the site from the page's address (siteLanguage),
// and its view functions and Content.String and Content.Menu read it
// (localeOf). The editor's interface language, i18n.WithLanguage, is
// another thing: neither sets the other.

// LocaleOf returns the content locale of ctx's current language: the one of
// the site's locales that lang.Locale(ctx) names, or the default locale when
// it names none of them, and "" on a site without locales. On a page of the
// site it is the locale of the page's address, unless the application set
// another with lang.WithLocale; in a job it is the language the job was
// dispatched in; in a command, APP_LOCALE's.
//
//	locale := pannier.LocaleOf(r) // "el" on https://example.com/el/rooms/oak
//
// Codes match whatever their case, with "-" or "_" (pt_BR is pt-BR). A
// language with a region the site lacks reads its base language (de-AT is
// de on a site with de), and a base language the site has only with a
// region reads the first of the site's locales with it (pt is pt-BR on a
// site with pt-BR), as Laravel Go matches a browser's languages. Like From,
// it panics when ctx carries no application with Pannier.
func LocaleOf(ctx context.Context) string {
	return From(ctx).localeOf(ctx)
}

// localeOf is LocaleOf for Pannier's own code, which may be handed a
// context with no application (a test's): it then reads the default.
func (g *Pannier) localeOf(ctx context.Context) string {
	def := g.defaultLocale()
	if def == "" {
		return ""
	}
	if code, ok := g.siteLocale(currentLanguage(ctx)); ok {
		return code
	}
	return def
}

// localeOr returns the first of given, as one of the site's codes when it
// matches one, else ctx's locale. A given code that matches none of the
// site's locales is returned as it is, so the read that uses it fails with
// the store's error naming locale, as before.
func (g *Pannier) localeOr(ctx context.Context, given []string) string {
	if len(given) > 0 && given[0] != "" {
		if code, ok := g.siteLocale(given[0]); ok {
			return code
		}
		return given[0]
	}
	return g.localeOf(ctx)
}

// currentLanguage is lang.Locale(ctx), or "" for a context without an
// application, which lang.Locale refuses with a panic.
func currentLanguage(ctx context.Context) (locale string) {
	if ctx == nil {
		return ""
	}
	defer func() {
		if recover() != nil {
			locale = ""
		}
	}()
	return lang.Locale(ctx)
}

// siteLocale returns the site's locale that code names, matched as LocaleOf
// says, or false when it names none.
func (g *Pannier) siteLocale(code string) (string, bool) {
	want := normalizeLocale(code)
	if want == "" {
		return "", false
	}
	codes := g.Registry().LocaleCodes()
	// The language itself, then without its region (de-AT reads de).
	for name := want; name != ""; name = broaderLocale(name) {
		for _, c := range codes {
			if normalizeLocale(c) == name {
				return c, true
			}
		}
	}
	// A base language the site has only with a region (pt reads pt-BR).
	for _, c := range codes {
		if strings.HasPrefix(normalizeLocale(c), want+"_") {
			return c, true
		}
	}
	return "", false
}

// normalizeLocale is the spelling codes are compared in, as Laravel Go
// compares them: lower case, with "_" for "-".
func normalizeLocale(code string) string {
	return strings.ToLower(strings.ReplaceAll(strings.TrimSpace(code), "-", "_"))
}

// broaderLocale is a normalized code without its last part, or "".
func broaderLocale(code string) string {
	if i := strings.LastIndexByte(code, '_'); i > 0 {
		return code[:i]
	}
	return ""
}

// siteLanguage is the global middleware that sets Laravel Go's current
// language for a page of the site to the locale of its address, host and
// path, so str, menu, form, Content.String, Laravel Go's own messages and
// htmlLang are in the page's language. It runs on a site with locales, in
// the global stack after Laravel Go's own middleware and before the
// application's (Options.Middleware changes the stacks after packages), so
// every web route, the fallback and a 404 see it, and a middleware or
// handler of the application that calls lang.WithLocale afterwards wins.
// The admin, the API, the media files and Pannier's own routes are left
// alone: the admin has the editor's language (i18n.WithLanguage), and a form
// post takes the language of the page it came from.
//
// The language comes from the address alone, never from a header or a
// cookie, so a cache keyed by the address stays right and no Vary is added.
type siteLanguage struct{ g *Pannier }

func (m siteLanguage) Handle(r *web.Request, next web.Next) *web.Response {
	if m.g.notAPage(r.URL.Path) {
		return next(r)
	}
	return next(r.WithContext(lang.WithLocale(r.Context(), m.g.requestLocale(r.Host, r.URL.Path))))
}

package adminui

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io/fs"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"go.laravel.com/cookie"
	"go.laravel.com/inertia"
	"go.laravel.com/web"
	"golang.org/x/text/language"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/i18n"
	"github.com/panniercms/pannier/internal/accounts"
	"github.com/panniercms/pannier/internal/brand"
	"github.com/panniercms/pannier/internal/labels"
	"github.com/panniercms/pannier/internal/store"

	"github.com/panniercms/pannier/internal/jsonbody"
)

// The admin's interface language (ADR 0036, phase 1). It is not the
// content locale (locales.go): a Greek editor may edit English content.
//
// The languages are listed once, in admin/src/locales/languages.ts; the
// admin's build writes that list to locales/index.json and every catalogue
// but English to locales/<tag>.json, beside app.js. Go reads the list from
// the embedded build, so the browser and the server agree on it.

// Language is one entry of the registry.
type Language struct {
	// Tag is the BCP 47 tag, such as "el" or "pt-PT".
	Tag string `json:"tag"`
	// Name is the language's name in itself, such as "Ελληνικά".
	Name string `json:"name"`
	// Dir is "ltr" or "rtl".
	Dir string `json:"dir"`
}

// English is the source language and the fallback for every message. It
// is always available and needs no catalogue file: it is built into
// app.js.
var English = Language{Tag: "en", Name: "English", Dir: "ltr"}

// LanguageCookie holds the language chosen on the sign-in and setup pages,
// for someone not signed in.
const LanguageCookie = brand.Slug + "_language"

// languageCookieLifetime is how long the sign-in page's choice is kept.
const languageCookieLifetime = 365 * 24 * time.Hour

// LanguageRegistry returns the registry from a built admin (admin.Assets),
// or English alone when the admin was not built or its list is unreadable.
func LanguageRegistry(assets fs.FS) []Language {
	data, err := fs.ReadFile(assets, "locales/index.json")
	if err != nil {
		return []Language{English}
	}
	var list []Language
	if err := json.Unmarshal(data, &list); err != nil {
		return []Language{English}
	}
	out := []Language{English}
	for _, l := range list {
		if l.Tag != English.Tag && l.Tag != "" {
			// <html dir> is written from this: anything but "rtl" is "ltr".
			if l.Dir != "rtl" {
				l.Dir = "ltr"
			}
			out = append(out, l)
		}
	}
	return out
}

// Languages are the admin languages a site offers, and how one is chosen
// for a request.
type Languages struct {
	registry  []Language
	available []Language
	// fallback is Config.AdminLanguage when it is available, else English.
	fallback Language
	matcher  language.Matcher
	// ids are short hashes of the catalogue files, for their URLs.
	ids map[string]string
	// assets holds the catalogue files, and catalogues the server.*
	// messages read from them, by tag (translate.go).
	assets     fs.FS
	catalogues sync.Map
	// translations are the application's translations of its labels
	// (labels.go), or nil.
	translations *labels.Translations
}

// NewLanguages returns the languages to offer from registry: the tags in
// allowed (Config.AdminLanguages), or every language when allowed is
// empty, with English always. def (Config.AdminLanguage) is the site's
// default. Tags that are not in the registry are left out; pannier:doctor
// reports them (see Unknown). assets holds the catalogue files, or is nil.
func NewLanguages(registry []Language, def string, allowed []string, assets fs.FS) *Languages {
	l := &Languages{registry: registry, fallback: English, ids: map[string]string{}, assets: assets}
	want := map[string]bool{English.Tag: true}
	for _, tag := range allowed {
		want[Canonical(tag)] = true
	}
	tags := make([]language.Tag, 0, len(registry))
	for _, lang := range registry {
		if len(allowed) > 0 && !want[lang.Tag] {
			continue
		}
		l.available = append(l.available, lang)
		tags = append(tags, language.Make(lang.Tag))
		if assets != nil && lang.Tag != English.Tag {
			if data, err := fs.ReadFile(assets, "locales/"+lang.Tag+".json"); err == nil {
				sum := sha256.Sum256(data)
				l.ids[lang.Tag] = hex.EncodeToString(sum[:8])
			}
		}
	}
	l.matcher = language.NewMatcher(tags)
	if found, ok := l.Find(def); ok {
		l.fallback = found
	}
	return l
}

// Canonical writes tag in its canonical form ("pt-pt" is "pt-PT"), or
// returns it as given when it is not a language tag.
func Canonical(tag string) string {
	t, err := language.Parse(tag)
	if err != nil {
		return tag
	}
	return t.String()
}

// Available lists the languages offered, in the registry's order.
func (l *Languages) Available() []Language { return l.available }

// Registry lists every language Pannier has, offered or not.
func (l *Languages) Registry() []Language { return l.registry }

// Find returns the offered language with tag, in any case.
func (l *Languages) Find(tag string) (Language, bool) {
	if tag == "" {
		return Language{}, false
	}
	tag = Canonical(tag)
	for _, lang := range l.available {
		if lang.Tag == tag {
			return lang, true
		}
	}
	return Language{}, false
}

// Unknown returns the tags among tags that are not in the registry.
func (l *Languages) Unknown(tags ...string) []string {
	var out []string
	for _, tag := range tags {
		known := false
		for _, lang := range l.registry {
			known = known || lang.Tag == Canonical(tag)
		}
		if !known {
			out = append(out, tag)
		}
	}
	return out
}

// Match returns the offered language that best fits an Accept-Language
// header, if any does: pt-BR finds pt-PT, de-AT finds de. "*", a language
// with q=0 and a header that cannot be read find none.
func (l *Languages) Match(acceptLanguage string) (Language, bool) {
	tags, _, err := language.ParseAcceptLanguage(acceptLanguage)
	if err != nil || len(tags) == 0 {
		return Language{}, false
	}
	_, i, confidence := l.matcher.Match(tags...)
	if confidence == language.No || i < 0 || i >= len(l.available) {
		return Language{}, false
	}
	return l.available[i], true
}

// Automatic is the language for someone who has not chosen one: the
// browser's, else the site's default, else English.
func (l *Languages) Automatic(acceptLanguage string) Language {
	if lang, ok := l.Match(acceptLanguage); ok {
		return lang
	}
	return l.fallback
}

// Resolve picks a request's language, trying in turn the user's choice,
// the sign-in page's cookie (only for someone not signed in; pass "" for
// a signed-in user), the browser's Accept-Language, the site's default and
// English. The first that is offered wins.
func (l *Languages) Resolve(choice, cookie, acceptLanguage string) Language {
	for _, tag := range []string{choice, cookie} {
		if lang, ok := l.Find(tag); ok {
			return lang
		}
	}
	return l.Automatic(acceptLanguage)
}

// FormatLocale is the locale dates and numbers are written in: the
// interface language with the region of the first Accept-Language entry of
// the same language (en with en-GB is en-GB), else the language's own tag.
// The admin works it out the same way from navigator.languages.
func FormatLocale(lang Language, acceptLanguage string) string {
	base, _ := language.Make(lang.Tag).Base()
	tags, _, _ := language.ParseAcceptLanguage(acceptLanguage)
	for _, t := range tags {
		if b, _ := t.Base(); b == base && t.String() != "und" {
			return t.String()
		}
	}
	return lang.Tag
}

// --- Requests -----------------------------------------------------------------

// language returns the request's interface language (ADR 0036, section 1).
func (h *Handlers) language(r *web.Request) Language {
	// Viewing as a user (ADR 0043) keeps the administrator's language.
	if u := realUser(r.Context()); u != nil {
		return h.userLanguage(r, u)
	}
	if u := accounts.Current(r); u != nil {
		return h.userLanguage(r, u)
	}
	return h.guestLanguage(r)
}

// guestLanguage is the language of the pages for someone not signed in.
func (h *Handlers) guestLanguage(r *web.Request) Language {
	return h.Languages.Resolve("", h.languageCookie(r), r.Header.Get("Accept-Language"))
}

// userLanguage is u's language.
func (h *Handlers) userLanguage(r *web.Request, u *accounts.User) Language {
	choice := ""
	if u.Language != nil {
		choice = *u.Language
	}
	return h.Languages.Resolve(choice, "", r.Header.Get("Accept-Language"))
}

// redirectIn sends the browser to path: a full page load when the
// language changes on the way (signing in or out), so the new catalogue
// and <html lang> load with it; an ordinary redirect otherwise.
func (h *Handlers) redirectIn(shown, next Language, path string) *web.Response {
	if shown.Tag != next.Tag {
		return inertia.Location(path)
	}
	return web.Redirect(path)
}

// languageCookie returns the language chosen on the sign-in or setup page,
// or "".
func (h *Handlers) languageCookie(r *web.Request) string {
	c, err := r.Cookie(LanguageCookie)
	if err != nil {
		return ""
	}
	if lang, ok := h.Languages.Find(c.Value); ok {
		return lang.Tag
	}
	return ""
}

// sharedLanguage is the pannier.language prop: the interface language's
// tag, direction and format locale.
func (h *Handlers) sharedLanguage(r *web.Request) map[string]any {
	lang := h.language(r)
	return map[string]any{"tag": lang.Tag, "dir": lang.Dir, "format": FormatLocale(lang, r.Header.Get("Accept-Language"))}
}

// languageOptions is what a page with a language picker needs: every
// offered language with its name in itself and its direction.
func (h *Handlers) languageOptions() []map[string]any {
	out := make([]map[string]any, 0, len(h.Languages.Available()))
	for _, lang := range h.Languages.Available() {
		out = append(out, map[string]any{"tag": lang.Tag, "name": lang.Name, "dir": lang.Dir})
	}
	return out
}

// rootLanguage is what the root view writes: <html lang dir> and a
// preload of the catalogue, so app.js finds it fetched or on its way and
// draws nothing in English first.
type rootLanguage struct {
	Tag, Dir string
	// Catalogue is the catalogue's URL, empty for English.
	Catalogue string
}

// catalogueURL is where the browser fetches tag's catalogue: from the
// embedded build with its hash, or from the Vite dev server.
func (h *Handlers) catalogueURL(tag string) string {
	if tag == English.Tag {
		return ""
	}
	if h.DevURL != "" {
		return strings.TrimSuffix(h.DevURL, "/") + "/vendor/" + brand.Slug + "/locales/" + tag + ".json"
	}
	id, ok := h.Languages.ids[tag]
	if !ok {
		return ""
	}
	return "/vendor/" + brand.Slug + "/locales/" + tag + ".json?id=" + id
}

// languageView gives the root view the request's language. It runs inside
// the admin's Inertia middleware, so error pages get it too.
type languageView struct{ h *Handlers }

func (m languageView) Handle(r *web.Request, next web.Next) *web.Response {
	lang := m.h.language(r)
	inertia.ViewData(r, "language", rootLanguage{Tag: lang.Tag, Dir: lang.Dir, Catalogue: m.h.catalogueURL(lang.Tag)})
	// Code that runs for this person, such as a hook, finds their language
	// with pannier.Language(ctx) (ADR 0036, section 4a).
	return next(r.WithContext(i18n.WithLanguage(r.Context(), lang.Tag)))
}

// checkLanguage refuses a language the admin does not offer; "" is
// "Automatic".
func (h *Handlers) checkLanguage(tag string) (string, error) {
	if tag == "" {
		return "", nil
	}
	if lang, ok := h.Languages.Find(tag); ok {
		return lang.Tag, nil
	}
	tags := make([]string, 0, len(h.Languages.Available()))
	for _, lang := range h.Languages.Available() {
		tags = append(tags, lang.Tag)
	}
	var errs i18n.Problems
	errs.Add("language", i18n.M("server.language.unknown", "language", tag, "languages", strings.Join(tags, ", ")))
	return "", store.NewInvalidError(errs)
}

type languageInput struct {
	Language string `json:"language"`
}

// chooseLanguage keeps the language picked on the sign-in or setup page in
// a cookie, and loads the page again in full, so the catalogue, <html
// lang> and everything else change together.
func (h *Handlers) chooseLanguage(r *web.Request) *web.Response {
	in, err := jsonbody.Decode[languageInput](r)
	if err != nil {
		return web.Abort(http.StatusBadRequest)
	}
	tag, err := h.checkLanguage(in.Language)
	if err != nil {
		return h.fail(r, err)
	}
	res := inertia.Location(h.back(r, h.Path+"/login"))
	if tag == "" {
		return res.WithoutCookie(LanguageCookie)
	}
	c := cookie.New(LanguageCookie, tag, languageCookieLifetime)
	c.SameSite = http.SameSiteLaxMode
	return res.WithCookie(c)
}

// updateLanguage saves the signed-in user's language from the Account
// page, and loads the page again in full in it.
func (h *Handlers) updateLanguage(r *web.Request) *web.Response {
	in, err := jsonbody.Decode[languageInput](r)
	if err != nil {
		return web.Abort(http.StatusBadRequest)
	}
	tag, err := h.checkLanguage(in.Language)
	if err != nil {
		return h.fail(r, err)
	}
	u := accounts.Current(r)
	if _, err := accounts.UpdateUser(r, principal(r), u.ID, accounts.UserChanges{
		Name: u.Name, Email: u.Email, Role: access.Role(u.Role), Language: &tag,
	}); err != nil {
		return h.fail(r, err)
	}
	return inertia.Location(h.Path + "/account")
}

// keepChosenLanguage saves the language picked on the sign-in page as the
// preference of a user who has none yet: it was an explicit choice. It
// returns the language the user sees now.
func (h *Handlers) keepChosenLanguage(r *web.Request, u accounts.User) (Language, error) {
	if tag := h.languageCookie(r); tag != "" && u.Language == nil {
		var err error
		if u, err = accounts.UpdateUser(r, u.Principal(), u.ID, accounts.UserChanges{
			Name: u.Name, Email: u.Email, Role: access.Role(u.Role), Language: &tag,
		}); err != nil {
			return Language{}, err
		}
	}
	return h.userLanguage(r, &u), nil
}

// back is the admin page a request came from (its Referer, on this
// host), else fallback.
func (h *Handlers) back(r *web.Request, fallback string) string {
	ref, err := url.Parse(r.Header.Get("Referer"))
	if err != nil || (ref.Host != "" && ref.Host != r.Host) || (ref.Path != h.Path && !strings.HasPrefix(ref.Path, h.Path+"/")) {
		return fallback
	}
	if ref.RawQuery != "" {
		return ref.Path + "?" + ref.RawQuery
	}
	return ref.Path
}

// Default is the language of someone whose choice and browser say
// nothing: Config.AdminLanguage when it is offered, else English.
func (l *Languages) Default() Language { return l.fallback }

// contentLanguage returns the tag of the registry's language that best
// fits a content locale's code, offered in the admin or not (a Greek page
// of a site whose admin is in English only is still Greek), or "" when
// none fits.
func (l *Languages) contentLanguage(code string) string {
	want, err := language.Parse(code)
	if err != nil {
		return ""
	}
	tags := make([]language.Tag, len(l.registry))
	for i, lang := range l.registry {
		tags[i] = language.Make(lang.Tag)
	}
	_, i, confidence := language.NewMatcher(tags).Match(want)
	if confidence == language.No || i < 0 || i >= len(l.registry) {
		return ""
	}
	return l.registry[i].Tag
}

// CopyTitle returns a duplicate's titles (store.DuplicateOptions): a
// localized title in the language of its content locale, so a Greek title
// gets the Greek word, and one that is not localized in tag, the language
// of the person duplicating. A language without a translation writes
// English.
func (l *Languages) CopyTitle(tag string) func(locale, title string) string {
	return func(locale, title string) string {
		in := tag
		if locale != "" {
			if t := l.contentLanguage(locale); t != "" {
				in = t
			} else {
				in = English.Tag
			}
		}
		return l.Render(in, i18n.M("server.document.copyTitle", "title", title))
	}
}

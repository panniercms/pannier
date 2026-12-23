package adminui

import (
	"encoding/json"
	"errors"
	"io/fs"
	"strings"

	"go.laravel.com/validation"
	"go.laravel.com/web"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/i18n"
	"github.com/panniercms/pannier/internal/accounts"
	"github.com/panniercms/pannier/internal/store"
)

// Text from Go in the person's language (ADR 0036, phase 2).
//
// Go code that tells an editor something builds an i18n.Message: a key
// and parameters. The admin writes it here, in the request's interface
// language, just before it becomes a flash, a validation error, a refusal
// or an error page. The words come from the catalogues the browser uses
// (locales/<tag>.json in the embedded build, whose server.* keys
// translate the English table of package i18n); a key a catalogue lacks
// falls back to English. Nothing translated is ever stored: the audit log
// and versions keep codes and data, and the REST API answers in English.

// catalogue is one language's server.* messages.
type catalogue map[string]i18n.Forms

// serverPrefix starts the keys of the messages Go writes.
const serverPrefix = "server."

// catalogueOf reads and keeps tag's catalogue from the embedded build, or
// returns nil for English and for a language without one (the admin was
// not built, as in some tests: everything is English then).
func (l *Languages) catalogueOf(tag string) catalogue {
	if tag == English.Tag || l.assets == nil {
		return nil
	}
	if c, ok := l.catalogues.Load(tag); ok {
		return c.(catalogue)
	}
	c := readCatalogue(l.assets, tag)
	actual, _ := l.catalogues.LoadOrStore(tag, c)
	return actual.(catalogue)
}

// readCatalogue parses the server.* messages of locales/<tag>.json. A
// message is a string, or an object of plural forms.
func readCatalogue(assets fs.FS, tag string) catalogue {
	out := catalogue{}
	data, err := fs.ReadFile(assets, "locales/"+tag+".json")
	if err != nil {
		return out
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return out
	}
	for key, value := range raw {
		if !strings.HasPrefix(key, serverPrefix) {
			continue
		}
		var text string
		if err := json.Unmarshal(value, &text); err == nil {
			out[key] = i18n.Forms{"other": text}
			continue
		}
		var forms map[string]string
		if err := json.Unmarshal(value, &forms); err == nil && forms["other"] != "" {
			out[key] = forms
		}
	}
	return out
}

// Render writes m in the language tag, with the labels it names
// (labels.go) in that language too, and its dates as the language's own
// locale writes them.
func (l *Languages) Render(tag string, m i18n.Message) string {
	return l.RenderIn(tag, tag, m)
}

// RenderIn is Render with the dates written in the format locale
// (FormatLocale), as the admin writes them for the reader.
func (l *Languages) RenderIn(tag, format string, m i18n.Message) string {
	dates := messageDates(format)
	c := l.catalogueOf(tag)
	if c == nil {
		return i18n.RenderFormatted(m, nil, nil, l.labelsIn(tag), dates)
	}
	lookup := func(key string) (i18n.Forms, bool) {
		forms, ok := c[key]
		return forms, ok
	}
	return i18n.RenderFormatted(m, lookup, i18n.PluralRule(tag), l.labelsIn(tag), dates)
}

// --- In handlers --------------------------------------------------------------

// text writes m in the request's interface language.
// UserText writes m in u's interface language, for what Pannier shows a
// signed-in editor outside the admin, such as the edit bar on the site.
func (h *Handlers) UserText(r *web.Request, u *accounts.User, m i18n.Message) string {
	return h.Languages.Render(h.userLanguage(r, u).Tag, m)
}

// UserLanguage returns u's interface language tag, for <… lang>.
func (h *Handlers) UserLanguage(r *web.Request, u *accounts.User) string {
	return h.userLanguage(r, u).Tag
}

func (h *Handlers) text(r *web.Request, m i18n.Message) string {
	lang := h.language(r)
	return h.Languages.RenderIn(lang.Tag, FormatLocale(lang, r.Header.Get("Accept-Language")), m)
}

// flash tells the editor about a change on the next page, in their
// language.
func (h *Handlers) flash(r *web.Request, m i18n.Message) {
	r.Session().Flash("pannier.status", h.text(r, m))
}

// flashError tells the editor on the next page why something was not
// done. text is already in their language: from h.text or h.refusal.
func (h *Handlers) flashError(r *web.Request, text string) {
	r.Session().Flash("pannier.error", text)
}

// reason is why a permission check decided as it did, in the editor's
// language; a reason a developer wrote (a hook's refusal) as written.
func (h *Handlers) reason(r *web.Request, d access.Decision) string {
	if d.Text.IsZero() {
		return d.Reason
	}
	return h.text(r, d.Text)
}

// conflictText is a conflict's message in the editor's language, or as a
// developer wrote it.
func (h *Handlers) conflictText(r *web.Request, c *store.ConflictError) string {
	if c.Text.IsZero() {
		return c.Message
	}
	return h.text(r, c.Text)
}

// fieldErrors are an InvalidError's messages by field, in the editor's
// language. Errors a developer wrote (a hook's store.Invalid) carry no
// problems and are shown as written.
func (h *Handlers) fieldErrors(r *web.Request, invalid *store.InvalidError) validation.Errors {
	if invalid.Problems == nil {
		return invalid.Errors
	}
	var out validation.Errors
	for _, p := range invalid.Problems {
		out.Add(p.Field, h.text(r, p.Message))
	}
	return out
}

// --- Laravel Go's rules on Pannier's own forms -----------------------------------

// formKey is how a rule on one of Pannier's forms (sign-in, setup) names
// its message: "@" and a key of the English table, then "|name=value" for
// each parameter, such as "@server.form.nameMax|count=:max". Laravel Go
// keeps only the message string of a failed rule; it fills in ":max" and
// leaves the rest alone, so the key reaches failForm, which writes the
// message in the person's language. It is never seen outside this package.
func formKey(key string, params ...string) string {
	out := "@" + key
	for _, p := range params {
		out += "|" + p
	}
	return out
}

// formMessage turns a message written by formKey back into a Message.
func formMessage(text string) (i18n.Message, bool) {
	if !strings.HasPrefix(text, "@") {
		return i18n.Message{}, false
	}
	parts := strings.Split(text[1:], "|")
	if !i18n.Has(parts[0]) {
		return i18n.Message{}, false
	}
	var pairs []any
	for _, p := range parts[1:] {
		name, value, _ := strings.Cut(p, "=")
		if n, ok := countOf(value); ok {
			pairs = append(pairs, name, n)
		} else {
			pairs = append(pairs, name, value)
		}
	}
	return i18n.M(parts[0], pairs...), true
}

// countOf reads a whole number written by Laravel Go into a placeholder.
func countOf(s string) (int64, bool) {
	if s == "" {
		return 0, false
	}
	var n int64
	for _, c := range s {
		if c < '0' || c > '9' {
			return 0, false
		}
		n = n*10 + int64(c-'0')
	}
	return n, true
}

// failForm answers a form Laravel Go validated (r.Validate) with its
// errors in the person's language. Other errors fail as they are.
func (h *Handlers) failForm(r *web.Request, err error) *web.Response {
	var input *web.InputError
	if !errors.As(err, &input) {
		return web.Fail(err)
	}
	var out validation.Errors
	for _, field := range input.Fields {
		for _, text := range field.Messages {
			if m, ok := formMessage(text); ok {
				text = h.text(r, m)
			}
			out.Add(field.Field, text)
		}
	}
	return web.Fail(&web.InputError{Fields: out, Bag: input.Bag})
}

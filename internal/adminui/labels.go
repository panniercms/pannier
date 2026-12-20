package adminui

import (
	"strings"

	"go.laravel.com/web"

	"github.com/panniercms/pannier/i18n"
	"github.com/panniercms/pannier/internal/labels"
	"github.com/panniercms/pannier/schema"
)

// Labels a developer writes, in the person's language (ADR 0036, section
// 4a). The schema names each label with a key (schema.Collection.Labels);
// the application's translation files (Config.AdminTranslations) give it
// in other languages. The admin resolves labels here, in Go, before it
// shares them, so the sidebar, the table, the editor, the filters, the
// command palette and Go's own messages ("Το πεδίο Τίτλος …") agree. A
// label a file lacks is shown as written; Pannier's own fields (the search
// engine fields) are translated from the admin's catalogue.

// UseTranslations gives the admin the application's translations of its
// labels; nil has none.
func (l *Languages) UseTranslations(t *labels.Translations) {
	l.translations = t
}

// Translations returns the application's translations of its labels, or
// nil.
func (l *Languages) Translations() *labels.Translations { return l.translations }

// Label writes a label in the language tag.
func (l *Languages) Label(tag string, lb i18n.Label) string {
	if text, ok := l.labelText(tag, lb); ok {
		return text
	}
	return lb.String()
}

// labelText finds a label's text in the language tag: in the
// application's file, then, for a label of Pannier's own, in the admin's
// catalogue. False means the English as written.
func (l *Languages) labelText(tag string, lb i18n.Label) (string, bool) {
	if text, ok := l.translations.Text(tag, lb.Key); ok {
		if lb.Lower && tag == English.Tag {
			text = strings.ToLower(text)
		}
		return text, true
	}
	if lb.Builtin != "" {
		if c := l.catalogueOf(tag); c != nil {
			if forms, ok := c[lb.Builtin]; ok && forms["other"] != "" {
				return forms["other"], true
			}
		}
	}
	return "", false
}

// labelsIn is the i18n.Labels of the language tag, for rendering messages
// that name labels.
func (l *Languages) labelsIn(tag string) i18n.Labels {
	return func(lb i18n.Label) (string, bool) { return l.labelText(tag, lb) }
}

// labeller writes the labels of one request, in its language.
type labeller struct {
	langs *Languages
	tag   string
	// format is the locale dates and numbers are written in (FormatLocale).
	format string
}

// labels returns the request's labeller.
func (h *Handlers) labels(r *web.Request) labeller {
	lang := h.language(r)
	return labeller{langs: h.Languages, tag: lang.Tag, format: FormatLocale(lang, r.Header.Get("Accept-Language"))}
}

// text writes lb; the zero Label is "".
func (lb labeller) text(l i18n.Label) string {
	if l.Text == "" {
		return ""
	}
	return lb.langs.Label(lb.tag, l)
}

// message writes m in this language.
func (lb labeller) message(m i18n.Message) string {
	return lb.langs.RenderIn(lb.tag, cmpOr(lb.format, lb.tag), m)
}

// plural is the collection's label ("Άρθρα").
func (lb labeller) plural(c *schema.Collection) string { return lb.text(c.PluralLabel()) }

// singular is what one record of c is called ("Άρθρο"); a single
// collection's record goes by the collection's label.
func (lb labeller) singular(c *schema.Collection) string { return lb.text(c.SingularLabel()) }

// addLabel is the text of f's add button when this language has its own
// (a translation of "<field>.add"), or "" so the admin builds it from the
// field's label.
func (lb labeller) addLabel(c *schema.Collection, f *schema.Field) string {
	if text, ok := lb.langs.labelText(lb.tag, c.FieldAddLabel(f)); ok {
		return text
	}
	return ""
}

// options returns the labels of a select field's options that have one in
// this language, by value, or nil when none has: the admin then shows the
// values themselves. The value stored and sent never changes.
func (lb labeller) options(c *schema.Collection, f *schema.Field) map[string]string {
	var out map[string]string
	for _, o := range f.Options {
		if text, ok := lb.langs.labelText(lb.tag, c.OptionLabel(f, o)); ok {
			if out == nil {
				out = map[string]string{}
			}
			out[o] = text
		}
	}
	return out
}

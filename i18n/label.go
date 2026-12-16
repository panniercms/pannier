package i18n

import (
	"context"
	"strings"
)

// Label is a parameter that names something a developer labelled in Go: a
// collection, one of its records, a field, a block type (ADR 0036,
// section 4a). English writes the label as the developer wrote it; the
// admin writes it in the person's language from the application's
// translation files (pannier.Config.AdminTranslations), and falls back to
// the English when a file has no text for it.
type Label struct {
	// Key names the label in the translation files: the collection's
	// name, then the field's path, then "singular", "help",
	// "section.<title>", "option.<value>" or nothing, such as
	// "articles.title" or "pages.sections.hero.heading". Empty for a label
	// that cannot be translated.
	Key string
	// Text is the label as written in Go.
	Text string
	// Builtin is the key of one of Pannier's own messages that translates a
	// label Pannier wrote itself (the search engine fields), used when the
	// translation files have no text for Key. Empty for a developer's
	// label.
	Builtin string
	// Lower writes the English in lower case, for a label inside a
	// sentence ("The title field …"). A translation is written as the
	// translator wrote it: they know their language's rules.
	Lower bool
}

// String writes l in English.
func (l Label) String() string {
	if l.Lower {
		return strings.ToLower(l.Text)
	}
	return l.Text
}

// InSentence returns l to be written inside a sentence.
func (l Label) InSentence() Label {
	l.Lower = true
	return l
}

// Labels writes a label in one language: its text and true, or false when
// the language has no text for it, so the English is used.
type Labels func(l Label) (string, bool)

// RenderWith is Render for a language that also translates labels.
func RenderWith(m Message, lookup Lookup, plural Plural, labels Labels) string {
	return render(m, lookup, plural, labels)
}

// resolveLabels returns params with each Label written by labels.
func resolveLabels(params map[string]any, labels Labels) map[string]any {
	if labels == nil {
		return params
	}
	var out map[string]any
	for name, value := range params {
		l, ok := value.(Label)
		if !ok {
			continue
		}
		if out == nil {
			out = make(map[string]any, len(params))
			for k, v := range params {
				out[k] = v
			}
		}
		if text, found := labels(l); found {
			out[name] = text
		} else {
			out[name] = l.String()
		}
	}
	if out == nil {
		return params
	}
	return out
}

// --- The language of a request ------------------------------------------------

type languageKey struct{}

// WithLanguage returns a context that carries a person's interface
// language, a BCP 47 tag such as "el". The admin sets it on every request,
// so code that runs for that person (a hook) may answer in their language.
func WithLanguage(ctx context.Context, tag string) context.Context {
	return context.WithValue(ctx, languageKey{}, tag)
}

// LanguageOf returns the interface language WithLanguage put in ctx, or
// "en" when there is none: a REST API request, a job, a command.
func LanguageOf(ctx context.Context) string {
	if ctx != nil {
		if tag, ok := ctx.Value(languageKey{}).(string); ok && tag != "" {
			return tag
		}
	}
	return "en"
}

// Package i18n gives the text Pannier's Go code writes for people a key and
// parameters as well as English (ADR 0036, section 4).
//
// Code that tells an editor something (a validation message, a refusal, a
// conflict) builds a Message: a key such as "server.validation.required"
// and its parameters. English(m) writes it in English, for the REST API,
// the logs and anyone who reads the error's text. The admin
// (internal/adminui) writes the same Message in the person's interface
// language, from the catalogues the browser uses, just before it shows it.
//
// The English of every message is in one table (messages.go). It is the
// one source of the admin's server.* messages: `make update-golden` writes
// admin/src/locales/server.ts from it, and translators translate those
// keys in admin/src/locales/<tag>.ts like any other.
//
// The package imports nothing but the standard library, so the core
// packages (schema, store, access) may use it.
package i18n

import (
	"encoding/json"
	"fmt"
	"iter"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// Message is a sentence for a person, by key, with the values of its
// {name} placeholders. A parameter that is itself a Message is written in
// the same language; any other value is written as it is (names, titles,
// numbers). The count parameter picks the plural form.
//
// The zero Message is no message: a refusal written by a developer has
// none, and is shown as written.
type Message struct {
	Key    string
	Params map[string]any
}

// M returns the message key with params given as name, value pairs:
//
//	i18n.M("server.document.saved", "document", "Article")
func M(key string, pairs ...any) Message {
	m := Message{Key: key}
	if len(pairs) > 0 {
		m.Params = make(map[string]any, len(pairs)/2)
		for i := 0; i+1 < len(pairs); i += 2 {
			name, ok := pairs[i].(string)
			if !ok {
				panic(fmt.Sprintf("i18n.M(%q): parameter %d is not a name", key, i))
			}
			m.Params[name] = pairs[i+1]
		}
	}
	return m
}

// IsZero reports whether m is no message.
func (m Message) IsZero() bool { return m.Key == "" }

// String writes m in English.
func (m Message) String() string { return English(m) }

// Forms are the text of a message in one language: "other", and for a
// message that depends on a number the other plural categories of
// Intl.PluralRules ("zero", "one", "two", "few", "many").
type Forms map[string]string

// Plural says which plural category a count falls in, in one language.
type Plural func(n int64) string

// Lookup returns a language's text for a key, or false when the language
// has none, so English is used.
type Lookup func(key string) (Forms, bool)

// EnglishPlural is English's plural rule: "one" for 1, "other" otherwise.
func EnglishPlural(n int64) string {
	if n == 1 {
		return "one"
	}
	return "other"
}

// English writes m in English, from the table in messages.go. A key the
// table lacks is written as the key itself, as the admin's t() does.
func English(m Message) string {
	return Render(m, nil, nil)
}

// Render writes m with a language's lookup and plural rule. A key the
// language has no text for falls back to English, and so does a plural
// form it lacks. Nil lookup and plural write English.
func Render(m Message, lookup Lookup, plural Plural) string {
	return render(m, lookup, plural, writers{})
}

// writers write the parameters a language writes its own way: labels
// and dates. The zero writers write them in English, as given.
type writers struct {
	labels Labels
	dates  Dates
}

func render(m Message, lookup Lookup, plural Plural, w writers) string {
	if m.IsZero() {
		return ""
	}
	forms, ok := Forms(nil), false
	if lookup != nil {
		forms, ok = lookup(m.Key)
	}
	pick := plural
	if !ok || plural == nil {
		forms, ok = english[m.Key]
		pick = EnglishPlural
	}
	if !ok {
		return m.Key
	}
	text := forms["other"]
	if n, isCount := Count(m.Params["count"]); isCount && len(forms) > 1 {
		if form, found := forms[pick(n)]; found {
			text = form
		}
	}
	return Fill(text, resolveParams(m.Params, w), func(nested Message) string { return render(nested, lookup, plural, w) })
}

var placeholder = regexp.MustCompile(`\{(\w+)\}`)

// Fill replaces each {name} in text with its parameter: a Message by
// render, anything else as it is. An unknown {name} stays.
func Fill(text string, params map[string]any, render func(Message) string) string {
	if len(params) == 0 {
		return text
	}
	return placeholder.ReplaceAllStringFunc(text, func(whole string) string {
		value, ok := params[whole[1:len(whole)-1]]
		if !ok {
			return whole
		}
		switch v := value.(type) {
		case Message:
			return render(v)
		case Sentences:
			out := make([]string, 0, len(v))
			for _, m := range v {
				out = append(out, render(m))
			}
			return strings.Join(out, " ")
		case string:
			return v
		case fmt.Stringer:
			return v.String()
		}
		if n, ok := Count(value); ok {
			return strconv.FormatInt(n, 10)
		}
		return fmt.Sprint(value)
	})
}

// Count returns v as a whole number, when it is one.
func Count(v any) (int64, bool) {
	switch n := v.(type) {
	case int:
		return int64(n), true
	case int64:
		return n, true
	case int32:
		return int64(n), true
	case uint:
		return int64(n), true
	case float64:
		if n == float64(int64(n)) {
			return int64(n), true
		}
	}
	return 0, false
}

// Has reports whether the English table has key.
func Has(key string) bool {
	_, ok := english[key]
	return ok
}

// Keys lists every key of the English table, sorted.
func Keys() []string {
	return slices.Sorted(maps.Keys(english))
}

// Text returns the English forms of key.
func Text(key string) (Forms, bool) {
	forms, ok := english[key]
	return maps.Clone(forms), ok
}

// FieldMessage is a problem with one field of a form, as validation
// reports it: the field's path ("title", "sections.0.heading") and the
// message.
type FieldMessage struct {
	Field   string
	Message Message
}

// Problems lists the problems with a form's fields in the order they were
// found. It is Laravel Go's validation.Errors with messages that can be
// translated; the store turns it into both.
type Problems []FieldMessage

// Add adds a problem with field.
func (p *Problems) Add(field string, m Message) {
	*p = append(*p, FieldMessage{Field: field, Message: m})
}

// Messages returns the English messages of field, or nil when it has none.
func (p Problems) Messages(field string) []string {
	var out []string
	for _, fm := range p {
		if fm.Field == field {
			out = append(out, English(fm.Message))
		}
	}
	return out
}

// All yields each field with its English messages, in the order the
// fields were first found, as validation.Errors.All does.
func (p Problems) All() iter.Seq2[string, []string] {
	return func(yield func(string, []string) bool) {
		seen := map[string]bool{}
		for _, fm := range p {
			if seen[fm.Field] {
				continue
			}
			seen[fm.Field] = true
			if !yield(fm.Field, p.Messages(fm.Field)) {
				return
			}
		}
	}
}

// Sentences is a parameter that holds several whole sentences, written one
// after another with a space between them, each in the message's language:
// the problems that kept a record from being published, for example.
type Sentences []Message

// Stored messages (ADR 0042): a message kept in the database, such as why
// a schedule failed or the parameters of a notification, is written as
// {"key": …, "params": {…}}. A parameter that is a message is written the
// same way, and Sentences as a list of them, so Decode gives back what
// Encode was given and the text is rendered in each reader's language when
// shown.

type storedMessage struct {
	Key    string         `json:"key"`
	Params map[string]any `json:"params,omitempty"`
}

// Encode writes m as JSON for storage.
func Encode(m Message) ([]byte, error) {
	return json.Marshal(stored(m))
}

func stored(m Message) storedMessage {
	out := storedMessage{Key: m.Key}
	if len(m.Params) > 0 {
		out.Params = make(map[string]any, len(m.Params))
		for name, value := range m.Params {
			out.Params[name] = storedParam(value)
		}
	}
	return out
}

func storedParam(value any) any {
	switch v := value.(type) {
	case Label:
		return map[string]any{"label": storedLabel(v)}
	case Message:
		return stored(v)
	case Sentences:
		list := make([]storedMessage, 0, len(v))
		for _, m := range v {
			list = append(list, stored(m))
		}
		return list
	case fmt.Stringer:
		return v.String()
	}
	return value
}

// Decode reads a message Encode wrote. Numbers come back as float64,
// which Count and Fill accept as whole numbers.
func Decode(data []byte) (Message, error) {
	var raw any
	if err := json.Unmarshal(data, &raw); err != nil {
		return Message{}, err
	}
	m, ok := messageOf(raw)
	if !ok {
		return Message{}, fmt.Errorf("i18n: %.40q is not a stored message", data)
	}
	return m, nil
}

// MessageOf turns a value decoded from a stored message's JSON (a map with
// "key" and "params") back into a Message.
func MessageOf(v any) (Message, bool) { return messageOf(v) }

func messageOf(v any) (Message, bool) {
	obj, ok := v.(map[string]any)
	if !ok {
		return Message{}, false
	}
	key, ok := obj["key"].(string)
	if !ok || key == "" {
		return Message{}, false
	}
	m := Message{Key: key}
	if params, ok := obj["params"].(map[string]any); ok && len(params) > 0 {
		m.Params = make(map[string]any, len(params))
		for name, value := range params {
			m.Params[name] = paramOf(value)
		}
	}
	return m, true
}

func paramOf(v any) any {
	switch x := v.(type) {
	case map[string]any:
		if l, ok := labelOf(x); ok {
			return l
		}
		if m, ok := messageOf(x); ok {
			return m
		}
	case []any:
		list := make(Sentences, 0, len(x))
		for _, item := range x {
			m, ok := messageOf(item)
			if !ok {
				return v
			}
			list = append(list, m)
		}
		return list
	}
	return v
}

// A Label is stored as {"label": {"key": …, "text": …, "builtin": …,
// "lower": true}}, so a stored message names the label and is written in
// each reader's language.

type storedLabelValue struct {
	Key     string `json:"key,omitempty"`
	Text    string `json:"text"`
	Builtin string `json:"builtin,omitempty"`
	Lower   bool   `json:"lower,omitempty"`
}

func storedLabel(l Label) storedLabelValue {
	return storedLabelValue(l)
}

func labelOf(obj map[string]any) (Label, bool) {
	raw, ok := obj["label"].(map[string]any)
	if !ok || len(obj) != 1 {
		return Label{}, false
	}
	text, ok := raw["text"].(string)
	if !ok {
		return Label{}, false
	}
	l := Label{Text: text}
	l.Key, _ = raw["key"].(string)
	l.Builtin, _ = raw["builtin"].(string)
	l.Lower, _ = raw["lower"].(bool)
	return l, true
}

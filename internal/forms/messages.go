package forms

import (
	"fmt"
	"maps"
	"strings"

	"github.com/panniercms/pannier/i18n"
)

// The messages a visitor sees (ADR 0034, section 9) are not the admin's
// strings, which are for editors: Pannier ships them here, per locale,
// English first, and an application adds or overrides a locale with
// forms.Config.Messages. A message is a whole sentence with {name}
// placeholders; one that depends on a number has a form per plural
// category of its language (Intl.PluralRules: "one", "few", "many",
// "other"), under the key with ".one", ".few" and so on added. A field's
// own error_message replaces the default for that field.

// The keys of the visitor messages.
const (
	MsgRequired        = "required"
	MsgChoose          = "choose"
	MsgTick            = "tick"
	MsgConsent         = "consent"
	MsgEmail           = "email"
	MsgMax             = "max" // plural, {count}
	MsgNumber          = "number"
	MsgWhole           = "whole"
	MsgDecimals        = "decimals" // plural, {count}
	MsgAtLeast         = "atLeast"  // {min}
	MsgAtMost          = "atMost"   // {max}
	MsgDate            = "date"
	MsgDateFrom        = "dateFrom" // {date}
	MsgDateUntil       = "dateUntil"
	MsgNotInPast       = "notInPast"
	MsgInvalid         = "invalid"
	MsgUnknown         = "unknown" // {field}
	MsgMore            = "more"    // plural, {message} {count}
	MsgClosed          = "closed"
	MsgTooMany         = "tooMany" // plural, {count} minutes
	MsgOrigin          = "origin"
	MsgSend            = "send"
	MsgRequiredMark    = "requiredMark"
	MsgProblem         = "problem"
	MsgProblemCount    = "problemCount" // plural, {count}
	MsgThanks          = "thanks"
	MsgSelectPrompt    = "selectPrompt"
	MsgSubmitted       = "submitted"
	MsgHoneypotLabel   = "honeypotLabel"
	MsgCharactersLimit = "charactersLimit" // plural, {count}
	MsgSummaryItem     = "summaryItem"     // {field} {message}
	// The captcha (ADR 0034, section 4).
	MsgCaptchaLabel       = "captchaLabel"
	MsgCaptchaMissing     = "captchaMissing"
	MsgCaptchaFailed      = "captchaFailed"
	MsgCaptchaUnavailable = "captchaUnavailable"
	MsgCaptchaScript      = "captchaScript"
	MsgCaptchaInvisible   = "captchaInvisible"
	// Files (ADR 0034, phase 4).
	MsgFileRequired = "fileRequired"
	MsgFileType     = "fileType" // {types}
	MsgFileName     = "fileName" // {ext} {type}
	MsgFileRefused  = "fileRefused"
	MsgFileSize     = "fileSize"   // {size}
	MsgFileCount    = "fileCount"  // plural, {count}
	MsgFilesTotal   = "filesTotal" // {size}
	MsgFileBudget   = "fileBudget"
	MsgFileAgain    = "fileAgain"
	MsgFileHelp     = "fileHelp"     // {types} {size}
	MsgFileHelpMany = "fileHelpMany" // plural, {count} {types} {size}
)

// Messages holds visitor messages by locale code and key.
type Messages map[string]map[string]string

// DefaultMessages are the messages Pannier ships, one file per language: the
// admin's languages (admin/src/locales/languages.ts). European Portuguese
// is under "pt", so a site in pt-PT or pt-BR finds it before English.
// More languages are welcome as contributions.
var DefaultMessages = Messages{
	"en": messagesEN,
	"de": messagesDE,
	"fr": messagesFR,
	"it": messagesIT,
	"es": messagesES,
	"pl": messagesPL,
	"ro": messagesRO,
	"nl": messagesNL,
	"ru": messagesRU,
	"uk": messagesUK,
	"el": messagesEL,
	"pt": messagesPT,
	"hu": messagesHU,
	"cs": messagesCS,
}

// With returns the default messages with an application's messages over
// them, key by key.
func (m Messages) With(more Messages) Messages {
	out := Messages{}
	for code, msgs := range m {
		out[code] = maps.Clone(msgs)
	}
	for code, msgs := range more {
		if out[code] == nil {
			out[code] = map[string]string{}
		}
		maps.Copy(out[code], msgs)
	}
	return out
}

// Text returns the message key in the first locale of chain that has it,
// then English, with params ({name} → value) filled in. A count parameter
// picks the form of the locale's plural category (i18n.PluralRule): the
// exact category, then ".other", then the bare key.
func (m Messages) Text(chain []string, key string, params ...any) string {
	values := map[string]string{}
	var count int64
	counted := false
	for i := 0; i+1 < len(params); i += 2 {
		name := fmt.Sprint(params[i])
		values[name] = fmt.Sprint(params[i+1])
		if name == "count" {
			if n, ok := toInt(params[i+1]); ok {
				count, counted = int64(n), true
			}
		}
	}
	for _, code := range append(locales(chain), "en") {
		msgs := m[code]
		if msgs == nil {
			continue
		}
		keys := []string{key}
		if counted {
			keys = []string{key + "." + i18n.PluralRule(code)(count), key + ".other", key}
		}
		for _, k := range keys {
			if text, ok := msgs[k]; ok {
				return fill(text, values)
			}
		}
	}
	return key
}

// locales widens a chain with each code's language, so de-AT falls back to
// de before the next locale.
func locales(chain []string) []string {
	var out []string
	for _, code := range chain {
		out = append(out, code)
		if base, _, ok := strings.Cut(code, "-"); ok {
			out = append(out, base)
		}
	}
	return out
}

func fill(text string, values map[string]string) string {
	var b strings.Builder
	for {
		open := strings.IndexByte(text, '{')
		if open < 0 {
			break
		}
		end := strings.IndexByte(text[open:], '}')
		if end < 0 {
			break
		}
		name := text[open+1 : open+end]
		b.WriteString(text[:open])
		if v, ok := values[name]; ok {
			b.WriteString(v)
		} else {
			b.WriteString(text[open : open+end+1])
		}
		text = text[open+end+1:]
	}
	b.WriteString(text)
	return b.String()
}

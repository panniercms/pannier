package forms

import (
	"fmt"
	"net/mail"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/panniercms/pannier/i18n"
	"github.com/panniercms/pannier/schema"
)

// The checks on a form itself (ADR 0034, section 2), which a built-in
// BeforeWrite hook runs so the admin shows each under its input. They are
// editors' messages (package i18n), keyed by the input's path, such as
// fields.2.name.

var namePattern = regexp.MustCompile(`^[a-z][a-z0-9_]{0,62}$`)

// CheckForm checks a form's values as a write would store them, in one
// locale. With publish, it also asks for what a live form needs: a page or
// an address to redirect to. maxFileSize is the largest file a file field
// may take (forms.Config.MaxFileSize); 0 is DefaultMaxFileSize.
func CheckForm(values map[string]any, publish bool, maxFileSize ...int64) i18n.Problems {
	var errs i18n.Problems
	fields := items(values[FieldFields])
	if len(fields) > MaxFields {
		errs.Add(FieldFields, i18n.M("server.forms.tooManyFields", "count", MaxFields))
	}
	maxFile := int64(DefaultMaxFileSize)
	if len(maxFileSize) > 0 && maxFileSize[0] > 0 {
		maxFile = maxFileSize[0]
	}
	files := 0
	seen := map[string]int{}
	for i, item := range fields {
		at := func(sub string) string { return fmt.Sprintf("%s.%d.%s", FieldFields, i, sub) }
		typ := TypeOf(item)
		if typ == TypeMessage {
			continue
		}
		name := str(item[SubName])
		switch {
		case name == "":
		case !namePattern.MatchString(name):
			errs.Add(at(SubName), i18n.M("server.forms.name"))
		default:
			if first, dup := seen[name]; dup {
				errs.Add(at(SubName), i18n.M("server.forms.nameTaken", "name", name, "position", first+1))
			} else {
				seen[name] = i
			}
		}
		switch typ {
		case TypeText:
			if n, ok := toInt(item[SubMaxLength]); ok && (n < 1 || n > MaxTextMax) {
				errs.Add(at(SubMaxLength), i18n.M("server.forms.maxLength", "max", MaxTextMax))
			}
		case TypeTextarea:
			if n, ok := toInt(item[SubMaxLength]); ok && (n < 1 || n > MaxTextareaMax) {
				errs.Add(at(SubMaxLength), i18n.M("server.forms.maxLength", "max", MaxTextareaMax))
			}
		case TypeNumber:
			if n, ok := toInt(item[SubDecimals]); ok && (n < 0 || n > MaxDecimals) {
				errs.Add(at(SubDecimals), i18n.M("server.forms.decimals", "max", MaxDecimals))
			}
			lo, okLo := floatOf(item[SubMin])
			hi, okHi := floatOf(item[SubMax])
			if okLo && okHi && lo > hi {
				errs.Add(at(SubMax), i18n.M("server.forms.minAboveMax"))
			}
		case TypeDate:
			lo, hi := str(item[SubMin]), str(item[SubMax])
			if lo != "" && hi != "" && lo > hi {
				errs.Add(at(SubMax), i18n.M("server.forms.minAboveMax"))
			}
		case TypeSelect:
			options := items(item[SubOptions])
			if len(options) > MaxOptions {
				errs.Add(at(SubOptions), i18n.M("server.forms.tooManyOptions", "count", MaxOptions))
			}
			values := map[string]bool{}
			for j, o := range options {
				v := str(o[SubValue])
				if v != "" && values[v] {
					errs.Add(fmt.Sprintf("%s.%d.%s", at(SubOptions), j, SubValue), i18n.M("server.forms.optionTaken", "value", v))
				}
				values[v] = true
			}
		case TypeConsent:
			// A consent is never ticked in advance: the block has no
			// default, and one sent anyway is refused.
			if b, ok := item[SubDefault].(bool); ok && b {
				errs.Add(at(SubDefault), i18n.M("server.forms.consentDefault"))
			}
		case TypeFile:
			if files++; files == MaxFileFields+1 {
				errs.Add(at(SubName), i18n.M("server.forms.tooManyFileFields", "count", MaxFileFields))
			}
			if v, present := item[SubAccept]; present && v != nil && len(acceptOf(v)) == 0 {
				errs.Add(at(SubAccept), i18n.M("server.forms.accept"))
			}
			if v, present := item[SubMaxSize]; present && v != nil {
				if n, ok := toInt(v); !ok || n < 1 || n > maxMegabytes(maxFile) {
					errs.Add(at(SubMaxSize), i18n.M("server.forms.maxSize", "max", maxMegabytes(maxFile)))
				}
			}
			if v, present := item[SubMaxFiles]; present && v != nil {
				if n, ok := toInt(v); !ok || n < 1 || n > MaxFilesPerField {
					errs.Add(at(SubMaxFiles), i18n.M("server.forms.maxFiles", "max", MaxFilesPerField))
				}
			}
			// A visitor chooses their own files: a file field has no
			// default, and one sent anyway is refused.
			if v, present := item[SubDefault]; present && v != nil && v != false && v != "" {
				errs.Add(at(SubDefault), i18n.M("server.forms.fileDefault"))
			}
		}
	}
	if str(values[FieldConfirmation]) == ConfirmRedirect {
		record := values[FieldRedirectRecord] != nil
		address := str(values[FieldRedirectURL]) != ""
		switch {
		case record && address:
			errs.Add(FieldRedirectURL, i18n.M("server.forms.redirectBoth"))
		case publish && !record && !address:
			errs.Add(FieldRedirectRecord, i18n.M("server.forms.redirectNone"))
		}
	}
	if v, present := values[FieldRetentionDays]; present && v != nil {
		if n, ok := toInt(v); !ok || n < MinRetention || n > MaxRetention {
			errs.Add(FieldRetentionDays, i18n.M("server.forms.retention", "min", MinRetention, "max", MaxRetention))
		}
	}
	if boolOr(values[FieldSendConfirmation], false) {
		// The confirmation goes to an email field of this form, never to
		// an address typed elsewhere (section 5).
		name := str(values[FieldConfirmationTo])
		found := false
		for _, item := range fields {
			if TypeOf(item) == TypeEmail && (name == "" || str(item[SubName]) == name) {
				found = true
				break
			}
		}
		switch {
		case found:
		case name == "":
			errs.Add(FieldSendConfirmation, i18n.M("server.forms.confirmationNoEmail"))
		default:
			errs.Add(FieldConfirmationTo, i18n.M("server.forms.confirmationField", "name", name))
		}
	}
	for i, rule := range items(values[FieldNotifications]) {
		at := fmt.Sprintf("%s.%d.%s", FieldNotifications, i, RuleTo)
		to := Addresses(str(rule[RuleTo]))
		if len(to) > MaxRecipients {
			errs.Add(at, i18n.M("server.forms.tooManyRecipients", "count", MaxRecipients))
			continue
		}
		for _, addr := range to {
			if a, err := mail.ParseAddress(addr); err != nil || a.Address != addr {
				errs.Add(at, i18n.M("server.forms.recipient", "address", addr))
				break
			}
		}
	}
	return errs
}

// Used is what a form's submissions answered: each field name with its
// block type, and the names each field item (by _key) had.
type Used struct {
	Types map[string]string
	Names map[string]string
}

// UsedBy reads what the published versions that have submissions asked,
// each a form record's fields, oldest first.
func UsedBy(versions ...[]map[string]any) Used {
	u := Used{Types: map[string]string{}, Names: map[string]string{}}
	for _, fields := range versions {
		for _, item := range fields {
			typ, name := TypeOf(item), str(item[SubName])
			if typ == TypeMessage || name == "" {
				continue
			}
			u.Types[name] = typ
			if key := str(item[schema.KeyField]); key != "" {
				u.Names[key] = name
			}
		}
	}
	return u
}

// CheckNames refuses, once a form has submissions, a field whose name
// changed (the same item, by _key, with a new name) and a name reused with
// another type, because a column of the submissions table must always mean
// one question (ADR 0034, section 3).
func CheckNames(values map[string]any, used Used) i18n.Problems {
	var errs i18n.Problems
	for i, item := range items(values[FieldFields]) {
		typ, name := TypeOf(item), str(item[SubName])
		if typ == TypeMessage || name == "" {
			continue
		}
		at := fmt.Sprintf("%s.%d.%s", FieldFields, i, SubName)
		if old, ok := used.Names[str(item[schema.KeyField])]; ok && old != name {
			errs.Add(at, i18n.M("server.forms.renamed", "name", old))
			continue
		}
		if old, ok := used.Types[name]; ok && old != typ {
			errs.Add(at, i18n.M("server.forms.retyped", "name", name))
		}
	}
	return errs
}

// Shape is what must match between a form's locales: a field's type, name
// and rules. Labels, help, placeholders, error messages, option labels and
// rich text may differ (ADR 0034, section 9).
func Shape(item map[string]any) string {
	typ := TypeOf(item)
	parts := []any{typ, str(item[SubName]), boolOr(item[SubRequired], false), boolOr(item[SubSensitive], false)}
	switch typ {
	case TypeText, TypeTextarea:
		parts = append(parts, item[SubMaxLength])
	case TypeNumber:
		parts = append(parts, item[SubMin], item[SubMax], item[SubDecimals])
	case TypeDate:
		parts = append(parts, item[SubMin], item[SubMax], boolOr(item[SubNotInPast], false))
	case TypeSelect:
		parts = append(parts, str(item[SubDisplay]))
		for _, o := range items(item[SubOptions]) {
			parts = append(parts, str(o[SubValue]))
		}
	case TypeCheckbox:
		parts = append(parts, boolOr(item[SubDefault], false))
	case TypeFile:
		// What a file field takes is structure: a submission in any
		// language is checked against the same limits.
		f := parseField(item)
		parts = append(parts, strings.Join(f.Accept, ","), f.MaxSize, f.MaxFiles)
	}
	return fmt.Sprint(parts...)
}

// CheckLocale compares a locale's list of fields with the default locale's
// and returns why they differ, or the zero Message: every locale must have
// the same fields, with the same names, types and rules, in the same order.
// locale and def name the two in the message.
func CheckLocale(def, other []map[string]any, defLabel, localeLabel string) i18n.Message {
	name := func(item map[string]any) string {
		if n := str(item[SubName]); n != "" {
			return n
		}
		return TypeOf(item)
	}
	names := func(list []map[string]any) []string {
		out := make([]string, 0, len(list))
		for _, it := range list {
			out = append(out, name(it))
		}
		return out
	}
	defNames, otherNames := names(def), names(other)
	for _, n := range defNames {
		if !slices.Contains(otherNames, n) {
			return i18n.M("server.forms.localeMissing", "locale", localeLabel, "default", defLabel, "name", n)
		}
	}
	for _, n := range otherNames {
		if !slices.Contains(defNames, n) {
			return i18n.M("server.forms.localeExtra", "locale", localeLabel, "default", defLabel, "name", n)
		}
	}
	for i := range def {
		if i >= len(other) {
			break
		}
		if name(def[i]) != name(other[i]) {
			return i18n.M("server.forms.localeOrder", "locale", localeLabel, "default", defLabel, "name", name(def[i]), "position", strconv.Itoa(i+1))
		}
		if Shape(def[i]) != Shape(other[i]) {
			return i18n.M("server.forms.localeDiffers", "locale", localeLabel, "default", defLabel, "name", name(def[i]))
		}
	}
	return i18n.Message{}
}

// ValidName reports whether name may name a field: snake_case, starting
// with a letter, at most 63 characters.
func ValidName(name string) bool { return namePattern.MatchString(name) }

// Items reads a group or blocks value.
func Items(v any) []map[string]any { return items(v) }

// maxMegabytes is the largest whole number of megabytes a file field may
// name on a site whose files are at most maxFile bytes, at least 1. A site
// whose limit is not a whole number rounds up: the site's limit still
// applies to each file.
func maxMegabytes(maxFile int64) int {
	return int(max(1, (maxFile+(1<<20)-1)>>20))
}

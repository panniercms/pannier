package schema

import (
	"encoding/json"
	"errors"
	"maps"
	"math"
	"net/mail"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/panniercms/pannier/i18n"
	"github.com/panniercms/pannier/internal/brand"
	"github.com/panniercms/pannier/richtext"
)

// Mode says whether input creates a new record or changes an existing one.
type Mode int

const (
	// Create validates a new record: required fields must be present and
	// defaults fill fields the input leaves out.
	Create Mode = iota
	// Update validates a partial change: fields the input leaves out keep
	// their current values.
	Update
)

// Values holds a record's field values by field name.
type Values = map[string]any

// Validate checks input against the collection and returns the values to
// write, converted to each field's Go type (string, bool, int64 or nil).
//
// For Update, current holds the record's stored values. It is used to
// regenerate a slug that the input empties. Checks that need the database,
// such as uniqueness and whether a related record exists, are done by the
// store after this.
//
// The returned problems are keyed by field like Laravel's validation
// errors, so the REST API answers 422 with them in English and the admin
// shows each under its input, in the editor's language (ADR 0036).
//
// Rules (When, RequiredWhen, ADR 0041) are evaluated on the input merged
// with current: a field they hide is skipped, its value cleared, and input
// that sets it refused; see ValidateWith.
func (c *Collection) Validate(input map[string]any, mode Mode, current Values) (Values, i18n.Problems) {
	return c.validateWith(input, mode, current, Check{})
}

// ValidateDraft is Validate for the working copy of a collection with
// drafts: every rule applies except Required, so a half-written record can
// be saved. Publishing checks the whole record with Validate.
func (c *Collection) ValidateDraft(input map[string]any, mode Mode, current Values) (Values, i18n.Problems) {
	return c.validateWith(input, mode, current, Check{Draft: true})
}

func (c *Collection) validateWith(input map[string]any, mode Mode, current Values, check Check) (Values, i18n.Problems) {
	required := !check.Draft
	var errs i18n.Problems
	out := Values{}

	keys := make([]string, 0, len(input))
	for key := range input {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	for _, key := range keys {
		if c.Field(key) != nil {
			continue
		}
		if f := c.ReverseField(key); f != nil {
			// Read-only (ADR 0041): say where to write instead.
			errs.Add(key, f.reverseNote)
			continue
		}
		if slices.Contains(SystemFields, key) {
			errs.Add(key, i18n.M("server.validation.systemField", "field", key, "name", brand.Name))
			continue
		}
		errs.Add(key, i18n.M("server.validation.unknownField", "field", key, "collection", c.Name))
	}

	for _, f := range c.Fields {
		raw, present := input[f.Name]
		if !present && mode == Create && f.Default != nil {
			raw, present = f.Default, true
		}
		if !present {
			continue
		}
		if f.IsList() {
			// Problems inside items are keyed by their path, such as
			// sections.0.heading, so the admin shows each under its input.
			lc := listCheck{c: c, required: required, errs: &errs}
			out[f.Name] = lc.list(f, raw, f.Name, true)
			continue
		}
		value, problem := f.normalize(raw)
		if problem != nil {
			errs.Add(f.Name, problem.message(c, f))
			continue
		}
		out[f.Name] = value
	}

	c.fillSlugs(out, mode, current)

	if c.hasRules() {
		var views []Values
		if check.Views != nil {
			main := Values{}
			if mode == Update {
				maps.Copy(main, current)
			}
			maps.Copy(main, out)
			views = check.Views(main)
		}
		run := ruleRun{c: c, input: input, out: out, mode: mode, current: current, required: required, stored: check.Stored, errs: &errs}
		run.apply(views)
	}

	for _, f := range c.Fields {
		// Rules check their fields' Required themselves.
		if !required || !f.Required || f.HasRules() || errs.Messages(f.Name) != nil {
			continue
		}
		value, present := out[f.Name]
		if mode == Update && !present {
			continue
		}
		if value == nil {
			errs.Add(f.Name, c.requiredMessage(f))
		}
	}
	return out, errs
}

// ValidateLocale checks the values of c's localized fields in a locale
// other than the default (ADR 0029) and returns them, converted as
// Validate converts them. Input may hold localized fields only. A null
// value clears the field in this locale, so it falls back again.
//
// current holds the locale's stored values, or is nil when the record
// has none in it yet: then an empty localized slug is generated from its
// source, as for a new record. Defaults never apply: a missing translation
// falls back instead. With required, as for a locale without fallback,
// Required fields must have a value once the locale has any.
func (c *Collection) ValidateLocale(input map[string]any, current Values, required bool) (Values, i18n.Problems) {
	return c.ValidateLocaleWith(input, current, required, LocaleCheck{})
}

// ValidateLocaleWith is ValidateLocale with the rules of the locale's
// fields (ADR 0041) evaluated on check.Fallback with the locale's values
// over it: a localized field its rule hides in the locale is skipped,
// cleared there (so it falls back) and refused in input.
func (c *Collection) ValidateLocaleWith(input map[string]any, current Values, required bool, check LocaleCheck) (Values, i18n.Problems) {
	var errs i18n.Problems
	out := Values{}
	for _, key := range slices.Sorted(maps.Keys(input)) {
		if f := c.ReverseField(key); f != nil {
			errs.Add(key, f.reverseNote)
		} else if f := c.Field(key); f == nil {
			errs.Add(key, i18n.M("server.validation.unknownField", "field", key, "collection", c.Name))
		} else if !f.Localized {
			errs.Add(key, i18n.M("server.validation.sharedField", "field", c.fieldName(f)))
		}
	}
	for _, f := range c.Fields {
		raw, present := input[f.Name]
		if !present || !f.Localized {
			continue
		}
		if f.IsList() {
			// In another locale an empty list is a value, and null is
			// none, which falls back.
			if raw == nil {
				out[f.Name] = nil
				continue
			}
			lc := listCheck{c: c, required: required, errs: &errs}
			out[f.Name] = lc.list(f, raw, f.Name, false)
			continue
		}
		value, problem := f.normalize(raw)
		if problem != nil {
			errs.Add(f.Name, problem.message(c, f))
			continue
		}
		if (f.Kind == KindRelations || f.Kind == KindMultiSelect) && raw != nil && value == nil {
			// Here too an empty list is a value: no links in this locale.
			value = []string{}
		}
		out[f.Name] = value
	}
	for _, f := range c.Fields {
		if f.Kind != KindSlug || f.Source == "" || !f.Localized {
			continue
		}
		value, present := out[f.Name]
		if (present && value != nil) || (current != nil && !present) {
			continue
		}
		// A source removed in the same write leaves the slug removed too.
		raw, ok := out[f.Source]
		if !ok {
			raw = current[f.Source]
		}
		source, _ := raw.(string)
		if slug := Slugify(source); slug != "" {
			out[f.Name] = slug
		}
	}
	hidden := c.localeRules(input, out, current, check, required, &errs)
	if !required {
		return out, errs
	}
	merged := func(f *Field) any {
		if v, ok := out[f.Name]; ok {
			return v
		}
		return current[f.Name]
	}
	if !slices.ContainsFunc(c.Fields, func(f *Field) bool { return f.Localized && merged(f) != nil }) {
		return out, errs // The locale is being removed, or was never there.
	}
	for _, f := range c.Fields {
		if hidden[f.Name] || (f.HasRules() && check.Fallback != nil) {
			continue // Checked by the rules.
		}
		if f.Localized && f.Required && errs.Messages(f.Name) == nil && emptyValue(merged(f)) {
			errs.Add(f.Name, c.requiredMessage(f))
		}
	}
	return out, errs
}

// emptyValue reports whether a value leaves a required field empty.
func emptyValue(v any) bool {
	if items, ok := v.([]map[string]any); ok {
		return len(items) == 0
	}
	if ids, ok := v.([]string); ok {
		return len(ids) == 0
	}
	return v == nil
}

// fillSlugs generates empty slugs from their source field.
func (c *Collection) fillSlugs(out Values, mode Mode, current Values) {
	for _, f := range c.Fields {
		if f.Kind != KindSlug || f.Source == "" {
			continue
		}
		value, present := out[f.Name]
		if present && value != nil {
			continue
		}
		if mode == Update && !present {
			continue
		}
		source, ok := out[f.Source].(string)
		if !ok {
			source, _ = current[f.Source].(string)
		}
		if slug := Slugify(source); slug != "" {
			out[f.Name] = slug
		}
	}
}

// problem is a value that failed a field's rule.
type problem struct {
	rule  string
	extra string
	// count is the rule's number, such as the most characters.
	count int
	// params are a link problem's own message parameters.
	params []any
}

func (p *problem) message(c *Collection, f *Field) i18n.Message {
	if strings.HasPrefix(p.rule, "link") {
		return linkMessage(c, f, p)
	}
	key := ""
	params := []any{"field", c.fieldName(f)}
	switch p.rule {
	case "string":
		key = "server.validation.string"
	case "max":
		key = "server.validation.max"
		params = append(params, "count", p.count)
	case "slug":
		key = "server.validation.slug"
	case "in":
		key = "server.validation.in"
		params = append(params, "options", p.extra)
	case "boolean":
		key = "server.validation.boolean"
	case "integer":
		key = "server.validation.integer"
	case "decimal":
		key = "server.validation.decimal"
		params = append(params, "example", decimalExample(f.Places))
	case "places":
		if f.Places == 0 {
			key = "server.validation.integer"
			break
		}
		key = "server.validation.places"
		params = append(params, "count", f.Places)
	case "digits":
		key = "server.validation.digits"
		params = append(params, "count", p.count)
	case "date":
		key = "server.validation.date"
	case "datetime":
		key = "server.validation.datetime"
	case "relation":
		key = "server.validation.relation"
	case "relations":
		key = "server.validation.relations"
	case "options":
		key = "server.validation.options"
		params = append(params, "options", p.extra)
	case "minItems":
		key = "server.list.min"
		params = append(params, "count", p.count)
	case "maxItems":
		key = "server.list.max"
		params = append(params, "count", p.count)
	case "media":
		key = "server.validation.media"
	case "json":
		key = "server.validation.json"
		params = append(params, "detail", p.extra)
	case "email":
		key = "server.validation.email"
	case "url":
		key = "server.validation.url"
	case "color":
		key = "server.validation.color"
	case "richtext":
		key = "server.validation.richtext"
		params = append(params, "detail", p.extra)
	case "richtextImages":
		key = "server.validation.richtextImages"
		params = append(params, "path", p.extra)
	default:
		key = "server.validation.invalid"
	}
	return i18n.M(key, params...)
}

// fieldName is how messages name f: its label in lower case, as in "The
// title field is required."
func (c *Collection) fieldName(f *Field) i18n.Label {
	return c.FieldLabel(f).InSentence()
}

// requiredMessage is the message for a required field left empty.
func (c *Collection) requiredMessage(f *Field) i18n.Message {
	return i18n.M("server.validation.required", "field", c.fieldName(f))
}

var slugPattern = regexp.MustCompile(`^[a-z0-9]+(?:-[a-z0-9]+)*$`)

// Normalize converts one value to the field's Go type the way a write does:
// text is trimmed and checked against its length, a decimal against its
// places, a date-time is converted to UTC, a relation must be an ID. An empty
// value becomes nil. The error is the message a write would show, such as
// "The status field must be one of: draft, published."
//
// A group or blocks field's items are read as a write reads them (ADR
// 0025): keys kept, block types and sub-fields normalised, the number of
// items checked; Required is not, as for a top-level field. The error is
// the first problem found, inside an item or with the list.
func (f *Field) Normalize(raw any) (any, error) {
	if f.IsList() {
		var errs i18n.Problems
		lc := listCheck{c: &Collection{}, errs: &errs}
		value := lc.list(f, raw, f.Name, true)
		for _, messages := range errs.All() {
			if len(messages) > 0 {
				return nil, errors.New(messages[0])
			}
		}
		return value, nil
	}
	value, problem := f.normalize(raw)
	if problem != nil {
		return nil, errors.New(i18n.English(problem.message(nil, f)))
	}
	return value, nil
}

// normalize converts raw input to the field's Go type. Empty text, an empty
// string and JSON null all become nil.
func (f *Field) normalize(raw any) (any, *problem) {
	if raw == nil {
		return nil, nil
	}
	switch f.Kind {
	case KindText, KindLongText, KindSlug, KindSelect, KindRelation, KindMedia, KindEmail, KindURL, KindColor:
		s, ok := raw.(string)
		if !ok {
			return nil, &problem{rule: "string"}
		}
		if f.Kind != KindLongText {
			s = strings.TrimSpace(s)
		}
		if s == "" {
			return nil, nil
		}
		if limit := f.MaxLen(); limit > 0 && utf8.RuneCountInString(s) > limit {
			return nil, &problem{rule: "max", count: limit}
		}
		switch f.Kind {
		case KindEmail:
			if addr, err := mail.ParseAddress(s); err != nil || addr.Address != s {
				return nil, &problem{rule: "email"}
			}
		case KindURL:
			if !validWebAddress(s) {
				return nil, &problem{rule: "url"}
			}
		case KindColor:
			m := colorPattern.FindStringSubmatch(s)
			if m == nil {
				return nil, &problem{rule: "color"}
			}
			hex := strings.ToLower(m[1])
			if len(hex) == 3 {
				hex = string([]byte{hex[0], hex[0], hex[1], hex[1], hex[2], hex[2]})
			}
			return "#" + hex, nil
		case KindSlug:
			if !slugPattern.MatchString(s) {
				return nil, &problem{rule: "slug"}
			}
		case KindSelect:
			if !slices.Contains(f.Options, s) {
				return nil, &problem{rule: "in", extra: strings.Join(f.Options, ", ")}
			}
		case KindRelation:
			if !looksLikeID(s) {
				return nil, &problem{rule: "relation"}
			}
		case KindMedia:
			if !looksLikeID(s) {
				return nil, &problem{rule: "media"}
			}
		}
		return s, nil

	case KindBoolean:
		switch v := raw.(type) {
		case bool:
			return v, nil
		case string:
			switch strings.ToLower(v) {
			case "1", "true", "on", "yes":
				return true, nil
			case "0", "false", "off", "no", "":
				return false, nil
			}
		case float64:
			if v == 0 || v == 1 {
				return v == 1, nil
			}
		case int64:
			if v == 0 || v == 1 {
				return v == 1, nil
			}
		}
		return nil, &problem{rule: "boolean"}

	case KindInteger:
		switch v := raw.(type) {
		case int:
			return int64(v), nil
		case int64:
			return v, nil
		case float64:
			if v == math.Trunc(v) && math.Abs(v) < 1<<53 {
				return int64(v), nil
			}
		case json.Number:
			if n, err := v.Int64(); err == nil {
				return n, nil
			}
		case string:
			if strings.TrimSpace(v) == "" {
				return nil, nil
			}
			if n, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64); err == nil {
				return n, nil
			}
		}
		return nil, &problem{rule: "integer"}

	case KindDecimal:
		return f.normalizeDecimal(raw)

	case KindRelations:
		var items []any
		switch v := raw.(type) {
		case []any:
			items = v
		case []string:
			for _, s := range v {
				items = append(items, s)
			}
		default:
			return nil, &problem{rule: "relations"}
		}
		ids := make([]string, 0, len(items))
		seen := make(map[string]bool, len(items))
		for _, item := range items {
			s, ok := item.(string)
			if !ok || !looksLikeID(strings.TrimSpace(s)) {
				return nil, &problem{rule: "relations"}
			}
			s = strings.ToLower(strings.TrimSpace(s))
			if !seen[s] {
				seen[s] = true
				ids = append(ids, s)
			}
		}
		if len(ids) == 0 {
			return nil, nil
		}
		// Counted without duplicates, as a multi-select is (ADR 0055).
		if f.MaxItems > 0 && len(ids) > f.MaxItems {
			return nil, &problem{rule: "maxItems", count: f.MaxItems}
		}
		if f.MinItems > 0 && len(ids) < f.MinItems {
			return nil, &problem{rule: "minItems", count: f.MinItems}
		}
		return ids, nil

	case KindMultiSelect:
		return f.normalizeMany(raw)

	case KindJSON:
		data, err := json.Marshal(raw)
		if err != nil {
			return nil, &problem{rule: "json", extra: err.Error()}
		}
		if !json.Valid(data) {
			return nil, &problem{rule: "json", extra: "it could not be read"}
		}
		return json.RawMessage(data), nil

	case KindRichText:
		doc, err := richtext.Decode(raw)
		if err != nil {
			return nil, &problem{rule: "richtext", extra: err.Error()}
		}
		if doc == nil {
			return nil, nil
		}
		if images := richtext.Images(doc); len(images) > 0 && !f.Images {
			return nil, &problem{rule: "richtextImages", extra: images[0].Path}
		}
		return doc, nil

	case KindLink:
		return f.normalizeLink(raw)

	case KindDate, KindDateTime:
		s, ok := raw.(string)
		if !ok {
			return nil, &problem{rule: string(f.Kind)}
		}
		s = strings.TrimSpace(s)
		if s == "" {
			return nil, nil
		}
		if f.Kind == KindDate {
			t, err := time.Parse(time.DateOnly, s)
			if err != nil {
				return nil, &problem{rule: "date"}
			}
			return t.Format(time.DateOnly), nil
		}
		t, err := time.Parse(time.RFC3339Nano, s)
		if err != nil {
			return nil, &problem{rule: "datetime"}
		}
		return t.UTC().Truncate(time.Second).Format(time.RFC3339), nil
	}
	return nil, &problem{rule: "unknown"}
}

// normalizeMany reads a multi-select's input (ADR 0041): a list of
// options, returned in the order of the field's options without
// duplicates, so two equal selections are equal everywhere. An empty list
// is nil.
func (f *Field) normalizeMany(raw any) (any, *problem) {
	var items []any
	switch v := raw.(type) {
	case []any:
		items = v
	case []string:
		for _, s := range v {
			items = append(items, s)
		}
	default:
		return nil, &problem{rule: "options", extra: strings.Join(f.Options, ", ")}
	}
	chosen := map[string]bool{}
	for _, item := range items {
		s, ok := item.(string)
		if !ok || !slices.Contains(f.Options, strings.TrimSpace(s)) {
			return nil, &problem{rule: "options", extra: strings.Join(f.Options, ", ")}
		}
		chosen[strings.TrimSpace(s)] = true
	}
	if len(chosen) == 0 {
		return nil, nil
	}
	out := make([]string, 0, len(chosen))
	for _, o := range f.Options {
		if chosen[o] {
			out = append(out, o)
		}
	}
	if f.MaxItems > 0 && len(out) > f.MaxItems {
		return nil, &problem{rule: "maxItems", count: f.MaxItems}
	}
	if f.MinItems > 0 && len(out) < f.MinItems {
		return nil, &problem{rule: "minItems", count: f.MinItems}
	}
	return out, nil
}

var colorPattern = regexp.MustCompile(`^#([0-9a-fA-F]{6}|[0-9a-fA-F]{3})$`)

// validWebAddress reports whether s is an absolute http or https URL with a
// host.
func validWebAddress(s string) bool {
	u, err := url.Parse(s)
	if err != nil || u.Hostname() == "" {
		return false
	}
	scheme := strings.ToLower(u.Scheme)
	return scheme == "http" || scheme == "https"
}

var decimalPattern = regexp.MustCompile(`^([+-]?)(\d*)(?:\.(\d*))?$`)

// normalizeDecimal accepts a decimal as a string or a JSON number and
// returns it as a string with exactly f.Places digits after the point.
func (f *Field) normalizeDecimal(raw any) (any, *problem) {
	var s string
	switch v := raw.(type) {
	case string:
		s = strings.TrimSpace(v)
		if s == "" {
			return nil, nil
		}
	case json.Number:
		s = v.String()
	case float64:
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return nil, &problem{rule: "decimal"}
		}
		s = strconv.FormatFloat(v, 'f', -1, 64)
	case int:
		s = strconv.Itoa(v)
	case int64:
		s = strconv.FormatInt(v, 10)
	default:
		return nil, &problem{rule: "decimal"}
	}
	m := decimalPattern.FindStringSubmatch(s)
	if m == nil || (m[2] == "" && m[3] == "") {
		return nil, &problem{rule: "decimal"}
	}
	sign, whole, fraction := m[1], strings.TrimLeft(m[2], "0"), strings.TrimRight(m[3], "0")
	if len(fraction) > f.Places {
		return nil, &problem{rule: "places"}
	}
	if limit := DecimalDigits - f.Places; len(whole) > limit {
		return nil, &problem{rule: "digits", count: limit}
	}
	if whole == "" {
		whole = "0"
	}
	if whole == "0" && fraction == "" {
		sign = ""
	}
	if sign == "+" {
		sign = ""
	}
	if f.Places == 0 {
		return sign + whole, nil
	}
	return sign + whole + "." + fraction + strings.Repeat("0", f.Places-len(fraction)), nil
}

func decimalExample(places int) string {
	if places == 0 {
		return "42"
	}
	return "19." + strings.Repeat("9", places)
}

var idPattern = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

// looksLikeID reports whether s has the shape of a record ID (a UUID).
func looksLikeID(s string) bool {
	return idPattern.MatchString(s)
}

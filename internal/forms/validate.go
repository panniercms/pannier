package forms

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/panniercms/pannier/richtext"
	"github.com/panniercms/pannier/schema"
)

// Compile returns the form's questions as a collection that is never
// registered and has no table (ADR 0034, section 2): text, email,
// paragraph, number, a select of one value, checkboxes, dates and consent
// boxes become the schema's own fields, so a submission is validated with
// the same code, limits and meaning of "required" as every other write. A
// select of several values (checkboxes) has no schema kind; Check validates
// it as a list of distinct option values. Messages take no field.
func (d *Definition) Compile() *schema.Collection {
	c := &schema.Collection{Name: "form_submission", Label: "Submissions", Singular: "Submission"}
	for _, f := range d.Fields {
		if !f.Asks() || f.Multiple() || f.IsFile() {
			continue
		}
		var options []schema.Option
		options = append(options, schema.Label(cmpOr(f.Label, f.Name)))
		// A box to tick has a value either way; "required" means ticked,
		// which Check decides.
		if f.Required && f.Type != TypeCheckbox && f.Type != TypeConsent {
			options = append(options, schema.Required)
		}
		var field *schema.Field
		switch f.Type {
		case TypeText:
			field = schema.Text(f.Name, append(options, schema.Max(f.MaxLength))...)
		case TypeEmail:
			field = schema.Email(f.Name, options...)
		case TypeTextarea:
			field = schema.LongText(f.Name, append(options, schema.Max(f.MaxLength))...)
		case TypeNumber:
			if f.Decimals > 0 {
				field = schema.Decimal(f.Name, f.Decimals, options...)
			} else {
				field = schema.Integer(f.Name, options...)
			}
		case TypeSelect:
			field = schema.Select(f.Name, f.values(), options...)
		case TypeCheckbox, TypeConsent:
			field = schema.Boolean(f.Name, options...)
		case TypeDate:
			field = schema.Date(f.Name, options...)
		default:
			field = schema.Text(f.Name, append(options, schema.Max(DefaultValueMax))...)
		}
		c.Fields = append(c.Fields, field)
	}
	return c
}

func (f Field) values() []string {
	out := make([]string, 0, len(f.Options))
	for _, o := range f.Options {
		out = append(out, o.Value)
	}
	return out
}

func cmpOr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// Problem is a field's messages, in the visitor's language.
type Problem struct {
	Field    string
	Messages []string
}

// Errors are a submission's problems, in the order of the form's fields.
type Errors []Problem

// Add adds a message on a field.
func (e *Errors) Add(field, message string) {
	for i := range *e {
		if (*e)[i].Field == field {
			(*e)[i].Messages = append((*e)[i].Messages, message)
			return
		}
	}
	*e = append(*e, Problem{Field: field, Messages: []string{message}})
}

// Map returns the errors keyed by field, as a 422 answers them.
func (e Errors) Map() map[string][]string {
	out := make(map[string][]string, len(e))
	for _, p := range e {
		out[p.Field] = p.Messages
	}
	return out
}

// Count is the number of messages.
func (e Errors) Count() int {
	n := 0
	for _, p := range e {
		n += len(p.Messages)
	}
	return n
}

// Summary is the first message, and how many more there are, as the 422's
// "message" says: "Enter an email address. (and 1 more error)".
func (e Errors) Summary(m Messages, chain []string) string {
	if len(e) == 0 {
		return ""
	}
	first := e[0].Messages[0]
	if more := e.Count() - 1; more > 0 {
		return m.Text(chain, MsgMore, "message", first, "count", more)
	}
	return first
}

// Check says how a submission is checked.
type Check struct {
	// Now is the time of the submission, for "not in the past" and for the
	// consent records.
	Now time.Time
	// Messages and Chain write the messages: the catalogue and the
	// visitor's locale followed by its fallbacks.
	Messages Messages
	Chain    []string
}

// Validate checks a submission's answers against the form and returns the
// values to store, by field name. Input holds the answers only: the
// caller takes out the keys Pannier knows (_locale, _idempotency, _token,
// the honeypot). A key the form does not have is an error on that key.
// Strings for numbers and booleans are accepted, as an HTML form sends
// them; a box left unticked may be missing, as browsers send nothing for
// it.
//
// A consent's value is a record of what was agreed to: {"given": true,
// "text": the text as shown in this locale, "at": the time} (ADR 0034,
// section 7). The text comes from the definition, never from the input.
func (d *Definition) Validate(input map[string]any, check Check) (map[string]any, Errors) {
	msg := func(key string, params ...any) string { return check.Messages.Text(check.Chain, key, params...) }
	var errs Errors
	for _, key := range slices.Sorted(maps.Keys(input)) {
		if d.Field(key) == nil {
			errs.Add(key, msg(MsgUnknown, "field", key))
		}
	}
	plain := map[string]any{}
	for _, f := range d.Questions() {
		raw, present := input[f.Name]
		switch {
		case f.Multiple(), f.IsFile():
			continue
		case f.Type == TypeCheckbox || f.Type == TypeConsent:
			if !present || raw == nil || raw == "" {
				raw, present = false, true
			}
			if list, ok := raw.([]any); ok && len(list) > 0 {
				// A hidden "0" before the box, then "1" when ticked.
				raw = list[len(list)-1]
			}
		}
		if present {
			plain[f.Name] = raw
		}
	}
	values, problems := d.Compile().Validate(plain, schema.Create, nil)
	failed := map[string]bool{}
	for _, p := range problems {
		f := d.Field(p.Field)
		if f == nil {
			continue
		}
		failed[f.Name] = true
		errs.Add(f.Name, msg(visitorKey(*f, p.Message.Key), "count", countFor(*f, p.Message.Key)))
	}
	out := map[string]any{}
	for _, f := range d.Questions() {
		if failed[f.Name] || f.IsFile() {
			continue
		}
		if f.Multiple() {
			list, problem := f.choices(input[f.Name])
			switch {
			case problem != "":
				errs.Add(f.Name, msg(problem))
			case f.Required && len(list) == 0:
				errs.Add(f.Name, msg(MsgChoose))
			default:
				out[f.Name] = list
			}
			continue
		}
		v := values[f.Name]
		if problem, params := f.rule(v, check.Now); problem != "" {
			errs.Add(f.Name, msg(problem, params...))
			continue
		}
		if f.Type == TypeConsent {
			given, _ := v.(bool)
			record := map[string]any{"given": given}
			if given {
				text := f.Label
				if f.Text != nil {
					text = strings.TrimSpace(richtext.Text(f.Text.Doc))
				}
				record["text"] = text
				record["at"] = check.Now.UTC().Format(time.RFC3339)
			}
			v = record
		}
		out[f.Name] = v
	}
	// A field's own message replaces the defaults (section 2).
	for i, p := range errs {
		if f := d.Field(p.Field); f != nil && f.ErrorMessage != "" {
			errs[i].Messages = []string{f.ErrorMessage}
		}
	}
	slices.SortStableFunc(errs, func(a, b Problem) int { return d.position(a.Field) - d.position(b.Field) })
	return out, errs
}

// position is the field's place in the form, unknown keys last.
func (d *Definition) position(name string) int {
	for i, f := range d.Fields {
		if f.Asks() && f.Name == name {
			return i
		}
	}
	return len(d.Fields)
}

// visitorKey maps a schema message to the visitor message for f.
func visitorKey(f Field, key string) string {
	switch strings.TrimPrefix(key, "server.validation.") {
	case "required":
		if f.Type == TypeSelect {
			return MsgChoose
		}
		return MsgRequired
	case "max":
		return MsgMax
	case "email":
		return MsgEmail
	case "in":
		return MsgChoose
	case "integer":
		return MsgWhole
	case "decimal", "digits":
		return MsgNumber
	case "places":
		if f.Decimals == 0 {
			return MsgWhole
		}
		return MsgDecimals
	case "date":
		return MsgDate
	}
	return MsgInvalid
}

func countFor(f Field, key string) int {
	if strings.HasSuffix(key, ".places") {
		return f.Decimals
	}
	if f.MaxLength > 0 {
		return f.MaxLength
	}
	return DefaultValueMax
}

// rule checks what the schema has no rule for: a number's bounds, a date's
// bounds, and that a required box is ticked.
func (f Field) rule(v any, now time.Time) (string, []any) {
	switch f.Type {
	case TypeCheckbox:
		if f.Required && v != true {
			return MsgTick, nil
		}
	case TypeConsent:
		if f.Required && v != true {
			return MsgConsent, nil
		}
	case TypeNumber:
		n, ok := floatOf(v)
		if !ok {
			return "", nil
		}
		if lo, ok := floatOf(f.Min); ok && n < lo {
			return MsgAtLeast, []any{"min", formatNumber(lo)}
		}
		if hi, ok := floatOf(f.Max); ok && n > hi {
			return MsgAtMost, []any{"max", formatNumber(hi)}
		}
	case TypeDate:
		s, _ := v.(string)
		if s == "" {
			return "", nil
		}
		if lo, _ := f.Min.(string); lo != "" && s < lo {
			return MsgDateFrom, []any{"date", lo}
		}
		if hi, _ := f.Max.(string); hi != "" && s > hi {
			return MsgDateUntil, []any{"date", hi}
		}
		if f.NotInPast && s < now.UTC().Format(time.DateOnly) {
			return MsgNotInPast, nil
		}
	}
	return "", nil
}

func formatNumber(n float64) string { return strconv.FormatFloat(n, 'f', -1, 64) }

// choices reads the answer of a select shown as checkboxes: a list of
// distinct option values, in the options' order. One value alone, as a
// form with one box ticked may send, is a list of one.
func (f Field) choices(raw any) ([]string, string) {
	var picked []string
	switch v := raw.(type) {
	case nil:
	case string:
		if v != "" {
			picked = []string{v}
		}
	case []string:
		picked = v
	case []any:
		for _, it := range v {
			s, ok := it.(string)
			if !ok {
				return nil, MsgChoose
			}
			if s != "" {
				picked = append(picked, s)
			}
		}
	default:
		return nil, MsgChoose
	}
	values := f.values()
	out := []string{}
	for _, value := range values {
		if slices.Contains(picked, value) {
			out = append(out, value)
		}
	}
	for _, p := range picked {
		if !slices.Contains(values, p) {
			return nil, MsgChoose
		}
	}
	return out, ""
}

// Encode writes a submission's values as a JSON object in the order of the
// form's fields (ADR 0034, section 12), so the stored data reads like the
// form.
func (d *Definition) Encode(values map[string]any) ([]byte, error) {
	var b bytes.Buffer
	b.WriteByte('{')
	written := map[string]bool{}
	write := func(name string, v any) error {
		if written[name] {
			return nil
		}
		written[name] = true
		if b.Len() > 1 {
			b.WriteByte(',')
		}
		key, _ := json.Marshal(name)
		val, err := json.Marshal(v)
		if err != nil {
			return fmt.Errorf("forms: encode %s: %w", name, err)
		}
		b.Write(key)
		b.WriteByte(':')
		b.Write(val)
		return nil
	}
	for _, f := range d.Questions() {
		if v, ok := values[f.Name]; ok {
			if err := write(f.Name, v); err != nil {
				return nil, err
			}
		}
	}
	// A hook may add a value the form does not have; it goes last.
	for _, name := range slices.Sorted(maps.Keys(values)) {
		if err := write(name, values[name]); err != nil {
			return nil, err
		}
	}
	b.WriteByte('}')
	return b.Bytes(), nil
}

// Emails returns the addresses in the submission's email fields, lower
// case, for the email index (ADR 0034, section 7).
func (d *Definition) Emails(values map[string]any) []string {
	var out []string
	for _, f := range d.Questions() {
		if f.Type != TypeEmail {
			continue
		}
		if s, ok := values[f.Name].(string); ok && s != "" {
			s = strings.ToLower(s)
			if !slices.Contains(out, s) {
				out = append(out, s)
			}
		}
	}
	return out
}

// Upload is a file a visitor sent, as the submit hands it on: the field it
// was sent under, the name the browser gave, its size, and how to open the
// temporary file that holds it.
type Upload struct {
	Field string
	Name  string
	Size  int64
	Open  func() (UploadFile, error)
}

// UploadFile is an upload's temporary file, opened: *os.File is one.
type UploadFile interface {
	io.ReaderAt
	io.ReadSeekCloser
}

// Accepted is an upload that passed the checks, with what CheckFile found.
type Accepted struct {
	Upload
	CheckedFile
}

// FileLimits are the site's limits on files: the largest file any field
// takes, and the most bytes of files in one submission.
type FileLimits struct {
	MaxFileSize int64
	MaxUpload   int64
}

// ValidateWithFiles checks a submission's answers (as Validate does) and
// its files, and returns the values to store and the files accepted, in
// the order sent. Per file field: a value that is not a file (as a JSON
// body sends) or no file for a required field is "Choose a file."; then
// how many files, each one's size against the field's largest (and
// limits.MaxFileSize), all of them together against limits.MaxUpload, and
// CheckFile on each. A file sent under a field that takes none is an
// error on that key. A field's own error message replaces only its
// "Choose a file.", so a refused file still says why.
func (d *Definition) ValidateWithFiles(input map[string]any, files []Upload, check Check, limits FileLimits) (map[string]any, []Accepted, Errors) {
	msg := func(key string, params ...any) string { return check.Messages.Text(check.Chain, key, params...) }
	values, errs := d.Validate(input, check)
	if limits.MaxFileSize <= 0 {
		limits.MaxFileSize = DefaultMaxFileSize
	}
	if limits.MaxUpload <= 0 {
		limits.MaxUpload = DefaultMaxUpload
	}
	byField := map[string][]int{}
	var total int64
	for i, u := range files {
		total += u.Size
		f := d.Field(u.Field)
		switch {
		case f == nil:
			if !slices.ContainsFunc(errs, func(p Problem) bool { return p.Field == u.Field }) {
				errs.Add(u.Field, msg(MsgUnknown, "field", u.Field))
			}
		case !f.IsFile():
			if !slices.ContainsFunc(errs, func(p Problem) bool { return p.Field == u.Field }) {
				errs.Add(u.Field, msg(MsgInvalid))
			}
		default:
			byField[f.Name] = append(byField[f.Name], i)
		}
	}
	checked := map[int]CheckedFile{}
	totalShown := false
	for _, f := range d.Questions() {
		if !f.IsFile() {
			continue
		}
		required := func() { errs.Add(f.Name, cmpOr(f.ErrorMessage, msg(MsgFileRequired))) }
		sent := byField[f.Name]
		if raw, present := input[f.Name]; present && !emptyValue(raw) {
			required()
			continue
		}
		if len(sent) == 0 {
			if f.Required {
				required()
			}
			continue
		}
		if len(sent) > f.MaxFiles {
			errs.Add(f.Name, msg(MsgFileCount, "count", f.MaxFiles))
			continue
		}
		largest := min(f.MaxSize, limits.MaxFileSize)
		if slices.ContainsFunc(sent, func(i int) bool { return files[i].Size > largest }) {
			errs.Add(f.Name, msg(MsgFileSize, "size", FormatSize(largest)))
			continue
		}
		if total > limits.MaxUpload {
			if !totalShown {
				errs.Add(f.Name, msg(MsgFilesTotal, "size", FormatSize(limits.MaxUpload)))
				totalShown = true
			}
			continue
		}
		for _, i := range sent {
			file, refusal := checkUpload(files[i], f.Accept)
			if refusal != nil {
				errs.Add(f.Name, refusal.Text(check.Messages, check.Chain))
				break
			}
			checked[i] = file
		}
	}
	slices.SortStableFunc(errs, func(a, b Problem) int { return d.position(a.Field) - d.position(b.Field) })
	if len(errs) > 0 {
		return values, nil, errs
	}
	accepted := make([]Accepted, 0, len(checked))
	for i, u := range files {
		if c, ok := checked[i]; ok {
			accepted = append(accepted, Accepted{Upload: u, CheckedFile: c})
		}
	}
	return values, accepted, nil
}

// checkUpload opens an upload and runs CheckFile on it.
func checkUpload(u Upload, accept []string) (CheckedFile, *Refusal) {
	if u.Open == nil {
		return CheckedFile{}, &Refusal{Key: MsgFileRefused}
	}
	file, err := u.Open()
	if err != nil {
		return CheckedFile{}, &Refusal{Key: MsgFileRefused}
	}
	defer func() { _ = file.Close() }() // Read only.
	return CheckFile(file, u.Size, u.Name, accept)
}

// emptyValue reports whether a value sent under a file field is no answer:
// nothing, an empty string or an empty list.
func emptyValue(v any) bool {
	switch t := v.(type) {
	case nil:
		return true
	case string:
		return strings.TrimSpace(t) == ""
	case []any:
		return len(t) == 0
	}
	return false
}

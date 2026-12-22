package forms

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"html/template"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/panniercms/pannier/richtext"
	"github.com/panniercms/pannier/schema"
)

// Definition is a published form as a visitor's browser or a front end
// reads it, in one locale: everything needed to render the form and
// nothing private (ADR 0034, section 8). Its JSON is the definition
// endpoint's answer; the fields marked json:"-" are for Pannier's own use
// (the submit handler and the mail jobs), never sent.
type Definition struct {
	ID      string `json:"id"`
	Slug    string `json:"slug"`
	Version int64  `json:"_version"`
	Locale  string `json:"_locale,omitempty"`
	Title   string `json:"title"`
	// Status is "open" or "closed": closed by an editor, or since
	// ClosesAt.
	Status      string `json:"status"`
	SubmitLabel string `json:"submit_label"`
	// SubmitURL is where the form posts to; the HTTP layer fills it in.
	SubmitURL string `json:"submit_url,omitempty"`
	// Honeypot names the hidden input a person never fills, or is empty
	// when the form has none.
	Honeypot string `json:"honeypot,omitempty"`
	// Captcha is the captcha the form asks for, or nil: set by Pannier when
	// the form's captcha box is ticked and the site has a provider.
	Captcha *Captcha `json:"captcha,omitempty"`
	Fields  []Field  `json:"fields"`
	// ClosedMessage is shown in place of a closed form.
	ClosedMessage *RichText `json:"closed_message,omitempty"`

	// AsksCaptcha says the form's captcha box is ticked, whether or not
	// the site has a provider.
	AsksCaptcha bool `json:"-"`
	// Confirmation is what follows a successful submit. It is part of the
	// submit's answer, not of the definition.
	Confirmation Confirmation `json:"-"`
	// ClosesAt closes the form at that time.
	ClosesAt *time.Time `json:"-"`
	// Retention is how many days submissions are kept, or 0 to keep them
	// until deleted.
	Retention int `json:"-"`
	// Notifications are the form's rules for emailing editors.
	Notifications []Notification `json:"-"`
	// Confirm is the confirmation emailed to the sender, or nil when the
	// form sends none.
	Confirm *ConfirmEmail `json:"-"`
}

// Captcha names the captcha a form asks for, as a front end needs it to
// draw the provider's widget: the provider (turnstile, hcaptcha,
// recaptcha, recaptcha-v3, or an application's own), the public site key,
// and the key the widget's token is sent under.
type Captcha struct {
	Provider string `json:"provider"`
	SiteKey  string `json:"site_key"`
	Field    string `json:"field"`
}

// ConfirmEmail is a form's confirmation to the person who sent it (ADR
// 0034, section 5): written by editors, with the submitted values only
// through placeholders.
type ConfirmEmail struct {
	// Field is the name of the email field it is sent to.
	Field string
	// Subject and Body are the editor's, placeholders not yet filled; an
	// empty Subject means the default in the sender's language.
	Subject string
	Body    *RichText
	// IncludeValues adds the answers below the body, sensitive ones never.
	IncludeValues bool
}

// Field is one question of a form, or a message between questions.
type Field struct {
	// Type is the block type: text, email, textarea, number, select,
	// checkbox, date, consent or message.
	Type     string `json:"type"`
	Name     string `json:"name,omitempty"`
	Label    string `json:"label,omitempty"`
	Help     string `json:"help,omitempty"`
	Required bool   `json:"required,omitempty"`
	// ErrorMessage replaces the default message for this field.
	ErrorMessage string `json:"-"`
	// Sensitive marks an answer that is masked in the admin's table, left
	// out of exports unless chosen and never emailed.
	Sensitive bool `json:"-"`

	Placeholder  string `json:"placeholder,omitempty"`
	MaxLength    int    `json:"max_length,omitempty"`
	Autocomplete string `json:"autocomplete,omitempty"`
	// Min and Max bound a number (a JSON number) or a date (a string,
	// "2006-01-02").
	Min any `json:"min,omitempty"`
	Max any `json:"max,omitempty"`
	// Decimals is a number's digits after the point; 0 is a whole number.
	Decimals  int      `json:"decimals,omitempty"`
	NotInPast bool     `json:"not_in_past,omitempty"`
	Display   string   `json:"display,omitempty"`
	Options   []Option `json:"options,omitempty"`
	// Default is whether a checkbox starts ticked.
	Default bool `json:"default,omitempty"`
	// Text is a consent's or a message's rich text, as the document and as
	// HTML.
	Text *RichText `json:"text,omitempty"`

	// Accept names the kinds of file a file field takes (FileTypes), and
	// AcceptTypes is the same as an HTML accept attribute: MIME types and
	// extensions. MaxSize is its largest file in bytes, and MaxFiles how
	// many files it takes.
	Accept      []string `json:"accept,omitempty"`
	AcceptTypes string   `json:"accept_types,omitempty"`
	MaxSize     int64    `json:"max_size,omitempty"`
	MaxFiles    int      `json:"max_files,omitempty"`
}

// Option is one choice of a select field: the value stored, and its label.
type Option struct {
	Value string `json:"value"`
	Label string `json:"label"`
}

// RichText is rich text as the document and as HTML, so a front end may
// render either.
type RichText struct {
	Doc  *richtext.Node `json:"doc"`
	HTML template.HTML  `json:"html"`
}

// Confirmation is what follows a successful submit: a message, or a
// redirect to an address.
type Confirmation struct {
	Type    string    `json:"type"`
	Message *RichText `json:"message,omitempty"`
	URL     string    `json:"url,omitempty"`
}

// Notification is a rule for emailing editors when someone sends the form.
type Notification struct {
	// Key is the rule's _key, which names it on the mail rows.
	Key              string
	To               []string
	Subject          string
	ReplyToSubmitter bool
	IncludeValues    bool
}

// Asks reports whether the field takes an answer: every type but message.
func (f Field) Asks() bool { return f.Type != TypeMessage }

// Multiple reports whether the field's answer is a list of values: a
// select shown as checkboxes.
func (f Field) Multiple() bool { return f.Type == TypeSelect && f.Display == DisplayCheckboxes }

// IsFile reports whether the field takes files.
func (f Field) IsFile() bool { return f.Type == TypeFile }

// HasFiles reports whether the form has a file field.
func (d *Definition) HasFiles() bool {
	for _, f := range d.Fields {
		if f.IsFile() {
			return true
		}
	}
	return false
}

// UploadLimit is what the form's file fields may send at most together:
// each field's largest file times its count, capped at maxFile a file and
// maxUpload in all, and how many files. Both are 0 without a file field.
func (d *Definition) UploadLimit(maxFile, maxUpload int64) (bytes int64, files int) {
	for _, f := range d.Fields {
		if !f.IsFile() {
			continue
		}
		bytes += min(f.MaxSize, maxFile) * int64(f.MaxFiles)
		files += f.MaxFiles
	}
	return min(bytes, maxUpload), files
}

// Field returns the question named name, or nil.
func (d *Definition) Field(name string) *Field {
	for i := range d.Fields {
		if d.Fields[i].Asks() && d.Fields[i].Name == name {
			return &d.Fields[i]
		}
	}
	return nil
}

// Questions returns the fields that take an answer, in order.
func (d *Definition) Questions() []Field {
	var out []Field
	for _, f := range d.Fields {
		if f.Asks() {
			out = append(out, f)
		}
	}
	return out
}

// FirstEmail is the name of the form's first email field, or "".
func (d *Definition) FirstEmail() string {
	for _, f := range d.Fields {
		if f.Type == TypeEmail {
			return f.Name
		}
	}
	return ""
}

// Open reports whether the form takes submissions at now: its status is
// open and its closing time, if any, has not passed.
func (d *Definition) Open(now time.Time) bool {
	return d.Status == StatusOpen && (d.ClosesAt == nil || now.Before(*d.ClosesAt))
}

// Settle sets Status from the closing time at now, so a form past its
// closes_at reads as closed.
func (d *Definition) Settle(now time.Time) {
	if !d.Open(now) {
		d.Status = StatusClosed
	}
}

// Parse reads a form record, as the store returns it in one locale, into
// its definition. Version is the record's _version.
func Parse(record map[string]any) Definition {
	d := Definition{
		ID:          str(record["id"]),
		Slug:        str(record[FieldSlug]),
		Title:       str(record[FieldTitle]),
		Status:      str(record[FieldStatus]),
		SubmitLabel: str(record[FieldSubmitLabel]),
	}
	if d.Status == "" {
		d.Status = StatusOpen
	}
	if v, ok := toInt(record["_version"]); ok {
		d.Version = int64(v)
	}
	if loc, ok := record["_locale"].(string); ok {
		d.Locale = loc
	}
	if b, ok := record[FieldHoneypot].(bool); !ok || b {
		d.Honeypot = HoneypotName(d.ID)
	}
	d.AsksCaptcha = boolOr(record[FieldCaptcha], false)
	if t := str(record[FieldClosesAt]); t != "" {
		if at, err := time.Parse(time.RFC3339, t); err == nil {
			d.ClosesAt = &at
		}
	}
	d.Retention = DefaultRetention
	if v, present := record[FieldRetentionDays]; present {
		if n, ok := toInt(v); ok {
			d.Retention = n
		} else if v == nil {
			d.Retention = 0
		}
	}
	d.ClosedMessage = richText(record[FieldClosedMessage])
	d.Confirmation = Confirmation{Type: str(record[FieldConfirmation])}
	switch d.Confirmation.Type {
	case ConfirmRedirect:
		if link, ok := record[FieldRedirectRecord].(map[string]any); ok {
			d.Confirmation.URL = str(link[schema.LinkURLKey])
		}
		if d.Confirmation.URL == "" {
			d.Confirmation.URL = str(record[FieldRedirectURL])
		}
		if d.Confirmation.URL == "" {
			// A redirect to a page that is no longer published shows the
			// message instead, rather than leaving the visitor nowhere.
			d.Confirmation.Type = ConfirmMessage
		}
	default:
		d.Confirmation.Type = ConfirmMessage
	}
	if d.Confirmation.Type == ConfirmMessage {
		d.Confirmation.Message = richText(record[FieldConfirmationMessage])
	}
	for _, item := range items(record[FieldFields]) {
		d.Fields = append(d.Fields, parseField(item))
	}
	for _, item := range items(record[FieldNotifications]) {
		rule := Notification{
			Key:              str(item[schema.KeyField]),
			To:               Addresses(str(item[RuleTo])),
			Subject:          str(item[RuleSubject]),
			ReplyToSubmitter: boolOr(item[RuleReplyToSubmitter], true),
			IncludeValues:    boolOr(item[RuleIncludeValues], true),
		}
		if len(rule.To) > 0 {
			d.Notifications = append(d.Notifications, rule)
		}
	}
	if boolOr(record[FieldSendConfirmation], false) {
		c := &ConfirmEmail{
			Field:         str(record[FieldConfirmationTo]),
			Subject:       str(record[FieldConfirmationSubject]),
			Body:          richText(record[FieldConfirmationBody]),
			IncludeValues: boolOr(record[FieldConfirmationValues], false),
		}
		if c.Field == "" {
			c.Field = d.FirstEmail()
		}
		if f := d.Field(c.Field); f != nil && f.Type == TypeEmail {
			d.Confirm = c
		}
	}
	return d
}

// ConfirmationAddress is the address a submission's confirmation goes to,
// from its answers, or "" when the form sends none or it was left empty.
func (d *Definition) ConfirmationAddress(values map[string]any) string {
	if d.Confirm == nil {
		return ""
	}
	s, _ := values[d.Confirm.Field].(string)
	return strings.TrimSpace(s)
}

// Sensitive reports whether the question name is marked sensitive.
func (d *Definition) Sensitive(name string) bool {
	f := d.Field(name)
	return f != nil && f.Sensitive
}

func parseField(item map[string]any) Field {
	f := Field{
		Type:         TypeOf(item),
		Name:         str(item[SubName]),
		Label:        str(item[SubLabel]),
		Help:         str(item[SubHelp]),
		Required:     boolOr(item[SubRequired], false),
		ErrorMessage: str(item[SubErrorMessage]),
		Placeholder:  str(item[SubPlaceholder]),
		Sensitive:    boolOr(item[SubSensitive], false),
	}
	switch f.Type {
	case TypeText:
		f.MaxLength = DefaultTextMax
		if n, ok := toInt(item[SubMaxLength]); ok && n > 0 {
			f.MaxLength = min(n, MaxTextMax)
		}
		f.Autocomplete = str(item[SubAutocomplete])
	case TypeTextarea:
		f.MaxLength = DefaultTextareaMax
		if n, ok := toInt(item[SubMaxLength]); ok && n > 0 {
			f.MaxLength = min(n, MaxTextareaMax)
		}
	case TypeNumber:
		if n, ok := toInt(item[SubDecimals]); ok {
			f.Decimals = max(0, min(n, MaxDecimals))
		}
		f.Min, f.Max = number(item[SubMin]), number(item[SubMax])
	case TypeSelect:
		f.Display = str(item[SubDisplay])
		if f.Display == "" {
			f.Display = DisplayDropdown
		}
		for _, o := range items(item[SubOptions]) {
			f.Options = append(f.Options, Option{Value: str(o[SubValue]), Label: str(o[SubLabel])})
		}
	case TypeCheckbox:
		f.Default = boolOr(item[SubDefault], false)
	case TypeDate:
		if s := str(item[SubMin]); s != "" {
			f.Min = s
		}
		if s := str(item[SubMax]); s != "" {
			f.Max = s
		}
		f.NotInPast = boolOr(item[SubNotInPast], false)
	case TypeConsent, TypeMessage:
		f.Text = richText(item[SubText])
	case TypeFile:
		f.Accept = acceptOf(item[SubAccept])
		if len(f.Accept) == 0 {
			f.Accept = slices.Clone(FileTypes)
		}
		f.AcceptTypes = AcceptAttribute(f.Accept)
		f.MaxSize = DefaultFileSize
		if n, ok := toInt(item[SubMaxSize]); ok && n > 0 {
			f.MaxSize = int64(n) << 20 // The form holds megabytes.
		}
		f.MaxFiles = 1
		if n, ok := toInt(item[SubMaxFiles]); ok && n > 0 {
			f.MaxFiles = min(n, MaxFilesPerField)
		}
	}
	if f.Type == TypeMessage {
		f.Name, f.Label, f.Help, f.Required, f.ErrorMessage, f.Placeholder, f.Sensitive = "", "", "", false, "", "", false
	}
	return f
}

// acceptOf reads a file field's accept: the allow-list's names it holds,
// in the allow-list's order.
func acceptOf(v any) []string {
	var names []string
	switch list := v.(type) {
	case []string:
		names = list
	case []any:
		for _, it := range list {
			if s, ok := it.(string); ok {
				names = append(names, s)
			}
		}
	}
	var out []string
	for _, name := range FileTypes {
		if slices.Contains(names, name) {
			out = append(out, name)
		}
	}
	return out
}

// HoneypotName derives the name of a form's honeypot input from its ID, so
// it differs per form and per site and a bot cannot learn one name for
// every Pannier site (ADR 0034, section 4). It looks like a field a form
// might ask for, which is what makes simple bots fill it.
func HoneypotName(id string) string {
	sum := sha256.Sum256([]byte("pannier-honeypot:" + id))
	words := []string{"website", "company", "homepage", "url", "fax", "address2"}
	return words[int(sum[0])%len(words)] + "_" + hex.EncodeToString(sum[1:3])
}

// Addresses splits a list of addresses separated by commas, semicolons or
// spaces.
func Addresses(s string) []string {
	var out []string
	for _, part := range strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ';' || r == ' ' || r == '\n' || r == '\t' }) {
		if part = strings.TrimSpace(part); part != "" {
			out = append(out, part)
		}
	}
	return out
}

// items reads a group or blocks value, as the store returns it or as it
// came from JSON.
func items(v any) []map[string]any {
	switch list := v.(type) {
	case []map[string]any:
		return list
	case []any:
		out := make([]map[string]any, 0, len(list))
		for _, it := range list {
			if m, ok := it.(map[string]any); ok {
				out = append(out, m)
			}
		}
		return out
	}
	return nil
}

func richText(v any) *RichText {
	doc, err := richtext.Decode(v)
	if err != nil || doc == nil || richtext.IsEmpty(doc) {
		return nil
	}
	return &RichText{Doc: doc, HTML: richtext.HTML(doc)}
}

func str(v any) string {
	s, _ := v.(string)
	return s
}

func boolOr(v any, fallback bool) bool {
	if b, ok := v.(bool); ok {
		return b
	}
	return fallback
}

func toInt(v any) (int, bool) {
	switch n := v.(type) {
	case int:
		return n, true
	case int64:
		return int(n), true
	case float64:
		if n == math.Trunc(n) {
			return int(n), true
		}
	case json.Number:
		if i, err := n.Int64(); err == nil {
			return int(i), true
		}
	case string:
		if i, err := strconv.Atoi(strings.TrimSpace(n)); err == nil {
			return i, true
		}
	}
	return 0, false
}

// number reads a decimal value (a string) as a JSON number, or nil.
func number(v any) any {
	switch n := v.(type) {
	case string:
		if f, err := strconv.ParseFloat(n, 64); err == nil {
			return f
		}
	case float64:
		return n
	case int64:
		return float64(n)
	case int:
		return float64(n)
	}
	return nil
}

func floatOf(v any) (float64, bool) {
	f, ok := number(v).(float64)
	return f, ok
}

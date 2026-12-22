// Package forms holds what the forms of ADR 0034 are made of without a
// database or HTTP: the collection forms.Collection (package pannier/forms)
// returns and its field blocks, the published definition a visitor's
// browser or a front end reads, compiling a definition to a
// schema.Collection and checking a submission against it, the checks on a
// form itself, the placeholders of notification subjects and the catalogue
// of the messages visitors see.
//
// It imports schema, richtext and i18n only. The store writes submissions;
// the root package serves the endpoints, the web route and the mail jobs.
// It was package pannier/forms until ADR 0054 (step 6) moved it here:
// pannier/forms, which sites import, now sits above the store and keeps
// aliases of the names sites use (Definition, Check, Messages,
// DefaultMessages, Name and the rest).
package forms

import (
	"slices"
	"strings"

	"github.com/panniercms/pannier/schema"
)

// Name is the forms collection's name. It is fixed: endpoints, hooks and
// the admin name it (ADR 0034, section 1).
const Name = "forms"

// Reserved is the name no collection may take, beside Name: the
// submissions are Pannier's own tables, not a collection.
const Reserved = "submissions"

// The fields of the collection, by name.
const (
	FieldTitle               = "title"
	FieldSlug                = "slug"
	FieldFields              = "fields"
	FieldSubmitLabel         = "submit_label"
	FieldConfirmation        = "confirmation"
	FieldConfirmationMessage = "confirmation_message"
	FieldRedirectRecord      = "redirect_record"
	FieldRedirectURL         = "redirect_url"
	FieldStatus              = "status"
	FieldClosesAt            = "closes_at"
	FieldClosedMessage       = "closed_message"
	FieldHoneypot            = "honeypot"
	// FieldCaptcha asks visitors to pass the site's captcha before the form
	// is sent (ADR 0034, section 4). Off by default; the admin shows it
	// only when the site has a provider (forms.Config.Captcha).
	FieldCaptcha       = "captcha"
	FieldRetentionDays = "retention_days"
	FieldNotifications = "notifications"
	// The confirmation to the person who sent the form (ADR 0034, section
	// 5): off by default, written by editors, values only through
	// placeholders, limited per address and per form.
	FieldSendConfirmation    = "send_confirmation"
	FieldConfirmationTo      = "confirmation_to"
	FieldConfirmationSubject = "confirmation_subject"
	FieldConfirmationBody    = "confirmation_body"
	FieldConfirmationValues  = "confirmation_include_values"
)

// The sub-fields of a notification rule.
const (
	RuleTo               = "to"
	RuleSubject          = "subject"
	RuleReplyToSubmitter = "reply_to_submitter"
	RuleIncludeValues    = "include_values"
)

// The values of the status and confirmation fields.
const (
	StatusOpen   = "open"
	StatusClosed = "closed"

	ConfirmMessage  = "message"
	ConfirmRedirect = "redirect"
)

// The block types of phase 1 (ADR 0034, section 2).
const (
	TypeText     = "text"
	TypeEmail    = "email"
	TypeTextarea = "textarea"
	TypeNumber   = "number"
	TypeSelect   = "select"
	TypeCheckbox = "checkbox"
	TypeDate     = "date"
	TypeConsent  = "consent"
	TypeMessage  = "message"
	// TypeFile is a file a visitor attaches, such as a CV (ADR 0034,
	// phase 4): judged from its bytes against an allow-list, kept on a
	// private disk, downloaded only by those who may read the submissions.
	TypeFile = "file"
)

// BlockPrefix starts the name of each field block, such as form_text:
// block names are shared by every collection of a site, and a site's own
// blocks are often called text. The definition and the API name a field's
// type without it.
const BlockPrefix = "form_"

// TypeOf is the type of a field item, as the definition names it: its
// block's name without BlockPrefix.
func TypeOf(item map[string]any) string {
	s, _ := item[schema.TypeField].(string)
	return strings.TrimPrefix(s, BlockPrefix)
}

// Types lists the block types in the order the admin offers them.
var Types = []string{TypeText, TypeEmail, TypeTextarea, TypeNumber, TypeSelect, TypeCheckbox, TypeDate, TypeConsent, TypeFile, TypeMessage}

// The sub-fields blocks share, and those of some types.
const (
	SubName         = "name"
	SubLabel        = "label"
	SubHelp         = "help"
	SubRequired     = "required"
	SubErrorMessage = "error_message"
	SubPlaceholder  = "placeholder"
	SubMaxLength    = "max_length"
	SubAutocomplete = "autocomplete"
	SubMin          = "min"
	SubMax          = "max"
	SubDecimals     = "decimals"
	SubOptions      = "options"
	SubDisplay      = "display"
	SubValue        = "value"
	SubDefault      = "default"
	SubNotInPast    = "not_in_past"
	SubText         = "text"
	// SubSensitive marks an answer such as a health question or a national
	// ID: masked in the submissions table, left out of exports unless
	// chosen, never in emails, shown only when a submission is opened (ADR
	// 0034, section 7).
	SubSensitive = "sensitive"
	// The file block's: the kinds of file it takes (names of FileTypes),
	// the largest file in bytes, and how many files.
	SubAccept   = "accept"
	SubMaxSize  = "max_size_mb"
	SubMaxFiles = "max_files"
)

// The ways a select block is shown.
const (
	DisplayDropdown   = "dropdown"
	DisplayRadio      = "radio"
	DisplayCheckboxes = "checkboxes"
)

// Limits on a form and its answers (ADR 0034, sections 2 and 4).
const (
	MaxFields          = 100
	MaxOptions         = 200
	MaxNameLength      = 63
	DefaultTextMax     = 200
	MaxTextMax         = 1000
	DefaultTextareaMax = 5000
	MaxTextareaMax     = 20000
	MaxDecimals        = 4
	// DefaultValueMax is the most characters of a value without a
	// max_length of its own.
	DefaultValueMax = 1000
	// DefaultRetention is a new form's retention, in days; MinRetention and
	// MaxRetention bound what an editor may choose. An empty retention keeps
	// submissions until someone deletes them.
	DefaultRetention = 180
	MinRetention     = 30
	MaxRetention     = 3650
	MaxRules         = 10
	MaxRecipients    = 20
	// MaxSubject is the most characters of a subject or a Reply-To name
	// once placeholders are filled (section 5).
	MaxSubject = 200
)

// Limits on files (ADR 0034, phase 4). The site's own limits are
// forms.Config.MaxFileSize, forms.Config.MaxUpload and
// forms.RateLimits.FileBytesPerFormDay; these are their defaults.
const (
	// DefaultFileSize is a file field's largest file when it names none.
	DefaultFileSize = 5 << 20
	// DefaultMaxFileSize is the largest file any field may take.
	DefaultMaxFileSize = 20 << 20
	// DefaultMaxUpload is the most bytes of files one submission may send.
	DefaultMaxUpload = 25 << 20
	// DefaultFileBytesPerFormDay is the most bytes of files one form
	// stores in a day.
	DefaultFileBytesPerFormDay = 1 << 30
	// MaxFilesPerField is the most files one field may take.
	MaxFilesPerField = 5
	// MaxFileFields is the most file fields one form may have.
	MaxFileFields = 5
)

// Autocompletes are the autocomplete tokens a text block may name: the
// HTML tokens for a person's name, contact details and address, which let
// a browser fill the field and assistive technology name its purpose
// (WCAG 1.3.5).
var Autocompletes = []string{
	"name", "given-name", "family-name", "nickname", "organization", "organization-title",
	"tel", "street-address", "address-line1", "address-line2", "address-level2", "address-level1",
	"postal-code", "country-name", "url", "username", "bday",
}

// Collection returns a new forms collection. With localized, the text a
// visitor reads (the title, the submit label, the messages, the redirect
// address and the list of fields as a whole) has a value per locale
// (ADR 0034, section 9).
func Collection(localized bool) *schema.Collection {
	loc := func(options ...schema.Option) []schema.Option {
		if localized {
			options = append(options, schema.Localized)
		}
		return options
	}
	confirmMessage := schema.When(schema.Eq(FieldConfirmation, ConfirmMessage))
	confirmRedirect := schema.When(schema.Eq(FieldConfirmation, ConfirmRedirect))
	confirm := schema.When(schema.Eq(FieldSendConfirmation, true))
	return &schema.Collection{
		Name:       Name,
		Label:      "Forms",
		Singular:   "Form",
		Drafts:     true,
		TitleField: FieldTitle,
		FirstTab:   "Questions",
		Fields: []*schema.Field{
			schema.Text(FieldTitle, loc(schema.Required, schema.Max(200), schema.Label("Title"),
				schema.Help("The form's name in the admin; a page may show it as a heading."))...),
			schema.Slug(FieldSlug, FieldTitle, schema.Required, schema.Unique, schema.Max(MaxNameLength), schema.Label("Handle"), schema.Sidebar, schema.UsedInCode,
				schema.Help("What the site's code asks for, such as contact. Changing it takes the form off pages that ask for the old handle.")),
			schema.Blocks(FieldFields, Blocks(), loc(schema.Label("Fields"), schema.MaxItems(MaxFields),
				schema.Help("The questions, in order. Each field's name is the key its answer is stored under."))...),
			schema.Text(FieldSubmitLabel, loc(schema.Max(60), schema.Label("Button label"),
				schema.Help("The text of the send button. Leave empty for Send, in the visitor's language."))...),
			schema.Select(FieldConfirmation, []string{ConfirmMessage, ConfirmRedirect}, schema.Required, schema.Default(ConfirmMessage),
				schema.Label("After sending"), schema.Tab("After sending"),
				schema.Help("Show a message in place of the form, or take the visitor to another page.")),
			schema.RichText(FieldConfirmationMessage, loc(schema.Label("Message"), schema.Tab("After sending"), confirmMessage,
				schema.Help("Shown in place of the form once it is sent."))...),
			schema.Link(FieldRedirectRecord, schema.LinkKinds(schema.LinkRecord), schema.Label("Page"), schema.Tab("After sending"), confirmRedirect,
				schema.Help("The page to show once the form is sent.")),
			schema.URL(FieldRedirectURL, loc(schema.Label("Address"), schema.Tab("After sending"), confirmRedirect,
				schema.Help("An address to go to once the form is sent, when no page is chosen."))...),
			schema.RichText(FieldClosedMessage, loc(schema.Label("Message when closed"), schema.Tab("After sending"), schema.Section("When the form is closed"),
				schema.Help("Shown in place of the form while it is closed."))...),
			schema.Group(FieldNotifications, []*schema.Field{
				schema.Text(RuleTo, schema.Required, schema.Max(1000), schema.Label("To"),
					schema.Help("One or more email addresses, separated by commas.")),
				schema.Text(RuleSubject, schema.Max(MaxSubject), schema.Label("Subject"),
					schema.Help("Leave empty for New submission: {form}. {form}, {site}, {date} and a field's name in braces, such as {email}, are replaced.")),
				schema.Boolean(RuleReplyToSubmitter, schema.Default(true), schema.Label("Reply to the sender"), schema.Half,
					schema.Help("Replies go to the address in the form's first email field.")),
				schema.Boolean(RuleIncludeValues, schema.Default(true), schema.Label("Include the answers"), schema.Half),
			}, schema.Private, schema.Label("Email notifications"), schema.Tab("Notifications"), schema.MaxItems(MaxRules),
				schema.Help("Who is emailed when someone sends the form. Each rule is one email.")),
			schema.Boolean(FieldSendConfirmation, schema.Private, schema.Label("Email the sender a confirmation"), schema.Tab("Notifications"),
				schema.Section("Confirmation to the sender"),
				schema.Help("Off by default. At most 3 an hour go to one address and 100 an hour from one form, and none for spam.")),
			schema.Text(FieldConfirmationTo, schema.Private, schema.Max(MaxNameLength), schema.Label("Email field"), schema.Tab("Notifications"), confirm,
				schema.Help("The name of the form's email field to send to, such as email. Leave empty for the first email field.")),
			schema.Text(FieldConfirmationSubject, loc(schema.Private, schema.Max(MaxSubject), schema.Label("Subject"), schema.Tab("Notifications"), confirm,
				schema.Help("Leave empty for We received your message, in the sender's language. {form}, {site}, {date} and a field's name in braces are replaced."))...),
			schema.RichText(FieldConfirmationBody, loc(schema.Private, schema.Label("Message"), schema.Tab("Notifications"), confirm,
				schema.Help("What the email says. The same placeholders are replaced; the answers are added below it when included."))...),
			schema.Boolean(FieldConfirmationValues, schema.Private, schema.Label("Include the answers"), schema.Tab("Notifications"), confirm,
				schema.Help("Off by default. Sensitive answers are never included.")),
			schema.Select(FieldStatus, []string{StatusOpen, StatusClosed}, schema.Required, schema.Default(StatusOpen), schema.Label("Status"), schema.Sidebar,
				schema.Help("A closed form is still shown, with its closed message, and takes no submissions.")),
			schema.DateTime(FieldClosesAt, schema.Label("Closes at"), schema.Sidebar,
				schema.Help("Close the form at this time without an edit.")),
			schema.Boolean(FieldHoneypot, schema.Default(true), schema.Label("Spam trap"), schema.Sidebar,
				schema.Help("A hidden field people never see; a submission that fills it is kept as spam for 30 days.")),
			schema.Boolean(FieldCaptcha, schema.Label("Captcha"), schema.Sidebar,
				schema.Help("Visitors confirm they are not a robot before the form is sent.")),
			schema.Integer(FieldRetentionDays, schema.Default(int64(DefaultRetention)), schema.Private, schema.Label("Keep submissions for (days)"), schema.Sidebar,
				schema.Help("From 30 to 3,650 days. Leave empty to keep them until someone deletes them.")),
		},
		Columns: []string{FieldSlug, FieldStatus},
	}
}

// Blocks returns the field blocks of phases 1 and 4, each with the shared
// sub-fields first (ADR 0034, section 2). The message block has no answer,
// so it has only its text.
func Blocks() []*schema.Block {
	common := func(more ...*schema.Field) []*schema.Field {
		return append([]*schema.Field{
			schema.Text(SubName, schema.Required, schema.Max(MaxNameLength), schema.Label("Name"), schema.Half,
				schema.Help("The key the answer is stored under: lower-case letters, digits and underscores, starting with a letter. It cannot change once the form has submissions.")),
			schema.Text(SubLabel, schema.Required, schema.Max(300), schema.Label("Label"), schema.Half),
			schema.Text(SubHelp, schema.Max(300), schema.Label("Help"), schema.Help("Shown under the field.")),
			schema.Boolean(SubRequired, schema.Label("Required"), schema.Half),
			schema.Text(SubErrorMessage, schema.Max(200), schema.Label("Error message"), schema.Half,
				schema.Help("Replaces the usual message when the answer is missing or wrong.")),
			schema.Boolean(SubSensitive, schema.Label("Sensitive"),
				schema.Help("For answers such as a health question or an ID number: masked in the table, left out of exports unless chosen, never in emails.")),
		}, more...)
	}
	placeholder := schema.Text(SubPlaceholder, schema.Max(200), schema.Label("Placeholder"),
		schema.Help("An example shown in the empty field. It is not a label."))
	return []*schema.Block{
		{Name: BlockPrefix + TypeText, Label: "Text", Help: "One line of text, such as a name.", Fields: common(
			placeholder,
			schema.Integer(SubMaxLength, schema.Label("Most characters"), schema.Half, schema.Help("Up to 1,000; 200 when empty.")),
			schema.Select(SubAutocomplete, Autocompletes, schema.Label("Autofill"), schema.Half,
				schema.Help("What the browser may fill in, such as name or tel.")),
		)},
		{Name: BlockPrefix + TypeEmail, Label: "Email", Help: "An email address.", Fields: common(placeholder)},
		{Name: BlockPrefix + TypeTextarea, Label: "Paragraph", Help: "Several lines of text, such as a message.", Fields: common(
			placeholder,
			schema.Integer(SubMaxLength, schema.Label("Most characters"), schema.Help("Up to 20,000; 5,000 when empty.")),
		)},
		{Name: BlockPrefix + TypeNumber, Label: "Number", Help: "A number, whole or with decimals.", Fields: common(
			schema.Decimal(SubMin, MaxDecimals, schema.Label("Smallest"), schema.Half),
			schema.Decimal(SubMax, MaxDecimals, schema.Label("Largest"), schema.Half),
			schema.Integer(SubDecimals, schema.Label("Digits after the point"), schema.Help("From 0 to 4; 0 for whole numbers.")),
		)},
		{Name: BlockPrefix + TypeSelect, Label: "Choice", Help: "One of several options, or several with checkboxes.", Fields: common(
			schema.Select(SubDisplay, []string{DisplayDropdown, DisplayRadio, DisplayCheckboxes}, schema.Default(DisplayDropdown), schema.Label("Show as"),
				schema.Help("A list to open, radio buttons, or checkboxes to choose several.")),
			schema.Group(SubOptions, []*schema.Field{
				schema.Text(SubValue, schema.Required, schema.Max(100), schema.Label("Value"), schema.Half,
					schema.Help("What is stored, such as sales.")),
				schema.Text(SubLabel, schema.Required, schema.Max(200), schema.Label("Label"), schema.Half),
			}, schema.Required, schema.Label("Options"), schema.MaxItems(MaxOptions)),
		)},
		{Name: BlockPrefix + TypeCheckbox, Label: "Checkbox", Help: "One box to tick. Required means it must be ticked.", Fields: common(
			schema.Boolean(SubDefault, schema.Label("Ticked to start with")),
		)},
		{Name: BlockPrefix + TypeDate, Label: "Date", Help: "A calendar date.", Fields: common(
			schema.Date(SubMin, schema.Label("Earliest"), schema.Half),
			schema.Date(SubMax, schema.Label("Latest"), schema.Half),
			schema.Boolean(SubNotInPast, schema.Label("Not in the past")),
		)},
		{Name: BlockPrefix + TypeConsent, Label: "Consent", Help: "A box to tick to agree to something, such as the privacy policy. Never ticked to start with.", Fields: common(
			schema.RichText(SubText, schema.Required, schema.Label("Text"),
				schema.Help("What the visitor agrees to, such as I agree to the privacy policy, with a link.")),
		)},
		{Name: BlockPrefix + TypeFile, Label: "File", Help: "A file to attach, such as a CV. Files come from strangers: they are kept on a private disk and only downloaded, never opened on the server.", Fields: common(
			schema.Select(SubAccept, FileTypes, schema.Many, schema.Default(slices.Clone(FileTypes)), schema.Label("Types"),
				schema.Help("The kinds of file visitors may send, judged from each file's content.")),
			schema.Integer(SubMaxSize, schema.Label("Largest file (MB)"), schema.Half,
				schema.Help("5 MB when empty; at most the site's own limit, 20 MB unless it sets another.")),
			schema.Integer(SubMaxFiles, schema.Label("Most files"), schema.Half, schema.Help("From 1 to 5; 1 when empty.")),
		)},
		{Name: BlockPrefix + TypeMessage, Label: "Text between questions", Help: "A paragraph between questions, with no answer.", Fields: []*schema.Field{
			schema.RichText(SubText, schema.Required, schema.Label("Text")),
		}},
	}
}

package forms

import (
	"cmp"
	"fmt"
	"html/template"
	"slices"
	"strings"

	"go.laravel.com/validation"

	internalforms "github.com/panniercms/pannier/internal/forms"
)

// Form is a published form, ready for the pannier::form view: its
// definition in one language, with what the site's own page needs to post
// it to Pannier's web route. Get one with Pannier.Forms().Get, or the form
// view function. The fields of Form and Control are public API: an
// application that copies pannier::form reads them.
type Form struct {
	Definition
	// Fields are the form's fields, ready for pannier::field.
	Fields []Control
	// Action is where the form posts: Pannier's web route.
	Action string
	// Bag is the error bag of the form's errors and old input: the view
	// reads them with {{error .Name .Bag}}.
	Bag string
	// Anchor is the id of the form's element on the page; Pannier sends the
	// visitor back to it after a submit. Every other id of the form starts
	// with it.
	Anchor string
	// Instance counts the copies of this form on the page, from 1: the
	// form view function gives the second copy 2, and so on, so the same
	// form can appear twice on one page (in the page and in its footer).
	Instance int
	// Key names this copy of the form on the page: its slug, with "--2",
	// "--3" for later copies (a slug never holds "--"). Anchor and Bag are
	// "pannier-form-" and Key; the confirmation's flash holds Key.
	Key string
	// Idempotency is a random key per page view, so a double click sends
	// one submission.
	Idempotency string
	// Closed says the form takes no submissions now; the view shows its
	// closed message.
	Closed bool

	view internalforms.View
}

// CaptchaID is the id of the form's captcha, which the list of errors
// links to.
func (f *Form) CaptchaID() string { return f.FieldID(internalforms.CaptchaKey) }

// CaptchaScript is the address of Pannier's captcha script, which draws a
// built-in provider's widget.
func (f *Form) CaptchaScript() string { return f.view.Script }

// FilesScript is the address of Pannier's script that checks the size and
// number of files before a form with a file field is sent (ADR 0034,
// phase 4). The form works without it: the server checks them again.
func (f *Form) FilesScript() string { return f.view.FilesScript }

// MaxUpload is how many bytes of files the form takes in all: its file
// fields' limits together, capped at forms.Config.MaxUpload.
func (f *Form) MaxUpload() int64 {
	n, _ := f.UploadLimit(f.view.MaxFileSize, f.view.MaxUpload)
	return n
}

// FilesTooLarge is the message the files script shows when the files
// chosen are larger than MaxUpload together.
func (f *Form) FilesTooLarge() string {
	return f.Text(MsgFilesTotal, "size", internalforms.FormatSize(f.MaxUpload()))
}

// CaptchaInvisible says the captcha draws no box (reCAPTCHA v3): the view
// says the form checks when it is sent.
func (f *Form) CaptchaInvisible() bool {
	return f.Captcha != nil && f.Captcha.Provider == "recaptcha-v3"
}

// Text returns a visitor message in the form's language, such as
// {{.Text "send"}} (see DefaultMessages for the keys).
func (f *Form) Text(key string, params ...any) string {
	return f.view.Messages.Text(f.view.Chain, key, params...)
}

// Button is the submit button's label: the form's own, or "Send" in the
// visitor's language.
func (f *Form) Button() string { return cmp.Or(f.SubmitLabel, f.Text(MsgSend)) }

// ProblemCount is the sentence above the list of errors, such as
// "2 answers need your attention:".
func (f *Form) ProblemCount(errs validation.Errors) string {
	return f.Text(MsgProblemCount, "count", len(errs))
}

// FieldID returns the id of the input of the field name, for the links of
// the list of errors.
func (f *Form) FieldID(name string) string { return f.Anchor + "-" + name }

// FieldLabel returns the label of the field name, for the list of
// errors, or name itself.
func (f *Form) FieldLabel(name string) string {
	if name == internalforms.CaptchaKey {
		return f.Text(MsgCaptchaLabel)
	}
	if q := f.Field(name); q != nil && q.Label != "" {
		return q.Label
	}
	return name
}

// FirstError returns the name of the first field with an error, which the
// view gives autofocus.
func (f *Form) FirstError(errs validation.Errors) string {
	if len(errs) == 0 {
		return ""
	}
	return errs[0].Field
}

// Control is one field of a Form, ready for pannier::field.
type Control struct {
	Field
	// ID is the input's id; HelpID and ErrorID the ids of its help and
	// error text, which aria-describedby names.
	ID, HelpID, ErrorID string
	// Bag is the form's error bag.
	Bag string
	// form is the Form the control belongs to, which gives its messages.
	form *Form
}

// Text returns a visitor message in the form's language.
func (f Control) Text(key string, params ...any) string { return f.form.Text(key, params...) }

// InputType is the type attribute of a one-line input.
func (f Control) InputType() string {
	switch f.Type {
	case TypeEmail:
		return "email"
	case TypeNumber:
		return "text"
	case TypeDate:
		return "date"
	}
	return "text"
}

// InputMode is the inputmode attribute: numeric or decimal for numbers.
func (f Control) InputMode() string {
	if f.Type != TypeNumber {
		return ""
	}
	if f.Decimals > 0 {
		return "decimal"
	}
	return "numeric"
}

// AutoComplete is the autocomplete attribute: the field's own, "email"
// for an email field.
func (f Control) AutoComplete() string {
	if f.Type == TypeEmail && f.Autocomplete == "" {
		return "email"
	}
	return f.Autocomplete
}

// DateMin and DateMax are a date field's bounds, for the min and max
// attributes.
func (f Control) DateMin() string {
	s, _ := f.Min.(string)
	return s
}

// DateMax: see DateMin.
func (f Control) DateMax() string {
	s, _ := f.Max.(string)
	return s
}

// Limit is the sentence under a text input with a limit, such as "At most
// 200 characters.", or "".
func (f Control) Limit() string {
	if f.MaxLength == 0 || f.Type != TypeTextarea {
		return ""
	}
	return f.Text(MsgCharactersLimit, "count", f.MaxLength)
}

// Describedby lists the ids aria-describedby names: the help, and the
// error when there is one.
func (f Control) Describedby(hasError bool) string {
	var ids []string
	if f.Help != "" || f.Limit() != "" || f.IsFile() {
		ids = append(ids, f.HelpID)
	}
	if hasError {
		ids = append(ids, f.ErrorID)
	}
	return strings.Join(ids, " ")
}

// FileMaxSize is the largest file a file field takes: its own limit, at
// most forms.Config.MaxFileSize.
func (f Control) FileMaxSize() int64 {
	if m := f.form.view.MaxFileSize; m > 0 && m < f.MaxSize {
		return m
	}
	return f.MaxSize
}

// FileHelp is the sentence under a file input that names the types it
// takes and their size, such as "PDF, DOCX, at most 5 MB.", or for more
// than one file "Up to 3 files: JPEG, PNG, at most 5 MB each."
func (f Control) FileHelp() string {
	types, size := internalforms.FileLabels(f.Accept), internalforms.FormatSize(f.FileMaxSize())
	if f.MaxFiles > 1 {
		return f.Text(MsgFileHelpMany, "count", f.MaxFiles, "types", types, "size", size)
	}
	return f.Text(MsgFileHelp, "types", types, "size", size)
}

// FileTooLarge and FileTooMany are the messages the files script shows for
// a file over FileMaxSize and for more files than the field takes.
func (f Control) FileTooLarge() string {
	return f.Text(MsgFileSize, "size", internalforms.FormatSize(f.FileMaxSize()))
}

// FileTooMany: see FileTooLarge.
func (f Control) FileTooMany() string { return f.Text(MsgFileCount, "count", f.MaxFiles) }

// ChosenBefore reports whether the visitor had chosen a file for this field
// in a submit that came back with errors, which flash names: the ids of
// the file inputs that held files, as pannier::form reads them from the
// session's "pannier_form_files". A browser cannot put a file back in an
// input, so the view asks for it again.
func (f Control) ChosenBefore(flash string) bool {
	return f.IsFile() && f.ID != "" && slices.Contains(strings.Fields(flash), f.ID)
}

// IsChoice, IsBox, IsLong, IsText and IsMessage pick the markup of a field,
// with IsFile, which Field gives.
func (f Control) IsChoice() bool { return f.Type == TypeSelect }
func (f Control) IsBox() bool {
	return f.Type == TypeCheckbox || f.Type == TypeConsent
}
func (f Control) IsLong() bool    { return f.Type == TypeTextarea }
func (f Control) IsMessage() bool { return f.Type == TypeMessage }
func (f Control) IsText() bool {
	return !f.IsChoice() && !f.IsBox() && !f.IsLong() && !f.IsMessage() && !f.IsFile()
}

// Shown is a choice's display: dropdown, radio or checkboxes.
func (f Control) Shown() string { return f.Display }

// Checked reports whether a box starts ticked.
func (f Control) Checked() bool { return f.Type == TypeCheckbox && f.Default }

// OptionID is the id of a radio button or checkbox of the option at i.
func (f Control) OptionID(i int) string { return fmt.Sprintf("%s-%d", f.ID, i) }

// TextHTML is a consent's or message's text as HTML.
func (f Control) TextHTML() template.HTML {
	if f.Field.Text == nil {
		return ""
	}
	return f.Field.Text.HTML
}

func init() {
	internalforms.Attach = func(form any, v internalforms.View) {
		f := form.(*Form)
		f.view = v
		for i := range f.Fields {
			f.Fields[i].form = f
		}
	}
}

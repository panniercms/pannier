package pannier

import (
	"github.com/panniercms/pannier/forms"
	"github.com/panniercms/pannier/schema"
)

// The forms' names before they moved to package pannier/forms (ADR 0054,
// step 6). They go in the next release. go fix -inline ./... rewrites a
// site's uses of them, but LocalizedForms, a variable, which it leaves
// alone: write forms.Localized instead. FormsService, SendSubmissionMail,
// Pannier.Forms and Pannier.PruneSubmissions keep their names. See
// docs/upgrading.md.

// Forms returns the forms collection.
//
// Deprecated: use forms.Collection.
//
//go:fix inline
func Forms(options ...forms.CollectionOption) *schema.Collection {
	return forms.Collection(options...)
}

// FormsOption changes the collection Forms returns.
//
// Deprecated: use forms.CollectionOption.
//
//go:fix inline
type FormsOption = forms.CollectionOption

// LocalizedForms gives each language its own title, button, messages and
// list of fields.
//
// Deprecated: use forms.Localized. go fix does not rewrite a variable.
var LocalizedForms = forms.Localized

// FormsCollection is the name of the forms collection.
//
// Deprecated: use forms.Name.
//
//go:fix inline
const FormsCollection = forms.Name

// FormDefinition is a published form as a front end reads it.
//
// Deprecated: use forms.Definition.
//
//go:fix inline
type FormDefinition = forms.Definition

// FormsConfig sets how forms take submissions.
//
// Deprecated: use forms.Config.
//
//go:fix inline
type FormsConfig = forms.Config

// FormRateLimits are the limits on submissions.
//
// Deprecated: use forms.RateLimits.
//
//go:fix inline
type FormRateLimits = forms.RateLimits

// Form is a published form, ready for the pannier::form view.
//
// Deprecated: use forms.Form.
//
//go:fix inline
type Form = forms.Form

// FormField is one field of a Form, ready for pannier::field.
//
// Deprecated: use forms.Control.
//
//go:fix inline
type FormField = forms.Control

// Captcha is a captcha provider.
//
// Deprecated: use forms.CaptchaProvider.
//
//go:fix inline
type Captcha = forms.CaptchaProvider

// Turnstile is Cloudflare Turnstile.
//
// Deprecated: use forms.Turnstile.
//
//go:fix inline
type Turnstile = forms.Turnstile

// HCaptcha is hCaptcha.
//
// Deprecated: use forms.HCaptcha.
//
//go:fix inline
type HCaptcha = forms.HCaptcha

// ReCAPTCHA is Google reCAPTCHA.
//
// Deprecated: use forms.ReCAPTCHA.
//
//go:fix inline
type ReCAPTCHA = forms.ReCAPTCHA

// CaptchaError is a provider that could not answer, or answered that the
// site's own settings are wrong.
//
// Deprecated: use forms.CaptchaError.
//
//go:fix inline
type CaptchaError = forms.CaptchaError

// The providers' verification endpoints.
const (
	// Deprecated: use forms.TurnstileVerifyURL.
	//
	//go:fix inline
	TurnstileVerifyURL = forms.TurnstileVerifyURL
	// Deprecated: use forms.HCaptchaVerifyURL.
	//
	//go:fix inline
	HCaptchaVerifyURL = forms.HCaptchaVerifyURL
	// Deprecated: use forms.ReCAPTCHAVerifyURL.
	//
	//go:fix inline
	ReCAPTCHAVerifyURL = forms.ReCAPTCHAVerifyURL
)

// ConfirmationEmail is what pannier::mails.confirmation shows.
//
// Deprecated: use forms.ConfirmationEmail.
//
//go:fix inline
type ConfirmationEmail = forms.ConfirmationEmail

// SubmissionEmail is what pannier::mails.submission shows.
//
// Deprecated: use forms.SubmissionEmail.
//
//go:fix inline
type SubmissionEmail = forms.SubmissionEmail

// SubmissionAnswer is one question and its answer, as text.
//
// Deprecated: use forms.Answer.
//
//go:fix inline
type SubmissionAnswer = forms.Answer

// PersonExport is a subject access request's answer.
//
// Deprecated: use forms.PersonExport.
//
//go:fix inline
type PersonExport = forms.PersonExport

// PersonSubmission is one submission of an export by person.
//
// Deprecated: use forms.PersonSubmission.
//
//go:fix inline
type PersonSubmission = forms.PersonSubmission

// The defaults of FormsConfig.
const (
	// Deprecated: use forms.DefaultMaxBody.
	//
	//go:fix inline
	DefaultFormMaxBody = forms.DefaultMaxBody
	// Deprecated: use forms.DefaultPath.
	//
	//go:fix inline
	DefaultFormsPath = forms.DefaultPath
)

// FormsPruneTask names the scheduled task that applies the submissions'
// retention; its name does not change.
//
// Deprecated: use forms.PruneTask.
//
//go:fix inline
const FormsPruneTask = forms.PruneTask

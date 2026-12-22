package forms

import (
	internalforms "github.com/panniercms/pannier/internal/forms"
)

// The names of package forms that Pannier's own code shares with sites:
// a published form's definition, the checks of a submission and the
// messages visitors see. They are the names sites used before ADR 0054
// (step 6) moved the rest of the package into Pannier's internal code, and
// keep their meaning; see that package's documentation for the fields.

// Name is the forms collection's name. It is fixed: endpoints, hooks and
// the admin name it (ADR 0034, section 1).
const Name = internalforms.Name

// Definition is a published form as a visitor's browser or a front end
// reads it, in one locale: everything needed to render the form and
// nothing private (ADR 0034, section 8). Its JSON is the answer of GET
// /api/v1/forms/{slug}/definition; the fields marked json:"-" are for
// Pannier's own use (the submit handler and the mail jobs), never sent.
// Read one with Pannier.Forms().Definition.
type Definition = internalforms.Definition

// Field is one question of a form, or a message between questions.
type Field = internalforms.Field

// Option is one choice of a select field: the value stored, and its label.
type Option = internalforms.Option

// Captcha names the captcha a form asks for, as a front end needs it to
// draw the provider's widget: the provider, the public site key, and the
// key the widget's token is sent under. The provider a site configures is
// a CaptchaProvider.
type Captcha = internalforms.Captcha

// Confirmation is what follows a successful submit: a message, or a
// redirect to an address.
type Confirmation = internalforms.Confirmation

// ConfirmEmail is a form's confirmation to the person who sent it (ADR
// 0034, section 5), as editors wrote it.
type ConfirmEmail = internalforms.ConfirmEmail

// Notification is a rule for emailing editors when someone sends the form.
type Notification = internalforms.Notification

// RichText is rich text as the document and as HTML, so a front end may
// render either.
type RichText = internalforms.RichText

// Check says how Definition.Validate checks a submission: its time, and
// the messages with the visitor's locale and its fallbacks.
type Check = internalforms.Check

// Errors are a submission's problems, in the order of the form's fields.
type Errors = internalforms.Errors

// Problem is a field's messages, in the visitor's language.
type Problem = internalforms.Problem

// Messages holds visitor messages by locale code and key. Config.Messages
// adds to or overrides DefaultMessages.
type Messages = internalforms.Messages

// DefaultMessages are the messages Pannier ships, in the admin's
// languages. Change them with Config.Messages.
var DefaultMessages = internalforms.DefaultMessages

// The values of a definition's status and of its confirmation's type.
const (
	StatusOpen      = internalforms.StatusOpen
	StatusClosed    = internalforms.StatusClosed
	ConfirmMessage  = internalforms.ConfirmMessage
	ConfirmRedirect = internalforms.ConfirmRedirect
)

// The types of a form's fields (Field.Type).
const (
	TypeText     = internalforms.TypeText
	TypeEmail    = internalforms.TypeEmail
	TypeTextarea = internalforms.TypeTextarea
	TypeNumber   = internalforms.TypeNumber
	TypeSelect   = internalforms.TypeSelect
	TypeCheckbox = internalforms.TypeCheckbox
	TypeDate     = internalforms.TypeDate
	TypeConsent  = internalforms.TypeConsent
	TypeMessage  = internalforms.TypeMessage
	// TypeFile is a file a visitor attaches (ADR 0034, phase 4).
	TypeFile = internalforms.TypeFile
)

// The kinds of file a file field may take (Field.Accept): the allow-list,
// judged from each file's bytes.
const (
	FilePDF  = internalforms.FilePDF
	FilePNG  = internalforms.FilePNG
	FileJPEG = internalforms.FileJPEG
	FileWebP = internalforms.FileWebP
	FileText = internalforms.FileText
	FileDOCX = internalforms.FileDOCX
	FileODT  = internalforms.FileODT
)

// The ways a select field is shown (Field.Display).
const (
	DisplayDropdown   = internalforms.DisplayDropdown
	DisplayRadio      = internalforms.DisplayRadio
	DisplayCheckboxes = internalforms.DisplayCheckboxes
)

// The keys of the visitor messages, for Config.Messages and Form.Text.
const (
	MsgRequired           = internalforms.MsgRequired
	MsgChoose             = internalforms.MsgChoose
	MsgTick               = internalforms.MsgTick
	MsgConsent            = internalforms.MsgConsent
	MsgEmail              = internalforms.MsgEmail
	MsgMax                = internalforms.MsgMax
	MsgNumber             = internalforms.MsgNumber
	MsgWhole              = internalforms.MsgWhole
	MsgDecimals           = internalforms.MsgDecimals
	MsgAtLeast            = internalforms.MsgAtLeast
	MsgAtMost             = internalforms.MsgAtMost
	MsgDate               = internalforms.MsgDate
	MsgDateFrom           = internalforms.MsgDateFrom
	MsgDateUntil          = internalforms.MsgDateUntil
	MsgNotInPast          = internalforms.MsgNotInPast
	MsgInvalid            = internalforms.MsgInvalid
	MsgUnknown            = internalforms.MsgUnknown
	MsgMore               = internalforms.MsgMore
	MsgClosed             = internalforms.MsgClosed
	MsgTooMany            = internalforms.MsgTooMany
	MsgOrigin             = internalforms.MsgOrigin
	MsgSend               = internalforms.MsgSend
	MsgRequiredMark       = internalforms.MsgRequiredMark
	MsgProblem            = internalforms.MsgProblem
	MsgProblemCount       = internalforms.MsgProblemCount
	MsgThanks             = internalforms.MsgThanks
	MsgSelectPrompt       = internalforms.MsgSelectPrompt
	MsgSubmitted          = internalforms.MsgSubmitted
	MsgHoneypotLabel      = internalforms.MsgHoneypotLabel
	MsgCharactersLimit    = internalforms.MsgCharactersLimit
	MsgSummaryItem        = internalforms.MsgSummaryItem
	MsgCaptchaLabel       = internalforms.MsgCaptchaLabel
	MsgCaptchaMissing     = internalforms.MsgCaptchaMissing
	MsgCaptchaFailed      = internalforms.MsgCaptchaFailed
	MsgCaptchaUnavailable = internalforms.MsgCaptchaUnavailable
	MsgCaptchaScript      = internalforms.MsgCaptchaScript
	MsgCaptchaInvisible   = internalforms.MsgCaptchaInvisible
	MsgFileRequired       = internalforms.MsgFileRequired
	MsgFileType           = internalforms.MsgFileType
	MsgFileName           = internalforms.MsgFileName
	MsgFileRefused        = internalforms.MsgFileRefused
	MsgFileSize           = internalforms.MsgFileSize
	MsgFileCount          = internalforms.MsgFileCount
	MsgFilesTotal         = internalforms.MsgFilesTotal
	MsgFileBudget         = internalforms.MsgFileBudget
	MsgFileHelp           = internalforms.MsgFileHelp
	MsgFileHelpMany       = internalforms.MsgFileHelpMany
	MsgFileAgain          = internalforms.MsgFileAgain
)

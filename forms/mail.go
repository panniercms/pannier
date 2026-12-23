package forms

import (
	"context"
	"html/template"
	"time"

	"go.laravel.com/mail"

	"github.com/panniercms/pannier/internal/brand"
	"github.com/panniercms/pannier/internal/store"
)

// SubmissionEmail is what pannier::mails.submission shows, the email that
// tells editors of a submission: every sentence already in the
// recipient's language, and the answers as text, which the view escapes.
type SubmissionEmail struct {
	Subject string
	Heading string
	Intro   string
	// Answers are the questions with their answers, when the rule includes
	// them; NoValues says why not otherwise.
	Answers  []Answer
	NoValues string
	Page     string
	Button   string
	URL      string
	Footer   string
}

// Answer is one question and its answer, as text.
type Answer struct {
	Label string
	Value string
}

// Build renders pannier::mails.submission.
func (e SubmissionEmail) Build(ctx context.Context) mail.Message {
	return mail.Message{Subject: e.Subject, View: brand.Slug + "::mails.submission", Data: e}
}

// ConfirmationEmail is what pannier::mails.confirmation shows, the
// confirmation to the person who sent a form (ADR 0034, section 5): the
// editor's message with its placeholders filled and escaped, and the
// answers as text when the form includes them.
type ConfirmationEmail struct {
	Subject string
	// Body is the editor's rich text as HTML: values from the submission
	// were put into its text before it was rendered, so they are escaped.
	Body    template.HTML
	Answers []Answer
	Footer  string
}

// Build renders pannier::mails.confirmation.
func (e ConfirmationEmail) Build(ctx context.Context) mail.Message {
	return mail.Message{Subject: e.Subject, View: brand.Slug + "::mails.confirmation", Data: e}
}

// PersonExport is a subject access request's answer: every submission
// chosen, with its form, and the email log rows that name the address
// (ADR 0034, section 7).
type PersonExport struct {
	Email       string             `json:"email"`
	ExportedAt  time.Time          `json:"exported_at"`
	Submissions []PersonSubmission `json:"submissions"`
	// Emails are the email log's rows that name the address (ADR 0035),
	// when the exporter may read the log.
	Emails []any `json:"emails,omitempty"`
}

// PersonSubmission is one submission of an export by person.
type PersonSubmission struct {
	store.Submission
	FormTitle string `json:"form_title"`
	FormSlug  string `json:"form_slug"`
}

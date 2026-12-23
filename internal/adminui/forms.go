package adminui

import (
	"context"

	"go.laravel.com/web"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/internal/store"
)

// Forms is what the admin needs of the forms of ADR 0034 that the pannier
// package has: queuing an email of a submission again, the list of forms,
// and Find a person with its export and erasure.
type Forms interface {
	// Resend queues a submission's email again (Send again), as p.
	Resend(ctx context.Context, p access.Principal, mailID string) error
	// MailReady reports whether mail is set up.
	MailReady(ctx context.Context) bool
	// Captcha names the site's captcha provider for people, such as
	// "Cloudflare Turnstile", or "" when it has none: the form's captcha
	// box is shown only with one (ADR 0034, phase 3).
	Captcha() string
	// Forms lists every form, working copies included, by title.
	Forms(ctx context.Context) ([]FormInfo, error)
	// FindPerson finds a person's submissions by email address in the forms
	// p may read.
	FindPerson(ctx context.Context, p access.Principal, email string) (Person, error)
	// ExportPerson returns the submissions ids, chosen from what FindPerson
	// found, as the JSON of a subject access request.
	ExportPerson(ctx context.Context, p access.Principal, email string, ids []string) (any, error)
	// ErasePerson erases the submissions ids and the email log rows that
	// name email, with a note.
	ErasePerson(ctx context.Context, p access.Principal, email string, ids []string, note string) (store.Erased, error)
	// DownloadFile answers a download of a file a visitor sent with a
	// submission, for p, who needs read on its form's submissions (ADR
	// 0034, phase 4).
	DownloadFile(r *web.Request, p access.Principal, submissionID, fileID string) (*web.Response, error)
}

// FormInfo names a form.
type FormInfo struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	Slug  string `json:"slug"`
}

// Person is what Find a person found.
type Person struct {
	Result store.PersonResult
	// Forms are every form, by ID, for the titles.
	Forms map[string]FormInfo
	// MailLog counts the email log's rows that name the address, for
	// someone who may read the log (ADR 0035).
	MailLog int
}

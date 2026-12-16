package pannier

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"html/template"
	"strings"
	"time"

	"go.laravel.com/mail"
	"go.laravel.com/rate"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/forms"
	"github.com/panniercms/pannier/i18n"
	"github.com/panniercms/pannier/internal/brand"
	"github.com/panniercms/pannier/richtext"
	"github.com/panniercms/pannier/store"
)

// The confirmation to the person who sent a form (ADR 0034, section 5). It
// is the one email a form sends to an address a stranger typed, so a way
// to send mail to a victim with text of the attacker's choosing. So it is
// off by default, its subject and body are written by editors with the
// submitted values only through placeholders, it is limited to 3 an hour
// per address and 100 an hour per form, and none goes for spam.

// ConfirmationEmail is what pannier::mails.confirmation shows: the
// editor's message with its placeholders filled and escaped, and the
// answers as text when the form includes them.
type ConfirmationEmail struct {
	Subject string
	// Body is the editor's rich text as HTML: values from the submission
	// were put into its text before it was rendered, so they are escaped.
	Body    template.HTML
	Answers []SubmissionAnswer
	Footer  string
}

// Build renders pannier::mails.confirmation.
func (e ConfirmationEmail) Build() mail.Message {
	return mail.Message{Subject: e.Subject, View: brand.Slug + "::mails.confirmation", Data: e}
}

// sendConfirmation sends a submission's confirmation, in the sender's
// language, from the form version it answered.
func (g *Pannier) sendConfirmation(ctx context.Context, id string, row store.SubmissionMail, sub store.Submission) error {
	locale := sub.Locale
	if locale == "" {
		locale = g.Registry().DefaultLocale()
	}
	rec, err := g.store.GetVersion(ctx, access.SystemPrincipal("Forms"), forms.Name, sub.FormID, sub.FormVersion, store.ReadOptions{Locale: locale})
	if errors.Is(err, store.ErrNotFound) {
		return nil
	} else if err != nil {
		return err
	}
	d := forms.Parse(rec)
	if d.Confirm == nil {
		return g.store.MailResult(ctx, id, nil, true)
	}
	lang := g.admin.Languages.Resolve(locale, "", "").Tag
	email := g.confirmationEmail(ctx, &d, sub, lang)
	if err := mail.To(mail.Addr(row.Recipient)).Send(ctx, email); err != nil {
		return err
	}
	return g.store.MailResult(ctx, id, nil, true)
}

// confirmationEmail writes the confirmation of a submission in lang.
func (g *Pannier) confirmationEmail(ctx context.Context, d *forms.Definition, sub store.Submission, lang string) ConfirmationEmail {
	w := func(key string, params ...any) string { return g.admin.Languages.Render(lang, i18n.M(key, params...)) }
	site := appName(ctx)
	yes, no := w("server.email.submission.yes"), w("server.email.submission.no")
	values := map[string]string{"form": d.Title, "site": site, "date": sub.CreatedAt.UTC().Format(time.DateOnly), "answers": ""}
	for _, f := range d.Questions() {
		if f.Sensitive {
			values[f.Name] = ""
			continue
		}
		values[f.Name] = forms.Line(answerText(f, sub.Data[f.Name], yes, no, w))
	}
	c := d.Confirm
	subject := w("server.email.confirmation.subject", "form", d.Title)
	if c.Subject != "" {
		subject = forms.Placeholders(c.Subject, values)
	}
	e := ConfirmationEmail{
		Subject: forms.Line(subject),
		Footer:  w("server.email.confirmation.footer", "form", d.Title, "site", site),
	}
	if c.Body != nil && c.Body.Doc != nil {
		e.Body = richtext.HTML(fillDoc(c.Body.Doc, values))
	} else {
		e.Body = template.HTML("<p>" + template.HTMLEscapeString(w("server.email.confirmation.body", "form", d.Title, "site", site)) + "</p>")
	}
	if c.IncludeValues {
		e.Answers = emailAnswers(d, sub, w)
	}
	return e
}

// fillDoc returns a copy of doc with the placeholders of its text nodes
// replaced once. Values go into text, which the renderer escapes; links
// and other attributes are never touched.
func fillDoc(doc *richtext.Node, values map[string]string) *richtext.Node {
	b, err := json.Marshal(doc)
	if err != nil {
		return doc
	}
	var out richtext.Node
	if json.Unmarshal(b, &out) != nil {
		return doc
	}
	var walk func(n *richtext.Node)
	walk = func(n *richtext.Node) {
		if n.Type == "text" {
			n.Text = forms.Placeholders(n.Text, values)
		}
		for _, c := range n.Content {
			walk(c)
		}
	}
	walk(&out)
	return &out
}

// allowConfirmation counts a confirmation of the form formID to address
// against its limits, and reports whether it may go: at most
// ConfirmationsPerAddressHour to one address and ConfirmationsPerFormHour
// from one form. The cache key holds a hash of the address, not the
// address.
func (g *Pannier) allowConfirmation(formID string) func(ctx context.Context, address string) bool {
	return func(ctx context.Context, address string) bool {
		l := g.formsCfg.RateLimits
		sum := sha256.Sum256([]byte("pannier-confirm:" + strings.ToLower(address)))
		if l.ConfirmationsPerAddressHour > 0 {
			if _, err := rate.Attempt(ctx, "pannier-forms-confirm:"+hex.EncodeToString(sum[:16]), rate.PerHour(l.ConfirmationsPerAddressHour)); err != nil {
				return false
			}
		}
		if l.ConfirmationsPerFormHour > 0 {
			if _, err := rate.Attempt(ctx, "pannier-forms-confirm-form:"+formID, rate.PerHour(l.ConfirmationsPerFormHour)); err != nil {
				return false
			}
		}
		return true
	}
}

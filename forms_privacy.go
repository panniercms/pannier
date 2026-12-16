package pannier

import (
	"cmp"
	"context"
	"slices"
	"time"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/audit"
	"github.com/panniercms/pannier/forms"
	"github.com/panniercms/pannier/internal/adminui"
	"github.com/panniercms/pannier/internal/clock"
	"github.com/panniercms/pannier/store"
)

// Find a person, export and erase (ADR 0034, section 7, phase 2), for the
// admin's Submissions tool and pannier:forms find, export and erase; and
// erasures re-applied after a restore. The email log of ADR 0035 is found
// and erased with them.

// formTitles reads every form's ID and title, working copies included.
func (g *Pannier) formTitles(ctx context.Context) ([]string, map[string]adminui.FormInfo, error) {
	titles := map[string]adminui.FormInfo{}
	if !g.hasForms {
		return nil, titles, nil
	}
	page, err := g.store.List(ctx, access.SystemPrincipal("Forms"), forms.Name, store.ListOptions{
		Limit: 1000, Draft: true, Sort: forms.FieldTitle, Fields: []string{"id", forms.FieldTitle, forms.FieldSlug},
	})
	if err != nil {
		return nil, nil, err
	}
	ids := make([]string, 0, len(page.Items))
	for _, rec := range page.Items {
		id, _ := rec["id"].(string)
		title, _ := rec[forms.FieldTitle].(string)
		slug, _ := rec[forms.FieldSlug].(string)
		ids = append(ids, id)
		titles[id] = adminui.FormInfo{ID: id, Title: cmp.Or(title, slug, id), Slug: slug}
	}
	return ids, titles, nil
}

// findPerson finds a person's submissions in the forms p may read, and
// how many email log rows name the address when p may read the log.
func (g *Pannier) findPerson(ctx context.Context, p access.Principal, email string) (adminui.Person, error) {
	ids, titles, err := g.formTitles(ctx)
	if err != nil {
		return adminui.Person{}, err
	}
	found, err := g.store.FindPerson(ctx, p, email, ids)
	if err != nil {
		return adminui.Person{}, err
	}
	out := adminui.Person{Result: found, Forms: titles}
	out.MailLog, err = g.personMailLog(ctx, p, found.Email)
	return out, err
}

// PersonExport is a subject access request's answer: every submission
// chosen, with its form, and the email log rows that name the address.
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

// exportPerson reads the submissions ids (the exact matches, and the text
// matches someone chose) for p, and records submission.exported.
func (g *Pannier) exportPerson(ctx context.Context, p access.Principal, email string, ids []string) (PersonExport, error) {
	email, ok := store.NormalizeEmail(email)
	if !ok {
		_, err := g.store.FindPerson(ctx, p, email, nil)
		return PersonExport{}, err
	}
	_, titles, err := g.formTitles(ctx)
	if err != nil {
		return PersonExport{}, err
	}
	subs, err := g.store.PersonSubmissions(ctx, p, ids)
	if err != nil {
		return PersonExport{}, err
	}
	out := PersonExport{Email: email, ExportedAt: clock.Now(ctx).UTC(), Submissions: make([]PersonSubmission, 0, len(subs))}
	for _, s := range subs {
		info := titles[s.FormID]
		out.Submissions = append(out.Submissions, PersonSubmission{Submission: s, FormTitle: info.Title, FormSlug: info.Slug})
	}
	out.Emails, err = g.personMailLogRows(ctx, p, email)
	if err != nil {
		return PersonExport{}, err
	}
	if err := g.store.RecordPersonExport(ctx, p, subs, len(out.Emails)); err != nil {
		return PersonExport{}, err
	}
	return out, nil
}

// erasePerson erases the submissions ids, and the email log's rows that
// name email or belong to those submissions' emails, for p, with a note.
func (g *Pannier) erasePerson(ctx context.Context, p access.Principal, email string, ids []string, note string) (store.Erased, error) {
	email, ok := store.NormalizeEmail(email)
	if !ok {
		_, err := g.store.FindPerson(ctx, p, email, nil)
		return store.Erased{}, err
	}
	return g.store.ErasePerson(ctx, p, store.Erasure{IDs: ids, Note: note, Also: g.eraseMailLog(p, email)})
}

// reapplyDeletions deletes again the submissions that the audit events
// recorded since a backup say were erased, deleted or pruned, after the
// backup was restored (ADR 0034, section 7), with their email log rows.
// Rows found only by address cannot be found again, since the audit log
// keeps no address; the email log's retention deletes them.
func (g *Pannier) reapplyDeletions(ctx context.Context, events []audit.Event) (int, error) {
	ids := store.DeletedSubmissionIDs(events)
	if len(ids) == 0 || !g.hasForms || !g.submissionsReady(ctx) {
		return 0, nil
	}
	n, _, err := g.store.ReapplyDeletions(ctx, ids, g.eraseMailLog(access.SystemPrincipal("Restore"), ""))
	return n, err
}

// adminPrivacy is the Submissions tool's Find a person.
func (a adminForms) FindPerson(ctx context.Context, p access.Principal, email string) (adminui.Person, error) {
	return a.g.findPerson(ctx, p, email)
}

func (a adminForms) ExportPerson(ctx context.Context, p access.Principal, email string, ids []string) (any, error) {
	return a.g.exportPerson(ctx, p, email, ids)
}

func (a adminForms) ErasePerson(ctx context.Context, p access.Principal, email string, ids []string, note string) (store.Erased, error) {
	return a.g.erasePerson(ctx, p, email, ids, note)
}

func (a adminForms) Forms(ctx context.Context) ([]adminui.FormInfo, error) {
	ids, titles, err := a.g.formTitles(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]adminui.FormInfo, 0, len(ids))
	for _, id := range ids {
		out = append(out, titles[id])
	}
	slices.SortStableFunc(out, func(a, b adminui.FormInfo) int { return cmp.Compare(a.Title, b.Title) })
	return out, nil
}

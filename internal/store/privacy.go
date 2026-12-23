package store

import (
	"context"
	"maps"
	"net/mail"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"go.laravel.com/db"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/i18n"
	"github.com/panniercms/pannier/internal/audit"
)

// Find a person, export and erase (ADR 0034, section 7, phase 2): every
// submission that has an email address in an email field, found through
// pannier_submission_emails (an exact match, case apart), and apart from
// those the submissions with the address anywhere in their answers, which
// may be other people's. Erasing deletes the submissions with their side
// tables in one transaction and records submission.erased with the note,
// the IDs and the counts, never the address.

// MaxErasureNote is the most characters of an erasure's note.
const MaxErasureNote = 500

// maxTextMatches is the most text matches Find a person lists.
const maxTextMatches = 100

// PersonMatch is a submission Find a person found.
type PersonMatch struct {
	ID          string    `json:"id"`
	FormID      string    `json:"form"`
	FormVersion int64     `json:"form_version"`
	Status      string    `json:"status"`
	Locale      string    `json:"locale"`
	CreatedAt   time.Time `json:"created_at"`
}

// PersonResult is what Find a person found: Exact matches have the address
// in an email field; Text matches have it elsewhere in their answers and
// may be someone else's, so they are listed apart and chosen one by one.
type PersonResult struct {
	Email string        `json:"email"`
	Exact []PersonMatch `json:"exact"`
	Text  []PersonMatch `json:"text"`
	// More says there were more text matches than listed.
	More bool `json:"more"`
}

// NormalizeEmail lower-cases and trims an address, and reports whether it
// is one: Find a person looks up whole addresses only.
func NormalizeEmail(email string) (string, bool) {
	email = strings.ToLower(strings.TrimSpace(email))
	a, err := mail.ParseAddress(email)
	if err != nil || a.Address != email || len(email) > 254 {
		return email, false
	}
	return email, true
}

// FindPerson finds the submissions of email among the forms formIDs that p
// may read, newest first, and records submission.listed for each form
// with a match (once an hour, as listing it does). The address is never
// recorded.
func (s *Store) FindPerson(ctx context.Context, p access.Principal, email string, formIDs []string) (PersonResult, error) {
	email, ok := NormalizeEmail(email)
	if !ok {
		return PersonResult{}, invalidField("email", i18n.M("server.privacy.email"))
	}
	readable := s.SubmissionForms(ctx, p, access.Read, formIDs)
	out := PersonResult{Email: email, Exact: []PersonMatch{}, Text: []PersonMatch{}}
	if len(readable) == 0 {
		return out, nil
	}
	cols := []string{"s.id", "s.form_id", "s.form_version", "s.status", "s.locale", "s.created_at"}
	var exact []personRow
	if err := db.Table(SubmissionsTable+" as s").Join(SubmissionEmailsTable+" as e", "e.submission_id", "=", "s.id").
		WhereEq("e.email", email).WhereIn("s.form_id", readable).Distinct().Select(cols...).
		OrderByDesc("s.created_at").OrderByDesc("s.id").GetInto(ctx, &exact); err != nil {
		return out, err
	}
	seen := map[string]bool{}
	forms := map[string]bool{}
	for _, r := range exact {
		if seen[r.ID] {
			continue
		}
		seen[r.ID] = true
		forms[r.FormID] = true
		out.Exact = append(out.Exact, r.match())
	}
	var text []personRow
	pattern := "%" + escapeLike(email) + "%"
	q := db.Table(SubmissionsTable+" as s").WhereIn("s.form_id", readable).
		WhereGroupOn(func(conn *db.DB, w *db.Query) *db.Query {
			return w.WhereRaw(foldedLike(conn.Dialect(), "CAST(s.data AS TEXT)"), pattern)
		})
	if ids := slices.Collect(maps.Keys(seen)); len(ids) > 0 {
		q = q.WhereNotIn("s.id", ids)
	}
	if err := q.Select(cols...).OrderByDesc("s.created_at").OrderByDesc("s.id").Limit(maxTextMatches+1).GetInto(ctx, &text); err != nil {
		return out, err
	}
	if len(text) > maxTextMatches {
		text, out.More = text[:maxTextMatches], true
	}
	for _, r := range text {
		forms[r.FormID] = true
		out.Text = append(out.Text, r.match())
	}
	for _, form := range slices.Sorted(maps.Keys(forms)) {
		if err := s.RecordSubmissionRead(ctx, p, AuditSubmissionListed, form, ""); err != nil {
			return out, err
		}
	}
	return out, nil
}

type personRow struct {
	ID          string    `db:"id"`
	FormID      string    `db:"form_id"`
	FormVersion int64     `db:"form_version"`
	Status      string    `db:"status"`
	Locale      string    `db:"locale"`
	CreatedAt   time.Time `db:"created_at"`
}

func (r personRow) match() PersonMatch {
	return PersonMatch{ID: r.ID, FormID: r.FormID, FormVersion: r.FormVersion, Status: r.Status, Locale: r.Locale, CreatedAt: r.CreatedAt.UTC()}
}

// PersonSubmissions reads the submissions ids for an export by person, for
// p, who needs read on each one's form; oldest first.
func (s *Store) PersonSubmissions(ctx context.Context, p access.Principal, ids []string) ([]Submission, error) {
	if len(ids) == 0 {
		return []Submission{}, nil
	}
	out := make([]Submission, 0, len(ids))
	for chunk := range slices.Chunk(ids, 500) {
		var rows []submissionRow
		if err := db.Table(SubmissionsTable).WhereIn("id", chunk).Select(submissionColumns...).GetInto(ctx, &rows); err != nil {
			return nil, err
		}
		for _, r := range rows {
			if err := s.AllowSubmissions(ctx, p, access.Read, r.FormID); err != nil {
				return nil, err
			}
			out = append(out, r.submission())
		}
		if err := withFiles(ctx, out[len(out)-len(rows):]); err != nil {
			return nil, err
		}
	}
	slices.SortFunc(out, func(a, b Submission) int {
		if c := a.CreatedAt.Compare(b.CreatedAt); c != 0 {
			return c
		}
		return strings.Compare(a.ID, b.ID)
	})
	return out, nil
}

// RecordPersonExport records submission.exported for an export by person:
// the forms, the count and how many log rows went with it, never the
// address.
func (s *Store) RecordPersonExport(ctx context.Context, p access.Principal, subs []Submission, logRows int) error {
	forms := map[string]int{}
	ids := make([]string, 0, len(subs))
	for _, sub := range subs {
		forms[sub.FormID]++
		ids = append(ids, sub.ID)
	}
	_, err := audit.Record(ctx, audit.Event{
		Event: AuditSubmissionExported, Subject: access.Submissions,
		Data: map[string]any{"by": "person", "format": "json", "forms": forms, "count": len(subs), "ids": ids, "mail_log": logRows},
	}.Actor(p))
	return err
}

// Erasure is a request to erase a person's submissions.
type Erasure struct {
	// IDs are the submissions to erase: the exact matches, and the text
	// matches someone chose.
	IDs []string
	// Note says why, such as a ticket number; it is required.
	Note string
	// Also runs in the erasure's transaction, after the submissions are
	// deleted, with the IDs of their emails, and returns how many other
	// rows it erased (the email log's, ADR 0035).
	Also func(ctx context.Context, mailIDs []string) (int, error)
}

// Erased is what an erasure deleted.
type Erased struct {
	Submissions int            `json:"submissions"`
	Forms       map[string]int `json:"forms"`
	// Other is what Erasure.Also erased.
	Other int `json:"other"`
}

// ErasePerson erases submissions on request, for p, who needs delete on
// each one's form: permission, validation, then the deletes and one
// submission.erased event in one transaction. The event keeps the IDs,
// the counts and the note, never an address (ADR 0034, section 7).
func (s *Store) ErasePerson(ctx context.Context, p access.Principal, e Erasure) (Erased, error) {
	note := strings.TrimSpace(e.Note)
	var problems i18n.Problems
	switch {
	case note == "":
		problems.Add("note", i18n.M("server.privacy.noteRequired"))
	case utf8.RuneCountInString(note) > MaxErasureNote:
		problems.Add("note", i18n.M("server.privacy.noteTooLong", "count", MaxErasureNote))
	}
	ids := slices.Compact(slices.Sorted(slices.Values(e.IDs)))
	if len(ids) == 0 && e.Also == nil {
		problems.Add("ids", i18n.M("server.forms.noneChosen"))
	}
	if len(problems) > 0 {
		return Erased{}, NewInvalidError(problems)
	}
	out := Erased{Forms: map[string]int{}}
	err := db.Transaction(ctx, func(ctx context.Context) error {
		byForm, err := submissionForms(ctx, ids)
		if err != nil {
			return err
		}
		for _, form := range slices.Sorted(maps.Keys(byForm)) {
			if err := s.AllowSubmissions(ctx, p, access.Delete, form); err != nil {
				return err
			}
		}
		var found []string
		for _, form := range slices.Sorted(maps.Keys(byForm)) {
			found = append(found, byForm[form]...)
			out.Forms[form] = len(byForm[form])
		}
		mailIDs, err := submissionMailIDs(ctx, found)
		if err != nil {
			return err
		}
		stubs, err := submissionStubs(ctx, found)
		if err != nil {
			return err
		}
		files, err := s.removeSubmissions(ctx, found)
		if err != nil {
			return err
		}
		out.Submissions = len(found)
		if e.Also != nil {
			if out.Other, err = e.Also(ctx, mailIDs); err != nil {
				return err
			}
		}
		if s.erased != nil && len(found) > 0 {
			if err := s.erased(ctx, found); err != nil {
				return err
			}
		}
		if err := s.dispatchDeleted(ctx, p, stubs, "erasure"); err != nil {
			return err
		}
		_, err = audit.Record(ctx, audit.Event{
			Event: AuditSubmissionErased, Subject: access.Submissions,
			Data: map[string]any{
				"count": len(found), "ids": found, "forms": out.Forms, "note": note, "reason": "erasure", "mail_log": out.Other, "files": files,
			},
		}.Actor(p))
		return err
	})
	if err != nil {
		return Erased{}, err
	}
	return out, nil
}

// submissionForms groups the submissions ids that exist by form.
func submissionForms(ctx context.Context, ids []string) (map[string][]string, error) {
	out := map[string][]string{}
	for chunk := range slices.Chunk(ids, 500) {
		var rows []struct {
			ID     string `db:"id"`
			FormID string `db:"form_id"`
		}
		if err := db.Table(SubmissionsTable).WhereIn("id", chunk).Select("id", "form_id").GetInto(ctx, &rows); err != nil {
			return nil, err
		}
		for _, r := range rows {
			out[r.FormID] = append(out[r.FormID], r.ID)
		}
	}
	for form := range out {
		slices.Sort(out[form])
	}
	return out, nil
}

// submissionMailIDs lists the email rows of the submissions ids.
func submissionMailIDs(ctx context.Context, ids []string) ([]string, error) {
	var out []string
	for chunk := range slices.Chunk(ids, 500) {
		var rows []struct {
			ID string `db:"id"`
		}
		if err := db.Table(SubmissionMailTable).WhereIn("submission_id", chunk).Select("id").GetInto(ctx, &rows); err != nil {
			return nil, err
		}
		for _, r := range rows {
			out = append(out, r.ID)
		}
	}
	return out, nil
}

// DeletedSubmissionIDs reads the IDs of submissions that audit events say
// were erased, deleted or pruned, for re-applying them after a restore
// (ADR 0034, section 7).
func DeletedSubmissionIDs(events []audit.Event) []string {
	var out []string
	for _, e := range events {
		switch e.Event {
		case AuditSubmissionErased, AuditSubmissionDeleted, AuditSubmissionPruned:
		default:
			continue
		}
		list, _ := e.Data["ids"].([]any)
		for _, v := range list {
			if id, ok := v.(string); ok && id != "" {
				out = append(out, id)
			}
		}
		if strs, ok := e.Data["ids"].([]string); ok {
			out = append(out, strs...)
		}
	}
	return slices.Compact(slices.Sorted(slices.Values(out)))
}

// ReapplyDeletions deletes again the submissions ids that a restore
// brought back, with their side tables, in one transaction. also runs
// there with the IDs of their emails, as for an erasure. It records
// nothing: the restore's own audit event counts them.
func (s *Store) ReapplyDeletions(ctx context.Context, ids []string, also func(ctx context.Context, mailIDs []string) (int, error)) (int, int, error) {
	if len(ids) == 0 {
		return 0, 0, nil
	}
	var n, other int
	err := db.Transaction(ctx, func(ctx context.Context) error {
		byForm, err := submissionForms(ctx, ids)
		if err != nil {
			return err
		}
		var found []string
		for _, list := range byForm {
			found = append(found, list...)
		}
		mailIDs, err := submissionMailIDs(ctx, found)
		if err != nil {
			return err
		}
		if _, err := s.removeSubmissions(ctx, found); err != nil {
			return err
		}
		n = len(found)
		if also != nil {
			other, err = also(ctx, mailIDs)
		}
		return err
	})
	return n, other, err
}

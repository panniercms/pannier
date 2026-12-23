package webhooksvc

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/internal/cli"
	"github.com/panniercms/pannier/internal/forms"
	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/internal/version"
	"github.com/panniercms/pannier/internal/webhooks"
)

// Webhooks' phase 3 events (ADR 0045): submissions (ADR 0034, section 6),
// reviews and comments (ADR 0031), mail that failed for good (ADR 0035)
// and schema.applied. Each is written to the outbox inside its write's
// transaction, like record events, and fanned out after the commit, when
// each webhook's role is checked: a webhook hears of a submission, review
// or comment only when its role may read it through the API (ADR 0043).

// The event names of phase 3.
const (
	eventSubmissionCreated      = "submission.created"
	eventSubmissionUpdated      = "submission.updated"
	eventSubmissionDeleted      = "submission.deleted"
	eventReviewRequested        = "review.requested"
	eventReviewApproved         = "review.approved"
	eventReviewChangesRequested = "review.changes_requested"
	eventCommentCreated         = "comment.created"
	eventCommentResolved        = "comment.resolved"
	eventCommentReopened        = "comment.reopened"
	eventMailFailed             = "mail.failed"
	eventSchemaApplied          = "schema.applied"
	eventReleasePublished       = "release.published"
	testMailable                = "pannier.TestEmail"
	webhookTimeFormat           = "2006-01-02T15:04:05.000Z"
)

// --- The outbox ---------------------------------------------------------------

// OutboxSubmission writes the outbox row of a write to submissions: a
// visitor's submission, an editor's change of status, a delete. Spam sends
// nothing; a submission released from spam is submission.created, since
// no receiver heard of it before.
func (svc *Service) OutboxSubmission(ctx context.Context, e store.Event) error {
	if e.Collection == nil || e.Collection.Name != access.Submissions || e.Submission == nil || !svc.OutboxReady(ctx) {
		return nil
	}
	sub := e.Submission
	before, _ := e.Previous["status"].(string)
	name := ""
	switch e.Op {
	case version.Created:
		if sub.Status != store.SubmissionSpam {
			name = eventSubmissionCreated
		}
	case version.Updated:
		switch {
		case before == store.SubmissionSpam && sub.Status != store.SubmissionSpam:
			name = eventSubmissionCreated
		case before != store.SubmissionSpam:
			name = eventSubmissionUpdated
		}
	case version.Deleted:
		if sub.Status != store.SubmissionSpam {
			name = eventSubmissionDeleted
		}
	}
	if name == "" {
		return nil
	}
	if ok, err := svc.couldMatch(ctx, name, access.Submissions); err != nil || !ok {
		return err
	}
	data := map[string]any{
		"form_id": sub.FormID, "form_version": sub.FormVersion, "status": sub.Status, "locale": sub.Locale,
		"created_at": sub.CreatedAt.UTC().Format(webhookTimeFormat),
	}
	if e.Op == version.Updated {
		data["previous_status"] = before
	}
	if e.Op == version.Deleted {
		data["reason"] = e.Reason
	}
	var locales []string
	if sub.Locale != "" {
		locales = []string{sub.Locale}
	}
	return svc.writeOutbox(ctx, webhooks.NewEvent{
		Type: name, Subject: access.Submissions, SubjectID: sub.ID, Actor: webhookActor(e.Principal), Locales: locales, Data: data,
	})
}

// OutboxComment writes the outbox row of a new comment or reply.
func (svc *Service) OutboxComment(ctx context.Context, c store.CommentChange) error {
	if c.Op != version.Created || !svc.OutboxReady(ctx) {
		return nil
	}
	t := c.Thread
	if ok, err := svc.couldMatch(ctx, eventCommentCreated, t.Collection); err != nil || !ok {
		return err
	}
	return svc.writeOutbox(ctx, webhooks.NewEvent{
		Type: eventCommentCreated, Subject: t.Collection, SubjectID: t.RecordID, Actor: webhookActor(c.Actor),
		Data: map[string]any{"thread_id": t.ID, "comment_id": c.Comment.ID, "path": t.Path, "body": c.Comment.Body},
	})
}

// OutboxThread writes the outbox row of a thread resolved or reopened.
func (svc *Service) OutboxThread(ctx context.Context, c store.ThreadChange) error {
	if !svc.OutboxReady(ctx) {
		return nil
	}
	name := eventCommentReopened
	if c.Resolved {
		name = eventCommentResolved
	}
	t := c.Thread
	if ok, err := svc.couldMatch(ctx, name, t.Collection); err != nil || !ok {
		return err
	}
	return svc.writeOutbox(ctx, webhooks.NewEvent{
		Type: name, Subject: t.Collection, SubjectID: t.RecordID, Actor: webhookActor(c.Actor),
		Data: map[string]any{"thread_id": t.ID, "comment_id": t.ID, "path": t.Path},
	})
}

// OutboxReview writes the outbox row of a review requested, an approval,
// or a request for changes.
func (svc *Service) OutboxReview(ctx context.Context, c store.ReviewChange) error {
	if !svc.OutboxReady(ctx) {
		return nil
	}
	name := ""
	switch c.Kind {
	case store.ReviewRequested:
		name = eventReviewRequested
	case store.ReviewApproved, store.Approval:
		name = eventReviewApproved
	case store.ChangesRequested:
		name = eventReviewChangesRequested
	default:
		return nil
	}
	if ok, err := svc.couldMatch(ctx, name, c.Collection); err != nil || !ok {
		return err
	}
	data := map[string]any{"workflow": c.Workflow.Name, "stage": c.Stage.Key}
	if c.Review != nil {
		data["review_id"], data["verdict"], data["body"] = c.Review.ID, string(c.Review.Verdict), c.Review.Body
	}
	if name == eventReviewApproved {
		data["approved"] = c.Kind == store.ReviewApproved
	}
	return svc.writeOutbox(ctx, webhooks.NewEvent{
		Type: name, Subject: c.Collection, SubjectID: c.RecordID, Version: c.Version, Actor: webhookActor(c.Actor), Data: data,
	})
}

// OutboxMailFailed writes the outbox row of an email that failed for good,
// never the test email. It runs after the attempt, outside a transaction.
func (svc *Service) OutboxMailFailed(ctx context.Context, id, mailable, reason string, final bool) error {
	if !final || mailable == testMailable || !svc.OutboxReady(ctx) {
		return nil
	}
	if ok, err := svc.couldMatch(ctx, eventMailFailed, access.Mail); err != nil || !ok {
		return err
	}
	return svc.writeOutbox(ctx, webhooks.NewEvent{
		Type: eventMailFailed, Subject: access.Mail, SubjectID: id,
		Actor: webhooks.Actor{Kind: string(access.System), Name: "Mail"},
		Data:  map[string]any{"mailable": mailable, "reason": reason},
	})
}

// OutboxSchemaApplied writes the outbox row of a run of pannier:migrate,
// in the transaction that records its audit event.
func (svc *Service) OutboxSchemaApplied(ctx context.Context, changes store.PlanCollections) error {
	if !svc.OutboxReady(ctx) {
		return nil
	}
	if ok, err := svc.couldMatch(ctx, eventSchemaApplied, ""); err != nil || !ok {
		return err
	}
	return svc.writeOutbox(ctx, webhooks.NewEvent{
		Type: eventSchemaApplied, Actor: webhooks.Actor{Kind: string(access.System), Name: cli.CommandLine},
		Data: map[string]any{"added": nonNilList(changes.Added), "changed": nonNilList(changes.Changed), "removed": nonNilList(changes.Removed)},
	})
}

func nonNilList(list []string) []string {
	if list == nil {
		return []string{}
	}
	return list
}

// --- Rendering ----------------------------------------------------------------

// submissionData is the data of submission.* events, keys in this order.
type submissionData struct {
	FormID         string  `json:"form_id"`
	FormSlug       string  `json:"form_slug"`
	FormVersion    int64   `json:"form_version"`
	ID             string  `json:"id"`
	Status         string  `json:"status"`
	PreviousStatus *string `json:"previous_status,omitempty"`
	Locale         string  `json:"locale"`
	CreatedAt      string  `json:"created_at"`
	Reason         string  `json:"reason,omitempty"`
	// Values are the answers by field name, sensitive ones never, only
	// with Include submitted values, to an https:// URL, on
	// submission.created.
	Values        map[string]any `json:"values,omitempty"`
	ValuesOmitted string         `json:"values_omitted,omitempty"`
}

// reviewData is the data of review.* events.
type reviewData struct {
	Collection string  `json:"collection"`
	ID         string  `json:"id"`
	Version    int64   `json:"version"`
	Workflow   string  `json:"workflow"`
	Stage      string  `json:"stage"`
	ReviewID   *string `json:"review_id"`
	Verdict    *string `json:"verdict"`
	Approved   *bool   `json:"approved,omitempty"`
	// Body is a request for changes' or an approval's comment, only when
	// the webhook includes the record.
	Body *string `json:"body,omitempty"`
}

// commentData is the data of comment.* events.
type commentData struct {
	Collection string `json:"collection"`
	ID         string `json:"id"`
	ThreadID   string `json:"thread_id"`
	CommentID  string `json:"comment_id"`
	Path       string `json:"path"`
	// Body is the comment's text, only on comment.created and when the
	// webhook includes the record.
	Body *string `json:"body,omitempty"`
}

// mailFailedData is the data of mail.failed: never an address or subject.
type mailFailedData struct {
	ID       string `json:"id"`
	Mailable string `json:"mailable"`
	Reason   string `json:"reason"`
}

// schemaData is the data of schema.applied.
type schemaData struct {
	Added   []string `json:"added"`
	Changed []string `json:"changed"`
	Removed []string `json:"removed"`
}

// renderPhase3 renders the events of phase 3. handled is false for an
// event of another family.
func (svc *Service) renderPhase3(ctx context.Context, w webhooks.Webhook, e webhooks.Event, env envelope) (body []byte, personal, ok, handled bool, err error) {
	family, _, _ := strings.Cut(e.Type, ".")
	switch family {
	case "submission":
		body, personal, ok, err = svc.renderSubmission(ctx, w, e, env)
	case "review":
		body, ok, err = svc.renderReview(ctx, w, e, env)
	case "comment":
		body, ok, err = svc.renderComment(ctx, w, e, env)
	case "mail":
		body, ok, err = svc.renderMailFailed(ctx, w, e, env)
	case "schema":
		body, ok, err = svc.renderSchema(ctx, w, e, env)
	case "release":
		body, ok, err = svc.renderRelease(ctx, w, e, env)
	default:
		return nil, false, false, false, nil
	}
	return body, personal, ok, true, err
}

func (svc *Service) renderSubmission(ctx context.Context, w webhooks.Webhook, e webhooks.Event, env envelope) ([]byte, bool, bool, error) {
	data := e.Data()
	str := func(key string) string { s, _ := data[key].(string); return s }
	formID := str("form_id")
	if formID == "" {
		return nil, false, false, nil
	}
	if err := svc.Store.AllowSubmissions(ctx, webhookPrincipal(w), access.Read, formID); err != nil {
		var denied *store.DeniedError
		if errors.As(err, &denied) {
			return nil, false, false, nil
		}
		return nil, false, false, err
	}
	locale := str("locale")
	if len(w.Locales) > 0 && locale != "" && !slices.Contains(w.Locales, locale) {
		return nil, false, false, nil
	}
	formVersion, _ := asInt64(data["form_version"])
	sd := submissionData{
		FormID: formID, FormVersion: formVersion, ID: e.SubjectID, Status: str("status"), Locale: locale,
		CreatedAt: str("created_at"), Reason: str("reason"),
	}
	if prev, ok := data["previous_status"].(string); ok {
		sd.PreviousStatus = &prev
	}
	d := svc.formDefinitionAt(ctx, formID, formVersion)
	if d != nil {
		sd.FormSlug = d.Slug
	}
	personal := false
	if e.Type == eventSubmissionCreated && w.IncludeValues && d != nil && strings.HasPrefix(strings.ToLower(w.URL), "https://") {
		sub, err := svc.Store.FindSubmission(ctx, e.SubjectID)
		switch {
		case err == nil:
			values := map[string]any{}
			for _, f := range d.Questions() {
				if f.Sensitive {
					continue
				}
				if f.IsFile() {
					if _, ok := sub.Data[f.Name]; ok {
						values[f.Name] = webhookFiles(sub.FilesOf(f.Name))
					}
					continue
				}
				if v, ok := sub.Data[f.Name]; ok {
					values[f.Name] = v
				}
			}
			sd.Values, personal = values, true
		case !errors.Is(err, store.ErrNotFound):
			return nil, false, false, err
		}
	}
	env.Data = &sd
	body, ok, err := svc.fitBody(env, func() { sd.Values, sd.ValuesOmitted = nil, "too_large" })
	if sd.Values == nil {
		personal = false
	}
	return body, personal, ok, err
}

// formDefinitionAt returns version n of a form, or nil when it is gone.
func (svc *Service) formDefinitionAt(ctx context.Context, formID string, n int64) *forms.Definition {
	if !svc.HasForms || n <= 0 {
		return nil
	}
	rec, err := svc.Store.GetVersion(ctx, access.SystemPrincipal("Forms"), forms.Name, formID, n, store.ReadOptions{Locale: svc.Store.Registry().DefaultLocale()})
	if err != nil {
		return nil
	}
	d := forms.Parse(rec)
	return &d
}

// discussionAllowed reports whether w hears of a review or comment of
// e's record: the collection is one it takes, and its role may read the
// record's reviews and comments (and the field a thread is about).
func (svc *Service) discussionAllowed(ctx context.Context, w webhooks.Webhook, e webhooks.Event, path string) (bool, error) {
	if svc.Store.Registry().Collection(e.Subject) == nil {
		return false, nil
	}
	if len(w.Collections) > 0 && !slices.Contains(w.Collections, e.Subject) {
		return false, nil
	}
	err := svc.Store.DiscussionForWebhook(ctx, webhookPrincipal(w), e.Subject, e.SubjectID, path)
	if errors.Is(err, store.ErrWebhookDenied) || errors.Is(err, store.ErrNotFound) {
		return false, nil
	}
	return err == nil, err
}

func (svc *Service) renderReview(ctx context.Context, w webhooks.Webhook, e webhooks.Event, env envelope) ([]byte, bool, error) {
	if ok, err := svc.discussionAllowed(ctx, w, e, ""); !ok || err != nil {
		return nil, false, err
	}
	data := e.Data()
	str := func(key string) string { s, _ := data[key].(string); return s }
	rd := reviewData{Collection: e.Subject, ID: e.SubjectID, Version: e.Version, Workflow: str("workflow"), Stage: str("stage")}
	if id := str("review_id"); id != "" {
		verdict := str("verdict")
		rd.ReviewID, rd.Verdict = &id, &verdict
		if body := str("body"); w.IncludeRecord && body != "" {
			rd.Body = &body
		}
	}
	if approved, ok := data["approved"].(bool); ok {
		rd.Approved = &approved
	}
	env.Data = &rd
	body, err := json.Marshal(env)
	return body, err == nil, err
}

func (svc *Service) renderComment(ctx context.Context, w webhooks.Webhook, e webhooks.Event, env envelope) ([]byte, bool, error) {
	data := e.Data()
	str := func(key string) string { s, _ := data[key].(string); return s }
	if ok, err := svc.discussionAllowed(ctx, w, e, str("path")); !ok || err != nil {
		return nil, false, err
	}
	cd := commentData{Collection: e.Subject, ID: e.SubjectID, ThreadID: str("thread_id"), CommentID: str("comment_id"), Path: str("path")}
	if body, ok := data["body"].(string); ok && w.IncludeRecord {
		cd.Body = &body
	}
	env.Data = &cd
	body, err := json.Marshal(env)
	return body, err == nil, err
}

func (svc *Service) renderMailFailed(ctx context.Context, w webhooks.Webhook, e webhooks.Event, env envelope) ([]byte, bool, error) {
	p := webhookPrincipal(w)
	if p.Kind == access.Guest || !svc.Store.Can(ctx, p, access.Read, access.Mail).Allowed {
		return nil, false, nil
	}
	data := e.Data()
	mailable, _ := data["mailable"].(string)
	reason, _ := data["reason"].(string)
	env.Data = mailFailedData{ID: e.SubjectID, Mailable: mailable, Reason: reason}
	body, err := json.Marshal(env)
	return body, err == nil, err
}

func (svc *Service) renderSchema(ctx context.Context, w webhooks.Webhook, e webhooks.Event, env envelope) ([]byte, bool, error) {
	p := webhookPrincipal(w)
	data := e.Data()
	named := false
	visible := func(key string) []string {
		list, _ := data[key].([]any)
		out := []string{}
		for _, v := range list {
			name, _ := v.(string)
			if name == "" {
				continue
			}
			named = true
			if len(w.Collections) > 0 && !slices.Contains(w.Collections, name) {
				continue
			}
			if svc.Store.Can(ctx, p, access.Read, name).Allowed || svc.Store.Can(ctx, p, access.Preview, name).Allowed {
				out = append(out, name)
			}
		}
		return out
	}
	sd := schemaData{Added: visible("added"), Changed: visible("changed"), Removed: visible("removed")}
	if named && len(sd.Added)+len(sd.Changed)+len(sd.Removed) == 0 {
		// Collections changed, none the webhook may hear of.
		return nil, false, nil
	}
	env.Data = sd
	body, err := json.Marshal(env)
	return body, err == nil, err
}

// SubmissionsErased is the store's WithSubmissionsErased function: an
// erasure deletes the webhooks' undelivered messages about the erased
// submissions, and the bodies kept of the others that carried their
// values, in the erasure's transaction (ADR 0034, section 7).
func (svc *Service) SubmissionsErased(ctx context.Context, ids []string) error {
	if svc == nil || !webhooks.Ready(ctx) {
		return nil
	}
	_, err := webhooks.Erase(ctx, access.Submissions, ids)
	return err
}

// --- Releases (ADR 0031) ------------------------------------------------------

// OutboxRelease writes the outbox row of a release published as a whole.
func (svc *Service) OutboxRelease(ctx context.Context, c store.ReleaseChange) error {
	if c.Kind != store.ReleaseChangePublished || !svc.OutboxReady(ctx) {
		return nil
	}
	if ok, err := svc.couldMatch(ctx, eventReleasePublished, access.Releases); err != nil || !ok {
		return err
	}
	items := make([]any, 0, len(c.Items))
	for _, it := range c.Items {
		items = append(items, map[string]any{"collection": it.Collection, "id": it.RecordID, "action": string(it.Action), "version": it.Version})
	}
	return svc.writeOutbox(ctx, webhooks.NewEvent{
		Type: eventReleasePublished, Subject: access.Releases, SubjectID: c.Release.ID, Changeset: c.ChangesetID,
		Actor: webhookActor(c.Actor), Data: map[string]any{"title": c.Release.Title, "items": items},
	})
}

// releaseItemData is one item of release.published, keys in order.
type releaseItemData struct {
	Collection string `json:"collection"`
	ID         string `json:"id"`
	Action     string `json:"action"`
	Version    int64  `json:"version"`
}

// releaseData is the data of release.published.
type releaseData struct {
	ID    string            `json:"id"`
	Title string            `json:"title"`
	Items []releaseItemData `json:"items"`
}

// renderRelease renders release.published for a webhook whose role may
// read releases, with the items of the collections it takes and may read.
func (svc *Service) renderRelease(ctx context.Context, w webhooks.Webhook, e webhooks.Event, env envelope) ([]byte, bool, error) {
	p := webhookPrincipal(w)
	if !svc.Store.Can(ctx, p, access.Read, access.Releases).Allowed {
		return nil, false, nil
	}
	data := e.Data()
	title, _ := data["title"].(string)
	rd := releaseData{ID: e.SubjectID, Title: title, Items: []releaseItemData{}}
	list, _ := data["items"].([]any)
	for _, raw := range list {
		item, _ := raw.(map[string]any)
		collection, _ := item["collection"].(string)
		if len(w.Collections) > 0 && !slices.Contains(w.Collections, collection) {
			continue
		}
		if !svc.Store.Can(ctx, p, access.Read, collection).Allowed {
			continue
		}
		id, _ := item["id"].(string)
		action, _ := item["action"].(string)
		n, _ := asInt64(item["version"])
		rd.Items = append(rd.Items, releaseItemData{Collection: collection, ID: id, Action: action, Version: n})
	}
	if len(rd.Items) == 0 {
		return nil, false, nil
	}
	env.Data = &rd
	body, err := json.Marshal(env)
	return body, err == nil, err
}

// webhookFile is a file a visitor sent, as submission.created's values
// give it (ADR 0034, phase 4): what it is, never its bytes or a link. A
// receiver that needs the bytes downloads it from the REST API with a
// token.
type webhookFile struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Type   string `json:"type"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}

func webhookFiles(files []store.SubmissionFile) []webhookFile {
	out := make([]webhookFile, 0, len(files))
	for _, f := range files {
		out = append(out, webhookFile{ID: f.ID, Name: f.Name, Type: f.Type, Size: f.Size, SHA256: f.SHA256})
	}
	return out
}

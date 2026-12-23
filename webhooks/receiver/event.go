package receiver

import (
	"encoding/json"
	"time"
)

// Event is a webhook request's body, payload format 1 (ADR 0045, section
// 2). Decode a verified body into it, then Data by Type's family:
//
//	var e receiver.Event
//	if err := json.Unmarshal(body, &e); err != nil { … }
//	switch e.Family() {
//	case "record":
//		var d receiver.RecordData
//		err = json.Unmarshal(e.Data, &d)
//	}
//
// A key added in a later release is not a breaking change: unknown keys
// are ignored.
type Event struct {
	Format int    `json:"format"`
	ID     string `json:"id"`
	// Type is the event, such as "record.published".
	Type       string    `json:"type"`
	OccurredAt time.Time `json:"occurred_at"`
	// Site is the sending site's APP_URL.
	Site        string          `json:"site"`
	Actor       Actor           `json:"actor"`
	ChangesetID *string         `json:"changeset_id"`
	Data        json.RawMessage `json:"data"`
}

// Family is the part of Type before the dot: "record", "media",
// "schedule", "submission", "review", "comment", "mail", "schema",
// "release" or "webhook".
func (e Event) Family() string {
	for i := 0; i < len(e.Type); i++ {
		if e.Type[i] == '.' {
			return e.Type[:i]
		}
	}
	return e.Type
}

// Actor is who caused an event: kind user, service, token, system or
// visitor, and for all but a visitor an ID and a name.
type Actor struct {
	Kind string `json:"kind"`
	ID   string `json:"id,omitempty"`
	Name string `json:"name,omitempty"`
}

// RecordData is the data of record.* events.
type RecordData struct {
	Collection string `json:"collection"`
	ID         string `json:"id"`
	// Version only grows: ignore a message with an older version than one
	// you handled, since delivery order is not guaranteed.
	Version       int64    `json:"version"`
	Locales       []string `json:"locales"`
	ChangedFields []string `json:"changed_fields"`
	RestoredFrom  *int64   `json:"restored_from"`
	Schedule      *struct {
		Action string    `json:"action"`
		At     time.Time `json:"at"`
	} `json:"schedule,omitempty"`
	// ReleaseID names the release whose publish or revert made the change,
	// when one did. A release's events share a changeset_id.
	ReleaseID string `json:"release_id,omitempty"`
	// Record is the record as the webhook's role reads it, when the
	// webhook includes it.
	Record        json.RawMessage `json:"record,omitempty"`
	RecordOmitted string          `json:"record_omitted,omitempty"`
}

// MediaData is the data of media.* events.
type MediaData struct {
	ID            string          `json:"id"`
	Version       int64           `json:"version"`
	ChangedFields []string        `json:"changed_fields"`
	FolderID      *string         `json:"folder_id"`
	Record        json.RawMessage `json:"record,omitempty"`
	RecordOmitted string          `json:"record_omitted,omitempty"`
}

// ScheduleFailedData is the data of schedule.failed.
type ScheduleFailedData struct {
	Collection string `json:"collection"`
	ID         string `json:"id"`
	Action     string `json:"action"`
	Reason     string `json:"reason"`
	Message    string `json:"message"`
}

// SubmissionData is the data of submission.* events: a visitor's
// submission to a form (submission.created, also when an editor releases
// one from spam), an editor's change of its status (submission.updated),
// or its deletion (submission.deleted). Spam sends nothing.
type SubmissionData struct {
	FormID      string `json:"form_id"`
	FormSlug    string `json:"form_slug"`
	FormVersion int64  `json:"form_version"`
	ID          string `json:"id"`
	// Status is new, read, done or spam.
	Status string `json:"status"`
	// PreviousStatus is the status before an editor's change, on
	// submission.updated, and "spam" on a submission.created that released
	// one from spam.
	PreviousStatus string    `json:"previous_status,omitempty"`
	Locale         string    `json:"locale"`
	CreatedAt      time.Time `json:"created_at"`
	// Reason says why a submission was deleted: manual, retention, erasure
	// or form deleted.
	Reason string `json:"reason,omitempty"`
	// Values are the answers by field name, on submission.created only,
	// when the webhook includes submitted values and its URL is https://.
	// Sensitive answers are never sent.
	Values        map[string]any `json:"values,omitempty"`
	ValuesOmitted string         `json:"values_omitted,omitempty"`
}

// ReviewData is the data of review.* events.
type ReviewData struct {
	Collection string `json:"collection"`
	ID         string `json:"id"`
	// Version is the version under review.
	Version int64 `json:"version"`
	// Workflow and Stage are keys: the workflow's name and the stage the
	// document is in after the event.
	Workflow string `json:"workflow"`
	Stage    string `json:"stage"`
	// ReviewID and Verdict ("approve" or "request_changes") are null on
	// review.requested.
	ReviewID *string `json:"review_id"`
	Verdict  *string `json:"verdict"`
	// Approved, on review.approved, says the document gathered the
	// approvals its stage needs and may be published.
	Approved *bool `json:"approved,omitempty"`
	// Body is the reviewer's comment, when the webhook includes the record.
	Body *string `json:"body,omitempty"`
}

// CommentData is the data of comment.* events.
type CommentData struct {
	Collection string `json:"collection"`
	// ID is the record's ID.
	ID       string `json:"id"`
	ThreadID string `json:"thread_id"`
	// CommentID is the new comment on comment.created, the thread's first
	// comment otherwise.
	CommentID string `json:"comment_id"`
	// Path is the field the thread is about, or "" for the whole record.
	Path string `json:"path"`
	// Body is the comment's text, on comment.created when the webhook
	// includes the record.
	Body *string `json:"body,omitempty"`
}

// MailFailedData is the data of mail.failed: an email that failed for
// good. It never holds an address or a subject.
type MailFailedData struct {
	// ID is the email log's row.
	ID       string `json:"id"`
	Mailable string `json:"mailable"`
	// Reason is a code: not_set_up, sign_in_refused, refused, unreachable,
	// certificate, rejected, cap or other.
	Reason string `json:"reason"`
}

// ReleasePublishedData is the data of release.published: the release and
// the records it published or unpublished, those the webhook's role may
// read. Each record also has its own record.published or
// record.unpublished event, with the same changeset_id and the release's
// ID.
type ReleasePublishedData struct {
	ID    string        `json:"id"`
	Title string        `json:"title"`
	Items []ReleaseItem `json:"items"`
}

// ReleaseItem is one record of a release.
type ReleaseItem struct {
	Collection string `json:"collection"`
	ID         string `json:"id"`
	// Action is publish or unpublish.
	Action string `json:"action"`
	// Version is the version of the record the release published; zero
	// for an unpublish.
	Version int64 `json:"version"`
}

// SchemaAppliedData is the data of schema.applied: the collections
// pannier:migrate added, changed and removed, those the webhook's role may
// read.
type SchemaAppliedData struct {
	Added   []string `json:"added"`
	Changed []string `json:"changed"`
	Removed []string `json:"removed"`
}

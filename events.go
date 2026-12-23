package pannier

import (
	"context"

	"go.laravel.com/event"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/i18n"
	"github.com/panniercms/pannier/internal/accounts"
	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/internal/version"
)

// Pannier's events (ADR 0030) are Laravel Go events: listen to them with
// laravel.Listen, or laravel.ListenQueued for slow work with retries. They
// are dispatched from inside the write's transaction, so a listener runs
// after the outermost commit and never for a write that rolled back; a
// listener registered with laravel.ListenAtDispatch runs inside the
// transaction, and its error rolls the write back. event.Muted(ctx)
// silences them. See docs/hooks.md.
//
// A listener that returns an error stops the work that waits for the same
// commit after it, as Laravel Go does for all such work; report errors
// with laravel.Report and return nil to let the rest run.

// Changed is dispatched for every write to a record: a create, update,
// delete, publish, unpublish, or a schedule set or cancelled.
type Changed struct {
	// Op is create, update, delete, publish, unpublish, schedule or
	// unschedule.
	Op         version.Op
	Collection string
	ID         string
	// Version is the record's version after the change, and ChangesetID
	// the changeset its version belongs to.
	Version     int64
	ChangesetID string
	// Actor made the change.
	Actor access.Principal
	// ChangedFields lists the fields whose values changed; for a schedule,
	// the action ("publish" or "unpublish").
	ChangedFields []string
	// Record is the record after the change (for a delete, as it was), and
	// Previous before it, or nil for a create. For a publish both are
	// published copies.
	Record   store.Record
	Previous store.Record
	// RestoredFrom is the version a restore brought back, or zero.
	RestoredFrom int64
	// Schedule is the schedule set or cancelled, for schedule and
	// unschedule.
	Schedule *store.Schedule
	// Release is the ID of the release whose publish or revert made the
	// change (ADR 0031), or empty.
	Release string
}

// EventName is the event's name for webhook subscribers, such as
// "record.published" (see EventNames).
func (e Changed) EventName() string { return "record." + pastTense(e.Op) }

// MediaChanged is dispatched for every write to the media library: an
// upload (create), a change to an item's details (update), a delete.
type MediaChanged struct {
	Op          version.Op
	ID          string
	Version     int64
	ChangesetID string
	Actor       access.Principal
	// ChangedFields lists the details that changed.
	ChangedFields []string
	// Item is the item after the change (for a delete, as it was), as the
	// API returns it, and Previous before it, or nil for an upload.
	Item     store.Record
	Previous store.Record
}

// EventName is the event's name for webhook subscribers, such as
// "media.created".
func (e MediaChanged) EventName() string { return "media." + pastTense(e.Op) }

// ScheduleFailed is dispatched when a schedule cannot be carried out: its
// author may no longer publish, the record no longer passes validation, or
// a hook stopped it. The schedule stays, marked as failed, for the admin
// to show.
type ScheduleFailed struct {
	Collection string
	ID         string
	Action     store.ScheduleAction
	// Reason says why, in English, for logs and applications.
	Reason string
	// SetBy is who set the schedule: kind, ID and name (ADR 0042).
	SetBy access.Principal
	// Text is Reason as a message key and parameters, which the admin
	// writes in each reader's language (ADR 0042).
	Text i18n.Message
}

// EventName is "schedule.failed".
func (ScheduleFailed) EventName() string { return "schedule.failed" }

// UserDeactivated is dispatched after a user is deactivated, and
// UserReactivated after one is reactivated (ADR 0038). They carry the
// user's ID only, like Pannier's other account events, so an application can
// sync a directory or a CRM; it reads what else it needs.
type UserDeactivated = accounts.UserDeactivated

// UserReactivated: see UserDeactivated.
type UserReactivated = accounts.UserReactivated

// Submitted is dispatched after a visitor's submission to a form commits
// (ADR 0034), never for one kept as spam: listen to it with
// laravel.ListenQueued to push a lead to a CRM. Submission holds the
// answers, which are personal data; keep them out of logs.
type Submitted struct {
	Form       store.FormRef
	Submission store.Submission
}

// EventName is "submission.created".
func (Submitted) EventName() string { return "submission.created" }

// dispatchSubmitted dispatches Submitted for a new submission that is not
// spam.
func dispatchSubmitted(ctx context.Context, e store.Event) error {
	if e.Op != version.Created || e.Form == nil || e.Submission == nil || e.Submission.Status == store.SubmissionSpam {
		return nil
	}
	return event.Dispatch(ctx, Submitted{Form: *e.Form, Submission: *e.Submission})
}

// EventNames lists the names of Pannier's events as webhooks use them (ADR
// 0030, ADR 0045). Names are public API: new ones may be added in a minor
// release, and none is ever renamed.
var EventNames = []string{
	"record.created", "record.updated", "record.deleted", "record.published", "record.unpublished",
	"record.scheduled", "record.unscheduled", "schedule.failed",
	"media.created", "media.updated", "media.deleted",
	"submission.created", "submission.updated", "submission.deleted",
	"review.requested", "review.approved", "review.changes_requested",
	"comment.created", "comment.resolved", "comment.reopened",
	"mail.failed", "schema.applied", "release.published",
}

func pastTense(op version.Op) string {
	switch op {
	case version.Created, version.Updated, version.Deleted, version.Scheduled, version.Unscheduled:
		return string(op) + "d"
	}
	return string(op) + "ed" // publish, unpublish
}

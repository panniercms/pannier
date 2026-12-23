package store

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"go.laravel.com/db"
	"go.laravel.com/schema"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/i18n"
	"github.com/panniercms/pannier/internal/brand"
	"github.com/panniercms/pannier/internal/version"
	pannierschema "github.com/panniercms/pannier/schema"
)

// Scheduled publishing (ADR 0024): a schedule says that a record of a
// collection with drafts is to be published, or unpublished, at a time.
// PublishDue carries out every schedule that is due; Pannier runs it every
// minute from Laravel Go's scheduler.

// ScheduleTable holds the schedules. Changes to a record's schedules are
// versioned under this subject, with the record's ID.
var ScheduleTable = brand.Table("schedules")

// ScheduleMigration creates the schedules table.
var ScheduleMigration = db.Migration{
	Name: "2026_12_08_000010_create_pannier_schedules_table",
	Run: func(ctx context.Context) error {
		return schema.Create(ctx, ScheduleTable, func(table *schema.Blueprint) {
			table.UUID("id").Primary()
			table.String("subject").Length(100)
			table.UUID("subject_id")
			table.String("action").Length(20)
			table.BigInteger("version").Nullable()
			table.Timestamp("run_at").Index()
			table.String("actor_kind").Length(20)
			table.String("actor_id").Length(100).Nullable()
			table.String("actor_name")
			table.String("actor_role").Length(40).Nullable()
			table.Timestamp("created_at")
			table.Timestamp("failed_at").Nullable()
			table.Text("error").Nullable()
			table.Unique("subject", "subject_id", "action")
		})
	},
}

// ScheduleErrorTextMigration adds error_text, why a schedule failed as a
// message key and its parameters (ADR 0042), so the admin shows the reason
// in each reader's language. error keeps the English for the API.
var ScheduleErrorTextMigration = db.Migration{
	Name: "2026_12_09_000421_add_error_text_to_pannier_schedules",
	Run: func(ctx context.Context) error {
		return schema.Alter(ctx, ScheduleTable, func(table *schema.Blueprint) {
			table.JSON("error_text").Nullable()
		})
	},
}

// ScheduleAction is what a schedule does.
type ScheduleAction string

// The actions a schedule may take.
const (
	SchedulePublish   ScheduleAction = "publish"
	ScheduleUnpublish ScheduleAction = "unpublish"
)

// Schedule is a publish or unpublish set for a time. A record has at most
// one of each.
type Schedule struct {
	Collection string         `json:"collection"`
	RecordID   string         `json:"record_id"`
	Action     ScheduleAction `json:"action"`
	// Version is the version a publish will publish, pinned when the
	// schedule was set, so later saves do not go live by surprise. It is
	// zero for an unpublish.
	Version int64     `json:"version,omitempty"`
	At      time.Time `json:"at"`
	// The actor fields say who set the schedule. It runs as the system,
	// named "Schedule set by <name>", after checking that they may still
	// publish.
	ActorKind access.PrincipalKind `json:"actor_kind"`
	ActorID   string               `json:"actor_id,omitempty"`
	ActorName string               `json:"actor_name"`
	CreatedAt time.Time            `json:"created_at"`
	// Error says why the schedule could not be carried out. A failed
	// schedule is not tried again; set it again, or cancel it.
	Error    string     `json:"error,omitempty"`
	FailedAt *time.Time `json:"failed_at,omitempty"`
	// Text is Error as a message (ADR 0042), which the admin writes in the
	// reader's language. It is the zero Message for a schedule that failed
	// before Pannier kept the key.
	Text i18n.Message `json:"-"`

	id   string
	role access.Role
}

type scheduleRow struct {
	ID        string     `db:"id"`
	Subject   string     `db:"subject"`
	SubjectID string     `db:"subject_id"`
	Action    string     `db:"action"`
	Version   *int64     `db:"version"`
	RunAt     time.Time  `db:"run_at"`
	ActorKind string     `db:"actor_kind"`
	ActorID   *string    `db:"actor_id"`
	ActorName string     `db:"actor_name"`
	ActorRole *string    `db:"actor_role"`
	CreatedAt time.Time  `db:"created_at"`
	FailedAt  *time.Time `db:"failed_at"`
	Error     *string    `db:"error"`
	ErrorText *string    `db:"error_text"`
}

func (r scheduleRow) schedule() Schedule {
	sc := Schedule{
		Collection: r.Subject, RecordID: r.SubjectID, Action: ScheduleAction(r.Action),
		At: r.RunAt.UTC(), ActorKind: access.PrincipalKind(r.ActorKind), ActorName: r.ActorName,
		CreatedAt: r.CreatedAt.UTC(), id: r.ID,
	}
	if r.Version != nil {
		sc.Version = *r.Version
	}
	if r.ActorID != nil {
		sc.ActorID = *r.ActorID
	}
	if r.ActorRole != nil {
		sc.role = access.Role(*r.ActorRole)
	}
	if r.FailedAt != nil {
		t := r.FailedAt.UTC()
		sc.FailedAt = &t
	}
	if r.Error != nil {
		sc.Error = *r.Error
	}
	if r.ErrorText != nil {
		sc.Text, _ = i18n.Decode([]byte(*r.ErrorText))
	}
	return sc
}

// ScheduleReason reads the error_text column, as a message, or false when
// it is empty or unreadable. Lists that select the column themselves, such
// as Home's, use it.
func ScheduleReason(raw any) (i18n.Message, bool) {
	var data []byte
	switch v := raw.(type) {
	case string:
		data = []byte(v)
	case []byte:
		data = v
	case *string:
		if v == nil {
			return i18n.Message{}, false
		}
		data = []byte(*v)
	default:
		return i18n.Message{}, false
	}
	m, err := i18n.Decode(data)
	return m, err == nil && !m.IsZero()
}

// snapshot is how a schedule appears in a version.
func (sc Schedule) snapshot() map[string]any {
	out := map[string]any{
		"collection": sc.Collection, "record_id": sc.RecordID, "action": string(sc.Action),
		"at": sc.At.Format(time.RFC3339), "actor_name": sc.ActorName,
	}
	if sc.Version != 0 {
		out["version"] = sc.Version
	}
	if sc.Error != "" {
		out["error"] = sc.Error
	}
	return out
}

// ScheduleSummary is what a working copy shows of its schedules, as
// _schedule: nil when there are none, otherwise "publish_at" and "version"
// for a publish, "unpublish_at" for an unpublish, and "error" when one of
// them failed.
func ScheduleSummary(list []Schedule) any {
	if len(list) == 0 {
		return nil
	}
	out := Record{}
	for _, sc := range list {
		switch sc.Action {
		case SchedulePublish:
			out["publish_at"] = sc.At.Format(time.RFC3339)
			out["version"] = sc.Version
		case ScheduleUnpublish:
			out["unpublish_at"] = sc.At.Format(time.RFC3339)
		}
		if sc.Error != "" {
			out["error"] = sc.Error
		}
	}
	return out
}

// PrincipalLookup returns a principal as it is now, such as a user with
// their current role, or ErrNotFound when it no longer exists,
// ErrDeactivated when it is a deactivated user, or a *DeniedError when it
// may no longer act at all (such as a token that allows more than its user
// now). Scheduled publishing uses it to check
// that whoever set a schedule may still publish.
type PrincipalLookup func(ctx context.Context, kind access.PrincipalKind, id string) (access.Principal, error)

// WithPrincipals makes the store look principals up with lookup. Without
// it, a schedule runs with the role its author had when setting it.
func WithPrincipals(lookup PrincipalLookup) Option {
	return func(s *Store) { s.principals = lookup }
}

// ScheduleInput sets a record's schedules.
type ScheduleInput struct {
	// PublishAt publishes the record at this time, as it is now: the
	// version is pinned when the schedule is set.
	PublishAt *time.Time
	// UnpublishAt unpublishes the record at this time.
	UnpublishAt *time.Time
	// Expect is the version the caller last saw, as for PublishOptions: a
	// publish is refused with a ConflictError when the record was saved
	// after it.
	Expect int64
}

// SetSchedule sets when a record of a collection with drafts is published
// or unpublished, replacing a schedule of the same kind. It needs the
// publish action. A publish pins the record's latest save, and is checked
// now with every rule (Required included), so a record that cannot be
// published is refused at once with an InvalidError; it is checked again
// when it runs. Times must lie in the future, and an unpublish after a
// publish set with it. It returns the record's schedules. Hooks run with Op
// version.Scheduled, once for each schedule set; the publish itself runs
// the publish hooks when it is carried out, and a hook that stops it fails
// the schedule with the hook's message.
func (s *Store) SetSchedule(ctx context.Context, p access.Principal, collection, id string, in ScheduleInput) ([]Schedule, error) {
	c, err := s.allowDrafts(ctx, p, access.Publish, collection)
	if err != nil {
		return nil, err
	}
	now := s.clock(ctx)
	var errs i18n.Problems
	if in.PublishAt == nil && in.UnpublishAt == nil {
		errs.Add("publish_at", i18n.M("server.schedule.noTime"))
	}
	if in.PublishAt != nil && !in.PublishAt.After(now) {
		errs.Add("publish_at", i18n.M("server.schedule.publishPast"))
	}
	if in.UnpublishAt != nil && !in.UnpublishAt.After(now) {
		errs.Add("unpublish_at", i18n.M("server.schedule.unpublishPast"))
	}
	if in.PublishAt != nil && in.UnpublishAt != nil && !in.UnpublishAt.After(*in.PublishAt) {
		errs.Add("unpublish_at", i18n.M("server.schedule.order"))
	}
	if len(errs) > 0 {
		return nil, NewInvalidError(errs)
	}
	return db.TransactionValue(ctx, func(ctx context.Context) ([]Schedule, error) {
		// The record's row before its schedules (docs/hooks.md, "Locks").
		current, err := s.findForWrite(ctx, c, id)
		if err != nil {
			return nil, err
		}
		if err := s.ownerCheck(ctx, p, access.Publish, c, current); err != nil {
			return nil, err
		}
		before, err := schedulesOf(ctx, c.Name, []string{id})
		if err != nil {
			return nil, err
		}
		var changed []string
		var events []Event
		if in.PublishAt != nil {
			saves, err := version.LatestSaves(ctx, c.Name, []string{id})
			if err != nil {
				return nil, err
			}
			latest := saves[id]
			if in.Expect != 0 && (in.Expect > current[pannierschema.VersionKey].(int64) || latest > in.Expect) {
				return nil, NewConflictError(i18n.M("server.schedule.stale",
					"document", c.SingularLabel().InSentence(), "version", in.Expect, "latest", latest))
			}
			if err := s.checkPublishable(ctx, c, id, current); err != nil {
				return nil, err
			}
			// A scheduled release publishes it already (ADR 0031).
			if title, err := scheduledReleaseOf(ctx, c.Name, id); err != nil {
				return nil, err
			} else if title != "" {
				return nil, invalidField("publish_at", i18n.M("server.releases.inScheduled", "release", title))
			}
			// In a collection with a review workflow, the pinned version
			// must be approved; the gate runs again when it is due, so a
			// withdrawn approval fails the schedule (ADR 0031).
			if err := s.gate(ctx, p, c, id, current, latest, ""); err != nil {
				return nil, err
			}
			e, err := s.scheduleEvent(ctx, p, c, current, version.Scheduled, newSchedule(p, c, id, SchedulePublish, latest, *in.PublishAt, now))
			if err != nil {
				return nil, err
			}
			if err := s.putSchedule(ctx, p, c, id, SchedulePublish, latest, *in.PublishAt, now); err != nil {
				return nil, err
			}
			changed, events = append(changed, string(SchedulePublish)), append(events, e)
		}
		if in.UnpublishAt != nil {
			e, err := s.scheduleEvent(ctx, p, c, current, version.Scheduled, newSchedule(p, c, id, ScheduleUnpublish, 0, *in.UnpublishAt, now))
			if err != nil {
				return nil, err
			}
			if err := s.putSchedule(ctx, p, c, id, ScheduleUnpublish, 0, *in.UnpublishAt, now); err != nil {
				return nil, err
			}
			changed, events = append(changed, string(ScheduleUnpublish)), append(events, e)
		}
		after, err := schedulesOf(ctx, c.Name, []string{id})
		if err != nil {
			return nil, err
		}
		op := version.Updated
		if len(before[id]) == 0 {
			op = version.Created
		}
		v, err := version.Append(ctx, p, ScheduleTable, id, op, changed, scheduleSnapshot(after[id]))
		if err != nil {
			return nil, err
		}
		for i := range events {
			for _, sc := range after[id] {
				if sc.Action == events[i].Schedule.Action {
					events[i].Schedule = &sc
				}
			}
			if err := s.finish(ctx, &events[i], v); err != nil {
				return nil, err
			}
		}
		return orNone(after[id]), nil
	})
}

// newSchedule is the schedule putSchedule writes, for hooks to see before
// it is written.
func newSchedule(p access.Principal, c *pannierschema.Collection, id string, action ScheduleAction, v int64, at, now time.Time) Schedule {
	return Schedule{
		Collection: c.Name, RecordID: id, Action: action, Version: v, At: at.UTC(),
		ActorKind: p.Kind, ActorID: p.ID, ActorName: p.Name, CreatedAt: now.UTC(), role: p.Role,
	}
}

// scheduleEvent returns the event of setting or cancelling sc on the
// working copy current, once its BeforeWrite hooks have let it go ahead.
func (s *Store) scheduleEvent(ctx context.Context, p access.Principal, c *pannierschema.Collection, current Record, op version.Op, sc Schedule) (Event, error) {
	e := Event{
		Op: op, Collection: c, Principal: p, ID: sc.RecordID, Previous: current, Record: current,
		Version: current[pannierschema.VersionKey].(int64), Schedule: &sc,
	}
	return e, s.before(ctx, &e)
}

// checkPublishable reports, as an InvalidError, why a working copy could
// not be published now. It runs no hooks.
func (s *Store) checkPublishable(ctx context.Context, c *pannierschema.Collection, id string, current Record) error {
	input, err := jsonInput(c, current)
	if err != nil {
		return err
	}
	values, errs := c.Validate(input, pannierschema.Create, nil)
	if err := s.checkDatabase(ctx, c, values, id, &errs); err != nil {
		return err
	}
	if len(errs) > 0 {
		return NewInvalidError(errs)
	}
	return nil
}

// putSchedule replaces a record's schedule of one kind.
func (s *Store) putSchedule(ctx context.Context, p access.Principal, c *pannierschema.Collection, id string, action ScheduleAction, v int64, at, now time.Time) error {
	if _, err := removeSchedules(ctx, c.Name, id, action); err != nil {
		return err
	}
	row := db.Values{
		"id": uuid.Must(uuid.NewV7()).String(), "subject": c.Name, "subject_id": id, "action": string(action),
		"version": nil, "run_at": at.UTC(), "actor_kind": string(p.Kind), "actor_id": nullString(p.ID),
		"actor_name": p.Name, "actor_role": nullString(string(p.Role)), "created_at": now.UTC(),
	}
	if v != 0 {
		row["version"] = v
	}
	return db.Table(ScheduleTable).Insert(ctx, row)
}

// CancelSchedule removes a record's schedule of one kind, or both when
// action is "". It needs the publish action. Cancelling what is not
// scheduled does nothing. Hooks run with Op version.Unscheduled, once for
// each schedule cancelled.
func (s *Store) CancelSchedule(ctx context.Context, p access.Principal, collection, id string, action ScheduleAction) error {
	c, err := s.allowDrafts(ctx, p, access.Publish, collection)
	if err != nil {
		return err
	}
	if action != "" && action != SchedulePublish && action != ScheduleUnpublish {
		return invalidField("action", i18n.M("server.schedule.action"))
	}
	return db.Transaction(ctx, func(ctx context.Context) error {
		// The record's row before its schedules (docs/hooks.md, "Locks").
		current, err := s.findForWrite(ctx, c, id)
		if err != nil {
			return err
		}
		if err := s.ownerCheck(ctx, p, access.Publish, c, current); err != nil {
			return err
		}
		before, err := schedulesOf(ctx, c.Name, []string{id})
		if err != nil {
			return err
		}
		var changed []string
		var events []Event
		for _, sc := range before[id] {
			if action == "" || sc.Action == action {
				e, err := s.scheduleEvent(ctx, p, c, current, version.Unscheduled, sc)
				if err != nil {
					return err
				}
				changed, events = append(changed, string(sc.Action)), append(events, e)
			}
		}
		n, err := removeSchedules(ctx, c.Name, id, action)
		if err != nil || n == 0 {
			return err
		}
		after, err := schedulesOf(ctx, c.Name, []string{id})
		if err != nil {
			return err
		}
		op, snap := version.Updated, scheduleSnapshot(after[id])
		if len(after[id]) == 0 {
			op, snap = version.Deleted, scheduleSnapshot(before[id])
		}
		v, err := version.Append(ctx, p, ScheduleTable, id, op, changed, snap)
		if err != nil {
			return err
		}
		for i := range events {
			if err := s.finish(ctx, &events[i], v); err != nil {
				return err
			}
		}
		return nil
	})
}

// Schedules returns a record's schedules, a publish before an unpublish.
// It needs the preview action.
func (s *Store) Schedules(ctx context.Context, p access.Principal, collection, id string) ([]Schedule, error) {
	c, _, rule, err := s.allowHistory(ctx, p, collection)
	if err != nil {
		return nil, err
	}
	if !c.Drafts {
		return nil, ErrNoDrafts
	}
	if err := s.reachesRecord(ctx, c, rule, id); err != nil {
		return nil, err
	}
	if _, err := s.find(ctx, working(c), id); err != nil {
		return nil, err
	}
	all, err := schedulesOf(ctx, c.Name, []string{id})
	return orNone(all[id]), err
}

// DueResult reports what PublishDue did.
type DueResult struct {
	// Done lists the schedules carried out. A publish of a version that is
	// published already, or older than the one published, is done without
	// publishing anything.
	Done []Schedule `json:"done"`
	// Failed lists the schedules that could not be carried out, each with
	// its Error. They stay, marked as failed, for the admin to show.
	Failed []Schedule `json:"failed"`
}

// PublishDue carries out every schedule due at now that has not failed,
// oldest first, each in a transaction of its own. A schedule runs as the
// system principal "Schedule set by <name>", after checking that whoever
// set it may still publish. A schedule that cannot be carried out (its
// author may no longer publish, the record no longer passes validation)
// is marked as failed with the reason. An error from the database stops
// the run and is returned; the schedules not yet carried out run on the
// next pass, as do schedules missed while nothing ran.
func (s *Store) PublishDue(ctx context.Context, now time.Time) (DueResult, error) {
	var result DueResult
	due, err := OverdueSchedules(ctx, now)
	if err != nil {
		return result, err
	}
	for _, sc := range due {
		if sc.Collection == ReleaseTable {
			// A scheduled release (ADR 0031): it returns to open when it
			// fails, so its schedule is not kept as failed.
			reason, err := s.runReleaseSchedule(ctx, sc)
			if err != nil {
				return result, err
			}
			if reason.IsZero() {
				result.Done = append(result.Done, sc)
			} else {
				sc.Error, sc.Text, sc.FailedAt = i18n.English(reason), reason, &now
				result.Failed = append(result.Failed, sc)
			}
			continue
		}
		reason, err := s.runSchedule(ctx, sc)
		if err != nil {
			return result, err
		}
		if reason.IsZero() {
			result.Done = append(result.Done, sc)
			continue
		}
		sc.Error, sc.Text, sc.FailedAt = i18n.English(reason), reason, &now
		if err := s.failSchedule(ctx, sc, now); err != nil {
			return result, err
		}
		result.Failed = append(result.Failed, sc)
	}
	return result, nil
}

// OverdueSchedules returns the schedules due at now that have not failed,
// oldest first: the ones PublishDue carries out on its next run. It checks
// no permission; a restore lists them for the operator.
func OverdueSchedules(ctx context.Context, now time.Time) ([]Schedule, error) {
	var rows []scheduleRow
	err := db.Table(ScheduleTable).Where("run_at", "<=", now.UTC()).WhereNull("failed_at").
		OrderBy("run_at").OrderBy("id").GetInto(ctx, &rows)
	if err != nil {
		return nil, err
	}
	out := make([]Schedule, 0, len(rows))
	for _, row := range rows {
		out = append(out, row.schedule())
	}
	return out, nil
}

// runSchedule carries out one schedule. It returns why the schedule failed,
// as a message whose English is the schedule's Error, or an error from the
// database.
func (s *Store) runSchedule(ctx context.Context, sc Schedule) (i18n.Message, error) {
	c := s.reg.Collection(sc.Collection)
	if c == nil || !c.Drafts {
		return i18n.M("server.schedule.failed.noDrafts", "collection", sc.Collection), nil
	}
	author, err := s.scheduleAuthor(ctx, sc)
	if errors.Is(err, ErrNotFound) {
		return i18n.M("server.schedule.failed.authorGone", "name", sc.ActorName), nil
	}
	if errors.Is(err, ErrDeactivated) {
		return i18n.M("server.schedule.failed.authorDeactivated", "name", sc.ActorName), nil
	}
	var refused *DeniedError
	if errors.As(err, &refused) {
		return i18n.M("server.schedule.failed.mayNotPublish", "name", sc.ActorName, "reason", decisionText(refused.Decision)), nil
	}
	if err != nil {
		return i18n.Message{}, err
	}
	if d, _, err := s.reach(ctx, author, access.Publish, c.Name); err != nil {
		return i18n.Message{}, err
	} else if !d.Allowed {
		return i18n.M("server.schedule.failed.mayNotPublish", "name", sc.ActorName, "reason", decisionText(d)), nil
	}
	system := access.SystemPrincipal("Schedule set by " + sc.ActorName)
	err = db.Transaction(ctx, func(ctx context.Context) error {
		// The schedule's version and the publish it made are one change:
		// Activity tells them on one line.
		ctx = version.InChangeset(ctx)
		// The record's working row first, then its schedule, as every write
		// of a record locks them (docs/hooks.md, "Locks"): a delete of the
		// record, which holds its row and removes its schedules, never
		// waits for this run while this run waits for it. Everything below
		// is decided on the record as it is once locked, so a publish that
		// committed while this run waited is seen.
		current, lockErr := s.findForWrite(ctx, c, sc.RecordID)
		if lockErr != nil && !errors.Is(lockErr, ErrNotFound) {
			return lockErr
		}
		n, err := db.Table(ScheduleTable).WhereEq("id", sc.id).WhereNull("failed_at").Delete(ctx)
		if err != nil || n == 0 {
			return err // Carried out by another run already, or cancelled.
		}
		if lockErr != nil {
			return lockErr // The record is gone, its schedule left behind.
		}
		// An author who may publish only their own records must still own
		// this one (ADR 0043): a transfer since fails the schedule.
		var denied *DeniedError
		if err := s.ownerCheck(ctx, author, access.Publish, c, current); errors.As(err, &denied) {
			m := i18n.M("server.schedule.failed.mayNotPublish", "name", sc.ActorName, "reason", decisionText(denied.Decision))
			return &DeniedError{Decision: access.Deny(m)}
		} else if err != nil {
			return err
		}
		// The schedule's version first, so the publish heads the line. Its
		// snapshot says what was carried out, which tells it from a
		// schedule someone cleared.
		left, err := schedulesOf(ctx, c.Name, []string{sc.RecordID})
		if err != nil {
			return err
		}
		op, snap := version.Updated, scheduleSnapshot(left[sc.RecordID])
		if len(left[sc.RecordID]) == 0 {
			op, snap = version.Deleted, scheduleSnapshot([]Schedule{sc})
		}
		snap[CarriedOutKey] = string(sc.Action)
		if _, err := version.Append(ctx, system, ScheduleTable, sc.RecordID, op, []string{string(sc.Action)}, snap); err != nil {
			return err
		}
		switch sc.Action {
		case SchedulePublish:
			// current was read under the row's lock: a newer publish cannot
			// commit between this check and the publish below.
			if pv, ok := current[PublishedVersionKey].(int64); ok && pv >= sc.Version {
				break // A newer version was published since; keep it.
			}
			if _, err := s.publish(ctx, system, c, sc.RecordID, PublishOptions{Version: sc.Version}); err != nil {
				return err
			}
		case ScheduleUnpublish:
			if _, err := s.unpublish(ctx, system, c, sc.RecordID); err != nil {
				return err
			}
		}
		return nil
	})
	if reason := failureReason(c, err); !reason.IsZero() {
		return reason, nil
	}
	return i18n.Message{}, err
}

// decisionText is a decision's reason as a message: its Text, or the
// reason as a developer wrote it.
func decisionText(d access.Decision) any {
	if d.Text.IsZero() {
		return d.Reason
	}
	return d.Text
}

// maxHookMessage is how much of a hook's message a failed schedule keeps
// (ADR 0042, section 7).
const maxHookMessage = 300

// scheduleAuthor returns whoever set sc, as they are now.
func (s *Store) scheduleAuthor(ctx context.Context, sc Schedule) (access.Principal, error) {
	if sc.ActorKind == access.System || s.principals == nil {
		return access.Principal{Kind: sc.ActorKind, ID: sc.ActorID, Name: sc.ActorName, Role: sc.role}, nil
	}
	return s.principals(ctx, sc.ActorKind, sc.ActorID)
}

// failureReason turns the errors that mean "this schedule cannot be carried
// out" into a message for the admin, and returns the zero Message for any
// other. A hook that stops the publish fails the schedule with its message
// (ADR 0030), kept as written.
func failureReason(c *pannierschema.Collection, err error) i18n.Message {
	var (
		invalidErr *InvalidError
		denied     *DeniedError
		conflict   *ConflictError
		hookErr    *HookError
	)
	document := c.SingularLabel().InSentence()
	switch {
	case err == nil:
		return i18n.Message{}
	case errors.Is(err, ErrNotFound):
		return i18n.M("server.schedule.failed.gone", "document", document)
	case errors.As(err, &invalidErr):
		problems := i18n.Sentences{}
		for _, p := range invalidErr.Problems {
			problems = append(problems, p.Message)
		}
		if len(problems) > 0 {
			return i18n.M("server.schedule.failed.invalid", "document", document, "problems", problems)
		}
		var messages []string
		for _, list := range invalidErr.Errors.All() {
			messages = append(messages, list...)
		}
		return i18n.M("server.schedule.failed.invalid", "document", document, "problems", strings.Join(messages, " "))
	case errors.As(err, &denied):
		if denied.Decision.Text.IsZero() {
			return i18n.M("server.schedule.failed.asWritten", "reason", denied.Decision.Reason)
		}
		return denied.Decision.Text
	case errors.As(err, &conflict):
		if conflict.Text.IsZero() {
			return i18n.M("server.schedule.failed.asWritten", "reason", conflict.Message)
		}
		return conflict.Text
	case errors.As(err, &hookErr):
		return i18n.M("server.schedule.failed.hook", "hook", hookErr.Hook, "message", cut(fmt.Sprint(hookErr.Err), maxHookMessage))
	case errors.Is(err, ErrHookDepth):
		return i18n.M("server.schedule.failed.asWritten", "reason", err.Error())
	}
	return i18n.Message{}
}

// cut shortens s to at most n characters, ending with an ellipsis when
// it was longer.
func cut(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	r := []rune(s)
	return string(r[:n-1]) + "…"
}

// failSchedule marks a schedule as failed, with the reason.
func (s *Store) failSchedule(ctx context.Context, sc Schedule, now time.Time) error {
	return db.Transaction(ctx, func(ctx context.Context) error {
		values := db.Values{"failed_at": now.UTC(), "error": sc.Error, "error_text": nil}
		if !sc.Text.IsZero() {
			text, err := i18n.Encode(sc.Text)
			if err != nil {
				return err
			}
			values["error_text"] = string(text)
		}
		n, err := db.Table(ScheduleTable).WhereEq("id", sc.id).Update(ctx, values)
		if err != nil || n == 0 {
			return err
		}
		left, err := schedulesOf(ctx, sc.Collection, []string{sc.RecordID})
		if err != nil {
			return err
		}
		system := access.SystemPrincipal("Schedule set by " + sc.ActorName)
		_, err = version.Append(ctx, system, ScheduleTable, sc.RecordID, version.Updated, []string{string(sc.Action)}, scheduleSnapshot(left[sc.RecordID]))
		return err
	})
}

// schedulesOf returns the schedules of the records with these IDs in a
// collection, by record, a publish before an unpublish.
func schedulesOf(ctx context.Context, collection string, ids []string) (map[string][]Schedule, error) {
	out := map[string][]Schedule{}
	ids = slices.DeleteFunc(slices.Clone(ids), func(id string) bool { return !looksLikeUUID(id) })
	if len(ids) == 0 {
		return out, nil
	}
	var rows []scheduleRow
	err := db.Table(ScheduleTable).WhereEq("subject", collection).WhereIn("subject_id", ids).
		OrderBy("subject_id").OrderBy("action").GetInto(ctx, &rows)
	if err != nil {
		return nil, err
	}
	for _, r := range rows {
		out[r.SubjectID] = append(out[r.SubjectID], r.schedule())
	}
	return out, nil
}

// removeSchedules deletes a record's schedules of one kind, or every one
// when action is "".
func removeSchedules(ctx context.Context, collection, id string, action ScheduleAction) (int64, error) {
	q := db.Table(ScheduleTable).WhereEq("subject", collection).WhereEq("subject_id", id)
	if action != "" {
		q = q.WhereEq("action", string(action))
	}
	return q.Delete(ctx)
}

// deleteSchedules is removeSchedules for a record being deleted.
func deleteSchedules(ctx context.Context, c *pannierschema.Collection, id string, action ScheduleAction) error {
	_, err := removeSchedules(ctx, c.Name, id, action)
	return err
}

// CarriedOutKey is the key of a schedule's version written when it was
// carried out: the action, "publish" or "unpublish".
const CarriedOutKey = "carried_out"

func scheduleSnapshot(list []Schedule) map[string]any {
	out := map[string]any{}
	for _, sc := range list {
		out[string(sc.Action)] = sc.snapshot()
	}
	return out
}

func orNone(list []Schedule) []Schedule {
	if list == nil {
		return []Schedule{}
	}
	return list
}

func nullString(s string) any {
	if s == "" {
		return nil
	}
	return s
}

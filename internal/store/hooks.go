package store

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"strings"

	"go.laravel.com/db"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/i18n"
	"github.com/panniercms/pannier/internal/version"
	"github.com/panniercms/pannier/schema"
)

// Event describes a write to a record or a media item. Hooks receive it
// (ADR 0016, ADR 0030).
//
// In a collection with drafts, Op may also be version.Published or
// version.Unpublished. For a publish, Values are the values about to be
// published (a BeforeWrite hook that changes them changes the published copy
// only), Previous is the published copy before, or nil, and Record the
// published copy after. For an unpublish, Values are nil and Previous and
// Record are the published copy as it was.
//
// Setting or cancelling a schedule has Op version.Scheduled or
// version.Unscheduled, with Schedule set, nil Values, and Previous and
// Record the working copy, which the schedule does not change.
//
// Writes to the media library have Collection.Name access.Media (a
// collection value with no fields) and Op create, update or delete. Values
// hold the item's editable details ("alt", "filename", and for an update
// "focal_point" as a *FocalPoint); Record and Previous are items as the API
// returns them.
type Event struct {
	Op         version.Op
	Collection *schema.Collection
	// Principal made the change. A scheduled publish runs as the system,
	// named after whoever set the schedule.
	Principal access.Principal
	// ID is empty in a BeforeWrite hook of a create.
	ID string
	// Values are the validated field values about to be written. A
	// BeforeWrite hook may change them; Pannier validates them again
	// afterwards. They are nil for a delete, an unpublish and a schedule.
	Values schema.Values
	// Previous is the record before the change, or nil for a create.
	Previous Record
	// Record is the record after the change, in BeforeCommit and AfterWrite
	// hooks. For a delete it is the record as it was.
	Record Record

	// Version is the record's version number after the change, and
	// ChangesetID the changeset its version belongs to (ADR 0030). Both are
	// set for BeforeCommit and AfterWrite hooks. For a schedule, Version is
	// the record's version, which a schedule does not change.
	Version     int64
	ChangesetID string
	// Changed lists the fields whose values changed, as the version
	// records them; for a schedule, the action ("publish" or "unpublish").
	Changed []string
	// RestoredFrom is the version a restore brought back, or zero when the
	// write is not a restore. A restore is an update, or a create when the
	// record had been deleted.
	RestoredFrom int64
	// CopyOf is the ID of the record a create duplicates (Store.Duplicate),
	// or empty when the create is not a copy. A hook may refuse a copy of a
	// record that cannot have a twin, with a reason.
	CopyOf string
	// Schedule is the schedule set or cancelled, for the ops
	// version.Scheduled and version.Unscheduled.
	Schedule *Schedule
	// Release is the ID of the release whose publish or revert made the
	// write (ADR 0031), or empty. A release's writes share one changeset,
	// so a webhook or a CDN purge can act once per release.
	Release string
	// Locale is the locale a write to a collection with localized fields
	// was made in (ADR 0029): the default locale's code unless the write
	// named another, and empty for a write of every locale at once
	// (?locale=*), a publish, a delete and a schedule. Values then hold one
	// locale's values, or, for every locale, each localized field as an
	// object keyed by locale code; Previous and Record are read in the same
	// locale. Changed names a localized field with its locale ("title.de").
	// It is empty for a collection without localized fields.
	Locale string
	// Moves lists, for a write to a tree collection (ADR 0040), the records
	// whose public paths it changed: the record written and its
	// descendants, each with its paths before and after. Public paths are
	// the published copies' in a collection with drafts (a publish or
	// unpublish moves them), the working copies' in one without. It is set
	// for BeforeCommit and AfterWrite hooks; Pannier's automatic redirects
	// read it.
	Moves []PathMove
	// File is the uploaded file of a media create, for BeforeWrite and
	// BeforeCommit hooks: open it to read the bytes (a virus scan, a check
	// of the content, filling in "alt"). BeforeWrite runs before the file
	// is stored. It is nil in AfterWrite hooks, which run after the request
	// may have ended, and for every other write.
	File *MediaFile
	// Form names the form of a write to access.Submissions (ADR 0034): its
	// ID, slug and the version the submission answered. Collection is then
	// the form compiled to a collection named access.Submissions, whose
	// fields are the form's questions; Values are the answers by field
	// name. A BeforeWrite hook of a create may change them, refuse with
	// Invalid on a field, or return MarkSpam.
	Form *FormRef
	// Submission is the submission written, for BeforeCommit and AfterWrite
	// hooks of a create to access.Submissions. For an update (an editor's
	// change of status) it is the submission after the change, with
	// Previous holding the status before; for a delete it is the
	// submission as it was, without its answers.
	Submission *Submission
	// Reason says why submissions were deleted: manual, retention, erasure
	// or form deleted (ADR 0034, section 7). It is empty for other writes.
	Reason string
	// Files are the files of a submission being made (ADR 0034, phase 4),
	// for the BeforeWrite and BeforeCommit hooks of a create to
	// access.Submissions: what the checks found and Open on each one's
	// temporary file. A hook may refuse one with Invalid on its field, or
	// return MarkSpam. It is a copy: changing it changes nothing. It is
	// nil in AfterWrite hooks, which run after the temporary files may be
	// gone (read a stored file with Pannier.Forms().OpenFile), and for
	// every other write.
	Files []SubmittedFile
}

// Hooks run code around writes. They are how applications add behaviour
// to Pannier without forking it: fill in fields, enforce a rule that needs
// a query, keep another record in step, notify another system. See
// docs/hooks.md.
//
// A write runs: permission check; in one transaction, validation, the
// BeforeWrite hooks, database checks, the write, the version, the
// BeforeCommit hooks; then, after the outermost transaction commits, the
// AfterWrite hooks. Hooks of one point run in the order they were added.
type Hooks struct {
	// Name says which hook this is in logs and errors, and in
	// pannier:doctor. It defaults to "hook N", N counting from 1 in the
	// order hooks were added.
	Name string
	// Ops limits the hooks to these operations, such as version.Published
	// and version.Unpublished. Empty means every operation.
	Ops []version.Op
	// BeforeWrite runs inside the write's transaction, after validation and
	// before the row is written. Queries made with ctx join the
	// transaction. It may change e.Values, which are then validated again.
	// Returning an error stops the write and rolls it back: Invalid for a
	// field error, Deny for a refusal, Conflict for a clash with other
	// records.
	BeforeWrite func(ctx context.Context, e *Event) error
	// BeforeCommit runs inside the write's transaction once the record is
	// written and versioned, so e.Record has its ID and version. It may
	// write other records with ctx, in the same transaction, or stop the
	// write with an error, which rolls everything back. It must not do slow
	// work: the transaction, and on SQLite the whole database, waits for it.
	BeforeCommit func(ctx context.Context, e Event) error
	// AfterWrite runs after the outermost transaction commits, for side
	// effects such as cache purges. When the caller's ctx is in a
	// transaction of its own, it runs after that transaction commits, and
	// not at all when it rolls back. It cannot stop the write; a panic is
	// logged with the hook's name.
	AfterWrite func(ctx context.Context, e Event)
}

// MaxHookDepth is how deeply hooks may nest: a hook that writes runs the
// hooks of that write, whose hooks may write in turn. A write that would
// run a hook deeper than this fails with ErrHookDepth, which names the
// chain of hooks.
const MaxHookDepth = 8

// ErrHookDepth is returned when hooks nest more than MaxHookDepth deep,
// usually because a hook writes to the records that run it.
var ErrHookDepth = errors.New("store: hooks nested too deep")

// HookError is an error from a hook that the store has no response for:
// anything but Invalid, Deny, Conflict and ErrHookDepth, which pass through
// unchanged. A panic in BeforeWrite or BeforeCommit becomes one too. It
// names the hook, so the log says which one failed; the API answers it as
// a server error.
type HookError struct {
	// Hook is the hook's Name, and Point "BeforeWrite" or "BeforeCommit".
	Hook  string
	Point string
	Err   error
}

func (e *HookError) Error() string {
	return fmt.Sprintf("store: the %s hook %q failed: %v", e.Point, e.Hook, e.Err)
}

func (e *HookError) Unwrap() error { return e.Err }

type hook struct {
	collection string
	Hooks
}

// matches reports whether h runs for e. A hook for every collection
// ("") does not run for the media library, which is not a collection.
func (h hook) matches(e *Event) bool {
	switch {
	case h.collection == "" && (e.Collection.Name == access.Media || access.IsSubmissions(e.Collection.Name)):
		return false
	case h.collection != "" && h.collection != e.Collection.Name:
		return false
	}
	return len(h.Ops) == 0 || slices.Contains(h.Ops, e.Op)
}

// WithHooks runs h for writes to the named collection, to every collection
// when collection is "", to the media library when it is access.Media, or
// to the forms' submissions when it is access.Submissions.
// Hooks run in the order they were added.
func WithHooks(collection string, h Hooks) Option {
	return func(s *Store) {
		if h.Name == "" {
			h.Name = fmt.Sprintf("hook %d", len(s.hooks)+1)
		}
		s.hooks = append(s.hooks, hook{collection: collection, Hooks: h})
	}
}

// HookInfo describes a hook, for pannier:doctor.
type HookInfo struct {
	Name       string
	Collection string
	Ops        []version.Op
	// Points lists the hook points it uses: BeforeWrite, BeforeCommit,
	// AfterWrite.
	Points []string
}

// Hooks lists the store's hooks in the order they run.
func (s *Store) Hooks() []HookInfo {
	out := make([]HookInfo, 0, len(s.hooks))
	for _, h := range s.hooks {
		info := HookInfo{Name: h.Name, Collection: h.collection, Ops: slices.Clone(h.Ops)}
		if h.BeforeWrite != nil {
			info.Points = append(info.Points, "BeforeWrite")
		}
		if h.BeforeCommit != nil {
			info.Points = append(info.Points, "BeforeCommit")
		}
		if h.AfterWrite != nil {
			info.Points = append(info.Points, "AfterWrite")
		}
		out = append(out, info)
	}
	return out
}

// WithDispatch hands every write to dispatch, inside the write's
// transaction, once its BeforeCommit hooks have run. An error from
// dispatch stops the write and rolls it back.
//
// Without this option the store runs the AfterWrite hooks itself, after the
// outermost commit (db.AfterCommit). With it, it does not: dispatch must
// arrange for RunAfterWrite to run after the commit. Pannier's root package
// passes a function that dispatches Laravel Go events, so AfterWrite hooks
// run from a listener that event.Muted silences, and applications can
// listen to pannier.Changed. The store itself stays free of the event
// package.
func WithDispatch(dispatch func(ctx context.Context, e Event) error) Option {
	return func(s *Store) { s.dispatch = dispatch }
}

// Invalid returns an error that reports message on field, as validation
// does. Return it from a BeforeWrite or BeforeCommit hook. The field
// schema.CollectionKey puts the message above the form.
func Invalid(field, message string) error {
	return &InvalidError{Errors: invalid(field, message)}
}

// Deny returns an error that refuses the write with reason, as a missing
// permission does: the API answers 403 with the reason, and the admin
// shows it. Return it from a BeforeWrite or BeforeCommit hook.
func Deny(reason string) error {
	return &DeniedError{Decision: access.Decision{Reason: reason}}
}

// Conflict returns an error that refuses the write because of other
// records, as deleting an author still in use does: the API answers 409
// with the message, and the admin shows it. Return it from a BeforeWrite
// or BeforeCommit hook.
func Conflict(message string) error {
	return &ConflictError{Message: message}
}

// prep says how prepare validates.
type prep struct {
	mode schema.Mode
	// current is the record before the change, for an update.
	current Record
	// previous is Event.Previous when it is not current, as for a publish.
	previous Record
	// id is the record's ID, empty for a new record.
	id string
	// draft skips Required: a save in a collection with drafts.
	draft bool
	// stored says the input is a stored record being copied (a publish
	// or a restore): values of fields hidden by a rule are cleared rather
	// than refused (ADR 0041).
	stored bool
	// For a collection with localized fields: view is the locale the
	// write's record is returned in, and side holds the other locales'
	// values before the change, by locale (ADR 0029).
	view *localeView
	side map[string]Record
	// fields is the writer's field view (ADR 0043): values that change
	// what it locks are refused once validated. Nil for publishing.
	fields *fieldView
}

// prepare validates input, runs the BeforeWrite hooks, validates again if
// a hook changed the values, checks unique values and relations, and runs
// the collection's rules.
func (s *Store) prepare(ctx context.Context, e *Event, input map[string]any, pr prep) (schema.Values, error) {
	c := e.Collection
	validate := func(input map[string]any, mode schema.Mode, current schema.Values) (schema.Values, i18n.Problems) {
		return c.ValidateWith(input, mode, current, schema.Check{Draft: pr.draft, Stored: pr.stored})
	}
	values, errs := validate(input, pr.mode, pr.current)
	errs = append(errs, sequenceProblems(c, input, values, pr)...)
	errs = append(errs, actionFieldProblems(ctx, c, input, values, pr)...)
	if len(errs) == 0 {
		if err := pr.fields.checkLocked(input, values, pr.current, pr.mode == schema.Create); err != nil {
			return nil, err
		}
	}
	if len(errs) > 0 {
		// Report every problem at once, including duplicates and missing
		// related records, before running any hook.
		if err := s.checkDatabase(ctx, c, values, pr.id, &errs); err != nil {
			return nil, err
		}
		return nil, NewInvalidError(errs)
	}
	// A new record's references (ADR 0050), before the hooks see it.
	if err := s.fillSequences(ctx, c, values, pr); err != nil {
		return nil, err
	}
	e.Values, e.Previous = maps.Clone(values), pr.current
	if pr.previous != nil {
		e.Previous = pr.previous
	}
	if err := s.before(ctx, e); err != nil {
		return nil, err
	}
	if e.Values != nil && !sameValues(e.Values, values) {
		values, errs = validate(e.Values, pr.mode, pr.current)
	} else {
		errs = i18n.Problems{}
	}
	if err := s.checkDatabase(ctx, c, values, pr.id, &errs); err != nil {
		return nil, err
	}
	if len(errs) > 0 {
		return nil, NewInvalidError(errs)
	}
	// The collection's rules (ADR 0050), once the checks they rely on
	// have passed.
	if err := s.checkWriteRules(ctx, e.Principal, c, values, pr); err != nil {
		return nil, err
	}
	return values, nil
}

// hasBefore reports whether a BeforeWrite hook runs for e.
func (s *Store) hasBefore(e *Event) bool {
	return slices.ContainsFunc(s.hooks, func(h hook) bool { return h.BeforeWrite != nil && h.matches(e) })
}

// before runs the BeforeWrite hooks.
func (s *Store) before(ctx context.Context, e *Event) error {
	for _, h := range s.hooks {
		if h.BeforeWrite != nil && h.matches(e) {
			if err := runHook(ctx, h, "BeforeWrite", func(ctx context.Context) error { return h.BeforeWrite(ctx, e) }); err != nil {
				return err
			}
		}
	}
	return nil
}

// finish completes a write inside its transaction, after version.Append:
// it fills in the version, runs the BeforeCommit hooks, and hands the event
// on, for the AfterWrite hooks to run after the outermost commit.
func (s *Store) finish(ctx context.Context, e *Event, v version.Version) error {
	if e.Schedule != nil {
		// The version is the schedules', not the record's.
		e.Changed = []string{string(e.Schedule.Action)}
	} else {
		e.Version, e.Changed = v.Number, v.Changed
	}
	e.ChangesetID = v.ChangesetID
	if e.Release == "" {
		e.Release = releaseOf(ctx)
	}
	// A tree's paths follow the write before any hook sees it.
	if err := s.syncTree(ctx, e); err != nil {
		return err
	}
	for _, h := range s.hooks {
		if h.BeforeCommit != nil && h.matches(e) {
			ev := *e
			if err := runHook(ctx, h, "BeforeCommit", func(ctx context.Context) error { return h.BeforeCommit(ctx, ev) }); err != nil {
				return err
			}
		}
	}
	done := *e
	done.File = nil
	if s.dispatch != nil {
		return s.dispatch(ctx, done)
	}
	return db.AfterCommit(ctx, func(ctx context.Context) error {
		s.RunAfterWrite(ctx, done)
		return nil
	})
}

// RunAfterWrite runs the AfterWrite hooks that match e, in order. A hook
// that panics is logged with its name, and the others still run. The store
// calls it after the outermost commit, unless WithDispatch is set; then
// the dispatcher calls it.
func (s *Store) RunAfterWrite(ctx context.Context, e Event) {
	for _, h := range s.hooks {
		if h.AfterWrite == nil || !h.matches(&e) {
			continue
		}
		err := runHook(ctx, h, "AfterWrite", func(ctx context.Context) error {
			h.AfterWrite(ctx, e)
			return nil
		})
		if err != nil {
			// A failing side effect must not turn a saved change into an
			// error for the editor.
			slog.ErrorContext(ctx, "pannier: an AfterWrite hook failed", "hook", h.Name, "collection", e.Collection.Name, "op", e.Op, "id", e.ID, "error", err)
		}
	}
}

// hookChain is the context key of the names of the hooks running.
type hookChain struct{}

// runHook calls a hook with ctx marked as running it, refusing to nest
// deeper than MaxHookDepth, and turns a panic or an unknown error into a
// HookError.
func runHook(ctx context.Context, h hook, point string, call func(ctx context.Context) error) (err error) {
	chain, _ := ctx.Value(hookChain{}).([]string)
	if len(chain) >= MaxHookDepth {
		return fmt.Errorf("%w (more than %d): %s", ErrHookDepth, MaxHookDepth, strings.Join(append(slices.Clone(chain), h.Name), " → "))
	}
	defer func() {
		if r := recover(); r != nil {
			err = &HookError{Hook: h.Name, Point: point, Err: fmt.Errorf("panic: %v", r)}
		}
	}()
	err = call(context.WithValue(ctx, hookChain{}, append(slices.Clip(chain), h.Name)))
	var (
		invalidErr *InvalidError
		denied     *DeniedError
		conflict   *ConflictError
	)
	if err == nil || errors.As(err, &invalidErr) || errors.As(err, &denied) || errors.As(err, &conflict) || errors.Is(err, ErrHookDepth) {
		return err
	}
	return &HookError{Hook: h.Name, Point: point, Err: err}
}

func sameValues(a, b schema.Values) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if w, ok := b[k]; !ok || !sameValue(w, v) {
			return false
		}
	}
	return true
}

func asInt(v any) (int64, bool) {
	switch n := v.(type) {
	case int:
		return int64(n), true
	case int64:
		return n, true
	case float64:
		return int64(n), n == float64(int64(n))
	}
	return 0, false
}

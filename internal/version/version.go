// Package version records every change as an append-only list of versions.
//
// Each create, update and delete of a record (and of Pannier's own users)
// appends one Version holding a full snapshot of the record after the change,
// the names of the fields that changed, who made the change and when. Rows
// are never updated or deleted. History, rollback, drafts, approvals,
// scheduled releases and the audit log are all built on this one table, so
// the rules here matter more than anywhere else:
//
//   - Append is always called inside the same database transaction as the
//     write it describes, so a record and its history can never disagree.
//   - A snapshot is complete: reading a version gives the whole record as it
//     was, without replaying earlier versions. A collection whose history
//     keeps changes only (ADR 0050) appends versions without one.
//   - Every version belongs to a changeset. Writes in one request share a
//     changeset, so a future release can apply or revert them together.
package version

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/google/uuid"
	"go.laravel.com/db"
	"go.laravel.com/schema"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/internal/audit"
	"github.com/panniercms/pannier/internal/background"
	"github.com/panniercms/pannier/internal/brand"
)

// Table is the name of the versions table.
var Table = brand.Table("versions")

// Op is the kind of change a version records.
type Op string

// The operations.
const (
	Created Op = "create"
	Updated Op = "update"
	Deleted Op = "delete"
	// Published copies a record of a collection with drafts to its
	// published table. The snapshot is the published record.
	Published Op = "publish"
	// Unpublished removes a record's published copy. The snapshot is the
	// published record as it was.
	Unpublished Op = "unpublish"
	// Scheduled sets when a record is published or unpublished, and
	// Unscheduled cancels it (ADR 0030). They are the Op of a hook's
	// store.Event; the schedule's own versions are recorded under the
	// schedules table with create, update and delete.
	Scheduled   Op = "schedule"
	Unscheduled Op = "unschedule"
)

// Saves are the operations that change a record's working copy. Publish
// and unpublish versions do not, so they never make an editor's copy
// stale.
var Saves = []Op{Created, Updated}

// Version is one recorded change.
type Version struct {
	ID string `json:"id"`
	// Subject is what changed: a collection name, or one of Pannier's own
	// tables such as pannier_users.
	Subject   string `json:"subject"`
	SubjectID string `json:"subject_id"`
	// Number counts the subject's versions from 1.
	Number int64 `json:"number"`
	Op     Op    `json:"op"`
	// Actor fields say who made the change.
	ActorKind   access.PrincipalKind `json:"actor_kind"`
	ActorID     string               `json:"actor_id,omitempty"`
	ActorName   string               `json:"actor_name"`
	ChangesetID string               `json:"changeset_id"`
	// Changed lists the fields whose value changed. A create lists every
	// field that was set; a delete lists none.
	Changed []string `json:"changed"`
	// Snapshot is the whole record after the change. For a delete it is
	// the record as it was just before it was deleted. It is nil for a
	// record of a collection whose history keeps changes only
	// (schema.ChangesOnly, ADR 0050): Changed still names the fields.
	Snapshot map[string]any `json:"snapshot"`
	// Cause says why the version was saved when it was more than an edit:
	// a restore, a duplicate, a release (ADR 0052). It is empty for a
	// version saved by plain editing, and for every version written
	// before Pannier kept it.
	Cause     Cause     `json:"cause,omitzero"`
	CreatedAt time.Time `json:"created_at"`
}

// Cause says why a version was saved (ADR 0052). Each field is empty
// unless it applies; a version may have more than one. Readers ignore
// keys they do not know, so more may be added.
type Cause struct {
	// RestoredFrom is the version number a restore brought back, also
	// when the restore created a deleted record again.
	RestoredFrom int64 `json:"restored_from,omitempty"`
	// CopyOf is the ID of the record a duplicate copies.
	CopyOf string `json:"copy_of,omitempty"`
	// Release is the ID of the release whose publish or revert made a
	// record's publish or unpublish.
	Release string `json:"release,omitempty"`
	// Reverted is set, with Release, on each record a release's revert
	// put back as it was before the release.
	Reverted bool `json:"reverted,omitempty"`
	// WithoutApproval is set on a publish a review workflow had not
	// approved, by someone allowed to skip it (ADR 0031); the reason
	// they gave is the changeset's note.
	WithoutApproval bool `json:"without_approval,omitempty"`
	// RemovedLocale is the locale whose translation an update removed
	// (store.DeleteLocale), so its localized fields fall back again.
	RemovedLocale string `json:"removed_locale,omitempty"`
	// AI says the save included suggestions AI made in the form (ADR
	// 0053): the person's own client reports which fields, and the store
	// keeps those the save changed.
	AI *AICause `json:"ai,omitempty"`
}

// AICause names the AI suggestions a save included (ADR 0053, section 7).
type AICause struct {
	// Tasks are the tasks that made them, such as "translate".
	Tasks []string `json:"tasks"`
	// Fields are the fields AI filled that the person saved without
	// editing them; a localized field by its name alone.
	Fields []string `json:"fields"`
	// Model is the provider and model, such as
	// "anthropic/claude-opus-5-5".
	Model string `json:"model"`
}

// IsZero reports whether c says nothing: a version saved by plain editing.
func (c Cause) IsZero() bool { return c == Cause{} }

type causeKey struct{}

// WithCause returns a context whose Append records cause on the version it
// appends. The store gives it to the one Append of a record's own version
// (store.Store's restore, duplicate and release writes), never to the
// context its hooks run with, so the versions of Pannier's own tables
// (releases, schedules) and of other records a hook writes do not inherit
// it. A zero cause clears one ctx carries.
func WithCause(ctx context.Context, cause Cause) context.Context {
	return context.WithValue(ctx, causeKey{}, cause)
}

// CauseOf returns the cause ctx's Append records, or the zero Cause.
func CauseOf(ctx context.Context) Cause {
	c, _ := ctx.Value(causeKey{}).(Cause)
	return c
}

// ErrNotFound is returned when no version matches.
var ErrNotFound = errors.New("version: not found")

type changesetKey struct{}

// changeset is a changeset as a context keeps it, with the job attempt it
// was started or joined in (nil outside a job), so ForBackground can tell
// a changeset the job started from one it inherited.
type changeset struct {
	id      string
	attempt any
}

func withChangesetID(ctx context.Context, id string) context.Context {
	c := changeset{id: id}
	if run, ok := background.Of(ctx); ok {
		c.attempt = run.Attempt
	}
	return context.WithValue(ctx, changesetKey{}, c)
}

// WithChangeset returns a context whose writes all belong to one changeset.
// Without it, every Append starts a changeset of its own.
func WithChangeset(ctx context.Context) context.Context {
	return withChangesetID(ctx, newID())
}

// InChangeset returns ctx when its writes already belong to a changeset,
// and WithChangeset(ctx) otherwise.
func InChangeset(ctx context.Context) context.Context {
	if ChangesetOf(ctx) != "" {
		return ctx
	}
	return WithChangeset(ctx)
}

// JoinChangeset returns a context whose writes belong to the changeset id,
// such as a hook's writes joining the changeset of the write that ran it
// (store.Event.ChangesetID). An empty id returns ctx.
func JoinChangeset(ctx context.Context, id string) context.Context {
	if id == "" {
		return ctx
	}
	return withChangesetID(ctx, id)
}

// ChangesetOf returns the changeset ctx's writes belong to, or "" when
// each starts its own.
//
// Inside a queued job or a workflow step (ADR 0050, section 6) it returns
// only a changeset the job started or joined itself, never one ctx
// inherited from where the job was dispatched, as from an admin request
// that ran it on the sync connection: the job's writes, through the local
// API or straight to the store, then start changesets of their own, which
// say they came from the job; InChangeset inside the job starts one; and
// the request's later writes are not recorded as the job's.
func ChangesetOf(ctx context.Context) string {
	c, _ := ctx.Value(changesetKey{}).(changeset)
	if c.id == "" {
		return ""
	}
	// Outside a job, a changeset started in one has been carried out of it.
	var attempt any
	if run, ok := background.Of(ctx); ok {
		attempt = run.Attempt
	}
	if c.attempt != attempt {
		return ""
	}
	return c.id
}

// ForBackground returns ctx without the changeset it inherited from where
// the job or step it runs in was dispatched (ChangesetOf). Outside a job,
// and with a changeset the job started or joined, it returns ctx.
func ForBackground(ctx context.Context) context.Context {
	c, _ := ctx.Value(changesetKey{}).(changeset)
	if c.id == "" || ChangesetOf(ctx) != "" {
		return ctx
	}
	return context.WithValue(ctx, changesetKey{}, changeset{})
}

// Pinned returns the versions of records of subject with these numbers, by
// record ID: the versions releases pin, read in one query. A record whose
// version is not found is left out.
func Pinned(ctx context.Context, subject string, numbers map[string]int64) (map[string]Version, error) {
	out := map[string]Version{}
	if len(numbers) == 0 {
		return out, nil
	}
	ids := slices.Sorted(maps.Keys(numbers))
	var rows []row
	err := db.Table(Table).WhereEq("subject", subject).WhereGroup(func(q *db.Query) *db.Query {
		for i, id := range ids {
			cond := func(w *db.Query) *db.Query { return w.WhereEq("subject_id", id).WhereEq("number", numbers[id]) }
			if i == 0 {
				q = q.WhereGroup(cond)
			} else {
				q = q.OrWhereGroup(cond)
			}
		}
		return q
	}).GetInto(ctx, &rows)
	if err != nil {
		return nil, fmt.Errorf("version: read pinned versions: %w", err)
	}
	for _, r := range rows {
		out[r.SubjectID] = r.version()
	}
	return out, nil
}

// Append records a change to subject. It must run in the transaction that
// made the change. It numbers the version after the subject's latest one.
func Append(ctx context.Context, actor access.Principal, subject, subjectID string, op Op, changed []string, snapshot map[string]any) (Version, error) {
	if !db.InTransaction(ctx) {
		return Version{}, fmt.Errorf("version: Append must run inside the transaction that made the change")
	}
	latest, err := db.Table(Table).
		WhereEq("subject", subject).
		WhereEq("subject_id", subjectID).
		Max[*int64](ctx, "number")
	if err != nil {
		return Version{}, fmt.Errorf("version: read latest number: %w", err)
	}
	number := int64(1)
	if latest != nil {
		number = *latest + 1
	}

	changeset := ChangesetOf(ctx)
	if changeset == "" {
		changeset = newID()
	}
	if changed == nil {
		changed = []string{}
	}
	v := Version{
		ID:          newID(),
		Subject:     subject,
		SubjectID:   subjectID,
		Number:      number,
		Op:          op,
		ActorKind:   actor.Kind,
		ActorID:     actor.ID,
		ActorName:   actor.Name,
		ChangesetID: changeset,
		Changed:     changed,
		Snapshot:    snapshot,
		Cause:       CauseOf(ctx),
		CreatedAt:   time.Now().UTC().Truncate(time.Microsecond),
	}
	// Where the change came from: one row per changeset (ADR 0031).
	if err := audit.WriteChangeset(ctx, changeset, actor, v.CreatedAt); err != nil {
		return Version{}, err
	}
	var snap any = db.NewJSON(v.Snapshot)
	if v.Snapshot == nil {
		// Changes only (ADR 0050): JSON null, not an empty record.
		snap = "null"
	}
	values := db.Values{
		"id":           v.ID,
		"subject":      v.Subject,
		"subject_id":   v.SubjectID,
		"number":       v.Number,
		"op":           string(v.Op),
		"actor_kind":   string(v.ActorKind),
		"actor_id":     nullable(v.ActorID),
		"actor_name":   v.ActorName,
		"changeset_id": v.ChangesetID,
		"changed":      db.NewJSON(v.Changed),
		"snapshot":     snap,
		"created_at":   v.CreatedAt,
	}
	if !v.Cause.IsZero() {
		// A plain edit leaves the column NULL (ADR 0052).
		values["cause"] = db.NewJSON(v.Cause)
	}
	if err := db.Table(Table).Insert(ctx, values); err != nil {
		return Version{}, fmt.Errorf("version: append: %w", err)
	}
	return v, nil
}

// List returns every version of a subject, newest first.
func List(ctx context.Context, subject, subjectID string) ([]Version, error) {
	var rows []row
	err := db.Table(Table).
		WhereEq("subject", subject).
		WhereEq("subject_id", subjectID).
		OrderByDesc("number").
		GetInto(ctx, &rows)
	if err != nil {
		return nil, fmt.Errorf("version: list: %w", err)
	}
	versions := make([]Version, len(rows))
	for i, r := range rows {
		versions[i] = r.version()
	}
	return versions, nil
}

// Recent returns the latest versions of any of the subjects, newest first.
func Recent(ctx context.Context, subjects []string, limit int) ([]Version, error) {
	return RecentWithin(ctx, subjects, nil, limit)
}

// RecentWithin is Recent with the versions of some subjects narrowed to the
// records whose IDs a query selects, as Match.Within.
func RecentWithin(ctx context.Context, subjects []string, within map[string]*db.Query, limit int) ([]Version, error) {
	if len(subjects) == 0 {
		return nil, nil
	}
	var rows []row
	err := whereSubjects(db.Table(Table), subjects, within).
		OrderByDesc("created_at").
		OrderByDesc("number").
		Limit(limit).
		GetInto(ctx, &rows)
	if err != nil {
		return nil, fmt.Errorf("version: recent: %w", err)
	}
	versions := make([]Version, len(rows))
	for i, r := range rows {
		versions[i] = r.version()
	}
	return versions, nil
}

// Match selects the versions of any of Subjects whose operation is one of
// Ops, or any operation when Ops is empty.
type Match struct {
	Subjects []string
	Ops      []Op
	// Within narrows the versions of a subject to the records whose IDs
	// a query selects (a role that reads only its own records, ADR 0043).
	Within map[string]*db.Query
	// Where narrows the versions further, as the failures among a table's
	// versions (the activity log's "Failed only").
	Where func(*db.Query) *db.Query
}

// whereSubjects keeps the versions of subjects, each narrowed by within.
func whereSubjects(g *db.Query, subjects []string, within map[string]*db.Query) *db.Query {
	var plain []string
	for _, s := range subjects {
		if within[s] == nil {
			plain = append(plain, s)
		}
	}
	return g.WhereGroup(func(g *db.Query) *db.Query {
		if len(plain) > 0 {
			g = g.OrWhereGroup(func(g *db.Query) *db.Query { return g.WhereIn("subject", plain) })
		}
		for _, s := range subjects {
			if ids := within[s]; ids != nil {
				g = g.OrWhereGroup(func(g *db.Query) *db.Query {
					return g.WhereEq("subject", s).WhereIn("subject_id", ids)
				})
			}
		}
		return g
	})
}

// FeedQuery selects versions for the activity log (ADR 0031). Versions
// match when they match any of Matches; with no Matches, none do.
type FeedQuery struct {
	Matches      []Match
	Since, Until time.Time
	ActorKind    access.PrincipalKind
	ActorID      string
	SubjectID    string
	ChangesetID  string
	// Before is the cursor of the last entry already seen.
	Before *audit.Cursor
	// After keeps the versions newer than a cursor instead: the Limit of
	// them nearest to it, still newest first (a page back).
	After *audit.Cursor
	// Limit is how many to return; 0 means 50.
	Limit int
}

// Feed returns the versions q selects, newest first by (created_at, id).
func Feed(ctx context.Context, q FeedQuery) ([]Version, error) {
	query := q.query()
	if query == nil {
		return nil, nil
	}
	limit := q.Limit
	if limit <= 0 {
		limit = 50
	}
	var rows []row
	var err error
	if q.After != nil {
		err = query.OrderBy("created_at").OrderBy("id").Limit(limit).GetInto(ctx, &rows)
		slices.Reverse(rows)
	} else {
		err = query.OrderByDesc("created_at").OrderByDesc("id").Limit(limit).GetInto(ctx, &rows)
	}
	if err != nil {
		return nil, fmt.Errorf("version: feed: %w", err)
	}
	versions := make([]Version, len(rows))
	for i, r := range rows {
		versions[i] = r.version()
	}
	return versions, nil
}

// FeedCount returns how many versions q selects, ignoring its Limit, and
// at most upTo when upTo is above zero: counting stops there.
func FeedCount(ctx context.Context, q FeedQuery, upTo int) (int, error) {
	query := q.query()
	if query == nil {
		return 0, nil
	}
	if upTo > 0 {
		query = query.Select("id").Limit(upTo)
	}
	n, err := query.Count(ctx)
	if err != nil {
		return 0, fmt.Errorf("version: feed count: %w", err)
	}
	return n, nil
}

// query returns the versions q selects, unordered, or nil for none.
func (q FeedQuery) query() *db.Query {
	var matches []Match
	for _, m := range q.Matches {
		if len(m.Subjects) > 0 {
			matches = append(matches, m)
		}
	}
	if len(matches) == 0 {
		return nil
	}
	query := db.Table(Table).WhereGroup(func(g *db.Query) *db.Query {
		for _, m := range matches {
			g = g.OrWhereGroup(func(g *db.Query) *db.Query {
				g = whereSubjects(g, m.Subjects, m.Within)
				if len(m.Ops) > 0 {
					ops := make([]string, len(m.Ops))
					for i, op := range m.Ops {
						ops[i] = string(op)
					}
					g = g.WhereIn("op", ops)
				}
				if m.Where != nil {
					g = g.WhereGroup(m.Where)
				}
				return g
			})
		}
		return g
	})
	if !q.Since.IsZero() {
		query = query.WhereGe("created_at", q.Since.UTC())
	}
	if !q.Until.IsZero() {
		query = query.WhereLt("created_at", q.Until.UTC())
	}
	if q.ActorKind != "" {
		query = query.WhereEq("actor_kind", string(q.ActorKind))
	}
	if q.ActorID != "" {
		query = query.WhereEq("actor_id", q.ActorID)
	}
	if q.SubjectID != "" {
		query = query.WhereEq("subject_id", q.SubjectID)
	}
	if q.ChangesetID != "" {
		query = query.WhereEq("changeset_id", q.ChangesetID)
	}
	if q.Before != nil {
		query = q.Before.Where(query)
	}
	if q.After != nil {
		query = q.After.WhereNewer(query)
	}
	return query
}

// Since returns every version newer than t, oldest first, with its
// snapshot. A restore saves them before it replaces the database.
func Since(ctx context.Context, t time.Time) ([]Version, error) {
	var rows []row
	if err := db.Table(Table).WhereGe("created_at", t.UTC()).OrderBy("created_at").OrderBy("id").GetInto(ctx, &rows); err != nil {
		return nil, fmt.Errorf("version: since: %w", err)
	}
	versions := make([]Version, len(rows))
	for i, r := range rows {
		versions[i] = r.version()
	}
	return versions, nil
}

// Get returns version number n of a subject.
func Get(ctx context.Context, subject, subjectID string, n int64) (Version, error) {
	return first(ctx, db.Table(Table).
		WhereEq("subject", subject).
		WhereEq("subject_id", subjectID).
		WhereEq("number", n))
}

// At returns the version of a subject that was current at time t. If the
// subject did not exist yet, or had been deleted by then, it returns
// ErrNotFound. Publish and unpublish versions are passed over: a record as
// it was at a time is its working copy.
func At(ctx context.Context, subject, subjectID string, t time.Time) (Version, error) {
	v, err := first(ctx, db.Table(Table).
		WhereEq("subject", subject).
		WhereEq("subject_id", subjectID).
		WhereLe("created_at", t.UTC()).
		WhereNotIn("op", []string{string(Published), string(Unpublished)}).
		OrderByDesc("number"))
	if err != nil {
		return Version{}, err
	}
	if v.Op == Deleted {
		return Version{}, ErrNotFound
	}
	return v, nil
}

// LatestSaves returns, for each of the subject's IDs that has one, the
// number of its latest create or update version: the version its working
// copy holds. IDs without such a version are left out.
func LatestSaves(ctx context.Context, subject string, ids []string) (map[string]int64, error) {
	out := map[string]int64{}
	if len(ids) == 0 {
		return out, nil
	}
	var rows []struct {
		SubjectID string `db:"subject_id"`
		Number    int64  `db:"number"`
	}
	saves := make([]string, len(Saves))
	for i, op := range Saves {
		saves[i] = string(op)
	}
	err := db.Table(Table).
		SelectRaw("subject_id, max(number) as number").
		WhereEq("subject", subject).
		WhereIn("subject_id", ids).
		WhereIn("op", saves).
		GroupBy("subject_id").
		GetInto(ctx, &rows)
	if err != nil {
		return nil, fmt.Errorf("version: latest saves: %w", err)
	}
	for _, r := range rows {
		out[r.SubjectID] = r.Number
	}
	return out, nil
}

// Saver is who made a save.
type Saver struct {
	Kind access.PrincipalKind `json:"kind"`
	Name string               `json:"name"`
}

// LatestSavers returns, for each of the subject's IDs that has a save,
// who made its latest one, in two queries for any number of IDs. The
// admin's table shows it beside when the record was last edited.
func LatestSavers(ctx context.Context, subject string, ids []string) (map[string]Saver, error) {
	out := map[string]Saver{}
	saves, err := LatestSaves(ctx, subject, ids)
	if err != nil || len(saves) == 0 {
		return out, err
	}
	numbers := make([]int64, 0, len(saves))
	for _, n := range saves {
		if !slices.Contains(numbers, n) {
			numbers = append(numbers, n)
		}
	}
	var rows []struct {
		SubjectID string `db:"subject_id"`
		Number    int64  `db:"number"`
		Kind      string `db:"actor_kind"`
		Name      string `db:"actor_name"`
	}
	err = db.Table(Table).
		Select("subject_id", "number", "actor_kind", "actor_name").
		WhereEq("subject", subject).
		WhereIn("subject_id", slices.Collect(maps.Keys(saves))).
		WhereIn("number", numbers).
		GetInto(ctx, &rows)
	if err != nil {
		return nil, fmt.Errorf("version: latest savers: %w", err)
	}
	for _, r := range rows {
		if saves[r.SubjectID] == r.Number {
			out[r.SubjectID] = Saver{Kind: access.PrincipalKind(r.Kind), Name: r.Name}
		}
	}
	return out, nil
}

// Creators returns, for each of the subject's IDs that has a create
// version, who made it, in one query for any number of IDs. The admin's
// media list shows it as who uploaded each file.
func Creators(ctx context.Context, subject string, ids []string) (map[string]Saver, error) {
	out := map[string]Saver{}
	if len(ids) == 0 {
		return out, nil
	}
	var rows []struct {
		SubjectID string `db:"subject_id"`
		Kind      string `db:"actor_kind"`
		Name      string `db:"actor_name"`
	}
	err := db.Table(Table).
		Select("subject_id", "actor_kind", "actor_name").
		WhereEq("subject", subject).
		WhereIn("subject_id", ids).
		WhereEq("op", string(Created)).
		GetInto(ctx, &rows)
	if err != nil {
		return nil, fmt.Errorf("version: creators: %w", err)
	}
	for _, r := range rows {
		out[r.SubjectID] = Saver{Kind: access.PrincipalKind(r.Kind), Name: r.Name}
	}
	return out, nil
}

// Newest returns the number of a subject's newest version and of its newest
// save (create or update), in one query, or zeros when it has none.
func Newest(ctx context.Context, subject, subjectID string) (latest, saved int64, err error) {
	var rows []struct {
		Latest *int64 `db:"latest"`
		Saved  *int64 `db:"saved"`
	}
	err = db.Table(Table).
		SelectRaw("max(number) as latest, max(case when op in ('"+string(Created)+"', '"+string(Updated)+"') then number end) as saved").
		WhereEq("subject", subject).
		WhereEq("subject_id", subjectID).
		GetInto(ctx, &rows)
	if err != nil {
		return 0, 0, fmt.Errorf("version: newest: %w", err)
	}
	if len(rows) == 1 {
		if rows[0].Latest != nil {
			latest = *rows[0].Latest
		}
		if rows[0].Saved != nil {
			saved = *rows[0].Saved
		}
	}
	return latest, saved, nil
}

// LatestOf returns the newest version of a subject numbered below before
// whose operation is one of ops, or ErrNotFound. A hook that needs the
// record as visitors last saw it asks for the newest publish or unpublish
// before its own version.
func LatestOf(ctx context.Context, subject, subjectID string, before int64, ops ...Op) (Version, error) {
	names := make([]string, len(ops))
	for i, op := range ops {
		names[i] = string(op)
	}
	return first(ctx, db.Table(Table).
		WhereEq("subject", subject).
		WhereEq("subject_id", subjectID).
		WhereLt("number", before).
		WhereIn("op", names).
		OrderByDesc("number"))
}

func first(ctx context.Context, q *db.Query) (Version, error) {
	var r row
	if err := q.FirstInto(ctx, &r); err != nil {
		if db.IsNotFound(err) {
			return Version{}, ErrNotFound
		}
		return Version{}, fmt.Errorf("version: read: %w", err)
	}
	return r.version(), nil
}

// row is a versions table row as the database returns it.
type row struct {
	ID          string
	Subject     string
	SubjectID   string
	Number      int64
	Op          string
	ActorKind   string
	ActorID     *string
	ActorName   string
	ChangesetID string
	Changed     db.JSON[[]string]
	Snapshot    db.JSON[map[string]any]
	Cause       *db.JSON[Cause]
	CreatedAt   time.Time
}

func (r row) version() Version {
	v := Version{
		ID:          r.ID,
		Subject:     r.Subject,
		SubjectID:   r.SubjectID,
		Number:      r.Number,
		Op:          Op(r.Op),
		ActorKind:   access.PrincipalKind(r.ActorKind),
		ActorName:   r.ActorName,
		ChangesetID: r.ChangesetID,
		Changed:     r.Changed.V,
		Snapshot:    r.Snapshot.V,
		CreatedAt:   r.CreatedAt.UTC(),
	}
	if r.ActorID != nil {
		v.ActorID = *r.ActorID
	}
	if r.Cause != nil {
		// NULL for a plain edit and for versions from before the column.
		v.Cause = r.Cause.V
	}
	if v.Changed == nil {
		v.Changed = []string{}
	}
	if len(v.Snapshot) == 0 {
		// A version that keeps changes only (ADR 0050) has no snapshot:
		// JSON null, read back as nil whatever the driver gives.
		v.Snapshot = nil
	}
	return v
}

// Migration creates the versions table.
var Migration = db.Migration{
	Name: "2026_12_07_000001_create_pannier_versions_table",
	Run: func(ctx context.Context) error {
		return schema.Create(ctx, Table, func(table *schema.Blueprint) {
			table.UUID("id").Primary()
			table.String("subject").Length(100)
			table.UUID("subject_id")
			table.BigInteger("number")
			table.String("op").Length(20)
			table.String("actor_kind").Length(20)
			table.String("actor_id").Length(100).Nullable()
			table.String("actor_name")
			table.UUID("changeset_id").Index()
			table.JSON("changed")
			table.JSON("snapshot")
			table.Timestamp("created_at")
			table.Unique("subject", "subject_id", "number")
		})
	},
}

// CreatedAtIndexMigration indexes the versions by time, which every activity
// feed sorts by (Recent).
var CreatedAtIndexMigration = db.Migration{
	Name: "2026_12_08_000070_index_pannier_versions_created_at",
	Run: func(ctx context.Context) error {
		return schema.Alter(ctx, Table, func(table *schema.Blueprint) {
			table.Index("created_at")
		})
	},
}

// CauseMigration adds the column that says why a version was saved (ADR
// 0052). Versions written before it have none (NULL). Migrations run in
// the order of their names, and later ones read versions, so its name
// sorts right after the versions table's creation, though it was added
// on 2026-12-16.
var CauseMigration = db.Migration{
	Name: "2026_12_07_000001_update_pannier_versions_add_cause",
	Run: func(ctx context.Context) error {
		return schema.Alter(ctx, Table, func(table *schema.Blueprint) {
			table.JSON("cause").Nullable()
		})
	},
}

func newID() string {
	return uuid.Must(uuid.NewV7()).String()
}

func nullable(s string) any {
	if s == "" {
		return nil
	}
	return s
}

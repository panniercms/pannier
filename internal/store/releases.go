package store

import (
	"context"
	"errors"
	"maps"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"go.laravel.com/db"
	"go.laravel.com/schema"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/i18n"
	"github.com/panniercms/pannier/internal/audit"
	"github.com/panniercms/pannier/internal/brand"
	"github.com/panniercms/pannier/internal/version"
	pannierschema "github.com/panniercms/pannier/schema"
)

// Releases (ADR 0031, section 3): a named set of changes to records of
// collections with drafts, published together in one transaction and one
// changeset, now or at a time, previewable as a whole, and revertible.
//
// An item of a release pins a version of a record's working copy, as a
// schedule does (ADR 0024): editors keep working, and the item says
// "changed since added" until someone updates it. Publishing publishes the
// pinned versions, never a later save. The pinned content is also copied
// into the collection's release table (pannierschema.ReleaseTable), one row
// per record and release, which only previews read: it is derived from the
// pins, so the planner may rebuild it at any time.
//
// Every write is a version under ReleaseTable with the release's ID; adding,
// updating and removing items are updates of the release, whose snapshot
// lists its items.

// The releases' tables.
var (
	// ReleaseTable holds the releases.
	ReleaseTable = brand.Table("releases")
	// ReleaseItemTable holds what each release does to each record.
	ReleaseItemTable = brand.Table("release_items")
)

// releaseIDColumn is the column of a release table that names the release
// a row belongs to. Its leading underscore keeps it apart from field names.
const releaseIDColumn = "_release_id"

// ReleaseMigration creates the releases' tables. The release copies of each
// collection are tables of the schema planner (pannier:migrate), like the
// published ones.
var ReleaseMigration = db.Migration{
	Name: "2026_12_10_000910_create_pannier_releases_tables",
	Run: func(ctx context.Context) error {
		if err := schema.Create(ctx, ReleaseTable, func(table *schema.Blueprint) {
			table.UUID("id").Primary()
			table.String("title").Length(MaxReleaseTitle)
			table.Text("description").Nullable()
			table.String("status").Length(20).Index()
			table.BigInteger("revision")
			table.Timestamp("publish_at").Nullable()
			table.Timestamp("published_at").Nullable()
			table.UUID("published_changeset_id").Nullable()
			table.UUID("reverted_changeset_id").Nullable()
			table.Text("error").Nullable()
			table.JSON("error_text").Nullable()
			table.String("created_by_kind").Length(20)
			table.String("created_by_id").Length(100).Nullable()
			table.String("created_by_name")
			table.Timestamp("created_at")
			table.Timestamp("updated_at")
		}); err != nil {
			return err
		}
		return schema.Create(ctx, ReleaseItemTable, func(table *schema.Blueprint) {
			table.UUID("release_id")
			table.String("subject").Length(100)
			table.UUID("subject_id")
			table.String("action").Length(20)
			table.BigInteger("version")
			table.BigInteger("base")
			table.BigInteger("previous").Nullable()
			table.String("added_by_kind").Length(20)
			table.String("added_by_id").Length(100).Nullable()
			table.String("added_by_name")
			table.Timestamp("added_at")
			table.Primary("release_id", "subject", "subject_id")
			table.Index("subject", "subject_id")
			table.Foreign("release_id").References(ReleaseTable, "id").CascadeOnDelete()
		})
	},
}

// Limits on a release.
const (
	// MaxReleaseTitle is how long a release's title may be, in characters.
	MaxReleaseTitle = 120
	// MaxReleaseDescription is how long its description may be.
	MaxReleaseDescription = 2000
	// MaxReleaseItems is how many records one release may hold: it is
	// published in one transaction.
	MaxReleaseItems = 500
)

// ReleaseStatus is where a release stands.
type ReleaseStatus string

// The statuses of a release. Publishing happens in one transaction, so no
// release is ever seen half published.
const (
	// ReleaseOpen: its items may change, and it may be published or
	// scheduled.
	ReleaseOpen ReleaseStatus = "open"
	// ReleaseScheduled: it is published at PublishAt. Its items cannot
	// change until it is unscheduled.
	ReleaseScheduled ReleaseStatus = "scheduled"
	// ReleasePublished: its items were published together. It may be
	// reverted.
	ReleasePublished ReleaseStatus = "published"
	// ReleaseReverted: its publish was undone. Its items may change again,
	// and it may be published again.
	ReleaseReverted ReleaseStatus = "reverted"
)

// ReleaseAction is what a release does to a record.
type ReleaseAction string

// The actions of a release item.
const (
	// ReleasePublish publishes the pinned version.
	ReleasePublish ReleaseAction = "publish"
	// ReleaseUnpublish unpublishes the record.
	ReleaseUnpublish ReleaseAction = "unpublish"
)

// ReleaseActor is who created a release or added an item: a user, a token
// or the system, with their name as it was then.
type ReleaseActor = CommentAuthor

// Release is a release, without its items.
type Release struct {
	ID          string        `json:"id"`
	Title       string        `json:"title"`
	Description string        `json:"description"`
	Status      ReleaseStatus `json:"status"`
	// Revision goes up with every change to the release or its items.
	// Publishing, scheduling and reverting take the revision the caller
	// saw, so nobody publishes a release that changed since they looked.
	Revision int64 `json:"revision"`
	// PublishAt is when a scheduled release is published; nil otherwise.
	PublishAt   *time.Time `json:"publish_at"`
	PublishedAt *time.Time `json:"published_at"`
	// PublishedChangeset and RevertedChangeset are the changesets of its
	// publish and of its revert, which Activity opens.
	PublishedChangeset string `json:"published_changeset_id,omitempty"`
	RevertedChangeset  string `json:"reverted_changeset_id,omitempty"`
	// Error says why its schedule last failed, in English; Text is the
	// same as a message the admin writes in the reader's language.
	Error     string       `json:"error,omitempty"`
	Text      i18n.Message `json:"-"`
	CreatedBy ReleaseActor `json:"created_by"`
	CreatedAt time.Time    `json:"created_at"`
	UpdatedAt time.Time    `json:"updated_at"`
	// Items counts the records in it.
	Items int `json:"items"`
}

type releaseRow struct {
	ID                   string     `db:"id"`
	Title                string     `db:"title"`
	Description          *string    `db:"description"`
	Status               string     `db:"status"`
	Revision             int64      `db:"revision"`
	PublishAt            *time.Time `db:"publish_at"`
	PublishedAt          *time.Time `db:"published_at"`
	PublishedChangesetID *string    `db:"published_changeset_id"`
	RevertedChangesetID  *string    `db:"reverted_changeset_id"`
	Error                *string    `db:"error"`
	ErrorText            *string    `db:"error_text"`
	CreatedByKind        string     `db:"created_by_kind"`
	CreatedByID          *string    `db:"created_by_id"`
	CreatedByName        string     `db:"created_by_name"`
	CreatedAt            time.Time  `db:"created_at"`
	UpdatedAt            time.Time  `db:"updated_at"`
}

func utcPtr(t *time.Time) *time.Time {
	if t == nil {
		return nil
	}
	u := t.UTC()
	return &u
}

func (r releaseRow) release() Release {
	rel := Release{
		ID: r.ID, Title: r.Title, Description: deref(r.Description), Status: ReleaseStatus(r.Status),
		Revision: r.Revision, PublishAt: utcPtr(r.PublishAt), PublishedAt: utcPtr(r.PublishedAt),
		PublishedChangeset: deref(r.PublishedChangesetID), RevertedChangeset: deref(r.RevertedChangesetID),
		Error:     deref(r.Error),
		CreatedBy: ReleaseActor{Kind: access.PrincipalKind(r.CreatedByKind), ID: deref(r.CreatedByID), Name: r.CreatedByName},
		CreatedAt: r.CreatedAt.UTC(), UpdatedAt: r.UpdatedAt.UTC(),
	}
	if r.ErrorText != nil {
		rel.Text, _ = i18n.Decode([]byte(*r.ErrorText))
	}
	return rel
}

// ReleaseItem is what a release does to one record.
type ReleaseItem struct {
	Collection string        `json:"collection"`
	RecordID   string        `json:"record_id"`
	Action     ReleaseAction `json:"action"`
	// Version is the save of the working copy the item publishes, pinned
	// when it was added or last updated; zero for an unpublish.
	Version int64 `json:"version"`
	// Base is the number of the record's latest publish or unpublish
	// version when the item was added (zero when it never was): a publish
	// outside the release since moves it, which is a conflict.
	Base int64 `json:"base"`
	// Previous is, once the release is published, the save whose content
	// was published before it (what a revert brings back), or nil when the
	// record was not published.
	Previous *int64       `json:"previous"`
	AddedBy  ReleaseActor `json:"added_by"`
	AddedAt  time.Time    `json:"added_at"`

	// What is true of the record now, filled in by Store.Release.

	// Title is the record's title as its working copy has it.
	Title any `json:"title"`
	// Latest is the record's latest save.
	Latest int64 `json:"latest"`
	// Live is the number of its latest publish or unpublish version now.
	Live int64 `json:"live"`
	// Missing says the record was deleted: the item is invalid until it
	// is removed.
	Missing bool `json:"missing"`
	// ChangedSinceAdded says the working copy was saved after the pinned
	// version: not a conflict, but Update pins the latest.
	ChangedSinceAdded bool `json:"changed_since_added"`
	// Conflict says the record was published or unpublished outside the
	// release since the item was added. Publishing refuses until it is
	// resolved: keep the release's version, update to the latest working
	// copy, or remove the item.
	Conflict bool `json:"conflict"`
	// ChangedSincePublished says, for a published release, that the
	// record's published state changed after the release published it: a
	// revert leaves it alone unless it is chosen.
	ChangedSincePublished bool `json:"changed_since_published"`
}

type releaseItemRow struct {
	ReleaseID   string    `db:"release_id"`
	Subject     string    `db:"subject"`
	SubjectID   string    `db:"subject_id"`
	Action      string    `db:"action"`
	Version     int64     `db:"version"`
	Base        int64     `db:"base"`
	Previous    *int64    `db:"previous"`
	AddedByKind string    `db:"added_by_kind"`
	AddedByID   *string   `db:"added_by_id"`
	AddedByName string    `db:"added_by_name"`
	AddedAt     time.Time `db:"added_at"`
}

func (r releaseItemRow) item() ReleaseItem {
	return ReleaseItem{
		Collection: r.Subject, RecordID: r.SubjectID, Action: ReleaseAction(r.Action), Version: r.Version,
		Base: r.Base, Previous: r.Previous,
		AddedBy: ReleaseActor{Kind: access.PrincipalKind(r.AddedByKind), ID: deref(r.AddedByID), Name: r.AddedByName},
		AddedAt: r.AddedAt.UTC(),
	}
}

// key names an item in problems and in a revert's choice.
func (it ReleaseItem) key() string { return it.Collection + "/" + it.RecordID }

// ReleaseProblem is something in the way of publishing or scheduling a
// release, or worth knowing before: Item names the record
// ("collection/id"), or is empty for the release as a whole.
type ReleaseProblem struct {
	Item string `json:"item,omitempty"`
	// Code is "conflict", "missing", "invalid", "approval", "denied",
	// "scheduled", "empty" or, for a warning, "link".
	Code    string       `json:"code"`
	Message string       `json:"message"`
	Text    i18n.Message `json:"-"`
	// Linked is, for a link warning, the record linked to that is neither
	// published nor in the release.
	Linked *LinkedRecord `json:"linked,omitempty"`
}

func releaseProblem(item, code string, m i18n.Message) ReleaseProblem {
	return ReleaseProblem{Item: item, Code: code, Message: i18n.English(m), Text: m}
}

// ReleaseDetail is a release with its items and what stands in the way of
// publishing it.
type ReleaseDetail struct {
	Release
	Items []ReleaseItem `json:"items"`
	// Hidden counts the items in collections the reader may not preview,
	// which are left out.
	Hidden int `json:"hidden"`
	// Blockers must be resolved before the release is published or
	// scheduled; Warnings need not be. Both are empty for a release that is
	// published.
	Blockers []ReleaseProblem `json:"blockers"`
	Warnings []ReleaseProblem `json:"warnings"`
}

// ReleaseBlockedError refuses to publish or schedule a release, with every
// reason.
type ReleaseBlockedError struct {
	Problems []ReleaseProblem
}

func (e *ReleaseBlockedError) Error() string {
	var parts []string
	for _, p := range e.Problems {
		parts = append(parts, p.Message)
	}
	return strings.Join(parts, " ")
}

// StatusCode returns 409, Conflict.
func (e *ReleaseBlockedError) StatusCode() int { return 409 }

// ReleaseInput creates or changes a release.
type ReleaseInput struct {
	Title       string `json:"title"`
	Description string `json:"description"`
	// Revision is the release's revision the caller saw, for a change;
	// zero skips the check.
	Revision int64 `json:"_revision"`
}

// ReleaseItemInput adds a record to a release, or changes what it does.
type ReleaseItemInput struct {
	Collection string        `json:"collection"`
	ID         string        `json:"id"`
	Action     ReleaseAction `json:"action"`
	// Expect is the version of the record the caller last saw, as for
	// PublishOptions: a record saved after it is refused with a
	// ConflictError, so nobody adds a change they have not seen. Zero
	// skips the check.
	Expect int64 `json:"_version"`
	// Revision is the release's revision the caller saw; zero skips the
	// check.
	Revision int64 `json:"_revision"`
}

// ReleaseResolve is how an item is brought up to date.
type ReleaseResolve string

// The ways of updating an item.
const (
	// ResolveLatest pins the record's latest save, and accepts what is
	// published now as the item's base: "Update" in the admin, which also
	// resolves a conflict.
	ResolveLatest ReleaseResolve = "latest"
	// ResolveKeep keeps the pinned version and accepts what is published
	// now as the base: the release's version will overwrite the live
	// change.
	ResolveKeep ReleaseResolve = "keep"
)

// ReleaseChange is a release published, reverted or whose schedule failed,
// for notifications and webhooks. Pannier's root package receives it inside
// the write's transaction (WithReleaseChanges) and acts on it after the commit.
type ReleaseChange struct {
	// Kind is ReleaseChangePublished, ReleaseChangeReverted or
	// ReleaseChangeFailed.
	Kind    string
	Release Release
	Items   []ReleaseItem
	Actor   access.Principal
	// ChangesetID is the changeset of the publish or revert.
	ChangesetID string
}

// The kinds of ReleaseChange.
const (
	ReleaseChangePublished = "published"
	ReleaseChangeReverted  = "reverted"
	ReleaseChangeFailed    = "failed"
)

// WithReleaseChanges hands every release published, reverted or failed to
// changed, inside the write's transaction; an error rolls the write back.
func WithReleaseChanges(changed func(ctx context.Context, c ReleaseChange) error) Option {
	return func(s *Store) { s.onRelease = changed }
}

func (s *Store) tellRelease(ctx context.Context, change ReleaseChange) error {
	if s.onRelease == nil {
		return nil
	}
	return s.onRelease(ctx, change)
}

// releaseKey is the context key of the release a write publishes or
// reverts, which hooks see as Event.Release.
type releaseKey struct{}

// releaseWrite is the release a write publishes or reverts, and whether
// it reverts it.
type releaseWrite struct {
	id       string
	reverted bool
}

func withRelease(ctx context.Context, id string, reverted bool) context.Context {
	return context.WithValue(ctx, releaseKey{}, releaseWrite{id: id, reverted: reverted})
}

func releaseOf(ctx context.Context) string {
	r, _ := ctx.Value(releaseKey{}).(releaseWrite)
	return r.id
}

// causedBy returns ctx for the Append of the record version e writes: it
// says why the version was saved (ADR 0052), from the restore or the copy
// e is, and for a publish or an unpublish the release whose publish or
// revert made it. Only that Append gets it: the hooks, and the versions of
// Pannier's own tables written beside it, run with ctx. changed are the
// fields the version records as changed.
func causedBy(ctx context.Context, e *Event, changed []string) context.Context {
	cause := version.Cause{RestoredFrom: e.RestoredFrom, CopyOf: e.CopyOf}
	if n, ok := ctx.Value(aiNoteKey{}).(aiNote); ok && e.Op == version.Updated && e.Collection != nil && n.collection == e.Collection.Name && n.id == e.ID {
		cause.AI = aiSaved(n, changed)
	}
	if e.Op == version.Published || e.Op == version.Unpublished {
		r, _ := ctx.Value(releaseKey{}).(releaseWrite)
		cause.Release, cause.Reverted = r.id, r.id != "" && r.reverted
	}
	if n, ok := ctx.Value(causeNoteKey{}).(causeNote); ok && e.Collection != nil && n.collection == e.Collection.Name && n.id == e.ID {
		if e.Op == version.Published {
			cause.WithoutApproval = n.cause.WithoutApproval
		}
		if e.Op == version.Updated {
			cause.RemovedLocale = n.cause.RemovedLocale
		}
	}
	return version.WithCause(ctx, cause)
}

type causeNoteKey struct{}

// causeNote is a cause the store learned before it wrote a record's
// version: a publish whose approval was skipped, an update that removed a
// translation. It names the record, so a hook's write to another record
// with the same context does not take it.
type causeNote struct {
	collection, id string
	cause          version.Cause
}

// noteCause returns ctx carrying cause for the next version of the record
// id of collection that causedBy describes.
func noteCause(ctx context.Context, collection, id string, cause version.Cause) context.Context {
	return context.WithValue(ctx, causeNoteKey{}, causeNote{collection: collection, id: id, cause: cause})
}

type aiNoteKey struct{}

// aiNote is what a form reports of the AI suggestions in a save of one
// record (ADR 0053, section 7).
type aiNote struct {
	collection, id string
	cause          version.AICause
	// by names the task that filled each field, when the form says.
	by map[string]string
}

// WithAI returns ctx carrying the AI suggestions that the form saving the
// record id of collection reports (ADR 0053, section 7): the fields AI
// filled that the person did not edit, the tasks and the model. The
// update's version gets an "ai" cause with the fields among them that it
// changes, or none when it changes none of them. by names the task that
// filled each field, so the cause keeps only the tasks of the fields it
// keeps; nil keeps every task. It is the person's own client reporting on
// itself, and is shown as such.
func WithAI(ctx context.Context, collection, id string, cause version.AICause, by map[string]string) context.Context {
	return context.WithValue(ctx, aiNoteKey{}, aiNote{collection: collection, id: id, cause: cause, by: by})
}

// aiSaved returns the cause of an AI note for a version that changed
// changed: the noted fields it changed, a localized field named alone
// although changed names it with its locale ("title.de"), and the tasks
// that filled those fields when the note says which (else all its tasks);
// nil when it changed none.
func aiSaved(n aiNote, changed []string) *version.AICause {
	note := n.cause
	var fields []string
	for _, f := range note.Fields {
		hit := slices.ContainsFunc(changed, func(c string) bool { return c == f || strings.HasPrefix(c, f+".") })
		if hit && !slices.Contains(fields, f) {
			fields = append(fields, f)
		}
	}
	if len(fields) == 0 || len(note.Tasks) == 0 {
		return nil
	}
	slices.Sort(fields)
	var tasks []string
	for _, f := range fields {
		if task := n.by[f]; slices.Contains(note.Tasks, task) {
			tasks = append(tasks, task)
		}
	}
	if len(tasks) == 0 {
		tasks = slices.Clone(note.Tasks)
	}
	slices.Sort(tasks)
	return &version.AICause{Tasks: slices.Compact(tasks), Fields: fields, Model: note.Model}
}

// releasesReady reports whether the releases' tables exist, so a store used
// before pannier:migrate ran them works as it did before.
func releasesReady(ctx context.Context) bool {
	return audit.Ready(ctx, ReleaseTable)
}

// --- Reading ------------------------------------------------------------------

// ReleasesQuery narrows a list of releases.
type ReleasesQuery struct {
	// Status keeps the releases with any of these statuses; empty keeps
	// all.
	Status []ReleaseStatus
}

// Releases lists the releases, the most recently changed first. It needs
// read on access.Releases.
func (s *Store) Releases(ctx context.Context, p access.Principal, q ReleasesQuery) ([]Release, error) {
	if d := s.decide(ctx, p, access.Read, access.Releases); !d.Allowed {
		return nil, &DeniedError{Decision: d}
	}
	if !releasesReady(ctx) {
		return []Release{}, nil
	}
	query := db.Table(ReleaseTable).OrderByDesc("updated_at").OrderByDesc("id")
	if len(q.Status) > 0 {
		names := make([]string, len(q.Status))
		for i, st := range q.Status {
			names[i] = string(st)
		}
		query = query.WhereIn("status", names)
	}
	var rows []releaseRow
	if err := query.GetInto(ctx, &rows); err != nil {
		return nil, err
	}
	out := make([]Release, 0, len(rows))
	ids := make([]string, 0, len(rows))
	for _, r := range rows {
		out = append(out, r.release())
		ids = append(ids, r.ID)
	}
	counts, err := itemCounts(ctx, ids)
	if err != nil {
		return nil, err
	}
	for i := range out {
		out[i].Items = counts[out[i].ID]
	}
	return out, nil
}

func itemCounts(ctx context.Context, ids []string) (map[string]int, error) {
	out := map[string]int{}
	if len(ids) == 0 {
		return out, nil
	}
	var rows []struct {
		ReleaseID string `db:"release_id"`
		N         int    `db:"n"`
	}
	err := db.Table(ReleaseItemTable).SelectRaw("release_id, count(*) as n").WhereIn("release_id", ids).
		GroupBy("release_id").GetInto(ctx, &rows)
	if err != nil {
		return nil, err
	}
	for _, r := range rows {
		out[r.ReleaseID] = r.N
	}
	return out, nil
}

// Release returns one release with its items, each with what is true of
// its record now, and what stands in the way of publishing it. It needs
// read on access.Releases; items in collections the principal may not
// preview, and records of others where they reach only their own, are
// left out and counted in Hidden, with the problems that name them.
func (s *Store) Release(ctx context.Context, p access.Principal, id string) (ReleaseDetail, error) {
	if d := s.decide(ctx, p, access.Read, access.Releases); !d.Allowed {
		return ReleaseDetail{}, &DeniedError{Decision: d}
	}
	rel, err := findRelease(ctx, id)
	if err != nil {
		return ReleaseDetail{}, err
	}
	items, err := itemsOf(ctx, rel.ID)
	if err != nil {
		return ReleaseDetail{}, err
	}
	rel.Items = len(items)
	if err := s.itemStates(ctx, rel, items); err != nil {
		return ReleaseDetail{}, err
	}
	detail := ReleaseDetail{Release: rel, Items: []ReleaseItem{}, Blockers: []ReleaseProblem{}, Warnings: []ReleaseProblem{}}
	dec := s.decisions(p, true)
	hidden := map[string]bool{}
	for _, it := range items {
		shown, err := s.showsReleaseItem(ctx, dec, it)
		if err != nil {
			return ReleaseDetail{}, err
		}
		if !shown {
			detail.Hidden++
			hidden[it.key()] = true
			continue
		}
		detail.Items = append(detail.Items, it)
	}
	if rel.Status == ReleaseOpen || rel.Status == ReleaseReverted || rel.Status == ReleaseScheduled {
		detail.Blockers, err = s.releaseBlockers(ctx, p, rel, items, rel.Status != ReleaseScheduled)
		if err != nil {
			return ReleaseDetail{}, err
		}
		detail.Warnings, err = s.releaseWarnings(ctx, p, items)
		if err != nil {
			return ReleaseDetail{}, err
		}
		// A problem with an item left out would name its record.
		shown := func(pr ReleaseProblem) bool { return pr.Item == "" || !hidden[pr.Item] }
		detail.Blockers = slices.DeleteFunc(detail.Blockers, func(pr ReleaseProblem) bool { return !shown(pr) })
		detail.Warnings = slices.DeleteFunc(detail.Warnings, func(pr ReleaseProblem) bool { return !shown(pr) })
	}
	return detail, nil
}

// showsReleaseItem reports whether the release detail shows it to the
// reader dec decides for: they may preview its collection and, when they
// reach only their own records there (ADR 0043), the record is theirs.
func (s *Store) showsReleaseItem(ctx context.Context, dec *decisions, it ReleaseItem) (bool, error) {
	if _, err := dec.allowRead(ctx, it.Collection); err != nil {
		var denied *DeniedError
		if errors.As(err, &denied) || errors.Is(err, ErrUnknownCollection) {
			return false, nil
		}
		return false, err
	}
	rule := dec.rules[it.Collection]
	if rule == nil {
		return true, nil
	}
	c := s.reg.Collection(it.Collection)
	if c == nil {
		return false, nil
	}
	err := s.reachesRecord(ctx, c, rule, it.RecordID)
	if errors.Is(err, ErrNotFound) {
		return false, nil
	}
	return err == nil, err
}

// ReleasesOf lists the releases that hold a record, with the item of each,
// for the editor's "In releases" list. It needs read on access.Releases and
// preview on the collection; without the first it returns none.
func (s *Store) ReleasesOf(ctx context.Context, p access.Principal, collection, id string) ([]ReleaseDetail, error) {
	if d := s.decide(ctx, p, access.Read, access.Releases); !d.Allowed || !releasesReady(ctx) {
		return []ReleaseDetail{}, nil
	}
	c, _, rule, err := s.allowHistory(ctx, p, collection)
	if err != nil {
		return nil, err
	}
	if err := s.reachesRecord(ctx, c, rule, id); err != nil {
		return nil, err
	}
	var rows []releaseItemRow
	if err := db.Table(ReleaseItemTable).WhereEq("subject", c.Name).WhereEq("subject_id", id).GetInto(ctx, &rows); err != nil {
		return nil, err
	}
	out := []ReleaseDetail{}
	for _, r := range rows {
		rel, err := findRelease(ctx, r.ReleaseID)
		if err != nil {
			return nil, err
		}
		it := r.item()
		items := []ReleaseItem{it}
		if err := s.itemStates(ctx, rel, items); err != nil {
			return nil, err
		}
		out = append(out, ReleaseDetail{Release: rel, Items: items, Blockers: []ReleaseProblem{}, Warnings: []ReleaseProblem{}})
	}
	slices.SortFunc(out, func(a, b ReleaseDetail) int { return b.UpdatedAt.Compare(a.UpdatedAt) })
	return out, nil
}

func findRelease(ctx context.Context, id string) (Release, error) {
	if !releasesReady(ctx) || !looksLikeUUID(id) {
		return Release{}, ErrNotFound
	}
	var r releaseRow
	err := db.Table(ReleaseTable).WhereEq("id", id).FirstInto(ctx, &r)
	if db.IsNotFound(err) {
		return Release{}, ErrNotFound
	}
	if err != nil {
		return Release{}, err
	}
	return r.release(), nil
}

// itemsOf returns a release's items in the order they were added.
func itemsOf(ctx context.Context, id string) ([]ReleaseItem, error) {
	var rows []releaseItemRow
	if err := db.Table(ReleaseItemTable).WhereEq("release_id", id).OrderBy("added_at").OrderBy("subject").OrderBy("subject_id").GetInto(ctx, &rows); err != nil {
		return nil, err
	}
	out := make([]ReleaseItem, len(rows))
	for i, r := range rows {
		out[i] = r.item()
	}
	return out, nil
}

// itemStates fills in what is true of each item's record now.
func (s *Store) itemStates(ctx context.Context, rel Release, items []ReleaseItem) error {
	byCollection := map[string][]int{}
	for i, it := range items {
		byCollection[it.Collection] = append(byCollection[it.Collection], i)
	}
	for _, name := range slices.Sorted(maps.Keys(byCollection)) {
		c := s.reg.Collection(name)
		idx := byCollection[name]
		if c == nil || !c.Drafts {
			for _, i := range idx {
				items[i].Missing = true
			}
			continue
		}
		ids := make([]string, len(idx))
		for j, i := range idx {
			ids[j] = items[i].RecordID
		}
		var rows []struct {
			ID               string `db:"id"`
			PublishedVersion *int64 `db:"_published_version"`
		}
		if err := db.Table(c.Name).Select("id", publishedVersionColumn).WhereIn("id", ids).GetInto(ctx, &rows); err != nil {
			return err
		}
		published := map[string]*int64{}
		for _, r := range rows {
			published[r.ID] = r.PublishedVersion
		}
		titles := map[string]any{}
		if c.TitleField != "" && c.Field(c.TitleField) != nil && c.Field(c.TitleField).HasColumn() {
			records, err := s.query(ctx, working(c), db.Table(c.Name).WhereIn("id", ids))
			if err != nil {
				return err
			}
			for _, r := range records {
				titles[r["id"].(string)] = r[c.TitleField]
			}
		}
		saves, err := version.LatestSaves(ctx, c.Name, ids)
		if err != nil {
			return err
		}
		live, err := latestPublishes(ctx, c.Name, ids)
		if err != nil {
			return err
		}
		for _, i := range idx {
			it := &items[i]
			pv, exists := published[it.RecordID]
			it.Missing = !exists
			it.Title = titles[it.RecordID]
			it.Latest = saves[it.RecordID]
			it.Live = live[it.RecordID]
			if it.Missing {
				continue
			}
			switch rel.Status {
			case ReleasePublished:
				// The release's own publish moved the base; what matters is
				// whether the published state is still the release's.
				if it.Action == ReleasePublish {
					it.ChangedSincePublished = pv == nil || *pv != it.Version
				} else {
					it.ChangedSincePublished = pv != nil
				}
			default:
				it.ChangedSinceAdded = it.Action == ReleasePublish && it.Latest > it.Version
				it.Conflict = it.Live != it.Base
			}
		}
	}
	return nil
}

// latestPublishes returns the number of each record's latest publish or
// unpublish version, or nothing for a record never published.
func latestPublishes(ctx context.Context, collection string, ids []string) (map[string]int64, error) {
	out := map[string]int64{}
	if len(ids) == 0 {
		return out, nil
	}
	var rows []struct {
		SubjectID string `db:"subject_id"`
		Number    int64  `db:"number"`
	}
	err := db.Table(version.Table).SelectRaw("subject_id, max(number) as number").
		WhereEq("subject", collection).WhereIn("subject_id", ids).
		WhereIn("op", []string{string(version.Published), string(version.Unpublished)}).
		GroupBy("subject_id").GetInto(ctx, &rows)
	if err != nil {
		return nil, err
	}
	for _, r := range rows {
		out[r.SubjectID] = r.Number
	}
	return out, nil
}

// --- Writing the release ------------------------------------------------------

// checkReleaseInput trims and checks a release's title and description.
func checkReleaseInput(in ReleaseInput) (ReleaseInput, error) {
	in.Title = strings.TrimSpace(in.Title)
	in.Description = strings.TrimSpace(in.Description)
	var errs i18n.Problems
	switch {
	case in.Title == "":
		errs.Add("title", i18n.M("server.releases.titleRequired"))
	case utf8.RuneCountInString(in.Title) > MaxReleaseTitle:
		errs.Add("title", i18n.M("server.releases.titleTooLong", "max", MaxReleaseTitle))
	}
	if utf8.RuneCountInString(in.Description) > MaxReleaseDescription {
		errs.Add("description", i18n.M("server.releases.descriptionTooLong", "max", MaxReleaseDescription))
	}
	if len(errs) > 0 {
		return in, NewInvalidError(errs)
	}
	return in, nil
}

// CreateRelease makes an open release with no items. It needs create on
// access.Releases.
func (s *Store) CreateRelease(ctx context.Context, p access.Principal, in ReleaseInput) (Release, error) {
	if d := s.decide(ctx, p, access.Create, access.Releases); !d.Allowed {
		return Release{}, &DeniedError{Decision: d}
	}
	in, err := checkReleaseInput(in)
	if err != nil {
		return Release{}, err
	}
	return db.TransactionValue(ctx, func(ctx context.Context) (Release, error) {
		now := s.clock(ctx).UTC().Truncate(time.Microsecond)
		id := uuid.Must(uuid.NewV7()).String()
		if err := db.Table(ReleaseTable).Insert(ctx, db.Values{
			"id": id, "title": in.Title, "description": nullString(in.Description), "status": string(ReleaseOpen),
			"revision": int64(1), "created_by_kind": string(p.Kind), "created_by_id": nullString(p.ID),
			"created_by_name": p.Name, "created_at": now, "updated_at": now,
		}); err != nil {
			return Release{}, err
		}
		rel, err := findRelease(ctx, id)
		if err != nil {
			return Release{}, err
		}
		_, err = version.Append(ctx, p, ReleaseTable, id, version.Created, []string{"title", "description"}, releaseSnapshot(rel, nil))
		return rel, err
	})
}

// UpdateRelease changes a release's title and description. It needs update
// on access.Releases. A published release keeps its title, which is
// history.
func (s *Store) UpdateRelease(ctx context.Context, p access.Principal, id string, in ReleaseInput) (Release, error) {
	if d := s.decide(ctx, p, access.Update, access.Releases); !d.Allowed {
		return Release{}, &DeniedError{Decision: d}
	}
	in, err := checkReleaseInput(in)
	if err != nil {
		return Release{}, err
	}
	return db.TransactionValue(ctx, func(ctx context.Context) (Release, error) {
		before, err := lockRelease(ctx, id, in.Revision)
		if err != nil {
			return Release{}, err
		}
		var changed []string
		if before.Title != in.Title {
			changed = append(changed, "title")
		}
		if before.Description != in.Description {
			changed = append(changed, "description")
		}
		if len(changed) == 0 {
			return before, nil
		}
		if err := s.touchRelease(ctx, before.ID, db.Values{"title": in.Title, "description": nullString(in.Description)}); err != nil {
			return Release{}, err
		}
		return s.appendRelease(ctx, p, before.ID, version.Updated, changed)
	})
}

// DeleteRelease deletes a release, its items and its release copies, and
// cancels its schedule. Its history stays, as does what it published. It
// needs delete on access.Releases.
func (s *Store) DeleteRelease(ctx context.Context, p access.Principal, id string) error {
	if d := s.decide(ctx, p, access.Delete, access.Releases); !d.Allowed {
		return &DeniedError{Decision: d}
	}
	return db.Transaction(ctx, func(ctx context.Context) error {
		rel, err := lockRelease(ctx, id, 0)
		if err != nil {
			return err
		}
		items, err := itemsOf(ctx, rel.ID)
		if err != nil {
			return err
		}
		for _, it := range items {
			if c := s.reg.Collection(it.Collection); c != nil && c.Drafts {
				if err := deleteReleaseCopy(ctx, c, rel.ID, it.RecordID); err != nil {
					return err
				}
			}
		}
		if _, err := db.Table(ReleaseItemTable).WhereEq("release_id", rel.ID).Delete(ctx); err != nil {
			return err
		}
		if _, err := removeSchedules(ctx, ReleaseTable, rel.ID, ""); err != nil {
			return err
		}
		if _, err := db.Table(ReleaseTable).WhereEq("id", rel.ID).Delete(ctx); err != nil {
			return err
		}
		_, err = version.Append(ctx, p, ReleaseTable, rel.ID, version.Deleted, nil, releaseSnapshot(rel, items))
		return err
	})
}

// lockRelease reads a release inside a write's transaction and checks the
// revision the caller saw (zero skips it). On PostgreSQL the row is locked
// until the transaction ends, so two writes to one release take turns.
func lockRelease(ctx context.Context, id string, revision int64) (Release, error) {
	if !releasesReady(ctx) || !looksLikeUUID(id) {
		return Release{}, ErrNotFound
	}
	var r releaseRow
	q := db.Table(ReleaseTable).WhereEq("id", id)
	if !isSQLite(ctx) {
		q = q.LockForUpdate()
	}
	err := q.FirstInto(ctx, &r)
	if db.IsNotFound(err) {
		return Release{}, ErrNotFound
	}
	if err != nil {
		return Release{}, err
	}
	rel := r.release()
	if revision != 0 && revision != rel.Revision {
		return Release{}, NewConflictError(i18n.M("server.releases.stale", "title", rel.Title, "revision", revision, "latest", rel.Revision))
	}
	return rel, nil
}

// touchRelease writes values to a release, bumps its revision and sets
// updated_at.
func (s *Store) touchRelease(ctx context.Context, id string, values db.Values) error {
	if values == nil {
		values = db.Values{}
	}
	values["revision"] = db.Raw(db.From(ctx).Dialect().Quote("revision") + " + 1")
	values["updated_at"] = s.clock(ctx).UTC().Truncate(time.Microsecond)
	_, err := db.Table(ReleaseTable).WhereEq("id", id).Update(ctx, values)
	return err
}

// appendRelease reads a release after a write and appends its version.
func (s *Store) appendRelease(ctx context.Context, p access.Principal, id string, op version.Op, changed []string) (Release, error) {
	rel, err := findRelease(ctx, id)
	if err != nil {
		return Release{}, err
	}
	items, err := itemsOf(ctx, id)
	if err != nil {
		return Release{}, err
	}
	rel.Items = len(items)
	_, err = version.Append(ctx, p, ReleaseTable, id, op, changed, releaseSnapshot(rel, items))
	return rel, err
}

// releaseSnapshot is how a release appears in a version: its settings and
// its items, without what is true of their records now.
func releaseSnapshot(rel Release, items []ReleaseItem) map[string]any {
	list := make([]any, 0, len(items))
	for _, it := range items {
		item := map[string]any{
			"collection": it.Collection, "record_id": it.RecordID, "action": string(it.Action),
			"version": it.Version, "base": it.Base,
		}
		if it.Previous != nil {
			item["previous"] = *it.Previous
		}
		list = append(list, item)
	}
	out := map[string]any{
		"title": rel.Title, "description": rel.Description, "status": string(rel.Status),
		"revision": rel.Revision, "items": list,
	}
	if rel.PublishAt != nil {
		out["publish_at"] = rel.PublishAt.Format(time.RFC3339)
	}
	if rel.Error != "" {
		out["error"] = rel.Error
	}
	return out
}

// --- Items --------------------------------------------------------------------

// editable reports, as an error, why a release's items cannot change now.
func editable(rel Release) error {
	switch rel.Status {
	case ReleaseOpen, ReleaseReverted:
		return nil
	case ReleaseScheduled:
		return NewConflictError(i18n.M("server.releases.frozenScheduled", "title", rel.Title))
	}
	return NewConflictError(i18n.M("server.releases.frozenPublished", "title", rel.Title))
}

// allowItem checks that p may put a record of collection into a release:
// update on access.Releases and preview on the collection, reaching the
// record (ADR 0043). It returns the collection.
func (s *Store) allowItem(ctx context.Context, p access.Principal, collection string) (*pannierschema.Collection, *recordRule, error) {
	if d := s.decide(ctx, p, access.Update, access.Releases); !d.Allowed {
		return nil, nil, &DeniedError{Decision: d}
	}
	c := s.reg.Collection(collection)
	if c == nil {
		return nil, nil, ErrUnknownCollection
	}
	if !c.Drafts {
		return nil, nil, invalidField("collection", i18n.M("server.releases.noDrafts", "collection", c.Label))
	}
	d, rule, err := s.reach(ctx, p, access.Preview, c.Name)
	if err != nil {
		return nil, nil, err
	}
	if !d.Allowed {
		return nil, nil, &DeniedError{Decision: d}
	}
	return c, rule, nil
}

// AddToRelease adds a record to a release, or changes what the release does
// to it. A publish pins the record's latest save; both remember the
// record's latest publish or unpublish, so a publish outside the release
// later is seen as a conflict. It needs update on access.Releases and
// preview on the collection. Only an open or reverted release takes items;
// changing a reverted one opens it again.
func (s *Store) AddToRelease(ctx context.Context, p access.Principal, releaseID string, in ReleaseItemInput) (ReleaseDetail, error) {
	c, rule, err := s.allowItem(ctx, p, in.Collection)
	if err != nil {
		return ReleaseDetail{}, err
	}
	if in.Action == "" {
		in.Action = ReleasePublish
	}
	if in.Action != ReleasePublish && in.Action != ReleaseUnpublish {
		return ReleaseDetail{}, invalidField("action", i18n.M("server.releases.action"))
	}
	err = db.Transaction(ctx, func(ctx context.Context) error {
		rel, err := lockRelease(ctx, releaseID, in.Revision)
		if err != nil {
			return err
		}
		if err := editable(rel); err != nil {
			return err
		}
		if err := s.reachesRecord(ctx, c, rule, in.ID); err != nil {
			return err
		}
		current, err := s.find(ctx, working(c), in.ID)
		if err != nil {
			return err
		}
		existing, err := findItem(ctx, rel.ID, c.Name, in.ID)
		if err != nil && !errors.Is(err, ErrNotFound) {
			return err
		}
		if errors.Is(err, ErrNotFound) {
			n, err := db.Table(ReleaseItemTable).WhereEq("release_id", rel.ID).Count(ctx)
			if err != nil {
				return err
			}
			if n >= MaxReleaseItems {
				return invalidField("id", i18n.M("server.releases.full", "max", MaxReleaseItems))
			}
		}
		saves, err := version.LatestSaves(ctx, c.Name, []string{in.ID})
		if err != nil {
			return err
		}
		latest := saves[in.ID]
		if in.Expect != 0 && (in.Expect > current[pannierschema.VersionKey].(int64) || latest > in.Expect) {
			return NewConflictError(i18n.M("server.releases.staleRecord",
				"document", c.SingularLabel().InSentence(), "version", in.Expect, "latest", latest))
		}
		live, err := latestPublishes(ctx, c.Name, []string{in.ID})
		if err != nil {
			return err
		}
		pinned := int64(0)
		if in.Action == ReleasePublish {
			pinned = latest
		}
		now := s.clock(ctx).UTC().Truncate(time.Microsecond)
		if existing == nil {
			err = db.Table(ReleaseItemTable).Insert(ctx, db.Values{
				"release_id": rel.ID, "subject": c.Name, "subject_id": in.ID, "action": string(in.Action),
				"version": pinned, "base": live[in.ID], "previous": nil,
				"added_by_kind": string(p.Kind), "added_by_id": nullString(p.ID), "added_by_name": p.Name, "added_at": now,
			})
		} else {
			_, err = itemQuery(rel.ID, c.Name, in.ID).Update(ctx, db.Values{
				"action": string(in.Action), "version": pinned, "base": live[in.ID], "previous": nil,
			})
		}
		if err != nil {
			return err
		}
		if err := s.writeReleaseCopy(ctx, c, rel.ID, in.ID, in.Action, pinned); err != nil {
			return err
		}
		return s.itemsChanged(ctx, p, rel)
	})
	if err != nil {
		return ReleaseDetail{}, err
	}
	return s.Release(ctx, p, releaseID)
}

// UpdateReleaseItem brings an item up to date: ResolveLatest pins the
// record's latest save, ResolveKeep keeps the pinned version; both accept
// what is published now, which resolves a conflict. It needs what
// AddToRelease needs.
func (s *Store) UpdateReleaseItem(ctx context.Context, p access.Principal, releaseID, collection, id string, how ReleaseResolve, revision int64) (ReleaseDetail, error) {
	c, rule, err := s.allowItem(ctx, p, collection)
	if err != nil {
		return ReleaseDetail{}, err
	}
	if how != ResolveLatest && how != ResolveKeep {
		return ReleaseDetail{}, invalidField("resolve", i18n.M("server.releases.resolve"))
	}
	err = db.Transaction(ctx, func(ctx context.Context) error {
		rel, err := lockRelease(ctx, releaseID, revision)
		if err != nil {
			return err
		}
		if err := editable(rel); err != nil {
			return err
		}
		if err := s.reachesRecord(ctx, c, rule, id); err != nil {
			return err
		}
		it, err := findItem(ctx, rel.ID, c.Name, id)
		if err != nil {
			return err
		}
		if _, err := s.find(ctx, working(c), id); err != nil {
			return err
		}
		live, err := latestPublishes(ctx, c.Name, []string{id})
		if err != nil {
			return err
		}
		values := db.Values{"base": live[id]}
		pinned := it.Version
		if how == ResolveLatest && it.Action == ReleasePublish {
			saves, err := version.LatestSaves(ctx, c.Name, []string{id})
			if err != nil {
				return err
			}
			pinned = saves[id]
			values["version"] = pinned
		}
		if _, err := itemQuery(rel.ID, c.Name, id).Update(ctx, values); err != nil {
			return err
		}
		if pinned != it.Version {
			if err := s.writeReleaseCopy(ctx, c, rel.ID, id, it.Action, pinned); err != nil {
				return err
			}
		}
		return s.itemsChanged(ctx, p, rel)
	})
	if err != nil {
		return ReleaseDetail{}, err
	}
	return s.Release(ctx, p, releaseID)
}

// RemoveFromRelease takes a record out of a release. It needs update on
// access.Releases and preview on the collection; a record deleted since may
// always be removed by whoever may update the release.
func (s *Store) RemoveFromRelease(ctx context.Context, p access.Principal, releaseID, collection, id string, revision int64) (ReleaseDetail, error) {
	if d := s.decide(ctx, p, access.Update, access.Releases); !d.Allowed {
		return ReleaseDetail{}, &DeniedError{Decision: d}
	}
	c := s.reg.Collection(collection)
	err := db.Transaction(ctx, func(ctx context.Context) error {
		rel, err := lockRelease(ctx, releaseID, revision)
		if err != nil {
			return err
		}
		if err := editable(rel); err != nil {
			return err
		}
		name := collection
		if c != nil {
			name = c.Name
		}
		if _, err := findItem(ctx, rel.ID, name, id); err != nil {
			return err
		}
		if c != nil && c.Drafts {
			if _, err := s.find(ctx, working(c), id); err == nil {
				// The record still exists: removing it is a change to it
				// as much as to the release.
				d, rule, err := s.reach(ctx, p, access.Preview, c.Name)
				if err != nil {
					return err
				}
				if !d.Allowed {
					return &DeniedError{Decision: d}
				}
				if err := s.reachesRecord(ctx, c, rule, id); err != nil {
					return err
				}
			}
			if err := deleteReleaseCopy(ctx, c, rel.ID, id); err != nil {
				return err
			}
		}
		if _, err := itemQuery(rel.ID, name, id).Delete(ctx); err != nil {
			return err
		}
		return s.itemsChanged(ctx, p, rel)
	})
	if err != nil {
		return ReleaseDetail{}, err
	}
	return s.Release(ctx, p, releaseID)
}

// itemsChanged records a change to a release's items: its revision goes
// up, a reverted release is open again, and a version lists the items.
func (s *Store) itemsChanged(ctx context.Context, p access.Principal, rel Release) error {
	values := db.Values{}
	changed := []string{"items"}
	if rel.Status == ReleaseReverted {
		values["status"] = string(ReleaseOpen)
		changed = append(changed, "status")
	}
	if err := s.touchRelease(ctx, rel.ID, values); err != nil {
		return err
	}
	_, err := s.appendRelease(ctx, p, rel.ID, version.Updated, changed)
	return err
}

func itemQuery(releaseID, collection, id string) *db.Query {
	return db.Table(ReleaseItemTable).WhereEq("release_id", releaseID).WhereEq("subject", collection).WhereEq("subject_id", id)
}

func findItem(ctx context.Context, releaseID, collection, id string) (*ReleaseItem, error) {
	if !looksLikeUUID(id) {
		return nil, ErrNotFound
	}
	var r releaseItemRow
	err := itemQuery(releaseID, collection, id).FirstInto(ctx, &r)
	if db.IsNotFound(err) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	it := r.item()
	return &it, nil
}

// --- Release copies -----------------------------------------------------------

// releaseCopiesReady reports whether c's release table exists: the planner
// makes it, so until pannier:migrate runs, items have no copy to preview.
func releaseCopiesReady(ctx context.Context, c *pannierschema.Collection) bool {
	return audit.Ready(ctx, pannierschema.ReleaseTable(c))
}

// writeReleaseCopy puts the pinned version of a record into c's release
// table for the release, or takes it out for an unpublish. The copy holds
// the default locale's values of the columns, as the snapshot has them;
// a value that would not be stored as it is (a field whose kind changed
// since) is left empty. It is what previews filter and sort on.
func (s *Store) writeReleaseCopy(ctx context.Context, c *pannierschema.Collection, releaseID, id string, action ReleaseAction, pinned int64) error {
	if !releaseCopiesReady(ctx, c) {
		return nil
	}
	if err := deleteReleaseCopy(ctx, c, releaseID, id); err != nil {
		return err
	}
	if action != ReleasePublish {
		return nil
	}
	v, err := version.Get(ctx, c.Name, id, pinned)
	if err != nil {
		return err
	}
	row, err := s.releaseCopyRow(c, v)
	if err != nil {
		return err
	}
	row[releaseIDColumn] = releaseID
	return db.Table(pannierschema.ReleaseTable(c)).Insert(ctx, row)
}

// releaseCopyRow returns the row of a release table that holds version v.
func (s *Store) releaseCopyRow(c *pannierschema.Collection, v version.Version) (db.Values, error) {
	record, _, _, err := s.snapshotOf(c, v, nil, nil)
	if err != nil {
		return nil, err
	}
	for _, f := range c.Fields {
		if _, ok := record[f.Name]; !ok && f.RenamedFrom != "" {
			record[f.Name] = record[f.RenamedFrom]
		}
	}
	input, err := jsonInput(c, record)
	if err != nil {
		return nil, err
	}
	values, _ := c.ValidateDraft(input, pannierschema.Create, nil)
	row := columnValues(c, values)
	for _, f := range columnFields(c) {
		if _, ok := row[f.Name]; !ok {
			row[f.Name] = nil
		}
	}
	row["id"] = v.SubjectID
	row["version"] = v.Number
	row["created_at"] = parseTime(record[pannierschema.CreatedAtKey])
	row["updated_at"] = parseTime(record[pannierschema.UpdatedAtKey])
	row["created_by"] = record[pannierschema.CreatedByKey]
	row["updated_by"] = record[pannierschema.UpdatedByKey]
	row[ownerColumn] = record[pannierschema.OwnerKey]
	return row, nil
}

func deleteReleaseCopy(ctx context.Context, c *pannierschema.Collection, releaseID, id string) error {
	if !releaseCopiesReady(ctx, c) {
		return nil
	}
	_, err := db.Table(pannierschema.ReleaseTable(c)).WhereEq(releaseIDColumn, releaseID).WhereEq("id", id).Delete(ctx)
	return err
}

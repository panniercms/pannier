package audit

import (
	"context"
	"fmt"
	"slices"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/schema"

	"github.com/panniercms/pannier/access"
)

// Changeset is where a changeset came from: one row per changeset, written
// with its first version.
type Changeset struct {
	ID        string               `json:"id"`
	CreatedAt time.Time            `json:"created_at"`
	ActorKind access.PrincipalKind `json:"actor_kind"`
	ActorID   string               `json:"actor_id,omitempty"`
	ActorName string               `json:"actor_name"`
	Via       Via                  `json:"via"`
	IP        string               `json:"ip,omitempty"`
	UserAgent string               `json:"user_agent,omitempty"`
	RequestID string               `json:"request_id,omitempty"`
	Host      string               `json:"host,omitempty"`
	Note      string               `json:"note,omitempty"`
	// Client is the agent's self-reported name and version (ADR 0039).
	Client string `json:"client,omitempty"`
	// Release is the release the changeset published or reverted (ADR
	// 0031), or empty.
	Release string `json:"release_id,omitempty"`
	// Action is the record action that made the changeset (ADR 0050), and
	// ActionBy the person who ran it, or empty.
	Action   string    `json:"action,omitempty"`
	ActionBy *ActorRef `json:"action_by,omitempty"`
	// Job is the job or workflow that made the changeset (ADR 0050,
	// section 6), with Via job or workflow, and JobID its ID or run.
	Job   string `json:"job,omitempty"`
	JobID string `json:"job_id,omitempty"`
}

// ActorRef names a person or program without their role: who ran a
// record action.
type ActorRef struct {
	Kind access.PrincipalKind `json:"kind"`
	ID   string               `json:"id,omitempty"`
	Name string               `json:"name"`
}

// WriteChangeset records where changeset id came from, from the origin in
// ctx, unless it is recorded already. version.Append calls it with every
// version, in the version's transaction; only the first call of a
// changeset inserts a row (INSERT … ON CONFLICT DO NOTHING).
func WriteChangeset(ctx context.Context, id string, actor access.Principal, at time.Time) error {
	if !Ready(ctx, ChangesetTable) {
		return nil
	}
	o := originOrSystem(ctx)
	values := db.Values{
		"id":         id,
		"created_at": at.UTC(),
		"actor_kind": string(actor.Kind),
		"actor_id":   nullable(actor.ID),
		"actor_name": actor.Name,
		"via":        string(o.Via),
		"ip":         nullable(truncate(o.IP, 45)),
		"user_agent": nullable(truncate(o.UserAgent, 255)),
		"request_id": nullable(truncate(o.RequestID, 100)),
		"host":       nullable(truncate(o.Host, 255)),
		"note":       nullable(o.Note),
	}
	if o.Client != "" && hasClientColumn(ctx) {
		values["client"] = truncate(o.Client, MaxClient)
	}
	if o.Release != "" && hasReleaseColumn(ctx) {
		values["release_id"] = o.Release
	}
	if o.ActionID != "" && hasActionColumns(ctx) {
		values["action"] = truncate(o.ActionID, MaxAction)
		if by := o.ActionBy; by != nil {
			values["action_by_kind"] = string(by.Kind)
			values["action_by_id"] = nullable(by.ID)
			values["action_by_name"] = truncate(by.Name, 255)
		}
	}
	if (o.Job != "" || o.JobID != "") && hasJobColumns(ctx) {
		values["job"] = nullable(truncate(o.Job, MaxJob))
		values["job_id"] = nullable(truncate(o.JobID, 100))
	}
	_, err := db.Table(ChangesetTable).InsertOrIgnore(ctx, values)
	if err != nil {
		return fmt.Errorf("audit: record the changeset: %w", err)
	}
	return nil
}

// Changesets returns the changesets with these IDs, by ID. IDs without a
// row (changesets older than the table) are left out.
func Changesets(ctx context.Context, ids []string) (map[string]Changeset, error) {
	out := map[string]Changeset{}
	if len(ids) == 0 || !Ready(ctx, ChangesetTable) {
		return out, nil
	}
	var rows []changesetRow
	if err := db.Table(ChangesetTable).Select(changesetColumns...).WhereIn("id", ids).GetInto(ctx, &rows); err != nil {
		return nil, fmt.Errorf("audit: read changesets: %w", err)
	}
	byID := map[string]*Changeset{}
	for _, r := range rows {
		c := r.changeset()
		byID[r.ID] = &c
	}
	if err := withActions(ctx, byID); err != nil {
		return nil, err
	}
	if err := withJobs(ctx, byID); err != nil {
		return nil, err
	}
	for id, c := range byID {
		out[id] = *c
	}
	return out, nil
}

// changesetColumns are the columns changesetRow reads.
var changesetColumns = []string{"id", "created_at", "actor_kind", "actor_id", "actor_name", "via", "ip", "user_agent", "request_id", "host", "note", "client", "release_id"}

// ChangesetsSince returns every changeset newer than t, oldest first.
func ChangesetsSince(ctx context.Context, t time.Time) ([]Changeset, error) {
	if !Ready(ctx, ChangesetTable) {
		return nil, nil
	}
	var rows []changesetRow
	if err := db.Table(ChangesetTable).Select(changesetColumns...).WhereGe("created_at", t.UTC()).OrderBy("created_at").OrderBy("id").GetInto(ctx, &rows); err != nil {
		return nil, fmt.Errorf("audit: changesets since: %w", err)
	}
	out := make([]Changeset, len(rows))
	byID := map[string]*Changeset{}
	for i, r := range rows {
		out[i] = r.changeset()
		byID[r.ID] = &out[i]
	}
	if err := withActions(ctx, byID); err != nil {
		return nil, err
	}
	if err := withJobs(ctx, byID); err != nil {
		return nil, err
	}
	return out, nil
}

// RecentIPs returns the client addresses of the latest n web requests the
// log knows, from changesets made in the admin or the API and from audit
// events that have an address, newest first. pannier:doctor reads them to
// spot a proxy that is not trusted.
func RecentIPs(ctx context.Context, n int) ([]string, error) {
	type row struct {
		IP        string    `db:"ip"`
		CreatedAt time.Time `db:"created_at"`
	}
	var all []row
	if Ready(ctx, ChangesetTable) {
		var rows []row
		if err := db.Table(ChangesetTable).Select("ip", "created_at").WhereNotNull("ip").
			WhereIn("via", []string{string(Admin), string(API), string(Local)}).
			OrderByDesc("created_at").Limit(n).GetInto(ctx, &rows); err != nil {
			return nil, err
		}
		all = append(all, rows...)
	}
	if Ready(ctx, Table) {
		var rows []row
		if err := db.Table(Table).Select("ip", "created_at").WhereNotNull("ip").
			OrderByDesc("created_at").Limit(n).GetInto(ctx, &rows); err != nil {
			return nil, err
		}
		all = append(all, rows...)
	}
	slices.SortFunc(all, func(a, b row) int { return b.CreatedAt.Compare(a.CreatedAt) })
	out := make([]string, 0, min(n, len(all)))
	for _, r := range all[:min(n, len(all))] {
		out = append(out, r.IP)
	}
	return out, nil
}

type changesetRow struct {
	ID        string
	CreatedAt time.Time
	ActorKind string
	ActorID   *string
	ActorName string
	Via       string
	IP        *string
	UserAgent *string
	RequestID *string
	Host      *string
	Note      *string
	Client    *string
	ReleaseID *string `db:"release_id"`
}

// actionRow is a changeset's record action columns (ADR 0050), read apart
// so a table from before them still reads.
type actionRow struct {
	ID           string  `db:"id"`
	Action       *string `db:"action"`
	ActionByKind *string `db:"action_by_kind"`
	ActionByID   *string `db:"action_by_id"`
	ActionByName *string `db:"action_by_name"`
}

// withActions fills in the record actions of the changesets in out, by
// ID, when the table has their columns.
func withActions(ctx context.Context, out map[string]*Changeset) error {
	if len(out) == 0 || !hasActionColumns(ctx) {
		return nil
	}
	ids := make([]string, 0, len(out))
	for id := range out {
		ids = append(ids, id)
	}
	var rows []actionRow
	if err := db.Table(ChangesetTable).Select("id", "action", "action_by_kind", "action_by_id", "action_by_name").
		WhereIn("id", ids).WhereNotNull("action").GetInto(ctx, &rows); err != nil {
		return fmt.Errorf("audit: read changesets' actions: %w", err)
	}
	for _, r := range rows {
		c := out[r.ID]
		if c == nil {
			continue
		}
		c.Action = deref(r.Action)
		if r.ActionByName != nil {
			c.ActionBy = &ActorRef{Kind: access.PrincipalKind(deref(r.ActionByKind)), ID: deref(r.ActionByID), Name: *r.ActionByName}
		}
	}
	return nil
}

// jobRow is a changeset's job columns (ADR 0050, section 6), read apart
// so a table from before them still reads.
type jobRow struct {
	ID    string  `db:"id"`
	Job   *string `db:"job"`
	JobID *string `db:"job_id"`
}

// withJobs fills in the jobs and workflows of the changesets in out, by
// ID, when the table has their columns.
func withJobs(ctx context.Context, out map[string]*Changeset) error {
	if len(out) == 0 || !hasJobColumns(ctx) {
		return nil
	}
	var ids []string
	for id, c := range out {
		if c.Via == Job || c.Via == Workflow {
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	var rows []jobRow
	if err := db.Table(ChangesetTable).Select("id", "job", "job_id").WhereIn("id", ids).GetInto(ctx, &rows); err != nil {
		return fmt.Errorf("audit: read changesets' jobs: %w", err)
	}
	for _, r := range rows {
		if c := out[r.ID]; c != nil {
			c.Job, c.JobID = deref(r.Job), deref(r.JobID)
		}
	}
	return nil
}

func (r changesetRow) changeset() Changeset {
	c := Changeset{
		ID: r.ID, CreatedAt: r.CreatedAt.UTC(), ActorKind: access.PrincipalKind(r.ActorKind),
		ActorID: deref(r.ActorID), ActorName: r.ActorName, Via: Via(r.Via), IP: deref(r.IP),
		UserAgent: deref(r.UserAgent), RequestID: deref(r.RequestID), Host: deref(r.Host), Note: deref(r.Note),
		Client: deref(r.Client), Release: deref(r.ReleaseID),
	}
	return c
}

// MaxClient is the longest client name a changeset keeps.
const MaxClient = 100

// hasClientColumn reports whether pannier_changesets has ADR 0039's client
// column, which only agents' changesets fill. Before its migration ran,
// agents' changesets are written without it.
func hasClientColumn(ctx context.Context) bool {
	ok, err := schema.HasColumn(ctx, ChangesetTable, "client")
	return err == nil && ok
}

// hasReleaseColumn reports whether pannier_changesets has the release_id
// column of ADR 0031's releases, which only a release's changesets fill.
func hasReleaseColumn(ctx context.Context) bool {
	ok, err := schema.HasColumn(ctx, ChangesetTable, "release_id")
	return err == nil && ok
}

// MaxAction is the longest record action ID a changeset keeps.
const MaxAction = 100

// hasActionColumns reports whether pannier_changesets has the columns of
// ADR 0050's record actions, which only an action's changesets fill.
func hasActionColumns(ctx context.Context) bool {
	ok, err := schema.HasColumn(ctx, ChangesetTable, "action")
	return err == nil && ok
}

// MaxJob is the longest job or workflow name a changeset keeps.
const MaxJob = 200

// hasJobColumns reports whether pannier_changesets has the columns of ADR
// 0050's background work, which only changesets made in a job or a
// workflow step fill.
func hasJobColumns(ctx context.Context) bool {
	ok, err := schema.HasColumn(ctx, ChangesetTable, "job")
	return err == nil && ok
}

// JobMigration adds the job's columns (ADR 0050, section 6): the name of
// the job or workflow a changeset was made in, and its ID or run. NULL for
// every other changeset.
var JobMigration = db.Migration{
	Name: "2026_12_17_000100_add_job_to_pannier_changesets",
	Run: func(ctx context.Context) error {
		return schema.Alter(ctx, ChangesetTable, func(table *schema.Blueprint) {
			table.String("job").Length(MaxJob).Nullable()
			table.String("job_id").Length(100).Nullable()
		})
	},
}

// ActionMigration adds the record action's columns (ADR 0050, section 3):
// the action that made a changeset and the person who ran it, kept even
// when the action writes as the system. NULL for every other changeset.
var ActionMigration = db.Migration{
	Name: "2026_12_14_000300_add_action_to_pannier_changesets",
	Run: func(ctx context.Context) error {
		return schema.Alter(ctx, ChangesetTable, func(table *schema.Blueprint) {
			table.String("action").Length(MaxAction).Nullable()
			table.String("action_by_kind").Length(20).Nullable()
			table.String("action_by_id").Length(100).Nullable()
			table.String("action_by_name").Nullable()
		})
	},
}

// ReleaseMigration adds release_id (ADR 0031, section 3): the release a
// changeset published or reverted, indexed so a release's changes are found
// from it. NULL for every other changeset.
var ReleaseMigration = db.Migration{
	Name: "2026_12_10_000900_add_release_id_to_pannier_changesets",
	Run: func(ctx context.Context) error {
		return schema.Alter(ctx, ChangesetTable, func(table *schema.Blueprint) {
			table.UUID("release_id").Nullable().Index()
		})
	},
}

// ClientMigration adds the client column (ADR 0039): an agent's own name
// and version, as it reported them. NULL for every other changeset.
var ClientMigration = db.Migration{
	Name: "2026_12_09_000611_add_client_to_pannier_changesets",
	Run: func(ctx context.Context) error {
		return schema.Alter(ctx, ChangesetTable, func(table *schema.Blueprint) {
			table.String("client").Length(MaxClient).Nullable()
		})
	},
}

// Migrations create the audit and changesets tables.
var Migrations = []db.Migration{
	{Name: "2026_12_08_000080_create_pannier_audit_table", Run: func(ctx context.Context) error {
		return schema.Create(ctx, Table, func(table *schema.Blueprint) {
			table.UUID("id").Primary()
			table.Timestamp("created_at").Index()
			table.String("event").Length(60)
			table.String("outcome").Length(20)
			table.String("actor_kind").Length(20)
			table.String("actor_id").Length(100).Nullable()
			table.String("actor_name")
			table.String("subject").Length(100).Nullable()
			table.String("subject_id").Length(255).Nullable()
			table.UUID("changeset_id").Nullable()
			table.String("ip").Length(45).Nullable()
			table.String("user_agent").Length(255).Nullable()
			table.JSON("data")
			table.Index("actor_kind", "actor_id", "created_at")
			table.Index("event", "created_at")
			table.Index("subject", "subject_id")
		})
	}},
	{Name: "2026_12_08_000081_create_pannier_changesets_table", Run: func(ctx context.Context) error {
		return schema.Create(ctx, ChangesetTable, func(table *schema.Blueprint) {
			table.UUID("id").Primary()
			table.Timestamp("created_at").Index()
			table.String("actor_kind").Length(20)
			table.String("actor_id").Length(100).Nullable()
			table.String("actor_name")
			table.String("via").Length(20)
			table.String("ip").Length(45).Nullable()
			table.String("user_agent").Length(255).Nullable()
			table.String("request_id").Length(100).Nullable()
			table.String("host").Length(255).Nullable()
			table.Text("note").Nullable()
		})
	}},
}

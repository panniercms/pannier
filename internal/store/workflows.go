package store

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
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

// Review workflows (ADR 0031, section 4, phase 3b). A workflow is data: a
// list of stages, assigned to collections with drafts, edited by people
// with update on access.Workflows. A document's stage belongs to a version
// of it, its latest save: a save after review started puts the new version
// back in the first stage, so an approval of version 12 never approves
// version 13. A document enters a stage that may be published only when
// enough approvals exist for that version, from roles the stage names that
// hold the approve action; nobody approves a version they wrote unless the
// stage says so. Publishing a record of a collection with a workflow needs
// its version approved, or a full-access role's written reason.
//
// Every write is a version: a workflow under WorkflowTable with its ID, a
// stage move under WorkflowStateTable with the record's ID (as schedules
// are), a review under ReviewTable with the review's ID.

// The workflows' tables.
var (
	// WorkflowTable holds the workflows.
	WorkflowTable = brand.Table("workflows")
	// WorkflowStateTable holds each document's stage: one row per record,
	// for the version the stage belongs to.
	WorkflowStateTable = brand.Table("workflow_states")
	// ReviewTable holds the approvals and requests for changes, each for
	// one version of a record.
	ReviewTable = brand.Table("reviews")
)

// WorkflowMigration creates the workflows' tables.
var WorkflowMigration = db.Migration{
	Name: "2026_12_10_000600_create_pannier_workflows_tables",
	Run: func(ctx context.Context) error {
		if err := schema.Create(ctx, WorkflowTable, func(table *schema.Blueprint) {
			table.UUID("id").Primary()
			table.String("name").Length(40).Unique()
			table.String("label").Length(80)
			table.JSON("collections")
			table.JSON("stages")
			table.Timestamp("created_at")
			table.Timestamp("updated_at")
		}); err != nil {
			return err
		}
		if err := schema.Create(ctx, WorkflowStateTable, func(table *schema.Blueprint) {
			table.String("subject").Length(100)
			table.UUID("subject_id")
			table.UUID("workflow_id")
			table.String("stage").Length(40)
			table.BigInteger("version")
			table.UUID("assignee_id").Nullable()
			table.String("updated_by_kind").Length(20)
			table.String("updated_by_id").Length(100).Nullable()
			table.String("updated_by_name")
			table.Timestamp("updated_at")
			table.Primary("subject", "subject_id")
			table.Index("workflow_id", "stage")
		}); err != nil {
			return err
		}
		return schema.Create(ctx, ReviewTable, func(table *schema.Blueprint) {
			table.UUID("id").Primary()
			table.String("subject").Length(100)
			table.UUID("subject_id")
			table.BigInteger("version")
			table.String("verdict").Length(20)
			table.String("actor_kind").Length(20)
			table.String("actor_id").Length(100).Nullable()
			table.String("actor_name")
			table.String("actor_role").Length(40).Nullable()
			table.Text("body").Nullable()
			table.Timestamp("created_at")
			table.Index("subject", "subject_id", "version")
		})
	},
}

// Limits on a workflow.
const (
	// MaxStages is how many stages a workflow may have.
	MaxStages = 20
	// MaxApprovals is how many approvals a stage may ask for.
	MaxApprovals = 20
	// MaxBypassReason is how long a reason for publishing without approval
	// may be, in characters.
	MaxBypassReason = 500
)

// Verdict is what a review says.
type Verdict string

// The verdicts.
const (
	// Approve counts towards the approvals a stage that may be published
	// needs.
	Approve Verdict = "approve"
	// RequestChanges sends the document back to the first stage, with a
	// comment for its author.
	RequestChanges Verdict = "request_changes"
)

// Stage is one step of a workflow.
type Stage struct {
	// Key names the stage in the API: a lowercase letter, then letters,
	// digits and underscores.
	Key   string `json:"key"`
	Label string `json:"label"`
	// Publishable says a document in this stage may be published. A
	// document enters it only with Approvals approvals for its version.
	Publishable bool `json:"publishable,omitempty"`
	// Approvals is how many approvals entering a publishable stage needs,
	// from 1 to MaxApprovals.
	Approvals int `json:"approvals,omitempty"`
	// Approvers are the roles whose approvals count, by name; empty means
	// every role that holds the approve action on the collection.
	Approvers []string `json:"approvers,omitempty"`
	// SelfApproval lets the author of a version approve it. Off by
	// default: nobody counts as an approver of a version they wrote.
	SelfApproval bool `json:"self_approval,omitempty"`
}

// Workflow is a review workflow and the collections it applies to.
type Workflow struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Label string `json:"label"`
	// Collections are the collections, all with drafts, whose records go
	// through the workflow. A collection is in one workflow at most.
	Collections []string  `json:"collections"`
	Stages      []Stage   `json:"stages"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

// Stage returns the stage with this key and its position, or false.
func (w Workflow) Stage(key string) (Stage, int, bool) {
	for i, st := range w.Stages {
		if st.Key == key {
			return st, i, true
		}
	}
	return Stage{}, -1, false
}

// approvalStage is the stage that approving a document in stage at moves
// it to: the next stage that may be published, or else the first one.
func (w Workflow) approvalStage(at int) (Stage, int) {
	for i := at; i < len(w.Stages); i++ {
		if w.Stages[i].Publishable {
			return w.Stages[i], i
		}
	}
	for i, st := range w.Stages {
		if st.Publishable {
			return st, i
		}
	}
	return Stage{}, -1
}

// WorkflowInput is a new workflow, or all of an existing one's settings.
type WorkflowInput struct {
	Name        string   `json:"name"`
	Label       string   `json:"label"`
	Collections []string `json:"collections"`
	Stages      []Stage  `json:"stages"`
}

type workflowRow struct {
	ID          string            `db:"id"`
	Name        string            `db:"name"`
	Label       string            `db:"label"`
	Collections db.JSON[[]string] `db:"collections"`
	Stages      db.JSON[[]Stage]  `db:"stages"`
	CreatedAt   time.Time         `db:"created_at"`
	UpdatedAt   time.Time         `db:"updated_at"`
}

func (r workflowRow) workflow() Workflow {
	w := Workflow{
		ID: r.ID, Name: r.Name, Label: r.Label, Collections: r.Collections.V, Stages: r.Stages.V,
		CreatedAt: r.CreatedAt.UTC(), UpdatedAt: r.UpdatedAt.UTC(),
	}
	if w.Collections == nil {
		w.Collections = []string{}
	}
	if w.Stages == nil {
		w.Stages = []Stage{}
	}
	for i := range w.Stages {
		if w.Stages[i].Approvers == nil && w.Stages[i].Publishable {
			w.Stages[i].Approvers = []string{}
		}
	}
	return w
}

func (w Workflow) snapshot() map[string]any {
	stages := make([]any, 0, len(w.Stages))
	for _, st := range w.Stages {
		m := map[string]any{"key": st.Key, "label": st.Label}
		if st.Publishable {
			m["publishable"], m["approvals"], m["approvers"], m["self_approval"] = true, st.Approvals, orNoNames(st.Approvers), st.SelfApproval
		}
		stages = append(stages, m)
	}
	return map[string]any{"name": w.Name, "label": w.Label, "collections": orNoNames(w.Collections), "stages": stages}
}

func orNoNames(list []string) []string {
	if list == nil {
		return []string{}
	}
	return list
}

// ReviewActor is who moved a document, or gave a review: a user, a token
// or the system, with their name as it was then.
type ReviewActor = CommentAuthor

// Review is an approval or a request for changes of one version of a
// document.
type Review struct {
	ID         string      `json:"id"`
	Collection string      `json:"collection"`
	RecordID   string      `json:"record_id"`
	Version    int64       `json:"version"`
	Verdict    Verdict     `json:"verdict"`
	Author     ReviewActor `json:"author"`
	// Role is the role the reviewer had when reviewing.
	Role string `json:"role,omitempty"`
	// Body is the comment of a request for changes, plain text; empty for
	// an approval without one.
	Body      string    `json:"body"`
	CreatedAt time.Time `json:"created_at"`
	// Counts says the approval counts towards the version's approvals now:
	// it is for the latest save, given after the last request for changes,
	// by a role the stage names, and not by the version's author (unless
	// the stage allows it).
	Counts bool `json:"counts"`
}

type reviewRow struct {
	ID        string    `db:"id"`
	Subject   string    `db:"subject"`
	SubjectID string    `db:"subject_id"`
	Version   int64     `db:"version"`
	Verdict   string    `db:"verdict"`
	ActorKind string    `db:"actor_kind"`
	ActorID   *string   `db:"actor_id"`
	ActorName string    `db:"actor_name"`
	ActorRole *string   `db:"actor_role"`
	Body      *string   `db:"body"`
	CreatedAt time.Time `db:"created_at"`
}

func (r reviewRow) review() Review {
	return Review{
		ID: r.ID, Collection: r.Subject, RecordID: r.SubjectID, Version: r.Version, Verdict: Verdict(r.Verdict),
		Author: ReviewActor{Kind: access.PrincipalKind(r.ActorKind), ID: deref(r.ActorID), Name: r.ActorName},
		Role:   deref(r.ActorRole), Body: deref(r.Body), CreatedAt: r.CreatedAt.UTC(),
	}
}

func (rv Review) snapshot() map[string]any {
	out := map[string]any{
		"collection": rv.Collection, "record_id": rv.RecordID, "version": rv.Version,
		"verdict": string(rv.Verdict), "author": rv.Author.Name,
	}
	if rv.Body != "" {
		out["body"] = rv.Body
	}
	return out
}

type stateRow struct {
	Subject       string    `db:"subject"`
	SubjectID     string    `db:"subject_id"`
	WorkflowID    string    `db:"workflow_id"`
	Stage         string    `db:"stage"`
	Version       int64     `db:"version"`
	AssigneeID    *string   `db:"assignee_id"`
	UpdatedByKind string    `db:"updated_by_kind"`
	UpdatedByID   *string   `db:"updated_by_id"`
	UpdatedByName string    `db:"updated_by_name"`
	UpdatedAt     time.Time `db:"updated_at"`
}

// DocumentReview is where a document stands in its collection's workflow.
type DocumentReview struct {
	Workflow Workflow `json:"workflow"`
	// Stage is the key of the stage the document's latest save is in, and
	// Version that save. A save made after the document moved puts it in
	// the first stage again.
	Stage   string `json:"stage"`
	Version int64  `json:"version"`
	// MovedBy and MovedAt say who moved the latest save to its stage, and
	// when; nil while it is in the first stage by default.
	MovedBy *ReviewActor `json:"moved_by"`
	MovedAt *time.Time   `json:"moved_at"`
	// Approved says the latest save may be published: it is in a stage
	// that may be published, with the approvals that stage needs.
	Approved bool `json:"approved"`
	// Approvals counts the approvals of the latest save that count now,
	// and Needed how many the stage that approving leads to asks for.
	Approvals int    `json:"approvals"`
	Needed    int    `json:"needed"`
	Next      string `json:"next_publishable"`
	// Reviews are every review of the document, the newest first.
	Reviews []Review `json:"reviews"`
}

// ReviewChange is a stage move or a review, for the notifications of
// review requests, approvals and requests for changes. Pannier's root
// package receives it inside the write's transaction (WithReviewed) and
// acts on it after the commit.
type ReviewChange struct {
	// Kind is ReviewRequested, ReviewApproved or ChangesRequested.
	Kind       string
	Collection string
	RecordID   string
	Version    int64
	Workflow   Workflow
	// Stage is the stage the document moved to, and Approval the stage
	// whose approvers a request asks.
	Stage    Stage
	Approval Stage
	Actor    access.Principal
	// AuthorKind and AuthorID name who made the version under review: a
	// user, a token, or the system.
	AuthorKind access.PrincipalKind
	AuthorID   string
	// Review is the review given, for ReviewApproved, Approval and
	// ChangesRequested; nil for a stage move.
	Review *Review
}

// The kinds of ReviewChange.
const (
	// ReviewRequested: a document moved to a stage that waits for
	// approvals.
	ReviewRequested = "requested"
	// ReviewApproved: a document gathered its approvals and may be
	// published.
	ReviewApproved = "approved"
	// ChangesRequested: a reviewer asked for changes.
	ChangesRequested = "changes_requested"
	// Approval: an approval that did not complete the approvals a stage
	// needs, or of a document already in a stage that may be published.
	// Nobody is notified of it; webhooks send it as review.approved.
	Approval = "approval"
)

// WithReviewed hands every stage move and review that someone should hear
// of to reviewed, inside the write's transaction; an error rolls the write
// back.
func WithReviewed(reviewed func(ctx context.Context, c ReviewChange) error) Option {
	return func(s *Store) { s.reviewed = reviewed }
}

func (s *Store) tellReviewed(ctx context.Context, change ReviewChange) error {
	if s.reviewed == nil {
		return nil
	}
	return s.reviewed(ctx, change)
}

// --- Workflows -------------------------------------------------------------

// Workflows lists the workflows by label. It needs read on
// access.Workflows.
func (s *Store) Workflows(ctx context.Context, p access.Principal) ([]Workflow, error) {
	if d := s.decide(ctx, p, access.Read, access.Workflows); !d.Allowed {
		return nil, &DeniedError{Decision: d}
	}
	return allWorkflows(ctx)
}

// Workflow returns one workflow by ID or name. It needs read on
// access.Workflows.
func (s *Store) Workflow(ctx context.Context, p access.Principal, id string) (Workflow, error) {
	if d := s.decide(ctx, p, access.Read, access.Workflows); !d.Allowed {
		return Workflow{}, &DeniedError{Decision: d}
	}
	return findWorkflow(ctx, id)
}

// WorkflowOf returns the workflow c's records go through, or nil. It
// checks no permission: which stages a collection has is no secret from
// whoever may read its records.
func (s *Store) WorkflowOf(ctx context.Context, collection string) (*Workflow, error) {
	c := s.reg.Collection(collection)
	if c == nil || !c.Drafts {
		return nil, nil
	}
	return workflowOf(ctx, c.Name)
}

// WorkflowCollections returns the collections that have a workflow, with
// its label. It checks no permission, like WorkflowOf, and reads the
// workflows once.
func (s *Store) WorkflowCollections(ctx context.Context) (map[string]string, error) {
	all, err := allWorkflows(ctx)
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	for _, w := range all {
		for _, c := range w.Collections {
			out[c] = w.Label
		}
	}
	return out, nil
}

func allWorkflows(ctx context.Context) ([]Workflow, error) {
	if !workflowsReady(ctx) {
		return []Workflow{}, nil
	}
	var rows []workflowRow
	if err := db.Table(WorkflowTable).OrderBy("label").OrderBy("id").GetInto(ctx, &rows); err != nil {
		return nil, err
	}
	out := make([]Workflow, 0, len(rows))
	for _, r := range rows {
		out = append(out, r.workflow())
	}
	return out, nil
}

// workflowsReady reports whether the workflows' tables exist, so a store
// used before pannier:migrate ran them, as in an application's own tests,
// publishes as it did before.
func workflowsReady(ctx context.Context) bool {
	return audit.Ready(ctx, WorkflowTable)
}

func findWorkflow(ctx context.Context, idOrName string) (Workflow, error) {
	if !workflowsReady(ctx) {
		return Workflow{}, ErrNotFound
	}
	var r workflowRow
	q := db.Table(WorkflowTable)
	if looksLikeUUID(idOrName) {
		q = q.WhereEq("id", idOrName)
	} else {
		q = q.WhereEq("name", idOrName)
	}
	err := q.FirstInto(ctx, &r)
	if db.IsNotFound(err) {
		return Workflow{}, ErrNotFound
	}
	if err != nil {
		return Workflow{}, err
	}
	return r.workflow(), nil
}

func workflowOf(ctx context.Context, collection string) (*Workflow, error) {
	all, err := allWorkflows(ctx)
	if err != nil {
		return nil, err
	}
	for _, w := range all {
		if slices.Contains(w.Collections, collection) {
			return &w, nil
		}
	}
	return nil, nil
}

// CreateWorkflow adds a workflow. It needs update on access.Workflows.
func (s *Store) CreateWorkflow(ctx context.Context, p access.Principal, in WorkflowInput) (Workflow, error) {
	if d := s.decide(ctx, p, access.Update, access.Workflows); !d.Allowed {
		return Workflow{}, &DeniedError{Decision: d}
	}
	in, errs := s.checkWorkflow(ctx, in)
	if len(errs) > 0 {
		return Workflow{}, NewInvalidError(errs)
	}
	return db.TransactionValue(ctx, func(ctx context.Context) (Workflow, error) {
		if err := s.checkWorkflowRows(ctx, "", in); err != nil {
			return Workflow{}, err
		}
		now := s.clock(ctx).UTC().Truncate(time.Microsecond)
		id := uuid.Must(uuid.NewV7()).String()
		values, err := workflowValues(in)
		if err != nil {
			return Workflow{}, err
		}
		values["id"], values["created_at"], values["updated_at"] = id, now, now
		if err := db.Table(WorkflowTable).Insert(ctx, values); err != nil {
			return Workflow{}, err
		}
		w, err := findWorkflow(ctx, id)
		if err != nil {
			return Workflow{}, err
		}
		_, err = version.Append(ctx, p, WorkflowTable, id, version.Created, []string{"name", "label", "collections", "stages"}, w.snapshot())
		return w, err
	})
}

// UpdateWorkflow replaces a workflow's settings. It needs update on
// access.Workflows. Documents keep their stage when its key is still in the
// workflow; a document whose stage is gone is in the first stage again.
func (s *Store) UpdateWorkflow(ctx context.Context, p access.Principal, id string, in WorkflowInput) (Workflow, error) {
	if d := s.decide(ctx, p, access.Update, access.Workflows); !d.Allowed {
		return Workflow{}, &DeniedError{Decision: d}
	}
	in, errs := s.checkWorkflow(ctx, in)
	if len(errs) > 0 {
		return Workflow{}, NewInvalidError(errs)
	}
	return db.TransactionValue(ctx, func(ctx context.Context) (Workflow, error) {
		before, err := findWorkflow(ctx, id)
		if err != nil {
			return Workflow{}, err
		}
		if err := s.checkWorkflowRows(ctx, before.ID, in); err != nil {
			return Workflow{}, err
		}
		values, err := workflowValues(in)
		if err != nil {
			return Workflow{}, err
		}
		values["updated_at"] = s.clock(ctx).UTC().Truncate(time.Microsecond)
		if _, err := db.Table(WorkflowTable).WhereEq("id", before.ID).Update(ctx, values); err != nil {
			return Workflow{}, err
		}
		after, err := findWorkflow(ctx, before.ID)
		if err != nil {
			return Workflow{}, err
		}
		var changed []string
		b, a := before.snapshot(), after.snapshot()
		for _, key := range []string{"collections", "label", "name", "stages"} {
			if !sameJSON(b[key], a[key]) {
				changed = append(changed, key)
			}
		}
		if len(changed) == 0 {
			return before, nil
		}
		_, err = version.Append(ctx, p, WorkflowTable, before.ID, version.Updated, changed, a)
		return after, err
	})
}

// DeleteWorkflow deletes a workflow: its collections publish without
// approval again. Reviews and stages stay in history; a stage stored for
// the deleted workflow is ignored from then on, as the stage of another
// workflow is. It needs update on access.Workflows.
func (s *Store) DeleteWorkflow(ctx context.Context, p access.Principal, id string) error {
	if d := s.decide(ctx, p, access.Update, access.Workflows); !d.Allowed {
		return &DeniedError{Decision: d}
	}
	return db.Transaction(ctx, func(ctx context.Context) error {
		w, err := findWorkflow(ctx, id)
		if err != nil {
			return err
		}
		if _, err := db.Table(WorkflowTable).WhereEq("id", w.ID).Delete(ctx); err != nil {
			return err
		}
		_, err = version.Append(ctx, p, WorkflowTable, w.ID, version.Deleted, nil, w.snapshot())
		return err
	})
}

func workflowValues(in WorkflowInput) (db.Values, error) {
	collections, err := json.Marshal(orNoNames(in.Collections))
	if err != nil {
		return nil, err
	}
	stages, err := json.Marshal(in.Stages)
	if err != nil {
		return nil, err
	}
	return db.Values{"name": in.Name, "label": in.Label, "collections": string(collections), "stages": string(stages)}, nil
}

var workflowKey = regexp.MustCompile(`^[a-z][a-z0-9_]{0,39}$`)

// checkWorkflow trims a workflow's input and returns its problems, apart
// from those that need the database (checkWorkflowRows).
func (s *Store) checkWorkflow(ctx context.Context, in WorkflowInput) (WorkflowInput, i18n.Problems) {
	var errs i18n.Problems
	in.Name, in.Label = strings.TrimSpace(in.Name), strings.TrimSpace(in.Label)
	if !workflowKey.MatchString(in.Name) {
		errs.Add("name", i18n.M("server.workflows.name"))
	}
	switch {
	case in.Label == "":
		errs.Add("label", i18n.M("server.workflows.labelRequired"))
	case utf8.RuneCountInString(in.Label) > 80:
		errs.Add("label", i18n.M("server.workflows.labelTooLong", "max", 80))
	}
	var collections []string
	for _, name := range in.Collections {
		name = strings.TrimSpace(name)
		if slices.Contains(collections, name) {
			continue
		}
		c := s.reg.Collection(name)
		switch {
		case c == nil:
			errs.Add("collections", i18n.M("server.workflows.unknownCollection", "collection", name))
		case !c.Drafts:
			errs.Add("collections", i18n.M("server.workflows.needsDrafts", "collection", c.PluralLabel()))
		}
		collections = append(collections, name)
	}
	in.Collections = orNoNames(collections)

	var roles []access.RoleDef
	if policy, ok, err := s.policy(ctx); err == nil && ok {
		roles = policy.Roles()
	}
	switch {
	case len(in.Stages) < 2:
		errs.Add("stages", i18n.M("server.workflows.fewStages"))
	case len(in.Stages) > MaxStages:
		errs.Add("stages", i18n.M("server.workflows.manyStages", "max", MaxStages))
	}
	var keys []string
	publishable := false
	for i := range in.Stages {
		st := &in.Stages[i]
		st.Key, st.Label = strings.TrimSpace(st.Key), strings.TrimSpace(st.Label)
		field := "stages." + st.Key
		if !workflowKey.MatchString(st.Key) {
			errs.Add("stages", i18n.M("server.workflows.stageKey", "key", st.Key))
			continue
		}
		if slices.Contains(keys, st.Key) {
			errs.Add(field, i18n.M("server.workflows.stageTwice", "key", st.Key))
		}
		keys = append(keys, st.Key)
		switch {
		case st.Label == "":
			errs.Add(field, i18n.M("server.workflows.stageLabel", "key", st.Key))
		case utf8.RuneCountInString(st.Label) > 60:
			errs.Add(field, i18n.M("server.workflows.stageLabelTooLong", "max", 60))
		}
		if !st.Publishable {
			if st.Approvals != 0 || len(st.Approvers) > 0 || st.SelfApproval {
				errs.Add(field, i18n.M("server.workflows.approvalsOnPublishable", "stage", st.Label))
			}
			st.Approvers = nil
			continue
		}
		publishable = true
		if i == 0 {
			errs.Add(field, i18n.M("server.workflows.firstPublishable"))
		}
		if st.Approvals == 0 {
			st.Approvals = 1
		}
		if st.Approvals < 1 || st.Approvals > MaxApprovals {
			errs.Add(field, i18n.M("server.workflows.approvals", "max", MaxApprovals))
		}
		var approvers []string
		for _, name := range st.Approvers {
			name = strings.TrimSpace(name)
			if name == "" || slices.Contains(approvers, name) {
				continue
			}
			known := slices.ContainsFunc(roles, func(r access.RoleDef) bool { return string(r.Name) == name })
			if name == string(access.Public) || (roles != nil && !known) {
				errs.Add(field, i18n.M("server.workflows.unknownRole", "role", name))
			}
			approvers = append(approvers, name)
		}
		st.Approvers = orNoNames(approvers)
	}
	if len(in.Stages) >= 2 && !publishable {
		errs.Add("stages", i18n.M("server.workflows.nonePublishable"))
	}
	return in, errs
}

// checkWorkflowRows refuses a name another workflow has, and a collection
// another workflow holds; id is the workflow being changed, or "".
func (s *Store) checkWorkflowRows(ctx context.Context, id string, in WorkflowInput) error {
	all, err := allWorkflows(ctx)
	if err != nil {
		return err
	}
	var errs i18n.Problems
	for _, w := range all {
		if w.ID == id {
			continue
		}
		if w.Name == in.Name {
			errs.Add("name", i18n.M("server.workflows.nameTaken", "name", in.Name))
		}
		for _, c := range in.Collections {
			if slices.Contains(w.Collections, c) {
				var label any = c
				if col := s.reg.Collection(c); col != nil {
					label = col.PluralLabel()
				}
				errs.Add("collections", i18n.M("server.workflows.collectionTaken", "collection", label, "workflow", w.Label))
			}
		}
	}
	if len(errs) > 0 {
		return NewInvalidError(errs)
	}
	return nil
}

// --- A document's review ---------------------------------------------------

// MoveInput moves a document to a stage.
type MoveInput struct {
	// Stage is the key of the stage to move to.
	Stage string
	// Expect is the version the caller last saw, as for PublishOptions: a
	// move is refused with a ConflictError when the record was saved after
	// it. Zero skips the check.
	Expect int64
}

// ReviewInput is an approval or a request for changes.
type ReviewInput struct {
	Verdict Verdict
	// Body is the comment, required with RequestChanges and optional with
	// Approve, as plain text.
	Body string
	// Expect is the version the reviewer looked at; the review is refused
	// with a ConflictError when the record was saved after it. Zero
	// reviews the latest save.
	Expect int64
}

// ReviewOf returns where a document stands in its collection's workflow.
// It needs what reading its working copy needs (preview). It is
// ErrNoWorkflow when the collection has none.
func (s *Store) ReviewOf(ctx context.Context, p access.Principal, collection, id string) (DocumentReview, error) {
	c, err := s.allowReview(ctx, p, collection, id)
	if err != nil {
		return DocumentReview{}, err
	}
	w, err := workflowOf(ctx, c.Name)
	if err != nil {
		return DocumentReview{}, err
	}
	if w == nil {
		return DocumentReview{}, ErrNoWorkflow
	}
	return s.documentReview(ctx, c, *w, id)
}

// ErrNoWorkflow is returned when asking for the review of a record whose
// collection has no workflow.
var ErrNoWorkflow = errors.New("store: the collection has no workflow")

// allowReview returns the collection when p may read the record's
// working copy: what seeing its review needs.
func (s *Store) allowReview(ctx context.Context, p access.Principal, collection, id string) (*pannierschema.Collection, error) {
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
	return c, nil
}

// documentReview reads where a document stands, without a permission
// check.
func (s *Store) documentReview(ctx context.Context, c *pannierschema.Collection, w Workflow, id string) (DocumentReview, error) {
	if _, err := s.find(ctx, working(c), id); err != nil {
		return DocumentReview{}, err
	}
	st, err := s.stageState(ctx, c, w, id)
	if err != nil {
		return DocumentReview{}, err
	}
	reviews, err := reviewsOf(ctx, c.Name, id)
	if err != nil {
		return DocumentReview{}, err
	}
	out := DocumentReview{Workflow: w, Stage: st.stage.Key, Version: st.version, Reviews: reviews}
	if st.row != nil {
		out.MovedBy = &ReviewActor{Kind: access.PrincipalKind(st.row.UpdatedByKind), ID: deref(st.row.UpdatedByID), Name: st.row.UpdatedByName}
		at := st.row.UpdatedAt.UTC()
		out.MovedAt = &at
	}
	target, _ := w.approvalStage(st.index)
	counted, err := s.countApprovals(ctx, c, id, st.version, target, reviews)
	if err != nil {
		return DocumentReview{}, err
	}
	for i := range out.Reviews {
		out.Reviews[i].Counts = slices.Contains(counted, out.Reviews[i].ID)
	}
	out.Approvals, out.Needed, out.Next = len(counted), target.Approvals, target.Key
	out.Approved = st.stage.Publishable
	if st.stage.Publishable {
		// The stage's own requirement, which a change to the workflow may
		// have raised since.
		own, err := s.countApprovals(ctx, c, id, st.version, st.stage, reviews)
		if err != nil {
			return DocumentReview{}, err
		}
		out.Approved = len(own) >= st.stage.Approvals
		out.Approvals, out.Needed, out.Next = len(own), st.stage.Approvals, st.stage.Key
	}
	return out, nil
}

// stageState is a document's stage as it stands.
type stageState struct {
	stage   Stage
	index   int
	version int64
	// row is the stored state that applies to the latest save, or nil when
	// the save is in the first stage by default.
	row *stateRow
}

// stageState reads where a document's latest save stands: the stored stage
// when it belongs to that save and is still in the workflow, otherwise the
// first stage.
func (s *Store) stageState(ctx context.Context, c *pannierschema.Collection, w Workflow, id string) (stageState, error) {
	saves, err := version.LatestSaves(ctx, c.Name, []string{id})
	if err != nil {
		return stageState{}, err
	}
	out := stageState{stage: w.Stages[0], version: saves[id]}
	var r stateRow
	err = db.Table(WorkflowStateTable).WhereEq("subject", c.Name).WhereEq("subject_id", id).FirstInto(ctx, &r)
	if db.IsNotFound(err) {
		return out, nil
	}
	if err != nil {
		return stageState{}, err
	}
	if r.WorkflowID != w.ID || r.Version != out.version {
		return out, nil
	}
	if st, i, ok := w.Stage(r.Stage); ok {
		out.stage, out.index, out.row = st, i, &r
	}
	return out, nil
}

// reviewsOf reads a record's reviews, the newest first.
func reviewsOf(ctx context.Context, collection, id string) ([]Review, error) {
	var rows []reviewRow
	if err := db.Table(ReviewTable).WhereEq("subject", collection).WhereEq("subject_id", id).
		OrderByDesc("created_at").OrderByDesc("id").GetInto(ctx, &rows); err != nil {
		return nil, err
	}
	out := make([]Review, 0, len(rows))
	for _, r := range rows {
		out = append(out, r.review())
	}
	return out, nil
}

// countApprovals returns the IDs of the approvals of version v that count
// towards stage: given after the version's last request for changes, one
// per reviewer, by a role the stage names (any, when it names none), and
// not by the version's author unless the stage allows it. reviews are the
// record's reviews, the newest first.
func (s *Store) countApprovals(ctx context.Context, c *pannierschema.Collection, id string, v int64, stage Stage, reviews []Review) ([]string, error) {
	if v == 0 {
		return nil, nil
	}
	author, err := s.versionAuthor(ctx, c, id, v)
	if err != nil {
		return nil, err
	}
	var out []string
	seen := map[string]bool{}
	for _, rv := range reviews {
		if rv.Version != v {
			continue
		}
		if rv.Verdict == RequestChanges {
			break // Approvals given before it no longer count.
		}
		// One approval per person: a token counts as the user it acts
		// for. An approval whose person cannot be told is not counted.
		who := s.reviewerUser(ctx, rv.Author)
		if who == "" || seen[who] {
			continue
		}
		if len(stage.Approvers) > 0 && !slices.Contains(stage.Approvers, rv.Role) {
			continue
		}
		if !stage.SelfApproval && author.wrote(who) {
			continue
		}
		seen[who] = true
		out = append(out, rv.ID)
	}
	return out, nil
}

// versionAuthor is who made a version of a record, as the user it acts
// for.
type versionAuthor struct {
	kind access.PrincipalKind
	id   string
	// user is the user who made it, or whose token did; "" for the system.
	user string
	// unknown is set when a token made the version and its user cannot be
	// told. Such a version may be anyone's, so nobody's approval of it
	// counts unless the stage allows self-approval.
	unknown bool
}

// wrote reports whether user made the version, or may have.
func (a versionAuthor) wrote(user string) bool {
	return user != "" && (a.unknown || a.user == user)
}

func (s *Store) versionAuthor(ctx context.Context, c *pannierschema.Collection, id string, n int64) (versionAuthor, error) {
	v, err := version.Get(ctx, c.Name, id, n)
	if errors.Is(err, version.ErrNotFound) {
		return versionAuthor{}, nil
	}
	if err != nil {
		return versionAuthor{}, err
	}
	a := versionAuthor{kind: v.ActorKind, id: v.ActorID}
	a.user = s.reviewerUser(ctx, ReviewActor{Kind: v.ActorKind, ID: v.ActorID})
	a.unknown = v.ActorKind == access.Token && a.user == ""
	return a, nil
}

// reviewerUser returns the user an actor is or acts for: a user's ID, a
// token's user, or "" for the system and for a token whose user cannot be
// told.
func (s *Store) reviewerUser(ctx context.Context, a ReviewActor) string {
	switch a.Kind {
	case access.User:
		return a.ID
	case access.Token:
		return s.tokenUser(ctx, a.ID)
	}
	return ""
}

// tokenUser returns the user token id acts for, or "". A token's user
// never changes, and the token's history keeps it after the token is
// revoked or expires, so the history is read first: a lookup of the token
// as it is now fails for a revoked or expired one, which would let its
// writes pass for nobody's (ADR 0031, phase 3b).
func (s *Store) tokenUser(ctx context.Context, id string) string {
	if id == "" {
		return ""
	}
	if v, err := version.Get(ctx, tokensTable, id, 1); err == nil {
		if user, _ := v.Snapshot["user_id"].(string); user != "" {
			return user
		}
	}
	if s.principals == nil {
		return ""
	}
	p, err := s.principals(ctx, access.Token, id)
	if err != nil {
		return ""
	}
	return p.User
}

// principalUser is reviewerUser for a principal making a request.
func principalUser(p access.Principal) string {
	switch p.Kind {
	case access.User:
		return p.ID
	case access.Token:
		return p.User
	}
	return ""
}

// MoveStage moves a document to a stage of its collection's workflow. It
// needs update on the record. A stage that may be published takes the
// approvals it needs for the document's latest save, which the reviewers
// give with Review; moving back out of one needs nothing more.
func (s *Store) MoveStage(ctx context.Context, p access.Principal, collection, id string, in MoveInput) (DocumentReview, error) {
	c, err := s.allowSome(ctx, p, access.Update, collection)
	if err != nil {
		return DocumentReview{}, err
	}
	if !c.Drafts {
		return DocumentReview{}, ErrNoDrafts
	}
	return db.TransactionValue(ctx, func(ctx context.Context) (DocumentReview, error) {
		current, err := s.find(ctx, working(c), id)
		if err != nil {
			return DocumentReview{}, err
		}
		if err := s.ownerCheck(ctx, p, access.Update, c, current); err != nil {
			return DocumentReview{}, err
		}
		w, err := workflowOf(ctx, c.Name)
		if err != nil {
			return DocumentReview{}, err
		}
		if w == nil {
			return DocumentReview{}, invalidField("stage", i18n.M("server.workflows.none", "collection", c.PluralLabel()))
		}
		st, err := s.stageState(ctx, c, *w, id)
		if err != nil {
			return DocumentReview{}, err
		}
		if in.Expect != 0 && (in.Expect > current[pannierschema.VersionKey].(int64) || st.version > in.Expect) {
			return DocumentReview{}, NewConflictError(i18n.M("server.workflows.stale",
				"document", c.SingularLabel().InSentence(), "version", in.Expect, "latest", st.version))
		}
		to, at, ok := w.Stage(strings.TrimSpace(in.Stage))
		if !ok {
			return DocumentReview{}, invalidField("stage", i18n.M("server.workflows.unknownStage", "stage", in.Stage, "workflow", w.Label))
		}
		if to.Key == st.stage.Key {
			return s.documentReview(ctx, c, *w, id)
		}
		if to.Publishable {
			reviews, err := reviewsOf(ctx, c.Name, id)
			if err != nil {
				return DocumentReview{}, err
			}
			counted, err := s.countApprovals(ctx, c, id, st.version, to, reviews)
			if err != nil {
				return DocumentReview{}, err
			}
			if missing := to.Approvals - len(counted); missing > 0 {
				return DocumentReview{}, &DeniedError{Decision: access.Deny(i18n.M("server.workflows.needsApprovals",
					"title", s.reviewTitle(c, current), "count", missing, "stage", to.Label))}
			}
		}
		if err := s.putStage(ctx, p, c, *w, id, st, to); err != nil {
			return DocumentReview{}, err
		}
		if at > 0 && !to.Publishable {
			// A stage after the first that waits for approvals: the
			// reviewers hear of it.
			if target, _ := w.approvalStage(at); target.Key != "" {
				author, err := s.versionAuthor(ctx, c, id, st.version)
				if err != nil {
					return DocumentReview{}, err
				}
				if err := s.tellReviewed(ctx, ReviewChange{
					Kind: ReviewRequested, Collection: c.Name, RecordID: id, Version: st.version, Workflow: *w,
					Stage: to, Approval: target, Actor: p, AuthorKind: author.kind, AuthorID: author.id,
				}); err != nil {
					return DocumentReview{}, err
				}
			}
		}
		return s.documentReview(ctx, c, *w, id)
	})
}

// putStage writes a document's stage for the save st holds, as p, and its
// version.
func (s *Store) putStage(ctx context.Context, p access.Principal, c *pannierschema.Collection, w Workflow, id string, st stageState, to Stage) error {
	now := s.clock(ctx).UTC().Truncate(time.Microsecond)
	existed, err := db.Table(WorkflowStateTable).WhereEq("subject", c.Name).WhereEq("subject_id", id).Delete(ctx)
	if err != nil {
		return err
	}
	if err := db.Table(WorkflowStateTable).Insert(ctx, db.Values{
		"subject": c.Name, "subject_id": id, "workflow_id": w.ID, "stage": to.Key, "version": st.version,
		"assignee_id": nil, "updated_by_kind": string(p.Kind), "updated_by_id": nullString(p.ID),
		"updated_by_name": p.Name, "updated_at": now,
	}); err != nil {
		return err
	}
	op := version.Updated
	if existed == 0 {
		op = version.Created
	}
	_, err = version.Append(ctx, p, WorkflowStateTable, id, op, []string{"stage"}, map[string]any{
		"collection": c.Name, "record_id": id, "workflow": w.Name, "stage": to.Key, "stage_label": to.Label,
		"from": st.stage.Key, "version": st.version,
	})
	return err
}

// Review approves a document's latest save, or asks for changes to it.
//
// Approving needs the approve action on the collection, a role the stage
// that approving leads to names (any role, when it names none), and not to
// have made the version, unless the stage allows that. When the version
// then has the approvals that stage needs, the document moves to it, and
// may be published. Approving twice changes nothing.
//
// Asking for changes needs the approve action too, and a comment. It moves
// the document back to the first stage and tells the version's author;
// approvals given to the version before it no longer count.
func (s *Store) Review(ctx context.Context, p access.Principal, collection, id string, in ReviewInput) (DocumentReview, error) {
	c, err := s.allowReview(ctx, p, collection, id)
	if err != nil {
		return DocumentReview{}, err
	}
	if d := s.decide(ctx, p, access.Approve, c.Name); !d.Allowed {
		return DocumentReview{}, &DeniedError{Decision: d}
	}
	var errs i18n.Problems
	body := strings.TrimSpace(in.Body)
	switch in.Verdict {
	case Approve:
	case RequestChanges:
		if body == "" {
			errs.Add("body", i18n.M("server.workflows.changesBody"))
		}
	default:
		errs.Add("verdict", i18n.M("server.workflows.verdict"))
	}
	if utf8.RuneCountInString(body) > MaxCommentBody {
		errs.Add("body", i18n.M("server.comments.bodyTooLong", "max", MaxCommentBody))
	}
	if len(errs) > 0 {
		return DocumentReview{}, NewInvalidError(errs)
	}
	return db.TransactionValue(ctx, func(ctx context.Context) (DocumentReview, error) {
		current, err := s.find(ctx, working(c), id)
		if err != nil {
			return DocumentReview{}, err
		}
		w, err := workflowOf(ctx, c.Name)
		if err != nil {
			return DocumentReview{}, err
		}
		if w == nil {
			return DocumentReview{}, invalidField("verdict", i18n.M("server.workflows.none", "collection", c.PluralLabel()))
		}
		st, err := s.stageState(ctx, c, *w, id)
		if err != nil {
			return DocumentReview{}, err
		}
		if in.Expect != 0 && (in.Expect > current[pannierschema.VersionKey].(int64) || st.version > in.Expect) {
			return DocumentReview{}, NewConflictError(i18n.M("server.workflows.stale",
				"document", c.SingularLabel().InSentence(), "version", in.Expect, "latest", st.version))
		}
		author, err := s.versionAuthor(ctx, c, id, st.version)
		if err != nil {
			return DocumentReview{}, err
		}
		target, at := w.approvalStage(st.index)
		if in.Verdict == Approve {
			if err := s.mayApprove(ctx, p, c, target, author); err != nil {
				return DocumentReview{}, err
			}
		}
		reviews, err := reviewsOf(ctx, c.Name, id)
		if err != nil {
			return DocumentReview{}, err
		}
		if in.Verdict == Approve && s.approvedBy(ctx, reviews, p, st.version) {
			return s.documentReview(ctx, c, *w, id)
		}
		rv := Review{
			ID: uuid.Must(uuid.NewV7()).String(), Collection: c.Name, RecordID: id, Version: st.version,
			Verdict: in.Verdict, Author: ReviewActor{Kind: p.Kind, ID: p.ID, Name: p.Name}, Role: string(p.Role),
			Body: body, CreatedAt: s.clock(ctx).UTC().Truncate(time.Microsecond),
		}
		if err := db.Table(ReviewTable).Insert(ctx, db.Values{
			"id": rv.ID, "subject": c.Name, "subject_id": id, "version": rv.Version, "verdict": string(rv.Verdict),
			"actor_kind": string(p.Kind), "actor_id": nullString(p.ID), "actor_name": p.Name,
			"actor_role": nullString(rv.Role), "body": nullString(body), "created_at": rv.CreatedAt,
		}); err != nil {
			return DocumentReview{}, err
		}
		if _, err := version.Append(ctx, p, ReviewTable, rv.ID, version.Created, nil, rv.snapshot()); err != nil {
			return DocumentReview{}, err
		}
		change := ReviewChange{
			Collection: c.Name, RecordID: id, Version: st.version, Workflow: *w, Actor: p,
			AuthorKind: author.kind, AuthorID: author.id, Review: &rv,
		}
		switch in.Verdict {
		case RequestChanges:
			if st.index != 0 {
				if err := s.putStage(ctx, p, c, *w, id, st, w.Stages[0]); err != nil {
					return DocumentReview{}, err
				}
			}
			change.Kind, change.Stage = ChangesRequested, w.Stages[0]
			if err := s.tellReviewed(ctx, change); err != nil {
				return DocumentReview{}, err
			}
		case Approve:
			change.Kind, change.Stage = Approval, st.stage
			if !st.stage.Publishable && target.Key != "" {
				counted, err := s.countApprovals(ctx, c, id, st.version, target, append([]Review{rv}, reviews...))
				if err != nil {
					return DocumentReview{}, err
				}
				if len(counted) >= target.Approvals {
					if err := s.putStage(ctx, p, c, *w, id, st, target); err != nil {
						return DocumentReview{}, err
					}
					change.Kind, change.Stage = ReviewApproved, w.Stages[at]
				}
			}
			if err := s.tellReviewed(ctx, change); err != nil {
				return DocumentReview{}, err
			}
		}
		return s.documentReview(ctx, c, *w, id)
	})
}

// mayApprove refuses p's approval for stage of a version author made.
func (s *Store) mayApprove(ctx context.Context, p access.Principal, c *pannierschema.Collection, stage Stage, author versionAuthor) error {
	if stage.Key == "" {
		return &DeniedError{Decision: access.Deny(i18n.M("server.workflows.nothingToApprove"))}
	}
	if len(stage.Approvers) > 0 && !slices.Contains(stage.Approvers, string(p.Role)) {
		return &DeniedError{Decision: access.Deny(i18n.M("server.workflows.notApprover",
			"role", s.roleLabel(ctx, p), "stage", stage.Label))}
	}
	if !stage.SelfApproval && author.wrote(principalUser(p)) {
		return &DeniedError{Decision: access.Deny(i18n.M("server.workflows.ownVersion"))}
	}
	return nil
}

// approvedBy reports whether p, or another token or session of the same
// person, approved version v since its last request for changes. reviews
// are the newest first.
func (s *Store) approvedBy(ctx context.Context, reviews []Review, p access.Principal, v int64) bool {
	user := principalUser(p)
	for _, rv := range reviews {
		if rv.Version != v {
			continue
		}
		if rv.Verdict == RequestChanges {
			return false
		}
		if rv.Author.Kind == p.Kind && rv.Author.ID == p.ID {
			return true
		}
		if user != "" && s.reviewerUser(ctx, rv.Author) == user {
			return true
		}
	}
	return false
}

// ApproveDecision says whether p may approve the latest save of a
// document now, and why not, for the admin's Approve button. It checks
// what Review checks, without writing.
func (s *Store) ApproveDecision(ctx context.Context, p access.Principal, collection, id string) (access.Decision, error) {
	c := s.reg.Collection(collection)
	if c == nil {
		return access.Decision{}, ErrUnknownCollection
	}
	if d := s.decide(ctx, p, access.Approve, c.Name); !d.Allowed {
		return d, nil
	}
	w, err := workflowOf(ctx, c.Name)
	if err != nil || w == nil {
		return access.Deny(i18n.M("server.workflows.none", "collection", c.PluralLabel())), err
	}
	st, err := s.stageState(ctx, c, *w, id)
	if err != nil {
		return access.Decision{}, err
	}
	author, err := s.versionAuthor(ctx, c, id, st.version)
	if err != nil {
		return access.Decision{}, err
	}
	target, _ := w.approvalStage(st.index)
	var denied *DeniedError
	if err := s.mayApprove(ctx, p, c, target, author); errors.As(err, &denied) {
		return denied.Decision, nil
	} else if err != nil {
		return access.Decision{}, err
	}
	return access.Allow(i18n.M("server.workflows.mayApprove")), nil
}

// WithdrawReview deletes one of p's own reviews of a document. A withdrawn
// approval that the document's stage needed moves the document back to the
// stage before it.
func (s *Store) WithdrawReview(ctx context.Context, p access.Principal, collection, id, reviewID string) (DocumentReview, error) {
	c, err := s.allowReview(ctx, p, collection, id)
	if err != nil {
		return DocumentReview{}, err
	}
	return db.TransactionValue(ctx, func(ctx context.Context) (DocumentReview, error) {
		if !looksLikeUUID(reviewID) {
			return DocumentReview{}, ErrNotFound
		}
		var row reviewRow
		err := db.Table(ReviewTable).WhereEq("id", reviewID).WhereEq("subject", c.Name).WhereEq("subject_id", id).FirstInto(ctx, &row)
		if db.IsNotFound(err) {
			return DocumentReview{}, ErrNotFound
		}
		if err != nil {
			return DocumentReview{}, err
		}
		rv := row.review()
		if p.Kind == access.Guest || p.Kind == access.System || rv.Author.Kind != p.Kind || rv.Author.ID != p.ID {
			return DocumentReview{}, &DeniedError{Decision: access.Deny(i18n.M("server.workflows.withdrawNotYours"))}
		}
		if _, err := db.Table(ReviewTable).WhereEq("id", rv.ID).Delete(ctx); err != nil {
			return DocumentReview{}, err
		}
		if _, err := version.Append(ctx, p, ReviewTable, rv.ID, version.Deleted, nil, rv.snapshot()); err != nil {
			return DocumentReview{}, err
		}
		w, err := workflowOf(ctx, c.Name)
		if err != nil {
			return DocumentReview{}, err
		}
		if w == nil {
			return DocumentReview{}, ErrNoWorkflow
		}
		st, err := s.stageState(ctx, c, *w, id)
		if err != nil {
			return DocumentReview{}, err
		}
		if st.stage.Publishable && rv.Verdict == Approve && rv.Version == st.version {
			reviews, err := reviewsOf(ctx, c.Name, id)
			if err != nil {
				return DocumentReview{}, err
			}
			counted, err := s.countApprovals(ctx, c, id, st.version, st.stage, reviews)
			if err != nil {
				return DocumentReview{}, err
			}
			if len(counted) < st.stage.Approvals {
				back := w.Stages[0]
				for i := st.index - 1; i >= 0; i-- {
					if !w.Stages[i].Publishable {
						back = w.Stages[i]
						break
					}
				}
				if err := s.putStage(ctx, p, c, *w, id, st, back); err != nil {
					return DocumentReview{}, err
				}
			}
		}
		return s.documentReview(ctx, c, *w, id)
	})
}

// reviewTitle names a record in a refusal: its title, or "this article".
func (s *Store) reviewTitle(c *pannierschema.Collection, record Record) any {
	if c.TitleField != "" {
		if t, ok := record[c.TitleField].(string); ok && strings.TrimSpace(t) != "" {
			return "“" + cut(strings.TrimSpace(t), 80) + "”"
		}
	}
	return i18n.M("server.workflows.thisDocument", "document", c.SingularLabel().InSentence())
}

// --- The publish gate ------------------------------------------------------

// bypassKey asks a create or update that publishes, in a collection with
// a workflow, to publish without approval, with the reason.
const bypassKey = "_bypass_reason"

// checkGate refuses to publish version source of a record of c when c has a
// workflow and the version is not approved, unless it was published
// before (a rollback) or p may publish without approval and gave a
// reason, bypass. It runs in the publish's transaction.
func (s *Store) checkGate(ctx context.Context, p access.Principal, c *pannierschema.Collection, id string, current Record, source int64, bypass string) (skipped bool, err error) {
	w, err := workflowOf(ctx, c.Name)
	if err != nil || w == nil {
		return false, err
	}
	st, err := s.stageState(ctx, c, *w, id)
	if err != nil {
		return false, err
	}
	if st.version == source && st.stage.Publishable {
		reviews, err := reviewsOf(ctx, c.Name, id)
		if err != nil {
			return false, err
		}
		counted, err := s.countApprovals(ctx, c, id, source, st.stage, reviews)
		if err != nil {
			return false, err
		}
		if len(counted) >= st.stage.Approvals {
			return false, nil
		}
	}
	if before, err := publishedBefore(ctx, c, id, source); err != nil || before {
		return false, err
	}
	if bypass != "" {
		if d := s.BypassDecision(ctx, p); !d.Allowed {
			return false, &DeniedError{Decision: d}
		}
		return true, nil
	}
	title := s.reviewTitle(c, current)
	if source != st.version {
		return false, &DeniedError{Decision: access.Deny(i18n.M("server.workflows.gateOld", "title", title, "version", source))}
	}
	target, _ := w.approvalStage(st.index)
	reviews, err := reviewsOf(ctx, c.Name, id)
	if err != nil {
		return false, err
	}
	counted, err := s.countApprovals(ctx, c, id, source, target, reviews)
	if err != nil {
		return false, err
	}
	if missing := target.Approvals - len(counted); missing > 0 {
		return false, &DeniedError{Decision: access.Deny(i18n.M("server.workflows.gate", "title", title, "count", missing))}
	}
	return false, &DeniedError{Decision: access.Deny(i18n.M("server.workflows.gateStage", "title", title, "stage", st.stage.Label, "publishable", target.Label))}
}

// gate is checkGate for a publish that needs no record of whether the
// approval was skipped.
func (s *Store) gate(ctx context.Context, p access.Principal, c *pannierschema.Collection, id string, current Record, source int64, bypass string) error {
	_, err := s.checkGate(ctx, p, c, id, current, source, bypass)
	return err
}

// publishedBefore reports whether version source of a record was
// published at some time: publishing it again needs no new approval.
func publishedBefore(ctx context.Context, c *pannierschema.Collection, id string, source int64) (bool, error) {
	history, err := version.List(ctx, c.Name, id)
	if err != nil {
		return false, err
	}
	for _, v := range history {
		if v.Op != version.Published {
			continue
		}
		if n, ok := asInt(v.Snapshot["version"]); ok && n == source {
			return true, nil
		}
	}
	return false, nil
}

// BypassDecision says whether p may publish without approval, with a
// written reason: a full-access role (super), or the system, never an
// agent and never a token narrowed by scopes.
func (s *Store) BypassDecision(ctx context.Context, p access.Principal) access.Decision {
	if o, ok := audit.OriginOf(ctx); ok && o.Via == audit.Agent {
		return access.Deny(i18n.M("server.workflows.bypassAgent"))
	}
	if p.Kind == access.System {
		return access.Allow(i18n.M("server.access.system", "actor", p.Name))
	}
	if p.Kind == access.Guest || p.Scopes != nil {
		return access.Deny(i18n.M("server.workflows.bypassFullAccess"))
	}
	if policy, ok, err := s.policy(ctx); err == nil && ok {
		if r, found := policy.Role(p.Role); found && r.Super {
			return access.Allow(i18n.M("server.workflows.mayBypass"))
		}
	}
	return access.Deny(i18n.M("server.workflows.bypassFullAccess"))
}

// checkBypass trims a reason for publishing without approval and checks
// its length. An empty reason is no bypass.
func checkBypass(reason string) (string, error) {
	reason = strings.TrimSpace(reason)
	if utf8.RuneCountInString(reason) > MaxBypassReason {
		return "", invalidField(bypassKey, i18n.M("server.workflows.bypassTooLong", "max", MaxBypassReason))
	}
	return reason, nil
}

// allowBypass checks a reason for publishing without approval, and that
// p may give one, before the publish starts. It returns the trimmed
// reason.
func (s *Store) allowBypass(ctx context.Context, p access.Principal, reason string) (string, error) {
	reason, err := checkBypass(reason)
	if err != nil || reason == "" {
		return reason, err
	}
	if d := s.BypassDecision(ctx, p); !d.Allowed {
		return "", &DeniedError{Decision: d}
	}
	return reason, nil
}

// bypassing reports whether ctx carries a reason for publishing without
// approval already.
func bypassing(ctx context.Context) bool {
	o, ok := audit.OriginOf(ctx)
	return ok && o.Note != ""
}

// withBypass puts a reason for publishing without approval into ctx as the
// note of the changeset its writes belong to, which Activity shows.
func withBypass(ctx context.Context, reason string) context.Context {
	if reason == "" {
		return ctx
	}
	o, _ := audit.OriginOf(ctx)
	o.Note = reason
	return version.WithChangeset(audit.WithOrigin(ctx, o))
}

// --- My reviews ------------------------------------------------------------

// WaitingReview is a document waiting for an approval p may give.
type WaitingReview struct {
	Collection string `json:"collection"`
	ID         string `json:"id"`
	Title      string `json:"title"`
	// Stage is the stage it is in, and Approval the stage approving moves
	// it to.
	Stage    Stage `json:"stage"`
	Approval Stage `json:"approval"`
	Version  int64 `json:"version"`
	// Approvals counts the approvals it has, Needed how many it needs.
	Approvals int          `json:"approvals"`
	Needed    int          `json:"needed"`
	MovedBy   *ReviewActor `json:"moved_by"`
	MovedAt   time.Time    `json:"moved_at"`
}

// maxWaiting is how many documents WaitingReviews returns at most.
const maxWaiting = 200

// WaitingReviews lists the documents waiting for an approval p may give,
// the longest waiting first: in a stage after the first that does not
// itself allow publishing, at their latest save, in a collection where p
// holds approve and reads the record, not approved by p since the last
// request for changes, and not made by p unless the stage allows it.
func (s *Store) WaitingReviews(ctx context.Context, p access.Principal) ([]WaitingReview, error) {
	out := []WaitingReview{}
	if p.Kind == access.Guest {
		return out, nil
	}
	all, err := allWorkflows(ctx)
	if err != nil {
		return nil, err
	}
	for _, w := range all {
		for _, name := range w.Collections {
			c := s.reg.Collection(name)
			if c == nil || !c.Drafts || !s.decide(ctx, p, access.Approve, c.Name).Allowed {
				continue
			}
			d, rule, err := s.reach(ctx, p, access.Preview, c.Name)
			if err != nil {
				return nil, err
			}
			if !d.Allowed {
				continue
			}
			waiting, err := s.waitingIn(ctx, p, c, w, rule)
			if err != nil {
				return nil, err
			}
			out = append(out, waiting...)
		}
	}
	slices.SortStableFunc(out, func(a, b WaitingReview) int { return a.MovedAt.Compare(b.MovedAt) })
	if len(out) > maxWaiting {
		out = out[:maxWaiting]
	}
	return out, nil
}

func (s *Store) waitingIn(ctx context.Context, p access.Principal, c *pannierschema.Collection, w Workflow, rule *recordRule) ([]WaitingReview, error) {
	var keys []string
	for i, st := range w.Stages {
		if i > 0 && !st.Publishable {
			keys = append(keys, st.Key)
		}
	}
	if len(keys) == 0 {
		return nil, nil
	}
	var rows []stateRow
	if err := db.Table(WorkflowStateTable).WhereEq("workflow_id", w.ID).WhereEq("subject", c.Name).
		WhereIn("stage", keys).OrderBy("updated_at").Limit(maxWaiting*2).GetInto(ctx, &rows); err != nil {
		return nil, err
	}
	ids := make([]string, 0, len(rows))
	for _, r := range rows {
		ids = append(ids, r.SubjectID)
	}
	saves, err := version.LatestSaves(ctx, c.Name, ids)
	if err != nil {
		return nil, err
	}
	var out []WaitingReview
	for _, r := range rows {
		if saves[r.SubjectID] != r.Version {
			continue // Saved since it moved: in the first stage again.
		}
		current, err := s.find(ctx, working(c), r.SubjectID)
		if errors.Is(err, ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if !rule.holds(current) {
			continue
		}
		st, at, _ := w.Stage(r.Stage)
		target, _ := w.approvalStage(at)
		author, err := s.versionAuthor(ctx, c, r.SubjectID, r.Version)
		if err != nil {
			return nil, err
		}
		if s.mayApprove(ctx, p, c, target, author) != nil {
			continue
		}
		reviews, err := reviewsOf(ctx, c.Name, r.SubjectID)
		if err != nil {
			return nil, err
		}
		if s.approvedBy(ctx, reviews, p, r.Version) {
			continue
		}
		counted, err := s.countApprovals(ctx, c, r.SubjectID, r.Version, target, reviews)
		if err != nil {
			return nil, err
		}
		title := ""
		if c.TitleField != "" {
			title, _ = current[c.TitleField].(string)
		}
		out = append(out, WaitingReview{
			Collection: c.Name, ID: r.SubjectID, Title: title, Stage: st, Approval: target, Version: r.Version,
			Approvals: len(counted), Needed: target.Approvals,
			MovedBy: &ReviewActor{Kind: access.PrincipalKind(r.UpdatedByKind), ID: deref(r.UpdatedByID), Name: r.UpdatedByName},
			MovedAt: r.UpdatedAt.UTC(),
		})
	}
	return out, nil
}

// Stages returns the stage of each record with these IDs of a collection
// with a workflow, by ID, for a table's column; nil when the collection has
// none. It checks no permission: the caller lists records it may read.
func (s *Store) Stages(ctx context.Context, collection string, ids []string) (map[string]Stage, error) {
	c := s.reg.Collection(collection)
	if c == nil || !c.Drafts {
		return nil, nil
	}
	w, err := workflowOf(ctx, c.Name)
	if err != nil || w == nil {
		return nil, err
	}
	ids = slices.DeleteFunc(slices.Clone(ids), func(id string) bool { return !looksLikeUUID(id) })
	out := map[string]Stage{}
	if len(ids) == 0 {
		return out, nil
	}
	var rows []stateRow
	if err := db.Table(WorkflowStateTable).WhereEq("subject", c.Name).WhereIn("subject_id", ids).GetInto(ctx, &rows); err != nil {
		return nil, err
	}
	saves, err := version.LatestSaves(ctx, c.Name, ids)
	if err != nil {
		return nil, err
	}
	for _, id := range ids {
		out[id] = w.Stages[0]
	}
	for _, r := range rows {
		if r.WorkflowID != w.ID || saves[r.SubjectID] != r.Version {
			continue
		}
		if st, _, ok := w.Stage(r.Stage); ok {
			out[r.SubjectID] = st
		}
	}
	return out, nil
}

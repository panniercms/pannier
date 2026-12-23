package tests

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"go.laravel.com/laraveltest"

	"github.com/panniercms/pannier"
	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/internal/accounts"
	"github.com/panniercms/pannier/internal/audit"
	"github.com/panniercms/pannier/internal/engine"
	"github.com/panniercms/pannier/internal/notifications"
	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/internal/testkit"
	"github.com/panniercms/pannier/internal/version"
	"github.com/panniercms/pannier/schema"
)

// These tests cover ADR 0031's phase 3b: review workflows as data, stages
// per version, approvals, requests for changes, the publish gate and its
// bypass, schedules, and My reviews.

// editorial is the workflow the tests use: Draft, In review, then Approved,
// which may be published with one approval from a reviewer.
func editorial(collections ...string) store.WorkflowInput {
	return store.WorkflowInput{
		Name: "editorial", Label: "Editorial", Collections: collections,
		Stages: []store.Stage{
			{Key: "draft", Label: "Draft"},
			{Key: "in_review", Label: "In review"},
			{Key: "approved", Label: "Approved", Publishable: true, Approvals: 1, Approvers: []string{"reviewer"}},
		},
	}
}

// workflowApp has articles with drafts in the editorial workflow, an
// author who writes and publishes, a reviewer who approves, and an article
// the author wrote.
type workflowFixture struct {
	client   *laraveltest.Client
	cms      *pannier.Pannier
	s        *store.Store
	author   accounts.User
	reviewer accounts.User
	id       string
}

func workflowApp(t *testing.T) workflowFixture {
	t.Helper()
	client, cms := newApp(t, func(cfg *pannier.Config) {
		for _, c := range cfg.Collections {
			if c.Name == "articles" {
				c.Drafts = true
			}
		}
	}, nil)
	makeRole(t, client, "author", "Author", map[string][]access.Action{
		access.AllCollections: {access.Read, access.Create, access.Update, access.Publish, access.Preview},
	})
	makeRole(t, client, "reviewer", "Reviewer", map[string][]access.Action{
		access.AllCollections: {access.Read, access.Update, access.Publish, access.Preview, access.Approve},
	})
	f := workflowFixture{client: client, cms: cms, s: engine.Store(cms)}
	f.author = makeUser(t, client, "ada@example.com", "Ada", "author")
	f.reviewer = makeUser(t, client, "grace@example.com", "Grace", "reviewer")
	ctx := client.Context()
	if _, err := f.s.CreateWorkflow(ctx, system, editorial("articles")); err != nil {
		t.Fatal(err)
	}
	a, err := f.s.Create(ctx, f.author.Principal(), "articles", map[string]any{"title": "Launch plan"})
	if err != nil {
		t.Fatal(err)
	}
	f.id = a["id"].(string)
	return f
}

func deniedSaying(err error, want string) bool {
	var d *store.DeniedError
	return errors.As(err, &d) && d.Decision.Reason == want
}

// A workflow is checked before it is saved.
func TestWorkflowValidation(t *testing.T) {
	f := workflowApp(t)
	ctx := f.client.Context()
	bad := func(mutate func(*store.WorkflowInput), field string) {
		t.Helper()
		in := editorial()
		in.Name = "other"
		mutate(&in)
		if _, err := f.s.CreateWorkflow(ctx, system, in); !invalidOn(err, field) {
			t.Fatalf("want a problem on %s, got %v", field, err)
		}
	}
	bad(func(in *store.WorkflowInput) { in.Name = "Bad Name" }, "name")
	bad(func(in *store.WorkflowInput) { in.Name = "editorial" }, "name")
	bad(func(in *store.WorkflowInput) { in.Collections = []string{"articles"} }, "collections")
	bad(func(in *store.WorkflowInput) { in.Collections = []string{"authors"} }, "collections")
	bad(func(in *store.WorkflowInput) { in.Stages = in.Stages[:1] }, "stages")
	bad(func(in *store.WorkflowInput) {
		in.Stages[2].Publishable = false
		in.Stages[2].Approvers = nil
		in.Stages[2].Approvals = 0
	}, "stages")
	bad(func(in *store.WorkflowInput) { in.Stages[0].Publishable = true }, "stages.draft")
	bad(func(in *store.WorkflowInput) { in.Stages[2].Approvers = []string{"nobody"} }, "stages.approved")
	bad(func(in *store.WorkflowInput) { in.Stages[1].Approvals = 2 }, "stages.in_review")

	// Only update on @workflows changes them; an editor may not even list
	// them.
	editor := makeUser(t, f.client, "edith@example.com", "Edith", "editor")
	if _, err := f.s.Workflows(ctx, editor.Principal()); !isDenied(err) {
		t.Fatalf("an editor listing workflows: %v", err)
	}
	in := editorial()
	in.Name = "other"
	if _, err := f.s.CreateWorkflow(ctx, editor.Principal(), in); !isDenied(err) {
		t.Fatalf("an editor creating a workflow: %v", err)
	}
	// Every change is a version.
	w, err := f.s.Workflow(ctx, system, "editorial")
	if err != nil {
		t.Fatal(err)
	}
	if h, _ := version.List(ctx, store.WorkflowTable, w.ID); len(h) != 1 || h[0].Op != version.Created {
		t.Fatalf("history = %+v", h)
	}
}

// A document moves through the stages; an approval of its latest save lets
// it be published, and a save after that needs approving again.
func TestWorkflowApproveAndPublish(t *testing.T) {
	f := workflowApp(t)
	ctx := f.client.Context()
	author, reviewer := f.author.Principal(), f.reviewer.Principal()

	r, err := f.s.ReviewOf(ctx, author, "articles", f.id)
	if err != nil || r.Stage != "draft" || r.Version != 1 || r.Approved {
		t.Fatalf("new document: %v %+v", err, r)
	}
	// The gate says why.
	if _, err := f.s.Publish(ctx, author, "articles", f.id, store.PublishOptions{}); !deniedSaying(err, "“Launch plan” needs 1 more approval before it is published.") {
		t.Fatalf("publishing a draft: %v", err)
	}
	// Nobody moves to a publishable stage without approvals.
	if _, err := f.s.MoveStage(ctx, author, "articles", f.id, store.MoveInput{Stage: "approved"}); !isDenied(err) {
		t.Fatalf("moving to approved: %v", err)
	}
	if r, err = f.s.MoveStage(ctx, author, "articles", f.id, store.MoveInput{Stage: "in_review", Expect: 1}); err != nil || r.Stage != "in_review" || r.MovedBy.Name != "Ada" {
		t.Fatalf("moving to review: %v %+v", err, r)
	}
	// The reviewer heard of it, and has it in My reviews.
	if got := rows(t, f.client, f.reviewer.ID); len(got) != 1 || got[0].Kind != notifications.ReviewRequested {
		t.Fatalf("reviewer's items = %+v", got)
	}
	waiting, err := f.s.WaitingReviews(ctx, reviewer)
	if err != nil || len(waiting) != 1 || waiting[0].ID != f.id || waiting[0].Title != "Launch plan" || waiting[0].Needed != 1 {
		t.Fatalf("waiting = %v %+v", err, waiting)
	}
	if mine, _ := f.s.WaitingReviews(ctx, author); len(mine) != 0 {
		t.Fatalf("the author may not approve, yet waits for %+v", mine)
	}

	// The author may not approve: the role lacks approve.
	if _, err := f.s.Review(ctx, author, "articles", f.id, store.ReviewInput{Verdict: store.Approve}); !isDenied(err) {
		t.Fatalf("the author approving: %v", err)
	}
	r, err = f.s.Review(ctx, reviewer, "articles", f.id, store.ReviewInput{Verdict: store.Approve, Expect: 1})
	if err != nil || r.Stage != "approved" || !r.Approved || r.Approvals != 1 || len(r.Reviews) != 1 || !r.Reviews[0].Counts {
		t.Fatalf("approving: %v %+v", err, r)
	}
	if got := rows(t, f.client, f.author.ID); len(got) != 1 || got[0].Kind != notifications.ReviewApproved {
		t.Fatalf("author's items = %+v", got)
	}
	if waiting, _ := f.s.WaitingReviews(ctx, reviewer); len(waiting) != 0 {
		t.Fatalf("still waiting: %+v", waiting)
	}
	// Approving twice changes nothing.
	if r, err = f.s.Review(ctx, reviewer, "articles", f.id, store.ReviewInput{Verdict: store.Approve}); err != nil || len(r.Reviews) != 1 {
		t.Fatalf("approving twice: %v %+v", err, r)
	}
	if _, err := f.s.Publish(ctx, author, "articles", f.id, store.PublishOptions{}); err != nil {
		t.Fatalf("publishing an approved version: %v", err)
	}

	// A save after the approval puts the new version in the first stage,
	// and the gate refuses it.
	if _, err := f.s.Update(ctx, author, "articles", f.id, map[string]any{"title": "Launch plan, v2"}); err != nil {
		t.Fatal(err)
	}
	if r, _ = f.s.ReviewOf(ctx, author, "articles", f.id); r.Stage != "draft" || r.Approved || r.Approvals != 0 {
		t.Fatalf("after a save: %+v", r)
	}
	if _, err := f.s.Publish(ctx, author, "articles", f.id, store.PublishOptions{}); !isDenied(err) {
		t.Fatalf("publishing an unapproved save: %v", err)
	}
	// Publishing the version published before needs no new approval: a
	// rollback stays fast.
	if _, err := f.s.Publish(ctx, author, "articles", f.id, store.PublishOptions{Version: 1}); err != nil {
		t.Fatalf("publishing an earlier published version: %v", err)
	}
	// A copy starts at the first stage, whatever its original's stage.
	copies, err := f.s.Duplicate(ctx, author, "articles", f.id, store.DuplicateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if r, err := f.s.ReviewOf(ctx, author, "articles", copies[0]["id"].(string)); err != nil || r.Stage != "draft" || len(r.Reviews) != 0 {
		t.Fatalf("a copy: %v %+v", err, r)
	}
	// _publish on save is refused without a reason.
	if _, err := f.s.Update(ctx, author, "articles", f.id, map[string]any{"title": "Launch plan, v3", "_publish": true}); !isDenied(err) {
		t.Fatalf("_publish in a workflow collection: %v", err)
	}
	// Stage moves and reviews are versions, listed in Activity.
	page, err := f.s.Log(ctx, system, store.LogQuery{Groups: []string{"reviews"}})
	if err != nil {
		t.Fatal(err)
	}
	var events []string
	for _, e := range page.Data {
		events = append(events, e.Event)
	}
	for _, want := range []string{"workflow.created", "review.moved", "review.given"} {
		if !slices.Contains(events, want) {
			t.Fatalf("activity %v lacks %s", events, want)
		}
	}
}

// Nobody approves a version they wrote, unless the stage allows it.
func TestWorkflowSelfApproval(t *testing.T) {
	f := workflowApp(t)
	ctx := f.client.Context()
	reviewer := f.reviewer.Principal()
	if _, err := f.s.Update(ctx, reviewer, "articles", f.id, map[string]any{"title": "Grace's edit"}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.s.Review(ctx, reviewer, "articles", f.id, store.ReviewInput{Verdict: store.Approve}); !deniedSaying(err,
		"You made this version, and nobody approves their own work in this workflow. Someone else needs to approve it.") {
		t.Fatalf("approving one's own version: %v", err)
	}
	in := editorial("articles")
	in.Stages[2].SelfApproval = true
	w, _ := f.s.Workflow(ctx, system, "editorial")
	if _, err := f.s.UpdateWorkflow(ctx, system, w.ID, in); err != nil {
		t.Fatal(err)
	}
	if r, err := f.s.Review(ctx, reviewer, "articles", f.id, store.ReviewInput{Verdict: store.Approve}); err != nil || !r.Approved {
		t.Fatalf("approving one's own version where allowed: %v %+v", err, r)
	}
	// A role the stage does not name cannot approve, even with approve.
	makeRole(t, f.client, "legal", "Legal", map[string][]access.Action{access.AllCollections: {access.Read, access.Preview, access.Approve}})
	lee := makeUser(t, f.client, "lee@example.com", "Lee", "legal")
	if _, err := f.s.Review(ctx, lee.Principal(), "articles", f.id, store.ReviewInput{Verdict: store.Approve}); !isDenied(err) {
		t.Fatalf("a role the stage does not name approving: %v", err)
	}
}

// A reviewer who writes a version with a token, then revokes the token,
// still made that version: they cannot approve it (security review H1).
func TestWorkflowSelfApprovalThroughRevokedToken(t *testing.T) {
	f := workflowApp(t)
	ctx := f.client.Context()
	_, tok, err := accounts.CreateToken(ctx, f.reviewer.Principal(), f.reviewer, accounts.TokenInput{Name: "Script", Role: "reviewer"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.s.Update(ctx, tok.Principal(), "articles", f.id, map[string]any{"title": "Written by Grace's script"}); err != nil {
		t.Fatal(err)
	}
	if err := accounts.RevokeToken(ctx, f.reviewer.Principal(), tok.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := f.s.Review(ctx, f.reviewer.Principal(), "articles", f.id, store.ReviewInput{Verdict: store.Approve}); !deniedSaying(err,
		"You made this version, and nobody approves their own work in this workflow. Someone else needs to approve it.") {
		t.Fatalf("approving one's own version after revoking the token that wrote it: %v", err)
	}
	r, err := f.s.ReviewOf(ctx, f.author.Principal(), "articles", f.id)
	if err != nil || r.Approvals != 0 || r.Approved {
		t.Fatalf("review = %v %+v", err, r)
	}
}

// One person's approvals count once, however many tokens they approve
// with (security review H2).
func TestWorkflowApprovalsCountPerPerson(t *testing.T) {
	f := workflowApp(t)
	ctx := f.client.Context()
	in := editorial("articles")
	in.Stages[2].Approvals = 2
	w, _ := f.s.Workflow(ctx, system, "editorial")
	if _, err := f.s.UpdateWorkflow(ctx, system, w.ID, in); err != nil {
		t.Fatal(err)
	}
	if _, err := f.s.MoveStage(ctx, f.author.Principal(), "articles", f.id, store.MoveInput{Stage: "in_review"}); err != nil {
		t.Fatal(err)
	}
	var last store.DocumentReview
	for _, name := range []string{"First", "Second"} {
		_, tok, err := accounts.CreateToken(ctx, f.reviewer.Principal(), f.reviewer, accounts.TokenInput{Name: name, Role: "reviewer"})
		if err != nil {
			t.Fatal(err)
		}
		if last, err = f.s.Review(ctx, tok.Principal(), "articles", f.id, store.ReviewInput{Verdict: store.Approve}); err != nil {
			t.Fatal(err)
		}
	}
	r, err := f.s.Review(ctx, f.reviewer.Principal(), "articles", f.id, store.ReviewInput{Verdict: store.Approve})
	if err != nil {
		t.Fatal(err)
	}
	if last.Approvals != 1 || r.Approvals != 1 || r.Approved || r.Stage != "in_review" {
		t.Fatalf("one reviewer's approvals through two tokens and a session: %+v / %+v", last, r)
	}
}

// Requesting changes needs a comment, sends the document back to the first
// stage, tells its author, and voids the approvals given before.
func TestWorkflowRequestChanges(t *testing.T) {
	f := workflowApp(t)
	ctx := f.client.Context()
	author, reviewer := f.author.Principal(), f.reviewer.Principal()
	in := editorial("articles")
	in.Stages[2].Approvals = 2
	in.Stages[2].Approvers = nil
	w, _ := f.s.Workflow(ctx, system, "editorial")
	if _, err := f.s.UpdateWorkflow(ctx, system, w.ID, in); err != nil {
		t.Fatal(err)
	}
	if _, err := f.s.MoveStage(ctx, author, "articles", f.id, store.MoveInput{Stage: "in_review"}); err != nil {
		t.Fatal(err)
	}
	r, err := f.s.Review(ctx, reviewer, "articles", f.id, store.ReviewInput{Verdict: store.Approve})
	if err != nil || r.Stage != "in_review" || r.Approvals != 1 || r.Needed != 2 || r.Approved {
		t.Fatalf("one of two approvals: %v %+v", err, r)
	}
	if _, err := f.s.Review(ctx, reviewer, "articles", f.id, store.ReviewInput{Verdict: store.RequestChanges}); !invalidOn(err, "body") {
		t.Fatalf("asking for changes without saying which: %v", err)
	}
	r, err = f.s.Review(ctx, reviewer, "articles", f.id, store.ReviewInput{Verdict: store.RequestChanges, Body: "Cite the source."})
	if err != nil || r.Stage != "draft" || r.Approvals != 0 || len(r.Reviews) != 2 || r.Reviews[0].Body != "Cite the source." {
		t.Fatalf("requesting changes: %v %+v", err, r)
	}
	got := rows(t, f.client, f.author.ID)
	if len(got) != 1 || got[0].Kind != notifications.ChangesRequested {
		t.Fatalf("author's items = %+v", got)
	}
	// Withdrawing works on one's own reviews only.
	approval := r.Reviews[1].ID
	if _, err := f.s.WithdrawReview(ctx, author, "articles", f.id, approval); !isDenied(err) {
		t.Fatalf("withdrawing someone else's review: %v", err)
	}
	if r, err = f.s.WithdrawReview(ctx, reviewer, "articles", f.id, approval); err != nil || len(r.Reviews) != 1 {
		t.Fatalf("withdrawing: %v %+v", err, r)
	}
}

// A full-access role may publish without approval, with a reason kept as
// the changeset's note; nobody else may, and agents never.
func TestWorkflowBypass(t *testing.T) {
	f := workflowApp(t)
	ctx := f.client.Context()
	admin := makeUser(t, f.client, "root@example.com", "Root", "admin")
	if _, err := f.s.Publish(ctx, f.author.Principal(), "articles", f.id, store.PublishOptions{Bypass: "Urgent"}); !deniedSaying(err,
		"Only a role with full access may publish without approval.") {
		t.Fatalf("an author bypassing: %v", err)
	}
	agent := audit.WithOrigin(ctx, audit.Origin{Via: audit.Agent})
	if _, err := f.s.Publish(agent, admin.Principal(), "articles", f.id, store.PublishOptions{Bypass: "Urgent"}); !isDenied(err) {
		t.Fatalf("an agent bypassing: %v", err)
	}
	if _, err := f.s.Publish(ctx, admin.Principal(), "articles", f.id, store.PublishOptions{}); !isDenied(err) {
		t.Fatalf("an administrator without a reason: %v", err)
	}
	if _, err := f.s.Publish(ctx, admin.Principal(), "articles", f.id, store.PublishOptions{Bypass: "  Legal signed off by phone.  "}); err != nil {
		t.Fatalf("an administrator with a reason: %v", err)
	}
	h, _ := version.List(ctx, "articles", f.id)
	cs, err := audit.Changesets(ctx, []string{h[0].ChangesetID})
	if err != nil || h[0].Op != version.Published || cs[h[0].ChangesetID].Note != "Legal signed off by phone." {
		t.Fatalf("changeset = %v %+v", err, cs)
	}
	// The publish's version says the approval was skipped (ADR 0052),
	// which an application's own note cannot be mistaken for.
	if !h[0].Cause.WithoutApproval {
		t.Fatalf("the publish's cause = %+v, want without_approval", h[0].Cause)
	}
	// _publish with a reason on save.
	rec, err := f.s.Update(ctx, admin.Principal(), "articles", f.id, map[string]any{
		"title": "Hot fix", "_publish": true, "_bypass_reason": "Typo in the headline.",
	})
	if err != nil || rec[store.StatusKey] != store.StatusPublished {
		t.Fatalf("saving and publishing with a reason: %v %+v", err, rec)
	}
	if h, _ := version.List(ctx, "articles", f.id); h[0].Op != version.Published || !h[0].Cause.WithoutApproval || h[1].Cause.WithoutApproval {
		t.Fatalf("saved and published: %+v, %+v; want the cause on the publish only", h[0].Cause, h[1].Cause)
	}
	if _, err := f.s.Update(ctx, admin.Principal(), "articles", f.id, map[string]any{"title": "x", "_bypass_reason": "y"}); !invalidOn(err, "_bypass_reason") {
		t.Fatalf("a reason without _publish: %v", err)
	}
}

// A schedule needs its pinned version approved, and checks again when due.
func TestWorkflowSchedules(t *testing.T) {
	f := workflowApp(t)
	ctx := f.client.Context()
	author, reviewer := f.author.Principal(), f.reviewer.Principal()
	at := f.client.Now().Add(time.Hour)
	if _, err := f.s.SetSchedule(ctx, author, "articles", f.id, store.ScheduleInput{PublishAt: &at}); !isDenied(err) {
		t.Fatalf("scheduling an unapproved version: %v", err)
	}
	r, err := f.s.Review(ctx, reviewer, "articles", f.id, store.ReviewInput{Verdict: store.Approve})
	if err != nil || !r.Approved {
		t.Fatalf("approving from the first stage: %v %+v", err, r)
	}
	if _, err := f.s.SetSchedule(ctx, author, "articles", f.id, store.ScheduleInput{PublishAt: &at}); err != nil {
		t.Fatalf("scheduling an approved version: %v", err)
	}
	// The approval is withdrawn: the document leaves the approved stage,
	// and the schedule fails with the reason when due.
	if r, err = f.s.WithdrawReview(ctx, reviewer, "articles", f.id, r.Reviews[0].ID); err != nil || r.Stage != "in_review" || r.Approved {
		t.Fatalf("withdrawing: %v %+v", err, r)
	}
	res, err := f.s.PublishDue(ctx, at.Add(time.Minute))
	if err != nil || len(res.Failed) != 1 || res.Failed[0].Error != "“Launch plan” needs 1 more approval before it is published." {
		t.Fatalf("due: %v %+v", err, res)
	}
}

// The REST API reads and writes the same.
func TestWorkflowAPI(t *testing.T) {
	client := newClientWith(t, func(cfg *pannier.Config) {
		for _, c := range cfg.Collections {
			if c.Name == "articles" {
				c.Drafts = true
			}
		}
	})
	admin := client.WithToken(testkit.Token(t, client, "ada@example.com", "admin"))
	id := admin.PostJSON("/api/v1/articles", map[string]any{"title": "Hello"}).AssertCreated().JSON[map[string]any]()["id"].(string)
	admin.GetJSON("/api/v1/articles/" + id + "/workflow").AssertNotFound()

	in := editorial("articles")
	in.Stages[2].Approvers = nil
	in.Stages[2].SelfApproval = true
	admin.PostJSON("/api/v1/workflows", map[string]any{
		"name": in.Name, "label": in.Label, "collections": in.Collections, "stages": in.Stages,
	}).AssertCreated().AssertJSONPath("data.name", "editorial")
	admin.PostJSON("/api/v1/workflows", map[string]any{"name": "x", "stages": []any{}, "extra": 1}).AssertUnprocessable()
	admin.GetJSON("/api/v1/workflows/editorial").AssertOK().AssertJSONPath("data.stages.2.key", "approved")

	admin.GetJSON("/api/v1/articles/"+id+"/workflow").AssertOK().AssertJSONPath("data.stage", "draft")
	admin.PostJSON("/api/v1/articles/"+id+"/publish", nil).AssertForbidden().
		AssertJSONPath("message", "“Hello” needs 1 more approval before it is published.")
	admin.PostJSON("/api/v1/articles/"+id+"/workflow/stage", map[string]any{"stage": "in_review", "_version": 1}).
		AssertOK().AssertJSONPath("data.stage", "in_review")
	admin.PostJSON("/api/v1/articles/"+id+"/reviews", map[string]any{"verdict": "approve"}).
		AssertCreated().AssertJSONPath("data.stage", "approved").AssertJSONPath("data.approved", true)
	admin.PostJSON("/api/v1/articles/"+id+"/publish", nil).AssertOK()

	// A new save, published with a reason.
	admin.PatchJSON("/api/v1/articles/"+id, map[string]any{"title": "Hello again"}).AssertOK()
	admin.PostJSON("/api/v1/articles/"+id+"/publish", map[string]any{"_bypass_reason": 3}).AssertUnprocessable()
	admin.PostJSON("/api/v1/articles/"+id+"/publish", map[string]any{"_bypass_reason": "Outage fix."}).AssertOK()
	admin.GetJSON("/api/v1/workflows/reviews").AssertOK()
	admin.DeleteJSON("/api/v1/workflows/editorial").AssertNoContent()
	admin.GetJSON("/api/v1/articles/" + id + "/workflow").AssertNotFound()
}

// No collection may be called workflows: the API serves them there.
func TestWorkflowsNameIsReserved(t *testing.T) {
	_, err := pannier.New(pannier.Config{Collections: []*schema.Collection{{Name: "workflows", Fields: []*schema.Field{schema.Text("title")}}}})
	if err == nil {
		t.Fatal("a collection called workflows was accepted")
	}
}

// The approve action is new in the roles: only full access holds it until
// someone gives it, and it has no own form.
func TestApproveAction(t *testing.T) {
	for _, r := range access.DefaultRoles() {
		if !r.Super && r.Allows(access.Approve, "articles") {
			t.Fatalf("%s may approve", r.Name)
		}
	}
	r := access.RoleDef{Name: "x", Permissions: map[string][]access.Action{
		"articles": {access.Approve, access.Own(access.Approve)}, access.Users: {access.Approve},
		access.Workflows: {access.Read, access.Update, access.Delete},
	}}.Normalize()
	if !slices.Equal(r.Permissions["articles"], []access.Action{access.Approve}) || r.Permissions[access.Users] != nil ||
		!slices.Equal(r.Permissions[access.Workflows], []access.Action{access.Read, access.Update}) {
		t.Fatalf("normalized = %+v", r.Permissions)
	}
	if (access.RoleDef{Permissions: map[string][]access.Action{access.AllCollections: {access.Update}}}).Allows(access.Update, access.Workflows) {
		t.Fatal("every collection covers @workflows")
	}
}

// An agent's publish goes through the gate and never bypasses it, even with
// an administrator's token (ADR 0039).
func TestWorkflowAgentsNeverBypass(t *testing.T) {
	client, cms := agentApp(t, nil)
	in := editorial("articles")
	in.Stages[2].Approvers = nil
	if _, err := engine.Store(cms).CreateWorkflow(client.Context(), system, in); err != nil {
		t.Fatal(err)
	}
	token := testkit.AgentToken(t, client, "ada@example.com", "admin", "--allow articles=read,preview,create,update,publish")
	s := testkit.Connect(t, client, token, "")
	id := testkit.MustCall(t, s, "create_record", map[string]any{"collection": "articles", "values": map[string]any{"title": "Agent news"}})["data"].(map[string]any)["id"].(string)
	out, isErr := testkit.Call(t, s, "publish_record", map[string]any{"collection": "articles", "id": id})
	if !isErr || !strings.Contains(fmt.Sprint(out), "needs 1 more approval") {
		t.Fatalf("an agent publishing an unapproved version gave %v", out)
	}
	out, isErr = testkit.Call(t, s, "update_record", map[string]any{"collection": "articles", "id": id, "version": 1,
		"values": map[string]any{"title": "Agent news!", "_publish": true, "_bypass_reason": "Trust me."}})
	if !isErr || !strings.Contains(fmt.Sprint(out), "never publishes without approval") {
		t.Fatalf("an agent bypassing gave %v", out)
	}
}

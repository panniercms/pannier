package store_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"go.laravel.com/db"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/internal/audit"
	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/internal/testdb"
	"github.com/panniercms/pannier/internal/version"
	"github.com/panniercms/pannier/schema"
)

// These tests cover releases (ADR 0031, section 3).

// releaser may do what an editor does, and manage releases.
var releaser = access.Principal{Kind: access.User, ID: "u7", Name: "Rhea", Role: "releaser"}

// planner may manage releases but not publish.
var planner = access.Principal{Kind: access.User, ID: "u8", Name: "Pia", Role: "planner"}

func setupReleases(t *testing.T, options ...store.Option) (context.Context, *store.Store) {
	t.Helper()
	reg, err := schema.NewRegistry(draftCollections()...)
	if err != nil {
		t.Fatal(err)
	}
	ctx := testdb.Open(t, version.Migration, version.CauseMigration, audit.Migrations[0], audit.Migrations[1], audit.ClientMigration, audit.ReleaseMigration,
		store.ScheduleMigration, store.ScheduleErrorTextMigration, store.MediaMigration, store.MediaLocalesMigration, store.ReferencesMigration, store.SchemaMigration,
		store.MediaFocalMigration, store.MediaFoldersMigration, store.PathsMigration, store.WorkflowMigration, store.ReleaseMigration)
	plan, err := store.PlanMigration(ctx, reg)
	if err != nil {
		t.Fatal(err)
	}
	if err := plan.Apply(ctx, false); err != nil {
		t.Fatal(err)
	}
	roles := append(access.DefaultRoles(),
		access.RoleDef{Name: "releaser", Label: "Releaser", Permissions: map[string][]access.Action{
			access.AllCollections: {access.Read, access.Create, access.Update, access.Delete, access.Publish, access.Preview},
			access.Releases:       {access.Read, access.Create, access.Update, access.Delete},
		}},
		access.RoleDef{Name: "planner", Label: "Planner", Permissions: map[string][]access.Action{
			access.AllCollections: {access.Read, access.Create, access.Update, access.Preview},
			access.Releases:       {access.Read, access.Create, access.Update, access.Delete},
		}},
	)
	return ctx, store.New(reg, append([]store.Option{store.WithAuthorizer(access.NewPolicy(roles...))}, options...)...)
}

func mustRelease(t *testing.T, ctx context.Context, s *store.Store, title string) store.Release {
	t.Helper()
	rel, err := s.CreateRelease(ctx, releaser, store.ReleaseInput{Title: title})
	if err != nil {
		t.Fatalf("create release: %v", err)
	}
	return rel
}

func mustAdd(t *testing.T, ctx context.Context, s *store.Store, rel, collection, id string, action store.ReleaseAction) store.ReleaseDetail {
	t.Helper()
	d, err := s.AddToRelease(ctx, releaser, rel, store.ReleaseItemInput{Collection: collection, ID: id, Action: action})
	if err != nil {
		t.Fatalf("add to release: %v", err)
	}
	return d
}

func update(t *testing.T, ctx context.Context, s *store.Store, collection, id string, input map[string]any) {
	t.Helper()
	if _, err := s.Update(ctx, editor, collection, id, input); err != nil {
		t.Fatalf("update: %v", err)
	}
}

func publishedTitle(t *testing.T, ctx context.Context, s *store.Store, id string) any {
	t.Helper()
	r, err := s.Get(ctx, editor, "articles", id)
	if errors.Is(err, store.ErrNotFound) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	return r["title"]
}

func TestReleaseNeedsItsPermission(t *testing.T) {
	ctx, s := setupReleases(t)
	if _, err := s.CreateRelease(ctx, editor, store.ReleaseInput{Title: "Spring"}); !refused(err) {
		t.Fatalf("an editor without @releases made a release: %v", err)
	}
	if _, err := s.CreateRelease(ctx, releaser, store.ReleaseInput{Title: " "}); err == nil {
		t.Fatal("a release without a title was made")
	}
	rel := mustRelease(t, ctx, s, "Spring")
	if rel.Status != store.ReleaseOpen || rel.Revision != 1 {
		t.Fatalf("new release: %+v", rel)
	}
	tags := mustCreate(t, ctx, s, "tags", map[string]any{"name": "news"})
	if _, err := s.AddToRelease(ctx, releaser, rel.ID, store.ReleaseItemInput{Collection: "tags", ID: tags["id"].(string)}); err == nil {
		t.Fatal("a record of a collection without drafts went into a release")
	}
}

func refused(err error) bool {
	var d *store.DeniedError
	return errors.As(err, &d)
}

func TestReleasePublishesPinnedVersionsTogether(t *testing.T) {
	ctx, s := setupReleases(t)
	a := mustCreate(t, ctx, s, "articles", map[string]any{"title": "Launch"})
	b := mustCreate(t, ctx, s, "articles", map[string]any{"title": "Old news"})
	mustPublish(t, ctx, s, "articles", b["id"].(string))
	rel := mustRelease(t, ctx, s, "Launch day")
	mustAdd(t, ctx, s, rel.ID, "articles", a["id"].(string), store.ReleasePublish)
	d := mustAdd(t, ctx, s, rel.ID, "articles", b["id"].(string), store.ReleaseUnpublish)
	if len(d.Items) != 2 || d.Items[0].Version != 1 || d.Items[1].Base == 0 || len(d.Blockers) != 0 {
		t.Fatalf("detail: %+v", d)
	}
	// A save after adding is not published by the release.
	update(t, ctx, s, "articles", a["id"].(string), map[string]any{"title": "Launch (draft 2)"})
	d, err := s.Release(ctx, releaser, rel.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !d.Items[0].ChangedSinceAdded || d.Items[0].Conflict {
		t.Fatalf("item after a save: %+v", d.Items[0])
	}
	if _, err := s.PublishRelease(ctx, releaser, rel.ID, d.Revision-1); err == nil {
		t.Fatal("a stale revision published")
	}
	d, err = s.PublishRelease(ctx, releaser, rel.ID, d.Revision)
	if err != nil {
		t.Fatal(err)
	}
	if d.Status != store.ReleasePublished || d.PublishedChangeset == "" {
		t.Fatalf("published release: %+v", d.Release)
	}
	if got := publishedTitle(t, ctx, s, a["id"].(string)); got != "Launch" {
		t.Fatalf("published %v, want the pinned version", got)
	}
	if got := publishedTitle(t, ctx, s, b["id"].(string)); got != nil {
		t.Fatalf("the unpublish item is still published: %v", got)
	}
	// One changeset, which names the release.
	cs, err := audit.Changesets(ctx, []string{d.PublishedChangeset})
	if err != nil {
		t.Fatal(err)
	}
	if c := cs[d.PublishedChangeset]; c.Via != audit.Release || c.Release != rel.ID {
		t.Fatalf("changeset: %+v", c)
	}
	n, err := db.Table(version.Table).WhereEq("changeset_id", d.PublishedChangeset).WhereEq("subject", "articles").Count(ctx)
	if err != nil || n != 2 {
		t.Fatalf("%d versions of articles in the changeset (%v), want 2", n, err)
	}
	// Frozen once published.
	if _, err := s.AddToRelease(ctx, releaser, rel.ID, store.ReleaseItemInput{Collection: "articles", ID: a["id"].(string)}); err == nil {
		t.Fatal("a published release took an item")
	}
}

func TestReleaseConflictBlocksUntilResolved(t *testing.T) {
	ctx, s := setupReleases(t)
	a := mustCreate(t, ctx, s, "articles", map[string]any{"title": "First"})
	id := a["id"].(string)
	rel := mustRelease(t, ctx, s, "Campaign")
	mustAdd(t, ctx, s, rel.ID, "articles", id, store.ReleasePublish)
	// Published outside the release since it was added.
	update(t, ctx, s, "articles", id, map[string]any{"title": "Hotfix"})
	mustPublish(t, ctx, s, "articles", id)
	d, err := s.Release(ctx, releaser, rel.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !d.Items[0].Conflict || len(d.Blockers) != 1 || d.Blockers[0].Code != "conflict" {
		t.Fatalf("conflict not seen: %+v %+v", d.Items[0], d.Blockers)
	}
	_, err = s.PublishRelease(ctx, releaser, rel.ID, d.Revision)
	var blocked *store.ReleaseBlockedError
	if !errors.As(err, &blocked) || blocked.Problems[0].Code != "conflict" {
		t.Fatalf("publish with a conflict: %v", err)
	}
	// Keep the release's version: it overwrites the hotfix.
	d, err = s.UpdateReleaseItem(ctx, releaser, rel.ID, "articles", id, store.ResolveKeep, 0)
	if err != nil {
		t.Fatal(err)
	}
	if d.Items[0].Conflict || d.Items[0].Version != 1 {
		t.Fatalf("after keep: %+v", d.Items[0])
	}
	if _, err := s.PublishRelease(ctx, releaser, rel.ID, d.Revision); err != nil {
		t.Fatal(err)
	}
	if got := publishedTitle(t, ctx, s, id); got != "First" {
		t.Fatalf("published %v", got)
	}
}

func TestReleaseUpdateLatestRepins(t *testing.T) {
	ctx, s := setupReleases(t)
	a := mustCreate(t, ctx, s, "articles", map[string]any{"title": "One"})
	id := a["id"].(string)
	rel := mustRelease(t, ctx, s, "R")
	mustAdd(t, ctx, s, rel.ID, "articles", id, store.ReleasePublish)
	update(t, ctx, s, "articles", id, map[string]any{"title": "Two"})
	d, err := s.UpdateReleaseItem(ctx, releaser, rel.ID, "articles", id, store.ResolveLatest, 0)
	if err != nil {
		t.Fatal(err)
	}
	if d.Items[0].ChangedSinceAdded || d.Items[0].Version != 2 {
		t.Fatalf("after update: %+v", d.Items[0])
	}
	d, err = s.RemoveFromRelease(ctx, releaser, rel.ID, "articles", id, d.Revision)
	if err != nil || len(d.Items) != 0 {
		t.Fatalf("remove: %v %+v", err, d.Items)
	}
	if len(d.Blockers) != 1 || d.Blockers[0].Code != "empty" {
		t.Fatalf("an empty release has no blocker: %+v", d.Blockers)
	}
}

func TestReleaseRefusesInvalidPinnedVersion(t *testing.T) {
	ctx, s := setupReleases(t)
	// A draft without its required title.
	a := mustCreate(t, ctx, s, "articles", map[string]any{"body": "No title yet"})
	rel := mustRelease(t, ctx, s, "R")
	d := mustAdd(t, ctx, s, rel.ID, "articles", a["id"].(string), store.ReleasePublish)
	if len(d.Blockers) != 1 || d.Blockers[0].Code != "invalid" {
		t.Fatalf("blockers: %+v", d.Blockers)
	}
	if _, err := s.PublishRelease(ctx, releaser, rel.ID, 0); err == nil {
		t.Fatal("an invalid version published")
	}
}

func TestReleaseNeedsPublishOnEveryCollection(t *testing.T) {
	ctx, s := setupReleases(t)
	a := mustCreate(t, ctx, s, "articles", map[string]any{"title": "Hello"})
	rel, err := s.CreateRelease(ctx, planner, store.ReleaseInput{Title: "Planned"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddToRelease(ctx, planner, rel.ID, store.ReleaseItemInput{Collection: "articles", ID: a["id"].(string)}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.PublishRelease(ctx, planner, rel.ID, 0); !refused(err) {
		t.Fatalf("a role without publish published a release: %v", err)
	}
	if _, err := s.PublishRelease(ctx, releaser, rel.ID, 0); err != nil {
		t.Fatal(err)
	}
}

func TestRevertRestoresWhatWasPublished(t *testing.T) {
	ctx, s := setupReleases(t)
	fresh := mustCreate(t, ctx, s, "articles", map[string]any{"title": "Brand new"})
	old := mustCreate(t, ctx, s, "articles", map[string]any{"title": "Version A"})
	oldID := old["id"].(string)
	mustPublish(t, ctx, s, "articles", oldID)
	update(t, ctx, s, "articles", oldID, map[string]any{"title": "Version B"})
	gone := mustCreate(t, ctx, s, "articles", map[string]any{"title": "Retired"})
	mustPublish(t, ctx, s, "articles", gone["id"].(string))

	rel := mustRelease(t, ctx, s, "Big change")
	mustAdd(t, ctx, s, rel.ID, "articles", fresh["id"].(string), store.ReleasePublish)
	mustAdd(t, ctx, s, rel.ID, "articles", oldID, store.ReleasePublish)
	mustAdd(t, ctx, s, rel.ID, "articles", gone["id"].(string), store.ReleaseUnpublish)
	d, err := s.PublishRelease(ctx, releaser, rel.ID, 0)
	if err != nil {
		t.Fatal(err)
	}
	if got := publishedTitle(t, ctx, s, oldID); got != "Version B" {
		t.Fatalf("published %v", got)
	}
	res, err := s.RevertRelease(ctx, releaser, rel.ID, d.Revision, nil)
	if err != nil {
		t.Fatal(err)
	}
	if res.Release.Status != store.ReleaseReverted || len(res.Skipped) != 0 || res.Release.RevertedChangeset == "" {
		t.Fatalf("revert: %+v", res)
	}
	if got := publishedTitle(t, ctx, s, fresh["id"].(string)); got != nil {
		t.Fatalf("a record never published before is still published: %v", got)
	}
	if got := publishedTitle(t, ctx, s, oldID); got != "Version A" {
		t.Fatalf("reverted to %v, want Version A", got)
	}
	if got := publishedTitle(t, ctx, s, gone["id"].(string)); got != "Retired" {
		t.Fatalf("the unpublished record is not back: %v", got)
	}
	// A reverted release may be published again, without conflicts.
	if len(res.Release.Blockers) != 0 {
		t.Fatalf("blockers after revert: %+v", res.Release.Blockers)
	}
	if _, err := s.PublishRelease(ctx, releaser, rel.ID, res.Release.Revision); err != nil {
		t.Fatal(err)
	}
}

func TestRevertLeavesRecordsChangedSince(t *testing.T) {
	ctx, s := setupReleases(t)
	a := mustCreate(t, ctx, s, "articles", map[string]any{"title": "A"})
	id := a["id"].(string)
	rel := mustRelease(t, ctx, s, "R")
	mustAdd(t, ctx, s, rel.ID, "articles", id, store.ReleasePublish)
	if _, err := s.PublishRelease(ctx, releaser, rel.ID, 0); err != nil {
		t.Fatal(err)
	}
	update(t, ctx, s, "articles", id, map[string]any{"title": "A2"})
	mustPublish(t, ctx, s, "articles", id)
	d, err := s.Release(ctx, releaser, rel.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !d.Items[0].ChangedSincePublished {
		t.Fatalf("not seen as changed since: %+v", d.Items[0])
	}
	res, err := s.RevertRelease(ctx, releaser, rel.ID, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Skipped) != 1 || publishedTitle(t, ctx, s, id) != "A2" {
		t.Fatalf("revert touched a record changed since: %+v", res.Skipped)
	}
}

func TestScheduledReleasePublishesWhenDue(t *testing.T) {
	ctx, s := setupReleases(t)
	a := mustCreate(t, ctx, s, "articles", map[string]any{"title": "Later"})
	id := a["id"].(string)
	rel := mustRelease(t, ctx, s, "Tomorrow")
	mustAdd(t, ctx, s, rel.ID, "articles", id, store.ReleasePublish)
	at := time.Now().Add(time.Hour)
	if _, err := s.ScheduleRelease(ctx, releaser, rel.ID, time.Now().Add(-time.Minute), 0); err == nil {
		t.Fatal("a release was scheduled in the past")
	}
	d, err := s.ScheduleRelease(ctx, releaser, rel.ID, at, 0)
	if err != nil {
		t.Fatal(err)
	}
	if d.Status != store.ReleaseScheduled || d.PublishAt == nil {
		t.Fatalf("scheduled: %+v", d.Release)
	}
	// Frozen while scheduled, and no schedule of its own for the record.
	other := mustCreate(t, ctx, s, "articles", map[string]any{"title": "Other"})
	if _, err := s.AddToRelease(ctx, releaser, rel.ID, store.ReleaseItemInput{Collection: "articles", ID: other["id"].(string)}); err == nil {
		t.Fatal("a scheduled release took an item")
	}
	when := at.Add(time.Hour)
	if _, err := s.SetSchedule(ctx, editor, "articles", id, store.ScheduleInput{PublishAt: &when}); err == nil {
		t.Fatal("a record in a scheduled release got a publish schedule")
	}
	res, err := s.PublishDue(ctx, at.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Done) != 1 || len(res.Failed) != 0 {
		t.Fatalf("due: %+v", res)
	}
	if publishedTitle(t, ctx, s, id) != "Later" {
		t.Fatal("the scheduled release did not publish")
	}
	d, err = s.Release(ctx, releaser, rel.ID)
	if err != nil || d.Status != store.ReleasePublished {
		t.Fatalf("after the run: %v %+v", err, d.Release)
	}
}

func TestScheduledReleaseFailsBackToOpen(t *testing.T) {
	ctx, s := setupReleases(t)
	a := mustCreate(t, ctx, s, "articles", map[string]any{"title": "Doomed"})
	id := a["id"].(string)
	rel := mustRelease(t, ctx, s, "R")
	mustAdd(t, ctx, s, rel.ID, "articles", id, store.ReleasePublish)
	at := time.Now().Add(time.Hour)
	if _, err := s.ScheduleRelease(ctx, releaser, rel.ID, at, 0); err != nil {
		t.Fatal(err)
	}
	// Published outside the release meanwhile: a conflict when it runs.
	mustPublish(t, ctx, s, "articles", id)
	res, err := s.PublishDue(ctx, at.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Failed) != 1 || res.Failed[0].Error == "" {
		t.Fatalf("due: %+v", res)
	}
	d, err := s.Release(ctx, releaser, rel.ID)
	if err != nil {
		t.Fatal(err)
	}
	if d.Status != store.ReleaseOpen || d.Error == "" || d.PublishAt != nil {
		t.Fatalf("failed release: %+v", d.Release)
	}
}

func TestUnscheduleReopensRelease(t *testing.T) {
	ctx, s := setupReleases(t)
	a := mustCreate(t, ctx, s, "articles", map[string]any{"title": "X"})
	rel := mustRelease(t, ctx, s, "R")
	mustAdd(t, ctx, s, rel.ID, "articles", a["id"].(string), store.ReleasePublish)
	if _, err := s.ScheduleRelease(ctx, releaser, rel.ID, time.Now().Add(time.Hour), 0); err != nil {
		t.Fatal(err)
	}
	d, err := s.UnscheduleRelease(ctx, releaser, rel.ID)
	if err != nil || d.Status != store.ReleaseOpen {
		t.Fatalf("unschedule: %v %+v", err, d.Release)
	}
	due, err := store.OverdueSchedules(ctx, time.Now().Add(2*time.Hour))
	if err != nil || len(due) != 0 {
		t.Fatalf("schedules left: %v %+v", err, due)
	}
}

func TestDeleteReleaseKeepsWhatItPublished(t *testing.T) {
	ctx, s := setupReleases(t)
	a := mustCreate(t, ctx, s, "articles", map[string]any{"title": "Stay"})
	rel := mustRelease(t, ctx, s, "R")
	mustAdd(t, ctx, s, rel.ID, "articles", a["id"].(string), store.ReleasePublish)
	if _, err := s.PublishRelease(ctx, releaser, rel.ID, 0); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteRelease(ctx, editor, rel.ID); !refused(err) {
		t.Fatalf("an editor deleted a release: %v", err)
	}
	if err := s.DeleteRelease(ctx, releaser, rel.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Release(ctx, releaser, rel.ID); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("deleted release: %v", err)
	}
	if publishedTitle(t, ctx, s, a["id"].(string)) != "Stay" {
		t.Fatal("deleting the release unpublished its record")
	}
	history, err := version.List(ctx, store.ReleaseTable, rel.ID)
	if err != nil || len(history) < 4 {
		t.Fatalf("history: %v %d", err, len(history))
	}
}

func TestReleaseHooksSeeTheRelease(t *testing.T) {
	var seen []string
	ctx, s := setupReleases(t, store.WithHooks("articles", store.Hooks{
		Name: "watch",
		BeforeCommit: func(ctx context.Context, e store.Event) error {
			if e.Op == version.Published {
				seen = append(seen, e.Release)
			}
			return nil
		},
	}))
	a := mustCreate(t, ctx, s, "articles", map[string]any{"title": "Hooked"})
	rel := mustRelease(t, ctx, s, "R")
	mustAdd(t, ctx, s, rel.ID, "articles", a["id"].(string), store.ReleasePublish)
	if _, err := s.PublishRelease(ctx, releaser, rel.ID, 0); err != nil {
		t.Fatal(err)
	}
	if len(seen) != 1 || seen[0] != rel.ID {
		t.Fatalf("hooks saw %v", seen)
	}
}

func TestPreviewThroughRelease(t *testing.T) {
	ctx, s := setupReleases(t)
	author := mustCreate(t, ctx, s, "authors", map[string]any{"name": "Ada"})
	a := mustCreate(t, ctx, s, "articles", map[string]any{"title": "Live", "author": author["id"]})
	mustPublish(t, ctx, s, "articles", a["id"].(string))
	b := mustCreate(t, ctx, s, "articles", map[string]any{"title": "Coming soon", "author": author["id"]})
	c := mustCreate(t, ctx, s, "articles", map[string]any{"title": "Going away"})
	mustPublish(t, ctx, s, "articles", c["id"].(string))
	update(t, ctx, s, "articles", a["id"].(string), map[string]any{"title": "Live, revised"})

	rel := mustRelease(t, ctx, s, "Preview me")
	mustAdd(t, ctx, s, rel.ID, "articles", a["id"].(string), store.ReleasePublish)
	mustAdd(t, ctx, s, rel.ID, "articles", b["id"].(string), store.ReleasePublish)
	mustAdd(t, ctx, s, rel.ID, "articles", c["id"].(string), store.ReleaseUnpublish)
	mustAdd(t, ctx, s, rel.ID, "authors", author["id"].(string), store.ReleasePublish)
	// A save after adding is not in the preview.
	update(t, ctx, s, "articles", b["id"].(string), map[string]any{"title": "Coming soon, edited"})

	page, err := s.List(ctx, releaser, "articles", store.ListOptions{Release: rel.ID, Sort: "title", Expand: []string{"author"}})
	if err != nil {
		t.Fatal(err)
	}
	var titles []any
	for _, r := range page.Items {
		titles = append(titles, r["title"])
	}
	if page.Total != 2 || len(titles) != 2 || titles[0] != "Coming soon" || titles[1] != "Live, revised" {
		t.Fatalf("preview list: %d %v", page.Total, titles)
	}
	if author, ok := page.Items[0]["author"].(store.Record); !ok || author["name"] != "Ada" {
		t.Fatalf("an author published only in the release does not expand: %v", page.Items[0]["author"])
	}
	filtered, err := s.List(ctx, releaser, "articles", store.ListOptions{Release: rel.ID,
		Filters: []store.Filter{{Path: "title", Op: "contains", Values: []string{"soon"}}}})
	if err != nil || filtered.Total != 1 {
		t.Fatalf("filter through the release: %v %+v", err, filtered)
	}
	one, err := s.Get(ctx, releaser, "articles", b["id"].(string), store.ReadOptions{Release: rel.ID})
	if err != nil || one["title"] != "Coming soon" {
		t.Fatalf("get through the release: %v %v", err, one)
	}
	if _, err := s.Get(ctx, releaser, "articles", c["id"].(string), store.ReadOptions{Release: rel.ID}); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("a record the release unpublishes is found: %v", err)
	}
	// The site without the release is unchanged.
	live, err := s.List(ctx, releaser, "articles", store.ListOptions{})
	if err != nil || live.Total != 2 {
		t.Fatalf("live list: %v %d", err, live.Total)
	}
	if _, err := s.List(ctx, editor, "articles", store.ListOptions{Release: rel.ID}); !refused(err) {
		t.Fatalf("a reader without @releases previewed a release: %v", err)
	}
}

// releaseRoles are setupReleases' roles, a Public role that reads
// articles, and an Auditor who previews releases with the articles' body
// hidden.
func releaseRoles(extra ...access.RoleDef) store.Option {
	public := access.PublicRole()
	public.Permissions = map[string][]access.Action{"articles": {access.Read}}
	roles := append(access.DefaultRoles(), public,
		access.RoleDef{Name: "releaser", Label: "Releaser", Permissions: map[string][]access.Action{
			access.AllCollections: {access.Read, access.Create, access.Update, access.Delete, access.Publish, access.Preview},
			access.Releases:       {access.Read, access.Create, access.Update, access.Delete},
		}},
		access.RoleDef{Name: "auditor", Label: "Auditor",
			Permissions: map[string][]access.Action{
				access.AllCollections: {access.Read, access.Preview},
				access.Releases:       {access.Read},
			},
			Fields: map[string]access.FieldRules{"articles": {"body": access.FieldHidden}},
		})
	return store.WithAuthorizer(access.NewPolicy(append(roles, extra...)...))
}

var auditor = access.Principal{Kind: access.User, ID: "u10", Name: "Ava", Role: "auditor"}

// A read through a release shows versions not yet published: a field the
// role hides stays hidden there, even when the site shows it on published
// copies (security review M4).
func TestReleaseReadKeepsHiddenFieldsOfDrafts(t *testing.T) {
	ctx, s := setupReleases(t, releaseRoles())
	draft := mustCreate(t, ctx, s, "articles", map[string]any{"title": "Embargoed", "body": "The secret plan"})
	id := draft["id"].(string)
	rel := mustRelease(t, ctx, s, "Launch")
	added := mustAdd(t, ctx, s, rel.ID, "articles", id, store.ReleasePublish)

	one, err := s.Get(ctx, auditor, "articles", id, store.ReadOptions{Release: rel.ID})
	if err != nil || one["title"] != "Embargoed" {
		t.Fatalf("get through the release: %v %v", err, one)
	}
	if _, has := one["body"]; has {
		t.Errorf("get through the release shows the hidden body: %v", one["body"])
	}
	page, err := s.List(ctx, auditor, "articles", store.ListOptions{Release: rel.ID})
	if err != nil || page.Total != 1 {
		t.Fatalf("list through the release: %v %+v", err, page)
	}
	if _, has := page.Items[0]["body"]; has {
		t.Errorf("list through the release shows the hidden body")
	}
	if _, err := s.List(ctx, auditor, "articles", store.ListOptions{Release: rel.ID,
		Filters: []store.Filter{{Path: "body", Op: "contains", Values: []string{"secret"}}}}); err == nil {
		t.Error("a filter on the hidden body through the release was answered")
	}
	// Once published, the site shows the body, so the role reads it too.
	if _, err := s.PublishRelease(ctx, releaser, rel.ID, added.Revision); err != nil {
		t.Fatal(err)
	}
	live, err := s.Get(ctx, auditor, "articles", id)
	if err != nil || live["body"] != "The secret plan" {
		t.Fatalf("published read: %v %v", err, live)
	}
}

// A role that reads only its own records sees only its own items in a
// release; the rest are counted as hidden (security review L1).
func TestReleaseDetailKeepsToOwnRecords(t *testing.T) {
	ctx, s := setupReleases(t, releaseRoles(access.RoleDef{Name: "own", Label: "Own", Permissions: map[string][]access.Action{
		"articles":      {access.Own(access.Read), access.Own(access.Update), access.Own(access.Preview)},
		access.Releases: {access.Read},
	}}))
	ida := access.Principal{Kind: access.User, ID: "01938a00-0000-7000-8000-0000000000aa", Name: "Ida", Role: "own"}
	others, err := s.Create(ctx, releaser, "articles", map[string]any{"title": "Rhea's secret launch"})
	if err != nil {
		t.Fatal(err)
	}
	mine, err := s.Create(ctx, releaser, "articles", map[string]any{"title": "Ida's piece"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Update(ctx, admin, "articles", mine["id"].(string), map[string]any{schema.OwnerKey: "user:" + ida.ID}); err != nil {
		t.Fatal(err)
	}
	rel := mustRelease(t, ctx, s, "Launch")
	mustAdd(t, ctx, s, rel.ID, "articles", others["id"].(string), store.ReleasePublish)
	mustAdd(t, ctx, s, rel.ID, "articles", mine["id"].(string), store.ReleasePublish)

	d, err := s.Release(ctx, ida, rel.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Items) != 1 || d.Items[0].RecordID != mine["id"] || d.Hidden != 1 {
		t.Fatalf("items %+v, hidden %d: want only Ida's, one hidden", d.Items, d.Hidden)
	}
	for _, pr := range append(d.Blockers, d.Warnings...) {
		if pr.Item == "articles/"+others["id"].(string) {
			t.Errorf("a problem names the hidden item: %+v", pr)
		}
	}
	if full, err := s.Release(ctx, releaser, rel.ID); err != nil || len(full.Items) != 2 || full.Hidden != 0 {
		t.Fatalf("the releaser's view: %v %+v", err, full)
	}
}

package store_test

import (
	"context"
	"testing"
	"time"

	"go.laravel.com/db"

	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/internal/version"
)

// These tests cover why a version was saved (ADR 0052).

// causeOf returns the cause of version n of a record.
func causeOf(t *testing.T, ctx context.Context, collection, id string, n int64) version.Cause {
	t.Helper()
	v, err := version.Get(ctx, collection, id, n)
	if err != nil {
		t.Fatalf("version %d of %s: %v", n, id, err)
	}
	return v.Cause
}

func TestPlainWritesHaveNoCause(t *testing.T) {
	ctx, s := setup(t)
	a, _ := s.Create(ctx, admin, "authors", map[string]any{"name": "Ada"})
	id := a["id"].(string)
	if _, err := s.Update(ctx, admin, "authors", id, map[string]any{"name": "Ada L."}); err != nil {
		t.Fatal(err)
	}
	for n := int64(1); n <= 2; n++ {
		if c := causeOf(t, ctx, "authors", id, n); !c.IsZero() {
			t.Fatalf("version %d has a cause: %+v", n, c)
		}
	}
	// A plain edit leaves the column NULL, which reads back as no cause.
	nulls, err := db.Table(version.Table).WhereEq("subject_id", id).WhereNull("cause").Count(ctx)
	if err != nil || nulls != 2 {
		t.Fatalf("NULL causes = %d, %v", nulls, err)
	}
}

func TestRestoreRecordsWhichVersion(t *testing.T) {
	var hooked []string
	var st *store.Store
	ctx, s := setupWith(t, nil, []store.Option{store.WithHooks("authors", store.Hooks{
		// A hook's own write joins the restore's changeset, not its cause.
		BeforeCommit: func(ctx context.Context, e store.Event) error {
			if e.RestoredFrom == 0 {
				return nil
			}
			tag, err := st.Create(ctx, admin, "authors", map[string]any{"name": "Restored " + e.ID[:8]})
			if err == nil {
				hooked = append(hooked, tag["id"].(string))
			}
			return err
		},
	})})
	st = s
	a, _ := s.Create(ctx, admin, "authors", map[string]any{"name": "Ada"})
	id := a["id"].(string)
	if _, err := s.Update(ctx, admin, "authors", id, map[string]any{"name": "Ada L."}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Restore(ctx, admin, "authors", id, 1); err != nil {
		t.Fatal(err)
	}
	if c := causeOf(t, ctx, "authors", id, 3); c != (version.Cause{RestoredFrom: 1}) {
		t.Fatalf("restore cause = %+v", c)
	}
	// A deleted record brought back is a create, restored from the version.
	if err := s.Delete(ctx, admin, "authors", id); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Restore(ctx, admin, "authors", id, 2); err != nil {
		t.Fatal(err)
	}
	v, err := version.Get(ctx, "authors", id, 5)
	if err != nil || v.Op != version.Created || v.Cause != (version.Cause{RestoredFrom: 2}) {
		t.Fatalf("recreate = %+v, %v", v, err)
	}
	if len(hooked) != 2 {
		t.Fatalf("hook wrote %d records", len(hooked))
	}
	for _, tag := range hooked {
		if c := causeOf(t, ctx, "authors", tag, 1); !c.IsZero() {
			t.Fatalf("a hook's write took the restore's cause: %+v", c)
		}
	}
}

func TestRestoreAndPublishCausesTheRestoreOnly(t *testing.T) {
	ctx, s := setupDrafts(t)
	a := mustCreate(t, ctx, s, "articles", map[string]any{"title": "One"})
	id := a["id"].(string)
	if _, err := s.Update(ctx, editor, "articles", id, map[string]any{"title": "Two"}); err != nil {
		t.Fatal(err)
	}
	// As the admin's "Restore and publish": one changeset, two writes.
	ctx = version.InChangeset(ctx)
	restored, err := s.RestoreVersion(ctx, admin, "articles", id, 1)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Publish(ctx, admin, "articles", id, store.PublishOptions{Expect: restored.Record["_version"].(int64)}); err != nil {
		t.Fatal(err)
	}
	if c := causeOf(t, ctx, "articles", id, 3); c != (version.Cause{RestoredFrom: 1}) {
		t.Fatalf("restore cause = %+v", c)
	}
	v, err := version.Get(ctx, "articles", id, 4)
	if err != nil || v.Op != version.Published || !v.Cause.IsZero() {
		t.Fatalf("publish = %+v, %v", v, err)
	}
}

func TestDuplicateRecordsTheOriginal(t *testing.T) {
	ctx, s := setup(t)
	a, _ := s.Create(ctx, admin, "authors", map[string]any{"name": "Ada"})
	id := a["id"].(string)
	copies, err := s.Duplicate(ctx, admin, "authors", id, store.DuplicateOptions{})
	if err != nil || len(copies) != 1 {
		t.Fatalf("duplicate = %v, %v", copies, err)
	}
	if c := causeOf(t, ctx, "authors", copies[0]["id"].(string), 1); c != (version.Cause{CopyOf: id}) {
		t.Fatalf("copy cause = %+v", c)
	}
	// History says it, and names the original while it exists.
	history, err := s.History(ctx, admin, "authors", copies[0]["id"].(string))
	if err != nil || history[0].Cause.CopyOf != id {
		t.Fatalf("history = %+v, %v", history, err)
	}
	titles, err := s.CauseTitles(ctx, admin, "authors", history)
	if err != nil || titles.Originals[id] != "Ada" {
		t.Fatalf("titles = %+v, %v", titles, err)
	}
	if err := s.Delete(ctx, admin, "authors", id); err != nil {
		t.Fatal(err)
	}
	if titles, err := s.CauseTitles(ctx, admin, "authors", history); err != nil || len(titles.Originals) != 0 {
		t.Fatalf("a deleted original is still named: %+v, %v", titles, err)
	}
}

func TestLocalizedDuplicateRecordsTheOriginal(t *testing.T) {
	ctx, s := setupLocales(t, nil)
	p, err := s.Create(ctx, editor, "pages", map[string]any{"title": "About"})
	if err != nil {
		t.Fatal(err)
	}
	id := p["id"].(string)
	mustUpdateIn(t, ctx, s, "pages", id, "de", map[string]any{"title": "Über uns"})
	copies, err := s.Duplicate(ctx, editor, "pages", id, store.DuplicateOptions{})
	if err != nil || len(copies) != 1 {
		t.Fatalf("duplicate = %v, %v", copies, err)
	}
	if c := causeOf(t, ctx, "pages", copies[0]["id"].(string), 1); c != (version.Cause{CopyOf: id}) {
		t.Fatalf("localized copy cause = %+v", c)
	}
	// Restoring a localized record goes through the localized update.
	if _, err := s.Restore(ctx, editor, "pages", id, 1); err != nil {
		t.Fatal(err)
	}
	if c := causeOf(t, ctx, "pages", id, 3); c != (version.Cause{RestoredFrom: 1}) {
		t.Fatalf("localized restore cause = %+v", c)
	}
}

func TestReleaseWritesRecordTheRelease(t *testing.T) {
	ctx, s := setupReleases(t)
	fresh := mustCreate(t, ctx, s, "articles", map[string]any{"title": "Brand new"})
	freshID := fresh["id"].(string)
	gone := mustCreate(t, ctx, s, "articles", map[string]any{"title": "Retired"})
	goneID := gone["id"].(string)
	mustPublish(t, ctx, s, "articles", goneID) // v2

	rel := mustRelease(t, ctx, s, "Spring launch")
	mustAdd(t, ctx, s, rel.ID, "articles", freshID, store.ReleasePublish)
	mustAdd(t, ctx, s, rel.ID, "articles", goneID, store.ReleaseUnpublish)
	d, err := s.PublishRelease(ctx, releaser, rel.ID, 0)
	if err != nil {
		t.Fatal(err)
	}
	if c := causeOf(t, ctx, "articles", freshID, 2); c != (version.Cause{Release: rel.ID}) {
		t.Fatalf("release publish cause = %+v", c)
	}
	if c := causeOf(t, ctx, "articles", goneID, 3); c != (version.Cause{Release: rel.ID}) {
		t.Fatalf("release unpublish cause = %+v", c)
	}
	// The release's own versions are described by their status.
	own, err := version.List(ctx, store.ReleaseTable, rel.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range own {
		if !v.Cause.IsZero() {
			t.Fatalf("the release's own version %d has a cause: %+v", v.Number, v.Cause)
		}
	}

	if _, err := s.RevertRelease(ctx, releaser, rel.ID, d.Revision, nil); err != nil {
		t.Fatal(err)
	}
	reverted := version.Cause{Release: rel.ID, Reverted: true}
	if c := causeOf(t, ctx, "articles", freshID, 3); c != reverted {
		t.Fatalf("revert unpublish cause = %+v", c)
	}
	if c := causeOf(t, ctx, "articles", goneID, 4); c != reverted {
		t.Fatalf("revert publish cause = %+v", c)
	}

	// Activity carries the cause, with the release's title now.
	page, err := s.Log(ctx, admin, store.LogQuery{Subject: "articles", SubjectID: freshID})
	if err != nil {
		t.Fatal(err)
	}
	var found int
	for _, e := range page.Data {
		if e.Cause != nil && e.Cause.Release == rel.ID {
			found++
			if e.Data["release_title"] != "Spring launch" {
				t.Fatalf("release title = %v", e.Data["release_title"])
			}
		}
	}
	if found != 2 {
		t.Fatalf("entries with the release = %d in %+v", found, page.Data)
	}
}

func TestReleaseStatusChangesInActivity(t *testing.T) {
	ctx, s := setupReleases(t)
	a := mustCreate(t, ctx, s, "articles", map[string]any{"title": "A"})
	rel := mustRelease(t, ctx, s, "Spring")
	d := mustAdd(t, ctx, s, rel.ID, "articles", a["id"].(string), store.ReleasePublish)
	d, err := s.ScheduleRelease(ctx, releaser, rel.ID, time.Now().Add(time.Hour), d.Revision)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.UnscheduleRelease(ctx, releaser, rel.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpdateRelease(ctx, releaser, rel.ID, store.ReleaseInput{Title: "Spring launch"}); err != nil {
		t.Fatal(err)
	}
	page, err := s.Log(ctx, admin, store.LogQuery{Subject: store.ReleaseTable})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, e := range page.Data {
		if e.Event == "release.updated" {
			prev, _ := e.Data["previous_status"].(string)
			got = append(got, prev+">"+e.Data["status"].(string))
		}
	}
	// Newest first: the rename keeps the status, so it has no previous one.
	want := []string{">open", "scheduled>open", "open>scheduled"}
	if len(got) < 3 || got[0] != want[0] || got[1] != want[1] || got[2] != want[2] {
		t.Fatalf("release updates = %v, want %v first", got, want)
	}
}

func TestScheduleEntriesNameTheRecord(t *testing.T) {
	ctx, s := setupReleases(t)
	a := mustCreate(t, ctx, s, "articles", map[string]any{"title": "Launch"})
	at := time.Now().Add(time.Hour)
	if _, err := s.SetSchedule(ctx, releaser, "articles", a["id"].(string), store.ScheduleInput{PublishAt: &at}); err != nil {
		t.Fatal(err)
	}
	page, err := s.Log(ctx, admin, store.LogQuery{Subject: store.ScheduleTable})
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Data) != 1 || page.Data[0].Title != "Launch" || page.Data[0].Data["publish"] == nil {
		t.Fatalf("schedule entries = %+v", page.Data)
	}
}

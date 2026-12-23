package store_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"go.laravel.com/db"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/internal/version"
)

// clock is a time the tests move by hand.
type clock struct{ now time.Time }

func (c *clock) Now(context.Context) time.Time { return c.now }

func setupSchedules(t *testing.T, options ...store.Option) (context.Context, *store.Store, *clock) {
	t.Helper()
	c := &clock{now: time.Date(2026, 12, 20, 9, 0, 0, 0, time.UTC)}
	ctx, s := setupDrafts(t, append([]store.Option{store.WithClock(c.Now)}, options...)...)
	return ctx, s, c
}

func at(c *clock, d time.Duration) *time.Time {
	t := c.now.Add(d)
	return &t
}

func TestSetScheduleChecksItsInput(t *testing.T) {
	ctx, s, c := setupSchedules(t)
	id := mustCreate(t, ctx, s, "articles", map[string]any{"body": "No title yet"})["id"].(string)

	_, err := s.SetSchedule(ctx, editor, "articles", id, store.ScheduleInput{})
	assertInvalid(t, err, "publish_at", "Give a time to publish (publish_at), to unpublish (unpublish_at), or both.")
	_, err = s.SetSchedule(ctx, editor, "articles", id, store.ScheduleInput{PublishAt: at(c, -time.Minute)})
	assertInvalid(t, err, "publish_at", "The time to publish must be in the future.")
	_, err = s.SetSchedule(ctx, editor, "articles", id, store.ScheduleInput{PublishAt: at(c, 2*time.Hour), UnpublishAt: at(c, time.Hour)})
	assertInvalid(t, err, "unpublish_at", "The time to unpublish must be after the time to publish.")
	// A record that could not be published now is refused at once.
	_, err = s.SetSchedule(ctx, editor, "articles", id, store.ScheduleInput{PublishAt: at(c, time.Hour)})
	assertInvalid(t, err, "title", "The title field is required.")

	var denied *store.DeniedError
	if _, err := s.SetSchedule(ctx, writer, "articles", id, store.ScheduleInput{UnpublishAt: at(c, time.Hour)}); !errors.As(err, &denied) {
		t.Fatalf("scheduling needs publish: %v", err)
	}
	if _, err := s.SetSchedule(ctx, editor, "tags", id, store.ScheduleInput{UnpublishAt: at(c, time.Hour)}); !errors.Is(err, store.ErrNoDrafts) {
		t.Fatalf("a collection without drafts: %v", err)
	}
	var conflict *store.ConflictError
	if _, err := s.Update(ctx, editor, "articles", id, map[string]any{"title": "Ready"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetSchedule(ctx, editor, "articles", id, store.ScheduleInput{PublishAt: at(c, time.Hour), Expect: 1}); !errors.As(err, &conflict) {
		t.Fatalf("scheduling a version older than the latest save: %v", err)
	}
}

func TestScheduledPublishPinsTheVersion(t *testing.T) {
	var events []store.Event
	ctx, s, c := setupSchedules(t, store.WithHooks("", store.Hooks{
		AfterWrite: func(_ context.Context, e store.Event) { events = append(events, e) },
	}))
	id := mustCreate(t, ctx, s, "articles", map[string]any{"title": "Christmas"})["id"].(string)
	list, err := s.SetSchedule(ctx, editor, "articles", id, store.ScheduleInput{PublishAt: at(c, time.Hour), Expect: 1})
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || list[0].Version != 1 || list[0].ActorName != "Grace" || !list[0].At.Equal(*at(c, time.Hour)) {
		t.Fatalf("schedules = %+v", list)
	}
	w := draft(t, ctx, s, "articles", id)
	summary, _ := w[store.ScheduleKey].(store.Record)
	if summary["publish_at"] != "2026-12-20T10:00:00Z" || summary["version"] != int64(1) {
		t.Fatalf("_schedule = %v", w[store.ScheduleKey])
	}

	// Later edits do not go live by surprise.
	if _, err := s.Update(ctx, editor, "articles", id, map[string]any{"title": "Christmas, edited"}); err != nil {
		t.Fatal(err)
	}
	if result, err := s.PublishDue(ctx, c.now); err != nil || len(result.Done)+len(result.Failed) != 0 {
		t.Fatalf("nothing is due yet: %+v, %v", result, err)
	}
	c.now = c.now.Add(2 * time.Hour) // A missed minute only delays it.
	result, err := s.PublishDue(ctx, c.now)
	if err != nil || len(result.Done) != 1 || len(result.Failed) != 0 {
		t.Fatalf("result = %+v, %v", result, err)
	}
	got, err := s.Get(ctx, viewer, "articles", id)
	if err != nil || got["title"] != "Christmas" {
		t.Fatalf("the pinned version is published: %v, %v", got, err)
	}
	if w := draft(t, ctx, s, "articles", id); w[store.StatusKey] != store.StatusChanged || w[store.ScheduleKey] != nil {
		t.Fatalf("working copy = %v", w)
	}
	history, _ := s.History(ctx, admin, "articles", id)
	if history[0].Op != version.Published || history[0].ActorKind != access.System || history[0].ActorName != "Schedule set by Grace" {
		t.Fatalf("history = %+v", history[0])
	}
	if last := events[len(events)-1]; last.Op != version.Published || last.Principal.Name != "Schedule set by Grace" {
		t.Fatalf("hooks ran with %+v", last)
	}
	// Each change to the schedule is in its own history.
	if n, _ := db.Table(version.Table).WhereEq("subject", store.ScheduleTable).WhereEq("subject_id", id).Count(ctx); n != 2 {
		t.Fatalf("schedule versions = %d, want set and carried out", n)
	}
	if again, err := s.PublishDue(ctx, c.now); err != nil || len(again.Done) != 0 {
		t.Fatalf("a schedule runs once: %+v, %v", again, err)
	}
}

func TestScheduledUnpublishAndCancel(t *testing.T) {
	ctx, s, c := setupSchedules(t)
	id := mustCreate(t, ctx, s, "articles", map[string]any{"title": "Offer", "_publish": true})["id"].(string)
	if _, err := s.SetSchedule(ctx, editor, "articles", id, store.ScheduleInput{UnpublishAt: at(c, time.Hour)}); err != nil {
		t.Fatal(err)
	}
	other := mustCreate(t, ctx, s, "articles", map[string]any{"title": "Other"})["id"].(string)
	if _, err := s.SetSchedule(ctx, editor, "articles", other, store.ScheduleInput{PublishAt: at(c, time.Hour)}); err != nil {
		t.Fatal(err)
	}
	if err := s.CancelSchedule(ctx, editor, "articles", other, store.SchedulePublish); err != nil {
		t.Fatal(err)
	}
	if list, _ := s.Schedules(ctx, editor, "articles", other); len(list) != 0 {
		t.Fatalf("cancelled schedule left: %+v", list)
	}

	c.now = c.now.Add(time.Hour)
	result, err := s.PublishDue(ctx, c.now)
	if err != nil || len(result.Done) != 1 || result.Done[0].Action != store.ScheduleUnpublish {
		t.Fatalf("result = %+v, %v", result, err)
	}
	if _, err := s.Get(ctx, viewer, "articles", id); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("unpublished on time: %v", err)
	}
	if _, err := s.Get(ctx, viewer, "articles", other); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("a cancelled publish must not run: %v", err)
	}
}

func TestAScheduleFailsWhenItsAuthorMayNoLongerPublish(t *testing.T) {
	demoted := false
	lookup := func(_ context.Context, kind access.PrincipalKind, id string) (access.Principal, error) {
		if demoted {
			return writer, nil
		}
		return editor, nil
	}
	ctx, s, c := setupSchedules(t, store.WithPrincipals(lookup))
	id := mustCreate(t, ctx, s, "articles", map[string]any{"title": "Launch"})["id"].(string)
	if _, err := s.SetSchedule(ctx, editor, "articles", id, store.ScheduleInput{PublishAt: at(c, time.Hour)}); err != nil {
		t.Fatal(err)
	}
	demoted = true
	c.now = c.now.Add(time.Hour)
	result, err := s.PublishDue(ctx, c.now)
	if err != nil || len(result.Failed) != 1 || result.Failed[0].Error != "Grace may no longer publish. The Writer role may not publish articles." {
		t.Fatalf("result = %+v, %v", result, err)
	}
	if _, err := s.Get(ctx, viewer, "articles", id); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("a failed schedule must not publish: %v", err)
	}
	w := draft(t, ctx, s, "articles", id)
	if summary, _ := w[store.ScheduleKey].(store.Record); summary["error"] != result.Failed[0].Error {
		t.Fatalf("the admin shows why: %v", w[store.ScheduleKey])
	}
	// It is not tried again until it is set again.
	demoted = false
	if again, _ := s.PublishDue(ctx, c.now.Add(time.Minute)); len(again.Done)+len(again.Failed) != 0 {
		t.Fatalf("a failed schedule ran again: %+v", again)
	}
	if _, err := s.SetSchedule(ctx, editor, "articles", id, store.ScheduleInput{PublishAt: at(c, time.Minute)}); err != nil {
		t.Fatal(err)
	}
	c.now = c.now.Add(time.Minute)
	if again, _ := s.PublishDue(ctx, c.now); len(again.Done) != 1 {
		t.Fatalf("set again, it runs: %+v", again)
	}
}

func TestAScheduleFailsWhenTheRecordCannotBePublished(t *testing.T) {
	ctx, s, c := setupSchedules(t)
	a := mustCreate(t, ctx, s, "articles", map[string]any{"title": "Mine"})["id"].(string)
	if _, err := s.SetSchedule(ctx, editor, "articles", a, store.ScheduleInput{PublishAt: at(c, time.Hour)}); err != nil {
		t.Fatal(err)
	}
	// The working copy moves to another slug, and another record takes
	// the pinned version's slug and goes live first.
	if _, err := s.Update(ctx, editor, "articles", a, map[string]any{"slug": "renamed"}); err != nil {
		t.Fatal(err)
	}
	mustCreate(t, ctx, s, "articles", map[string]any{"title": "Mine", "_publish": true})

	c.now = c.now.Add(time.Hour)
	result, err := s.PublishDue(ctx, c.now)
	if err != nil || len(result.Failed) != 1 || result.Failed[0].Error != "The article cannot be published: The slug has already been taken." {
		t.Fatalf("result = %+v, %v", result, err)
	}
	if _, err := s.Get(ctx, viewer, "articles", a); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("a failed schedule must not publish: %v", err)
	}
}

func TestANewerPublishWinsOverAnOlderSchedule(t *testing.T) {
	ctx, s, c := setupSchedules(t)
	id := mustCreate(t, ctx, s, "articles", map[string]any{"title": "One"})["id"].(string)
	if _, err := s.SetSchedule(ctx, editor, "articles", id, store.ScheduleInput{PublishAt: at(c, time.Hour)}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Update(ctx, editor, "articles", id, map[string]any{"title": "Two", "_publish": true}); err != nil {
		t.Fatal(err)
	}
	c.now = c.now.Add(time.Hour)
	if result, err := s.PublishDue(ctx, c.now); err != nil || len(result.Done) != 1 {
		t.Fatalf("result = %+v, %v", result, err)
	}
	if got, _ := s.Get(ctx, viewer, "articles", id); got["title"] != "Two" {
		t.Fatalf("an older schedule must not take back a newer publish: %v", got)
	}
}

func TestDeletingARecordCancelsItsSchedules(t *testing.T) {
	ctx, s, c := setupSchedules(t)
	id := mustCreate(t, ctx, s, "articles", map[string]any{"title": "Gone"})["id"].(string)
	if _, err := s.SetSchedule(ctx, editor, "articles", id, store.ScheduleInput{PublishAt: at(c, time.Hour)}); err != nil {
		t.Fatal(err)
	}
	if err := s.Delete(ctx, editor, "articles", id); err != nil {
		t.Fatal(err)
	}
	if n, _ := db.Table(store.ScheduleTable).Count(ctx); n != 0 {
		t.Fatalf("%d schedules left", n)
	}
}

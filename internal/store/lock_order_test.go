package store_test

import (
	"context"
	"errors"
	"os"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"go.laravel.com/db"

	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/internal/version"
)

// The order writes lock in on PostgreSQL (docs/hooks.md, "Locks"): a
// record's working row before its schedules, a release before its items'
// rows, several records by collection, then ID. Each test fixes an
// interleaving with no sleeps: one write stops in a BeforeWrite hook,
// holding what it has locked; the other starts, and the test goes on once
// pg_locks shows it waiting; then the first goes on. Out of order, the two
// deadlock (PostgreSQL aborts one with SQLSTATE 40P01) or the second
// decides on what it read before it waited. SQLite runs one write at a
// time, so the tests are PostgreSQL's.

func postgresOnly(t *testing.T) {
	t.Helper()
	if os.Getenv("PANNIER_TEST_DATABASE_URL") == "" {
		t.Skip("PostgreSQL only: SQLite runs one write at a time")
	}
}

// pause stops the first article write of its ops whose title is marker in
// BeforeWrite, until let go. Each test defers let after its setup, so a
// test that fails lets the stopped write go before its database is
// dropped (deferred calls run before cleanups).
type pause struct {
	marker  string
	paused  atomic.Bool
	onLet   sync.Once
	in      chan struct{}
	release chan struct{}
}

func newPause(marker string) *pause {
	return &pause{marker: marker, in: make(chan struct{}), release: make(chan struct{})}
}

// let lets the stopped write go on.
func (p *pause) let() { p.onLet.Do(func() { close(p.release) }) }

func (p *pause) hook(ops ...version.Op) store.Option {
	return store.WithHooks("articles", store.Hooks{
		Ops: ops,
		BeforeWrite: func(_ context.Context, e *store.Event) error {
			title := e.Values["title"]
			if title == nil {
				title = e.Record["title"]
			}
			// Only the first: a second write that reaches here (it read
			// the record without waiting) goes on, and the test sees it.
			if title == p.marker && p.paused.CompareAndSwap(false, true) {
				close(p.in)
				<-p.release
			}
			return nil
		},
	})
}

// waitForLock returns once a transaction waits for a lock, and fails the
// test if the second write ends first: it did not wait for the first.
func waitForLock(t *testing.T, ctx context.Context, second <-chan error) {
	t.Helper()
	tick := time.NewTicker(5 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case err := <-second:
			t.Fatalf("the second write ended without waiting for the first: %v", err)
		case <-tick.C:
			n, err := db.SelectOne[int64](ctx, "SELECT count(*) FROM pg_locks WHERE NOT granted")
			if err != nil {
				t.Fatal(err)
			}
			if n > 0 {
				return
			}
		}
	}
}

// A delete holds the record's row and then removes its schedules; a
// scheduled publish due meanwhile waits for the row before it claims the
// schedule, so neither waits for the other in a cycle, and the schedule
// goes with the record.
func TestDeleteAndDueScheduleLockInOneOrder(t *testing.T) {
	postgresOnly(t)
	p := newPause("Going")
	ctx, s, c := setupSchedules(t, p.hook(version.Deleted))
	defer p.let()
	id := mustCreate(t, ctx, s, "articles", map[string]any{"title": "Going"})["id"].(string)
	if _, err := s.SetSchedule(ctx, editor, "articles", id, store.ScheduleInput{PublishAt: at(c, time.Hour)}); err != nil {
		t.Fatal(err)
	}
	due := c.now.Add(2 * time.Hour)

	deleted, ran := make(chan error, 1), make(chan error, 1)
	go func() { deleted <- s.Delete(ctx, editor, "articles", id) }()
	<-p.in
	go func() {
		_, err := s.PublishDue(ctx, due)
		ran <- err
	}()
	waitForLock(t, ctx, ran)
	p.let()
	if err := <-deleted; err != nil {
		t.Errorf("the delete: %v", err)
	}
	if err := <-ran; err != nil {
		t.Errorf("the scheduled publish: %v", err)
	}
	if _, err := s.Get(ctx, editor, "articles", id, store.ReadOptions{Draft: true}); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("the record after the delete: %v", err)
	}
	if left, err := store.OverdueSchedules(ctx, due); err != nil || len(left) != 0 {
		t.Errorf("schedules left: %+v, %v", left, err)
	}
}

// A scheduled publish of version 1, due while a publish of version 2 is
// under way, waits for it and then keeps it: the check "a newer version
// was published since" is made once the record is locked.
func TestDueScheduleKeepsAPublishThatCommittedWhileItWaited(t *testing.T) {
	postgresOnly(t)
	p := newPause("Newer")
	ctx, s, c := setupSchedules(t, p.hook(version.Published))
	defer p.let()
	id := mustCreate(t, ctx, s, "articles", map[string]any{"title": "Older"})["id"].(string)
	if _, err := s.SetSchedule(ctx, editor, "articles", id, store.ScheduleInput{PublishAt: at(c, time.Hour)}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Update(ctx, editor, "articles", id, map[string]any{"title": "Newer"}); err != nil {
		t.Fatal(err)
	}
	due := c.now.Add(2 * time.Hour)

	published, ran := make(chan error, 1), make(chan error, 1)
	go func() {
		_, err := s.Publish(ctx, editor, "articles", id, store.PublishOptions{})
		published <- err
	}()
	<-p.in
	var result store.DueResult
	go func() {
		var err error
		result, err = s.PublishDue(ctx, due)
		ran <- err
	}()
	waitForLock(t, ctx, ran)
	p.let()
	if err := <-published; err != nil {
		t.Fatalf("the publish: %v", err)
	}
	if err := <-ran; err != nil || len(result.Done) != 1 {
		t.Fatalf("the scheduled publish: %+v, %v", result, err)
	}
	got, err := s.Get(ctx, viewer, "articles", id)
	if err != nil || got["title"] != "Newer" {
		t.Fatalf("published: %v, %v; want the newer publish kept", got["title"], err)
	}
}

// A release whose item's record is being published waits for it, then
// finds the item in conflict (published since it was added), instead of
// publishing its older pinned version over the newer publish.
func TestReleaseSeesAPublishThatCommittedWhileItWaited(t *testing.T) {
	postgresOnly(t)
	p := newPause("Newer")
	ctx, s := setupReleases(t, p.hook(version.Published))
	defer p.let()
	id := mustCreate(t, ctx, s, "articles", map[string]any{"title": "Older"})["id"].(string)
	rel := mustRelease(t, ctx, s, "Spring")
	d := mustAdd(t, ctx, s, rel.ID, "articles", id, store.ReleasePublish)
	if _, err := s.Update(ctx, editor, "articles", id, map[string]any{"title": "Newer"}); err != nil {
		t.Fatal(err)
	}

	published, released := make(chan error, 1), make(chan error, 1)
	go func() {
		_, err := s.Publish(ctx, editor, "articles", id, store.PublishOptions{})
		published <- err
	}()
	<-p.in
	go func() {
		_, err := s.PublishRelease(ctx, releaser, rel.ID, d.Revision)
		released <- err
	}()
	waitForLock(t, ctx, released)
	p.let()
	if err := <-published; err != nil {
		t.Fatalf("the publish: %v", err)
	}
	var blocked *store.ReleaseBlockedError
	if err := <-released; !errors.As(err, &blocked) || len(blocked.Problems) != 1 || blocked.Problems[0].Code != "conflict" {
		t.Fatalf("the release: %v; want it blocked by the conflict", err)
	}
	got, err := s.Get(ctx, viewer, "articles", id)
	if err != nil || got["title"] != "Newer" {
		t.Fatalf("published: %v, %v; want the newer publish kept", got["title"], err)
	}
}

// Two PublishAll calls naming the same records in opposite orders lock
// them in one order, so the second waits for the first instead of holding
// a record the first needs.
func TestPublishAllLocksInOneOrder(t *testing.T) {
	postgresOnly(t)
	p := newPause("First")
	ctx, s := setupDrafts(t, p.hook(version.Published))
	defer p.let()
	a := mustCreate(t, ctx, s, "articles", map[string]any{"title": "First"})["id"].(string)
	b := mustCreate(t, ctx, s, "articles", map[string]any{"title": "Second"})["id"].(string)
	// The record that pauses comes first in the lock order, so the second
	// call, unsorted, would lock the other one and then wait for it.
	if slices.Compare([]byte(a), []byte(b)) > 0 {
		if _, err := s.Update(ctx, editor, "articles", a, map[string]any{"title": "Second"}); err != nil {
			t.Fatal(err)
		}
		if _, err := s.Update(ctx, editor, "articles", b, map[string]any{"title": "First"}); err != nil {
			t.Fatal(err)
		}
		a, b = b, a
	}
	item := func(id string) store.PublishItem { return store.PublishItem{Collection: "articles", ID: id} }

	first, second := make(chan error, 1), make(chan error, 1)
	go func() {
		_, err := s.PublishAll(ctx, editor, []store.PublishItem{item(a), item(b)})
		first <- err
	}()
	<-p.in
	go func() {
		_, err := s.PublishAll(ctx, editor, []store.PublishItem{item(b), item(a)})
		second <- err
	}()
	waitForLock(t, ctx, second)
	p.let()
	if err := <-first; err != nil {
		t.Errorf("the first PublishAll: %v", err)
	}
	if err := <-second; err != nil {
		t.Errorf("the second PublishAll: %v", err)
	}
}

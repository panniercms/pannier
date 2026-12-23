package store_test

import (
	"context"
	"os"
	"testing"
	"time"

	"go.laravel.com/db"

	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/internal/version"
	"github.com/panniercms/pannier/schema"
)

// Two edits of one record at once on PostgreSQL: the second waits for the
// first to commit and works out its change from what the first wrote, so a
// BeforeWrite hook that counts from e.Previous counts 2, then 3, and the
// record's version is the history's. The interleaving is fixed, with no
// sleeps: edit A stops in its hook, having read the record; edit B starts,
// and the test goes on once B either reaches its hook too (it read the
// record A has not committed yet: the lost update) or waits on a lock in
// pg_locks; then A goes on. SQLite runs one write at a time, so the test
// is PostgreSQL's.
func TestConcurrentEditsReadTheRecordInTurn(t *testing.T) {
	if os.Getenv("PANNIER_TEST_DATABASE_URL") == "" {
		t.Skip("PostgreSQL only: SQLite runs one write at a time")
	}
	aIn, bIn, release := make(chan struct{}), make(chan struct{}, 1), make(chan struct{})
	counter := store.WithHooks("counters", store.Hooks{
		Ops: []version.Op{version.Updated},
		BeforeWrite: func(ctx context.Context, e *store.Event) error {
			n, _ := e.Previous["revision"].(int64)
			e.Values["revision"] = n + 1
			switch e.Values["name"] {
			case "A":
				close(aIn)
				<-release
			case "B":
				bIn <- struct{}{}
			}
			return nil
		},
	})
	ctx, s := setupWith(t, []*schema.Collection{{
		Name: "counters", Kind: schema.Data,
		Fields: []*schema.Field{schema.Text("name"), schema.Integer("revision")},
	}}, []store.Option{counter})
	r, err := s.Create(ctx, admin, "counters", map[string]any{"name": "first", "revision": 1})
	if err != nil {
		t.Fatal(err)
	}
	id := r["id"].(string)

	errs := make(chan error, 2)
	go func() {
		_, err := s.Update(ctx, admin, "counters", id, map[string]any{"name": "A"})
		errs <- err
	}()
	<-aIn
	go func() {
		_, err := s.Update(ctx, admin, "counters", id, map[string]any{"name": "B"})
		errs <- err
	}()
	waiting := func() bool {
		n, err := db.SelectOne[int64](ctx, "SELECT count(*) FROM pg_locks WHERE NOT granted")
		if err != nil {
			t.Error(err)
			return true
		}
		return n > 0
	}
	tick := time.NewTicker(5 * time.Millisecond)
	defer tick.Stop()
wait:
	for {
		select {
		case <-bIn:
			break wait // B read the record A is still changing
		case <-tick.C:
			if waiting() {
				break wait // B waits for A's lock
			}
		}
	}
	close(release)
	for range 2 {
		if err := <-errs; err != nil {
			t.Fatal(err)
		}
	}
	got, err := s.Get(ctx, admin, "counters", id)
	if err != nil {
		t.Fatal(err)
	}
	if got["name"] != "B" || got["revision"] != int64(3) || got["_version"] != int64(3) {
		t.Fatalf("after two edits in turn: name %v, revision %v, version %v; want B, 3, 3", got["name"], got["revision"], got["_version"])
	}
	history, err := s.History(ctx, admin, "counters", id)
	if err != nil || len(history) != 3 || history[0].Number != 3 {
		t.Fatalf("history: %d versions, %v", len(history), err)
	}
}

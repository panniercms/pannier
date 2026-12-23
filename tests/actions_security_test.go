package tests

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"go.laravel.com/db"

	"github.com/panniercms/pannier"
	"github.com/panniercms/pannier/internal/audit"
	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/schema"
)

// visits are what the two actions below run on: a check-in whose When
// needs the visit confirmed, and one that fails with an error whose text
// must stay out of the audit log.
var visits = &schema.Collection{
	Name: "visits", Singular: "Visit", Kind: schema.Data, TitleField: "guest",
	Fields: []*schema.Field{
		schema.Text("guest", schema.Required),
		schema.Select("status", []string{"confirmed", "checked_in"}, schema.Default("confirmed"), schema.Required),
	},
}

func visitsApp(runs *atomic.Int32) func(*pannier.Config) {
	return func(cfg *pannier.Config) {
		cfg.Collections = append(cfg.Collections, visits)
		cfg.Actions = []pannier.Action{
			{
				ID: "test.checkin", Collection: "visits", Label: "Check in",
				When: func(_ context.Context, _ *pannier.Content, rec store.Record) bool {
					return rec["status"] == "confirmed"
				},
				Run: func(ctx context.Context, c *pannier.Content, rec store.Record, _ pannier.ActionInput) (pannier.ActionResult, error) {
					runs.Add(1)
					time.Sleep(30 * time.Millisecond) // the other runs read meanwhile
					_, err := c.Collection("visits").Update(ctx, rec["id"].(string), map[string]any{"status": "checked_in"})
					return pannier.ActionResult{}, err
				},
			},
			{
				ID: "test.leak", Collection: "visits", Label: "Leak",
				Run: func(context.Context, *pannier.Content, store.Record, pannier.ActionInput) (pannier.ActionResult, error) {
					return pannier.ActionResult{}, errors.New(`pq: relation "secret_payments" does not exist at /srv/app/main.go`)
				},
			},
			{
				ID: "test.refuse", Collection: "visits", Label: "Refuse",
				Run: func(context.Context, *pannier.Content, store.Record, pannier.ActionInput) (pannier.ActionResult, error) {
					return pannier.ActionResult{}, store.Conflict("The room is not ready yet.")
				},
			},
		}
	}
}

// Runs of an action at the same moment: the record is locked before When
// reads it, so a later run sees the first's write and exactly one Run
// executes. The test client shares one transaction, which puts the runs in
// a row by itself here; store's TestLockRecordPutsDecisionsInARow shows the
// lock holding on PostgreSQL's separate connections.
func TestAnActionsWhenHoldsUnderConcurrentRuns(t *testing.T) {
	var runs atomic.Int32
	client, g := newApp(t, visitsApp(&runs), nil)
	ctx := client.Context()
	rec, err := g.System("Test").Collection("visits").Create(ctx, map[string]any{"guest": "Ada"})
	if err != nil {
		t.Fatal(err)
	}
	id := rec["id"].(string)
	const n = 4
	errs := make([]error, n)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := range n {
		wg.Go(func() {
			<-start
			_, errs[i] = g.RunAction(db.Concurrent(ctx), g.System(fmt.Sprintf("Desk %d", i)).Principal(), "visits", id, "test.checkin", nil)
		})
	}
	close(start)
	wg.Wait()
	ok := 0
	for _, err := range errs {
		var conflict *store.ConflictError
		switch {
		case err == nil:
			ok++
		case !errors.As(err, &conflict):
			t.Errorf("a run: %v", err)
		}
	}
	if ok != 1 || runs.Load() != 1 {
		t.Fatalf("%d runs succeeded and Run ran %d times, want 1 and 1", ok, runs.Load())
	}
}

// A run that fails records "server error" in the audit log, not the
// error's text; a refusal keeps its message.
func TestAnActionsErrorStaysOutOfTheAuditLog(t *testing.T) {
	var runs atomic.Int32
	client, g := newApp(t, visitsApp(&runs), nil)
	ctx := client.Context()
	rec, err := g.System("Test").Collection("visits").Create(ctx, map[string]any{"guest": "Ada"})
	if err != nil {
		t.Fatal(err)
	}
	id := rec["id"].(string)
	p := g.System("Nightly").Principal()
	if _, err := g.RunAction(ctx, p, "visits", id, "test.leak", nil); err == nil {
		t.Fatal("the run did not fail")
	}
	var conflict *store.ConflictError
	if _, err := g.RunAction(ctx, p, "visits", id, "test.refuse", nil); !errors.As(err, &conflict) {
		t.Fatalf("a refusal: %v", err)
	}
	events, err := audit.List(ctx, audit.Query{Events: []string{audit.ActionRun}})
	if err != nil {
		t.Fatal(err)
	}
	reasons := map[string]any{}
	for _, e := range events {
		reasons[fmt.Sprint(e.Data["action"])] = e.Data["reason"]
	}
	if got := fmt.Sprint(reasons["test.leak"]); got != "server error" || strings.Contains(got, "secret") {
		t.Errorf("the failed run recorded %q", got)
	}
	if got := reasons["test.refuse"]; got != "The room is not ready yet." {
		t.Errorf("the refusal recorded %q", got)
	}
}

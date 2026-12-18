package jobs

import (
	"fmt"
	"testing"
	"time"

	"go.laravel.com/workflow"
)

// A run that moved from one unfinished status to the next between the
// reads of each is listed once, with its newer status, and displaces no
// other run (rereview finding 11).
func TestNewestRunsListsAMovingRunOnce(t *testing.T) {
	start := time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC)
	var list []workflow.RunSummary
	for i := range Limit {
		list = append(list, workflow.RunSummary{ID: workflow.RunID(fmt.Sprintf("run-%02d", i)), Status: workflow.Pending,
			CreatedAt: start.Add(time.Duration(i) * time.Minute)})
	}
	// The newest pending run started running between the reads.
	moved := list[Limit-1]
	moved.Status = workflow.Running
	older := workflow.RunSummary{ID: "run-older", Status: workflow.Waiting, CreatedAt: start.Add(-time.Hour)}
	list = append(list, moved, older)

	got := newestRuns(list)
	if len(got) != Limit {
		t.Fatalf("%d runs, want %d", len(got), Limit)
	}
	seen := map[workflow.RunID]bool{}
	for _, r := range got {
		if seen[r.ID] {
			t.Fatalf("%s listed twice", r.ID)
		}
		seen[r.ID] = true
	}
	if got[0].ID != moved.ID || got[0].Status != workflow.Running {
		t.Fatalf("first %+v; want the moved run, running", got[0])
	}
	// Limit distinct runs: the newest pending ones and the moved one; the
	// oldest, waiting run is the one past the limit.
	if seen["run-older"] {
		t.Fatal("the duplicate displaced nothing: the oldest run is listed past the limit")
	}
}

// Cancel reads only the payload format it knows (rereview finding 9).
func TestHeadReadsOnlyTheKnownFormat(t *testing.T) {
	for payload, want := range map[string]bool{
		`{"version":1,"id":"a","job":"x","data":{}}`:                   true,
		`{"version":1,"id":"a","job":"x","data":{},"batch":"b"}`:       true,
		`{"version":2,"id":"a","job":"x","data":{}}`:                   false,
		`{"id":"a","job":"x","data":{}}`:                               false,
		`{"version":1,"id":"a","job":"x","data":{},"locks":{"k":"v"}}`: false,
		`{"version":1,"job":"x","data":{}}`:                            false,
		`not json`:                                                     false,
	} {
		if _, ok := head(payload); ok != want {
			t.Errorf("head(%s) = %v, want %v", payload, ok, want)
		}
	}
}

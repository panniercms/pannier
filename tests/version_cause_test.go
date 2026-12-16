package tests

import (
	"encoding/csv"
	"strings"
	"testing"

	"github.com/panniercms/pannier/internal/testkit"
)

// Versions say why they were saved (ADR 0052): the API's versions and
// activity log carry the cause when there is one, and only then.
func TestAPIVersionsAndActivityCarryTheCause(t *testing.T) {
	client := newClient(t)
	api := client.WithToken(testkit.Token(t, client, "ada@example.com", "admin"))
	original := api.PostJSON("/api/v1/authors", map[string]any{"name": "Ada"}).AssertCreated().JSON[map[string]any]()
	id := original["id"].(string)
	copies := api.PostJSON("/api/v1/authors/"+id+"/duplicate", nil).AssertCreated().JSON[map[string]any]()
	copyID := copies["data"].([]any)[0].(map[string]any)["id"].(string)

	versions := api.GetJSON("/api/v1/authors/"+copyID+"/versions").AssertOK().
		AssertJSONPath("data.0.cause.copy_of", id).JSON[map[string]any]()
	if keys := len(versions["data"].([]any)[0].(map[string]any)["cause"].(map[string]any)); keys != 1 {
		t.Fatalf("the cause has %d keys", keys)
	}
	plain := api.GetJSON("/api/v1/authors/" + id + "/versions").AssertOK().JSON[map[string]any]()
	if _, ok := plain["data"].([]any)[0].(map[string]any)["cause"]; ok {
		t.Fatal("a plain create has a cause")
	}

	// The activity log names the original while it exists.
	api.GetJSON("/api/v1/audit?subject=authors&subject_id="+copyID).AssertOK().
		AssertJSONPath("data.0.cause.copy_of", id).
		AssertJSONPath("data.0.data.original", "Ada")
	log := api.GetJSON("/api/v1/audit?subject=authors&subject_id=" + id).AssertOK().JSON[map[string]any]()
	if _, ok := log["data"].([]any)[0].(map[string]any)["cause"]; ok {
		t.Fatal("a plain entry has a cause")
	}

	// The CSV export has it as its last column.
	rows, err := csv.NewReader(strings.NewReader(api.Get("/api/v1/audit/export?format=csv&subject=authors").AssertOK().Body)).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	last := len(rows[0]) - 1
	if rows[0][last] != "cause" || !strings.Contains(rows[1][last], `"copy_of":"`+id+`"`) || rows[2][last] != "" {
		t.Fatalf("CSV: %q", rows)
	}
}

package audit

import (
	"testing"
)

// A long list is its length in the log line, and the event keeps it.
func TestLogDataShortensLongLists(t *testing.T) {
	steps := make([]map[string]any, 17)
	data := map[string]any{"steps": steps, "migrations": 3, "ids": []string{"a", "b"}, "none": nil}
	got := logData(data)
	if got["steps"] != "17 items" || got["migrations"] != 3 || len(got["ids"].([]string)) != 2 || got["none"] != nil {
		t.Errorf("logData = %v", got)
	}
	if len(data["steps"].([]map[string]any)) != 17 {
		t.Error("logData changed the event's data")
	}
}

package store

import (
	"testing"

	"github.com/panniercms/pannier/internal/audit"
)

// TestLogGroupsCoverEveryEvent fails when an event or a version's name is
// in none of the "What" filter's groups: any group chosen would hide it.
func TestLogGroupsCoverEveryEvent(t *testing.T) {
	var names []string
	names = append(names, audit.Events...)
	for _, vc := range versionClasses {
		for _, op := range vc.ops {
			names = append(names, eventName(vc.class, op))
		}
	}
	for _, name := range names {
		found := false
		for _, patterns := range LogGroups {
			if matchesAny(name, patterns) {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("%s is in none of LogGroups", name)
		}
	}
}

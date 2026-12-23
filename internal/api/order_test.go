package api

import (
	"encoding/json"
	"reflect"
	"testing"
	"time"

	"github.com/panniercms/pannier/internal/version"
)

// orderedVersion writes version.Version's keys by hand; this keeps it in
// step with the struct's own encoding.
func TestOrderedVersionHasTheSameContentAsVersion(t *testing.T) {
	for _, v := range []version.Version{
		{ID: "a", Subject: "pages", SubjectID: "b", Number: 2, Op: version.Updated, ActorName: "Ada", ActorID: "u1",
			ChangesetID: "c", Changed: []string{"title"}, Snapshot: map[string]any{"title": "<Hi>"}, CreatedAt: time.Unix(1, 0).UTC()},
		{ID: "a", Number: 1, Op: version.Created, CreatedAt: time.Unix(1, 0).UTC()},
	} {
		want, _ := json.Marshal(v)
		got, err := json.Marshal(orderedVersion{v: v})
		if err != nil {
			t.Fatal(err)
		}
		var a, b map[string]any
		_ = json.Unmarshal(want, &a)
		_ = json.Unmarshal(got, &b)
		if !reflect.DeepEqual(a, b) {
			t.Errorf("got %s, want %s", got, want)
		}
	}
}

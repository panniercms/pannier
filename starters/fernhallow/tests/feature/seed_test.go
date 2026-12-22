package feature_test

import (
	"testing"

	"go.laravel.com/db"

	"github.com/panniercms/pannier/starters/fernhallow/tests"
)

// The starter's seed is demo content, never a site's own (ADR 0055): its
// images keep the free licences pannier:seed checks, pannier:doctor warns
// about it in production, and History names it "Fernhallow starter content".
func TestTheSeedIsDemoContent(t *testing.T) {
	client := tests.Seeded(t)
	ctx := client.Context()
	demo, err := db.Table("pannier_versions").WhereEq("actor_name", "Fernhallow starter content").Count(ctx)
	if err != nil {
		t.Fatal(err)
	}
	own, err := db.Table("pannier_versions").WhereEq("actor_name", "Fernhallow content").Count(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if demo == 0 || own != 0 {
		t.Fatalf("versions by the starter's content: %d, by a site's own: %d; the seed must not be Own", demo, own)
	}
}

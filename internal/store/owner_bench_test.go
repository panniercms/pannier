package store_test

import (
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"
	"go.laravel.com/db"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/internal/testdb"
	"github.com/panniercms/pannier/internal/version"
	"github.com/panniercms/pannier/schema"
)

// BenchmarkOwnList measures ADR 0043's target for own records: a list
// with an own rule at most 2× slower than the unrestricted list, on 100k
// rows with 1k owners, sorted by -_updated_at; one prolific owner holds
// half of the rows, the worst case for the index. The default case also
// measures the usual -_created_at order. Run on SQLite or PostgreSQL:
//
//	go test ./store -run '^$' -bench OwnList -benchtime 200x
//	PANNIER_TEST_DATABASE_URL='postgres://…' go test ./store -run '^$' -bench OwnList -benchtime 200x
//
// Set PANNIER_BENCH_ROWS to change the number of rows.
func BenchmarkOwnList(b *testing.B) {
	rows, owners := 100_000, 1_000
	if n := benchRows(); n > 0 {
		rows = n
	}
	reg, err := schema.NewRegistry(&schema.Collection{Name: "posts", Singular: "Post", Fields: []*schema.Field{schema.Text("title", schema.Required)}})
	if err != nil {
		b.Fatal(err)
	}
	ctx := testdb.Open(b, version.Migration, version.CauseMigration, store.ScheduleMigration, store.ScheduleErrorTextMigration, store.MediaMigration, store.MediaLocalesMigration,
		store.ReferencesMigration, store.SchemaMigration, store.MediaFocalMigration, store.MediaFoldersMigration, store.PathsMigration, store.CommentMigration)
	plan, err := store.PlanMigration(ctx, reg)
	if err != nil {
		b.Fatal(err)
	}
	if err := plan.Apply(ctx, false); err != nil {
		b.Fatal(err)
	}
	ownerIDs := make([]string, owners)
	for i := range ownerIDs {
		ownerIDs[i] = uuid.Must(uuid.NewV7()).String()
	}
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	batch := make([]db.Values, 0, 1000)
	for i := range rows {
		at := start.Add(time.Duration(i) * time.Second)
		batch = append(batch, db.Values{
			"id": uuid.Must(uuid.NewV7()).String(), "version": 1, "created_at": at, "updated_at": at,
			"created_by": "system", "updated_by": "system", "_owner": "user:" + ownerOf(ownerIDs, i), "title": fmt.Sprint("Post ", i),
		})
		if len(batch) == cap(batch) || i == rows-1 {
			if err := db.Table("posts").Insert(ctx, batch...); err != nil {
				b.Fatal(err)
			}
			batch = batch[:0]
		}
	}
	if db.From(ctx).Dialect() == db.Postgres {
		if _, err := db.Exec(ctx, "analyze posts"); err != nil {
			b.Fatal(err)
		}
	}
	editor := access.Role("editor")
	reader := access.RoleDef{Name: "reader", Label: "Reader", Permissions: map[string][]access.Action{"posts": {access.Own(access.Read)}}}
	s := store.New(reg, store.WithAuthorizer(access.NewPolicy(append(access.DefaultRoles(), reader)...)))
	opts := store.ListOptions{Sort: "-_updated_at", Limit: 25}
	all := access.Principal{Kind: access.User, ID: ownerIDs[7], Name: "All", Role: editor}
	own := access.Principal{Kind: access.User, ID: ownerIDs[7], Name: "Own", Role: "reader"}
	heavy := access.Principal{Kind: access.User, ID: ownerIDs[0], Name: "Heavy", Role: "reader"}
	want := map[string]int{}
	for i := range rows {
		want[ownerOf(ownerIDs, i)]++
	}
	for _, bc := range []struct {
		name string
		p    access.Principal
		opts store.ListOptions
	}{
		{"default", all, store.ListOptions{Limit: 25}},
		{"all", all, opts},
		{"own", own, opts},
		{"all-page-40", all, store.ListOptions{Sort: "-_updated_at", Limit: 25, Offset: 1000}},
		{"own-page-2", own, store.ListOptions{Sort: "-_updated_at", Limit: 25, Offset: 25}},
		{"own-heavy", heavy, opts},
		{"own-heavy-page-40", heavy, store.ListOptions{Sort: "-_updated_at", Limit: 25, Offset: 1000}},
	} {
		b.Run(bc.name, func(b *testing.B) {
			for b.Loop() {
				page, err := s.List(ctx, bc.p, "posts", bc.opts)
				if err != nil || len(page.Items) == 0 {
					b.Fatalf("%v, %v", page.Total, err)
				}
				total := rows
				if bc.p.Role != editor {
					total = want[bc.p.ID]
				}
				if page.Total != total {
					b.Fatalf("total %d, want %d", page.Total, total)
				}
			}
		})
	}
}

func benchRows() int {
	var n int
	_, _ = fmt.Sscan(os.Getenv("PANNIER_BENCH_ROWS"), &n)
	return n
}

// ownerOf is who owns row i: the first owner every other row, the rest
// in turn.
func ownerOf(owners []string, i int) string {
	if i%2 == 0 {
		return owners[0]
	}
	return owners[1+(i/2)%(len(owners)-1)]
}

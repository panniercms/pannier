package store_test

import (
	"fmt"
	"testing"
	"time"

	"github.com/google/uuid"
	"go.laravel.com/db"

	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/internal/testdb"
	"github.com/panniercms/pannier/internal/version"
	"github.com/panniercms/pannier/schema"
)

// BenchmarkIndexedList compares lists sorted by an application field with
// and without schema.Indexed (ADR 0048), on 100k rows: the Journal
// sidebar's three latest articles by date, and a 25-row admin page. Both
// collections hold the same rows. Run on SQLite or PostgreSQL:
//
//	go test ./store -run '^$' -bench IndexedList -benchtime 200x
//	PANNIER_TEST_DATABASE_URL='postgres://…' go test ./store -run '^$' -bench IndexedList -benchtime 200x
//
// Set PANNIER_BENCH_ROWS to change the number of rows.
func BenchmarkIndexedList(b *testing.B) {
	rows := 100_000
	if n := benchRows(); n > 0 {
		rows = n
	}
	posts := func(name string, options ...schema.Option) *schema.Collection {
		return &schema.Collection{Name: name, Fields: []*schema.Field{
			schema.Text("title", schema.Required), schema.DateTime("date", options...),
		}}
	}
	reg, err := schema.NewRegistry(posts("plain"), posts("indexed", schema.Indexed))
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
	// Dates repeat every 1,000 rows, so pages cross ties on the ID.
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	batch := make([]db.Values, 0, 1000)
	for i := range rows {
		at := start.Add(time.Duration(i) * time.Second)
		batch = append(batch, db.Values{
			"id": uuid.Must(uuid.NewV7()).String(), "version": 1, "created_at": at, "updated_at": at,
			"created_by": "system", "updated_by": "system", "_owner": "user:system", "title": fmt.Sprint("Post ", i),
			"date": start.Add(time.Duration(i%(rows/1000+1)) * time.Hour),
		})
		if len(batch) == cap(batch) || i == rows-1 {
			for _, table := range []string{"plain", "indexed"} {
				if err := db.Table(table).Insert(ctx, batch...); err != nil {
					b.Fatal(err)
				}
			}
			batch = batch[:0]
		}
	}
	if db.From(ctx).Dialect() == db.Postgres {
		if _, err := db.Exec(ctx, "analyze plain; analyze indexed"); err != nil {
			b.Fatal(err)
		}
	}
	s := store.New(reg)
	for _, bc := range []struct {
		name string
		opts store.ListOptions
	}{
		{"sidebar", store.ListOptions{Sort: "-date", Limit: 3}},
		{"page", store.ListOptions{Sort: "-date", Limit: 25}},
		{"page-40", store.ListOptions{Sort: "-date", Limit: 25, Offset: 1000}},
	} {
		for _, table := range []string{"plain", "indexed"} {
			b.Run(bc.name+"/"+table, func(b *testing.B) {
				for b.Loop() {
					page, err := s.List(ctx, admin, table, bc.opts)
					if err != nil || len(page.Items) != bc.opts.Limit {
						b.Fatalf("%d items, %v", len(page.Items), err)
					}
				}
			})
		}
	}
}

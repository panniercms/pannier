package store_test

import (
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"go.laravel.com/db"
	lschema "go.laravel.com/schema"

	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/schema"
)

func TestListIndexesOnNewTables(t *testing.T) {
	// A conventional index name would exceed PostgreSQL's limit on both
	// copies and lose the part that tells them apart.
	long := strings.Repeat("p", 48)
	ctx, s := setup(t,
		&schema.Collection{Name: long, Drafts: true, Fields: []*schema.Field{schema.Text("title")}},
		&schema.Collection{Name: "posts", Fields: []*schema.Field{schema.Text("title")}},
		&schema.Collection{Name: "settings", Single: true, Fields: []*schema.Field{schema.Text("title")}},
	)
	for _, table := range []string{"posts", long, long + "__published", "settings"} {
		for _, column := range []string{"created_at", "updated_at"} {
			ok, err := lschema.HasIndex(ctx, table, column)
			if err != nil || ok != (table != "settings") {
				t.Errorf("index on %s.%s: %v, %v", table, column, ok, err)
			}
		}
	}
	if p, err := store.PlanMigration(ctx, s.Registry()); err != nil || !p.Empty() {
		t.Fatalf("plan after creating tables: %v\n%s", err, p)
	}
}

func TestListIndexUpgrade(t *testing.T) {
	ctx, s := setupTree(t, nil)
	ids := []string{
		page(t, ctx, s, "One", "", true),
		page(t, ctx, s, "Two", "", true),
		page(t, ctx, s, "Three", "", true),
	}
	page(t, ctx, s, "Draft", "", false)
	slices.Sort(ids)

	// Simulate older tables and a site with its own index. Equal times
	// put the id tie-breaker on a page boundary.
	at := time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC)
	for _, table := range []string{"pages", "pages__published"} {
		if err := lschema.Alter(ctx, table, func(b *lschema.Blueprint) {
			b.DropIndex("pannier_created_at_" + table)
			b.DropIndex("pannier_updated_at_" + table)
			if table == "pages" {
				b.Index("created_at", "id").Name("custom_order")
			}
		}); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Table(table).WhereIn("id", ids).Update(ctx, db.Values{"created_at": at, "updated_at": at}); err != nil {
			t.Fatal(err)
		}
	}
	read := func() []store.Page {
		t.Helper()
		var pages []store.Page
		for _, sort := range []string{"", "-_updated_at"} {
			for _, draft := range []bool{false, true} {
				// The draft is newer than the three tied records.
				total, want := 3, ids[1]
				if draft {
					total, want = 4, ids[0]
				}
				p, err := s.List(ctx, admin, "pages", store.ListOptions{Draft: draft, Sort: sort, Offset: 1, Limit: 1})
				if err != nil || len(p.Items) != 1 || p.Total != total || p.Items[0]["id"] != want {
					t.Fatalf("sort %q, draft %v: want %s of %d, got %+v, %v", sort, draft, want, total, p, err)
				}
				pages = append(pages, p)
			}
		}
		return pages
	}
	before := read()
	p, err := store.PlanMigration(ctx, s.Registry())
	if err != nil || len(p.Steps) != 3 || !slices.Equal(p.Collections.Changed, []string{"pages"}) {
		t.Fatalf("want only the three missing indexes: %v\n%s", err, p)
	}
	for _, step := range p.Steps {
		if step.Risk != store.Safe {
			t.Fatalf("unexpected risk: %s", p)
		}
	}
	if err := p.Apply(ctx, false); err != nil {
		t.Fatal(err)
	}
	if after := read(); !reflect.DeepEqual(before, after) {
		t.Fatalf("pages changed from %+v to %+v", before, after)
	}
	if p, err := store.PlanMigration(ctx, s.Registry()); err != nil || !p.Empty() {
		t.Fatalf("plan after upgrade: %v\n%s", err, p)
	}
}

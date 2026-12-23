package store_test

import (
	"context"
	"reflect"
	"slices"
	"strings"
	"testing"

	"go.laravel.com/db"
	lschema "go.laravel.com/schema"

	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/schema"
)

func checkFieldIndexes(t *testing.T, ctx context.Context, table string, want ...string) {
	t.Helper()
	indexes, err := lschema.Indexes(ctx, table)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, ix := range indexes {
		if strings.HasPrefix(ix.Name, "pannier_field_") {
			if ix.Unique || len(ix.Columns) != 2 || ix.Columns[1] != "id" || len(ix.Name) > 63 {
				t.Fatalf("unexpected index on %s: %+v", table, ix)
			}
			got = append(got, ix.Columns[0])
		}
	}
	slices.Sort(got)
	if !slices.Equal(got, want) {
		t.Fatalf("%s: got field indexes %v, want %v", table, got, want)
	}
}

func TestIndexedOnNewTables(t *testing.T) {
	long := strings.Repeat("x", 48)
	fields := []*schema.Field{
		schema.Text("title", schema.Unique, schema.Indexed),
		schema.DateTime("date", schema.Indexed),
		schema.Integer("order", schema.Indexed),
		schema.Select("category", []string{"a", "b"}, schema.Indexed),
		schema.Media("cover", schema.Indexed),
		schema.Relation("author", "authors", schema.Indexed),
	}
	ctx, s := setup(t, &schema.Collection{Name: long, Drafts: true, Fields: fields},
		&schema.Collection{Name: "authors", Fields: []*schema.Field{schema.Text("name")}})
	for _, table := range []string{long, long + "__published"} {
		checkFieldIndexes(t, ctx, table, "category", "date", "order")
	}
	if p, err := store.PlanMigration(ctx, s.Registry()); err != nil || !p.Empty() {
		t.Fatalf("after creation: %v\n%s", err, p)
	}
}

func TestIndexedUpgrade(t *testing.T) {
	posts := func(options ...schema.Option) *schema.Collection {
		return &schema.Collection{Name: "posts", Drafts: true, Fields: []*schema.Field{
			schema.Text("title"), schema.DateTime("date", options...),
		}}
	}
	ctx, s := setup(t, posts())
	for i, title := range []string{"First", "Second", "Draft"} {
		r := mustCreate(t, ctx, s, "posts", map[string]any{"title": title, "date": "2026-03-01T10:00:00Z"})
		if i < 2 {
			mustPublish(t, ctx, s, "posts", r["id"].(string))
		}
	}
	read := func() []store.Page {
		t.Helper()
		var pages []store.Page
		for _, draft := range []bool{false, true} {
			for _, sort := range []string{"date", "-date"} {
				p, err := s.List(ctx, admin, "posts", store.ListOptions{Sort: sort, Draft: draft, Limit: 1, Offset: 1})
				if err != nil || len(p.Items) != 1 {
					t.Fatalf("page %+v: %v", p, err)
				}
				pages = append(pages, p)
			}
		}
		return pages
	}
	before := read()
	for _, on := range []bool{true, false} {
		c := posts()
		var want []string
		if on {
			c = posts(schema.Indexed)
			want = []string{"date"}
		}
		p, reg := plan(t, ctx, c)
		if len(p.Steps) != 2 || !slices.Equal(p.Collections.Changed, []string{"posts"}) || p.Steps[0].Risk != store.Safe || p.Steps[1].Risk != store.Safe {
			t.Fatalf("index only: %s", p)
		}
		if err := p.Apply(ctx, false); err != nil {
			t.Fatal(err)
		}
		for _, table := range []string{"posts", "posts__published"} {
			checkFieldIndexes(t, ctx, table, want...)
		}
		s = store.New(reg)
		if got := read(); !reflect.DeepEqual(got, before) {
			t.Fatalf("pages changed: %v -> %v", before, got)
		}
		if again, err := store.PlanMigration(ctx, reg); err != nil || !again.Empty() {
			t.Fatalf("%v\n%s", err, again)
		}
	}
}

func TestIndexedKeepsApplicationIndexes(t *testing.T) {
	posts := func(options ...schema.Option) *schema.Collection {
		return &schema.Collection{Name: "posts", Fields: []*schema.Field{
			schema.Text("title"), schema.Integer("rank", options...), schema.Text("code", options...), schema.Integer("visits", options...),
		}}
	}
	ctx, _ := setup(t, posts())
	for _, sql := range []string{
		"create index app_rank on posts(rank desc, id asc)",
		"create index app_code on posts(code, id)",
		"create index app_visits on posts(visits desc, id asc) where visits > 0",
	} {
		if _, err := db.Exec(ctx, sql); err != nil {
			t.Fatal(err)
		}
	}
	p, _ := plan(t, ctx, posts(schema.Indexed))
	if len(p.Steps) != 2 {
		t.Fatalf("want two missing indexes: %s", p)
	}
	if err := p.Apply(ctx, false); err != nil {
		t.Fatal(err)
	}
	checkFieldIndexes(t, ctx, "posts", "code", "visits")
	p, _ = plan(t, ctx, posts())
	if err := p.Apply(ctx, false); err != nil {
		t.Fatal(err)
	}
	checkFieldIndexes(t, ctx, "posts")
	for _, name := range []string{"app_rank", "app_code", "app_visits"} {
		if ok, err := lschema.HasIndex(ctx, "posts", name); err != nil || !ok {
			t.Errorf("%s: %v, %v", name, ok, err)
		}
	}
}

func TestIndexedColumnChanges(t *testing.T) {
	posts := func(extra ...*schema.Field) *schema.Collection {
		return &schema.Collection{Name: "posts", Fields: append([]*schema.Field{schema.Text("title")}, extra...)}
	}
	ctx, s := setup(t, posts())
	mustCreate(t, ctx, s, "posts", map[string]any{"title": "Post"})
	for _, tc := range []struct {
		field *schema.Field
		want  string
	}{
		{schema.Text("rank", schema.Indexed), "rank"},
		{schema.Text("priority", schema.RenamedFrom("rank"), schema.Indexed), "priority"},
		{schema.Integer("priority", schema.Indexed), "priority"},
		{schema.Integer("priority", schema.Unique, schema.Indexed), ""},
		{schema.Integer("priority", schema.Indexed), "priority"},
	} {
		p, reg := plan(t, ctx, posts(tc.field))
		if err := p.Apply(ctx, false); err != nil {
			t.Fatalf("%v\n%s", err, p)
		}
		var want []string
		if tc.want != "" {
			want = []string{tc.want}
		}
		checkFieldIndexes(t, ctx, "posts", want...)
		if again, err := store.PlanMigration(ctx, reg); err != nil || !again.Empty() {
			t.Fatalf("%v\n%s", err, again)
		}
	}
	p, _ := plan(t, ctx, posts())
	if !p.Destructive() {
		t.Fatalf("drop must still require approval: %s", p)
	}
	if err := p.Apply(ctx, true); err != nil {
		t.Fatal(err)
	}
	checkFieldIndexes(t, ctx, "posts")
}

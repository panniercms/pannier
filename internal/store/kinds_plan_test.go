package store_test

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"go.laravel.com/db"

	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/schema"
)

// summaries lists a plan's steps as "[risk] summary" lines.
func summaries(p store.Plan) string {
	return strings.TrimSuffix(p.String(), "\n")
}

// forgetStatements closes the pool's idle connections. PostgreSQL refuses
// a statement a connection prepared before a column's type changed ("cached
// plan must not change result type"), once; a server restarts after
// pannier:migrate anyway, but a test reads on with the same pool. (SQLite's
// in-memory database lives as long as its connection, so it is kept.)
func forgetStatements(ctx context.Context) {
	if db.From(ctx).Dialect() != db.Postgres {
		return
	}
	pool := db.From(ctx).Pool()
	pool.SetMaxIdleConns(0)
	pool.SetMaxIdleConns(2)
}

// wantPlan fails unless p holds exactly the want lines, in any order.
func wantPlan(t *testing.T, p store.Plan, want ...string) {
	t.Helper()
	if got := summaries(p); !sameLines(got, want) {
		t.Fatalf("plan:\n%s\nwant (in any order):\n%s", got, strings.Join(want, "\n"))
	}
}

func notes(title, code, status, summary *schema.Field) []*schema.Collection {
	return []*schema.Collection{{Name: "notes", Fields: []*schema.Field{title, code, status, summary}}}
}

func TestPlanWidensFields(t *testing.T) {
	ctx, s := setup(t, notes(
		schema.Text("title", schema.Max(100)),
		schema.Slug("code", "title"),
		schema.Select("status", []string{"draft", "published"}),
		schema.Text("summary"),
	)...)
	note, err := s.Create(ctx, admin, "notes", map[string]any{"title": "Spring menu", "status": "draft", "summary": "Asparagus"})
	if err != nil {
		t.Fatal(err)
	}

	cs := notes(
		schema.Text("title", schema.Max(300)),
		schema.Text("code"),
		schema.Select("status", []string{"draft", "published", "archived"}),
		schema.LongText("summary"),
	)
	p, reg := plan(t, ctx, cs...)
	wantPlan(t, p,
		"[safe] Change notes.title from text (100 characters) to text (300 characters): every stored value stays valid",
		"[safe] Change notes.code from slug (255 characters) to text (255 characters): every stored value stays valid",
		"[safe] Change notes.summary from text (255 characters) to longtext: every stored value stays valid",
		"[safe] Record the shapes of notes.code, notes.status, notes.summary, notes.title, for the next plan to compare with",
	)
	if err := p.Apply(ctx, false); err != nil {
		t.Fatal(err)
	}
	if again, _ := plan(t, ctx, cs...); !again.Empty() {
		t.Fatalf("plan after applying:\n%s", again)
	}
	forgetStatements(ctx)

	s2 := store.New(reg)
	got, err := s2.Get(ctx, admin, "notes", note["id"].(string))
	if err != nil || got["title"] != "Spring menu" || got["code"] != "spring-menu" || got["summary"] != "Asparagus" {
		t.Fatalf("record = %v, %v", got, err)
	}
	// The columns hold more now: PostgreSQL would refuse 250 characters in
	// the old varchar(100).
	long := strings.Repeat("a", 250)
	if _, err := s2.Update(ctx, admin, "notes", note["id"].(string), map[string]any{"title": long, "summary": strings.Repeat("b", 1000), "status": "archived"}); err != nil {
		t.Fatal(err)
	}
}

func inventory(count, stock, price, day, at *schema.Field) []*schema.Collection {
	return []*schema.Collection{{Name: "items", Fields: []*schema.Field{schema.Text("name"), count, stock, price, day, at}}}
}

func TestPlanConvertsKindsAndCountsWhatItClears(t *testing.T) {
	ctx, s := setup(t, inventory(
		schema.Text("count"),
		schema.Integer("stock"),
		schema.Decimal("price", 2),
		schema.Date("day"),
		schema.DateTime("at"),
	)...)
	ids := map[string]string{}
	for _, values := range []map[string]any{
		{"name": "a", "count": "42", "stock": 5, "price": "20.00", "day": "2026-03-01", "at": "2026-03-01T00:00:00Z"},
		{"name": "b", "count": "007"},
		{"name": "c", "count": "many", "stock": 12345678901234567, "price": "19.95", "at": "2026-03-01T09:30:00Z"},
		{"name": "d", "count": "100"},
	} {
		r, err := s.Create(ctx, admin, "items", values)
		if err != nil {
			t.Fatal(err)
		}
		ids[values["name"].(string)] = r["id"].(string)
	}

	cs := inventory(
		schema.Integer("count"),
		schema.Decimal("stock", 2),
		schema.Integer("price"),
		schema.DateTime("day"),
		schema.Date("at"),
	)
	p, reg := plan(t, ctx, cs...)
	wantPlan(t, p,
		`[destructive] Change items.count from text (255 characters) to integer: 1 of 4 stored value(s) cannot be converted and are cleared (versions keep them), such as "many": The count field must be a whole number`,
		`[destructive] Change items.stock from integer to decimal (2 places): 1 of 2 stored value(s) cannot be converted and are cleared (versions keep them), such as "12345678901234567": The stock field must have at most 16 digits before the point`,
		`[destructive] Change items.price from decimal (2 places) to integer: 1 of 2 stored value(s) cannot be converted and are cleared (versions keep them), such as "19.95": it has digits after the point`,
		`[risky] Change items.day from date to datetime: all 1 stored value(s) convert`,
		`[destructive] Change items.at from datetime to date: 1 of 2 stored value(s) cannot be converted and are cleared (versions keep them), such as "2026-03-01T09:30:00Z": it has a time of day other than midnight UTC`,
		`[safe] Record the shapes of items.at, items.count, items.day, items.price, items.stock, for the next plan to compare with`,
	)
	if err := p.Apply(ctx, false); !errors.Is(err, store.ErrDestructive) {
		t.Fatalf("got %v, want the destructive plan refused", err)
	}
	if err := p.Apply(ctx, true); err != nil {
		t.Fatal(err)
	}
	if again, _ := plan(t, ctx, cs...); !again.Empty() {
		t.Fatalf("plan after applying:\n%s", again)
	}
	forgetStatements(ctx)

	s2 := store.New(reg)
	get := func(name string) store.Record {
		r, err := s2.Get(ctx, admin, "items", ids[name])
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	a, b, c := get("a"), get("b"), get("c")
	for _, check := range []struct {
		got, want any
	}{
		{a["count"], int64(42)}, {b["count"], int64(7)}, {c["count"], nil},
		{a["stock"], "5.00"}, {c["stock"], nil},
		{a["price"], int64(20)}, {c["price"], nil},
		{a["day"], "2026-03-01T00:00:00Z"},
		{a["at"], "2026-03-01"}, {c["at"], nil},
		{a["name"], "a"},
	} {
		if check.got != check.want {
			t.Errorf("got %#v, want %#v (a=%v b=%v c=%v)", check.got, check.want, a, b, c)
		}
	}

	// The column is a number now: it sorts 7, 42, 100, not as text.
	page, err := s2.List(ctx, admin, "items", store.ListOptions{Sort: "count", Filters: []store.Filter{{Path: "count", Op: "gt", Values: []string{"0"}}}})
	if err != nil {
		t.Fatal(err)
	}
	var order []string
	for _, r := range page.Items {
		order = append(order, r["name"].(string))
	}
	if strings.Join(order, ",") != "b,a,d" {
		t.Errorf("sorted by count: %v", order)
	}

	// Conversions write no versions; the history keeps the old values.
	history, err := s2.History(ctx, admin, "items", ids["c"])
	if err != nil || len(history) != 1 || history[0].Snapshot["count"] != "many" {
		t.Fatalf("history = %+v, %v", history, err)
	}
}

func TestPlanConvertsTextFields(t *testing.T) {
	ctx, s := setup(t, notes(
		schema.Text("title"),
		schema.Text("code", schema.Unique),
		schema.Select("status", []string{"draft", "review", "published"}),
		schema.LongText("summary"),
	)...)
	for _, values := range []map[string]any{
		{"title": "Short", "code": "1", "status": "review", "summary": "First paragraph.\n\nSecond."},
		{"title": "A title that is far too long", "code": "02", "status": "published"},
	} {
		if _, err := s.Create(ctx, admin, "notes", values); err != nil {
			t.Fatal(err)
		}
	}
	cs := notes(
		schema.Text("title", schema.Max(10)),
		schema.Integer("code", schema.Unique),
		schema.Select("status", []string{"draft", "published"}),
		schema.RichText("summary"),
	)
	p, reg := plan(t, ctx, cs...)
	wantPlan(t, p,
		`[destructive] Change notes.title from text (255 characters) to text (10 characters): 1 of 2 stored value(s) cannot be converted and are cleared (versions keep them), such as "A title that is far too long": The title field must not be longer than 10 characters`,
		`[risky] Change notes.code from text (255 characters) to integer: all 2 stored value(s) convert (fails if two records end up with the same value)`,
		`[destructive] Change notes.status from select (draft, review, published) to select (draft, published): 1 of 2 stored value(s) cannot be converted and are cleared (versions keep them), such as "review": The status field must be one of: draft, published`,
		`[risky] Change notes.summary from longtext to richtext: all 1 stored value(s) convert`,
		`[safe] Record the shapes of notes.code, notes.status, notes.summary, notes.title, for the next plan to compare with`,
	)
	if err := p.Apply(ctx, true); err != nil {
		t.Fatal(err)
	}
	if again, _ := plan(t, ctx, cs...); !again.Empty() {
		t.Fatalf("plan after applying:\n%s", again)
	}
	forgetStatements(ctx)
	s2 := store.New(reg)
	page, err := s2.List(ctx, admin, "notes", store.ListOptions{Sort: "code"})
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Items) != 2 {
		t.Fatalf("records = %v", page.Items)
	}
	first, second := page.Items[0], page.Items[1]
	if first["code"] != int64(1) || second["code"] != int64(2) || first["title"] != "Short" || second["title"] != nil ||
		first["status"] != nil || second["status"] != "published" {
		t.Fatalf("records = %v", page.Items)
	}
	// The unique index came back with the new column.
	indexes, err := db.From(ctx).Schema().Indexes(ctx, "notes")
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(indexes, func(ix db.IndexInfo) bool { return ix.Unique && slices.Equal(ix.Columns, []string{"code"}) }) {
		t.Fatalf("no unique index on notes.code: %+v", indexes)
	}
	doc, err := json.Marshal(first["summary"])
	if err != nil || !strings.Contains(string(doc), `"type":"paragraph"`) || !strings.Contains(string(doc), "Second.") {
		t.Fatalf("summary = %s, %v", doc, err)
	}
}

func TestPlanConversionStopsWhenValuesChangedSinceThePlan(t *testing.T) {
	cs := func(count *schema.Field) []*schema.Collection {
		return []*schema.Collection{{Name: "items", Fields: []*schema.Field{count}}}
	}
	ctx, s := setup(t, cs(schema.Text("count"))...)
	r, err := s.Create(ctx, admin, "items", map[string]any{"count": "42"})
	if err != nil {
		t.Fatal(err)
	}
	p, _ := plan(t, ctx, cs(schema.Integer("count"))...)
	if p.Destructive() || !strings.Contains(p.String(), "[risky] Change items.count from text (255 characters) to integer: all 1 stored value(s) convert") {
		t.Fatalf("plan:\n%s", p)
	}
	if _, err := s.Update(ctx, admin, "items", r["id"].(string), map[string]any{"count": "lots"}); err != nil {
		t.Fatal(err)
	}
	if err := p.Apply(ctx, false); err == nil || !strings.Contains(err.Error(), "since the plan was made") {
		t.Fatalf("got %v, want the step to stop", err)
	}
	// Nothing changed.
	got, err := s.Get(ctx, admin, "items", r["id"].(string))
	if err != nil || got["count"] != "lots" {
		t.Fatalf("record = %v, %v", got, err)
	}
}

func refusals(ref, body, tags, author *schema.Field) []*schema.Collection {
	return []*schema.Collection{
		{Name: "authors", Fields: []*schema.Field{schema.Text("name")}},
		{Name: "tags", Fields: []*schema.Field{schema.Text("name")}},
		{Name: "posts", Fields: []*schema.Field{schema.Text("title"), ref, body, tags, author}},
	}
}

func TestPlanRefusesKindChangesWithoutAMapping(t *testing.T) {
	ctx, _ := setup(t, refusals(
		schema.Text("ref"),
		schema.RichText("body"),
		schema.Relations("tags", "tags"),
		schema.Relation("author", "authors"),
	)...)
	p, _ := plan(t, ctx, refusals(
		schema.Relation("ref", "authors"),
		schema.Integer("body"),
		schema.Relation("tags", "tags"),
		schema.Relation("author", "tags"),
	)...)
	instead := ". Instead, add a new field of the new kind, copy the values across in your own code, then remove the old field"
	wantPlan(t, p,
		"[refused] Cannot change posts.ref from text (255 characters) to relation to authors: IDs of records and media are not converted to or from other values"+instead,
		"[refused] Cannot change posts.body from richtext to integer: a richtext value has no exact integer form"+instead,
		"[refused] Cannot change posts.tags from relations to tags to relation to tags: a record may link to several records, and a relation holds one"+instead,
		"[refused] Cannot change posts.author from relation to authors to relation to tags: its stored IDs name records in authors, not tags"+instead,
		"[safe] Record the shapes of posts.author, posts.body, posts.ref, posts.tags, for the next plan to compare with",
	)
	if !p.Refused() {
		t.Fatal("the plan should be refused")
	}
	if err := p.Apply(ctx, true); !errors.Is(err, store.ErrRefused) {
		t.Fatalf("got %v, want the plan refused", err)
	}
}

func authoredPosts(author *schema.Field) []*schema.Collection {
	return []*schema.Collection{
		{Name: "authors", Fields: []*schema.Field{schema.Text("name")}},
		{Name: "posts", Drafts: true, Fields: []*schema.Field{schema.Text("title"), author}},
	}
}

func TestPlanMovesARelationToALinkTable(t *testing.T) {
	ctx, s := setup(t, authoredPosts(schema.Relation("author", "authors"))...)
	ada, err := s.Create(ctx, admin, "authors", map[string]any{"name": "Ada"})
	if err != nil {
		t.Fatal(err)
	}
	published, err := s.Create(ctx, admin, "posts", map[string]any{"title": "One", "author": ada["id"], "_publish": true})
	if err != nil {
		t.Fatal(err)
	}
	draft, err := s.Create(ctx, admin, "posts", map[string]any{"title": "Two", "author": ada["id"]})
	if err != nil {
		t.Fatal(err)
	}
	// A record whose author was deleted outside Pannier.
	dangling, err := s.Create(ctx, admin, "posts", map[string]any{"title": "Three"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Table("posts").WhereEq("id", dangling["id"]).Update(ctx, db.Values{"author": "0193a7a0-0000-7000-8000-00000000dead"}); err != nil {
		t.Fatal(err)
	}

	cs := authoredPosts(schema.Relations("author", "authors"))
	p, reg := plan(t, ctx, cs...)
	wantPlan(t, p,
		"[safe] Create link table posts__author for posts.author (relations to authors)",
		"[safe] Create link table posts__published__author for posts__published.author (relations to authors)",
		"[destructive] Change posts.author from relation to relations: move its IDs to link table posts__author and drop the column; 1 of 3 stored ID(s) name authors records that no longer exist and are dropped",
		"[risky] Change posts__published.author from relation to relations: move its IDs to link table posts__published__author and drop the column; all 1 link(s) are kept",
		"[safe] Rebuild table posts__release from the 0 version(s) releases pin, for the new fields of posts",
		"[safe] Record the shapes of posts.author, for the next plan to compare with",
	)
	if err := p.Apply(ctx, true); err != nil {
		t.Fatal(err)
	}
	if again, _ := plan(t, ctx, cs...); !again.Empty() {
		t.Fatalf("plan after applying:\n%s", again)
	}
	s2 := store.New(reg)
	for _, tc := range []struct {
		id    string
		draft bool
		want  string
	}{
		{published["id"].(string), false, ada["id"].(string)},
		{published["id"].(string), true, ada["id"].(string)},
		{draft["id"].(string), true, ada["id"].(string)},
		{dangling["id"].(string), true, ""},
	} {
		r, err := s2.Get(ctx, admin, "posts", tc.id, store.ReadOptions{Draft: tc.draft})
		if err != nil {
			t.Fatal(err)
		}
		if got := strings.Join(r["author"].([]string), ","); got != tc.want {
			t.Errorf("%s (draft %v) author = %q, want %q", r["title"], tc.draft, got, tc.want)
		}
	}
}

func statsPages(count, code *schema.Field) []*schema.Collection {
	return []*schema.Collection{{Name: "pages", Fields: []*schema.Field{
		schema.Text("title"),
		schema.Blocks("sections", []*schema.Block{
			{Name: "stats", Fields: []*schema.Field{schema.Text("label"), count, code}},
			{Name: "quote", Fields: []*schema.Field{schema.Text("text")}},
		}),
	}}}
}

func TestPlanConvertsSubFieldsInBlocks(t *testing.T) {
	ctx, s := setup(t, statsPages(schema.Text("count"), schema.Slug("code", "label"))...)
	page, err := s.Create(ctx, admin, "pages", map[string]any{"title": "Home", "sections": []any{
		map[string]any{"_type": "stats", "label": "Guests", "count": "3"},
		map[string]any{"_type": "quote", "text": "Lovely"},
		map[string]any{"_type": "stats", "label": "Tables", "count": "a few"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	id := page["id"].(string)

	cs := statsPages(schema.Integer("count"), schema.Text("code"))
	p, reg := plan(t, ctx, cs...)
	wantPlan(t, p,
		`[destructive] Change sub-field count in the stats blocks of pages.sections from text (255 characters) to integer (rewrites stored items): 1 of 2 stored value(s) cannot be converted and are cleared (versions keep them), such as "a few": The count field must be a whole number`,
		"[safe] Change sub-field code in the stats blocks of pages.sections from slug (255 characters) to text (255 characters): every stored value stays valid",
		"[safe] Record the shapes of pages.sections, for the next plan to compare with",
	)
	if err := p.Apply(ctx, true); err != nil {
		t.Fatal(err)
	}
	if again, _ := plan(t, ctx, cs...); !again.Empty() {
		t.Fatalf("plan after applying:\n%s", again)
	}

	// The stored JSON holds a number, and null for the value it cleared.
	raw, err := db.Table("pages").WhereEq("id", id).Value[string](ctx, "sections")
	if err != nil {
		t.Fatal(err)
	}
	var stored []map[string]any
	if err := json.Unmarshal([]byte(raw), &stored); err != nil {
		t.Fatal(err)
	}
	if len(stored) != 3 || stored[0]["count"] != float64(3) || stored[2]["count"] != nil || stored[0]["code"] != "guests" {
		t.Fatalf("stored sections = %s", raw)
	}
	record, err := store.New(reg).Get(ctx, admin, "pages", id)
	if err != nil {
		t.Fatal(err)
	}
	if sections := items(t, record["sections"]); sections[0]["count"] != int64(3) || sections[2]["count"] != nil {
		t.Fatalf("sections = %v", sections)
	}

	// A sub-field may not become a relation: there is no mapping.
	p, _ = plan(t, ctx, statsPages(schema.Relation("count", "pages"), schema.Text("code"))...)
	if !p.Refused() || !strings.Contains(p.String(), "[refused] Cannot change sub-field count in the stats blocks of pages.sections from integer to relation to pages: ") {
		t.Fatalf("plan:\n%s", p)
	}
}

// A database that an earlier build migrated recorded only the kinds of
// lists, in another row. The planner reads it, takes the settings it lacks
// to be unchanged, and replaces it.
func TestPlanReadsLegacyShapes(t *testing.T) {
	ctx, _ := setup(t, statsPages(schema.Text("count"), schema.Slug("code", "label"))...)
	legacy := `{"pages":{"sections":{"kind":"blocks","blocks":{"stats":{"label":{"kind":"text"},"count":{"kind":"text"},"code":{"kind":"slug"}},"quote":{"text":{"kind":"text"}}}}}}`
	if _, err := db.Table(store.SchemaTable).Delete(ctx); err != nil {
		t.Fatal(err)
	}
	if err := db.Table(store.SchemaTable).Insert(ctx, db.Values{"name": "item_shapes", "state": legacy, "updated_at": time.Now()}); err != nil {
		t.Fatal(err)
	}
	cs := statsPages(schema.Text("count", schema.Max(100)), schema.Slug("code", "label"))
	p, _ := plan(t, ctx, cs...)
	wantPlan(t, p, "[safe] Record the shapes of pages.sections, pages.title, for the next plan to compare with")
	if err := p.Apply(ctx, false); err != nil {
		t.Fatal(err)
	}
	if again, _ := plan(t, ctx, cs...); !again.Empty() {
		t.Fatalf("plan after applying:\n%s", again)
	}
	if n, err := db.Table(store.SchemaTable).WhereEq("name", "item_shapes").Count(ctx); err != nil || n != 0 {
		t.Fatalf("legacy rows: %d, %v", n, err)
	}
}

package store_test

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"go.laravel.com/db"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/internal/testdb"
	"github.com/panniercms/pannier/internal/version"
	"github.com/panniercms/pannier/richtext"
	"github.com/panniercms/pannier/schema"
)

var (
	admin  = access.Principal{Kind: access.User, ID: "u1", Name: "Ada", Role: access.Admin}
	editor = access.Principal{Kind: access.User, ID: "u2", Name: "Grace", Role: access.Editor}
	viewer = access.Principal{Kind: access.Token, ID: "t1", Name: "Read token", Role: access.Viewer}
)

func collections() []*schema.Collection {
	return []*schema.Collection{
		{Name: "authors", Fields: []*schema.Field{schema.Text("name", schema.Required)}},
		{Name: "articles", Singular: "Article", Fields: []*schema.Field{
			schema.Text("title", schema.Required),
			schema.Slug("slug", "title", schema.Unique),
			schema.LongText("body"),
			schema.Select("status", []string{"draft", "published"}, schema.Default("draft")),
			schema.Relation("author", "authors"),
		}},
	}
}

// setup returns a store whose tables exist.
func setup(t *testing.T, cs ...*schema.Collection) (context.Context, *store.Store) {
	t.Helper()
	return setupWith(t, cs, nil)
}

// setupWith is setup with store options.
func setupWith(t *testing.T, cs []*schema.Collection, options []store.Option) (context.Context, *store.Store) {
	t.Helper()
	if cs == nil {
		cs = collections()
	}
	reg, err := schema.NewRegistry(cs...)
	if err != nil {
		t.Fatal(err)
	}
	ctx := testdb.Open(t, version.Migration, version.CauseMigration, store.ScheduleMigration, store.ScheduleErrorTextMigration, store.MediaMigration, store.MediaLocalesMigration, store.ReferencesMigration, store.SchemaMigration, store.MediaFocalMigration, store.MediaFoldersMigration, store.PathsMigration, store.SequencesMigration, store.IdempotencyMigration)
	plan, err := store.PlanMigration(ctx, reg)
	if err != nil {
		t.Fatal(err)
	}
	if err := plan.Apply(ctx, false); err != nil {
		t.Fatal(err)
	}
	return ctx, store.New(reg, options...)
}

func TestCreateWritesRecordAndFirstVersion(t *testing.T) {
	ctx, s := setup(t)
	author, err := s.Create(ctx, admin, "authors", map[string]any{"name": "Ada Lovelace"})
	if err != nil {
		t.Fatal(err)
	}
	article, err := s.Create(ctx, editor, "articles", map[string]any{"title": "Hello, World", "author": author["id"]})
	if err != nil {
		t.Fatal(err)
	}
	if article["slug"] != "hello-world" || article["status"] != "draft" || article["_version"] != int64(1) {
		t.Fatalf("unexpected record %v", article)
	}
	if article["_created_by"] != "user:u2" {
		t.Fatalf("created_by = %v", article["_created_by"])
	}

	history, err := s.History(ctx, admin, "articles", article["id"].(string))
	if err != nil {
		t.Fatal(err)
	}
	if len(history) != 1 || history[0].Op != version.Created || history[0].ActorName != "Grace" {
		t.Fatalf("unexpected history %+v", history)
	}
	if got := strings.Join(history[0].Changed, ","); got != "author,slug,status,title" {
		t.Fatalf("changed = %s", got)
	}
	// History shows a snapshot as a record. It is stored with the system
	// fields under their column names, as snapshots always were.
	if snap := history[0].Snapshot; snap["_version"] != float64(1) || snap["_created_by"] != "user:u2" || snap["version"] != nil {
		t.Fatalf("snapshot = %v", snap)
	}
	stored, err := version.List(ctx, "articles", article["id"].(string))
	if err != nil || stored[0].Snapshot["version"] != float64(1) || stored[0].Snapshot["created_by"] != "user:u2" || stored[0].Snapshot["_version"] != nil {
		t.Fatalf("stored snapshot = %v %v", stored[0].Snapshot, err)
	}
}

func TestUpdateRecordsOnlyRealChanges(t *testing.T) {
	ctx, s := setup(t)
	a, _ := s.Create(ctx, admin, "articles", map[string]any{"title": "First"})
	id := a["id"].(string)

	same, err := s.Update(ctx, editor, "articles", id, map[string]any{"title": "First"})
	if err != nil || same["_version"] != int64(1) {
		t.Fatalf("a no-op update should not bump the version: %v %v", same, err)
	}

	changed, err := s.Update(ctx, editor, "articles", id, map[string]any{"title": "Second", "body": "Text"})
	if err != nil {
		t.Fatal(err)
	}
	if changed["_version"] != int64(2) || changed["slug"] != "first" {
		t.Fatalf("unexpected record %v", changed)
	}

	history, _ := s.History(ctx, admin, "articles", id)
	if len(history) != 2 || history[0].Number != 2 || strings.Join(history[0].Changed, ",") != "body,title" {
		t.Fatalf("unexpected history %+v", history)
	}
}

func TestReadingOldVersions(t *testing.T) {
	ctx, s := setup(t)
	a, _ := s.Create(ctx, admin, "articles", map[string]any{"title": "Draft title"})
	id := a["id"].(string)
	between := time.Now().UTC()
	time.Sleep(5 * time.Millisecond)
	if _, err := s.Update(ctx, admin, "articles", id, map[string]any{"title": "Final title"}); err != nil {
		t.Fatal(err)
	}

	v1, err := s.GetVersion(ctx, viewer, "articles", id, 1)
	if err != nil || v1["title"] != "Draft title" {
		t.Fatalf("version 1: %v %v", v1, err)
	}
	at, err := s.GetAt(ctx, viewer, "articles", id, between)
	if err != nil || at["title"] != "Draft title" {
		t.Fatalf("at: %v %v", at, err)
	}
	if _, err := s.GetAt(ctx, viewer, "articles", id, between.Add(-time.Hour)); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("before creation: got %v", err)
	}
}

func TestDeleteKeepsHistoryAndRespectsRelations(t *testing.T) {
	ctx, s := setup(t)
	author, _ := s.Create(ctx, admin, "authors", map[string]any{"name": "Ada"})
	article, _ := s.Create(ctx, admin, "articles", map[string]any{"title": "Hi", "author": author["id"]})

	var conflict *store.ConflictError
	if err := s.Delete(ctx, admin, "authors", author["id"].(string)); !errors.As(err, &conflict) {
		t.Fatalf("deleting a referenced author: got %v", err)
	}

	id := article["id"].(string)
	if err := s.Delete(ctx, admin, "articles", id); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Get(ctx, admin, "articles", id); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("get after delete: %v", err)
	}
	history, err := s.History(ctx, admin, "articles", id)
	if err != nil || len(history) != 2 || history[0].Op != version.Deleted || history[0].Snapshot["title"] != "Hi" {
		t.Fatalf("history after delete: %+v %v", history, err)
	}
	if _, err := s.GetAt(ctx, admin, "articles", id, time.Now().Add(time.Second)); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("a deleted record should not be readable at a later time: %v", err)
	}
}

func TestPermissions(t *testing.T) {
	// Roles are data: this installation's editors may not delete.
	roles := access.DefaultRoles()
	roles[1].Permissions = map[string][]access.Action{access.AllCollections: {access.Read, access.Create, access.Update}}
	ctx, s := setupWith(t, nil, []store.Option{store.WithAuthorizer(access.NewPolicy(roles...))})

	var denied *store.DeniedError
	if _, err := s.Create(ctx, viewer, "articles", map[string]any{"title": "x"}); !errors.As(err, &denied) {
		t.Fatalf("viewer create: %v", err)
	}
	a, _ := s.Create(ctx, editor, "articles", map[string]any{"title": "x"})
	if err := s.Delete(ctx, editor, "articles", a["id"].(string)); !errors.As(err, &denied) || denied.Decision.Reason != "The Editor role may not delete articles." {
		t.Fatalf("editor delete: %v", err)
	}
}

func TestHooks(t *testing.T) {
	var after []string
	hooks := store.Hooks{
		BeforeWrite: func(ctx context.Context, e *store.Event) error {
			if e.Values == nil {
				return nil
			}
			if e.Values["title"] == "Forbidden" {
				return store.Invalid("title", "That title is not allowed.")
			}
			// Hooks may change values; Pannier validates them again, so
			// the slug follows the new title.
			if title, _ := e.Values["title"].(string); strings.HasPrefix(title, "draft:") {
				e.Values["title"] = strings.TrimPrefix(title, "draft:")
				e.Values["slug"] = nil
			}
			return nil
		},
		AfterWrite: func(ctx context.Context, e store.Event) { after = append(after, string(e.Op)+" "+e.ID) },
	}
	ctx, s := setupWith(t, nil, []store.Option{store.WithHooks("articles", hooks)})

	_, err := s.Create(ctx, admin, "articles", map[string]any{"title": "Forbidden"})
	var invalid *store.InvalidError
	if !errors.As(err, &invalid) || invalid.Errors.Messages("title")[0] != "That title is not allowed." {
		t.Fatalf("hook error: %v", err)
	}
	a, err := s.Create(ctx, admin, "articles", map[string]any{"title": "draft:Hello"})
	if err != nil || a["title"] != "Hello" || a["slug"] != "hello" {
		t.Fatalf("hook change: %v %v", a, err)
	}
	id := a["id"].(string)
	if err := s.Delete(ctx, admin, "articles", id); err != nil {
		t.Fatal(err)
	}
	if strings.Join(after, ",") != "create "+id+",delete "+id {
		t.Fatalf("after hooks ran as %v", after)
	}
	// Hooks for another collection do not run.
	if _, err := s.Create(ctx, admin, "authors", map[string]any{"name": "Forbidden"}); err != nil {
		t.Fatal(err)
	}
}

func TestUpdateRefusesAStaleVersion(t *testing.T) {
	ctx, s := setup(t)
	a, _ := s.Create(ctx, admin, "articles", map[string]any{"title": "One"})
	id := a["id"].(string)
	if _, err := s.Update(ctx, admin, "articles", id, map[string]any{"title": "Two", "_version": 1}); err != nil {
		t.Fatal(err)
	}
	_, err := s.Update(ctx, editor, "articles", id, map[string]any{"title": "Three", "_version": float64(1)})
	var conflict *store.ConflictError
	if !errors.As(err, &conflict) || !strings.Contains(conflict.Message, "version 2") {
		t.Fatalf("stale update: %v", err)
	}
}

func TestRestore(t *testing.T) {
	ctx, s := setup(t)
	a, _ := s.Create(ctx, admin, "articles", map[string]any{"title": "First"})
	id := a["id"].(string)
	if _, err := s.Update(ctx, admin, "articles", id, map[string]any{"title": "Second", "status": "published"}); err != nil {
		t.Fatal(err)
	}
	r, err := s.Restore(ctx, editor, "articles", id, 1)
	if err != nil || r["title"] != "First" || r["status"] != "draft" || r["_version"] != int64(3) {
		t.Fatalf("restore: %v %v", r, err)
	}

	// A deleted record comes back with the same ID and continues its history.
	if err := s.Delete(ctx, admin, "articles", id); err != nil {
		t.Fatal(err)
	}
	r, err = s.Restore(ctx, admin, "articles", id, 2)
	if err != nil || r["id"] != id || r["title"] != "Second" || r["_version"] != int64(5) {
		t.Fatalf("restore deleted: %v %v", r, err)
	}
	history, _ := s.History(ctx, admin, "articles", id)
	if len(history) != 5 || history[0].Op != version.Created {
		t.Fatalf("history: %+v", history)
	}
}

func TestDatabaseValidation(t *testing.T) {
	ctx, s := setup(t)
	if _, err := s.Create(ctx, admin, "articles", map[string]any{"title": "Same"}); err != nil {
		t.Fatal(err)
	}
	_, err := s.Create(ctx, admin, "articles", map[string]any{"title": "Same", "author": "0193a7a0-0000-7000-8000-000000000000"})
	var invalid *store.InvalidError
	if !errors.As(err, &invalid) {
		t.Fatalf("got %v", err)
	}
	if invalid.Errors.Messages("slug") == nil || invalid.Errors.Messages("author") == nil {
		t.Fatalf("want slug and author errors, got %v", invalid.Errors)
	}
}

func TestListSearchSortAndPage(t *testing.T) {
	ctx, s := setup(t)
	for _, title := range []string{"Banana bread", "Apple pie", "Apple crumble"} {
		if _, err := s.Create(ctx, admin, "articles", map[string]any{"title": title}); err != nil {
			t.Fatal(err)
		}
	}
	page, err := s.List(ctx, viewer, "articles", store.ListOptions{Search: "apple", Sort: "title", Limit: 1})
	if err != nil {
		t.Fatal(err)
	}
	if page.Total != 2 || len(page.Items) != 1 || page.Items[0]["title"] != "Apple crumble" {
		t.Fatalf("unexpected page %+v", page)
	}
	var invalid *store.InvalidError
	if _, err := s.List(ctx, viewer, "articles", store.ListOptions{Sort: "password"}); !errors.As(err, &invalid) {
		t.Fatalf("unknown sort: %v", err)
	}
}

func TestPlanDetectsChanges(t *testing.T) {
	ctx, _ := setup(t)
	if err := db.Table("articles").Insert(ctx, db.Values{
		"id": "0193a7a0-0000-7000-8000-000000000001", "version": 1, "title": "Kept",
		"created_at": time.Now(), "updated_at": time.Now(),
	}); err != nil {
		t.Fatal(err)
	}

	changed := collections()
	articles := changed[1]
	articles.Fields = []*schema.Field{
		schema.Text("headline", schema.Required, schema.RenamedFrom("title")),
		schema.Slug("slug", "headline"),
		schema.Text("subtitle"),
		schema.Select("status", []string{"draft", "published"}),
		schema.Relation("author", "authors"),
	}
	reg, err := schema.NewRegistry(changed...)
	if err != nil {
		t.Fatal(err)
	}
	plan, err := store.PlanMigration(ctx, reg)
	if err != nil {
		t.Fatal(err)
	}
	got := plan.String()
	for _, want := range []string{
		"[risky] Rename column articles.title to headline",
		"[safe] Remove the unique index on articles.slug",
		"[safe] Add column articles.subtitle (text)",
		"[destructive] Drop column articles.body",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("plan is missing %q:\n%s", want, got)
		}
	}

	if err := plan.Apply(ctx, false); !errors.Is(err, store.ErrDestructive) {
		t.Fatalf("a destructive plan must not apply without permission: %v", err)
	}
	if err := plan.Apply(ctx, true); err != nil {
		t.Fatal(err)
	}
	again, _ := store.PlanMigration(ctx, reg)
	if !again.Empty() {
		t.Fatalf("plan should be empty after applying:\n%s", again)
	}
	kept, err := store.New(reg).Get(ctx, admin, "articles", "0193a7a0-0000-7000-8000-000000000001")
	if err != nil || kept["headline"] != "Kept" {
		t.Fatalf("renamed column lost its data: %v %v", kept, err)
	}
}

// Dropping a column from a collection that a link table refers to makes
// SQLite rebuild the table, which needs foreign key checks deferred. The
// links survive.
func TestPlanDropsAColumnFromALinkedCollection(t *testing.T) {
	withTags := func(extra ...*schema.Field) []*schema.Collection {
		return []*schema.Collection{
			{Name: "tags", Fields: []*schema.Field{schema.Text("name")}},
			{Name: "posts", Singular: "Post", Fields: append([]*schema.Field{
				schema.Text("title"), schema.Relations("tags", "tags"),
			}, extra...)},
		}
	}
	ctx, s := setup(t, withTags(schema.Text("status"))...)
	tag, err := s.Create(ctx, admin, "tags", map[string]any{"name": "News"})
	if err != nil {
		t.Fatal(err)
	}
	post, err := s.Create(ctx, admin, "posts", map[string]any{"title": "Hello", "status": "draft", "tags": []string{tag["id"].(string)}})
	if err != nil {
		t.Fatal(err)
	}

	reg, err := schema.NewRegistry(withTags()...)
	if err != nil {
		t.Fatal(err)
	}
	plan, err := store.PlanMigration(ctx, reg)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(plan.String(), "[destructive] Drop column posts.status") {
		t.Fatalf("plan:\n%s", plan)
	}
	if err := plan.Apply(ctx, true); err != nil {
		t.Fatal(err)
	}
	kept, err := store.New(reg).Get(ctx, admin, "posts", post["id"].(string))
	if err != nil {
		t.Fatal(err)
	}
	if tags, _ := kept["tags"].([]string); len(tags) != 1 || tags[0] != tag["id"] {
		t.Fatalf("the links were lost: %v", kept["tags"])
	}
}

func TestActivityListsReadableChanges(t *testing.T) {
	policy := access.NewPolicy(append(access.DefaultRoles(), access.RoleDef{
		Name: "writer", Label: "Writer", Permissions: map[string][]access.Action{"articles": {access.Read, access.Create}},
	})...)
	ctx, s := setupWith(t, nil, []store.Option{store.WithAuthorizer(policy)})
	if _, err := s.Create(ctx, admin, "authors", map[string]any{"name": "Ada"}); err != nil {
		t.Fatal(err)
	}
	a, err := s.Create(ctx, admin, "articles", map[string]any{"title": "One"})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Delete(ctx, admin, "articles", a["id"].(string)); err != nil {
		t.Fatal(err)
	}

	all, err := s.Activity(ctx, admin, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 3 || all[0].Op != version.Deleted {
		t.Fatalf("admin sees %d changes, newest %q; want 3, newest a delete", len(all), all[0].Op)
	}
	writer := access.Principal{Kind: access.User, Name: "Wren", Role: "writer"}
	mine, err := s.Activity(ctx, writer, 10)
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range mine {
		if v.Subject != "articles" {
			t.Fatalf("writer sees a change to %s", v.Subject)
		}
	}
	if len(mine) != 2 {
		t.Fatalf("writer sees %d changes, want 2", len(mine))
	}
}

func TestDecimalsAndDatesRoundTrip(t *testing.T) {
	products := &schema.Collection{Name: "products", Fields: []*schema.Field{
		schema.Text("name", schema.Required),
		schema.Decimal("price", 2),
		schema.Decimal("weight", 3),
		schema.Date("launch"),
		schema.DateTime("published_at"),
	}}
	ctx, s := setup(t, products)

	created, err := s.Create(ctx, admin, "products", map[string]any{
		"name":         "Lamp",
		"price":        "1234567890123456.5",
		"weight":       float64(10),
		"launch":       "2026-03-01",
		"published_at": "2026-03-01T09:30:00+02:00",
	})
	if err != nil {
		t.Fatal(err)
	}
	read, err := s.Get(ctx, admin, "products", created["id"].(string))
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range []store.Record{created, read} {
		want := map[string]any{
			"price":        "1234567890123456.50",
			"weight":       "10.000",
			"launch":       "2026-03-01",
			"published_at": "2026-03-01T07:30:00Z",
		}
		for field, value := range want {
			if r[field] != value {
				t.Errorf("%s = %#v, want %#v", field, r[field], value)
			}
		}
	}

	// A no-op update must see the stored values as unchanged.
	same, err := s.Update(ctx, admin, "products", created["id"].(string), map[string]any{
		"price": "1234567890123456.50", "launch": "2026-03-01", "published_at": "2026-03-01T07:30:00Z",
	})
	if err != nil || same["_version"] != int64(1) {
		t.Fatalf("a no-op update should not bump the version: %v %v", same["_version"], err)
	}
}

func TestRichTextRoundTrip(t *testing.T) {
	pages := &schema.Collection{Name: "pages", Fields: []*schema.Field{
		schema.Text("title", schema.Required),
		schema.RichText("body"),
	}}
	ctx, s := setup(t, pages)
	doc := func(s string) map[string]any {
		var m map[string]any
		if err := json.Unmarshal([]byte(s), &m); err != nil {
			t.Fatal(err)
		}
		return m
	}
	encoded := func(v any) string {
		data, _ := json.Marshal(v)
		return string(data)
	}
	const want = `{"type":"doc","content":[{"type":"paragraph","content":[{"type":"text","text":"Hello","marks":[{"type":"bold"}]}]}]}`

	created, err := s.Create(ctx, admin, "pages", map[string]any{"title": "Home", "body": doc(want)})
	if err != nil {
		t.Fatal(err)
	}
	id := created["id"].(string)
	read, err := s.Get(ctx, admin, "pages", id)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := read["body"].(*richtext.Node); !ok || encoded(read["body"]) != want {
		t.Fatalf("body = %#v, want %s", read["body"], want)
	}

	// What an editor sends for the same text, with its extra attributes, is
	// no change.
	same, err := s.Update(ctx, admin, "pages", id, map[string]any{"body": doc(
		`{"type":"doc","content":[{"type":"paragraph","attrs":{"textAlign":null},"content":[{"type":"text","text":"Hel","marks":[{"type":"bold"}]},{"type":"text","text":"lo","marks":[{"type":"bold"}]}]}]}`,
	)})
	if err != nil || same["_version"] != int64(1) {
		t.Fatalf("an equivalent document should not bump the version: %v %v", same["_version"], err)
	}

	// An editor's empty document clears the field.
	cleared, err := s.Update(ctx, admin, "pages", id, map[string]any{"body": doc(`{"type":"doc","content":[{"type":"paragraph"}]}`)})
	if err != nil || cleared["body"] != nil || cleared["_version"] != int64(2) {
		t.Fatalf("clearing: body %#v, version %v, %v", cleared["body"], cleared["_version"], err)
	}

	// Restoring the first version brings the document back from history.
	restored, err := s.Restore(ctx, admin, "pages", id, 1)
	if err != nil || encoded(restored["body"]) != want {
		t.Fatalf("restored body = %s, %v", encoded(restored["body"]), err)
	}

	// A string is plain text: HTML in it is kept as text, never markup.
	text, err := s.Update(ctx, admin, "pages", id, map[string]any{"body": "<p>Hello</p>"})
	if doc, ok := text["body"].(*richtext.Node); err != nil || !ok || richtext.Text(doc) != "<p>Hello</p>" {
		t.Fatalf("string body = %#v, %v", text["body"], err)
	}

	// A version is stored as JSON, and reads back as a document.
	old, err := s.GetVersion(ctx, admin, "pages", id, text["_version"].(int64))
	if _, ok := old["body"].(*richtext.Node); err != nil || !ok {
		t.Fatalf("version body = %#v, %v", old["body"], err)
	}

	// A script link is refused, and so is anything but a document.
	for _, body := range []any{
		doc(`{"type":"doc","content":[{"type":"paragraph","content":[{"type":"text","text":"x","marks":[{"type":"link","attrs":{"href":"javascript:alert(1)"}}]}]}]}`),
		doc(`{"type":"paragraph"}`),
		float64(3),
	} {
		_, err := s.Update(ctx, admin, "pages", id, map[string]any{"body": body})
		var invalid *store.InvalidError
		if !errors.As(err, &invalid) || !strings.Contains(strings.Join(invalid.Errors.Messages("body"), " "), "not a valid rich text document") {
			t.Errorf("body %v: error = %v", body, err)
		}
	}

	if _, err := s.List(ctx, admin, "pages", store.ListOptions{Sort: "body"}); err == nil {
		t.Error("sorting by a rich text field should be refused")
	}

	// Plain text left from a long text field that became rich text reads
	// as paragraphs. (A PostgreSQL json column refuses plain text, so this
	// only happens where the column is still text.)
	if _, err := db.Table("pages").WhereEq("id", id).Update(ctx, db.Values{"body": "Old\n\ntext"}); err == nil {
		old, err := s.Get(ctx, admin, "pages", id)
		if doc, ok := old["body"].(*richtext.Node); err != nil || !ok || richtext.Text(doc) != "Old\n\ntext" {
			t.Errorf("plain text body = %#v, %v", old["body"], err)
		}
	}
}

func taggedCollections() []*schema.Collection {
	return []*schema.Collection{
		{Name: "tags", Singular: "Tag", Fields: []*schema.Field{schema.Text("name", schema.Required)}},
		{Name: "posts", Singular: "Post", Fields: []*schema.Field{
			schema.Text("title", schema.Required),
			schema.Relations("tags", "tags"),
		}},
	}
}

func TestRelationsKeepOrderAndLinks(t *testing.T) {
	ctx, s := setup(t, taggedCollections()...)
	var tags []string
	for _, name := range []string{"go", "sql", "web"} {
		tag, err := s.Create(ctx, admin, "tags", map[string]any{"name": name})
		if err != nil {
			t.Fatal(err)
		}
		tags = append(tags, tag["id"].(string))
	}

	post, err := s.Create(ctx, admin, "posts", map[string]any{"title": "Hello", "tags": []any{tags[2], tags[0], tags[2]}})
	if err != nil {
		t.Fatal(err)
	}
	id := post["id"].(string)
	if got := post["tags"].([]string); !slices.Equal(got, []string{tags[2], tags[0]}) {
		t.Fatalf("tags = %v, want web, go without the duplicate", got)
	}

	// The same list is no change; a new order is.
	same, err := s.Update(ctx, editor, "posts", id, map[string]any{"tags": []any{tags[2], tags[0]}})
	if err != nil || same["_version"] != int64(1) {
		t.Fatalf("a no-op update should not bump the version: %v %v", same["_version"], err)
	}
	moved, err := s.Update(ctx, editor, "posts", id, map[string]any{"tags": []any{tags[0], tags[1], tags[2]}})
	if err != nil || moved["_version"] != int64(2) || !slices.Equal(moved["tags"].([]string), tags) {
		t.Fatalf("reorder: %v %v", moved, err)
	}

	// A list of posts carries the links; a post without tags has an empty list.
	if _, err := s.Create(ctx, admin, "posts", map[string]any{"title": "Untagged"}); err != nil {
		t.Fatal(err)
	}
	page, err := s.List(ctx, admin, "posts", store.ListOptions{Sort: "title"})
	if err != nil {
		t.Fatal(err)
	}
	if got := page.Items[0]["tags"].([]string); len(got) != 3 {
		t.Fatalf("listed tags = %v", got)
	}
	if got := page.Items[1]["tags"].([]string); got == nil || len(got) != 0 {
		t.Fatalf("an untagged post should have an empty list, got %#v", page.Items[1]["tags"])
	}

	// A linked tag cannot be deleted.
	var conflict *store.ConflictError
	if err := s.Delete(ctx, admin, "tags", tags[1]); !errors.As(err, &conflict) || !strings.Contains(conflict.Message, "still used by 1 record in Posts") {
		t.Fatalf("deleting a linked tag: %v", err)
	}

	// Deleting the post removes its links; restoring it brings them back.
	if err := s.Delete(ctx, admin, "posts", id); err != nil {
		t.Fatal(err)
	}
	if err := s.Delete(ctx, admin, "tags", tags[1]); err != nil {
		t.Fatalf("the tag is no longer linked: %v", err)
	}
	if _, err := s.Restore(ctx, admin, "posts", id, 2); err == nil {
		t.Fatal("restoring links to a deleted tag should fail")
	} else if invalid := new(store.InvalidError); !errors.As(err, &invalid) || invalid.Errors.Messages("tags") == nil {
		t.Fatalf("restore: %v", err)
	}
	restored, err := s.Restore(ctx, admin, "posts", id, 1)
	if err != nil {
		t.Fatal(err)
	}
	if got := restored["tags"].([]string); !slices.Equal(got, []string{tags[2], tags[0]}) {
		t.Fatalf("restored tags = %v", got)
	}
}

func TestRelationsValidation(t *testing.T) {
	ctx, s := setup(t, taggedCollections()...)
	var invalid *store.InvalidError
	_, err := s.Create(ctx, admin, "posts", map[string]any{"title": "x", "tags": "not a list"})
	if !errors.As(err, &invalid) || !strings.Contains(invalid.Errors.Messages("tags")[0], "list of record IDs") {
		t.Fatalf("got %v", err)
	}
	_, err = s.Create(ctx, admin, "posts", map[string]any{"title": "x", "tags": []any{"01a250fe-f484-7be2-9030-3d3aa70734f2"}})
	if !errors.As(err, &invalid) || !strings.Contains(invalid.Errors.Messages("tags")[0], "no longer exist in tags") {
		t.Fatalf("got %v", err)
	}
	if _, err := s.List(ctx, admin, "posts", store.ListOptions{Sort: "tags"}); err == nil {
		t.Fatal("sorting by a relations field should fail")
	}
}

func TestPlanRenamesAndDropsLinkTables(t *testing.T) {
	ctx, _ := setup(t, taggedCollections()...)
	renamed := taggedCollections()
	renamed[1].Fields[1] = schema.Relations("topics", "tags", schema.RenamedFrom("tags"))
	reg, err := schema.NewRegistry(renamed...)
	if err != nil {
		t.Fatal(err)
	}
	plan, err := store.PlanMigration(ctx, reg)
	if err != nil {
		t.Fatal(err)
	}
	// The second step records the field's new name.
	if len(plan.Steps) != 2 || !strings.Contains(plan.Steps[0].Summary, "Rename link table posts__tags to posts__topics") ||
		!strings.Contains(plan.Steps[1].Summary, "Record the shapes of posts.tags, posts.topics") {
		t.Fatalf("plan = %+v", plan.Steps)
	}

	removed := taggedCollections()
	removed[1].Fields = removed[1].Fields[:1]
	reg, _ = schema.NewRegistry(removed...)
	plan, err = store.PlanMigration(ctx, reg)
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Steps) != 2 || plan.Steps[0].Risk != store.Destructive || !strings.Contains(plan.Steps[0].Summary, "Drop link table posts__tags") ||
		plan.Steps[1].Risk != store.Safe {
		t.Fatalf("plan = %+v", plan.Steps)
	}
}

func TestJSONEmailURLAndColorRoundTrip(t *testing.T) {
	sites := &schema.Collection{Name: "sites", Fields: []*schema.Field{
		schema.Text("name", schema.Required),
		schema.JSON("settings"),
		schema.Email("contact", schema.Unique),
		schema.URL("website"),
		schema.Color("brand"),
	}}
	ctx, s := setup(t, sites)

	values := []any{
		map[string]any{"theme": "dark", "sizes": []any{1, 2.5}, "nested": map[string]any{"ok": true, "none": nil}},
		[]any{"a", float64(1), nil},
		float64(42),
		"just a string",
		true,
	}
	for _, value := range values {
		created, err := s.Create(ctx, admin, "sites", map[string]any{"name": "Site", "settings": value})
		if err != nil {
			t.Fatalf("%v: %v", value, err)
		}
		id := created["id"].(string)
		read, err := s.Get(ctx, admin, "sites", id)
		if err != nil {
			t.Fatal(err)
		}
		want, _ := json.Marshal(value)
		for _, r := range []store.Record{created, read} {
			got, err := json.Marshal(r["settings"])
			if err != nil || !jsonEqual(t, got, want) {
				t.Errorf("settings = %s, want %s (%v)", got, want, err)
			}
		}
		// Saving the same value again is not a change.
		same, err := s.Update(ctx, admin, "sites", id, map[string]any{"settings": value})
		if err != nil || same["_version"] != int64(1) {
			t.Errorf("a no-op update should not bump the version: %v %v", same["_version"], err)
		}
		changed, err := s.Update(ctx, admin, "sites", id, map[string]any{"settings": map[string]any{"changed": true}})
		if err != nil || changed["_version"] != int64(2) {
			t.Fatalf("changing JSON should bump the version: %v %v", changed["_version"], err)
		}
		// History returns the first value.
		old, err := s.GetVersion(ctx, admin, "sites", id, 1)
		if err != nil {
			t.Fatal(err)
		}
		if got, _ := json.Marshal(old["settings"]); !jsonEqual(t, got, want) {
			t.Errorf("version 1 settings = %s, want %s", got, want)
		}
	}

	// Clearing JSON stores no value.
	empty, err := s.Create(ctx, admin, "sites", map[string]any{"name": "Empty", "settings": nil})
	if err != nil || empty["settings"] != nil {
		t.Fatalf("got %#v, %v", empty["settings"], err)
	}

	// Email, URL and colour are normalised before they are stored.
	created, err := s.Create(ctx, admin, "sites", map[string]any{
		"name": "Normal", "contact": "  Ada@Example.com ", "website": " https://example.com ", "brand": "#ABC",
	})
	if err != nil {
		t.Fatal(err)
	}
	read, err := s.Get(ctx, admin, "sites", created["id"].(string))
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range []store.Record{created, read} {
		want := map[string]any{"contact": "Ada@Example.com", "website": "https://example.com", "brand": "#aabbcc"}
		for field, value := range want {
			if r[field] != value {
				t.Errorf("%s = %#v, want %#v", field, r[field], value)
			}
		}
	}

	// Email is unique like text.
	_, err = s.Create(ctx, admin, "sites", map[string]any{"name": "Other", "contact": "Ada@Example.com"})
	var invalid *store.InvalidError
	if !errors.As(err, &invalid) {
		t.Fatalf("a duplicate email should be refused: %v", err)
	}

	// Invalid values are refused.
	for field, value := range map[string]any{"contact": "ada", "website": "ftp://x.org", "brand": "red"} {
		if _, err := s.Create(ctx, admin, "sites", map[string]any{"name": "Bad", field: value}); err == nil {
			t.Errorf("%s=%v should be refused", field, value)
		}
	}
}

func jsonEqual(t *testing.T, a, b []byte) bool {
	t.Helper()
	var x, y any
	if err := json.Unmarshal(a, &x); err != nil {
		return false
	}
	if err := json.Unmarshal(b, &y); err != nil {
		return false
	}
	return reflect.DeepEqual(x, y)
}

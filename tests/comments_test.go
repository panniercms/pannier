package tests

import (
	"context"
	"errors"
	"slices"
	"testing"

	"go.laravel.com/db"
	"go.laravel.com/event"
	"go.laravel.com/laraveltest"

	"github.com/panniercms/pannier"
	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/internal/accounts"
	"github.com/panniercms/pannier/internal/engine"
	"github.com/panniercms/pannier/internal/notifications"
	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/internal/testkit"
	"github.com/panniercms/pannier/internal/version"
	"github.com/panniercms/pannier/schema"
)

// These tests cover ADR 0031's phase 3a: comment threads on documents, with
// field anchors, replies, resolving, mentions and their notifications.

// commentsApp is an application whose articles have drafts and sections
// (blocks with a heading), with an article to comment on.
func commentsApp(t *testing.T) (*laraveltest.Client, *pannier.Pannier, string, string) {
	t.Helper()
	client, cms := newApp(t, func(cfg *pannier.Config) {
		for _, c := range cfg.Collections {
			if c.Name == "articles" {
				c.Drafts = true
				c.Fields = append(c.Fields, schema.Blocks("sections", []*schema.Block{
					{Name: "text", Fields: []*schema.Field{schema.Text("heading"), schema.RichText("copy")}},
				}))
			}
		}
	}, nil)
	a, err := engine.Store(cms).Create(client.Context(), system, "articles", map[string]any{
		"title":    "Launch plan",
		"sections": []any{map[string]any{"_type": "text", "_key": "b7Kq2mXa", "heading": "Why"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	return client, cms, a["id"].(string), "b7Kq2mXa"
}

func isDenied(err error) bool {
	var d *store.DeniedError
	return errors.As(err, &d)
}

func invalidOn(err error, field string) bool {
	var inv *store.InvalidError
	return errors.As(err, &inv) && len(inv.Errors.Messages(field)) > 0
}

// A thread anchors to a field inside a block by the item's key; replies,
// edits, resolving, reopening and deleting are each a version, and the
// thread keeps its anchor.
func TestCommentThreadLifecycle(t *testing.T) {
	client, cms, id, key := commentsApp(t)
	ctx := client.Context()
	edith := makeUser(t, client, "edith@example.com", "Edith", "editor")
	vera := makeUser(t, client, "vera@example.com", "Vera", "viewer")
	s := engine.Store(cms)

	path := "sections." + key + ".heading"
	th, err := s.StartThread(ctx, edith.Principal(), "articles", id, store.CommentInput{Body: "  Is this the right word?  ", Path: path, Quote: "Why"})
	if err != nil {
		t.Fatal(err)
	}
	if th.Path != path || th.Quote != "Why" || th.Version != 1 || !th.Open() || len(th.Comments) != 1 ||
		th.Comments[0].Body != "Is this the right word?" || th.Comments[0].Author.ID != edith.ID {
		t.Fatalf("thread = %+v", th)
	}
	// A viewer may preview articles, so may comment; replies keep no
	// anchor of their own.
	th, err = s.Reply(ctx, vera.Principal(), "articles", id, th.ID, store.CommentInput{Body: "Maybe “How”."})
	if err != nil || len(th.Comments) != 2 {
		t.Fatalf("reply: %v %+v", err, th)
	}
	reply := th.Comments[1]
	if _, err := s.Reply(ctx, vera.Principal(), "articles", id, th.ID, store.CommentInput{Body: "x", Path: "title"}); !invalidOn(err, "thread_id") {
		t.Fatalf("a reply with a field: %v", err)
	}

	// Only the author edits a comment.
	if _, err := s.EditComment(ctx, edith.Principal(), "articles", id, reply.ID, store.CommentInput{Body: "Mine now"}); !isDenied(err) {
		t.Fatalf("editing someone else's comment: %v", err)
	}
	th, err = s.EditComment(ctx, vera.Principal(), "articles", id, reply.ID, store.CommentInput{Body: "Maybe “What for”."})
	if err != nil || th.Comments[1].Body != "Maybe “What for”." || th.Comments[1].EditedAt == nil {
		t.Fatalf("edit: %v %+v", err, th)
	}

	// Anyone who may comment resolves; resolving twice changes nothing; a
	// reply to a resolved thread opens it again.
	th, err = s.ResolveThread(ctx, vera.Principal(), "articles", id, th.ID)
	if err != nil || th.Open() || th.ResolvedBy == nil || th.ResolvedBy.Name != "Vera" {
		t.Fatalf("resolve: %v %+v", err, th)
	}
	if _, err := s.ResolveThread(ctx, vera.Principal(), "articles", id, th.ID); err != nil {
		t.Fatal(err)
	}
	open, _ := s.Threads(ctx, edith.Principal(), "articles", id, store.ThreadsQuery{Status: "open"})
	resolved, _ := s.Threads(ctx, edith.Principal(), "articles", id, store.ThreadsQuery{Status: "resolved"})
	if len(open) != 0 || len(resolved) != 1 {
		t.Fatalf("open %d, resolved %d", len(open), len(resolved))
	}
	th, err = s.Reply(ctx, edith.Principal(), "articles", id, th.ID, store.CommentInput{Body: "Reopening: still unsure."})
	if err != nil || !th.Open() || len(th.Comments) != 3 {
		t.Fatalf("reply to a resolved thread: %v %+v", err, th)
	}
	// The path filter keeps threads inside the field.
	if in, _ := s.Threads(ctx, edith.Principal(), "articles", id, store.ThreadsQuery{Path: "sections"}); len(in) != 1 {
		t.Fatalf("threads in sections = %d", len(in))
	}
	if in, _ := s.Threads(ctx, edith.Principal(), "articles", id, store.ThreadsQuery{Path: "title"}); len(in) != 0 {
		t.Fatalf("threads on the title = %d", len(in))
	}

	// Edith wrote the first comment but others replied: deleting the
	// thread needs update, which an editor has. Vera, a viewer, cannot
	// delete Edith's comment.
	if err := s.DeleteComment(ctx, vera.Principal(), "articles", id, th.Comments[2].ID); !isDenied(err) {
		t.Fatalf("a viewer deleting someone else's comment: %v", err)
	}
	if err := s.DeleteComment(ctx, vera.Principal(), "articles", id, th.ID); !isDenied(err) {
		t.Fatalf("a viewer deleting someone else's thread: %v", err)
	}
	if err := s.DeleteComment(ctx, vera.Principal(), "articles", id, reply.ID); err != nil {
		t.Fatalf("deleting her own reply: %v", err)
	}
	if err := s.DeleteComment(ctx, edith.Principal(), "articles", id, th.ID); err != nil {
		t.Fatalf("an editor deleting the thread: %v", err)
	}
	if left, _ := s.Threads(ctx, edith.Principal(), "articles", id, store.ThreadsQuery{}); len(left) != 0 {
		t.Fatalf("threads left = %+v", left)
	}

	// Every write is a version of the comment, under pannier_comments.
	var vs []struct {
		Op        string `db:"op"`
		ActorName string `db:"actor_name"`
	}
	if err := db.Table(version.Table).Select("op", "actor_name").WhereEq("subject", store.CommentTable).OrderBy("created_at").OrderBy("id").GetInto(ctx, &vs); err != nil {
		t.Fatal(err)
	}
	var ops []string
	for _, v := range vs {
		ops = append(ops, v.Op+":"+v.ActorName)
	}
	want := []string{
		"create:Edith", "create:Vera", "update:Vera", "update:Vera", // resolve
		"update:Edith", "create:Edith", // reopened by the reply, the reply
		"delete:Vera", "delete:Edith", "delete:Edith",
	}
	if !slices.Equal(ops, want) {
		t.Fatalf("versions = %v, want %v", ops, want)
	}
}

// Input is checked: a body, a field the collection has, a quote only with a
// field, a version the record has, people who exist.
func TestCommentInputIsChecked(t *testing.T) {
	client, cms, id, key := commentsApp(t)
	ctx := client.Context()
	edith := makeUser(t, client, "edith@example.com", "Edith", "editor")
	s := engine.Store(cms)
	for _, tc := range []struct {
		in    store.CommentInput
		field string
	}{
		{store.CommentInput{Body: "   "}, "body"},
		{store.CommentInput{Body: "x", Path: "nope"}, "path"},
		{store.CommentInput{Body: "x", Path: "title.x"}, "path"},
		{store.CommentInput{Body: "x", Path: "sections." + key + ".nope"}, "path"},
		{store.CommentInput{Body: "x", Path: "sections.bad key"}, "path"},
		{store.CommentInput{Body: "x", Quote: "q"}, "quote"},
		{store.CommentInput{Body: "x", Version: 9}, "version"},
		{store.CommentInput{Body: "x", Mentions: []string{"0193a6b0-0000-7000-8000-000000000000"}}, "mentions"},
	} {
		if _, err := s.StartThread(ctx, edith.Principal(), "articles", id, tc.in); !invalidOn(err, tc.field) {
			t.Errorf("%+v: %v, want a problem with %s", tc.in, err, tc.field)
		}
	}
	// An item itself is a field path too.
	if _, err := s.StartThread(ctx, edith.Principal(), "articles", id, store.CommentInput{Body: "x", Path: "sections." + key}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.StartThread(ctx, edith.Principal(), "articles", "0193a6b0-0000-7000-8000-000000000000", store.CommentInput{Body: "x"}); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("a missing record: %v", err)
	}
}

// Comments need what reading the working copy needs: guests never, and a
// role without preview on a collection with drafts cannot read or write
// them.
func TestCommentPermissions(t *testing.T) {
	client, cms, id, _ := commentsApp(t)
	ctx := client.Context()
	makeRole(t, client, "reader", "Reader", map[string][]access.Action{"articles": {access.Read}})
	rita := makeUser(t, client, "rita@example.com", "Rita", "reader")
	s := engine.Store(cms)
	if _, err := s.Threads(ctx, access.Principal{Kind: access.Guest}, "articles", id, store.ThreadsQuery{}); !isDenied(err) {
		t.Fatalf("a guest: %v", err)
	}
	if _, err := s.Threads(ctx, rita.Principal(), "articles", id, store.ThreadsQuery{}); !isDenied(err) {
		t.Fatalf("read without preview: %v", err)
	}
	if _, err := s.StartThread(ctx, rita.Principal(), "articles", id, store.CommentInput{Body: "x"}); !isDenied(err) {
		t.Fatalf("write without preview: %v", err)
	}
	// Authors have no drafts: read is enough.
	a, err := s.Create(ctx, system, "authors", map[string]any{"name": "Ada"})
	if err != nil {
		t.Fatal(err)
	}
	makeRole(t, client, "authors", "Authors", map[string][]access.Action{"authors": {access.Read}})
	al := makeUser(t, client, "al@example.com", "Al", "authors")
	if _, err := s.StartThread(ctx, al.Principal(), "authors", a["id"].(string), store.CommentInput{Body: "Spelling?"}); err != nil {
		t.Fatalf("read on a collection without drafts: %v", err)
	}
}

// A mention tells the person mentioned, once per mention, unless they may
// not read the document; a reply tells the thread's participants, one item
// per thread and day; nobody hears of their own comment; an edit tells only
// the people it adds.
func TestCommentNotifications(t *testing.T) {
	client, cms, id, _ := commentsApp(t)
	ctx := client.Context()
	edith := makeUser(t, client, "edith@example.com", "Edith", "editor")
	vera := makeUser(t, client, "vera@example.com", "Vera", "viewer")
	ada := makeUser(t, client, "ada@example.com", "Ada", "admin")
	makeRole(t, client, "reader", "Reader", map[string][]access.Action{"articles": {access.Read}})
	rita := makeUser(t, client, "rita@example.com", "Rita", "reader")
	s := engine.Store(cms)

	th, err := s.StartThread(ctx, edith.Principal(), "articles", id, store.CommentInput{
		Body: "@Vera @Rita @Edith can you check the title?", Path: "title", Mentions: []string{vera.ID, rita.ID, edith.ID},
	})
	if err != nil {
		t.Fatal(err)
	}
	got := rows(t, client, vera.ID)
	if len(got) != 1 || got[0].Kind != notifications.CommentMentioned || got[0].SubjectRecord() != id ||
		got[0].Values()["thread"] != th.ID || got[0].Values()["title"] != "Launch plan" || got[0].ActorName != "Edith" {
		t.Fatalf("Vera's = %+v", got)
	}
	if n := rows(t, client, rita.ID); len(n) != 0 {
		t.Fatalf("Rita, who may not read drafts, got %+v", n)
	}
	if n := rows(t, client, edith.ID); len(n) != 0 {
		t.Fatalf("Edith mentioned herself and got %+v", n)
	}

	// Ada replies: Edith wrote in the thread and Vera was mentioned in it.
	if _, err := s.Reply(ctx, ada.Principal(), "articles", id, th.ID, store.CommentInput{Body: "Looks fine."}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Reply(ctx, ada.Principal(), "articles", id, th.ID, store.CommentInput{Body: "Really."}); err != nil {
		t.Fatal(err)
	}
	for _, u := range []accounts.User{edith, vera} {
		replies := slices.DeleteFunc(rows(t, client, u.ID), func(it notifications.Item) bool { return it.Kind != notifications.CommentReplied })
		if len(replies) != 1 || replies[0].Count != 2 {
			t.Fatalf("%s's replies = %+v", u.Name, replies)
		}
	}
	if n := rows(t, client, ada.ID); len(n) != 0 {
		t.Fatalf("Ada heard of her own replies: %+v", n)
	}

	// A reply that mentions a participant tells them once, as a mention.
	if _, err := s.Reply(ctx, vera.Principal(), "articles", id, th.ID, store.CommentInput{Body: "@Edith ok?", Mentions: []string{edith.ID}}); err != nil {
		t.Fatal(err)
	}
	edithRows := rows(t, client, edith.ID)
	if edithRows[0].Kind != notifications.CommentMentioned || edithRows[0].ActorName != "Vera" {
		t.Fatalf("Edith's newest = %+v", edithRows[0])
	}
	for _, it := range edithRows {
		if it.Kind == notifications.CommentReplied && it.Count != 2 {
			t.Fatalf("the mention also counted as a reply: %+v", it)
		}
	}

	// An edit tells only the people it adds.
	th2, err := s.StartThread(ctx, ada.Principal(), "articles", id, store.CommentInput{Body: "@Vera hi", Mentions: []string{vera.ID}})
	if err != nil {
		t.Fatal(err)
	}
	before := len(rows(t, client, vera.ID))
	if _, err := s.EditComment(ctx, ada.Principal(), "articles", id, th2.ID, store.CommentInput{Body: "@Vera @Edith hi", Mentions: []string{vera.ID, edith.ID}}); err != nil {
		t.Fatal(err)
	}
	if after := len(rows(t, client, vera.ID)); after != before {
		t.Fatalf("Vera was told again of an edit: %d → %d", before, after)
	}
	if rows(t, client, edith.ID)[0].Values()["thread"] != th2.ID {
		t.Fatal("Edith was not told of the mention an edit added")
	}

	// The admin writes the items and links to the thread.
	testkit.SignIn(client, "vera@example.com", testkit.Password)
	res := client.GetJSON("/admin/notifications/recent").AssertOK()
	res.AssertJSONPath("items.0.text", "Ada mentioned you in a comment on Launch plan.").
		AssertJSONPath("items.0.href", "/admin/collections/articles/"+id+"?comment="+th2.ID)
}

// A comment written while events are muted, or in a transaction that rolls
// back, tells nobody.
func TestCommentNotificationsFollowTheCommit(t *testing.T) {
	client, cms, id, _ := commentsApp(t)
	edith := makeUser(t, client, "edith@example.com", "Edith", "editor")
	vera := makeUser(t, client, "vera@example.com", "Vera", "viewer")
	s := engine.Store(cms)
	in := store.CommentInput{Body: "@Vera", Mentions: []string{vera.ID}}
	rollback := errors.New("rolled back")
	err := db.Transaction(client.Context(), func(ctx context.Context) error {
		if _, err := s.StartThread(ctx, edith.Principal(), "articles", id, in); err != nil {
			return err
		}
		return rollback
	})
	if !errors.Is(err, rollback) {
		t.Fatal(err)
	}
	if _, err := s.StartThread(event.Muted(client.Context()), edith.Principal(), "articles", id, in); err != nil {
		t.Fatal(err)
	}
	if n := rows(t, client, vera.ID); len(n) != 0 {
		t.Fatalf("Vera got %+v", n)
	}
}

// The REST API: list, start, reply, edit, resolve, reopen and delete, with
// a token; a guest is refused.
func TestCommentsAPI(t *testing.T) {
	client, _, id, key := commentsApp(t)
	api := client.WithToken(testkit.Token(t, client, "ada@example.com", "admin"))
	base := "/api/v1/articles/" + id + "/comments"

	client.GetJSON(base).AssertUnauthorized()
	api.GetJSON(base).AssertOK().AssertJSONPath("data", []any{})
	res := api.PostJSON(base, map[string]any{"body": "Check", "path": "sections." + key + ".heading", "quote": "Why"}).AssertCreated()
	thread := res.JSON[map[string]any]()["data"].(map[string]any)
	tid := thread["id"].(string)
	res.AssertJSONPath("data.path", "sections."+key+".heading").AssertJSONPath("data.version", float64(1)).
		AssertJSONPath("data.comments.0.author.kind", "token")
	api.PostJSON(base, map[string]any{"body": "Done", "thread_id": tid}).AssertCreated().AssertJSONPath("data.comments.1.body", "Done")
	api.PostJSON(base, map[string]any{"body": ""}).AssertUnprocessable().AssertJSONPath("errors.body.0", "Write a comment.")
	api.PostJSON(base, map[string]any{"body": "x", "colour": "red"}).AssertUnprocessable()
	api.PatchJSON(base+"/"+tid, map[string]any{"body": "Check again"}).AssertOK().AssertJSONPath("data.comments.0.body", "Check again")
	api.PatchJSON(base+"/"+tid, map[string]any{"body": "x", "path": "title"}).AssertUnprocessable()
	api.PostJSON(base+"/"+tid+"/resolve", nil).AssertOK().AssertJSONPath("data.resolved_by.kind", "token")
	api.GetJSON(base+"?status=open").AssertOK().AssertJSONPath("data", []any{})
	api.GetJSON(base + "?status=nope").AssertUnprocessable()
	api.PostJSON(base+"/"+tid+"/reopen", nil).AssertOK().AssertJSONPath("data.resolved_at", nil)
	api.DeleteJSON(base + "/" + tid).AssertNoContent()
	api.GetJSON(base).AssertOK().AssertJSONPath("data", []any{})
	api.PostJSON(base+"/"+tid+"/resolve", nil).AssertNotFound()
}

// The admin's JSON routes answer in the editor's language, list the people
// who may be mentioned (names only, never someone who cannot read the
// document), and Activity shows comments under Reviews.
func TestCommentsInTheAdmin(t *testing.T) {
	client, _, id, _ := commentsApp(t)
	makeUser(t, client, "edith@example.com", "Edith", "editor")
	makeUser(t, client, "vera@example.com", "Vera", "viewer")
	makeRole(t, client, "reader", "Reader", map[string][]access.Action{"articles": {access.Read}})
	makeUser(t, client, "rita@example.com", "Rita", "reader")
	testkit.SignIn(client, "edith@example.com", testkit.Password)
	base := "/admin/collections/articles/" + id + "/comments"

	client.Get("/admin/collections/articles/"+id).AssertOK().AssertProp("document.can.comment.allowed", true)
	people := client.GetJSON("/admin/collections/articles/" + id + "/mentions?q=").AssertOK().JSON[map[string]any]()["people"].([]any)
	var names []string
	for _, p := range people {
		m := p.(map[string]any)
		names = append(names, m["name"].(string))
		if _, ok := m["email"]; ok {
			t.Fatal("the picker shows email addresses")
		}
	}
	if !slices.Equal(names, []string{"Vera"}) {
		t.Fatalf("mentionable = %v (not Edith herself, not Rita who cannot read drafts)", names)
	}

	client.PostJSON(base, map[string]any{"body": ""}).AssertUnprocessable().AssertJSONPath("errors.body.0", "Write a comment.")
	res := client.PostJSON(base, map[string]any{"body": "Title?", "path": "title"}).AssertCreated()
	tid := res.JSON[map[string]any]()["thread"].(map[string]any)["id"].(string)
	client.GetJSON(base).AssertOK().AssertJSONPath("threads.0.id", tid)
	client.PostJSON(base+"/"+tid+"/resolve", nil).AssertOK().AssertJSONPath("thread.resolved_by.name", "Edith")

	// Greek.
	client.PutJSON("/admin/account/language", map[string]any{"language": "el"})
	client.PostJSON(base, map[string]any{"body": " "}).AssertUnprocessable().AssertJSONPath("errors.body.0", "Γράψτε ένα σχόλιο.")

	client.Get("/admin/activity?group=reviews").AssertOK().AssertProp("groups.0.entries.0.event", "comment.updated")
}

// Under preview:own (ADR 0043), who may be mentioned and told is decided
// per record: the picker leaves out a person who cannot open this article,
// a mention of them tells them nothing, and nor does a reply in a thread
// they were mentioned in. On an article of their own they are offered and
// told.
func TestCommentMentionsFollowOwnRecords(t *testing.T) {
	client, cms, id, _ := commentsApp(t)
	ctx := client.Context()
	makeRole(t, client, "contributor", "Contributor", map[string][]access.Action{
		"articles": {access.Read, access.Create, access.Own(access.Update), access.Own(access.Preview)},
	})
	edith := makeUser(t, client, "edith@example.com", "Edith", "editor")
	mary := makeUser(t, client, "mary@example.com", "Mary", "contributor")
	vera := makeUser(t, client, "vera@example.com", "Vera", "viewer")
	s := engine.Store(cms)
	mine, err := s.Create(ctx, mary.Principal(), "articles", map[string]any{"title": "Mary's draft"})
	if err != nil {
		t.Fatal(err)
	}
	maryID := mine["id"].(string)

	if ok, err := s.MayComment(ctx, mary.Principal(), "articles", id); err != nil || ok {
		t.Fatalf("Mary may comment on someone else's article: %v, %v", ok, err)
	}
	if ok, err := s.MayComment(ctx, mary.Principal(), "articles", maryID); err != nil || !ok {
		t.Fatalf("Mary may not comment on her own article: %v, %v", ok, err)
	}

	testkit.SignIn(client, "edith@example.com", testkit.Password)
	people := func(record string) []string {
		t.Helper()
		var names []string
		for _, p := range client.GetJSON("/admin/collections/articles/" + record + "/mentions?q=").AssertOK().JSON[map[string]any]()["people"].([]any) {
			names = append(names, p.(map[string]any)["name"].(string))
		}
		return names
	}
	if got := people(id); !slices.Equal(got, []string{"Vera"}) {
		t.Fatalf("mentionable on Launch plan = %v, want Vera only (Mary cannot open it)", got)
	}
	if got := people(maryID); !slices.Equal(got, []string{"Mary", "Vera"}) {
		t.Fatalf("mentionable on Mary's draft = %v, want Mary and Vera", got)
	}
	client.GetJSON("/admin/collections/articles/0193a6b0-0000-7000-8000-000000000000/mentions?q=").AssertNotFound()

	// A mention of Mary on Launch plan is kept in the text but tells her
	// nothing; a reply in that thread tells her nothing either.
	th, err := s.StartThread(ctx, edith.Principal(), "articles", id, store.CommentInput{Body: "@Mary @Vera look", Mentions: []string{mary.ID, vera.ID}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Reply(ctx, vera.Principal(), "articles", id, th.ID, store.CommentInput{Body: "Done."}); err != nil {
		t.Fatal(err)
	}
	if n := rows(t, client, mary.ID); len(n) != 0 {
		t.Fatalf("Mary, who cannot open Launch plan, got %+v", n)
	}
	if n := rows(t, client, vera.ID); len(n) != 1 {
		t.Fatalf("Vera's = %+v", n)
	}

	// On her own article she is told.
	if _, err := s.StartThread(ctx, edith.Principal(), "articles", maryID, store.CommentInput{Body: "@Mary hi", Mentions: []string{mary.ID}}); err != nil {
		t.Fatal(err)
	}
	if n := rows(t, client, mary.ID); len(n) != 1 || n[0].Kind != notifications.CommentMentioned || n[0].SubjectRecord() != maryID {
		t.Fatalf("Mary's = %+v", n)
	}
}

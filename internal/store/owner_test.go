package store_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"go.laravel.com/db"
	lschema "go.laravel.com/schema"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/internal/testdb"
	"github.com/panniercms/pannier/internal/version"
	"github.com/panniercms/pannier/schema"
)

// Own records (ADR 0043, phase 2): read, update, delete, publish and
// preview granted for the records a user owns only.

const (
	maryID  = "01938a00-0000-7000-8000-00000000000a"
	graceID = "01938a00-0000-7000-8000-00000000000b"
	editID  = "01938a00-0000-7000-8000-00000000000c"
)

var (
	mary  = access.Principal{Kind: access.User, ID: maryID, Name: "Mary", Role: "contributor"}
	grace = access.Principal{Kind: access.User, ID: graceID, Name: "Grace Hopper", Role: "contributor"}
	boss  = access.Principal{Kind: access.User, ID: editID, Name: "Edith", Role: access.Editor}
	// reader reads only its own posts, and nothing else of them.
	reader = access.Principal{Kind: access.User, ID: maryID, Name: "Mary", Role: "reader"}
)

func ownCollections() []*schema.Collection {
	return []*schema.Collection{
		{Name: "posts", Singular: "Post", Drafts: true, Fields: []*schema.Field{
			schema.Text("title", schema.Required),
			schema.Relation("related", "posts"),
			schema.Relations("see_also", "posts"),
		}},
		{Name: "notes", Singular: "Note", Fields: []*schema.Field{
			schema.Text("title", schema.Required),
			schema.Relation("post", "posts"),
		}},
	}
}

// ownRoles: a Contributor that reads every post but changes, deletes and
// publishes its own only (and previews its own drafts); a Reader that reads
// its own posts only; the default Editor, who may do everything.
func ownRoles() []access.RoleDef {
	contributor := access.RoleDef{Name: "contributor", Label: "Contributor", Permissions: map[string][]access.Action{
		"posts": {access.Read, access.Create, access.Own(access.Update), access.Own(access.Delete), access.Own(access.Publish), access.Own(access.Preview)},
		"notes": {access.Read, access.Create, access.Own(access.Update)},
	}}
	reader := access.RoleDef{Name: "reader", Label: "Reader", Permissions: map[string][]access.Action{
		"posts": {access.Own(access.Read), access.Own(access.Preview)},
		"notes": {access.Read},
	}}
	// keeper reads and changes its own posts only.
	keeper := access.RoleDef{Name: "keeper", Label: "Keeper", Permissions: map[string][]access.Action{
		"posts": {access.Own(access.Read), access.Own(access.Update), access.Own(access.Preview)},
	}}
	return append(access.DefaultRoles(), contributor, reader, keeper, access.PublicRole())
}

// people looks the test's users up by ID, for the names in reasons.
func people(_ context.Context, kind access.PrincipalKind, id string) (access.Principal, error) {
	for _, p := range []access.Principal{mary, grace, boss} {
		if p.ID == id {
			if kind == access.User {
				p.Role = map[string]access.Role{maryID: "contributor", graceID: "contributor", editID: access.Editor}[id]
			}
			return p, nil
		}
	}
	return access.Principal{}, store.ErrNotFound
}

type ownFixture struct {
	ctx   context.Context
	s     *store.Store
	c     *clock
	marys []string
	grace string
}

func setupOwn(t *testing.T) ownFixture {
	t.Helper()
	reg, err := schema.NewRegistry(ownCollections()...)
	if err != nil {
		t.Fatal(err)
	}
	ctx := testdb.Open(t, version.Migration, version.CauseMigration, store.ScheduleMigration, store.ScheduleErrorTextMigration, store.MediaMigration, store.MediaLocalesMigration,
		store.ReferencesMigration, store.SchemaMigration, store.MediaFocalMigration, store.MediaFoldersMigration, store.PathsMigration, store.CommentMigration)
	plan, err := store.PlanMigration(ctx, reg)
	if err != nil {
		t.Fatal(err)
	}
	if err := plan.Apply(ctx, false); err != nil {
		t.Fatal(err)
	}
	c := &clock{now: time.Date(2026, 12, 20, 9, 0, 0, 0, time.UTC)}
	s := store.New(reg, store.WithAuthorizer(access.NewPolicy(ownRoles()...)), store.WithPrincipals(people), store.WithClock(c.Now))
	fx := ownFixture{ctx: ctx, s: s, c: c}
	for i := range 3 {
		r, err := s.Create(ctx, mary, "posts", map[string]any{"title": fmt.Sprintf("Mary %d", i), "_publish": true})
		if err != nil {
			t.Fatal(err)
		}
		fx.marys = append(fx.marys, r["id"].(string))
	}
	r, err := s.Create(ctx, grace, "posts", map[string]any{"title": "Grace's", "related": fx.marys[0], "_publish": true})
	if err != nil {
		t.Fatal(err)
	}
	fx.grace = r["id"].(string)
	return fx
}

func isDenied(err error, want string) bool {
	var denied *store.DeniedError
	return errors.As(err, &denied) && (want == "" || denied.Decision.Reason == want)
}

func TestOwnGrantsFailClosed(t *testing.T) {
	role := access.RoleDef{Name: "c", Label: "C", Permissions: map[string][]access.Action{
		"posts":  {access.Read, access.Own(access.Update), "update:mine"},
		"*":      {access.Own(access.Delete)},
		"@media": {access.Own(access.Read)},
	}}.Normalize()
	if role.Allows(access.Update, "posts") || role.Allows(access.Delete, "posts") {
		t.Fatal("an own grant must not allow the action on every record")
	}
	if got := role.Reaches(access.Update, "posts"); got != access.ReachOwn {
		t.Errorf("update reaches %v, want own", got)
	}
	if got := role.Reaches(access.Delete, "notes"); got != access.ReachOwn {
		t.Errorf("delete:own on * reaches %v on notes, want own", got)
	}
	if _, kept := role.Permissions["@media"]; kept {
		t.Errorf("own grants on @media are dropped, got %v", role.Permissions["@media"])
	}
	if got := fmt.Sprint(role.Permissions["posts"]); got != "[read update:own]" {
		t.Errorf("posts = %s: unknown actions are dropped", got)
	}
	wider := access.RoleDef{Permissions: map[string][]access.Action{"posts": {access.Update, access.Own(access.Update)}}}.Normalize()
	if got := fmt.Sprint(wider.Permissions["posts"]); got != "[update]" {
		t.Errorf("the wider grant wins: %s", got)
	}
	public := access.RoleDef{Name: access.Public, Permissions: map[string][]access.Action{"posts": {access.Read, access.Own(access.Read)}}}.Normalize()
	if got := fmt.Sprint(public.Permissions["posts"]); got != "[read]" {
		t.Errorf("Public holds no own grants: %s", got)
	}
	// Covers: update covers update:own, not the other way round.
	all := access.RoleDef{Permissions: map[string][]access.Action{"posts": {access.Update}}}
	own := access.RoleDef{Permissions: map[string][]access.Action{"posts": {access.Own(access.Update)}}}
	if !all.Covers(own) || own.Covers(all) || !own.Covers(own) {
		t.Error("Covers: update covers update:own and not the reverse")
	}
	// Code that knows only Decide refuses.
	policy := access.NewPolicy(ownRoles()...)
	if d := policy.Decide(context.Background(), mary, access.Update, "posts"); d.Allowed {
		t.Errorf("Decide allows update for an own grant: %s", d.Reason)
	}
	if d := policy.DecideOwn(mary, access.Update, "posts"); !d.Allowed || d.Reason != "The Contributor role may update only posts they own." {
		t.Errorf("DecideOwn = %+v", d)
	}
	// A token acts for its user; scopes narrow all to own, never the reverse.
	token := access.Principal{Kind: access.Token, ID: "t1", Role: access.Editor, User: maryID,
		Scopes: &access.Scopes{Permissions: map[string][]access.Action{"posts": {access.Read, access.Own(access.Update)}}}}
	if d := access.Scoped(policy).Decide(context.Background(), token, access.Update, "posts"); d.Allowed {
		t.Error("a token scoped to update:own may not update every post")
	}
	if d := policy.DecideOwn(token, access.Update, "posts"); !d.Allowed {
		t.Errorf("a token scoped to update:own may update its user's posts: %s", d.Reason)
	}
	if access.Owns(token) != "user:"+maryID {
		t.Errorf("a token owns as its user, got %q", access.Owns(token))
	}
}

func TestReadOwnListsCountsAndRefuses(t *testing.T) {
	fx := setupOwn(t)
	ctx, s := fx.ctx, fx.s

	page, err := s.List(ctx, reader, "posts", store.ListOptions{Limit: 2})
	if err != nil {
		t.Fatal(err)
	}
	if page.Total != 3 || len(page.Items) != 2 {
		t.Fatalf("total %d, items %d: want only Mary's 3, two to a page", page.Total, len(page.Items))
	}
	next, err := s.List(ctx, reader, "posts", store.ListOptions{Limit: 2, Offset: 2})
	if err != nil || len(next.Items) != 1 || next.Total != 3 {
		t.Fatalf("second page %v, %v", next, err)
	}
	for _, r := range append(page.Items, next.Items...) {
		if r[schema.OwnerKey] != "user:"+maryID {
			t.Errorf("listed %v owned by %v", r["title"], r[schema.OwnerKey])
		}
	}
	drafts, err := s.List(ctx, reader, "posts", store.ListOptions{Draft: true})
	if err != nil || drafts.Total != 3 {
		t.Fatalf("working copies: %v, %v", drafts.Total, err)
	}
	// Someone else's record is a 404, as one that does not exist.
	if _, err := s.Get(ctx, reader, "posts", fx.grace); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("Get of another's post = %v, want not found", err)
	}
	if _, err := s.History(ctx, reader, "posts", fx.grace); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("History of another's post = %v, want not found", err)
	}
	if _, err := s.GetVersion(ctx, reader, "posts", fx.grace, 1); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("GetVersion of another's post = %v, want not found", err)
	}
	if _, err := s.Get(ctx, reader, "posts", fx.marys[0]); err != nil {
		t.Errorf("Get of own post: %v", err)
	}
	// A write to a record the caller cannot even read is a 404 too, which
	// names nobody.
	keeper := access.Principal{Kind: access.User, ID: maryID, Name: "Mary", Role: "keeper"}
	if _, err := s.Update(ctx, keeper, "posts", fx.grace, map[string]any{"title": "x"}); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("update of an unreadable post = %v, want not found", err)
	}
	if _, err := s.Update(ctx, keeper, "posts", fx.marys[0], map[string]any{"title": "Kept"}); err != nil {
		t.Errorf("update of own post: %v", err)
	}
	// Activity shows only own records.
	activity, err := s.Activity(ctx, reader, 50)
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range activity {
		if v.Subject == "posts" && v.SubjectID == fx.grace {
			t.Errorf("Activity shows another's post")
		}
	}
	// A relation to a record the reader cannot reach keeps its ID,
	// unexpanded; filters through it see reachable records only.
	notes, err := s.Create(ctx, boss, "notes", map[string]any{"title": "N", "post": fx.grace})
	if err != nil {
		t.Fatal(err)
	}
	got, err := s.Get(ctx, reader, "notes", notes["id"].(string), store.ReadOptions{Expand: []string{"post"}})
	if err != nil || got["post"] != fx.grace {
		t.Errorf("expanded unreachable post = %#v, %v; want its ID", got["post"], err)
	}
	filtered, err := s.List(ctx, reader, "notes", store.ListOptions{Filters: []store.Filter{{Path: "post.title", Values: []string{"Grace's"}}}})
	if err != nil || filtered.Total != 0 {
		t.Errorf("filter through an unreachable post matched %d, %v", filtered.Total, err)
	}
	// Used by of someone else's record is not found either.
	if _, err := s.UsedBy(ctx, reader, "posts", fx.grace, 10); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("UsedBy of another's post = %v", err)
	}
}

func TestOwnerFilterAndSort(t *testing.T) {
	fx := setupOwn(t)
	ctx, s := fx.ctx, fx.s
	page, err := s.List(ctx, grace, "posts", store.ListOptions{Filters: []store.Filter{{Path: schema.OwnerKey, Values: []string{"me"}}}})
	if err != nil || page.Total != 1 || page.Items[0]["id"] != fx.grace {
		t.Fatalf("filter[_owner]=me: %v, %v", page.Total, err)
	}
	page, err = s.List(ctx, boss, "posts", store.ListOptions{Filters: []store.Filter{{Path: schema.OwnerKey, Op: "in", Values: []string{maryID, "user:" + graceID}}}})
	if err != nil || page.Total != 4 {
		t.Fatalf("filter[_owner][in]: %v, %v", page.Total, err)
	}
	page, err = s.List(ctx, boss, "posts", store.ListOptions{Filters: []store.Filter{{Path: schema.OwnerKey, Op: "null", Values: []string{"true"}}}})
	if err != nil || page.Total != 0 {
		t.Fatalf("filter[_owner][null]: %v, %v", page.Total, err)
	}
	_, err = s.List(ctx, boss, "posts", store.ListOptions{Sort: schema.OwnerKey})
	assertInvalid(t, err, "sort", "Records cannot be sorted by _owner.")
	_, err = s.List(ctx, access.GuestPrincipal(), "posts", store.ListOptions{Filters: []store.Filter{{Path: schema.OwnerKey, Values: []string{"me"}}}})
	if err == nil {
		t.Error("a guest may not filter by _owner")
	}
}

func TestUpdateOwnRefusesWithReason(t *testing.T) {
	fx := setupOwn(t)
	ctx, s := fx.ctx, fx.s
	_, err := s.Update(ctx, mary, "posts", fx.grace, map[string]any{"title": "Mine now"})
	if !isDenied(err, "The Contributor role may update only posts they own; Grace Hopper owns this one.") {
		t.Fatalf("update of another's post = %v", err)
	}
	if err := s.Delete(ctx, mary, "posts", fx.grace); !isDenied(err, "The Contributor role may delete only posts they own; Grace Hopper owns this one.") {
		t.Fatalf("delete of another's post = %v", err)
	}
	if _, err := s.Unpublish(ctx, mary, "posts", fx.grace); !isDenied(err, "The Contributor role may publish only posts they own; Grace Hopper owns this one.") {
		t.Fatalf("unpublish of another's post = %v", err)
	}
	if _, err := s.Update(ctx, mary, "posts", fx.marys[0], map[string]any{"title": "Changed", "_publish": true}); err != nil {
		t.Fatalf("update and publish of own post: %v", err)
	}
	// _owner is read-only under own grants: the stored value sent back is
	// fine, a new one refused.
	if _, err := s.Update(ctx, mary, "posts", fx.marys[0], map[string]any{schema.OwnerKey: "user:" + maryID, "title": "Same owner"}); err != nil {
		t.Fatalf("sending the owner back: %v", err)
	}
	_, err = s.Update(ctx, mary, "posts", fx.marys[0], map[string]any{schema.OwnerKey: graceID})
	if !isDenied(err, "The Contributor role may not change who owns posts: that needs permission to update all of them.") {
		t.Fatalf("giving a post away = %v", err)
	}
	if err := s.Delete(ctx, mary, "posts", fx.marys[2]); err != nil {
		t.Fatalf("delete of own published post: %v", err)
	}
}

func TestOwnerChangeAndTransfer(t *testing.T) {
	fx := setupOwn(t)
	ctx, s := fx.ctx, fx.s
	// An Editor (update on every record) gives a post to Grace.
	if _, err := s.Update(ctx, boss, "posts", fx.marys[0], map[string]any{schema.OwnerKey: graceID}); err != nil {
		t.Fatal(err)
	}
	history, err := s.History(ctx, boss, "posts", fx.marys[0])
	if err != nil || fmt.Sprint(history[0].Changed) != "[_owner]" {
		t.Fatalf("the transfer is a version of its own: %v, %v", history[0].Changed, err)
	}
	working, _ := s.Get(ctx, boss, "posts", fx.marys[0], store.ReadOptions{Draft: true})
	published, _ := s.Get(ctx, boss, "posts", fx.marys[0])
	if working[schema.OwnerKey] != "user:"+graceID || published[schema.OwnerKey] != "user:"+graceID {
		t.Fatalf("working %v and published %v must agree", working[schema.OwnerKey], published[schema.OwnerKey])
	}
	// Restoring an older version keeps the owner.
	if _, err := s.Restore(ctx, boss, "posts", fx.marys[0], 1); err != nil {
		t.Fatal(err)
	}
	if r, _ := s.Get(ctx, boss, "posts", fx.marys[0], store.ReadOptions{Draft: true}); r[schema.OwnerKey] != "user:"+graceID {
		t.Errorf("restore changed the owner to %v", r[schema.OwnerKey])
	}

	// Transfer every record of Mary's to nobody; a Contributor may not.
	if moved, err := s.TransferRecords(ctx, mary, maryID, graceID); err != nil || moved.Total() != 0 || moved.Left["posts"] != 2 {
		t.Fatalf("a contributor's transfer moved %v (left %v), %v", moved.Moved, moved.Left, err)
	}
	moved, err := s.TransferRecords(ctx, boss, maryID, "")
	if err != nil || moved.Moved["posts"] != 2 {
		t.Fatalf("transfer = %+v, %v", moved, err)
	}
	if r, _ := s.Get(ctx, boss, "posts", fx.marys[1]); r[schema.OwnerKey] != nil {
		t.Errorf("transferred to nobody, owner %v", r[schema.OwnerKey])
	}
	if _, err := s.Update(ctx, mary, "posts", fx.marys[1], map[string]any{"title": "x"}); !isDenied(err, "The Contributor role may update only posts they own; nobody owns this one.") {
		t.Errorf("after the transfer: %v", err)
	}
	h, _ := s.History(ctx, boss, "posts", fx.marys[1])
	if h[0].ChangesetID == "" {
		t.Error("a transfer is one changeset")
	}
}

func TestScheduleAfterTransferFails(t *testing.T) {
	fx := setupOwn(t)
	ctx, s, c := fx.ctx, fx.s, fx.c
	if _, err := s.Update(ctx, mary, "posts", fx.marys[1], map[string]any{"title": "Next"}); err != nil {
		t.Fatal(err)
	}
	when := c.now.Add(time.Hour)
	if _, err := s.SetSchedule(ctx, mary, "posts", fx.marys[1], store.ScheduleInput{PublishAt: &when}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetSchedule(ctx, mary, "posts", fx.grace, store.ScheduleInput{PublishAt: &when}); !isDenied(err, "") {
		t.Fatalf("scheduling another's post = %v", err)
	}
	if _, err := s.Update(ctx, boss, "posts", fx.marys[1], map[string]any{schema.OwnerKey: graceID}); err != nil {
		t.Fatal(err)
	}
	c.now = c.now.Add(2 * time.Hour)
	result, err := s.PublishDue(ctx, c.now)
	if err != nil || len(result.Failed) != 1 {
		t.Fatalf("due: %+v, %v", result, err)
	}
	want := "The Contributor role may publish only posts they own; Grace Hopper owns this one."
	if !strings.Contains(result.Failed[0].Error, want) {
		t.Errorf("failure %q, want it to say %q", result.Failed[0].Error, want)
	}
}

func TestOwnerMigration(t *testing.T) {
	ctx := testdb.Open(t, version.Migration, version.CauseMigration, store.SchemaMigration)
	tokens := "pannier_tokens"
	if err := lschema.Create(ctx, tokens, func(t *lschema.Blueprint) {
		t.UUID("id").Primary()
		t.UUID("user_id")
	}); err != nil {
		t.Fatal(err)
	}
	if err := lschema.Create(ctx, "items", func(t *lschema.Blueprint) {
		t.UUID("id").Primary()
		t.BigInteger("version")
		t.Timestamp("created_at")
		t.Timestamp("updated_at")
		t.String("created_by").Length(100).Nullable()
		t.String("updated_by").Length(100).Nullable()
		t.String("name").Length(255).Nullable()
	}); err != nil {
		t.Fatal(err)
	}
	live, revoked := "01938a00-0000-7000-8000-0000000000f1", "01938a00-0000-7000-8000-0000000000f2"
	if err := db.Table(tokens).Insert(ctx, db.Values{"id": live, "user_id": graceID}); err != nil {
		t.Fatal(err)
	}
	// A revoked token's row is gone; its create version names its user.
	if err := db.Transaction(ctx, func(ctx context.Context) error {
		_, err := version.Append(ctx, boss, tokens, revoked, version.Created, []string{"user_id"}, map[string]any{"id": revoked, "user_id": editID})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	for i, by := range []any{"user:" + maryID, "user:" + maryID, "token:" + live, "token:" + revoked, "system", "token:01938a00-0000-7000-8000-0000000000ff", nil} {
		if err := db.Table("items").Insert(ctx, db.Values{
			"id": fmt.Sprintf("01938a00-0000-7000-8000-%012d", i+1), "version": 1, "name": fmt.Sprint(i),
			"created_at": now, "updated_at": now, "created_by": by,
		}); err != nil {
			t.Fatal(err)
		}
	}
	reg, err := schema.NewRegistry(&schema.Collection{Name: "items", Fields: []*schema.Field{schema.Text("name")}})
	if err != nil {
		t.Fatal(err)
	}
	plan, err := store.PlanMigration(ctx, reg)
	if err != nil {
		t.Fatal(err)
	}
	want := "[safe] Add column items._owner (who owns each record), indexed: 2 record(s) owned by the user who created them, 1 by the user of the token that did, 1 by the user of a revoked token, 3 without owner (made by the system or an unknown token)"
	if !strings.Contains(plan.String(), want) {
		t.Fatalf("the dry run counts each kind:\n%s", plan)
	}
	if err := plan.Apply(ctx, false); err != nil {
		t.Fatal(err)
	}
	var rows []struct {
		Name  string  `db:"name"`
		Owner *string `db:"_owner"`
	}
	if err := db.Table("items").Select("name", "_owner").OrderBy("name").GetInto(ctx, &rows); err != nil {
		t.Fatal(err)
	}
	wants := []string{"user:" + maryID, "user:" + maryID, "user:" + graceID, "user:" + editID, "", "", ""}
	for i, r := range rows {
		got := ""
		if r.Owner != nil {
			got = *r.Owner
		}
		if got != wants[i] {
			t.Errorf("record %s: owner %q, want %q", r.Name, got, wants[i])
		}
	}
	if again, _ := store.PlanMigration(ctx, reg); !again.Empty() {
		t.Fatalf("plan should be empty after applying:\n%s", again)
	}
}

func TestOwnerQueryUsesTheIndex(t *testing.T) {
	fx := setupOwn(t)
	ctx := fx.ctx
	var plan []string
	switch db.From(ctx).Dialect() {
	case db.SQLite:
		var rows []struct {
			Detail string `db:"detail"`
		}
		if err := db.SelectInto(ctx, &rows, `explain query plan select "id" from "posts" where "posts"."_owner" = ? order by "created_at" desc`, "user:"+maryID); err != nil {
			t.Fatal(err)
		}
		for _, r := range rows {
			plan = append(plan, r.Detail)
		}
	default:
		err := db.Transaction(ctx, func(ctx context.Context) error {
			if _, err := db.Exec(ctx, "set local enable_seqscan = off"); err != nil {
				return err
			}
			var rows []struct {
				Plan string `db:"QUERY PLAN"`
			}
			if err := db.SelectInto(ctx, &rows, `explain select "id" from "posts" where "posts"."_owner" = ? order by "created_at" desc`, "user:"+maryID); err != nil {
				return err
			}
			for _, r := range rows {
				plan = append(plan, r.Plan)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if joined := strings.Join(plan, "\n"); !strings.Contains(joined, "_owner_index") {
		t.Errorf("the query does not use the index on _owner:\n%s", joined)
	}
}

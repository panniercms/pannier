package store_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/i18n"
	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/internal/testdb"
	"github.com/panniercms/pannier/internal/version"
	"github.com/panniercms/pannier/schema"
)

// Field rules (ADR 0043, phase 1): per role, a field is editable,
// read-only or hidden, on every path through the store.

var (
	quoteBlock = &schema.Block{Name: "quote", Fields: []*schema.Field{schema.Text("text"), schema.Text("source")}}
	plainBlock = &schema.Block{Name: "plain", Fields: []*schema.Field{schema.Text("text"), schema.Text("source")}}
)

func fieldCollections(drafts bool) []*schema.Collection {
	return []*schema.Collection{
		{Name: "people", Singular: "Person", Fields: []*schema.Field{
			schema.Text("name", schema.Required), schema.Email("email"),
		}},
		{Name: "items", Singular: "Item", Drafts: drafts, Fields: []*schema.Field{
			schema.Text("title", schema.Required),
			schema.Slug("slug", "title"),
			schema.Text("code", schema.Required),
			schema.Text("internal", schema.Label("Internal notes")),
			schema.Integer("cost"),
			schema.Select("kind", []string{"a", "b"}, schema.Default("a")),
			schema.Text("detail", schema.When(schema.Eq("kind", "b"))),
			schema.Group("sections", []*schema.Field{schema.Text("heading"), schema.Text("note"), schema.Text("caption")}),
			schema.Blocks("body", []*schema.Block{quoteBlock, plainBlock}),
			schema.Relation("owner", "people"),
		}},
	}
}

// fieldRoles are the default roles, an Author whose field rules restrict
// items and people, and a Public role that reads both.
func fieldRoles(publicHides access.FieldRules) []access.RoleDef {
	author := access.RoleDef{
		Name: "author", Label: "Author",
		Permissions: map[string][]access.Action{
			"items":  {access.Read, access.Create, access.Update, access.Delete, access.Publish, access.Preview},
			"people": {access.Read},
		},
		Fields: map[string]access.FieldRules{
			"items": {
				"internal": access.FieldHidden, "slug": access.FieldReadOnly, "detail": access.FieldReadOnly,
				"sections.note": access.FieldHidden, "sections.caption": access.FieldReadOnly,
				"body.quote.source": access.FieldHidden,
			},
			"people": {"email": access.FieldHidden},
		},
	}
	public := access.PublicRole()
	public.Permissions = map[string][]access.Action{"items": {access.Read}, "people": {access.Read}}
	public.Fields = map[string]access.FieldRules{"people": {"email": access.FieldHidden}}
	if publicHides != nil {
		public.Fields["items"] = publicHides
	}
	return append(access.DefaultRoles(), author, public)
}

var authorP = access.Principal{Kind: access.User, ID: "u9", Name: "Mary", Role: "author"}

type fieldsFixture struct {
	ctx    context.Context
	s      *store.Store
	person string
	item   string
}

func setupFields(t *testing.T, drafts bool, publicHides access.FieldRules) fieldsFixture {
	t.Helper()
	reg, err := schema.NewRegistry(fieldCollections(drafts)...)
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
	s := store.New(reg, store.WithAuthorizer(access.NewPolicy(fieldRoles(publicHides)...)))
	person, err := s.Create(ctx, admin, "people", map[string]any{"name": "Ada", "email": "ada@example.com"})
	if err != nil {
		t.Fatal(err)
	}
	item, err := s.Create(ctx, admin, "items", map[string]any{
		"title": "First", "code": "C1", "internal": "secret", "cost": 5, "kind": "b", "detail": "d1",
		"owner": person["id"],
		"sections": []any{
			map[string]any{"_key": "aaaaaaaa", "heading": "H1", "note": "n1", "caption": "c1"},
			map[string]any{"_key": "bbbbbbbb", "heading": "H2", "note": "n2", "caption": "c2"},
		},
		"body": []any{
			map[string]any{"_key": "qqqqqqqq", "_type": "quote", "text": "q", "source": "s1"},
			map[string]any{"_key": "pppppppp", "_type": "plain", "text": "p", "source": "kept"},
		},
		"_publish": drafts,
	})
	if err != nil {
		t.Fatal(err)
	}
	return fieldsFixture{ctx: ctx, s: s, person: person["id"].(string), item: item["id"].(string)}
}

// checkHidden fails unless r leaves out what the Author role hides, inside
// items too, and keeps the rest.
func checkHidden(t *testing.T, where string, r store.Record) {
	t.Helper()
	if _, has := r["internal"]; has {
		t.Errorf("%s: internal = %v, want absent", where, r["internal"])
	}
	if r["slug"] != "first" || r["code"] != "C1" {
		t.Errorf("%s: slug %v, code %v", where, r["slug"], r["code"])
	}
	for _, item := range itemsOf(r["sections"]) {
		if _, has := item["note"]; has {
			t.Errorf("%s: section %v keeps note", where, item)
		}
		if item["_key"] == nil || item["caption"] == nil {
			t.Errorf("%s: section %v lost _key or caption", where, item)
		}
	}
	for _, item := range itemsOf(r["body"]) {
		_, has := item["source"]
		if want := item["_type"] == "plain"; has != want {
			t.Errorf("%s: %s block keeps source = %v, want %v", where, item["_type"], has, want)
		}
	}
}

func itemsOf(v any) []map[string]any {
	switch items := v.(type) {
	case []map[string]any:
		return items
	case []any:
		var out []map[string]any
		for _, it := range items {
			if m, ok := it.(map[string]any); ok {
				out = append(out, m)
			}
		}
		return out
	}
	return nil
}

func TestFieldRulesHideFromReads(t *testing.T) {
	for _, drafts := range []bool{false, true} {
		fx := setupFields(t, drafts, everyHidden)
		read := store.ReadOptions{Draft: drafts}
		got, err := fx.s.Get(fx.ctx, authorP, "items", fx.item, read)
		if err != nil {
			t.Fatal(err)
		}
		checkHidden(t, "get", got)
		page, err := fx.s.List(fx.ctx, authorP, "items", store.ListOptions{Draft: drafts})
		if err != nil {
			t.Fatal(err)
		}
		checkHidden(t, "list", page.Items[0])

		// An expanded relation follows the target's rules.
		page, err = fx.s.List(fx.ctx, authorP, "items", store.ListOptions{Draft: drafts, Expand: []string{"owner"}})
		if err != nil {
			t.Fatal(err)
		}
		if owner := page.Items[0]["owner"].(store.Record); owner["email"] != nil || owner["name"] != "Ada" {
			t.Errorf("expanded owner = %v", owner)
		}

		// History, versions and Activity leave hidden values out.
		history, err := fx.s.History(fx.ctx, authorP, "items", fx.item)
		if err != nil {
			t.Fatal(err)
		}
		for _, v := range history {
			checkHidden(t, "history", v.Snapshot)
		}
		old, err := fx.s.GetVersion(fx.ctx, authorP, "items", fx.item, 1)
		if err != nil {
			t.Fatal(err)
		}
		checkHidden(t, "version", old)
		activity, err := fx.s.Activity(fx.ctx, authorP, 10)
		if err != nil {
			t.Fatal(err)
		}
		for _, v := range activity {
			if v.Subject == "items" {
				checkHidden(t, "activity", v.Snapshot)
			}
		}

		// The administrator sees everything.
		whole, err := fx.s.Get(fx.ctx, admin, "items", fx.item, read)
		if err != nil {
			t.Fatal(err)
		}
		if whole["internal"] != "secret" || itemsOf(whole["sections"])[0]["note"] != "n1" {
			t.Errorf("admin reads %v", whole)
		}
	}
}

// A hidden field answers a filter, a sort, fields and expand exactly like a
// field that does not exist: the same message under the same key, but for
// the name.
func TestHiddenFieldsAnswerLikeUnknownOnes(t *testing.T) {
	fx := setupFields(t, false, everyHidden)
	problem := func(collection string, opts store.ListOptions) map[string][]string {
		t.Helper()
		_, err := fx.s.List(fx.ctx, authorP, collection, opts)
		var invalid *store.InvalidError
		if !errors.As(err, &invalid) {
			t.Fatalf("%+v: got %v, want an InvalidError", opts, err)
		}
		out := map[string][]string{}
		for _, e := range invalid.Errors {
			out[e.Field] = e.Messages
		}
		return out
	}
	same := func(hidden, unknown map[string][]string, name, nope string) {
		t.Helper()
		if len(hidden) != len(unknown) {
			t.Fatalf("hidden %v, unknown %v", hidden, unknown)
		}
		for key, messages := range unknown {
			got := hidden[strings.ReplaceAll(key, nope, name)]
			want := strings.ReplaceAll(strings.Join(messages, "|"), nope, name)
			if strings.Join(got, "|") != want {
				t.Errorf("%s: hidden says %q, unknown %q", key, got, want)
			}
		}
	}
	for _, tc := range []struct {
		collection, name, nope string
		opts                   func(name string) store.ListOptions
	}{
		{"items", "internal", "nopenope", func(n string) store.ListOptions { return store.ListOptions{Filters: []store.Filter{f(n, "", "x")}} }},
		{"items", "internal", "nopenope", func(n string) store.ListOptions {
			return store.ListOptions{Filters: []store.Filter{f(n, "null", "true")}}
		}},
		{"items", "internal", "nopenope", func(n string) store.ListOptions { return store.ListOptions{Sort: "-" + n} }},
		{"items", "internal", "nopenope", func(n string) store.ListOptions { return store.ListOptions{Fields: []string{"title", n}} }},
		{"items", "email", "nopen", func(n string) store.ListOptions {
			return store.ListOptions{Filters: []store.Filter{f("owner."+n, "", "x")}}
		}},
		{"items", "email", "nopen", func(n string) store.ListOptions {
			return store.ListOptions{Expand: []string{"owner"}, Fields: []string{"owner." + n}}
		}},
		{"items", "note", "nope", func(n string) store.ListOptions { return store.ListOptions{Expand: []string{"sections." + n}} }},
		{"people", "email", "nopen", func(n string) store.ListOptions { return store.ListOptions{Filters: []store.Filter{f(n, "", "x")}} }},
	} {
		same(problem(tc.collection, tc.opts(tc.name)), problem(tc.collection, tc.opts(tc.nope)), tc.name, tc.nope)
	}
	// The administrator may filter and sort by it.
	if _, err := fx.s.List(fx.ctx, admin, "items", store.ListOptions{Sort: "internal", Filters: []store.Filter{f("internal", "", "secret")}}); err != nil {
		t.Fatal(err)
	}
}

func deniedReason(t *testing.T, err error) string {
	t.Helper()
	var denied *store.DeniedError
	if !errors.As(err, &denied) {
		t.Fatalf("got %v, want a DeniedError", err)
	}
	return denied.Decision.Reason
}

// everyHidden is what the Public role hides in tests where the Author's
// hidden fields must be hidden from it in published reads too.
var everyHidden = access.FieldRules{"internal": access.FieldHidden, "sections.note": access.FieldHidden, "body.quote.source": access.FieldHidden}

func TestFieldRulesRefuseWrites(t *testing.T) {
	fx := setupFields(t, false, everyHidden)
	current, err := fx.s.Get(fx.ctx, authorP, "items", fx.item)
	if err != nil {
		t.Fatal(err)
	}

	// A read-only value that changes is refused with the reason; the
	// stored value sent back is accepted, so GET then PATCH works.
	if got := deniedReason(t, fxUpdate(fx, map[string]any{"slug": "other"})); got != "The Author role may read Slug but not change it." {
		t.Errorf("slug: %q", got)
	}
	whole := map[string]any{}
	for k, v := range current {
		if !strings.HasPrefix(k, "_") && k != "id" {
			whole[k] = v
		}
	}
	whole["title"] = "First again"
	if _, err := fx.s.Update(fx.ctx, authorP, "items", fx.item, whole); err != nil {
		t.Fatalf("the record as read, sent back: %v", err)
	}

	// Any value for a hidden field is refused, null included.
	for _, v := range []any{"other", "secret", nil} {
		if got := deniedReason(t, fxUpdate(fx, map[string]any{"internal": v})); got != "The Author role may not change Internal notes." {
			t.Errorf("internal = %v: %q", v, got)
		}
	}

	// Items: hidden sub-fields are kept by _key; sending one is refused;
	// a read-only sub-field may not change; a new item gets defaults;
	// items may be reordered and removed.
	sections := []any{
		map[string]any{"_key": "bbbbbbbb", "heading": "H2 edited", "caption": "c2"},
		map[string]any{"_key": "cccccccc", "heading": "H3"},
	}
	if _, err := fx.s.Update(fx.ctx, authorP, "items", fx.item, map[string]any{"sections": sections}); err != nil {
		t.Fatal(err)
	}
	stored, err := fx.s.Get(fx.ctx, admin, "items", fx.item)
	if err != nil {
		t.Fatal(err)
	}
	got := itemsOf(stored["sections"])
	if len(got) != 2 || got[0]["note"] != "n2" || got[0]["heading"] != "H2 edited" || got[1]["note"] != nil {
		t.Errorf("sections = %v", got)
	}
	if stored["internal"] != "secret" || stored["slug"] != "first" {
		t.Errorf("stored = %v", stored)
	}
	for _, tc := range []struct {
		item map[string]any
		want string
	}{
		{map[string]any{"_key": "bbbbbbbb", "heading": "H2", "note": "n2"}, "The Author role may not change Note."},
		{map[string]any{"_key": "bbbbbbbb", "heading": "H2", "caption": "new"}, "The Author role may read Caption but not change it."},
		{map[string]any{"_key": "dddddddd", "heading": "H4", "caption": "set"}, "The Author role may read Caption but not change it."},
	} {
		if got := deniedReason(t, fxUpdate(fx, map[string]any{"sections": []any{tc.item}})); got != tc.want {
			t.Errorf("%v: %q, want %q", tc.item, got, tc.want)
		}
	}
	body := []any{
		map[string]any{"_key": "pppppppp", "_type": "plain", "text": "p", "source": "changed"},
		map[string]any{"_key": "qqqqqqqq", "_type": "quote", "text": "q2"},
	}
	if _, err := fx.s.Update(fx.ctx, authorP, "items", fx.item, map[string]any{"body": body}); err != nil {
		t.Fatal(err)
	}
	stored, _ = fx.s.Get(fx.ctx, admin, "items", fx.item)
	if b := itemsOf(stored["body"]); len(b) != 2 || b[0]["source"] != "changed" || b[1]["source"] != "s1" || b[1]["text"] != "q2" {
		t.Errorf("body = %v", b)
	}

	// Create: locked fields take their defaults; giving them is refused.
	made, err := fx.s.Create(fx.ctx, authorP, "items", map[string]any{"title": "Second", "code": "C2"})
	if err != nil {
		t.Fatal(err)
	}
	if made["slug"] != "second" {
		t.Errorf("a read-only slug is still made from the title: %v", made["slug"])
	}
	if _, has := made["internal"]; has {
		t.Errorf("a write returns what the role hides: %v", made)
	}

	// A hidden field that the site shows anyway (Public reads it) may be
	// sent back as it is, as a read-only one: it is no secret.
	shown := setupFields(t, false, nil)
	if _, err := shown.s.Update(shown.ctx, authorP, "items", shown.item, map[string]any{"internal": "secret", "title": "x"}); err != nil {
		t.Errorf("the shown value sent back: %v", err)
	}
	if got := deniedReason(t, fxUpdate(shown, map[string]any{"internal": "other"})); got != "The Author role may not change Internal notes." {
		t.Errorf("a shown hidden field changed: %q", got)
	}
	if got := deniedReason(t, func() error {
		_, err := fx.s.Create(fx.ctx, authorP, "items", map[string]any{"title": "Third", "code": "C3", "slug": "mine"})
		return err
	}()); got != "The Author role may read Slug but not change it." {
		t.Errorf("create with slug: %q", got)
	}
}

func fxUpdate(fx fieldsFixture, input map[string]any) error {
	_, err := fx.s.Update(fx.ctx, authorP, "items", fx.item, input)
	return err
}

// A When rule that would clear a field the role may not change refuses the
// write (ADR 0041 and 0043).
func TestFieldRulesRefuseClearingByRule(t *testing.T) {
	fx := setupFields(t, false, nil)
	got := deniedReason(t, fxUpdate(fx, map[string]any{"kind": "a"}))
	if got != "This change would clear Detail, which the Author role may not change." {
		t.Errorf("got %q", got)
	}
	if _, err := fx.s.Update(fx.ctx, admin, "items", fx.item, map[string]any{"kind": "a"}); err != nil {
		t.Fatalf("the administrator clears it: %v", err)
	}
}

func TestRestoreKeepsLockedFields(t *testing.T) {
	fx := setupFields(t, false, nil)
	if _, err := fx.s.Update(fx.ctx, admin, "items", fx.item, map[string]any{"title": "Changed", "slug": "changed", "internal": "secret 2", "cost": 9}); err != nil {
		t.Fatal(err)
	}
	restored, err := fx.s.RestoreVersion(fx.ctx, authorP, "items", fx.item, 1)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(restored.Kept, []string{"slug", "internal"}) {
		t.Errorf("kept = %v", restored.Kept)
	}
	var messages []string
	for _, m := range restored.Message {
		messages = append(messages, i18n.English(m))
	}
	if want := "Slug was not restored: the Author role may not change it.|Internal notes was not restored: the Author role may not change it."; strings.Join(messages, "|") != want {
		t.Errorf("message = %q", messages)
	}
	now, err := fx.s.Get(fx.ctx, admin, "items", fx.item)
	if err != nil {
		t.Fatal(err)
	}
	if now["title"] != "First" || now["cost"] != int64(5) || now["slug"] != "changed" || now["internal"] != "secret 2" {
		t.Errorf("after restore: %v", now)
	}

	// History: a version whose only changes were hidden keeps its number
	// and names no field.
	if _, err := fx.s.Update(fx.ctx, admin, "items", fx.item, map[string]any{"internal": "secret 3"}); err != nil {
		t.Fatal(err)
	}
	history, err := fx.s.History(fx.ctx, authorP, "items", fx.item)
	if err != nil {
		t.Fatal(err)
	}
	if history[0].Number != 4 || len(history[0].Changed) != 0 {
		t.Errorf("latest version = %d %v", history[0].Number, history[0].Changed)
	}
	if !slices.Equal(history[1].Changed, []string{"cost", "title"}) {
		t.Errorf("restore's changes = %v", history[1].Changed)
	}
}

func TestDuplicateLeavesLockedFieldsAtDefaults(t *testing.T) {
	fx := setupFields(t, false, nil)
	copies, err := fx.s.Duplicate(fx.ctx, authorP, "items", fx.item, store.DuplicateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	copied, err := fx.s.Get(fx.ctx, admin, "items", copies[0]["id"].(string))
	if err != nil {
		t.Fatal(err)
	}
	if copied["internal"] != nil || copied["code"] != "C1" || copied["cost"] != int64(5) {
		t.Errorf("copy = %v", copied)
	}
	for _, item := range itemsOf(copied["sections"]) {
		if item["note"] != nil || item["caption"] != nil {
			t.Errorf("copied section = %v", item)
		}
	}
}

// "A token never shows less than none": in published reads a field is
// hidden only when the role and Public both hide it; history follows the
// role alone.
func TestPublicAndRoleBothHide(t *testing.T) {
	fx := setupFields(t, false, nil)
	got, err := fx.s.Get(fx.ctx, authorP, "items", fx.item)
	if err != nil {
		t.Fatal(err)
	}
	if got["internal"] != "secret" || itemsOf(got["sections"])[0]["note"] != "n1" {
		t.Errorf("Public reads internal, so the author does: %v", got)
	}
	history, err := fx.s.History(fx.ctx, authorP, "items", fx.item)
	if err != nil {
		t.Fatal(err)
	}
	if _, has := history[0].Snapshot["internal"]; has {
		t.Errorf("history shows what the role hides: %v", history[0].Snapshot)
	}
	if old, err := fx.s.GetVersion(fx.ctx, authorP, "items", fx.item, 1); err != nil || old["internal"] != nil {
		t.Errorf("a version shows what the role hides: %v, %v", old, err)
	}
	guest, err := fx.s.Get(fx.ctx, access.GuestPrincipal(), "items", fx.item)
	if err != nil {
		t.Fatal(err)
	}
	if guest["internal"] != "secret" {
		t.Errorf("guest = %v", guest)
	}

	fx = setupFields(t, false, access.FieldRules{"internal": access.FieldHidden})
	if got, _ := fx.s.Get(fx.ctx, authorP, "items", fx.item); got["internal"] != nil {
		t.Errorf("both hide it: %v", got)
	}
	if got, _ := fx.s.Get(fx.ctx, access.GuestPrincipal(), "items", fx.item); got["internal"] != nil {
		t.Errorf("Public hides it from guests: %v", got)
	}
	if got, _ := fx.s.Get(fx.ctx, viewer, "items", fx.item); got["internal"] != "secret" {
		t.Errorf("the viewer's role hides nothing: %v", got)
	}
}

func TestCheckRoleFields(t *testing.T) {
	_, s := setupWith(t, fieldCollections(false), nil)
	role := func(actions []access.Action, rules access.FieldRules) access.RoleDef {
		return access.RoleDef{Name: "clerk", Label: "Clerk", Permissions: map[string][]access.Action{"items": actions},
			Fields: map[string]access.FieldRules{"items": rules}}
	}
	messages := func(def access.RoleDef) string {
		var out []string
		for _, p := range s.CheckRoleFields(def) {
			out = append(out, i18n.English(p.Message))
		}
		return strings.Join(out, "|")
	}
	for _, tc := range []struct {
		def  access.RoleDef
		want string
	}{
		{role([]access.Action{access.Read, access.Update}, access.FieldRules{"code": access.FieldHidden, "body.quote.source": access.FieldReadOnly}), ""},
		{role([]access.Action{access.Read, access.Create}, access.FieldRules{"code": access.FieldHidden}),
			"Clerk may create items but cannot set Code, which is required and has no default. Give Code a default, let Clerk change it, or take away create."},
		{role([]access.Action{access.Read, access.Create}, access.FieldRules{"kind": access.FieldReadOnly}), ""},
		{role([]access.Action{access.Read}, access.FieldRules{"title": access.FieldHidden}), "Title names, links or places each record of Items, so it can be read-only but not hidden."},
		{role([]access.Action{access.Read}, access.FieldRules{"title": access.FieldReadOnly}), ""},
		{role([]access.Action{access.Read}, access.FieldRules{"nope": access.FieldHidden, "sections.nope": access.FieldHidden, "body.nope.text": access.FieldHidden}),
			`Items have no field "body.nope.text".|Items have no field "nope".|Items have no field "sections.nope".`},
		{access.RoleDef{Name: access.Public, Label: "Public", Fields: map[string]access.FieldRules{"items": {"cost": access.FieldReadOnly}}},
			"The Public role never changes anything, so Cost can be hidden from it but not read-only."},
		{access.RoleDef{Name: "clerk", Label: "Clerk", Fields: map[string]access.FieldRules{"nope": {"x": access.FieldHidden}}}, `Field rules name "nope", which is not a collection.`},
	} {
		if got := messages(tc.def); got != tc.want {
			t.Errorf("%v: got %q, want %q", tc.def.Fields, got, tc.want)
		}
	}
}

func TestFieldRulesInCommentsAndPreview(t *testing.T) {
	fx := setupFields(t, true, nil)
	if _, err := fx.s.StartThread(fx.ctx, admin, "items", fx.item, store.CommentInput{Body: "About the notes", Path: "internal"}); err != nil {
		t.Fatal(err)
	}
	if _, err := fx.s.StartThread(fx.ctx, admin, "items", fx.item, store.CommentInput{Body: "About a note", Path: "sections.aaaaaaaa.note"}); err != nil {
		t.Fatal(err)
	}
	if _, err := fx.s.StartThread(fx.ctx, admin, "items", fx.item, store.CommentInput{Body: "About the title", Path: "title"}); err != nil {
		t.Fatal(err)
	}
	threads, err := fx.s.Threads(fx.ctx, authorP, "items", fx.item, store.ThreadsQuery{})
	if err != nil {
		t.Fatal(err)
	}
	if len(threads) != 1 || threads[0].Path != "title" {
		t.Errorf("threads = %v", threads)
	}
	var invalid *store.InvalidError
	if _, err := fx.s.StartThread(fx.ctx, authorP, "items", fx.item, store.CommentInput{Body: "x", Path: "internal"}); !errors.As(err, &invalid) {
		t.Errorf("a thread on a hidden field: %v", err)
	}

	// A preview lays no value over a read-only or hidden field.
	got, _, err := fx.s.GetPreview(fx.ctx, authorP, "items", fx.item, map[string]any{"title": "Typed", "slug": "typed", "internal": "typed"}, store.ReadOptions{Draft: true})
	if err != nil {
		t.Fatal(err)
	}
	if got["title"] != "Typed" || got["slug"] != "first" || got["internal"] != nil {
		t.Errorf("preview = %v", got)
	}
}

func TestDescribeFieldRulesFor(t *testing.T) {
	fx := setupFields(t, false, nil)
	rules, role, err := fx.s.FieldRulesFor(fx.ctx, authorP, "items")
	if err != nil {
		t.Fatal(err)
	}
	if role != "Author" || rules.State("slug") != access.FieldReadOnly || rules.State("internal") != access.FieldHidden ||
		rules.State("body.quote.source") != access.FieldHidden || rules.State("title") != "" {
		t.Errorf("rules = %v, %q", rules, role)
	}
	if rules, _, _ := fx.s.FieldRulesFor(fx.ctx, admin, "items"); len(rules) != 0 {
		t.Errorf("a super role has rules: %v", rules)
	}
}

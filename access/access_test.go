package access_test

import (
	"context"
	"testing"

	"github.com/panniercms/pannier/access"
)

func policy() access.Policy {
	return access.NewPolicy(append(access.DefaultRoles(),
		access.RoleDef{Name: "author", Label: "Author", Permissions: map[string][]access.Action{
			"articles": {access.Read, access.Create, access.Update},
			"authors":  {access.Read},
		}},
		access.RoleDef{Name: "people", Label: "People manager", Permissions: map[string][]access.Action{
			access.Users: {access.Read, access.Create, access.Update},
		}},
	)...)
}

func TestDecide(t *testing.T) {
	cases := []struct {
		role    access.Role
		action  access.Action
		subject string
		allowed bool
	}{
		{access.Admin, access.Delete, "articles", true},
		{access.Admin, access.Update, access.Roles, true},
		{access.Editor, access.Delete, "articles", true},
		{access.Editor, access.Read, access.Users, false}, // "*" covers collections only
		{access.Viewer, access.Read, "articles", true},
		{access.Viewer, access.Create, "articles", false},
		{"author", access.Update, "articles", true},
		{"author", access.Delete, "articles", false},
		{"author", access.Update, "authors", false},
		{"author", access.Read, "pages", false},
		{"people", access.Create, access.Users, true},
		{"people", access.Read, "articles", false},
		{"missing", access.Read, "articles", false},
	}
	p := policy()
	for _, c := range cases {
		d := p.Decide(context.Background(), access.Principal{Kind: access.User, Name: "Ada", Role: c.role}, c.action, c.subject)
		if d.Allowed != c.allowed {
			t.Errorf("%s %s %s: got %v (%s)", c.role, c.action, c.subject, d.Allowed, d.Reason)
		}
		if d.Reason == "" {
			t.Errorf("%s %s: decision has no reason", c.role, c.action)
		}
	}
}

func TestSystemMayDoEverything(t *testing.T) {
	d := access.NewPolicy().Decide(context.Background(), access.SystemPrincipal("Seeder"), access.Delete, access.Roles)
	if !d.Allowed {
		t.Fatal(d.Reason)
	}
}

func TestDecisionReasonNamesRoleAndAction(t *testing.T) {
	d := policy().Decide(context.Background(), access.Principal{Role: "author"}, access.Delete, "articles")
	if d.Reason != "The Author role may not delete articles." {
		t.Fatalf("got %q", d.Reason)
	}
	d = policy().Decide(context.Background(), access.Principal{Name: "Bo", Role: "gone"}, access.Read, "articles")
	if d.Reason != `Bo has the role "gone", which no longer exists.` {
		t.Fatalf("got %q", d.Reason)
	}
}

func TestCovers(t *testing.T) {
	p := policy()
	role := func(n access.Role) access.RoleDef { r, _ := p.Role(n); return r }
	cases := []struct {
		user, token access.Role
		want        bool
	}{
		{access.Admin, access.Editor, true},
		{access.Editor, access.Viewer, true},
		{access.Editor, "author", true},  // "*" covers named collections
		{"author", access.Viewer, false}, // viewer reads every collection
		{access.Viewer, access.Editor, false},
		{access.Editor, access.Admin, false},
		{access.Editor, "people", false},
	}
	for _, c := range cases {
		if got := role(c.user).Covers(role(c.token)); got != c.want {
			t.Errorf("%s covers %s: got %v", c.user, c.token, got)
		}
	}
}

func TestRolesLimitedToLocales(t *testing.T) {
	all := map[string][]access.Action{access.AllCollections: {access.Read, access.Update}}
	german := access.RoleDef{Name: "de", Label: "German translators", Permissions: all, Locales: []string{"de"}}
	both := access.RoleDef{Name: "both", Label: "Both", Permissions: all, Locales: []string{"de", "fr"}}
	every := access.RoleDef{Name: "every", Label: "Every", Permissions: all}
	if german.Covers(both) || german.Covers(every) || !both.Covers(german) || !every.Covers(german) {
		t.Fatal("a role limited to locales covers only roles limited to some of them")
	}
	if got := (access.RoleDef{Name: "x", Locales: []string{"fr", "de", "fr"}}).Normalize().Locales; len(got) != 2 || got[0] != "de" {
		t.Fatalf("normalized locales = %v", got)
	}
	p := access.NewPolicy(append(access.DefaultRoles(), german)...)
	ctx := context.Background()
	tom := access.Principal{Kind: access.User, ID: "1", Role: "de"}
	if d := p.DecideLocale(ctx, tom, access.Update, "articles", access.ContentLocale{Code: "de", Label: "Deutsch"}); !d.Allowed {
		t.Fatalf("German = %v", d)
	}
	d := p.DecideLocale(ctx, tom, access.Update, "articles", access.ContentLocale{Code: "en", Label: "English"})
	if d.Allowed || d.Reason != "The German translators role may not edit English." {
		t.Fatalf("English = %v", d)
	}
	editor := access.Principal{Kind: access.User, ID: "2", Role: access.Editor}
	if d := p.DecideLocale(ctx, editor, access.Update, "articles", access.ContentLocale{Code: "en", Label: "English"}); !d.Allowed {
		t.Fatalf("a role without locales edits every locale: %v", d)
	}
}

func TestAdminIsAlwaysSuper(t *testing.T) {
	r := access.RoleDef{Name: access.Admin, Super: false}.Normalize()
	if !r.Super {
		t.Fatal("admin lost super")
	}
}

func publicPolicy() access.Policy {
	public := access.PublicRole()
	public.Permissions = map[string][]access.Action{"articles": {access.Read}, access.Media: {access.Read}}
	return access.NewPolicy(append(access.DefaultRoles(), public,
		access.RoleDef{Name: "people", Label: "People manager", Permissions: map[string][]access.Action{
			access.Users: {access.Read},
		}},
	)...)
}

func TestGuestsMayOnlyReadWhatPublicAllows(t *testing.T) {
	p, ctx, guest := publicPolicy(), context.Background(), access.GuestPrincipal()
	d := p.Decide(ctx, guest, access.Read, "articles")
	if !d.Allowed || !d.ViaPublic || d.Reason != "The Public role may read articles." {
		t.Fatalf("got %+v", d)
	}
	if d := p.Decide(ctx, guest, access.Read, "authors"); d.Allowed || d.Reason != "The Public role may not read authors." {
		t.Fatalf("got %+v", d)
	}
	if d := p.Decide(ctx, guest, access.Read, access.Media); !d.Allowed {
		t.Fatalf("got %+v", d)
	}
	for _, a := range []access.Action{access.Create, access.Update, access.Delete} {
		if d := p.Decide(ctx, guest, a, "articles"); d.Allowed {
			t.Fatalf("a guest may %s: %+v", a, d)
		}
	}
	// Without a Public role, nothing is public.
	if d := access.NewPolicy(access.DefaultRoles()...).Decide(ctx, guest, access.Read, "articles"); d.Allowed {
		t.Fatalf("got %+v", d)
	}
}

func TestSignedInPrincipalsAlsoGetPublicRights(t *testing.T) {
	p, ctx := publicPolicy(), context.Background()
	people := access.Principal{Kind: access.Token, Name: "Deploy", Role: "people"}
	d := p.Decide(ctx, people, access.Read, "articles")
	if !d.Allowed || !d.ViaPublic || d.Reason != "The Public role may read articles." {
		t.Fatalf("got %+v", d)
	}
	if d := p.Decide(ctx, people, access.Update, "articles"); d.Allowed || d.Reason != "The People manager role may not update articles." {
		t.Fatalf("got %+v", d)
	}
	// The principal's own role decides first, so ViaPublic stays false.
	viewer := access.Principal{Kind: access.User, Role: access.Viewer}
	if d := p.Decide(ctx, viewer, access.Read, "articles"); !d.Allowed || d.ViaPublic || d.Reason != "The Viewer role may read articles." {
		t.Fatalf("got %+v", d)
	}
}

func TestPublicRoleHoldsOnlyNamedReads(t *testing.T) {
	r := access.RoleDef{Name: access.Public, Super: true, Permissions: map[string][]access.Action{
		access.AllCollections: {access.Read},
		"articles":            {access.Read, access.Update},
		access.Users:          {access.Read},
		access.Media:          {access.Read, access.Delete},
	}}.Normalize()
	if r.Super || len(r.Permissions) != 2 || len(r.Permissions["articles"]) != 1 || len(r.Permissions[access.Media]) != 1 {
		t.Fatalf("got %+v", r)
	}
	if access.PublicAllows(access.Read, "articles") != "" || access.PublicAllows(access.Create, "articles") == "" ||
		access.PublicAllows(access.Read, access.AllCollections) == "" {
		t.Fatal("PublicAllows is wrong")
	}
}

func TestTheAuditLogIsOnlyRead(t *testing.T) {
	r := access.RoleDef{Name: "auditor", Permissions: map[string][]access.Action{
		access.Audit: {access.Read, access.Update, access.Delete},
	}}.Normalize()
	if got := r.Permissions[access.Audit]; len(got) != 1 || got[0] != access.Read {
		t.Fatalf("got %v", got)
	}
	if access.PublicAllows(access.Read, access.Audit) == "" {
		t.Fatal("the Public role may read the audit log")
	}
	p, ctx := access.NewPolicy(append(access.DefaultRoles(), r)...), context.Background()
	if d := p.Decide(ctx, access.Principal{Kind: access.User, Role: access.Editor}, access.Read, access.Audit); d.Allowed {
		t.Fatal("an editor may read the audit log")
	}
	if d := p.Decide(ctx, access.Principal{Kind: access.User, Role: "auditor"}, access.Read, access.Audit); !d.Allowed {
		t.Fatalf("auditor: %+v", d)
	}
}

func TestPublicRoleNeverPublishesOrPreviews(t *testing.T) {
	r := access.RoleDef{Name: access.Public, Permissions: map[string][]access.Action{
		"articles": {access.Read, access.Publish, access.Preview},
	}}.Normalize()
	if got := r.Permissions["articles"]; len(got) != 1 || got[0] != access.Read {
		t.Fatalf("got %v", got)
	}
	for _, a := range []access.Action{access.Publish, access.Preview} {
		if access.PublicAllows(a, "articles") == "" {
			t.Fatalf("the Public role may %s", a)
		}
	}
	p, ctx := access.NewPolicy(access.DefaultRoles()...), context.Background()
	editor := access.Principal{Kind: access.User, Role: access.Editor}
	viewer := access.Principal{Kind: access.User, Role: access.Viewer}
	if d := p.Decide(ctx, editor, access.Publish, "articles"); !d.Allowed {
		t.Fatalf("editor: %+v", d)
	}
	if d := p.Decide(ctx, viewer, access.Preview, "articles"); !d.Allowed {
		t.Fatalf("viewer preview: %+v", d)
	}
	if d := p.Decide(ctx, viewer, access.Publish, "articles"); d.Allowed {
		t.Fatalf("viewer publish: %+v", d)
	}
}

// access.AI in the editor (ADR 0053): no role holds use on @ai until it is
// ticked, full access included; access.Public never does; use is its only
// action; a full-access role still covers a role that holds it, so whoever
// manages roles may tick it.
func TestAIIsTickedNeverImplied(t *testing.T) {
	admin := access.RoleDef{Name: access.Admin, Super: true}.Normalize()
	if admin.Allows(access.Use, access.AI) || admin.Allows(access.Read, access.AI) {
		t.Fatal("full access includes access.AI")
	}
	editor := access.RoleDef{Name: access.Editor, Permissions: map[string][]access.Action{access.AllCollections: {access.Read, access.Update}}}.Normalize()
	if editor.Allows(access.Use, access.AI) {
		t.Fatal("every collection includes access.AI")
	}
	ticked := access.RoleDef{Name: "translator", Permissions: map[string][]access.Action{access.AI: {access.Use, access.Read, access.Update}}}.Normalize()
	if got := ticked.Permissions[access.AI]; len(got) != 1 || got[0] != access.Use || !ticked.Allows(access.Use, access.AI) {
		t.Fatalf("permissions on @ai = %v", got)
	}
	superTicked := access.RoleDef{Name: access.Admin, Super: true, Permissions: map[string][]access.Action{access.AI: {access.Use}}}.Normalize()
	if !superTicked.Allows(access.Use, access.AI) || !admin.Covers(ticked) {
		t.Fatal("a ticked full-access role, or a full-access role covering a ticked one")
	}
	if editor.Covers(ticked) {
		t.Fatal("a role without access.AI covers one with it")
	}
	public := access.RoleDef{Name: access.Public, Permissions: map[string][]access.Action{access.AI: {access.Use}}}.Normalize()
	if public.Allows(access.Use, access.AI) || access.PublicAllows(access.Use, access.AI) == "" {
		t.Fatal("the access.Public role holds access.AI")
	}
}

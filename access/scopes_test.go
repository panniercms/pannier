package access_test

import (
	"context"
	"testing"

	"github.com/panniercms/pannier/access"
)

func TestScopedNarrowsATokenAndNeverWidens(t *testing.T) {
	policy := access.NewPolicy(append(access.DefaultRoles(), access.RoleDef{
		Name: access.Public, Permissions: map[string][]access.Action{"pages": {access.Read}},
	})...)
	a := access.Scoped(policy)
	if _, ok := a.(access.LocaleAuthorizer); !ok {
		t.Fatal("Scoped hides the inner authorizer's locales")
	}
	ctx := context.Background()
	scoped := access.Principal{Kind: access.Token, ID: "t1", Name: "Deploy", Role: access.Editor,
		Scopes: &access.Scopes{Permissions: map[string][]access.Action{"articles": {access.Read}, access.Users: {access.Read}}}}
	cases := []struct {
		action  access.Action
		subject string
		allowed bool
	}{
		{access.Read, "articles", true},
		{access.Create, "articles", false},
		{access.Read, "authors", false},
		{access.Read, "pages", true},       // the Public role allows it
		{access.Read, access.Users, false}, // the role does not, whatever the scopes say
	}
	for _, c := range cases {
		if d := a.Decide(ctx, scoped, c.action, c.subject); d.Allowed != c.allowed {
			t.Errorf("%s %s: %+v", c.action, c.subject, d)
		}
	}
	if d := a.Decide(ctx, scoped, access.Read, "pages"); !d.ViaPublic {
		t.Error("a read through the Public role must hide private fields")
	}
	unscoped := scoped
	unscoped.Scopes = nil
	if d := a.Decide(ctx, unscoped, access.Create, "articles"); !d.Allowed {
		t.Errorf("a token without scopes is narrowed: %+v", d)
	}
	if d := a.Decide(ctx, scoped, access.Create, "articles"); d.Reason != "The token Deploy may not create articles: its permissions leave it out." {
		t.Errorf("reason: %q", d.Reason)
	}
}

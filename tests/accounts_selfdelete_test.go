package tests

import (
	"context"
	"errors"
	"strings"
	"testing"

	"go.laravel.com/webtest"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/internal/accounts"
	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/internal/testkit"
	"github.com/panniercms/pannier/internal/version"
)

func newAdministrator(t *testing.T, ctx context.Context, name string) accounts.User {
	t.Helper()
	u, err := accounts.CreateUser(ctx, console, accounts.NewUser{
		Name: name, Email: strings.ToLower(name) + "@example.com", Password: "long-enough-password", Role: access.Admin,
	})
	if err != nil {
		t.Fatal(err)
	}
	return u
}

// An administrator may delete their own account while another one is left;
// the last one may not, however the request comes.
func TestAnAdministratorMayDeleteThemselvesUnlessTheLastOne(t *testing.T) {
	ctx := newClient(t).Context()
	ada := newAdministrator(t, ctx, "Ada")
	grace := newAdministrator(t, ctx, "Grace")

	if err := accounts.DeleteUser(ctx, ada.Principal(), ada.ID); err != nil {
		t.Fatalf("deleting your own account with another administrator present: %v", err)
	}
	if _, err := accounts.FindUser(ctx, ada.ID); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("Ada is still there: %v", err)
	}

	var conflict *store.ConflictError
	err := accounts.DeleteUser(ctx, grace.Principal(), grace.ID)
	if !errors.As(err, &conflict) || conflict.Message != "You are the only administrator. Make someone else an administrator first." {
		t.Fatalf("got %v, want the sole administrator to be told so", err)
	}
	if err := accounts.DeleteUser(ctx, console, grace.ID); !errors.As(err, &conflict) {
		t.Fatalf("got %v, want the last administrator to stay when someone else deletes them", err)
	}
	var invalid *store.InvalidError
	if _, err := accounts.UpdateUser(ctx, grace.Principal(), grace.ID, accounts.UserChanges{
		Name: grace.Name, Email: grace.Email, Role: access.Editor,
	}); !errors.As(err, &invalid) || invalid.Errors.Messages("role") == nil {
		t.Fatalf("got %v, want demoting the last administrator refused", err)
	}
	if _, err := accounts.FindUser(ctx, grace.ID); err != nil {
		t.Fatalf("Grace went missing: %v", err)
	}
}

// Deleting yourself from the admin ends the session, revokes your tokens and
// is recorded as the deletion of a user.
func TestDeletingYourOwnAccountSignsYouOut(t *testing.T) {
	client := newClient(t)
	ctx := client.Context()
	client.Command("pannier:user ada@example.com --role admin --password long-enough-password").AssertSuccessful()
	plain := testkit.Token(t, client, "grace@example.com", "admin")
	api := client.WithToken(plain)
	api.GetJSON("/api/v1/articles").AssertOK()

	testkit.SignIn(client, "grace@example.com", "long-enough-password").AssertRedirect("/admin/")
	grace, _ := accounts.FindUserByEmail(ctx, "grace@example.com")
	ada, _ := accounts.FindUserByEmail(ctx, "ada@example.com")

	// From the Users page; Ada is still an administrator.
	client.Delete("/admin/users/" + grace.ID).AssertRedirect("/admin/login").
		AssertInertiaMatches(func(props *webtest.JSON) {
			props.Equals("flash.status", "Your account was deleted.").Etc()
		})
	client.Get("/admin/").AssertRedirect("/admin/login")
	api.GetJSON("/api/v1/articles").AssertUnauthorized()
	if _, err := accounts.FindUser(ctx, grace.ID); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("Grace is still there: %v", err)
	}
	if history, err := version.List(ctx, "pannier_users", grace.ID); err != nil || history[0].Op != version.Deleted || history[0].ActorName != "grace" {
		t.Fatalf("user history: %+v, %v; want a deletion by Grace herself", history, err)
	}

	// Ada is now the only administrator: both routes refuse and she stays signed in.
	testkit.SignIn(client, "ada@example.com", "long-enough-password").AssertRedirect("/admin/")
	client.From("/admin/account").Delete("/admin/account").AssertRedirect("/admin/account").
		AssertInertiaMatches(func(props *webtest.JSON) {
			props.Equals("flash.error", "You are the only administrator. Make someone else an administrator first.").Etc()
		})
	client.From("/admin/users/" + ada.ID).Delete("/admin/users/" + ada.ID).AssertRedirect("/admin/users/" + ada.ID)
	if _, err := accounts.FindUser(ctx, ada.ID); err != nil {
		t.Fatalf("Ada went missing: %v", err)
	}
}

// Without the permission to delete users, there is no deleting yourself.
func TestDeletingYourOwnAccountNeedsThePermission(t *testing.T) {
	client := newClient(t)
	client.Command("pannier:user ada@example.com --role admin --password long-enough-password").AssertSuccessful()
	client.Command("pannier:user ed@example.com --role editor --password long-enough-password").AssertSuccessful()
	testkit.SignIn(client, "ed@example.com", "long-enough-password").AssertRedirect("/admin/")
	client.From("/admin/account").Delete("/admin/account")
	if n, err := accounts.CountUsers(client.Context()); err != nil || n != 2 {
		t.Fatalf("%d users, %v; want both still there", n, err)
	}
	client.Get("/admin/account").AssertOK().AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("canDelete", false).Etc()
	})
}

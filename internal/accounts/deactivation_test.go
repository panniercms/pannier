package accounts

import (
	"context"
	"errors"
	"sync"
	"testing"

	"go.laravel.com/db"
	"go.laravel.com/model"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/internal/testdb"
	"github.com/panniercms/pannier/internal/version"
)

// newAdmin creates a user with the administrator role directly, without a
// password hash: these tests never sign in.
func newAdmin(t *testing.T, ctx context.Context, name string, role access.Role) User {
	t.Helper()
	u := User{Name: name, Email: name + "@example.com", Role: string(role), Password: "x"}
	if err := model.Create(ctx, &u); err != nil {
		t.Fatal(err)
	}
	return u
}

func openAccounts(t *testing.T) context.Context {
	t.Helper()
	return testdb.Open(t, append([]db.Migration{version.Migration, version.CauseMigration}, Migrations...)...)
}

// Deactivated administrators do not count (ADR 0038): the last active one
// cannot be deactivated, deleted or demoted, but a deactivated one can.
func TestKeepAnAdministratorCountsActiveOnes(t *testing.T) {
	ctx := openAccounts(t)
	system := access.SystemPrincipal("Test")
	ada := newAdmin(t, ctx, "ada", access.Admin)
	grace := newAdmin(t, ctx, "grace", access.Admin)

	if _, err := DeactivateUser(ctx, system, grace.ID); err != nil {
		t.Fatal(err)
	}
	var conflict *store.ConflictError
	if _, err := DeactivateUser(ctx, system, ada.ID); !errors.As(err, &conflict) {
		t.Fatalf("got %v, want the last active administrator kept", err)
	}
	if err := DeleteUser(ctx, system, ada.ID); !errors.As(err, &conflict) {
		t.Fatalf("got %v, want deleting the last active administrator refused", err)
	}
	var invalid *store.InvalidError
	if _, err := UpdateUser(ctx, system, ada.ID, UserChanges{Name: ada.Name, Email: ada.Email, Role: access.Editor}); !errors.As(err, &invalid) {
		t.Fatalf("got %v, want demoting the last active administrator refused", err)
	}
	// A deactivated administrator may be demoted or deleted.
	if _, err := UpdateUser(ctx, system, grace.ID, UserChanges{Name: grace.Name, Email: grace.Email, Role: access.Editor}); err != nil {
		t.Fatal(err)
	}
	if err := DeleteUser(ctx, system, grace.ID); err != nil {
		t.Fatal(err)
	}
	// Nobody deactivates themselves.
	if _, err := DeactivateUser(ctx, ada.Principal(), ada.ID); !errors.As(err, &conflict) || conflict.Text.Key != "server.users.deactivateSelf" {
		t.Fatalf("got %v, want deactivating yourself refused", err)
	}
}

// Saving a user's details does not undo a deactivation or a sign out
// everywhere: the epoch and deactivated_at are not overwritten by a stale
// copy.
func TestUpdatingAUserKeepsTheirEpochAndDeactivation(t *testing.T) {
	ctx := openAccounts(t)
	system := access.SystemPrincipal("Test")
	newAdmin(t, ctx, "ada", access.Admin)
	edith := newAdmin(t, ctx, "edith", access.Editor)
	if _, err := SignOutEverywhere(ctx, system, edith.ID, false); err != nil {
		t.Fatal(err)
	}
	if _, err := DeactivateUser(ctx, system, edith.ID); err != nil {
		t.Fatal(err)
	}
	u, err := UpdateUser(ctx, system, edith.ID, UserChanges{Name: "Edith", Email: edith.Email, Role: access.Editor})
	if err != nil {
		t.Fatal(err)
	}
	if u.SessionEpoch != 2 || u.Active() {
		t.Fatalf("got epoch %d, active %v; want 2 and deactivated", u.SessionEpoch, u.Active())
	}
}

// Two administrators deactivating each other at once: one wins, the other
// is refused, and an active administrator is left. On PostgreSQL the two
// transactions really overlap; keepAnAdministrator's row locks make them take
// turns.
func TestTwoAdministratorsDeactivatingEachOtherAtOnce(t *testing.T) {
	ctx := openAccounts(t)
	ada := newAdmin(t, ctx, "ada", access.Admin)
	grace := newAdmin(t, ctx, "grace", access.Admin)

	for round := range 10 {
		var (
			wg   sync.WaitGroup
			errs [2]error
		)
		start := make(chan struct{})
		for i, pair := range [][2]User{{ada, grace}, {grace, ada}} {
			wg.Go(func() {
				<-start
				_, errs[i] = DeactivateUser(ctx, pair[0].Principal(), pair[1].ID)
			})
		}
		close(start)
		wg.Wait()

		refused := 0
		for _, err := range errs {
			var conflict *store.ConflictError
			if errors.As(err, &conflict) {
				refused++
			} else if err != nil {
				t.Fatalf("round %d: %v", round, err)
			}
		}
		active, err := model.Query[User]().WhereNull("deactivated_at").Count(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if refused != 1 || active != 1 {
			t.Fatalf("round %d: %d refused, %d active administrators; want 1 and 1 (%v)", round, refused, active, errs)
		}
		// Both active again for the next round.
		for _, u := range []User{ada, grace} {
			if _, err := ReactivateUser(ctx, access.SystemPrincipal("Test"), u.ID); err != nil {
				t.Fatal(err)
			}
		}
	}
}

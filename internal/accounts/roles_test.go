package accounts

import (
	"context"
	"slices"
	"testing"

	"go.laravel.com/db"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/internal/testdb"
	"github.com/panniercms/pannier/internal/version"
)

// A role changed without a version, as grantPublishAndPreview once did, gets
// one from recordRoleVersions, and running it again adds nothing.
func TestRecordRoleVersionsCatchesUnrecordedChanges(t *testing.T) {
	ctx := testdb.Open(t, append([]db.Migration{version.Migration, version.CauseMigration}, Migrations...)...)
	editor, err := FindRole(ctx, string(access.Editor))
	if err != nil {
		t.Fatal(err)
	}
	perms := db.NewJSON(map[string][]access.Action{access.AllCollections: {access.Read}})
	if _, err := db.Table(editor.TableName()).WhereEq("id", editor.ID).Update(ctx, db.Values{"permissions": perms}); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := db.Transaction(ctx, func(ctx context.Context) error { return recordRoleVersions(ctx) }); err != nil {
			t.Fatal(err)
		}
	}
	history, err := version.List(ctx, editor.TableName(), editor.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(history) != 2 || history[0].Op != version.Updated || !slices.Equal(history[0].Changed, []string{"permissions"}) ||
		history[0].ActorName != migrationActor.Name {
		t.Fatalf("history %+v; want the migration's create, then one update of permissions", history)
	}
}

// Roles that existed before the locales column was added can still be read:
// the migration gives them an empty list, which means every locale.
func TestAddRoleLocalesFillsExistingRoles(t *testing.T) {
	ctx := testdb.Open(t, append([]db.Migration{version.Migration, version.CauseMigration}, Migrations...)...)
	table := RoleRecord{}.TableName()
	if _, err := db.Table(table).Update(ctx, db.Values{"locales": nil}); err != nil {
		t.Fatal(err)
	}
	if err := addRoleLocales(ctx); err != nil {
		t.Fatal(err)
	}
	policy, err := LoadPolicy(ctx)
	if err != nil {
		t.Fatalf("the roles cannot be read after the migration: %v", err)
	}
	if def, ok := policy.Role(access.Editor); !ok || len(def.Locales) != 0 {
		t.Fatalf("editor %+v, %v; want a role that may write every locale", def, ok)
	}
}

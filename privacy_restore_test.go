package pannier

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/db"
	"go.laravel.com/db/postgres"
	"go.laravel.com/db/sqlite"
	"go.laravel.com/laraveltest"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/forms"
	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/schema"
)

// A restore must not bring erased data back (ADR 0034, section 7): the
// submissions erased after the backup was made are deleted again.
func TestErasuresAreReappliedAfterARestore(t *testing.T) {
	base := t.TempDir()
	url := os.Getenv("PANNIER_TEST_DATABASE_URL")
	if url == "" {
		url = "sqlite:" + filepath.Join(base, "pannier.sqlite")
	} else {
		for _, tool := range []string{"pg_dump", "pg_restore"} {
			if _, err := exec.LookPath(tool); err != nil {
				t.Skipf("%s is not on PATH", tool)
			}
		}
	}
	cms := MustNew(Config{Collections: []*schema.Collection{forms.Collection()}})
	client := laraveltest.New(t, laravel.Options{Packages: []laravel.Package{cms}, Drivers: []db.Driver{sqlite.Driver, postgres.Driver}},
		laraveltest.Env(map[string]string{
			"APP_ENV": "testing", "APP_BASE_PATH": base, "APP_KEY": "base64:AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8=",
			"APP_CIPHER": "aes-256-gcm", "DATABASE_URL": url, "SESSION_DRIVER": "memory", "CACHE_STORE": "memory",
			"QUEUE_CONNECTION": "sync", "OTEL_SDK_DISABLED": "true",
		}),
		laraveltest.FakeDisk("public"),
	)
	ctx := client.Context()
	if _, err := (db.Migrator{DB: db.From(ctx), Migrations: systemMigrations()}).Fresh(ctx); err != nil {
		t.Fatal(err)
	}
	plan, err := store.PlanMigration(ctx, cms.Registry())
	if err != nil {
		t.Fatal(err)
	}
	if err := plan.Apply(ctx, false); err != nil {
		t.Fatal(err)
	}
	form := "01930000-0000-7000-8000-000000000001"
	now := time.Now().UTC().Truncate(time.Second)
	for _, id := range []string{"01930000-0000-7000-8000-0000000000a1", "01930000-0000-7000-8000-0000000000a2"} {
		if err := db.Table(store.SubmissionsTable).Insert(ctx, db.Values{
			"id": id, "form_id": form, "form_version": 1, "locale": "", "status": "new", "data": db.NewJSON(map[string]any{"email": "ada@example.com"}),
			"created_at": now, "updated_at": now,
		}); err != nil {
			t.Fatal(err)
		}
	}
	dir := t.TempDir()
	client.CommandArgs([]string{"pannier:backup", "--output", dir}).AssertSuccessful()
	archives, _ := filepath.Glob(filepath.Join(dir, "*.tar.gz"))
	if len(archives) != 1 {
		t.Fatalf("archives %v", archives)
	}

	client.Travel(time.Minute)
	if _, err := cms.store.ErasePerson(ctx, access.SystemPrincipal("Test"), store.Erasure{
		IDs: []string{"01930000-0000-7000-8000-0000000000a1"}, Note: "Ticket 7",
	}); err != nil {
		t.Fatal(err)
	}
	client.AssertDatabaseCount(store.SubmissionsTable, 1)

	client.Command("pannier:restore --yes " + archives[0]).AssertSuccessful().
		AssertErrorOutputContains("Deleted again 1 submission")
	client.AssertDatabaseCount(store.SubmissionsTable, 1)
	client.AssertDatabaseMissing(store.SubmissionsTable, db.Values{"id": "01930000-0000-7000-8000-0000000000a1"})
}

package pannier

import (
	"strings"
	"testing"
	"time"

	"go.laravel.com/db"

	"github.com/panniercms/pannier/forms"
	"github.com/panniercms/pannier/schema"
	"github.com/panniercms/pannier/store"
)

// Until backups hold the forms' files (ADR 0034, phase 4, step 7),
// pannier:backup says it leaves them out.
func TestBackupSaysItLeavesFormFilesOut(t *testing.T) {
	e := newBackupEnvWith(t, []*schema.Collection{forms.Collection()})
	ctx := e.client.Context()
	out := e.client.Command("pannier:backup --output " + e.dir).AssertSuccessful()
	if strings.Contains(out.Stdout+out.Stderr, "visitors sent with forms") {
		t.Fatalf("a backup without form files warned: %s", out.Stdout)
	}
	now := time.Now().UTC()
	sub, form := "0193f2a0-0000-7000-8000-000000000101", "0193f2a0-0000-7000-8000-000000000102"
	if err := db.Table(store.SubmissionsTable).Insert(ctx, db.Values{
		"id": sub, "form_id": form, "form_version": 1, "locale": "en", "status": "new", "data": db.NewJSON(map[string]any{}),
		"created_at": now, "updated_at": now,
	}); err != nil {
		t.Fatal(err)
	}
	if err := db.Table(store.SubmissionFilesTable).Insert(ctx, db.Values{
		"id": "0193f2a0-0000-7000-8000-000000000103", "submission_id": sub, "form_id": form, "field": "cv", "disk": "local",
		"path": "submissions/" + form + "/0193f2a0-0000-7000-8000-000000000103", "name": "cv.pdf", "mime_type": "application/pdf",
		"size": 10, "sha256": strings.Repeat("0", 64), "created_at": now,
	}); err != nil {
		t.Fatal(err)
	}
	out = e.client.Command("pannier:backup --output " + e.dir).AssertSuccessful()
	if !strings.Contains(out.Stdout+out.Stderr, `leaves out 1 file visitors sent with forms, kept on the "local" disk`) {
		t.Fatalf("the backup said: %s%s", out.Stdout, out.Stderr)
	}
}

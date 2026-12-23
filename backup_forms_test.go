package pannier

import (
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/storage"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/forms"
	"github.com/panniercms/pannier/internal/backup"
	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/schema"
)

// Backups hold the files visitors sent with forms (ADR 0034, phase 4):
// format 2, under their own paths, unless --no-form-files; a restore
// writes them back, then deletes again those of the submissions erased or
// deleted since the backup was made.

const (
	backupForm = "0193f2a0-0000-7000-8000-000000000102"
	backupSub  = "0193f2a0-0000-7000-8000-000000000101"
	backupFile = "0193f2a0-0000-7000-8000-000000000103"
)

// formFilePath is where the test's file is kept.
var formFilePath = "submissions/" + backupForm + "/" + backupFile

// addFormFile adds a submission with one file, its row, and the file on
// the forms disk.
func (e *backupEnv) addFormFile() {
	e.t.Helper()
	ctx := e.client.Context()
	now := time.Now().UTC()
	if err := db.Table(store.SubmissionsTable).Insert(ctx, db.Values{
		"id": backupSub, "form_id": backupForm, "form_version": 1, "locale": "en", "status": "new",
		"data": db.NewJSON(map[string]any{"cv": []any{backupFile}}), "created_at": now, "updated_at": now,
	}); err != nil {
		e.t.Fatal(err)
	}
	if err := db.Table(store.SubmissionFilesTable).Insert(ctx, db.Values{
		"id": backupFile, "submission_id": backupSub, "form_id": backupForm, "field": "cv", "disk": "local",
		"path": formFilePath, "name": "Ada_Lovelace_CV.pdf", "mime_type": "application/pdf",
		"size": 10, "sha256": strings.Repeat("0", 64), "created_at": now,
	}); err != nil {
		e.t.Fatal(err)
	}
	e.putForm(formFilePath, "%PDF-1.7\n")
}

func (e *backupEnv) formsDisk() *storage.Disk { return storage.Use("local") }

func (e *backupEnv) putForm(path, content string) {
	e.t.Helper()
	if err := e.formsDisk().Put(e.client.Context(), path, []byte(content)); err != nil {
		e.t.Fatal(err)
	}
}

func (e *backupEnv) formFileExists(path string) bool {
	e.t.Helper()
	ok, err := e.formsDisk().Exists(e.client.Context(), path)
	if err != nil {
		e.t.Fatal(err)
	}
	return ok
}

func manifestOf(t *testing.T, archive string) (backup.Manifest, []string) {
	t.Helper()
	names, files := entries(t, archive)
	var m backup.Manifest
	if err := json.Unmarshal(files[backup.ManifestName], &m); err != nil {
		t.Fatal(err)
	}
	return m, names
}

func TestBackupHoldsAndRestoresFormFiles(t *testing.T) {
	e := newBackupEnvWith(t, []*schema.Collection{forms.Collection()})
	e.addFormFile()
	// A file the application keeps under submissions/ that Pannier did not
	// write is not a form's file, and stays out.
	e.putForm("submissions/notes.txt", "the application's own")

	out := e.client.CommandArgs([]string{"pannier:backup", "--output", e.dir}).AssertSuccessful()
	archives, _ := filepath.Glob(filepath.Join(e.dir, "*.tar.gz"))
	if len(archives) != 1 {
		t.Fatalf("archives: %v", archives)
	}
	archive := archives[0]
	log := out.Stdout + out.Stderr
	if !strings.Contains(log, "1 file sent with forms") || !strings.Contains(log, "keep it encrypted") {
		t.Errorf("the backup said: %s", log)
	}
	if strings.Contains(log, "Ada_Lovelace") {
		t.Errorf("the backup wrote a visitor's file name: %s", log)
	}
	m, names := manifestOf(t, archive)
	if m.Format != 2 || m.FormFiles == nil || !m.FormFiles.Included || m.FormFiles.Disk != "local" || m.FormFiles.Files != 1 || m.FormFiles.Bytes != 9 {
		t.Errorf("manifest: format %d, form files %+v", m.Format, m.FormFiles)
	}
	if !slices.Contains(names, formFilePath) || slices.Contains(names, "submissions/notes.txt") {
		t.Errorf("the archive holds %v", names)
	}

	// The file is lost, and another arrives; the restore brings the first
	// back and leaves the other for the sweep.
	if err := e.formsDisk().Delete(e.client.Context(), formFilePath); err != nil {
		t.Fatal(err)
	}
	later := "submissions/" + backupForm + "/0193f2a0-0000-7000-8000-000000000199"
	e.putForm(later, "sent after the backup")
	out = e.client.Command("pannier:restore --yes " + archive).AssertSuccessful()
	out.AssertOutputContains("files sent with forms").AssertErrorOutputContains("Restored 1 file sent with forms")
	if !e.formFileExists(formFilePath) || !e.formFileExists(later) {
		t.Errorf("after the restore: kept %v, later %v", e.formFileExists(formFilePath), e.formFileExists(later))
	}
}

func TestBackupWithoutFormFiles(t *testing.T) {
	e := newBackupEnvWith(t, []*schema.Collection{forms.Collection()})
	e.addFormFile()
	archive := e.backup("--no-form-files")
	m, names := manifestOf(t, archive)
	if m.FormFiles == nil || m.FormFiles.Included || m.FormFiles.Files != 0 {
		t.Errorf("manifest form files: %+v", m.FormFiles)
	}
	if slices.ContainsFunc(names, backup.IsFormFile) {
		t.Errorf("a --no-form-files archive holds %v", names)
	}
	if err := e.formsDisk().Delete(e.client.Context(), formFilePath); err != nil {
		t.Fatal(err)
	}
	e.client.Command("pannier:restore --yes " + archive).AssertSuccessful().AssertOutputContains("made with --no-form-files")
	if e.formFileExists(formFilePath) {
		t.Error("a --no-form-files restore wrote a form's file")
	}
	// The submission's row is back, and its download says the file is not
	// kept.
	if _, err := e.cms.store.FindSubmissionFile(e.client.Context(), backupSub, backupFile); err != nil {
		t.Fatal(err)
	}
}

// A submission deleted after the backup is deleted again after the
// restore, and with it the file the restore wrote back.
func TestRestoreDeletesAgainTheFilesOfDeletedSubmissions(t *testing.T) {
	e := newBackupEnvWith(t, []*schema.Collection{forms.Collection()})
	e.addFormFile()
	archive := e.backup()
	e.client.Travel(time.Minute)
	ctx := e.client.Context()
	n, err := e.cms.store.DeleteSubmissions(ctx, access.SystemPrincipal("Test"), store.SubmissionChange{Form: backupForm, IDs: []string{backupSub}})
	if err != nil || n != 1 {
		t.Fatalf("delete: %d, %v", n, err)
	}
	if e.formFileExists(formFilePath) {
		t.Fatal("deleting the submission left its file")
	}
	out := e.client.Command("pannier:restore --yes " + archive).AssertSuccessful()
	out.AssertErrorOutputContains("Deleted again 1 submission")
	if e.formFileExists(formFilePath) {
		t.Errorf("the restore left the file of a submission deleted since the backup\n%s%s", out.Stdout, out.Stderr)
	}
	if left, err := db.Table(store.SubmissionFilesTable).Count(ctx); err != nil || left != 0 {
		t.Errorf("file rows left: %d, %v", left, err)
	}
}

// A format 1 archive, from before backups held the forms' files, still
// restores, and says it holds none.
func TestFormatOneArchiveStillRestores(t *testing.T) {
	e := newBackupEnvWith(t, []*schema.Collection{forms.Collection()})
	e.addAuthor("Ada")
	e.addFormFile()
	archive := e.backup()
	old := filepath.Join(t.TempDir(), "old.tar.gz")
	rewrite(t, archive, old, false, func(name string, data []byte) []byte {
		if backup.IsFormFile(name) {
			return nil
		}
		return changeManifest(t, func(m map[string]any) {
			m["format"] = 1
			delete(m, "form_files")
		})(name, data)
	})
	e.addAuthor("Bob")
	out := e.client.Command("pannier:restore --yes " + old).AssertSuccessful()
	out.AssertOutputContains("made before backups held them")
	if got := e.authors(); !slices.Equal(got, []string{"Ada"}) {
		t.Errorf("authors after restoring a format 1 archive: %v", got)
	}
	if !e.formFileExists(formFilePath) {
		t.Error("restoring a format 1 archive removed a form's file")
	}
}

func TestRestoreRefusesFormFilesItCannotPlace(t *testing.T) {
	e := newBackupEnvWith(t, []*schema.Collection{forms.Collection()})
	e.addFormFile()
	archive := e.backup()

	// Files the manifest does not list.
	bad := filepath.Join(t.TempDir(), "unlisted.tar.gz")
	rewrite(t, archive, bad, false, changeManifest(t, func(m map[string]any) { delete(m, "form_files") }))
	e.client.Command("pannier:restore --yes " + bad).AssertExitCode(1).
		AssertErrorOutputContains("Nothing was changed").AssertErrorOutputContains("that its manifest does not list")

	// A site without the forms collection has nowhere to put them.
	other := newBackupEnv(t)
	other.client.Command("pannier:restore --yes " + archive).AssertExitCode(1).
		AssertErrorOutputContains("Nothing was changed").AssertErrorOutputContains("has no forms collection")
}

package store_test

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"go.laravel.com/db"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/internal/audit"
	"github.com/panniercms/pannier/internal/forms"
	"github.com/panniercms/pannier/internal/forms/samples"
	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/internal/testdb"
	"github.com/panniercms/pannier/internal/version"
	"github.com/panniercms/pannier/schema"
)

// filesDisk is a memory disk that can fail on purpose and says when each
// file last changed.
type filesDisk struct {
	memoryDisk
	mu          sync.Mutex
	changed     map[string]time.Time
	writes      int
	failWriteAt int // fail the nth write, from 1; 0 never
	failDelete  bool
}

func newFilesDisk() *filesDisk {
	return &filesDisk{memoryDisk: memoryDisk{files: map[string][]byte{}}, changed: map[string]time.Time{}}
}

func (d *filesDisk) WriteStream(ctx context.Context, path string, r io.Reader) error {
	d.mu.Lock()
	d.writes++
	fail := d.failWriteAt > 0 && d.writes == d.failWriteAt
	d.changed[path] = time.Now()
	d.mu.Unlock()
	if fail {
		return errors.New("disk full")
	}
	return d.memoryDisk.WriteStream(ctx, path, r)
}

func (d *filesDisk) Delete(ctx context.Context, path string) error {
	if d.failDelete {
		return errors.New("disk unavailable")
	}
	return d.memoryDisk.Delete(ctx, path)
}

func (d *filesDisk) LastModified(_ context.Context, path string) (time.Time, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.changed[path], nil
}

const jobsForm = "0193f2a0-0000-7000-8000-000000000001"

// jobForm is a published form with a required CV and optional photos.
func jobForm() *forms.Definition {
	d := forms.Parse(map[string]any{"id": jobsForm, "slug": "jobs", "status": "open", "_version": int64(1), forms.FieldFields: []any{
		map[string]any{"_type": "form_text", "name": "name", "label": "Name", "required": true},
		map[string]any{"_type": "form_file", "name": "cv", "label": "CV", "required": true, "accept": []any{"pdf", "docx"}},
		map[string]any{"_type": "form_file", "name": "photos", "label": "Photos", "accept": []any{"jpeg", "png"}, "max_files": 3},
	}})
	return &d
}

func setupFiles(t *testing.T, options ...store.Option) (context.Context, *store.Store, *filesDisk) {
	t.Helper()
	reg, err := schema.NewRegistry(&schema.Collection{Name: "posts", Fields: []*schema.Field{schema.Text("title")}})
	if err != nil {
		t.Fatal(err)
	}
	migrations := append([]db.Migration{version.Migration, version.CauseMigration, store.SubmissionsMigration, store.SubmissionFilesMigration}, audit.Migrations...)
	ctx := testdb.Open(t, migrations...)
	disk := newFilesDisk()
	options = append([]store.Option{store.WithSubmissionFiles(disk, "private")}, options...)
	return ctx, store.New(reg, options...), disk
}

func sent(t *testing.T, field, name string, data []byte) forms.Upload {
	t.Helper()
	path := filepath.Join(t.TempDir(), "upload")
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	return forms.Upload{Field: field, Name: name, Size: int64(len(data)), Open: func() (forms.UploadFile, error) { return os.Open(path) }}
}

func submitInput(t *testing.T, files ...forms.Upload) store.SubmitInput {
	return store.SubmitInput{
		Form: jobForm(), Answers: map[string]any{"name": "Ada"}, Locale: "en",
		Check: forms.Check{Messages: forms.DefaultMessages, Chain: []string{"en"}},
		Files: files, FileLimits: forms.FileLimits{MaxFileSize: 20 << 20, MaxUpload: 25 << 20},
	}
}

func fileRows(t *testing.T, ctx context.Context) int {
	t.Helper()
	n, err := db.Table(store.SubmissionFilesTable).Count(ctx)
	if err != nil {
		t.Fatal(err)
	}
	return n
}

func submissionRows(t *testing.T, ctx context.Context) int {
	t.Helper()
	n, err := db.Table(store.SubmissionsTable).Count(ctx)
	if err != nil {
		t.Fatal(err)
	}
	return n
}

func TestSubmitWritesFilesAndTheirRows(t *testing.T) {
	ctx, s, disk := setupFiles(t)
	in := submitInput(t, sent(t, "photos", "a.jpg", samples.JPEG()), sent(t, "cv", `C:\Users\ada\My CV.pdf`, samples.PDF()), sent(t, "photos", "b.png", samples.PNG()))
	res, err := s.Submit(ctx, access.GuestPrincipal(), in)
	if err != nil {
		t.Fatal(err)
	}
	sub := res.Submission
	if len(sub.Files) != 3 || disk.count() != 3 || fileRows(t, ctx) != 3 {
		t.Fatalf("files %d, on the disk %d, rows %d", len(sub.Files), disk.count(), fileRows(t, ctx))
	}
	cv := sub.Files[1]
	if cv.Field != "cv" || cv.Name != "My CV.pdf" || cv.Type != "application/pdf" || len(cv.SHA256) != 64 {
		t.Fatalf("cv: %+v", cv)
	}
	// Each file is at submissions/<form>/<id>, with no extension; data
	// holds the IDs under each field, in the order sent.
	for _, f := range sub.Files {
		if !disk.has("submissions/" + jobsForm + "/" + f.ID) {
			t.Errorf("%s is not at its path: %v", f.Name, disk.under("submissions"))
		}
	}
	photos, _ := sub.Data["photos"].([]string)
	if len(photos) != 2 || photos[0] != sub.Files[0].ID || photos[1] != sub.Files[2].ID {
		t.Fatalf("data: %v", sub.Data)
	}
	read, err := s.FindSubmission(ctx, sub.ID)
	if err != nil || len(read.Files) != 3 || read.Files[1].Name != "My CV.pdf" {
		t.Fatalf("read back: %+v %v", read.Files, err)
	}
	stored, err := s.FindSubmissionFile(ctx, sub.ID, cv.ID)
	if err != nil || stored.Path != "submissions/"+jobsForm+"/"+cv.ID || stored.Disk != "private" {
		t.Fatalf("stored: %+v %v", stored, err)
	}
	if _, err := s.FindSubmissionFile(ctx, "0193f2a0-0000-7000-8000-0000000000ff", cv.ID); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("another submission's file: %v", err)
	}
}

func TestSubmitRefusingAFileWritesNothing(t *testing.T) {
	ctx, s, disk := setupFiles(t)
	_, err := s.Submit(ctx, access.GuestPrincipal(), submitInput(t, sent(t, "cv", "cv.pdf", samples.EXE())))
	var fe *store.FormError
	if !errors.As(err, &fe) || fe.Status != 422 || len(fe.Errors.Map()["cv"]) != 1 {
		t.Fatalf("an executable: %v", err)
	}
	if disk.count() != 0 || fileRows(t, ctx) != 0 || submissionRows(t, ctx) != 0 {
		t.Fatalf("left %d files, %d file rows, %d submissions", disk.count(), fileRows(t, ctx), submissionRows(t, ctx))
	}
}

// Risk: a file left after a failed write.
func TestFailedSubmitsLeaveNoFileAndNoRow(t *testing.T) {
	refuse := store.Hooks{Name: "refuse", BeforeWrite: func(ctx context.Context, e *store.Event) error {
		return store.Invalid("cv", "Not this one.")
	}}
	failCommit := store.Hooks{Name: "fail", BeforeCommit: func(ctx context.Context, e store.Event) error {
		return errors.New("crm down")
	}}
	for name, c := range map[string]struct {
		options []store.Option
		setup   func(t *testing.T, ctx context.Context, disk *filesDisk)
	}{
		"a BeforeWrite hook that refuses":   {options: []store.Option{store.WithHooks(access.Submissions, refuse)}},
		"a BeforeCommit hook that fails":    {options: []store.Option{store.WithHooks(access.Submissions, failCommit)}},
		"a disk that fails on the second":   {setup: func(t *testing.T, ctx context.Context, disk *filesDisk) { disk.failWriteAt = 2 }},
		"a hook, and a disk that fails too": {options: []store.Option{store.WithHooks(access.Submissions, store.Hooks{BeforeWrite: func(context.Context, *store.Event) error { return nil }})}, setup: func(t *testing.T, ctx context.Context, disk *filesDisk) { disk.failWriteAt = 2 }},
		"a database error on the files insert": {setup: func(t *testing.T, ctx context.Context, disk *filesDisk) {
			if _, err := db.Exec(ctx, "DROP TABLE "+store.SubmissionFilesTable); err != nil {
				t.Fatal(err)
			}
		}},
	} {
		t.Run(name, func(t *testing.T) {
			ctx, s, disk := setupFiles(t, c.options...)
			if c.setup != nil {
				c.setup(t, ctx, disk)
			}
			_, err := s.Submit(ctx, access.GuestPrincipal(), submitInput(t, sent(t, "cv", "cv.pdf", samples.PDF()), sent(t, "photos", "a.jpg", samples.JPEG())))
			if err == nil {
				t.Fatal("the submit succeeded")
			}
			if disk.count() != 0 || submissionRows(t, ctx) != 0 {
				t.Fatalf("left %v on the disk and %d submissions", disk.under("submissions"), submissionRows(t, ctx))
			}
			if name != "a database error on the files insert" && fileRows(t, ctx) != 0 {
				t.Fatalf("left %d file rows", fileRows(t, ctx))
			}
		})
	}
}

func TestHooksSeeTheFilesBeforeTheyAreStoredOnly(t *testing.T) {
	var before, commit []store.SubmittedFile
	afterFiles := -1
	var read string
	hooks := store.Hooks{
		BeforeWrite: func(ctx context.Context, e *store.Event) error {
			before = e.Files
			for _, f := range e.Files {
				r, err := f.Open()
				if err != nil {
					return err
				}
				b, _ := io.ReadAll(r)
				_ = r.Close()
				if f.Field == "cv" {
					read = string(b)
				}
				if f.Field == "photos" && strings.HasPrefix(f.Name, "bad") {
					return store.Invalid("photos", "This photo did not pass the scan.")
				}
			}
			e.Files = nil // A copy: changing it changes nothing.
			return nil
		},
		BeforeCommit: func(ctx context.Context, e store.Event) error { commit = e.Files; return nil },
		AfterWrite:   func(ctx context.Context, e store.Event) { afterFiles = len(e.Files) },
	}
	ctx, s, disk := setupFiles(t, store.WithHooks(access.Submissions, hooks))

	// A hook refuses one file: a 422 on its field, nothing stored.
	_, err := s.Submit(ctx, access.GuestPrincipal(), submitInput(t, sent(t, "cv", "cv.pdf", samples.PDF()), sent(t, "photos", "bad.jpg", samples.JPEG())))
	var fe *store.FormError
	if !errors.As(err, &fe) || fe.Errors.Map()["photos"][0] != "This photo did not pass the scan." {
		t.Fatalf("the hook's refusal: %v", err)
	}
	if disk.count() != 0 {
		t.Fatalf("a refused submission left %d files", disk.count())
	}

	res, err := s.Submit(ctx, access.GuestPrincipal(), submitInput(t, sent(t, "cv", "cv.pdf", samples.PDF())))
	if err != nil {
		t.Fatal(err)
	}
	if len(before) != 1 || before[0].Type != "application/pdf" || before[0].Extension != "pdf" || before[0].SHA256 != res.Submission.Files[0].SHA256 {
		t.Fatalf("BeforeWrite saw %+v", before)
	}
	if read != string(samples.PDF()) {
		t.Fatalf("BeforeWrite read %q", read)
	}
	if len(commit) != 1 || disk.count() != 1 {
		t.Fatalf("BeforeCommit saw %d files; the disk holds %d", len(commit), disk.count())
	}
	if afterFiles != 0 {
		t.Fatalf("AfterWrite saw %d files, want none", afterFiles)
	}
}

func TestARepeatStoresNoSecondFile(t *testing.T) {
	ctx, s, disk := setupFiles(t)
	in := submitInput(t, sent(t, "cv", "cv.pdf", samples.PDF()))
	in.IdempotencyKey = "once"
	first, err := s.Submit(ctx, access.GuestPrincipal(), in)
	if err != nil {
		t.Fatal(err)
	}
	again, err := s.Submit(ctx, access.GuestPrincipal(), in)
	if err != nil || !again.Repeat || again.Submission.ID != first.Submission.ID {
		t.Fatalf("repeat: %+v %v", again, err)
	}
	if disk.count() != 1 || fileRows(t, ctx) != 1 || len(again.Submission.Files) != 1 {
		t.Fatalf("after a repeat: %d files, %d rows", disk.count(), fileRows(t, ctx))
	}
}

func TestTheHoneypotsFilesAreNotWritten(t *testing.T) {
	ctx, s, disk := setupFiles(t)
	in := submitInput(t, sent(t, "cv", "cv.pdf", samples.PDF()))
	in.Spam = store.SpamHoneypot
	res, err := s.Submit(ctx, access.GuestPrincipal(), in)
	if err != nil || !res.Spam() {
		t.Fatalf("honeypot: %+v %v", res, err)
	}
	if disk.count() != 0 || fileRows(t, ctx) != 1 || len(res.Submission.Files) != 1 {
		t.Fatalf("the honeypot's files: %d on the disk, %d rows", disk.count(), fileRows(t, ctx))
	}
	f, _ := s.FindSubmissionFile(ctx, res.Submission.ID, res.Submission.Files[0].ID)
	if _, err := s.OpenSubmissionFile(ctx, f); err == nil {
		t.Fatal("a file never written opened")
	}
	// Spam from a hook may be a real person: the files are kept.
	ctx, s, disk = setupFiles(t, store.WithHooks(access.Submissions, store.Hooks{BeforeWrite: func(context.Context, *store.Event) error { return store.MarkSpam("scanner unavailable") }}))
	res, err = s.Submit(ctx, access.GuestPrincipal(), submitInput(t, sent(t, "cv", "cv.pdf", samples.PDF())))
	if err != nil || !res.Spam() || disk.count() != 1 {
		t.Fatalf("hook spam: %v, %d files", err, disk.count())
	}
}

func TestTheDailyBudgetOfAFormsFiles(t *testing.T) {
	ctx, s, disk := setupFiles(t)
	pdf := samples.PDF()
	in := submitInput(t, sent(t, "cv", "cv.pdf", pdf))
	in.FileBytesPerDay = int64(len(pdf)) * 2
	for range 2 {
		if _, err := s.Submit(ctx, access.GuestPrincipal(), in); err != nil {
			t.Fatal(err)
		}
	}
	_, err := s.Submit(ctx, access.GuestPrincipal(), in)
	var fe *store.FormError
	if !errors.As(err, &fe) || fe.Status != 422 || fe.Errors.Map()["cv"][0] != "This form is not taking files just now. Try again later." {
		t.Fatalf("over the budget: %v", err)
	}
	if disk.count() != 2 {
		t.Fatalf("the refused submission left its file: %d on the disk", disk.count())
	}
	// A honeypot's files never count.
	in.Spam, in.FileBytesPerDay = store.SpamHoneypot, int64(len(pdf))*3
	for range 3 {
		if _, err := s.Submit(ctx, access.GuestPrincipal(), in); err != nil {
			t.Fatal(err)
		}
	}
	in.Spam = ""
	if _, err := s.Submit(ctx, access.GuestPrincipal(), in); err != nil {
		t.Fatalf("the honeypot's files counted: %v", err)
	}
}

func TestADeletedSubmissionsFilesGoAfterTheCommit(t *testing.T) {
	ctx, s, disk := setupFiles(t)
	res, err := s.Submit(ctx, access.GuestPrincipal(), submitInput(t, sent(t, "cv", "cv.pdf", samples.PDF()), sent(t, "photos", "a.jpg", samples.JPEG())))
	if err != nil {
		t.Fatal(err)
	}
	id := res.Submission.ID
	// A rollback removes nothing.
	rollback := errors.New("rolled back")
	err = db.Transaction(ctx, func(ctx context.Context) error {
		if _, _, err := s.ReapplyDeletions(ctx, []string{id}, nil); err != nil {
			return err
		}
		return rollback
	})
	if !errors.Is(err, rollback) || disk.count() != 2 || fileRows(t, ctx) != 2 {
		t.Fatalf("after a rollback: %v, %d files, %d rows", err, disk.count(), fileRows(t, ctx))
	}
	if n, _, err := s.ReapplyDeletions(ctx, []string{id}, nil); err != nil || n != 1 {
		t.Fatalf("re-applied: %d %v", n, err)
	}
	if disk.count() != 0 || fileRows(t, ctx) != 0 {
		t.Fatalf("after a deletion: %d files, %d rows", disk.count(), fileRows(t, ctx))
	}
}

func TestRetentionDeletesFilesAndCountsThem(t *testing.T) {
	ctx, s, disk := setupFiles(t)
	in := submitInput(t, sent(t, "cv", "cv.pdf", samples.PDF()))
	in.Form.Retention = 30
	if _, err := s.Submit(ctx, access.GuestPrincipal(), in); err != nil {
		t.Fatal(err)
	}
	pruned, err := s.PruneSubmissions(ctx, time.Now().Add(31*24*time.Hour))
	if err != nil || pruned[jobsForm] != 1 {
		t.Fatalf("prune: %v %v", pruned, err)
	}
	if disk.count() != 0 {
		t.Fatalf("the prune left %d files", disk.count())
	}
	var rows []struct {
		Data string `db:"data"`
	}
	if err := db.Table(audit.Table).WhereEq("event", store.AuditSubmissionPruned).Select("data").GetInto(ctx, &rows); err != nil || len(rows) != 1 || !strings.Contains(rows[0].Data, `"files":1`) {
		t.Fatalf("the event: %+v %v", rows, err)
	}
}

// Risk: a crash between commit and delete.
func TestTheSweepRemovesFilesNoRowNamesADayLater(t *testing.T) {
	ctx, s, disk := setupFiles(t)
	in := submitInput(t, sent(t, "cv", "cv.pdf", samples.PDF()))
	in.Form.Retention = 30
	kept, err := s.Submit(ctx, access.GuestPrincipal(), submitInput(t, sent(t, "cv", "kept.pdf", samples.PDF())))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Submit(ctx, access.GuestPrincipal(), in); err != nil {
		t.Fatal(err)
	}
	// The delete after the commit fails: the file stays.
	disk.failDelete = true
	now := time.Now().Add(31 * 24 * time.Hour)
	if _, err := s.PruneSubmissions(ctx, now); err != nil {
		t.Fatal(err)
	}
	disk.failDelete = false
	if disk.count() != 2 {
		t.Fatalf("the disk holds %d files, want the kept one and the one not deleted", disk.count())
	}
	// A file a crash left less than a day ago stays too.
	fresh := "submissions/" + jobsForm + "/0193f2a0-0000-7000-8000-0000000000aa"
	_ = disk.WriteStream(ctx, fresh, strings.NewReader("crash"))
	disk.changed[fresh] = now.Add(-time.Hour)

	// Old files of the application's own, in a directory of the same name,
	// are not Pannier's to delete.
	own := []string{"submissions/2024/report.pdf", "submissions/readme.txt", "submissions/" + jobsForm + "/notes.txt", "submissions/" + jobsForm + "/old/0193f2a0-0000-7000-8000-0000000000bb"}
	for _, p := range own {
		_ = disk.WriteStream(ctx, p, strings.NewReader("the site's"))
		disk.changed[p] = now.Add(-90 * 24 * time.Hour)
	}

	n, err := s.SweepSubmissionFiles(ctx, now)
	if err != nil || n != 1 {
		t.Fatalf("sweep: %d %v", n, err)
	}
	for _, p := range own {
		if !disk.has(p) {
			t.Errorf("the sweep deleted %s, which is not Pannier's", p)
		}
		_ = disk.Delete(ctx, p)
	}
	if !disk.has(fresh) || !disk.has("submissions/"+jobsForm+"/"+kept.Submission.Files[0].ID) || disk.count() != 2 {
		t.Fatalf("after the sweep: %v", disk.under("submissions"))
	}
}

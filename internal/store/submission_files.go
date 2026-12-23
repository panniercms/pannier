package store

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"go.laravel.com/db"
	lschema "go.laravel.com/schema"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/internal/audit"
	"github.com/panniercms/pannier/internal/brand"
	"github.com/panniercms/pannier/internal/forms"
)

// The files visitors send with forms (ADR 0034, phase 4). Each is a row of
// pannier_submission_files and a file at submissions/<form id>/<file id>
// on the forms disk (forms.Config.Disk), a private disk: the path has no
// extension and never the visitor's name, which is kept, cleaned, for the
// download only. A file is written to the disk only once it passed the
// checks, and deleted with its submission after the commit; a file left
// with no row, by a crash, goes in the prune's sweep a day later.

// SubmissionFilesTable holds the files of submissions.
var SubmissionFilesTable = brand.Table("submission_files")

// SubmissionFilesDir is the directory of the forms disk that holds the
// files, one directory per form.
const SubmissionFilesDir = "submissions"

// SubmissionFilesMigration creates the files of submissions. path is null
// for a file the honeypot caught, which is never written.
var SubmissionFilesMigration = db.Migration{
	Name: "2026_12_22_000100_create_pannier_submission_files_table",
	Run: func(ctx context.Context) error {
		return lschema.Create(ctx, SubmissionFilesTable, func(table *lschema.Blueprint) {
			table.UUID("id").Primary()
			table.UUID("submission_id").Index()
			table.Foreign("submission_id").References(SubmissionsTable, "id").CascadeOnDelete()
			table.UUID("form_id")
			table.String("field").Length(63)
			table.String("disk").Length(100)
			table.String("path").Length(200).Nullable().Unique()
			table.String("name").Length(255)
			table.String("mime_type").Length(100)
			table.BigInteger("size")
			table.String("sha256").Length(64)
			table.Timestamp("created_at")
			table.Index("form_id", "created_at")
		})
	},
}

// AuditSubmissionFileDownloaded is a file of a submission downloaded: data
// has the form, the submission, the file's ID and its size, never its
// name.
const AuditSubmissionFileDownloaded = audit.SubmissionFileDownloaded

// SubmissionFile is a file a visitor sent with a submission, as reads
// return it.
type SubmissionFile struct {
	ID string `json:"id"`
	// Field is the file field it was sent under.
	Field string `json:"field"`
	// Name is the name the visitor's browser gave, cleaned: for the
	// download only, never a path.
	Name string `json:"name"`
	// Type is the MIME type judged from its bytes.
	Type      string    `json:"type"`
	Size      int64     `json:"size"`
	SHA256    string    `json:"sha256"`
	CreatedAt time.Time `json:"created_at"`
}

// SubmittedFile is a file of a submission being made, as Event.Files
// gives it to the BeforeWrite and BeforeCommit hooks: what the checks
// found, and Open on the temporary file, to read its bytes (a virus scan,
// a comparison with a list of known bad files). It is a copy: changing
// it changes nothing.
type SubmittedFile struct {
	Field     string
	Name      string
	Type      string
	Extension string
	Size      int64
	SHA256    string
	Open      func() (io.ReadSeekCloser, error)
}

// StoredFile is a file of a submission with where it is kept, for a
// download.
type StoredFile struct {
	SubmissionFile
	SubmissionID string
	FormID       string
	Disk         string
	// Path is empty for a file never written: the honeypot caught it.
	Path string
}

// submissionFiles is the forms disk.
type submissionFiles struct {
	disk MediaDisk
	name string
}

// WithSubmissionFiles sets the disk that keeps the files visitors send
// with forms, and its name, recorded with each file.
func WithSubmissionFiles(disk MediaDisk, name string) Option {
	return func(s *Store) { s.files = &submissionFiles{disk: disk, name: name} }
}

// SubmissionFilesDisk returns the forms disk's name, or "" without one.
func (s *Store) SubmissionFilesDisk() string {
	if s.files == nil {
		return ""
	}
	return s.files.name
}

// ErrNoSubmissionFiles is returned when a submission brings files and the
// store has no disk for them.
var ErrNoSubmissionFiles = errors.New("store: no disk is set for the files of submissions (WithSubmissionFiles)")

// ErrSubmissionFileMissing is a download of a file that is not kept: the
// honeypot caught its submission, so it was never written, or it is
// missing from the disk, as after a restore that left the forms' files
// out.
var ErrSubmissionFileMissing = errors.New("store: the file is not kept: the spam trap caught its submission, or a restore left it out")

// pendingFile is an accepted file of a submission being made.
type pendingFile struct {
	forms.Accepted
	id, path string
	written  bool
}

// write copies the file from its temporary file to the disk.
func (f *pendingFile) write(ctx context.Context, disk MediaDisk) error {
	file, err := f.Open()
	if err != nil {
		return err
	}
	defer func() { _ = file.Close() }() // Read only.
	if err := disk.WriteStream(ctx, f.path, file); err != nil {
		return fmt.Errorf("store: write a file of a submission: %w", err)
	}
	f.written = true
	return nil
}

// submittedFiles is what Event.Files gives hooks.
func submittedFiles(pending []*pendingFile) []SubmittedFile {
	if len(pending) == 0 {
		return nil
	}
	out := make([]SubmittedFile, 0, len(pending))
	for _, f := range pending {
		open := f.Open
		out = append(out, SubmittedFile{
			Field: f.Field, Name: f.CheckedFile.Name, Type: f.MIME, Extension: f.Extension, Size: f.Size, SHA256: f.SHA256,
			Open: func() (io.ReadSeekCloser, error) { return open() },
		})
	}
	return out
}

// removeWritten deletes the files a failed submission wrote. ctx may be
// cancelled already: the deletes run without it.
func (s *Store) removeWritten(ctx context.Context, pending []*pendingFile) {
	ctx = context.WithoutCancel(ctx)
	for _, f := range pending {
		if !f.written {
			continue
		}
		if err := s.files.disk.Delete(ctx, f.path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			slog.ErrorContext(ctx, "pannier: could not remove a file of a submission that was not stored; the forms prune removes it", "form", path.Base(path.Dir(f.path)), "error", err)
			continue
		}
		f.written = false
	}
}

// fileBytesToday is how many bytes of files form stored in the day before
// now. Files the honeypot caught were never stored and do not count.
func fileBytesToday(ctx context.Context, form string, now time.Time) (int64, error) {
	var rows []struct {
		N *int64 `db:"n"`
	}
	err := db.Table(SubmissionFilesTable).WhereEq("form_id", form).WhereGe("created_at", now.Add(-24*time.Hour).UTC()).
		WhereNotNull("path").SelectRaw("SUM(size) AS n").GetInto(ctx, &rows)
	if err != nil || len(rows) == 0 || rows[0].N == nil {
		return 0, err
	}
	return *rows[0].N, nil
}

// insertFiles writes the rows of a submission's files.
func (s *Store) insertFiles(ctx context.Context, sub *Submission, pending []*pendingFile) error {
	for _, f := range pending {
		if err := db.Table(SubmissionFilesTable).Insert(ctx, db.Values{
			"id": f.id, "submission_id": sub.ID, "form_id": sub.FormID, "field": f.Field, "disk": s.files.name,
			"path": nullable(storedPath(f)), "name": clip(f.CheckedFile.Name, 255), "mime_type": f.MIME, "size": f.Size, "sha256": f.SHA256,
			"created_at": sub.CreatedAt,
		}); err != nil {
			return err
		}
		sub.Files = append(sub.Files, SubmissionFile{ID: f.id, Field: f.Field, Name: clip(f.CheckedFile.Name, 255), Type: f.MIME, Size: f.Size, SHA256: f.SHA256, CreatedAt: sub.CreatedAt})
	}
	return nil
}

// storedPath is where a file is kept, or "" for one never written.
func storedPath(f *pendingFile) string {
	if f.path == "" {
		return ""
	}
	return f.path
}

// filePath is where a file of form is kept.
func filePath(form, id string) string { return SubmissionFilesDir + "/" + form + "/" + id }

// isFilePath reports whether p is one filePath gives: the directory, a
// form's ID and a file's ID. The sweep deletes nothing else, since the
// disk is the application's and may hold its own submissions/ files.
func isFilePath(p string) bool {
	rest, ok := strings.CutPrefix(p, SubmissionFilesDir+"/")
	if !ok {
		return false
	}
	form, id, ok := strings.Cut(rest, "/")
	return ok && len(form) == 36 && len(id) == 36 && validUUID(form) && validUUID(id)
}

// --- Reading -----------------------------------------------------------------

type fileRow struct {
	ID           string    `db:"id"`
	SubmissionID string    `db:"submission_id"`
	FormID       string    `db:"form_id"`
	Field        string    `db:"field"`
	Disk         string    `db:"disk"`
	Path         *string   `db:"path"`
	Name         string    `db:"name"`
	MIMEType     string    `db:"mime_type"`
	Size         int64     `db:"size"`
	SHA256       string    `db:"sha256"`
	CreatedAt    time.Time `db:"created_at"`
}

var fileColumns = []string{"id", "submission_id", "form_id", "field", "disk", "path", "name", "mime_type", "size", "sha256", "created_at"}

func (r fileRow) file() SubmissionFile {
	return SubmissionFile{ID: r.ID, Field: r.Field, Name: r.Name, Type: r.MIMEType, Size: r.Size, SHA256: r.SHA256, CreatedAt: r.CreatedAt.UTC()}
}

// withFiles reads the files of subs into each one's Files, in the order
// they were sent.
func withFiles(ctx context.Context, subs []Submission) error {
	if len(subs) == 0 {
		return nil
	}
	ids := make([]string, 0, len(subs))
	for i := range subs {
		ids = append(ids, subs[i].ID)
	}
	files, err := SubmissionFilesOf(ctx, ids)
	if err != nil {
		return err
	}
	for i := range subs {
		subs[i].Files = files[subs[i].ID]
	}
	return nil
}

// SubmissionFilesOf reads the files of the submissions ids, by submission,
// in the order they were sent. It checks no permission: the caller has
// read the submissions themselves.
func SubmissionFilesOf(ctx context.Context, ids []string) (map[string][]SubmissionFile, error) {
	out := map[string][]SubmissionFile{}
	if len(ids) == 0 || !audit.Ready(ctx, SubmissionFilesTable) {
		return out, nil
	}
	for chunk := range slices.Chunk(ids, 500) {
		var rows []fileRow
		if err := db.Table(SubmissionFilesTable).WhereIn("submission_id", chunk).Select(fileColumns...).OrderBy("id").GetInto(ctx, &rows); err != nil {
			return nil, err
		}
		for _, r := range rows {
			out[r.SubmissionID] = append(out[r.SubmissionID], r.file())
		}
	}
	return out, nil
}

// FilesOf returns the files sent under the field name, in the order its
// answer lists them.
func (s Submission) FilesOf(name string) []SubmissionFile {
	ids, _ := s.Data[name].([]any)
	var out []SubmissionFile
	for _, v := range ids {
		id, _ := v.(string)
		for _, f := range s.Files {
			if f.ID == id && f.Field == name {
				out = append(out, f)
			}
		}
	}
	return out
}

// SubmissionFileFor returns a file of a submission, for p, who needs read
// on its form's submissions: ErrNotFound for a submission that does not
// exist or a file that is not one of its own.
func (s *Store) SubmissionFileFor(ctx context.Context, p access.Principal, submissionID, fileID string) (StoredFile, error) {
	f, err := s.FindSubmissionFile(ctx, submissionID, fileID)
	if err != nil {
		return StoredFile{}, err
	}
	if err := s.AllowSubmissions(ctx, p, access.Read, f.FormID); err != nil {
		return StoredFile{}, err
	}
	return f, nil
}

// FindSubmissionFile returns a file of a submission without a permission
// check, for code (Pannier.Forms().OpenFile).
func (s *Store) FindSubmissionFile(ctx context.Context, submissionID, fileID string) (StoredFile, error) {
	if _, err := uuid.Parse(submissionID); err != nil {
		return StoredFile{}, ErrNotFound
	}
	if _, err := uuid.Parse(fileID); err != nil {
		return StoredFile{}, ErrNotFound
	}
	var rows []fileRow
	if err := db.Table(SubmissionFilesTable).WhereEq("id", fileID).WhereEq("submission_id", submissionID).
		Select(fileColumns...).Limit(1).GetInto(ctx, &rows); err != nil {
		return StoredFile{}, err
	}
	if len(rows) == 0 {
		return StoredFile{}, ErrNotFound
	}
	r := rows[0]
	return StoredFile{SubmissionFile: r.file(), SubmissionID: r.SubmissionID, FormID: r.FormID, Disk: r.Disk, Path: deref(r.Path)}, nil
}

// OpenSubmissionFile opens a stored file on the forms disk. A file never
// written, or missing from the disk, is an error that matches
// fs.ErrNotExist.
func (s *Store) OpenSubmissionFile(ctx context.Context, f StoredFile) (io.ReadCloser, error) {
	if f.Path == "" || s.files == nil || f.Disk != s.files.name {
		return nil, fs.ErrNotExist
	}
	return s.files.disk.ReadStream(ctx, f.Path)
}

// RecordFileDownload records submission.file_downloaded: the form, the
// submission, the file's ID and its size, never its name, which is
// personal data.
func (s *Store) RecordFileDownload(ctx context.Context, p access.Principal, f StoredFile) error {
	_, err := audit.Record(ctx, audit.Event{
		Event: AuditSubmissionFileDownloaded, Subject: access.SubmissionsOf(f.FormID), SubjectID: f.SubmissionID,
		Data: map[string]any{"form": f.FormID, "title": s.formTitle(ctx, f.FormID), "submission": f.SubmissionID, "file": f.ID, "size": f.Size},
	}.Actor(p))
	return err
}

// --- Deleting ----------------------------------------------------------------

// removeFiles deletes the rows of the files of the submissions ids and,
// once the transaction commits, the files themselves. It returns how many
// files the submissions had. A file that cannot be deleted is logged and
// left to the sweep.
func (s *Store) removeFiles(ctx context.Context, ids []string) (int, error) {
	var rows []struct {
		Disk string  `db:"disk"`
		Path *string `db:"path"`
	}
	if err := db.Table(SubmissionFilesTable).WhereIn("submission_id", ids).Select("disk", "path").GetInto(ctx, &rows); err != nil {
		return 0, err
	}
	if len(rows) == 0 {
		return 0, nil
	}
	if _, err := db.Table(SubmissionFilesTable).WhereIn("submission_id", ids).Delete(ctx); err != nil {
		return 0, err
	}
	var paths []string
	for _, r := range rows {
		if r.Path == nil || *r.Path == "" {
			continue
		}
		if s.files == nil || r.Disk != s.files.name {
			slog.WarnContext(ctx, "pannier: a file of a deleted submission is on a disk that is no longer the forms disk; delete it there by hand", "disk", r.Disk)
			continue
		}
		paths = append(paths, *r.Path)
	}
	if len(paths) > 0 {
		files := s.files
		err := db.AfterCommit(ctx, func(ctx context.Context) error {
			ctx = context.WithoutCancel(ctx)
			failed := 0
			for _, p := range paths {
				if err := files.disk.Delete(ctx, p); err != nil && !errors.Is(err, fs.ErrNotExist) {
					failed++
				}
			}
			if failed > 0 {
				slog.ErrorContext(ctx, "pannier: could not remove files of deleted submissions; the forms prune removes them a day later", "count", failed)
			}
			return nil
		})
		if err != nil {
			return 0, err
		}
	}
	return len(rows), nil
}

// removeFormFiles deletes the directory of a deleted form's files once the
// transaction commits.
func (s *Store) removeFormFiles(ctx context.Context, formID string) error {
	// A form's ID is a UUID: anything else has no directory of its own.
	if s.files == nil || !validUUID(formID) {
		return nil
	}
	files := s.files
	return db.AfterCommit(ctx, func(ctx context.Context) error {
		ctx = context.WithoutCancel(ctx)
		if err := files.disk.DeleteDirectory(ctx, SubmissionFilesDir+"/"+formID); err != nil {
			slog.ErrorContext(ctx, "pannier: could not remove the files of a deleted form; the forms prune removes them a day later", "form", formID, "error", err)
		}
		return nil
	})
}

func validUUID(s string) bool { return uuid.Validate(s) == nil }

// --- The sweep ---------------------------------------------------------------

// lastModified is a disk that says when a file last changed, as Laravel
// Go's disks do.
type lastModified interface {
	LastModified(ctx context.Context, path string) (time.Time, error)
}

// SweepSubmissionFiles deletes the files on the forms disk that no
// submission's row names and that last changed more than a day before
// now: left by a crash between a file's write and the commit, or between
// the commit and the delete, or by a restore whose database does not name
// them. Only paths filePath gives are looked at, so the application's own
// files are left alone; two sites must not share one disk, since each
// would sweep the other's. It returns how many it deleted, and never logs a
// name. A disk that cannot say when a file changed keeps its files.
func (s *Store) SweepSubmissionFiles(ctx context.Context, now time.Time) (int, error) {
	if s.files == nil {
		return 0, nil
	}
	ages, ok := s.files.disk.(lastModified)
	if !ok {
		return 0, nil
	}
	cutoff := now.Add(-24 * time.Hour)
	deleted := 0
	var batch []string
	flush := func() error {
		if len(batch) == 0 {
			return nil
		}
		var rows []struct {
			Path string `db:"path"`
		}
		if err := db.Table(SubmissionFilesTable).WhereIn("path", batch).Select("path").GetInto(ctx, &rows); err != nil {
			return err
		}
		known := make(map[string]bool, len(rows))
		for _, r := range rows {
			known[r.Path] = true
		}
		for _, p := range batch {
			if known[p] {
				continue
			}
			changed, err := ages.LastModified(ctx, p)
			if err != nil || changed.After(cutoff) {
				continue
			}
			if err := s.files.disk.Delete(ctx, p); err == nil {
				deleted++
			}
		}
		batch = batch[:0]
		return nil
	}
	for p, err := range s.files.disk.Files(ctx, SubmissionFilesDir) {
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				break
			}
			return deleted, err
		}
		if !isFilePath(p) {
			continue // Not a file Pannier wrote: the application's own.
		}
		batch = append(batch, p)
		if len(batch) == 500 {
			if err := flush(); err != nil {
				return deleted, err
			}
		}
	}
	if err := flush(); err != nil {
		return deleted, err
	}
	return deleted, nil
}

// FilesText writes files as text for an email, an export or a table:
// each one's name and size, such as "cv.pdf (120 KB), photo.jpg (2 MB)".
// It never holds a file's bytes or a link to it.
func FilesText(files []SubmissionFile) string {
	parts := make([]string, 0, len(files))
	for _, f := range files {
		parts = append(parts, f.Name+" ("+forms.FormatSize(f.Size)+")")
	}
	return strings.Join(parts, ", ")
}

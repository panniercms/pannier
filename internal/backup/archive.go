// Package backup reads and writes Pannier's backup archives, copies the
// database in and out of them, and keeps the table of running processes
// that a restore checks first (ADR 0027).
//
// An archive is a gzipped tar file:
//
//	manifest.json            first, so a restore can refuse before reading the rest
//	database/pannier.sqlite   or database/pannier.pgdump (pg_dump's custom format)
//	media/…                  the media disk's files, without media/variants/
//	submissions/<form>/<file> the files visitors sent with forms (format 2),
//	                         from the forms disk, under the same paths
//	SHA256SUMS               last: a SHA-256 of every file above
//
// The commands that use it, pannier:backup and pannier:restore, are in
// commands.go.
package backup

import (
	"archive/tar"
	"bufio"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"strings"
	"time"

	"github.com/panniercms/pannier/internal/brand"
)

// Format is the newest archive format this build reads and the one it
// writes. A restore refuses an archive with a newer format by its number,
// before it reads anything else. Format 2 added the files visitors send
// with forms (ADR 0034, phase 4); this build still restores format 1.
const Format = 2

// The names of the files inside an archive.
const (
	ManifestName = "manifest.json"
	SumsName     = "SHA256SUMS"
	SQLiteName   = "database/" + brand.Slug + ".sqlite"
	PostgresName = "database/" + brand.Slug + ".pgdump"
	// MediaDir is the directory of the media library on its disk. Its files
	// keep their paths inside the archive.
	MediaDir = "media"
	// VariantsDir holds resized images (ADR 0026). They are made again on
	// demand, so backups leave them out.
	VariantsDir = "media/variants"
	// FormFilesDir is the directory of the files visitors send with forms
	// on the forms disk: submissions/<form id>/<file id>, both UUIDs.
	// Their files keep their paths inside the archive.
	FormFilesDir = "submissions"
)

// The database drivers a manifest names.
const (
	DriverSQLite   = "sqlite"
	DriverPostgres = "postgres"
)

// Manifest says what made a backup and what it holds.
type Manifest struct {
	Format         int       `json:"format"`
	CreatedAt      time.Time `json:"created_at"`
	PannierVersion string    `json:"pannier_version"`
	Database       Database  `json:"database"`
	// Migrations lists every migration recorded in the database, Pannier's
	// and the application's.
	Migrations []string `json:"migrations"`
	Schema     Schema   `json:"schema"`
	Media      Media    `json:"media"`
	// FormFiles describes the files visitors sent with forms (format 2), on
	// a site with the forms collection; nil otherwise and in format 1.
	FormFiles *Media `json:"form_files,omitempty"`
}

// Database names the driver and the archive's database file.
type Database struct {
	Driver string `json:"driver"`
	File   string `json:"file"`
}

// Schema describes the collection tables: a fingerprint of their shape and
// the number of records in each.
type Schema struct {
	Fingerprint string         `json:"fingerprint"`
	Collections map[string]int `json:"collections"`
}

// Media says whether the files of a disk are in the archive, and how
// many: the media library's, or the forms' files.
type Media struct {
	Disk     string `json:"disk"`
	Included bool   `json:"included"`
	Files    int    `json:"files"`
	Bytes    int64  `json:"bytes"`
}

// IsMedia reports whether name is a media file a backup holds: under media/
// and not a variant.
func IsMedia(name string) bool {
	return strings.HasPrefix(name, MediaDir+"/") && !strings.HasPrefix(name, VariantsDir+"/")
}

// IsFormFile reports whether name is a file visitors sent with a form, as
// a backup holds it: submissions/<form id>/<file id>, two UUIDs and
// nothing else, so a restore never writes one anywhere else, whatever an
// archive names.
func IsFormFile(name string) bool {
	rest, ok := strings.CutPrefix(name, FormFilesDir+"/")
	if !ok {
		return false
	}
	form, file, ok := strings.Cut(rest, "/")
	return ok && isUUID(form) && isUUID(file)
}

// isUUID reports whether s is a UUID in its canonical form: 36 characters,
// lower-case hexadecimal digits and hyphens at 8, 13, 18 and 23.
func isUUID(s string) bool {
	if len(s) != 36 {
		return false
	}
	for i, c := range s {
		switch {
		case i == 8 || i == 13 || i == 18 || i == 23:
			if c != '-' {
				return false
			}
		case c >= '0' && c <= '9', c >= 'a' && c <= 'f':
		default:
			return false
		}
	}
	return true
}

// FileName returns the name of a backup made at t, such as
// pannier-backup-20261208T101500Z.tar.gz. Names sort in time order.
func FileName(t time.Time) string {
	return brand.Slug + "-backup-" + t.UTC().Format("20060102T150405Z") + ".tar.gz"
}

// IsBackupName reports whether name looks like one FileName returns.
func IsBackupName(name string) bool {
	rest, ok := strings.CutPrefix(name, brand.Slug+"-backup-")
	if !ok {
		return false
	}
	stamp, ok := strings.CutSuffix(rest, ".tar.gz")
	if !ok {
		return false
	}
	_, err := time.Parse("20060102T150405Z", stamp)
	return err == nil
}

// Writer writes an archive. Add the manifest first, then the database, the
// media files and the forms' files; Close adds SHA256SUMS.
type Writer struct {
	gz       *gzip.Writer
	tw       *tar.Writer
	modified time.Time
	sums     strings.Builder
	names    map[string]bool
}

// NewWriter starts an archive on w. Every entry carries modified as its
// time and mode 0600.
func NewWriter(w io.Writer, modified time.Time) *Writer {
	gz := gzip.NewWriter(w)
	return &Writer{gz: gz, tw: tar.NewWriter(gz), modified: modified.UTC(), names: map[string]bool{}}
}

// AddManifest adds the manifest, as the first entry.
func (w *Writer) AddManifest(m Manifest) error {
	data, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	return w.Add(ManifestName, int64(len(data)), strings.NewReader(string(data)))
}

// Add adds a file of size bytes read from r.
func (w *Writer) Add(name string, size int64, r io.Reader) error {
	if w.names[name] {
		return fmt.Errorf("backup: %s is in the archive twice", name)
	}
	w.names[name] = true
	err := w.tw.WriteHeader(&tar.Header{
		Typeflag: tar.TypeReg, Name: name, Size: size, Mode: 0o600, ModTime: w.modified, Format: tar.FormatPAX,
	})
	if err != nil {
		return err
	}
	h := sha256.New()
	n, err := io.Copy(w.tw, io.TeeReader(r, h))
	if err != nil {
		return fmt.Errorf("backup: add %s: %w", name, err)
	}
	if n != size {
		return fmt.Errorf("backup: %s changed while it was copied (%d bytes, expected %d)", name, n, size)
	}
	fmt.Fprintf(&w.sums, "%s  %s\n", hex.EncodeToString(h.Sum(nil)), name)
	return nil
}

// AddFile adds the file at local under name.
func (w *Writer) AddFile(name, local string) error {
	f, err := os.Open(local)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil {
		return err
	}
	return w.Add(name, info.Size(), f)
}

// Close adds SHA256SUMS and finishes the archive. It does not close the
// underlying writer.
func (w *Writer) Close() error {
	sums := w.sums.String()
	err := w.tw.WriteHeader(&tar.Header{
		Typeflag: tar.TypeReg, Name: SumsName, Size: int64(len(sums)), Mode: 0o600, ModTime: w.modified, Format: tar.FormatPAX,
	})
	if err == nil {
		_, err = io.WriteString(w.tw, sums)
	}
	if err == nil {
		err = w.tw.Close()
	}
	if err == nil {
		err = w.gz.Close()
	}
	return err
}

// ErrNotBackup is returned for a file that is not a Pannier backup.
var ErrNotBackup = errors.New("this file is not a " + brand.Name + " backup")

// reader opens the archive at path for one pass.
type reader struct {
	f  *os.File
	gz *gzip.Reader
	tr *tar.Reader
}

func open(file string) (*reader, error) {
	f, err := os.Open(file)
	if err != nil {
		return nil, err
	}
	gz, err := gzip.NewReader(bufio.NewReader(f))
	if err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("%w (it is not gzipped)", ErrNotBackup)
	}
	return &reader{f: f, gz: gz, tr: tar.NewReader(gz)}, nil
}

func (r *reader) Close() error { _ = r.gz.Close(); return r.f.Close() }

// next returns the next regular file, refusing other entry types and names
// that could write outside the place they belong.
func (r *reader) next() (*tar.Header, error) {
	hdr, err := r.tr.Next()
	if err != nil {
		if errors.Is(err, io.EOF) {
			return nil, err
		}
		return nil, fmt.Errorf("the archive is damaged: %w", err)
	}
	if hdr.Typeflag != tar.TypeReg {
		return nil, fmt.Errorf("the archive holds %s, which is not a regular file", hdr.Name)
	}
	if !validName(hdr.Name) {
		return nil, fmt.Errorf("the archive holds %s, which a %s backup does not hold", hdr.Name, brand.Name)
	}
	return hdr, nil
}

// validName reports whether name is a file a backup may hold: the manifest,
// the sums, a database file, a media file or a form's file, as a clean
// relative path.
func validName(name string) bool {
	if name == "" || path.Clean(name) != name || path.IsAbs(name) || strings.Contains(name, `\`) {
		return false
	}
	for part := range strings.SplitSeq(name, "/") {
		if part == ".." || part == "." {
			return false
		}
	}
	switch name {
	case ManifestName, SumsName, SQLiteName, PostgresName:
		return true
	}
	return IsMedia(name) || IsFormFile(name)
}

// ReadManifest reads the manifest, the archive's first file. It refuses a
// newer format before reading the rest of the manifest.
func ReadManifest(file string) (Manifest, error) {
	r, err := open(file)
	if err != nil {
		return Manifest{}, err
	}
	defer func() { _ = r.Close() }()
	hdr, err := r.next()
	if err != nil || hdr.Name != ManifestName {
		return Manifest{}, fmt.Errorf("%w (it does not start with %s)", ErrNotBackup, ManifestName)
	}
	data, err := io.ReadAll(io.LimitReader(r.tr, 64<<20))
	if err != nil {
		return Manifest{}, fmt.Errorf("the archive is damaged: %w", err)
	}
	return parseManifest(data)
}

// readsUpTo is Format; the tests lower it to play an older build.
var readsUpTo = Format

// ErrNewerFormat is returned for a manifest whose format this build does not
// know.
var ErrNewerFormat = errors.New("the backup's format is newer than this build reads")

func parseManifest(data []byte) (Manifest, error) {
	var head struct {
		Format int `json:"format"`
	}
	if err := json.Unmarshal(data, &head); err != nil || head.Format < 1 {
		return Manifest{}, fmt.Errorf("%w (its manifest cannot be read)", ErrNotBackup)
	}
	if head.Format > readsUpTo {
		return Manifest{Format: head.Format}, fmt.Errorf("%w: format %d, and this build reads up to %d; upgrade %s first", ErrNewerFormat, head.Format, readsUpTo, brand.Name)
	}
	var m Manifest
	if err := json.Unmarshal(data, &m); err != nil {
		return Manifest{}, fmt.Errorf("%w (its manifest cannot be read: %w)", ErrNotBackup, err)
	}
	return m, nil
}

// Contents is what Verify found in an archive.
type Contents struct {
	Database   string // the database file's name, "" when there is none
	MediaFiles int
	MediaBytes int64
	// FormFiles and FormBytes count the files visitors sent with forms.
	FormFiles int
	FormBytes int64
}

// ErrChecksum is returned when a file does not match SHA256SUMS.
var ErrChecksum = errors.New("the archive does not match its checksums")

// Verify reads the whole archive once and checks every file against
// SHA256SUMS: every file is listed and matches, SHA256SUMS is last, and
// nothing listed is missing.
func Verify(file string) (Contents, error) {
	r, err := open(file)
	if err != nil {
		return Contents{}, err
	}
	defer func() { _ = r.Close() }()

	var c Contents
	got := map[string]string{}
	var order []string
	var sums []byte
	for {
		hdr, err := r.next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return Contents{}, err
		}
		if sums != nil {
			return Contents{}, fmt.Errorf("%w: %s comes after %s", ErrChecksum, hdr.Name, SumsName)
		}
		if hdr.Name == SumsName {
			if sums, err = io.ReadAll(io.LimitReader(r.tr, 256<<20)); err != nil {
				return Contents{}, fmt.Errorf("the archive is damaged: %w", err)
			}
			continue
		}
		if _, dup := got[hdr.Name]; dup {
			return Contents{}, fmt.Errorf("%w: %s is in the archive twice", ErrChecksum, hdr.Name)
		}
		if len(order) == 0 && hdr.Name != ManifestName {
			return Contents{}, fmt.Errorf("%w (it does not start with %s)", ErrNotBackup, ManifestName)
		}
		h := sha256.New()
		n, err := io.Copy(h, r.tr)
		if err != nil {
			return Contents{}, fmt.Errorf("the archive is damaged at %s: %w", hdr.Name, err)
		}
		got[hdr.Name] = hex.EncodeToString(h.Sum(nil))
		order = append(order, hdr.Name)
		switch {
		case hdr.Name == SQLiteName || hdr.Name == PostgresName:
			if c.Database != "" {
				return Contents{}, fmt.Errorf("%w: it holds two databases", ErrNotBackup)
			}
			c.Database = hdr.Name
		case IsMedia(hdr.Name):
			c.MediaFiles++
			c.MediaBytes += n
		case IsFormFile(hdr.Name):
			c.FormFiles++
			c.FormBytes += n
		}
	}
	if sums == nil {
		return Contents{}, fmt.Errorf("%w: %s is missing, so the archive is incomplete", ErrChecksum, SumsName)
	}
	want := map[string]string{}
	for line := range strings.SplitSeq(strings.TrimRight(string(sums), "\n"), "\n") {
		sum, name, ok := strings.Cut(line, "  ")
		if !ok || len(sum) != 64 {
			return Contents{}, fmt.Errorf("%w: %s has a line it cannot read", ErrChecksum, SumsName)
		}
		want[name] = sum
	}
	for _, name := range order {
		sum, listed := want[name]
		switch {
		case !listed:
			return Contents{}, fmt.Errorf("%w: %s is not listed in %s", ErrChecksum, name, SumsName)
		case sum != got[name]:
			return Contents{}, fmt.Errorf("%w: %s is not the file that was backed up", ErrChecksum, name)
		}
		delete(want, name)
	}
	for name := range want {
		return Contents{}, fmt.Errorf("%w: %s is listed in %s but missing", ErrChecksum, name, SumsName)
	}
	return c, nil
}

// Walk reads the archive again and calls fn for the database file, each
// media file and each form's file, in archive order. Call it after Verify.
func Walk(file string, fn func(name string, size int64, r io.Reader) error) error {
	r, err := open(file)
	if err != nil {
		return err
	}
	defer func() { _ = r.Close() }()
	for {
		hdr, err := r.next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		if hdr.Name == ManifestName || hdr.Name == SumsName {
			continue
		}
		if err := fn(hdr.Name, hdr.Size, r.tr); err != nil {
			return err
		}
	}
}

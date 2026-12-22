package backup

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func writeArchive(t *testing.T, files map[string]string, order []string) string {
	t.Helper()
	var buf bytes.Buffer
	w := NewWriter(&buf, time.Date(2026, 12, 8, 10, 15, 0, 0, time.UTC))
	if err := w.AddManifest(Manifest{Format: Format, Database: Database{Driver: DriverSQLite, File: SQLiteName}}); err != nil {
		t.Fatal(err)
	}
	for _, name := range order {
		if err := w.Add(name, int64(len(files[name])), strings.NewReader(files[name])); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(t.TempDir(), FileName(time.Now()))
	if err := os.WriteFile(p, buf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestArchiveRoundTrip(t *testing.T) {
	files := map[string]string{SQLiteName: "db", "media/a.png": "png", "media/b/c.jpg": "jpg"}
	p := writeArchive(t, files, []string{SQLiteName, "media/a.png", "media/b/c.jpg"})
	m, err := ReadManifest(p)
	if err != nil || m.Database.Driver != DriverSQLite {
		t.Fatalf("manifest %+v, %v", m, err)
	}
	c, err := Verify(p)
	if err != nil {
		t.Fatal(err)
	}
	if c.Database != SQLiteName || c.MediaFiles != 2 || c.MediaBytes != 6 {
		t.Errorf("contents %+v", c)
	}
	got := map[string]string{}
	if err := Walk(p, func(name string, _ int64, r io.Reader) error {
		var b bytes.Buffer
		_, err := b.ReadFrom(r)
		got[name] = b.String()
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 || got["media/b/c.jpg"] != "jpg" {
		t.Errorf("walked %v", got)
	}
}

// rawArchive writes entries as given, with no manifest or sums of its own.
func rawArchive(t *testing.T, headers ...*tar.Header) string {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, h := range headers {
		if err := tw.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
		if h.Typeflag == tar.TypeReg {
			if _, err := tw.Write(bytes.Repeat([]byte("x"), int(h.Size))); err != nil {
				t.Fatal(err)
			}
		}
	}
	_ = tw.Close()
	_ = gz.Close()
	p := filepath.Join(t.TempDir(), "raw.tar.gz")
	if err := os.WriteFile(p, buf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestArchiveRefusesPathsOutsideItsPlace(t *testing.T) {
	manifest := &tar.Header{Typeflag: tar.TypeReg, Name: ManifestName, Size: 0}
	for _, h := range []*tar.Header{
		{Typeflag: tar.TypeReg, Name: "media/../../etc/passwd", Size: 1},
		{Typeflag: tar.TypeReg, Name: "/media/a.png", Size: 1},
		{Typeflag: tar.TypeReg, Name: "config/.env", Size: 1},
		{Typeflag: tar.TypeReg, Name: "media/variants/a.webp", Size: 1},
		{Typeflag: tar.TypeSymlink, Name: "media/link", Linkname: "/etc/passwd"},
	} {
		if _, err := Verify(rawArchive(t, manifest, h)); err == nil {
			t.Errorf("Verify accepted %s", h.Name)
		}
	}
	if _, err := ReadManifest(rawArchive(t, &tar.Header{Typeflag: tar.TypeReg, Name: "media/a.png", Size: 1})); !errors.Is(err, ErrNotBackup) {
		t.Errorf("an archive without a manifest first: %v", err)
	}
}

func TestBackupNames(t *testing.T) {
	name := FileName(time.Date(2026, 12, 8, 10, 15, 0, 0, time.UTC))
	if name != "pannier-backup-20261208T101500Z.tar.gz" || !IsBackupName(name) {
		t.Errorf("FileName = %s", name)
	}
	for _, n := range []string{"pannier-backup-latest.tar.gz", "notes.tar.gz", "pannier-backup-20261208T101500Z.tar"} {
		if IsBackupName(n) {
			t.Errorf("IsBackupName(%q)", n)
		}
	}
}

// A form's file is restored only to submissions/<form id>/<file id>: an
// archive that names anything else under submissions/ is refused,
// whatever it holds (ADR 0034, phase 4).
func TestArchiveRefusesFormFilesOutsideTheirPlace(t *testing.T) {
	const form, file = "0193f2a0-0000-7000-8000-000000000102", "0193f2a0-0000-7000-8000-000000000103"
	manifest := &tar.Header{Typeflag: tar.TypeReg, Name: ManifestName, Size: 0}
	for _, name := range []string{
		"submissions/../../etc/passwd",
		"submissions/" + form + "/../" + file,
		"submissions/" + form + "/" + file + "/x",
		"submissions/" + form + "/" + file + ".php",
		"submissions/" + form,
		"submissions/abc/def",
		"submissions/" + strings.ToUpper(form) + "/" + file,
		"submissions/" + form + "/" + strings.ReplaceAll(file, "-", "x"),
		"/submissions/" + form + "/" + file,
		`submissions\` + form + `\` + file,
		"./submissions/" + form + "/" + file,
		"submissions//" + form + "/" + file,
		"media/../submissions/" + form + "/" + file,
	} {
		if IsFormFile(name) {
			t.Errorf("IsFormFile(%q)", name)
		}
		if _, err := Verify(rawArchive(t, manifest, &tar.Header{Typeflag: tar.TypeReg, Name: name, Size: 1})); err == nil {
			t.Errorf("Verify accepted %s", name)
		}
	}
	for _, h := range []*tar.Header{
		{Typeflag: tar.TypeSymlink, Name: "submissions/" + form + "/" + file, Linkname: "/etc/passwd"},
		{Typeflag: tar.TypeLink, Name: "submissions/" + form + "/" + file, Linkname: ManifestName},
		{Typeflag: tar.TypeDir, Name: "submissions/" + form + "/" + file},
	} {
		if _, err := Verify(rawArchive(t, manifest, h)); err == nil {
			t.Errorf("Verify accepted a %c entry at %s", h.Typeflag, h.Name)
		}
	}
	good := "submissions/" + form + "/" + file
	if !IsFormFile(good) {
		t.Fatalf("IsFormFile(%q) is false", good)
	}
	p := writeArchive(t, map[string]string{SQLiteName: "db", good: "%PDF-"}, []string{SQLiteName, good})
	c, err := Verify(p)
	if err != nil || c.FormFiles != 1 || c.FormBytes != 5 || c.MediaFiles != 0 {
		t.Errorf("contents %+v, %v", c, err)
	}
}

// An older build, which reads format 1 only, refuses a format 2 archive by
// its number, from the manifest alone, before it meets a file it does not
// know.
func TestOlderBuildRefusesFormatTwoByNumber(t *testing.T) {
	good := "submissions/0193f2a0-0000-7000-8000-000000000102/0193f2a0-0000-7000-8000-000000000103"
	p := writeArchive(t, map[string]string{SQLiteName: "db", good: "%PDF-"}, []string{SQLiteName, good})
	readsUpTo = 1
	t.Cleanup(func() { readsUpTo = Format })
	m, err := ReadManifest(p)
	if !errors.Is(err, ErrNewerFormat) || m.Format != 2 || !strings.Contains(err.Error(), "format 2, and this build reads up to 1") {
		t.Fatalf("an older build read a format 2 archive: %+v, %v", m, err)
	}
}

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

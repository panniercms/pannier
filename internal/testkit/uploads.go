package testkit

import (
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// ReadOnlyTempDir points the temporary directory at one nothing can be
// written to, until the test ends. Laravel Go copies each uploaded file
// there (os.CreateTemp) as it reads a multipart body, so a request whose
// file was written fails with a 500, and one refused before is a 413.
//
// It sets TMPDIR, so the test must not run in parallel.
func ReadOnlyTempDir(t *testing.T) {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "tmp")
	if err := os.Mkdir(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
	t.Setenv("TMPDIR", dir)
	if f, err := os.CreateTemp("", "probe-*"); err == nil {
		_ = f.Close()
		_ = os.Remove(f.Name())
		t.Skip("the read-only temporary directory can be written to (running as root?)")
	}
}

// MultipartWithFile is a request to path whose multipart body holds a text
// field and a small file, as anyone can send to any address.
func MultipartWithFile(t *testing.T, method, path string) *http.Request {
	t.Helper()
	var body strings.Builder
	form := multipart.NewWriter(&body)
	if err := form.WriteField("name", "Ada"); err != nil {
		t.Fatal(err)
	}
	part, err := form.CreateFormFile("file", "note.txt")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := part.Write([]byte("written to the server's disk")); err != nil {
		t.Fatal(err)
	}
	if err := form.Close(); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(method, path, strings.NewReader(body.String()))
	req.Header.Set("Content-Type", form.FormDataContentType())
	return req
}

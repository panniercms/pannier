package feature_test

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"io"
	"net"
	"net/url"
	"strings"
	"testing"

	"go.laravel.com/db"
	"go.laravel.com/laraveltest"
	"go.laravel.com/storage"
	"go.laravel.com/webtest"

	"github.com/panniercms/pannier"
	"github.com/panniercms/pannier/store"

	"app/content"
	"app/tests"
)

// The job application form, a Careers page that shows it with a file
// input, and the ClamAV recipe's hook (content/clamav.go, docs/forms.md)
// against a fake clamd (ADR 0034, phase 4).

// eicar is the EICAR test file: not a virus, but every scanner reports it
// as one, which is what it is for.
const eicar = `X5O!P%@AP[4\PZX54(P^)7CC)7}$EICAR-STANDARD-ANTIVIRUS-TEST-FILE!$H+H*`

// pdf is a file Pannier takes as a PDF, holding body.
func pdf(body string) []byte { return []byte("%PDF-1.4\n" + body + "\n%%EOF\n") }

// fakeClamd answers clamd's INSTREAM command: FOUND for a stream holding
// the EICAR string, OK otherwise. It returns its address for
// CLAMD_ADDRESS, and how many files it scanned.
func fakeClamd(t *testing.T) (string, func() int) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	scanned := make(chan struct{}, 100)
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func(conn net.Conn) {
				defer func() { _ = conn.Close() }()
				r := bufio.NewReader(conn)
				cmd, err := r.ReadString(0)
				if err != nil || cmd != "zINSTREAM\x00" {
					_, _ = io.WriteString(conn, "UNKNOWN COMMAND\x00")
					return
				}
				var stream bytes.Buffer
				for {
					var size uint32
					if err := binary.Read(r, binary.BigEndian, &size); err != nil {
						return
					}
					if size == 0 {
						break
					}
					if _, err := io.CopyN(&stream, r, int64(size)); err != nil {
						return
					}
				}
				scanned <- struct{}{}
				if strings.Contains(stream.String(), eicar) {
					_, _ = io.WriteString(conn, "stream: Eicar-Test-Signature FOUND\x00")
					return
				}
				_, _ = io.WriteString(conn, "stream: OK\x00")
			}(conn)
		}
	}()
	return "tcp:" + ln.Addr().String(), func() int { return len(scanned) }
}

// careersPage adds the job application form, as the seeder does, and a
// Careers page that shows it.
func careersPage(t *testing.T, client *laraveltest.Client) {
	t.Helper()
	ctx := client.Context()
	sys := pannier.From(ctx).System("Feature test")
	form, err := sys.Collection("forms").Create(ctx, map[string]any{
		"title": "Job application", "slug": "jobs", "submit_label": "Apply", "honeypot": false,
		"fields": []any{
			map[string]any{"_type": "form_text", "name": "name", "label": "Your name", "required": true},
			map[string]any{"_type": "form_file", "name": "cv", "label": "CV", "required": true, "accept": []any{"pdf", "docx", "odt"}},
			map[string]any{"_type": "form_file", "name": "samples", "label": "Samples of your work", "accept": []any{"pdf", "png", "jpeg"}, "max_files": 3},
		},
		"_publish": true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := sys.Collection("pages").Create(ctx, map[string]any{
		"title": "Careers", "slug": "careers", "_publish": true,
		"sections": []any{map[string]any{"_type": "form", "form": form["id"]}},
	}); err != nil {
		t.Fatal(err)
	}
}

// jobsSite is newSite with the forms disk faked too.
func jobsSite(t *testing.T) *laraveltest.Client {
	t.Helper()
	client := tests.New(t, laraveltest.FakeDisk("public", "local"))
	plan, err := store.PlanMigration(client.Context(), content.Pannier.Registry())
	if err != nil {
		t.Fatal(err)
	}
	if err := plan.Apply(client.Context(), false); err != nil {
		t.Fatal(err)
	}
	return client
}

func filesOnDisk(t *testing.T, client *laraveltest.Client) int {
	t.Helper()
	n := 0
	for _, err := range storage.Use("local").AllFiles(client.Context(), "submissions") {
		if err != nil {
			t.Fatal(err)
		}
		n++
	}
	return n
}

func TestTheCareersPageTakesAFile(t *testing.T) {
	client := jobsSite(t)
	careersPage(t, client)
	client.Get("/pages/careers").AssertOK().
		AssertSeeHTML(`enctype="multipart/form-data" data-pannier-files`).
		AssertSeeHTML(`<input type="file" id="pannier-form-jobs-cv" name="cv"`).
		AssertSeeHTML(`<p class="pannier-help" id="pannier-form-jobs-cv-help">PDF, DOCX, ODT, at most 5 MB.</p>`).
		AssertSeeHTML(`multiple data-max-size="5242880" data-max-files="3"`).
		AssertSeeHTML(`<script src="/forms/files/v1.js" defer></script>`)

	client.From("/pages/careers").Upload("/forms/jobs", url.Values{"_form": {"pannier-form-jobs"}, "name": {"Ada"}},
		webtest.File{Field: "cv", Name: "cv.pdf", Content: pdf("Ada Lovelace")}).AssertRedirect("/pages/careers")
	client.AssertDatabaseCount(store.SubmissionFilesTable, 1)
	if n := filesOnDisk(t, client); n != 1 {
		t.Fatalf("%d files on the forms disk, want 1", n)
	}
}

// Risk: malware the allow-list lets through. The recipe's hook refuses
// the EICAR file on its field, and nothing is stored.
func TestTheClamAVHookRefusesAnInfectedFile(t *testing.T) {
	address, scanned := fakeClamd(t)
	t.Setenv("CLAMD_ADDRESS", address)
	client := jobsSite(t)
	careersPage(t, client)

	client.Upload("/api/v1/forms/jobs/submissions", url.Values{"name": {"Ada"}},
		webtest.File{Field: "cv", Name: "cv.pdf", Content: pdf(eicar)}).
		AssertUnprocessable().
		AssertJSONPath("errors.cv.0", "This file cannot be accepted. Save it again from the program that made it, or choose another file.")
	client.AssertDatabaseCount(store.SubmissionsTable, 0)
	if n := filesOnDisk(t, client); n != 0 {
		t.Fatalf("an infected file reached the disk: %d files", n)
	}

	// In the visitor's language.
	client.Upload("/api/v1/forms/jobs/submissions?locale=fr", url.Values{"name": {"Ada"}},
		webtest.File{Field: "cv", Name: "cv.pdf", Content: pdf("clean")},
		webtest.File{Field: "samples", Name: "work.pdf", Content: pdf(eicar)}).
		AssertUnprocessable().
		AssertJSONPath("errors.samples.0", "Ce fichier ne peut pas être accepté. Enregistrez-le à nouveau depuis le programme qui l’a créé, ou choisissez un autre fichier.")

	// A clean file goes through, scanned once.
	before := scanned()
	client.Upload("/api/v1/forms/jobs/submissions", url.Values{"name": {"Ada"}},
		webtest.File{Field: "cv", Name: "cv.pdf", Content: pdf("Ada Lovelace")}).AssertCreated()
	if got := scanned() - before; got != 1 {
		t.Errorf("clamd scanned %d files, want 1", got)
	}
	client.AssertDatabaseHas(store.SubmissionsTable, db.Values{"status": "new"})
	if n := filesOnDisk(t, client); n != 1 {
		t.Fatalf("%d files on the forms disk, want 1", n)
	}
}

// When clamd cannot be reached, the submission is kept as spam with its
// files, for an editor to look at, and the visitor is answered as usual.
func TestTheClamAVHookKeepsSubmissionsAsSpamWhenTheScannerIsDown(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := "tcp:" + ln.Addr().String()
	_ = ln.Close()
	t.Setenv("CLAMD_ADDRESS", address)
	client := jobsSite(t)
	careersPage(t, client)

	client.Upload("/api/v1/forms/jobs/submissions", url.Values{"name": {"Ada"}},
		webtest.File{Field: "cv", Name: "cv.pdf", Content: pdf("Ada Lovelace")}).AssertCreated()
	client.AssertDatabaseHas(store.SubmissionsTable, db.Values{"status": "spam", "spam_reason": "scanner unavailable"})
	if n := filesOnDisk(t, client); n != 1 {
		t.Fatalf("%d files on the forms disk, want 1", n)
	}
}

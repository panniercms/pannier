package pannier

import (
	"strings"
	"testing"

	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/db"
	"go.laravel.com/db/sqlite"
	"go.laravel.com/web"

	"github.com/panniercms/pannier/forms"
	"github.com/panniercms/pannier/internal/doctor"
	"github.com/panniercms/pannier/schema"
)

// Risk: a public disk. Start-up fails, naming Forms.Disk.
func TestAPublicFormsDiskIsRefusedAtStartUp(t *testing.T) {
	cfg := &config.Config{Filesystems: config.Filesystems{Disks: map[string]config.Disk{
		"local":   config.LocalDisk{Root: "storage/app/private", Mount: "/storage/private/local"},
		"public":  config.LocalDisk{Root: "storage/app/public", Mount: "/storage", Public: true},
		"shared":  config.LocalDisk{Root: "storage/app/shared", Public: true},
		"cloud":   config.CloudDisk{Bucket: "files", URL: "https://files.example.com"},
		"private": config.CloudDisk{Bucket: "files"},
		"s3":      config.S3Disk{Bucket: "files", URL: "https://cdn.example.com"},
		"bucket":  config.S3Disk{Bucket: "files"},
		"moving":  config.ReadThroughDisk{Primary: "local", Fallback: "public"},
		"moved":   config.ReadThroughDisk{Primary: "bucket", Fallback: "local"},
		"loop":    config.ReadThroughDisk{Primary: "loop", Fallback: "local"},
		"media":   config.LocalDisk{Root: "storage/app/media"},
	}}}
	for _, refused := range []string{"public", "shared", "cloud", "s3", "moving", "loop", "media", "missing"} {
		err := checkFormsDisk(cfg, refused, "media")
		if err == nil {
			t.Errorf("%s was taken", refused)
			continue
		}
		if !strings.Contains(err.Error(), "Forms.Disk") {
			t.Errorf("%s: the error does not name Forms.Disk: %v", refused, err)
		}
	}
	for _, private := range []string{"local", "private", "bucket", "moved"} {
		if err := checkFormsDisk(cfg, private, "media"); err != nil {
			t.Errorf("%s: %v", private, err)
		}
	}
}

// The same refusal stops a real application at start-up: one with the
// forms collection whose Forms.Disk is Laravel Go's public disk, which
// serves its files to anyone. The same site with the default private
// disk starts.
func TestAnApplicationWithAPublicFormsDiskDoesNotStart(t *testing.T) {
	start := func(disk string) error {
		cms := MustNew(Config{Collections: []*schema.Collection{forms.Collection()}, Forms: forms.Config{Disk: disk}})
		app, err := laravel.New(laravel.Options{Packages: []laravel.Package{cms}, Drivers: []db.Driver{sqlite.Driver}, Env: config.NewEnv(map[string]string{
			"APP_ENV": "testing", "APP_BASE_PATH": t.TempDir(), "DATABASE_URL": "sqlite::memory:",
		})})
		if err == nil {
			_ = app.Close()
		}
		return err
	}
	err := start("public")
	if err == nil || !strings.Contains(err.Error(), "Forms.Disk") || !strings.Contains(err.Error(), `"public"`) {
		t.Fatalf("the application started with the public disk for forms: %v", err)
	}
	if err := start(""); err != nil {
		t.Fatalf("the application did not start with the default forms disk: %v", err)
	}
}

func TestOnlyADownloadFromTheFirstByteIsRecorded(t *testing.T) {
	for rng, want := range map[string]bool{
		"": true, "bytes=0-": true, "bytes=0-99": true, "bytes=00-9": true, "bytes=0-9,20-29": true,
		"bytes=10-": false, "bytes=-500": false, "bytes=1-9": false, "items=0-1": true,
	} {
		if got := fromStart(rng); got != want {
			t.Errorf("fromStart(%q) = %v, want %v", rng, got, want)
		}
	}
}

func TestUploadsAreTakenOutOfTheAnswers(t *testing.T) {
	cv, a, b := &web.Upload{Name: "cv.pdf", Size: 3}, &web.Upload{Name: "a.jpg", Size: 1}, &web.Upload{Name: "b.jpg", Size: 2}
	answers, files := uploadsOf(map[string]any{
		"name": "Ada", "cv": cv, "photos": []any{a, b}, "tags": []any{"x", "y"}, "mixed": []any{"x", a},
	})
	if len(answers) != 3 || answers["name"] != "Ada" || answers["tags"] == nil || answers["mixed"] == nil {
		t.Fatalf("answers: %v", answers)
	}
	var got []string
	for _, f := range files {
		got = append(got, f.Field+":"+f.Name)
	}
	if strings.Join(got, " ") != "cv:cv.pdf mixed:a.jpg photos:a.jpg photos:b.jpg" {
		t.Fatalf("files: %v", got)
	}
}

func TestTheDoctorNamesTheFormsDisk(t *testing.T) {
	cfg := &config.Config{Filesystems: config.Filesystems{Disks: map[string]config.Disk{
		"local":  config.LocalDisk{Root: "storage/app/private"},
		"bucket": config.S3Disk{Bucket: "applications"},
	}}}
	if r := formsDiskDoctor(cfg, "local"); r.Status != doctor.StatusOK || !strings.Contains(r.Message, "storage/app/private") {
		t.Fatalf("local: %+v", r)
	}
	if r := formsDiskDoctor(cfg, "bucket"); r.Status != doctor.StatusWarn || !strings.Contains(r.Message, "cannot see whether the bucket is private") {
		t.Fatalf("an S3 bucket: %+v", r)
	}
}

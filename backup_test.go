package pannier

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/db"
	"go.laravel.com/db/postgres"
	"go.laravel.com/db/sqlite"
	"go.laravel.com/laraveltest"
	lschema "go.laravel.com/schema"
	"go.laravel.com/storage"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/internal/audit"
	"github.com/panniercms/pannier/internal/backup"
	"github.com/panniercms/pannier/internal/buildinfo"
	"github.com/panniercms/pannier/internal/missingpages"
	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/schema"
)

// These tests run pannier:backup and pannier:restore against a real database:
// a SQLite file, or the PostgreSQL database in PANNIER_TEST_DATABASE_URL
// (used directly, so its tables are dropped first). The PostgreSQL tests
// need pg_dump and pg_restore on PATH, and skip without them.

type backupEnv struct {
	t      *testing.T
	client *laraveltest.Client
	cms    *Pannier
	driver string
	dir    string // a scratch directory for archives
}

func newBackupEnv(t *testing.T) *backupEnv {
	t.Helper()
	return newBackupEnvWith(t, nil)
}

// newBackupEnvWith is newBackupEnv with more collections.
func newBackupEnvWith(t *testing.T, more []*schema.Collection) *backupEnv {
	t.Helper()
	base := t.TempDir()
	url := os.Getenv("PANNIER_TEST_DATABASE_URL")
	driver := backup.DriverPostgres
	if url == "" {
		url = "sqlite:" + filepath.Join(base, "pannier.sqlite")
		driver = backup.DriverSQLite
	} else {
		for _, tool := range []string{"pg_dump", "pg_restore"} {
			if _, err := exec.LookPath(tool); err != nil {
				t.Skipf("%s is not on PATH; install PostgreSQL's client tools to run the PostgreSQL backup tests", tool)
			}
		}
	}
	cms := MustNew(Config{Collections: append([]*schema.Collection{
		{Name: "authors", Singular: "Author", Fields: []*schema.Field{schema.Text("name", schema.Required)}},
	}, more...)})
	client := laraveltest.New(t, laravel.Options{
		Packages: []laravel.Package{cms},
		Drivers:  []db.Driver{sqlite.Driver, postgres.Driver},
	},
		laraveltest.Env(map[string]string{
			"APP_ENV":           "testing",
			"APP_BASE_PATH":     base,
			"APP_KEY":           "base64:AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8=",
			"APP_CIPHER":        "aes-256-gcm",
			"DATABASE_URL":      url,
			"SESSION_DRIVER":    "memory",
			"CACHE_STORE":       "memory",
			"QUEUE_CONNECTION":  "sync",
			"OTEL_SDK_DISABLED": "true",
		}),
		laraveltest.FakeDisk("public", "local"),
	)
	ctx := client.Context()
	if _, err := (db.Migrator{DB: db.From(ctx), Migrations: systemMigrations()}).Fresh(ctx); err != nil {
		t.Fatal(err)
	}
	plan, err := store.PlanMigration(ctx, cms.Registry())
	if err != nil {
		t.Fatal(err)
	}
	if err := plan.Apply(ctx, false); err != nil {
		t.Fatal(err)
	}
	return &backupEnv{t: t, client: client, cms: cms, driver: driver, dir: t.TempDir()}
}

func (e *backupEnv) addAuthor(name string) {
	e.t.Helper()
	if _, err := e.cms.store.Create(e.client.Context(), access.SystemPrincipal("Test"), "authors", map[string]any{"name": name}); err != nil {
		e.t.Fatal(err)
	}
}

func (e *backupEnv) authors() []string {
	e.t.Helper()
	names, err := db.Table("authors").OrderBy("name").Pluck[string](e.client.Context(), "name")
	if err != nil {
		e.t.Fatal(err)
	}
	return names
}

// folders lists the media library's folders by path (ADR 0044).
func (e *backupEnv) folders() []string {
	e.t.Helper()
	list, err := e.cms.store.MediaFolders(e.client.Context(), access.SystemPrincipal("Test"))
	if err != nil {
		e.t.Fatal(err)
	}
	var out []string
	for _, f := range list {
		out = append(out, strings.Join(f["path"].([]string), "/"))
	}
	return out
}

func (e *backupEnv) addFolder(name string, parent any) string {
	e.t.Helper()
	f, err := e.cms.store.CreateMediaFolder(e.client.Context(), access.SystemPrincipal("Test"), map[string]any{"name": name, "parent": parent})
	if err != nil {
		e.t.Fatal(err)
	}
	return f["id"].(string)
}

func (e *backupEnv) disk() *storage.Disk { return storage.Use("public") }

func (e *backupEnv) put(path, content string) {
	e.t.Helper()
	if err := e.disk().Put(e.client.Context(), path, []byte(content)); err != nil {
		e.t.Fatal(err)
	}
}

func (e *backupEnv) exists(path string) bool {
	e.t.Helper()
	ok, err := e.disk().Exists(e.client.Context(), path)
	if err != nil {
		e.t.Fatal(err)
	}
	return ok
}

// backup runs pannier:backup into e.dir and returns the archive's path.
func (e *backupEnv) backup(flags ...string) string {
	e.t.Helper()
	before, _ := filepath.Glob(filepath.Join(e.dir, "*.tar.gz"))
	e.client.CommandArgs(append([]string{"pannier:backup", "--output", e.dir}, flags...)).AssertSuccessful()
	after, _ := filepath.Glob(filepath.Join(e.dir, "*.tar.gz"))
	for _, p := range after {
		if !slices.Contains(before, p) {
			return p
		}
	}
	e.t.Fatalf("pannier:backup wrote no new archive in %s", e.dir)
	return ""
}

// entries lists an archive's files and their contents, in order.
func entries(t *testing.T, archive string) ([]string, map[string][]byte) {
	t.Helper()
	f, err := os.Open(archive)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	gz, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	tr := tar.NewReader(gz)
	var names []string
	files := map[string][]byte{}
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return names, files
		}
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(tr)
		if err != nil {
			t.Fatal(err)
		}
		names = append(names, hdr.Name)
		files[hdr.Name] = data
	}
}

// rewrite copies an archive, letting change replace a file's contents, or
// leave the file out by returning nil, and writes SHA256SUMS again unless
// keepSums is set.
func rewrite(t *testing.T, src, dst string, keepSums bool, change func(name string, data []byte) []byte) {
	t.Helper()
	names, files := entries(t, src)
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	var sums strings.Builder
	for _, name := range names {
		data := files[name]
		if name == backup.SumsName && !keepSums {
			data = []byte(sums.String())
		} else if name != backup.SumsName {
			if data = change(name, data); data == nil {
				continue
			}
			h := sha256.Sum256(data)
			fmt.Fprintf(&sums, "%s  %s\n", hex.EncodeToString(h[:]), name)
		}
		if err := tw.WriteHeader(&tar.Header{Typeflag: tar.TypeReg, Name: name, Size: int64(len(data)), Mode: 0o600}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write(data); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dst, buf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
}

func changeManifest(t *testing.T, change func(m map[string]any)) func(string, []byte) []byte {
	return func(name string, data []byte) []byte {
		if name != backup.ManifestName {
			return data
		}
		var m map[string]any
		if err := json.Unmarshal(data, &m); err != nil {
			t.Fatal(err)
		}
		change(m)
		out, err := json.Marshal(m)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
}

func TestBackupAndRestoreRoundTrip(t *testing.T) {
	e := newBackupEnv(t)
	e.addAuthor("Ada")
	e.put("media/0193-a.png", "a picture")
	e.put("media/variants/0193-a-200.webp", "a smaller picture")
	// Folders are a table of their own, copied with the rest.
	campaigns := e.addFolder("Campaigns", nil)
	e.addFolder("Spring", campaigns)
	// Alt text and captions in other locales are a table of their own
	// (ADR 0055, section 6), copied with the rest.
	ctx, now := e.client.Context(), time.Now().UTC()
	if err := db.Table(store.MediaTable).Insert(ctx, db.Values{
		"id": "0193f2a0-0000-7000-8000-0000000000aa", "version": 1, "disk": "public", "path": "media/0193-a.png",
		"filename": "a.png", "mime_type": "image/png", "size": 9, "alt": "A picture", "created_at": now, "updated_at": now,
	}); err != nil {
		t.Fatal(err)
	}
	altInGerman := func() int {
		n, err := db.Table(store.MediaLocalesTable).WhereEq("locale", "de").Count(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	if err := db.Table(store.MediaLocalesTable).Insert(ctx, db.Values{
		"media_id": "0193f2a0-0000-7000-8000-0000000000aa", "locale": "de", "alt": "Ein Bild", "updated_at": now,
	}); err != nil {
		t.Fatal(err)
	}

	archive := e.backup()
	info, err := os.Stat(archive)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Errorf("the archive's mode is %v, want 0600", info.Mode().Perm())
	}
	if !backup.IsBackupName(filepath.Base(archive)) {
		t.Errorf("the archive is named %s", filepath.Base(archive))
	}
	names, files := entries(t, archive)
	dbName := backup.SQLiteName
	if e.driver == backup.DriverPostgres {
		dbName = backup.PostgresName
	}
	if want := []string{backup.ManifestName, dbName, "media/0193-a.png", backup.SumsName}; !slices.Equal(names, want) {
		t.Fatalf("the archive holds %v, want %v (variants left out)", names, want)
	}
	var m backup.Manifest
	if err := json.Unmarshal(files[backup.ManifestName], &m); err != nil {
		t.Fatal(err)
	}
	if m.Format != backup.Format || m.Database.Driver != e.driver || m.Schema.Collections["authors"] != 1 ||
		!m.Media.Included || m.Media.Files != 1 || m.Media.Bytes != int64(len("a picture")) ||
		!strings.HasPrefix(m.Schema.Fingerprint, "sha256:") || m.PannierVersion != "(devel)" ||
		!slices.Contains(m.Migrations, backup.ProcessMigration.Name) {
		t.Errorf("unexpected manifest: %+v", m)
	}

	// Change everything, then restore.
	e.addAuthor("Bob")
	e.addFolder("Later", nil)
	if err := e.disk().Delete(e.client.Context(), "media/0193-a.png"); err != nil {
		t.Fatal(err)
	}
	e.put("media/0194-b.png", "added after the backup")
	if _, err := db.Table(store.MediaLocalesTable).Delete(ctx); err != nil {
		t.Fatal(err)
	}
	if got := e.authors(); !slices.Equal(got, []string{"Ada", "Bob"}) {
		t.Fatalf("authors before the restore: %v", got)
	}

	out := e.client.Command("pannier:restore --yes " + archive).AssertSuccessful()
	if got := e.authors(); !slices.Equal(got, []string{"Ada"}) {
		t.Errorf("authors after the restore: %v, want [Ada]\n%s%s", got, out.Stdout, out.Stderr)
	}
	if got := e.folders(); !slices.Equal(got, []string{"Campaigns", "Campaigns/Spring"}) {
		t.Errorf("folders after the restore: %v", got)
	}
	if got := altInGerman(); got != 1 {
		t.Errorf("alt text in German after the restore: %d rows, want 1", got)
	}
	if !e.exists("media/0193-a.png") {
		t.Error("the media file was not restored")
	}
	if !e.exists("media/0194-b.png") {
		t.Error("restore removed a file the backup lacks; it should leave it alone")
	}
	out.AssertErrorOutputContains("Restored the backup made")
	if e.driver == backup.DriverSQLite {
		out.AssertErrorOutputContains(".before-restore-")
		safety, _ := filepath.Glob(filepath.Join(filepath.Dir(backup.SQLiteFile(config.From(e.client.Context()))), "pannier.sqlite.before-restore-*"))
		if len(safety) == 0 {
			t.Error("the previous database was not kept")
		}
	} else {
		out.AssertErrorOutputContains("Saved the current database to")
	}

	// The restored database works: write to it.
	e.addAuthor("Cy")
	if got := e.authors(); !slices.Equal(got, []string{"Ada", "Cy"}) {
		t.Errorf("authors after a write: %v", got)
	}
}

func TestBackupWithoutMediaAndPruning(t *testing.T) {
	e := newBackupEnv(t)
	e.put("media/0193-a.png", "a picture")

	first := e.backup("--no-media")
	names, files := entries(t, first)
	if slices.ContainsFunc(names, backup.IsMedia) {
		t.Errorf("--no-media archive holds media: %v", names)
	}
	var m backup.Manifest
	if err := json.Unmarshal(files[backup.ManifestName], &m); err != nil {
		t.Fatal(err)
	}
	if m.Media.Included || m.Media.Files != 0 {
		t.Errorf("manifest media: %+v", m.Media)
	}

	// A restore of it leaves the files on the disk alone.
	if err := e.disk().Delete(e.client.Context(), "media/0193-a.png"); err != nil {
		t.Fatal(err)
	}
	e.client.Command("pannier:restore --yes " + first).AssertSuccessful().AssertOutputContains("not in the backup")
	if e.exists("media/0193-a.png") {
		t.Error("a --no-media restore wrote a media file")
	}

	// --keep deletes all but the newest, counting only backups.
	if err := os.WriteFile(filepath.Join(e.dir, "notes.tar.gz"), []byte("not a backup"), 0o600); err != nil {
		t.Fatal(err)
	}
	var made []string
	for range 3 {
		e.client.Travel(time.Minute)
		made = append(made, e.backup("--keep", "2", "--no-media"))
	}
	left, _ := filepath.Glob(filepath.Join(e.dir, "*.tar.gz"))
	want := []string{filepath.Join(e.dir, "notes.tar.gz"), made[1], made[2]}
	slices.Sort(left)
	slices.Sort(want)
	if !slices.Equal(left, want) {
		t.Errorf("after --keep 2: %v, want %v", left, want)
	}
}

func TestRestoreRefuses(t *testing.T) {
	e := newBackupEnv(t)
	e.addAuthor("Ada")
	e.put("media/0193-a.png", "a picture")
	archive := e.backup()
	e.addAuthor("Bob")

	other := backup.DriverSQLite
	if e.driver == backup.DriverSQLite {
		other = backup.DriverPostgres
	}
	cases := []struct {
		name, want string
		keepSums   bool
		change     func(name string, data []byte) []byte
		before     func()
		version    string
	}{
		{
			name: "tampered file", want: "is not the file that was backed up", keepSums: true,
			change: func(name string, data []byte) []byte {
				if name == "media/0193-a.png" {
					return []byte("another picture")
				}
				return data
			},
		},
		{
			name: "newer format", want: "format 3",
			change: changeManifest(t, func(m map[string]any) { m["format"] = 3 }),
		},
		{
			name: "other driver", want: "is not a restore",
			change: changeManifest(t, func(m map[string]any) { m["database"].(map[string]any)["driver"] = other }),
		},
		{
			name: "unknown migration", want: "2099_01_01_000000_from_the_future",
			change: changeManifest(t, func(m map[string]any) {
				m["migrations"] = append(m["migrations"].([]any), "2099_01_01_000000_from_the_future")
			}),
		},
		{
			name: "newer version", want: "newer than this", version: "v0.3.0",
			change: changeManifest(t, func(m map[string]any) { m["pannier_version"] = "v0.4.0" }),
		},
		{
			name: "running server", want: "is running on",
			change: func(_ string, data []byte) []byte { return data },
			before: func() {
				if err := e.client.Tick("pannier:heartbeat"); err != nil {
					t.Fatal(err)
				}
			},
		},
		{
			name: "not a backup", want: "not a Pannier backup",
			change: func(name string, data []byte) []byte {
				if name == backup.ManifestName {
					return []byte("{}")
				}
				return data
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			bad := filepath.Join(t.TempDir(), "bad.tar.gz")
			rewrite(t, archive, bad, tc.keepSums, tc.change)
			if tc.version != "" {
				backup.BinaryVersion = func() string { return tc.version }
				t.Cleanup(func() { backup.BinaryVersion = buildinfo.Version })
			}
			if tc.before != nil {
				tc.before()
				t.Cleanup(func() {
					if err := backup.ClearProcesses(e.client.Context()); err != nil {
						t.Fatal(err)
					}
				})
			}
			out := e.client.Command("pannier:restore --yes " + bad)
			out.AssertExitCode(1).AssertErrorOutputContains("Nothing was changed").AssertErrorOutputContains(tc.want)
			if got := e.authors(); !slices.Equal(got, []string{"Ada", "Bob"}) {
				t.Errorf("a refused restore changed the data: %v", got)
			}
		})
	}

	// A heartbeat older than 90 seconds is a process that has stopped.
	if err := backup.Beat(e.client.Context(), backup.KindServe, time.Now().Add(-5*time.Minute)); err != nil {
		t.Fatal(err)
	}
	e.client.Command("pannier:restore --yes " + archive).AssertSuccessful()
	if got := e.authors(); !slices.Equal(got, []string{"Ada"}) {
		t.Errorf("authors after the restore: %v", got)
	}
	if running, err := backup.Running(e.client.Context(), time.Now().Add(time.Hour)); err != nil || len(running) != 0 {
		t.Errorf("restore left heartbeat rows: %v %v", running, err)
	}
}

func TestRestoreAsksFirstAndReadsOnlyFiles(t *testing.T) {
	e := newBackupEnv(t)
	e.addAuthor("Ada")
	archive := e.backup("--no-media")
	e.addAuthor("Bob")

	e.client.Command("pannier:restore "+archive, laraveltest.Answer("Replace the database and the media files with this backup?", "no")).
		AssertExitCode(1).AssertErrorOutputContains("Nothing was changed")
	if got := e.authors(); !slices.Equal(got, []string{"Ada", "Bob"}) {
		t.Errorf("a declined restore changed the data: %v", got)
	}
	e.client.Command("pannier:restore -").AssertExitCode(2)
	e.client.Command("pannier:backup --output=- --keep 3").AssertExitCode(2)
}

func TestBackupWritesToStandardOutputAndADisk(t *testing.T) {
	e := newBackupEnv(t)
	e.addAuthor("Ada")
	out := e.client.Command("pannier:backup --output=-").AssertSuccessful()
	gz, err := gzip.NewReader(strings.NewReader(out.Stdout))
	if err != nil {
		t.Fatalf("standard output is not an archive: %v", err)
	}
	hdr, err := tar.NewReader(gz).Next()
	if err != nil || hdr.Name != backup.ManifestName {
		t.Fatalf("the first entry is %v (%v)", hdr, err)
	}

	e.client.Command("pannier:backup --disk public --output backups --no-media").AssertSuccessful()
	var found []string
	for p, err := range e.disk().Files(e.client.Context(), "backups") {
		if err != nil {
			t.Fatal(err)
		}
		found = append(found, p)
	}
	if len(found) != 1 || !backup.IsBackupName(filepath.Base(found[0])) {
		t.Errorf("files on the disk: %v", found)
	}
	e.client.Command("pannier:backup --disk nowhere").AssertExitCode(1).AssertErrorOutputContains("No disk named")
}

func TestHeartbeatTickRecordsAndForgetsTheProcess(t *testing.T) {
	e := newBackupEnv(t)
	ctx := e.client.Context()
	if err := e.client.Tick("pannier:heartbeat"); err != nil {
		t.Fatal(err)
	}
	if running, err := backup.Running(ctx, time.Now()); err != nil || len(running) != 1 || running[0].PID != os.Getpid() {
		t.Fatalf("running after a beat: %+v %v", running, err)
	}
	if err := e.client.Tick("pannier:heartbeat-stop"); err != nil {
		t.Fatal(err)
	}
	if running, err := backup.Running(ctx, time.Now()); err != nil || len(running) != 0 {
		t.Fatalf("running after shutdown: %+v %v", running, err)
	}
	// The scheduler's runs count too.
	e.client.Command("pannier:publish-due").AssertSuccessful()
	if running, err := backup.Running(ctx, time.Now()); err != nil || len(running) != 1 || running[0].Kind != backup.KindSchedule {
		t.Fatalf("running after publish-due: %+v %v", running, err)
	}
}

// A container that stopped its own processes restores at once, and still not
// while the site runs on another machine.
func TestRestoreWithThisMachineStopped(t *testing.T) {
	e := newBackupEnv(t)
	e.addAuthor("Ada")
	archive := e.backup()
	ctx := e.client.Context()
	e.client.Command("pannier:publish-due").AssertSuccessful() // the scheduler's row, which nothing removes
	restore := []string{"pannier:restore", "--yes", "--stopped-here", archive}

	e.client.CommandArgs(slices.DeleteFunc(slices.Clone(restore), func(s string) bool { return s == "--stopped-here" })).
		AssertExitCode(1).AssertErrorOutputContains("is running on")
	now := time.Now().UTC()
	if err := db.Table(backup.ProcessTable).Insert(ctx, db.Values{
		"id": "web-2/7", "host": "web-2", "pid": 7, "kind": backup.KindServe, "started_at": now, "seen_at": now,
	}); err != nil {
		t.Fatal(err)
	}
	e.client.CommandArgs(restore).AssertExitCode(1).AssertErrorOutputContains("is running on web-2 (serve")
	if _, err := db.Table(backup.ProcessTable).WhereEq("host", "web-2").Delete(ctx); err != nil {
		t.Fatal(err)
	}
	e.client.CommandArgs(restore).AssertSuccessful()
}

func TestMigrateRecordsTheSchemaItApplied(t *testing.T) {
	e := newBackupEnv(t)
	ctx := e.client.Context()
	e.client.Command("pannier:migrate").AssertSuccessful()
	if applied, _ := audit.List(ctx, audit.Query{Events: []string{audit.SchemaApplied}}); len(applied) != 0 {
		t.Fatalf("a migrate that changed nothing was recorded: %+v", applied)
	}
	if err := lschema.Drop(ctx, "authors"); err != nil {
		t.Fatal(err)
	}
	e.client.Command("pannier:migrate").AssertSuccessful()
	applied, err := audit.List(ctx, audit.Query{Events: []string{audit.SchemaApplied}})
	if err != nil || len(applied) != 1 || applied[0].ActorName != "Command line" || applied[0].Data["via"] != "cli" {
		t.Fatalf("the migrate was recorded as %+v (%v)", applied, err)
	}
	steps, _ := applied[0].Data["steps"].([]any)
	if len(steps) == 0 || !strings.Contains(fmt.Sprint(steps), "authors") {
		t.Fatalf("the recorded steps are %v", applied[0].Data)
	}
}

func TestRestoreKeepsTheHistoryRecordedAfterTheBackup(t *testing.T) {
	e := newBackupEnv(t)
	e.addAuthor("Ada")
	archive := e.backup()
	ctx := e.client.Context()
	made, err := audit.List(ctx, audit.Query{Events: []string{audit.BackupCreated}})
	if err != nil || len(made) != 1 || made[0].SubjectID != filepath.Base(archive) || made[0].Data["via"] != "cli" {
		t.Fatalf("the backup was recorded as %+v (%v)", made, err)
	}

	e.addAuthor("Bob")
	out := e.client.Command("pannier:restore --yes " + archive).AssertSuccessful()
	out.AssertErrorOutputContains("history and audit rows recorded since the backup")

	trails, _ := filepath.Glob(filepath.Join(config.From(ctx).App.StoragePath("backups"), "audit-before-restore-*.jsonl"))
	if len(trails) != 1 {
		t.Fatalf("got trail files %v\n%s", trails, out.Stderr)
	}
	info, err := os.Stat(trails[0])
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Errorf("the trail's mode is %v, want 0600", info.Mode().Perm())
	}
	raw, err := os.ReadFile(trails[0])
	if err != nil {
		t.Fatal(err)
	}
	kinds := map[string]int{}
	var bob bool
	for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		var l struct {
			Kind string         `json:"kind"`
			Row  map[string]any `json:"row"`
		}
		if err := json.Unmarshal([]byte(line), &l); err != nil {
			t.Fatalf("not JSON Lines: %v: %s", err, line)
		}
		kinds[l.Kind]++
		if l.Kind == "version" && strings.Contains(fmt.Sprint(l.Row), "Bob") {
			bob = true
		}
	}
	if !bob || kinds["changeset"] == 0 || kinds["event"] == 0 {
		t.Fatalf("the trail holds %v (Bob's version: %v):\n%s", kinds, bob, raw)
	}

	// The restored database no longer has Bob's version, but records the
	// restore itself.
	restored, err := audit.List(ctx, audit.Query{Events: []string{audit.BackupRestored}})
	if err != nil || len(restored) != 1 || restored[0].Data["trail"] != trails[0] || restored[0].Data["trail_entries"] == float64(0) {
		t.Fatalf("the restore was recorded as %+v (%v)", restored, err)
	}
}

// The log of missing pages is left out of backups: traffic fills it again
// (ADR 0033). Its table is in the backup, empty.
func TestBackupLeavesTheMissingPagesOut(t *testing.T) {
	e := newBackupEnv(t)
	ctx := e.client.Context()
	if err := missingpages.Migration.Run(ctx); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	if err := db.Table(missingpages.Table).Insert(ctx, db.Values{"id": "m1", "path": "/old-page", "locale": "", "hits": 3, "first_seen_at": now, "last_seen_at": now}); err != nil {
		t.Fatal(err)
	}
	e.addAuthor("Ada")
	archive := e.backup()
	e.client.Command("pannier:restore --yes " + archive).AssertSuccessful()
	if got := e.authors(); !slices.Equal(got, []string{"Ada"}) {
		t.Errorf("authors after the restore: %v", got)
	}
	n, err := db.Table(missingpages.Table).Count(e.client.Context())
	if err != nil || n != 0 {
		t.Errorf("the restored log holds %d rows (%v), want an empty table", n, err)
	}
}

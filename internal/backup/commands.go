package backup

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"math"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/console"
	"go.laravel.com/db"
	lschema "go.laravel.com/schema"
	"go.laravel.com/storage"

	"github.com/panniercms/pannier/internal/audit"
	"github.com/panniercms/pannier/internal/brand"
	"github.com/panniercms/pannier/internal/buildinfo"
	"github.com/panniercms/pannier/internal/cli"
	"github.com/panniercms/pannier/internal/clock"
	"github.com/panniercms/pannier/internal/presence"
	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/internal/version"
	"github.com/panniercms/pannier/schema"
)

// Backup and restore (ADR 0027): pannier:backup writes the database, the
// media files and the files visitors sent with forms to one archive,
// pannier:restore checks an archive against this build and the running
// processes, then puts it back. The archive format and the database copies
// are in archive.go and the database files.

// HeartbeatTicks keep a row in pannier_processes for each server, queue
// worker and long-running command, so a restore can see them. The second
// tick only runs at a clean shutdown, and removes the row.
func HeartbeatTicks() []laravel.Tick {
	return []laravel.Tick{
		{
			Name: brand.Slug + ":heartbeat", Every: BeatEvery, Jitter: 3 * time.Second, Immediately: true,
			Run: func(ctx context.Context) error { return Beat(ctx, hostKind(ctx), clock.Now(ctx)) },
		},
		{
			Name: brand.Slug + ":heartbeat-stop", Every: math.MaxInt64, RunOnShutdown: true,
			Run: func(ctx context.Context) error { return Forget(ctx, hostKind(ctx)) },
		},
	}
}

func hostKind(ctx context.Context) string {
	host, _ := laravel.CurrentHost(ctx)
	switch {
	case host.IsServer():
		return KindServe
	case host.IsWorker():
		return KindWorker
	case host.Command != "":
		return host.Command
	}
	return "process"
}

// BeatSchedule records a run of the scheduler, which runs no ticks. A
// failure is logged and does not stop publishing.
func BeatSchedule(ctx context.Context) {
	if err := Beat(ctx, KindSchedule, clock.Now(ctx)); err != nil {
		slog.WarnContext(ctx, "pannier: could not record the scheduler's run", "error", err)
	}
}

// BackupCommand writes a backup archive.
type BackupCommand struct {
	// MediaDisk is the media library's disk, Registry the collections and
	// Migrations Pannier's own migrations, all of which the manifest
	// describes.
	MediaDisk  string
	Registry   *schema.Registry
	Migrations []db.Migration
	// FormsDisk is the disk that keeps the files visitors send with forms
	// (ADR 0034, phase 4), or "" on a site without the forms collection.
	FormsDisk string

	output      string
	disk        string
	keep        int
	noMedia     bool
	noFormFiles bool
}

func (*BackupCommand) Name() string { return brand.Slug + ":backup" }
func (*BackupCommand) Description() string {
	return "Write the database, the media files and the files sent with forms to one archive, which " + brand.Slug + ":restore reads"
}

func (b *BackupCommand) Flags(flags *flag.FlagSet) {
	flags.StringVar(&b.output, "output", "", "Where to write: a `path` to a file or a directory, or - for standard output (default storage/backups/; with --disk, a path on that disk)")
	flags.StringVar(&b.disk, "disk", "", "Write to the Laravel Go storage disk with this `name`, such as an off-site bucket")
	flags.IntVar(&b.keep, "keep", 0, "After a successful backup, delete all but the newest `n` backups in the same place")
	flags.BoolVar(&b.noMedia, "no-media", false, "Leave the media files out, for a bucket that keeps versions of its own")
	flags.BoolVar(&b.noFormFiles, "no-form-files", false, "Leave out the files visitors sent with forms, for a forms disk backed up on its own")
}

// backupFile is a file of a disk to copy.
type backupFile struct {
	path string
	size int64
}

func (b *BackupCommand) Run(ctx context.Context, c *console.Console) error {
	ctx = audit.WithOrigin(ctx, audit.CommandOrigin())
	cfg, conn := config.From(ctx), db.From(ctx)
	switch {
	case b.keep < 0:
		return console.Usagef("--keep takes the number of backups to keep, such as --keep 14")
	case b.output == "-" && (b.disk != "" || b.keep > 0):
		return console.Usagef("--output=- writes to standard output, so it does not go with --disk or --keep")
	}
	driver, err := databaseDriver(conn)
	if err != nil {
		return err
	}
	created := clock.Now(ctx).UTC().Truncate(time.Second)
	name := FileName(created)

	// Where the archive goes, and where the temporary database copy goes:
	// next to a local output, otherwise in storage/backups.
	scratch := cfg.App.StoragePath("backups")
	var outDir, outFile, diskDir, diskPath string
	switch {
	case b.disk != "":
		if _, ok := cfg.Filesystems.Disks[b.disk]; !ok {
			c.Errorf("No disk named %q is configured: add it to config.Filesystems.Disks, or leave out --disk.", b.disk)
			return console.Exit(1)
		}
		diskDir, diskPath = diskTarget(b.output, name)
	case b.output == "-":
	default:
		outDir, outFile = localTarget(b.output, scratch, name)
		scratch = outDir
	}
	if err := os.MkdirAll(scratch, 0o700); err != nil {
		return err
	}

	// The database first, so a failure leaves nothing behind.
	copyFile, err := os.CreateTemp(scratch, "."+brand.Slug+"-backup-*.db")
	if err != nil {
		return err
	}
	_ = copyFile.Close()
	defer func() { _ = os.Remove(copyFile.Name()) }()
	var dbName string
	switch driver {
	case DriverSQLite:
		dbName = SQLiteName
		if err := CopySQLite(ctx, conn, copyFile.Name()); err != nil {
			return err
		}
	case DriverPostgres:
		dbName = PostgresName
		server, err := ServerMajor(ctx, conn)
		if err != nil {
			return err
		}
		if _, err := CheckTool(ctx, "pg_dump", server); err != nil {
			c.Error(err.Error())
			return console.Exit(1)
		}
		if err := Dump(ctx, DatabaseURL(cfg), copyFile.Name()); err != nil {
			return err
		}
	}

	manifest, media, formFiles, err := b.manifest(ctx, conn, driver, dbName, created)
	if err != nil {
		return err
	}
	write := func(w io.Writer) error {
		aw := NewWriter(w, created)
		if err := aw.AddManifest(manifest); err != nil {
			return err
		}
		if err := aw.AddFile(dbName, copyFile.Name()); err != nil {
			return err
		}
		for _, f := range media {
			if err := addFile(ctx, aw, storage.Use(b.MediaDisk), f); err != nil {
				return err
			}
		}
		for _, f := range formFiles {
			if err := addFile(ctx, aw, storage.Use(b.FormsDisk), f); err != nil {
				return err
			}
		}
		return aw.Close()
	}

	var where string
	switch {
	case b.output == "-":
		out := bufio.NewWriterSize(c.Stdout(), 1<<20)
		if err := write(out); err != nil {
			return err
		}
		if err := out.Flush(); err != nil {
			return err
		}
		where = "standard output"
	case b.disk != "":
		if err := writeTemp(scratch, write, func(f *os.File) error {
			return storage.Use(b.disk).WriteStream(ctx, diskPath, f)
		}); err != nil {
			return err
		}
		where = fmt.Sprintf("%s on the %q disk", diskPath, b.disk)
	default:
		if err := writeTemp(outDir, write, func(f *os.File) error { return os.Rename(f.Name(), outFile) }); err != nil {
			return err
		}
		where = outFile
	}

	records := 0
	for _, n := range manifest.Schema.Collections {
		records += n
	}
	mediaNote := fmt.Sprintf("%s, %s", cli.Counted(manifest.Media.Files, "media file", "media files"), humanBytes(manifest.Media.Bytes))
	if !manifest.Media.Included {
		mediaNote = "no media files (--no-media)"
	}
	if ff := manifest.FormFiles; ff != nil {
		if ff.Included {
			mediaNote += fmt.Sprintf(", %s sent with forms, %s", cli.Counted(ff.Files, "file", "files"), humanBytes(ff.Bytes))
		} else {
			mediaNote += ", no files sent with forms (--no-form-files)"
		}
	}
	c.Successf("Wrote %s: %s in %s, %s.", where, cli.Counted(records, "record", "records"), cli.Counted(len(manifest.Schema.Collections), "collection", "collections"), mediaNote)
	if ff := manifest.FormFiles; ff != nil && ff.Included && ff.Files > 0 {
		c.Warn("The archive holds files that people outside your organisation sent with forms: keep it encrypted, and only as long as you need it.")
	}
	data := map[string]any{
		"title": name, "where": where, "disk": b.disk, "records": records,
		"collections": len(manifest.Schema.Collections), "media_included": manifest.Media.Included,
		"media_files": manifest.Media.Files, "media_bytes": manifest.Media.Bytes,
	}
	if ff := manifest.FormFiles; ff != nil {
		data["form_files_included"], data["form_files"], data["form_files_bytes"] = ff.Included, ff.Files, ff.Bytes
	}
	if _, err := audit.Record(ctx, audit.Event{
		Event: audit.BackupCreated, Subject: "backup", SubjectID: name, Data: data,
	}.Actor(cli.SystemActor(cli.CommandLine))); err != nil {
		return err
	}

	if b.keep > 0 {
		deleted, err := b.prune(ctx, outDir, diskDir)
		if err != nil {
			return fmt.Errorf("the backup was written, but older backups could not be deleted: %w", err)
		}
		if len(deleted) > 0 {
			c.Infof("Deleted %s, keeping the newest %d.", cli.Counted(len(deleted), "older backup", "older backups"), b.keep)
		}
	}
	return nil
}

// manifest describes the backup, and lists the media files and the forms'
// files to copy.
func (b *BackupCommand) manifest(ctx context.Context, conn *db.DB, driver, dbName string, created time.Time) (Manifest, []backupFile, []backupFile, error) {
	m := Manifest{
		Format: Format, CreatedAt: created, PannierVersion: manifestVersion(BinaryVersion()),
		Database: Database{Driver: driver, File: dbName},
		Media:    Media{Disk: b.MediaDisk, Included: !b.noMedia},
	}
	statuses, err := (db.Migrator{DB: conn, Migrations: b.Migrations}).Status(ctx)
	if err != nil {
		return m, nil, nil, err
	}
	m.Migrations = []string{}
	for _, st := range statuses {
		if st.Batch > 0 {
			m.Migrations = append(m.Migrations, st.Name)
		}
	}
	if m.Schema, err = Describe(ctx, b.Registry); err != nil {
		return m, nil, nil, err
	}
	var media, formFiles []backupFile
	if !b.noMedia {
		if media, err = listFiles(ctx, b.MediaDisk, MediaDir, IsMedia, &m.Media); err != nil {
			return m, nil, nil, fmt.Errorf("list the media files: %w", err)
		}
	}
	if b.FormsDisk != "" {
		m.FormFiles = &Media{Disk: b.FormsDisk, Included: !b.noFormFiles}
		if !b.noFormFiles {
			if formFiles, err = listFiles(ctx, b.FormsDisk, FormFilesDir, IsFormFile, m.FormFiles); err != nil {
				return m, nil, nil, fmt.Errorf("list the files sent with forms: %w", err)
			}
		}
	}
	return m, media, formFiles, nil
}

// listFiles lists the files under dir on the disk name that keep says a
// backup holds, sorted by path, and counts them in into. A form's file is
// named by its path, two UUIDs, never by the name its visitor gave it.
func listFiles(ctx context.Context, name, dir string, keep func(string) bool, into *Media) ([]backupFile, error) {
	var files []backupFile
	disk := storage.Use(name)
	for p, err := range disk.AllFiles(ctx, dir) {
		if err != nil {
			return nil, err
		}
		if !keep(p) {
			continue
		}
		meta, err := disk.Stat(ctx, p)
		if err != nil {
			return nil, fmt.Errorf("read %s: %w", p, err)
		}
		files = append(files, backupFile{p, meta.Size})
		into.Files++
		into.Bytes += meta.Size
	}
	slices.SortFunc(files, func(x, y backupFile) int { return strings.Compare(x.path, y.path) })
	return files, nil
}

func addFile(ctx context.Context, aw *Writer, disk *storage.Disk, f backupFile) error {
	r, err := disk.ReadStream(ctx, f.path)
	if err != nil {
		return fmt.Errorf("read %s: %w", f.path, err)
	}
	defer func() { _ = r.Close() }()
	return aw.Add(f.path, f.size, r)
}

// writeTemp writes the archive to a temporary file in dir, mode 0600, then
// hands the finished file to done, which moves or uploads it. The
// temporary file is removed in every case.
func writeTemp(dir string, write func(io.Writer) error, done func(*os.File) error) error {
	f, err := os.CreateTemp(dir, "."+brand.Slug+"-backup-*.partial")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(f.Name()) }()
	defer func() { _ = f.Close() }()
	buf := bufio.NewWriterSize(f, 1<<20)
	if err := write(buf); err != nil {
		return err
	}
	if err := buf.Flush(); err != nil {
		return err
	}
	if err := f.Sync(); err != nil {
		return err
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return err
	}
	return done(f)
}

// localTarget returns the directory and file a local --output names: a
// path ending in .tar.gz, or an existing file, is the file; anything else
// is a directory that receives name.
func localTarget(output, fallback, name string) (dir, file string) {
	if output == "" {
		output = fallback
	}
	if info, err := os.Stat(output); strings.HasSuffix(output, ".tar.gz") || (err == nil && !info.IsDir()) {
		return filepath.Dir(output), output
	}
	return output, filepath.Join(output, name)
}

// diskTarget returns the directory and path on a disk that --output names,
// the same way.
func diskTarget(output, name string) (dir, file string) {
	output = strings.Trim(output, "/")
	if strings.HasSuffix(output, ".tar.gz") {
		return path.Dir(output), output
	}
	return output, path.Join(output, name)
}

// prune deletes all but the newest b.keep backups in the place the backup
// went, counting only files named as FileName names them.
func (b *BackupCommand) prune(ctx context.Context, dir, diskDir string) ([]string, error) {
	var names []string
	if b.disk != "" {
		disk := storage.Use(b.disk)
		for p, err := range disk.Files(ctx, diskDir) {
			if err != nil {
				return nil, err
			}
			if IsBackupName(path.Base(p)) {
				names = append(names, p)
			}
		}
	} else {
		entries, err := os.ReadDir(dir)
		if err != nil {
			return nil, err
		}
		for _, e := range entries {
			if e.Type().IsRegular() && IsBackupName(e.Name()) {
				names = append(names, filepath.Join(dir, e.Name()))
			}
		}
	}
	slices.Sort(names)
	if len(names) <= b.keep {
		return nil, nil
	}
	old := names[:len(names)-b.keep]
	for _, p := range old {
		var err error
		if b.disk != "" {
			err = storage.Use(b.disk).Delete(ctx, p)
		} else {
			err = os.Remove(p)
		}
		if err != nil {
			return nil, err
		}
	}
	return old, nil
}

// RestoreCommand puts a backup archive back.
type RestoreCommand struct {
	// MediaDisk, FormsDisk, Registry and Migrations are as BackupCommand's.
	MediaDisk  string
	FormsDisk  string
	Registry   *schema.Registry
	Migrations []db.Migration
	// PauseWebhooks pauses every webhook after the restore, and Reapply
	// erases again what the audit events since the backup erased.
	PauseWebhooks func(ctx context.Context, at time.Time) (int, error)
	Reapply       func(ctx context.Context, since []audit.Event) (int, error)

	yes         bool
	noSafety    bool
	stoppedHere bool
}

func (*RestoreCommand) Name() string { return brand.Slug + ":restore" }
func (*RestoreCommand) Description() string {
	return "Replace the database, the media files and the files sent with forms with a backup from " + brand.Slug + ":backup, after checking it"
}

func (*RestoreCommand) Arguments() []laravel.Argument {
	return []laravel.Argument{{Name: "file", Description: "The backup archive, such as storage/backups/" + FileName(time.Date(2026, 12, 8, 10, 15, 0, 0, time.UTC)), Required: true}}
}

func (r *RestoreCommand) Flags(flags *flag.FlagSet) {
	flags.BoolVar(&r.yes, "yes", false, "Restore without asking for confirmation")
	flags.BoolVar(&r.noSafety, "no-safety-backup", false, "PostgreSQL: do not dump the current database to storage/backups before restoring")
	flags.BoolVar(&r.stoppedHere, "stopped-here", false, "This machine's own processes are stopped: do not wait for the 90 seconds in which they still count as running. Others still do")
}

func (r *RestoreCommand) Run(ctx context.Context, c *console.Console) error {
	ctx = audit.WithOrigin(ctx, audit.CommandOrigin())
	if len(c.Args) != 1 {
		return console.Usagef("give the backup archive, such as: %s:restore storage/backups/%s", brand.Slug, FileName(time.Date(2026, 12, 8, 10, 15, 0, 0, time.UTC)))
	}
	file := c.Args[0]
	if file == "-" {
		return console.Usagef("restore reads the archive twice, once to check it and once to apply it, so it needs a file: save the backup to a file first")
	}
	cfg, conn := config.From(ctx), db.From(ctx)
	refuse := func(format string, args ...any) error {
		c.Errorf("Nothing was changed: "+format, args...)
		return console.Exit(1)
	}

	m, err := ReadManifest(file)
	switch {
	case errors.Is(err, ErrNewerFormat), errors.Is(err, ErrNotBackup):
		return refuse("%s.", err.Error())
	case err != nil:
		return err
	}

	driver, err := databaseDriver(conn)
	if err != nil {
		return err
	}
	if m.Database.Driver != driver {
		return refuse("the backup holds a %s database, and this installation uses %s. Moving between SQLite and PostgreSQL is not a restore.", driverName(m.Database.Driver), driverName(driver))
	}

	statuses, err := (db.Migrator{DB: conn, Migrations: r.Migrations}).Status(ctx)
	if err != nil {
		return err
	}
	known := map[string]bool{}
	for _, st := range statuses {
		known[st.Name] = true
	}
	var unknown []string
	for _, name := range m.Migrations {
		if !known[name] {
			unknown = append(unknown, name)
		}
	}
	if len(unknown) > 0 {
		return refuse("the backup lists %s this installation does not know: %s. It comes from a newer %s or application: upgrade first. On a new server, run `migrate` before restoring, so the database lists this build's migrations.",
			cli.Counted(len(unknown), "migration", "migrations"), strings.Join(unknown, ", "), brand.Name)
	}

	mine := BinaryVersion()
	switch {
	case isDevel(m.PannierVersion) || isDevel(mine):
		c.Warnf("The backup was made with %s %s and this is %s; a development build's version cannot be compared.", brand.Name, m.PannierVersion, manifestVersion(mine))
	case buildinfo.Compare(trimVersion(m.PannierVersion), trimVersion(mine)) > 0:
		return refuse("the backup was made with %s %s, newer than this %s. Upgrade first.", brand.Name, m.PannierVersion, mine)
	}

	running, err := Running(ctx, clock.Now(ctx))
	if err != nil {
		return err
	}
	if r.stoppedHere {
		running = slices.DeleteFunc(running, func(p Process) bool { return p.Host == hostname() })
	}
	if len(running) > 0 {
		var lines []string
		for _, p := range running {
			lines = append(lines, fmt.Sprintf("%s is running on %s (%s, PID %d, seen %d s ago).", brand.Name, p.Host, p.Kind, p.PID, int(clock.Now(ctx).Sub(p.SeenAt).Seconds())))
		}
		return refuse("%s Stop it first, the scheduler and any Litestream included.", strings.Join(lines, " "))
	}

	var live string
	switch driver {
	case DriverSQLite:
		if live = SQLiteFile(cfg); live == "" {
			return refuse("the database is in memory, so there is no file to restore into.")
		}
	case DriverPostgres:
		server, err := ServerMajor(ctx, conn)
		if err != nil {
			return err
		}
		tools := []string{"pg_restore"}
		if !r.noSafety {
			tools = append(tools, "pg_dump")
		}
		for _, tool := range tools {
			if _, err := CheckTool(ctx, tool, server); err != nil {
				return refuse("%s.", err.Error())
			}
		}
	}

	c.Infof("Checking %s against its checksums…", file)
	contents, err := Verify(file)
	if err != nil {
		return refuse("%s.", err.Error())
	}
	if contents.Database != m.Database.File {
		return refuse("the archive does not hold the database its manifest names (%s).", m.Database.File)
	}
	if contents.FormFiles > 0 {
		switch {
		case m.FormFiles == nil || !m.FormFiles.Included:
			return refuse("the archive holds files sent with forms that its manifest does not list.")
		case r.FormsDisk == "":
			return refuse("the backup holds %s sent with forms, and this site has no forms collection to restore them to.", cli.Counted(contents.FormFiles, "file", "files"))
		}
	}

	r.summarise(ctx, c, m, contents)
	if !r.yes {
		ok, err := c.Confirm(ctx, "Replace the database and the media files with this backup?", false)
		if err != nil {
			return err
		}
		if !ok {
			c.Warn("Nothing was changed. Run again with --yes to restore without the question.")
			return console.Exit(1)
		}
	}

	return r.apply(ctx, c, cfg, conn, file, m, contents, live, statuses)
}

// summarise prints what the backup holds, and whether its tables differ
// from the live ones.
func (r *RestoreCommand) summarise(ctx context.Context, c *console.Console, m Manifest, contents Contents) {
	c.Linef("Backup made %s with %s %s (%s).", m.CreatedAt.UTC().Format("2006-01-02 15:04:05 UTC"), brand.Name, m.PannierVersion, driverName(m.Database.Driver))
	for _, name := range slices.Sorted(maps.Keys(m.Schema.Collections)) {
		c.Linef("  %-24s %s", name, cli.Counted(m.Schema.Collections[name], "record", "records"))
	}
	if m.Media.Included {
		c.Linef("  %-24s %s, %s", "media", cli.Counted(contents.MediaFiles, "file", "files"), humanBytes(contents.MediaBytes))
	} else {
		c.Linef("  %-24s not in the backup (made with --no-media); the files on the disk stay as they are", "media")
	}
	switch ff := m.FormFiles; {
	case ff != nil && ff.Included:
		c.Linef("  %-24s %s, %s", "files sent with forms", cli.Counted(contents.FormFiles, "file", "files"), humanBytes(contents.FormBytes))
	case ff != nil:
		c.Linef("  %-24s not in the backup (made with --no-form-files); the files on the disk stay as they are", "files sent with forms")
	case r.FormsDisk != "":
		c.Linef("  %-24s not in the backup (made before backups held them); the files on the disk stay as they are", "files sent with forms")
	}
	if current, err := Describe(ctx, r.Registry); err == nil && current.Fingerprint != m.Schema.Fingerprint {
		c.Warn("The backup's collection tables differ from this database's; after the restore they are compared with the models.")
	}
}

// apply writes the media files, then the database, then tidies up.
func (r *RestoreCommand) apply(ctx context.Context, c *console.Console, cfg *config.Config, conn *db.DB, file string, m Manifest, contents Contents, live string, before []db.MigrationStatus) error {
	stamp := clock.Now(ctx).UTC().Format("20060102T150405Z")
	backups := cfg.App.StoragePath("backups")
	var dbFile string
	if live != "" {
		dbFile = live + ".restore-" + stamp
	} else {
		if err := os.MkdirAll(backups, 0o700); err != nil {
			return err
		}
		dbFile = filepath.Join(backups, "."+brand.Slug+"-restore-"+stamp+".pgdump")
	}
	defer func() { _ = os.Remove(dbFile) }()

	disk := storage.Use(r.MediaDisk)
	written, formsWritten := 0, 0
	err := Walk(file, func(name string, _ int64, rd io.Reader) error {
		switch {
		case name == contents.Database:
			return writeFile(dbFile, rd)
		case IsMedia(name):
			if err := disk.WriteStream(ctx, name, rd); err != nil {
				return fmt.Errorf("write %s: %w", name, err)
			}
			written++
		case IsFormFile(name):
			// Run checked that this site has a forms disk. The archive's
			// reader lets a form's file through only as two UUIDs under
			// submissions/, so it is written nowhere else.
			if err := storage.Use(r.FormsDisk).WriteStream(ctx, name, rd); err != nil {
				return fmt.Errorf("write %s: %w", name, err)
			}
			formsWritten++
		}
		return nil
	})
	if err != nil {
		c.Errorf("The restore stopped before the database was changed: %v", err)
		if written > 0 {
			c.Warnf("%s %s written; files no record names are harmless.", cli.Counted(written, "media file", "media files"), cli.Plural(written, "was", "were"))
		}
		if formsWritten > 0 {
			c.Warnf("%s sent with forms %s written; %s:forms prune deletes those no submission names a day later.", cli.Counted(formsWritten, "file", "files"), cli.Plural(formsWritten, "was", "were"), brand.Slug)
		}
		return console.Exit(1)
	}
	if m.Media.Included {
		c.Successf("Restored %s. Files on the disk that the backup lacks were left alone.", cli.Counted(written, "media file", "media files"))
	}
	if m.FormFiles != nil && m.FormFiles.Included && r.FormsDisk != "" {
		c.Successf("Restored %s sent with forms. Files on the disk that the backup lacks were left alone; %s:forms prune deletes them once no submission names them.", cli.Counted(formsWritten, "file", "files"), brand.Slug)
	}

	var safety string
	switch m.Database.Driver {
	case DriverSQLite:
		if err := CheckSQLite(ctx, conn, dbFile); err != nil {
			c.Errorf("The database was not changed: %v", err)
			return console.Exit(1)
		}
	}
	// The restore replaces the history too: keep what was recorded after
	// the backup was made, in a file beside the safety copy (ADR 0031).
	// Erasures, deletions and prunes of submissions made since the backup
	// are applied again once it is restored (ADR 0034, section 7).
	since, err := audit.Since(ctx, m.CreatedAt)
	if err != nil {
		c.Errorf("The database was not changed: the history recorded since the backup could not be read: %v", err)
		return console.Exit(1)
	}
	trail, kept, err := saveTrail(ctx, backups, stamp, m.CreatedAt)
	if err != nil {
		c.Errorf("The database was not changed: the history recorded since the backup could not be saved: %v", err)
		return console.Exit(1)
	}
	if kept > 0 {
		c.Infof("Saved %s recorded since the backup to %s.", cli.Counted(kept, "history and audit row", "history and audit rows"), trail)
	}

	switch m.Database.Driver {
	case DriverSQLite:
		safety = live + ".before-restore-" + stamp
		if err := SwapSQLite(ctx, conn, live, dbFile, safety); err != nil {
			c.Errorf("The database was not changed: %v", err)
			return console.Exit(1)
		}
		c.Successf("Restored the database. The previous one is kept at %s.", safety)
	case DriverPostgres:
		url := DatabaseURL(cfg)
		if !r.noSafety {
			safety = filepath.Join(backups, brand.Slug+"-before-restore-"+stamp+".pgdump")
			if err := Dump(ctx, url, safety); err != nil {
				c.Errorf("The database was not changed: the safety dump failed: %v", err)
				return console.Exit(1)
			}
			c.Infof("Saved the current database to %s.", safety)
		}
		if err := Restore(ctx, conn, url, dbFile); err != nil {
			c.Errorf("The restore failed after the current tables were dropped: %v", err)
			if safety != "" {
				c.Warnf("Load the safety dump to go back: pg_restore --single-transaction --no-owner --no-privileges --dbname=<database> %s", safety)
			}
			return console.Exit(1)
		}
		c.Success("Restored the database.")
	}

	// The restored database may lack the audit tables, if the backup is
	// older than them; the log line is written either way.
	audit.Forget(ctx)
	// Webhooks (ADR 0045, section 6): the restored site calls nobody until
	// someone checks each URL.
	paused, err := r.PauseWebhooks(ctx, clock.Now(ctx))
	if err != nil {
		c.Warnf("The webhooks could not be paused: %v. Pause them in the admin before the scheduler runs.", err)
	} else if paused > 0 {
		c.Warnf("Paused %s: this site was restored from a backup. Check each URL in Settings → Webhooks before resuming.", cli.Counted(paused, "webhook", "webhooks"))
	}
	reapplied, err := r.Reapply(ctx, since)
	if err != nil {
		c.Errorf("The submissions erased or deleted since the backup could not be deleted again: %v. Their IDs are in the submission.erased, submission.deleted and submission.pruned lines of %s; delete them before anyone reads them.", err, trail)
	} else if reapplied > 0 {
		c.Successf("Deleted again %s erased, deleted or pruned since the backup was made.", cli.Counted(reapplied, "submission", "submissions"))
	}
	data := map[string]any{
		"title": filepath.Base(file), "file": file, "backup_created_at": m.CreatedAt.UTC().Format(time.RFC3339),
		"trail_entries": kept, "reapplied_deletions": reapplied,
	}
	// The webhooks the restore paused, so Activity says why they wait.
	if paused > 0 {
		data["paused_webhooks"] = paused
	}
	if trail != "" {
		data["trail"] = trail
	}
	if safety != "" {
		data["safety"] = safety
	}
	if _, err := audit.Record(ctx, audit.Event{
		Event: audit.BackupRestored, Subject: "backup", SubjectID: filepath.Base(file), Data: data,
	}.Actor(cli.SystemActor(cli.CommandLine))); err != nil {
		return err
	}
	return r.afterRestore(ctx, c, m, before)
}

// trailLine is one line of the file a restore keeps: a version, an audit
// event or a changeset, with its kind.
type trailLine struct {
	Kind string `json:"kind"`
	Row  any    `json:"row"`
}

// saveTrail writes every version, audit event and changeset recorded at or
// after since to storage/backups/audit-before-restore-<stamp>.jsonl, oldest
// first, and returns the file and how many rows it holds. With nothing to
// keep it writes no file.
func saveTrail(ctx context.Context, dir, stamp string, since time.Time) (string, int, error) {
	versions, err := version.Since(ctx, since)
	if err != nil {
		return "", 0, err
	}
	events, err := audit.Since(ctx, since)
	if err != nil {
		return "", 0, err
	}
	changesets, err := audit.ChangesetsSince(ctx, since)
	if err != nil {
		return "", 0, err
	}
	n := len(versions) + len(events) + len(changesets)
	if n == 0 {
		return "", 0, nil
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", 0, err
	}
	path := filepath.Join(dir, "audit-before-restore-"+stamp+".jsonl")
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return "", 0, err
	}
	w := bufio.NewWriter(f)
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	write := func(kind string, row any) error { return enc.Encode(trailLine{Kind: kind, Row: row}) }
	for _, cs := range changesets {
		if err = write("changeset", cs); err != nil {
			break
		}
	}
	for _, v := range versions {
		if err != nil {
			break
		}
		err = write("version", v)
	}
	for _, e := range events {
		if err != nil {
			break
		}
		err = write("event", e)
	}
	if err == nil {
		err = w.Flush()
	}
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		_ = os.Remove(path)
		return "", 0, err
	}
	return path, n, nil
}

// afterRestore clears the restored heartbeat rows, of processes and of
// open editors, and says what the operator should do next: pending
// migrations, schema differences and schedules that are now overdue.
func (r *RestoreCommand) afterRestore(ctx context.Context, c *console.Console, m Manifest, before []db.MigrationStatus) error {
	if err := ClearProcesses(ctx); err != nil {
		return err
	}
	if err := presence.Clear(ctx); err != nil {
		return err
	}
	inBackup := map[string]bool{}
	for _, name := range m.Migrations {
		inBackup[name] = true
	}
	// Only this build's: one the replaced database had from a newer build
	// is gone with it, as it should be when going back a version.
	var pending []string
	for _, st := range before {
		if !inBackup[st.Name] && st.Registered {
			pending = append(pending, st.Name)
		}
	}
	needsMigrate := len(pending) > 0
	if needsMigrate {
		c.Warnf("%s %s not run on the restored database: %s", cli.Counted(len(pending), "migration", "migrations"), cli.Plural(len(pending), "has", "have"), strings.Join(pending, ", "))
	} else if plan, err := store.PlanMigration(ctx, r.Registry); err == nil && !plan.Empty() {
		needsMigrate = true
		c.Warn("The restored collection tables differ from the models:")
		for _, step := range plan.Steps {
			c.Linef("  [%s] %s", step.Risk, step.Summary)
		}
	}
	if needsMigrate {
		c.Warnf("Restore does not migrate. Run `migrate`, then `%s:migrate --dry-run` to read the plan and `%s:migrate` to apply it.", brand.Slug, brand.Slug)
	}

	if has, err := lschema.HasTable(ctx, store.ScheduleTable); err == nil && has {
		due, err := store.OverdueSchedules(ctx, clock.Now(ctx))
		if err != nil {
			return err
		}
		if len(due) > 0 {
			c.Warnf("%s past %s time; the scheduler carries %s out when it next runs. Cancel any you do not want first:", cli.Counted(len(due), "schedule is", "schedules are"), cli.Plural(len(due), "its", "their"), cli.Plural(len(due), "it", "them"))
			for _, sc := range due {
				c.Linef("  %s %s/%s, due %s", sc.Action, sc.Collection, sc.RecordID, sc.At.UTC().Format("2006-01-02 15:04 UTC"))
			}
		}
	}
	c.Successf("Restored the backup made %s.", m.CreatedAt.UTC().Format("2006-01-02 15:04:05 UTC"))
	return nil
}

func writeFile(name string, r io.Reader) error {
	f, err := os.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	if _, err := io.Copy(f, r); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}

// databaseDriver names the driver of conn as a manifest does.
func databaseDriver(conn *db.DB) (string, error) {
	switch conn.Dialect() {
	case db.SQLite:
		return DriverSQLite, nil
	case db.Postgres:
		return DriverPostgres, nil
	}
	return "", fmt.Errorf("%s backs up SQLite and PostgreSQL databases only", brand.Name)
}

func driverName(driver string) string {
	switch driver {
	case DriverSQLite:
		return "SQLite"
	case DriverPostgres:
		return "PostgreSQL"
	}
	return driver
}

// BinaryVersion is this build's Pannier version; tests replace it.
var BinaryVersion = buildinfo.Version

// manifestVersion writes a development build's version as (devel), as Go's
// build information does.
func manifestVersion(v string) string {
	if isDevel(v) {
		return "(devel)"
	}
	return v
}

func isDevel(v string) bool { return v == "" || v == "devel" || v == "(devel)" }

// trimVersion turns v1.2.3-rc.1 into 1.2.3 for compareVersions.
func trimVersion(v string) string {
	v = strings.TrimPrefix(v, "v")
	v, _, _ = strings.Cut(v, "-")
	v, _, _ = strings.Cut(v, "+")
	return v
}

func humanBytes(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(unit), 0
	for m := n / unit; m >= unit; m /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %ciB", float64(n)/float64(div), "KMGTPE"[exp])
}

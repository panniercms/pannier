package doctor

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net"
	"net/netip"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"

	"go.laravel.com/config"
	"go.laravel.com/db"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/admin"
	"github.com/panniercms/pannier/internal/accounts"
	"github.com/panniercms/pannier/internal/adminui"
	"github.com/panniercms/pannier/internal/audit"
	"github.com/panniercms/pannier/internal/backup"
	"github.com/panniercms/pannier/internal/brand"
	"github.com/panniercms/pannier/internal/buildinfo"
	"github.com/panniercms/pannier/internal/cli"
	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/schema"
)

// Hooks lists the hooks in the order they run (ADR 0030), so the
// behaviour an application adds to writes can be found without reading
// its code.
func Hooks(e *Env) []Result {
	hooks := e.Store.Hooks()
	if len(hooks) == 0 {
		return []Result{OK("hooks", "none")}
	}
	results := []Result{OK("hooks", "%d, run in this order", len(hooks))}
	for _, h := range hooks {
		on := "every collection"
		switch h.Collection {
		case "":
		case access.Media:
			on = "the media library"
		default:
			on = h.Collection
		}
		ops := "every operation"
		if len(h.Ops) > 0 {
			names := make([]string, len(h.Ops))
			for i, op := range h.Ops {
				names[i] = string(op)
			}
			ops = strings.Join(names, ", ")
		}
		results = append(results, OK("hook", "%s: %s on %s, for %s", h.Name, strings.Join(h.Points, ", "), on, ops))
	}
	return results
}

// WriteRules lists the collections' rules (ADR 0050), which run in
// each write's transaction after the hooks' BeforeWrite, and warns of a
// NoOverlap rule whose range is not indexed.
func WriteRules(e *Env) []Result {
	var results []Result
	rules := 0
	for _, c := range e.Store.Registry().Collections() {
		for _, r := range c.Rules {
			rules++
			o := r.Overlap()
			if o == nil {
				results = append(results, OK("rule", "%s: %s (a check in Go)", c.Name, r.Name()))
				continue
			}
			results = append(results, OK("rule", "%s: %s", c.Name, r.Name()))
			for _, name := range []string{o.Start, o.End} {
				if f := c.Field(name); f != nil && !f.Indexed && !f.Unique {
					results = append(results, Warn("rule", fmt.Sprintf("%s: the rule looks for overlaps by %s, which has no index", c.Name, name),
						"add schema.Indexed to "+name+", then run `"+brand.Slug+":migrate`"))
				}
			}
		}
	}
	if rules == 0 {
		return []Result{OK("collection rules", "none")}
	}
	return append([]Result{OK("collection rules", "%d, run in each write after the BeforeWrite hooks", rules)}, results...)
}

// Trees counts the pages of each tree collection (ADR 0040) and warns
// when its paths are missing, as after writing to its table outside Pannier.
func Trees(e *Env) []Result {
	var trees []*schema.Collection
	for _, c := range e.Store.Registry().Collections() {
		if c.Tree {
			trees = append(trees, c)
		}
	}
	if len(trees) == 0 || e.Reach() != nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(e.Ctx, e.Wait)
	defer cancel()
	var results []Result
	for _, c := range trees {
		name := "tree " + c.Name
		records, err := db.Table(c.Name).Count(ctx)
		if err != nil {
			results = append(results, Warn(name, "could not read "+c.Name+": "+err.Error(), "run "+brand.Slug+":migrate"))
			continue
		}
		paths, err := db.Table(store.PathsTable).WhereEq("collection", c.Name).WhereEq("published", false).Distinct().Select("record_id").Count(ctx)
		if err != nil {
			results = append(results, Warn(name, "could not read the paths: "+err.Error(), "run "+brand.Slug+":migrate"))
			continue
		}
		if records > 0 && paths == 0 {
			results = append(results, Warn(name, fmt.Sprintf("%d pages and no paths", records), "run "+brand.Slug+":paths --rebuild"))
			continue
		}
		results = append(results, OK(name, "%d pages, %d with a path, at most %d levels deep", records, paths, c.Depth()))
	}
	return results
}

// firstFew joins up to five items, saying how many more there are.
func FirstFew(items []string) string {
	if len(items) <= 5 {
		return strings.Join(items, ", ")
	}
	return fmt.Sprintf("%s and %d more", strings.Join(items[:5], ", "), len(items)-5)
}

func Runtime(e *Env) []Result {
	return []Result{OK("version", "%s %s, %s, %s/%s", brand.Name, buildinfo.Version(), runtime.Version(), runtime.GOOS, runtime.GOARCH)}
}

var (
	goDirective = regexp.MustCompile(`(?m)^go\s+(\d+(?:\.\d+){0,2})\s*$`)
	goRelease   = regexp.MustCompile(`go(\d+(?:\.\d+){0,2})`)
)

// Toolchain compares the Go and Node toolchains with what the checkout
// needs. A built binary needs neither, so it says nothing outside a checkout.
func Toolchain(e *Env) []Result {
	mod, err := os.ReadFile(filepath.Join(e.Dir, "go.mod"))
	if err != nil {
		return nil
	}
	var results []Result
	if m := goDirective.FindSubmatch(mod); m != nil {
		need := string(m[1])
		have := goRelease.FindStringSubmatch(runtime.Version())
		switch {
		case have == nil:
			results = append(results, OK("go", "%s (go.mod needs %s or newer)", runtime.Version(), need))
		case buildinfo.Compare(have[1], need) < 0:
			results = append(results, Fail("go", fmt.Sprintf("Go %s is older than the %s that go.mod needs", have[1], need),
				"install Go "+need+" or newer from https://go.dev/dl/, then run the command again"))
		default:
			results = append(results, OK("go", "Go %s (go.mod needs %s or newer)", have[1], need))
		}
	}

	for _, pkg := range []string{"admin/package.json", "../admin/package.json"} {
		data, err := os.ReadFile(filepath.Join(e.Dir, pkg))
		if err != nil {
			continue
		}
		results = append(results, checkNode(e, data))
		break
	}
	return results
}

var nodeRange = regexp.MustCompile(`"node"\s*:\s*"([^"]+)"`)

// checkNode checks the installed Node against the engines.node range of the
// admin. Node is only needed to build the admin, and admin/dist is
// committed, so a missing or old Node is a warning.
func checkNode(e *Env, packageJSON []byte) Result {
	m := nodeRange.FindSubmatch(packageJSON)
	if m == nil {
		return OK("node", "the admin names no Node version")
	}
	need := string(m[1])
	ctx, cancel := context.WithTimeout(e.Ctx, e.Wait)
	defer cancel()
	out, err := exec.CommandContext(ctx, "node", "--version").Output()
	if err != nil {
		return Warn("node", "Node was not found; the admin needs "+need+" to build",
			"install Node "+need+" (https://nodejs.org) if you change the admin; the built admin in admin/dist works without it")
	}
	have := strings.TrimPrefix(strings.TrimSpace(string(out)), "v")
	if !satisfies(have, need) {
		return Warn("node", fmt.Sprintf("Node %s does not match the %s the admin needs", have, need),
			"install a Node version that matches "+need+" before running `npm ci` or `npm run build` in admin/")
	}
	return OK("node", "Node %s (the admin needs %s)", have, need)
}

// satisfies reports whether version meets an npm range made of alternatives
// joined by || with ^x.y.z, >=x.y.z or exact terms, which is all the
// engines field here uses.
func satisfies(version, rng string) bool {
	for _, alt := range strings.Split(rng, "||") {
		alt = strings.TrimSpace(alt)
		switch {
		case strings.HasPrefix(alt, ">="):
			if buildinfo.Compare(version, strings.TrimSpace(alt[2:])) >= 0 {
				return true
			}
		case strings.HasPrefix(alt, "^"):
			base := strings.TrimSpace(alt[1:])
			major, _, _ := strings.Cut(base, ".")
			vmajor, _, _ := strings.Cut(version, ".")
			if major == vmajor && buildinfo.Compare(version, base) >= 0 {
				return true
			}
		default:
			if buildinfo.Compare(version, alt) == 0 {
				return true
			}
		}
	}
	return false
}

func Configuration(e *Env) []Result {
	var results []Result
	if dsn := e.Config.Database.URL; dsn == "" {
		results = append(results, Fail("database config", "no database is configured",
			"set DATABASE_URL in .env, such as sqlite:storage/pannier.sqlite or postgres://user:password@127.0.0.1:5432/pannier"))
	} else if e.Page {
		driver, _, _ := strings.Cut(describeDatabase(dsn), ",")
		results = append(results, OK("database config", "%s", driver))
	} else {
		results = append(results, OK("database config", "%s", describeDatabase(dsn)))
	}

	switch appURL := e.Config.App.URL; {
	case appURL == "" && e.Config.App.Env == config.Production:
		results = append(results, Warn("app url", "APP_URL is not set", "set APP_URL to the public address, such as https://cms.example.com"))
	case appURL == "":
		results = append(results, OK("app url", "APP_URL is not set"))
	case e.Config.App.Env == config.Production && strings.HasPrefix(appURL, "http://"):
		results = append(results, Warn("app url", appURL+" is not https", "serve production over https and set APP_URL to the https address"))
	default:
		results = append(results, OK("app url", "%s", appURL))
	}

	results = append(results, OK("environment", "%s, debug %s", e.Config.App.Env, map[bool]string{true: "on", false: "off"}[e.Config.App.Debug]))
	results = append(results, OK("storage directory", "%s", e.Config.App.StoragePath()))
	return results
}

// describeDatabase names the driver and where the database is, without the
// password.
func describeDatabase(dsn string) string {
	scheme, rest, found := strings.Cut(dsn, ":")
	if !found {
		return "an unreadable DATABASE_URL"
	}
	switch scheme {
	case "sqlite":
		return "SQLite, " + strings.TrimPrefix(rest, "//")
	case "postgres", "postgresql":
		if u, err := url.Parse(dsn); err == nil {
			return "PostgreSQL, " + u.Redacted()
		}
	}
	return scheme
}

// sqlitePath returns the database file of a sqlite: URL as the driver opens
// it, or "" for an in-memory database.
func sqlitePath(e *Env) string { return backup.SQLiteFile(e.Config) }

func Database(e *Env) []Result {
	if e.Config.Database.URL == "" {
		return nil // Configuration already failed
	}
	if err := e.Reach(); err != nil {
		fix := "check that DATABASE_URL is right and the database server is running"
		if e.DB != nil && e.DB.Dialect() == db.SQLite {
			fix = "check that the directory of the database file exists and that you may write to it"
		} else if e.DB != nil && e.DB.Dialect() == db.Postgres {
			fix = "start PostgreSQL (`docker compose up -d db` in the repository), or correct the host, port, user, password and database name in DATABASE_URL"
		}
		return []Result{Fail("database", "cannot reach the database: "+err.Error(), fix)}
	}
	results := []Result{OK("database", "reachable")}
	switch e.DB.Dialect() {
	case db.SQLite:
		results = append(results, checkSQLite(e)...)
	case db.Postgres:
		results = append(results, checkPostgres(e)...)
	}
	return results
}

func checkSQLite(e *Env) []Result {
	var results []Result
	ctx, cancel := context.WithTimeout(e.Ctx, e.Wait)
	defer cancel()

	// The driver starts transactions with a write lock, so beginning one
	// shows whether the file is writable and nobody else holds the lock.
	tx, err := e.DB.Pool().BeginTx(ctx, nil)
	switch {
	case err == nil:
		_ = tx.Rollback()
		results = append(results, OK("sqlite file", "writable and not locked"))
	case ctx.Err() != nil || strings.Contains(strings.ToLower(err.Error()), "locked") || strings.Contains(strings.ToLower(err.Error()), "busy"):
		results = append(results, Fail("sqlite file", "the database is locked by another process", fmt.Sprintf(
			"stop the process that holds %s open (find it with `lsof %s`), or wait for it to finish, then run again", sqliteFile(e), sqliteFile(e))))
	default:
		results = append(results, Fail("sqlite file", "cannot write to the database: "+err.Error(),
			"make the file and its directory writable by the user that runs Pannier (for example `chmod u+w "+sqliteFile(e)+"`)"))
	}

	var mode string
	if err := e.DB.Pool().QueryRowContext(ctx, "PRAGMA journal_mode").Scan(&mode); err == nil {
		switch {
		case sqlitePath(e) == "":
			results = append(results, OK("sqlite journal", "in-memory database"))
		case strings.EqualFold(mode, "wal"):
			results = append(results, OK("sqlite journal", "WAL mode"))
		default:
			results = append(results, Warn("sqlite journal", "journal mode is "+mode+", not WAL: readers block the writer",
				"keep the database file on a local disk (WAL does not work on network file systems); then the next start switches it to WAL"))
		}
	}
	var fk int
	if err := e.DB.Pool().QueryRowContext(ctx, "PRAGMA foreign_keys").Scan(&fk); err == nil {
		if fk == 1 {
			results = append(results, OK("sqlite foreign keys", "on"))
		} else {
			results = append(results, Fail("sqlite foreign keys", "foreign keys are off, so deleting a record can leave broken links",
				"open the database through Pannier's own driver (sqlite: URL in DATABASE_URL) rather than a plain SQLite connection"))
		}
	}
	return results
}

func sqliteFile(e *Env) string {
	if p := sqlitePath(e); p != "" {
		return p
	}
	return "the database file"
}

func checkPostgres(e *Env) []Result {
	ctx, cancel := context.WithTimeout(e.Ctx, e.Wait)
	defer cancel()
	var version string
	if err := e.DB.Pool().QueryRowContext(ctx, "SHOW server_version").Scan(&version); err != nil {
		return []Result{Warn("postgres version", "could not read the server version: "+err.Error(), "check that the database user may run `SHOW server_version`")}
	}
	major, _, _ := strings.Cut(strings.Fields(version)[0], ".")
	if n, err := strconv.Atoi(major); err == nil && n < 14 {
		return []Result{Warn("postgres version", "PostgreSQL "+version+" is no longer supported by the PostgreSQL project",
			"upgrade to PostgreSQL 14 or newer; Pannier's tests run on 18")}
	}
	return []Result{OK("postgres version", "PostgreSQL %s", version)}
}

// Migrations reports what is pending and applies nothing.
func Migrations(e *Env) []Result {
	if e.Reach() != nil {
		return nil // the database check already failed
	}
	var results []Result
	statuses, err := (db.Migrator{DB: e.DB, Migrations: e.Migrations}).Status(e.Ctx)
	if err != nil {
		return []Result{Warn("migrations", "could not read the migration state: "+err.Error(), "run `"+brand.Slug+":migrate --dry-run`")}
	}
	pending := 0
	for _, st := range statuses {
		if st.Registered && st.Batch == 0 {
			pending++
		}
	}
	if pending > 0 {
		results = append(results, Fail("migrations", fmt.Sprintf("%d of %s's own migrations %s not run, so the site answers 503", pending, brand.Name, cli.Plural(pending, "has", "have")),
			"run `migrate`, then `"+brand.Slug+":migrate`"))
	} else {
		results = append(results, OK("migrations", "%s's own tables are up to date", brand.Name))
	}

	plan, err := store.PlanMigration(e.Ctx, e.Store.Registry())
	switch {
	case err != nil && pending > 0:
		// The plan reads tables that the pending migrations create.
	case err != nil:
		results = append(results, Warn("schema plan", "could not compare the collections with the tables: "+err.Error(), "run `"+brand.Slug+":migrate --dry-run`"))
	case plan.Empty():
		results = append(results, OK("schema plan", "collection tables match the models"))
	default:
		msg := fmt.Sprintf("%s would change the collection tables", cli.Counted(len(plan.Steps), "step", "steps"))
		if plan.Destructive() {
			msg += ", some of them delete data"
		}
		results = append(results, Warn("schema plan", msg, "run `"+brand.Slug+":migrate --dry-run` to read the plan, then `"+brand.Slug+":migrate` to apply it"))
	}
	return results
}

// Backups checks what pannier:backup and pannier:restore need beyond
// the database: on PostgreSQL, pg_dump and pg_restore at least as new as the
// server. SQLite needs nothing more, so it says nothing.
func Backups(e *Env) []Result {
	if e.Reach() != nil || e.DB.Dialect() != db.Postgres {
		return nil
	}
	ctx, cancel := context.WithTimeout(e.Ctx, e.Wait)
	defer cancel()
	server, err := backup.ServerMajor(ctx, e.DB)
	if err != nil {
		return nil // the postgres version check already warned
	}
	var results []Result
	// pg_dump also takes restore's safety dump.
	for _, tool := range [][2]string{{"pg_dump", "`" + brand.Slug + ":backup` and `" + brand.Slug + ":restore`"}, {"pg_restore", "`" + brand.Slug + ":restore`"}} {
		tool, needs := tool[0], tool[1]
		major, err := backup.CheckTool(ctx, tool, server)
		var missing *backup.ToolError
		switch {
		case errors.As(err, &missing):
			results = append(results, Warn(tool, missing.Problem+", so "+needs+" cannot run", missing.Fix))
		case err != nil:
			results = append(results, Warn(tool, "could not check "+tool+": "+err.Error(), "run `"+tool+" --version`"))
		default:
			results = append(results, OK(tool, "version %d, for the PostgreSQL %d server", major, server))
		}
	}
	return results
}

func Directories(e *Env) []Result {
	results := []Result{checkDir("storage", e.Config.App.StoragePath(), "", e.Config.Database.URL == "" || sqlitePath(e) != "")}
	if p := sqlitePath(e); p != "" {
		results = append(results, checkDir("sqlite directory", filepath.Dir(p), "", true))
	}
	disk := e.MediaDisk
	switch d := e.Config.Filesystems.Disks[disk].(type) {
	case config.LocalDisk:
		root := d.Root
		if !filepath.IsAbs(root) {
			root = filepath.Join(e.Config.App.BasePath, root)
		}
		results = append(results, checkDir("media directory", root, fmt.Sprintf("it is created when the %q disk first stores a file", disk), false))
	case nil:
		results = append(results, Fail("media directory", fmt.Sprintf("the media disk %q is not configured", disk),
			"configure a disk with that name in your application's configuration, or set MediaDisk in pannier.Config to a disk that exists"))
	default:
		results = append(results, OK("media directory", "the %q disk is not local, so it is not checked", disk))
	}
	return results
}

// checkDir checks that dir exists and accepts a new file, using a temporary
// file that it removes. It creates no directory. A missing directory fails
// when required, otherwise it only warns; note says why that is harmless.
func checkDir(name, dir, note string, required bool) Result {
	info, err := os.Stat(dir)
	switch {
	case errors.Is(err, os.ErrNotExist):
		if required {
			return Fail(name, dir+" does not exist", "create it: `mkdir -p "+dir+"`")
		}
		fix := "create it: `mkdir -p " + dir + "`"
		if note != "" {
			fix += " (or leave it: " + note + ")"
		}
		return Warn(name, dir+" does not exist", fix)
	case err != nil:
		return Fail(name, "cannot read "+dir+": "+err.Error(), "fix the permissions of "+dir)
	case !info.IsDir():
		return Fail(name, dir+" is a file, not a directory", "move the file away and create the directory")
	}
	f, err := os.CreateTemp(dir, ".pannier-doctor-*")
	if err != nil {
		return Fail(name, dir+" is not writable: "+err.Error(), "give the user that runs Pannier write access: `chown -R $(whoami) "+dir+"` or `chmod u+w "+dir+"`")
	}
	_ = f.Close()
	_ = os.Remove(f.Name())
	return OK(name, "%s is writable", dir)
}

func Port(e *Env) []Result {
	host := e.Config.Server.Host
	addr := net.JoinHostPort(host, strconv.Itoa(e.Config.Server.Port))
	l, err := net.Listen("tcp", addr)
	if err == nil {
		_ = l.Close()
		return []Result{OK("port", "%s is free", addr)}
	}
	dialHost := host
	if ip := net.ParseIP(host); host == "" || (ip != nil && ip.IsUnspecified()) {
		dialHost = "127.0.0.1"
	}
	conn, dialErr := net.DialTimeout("tcp", net.JoinHostPort(dialHost, strconv.Itoa(e.Config.Server.Port)), e.Wait)
	if dialErr == nil {
		_ = conn.Close()
		return []Result{Warn("port", "a server already listens on "+addr+" (perhaps this application)",
			"if that is not the server you expect, stop it, or set SERVER_PORT in .env to another port")}
	}
	return []Result{Fail("port", "cannot listen on "+addr+": "+err.Error(),
		"set SERVER_PORT in .env to a free port above 1024, or free the port (`lsof -i :"+strconv.Itoa(e.Config.Server.Port)+"`)")}
}

// PortFree returns an error that says what to change when the server cannot
// listen on its port. The starters' make dev asks before it sets anything up,
// so a port in use is not found out after the admin's password scrolled by.
func PortFree(cfg *config.Config) error {
	free := func(port int) bool {
		l, err := net.Listen("tcp", net.JoinHostPort(cfg.Server.Host, strconv.Itoa(port)))
		if err != nil {
			return false
		}
		_ = l.Close()
		return true
	}
	port := cfg.Server.Port
	if free(port) {
		return nil
	}
	for other := port + 1; other <= port+20 && other <= 65535; other++ {
		if free(other) {
			return fmt.Errorf("port %d is in use, perhaps by this site already running: stop what uses it, or set SERVER_PORT=%d and APP_URL=http://localhost:%d in .env", port, other, other)
		}
	}
	return fmt.Errorf("port %d is in use, perhaps by this site already running: stop what uses it, or set SERVER_PORT in .env to a free port, and APP_URL to match", port)
}

// Production runs the checks that only matter when the application
// runs in production.
func Production(e *Env) []Result {
	if e.Config.App.Env != config.Production {
		return []Result{OK("production", "skipped: APP_ENV is %q, not production", e.Config.App.Env)}
	}
	var results []Result
	if e.Config.App.Key == "" {
		results = append(results, Fail("app key", "APP_KEY is not set, so sessions and encrypted values are not protected",
			"generate one with `key:generate --show` and set it as APP_KEY in the environment, or point PANNIER_KEY_FILE at a file on a persistent volume"))
	} else {
		results = append(results, OK("app key", "set"))
	}
	if e.Config.App.Debug {
		results = append(results, Fail("debug", "APP_DEBUG is on, so error pages show internals", "set APP_DEBUG=false"))
	} else {
		results = append(results, OK("debug", "off"))
	}
	if e.Reach() != nil {
		return results
	}
	n, err := accounts.CountUsers(e.Ctx)
	switch {
	case err != nil:
		results = append(results, Warn("admin setup", "could not count users: "+err.Error(), "run `"+brand.Slug+":migrate`, then run this command again"))
	case n == 0:
		results = append(results, Warn("admin setup", "no admin account exists yet",
			"open "+strings.TrimRight(e.Config.App.URL, "/")+e.AdminPath+" : the server prints a one-time setup link (valid 30 minutes) to its output; or run `"+brand.Slug+":user you@example.com`"))
	default:
		results = append(results, OK("admin setup", "%s", cli.Counted(n, "user", "users")))
	}
	return results
}

// DemoContent says how many records on the site a seed made, and
// warns about them in production (ADR 0037): demo content left on a live
// site by mistake.
func DemoContent(e *Env) []Result {
	if e.Reach() != nil {
		return nil
	}
	if e.SeedPublished == nil {
		return nil
	}
	counts, err := e.SeedPublished(e.Ctx)
	if err != nil {
		return []Result{Warn("demo content", "could not count the seeds' records: "+err.Error(), "run `"+brand.Slug+":migrate`, then run this command again")}
	}
	var results []Result
	for _, seed := range slices.Sorted(maps.Keys(counts)) {
		n := counts[seed]
		switch {
		case n == 0:
			continue
		case e.Config.App.Env == config.Production:
			results = append(results, Warn("demo content", fmt.Sprintf("%s demo content from the %s seed", cli.Counted(n, "published record is", "published records are"), seed),
				"replace or delete them, or run `"+brand.Slug+":seed "+seed+" --forget` to keep them as your own"))
		default:
			results = append(results, OK("demo content", "%s from the %s seed", cli.Counted(n, "published record", "published records"), seed))
		}
	}
	if len(results) == 0 {
		return []Result{OK("demo content", "none")}
	}
	return results
}

// Rules repeats pannier:migrate --dry-run's count of records holding
// values their rules hide (ADR 0041): left from before a rule was added,
// cleared when each record is next saved.
func Rules(e *Env) []Result {
	if e.Reach() != nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(e.Ctx, 4*e.Wait)
	defer cancel()
	counts, err := e.Store.HiddenValueCounts(ctx)
	if err != nil {
		return []Result{Warn("rules", "could not count the values rules hide: "+err.Error(), "run `"+brand.Slug+":migrate`, then run this command again")}
	}
	if len(counts) == 0 {
		return []Result{OK("rules", "no record holds a value its rules hide")}
	}
	var results []Result
	for _, line := range cli.HiddenValueLines(counts) {
		results = append(results, Warn("rules", line, "nothing to do unless front ends read those fields: saving each record clears them, and a version keeps each old value"))
	}
	return results
}

// Audit warns when every recent request in the audit log came from the
// same private address (ADR 0031): that is usually a reverse proxy Laravel
// Go does not trust, so the log records the proxy instead of each client.
func Audit(e *Env) []Result {
	if e.Reach() != nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(e.Ctx, e.Wait)
	defer cancel()
	ips, err := audit.RecentIPs(ctx, 50)
	if err != nil || len(ips) < 10 {
		return nil
	}
	first := ips[0]
	for _, ip := range ips[1:] {
		if ip != first {
			return []Result{OK("client addresses", "the last %d requests came from more than one address", len(ips))}
		}
	}
	addr, err := netip.ParseAddr(first)
	if err != nil || (!addr.IsPrivate() && !addr.IsLoopback()) {
		return []Result{OK("client addresses", "the last %d requests came from %s", len(ips), first)}
	}
	return []Result{Warn("client addresses",
		fmt.Sprintf("the last %d requests in the audit log all came from %s, a private address: probably a proxy Laravel Go does not trust, so the log records the proxy instead of each client", len(ips), first),
		"list the proxy in laravel.Options.Middleware's Proxies (such as 10.0.0.0/8), so the client's address is read from X-Forwarded-For")}
}

// AdminLanguages checks AdminLanguage and AdminLanguages against the
// admin's language registry (ADR 0036): a tag Pannier does not have is
// ignored at run time, so a typo would leave the admin in another
// language without a word.
func AdminLanguages(e *Env) []Result {
	registry := AdminRegistry()
	langs := adminui.NewLanguages(registry, e.AdminLanguage, e.AdminLanguages, nil)
	tags := make([]string, 0, len(registry))
	for _, l := range registry {
		tags = append(tags, l.Tag)
	}
	if len(registry) == 1 && admin.Built() {
		return []Result{Warn("admin languages", "the admin was built without its language list (locales/index.json), so it offers English only",
			"build the admin again with `make admin`")}
	}
	var results []Result
	if unknown := langs.Unknown(e.AdminLanguages...); len(unknown) > 0 {
		results = append(results, Fail("admin languages", fmt.Sprintf("AdminLanguages lists %s, which %s does not have", strings.Join(unknown, ", "), brand.Name),
			"use tags from the admin's registry: "+strings.Join(tags, ", ")))
	}
	switch {
	case e.AdminLanguage == "":
	case len(langs.Unknown(e.AdminLanguage)) > 0:
		results = append(results, Fail("admin language", fmt.Sprintf("AdminLanguage is %q, which %s does not have, so the default is English", e.AdminLanguage, brand.Name),
			"use a tag from the admin's registry: "+strings.Join(tags, ", ")))
	default:
		if _, offered := langs.Find(e.AdminLanguage); !offered {
			results = append(results, Fail("admin language", fmt.Sprintf("AdminLanguage is %q, which AdminLanguages leaves out, so the default is English", e.AdminLanguage),
				"add "+e.AdminLanguage+" to AdminLanguages, or leave AdminLanguages empty to offer every language"))
		}
	}
	if len(results) > 0 {
		return results
	}
	offered := make([]string, 0, len(langs.Available()))
	for _, l := range langs.Available() {
		offered = append(offered, l.Tag)
	}
	def := "English"
	if e.AdminLanguage != "" {
		def = adminui.Canonical(e.AdminLanguage)
	}
	return []Result{OK("admin languages", "%s offered, %s by default after the browser's", strings.Join(offered, ", "), def)}
}

// Translations reports the coverage of each file of
// AdminTranslations (ADR 0036, section 4a), and keys that no longer match
// a label: a field renamed or removed leaves its translation behind, and
// the label shows in English.
func Translations(e *Env) []Result {
	files := e.Translations.Files()
	if len(files) == 0 {
		return []Result{OK("label translations", "none: labels are shown as written (AdminTranslations)")}
	}
	collections := e.Store.Registry().Collections()
	langs := adminui.NewLanguages(AdminRegistry(), e.AdminLanguage, e.AdminLanguages, nil)
	var results []Result
	for _, c := range e.Translations.Check(collections, e.AppLabels...) {
		tag := c.File.Tag
		name := "labels " + tag
		if _, offered := langs.Find(tag); !offered && tag != adminui.English.Tag {
			if len(langs.Unknown(tag)) > 0 {
				results = append(results, Warn(name, fmt.Sprintf("%s is for %s, which the admin does not have, so nobody sees it", c.File.Path, tag),
					"rename it after one of the admin's languages, or remove it"))
			} else {
				results = append(results, Warn(name, fmt.Sprintf("%s is for %s, which AdminLanguages leaves out, so nobody sees it", c.File.Path, tag),
					"add "+tag+" to AdminLanguages, or remove the file"))
			}
			continue
		}
		if len(c.Stale) > 0 {
			results = append(results, Warn(name, fmt.Sprintf("%s has %d %s that no label has any more: %s", c.File.Path, len(c.Stale), cli.Plural(len(c.Stale), "key", "keys"), sample(c.Stale)),
				"a field or collection was renamed or removed: move the text to its new key, or delete the line; `pannier:translations --lang "+tag+"` lists what is missing"))
		}
		if c.Translated < c.Total {
			results = append(results, Warn(name, fmt.Sprintf("%s translates %d of %d labels; the other %d show as written: %s", c.File.Path, c.Translated, c.Total, len(c.Missing), sample(c.Missing)),
				"run `pannier:translations --lang "+tag+"` to add the missing keys with their English, then translate them"))
			continue
		}
		if len(c.Stale) == 0 {
			results = append(results, OK(name, "%s translates all %d labels", c.File.Path, c.Total))
		}
	}
	return results
}

// sample names up to five keys.
func sample(keys []string) string {
	if len(keys) <= 5 {
		return strings.Join(keys, ", ")
	}
	return strings.Join(keys[:5], ", ") + fmt.Sprintf(" and %d more", len(keys)-5)
}

// AdminRegistry is the admin's language registry, from the embedded build;
// tests replace it.
var AdminRegistry = func() []adminui.Language { return adminui.LanguageRegistry(admin.Assets()) }

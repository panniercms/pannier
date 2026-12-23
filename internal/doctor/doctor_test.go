package doctor

import (
	"bytes"
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"go.laravel.com/config"
	"go.laravel.com/console"
	"go.laravel.com/db"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/admin"
	"github.com/panniercms/pannier/internal/accounts"
	"github.com/panniercms/pannier/internal/adminui"
	"github.com/panniercms/pannier/internal/buildinfo"
	"github.com/panniercms/pannier/internal/labels"
	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/internal/testdb"
	"github.com/panniercms/pannier/internal/version"
	"github.com/panniercms/pannier/schema"
)

// testEnv returns an environment over a fresh test database (SQLite, or
// PostgreSQL when PANNIER_TEST_DATABASE_URL is set) with the versions and
// accounts tables created and one collection that has no table yet.
func testEnv(t *testing.T) *Env {
	t.Helper()
	migrations := append([]db.Migration{version.Migration, version.CauseMigration}, accounts.Migrations...)
	ctx := testdb.Open(t, migrations...)
	reg, err := schema.NewRegistry(&schema.Collection{
		Name: "notes", Singular: "Note", Fields: []*schema.Field{schema.Text("title", schema.Required)},
	})
	if err != nil {
		t.Fatal(err)
	}
	url := os.Getenv("PANNIER_TEST_DATABASE_URL")
	if url == "" {
		url = "sqlite::memory:"
	}
	cfg := &config.Config{}
	cfg.Database.URL = url
	cfg.App.BasePath = t.TempDir()
	return &Env{
		Ctx: ctx, Config: cfg, Wait: 5 * time.Second, Dir: t.TempDir(),
		Store: store.New(reg), Migrations: migrations, MediaDisk: "public",
		DB: db.From(ctx),
	}
}

func find(results []Result, name string) *Result {
	for i := range results {
		if results[i].Name == name {
			return &results[i]
		}
	}
	return nil
}

func TestDoctorReportsAReachableDatabase(t *testing.T) {
	e := testEnv(t)
	results := Database(e)
	if r := find(results, "database"); r == nil || r.Status != StatusOK {
		t.Fatalf("database = %+v, want ok", r)
	}
	for _, r := range results {
		if r.Status == StatusFail {
			t.Errorf("unexpected failure: %+v", r)
		}
	}
}

func TestDoctorChecksTheBackupTools(t *testing.T) {
	e := testEnv(t)
	if e.DB.Dialect() != db.Postgres {
		if results := Backups(e); len(results) != 0 {
			t.Errorf("SQLite needs no backup tools, got %+v", results)
		}
		return
	}
	t.Setenv("PATH", t.TempDir())
	results := Backups(e)
	for _, tool := range []string{"pg_dump", "pg_restore"} {
		if r := find(results, tool); r == nil || r.Status != StatusWarn || r.Fix == "" {
			t.Errorf("%s = %+v, want a warning with a fix", tool, r)
		}
	}
}

func TestDoctorDetectsAPendingPlanAndAppliesNothing(t *testing.T) {
	e := testEnv(t)
	results := Migrations(e)
	if r := find(results, "migrations"); r == nil || r.Status != StatusOK {
		t.Errorf("migrations = %+v, want ok: the test database has Pannier's tables", r)
	}
	r := find(results, "schema plan")
	if r == nil || r.Status != StatusWarn || r.Fix == "" {
		t.Fatalf("schema plan = %+v, want a warning with a fix", r)
	}
	// Running the check changed nothing, so it still finds the same plan.
	if again := find(Migrations(e), "schema plan"); again == nil || again.Message != r.Message {
		t.Errorf("second run = %+v, want %q", again, r.Message)
	}

	plan, err := store.PlanMigration(e.Ctx, e.Store.Registry())
	if err != nil {
		t.Fatal(err)
	}
	if err := plan.Apply(e.Ctx, false); err != nil {
		t.Fatal(err)
	}
	if r := find(Migrations(e), "schema plan"); r == nil || r.Status != StatusOK {
		t.Errorf("after applying the plan, schema plan = %+v, want ok", r)
	}
}

func TestDoctorChecksDirectories(t *testing.T) {
	dir := t.TempDir()
	if r := checkDir("storage", dir, "", true); r.Status != StatusOK {
		t.Errorf("writable directory = %+v", r)
	}
	if left, _ := filepath.Glob(filepath.Join(dir, ".pannier-doctor-*")); len(left) != 0 {
		t.Errorf("the check left %v behind", left)
	}

	missing := filepath.Join(dir, "nope")
	if r := checkDir("storage", missing, "", true); r.Status != StatusFail || r.Fix == "" {
		t.Errorf("required but missing = %+v, want fail with a fix", r)
	}
	if r := checkDir("media", missing, "it is created later", false); r.Status != StatusWarn {
		t.Errorf("optional and missing = %+v, want warn", r)
	}
	if _, err := os.Stat(missing); err == nil {
		t.Error("the check created the directory")
	}

	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("directory permissions do not stop this user")
	}
	locked := filepath.Join(dir, "locked")
	if err := os.Mkdir(locked, 0o555); err != nil {
		t.Fatal(err)
	}
	if r := checkDir("storage", locked, "", true); r.Status != StatusFail || r.Fix == "" {
		t.Errorf("unwritable directory = %+v, want fail with a fix", r)
	}
}

func TestDoctorChecksThePort(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := l.Addr().(*net.TCPAddr).Port
	e := &Env{Config: &config.Config{}, Wait: time.Second}
	e.Config.Server = config.Server{Host: "127.0.0.1", Port: port}

	r := Port(e)
	if len(r) != 1 || r[0].Status != StatusWarn || r[0].Fix == "" {
		t.Errorf("busy port = %+v, want a warning with a fix", r)
	}
	_ = l.Close()
	if r := Port(e); len(r) != 1 || r[0].Status != StatusOK {
		t.Errorf("free port %s = %+v, want ok", strconv.Itoa(port), r)
	}
}

func TestDoctorProductionChecks(t *testing.T) {
	e := testEnv(t)
	e.Config.App.Env = config.Local
	if r := Production(e); len(r) != 1 || r[0].Status != StatusOK {
		t.Errorf("local = %+v, want one skipped ok", r)
	}

	e.Config.App.Env = config.Production
	e.Config.App.Debug = true
	results := Production(e)
	for _, name := range []string{"app key", "debug"} {
		if r := find(results, name); r == nil || r.Status != StatusFail || r.Fix == "" {
			t.Errorf("%s = %+v, want fail with a fix", name, r)
		}
	}
	if r := find(results, "admin setup"); r == nil || r.Status != StatusWarn {
		t.Errorf("admin setup = %+v, want a warning: no user exists", r)
	}

	e.Config.App.Key, e.Config.App.Debug = "base64:key", false
	for _, r := range Production(e) {
		if r.Name != "admin setup" && r.Status != StatusOK {
			t.Errorf("%+v, want ok", r)
		}
	}
}

func TestDoctorVersionRanges(t *testing.T) {
	const engines = "^22.18.0 || ^24.11.0 || >=26.0.0"
	for version, want := range map[string]bool{
		"22.18.0": true, "22.19.1": true, "22.17.9": false, "23.0.0": false,
		"24.11.0": true, "24.10.9": false, "25.1.0": false, "26.0.0": true, "27.1.0": true,
	} {
		if got := satisfies(version, engines); got != want {
			t.Errorf("satisfies(%s) = %v, want %v", version, got, want)
		}
	}
	if buildinfo.Compare("1.27.4", "1.27") <= 0 || buildinfo.Compare("1.27", "1.27.0") != 0 || buildinfo.Compare("1.9", "1.27") >= 0 {
		t.Error("compareVersions orders versions wrongly")
	}
}

func TestDoctorReportExitsNonZeroOnFailure(t *testing.T) {
	results := []Result{OK("a", "fine"), Fail("b", "broken", "mend it")}
	for _, asJSON := range []bool{false, true} {
		var out bytes.Buffer
		err := Report(console.New(nil, &out, &out), results, asJSON)
		var exit *console.ExitError
		if !errors.As(err, &exit) || exit.Code != 1 {
			t.Errorf("json=%v: err = %v, want exit status 1", asJSON, err)
		}
		if asJSON {
			var decoded struct {
				OK     bool     `json:"ok"`
				Checks []Result `json:"checks"`
			}
			if err := json.Unmarshal(out.Bytes(), &decoded); err != nil || decoded.OK || len(decoded.Checks) != 2 || decoded.Checks[1].Fix != "mend it" {
				t.Errorf("json output = %s (%v)", out.String(), err)
			}
		} else if !bytes.Contains(out.Bytes(), []byte("fix: mend it")) {
			t.Errorf("output lacks the fix:\n%s", out.String())
		}
	}
	var out bytes.Buffer
	if err := Report(console.New(nil, &out, &out), results[:1], false); err != nil {
		t.Errorf("all ok: err = %v", err)
	}
}

func TestDoctorChecksAdminLanguages(t *testing.T) {
	e := testEnv(t)
	check := func(def string, offered ...string) []Result {
		e.AdminLanguage, e.AdminLanguages = def, offered
		return AdminLanguages(e)
	}
	if r := check(""); len(r) != 1 || r[0].Status != StatusOK || !strings.Contains(r[0].Message, "en, de, fr") || !strings.Contains(r[0].Message, "English by default") {
		t.Errorf("every language = %+v, want ok listing them", r)
	}
	if r := check("el", "el", "pt-pt"); len(r) != 1 || r[0].Status != StatusOK || !strings.Contains(r[0].Message, "en, el, pt-PT offered, el by default") {
		t.Errorf("el and pt-PT = %+v, want ok", r)
	}
	// The old Portuguese tag, and a typo, are reported with the tags to use.
	r := check("", "el", "pt", "gr")
	if f := find(r, "admin languages"); f == nil || f.Status != StatusFail || !strings.Contains(f.Message, "pt, gr") || !strings.Contains(f.Fix, "pt-PT") {
		t.Errorf("unknown tags = %+v, want a failure naming them", r)
	}
	if f := find(check("gr"), "admin language"); f == nil || f.Status != StatusFail {
		t.Errorf("unknown default = %+v, want a failure", f)
	}
	// A default the site does not offer is never used.
	if f := find(check("de", "el"), "admin language"); f == nil || f.Status != StatusFail || !strings.Contains(f.Fix, "add de to AdminLanguages") {
		t.Errorf("default left out = %+v, want a failure", f)
	}
	// A build without the list offers English only.
	AdminRegistry = func() []adminui.Language { return []adminui.Language{adminui.English} }
	t.Cleanup(func() { AdminRegistry = func() []adminui.Language { return adminui.LanguageRegistry(admin.Assets()) } })
	if f := find(check(""), "admin languages"); f == nil || f.Status != StatusWarn {
		t.Errorf("no registry = %+v, want a warning", f)
	}
}

// pannier:doctor reports each translation file's coverage and the keys no
// label has any more (ADR 0036, section 4a).
func TestDoctorChecksTranslations(t *testing.T) {
	e := testEnv(t)
	check := func(files fstest.MapFS) []Result {
		translations, err := labels.Load(files)
		if err != nil {
			t.Fatal(err)
		}
		e.Translations = translations
		return Translations(e)
	}
	if r := check(nil); len(r) != 1 || r[0].Status != StatusOK || !strings.Contains(r[0].Message, "none") {
		t.Errorf("no files = %+v, want ok", r)
	}
	full := `{"notes": "Σημειώσεις", "notes.singular": "Σημείωση", "notes.title": "Τίτλος"}`
	if r := check(fstest.MapFS{"lang/el.json": {Data: []byte(full)}}); len(r) != 1 || r[0].Status != StatusOK || !strings.Contains(r[0].Message, "all 3 labels") {
		t.Errorf("complete = %+v, want ok", r)
	}
	r := check(fstest.MapFS{"lang/el.json": {Data: []byte(`{"notes": "Σημειώσεις", "notes.subtitle": "Υπότιτλος"}`)}})
	if len(r) != 2 || r[0].Status != StatusWarn || !strings.Contains(r[0].Message, "notes.subtitle") ||
		r[1].Status != StatusWarn || !strings.Contains(r[1].Message, "1 of 3 labels") || !strings.Contains(r[1].Fix, "pannier:translations --lang el") {
		t.Errorf("stale and missing = %+v, want two warnings", r)
	}
	// A file for a language the admin does not offer is never seen.
	e.AdminLanguages = []string{"de"}
	if r := check(fstest.MapFS{"el.json": {Data: []byte(full)}}); len(r) != 1 || r[0].Status != StatusWarn || !strings.Contains(r[0].Message, "AdminLanguages leaves out") {
		t.Errorf("not offered = %+v, want a warning", r)
	}
	if r := check(fstest.MapFS{"sv.json": {Data: []byte(full)}}); len(r) != 1 || r[0].Status != StatusWarn || !strings.Contains(r[0].Message, "does not have") {
		t.Errorf("unknown language = %+v, want a warning", r)
	}
}

func TestDoctorChecksPermissions(t *testing.T) {
	e := testEnv(t)
	plan, err := store.PlanMigration(e.Ctx, e.Store.Registry())
	if err != nil {
		t.Fatal(err)
	}
	if err := plan.Apply(e.Ctx, false); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Store.Create(e.Ctx, access.SystemPrincipal("Seed"), "notes", map[string]any{"title": "Nobody's"}); err != nil {
		t.Fatal(err)
	}
	policy := access.NewPolicy(append(access.DefaultRoles(), access.RoleDef{
		Name: "writer", Label: "Writer",
		Permissions: map[string][]access.Action{"notes": {access.Own(access.Read), access.Create}},
		Fields:      map[string]access.FieldRules{"notes": {"summary": access.FieldReadOnly}, "gone": {"title": access.FieldHidden}},
	})...)
	var lines []string
	for _, r := range append(fieldRuleResults(e.Store, policy), ownerlessResults(e.Ctx, e.Store, policy)...) {
		lines = append(lines, r.Status+" "+r.Name+": "+r.Message)
	}
	want := `warn role Writer: Field rules name "gone", which is not a collection.|` +
		`warn role Writer: Notes have no field "summary".|` +
		`warn owners of notes: 1 notes have no owner, so Writer, which reach their own records only, cannot reach them`
	if got := strings.Join(lines, "|"); got != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
}

func TestPortFree(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := l.Addr().(*net.TCPAddr).Port
	cfg := &config.Config{}
	cfg.Server.Host, cfg.Server.Port = "127.0.0.1", port
	err = PortFree(cfg)
	if err == nil || !strings.Contains(err.Error(), "port "+strconv.Itoa(port)+" is in use") || !strings.Contains(err.Error(), "SERVER_PORT") {
		t.Errorf("a port in use: %v", err)
	}
	_ = l.Close()
	if err := PortFree(cfg); err != nil {
		t.Errorf("a free port: %v", err)
	}
}

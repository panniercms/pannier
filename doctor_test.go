package pannier

import (
	"bytes"
	"context"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/cache"
	"go.laravel.com/config"
	"go.laravel.com/db"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/internal/doctor"
	"github.com/panniercms/pannier/internal/gogen"
	"github.com/panniercms/pannier/internal/mailsettings"
	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/internal/testdb"
	"github.com/panniercms/pannier/internal/version"
	"github.com/panniercms/pannier/schema"
)

// doctorEnv pairs the checks' environment with the Pannier whose state the
// feature checks read.
type doctorEnv struct {
	*doctor.Env
	g *Pannier
}

// sync returns the environment with what g gives the checks now, so a test
// may change g between checks.
func (e *doctorEnv) sync() *doctor.Env {
	in := e.g.doctorEnv(e.Ctx)
	in.Ctx, in.Config, in.DB, in.Dir, in.Wait, in.Page, in.Cache, in.Network = e.Ctx, e.Config, e.DB, e.Dir, e.Wait, e.Page, e.Cache, e.Network
	return in
}

// doctorTestEnv returns an environment over a fresh test database (SQLite,
// or PostgreSQL when PANNIER_TEST_DATABASE_URL is set) with Pannier's own
// tables created and one collection that has no table yet.
func doctorTestEnv(t *testing.T) *doctorEnv {
	t.Helper()
	ctx := testdb.Open(t, systemMigrations()...)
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
	return &doctorEnv{
		Env: &doctor.Env{Ctx: ctx, Config: cfg, Wait: 5 * time.Second, Dir: t.TempDir(), DB: db.From(ctx)},
		g:   &Pannier{cfg: Config{MediaDisk: "public"}, store: store.New(reg)},
	}
}

func find(results []doctor.Result, name string) *doctor.Result {
	for i := range results {
		if results[i].Name == name {
			return &results[i]
		}
	}
	return nil
}

func TestDoctorListsHooks(t *testing.T) {
	g, err := New(Config{
		Collections: []*schema.Collection{{Name: "notes", Fields: []*schema.Field{schema.Text("title")}}},
		Hooks: []Hook{
			{Name: "slug", Collection: "notes", BeforeWrite: func(context.Context, *store.Event) error { return nil }},
			{Collection: access.Media, Ops: []version.Op{version.Created, version.Deleted}, AfterWrite: func(context.Context, store.Event) {}},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	var lines []string
	for _, r := range doctor.Hooks(g.doctorEnv(context.Background())) {
		lines = append(lines, r.Status+" "+r.Name+": "+r.Message)
	}
	// Calendar sync's cleanup of deleted lanes runs on every site, whatever
	// its timelines declare today (docs/calendar-sync.md).
	want := "ok hooks: 3, run in this order|ok hook: pannier: calendar sync of deleted lanes: BeforeCommit on every collection, for delete|ok hook: slug: BeforeWrite on notes, for every operation|ok hook: hook 3: AfterWrite on the media library, for create, delete"
	if got := strings.Join(lines, "|"); got != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
	if r := doctor.Hooks((&Pannier{store: store.New(g.Registry())}).doctorEnv(context.Background())); r[0].Message != "none" {
		t.Fatalf("no hooks: %+v", r)
	}
	if _, err := New(Config{Hooks: []Hook{{Name: "typo", Collection: "nots"}}}); err == nil || !strings.Contains(err.Error(), `"nots", which does not exist`) {
		t.Fatalf("a hook on an unknown collection: %v", err)
	}
}

// A collection's Icon is checked at startup, like the rest of its
// definition (schema.Icons).
func TestNewRefusesAnUnknownIcon(t *testing.T) {
	notes := &schema.Collection{Name: "notes", Icon: "spaceship", Fields: []*schema.Field{schema.Text("title")}}
	if _, err := New(Config{Collections: []*schema.Collection{notes}}); err == nil || !strings.Contains(err.Error(), `Icon "spaceship" is not one Pannier supports`) {
		t.Fatalf("an unknown icon: %v", err)
	}
}

func TestDoctorChecksTheTrustedProxies(t *testing.T) {
	e := doctorTestEnv(t)
	m := &laravel.Middleware{}
	e.g.middleware = m
	if results := e.g.checkProxies(e.sync()); len(results) != 0 {
		t.Fatalf("outside production: %+v, want nothing", results)
	}
	e.Config.App.Env, e.Config.App.URL = config.Production, "https://example.com"
	if r := find(e.g.checkProxies(e.sync()), "trusted proxies"); r == nil || r.Status != doctor.StatusWarn {
		t.Fatalf("https and no proxy: %+v, want a warning", r)
	}
	m.TrustedProxies = []string{"10.0.0.0/8"}
	if r := find(e.g.checkProxies(e.sync()), "trusted proxies"); r == nil || r.Status != doctor.StatusOK || r.Message != "10.0.0.0/8" {
		t.Fatalf("a trusted proxy: %+v", r)
	}
}

func TestMediaPath(t *testing.T) {
	cfg := &config.Config{}
	cfg.Filesystems.Disks = map[string]config.Disk{
		"public":  config.LocalDisk{Root: "a", Mount: "/storage", Public: true},
		"private": config.LocalDisk{Root: "b", Mount: "/files"},
	}
	for disk, want := range map[string]string{"public": "/storage/media/", "private": "", "s3": ""} {
		if got := mediaPath(cfg, disk); got != want {
			t.Errorf("mediaPath(%s) = %q, want %q", disk, got, want)
		}
	}
}

func TestDoctorChecksGeneratedGoTypes(t *testing.T) {
	e := doctorTestEnv(t)
	if results := e.g.checkGoTypes(e.sync()); len(results) != 0 {
		t.Fatalf("no generated files: %+v, want nothing", results)
	}
	src, err := gogen.Generate(e.g.Registry(), gogen.Options{Package: "content"})
	if err != nil {
		t.Fatal(err)
	}
	write := func(rel string, data []byte) {
		t.Helper()
		path := filepath.Join(e.Dir, rel)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("content/types_gen.go", src)
	write("content/content.go", []byte("package content\n"))
	// Dependencies and hidden directories (agents' worktrees) are skipped.
	write("node_modules/x/types_gen.go", append([]byte(gogen.Header+"\n"), []byte("package old\n")...))
	write(".claude/worktrees/a/types_gen.go", append([]byte(gogen.Header+"\n"), []byte("package old\n")...))
	results := e.g.checkGoTypes(e.sync())
	if len(results) != 1 || results[0].Status != doctor.StatusOK || !bytes.Contains([]byte(results[0].Message), []byte(filepath.Join("content", "types_gen.go"))) {
		t.Fatalf("up to date: %+v", results)
	}

	write("content/types_gen.go", append(src, []byte("// edited\n")...))
	results = e.g.checkGoTypes(e.sync())
	if len(results) != 1 || results[0].Status != doctor.StatusWarn || !bytes.Contains([]byte(results[0].Fix), []byte("pannier:generate --go content/types_gen.go")) {
		t.Fatalf("stale: %+v", results)
	}
}

// pannier:doctor warns in production while a seed's records are on the site
// (ADR 0037).
func TestDoctorWarnsAboutDemoContentInProduction(t *testing.T) {
	e := doctorTestEnv(t)
	plan, err := store.PlanMigration(e.Ctx, e.g.Registry())
	if err != nil {
		t.Fatal(err)
	}
	if err := plan.Apply(e.Ctx, false); err != nil {
		t.Fatal(err)
	}
	if r := doctor.DemoContent(e.sync()); len(r) != 1 || r[0].Message != "none" {
		t.Fatalf("no seed: %+v", r)
	}
	now := time.Now().UTC()
	for _, id := range []string{"0193a000-0000-7000-8000-000000000001", "0193a000-0000-7000-8000-000000000002"} {
		if err := db.Table("notes").Insert(e.Ctx, db.Values{"id": id, "version": 1, "title": "Demo", "created_at": now, "updated_at": now}); err != nil {
			t.Fatal(err)
		}
		if err := db.Table(seedsTable).Insert(e.Ctx, db.Values{"seed": "journal", "subject": "notes", "handle": id, "subject_id": id, "version": 1, "checksum": "x", "created_at": now, "updated_at": now}); err != nil {
			t.Fatal(err)
		}
	}
	e.Config.App.Env = config.Local
	if r := doctor.DemoContent(e.sync()); len(r) != 1 || r[0].Status != doctor.StatusOK || r[0].Message != "2 published records from the journal seed" {
		t.Fatalf("local: %+v", r)
	}
	e.Config.App.Env = config.Production
	r := doctor.DemoContent(e.sync())
	if len(r) != 1 || r[0].Status != doctor.StatusWarn || r[0].Message != "2 published records are demo content from the journal seed" || !strings.Contains(r[0].Fix, "pannier:seed journal --forget") {
		t.Fatalf("production: %+v", r)
	}
}

// pannier:doctor fails in production when no email can be sent (ADR 0035).
func TestDoctorChecksMail(t *testing.T) {
	e := doctorTestEnv(t)
	env := mailsettings.TestEnv("pannier", nil)
	env.Production = true
	e.g.mail = &mailsettings.Transport{Env: env}
	if r := find(e.g.checkMail(e.sync()), "mail"); r == nil || r.Status != doctor.StatusFail || !strings.Contains(r.Message, "no connection") {
		t.Fatalf("mail = %+v, want a failure: nothing is set up", r)
	}
	env.Production = false
	if r := find(e.g.checkMail(e.sync()), "mail"); r == nil || r.Status != doctor.StatusOK {
		t.Fatalf("mail = %+v, want ok outside production", r)
	}
	logged := mailsettings.TestEnv("log", nil)
	logged.Production = true
	e.g.mail = &mailsettings.Transport{Env: logged}
	if r := find(e.g.checkMail(e.sync()), "mail"); r == nil || r.Status != doctor.StatusFail || !strings.Contains(r.Message, "log") {
		t.Fatalf("mail = %+v, want a failure for the log mailer", r)
	}
}

// pannier:doctor warns, in production, about what public submissions
// depend on (ADR 0034).
func TestDoctorChecksForms(t *testing.T) {
	e := doctorTestEnv(t)
	if r := find(e.g.checkFormsDoctor(e.sync()), "forms"); r == nil || r.Status != doctor.StatusOK {
		t.Fatalf("forms = %+v, want ok without forms", r)
	}
	e.g.hasForms = true
	e.Config.App.Env = config.Production
	e.Config.Cache.Store = "memory"
	logged := mailsettings.TestEnv("log", nil)
	logged.Production = true
	e.g.mail = &mailsettings.Transport{Env: logged}
	results := e.g.checkFormsDoctor(e.sync())
	if r := find(results, "forms rate limits"); r == nil || r.Status != doctor.StatusWarn {
		t.Fatalf("rate limits = %+v, want a warning for the memory store", r)
	}
	if r := find(results, "forms mail"); r == nil || r.Status != doctor.StatusWarn {
		t.Fatalf("mail = %+v, want a warning for the log mailer", r)
	}
	e.Config.Cache.Store = "redis"
	if r := find(e.g.checkFormsDoctor(e.sync()), "forms rate limits"); r == nil || r.Status != doctor.StatusOK {
		t.Fatalf("rate limits = %+v, want ok with redis", r)
	}
}

// pannier:doctor says which forms email whoever sends them without a
// captcha, and which ask for one the site does not have (ADR 0034, phase 3).
func TestDoctorChecksConfirmationsAgainstTheCaptcha(t *testing.T) {
	statuses := func(results []doctor.Result) map[string]doctor.Result {
		out := map[string]doctor.Result{}
		for _, r := range results {
			out[r.Name] = r
		}
		return out
	}
	// No provider: both forms warned about, and the one that asks for a
	// captcha it cannot have.
	got := statuses(confirmationsDoctor(false, []string{"contact", "newsletter"}, []string{"newsletter"}))
	if r := got["forms confirmations"]; r.Status != doctor.StatusWarn || !strings.Contains(r.Message, "contact, newsletter") || !strings.Contains(r.Fix, "Forms.Captcha") {
		t.Fatalf("confirmations = %+v", r)
	}
	if r := got["forms captcha"]; r.Status != doctor.StatusWarn || !strings.Contains(r.Message, "newsletter") {
		t.Fatalf("captcha = %+v", r)
	}
	// A provider: only the form that does not ask.
	got = statuses(confirmationsDoctor(true, []string{"contact", "newsletter"}, []string{"newsletter"}))
	if r := got["forms confirmations"]; r.Status != doctor.StatusWarn || !strings.HasSuffix(r.Message, ": contact") || !strings.Contains(r.Fix, "tick Captcha") {
		t.Fatalf("confirmations = %+v", r)
	}
	if _, ok := got["forms captcha"]; ok {
		t.Fatal("a provider is reported missing")
	}
	// Every confirming form asks.
	got = statuses(confirmationsDoctor(true, []string{"newsletter"}, []string{"newsletter"}))
	if r := got["forms confirmations"]; r.Status != doctor.StatusOK {
		t.Fatalf("confirmations = %+v", r)
	}
	// Nothing to say without confirmations.
	if results := confirmationsDoctor(true, nil, nil); len(results) != 0 {
		t.Fatalf("results = %+v", results)
	}
}

// pannier:doctor probes the cache store: rate limits and agent tool calls
// fail when it does not work, as with the database store and no table.
func TestDoctorChecksTheCacheStore(t *testing.T) {
	e := doctorTestEnv(t)
	e.Config.Cache.Store = "database"
	// The system migrations made the database store's tables.
	e.Cache = cache.New(cache.NewDatabaseStore(e.DB, "cache", e.DB, "cache_locks"), "")
	if r := find(doctor.Cache(e.sync()), "cache"); r == nil || r.Status != doctor.StatusOK {
		t.Fatalf("cache = %+v, want ok with the tables migrated", r)
	}
	e.Cache = cache.New(cache.NewDatabaseStore(e.DB, "elsewhere_cache", e.DB, "cache_locks"), "")
	r := find(doctor.Cache(e.sync()), "cache")
	if r == nil || r.Status != doctor.StatusFail || !strings.Contains(r.Fix, "migrate") {
		t.Fatalf("cache = %+v, want a failure that says to migrate", r)
	}
	e.Cache = cache.New(cache.NewDatabaseStore(e.DB, "cache", e.DB, "elsewhere_locks"), "")
	if r := find(doctor.Cache(e.sync()), "cache"); r == nil || r.Status != doctor.StatusFail {
		t.Fatalf("cache = %+v, want a failure without the locks table", r)
	}
}

// fakeTXT answers the Domain check from a map, never the network.
type fakeTXT map[string][]string

func (f fakeTXT) LookupTXT(_ context.Context, name string) ([]string, error) {
	if r, ok := f[name]; ok {
		return r, nil
	}
	return nil, &net.DNSError{Err: "no such host", Name: name, IsNotFound: true}
}

// pannier:doctor --network reads the From domain's SPF, DKIM and DMARC
// records (ADR 0035, section 6); without --network it reads no DNS.
func TestDoctorChecksTheMailDomainWithNetwork(t *testing.T) {
	e := doctorTestEnv(t)
	env := mailsettings.TestEnv("pannier", nil)
	e.g.mail = &mailsettings.Transport{Env: env}
	resolver := fakeTXT{
		"example.com":        {"v=spf1 mx -all"},
		"_dmarc.example.com": {"v=DMARC1; p=none"},
	}
	e.g.mailTester = &mailsettings.Tester{Transport: e.g.mail, Resolver: resolver}
	allow := access.AuthorizerFunc(func(context.Context, access.Principal, access.Action, string) access.Decision {
		return access.Decision{Allowed: true}
	})
	if _, err := mailsettings.Save(e.Ctx, allow, access.SystemPrincipal("Test"), env, mailsettings.Input{
		Kind: "smtp", Host: "smtp.example.com", Port: 587, Auth: "none", FromAddress: "hello@example.com", ForceFrom: true,
	}); err != nil {
		t.Fatal(err)
	}
	if r := find(e.g.checkMail(e.sync()), "mail spf"); r != nil {
		t.Fatalf("without --network the domain was checked: %+v", r)
	}
	e.Network = true
	results := e.g.checkMail(e.sync())
	if r := find(results, "mail spf"); r == nil || r.Status != doctor.StatusOK || !strings.Contains(r.Message, "needs 1 DNS lookup.") {
		t.Fatalf("spf = %+v", r)
	}
	if r := find(results, "mail dkim"); r == nil || r.Status != doctor.StatusOK || !strings.Contains(r.Message, "DKIM selector") {
		t.Fatalf("dkim = %+v, want a note asking for the selector", r)
	}
	if r := find(results, "mail dmarc"); r == nil || r.Status != doctor.StatusWarn || !strings.Contains(r.Fix, "_dmarc.example.com") {
		t.Fatalf("dmarc = %+v, want a warning for p=none", r)
	}
}

// A site's own seed is not demo content (ADR 0055): pannier:doctor leaves
// its records out, in production too.
func TestDoctorLeavesOwnSeedsOut(t *testing.T) {
	e := doctorTestEnv(t)
	plan, err := store.PlanMigration(e.Ctx, e.g.Registry())
	if err != nil {
		t.Fatal(err)
	}
	if err := plan.Apply(e.Ctx, false); err != nil {
		t.Fatal(err)
	}
	e.g.cfg.Seeds = []Seed{{Name: "fernhallow", Own: true}}
	now := time.Now().UTC()
	id := "0193a000-0000-7000-8000-000000000003"
	if err := db.Table("notes").Insert(e.Ctx, db.Values{"id": id, "version": 1, "title": "Ours", "created_at": now, "updated_at": now}); err != nil {
		t.Fatal(err)
	}
	if err := db.Table(seedsTable).Insert(e.Ctx, db.Values{"seed": "fernhallow", "subject": "notes", "handle": "ours", "subject_id": id, "version": 1, "checksum": "x", "created_at": now, "updated_at": now}); err != nil {
		t.Fatal(err)
	}
	e.Config.App.Env = config.Production
	if r := doctor.DemoContent(e.sync()); len(r) != 1 || r[0].Status != doctor.StatusOK || r[0].Message != "none" {
		t.Fatalf("own seed in production: %+v", r)
	}
}

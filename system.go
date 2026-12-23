package pannier

import (
	"context"
	"net/url"
	"os"
	"runtime"
	"runtime/debug"
	"slices"
	"strings"
	"time"
	"unicode"

	"go.laravel.com/config"
	"go.laravel.com/db"

	"github.com/panniercms/pannier/forms"
	"github.com/panniercms/pannier/internal/adminui"
	"github.com/panniercms/pannier/internal/audit"
	"github.com/panniercms/pannier/internal/buildinfo"
	"github.com/panniercms/pannier/internal/doctor"
	"github.com/panniercms/pannier/internal/store"
)

// The System page (internal/adminui/system.go): what this installation runs
// with and where each value comes from, and pannier:doctor's checks. Nothing
// here is editable, and no secret leaves this file: values are chosen one
// by one, never the database URL, and everything is passed through redact
// before it goes to the page.

// systemPage is what the admin's System page reads.
func (g *Pannier) systemPage() *adminui.System {
	return &adminui.System{
		Info: func(ctx context.Context) ([]adminui.SystemSection, error) {
			return g.systemInfo(ctx)
		},
		Checks: func(ctx context.Context) []adminui.SystemCheckGroup {
			return g.systemChecks(ctx)
		},
		Performance: func(ctx context.Context) (store.IndexSuggestions, error) {
			return g.store.IndexSuggestions(ctx)
		},
	}
}

// source works out where a value read from the Laravel Go configuration
// came from: the environment variable when it is set to the value in
// effect, the default when nothing changed it, or else the application's
// Go code, which set setting after reading the environment.
func (g *Pannier) source(variable, value, def, setting string) adminui.SystemSource {
	if g.env != nil {
		if v, ok := g.env.Lookup(variable); ok && strings.EqualFold(strings.TrimRight(v, "/"), strings.TrimRight(value, "/")) {
			return adminui.SystemSource{Kind: adminui.SourceEnv, Name: variable}
		}
	}
	if value == def {
		return adminui.SystemSource{Kind: adminui.SourceDefault}
	}
	return adminui.SystemSource{Kind: adminui.SourceCode, Name: setting}
}

var (
	fromBuild  = adminui.SystemSource{Kind: adminui.SourceBuild}
	fromServer = adminui.SystemSource{Kind: adminui.SourceServer}
)

func (g *Pannier) systemInfo(ctx context.Context) ([]adminui.SystemSection, error) {
	cfg := config.From(ctx)
	item := func(id string, value any, src adminui.SystemSource) adminui.SystemItem {
		return adminui.SystemItem{ID: id, Value: value, Source: src}
	}
	formatted := func(id string, value any, format string, src adminui.SystemSource) adminui.SystemItem {
		return adminui.SystemItem{ID: id, Value: value, Format: format, Source: src}
	}

	site := []adminui.SystemItem{
		item("name", cfg.App.Name, g.source("APP_NAME", cfg.App.Name, "Laravel", "config.App.Name")),
		item("url", cfg.App.URL, g.source("APP_URL", cfg.App.URL, "http://localhost", "config.App.URL")),
	}
	if g.raw.Site.URL != "" {
		site = append(site, item("siteURL", g.siteURL, adminui.Configured(true, "Site.URL")))
	}
	site = append(site,
		item("environment", string(cfg.App.Env), g.source("APP_ENV", string(cfg.App.Env), string(config.Production), "config.App.Env")),
		formatted("debug", cfg.App.Debug, "flag", g.boolSource("APP_DEBUG", cfg.App.Debug, false, "config.App.Debug")),
		formatted("indexed", g.indexed, "flag", g.indexedSource()),
		item("adminPath", g.cfg.AdminPath, adminui.Configured(g.raw.AdminPath != "", "AdminPath")),
		item("pannierVersion", buildinfo.Version(), fromBuild),
		item("laravelVersion", laravelVersion(), fromBuild),
		item("goVersion", runtime.Version()+", "+runtime.GOOS+"/"+runtime.GOARCH, fromBuild),
		item("database", databaseName(ctx), g.databaseSource(cfg)),
		item("session", cfg.Session.Driver, g.source("SESSION_DRIVER", cfg.Session.Driver, "cookie", "config.Session.Driver")),
		item("cache", cfg.Cache.Store, g.source("CACHE_STORE", cfg.Cache.Store, "memory", "config.Cache.Store")),
		item("queue", cfg.Queue.Default, g.source("QUEUE_CONNECTION", cfg.Queue.Default, defaultQueue(g), "config.Queue.Default")),
		item("timeZone", timeZone(), timeZoneSource()),
	)

	reg := g.Registry()
	var locales []string
	for _, l := range reg.Locales() {
		locales = append(locales, l.Code+" ("+l.Label+")")
	}
	languages := adminui.NewLanguages(doctor.AdminRegistry(), g.cfg.AdminLanguage, g.cfg.AdminLanguages, nil)
	var offered []string
	for _, l := range languages.Available() {
		offered = append(offered, l.Tag+" ("+l.Name+")")
	}
	adminDefault := "en"
	if g.cfg.AdminLanguage != "" {
		adminDefault = adminui.Canonical(g.cfg.AdminLanguage)
	}
	site = append(site,
		item("defaultLocale", nilIfEmpty(reg.DefaultLocale()), adminui.Configured(g.raw.DefaultLocale != "" || len(g.raw.Locales) > 0, map[bool]string{true: "DefaultLocale", false: "Locales"}[g.raw.DefaultLocale != ""])),
		formatted("locales", locales, "list", adminui.Configured(len(g.raw.Locales) > 0, "Locales")),
		item("adminLanguage", adminDefault, adminui.Configured(g.raw.AdminLanguage != "", "AdminLanguage")),
		formatted("adminLanguages", offered, "list", adminui.Configured(len(g.raw.AdminLanguages) > 0, "AdminLanguages")),
	)

	storage := g.mediaItems(cfg)
	// The storage directory is under the base path: APP_BASE_PATH when
	// set, else the directory the application runs in.
	storageSource := adminui.SystemSource{Kind: adminui.SourceDefault}
	if g.env != nil {
		if _, ok := g.env.Lookup("APP_BASE_PATH"); ok {
			storageSource = adminui.SystemSource{Kind: adminui.SourceEnv, Name: "APP_BASE_PATH"}
		}
	}
	storage = append(storage, item("storagePath", cfg.App.StoragePath(), storageSource))
	if b, err := lastBackup(ctx); err == nil && b != nil {
		storage = append(storage, formatted("lastBackup", b, "backup", adminui.SystemSource{Kind: adminui.SourceDatabase}))
	} else {
		storage = append(storage, formatted("lastBackup", nil, "backup", adminui.SystemSource{Kind: adminui.SourceDatabase}))
	}

	sections := []adminui.SystemSection{{ID: "site", Items: site}, {ID: "storage", Items: storage}}
	if g.hasForms {
		sections = append(sections, adminui.SystemSection{ID: "forms", Items: g.captchaItems()})
	}
	if g.hooks != nil {
		sections = append(sections, adminui.SystemSection{ID: "webhooks", Items: g.hooks.SystemItems(ctx)})
	}
	redact(cfg, g, sections)
	return sections, nil
}

// captchaItems describe the forms' captcha (ADR 0034, phase 3): the
// provider, its public site key, whether its secret is set (never the
// secret), the reCAPTCHA v3 score, and the sources a Content Security
// Policy must allow for its widget.
func (g *Pannier) captchaItems() []adminui.SystemItem {
	st := g.captchaSetup
	code := adminui.SystemSource{Kind: adminui.SourceCode, Name: "pannier.Config.Forms.Captcha"}
	from := func(variable string) adminui.SystemSource {
		if variable != "" {
			return adminui.SystemSource{Kind: adminui.SourceEnv, Name: variable}
		}
		return code
	}
	if g.formsCfg.Captcha == nil {
		return []adminui.SystemItem{{ID: "captchaProvider", Value: nil, Source: adminui.SystemSource{Kind: adminui.SourceDefault}}}
	}
	items := []adminui.SystemItem{{ID: "captchaProvider", Value: captchaName(st.provider), Source: code}}
	key := ""
	if g.captcha != nil {
		key = g.captcha.PublicKey()
	}
	items = append(items, adminui.SystemItem{ID: "captchaSiteKey", Value: nilIfEmpty(key), Source: from(st.keyFrom)})
	if !st.custom {
		items = append(items, adminui.SystemItem{ID: "captchaSecret", Value: st.secretSet, Format: "flag", Source: from(st.secretFrom)})
	}
	if r, ok := g.captcha.(forms.ReCAPTCHA); ok && r.MinScore > 0 {
		items = append(items, adminui.SystemItem{ID: "captchaMinScore", Value: r.MinScore, Source: from(st.scoreFrom)})
	}
	if csp := captchaCSP(st.provider); len(csp) > 0 {
		items = append(items, adminui.SystemItem{ID: "captchaCSP", Value: csp, Format: "list", Source: adminui.SystemSource{Kind: adminui.SourceBuild}})
	}
	return items
}

// boolSource is source for a flag.
func (g *Pannier) boolSource(variable string, value, def bool, setting string) adminui.SystemSource {
	if g.env != nil {
		if _, ok := g.env.Lookup(variable); ok && g.env.Bool(variable, !value) == value {
			return adminui.SystemSource{Kind: adminui.SourceEnv, Name: variable}
		}
	}
	if value == def {
		return adminui.SystemSource{Kind: adminui.SourceDefault}
	}
	return adminui.SystemSource{Kind: adminui.SourceCode, Name: setting}
}

// indexedSource says what decides whether search engines may index the
// site: Site.Index when the application set it, otherwise APP_ENV.
func (g *Pannier) indexedSource() adminui.SystemSource {
	if g.cfg.Site.Index != nil {
		return adminui.Configured(true, "Site.Index")
	}
	return adminui.SystemSource{Kind: adminui.SourceEnv, Name: "APP_ENV"}
}

func (g *Pannier) databaseSource(cfg *config.Config) adminui.SystemSource {
	if cfg.Database.Default != "" {
		return adminui.SystemSource{Kind: adminui.SourceCode, Name: "config.Database.Connections"}
	}
	if g.env != nil {
		// Compared by driver only: test harnesses and hosts may add to
		// the URL (a database per test, options) after reading it.
		v, ok := g.env.Lookup("DATABASE_URL")
		scheme := func(u string) string { s, _, _ := strings.Cut(u, ":"); return strings.TrimSuffix(s, "ql") }
		if ok && scheme(v) == scheme(cfg.Database.URL) {
			return adminui.SystemSource{Kind: adminui.SourceEnv, Name: "DATABASE_URL"}
		}
	}
	return adminui.SystemSource{Kind: adminui.SourceCode, Name: "config.Database.URL"}
}

// databaseName names the database, never its address or password.
func databaseName(ctx context.Context) string {
	conn := db.From(ctx)
	if conn == nil {
		return ""
	}
	switch conn.Dialect() {
	case db.SQLite:
		return "SQLite"
	case db.Postgres:
		return "PostgreSQL"
	}
	return ""
}

// defaultQueue is Laravel Go's default queue connection: database with a
// database, sync without.
func defaultQueue(g *Pannier) string {
	if g.env != nil {
		if _, ok := g.env.Lookup("DATABASE_URL"); ok {
			return "database"
		}
	}
	return "sync"
}

// laravelVersion is the Laravel Go module this binary was built with.
func laravelVersion() string {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return ""
	}
	for _, dep := range info.Deps {
		if dep.Path == "go.laravel.com" {
			if dep.Replace != nil && dep.Replace.Version != "" {
				return dep.Replace.Version
			}
			return dep.Version
		}
	}
	return ""
}

// timeZone is the server's time zone: TZ when set, otherwise its
// abbreviation and offset now. Pannier stores every time in UTC (ADR 0006);
// the zone matters for logs and the scheduler.
func timeZone() string {
	if tz, ok := os.LookupEnv("TZ"); ok && tz != "" {
		return tz
	}
	name, offset := time.Now().Zone()
	sign := "+"
	if offset < 0 {
		sign, offset = "-", -offset
	}
	return name + " (UTC" + sign + twoDigits(offset/3600) + ":" + twoDigits(offset%3600/60) + ")"
}

func twoDigits(n int) string {
	return string([]byte{byte('0' + n/10%10), byte('0' + n%10)})
}

func timeZoneSource() adminui.SystemSource {
	if tz, ok := os.LookupEnv("TZ"); ok && tz != "" {
		return adminui.SystemSource{Kind: adminui.SourceEnv, Name: "TZ"}
	}
	return fromServer
}

// mediaItems describes the media library: its disk, where that disk
// keeps files, and the limits.
func (g *Pannier) mediaItems(cfg *config.Config) []adminui.SystemItem {
	disk := g.cfg.MediaDisk
	items := []adminui.SystemItem{{ID: "mediaDisk", Value: disk, Source: adminui.Configured(g.raw.MediaDisk != "", "MediaDisk")}}
	var where any
	switch d := cfg.Filesystems.Disks[disk].(type) {
	case config.LocalDisk:
		where = d.Root
	case config.S3Disk:
		where = "s3://" + d.Bucket
	case config.CloudDisk:
		where = "cloud://" + d.Bucket
	case config.ReadThroughDisk:
		where = d.Primary + " → " + d.Fallback
	case nil:
		where = nil
	}
	items = append(items, adminui.SystemItem{ID: "mediaLocation", Value: where, Source: adminui.SystemSource{Kind: adminui.SourceCode, Name: "config.Filesystems.Disks"}})
	types, maxSize, ok := g.store.MediaLimits()
	if !ok {
		return items
	}
	items = append(items,
		adminui.SystemItem{ID: "mediaMaxSize", Value: maxSize, Format: "bytes", Source: adminui.Configured(g.raw.MediaMaxSize != 0, "MediaMaxSize")},
		adminui.SystemItem{ID: "mediaTypes", Value: slices.Clone(types), Format: "list", Source: adminui.Configured(len(g.raw.MediaTypes) > 0, "MediaTypes")},
	)
	var presets []string
	for _, p := range g.store.Presets() {
		presets = append(presets, p.Name)
	}
	items = append(items, adminui.SystemItem{ID: "imagePresets", Value: presets, Format: "list", Source: adminui.Configured(len(g.raw.ImagePresets) > 0, "ImagePresets")})
	return items
}

// lastBackup is the newest backup in the audit log (ADR 0027), or nil.
func lastBackup(ctx context.Context) (map[string]any, error) {
	events, err := audit.List(ctx, audit.Query{Events: []string{audit.BackupCreated}, Limit: 1})
	if err != nil || len(events) == 0 {
		return nil, err
	}
	e := events[0]
	out := map[string]any{"at": e.CreatedAt, "name": e.SubjectID}
	for _, k := range []string{"where", "records"} {
		if v, ok := e.Data[k]; ok {
			out[k] = v
		}
	}
	return out, nil
}

// systemChecks runs pannier:doctor's checks for the page, as the command
// does but for a running server: the port check is left out (the server
// holds the port), and the database is named without its address.
func (g *Pannier) systemChecks(ctx context.Context) []adminui.SystemCheckGroup {
	dir, _ := os.Getwd()
	cfg := config.From(ctx)
	e := g.doctorEnv(ctx)
	e.Ctx, e.Config, e.DB, e.Dir, e.Wait, e.Page = ctx, cfg, db.From(ctx), dir, 3*time.Second, true
	var groups []adminui.SystemCheckGroup
	for _, check := range g.doctorChecks() {
		if check.Title == "port" {
			continue
		}
		results := check.Run(e)
		if len(results) == 0 {
			continue
		}
		group := adminui.SystemCheckGroup{ID: camel(check.Title)}
		for _, r := range results {
			group.Checks = append(group.Checks, adminui.SystemCheck{Name: r.Name, Status: r.Status, Message: r.Message, Fix: r.Fix})
		}
		groups = append(groups, group)
	}
	redactChecks(cfg, g, groups)
	return groups
}

// camel turns a check's title ("admin languages") into the ID the admin
// translates ("adminLanguages").
func camel(title string) string {
	var b strings.Builder
	up := false
	for _, r := range title {
		if r == ' ' {
			up = true
			continue
		}
		if up {
			r = unicode.ToUpper(r)
			up = false
		}
		b.WriteRune(r)
	}
	return b.String()
}

// secrets lists values that must never reach the page: the application
// key, the database URLs and their passwords, and any environment
// variable whose name says it holds a secret.
func secrets(cfg *config.Config, g *Pannier) []string {
	var out []string
	add := func(s string) {
		// Shorter values are too likely to be ordinary words; none of
		// them is shown on purpose anyway.
		if len(strings.TrimSpace(s)) >= 8 {
			out = append(out, s)
		}
	}
	add(cfg.App.Key)
	for _, k := range cfg.App.PreviousKeys {
		add(k)
	}
	urls := []string{cfg.Database.URL, cfg.Database.WriteURL}
	for _, c := range cfg.Database.Connections {
		urls = append(urls, c.URL, c.WriteURL)
	}
	for _, u := range urls {
		add(u)
		if parsed, err := url.Parse(u); err == nil && parsed.User != nil {
			if p, ok := parsed.User.Password(); ok {
				add(p)
			}
		}
	}
	names := []string{"APP_KEY", "APP_PREVIOUS_KEYS", "DATABASE_URL", "DB_WRITE_URL", "REDIS_URL", "MAIL_PASSWORD",
		"RESEND_API_KEY", "AWS_ACCESS_KEY_ID", "AWS_SECRET_ACCESS_KEY", "AWS_SESSION_TOKEN"}
	for _, kv := range os.Environ() {
		name, _, _ := strings.Cut(kv, "=")
		names = append(names, name)
	}
	for _, name := range names {
		if !secretName(name) {
			continue
		}
		if v, ok := os.LookupEnv(name); ok {
			add(v)
		}
		if g.env != nil {
			if v, ok := g.env.Lookup(name); ok {
				add(v)
			}
		}
	}
	return out
}

// secretName reports whether an environment variable's name says it
// holds a secret.
func secretName(name string) bool {
	upper := strings.ToUpper(name)
	if strings.HasSuffix(upper, "_SITE_KEY") {
		// A captcha's site key is public: every page with its widget
		// shows it.
		return false
	}
	for _, word := range []string{"KEY", "SECRET", "PASSWORD", "PASS", "TOKEN", "DATABASE_URL", "_DSN", "REDIS_URL", "CREDENTIAL"} {
		if strings.Contains(upper, word) {
			return true
		}
	}
	return false
}

// hidden replaces a secret wherever it appears.
const hidden = "[hidden]"

func redactText(s string, secrets []string) string {
	for _, secret := range secrets {
		s = strings.ReplaceAll(s, secret, hidden)
	}
	return s
}

func redact(cfg *config.Config, g *Pannier, sections []adminui.SystemSection) {
	list := secrets(cfg, g)
	for i := range sections {
		for j := range sections[i].Items {
			sections[i].Items[j].Value = redactValue(sections[i].Items[j].Value, list)
		}
	}
}

func redactValue(v any, list []string) any {
	switch v := v.(type) {
	case string:
		return redactText(v, list)
	case []string:
		out := make([]string, len(v))
		for i, s := range v {
			out[i] = redactText(s, list)
		}
		return out
	case map[string]any:
		out := make(map[string]any, len(v))
		for k, x := range v {
			out[k] = redactValue(x, list)
		}
		return out
	}
	return v
}

func redactChecks(cfg *config.Config, g *Pannier, groups []adminui.SystemCheckGroup) {
	list := secrets(cfg, g)
	for i := range groups {
		for j := range groups[i].Checks {
			c := &groups[i].Checks[j]
			c.Name, c.Message, c.Fix = redactText(c.Name, list), redactText(c.Message, list), redactText(c.Fix, list)
		}
	}
}

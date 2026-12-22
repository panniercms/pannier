package pannier

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/db"
	"go.laravel.com/web"

	"github.com/panniercms/pannier/internal/brand"
	"github.com/panniercms/pannier/internal/cli"
)

// A new version on a database its migrations have not run on reads columns
// that are not there: most pages would answer 500, with an error that
// names a struct field and no migration. So until they have run the site
// answers 503, the log says which commands to run, and once they have it
// serves, without a restart. The version before runs on a migrated
// database, so a deployment migrates first (docs/upgrading.md).

// How often a server that waits for its migrations looks again, and how
// long it looks.
const (
	migratedEvery = time.Second
	migratedWait  = 3 * time.Second
)

// migrated knows whether Pannier's own migrations have run.
type migrated struct {
	g     *Pannier
	debug bool
	// ready is set once they have, and not looked at again.
	ready atomic.Bool

	mu      sync.Mutex
	checked time.Time
	pending int
}

// registerMigrated puts the check before everything a request does, and in
// the log of every server and worker. Tests migrate their own database, and
// an application's tests may leave some tables out.
func (g *Pannier) registerMigrated(app *laravel.Registrar) {
	if app.Config().App.Env == config.Testing {
		return
	}
	m := &migrated{g: g, debug: app.Config().App.Debug}
	app.Middleware(func(mw *laravel.Middleware) { mw.Global.Prepend(m) })
	app.Ticks(laravel.Tick{
		Name: brand.Slug + ":migrated", Every: time.Minute, Immediately: true,
		When: func(laravel.Host) bool { return !m.ready.Load() },
		Run:  m.report,
	})
}

// waiting returns how many of Pannier's migrations have not run. A
// database that cannot be read is not a missing migration: it returns 0,
// for the request to fail as it would have.
func (m *migrated) waiting(ctx context.Context) int {
	if m.ready.Load() {
		return 0
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.ready.Load() {
		return 0
	}
	if time.Since(m.checked) < migratedEvery {
		return m.pending
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), migratedWait)
	defer cancel()
	statuses, err := (db.Migrator{DB: db.From(ctx), Migrations: m.g.migrations()}).Status(ctx)
	m.checked, m.pending = time.Now(), 0
	if err != nil {
		return 0
	}
	for _, st := range statuses {
		if st.Registered && st.Batch == 0 {
			m.pending++
		}
	}
	m.ready.Store(m.pending == 0)
	return m.pending
}

func waitingMessage(n int) string {
	return fmt.Sprintf("%s of %s's own %s not run on this database: run `migrate`, then `%s:migrate`",
		cli.Counted(n, "migration", "migrations"), brand.Name, cli.Plural(n, "has", "have"), brand.Slug)
}

// report writes to the log while migrations are waiting.
func (m *migrated) report(ctx context.Context) error {
	if n := m.waiting(ctx); n > 0 {
		slog.ErrorContext(ctx, "pannier: "+waitingMessage(n)+". Until then the site answers 503, and jobs may fail.")
	}
	return nil
}

func (m *migrated) Handle(r *web.Request, next web.Next) *web.Response {
	n := m.waiting(r)
	if n == 0 {
		return next(r)
	}
	// What to run is for whoever runs the site: on the page while
	// developing, in the log otherwise.
	title, text := "Back in a moment", "This site is being updated. Please try again shortly."
	if m.debug {
		title, text = "Run the migrations", waitingMessage(n)+". This page then works without a restart."
	}
	var res *web.Response
	if strings.HasPrefix(r.URL.Path, "/api/") || r.WantsJSON() {
		res = web.JSON(map[string]any{"message": text})
	} else {
		res = web.HTML(`<!doctype html><html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1">` +
			`<title>` + title + `</title><style>:root{color-scheme:light dark}body{font:1rem/1.5 system-ui,sans-serif;max-width:32rem;margin:20vh auto;padding:0 1rem}h1{font-size:1.5rem}</style></head>` +
			`<body><main><h1>` + title + `</h1><p>` + text + `</p></main></body></html>`)
	}
	return res.WithStatus(http.StatusServiceUnavailable).WithHeader("Retry-After", "10").WithHeader("Cache-Control", "no-store")
}

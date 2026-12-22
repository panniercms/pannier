package pannier

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/db"
	"go.laravel.com/db/sqlite"
	"go.laravel.com/routing"
	"go.laravel.com/web"

	"github.com/panniercms/pannier/redirects"
	"github.com/panniercms/pannier/schema"
)

// A new version started before its migrations answers 503 on every path,
// says what to run, and serves once they have run, without a restart.
func TestASiteWaitsForItsMigrations(t *testing.T) {
	for _, c := range []struct{ env, debug, shown string }{
		{"local", "true", "pannier:migrate"},
		{"production", "false", "Please try again shortly"},
	} {
		t.Run(c.env, func(t *testing.T) {
			dir := t.TempDir()
			cms := MustNew(Config{Collections: []*schema.Collection{redirects.Collection()}})
			app, err := laravel.New(laravel.Options{
				Packages: []laravel.Package{cms}, Drivers: []db.Driver{sqlite.Driver},
				Routes: laravel.Routes{Web: func(route *routing.Router, _ *config.Config) {
					route.Get("/", func(*web.Request) *web.Response { return web.HTML("the site") })
				}},
				Env: config.NewEnv(map[string]string{
					"APP_ENV": c.env, "APP_DEBUG": c.debug, "APP_BASE_PATH": dir, "APP_URL": "http://localhost",
					"APP_KEY":      "base64:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=",
					"DATABASE_URL": "sqlite:" + filepath.Join(dir, "site.sqlite"),
				}),
			})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = app.Close() })
			get := func(path, accept string) *httptest.ResponseRecorder {
				r := httptest.NewRequest(http.MethodGet, "http://localhost"+path, nil)
				r.Header.Set("Accept", accept)
				w := httptest.NewRecorder()
				app.ServeHTTP(w, r)
				return w
			}
			for _, path := range []string{"/", "/admin/", "/api/v1/media", "/nowhere"} {
				w := get(path, "text/html")
				if w.Code != http.StatusServiceUnavailable || w.Header().Get("Retry-After") == "" || !strings.Contains(w.Body.String(), c.shown) {
					t.Errorf("%s before the migrations: %d %s", path, w.Code, w.Body)
				}
				if c.env == "production" && strings.Contains(w.Body.String(), "migrat") {
					t.Errorf("%s tells a visitor about migrations: %s", path, w.Body)
				}
			}
			if w := get("/", "application/json"); w.Code != http.StatusServiceUnavailable || !strings.HasPrefix(w.Body.String(), `{"message":`) {
				t.Errorf("JSON: %d %s", w.Code, w.Body)
			}
			ctx := app.Context(t.Context())
			if _, err := (db.Migrator{DB: db.From(ctx), Migrations: cms.migrations()}).Migrate(ctx); err != nil {
				t.Fatal(err)
			}
			time.Sleep(migratedEvery + 50*time.Millisecond)
			if w := get("/", "text/html"); w.Code != http.StatusOK || w.Body.String() != "the site" {
				t.Errorf("after the migrations: %d %s", w.Code, w.Body)
			}
		})
	}
}

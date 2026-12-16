package tests

import (
	"strings"
	"testing"

	laravel "go.laravel.com"
	"go.laravel.com/laraveltest"
	"go.laravel.com/webtest"

	"github.com/panniercms/pannier"
	"github.com/panniercms/pannier/admin"
	"github.com/panniercms/pannier/internal/testkit"
)

// The secrets the System page must never show. Each is long enough to be
// found in a body, and unlike anything else on the page.
const (
	systemAppKey      = "base64:AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8="
	systemMailSecret  = "mail-password-must-not-show-7731"
	systemResendKey   = "re_resend-key-must-not-show-8842"
	systemAWSSecret   = "aws-secret-must-not-show-9953"
	systemCustomToken = "custom-token-must-not-show-1064"
)

func systemApp(t *testing.T, configure func(*pannier.Config), env map[string]string) *laraveltest.Client {
	t.Helper()
	vars := map[string]string{
		"APP_URL": "https://cms.example.com", "MAIL_MAILER": "pannier",
		"MAIL_PASSWORD": systemMailSecret, "RESEND_API_KEY": systemResendKey,
		"AWS_SECRET_ACCESS_KEY": systemAWSSecret, "STATS_API_TOKEN": systemCustomToken,
	}
	for k, v := range env {
		vars[k] = v
	}
	client, _ := testkit.NewAppWith(t, configure, laravel.Options{}, vars)
	client.Command("pannier:user ada@example.com --name Ada --role admin --password long-enough-password").AssertSuccessful()
	client.Command("pannier:user ed@example.com --name Ed --role editor --password long-enough-password").AssertSuccessful()
	return client
}

// partialChecks asks for the System page's deferred checks, as the admin
// does right after the page shows.
func partialChecks(client *laraveltest.Client) *webtest.Response {
	return client.WithHeader("X-Inertia", "true").
		WithHeader("X-Inertia-Version", admin.Version()).
		WithHeader("X-Inertia-Partial-Component", "System").
		WithHeader("X-Inertia-Partial-Data", "checks").
		Get("/admin/system")
}

func TestSystemPageIsForFullAccessOnly(t *testing.T) {
	client := systemApp(t, nil, nil)

	testkit.SignIn(client, "ed@example.com", "long-enough-password").AssertRedirect("/admin/")
	client.Get("/admin/").AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("pannier.tools.system", false).Etc()
	})
	client.Get("/admin/system").AssertForbidden().AssertSee("The System page is for roles with full access.")
	partialChecks(client).AssertForbidden()
	client.Post("/admin/logout", nil)

	testkit.SignIn(client, "ada@example.com", "long-enough-password").AssertRedirect("/admin/")
	client.Get("/admin/").AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("pannier.tools.system", true).Etc()
	})
	client.Get("/admin/system").AssertOK().AssertInertia("System").AssertInertiaMatches(func(props *webtest.JSON) {
		props.Has("sections").Has("mail").Missing("checks").Etc()
	})
}

func TestSystemPageSaysWhereEachValueComesFrom(t *testing.T) {
	client := systemApp(t, func(cfg *pannier.Config) { cfg.MediaMaxSize = 8 << 20 }, nil)
	testkit.SignIn(client, "ada@example.com", "long-enough-password").AssertRedirect("/admin/")

	page := client.WithHeader("X-Inertia", "true").WithHeader("X-Inertia-Version", admin.Version()).Get("/admin/system").AssertOK()
	sections := page.JSON[struct {
		Props struct {
			Sections []struct {
				ID    string `json:"id"`
				Items []struct {
					ID     string `json:"id"`
					Value  any    `json:"value"`
					Source struct {
						Kind string `json:"kind"`
						Name string `json:"name"`
					} `json:"source"`
				} `json:"items"`
			} `json:"sections"`
		} `json:"props"`
	}]()
	type found struct {
		value      any
		kind, name string
	}
	items := map[string]found{}
	for _, s := range sections.Props.Sections {
		for _, i := range s.Items {
			items[i.ID] = found{i.Value, i.Source.Kind, i.Source.Name}
		}
	}
	for id, want := range map[string]found{
		"url":          {"https://cms.example.com", "env", "APP_URL"},
		"environment":  {"testing", "env", "APP_ENV"},
		"database":     {"SQLite", "env", "DATABASE_URL"},
		"session":      {"memory", "env", "SESSION_DRIVER"},
		"mediaDisk":    {"public", "default", ""},
		"mediaMaxSize": {float64(8 << 20), "code", "pannier.Config.MediaMaxSize"},
		"adminPath":    {"/admin", "default", ""},
	} {
		got, ok := items[id]
		if id == "database" && got.value == "PostgreSQL" {
			want.value = "PostgreSQL"
		}
		if !ok || got != want {
			t.Errorf("%s: got %+v, want %+v", id, got, want)
		}
	}
	for _, id := range []string{"pannierVersion", "goVersion", "timeZone", "lastBackup", "adminLanguages"} {
		if _, ok := items[id]; !ok {
			t.Errorf("no %s", id)
		}
	}
}

func TestSystemPageRunsTheDoctorWithoutThePort(t *testing.T) {
	client := systemApp(t, nil, nil)
	testkit.SignIn(client, "ada@example.com", "long-enough-password").AssertRedirect("/admin/")
	res := partialChecks(client).AssertOK()
	page := res.JSON[struct {
		Props struct {
			Checks []struct {
				ID     string `json:"id"`
				Checks []struct {
					Name    string `json:"name"`
					Status  string `json:"status"`
					Message string `json:"message"`
				} `json:"checks"`
			} `json:"checks"`
		} `json:"props"`
	}]()
	ids := map[string]bool{}
	for _, g := range page.Props.Checks {
		ids[g.ID] = true
		for _, c := range g.Checks {
			if c.Name == "" || c.Status == "" || c.Message == "" {
				t.Errorf("%s: an empty result %+v", g.ID, c)
			}
		}
	}
	for _, id := range []string{"runtime", "configuration", "database"} {
		if !ids[id] {
			t.Errorf("no %s check in %v", id, ids)
		}
	}
	if ids["port"] {
		t.Error("the page ran the port check, which a running server always fails")
	}
}

// Neither the page nor its checks carry a secret: not the application
// key, the database URL, mail or cloud credentials, nor any variable whose
// name says it is a secret.
func TestSystemPagePropsHoldNoSecrets(t *testing.T) {
	client := systemApp(t, nil, nil)
	testkit.SignIn(client, "ada@example.com", "long-enough-password").AssertRedirect("/admin/")
	page := client.Get("/admin/system").AssertOK()
	checks := partialChecks(client).AssertOK()
	for _, body := range []string{page.Body, checks.Body} {
		for _, secret := range []string{systemAppKey, systemMailSecret, systemResendKey, systemAWSSecret, systemCustomToken, "sqlite::memory:", "postgres://"} {
			if strings.Contains(body, secret) {
				t.Errorf("the System page shows %q", secret)
			}
		}
	}
}

// The Performance section comes in a request of its own: when the
// server started counting, the slow threshold and the suggestions, which
// a fresh server does not have yet (ADR 0049). Only full access reads it.
func TestSystemPagePerformance(t *testing.T) {
	client := systemApp(t, nil, nil)
	testkit.SignIn(client, "ada@example.com", "long-enough-password").AssertRedirect("/admin/")
	res := client.WithHeader("X-Inertia", "true").
		WithHeader("X-Inertia-Version", admin.Version()).
		WithHeader("X-Inertia-Partial-Component", "System").
		WithHeader("X-Inertia-Partial-Data", "performance").
		Get("/admin/system").AssertOK()
	page := res.JSON[struct {
		Props struct {
			Checks      any `json:"checks"`
			Performance *struct {
				Since       string `json:"since"`
				SlowMs      int    `json:"slowMs"`
				Suggestions []any  `json:"suggestions"`
			} `json:"performance"`
		} `json:"props"`
	}]()
	p := page.Props.Performance
	if p == nil || p.Since == "" || p.SlowMs != 20 || p.Suggestions == nil || len(p.Suggestions) != 0 {
		t.Fatalf("performance: %+v", p)
	}
	if page.Props.Checks != nil {
		t.Fatal("asking for performance also ran the checks")
	}
}

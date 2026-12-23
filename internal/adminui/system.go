package adminui

import (
	"context"
	"net/http"

	"go.laravel.com/inertia"
	"go.laravel.com/web"

	"github.com/panniercms/pannier/i18n"
	"github.com/panniercms/pannier/internal/accounts"
	"github.com/panniercms/pannier/internal/mailsettings"
	"github.com/panniercms/pannier/internal/store"
)

// The System page: the installation's configuration and health, read-only,
// for people whose role has full access. Configuration stays in code and
// in the environment; the page only says what is in effect and where each
// value comes from, so "why is X like this?" needs no reading of code.
//
// The root package knows the configuration and runs pannier:doctor's
// checks, so it fills System in; this package only serves it.

// System describes the installation for the System page.
type System struct {
	// Info returns the page's sections, with no secret in them.
	Info func(ctx context.Context) ([]SystemSection, error)
	// Checks runs pannier:doctor's checks for the page, grouped as the
	// command runs them.
	Checks func(ctx context.Context) []SystemCheckGroup
	// Performance suggests indexes from the lists this server has run
	// (ADR 0049). Nil leaves the section out.
	Performance func(ctx context.Context) (store.IndexSuggestions, error)
}

// Where a value on the System page comes from.
const (
	// SourceEnv is an environment variable, named in SystemSource.Name.
	SourceEnv = "env"
	// SourceCode is the application's Go code, such as pannier.Config or
	// the Laravel Go configuration it builds; Name says which setting.
	SourceCode = "code"
	// SourceDefault is the default, because nothing sets it.
	SourceDefault = "default"
	// SourceBuild is the binary: the versions it was built with.
	SourceBuild = "build"
	// SourceServer is the server the application runs on, such as its
	// time zone.
	SourceServer = "server"
	// SourceDatabase is something Pannier recorded, such as the audit
	// log's last backup.
	SourceDatabase = "database"
)

// SystemSource says where a value comes from.
type SystemSource struct {
	Kind string `json:"kind"`
	// Name is the environment variable or the setting in code.
	Name string `json:"name,omitempty"`
}

// SystemItem is one value on the page. The admin names it by ID.
type SystemItem struct {
	ID string `json:"id"`
	// Value is a string, a number, a bool, a list of strings or nil
	// (not set).
	Value any `json:"value"`
	// Format says how to show Value: "" as text, "bytes", "date", "list"
	// or "flag" (on or off).
	Format string       `json:"format,omitempty"`
	Source SystemSource `json:"source"`
}

// SystemSection is a card of values: "site", "storage".
type SystemSection struct {
	ID    string       `json:"id"`
	Items []SystemItem `json:"items"`
}

// SystemCheck is one result of pannier:doctor.
type SystemCheck struct {
	Name    string `json:"name"`
	Status  string `json:"status"`
	Message string `json:"message"`
	Fix     string `json:"fix,omitempty"`
}

// SystemCheckGroup is one of pannier:doctor's checks, by its ID such as
// "database", with what it found.
type SystemCheckGroup struct {
	ID     string        `json:"id"`
	Checks []SystemCheck `json:"checks"`
}

// fullAccess reports whether the signed-in user's role has full access
// (RoleDef.Super). The System page is theirs alone: it shows how the
// server is set up, which is no business of a role that edits content.
func fullAccess(r *web.Request) bool {
	u := accounts.Current(r)
	if u == nil {
		return false
	}
	role, err := accounts.FindRole(r, u.Role)
	return err == nil && role.Super
}

func (h *Handlers) systemPage(r *web.Request) *web.Response {
	if h.System == nil {
		return web.Abort(http.StatusNotFound)
	}
	if !fullAccess(r) {
		return web.Abortf(http.StatusForbidden, "%s", h.text(r, i18n.M("server.system.fullAccessOnly")))
	}
	sections, err := h.System.Info(r)
	if err != nil {
		return web.Fail(err)
	}
	props := inertia.Props{
		"sections": sections,
		"mail":     h.mailStatus(r),
		"ai":       h.aiSystem(r),
		// The checks take a moment (they reach the database and try the
		// directories), so they come in a request of their own after the
		// page shows; "Run checks again" reloads only them.
		"checks": inertia.Defer(func(ctx context.Context) ([]SystemCheckGroup, error) {
			return h.System.Checks(ctx), nil
		}),
	}
	if h.System.Performance != nil {
		// It counts records and reads the catalog, so it comes after the
		// page too, in a request of its own so the checks do not wait.
		props["performance"] = inertia.Defer(h.System.Performance, "performance")
	}
	return inertia.Render("System", props)
}

// mailStatus is the System page's line about mail: which mailer sends,
// and for the pannier mailer whether it is set up and how. Nil without the
// Mail tool.
func (h *Handlers) mailStatus(r *web.Request) any {
	if h.Mail == nil {
		return nil
	}
	env := h.Mail.Transport.Env
	out := map[string]any{"mailer": env.Mailer, "managed": env.Managed(), "local": env.Local, "setUp": false, "kind": "", "host": ""}
	if !env.Managed() {
		return out
	}
	s, err := mailsettings.Load(r, env)
	if err != nil {
		return out
	}
	out["setUp"] = s.SetUp(r)
	if c := s.Connection; c != nil {
		out["kind"] = c.Kind
		if c.Kind == mailsettings.KindSMTP {
			out["host"] = c.Host
		}
	}
	return out
}

// Configured is the source of a pannier.Config setting: the code when the
// application set it, the default otherwise.
func Configured(set bool, setting string) SystemSource {
	if set {
		return SystemSource{Kind: SourceCode, Name: "pannier.Config." + setting}
	}
	return SystemSource{Kind: SourceDefault}
}

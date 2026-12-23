package dashboard

import (
	"context"
	"errors"
	"time"

	"go.laravel.com/db"
	lschema "go.laravel.com/schema"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/i18n"
	"github.com/panniercms/pannier/internal/accounts"
	"github.com/panniercms/pannier/internal/audit"
	"github.com/panniercms/pannier/internal/brand"
	"github.com/panniercms/pannier/internal/store"
)

// Table holds the saved layouts: one row per person who arranged their
// own dashboard, and one for the site's default.
var Table = brand.Table("dashboards")

// Migration creates Table. The key is "user:" and the user's ID for a
// person's layout, "role:" and a role's name for a role's default, and
// "site" for the site's default. A person's row goes with them when they
// are deleted; a role's goes with the role (DeleteRole).
var Migration = db.Migration{
	Name: "2026_12_11_000300_create_pannier_dashboards_table",
	Run: func(ctx context.Context) error {
		return lschema.Create(ctx, Table, func(table *lschema.Blueprint) {
			table.String("id").Length(150).Primary()
			table.UUID("user_id").Nullable()
			table.Foreign("user_id").References(accounts.User{}.TableName(), "id").CascadeOnDelete()
			table.JSON("layout")
			table.Timestamp("updated_at")
			table.String("updated_by").Nullable()
		})
	},
}

// SiteKey is the key of the site's default layout.
const SiteKey = "site"

// UserKey is the key of a person's layout.
func UserKey(userID string) string { return "user:" + userID }

// RoleKey is the key of a role's default layout.
func RoleKey(role access.Role) string { return "role:" + string(role) }

// defaultKey is the key of the default for role: the role's, or the
// site's for "".
func defaultKey(role access.Role) string {
	if role == "" {
		return SiteKey
	}
	return RoleKey(role)
}

func init() {
	// A role's default goes with the role, in the same transaction, and
	// the audit log says so.
	accounts.OnRoleDeleted(dropRoleDefault)
}

// dropRoleDefault deletes the default of the role name, which was just
// deleted, and records it as reset.
func dropRoleDefault(ctx context.Context, actor access.Principal, name string) error {
	key := RoleKey(access.Role(name))
	n, err := db.Table(Table).WhereEq("id", key).Delete(ctx)
	if err != nil || n == 0 {
		return err
	}
	_, err = audit.Record(ctx, audit.Event{
		Event: audit.DashboardDefaultReset, Subject: access.Dashboard, SubjectID: key,
		Data: map[string]any{"role": name, "roleDeleted": true},
	}.Actor(actor))
	return err
}

// Source says where the layout someone sees comes from.
type Source string

// The sources of a layout.
const (
	// FromUser: they arranged it themselves.
	FromUser Source = "user"
	// FromRole: their role's default, set by an administrator.
	FromRole Source = "role"
	// FromSite: the site's default, set by an administrator.
	FromSite Source = "site"
	// FromPannier: Pannier's built-in default.
	FromPannier Source = "pannier"
)

type row struct {
	ID     string          `db:"id"`
	Layout db.JSON[Layout] `db:"layout"`
}

// read returns the layout kept under key, and whether there is one that
// this Pannier understands.
func read(ctx context.Context, key string) (Layout, bool, error) {
	var rows []row
	if err := db.Table(Table).Select("id", "layout").WhereEq("id", key).Limit(1).GetInto(ctx, &rows); err != nil {
		return Layout{}, false, err
	}
	if len(rows) == 0 {
		return Layout{}, false, nil
	}
	l, ok := migrate(rows[0].Layout.V)
	return l, ok, nil
}

// SiteDefault returns the layout a person without one of their own, or of
// their role, starts from: the site's default when an administrator set
// one, else Pannier's.
func (r *Registry) SiteDefault(ctx context.Context) (Layout, Source, error) {
	if l, ok, err := read(ctx, SiteKey); err != nil || ok {
		return l, FromSite, err
	}
	return r.Default, FromPannier, nil
}

// DefaultFor returns the layout someone with role starts from: the role's
// default when one was set, else SiteDefault. A person has one role
// (ADR 0015), so there is never more than one role's default to choose
// from.
func (r *Registry) DefaultFor(ctx context.Context, role access.Role) (Layout, Source, error) {
	if role != "" {
		if l, ok, err := read(ctx, RoleKey(role)); err != nil || ok {
			return l, FromRole, err
		}
	}
	return r.SiteDefault(ctx)
}

// For returns the layout p sees, unresolved, and where it comes from: their
// own, else their role's default, else the site's default, else Pannier's.
func (r *Registry) For(ctx context.Context, p access.Principal) (Layout, Source, error) {
	if p.Kind == access.User && p.ID != "" {
		if l, ok, err := read(ctx, UserKey(p.ID)); err != nil || ok {
			return l, FromUser, err
		}
	}
	return r.DefaultFor(ctx, p.Role)
}

// errNotPerson refuses a layout for a principal that is not a person.
var errNotPerson = errors.New("dashboard: only a person has a dashboard")

// Save keeps l as p's own layout, after Check, in one transaction. Only a
// person has one.
func (r *Registry) Save(ctx context.Context, p access.Principal, l Layout) (Layout, error) {
	if p.Kind != access.User || p.ID == "" {
		return Layout{}, errNotPerson
	}
	return db.TransactionValue(ctx, func(ctx context.Context) (Layout, error) {
		if problems := r.Check(ctx, p, &l); len(problems) > 0 {
			return Layout{}, store.NewInvalidError(problems)
		}
		return l, write(ctx, UserKey(p.ID), &p.ID, p, l)
	})
}

// Reset drops p's own layout, so they see the default again.
func Reset(ctx context.Context, p access.Principal) error {
	if p.Kind != access.User || p.ID == "" {
		return errNotPerson
	}
	_, err := db.Table(Table).WhereEq("id", UserKey(p.ID)).Delete(ctx)
	return err
}

// SaveDefault keeps l as the default layout of role, or as the site's
// default for "": permission (update on access.Dashboard), the role exists,
// Check as p, the write and an audit event, in one transaction. The
// default is checked as its author sees it; each reader sees only the
// widgets they may.
func (r *Registry) SaveDefault(ctx context.Context, auth access.Authorizer, p access.Principal, role access.Role, l Layout) (Layout, error) {
	return db.TransactionValue(ctx, func(ctx context.Context) (Layout, error) {
		if d := auth.Decide(ctx, p, access.Update, access.Dashboard); !d.Allowed {
			return Layout{}, &store.DeniedError{Decision: d}
		}
		if err := roleExists(ctx, role); err != nil {
			return Layout{}, err
		}
		if problems := r.Check(ctx, p, &l); len(problems) > 0 {
			return Layout{}, store.NewInvalidError(problems)
		}
		key := defaultKey(role)
		if err := write(ctx, key, nil, p, l); err != nil {
			return Layout{}, err
		}
		ids := make([]string, len(l.Widgets))
		for i, w := range l.Widgets {
			ids[i] = w.Widget
		}
		data := map[string]any{"widgets": ids}
		if role != "" {
			data["role"] = string(role)
		}
		_, err := audit.Record(ctx, audit.Event{
			Event: audit.DashboardDefaultSaved, Subject: access.Dashboard, SubjectID: key, Data: data,
		}.Actor(p))
		return l, err
	})
}

// ResetDefault drops the default layout of role, so people with it see the
// site's default again, or, for "", the site's default, so people see
// Pannier's: permission, the delete and an audit event, in one transaction.
func ResetDefault(ctx context.Context, auth access.Authorizer, p access.Principal, role access.Role) error {
	return db.Transaction(ctx, func(ctx context.Context) error {
		if d := auth.Decide(ctx, p, access.Update, access.Dashboard); !d.Allowed {
			return &store.DeniedError{Decision: d}
		}
		key := defaultKey(role)
		n, err := db.Table(Table).WhereEq("id", key).Delete(ctx)
		if err != nil || n == 0 {
			return err
		}
		var data map[string]any
		if role != "" {
			data = map[string]any{"role": string(role)}
		}
		_, err = audit.Record(ctx, audit.Event{
			Event: audit.DashboardDefaultReset, Subject: access.Dashboard, SubjectID: key, Data: data,
		}.Actor(p))
		return err
	})
}

// roleExists checks that role, when not "", is a role people can have: the
// Public role has no dashboard, since nobody signs in with it.
func roleExists(ctx context.Context, role access.Role) error {
	if role == "" {
		return nil
	}
	if role != access.Public {
		_, err := accounts.FindRole(ctx, string(role))
		if err == nil || !errors.Is(err, store.ErrNotFound) {
			return err
		}
	}
	var problems i18n.Problems
	problems.Add("role", i18n.M("server.dashboard.unknownRole", "role", string(role)))
	return store.NewInvalidError(problems)
}

func write(ctx context.Context, key string, userID *string, p access.Principal, l Layout) error {
	if l.Widgets == nil {
		l.Widgets = []Placement{}
	}
	var user any
	if userID != nil {
		user = *userID
	}
	_, err := db.Table(Table).Upsert(ctx, []db.Values{{
		"id": key, "user_id": user, "layout": db.NewJSON(l),
		"updated_at": time.Now().UTC().Truncate(time.Microsecond), "updated_by": p.Name,
	}}, []string{"id"}, []string{"layout", "updated_at", "updated_by"})
	return err
}

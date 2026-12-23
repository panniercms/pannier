package accounts

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/model"
	lschema "go.laravel.com/schema"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/i18n"
	"github.com/panniercms/pannier/internal/brand"
	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/internal/version"
)

// RoleRecord is a role as stored. Administrators create and edit roles in
// the admin; users and tokens refer to a role by its name.
type RoleRecord struct {
	ID          string                              `json:"id" db:",uuid"`
	Name        string                              `json:"name"`
	Label       string                              `json:"label"`
	Description string                              `json:"description"`
	Super       bool                                `json:"super"`
	Permissions db.JSON[map[string][]access.Action] `json:"permissions"`
	// Locales limits the content locales the role may write (ADR 0029).
	Locales db.JSON[[]string] `json:"locales"`
	// Fields restricts single fields per collection (ADR 0043).
	Fields db.JSON[map[string]access.FieldRules] `json:"fields"`
	// RequireSecondFactor sends the role's people to set up two-step
	// sign-in (TOTP or a passkey) before anything else in the admin. Off
	// for every role unless someone turns it on (ADR 0038, note of
	// 2026-12-11). API tokens are not affected.
	RequireSecondFactor bool      `json:"require_second_factor"`
	CreatedAt           time.Time `json:"created_at"`
	UpdatedAt           time.Time `json:"updated_at"`
}

// TableName keeps roles in Pannier's own table.
func (RoleRecord) TableName() string { return brand.Table("roles") }

// Def returns the role as access sees it.
func (r RoleRecord) Def() access.RoleDef {
	return access.RoleDef{
		Name: access.Role(r.Name), Label: r.Label, Description: r.Description,
		Super: r.Super, Permissions: r.Permissions.V, Locales: r.Locales.V, Fields: r.Fields.V,
	}.Normalize()
}

func (r RoleRecord) snapshot() map[string]any {
	d := r.Def()
	out := map[string]any{
		"id": r.ID, "name": r.Name, "label": d.Label, "description": d.Description,
		"super": d.Super, "permissions": d.Permissions,
	}
	if len(d.Locales) > 0 {
		out["locales"] = d.Locales
	}
	if len(d.Fields) > 0 {
		out["fields"] = d.Fields
	}
	// Only when on, so the history of every role made before the setting
	// stays as it was.
	if r.RequireSecondFactor {
		out["require_second_factor"] = true
	}
	return out
}

// LoadPolicy reads every role from the database.
func LoadPolicy(ctx context.Context) (access.Policy, error) {
	records, err := model.Query[RoleRecord]().Get(ctx)
	if err != nil {
		return access.Policy{}, err
	}
	defs := make([]access.RoleDef, len(records))
	for i, r := range records {
		defs[i] = r.Def()
	}
	return access.NewPolicy(defs...), nil
}

// Authorizer decides with the roles stored in the database. It reads them
// for each decision, so a change made in the admin applies at once on every
// server.
type Authorizer struct{}

// Decide implements access.Authorizer.
func (Authorizer) Decide(ctx context.Context, p access.Principal, action access.Action, subject string) access.Decision {
	if p.Kind == access.System {
		return access.NewPolicy().Decide(ctx, p, action, subject)
	}
	policy, err := LoadPolicy(ctx)
	if err != nil {
		return access.Deny(i18n.M("server.access.rolesUnreadable"))
	}
	return policy.Decide(ctx, p, action, subject)
}

// DecideLocale implements access.LocaleAuthorizer with the stored roles.
func (Authorizer) DecideLocale(ctx context.Context, p access.Principal, action access.Action, subject string, locale access.ContentLocale) access.Decision {
	if p.Kind == access.System {
		return access.NewPolicy().DecideLocale(ctx, p, action, subject, locale)
	}
	policy, err := LoadPolicy(ctx)
	if err != nil {
		return access.Deny(i18n.M("server.access.rolesUnreadable"))
	}
	return policy.DecideLocale(ctx, p, action, subject, locale)
}

// RoleInput is what a role form or command sends.
type RoleInput struct {
	Name        string
	Label       string
	Description string
	Super       bool
	Permissions map[string][]access.Action
	// Locales limits the content locales the role may write; empty means
	// every one. UpdateRole keeps the role's locales when it is nil.
	Locales []string
	// Fields are the role's field rules (ADR 0043). UpdateRole keeps the
	// role's rules when it is nil; an empty map removes them. The caller
	// checks them against the collections (store.CheckRoleFields).
	Fields map[string]access.FieldRules
	// RequireSecondFactor turns "Require two-step sign-in" on or off;
	// UpdateRole keeps the role's setting when it is nil, and CreateRole
	// leaves it off.
	RequireSecondFactor *bool
}

var roleNamePattern = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,39}$`)

// ListRoles returns every role, super roles first, then by label.
func ListRoles(ctx context.Context) ([]RoleRecord, error) {
	return model.Query[RoleRecord]().OrderByDesc("super").OrderBy("label").Get(ctx)
}

// FindRole returns the role with the given name.
func FindRole(ctx context.Context, name string) (RoleRecord, error) {
	r, err := model.Query[RoleRecord]().WhereEq("name", name).First(ctx)
	if db.IsNotFound(err) {
		return RoleRecord{}, store.ErrNotFound
	}
	return r, err
}

// LockRole locks role name's row until the current transaction ends, so
// DeleteRole waits for it (or it for DeleteRole), and reports whether the
// role exists. Something made for a role, such as a calendar feed that
// reads as it, locks the role while it checks and stores it, so that the
// role's deletion, which removes what reads as it, sees it.
func LockRole(ctx context.Context, name string) (bool, error) {
	_, err := model.Query[RoleRecord]().WhereEq("name", name).LockForUpdate().First(ctx)
	if db.IsNotFound(err) {
		return false, nil
	}
	return err == nil, err
}

// RoleUsage counts the users with each role.
func RoleUsage(ctx context.Context) (map[string]int, error) {
	users, err := model.Query[User]().Get(ctx)
	if err != nil {
		return nil, err
	}
	counts := map[string]int{}
	for _, u := range users {
		counts[u.Role]++
	}
	return counts, nil
}

// CreateRole adds a role.
func CreateRole(ctx context.Context, actor access.Principal, in RoleInput) (RoleRecord, error) {
	in.Name = strings.TrimSpace(in.Name)
	errs := checkRole(access.Role(in.Name), in)
	if !roleNamePattern.MatchString(in.Name) {
		errs.Add("name", i18n.M("server.roles.nameFormat"))
	}
	return db.TransactionValue(ctx, func(ctx context.Context) (RoleRecord, error) {
		if _, err := FindRole(ctx, in.Name); err == nil {
			errs.Add("name", i18n.M("server.roles.nameTaken"))
		}
		if len(errs) > 0 {
			return RoleRecord{}, store.NewInvalidError(errs)
		}
		def := access.RoleDef{Name: access.Role(in.Name), Super: in.Super, Permissions: in.Permissions, Locales: in.Locales, Fields: in.Fields}.Normalize()
		r := RoleRecord{
			Name: in.Name, Label: strings.TrimSpace(in.Label), Description: strings.TrimSpace(in.Description),
			Super: def.Super, Permissions: db.NewJSON(def.Permissions), Locales: db.NewJSON(def.Locales), Fields: db.NewJSON(fieldsOrEmpty(def.Fields)),
			RequireSecondFactor: in.RequireSecondFactor != nil && *in.RequireSecondFactor,
		}
		if err := model.Create(ctx, &r); err != nil {
			return RoleRecord{}, err
		}
		changed := []string{"description", "label", "name", "permissions", "super"}
		if len(def.Locales) > 0 {
			changed = append(changed, "locales")
		}
		if len(def.Fields) > 0 {
			changed = append(changed, "fields")
		}
		if r.RequireSecondFactor {
			changed = append(changed, "require_second_factor")
		}
		slices.Sort(changed)
		_, err := version.Append(ctx, actor, r.TableName(), r.ID, version.Created, changed, r.snapshot())
		return r, err
	})
}

// DuplicateRole creates a copy of the role name through CreateRole: the
// same permissions, locales and description, the name followed by "-copy"
// (or "-copy-2" and so on, within the 40 characters a name may have) and
// the label copyLabel("", label), within its 80. A copy of the Public role
// is an ordinary role with the same reads, so it may be given to people.
// The caller checks that the actor's role covers it.
func DuplicateRole(ctx context.Context, actor access.Principal, name string, copyLabel func(locale, label string) string) (RoleRecord, error) {
	return db.TransactionValue(ctx, func(ctx context.Context) (RoleRecord, error) {
		r, err := FindRole(ctx, name)
		if err != nil {
			return RoleRecord{}, err
		}
		roles, err := ListRoles(ctx)
		if err != nil {
			return RoleRecord{}, err
		}
		taken := map[string]bool{}
		for _, other := range roles {
			taken[other.Name] = true
		}
		copyName := ""
		for n := 1; copyName == ""; n++ {
			suffix := "-copy"
			if n > 1 {
				suffix = fmt.Sprintf("-copy-%d", n)
			}
			base := r.Name
			if len(base)+len(suffix) > 40 {
				base = strings.TrimRight(base[:40-len(suffix)], "-_")
			}
			if !taken[base+suffix] {
				copyName = base + suffix
			}
		}
		d := r.Def()
		label := copyLabel("", d.Label)
		if len([]rune(label)) > 80 {
			overhead := len([]rune(copyLabel("", "")))
			label = copyLabel("", strings.TrimSpace(string([]rune(d.Label)[:max(1, 80-overhead)])))
		}
		return CreateRole(ctx, actor, RoleInput{
			Name: copyName, Label: label, Description: d.Description, Super: d.Super,
			Permissions: d.Permissions, Locales: d.Locales, Fields: d.Fields,
			RequireSecondFactor: &r.RequireSecondFactor,
		})
	})
}

// UpdateRole changes a role's label, description, super flag and
// permissions. Its name never changes, because users refer to it. The
// Public role keeps its label too, and holds only reads (see checkRole).
func UpdateRole(ctx context.Context, actor access.Principal, name string, in RoleInput) (RoleRecord, error) {
	errs := checkRole(access.Role(name), in)
	if access.Role(name) == access.Admin && !in.Super {
		errs.Add("super", i18n.M("server.roles.administratorSuper"))
	}
	if access.Role(name) == access.Public && strings.TrimSpace(in.Label) != access.PublicRole().Label {
		errs.Add("label", i18n.M("server.roles.publicLabel"))
	}
	if len(errs) > 0 {
		return RoleRecord{}, store.NewInvalidError(errs)
	}
	return db.TransactionValue(ctx, func(ctx context.Context) (RoleRecord, error) {
		r, err := FindRole(ctx, name)
		if err != nil {
			return RoleRecord{}, err
		}
		before := r.snapshot()
		if in.Locales == nil {
			// A form without the locales (the admin's, for a site in one
			// language) keeps them.
			in.Locales = r.Locales.V
		}
		if in.Fields == nil {
			in.Fields = r.Fields.V
		}
		def := access.RoleDef{Name: access.Role(name), Super: in.Super, Permissions: in.Permissions, Locales: in.Locales, Fields: in.Fields}.Normalize()
		r.Label, r.Description = strings.TrimSpace(in.Label), strings.TrimSpace(in.Description)
		r.Super, r.Permissions, r.Locales = def.Super, db.NewJSON(def.Permissions), db.NewJSON(def.Locales)
		r.Fields = db.NewJSON(fieldsOrEmpty(def.Fields))
		if in.RequireSecondFactor != nil {
			r.RequireSecondFactor = *in.RequireSecondFactor
		}
		after := r.snapshot()
		changed := changedKeys(before, after)
		if len(changed) == 0 {
			return r, nil
		}
		if err := model.Save(ctx, &r); err != nil {
			return RoleRecord{}, err
		}
		_, err = version.Append(ctx, actor, r.TableName(), r.ID, version.Updated, changed, after)
		return r, err
	})
}

// RemoveSubject takes subject out of every role that names it, each as a
// versioned role change, as deleting a form does with its submissions'
// subject (ADR 0034, section 11). Called in a transaction, it joins it.
func RemoveSubject(ctx context.Context, actor access.Principal, subject string) error {
	roles, err := ListRoles(ctx)
	if err != nil {
		return err
	}
	for _, r := range roles {
		if _, ok := r.Permissions.V[subject]; !ok {
			continue
		}
		before := r.snapshot()
		perms := maps.Clone(r.Permissions.V)
		delete(perms, subject)
		r.Permissions = db.NewJSON(perms)
		after := r.snapshot()
		if err := model.Save(ctx, &r); err != nil {
			return err
		}
		if _, err := version.Append(ctx, actor, r.TableName(), r.ID, version.Updated, changedKeys(before, after), after); err != nil {
			return err
		}
	}
	return nil
}

// DeleteRole removes a role that no user or token has.
func DeleteRole(ctx context.Context, actor access.Principal, name string) error {
	if access.Role(name) == access.Admin {
		return store.NewConflictError(i18n.M("server.roles.administratorUndeletable"))
	}
	if access.Role(name) == access.Public {
		return store.NewConflictError(i18n.M("server.roles.publicUndeletable"))
	}
	return db.Transaction(ctx, func(ctx context.Context) error {
		r, err := FindRole(ctx, name)
		if err != nil {
			return err
		}
		users, err := model.Query[User]().WhereEq("role", name).Count(ctx)
		if err != nil {
			return err
		}
		tokens, err := model.Query[Token]().WhereEq("role", name).Count(ctx)
		if err != nil {
			return err
		}
		if users+tokens > 0 {
			return store.NewConflictError(i18n.M("server.roles.inUse", "users", users, "tokens", tokens, "role", r.Label))
		}
		if err := model.Delete(ctx, &r); err != nil {
			return err
		}
		if _, err := version.Append(ctx, actor, r.TableName(), r.ID, version.Deleted, nil, r.snapshot()); err != nil {
			return err
		}
		for _, f := range roleDeleted {
			if err := f(ctx, actor, name); err != nil {
				return err
			}
		}
		return nil
	})
}

// roleDeleted are told, inside DeleteRole's transaction, that a role was
// deleted, so what belongs to it goes with it.
var roleDeleted []func(ctx context.Context, actor access.Principal, name string) error

// OnRoleDeleted has f told, inside DeleteRole's transaction, the name of
// each role deleted; an error undoes the deletion. The dashboard drops the
// role's default layout this way (ADR 0047). Call it from an init
// function: it is not safe while roles are being deleted.
func OnRoleDeleted(f func(ctx context.Context, actor access.Principal, name string) error) {
	roleDeleted = append(roleDeleted, f)
}

// checkRole validates a role's input. The Public role (name) may only
// read, only named collections and the media library, and is never super.
func checkRole(name access.Role, in RoleInput) i18n.Problems {
	var errs i18n.Problems
	label := strings.TrimSpace(in.Label)
	if label == "" {
		errs.Add("label", i18n.M("server.roles.labelRequired"))
	} else if len(label) > 80 {
		errs.Add("label", i18n.M("server.roles.labelTooLong"))
	}
	if len(in.Description) > 500 {
		errs.Add("description", i18n.M("server.roles.descriptionTooLong"))
	}
	for _, subject := range slices.Sorted(maps.Keys(in.Permissions)) {
		for _, a := range in.Permissions[subject] {
			// Own grants (ADR 0043) are for collections only.
			if _, own := access.Owned(a); own && strings.HasPrefix(subject, "@") {
				errs.Add("permissions", i18n.M("server.roles.ownSubject", "subject", access.SubjectText(subject)))
				break
			}
		}
	}
	for subject := range in.Permissions {
		if subject != access.AllCollections && subject != access.Users && subject != access.Roles && subject != access.Media && subject != access.Audit && subject != access.Mail && subject != access.Workflows && subject != access.Webhooks && subject != access.Calendars && subject != access.Jobs && subject != access.Releases && subject != access.Dashboard && subject != access.AI && !access.IsSubmissions(subject) && !access.IsRecordActions(subject) &&
			!regexp.MustCompile(`^[a-z][a-z0-9_]{0,62}$`).MatchString(subject) {
			errs.Add("permissions", i18n.M("server.roles.notCollection", "subject", subject))
		}
	}
	if name == access.Public {
		if in.Super {
			errs.Add("super", i18n.M("server.roles.publicSuper"))
		}
		for _, subject := range slices.Sorted(maps.Keys(in.Permissions)) {
			for _, a := range in.Permissions[subject] {
				if reason := access.PublicRefusal(a, subject); !reason.IsZero() && !slices.Contains(errs.Messages("permissions"), i18n.English(reason)) {
					errs.Add("permissions", reason)
				}
			}
		}
	}
	return errs
}

// NotAssignable returns why role cannot be given to a user or token, or
// the zero Message.
func NotAssignable(role access.Role) i18n.Message {
	if role == access.Public {
		return i18n.M("server.roles.publicNotAssignable")
	}
	return i18n.Message{}
}

// roleMigrations create the roles table with the default roles, and widen
// the role columns so role names can be up to 40 characters.
var roleMigrations = []db.Migration{
	{Name: "2026_12_08_000001_create_pannier_roles_table", Run: func(ctx context.Context) error {
		err := schemaCreateRoles(ctx)
		if err != nil {
			return err
		}
		for _, def := range access.DefaultRoles() {
			r := RoleRecord{
				Name: string(def.Name), Label: def.Label, Description: def.Description,
				Super: def.Super, Permissions: db.NewJSON(def.Normalize().Permissions),
			}
			if r.Permissions.V == nil {
				r.Permissions.V = map[string][]access.Action{}
			}
			if err := model.Create(ctx, &r); err != nil {
				return err
			}
		}
		return nil
	}},
	{Name: "2026_12_08_000002_widen_pannier_role_columns", Run: widenRoleColumns},
	{Name: "2026_12_08_000003_add_pannier_public_role", Run: addPublicRole},
	{Name: "2026_12_08_000004_grant_publish_and_preview", Run: grantPublishAndPreview},
	{Name: "2026_12_08_000071_record_pannier_role_versions", Run: recordRoleVersions},
	{Name: "2026_12_08_000090_add_locales_to_pannier_roles", Run: addRoleLocales},
	{Name: "2026_12_10_000500_add_fields_to_pannier_roles", Run: addRoleFields},
	{Name: "2026_12_11_000100_add_require_second_factor_to_pannier_roles", Run: addRoleRequireSecondFactor},
}

// addRoleRequireSecondFactor adds "Require two-step sign-in" (ADR 0038,
// note of 2026-12-11), off for every role: nothing changes for a site
// until someone turns it on.
func addRoleRequireSecondFactor(ctx context.Context) error {
	table := RoleRecord{}.TableName()
	has, err := lschema.HasColumn(ctx, table, "require_second_factor")
	if err != nil || has {
		return err
	}
	return lschema.Alter(ctx, table, func(t *lschema.Blueprint) { t.Boolean("require_second_factor").Default(false) })
}

// addRoleFields adds the roles' field rules (ADR 0043); every existing role
// restricts no field.
func addRoleFields(ctx context.Context) error {
	table := RoleRecord{}.TableName()
	has, err := lschema.HasColumn(ctx, table, "fields")
	if err != nil {
		return err
	}
	if !has {
		if err := lschema.Alter(ctx, table, func(t *lschema.Blueprint) { t.JSON("fields").Nullable() }); err != nil {
			return err
		}
	}
	_, err = db.Table(table).WhereNull("fields").Update(ctx, db.Values{"fields": db.NewJSON(map[string]access.FieldRules{})})
	return err
}

// fieldsOrEmpty stores no rules as an empty object, not NULL.
func fieldsOrEmpty(fields map[string]access.FieldRules) map[string]access.FieldRules {
	if fields == nil {
		return map[string]access.FieldRules{}
	}
	return fields
}

// addRoleLocales adds the content locales a role may write (ADR 0029);
// every existing role may write every locale.
func addRoleLocales(ctx context.Context) error {
	table := RoleRecord{}.TableName()
	has, err := lschema.HasColumn(ctx, table, "locales")
	if err != nil {
		return err
	}
	if !has {
		if err := lschema.Alter(ctx, table, func(t *lschema.Blueprint) { t.JSON("locales").Nullable() }); err != nil {
			return err
		}
	}
	// Existing roles get an empty list, not NULL, which a role cannot be
	// read from.
	_, err = db.Table(table).WhereNull("locales").Update(ctx, db.Values{"locales": db.NewJSON([]string{})})
	return err
}

// migrationActor is the author of the changes migrations make to roles. A
// migration that changes a role records a version as this actor in its own
// transaction (ADR 0031), so the history of a role explains every change.
var migrationActor = access.SystemPrincipal(brand.Name + " upgrade")

// recordRoleVersions gives a version to every role whose history does not
// end in the role as it is stored: the built-in roles, which the migrations
// above created without one, and roles that grantPublishAndPreview changed
// before it recorded versions. A role with no history gets a "create"
// version, and one whose last version differs gets an "update" listing the
// fields that differ. What a migration changed before it recorded versions
// cannot be told apart from edits made outside Pannier, so the version only
// shows the role as it is now.
func recordRoleVersions(ctx context.Context) error {
	roles, err := model.Query[RoleRecord]().OrderBy("name").Get(ctx)
	if err != nil {
		return err
	}
	for _, r := range roles {
		history, err := version.List(ctx, r.TableName(), r.ID)
		if err != nil {
			return err
		}
		now, err := asStored(r.snapshot())
		if err != nil {
			return err
		}
		if len(history) == 0 {
			changed := []string{"description", "label", "name", "permissions", "super"}
			if _, err := version.Append(ctx, migrationActor, r.TableName(), r.ID, version.Created, changed, r.snapshot()); err != nil {
				return err
			}
			continue
		}
		if changed := changedKeys(history[0].Snapshot, now); len(changed) > 0 {
			if _, err := version.Append(ctx, migrationActor, r.TableName(), r.ID, version.Updated, changed, r.snapshot()); err != nil {
				return err
			}
		}
	}
	return nil
}

// asStored returns a snapshot as a version stores it, after a JSON round
// trip, so it compares equal to one read back.
func asStored(snapshot map[string]any) (map[string]any, error) {
	b, err := json.Marshal(snapshot)
	if err != nil {
		return nil, err
	}
	var out map[string]any
	return out, json.Unmarshal(b, &out)
}

// grantPublishAndPreview keeps every role doing what it did before drafts
// (ADR 0024): saving used to publish, so a role that may update a
// collection may now publish it, and a role that may read a collection may
// read its drafts, except the Public role, which never may. Only
// collections and "*" are changed, not users, roles or the media library.
func grantPublishAndPreview(ctx context.Context) error {
	roles, err := model.Query[RoleRecord]().Get(ctx)
	if err != nil {
		return err
	}
	for _, r := range roles {
		perms := map[string][]access.Action{}
		changed := false
		for subject, actions := range r.Permissions.V {
			actions = slices.Clone(actions)
			if subject == access.AllCollections || !strings.HasPrefix(subject, "@") {
				if slices.Contains(actions, access.Update) && !slices.Contains(actions, access.Publish) {
					actions, changed = append(actions, access.Publish), true
				}
				if access.Role(r.Name) != access.Public && slices.Contains(actions, access.Read) && !slices.Contains(actions, access.Preview) {
					actions, changed = append(actions, access.Preview), true
				}
			}
			perms[subject] = actions
		}
		if !changed {
			continue
		}
		def := access.RoleDef{Name: access.Role(r.Name), Super: r.Super, Permissions: perms}.Normalize()
		r.Permissions = db.NewJSON(def.Permissions)
		if err := model.Save(ctx, &r); err != nil {
			return err
		}
		if _, err := version.Append(ctx, migrationActor, r.TableName(), r.ID, version.Updated, []string{"permissions"}, r.snapshot()); err != nil {
			return err
		}
	}
	return nil
}

// addPublicRole creates the Public role with no permissions, so nothing
// becomes public on upgrade.
func addPublicRole(ctx context.Context) error {
	if _, err := FindRole(ctx, string(access.Public)); err == nil {
		return nil
	}
	def := access.PublicRole()
	return model.Create(ctx, &RoleRecord{
		Name: string(def.Name), Label: def.Label, Description: def.Description,
		Permissions: db.NewJSON(map[string][]access.Action{}),
	})
}

func changedKeys(before, after map[string]any) []string {
	var changed []string
	for _, k := range []string{"description", "email", "fields", "label", "language", "locales", "name", "permissions", "require_second_factor", "role", "super"} {
		if fmt.Sprint(before[k]) != fmt.Sprint(after[k]) {
			changed = append(changed, k)
		}
	}
	return changed
}

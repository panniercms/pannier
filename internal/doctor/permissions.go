package doctor

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"go.laravel.com/db"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/i18n"
	"github.com/panniercms/pannier/internal/accounts"
	"github.com/panniercms/pannier/internal/brand"
	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/schema"
)

// Permissions reports field rules that name collections or fields that
// are no longer there, or that the collections refuse now (ADR 0043: "after
// a schema change, reported, not dropped"), and records nobody owns in a
// collection where a role holds own grants, which such roles cannot reach.
func Permissions(e *Env) []Result {
	if e.Reach() != nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(e.Ctx, 4*e.Wait)
	defer cancel()
	policy, err := accounts.LoadPolicy(ctx)
	if err != nil {
		return []Result{Warn("permissions", "could not read the roles: "+err.Error(), "run `"+brand.Slug+":migrate`, then run this command again")}
	}
	results := fieldRuleResults(e.Store, policy)
	results = append(results, ownerlessResults(ctx, e.Store, policy)...)
	if len(results) == 0 {
		return []Result{OK("permissions", "every field rule names a field, and every collection with own grants has an owner for each record")}
	}
	return results
}

// fieldRuleResults checks each role's field rules against the collections.
func fieldRuleResults(st *store.Store, policy access.Policy) []Result {
	var results []Result
	for _, role := range policy.Roles() {
		if len(role.Fields) == 0 {
			continue
		}
		problems := st.CheckRoleFields(access.RoleDef{Name: role.Name, Label: role.Label, Permissions: role.Permissions, Fields: role.Fields})
		for _, fm := range problems {
			if fm.Field != "fields" {
				continue
			}
			label := role.Label
			if label == "" {
				label = string(role.Name)
			}
			results = append(results, Warn("role "+label, i18n.English(fm.Message),
				"open the role under Roles and set the rule again on the field's current name, or remove it; a rule on a renamed field's old name applies only while RenamedFrom names it"))
		}
	}
	return results
}

// ownerlessResults counts the records without an owner in each collection
// where a role reaches only its own records with some action.
func ownerlessResults(ctx context.Context, st *store.Store, policy access.Policy) []Result {
	var results []Result
	for _, c := range st.Registry().Collections() {
		if c.Single {
			continue
		}
		var roles []string
		for _, role := range policy.Roles() {
			if slices.ContainsFunc(access.OwnActions, func(a access.Action) bool { return role.Reaches(a, c.Name) == access.ReachOwn }) {
				roles = append(roles, role.Label)
			}
		}
		if len(roles) == 0 {
			continue
		}
		n, err := db.Table(c.Name).WhereNull(schema.OwnerKey).Count(ctx)
		if err != nil {
			results = append(results, Warn("owners of "+c.Name, "could not count the records without an owner: "+err.Error(), "run `"+brand.Slug+":migrate`"))
			continue
		}
		if n == 0 {
			continue
		}
		results = append(results, Warn("owners of "+c.Name,
			fmt.Sprintf("%d %s have no owner, so %s, which reach their own records only, cannot reach them", n, c.Name, strings.Join(roles, ", ")),
			"give them an owner with Transfer records… on a user's menu, or `"+brand.Slug+":user <email> --transfer-records <to>`, if they should be someone's"))
	}
	return results
}

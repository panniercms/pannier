package content

import (
	"context"

	"github.com/panniercms/pannier/access"
)

// SiteRules adds this site's own rules to the roles (ADR 0043, section 3).
// The roles still decide everything they decide, field rules and own
// records included; an application's rules can only take more away, on
// every path the roles' rules take (the admin, the API, agents, webhooks).
//
// Here, columnists write articles, but the date an article shows is the
// editors' to set: it is read-only for them. The admin says why beside it
// ("This site's own rules let you read Date but not change it.").
type SiteRules struct{ access.Authorizer }

// DecideFields implements access.FieldAuthorizer.
func (SiteRules) DecideFields(_ context.Context, p access.Principal, subject string) access.FieldRules {
	if subject == Articles.Name && p.Role == "columnist" {
		return access.FieldRules{"date": access.FieldReadOnly}
	}
	return nil
}

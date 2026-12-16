package access

import (
	"context"

	"github.com/panniercms/pannier/schema"
)

// Rules of an application (ADR 0043, section 3). The roles' field rules and
// own grants live in role data, and the store always applies them, whatever
// authorizer an application installs. An application's Authorizer may also
// implement FieldAuthorizer and RecordAuthorizer to restrict more: the store
// applies its rules on top of the roles', and both must allow. Neither can
// widen what the roles give.

// FieldAuthorizer restricts fields beyond the roles. Restrictions only add
// up: a field the roles make read-only stays read-only whatever DecideFields
// says, and a field DecideFields hides is hidden whatever the roles say.
//
// The store asks it once per collection per call, for every principal but
// the system, with the collection's name as subject. The paths are those of
// RoleDef.Fields ("slug", "sections.caption", "body.quote.source"). Nil
// rules restrict nothing.
type FieldAuthorizer interface {
	DecideFields(ctx context.Context, p Principal, subject string) FieldRules
}

// RecordAuthorizer narrows an action to some records. The rule uses
// schema's rule language over the record's fields and system fields (id,
// _owner; "$me" stands for the principal's user as an owner reference); nil
// means every record. It is consulted when Decide allows the action, and
// when Decide refuses it but the role holds the action :own; the store then
// requires both the own rule and this one.
//
// The store asks it for read, update, delete, publish and preview on a
// collection, for every principal but the system. A refusing Decision
// refuses the action on every record, with its reason; an allowing one
// carries the reason a record outside the rule is refused with (a 403 when
// the principal may read that record, else a 404, as for own records).
//
// The rule may only name fields records can be filtered by, with their
// filter operators: the store compiles it to SQL for lists and counts and
// evaluates it in Go for one record, so the two cannot disagree. A rule it
// cannot compile fails the call with an error that names it.
type RecordAuthorizer interface {
	DecideRecords(ctx context.Context, p Principal, action Action, subject string) (*schema.Rule, Decision)
}

// Unrestricted is the decision of a RecordAuthorizer that does not narrow
// an action: every record, allowed. Wrappers that forward to an authorizer
// without rules of its own return it.
var Unrestricted = Decision{Allowed: true}

// appRules forwards the optional interfaces of an authorizer: its own rules
// when it implements them, none otherwise. Scoped embeds it, so one wrapper
// carries every combination (ADR 0043: "one internal wrapper that
// type-asserts each optional interface").
type appRules struct{ inner Authorizer }

// DecideFields returns the inner authorizer's field rules, or nil.
func (a appRules) DecideFields(ctx context.Context, p Principal, subject string) FieldRules {
	if fa, ok := a.inner.(FieldAuthorizer); ok {
		return fa.DecideFields(ctx, p, subject)
	}
	return nil
}

// DecideRecords returns the inner authorizer's record rule, or every
// record.
func (a appRules) DecideRecords(ctx context.Context, p Principal, action Action, subject string) (*schema.Rule, Decision) {
	if ra, ok := a.inner.(RecordAuthorizer); ok {
		return ra.DecideRecords(ctx, p, action, subject)
	}
	return nil, Unrestricted
}

// MergeFields returns the most restricted state of each path of a and b.
func MergeFields(a, b FieldRules) FieldRules {
	if len(b) == 0 {
		return a
	}
	out := FieldRules{}
	for path, state := range a {
		out[path] = state
	}
	for path, state := range b {
		if state.rank() > out[path].rank() {
			out[path] = state
		}
	}
	return out
}

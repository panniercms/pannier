package access

import (
	"context"
	"slices"

	"github.com/panniercms/pannier/i18n"
)

// Scopes narrow what a token may do below its role (ADR 0031, phase 2).
// They have the role matrix's shape: subjects mapped to actions, with
// AllCollections standing for every collection and the media library. A
// token with scopes may do what its role, its scopes and its user all
// allow; a token without them may do what its role allows.
//
// Scopes never widen anything: a scope the role does not grant gives
// nothing.
type Scopes struct {
	Permissions map[string][]Action `json:"permissions"`
	// Agent marks an agent token's scopes (ADR 0039): the private fields
	// of every collection are hidden from it, as from a visitor, unless
	// Private names the collection or holds AllCollections.
	Agent   bool     `json:"agent,omitempty"`
	Private []string `json:"private,omitempty"`
}

// HidesPrivate reports whether the scopes hide subject's private fields:
// an agent token's do, unless it was given them.
func (s *Scopes) HidesPrivate(subject string) bool {
	return s != nil && s.Agent && !slices.Contains(s.Private, AllCollections) && !slices.Contains(s.Private, subject)
}

// Allows reports whether the scopes include action on subject. Nil scopes
// include everything.
func (s *Scopes) Allows(action Action, subject string) bool {
	if s == nil {
		return true
	}
	return RoleDef{Permissions: s.Permissions}.Allows(action, subject)
}

// NormalizeScopes sorts and de-duplicates scopes and drops unknown actions
// and empty subjects, as roles are normalised. Nil stays nil.
func NormalizeScopes(permissions map[string][]Action) map[string][]Action {
	if permissions == nil {
		return nil
	}
	clean := RoleDef{Permissions: permissions}.Normalize().Permissions
	if clean == nil {
		clean = map[string][]Action{}
	}
	return clean
}

// Scoped wraps an Authorizer so that a principal's Scopes narrow every
// decision it allows. It forwards the authorizer's LocaleAuthorizer, and
// always implements FieldAuthorizer and RecordAuthorizer, with the
// authorizer's rules when it has them and none otherwise. The store wraps its authorizer with it, an
// application's own included, so a scoped token never does more than its
// scopes whatever the authorizer says.
//
// A read the scopes leave out is still allowed when the Public role allows
// it, as for a guest: sending a token never shows less than sending none.
func Scoped(a Authorizer) Authorizer {
	switch a.(type) {
	case scoped, scopedLocale:
		return a
	}
	s := scoped{inner: a, appRules: appRules{inner: a}}
	if la, ok := a.(LocaleAuthorizer); ok {
		return scopedLocale{scoped: s, locales: la}
	}
	return s
}

// scoped forwards the inner authorizer's field and record rules (ADR 0043)
// through appRules: scopes narrow actions, not fields or records.
type scoped struct {
	inner Authorizer
	appRules
}

func (a scoped) Decide(ctx context.Context, p Principal, action Action, subject string) Decision {
	d := a.inner.Decide(ctx, p, action, subject)
	if d.Allowed && p.Scopes.HidesPrivate(subject) {
		d.HidePrivate = true
	}
	if !d.Allowed || d.ViaPublic || p.Scopes.Allows(action, subject) {
		return d
	}
	if action == Read {
		if public := a.inner.Decide(ctx, GuestPrincipal(), Read, subject); public.Allowed {
			public.ViaPublic = true
			return public
		}
	}
	return Deny(i18n.M("server.access.scopeDenied", "token", p.describe(), "action", ActionText(action), "subject", SubjectText(subject)))
}

// scopedLocale is scoped for an authorizer that also decides locales.
// Scopes do not name locales, so DecideLocale is the inner one's.
type scopedLocale struct {
	scoped
	locales LocaleAuthorizer
}

func (a scopedLocale) DecideLocale(ctx context.Context, p Principal, action Action, subject string, locale ContentLocale) Decision {
	return a.locales.DecideLocale(ctx, p, action, subject, locale)
}

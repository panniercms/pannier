package accounts

import (
	"context"
	"errors"

	"go.laravel.com/db"
	"go.laravel.com/model"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/i18n"
	"github.com/panniercms/pannier/internal/store"
)

// Requiring a second factor per role (ADR 0038, note of 2026-12-11). A
// role's "Require two-step sign-in" is off unless someone turns it on.
// When it is on, a person of that role with neither TOTP nor a passkey is
// sent to set one up after their password, before anything else in the
// admin, and may not remove their last one themselves. An administrator
// may still remove it for them (a lost phone): they are then sent to set
// one up again at their next request. API tokens are a separate credential
// and are not affected; service accounts never sign in and are not either.

// RoleRequiresSecondFactor reports whether the role named role requires
// two-step sign-in. A role that is gone requires nothing.
func RoleRequiresSecondFactor(ctx context.Context, role string) (bool, error) {
	r, err := FindRole(ctx, role)
	if errors.Is(err, store.ErrNotFound) {
		return false, nil
	}
	return err == nil && r.RequireSecondFactor, err
}

// HasAnyFactor reports whether the user has TOTP turned on or at least one
// passkey: either is a second factor (a passkey is two on its own).
func HasAnyFactor(ctx context.Context, userID string) (bool, error) {
	totp, err := HasSecondFactor(ctx, userID)
	if err != nil || totp {
		return totp, err
	}
	n, err := CountPasskeys(ctx, userID)
	return n > 0, err
}

// MissingSecondFactor reports whether u's role requires two-step sign-in
// and u has no second factor yet, so u must set one up first.
func MissingSecondFactor(ctx context.Context, u User) (bool, error) {
	if u.IsService() {
		return false, nil
	}
	required, err := RoleRequiresSecondFactor(ctx, u.Role)
	if err != nil || !required {
		return false, err
	}
	has, err := HasAnyFactor(ctx, u.ID)
	return !has, err
}

// CountWithoutSecondFactor counts the active people with the role named
// role who have no second factor yet: those that turning the requirement
// on sends to set one up.
func CountWithoutSecondFactor(ctx context.Context, role string) (int, error) {
	without, err := WithoutSecondFactor(ctx)
	n := 0
	for _, r := range without {
		if r == role {
			n++
		}
	}
	return n, err
}

// WithoutSecondFactor returns the active people who have neither TOTP nor
// a passkey, as their ID to their role. Service accounts are left out:
// they never sign in.
func WithoutSecondFactor(ctx context.Context) (map[string]string, error) {
	users, err := model.Query[User]().WhereNull("deactivated_at").Get(ctx)
	if err != nil {
		return nil, err
	}
	with := map[string]bool{}
	ids, err := db.Table(FactorsTable).WhereNotNull("confirmed_at").WhereNotNull("totp_secret").Pluck[string](ctx, "user_id")
	if err != nil {
		return nil, err
	}
	for _, id := range ids {
		with[id] = true
	}
	ids, err = db.Table(Passkey{}.TableName()).Pluck[string](ctx, "user_id")
	if err != nil {
		return nil, err
	}
	for _, id := range ids {
		with[id] = true
	}
	out := map[string]string{}
	for _, u := range users {
		if !with[u.ID] && !u.IsService() {
			out[u.ID] = u.Role
		}
	}
	return out, nil
}

// keepRequiredFactor refuses, inside the caller's transaction, to let u
// remove their own last second factor while their role requires one.
// remaining says whether u keeps another factor after the removal. An
// administrator removing it for u (a lost phone) is not refused: u is sent
// to set one up again.
func keepRequiredFactor(ctx context.Context, actor access.Principal, u User, remaining bool) error {
	if remaining || actor.Kind != access.User || actor.ID != u.ID || u.IsService() {
		return nil
	}
	required, err := RoleRequiresSecondFactor(ctx, u.Role)
	if err != nil || !required {
		return err
	}
	label := u.Role
	if r, err := FindRole(ctx, u.Role); err == nil {
		label = r.Label
	}
	return store.NewConflictError(i18n.M("server.totp.required", "role", label))
}

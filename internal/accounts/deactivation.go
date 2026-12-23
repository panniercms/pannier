package accounts

import (
	"context"
	"strconv"
	"time"

	"go.laravel.com/config"
	"go.laravel.com/db"
	"go.laravel.com/event"
	"go.laravel.com/model"
	"go.laravel.com/session"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/i18n"
	"github.com/panniercms/pannier/internal/audit"
	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/internal/version"
)

// Deactivation and signing out everywhere (ADR 0038, sections 4 and 5).
//
// A deactivated user keeps their row, their name on everything they did,
// their email address, their role and their tokens, but cannot sign in, and
// their sessions and tokens stop at once. Reactivating them gives it all
// back except their sessions: they sign in again.
//
// Signing out everywhere works with every session driver, the default
// cookie driver included, whose sessions the server cannot list or delete:
// each sign-in stamps the session with the user's session epoch, signing
// out everywhere increments the epoch and clears the "remember me" token,
// and the admin's middleware ends every session whose stamp is older
// (CheckSession).

// UserDeactivated is dispatched, as a Laravel Go event, after a user is
// deactivated, and UserReactivated after one is reactivated. They carry the
// user's ID only, so an application can sync a directory or a CRM. The
// pannier package exports them as pannier.UserDeactivated and
// pannier.UserReactivated.
type UserDeactivated struct{ UserID string }

// UserReactivated: see UserDeactivated.
type UserReactivated struct{ UserID string }

// SessionEpochKey is the session key that holds the session epoch the
// session was signed in under, written as decimal text so every session
// driver keeps it as it was put.
const SessionEpochKey = "pannier.epoch"

// DeactivateUser deactivates a user: they cannot sign in, every session and
// "remember me" cookie of theirs ends on its next request, and their API
// tokens and schedules stop, until they are reactivated. Their tokens are
// kept. It refuses to deactivate the actor themselves, and the last active
// administrator. A user already deactivated is returned as they are.
func DeactivateUser(ctx context.Context, actor access.Principal, id string) (User, error) {
	return db.TransactionValue(ctx, func(ctx context.Context) (User, error) {
		u, err := lockUsers(ctx, id)
		if err != nil {
			return User{}, err
		}
		if actor.Kind == access.User && actor.ID == u.ID {
			return User{}, store.NewConflictError(i18n.M("server.users.deactivateSelf"))
		}
		if !u.Active() {
			return u, nil
		}
		if err := keepAnAdministrator(ctx, actor, u, ""); err != nil {
			return User{}, err
		}
		now := time.Now().UTC()
		// The epoch and the cleared remember token end every session and
		// "remember me" cookie at once, as signing out everywhere does.
		if err := model.Update(ctx, &u, db.Values{
			"deactivated_at": now, "session_epoch": db.Raw("session_epoch + 1"), "remember_token": nil,
		}); err != nil {
			return User{}, err
		}
		if _, err := version.Append(ctx, actor, u.TableName(), u.ID, version.Updated, []string{"deactivated"}, u.snapshot()); err != nil {
			return User{}, err
		}
		// Their pending reset links stop working, and the invites they sent
		// are revoked (ADR 0038, section 4).
		if err := revokeLinksOf(ctx, u.ID); err != nil {
			return User{}, err
		}
		return u, dispatch(ctx, UserDeactivated{UserID: u.ID})
	})
}

// ReactivateUser reactivates a deactivated user. It does not sign them in
// or reset anything: they sign in with their password, and their API
// tokens work again. A user who is active is returned as they are.
func ReactivateUser(ctx context.Context, actor access.Principal, id string) (User, error) {
	return db.TransactionValue(ctx, func(ctx context.Context) (User, error) {
		u, err := findForUpdate(ctx, id)
		if err != nil {
			return User{}, err
		}
		if u.Active() {
			return u, nil
		}
		if err := model.Update(ctx, &u, db.Values{"deactivated_at": nil}); err != nil {
			return User{}, err
		}
		if _, err := version.Append(ctx, actor, u.TableName(), u.ID, version.Updated, []string{"deactivated"}, u.snapshot()); err != nil {
			return User{}, err
		}
		return u, dispatch(ctx, UserReactivated{UserID: u.ID})
	})
}

// SignOutEverywhere ends every session and "remember me" cookie of the
// user: it increments their session epoch and clears their remember token in
// one update, and records auth.signed_out_everywhere with the actor. API
// tokens are left alone: they are for programs, not devices.
//
// exceptCurrent says the user is signing out their other devices from this
// one; the caller then stamps the current session with the returned user's
// new epoch (StampSession), so it stays signed in.
func SignOutEverywhere(ctx context.Context, actor access.Principal, id string, exceptCurrent bool) (User, error) {
	return db.TransactionValue(ctx, func(ctx context.Context) (User, error) {
		u, err := findForUpdate(ctx, id)
		if err != nil {
			return User{}, err
		}
		if err := model.Update(ctx, &u, db.Values{"session_epoch": db.Raw("session_epoch + 1"), "remember_token": nil}); err != nil {
			return User{}, err
		}
		// Not a version: the epoch is not something anyone reads "as it
		// was", and it is not in the user's snapshot (ADR 0038).
		_, err = audit.Record(ctx, audit.Event{
			Event: audit.SignedOutEverywhere, Subject: u.TableName(), SubjectID: u.ID,
			Data: map[string]any{"title": u.Name, "except_current": exceptCurrent},
		}.Actor(actor))
		return u, err
	})
}

// StampSession records in s that it is signed in as u under u's current
// session epoch. Every sign-in Pannier performs calls it after auth.Login.
func StampSession(s *session.Session, u *User) {
	s.Put(SessionEpochKey, strconv.FormatInt(u.SessionEpoch, 10))
}

// CheckSession reports whether s, signed in as u, may go on: u is active
// and the session was signed in under u's current session epoch. A session
// without a stamp is stamped and accepted: it was either just restored from
// a "remember me" cookie, which must have been issued after the last sign
// out everywhere since that clears the remember token, or started before
// the release that added the epoch (ADR 0038, section 5). The caller ends a
// session that may not go on.
func CheckSession(s *session.Session, u *User) bool {
	if !u.Active() {
		return false
	}
	stamp, ok := s.Value[string](SessionEpochKey)
	if !ok {
		StampSession(s, u)
		return true
	}
	return stamp == strconv.FormatInt(u.SessionEpoch, 10)
}

// DeactivatedError is a refusal to act for a deactivated user, such as in
// the local API (ADR 0030) for a request whose signed-in user was
// deactivated.
func DeactivatedError(u User) *store.DeniedError {
	return &store.DeniedError{Decision: access.Deny(i18n.M("server.users.isDeactivated", "user", u.Name))}
}

// dispatch dispatches e to the application's listeners after the
// transaction commits. A context without an application, as when a program
// or a test calls the package with a bare database connection, has none.
func dispatch(ctx context.Context, e any) error {
	if !hasApp(ctx) {
		return nil
	}
	return event.Dispatch(ctx, e)
}

func hasApp(ctx context.Context) (ok bool) {
	defer func() {
		if recover() != nil {
			ok = false
		}
	}()
	_ = config.From(ctx)
	return true
}

// UserStatus is a filter of the Users list (ADR 0038): active users,
// people invited who have not accepted yet, and deactivated users.
type UserStatus string

// The statuses, in the order the Users list shows them.
const (
	StatusActive      UserStatus = "active"
	StatusInvited     UserStatus = "invited"
	StatusDeactivated UserStatus = "deactivated"
)

// UserStatuses lists the statuses of users, in the order the Users list
// shows them. Invited lists pending invites (PendingInvites), not users.
var UserStatuses = []UserStatus{StatusActive, StatusInvited, StatusDeactivated}

// ListUsersWith returns the users with a status, by name.
func ListUsersWith(ctx context.Context, status UserStatus) ([]User, error) {
	q := model.Query[User]()
	if status == StatusDeactivated {
		q = q.WhereNotNull("deactivated_at")
	} else {
		q = q.WhereNull("deactivated_at")
	}
	return q.OrderBy("name").Get(ctx)
}

// CountUsersByStatus returns how many users have each status.
func CountUsersByStatus(ctx context.Context) (map[UserStatus]int, error) {
	deactivated, err := model.Query[User]().WhereNotNull("deactivated_at").Count(ctx)
	if err != nil {
		return nil, err
	}
	all, err := CountUsers(ctx)
	if err != nil {
		return nil, err
	}
	invited, err := countPendingInvites(ctx)
	if err != nil {
		return nil, err
	}
	return map[UserStatus]int{StatusActive: all - deactivated, StatusInvited: invited, StatusDeactivated: deactivated}, nil
}

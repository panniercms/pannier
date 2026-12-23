// Package accounts holds the people and API tokens that may use Pannier.
//
// Users sign in to the admin with Laravel Go's session authentication.
// Programs call the REST API with tokens. Both become an access.Principal,
// which is what the store checks and what version records name as the
// author of a change.
package accounts

import (
	"context"
	"errors"
	"net/mail"
	"slices"
	"strings"
	"time"

	"go.laravel.com/auth"
	"go.laravel.com/db"
	"go.laravel.com/hash"
	"go.laravel.com/model"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/i18n"
	"github.com/panniercms/pannier/internal/brand"
	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/internal/version"
)

// User is a person who signs in to the admin. It implements Laravel Go's
// auth.Authenticatable (AuthIdentifier, AuthPassword, AuthRememberToken).
type User struct {
	ID    string `json:"id" db:",uuid"`
	Name  string `json:"name"`
	Email string `json:"email"`
	Role  string `json:"role"`
	// Kind is KindPerson, or KindService for a service account (ADR
	// 0031): a user that cannot sign in and exists to own API tokens.
	Kind string `json:"kind"`
	// Language is the admin language the user chose (ADR 0036), a tag
	// from the admin's language registry, or nil for "Automatic".
	Language      *string `json:"language"`
	Password      string  `json:"-"`
	RememberToken *string `json:"-"`
	// DeactivatedAt is when the user was deactivated (ADR 0038), or nil
	// for an active user. A deactivated user cannot sign in, their
	// sessions end and their tokens stop, until they are reactivated.
	DeactivatedAt *time.Time `json:"deactivated_at"`
	// SessionEpoch goes up each time the user is signed out everywhere.
	// A session stamped with an older one ends on its next request (ADR
	// 0038, section 5). It is not in the user's snapshot.
	SessionEpoch int64     `json:"-"`
	CreatedAt    time.Time `json:"created_at"`
	UpdatedAt    time.Time `json:"updated_at"`
}

// Active reports whether the user is not deactivated.
func (u User) Active() bool { return u.DeactivatedAt == nil }

// The kinds of user (ADR 0031, phase 2).
const (
	// KindPerson is someone who signs in to the admin.
	KindPerson = "person"
	// KindService is a service account: it has no password, cannot sign
	// in, and owns tokens for programs, so they survive people leaving.
	KindService = "service"
)

// IsService reports whether the user is a service account.
func (u User) IsService() bool { return u.Kind == KindService }

// serviceEmailDomain ends the address Pannier gives a service account
// created without one. The column is unique and required, and .invalid is
// a top-level domain reserved never to resolve (RFC 2606), so no mail can
// reach it.
const serviceEmailDomain = "@service.invalid"

// ContactEmail is the user's email address, or "" for a service account
// created without one.
func (u User) ContactEmail() string {
	if u.IsService() && strings.HasSuffix(u.Email, serviceEmailDomain) {
		return ""
	}
	return u.Email
}

// TableName keeps Pannier's users apart from an application's own users
// table.
func (User) TableName() string { return brand.Table("users") }

// AuthIdentifier is the user's ID, the text sessions and remember cookies
// already hold, so existing sign-ins keep matching.
func (u User) AuthIdentifier() string { return u.ID }

// AuthPassword is the user's password hash.
func (u User) AuthPassword() string { return u.Password }

// AuthRememberToken is the user's "remember me" token, or "".
func (u User) AuthRememberToken() string {
	if u.RememberToken == nil {
		return ""
	}
	return *u.RememberToken
}

// Principal returns the user as the actor of a request.
func (u *User) Principal() access.Principal {
	return access.Principal{Kind: access.User, ID: u.ID, Name: u.Name, Role: access.Role(u.Role)}
}

// Current returns the signed-in user of the request in ctx, or nil.
func Current(ctx context.Context) *User {
	return auth.User[User](ctx)
}

// NewUser describes a user to create. An empty Language is "Automatic".
type NewUser struct {
	Name     string
	Email    string
	Password string
	Role     access.Role
	Language string
}

// UserChanges describes a change to a user. An empty Password keeps the
// current one. A nil Language keeps the current one, and an empty one
// sets "Automatic". The caller checks that a language is one the admin
// offers (ADR 0036); this package checks only its length.
type UserChanges struct {
	Name     string
	Email    string
	Password string
	Role     access.Role
	Language *string
}

// MaxLanguageLength is the longest language tag a user's language column
// holds.
const MaxLanguageLength = 35

// ErrEmailTaken is returned when another user already has the email address.
var ErrEmailTaken = errors.New("accounts: a user with this email address already exists")

// MinPasswordLength is the shortest password Pannier accepts.
const MinPasswordLength = 12

func (u User) snapshot() map[string]any {
	snap := map[string]any{
		"id": u.ID, "name": u.Name, "email": u.ContactEmail(), "role": u.Role,
		"deactivated": !u.Active(),
	}
	// The admin language is a preference, like a personal dashboard (ADR
	// 0047): choosing it is not a change to the account, so it is not in
	// the history, and choosing it alone appends no version.
	// Only service accounts carry their kind, so people's history does not
	// gain a key that never changes.
	if u.IsService() {
		snap["kind"] = KindService
	}
	// Only a person who removed their password and signs in with passkeys
	// (ADR 0038) carries this, so everyone else's history reads the same.
	if !u.IsService() && !u.HasPassword() {
		snap["password"] = false
	}
	return snap
}

// language is the user's language: the tag, or nil for
// "Automatic".
func (u User) language() any {
	if u.Language == nil {
		return nil
	}
	return *u.Language
}

// languageValue is what a user's language column holds for tag: nil for
// "Automatic".
func languageValue(tag string) *string {
	if tag == "" {
		return nil
	}
	return &tag
}

// checkLanguage adds an error when tag cannot be stored.
func checkLanguage(errs *i18n.Problems, tag string) {
	if len(tag) > MaxLanguageLength {
		errs.Add("language", i18n.M("server.users.languageTooLong", "count", MaxLanguageLength))
	}
}

// checkUser validates the fields people type. The password is checked when
// required is true or one was given.
func checkUser(ctx context.Context, name, email, password string, role access.Role, passwordRequired bool) (string, i18n.Problems, error) {
	var errs i18n.Problems
	email = strings.ToLower(strings.TrimSpace(email))
	if strings.TrimSpace(name) == "" {
		errs.Add("name", i18n.M("server.form.nameRequired"))
	}
	if email == "" {
		errs.Add("email", i18n.M("server.form.emailRequired"))
	} else if _, err := mail.ParseAddress(email); err != nil {
		errs.Add("email", i18n.M("server.form.emailInvalid"))
	}
	if password != "" || passwordRequired {
		if len(password) < MinPasswordLength {
			errs.Add("password", i18n.M("server.users.passwordMin", "count", MinPasswordLength))
		}
	}
	if reason := NotAssignable(role); !reason.IsZero() {
		errs.Add("role", reason)
	} else if _, err := FindRole(ctx, string(role)); errors.Is(err, store.ErrNotFound) {
		errs.Add("role", i18n.M("server.users.unknownRole", "role", string(role)))
	} else if err != nil {
		return "", nil, err
	}
	return email, errs, nil
}

// CreateUser adds a user and records the change as a version, like every
// other write. The password is hashed with bcrypt; the snapshot never holds
// it. Invalid input returns a *store.InvalidError with a message per field.
func CreateUser(ctx context.Context, actor access.Principal, n NewUser) (User, error) {
	return db.TransactionValue(ctx, func(ctx context.Context) (User, error) {
		email, errs, err := checkUser(ctx, n.Name, n.Email, n.Password, n.Role, true)
		if err != nil {
			return User{}, err
		}
		checkLanguage(&errs, n.Language)
		if taken, err := model.Query[User]().WhereEq("email", email).Exists(ctx); err != nil {
			return User{}, err
		} else if taken {
			errs.Add("email", i18n.M("server.users.emailTaken"))
		}
		if len(errs) > 0 {
			return User{}, store.NewInvalidError(errs)
		}
		hashed, err := hash.Make(ctx, n.Password)
		if err != nil {
			return User{}, err
		}
		u := User{Name: strings.TrimSpace(n.Name), Email: email, Role: string(n.Role), Kind: KindPerson, Password: hashed, Language: languageValue(n.Language)}
		if err := model.Create(ctx, &u); err != nil {
			return User{}, err
		}
		changed := []string{"email", "name", "role"}
		_, err = version.Append(ctx, actor, u.TableName(), u.ID, version.Created, changed, u.snapshot())
		return u, err
	})
}

// UpdateUser changes a user. It refuses to take the last administrator's
// administrator role away.
func UpdateUser(ctx context.Context, actor access.Principal, id string, c UserChanges) (User, error) {
	return db.TransactionValue(ctx, func(ctx context.Context) (User, error) {
		// Locked, so the save below cannot undo a deactivation or a sign-out
		// everywhere that another request makes at the same time.
		u, err := lockUsers(ctx, id)
		if err != nil {
			return User{}, err
		}
		if u.IsService() {
			// A service account has no password, and its email address is
			// optional (ADR 0031).
			if c.Password != "" {
				var errs i18n.Problems
				errs.Add("password", i18n.M("server.users.serviceNoPassword"))
				return User{}, store.NewInvalidError(errs)
			}
			if strings.TrimSpace(c.Email) == "" {
				if c.Email = u.Email; u.ContactEmail() != "" {
					if c.Email, err = serviceEmail(); err != nil {
						return User{}, err
					}
				}
			}
		}
		email, errs, err := checkUser(ctx, c.Name, c.Email, c.Password, c.Role, false)
		if err != nil {
			return User{}, err
		}
		if c.Language != nil {
			checkLanguage(&errs, *c.Language)
		}
		if email != u.Email {
			if taken, err := model.Query[User]().WhereEq("email", email).Exists(ctx); err != nil {
				return User{}, err
			} else if taken {
				errs.Add("email", i18n.M("server.users.emailTaken"))
			}
		}
		if len(errs) == 0 && string(c.Role) != u.Role {
			var conflict *store.ConflictError
			if err := keepAnAdministrator(ctx, actor, u, c.Role); errors.As(err, &conflict) {
				errs.Add("role", conflict.Text)
			} else if err != nil {
				return User{}, err
			}
		}
		if len(errs) > 0 {
			return User{}, store.NewInvalidError(errs)
		}

		before, beforeLanguage := u.snapshot(), u.language()
		u.Name, u.Email, u.Role = strings.TrimSpace(c.Name), email, string(c.Role)
		if c.Language != nil {
			u.Language = languageValue(*c.Language)
		}
		changed := changedKeys(before, u.snapshot())
		languageChanged := beforeLanguage != u.language()
		if c.Password != "" {
			hashed, err := hash.Make(ctx, c.Password)
			if err != nil {
				return User{}, err
			}
			u.Password = hashed
			u.RememberToken = nil // Sign the user out of "remember me" sessions.
			changed = append(changed, "password")
		}
		if len(changed) == 0 && !languageChanged {
			return u, nil
		}
		if err := model.Save(ctx, &u); err != nil {
			return User{}, err
		}
		if len(changed) == 0 {
			// Only the language: a preference, kept without a version.
			return u, nil
		}
		// A reset link made for the old address or password stops working
		// (ADR 0038, section 1).
		if c.Password != "" || slices.Contains(changed, "email") {
			if err := revokeResetLinks(ctx, u.ID); err != nil {
				return User{}, err
			}
		}
		_, err = version.Append(ctx, actor, u.TableName(), u.ID, version.Updated, changed, u.snapshot())
		return u, err
	})
}

// DeleteUser removes a user, their tokens and their passkeys. The actor may be the user
// themselves. It refuses to delete the last administrator, whoever asks.
// Each token gets a version of its own, in the same changeset as the
// user's, so the history shows which tokens stopped working.
func DeleteUser(ctx context.Context, actor access.Principal, id string) error {
	ctx = version.InChangeset(ctx)
	return db.Transaction(ctx, func(ctx context.Context) error {
		u, err := FindUser(ctx, id)
		if err != nil {
			return err
		}
		if err := keepAnAdministrator(ctx, actor, u, ""); err != nil {
			return err
		}
		tokens, err := ListTokens(ctx, u.ID)
		if err != nil {
			return err
		}
		for _, t := range tokens {
			if err := deleteToken(ctx, actor, t); err != nil {
				return err
			}
		}
		// Passkeys too (ADR 0038): the rows go with the user's.
		if err := deleteUserPasskeys(ctx, actor, u); err != nil {
			return err
		}
		if err := model.Delete(ctx, &u); err != nil {
			return err
		}
		_, err = version.Append(ctx, actor, u.TableName(), u.ID, version.Deleted, nil, u.snapshot())
		return err
	})
}

// keepAnAdministrator returns an error when u is the last active user with a
// super role and would stop being one: lose the role (newRole is another
// role), be deleted or be deactivated (newRole ""). Pannier is never left
// without an administrator who can sign in. Deactivated administrators do
// not count (ADR 0038), so deleting or demoting an administrator is also
// refused when every other one is deactivated.
//
// It must run inside the transaction of the change: it locks every user row
// (FOR UPDATE, in id order so two callers cannot deadlock) before counting,
// and reads u again under the lock, so two administrators removing or
// deactivating each other at once take turns and the second one sees the
// first one's change. SQLite already holds its single write lock for the
// whole transaction.
func keepAnAdministrator(ctx context.Context, actor access.Principal, u User, newRole access.Role) error {
	policy, err := LoadPolicy(ctx)
	if err != nil {
		return err
	}
	isSuper := func(name string) bool { r, ok := policy.Role(access.Role(name)); return ok && r.Super }
	if !isSuper(u.Role) || (newRole != "" && isSuper(string(newRole))) {
		return nil
	}
	users, err := model.Query[User]().OrderBy("id").LockForUpdate().Get(ctx)
	if err != nil {
		return err
	}
	// A service account cannot sign in (ADR 0031), so it is never the
	// administrator Pannier keeps, and never counts as one.
	for _, other := range users {
		if other.ID == u.ID && (!other.Active() || !isSuper(other.Role) || other.IsService()) {
			return nil // Not an active administrator now: nothing to keep.
		}
	}
	for _, other := range users {
		if other.ID != u.ID && other.Active() && isSuper(other.Role) && !other.IsService() {
			return nil
		}
	}
	if actor.ID == u.ID {
		return store.NewConflictError(i18n.M("server.users.onlyAdministrator"))
	}
	return store.NewConflictError(i18n.M("server.users.lastAdministrator"))
}

// FindUser returns the user with the given ID.
func FindUser(ctx context.Context, id string) (User, error) {
	u, err := model.Query[User]().WhereEq("id", id).First(ctx)
	if db.IsNotFound(err) {
		return User{}, store.ErrNotFound
	}
	return u, err
}

// lockUsers locks every user row, in id order, and returns the user with the
// given ID as it is now. A change that may call keepAnAdministrator takes the
// locks this way first: locking the user's own row first and then every row
// would deadlock against another such change that started on another row.
func lockUsers(ctx context.Context, id string) (User, error) {
	users, err := model.Query[User]().OrderBy("id").LockForUpdate().Get(ctx)
	if err != nil {
		return User{}, err
	}
	for _, u := range users {
		if u.ID == id {
			return u, nil
		}
	}
	return User{}, store.ErrNotFound
}

// findForUpdate returns the user with the given ID and locks their row until
// the transaction ends.
func findForUpdate(ctx context.Context, id string) (User, error) {
	u, err := model.Query[User]().WhereEq("id", id).LockForUpdate().First(ctx)
	if db.IsNotFound(err) {
		return User{}, store.ErrNotFound
	}
	return u, err
}

// FindUserByEmail returns the user with the given email address.
func FindUserByEmail(ctx context.Context, email string) (User, error) {
	u, err := model.Query[User]().WhereEq("email", strings.ToLower(strings.TrimSpace(email))).First(ctx)
	if db.IsNotFound(err) {
		return User{}, store.ErrNotFound
	}
	return u, err
}

// ListUsers returns every user by name.
func ListUsers(ctx context.Context) ([]User, error) {
	return model.Query[User]().OrderBy("name").Get(ctx)
}

// CountUsers returns how many users exist.
func CountUsers(ctx context.Context) (int, error) {
	return model.Query[User]().Count(ctx)
}

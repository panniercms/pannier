package accounts

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"strings"

	"go.laravel.com/db"
	"go.laravel.com/model"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/i18n"
	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/internal/version"
)

// NewServiceAccount describes a service account to create (ADR 0031,
// phase 2): a user of kind service that cannot sign in and owns tokens, so
// a deploy script keeps working when the person who set it up leaves.
// Email is optional.
type NewServiceAccount struct {
	Name  string
	Email string
	Role  access.Role
}

// CreateServiceAccount adds a service account and records it as a version.
// It has no password, so it can never sign in; history names it as
// "Deploy bot (service)". The ceiling rule is unchanged: its tokens never
// do more than its role.
func CreateServiceAccount(ctx context.Context, actor access.Principal, n NewServiceAccount) (User, error) {
	return db.TransactionValue(ctx, func(ctx context.Context) (User, error) {
		email := n.Email
		if strings.TrimSpace(email) == "" {
			var err error
			if email, err = serviceEmail(); err != nil {
				return User{}, err
			}
		}
		email, errs, err := checkUser(ctx, n.Name, email, "", n.Role, false)
		if err != nil {
			return User{}, err
		}
		if taken, err := model.Query[User]().WhereEq("email", email).Exists(ctx); err != nil {
			return User{}, err
		} else if taken {
			errs.Add("email", i18n.M("server.users.emailTaken"))
		}
		if len(errs) > 0 {
			return User{}, store.NewInvalidError(errs)
		}
		// The password column holds no hash: nothing a person types can
		// match it, and sign-in refuses service accounts before checking.
		u := User{Name: strings.TrimSpace(n.Name), Email: email, Role: string(n.Role), Kind: KindService}
		if err := model.Create(ctx, &u); err != nil {
			return User{}, err
		}
		_, err = version.Append(ctx, actor, u.TableName(), u.ID, version.Created, []string{"email", "kind", "name", "role"}, u.snapshot())
		return u, err
	})
}

// serviceEmail is a unique address for a service account created without
// one, in a domain that never receives mail.
func serviceEmail() (string, error) {
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return "service-" + hex.EncodeToString(b) + serviceEmailDomain, nil
}

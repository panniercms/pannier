package adminui

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"fmt"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"go.laravel.com/auth"
	"go.laravel.com/hash"
	"go.laravel.com/inertia"
	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/i18n"
	"github.com/panniercms/pannier/internal/accounts"
	"github.com/panniercms/pannier/internal/audit"
	"github.com/panniercms/pannier/internal/brand"
)

// setupLink is a one-time link for creating the first admin account.
//
// A fresh installation has no users. Instead of shipping a default password,
// Pannier prints a link to the server's output the first time someone opens
// the login page. Only someone who can read the server's output can use it.
// The link lasts 30 minutes, works once, and lives only in memory.
type setupLink struct {
	mu      sync.Mutex
	token   string
	expires time.Time
}

const setupLifetime = 30 * time.Minute

// announce makes sure a valid link exists and prints it when it is new.
func (s *setupLink) announce(r *web.Request, path string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.token != "" && time.Now().Before(s.expires) {
		return
	}
	secret := make([]byte, 32)
	if _, err := rand.Read(secret); err != nil {
		return
	}
	s.token = base64.RawURLEncoding.EncodeToString(secret)
	s.expires = time.Now().Add(setupLifetime)

	scheme := "http"
	if r.IsSecure() {
		scheme = "https"
	}
	fmt.Fprintf(os.Stderr, "\n  %s has no admin account yet. Open this link within 30 minutes to create one:\n\n    %s://%s%s/setup/%s\n\n",
		brand.Name, scheme, r.Host, path, s.token)
}

// valid reports whether token is the current, unexpired link.
func (s *setupLink) valid(token string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.token == "" || time.Now().After(s.expires) {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(s.token), []byte(token)) == 1
}

func (s *setupLink) spend() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.token = ""
}

type setupForm struct {
	Name                 string `json:"name"`
	Email                string `json:"email"`
	Password             string `json:"password"`
	PasswordConfirmation string `json:"password_confirmation"`
}

func (f *setupForm) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.Name,
			rule.Required.Message(formKey("server.form.nameRequired")),
			rule.Max(255).Message(formKey("server.form.nameMax", "count=:max"))),
		rule.Field(&f.Email,
			rule.Required.Message(formKey("server.form.emailRequired")),
			rule.Email.Message(formKey("server.form.emailInvalid")),
			rule.Max(255).Message(formKey("server.form.emailMax", "count=:max"))),
		rule.Field(&f.Password,
			rule.Required.Message(formKey("server.form.passwordRequired")),
			rule.Min(12).Message(formKey("server.form.passwordMin", "count=:min")),
			rule.Confirmed.Message(formKey("server.form.passwordConfirmed")),
			hash.Password.Message(formKey("server.form.passwordBytes", "count=:max"))),
	)
}

// open reports whether the setup link may be used: it must be valid and
// there must still be no users.
func (h *Handlers) setupOpen(r *web.Request) (bool, error) {
	if !h.setup.valid(r.PathValue("token")) {
		return false, nil
	}
	users, err := accounts.CountUsers(r)
	return users == 0, err
}

func (h *Handlers) setupPage(r *web.Request) *web.Response {
	open, err := h.setupOpen(r)
	if err != nil {
		return web.Fail(err)
	}
	if !open {
		// The page a used or expired reset link gets, not a bare 404.
		return inertia.Render("LinkExpired", inertia.Props{
			"message": h.text(r, i18n.M("server.setup.expired")), "forgot": h.MailReady(r), "languages": h.languageOptions(),
		}).WithStatus(http.StatusGone)
	}
	return inertia.Render("Setup", inertia.Props{"token": r.PathValue("token"), "languages": h.languageOptions()})
}

func (h *Handlers) setupStore(r *web.Request) *web.Response {
	open, err := h.setupOpen(r)
	if err != nil {
		return web.Fail(err)
	}
	if !open {
		return web.Abortf(http.StatusNotFound, "%s", h.text(r, i18n.M("server.setup.expired")))
	}
	form, err := r.Validate[setupForm]()
	if err != nil {
		return h.failForm(r, err)
	}
	// A language picked on this page is saved on the new account.
	user, err := accounts.CreateUser(r, access.SystemPrincipal("Setup link"), accounts.NewUser{
		Name: form.Name, Email: strings.ToLower(form.Email), Password: form.Password, Role: access.Admin,
		Language: h.languageCookie(r),
	})
	if err != nil {
		return h.fail(r, err)
	}
	h.setup.spend()
	if err := auth.Login(r, &user, false); err != nil {
		return web.Fail(err)
	}
	accounts.StampSession(r.Session(), &user)
	markConfirmed(r, &user)
	report(r, audit.Event{
		Event: audit.SignedIn, Subject: user.TableName(), SubjectID: user.ID,
		Data: map[string]any{"title": user.Name, "setup": true},
	}.Actor(user.Principal()))
	h.flash(r, i18n.M("server.setup.welcome", "name", brand.Name))
	return web.Redirect(h.Path + "/")
}

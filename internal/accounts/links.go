package accounts

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"net/mail"
	"strings"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/schema"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/i18n"
	"github.com/panniercms/pannier/internal/audit"
	"github.com/panniercms/pannier/internal/brand"
	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/internal/version"
)

// Account links (ADR 0038, section 1): invites and password resets are the
// same thing underneath, a secret link, sent or shown once, that lets one
// person set a password once before a deadline. Both live in one table,
// pannier_account_links, which is not versioned but audited: what a link
// does (the user it creates, the password it sets) is versioned.
//
// Pannier does not use Laravel Go's password reset broker here: it keeps
// links in the cache store, cannot list or revoke them, cannot make one
// from a command, and has no invites (docs/security/accounts.md).
//
// The secret is 256 random bits from crypto/rand, written base64url (43
// characters). Only its SHA-256 hash is stored, found through a unique
// index and compared again in constant time, so a copy of the database
// gives nobody a working link.

// LinksTable holds the account links.
var LinksTable = brand.Table("account_links")

// The purposes of a link.
const (
	PurposeInvite = "invite"
	PurposeReset  = "reset"
)

// How a link reached its person: emailed, or shown once to copy.
const (
	DeliveryMail  = "mail"
	DeliveryShown = "shown"
)

// The lifetimes of links, fixed in code like the setup link's (ADR 0038,
// question 3).
const (
	// InviteLifetime is how long an invitation works.
	InviteLifetime = 7 * 24 * time.Hour
	// ResetLifetime is how long a reset link sent by email works, as
	// Laravel Go's broker.
	ResetLifetime = 60 * time.Minute
	// CopiedResetLifetime is how long a reset link made by an
	// administrator or the command, to be passed on by hand, works.
	CopiedResetLifetime = 24 * time.Hour
	// LinkRetention is how long a link is kept after it was spent,
	// revoked or expired, before pannier:accounts prune deletes it.
	LinkRetention = 30 * 24 * time.Hour
)

// CreatedBySelf is the creator kind of a reset link someone asked for
// themselves with "Forgot password?".
const CreatedBySelf = "self"

// Link is a row of pannier_account_links.
type Link struct {
	ID      string `json:"id" db:",uuid"`
	Purpose string `json:"purpose"`
	Hash    string `json:"-"`
	// Email is the invited address, or the user's address when the link
	// was made.
	Email string `json:"email"`
	// UserID is the user a reset link is for.
	UserID *string `json:"user_id"`
	// Role, Name and Language are what an invite offers: the role, a name
	// the invitee may change, and the admin language ("" for Automatic).
	Role          *string    `json:"role"`
	Name          *string    `json:"name"`
	Language      *string    `json:"language"`
	CreatedByKind string     `json:"created_by_kind"`
	CreatedByID   *string    `json:"created_by_id"`
	CreatedByName string     `json:"created_by_name"`
	Delivery      string     `json:"delivery"`
	ExpiresAt     time.Time  `json:"expires_at"`
	UsedAt        *time.Time `json:"used_at"`
	RevokedAt     *time.Time `json:"revoked_at"`
	CreatedAt     time.Time  `json:"created_at"`
	UpdatedAt     time.Time  `json:"updated_at"`
}

// TableName is pannier_account_links.
func (Link) TableName() string { return LinksTable }

// Pending reports whether the link was neither spent nor revoked. An
// expired invite is still pending: Users lists it, marked expired, until
// it is re-sent, revoked or pruned.
func (l Link) Pending() bool { return l.UsedAt == nil && l.RevokedAt == nil }

// Expired reports whether the link's deadline has passed.
func (l Link) Expired(now time.Time) bool { return !now.Before(l.ExpiresAt) }

// InvitedRole is the role an invite offers.
func (l Link) InvitedRole() string { return deref(l.Role) }

// SuggestedName is the name an invite suggests, or "".
func (l Link) SuggestedName() string { return deref(l.Name) }

// ChosenLanguage is the admin language an invite chose, or "" for
// Automatic.
func (l Link) ChosenLanguage() string { return deref(l.Language) }

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

func optionalString(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// LinksMigration creates pannier_account_links (ADR 0038, section 9).
var LinksMigration = db.Migration{
	Name: "2026_12_09_000130_create_pannier_account_links_table",
	Run: func(ctx context.Context) error {
		return schema.Create(ctx, LinksTable, func(table *schema.Blueprint) {
			table.UUID("id").Primary()
			table.String("purpose").Length(10)
			table.String("hash").Length(64).Unique()
			table.String("email")
			table.UUID("user_id").Nullable()
			table.Foreign("user_id").References(brand.Table("users"), "id").CascadeOnDelete()
			table.String("role").Length(40).Nullable()
			table.String("name").Nullable()
			table.String("language").Length(MaxLanguageLength).Nullable()
			table.String("created_by_kind").Length(10)
			table.String("created_by_id").Length(36).Nullable()
			table.String("created_by_name")
			table.String("delivery").Length(10)
			table.Timestamp("expires_at")
			table.Timestamp("used_at").Nullable()
			table.Timestamp("revoked_at").Nullable()
			table.Timestamps()
			table.Index("purpose", "email")
			table.Index("expires_at")
			table.Index("user_id")
		})
	},
}

// --- Secrets ------------------------------------------------------------------

// newSecret returns a new link secret and the hash to store.
func newSecret() (secret, hashed string, err error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", "", err
	}
	secret = base64.RawURLEncoding.EncodeToString(b)
	return secret, hashSecret(secret), nil
}

func hashSecret(secret string) string {
	sum := sha256.Sum256([]byte(secret))
	return hex.EncodeToString(sum[:])
}

// SecretLength is the length of a link's secret as written in its URL.
const SecretLength = 43

// --- Refusals -----------------------------------------------------------------

// The reasons a link is refused, as invite.refused and
// password.reset_refused record them. The person sees one page whatever
// the reason (ADR 0038, section 1).
const (
	RefusedUnknown = "unknown"
	RefusedExpired = "expired"
	RefusedUsed    = "used"
	RefusedRevoked = "revoked"
	// RefusedInviter: the inviter was removed or deactivated, or their
	// role no longer covers the invited role.
	RefusedInviter = "inviter"
	// RefusedTaken: the invited address belongs to a user now.
	RefusedTaken = "taken"
	// RefusedDeactivated: the reset link's user is deactivated.
	RefusedDeactivated = "deactivated"
)

// LinkRefusedError is returned for a link that does not work. Link is the
// row when the secret matched one.
type LinkRefusedError struct {
	Link   *Link
	Reason string
}

func (e *LinkRefusedError) Error() string {
	return "accounts: the link was refused: " + e.Reason
}

// FindLiveLink returns the link of the purpose whose secret this is, when
// it may still be used. It changes nothing: opening a link, as mail
// scanners do, never spends it.
func FindLiveLink(ctx context.Context, purpose, secret string) (Link, error) {
	l, err := findBySecret(ctx, purpose, secret)
	if err != nil {
		return Link{}, err
	}
	return l, liveness(l, time.Now())
}

// findBySecret finds the link by the hash of secret, and compares the
// hashes again in constant time.
func findBySecret(ctx context.Context, purpose, secret string) (Link, error) {
	if len(secret) != SecretLength {
		return Link{}, &LinkRefusedError{Reason: RefusedUnknown}
	}
	hashed := hashSecret(secret)
	l, err := model.Query[Link]().WhereEq("hash", hashed).First(ctx)
	if db.IsNotFound(err) {
		return Link{}, &LinkRefusedError{Reason: RefusedUnknown}
	}
	if err != nil {
		return Link{}, err
	}
	if subtle.ConstantTimeCompare([]byte(l.Hash), []byte(hashed)) != 1 || l.Purpose != purpose {
		return Link{}, &LinkRefusedError{Reason: RefusedUnknown}
	}
	return l, nil
}

func liveness(l Link, now time.Time) error {
	switch {
	case l.UsedAt != nil:
		return &LinkRefusedError{Link: &l, Reason: RefusedUsed}
	case l.RevokedAt != nil:
		return &LinkRefusedError{Link: &l, Reason: RefusedRevoked}
	case l.Expired(now):
		return &LinkRefusedError{Link: &l, Reason: RefusedExpired}
	}
	return nil
}

// spend marks l used with one conditional update: zero rows changed means
// another request spent it first, or it was revoked or expired meanwhile.
// It must run in the transaction that uses the link, so a failure later
// rolls the spending back.
func spend(ctx context.Context, l Link) error {
	now := time.Now().UTC()
	n, err := db.Table(LinksTable).WhereEq("id", l.ID).WhereNull("used_at").WhereNull("revoked_at").
		Where("expires_at", ">", now).
		Update(ctx, db.Values{"used_at": now, "updated_at": now})
	if err != nil {
		return err
	}
	if n == 0 {
		return &LinkRefusedError{Link: &l, Reason: RefusedUsed}
	}
	return nil
}

// RecordRefusal records invite.refused or password.reset_refused for a
// link that was known, at most once per link per hour, so trying a dead
// link again and again does not fill the audit log. Secrets that match no
// link are not recorded: they name nothing.
func RecordRefusal(ctx context.Context, err error) {
	var refused *LinkRefusedError
	if !errors.As(err, &refused) || refused.Link == nil {
		return
	}
	l := refused.Link
	event := audit.PasswordResetRefused
	if l.Purpose == PurposeInvite {
		event = audit.InviteRefused
	}
	seen, qerr := db.Table(audit.Table).WhereEq("event", event).WhereEq("subject_id", l.ID).
		Where("created_at", ">", time.Now().UTC().Add(-time.Hour)).Exists(ctx)
	if qerr != nil || seen {
		return
	}
	_, _ = audit.Record(ctx, audit.Event{
		Event: event, Outcome: audit.Denied, Subject: LinksTable, SubjectID: l.ID,
		Data: map[string]any{"reason": refused.Reason, "purpose": l.Purpose},
	})
}

// --- Invites ------------------------------------------------------------------

// Invite describes an invitation. An empty Language is Automatic; Name is
// a suggestion the invitee may change.
type Invite struct {
	Email    string
	Role     access.Role
	Name     string
	Language string
	Delivery string
}

// UserInvited is dispatched after an invite is created or re-sent, with
// the link's ID only (pannier.UserInvited).
type UserInvited struct{ LinkID string }

// InviteAccepted is dispatched after an invitee created their account
// (pannier.InviteAccepted).
type InviteAccepted struct{ UserID, LinkID string }

// PasswordReset is dispatched after someone set a new password with a
// reset link (pannier.PasswordReset). LinkID is the link, which says who
// made it.
type PasswordReset struct{ UserID, LinkID string }

// TakenError refuses an invite to an address that already belongs to a
// user. The caller says who, and for a deactivated user offers to
// reactivate them.
type TakenError struct{ User User }

func (e *TakenError) Error() string {
	return "accounts: " + e.User.Email + " already belongs to a user"
}

// CreateInvite invites someone: it makes an invite link and returns it with
// its secret, which the caller emails or shows once. An address with a
// pending invite gets a new link in the same row, so the older link stops
// working at once. The caller checks that the actor may give the role.
func CreateInvite(ctx context.Context, actor access.Principal, in Invite) (Link, string, error) {
	type result struct {
		link   Link
		secret string
	}
	r, err := db.TransactionValue(ctx, func(ctx context.Context) (result, error) {
		var errs i18n.Problems
		email := strings.ToLower(strings.TrimSpace(in.Email))
		if email == "" {
			errs.Add("email", i18n.M("server.form.emailRequired"))
		} else if _, err := mail.ParseAddress(email); err != nil || len(email) > 255 {
			errs.Add("email", i18n.M("server.form.emailInvalid"))
		}
		if len(strings.TrimSpace(in.Name)) > 255 {
			errs.Add("name", i18n.M("server.form.nameMax", "count", 255))
		}
		if reason := NotAssignable(in.Role); !reason.IsZero() {
			errs.Add("role", reason)
		} else if _, err := FindRole(ctx, string(in.Role)); errors.Is(err, store.ErrNotFound) {
			errs.Add("role", i18n.M("server.users.unknownRole", "role", string(in.Role)))
		} else if err != nil {
			return result{}, err
		}
		checkLanguage(&errs, in.Language)
		if len(errs) > 0 {
			return result{}, store.NewInvalidError(errs)
		}
		if u, err := FindUserByEmail(ctx, email); err == nil {
			return result{}, &TakenError{User: u}
		} else if !errors.Is(err, store.ErrNotFound) {
			return result{}, err
		}
		secret, hashed, err := newSecret()
		if err != nil {
			return result{}, err
		}
		now := time.Now().UTC()
		l, err := model.Query[Link]().WhereEq("purpose", PurposeInvite).WhereEq("email", email).
			WhereNull("used_at").WhereNull("revoked_at").LockForUpdate().First(ctx)
		if err != nil && !db.IsNotFound(err) {
			return result{}, err
		}
		l.Purpose, l.Hash, l.Email = PurposeInvite, hashed, email
		l.Role, l.Name, l.Language = optionalString(string(in.Role)), optionalString(strings.TrimSpace(in.Name)), optionalString(in.Language)
		l.setCreator(actor)
		l.Delivery, l.ExpiresAt = in.Delivery, now.Add(InviteLifetime)
		if l.ID == "" {
			err = model.Create(ctx, &l)
		} else {
			err = model.Save(ctx, &l)
		}
		if err != nil {
			return result{}, err
		}
		if _, err := audit.Record(ctx, audit.Event{
			Event: audit.InviteSent, Subject: LinksTable, SubjectID: l.ID,
			Data: map[string]any{"title": l.Email, "role": l.InvitedRole(), "delivery": l.Delivery},
		}.Actor(actor)); err != nil {
			return result{}, err
		}
		return result{l, secret}, dispatch(ctx, UserInvited{LinkID: l.ID})
	})
	return r.link, r.secret, err
}

func (l *Link) setCreator(actor access.Principal) {
	l.CreatedByKind, l.CreatedByID, l.CreatedByName = string(actor.Kind), optionalString(actor.ID), actor.Name
}

// ReissueInvite gives a pending invite a new link, working for another
// InviteLifetime, and returns it with its secret: "Re-send" and "Get a
// link to copy" on Users. The older link stops working at once. An expired
// invite may be re-sent; a spent or revoked one may not.
func ReissueInvite(ctx context.Context, actor access.Principal, id, delivery string) (Link, string, error) {
	type result struct {
		link   Link
		secret string
	}
	r, err := db.TransactionValue(ctx, func(ctx context.Context) (result, error) {
		l, err := model.Query[Link]().WhereEq("id", id).WhereEq("purpose", PurposeInvite).LockForUpdate().First(ctx)
		if db.IsNotFound(err) {
			return result{}, store.ErrNotFound
		} else if err != nil {
			return result{}, err
		}
		if !l.Pending() {
			return result{}, store.ErrNotFound
		}
		secret, hashed, err := newSecret()
		if err != nil {
			return result{}, err
		}
		l.Hash, l.Delivery, l.ExpiresAt = hashed, delivery, time.Now().UTC().Add(InviteLifetime)
		if err := model.Save(ctx, &l); err != nil {
			return result{}, err
		}
		if _, err := audit.Record(ctx, audit.Event{
			Event: audit.InviteResent, Subject: LinksTable, SubjectID: l.ID,
			Data: map[string]any{"title": l.Email, "delivery": delivery},
		}.Actor(actor)); err != nil {
			return result{}, err
		}
		return result{l, secret}, dispatch(ctx, UserInvited{LinkID: l.ID})
	})
	return r.link, r.secret, err
}

// RevokeInvite revokes a pending invite: its link stops working, and Users
// no longer lists it.
func RevokeInvite(ctx context.Context, actor access.Principal, id string) (Link, error) {
	return db.TransactionValue(ctx, func(ctx context.Context) (Link, error) {
		l, err := model.Query[Link]().WhereEq("id", id).WhereEq("purpose", PurposeInvite).LockForUpdate().First(ctx)
		if db.IsNotFound(err) {
			return Link{}, store.ErrNotFound
		} else if err != nil {
			return Link{}, err
		}
		if !l.Pending() {
			return Link{}, store.ErrNotFound
		}
		return l, revoke(ctx, actor, l, "revoked")
	})
}

// revoke sets a link's revoked_at; an invite's is recorded as
// invite.revoked with the reason.
func revoke(ctx context.Context, actor access.Principal, l Link, reason string) error {
	now := time.Now().UTC()
	if _, err := db.Table(LinksTable).WhereEq("id", l.ID).WhereNull("revoked_at").
		Update(ctx, db.Values{"revoked_at": now, "updated_at": now}); err != nil {
		return err
	}
	if l.Purpose != PurposeInvite {
		return nil
	}
	_, err := audit.Record(ctx, audit.Event{
		Event: audit.InviteRevoked, Subject: LinksTable, SubjectID: l.ID,
		Data: map[string]any{"title": l.Email, "reason": reason},
	}.Actor(actor))
	return err
}

// FindLink returns the link with this ID, whatever its state.
func FindLink(ctx context.Context, id string) (Link, error) {
	l, err := model.Query[Link]().WhereEq("id", id).First(ctx)
	if db.IsNotFound(err) {
		return Link{}, store.ErrNotFound
	}
	return l, err
}

// Creator returns the user who made the link, and false when a command,
// the system or the person themselves ("Forgot password?") made it.
func (l Link) Creator() (string, bool) {
	if l.CreatedByKind != string(access.User) || l.CreatedByID == nil || *l.CreatedByID == "" {
		return "", false
	}
	return *l.CreatedByID, true
}

// FindInvite returns the pending invite with this ID.
func FindInvite(ctx context.Context, id string) (Link, error) {
	l, err := model.Query[Link]().WhereEq("id", id).WhereEq("purpose", PurposeInvite).
		WhereNull("used_at").WhereNull("revoked_at").First(ctx)
	if db.IsNotFound(err) {
		return Link{}, store.ErrNotFound
	}
	return l, err
}

// PendingInvites returns the invites nobody accepted or revoked yet,
// expired ones included, newest first.
func PendingInvites(ctx context.Context) ([]Link, error) {
	return model.Query[Link]().WhereEq("purpose", PurposeInvite).WhereNull("used_at").WhereNull("revoked_at").
		OrderByDesc("created_at").Get(ctx)
}

// countPendingInvites counts PendingInvites.
func countPendingInvites(ctx context.Context) (int, error) {
	return model.Query[Link]().WhereEq("purpose", PurposeInvite).WhereNull("used_at").WhereNull("revoked_at").Count(ctx)
}

// Inviter returns the principal an invite acts as when it is accepted: the
// user who invited, as they are now, or the system for an invite made by a
// command. ok is false when the inviter may no longer give the invited
// role: they were removed or deactivated, or their role no longer covers it.
// An invite never grants more than its inviter may grant now.
func Inviter(ctx context.Context, l Link) (p access.Principal, ok bool, err error) {
	if l.CreatedByKind != string(access.User) {
		return access.SystemPrincipal(l.CreatedByName), true, nil
	}
	u, err := FindUser(ctx, deref(l.CreatedByID))
	if errors.Is(err, store.ErrNotFound) {
		return access.Principal{}, false, nil
	} else if err != nil {
		return access.Principal{}, false, err
	}
	if !u.Active() {
		return u.Principal(), false, nil
	}
	policy, err := LoadPolicy(ctx)
	if err != nil {
		return access.Principal{}, false, err
	}
	mine, found := policy.Role(access.Role(u.Role))
	invited, known := policy.Role(access.Role(l.InvitedRole()))
	return u.Principal(), found && known && mine.Covers(invited), nil
}

// AcceptInvite creates the invited person's account with their name and
// password, in one transaction: it spends the link, checks again that the
// inviter is active and may still give the role and that the address is
// free, and creates the user with the inviter as the version's actor,
// because giving the role was their decision. invite.accepted names the new
// user as its actor, with the link and the version's changeset.
func AcceptInvite(ctx context.Context, secret, name, password string) (User, Link, error) {
	type result struct {
		user User
		link Link
	}
	ctx = version.WithChangeset(ctx)
	r, err := db.TransactionValue(ctx, func(ctx context.Context) (result, error) {
		l, err := findBySecret(ctx, PurposeInvite, secret)
		if err != nil {
			return result{}, err
		}
		if err := liveness(l, time.Now()); err != nil {
			return result{}, err
		}
		inviter, ok, err := Inviter(ctx, l)
		if err != nil {
			return result{}, err
		}
		if !ok {
			return result{}, &LinkRefusedError{Link: &l, Reason: RefusedInviter}
		}
		if taken, err := model.Query[User]().WhereEq("email", l.Email).Exists(ctx); err != nil {
			return result{}, err
		} else if taken {
			return result{}, &LinkRefusedError{Link: &l, Reason: RefusedTaken}
		}
		if err := spend(ctx, l); err != nil {
			return result{}, err
		}
		u, err := CreateUser(ctx, inviter, NewUser{
			Name: name, Email: l.Email, Password: password, Role: access.Role(l.InvitedRole()), Language: l.ChosenLanguage(),
		})
		if err != nil {
			return result{}, err
		}
		changeset := ""
		if versions, err := version.List(ctx, u.TableName(), u.ID); err == nil && len(versions) > 0 {
			changeset = versions[0].ChangesetID
		}
		if _, err := audit.Record(ctx, audit.Event{
			Event: audit.InviteAccepted, Subject: u.TableName(), SubjectID: u.ID, ChangesetID: changeset,
			Data: map[string]any{"title": u.Name, "link_id": l.ID, "inviter": inviter.Name, "role": u.Role},
		}.Actor(u.Principal())); err != nil {
			return result{}, err
		}
		return result{u, l}, dispatch(ctx, InviteAccepted{UserID: u.ID, LinkID: l.ID})
	})
	return r.user, r.link, err
}

// --- Password reset -------------------------------------------------------------

// RequestReset makes a reset link for u, who asked for it with "Forgot
// password?", working for ResetLifetime, and records
// password.reset_requested with u as the subject and no actor. A
// deactivated user gets none: the caller sends nothing, silently.
func RequestReset(ctx context.Context, u User) (Link, string, error) {
	self := access.Principal{Kind: CreatedBySelf, ID: u.ID, Name: u.Name}
	l, secret, err := makeReset(ctx, self, u, DeliveryMail, ResetLifetime)
	if err != nil {
		return Link{}, "", err
	}
	_, err = audit.Record(ctx, audit.Event{
		Event: audit.PasswordResetRequested, Subject: u.TableName(), SubjectID: u.ID,
		Data: map[string]any{"title": u.Name},
	})
	return l, secret, err
}

// CreateResetLink makes a reset link for u on behalf of an administrator or
// a command: emailed (ResetLifetime) or shown once to copy
// (CopiedResetLifetime). It is recorded as password.reset_link_created
// with the actor. A deactivated user gets none.
func CreateResetLink(ctx context.Context, actor access.Principal, u User, delivery string) (Link, string, error) {
	lifetime := CopiedResetLifetime
	if delivery == DeliveryMail {
		lifetime = ResetLifetime
	}
	l, secret, err := makeReset(ctx, actor, u, delivery, lifetime)
	if err != nil {
		return Link{}, "", err
	}
	_, err = audit.Record(ctx, audit.Event{
		Event: audit.PasswordResetLink, Subject: u.TableName(), SubjectID: u.ID,
		Data: map[string]any{"title": u.Name, "delivery": delivery},
	}.Actor(actor))
	return l, secret, err
}

// ErrDeactivated refuses a reset link for a deactivated user.
var ErrDeactivated = errors.New("accounts: the user is deactivated")

// makeReset gives u a reset link: their pending one gets a new secret and
// deadline, so only the newest link works.
func makeReset(ctx context.Context, actor access.Principal, u User, delivery string, lifetime time.Duration) (Link, string, error) {
	type result struct {
		link   Link
		secret string
	}
	r, err := db.TransactionValue(ctx, func(ctx context.Context) (result, error) {
		current, err := findForUpdate(ctx, u.ID)
		if err != nil {
			return result{}, err
		}
		if !current.Active() {
			return result{}, ErrDeactivated
		}
		if current.IsService() {
			// No password to reset: it cannot sign in (ADR 0031).
			return result{}, store.NewConflictError(i18n.M("server.users.serviceNoPassword"))
		}
		secret, hashed, err := newSecret()
		if err != nil {
			return result{}, err
		}
		l, err := model.Query[Link]().WhereEq("purpose", PurposeReset).WhereEq("user_id", u.ID).
			WhereNull("used_at").WhereNull("revoked_at").LockForUpdate().First(ctx)
		if err != nil && !db.IsNotFound(err) {
			return result{}, err
		}
		l.Purpose, l.Hash, l.Email, l.UserID = PurposeReset, hashed, current.Email, &current.ID
		l.setCreator(actor)
		l.Delivery, l.ExpiresAt = delivery, time.Now().UTC().Add(lifetime)
		if l.ID == "" {
			err = model.Create(ctx, &l)
		} else {
			err = model.Save(ctx, &l)
		}
		return result{l, secret}, err
	})
	return r.link, r.secret, err
}

// ResetPassword sets a new password with a reset link, in one transaction:
// it spends the link, sets the password through UpdateUser (a version with
// changed ["password"], the user as actor), which also revokes their other
// pending reset links, and records password.reset. Laravel Go's password
// fingerprint then ends every other session and "remember me" cookie of the
// user, on any session driver.
func ResetPassword(ctx context.Context, secret, password string) (User, error) {
	return db.TransactionValue(ctx, func(ctx context.Context) (User, error) {
		l, err := findBySecret(ctx, PurposeReset, secret)
		if err != nil {
			return User{}, err
		}
		if err := liveness(l, time.Now()); err != nil {
			return User{}, err
		}
		u, err := FindUser(ctx, deref(l.UserID))
		if errors.Is(err, store.ErrNotFound) {
			return User{}, &LinkRefusedError{Link: &l, Reason: RefusedUnknown}
		} else if err != nil {
			return User{}, err
		}
		if !u.Active() {
			return User{}, &LinkRefusedError{Link: &l, Reason: RefusedDeactivated}
		}
		if len(password) < MinPasswordLength {
			var errs i18n.Problems
			errs.Add("password", i18n.M("server.users.passwordMin", "count", MinPasswordLength))
			return User{}, store.NewInvalidError(errs)
		}
		if err := spend(ctx, l); err != nil {
			return User{}, err
		}
		u, err = UpdateUser(ctx, u.Principal(), u.ID, UserChanges{
			Name: u.Name, Email: u.Email, Password: password, Role: access.Role(u.Role),
		})
		if err != nil {
			return User{}, err
		}
		if _, err := audit.Record(ctx, audit.Event{
			Event: audit.PasswordReset, Subject: u.TableName(), SubjectID: u.ID,
			Data: map[string]any{"title": u.Name, "link_id": l.ID},
		}.Actor(u.Principal())); err != nil {
			return User{}, err
		}
		return u, dispatch(ctx, PasswordReset{UserID: u.ID, LinkID: l.ID})
	})
}

// revokeResetLinks revokes u's pending reset links: when their email or
// password changes, and when they are deactivated.
func revokeResetLinks(ctx context.Context, userID string) error {
	now := time.Now().UTC()
	_, err := db.Table(LinksTable).WhereEq("purpose", PurposeReset).WhereEq("user_id", userID).
		WhereNull("used_at").WhereNull("revoked_at").
		Update(ctx, db.Values{"revoked_at": now, "updated_at": now})
	return err
}

// revokeLinksOf revokes what a deactivated user leaves pending: their reset
// links, and the invites they sent, each recorded as invite.revoked by the
// system with the reason "deactivated".
func revokeLinksOf(ctx context.Context, userID string) error {
	if err := revokeResetLinks(ctx, userID); err != nil {
		return err
	}
	invites, err := model.Query[Link]().WhereEq("purpose", PurposeInvite).WhereEq("created_by_kind", string(access.User)).
		WhereEq("created_by_id", userID).WhereNull("used_at").WhereNull("revoked_at").Get(ctx)
	if err != nil {
		return err
	}
	for _, l := range invites {
		if err := revoke(ctx, access.SystemPrincipal("Deactivation"), l, "deactivated"); err != nil {
			return err
		}
	}
	return nil
}

// PruneLinks deletes the links spent, revoked or expired before cutoff, and
// records accounts.links_pruned when it deleted any. The audit log keeps
// their history.
func PruneLinks(ctx context.Context, cutoff time.Time) (int64, error) {
	cutoff = cutoff.UTC()
	n, err := db.Table(LinksTable).WhereGroup(func(q *db.Query) *db.Query {
		return q.Where("used_at", "<", cutoff).OrWhere("revoked_at", "<", cutoff).OrWhere("expires_at", "<", cutoff)
	}).Delete(ctx)
	if err != nil || n == 0 {
		return n, err
	}
	_, err = audit.Record(ctx, audit.Event{Event: audit.LinksPruned, Data: map[string]any{"count": n}}.
		Actor(access.SystemPrincipal("Account links")))
	return n, err
}

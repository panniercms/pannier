package accounts

import (
	"cmp"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/model"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/i18n"
	"github.com/panniercms/pannier/internal/audit"
	"github.com/panniercms/pannier/internal/brand"
	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/internal/version"
)

// Token lets a program call the REST API. Pannier stores only a SHA-256 hash
// of the token, so a leaked database does not leak working tokens.
//
// A token looks like pannier_1_<43 characters>. The prefix lets secret
// scanners recognise it, and the digit is the format version, so the
// format or hash can change later without breaking tokens already issued
// (see docs/security/cryptography.md).
type Token struct {
	ID     string `json:"id" db:",uuid"`
	UserID string `json:"user_id"`
	Name   string `json:"name"`
	Role   string `json:"role"`
	Hash   string `json:"-"`
	// Permissions are the token's scopes, in the role matrix's shape (ADR
	// 0031): it may do what its role, these and its user all allow. Nil
	// leaves it at its role.
	Permissions *db.JSON[map[string][]access.Action] `json:"permissions"`
	// ExpiresAt is when the token stops working, or nil for never.
	ExpiresAt *time.Time `json:"expires_at"`
	// RateLimit is how many requests a minute the token may make, or nil
	// for the site's TokenRateLimit.
	RateLimit *int `json:"rate_limit"`
	// Audience is where the token works (ADR 0039): AudienceAPI, the REST
	// API, or AudienceAgent, the MCP endpoint and pannier:mcp. A token works
	// in its audience only, so an agent's configuration file never opens
	// the REST API, and the reverse.
	Audience string `json:"audience"`
	// Private names the collections whose private fields an agent token may
	// read, AllCollections for every one, or nil for none (ADR 0039). Agents
	// never see private fields unless the token says so.
	Private *db.JSON[[]string] `json:"private"`
	// PreviousHash is the hash of the secret before the latest rotation,
	// which keeps working until PreviousExpiresAt (the grace period).
	PreviousHash      *string    `json:"-"`
	PreviousExpiresAt *time.Time `json:"previous_expires_at"`
	// RotatedAt is when the token last got a new secret, or nil.
	RotatedAt *time.Time `json:"rotated_at"`
	// ExpiryNotice is the expiry notification sent for the current expiry
	// date: "", NoticeExpiring or NoticeExpired.
	ExpiryNotice *string    `json:"-"`
	LastUsedAt   *time.Time `json:"last_used_at"`
	// LastUsedIP is the address the token was last used from, as the IP
	// setting keeps it (Config.AuditIPs), or nil.
	LastUsedIP *string   `json:"last_used_ip"`
	CreatedAt  time.Time `json:"created_at"`
	UpdatedAt  time.Time `json:"updated_at"`
}

// TableName keeps tokens in Pannier's own table.
func (Token) TableName() string { return brand.Table("tokens") }

// AuthIdentifier is the token's ID. A token authenticates each request
// through auth.Via, which needs auth.Authenticatable; it never signs in to
// a session, so it has no password or remember token.
func (t Token) AuthIdentifier() string { return t.ID }

// AuthPassword is empty: a token cannot sign in with a password.
func (Token) AuthPassword() string { return "" }

// AuthRememberToken is empty: tokens are not remembered by cookie.
func (Token) AuthRememberToken() string { return "" }

// Principal returns the token as the actor of a request. FindToken and
// FindPrincipal return only tokens whose role their user's current role
// still covers, so the token's own role is the most it may do.
//
// A token with scopes carries them, so every decision is narrowed to them
// (access.Scoped).
func (t *Token) Principal() access.Principal {
	p := access.Principal{Kind: access.Token, ID: t.ID, Name: t.Name, Role: access.Role(t.Role), User: t.UserID}
	if t.Permissions != nil {
		p.Scopes = &access.Scopes{Permissions: t.Permissions.V}
	}
	if t.Agent() {
		if p.Scopes == nil {
			p.Scopes = &access.Scopes{Permissions: map[string][]access.Action{}}
		}
		p.Scopes.Agent = true
		if t.Private != nil {
			p.Scopes.Private = t.Private.V
		}
	}
	return p
}

// Scoped reports whether the token has scopes narrower than its role.
func (t Token) Scoped() bool { return t.Permissions != nil }

// The audiences a token may have (ADR 0039).
const (
	// AudienceAPI tokens call the REST API under /api/v1.
	AudienceAPI = "api"
	// AudienceAgent tokens are for AI agents: they work at the MCP endpoint
	// and with pannier:mcp only.
	AudienceAgent = "agent"
)

// Agent reports whether the token is an agent token.
func (t Token) Agent() bool { return t.Audience == AudienceAgent }

// PrivateFields reports whether an agent with this token may read the
// private fields of collection.
func (t Token) PrivateFields(collection string) bool {
	if t.Private == nil {
		return false
	}
	return slices.Contains(t.Private.V, access.AllCollections) || slices.Contains(t.Private.V, collection)
}

// WrongAudienceError refuses a token used outside its audience: an agent
// token at the REST API, or an API token at the MCP endpoint (ADR 0039).
type WrongAudienceError struct {
	Token    string // the token's name
	Audience string // the token's audience
}

func (e *WrongAudienceError) Error() string { return i18n.English(e.Message()) }

// Message is the refusal as a message.
func (e *WrongAudienceError) Message() i18n.Message {
	if e.Audience == AudienceAgent {
		return i18n.M("server.tokens.agentOnly", "token", e.Token)
	}
	return i18n.M("server.tokens.apiOnly", "token", e.Token)
}

// StatusCode makes the API answer 403 Forbidden: the token is genuine, but
// not for this door.
func (e *WrongAudienceError) StatusCode() int { return http.StatusForbidden }

// CheckAudience returns a *WrongAudienceError unless t is for audience.
// A token from before audiences existed is an API token.
func CheckAudience(t *Token, audience string) error {
	got := t.Audience
	if got == "" {
		got = AudienceAPI
	}
	if got != audience {
		return &WrongAudienceError{Token: t.Name, Audience: got}
	}
	return nil
}

// Expired reports whether the token has stopped working by now.
func (t Token) Expired(now time.Time) bool {
	return t.ExpiresAt != nil && !now.Before(*t.ExpiresAt)
}

func (t Token) snapshot() map[string]any {
	snap := map[string]any{"id": t.ID, "user_id": t.UserID, "name": t.Name, "role": t.Role}
	// The keys of ADR 0031's phase 2 appear only when set, so a token's
	// history from before it reads the same.
	if t.ExpiresAt != nil {
		snap["expires_at"] = t.ExpiresAt.UTC().Format(time.RFC3339)
	}
	if t.Permissions != nil {
		snap["permissions"] = t.Permissions.V
	}
	if t.RateLimit != nil {
		snap["rate_limit"] = *t.RateLimit
	}
	if t.RotatedAt != nil {
		snap["rotated_at"] = t.RotatedAt.UTC().Format(time.RFC3339)
	}
	// ADR 0039's keys appear only on agent tokens.
	if t.Agent() {
		snap["audience"] = t.Audience
	}
	if t.Private != nil {
		snap["private"] = t.Private.V
	}
	return snap
}

// TokenExceedsUserError refuses a token whose role allows more than its
// user's role does now, such as an Editor token after its user became a
// Viewer. A token never does more than its user (ADR 0031).
//
// The token is refused rather than narrowed to what both roles allow: that
// overlap is a role nobody wrote or can read in the admin, and a token that
// silently does less than its role says is harder to debug than one that
// stops with this message. The fix is a new token, or giving the user back
// what they had.
type TokenExceedsUserError struct {
	Token     string // the token's name
	TokenRole string // the label of the token's role
	UserRole  string // the label of the user's role
}

func (e *TokenExceedsUserError) Error() string {
	return fmt.Sprintf("The token %q no longer works: its role, %s, allows more than its user's role, %s. "+
		"A token never does more than its user. Create a new token with a role the user's role covers, and revoke this one.",
		e.Token, e.TokenRole, e.UserRole)
}

// StatusCode makes the API answer 403 Forbidden. The token is genuine, so
// a 401 would wrongly suggest that its text is mistyped or revoked.
func (e *TokenExceedsUserError) StatusCode() int { return http.StatusForbidden }

// TokenUserDeactivatedError refuses a token whose user is deactivated (ADR
// 0038). The token is kept, and works again when its user is reactivated.
type TokenUserDeactivatedError struct {
	Token string // the token's name
}

func (e *TokenUserDeactivatedError) Error() string { return "This token's user is deactivated." }

// StatusCode makes the API answer 401 Unauthorized: the token does not
// authenticate anyone for now, as a deleted user's token does not.
func (e *TokenUserDeactivatedError) StatusCode() int { return http.StatusUnauthorized }

// TokenExpiredError refuses a token past its expiry date (ADR 0031). It
// says when, so whoever runs the program knows it was not mistyped.
type TokenExpiredError struct {
	Token     string    // the token's name
	ExpiredAt time.Time // when it stopped working
}

func (e *TokenExpiredError) Error() string { return i18n.English(e.Message()) }

// Message is the refusal as a message, for the admin.
func (e *TokenExpiredError) Message() i18n.Message {
	return i18n.M("server.tokens.expiredOn", "date", e.ExpiredAt.UTC().Format("2006-01-02 15:04 UTC"))
}

// StatusCode makes the API answer 401 Unauthorized: the token no longer
// authenticates anyone.
func (e *TokenExpiredError) StatusCode() int { return http.StatusUnauthorized }

// checkToken returns nil when t may act now: its user still exists, is
// active, and the user's current role covers t's role. A missing user is
// store.ErrNotFound, a deactivated one a *TokenUserDeactivatedError, and a
// role that no longer covers the token's a *TokenExceedsUserError. It costs
// two small queries: the user and the roles.
func checkToken(ctx context.Context, t Token) error {
	u, err := FindUser(ctx, t.UserID)
	if err != nil {
		return err
	}
	if !u.Active() {
		return &TokenUserDeactivatedError{Token: t.Name}
	}
	policy, err := LoadPolicy(ctx)
	if err != nil {
		return err
	}
	tokenRole, _ := policy.Role(access.Role(t.Role))
	userRole, ok := policy.Role(access.Role(u.Role))
	if ok && userRole.Covers(tokenRole) {
		return nil
	}
	return &TokenExceedsUserError{Token: t.Name, TokenRole: roleLabel(tokenRole, t.Role), UserRole: roleLabel(userRole, u.Role)}
}

func roleLabel(def access.RoleDef, name string) string {
	if def.Label != "" {
		return def.Label
	}
	return name
}

// Token lifetimes (ADR 0031). The admin offers TokenLifetimes days or
// never, DefaultTokenLifetime first; other callers may ask for any number of
// days up to MaxTokenLifetime.
var TokenLifetimes = []int{30, 90, 365}

const (
	// DefaultTokenLifetime is the days a new token works unless told
	// otherwise.
	DefaultTokenLifetime = 90
	// DefaultAgentTokenLifetime is the days a new agent token works unless
	// told otherwise (ADR 0039): agent configurations are copied around
	// more than programs' secrets.
	DefaultAgentTokenLifetime = 30
	// MaxTokenLifetime is the most days a token may be given; longer is
	// "never".
	MaxTokenLifetime = 3650
	// MaxTokenRateLimit is the highest per-token limit, in requests a
	// minute.
	MaxTokenRateLimit = 100000
	// DefaultRotationGrace is how long a rotated token's old secret keeps
	// working unless told otherwise.
	DefaultRotationGrace = 24 * time.Hour
	// MaxRotationGrace is the longest grace period a rotation may give.
	MaxRotationGrace = 7 * 24 * time.Hour
)

// The expiry notifications a token's ExpiryNotice records.
const (
	NoticeExpiring = "expiring"
	NoticeExpired  = "expired"
)

// TokenInput describes a token to create.
type TokenInput struct {
	Name string
	Role access.Role
	// ExpiresIn is how many days the token works; 0 is never.
	ExpiresIn int
	// Scopes narrow the token below its role, in the role matrix's shape;
	// nil leaves it at its role. Every scope must be one the role allows.
	Scopes map[string][]access.Action
	// RateLimit is the most requests a minute the token may make; 0 uses
	// the site's TokenRateLimit.
	RateLimit int
	// Audience is AudienceAPI (the default) or AudienceAgent (ADR 0039).
	// An agent token always has scopes: nil Scopes gives it AgentScopes
	// on every collection. Its scopes may name collections, every
	// collection and the media library, nothing else.
	Audience string
	// Private names the collections whose private fields an agent token may
	// read, or AllCollections; agent tokens only.
	Private []string
}

// AgentScopes are an agent token's safe defaults on collections (ADR
// 0039), as far as role allows them: read (working copies included),
// create and update on each collection, and read and upload in the media
// library. Never publish or delete: a person ticks those.
func AgentScopes(role access.RoleDef, collections ...string) map[string][]access.Action {
	out := map[string][]access.Action{}
	add := func(subject string, actions ...access.Action) {
		for _, a := range actions {
			switch role.Reaches(a, subject) {
			case access.ReachAll:
				out[subject] = append(out[subject], a)
			case access.ReachOwn:
				// As far as the role allows: its own records (ADR 0043).
				out[subject] = append(out[subject], access.Own(a))
			}
		}
	}
	for _, c := range collections {
		add(c, access.Read, access.Preview, access.Create, access.Update)
	}
	add(access.Media, access.Read, access.Create)
	return access.NormalizeScopes(out)
}

// agentSubject reports whether an agent token's scopes may name subject:
// a collection, every collection, or the media library. Users, roles,
// tokens, the audit log and mail stay out of an agent's reach.
func agentSubject(subject string) bool {
	return subject == access.Media || subject == access.AllCollections || !strings.HasPrefix(subject, "@")
}

// CreateToken issues a token for user and returns the token text, which is
// shown once and never stored: Pannier keeps only its SHA-256 hash.
func CreateToken(ctx context.Context, actor access.Principal, user User, in TokenInput) (string, Token, error) {
	var errs i18n.Problems
	if strings.TrimSpace(in.Name) == "" {
		errs.Add("name", i18n.M("server.form.nameRequired"))
	}
	policy, err := LoadPolicy(ctx)
	if err != nil {
		return "", Token{}, err
	}
	tokenRole, ok := policy.Role(in.Role)
	userRole, _ := policy.Role(access.Role(user.Role))
	switch {
	case !NotAssignable(in.Role).IsZero():
		errs.Add("role", NotAssignable(in.Role))
	case !ok:
		errs.Add("role", i18n.M("server.users.unknownRole", "role", string(in.Role)))
	case !userRole.Covers(tokenRole):
		errs.Add("role", i18n.M("server.tokens.exceedsUser"))
	}
	if in.ExpiresIn < 0 || in.ExpiresIn > MaxTokenLifetime {
		errs.Add("expires_in", i18n.M("server.tokens.lifetimeInvalid", "count", MaxTokenLifetime))
	}
	if in.RateLimit < 0 || in.RateLimit > MaxTokenRateLimit {
		errs.Add("rate_limit", i18n.M("server.tokens.rateLimitInvalid", "count", MaxTokenRateLimit))
	}
	audience := cmp.Or(in.Audience, AudienceAPI)
	var private []string
	switch audience {
	case AudienceAPI:
		if len(in.Private) > 0 {
			errs.Add("private", i18n.M("server.tokens.privateAgentOnly"))
		}
	case AudienceAgent:
		if in.Scopes == nil && ok {
			in.Scopes = AgentScopes(tokenRole, access.AllCollections)
		}
		for subject := range in.Scopes {
			if !agentSubject(subject) {
				errs.Add("permissions", i18n.M("server.tokens.agentSubject"))
				break
			}
		}
		for _, name := range in.Private {
			name = strings.TrimSpace(name)
			if name == "" || (name != access.AllCollections && strings.HasPrefix(name, "@")) {
				errs.Add("private", i18n.M("server.tokens.agentSubject"))
				break
			}
			if !slices.Contains(private, name) {
				private = append(private, name)
			}
		}
		slices.Sort(private)
	default:
		errs.Add("audience", i18n.M("server.tokens.audienceInvalid"))
	}
	scopes := access.NormalizeScopes(in.Scopes)
	if scopes != nil {
		switch {
		case len(scopes) == 0:
			errs.Add("permissions", i18n.M("server.tokens.scopesEmpty"))
		// Scopes narrow actions only; the token keeps its role's field rules
		// (ADR 0043), so they are compared with those.
		case ok && !tokenRole.Covers(access.RoleDef{Permissions: scopes, Fields: tokenRole.Fields}):
			errs.Add("permissions", i18n.M("server.tokens.scopesExceedRole", "role", roleLabel(tokenRole, string(in.Role))))
		}
	}
	if !user.Active() {
		errs.Add("name", i18n.M("server.tokens.userDeactivated"))
	}
	if len(errs) > 0 {
		return "", Token{}, store.NewInvalidError(errs)
	}
	plain, err := newTokenText()
	if err != nil {
		return "", Token{}, err
	}
	now := date.Now(ctx).UTC()
	t, err := db.TransactionValue(ctx, func(ctx context.Context) (Token, error) {
		t := Token{UserID: user.ID, Name: strings.TrimSpace(in.Name), Role: string(in.Role), Hash: digest(plain), Audience: audience}
		changed := []string{"name", "role", "user_id"}
		if audience == AudienceAgent {
			changed = append(changed, "audience")
		}
		if len(private) > 0 {
			t.Private = &db.JSON[[]string]{V: private}
			changed = append(changed, "private")
		}
		if in.ExpiresIn > 0 {
			at := now.Add(time.Duration(in.ExpiresIn) * 24 * time.Hour)
			t.ExpiresAt = &at
			changed = append(changed, "expires_at")
		}
		if scopes != nil {
			t.Permissions = &db.JSON[map[string][]access.Action]{V: scopes}
			changed = append(changed, "permissions")
		}
		if in.RateLimit > 0 {
			limit := in.RateLimit
			t.RateLimit = &limit
			changed = append(changed, "rate_limit")
		}
		if err := model.Create(ctx, &t); err != nil {
			return Token{}, err
		}
		slices.Sort(changed)
		_, err := version.Append(ctx, actor, t.TableName(), t.ID, version.Created, changed, t.snapshot())
		return t, err
	})
	return plain, t, err
}

// newTokenText makes a token's text: the prefix and 256 bits from the
// operating system's CSPRNG.
func newTokenText() (string, error) {
	secret := make([]byte, 32)
	if _, err := rand.Read(secret); err != nil {
		return "", err
	}
	return brand.TokenPrefix + base64.RawURLEncoding.EncodeToString(secret), nil
}

// Rotation describes a rotation: a new secret with the same settings.
type Rotation struct {
	// Grace is how long the old secret keeps working, at most
	// MaxRotationGrace; 0 stops it at once. An expired token's old secret
	// stops at once whatever this says.
	Grace time.Duration
	// ExpiresIn is the new lifetime in days, 0 for never; nil keeps the
	// token's lifetime, counted from now.
	ExpiresIn *int
}

// RotateToken gives a token a new secret and returns its text, shown once.
// Name, role, scopes and limit stay; the lifetime starts again from now.
// The old secret keeps working for the grace period, so a program can be
// given the new one before the old one stops; a second rotation within the
// grace period ends the first one's old secret at once. Recorded as a
// version that names "secret" as changed, without its value.
func RotateToken(ctx context.Context, actor access.Principal, id string, r Rotation) (string, Token, error) {
	var errs i18n.Problems
	if r.Grace < 0 || r.Grace > MaxRotationGrace {
		errs.Add("grace", i18n.M("server.tokens.graceInvalid", "count", int(MaxRotationGrace/(24*time.Hour))))
	}
	if r.ExpiresIn != nil && (*r.ExpiresIn < 0 || *r.ExpiresIn > MaxTokenLifetime) {
		errs.Add("expires_in", i18n.M("server.tokens.lifetimeInvalid", "count", MaxTokenLifetime))
	}
	if len(errs) > 0 {
		return "", Token{}, store.NewInvalidError(errs)
	}
	plain, err := newTokenText()
	if err != nil {
		return "", Token{}, err
	}
	now := date.Now(ctx).UTC()
	t, err := db.TransactionValue(ctx, func(ctx context.Context) (Token, error) {
		t, err := model.Query[Token]().WhereEq("id", id).LockForUpdate().First(ctx)
		if db.IsNotFound(err) {
			return Token{}, store.ErrNotFound
		}
		if err != nil {
			return Token{}, err
		}
		changed := []string{"secret"}
		before := t.ExpiresAt
		grace := r.Grace
		if t.Expired(now) {
			grace = 0
		}
		days := t.LifetimeDays()
		if r.ExpiresIn != nil {
			days = *r.ExpiresIn
		}
		t.ExpiresAt = nil
		if days > 0 {
			at := now.Add(time.Duration(days) * 24 * time.Hour)
			t.ExpiresAt = &at
		}
		if !sameTime(before, t.ExpiresAt) {
			changed = append(changed, "expires_at")
		}
		t.PreviousHash, t.PreviousExpiresAt = nil, nil
		if grace > 0 {
			old, until := t.Hash, now.Add(grace)
			t.PreviousHash, t.PreviousExpiresAt = &old, &until
		}
		t.Hash = digest(plain)
		t.RotatedAt = &now
		t.ExpiryNotice = nil
		if err := model.Save(ctx, &t); err != nil {
			return Token{}, err
		}
		slices.Sort(changed)
		_, err = version.Append(ctx, actor, t.TableName(), t.ID, version.Updated, changed, t.snapshot())
		return t, err
	})
	return plain, t, err
}

// LifetimeDays is how many days the token was given when it was made or
// last rotated, or 0 for a token that never expires.
func (t Token) LifetimeDays() int {
	if t.ExpiresAt == nil {
		return 0
	}
	from := t.CreatedAt
	if t.RotatedAt != nil {
		from = *t.RotatedAt
	}
	days := int((t.ExpiresAt.Sub(from) + 12*time.Hour) / (24 * time.Hour))
	return max(days, 1)
}

func sameTime(a, b *time.Time) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.Equal(*b)
}

// FindToken returns the token matching the text a client sent, or nil when
// there is none or its user no longer exists. The API calls it on every
// request, so a change to the user or their role applies at once: a token
// whose role allows more than its user's current role returns a
// *TokenExceedsUserError, which the API sends as a 403 with its message.
// An expired token returns a *TokenExpiredError, recorded as
// token.expired_used at most once per token an hour. A rotated token's
// previous text works until its grace period ends.
//
// audience is where the token is being used (AudienceAPI or
// AudienceAgent). A token from another audience returns a
// *WrongAudienceError and is recorded as a refusal, not a use (ADR 0039),
// so token.used and last_used_at count only requests the token was
// allowed to make.
func FindToken(ctx context.Context, plain, audience string) (*Token, error) {
	if !strings.HasPrefix(plain, brand.TokenPrefix) {
		return nil, nil
	}
	want := digest(plain)
	t, err := model.Query[Token]().WhereEq("hash", want).OrWhereEq("previous_hash", want).First(ctx)
	if db.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	now := date.Now(ctx)
	// The lookup already matched the hash; comparing again in constant time
	// keeps the check correct even if the query is ever changed to a prefix
	// or index lookup.
	previous := false
	if subtle.ConstantTimeCompare([]byte(t.Hash), []byte(want)) != 1 {
		if t.PreviousHash == nil || subtle.ConstantTimeCompare([]byte(*t.PreviousHash), []byte(want)) != 1 ||
			t.PreviousExpiresAt == nil || !now.Before(*t.PreviousExpiresAt) {
			return nil, nil
		}
		previous = true
	}
	if t.Expired(now) {
		if err := noteExpiredUse(ctx, t); err != nil {
			return nil, err
		}
		return nil, &TokenExpiredError{Token: t.Name, ExpiredAt: *t.ExpiresAt}
	}
	var deactivated *TokenUserDeactivatedError
	if err := checkToken(ctx, t); errors.Is(err, store.ErrNotFound) {
		return nil, nil
	} else if errors.As(err, &deactivated) {
		if err := noteRefusal(ctx, t, "deactivated"); err != nil {
			return nil, err
		}
		return nil, err
	} else if err != nil {
		return nil, err
	}
	if err := CheckAudience(&t, audience); err != nil {
		if err := noteRefusal(ctx, t, "audience"); err != nil {
			return nil, err
		}
		return nil, err
	}
	if err := noteUse(ctx, &t, previous); err != nil {
		return nil, err
	}
	return &t, nil
}

// noteExpiredUse records that someone presented t after it expired:
// token.expired_used, at most once per token an hour (ADR 0031).
func noteExpiredUse(ctx context.Context, t Token) error {
	last, err := audit.LastEvent(ctx, audit.TokenExpiredUsed, t.ID)
	if err != nil {
		return err
	}
	// Audit events are stamped by the system clock, as noteUse compares.
	if !last.IsZero() && time.Since(last) < time.Hour {
		return nil
	}
	_, err = audit.Record(ctx, audit.Event{
		Event: audit.TokenExpiredUsed, Outcome: audit.Denied, Subject: t.TableName(), SubjectID: t.ID,
		Data: t.eventData(map[string]any{"expired_at": t.ExpiresAt.UTC().Format(time.RFC3339)}),
	}.Actor(t.Principal()))
	return err
}

// noteUse records that t was used: last_used_at and last_used_ip at most
// once a minute, or at once from a new address, and a token.used audit
// event at most once per token, per address, per hour (ADR 0031). The
// address is the request's, from its origin.
//
// previous says the client sent the secret from before the latest
// rotation; the event says so, so Activity shows who has not switched yet.
func noteUse(ctx context.Context, t *Token, previous bool) error {
	o, _ := audit.OriginOf(ctx)
	ip := o.IP
	lastIP := ""
	if t.LastUsedIP != nil {
		lastIP = *t.LastUsedIP
	}
	if t.LastUsedAt != nil && time.Since(*t.LastUsedAt) <= time.Minute && lastIP == ip {
		return nil
	}
	now := time.Now().UTC()
	var stored any
	if ip != "" {
		stored = ip
	}
	if _, err := db.Table(t.TableName()).WhereEq("id", t.ID).Update(ctx, db.Values{"last_used_at": now, "last_used_ip": stored}); err != nil {
		return err
	}
	t.LastUsedAt = &now
	t.LastUsedIP = nil
	if ip != "" {
		t.LastUsedIP = &ip
	}
	last, err := audit.LastTokenUse(ctx, t.ID, ip)
	if err != nil {
		return err
	}
	if !last.IsZero() && now.Sub(last) < time.Hour {
		return nil
	}
	data := t.eventData(nil)
	if previous {
		data["previous_secret"] = true
	}
	_, err = audit.Record(ctx, audit.Event{
		Event: audit.TokenUsed, Subject: t.TableName(), SubjectID: t.ID, Data: data,
	}.Actor(t.Principal()))
	return err
}

// noteRefusal records that t was refused for reason: "deactivated" (its
// user is) or "audience" (it was sent outside its audience, ADR 0039). It
// is a token.used audit event with the outcome denied, at most once per
// token, per address, per hour, like noteUse. The token's last use is not
// changed.
func noteRefusal(ctx context.Context, t Token, reason string) error {
	o, _ := audit.OriginOf(ctx)
	last, err := audit.LastTokenDenial(ctx, t.ID, o.IP)
	if err != nil {
		return err
	}
	if !last.IsZero() && time.Since(last) < time.Hour {
		return nil
	}
	_, err = audit.Record(ctx, audit.Event{
		Event: audit.TokenUsed, Outcome: audit.Denied, Subject: t.TableName(), SubjectID: t.ID,
		Data: t.eventData(map[string]any{"reason": reason}),
	}.Actor(t.Principal()))
	return err
}

// eventData is the data of an audit event about t, with more: its name,
// its user and, for an agent token (ADR 0039), its audience, so Activity
// calls it an agent token.
func (t Token) eventData(more map[string]any) map[string]any {
	data := map[string]any{"title": t.Name, "user_id": t.UserID}
	if t.Agent() {
		data["audience"] = t.Audience
	}
	maps.Copy(data, more)
	return data
}

// ListTokens returns a user's tokens, newest first.
func ListTokens(ctx context.Context, userID string) ([]Token, error) {
	return model.Query[Token]().WhereEq("user_id", userID).OrderByDesc("created_at").Get(ctx)
}

// RevokeToken deletes a token so it stops working at once.
func RevokeToken(ctx context.Context, actor access.Principal, id string) error {
	return db.Transaction(ctx, func(ctx context.Context) error {
		t, err := model.Query[Token]().WhereEq("id", id).First(ctx)
		if db.IsNotFound(err) {
			return store.ErrNotFound
		}
		if err != nil {
			return err
		}
		return deleteToken(ctx, actor, t)
	})
}

// deleteToken deletes t and records the deletion as a version. The caller
// holds the transaction.
func deleteToken(ctx context.Context, actor access.Principal, t Token) error {
	if err := model.Delete(ctx, &t); err != nil {
		return err
	}
	_, err := version.Append(ctx, actor, t.TableName(), t.ID, version.Deleted, nil, t.snapshot())
	return err
}

// FindPrincipal returns the user or token with this ID as a principal, as
// it is now, or store.ErrNotFound. Scheduled publishing uses it to check
// that whoever set a schedule may still publish. A token whose user no
// longer exists is not found; a deactivated user is store.ErrDeactivated;
// a token whose user is deactivated, or whose role allows more than its
// user's current role, returns a *store.DeniedError that says so.
func FindPrincipal(ctx context.Context, kind access.PrincipalKind, id string) (access.Principal, error) {
	switch kind {
	case access.User:
		u, err := FindUser(ctx, id)
		if err != nil {
			return access.Principal{}, err
		}
		if !u.Active() {
			return access.Principal{}, store.ErrDeactivated
		}
		return u.Principal(), nil
	case access.Token:
		t, err := model.Query[Token]().WhereEq("id", id).First(ctx)
		if db.IsNotFound(err) {
			return access.Principal{}, store.ErrNotFound
		}
		if err != nil {
			return access.Principal{}, err
		}
		if t.Expired(date.Now(ctx)) {
			expired := &TokenExpiredError{Token: t.Name, ExpiredAt: *t.ExpiresAt}
			return access.Principal{}, &store.DeniedError{Decision: access.Deny(expired.Message())}
		}
		var (
			exceeds     *TokenExceedsUserError
			deactivated *TokenUserDeactivatedError
		)
		if err := checkToken(ctx, t); errors.As(err, &exceeds) {
			return access.Principal{}, &store.DeniedError{Decision: access.Decision{Reason: exceeds.Error()}}
		} else if errors.As(err, &deactivated) {
			return access.Principal{}, &store.DeniedError{Decision: access.Decision{Reason: deactivated.Error()}}
		} else if err != nil {
			return access.Principal{}, err
		}
		return t.Principal(), nil
	}
	return access.Principal{}, store.ErrNotFound
}

func digest(plain string) string {
	sum := sha256.Sum256([]byte(plain))
	return hex.EncodeToString(sum[:])
}

// ListAgentTokens returns every agent token (ADR 0039), for pannier:doctor.
func ListAgentTokens(ctx context.Context) ([]Token, error) {
	return model.Query[Token]().WhereEq("audience", AudienceAgent).OrderBy("created_at").Get(ctx)
}

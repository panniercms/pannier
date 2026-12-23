package accounts

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/go-webauthn/webauthn/protocol"
	"github.com/go-webauthn/webauthn/protocol/webauthncose"
	"github.com/go-webauthn/webauthn/webauthn"
	"github.com/google/uuid"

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

// Passkeys (ADR 0038, phase 2a). A passkey is a key pair an authenticator
// (a phone, a laptop, a password manager, a security key) keeps for one
// site. Pannier stores the public half and checks signatures made with the
// private half, which never leaves the device. Pannier owns no private keys.
//
// The WebAuthn ceremonies are github.com/go-webauthn/webauthn's, with
// attestation "none", so the library's metadata service and attestation
// formats are never used. This file keeps what is Pannier's: the table, the
// versions, the rules on how many ways in a user must keep, and the
// ceremony state the admin puts in the session.

// Passkey is a passkey a user registered. Versioned like a token: created,
// renamed and deleted, with the name, AAGUID and creation date in the
// snapshot, never the public key.
type Passkey struct {
	ID     string `json:"id" db:",uuid"`
	UserID string `json:"user_id"`
	Name   string `json:"name"`
	// CredentialID is the authenticator's ID for the credential, unique.
	CredentialID []byte `json:"-"`
	// PublicKey is the COSE public key. Not secret, but there is no reason
	// to show it.
	PublicKey []byte `json:"-"`
	// SignCount is the authenticator's signature counter at the last use;
	// 0 for synced passkeys, which do not count.
	SignCount int64 `json:"-"`
	// AAGUID names the authenticator's model, as a UUID, or nil when the
	// authenticator gave none (all zeros).
	AAGUID     *string            `json:"aaguid"`
	Transports *db.JSON[[]string] `json:"-"`
	// BackupEligible and BackupState are the authenticator's backup flags:
	// whether the passkey may be synced, and whether it is.
	BackupEligible bool       `json:"backup_eligible"`
	BackupState    bool       `json:"backup_state"`
	LastUsedAt     *time.Time `json:"last_used_at"`
	// LastUsedIP is the address of the last sign-in with it, as the IP
	// setting keeps it (Config.AuditIPs), or nil.
	LastUsedIP *string   `json:"last_used_ip"`
	CreatedAt  time.Time `json:"created_at"`
	UpdatedAt  time.Time `json:"updated_at"`
}

// TableName keeps passkeys in Pannier's own table.
func (Passkey) TableName() string { return brand.Table("passkeys") }

func (p Passkey) snapshot() map[string]any {
	var aaguid any
	if p.AAGUID != nil {
		aaguid = *p.AAGUID
	}
	return map[string]any{
		"id": p.ID, "user_id": p.UserID, "name": p.Name, "aaguid": aaguid,
		"created_at": p.CreatedAt.UTC().Format(time.RFC3339),
	}
}

// credential is p as the WebAuthn library knows it.
func (p Passkey) credential() webauthn.Credential {
	c := webauthn.Credential{
		ID:        p.CredentialID,
		PublicKey: p.PublicKey,
		Flags: webauthn.CredentialFlags{
			UserPresent: true, UserVerified: true, BackupEligible: p.BackupEligible, BackupState: p.BackupState,
		},
		Authenticator: webauthn.Authenticator{SignCount: uint32(max(p.SignCount, 0))},
	}
	if p.AAGUID != nil {
		if id, err := uuid.Parse(*p.AAGUID); err == nil {
			c.Authenticator.AAGUID = id[:]
		}
	}
	if p.Transports != nil {
		for _, t := range p.Transports.V {
			c.Transport = append(c.Transport, protocol.AuthenticatorTransport(t))
		}
	}
	return c
}

// PasskeysMigration creates pannier_passkeys (ADR 0038, section 9). A
// user's passkeys go when the user does. A user without a password keeps
// an empty password hash, as a service account does, so the users table
// is not changed.
var PasskeysMigration = db.Migration{
	Name: "2026_12_10_000100_create_pannier_passkeys_table",
	Run: func(ctx context.Context) error {
		return schema.Create(ctx, brand.Table("passkeys"), func(table *schema.Blueprint) {
			table.UUID("id").Primary()
			table.UUID("user_id").Index()
			table.Foreign("user_id").References(brand.Table("users"), "id").CascadeOnDelete()
			table.String("name").Length(MaxPasskeyName)
			table.Binary("credential_id").Unique()
			table.Binary("public_key")
			table.BigInteger("sign_count").Default(0)
			table.String("aaguid").Length(36).Nullable()
			table.JSON("transports").Nullable()
			table.Boolean("backup_eligible").Default(false)
			table.Boolean("backup_state").Default(false)
			table.Timestamp("last_used_at").Nullable()
			table.String("last_used_ip").Length(45).Nullable()
			table.Timestamps()
		})
	},
}

// MaxPasskeyName is the longest name a passkey may have.
const MaxPasskeyName = 100

// MinPasskeysWithoutPassword is how many passkeys a user without a password
// must keep (ADR 0038, question 13): one lost phone must not lock anyone out.
const MinPasskeysWithoutPassword = 2

// CeremonyLifetime is how long a passkey challenge works (ADR 0038,
// section 7): 5 minutes, and once.
const CeremonyLifetime = 5 * time.Minute

// HasPassword reports whether the user can sign in with a password. A user
// who removed theirs (ADR 0038) and a service account have none.
func (u User) HasPassword() bool { return u.Password != "" }

// --- The relying party -------------------------------------------------------

// RelyingParty is the site passkeys are made for: its ID, a domain the
// browser checks the page's address against, and the origins the admin is
// served from, which Pannier checks every response against.
type RelyingParty struct {
	// ID is the relying party ID: the host of APP_URL, or
	// Config.Passkeys.RPID.
	ID string
	// Origins are the admin's origins, such as "https://example.com".
	Origins []string
	// Name is what authenticators show beside the passkey.
	Name string
}

// ErrPasskeysUnavailable is returned when no relying party can be made:
// APP_URL is not set, or its host is an IP address, which WebAuthn does
// not accept as a relying party ID.
var ErrPasskeysUnavailable = errors.New("accounts: passkeys need a host name in APP_URL or Config.Passkeys.RPID")

// NewRelyingParty makes the relying party from the application's URL and
// the optional ID and origins of Config.Passkeys. The ID defaults to the
// URL's host and the origins to the URL's origin. An ID must be the host of
// every origin or a parent domain of it, as browsers require.
func NewRelyingParty(appURL, rpID string, origins []string) (RelyingParty, error) {
	rp := RelyingParty{ID: strings.ToLower(strings.TrimSpace(rpID)), Name: brand.Name}
	if u, err := url.Parse(strings.TrimSpace(appURL)); err == nil && u.Host != "" && (u.Scheme == "http" || u.Scheme == "https") {
		if rp.ID == "" {
			rp.ID = strings.ToLower(u.Hostname())
		}
		if len(origins) == 0 {
			origins = []string{u.Scheme + "://" + u.Host}
		}
	}
	for _, o := range origins {
		o = strings.TrimRight(strings.TrimSpace(o), "/")
		u, err := url.Parse(o)
		if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") || u.Path != "" {
			return RelyingParty{}, fmt.Errorf("accounts: the passkey origin %q is not an origin such as https://example.com", o)
		}
		if !CoversHost(rp.ID, u.Hostname()) {
			return RelyingParty{}, fmt.Errorf("accounts: the passkey relying party ID %q is neither the host of %q nor a parent domain of it", rp.ID, o)
		}
		rp.Origins = append(rp.Origins, strings.ToLower(o))
	}
	if rp.ID == "" || net.ParseIP(rp.ID) != nil || len(rp.Origins) == 0 {
		return RelyingParty{}, ErrPasskeysUnavailable
	}
	if err := protocol.ValidateRPID(rp.ID); err != nil {
		return RelyingParty{}, fmt.Errorf("accounts: the passkey relying party ID %q is not a domain: %w", rp.ID, err)
	}
	return rp, nil
}

// CoversHost reports whether a relying party ID may be used on host: it is
// the host, or a parent domain of it.
func CoversHost(rpID, host string) bool {
	host = strings.ToLower(host)
	return rpID != "" && (host == rpID || strings.HasSuffix(host, "."+rpID))
}

func (rp RelyingParty) webauthn() (*webauthn.WebAuthn, error) {
	required := true
	return webauthn.New(&webauthn.Config{
		RPID: rp.ID, RPDisplayName: rp.Name, RPOrigins: rp.Origins,
		// No device vetting (ADR 0038): no metadata service, no attestation
		// statements to check.
		AttestationPreference: protocol.PreferNoAttestation,
		AuthenticatorSelection: protocol.AuthenticatorSelection{
			ResidentKey: protocol.ResidentKeyRequirementRequired, RequireResidentKey: &required,
			UserVerification: protocol.VerificationRequired,
		},
		Timeouts: webauthn.TimeoutsConfig{
			Login:        webauthn.TimeoutConfig{Enforce: true, Timeout: CeremonyLifetime, TimeoutUVD: CeremonyLifetime},
			Registration: webauthn.TimeoutConfig{Enforce: true, Timeout: CeremonyLifetime, TimeoutUVD: CeremonyLifetime},
		},
	})
}

// algorithms are the signature algorithms Pannier accepts (ADR 0038):
// ES256, EdDSA and RS256, in the order of preference.
var algorithms = []protocol.CredentialParameter{
	{Type: protocol.PublicKeyCredentialType, Algorithm: webauthncose.AlgES256},
	{Type: protocol.PublicKeyCredentialType, Algorithm: webauthncose.AlgEdDSA},
	{Type: protocol.PublicKeyCredentialType, Algorithm: webauthncose.AlgRS256},
}

// passkeyUser is a user as the WebAuthn library knows them. The user handle
// is the user's ID: a random UUID, never their email address.
type passkeyUser struct {
	u     User
	creds []webauthn.Credential
}

func (p passkeyUser) WebAuthnID() []byte                         { return []byte(p.u.ID) }
func (p passkeyUser) WebAuthnName() string                       { return p.u.Email }
func (p passkeyUser) WebAuthnDisplayName() string                { return p.u.Name }
func (p passkeyUser) WebAuthnCredentials() []webauthn.Credential { return p.creds }

func loadPasskeyUser(ctx context.Context, u User) (passkeyUser, []Passkey, error) {
	keys, err := ListPasskeys(ctx, u.ID)
	if err != nil {
		return passkeyUser{}, nil, err
	}
	pu := passkeyUser{u: u}
	for _, k := range keys {
		pu.creds = append(pu.creds, k.credential())
	}
	return pu, keys, nil
}

// --- Ceremonies ----------------------------------------------------------------

// The purposes of a ceremony, each with its own place in the session.
const (
	// CeremonyRegister adds a passkey on Account.
	CeremonyRegister = "register"
	// CeremonySignIn signs in on the sign-in page, with the button or the
	// email field's autofill.
	CeremonySignIn = "sign-in"
	// CeremonyConfirm proves who the signed-in person is before a change
	// to how they sign in.
	CeremonyConfirm = "confirm"
)

// Ceremony is what the server keeps between sending a challenge and
// checking the answer: the library's session data and what it was for. It
// is kept in the session for CeremonyLifetime and used once.
type Ceremony struct {
	Purpose string               `json:"purpose"`
	UserID  string               `json:"user_id,omitempty"`
	Data    webauthn.SessionData `json:"data"`
}

// Encode is the ceremony as text, for the session.
func (c Ceremony) Encode() string {
	b, _ := json.Marshal(c)
	return string(b)
}

// Challenge is the ceremony's challenge, which the admin claims once in the
// cache store.
func (c Ceremony) Challenge() string { return c.Data.Challenge }

// DecodeCeremony reads a ceremony back from the session. It returns a
// *PasskeyError with the reason "expired" when there is none, it is for
// another purpose, or its time is up.
func DecodeCeremony(text, purpose string, now time.Time) (Ceremony, error) {
	var c Ceremony
	if text == "" || json.Unmarshal([]byte(text), &c) != nil || c.Purpose != purpose || c.Data.Challenge == "" {
		return Ceremony{}, &PasskeyError{Reason: PasskeyExpired}
	}
	if !c.Data.Expires.IsZero() && !now.Before(c.Data.Expires) {
		return Ceremony{}, &PasskeyError{Reason: PasskeyExpired}
	}
	return c, nil
}

// The reasons a passkey is refused, as auth.sign_in_failed records them.
const (
	// PasskeyExpired: no challenge, one for something else, one used
	// already, or one older than CeremonyLifetime.
	PasskeyExpired = "expired"
	// PasskeyUnknown: no passkey here has the credential ID.
	PasskeyUnknown = "unknown"
	// PasskeyInvalid: the answer did not verify (origin, relying party,
	// challenge, user verification, signature).
	PasskeyInvalid = "invalid"
	// PasskeyCounter: the signature counter did not go up, so the passkey
	// may have been copied (ADR 0038).
	PasskeyCounter = "counter"
)

// PasskeyError refuses a passkey. User is the passkey's user when known.
type PasskeyError struct {
	Reason string
	User   *User
	// Passkey is the passkey that was refused, when known.
	Passkey *Passkey
	Err     error
}

func (e *PasskeyError) Error() string {
	if e.Err != nil {
		return "accounts: passkey refused (" + e.Reason + "): " + e.Err.Error()
	}
	return "accounts: passkey refused (" + e.Reason + ")"
}

func (e *PasskeyError) Unwrap() error { return e.Err }

// Message is the refusal for the person.
func (e *PasskeyError) Message() i18n.Message {
	switch e.Reason {
	case PasskeyExpired:
		return i18n.M("server.passkeys.expired")
	case PasskeyUnknown:
		return i18n.M("server.passkeys.unknown")
	case PasskeyCounter:
		return i18n.M("server.passkeys.counter")
	}
	return i18n.M("server.passkeys.failed")
}

// BeginRegistration starts adding a passkey for u: the options for the
// browser's navigator.credentials.create, as JSON, and the ceremony to keep.
// The user's passkeys are excluded, so an authenticator that already holds
// one says so instead of making a second.
func BeginRegistration(ctx context.Context, rp RelyingParty, u User) ([]byte, Ceremony, error) {
	if err := mayHavePasskeys(u); err != nil {
		return nil, Ceremony{}, err
	}
	w, err := rp.webauthn()
	if err != nil {
		return nil, Ceremony{}, err
	}
	pu, _, err := loadPasskeyUser(ctx, u)
	if err != nil {
		return nil, Ceremony{}, err
	}
	var exclude []protocol.CredentialDescriptor
	for _, c := range pu.creds {
		exclude = append(exclude, c.Descriptor())
	}
	creation, data, err := w.BeginRegistration(pu,
		webauthn.WithCredentialParameters(algorithms),
		webauthn.WithExclusions(exclude),
		webauthn.WithConveyancePreference(protocol.PreferNoAttestation),
		webauthn.WithResidentKeyRequirement(protocol.ResidentKeyRequirementRequired),
	)
	if err != nil {
		return nil, Ceremony{}, err
	}
	options, err := json.Marshal(creation)
	if err != nil {
		return nil, Ceremony{}, err
	}
	return options, Ceremony{Purpose: CeremonyRegister, UserID: u.ID, Data: *data}, nil
}

// mayHavePasskeys refuses passkeys for a service account, which cannot
// sign in, and a deactivated user.
func mayHavePasskeys(u User) error {
	switch {
	case u.IsService():
		return store.NewConflictError(i18n.M("server.passkeys.service"))
	case !u.Active():
		return store.NewConflictError(i18n.M("server.users.isDeactivated", "user", u.Name))
	}
	return nil
}

// FinishRegistration checks the browser's answer to a registration
// ceremony and stores the passkey, named name or, when name is empty, after
// its authenticator (KnownAuthenticator) or else fallback. It returns a
// *PasskeyError when the answer does not verify, and records the passkey as
// a version.
func FinishRegistration(ctx context.Context, actor access.Principal, rp RelyingParty, c Ceremony, userID string, response []byte, name, fallback string) (Passkey, error) {
	if c.Purpose != CeremonyRegister || c.UserID != userID {
		return Passkey{}, &PasskeyError{Reason: PasskeyExpired}
	}
	w, err := rp.webauthn()
	if err != nil {
		return Passkey{}, err
	}
	parsed, err := protocol.ParseCredentialCreationResponseBytes(response)
	if err != nil {
		return Passkey{}, &PasskeyError{Reason: PasskeyInvalid, Err: err}
	}
	return db.TransactionValue(ctx, func(ctx context.Context) (Passkey, error) {
		u, err := findForUpdate(ctx, userID)
		if err != nil {
			return Passkey{}, err
		}
		if err := mayHavePasskeys(u); err != nil {
			return Passkey{}, err
		}
		pu, _, err := loadPasskeyUser(ctx, u)
		if err != nil {
			return Passkey{}, err
		}
		cred, err := w.CreateCredential(pu, c.Data, parsed)
		if err != nil {
			return Passkey{}, &PasskeyError{Reason: PasskeyInvalid, User: &u, Err: err}
		}
		if !cred.Flags.UserVerified {
			return Passkey{}, &PasskeyError{Reason: PasskeyInvalid, User: &u, Err: errors.New("user verification is required")}
		}
		if taken, err := model.Query[Passkey]().WhereEq("credential_id", cred.ID).Exists(ctx); err != nil {
			return Passkey{}, err
		} else if taken {
			return Passkey{}, store.NewConflictError(i18n.M("server.passkeys.alreadyAdded"))
		}
		p := Passkey{
			UserID: u.ID, CredentialID: cred.ID, PublicKey: cred.PublicKey,
			SignCount: int64(cred.Authenticator.SignCount), BackupEligible: cred.Flags.BackupEligible, BackupState: cred.Flags.BackupState,
		}
		if id, err := uuid.FromBytes(cred.Authenticator.AAGUID); err == nil && id != uuid.Nil {
			s := id.String()
			p.AAGUID = &s
		}
		if len(cred.Transport) > 0 {
			ts := make([]string, 0, len(cred.Transport))
			for _, t := range cred.Transport {
				ts = append(ts, string(t))
			}
			p.Transports = &db.JSON[[]string]{V: ts}
		}
		p.Name = strings.TrimSpace(name)
		if p.Name == "" {
			p.Name = SuggestedPasskeyName(p.AAGUID, fallback)
		}
		if err := checkPasskeyName(p.Name); err != nil {
			return Passkey{}, err
		}
		if err := model.Create(ctx, &p); err != nil {
			return Passkey{}, err
		}
		_, err = version.Append(ctx, actor, p.TableName(), p.ID, version.Created, []string{"aaguid", "name", "user_id"}, p.snapshot())
		return p, err
	})
}

func checkPasskeyName(name string) error {
	var errs i18n.Problems
	switch {
	case strings.TrimSpace(name) == "":
		errs.Add("name", i18n.M("server.form.nameRequired"))
	case utf8.RuneCountInString(name) > MaxPasskeyName:
		errs.Add("name", i18n.M("server.passkeys.nameTooLong", "count", MaxPasskeyName))
	}
	if len(errs) > 0 {
		return store.NewInvalidError(errs)
	}
	return nil
}

// BeginSignIn starts signing in with a passkey on the sign-in page: no user
// is named, and the authenticator offers the passkeys it holds for the site
// (discoverable credentials). conditional asks for the email field's
// autofill instead of a dialog.
func BeginSignIn(rp RelyingParty, conditional bool) ([]byte, Ceremony, error) {
	w, err := rp.webauthn()
	if err != nil {
		return nil, Ceremony{}, err
	}
	mediation := protocol.MediationDefault
	if conditional {
		mediation = protocol.MediationConditional
	}
	assertion, data, err := w.BeginDiscoverableMediatedLogin(mediation, webauthn.WithUserVerification(protocol.VerificationRequired))
	if err != nil {
		return nil, Ceremony{}, err
	}
	options, err := json.Marshal(assertion)
	if err != nil {
		return nil, Ceremony{}, err
	}
	return options, Ceremony{Purpose: CeremonySignIn, Data: *data}, nil
}

// BeginConfirm starts proving that the signed-in user u holds one of their
// passkeys, before a change to how they sign in.
func BeginConfirm(ctx context.Context, rp RelyingParty, u User) ([]byte, Ceremony, error) {
	w, err := rp.webauthn()
	if err != nil {
		return nil, Ceremony{}, err
	}
	pu, keys, err := loadPasskeyUser(ctx, u)
	if err != nil {
		return nil, Ceremony{}, err
	}
	if len(keys) == 0 {
		return nil, Ceremony{}, &PasskeyError{Reason: PasskeyUnknown, User: &u}
	}
	assertion, data, err := w.BeginLogin(pu, webauthn.WithUserVerification(protocol.VerificationRequired))
	if err != nil {
		return nil, Ceremony{}, err
	}
	options, err := json.Marshal(assertion)
	if err != nil {
		return nil, Ceremony{}, err
	}
	return options, Ceremony{Purpose: CeremonyConfirm, UserID: u.ID, Data: *data}, nil
}

// FinishSignIn checks the browser's answer to a sign-in ceremony and returns
// the passkey's user and the passkey, whose counter, flags and last use it
// updates. ip is the address to keep as the last use, "" for none. It
// returns a *PasskeyError, with the user when known; the caller records
// it. It does not check that the user is active: the caller does, so that
// only someone with the passkey learns that the account is deactivated.
func FinishSignIn(ctx context.Context, rp RelyingParty, c Ceremony, response []byte, ip string) (User, Passkey, error) {
	if c.Purpose != CeremonySignIn {
		return User{}, Passkey{}, &PasskeyError{Reason: PasskeyExpired}
	}
	w, err := rp.webauthn()
	if err != nil {
		return User{}, Passkey{}, err
	}
	parsed, err := protocol.ParseCredentialRequestResponseBytes(response)
	if err != nil {
		return User{}, Passkey{}, &PasskeyError{Reason: PasskeyInvalid, Err: err}
	}
	var (
		owner User
		key   Passkey
	)
	find := func(rawID, userHandle []byte) (webauthn.User, error) {
		p, err := model.Query[Passkey]().WhereEq("credential_id", rawID).First(ctx)
		if err != nil {
			return nil, err
		}
		u, err := FindUser(ctx, p.UserID)
		if err != nil {
			return nil, err
		}
		owner, key = u, p
		pu, _, err := loadPasskeyUser(ctx, u)
		return pu, err
	}
	_, cred, err := w.ValidatePasskeyLogin(find, c.Data, parsed)
	if err != nil {
		if owner.ID == "" {
			return User{}, Passkey{}, &PasskeyError{Reason: PasskeyUnknown, Err: err}
		}
		return User{}, Passkey{}, &PasskeyError{Reason: PasskeyInvalid, User: &owner, Passkey: &key, Err: err}
	}
	if err := usePasskey(ctx, &key, cred, parsed, ip); err != nil {
		var refused *PasskeyError
		if errors.As(err, &refused) {
			refused.User = &owner
		}
		return User{}, Passkey{}, err
	}
	return owner, key, nil
}

// FinishConfirm checks the browser's answer to a confirm ceremony for the
// signed-in user u, and updates the passkey's counter and last use.
func FinishConfirm(ctx context.Context, rp RelyingParty, c Ceremony, u User, response []byte, ip string) (Passkey, error) {
	if c.Purpose != CeremonyConfirm || c.UserID != u.ID {
		return Passkey{}, &PasskeyError{Reason: PasskeyExpired, User: &u}
	}
	w, err := rp.webauthn()
	if err != nil {
		return Passkey{}, err
	}
	parsed, err := protocol.ParseCredentialRequestResponseBytes(response)
	if err != nil {
		return Passkey{}, &PasskeyError{Reason: PasskeyInvalid, User: &u, Err: err}
	}
	pu, keys, err := loadPasskeyUser(ctx, u)
	if err != nil {
		return Passkey{}, err
	}
	cred, err := w.ValidateLogin(pu, c.Data, parsed)
	if err != nil {
		return Passkey{}, &PasskeyError{Reason: PasskeyInvalid, User: &u, Err: err}
	}
	i := slices.IndexFunc(keys, func(k Passkey) bool { return bytes.Equal(k.CredentialID, cred.ID) })
	if i < 0 {
		return Passkey{}, &PasskeyError{Reason: PasskeyUnknown, User: &u}
	}
	key := keys[i]
	if err := usePasskey(ctx, &key, cred, parsed, ip); err != nil {
		var refused *PasskeyError
		if errors.As(err, &refused) {
			refused.User = &u
		}
		return Passkey{}, err
	}
	return key, nil
}

// usePasskey checks the signature counter and records the use. A counter
// that did not go up (when either is non-zero) means the passkey may have
// been copied: it is refused, and the stored counter is left alone. Synced
// passkeys report 0, which is accepted.
func usePasskey(ctx context.Context, key *Passkey, cred *webauthn.Credential, parsed *protocol.ParsedCredentialAssertionData, ip string) error {
	if cred.Authenticator.CloneWarning {
		return &PasskeyError{Reason: PasskeyCounter, Passkey: key}
	}
	// Stamped by the system clock, as token use is.
	now := time.Now().UTC()
	values := db.Values{
		"sign_count": int64(cred.Authenticator.SignCount), "backup_state": parsed.Response.AuthenticatorData.Flags.HasBackupState(),
		"last_used_at": now, "last_used_ip": nil,
	}
	if ip != "" {
		values["last_used_ip"] = ip
	}
	if _, err := db.Table(key.TableName()).WhereEq("id", key.ID).Update(ctx, values); err != nil {
		return err
	}
	key.SignCount = int64(cred.Authenticator.SignCount)
	key.BackupState = parsed.Response.AuthenticatorData.Flags.HasBackupState()
	key.LastUsedAt = &now
	key.LastUsedIP = nil
	if ip != "" {
		key.LastUsedIP = &ip
	}
	return nil
}

// --- Managing passkeys ------------------------------------------------------

// ListPasskeys returns a user's passkeys, oldest first.
func ListPasskeys(ctx context.Context, userID string) ([]Passkey, error) {
	return model.Query[Passkey]().WhereEq("user_id", userID).OrderBy("created_at").OrderBy("id").Get(ctx)
}

// CountPasskeys returns how many passkeys a user has.
func CountPasskeys(ctx context.Context, userID string) (int, error) {
	return model.Query[Passkey]().WhereEq("user_id", userID).Count(ctx)
}

// findPasskey returns the user's passkey with the given ID.
func findPasskey(ctx context.Context, userID, id string) (Passkey, error) {
	p, err := model.Query[Passkey]().WhereEq("id", id).WhereEq("user_id", userID).First(ctx)
	if db.IsNotFound(err) {
		return Passkey{}, store.ErrNotFound
	}
	return p, err
}

// RenamePasskey names one of a user's passkeys, recorded as a version.
func RenamePasskey(ctx context.Context, actor access.Principal, userID, id, name string) (Passkey, error) {
	name = strings.TrimSpace(name)
	if err := checkPasskeyName(name); err != nil {
		return Passkey{}, err
	}
	return db.TransactionValue(ctx, func(ctx context.Context) (Passkey, error) {
		p, err := findPasskey(ctx, userID, id)
		if err != nil {
			return Passkey{}, err
		}
		if p.Name == name {
			return p, nil
		}
		p.Name = name
		if err := model.Save(ctx, &p); err != nil {
			return Passkey{}, err
		}
		_, err = version.Append(ctx, actor, p.TableName(), p.ID, version.Updated, []string{"name"}, p.snapshot())
		return p, err
	})
}

// DeletePasskey removes one of a user's passkeys, recorded as a version. It
// refuses when the user has no password and would be left with fewer than
// two passkeys (ADR 0038): self says whether the actor is the user, for the
// message.
func DeletePasskey(ctx context.Context, actor access.Principal, userID, id string) (Passkey, error) {
	return db.TransactionValue(ctx, func(ctx context.Context) (Passkey, error) {
		// The user's row is locked, so removing two passkeys at once, or a
		// passkey and the password, take turns and the second sees the first.
		u, err := findForUpdate(ctx, userID)
		if err != nil {
			return Passkey{}, err
		}
		p, err := findPasskey(ctx, userID, id)
		if err != nil {
			return Passkey{}, err
		}
		if !u.HasPassword() && !u.IsService() {
			n, err := CountPasskeys(ctx, userID)
			if err != nil {
				return Passkey{}, err
			}
			if n-1 < MinPasskeysWithoutPassword {
				if actor.Kind == access.User && actor.ID == u.ID {
					return Passkey{}, store.NewConflictError(i18n.M("server.passkeys.keepTwo", "count", MinPasskeysWithoutPassword))
				}
				return Passkey{}, store.NewConflictError(i18n.M("server.passkeys.keepTwoUser", "user", u.Name, "count", MinPasskeysWithoutPassword))
			}
		}
		// Your last second factor stays while your role requires one (ADR
		// 0038, note of 2026-12-11): another passkey or TOTP would remain.
		n, err := CountPasskeys(ctx, userID)
		if err != nil {
			return Passkey{}, err
		}
		totp, err := HasSecondFactor(ctx, userID)
		if err != nil {
			return Passkey{}, err
		}
		if err := keepRequiredFactor(ctx, actor, u, n > 1 || totp); err != nil {
			return Passkey{}, err
		}
		if err := deletePasskey(ctx, actor, p); err != nil {
			return Passkey{}, err
		}
		return p, nil
	})
}

// deletePasskey deletes p and records it as a version. The caller holds the
// transaction.
func deletePasskey(ctx context.Context, actor access.Principal, p Passkey) error {
	if err := model.Delete(ctx, &p); err != nil {
		return err
	}
	_, err := version.Append(ctx, actor, p.TableName(), p.ID, version.Deleted, nil, p.snapshot())
	return err
}

// RemovePassword removes the user's password, so they sign in with
// passkeys only. It needs two passkeys or more (ADR 0038). The change is a
// version on the user naming "password", without a value; the snapshot
// gains "password": false. Removing it ends every other session, as any
// password change does, and revokes pending reset links.
func RemovePassword(ctx context.Context, actor access.Principal, userID string) (User, error) {
	return db.TransactionValue(ctx, func(ctx context.Context) (User, error) {
		// The user's row is locked, as DeletePasskey locks it, so removing
		// the password and a passkey at once take turns.
		u, err := findForUpdate(ctx, userID)
		if err != nil {
			return User{}, err
		}
		if u.IsService() || !u.HasPassword() {
			return User{}, store.NewConflictError(i18n.M("server.passkeys.noPassword"))
		}
		n, err := CountPasskeys(ctx, userID)
		if err != nil {
			return User{}, err
		}
		if n < MinPasskeysWithoutPassword {
			return User{}, store.NewConflictError(i18n.M("server.passkeys.passwordNeedsTwo", "count", MinPasskeysWithoutPassword))
		}
		u.Password = ""
		u.RememberToken = nil
		if err := model.Save(ctx, &u); err != nil {
			return User{}, err
		}
		if err := revokeResetLinks(ctx, u.ID); err != nil {
			return User{}, err
		}
		_, err = version.Append(ctx, actor, u.TableName(), u.ID, version.Updated, []string{"password"}, u.snapshot())
		return u, err
	})
}

// deleteUserPasskeys records a version for each of u's passkeys, in the
// changeset of the user's deletion; the rows go with the user.
func deleteUserPasskeys(ctx context.Context, actor access.Principal, u User) error {
	keys, err := ListPasskeys(ctx, u.ID)
	if err != nil {
		return err
	}
	for _, p := range keys {
		if err := deletePasskey(ctx, actor, p); err != nil {
			return err
		}
	}
	return nil
}

// RecordPasskeyFailure records a refused passkey as auth.sign_in_failed with
// the reason "passkey" and the passkey's reason, naming the user when the
// passkey was found. purpose says whether it was a sign-in or a
// confirmation on Account.
func RecordPasskeyFailure(ctx context.Context, refused *PasskeyError, purpose string) (audit.Event, error) {
	e := audit.Event{
		Event: audit.SignInFailed, Outcome: audit.Failed,
		Data: map[string]any{"reason": "passkey", "passkey": refused.Reason, "method": "passkey"},
	}
	if purpose == CeremonyConfirm {
		e.Data["confirm"] = true
	}
	if refused.Reason == PasskeyCounter {
		e.Outcome = audit.Denied
	}
	if refused.Passkey != nil {
		e.Data["passkey_id"], e.Data["passkey_name"] = refused.Passkey.ID, refused.Passkey.Name
	}
	if u := refused.User; u != nil {
		e = e.Actor(u.Principal())
		e.Subject, e.SubjectID, e.Data["title"] = u.TableName(), u.ID, u.Name
	}
	return audit.Record(ctx, e)
}

// --- Names ----------------------------------------------------------------

// SuggestedPasskeyName is the name Pannier gives a new passkey: its
// authenticator's, when the AAGUID is a known one, else fallback.
func SuggestedPasskeyName(aaguid *string, fallback string) string {
	if aaguid != nil {
		if name, ok := KnownAuthenticator(*aaguid); ok {
			return name
		}
	}
	return fallback
}

// KnownAuthenticator returns the name of a well-known authenticator by its
// AAGUID. The list is short on purpose: a name only saves typing, and the
// person can change it. Product names are not translated.
func KnownAuthenticator(aaguid string) (string, bool) {
	name, ok := knownAuthenticators[strings.ToLower(aaguid)]
	return name, ok
}

// knownAuthenticators are the AAGUIDs of common passkey providers, from the
// community list at github.com/passkeydeveloper/passkey-authenticator-aaguids,
// as of 2026-12-10.
var knownAuthenticators = map[string]string{
	"fbfc3007-154e-4ecc-8c0b-6e020557d7bd": "iCloud Keychain",
	"dd4ec289-e01d-41c9-bb89-70fa845d4bf2": "iCloud Keychain",
	"ea9b8d66-4d01-1d21-3ce4-b6b48cb575d4": "Google Password Manager",
	"adce0002-35bc-c60a-648b-0b25f1f05503": "Chrome on Mac",
	"08987058-cadc-4b81-b6e1-30de50dcbe96": "Windows Hello",
	"9ddd1817-af5a-4672-a2b9-3e3dd95000a9": "Windows Hello",
	"6028b017-b1d4-4c02-b4b3-afcdafc96bb2": "Windows Hello",
	"bada5566-a7aa-401f-bd96-45619a55120d": "1Password",
	"d548826e-79b4-db40-a3d8-11116f7e8349": "Bitwarden",
	"531126d6-e717-415c-9320-3d9aa6981239": "Dashlane",
	"50726f74-6f6e-5061-7373-50726f746f6e": "Proton Pass",
	"fdb141b2-5d84-443e-8a35-4698c205a502": "KeePassXC",
	"53414d53-554e-4700-0000-000000000000": "Samsung Pass",
	"cb69481e-8ff7-4039-93ec-0a2729a154a8": "YubiKey 5",
	"ee882879-721c-4913-9775-3dfcce97072a": "YubiKey 5",
	"fa2b99dc-9e39-4257-8f92-4a30d23c4118": "YubiKey 5",
}

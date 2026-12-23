package accounts

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"strings"
	"time"

	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/schema"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/i18n"
	"github.com/panniercms/pannier/internal/audit"
	"github.com/panniercms/pannier/internal/brand"
	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/internal/version"
)

// A second factor (ADR 0038, phase 2b): a TOTP code from an authenticator
// app, asked for after a correct password, with recovery codes for a lost
// phone. A passkey is two factors on its own and needs nothing more.
//
// The TOTP secret must be read back to check codes, so it is encrypted
// with APP_KEY (crypt.EncryptString), as the mail settings' secrets are,
// and moved to a new key by pannier:reencrypt. Recovery codes are only
// compared, so only their SHA-256 hashes are kept. Neither is ever in a
// version, a log line, an audit event or a page's props after the one
// response that shows them.

// FactorsTable holds each user's second factor: one row per user, created
// when they start setting TOTP up.
var FactorsTable = brand.Table("user_factors")

// FactorsMigration creates pannier_user_factors (ADR 0038, section 9). A
// user's row goes when the user does.
var FactorsMigration = db.Migration{
	Name: "2026_12_10_000200_create_pannier_user_factors_table",
	Run: func(ctx context.Context) error {
		return schema.Create(ctx, FactorsTable, func(table *schema.Blueprint) {
			table.UUID("user_id").Primary()
			table.Foreign("user_id").References(brand.Table("users"), "id").CascadeOnDelete()
			// Encrypted with APP_KEY; a base32 secret in the clear.
			table.Text("totp_secret").Nullable()
			// The last step a code was accepted for: each step works once.
			table.BigInteger("totp_last_step").Nullable()
			// NULL while setting up: the secret is not used to sign in
			// until a code from it was entered once.
			table.Timestamp("confirmed_at").Nullable()
			// SHA-256 hashes, hex, each with when it was used.
			table.JSON("recovery_codes").Nullable()
			table.Timestamps()
		})
	},
}

const (
	// RecoveryCodeCount is how many recovery codes a user gets at a time.
	RecoveryCodeCount = 10
	// recoveryCodeBytes is a recovery code's randomness: 80 bits, written
	// as 16 base32 characters in groups of four.
	recoveryCodeBytes = 10
)

// RecoveryCode is a recovery code as stored: its hash and when it was used.
type RecoveryCode struct {
	Hash   string     `json:"hash"`
	UsedAt *time.Time `json:"used_at"`
}

// Factors is a user's second factor as stored. The secret stays sealed;
// only this package opens it.
type Factors struct {
	UserID        string                   `db:"user_id"`
	TOTPSecret    *string                  `db:"totp_secret" json:"-"`
	LastStep      *int64                   `db:"totp_last_step" json:"-"`
	ConfirmedAt   *time.Time               `db:"confirmed_at"`
	RecoveryCodes *db.JSON[[]RecoveryCode] `db:"recovery_codes" json:"-"`
	CreatedAt     time.Time                `db:"created_at"`
	UpdatedAt     time.Time                `db:"updated_at"`
}

// TOTP reports whether TOTP is set up and asked for at sign-in.
func (f Factors) TOTP() bool { return f.ConfirmedAt != nil && f.TOTPSecret != nil }

// RecoveryCodesLeft counts the recovery codes not used yet.
func (f Factors) RecoveryCodesLeft() int {
	if f.RecoveryCodes == nil {
		return 0
	}
	n := 0
	for _, c := range f.RecoveryCodes.V {
		if c.UsedAt == nil {
			n++
		}
	}
	return n
}

// SecretState says how the TOTP secret decrypts: SecretOK, SecretPrevious
// (only a key of APP_PREVIOUS_KEYS reads it: run pannier:reencrypt) or
// SecretUnreadable (a backup restored under another key, or a key removed:
// the person signs in with a recovery code or a passkey and sets TOTP up
// again).
func (f Factors) SecretState(ctx context.Context) string {
	if f.TOTPSecret == nil {
		return SecretOK
	}
	if _, err := crypt.DecryptString(ctx, *f.TOTPSecret); err != nil {
		return SecretUnreadable
	}
	if needsPreviousKey(ctx, *f.TOTPSecret) {
		return SecretPrevious
	}
	return SecretOK
}

// The states of an encrypted secret.
const (
	SecretOK         = "ok"
	SecretPrevious   = "previous_key"
	SecretUnreadable = "unreadable"
)

// FindFactors returns a user's second factor, and false when they never
// started setting one up.
func FindFactors(ctx context.Context, userID string) (Factors, bool, error) {
	var f Factors
	err := db.Table(FactorsTable).WhereEq("user_id", userID).FirstInto(ctx, &f)
	if db.IsNotFound(err) {
		return Factors{}, false, nil
	}
	return f, err == nil, err
}

// HasSecondFactor reports whether the user is asked for a code after their
// password.
func HasSecondFactor(ctx context.Context, userID string) (bool, error) {
	f, ok, err := FindFactors(ctx, userID)
	return ok && f.TOTP(), err
}

// mayHaveSecondFactor refuses a second factor for a service account, which
// cannot sign in, and a deactivated user.
func mayHaveSecondFactor(u User) error {
	switch {
	case u.IsService():
		return store.NewConflictError(i18n.M("server.totp.service"))
	case !u.Active():
		return store.NewConflictError(i18n.M("server.users.isDeactivated", "user", u.Name))
	}
	return nil
}

// BeginTOTP starts setting TOTP up for u: a new secret, kept encrypted
// and not yet asked for at sign-in, returned in base32 for the QR code and
// for typing. Starting again replaces a secret not confirmed yet. It
// refuses while TOTP is on: it is removed first, so a session left open
// cannot quietly move it to another phone.
func BeginTOTP(ctx context.Context, u User, now time.Time) (string, error) {
	if err := mayHaveSecondFactor(u); err != nil {
		return "", err
	}
	secret, err := NewTOTPSecret()
	if err != nil {
		return "", err
	}
	sealed, err := crypt.EncryptString(ctx, secret)
	if err != nil {
		return "", err
	}
	now = now.UTC()
	err = db.Transaction(ctx, func(ctx context.Context) error {
		if _, err := findForUpdate(ctx, u.ID); err != nil {
			return err
		}
		f, ok, err := FindFactors(ctx, u.ID)
		if err != nil {
			return err
		}
		switch {
		case ok && f.TOTP():
			return store.NewConflictError(i18n.M("server.totp.alreadyOn"))
		case ok:
			_, err = db.Table(FactorsTable).WhereEq("user_id", u.ID).Update(ctx, db.Values{
				"totp_secret": sealed, "totp_last_step": nil, "updated_at": now,
			})
		default:
			err = db.Table(FactorsTable).Insert(ctx, db.Values{
				"user_id": u.ID, "totp_secret": sealed, "totp_last_step": nil, "confirmed_at": nil,
				"recovery_codes": nil, "created_at": now, "updated_at": now,
			})
		}
		return err
	})
	if err != nil {
		return "", err
	}
	return secret, nil
}

// The reasons a second factor is refused, as auth.sign_in_failed records
// them under "second_factor".
const (
	// FactorInvalid: the code matches no step around now.
	FactorInvalid = "invalid"
	// FactorReused: the code is right but its step was used already.
	FactorReused = "reused"
	// FactorUnreadable: the secret cannot be decrypted with APP_KEY or
	// APP_PREVIOUS_KEYS, so no code can be checked.
	FactorUnreadable = "unreadable"
	// FactorRecovery: the recovery code is not one of the user's unused
	// ones.
	FactorRecovery = "recovery"
	// FactorNone: there is no secret waiting for a code.
	FactorNone = "none"
)

// FactorError refuses a code.
type FactorError struct{ Reason string }

func (e *FactorError) Error() string { return "accounts: second factor refused (" + e.Reason + ")" }

// Message is the refusal for the person.
func (e *FactorError) Message() i18n.Message {
	switch e.Reason {
	case FactorReused:
		return i18n.M("server.totp.reused")
	case FactorUnreadable:
		return i18n.M("server.totp.unreadable")
	case FactorRecovery:
		return i18n.M("server.totp.wrongRecovery")
	case FactorNone:
		return i18n.M("server.totp.notStarted")
	}
	return i18n.M("server.totp.wrongCode")
}

// openSecret decrypts and decodes a sealed secret.
func openSecret(ctx context.Context, sealed *string) ([]byte, error) {
	if sealed == nil {
		return nil, &FactorError{Reason: FactorNone}
	}
	plain, err := crypt.DecryptString(ctx, *sealed)
	if err != nil {
		return nil, &FactorError{Reason: FactorUnreadable}
	}
	return decodeTOTPSecret(plain)
}

// ConfirmTOTP finishes setting TOTP up with a code from the new secret: it
// is asked for at sign-in from now on, and u gets new recovery codes,
// returned once in the clear. The change is a version on the user naming
// "second_factor", without a value.
func ConfirmTOTP(ctx context.Context, actor access.Principal, u User, code string, now time.Time) ([]string, error) {
	return db.TransactionValue(ctx, func(ctx context.Context) ([]string, error) {
		u, err := findForUpdate(ctx, u.ID)
		if err != nil {
			return nil, err
		}
		if err := mayHaveSecondFactor(u); err != nil {
			return nil, err
		}
		f, ok, err := FindFactors(ctx, u.ID)
		if err != nil {
			return nil, err
		}
		if !ok || f.TOTPSecret == nil {
			return nil, &FactorError{Reason: FactorNone}
		}
		if f.TOTP() {
			return nil, store.NewConflictError(i18n.M("server.totp.alreadyOn"))
		}
		key, err := openSecret(ctx, f.TOTPSecret)
		if err != nil {
			return nil, err
		}
		step, matched, _ := matchTOTP(key, code, now, nil)
		if !matched {
			return nil, &FactorError{Reason: FactorInvalid}
		}
		plain, hashed, err := newRecoveryCodes(RecoveryCodeCount)
		if err != nil {
			return nil, err
		}
		if _, err := db.Table(FactorsTable).WhereEq("user_id", u.ID).Update(ctx, db.Values{
			"totp_last_step": step, "confirmed_at": now.UTC(), "recovery_codes": db.NewJSON(hashed), "updated_at": now.UTC(),
		}); err != nil {
			return nil, err
		}
		return plain, appendFactorVersion(ctx, actor, u, "second_factor", true)
	})
}

// appendFactorVersion records a change to u's second factor as a version on
// the user: changed names what (second_factor or recovery_codes), and the
// snapshot carries "second_factor": on, with no secret or code.
func appendFactorVersion(ctx context.Context, actor access.Principal, u User, changed string, on bool) error {
	snap := u.snapshot()
	snap["second_factor"] = on
	_, err := version.Append(ctx, actor, u.TableName(), u.ID, version.Updated, []string{changed}, snap)
	return err
}

// VerifyTOTP checks a code at sign-in for a user with TOTP on. A step is
// accepted once: the last accepted step is stored with a conditional
// update, so two requests with the same code cannot both pass. It returns
// a *FactorError when the code is refused.
func VerifyTOTP(ctx context.Context, userID, code string, now time.Time) error {
	f, ok, err := FindFactors(ctx, userID)
	if err != nil {
		return err
	}
	if !ok || !f.TOTP() {
		return &FactorError{Reason: FactorNone}
	}
	key, err := openSecret(ctx, f.TOTPSecret)
	if err != nil {
		return err
	}
	step, matched, fresh := matchTOTP(key, code, now, f.LastStep)
	switch {
	case !matched:
		return &FactorError{Reason: FactorInvalid}
	case !fresh:
		return &FactorError{Reason: FactorReused}
	}
	n, err := db.Table(FactorsTable).WhereEq("user_id", userID).
		WhereGroup(func(q *db.Query) *db.Query { return q.WhereNull("totp_last_step").OrWhereLt("totp_last_step", step) }).
		Update(ctx, db.Values{"totp_last_step": step, "updated_at": now.UTC()})
	if err != nil {
		return err
	}
	if n == 0 {
		// Another request spent this step (or a later one) first.
		return &FactorError{Reason: FactorReused}
	}
	return nil
}

// UseRecoveryCode signs in with one of the user's recovery codes, spending
// it. It returns how many are left, or a *FactorError. The row is locked,
// so one code cannot be spent twice at once.
func UseRecoveryCode(ctx context.Context, userID, code string, now time.Time) (int, error) {
	return db.TransactionValue(ctx, func(ctx context.Context) (int, error) {
		var f Factors
		err := db.Table(FactorsTable).WhereEq("user_id", userID).LockForUpdate().FirstInto(ctx, &f)
		if db.IsNotFound(err) || (err == nil && !f.TOTP()) {
			return 0, &FactorError{Reason: FactorNone}
		} else if err != nil {
			return 0, err
		}
		want := hashRecoveryCode(code)
		found := -1
		if f.RecoveryCodes != nil {
			for i, c := range f.RecoveryCodes.V {
				// Every code is compared, used or not, in constant time.
				if subtle.ConstantTimeCompare([]byte(c.Hash), []byte(want)) == 1 && c.UsedAt == nil {
					found = i
				}
			}
		}
		if found < 0 {
			return 0, &FactorError{Reason: FactorRecovery}
		}
		at := now.UTC()
		f.RecoveryCodes.V[found].UsedAt = &at
		if _, err := db.Table(FactorsTable).WhereEq("user_id", userID).Update(ctx, db.Values{
			"recovery_codes": db.NewJSON(f.RecoveryCodes.V), "updated_at": at,
		}); err != nil {
			return 0, err
		}
		return f.RecoveryCodesLeft(), nil
	})
}

// RegenerateRecoveryCodes gives u new recovery codes, returned once in the
// clear; the old ones stop working. A version on the user names
// "recovery_codes".
func RegenerateRecoveryCodes(ctx context.Context, actor access.Principal, u User, now time.Time) ([]string, error) {
	return db.TransactionValue(ctx, func(ctx context.Context) ([]string, error) {
		u, err := findForUpdate(ctx, u.ID)
		if err != nil {
			return nil, err
		}
		f, ok, err := FindFactors(ctx, u.ID)
		if err != nil {
			return nil, err
		}
		if !ok || !f.TOTP() {
			return nil, store.NewConflictError(i18n.M("server.totp.notOn"))
		}
		plain, hashed, err := newRecoveryCodes(RecoveryCodeCount)
		if err != nil {
			return nil, err
		}
		if _, err := db.Table(FactorsTable).WhereEq("user_id", u.ID).Update(ctx, db.Values{
			"recovery_codes": db.NewJSON(hashed), "updated_at": now.UTC(),
		}); err != nil {
			return nil, err
		}
		return plain, appendFactorVersion(ctx, actor, u, "recovery_codes", true)
	})
}

// RemoveSecondFactor turns the user's second factor off: the secret and
// the recovery codes are deleted, and the user signs in with their password
// alone again. The actor is the user, on Account, or an administrator whose
// role covers theirs (a lost phone and lost codes). It reports whether
// there was a factor to remove; only a confirmed one is recorded as a
// version, a setup never finished is only deleted.
func RemoveSecondFactor(ctx context.Context, actor access.Principal, userID string) (User, bool, error) {
	var removed bool
	u, err := db.TransactionValue(ctx, func(ctx context.Context) (User, error) {
		u, err := findForUpdate(ctx, userID)
		if err != nil {
			return User{}, err
		}
		f, ok, err := FindFactors(ctx, userID)
		if err != nil || !ok {
			return u, err
		}
		if f.TOTP() {
			// Your last second factor stays while your role requires one
			// (ADR 0038, note of 2026-12-11); a passkey would remain.
			passkeys, err := CountPasskeys(ctx, userID)
			if err != nil {
				return User{}, err
			}
			if err := keepRequiredFactor(ctx, actor, u, passkeys > 0); err != nil {
				return User{}, err
			}
		}
		if _, err := db.Table(FactorsTable).WhereEq("user_id", userID).Delete(ctx); err != nil {
			return User{}, err
		}
		if !f.TOTP() {
			return u, nil
		}
		removed = true
		return u, appendFactorVersion(ctx, actor, u, "second_factor", false)
	})
	return u, removed, err
}

// newRecoveryCodes makes n recovery codes: the codes to show once, and
// their hashes to keep.
func newRecoveryCodes(n int) ([]string, []RecoveryCode, error) {
	plain := make([]string, n)
	hashed := make([]RecoveryCode, n)
	for i := range n {
		b := make([]byte, recoveryCodeBytes)
		if _, err := rand.Read(b); err != nil {
			return nil, nil, err
		}
		s := base32NoPad.EncodeToString(b)
		plain[i] = s[0:4] + "-" + s[4:8] + "-" + s[8:12] + "-" + s[12:16]
		hashed[i] = RecoveryCode{Hash: hashRecoveryCode(s)}
	}
	return plain, hashed, nil
}

// hashRecoveryCode is the SHA-256 of a recovery code without its dashes,
// spaces and case, hex.
func hashRecoveryCode(code string) string {
	sum := sha256.Sum256([]byte(NormalizeCode(code)))
	return hex.EncodeToString(sum[:])
}

// RecordFactorFailure records a refused code as auth.sign_in_failed with the
// reason "second_factor", naming the user, whose password was right.
// method is "totp" or "recovery_code".
func RecordFactorFailure(ctx context.Context, u User, refused *FactorError, method string, throttled bool) (audit.Event, error) {
	e := audit.Event{
		Event: audit.SignInFailed, Outcome: audit.Failed, Subject: u.TableName(), SubjectID: u.ID,
		Data: map[string]any{"title": u.Name, "reason": "second_factor", "second_factor": method, "method": "password"},
	}
	if refused != nil {
		e.Data["refused"] = refused.Reason
	}
	if throttled {
		e.Data["throttled"] = true
		e.Outcome = audit.Denied
	}
	return audit.Record(ctx, e.Actor(u.Principal()))
}

// --- Keys --------------------------------------------------------------------

// ReencryptFactors encrypts again with the current APP_KEY every TOTP
// secret that needs a key of APP_PREVIOUS_KEYS, for pannier:reencrypt. It
// returns how many it moved and how many no key can read; those people
// sign in with a recovery code or a passkey and set TOTP up again.
func ReencryptFactors(ctx context.Context) (moved, unreadable int, err error) {
	if !audit.Ready(ctx, FactorsTable) {
		return 0, 0, nil
	}
	err = db.Transaction(ctx, func(ctx context.Context) error {
		var rows []Factors
		if err := db.Table(FactorsTable).WhereNotNull("totp_secret").GetInto(ctx, &rows); err != nil {
			return err
		}
		for _, f := range rows {
			plain, err := crypt.DecryptString(ctx, *f.TOTPSecret)
			if err != nil {
				unreadable++
				continue
			}
			if !needsPreviousKey(ctx, *f.TOTPSecret) {
				continue
			}
			sealed, err := crypt.EncryptString(ctx, plain)
			if err != nil {
				return err
			}
			if _, err := db.Table(FactorsTable).WhereEq("user_id", f.UserID).Update(ctx, db.Values{"totp_secret": sealed}); err != nil {
				return err
			}
			moved++
		}
		return nil
	})
	return moved, unreadable, err
}

// needsPreviousKey reports whether only a key of APP_PREVIOUS_KEYS decrypts
// payload.
func needsPreviousKey(ctx context.Context, payload string) bool {
	enc, err := crypt.From(ctx)
	if err != nil || len(enc.Keys()) < 2 {
		return false
	}
	current, err := crypt.New("base64:"+base64.StdEncoding.EncodeToString(enc.Keys()[0]), enc.Cipher())
	if err != nil {
		return false
	}
	_, err = current.DecryptString(payload)
	return err != nil
}

// GroupSecret writes a base32 secret in groups of four for reading aloud
// or typing.
func GroupSecret(secret string) string {
	var parts []string
	for i := 0; i < len(secret); i += 4 {
		parts = append(parts, secret[i:min(i+4, len(secret))])
	}
	return strings.Join(parts, " ")
}

// FactorKeyStates counts the people with TOTP on, and the secrets that need
// a key of APP_PREVIOUS_KEYS or that no key reads, for pannier:doctor.
func FactorKeyStates(ctx context.Context) (on, previous, unreadable int, err error) {
	if !audit.Ready(ctx, FactorsTable) {
		return 0, 0, 0, nil
	}
	var rows []Factors
	if err := db.Table(FactorsTable).WhereNotNull("confirmed_at").WhereNotNull("totp_secret").GetInto(ctx, &rows); err != nil {
		return 0, 0, 0, err
	}
	for _, f := range rows {
		on++
		switch f.SecretState(ctx) {
		case SecretPrevious:
			previous++
		case SecretUnreadable:
			unreadable++
		}
	}
	return on, previous, unreadable, nil
}

// Package preview signs and checks live preview tokens (ADR 0032): the one
// credential a site sees when an editor previews a record. A token is
// stateless: it names the user, the collection, the record, when it was
// issued and when it expires, and a random ID, signed with HMAC-SHA256
// under a key derived from APP_KEY. Nothing is stored for it.
//
// The package knows nothing of HTTP or of who may preview what; Pannier
// checks the user's rights again on every use.
package preview

import (
	"crypto/hkdf"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"time"
)

// Prefix starts every preview token. The digit is the format version, so
// a later format can be told apart (ADR 0014's crypto agility), and the
// API knows a preview token from an API token (pannier_1_) by it.
const Prefix = "pannier_pv1_"

// Lifetime is how long a token works after it is issued.
const Lifetime = time.Hour

// label is the HKDF info that derives the signing key from APP_KEY, so the
// key is used for nothing else.
const label = "pannier preview v1"

// Claims are what a token says.
type Claims struct {
	// User is the ID of the editor who opened the preview.
	User string `json:"u"`
	// Collection and Record name the one record the token reads.
	Collection string `json:"c"`
	Record     string `json:"r"`
	// Locale is the locale the editor is writing in, or "" for the
	// default; unsaved values apply to reads in that locale.
	Locale string `json:"l,omitempty"`
	// Issued and Expires are Unix seconds.
	Issued  int64 `json:"iat"`
	Expires int64 `json:"exp"`
	// ID is 128 random bits, base64url: the key of the unsaved values in
	// the cache, and what tells two previews of one record apart.
	ID string `json:"jti"`
}

// ExpiresAt returns when the token stops working.
func (c Claims) ExpiresAt() time.Time { return time.Unix(c.Expires, 0) }

// Errors a check returns. A caller answers each the same way (no
// preview), but logs and tests can tell them apart.
var (
	ErrMalformed = errors.New("preview: the token is not a preview token")
	ErrSignature = errors.New("preview: the token's signature does not match")
	ErrExpired   = errors.New("preview: the token has expired")
	ErrNoKey     = errors.New("preview: APP_KEY is not set, so preview tokens cannot be signed")
)

// Signer issues and checks tokens with one key.
type Signer struct{ key []byte }

// NewSigner derives the signing key from the application's key: APP_KEY as
// Laravel Go reads it, with or without its "base64:" prefix.
func NewSigner(appKey string) (*Signer, error) {
	secret := []byte(appKey)
	if rest, ok := strings.CutPrefix(appKey, "base64:"); ok {
		decoded, err := base64.StdEncoding.DecodeString(rest)
		if err != nil {
			return nil, errors.New("preview: APP_KEY starts with base64: but is not base64")
		}
		secret = decoded
	}
	if len(secret) == 0 {
		return nil, ErrNoKey
	}
	key, err := hkdf.Key(sha256.New, secret, nil, label, 32)
	if err != nil {
		return nil, err
	}
	return &Signer{key: key}, nil
}

// Issue returns a token for c, filling in Issued, Expires (an hour from
// now) and ID, and the claims it holds.
func (s *Signer) Issue(c Claims, now time.Time) (string, Claims, error) {
	if s == nil {
		return "", Claims{}, ErrNoKey
	}
	id := make([]byte, 16)
	if _, err := rand.Read(id); err != nil {
		return "", Claims{}, err
	}
	c.ID = base64.RawURLEncoding.EncodeToString(id)
	c.Issued = now.Unix()
	c.Expires = now.Add(Lifetime).Unix()
	payload, err := json.Marshal(c)
	if err != nil {
		return "", Claims{}, err
	}
	body := base64.RawURLEncoding.EncodeToString(payload)
	return Prefix + body + "." + s.mac(body), c, nil
}

// Check returns the claims of a token that this key signed and that has
// not expired at now. It never says more than which of the errors above
// applies.
func (s *Signer) Check(token string, now time.Time) (Claims, error) {
	if s == nil {
		return Claims{}, ErrNoKey
	}
	rest, ok := strings.CutPrefix(token, Prefix)
	if !ok {
		return Claims{}, ErrMalformed
	}
	body, sig, ok := strings.Cut(rest, ".")
	if !ok || body == "" || sig == "" || len(token) > 2048 {
		return Claims{}, ErrMalformed
	}
	got, err := base64.RawURLEncoding.DecodeString(sig)
	if err != nil {
		return Claims{}, ErrMalformed
	}
	want, _ := base64.RawURLEncoding.DecodeString(s.mac(body))
	if !hmac.Equal(got, want) {
		return Claims{}, ErrSignature
	}
	payload, err := base64.RawURLEncoding.DecodeString(body)
	if err != nil {
		return Claims{}, ErrMalformed
	}
	var c Claims
	if err := json.Unmarshal(payload, &c); err != nil || c.User == "" || c.Collection == "" || c.Record == "" || c.ID == "" {
		return Claims{}, ErrMalformed
	}
	if now.Unix() >= c.Expires {
		return Claims{}, ErrExpired
	}
	return c, nil
}

// IsToken reports whether s looks like a preview token, by its prefix.
func IsToken(s string) bool { return strings.HasPrefix(s, Prefix) }

// mac signs the prefix and the payload, so a token of another format can
// never pass as this one.
func (s *Signer) mac(body string) string {
	h := hmac.New(sha256.New, s.key)
	h.Write([]byte(Prefix))
	h.Write([]byte(body))
	return base64.RawURLEncoding.EncodeToString(h.Sum(nil))
}

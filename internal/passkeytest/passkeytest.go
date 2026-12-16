// Package passkeytest is a software authenticator for Pannier's tests (ADR
// 0038, phase 2a). It answers the options the admin sends to
// navigator.credentials.create and get with the JSON a browser would post
// back, signed with keys it makes in memory, so passkeys are tested without
// a device, a browser or a system dialog.
//
// It speaks only what Pannier asks for: attestation "none", ES256 or EdDSA
// keys, discoverable credentials.
package passkeytest

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/go-webauthn/webauthn/protocol/webauthncbor"
	"github.com/go-webauthn/webauthn/protocol/webauthncose"
	"github.com/google/uuid"
)

// Authenticator holds credentials and answers ceremonies. The zero value
// is not usable; call New.
type Authenticator struct {
	// Origin is the page's origin the browser reports, such as
	// "http://localhost".
	Origin string
	// AAGUID names the authenticator's model; uuid.Nil for none.
	AAGUID uuid.UUID
	// EdDSA makes Ed25519 keys instead of P-256 ones.
	EdDSA bool
	// NoUserVerification leaves the UV flag off, as an authenticator that
	// skipped the PIN or biometric would.
	NoUserVerification bool
	// CounterStep is added to a credential's signature counter on each
	// use; 0 keeps it at 0, as synced passkeys do.
	CounterStep uint32
	// Synced sets the backup flags: eligible and backed up.
	Synced bool
	// RPID, when set, replaces the relying party ID the options ask for,
	// as a page on another site would.
	RPID string
	// Type, when set, replaces the client data's type ("webauthn.get").
	Type string

	Credentials []*Credential
}

// Credential is a key pair the authenticator holds for one user of one
// relying party.
type Credential struct {
	ID         []byte
	UserHandle []byte
	RPID       string
	Counter    uint32
	es         *ecdsa.PrivateKey
	ed         ed25519.PrivateKey
}

// New returns an authenticator for pages at origin.
func New(origin string) *Authenticator {
	return &Authenticator{Origin: origin, AAGUID: uuid.MustParse("fbfc3007-154e-4ecc-8c0b-6e020557d7bd")}
}

var b64 = base64.RawURLEncoding

type options struct {
	PublicKey struct {
		Challenge string `json:"challenge"`
		RP        struct {
			ID string `json:"id"`
		} `json:"rp"`
		RPID string `json:"rpId"`
		User struct {
			ID string `json:"id"`
		} `json:"user"`
		Allow []struct {
			ID string `json:"id"`
		} `json:"allowCredentials"`
		Exclude []struct {
			ID string `json:"id"`
		} `json:"excludeCredentials"`
	} `json:"publicKey"`
}

// Create answers navigator.credentials.create's options with a new
// credential, as the JSON the admin posts back.
func (a *Authenticator) Create(optionsJSON []byte) ([]byte, *Credential, error) {
	var o options
	if err := json.Unmarshal(optionsJSON, &o); err != nil {
		return nil, nil, err
	}
	for _, ex := range o.PublicKey.Exclude {
		for _, c := range a.Credentials {
			if ex.ID == b64.EncodeToString(c.ID) {
				return nil, nil, errors.New("passkeytest: the authenticator already holds an excluded credential")
			}
		}
	}
	rpID := o.PublicKey.RP.ID
	if a.RPID != "" {
		rpID = a.RPID
	}
	user, err := b64.DecodeString(o.PublicKey.User.ID)
	if err != nil {
		return nil, nil, err
	}
	c := &Credential{ID: make([]byte, 32), UserHandle: user, RPID: rpID}
	if _, err := rand.Read(c.ID); err != nil {
		return nil, nil, err
	}
	var key []byte
	if a.EdDSA {
		pub, priv, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			return nil, nil, err
		}
		c.ed = priv
		key, err = webauthncbor.Marshal(webauthncose.OKPPublicKeyData{
			PublicKeyData: webauthncose.PublicKeyData{KeyType: int64(webauthncose.OctetKey), Algorithm: int64(webauthncose.AlgEdDSA)},
			Curve:         int64(webauthncose.Ed25519), XCoord: pub,
		})
		if err != nil {
			return nil, nil, err
		}
	} else {
		priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		if err != nil {
			return nil, nil, err
		}
		c.es = priv
		raw, err := priv.PublicKey.Bytes() // 0x04 || X || Y
		if err != nil {
			return nil, nil, err
		}
		key, err = webauthncbor.Marshal(webauthncose.EC2PublicKeyData{
			PublicKeyData: webauthncose.PublicKeyData{KeyType: int64(webauthncose.EllipticKey), Algorithm: int64(webauthncose.AlgES256)},
			Curve:         int64(webauthncose.P256), XCoord: raw[1:33], YCoord: raw[33:],
		})
		if err != nil {
			return nil, nil, err
		}
	}
	c.Counter = a.CounterStep
	auth := a.authData(rpID, c.Counter, true)
	auth = append(auth, a.AAGUID[:]...)
	auth = binary.BigEndian.AppendUint16(auth, uint16(len(c.ID)))
	auth = append(auth, c.ID...)
	auth = append(auth, key...)
	att, err := webauthncbor.Marshal(map[string]any{"fmt": "none", "attStmt": map[string]any{}, "authData": auth})
	if err != nil {
		return nil, nil, err
	}
	client := a.clientData("webauthn.create", o.PublicKey.Challenge)
	a.Credentials = append(a.Credentials, c)
	out, err := json.Marshal(map[string]any{
		"id": b64.EncodeToString(c.ID), "rawId": b64.EncodeToString(c.ID), "type": "public-key",
		"authenticatorAttachment": "platform", "clientExtensionResults": map[string]any{},
		"response": map[string]any{
			"clientDataJSON": b64.EncodeToString(client), "attestationObject": b64.EncodeToString(att),
			"transports": []string{"internal", "hybrid"},
		},
	})
	return out, c, err
}

// Get answers navigator.credentials.get's options with an assertion from
// the first credential that fits: one in allowCredentials when the options
// list some, else one for the relying party.
func (a *Authenticator) Get(optionsJSON []byte) ([]byte, error) {
	var o options
	if err := json.Unmarshal(optionsJSON, &o); err != nil {
		return nil, err
	}
	rpID := o.PublicKey.RPID
	if a.RPID != "" {
		rpID = a.RPID
	}
	var c *Credential
	for _, cand := range a.Credentials {
		if len(o.PublicKey.Allow) == 0 && cand.RPID == rpID {
			c = cand
			break
		}
		for _, al := range o.PublicKey.Allow {
			if al.ID == b64.EncodeToString(cand.ID) {
				c = cand
			}
		}
		if c != nil {
			break
		}
	}
	if c == nil {
		return nil, errors.New("passkeytest: no credential for these options")
	}
	return a.Sign(c, o.PublicKey.Challenge, rpID)
}

// Sign makes an assertion with c for challenge, as Get does, counting the
// use.
func (a *Authenticator) Sign(c *Credential, challenge, rpID string) ([]byte, error) {
	c.Counter += a.CounterStep
	auth := a.authData(rpID, c.Counter, false)
	typ := "webauthn.get"
	if a.Type != "" {
		typ = a.Type
	}
	client := a.clientData(typ, challenge)
	hash := sha256.Sum256(client)
	signed := append(bytes.Clone(auth), hash[:]...)
	var sig []byte
	switch {
	case c.ed != nil:
		sig = ed25519.Sign(c.ed, signed)
	case c.es != nil:
		digest := sha256.Sum256(signed)
		var err error
		if sig, err = ecdsa.SignASN1(rand.Reader, c.es, digest[:]); err != nil {
			return nil, err
		}
	default:
		return nil, fmt.Errorf("passkeytest: credential without a key")
	}
	return json.Marshal(map[string]any{
		"id": b64.EncodeToString(c.ID), "rawId": b64.EncodeToString(c.ID), "type": "public-key",
		"authenticatorAttachment": "platform", "clientExtensionResults": map[string]any{},
		"response": map[string]any{
			"clientDataJSON": b64.EncodeToString(client), "authenticatorData": b64.EncodeToString(auth),
			"signature": b64.EncodeToString(sig), "userHandle": b64.EncodeToString(c.UserHandle),
		},
	})
}

// authData is the authenticator data up to the counter: the relying
// party's hash, the flags and the counter. attested sets the AT flag.
func (a *Authenticator) authData(rpID string, counter uint32, attested bool) []byte {
	hash := sha256.Sum256([]byte(rpID))
	flags := byte(0x01) // user present
	if !a.NoUserVerification {
		flags |= 0x04
	}
	if a.Synced {
		flags |= 0x08 | 0x10
	}
	if attested {
		flags |= 0x40
	}
	out := append(hash[:], flags)
	return binary.BigEndian.AppendUint32(out, counter)
}

func (a *Authenticator) clientData(typ, challenge string) []byte {
	b, _ := json.Marshal(map[string]any{"type": typ, "challenge": challenge, "origin": a.Origin, "crossOrigin": false})
	return b
}

package accounts

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1" //nolint:gosec // RFC 6238's default, which every authenticator app uses; HMAC-SHA1 is not broken.
	"crypto/subtle"
	"encoding/base32"
	"encoding/binary"
	"hash"
	"net/url"
	"strings"
	"time"
)

// TOTP (ADR 0038, phase 2b): RFC 6238 time-based one-time passwords on
// crypto/hmac, with no dependency. A code is HOTP (RFC 4226) of the number
// of 30-second steps since the Unix epoch, with HMAC-SHA1 and 6 digits,
// which is what authenticator apps and password managers expect when the
// otpauth URI names nothing else.

const (
	// TOTPDigits is how many digits a code has.
	TOTPDigits = 6
	// TOTPPeriod is how long one code lasts.
	TOTPPeriod = 30 * time.Second
	// TOTPSkew is how many steps either side of now a code may be from, for
	// a phone whose clock is a little off (ADR 0038: one step).
	TOTPSkew = 1
	// totpSecretBytes is the shared secret's size: 160 bits, the size RFC
	// 4226 recommends and HMAC-SHA1's output.
	totpSecretBytes = 20
)

// base32 is RFC 4648 base32 without padding, the encoding otpauth URIs use
// for secrets.
var base32NoPad = base32.StdEncoding.WithPadding(base32.NoPadding)

// NewTOTPSecret returns a new random shared secret, in base32 as people
// type it into an authenticator app (32 characters).
func NewTOTPSecret() (string, error) {
	b := make([]byte, totpSecretBytes)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base32NoPad.EncodeToString(b), nil
}

// decodeTOTPSecret reads a base32 secret, ignoring case and spaces.
func decodeTOTPSecret(secret string) ([]byte, error) {
	return base32NoPad.DecodeString(strings.ToUpper(strings.ReplaceAll(secret, " ", "")))
}

// TOTPStep is the step a time falls in: whole periods since the Unix epoch.
func TOTPStep(t time.Time) int64 {
	return t.Unix() / int64(TOTPPeriod/time.Second)
}

// hotp is RFC 4226's HOTP of counter with the given HMAC hash and digits,
// zero-padded.
func hotp(h func() hash.Hash, key []byte, counter int64, digits int) string {
	var msg [8]byte
	binary.BigEndian.PutUint64(msg[:], uint64(counter))
	mac := hmac.New(h, key)
	mac.Write(msg[:])
	sum := mac.Sum(nil)
	// Dynamic truncation (RFC 4226, section 5.3).
	offset := sum[len(sum)-1] & 0x0f
	code := binary.BigEndian.Uint32(sum[offset:offset+4]) & 0x7fffffff
	mod := uint32(1)
	for range digits {
		mod *= 10
	}
	out := []byte(strings.Repeat("0", digits))
	n := code % mod
	for i := digits - 1; i >= 0; i-- {
		out[i] = byte('0' + n%10)
		n /= 10
	}
	return string(out)
}

// TOTPCode is the 6-digit code of a base32 secret at a step.
func TOTPCode(secret string, step int64) (string, error) {
	key, err := decodeTOTPSecret(secret)
	if err != nil {
		return "", err
	}
	return hotp(sha1.New, key, step, TOTPDigits), nil
}

// NormalizeCode keeps only the digits and letters of what someone typed or
// pasted, in upper case: "123 456" and "123-456" are "123456", and a
// recovery code may be typed in either case, with or without its dashes.
func NormalizeCode(code string) string {
	var b strings.Builder
	for _, r := range code {
		switch {
		case r >= '0' && r <= '9', r >= 'A' && r <= 'Z':
			b.WriteRune(r)
		case r >= 'a' && r <= 'z':
			b.WriteRune(r - 'a' + 'A')
		}
	}
	return b.String()
}

// matchTOTP looks for code among the steps around now (TOTPSkew either
// side). It returns the step it matched and whether that step is later than
// after, the last step used: a step is used once, so a code seen before, or
// one older than the last used, is refused as reused. Every candidate is
// compared in constant time.
func matchTOTP(key []byte, code string, now time.Time, after *int64) (step int64, matched, fresh bool) {
	code = NormalizeCode(code)
	if len(code) != TOTPDigits {
		return 0, false, false
	}
	current := TOTPStep(now)
	for s := current - TOTPSkew; s <= current+TOTPSkew; s++ {
		if subtle.ConstantTimeCompare([]byte(hotp(sha1.New, key, s, TOTPDigits)), []byte(code)) == 1 {
			// Keep looking at later steps only for a fresher match of the
			// same code, which a 6-digit code gives about once in a
			// million; the first fresh one wins.
			if after == nil || s > *after {
				return s, true, true
			}
			step, matched = s, true
		}
	}
	return step, matched, false
}

// OTPAuthURI is the otpauth:// URI an authenticator app reads from the QR
// code: the issuer (the site's name) and the account (the user's email
// address), the secret, and the parameters spelled out, though they are
// the defaults, so no app guesses differently.
func OTPAuthURI(issuer, account, secret string) string {
	esc := func(s string) string { return strings.ReplaceAll(url.QueryEscape(s), "+", "%20") }
	return "otpauth://totp/" + esc(issuer) + ":" + esc(account) +
		"?secret=" + secret + "&issuer=" + esc(issuer) + "&algorithm=SHA1&digits=6&period=30"
}

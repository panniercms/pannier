package accounts

import (
	"crypto/sha1" //nolint:gosec // RFC 6238's test vectors.
	"crypto/sha256"
	"crypto/sha512"
	"hash"
	"regexp"
	"strings"
	"testing"
	"time"
)

// RFC 6238, appendix B: the test vectors, 8 digits, for HMAC-SHA1, SHA256
// and SHA512 with the RFC's seeds.
func TestTOTPMatchesRFC6238(t *testing.T) {
	seeds := map[string][]byte{
		"SHA1":   []byte("12345678901234567890"),
		"SHA256": []byte("12345678901234567890123456789012"),
		"SHA512": []byte("1234567890123456789012345678901234567890123456789012345678901234"),
	}
	hashes := map[string]func() hash.Hash{"SHA1": sha1.New, "SHA256": sha256.New, "SHA512": sha512.New}
	vectors := []struct {
		unix int64
		want map[string]string
	}{
		{59, map[string]string{"SHA1": "94287082", "SHA256": "46119246", "SHA512": "90693936"}},
		{1111111109, map[string]string{"SHA1": "07081804", "SHA256": "68084774", "SHA512": "25091201"}},
		{1111111111, map[string]string{"SHA1": "14050471", "SHA256": "67062674", "SHA512": "99943326"}},
		{1234567890, map[string]string{"SHA1": "89005924", "SHA256": "91819424", "SHA512": "93441116"}},
		{2000000000, map[string]string{"SHA1": "69279037", "SHA256": "90698825", "SHA512": "38618901"}},
		{20000000000, map[string]string{"SHA1": "65353130", "SHA256": "77737706", "SHA512": "47863826"}},
	}
	for _, v := range vectors {
		step := TOTPStep(time.Unix(v.unix, 0))
		for name, want := range v.want {
			if got := hotp(hashes[name], seeds[name], step, 8); got != want {
				t.Errorf("%s at %d: got %s, want %s", name, v.unix, got, want)
			}
		}
	}
	// The 6-digit code Pannier uses is the last six digits of the SHA1 one.
	secret := base32NoPad.EncodeToString(seeds["SHA1"])
	if got, _ := TOTPCode(secret, TOTPStep(time.Unix(59, 0))); got != "287082" {
		t.Errorf("got %s, want 287082", got)
	}
}

func TestTOTPSkewAndReuse(t *testing.T) {
	secret, err := NewTOTPSecret()
	if err != nil || len(secret) != 32 {
		t.Fatalf("got %q, %v; want 32 base32 characters", secret, err)
	}
	key, _ := decodeTOTPSecret(secret)
	now := time.Unix(1_800_000_015, 0)
	step := TOTPStep(now)
	code := func(s int64) string { c, _ := TOTPCode(secret, s); return c }

	// One step either side is accepted, two are not.
	for _, d := range []int64{-1, 0, 1} {
		if got, ok, fresh := matchTOTP(key, code(step+d), now, nil); !ok || !fresh || got != step+d {
			t.Errorf("a code %d steps away: got step %d, %v, %v", d, got, ok, fresh)
		}
	}
	for _, d := range []int64{-2, 2} {
		if _, ok, _ := matchTOTP(key, code(step+d), now, nil); ok {
			t.Errorf("a code %d steps away was accepted", d)
		}
	}
	// A step used once, or one older than the last used, is reused.
	used := step
	if _, ok, fresh := matchTOTP(key, code(step), now, &used); !ok || fresh {
		t.Error("the step just used was accepted again")
	}
	if _, ok, fresh := matchTOTP(key, code(step-1), now, &used); !ok || fresh {
		t.Error("a step older than the last used was accepted")
	}
	if _, ok, fresh := matchTOTP(key, code(step+1), now, &used); !ok || !fresh {
		t.Error("the next step was refused")
	}
	// Spaces and dashes a password manager or a person adds are fine;
	// other lengths are not.
	c := code(step)
	if _, ok, _ := matchTOTP(key, c[:3]+" "+c[3:], now, nil); !ok {
		t.Error("a code with a space was refused")
	}
	if _, ok, _ := matchTOTP(key, c[:5], now, nil); ok {
		t.Error("five digits were accepted")
	}
}

func TestRecoveryCodes(t *testing.T) {
	plain, hashed, err := newRecoveryCodes(RecoveryCodeCount)
	if err != nil || len(plain) != 10 || len(hashed) != 10 {
		t.Fatalf("got %d, %d, %v", len(plain), len(hashed), err)
	}
	format := regexp.MustCompile(`^[A-Z2-7]{4}-[A-Z2-7]{4}-[A-Z2-7]{4}-[A-Z2-7]{4}$`)
	seen := map[string]bool{}
	for i, p := range plain {
		if !format.MatchString(p) || seen[p] {
			t.Fatalf("code %q is not 16 base32 characters in groups of four, or repeats", p)
		}
		seen[p] = true
		if strings.Contains(hashed[i].Hash, strings.ReplaceAll(p, "-", "")) || len(hashed[i].Hash) != 64 {
			t.Fatal("a stored code is not a SHA-256 hash")
		}
		// Typed in lower case, without dashes or with spaces, it matches.
		for _, typed := range []string{strings.ToLower(p), strings.ReplaceAll(p, "-", ""), strings.ReplaceAll(p, "-", " ")} {
			if hashRecoveryCode(typed) != hashed[i].Hash {
				t.Fatalf("%q does not match %q", typed, p)
			}
		}
	}
	if GroupSecret("JBSWY3DPEHPK3PXP") != "JBSW Y3DP EHPK 3PXP" {
		t.Fatal(GroupSecret("JBSWY3DPEHPK3PXP"))
	}
}

func TestOTPAuthURI(t *testing.T) {
	got := OTPAuthURI("Ada & Co", "ada+news@example.com", "JBSWY3DPEHPK3PXP")
	want := "otpauth://totp/Ada%20%26%20Co:ada%2Bnews%40example.com?secret=JBSWY3DPEHPK3PXP&issuer=Ada%20%26%20Co&algorithm=SHA1&digits=6&period=30"
	if got != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
}

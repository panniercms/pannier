package preview

import (
	"errors"
	"strings"
	"testing"
	"time"
)

const key = "base64:AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8="

func TestIssueAndCheck(t *testing.T) {
	s, err := NewSigner(key)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Unix(1_800_000_000, 0)
	token, issued, err := s.Issue(Claims{User: "u1", Collection: "articles", Record: "r1", Locale: "fr"}, now)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(token, Prefix) || !IsToken(token) {
		t.Fatalf("token %q lacks the prefix", token)
	}
	if len(issued.ID) != 22 || issued.Expires-issued.Issued != 3600 {
		t.Fatalf("claims %+v", issued)
	}
	got, err := s.Check(token, now.Add(59*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if got != issued {
		t.Fatalf("checked %+v, issued %+v", got, issued)
	}
	if _, err := s.Check(token, now.Add(time.Hour)); !errors.Is(err, ErrExpired) {
		t.Fatalf("an hour later: %v", err)
	}
	// Two tokens for the same record differ.
	other, _, _ := s.Issue(Claims{User: "u1", Collection: "articles", Record: "r1"}, now)
	if other == token {
		t.Fatal("two tokens are the same")
	}
}

func TestCheckRefuses(t *testing.T) {
	s, _ := NewSigner(key)
	now := time.Unix(1_800_000_000, 0)
	token, _, _ := s.Issue(Claims{User: "u1", Collection: "articles", Record: "r1"}, now)
	body, sig, _ := strings.Cut(strings.TrimPrefix(token, Prefix), ".")

	otherKey, _ := NewSigner("base64:" + strings.Repeat("A", 43) + "=")
	if _, err := otherKey.Check(token, now); !errors.Is(err, ErrSignature) {
		t.Errorf("another key: %v", err)
	}
	// A payload changed to name another record fails the signature.
	forged := Prefix + strings.Replace(body, body[:4], "eyJ1", 1) + "x." + sig
	if _, err := s.Check(forged, now); err == nil {
		t.Error("a changed payload passed")
	}
	for _, bad := range []string{"", "pannier_1_abc", Prefix, Prefix + body, Prefix + "." + sig, Prefix + body + ".!!"} {
		if _, err := s.Check(bad, now); err == nil {
			t.Errorf("%q passed", bad)
		}
	}
	var none *Signer
	if _, err := none.Check(token, now); !errors.Is(err, ErrNoKey) {
		t.Errorf("no key: %v", err)
	}
	if _, err := NewSigner(""); !errors.Is(err, ErrNoKey) {
		t.Errorf("empty key: %v", err)
	}
}

package pannier

import (
	"net/http"
	"strings"
	"testing"
)

func TestPolicyNonce(t *testing.T) {
	for policy, want := range map[string]string{
		"":                             "",
		"default-src 'self'":           "",
		"script-src 'nonce-abc123'":    "abc123",
		"style-src 'self' 'nonce-x1';": "x1",
		"script-src 'nonce-'":          "",
	} {
		h := http.Header{}
		if policy != "" {
			h.Set("Content-Security-Policy", policy)
		}
		if got := policyNonce(h); got != want {
			t.Errorf("policyNonce(%q) = %q, want %q", policy, got, want)
		}
	}
}

// The edit bar's style element carries the page's nonce, so a site with a
// strict Content-Security-Policy still shows it styled.
func TestEditBarCarriesTheNonce(t *testing.T) {
	var b strings.Builder
	if err := editBarTemplate.Execute(&b, editBarData{Nonce: "n0nce", EditURL: "/admin"}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(b.String(), `<style nonce="n0nce">`) {
		t.Errorf("bar %.200s", b.String())
	}
	b.Reset()
	if err := editBarTemplate.Execute(&b, editBarData{EditURL: "/admin"}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(b.String(), `<template shadowrootmode="open"><style>`) {
		t.Errorf("bar without a nonce %.200s", b.String())
	}
}

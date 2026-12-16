package tests

import (
	"regexp"
	"strings"
	"testing"

	"go.laravel.com/webtest"
)

// The admin's Content-Security-Policy (docs/security/csp.md): every page,
// the sign-in page and error pages, with a nonce of their own that is on
// every script and style element the page writes, and on nothing else.
func TestAdminContentSecurityPolicy(t *testing.T) {
	client, _ := newSiteClient(t)

	login := client.Get("/admin/login").AssertOK()
	first := checkPolicy(t, "the sign-in page", login)
	// A fresh nonce for every response.
	if again := checkPolicy(t, "the sign-in page again", client.Get("/admin/login").AssertOK()); again == first {
		t.Errorf("two responses share the nonce %q", first)
	}

	client.Command("pannier:user edith@example.com --name Edith --role editor --password long-enough-password").AssertSuccessful()
	client.From("/admin/login").PostJSON("/admin/login", map[string]any{"email": "edith@example.com", "password": "long-enough-password"})
	checkPolicy(t, "the home page", client.Get("/admin").AssertOK())
	checkPolicy(t, "a list page", client.Get("/admin/collections/articles").AssertOK())

	// Error pages: Inertia's Error page for a browser, JSON for a script.
	missing := client.Get("/admin/collections/nope").AssertNotFound()
	checkPolicy(t, "a 404 page", missing)
	client.GetJSON("/admin/collections/nope").AssertNotFound().
		AssertHeaderContains("Content-Security-Policy", "script-src 'self' 'nonce-")

	// Over plain HTTP the policy asks for no upgrade.
	if p := login.Header.Get("Content-Security-Policy"); strings.Contains(p, "upgrade-insecure-requests") {
		t.Errorf("an HTTP response asks to upgrade: %s", p)
	}
}

var (
	policyNonce = regexp.MustCompile(`script-src 'self' 'nonce-([A-Za-z0-9]+)'`)
	// openingTag finds the opening tags of script and style elements, and
	// the csp-nonce meta tag; nonceAttr finds the nonce in one.
	openingTag = regexp.MustCompile(`<(script|style|meta property="csp-nonce")\b[^>]*>`)
	nonceAttr  = regexp.MustCompile(` nonce="([^"]*)"`)
)

// checkPolicy asserts the policy of one HTML response and that every script
// and style element on it carries the policy's nonce. It returns the nonce.
func checkPolicy(t *testing.T, what string, res *webtest.Response) string {
	t.Helper()
	p := res.Header.Get("Content-Security-Policy")
	m := policyNonce.FindStringSubmatch(p)
	if m == nil {
		t.Fatalf("%s: no script nonce in %q", what, p)
	}
	nonce := m[1]
	for _, want := range []string{
		"default-src 'self'",
		"style-src 'self' 'nonce-" + nonce + "'",
		"img-src 'self' data: blob:",
		"font-src 'self'",
		"connect-src 'self'",
		"worker-src 'none'",
		"form-action 'self'",
		"frame-ancestors 'self'",
		"object-src 'none'",
		"base-uri 'self'",
	} {
		if !strings.Contains(p, want+";") && !strings.HasSuffix(p, want) && !strings.Contains(p, want+" ") {
			t.Errorf("%s: the policy has no %q: %s", what, want, p)
		}
	}
	if strings.Contains(p, "unsafe-inline") || strings.Contains(p, "unsafe-eval") {
		t.Errorf("%s: the policy allows inline code: %s", what, p)
	}
	if res.Header.Get("Referrer-Policy") != "same-origin" {
		t.Errorf("%s: Referrer-Policy %q", what, res.Header.Get("Referrer-Policy"))
	}
	tags := openingTag.FindAllStringSubmatch(res.Body, -1)
	scripts := 0
	for _, tag := range tags {
		// Inertia's page data is a JSON data block, which never runs.
		if strings.Contains(tag[0], `type="application/json"`) {
			continue
		}
		if tag[1] == "script" {
			scripts++
		}
		got := ""
		if n := nonceAttr.FindStringSubmatch(tag[0]); n != nil {
			got = n[1]
		}
		if got != nonce {
			t.Errorf("%s: %s has nonce %q, want %q", what, tag[0], got, nonce)
		}
	}
	if scripts == 0 {
		t.Errorf("%s: no script tags in %.300s", what, res.Body)
	}
	return nonce
}

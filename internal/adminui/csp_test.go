package adminui

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestPolicy(t *testing.T) {
	h := &Handlers{}
	got := h.policy(context.Background(), false, "abc")
	want := "default-src 'self'; script-src 'self' 'nonce-abc'; style-src 'self' 'nonce-abc'; " +
		"img-src 'self' data: blob:; media-src 'self' blob:; font-src 'self'; connect-src 'self'; frame-src 'self'; " +
		"worker-src 'none'; manifest-src 'none'; form-action 'self'; frame-ancestors 'self'; object-src 'none'; base-uri 'self'"
	if got != want {
		t.Errorf("policy\n got %s\nwant %s", got, want)
	}
	if got := h.policy(context.Background(), true, "abc"); !strings.HasSuffix(got, "; base-uri 'self'; upgrade-insecure-requests") {
		t.Errorf("over HTTPS: %s", got)
	}
}

// Dev mode (make dev-admin) allows the Vite dev server and its hot reload
// socket, and still no inline code.
func TestPolicyInDevMode(t *testing.T) {
	h := &Handlers{DevURL: "http://localhost:5173/", Preview: &Preview{Origins: []string{"https://site.example"}}}
	got := h.policy(context.Background(), false, "n")
	for _, want := range []string{
		"script-src 'self' 'nonce-n' http://localhost:5173;",
		"style-src 'self' 'nonce-n' http://localhost:5173;",
		"font-src 'self' http://localhost:5173;",
		"connect-src 'self' http://localhost:5173 ws://localhost:5173;",
		"frame-src 'self' https://site.example;",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("no %q in %s", want, got)
		}
	}
	if strings.Contains(got, "unsafe") {
		t.Errorf("dev mode allows unsafe sources: %s", got)
	}
	if o, ws := devOrigins("https://dev.example:5173"); o != "https://dev.example:5173" || ws != "wss://dev.example:5173" {
		t.Errorf("devOrigins over HTTPS: %s %s", o, ws)
	}
}

// Images and media may come from the media disk's origin, asked once.
func TestPolicyAllowsTheMediaDisk(t *testing.T) {
	asked := 0
	h := &Handlers{MediaURL: func(_ context.Context, path string) (string, error) {
		asked++
		return "https://bucket.s3.example.com/" + path, nil
	}}
	for range 2 {
		got := h.policy(context.Background(), false, "n")
		if !strings.Contains(got, "img-src 'self' data: blob: https://bucket.s3.example.com;") ||
			!strings.Contains(got, "media-src 'self' blob: https://bucket.s3.example.com;") {
			t.Errorf("media origin missing: %s", got)
		}
	}
	if asked != 1 {
		t.Errorf("asked the disk %d times", asked)
	}
	// A disk without public URLs adds nothing.
	none := &Handlers{MediaURL: func(context.Context, string) (string, error) { return "", errors.ErrUnsupported }}
	if got := none.policy(context.Background(), false, "n"); !strings.Contains(got, "img-src 'self' data: blob:;") {
		t.Errorf("without public URLs: %s", got)
	}
}

func TestAssetTagsCarryTheNonce(t *testing.T) {
	dev := string(assetTags("http://localhost:5173", "n1"))
	if strings.Count(dev, `nonce="n1"`) != strings.Count(dev, "<script") {
		t.Errorf("dev tags without the nonce: %s", dev)
	}
}

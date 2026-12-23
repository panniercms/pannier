package store

import (
	"strings"
	"testing"
)

func TestFreeSlug(t *testing.T) {
	taken := map[string]bool{"about-copy": true, "about-copy-2": true}
	if got := freeSlug("about", 0, taken); got != "about-copy-3" {
		t.Fatalf("got %q, want about-copy-3", got)
	}
	// A long slug is shortened so the suffix fits, without a trailing
	// hyphen before it.
	if got := freeSlug("a-very-long-slug", 12, nil); got != "a-very-copy" {
		t.Fatalf("got %q, want a-very-copy", got)
	}
}

func TestWithCopyTitle(t *testing.T) {
	french := func(_, title string) string { return title + " (copie)" }
	if got := withCopyTitle("fr", "À propos", 0, french); got != "À propos (copie)" {
		t.Fatalf("got %q", got)
	}
	// Characters, not bytes, count; the title is cut at a word.
	got := withCopyTitle("fr", "Notre équipe à Genève et à Zurich", 30, french)
	if got != "Notre équipe à Genève (copie)" || len([]rune(got)) > 30 {
		t.Fatalf("got %q (%d characters)", got, len([]rune(got)))
	}
	// A word longer than the room is cut inside it.
	got = withCopyTitle("", "Supercalifragilistic", 15, CopyTitle)
	if !strings.HasSuffix(got, " (copy)") || len([]rune(got)) != 15 {
		t.Fatalf("got %q", got)
	}
}

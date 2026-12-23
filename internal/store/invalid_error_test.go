package store_test

import (
	"errors"
	"strings"
	"testing"

	"go.laravel.com/validation"

	"github.com/panniercms/pannier/internal/store"
)

// An InvalidError's text names its first field and message, and how many
// more there are (ADR 0055, section 5).
func TestInvalidErrorNamesItsFirstField(t *testing.T) {
	one := &store.InvalidError{}
	one.Errors.Add("expand", "sections.items.image goes too deep.")
	if got, want := one.Error(), "store: expand: sections.items.image goes too deep."; got != want {
		t.Fatalf("one field: %q, want %q", got, want)
	}

	several := &store.InvalidError{}
	several.Errors.Add("title", "The title field is required.")
	several.Errors.Add("title", "The title is too short.")
	several.Errors.Add("slug", "The slug is taken.")
	if got, want := several.Error(), "store: title: The title field is required. (and 2 more)"; got != want {
		t.Fatalf("several: %q, want %q", got, want)
	}

	for _, none := range []*store.InvalidError{{}, {Errors: validation.Errors{}}} {
		if got := none.Error(); got != "store: the given data was invalid" {
			t.Fatalf("no fields: %q", got)
		}
	}
}

// A write's InvalidError names the field and rule, never the value sent.
func TestInvalidErrorLeavesTheValueOut(t *testing.T) {
	ctx, s := setup(t)
	const secret = "guest-secret-4711@example.com"
	_, err := s.Create(ctx, admin, "articles", map[string]any{"status": secret})
	var invalid *store.InvalidError
	if !errors.As(err, &invalid) {
		t.Fatalf("err = %v", err)
	}
	text := invalid.Error()
	if strings.Contains(text, secret) || !strings.HasPrefix(text, "store: status: ") || !strings.HasSuffix(text, "(and 1 more)") {
		t.Fatalf("text = %q", text)
	}
}

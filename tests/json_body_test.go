package tests

import (
	"testing"

	"github.com/panniercms/pannier/internal/testkit"
)

// A JSON body is stored as the client sent it, although the application
// runs Laravel Go's default TrimStrings and ConvertEmptyStrings, which apply
// to r.JSON since v0.4.0: the space between two rich text nodes stays, and
// Pannier's own rules decide the rest (ADR 0001, note of 2026-12-16).
func TestJSONBodiesAreNotTrimmed(t *testing.T) {
	client := newClient(t)
	api := client.WithToken(testkit.Token(t, client, "ada@example.com", "admin"))
	created := api.PostJSON("/api/v1/articles", map[string]any{
		"title": "Spaced  out ",
		"body": map[string]any{"type": "doc", "content": []any{map[string]any{
			"type": "paragraph",
			"content": []any{
				map[string]any{"type": "text", "text": "Hello "},
				map[string]any{"type": "text", "text": "world", "marks": []any{map[string]any{"type": "bold"}}},
			},
		}}},
	}).AssertCreated().
		AssertJSONPath("body.content.0.content.0.text", "Hello ").
		AssertJSONPath("body.content.0.content.1.text", "world")
	// A text field's ends are the store's to tidy, as before; nothing else
	// changes it.
	if title := created.JSON[map[string]any]()["title"]; title != "Spaced  out" {
		t.Fatalf("title %q", title)
	}
}

package tests

import (
	"testing"

	laravel "go.laravel.com"

	"github.com/panniercms/pannier"
	"github.com/panniercms/pannier/internal/testkit"
	"github.com/panniercms/pannier/webhook"
	"github.com/panniercms/pannier/webhooks/receiver"
)

// The names ADR 0056 changed work under the old one until 0.8. Remove this
// file, and what it uses, then.
func TestTheNamesRenamedIn07StillWork(t *testing.T) {
	// Config.Workflows: Laravel Go's workflow tables are made for them.
	client, _ := testkit.NewAppWith(t, func(cfg *pannier.Config) { cfg.Workflows = []any{holdBooking{}} }, laravel.Options{}, nil)
	client.AssertDatabaseCount("workflow_runs", 0)

	// pannier:workflow and pannier:tokens notify.
	client.Command("pannier:workflow list").AssertSuccessful().AssertOutputContains("No workflows.")
	client.Command("pannier:workflows list").AssertSuccessful().AssertOutputContains("No workflows.")
	client.Command("pannier:tokens notify").AssertSuccessful()
	client.Command("pannier:token --notify-expiring").AssertSuccessful()
	client.Command("pannier:token --notify-expiring ada@example.com").AssertExitCode(2)

	// POST /releases/{id}/schedule answers as PUT does.
	api := client.WithToken(testkit.Token(t, client, "ada@example.com", "admin"))
	at := map[string]any{"publish_at": "2099-01-01T09:00:00Z"}
	api.PutJSON("/api/v1/releases/none/schedule", at).AssertNotFound()
	api.PostJSON("/api/v1/releases/none/schedule", at).AssertNotFound()

	// Package webhook names the receivers' types.
	family := func(e webhook.Event) string { return e.Family() }
	if got := family(receiver.Event{Type: "record.created"}); got != "record" {
		t.Errorf("family %q", got)
	}
}

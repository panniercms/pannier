package tests

import (
	"slices"
	"strings"
	"testing"

	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/db"

	"github.com/panniercms/pannier"
	"github.com/panniercms/pannier/internal/testkit"
	"github.com/panniercms/pannier/webhook"
	"github.com/panniercms/pannier/webhooks/receiver"
)

// The names ADR 0056 changed work under the old one until 0.8. Remove this
// file, and what it uses, then.
func TestTheNamesRenamedIn07StillWork(t *testing.T) {
	// Config.Workflows: Pannier makes Laravel Go's workflow tables for them.
	cms := pannier.MustNew(pannier.Config{Workflows: []any{holdBooking{}}})
	list, err := laravel.Migrations(laravel.Options{Packages: []laravel.Package{cms}, Env: config.NewEnv(map[string]string{"APP_ENV": "testing"})})
	if err != nil || !slices.ContainsFunc(list, func(m db.Migration) bool { return strings.HasSuffix(m.Name, "_create_workflow_tables") }) {
		t.Errorf("no workflow tables' migration for Config.Workflows: %v", err)
	}

	client, _ := testkit.NewAppWith(t, nil, laravel.Options{}, nil)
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

package payments_test

import (
	"net/http"
	"testing"

	"github.com/panniercms/pannier/internal/testkit"
)

// The webhook takes no files: one is refused before Laravel Go copies it
// to the temporary directory, which is read-only here (v0.5.1).
func TestTheWebhookRefusesFilesBeforeWritingThem(t *testing.T) {
	f := newFixture(t)
	testkit.ReadOnlyTempDir(t)
	res := f.client.Do(testkit.MultipartWithFile(t, http.MethodPost, "/webhooks/payments"))
	if res.Status != http.StatusRequestEntityTooLarge {
		t.Fatalf("the webhook answered a file with %d, want 413", res.Status)
	}
}

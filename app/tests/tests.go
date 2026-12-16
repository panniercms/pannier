// Package tests builds the application for feature tests, from the same
// bootstrap.Options the binary runs.
package tests

import (
	"os"
	"testing"

	"go.laravel.com/laraveltest"

	"app/bootstrap"
)

// New returns a test client with a fresh database.
func New(t testing.TB, with ...laraveltest.Option) *laraveltest.Client {
	url := os.Getenv("PANNIER_TEST_DATABASE_URL")
	if url == "" {
		url = "sqlite::memory:"
	}
	with = append([]laraveltest.Option{
		laraveltest.Env(map[string]string{
			"APP_ENV":           "testing",
			"APP_URL":           "http://example.com",
			"APP_DEBUG":         "true",
			"APP_KEY":           "base64:AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8=",
			"BCRYPT_ROUNDS":     "4",
			"CACHE_STORE":       "memory",
			"DATABASE_URL":      url,
			"OTEL_SDK_DISABLED": "true",
			"QUEUE_CONNECTION":  "sync",
			"SESSION_DRIVER":    "memory",
		}),
		laraveltest.RefreshDatabase,
	}, with...)
	return laraveltest.New(t, bootstrap.Options(), with...)
}

package backup

import (
	"path/filepath"
	"strings"

	"go.laravel.com/config"
)

// DatabaseURL returns the default connection's URL.
func DatabaseURL(cfg *config.Config) string {
	if cfg.Database.Default != "" {
		return cfg.Database.Connections[cfg.Database.Default].URL
	}
	return cfg.Database.URL
}

// SQLiteFile returns the database file of a sqlite: URL as the
// driver opens it, or "" for an in-memory database or another driver.
func SQLiteFile(cfg *config.Config) string {
	dsn := DatabaseURL(cfg)
	if !strings.HasPrefix(dsn, "sqlite:") {
		return ""
	}
	rest := strings.TrimPrefix(strings.TrimPrefix(dsn, "sqlite:"), "//")
	p, _, _ := strings.Cut(rest, "?")
	if p == ":memory:" || p == "" {
		return ""
	}
	if !filepath.IsAbs(p) {
		p = filepath.Join(cfg.App.BasePath, p)
	}
	return p
}

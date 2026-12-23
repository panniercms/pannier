// Package archtest checks the boundaries described in ARCHITECTURE.md, so a
// pull request that crosses one fails CI with an explanation instead of
// relying on a reviewer to notice.
package archtest

import (
	"os/exec"
	"strings"
	"testing"
)

const module = "github.com/panniercms/pannier"

// core lists the packages that hold Pannier's logic. They may use Laravel
// Go's database and validation packages, but nothing from its HTTP layer, so
// they can be read, tested and reused without a running web application.
var core = []string{"schema", "access", "version", "internal/version", "audit", "internal/audit", "store", "internal/store", "internal/openapi", "internal/tsgen", "i18n", "internal/forms", "internal/redirects", "internal/sitestrings", "seo", "agents", "calendars", "webhooks", "internal/webhooks"}

// allowedLaravel lists the go.laravel.com packages core may depend on,
// directly or indirectly.
var allowedLaravel = map[string]bool{
	"go.laravel.com/db":         true,
	"go.laravel.com/schema":     true,
	"go.laravel.com/validation": true,
	"go.laravel.com/config":     true, // needed by db for connection settings
	"go.laravel.com/crypt":      true,
	"go.laravel.com/date":       true,
	"go.laravel.com/hash":       true,
	"go.laravel.com/lottery":    true,
	"go.laravel.com/numeric":    true,
	"go.laravel.com/pagination": true,
	"go.laravel.com/str":        true,
}

func TestCoreDoesNotDependOnTheHTTPLayer(t *testing.T) {
	for _, pkg := range core {
		out, err := exec.Command("go", "list", "-deps", module+"/"+pkg).Output()
		if err != nil {
			t.Fatalf("go list %s: %v", pkg, err)
		}
		for _, dep := range strings.Fields(string(out)) {
			switch {
			case strings.HasPrefix(dep, "go.laravel.com/internal/"):
				// Implementation details of the allowed packages.
			case strings.HasPrefix(dep, "go.laravel.com") && !allowedLaravel[dep]:
				t.Errorf("%s depends on %s. Core packages must not use Laravel Go's HTTP layer; move this code to the root package or internal/.", pkg, dep)
			case dep == module+"/mailer", dep == module+"/internal/mailer":
				t.Errorf("%s depends on %s. Core packages do not send mail (ADR 0035); the root package and internal/ do.", pkg, dep)
			case strings.HasPrefix(dep, module+"/internal/") && !isAllowedInternal(dep):
				t.Errorf("%s depends on %s. Core packages must not import the HTTP edge (internal/api, internal/adminui, internal/accounts).", pkg, dep)
			}
		}
	}
}

// TestSEOUsesOnlyTheStandardLibrary keeps package seo, the structured data
// types (ADR 0033, section 9), free of the store and HTTP, so a front end
// in Go can describe its pages with it whatever it reads them from.
func TestSEOUsesOnlyTheStandardLibrary(t *testing.T) {
	out, err := exec.Command("go", "list", "-deps", module+"/seo").Output()
	if err != nil {
		t.Fatalf("go list seo: %v", err)
	}
	for _, dep := range strings.Fields(string(out)) {
		if dep != module+"/seo" && strings.Contains(strings.SplitN(dep, "/", 2)[0], ".") {
			t.Errorf("seo depends on %s. It uses only the standard library.", dep)
		}
	}
}

// TestFormsSitsBelowTheHTTPLayer keeps package forms, which sites import
// (ADR 0054, step 6), between the store and the root package: it may send
// mail and call captcha providers with Laravel Go's mail and HTTP client,
// but not serve requests or reach the admin and the API.
func TestFormsSitsBelowTheHTTPLayer(t *testing.T) {
	out, err := exec.Command("go", "list", "-deps", module+"/forms").Output()
	if err != nil {
		t.Fatalf("go list forms: %v", err)
	}
	allowed := map[string]bool{"go.laravel.com/mail": true, "go.laravel.com/httpclient": true}
	for _, dep := range strings.Fields(string(out)) {
		switch {
		case strings.HasPrefix(dep, "go.laravel.com/internal/"):
		case strings.HasPrefix(dep, "go.laravel.com") && !allowedLaravel[dep] && !allowed[dep]:
			t.Errorf("forms depends on %s. It may use Laravel Go's mail and HTTP client, not its HTTP layer.", dep)
		case strings.HasPrefix(dep, module+"/internal/") && !isAllowedInternal(dep):
			t.Errorf("forms depends on %s. It must not import the HTTP edge (internal/api, internal/adminui, internal/accounts).", dep)
		}
	}
}

func isAllowedInternal(pkg string) bool {
	// internal/redirects holds the redirects' rules without a database or
	// HTTP (ADR 0033), so the generators' fixtures can use the collection.
	// internal/sitestrings keeps the string screen's source hashes with
	// the store and no HTTP (ADR 0046); it is core itself.
	// internal/background imports nothing: the root package tells audit
	// through it which job a ctx runs in (ADR 0050, section 6).
	// internal/webhooks keeps the webhooks and their delivery log with the
	// store and no HTTP (ADR 0045), and package webhooks names its types
	// (ADR 0054, step 5); it is core itself. internal/netguard, which it
	// uses, only decides which addresses may be called.
	// internal/forms holds what forms are made of without a database or
	// HTTP (ADR 0034); the store imports it, and package forms names its
	// types (ADR 0054, step 6). It is core itself.
	// internal/datefmt writes dates from i18n's formats.json, with no
	// database or HTTP (ADR 0055, section 2).
	// internal/openapi and internal/tsgen derive documents from the registry
	// (ADR 0056); they are core themselves.
	// internal/store, internal/audit and internal/version are what the
	// packages of the same names give sites a part of (ADR 0056).
	return strings.HasSuffix(pkg, "/internal/store") || strings.HasSuffix(pkg, "/internal/audit") || strings.HasSuffix(pkg, "/internal/version") ||
		strings.HasSuffix(pkg, "/internal/openapi") || strings.HasSuffix(pkg, "/internal/tsgen") || strings.HasSuffix(pkg, "/internal/brand") || strings.HasSuffix(pkg, "/internal/datefmt") || strings.HasSuffix(pkg, "/internal/forms") || strings.HasSuffix(pkg, "/internal/redirects") ||
		strings.HasSuffix(pkg, "/internal/sitestrings") || strings.HasSuffix(pkg, "/internal/background") ||
		strings.HasSuffix(pkg, "/internal/webhooks") || strings.HasSuffix(pkg, "/internal/netguard")
}

// TestMailerStandsAlone keeps the mailer package free of Pannier's own
// packages (ADR 0035), so an application can use its transports without
// the admin.
func TestMailerStandsAlone(t *testing.T) {
	out, err := exec.Command("go", "list", "-deps", module+"/mailer").Output()
	if err != nil {
		t.Fatalf("go list mailer: %v", err)
	}
	for _, dep := range strings.Fields(string(out)) {
		// The address guard (ADR 0045) is shared with webhooks and imports
		// the standard library only.
		if strings.HasPrefix(dep, module+"/") && dep != module+"/mailer" && dep != module+"/internal/mailer" && dep != module+"/internal/netguard" {
			t.Errorf("mailer depends on %s. It may import Laravel Go's mail, internal/netguard and the standard library only.", dep)
		}
	}
}

// TestStandardLibraryOnly keeps the webhook verification package, which
// receivers import on their own, and the address guard free of every
// module but the standard library (ADR 0045).
func TestStandardLibraryOnly(t *testing.T) {
	for _, pkg := range []string{"webhooks/receiver", "internal/netguard"} {
		out, err := exec.Command("go", "list", "-deps", "-f", "{{if not .Standard}}{{.ImportPath}}{{end}}", module+"/"+pkg).Output()
		if err != nil {
			t.Fatalf("go list %s: %v", pkg, err)
		}
		for _, dep := range strings.Fields(string(out)) {
			if dep != module+"/"+pkg && dep != module+"/internal/netguard" {
				t.Errorf("%s depends on %s. It may import the standard library only.", pkg, dep)
			}
		}
	}
}

// rootUsers are the internal packages allowed to import the root package:
// the test application and the fixture whose generated Go types use
// pannier.Meta. Both are for tests.
var rootUsers = map[string]bool{
	module + "/internal/testkit":      true,
	module + "/internal/fixture/blog": true,
}

// TestInternalPackagesDoNotImportTheRoot keeps the root package the edge
// that wires the implementations in internal/: an internal package gets
// what it needs from the installation as values (a struct of dependencies
// or a few functions), never by importing the root package, so the root
// stays the public API and the glue (ARCHITECTURE.md).
func TestInternalPackagesDoNotImportTheRoot(t *testing.T) {
	out, err := exec.Command("go", "list", "-f", `{{.ImportPath}}{{range .Imports}} {{.}}{{end}}`, module+"/internal/...").Output()
	if err != nil {
		t.Fatalf("go list: %v", err)
	}
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		fields := strings.Fields(line)
		if len(fields) == 0 || rootUsers[fields[0]] {
			continue
		}
		for _, imp := range fields[1:] {
			if imp == module {
				t.Errorf("%s imports the root package. Give it what it needs as values from the root package instead.", fields[0])
			}
		}
	}
}

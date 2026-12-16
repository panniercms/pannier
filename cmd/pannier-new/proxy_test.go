package main

import (
	"archive/zip"
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// These tests never touch the network: the Go module proxy is a directory
// (GOPROXY=file://…) holding a small fake Pannier and a fake starter, laid
// out as proxy.golang.org serves the release tags v0.4.0 and
// starters/studio/v0.4.0 (ADR 0037, ADR 0017's note on starter tags).

const fakeVersion = "v0.4.0"

// fakeStarter is a starter shaped like the real ones: a nested module that
// imports Pannier and its own packages, with Pannier replaced by the checkout.
var fakeStarter = map[string]string{
	"go.mod": "module github.com/panniercms/pannier/starters/studio\n\ngo 1.27.4\n\nrequire github.com/panniercms/pannier v0.0.0\n\nreplace github.com/panniercms/pannier => ../..\n",
	"main.go": `package main

import (
	"fmt"
	"os"

	"github.com/panniercms/pannier"
	"github.com/panniercms/pannier/starters/studio/content"
)

func main() {
	if len(os.Args) > 1 && os.Args[1] == "key:generate" {
		if err := os.WriteFile(".env", []byte("APP_KEY=base64:fake\n"), 0o600); err != nil {
			panic(err)
		}
		return
	}
	fmt.Println(pannier.Name, content.Title)
}
`,
	"content/content.go": "package content\n\n// Title is the site's name.\nconst Title = \"Journal\"\n",
	".env.example":       "APP_KEY=\n",
	"storage/.gitkeep":   "",
}

var fakePannier = map[string]string{
	"go.mod":     "module github.com/panniercms/pannier\n\ngo 1.27.4\n",
	"pannier.go": "package pannier\n\n// Name is the product's name.\nconst Name = \"Pannier\"\n",
}

// fakeProxy makes a proxy directory with the fake modules and points the
// go command at it, offline, with its own module cache.
func fakeProxy(t *testing.T) {
	t.Helper()
	proxy := t.TempDir()
	addModule(t, proxy, pannierModule, fakeVersion, fakePannier)
	addModule(t, proxy, startersPath+"studio", fakeVersion, fakeStarter)
	offline(t, "file://"+filepath.ToSlash(proxy))
}

// offline points the go command at proxy and nowhere else.
func offline(t *testing.T, proxy string) {
	t.Helper()
	t.Setenv("GOPROXY", proxy)
	t.Setenv("GOSUMDB", "off")
	t.Setenv("GOPRIVATE", "")
	t.Setenv("GONOPROXY", "")
	t.Setenv("GONOSUMDB", "")
	t.Setenv("GOTOOLCHAIN", "local")
	t.Setenv("GOMODCACHE", t.TempDir())
	t.Setenv("GOFLAGS", "-modcacherw")
}

// addModule writes path@version into proxy as the module proxy protocol
// lays it out: list, .info, .mod and .zip under <path>/@v/.
func addModule(t *testing.T, proxy, path, version string, files map[string]string) {
	t.Helper()
	at := filepath.Join(proxy, filepath.FromSlash(path), "@v")
	if err := os.MkdirAll(at, 0o755); err != nil {
		t.Fatal(err)
	}
	write(t, at, "list", version+"\n")
	write(t, at, version+".info", `{"Version":"`+version+`","Time":"2026-12-01T00:00:00Z"}`)
	write(t, at, version+".mod", files["go.mod"])
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, content := range files {
		w, err := zw.Create(path + "@" + version + "/" + name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(w, content); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	write(t, at, version+".zip", buf.String())
}

// withVersion makes pannier-new believe it was built as version v.
func withVersion(t *testing.T, v string) {
	t.Helper()
	old := buildVersion
	buildVersion = func() string { return v }
	t.Cleanup(func() { buildVersion = old })
}

// Without --from or --version, pannier-new fetches the starter at its own
// version, gives it its own module path, makes it depend on that Pannier
// release, and writes starter.json and .env, as users get it.
func TestInstallFromTheModuleProxyAtItsOwnVersion(t *testing.T) {
	if testing.Short() {
		t.Skip("runs the go command")
	}
	fakeProxy(t)
	withVersion(t, fakeVersion)
	dir := filepath.Join(t.TempDir(), "mysite")
	var out bytes.Buffer
	if err := run([]string{dir, "--module", "example.com/mysite"}, &out, &out); err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	if !strings.Contains(out.String(), "Downloading "+startersPath+"studio@"+fakeVersion) {
		t.Errorf("output:\n%s", out.String())
	}
	mod := read(t, dir, "go.mod")
	if !strings.Contains(mod, "module example.com/mysite\n") || !strings.Contains(mod, pannierModule+" "+fakeVersion) || strings.Contains(mod, "replace") {
		t.Errorf("go.mod:\n%s", mod)
	}
	if !strings.Contains(read(t, dir, "main.go"), `"example.com/mysite/content"`) {
		t.Errorf("main.go:\n%s", read(t, dir, "main.go"))
	}
	assertNoStarterImports(t, dir)
	if got := read(t, dir, "starter.json"); got != "{\n  \"starter\": \"studio\",\n  \"pannier\": \""+fakeVersion+"\"\n}\n" {
		t.Errorf("starter.json: %s", got)
	}
	if !strings.Contains(read(t, dir, ".env"), "APP_KEY=base64:") {
		t.Error(".env has no key")
	}
	goRun(t, dir, "vet", "./...")
}

// A build from a checkout has no release version, so it cannot say which
// starter to fetch; the error says to use --from.
func TestADevelopmentBuildSuggestsFrom(t *testing.T) {
	for _, v := range []string{"", "(devel)", "v0.4.1-0.20261210093000-0123456789ab+dirty", "v0.0.0-20261210093000-0123456789ab"} {
		withVersion(t, v)
		err := run([]string{filepath.Join(t.TempDir(), "site")}, io.Discard, io.Discard)
		if err == nil || !strings.Contains(err.Error(), "--from ./starters/studio") || !strings.Contains(err.Error(), "--version") {
			t.Errorf("%q: got %v", v, err)
		}
	}
}

func TestReleaseVersions(t *testing.T) {
	for v, want := range map[string]bool{
		"v0.4.0":                               true,
		"v1.12.3":                              true,
		"v0.5.0-rc.1":                          true,
		"":                                     false,
		"(devel)":                              false,
		"0.4.0":                                false,
		"v0.4":                                 false,
		"v0.04.0":                              false,
		"v0.4.0+dirty":                         false,
		"v0.4.1-0.20261210093000-0123456789ab": false,
		"v0.4.1-0.20261210093000-0123456789ab+dirty": false,
		"v0.0.0-20261210093000-0123456789ab":         false,
		"v0.5.0-rc.1.0.20261210093000-0123456789ab":  false,
	} {
		if got := releaseVersion(v); got != want {
			t.Errorf("releaseVersion(%q) = %v, want %v", v, got, want)
		}
	}
}

func TestAnUnknownStarterIsRefused(t *testing.T) {
	if testing.Short() {
		t.Skip("runs the go command")
	}
	fakeProxy(t)
	withVersion(t, fakeVersion)
	// This pannier-new knows its own release's starters.
	err := run([]string{"--starter", "bakery", filepath.Join(t.TempDir(), "site")}, io.Discard, io.Discard)
	if err == nil || !strings.Contains(err.Error(), `no starter named "bakery" in Pannier`) {
		t.Errorf("got %v", err)
	}
	// Another release's, it asks the proxy.
	err = run([]string{"--starter", "bakery", "--version", fakeVersion, filepath.Join(t.TempDir(), "site")}, io.Discard, io.Discard)
	if err == nil || !strings.Contains(err.Error(), "there is no bakery starter at Pannier "+fakeVersion) {
		t.Errorf("got %v", err)
	}
	err = run([]string{"--version", "v0.9.9", filepath.Join(t.TempDir(), "site")}, io.Discard, io.Discard)
	if err == nil || !strings.Contains(err.Error(), "v0.9.9 is not a Pannier release") {
		t.Errorf("got %v", err)
	}
}

// Without the network (here a proxy that refuses connections on the
// loopback, and GOPROXY=off), the error says so and suggests --from.
func TestNoNetwork(t *testing.T) {
	if testing.Short() {
		t.Skip("runs the go command")
	}
	withVersion(t, fakeVersion)
	for _, proxy := range []string{"http://127.0.0.1:9", "off"} {
		offline(t, proxy)
		dir := filepath.Join(t.TempDir(), "site")
		err := run([]string{dir}, io.Discard, io.Discard)
		if err == nil || !strings.Contains(err.Error(), "could not reach the Go module proxy") || !strings.Contains(err.Error(), "--from ./starters/studio") {
			t.Errorf("GOPROXY=%s: got %v", proxy, err)
		}
		if _, err := os.Stat(dir); err == nil {
			t.Errorf("GOPROXY=%s: the directory was made", proxy)
		}
	}
}

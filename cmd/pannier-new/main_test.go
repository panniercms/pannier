package main

import (
	"archive/zip"
	"bytes"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// starterDir is the Journal in this repository.
var starterDir = filepath.Join("..", "..", "starters", "journal")

func TestFlagsMayComeBeforeOrAfterTheDirectory(t *testing.T) {
	for _, args := range [][]string{
		{"mysite", "--starter", "studio", "--module", "example.com/mysite"},
		{"--starter", "studio", "mysite", "--module", "example.com/mysite"},
		{"--module=example.com/mysite", "mysite"},
	} {
		o, err := parse(args, io.Discard)
		if err != nil {
			t.Fatalf("%v: %v", args, err)
		}
		if o.dir != "mysite" || o.starter != "studio" || o.module != "example.com/mysite" {
			t.Errorf("%v: got %+v", args, o)
		}
	}
	for args, want := range map[string]string{
		"":                               "name the directory",
		"a b":                            "one directory only",
		"--from x --version v0.4.0 site": "cannot be used together",
		"--starter ../evil site":         "not a starter's name",
	} {
		_, err := parse(strings.Fields(args), io.Discard)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: got %v, want an error with %q", args, err, want)
		}
	}
}

// With --from, the starter is named by its directory, so starter.json and
// the summary say "studio" for --from starters/studio, not --starter's
// default.
func TestFromNamesTheStarterByItsDirectory(t *testing.T) {
	src := filepath.Join("..", "..", "starters", "studio")
	for args, want := range map[string]string{
		"--from " + src + " site":                      "studio",
		"--from " + src + " --starter studio site":     "studio",
		"--starter fernhallow site":                    "fernhallow",
		"site":                                         "studio",
		"--from " + src + " --starter fernhallow site": "",
	} {
		o, err := parse(strings.Fields(args), io.Discard)
		if err != nil {
			t.Fatalf("%q: %v", args, err)
		}
		got, err := starterName(o, src)
		if want == "" {
			if err == nil || !strings.Contains(err.Error(), "different starters") {
				t.Errorf("%q: got %q, %v; want an error", args, got, err)
			}
			continue
		}
		if err != nil || got != want {
			t.Errorf("%q: got %q, %v; want %q", args, got, err, want)
		}
	}
}

func TestListNamesTheStarters(t *testing.T) {
	var out bytes.Buffer
	if err := run([]string{"--list"}, &out, io.Discard); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(out.String(), "studio ") {
		t.Errorf("got %q", out.String())
	}
	for _, want := range []string{"journal ", "fernhallow ", "guesthouse"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("--list lacks %q: %q", want, out.String())
		}
	}
	// Every starter in the list is a directory under starters/, and the
	// other way round.
	dirs, err := filepath.Glob(filepath.Join("..", "..", "starters", "*", "go.mod"))
	if err != nil {
		t.Fatal(err)
	}
	if len(dirs) != len(starters) {
		t.Errorf("%d starters under starters/, %d in --list", len(dirs), len(starters))
	}
	for _, s := range starters {
		if !strings.Contains(out.String(), s.name+" ") {
			t.Errorf("--list lacks %s: %q", s.name, out.String())
		}
		if _, err := os.Stat(filepath.Join("..", "..", "starters", s.name, "go.mod")); err != nil {
			t.Errorf("%s is listed but has no directory: %v", s.name, err)
		}
		// The starters' demos are in English only; another language is
		// one a site adds (each README says how).
		if !strings.Contains(s.about, " in English") || strings.Contains(s.about, "English and") {
			t.Errorf("%s is described in other languages than English: %q", s.name, s.about)
		}
	}
}

func TestItRefusesADirectoryThatIsNotEmpty(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "notes.txt"), []byte("mine"), 0o644); err != nil {
		t.Fatal(err)
	}
	err := run([]string{"--from", starterDir, dir}, io.Discard, io.Discard)
	if err == nil || !strings.Contains(err.Error(), "is not empty") {
		t.Fatalf("got %v", err)
	}
	if data, _ := os.ReadFile(filepath.Join(dir, "notes.txt")); string(data) != "mine" {
		t.Error("the file was changed")
	}
}

func TestImportsAreRewrittenAndTheSeedTakenOut(t *testing.T) {
	src := `package content

import (
	"github.com/panniercms/pannier"

	"github.com/panniercms/pannier/starters/journal/seed"
	"github.com/panniercms/pannier/starters/journal/handlers"
)

var _ = handlers.X

var Pannier = pannier.MustNew(pannier.Config{
	Hooks: nil,
	// The demo content.
	Seeds: []pannier.Seed{{Name: "journal", Files: seed.Files}},
})
`
	out, changed, err := rewriteFile("content.go", []byte(src), "github.com/panniercms/pannier/starters/journal", "example.com/mysite", true)
	if err != nil || !changed {
		t.Fatal(changed, err)
	}
	got := string(out)
	for _, gone := range []string{"starters/journal", "Seeds:", "The demo content", "seed.Files"} {
		if strings.Contains(got, gone) {
			t.Errorf("%q is still in\n%s", gone, got)
		}
	}
	if !strings.Contains(got, `"example.com/mysite/handlers"`) || !strings.Contains(got, `"github.com/panniercms/pannier"`) {
		t.Errorf("imports:\n%s", got)
	}

	// A file without the old path is left as it is.
	if _, changed, _ := rewriteFile("x.go", []byte("package x\n\nimport \"fmt\"\n\nvar _ = fmt.Sprint\n"), "github.com/panniercms/pannier/starters/journal", "x", true); changed {
		t.Error("a file without the starter's imports was changed")
	}
}

// From a checkout, as CI does: the site builds against the checkout, with
// its own module path and none of the starter's.
func TestInstallFromACheckout(t *testing.T) {
	if testing.Short() {
		t.Skip("builds a site")
	}
	dir := filepath.Join(t.TempDir(), "mysite")
	var out bytes.Buffer
	if err := run([]string{dir, "--from", starterDir, "--module", "example.com/mysite"}, &out, &out); err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	mod := read(t, dir, "go.mod")
	root, _ := filepath.Abs(filepath.Join("..", ".."))
	for _, want := range []string{"module example.com/mysite\n", "replace github.com/panniercms/pannier => " + root + "\n"} {
		if !strings.Contains(mod, want) {
			t.Errorf("go.mod has no %q:\n%s", want, mod)
		}
	}
	if strings.Contains(mod, "=> ../..") {
		t.Error("go.mod still replaces Pannier with ../..")
	}
	assertNoStarterImports(t, dir)
	if got := read(t, dir, "starter.json"); got != "{\n  \"starter\": \"journal\",\n  \"pannier\": \"devel\"\n}\n" {
		t.Errorf("starter.json: %s", got)
	}
	if env := read(t, dir, ".env"); !strings.Contains(env, "APP_KEY=base64:") {
		t.Errorf(".env has no key:\n%s", env)
	}
	for _, left := range []string{"storage/journal.sqlite", "storage/app/media"} {
		if _, err := os.Stat(filepath.Join(dir, left)); err == nil {
			t.Errorf("%s was copied", left)
		}
	}
	goRun(t, dir, "vet", "./...")
}

// --no-seed leaves seed/ out, and the site still builds.
func TestInstallWithoutTheDemoContent(t *testing.T) {
	if testing.Short() {
		t.Skip("builds a site")
	}
	dir := filepath.Join(t.TempDir(), "plain")
	var out bytes.Buffer
	if err := run([]string{"--from", starterDir, "--no-seed", dir}, &out, &out); err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	if _, err := os.Stat(filepath.Join(dir, "seed")); err == nil {
		t.Error("seed/ was copied")
	}
	if strings.Contains(read(t, dir, "content/content.go"), "Seeds:") {
		t.Error("content.go still has Seeds")
	}
	if !strings.Contains(read(t, dir, "go.mod"), "module plain\n") {
		t.Error("the module path is not the directory's name")
	}
	goRun(t, dir, "vet", "./...")
}

// From the module proxy, as users get it: a local proxy directory serves
// the starter as a nested module, the way the release tags publish it.
// Pannier itself is not on this proxy, so the test stops before go mod
// tidy; TestInstallFromACheckout builds a site.
func TestDownloadFromTheModuleProxy(t *testing.T) {
	if testing.Short() {
		t.Skip("runs go mod download")
	}
	proxy := t.TempDir()
	const version = "v0.4.0"
	module := startersPath + "journal"
	at := filepath.Join(proxy, filepath.FromSlash(module), "@v")
	if err := os.MkdirAll(at, 0o755); err != nil {
		t.Fatal(err)
	}
	write(t, at, "list", version+"\n")
	write(t, at, version+".info", `{"Version":"`+version+`","Time":"2026-12-01T00:00:00Z"}`)
	write(t, at, version+".mod", read(t, starterDir, "go.mod"))
	zipModule(t, starterDir, module+"@"+version+"/", filepath.Join(at, version+".zip"))

	t.Setenv("GOPROXY", "file://"+filepath.ToSlash(proxy))
	t.Setenv("GOSUMDB", "off")
	t.Setenv("GOMODCACHE", t.TempDir())
	t.Setenv("GOFLAGS", "-modcacherw")

	m, err := download(module, version)
	if err != nil {
		t.Fatal(err)
	}
	if m.Version != version {
		t.Errorf("version %q", m.Version)
	}
	dir := t.TempDir()
	if err := copyStarter(m.Dir, dir, false); err != nil {
		t.Fatal(err)
	}
	if err := goCmd(dir, nil, "mod", "edit", "-module", "example.com/mysite", "-dropreplace", pannierModule, "-require", pannierModule+"@"+version); err != nil {
		t.Fatal(err)
	}
	if err := rewriteImports(dir, module, "example.com/mysite", false); err != nil {
		t.Fatal(err)
	}
	mod := read(t, dir, "go.mod")
	if strings.Contains(mod, "replace") || !strings.Contains(mod, "github.com/panniercms/pannier "+version) {
		t.Errorf("go.mod:\n%s", mod)
	}
	assertNoStarterImports(t, dir)

	// A version the proxy does not have is reported as the go command
	// reports it.
	if _, err := download(module, "v0.9.9"); err == nil || !strings.Contains(err.Error(), "v0.9.9") {
		t.Errorf("got %v", err)
	}
}

// The installer imports only the standard library, so `go run …@latest`
// downloads nothing but Pannier's module (ADR 0037).
func TestOnlyTheStandardLibrary(t *testing.T) {
	cmd := exec.Command("go", "list", "-deps", "-f", "{{if not .Standard}}{{.ImportPath}}{{end}}", ".")
	out, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range strings.Fields(string(out)) {
		if p != pannierModule+"/cmd/pannier-new" {
			t.Errorf("imports %s", p)
		}
	}
}

func assertNoStarterImports(t *testing.T, dir string) {
	t.Helper()
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || !strings.HasSuffix(path, ".go") {
			return err
		}
		data, err := os.ReadFile(path)
		if strings.Contains(string(data), "pannier/starters/journal") {
			t.Errorf("%s still imports the starter's packages", path)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}

func zipModule(t *testing.T, src, prefix, dst string) {
	t.Helper()
	f, err := os.Create(dst)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	zw := zip.NewWriter(f)
	err = filepath.WalkDir(src, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, _ := filepath.Rel(src, path)
		rel = filepath.ToSlash(rel)
		if rel == ".env" || (strings.HasPrefix(rel, "storage/") && d.Name() != ".gitkeep") {
			return nil
		}
		w, err := zw.Create(prefix + rel)
		if err != nil {
			return err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		_, err = w.Write(data)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
}

func read(t *testing.T, dir, name string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, name))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func write(t *testing.T, dir, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func goRun(t *testing.T, dir string, args ...string) {
	t.Helper()
	if err := goCmd(dir, nil, args...); err != nil {
		t.Fatalf("go %s: %v", strings.Join(args, " "), err)
	}
}

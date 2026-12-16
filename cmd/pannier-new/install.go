package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"go/ast"
	"go/format"
	"go/parser"
	"go/token"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime/debug"
	"strconv"
	"strings"
)

// site is what install made.
type site struct {
	dir     string
	starter string
	version string
}

// starterName is the name of the starter o copies from src: with --from,
// the directory's name (starters/studio is "studio"), which --starter, if
// given, must match; otherwise --starter.
func starterName(o options, src string) (string, error) {
	if o.from == "" {
		return o.starter, nil
	}
	name := filepath.Base(src)
	if o.starterSet && o.starter != name {
		return "", usageError{fmt.Errorf("--starter %s and --from %s name different starters; --from alone is enough", o.starter, o.from)}
	}
	return name, nil
}

// install makes the site o asks for.
func install(o options, out io.Writer) (site, error) {
	if _, err := exec.LookPath("go"); err != nil {
		return site{}, errors.New("the go command is not on PATH; install Go from https://go.dev/dl/ first")
	}
	dir, err := filepath.Abs(o.dir)
	if err != nil {
		return site{}, err
	}
	if err := emptyDir(dir); err != nil {
		return site{}, err
	}
	s := site{dir: dir}

	// Where the starter comes from, and the Pannier it builds against.
	var src, replaceWith string
	if o.from != "" {
		src, replaceWith, err = local(o.from)
		if err != nil {
			return s, err
		}
		s.version = "devel"
		if s.starter, err = starterName(o, src); err != nil {
			return s, err
		}
		say(out, "Copying %s, built against the Pannier in %s.\n", src, replaceWith)
	} else {
		s.starter = o.starter
		version := o.version
		if version == "" {
			own := buildVersion()
			if !releaseVersion(own) {
				return s, usageError{devBuildError(own, o.starter)}
			}
			// This pannier-new knows the starters of its own release.
			if !knownStarter(o.starter) {
				return s, usageError{fmt.Errorf("there is no starter named %q in Pannier %s; pannier-new --list shows them", o.starter, own)}
			}
			version = own
		}
		path := startersPath + o.starter
		say(out, "Downloading %s@%s.\n", path, version)
		mod, err := download(path, version)
		if err != nil {
			return s, downloadError(o.starter, version, err)
		}
		src, s.version = mod.Dir, mod.Version
	}

	if err := os.MkdirAll(dir, 0o755); err != nil {
		return s, err
	}
	if err := copyStarter(src, dir, o.noSeed); err != nil {
		return s, err
	}

	// Its own module path, and the Pannier release instead of the
	// repository's copy.
	old, err := modulePath(dir)
	if err != nil {
		return s, err
	}
	module := o.module
	if module == "" {
		module = filepath.Base(dir)
	}
	edit := []string{"mod", "edit", "-module", module, "-dropreplace", pannierModule}
	if replaceWith != "" {
		edit = append(edit, "-replace", pannierModule+"="+replaceWith)
	} else {
		edit = append(edit, "-require", pannierModule+"@"+s.version)
	}
	if err := goCmd(dir, nil, edit...); err != nil {
		return s, fmt.Errorf("set the module path: %w", err)
	}
	if err := rewriteImports(dir, old, module, o.noSeed); err != nil {
		return s, err
	}
	say(out, "Resolving dependencies (go mod tidy).\n")
	if err := goCmd(dir, nil, "mod", "tidy"); err != nil {
		return s, fmt.Errorf("go mod tidy: %w", err)
	}

	// What the site was made from, for pannier:doctor and bug reports.
	made, err := json.MarshalIndent(struct {
		Starter string `json:"starter"`
		Pannier string `json:"pannier"`
	}{s.starter, s.version}, "", "  ")
	if err != nil {
		return s, err
	}
	if err := os.WriteFile(filepath.Join(dir, "starter.json"), append(made, '\n'), 0o644); err != nil {
		return s, err
	}

	// .env from .env.example, with a new key.
	say(out, "Writing .env with a new application key.\n")
	if err := goCmd(dir, out, "run", ".", "key:generate"); err != nil {
		return s, fmt.Errorf("key:generate: %w", err)
	}

	if o.setup {
		for _, args := range [][]string{
			{"run", ".", "migrate"},
			{"run", ".", "pannier:migrate", "-n"},
			// Every seeder: the admin account (its password printed once)
			// and, unless --no-seed, the starter's demo content.
			{"run", ".", "db:seed"},
		} {
			say(out, "Running go %s.\n", strings.Join(args, " "))
			if err := goCmd(dir, out, args...); err != nil {
				return s, fmt.Errorf("%s: %w", args[2], err)
			}
		}
	}
	return s, nil
}

// emptyDir checks that dir does not exist or is empty: pannier-new never
// writes over files.
func emptyDir(dir string) error {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if len(entries) > 0 {
		return usageError{fmt.Errorf("%s is not empty; name a new directory", dir)}
	}
	return nil
}

// buildVersion is the version pannier-new was built from; tests replace it.
var buildVersion = ownVersion

// ownVersion returns the version the Go build information records for
// pannier-new's module: v0.4.0 for `go run …/cmd/pannier-new@v0.4.0` or `go
// install …@v0.4.0`, "(devel)" or a pseudo-version such as
// v0.4.1-0.20261210093000-0123456789ab+dirty for a build from a checkout.
// There is no linker variable: pannier-new is only published through the Go
// module proxy, which always records the release (ADR 0037, note of
// 2026-12-10).
func ownVersion() string {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return ""
	}
	return info.Main.Version
}

var (
	semverRE = regexp.MustCompile(`^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)(-[0-9A-Za-z.-]+)?$`)
	pseudoRE = regexp.MustCompile(`[0-9]{14}-[0-9a-f]{12}$`)
)

// releaseVersion reports whether v names a tagged Pannier release, such as
// v0.4.0 or v0.5.0-rc.1, and not a development build: "(devel)", a
// pseudo-version or anything with build metadata such as +dirty.
func releaseVersion(v string) bool {
	return semverRE.MatchString(v) && !pseudoRE.MatchString(v)
}

// devBuildError says what to do when pannier-new is not a release.
func devBuildError(own, starter string) error {
	built := "built from a checkout"
	if own != "" && own != "(devel)" {
		built = fmt.Sprintf("built from a checkout (%s)", own)
	}
	return fmt.Errorf("this pannier-new was %s, not from a Pannier release, so it cannot tell which release's starter to download. "+
		"In a Pannier checkout, copy the starter from it with --from ./starters/%s; "+
		"otherwise pass --version, such as --version v0.1.0, or run go run %s/cmd/pannier-new@latest", built, starter, pannierModule)
}

// knownStarter reports whether name is one of this pannier-new's starters.
func knownStarter(name string) bool {
	for _, s := range starters {
		if s.name == name {
			return true
		}
	}
	return false
}

// downloadError turns the go command's report of a failed download into
// one that says what to do.
func downloadError(starter, version string, err error) error {
	msg := err.Error()
	lower := strings.ToLower(msg)
	for _, offline := range []string{
		"dial tcp", "no such host", "connection refused", "network is unreachable",
		"i/o timeout", "tls handshake timeout", "connection reset", "temporary failure in name resolution",
		"goproxy=off",
	} {
		if strings.Contains(lower, offline) {
			return fmt.Errorf("could not reach the Go module proxy to download the %s starter. "+
				"Check the network connection (and GOPROXY, now %q), or copy the starter from a Pannier checkout with --from ./starters/%s.\n%s",
				starter, goproxy(), starter, msg)
		}
	}
	for _, missing := range []string{
		"404 not found", "410 gone", "unknown revision", "no matching versions", "invalid version",
		"not found", "no such file or directory", "does not contain package",
	} {
		if strings.Contains(lower, missing) {
			return fmt.Errorf("there is no %s starter at Pannier %s: either %s is not a Pannier release, or that release has no starter of that name (pannier-new --list shows this pannier-new's starters).\n%s",
				starter, version, version, msg)
		}
	}
	return err
}

// goproxy is the GOPROXY the go command uses, for error messages.
func goproxy() string {
	if out, err := goOutput(os.TempDir(), "env", "GOPROXY"); err == nil {
		return strings.TrimSpace(string(out))
	}
	return os.Getenv("GOPROXY")
}

// local returns the starter directory --from names, and the Pannier
// checkout its go.mod replaces Pannier with.
func local(from string) (src, pannier string, err error) {
	src, err = filepath.Abs(from)
	if err != nil {
		return "", "", err
	}
	var mod struct {
		Replace []struct {
			Old struct{ Path string }
			New struct{ Path string }
		}
	}
	data, err := goOutput(src, "mod", "edit", "-json")
	if err != nil {
		return "", "", fmt.Errorf("%s is not a starter: %w", from, err)
	}
	if err := json.Unmarshal(data, &mod); err != nil {
		return "", "", err
	}
	for _, r := range mod.Replace {
		if r.Old.Path == pannierModule {
			pannier = r.New.Path
			if !filepath.IsAbs(pannier) {
				pannier = filepath.Join(src, pannier)
			}
			return src, pannier, nil
		}
	}
	return "", "", fmt.Errorf("%s is not a starter in a Pannier checkout: its go.mod does not replace %s", from, pannierModule)
}

// module is what `go mod download -json` says of a module.
type module struct {
	Path, Version, Dir, Error string
}

// download fetches path@version through the Go module proxy (GOPROXY),
// checked against the checksum database, as `go get` does.
func download(path, version string) (module, error) {
	var m module
	tmp, err := os.MkdirTemp("", "pannier-new")
	if err != nil {
		return m, err
	}
	defer func() { _ = os.RemoveAll(tmp) }()
	// Run outside any module, so the download is the only thing asked.
	data, err := goOutput(tmp, "mod", "download", "-json", path+"@"+version)
	if jsonErr := json.Unmarshal(data, &m); jsonErr == nil && m.Error != "" {
		return m, fmt.Errorf("download %s@%s: %s", path, version, m.Error)
	}
	if err != nil {
		return m, fmt.Errorf("download %s@%s: %w", path, version, err)
	}
	if m.Dir == "" {
		return m, fmt.Errorf("download %s@%s: go mod download gave no directory", path, version)
	}
	return m, nil
}

// copyStarter copies the starter's files into dir. It leaves out what a
// run of the starter left behind (.env, the database, stored files), and
// seed/ with noSeed.
func copyStarter(src, dir string, noSeed bool) error {
	return filepath.WalkDir(src, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, path)
		if err != nil || rel == "." {
			return err
		}
		slash := filepath.ToSlash(rel)
		switch {
		case d.IsDir() && (d.Name() == ".git" || (noSeed && slash == "seed")):
			return filepath.SkipDir
		case d.Name() == ".env" || d.Name() == "starter.json":
			return nil
		case strings.HasPrefix(slash, "storage/") && !d.IsDir() && d.Name() != ".gitkeep":
			return nil
		}
		target := filepath.Join(dir, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		if !d.Type().IsRegular() {
			return fmt.Errorf("%s is not a regular file", path)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		// The module cache's files are read-only; the copy is the user's.
		return os.WriteFile(target, data, 0o644)
	})
}

// modulePath returns the module path in dir's go.mod.
func modulePath(dir string) (string, error) {
	data, err := goOutput(dir, "mod", "edit", "-json")
	if err != nil {
		return "", err
	}
	var mod struct{ Module struct{ Path string } }
	if err := json.Unmarshal(data, &mod); err != nil {
		return "", err
	}
	return mod.Module.Path, nil
}

// rewriteImports changes imports of old's packages to new's in every Go
// file under dir. With noSeed it also takes out the seed package's import
// and the Seeds field that uses it, since seed/ was not copied.
func rewriteImports(dir, old, new string, noSeed bool) error {
	return filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") {
			return err
		}
		src, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		out, changed, err := rewriteFile(path, src, old, new, noSeed)
		if err != nil || !changed {
			return err
		}
		return os.WriteFile(path, out, 0o644)
	})
}

func rewriteFile(name string, src []byte, old, new string, noSeed bool) ([]byte, bool, error) {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, name, src, parser.ParseComments)
	if err != nil {
		return nil, false, err
	}
	comments := ast.NewCommentMap(fset, f, f.Comments)
	changed := false
	seed := old + "/seed"
	for _, decl := range f.Decls {
		gen, ok := decl.(*ast.GenDecl)
		if !ok || gen.Tok != token.IMPORT {
			continue
		}
		specs := gen.Specs[:0]
		for _, spec := range gen.Specs {
			imp := spec.(*ast.ImportSpec)
			path, err := strconv.Unquote(imp.Path.Value)
			if err != nil {
				return nil, false, err
			}
			if noSeed && path == seed {
				changed = true
				continue
			}
			if path == old || strings.HasPrefix(path, old+"/") {
				imp.Path.Value = strconv.Quote(new + strings.TrimPrefix(path, old))
				changed = true
			}
			specs = append(specs, spec)
		}
		gen.Specs = specs
	}
	if noSeed && changed {
		// pannier.Config{…, Seeds: []pannier.Seed{{…, Files: seed.Files}}}
		ast.Inspect(f, func(n ast.Node) bool {
			lit, ok := n.(*ast.CompositeLit)
			if !ok {
				return true
			}
			elts := lit.Elts[:0]
			for _, e := range lit.Elts {
				if kv, ok := e.(*ast.KeyValueExpr); ok {
					if key, ok := kv.Key.(*ast.Ident); ok && key.Name == "Seeds" {
						continue
					}
				}
				elts = append(elts, e)
			}
			lit.Elts = elts
			return true
		})
	}
	if !changed {
		return src, false, nil
	}
	// Comments of what was taken out go with it.
	f.Comments = comments.Filter(f).Comments()
	var buf bytes.Buffer
	if err := format.Node(&buf, fset, f); err != nil {
		return nil, false, err
	}
	return buf.Bytes(), true, nil
}

// goCmd runs the go command in dir, with its output going to out (or
// returned in the error when out is nil).
func goCmd(dir string, out io.Writer, args ...string) error {
	cmd := exec.Command("go", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GOWORK=off")
	if out != nil {
		cmd.Stdout, cmd.Stderr = out, out
		return cmd.Run()
	}
	output, err := cmd.CombinedOutput()
	if err != nil && len(output) > 0 {
		return fmt.Errorf("%w\n%s", err, bytes.TrimSpace(output))
	}
	return err
}

// goOutput runs the go command in dir and returns its standard output.
func goOutput(dir string, args ...string) ([]byte, error) {
	cmd := exec.Command("go", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GOWORK=off")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	data, err := cmd.Output()
	if err != nil && stderr.Len() > 0 {
		return data, fmt.Errorf("%w\n%s", err, bytes.TrimSpace(stderr.Bytes()))
	}
	return data, err
}

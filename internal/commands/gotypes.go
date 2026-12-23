package commands

import (
	"bytes"
	"go/parser"
	"go/token"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"unicode"

	"github.com/panniercms/pannier/internal/brand"
	"github.com/panniercms/pannier/internal/doctor"
	"github.com/panniercms/pannier/internal/gogen"
)

// goPackageOf returns the package a Go file at path belongs to: that of the
// other Go files in its directory, or of the file itself, or else the
// directory's name.
func goPackageOf(path string) string {
	dir := filepath.Dir(path)
	if entries, err := os.ReadDir(dir); err == nil {
		for _, e := range entries {
			name := e.Name()
			if e.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
				continue
			}
			if pkg := packageClause(filepath.Join(dir, name)); pkg != "" {
				return pkg
			}
		}
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		abs = dir
	}
	var out strings.Builder
	for _, r := range strings.ToLower(filepath.Base(abs)) {
		if unicode.IsLetter(r) || (unicode.IsDigit(r) && out.Len() > 0) {
			out.WriteRune(r)
		}
	}
	if out.Len() == 0 {
		return "content"
	}
	return out.String()
}

// packageClause returns the package name of a Go file, or "".
func packageClause(path string) string {
	f, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.PackageClauseOnly)
	if err != nil {
		return ""
	}
	return f.Name.Name
}

// skippedDirs are not searched for generated Go types.
var skippedDirs = map[string]bool{"node_modules": true, "vendor": true, "storage": true, "testdata": true, "public": true}

// CheckGoTypes finds the Go types pannier:generate --go wrote under the
// directory the command runs in, and warns about each one that is out of
// date, as pannier:generate --go --check would fail. It reports nothing when
// there are none, as in a deployed binary.
func (inst *Install) CheckGoTypes(e *doctor.Env) []doctor.Result {
	if e.Dir == "" {
		return nil
	}
	var files []string
	_ = filepath.WalkDir(e.Dir, func(path string, d fs.DirEntry, err error) error {
		switch {
		case err != nil:
			// A directory that cannot be read is not searched.
			return filepath.SkipDir
		case d.IsDir():
			if path != e.Dir && (strings.HasPrefix(d.Name(), ".") || skippedDirs[d.Name()]) {
				return filepath.SkipDir
			}
		case strings.HasSuffix(path, ".go") && generatedByPannier(path):
			files = append(files, path)
		}
		return nil
	})
	results := make([]doctor.Result, len(files))
	for i, path := range files {
		results[i] = inst.checkGoTypesFile(e, path)
	}
	return results
}

// checkGoTypesFile compares a generated file with what the collections
// give now.
func (inst *Install) checkGoTypesFile(e *doctor.Env, path string) doctor.Result {
	rel, err := filepath.Rel(e.Dir, path)
	if err != nil {
		rel = path
	}
	want, err := gogen.Generate(inst.Registry(), inst.goOptions(packageClause(path)))
	if err != nil {
		return doctor.Fail("go types", "could not generate "+rel+": "+err.Error(), "report this as a bug")
	}
	have, err := os.ReadFile(path)
	switch {
	case err != nil:
		return doctor.Warn("go types", "could not read "+rel+": "+err.Error(), "check the file's permissions")
	case !bytes.Equal(have, want):
		return doctor.Warn("go types", rel+" is out of date: the collections changed since it was generated",
			"run `go run . "+brand.Slug+":generate --go "+filepath.ToSlash(rel)+"` and commit the result")
	}
	return doctor.OK("go types", "%s matches the collections", rel)
}

// generatedByPannier reports whether the Go file at path starts with the
// header pannier:generate --go writes.
func generatedByPannier(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer func() { _ = f.Close() }()
	head := make([]byte, len(gogen.Header)+1)
	if _, err := io.ReadFull(f, head); err != nil {
		return false
	}
	return string(head) == gogen.Header+"\n"
}

// goOptions are the Go generator's options for a file in package pkg.
func (inst *Install) goOptions(pkg string) gogen.Options {
	o := inst.Go
	o.Package = pkg
	return o
}

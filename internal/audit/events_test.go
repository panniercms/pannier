package audit

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// eventName is what an event's name looks like: "auth.signed_in".
var eventName = regexp.MustCompile(`^[a-z_]+\.[a-z_]+$`)

// auditConstants returns the event names declared in this package, by
// constant name.
func auditConstants(t *testing.T) map[string]string {
	t.Helper()
	out := map[string]string{}
	for _, f := range parseDir(t, ".") {
		for name, value := range stringConstants(f) {
			if eventName.MatchString(value) {
				out[name] = value
			}
		}
	}
	return out
}

// parseDir parses the Go files of dir, leaving out tests.
func parseDir(t *testing.T, dir string) []*ast.File {
	t.Helper()
	paths, err := filepath.Glob(filepath.Join(dir, "*.go"))
	if err != nil {
		t.Fatal(err)
	}
	var files []*ast.File
	for _, path := range paths {
		if strings.HasSuffix(path, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(token.NewFileSet(), path, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		files = append(files, f)
	}
	return files
}

// stringConstants returns the untyped string constants a file declares.
func stringConstants(f *ast.File) map[string]string {
	out := map[string]string{}
	for _, decl := range f.Decls {
		g, ok := decl.(*ast.GenDecl)
		if !ok || g.Tok != token.CONST {
			continue
		}
		for _, spec := range g.Specs {
			vs := spec.(*ast.ValueSpec)
			if vs.Type != nil {
				continue
			}
			for i, n := range vs.Names {
				if i >= len(vs.Values) {
					continue
				}
				if lit, ok := vs.Values[i].(*ast.BasicLit); ok && lit.Kind == token.STRING {
					if v, err := strconv.Unquote(lit.Value); err == nil {
						out[n.Name] = v
					}
				}
			}
		}
	}
	return out
}

// TestEventsListsEveryEvent fails when an event name declared here is not
// in Events: an event missing from it is in pannier_audit but never in
// Activity, the audit API or its export.
func TestEventsListsEveryEvent(t *testing.T) {
	for name, value := range auditConstants(t) {
		if !slices.Contains(Events, value) {
			t.Errorf("%s (%q) is not in audit.Events", name, value)
		}
	}
	seen := map[string]bool{}
	for _, e := range Events {
		if seen[e] {
			t.Errorf("%q is in audit.Events twice", e)
		}
		seen[e] = true
	}
}

// TestRecordedEventsAreListed reads every audit.Event the code writes and
// fails when its name is not one of the audit package's constants (or a
// constant that names one) or a literal in Events: event names live here,
// so the list above covers them.
func TestRecordedEventsAreListed(t *testing.T) {
	root, err := filepath.Abs("..")
	if err != nil {
		t.Fatal(err)
	}
	constants := auditConstants(t)
	// Every file of a directory shares its package's aliases, so each
	// directory is parsed for them once, not once per file.
	aliases := map[string]map[string]string{}
	err = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			switch d.Name() {
			case "node_modules", "testdata", ".git", "admin", "starters", "docs":
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		fset := token.NewFileSet()
		f, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			return err
		}
		inAudit := filepath.Dir(path) == filepath.Join(root, "audit")
		local, ok := aliases[filepath.Dir(path)]
		if !ok {
			local = packageAliases(t, filepath.Dir(path))
			aliases[filepath.Dir(path)] = local
		}
		ast.Inspect(f, func(n ast.Node) bool {
			lit, ok := n.(*ast.CompositeLit)
			if !ok || !isAuditEvent(lit.Type, inAudit) {
				return true
			}
			for _, el := range lit.Elts {
				kv, ok := el.(*ast.KeyValueExpr)
				if !ok {
					continue
				}
				if key, ok := kv.Key.(*ast.Ident); !ok || key.Name != "Event" {
					continue
				}
				where := fset.Position(kv.Pos()).String()
				switch v := kv.Value.(type) {
				case *ast.BasicLit:
					name, _ := strconv.Unquote(v.Value)
					if !slices.Contains(Events, name) {
						t.Errorf("%s: the event %q is not in audit.Events", where, name)
					}
				case *ast.SelectorExpr:
					// audit.Name must be one of its constants; another
					// selector is a field read back, such as a row's.
					if pkg, ok := v.X.(*ast.Ident); ok && pkg.Name == "audit" && constants[v.Sel.Name] == "" {
						t.Errorf("%s: audit.%s is not an event name", where, v.Sel.Name)
					}
				case *ast.Ident:
					if inAudit && constants[v.Name] != "" {
						continue
					}
					// A constant of the package that names an audit constant
					// passes; a parameter or variable is checked where it is
					// set.
					if alias, ok := local[v.Name]; ok && constants[alias] == "" {
						t.Errorf("%s: %s must name a constant of the audit package", where, v.Name)
					}
				}
			}
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// isAuditEvent reports whether a composite literal's type is audit.Event.
func isAuditEvent(typ ast.Expr, inAudit bool) bool {
	switch t := typ.(type) {
	case *ast.SelectorExpr:
		pkg, ok := t.X.(*ast.Ident)
		return ok && pkg.Name == "audit" && t.Sel.Name == "Event"
	case *ast.Ident:
		return inAudit && t.Name == "Event"
	}
	return false
}

// packageAliases returns a package's constants whose value is a constant
// of the audit package, by name: "AuditSubmissionListed" → "SubmissionListed".
// A constant with a string literal maps to "".
func packageAliases(t *testing.T, dir string) map[string]string {
	t.Helper()
	out := map[string]string{}
	for _, f := range parseDir(t, dir) {
		for _, decl := range f.Decls {
			g, ok := decl.(*ast.GenDecl)
			if !ok || g.Tok != token.CONST {
				continue
			}
			for _, spec := range g.Specs {
				vs := spec.(*ast.ValueSpec)
				for i, n := range vs.Names {
					if i >= len(vs.Values) {
						continue
					}
					switch v := vs.Values[i].(type) {
					case *ast.SelectorExpr:
						if pkg, ok := v.X.(*ast.Ident); ok && pkg.Name == "audit" {
							out[n.Name] = v.Sel.Name
						}
					case *ast.BasicLit:
						if s, err := strconv.Unquote(v.Value); err == nil && eventName.MatchString(s) {
							out[n.Name] = ""
						}
					}
				}
			}
		}
	}
	return out
}

// sentenceOf names the admin's sentence of the events Activity always
// says with a more precise one; every other event has activity.e.<name>.
var sentenceOf = map[string]string{
	SignInFailed: "activity.e.auth.wrongPassword",
}

// TestEveryEventHasASentence fails when an event of Events has no
// sentence in the admin's English messages, which Activity would show as
// its raw name.
func TestEveryEventHasASentence(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "admin", "src", "locales", "en.ts"))
	if err != nil {
		t.Fatal(err)
	}
	en := string(raw)
	for _, e := range Events {
		key := "activity.e." + e
		if k, ok := sentenceOf[e]; ok {
			key = k
		}
		if !strings.Contains(en, "'"+key+"'") {
			t.Errorf("%s has no sentence: add %q to admin/src/locales/en.ts", e, key)
		}
	}
}

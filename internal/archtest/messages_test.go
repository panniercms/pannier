package archtest

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/panniercms/pannier/i18n"
)

// The Go side of `npm run i18n:check` (ADR 0036, phase 2): text Pannier's
// Go code writes for an editor is an i18n.Message with a key, so the admin
// can show it in the editor's language. These checks read the code of the
// packages that write such text.

// messagePackages are the directories whose text reaches editors.
var messagePackages = []string{"schema", "store", "access", "internal/accounts", "internal/adminui", "internal/mailsettings"}

// stayEnglish lists the functions whose literal messages are meant to stay
// English, with the reason. Everything else must use a key.
var stayEnglish = map[string]string{
	// The query language of the REST API (filter, sort, search, expand,
	// fields, status, the sitemap's cursor): messages for developers about
	// a URL they wrote. The admin builds these queries itself.
	"store.List":         "query language",
	"store.planRead":     "query language",
	"store.applyFilters": "query language",
	"store.whereStatus":  "query language",
	"store.sitemapRange": "query language",
}

// repoRoot is the module's root, two levels up from this package.
func repoRoot(t *testing.T) string {
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	return filepath.Join(wd, "..", "..")
}

type goFile struct {
	pkg, path string
	file      *ast.File
	fset      *token.FileSet
}

func parseMessagePackages(t *testing.T) []goFile {
	t.Helper()
	var out []goFile
	for _, dir := range append(slices.Clone(messagePackages), "i18n", ".") {
		full := filepath.Join(repoRoot(t), dir)
		entries, err := os.ReadDir(full)
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range entries {
			if e.IsDir() || !strings.HasSuffix(e.Name(), ".go") || strings.HasSuffix(e.Name(), "_test.go") {
				continue
			}
			fset := token.NewFileSet()
			f, err := parser.ParseFile(fset, filepath.Join(full, e.Name()), nil, 0)
			if err != nil {
				t.Fatal(err)
			}
			out = append(out, goFile{pkg: f.Name.Name, path: filepath.Join(dir, e.Name()), file: f, fset: fset})
		}
	}
	return out
}

// isSentence reports whether e is literal English: a string literal with a
// space, fmt.Sprintf, or a + that joins one to something else.
func isSentence(e ast.Expr) bool {
	switch v := e.(type) {
	case *ast.BasicLit:
		if v.Kind != token.STRING {
			return false
		}
		s, err := strconv.Unquote(v.Value)
		return err == nil && strings.Contains(s, " ")
	case *ast.CallExpr:
		if sel, ok := v.Fun.(*ast.SelectorExpr); ok {
			if x, ok := sel.X.(*ast.Ident); ok && x.Name == "fmt" && sel.Sel.Name == "Sprintf" {
				return true
			}
		}
	case *ast.BinaryExpr:
		return v.Op == token.ADD && (isSentence(v.X) || isSentence(v.Y))
	}
	return false
}

// TestServerMessagesHaveKeys fails on text for an editor written as a
// literal: a flash, an error page, a field error, a refusal or a conflict.
func TestServerMessagesHaveKeys(t *testing.T) {
	for _, gf := range parseMessagePackages(t) {
		if !slices.ContainsFunc(messagePackages, func(dir string) bool { return filepath.Dir(gf.path) == filepath.Clean(dir) }) {
			continue
		}
		for _, decl := range gf.file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Body == nil {
				continue
			}
			if _, ok := stayEnglish[gf.pkg+"."+fn.Name.Name]; ok {
				continue
			}
			report := func(n ast.Node, what string) {
				t.Errorf("%s: %s in %s is literal English. Give it a key in i18n/messages.go and pass an i18n.Message (ADR 0036).",
					gf.fset.Position(n.Pos()), what, fn.Name.Name)
			}
			ast.Inspect(fn.Body, func(n ast.Node) bool {
				switch v := n.(type) {
				case *ast.CallExpr:
					if id, ok := v.Fun.(*ast.Ident); ok && id.Name == "invalid" && len(v.Args) > 1 && isSentence(v.Args[1]) {
						report(v, "invalid")
					}
					sel, ok := v.Fun.(*ast.SelectorExpr)
					if !ok {
						return true
					}
					var args []ast.Expr
					switch sel.Sel.Name {
					case "Flash", "Add", "Invalid", "Deny", "Conflict":
						args = v.Args[min(1, len(v.Args)):]
						if sel.Sel.Name == "Deny" || sel.Sel.Name == "Conflict" {
							args = v.Args
						}
					case "Abortf":
						if len(v.Args) > 2 {
							args = v.Args[2:]
						}
						if len(v.Args) > 1 && isSentence(v.Args[1]) {
							if lit, ok := v.Args[1].(*ast.BasicLit); !ok || lit.Value != `"%s"` {
								report(v, "an error page")
							}
						}
					}
					for _, a := range args {
						if isSentence(a) {
							report(v, sel.Sel.Name)
						}
					}
				case *ast.KeyValueExpr:
					if k, ok := v.Key.(*ast.Ident); ok && (k.Name == "Reason" || k.Name == "Message") && isSentence(v.Value) {
						report(v, k.Name)
					}
				}
				return true
			})
		}
	}
}

// TestMessageKeysExist fails on a key the English table lacks, and on a
// key nothing uses any more.
func TestMessageKeysExist(t *testing.T) {
	used := map[string]bool{}
	for _, gf := range parseMessagePackages(t) {
		ast.Inspect(gf.file, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok || len(call.Args) == 0 {
				return true
			}
			name := ""
			switch fun := call.Fun.(type) {
			case *ast.SelectorExpr:
				name = fun.Sel.Name
			case *ast.Ident:
				name = fun.Name
			}
			if name != "M" && name != "formKey" {
				return true
			}
			lit, ok := call.Args[0].(*ast.BasicLit)
			if !ok || lit.Kind != token.STRING {
				return true
			}
			key, _ := strconv.Unquote(lit.Value)
			if !strings.HasPrefix(key, "server.") {
				return true
			}
			used[key] = true
			if !i18n.Has(key) {
				t.Errorf("%s: %q is not in i18n/messages.go", gf.fset.Position(lit.Pos()), key)
			}
			return true
		})
		// Keys chosen at run time are still written out whole.
		ast.Inspect(gf.file, func(n ast.Node) bool {
			if lit, ok := n.(*ast.BasicLit); ok && lit.Kind == token.STRING {
				if key, err := strconv.Unquote(lit.Value); err == nil && i18n.Has(key) {
					used[key] = true
				}
			}
			return true
		})
	}
	for _, key := range i18n.Keys() {
		if !used[key] {
			t.Errorf("%s is in i18n/messages.go but nothing writes it: remove it", key)
		}
	}
}

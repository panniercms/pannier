// Package publicapi keeps the promise of ADR 0056: every name a site can
// use, with its signature, is written in testdata/api.txt, and a change to
// one fails here until the file is updated on purpose
// (go test ./internal/publicapi -update).
package publicapi

import (
	"fmt"
	"go/importer"
	"go/token"
	"go/types"
	"io"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"

	"github.com/panniercms/pannier/internal/golden"
)

const module = "github.com/panniercms/pannier"

// outside are packages a site can import that are no part of the promise:
// the built admin, which go:embed needs beside its files, the commands, and
// this repository's scripts and tests.
var outside = []string{"/admin", "/cmd/", "/scripts", "/tests"}

func TestThePublicNames(t *testing.T) {
	pkgs := public(t)
	var b strings.Builder
	b.WriteString("Every name a site can use (ADR 0056). Update: go test ./internal/publicapi -update\n")
	a := &api{lines: map[string]bool{}, done: map[*types.TypeName]bool{}}
	for _, p := range pkgs {
		for _, name := range p.Scope().Names() {
			if o := p.Scope().Lookup(name); o.Exported() {
				a.object(p, o)
			}
		}
	}
	for _, line := range slices.Sorted(keys(a.lines)) {
		b.WriteString(line + "\n")
	}
	golden.Assert(t, "api.txt", []byte(b.String()))
	if t.Failed() {
		// Say which: a name that goes or changes breaks sites.
		old, _ := os.ReadFile("testdata/api.txt")
		was := strings.Split(string(old), "\n")
		is := strings.Split(b.String(), "\n")
		for _, line := range was {
			if !slices.Contains(is, line) {
				t.Errorf("gone or changed: %s", line)
			}
		}
		for _, line := range is {
			if !slices.Contains(was, line) {
				t.Errorf("new: %s", line)
			}
		}
	}
}

// A public signature may name a type of a package under internal/ only
// when a public package names that type too: otherwise a site receives a
// value whose type it cannot write.
func TestPublicSignaturesNameNoPrivateType(t *testing.T) {
	pkgs := public(t)
	named := map[*types.TypeName]bool{}
	for _, p := range pkgs {
		for _, name := range p.Scope().Names() {
			if tn, ok := p.Scope().Lookup(name).(*types.TypeName); ok && tn.Exported() {
				if n, ok := types.Unalias(tn.Type()).(*types.Named); ok {
					named[n.Origin().Obj()] = true
				}
			}
		}
	}
	w := &walker{seen: map[types.Type]bool{}, visit: func(tn *types.TypeName, from string) {
		if strings.Contains(tn.Pkg().Path(), module+"/internal/") && tn.Exported() && !named[tn] {
			t.Errorf("%s refers to %s.%s, which no public package names", from, strings.TrimPrefix(tn.Pkg().Path(), module+"/"), tn.Name())
			named[tn] = true
		}
	}}
	for _, p := range pkgs {
		for _, name := range p.Scope().Names() {
			if o := p.Scope().Lookup(name); o.Exported() {
				w.walk(o.Type(), p.Name()+"."+name)
			}
		}
	}
}

// public returns the packages a site can import, with their types.
func public(t *testing.T) []*types.Package {
	t.Helper()
	cmd := exec.Command("go", "list", "-export", "-deps", "-f", "{{.ImportPath}}\t{{.Export}}", module+"/...")
	cmd.Stderr = os.Stderr
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("go list: %v", err)
	}
	exports := map[string]string{}
	var paths []string
	for line := range strings.Lines(string(out)) {
		path, file, _ := strings.Cut(strings.TrimSpace(line), "\t")
		exports[path] = file
		rel, ours := strings.CutPrefix(path, module)
		if !ours || strings.Contains(rel, "/internal") || file == "" || slices.ContainsFunc(outside, func(o string) bool { return strings.HasPrefix(rel, o) }) {
			continue
		}
		paths = append(paths, path)
	}
	imp := importer.ForCompiler(token.NewFileSet(), "gc", func(path string) (io.ReadCloser, error) { return os.Open(exports[path]) })
	var pkgs []*types.Package
	for _, path := range paths {
		p, err := imp.Import(path)
		if err != nil {
			t.Fatalf("read %s: %v", path, err)
		}
		pkgs = append(pkgs, p)
	}
	return pkgs
}

// api writes a line for each public name, and for each exported field and
// method of the types they name.
type api struct {
	lines map[string]bool
	done  map[*types.TypeName]bool
}

// qualify writes a package's types as a site does: a private package's by
// its name, which is the public one's too.
func qualify(p *types.Package) string { return p.Name() }

func (a *api) add(p *types.Package, format string, args ...any) {
	rel := strings.TrimPrefix(strings.TrimPrefix(p.Path(), module), "/")
	if rel == "" {
		rel = "pannier"
	}
	a.lines[rel+": "+fmt.Sprintf(format, args...)] = true
}

func (a *api) object(p *types.Package, o types.Object) {
	switch o := o.(type) {
	case *types.Const:
		a.add(p, "const %s %s = %s", o.Name(), types.TypeString(o.Type(), qualify), o.Val().ExactString())
	case *types.Var:
		a.add(p, "var %s %s", o.Name(), types.TypeString(o.Type(), qualify))
	case *types.Func:
		a.add(p, "func %s%s", o.Name(), strings.TrimPrefix(types.TypeString(o.Type(), qualify), "func"))
	case *types.TypeName:
		a.typeName(p, o)
	}
}

func (a *api) typeName(p *types.Package, o *types.TypeName) {
	named, ok := types.Unalias(o.Type()).(*types.Named)
	if !ok {
		a.add(p, "type %s = %s", o.Name(), types.TypeString(o.Type(), qualify))
		return
	}
	if o.IsAlias() && named.Obj().Pkg() != nil && !strings.Contains(named.Obj().Pkg().Path(), "/internal/") {
		a.add(p, "type %s = %s", o.Name(), types.TypeString(types.Unalias(o.Type()), qualify))
		return
	}
	switch u := named.Underlying().(type) {
	case *types.Struct:
		a.add(p, "type %s struct", o.Name())
		for f := range u.Fields() {
			if f.Exported() {
				a.add(p, "type %s struct, %s %s", o.Name(), f.Name(), types.TypeString(f.Type(), qualify))
			}
		}
	case *types.Interface:
		a.add(p, "type %s interface", o.Name())
		for m := range u.Methods() {
			a.add(p, "type %s interface, %s%s", o.Name(), m.Name(), strings.TrimPrefix(types.TypeString(m.Type(), qualify), "func"))
		}
	default:
		a.add(p, "type %s %s", o.Name(), types.TypeString(u, qualify))
	}
	for m := range named.Methods() {
		if m.Exported() {
			ptr := ""
			if r := m.Signature().Recv(); r != nil {
				if _, ok := r.Type().(*types.Pointer); ok {
					ptr = "*"
				}
			}
			a.add(p, "method (%s%s) %s%s", ptr, o.Name(), m.Name(), strings.TrimPrefix(types.TypeString(m.Type(), qualify), "func"))
		}
	}
}

// walker visits every type a public name leads to.
type walker struct {
	seen  map[types.Type]bool
	visit func(tn *types.TypeName, from string)
}

func (w *walker) walk(t types.Type, from string) {
	if t == nil || w.seen[t] {
		return
	}
	w.seen[t] = true
	switch t := t.(type) {
	case *types.Alias:
		w.walk(types.Unalias(t), from)
	case *types.Named:
		o := t.Origin().Obj()
		if o.Pkg() == nil || !strings.HasPrefix(o.Pkg().Path(), module) {
			return
		}
		w.visit(o, from)
		me := o.Pkg().Name() + "." + o.Name()
		for m := range t.Methods() {
			if m.Exported() {
				w.walk(m.Type(), me+"."+m.Name())
			}
		}
		w.walk(t.Underlying(), me)
		for a := range t.TypeArgs().Types() {
			w.walk(a, me)
		}
	case *types.Pointer:
		w.walk(t.Elem(), from)
	case *types.Slice:
		w.walk(t.Elem(), from)
	case *types.Array:
		w.walk(t.Elem(), from)
	case *types.Chan:
		w.walk(t.Elem(), from)
	case *types.Map:
		w.walk(t.Key(), from)
		w.walk(t.Elem(), from)
	case *types.Signature:
		w.walk(t.Params(), from)
		w.walk(t.Results(), from)
	case *types.Tuple:
		for v := range t.Variables() {
			w.walk(v.Type(), from)
		}
	case *types.Struct:
		for f := range t.Fields() {
			if f.Exported() {
				w.walk(f.Type(), from+"."+f.Name())
			}
		}
	case *types.Interface:
		for m := range t.Methods() {
			if m.Exported() {
				w.walk(m.Type(), from+"."+m.Name())
			}
		}
	}
}

func keys(m map[string]bool) func(yield func(string) bool) {
	return func(yield func(string) bool) {
		for k := range m {
			if !yield(k) {
				return
			}
		}
	}
}

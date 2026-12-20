// Command rootsplit measures github.com/panniercms/pannier's root package:
// what each file declares, which root files each file uses, and which root
// names every other package (subpackages, tests, app/, starters) uses.
//
// Usage: go run . <repo root>   (writes decls.tsv, edges.tsv, uses.tsv here)
package main

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"golang.org/x/tools/go/packages"
)

const root = "github.com/panniercms/pannier"

func main() {
	repo, _ := filepath.Abs(os.Args[1])
	mode := packages.NeedName | packages.NeedFiles | packages.NeedSyntax | packages.NeedTypes | packages.NeedTypesInfo | packages.NeedImports
	decls, _ := os.Create("decls.tsv")
	edges, _ := os.Create("edges.tsv")
	uses, _ := os.Create("uses.tsv")
	occ, _ := os.Create("occ.tsv")
	defer occ.Close()
	defer decls.Close()
	defer edges.Close()
	defer uses.Close()

	modules := []string{".", "app", "starters/journal", "starters/studio", "starters/fernhallow"}
	edgeSeen := map[string]bool{}
	useSeen := map[string]bool{}
	for _, m := range modules {
		dir := filepath.Join(repo, m)
		cfg := &packages.Config{Mode: mode, Dir: dir, Tests: true}
		pkgs, err := packages.Load(cfg, "./...")
		if err != nil {
			fmt.Fprintln(os.Stderr, m, err)
			os.Exit(1)
		}
		packages.PrintErrors(pkgs)
		for _, p := range pkgs {
			fset := p.Fset
			rel := func(pos token.Pos) string {
				f := fset.Position(pos).Filename
				r, _ := filepath.Rel(repo, f)
				return r
			}
			// Declarations: the plain root package only.
			if m == "." && p.PkgPath == root && p.ID == root {
				for _, f := range p.Syntax {
					fn := rel(f.Pos())
					for _, d := range f.Decls {
						switch d := d.(type) {
						case *ast.FuncDecl:
							name := d.Name.Name
							kind := "func"
							if d.Recv != nil {
								kind = "method"
								name = recvName(d.Recv.List[0].Type) + "." + name
							}
							fmt.Fprintf(decls, "%s\t%s\t%s\t%v\n", fn, kind, name, d.Name.IsExported() && (d.Recv == nil || ast.IsExported(recvName(d.Recv.List[0].Type))))
						case *ast.GenDecl:
							for _, s := range d.Specs {
								switch s := s.(type) {
								case *ast.TypeSpec:
									fmt.Fprintf(decls, "%s\ttype\t%s\t%v\n", fn, s.Name.Name, s.Name.IsExported())
								case *ast.ValueSpec:
									for _, n := range s.Names {
										fmt.Fprintf(decls, "%s\t%s\t%s\t%v\n", fn, d.Tok, n.Name, n.IsExported())
									}
								}
							}
						}
					}
				}
			}
			for id, obj := range p.TypesInfo.Uses {
				if obj == nil || obj.Pkg() == nil || obj.Pkg().Path() != root {
					continue
				}
				from := rel(id.Pos())
				to := rel(obj.Pos())
				if to == "" || strings.HasPrefix(to, "..") {
					continue
				}
				name := objName(obj)
				if p.PkgPath == root && filepath.Dir(from) == "." {
					if from == to {
						continue
					}
					k := from + "\t" + to + "\t" + name
					if !edgeSeen[k] {
						edgeSeen[k] = true
						fmt.Fprintln(edges, k)
					}
					continue
				}
				fmt.Fprintf(occ, "%s\t%s\t%s\t%d\n", from, name, to, fset.Position(id.Pos()).Offset)
				k := m + "\t" + p.PkgPath + "\t" + from + "\t" + name + "\t" + to
				if !useSeen[k] {
					useSeen[k] = true
					fmt.Fprintln(uses, k)
				}
			}
		}
	}
	_ = sort.Strings
}

func recvName(e ast.Expr) string {
	switch t := e.(type) {
	case *ast.StarExpr:
		return recvName(t.X)
	case *ast.Ident:
		return t.Name
	case *ast.IndexExpr:
		return recvName(t.X)
	case *ast.IndexListExpr:
		return recvName(t.X)
	}
	return "?"
}

func objName(obj types.Object) string {
	switch o := obj.(type) {
	case *types.Func:
		if sig, ok := o.Type().(*types.Signature); ok && sig.Recv() != nil {
			t := sig.Recv().Type()
			if p, ok := t.(*types.Pointer); ok {
				t = p.Elem()
			}
			if n, ok := t.(*types.Named); ok {
				return n.Obj().Name() + "." + o.Name()
			}
			return "?." + o.Name()
		}
	case *types.Var:
		if o.IsField() {
			return "field:" + o.Name()
		}
	}
	return obj.Name()
}

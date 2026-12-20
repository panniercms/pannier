// Command declrefs lists, for each exported declaration of the root package
// (a type counts with its methods), the root declarations in OTHER files
// that its body uses. A name whose bodies use none of the core's can move to
// a package the root imports; one that uses Pannier, Content or From cannot.
//
// Usage: go run . <repo root> > declrefs.tsv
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

func main() {
	mode := packages.NeedName | packages.NeedFiles | packages.NeedSyntax | packages.NeedTypes | packages.NeedTypesInfo
	pkgs, err := packages.Load(&packages.Config{Mode: mode, Dir: os.Args[1]}, ".")
	if err != nil {
		panic(err)
	}
	p := pkgs[0]
	rel := func(f string) string { r, _ := filepath.Rel(os.Args[1], f); return r }
	type decl struct {
		file, key string
		node      ast.Node
	}
	var decls []decl
	for _, f := range p.Syntax {
		file := rel(p.Fset.Position(f.Pos()).Filename)
		for _, d := range f.Decls {
			switch d := d.(type) {
			case *ast.FuncDecl:
				key := d.Name.Name
				if d.Recv != nil {
					t := d.Recv.List[0].Type
					if s, ok := t.(*ast.StarExpr); ok {
						t = s.X
					}
					if ix, ok := t.(*ast.IndexExpr); ok {
						t = ix.X
					}
					if ix, ok := t.(*ast.IndexListExpr); ok {
						t = ix.X
					}
					key = t.(*ast.Ident).Name + "." + d.Name.Name
				}
				decls = append(decls, decl{file, key, d})
			case *ast.GenDecl:
				for _, sp := range d.Specs {
					switch sp := sp.(type) {
					case *ast.TypeSpec:
						decls = append(decls, decl{file, sp.Name.Name, sp})
					case *ast.ValueSpec:
						key := sp.Names[0].Name
						decls = append(decls, decl{file, key, sp})
					}
				}
			}
		}
	}
	keyAt := func(pos token.Pos) int {
		for i, d := range decls {
			if d.node.Pos() <= pos && pos < d.node.End() {
				return i
			}
		}
		return -1
	}
	refs := make([][]int, len(decls))
	pkgsOf := make([][]string, len(decls))
	for i, d := range decls {
		seen := map[int]bool{}
		seenPkg := map[string]bool{}
		ast.Inspect(d.node, func(x ast.Node) bool {
			id, ok := x.(*ast.Ident)
			if !ok {
				return true
			}
			obj := p.TypesInfo.Uses[id]
			if obj != nil && obj.Pkg() != nil && obj.Pkg() != p.Types {
				if pk := obj.Pkg().Path(); strings.Contains(pk, ".") {
					if !seenPkg[pk] {
						seenPkg[pk] = true
						pkgsOf[i] = append(pkgsOf[i], pk)
					}
				}
				return true
			}
			if obj == nil || obj.Pkg() != p.Types {
				return true
			}
			j := keyAt(obj.Pos())
			if j >= 0 && j != i && !seen[j] {
				seen[j] = true
				refs[i] = append(refs[i], j)
			}
			return true
		})
		// A type's methods come with it.
		for j, e := range decls {
			if strings.HasPrefix(e.key, d.key+".") && !seen[j] {
				seen[j] = true
				refs[i] = append(refs[i], j)
			}
		}
	}
	// Print: decl index, file, key, refs as file:key.
	for i, d := range decls {
		var rs []string
		for _, j := range refs[i] {
			rs = append(rs, decls[j].file+":"+decls[j].key)
		}
		for _, pk := range pkgsOf[i] {
			rs = append(rs, "pkg="+strings.TrimPrefix(pk, "github.com/panniercms/pannier/"))
		}
		sort.Strings(rs)
		fmt.Printf("%s\t%s\t%s\n", d.file, d.key, strings.Join(rs, " "))
	}
	_ = types.Universe
}

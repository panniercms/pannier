// Command rootrefs lists, for each exported name of the root package, which
// other root types its type or signature mentions (directly or through the
// fields of the root's structs). A name that mentions none can live in a
// package the root imports; one that mentions Content or Pannier cannot.
//
// Usage: go run . <repo root>
package main

import (
	"fmt"
	"go/types"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"golang.org/x/tools/go/packages"
)

const root = "github.com/panniercms/pannier"

func main() {
	cfg := &packages.Config{Mode: packages.NeedTypes | packages.NeedName | packages.NeedFiles, Dir: os.Args[1]}
	pkgs, err := packages.Load(cfg, ".")
	if err != nil || len(pkgs) != 1 {
		panic(err)
	}
	scope := pkgs[0].Types.Scope()
	for _, n := range scope.Names() {
		o := scope.Lookup(n)
		if !o.Exported() {
			continue
		}
		seen := map[types.Type]bool{}
		refs := map[string]bool{}
		var walk func(t types.Type, top bool)
		walk = func(t types.Type, top bool) {
			if seen[t] {
				return
			}
			seen[t] = true
			switch t := t.(type) {
			case *types.Named:
				if pk := t.Obj().Pkg(); pk != nil && pk.Path() != root && strings.HasPrefix(pk.Path(), root+"/") {
					refs["pkg:"+strings.TrimPrefix(pk.Path(), root+"/")] = true
				}
				if t.Obj().Pkg() != nil && t.Obj().Pkg().Path() == root {
					if !top {
						refs[t.Obj().Name()] = true
					}
					// Exported fields only: what a caller sees.
					walk(t.Underlying(), false)
				}
				for i := 0; i < t.TypeArgs().Len(); i++ {
					walk(t.TypeArgs().At(i), false)
				}
			case *types.Alias:
				walk(types.Unalias(t), top)
			case *types.Pointer:
				walk(t.Elem(), false)
			case *types.Slice:
				walk(t.Elem(), false)
			case *types.Array:
				walk(t.Elem(), false)
			case *types.Map:
				walk(t.Key(), false)
				walk(t.Elem(), false)
			case *types.Chan:
				walk(t.Elem(), false)
			case *types.Signature:
				for i := 0; i < t.Params().Len(); i++ {
					walk(t.Params().At(i).Type(), false)
				}
				for i := 0; i < t.Results().Len(); i++ {
					walk(t.Results().At(i).Type(), false)
				}
			case *types.Struct:
				for i := 0; i < t.NumFields(); i++ {
					if t.Field(i).Exported() {
						walk(t.Field(i).Type(), false)
					}
				}
			case *types.Interface:
				for i := 0; i < t.NumExplicitMethods(); i++ {
					walk(t.ExplicitMethod(i).Type(), false)
				}
			}
		}
		walk(o.Type(), true)
		var rs []string
		for r := range refs {
			if r != n {
				rs = append(rs, r)
			}
		}
		sort.Strings(rs)
		file, _ := filepath.Rel(os.Args[1], pkgs[0].Fset.Position(o.Pos()).Filename)
		fmt.Printf("%s\t%s\t%s\n", file, n, strings.Join(rs, ","))
	}
}

# Measuring the root package

The programs behind [ADR 0054](../../docs/adr/0054-split-the-root-package.md), which splits
the root package into feature packages. Each step runs them again to show its names left
the root. They are a module of their own, so `golang.org/x/tools` is not a dependency of
Pannier's module.

Each program type-checks with `golang.org/x/tools/go/packages` and reads
`types.Info.Uses`, so a use counts only where the compiler resolves it to a root
declaration. Run them from this directory. They write their tables here (Git ignores
them):

```bash
export GOFLAGS=-mod=mod GOPROXY=off   # x/tools is already in the module cache
REPO=$(cd ../.. && pwd)

go build -o graph/rootsplit ./graph && (cd graph && ./rootsplit "$REPO")
# graph/decls.tsv  every root declaration: file, kind, name, exported
# graph/edges.tsv  root file -> root file, with the name used
# graph/uses.tsv   other packages (all five modules, tests too) -> root names
# graph/occ.tsv    the same, one line per use (call sites)

(cd graph && awk -f moved.awk moves.tsv decls.tsv | sort)
# where each name the ADR moves is declared now: deprecated_<group>.go once
# its step is done, "gone" once the aliases are removed
(cd graph && awk -f groupedges.awk groups.tsv edges.tsv | sort > groupedges.txt && python3 scc.py)
# the groups that depend on each other, with and without the core

go build -o refs/rootrefs ./refs && (cd refs && ./rootrefs "$REPO" > refs.tsv)
# the root types and packages each exported name's type mentions

go build -o declrefs/declrefs ./declrefs && (cd declrefs && ./declrefs "$REPO" > alldecls.tsv)
(cd declrefs && python3 closure.py ../graph/groups.tsv alldecls.tsv)  # names whose bodies reach the core
(cd declrefs && python3 pkgs.py ../graph/groups.tsv alldecls.tsv)     # packages the movable names need
```

`graph/groups.tsv` maps each root file to its group, and `graph/moves.tsv` lists the names
the ADR moves, by group. A new root file needs a line in `groups.tsv` (`groupedges.awk`
names the files it cannot place).

# The packages each feature group's movable names reach (through its own
# declarations), to check the target package's place in the import graph.
import sys
groups = dict(l.rstrip('\n').split('\t') for l in open(sys.argv[1]))
edges, files = {}, {}
for l in open(sys.argv[2]):
    f, k, r = (l.rstrip('\n').split('\t') + [''])[:3]
    edges[f + ':' + k] = r.split() if r else []
    files[f + ':' + k] = f
res = {}
for node, f in files.items():
    k = node.split(':', 1)[1]
    g = groups.get(f)
    if g in (None, 'core') or '.' in k or not k[0].isupper():
        continue
    seen, stack, pk, core = {node}, [node], {}, False
    while stack:
        n = stack.pop()
        for m in edges.get(n, []):
            if m.startswith('pkg='):
                pk.setdefault(m[4:], set()).add(k); continue
            if groups.get(files.get(m)) == 'core':
                core = True; continue
            if m not in seen:
                seen.add(m); stack.append(m)
    if core: continue
    for p, ks in pk.items():
        res.setdefault(g, {}).setdefault(p, set()).update(ks)
for g in sorted(res):
    mod = {p: ks for p, ks in res[g].items() if not p.startswith(('go.laravel', 'golang.org', 'github.com/', 'gopkg'))}
    ext = sorted(p for p in res[g] if p not in mod)
    print(g + ':')
    for p in sorted(mod):
        ks = sorted(mod[p]); print(f"    {p}: {' '.join(ks[:6])}{' …' if len(ks) > 6 else ''}")
    if ext: print('    (outside the module: ' + ' '.join(ext) + ')')

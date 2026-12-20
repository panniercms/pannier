# For each exported package-level name in a feature group, the core
# declarations it reaches through the declarations it uses, transitively.
# Usage: python3 closure.py groups.tsv alldecls.tsv
import sys
groups = dict(l.rstrip('\n').split('\t') for l in open(sys.argv[1]))
edges, files = {}, {}
for l in open(sys.argv[2]):
    f, k, r = (l.rstrip('\n').split('\t') + [''])[:3]
    edges[f + ':' + k] = r.split() if r else []
    files[f + ':' + k] = f
out = {}
for node, f in files.items():
    k = node.split(':', 1)[1]
    g = groups.get(f)
    if g in (None, 'core') or '.' in k or not k[0].isupper():
        continue
    seen, stack, core = {node}, [node], set()
    while stack:
        n = stack.pop()
        for m in edges.get(n, []):
            if groups.get(files.get(m)) == 'core':
                core.add(m.split(':', 1)[1])
                continue
            if m not in seen:
                seen.add(m); stack.append(m)
    out.setdefault(g, []).append((k, sorted(core)))
for g in sorted(out):
    free = [k for k, c in out[g] if not c]
    bound = [(k, c) for k, c in out[g] if c]
    print(f"{g}: {len(free)} free, {len(bound)} reach the core")
    for k, c in sorted(bound):
        print(f"    {k}: {' '.join(c[:8])}{' …' if len(c) > 8 else ''}")

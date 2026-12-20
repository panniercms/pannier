# Strongly connected components of the root's feature groups, from
# groupedges.txt ("a -> b<TAB>count<TAB>names"), with and without core.
import sys
E = {}
for l in open('groupedges.txt'):
    k, n, names = l.rstrip('\n').split('\t')
    a, b = k.split(' -> ')
    E.setdefault(a, {})[b] = (int(n), names.split())
def scc(nodes, edges):
    idx, low, st, on, out, i = {}, {}, [], set(), [], [0]
    def visit(v):
        idx[v] = low[v] = i[0]; i[0] += 1; st.append(v); on.add(v)
        for w in edges.get(v, {}):
            if w not in nodes: continue
            if w not in idx: visit(w); low[v] = min(low[v], low[w])
            elif w in on: low[v] = min(low[v], idx[w])
        if low[v] == idx[v]:
            c = []
            while True:
                w = st.pop(); on.discard(w); c.append(w)
                if w == v: break
            out.append(sorted(c))
    for v in sorted(nodes):
        if v not in idx: visit(v)
    return out
nodes = set(E) | {b for a in E for b in E[a]}
print('with core:', [c for c in scc(nodes, E) if len(c) > 1])
print('without core:', [c for c in scc(nodes - {'core'}, E) if len(c) > 1])
print('feature -> feature edges:')
for a in sorted(E):
    for b in sorted(E[a]):
        if 'core' not in (a, b):
            print(f'  {a} -> {b}: {" ".join(E[a][b][1])}')

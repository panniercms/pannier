# Where each name ADR 0054 moves out of the root is declared now.
# Usage: awk -f moved.awk moves.tsv decls.tsv
# Prints group, name and the root file that declares it; a name the root no
# longer declares at all prints "gone". Once a step is done, its names are
# declared only in deprecated_<group>.go, and after the release that removes
# the aliases they are gone.
BEGIN { FS = OFS = "\t" }
FNR == NR { k = split($2, n, " "); for (i = 1; i <= k; i++) group[n[i]] = $1; next }
$3 in group && $4 == "true" { where[$3] = where[$3] (where[$3] ? " " : "") $1 }
END {
	for (name in group) print group[name], name, (name in where ? where[name] : "gone")
}

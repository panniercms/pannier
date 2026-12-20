# Group-to-group edges from edges.tsv (non-test files only), with the names.
BEGIN{FS=OFS="\t"}
FNR==NR{g[$1]=$2; next}
$1 ~ /_test\.go$/ {next}
{a=g[$1]; b=g[$2]; if(a==""||b=="") {print "UNMAPPED",$1,$2 > "/dev/stderr"; next}
 if(a!=b){k=a" -> "b; n[k]++; if(index(names[k]," "$3" ")==0) names[k]=names[k]" "$3" "}}
END{for(k in n) print k, n[k], names[k]}

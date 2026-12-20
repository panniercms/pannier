# Which root names (by group) each user uses. Input: groups.tsv uses.tsv
BEGIN{FS=OFS="\t"}
FNR==NR{g[$1]=$2; next}
{grp=g[$5]; if(grp=="") grp="?"$5
 # user bucket
 u=$3
 if(u ~ /^starters\//){split(u,p,"/"); b=p[1]"/"p[2]}
 else if(u ~ /^app\//) b="app"
 else if(u ~ /^tests\//) b="tests"
 else if(u ~ /^internal\//){split(u,p,"/"); b="internal/"p[2]}
 else if(u ~ /^[a-z]+\//){split(u,p,"/"); b=p[1]}
 else b="root-tests"
 if(u ~ /_test\.go$/ && b!="tests" && b!="root-tests") b=b"(test)"
 k=grp OFS b; if(!seen[k OFS $4]++){n[k]++; names[k]=names[k]" "$4}
 if(!site[k OFS u]++) files[k]++
}
END{for(k in n) print k, n[k], files[k], names[k]}

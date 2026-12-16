#!/bin/sh
# Runs one part of a Go package's tests, so CI can spread a slow package over
# several jobs:
#
#   scripts/go-test-part.sh 2 3 ./tests -race -count=1 -timeout 30m
#
# runs the second of three parts of ./tests with those go test flags.
#
#   scripts/go-test-part.sh --check 3 ./tests
#
# only checks that the three parts together take every test exactly once.
#
# The parts come from `go test -list`, sorted, dealt round-robin: every Test,
# Fuzz (its seed corpus) and Example function lands in exactly one part, and
# a new test needs no change here. Each run checks the whole split before it
# runs its part. Benchmarks are left out, as go test leaves them out without
# -bench.
set -eu

usage() {
	echo "usage: scripts/go-test-part.sh <part> <parts> <package> [go test flags...]" >&2
	echo "       scripts/go-test-part.sh --check <parts> <package> [go test flags...]" >&2
	exit 2
}

check_only=
if [ "${1:-}" = --check ]; then
	check_only=1
	shift
	[ $# -ge 2 ] || usage
	part=1 parts=$1 pkg=$2
	shift 2
else
	[ $# -ge 3 ] || usage
	part=$1 parts=$2 pkg=$3
	shift 3
fi
case $parts in '' | *[!0-9]*) usage ;; esac
case $part in '' | *[!0-9]*) usage ;; esac
[ "$parts" -ge 1 ] && [ "$part" -ge 1 ] && [ "$part" -le "$parts" ] || usage

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT INT TERM

# The same flags as the run, so the test binary built here is the one the
# run uses (go test caches the build).
go test "$@" -list '.*' "$pkg" >"$work/out"
grep -E '^(Test|Fuzz|Example)[A-Za-z0-9_]*$' "$work/out" | LC_ALL=C sort >"$work/all" || true
if [ ! -s "$work/all" ]; then
	echo "go-test-part: $pkg has no tests" >&2
	exit 1
fi

# regexp N prints the anchored -run expression of part N.
regexp() {
	awk -v n="$1" -v parts="$parts" '
		(NR - 1) % parts == n - 1 { names = names (names == "" ? "" : "|") $0 }
		END { print (names == "" ? "^$" : "^(" names ")$") }
	' "$work/all"
}

# Every name must match exactly one part's expression.
: >"$work/matched"
i=1
while [ "$i" -le "$parts" ]; do
	grep -E "$(regexp "$i")" "$work/all" >>"$work/matched" || true
	i=$((i + 1))
done
LC_ALL=C sort "$work/matched" >"$work/matched.sorted"
if ! cmp -s "$work/all" "$work/matched.sorted"; then
	echo "go-test-part: the $parts parts of $pkg do not take every test exactly once:" >&2
	diff "$work/all" "$work/matched.sorted" >&2 || true
	exit 1
fi
total=$(wc -l <"$work/all" | tr -d ' ')

if [ -n "$check_only" ]; then
	i=1
	while [ "$i" -le "$parts" ]; do
		echo "part $i/$parts: $(grep -cE "$(regexp "$i")" "$work/all") tests"
		i=$((i + 1))
	done
	echo "$total tests in $pkg, each in exactly one of $parts parts"
	exit 0
fi

run=$(regexp "$part")
echo "go-test-part: part $part/$parts of $pkg, $(grep -cE "$run" "$work/all") of $total tests"
exec go test "$@" -run "$run" "$pkg"

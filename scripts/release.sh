#!/bin/sh
# Tags a Pannier release (ADR 0017, with its note on starter tags, and ADR 0037):
#
#   scripts/release.sh --prepare v0.4.0   # 1. CHANGELOG: Unreleased becomes 0.4.0
#   scripts/release.sh v0.4.0             # 2. on main, after that is merged: tag it
#   scripts/release.sh v0.4.1             #    or a patch release, on release/0.4
#   scripts/release.sh --dry-run v0.4.0   #    say what step 2 would do, change nothing
#
# Step 2 makes annotated tags on HEAD: vX.Y.Z for Pannier, and
# starters/<name>/vX.Y.Z for every module under starters/, so the Go module
# proxy serves github.com/panniercms/pannier/starters/<name>@vX.Y.Z and
# pannier-new can fetch the starter that matches its own version. Starters
# have no versions of their own.
#
# A patch release (vX.Y.Z, Z above 0) may instead be tagged on a branch
# named release/X.Y, made from the vX.Y.0 tag to take fixes alone; X.Y must
# be the version's.
#
# It refuses a version that is not semver, a tag that exists, a tree with
# changes, a branch other than main or the version's release/X.Y, a branch
# that differs from its origin/ branch as last fetched, and a CHANGELOG
# without the release's section. It never commits and never pushes: it
# prints the git push command to run.
#
# Pannier writes its version nowhere in the code: Go reads it from the tag
# (the build information of `go run …@vX.Y.Z`), so the tag and CHANGELOG.md
# are the only places it is recorded.
#
# --run-checks runs `make check` (what CI runs, on SQLite) before tagging.
# Without it the script reminds you that CI must have passed on the commit.
# --sign makes signed tags (git tag -s) instead of annotated ones.
set -eu

usage() {
	echo "usage: scripts/release.sh [--prepare | --dry-run] [--run-checks] [--sign] vX.Y.Z" >&2
	exit 2
}
fail() {
	echo "release: $*" >&2
	exit 1
}

mode=tag
checks=
sign=-a
version=
for arg in "$@"; do
	case $arg in
	--prepare) mode=prepare ;;
	--dry-run | -n) mode=dry-run ;;
	--run-checks) checks=1 ;;
	--sign) sign=-s ;;
	-h | --help) usage ;;
	-*) echo "release: unknown flag $arg" >&2; usage ;;
	*)
		[ -z "$version" ] || usage
		version=$arg
		;;
	esac
done
[ -n "$version" ] || usage

# Semantic versioning as Go module tags take it: v, three numbers without
# leading zeros, an optional pre-release; no build metadata.
num='(0|[1-9][0-9]*)'
if ! printf '%s\n' "$version" | grep -Eq "^v$num\.$num\.$num(-[0-9A-Za-z.-]+)?\$"; then
	fail "$version is not a semantic version such as v0.4.0 or v0.5.0-rc.1"
fi
bare=${version#v}

root=$(cd "$(dirname "$0")/.." && pwd)
cd "$root"
[ -f CHANGELOG.md ] || fail "no CHANGELOG.md in $root"

# The release's section, Keep a Changelog style: "## [0.4.0] - 2026-12-10".
has_section() {
	grep -Eq "^## \[$(printf '%s' "$bare" | sed 's/\./\\./g')\]" CHANGELOG.md
}

tag_exists() {
	git rev-parse -q --verify "refs/tags/$1" >/dev/null
}

if [ "$mode" = prepare ]; then
	# Step 1: rename Unreleased to the release, with today's date, and open
	# a new Unreleased above it. The maintainer reviews and commits it.
	tag_exists "$version" && fail "the tag $version exists already"
	has_section && fail "CHANGELOG.md already has a section for $bare"
	grep -q '^## Unreleased$' CHANGELOG.md || fail "CHANGELOG.md has no '## Unreleased' section"
	previous=$(git tag --list 'v*' --sort=-v:refname | head -n 1)
	starters_line=
	if [ -n "$previous" ]; then
		starters_line="Starters: what changed in them since $previous is \`git diff $previous $version -- starters/\`."
	fi
	tmp=$(mktemp)
	awk -v heading="## [$bare] - $(date +%F)" -v starters="$starters_line" '
		!done && $0 == "## Unreleased" {
			print "## Unreleased"
			print ""
			print heading
			if (starters != "") { print ""; print starters }
			done = 1
			next
		}
		{ print }
	' CHANGELOG.md >"$tmp"
	cat "$tmp" >CHANGELOG.md
	rm -f "$tmp"
	echo "CHANGELOG.md: Unreleased is now $bare. Review it, commit it (git commit -s) and merge it into main"
	echo "(or into release/X.Y for a patch release made there),"
	echo "then run: scripts/release.sh $version"
	exit 0
fi

# Step 2: the checks, then the tags.
[ -z "$(git status --porcelain)" ] || fail "the working tree has changes; commit or remove them first:
$(git status --short)"
branch=$(git symbolic-ref --quiet --short HEAD || true)
case $branch in
main) ;;
release/*)
	# release/X.Y takes patch releases of X.Y only.
	numbers=${bare%%-*}
	[ "$branch" = "release/${numbers%.*}" ] || fail "$branch takes patch releases of its own version only, not $version"
	[ "${numbers##*.}" != 0 ] || fail "$version is not a patch release; X.Y.0 is tagged on main"
	;;
*) fail "releases are tagged on main, or a patch release on release/X.Y, and this is ${branch:-a detached HEAD}" ;;
esac
head=$(git rev-parse HEAD)
if upstream=$(git rev-parse -q --verify "refs/remotes/origin/$branch"); then
	[ "$upstream" = "$head" ] || fail "$branch is not origin/$branch as last fetched; run git pull (or push $branch first)"
fi
has_section || fail "CHANGELOG.md has no section for $bare; run scripts/release.sh --prepare $version, then commit and merge it"

# Every starter module, with the path its tag must match.
tags=$version
for mod in starters/*/go.mod; do
	[ -f "$mod" ] || continue
	name=$(basename "$(dirname "$mod")")
	path=$(sed -n 's/^module[[:space:]]*//p' "$mod" | tr -d '"[:space:]')
	[ "$path" = "github.com/panniercms/pannier/starters/$name" ] ||
		fail "$mod declares module $path; a starter's must be github.com/panniercms/pannier/starters/$name for its tag to be served"
	tags="$tags starters/$name/$version"
done
for tag in $tags; do
	tag_exists "$tag" && fail "the tag $tag exists already"
done

short=$(git rev-parse --short HEAD)
if [ -n "$checks" ]; then
	if [ "$mode" = dry-run ]; then
		echo "Would run: make check"
	else
		echo "==> make check"
		make check
		[ -z "$(git status --porcelain)" ] || fail "make check changed files; see git status"
	fi
else
	echo "CI must have passed on $short (https://github.com/panniercms/pannier/commit/$head/checks)."
	echo "To run the same checks here first, add --run-checks (make check)."
fi

for tag in $tags; do
	case $tag in
	starters/*) message="Pannier $version: the $(echo "$tag" | cut -d/ -f2) starter" ;;
	*) message="Pannier $version" ;;
	esac
	if [ "$mode" = dry-run ]; then
		echo "Would run: git tag $sign $tag -m \"$message\" $short"
	else
		git tag "$sign" "$tag" -m "$message" "$head"
		echo "Tagged $tag on $short."
	fi
done

echo
if [ "$mode" = dry-run ]; then
	echo "Dry run: no tags were made. Then you would push them with:"
else
	echo "Nothing was pushed. When you are sure, push the tags with:"
fi
echo
echo "    git push origin $tags"
echo
echo "Then: GOPROXY=https://proxy.golang.org go list -m github.com/panniercms/pannier@$version asks the proxy to fetch it,"
echo "and go run github.com/panniercms/pannier/cmd/pannier-new@$version mysite checks the starter installs."

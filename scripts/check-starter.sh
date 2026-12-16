#!/bin/sh
# Installs a starter from this checkout with pannier-new, as a user gets it,
# then checks the copy as CI does (ADR 0037, section 8):
#
#   scripts/check-starter.sh journal
#
# STARTER_PORT picks the port it serves on (8239 by default).
#
# It builds, vets and tests the site (its tests crawl every page in each
# language), checks the generated Go types, migrates, seeds twice (the
# second run must write nothing), seeds again with --fresh (the same
# records come back), then starts the server and asks it for a few pages.
#
# The site's tests run on SQLite, then, when PANNIER_TEST_DATABASE_URL names
# a PostgreSQL database, again on it. The site is installed, built and vetted
# once, and the migrate, seed and serve steps use SQLite either way. In CI
# (CI=true) the PostgreSQL URL is required, so a missing one fails rather
# than skipping half the tests.
set -eu

name=${1:?usage: scripts/check-starter.sh <starter>}
postgres=${PANNIER_TEST_DATABASE_URL:-}
if [ -z "$postgres" ] && [ "${CI:-}" = true ]; then
	echo "PANNIER_TEST_DATABASE_URL is not set: CI tests each starter on PostgreSQL too." >&2
	exit 1
fi
root=$(cd "$(dirname "$0")/.." && pwd)
work=$(mktemp -d)
server=
cleanup() {
	[ -n "$server" ] && kill "$server" 2>/dev/null || true
	rm -rf "$work"
}
trap cleanup EXIT INT TERM

site="$work/site"
echo "==> Installing $name from this checkout"
(cd "$root" && go run ./cmd/pannier-new --from "starters/$name" --module example.com/site "$site")
cd "$site"

echo "==> Vet, generated types"
go vet ./...
go run . pannier:generate --go content/types_gen.go --check

echo "==> Test on SQLite"
PANNIER_TEST_DATABASE_URL='' go test -count=1 ./...
if [ -n "$postgres" ]; then
	# The tests share one PostgreSQL database, so packages run one at a time.
	echo "==> Test on PostgreSQL"
	PANNIER_TEST_DATABASE_URL=$postgres go test -p 1 -count=1 ./...
else
	echo "==> PostgreSQL skipped: set PANNIER_TEST_DATABASE_URL to test on it too"
fi

echo "==> Migrate and seed"
export APP_ENV=local DATABASE_URL="sqlite:$work/site.sqlite"
go build -o "$work/site-bin" .
"$work/site-bin" migrate
"$work/site-bin" pannier:migrate -n
"$work/site-bin" pannier:seed "$name" 2>"$work/seed1.txt"
cat "$work/seed1.txt"

echo "==> Seed again: nothing may change"
"$work/site-bin" pannier:seed "$name" 2>"$work/seed2.txt"
cat "$work/seed2.txt"
if grep -Eq 'created:|updated:|removed:' "$work/seed2.txt"; then
	echo "The second seed wrote records; seeding must be idempotent." >&2
	exit 1
fi

echo "==> Seed with --fresh: the same records come back"
"$work/site-bin" pannier:seed "$name" --fresh --force 2>"$work/seed3.txt"
cat "$work/seed3.txt"
first=$(grep -o 'created: [^;.]*' "$work/seed1.txt")
fresh=$(grep -o 'created: [^;.]*' "$work/seed3.txt")
if [ "$first" != "$fresh" ]; then
	echo "--fresh made other records: '$fresh', not '$first'." >&2
	exit 1
fi

echo "==> Serve"
port=${STARTER_PORT:-8239}
APP_URL="http://127.0.0.1:$port" SERVER_PORT=$port "$work/site-bin" >"$work/server.log" 2>&1 &
server=$!
for i in $(seq 1 30); do
	curl -sfo /dev/null "http://127.0.0.1:$port/up" && break
	[ "$i" = 30 ] && { cat "$work/server.log"; exit 1; }
	sleep 1
done
# Pages every starter has, then each starter's own.
paths="/ /sitemap.xml /robots.txt /admin/login"
case $name in
journal) paths="$paths /articles /feed.xml" ;;
studio) paths="$paths /services /services/websites /about /contact" ;;
fernhallow) paths="$paths /rooms /rooms/orchard /breakfast /book" ;;
esac
for path in $paths; do
	status=$(curl -s -o /dev/null -w '%{http_code}' "http://127.0.0.1:$port$path")
	echo "$status $path"
	[ "$status" = 200 ] || { cat "$work/server.log"; exit 1; }
done
status=$(curl -s -o /dev/null -w '%{http_code}' "http://127.0.0.1:$port/no-such-page")
echo "$status /no-such-page"
[ "$status" = 404 ]
echo "==> $name is fine"

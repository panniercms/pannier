#!/bin/sh
# Checks the Journal starter's themes in a browser (docs/starters.md):
# builds the Journal, gives it a fresh SQLite database with the demo
# content in a temporary directory, serves it, then runs
# scripts/journal-themes.mjs, which runs axe (WCAG 2.2 AA) on every page of
# every theme at 390 and 1440 px in the light and dark schemes, and weighs
# each page at 390 px and device pixel ratios 1, 2 and 3 against the 300 KB
# budget of ADR 0037. Signed in as an editor, it checks the edit bar (ADR
# 0032) on the record pages of every theme too.
#
#   scripts/journal-themes.sh [--themes bureau] [--shots /tmp/shots] [--skip-axe] [--skip-weights]
#
# It needs admin/node_modules (cd admin && npm ci) and Playwright's
# Chromium (npx playwright install chromium). JOURNAL_REPORT=<file> writes
# the counts and weights as JSON.
set -eu

root=$(cd "$(dirname "$0")/.." && pwd)
work=$(mktemp -d)
server=
cleanup() {
	[ -n "$server" ] && kill "$server" 2>/dev/null || true
	rm -rf "$work"
}
trap cleanup EXIT INT TERM

journal="$root/starters/journal"
echo "==> Building the Journal"
(cd "$journal" && go build -o "$work/journal" .)
# The server reads public/ and the demo content from its directory.
mkdir -p "$work/storage/app" "$work/storage/logs" "$work/storage/framework"
ln -s "$journal/public" "$work/public"
ln -s "$journal/seed" "$work/seed"
cd "$work"
port=${JOURNAL_PORT:-8237}
export APP_ENV=local APP_DEBUG=false DATABASE_URL="sqlite:$work/journal.sqlite" \
	APP_URL="http://127.0.0.1:$port" SERVER_PORT=$port OTEL_SDK_DISABLED=true
./journal key:generate --show >"$work/key"
APP_KEY=$(cat "$work/key")
export APP_KEY
echo "==> Migrating and seeding"
./journal migrate >/dev/null 2>&1
./journal pannier:migrate -n >/dev/null 2>&1
./journal pannier:seed journal >/dev/null 2>&1
# An editor, so the check sees the edit bar (ADR 0032) on each theme.
JOURNAL_EDITOR=editor@example.com JOURNAL_EDITOR_PASSWORD=journal-themes-check-password
export JOURNAL_EDITOR JOURNAL_EDITOR_PASSWORD
./journal pannier:user "$JOURNAL_EDITOR" --name Editor --role editor --password "$JOURNAL_EDITOR_PASSWORD" >/dev/null 2>&1
echo "==> Serving on 127.0.0.1:$port"
./journal serve --host 127.0.0.1 --port "$port" >"$work/server.log" 2>&1 &
server=$!
for i in $(seq 1 30); do
	curl -sfo /dev/null "http://127.0.0.1:$port/up" && break
	[ "$i" = 30 ] && { cat "$work/server.log"; exit 1; }
	sleep 1
done
JOURNAL_URL="http://127.0.0.1:$port" node "$root/scripts/journal-themes.mjs" "$@"

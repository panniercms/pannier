#!/bin/sh
# Checks the Studio starter's themes in a browser (docs/starters.md):
# builds Studio, gives it a fresh SQLite database with the demo content in
# a temporary directory, serves it, then runs scripts/studio-themes.mjs,
# which runs axe (WCAG 2.2 AA) on every page of every theme at 390 and 1440
# px in the light and dark schemes, and weighs each page at 390 px and
# device pixel ratios 1, 2 and 3 against the 300 KB budget of ADR 0037.
# Signed in as an editor, it runs axe on the record pages with the edit
# bar (ADR 0032) too.
#
#   scripts/studio-themes.sh [--themes warm] [--shots /tmp/shots] [--skip-axe] [--skip-weights] [--skip-bar]
#
# It needs admin/node_modules (cd admin && npm ci) and Playwright's
# Chromium (npx playwright install chromium). STUDIO_PORT picks the port
# (8241 by default); STUDIO_REPORT=<file> writes the counts and weights as
# JSON.
set -eu

root=$(cd "$(dirname "$0")/.." && pwd)
work=$(mktemp -d)
server=
cleanup() {
	[ -n "$server" ] && kill "$server" 2>/dev/null || true
	rm -rf "$work"
}
trap cleanup EXIT INT TERM

studio="$root/starters/studio"
echo "==> Building Studio"
(cd "$studio" && go build -o "$work/studio" .)
# The server reads public/ from its directory.
mkdir -p "$work/storage/app" "$work/storage/logs" "$work/storage/framework"
ln -s "$studio/public" "$work/public"
cd "$work"
port=${STUDIO_PORT:-8241}
export APP_ENV=local APP_DEBUG=false DATABASE_URL="sqlite:$work/studio.sqlite" \
	APP_URL="http://127.0.0.1:$port" SERVER_PORT=$port OTEL_SDK_DISABLED=true
./studio key:generate --show >"$work/key"
APP_KEY=$(cat "$work/key")
export APP_KEY
echo "==> Migrating and seeding"
./studio migrate >/dev/null 2>&1
./studio pannier:migrate -n >/dev/null 2>&1
./studio pannier:seed studio >/dev/null 2>&1
# An editor, so the check sees the edit bar (ADR 0032) on each theme.
STUDIO_EDITOR=editor@example.com STUDIO_EDITOR_PASSWORD=studio-themes-check-password
export STUDIO_EDITOR STUDIO_EDITOR_PASSWORD
./studio pannier:user "$STUDIO_EDITOR" --name Editor --role editor --password "$STUDIO_EDITOR_PASSWORD" >/dev/null 2>&1
echo "==> Serving on 127.0.0.1:$port"
./studio serve --host 127.0.0.1 --port "$port" >"$work/server.log" 2>&1 &
server=$!
for i in $(seq 1 30); do
	curl -sfo /dev/null "http://127.0.0.1:$port/up" && break
	[ "$i" = 30 ] && { cat "$work/server.log"; exit 1; }
	sleep 1
done
STUDIO_URL="http://127.0.0.1:$port" node "$root/scripts/studio-themes.mjs" "$@"

#!/bin/sh
# Checks the Fernhallow House starter in a browser (docs/starters.md):
# builds it, gives it a fresh SQLite database with the demo content in a
# temporary directory, serves it, then runs scripts/fernhallow-check.mjs,
# which runs axe (WCAG 2.2 AA) on every page and every booking step at 390
# and 1440 px (the payment's states and the pretend provider's page too,
# with a queue worker and the scheduler running), and weighs each page at 390 px and device pixel ratios 1, 2
# and 3 against the 300 KB budget of ADR 0037.
#
#   scripts/fernhallow-check.sh [--shots <dir>] [--skip-axe] [--skip-weights]
#
# With --shots it also saves screenshots of the pages and steps at 390 and
# 1440 px, and of the admin's bookings table and a booking at 1440 px,
# signed in as an administrator it makes.
#
# It needs admin/node_modules (cd admin && npm ci) and Playwright's
# Chromium (npx playwright install chromium). FERNHALLOW_PORT picks the port
# (8243 by default); FERNHALLOW_REPORT=<file> writes the counts and weights
# as JSON.
set -eu

root=$(cd "$(dirname "$0")/.." && pwd)
work=$(mktemp -d)
server=
worker=
scheduler=
cleanup() {
	[ -n "$server" ] && kill "$server" 2>/dev/null || true
	[ -n "$worker" ] && kill "$worker" 2>/dev/null || true
	[ -n "$scheduler" ] && kill "$scheduler" 2>/dev/null || true
	rm -rf "$work"
}
trap cleanup EXIT INT TERM

site="$root/starters/fernhallow"
echo "==> Building Fernhallow House"
(cd "$site" && go build -o "$work/fernhallow" .)
# The server reads public/ from its directory.
mkdir -p "$work/storage/app" "$work/storage/logs" "$work/storage/framework"
ln -s "$site/public" "$work/public"
cd "$work"
port=${FERNHALLOW_PORT:-8243}
# A worker and the scheduler run beside the server, as with make dev: they
# confirm a paid booking. Holds last two minutes, so the check sees one run
# out without waiting half an hour.
export APP_ENV=local APP_DEBUG=false DATABASE_URL="sqlite:$work/fernhallow.sqlite" \
	APP_URL="http://127.0.0.1:$port" SERVER_PORT=$port OTEL_SDK_DISABLED=true \
	QUEUE_CONNECTION=database CACHE_STORE=database BOOKING_HOLD_MINUTES=2
./fernhallow key:generate --show >"$work/key"
APP_KEY=$(cat "$work/key")
export APP_KEY
echo "==> Migrating and seeding"
./fernhallow migrate >/dev/null 2>&1
./fernhallow pannier:migrate -n >/dev/null 2>&1
./fernhallow pannier:seed fernhallow >/dev/null 2>&1
# An administrator, for the screenshots of the admin.
FERNHALLOW_ADMIN=owner@example.com FERNHALLOW_ADMIN_PASSWORD=fernhallow-check-password
export FERNHALLOW_ADMIN FERNHALLOW_ADMIN_PASSWORD
./fernhallow pannier:user "$FERNHALLOW_ADMIN" --name "Owner" --role admin --password "$FERNHALLOW_ADMIN_PASSWORD" >/dev/null 2>&1
echo "==> Serving on 127.0.0.1:$port"
./fernhallow serve --host 127.0.0.1 --port "$port" >"$work/server.log" 2>&1 &
server=$!
./fernhallow queue:work >"$work/worker.log" 2>&1 &
worker=$!
./fernhallow schedule:work >"$work/scheduler.log" 2>&1 &
scheduler=$!
for i in $(seq 1 30); do
	curl -sfo /dev/null "http://127.0.0.1:$port/up" && break
	[ "$i" = 30 ] && { cat "$work/server.log"; exit 1; }
	sleep 1
done
FERNHALLOW_URL="http://127.0.0.1:$port" FERNHALLOW_WORKER_PID=$worker node "$root/scripts/fernhallow-check.mjs" "$@"

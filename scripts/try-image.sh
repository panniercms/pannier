#!/bin/sh
# Builds the image for trying Pannier (docker/try, ADR 0057) as pannier:try,
# and tries it: the pages, signing in with the password it prints, stopping,
# and a second start.
#
#   scripts/try-image.sh           # from this checkout
#   scripts/try-image.sh v0.7.0    # from a release, as pannier-new gives it
#
# IMAGE_PORT picks the port here (8239 by default). It leaves only the image.
set -eu

version=${1:-}
port=${IMAGE_PORT:-8239}
root=$(cd "$(dirname "$0")/.." && pwd)
work=$(mktemp -d)
box=pannier-try-$$
url=http://localhost:$port
cleanup() {
	docker rm -f "$box" >/dev/null 2>&1 || true
	docker volume rm "$box" >/dev/null 2>&1 || true
	docker image rm "$box" >/dev/null 2>&1 || true
	rm -rf "$work"
}
trap cleanup EXIT
trap 'exit 1' INT TERM
fail() {
	echo "FAILED: $1" >&2
	docker logs "$box" 2>&1 | tail -30 >&2 || true
	exit 1
}
start() {
	docker run -d --name "$box" -p "$port:8000" -v "$box:/data" -e APP_URL="$url" pannier:try >/dev/null
	for _ in $(seq 1 150); do
		docker logs "$box" 2>&1 | grep -q 'To make a site of your own' && return
		sleep 0.2
	done
	fail "it does not say that it is running"
}
page() {
	status=$(curl -s -o /dev/null -w '%{http_code}' "$url$1")
	echo "$status $1"
	[ "$status" = 200 ] || fail "$1 answered $status"
}

echo "==> Build the Studio starter's image${version:+, $version}"
if [ -n "$version" ]; then
	(cd "$work" && go run "github.com/panniercms/pannier/cmd/pannier-new@$version" --starter studio --module example.com/site site >/dev/null)
	cp "$work/site/Dockerfile" "$work/Dockerfile"
else
	(cd "$root" && go run ./cmd/pannier-new --from starters/studio --module example.com/site "$work/site" >/dev/null)
	# This checkout's Pannier is on no module proxy: it goes along in vendor/.
	(cd "$work/site" && go mod vendor)
	sed '/^RUN go mod download/d' "$work/site/Dockerfile" >"$work/Dockerfile"
fi
docker build -q -f "$work/Dockerfile" -t "$box" "$work/site"
docker build -q --build-arg SITE="$box" -t pannier:try "$root/docker/try"

echo "==> First start: the demo content, and the password in the log signs in"
start
page /
page /services/websites
page /admin/login
login() {
	jar=$work/cookies
	rm -f "$jar"
	curl -s -o /dev/null -c "$jar" "$url/admin/login"
	xsrf=$(awk '$6 == "XSRF-TOKEN" { print $7 }' "$jar" | sed 's/%3D/=/g; s/%2B/+/g; s,%2F,/,g')
	curl -s -o /dev/null -b "$jar" -c "$jar" -H "X-XSRF-TOKEN: $xsrf" -H "Referer: $url/admin/login" \
		--data-urlencode "email=admin@example.com" --data-urlencode "password=$1" "$url/admin/login"
	curl -s -o /dev/null -w '%{http_code}' -b "$jar" "$url/admin/collections/pages"
}
password=$(docker logs "$box" 2>&1 | sed -n 's/^ *Password: //p')
[ "$(login "$password")" = 200 ] || fail "the password in the log does not sign in"
[ "$(login "not-$password")" != 200 ] || fail "any password signs in"

echo "==> It stops when asked, and a second start keeps what was there"
docker stop -t 30 "$box" >/dev/null
[ "$(docker inspect -f '{{.State.ExitCode}}' "$box")" = 0 ] || fail "it did not stop cleanly"
docker rm "$box" >/dev/null
start
[ "$(login "$password")" = 200 ] || fail "the password changed"
docker exec "$box" site pannier:seed --dry-run >"$work/seed.txt" 2>&1 || true
grep -Eq 'nothing was written\. unchanged:[^;]*$' "$work/seed.txt" || { cat "$work/seed.txt"; fail "the demo content is not as it was"; }
echo "==> pannier:try is fine"

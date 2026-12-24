#!/bin/sh
# Builds a starter's container image from this checkout, as its Dockerfile
# does for a user, and does to the container what a host does:
#
#   scripts/check-image.sh journal
#
# It starts it on a port the host picks with a volume owned by root, brings in
# a backup with the demo content, stops it, takes a field out, kills one of its
# processes, and puts it behind a proxy. IMAGE_PORT picks the port here (8238
# by default). It takes about a minute, and removes its containers, volume and image.
set -eu

name=${1:?usage: scripts/check-image.sh <starter>}
port=${IMAGE_PORT:-8238}
root=$(cd "$(dirname "$0")/.." && pwd)
work=$(mktemp -d)
box=pannier-check-$name-$$
url=http://localhost:$port
cleanup() {
	docker rm -f "$box" >/dev/null 2>&1 || true
	docker volume rm "$box" >/dev/null 2>&1 || true
	docker image rm "$box" "$box-more" >/dev/null 2>&1 || true
	rm -rf "$work"
}
trap cleanup EXIT
trap 'exit 1' INT TERM
fail() {
	echo "FAILED: $1" >&2
	docker logs "$box" 2>&1 | tail -30 >&2 || true
	exit 1
}
up() {
	for _ in $(seq 1 150); do
		curl -sfo /dev/null "$url/up" && return
		sleep 0.2
	done
	fail "the site does not answer"
}
logged() {
	for _ in $(seq 1 100); do
		docker logs "$box" 2>&1 | grep -q "$1" && return
		sleep 0.2
	done
	return 1
}
page() {
	status=$(curl -s -o /dev/null -w '%{http_code}' "$url$1")
	echo "$status $1"
	[ "$status" = 200 ] || fail "$1 answered $status"
}

echo "==> Build the image"
(cd "$root" && go run ./cmd/pannier-new --from "starters/$name" --module example.com/site "$work/site" >/dev/null)
cd "$work/site"
# This checkout's Pannier is on no module proxy: it goes along in vendor/.
go mod vendor
sed '/^RUN go mod download/d' Dockerfile >"$work/Dockerfile"
docker build -q -f "$work/Dockerfile" -t "$box" .

echo "==> A backup of the site on this computer"
export APP_ENV=local DATABASE_URL="sqlite:$work/local.sqlite"
go build -o "$work/local" .
{
	"$work/local" migrate
	"$work/local" pannier:migrate -n
	"$work/local" pannier:seed "$name"
	"$work/local" pannier:backup --output "$work/restore.tar.gz"
} >"$work/local.txt" 2>&1 || { cat "$work/local.txt"; exit 1; }

echo "==> First start, on a port the host picks"
docker run -d --name "$box" -m 512m -p "$port:9090" -v "$box:/data" \
	-e PORT=9090 -e APP_URL="$url" "$box" >/dev/null
up
page /admin/login
curl -s -o /dev/null "$url/admin/"
docker logs "$box" 2>&1 | grep -q "$url/admin/setup/" || fail "no setup link in the log"
[ "$(docker exec "$box" stat -c %u /proc/1)" != 0 ] || fail "it runs as root"
[ -z "$(docker exec "$box" find /data -user 0)" ] || fail "root owns files in /data"
docker exec "$box" site pannier:doctor >"$work/doctor.txt" || true
grep -Eq '^ok +storage directory +/data/storage' "$work/doctor.txt" || { cat "$work/doctor.txt"; fail "pannier:doctor"; }

echo "==> The content made on this computer goes online, with the site running"
key=$(docker exec "$box" cat /data/app.key)
case $name in
journal) theirs=/authors ;;
studio) theirs=/services/websites ;;
fernhallow) theirs=/rooms/orchard ;;
esac
docker exec -i "$box" site restore <"$work/restore.tar.gz"
logged "Restored" || fail "the backup was not restored"
up
page /
page "$theirs"
[ -z "$(docker exec "$box" find /data -maxdepth 1 -name 'restore*')" ] || fail "a backup was left in /data"

echo "==> It stops when asked, and keeps its key and content"
docker stop -t 30 "$box" >/dev/null
[ "$(docker inspect -f '{{.State.ExitCode}}' "$box")" = 0 ] || fail "it did not stop cleanly"
docker start "$box" >/dev/null
up
page "$theirs"
[ "$key" = "$(docker exec "$box" cat /data/app.key)" ] || fail "the key changed"

echo "==> What is not a backup changes nothing"
if echo "no backup" | docker exec -i "$box" site restore 2>/dev/null; then
	fail "it took a file that is not a backup"
fi
echo "no backup" | gzip | docker exec -i "$box" site restore
logged "The backup was not restored" || fail "the log does not say so"
up
page "$theirs"

echo "==> A field taken out waits for a yes"
docker rm -f "$box" >/dev/null
sed -i.bak 's/^\([[:space:]]*\)schema\.Text("site_name".*/&\
schema.Text("not_for_long"),/' content/content.go
docker build -q -f "$work/Dockerfile" -t "$box-more" . >/dev/null
docker run --rm -v "$box:/data" "$box-more" pannier:migrate -n >"$work/more.txt" 2>&1 || true
grep -q 'not_for_long' "$work/more.txt" || { cat "$work/more.txt"; fail "the field was not added"; }
if docker run --rm -v "$box:/data" "$box" >"$work/refused.txt" 2>&1; then
	fail "it started without the field, unasked"
fi
grep -q 'ALLOW_DATA_LOSS=yes' "$work/refused.txt" || { cat "$work/refused.txt"; fail "the log does not say what to do"; }
docker run -d --name "$box" -p "$port:9090" -v "$box:/data" \
	-e PORT=9090 -e APP_URL="$url" -e ALLOW_DATA_LOSS=yes "$box" >/dev/null
up
page /

echo "==> A process that dies ends the container, and it starts again"
# shellcheck disable=SC2016 # the container's shell expands it
docker exec "$box" sh -c 'kill -9 $(pgrep -f "^/app/site queue:work")'
for _ in $(seq 1 50); do
	state=$(docker inspect -f '{{.State.Status}} {{.State.ExitCode}}' "$box")
	[ "$state" = "exited 1" ] && break
	sleep 0.2
done
[ "$state" = "exited 1" ] || fail "the container is $state"
docker start "$box" >/dev/null
up
docker rm -f "$box" >/dev/null

echo "==> Behind a proxy that does the https"
docker run -d --name "$box" -p "$port:8000" -v "$box:/data" \
	-e APP_URL=https://example.com -e TRUSTED_PROXIES='10.0.0.0/8, 172.16.0.0/12, 192.168.0.0/16' "$box" >/dev/null
up
curl -s -i -H 'Host: example.com' -H 'X-Forwarded-Proto: https' "$url/admin/login" >"$work/proxied.txt"
grep -qi '^set-cookie: laravel_session=.*; secure' "$work/proxied.txt" || fail "cookies are not Secure behind the proxy"

docker image ls --format '==> {{.Size}}' "$box"
echo "==> $name's image is fine"

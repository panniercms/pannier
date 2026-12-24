#!/bin/sh
# What the container runs. With no arguments it brings the database up to date,
# then keeps the server, the scheduler (scheduled publishing, clean-ups) and
# the queue's worker (emails) going. With arguments it runs that command of the
# site: `docker exec <container> site pannier:doctor`.
set -eu

# Hosts mount a volume as root's, and a backup copied in is still its
# sender's. Their owner is put right, and nothing after this runs as root.
if [ "$(id -u)" = 0 ]; then
    for path in /data /data/restore.tar.gz; do
        [ ! -e "$path" ] || [ "$(stat -c %u "$path")" = 65532 ] || chown -R 65532:65532 "$path"
    done
    exec su-exec 65532:65532 sh "$0" "$@"
fi

export SERVER_PORT="${SERVER_PORT:-${PORT:-8000}}" # many hosts choose the port

mkdir -p /data/storage/app/public
ln -sfn /app/public /data/public

# The key that encrypts sessions and saved settings: APP_KEY, or one made on
# the first start and kept beside the database.
if [ -z "${APP_KEY:-}" ]; then
    if [ ! -s /data/app.key ]; then
        (umask 077 && /app/site key:generate --show >/data/app.key.new)
        mv /data/app.key.new /data/app.key
        echo "Made the site's key in /data/app.key. Keep a copy: without it, a backup's encrypted settings cannot be read." >&2
    fi
    APP_KEY=$(cat /data/app.key)
    export APP_KEY
fi

[ $# -gt 0 ] && exec /app/site "$@"

# A change that deletes data, such as a field taken out, waits for a yes.
update() {
    /app/site migrate --force
    if [ "${ALLOW_DATA_LOSS:-}" = yes ]; then
        /app/site pannier:migrate -n --allow-destructive
    elif ! /app/site pannier:migrate -n; then
        echo "The site was not started. If the plan above may delete that data, set ALLOW_DATA_LOSS=yes, deploy, then remove it." >&2
        exit 1
    fi
}
update

# A backup left at /data/restore.tar.gz (pannier:backup makes one) replaces the
# site's content, before anything serves it. The file is then moved to the
# backups; if it cannot be restored, the site starts as it was.
if [ -f /data/restore.tar.gz ]; then
    mkdir -p /data/storage/backups
    kept=/data/storage/backups/restored-$(date -u +%Y%m%dT%H%M%SZ).tar.gz
    mv /data/restore.tar.gz "$kept"
    if /app/site pannier:restore --yes "$kept"; then
        update
    else
        mv "$kept" /data/restore-failed.tar.gz
        echo "The backup was not restored, for the reason above. It is now /data/restore-failed.tar.gz." >&2
    fi
fi

/app/site serve &
pids=$!
/app/site schedule:work --quiet &
pids="$pids $!"
if [ "${QUEUE_CONNECTION:-sync}" != sync ]; then
    /app/site queue:work &
    pids="$pids $!"
fi

# When the host stops the container, each finishes what it is doing. When one
# ends by itself, so does the container, for the host to start it again.
running() {
    for pid in $pids; do kill -0 "$pid" 2>/dev/null || return 1; done
}
stopped=
trap 'stopped=1' TERM INT
while [ -z "$stopped" ] && running; do
    sleep 2 &
    wait $! || true
done
# shellcheck disable=SC2086 # one process per word
kill -TERM $pids 2>/dev/null || true
# shellcheck disable=SC2086
wait $pids || true
[ -n "$stopped" ] && exit 0
echo "One of the site's processes ended by itself, so the container ends too." >&2
exit 1

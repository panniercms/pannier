#!/bin/sh
# What the container runs. With no arguments it brings the database up to date,
# then keeps the server, the scheduler (scheduled publishing, clean-ups) and
# the queue's worker (emails) going. With arguments it runs that command of the
# site: `docker exec <container> site pannier:doctor`. One command is its own:
# `docker exec -i <container> site restore <backup.tar.gz` replaces the running
# site's content with a backup's (pannier:backup makes one).
set -eu

# Hosts mount a volume as root's. Its owner is put right, and nothing after
# this runs as root.
if [ "$(id -u)" = 0 ]; then
    [ "$(stat -c %u /data)" = 65532 ] || chown -R 65532:65532 /data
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

# The backup comes on standard input, or is named: a file in /data/storage/backups.
# The running site finds it below.
if [ "${1:-}" = restore ]; then
    if ! cat "${2:--}" >/data/restore.part || ! gzip -t /data/restore.part; then
        rm -f /data/restore.part
        echo "That is not a whole backup; nothing was changed." >&2
        exit 1
    fi
    mv /data/restore.part /data/restore.tar.gz
    echo "The site restores it in a few seconds. Its log says how it went."
    exit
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

start() {
    /app/site serve &
    pids=$!
    /app/site schedule:work --quiet &
    pids="$pids $!"
    if [ "${QUEUE_CONNECTION:-sync}" != sync ]; then
        /app/site queue:work &
        pids="$pids $!"
    fi
}

# Each process finishes what it is doing.
# shellcheck disable=SC2086 # one process per word
stop() {
    kill -TERM $pids 2>/dev/null || true
    wait $pids || true
}

running() {
    for pid in $pids; do kill -0 "$pid" 2>/dev/null || return 1; done
}

restore() {
    mkdir -p /data/storage/backups
    kept=/data/storage/backups/restored-$(date -u +%Y%m%dT%H%M%SZ).tar.gz
    mv /data/restore.tar.gz "$kept" || return 0
    tries=0
    while ! /app/site pannier:restore --yes --stopped-here "$kept" >/tmp/restore.txt 2>&1; do
        # Another container of this site counts as running until 90 seconds
        # after it was last seen: a host may still be stopping the old one.
        tries=$((tries + 1))
        if [ $tries -lt 20 ] && grep -q 'Stop it first' /tmp/restore.txt; then
            sleep 5
            continue
        fi
        cat /tmp/restore.txt >&2
        mv "$kept" /data/restore-failed.tar.gz
        echo "The backup was not restored, for the reason above. It is now /data/restore-failed.tar.gz." >&2
        return 0
    done
    cat /tmp/restore.txt
    update
}

update
start

# When the host stops the container, all of them stop. When one ends by
# itself, so does the container, for the host to start it again.
stopped=
trap 'stopped=1' TERM INT
while [ -z "$stopped" ] && running; do
    if [ -f /data/restore.tar.gz ]; then
        echo "Restoring a backup. The site is back in a moment."
        stop
        restore
        start
    fi
    sleep 2 &
    wait $! || true
done
stop
[ -n "$stopped" ] && exit 0
echo "One of the site's processes ended by itself, so the container ends too." >&2
exit 1

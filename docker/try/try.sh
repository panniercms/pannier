#!/bin/sh
# What the image for trying Pannier runs: on the first start it loads the demo
# content and makes an admin, then it is the site's own container (`site`).
# With arguments it runs that command of the site.
set -eu

[ $# -gt 0 ] && exec site "$@"

email=admin@example.com
password=
if [ ! -e /data/tried ]; then
    # Its output matters only when it fails.
    password=$(tr -dc 'a-hjkmnp-z2-9' </dev/urandom | head -c 16)
    if ! {
        site migrate --force &&
            site pannier:migrate -n &&
            site pannier:user "$email" --role admin --password "$password" &&
            site pannier:seed
    } >/tmp/try.txt 2>&1; then
        cat /tmp/try.txt >&2
        exit 1
    fi
    touch /data/tried
fi

# The last thing in the terminal, once the site answers.
(
    until wget -q -O /dev/null "http://127.0.0.1:${SERVER_PORT:-${PORT:-8000}}/up" 2>/dev/null; do sleep 0.2; done
    printf '\n  Pannier is running.\n\n    Site:     %s\n    Admin:    %s/admin/\n    Email:    %s\n' "$APP_URL" "$APP_URL" "$email"
    if [ -n "$password" ]; then
        printf '    Password: %s\n' "$password"
    else
        printf '    Password: the one shown on the first start. For a new one:\n              docker exec <container> site pannier:user %s --reset\n' "$email"
    fi
    printf '\n  This is a demo to look around in. To make a site of your own:\n  https://panniercms.com/guides/first-site\n\n'
) &

exec site

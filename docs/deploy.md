# Putting a site online

A site made with `pannier-new` comes with a `Dockerfile`, so any host that runs a container
can run it: Coolify, Dokploy, a server of your own with Docker, and most platforms that take
a Git repository. The image is about 100 MB, and a small site uses about 60 MB of memory.
Building it takes more: see [Building the image](#building-the-image).

One container is the whole site. It runs the server, the scheduler (scheduled publishing,
clean-ups) and the queue's worker (emails), with a SQLite database, and keeps everything that
changes in `/data`. On each start it updates the database's tables before it answers
visitors, so a new version of your site is a new image and nothing else.

## Before you start

Put the site in a Git repository, and try the image on your computer if you have Docker:

```sh
docker build -t site .
docker run --rm -p 8000:8000 -v site:/data -e APP_URL=http://localhost:8000 site
```

Open <http://localhost:8000/admin/>. A new site has no accounts and no content: the log shows
a link, valid for 30 minutes, that creates the first admin.
[Bringing your content](#bringing-your-content) puts online what you made on your computer.

## Building the image

Compiling a site needs about **4 GB of memory**, far more than running it, so let GitHub do it
and have the server only download the result. Nothing slows down on the server, and the
smallest one is enough. Add `.github/workflows/image.yml` to the site:

```yaml
name: Image
on:
  push:
    branches: [main]
permissions:
  contents: read
  packages: write
jobs:
  image:
    runs-on: ubuntu-latest # ubuntu-24.04-arm for a server with an ARM processor
    steps:
      - uses: actions/checkout@v5
      - run: go vet ./... && go test ./...
      - env:
          TOKEN: ${{ github.token }}
        run: |
          image=ghcr.io/${GITHUB_REPOSITORY,,}
          echo "$TOKEN" | docker login ghcr.io -u "$GITHUB_ACTOR" --password-stdin
          docker build -t "$image:latest" -t "$image:$GITHUB_SHA" \
            --label "org.opencontainers.image.source=https://github.com/$GITHUB_REPOSITORY" .
          docker push --all-tags "$image"
```

Each push to `main` then tests the site and publishes `ghcr.io/<you>/<repository>:latest`, in
about four minutes. For a private repository the image is private too: on the server, run
`docker login ghcr.io` once, with a GitHub token that may read packages.

## What to set

| Variable | |
| --- | --- |
| `APP_URL` | **Required.** The site's address, such as `https://example.com`. The site answers only for this host and its subdomains. |
| `TRUSTED_PROXIES` | **Required behind a proxy that does the https**, which is nearly every host: the proxy's network, such as `10.0.0.0/8, 172.16.0.0/12, 192.168.0.0/16` for one on the same server. Without it the site takes every visitor for the proxy, and https for http ([why](application.md#behind-a-proxy)). |
| `APP_KEY` | The key that encrypts sessions and saved passwords. Leave it out and the site makes one on its first start, in `/data/app.key`. To choose it yourself: `go run . key:generate --show`. |
| `PORT` | The port to listen on, 8000 by default. Hosts that choose it set it themselves. |
| `DATABASE_URL` | PostgreSQL instead of SQLite: `postgres://user:password@host:5432/name`. |

**Give `/data` a volume.** It holds the database, the uploads, the backups and the key. Without
a volume, all of it is gone at the next deployment.

**Keep a copy of the key** in your password manager: `docker exec <container> cat
/data/app.key`. Backups leave it out on purpose, and without it the passwords saved in the
admin, such as your mail server's, must be typed again.

**The health check** asks `/up`. The image has it built in, for hosts that use it.

## Your own server

A server with [Docker](https://docs.docker.com/engine/install/), and a domain whose A record
is the server's address. [Caddy](https://caddyserver.com) gets the certificate and does the
https. On the server, write `compose.yaml`, with your image, and your domain in
both places:

```yaml
services:
  site:
    image: ghcr.io/you/site:latest
    restart: unless-stopped
    environment:
      APP_URL: https://example.com
      TRUSTED_PROXIES: 10.0.0.0/8, 172.16.0.0/12, 192.168.0.0/16
    volumes:
      - data:/data

  caddy:
    image: caddy:2-alpine
    restart: unless-stopped
    ports: ["80:80", "443:443"]
    volumes:
      - caddy:/data
    configs:
      - source: caddyfile
        target: /etc/caddy/Caddyfile

configs:
  caddyfile:
    content: |
      example.com {
        encode
        reverse_proxy site:8000
      }

volumes:
  data:
  caddy:
```

Then, beside it:

```sh
docker compose up -d
docker compose logs site                          # the link that creates the first admin
docker compose pull && docker compose up -d       # later: a new version
```

## Coolify

Tried on Coolify Cloud with a server on Hetzner, on 24 December 2026.

1. Build the image with GitHub, as [above](#building-the-image). Coolify can also build from
   the repository, on your server, which then needs the 4 GB beside what already runs there.
2. In your project, add a **Docker Image** resource: `ghcr.io/you/site`, tag `latest`.
3. Set **Domains** to `https://example.com` and **Ports Exposes** to `8000`. The domain's A
   record is the server's address; Coolify gets the certificate.
4. Under **Persistent Storage**, add a volume with the destination `/data`.
5. Under **Environment Variables**, set `APP_URL` and `TRUSTED_PROXIES` as above.
6. Click **Deploy**. The first admin's link is in the application's **Logs**.

**Deploy** again brings a new version. Coolify starts it beside the old one and moves visitors
over when it answers, so nobody sees the site down.

## Bringing your content

What you made on your computer goes online as a backup. On your computer:

```sh
go run . pannier:backup --output restore.tar.gz
```

Copy the file to the server, and hand it to the running site there:

```sh
docker exec -i <container> site restore < restore.tar.gz
```

The site stops for a few seconds, restores it and starts again, accounts included, so you sign
in as you do on your computer. **It replaces what the site had.** The file is kept with the
backups. If it cannot be restored, the log says why, the file becomes
`/data/restore-failed.tar.gz`, and the site goes on as it was. For a backup of the site itself,
name the file: `docker exec <container> site restore /data/storage/backups/<file>`.

Where a host gives you only a terminal in the container, such as Coolify's **Terminal**, put
the file at an address for a moment: `wget -O- https://… | site restore`. A backup holds
password hashes and everything not yet published, so nobody else may learn that address.

A backup of SQLite restores into SQLite, and one of PostgreSQL into PostgreSQL. Passwords
saved in the admin need the key they were saved with ([What to set](#what-to-set)).

## When a change would delete data

A deployment that takes out a field or a collection would delete what is in it, so the new
container shows the plan in its log and stops; many hosts keep the old one running meanwhile.
If the data may go, set `ALLOW_DATA_LOSS` to `yes`, deploy, and remove it again. For a field
you renamed, add `schema.RenamedFrom` instead and nothing is lost
([collections.md](collections.md)).

## Afterwards

```sh
docker exec <container> site pannier:doctor
```

names what is left to do. Usually that is email (**Mail**, in the admin) and
[backups](backups.md): make one every night, and keep copies off the server. `site` runs any
command of your site this way.

## PostgreSQL

SQLite is enough for one server, however busy most sites are. Choose PostgreSQL to run several
servers, or when the host has no volumes. Set `DATABASE_URL`, and add its tools to the
`Dockerfile`, on the line that installs packages, so `pannier:backup` works:

```dockerfile
RUN apk add --no-cache su-exec tzdata postgresql18-client && mkdir /data
```

Uploads still go to `/data`. With several servers, or no volume, keep them in a bucket
([media.md](media.md)) and set the same `APP_KEY` on each.

## A site made before 0.7

Copy `Dockerfile`, `.dockerignore` and `docker/site.sh` from
[a starter](https://github.com/panniercms/pannier/tree/main/starters/studio) into your site,
and the `middleware` function from its `bootstrap/app.go`, which reads `TRUSTED_PROXIES`.

## Without Docker

The site is one binary beside a `public/` directory. Build it with `go build`, and run it
three times under systemd or another supervisor: `serve`, `queue:work` and `schedule:work`.
[Upgrading](upgrading.md) has the steps of a deployment, and Laravel Go's
[deployment guide](https://laravel.com/go/docs/deployment) the details.

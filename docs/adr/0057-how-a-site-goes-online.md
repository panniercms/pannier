# 57. How a site goes online

Status: proposed, 2026-12-24. Section 1 is built; sections 2 and 3 wait for the owner.

## Context

A Pannier site is a program of its own: its collections, pages and hooks are Go code, compiled
with Pannier inside. So there is no one image that runs every site, as there is for a product
whose content types are made in its admin. Until now a new site had nothing for going online:
panniercms.com and the live demo each wrote their own `Dockerfile` and start script, and
trusting a proxy meant editing Go.

## Decision

### 1. Every new site has its own image

- Each starter has the same `Dockerfile`, `.dockerignore` and `docker/site.sh`, which
  `pannier-new` copies. They belong to the site from then on, like the rest of its code.
- **One container is the whole site**: the server, the scheduler and the queue's worker. When
  one of them dies the container ends and the host starts it again. Three containers would
  need three services on every host, and SQLite's file shared between them.
- **Everything that changes is in `/data`**: the database, uploads, backups, and the key when
  `APP_KEY` is not set.
- **Tables are brought up to date on each start**, before the site answers. A change that would
  delete data stops there with the plan in the log, until `ALLOW_DATA_LOSS=yes`.
- It starts as root only to give `/data` to an ordinary user, since many hosts mount volumes as
  root's, and runs nothing else as root.
- **`/data/restore.tar.gz` is restored on the next start.** A restore needs the site stopped,
  and on a host that restarts containers there is no such moment from outside.
- `TRUSTED_PROXIES` names the proxies. It has no default: trusting private networks unasked
  would let visitors of a container published without a proxy choose their own address.

### 2. One published image, for trying Pannier

`ghcr.io/panniercms/pannier`, for amd64 and arm64: the Studio starter with its demo content.
It is for someone who has Docker and not Go, and wants the admin on their own computer:

```sh
docker run -p 8000:8000 ghcr.io/panniercms/pannier
```

It is built from the released starter, as `pannier-new` gives it, so it also proves that the
release and its `Dockerfile` work. Tags: the version (`0.7.0`) and `latest`; a published
version is never replaced. It is not a base for sites, and says so.

### 3. Guides are for hosts we have tried

`docs/deploy.md` names a host only after a starter has run there, been deployed a second time
with its content kept, and been brought its content from a backup. The first four: Coolify, a
server with Docker Compose, Laravel Cloud (which builds Go itself and has no disk, so
PostgreSQL and a bucket), and Railway.

## Consequences

- A site's owner updates their own copy of these files; the CHANGELOG says when one is worth it.
- A deployment is a few seconds of "not yet" while the new container starts, on hosts that stop
  the old one first, as they must with one volume.
- `scripts/check-image.sh` builds an image from the checkout in CI and does to it what a host
  does.

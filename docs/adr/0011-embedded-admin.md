# 11. Admin built with Vite+ and embedded in the binary

Status: accepted, 2026-12-07 (milestone 0). Committing the build was changed by [ADR 0017](0017-versioning-and-releases.md).

## Context

## Decision

The admin (React 19, TypeScript, Inertia, Tailwind 4) builds with Vite+ to fixed
file names in `admin/dist`, embedded with `go:embed` and served as Laravel Go package
assets under `/vendor/pannier/`. `PANNIER_ADMIN_DEV_URL` loads it from a Vite dev
server instead. The build output was not committed at first; since ADR 0017 it is.

## Consequences

- `go build` alone produces an admin that shows a page saying the admin has not been built. Building
  the binary needs Node, once.
- Laravel Go's Inertia middleware is per app. Pannier wraps its own in a separate type
  so an app's Inertia middleware does not clash with it. This is untested with a real
  app that has its own Inertia pages, and worth raising upstream.

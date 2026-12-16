# 2. Pannier is a library; the binary is a reference app

Status: accepted, 2026-12-07 (milestone 0).

## Context

A Laravel Go application is a Go program with its own `main`, `bootstrap` and routes.
Pannier could be that program, or a package that programs install.

## Decision

Pannier is a Laravel Go package (`pannier.New(...)` passed to `laravel.Options.Packages`).
The reference application in `app/` (its own module, `app`, with `replace ../`)
installs it with a sample blog. The official binary and Docker image are built from
`app/`.

## Consequences

- Developers keep full control of their app: their own routes, middleware and jobs
  next to Pannier.
- Collections are compiled into the binary. Changing them means a rebuild, as the
  brief intends ("models are defined in Go").
- The root `pannier.Register` method takes `*laravel.Registrar`. It is the one place
  the public API exposes a framework type.

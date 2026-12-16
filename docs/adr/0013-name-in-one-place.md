# 13. The product name lives in one place

Status: accepted, 2026-12-07 (milestone 0). The name was chosen on 2026-12-15:
see [ADR 0051](0051-the-product-is-called-pannier.md).

## Context

The product started with a working name that was expected to change.

## Decision

The product name, slug, table prefix and token prefix live in `internal/brand`. The
Go module path cannot live there; it is `github.com/panniercms/pannier`
([ADR 0051](0051-the-product-is-called-pannier.md)).

## Consequences

Renaming means changing `internal/brand`, the module path (one `go mod edit` plus an
import rewrite), the admin title and the docs. Table and token prefixes are stored
data: rename them before the first real install, or keep them.

## Note of 2026-12-15

The product is called Pannier. The rename followed the steps above, before any
release, so the table and token prefixes changed too and no compatibility code was
kept. [ADR 0051](0051-the-product-is-called-pannier.md) records why and lists every
name that changed.

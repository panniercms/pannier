# 14. Cryptography: conservative choices, ready to change

Status: accepted, 2026-12-07 (milestone 0).

## Context

## Decision

AES-256-GCM for data encrypted with `APP_KEY`, bcrypt for passwords, SHA-256 for API
token lookup, 256-bit random secrets, Go's TLS defaults. Pannier itself uses no
public-key cryptography. Secrets carry a format version so the algorithm can change.
Details and reasons: [docs/security/cryptography.md](../security/cryptography.md).

## Consequences

Pannier has nothing of its own to migrate when public-key algorithms change. TLS is
the deployment's job (a proxy, or Go's `crypto/tls`).

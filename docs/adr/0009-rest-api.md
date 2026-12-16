# 9. REST API with Laravel-style errors and OpenAPI 3.1

Status: accepted, 2026-12-07 (milestone 0).

## Context

## Decision

Each collection gets `GET/POST /api/v1/{collection}` and
`GET/PATCH/DELETE /api/v1/{collection}/{id}`, plus `/versions`. Errors follow Laravel's
shapes: 422 with `errors` per field, 403 with the permission reason, 404, and 409 when
a delete would break relations. `/api/v1/openapi.json` (OpenAPI 3.1) and TypeScript
types are generated from the registry and pinned by golden-file tests.

## Consequences

Clients written for Laravel APIs feel at home. GraphQL is out of scope for M0 and can
be added later on top of the store, not the handlers.

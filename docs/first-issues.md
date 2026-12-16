# First issues

Small, well-defined tasks for a first contribution. Each one says where to start and
how you'll know it's done. Comment on the matching GitHub issue (label
`good first issue`) before you start, so two people don't take the same one. Questions
are welcome, in the issue or in a draft pull request.

Skills: **Go**, **React** (TypeScript), **Docs**, **Design**.

### 1. List and revoke tokens from the command line — Go

Tokens can be created from the command line (`pannier:token`) and managed in the admin,
but not listed or revoked from the command line. Add `list` and `revoke` actions to
`pannier:tokens` (it has `notify` today): one lists a user's tokens (name, role, created,
last used; never the secret), the other revokes a token by ID. `accounts.ListTokens`
and `accounts.RevokeToken` already exist. Start in `internal/commands/tokens.go`.

### 2. ~~Detect a field's kind change in the schema plan~~ — done

`pannier:migrate` now detects kind changes; see the note at the end of
[ADR 0019](adr/0019-value-formats.md).

### 3. ~~Stable field order in JSON responses~~ — done

Records are written in the collection's order (`api.OrderedRecord` in `internal/api`).

### 4. ~~Show the changes between two versions~~ — done

Comparing versions is its own read-only mode; see the notes at the end of
[ADR 0024](adr/0024-drafts-and-publishing.md).

### 5. `pannier doctor` — Go

Done: `pannier:doctor` checks the toolchain, the database, the migrations, the plan,
the directories and the port. New checks are functions in `internal/doctor`, listed in `doctor.go`, so a good
follow-up is a check you wished it had when you got stuck.

### 6. Empty states that teach — React, Design

A collection with no records shows "No articles yet" and, for those who may create, a
create button. Add a short line that says what the collection is for, so a new editor
knows what belongs in it. Start in the empty state in `admin/src/pages/Collection.tsx`.

### 7. Test that the admin works when an app has its own Inertia pages — Go

Pannier wraps its Inertia middleware in its own type so it doesn't clash with the
app's. Add a test app with its own `inertia.Middleware` and pages, and check both
render. Start in `tests/pannier_test.go` and `internal/adminui/adminui.go` (`pageMiddleware`).

### 8. ~~Translate the admin's strings~~ — done

Every admin string goes through `t()`; adding or reviewing a language is described in
[docs/translating.md](translating.md).

### 9. Document deploying behind a reverse proxy — Docs

Write `docs/deploy.md`: running the Docker image behind Caddy or nginx with HTTPS,
which variables to set (`APP_URL`, trusted proxies), where the data and key live, and
how to back up SQLite safely. Test the steps yourself and say which versions you used.

### 10. A product catalogue example — Go, Docs

Add a second example next to the blog in `app/content` (behind a flag, or as a
separate example directory): products, categories and suppliers. It shows Pannier is
not only for websites. Keep it under 100 lines of model code.

### 11. Pin GitHub Actions to commit SHAs and add Dependabot — CI

`.github/workflows/ci.yml` and `dco.yml` use version tags (`actions/checkout@v5`). Pin each to a
full commit SHA with the version in a comment, and add `.github/dependabot.yml` for
GitHub Actions, Go modules (both modules) and npm (`admin/`).

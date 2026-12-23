# 17. Versioning and releases

Status: accepted, 2026-12-07.

## Context

Applications depend on Pannier as a Go module and upgrade it with `go get`. They need
to know what an upgrade may break, and an upgrade must not need Node.js.

## Decision

- Pannier follows [semantic versioning](https://semver.org) with Go module tags
  (`v0.3.0`). While the major version is 0, a minor release may break the public API;
  patch releases never do. Laravel Go is in beta too, so 1.0 waits for its 1.0.
- The public API is every exported name outside `internal/`, the REST API under
  `/api/v1`, the CLI commands and their flags, and the database tables Pannier owns.
- Every release has an entry in `CHANGELOG.md` (Keep a Changelog format). Breaking
  changes are listed first, each with what to change.
- Schema changes to Pannier's own tables are always new migrations, never edits to old
  ones, so `pannier:migrate` upgrades any earlier installation.
- Before removing something public, deprecate it for at least one minor release with
  a `// Deprecated:` comment that names the replacement.
- The built admin (`admin/dist`) is committed, so `go get` gives a working admin. CI
  fails when it does not match its source.
- Releases are tagged by a maintainer from `main` after CI passes. The Docker image is
  published from the same tag.

## Consequences

- Pull requests that change the admin also commit its build (`make admin`).
- Pull requests that change public API add a CHANGELOG entry under "Unreleased".

## Note, 2026-12-09: starter tags

Each release also tags every starter module as `starters/<name>/vX.Y.Z` on the same commit, so
the `pannier-new` installer can fetch a starter at the matching Pannier version
([ADR 0037](0037-starter-sites.md)). Starters have no versions of their own.

## Note, 2026-12-10: the release script

Releases are made with `scripts/release.sh` (CONTRIBUTING.md, "Releasing"), in two steps:

1. `--prepare vX.Y.Z` (`make release-prepare`) turns "Unreleased" in CHANGELOG.md into
   `## [X.Y.Z] - <date>` (Keep a Changelog) under a new, empty "Unreleased", with a
   "Starters" line giving the `git diff` of `starters/` since the previous tag (a command,
   not a link, since a GitHub comparison cannot be limited to a directory). It changes only
   CHANGELOG.md; the maintainer commits and merges it like any change.
2. `vX.Y.Z` (`make release`) on `main` makes the annotated tags `vX.Y.Z` and
   `starters/<name>/vX.Y.Z` (one per directory under `starters/` with a `go.mod`) on HEAD. It
   refuses a version that is not semver (no build metadata, which Go module tags cannot
   carry), a tag that exists locally, changed or untracked files, a branch other than
   `main`, a `main` that is not `origin/main` as last fetched, a CHANGELOG without the
   section, and a starter whose module path does not match its directory. `--dry-run`
   prints what it would do; `--sign` makes signed tags; `--run-checks` runs `make check`
   first, and without it the script reminds the maintainer that CI must have passed on the
   commit, which it cannot see offline.

The version is recorded only in the tag and CHANGELOG.md: nothing in the code holds it, and
Go reads it from the tag. The script never pushes; it prints `git push origin <tags>` so all
tags go up in one push. It does not look at the remote's tags (no network), so a tag that
exists only on the remote is caught by that push.

The owner accepted the decisions of the release script note above on 2026-12-10.

## Note, 2026-12-20: patch releases from release/X.Y

A patch release that must not carry what `main` gained since vX.Y.0 (a security fix, such as
v0.5.1) is made on a branch named `release/X.Y`, cut from the vX.Y.0 tag, with the fix
cherry-picked onto it. `scripts/release.sh vX.Y.Z` tags there as it does on `main`, with
three changes. The version must be a patch release of that branch's X.Y (Z above 0; X.Y.0 is
always tagged on `main`). The branch must be `origin/release/X.Y` as last fetched, instead
of `main` being `origin/main`. The CHANGELOG section is prepared and committed on the
release branch. The fix and its CHANGELOG entry also go to `main`, so the next minor
release lists it.

## Note, 2026-12-23: what the promise covers

[ADR 0056](0056-what-1-0-promises.md) replaces "the public API is…" above for 1.0: it hides the
engine's names first, and Pannier's own tables are no longer part of the promise.

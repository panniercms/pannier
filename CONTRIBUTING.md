# Contributing to Pannier

Thank you for helping. Pannier is young, so every issue, review, translation and
question shapes it. You don't need to write Go to contribute: the admin is
TypeScript and React, and the docs need people who are new to the project.

## Find something to work on

- [docs/first-issues.md](docs/first-issues.md) lists small, well-defined tasks.
- Issues labelled `good first issue` are the same tasks on GitHub.
- For a bigger change, open an issue first so we can agree on the approach. A design
  decision that is hard to reverse gets a short record in [docs/adr](docs/adr).
- Ideas go in an issue or in [docs/ideas.md](docs/ideas.md).
- Translating the admin: [docs/translating.md](docs/translating.md) explains the
  messages and how a language will be added. Admin text always goes through `t()`.

## Set up

You need Go 1.27 and Node.js 24. Docker is only needed to test on PostgreSQL. The
dev container (`.devcontainer/`) has everything installed.

```sh
make dev            # run the demo site (the Journal) on http://localhost:8000 with SQLite
make dev-admin      # the same, with the admin on a Vite dev server (hot reload)
make dev-reference  # run the reference app in app/ that the tests use
```

`make dev` builds the admin, makes `starters/journal/.env` with a new key, and seeds the
Journal; it prints the email and password of a development admin, once. `make help` lists
every target. Without make, run the same steps yourself:

```sh
cd admin && npm ci && npm run build && cd ..
cd starters/journal
cp .env.example .env
go run . key:generate      # fills in APP_KEY
go run . migrate
go run . pannier:migrate -n # Pannier's own tables, then the collections' tables
go run . db:seed           # the Journal's content (local only)
go run .                   # serves http://localhost:8000
```

## Before you open a pull request

```sh
make check          # what CI runs: lint, build and tests on SQLite
make test-postgres  # the tests on PostgreSQL (starts it with Docker Compose)
# or against a PostgreSQL you already run, in a database of its own:
make test-postgres POSTGRES_TEST_URL='postgres://user:pass@127.0.0.1:5432/pannier_test_mine?sslmode=disable'
make test-e2e       # the admin's browser tests: axe and the keyboard, in Chromium
```

`make test-e2e` builds the admin, downloads Chromium's headless shell once (about
100 MB), and runs `npm run test:e2e` in `admin/`. The tests start their own Pannier on a
free port with a throwaway SQLite database, so `make dev` can keep running; see
[docs/accessibility.md](docs/accessibility.md#automated-checks-in-ci). If you only run
`npm run test:e2e`, run `npm run build` first: the tests use the admin embedded in the
binary. In GitHub Actions, CI (`ci.yml`) runs the browser tests on pull requests, in four
parts side by side (`e2e.yml`) on the binary its Build job made; they also run when
started by hand (Actions → Browser tests → Run workflow), but not on every push to
`main`, because they take the longest. Run them locally before pushing admin changes. To
run one of the four parts locally, as CI does: `npm run test:e2e -- --shard=2/4`.

CI also spreads the Go tests on SQLite over four jobs: three take a third each of the
`tests` package (`scripts/go-test-part.sh`, which deals its tests out by name), and one
runs every other package and `app/`. The PostgreSQL tests run in two jobs the same way:
the `tests` package, and the rest. The "CI result" check passes only when every job
did.

- Add or update tests for what you change. Core packages are tested without HTTP,
  `tests/` tests through HTTP, and `admin/e2e/` tests the admin in a browser.
- If you change what the OpenAPI or TypeScript generators produce, run
  `make update-golden` and check the diff of the golden files.
- Keep commits small, with messages that say what changed and why. We use
  [Conventional Commits](https://www.conventionalcommits.org/) prefixes (`feat:`,
  `fix:`, `docs:`, `chore:`).
- Text a user sees (admin, errors, CLI) is plain English: short sentences, no jargon.
- If you change the admin, run `make admin` and commit `admin/dist` with your change.
  It is committed so `go get` gives a working admin; CI checks that it is current.
- If you change public API (exported Go names, the REST API, CLI commands, Pannier's
  tables), add a line under "Unreleased" in [CHANGELOG.md](CHANGELOG.md).

## Sign your commits (DCO)

Pannier uses the [Developer Certificate of Origin](https://developercertificate.org/)
instead of a contributor licence agreement. You keep the copyright on your work and
certify that you have the right to submit it under the Apache-2.0 licence.

Add a sign-off to every commit with `-s`:

```sh
git commit -s -m "fix: keep the slug when the title is unchanged"
```

This adds `Signed-off-by: Your Name <you@example.com>` to the message, matching your
Git name and email. CI checks every commit in a pull request. To sign off commits you
already made, run `git rebase --signoff main` and force-push your branch.

## How the code is organised

Read [ARCHITECTURE.md](ARCHITECTURE.md). The short version: the core packages
(`schema`, `access`, `version`, `store`, `openapi`, `tsgen`) don't import the web
framework, and a test enforces it. Laravel Go is used at the edges: routing, sessions,
authentication, the console and Inertia.

## Releasing

Maintainers release from `main` once CI has passed on the commit (ADR 0017). Each release
is one commit with several tags: `vX.Y.Z` for Pannier and `starters/<name>/vX.Y.Z` for each
starter, so the Go module proxy serves every starter at the same version and `pannier-new`
can install it (ADR 0037). Pannier's version is written nowhere in the code; Go reads it from
the tag.

1. On a branch, `make release-prepare VERSION=v0.1.0`. It turns "Unreleased" in
   CHANGELOG.md into `## [0.1.0] - <today>` under a new empty "Unreleased", with a line on
   how to see what changed in the starters since the last release. Check that breaking
   changes come first, each saying what to change; commit it (`git commit -s`) and merge it.
2. On `main`, up to date and clean, `make release VERSION=v0.1.0 DRY_RUN=1` shows the tags it
   would make. Then `make release VERSION=v0.1.0` makes them
   (`scripts/release.sh --sign v0.1.0` makes signed tags, and `--run-checks` runs `make check`
   first). It refuses a version that is not semver, a tag that exists, changed or untracked
   files, a branch other than `main`, a `main` that differs from `origin/main`, a missing
   CHANGELOG section and a starter whose module path does not match its directory. A patch
   release that leaves out what `main` gained since vX.Y.0 is tagged the same way on a branch
   `release/X.Y` cut from that tag, which must match `origin/release/X.Y` (ADR 0017).
3. The script never pushes. Push the tags with the command it prints, such as
   `git push origin v0.1.0 starters/journal/v0.1.0 starters/studio/v0.1.0 starters/fernhallow/v0.1.0`, all in one push.
4. Check the release as users get it, outside the checkout: `go run
   github.com/panniercms/pannier/cmd/pannier-new@v0.1.0 /tmp/try-site`.
5. Publish the release on GitHub, from the tag, with the CHANGELOG's section. That starts
   `.github/workflows/try-image.yml`, which builds the image for trying Pannier from the
   released Studio starter, tries it, and publishes it as `ghcr.io/panniercms/pannier:0.1.0`,
   and `latest` when no release is newer (ADR 0057). If it fails, run it again from the Actions
   page with the version; it never replaces a version that is there.

A tag that was pushed is never moved or deleted: the module proxy and checksum database
keep the first version they saw. Fix a bad release with the next patch release.

## Contributor ladder

- **Contributor:** anyone whose pull request was merged. First-time contributors are
  thanked by name in the release notes.
- **Reviewer:** a contributor with several merged pull requests who reviews others'
  work. Reviewers can approve pull requests in the areas they know.
- **Maintainer:** a reviewer trusted with merging and releases, by agreement of the
  existing maintainers.

## Conduct and security

Everyone taking part follows the [Code of Conduct](CODE_OF_CONDUCT.md).
Please report security problems privately, as [SECURITY.md](SECURITY.md) describes:
GitHub's "Report a vulnerability" button on the repository's Security tab, or
security@panniercms.com. Never in a public issue.

# Working on Pannier (for people and coding agents)

Read this before changing code. It points to where things are recorded, so work
started in one session can be picked up in the next without losing anything.

## Where progress is recorded

| What | Where |
| --- | --- |
| What is done and what comes next | [ROADMAP.md](ROADMAP.md) ("Done so far" under each milestone) |
| What changed since the last release | [CHANGELOG.md](CHANGELOG.md) (Unreleased) |
| Why a decision was made | [docs/adr/](docs/adr/README.md), one record per decision |
| Proposals beyond the brief, and their status | [docs/ideas.md](docs/ideas.md) |
| How the code fits together | [ARCHITECTURE.md](ARCHITECTURE.md) |
| Feature guides | `docs/*.md` (media, rich text, security) |

Each feature commit updates ROADMAP.md and CHANGELOG.md in the same commit. A choice
that is expensive to reverse (storage format, public API shape, a new dependency)
gets an ADR, and the project owner agrees to it before it is built.

## Rules

- Laravel Go only at the edges. `schema`, `store`, `access` and `version` do not
  import the HTTP layer; an architecture test enforces this.
- Every write goes permission → validate → database checks → write →
  `version.Append`, in one transaction.
- The admin must look like Pannier, not like another product. Its colours are tokens
  in `admin/src/app.css`; its primitives are in `admin/src/components/ui.tsx`.
- Every string the admin writes goes through `t()` (`admin/src/lib/i18n.ts`, messages in
  `admin/src/locales/en.ts`), as a whole sentence with `{params}`; no literal text in
  JSX. `npm run i18n:check` enforces it. See [docs/translating.md](docs/translating.md).
- Pin new dependencies to versions at least two weeks old
  (`npm install --before=<date>`), and say why each one is needed.
  Laravel Go is the exception while it is on 0.x: take each release as soon as it
  is out, with the `upgrading-laravel-go` skill (see Skills), since its fixes and
  breaking changes are cheaper to absorb one at a time.
- Never commit secrets. Sign commits (`git commit -s`). Do not push.

## Checks

```bash
make lint                       # gofmt, vet, golangci-lint, admin type check
go test ./...                   # SQLite
make test-postgres              # PostgreSQL (Compose db service, or POSTGRES_TEST_URL='…/pannier_test_<you>')
(cd app && go test ./...)       # the reference app module
(cd admin && npx vp check --fix && npm run build)   # admin; admin/dist is committed
make test-e2e                   # admin in Chromium: axe (WCAG 2.2 AA) and keyboard
make update-golden              # after an intended OpenAPI/TypeScript/SQL change
```

Run the demo site, the Journal starter in `starters/journal`, with `make dev` (embedded
admin) or `make dev-admin` (Vite, hot reload) on http://localhost:8000. The reference app in
`app/` is what the tests use (`make dev-reference`). After a schema change, run
`go run . pannier:migrate -n` in the module you changed.

### Go build cache

Go shares its build cache across projects. Removing a worktree leaves its
compiled files behind. Reuse the current checkout when possible and run
focused tests while iterating. Delegated agents run checks for their changes.
The main session still runs the full checks above before committing code.

Before and after build-heavy work, check `du -sh "$(go env GOCACHE)"`.
If the cache exceeds 20 GB, report its size and avoid redundant rebuilds.
Do not run `go clean -cache` without explicit approval because it affects
other projects and may interrupt concurrent builds.

## Skills

Agent skills live in `.agents/skills/`. Read the one that fits before you start.

- `upgrading-laravel-go`: move Pannier to a newer Laravel Go release, as soon as one is
  out while Laravel Go is on 0.x. It is Laravel's own upgrade skill; follow it, then
  run every check above. Record the new version in
  ADR 0001 and CHANGELOG.md.

## Delegating to agents

The main session plans, writes the brief, reviews the diff, runs every check above
and commits. A delegated agent gets one narrow task, reads this file first, does not
commit, and reports what it changed and what it could not verify.

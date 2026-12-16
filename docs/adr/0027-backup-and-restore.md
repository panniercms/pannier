# 27. Backup and restore

Status: Accepted, 2026-12-08. Builds on [ADR 0008](0008-sqlite-and-postgres.md) and
[ADR 0021](0021-media-library.md); takes up [ideas #9](../ideas.md).

## Context

"One database file" is easy to start with; the first-week question is how to back it up
while it runs. Copying `pannier.sqlite` with `cp` during a write gives a torn file and misses
the `-wal` file Laravel Go's SQLite driver keeps. The data that matters lives in two places:
the database (SQLite in the data directory, `/data/pannier.sqlite` in the Docker image, or
PostgreSQL) and the media disk (`storage/app/public/media/` under the base path, or a bucket).
A restore must also not load a backup into a binary that cannot read it, or under a server
that is still writing. The archive layout, the commands' flags and what restore refuses
become public API (ADR 0017), so they are decided here.

## Decision

**Two commands**, `pannier:backup` and `pannier:restore`, named like the other commands (in the
Docker image: `pannier pannier:backup`).

**One archive per backup**, a gzipped tar written with the standard library:

```
pannier-backup-20261208T101500Z.tar.gz
  manifest.json            first, so restore can refuse before reading the rest
  database/pannier.sqlite   or database/pannier.pgdump (pg_dump's custom format)
  media/0193….jpg …        the media disk's files under media/, without media/variants/
  SHA256SUMS               last: a SHA-256 of every file above
```

It is written with mode 0600: it holds password and token hashes, drafts and every version.
`--output` takes a file, a directory or `-` (standard output, to pipe to `ssh` or `aws s3
cp`); the default is `storage/backups/` under the base path (`/data/storage/backups` in
Docker). `--disk backups` writes to a Laravel Go disk instead, such as an off-site bucket.
`--keep 14` deletes older backups in the same place after a successful one. Pannier schedules
nothing itself; an app adds `s.Command("pannier:backup --disk backups --keep 14").Daily()`.

**SQLite: `VACUUM INTO`.** It writes a consistent, compacted copy while the server keeps
reading and writing; Laravel Go's driver uses WAL mode, so writers are not blocked. It is
plain SQL, so it needs nothing from the driver beyond `database/sql`. The copy goes to a
temporary file next to the output, is checked with `PRAGMA quick_check`, added to the archive
and removed.

**PostgreSQL: `pg_dump` on `PATH`.** `pg_dump --format=custom --no-owner --no-privileges`,
with the password in `PGPASSWORD`, never in its arguments, as Laravel Go's own
`DB.DumpSchema` already runs it. Pannier compares `pg_dump --version` with the server's major
version first and says what to install. The official image is distroless and has no
`pg_dump`; because Pannier is a static binary, the guide shows a three-line image that copies
it into `postgres:<major>-alpine` for backup jobs.

**Media is included by default**, read through the storage API, so local disks and buckets
work the same. Variants (ADR 0026) are left out; they are made again on demand. `--no-media`
skips the files, for large buckets already protected by versioning; the manifest says so.

**The manifest** says what made the backup and what it holds:

```json
{
  "format": 1,
  "created_at": "2026-12-08T10:15:00Z",
  "pannier_version": "v0.3.0",
  "database": {"driver": "sqlite", "file": "database/pannier.sqlite"},
  "migrations": ["2026_12_07_000010_create_pannier_media_table", "…"],
  "schema": {"fingerprint": "sha256:9c1e…", "collections": {"articles": 412, "pages": 12}},
  "media": {"disk": "public", "included": true, "files": 1311, "bytes": 2183021455}
}
```

`pannier_version` comes from the binary's build information (`(devel)` for a local build).
`migrations` is every migration recorded in the database, Pannier's and the app's. The schema
fingerprint is a hash of the collection tables as the planner sees them plus the item shapes
in `pannier_schema` (ADR 0025); the counts are records per collection. The encryption key is
never included: ~~nothing Pannier stores is encrypted with it~~ (see the note of 2026-12-09
below) passwords are bcrypt and tokens SHA-256, so restoring under another key signs people
out and loses only the mail secrets. A backup that held the key would be a credential.

**Restore checks before it changes anything**, and refuses with the reason when:

1. `format` is newer than this binary knows.
2. The driver differs from the configured database. Moving between SQLite and PostgreSQL is
   a different tool, not a restore.
3. The backup lists migrations this binary does not have: it comes from a newer Pannier or
   app. There is no override; upgrade first.
4. `pannier_version` is newer than the binary's (skipped, with a warning, for `(devel)`).
5. A Pannier process is running (below).
6. A checksum does not match. Restore reads the archive once to verify everything against
   `SHA256SUMS`, then once more to apply it, so it needs a file, not standard input.

An **older** backup is allowed. Restore then lists the pending migrations and, if the
fingerprint differs from the code's models, which collections differ, and tells the operator
to run `migrate` and `pannier:migrate -n`. It never runs them itself, so the planner's own
rules (destructive steps need `--allow-destructive`) still apply. It shows the backup's date,
version and counts and asks for confirmation; `--yes` skips the question.

**Detecting a running server.** A new table, `pannier_processes`, holds one row per running
process: host, PID, kind (`serve`, `queue:work`, `schedule`), start time and last seen. A
Laravel Go tick registered from Pannier's `Register` updates it every 30 seconds in `serve`
and queue workers, and `pannier:publish-due` updates it on each run, since the scheduler runs
no ticks. A clean shutdown deletes the row. Restore refuses while any row was seen in the
last 90 seconds: "Pannier is running on web-1 (serve, PID 412, seen 12 s ago). Stop it first."
This works for both databases and across hosts, which a lock file or a port probe would not.

**Applying it.** Media first, database last, so a failure part-way leaves the old database
with a few extra files at worst (`pannier:media prune`, ADR 0026, removes files no row names).
Files on the disk that the backup lacks are left alone.

- **SQLite** is swapped atomically. The archive's file is written next to the live one and
  checked; the live database is checkpointed so its `-wal` is folded in, moved to
  `pannier.sqlite.before-restore-<time>`, and the restored file is renamed into place. The old
  file stays as the safety copy, and restore prints its path.
- **PostgreSQL** first takes a safety dump of the current database to `storage/backups/`
  (`--no-safety-backup` skips it), then drops the tables in the connection's schema, then runs
  `pg_restore --single-transaction --exit-on-error --no-owner --no-privileges`.

Finally restore deletes the backup's rows from `pannier_processes` and lists schedules
(ADR 0024) whose time has passed, because the scheduler will carry them out on its next run.

**Litestream** gets a guide, `docs/backups.md`, beside the commands: continuous replication of
the SQLite file to S3-compatible storage, as a Compose sidecar sharing the `/data` volume
(the distroless image cannot run it) or as `litestream replicate -exec pannier` on a server;
`litestream restore` before Pannier starts; Pannier already uses WAL mode and a busy timeout
as Litestream needs. It says plainly that Litestream does not copy media, so it pairs with a
bucket as the media disk or with `pannier:backup`, and that it must be stopped during a
`pannier:restore`. For PostgreSQL, the guide points to the provider's point-in-time recovery.

## Alternatives considered

- **SQLite's online backup API.** Same result, but through a driver-specific API, and it does
  not compact. `VACUUM INTO` is one SQL statement.
- **A pure-Go PostgreSQL dump** (pgx `COPY` per table). No external tool, but restore would
  have to rebuild the exact schema from migrations and the planner, which fails whenever the
  code has moved on. A logical export in Pannier's own format is worth having later, for
  moving between SQLite and PostgreSQL, as a separate command.
- **`pg_dump` in the official image.** A Debian base and PostgreSQL client tools for every
  user, tied to one PostgreSQL major version.
- **A database file and a media folder side by side.** Easy to `rsync`, but two things to
  keep together and nowhere to put the manifest.
- **Litestream only.** Continuous and cheap, but no media, no compatibility check, SQLite
  only, and one more process to run.
- **A lock file or a probe of `/up` to find a running server.** Each sees only one host,
  and the lock file only SQLite.

## Consequences

- Every process writes a row every 30 seconds. The same table lets the admin explain an
  overdue schedule (ADR 0024) by showing that no scheduler has run, and can feed
  `pannier doctor` (ideas #5).
- A SQLite backup needs free space for a copy of the database, and the WAL grows while
  `VACUUM INTO` holds its read transaction.
- A SQLite restore is atomic; a PostgreSQL restore is not, which is why it dumps first.
- The heartbeat can only see processes; it cannot stop one from starting during a restore.
  The guide says to stop every process, the scheduler included, first.
- The archive format carries `format`, so a later Pannier can read older backups.

## Questions decided by the owner

The owner accepted the recommended answer to each question below on 2026-12-08, and
may revisit them once the feature is in use.

1. **`pg_dump` and `pg_restore` on `PATH` for PostgreSQL?** Recommended: yes, keeping the
   official image distroless, with the guide's small backup image. A pure-Go export can come
   later as its own command for moving between databases.
2. **One archive, with media included by default?** Recommended: yes, with `--no-media` for
   large buckets. A backup that quietly lacks the files fails at the worst moment.
3. **A heartbeat table to detect running processes?** Recommended: yes. It works across
   hosts and both databases, and it also helps the overdue-schedule warning of ADR 0024.
4. **Restore older backups, refuse newer ones with no override?** Recommended: yes, and
   restore never migrates on its own; the operator runs `migrate` and reviews the plan.

## Note, 2026-12-09: mail secrets are encrypted with the key (ADR 0035)

The mail settings' SMTP password or API key is the first value Pannier stores encrypted with
`APP_KEY` ([ADR 0035](0035-mail-settings-and-delivery.md), section 2). `pannier:backup` copies
`pannier_mail_connections` as it is, so the archive holds the ciphertext and still never the key.
A backup restored under another key loses only those secrets: the Mail page and
`pannier:doctor` say so and ask for them again, and mail is not sent until they are entered.
With the old key in `APP_PREVIOUS_KEYS` they stay readable, and `pannier:reencrypt` moves them
to the new key. Keep the archive and the key apart, as before.

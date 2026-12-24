# Backups

Pannier's data lives in the database (SQLite in the data directory, or PostgreSQL), the
media disk (`storage/app/public/media/` by default, or a bucket) and, on a site with forms,
the forms disk that keeps the files visitors send (`storage/app/private/submissions/` by
default). `pannier:backup` copies all three into one archive while Pannier keeps running, and
`pannier:restore` puts an archive back after checking that this build can read it and
that nothing is running. The design is in
[ADR 0027](adr/0027-backup-and-restore.md).

Do not copy `pannier.sqlite` with `cp` while Pannier runs: a copy taken during a write is
torn, and it misses the `-wal` file that holds the latest changes.

## Making a backup

```sh
go run . pannier:backup               # in app/, or `pannier pannier:backup` with the binary
```

```
Wrote storage/backups/pannier-backup-20261208T101500Z.tar.gz: 412 record(s) in 5 collection(s), 1311 media file(s), 2.0 GiB.
```

The archive is a gzipped tar file, written with mode 0600: it holds password and token
hashes, drafts and every version, so treat it like the database itself. On a site with
forms it also holds **personal data from people outside your organisation**: their answers
and the files they sent, such as CVs and ID documents. Keep archives encrypted at rest
(`--output=- | gpg …`, or a bucket with encryption), only as long as you need them, and
where only the people who may read submissions can reach them. The backup says so when it
holds such files. An erasure made after a backup is applied again when it is restored
(below), but the archive itself still holds the data until it is deleted.

```
pannier-backup-20261208T101500Z.tar.gz
  manifest.json            what made the backup and what it holds
  database/pannier.sqlite   or database/pannier.pgdump (pg_dump's custom format)
  media/0193….jpg …        the media disk's files, without media/variants/
  submissions/<form>/<file> the files visitors sent with forms, from the forms disk
  SHA256SUMS               a SHA-256 of every file above
```

The archive's format is 2 since the forms' files were added; this Pannier still restores
format 1 archives, and an older Pannier refuses a format 2 archive by its number, before it
reads anything else. A form's file is written to the archive under its path,
`submissions/<form id>/<file id>`, two UUIDs; the name the visitor gave it is in the
database only, and never in what the backup prints.

The database is copied whole, except the rows of the log of missing pages
(`pannier_missing_pages`, [seo.md](seo.md#missing-pages)): its table is in the backup,
empty, since the site's traffic fills it again.

| Flag | What it does |
| --- | --- |
| `--output <path>` | A file (a path ending in `.tar.gz`), or a directory that receives a file named by the time. The default is `storage/backups/` under the base path (`/data/storage/backups` in Docker). |
| `--output=-` | Write the archive to standard output, to pipe it to `ssh`, `aws s3 cp -` or `gpg`. Messages go to standard error. Write it with `=`: Laravel Go reads `--output -` as a missing value. |
| `--disk <name>` | Write to a Laravel Go storage disk instead, such as an off-site bucket. `--output` is then a path on that disk. |
| `--keep <n>` | After a successful backup, delete all but the newest `n` backups in the same directory or disk path. Only files named `pannier-backup-<time>.tar.gz` are counted. |
| `--no-media` | Leave the media files out, for a bucket that keeps versions of its own. The manifest says so, and a restore of it leaves the files on the disk alone. |
| `--no-form-files` | Leave out the files visitors sent with forms, for a forms disk backed up on its own. The manifest says so; after a restore of it, a download of a file the disk lacks says the file is not kept. |

On SQLite the database is copied with `VACUUM INTO`, which writes a consistent,
compacted copy while the server keeps reading and writing, then checked with
`PRAGMA quick_check`. It needs free space for one copy of the database, next to the
output. Media files are read through the storage API, so a local disk and a bucket work
the same. Resized images (`media/variants/`) are left out; they are made again on
demand.

The encryption key (`APP_KEY` or the key file) is never in a backup. Passwords are
bcrypt hashes and tokens SHA-256 hashes. What Pannier encrypts with the key is in the
archive as ciphertext: the mail password or API keys saved in the Mail tool
([docs/mail.md](mail.md)), webhooks' addresses, secrets and headers, imported calendars'
addresses, and the secrets of authenticator apps (two-step sign-in). Restoring under
another key signs everyone out and loses these: they have to be entered or set up again,
and nothing else is lost (or put the old key in `APP_PREVIOUS_KEYS` and run
`pannier:reencrypt`). Keep the key with your other secrets and apart from the archives; a
backup that held it would be a credential.

### Every night

Pannier schedules nothing itself. Add a line to your application's schedule, with a
disk for the backups (`config.Filesystems.Disks["backups"]`, an S3 bucket for example):

```go
s.Command("pannier:backup --disk backups --keep 14").Daily()
```

The scheduler must be running (`schedule:work`, or `schedule:run` from cron).

### In Docker

A starter's image ([deploy.md](deploy.md)) keeps its data in `/data`, so a backup lands in the
same volume, and `site` runs any command:

```sh
docker exec <container> site pannier:backup                    # /data/storage/backups
docker exec <container> site pannier:backup --output=- > pannier-backup.tar.gz
```

To restore, `docker exec <container> site restore <file>`, with the site running
([Bringing your content](deploy.md#bringing-your-content)).

With PostgreSQL, add `postgresql18-client` to the image first
([deploy.md](deploy.md#postgresql)). This repository's `compose.yaml` runs the reference app,
whose image has no shell and no `pg_dump`: use the small image under
[PostgreSQL](#postgresql).

Copy the archives off the machine: a backup in the same volume as the database does not
survive the loss of the disk.

## PostgreSQL

On PostgreSQL, `pannier:backup` runs `pg_dump --format=custom --no-owner
--no-privileges`, and `pannier:restore` runs `pg_restore`. Both must be on `PATH`, at
least as new as the server: Pannier compares `pg_dump --version` with the server's
major version first and says what to install. The password goes to them in
`PGPASSWORD`, never in their arguments. `pannier:doctor` checks both tools.

The reference app's image (this repository's `Dockerfile`) is distroless and has no
`pg_dump`. Pannier is a static binary, so a small image puts it next to PostgreSQL's own tools for backup jobs:

```dockerfile
FROM postgres:18-alpine
COPY --from=pannier /usr/local/bin/pannier /usr/local/bin/pannier
USER 65532:65532
ENTRYPOINT ["pannier"]
```

`pannier` is that image (`docker build -t pannier .`); match the `postgres:<major>`
tag to your server. The user is that image's `nonroot`, so files in `/data`
keep their owner. Give the job the same environment as the server (`DATABASE_URL`,
`APP_BASE_PATH=/data`, the disks), then run it with `pannier:backup` as its command.

For point-in-time recovery, use your provider's (or `pg_basebackup` and WAL archiving):
`pannier:backup` takes a snapshot, it does not replace continuous archiving. Use it
alongside, for the media files and for a copy you can restore anywhere.

A restore drops every table and view in the connection's schema and loads the dump
with `pg_restore --single-transaction --exit-on-error`. It is not atomic, so it first
saves the current database to `storage/backups/pannier-before-restore-<time>.pgdump`
(`--no-safety-backup` skips it). The dump is of the whole database, so keep other
applications' tables in another database, not another schema.

## Restoring

1. **Stop everything that uses the database**: every server, every queue worker, the
   scheduler, and Litestream if you use it.
2. Run the restore with the archive's path:

   ```sh
   go run . pannier:restore storage/backups/pannier-backup-20261208T101500Z.tar.gz
   ```

3. Read what it prints, run the migrations it lists, and start Pannier again.

Restore reads the archive twice, once to check it and once to apply it, so it needs a
file, not standard input. Before it changes anything, it refuses, with the reason, when:

- the archive's format is newer than this build reads;
- the backup holds a SQLite database and this installation uses PostgreSQL, or the
  other way round (moving between them is not a restore);
- the backup lists migrations this installation does not know: it comes from a newer
  Pannier or application, and there is no override; upgrade first;
- the backup was made with a newer Pannier (a development build's version is not
  compared; it warns instead);
- the archive holds files sent with forms that its manifest does not list, or a file
  anywhere but `submissions/<form id>/<file id>` (two UUIDs: nothing an archive names can
  write elsewhere), or this site has no forms collection to restore them to;
- a Pannier process is running, on this host or another:
  `Pannier is running on web-1 (serve, PID 412, seen 12 s ago). Stop it first.`;
- a file does not match `SHA256SUMS`, or the archive is not a Pannier backup.

Then it shows the backup's date, version, record counts and media files and asks for
confirmation; `--yes` skips the question (without it, a run with no terminal changes
nothing).

It writes the media files and the forms' files first and the database last, so a failure
part-way leaves the old database with a few extra files at worst. Files on the disks that
the backup lacks are left alone; `pannier:forms prune` deletes a form's file that no
submission names once it is a day old.

- **SQLite** is swapped atomically. The restored file is written next to the live one
  and checked; the live database is checkpointed so its `-wal` is folded in, moved to
  `pannier.sqlite.before-restore-<time>`, and the restored file is renamed into place.
  The old file stays as a safety copy, and restore prints its path. Delete it when you
  are satisfied.
- **PostgreSQL** saves a safety dump, drops the tables and runs `pg_restore`, as above.
  If `pg_restore` fails, it prints the command that loads the safety dump.

Finally it:

- deletes again the form submissions that were erased, deleted or pruned after the
  backup was made, with their files, emails and email log rows, from the audit events it saved,
  and says how many ([forms.md](forms.md#after-a-restore)): a restore must not bring
  back a person's data that was erased on request. Email log rows found only by address
  cannot be found again and go with the log's 30-day retention;
- empties the webhooks' outbox and delivery log and **pauses every webhook**, so a copy
  restored from production never calls production's receivers; check each URL in
  Settings → Webhooks, then resume it ([webhooks.md](webhooks.md#restores-and-copies-of-a-site));
- deletes the rows of running processes that came with the backup;
- lists the migrations that have not run on the restored database, or, if there are
  none, the steps that would bring its collection tables in line with the models. It
  never runs them: run `migrate`, then `pannier:migrate --dry-run` to read the plan and
  `pannier:migrate` to apply it, so the planner's rules (destructive steps need
  `--allow-destructive`) still apply;
- lists the scheduled publishes and unpublishes whose time has passed. The scheduler
  carries them out on its next run; cancel any you do not want before starting it.

An older backup restores into a newer Pannier; a newer one does not restore into an older
Pannier.

### On a new server

Restore compares the backup's migrations with the ones this installation knows: Pannier's
own and those recorded in its database. On an empty database, run `migrate` first (and
`pannier:migrate`), so the database records this build's migrations, then restore. The
tables `migrate` created are replaced by the backup's.

## How restore sees a running Pannier

Every server and queue worker writes a row to `pannier_processes` every 30 seconds (host,
PID, kind, start time, last seen), and removes it when it shuts down cleanly. The
scheduler runs no background ticks, so each run of `pannier:publish-due` updates one row
per host instead. Restore refuses while any row was seen in the last 90 seconds. This
works across hosts and with both databases; a row left by a crash, and the scheduler's, age
out after 90 seconds. `--stopped-here` skips that wait for this machine's own rows: use it
only when every process on it is stopped, as a starter's container does.

The heartbeat sees processes; it cannot stop one from starting during a restore. Stop
the scheduler and any process manager that restarts Pannier before you restore.

## Continuous replication with Litestream

[Litestream](https://litestream.io) streams every change to the SQLite file to
S3-compatible storage, so you lose seconds rather than a day. Pannier already uses WAL
mode and a busy timeout, as Litestream needs.

Litestream does not copy media files. Pair it with a bucket as the media disk (versioning
on), or with a nightly `pannier:backup` for the files.

The official image is distroless and cannot run Litestream inside it, so run it as a
Compose sidecar that shares the `/data` volume:

```yaml
services:
  pannier:
    image: pannier
    volumes:
      - data:/data

  litestream:
    image: litestream/litestream:0.3
    command: replicate
    volumes:
      - data:/data
      - ./litestream.yml:/etc/litestream.yml:ro
    environment:
      LITESTREAM_ACCESS_KEY_ID: ${LITESTREAM_ACCESS_KEY_ID}
      LITESTREAM_SECRET_ACCESS_KEY: ${LITESTREAM_SECRET_ACCESS_KEY}

volumes:
  data:
```

```yaml
# litestream.yml
dbs:
  - path: /data/pannier.sqlite
    replicas:
      - url: s3://my-bucket/pannier
```

On a server without containers, let Litestream start Pannier, so both stop together:

```sh
litestream replicate -exec "pannier serve" /var/lib/pannier/pannier.sqlite s3://my-bucket/pannier
```

To recover, restore the file before Pannier starts:

```sh
litestream restore -o /data/pannier.sqlite s3://my-bucket/pannier
```

Stop Litestream during a `pannier:restore`: it holds the database open, and restore
refuses to swap a file another process is using. After the restore, start it again; it
begins a new generation from the restored file.

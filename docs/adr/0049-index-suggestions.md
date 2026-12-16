# 49. Index suggestions from the lists a server runs

Accepted on 2026-12-14.

## Context

ADR 0048 lets an application index a field with `schema.Indexed`, but someone
has to know which field. Indexing every field would cost disk space and slow
every write, so a suggestion has to come from the queries a site actually
runs. Pannier is a Laravel Go package, and only the application can attach a
listener to every database query. Pannier's store does run every collection
list itself, and it knows each list's collection, sort field and filters
without reading SQL.

## Decision

The store times its own lists. For a list sorted by a field, it times the
query that fetches the page; for a filter, the count and the fetch, which
the filter narrows. It counts these per collection, field and use (sort
or filter). Only filters an index can serve count: `eq`, `in`, `lt`, `lte`,
`gt` and `gte` on a field of the collection itself. A list counts as slow
when its time is at least 20 ms.

The counts live in the running server's memory. They need no table, no
migration and no clean-up, and they start again when the server restarts.
The number of keys is bounded by the collections' fields. `pannier:doctor`
runs in a process of its own and cannot see them.

**Settings → System** shows a Performance section, loaded after the page
like the health checks. It suggests `schema.Indexed` for a field when all
of these hold:

- at least 20 lists used it since the server started, and at least half of
  them were slow;
- the collection has at least 1,000 records;
- the field accepts `schema.Indexed` (ADR 0048) and does not have it;
- the field is not unique, a relation or media, which already have
  indexes, and no index on the table starts with its column.

Each suggestion says how many lists used the field, how many were slow,
their typical time, how many records the collection holds, and what to
change in code. Nothing changes the schema from the admin: the schema is
Go code, and the developer applies the index with `pannier:migrate`.

## Consequences

A server must run for a while before it can suggest anything, and a restart
or a deploy starts the counts again. A site with several servers sees each
server's own counts. Timings include waiting for a busy database, so a
suggestion is a lead to check with the database's query plan, not proof.
Searches, localized fields and filters through relations are not counted;
they need other strategies than a single-column index.

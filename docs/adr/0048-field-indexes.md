# 48. Indexes on application fields

Accepted on 2026-12-14.

## Context

Pannier knows its default sort order, but applications choose other fields to
filter or sort by. The Journal sidebar reads three articles ordered by the
site's publication date. In an SQLite test with 100,000 rows, a date-only
index helped at 25 rows but SQLite still sorted the table at three. Matching
the ID tie-breaker let SQLite read both pages in order.

## Decision

An application opts in with a field option, for example
`schema.DateTime("date", schema.Indexed)`. This leaves the values, their
validation and the public record format unchanged. The option belongs on
top-level sortable scalar columns of multi-record collections. Exclude long
text and localized fields, whose unbounded values or fallback queries need
different strategies. Unique fields, relations and media already have indexes.

The migration planner creates a non-unique index on the field descending
and ID ascending for each working and published table. The first column also
supports equality and range lookups. A reverse scan reverses both columns,
so ascending pages can still need a sort within ties. The order of the
returned records stays the same. SQLite's numeric casts for decimal ranges
and sorts still need their own work.

Use the database catalog to plan additions and removals. Reserve names
derived from the table and field for Pannier's indexes. Retain equivalent
application indexes and only remove the indexes Pannier manages. Changing
this option alone has no effect on stored field shapes, releases or versions.

## Consequences

Sites can preview the change with `pannier:migrate --dry-run` and deploy it
with their normal migrations. Indexes cost disk space and work on writes.
Building one may block writers. Choose fields from actual queries and check
the query plan on the site's database. Arbitrary multi-field keys and partial
indexes remain application migrations.

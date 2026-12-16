# 43. Field and record permissions

Status: Accepted, 2026-12-10. Builds on roles as data ([ADR 0015](0015-roles-are-data.md),
superseding the roles part of [ADR 0010](0010-auth-and-roles.md)), the extension points
([ADR 0016](0016-extension-points.md)), the delivery API and private fields
([ADR 0023](0023-delivery-api.md)), drafts ([ADR 0024](0024-drafts-and-publishing.md)), groups
and blocks ([ADR 0025](0025-repeatable-groups-and-blocks.md)), localisation
([ADR 0029](0029-content-localisation.md)), the local API ([ADR 0030](0030-local-api-and-hooks.md)),
audit and token scopes ([ADR 0031](0031-releases-reviews-and-audit.md)), live preview
([ADR 0032](0032-live-preview-visual-editing-and-variants.md)), accounts
([ADR 0038](0038-accounts.md)), agent tools ([ADR 0039](0039-agent-tools.md)) and editor rules
([ADR 0041](0041-editor-rules.md), whose rule language it reuses). Takes up ADR 0031's paragraph
"Roles: field-level and record-level permissions (Milestone 2)", the consequence of ADR 0015 that
"per-field permissions and record-level rules … are not data yet", the roadmap's "Per-field and
per-record permissions as data", and the simulator of [ideas #7](../ideas.md).

## Context

Roles decide actions per collection: an Editor may update every article, or none. Teams ask for
two finer things, and today an application can do neither without forking the store:

1. **Fields.** "Authors may not change the slug once it is set", "only finance sees the cost
   price", "translators edit text but not prices". Today the only per-field control is the
   developer's `schema.Private`, which hides a field from the Public role and agent tokens and
   from no one else.
2. **Records.** "Contributors write and edit their own posts; editors edit everyone's." Today a
   wrapping `Authorizer` (ADR 0016) cannot do it: `Decide` is asked about a collection, never a
   record, and lists are not filtered by it.

ADR 0031 sketched both (hidden and read-only fields beside `permissions`; "own records" with a
`_created_by` column; record rules as an optional interface with `Filter` and `DecideRecord`;
the simulator afterwards) and asked for a record of their own. This is that record.

### What exists today

Found in the code on 2026-12-10:

- **Roles** (`access.RoleDef`) are rows in `pannier_roles`: `permissions` maps a subject (a
  collection, `*`, `@media`, `@users`, `@roles`, `@audit`, `@mail`, `@submissions[/<form>]`) to
  actions (`read`, `create`, `update`, `delete`, `publish`, `preview`), plus `Locales` limiting
  which content locales a role may write (ADR 0029). `Normalize` **drops unknown actions**.
  `Covers` stops anyone giving a role more than their own. A user has one role; a signed-in
  principal may also do whatever Public allows ("a token never shows less than none").
- **Optional interfaces already have a precedent**: `access.LocaleAuthorizer` adds
  `DecideLocale` beside `Decide`; the store uses it when the authorizer implements it, and
  `access.Scoped` wraps it (`scopedLocale`) so scopes still apply.
- **Token scopes** (`access.Scopes`) narrow a token below its role with the matrix's shape;
  agent scopes hide private fields unless given them (`HidesPrivate`).
- **Hiding fields is one boolean per read.** `store.HidesPrivate(p, decision)` decides it per
  collection; `decisions.allowRead` memoises it per call; `Usable(f, hidePrivate)` makes a
  hidden field fail **exactly like an unknown one** in `filter`, `sort`, `fields`, `expand` and
  search on the title (`store/store.go`, `store/filter.go`, `store/links.go`), so it cannot be
  probed; `omitPrivate` removes private fields and the author keys (`_created_by`,
  `_updated_by`) from records, from version snapshots in `History` and `Activity`, and from
  `GetVersion`/`?at=`. Preview drops private values (`previewValues`).
- **Who created a record is already stored.** Every collection table (working, published,
  localized copies) has `created_by` and `updated_by` since milestone 0 (`store/columns.go`),
  filled on every write as `user:<id>`, `token:<id>` or `system` (`actorRef`), shown as
  `_created_by`; filtering by it is refused ("Records cannot be filtered by _created_by"). It
  records the **actor**, so a record made through a token names the token, not its user, and a
  revoked token's row is deleted (its create version still names its user).
- **Group and block items** carry a stable `_key` (ADR 0025); writes match items by it.
- **Paths that read records**, all through the store: REST and the delivery API; the local API
  (`cms.As`, `cms.Public`, `cms.Site`, `cms.System`); the MCP tools (`agents_tools.go`:
  `describe_content`, `list_records`, `get_record`, `search`, writes, `restore_version`);
  history, versions and `Activity`; the admin's ⌘K search (`internal/adminui/search.go`, title
  only, SQL `LIKE`, no separate index); "Used by" and reverse fields (ADR 0041); `Duplicate`
  (reads the original as the caller, then creates); bulk actions (`internal/adminui/bulk.go`, up
  to 1000); the audit API and export (content versions follow each collection's permissions);
  notifications (re-checked against current permissions, ADR 0042); live preview.
- **Paths outside roles, by design**: backups and `pannier:restore` (server access only, no
  admin download); events and `AfterWrite` hooks receive whole records (in-process code is
  trusted). Webhooks are planned, not built; GraphQL does not exist.

### What others do

Read from each product's public documentation on 2026-12-10.

- **Directus** ([access control](https://directus.com/docs/guides/auth/access-control)).
  Policies attached to roles and users, additive. Per collection and action: all, none or
  custom; custom has **item permissions** as filter rules (`user_created = $CURRENT_USER`), a
  **field list per action**, validation rules and presets. Fields across policies are a union;
  a field allowed by one policy and not another comes back as `null`, so `null` means "empty or
  not allowed".
- **Payload** ([field access](https://payloadcms.com/docs/access-control/fields),
  [collection access](https://payloadcms.com/docs/access-control/collections)). Collection
  `read`, `update` and `delete` functions may return a **query constraint** (a `where`), which
  narrows lists; field access (`create`, `read`, `update`) returns **a boolean only**, no
  constraints. A read-denied field is omitted; a write to a denied field is **silently dropped**.
- **Strapi 5** ([RBAC](https://docs.strapi.io/cms/features/rbac)). Free. The matrix unfolds per
  content type into fields with create, read and update per field; **conditions** per permission,
  built in "Is creator" and "Has same role as creator", custom ones in code. The default Author
  role "manages only their own content". Nobody can grant more than they hold, field and
  condition included.
- **Sanity** ([roles](https://www.sanity.io/docs/user-guides/roles)). Custom roles on Enterprise
  only: **content resources** are GROQ filters over documents, with read, update-and-create or
  publish; user attributes usable in filters; additive. No field-level permissions.

*What Pannier takes:* hidden and read-only per field (Strapi's matrix unfolding, simplified to
three states rather than three actions); "own records" as the first condition (Strapi's "Is
creator"); one constraint used for lists and for single records (Payload's `where`, Directus'
item permissions); nobody grants more than they hold, fields and conditions included (Strapi).
*What it does differently:* a write to a field one may not change is **refused with a reason**,
not dropped (Payload) — as ADR 0041 decided for hidden fields; a hidden field is **absent**, never
`null` (Directus), so `null` keeps one meaning; restrictions are **free and in the core**
(Sanity: Enterprise); and own-only grants are stored so that code which does not know them
refuses rather than allows.

## Decision

Two features on one foundation: a per-call **view** of each collection (which fields are hidden or
read-only, which records are reachable for each action) that every path through the store already
passes. Today's `hidePrivate bool` becomes that view.

| Phase | What | Cost |
| --- | --- | --- |
| 1 | Field rules: `fields` on roles, the field view through every read and write path, the matrix unfolding into fields, reasons | M, about 2 weeks |
| 2 | Own records: the `owner` column and its migration, `:own` grants, the record rule in lists, counts and single records, ownership transfer | M, about 2 weeks |
| 3 | `access.FieldAuthorizer` and `access.RecordAuthorizer` for applications; `pannier:doctor` checks; docs | S, days |
| 4 | "View as" simulator (ideas #7) | M, 1–2 weeks |
| Later | General conditions and user attributes; field rules on token scopes; per-locale field rules | L |

Costs follow `docs/ideas.md` (S = days, M = 1–2 weeks, L = more) and include SQLite and
PostgreSQL tests, the admin (every string through `t()`, axe and keyboard tests), docs, OpenAPI
and golden files.

### 1. Field rules

**Storage.** A role gains `fields`, beside `permissions`, mapping a named collection (never `*`)
to field paths and a state:

```json
{
  "permissions": {"articles": ["read", "create", "update", "delete:own", "publish:own", "preview"]},
  "fields": {
    "articles": {"internal_notes": "hidden", "slug": "read", "sections.caption": "read", "body.quote.source": "hidden"}
  }
}
```

- **Three states**: *editable* (the default, not stored), `read` (read-only: shown, never
  changed by this role) and `hidden` (never read, filtered, sorted, searched or written by this
  role). Not per action as in Strapi and Directus: "may create but not update a field" is the
  only combination the three states miss, and it is better served later by a schema option
  (`schema.SetOnce`) than by role data.
- **Restrictions, not grants.** Field rules only take away from what `permissions` gives; a field
  rule on a collection the role cannot read does nothing. A super role ignores them.
- **Paths**: a top-level field (`slug`); a group's sub-field (`sections.caption`); a block
  type's sub-field (`body.quote.source`, field, block type, sub-field). A rule on a group or
  blocks field covers all its items; a rule on a sub-field covers that sub-field in every item.
  A reverse field (ADR 0041) is a path of its own, and is also hidden whenever the field it
  follows is hidden in the other collection, as for private fields today.
- **Localized fields**: one state for every locale. Which locales a role may *write* stays
  `Locales` (ADR 0029); a per-locale field rule is left for later.
- **Checked when the role is saved** (and when the registry changes, by `pannier:migrate` and
  `pannier:doctor`): unknown paths are refused on save and reported, not dropped, after a schema
  change (a renamed field keeps its rule through the planner's rename step). The title field, a
  slug's source and the tree's parent may be read-only but not hidden. A role that may `create` in
  a collection where a **required field without a default is hidden or read-only** is refused:
  "Editors may create articles but cannot set Code, which is required and has no default. Give
  Code a default, let Editors change it, or take away create."
- **The Public role** may have `hidden` rules (hide a field from the site without code); `read`
  means nothing for it and is refused. `schema.Private` stays as the developer's floor: a private
  field is hidden from Public and agents whatever the roles say.
- **"A token never shows less than none"** stays true: when a principal reads published copies
  and the Public role may read the collection, a field is hidden only if both the role and Public
  hide it. The matrix says so beside the rule ("Anyone can read Cost price on the site, so this
  hides it only from drafts and history").
- **`Covers`** extends: a role covers another only if every field it restricts is at least as
  restricted in the other. A token's role and a role an editor gives or edits follow it, as now.

**The field view.** For each principal and collection a call reaches, the store computes once
(memoised in `decisions`, from the same role row it already reads) a `fieldView`: hidden paths,
read-only paths and the reason for each. It replaces `hidePrivate bool`; `HidesPrivate` and
`Usable` become methods on it, and private fields are one more source of hidden paths. Every
place that checks `Usable` today therefore checks field rules with no new code path.

**Reads leave hidden fields out**, everywhere data leaves Pannier:

| Path | What happens |
| --- | --- |
| REST, delivery API, local API (`cms.As`, `cms.Public`), MCP `get_record` and `list_records` | Hidden paths are **absent** from records (never `null`), inside items too (removed from each item, `_key` kept). `fields=` and `expand` naming a hidden path fail like an unknown field |
| Filters and sorting | A hidden path fails **exactly like a field that does not exist** (same message, same status), at any depth: `filter[author.email]` checks `authors`' rules. Nothing can be learned by filtering |
| ⌘K, `search`, `?search=` | Search reads the title; a hidden title cannot happen (above). Search results are records and go through the view |
| "Used by" and reverse fields | Listed and counted through the target's view and record rule (section 2) |
| History, versions, `?at=`, `Activity`, the audit API and export | Hidden paths are removed from every snapshot **and from `changed`**; a version whose only changes are hidden reads "Changes to fields you cannot see" (numbering stays intact). Compares are made from those snapshots, so a diff never shows a hidden value |
| Duplicating | The copy gets the **default** of every field the role may not change (hidden or read-only), as a new record would; the dialog says which ("Internal notes is not copied"). A role never puts a value into a field it cannot change |
| Live preview | Unsaved hidden values cannot exist; read-only ones are ignored if sent. The site's own templates render what they render (`cms.Site()` is not a role); field rules govern Pannier's data paths, not the site's HTML. Click-to-edit on a hidden field opens nothing; on a read-only field it opens the field read-only |
| Notifications | Titles only, after the record and title are checked through the view (ADR 0042 already re-checks) |
| OpenAPI, TypeScript, Go types, `describe_content` | Unchanged per role: every non-required property may already be absent. `describe_content` and the admin's schema leave hidden fields out and mark read-only ones (`"readOnly": true`, "You may read but not change this") for the caller |
| Backups, restore, events, `AfterWrite` | Not filtered: they are the server and in-process code. Webhooks, when built, deliver as the subscription's principal through the view; their ADR says so |

**Writes refuse changes to fields one may not change.** After the input is merged with the stored
record and before validation (the order of AGENTS.md: permission → validate → database checks →
write → version):

- A value for a **read-only** path that differs from the stored one is refused with a 403 and the
  reason ("The Author role may read Slug but not change it."). Sending the stored value back is
  fine, so a client that GETs and PATCHes the whole record works.
- A value for a **hidden** path is refused the same way, including `null`; the store keeps the
  stored value. On create, both take their defaults.
- **Items**: hidden sub-fields are kept by `_key`: an item sent without them keeps its stored
  values; a new item gets defaults. Removing an item that holds hidden values is allowed (the
  role may change the list; history keeps it). Reordering is allowed.
- **Validation** runs on the merged record, so a required field the role cannot see is satisfied
  by its stored value; on create the role check above makes it satisfiable.
- **Editor rules (ADR 0041)**: clearing on save must not clear a field the role may not change.
  A write by which a hidden or read-only field would be cleared by a `When` rule is refused:
  "Changing Type would clear Internal code, which the Author role may not change." A rule on a
  field the role sees may name a field it cannot see; the admin is sent the rule's **result**
  for that part (the hidden value cannot change in this form), not the value. This tells the
  editor one bit (whether the hidden field matches), which the form shows anyway; the matrix
  warns when it happens.
- **Restoring a version** restores what the role may change and keeps the current value of the
  rest, and says so ("Slug and Internal notes were not restored: the Author role may not change
  them."). Refusing the whole restore was weighed; it would leave such roles with no restore at
  all.
- Unique checks still say "already used" for a value held in a field or record the caller cannot
  see, without naming the record. That is one bit, as today for an unreadable collection.

**The editor.** Hidden fields are not in the form (nor their tab, section or card if empty).
Read-only fields are shown with the normal input disabled (`aria-readonly`, not `disabled`, so
screen readers still read the value), a lock icon, and the reason as its description
(`aria-describedby`), not only on hover. The table leaves hidden columns out of the column menu
and the filter menu.

### 2. Own records

**Grants.** Each of `read`, `update`, `delete`, `publish` and `preview` may be given for **all**
records (as now) or **own** records only, written as the action with `:own`:

```json
"permissions": {"articles": ["read", "create", "update:own", "delete:own", "preview:own"]}
```

- **Stored inside `permissions` so it fails closed.** `RoleDef.Allows(Update, "articles")` is
  false for `update:own`, and an older Pannier (or any code path not yet taught) drops or ignores
  `update:own` and refuses. A separate `own` key would fail open: code that knows `permissions`
  but not `own` would allow every record. `Normalize` keeps one of `update` and `update:own`
  (the wider wins). `*` may hold `:own` grants; a single collection may not (refused on save),
  nor `@media`, `@users` or the other `@` subjects.
- `create` has no `:own`: a record one creates is one's own.
- **The Public role** never holds `:own` (a guest owns nothing).
- **Token scopes** may narrow `update` to `update:own`, with the same shape; never the reverse.
- **`Covers`**: `update` covers `update:own`, not the other way round.

**Owner, not creator.** A new system column, `owner` (shown as `_owner`), on every collection's
working, published and localized tables, holding `user:<id>` or null:

- **Why not `created_by`**: it names the actor (a token, an agent, the system) and is a fact of
  history. Ownership must be a *user* (a token acts for its user; an agent token too), and must be
  transferable without rewriting who made the record.
- **Set on create** to the principal's user (a token's user); null for `system` and `cms.System`
  writes (seeders, imports, which can name an owner with `store.CreateOptions.Owner`).
- **Migration**, by the planner like any column (one step per table, shown by `--dry-run`):
  `owner` from `created_by` for `user:` values; for `token:` values, the token's user from
  `pannier_tokens`, or from the token's create version when the token was revoked; null for
  `system` or an unknown token. `--dry-run` counts each. An index on `owner` (working and
  published tables).
- **Not part of content**: `owner` is in snapshots (so history shows transfers) but **restoring
  a version keeps the current owner**, as it keeps `created_by`. Duplicating sets the copy's owner
  to the caller.
- **Shown** to principals that see the author keys (`schema.AuthorKeys` gains it: hidden from
  guests, the Public role and agents without private fields). **Filterable** with `eq`, `ne`,
  `in`, `nin` and `null`, and `me` as a value (`filter[_owner]=me`), giving the admin a "Mine"
  view. Sortable: no.

**The record rule.** An own grant is a rule in ADR 0041's language over the system field:
`{"field": "_owner", "op": "eq", "value": "$me"}`, with `$me` the principal's user. The store
uses it **two ways from the one value**:

- **Lists, counts, pagination**: compiled to an indexed `WHERE owner = ?` added to the query and
  to its count, so `total`, pages and cursors only ever see reachable records. A rule never runs
  per row in Go.
- **One record**: evaluated on the stored record with the Go evaluator (`schema/rules.go`) inside
  the write's transaction, before the change.

This is ADR 0031's `Filter` and `DecideRecord` as one value, so the two cannot disagree, and the
same shape later carries general conditions (`region eq $user.region`) without a new interface.

**What each own grant does:**

| Grant | Effect |
| --- | --- |
| `read:own` | Lists, counts, search, ⌘K, "Used by", reverse fields and `Activity` show only own records. `GET` of another's record is a **404**, as for a record that does not exist. History of another's record: 404 |
| `preview:own` | In a drafts collection: working copies and history of own records only; published copies follow `read`. The Contributor pattern: `read` + `preview:own` + `update:own` |
| `update:own`, `delete:own`, `publish:own` | The record must be the caller's; otherwise a 403 with the reason: "The Author role may change only articles they own; Grace Hopper owns this one." (403, since the caller may read it.) Bulk actions skip such records and report them, as they skip records that fail today |
| `update` (all) | Also allows **changing the owner** (`_owner` in input). With `update:own` only, `_owner` is read-only, so nobody gives a record away into someone else's list or takes one |

**Drafts and publishing.** Publish, unpublish and schedule check `publish` against the working
copy's owner (the published copy has the same owner; publishing copies the column). A schedule
runs as its author at the due time, so a schedule set by someone who no longer owns the record
fails through ADR 0024's failure path, with a reason. Releases (ADR 0031, not built) check each
item when the release is published.

**Relations to records one cannot reach.** The relation's value is part of a record the caller
may read, so the **ID stays**; `expand` returns the ID unexpanded for unreachable targets, with
no title (as for a target in an unreadable collection, but per item). The admin shows "A record
you cannot open". Pickers list reachable records only. A page tree (ADR 0040) shows an unreachable
parent as a placeholder so children keep their place.

**Ownership when a user leaves (ADR 0038).**

- **Deactivating** keeps ownership (reactivation restores everything). Users gains **Transfer
  records…** on a user's menu, for whoever may update users: pick a new owner (or nobody); every
  record moves in one changeset with a version per record (`changed: ["_owner"]`), then a single
  audit event `records.transferred` with the count. The new owner's role need not hold `:own`
  grants; the transfer requires `update` (all) on each collection, and records outside it are
  listed and left.
- **Deleting** a user asks first, in the same dialog: transfer to someone, or leave the records
  with no owner (reachable then only by roles with all-record grants). Never silently.
- `pannier:user --transfer-records <to>` for scripts.

### 3. The public API

Field rules and own grants live in role data, so the default `Policy` handles them. Applications
(ADR 0016) get two optional interfaces, following `LocaleAuthorizer`:

```go
// FieldAuthorizer restricts fields beyond the roles. Restrictions only add up.
type FieldAuthorizer interface {
    DecideFields(ctx context.Context, p Principal, subject string) FieldRules
}

// RecordAuthorizer narrows an action to some records. The rule uses
// schema's rule language over the record's fields and system fields; nil
// means every record. It is consulted when Decide allows the action, and
// when Decide refuses it but the role holds the action :own.
type RecordAuthorizer interface {
    DecideRecords(ctx context.Context, p Principal, action Action, subject string) (*schema.Rule, Decision)
}
```

- **Additive and safe to forget.** `Authorizer.Decide` does not change. The store always applies
  the **roles'** field rules and record rules from the `Policy`, whatever authorizer an
  application installs, and **also** applies those of an application authorizer that implements
  the new interfaces (both must allow). An application that wraps the authorizer with an
  `AuthorizerFunc` therefore cannot switch off what an administrator set in the matrix. Today's
  hand-written "own records" wrappers keep working.
- **`access` imports `schema`** for the rule type; neither imports the HTTP layer, so the
  architecture test still holds.
- `access.Scoped` forwards both interfaces (one internal wrapper that type-asserts each optional
  interface, instead of one wrapper type per combination).
- `store.Store.View(ctx, p, collection)` returns the field view and record rules, for code
  outside the store (a future GraphQL layer), replacing the advice to pair `HidesPrivate` with
  `Store.Can`.
- An application's record rule may only name fields that are filterable (checked on first use,
  a 500 with a clear log line rather than a silent full scan).

### 4. Reasons, the audit log and the simulator

- **Reasons** (ideas #7). Each hidden or read-only path and each own grant carries a message
  through `i18n.M` naming the role: "The Translator role may read Price but not change it.",
  "The Author role may delete only articles they own.". The admin shows them where the control
  is (the lock, the disabled Delete button with its description). Refusals in the API carry them
  in English as today. A hidden field gets **no** reason anywhere a reader would see it; it is
  simply not there.
- **Audit.** Role changes are versions of `pannier_roles` already; `fields` and the `:own` grants
  are in the snapshot, so the role's history shows "Slug: read-only for Author". Transfers are
  versions on each record plus one audit event. Refused field and record writes are not audit
  events, like other refusals of content (only `@users`, `@roles` and `@audit` refusals are,
  ADR 0031); they are logged at debug level.
- **"View as"** (phase 4). On Roles and on a user's menu, for full-access administrators and
  anyone with `@roles` `update`: pick a user (or role), then a collection, and see the matrix as
  it applies to them, every field's state and every record rule, each with its reason; then
  "Open as Ada", a read-only browse of the content as that user would see it (lists, a record,
  its history), made with that user's view and **no writes**, under a banner, ending with one
  click, recorded as an audit event `access.simulated`. It needs nothing new in the store: it is
  a principal built from the user, read-only.

### 5. The admin's roles matrix

- **Own or all.** For collections, the cells of Read, Update, Delete, Publish and Read drafts
  become a three-way choice: none, own, all. A native `select` per cell (keyboard and screen
  readers for free), labelled "Update articles", showing a check, "Own" or nothing in the read
  view. Create and the `@` subjects keep checkboxes.
- **Fields unfold.** A collection's row gets a disclosure button "Fields" with a count of
  restricted fields ("Fields, 3 limited"), opening a sub-table: one row per field in form order,
  groups and blocks indented with their sub-fields, a radio group per row (Editable, Read-only,
  Hidden). Hidden is disabled with its reason for the title, slug source and tree parent. The
  `*` row has no fields; a collection inheriting from `*` gets its own row as soon as a field
  rule is set.
- **Warnings beside the rule**, not a modal: a required field without a default on a role that
  creates; a field the Public role can read; a field named by a `When` rule on a visible field.
- Every string through `t()`; the matrix's tests extend the existing axe and keyboard checks
  (`make test-e2e`).

### 6. Performance

- **Field rules** cost nothing per row: the view is computed once per collection per call from
  the role row already read, and leaving keys out of a map is what `omitPrivate` does today.
  Items are walked only when a sub-field rule exists.
- **Own records** add one indexed equality to lists, counts, reverse-field grouped queries and
  "Used by", on both databases. Lists already sort by an indexed column; with `owner = ?` the
  planner uses either index. A composite `(owner, updated_at)` index is added only if the
  PostgreSQL benchmark (100k rows, 1k owners, sort by `-_updated_at`) shows a plan worse than
  the unrestricted list by more than 2×. `Activity` for a `read:own` role filters versions by a
  subquery on the reachable IDs, bounded by its `limit`.
- **No per-row Go checks in lists**, ever: a record rule that cannot be compiled to SQL is
  refused (section 3), which is the limit general conditions must respect later.

## Phases and tests

| Phase | Builds | Tests |
| --- | --- | --- |
| 1 | `RoleDef.Fields`, its normalisation, save-time checks and `Covers`; `pannier_roles.fields`; the field view replacing `hidePrivate`; reads, filters, sorts, `fields`, `expand`, history, `changed`, `Activity`, audit export, duplicate, restore, preview, `describe_content`, the editor's read-only inputs; the matrix's field rows; `docs/permissions.md` | Per path in the table of section 1, on SQLite and PostgreSQL: a hidden field absent (inside items too), and filtering, sorting, `fields` and `expand` on it answering exactly like an unknown field (golden error bodies compared); read-only write refused, same value accepted; hidden sub-fields kept by `_key`; a required hidden field passes on update and the role is refused on save without a default; clearing by a `When` rule refused; restore partial with its message; Public plus role hiding; `Covers` with fields; axe and keyboard on the matrix and the read-only inputs |
| 2 | `:own` grants, `owner` column and migration with dry-run counts, `_owner` filters and `me`, the record rule in lists, counts, single reads and writes, publish and schedules, "Used by", reverse fields, ⌘K, bulk, `expand` of unreachable targets, Transfer records, the delete dialog, `pannier:user --transfer-records` | `read:own` 404s and counts; pagination totals equal reachable rows; `update:own` 403 with reason; `_owner` read-only under own grants; migration from `user:`, `token:` (live and revoked) and `system`; `Normalize` and an unknown `update:own` failing closed; a schedule after transfer fails with reason; a published and a working copy agree on owner; query plans use the index (both databases) |
| 3 | `FieldAuthorizer`, `RecordAuthorizer`, `Store.View`, the combined `Scoped` wrapper, doctor checks (rules naming fields that no longer exist; records with no owner in collections with own grants) | An `AuthorizerFunc` wrapper cannot remove a role's field or record rule; an application rule adds to them; golden public API listing |
| 4 | "View as", "Open as", `access.simulated` | Read-only: every write route refused while simulating; the reasons match the real refusals for the same user |

## Alternatives considered

- **Field permissions per action** (Strapi, Directus: create, read and update per field). More
  combinations, a matrix three times as wide, and "can see but only set on create" is rare;
  three states cover the asks we have, and `schema.SetOnce` can cover the rest.
- **Drop writes to fields one may not change** (Payload). Fewer errors, but a client never learns
  why its value did not stick; ADR 0041 refused this for hidden fields already.
- **Return hidden fields as `null`** (Directus). Keeps a fixed shape, but `null` would mean both
  "empty" and "not allowed", and a client could not tell a cleared value from a hidden one.
- **Field rules in code only** (Payload's booleans). Developers can, but administrators cannot,
  and the brief wants roles as data (ADR 0015).
- **Own grants in a separate `own` key.** Easier to read, but fails open in any code (or older
  binary) that knows `permissions` and not `own`.
- **`created_by` as the owner.** No new column, but it names tokens and the system, and changing
  it to transfer ownership would rewrite history.
- **Two methods, `Filter` and `DecideRecord`** (ADR 0031's sketch). Flexible, but an application
  can make them disagree, so a record appears in a list and then refuses to open, or worse,
  opens and is missing from the list. One rule serves both.
- **General conditions now** (Directus' filters, Sanity's GROQ, user attributes). Most powerful,
  but needs a rule-to-SQL compiler for every operator and kind, variables on users, and a UI to
  write them: L, and "own" covers the common ask.
- **Hide unreachable records' IDs inside relations.** Leaks less, but changes the value of a
  record the caller may read and would make a PATCH of that relation lose the hidden IDs.

## Consequences

- Public API added: `RoleDef.Fields`, the `:own` action forms, `access.FieldAuthorizer`,
  `access.RecordAuthorizer`, `access.FieldRules`, `store.Store.View`, `_owner` and its filters,
  `store.CreateOptions.Owner`. `access` imports `schema`.
- A storage change: `owner` on every collection table, and `fields` on `pannier_roles`, both
  through the planner and migrations. Downgrading past this release leaves `:own` grants refused
  (safe) and field rules ignored (unsafe); the release notes say so.
- Every path that serves records must use the field view; a path added later that bypasses the
  store would leak. The architecture test and the table in section 1 (kept in
  `docs/permissions.md`) are the guard, and each new path's ADR names its row.
- ADR 0031's sketch is replaced by this record; dated notes go on ADR 0015 (its consequence about
  per-field and record rules), ADR 0031 (the paragraph on roles), ADR 0038 (transfer on
  deactivate and delete) and ADR 0039 (agents see `readOnly` and leave hidden fields out), when
  this record is accepted.
- Webhooks, CSV export of tables (ideas #32) and any search index must read through the view;
  their ADRs inherit that requirement.

## Questions for the owner

1. **Three field states per role (editable, read-only, hidden), not per action?** Recommended:
   yes. Alternative: create, read and update per field (Strapi, Directus).
2. **Writes to read-only or hidden fields refused with a 403 and a reason; the stored value sent
   back unchanged accepted?** Recommended: yes. Alternative: drop silently (Payload).
3. **Hidden fields absent from reads (never `null`), and filtering, sorting or naming them
   answered exactly like an unknown field?** Recommended: yes.
4. **History: hidden values out of snapshots and `changed`, versions kept with "Changes to fields
   you cannot see"; restore partial with a message rather than refused?** Recommended: yes.
5. **Duplicating gives fields the role may not change their defaults, with a note in the dialog?**
   Recommended: yes. Alternative: copy them server-side.
6. **Title, slug source and tree parent may be read-only but never hidden; a role that creates may
   not hide a required field without a default?** Recommended: yes.
7. **Editor rules (ADR 0041): a write whose `When` rule would clear a field the role may not change
   is refused; a visible field's rule may depend on a hidden one, the admin being sent the
   result?** Recommended: yes. Alternative: refuse such rule and role combinations on save.
8. **Own grants stored as `update:own` (and `read:own`, `delete:own`, `publish:own`,
   `preview:own`) inside `permissions`, so unknown code refuses?** Recommended: yes. Alternative:
   a separate `own` key.
9. **A new `owner` column (a user, transferable), filled from `created_by` and tokens' users,
   rather than reusing `created_by`?** Recommended: yes.
10. **Another's record under `read:own` is a 404; under `update:own` (with read) a 403 with the
    owner's name?** Recommended: yes.
11. **Relations keep IDs of records one cannot reach, unexpanded and shown as "A record you cannot
    open"?** Recommended: yes.
12. **Ownership: kept on deactivation with a "Transfer records…" action; deleting a user asks to
    transfer or leave without owner; changing `_owner` needs `update` on all records?**
    Recommended: yes.
13. **One record rule in ADR 0041's language, compiled to SQL for lists and evaluated in Go for one
    record, instead of ADR 0031's `Filter` and `DecideRecord`?** Recommended: yes.
14. **Roles' field and record rules always applied, whatever authorizer an application installs;
    application interfaces only add restrictions?** Recommended: yes.
15. **"A token never shows less than none" kept for fields: in published reads, a field is hidden
    only if both the role and Public hide it?** Recommended: yes, with the matrix warning.
16. **Order?** Recommended: phase 1 (fields), then 2 (own records), then 3 (interfaces), all in
    Milestone 2; the simulator (4) after, before general conditions. General conditions, user
    attributes, field rules on token scopes and per-locale field rules each get their own ADR
    later.

## Owner's decision, 2026-12-10

Accepted with the recommendation of every question above. Phase 1 (field rules) starts now;
own records, the interfaces for applications and the simulator follow in that order. The
"Note when accepted" lines this record lists under Consequences are written into ADRs 0015,
0031, 0038 and 0039 as each phase is built.

## Note, 2026-12-10: phase 1 built

Phase 1 (field rules) is built as decided. Where this record left a detail open, the
build took the choice it leans towards; these are for the owner to review:

1. **How the store gets the roles.** `store.WithRoles(func(ctx) (access.Policy, error))`
   gives the store the roles whose field rules it applies (Pannier passes
   `accounts.LoadPolicy`); a store without it uses its authorizer when that is an
   `access.Policy`. This is what "the store always applies the roles' field rules from the
   Policy, whatever authorizer an application installs" needs before phase 3's
   `FieldAuthorizer`. `access.Policy.FieldsFor` decides which rules apply (the role's, or
   Public's for a read through Public, softened for published reads).
2. **Public API added in phase 1:** `access.FieldState` (`FieldReadOnly`, `FieldHidden`),
   `access.FieldRules` (with `State(path)`), `RoleDef.Fields`, `store.WithRoles`,
   `Store.FieldRulesFor` (the rules for a writer, used by the editor and `describe_content`
   until phase 3's `Store.View`), `Store.CheckRoleFields` (the save-time checks),
   `Store.RestoreVersion` and `store.Restored` (which fields a restore kept),
   `store.NeverHidden` and `store.RequiredWithoutDefault`. `store.HidesPrivate` and
   `store.Usable` keep their signatures and still speak of private fields only; the
   store's own checks use the field view.
3. **Storage:** `pannier_roles.fields`, a nullable JSON column filled with `{}` for existing
   roles (migration `2026_12_10_000500_add_fields_to_pannier_roles`). The role's snapshot
   holds `fields` only when it has some, so roles without rules keep their history as it
   was.
4. **Hidden fields the site shows anyway.** Under "a token never shows less than none", a
   field the role hides is shown in published reads when Public reads it. A client that
   GETs such a record and PATCHes it back sends the field; refusing that would break the
   GET-then-PATCH promise. So a write may send back the **stored** value of a hidden field
   that published reads show (it is no secret), as for a read-only field; any other value,
   and any value for a field hidden everywhere, is refused. A field hidden in published
   reads too is never compared, so writes cannot be used to guess it.
5. **Paths:** one level of items (a group's sub-field, a block type's sub-field). A rule
   on a deeper path is refused as unknown. A filter or `expand` names a sub-field without
   its block type; it fails as unknown when any block type with that sub-field hides it.
6. **Renamed fields** keep their rules without rewriting role data: the view applies a
   rule on a field's `RenamedFrom` name to the field. Reporting rules that name fields no
   longer there is phase 3's doctor check.
7. **Write results.** What a create, update, restore, publish or duplicate returns leaves
   out what the writer's role hides, as a read would (a copy of the record, so hooks still
   get it whole).
8. **Duplicate** has no dialog in the admin; its menu item's hint says which read-only
   fields are not copied ("Not copied: Slug. …"). Hidden fields are not named.
9. **Comments** about a hidden field, or a hidden sub-field of an item, are left out of
   the thread list and cannot be started; replying to one by its ID still works for whoever
   knows it (they cannot be listed).
10. **Removing a translation** that holds a value of a locked localized field is refused,
    since it would change that field.
11. **The `When` refusal** reads "This change would clear Internal code, which the Author
    role may not change." without naming the field whose change triggers the rule, which
    the store does not track.
12. **`pannier:role`** and `seed.json` do not take field rules yet; they keep a role's rules
    when they update it. The admin's Roles page and `accounts.RoleInput.Fields` set them.
13. **Preview and ⌘K**: ⌘K searches titles, which are never hidden, so it needed
    no change; live preview ignores unsaved values for read-only and hidden fields.

The "Note when accepted" lines went into ADRs 0015, 0031 and 0039; ADR 0038's (transfer on
deactivate and delete) belongs to phase 2.

The owner accepted the phase 1 decisions above on 2026-12-10, and phase 2 (own records)
starts next.

## Note, 2026-12-10: phase 2 built

Phase 2 (own records) is built as decided. Where this record left a detail open, the build
took the choice it leans towards; these are for the owner to review:

1. **The column is `_owner`, not `owner`.** A collection may have a field called `owner`
   (the store's own tests had one), and field names start with a letter, so the leading
   underscore keeps the system column apart, as `_published_version` does. The record key
   is `_owner` as decided, and so is the key in version snapshots.
2. **Working and published tables only**, not the locales tables: those hold one locale's
   values of the same record, and a record has one owner. Both copies always agree: publish
   copies the column, and a change of owner writes both.
3. **No `store.CreateOptions.Owner`.** `_owner` in a create's input does the same for the
   system and for any role that may update every record, so there is one way, the API's,
   and no new type. Anyone else's `_owner` on create is refused unless it is themselves.
4. **Public API added in phase 2:** `access.Own`, `access.Owned`, `access.OwnActions`,
   `access.OwnSuffix`, `access.Reach` (`ReachNone`, `ReachOwn`, `ReachAll`),
   `access.RoleDef.Reaches`, `access.Scopes.Reaches`, `access.Policy.DecideOwn`,
   `access.OwnRefusal`, `access.Owns`, `access.OwnerRef`, `access.OwnerID`,
   `access.Principal.User` (the user a token acts for); `schema.OwnerKey` (now in
   `SystemFields`, `SystemColumns` and `AuthorKeys`); `store.OwnRule`, `store.Me`,
   `Store.Reach`, `Store.Reaches`, `Store.CanRecord`, `Store.Unreachable`,
   `Store.TransferRecords`, `Store.OwnedRecords`, `store.Transfer`; `version.Match.Within`
   and `version.RecentWithin`; `audit.RecordsTransferred`; `pannier.Meta.Owner`;
   `_owner` in OpenAPI, TypeScript and the Go types.
5. **Where an own grant comes from.** When the authorizer refuses an action, the store
   asks the roles (`store.WithRoles`, as for field rules) through `access.Policy.DecideOwn`,
   whatever authorizer an application installs: phase 3's "consulted when Decide refuses it
   but the role holds the action :own", ahead of `RecordAuthorizer`. A token's scopes
   narrow it as they narrow everything (`update` to `update:own`, never the reverse).
6. **A save that changes content and the owner** appends two versions, the content's and
   then one whose only change is `_owner`, in one changeset; a transfer is always a version
   of its own, as the decision asked.
7. **Restoring a deleted record** makes it the restorer's, as it makes them `_created_by`;
   restoring a version of a record that exists keeps its owner.
8. **Activity, the audit log and its export** for a role that reads only its own records
   show the versions of the records it owns now, by a subquery on their IDs. Versions of
   deleted records are left out of those lists (the owner is no longer in a table); the
   history of one deleted record is still found through the owner its last version holds.
9. **Notifications** narrow per record: a collection a person reads only their own records
   of shows the items about those records (a subquery, as for Activity); mentions, replies
   and failed schedules are written only to people who reach that record.
10. **`describe_content`** says `"own"` where a token may act on its user's records only,
    beside `true` and the reason for a "no"; the tools are offered when any collection is
    reachable at all.
11. **Relations.** `expand` leaves an unreachable target's ID as a string; a many-to-many
    field with one becomes a list of records and IDs. A link (ADR 0040) to an unreachable
    record resolves to nothing, with no `_state`, as for an unreadable collection. The
    admin titles such a relation "A record you cannot open"; its Open button still shows,
    and leads to a 404.
12. **Single collections** cannot hold own grants (refused when a role is saved, with the
    other checks of `Store.CheckRoleFields`): their one record belongs to nobody in
    particular. The matrix does not offer Own there, nor for the Public role.
13. **A write to a record one cannot read** (`read:own` with `update:own`) is a 404, not
    a 403 naming the owner: section 2 gives the 403 "since the caller may read it", and
    naming the owner of a record the caller may not see would tell them it exists.
14. **Order of checks.** The own check is the first thing a write's transaction does with
    the stored record, before validation and hooks: permission → validate → database checks
    → write → `version.Append`.
15. **The admin with Read drafts (own).** The admin reads one collection either as working
    copies or as published copies. For the Contributor pattern (`read`, `preview:own`,
    `update:own`) it reads working copies, so the table lists the role's own records only,
    not everyone's published ones; a record of someone else's opens as its published copy,
    read-only, with the reason. A table that mixes one's working copies with everyone's
    published copies was left for later.
16. **Not built in this phase:** the tree view's placeholder for an unreachable parent
    (section 2, "A page tree shows an unreachable parent as a placeholder"); how the tree
    view shows such a page now was not checked. Per-locale ownership was never planned.

**Performance** (section 6), measured with `BenchmarkOwnList` (`store/owner_bench_test.go`,
run only with `-bench`) on PostgreSQL 18 in Docker on an Apple M4 Pro: 100,000 posts, 1,000
owners, one of them holding half of the posts, sorted by `-_updated_at`, 25 to a page, three
runs of 200 each:

| List | Time per call |
| --- | --- |
| Every record (Editor) | 8.8–8.9 ms |
| Every record, page 41 | 11.4–12.7 ms |
| Own records, a typical owner (50 posts) | 0.32–0.36 ms |
| Own records, page 2 | 0.31–0.42 ms |
| Own records, the owner of 50,000 posts | 7.8–8.8 ms |
| Own records, that owner, page 41 | 9.5–10.9 ms |

Own lists are at most as slow as the unrestricted list (0.9× for the owner of half the
rows), well inside the 2× of section 6, so the composite `(owner, updated_at)` index was
not added. The query plans use the index on `_owner` on both databases (a test checks it).

The "Note when accepted" line for ADR 0038 (ownership on deactivate and delete) is written
with this phase.

The owner accepted the phase 2 decisions above on 2026-12-10.

## Note, 2026-12-10: phase 2 follow-ups

Three items the phase 2 note left open are built, with the choices below for the owner to
review.

1. **No Open button for a record one cannot reach** (question 11; note 11 above). The
   editor's document props gain `unreachable`: the IDs of related records that exist but
   the reader cannot open, and `collection:id` for links. Relation, many-to-many and link
   fields, and a redirect's page, show "A record you cannot open" with a lock where the
   Open button was; the lock is not a control, so the keyboard passes it by, and the
   title says the rest. In a many-to-many list the item is text, not a link. "Used by"
   and reverse-field cards never list such a record: both already go through the
   reader's record rule (section 2's table). The admin hid a reverse card altogether
   when its collection was read for own records only (it asked `Can`, not `Reach`); the
   card now shows with the reader's own records, as the table does.
2. **Mentions per record.** The mention picker asked whether each person may comment on
   the collection; it now asks of this record (`Store.MayComment`: the collection's
   comments, and the record when the person reaches only their own), and its route
   names the record (`/admin/collections/{collection}/{id}/mentions`). The notifications
   already asked per record (note 9). A mention of someone who cannot read the document,
   sent by an API client, is **kept in the text and dropped from the notifications**,
   not refused: that is the rule ADR 0031 and ADR 0042 already apply to a person who
   cannot read the collection, and refusing would make editing an old comment fail when
   someone mentioned in it has since lost access. Nobody is told; a reply in that thread
   tells them nothing either.
3. **The page tree's placeholder.** Before this, a page whose parent the reader could
   not reach was **not shown in the tree at all**: the top level lists pages without a
   parent, and the parent that holds it was never listed (it was in the table). Child
   counts also counted every page, so a page could say "3 pages inside" and open on one.
   As section 2 decided ("shows an unreachable parent as a placeholder so children keep
   their place"), the tree now lists a placeholder for each record the reader cannot
   open that has records of theirs somewhere under it, under its own parent, so a
   chain of unreachable parents is a chain of placeholders (`store.TreeNode.Unreachable`,
   found by walking up from the parents of the reader's records, one query per level).
   A placeholder has no title, path or status; the admin names it "A page you cannot
   open" and says "Pages of yours are inside it". It opens and closes like any page
   (Enter too, since there is nothing to open), but cannot be opened, moved, dragged
   onto, chosen in the Move dialog or used for Add inside. Placeholders come first under
   their parent; paging counts them. Children are counted as the reader sees them. The
   alternative, showing such a page at the top level with a note, was not taken: it
   would put the page at a place it does not have, and moving it from there would mean
   something else than it shows.

Found and fixed on the way, each with a test:

- A collection read for own records only was missing from the admin's sidebar (it asked
  `Can`); it is listed now.
- A role with Read drafts (own) opening someone else's published record of a localized
  collection got a 404: the locale panel read the working copies (`draft`, not
  `draftOf`).
- A tree collection without a site route could not be listed once a page had a parent:
  breadcrumbs asked for `_url`. Not about own records, but met here.

**Not done:** the editor's breadcrumbs (`Store.Place`) still leave out an ancestor the
reader cannot open rather than showing it as a placeholder; and a contributor can put a
page under an unreachable parent only through a prefilled parent (`prefill[parent]`), since
the parent picker lists reachable pages only, as section 2 says pickers do.

## Note, 2026-12-10: phase 3 built

Phase 3 (rules of applications) is built as section 3 decides. Where this record left a
detail open, the build took the choice it leans towards; these are for the owner to review:

1. **Who is asked.** Every principal but the system (`cms.System()`, seeders, commands),
   super roles included: an application that wants its rule to spare administrators says
   so in its own code. `DecideRecords` is asked for the actions that have an own form
   (read, update, delete, publish, preview), never for create or approve, and only once the
   action is allowed (by `Decide`, or by an own grant).
2. **Decisions.** A refusing `Decision` refuses the action on every record, with its
   reason. An allowing one carries the reason a record outside the rule is refused with:
   a 404 when the principal may not read that record, else a 403 with that reason, as for
   own records. Without a reason, "This site's own rules do not let you update this
   record." `access.Unrestricted` is the decision for "every record".
3. **Field reasons.** `DecideFields` returns `FieldRules` only (its signature is the one
   decided), so a field the application locks reads "This site's own rules let you read
   Date but not change it." (and "… do not let you change …" for a hidden one). Where the
   role restricts a path at least as much, the role's reason is shown. Rules add up to
   the most restricted state per path (`access.MergeFields`).
4. **"A token never shows less than none"** holds for application rules too: in a read
   of published copies, a field the application hides from the principal but not from
   the guest principal, in a collection the Public role reads, is read-only rather than
   hidden. The store asks `DecideFields` for `access.GuestPrincipal()` to know.
5. **Compiling a record rule.** Each comparison becomes `id IN (SELECT id FROM <table>
   WHERE <the filter's condition>)`, made by the same code as `filter[...]`, and `and`,
   `or` and `not` combine them (`not` as `NOT IN`). So the rule means exactly what the same
   filter means, on both databases and in relations, own rules included. A rule may name
   the collection's filterable fields and `id` and `_owner`; `"$me"` is the principal's
   owner reference, and matches nothing for a principal who owns nothing.
6. **Checked on every use, not cached.** The rule is compiled without running it each time
   the store decides (cheap, no query); one that cannot be compiled fails the call with an
   error naming the field and operator, logged with the collection and action. The ADR's
   "checked on first use" would need a cache keyed by the rule's value; nothing measured
   called for one.
7. **One record** is checked with the Go evaluator over the record's fields, `id` and
   `_owner`, as section 2 decides. Two places that checked a partial record now ask SQL:
   the page tree's placeholders (which records of a chunk the rule reaches) and the
   history of a deleted record (its last snapshot, whole).
8. **Webhooks** check the application's read rule on the version the event is about; a
   change to a record outside it sends nothing.
9. **Public API added:** `access.FieldAuthorizer`, `access.RecordAuthorizer`,
   `access.Unrestricted`, `access.MergeFields`; `store.Store.View`, `store.View`,
   `store.FieldLimit`, `store.RecordReach`. `access.Scoped` now always implements both
   interfaces, forwarding the wrapped authorizer's rules or none (one wrapper type, as
   decided); Pannier's own wrapper that leaves locales to the roles forwards them too.
   `store.Store.Reach` keeps its meaning (the owner reference of an own grant, "" otherwise);
   an application's rule is in `Store.View`.
10. **Doctor.** A `permissions` section: field rules naming a collection or field that is
    gone, or that the collection refuses now (as saving the role would), and the count of
    records without an owner in each collection where a role reaches only its own. A field
    rule on a renamed field's old name still applies while `RenamedFrom` names it (phase 1,
    note 6) but is reported all the same, so it is set again on the new name before the
    rename is forgotten.
11. **The reference app** has an example (`app/content/rules.go`): the Columnist role may
    read an article's date but not change it.
12. **Not done:** the phase table's "golden public API listing": the repository has no
    golden file of the public API to extend. The tests check the interfaces through
    `access.Scoped` instead.

Found and fixed on the way, with a test: a role that may change only its own records of a
collection with localized fields found every input disabled on its own records, because
the language panel asked `Can(update)` (every record) instead of `Reach`.

## Note, 2026-12-10: phase 4 built

Phase 4 ("View as") is built as section 4 and the phase table decide. The choices made
while building it, for the owner to review:

1. **Who.** Full-access administrators only, not also "anyone with `@roles` update" as
   section 4 says: viewing the admin as someone shows their records and drafts, which
   `@roles` alone does not give. Never on oneself.
2. **Users, not roles.** Section 4 says "pick a user (or role)". Only users can be opened
   as, since own records, reviews and the sidebar depend on who someone is; on Roles,
   **View as…** picks a person, with the selected role's people first.
3. **Two steps.** **View as…** (on Roles, and on a user's menu on Users) opens the
   person's access, explained: each collection's read, create, update, delete, publish and
   read drafts as all, own, some (an application's rule) or no records, the fields they
   may not change, and the admin's tools, each with the reason the person sees. **Open as
   Ada** then shows the admin as Ada sees it.
4. **How.** The session holds whom the administrator views as; each admin request is then
   made as that user (the request's user is replaced after Pannier's own checks, so the
   sign-in checks and the interface language stay the administrator's). Nothing new in
   the store, as decided.
5. **Read-only by refusal, not by hiding controls.** The pages show what Ada would see,
   enabled buttons included; every request that could change anything is refused with
   "You are viewing the admin as Ada, so nothing can be changed." Three POST routes that
   only work something out for the editor (the search preview, a page's path, where
   publishing moves pages) go through, with signing out and stopping. A test sends every
   other admin write route.
6. **Not shown while viewing:** Ada's account page (tokens, passkeys, sign-ins), her
   notifications (the bell is left out) and exports (which are audited as whoever runs
   them). A GET of those goes home with a message.
7. **Audit.** One event when viewing starts, `access.simulated` (actor: the
   administrator; subject: the user; `title` and `role`). Stopping is not recorded.
8. **Routes.** `GET /admin/view-as/{id}` (the access page), `POST /admin/view-as/{id}`
   (open as) and `POST /admin/view-as/stop`; not under `/admin/users/{id}`, whose
   patterns clash with `/admin/users/invites/{invite}`.
9. **Deactivated users and service accounts** can be viewed as: their access is what a
   token of theirs, or a reactivation, would get.

The "Note when accepted" lines for phases 3 and 4 are written into ADRs 0016 (the new
optional interfaces), 0031 (`access.simulated`), 0039 (application rules in the agent
tools) and 0045 (application rules in webhooks).

The owner accepted the phases 3 and 4 decisions above on 2026-12-10, including application rules applying to administrators and "View as" for full-access administrators only.


## Note, 2026-12-10: own grants and the field ceiling (security review)

`RoleDef.Covers` compared field rules only on collections the other role reached with a
whole-collection action; a role with only own grants ("read:own", "update:own") was not
checked, so a user whose role hides a field could make a token with an own-only role that
shows it. The check now asks `Reaches(action, subject) > ReachNone` for every action, own
grants included. Every caller uses `Covers`: tokens when made and on every request,
assigning roles, invites (when sent and when accepted), and creating or editing roles. A
read through a release is not a published read for field rules: its pinned saves are not
on the site yet, so the Public role's softening does not apply.

## Note, 2026-12-10: "View as" records the administrator (security review)

A security review found that a request made while viewing as a user recorded audit events
as that user: opening a form's submissions wrote `submission.listed` and
`submission.viewed` with the viewed user as the actor, so the log said they read what they
never opened. The fix is in the audit log rather than in each page: the "View as" step puts
the administrator and the viewed user in the request's context, and `audit.Record` rewrites
any event recorded as the viewed user to the administrator, with `viewing_as` (the user's
name) and `viewing_as_id` in its data. Every event a GET can record while viewing is
covered, including ones added later. The once-an-hour check of submission reads asks for
the administrator too, so it still records once.

## Note, 2026-12-14 on list performance

Section 6 assumed the sort columns were indexed. Collection tables had an index
on `_owner` but lacked indexes on `created_at` and `updated_at`. The planner now
adds those two indexes to working and published tables, except for single documents.
The query still orders ties by ID and counts all records the reader can reach.

With the same 100,000-post fixture, the median time for the first 25 records
sorted by `-_updated_at` changed as follows. Each cell compares three runs before
and after on an Apple M4 Pro, with 25 calls per run on in-memory SQLite and 40
on PostgreSQL 18 in Docker.

| Reader | SQLite | PostgreSQL |
| --- | --- | --- |
| Editor, all records | 31.38 → 0.15 ms | 7.18 → 2.19 ms |
| Owner of 50 records | 0.12 → 0.12 ms | 0.36 → 0.37 ms |
| Owner of 50,000 records | 32.88 → 32.63 ms | 6.84 → 2.57 ms |

PostgreSQL still meets the 2× target in section 6. SQLite still sorts a large
owner's records separately. The new indexes cost space and work on writes.

## Note, 2026-12-15: "View as" is a read-only mode (accepted)

A fresh-eyes UX review found "View as" hard to trust: the banner said nothing could be
changed while Edit dashboard, Add block, More actions and the Publish button stayed, the
live preview failed in red with the refusal, and a page the person may not see showed a
bare 403 page without the banner, so the way out was gone. This replaces decision 5,
"read-only by refusal, not by hiding controls", with the rule the admin uses for modes
(compare, ADR 0024's note of 2026-12-15): a mode hides what does not belong to it, and its
way out is always visible.

- **Write actions are hidden**, not refused on click: the editor's save bar, publishing,
  Duplicate and Delete in More actions, restoring a version, Add block and the outline's
  editing, a list's New and bulk actions, and Edit dashboard. The form is read-only; fields
  the person may not change keep their lock and reason, so their access still shows.
  The server still refuses every write route, as before.
- **The live preview goes through** (`preview.open`, `preview.save`): it reads the record
  as the person and keeps the editor's values for its own token only, in the cache, never
  in the store, like the three routes that only work something out for the form.
- **Error pages keep the banner** and **Stop viewing**, and every error page offers "Back
  to the last page" (the last admin page that opened in the tab) beside the home link.

The owner accepted this on 2026-12-15, replacing decision 5.

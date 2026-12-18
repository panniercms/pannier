# Permissions

Roles decide who may do what. A role is data, edited in the admin under **Roles**
([ADR 0015](adr/0015-roles-are-data.md)): for each collection, and for the media library,
users, roles, the audit log, mail, review workflows and form submissions, it grants
actions (read, create, update, delete, publish, read drafts, approve). **Approve** counts
towards the approvals a review workflow's stage needs, in collections with drafts
([workflows.md](workflows.md)); it has no own form, and only full access holds it until
someone gives it. **Workflows** (`@workflows`) takes read and update, and so does
**Webhooks** (`@webhooks`, [webhooks.md](webhooks.md)), which decides where the site's
data goes, and **Calendar sync** (`@calendars`, [calendar-sync.md](calendar-sync.md)), whose
feeds send records to whoever holds their address: none is covered by every collection
(`*`), and Public never holds them.
data goes, and **Jobs** (`@jobs`, [background.md](background.md#the-jobs-tool)), which shows,
retries and cancels the site's background work: none is covered by every collection (`*`),
and Public never holds them; full access includes them.
**Actions** are the application's record actions ([applications.md](applications.md#record-actions)):
`@actions` for every action and `@actions/<ID>` for one, with the one permission **Run**;
every collection does not cover them either, and Public never holds them. A user has one role; a token has its user's role
or a narrower one, and may be narrowed further by scopes
([ADR 0031](adr/0031-releases-reviews-and-audit.md)). A signed-in principal may also do
whatever the Public role allows: sending a token never shows less than sending none.

A role can also **require two-step sign-in** of its people: off for every role unless
someone turns it on, in Roles or with `pannier:role <name> --require-second-factor`. It
decides how people sign in, not what they may do, and API tokens are not affected; see
[security/two-step-sign-in.md](security/two-step-sign-in.md#requiring-it-for-a-role).

This page covers what roles can say about single **fields** and about single **records**
("own records") ([ADR 0043](adr/0043-field-and-record-permissions.md), phases 1 and 2).

## Field rules

Per role, each field of a collection is one of:

| State | Reads | Writes |
| --- | --- | --- |
| **Editable** (the default) | Shown | Allowed |
| **Read-only** | Shown | Refused when the value changes; the stored value sent back is accepted |
| **Hidden** | Left out everywhere, as if the field did not exist | Refused, `null` included |

Field rules only take away from what the role's permissions give: a rule on a collection
the role cannot read does nothing, and a role with full access ignores them. One state
holds for every content locale; which locales a role may write stays the role's
**Content languages** ([localisation.md](localisation.md)).

In the admin, open a role and press **Fields** on a collection's row of the matrix. The
row unfolds into the collection's fields in form order, with the sub-fields of groups and
block types indented under them, each with **Editable**, **Read-only** and **Hidden**.
The button counts the restricted fields ("Fields, 3 limited").

Stored, a role's rules sit beside its permissions:

```json
{
  "permissions": {"articles": ["read", "create", "update", "publish", "preview"]},
  "fields": {
    "articles": {"internal_notes": "hidden", "slug": "read", "sections.caption": "read", "body.quote.source": "hidden"}
  }
}
```

A path is a top-level field (`slug`), a group's sub-field (`sections.caption`), or a
block type's sub-field (`body.quote.source`: field, block type, sub-field). A rule on a
group or blocks field covers every item; a rule on a sub-field covers it in every item.
A reverse field ([rules.md](rules.md)) is a path of its own, and is also hidden whenever
the field it follows is hidden in the other collection. A field renamed with
`schema.RenamedFrom` keeps its rules.

### What saving a role checks

- Every rule names a collection and one of its fields.
- The title, a slug's source and a tree's parent may be read-only, never hidden: they
  name, link and place records.
- A role that may create records may not lock (read-only or hidden) a field that is
  required and has no default: "Editors may create articles but cannot set Code, which is
  required and has no default. Give Code a default, let Editors change it, or take away
  create." A required sub-field counts for a role that may create or update.
- The Public role never writes, so its rules are hidden or nothing.
- Nobody can give or edit a role that allows more than their own, fields included: a
  role that hides a field covers only roles that restrict it at least as much, on every
  collection the other role reaches, through own grants ("read:own") too. The same
  rule bounds tokens, invites, and new roles.

The matrix warns beside a rule, without refusing it, when the Public role reads the
field anyway (see below), when a required field without a default is locked, and when a
`When` rule of a field the role sees names the hidden one (the form shows whether the
hidden value matches).

### The Public role and published reads

A token never shows less than none: when a principal reads **published** records (or a
collection without drafts) and the Public role reads the collection too, a field is
hidden only when the principal's role **and** Public both hide it. Drafts, history and
reads through a release (whose pinned saves are not published yet) follow the role
alone. The matrix says so beside such a rule: "Anyone can read Cost
price on the site, so this hides it only from drafts and history." For the same reason,
a write that sends back the stored value of such a field is accepted, as for a read-only
one; any other value is refused.

`schema.Private` stays the developer's floor: a private field is hidden from guests, from
anyone who reads the collection only through Public, and from agent tokens that were not
given it, whatever the roles say.

## Where the rules apply

Every path through the store applies them with one per-call view of each collection, so
a path cannot forget them. Backups, `pannier:restore`, events and `AfterWrite` hooks are
not filtered: they are the server and in-process code.

| Path | What happens |
| --- | --- |
| REST, delivery API, local API (`cms.As`, `cms.Public`), MCP `get_record` and `list_records` | Hidden fields are **absent** (never `null`), inside items too (removed from each item, `_key` kept). What a write returns leaves them out as well |
| Filters, sorting, `fields`, `expand` | A hidden field answers **exactly like a field that does not exist** (same status, same message), at any depth: `filter[author.email]` checks `authors`' rules |
| ⌘K, `search`, `?search=` | Search reads the title, which is never hidden; results go through the view |
| "Used by" and reverse fields | A reference through a hidden field does not count |
| History, versions, `?at=`, Activity, the audit API and export | Hidden values are removed from every snapshot and from `changed`; a version whose only changes were hidden keeps its number and reads "Changes to fields you cannot see" |
| Duplicating | The copy gets the default of every field the role may not change; the Duplicate action says which read-only fields are not copied |
| Restoring a version | Restores what the role may change and keeps the current value of the rest: "Slug was not restored: the Author role may not change it." (the admin's message, and `not_restored` from the MCP tool) |
| Live preview | Unsaved values of read-only or hidden fields are not laid over the record |
| Comments | A conversation about a hidden field (or a sub-field of an item) is left out, and cannot be started |
| `describe_content` and the admin's editor | Hidden fields are left out; read-only ones are marked (`"readOnly": true`) and shown locked |
| OpenAPI, TypeScript, Go types | Unchanged per role: every non-required property may already be absent |
| AI in the editor ([docs/ai.md](ai.md)) | Translate sends only fields the role may read and change, and Alt text a record's title only when the role may read it; Shorten, Rewrite and Fix spelling work only on a field the role may change, and Search engine fields sends a title and text only when the role may read them and fills only the search fields it may change; the `ai` cause of a version names no field the reader's role hides |

## Writes

After the input is merged with the stored record, and before validation, hooks and the
write, a write that would change a field the role may not change is refused with a 403
and the reason ("The Author role may read Slug but not change it."):

- A **read-only** value that differs from the stored one is refused. Sending the stored
  value back is fine, so a client that GETs and PATCHes the whole record works.
- Any value for a **hidden** field is refused, including `null`. On create, both take
  their defaults (a slug is still made from its source).
- **Items**: an item sent without its hidden sub-fields keeps their stored values, matched
  by `_key`; a new item gets defaults. Removing and reordering items are allowed.
- Validation runs on the merged record, so a required field the role cannot see is
  satisfied by its stored value.
- **Editor rules** ([rules.md](rules.md)): a write whose `When` rule would clear a field the
  role may not change is refused: "This change would clear Internal code, which the Author
  role may not change."
- Removing a translation (`DELETE …?locale=`) that holds values of a locked localized field
  is refused.
- A unique value held in a field or record the caller cannot see still answers "already
  used", without naming the record.

Refused field writes are not audit events, like other refusals of content.

## In the editor

Hidden fields are not in the form, nor their tab, section or card when nothing else is
in it, nor in the table's column and filter menus. Read-only fields show their value in
the normal input, read-only (`aria-readonly`, so screen readers still read it and it stays
in the tab order; inputs that are not text are disabled), with a lock and the reason as
the input's description. The form never sends them when it saves.

## Own records

Read, update, delete, publish and read drafts can each be given for **all** records of a
collection, or for the records the user **owns** only. Create has no own form: a record
you create is yours. The Contributor pattern is Read (all), Edit (own), Delete (own) and
Read drafts (own): everyone's posts can be read, only one's own changed.

In the admin's roles matrix, those five cells of a collection (and of "Every collection")
are a choice of **None**, **Own** and **All**. What "Every collection" gives a collection
cannot be taken away on its row. The matrix warns beside a row when an action reaches
further than Read ("Edit reaches further than Read for Articles: this role would change
records it cannot find"). The Public role owns nothing, and a single collection's one
record belongs to nobody in particular, so neither offers Own. A token's scopes may narrow
Edit to Edit (own), never the other way round.

Stored, an own grant is the action with `:own`, inside `permissions`:

```json
{"permissions": {"articles": ["read", "create", "update:own", "delete:own", "preview:own"]}}
```

so code that does not know the form refuses: an older Pannier, or an application's
`Authorizer` that checks `update`, sees no `update` and says no. Normalising keeps the
wider of `update` and `update:own`.

### Who owns a record

Every record has an owner, `_owner`: a user (`"user:<id>"`) or nobody (`null`). It is
not who created it (`_created_by`, which can be a token, an agent or the system, and
never changes): a record made through a token or an agent token is owned by the token's
user, and ownership can be handed on.

- **Creating** makes the record the creator's. The system (seeders, imports,
  `cms.System()`) owns nothing; it, and any role that may edit every record, may set
  `_owner` on create.
- **Changing the owner** needs Edit on **every** record of the collection. Under Edit
  (own), `_owner` is read-only: sending it back unchanged is fine, a new value is refused,
  so nobody gives a record away into someone else's list or takes one. A change of owner
  is a version of its own (`changed: ["_owner"]`); the working and published copies always
  agree. **Restoring** a version keeps the current owner.
- **Duplicating** makes the copy the caller's.
- **Filtering**: `filter[_owner]=me` (the admin's **Mine** button above the table),
  `filter[_owner]=<user id>`, `[ne]`, `[in]`, `[nin]` and `[null]=true`. `_owner` cannot be
  sorted by. Like `_created_by`, it is left out for guests, for tokens that read only
  through the Public role, and for agent tokens without private fields.
- **Upgrading** fills `_owner` from `created_by`: a user's records are theirs; a token's
  are its user's (a revoked token's user is read from the version that created it); the
  system's and an unknown token's have none. `pannier:migrate --dry-run` counts each kind.

### What an own grant does

| Grant | Effect |
| --- | --- |
| Read (own) | Lists, counts, pages, search, ⌘K, "Used by", reverse fields and Activity show only one's own records. Someone else's record, its history and its versions are a **404**, as for a record that does not exist |
| Read drafts (own) | Working copies and history of one's own records only; published copies follow Read |
| Edit, Delete, Publish (own) | Someone else's record is refused with a **403** naming the owner, since it can be read: "The Contributor role may update only posts they own; Grace Hopper owns this one." (With Read (own) too, it cannot be read, so it is a **404**.) Bulk actions skip such records and say why |
| Edit (all) | Also allows changing the owner |

A **schedule** runs as whoever set it, when it is due: a schedule set by someone who no
longer owns the record fails, with the reason. **Notifications** are never about a record
the person cannot read; for a collection they read only their own records of, they see
the items about those. **Comments** follow Read drafts (own): the mention picker offers
only people who can read this very record, and nobody who cannot is told of a mention or
a reply (a mention of them stays in the text).

**In the admin**, the editor shows a record's owner in the details rail, as a picker for
roles that may edit every record, and the table has **Mine**, where owners mean
something: on a collection with drafts (My drafts lists the drafts one owns), and on one
where some role holds an own grant (directly or on every collection). Elsewhere, such as a
guesthouse's bookings, neither shows; the store still keeps each record's owner, so giving
a role an own grant later shows them as they were. Edit, Delete and Publish are offered on one's own records
and refused with the owner's name on the others'. A role with Read drafts (own) works in
working copies: its table lists its own records (Mine), and someone else's record opens as
its published copy, read-only, saying why.

**Relations to records you cannot reach** keep their IDs: the relation is part of a
record you may read. `expand` leaves such an ID as it is (a string, where reachable
targets are objects), and the editor shows it as "A record you cannot open", with a lock
where its Open button would be (relation, many-to-many and link fields). Pickers list
reachable records only. A filter through a relation (`filter[author.name]=…`) only matches
reachable targets.

**A page tree** shows a page whose parent you cannot reach under a placeholder, "A page
you cannot open", so the page keeps its place: the placeholder has no title, address or
status, cannot be opened or moved and takes no page, but opens and closes like any other.
A placeholder is shown only where some of your pages are under it.

One rule decides all of this: `{"field": "_owner", "op": "eq", "value": "$me"}`, in the
language of editor rules ([rules.md](rules.md)). Lists, counts and pages get it as an
indexed SQL condition (`WHERE _owner = ?`), never a per-row check; a single record is
checked with the rule evaluator inside the write's transaction. The two cannot disagree.

### When someone leaves

- **Deactivating** a user keeps their records theirs: reactivating restores everything.
- **Transfer records…** on a user's menu (for whoever may change the user) gives every
  record they own to someone else, or to nobody. Each collection's records move only when
  you may edit all of them; the rest stay and are counted. Each record gets a version, and
  the transfer is one changeset and one audit event, `records.transferred`.
- **Deleting** a user who owns records asks first, in the same dialog: give the records to
  someone, or leave them without an owner (then only roles that reach every record can
  open them). It is never decided silently.
- `pannier:user ada@example.com --transfer-records grace@example.com` (or `nobody`) does
  the same from the command line.

## For developers

- `access.RoleDef.Fields` (`map[string]access.FieldRules`) holds the rules;
  `access.FieldRules.State(path)` gives a path's state, its list's rule included.
- `store.WithRoles` gives the store the roles whose rules it applies; Pannier passes the
  roles stored in the database, so an application's own `Authorizer` cannot switch them
  off.
- `store.Store.FieldRulesFor` returns the rules for a principal writing a collection;
  `store.Store.CheckRoleFields` checks a role as saving it does; `store.Store.RestoreVersion`
  says which fields a restore kept.
- `access.Own(access.Update)` is `"update:own"`; `access.Owned` reads it back.
  `access.RoleDef.Reaches` and `access.Scopes.Reaches` say how far an action reaches
  (`access.ReachNone`, `ReachOwn`, `ReachAll`); `access.Policy.DecideOwn` allows an own
  grant that `Decide` refuses. `access.Principal.User` is the user a token acts for, and
  `access.Owns(p)` the owner reference a principal's records get.
- `store.Store.Reach` returns a decision and the owner the records it reaches must have
  ("" for all); `store.Store.Reaches` and `store.Store.CanRecord` decide for one record;
  `store.Store.TransferRecords` and `store.Store.OwnedRecords` move and count a user's
  records; `store.OwnRule` is the record rule.
- `store.Store.View(ctx, p, collection)` returns everything above for one principal and
  collection: the fields it may not change (`View.Fields`, each with its state, its reason,
  and whether the role or the application decided it) and what each action reaches
  (`View.Records`: none, own or all, and an application's rule). Code that serves records
  outside the store uses it rather than pairing `store.HidesPrivate` with `Store.Can`.

### Rules of your own: `FieldAuthorizer` and `RecordAuthorizer`

An application's authorizer (`pannier.Config.Authorization`, [ADR 0016](adr/0016-extension-points.md))
may implement two optional interfaces, as it may implement `access.LocaleAuthorizer`:

```go
// FieldAuthorizer restricts fields beyond the roles.
type FieldAuthorizer interface {
    DecideFields(ctx context.Context, p access.Principal, subject string) access.FieldRules
}

// RecordAuthorizer narrows an action to some records.
type RecordAuthorizer interface {
    DecideRecords(ctx context.Context, p access.Principal, action access.Action, subject string) (*schema.Rule, access.Decision)
}
```

They **only ever add restrictions**. The store always applies the roles' field rules and own
grants, whatever authorizer you install, and then yours: a field is as restricted as the
most restricted of the two says, and a record must satisfy both the own rule and yours. An
`AuthorizerFunc` that allows everything cannot switch off what an administrator set in the
matrix.

```go
// SiteRules: columnists may not change an article's date, and editors read
// only published-status articles.
type SiteRules struct{ access.Authorizer }

func (SiteRules) DecideFields(_ context.Context, p access.Principal, subject string) access.FieldRules {
    if subject == "articles" && p.Role == "columnist" {
        return access.FieldRules{"date": access.FieldReadOnly}
    }
    return nil
}

func (SiteRules) DecideRecords(_ context.Context, p access.Principal, action access.Action, subject string) (*schema.Rule, access.Decision) {
    if subject == "articles" && p.Role == "editor" && action == access.Read {
        return schema.Eq("status", "published"), access.Allow(i18n.M("Editors read published articles only."))
    }
    return nil, access.Unrestricted
}

pannier.Config{Authorization: func(roles access.Authorizer) access.Authorizer { return SiteRules{roles} }}
```

- **Fields**: the paths and states of `RoleDef.Fields`. They apply on every path the
  roles' rules apply: REST, the delivery API, the local API, the agents' tools, webhooks,
  history, filters and sorting (a hidden field answers like one that does not exist), and
  the editor, which says why: "This site's own rules let you read Date but not change it."
  In a read of published copies a field you hide that guests may read is read-only rather
  than hidden, as for the roles ("a token never shows less than none"), unless you hide it
  from the guest principal too.
- **Records**: a rule in the language of editor rules ([rules.md](rules.md)) over the
  record's fields and `id` and `_owner` (`"$me"` is the principal's user as an owner
  reference); nil means every record. It is asked for read, update, delete, publish and
  preview, when `Decide` allows the action or the role holds it `:own`. A refusing
  `Decision` refuses the action on every record, with its reason. Lists, counts and
  pages get the rule as SQL conditions built by the filters' own code, so the rule and the
  same `filter[...]` agree; one record is checked with the rule evaluator. A record outside
  the rule is a 404 when you may not read it, otherwise a 403 with your decision's reason
  (or "This site's own rules do not let you update this record.").
- **Only filterable fields**: a rule naming a field records cannot be filtered by (rich
  text, a group, an unknown field), or an operator the field does not take, fails the call
  with an error that names it and a log line, never a silent full scan.
- **Never the system**: `cms.System()`, seeders and `pannier:` commands are not asked.
- `access.Scoped` forwards both interfaces, so tokens' scopes and your rules combine;
  `access.Unrestricted` is the "every record" decision.

`pannier:doctor` reports field rules that name collections or fields that are no longer
there (they restrict nothing until set again on the field's new name), and records with no
owner in a collection where a role reaches only its own records.

## View as

A full-access administrator can see what anyone else may do, and why, and then the admin as
they see it ([ADR 0043](adr/0043-field-and-record-permissions.md), section 4).

- **View as…** is on Roles (pick a person) and on a user's menu on Users. It opens the
  person's **access**: for each collection, which records each action reaches (all, own,
  some, none) with the reason, the fields they may not change with the reason, and the
  admin's tools. The reasons are the ones the person sees themselves where something is
  locked, from the same code.
- **Open as Ada** shows the admin as Ada sees it: her navigation, lists, records, read-only
  and hidden fields, own records and reviews. A banner on every page says so, with **Stop
  viewing as Ada**, also on a page she may not open, which offers the way back to the last
  page.
- **Read-only, as a mode.** Nothing that would change anything is shown: no save bar or
  publishing, no Duplicate or Delete, no Add block, no New or bulk actions in lists, no
  Edit dashboard. The form is read; the fields she may not change keep their lock and
  reason. Every request that changes anything is refused anyway ("You are viewing the
  admin as Ada, so nothing can be changed."), whatever her role allows; only signing out,
  stopping, the live preview, and the editor's search preview, page path and publishing
  moves (which read or work something out and save nothing) go through. You never act as
  her.
- **No secrets.** Her account page (tokens, passkeys, sign-ins), her notifications and
  exports are not shown; passwords, token values and webhook secrets are never shown to
  anyone anyway. The interface stays in your language.
- **Recorded.** Opening the admin as someone is an audit event, `access.simulated`, with you
  as the actor and the person as the subject.
- Only full-access administrators may use it, and not on themselves. Losing full access
  ends it on the next request.

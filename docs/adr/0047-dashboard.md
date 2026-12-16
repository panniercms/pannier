# 47. A dashboard people arrange

Status: Accepted, 2026-12-11, with the storage and the phase 2 API sketch. Builds on the admin's
identity and Home ([ADR 0022](0022-admin-identity.md)), roles as data
([ADR 0015](0015-roles-are-data.md)), the audit log
([ADR 0031](0031-releases-reviews-and-audit.md)) and admin languages
([ADR 0036](0036-admin-languages.md)).

## Context

Home was one fixed page: a greeting, then nine cards in a fixed order (Continue where you left
off, Content activity, Coming up, Publishing pipeline, Needs attention, Top contributors, Media
library, Recent activity, Collections). All their figures came in one Inertia prop
(`dashboard`), counted by one function; a card the reader had nothing to see in was left out by
hand in the page. A writer who only cares about their drafts saw the same page as an
administrator watching the media library, and a site had no way to put "The style guide is
here" in front of everyone.

## The owner's decisions (2026-12-11)

1. **Who customizes: each person, plus an admin default.** Someone with the right permission
   sets the site's default layout; each person can rearrange, resize, add and remove widgets
   for themselves, and **Reset to default**. The layout lives on the server, so it follows the
   person across browsers. A default per role was left for this ADR to decide (below).
2. **Editing: an Edit dashboard mode with preset sizes.** Widgets sit in a responsive grid;
   each has a size of small, medium, wide or full. In edit mode a widget is moved by dragging
   it, or with the keyboard (focus it, then Alt with an arrow key, or the Move earlier and Move
   later buttons), each move said in a live region. Its size is picked from its list, it can be
   removed, and widgets are added from a gallery with each widget's name and description.
   **Done** saves; **Cancel** discards. No free resizing.
3. **Widgets: built-in now, a developer API next.** Today's cards become widgets, with a few
   new ones: Latest in a collection, My drafts, Waiting for my review, Scheduled (merged with
   Coming up if fitting), Quick create, and Note. A widget has an ID, a title, a description,
   the sizes it takes, optional settings and a permission rule; a widget someone may not see
   is never shown or offered. Each widget loads its own data, so one that fails shows an error
   card and the rest of the page loads. The developer API is phase 2, sketched below.

## Decision

### Widgets and the registry

`internal/dashboard` holds a `Registry` of `Widget`s. A widget is:

| Field | Meaning |
| --- | --- |
| `ID` | `activity`, `latest`, …; lowercase letters, digits and dashes. Phase 2 IDs have a prefix and a dot (`shop.orders`). |
| `Title`, `Description` | `i18n.Message`s, rendered in the reader's language in the gallery. |
| `Sizes`, `Size` | the sizes it takes, and the one it takes when added. |
| `Multiple` | whether a layout may hold it more than once (a list, a note). |
| `Settings` | per placement: `choice` (with options for the reader), `number` (min, max), `text` (max length, multiline), `link` (http, https or a path). |
| `Allowed(ctx, principal, settings)` | whether the reader may see it; nil for everyone signed in. |
| `Load(ctx, principal, settings)` | its data. |

The built-in widgets are registered in `internal/adminui/widgets.go`, where their loaders can use
the store and the request. The core package does not import the HTTP layer.

| Widget | Sizes (default first in bold) | Who sees it | Data |
| --- | --- | --- | --- |
| Continue where you left off | medium, wide, **full** | everyone | from the browser, as before |
| Content activity | medium, **wide**, full | everyone (counts only what they may read) | one grouped query |
| Coming up | **small**, medium, wide | preview on a collection with drafts | two queries, titles per collection |
| Publishing pipeline | **small**, medium, wide | preview on a collection with drafts | one query per such collection |
| Needs attention | **small**, medium, wide | everyone | shares the pipeline and media figures |
| Top contributors | **small**, medium, wide | everyone | one grouped query |
| Media library | **small**, medium | read on `@media` | one query |
| Recent activity | medium, **wide**, full | everyone | `Store.Activity` |
| Collections | **small**, medium, wide | everyone | the page's `collections` prop |
| Latest in a collection | **small**, medium, wide; many | read on the chosen collection | one `Store.List` |
| My drafts | **small**, medium, wide | a person who may preview a collection with drafts | one `Store.List` per such collection (`_owner = me`, status draft or changed) |
| Waiting for my review | **small**, medium, wide | approve in a collection with a workflow | `Store.WaitingReviews`, as My reviews |
| Quick create | small, **medium**, wide, full | create in a collection | the registry |
| Note | **small**, medium, wide, full; many | everyone | its settings, shown as plain text |

**Scheduled is Coming up.** Coming up already lists what is scheduled to be published or
unpublished, soonest first, with the schedules that failed; a second widget would show the
same rows. Its description in the gallery says so.

Only the widgets on the page are loaded. Figures two widgets share (the pipeline for the
pipeline and Needs attention, the media figures for the media card and Needs attention) are
counted once per request. The page sends `widgets`, a map from each placement's ID to `{data}`
or `{error}`: a loader that fails or panics is reported and its card says "This widget could not
be loaded", and nothing else changes. The chart's period reloads `widgets` alone.

### Sizes and the grid

The grid follows the width of the page's column (a container query), not the window's:

| Column width | Columns | small | medium | wide | full |
| --- | --- | --- | --- | --- | --- |
| 56rem and wider | 12 | 4 | 6 | 8 | 12 |
| 42rem to 56rem (tablet) | 2 | 1 | 1 | 2 | 2 |
| narrower (phone) | 1 | 1 | 1 | 1 | 1 |

Widgets keep the layout's order at every width (no dense packing), so the reading and tab order
is the order on screen.

### Storage

One table, `pannier_dashboards`, created by `pannier:migrate`:

| Column | |
| --- | --- |
| `id` | `user:<id>` for a person's layout, `site` for the default; `role:<name>` for a role's default (note of 2026-12-11). |
| `user_id` | the person, nullable, deleted with them. |
| `layout` | JSON, below. |
| `updated_at`, `updated_by` | when, and who. |

```json
{"version": 1, "widgets": [
  {"id": "activity", "widget": "activity", "size": "wide"},
  {"id": "latest-1", "widget": "latest", "size": "small", "settings": {"collection": "articles", "count": 5}},
  {"id": "note-1", "widget": "note", "size": "full", "settings": {"text": "The style guide is here.", "link": "/guide"}}
]}
```

A placement's `id` tells two placements of one widget apart; it is lowercase letters, digits
and dashes, unique in the layout. `version` is the format's: reading migrates an older one step
by step (there is one version so far), and a layout of a newer version, from a Pannier that was
rolled back, is not read: the next one down shows (the site's default, then Pannier's).

What a person sees: their own layout, else the site's default, else Pannier's built-in one
(today's cards in today's order). **Reset to default** deletes their row.

**Writes.** Saving one's own layout: only a person (not a token) has one; the layout is checked
(below) and written in one transaction. It is a preference: neither versioned nor audited.
Saving or resetting the default: permission (update on the new `@dashboard` subject), the
check, the write and an audit event (`dashboard.default_saved` with the widget IDs, or
`dashboard.default_reset`), in one transaction. It is audited rather than versioned: there is
nothing to restore from a layout's history that an administrator cannot rebuild in a minute,
and the Activity tool shows who changed it.

**Checks on save.** The version is the current one; at most 24 widgets; each placement's ID is
well formed and unique; its widget exists and the saver may see it with these settings (a
widget they may not see is refused as unknown, so it is never named to them); a widget that is
not `Multiple` is placed once; its size is one it takes; its settings are present when
required, in range, and a link is `http`, `https` or a path on the site. Settings the widget
does not have are dropped.

**On read** the stored layout is resolved for the reader: placements of widgets Pannier no longer
knows are dropped, a size the widget no longer takes becomes its default, and placements whose
settings no longer pass, or that the reader may not see, are left out. Nothing is written.

### When a permission is lost

A widget that needs a permission the reader lost is not shown and not offered in the gallery,
from the next page load. Its placement stays stored, so it comes back if the permission does.
When the person saves their layout again, the editor knows only what it showed, so the hidden
placement is dropped then. A "Latest in a collection" whose collection the reader may no longer
read, or which was removed, is hidden the same way.

The site's default is checked as its author sees it, and each reader sees only what they may: one
default serves every role.

### Who sets the default: `@dashboard`

A new subject, `@dashboard`, with one action, **update**: setting and resetting the site's
default. Admin, being super, has it; any role can be given it in the roles matrix or with
`pannier:role … --allow @dashboard=update`. `*` does not cover it, and the Public role cannot hold
it. Everyone signed in arranges their own dashboard without any permission.

### A default per role: not in phase 1 (since built: note of 2026-12-11)

Phase 1 has one site default. Because every widget hides itself from people who may not see it,
one default already adapts per role: a writer does not see the media card, a reader without
preview sees no pipeline. A default per role adds a role picker to the editor, a rule for
people whose role changes, and a question nobody has asked yet (what a person with no default
for their role sees). The storage keeps room for it (`role:<name>` rows, read between the
person's own and the site's), so it can come without a migration when a site asks.

### Phase 2: widgets from Go (sketch; built with the changes in the note of 2026-12-11)

An application registers widgets in `pannier.Config`, so a shop can put "Orders today" on Home:

```go
pannier.Config{
    Widgets: []pannier.Widget{{
        ID:          "shop.orders",            // prefix and a dot: never clashes with Pannier's
        Title:       i18n.Text("Orders today"), // or a message key of the app's catalogue
        Description: i18n.Text("Orders placed since midnight."),
        Sizes:       []pannier.WidgetSize{pannier.Small, pannier.Medium},
        Allowed:     func(ctx context.Context, p pannier.Principal, _ pannier.Settings) bool { return p.Can("read", "orders") },
        Load: func(ctx context.Context, p pannier.Principal, s pannier.Settings) (pannier.WidgetView, error) {
            return pannier.Figures{{Label: "Orders", Value: n}, {Label: "Revenue", Value: "€1,204"}}, nil
        },
    }},
}
```

- The registry is the same; `pannier.Widget` maps onto `dashboard.Widget`. IDs are checked at
  start, and a widget registered twice fails the start, as a collection does.
- A Go widget does not ship React. `Load` returns one of a few **views** the admin already knows
  how to draw: `Figures` (labelled numbers, like the media card), `List` (rows with a title, a
  line under it and a link, like Latest), `Links` (buttons, like Quick create) and `Text` (plain
  text with a link, like Note). New views can be added later without breaking widgets.
- The local API (ADR 0030) is how `Load` reads content, with the reader's principal, so a
  widget never shows more than its reader may see.
- Settings use the same kinds as the built-in widgets.
- Each widget's data loads alone, so a failing app widget breaks only its own card, as now.

### Alternatives considered

- **Keep layouts in the browser (local storage).** No table, but a layout would not follow a
  person to another computer, which the owner asked for, and the default could not be set.
- **A column on the users table.** Simpler for a person's layout, but the site's default (and
  later a role's) would need another home; one table with keyed rows holds all of them.
- **A free grid (x, y, width, height) as in Grafana.** Free resizing was ruled out; preset
  sizes in reading order keep the order of the page and of the keyboard one and the same, and
  reflow to one column on a phone without a second layout.
- **Version the default like content (`version.Append`).** It would show a "History" for a
  layout nobody restores; an audit event records who changed it at a fraction of the cost.
- **One Inertia prop per widget.** Inertia's partial reloads would then fetch one widget at a
  time, but the props would be named after placements the server only learns at request time;
  one `widgets` map keeps the page's shape fixed, and widgets already load (and fail) apart.
- **A drag library.** Dragging uses the browser's own drag and drop, as the repeatable groups
  do; the keyboard path does not depend on it. No new dependency.

The owner accepted the storage and the phase 2 API sketch on 2026-12-11.

## Note, 2026-12-11: a default per role, and phase 2 as built

The owner accepted both follow-ups, and the differences from the sketch below on 2026-12-11; this note records how they were
built and where the Go API differs from the sketch above.

### A default per role

- **Editing.** "Edit the default" opens the site's default with a **Default for** picker: the
  site's default, or any role but Public (nobody signs in with it). Picking one loads that
  role's default (`/admin/?layout=default&role=<name>`); what was not saved is left behind,
  which the picker's description says. A role without a default of its own opens on the
  site's default, so saving starts from what its people see today.
- **What a person sees:** their own layout, else their role's default, else the site's, else
  Pannier's built-in one (`Registry.For` → `DefaultFor`). **Reset to default** deletes their own
  row, so they get whichever of those applies to them.
- **Several roles.** Pannier gives a person exactly one role ([ADR 0015](0015-roles-are-data.md):
  `users.role` is one name, and so is a token's), so there is never more than one role's
  default to choose from, and no merge rule is needed. If people ever hold several roles, the
  simplest rule that keeps one layout is "the first role, in the order the roles list shows,
  that has a default"; it is not built.
- **Writes.** Saving or resetting a role's default is the same transaction as the site's:
  permission (update on `@dashboard`), the role exists and is not Public, the layout check,
  the write and an audit event (`dashboard.default_saved` or `dashboard.default_reset`, subject
  ID `role:<name>`, data with `role`). The default is checked as its author sees it, as the
  site's is; each reader still sees only what they may.
- **Deleting a role drops its default** in `accounts.DeleteRole`'s transaction, through
  `accounts.OnRoleDeleted`, which the dashboard package registers at init (the dashboard
  imports accounts, so accounts cannot call it directly). The drop is audited as
  `dashboard.default_reset` with `roleDeleted: true`. A role made again under the same name
  starts from the site's default. Role names cannot be changed, so there is no rename case.

### Widgets from Go, as built

The registry, the views and the "fails alone" rule are as sketched. The differences:

| Sketch | Built | Why |
| --- | --- | --- |
| `pannier.Figures`, `List`, `Links`, `Text`; `pannier.Small` … | `pannier.WidgetFigures`, `WidgetList`, `WidgetLinks`, `WidgetText`; `pannier.WidgetSmall` … | `pannier` already has `Link`, and `Text`, `List` or `Small` alone say nothing at a call site in a package that also builds schemas. |
| `Title: i18n.Text("…")` | `Title string`, English, translated in `lang/<tag>.json` under `_widget.<id>.title` (also `.description`, `.setting.<name>`, `.setting.<name>.option.<value>`) | The same as every other label a developer writes in Go (ADR 0036, 4a); `pannier:translations` writes and checks the keys, and `pannier:doctor` reports their coverage. |
| `Allowed(ctx, p pannier.Principal, s)`, `Load(ctx, p, s)` | `Allowed(ctx, c *pannier.Content, s pannier.WidgetSettings)`, `Load(ctx, c, s) (pannier.WidgetView, error)` | The sketch says `Load` reads through the local API with the reader's principal; passing the reader's `*Content` makes that the easy path. `Content.Can(ctx, action, subject)` is new, for `Allowed`. |
| (not in the sketch) | `Multiple`, and settings with static `Options` | As Pannier's own widgets have them; options are a list, not a function, since an application's choices rarely depend on the reader. |

**The views.** The four the sketch names, and no more: figures (the media card), a list with
a title, a line and a link per row (Latest), buttons (Quick create) and plain text with a link
(Note). A table and Markdown were considered: a list row with a meta line covers most small
tables, and Markdown would need a sanitiser in the admin for one widget kind; both can come
later as new views without breaking a widget. Each view is checked on the server before it
is sent: sizes (1–12 figures, at most 50 rows, 1–24 buttons, 5,000 characters of text), a
label or title on each entry, a figure's value a number or a string, and every link http,
https or a path on the site. A view that fails a check is an error in its card, like a
failing `Load`. Nothing an application sends is read as HTML, and no JavaScript comes from Go.

**Checked at start.** `pannier.New` refuses an ID without a prefix and a dot, a malformed or
duplicate ID, a missing title, no sizes, an unknown size, a default size the widget does not
take, a missing `Load`, and a malformed setting (name, kind, a choice without options, a
default out of range).

**Placement IDs** have no dot, so the editor places `shop.orders` as `shop-orders`.

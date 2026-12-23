# Laying out the editor

Six field options arrange a collection's editor in the admin (`Section`, `Sidebar`,
`Collapsed`, `Tab`, `Half` and `PageLayout`), `FirstTab` names its first tab, and one collection
option, `Columns`, picks the columns of its table ([below](#the-collections-table)).
Another, `Group`, puts the collection in an area of its own in the navigation rail
([Groups in the navigation](#groups-in-the-navigation-group)).
They change where a field is drawn, never what is stored or sent: the database, the
REST API, OpenAPI, the generated TypeScript and the local API are the same with or
without them. Add or remove them at any time; no migration is needed. How wide each
admin page is, and how a new page uses `Page`, is under [Page widths](#page-widths).

```go
var Products = &schema.Collection{
	Name: "products",
	Fields: []*schema.Field{
		schema.Text("title", schema.Required),
		schema.RichText("description"),
		schema.Media("image", schema.Accept("image/*"), schema.Section("Media")),
		schema.Decimal("price", 2, schema.Tab("Pricing"), schema.Half),
		schema.Text("currency", schema.Tab("Pricing"), schema.Half),
		schema.Decimal("compare_at", 2, schema.Tab("Pricing"), schema.Collapsed),
		schema.Decimal("cost", 2, schema.Tab("Pricing"), schema.Section("Costs"), schema.Collapsed),
		schema.Relation("vendor", "vendors", schema.Sidebar),
		schema.Relations("tags", "tags", schema.Sidebar),
	},
}
```

## Cards: `schema.Section`

The editor's main column groups fields into cards. `schema.Section("Pricing")` puts a
field in the card titled Pricing. Fields with the same section share a card, in the
order they are declared, wherever they are declared. Fields without a section share
the first card, which has no title. Cards follow in the order their first field is
declared.

A collection that uses no sections gets one untitled card holding every field.

The title field, when it is a text field, is the editor's heading above the cards,
with the record's status beside it; its section is ignored.

## The right column: `schema.Sidebar`

`schema.Sidebar` draws a field in the right column (the details rail; the left one in
a right-to-left language), under the
people working on the document and above its status: the place for fields that
organise a record rather than make up its content, such as tags, an author or a date.
Sidebar fields with a section are grouped under the section's name there.

They are part of the same form: the unsaved-change mark, errors and the save bar work
as for any other field. When the column is not beside the editor (it is closed, it
shows History, the screen is too narrow for it, or the record is new), sidebar fields
go at the end of the main column instead, in cards of their own, so none is out of
reach.

## Optional fields as buttons: `schema.Collapsed`

`schema.Collapsed` shows an empty optional field as a small "+ Label" button at the
foot of its card, so fields that are rarely filled in stay out of the way. A click
opens the field and puts the cursor in it. A field shows as usual as soon as it, or
its saved value, holds something, and while it has an error. On a version shown
read-only, empty collapsed fields are left out.

## Tabs: `schema.Tab`

`schema.Tab("Pricing")` puts a field in the editor's tab titled Pricing
([ADR 0041](adr/0041-editor-rules.md)). Tabs hold sections: inside a tab, fields are in
cards as described above, the untitled card first. Fields without a tab are in the first
tab, titled "Content" in the editor's language; `Collection.FirstTab` renames it, and a
field whose tab is that title joins it. Tabs follow in the order their first field is
declared, and a tab with no fields is left out. A collection in which no field has a tab
has no tab bar.

```go
var Events = &schema.Collection{
	Name:     "events",
	FirstTab: "Event",
	Fields: []*schema.Field{
		schema.Text("name", schema.Required),
		schema.Date("starts", schema.Half),
		schema.Date("ends", schema.Half),
		schema.Text("venue", schema.Tab("Place"), schema.Section("Venue")),
		schema.Relations("speakers", "people", schema.Sidebar),
	},
}
```

- **Layout only.** Like sections, a tab changes where a field is drawn, never what is
  stored or sent: no migration, and the API, OpenAPI and generated types are the same.
- **The right column is outside the tabs.** Sidebar fields stay in the details rail
  whatever tab is open. When the rail is not beside the editor (narrow screens, new
  records, a closed rail), they go at the end of the first tab, so they do not appear
  under Media or Search engines; their errors count on the first tab.
- **Search engines.** In a collection with tabs and `SEO` or `SiteSEO`, the "Search
  engines" card, with its search-result preview, is a tab of its own, the last.
- **The title** is the heading above the tab bar, whatever its tab.
- **The open tab is in the address**: `#pricing` (the tab's title in lower case, words
  joined by hyphens; `#search-engines` for the search engine tab). A reload, a shared
  link and Back keep it, and so does a save.
- **Errors.** A tab whose fields have errors shows how many beside its title, with an
  icon, and screen readers hear "Pricing, tab, 2 errors": the count is the tab's
  description, so its name stays the title it shows. A tab with unsaved changes shows a
  dot, and while comparing with a version a tab shows how many of its fields differ. After a refused save the first tab with an error opens, the cursor goes to its
  first invalid field, and the message says which tab opened; above the tabs, a list
  names every error, each a link that opens its tab and its field.
- **Keyboard and screen readers** follow the WAI-ARIA tabs pattern: a `tablist` of `tab`
  buttons, each panel labelled by its tab; the tab bar is one stop in the Tab order;
  Left and Right move between tabs and Home and End to the first and last, and the tab
  opens as it gets focus (the panels are already drawn, so switching is instant); Tab
  moves into the open panel. Every panel stays in the page, hidden, so unsaved changes
  and errors cover every field. Tabs are at least 32 pixels tall, and the bar wraps to
  a second line on a narrow screen rather than scrolling sideways.

## Half widths: `schema.Half`

`schema.Half` draws a field at half its card's width; two half fields in a row share a
line (first and last name, start and end, a price and its currency), and a half field
followed by a full one has the line to itself. On a card narrower than 32rem, such as on
a phone, every field is full width. Unlike the other layout options, `Half` is allowed
on the sub-fields of groups and blocks, where it works the same inside each item.
There are no other widths: thirds and quarters rarely fit a label, an input and an
error message.

## Preview's outline: `schema.PageLayout`

`schema.PageLayout` marks the blocks field that is a record's main content, such as a
page's sections. Where the collection has a live preview, its records open in Preview,
whose edit pane then shows an outline of the blocks and, after choosing one, that block's
fields (with the other fields under "Page settings"), beside the site's page. See
[docs/preview.md](preview.md#preview-for-a-page-the-outline).

```go
schema.Blocks("sections", []*schema.Block{Hero, Text, Gallery}, schema.PageLayout)
```

One field of a collection may have it: a collection's own blocks field, not in the
sidebar, not collapsed, and not shown by a rule (`When`).

## Conditional fields

A field with `schema.When` (ADR 0041, phase 2; [docs/rules.md](rules.md)) is drawn only
while its rule holds, wherever its layout puts it: a card, a tab, the right column or an
item of a group or block. It changes what is stored, unlike the options above: a hidden
field is cleared on save. In the editor:

- A field a rule shows fades in where it stays (no fade with reduced motion), and the
  fields around it move once. A card or right-column section whose fields are all hidden
  is left out; tabs stay as they are, so the tab bar never jumps.
- Screen readers hear once, politely, which fields appeared ("Video URL is now shown.").
  Fields that hide are not announced, like a section that folds.
- A field with `schema.RequiredWhen` gets its `*` and `aria-required` as soon as its rule
  holds.
- Errors of hidden fields are left out of the tabs' error counts, the error list and the
  checks that stop a save.
- A save leaves hidden fields out, and empties hidden sub-fields of items (a list is sent
  whole). The server clears them; history keeps the old value.
- In a locale other than the default, an untranslated field reads as its fallback, as
  the server reads it.

## Rules

Pannier refuses, when the collection is registered:

- a required field that is collapsed (editors would have to open it to fill it in);
- a sidebar field that is collapsed;
- an empty section or tab title, and an empty `FirstTab`;
- a sidebar field with a tab (the right column is outside the tabs);
- a tab on a search engine field (they have a tab of their own);
- `FirstTab` in a collection in which no field has a tab;
- `Half` on a rich text, JSON, group or blocks field, or on a sidebar field (the right
  column is one field wide);
- a text title field in the sidebar or collapsed (it is the heading);
- `Section`, `Sidebar`, `Collapsed` and `Tab` on the sub-fields of a group or a block.
  They place a collection's own fields only; `Half` is the exception.
- `PageLayout` on anything but a collection's own blocks field, on two fields of one
  collection, or with `Sidebar`, `Collapsed` or `When`.
- `Collapsed` with `RequiredWhen`, like a required field; the other rule checks are in
  [docs/rules.md](rules.md#checked-at-startup).

## Multi-selects

`schema.Select(…, schema.Many)` ([ADR 0041](adr/0041-editor-rules.md)) is drawn by how
many options it has:

- **Up to seven**: a group of checkboxes, all in view, in the options' order, under the
  field's label (a `fieldset` and its `legend`). With `MaxItems`, the unticked boxes are
  disabled once that many are ticked, and "Choose up to 3." is written under them, as are
  `MinItems` limits.
- **More**: a combobox (the WAI-ARIA pattern, with a multi-selectable listbox). The
  chosen options are chips in the field, each with a button that takes it out; typing
  filters the options by label or value. ↓ and ↑ open the list and move in it, Home and
  End go to its ends, Enter chooses or unchooses the active option and keeps the list
  open, Escape closes it (and then clears what was typed), Backspace in an empty field
  takes out the last chip, and Tab leaves. Choosing and taking out are announced to
  screen readers. Once `MaxItems` are chosen, the others are marked unavailable.

Options show their labels from the application's language files
(`<collection>.<field>.option.<value>`, [docs/translating.md](translating.md)), or the
value capitalised. A multi-select may be in the right column, as the reference app's
article audience is, and may control other fields' rules.

A many-to-many field with `MaxItems` or `MinItems` writes its limit under the field in
the same words ("Choose up to 3."); once it holds that many, the search still shows the
other documents but marks them unavailable, and the chosen ones can still be taken out.

## Reverse fields

`schema.Reverse` ([ADR 0041](adr/0041-editor-rules.md), [docs/api.md](api.md#reverse-fields))
is drawn as a read-only card after the other cards of its tab (the first tab unless it has
`Tab`), or with `Sidebar` as a block in the right column. The card has the field's label
and the total (said in words to screen readers), the first records with their title and,
in a collection with drafts, their status, each a link to its own editor; "Show all 23",
which opens the target collection's table with the filter applied (`filter[author]=…`);
and "New article with this author", which opens a new article with the author already
chosen (`?prefill[author]=<id>`; a link field is filled with a link to the record). The
button needs the create permission on the target collection. Nothing in the card is
editable in place. It is shown for the current version of a saved record, not for a new
record or an old version. Editors who may preview drafts see the working copies, as the
table does.

The button's text is built in English from the labels ("New article with this author"); a
language file translates it whole under `<collection>.<field>.new`, as French would
(`"authors.articles.new": "Nouvel article de cet auteur"`), since few languages can build
it from parts.

## Values used in code: `schema.UsedInCode`

A text or slug field whose value the site's code asks for, such as a menu's key or a
form's handle, takes `schema.UsedInCode`. A new record types it as usual (a slug keeps
its Generate button); once saved, it is read-only, with Copy beside it and **Change…**,
which says that whatever asks for the old value stops working until the code asks for the
new one, and only then unlocks the input. It changes nothing stored or sent. Menus' Key
and forms' Handle use it; a workflow's key and its stages' keys behave the same way, and
a role's key is fixed once the role exists. These are labelled "Key (used in code)".

## The rest of the editor

The header is the same as every other page's ([below](#page-widths)): a small row
with the way back to the list and the collection's name, then the title with the
record's status beside it, and at the right the Details button, More actions
(Duplicate, Copy ID, Copy link, View history, Delete) and previous and next buttons.
Previous and next follow the collection's table, with its search, filters, sort and page;
K and J do the same while no input has the focus. Duplicate creates a new record from
the last save, through the same checks as any other: "(copy)" is added to a text title
in each locale's language, a unique slug gets `-copy` (or `-copy-2`), other unique
fields are left empty, a sequence and a field set by actions or by code
(`schema.SetByActions`, `schema.SetByCode`) start as on a new record, and in a collection with drafts the copy is a draft. A tree page
with pages under it also has Duplicate with subpages. The table duplicates selected rows
and has Duplicate in each row's menu. Single collections and redirects cannot be
duplicated. See [docs/duplicating.md](duplicating.md).

## Comparing versions

Comparing two versions of a record is a review task, so it is a mode of its own that takes
the editor's place ([ADR 0024](adr/0024-drafts-and-publishing.md), note of 2026-12-15).
Nothing in it is editable: the title editor, Preview, Details, More actions, previous and
next, and the save bar are gone, and the app's sidebar stays. In a collection with drafts,
a record whose draft was saved since it was published (Changed) offers **Compare with
live** beside the Changed status in the details rail, in the Publish button's menu, and on
the Live version in History. A version shown read-only offers **Compare with the current
draft**. The address `?compare=live`, `?compare=3` (v3 against the draft) or
`?compare=1..2` (two versions, neither the draft) opens the editor comparing. Only roles
that read the record's history (and drafts, where there are drafts) may compare.

With unsaved changes, comparing first asks **Save your changes before comparing?** (Save
and compare, or Cancel), since it shows saved versions and restoring saves the draft.

**The bar and the heads.** A sticky bar holds "Comparing versions · Pages / About", then
**Change n of m** with previous and next (K and J, while no input has the focus), a
**Changes** list, **Restore all of vN…** and **Exit comparison** (Escape). Under it, the
heads say what is compared: the older version on the start side ("v1 · Live · Published by
…") and the newer, usually the draft, on the end side ("Draft · Your working copy · saved
as v3 just now by …"), with a small arrow between them. Each head opens a menu of the
versions (the draft, then each save, with what happened, by whom and when), so any two can
be compared; the older one always goes on the start side. A publish is not listed
there, as it has the values of the save it published, which carries the Live mark.

**History gives every version a row**, so no number seems to be missing. A save says who
made it and what it changed; a publish or unpublish is one line ("v8 Published by … just
now"). The publish the site shows is marked **Live**, and the newest save **Draft** until
it is published. Older rows have no mark. A collection without drafts marks its newest
save **Current**.

**Every change is marked where it is**, by colour and by an icon and a word: Changed,
Added, Removed, Moved ("was at 5"). Fields, blocks, list items and the fields inside them
are marked; a block shows how many changes it holds. Only a block or item the person moved
is marked as moved (the longest run of items that kept their order stays unmarked), not
the ones it shifted. Each changed field is one row with both values level: text and long
text with word-level marks (removed words struck through on the start side, added words
underlined on the end side, which a screen reader hears as "removed:" and "added:"); rich
text paragraph by paragraph, with "Formatting changed" when only marks differ; images as
both thumbnails, ringed; selects, booleans, relations, multi-selects and media as chips,
kept plain, removed struck, added tinted; numbers and dates with the difference ("+15",
"+2 days"); links with their target; JSON line by line. An item only one side has shows the
hatch on the other ("Not in v1", "Not in the draft"). Each run of unchanged fields folds in
its place into one row that names what it hides ("Show 3 unchanged fields · Note above,
Heading, Intro"); opened, each shows once, across both sides, "Same in both". An unchanged
block folds to its header.

**Restoring saves.** Each change has one action: **Restore** (a field), **Remove** (an
added item), **Put back** (a removed item, at its old place) or **Move back** (a moved
item). It saves the draft at once, through the editor's own save (permission, validation,
the write and a new version, in one transaction), and the toast offers **Undo**, which
saves again. A restored field stays in place, grey, "Restored · saved as v4", with Undo, so
the cursor is not taken away. **Restore all of vN…** asks first, listing what it undoes,
then saves every field it differs in and returns to the editor with "Draft restored from
vN · Undo". Fields the role may not change keep their values, and say so. Comparing two
versions where neither is the draft offers no restore.

**Keyboard and screen readers.** On entry the cursor goes to the mode's heading and a
screen reader hears "Comparing v1 with Draft: 10 changes. J and K move between changes;
Escape exits." J and K (and the arrows in the bar, and the Changes list) move the cursor
to a change, opening the blocks around it, and announce it with both values. Escape
closes an open menu or list first, then leaves the mode; the cursor goes back to what
opened it. In a right-to-left admin everything mirrors, while values keep their own
direction.

**Narrow screens** show one column with each change inline: text with its marks, other
values as before → after. The bar shortens to "Comparing · About" with Exit, and a bar at
the bottom holds the counter, the arrows, Changes and Restore all.

The values come from `GET /admin/collections/{collection}/{id}/versions/{n}/values`
(`?locale=` for a language), read as History reads versions: a role that may not read
drafts is refused, and the fields a role hides ([ADR 0043](adr/0043-field-and-record-permissions.md))
are left out. A localized field compares the language on view.

## The collection's table

Opening a collection shows its records as a table. A single collection has no
table; it opens its one record. A page tree has a Tree | Table switch at the end of
the toolbar ([trees.md](trees.md)), and a collection with other views (a timeline,
[applications.md](applications.md#views)) a Timeline | Table switch in the same place:
the header, search, filters and New button stay as they are, and the view is part of
the address. `DefaultView` chooses the one the page opens in.

The first column is the title, after the record's image when the collection has a
media field (else the collection's tile), with a dot when someone has the record
open. In a collection with drafts the status follows (Draft, Published, Changed or
Scheduled). Then come the chosen columns, when the record was last saved and by
whom. "Updated" is relative; the full date shows on hover.

### Columns: `Columns`

Until an editor chooses others, the table shows the collection's `Columns`, or,
without them, the first three of its select, multi-select, boolean, number, date,
date-time, relation and relations fields, in the order they are declared:

```go
var Products = &schema.Collection{
	Name:    "products",
	Columns: []string{"vendor", "price", "tags"},
	// ...
}
```

Pannier refuses, when the collection is registered, a name in `Columns` that is not
one of the collection's fields, a name listed twice, the title field (it is always
the first column), and a rich text, JSON, group or blocks field, which a cell cannot
show.

Columns lets the editor show, hide and reorder the columns. The choice is kept in
the browser, per collection, and "Reset to the default columns" goes back to
`Columns`.

### Sorting, filters and pages

A click on a column's header sorts by it; a second click reverses the order. Title
starts A to Z, "Updated" newest first. Relation, relations, multi-select and media
columns do not sort. A multi-select's cell shows its first two options as chips and how
many more it holds.

The search box searches the collection's text fields, as the API's `search` does.
Status filters a collection with drafts by Draft, Published, Changed (published, with
a later save) or Scheduled. Add filter picks a field and then a condition that fits
it:

| Field | Conditions |
| --- | --- |
| Text, slug, email, URL | contains, starts with, is, is not, is empty, is not empty |
| Select | is any of, is none of, is empty, is not empty |
| Relation | is any of, is none of, is empty, is not empty |
| Relations, multi-select | has any of, has all of, has none of, is empty, is not empty |
| Boolean | yes, no |
| Integer, decimal | between, is, more than, less than, is empty, is not empty |
| Date, date-time, created, updated | between two days (each end optional); is empty and is not empty for a field that can be empty |
| Media | is set, is empty |

The table's whole state is in the address, so a filtered table can be bookmarked and
shared and the back button undoes a change. Filters use the API's syntax
([docs/api.md](api.md)), for example
`?filter[kind][in]=news,review&filter[day][gte]=2026-01-01&sort=-_updated_at&limit=50`,
plus `status=draft,changed`, which only the admin has. A filter the server refuses
(say, on a field that has since been removed) is dropped and named above the table,
and the rest still applies.

Under the table: which records are shown out of how many, the page size (25, 50 or
100) and the pages. The document page keeps the table's address: its back arrow
returns to the same filters, sort and page, and its previous and next buttons (K and
J) walk the same list.

### Keyboard

↑ and ↓ move between rows, Enter opens the record and X selects it. ⌘-click (Ctrl-click
elsewhere) or a middle click opens it in a new tab; the title is a real link.

### Bulk actions

Each row has a checkbox; the one in the header selects the page. When a whole page is
selected, "Select all N matching" extends the selection to every record that matches
the filters, on every page. A bar under the table then offers Publish and Unpublish (in a
collection with drafts) and Delete, which asks first and names how many records it
deletes.

Pannier acts on the records one at a time, through the same checks as the editor:
the user's role, validation (a draft that is missing a required field is not
published) and the collection's hooks, which run for each record. A record that is
refused does not stop the others. All the changes made share one changeset in the
history. The message after it says how many were done and how many were refused, and
Details lists each refused record with its reason. Records that need nothing (publishing
a published record) are counted apart. One action covers at most 1,000 records;
filter the table first for more.

The endpoint is `POST /admin/collections/{collection}/bulk` with the table's address as
its query and `{"action": "publish" | "unpublish" | "delete", "ids": [...]}` or
`{"action": ..., "all": true}` as its body. It is part of the admin, not the API.

### Status colours: `OptionTones`

A select field's options show as badges in the table, coloured by the tone the
collection gives each (`schema.OptionTones`: neutral, strong, accent, success, warning,
danger), else by a guess from the word ("published" green, "draft" amber), else grey.
A timeline colours its bars and legend the same way.

### Narrow screens

On a narrow screen the table scrolls sideways inside its card, and the checkbox and
title columns stay in place. A stacked list of cards would show fewer records and
hide the chosen columns; scrolling keeps one layout, one keyboard model and every
column within reach.

Saved views (a named set of filters, sort and columns, shared with the team) are not
built yet; a bookmark of the address does the same for one person.

## Groups in the navigation: `Group`

The admin's navigation is an icon rail with a list column beside it, as in Mail or
Xcode (ADR 0022, note of 2026-12-11). The rail has the logo and search, then one area per item:
Dashboard (each person arranges it, [docs/dashboard.md](dashboard.md); named so it is not
mistaken for a site's Home page); Content, the collections an editor may read, in the order of
`Config.Collections`; one area per group; Media, Activity, My reviews, Releases and
Submissions, each one page; and Settings right after them (Site settings, Users, Roles,
Workflows, Webhooks, Mail and System). Site settings is the site's own settings document,
the single collection named `settings`, shown to those who may read it; it opens the same
document as its entry in its own group. A bell sits above your account at the rail's bottom,
with a dot while notifications are unread; it opens the notifications panel beside the
rail ([notifications.md](notifications.md)), as Notifications in the account menu does.
Each area is a line icon with its name under it.

`Group` gives a collection another area, so a site can keep the writing apart from what
makes up the site around it:

```go
Collections: []*schema.Collection{
	Pages, Articles, Authors, Tags,
	menus.Collection().InGroup("Site"),
	Strings.InGroup("Site"),
	Settings.InGroup("Site"),
	forms.Collection().InGroup("Site"),
	redirects.Collection().InGroup("Site"),
},
```

- An empty `Group` is the default group, Content. Groups come in the order their first
  collection appears in `Config.Collections`, and the collections of a group in that
  order too, so list a group's collections together.
- `InGroup` sets `Group` and returns the collection, for the collections Pannier gives
  (`redirects.Collection()`, `menus.Collection()`, `forms.Collection()`,
  `sitestrings.Collection()`) and any declared elsewhere;
  on your own `&schema.Collection{…}` you can write `Group: "Site"` instead.
- Choosing a group in the rail opens its first collection (or the one you are in), and
  the group's **list column** shows its collections with their line icons and counts,
  the current one selected. From twelve collections the column has a filter. Settings
  has a list column of its pages too; Dashboard and the single-page tools have none.
- On a record's page the list column narrows to its pages' icons, to give the editor
  room: the area's title and the counts go, and each icon is still a link, named by its
  page (and its tooltip). **Show list** at the top of the narrow column (or `⌘\` /
  `Ctrl+\`) widens it, and **Hide list** narrows it again. The browser remembers the choice for records and,
  separately, for the other pages. A single document (`Single`) is its collection's
  only page, so its list stays.
- Each collection has a line icon: the one it names in `Icon` ([below](#icons)), or
  else one the admin picks from its name.
- On a narrow screen the menu button of the slim header opens a drawer with every area
  and, under each, its pages.
- The command palette shows a named group beside each collection.
- The group's label is translated like a collection's label, under the key
  `_group.<Group>` ([Your own labels](translating.md#your-own-labels)).
- A group must not start or end with a space. It changes nothing stored or sent;
  `describe_content` (agents) names it.

## Icons

A collection's line icon shows wherever the admin moves between collections: the list
column, the drawer, the command palette, the editor's way back and Dashboard. `Icon` chooses
it, by its [lucide](https://lucide.dev/icons) name in kebab-case:

```go
var Episodes = &schema.Collection{
	Name: "episodes",
	Icon: "mic",
	// …
}

// For a collection a function returns, WithIcon sets it and returns the collection.
menus.Collection().InGroup("Site").WithIcon("list-tree"),
```

- Not every lucide name works: Pannier supports the curated set listed below
  (`schema.Icons`), and the admin ships only these, so its bundle does not carry every
  lucide icon. Any other name is refused at startup: `collection "episodes": Icon
  "spaceship" is not one Pannier supports`, with the nearest one when there is one
  (`calendar` → `calendar-days`, `MapPin` → `map-pin`).
- Without `Icon`, the admin picks one from the collection's name (articles, pages,
  authors, tags, menus, forms, redirects, strings, settings and other common kinds), and a
  page, or a stack of pages for a collection of many, for anything else.
- Pannier's own collections name theirs: menus `list-tree`, forms `clipboard-list`,
  redirects `signpost` and site strings `languages`. `WithIcon` changes one.
- It changes nothing stored or sent but the admin's navigation.

| For | Icons |
| --- | --- |
| Writing and messages | `newspaper`, `file`, `files`, `file-text`, `book-open`, `pen-line`, `quote`, `megaphone`, `message-square`, `mail`, `bookmark` |
| Media | `image`, `images`, `camera`, `video`, `film`, `music`, `mic` |
| People and organisations | `users-round`, `user-round`, `building-2`, `briefcase`, `graduation-cap`, `award`, `trophy` |
| Organising | `tag`, `tags`, `folder`, `folder-kanban`, `layers`, `library-big`, `list-tree`, `clipboard-list`, `layout-template` |
| The site around the content | `signpost`, `languages`, `sliders-horizontal`, `settings`, `link`, `globe`, `house`, `scale` |
| Shops, places and time | `shopping-bag`, `package`, `store`, `ticket`, `calendar-days`, `clock`, `map-pin`, `map`, `bed-double` |
| Everything else | `star`, `heart`, `circle-help`, `lightbulb`, `rocket`, `utensils-crossed`, `leaf`, `palette` |

To ask for another icon, open an issue: adding one is cheap (`schema/icon.go` and
`admin/src/lib/collectionIcon.ts`, which a test keeps equal), but one is never removed,
since sites use them.

## Page widths

Every signed-in page centres its content in one column, so a wide screen does not
stretch a table or a form from edge to edge. Pages use two widths, so moving between
them does not make the column jump: `wide` for lists and tools, and `narrow`, the
reading width, for a page that is a single form. The editor sizes itself with the other two.

| Width | About | Pages |
| --- | --- | --- |
| `narrow` | 42rem | Account, and the editor |
| `default` | 64rem | the editor with its details rail beside it |
| `wide` | 75rem | everything else, and `Page`'s default: collection tables, Media, Dashboard, Activity, Users, Roles, System, Mail, Releases, Notifications; the editor comparing two languages side by side, or with the preview over it on a small screen |
| `full` | 112rem | the editor in Preview: the edit pane and the preview side by side, each scrolling on its own, or the preview alone in Focus |

Every tab of a tabbed page shares one width. Mail is wide because its Log is a table;
its forms sit in `readingColumn` at the column's start, so their lines stay short and
the tabs stay put.

The editor is one form, so it is narrow: its lines stay short enough to read at any
window width. With the details rail beside it (from the xl breakpoint, 1280px), the
page takes the default width, which leaves the form about as wide as before (40 to
43.5rem) next to the 19rem rail. The header, the cards and the save bar share the
page's edges in both cases. Below xl the rail floats over the form and the page stays
narrow.

Every page has the same header in its column: an optional small row above (the
editor's way back), the title (24px, tightly set) with a count or a status beside it, an optional
line under it, and the page's actions at the right (on a phone, on a row of their own under
the title). The editor puts its actions
(Details, More actions, previous and next) in the small row instead, beside the way
back, so the title has the narrow column's width to itself. There are no full-width
header bars; narrow screens keep the shell's slim bar with the menu. Buttons are pills, and
so are search fields (`searchInputClass`).

The editor's title is a text field drawn as the heading. Where the user may edit it,
it shows a field's edge (`--line-field`) and a text cursor on hover and the field's
focus ring while editing, and an empty title shows "Untitled" (or the title in
another language). On an older version, or for a role that cannot edit, it is a plain
heading.

The page is one rounded panel beside the rail and the list column, which sit on the
shell colour; its
sections are cards (`cardClass` in `admin/src/components/ui.tsx`): white surfaces with
a faint ring and a soft shadow (`--card-shadow`) rather than grey borders, set apart by
space. In the dark theme, where shadows barely show, each layer is a clear step
lighter instead (about 0.05 in OKLCH lightness): shell, panel, card, and the card's
ring is a faint light line with a lit top edge.
Lists and tables inside a card keep light row dividers and no frame of their own. Text
inputs and selects keep a visible edge, `--line-field`, at 3:1 against a card.

A new tool page uses `Page` from `admin/src/components/ui.tsx`:

```tsx
<Page
    width="default"
    title={t('reports.title')}
    count={reports.length}
    description={t('reports.intro')}
    actions={<Button onClick={create}>{t('reports.new')}</Button>}
>
    <section className={cardClass}>…</section>
</Page>
```

The page scrolls as a whole. With `fill` it does not: its content gets the height that
is left, for a card that is as tall as its rows and then scrolls inside, as the
collection table, Users, Roles and Media do. `header` replaces the title row with a
`PageHeader` of the page's own (the editor passes `back`), and `footer` keeps a bar
under the page, lined up with the column (the editor's save bar).

Write start and end, not left and right: `ms-2`, `pe-4`, `start-0`, `text-end`,
`border-s`, `rounded-e-md`, so the page mirrors in a right-to-left language. In
left-to-right languages they look the same. `npm run i18n:check` (in `make lint`) fails
on a physical class; see [Right to left](translating.md#right-to-left) for the rare
exception and for icons and arrow keys.

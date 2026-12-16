# 22. The admin's identity comes from structure and behaviour

Status: Accepted, 2026-12-08. Supersedes the layout in [ADR 0018](0018-admin-studio.md).

## Context

The admin of ADR 0018 worked, but with three panes (collections, documents, editor)
it read as a copy of Sanity Studio. Two bolder directions were mocked up: a paper and
serif "galley proof" look (the printer's proof sheet), and a dense newsroom table. The project owner rejected both
as hard to read ("bad fonts, lines"). What they kept from the proof mockup were its
ideas, not its styling: fewer regions, visible unsaved changes, and numbered versions.

So the look stays as it is: Inter, the colour tokens in `admin/src/app.css`, the
spacing, the radii and the light hairlines. No serif type, heavy rules, all-caps
monospace labels or new palette.

## Decision

1. **Two regions, not three panes.** One left column holds the collection switcher
   on top (every readable collection with its document count, one click to switch,
   arrow keys between them, foldable inside a collection) and the open collection's
   documents below it. The editor fills the rest. The layout stays persistent, so the
   list keeps its scroll and search; narrow screens show the deepest region with a way
   back; home shows the collections in the column. The content pages send a
   `collections` prop with the counts.
2. **Unsaved-change marks.** A field whose value differs from the saved one gets a
   slim `--accent` bar in the gutter beside it, drawn outside the field so nothing
   moves. The save bar names the changes: "3 unsaved changes · Title, Body, Published".
3. **Numbered versions.** History shows "v14" prominently, with who, when and which
   fields changed. The save bar says "Saved as v14" and, while editing, "Based on
   v14". A save refused because someone saved first keeps your edits: the bar says who
   saved which version, and offers to load it or to save only your changed fields on
   top of it (⌘S still saves).
4. **Wording.** Visible copy does not say "desk", "structure" or "studio". Code
   identifiers may.

## Consequences

- The identity survives a restyle: it lives in how the admin is arranged and how it
  treats changes and versions, not in fonts or rules.
- Opening a collection or a document counts the documents of every readable
  collection (one count query each). Fine for tens of collections; revisit if that
  grows.
- "Save anyway" after a stale refusal sends only the changed fields, so another
  person's changes to other fields survive. Changes to the same field are still last
  write wins; a field-level merge view would be a separate decision.
- The server's conflict message still says "Reload to see their changes", which the
  save bar now makes unnecessary; it is shared with the REST API, so it was left as is.

## Notes

- 2026-12-08: the collection switcher moved into the Content menu in the top bar at the
  owner's request; the column holds the document list only. Decision 1 above describes
  the layout as first accepted.
- 2026-12-08: a details rail on the document page at the owner's request; history moved
  into it. The rail is a narrow right column, with the same surface and border tokens as
  the document column, holding the document's status, ID, versions, the records that
  point at it and its recent changes, with the full history as a second view. It sits
  beside the editor from the xl breakpoint and opens over it below that, so the
  editor stays two regions plus an optional column of detail. Warnings stay in the
  editor; the rail only adds detail. Who is working on the document will go at the top
  of the rail, above the status.
- 2026-12-08: the owner asked to borrow patterns from Shopify's admin ("clean,
  efficient"), not its brand: Inter, the colour tokens, radii and light lines stay, with
  no green badges, names or navigation of Shopify's. The editor now has a header with
  the way back, the collection's name, More actions (Duplicate, Copy ID, Copy link,
  View history, Delete; the rail's copy button moved there) and previous and next
  buttons (K and J) that follow the list's search, sort and page. The title is the
  heading, with the status beside it, over a canvas background; the fields sit in
  cards on it. Three admin-only field options arrange them: `schema.Section` names a
  field's card, `schema.Sidebar` puts a field in the rail (under the people, above
  Status; at the end of the form when the rail is not beside the editor), and
  `schema.Collapsed` shows an empty optional field as a "+ Label" button under its
  card. They change nothing stored or sent ([docs/admin-layout.md](../admin-layout.md)).
  Previous and next come from the list's own page (no extra query) and, at a page's
  edge, one record of the next or previous page, rather than from a keyset query: the
  arrows then follow the list's exact order, ties and empty values included, which
  differ between SQLite and PostgreSQL.
- 2026-12-08: at the owner's request the top bar became a left sidebar and the content
  column was removed; collections are browsed as tables on their own full-width page
  (the Collection page), and the command palette searches records. The sidebar
  (`admin/src/components/Sidebar.tsx`) holds the site, a search button styled as an
  input that opens the palette, Home, the readable collections under Content (counts
  when the page sent them, a filter from twelve), the tools as data
  (`admin/src/lib/tools.ts`: Media, then an Admin group), and the theme and account at
  the bottom. It folds to a 3.5rem rail with ⌘\ (⌘B is the rich text editor's bold),
  remembered per browser; below md it is a drawer. The palette's sections are Records
  (`GET /admin/search`, five per collection through the store as the user, so read,
  preview and private-field rules apply), Recent (the last eight documents opened in
  this browser, in localStorage per user), Go to, Create and Actions. Home became a
  dashboard: a greeting, "Continue where you left off", recent activity and the
  collections with counts. The shared `pannier.collections` now lists only readable
  collections, with `canCreate`; that is two permission checks per collection on
  every page. Decision 1's layout is superseded; decisions 2 to 4 stand.
- 2026-12-08: the owner asked for "additional useful stuff like graphs" on home. The
  dashboard's figures come from `internal/adminui/dashboard.go`: a handful of aggregate
  queries over the versions, working copies, schedules and media tables (one per
  collection with drafts for the pipeline, the rest one each), never a loop over
  records. Activity and contributors count the versions of the collections whose
  history the user may read; the pipeline, schedules and stale drafts only cover
  collections with drafts the user may preview; media figures need read access to the
  library. Days are UTC days. The handler reads those tables directly rather than
  through new exported store methods, to keep the store's public API as it is; if
  another caller needs the figures, they move into the store. Charts are inline SVG
  (`admin/src/components/charts.tsx`) in the theme tokens, not a chart library.
- 2026-12-08: a collection opens as a table, at the owner's request ("you have no
  tables to browse your content … hard for professional setups"). It borrows the
  structure of Shopify's product index and of Sanity's and Payload's list views, not
  their look: Pannier's tokens, Inter and light lines, on the same canvas and card as
  the editor. The title column (with the record's image or the collection's tile), a
  status chip where there are drafts, columns from `schema.Collection.Columns` or up to
  three short fields (admin only, checked at registration; editors show, hide and
  reorder them, kept in the browser), when and by whom it was last saved. Sorting,
  search, a status filter and per-field filters in the API's `filter[path][op]` syntax
  live in the address, with page numbers and 25, 50 or 100 a page; the document page's
  back arrow and previous and next follow the same address. Bulk Publish, Unpublish and
  Delete act one record at a time through the store, in one changeset, and report what
  was refused and why instead of failing as a whole. On narrow screens the table
  scrolls sideways with the checkbox and title columns fixed, rather than turning into
  a stacked list, so there is one layout and the chosen columns stay reachable. Saved
  views are left for later. See [docs/admin-layout.md](../admin-layout.md#the-collections-table).
- 2026-12-08: pages are no longer full width, at the owner's request ("do the tables
  need to be so big in width? … the main content need to also have a max width"). Every
  signed-in page centres its content in one of three widths through a `Page` component
  in `admin/src/components/ui.tsx`: narrow (42rem) for Account, default (64rem) for
  Users, Roles and Activity, wide (75rem) for collection tables, the editor, Media and
  Home. 75rem fits a table of eight short columns without sideways scrolling and leaves
  the editor a form column of about 54rem beside the rail; 64rem fits a list beside an
  editor; 42rem is one form. The editor shares the table's width, so opening a record
  does not jump sideways, and its form is that width less the rail whether the rail is
  open or not. Every page has one header in its column, the title at 20px with a count
  or status beside it and the actions at the right; the full-width 48px bars are gone,
  and the editor's top bar became that header, with the way back as a small row above
  the title. The table's card is as tall as its rows up to the window, then scrolls
  inside, and the bulk actions bar sits under it rather than over the last rows.
- 2026-12-08: fewer lines, at the owner's request ("the layout has borders for
  anything … shopify keeps it more clean"), borrowing the structure of Shopify's
  product editor, not its look. The sidebar sits on a new shell colour with no
  dividers (groups are set apart by space), the page is one rounded panel beside it,
  told apart by colour, and cards are white surfaces with a faint ring and a soft
  shadow (`--card-shadow`) instead of grey borders. In the dark theme the layers step
  up in lightness (shell, panel, card) instead of relying on shadows. The details rail
  is a card in the page's frame, sticky beside the form from the xl breakpoint and a
  floating panel over it below; its sections keep only a faint divider. The save bar
  floats under the page in the same frame, and while there are unsaved changes it is
  raised and edged with the accent (the warning colour when someone saved first), so
  losing its top line does not hide that state. Tables in cards keep light row
  dividers only. Popovers, menus, dialogs and the command palette keep their shadow
  and border. Text inputs and selects got a darker edge, `--line-field`, at 3.4:1
  against a card in both themes (WCAG 1.4.11; the old `--line-strong` edge was
  1.5:1), so the cleaner page does not cost the fields their outline. The sidebar
  footer keeps the 56px height it was given to line up with the save bar; with neither
  border left, that is only for an even bottom edge.
- 2026-12-09: the editor is narrow, no longer the table's width. At 75rem its form was
  up to 54.5rem wide (lines of over 110 characters at 1920px), and with the rail closed
  the form kept that width at the left while the header's actions and the save bar ran
  on to the column's right edge, 20rem past the cards. The editor now takes the narrow
  width (42rem, one form) and, with the details rail beside it, the default width
  (64rem), which leaves the form 40 to 43.5rem; header, cards and save bar share the
  page's edges either way. Opening a record from the table now moves the left edge in,
  as Shopify's product editor does from its list; a stable reading width was judged
  worth more than an unmoving edge. The record's actions moved to the row of the way
  back, so the title keeps the narrow column to itself. The title shows that it can be
  edited (a field's edge and text cursor on hover, the focus ring while editing). In the
  dark theme the layers were too close (shell 0.12, panel 0.16, card 0.19 in OKLCH
  lightness, where shadows do not help): they are now 0.13, 0.185 and 0.23, cards get a
  slightly brighter ring, `--subtle` and `--line-field` were lifted to keep 4.5:1 and
  3:1 on the lighter cards, and the dark accent is darker (0.57) so white button text
  meets 4.5:1 (it was 3.8:1).
- 2026-12-09: a monochrome rebrand, at the owner's request. The blue-indigo accent
  (`oklch(0.54 0.2 268)`) read as Strapi's; the owner pointed to the monochrome, high
  contrast feel of products such as Vercel and X instead, without taking their marks,
  names or palettes. So this supersedes the "colour tokens stay" line above for colour
  only; layout, spacing, radii and copy are unchanged. Greys have no tint (chroma 0) and
  keep the lightness steps of 2026-12-08 and 2026-12-09 (shell, canvas, card). The
  accent is the foreground: near-black buttons with white text in light, near-white
  with black text in dark; the selected sidebar item and selected rows are one grey step
  darker (lighter in dark) with foreground text. Colour carries meaning only: danger,
  success and warning. Links use the foreground too, set apart by weight and an
  underline on hover, and the rich-text editor underlines them always; a
  second link colour would bring back the accent the rebrand removes. The focus ring is
  the foreground as well, 10.9:1 or more against every surface in both themes, so it
  shows on cards, the shell, selected rows and coloured buttons alike. Collection tiles
  keep a hue from the name, at lower chroma, and avatars a darker one, so white initials
  meet 4.5:1. Every pair is held to WCAG 2.2 AA (4.5:1 for text including hints,
  counts, placeholders and badges; 3:1 for field edges, switches, the focus ring and
  chart bars) by `npm run contrast:check`, which reads the tokens from `app.css`. The
  logo keeps its shape in the foreground colour. The activity chart's second series is
  hatched, so the two are told apart without colour. Type: IDs, slugs, versions and code
  use Geist Mono (SIL OFL 1.1). Geist Sans was considered for the interface and not
  taken, because it has no Greek and the admin ships a Greek translation; mixing it with
  Inter for Greek letters would set one sentence in two faces. Inter stays.
- 2026-12-10: collections in groups, at the owner's request. `schema.Collection` has a
  `Group` (a label such as "Site"; empty is the default group, Content), and
  `(*Collection).InGroup(group)` sets it and returns the collection, so a collection that
  Pannier gives (`pannier.Redirects()`, `Menus()`, `Forms()`, `Strings()`) or that an
  application declares elsewhere is grouped where `Config.Collections` lists it:
  `pannier.Menus().InGroup("Site")`. A method was chosen over an option per helper
  because the helpers take different options today (`Redirects` none), and a field set
  on the returned collection works for all of them and for the application's own. The
  sidebar shows one folding heading per group, in the order its first collection comes in
  `Config.Collections`, collections inside in that order; Media and Activity follow, then
  Settings, unchanged. Content keeps its icon (LibraryBig); a named group has Layers.
  Each heading is a button with `aria-expanded` and `aria-controls`, like Content's was,
  and its list is named by the group; which groups are folded is remembered per browser
  (`pannier.sidebar`: `content` as before, `groups` by name). The filter from twelve
  collections now sits above the groups and searches all of them, folded or not; while
  it has text, the groups with a match are shown under plain headings, since folding
  them would hide matches. In the rail each group is its own list of tiles, set apart by
  space and named by the group. The command palette's Go to gives a named group as each
  collection's hint (Content goes without, as the sidebar's default). The group label is
  a developer label, translated like the collection's (ADR 0036, key `_group.<Group>`).
  `describe_content` (ADR 0039) gives `group` for a collection outside Content, so an
  agent can tell an editor where to find it; OpenAPI and the generated types do not
  carry it, since it changes nothing stored or sent.

The owner accepted the sidebar group decisions above on 2026-12-10, including the `_group.<Group>` key and `InGroup`.

- 2026-12-11: **the sidebar became an icon rail and a list column.** The owner compared
  three mock-ups (a refined sidebar like Notes; a rail and a list column like Mail or
  Xcode; a rail and a segmented control like Music) and chose the second, asking for "a
  bit more of an Apple feeling" with Pannier's own identity and Inter kept.
  - **The rail** (`Rail` in `admin/src/components/Sidebar.tsx`, 72 px, always there from
    the md breakpoint) is a `nav` named "Main": Home, one area per sidebar group
    (Content, then the developer's groups in their order), the single-page tools (Media,
    Activity, My reviews, Releases, Submissions) and Settings pinned to the end. Each is a
    lucide line icon with its name under it as real text, which names the link. The
    current area is a grey step; it has `aria-current="true"` when the area has a list
    (you are somewhere in it) and `"page"` when it is a single page. At the bottom:
    Show list (when hidden), search (the command palette), the bell (its panel opens
    upwards; `Popover` gained `side`) and the account avatar. The theme moved into the
    account menu, as the rail has no room for a third button; the palette has it too.
  - **The list column** (`ListColumn`, 200 px) is a `nav` named by its area: the area's
    name as a title, Hide list, and its pages with line icons and counts, the current one
    selected. It is the same data the sidebar had. Areas of one page have none. Choosing
    a group in the rail opens its first collection, or the one you are in.
  - **Fold replaced.** Folding the sidebar to a rail made no sense once the rail is the
    navigation, so the fold is replaced by hiding the list column: Hide list, Show list
    and `⌘\` (the palette's action follows). A record's page (the editor, the page layout
    with the preview included) hides the column by default to give the editor room;
    other pages show it. The browser remembers the two choices separately in
    `pannier.sidebar` (`recordList`, `list`); the old `collapsed`, `content` and `groups`
    keys are no longer read, as nothing folds any more. A single document is its
    collection's only page, so it counts as the collection's page, not a record's, and
    keeps the list (else Site would open on Site settings with its own list hidden).
  - **Collection icons.** Collections have no icon in the schema, and adding one is a
    public API change, so `admin/src/lib/collectionIcon.ts` picks a line icon from the
    collection's name (articles, pages, people, tags, menus, forms, redirects, strings,
    settings and some twenty common kinds), with a page or a stack of pages otherwise.
    An `Icon` option is proposed in docs/ideas.md (accepted and built the same day; see
    the last note). Letter tiles stay where they mark a
    record (tables, search results, relations); in navigation (the rail, the column,
    the drawer, the palette's Go to, the editor's way back and Home's collection list)
    they are line icons.
  - **Narrow screens** keep the slim header and its drawer: the drawer lists the
    single-page areas, then each area of several pages under a small grey title with its
    pages, then the account. The header and the drawer are translucent (blurred) over
    the page.
  - **Apple touches, through tokens and `ui.tsx`.** The shell is a little lighter in the
    light theme (`--shell` 0.96, hover 0.93, selected 0.91; the contrast script still
    passes); page titles are 24 px with -0.02em tracking (`pageTitleClass`, and the
    editor's title field); every `buttonClass` button is a pill (`rounded-full`, a
    little more padding); search fields are pills (`searchInputClass`); icon buttons
    have a 8 px radius; navigation hover and selected states are a single grey step with
    no bar. Cards already had a 12 px radius and a hairline ring with a soft shadow
    (`cardClass`), so they are unchanged. The desktop rail and column sit on the shell,
    with nothing behind them to show through, so their "translucency" is the lighter
    shell; the blur is used where something is behind (the drawer and the narrow
    header).
  - **Knock-on changes.** The wider pill buttons left Media's folder breadcrumb no room
    at 320 px, so under 1024 px it now takes a line of its own under the folder buttons.
    The Journal's click-to-edit check (`scripts/journal-themes.mjs`) checks the preview
    over the form at 1024 px instead of 1280, since a record's page now leaves room
    beside the form at 1280.

After using it, the owner asked on 2026-12-11 for Settings to follow Submissions rather than sit at the end, and for search and the notifications bell to move from the bottom of the rail to under the logo (in place of a bar across the top of the page, which would take height from every page). The account stays at the bottom.

On 2026-12-11 the owner also asked for the bell to leave the rail and go into the account menu. The rail now holds the logo, search, the areas and the account. While notifications are unread, the account's avatar has a small dot at its top end corner, ringed in the rail's background so it reads on any avatar colour; it shows no number, and the button's name gives the count ("Account: Ada Lovelace, 3 unread notifications"). The account menu starts with **Notifications** and its count; choosing it opens the same panel as before, beside the rail, with focus in it, and Escape gives focus back to the avatar. `Popover` gained a controlled mode (`open`, `onOpenChange`, `returnFocus`) so a menu item can open it, and the panel's content became `NotificationsPanel`. The drawer's account works the same way; the slim header of narrow screens keeps its bell, and ⌘K keeps "Notifications".

After using it, the owner asked on 2026-12-11 that search be the rail's first item, named "Search" under its icon like the areas, with no separator above Home; and that hiding the list column narrow it to its pages' icons (no title, no counts) rather than remove it, so its pages can still be reached. The rail's own Show list button went with it: the narrow column carries it.

On 2026-12-11 the owner accepted idea 39 of docs/ideas.md: a collection may name its own line icon. `schema.Collection` gained `Icon` (and `WithIcon`, for the collections Pannier's functions return), a public API option. Its value is a lucide name in kebab-case from a curated list, `schema.Icons`: 58 icons for the kinds of content a site holds, which the admin imports one by one in `admin/src/lib/collectionIcon.ts`, so the bundle does not carry the whole lucide set; a Go test keeps the two lists equal. Another name is refused at startup, with a hint when it is lucide's component name ("MapPin" → "map-pin"). The admin receives `icon` with each collection and draws it wherever it shows the collection (the list column, the drawer, the command palette, the editor's way back and Home); with no `Icon` it still chooses one from the name. Pannier's own collections (menus, forms, redirects, strings) name theirs, and so do the Journal's and the reference app's. Adding an icon to the list later is cheap; removing one would break the sites that use it, so the list only grows. See [docs/admin-layout.md](../admin-layout.md#icons).

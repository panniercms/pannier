# Accessibility

Pannier's admin aims at **WCAG 2.2, level AA**. This page says how that is checked, where
each WCAG 2.2 criterion stands, and what is still missing. Last reviewed: 2026-12-09.

Colour contrast (text, badges, the focus ring's colour) is looked after with the
admin's colour tokens in `admin/src/app.css`; the contrast results below are listed,
not fixed here.

## How it is checked

1. **axe-core** with the tags `wcag2a, wcag2aa, wcag21a, wcag21aa, wcag22aa`, run
   in the browser on every screen: sign-in, Home, a collection's table, the editor (an
   article with rich text, a page with blocks), the ⌘K palette, Media and a media item,
   Users, Roles, Activity, System and Account. The browser tests do this on every pull request
   (see [Automated checks in CI](#automated-checks-in-ci)); to look at a screen by hand,
   run it from the browser console:

   ```js
   const s = document.createElement('script');
   s.src = 'https://cdnjs.cloudflare.com/ajax/libs/axe-core/4.10.2/axe.min.js';
   s.onload = async () => {
       const r = await axe.run(document, {
           runOnly: { type: 'tag', values: ['wcag2a', 'wcag2aa', 'wcag21a', 'wcag21aa', 'wcag22aa'] },
       });
       console.table(r.violations.map((v) => ({ id: v.id, nodes: v.nodes.length })));
   };
   document.head.append(s);
   ```

2. **The keyboard**, with no mouse: sign in, move between pages from the rail and the list column and the
   palette, sort and filter a table, edit and save a record (the rich text toolbar,
   blocks, relations), open the details rail, and use Media and Users. After each
   navigation, `document.activeElement` should be the page's heading (or `<main>` in the
   editor, whose title is a field).
3. **A 320 CSS px wide window** (WCAG 1.4.10), and the WCAG text-spacing values (line
   height 1.5, letter spacing 0.12em, word spacing 0.16em, 2em after paragraphs) on
   Home, a table and the editor (1.4.12).
4. **Manual review, no screen reader**, for what axe cannot judge: each screen's
   accessibility tree, names, roles and states, focus after every action, and the live
   regions, read in Chromium and in the code, in the light and the dark theme. See
   [Manual audit, 2026-12-09](#manual-audit-2026-12-09).

## The criteria

The criteria new in WCAG 2.2 come first, then the earlier ones this admin has to take
most care with. "Passes" means checked as above, on 2026-12-09.

| Criterion | Level | Status | How |
| --- | --- | --- | --- |
| 2.4.11 Focus Not Obscured (Minimum) | AA | Passes | The save bar and the header sit outside the scrolling page, not over it. The page keeps room at its bottom for toasts (`scroll-padding`). On narrow screens the details rail lies over the editor: it takes focus when it opens, gives it back when it closes, and closes when focus moves to something it covers. A filter's or the column picker's popover closes when Tab leaves it (fixed in the manual audit). |
| 2.4.12 Focus Not Obscured (Enhanced) | AAA | Not a target | Toasts and the rail can still cover part of a focused field for a moment. |
| 2.4.13 Focus Appearance | AAA | Not a target | The focus ring is a 2px outline in the accent colour, offset by 2px. |
| 2.5.7 Dragging Movements | AA | Passes | Blocks and list items move with the up and down buttons on each card, or Alt+↑ and Alt+↓; the drag grip is extra. The focal point is set with one click, or the arrow keys. Every drop zone has Choose and Upload buttons. |
| 2.5.8 Target Size (Minimum) | AA | Passes | Icon buttons are 28 to 32px. Small icon buttons (clearing a search, removing a filter value or an Activity filter, dismissing a toast) are 24px. Text links in tables and lists rely on the spacing exception; axe's `target-size` rule passes on every screen. The 20px drag grip on blocks has an equivalent (the move buttons). |
| 3.2.6 Consistent Help | A | Not applicable | The admin has no help links, contact details or help widget. If one is added, it goes in the same place on every page (the sidebar's footer). |
| 3.3.7 Redundant Entry | A | Passes | Setup asks for the name, email and password once; the repeated password is a security check (an allowed exception) and fills from a password manager (`new-password`). Adding a user asks for each thing once. |
| 3.3.8 Accessible Authentication (Minimum) | AA | Passes | Sign-in is an email and a password, with `autocomplete="username"` and `current-password`; paste and password managers work; no puzzle. Setup, a user's new password and Account use `new-password`. Two-step sign-in's code (ADR 0038) is a text field with `autocomplete="one-time-code"` that takes paste and a password manager's filling and never submits by itself; a passkey needs no code at all. |
| 3.3.9 Accessible Authentication (Enhanced) | AAA | Not a target | |
| 1.4.10 Reflow | AA | Passes | At 320px the navigation is a drawer and every page reflows; a collection's table scrolls sideways inside its own card, which data tables may. The editor's save bar gives its status a line of its own there, instead of cutting it to "S…" (fixed in the manual audit). |
| 1.4.12 Text Spacing | AA | Passes, with a note | Nothing clips. One-line labels that already end in "…" when short of room (the drawer's search hint, the save bar's status, table cells) truncate a little sooner. |
| 1.4.13 Content on Hover or Focus | AA | Passes | Tooltips are the browser's own (`title`). Home's chart tooltip hides on Escape, can be hovered, and stays until the pointer or focus leaves. Toasts stay while hovered or focused, and Escape dismisses the one with focus. |
| 2.1.1 Keyboard | A | Passes | Everything works from the keyboard. A toast's action is reached with F6 (see [Toasts](#toasts)), and an Undo also with ⌘Z / Ctrl+Z. |
| 2.2.1 Timing Adjustable | A | Passes | A toast with an action (Undo) has no time limit. Toasts without one only confirm or report something said elsewhere on the page too (the save bar, the field's error); they go after 4 seconds (errors after 9) and stay while hovered or focused. |
| 2.4.3 Focus Order | A | Passes | After moving to another page, focus goes to its heading and the title is read out. Filters, sorting, pages of a table and saves keep focus where it was. Dialogs and the drawer keep focus inside and return it on close. When the control that has focus goes away (a menu item, the bulk actions bar, a moved column's disabled button, a removed related document, a cleared relation or image), focus moves to the nearest control that stays (fixed in the manual audit). |
| 2.4.7 Focus Visible | AA | Passes | A global `:focus-visible` outline while someone moves with the keyboard: Tab, or an arrow, Home, End or Page key outside a text field, turns it on, and the next click or touch turns it off (`admin/src/lib/inputMode.ts`). A clicked text field shows a darker 1px border (`--subtle`, 4.5:1 or more) where the strong ring would be, and a control the admin focuses itself after a click or typing draws none; with the keyboard both draw the 2px ring. inputs, menu items and table titles that remove it draw a ring, a background or an underline instead. The search boxes at the top of the palette, the record picker and the media picker underline their row in the text colour (2px) while focus is in them. |
| 2.5.3 Label in Name | A | Passes | Controls with a label that differs from their text start from that text or are named by it: Home's Publishing counts are named "Articles 2 drafts", the drawer's account button "Account" (for screen readers) and the name, and the rail's areas by the text under their icons. axe's `label-content-name-mismatch` rule runs in the browser tests. The button that adds to a list of relations was named after the field ("Tags") while it shows "Add tags"; it is now named by its text (fixed in the manual audit). |
| 4.1.2 Name, Role, Value | A | Passes | Dialogs are `<dialog>` with a name; menus, the palette's combobox and listbox, the details rail's tabs and the filter's radios have their roles, states and names. The rich text toolbar, the table's bulk actions, the rail's tabs and the filter's radios are one Tab stop each, with the arrow keys, Home and End inside. Menus open with the down arrow and take Home and End. A single relation picker is named by its label and its value ("Author, Ada Lovelace"); before the manual audit the label hid the value. The focal point is a focusable group worked with the arrow keys, not a slider (see the audit's open items). |
| 4.1.3 Status Messages | AA | Passes | Toasts are read through two live regions that are always on the page (polite for confirmations, assertive for errors); a toast with Undo adds how to undo ("To undo, press ⌘Z."). Page changes, moving, removing and restoring a block, the palette's result count, the save bar's state and the chart's values are announced. So are, since the manual audit, the number of results after a search or filter in a collection or Media, moving a column, and moving or removing a related document; the link form's error is an alert tied to its field. |

| 1.3.1 Info and Relationships | A | Passes | Pages have one `h1`, cards an `h2`, the rail's sections an `h3`; landmarks (the rail with the main navigation, the list column as a navigation named by its area, main, breadcrumb, the rail as "Document details"); every field has a `<label>` or a group name; choices of up to four are a `fieldset` with a `legend`, the Status filter a named group. |
| 1.4.1 Use of Color | A | Passes | Statuses are words, chart series differ by pattern too, errors have text. The current area in the rail and the current page in the list column are set apart by a grey step and `aria-current`, and the page's own heading names it, the selected details tab and editor tab an underline, an editor tab with errors a count and an icon, and a selected segment an edge of at least 3:1. |
| 1.4.3 Contrast (Minimum) | AA | Passes | Every visible text measured on every screen, in both themes, reaches 4.5:1 (3:1 when large), apart from disabled controls, which are exempt (the disabled "Published" button: 3.3:1). |
| 1.4.11 Non-text Contrast | AA | Passes | Field edges (`--line-field`) are 3:1 or more in both themes; native checkboxes are about 4:1 in dark; the focus ring is the text colour. The dashed edge of "Add filter" (1.6:1) is decoration: the text and the + say what it is. |
| 2.3.3 Animation from Interactions | AAA | Not a target, met in part | With `prefers-reduced-motion: reduce` the skeletons' sweep, toasts, popovers and the drawer do not animate; spinners still turn. |
| 3.3.1 Error Identification | A | Passes | Errors are text under the field, tied with `aria-describedby` and `aria-invalid`; after a refused submit focus moves to the first field in error. |
| 3.3.4 Error Prevention (Legal, Financial, Data) | AA | Passes | Deleting records, files, users, roles and tokens asks first, with Cancel focused in the bulk delete; deleted records keep their history and can be restored; removed blocks have Undo. |

Contrast is measured with a script in the browser (see the manual audit); the tokens live in
`admin/src/app.css`.

## Toasts

How a toast's action, such as Undo, is reached without a mouse; the same idea as React
Spectrum's and Adobe's toasts (F6 to the notifications) and Gmail's (a shortcut for Undo):

- **⌘Z** (Ctrl+Z on Windows and Linux) runs the newest toast's Undo, while focus is not in
  a text field, a text area, the rich text editor, a select, a menu or a dialog: there
  ⌘Z is that control's own undo. The Undo button shows the keys, says them in
  `aria-keyshortcuts`, and the message read out ends "To undo, press ⌘Z."
- **F6** moves focus to the newest toast's first button, inside a region named
  Notifications (in the landmarks list while it has toasts). **F6** again returns focus to
  where it was; **Escape** dismisses the toast and returns focus too. Using Undo with focus
  in the toast puts focus on what came back (a restored block or list item).
- **Time.** A toast with an action stays until it is used or dismissed, or another page
  is opened (its action belongs to that page). The others go after 4 seconds, errors
  after 9, and not while hovered or focused.

On a Mac laptop F6 may need the fn key, depending on the keyboard setting.

## Accessibility tree pass (manual review, no screen reader), 2026-12-09

**No screen reader was used.** VoiceOver was not running and "Allow VoiceOver to be
controlled with AppleScript" had never been turned on on the machine, and that is a
system setting this pass did not change. Instead the admin ran locally (a copy of the
demo database) and each screen's accessibility tree, focus and live regions were read in
Chromium, which is what VoiceOver gets from Safari in most respects. What a screen
reader would announce, from those:

| Screen | What is exposed | Found and fixed |
| --- | --- | --- |
| Sign-in | Main landmark, heading "Sign in to" the site's name, Email and Password text fields, "Keep me signed in on this device" checkbox, Sign in button, Language select. | After a wrong password, focus stayed on Password and nothing was read; the error belonged to Email. Now a refused sign-in is an alert above the form, read at once ("Wrong email or password."), with no field marked, since it does not say which of the two was wrong. A field's own error (an empty field) still takes focus. Same for setup and Account. |
| Home | Focus on the heading "Good afternoon, Admin"; the title "Home · Pannier" is announced. Rail (complementary) with navigation "Main", areas named by their text; on a content page the list column, a navigation named "Content", reads collection links with their counts ("Authors, 2 documents"). Chart: a group with a summary, arrow-key help, and a table of the days. | None. |
| A collection table | Heading, New link, "Search articles", filter buttons with expanded state, a table with sort buttons and "Select …" checkboxes per row, the per-page select. | The table had no name ("table, 8 columns"); it is now named after the collection. Sorting is marked with `aria-sort`; the default order (newest created) has no column, so none is marked. |
| The editor | Focus on `<main>`, title announced; the Title field; regions per card ("Content", "Cover", "Search engines"); the formatting toolbar (one Tab stop, pressed states, shortcuts in titles); the Body text box (multiline); blocks as an ordered list "Sections" with a toggle ("1 Hero · …", expanded), Move, Duplicate and Remove buttons named after the block; the details rail's tabs and panel; the save bar's status as a polite live region. | Save and Publish read their key hints as part of the name ("Save command S"); the hints are now hidden and given as `aria-keyshortcuts`. An empty image field's "Choose…" and "Upload" had no field name, as the label pointed at a `div`; it is now a group named after the field. The search result preview was a live region and would have been read again in full while typing the title; it no longer is. |
| ⌘K | A dialog "Search" with a combobox, `aria-activedescendant` on the highlighted option ("Notes on the Analytical Engine, Articles"), groups "Records", and a polite result count ("2 results"). | None. The matched part of a title is a `<mark>`, which VoiceOver may read as "highlight". |
| Media | Heading, Upload, "Search files", a "File type" group of links with `aria-current` on the chosen one, and each file as a link with its name, type and size. | None. |
| A toast with Undo | The polite region reads "Removed item 2 from faq. To undo, press ⌘Z."; F6 lands on "Undo" (`aria-keyshortcuts` Meta+Z); ⌘Z restores the item, focuses it and reads "Restored item 2 to faq." | Undo could only be reached by tabbing to the end of the page; see [Toasts](#toasts). |

## Manual audit, 2026-12-09

A WCAG 2.2 AA pass by hand, for what axe cannot judge, without a screen reader.

**How.** The reference app ran locally on a copy of the demo database, in Chromium (a
private window, 1280px and 320px wide, light and dark). On every screen in the list
below, a script in the page listed the headings, landmarks, live regions, controls with
no name, targets under 24px, and the contrast of every visible text and control edge,
measured on the rendered colours. Native controls were measured on screenshots. The
same script applied the text-spacing values and looked for clipped text. The
keyboard was then used on every custom widget, checking where focus went after each
action. The code of the widgets was read against the ARIA Authoring Practices.

**Screens.** Sign-in (and a wrong password), Home, the articles table (search, Status
filter, column picker, sorting, selecting, bulk delete), the editor of an article (title,
slug, rich text with its toolbar and link form, date, author, tags, image, the search
result preview, the details rail and its tabs, the publishing menu and the schedule
dialog, the save bar) and of a page with blocks (move, duplicate, remove, the relations
inside a block, list items), Media and a media item (focal point), Users, Roles, Activity
(filters) and Account.

**Fixed.**

| Screen | Issue | WCAG | Severity |
| --- | --- | --- | --- |
| Editor, Activity, sidebar | Choosing a menu item removed the item that had focus. Focus fell to the page, and stayed there after a dialog the item opened (Schedule…) was closed. | 2.4.3 | High |
| Collection table | After a bulk action, or clearing the selection from its bar, focus fell to the page | 2.4.3 | Medium |
| Column picker | Moving a column to an end disabled the focused button, and focus fell to the page; the move was not read out | 2.4.3, 4.1.3 | Medium |
| Collection table, filters | A popover stayed open after Tab left it and could cover the next focused control | 2.4.11 | Medium |
| Collection table, Media | After a search or filter nothing said how many results there were | 4.1.3 | Medium |
| Editor, single relation | The picker was named by its label only ("Author Same in every language"), not its value | 4.1.2 | High |
| Editor, relation list | "Add tags" was named "Tags" | 2.5.3 | Medium |
| Editor, relation list | Moving or removing a document lost focus at the ends of the list and said nothing | 2.4.3, 4.1.3 | Medium |
| Editor, relation and image | Clearing a relation or removing an image lost focus | 2.4.3 | Low |
| Editor, rich text link | The link form's error was not tied to the field or read out | 3.3.1, 4.1.3 | Medium |
| Editor at 320px | The save bar's status was cut to "S…", including the warning that someone saved first | 1.4.10 | Medium |
| Menus | No down arrow to open, no Home and End | 2.1.1 (APG) | Low |

**Checked, nothing to fix.** Headings and landmarks on every screen; labels and help
tied to fields; the blocks' move, duplicate and remove (focus kept, announced, Alt+arrows,
the drag grip has buttons); the details rail's tabs; the Status filter's group; the
sign-in error (focus to the field, `aria-invalid`, described); autocomplete and paste
on sign-in; text contrast in both themes; field edges; the focus ring; the skeletons
under reduced motion; reflow at 320px and text spacing on Home, the table, the editor
and Media; target sizes (the 14px row checkboxes sit in 44px rows, which meets the
spacing exception).

**Open.**

- **Hover-only details.** The publish badge's sentence ("Published 2 days ago. The site
  shows the latest save.") and the "Same in every language" hint are only in `title`
  attributes. A keyboard user cannot reach them; the badge's word and the hint's text are
  visible (1.3.1, 4.1.2 in part). Why Publish is disabled is now text: the button reads
  "Published" when nothing changed, and when someone else saved first the save bar says
  "Load vN or save your changes first."; the button is described by the save bar.
- **The focal point** is a focusable `role="group"` worked with the arrow keys, with its
  position in a live region. A screen reader in browse mode may not pass the arrows to
  it; a pair of sliders (across, down) would be the standard pattern (4.1.2).
- **Selecting rows** says nothing about the bulk actions bar that appears under the
  table ("1 selected", Publish, Delete); the checkbox's state is read (4.1.3, advisory).
- **Revoking an API token** on a user removes the row whose button had focus; focus
  goes back to the page (2.4.3, low). Not fixed.
- **The editor's title** is a field without an edge until hovered or focused; it reads
  as the page's heading. It is named and works, but it looks like text (1.4.11,
  advisory).
- **Spinners** still turn under reduced motion (2.3.3 is AAA).
- **200% zoom and 400% zoom** were checked as their equivalents (640px and 320px wide
  layouts), not with the browser's zoom.

## Known gaps

- **Contrast.** axe reports the white initials on coloured avatars (9px, about 3.6:1)
  on Home and in a table's "By" column, and could not decide some other pairs
  (`incomplete`). These belong to the colour work on the tokens.
- **Screen readers.** No screen reader is used in these checks (manual review, no
  screen reader): the passes above read the browser's accessibility tree and the live
  regions. What VoiceOver or NVDA actually say, and in what order, is not verified.
- **The setup page** was reviewed in the code, not in the browser, since it needs a
  one-time link.
- **The rich text toolbar** has no shortcut from the text to the toolbar (Alt+F10 in
  some editors); Shift+Tab reaches it.

## Automated checks in CI

Browser tests in `admin/e2e/` run on every pull request (the "Browser tests" jobs that
`.github/workflows/ci.yml` starts from `e2e.yml`, in four parts side by side on the
binary of CI's Build job), and locally with:

```sh
make test-e2e                 # builds the admin, installs Chromium once, runs the tests
cd admin && npm run test:e2e  # the same, without building the admin first
cd admin && npm run test:e2e -- --shard=2/4  # one of CI's four parts
```

- **Setup** (`e2e/global-setup.ts`): builds the reference app in `app/` (or uses
  `PANNIER_E2E_BINARY`), migrates a new SQLite database in a temporary directory, creates
  a test admin with `pannier:user`, seeds the sample content, starts Pannier on a free port
  (never 8000, so `make dev` can keep running), signs in once and uploads an image for
  Media. The directory and the server are removed when the run ends. The admin under
  test is the one embedded in the binary, so run `npm run build` after changing
  `admin/src` (`make test-e2e` and CI do).
- **axe** (`e2e/axe.e2e.ts`): every screen listed under "How it is checked", with the
  WCAG 2.2 AA tags, in three projects: the light theme and the dark theme at 1280 px,
  and the light theme 320 px wide (1.4.10). A violation fails the test, with the rule and
  the element. Known violations can be allowed in `e2e/fixtures.ts`, each with its
  reason; the list is empty.
- **The keyboard** (`e2e/keyboard.e2e.ts`): after a navigation from the rail, the list column or the
  palette, focus is on the new page's heading; the rich text toolbar is one Tab stop,
  reached with Shift+Tab from the text, with the arrow keys inside; Escape closes the
  palette and a confirmation dialog and gives focus back to what opened it. From the
  manual audit: a menu opens with the down arrow, takes Home and End, and gives focus
  back to its button after an item opens a dialog; a popover closes when Tab leaves it;
  a moved column keeps focus and is announced; a search announces its result count;
  clearing the selection focuses the select-all checkbox; relation pickers carry their
  value and visible text in their names, and removing a related document keeps focus in
  the field and is announced.
- **The editor's tabs** (`e2e/tabs.e2e.ts`, ADR 0041): the tab bar is one Tab stop; the
  arrow keys, Home and End move between tabs and open them; Tab moves into the open
  panel; the open tab is in the address and survives a reload; a refused save opens the
  tab with the error, focuses the field and says so, and the error list's links do the
  same. axe checks an editor with tabs in all three projects.
- **Comparing versions** (`e2e/compare-versions.e2e.ts`, ADR 0024, note of 2026-12-15):
  the mode has no input and none of the editor's actions; the cursor starts on its
  heading; J and K, the arrows and the list of changes move it from change to change,
  and the counter follows; a restore keeps the cursor on its row; Escape leaves the mode
  and gives the cursor back to what opened it; every change has a word or an icon beside
  its colour. axe checks the mode, its list of changes, a version menu and Restore all
  in light and dark at 1280 and 1440, and at 390.
- **Time**: about 2.5 minutes for the 380 tests on a laptop with the binary built. In CI
  each of the four parts starts its own server and database and installs Chromium; the
  binary comes from the Build job.

What it needs, and why:

- `@playwright/test` 1.65.1 (Apache-2.0, released 2026-11-13): runs the tests in a real
  browser. axe's useful rules here (target size, reflow, contrast) need a real layout
  engine, which the admin's Vitest tests do not have. Only Chromium's headless shell is
  installed (about 100 MB); nothing ships in the binary.
- `@axe-core/playwright` 4.14.1 (MPL-2.0, released 2026-11-24, with `axe-core` 4.14.1 of
  2026-11-16): runs axe in the page Playwright drives, and reports its results to the
  test.

Both are development dependencies of `admin/`, pinned to exact versions at least two
weeks old when added (`npm install --before=2026-11-25`).

The same setup runs the passkey tests of [ADR 0038](adr/0038-accounts.md) phase 2a
(`e2e/passkeys.e2e.ts`): Chrome's WebAuthn emulation (a virtual authenticator, through
Playwright's CDP session) registers and signs in with a passkey without a hardware key or
any system dialog. The tests run on `http://localhost:<port>`, because WebAuthn refuses an
IP address as a relying party. The sign-in page's passkey button, the Account dialogs
(Confirm it's you, Name this passkey, Remove) and the Users list of a person's passkeys are
checked with axe there.

Two-step sign-in (phase 2b, `e2e/two-factor.e2e.ts`) needs no authenticator app: the test
reads the setup key the page shows and computes the codes itself (RFC 6238). It checks the
setup on Account, the code page by keyboard (the field is focused, a wrong code is said
under it, Enter submits, nothing submits by itself), a recovery code pasted in lower
case, and an administrator removing it on Users, with axe on each.

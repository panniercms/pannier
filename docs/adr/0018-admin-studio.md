# 18. The admin is a studio of panes

Status: accepted, 2026-12-07. Builds on [ADR 0011](0011-embedded-admin.md).
Layout superseded by ADR 0022.

## Context

The milestone 0 admin was a generic list-and-form CRUD screen. The project owner
called it the weakest part of Pannier and asked for an editing experience in the class
of Sanity Studio. The admin is what most people judge the project by.

## Decision

The admin is a studio, designed for Pannier (not a copy of any product):

- A top bar with the tools (Content, Users, Roles), a ⌘K command palette that jumps to
  any collection or document and searches every readable collection, a theme switch
  (light, dark, system) and the account menu.
- Content is three panes: collections, the open collection's documents (search, sort,
  paging), and the editor. A persistent Inertia layout keeps the panes mounted, so the
  list keeps its scroll and search while documents open. Narrow screens show the
  deepest pane with a way back.
- The editor shows the title as a heading, inputs chosen by field kind, a save bar with
  ⌘S, a warning before leaving unsaved changes, and a history panel. Any version opens
  read-only and can be restored; deleted documents stay reachable and can be restored
  too. Saves send the version they started from, and a stale save is refused with a
  message instead of overwriting someone else's work.
- Users, Roles (a permission matrix) and Your account (password, API tokens shown once)
  are part of the admin.
- Colours are CSS custom properties in one file (`admin/src/app.css`); the Inter font
  is bundled, so the admin works offline and behind strict networks. Icons are
  lucide-react. No component library: the primitives are in
  `admin/src/components/ui.tsx`.

## Consequences

- Every page is still an Inertia page fed by the same `store` calls as the API.
- The bundle is about 135 kB gzipped. Watch it as features land.

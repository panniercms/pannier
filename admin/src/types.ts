import type { Rule } from '@/lib/rules';

// Props the Go handlers send to the pages. Keep these in step with
// internal/adminui (adminui.go, content.go, people.go).

export type FieldKind =
    | 'text'
    | 'longtext'
    | 'slug'
    | 'select'
    | 'multiselect'
    | 'boolean'
    | 'integer'
    | 'decimal'
    | 'date'
    | 'datetime'
    | 'relation'
    | 'relations'
    | 'richtext'
    | 'media'
    | 'json'
    | 'email'
    | 'url'
    | 'color'
    | 'group'
    | 'blocks'
    | 'link';

export interface FieldMeta {
    name: string;
    kind: FieldKind;
    label: string;
    help: string;
    // The add button's own text in this language ("<field>.add" in a
    // translation file), for a relations field; else "Add {label}".
    addLabel?: string;
    required: boolean;
    // Left out of API responses to visitors without a token.
    private: boolean;
    options: string[] | null;
    // A select's colours by option (schema.OptionTones).
    tones?: Record<string, 'neutral' | 'strong' | 'accent' | 'success' | 'warning' | 'danger'>;
    target: string;
    source: string;
    maxLength: number;
    // Digits after the point, for a decimal field.
    places: number;
    // The value a new record starts with, or null.
    default: Value;
    // A site string's default (ADR 0040): what the site shows while the
    // field has no value in the locale nor any it falls back to.
    readDefault?: string;
    // For a media field, the file types it takes, such as "image/*", or
    // null for any type the library takes.
    accept: string[] | null;
    // For a media field, a link field that allows files or a rich text
    // field with images: the path of the library's folder its uploads go
    // in, such as "Covers" (ADR 0044), made on the first upload.
    uploadFolder?: string;
    // For a rich text field: whether its documents may hold images.
    images?: boolean;
    // For a group or blocks field (ADR 0025): how many items it needs once
    // it has any, and the most it holds. For a multi-select (ADR 0041), how
    // many options it needs once it has any, and the most, 0 for no limit.
    minItems?: number;
    maxItems?: number;
    // A group's sub-fields, described the same way.
    fields?: FieldMeta[];
    // A blocks field's block types.
    blocks?: BlockMeta[];
    // Where the editor draws a top-level field (docs/admin-layout.md): the
    // title of its card, empty for the first card; in the right column;
    // and, while empty, as a "+ Label" button under its card.
    section?: string;
    sidebar?: boolean;
    collapsed?: boolean;
    // The title of the editor's tab the field is in (ADR 0041), empty for
    // the first tab; and whether it takes half a card's width, which a
    // sub-field of an item may too.
    tab?: string;
    half?: boolean;
    // The blocks field that is the record's main content (ADR 0032, phase
    // 3, schema.PageLayout): its records open in Preview with an outline.
    pageLayout?: boolean;
    // The field holds a value per content locale (ADR 0029); others are
    // the same in every language.
    localized?: boolean;
    // A field Pannier added, such as seo_title with Collection.SEO. Its label
    // and help come from the server in the admin's language, like every
    // label (ADR 0036, section 4a).
    builtin?: boolean;
    // How the editor draws a field that is not plain text: "recordRef" picks
    // a page, stored as "collection:id", from targets (ADR 0033's redirects);
    // "locale" one of the content locales in options, or none for every
    // language (a redirect's Language).
    input?: 'recordRef' | 'locale';
    // For a select, what to show for an option that has a label, by value:
    // a locale's name for its code, or the label the application's
    // translations give (ADR 0036). An option without one shows its value.
    optionLabels?: Record<string, string>;
    targets?: RefTarget[];
    // For a link field (ADR 0040): what it may point at, in the order the
    // input offers them; targets are the collections of its record links.
    linkKinds?: LinkKind[];
    // Shown but not editable in the admin, such as a redirect's source.
    readOnly?: boolean;
    // The signed-in user's role may read the field but not change it
    // (ADR 0043): the input is read-only, lockedReason says why, and the
    // form does not send it when it saves.
    locked?: boolean;
    // A reference Pannier fills from a counter (ADR 0050): never edited.
    sequence?: boolean;
    // A field the record's actions set (schema.SetByActions, ADR 0050):
    // locked, and a select is shown as its option's badge.
    setByActions?: boolean;
    // A value the application's code works out (schema.SetByCode,
    // ADR 0050), such as a booking's total: locked, and shown as the
    // table shows it rather than as an input.
    setByCode?: boolean;
    // A value the site's code asks for (schema.UsedInCode): read-only once
    // saved, with Copy and Change…, which warns first.
    usedInCode?: boolean;
    lockedReason?: string;
    // Rules (ADR 0041, lib/rules.ts): the field is shown only while when
    // holds, and required while requiredWhen does; keepWhenHidden keeps a
    // hidden value rather than clearing it on save.
    when?: Rule;
    requiredWhen?: Rule;
    keepWhenHidden?: boolean;
}

// One block type of a blocks field, such as a hero or a gallery.
export interface BlockMeta {
    name: string;
    label: string;
    help: string;
    // URL of an image of the block, served by the app; empty without one.
    preview?: string;
    fields: FieldMeta[];
}

// An item of a group or blocks field: its sub-fields' values, the _key
// Pannier keeps across saves, and for blocks the block type.
export interface ListItem {
    _key: string;
    _type?: string;
    [field: string]: Value | undefined;
}

// A collection the user may read, with how many documents it holds. The
// content pages send these for the Content menu and home.
export interface CollectionSummary {
    name: string;
    label: string;
    singular: string;
    // A single collection holds at most one document, which opens directly.
    single: boolean;
    // The line icon the developer chose (schema.Collection.Icon), or ''.
    icon: string;
    // Its records are drafts until published (ADR 0024).
    drafts: boolean;
    count: number;
    canCreate: boolean;
}

// A collection's fields by name, for naming what a version changed
// (fieldNames in internal/adminui/adminui.go, lib/changes.ts).
export interface FieldNames {
    fields: Pick<FieldMeta, 'name' | 'label'>[];
    seo?: { fields: string[]; preview: boolean };
}

// A collection whose records a recordRef field may point at.
export interface RefTarget {
    name: string;
    label: string;
    singular: string;
}

export interface CollectionMeta {
    name: string;
    label: string;
    // For a single collection, its label.
    singular: string;
    single: boolean;
    // The line icon the developer chose (schema.Collection.Icon); '' when
    // the admin picks one from the name.
    icon: string;
    // Saves stay off the site until the record is published.
    drafts: boolean;
    // A data collection (ADR 0050): records that are not content.
    kind?: 'data';
    // Its versions keep which fields changed, not their values (ADR 0050).
    history?: 'changes';
    // Who owns a record means something here (ADR 0043): a role has own
    // grants on it, or it has drafts (My drafts). Only then does the admin
    // show the Owner row and the table's Mine.
    owned?: boolean;
    // Whether its records can be duplicated: not a single's, nor a
    // redirect, whose From address can have one redirect only.
    duplicable?: boolean;
    titleField: string;
    fields: FieldMeta[];
    // The fields the table shows after the title until an editor picks
    // others: schema.Collection.Columns, or up to three short fields.
    columns: string[];
    // With Collection.SEO or SiteSEO (ADR 0033): the search engine fields,
    // and whether the editor shows the search-result preview.
    seo?: { fields: string[]; preview: boolean };
    // Present when a field has a tab (ADR 0041): the editor shows a tab bar.
    // first renames the first tab ("Content" when empty).
    tabs?: { first: string };
    // A routed collection with drafts on a site with redirects (ADR 0033):
    // publishing at a new address adds a redirect, which the publish
    // dialog says first.
    autoRedirects?: boolean;
    // A page tree (ADR 0040, docs/trees.md): records sit under a parent
    // (the relation named parent), their paths made of slugs; depth is how
    // many levels it may have.
    tree?: { depth: number; slug: string; parent: string };
    // Its views besides the table (ADR 0050, section 4): the kinds on offer,
    // "table" first, and the one it opens in. Left out with the table only.
    views?: ViewKind[];
    defaultView?: ViewKind;
    // A timeline view: the start, end, lanes and tone fields it reads,
    // whether its range is date-times, and what one lane is called.
    timeline?: TimelineMeta;
    // Reverse fields (ADR 0041): read-only cards of what points at a record.
    reverse?: ReverseMeta[];
    // The labels of the fields the user's role may read but not change
    // (ADR 0043), which a copy leaves at their defaults.
    notCopied?: string[];
}

// A reverse field: the records of target whose field via points at the
// open record. Labels are in the editor's language.
export interface ReverseMeta {
    name: string;
    label: string;
    help: string;
    target: string;
    targetLabel: string;
    targetSingular: string;
    via: string;
    sidebar: boolean;
    tab: string;
    // "New article with this author".
    newLabel: string;
}

// A reverse field's value in the editor: the first records, their total,
// the target table's query that lists them all, and the query of the new
// record's editor that points here.
export interface ReverseValue {
    total: number;
    items: { id: string; title: Value; status?: PublishStatus }[];
    query: string;
    newQuery: string;
    canCreate: boolean;
}

// A page of a tree, as the tree view loads the pages under one parent.
export interface TreeNode {
    id: string;
    title: Value;
    // The page's working path in the content locale, or null without one.
    path: string | null;
    // The working copy's publishing state, in a collection with drafts.
    status?: PublishStatus;
    // How many pages sit directly under it.
    children: number;
    // A placeholder (ADR 0043): a page the user cannot open, shown with no
    // title, address or status only because pages of theirs are under it.
    unreachable?: boolean;
}

// A page above the open one, for the editor's breadcrumbs and the publish
// dialog's warning.
export interface TreeAncestor {
    id: string;
    title: Value;
    published: boolean;
}

// Where the open page sits in its tree (internal/adminui/tree.go).
export interface TreePlace {
    // The pages above it, root first. For a new page made inside another,
    // that page is the last.
    ancestors: TreeAncestor[];
    // The pages under it, which its parent cannot be.
    descendants: string[];
    // How many of them are on the site through it: unpublishing it takes
    // them off.
    publishedBelow: number;
    depth: number;
    // For a new page made inside another, that page's ID.
    parent?: string;
}

// A rich text document, as richtext/richtext.go describes it.
export interface RichTextNode {
    type: string;
    // An image node's attrs also hold "file", the library item it shows,
    // which the server adds on read; the editor reads it from the node, so
    // it is left out of this type to keep form values plain.
    attrs?: Record<string, string | number | boolean | null>;
    content?: RichTextNode[];
    text?: string;
    marks?: { type: string; attrs?: Record<string, string | number | boolean | null> }[];
}

export interface RichText extends RichTextNode {
    type: 'doc';
}

// A relations field holds a list of record IDs, a rich text field a
// document, a group or blocks field a list of items, a JSON field any JSON
// value (typed as Value here, since only its input reads it); every other
// kind one plain value.
export type Value = string | number | boolean | string[] | ListItem[] | RichText | LinkValue | null;

// A link field's value (ADR 0040, docs/links.md): a record, an address or a
// file. A read adds _url and _label, and _state for a target that is not
// published ("draft") or gone ("missing"); a save ignores them.
export type LinkKind = 'record' | 'url' | 'media';

export interface LinkValue {
    type: LinkKind;
    collection?: string;
    id?: string;
    fragment?: string;
    url?: string;
    label?: string;
    new_tab?: boolean;
    _url?: string | null;
    _label?: string | null;
    _state?: 'draft' | 'missing';
}

export type PannierRecord = Record<string, Value> & {
    id: string;
    _version: number;
    _created_at: string;
    _updated_at: string;
    _created_by?: string | null;
    _updated_by?: string | null;
};

export interface Page<T> {
    data: T[];
    total: number;
    limit: number;
    offset: number;
}

export interface Permission {
    allowed: boolean;
    reason: string;
    // Allowed for the records the user owns only (ADR 0043): each record
    // decides, on the document page.
    own?: boolean;
}

export interface Can {
    create: Permission;
    update: Permission;
    delete: Permission;
    // Sent for collections with drafts only.
    publish?: Permission;
    preview?: Permission;
    // Reading and writing the document's comments (ADR 0031, phase 3a).
    comment?: Permission;
}

// run is a record action's only one (ADR 0050); the matrix has no column for it.
export type Action = 'read' | 'create' | 'update' | 'delete' | 'publish' | 'preview' | 'approve' | 'run' | 'use';

export type Op = 'create' | 'update' | 'delete' | 'publish' | 'unpublish';

// What a working copy of a collection with drafts says about publishing,
// besides its fields (see lib/drafts.ts). A published copy, shown to
// someone who may not preview, has only _published_at and
// _first_published_at.
export type PublishStatus = 'draft' | 'published' | 'changed';

export interface ScheduleSummary {
    publish_at?: string;
    // The version a scheduled publish will publish.
    version?: number;
    unpublish_at?: string;
    error?: string;
}

export interface DraftInfo {
    _status?: PublishStatus;
    _published_version?: number | null;
    _published_at?: string | null;
    // When it was first published; it stays after an unpublish.
    _first_published_at?: string | null;
    _schedule?: ScheduleSummary | null;
}

// A schedule in full, as store/schedule.go describes it.
export interface Schedule {
    collection: string;
    record_id: string;
    action: 'publish' | 'unpublish';
    version?: number;
    at: string;
    actor_kind: string;
    actor_name: string;
    created_at: string;
    error?: string;
    failed_at?: string;
}

// A record the open one links to that is not published.
export interface UnpublishedLink {
    field: string;
    collection: string;
    id: string;
    title: Value;
    canPublish: boolean;
}

export interface Publication {
    schedules: Schedule[];
    unpublishedLinks: UnpublishedLink[];
}

export interface HistoryEntry {
    number: number;
    op: Op;
    actor: string;
    actorKind: 'user' | 'token' | 'system';
    changed: string[];
    createdAt: string;
    // The version keeps which fields changed, not their values (ADR 0050):
    // it cannot be opened, compared or restored.
    changesOnly?: boolean;
    // Why it was saved, when it was more than an edit (ADR 0052).
    cause?: HistoryCause;
    // Saved by a queued job or a workflow step (ADR 0050, section 6).
    via?: 'job' | 'workflow';
}

// Why a version was saved (ADR 0052), as History says it: the version a
// restore brought back; the record a copy was made from, with its title
// while it exists and may be opened; the release that published it, with
// its title now ('' once deleted), and whether its revert did.
export interface HistoryCause {
    restoredFrom?: number;
    copyOf?: string;
    original?: string;
    release?: string;
    releaseTitle?: string;
    reverted?: boolean;
    withoutApproval?: boolean;
    // The locale whose translation was removed, and its name.
    removedLocale?: string;
    removedLocaleLabel?: string;
    // The save included suggestions AI made in the form (ADR 0053): the
    // tasks and the model ("anthropic/claude-opus-5-5").
    ai?: { tasks: string[]; model: string };
}

// Titles of related records: field name → record ID → title.
export type Titles = Record<string, Record<string, Value>>;

// A collection's view of its records (ADR 0050, section 4).
export type ViewKind = 'table' | 'timeline';

export interface TimelineMeta {
    start: string;
    end: string;
    lanes: string;
    toneBy: string;
    dateTime: boolean;
    laneLabel: string;
}

// A timeline's two weeks (internal/adminui/timeline.go): the first day,
// the bars and lanes, how many records the range holds, and whether the
// person may move bars at all (a refusal still says why per record).
export interface TimelineProps {
    from: string;
    days: number;
    bars: TimelineBar[];
    lanes: TimelineLane[];
    total: number;
    truncated: boolean;
    canMove: boolean;
    // Whether the person may create a record from a free day (ideas #41),
    // as the table's New button.
    canCreate?: boolean;
    // The lanes' collection, and whether the person may add a lane there,
    // for the empty timeline's button.
    laneCollection?: string;
    canCreateLane?: boolean;
    // Dates the lanes' imported calendars block (ADR 0050, calendar sync).
    blocks?: TimelineBlock[];
    // blocksTruncated says only the first 5,000 are in blocks, and
    // blocksFailed that they could not be read, so free lanes may not be.
    blocksTruncated?: boolean;
    blocksFailed?: boolean;
    // Calendar sync's page, for whoever may open it.
    calendarSync?: string;
}

// TimelineBlock is a range an imported calendar blocks in a lane.
export interface TimelineBlock {
    sourceId: string;
    source: string;
    lane: string;
    start: string;
    end: string;
}

export interface TimelineBar {
    id: string;
    title: Value;
    // The bar's text, from the collection's BarText, in the editor's
    // language.
    text?: string;
    start: string;
    end: string;
    lane: string;
    tone?: Value;
    // False for a record a NoOverlap rule leaves out (a cancelled
    // booking), which leaves its lane free.
    blocks: boolean;
    // What its card shows on hover and focus: the table's columns less
    // what the bar shows, written by the server, only what the person may
    // read.
    card?: TimelineCardEntry[];
}

// TimelineCardEntry is one field on a bar's card: a select's option (shown
// as a badge) or a date-time's instant (written in the browser's zone)
// besides the written value.
export interface TimelineCardEntry {
    field: string;
    label: string;
    value: string;
    option?: string;
    instant?: string;
}

export interface TimelineLane {
    id: string;
    title: Value;
    note?: string;
}

export interface ListProps {
    page: Page<PannierRecord>;
    titles: Titles;
    // Who else has the page's records open, by record ID (ADR 0028).
    presence?: ListPresence;
    search: string;
    sort: string;
    canCreate: boolean;
    // Parts of the view in the URL that could not be applied, such as a
    // filter on a field that was removed, each as a sentence.
    problems: string[];
    // On a document page: the documents before and after the open one in
    // this list, each with the list offset that shows it, or null at
    // either end and for a document the list does not show.
    neighbours?: { previous: Neighbour | null; next: Neighbour | null };
    // The collection page's table (internal/adminui/table.go) also has:
    // the filters and statuses that apply, the media items its rows show,
    // who saved each record last, the titles of records that relation
    // filters name, and what the user may do.
    filters?: ListFilter[];
    status?: string[];
    media?: Record<string, MediaItem>;
    savers?: Record<string, { kind: string; name: string }>;
    filterTitles?: Titles;
    can?: Can;
    // The application's record actions the user may run (ADR 0050), and by
    // record ID those that apply to it, for its row menu.
    actions?: ActionMeta[];
    actionsFor?: Record<string, string[]>;
    // The confirmations their row menus ask, by record and action.
    actionConfirms?: Record<string, Record<string, string>>;
    // The view shown, and a timeline's records when it is the timeline.
    view?: ViewKind;
    timeline?: TimelineProps;
}

// A record action an application declares in Go (ADR 0050, section 3), as
// the admin draws it.
export interface ActionMeta {
    id: string;
    label: string;
    icon: string;
    tone: '' | 'primary' | 'danger';
    // It runs on a selection too.
    bulk: boolean;
    // It asks first; confirmText is the question for the editor's record.
    // In a table it may ask (an action's own question can be for some
    // records only): the row's question is in actionConfirms.
    confirm: boolean;
    confirmText?: string;
    // Its small form.
    fields: FieldMeta[];
}

// One filter of the list's view, as ADR 0023 writes it:
// filter[path][op]=value, repeated for several values.
export interface ListFilter {
    path: string;
    op: string;
    values: string[];
}

export interface Neighbour {
    id: string;
    title: Value;
    offset: number;
}

// Someone else with a document open (ADR 0028). Self marks the user's own
// other tabs; editing means unsaved changes.
export interface PresencePerson {
    name: string;
    editing: boolean;
    since: string;
    self: boolean;
}

// Who has which records of a collection open: record ID → people.
export type ListPresence = Record<string, { name: string; editing: boolean }[]>;

export interface RelationOption {
    id: string;
    title: string | null;
    // The record's address on the site, from a picker of a routed
    // collection, for a rich text link to it.
    url?: string | null;
}

export interface DocumentProps {
    record: PannierRecord | null;
    history: HistoryEntry[];
    // A version number when an old version is shown read-only, else 0.
    viewing: number;
    // The newest version number, 0 for a new record.
    latest: number;
    deleted: boolean;
    options: Record<string, RelationOption[]>;
    titles?: Titles;
    // Related records that exist but the user cannot open (ADR 0043): a
    // relation's IDs and a link's "collection:id".
    unreachable?: string[];
    // Library items the record's media fields point at, by ID.
    media?: Record<string, MediaItem>;
    // What the media pickers may do, when the collection has media fields.
    library: (MediaLimits & { canRead: boolean; canUpload: boolean; canUpdate?: boolean }) | null;
    // AI's phase 2 tasks for this person (ADR 0053), on a saved record:
    // the fields whose menu offers Shorten, Rewrite and Fix spelling, the
    // search engine fields Suggest fills, and the longest instruction
    // Rewrite takes. Absent without AI.
    ai?: { edit: string[]; seo: string[]; instruction: number };
    // The collections a rich text link may point at: the routed ones the
    // user may read, for a collection with rich text.
    linkTargets?: RefTarget[];
    can: Can;
    // For the current version of a record in a collection with drafts.
    publication?: Publication;
    // For a new document of a single collection: its deleted record's last
    // version, which can be restored instead.
    restorable?: { id: string; number: number };
    // The records that point at this one, for a record that is not deleted.
    usedBy?: UsedBy;
    // The application's record actions that apply to the record (ADR 0050).
    actions?: ActionMeta[];
    // The reverse fields the reader may see (ADR 0041), by name, for the
    // current version of a record.
    reverse?: Record<string, ReverseValue>;
    // For a new record opened from a reverse field's card: the values its
    // form starts with, such as the author.
    prefill?: Record<string, Value>;
    // For a record of a collection with localized fields, when the site
    // has more than one content locale (internal/adminui/locales.go).
    locale?: DocumentLocale;
    // The published record's address on the site (_url), for "Open on
    // site", when its collection has a route.
    siteURL?: string;
    // Live preview (ADR 0032), when the collection has a preview template.
    preview?: PreviewConfig;
    // For a redirect (ADR 0033): the addresses its target redirects
    // through, empty when it leads straight to a page.
    redirectChain?: string[];
    // For a page of a tree collection (ADR 0040).
    tree?: TreePlace;
    // For a form (ADR 0034): its submissions' counts and what the reader
    // may do with them.
    submissions?: FormSubmissions;
    // Who owns the record (ADR 0043), when the reader may see it: the
    // user, whether the reader may give it to someone else (which needs
    // Edit on every record), whom to, and otherwise why not.
    owner?: DocumentOwner | null;
    // Where the record stands in its collection's review workflow (ADR
    // 0031, phase 3b), when the collection has one and the reader sees its
    // working copy.
    review?: DocumentReview;
    // Releases (ADR 0031, section 3): those that hold the document, and
    // the open ones it may be added to, when the reader may read releases.
    releases?: DocumentReleases;
    // The publish gate of the collection's review workflow: publishing
    // needs an approved save, or a full-access role's reason (bypass).
    gate?: { workflow: string; bypass: Permission };
}

// Review workflows (ADR 0031, phase 3b).
export interface WorkflowStage {
    key: string;
    label: string;
    publishable?: boolean;
    approvals?: number;
    approvers?: string[];
    self_approval?: boolean;
}

export interface Workflow {
    id: string;
    name: string;
    label: string;
    collections: string[];
    stages: WorkflowStage[];
    created_at: string;
    updated_at: string;
}

export interface ReviewActor {
    kind: 'user' | 'token' | 'system';
    id?: string;
    name: string;
}

export interface Review {
    id: string;
    version: number;
    verdict: 'approve' | 'request_changes';
    author: ReviewActor;
    role?: string;
    body: string;
    created_at: string;
    // The approval counts towards the latest save's approvals now.
    counts: boolean;
}

export interface DocumentReview {
    workflow: Workflow;
    // The stage of the latest save, which is version.
    stage: string;
    version: number;
    movedBy: ReviewActor | null;
    movedAt: string | null;
    // The latest save may be published.
    approved: boolean;
    approvals: number;
    needed: number;
    // The stage approving leads to.
    next: string;
    reviews: Review[];
    me: { kind: string; id: string };
    can: { move: Permission; approve: Permission; bypass: Permission };
}

// A document waiting for the reader's approval, on My reviews.
export interface WaitingReviewItem {
    collection: string;
    collectionLabel: string;
    id: string;
    title: string;
    stage: WorkflowStage;
    approval: WorkflowStage;
    version: number;
    approvals: number;
    needed: number;
    movedBy: ReviewActor | null;
    movedAt: string;
    url: string;
}

export interface DocumentOwner {
    id: string;
    name: string | null;
    change: boolean;
    options?: OwnerOption[];
    reason?: string;
}

export interface FormSubmissions {
    // Total and new leave spam out; all counts every submission.
    total?: number;
    new?: number;
    spam?: number;
    all?: number;
    canRead: boolean;
    canDelete: boolean;
    href: string;
}

// A page whose address publishing changes (ADR 0033): publishing adds a
// redirect from the old path unless the editor says not to.
export interface PageMove {
    // The content locale's code, empty in a site without locales.
    locale: string;
    from: string;
    to: string;
}

// A content locale (ADR 0029), as pannier.locales lists them.
export interface ContentLocale {
    code: string;
    // Shown as written: each language's own name, such as "Ελληνικά".
    label: string;
    default: boolean;
    // "rtl" for a language written right to left, judged by the server
    // from its script.
    dir: 'ltr' | 'rtl';
}

// What the editor knows about a record's locales.
export interface DocumentLocale {
    // The locale on view.
    current: string;
    // Each localized field's value in every locale, null where untranslated.
    values: Record<string, Record<string, Value>>;
    // By locale: whether the record has no values in it, the localized
    // fields whose default-locale value changed after it was last edited,
    // and whether the user may edit it (shared fields count as the default
    // locale), with the reason.
    locales: Record<string, { missing: boolean; outdated: string[]; canEdit: boolean; reason: string }>;
}

// What the Search engines card shows (ADR 0033): the record's address
// and its _seo, resolved on the server from the unsaved form, what each
// empty field falls back to, and the checks.
export interface SEOPreview {
    url: string | null;
    // Whether search engines may index the site at all (Site.Index).
    indexed: boolean;
    seo: {
        title: string;
        description: string | null;
        canonical: string | null;
        robots: string;
        image: { url: string; width: number; height: number; alt: string } | null;
        og: { site_name?: string; title?: string; description?: string };
    };
    // By field name: what an empty search engine field gives.
    fallbacks?: Record<string, SEOFallback>;
    checks?: SEOCheck[];
    // The library items of suggested images, by ID.
    media?: Record<string, MediaItem>;
}

// SEOFallback is what an empty search engine field falls back to: text,
// or a media item's ID; where from ("generator", "title", "field", "site",
// "search_title", "search_description") with the field's label; and
// whether "Use suggestion" may copy it into the field.
export interface SEOFallback {
    value: string;
    from: string;
    field?: string;
    suggest: boolean;
}

// SEOCheck is one of the server's search engine checks: its name (as
// Site.Checks takes it), "warning" or "info", the field it is about, if
// any, and what to do, in the editor's language.
export interface SEOCheck {
    name: string;
    level: 'warning' | 'info';
    field: string;
    message: string;
}

// Records whose relations point at a record: the first few, and how many
// there are in all (store.UsedBy).
export interface UsedBy {
    records: { collection: string; id: string; title: Value }[];
    total: number;
}

// An item of the media library, as store/media.go describes it.
export interface MediaItem {
    id: string;
    _version: number;
    filename: string;
    mime_type: string;
    size: number;
    width: number | null;
    height: number | null;
    // In the content locale on view, or the one it falls back to (ADR
    // 0055, section 6).
    alt: string | null;
    caption: string | null;
    // Where the image's subject is, as fractions of its width and height
    // from the top left, or null for the centre (ADR 0026).
    focal_point: FocalPoint | null;
    // The folder the file is in, or null at the top level (ADR 0044).
    // Left out of an expanded media field.
    folder?: MediaFolderRef | null;
    url: string | null;
    // The image's resized copies by preset name, or null for a file that
    // cannot be resized.
    variants: Record<string, MediaVariant> | null;
    _created_at: string;
    _updated_at: string;
    _created_by?: string | null;
    _updated_by?: string | null;
}

export interface FocalPoint {
    x: number;
    y: number;
}

// MediaFolderRef is the folder a file is in: its names from the top level.
export interface MediaFolderRef {
    id: string;
    name: string;
    path: string[];
}

// MediaFolder is a folder of the library as the tree shows it, with how
// many files it holds itself.
export interface MediaFolder extends MediaFolderRef {
    parent: string | null;
    files: number;
}

// MediaFolders are the library's folders, a parent before those inside it.
export interface MediaFolders {
    list: MediaFolder[];
    // Files at the top level, in no folder.
    rootFiles: number;
    // Files in the whole library, in any folder: what the top level lists.
    total?: number;
    // How deep folders nest: a folder at the top level is at depth 1.
    maxDepth: number;
}

export interface MediaVariant {
    url: string;
    width: number;
    height: number;
}

// A preset that crops to a fixed shape, which the focal point editor
// previews.
export interface CropPreset {
    name: string;
    width: number;
    height: number;
}

export interface MediaLimits {
    types: string[];
    maxSize: number;
}

export interface ActivityEntry {
    collection: string;
    collectionLabel: string;
    singular: string;
    id: string;
    title: Value;
    number: number;
    op: Op;
    actor: string;
    actorKind: HistoryEntry['actorKind'];
    changed: string[];
    createdAt: string;
}

export interface CurrentUser {
    id: string;
    name: string;
    email: string;
    role: string;
    roleLabel: string;
}

// ViewingAs is the user an administrator views the admin as, read-only.
export interface ViewingAs {
    id: string;
    name: string;
    roleLabel: string;
    // The administrator's name.
    by: string;
}

// The "View as" page (ADR 0043): what a user may do, with reasons.
export type Reach = 'none' | 'own' | 'all';

export interface AccessAction {
    action: Action;
    allowed: boolean;
    reach: Reach;
    reason: string;
    // An application's record rule narrows the action further; outside
    // is why a record outside it is refused.
    narrowed?: boolean;
    outside?: string;
}

export interface AccessCollection {
    name: string;
    label: string;
    drafts: boolean;
    single: boolean;
    actions: AccessAction[];
    fields: { path: string; label: string; state: 'read' | 'hidden'; application: boolean; reason: string }[];
}

export interface AccessTool {
    subject: string;
    label: string;
    actions: { action: Action; allowed: boolean; reason: string }[];
}

export interface SharedProps {
    pannier: {
        name: string;
        path: string;
        // The collections the user may read, and whether they may create
        // in each.
        collections: {
            name: string;
            label: string;
            singular: string;
            single: boolean;
            drafts: boolean;
            canCreate: boolean;
            // The sidebar group (schema.Collection's Group) and its label in
            // the person's language; both '' for the default group, Content.
            group: string;
            groupLabel: string;
            // The line icon the developer chose (schema.Collection.Icon,
            // one of lib/collectionIcon.ts's icons); '' when the admin
            // picks one from the name.
            icon: string;
        }[];
        tools: {
            users: boolean;
            roles: boolean;
            media: boolean;
            activity: boolean;
            mail: boolean;
            system: boolean;
            submissions: boolean;
            // Review workflows (ADR 0031): the Workflows tool, and My
            // reviews.
            workflows: boolean;
            reviews: boolean;
            // Settings → Webhooks (ADR 0045).
            webhooks: boolean;
            // Releases (ADR 0031, section 3).
            releases: boolean;
            // Settings → Jobs (ADR 0050, section 6).
            jobs: boolean;
            // Settings → AI (ADR 0053).
            ai: boolean;
        };
        // The content locales, the default first among them; empty for a
        // site in one language.
        locales: ContentLocale[];
        // The language content is written in by default: the default
        // locale, or an empty code when the site names none (lang="").
        content: { code: string; dir: 'ltr' | 'rtl' };
        // The interface language (ADR 0036): its tag and direction, and the
        // locale dates and numbers are written in.
        language: { tag: string; dir: 'ltr' | 'rtl'; format: string };
        // The unread notifications the user may see (ADR 0042); null for
        // guests.
        notifications: { unread: number } | null;
        // Whom a full-access administrator views the admin as (ADR 0043),
        // for the banner; null otherwise. viewAs says whether "View as" is
        // offered to the signed-in user.
        viewingAs: ViewingAs | null;
        viewAs: boolean;
        // The site strings collection, whose links open the string
        // translation screen (ADR 0046); '' without one.
        strings: string;
        // AI in the editor for this person (ADR 0053): the model, and the
        // longer side of the image copy Alt text sends; null when no AI
        // control shows.
        ai?: { model: string; edge: number } | null;
    };
    auth: { user: CurrentUser | null };
    // token is a new API token, and link a new invite or reset link (ADR
    // 0038), each shown once.
    // tokenAudience is "agent" when token is a new agent token (ADR 0039).
    // recoveryCodes are new recovery codes, one a line, shown once (ADR
    // 0038, phase 2b).
    flash: {
        status: string;
        error: string;
        token: string;
        tokenAudience?: string;
        link: string;
        recoveryCodes?: string;
    };
    errors: Record<string, string>;
    [key: string]: unknown;
}

export interface UserRow {
    id: string;
    name: string;
    email: string;
    role: string;
    // The admin language the user chose, or "" for Automatic.
    language: string;
    isSelf: boolean;
    // A service account (ADR 0031): it cannot sign in, and owns tokens.
    service: boolean;
    createdAt: string;
    // When the user was deactivated (ADR 0038), or null for an active user,
    // and who did it, on Users.
    deactivatedAt: string | null;
    deactivatedBy?: string;
    // On Users' list: their role requires two-step sign-in and they have
    // not set it up yet (ADR 0038, note of 2026-12-11).
    missingSecondFactor?: boolean;
    // On the selected user of Users: whether your role covers theirs, so
    // you may deactivate, reactivate or sign them out, and how many
    // schedules they set that have not run yet.
    manageable?: boolean;
    schedules?: number;
    // On the selected user of Users: their passkeys, and whether they still
    // have a password (ADR 0038, phase 2a).
    passkeys?: PasskeyRow[];
    hasPassword?: boolean;
    // Whether they have two-step sign-in on (ADR 0038, phase 2b).
    secondFactor?: boolean;
    // On the selected user of Users and on Account: the records they own
    // by collection, and the people those can be given to (ADR 0043).
    owned?: OwnedRecords[];
    owners?: OwnerOption[];
}

// Records a user owns in one collection (ADR 0043).
export interface OwnedRecords {
    name: string;
    label: string;
    count: number;
}

// Someone records can be given to.
export interface OwnerOption {
    id: string;
    name: string;
}

// What Account shows about two-step sign-in (ADR 0038, phase 2b): never the
// secret or a code.
export interface AccountSecondFactor {
    on: boolean;
    confirmedAt: string | null;
    recoveryLeft: number;
    recoveryTotal: number;
    // Whether the secret can be read with APP_KEY: "previous_key" still
    // works; "unreadable" means codes cannot be checked any more.
    state: 'ok' | 'previous_key' | 'unreadable';
    digits: number;
}

// A new TOTP secret to set up, from the server: the secret, in groups of
// four, the otpauth URI and the QR code's path data.
export interface TOTPSetup {
    secret: string;
    grouped: string;
    uri: string;
    qr: { size: number; path: string };
}

// A passkey (ADR 0038, phase 2a), without its key.
export interface PasskeyRow {
    id: string;
    name: string;
    createdAt: string;
    lastUsedAt: string | null;
    lastUsedIp: string | null;
    // Whether the authenticator says it is backed up (synced).
    synced: boolean;
}

// What Account shows about passkeys.
// What "Confirm it's you" needs to know about the signed-in person: until
// when they need not confirm again, and how they can.
export interface ConfirmIdentityState {
    confirmedUntil: string | null;
    hasPassword: boolean;
    hasPasskeys: boolean;
}

export interface AccountPasskeys {
    // Whether passkeys can be used on this site: APP_URL names a host.
    available: boolean;
    list: PasskeyRow[];
    hasPassword: boolean;
    // Until when you may add passkeys or remove your password without
    // proving who you are again, or null.
    confirmedUntil: string | null;
    // How many passkeys someone without a password keeps.
    minimum: number;
}

// A filter of the Users list, with how many it holds: active, invited and
// deactivated (ADR 0038).
// A pending invite on Users (ADR 0038): nobody accepted or revoked it yet.
export interface InviteRow {
    id: string;
    email: string;
    role: string;
    // A suggested name, and the admin language chosen ("" for Automatic).
    name: string;
    language: string;
    invitedBy: string;
    createdAt: string;
    // When its current link was made, and until when it works.
    updatedAt: string;
    expiresAt: string;
    expired: boolean;
    // How its current link went out: "mail" or "shown".
    delivery: string;
    // Whether your role covers the invited role, so you may re-send or
    // revoke it.
    manageable: boolean;
}

export interface UserStatusOption {
    name: string;
    count: number;
}

// An admin language a picker offers (ADR 0036): its name is in itself.
export interface LanguageOption {
    tag: string;
    name: string;
    dir: 'ltr' | 'rtl';
}

export interface Token {
    id: string;
    user_id: string;
    name: string;
    role: string;
    // The token's permissions, narrower than its role (ADR 0031), or null
    // for everything its role allows.
    permissions: Permissions | null;
    // Where it works (ADR 0039): the REST API, or the MCP endpoint and
    // pannier:mcp for an agent.
    audience: 'api' | 'agent';
    // The collections whose private fields an agent token reads ('*' for
    // every one), or null for none.
    private: string[] | null;
    // When it stops working, or null for never; and whether it has.
    expires_at: string | null;
    expired: boolean;
    // The days it was given when made or last rotated; 0 for never.
    lifetime_days: number;
    // Requests a minute, or null for the site's limit.
    rate_limit: number | null;
    rotated_at: string | null;
    // Until when the secret from before the latest rotation still works,
    // or null.
    previous_until: string | null;
    last_used_at: string | null;
    // The address it was last used from, as the audit IP setting keeps it.
    last_used_ip: string | null;
    created_at: string;
}

// What the token form offers (internal/adminui/tokens.go).
export interface TokenFormOptions {
    // Lifetimes in days, besides never; and the default.
    lifetimes: number[];
    defaultLifetime: number;
    // Rotation grace periods in hours; and the default.
    graces: number[];
    defaultGrace: number;
    // The site's limit on each token, requests a minute; 0 for none.
    rateLimit: number;
    // The rows of the permission matrix.
    subjects: Subject[];
    // Agent tokens (ADR 0039), or null when the site has agents off.
    agents: AgentTokenOptions | null;
    // Creating or rotating a token needs "Confirm it's you" (ADR 0038,
    // note of 2026-12-11): the signed-in person's state.
    identity: ConfirmIdentityState;
}

export interface AgentTokenOptions {
    // The MCP endpoint's address, and the stdio command.
    endpoint: string;
    command: string;
    defaultLifetime: number;
    // The collections that have private fields.
    private: string[];
}

export interface RoleOption {
    name: string;
    label: string;
    description: string;
    assignable: boolean;
    // The content locales the role writes (ADR 0029); empty is every one.
    locales: string[];
    super: boolean;
    // What the role allows, so a token of it may be narrowed (ADR 0031).
    permissions: Permissions;
}

// A permission as stored: an action, or its own form ("update:own", ADR
// 0043), granted for the records the user owns only.
export type Grant = Action | `${Action}:own`;

export type Permissions = Record<string, Grant[]>;

export interface RoleRow {
    name: string;
    label: string;
    description: string;
    super: boolean;
    permissions: Permissions;
    users: number;
    builtIn: boolean;
    editable: boolean;
    // The built-in role of visitors without a token: it may only read named
    // collections and the media library, and nobody is given it.
    public: boolean;
    // The content locales the role may edit; empty means every one.
    locales: string[];
    // Field rules (ADR 0043).
    fields: FieldRules;
    // "Require two-step sign-in" (ADR 0038, note of 2026-12-11), off by
    // default, and how many of its people have no second factor yet.
    requireSecondFactor: boolean;
    withoutSecondFactor: number;
}

export interface Subject {
    name: string;
    label: string;
    // Submissions are the forms' (ADR 0034): every form, then each form.
    group: 'content' | 'system' | 'submissions' | 'actions' | 'ai';
    // Publish and Read drafts apply to it.
    drafts: boolean;
    // A collection's fields, as the roles matrix unfolds them (ADR 0043).
    fields?: MatrixField[];
    // Its records have owners, so read, update, delete, publish and read
    // drafts may be given for own records only (ADR 0043).
    owned?: boolean;
}

// One field of a collection in the roles matrix (ADR 0043): its rule path
// ("slug", "sections.caption", "body.quote.source"), label, depth (1 for a
// sub-field of a group or block type), whether it may never be hidden
// (the title, a slug's source, a tree's parent), whether it is required
// without a default, and the fields whose When rule names it.
export interface MatrixField {
    path: string;
    label: string;
    depth: number;
    neverHidden?: boolean;
    required?: boolean;
    namedBy?: string[];
}

// What a role may do with a field: editable is the absence of a rule.
export type FieldState = 'read' | 'hidden';

// A role's field rules: collection to field path to state.
export type FieldRules = Record<string, Record<string, FieldState>>;

export type Decisions = Record<Action, Permission>;

// The home page's dashboard (internal/adminui/dashboard.go). Days are UTC
// days, as YYYY-MM-DD.
// The home dashboard (ADR 0047): the layout the reader sees, each placed
// widget's data, and the widgets they may add.
export type WidgetSize = 'small' | 'medium' | 'wide' | 'full';

export interface Placement {
    // Unique in the layout: the widget's ID for a widget placed once.
    id: string;
    widget: string;
    size: WidgetSize;
    settings?: Record<string, string | number>;
}

export interface DashboardLayout {
    version: number;
    widgets: Placement[];
    // Where it comes from: the reader's own, their role's default, the
    // site's default, Pannier's.
    source: 'user' | 'role' | 'site' | 'pannier';
    // Whether the page edits the reader's own layout or a default.
    editing: 'mine' | 'default';
    // The role whose default is edited, or '' for the site's.
    role: string;
}

// A role the default dashboard may be set for.
export interface DashboardRole {
    name: string;
    label: string;
}

// What an application's widget shows (pannier.WidgetView, ADR 0047 phase
// 2): one of a few views the admin draws itself. Text is plain text.
export type AppWidgetView =
    | {
          view: 'figures';
          figures: { label: string; value: number | string; note: string; link: string }[];
      }
    | {
          view: 'list';
          items: { title: string; meta: string; link: string }[];
          empty: string;
          more: { label: string; link: string } | null;
      }
    | { view: 'links'; links: { label: string; link: string }[] }
    | { view: 'text'; text: string; link: string; linkText: string };

// A placed widget's data, or why it could not be loaded.
export type WidgetResult = { data: unknown; error?: undefined } | { error: string; data?: undefined };

export interface WidgetSetting {
    name: string;
    label: string;
    kind: 'choice' | 'number' | 'text' | 'link';
    required: boolean;
    default: string | number | null;
    min: number;
    max: number;
    maxLength: number;
    multiline: boolean;
    options?: { value: string; label: string }[];
}

// A widget of the gallery, in the reader's language.
export interface WidgetDef {
    id: string;
    title: string;
    description: string;
    sizes: WidgetSize[];
    size: WidgetSize;
    multiple: boolean;
    settings: WidgetSetting[];
}

// The data of the built-in widgets (internal/adminui/widgets.go).
export interface ActivityWidget {
    // The chart's period in days, one of ranges.
    days: number;
    ranges: number[];
    activity: {
        series: { day: string; saves: number; publishes: number }[];
        saves: number;
        publishes: number;
    };
}

export interface PipelineEntry {
    collection: string;
    label: string;
    singular: string;
    single: boolean;
    drafts: number;
    changed: number;
    scheduled: number;
    stale: number;
}

export interface AttentionWidget {
    stale: { collection: string; label: string; stale: number }[];
    // How long a draft sits untouched before it counts as stale.
    staleDays: number;
    missingAlt: number;
}

export interface ContributorsWidget {
    days: number;
    contributors: { name: string; kind: HistoryEntry['actorKind']; saves: number }[];
}

export interface MediaWidget {
    files: number;
    bytes: number;
    missingAlt: number;
}

export interface WidgetRecord {
    collection: string;
    collectionLabel?: string;
    id: string;
    title: Value;
    status?: string;
    createdAt: string;
    updatedAt: string;
}

export interface LatestWidget {
    collection: string;
    label: string;
    singular: string;
    total: number;
    canCreate: boolean;
    items: WidgetRecord[];
}

// The Today widget (ADR 0050, phase 3): a collection's day on its timeline.
export interface TodayRecord {
    id: string;
    title: Value;
    lane: string;
    laneTitle: Value;
    text?: string;
    // A sequence field, such as a booking's reference.
    code?: Value;
}

export interface TodayLane {
    id: string;
    title: Value;
    note?: string;
}

export interface TodayWidget {
    collection: string;
    label: string;
    singular: string;
    laneCollection: string;
    laneLabel: string;
    day: string;
    from: string;
    dateTime: boolean;
    arriving: { count: number; items: TodayRecord[] };
    leaving: { count: number; items: TodayRecord[] };
    staying: { count: number; items: TodayRecord[] };
    free: { count: number; items: TodayLane[] };
}

export interface ScheduledItem {
    collection: string;
    collectionLabel: string;
    id: string;
    title: Value;
    action: 'publish' | 'unpublish';
    at: string;
    actor: string;
    actorKind: HistoryEntry['actorKind'];
    failedAt?: string;
    error?: string;
}

// The activity log (ADR 0031): versions and audit events, merged. Keep in
// step with store/log.go and internal/adminui/activity.go.
export type Via =
    | 'admin'
    | 'api'
    | 'local'
    | 'cli'
    | 'schedule'
    | 'system'
    | 'agent'
    | 'release'
    | 'action'
    | 'job'
    | 'workflow';

export interface LogActor {
    kind: 'user' | 'token' | 'system' | 'guest' | '';
    id?: string;
    name: string;
}

export interface LogEntry {
    kind: 'version' | 'event';
    id: string;
    created_at: string;
    // What happened, such as "record.published" or "auth.sign_in_failed".
    event: string;
    outcome: 'ok' | 'failed' | 'denied';
    actor: LogActor;
    subject?: string;
    subject_id?: string;
    title?: string;
    changeset_id?: string;
    via?: Via;
    ip?: string;
    user_agent?: string;
    host?: string;
    note?: string;
    number?: number;
    op?: string;
    changed?: string[];
    // Why a record's version was saved, when it was more than an edit (ADR
    // 0052). data then has release_title and original when they resolve.
    cause?: VersionCause;
    data: Record<string, unknown> | null;
}

export interface VersionCause {
    restored_from?: number;
    copy_of?: string;
    release?: string;
    reverted?: boolean;
    without_approval?: boolean;
    removed_locale?: string;
    // A save with AI's suggestions (ADR 0053), as the form reported them.
    ai?: { tasks: string[]; fields: string[]; model: string };
}

// The AI settings screen (ADR 0053). The key never comes to the page.
export interface AISettings {
    provider: string;
    model: string;
    modelInUse: string;
    base_url: string;
    monthly_tokens: number | null;
    daily_requests: number | null;
    // The reasoning setting an OpenAI-compatible service is sent ('' for
    // its default), and the speed ('' for Standard, or 'fast').
    reasoning: string;
    speed: string;
    key: {
        state: 'none' | 'set' | 'env' | 'unreadable' | 'previous_key';
        hint: string;
        setAt: string | null;
        setBy: string;
    };
    locked: Record<string, string>;
    on: boolean;
    updatedAt: string | null;
    updatedBy: string;
}

// The System page's AI section (ADR 0053).
export interface AISystem {
    on: boolean;
    provider: string;
    model: string;
    baseURL: string;
    monthlyTokens: number | null;
    dailyRequests: number | null;
    edge: number;
    locked: Record<string, string>;
    usage: {
        start: string;
        tokens: number;
        requests: number;
        models: {
            provider: string;
            model: string;
            requests: number;
            failed: number;
            input_tokens: number;
            output_tokens: number;
        }[];
        people: { user_id: string; name: string; requests: number; input_tokens: number; output_tokens: number }[];
    };
}

// One line of the Activity view: the versions of one changeset, or one
// audit event.
export interface LogGroup {
    key: string;
    kind: 'version' | 'event';
    changesetId: string;
    createdAt: string;
    actor: LogActor;
    via: Via | '';
    ip: string;
    userAgent: string;
    host: string;
    note: string;
    // An agent's own name and version, as it reported them (ADR 0039).
    client?: string;
    // The record action whose run made the changes (ADR 0050), and the
    // person who ran it.
    action?: string;
    actionLabel?: string;
    actionBy?: { kind: string; id?: string; name: string } | null;
    // The queued job or workflow the changes were made in (ADR 0050,
    // section 6), by the name Laravel Go records.
    job?: string;
    entries: LogEntry[];
}

export interface ActivityFilters {
    actor: string;
    group: string;
    subject: string;
    subject_id: string;
    since: string;
    until: string;
    event: string;
    changeset: string;
    // Paging (activity.go): older than cursor, or newer than after; and
    // the page size, "" for the default.
    cursor: string;
    after: string;
    limit: string;
    failed: boolean;
    // Only saves with AI's suggestions (ADR 0053).
    ai: boolean;
}

// An entry of the Account page's recent sign-ins: an audit event.
export interface SignInEvent {
    id: string;
    created_at: string;
    event: string;
    outcome: 'ok' | 'failed' | 'denied';
    ip?: string;
    user_agent?: string;
    data: Record<string, unknown> | null;
}

// The Mail tool (ADR 0035). The page never receives a secret: only whether
// one is saved, when, by whom, and the last four characters of an API key.
export interface MailSettings {
    // '' (none), smtp or resend.
    kind: string;
    host: string;
    port: number;
    // starttls, tls or none.
    encryption: string;
    auth: string;
    username: string;
    helo: string;
    from_address: string;
    from_name: string;
    force_from: boolean;
    reply_to: string;
    // Amazon SES and Mailgun: the region; SES: the access key ID and the
    // configuration set; Postmark: the message stream; Mailgun: the sending
    // domain; an application's mailer: its name (ADR 0035, phase 2).
    region: string;
    access_key_id: string;
    configuration_set: string;
    message_stream: string;
    domain: string;
    mailer: string;
}

export interface MailPage {
    // The default mailer; the admin decides only when it is "pannier".
    mailer: string;
    managed: boolean;
    local: boolean;
    setUp: boolean;
    settings: MailSettings;
    secret: {
        state: 'none' | 'set' | 'env' | 'unreadable' | 'previous_key';
        hint: string;
        setAt: string | null;
        setBy: string;
    };
    // The fields the server's environment sets, with their variables.
    locked: Record<string, string>;
    kinds: string[];
    // The application's mailers the admin may choose (Config.Mail.Offer).
    offer: string[];
    // When the last email was sent, and how many failed in the last day.
    lastSent: string | null;
    recentFailures: number;
    // The ports a host typed here may use.
    ports: number[];
    // Whether a private or local host may be typed here.
    privateHosts: boolean;
    // The name given in EHLO when none is set.
    helo: string;
    updatedAt: string | null;
    updatedBy: string;
    // Whether a backup connection is saved, and complete (ADR 0035, phase 3).
    backup: boolean;
    backupSetUp: boolean;
}

// The Backup connection tab (ADR 0035, phase 3): a second connection the
// pannier mailer tries when the main one fails. The environment sets none of
// its fields, so nothing is locked.
export interface MailBackupPage extends Pick<
    MailPage,
    'managed' | 'secret' | 'locked' | 'kinds' | 'offer' | 'ports' | 'privateHosts' | 'helo'
> {
    setUp: boolean;
    // The main connection's kind, '' when there is none, and whether it is
    // complete.
    primary: string;
    primarySetUp: boolean;
    settings: MailSettings;
}

// The state of one cause of an alert (ADR 0035, section 6).
export interface MailAlertState {
    cause: string;
    connection: string;
    reason: string;
    open: boolean;
    count: number;
    total: number;
    openedAt: string | null;
    alertedAt: string | null;
    resolvedAt: string | null;
    updatedAt: string;
}

// The Alerts tab: who gets alert emails, the webhook (whether one is saved,
// never its URL), and the state of each cause.
export interface MailAlertsPage {
    managed: boolean;
    to: string;
    alertsOn: boolean;
    webhook: 'none' | 'set' | 'unreadable' | 'previous_key';
    states: MailAlertState[];
    causes: string[];
    primarySetUp: boolean;
    backupSetUp: boolean;
    max: number;
}

// The Domain check tab: the domain read, the connection's kind and the DKIM
// selector, typed or fixed by the provider.
export interface MailDomainPage {
    domain: string;
    kind: string;
    selector: string;
    providerSelector: string;
    managed: boolean;
}

// One result of the Domain check, with its sentence written by the server.
export interface MailDomainCheck {
    check: 'spf' | 'dkim' | 'dmarc';
    status: 'ok' | 'warn' | 'fail' | 'info';
    code: string;
    name: string;
    records: string[];
    lookups?: number;
    text: string;
}

export interface MailDomainReport {
    domain: string;
    kind: string;
    selector: string;
    checks: MailDomainCheck[];
}

export interface MailTestStep {
    stage: 'connect' | 'tls' | 'auth' | 'from' | 'rcpt' | 'data';
    ok: boolean;
    host?: string;
    address?: string;
    tlsVersion?: string;
    certExpires?: string;
    mechanism?: string;
    username?: string;
    accepted?: string[];
    refused?: string[];
    size?: number;
    code?: number;
    enhanced?: string;
    reply?: string;
    kind?: string;
}

export interface MailTestResult {
    ok: boolean;
    mailer: string;
    kind?: string;
    host?: string;
    steps: MailTestStep[];
    conversation: { client: boolean; text: string }[];
    status?: number;
    message?: string;
    code?: number;
    advice?: string;
    error?: string;
}

// What the home page says when email is not set up.
export interface MailWarning {
    reason: 'none' | 'incomplete' | 'unreadable' | 'log';
    local?: boolean;
}

// The System page (internal/adminui/system.go): the installation's
// configuration, each value with where it comes from, and pannier:doctor's
// checks. Read-only, and never with a secret.
export type SystemSourceKind = 'env' | 'code' | 'default' | 'build' | 'server' | 'database';

export interface SystemItem {
    id: string;
    value: string | number | boolean | string[] | SystemBackup | null;
    format?: 'bytes' | 'list' | 'flag' | 'backup' | 'ratio' | 'webhookSending';
    // name is the environment variable or the setting in code.
    source: { kind: SystemSourceKind; name?: string };
}

export interface SystemBackup {
    at: string;
    name: string;
    where?: string;
    records?: number;
}

export interface SystemSection {
    id: string;
    items: SystemItem[];
}

export interface SystemCheck {
    name: string;
    status: 'ok' | 'warn' | 'fail';
    message: string;
    fix?: string;
}

export interface SystemCheckGroup {
    id: string;
    checks: SystemCheck[];
}

// An index the System page suggests from the lists the server has run
// (ADR 0049, store.IndexSuggestion).
export interface IndexSuggestion {
    collection: string;
    field: string;
    collectionLabel: string;
    fieldLabel: string;
    use: 'sort' | 'filter';
    lists: number;
    slow: number;
    averageMs: number;
    records: number;
}

export interface SystemPerformance {
    since: string;
    slowMs: number;
    minRecords: number;
    suggestions: IndexSuggestion[];
}

export interface SystemMail {
    mailer: string;
    managed: boolean;
    local: boolean;
    setUp: boolean;
    kind: string;
    host: string;
}

// A width the live preview offers (ADR 0032, pannier.Breakpoint).
export interface PreviewBreakpoint {
    name: string;
    width: number;
    height: number;
}

// Live preview on a document page: the widths, and the origins the admin
// frames and accepts messages from.
export interface PreviewConfig {
    breakpoints: PreviewBreakpoint[];
    origins: string[];
}

// Webhooks (ADR 0045, phase 2).
export type WebhookStatus = 'enabled' | 'paused' | 'disabled';

export interface WebhookRow {
    id: string;
    name: string;
    // The URL, whole for someone who may change webhooks, masked for
    // others; empty when this server's keys cannot read it.
    url: string;
    // The URL's scheme and host, its path and query hidden: what lists
    // and headings show (a URL often carries a token).
    urlMasked: string;
    status: WebhookStatus;
    // Why it is paused or disabled: manual, failing, gone, restored or
    // address_changed; empty when it is on.
    reason: string;
    reasonData: Record<string, string>;
    events: string[];
    collections: string[];
    locales: string[];
    readsAs: string;
    includeRecord: boolean;
    includeDrafts: boolean;
    // includeValues sends a form's answers with submission.created.
    includeValues: boolean;
    concurrency: number;
    // The custom headers' names; their values are never sent.
    headers: string[];
    secretSetAt: string;
    previousUntil: string | null;
    lastSuccessAt: string | null;
    lastFailureAt: string | null;
    createdAt: string;
    pending: number;
    failed: number;
    // Declared in the site's code (ADR 0045, phase 4): read-only here,
    // its secret from the server's environment.
    declared: boolean;
}

export interface WebhookChoices {
    events: string[];
    families: string[];
    collections: { name: string; label: string; drafts: boolean }[];
    locales: { code: string; label: string }[];
    roles: { name: string; label: string; allowed: boolean }[];
    allowPrivate: boolean;
    queued: boolean;
    overlaps: number[];
}

// How Send test or Redeliver went.
export interface WebhookResult {
    messageId: string;
    delivered: boolean;
    status: number;
    error: string;
    // The failure as a sentence in the reader's language.
    reason: string;
    detail: string;
    durationMs: number;
    response: string;
    // Redeliver queued it: the webhook is not on.
    queued: boolean;
}

// Releases (ADR 0031, section 3).
export type ReleaseStatus = 'open' | 'scheduled' | 'published' | 'reverted';

export interface ReleaseSummary {
    id: string;
    title: string;
    description: string;
    status: ReleaseStatus;
    revision: number;
    publishAt: string | null;
    publishedAt: string | null;
    items: number;
    createdBy: { kind: string; id?: string; name: string };
    createdAt: string;
    updatedAt: string;
    // Why its schedule last failed, in the reader's language.
    error: string;
    url: string;
    // In the editor's list: what the release does to the document.
    action?: 'publish' | 'unpublish';
    version?: number;
    changedSinceAdded?: boolean;
    conflict?: boolean;
}

export interface ReleaseItemRow {
    collection: string;
    collectionLabel: string;
    id: string;
    key: string;
    title: Value;
    action: 'publish' | 'unpublish';
    version: number;
    base: number;
    previous: number | null;
    latest: number;
    live: number;
    missing: boolean;
    changedSinceAdded: boolean;
    conflict: boolean;
    changedSincePublished: boolean;
    addedBy: { kind: string; id?: string; name: string };
    addedAt: string;
    url: string;
    versionUrl?: string;
}

export interface ReleaseProblemRow {
    item: string;
    code: string;
    text: string;
    linked?: { collection: string; id: string; title: unknown };
}

export interface DocumentReleases {
    in: ReleaseSummary[];
    open: { id: string; title: string; revision: number }[];
    can: { add: Permission };
}

import { Head, Link, router, useForm, usePage } from '@inertiajs/react';
import {
    ArrowLeft,
    CalendarClock,
    ClipboardPaste,
    ChevronDown,
    ChevronRight,
    ChevronUp,
    CloudOff,
    Columns2,
    Copy,
    CopyPlus,
    CornerDownRight,
    EllipsisVertical,
    ExternalLink,
    Eye,
    EyeOff,
    Fingerprint,
    History,
    Link2,
    LockKeyhole,
    PanelRight,
    RotateCcw,
    Sparkles,
    Trash2,
    TriangleAlert,
} from 'lucide-react';
import { useEffect, useMemo, useRef, useState, type FormEvent, type ReactNode } from 'react';

import { AIButton, AIFieldMenu, AIMark, AITextDialog, useAI, type TextRequest } from '@/components/AI';
import { CommentMarker, CommentsView } from '@/components/Comments';
import {
    CompareCell,
    CompareHeads,
    CompareRow,
    compareFits,
    compareGridClass,
    listCompare,
    localeSide,
} from '@/components/Compare';
import { DetailsRail, RailSection, useRail } from '@/components/DetailsRail';
import { FormTabs } from '@/components/FormTabs';
import { EditorTabs, ErrorList, buildTabs, useEditorTab } from '@/components/EditorTabs';
import { FieldCard, fieldWidthClass, groupFields, hasValue, type FieldGroup } from '@/components/FieldCards';
import { ReverseCard, ReverseRailSection } from '@/components/ReverseCard';
import FieldInput, { markerInLabelRow } from '@/components/FieldInput';
import { ItemFields } from '@/components/ListInput';
import {
    CompareChip,
    CompareValue,
    DefaultHint,
    FallbackHint,
    FillDialog,
    LocaleSwitcher,
    SharedMark,
    type FillSource,
} from '@/components/Locales';
import { ActionDialog, actionItems, asks, postAction } from '@/components/Actions';
import { optionLabel } from '@/components/MultiSelectInput';
import { AlsoEditing, PeopleStack } from '@/components/Presence';
import { PreviewColumn, type PreviewView, takePreviewHandoff, useEditorRoom } from '@/components/PreviewColumn';
import { FoldButton, FoldedStrip, Inspector, Outline, focusOutline, inspectorHeadingId } from '@/components/PageLayout';
import { EditorSplit, paneDefault, splitFrom, useFocusReturn, type RailPlacement } from '@/components/EditorSplit';
import { fetchMoves, LinksDialog, MoveDialog, ScheduleBanner, ScheduleDialog } from '@/components/Publishing';
import { ReleasesPanel } from '@/components/Releases';
import { BypassDialog, RequestChangesDialog, ReviewPanel, StageBadge } from '@/components/Review';
import { SearchEnginesCard, useSEOPreview } from '@/components/SearchPreview';
import Studio from '@/components/Studio';
import { VersionCompare, normalized, type CompareSpec } from '@/components/VersionCompare';
import { useToast } from '@/components/Toasts';
import { Trans } from '@/components/Trans';
import {
    Badge,
    Button,
    Changed,
    ConfirmDialog,
    IconButton,
    Menu,
    Page,
    PageHeader,
    pageTitleClass,
    CollectionIcon,
    buttonClass,
    optionTone,
} from '@/components/ui';
import {
    AIError,
    aiNote,
    askAI,
    isSuggested,
    noSuggestions,
    settle,
    suggest,
    unchangedSince,
    withdraw,
    type SEOAnswer,
    type TextAnswer,
    type TextTask,
    type TranslateAnswer,
} from '@/lib/ai';
import { itemErrors } from '@/lib/blocks';
import { changeLabeler } from '@/lib/changes';
import { CommentsContext, commentsAPI, markerPath, openCounts, useThreads, type CommentsHere } from '@/lib/comments';
import { keepDecorative } from '@/lib/decorative';
import { draftInfo, latestSave } from '@/lib/drafts';
import { fillCounts, planFill, type FillMode } from '@/lib/fill';
import { display, timeAgo } from '@/lib/format';
import { formatList, t } from '@/lib/i18n';
import { isMac, modKey, modShortcut, useHotkey, usePlainKey } from '@/lib/keys';
import { laptopWidth, useFoldListColumn } from '@/lib/listColumn';
import { announce } from '@/lib/notifications';
import { previewOpenFor, usePreviewPrefs } from '@/lib/previewPrefs';
import { useViewOnly } from '@/lib/viewingAs';
import { fallbackOf, useContentLocales } from '@/lib/locales';
import { usePaths } from '@/lib/paths';
import { usePresence } from '@/lib/presence';
import { startValues } from '@/lib/versions';
import { RevealContext, focusField as focusFieldAt, fieldBox, markLabels, type RevealTarget } from '@/lib/reveal';
import { hasRules, hiddenNames, isHidden, isHiddenPath, isRequired, scope, withoutHidden } from '@/lib/rules';
import { RuleRoot, useAnnounceShown } from '@/lib/useRules';
import { TreeFieldContext, type TreeField } from '@/lib/tree';
import { asItems, pathLabel, sameValue } from '@/lib/values';
import type {
    ActionMeta,
    CollectionMeta,
    DocumentProps,
    FieldMeta,
    HistoryEntry,
    ListItem,
    ListProps,
    Neighbour,
    PageMove,
    SharedProps,
    Value,
} from '@/types';

interface Props {
    collection: CollectionMeta;
    document: DocumentProps;
}

// Document is the editor pane: one record of any collection, new or
// existing, or an old version of it shown read-only.
//
// Inertia reuses the component when it moves between documents, and
// useForm keeps its first values, so the key starts a fresh editor whenever
// the record, its version or the version on view changes. The editor then
// shows what the server saved, such as a slug made from the title.
//
// One change of version keeps the editor: a save refused because someone
// else saved first. The page comes back with their version and an error,
// and the editor keeps your changes, based on the version you started from,
// so you can choose what to do.
//
// So does a newer version that the presence heartbeat noticed (ADR 0028):
// the page reloads the document and the editor shows the same stale-save
// bar, before you save rather than after.
//
// The version that counts is the latest save. Publishing and unpublishing
// add versions but leave the working copy as it is, so they keep the editor
// too.
export default function Document({ collection, document }: Props) {
    const { flash } = usePage<SharedProps>().props;
    // The content locale (ADR 0029) is part of it: each locale's inputs
    // start from that locale's values.
    const at = `${collection.name}:${document.record?.id ?? 'new'}:${document.viewing}:${document.locale?.current ?? ''}`;
    const version = latestSave(document.history, document.record?.id ? document.record : null);
    const [editing, setEditing] = useState({ at, version });
    // The newer save that a heartbeat reloaded the page for; the editor
    // stays on its base when the page arrives with it.
    const [noticed, setNoticed] = useState<{ at: string; version: number } | null>(null);
    const keep = noticed !== null && noticed.at === at && noticed.version === version;
    if (editing.at !== at || (editing.version !== version && !flash.error && !keep)) {
        setEditing({ at, version });
    }
    const base = editing.at === at ? editing.version : version;
    // After "Save and publish", the next editor offers to publish the
    // records it links to that are not published. It lives here because the
    // save starts a new editor.
    const [offerLinks, setOfferLinks] = useState(false);
    // The edit pane's selected block in Preview (ADR 0032, phase 3), and
    // whether it shows that block's fields or the outline; Focus and its
    // drawer (the path of the field it opened at, or null when closed).
    // Kept here so a save, which starts a new editor, keeps them.
    const [layoutSelected, setLayoutSelected] = useState<{ at: string; key: string | null; drilled: boolean }>({
        at,
        key: null,
        drilled: false,
    });
    const [previewUi, setPreviewUi] = useState<{ at: string; focus: boolean; drawer: string | null }>({
        at,
        focus: false,
        drawer: null,
    });
    const ui = previewUi.at === at ? previewUi : { at, focus: false, drawer: null };
    // Comparing versions (ADR 0024, note of 2026-12-15): a read-only mode
    // in the editor's place. Kept here, outside the editor, so a restore,
    // which saves, keeps comparing. A link may ask for it with
    // ?compare=live, ?compare=3 (the draft with v3) or ?compare=1..2.
    const [versionCompare, setVersionCompare] = useState<{ at: string; spec: CompareSpec } | null>(null);
    const [seenAt, setSeenAt] = useState<string | null>(null);
    // What had the cursor when comparing started, to give it back on exit.
    const opener = useRef<{ label: string } | null>(null);
    const [returning, setReturning] = useState(0);
    const specOf = (target: CompareTarget): CompareSpec | null => {
        const record = document.record?.id ? document.record : null;
        const saves = document.history.some((v) => (v.op === 'create' || v.op === 'update') && !v.changesOnly);
        if (!record || document.viewing > 0 || document.deleted || !saves) {
            return null;
        }
        if (collection.drafts && document.can.preview?.allowed === false) {
            return null;
        }
        if (target === 'live') {
            const live = collection.drafts ? (draftInfo(record)._published_version ?? null) : null;
            return live === null ? null : { from: live, to: 'draft' };
        }
        if (typeof target === 'number') {
            return { from: target, to: 'draft' };
        }
        return target[0] === target[1] ? null : normalized({ from: target[0], to: target[1] });
    };
    if (seenAt !== at) {
        setSeenAt(at);
        const asked = compareTargetOf(new URLSearchParams(window.location.search).get('compare'));
        const spec = asked === null ? null : specOf(asked);
        setVersionCompare(spec ? { at, spec } : null);
    }
    const comparing = versionCompare?.at === at ? versionCompare.spec : null;
    // Leaving the mode, the cursor goes back to what started it (the editor
    // is drawn anew, so it is found by its name), else to the title.
    useEffect(() => {
        if (returning === 0) {
            return;
        }
        let tries = 0;
        let frame = 0;
        const step = () => {
            const label = opener.current?.label ?? '';
            const candidates = Array.from(
                window.document.querySelectorAll<HTMLElement>('main button, main a[href], main h1, main input'),
            );
            const found = label
                ? candidates.find((el) => (el.getAttribute('aria-label') ?? el.textContent ?? '').trim() === label)
                : undefined;
            found?.focus();
            if (found && window.document.activeElement === found) {
                return;
            }
            if (++tries <= 20) {
                frame = requestAnimationFrame(step);
                return;
            }
            // Else the first field, or the title.
            for (const el of window.document.querySelectorAll<HTMLElement>(
                'main input:not([type=hidden]), main [contenteditable="true"], main h1',
            )) {
                if (el.tagName === 'H1' && !el.hasAttribute('tabindex')) {
                    el.tabIndex = -1;
                }
                el.focus();
                if (window.document.activeElement === el) {
                    return;
                }
            }
        };
        frame = requestAnimationFrame(step);
        return () => cancelAnimationFrame(frame);
    }, [returning]);
    if (comparing) {
        return (
            <VersionCompare
                key={at}
                collection={collection}
                document={document}
                spec={comparing}
                onPick={(spec) => setVersionCompare({ at, spec })}
                onExit={() => {
                    setVersionCompare(null);
                    setReturning((n) => n + 1);
                }}
            />
        );
    }
    return (
        <Editor
            key={`${at}:${base}`}
            collection={collection}
            document={document}
            base={base}
            onLoadLatest={() => setEditing({ at, version })}
            onNewer={(saved) => {
                setNoticed({ at, version: saved });
                router.reload({ only: ['document', 'list'] });
            }}
            offerLinks={offerLinks}
            onPublished={() => setOfferLinks(true)}
            onOfferSeen={() => setOfferLinks(false)}
            layoutSelected={layoutSelected.at === at ? layoutSelected.key : null}
            layoutDrilled={layoutSelected.at === at && layoutSelected.drilled}
            onLayoutSelect={(key, drilled) => setLayoutSelected({ at, key, drilled })}
            focus={ui.focus}
            drawer={ui.drawer}
            onPreviewUi={(change) =>
                setPreviewUi((prev) => ({ ...(prev.at === at ? prev : { at, focus: false, drawer: null }), ...change }))
            }
            onCompare={(target, label) => {
                const spec = specOf(target);
                if (!spec) {
                    return;
                }
                opener.current = { label };
                setVersionCompare({ at, spec });
            }}
        />
    );
}

// What a comparison starts from: the live version or one by number,
// against the draft; or two versions.
type CompareTarget = 'live' | number | [number, number];

// withCompare adds ?compare= to an editor's address.
function withCompare(href: string, target: number): string {
    return `${href}${href.includes('?') ? '&' : '?'}compare=${target}`;
}

function compareTargetOf(param: string | null): CompareTarget | null {
    if (param === 'live') {
        return 'live';
    }
    const pair = /^(\d+)\.\.(\d+)$/.exec(param ?? '');
    if (pair) {
        return [Number(pair[1]), Number(pair[2])];
    }
    const n = Number(param);
    return param && Number.isInteger(n) && n > 0 ? n : null;
}

Document.layout = (page: React.ReactNode) => <Studio>{page}</Studio>;

function Editor({
    collection,
    document,
    base,
    onLoadLatest,
    onNewer,
    offerLinks,
    onPublished,
    onOfferSeen,
    layoutSelected,
    layoutDrilled,
    onLayoutSelect,
    focus: focusChosen,
    drawer: drawerChosen,
    onPreviewUi,
    onCompare,
}: Props & {
    // The save the editor started from; older than the record's latest
    // save when a save was refused as stale.
    base: number;
    onLoadLatest: () => void;
    // The server knows a newer save than the page (ADR 0028).
    onNewer: (saved: number) => void;
    offerLinks: boolean;
    onPublished: () => void;
    onOfferSeen: () => void;
    layoutSelected: string | null;
    layoutDrilled: boolean;
    onLayoutSelect: (key: string | null, drilled: boolean) => void;
    focus: boolean;
    drawer: string | null;
    onPreviewUi: (change: { focus?: boolean; drawer?: string | null }) => void;
    // label names what started it, to give the cursor back on exit.
    onCompare: (target: CompareTarget, label: string) => void;
}) {
    const { pannier, list, auth } = usePage<SharedProps & { list?: ListProps }>().props;
    const paths = usePaths();
    const toast = useToast();
    // A new record arrives as null, or as {} after a full page load.
    const record = document.record?.id ? document.record : null;
    const isNew = record === null;
    const { viewing, deleted, history, can } = document;
    // In a collection with drafts, someone who may not read drafts is shown
    // the published copy. Saving it would overwrite the draft with values
    // they never saw, so they only read it (the server refuses too).
    const seesPublished = collection.drafts && !isNew && can.preview?.allowed === false;
    // Content in several languages (ADR 0029). A localized field reads and
    // writes the locale on view; a shared one is the same in every
    // language and counts as the default locale, so a role limited to
    // other locales sees it read-only. New records start in the default
    // locale.
    const locales = useContentLocales();
    const loc = document.locale;
    const localized = locales.on && collection.fields.some((f) => f.localized);
    const viewLocale = loc?.current ?? locales.defaultCode;
    const inDefault = viewLocale === locales.defaultCode;
    const canLocalized = loc ? (loc.locales[viewLocale]?.canEdit ?? true) : true;
    const canShared = loc ? (loc.locales[locales.defaultCode]?.canEdit ?? true) : true;
    const lockedReason = !canLocalized
        ? (loc?.locales[viewLocale]?.reason ?? '')
        : !canShared
          ? (loc?.locales[locales.defaultCode]?.reason ?? '')
          : '';
    // View as (ADR 0043, note of 2026-12-15) is a read-only mode: the form
    // is read, and nothing that would change the record is offered.
    const viewOnly = useViewOnly();
    const readOnly =
        viewOnly ||
        viewing > 0 ||
        (!isNew && !can.update.allowed) ||
        seesPublished ||
        (!isNew && !canLocalized && !canShared);
    const fieldLocked = (f: FieldMeta) => (loc ? (f.localized ? !canLocalized : !canShared) : false);
    const fallback = fallbackOf(record);
    const outdated = (!inDefault && loc?.locales[viewLocale]?.outdated) || [];
    const [compare, setCompare] = useState<string | null>(null);
    const canPublish = !viewOnly && collection.drafts && !!can.publish?.allowed && !!can.preview?.allowed;
    const info = draftInfo(record);
    // Comparing versions (ADR 0024, note of 2026-12-15) is a mode of its
    // own, in the editor's place (VersionCompare.tsx), for a role that reads
    // the record's history. "Compare with live" is offered while the draft
    // differs from what the site shows.
    const livePublished = collection.drafts ? (info._published_version ?? null) : null;
    const mayCompareVersions =
        record !== null &&
        !deleted &&
        !seesPublished &&
        history.length > 0 &&
        (!collection.drafts || !!can.preview?.allowed);
    const canCompareLive = mayCompareVersions && viewing === 0 && info._status === 'changed' && livePublished !== null;
    const links = document.publication?.unpublishedLinks ?? [];
    const schedules = document.publication?.schedules ?? [];
    const rail = useRail(viewing > 0);
    // Preview (ADR 0032, note of 2026-12-15): one mode, the edit pane and
    // the live preview side by side. It is each user's choice per
    // collection; a collection with a page-layout field opens in it until
    // they choose.
    const canPreview = !!document.preview && record !== null && !isNew && viewing === 0 && !deleted;
    const pageField = collection.fields.find((f) => f.kind === 'blocks' && f.pageLayout);
    const [prefs, changePrefs] = usePreviewPrefs(auth.user?.id ?? '');
    const previewOpen = canPreview && previewOpenFor(prefs, collection.name, !!pageField);
    // remember is false for the editor's own reasons to close it, such as
    // comparing versions side by side.
    function setPreviewOpen(open: boolean, remember = true) {
        changePrefs((p) => {
            p.open[collection.name] = open;
        }, remember);
        if (!open) {
            onPreviewUi({ focus: false, drawer: null });
        }
    }
    // In Preview the edit pane is a page's outline and blocks (inLayout),
    // or the form.
    const inPreview = previewOpen;
    const inLayout = !!pageField && inPreview;
    // The editor's width for its content: up to the page's widest, and
    // without that limit, for Preview.
    const editorBox = useRef<HTMLDivElement>(null);
    const editorRoom = useEditorRoom(editorBox);
    const fullRoom = useEditorRoom(editorBox, Number.POSITIVE_INFINITY);
    // On a laptop-width window, Preview folds the list column while it is
    // open.
    useFoldListColumn(inPreview && window.innerWidth < laptopWidth);
    // In Preview the details rail is a column beside the preview while it
    // is open, which it never is when Preview starts.
    const [paneRail, setPaneRail] = useState(false);
    const railOpen = inPreview ? paneRail : rail.open;
    function showRail(view: 'details' | 'history' | 'comments') {
        if (inPreview) {
            rail.setView(view);
            setPaneRail(true);
            return;
        }
        rail.show(view);
    }
    const [confirm, setConfirm] = useState<
        'delete' | 'restore' | 'latest' | 'unpublish' | 'publishVersion' | 'offSite' | null
    >(null);
    // A tree page (ADR 0040): the pages above it that are not published,
    // which keep it off the site, and the editor's parent picker.
    const treePlace = document.tree;
    const draftAbove = (treePlace?.ancestors ?? []).filter((a) => !a.published);
    const offSiteSeen = useRef(false);
    const treeField = useMemo<TreeField | null>(
        () =>
            collection.tree
                ? {
                      collection: collection.name,
                      parentField: collection.tree.parent,
                      slugField: collection.tree.slug,
                      exclude: [...(record ? [record.id] : []), ...(treePlace?.descendants ?? [])],
                      titles: Object.fromEntries((treePlace?.ancestors ?? []).map((a) => [a.id, a.title])),
                      pathURL: paths.treePath(collection.name),
                  }
                : null,
        // The editor is keyed by record and version.
        // eslint-disable-next-line react-hooks/exhaustive-deps
        [],
    );
    const [restoreAndPublish, setRestoreAndPublish] = useState(false);
    const [linksDialog, setLinksDialog] = useState<'before' | 'after' | null>(null);
    const [scheduling, setScheduling] = useState(false);
    const [publishBusy, setPublishBusy] = useState(false);
    const publishing = useRef(false);
    // The application's record actions (ADR 0050): the one asking in its
    // dialog, and whether one is running.
    const [asking, setAsking] = useState<ActionMeta | null>(null);
    const [actionBusy, setActionBusy] = useState(false);
    // The review workflow's gate (ADR 0031): a save that is not approved
    // publishes only with a full-access role's reason, asked for in a
    // dialog and sent with the publish.
    const gate = document.gate;
    const review = document.review;
    const [bypassOpen, setBypassOpen] = useState(false);
    const bypassReason = useRef('');
    const [askingChanges, setAskingChanges] = useState(false);
    // Where publishing moves the page, while the dialog that says so is
    // open, and whether the publish adds a redirect from the old address
    // (ADR 0033).
    const [moves, setMoves] = useState<PageMove[] | null>(null);
    const redirecting = useRef(true);
    const [leaving, setLeaving] = useState<string | null>(null);
    const leaveAnyway = useRef(false);
    // AI in the editor (ADR 0053): what AI filled, marked until edited or
    // saved; a translation running, and one waiting for the person to
    // agree to replace what the locale already has.
    const ai = useAI();
    const [suggestions, setSuggestions] = useState(noSuggestions);
    const [translating, setTranslating] = useState(false);
    const [confirmTranslate, setConfirmTranslate] = useState<string[] | null>(null);
    const translateAbort = useRef<AbortController | null>(null);
    useEffect(() => () => translateAbort.current?.abort(), []);
    // Phase 2 (ADR 0053): the text task picked from a field's menu, shown
    // in its compare dialog, and Search engine fields running.
    const [textRequest, setTextRequest] = useState<TextRequest | null>(null);
    const [suggestingSEO, setSuggestingSEO] = useState(false);
    const seoAbort = useRef<AbortController | null>(null);
    useEffect(() => () => seoAbort.current?.abort(), []);

    const initial = useMemo(() => {
        // A record's fields start as saved (lib/versions.ts): a localized
        // field with the locale's own value, empty where it is not
        // translated rather than the fallback a read gives; a site string
        // (ADR 0040) that reads as its default from the code, empty, with
        // the default as its placeholder, so a save does not write it down.
        const values: Record<string, Value> = record
            ? startValues(collection.fields, record, loc)
            : Object.fromEntries(
                  collection.fields.map((f) => [f.name, f.default ?? (f.kind === 'boolean' ? false : null)]),
              );
        // A new page made inside another (ADR 0040) starts under it.
        if (!record && collection.tree && document.tree?.parent) {
            values[collection.tree.parent] = document.tree.parent;
        }
        // "New article with this author" (ADR 0041): the new record starts
        // pointing at the record it was opened from.
        if (!record && document.prefill) {
            for (const [name, value] of Object.entries(document.prefill)) {
                if (collection.fields.some((f) => f.name === name)) {
                    values[name] = value;
                }
            }
        }
        return values;
        // The editor is keyed by record and version, so this runs once.
        // eslint-disable-next-line react-hooks/exhaustive-deps
    }, []);

    const url = isNew ? paths.collection(collection.name) : paths.document(collection.name, record.id);
    const form = useForm(isNew ? 'post' : 'patch', url, initial);
    // The fields a new record's address filled in ("New … with this", a
    // timeline's free days) are marked until the person changes them.
    const prefilled = !record && document.prefill ? Object.keys(document.prefill) : [];
    const isPrefilled = (name: string) =>
        prefilled.includes(name) && sameValue(form.data[name] ?? null, initial[name] ?? null);
    // Filled in from elsewhere, the form starts at its first required
    // field that is still empty, as the timeline's New form does.
    useEffect(() => {
        if (prefilled.length === 0) {
            return;
        }
        const title = collection.fields.filter((f) => f.name === collection.titleField);
        const ordered = [...title, ...collection.fields.filter((f) => f.name !== collection.titleField)];
        const first = ordered.find(
            (f) => f.required && !hasValue(initial[f.name] ?? null) && !f.setByCode && !f.sequence,
        );
        const box =
            first && window.document.querySelector<HTMLElement>(`main [data-field="${CSS.escape(first.name)}"]`);
        box?.querySelector<HTMLElement>(
            'input:not([type=hidden]), textarea, select, [contenteditable="true"], button',
        )?.focus();
        // Once, when the new record's editor opens.
        // eslint-disable-next-line react-hooks/exhaustive-deps
    }, []);
    // The form's values and AI's suggestions as they are now, for an AI
    // answer that arrives after the person typed, and for its Undo.
    const latest = useRef(form.data);
    latest.current = form.data;
    const latestSuggestions = useRef(suggestions);
    latestSuggestions.current = suggestions;
    // A manual edit ends a field's "Suggested by AI" for good.
    useEffect(() => setSuggestions((s) => settle(s, form.data)), [form.data]);
    // Rules (ADR 0041): a field a rule hides is left out of the form, its
    // errors with it, and out of what a save sends, and the server clears
    // it. In a locale other than the default, a localized field the locale
    // has not translated reads as its fallback, as the server reads it.
    const ruled = hasRules(collection.fields);
    const ruleValues: Record<string, Value> = { ...form.data };
    if (ruled && loc && !inDefault && record) {
        for (const f of collection.fields) {
            const own = form.data[f.name] ?? null;
            if (f.localized && (own === null || own === '') && fallback[f.name]) {
                ruleValues[f.name] = record[f.name] ?? null;
            }
        }
    }
    const rules = scope(collection.fields, ruleValues);
    const hidden = ruled ? hiddenNames(rules) : new Set<string>();
    const visibleGroups = (groups: FieldGroup[]) =>
        ruled
            ? groups
                  .map((g) => ({ ...g, fields: g.fields.filter((f) => !hidden.has(f.name)) }))
                  .filter((g) => g.fields.length > 0)
            : groups;
    useAnnounceShown(
        collection.fields
            .filter((f) => f.when && !hidden.has(f.name))
            .map((f) => ({ key: f.name, label: f.label, within: '' })),
    );
    // Problems only the browser can see, by field (see FieldInputProps.onProblem).
    const [problems, setProblems] = useState<Record<string, string>>({});
    const reportProblem = (name: string) => (problem: string | null) =>
        setProblems((all) => {
            if ((all[name] ?? null) === problem) {
                return all;
            }
            const { [name]: _, ...rest } = all;
            return problem ? { ...rest, [name]: problem } : rest;
        });

    // The fields whose value differs from the saved one, in form order.
    const changed = collection.fields.filter((f) => !sameValue(form.data[f.name] ?? null, initial[f.name] ?? null));
    const dirty = changed.length > 0;
    // Someone saved a newer version after this editor started. Publishing
    // does not count: it leaves the working copy as it is.
    const isSave = (v: HistoryEntry) => v.op === 'create' || v.op === 'update';
    const saved = latestSave(history, record);
    const stale = !isNew && viewing === 0 && saved !== base;
    const newest = stale ? history.find(isSave) : undefined;
    // History names a localized field with its locale ("title.el").
    const fieldLabel = changeLabeler(collection, locales);
    // Errors inside the items of groups and blocks are keyed by path
    // (sections.0.heading); the field is the first part.
    // Errors of fields a rule has hidden since are no longer shown.
    const errors = ruled
        ? Object.fromEntries(
              Object.entries(form.errors as Record<string, string>).filter(([key]) => !isHiddenPath(rules, key)),
          )
        : (form.errors as Record<string, string>);
    const shownProblems = ruled
        ? Object.fromEntries(Object.entries(problems).filter(([key]) => !hidden.has(key.split('.')[0] ?? '')))
        : problems;
    const isFieldError = (key: string) => collection.fields.some((f) => f.name === key.split('.')[0]);
    const newerFields = formatList([
        ...new Set(
            history.filter((v) => stale && isSave(v) && v.number > base).flatMap((v) => v.changed.map(fieldLabel)),
        ),
    ]);

    // Updates name the version they started from, so a save cannot quietly
    // overwrite someone else's newer changes. After a stale refusal, saving
    // again sends only the fields you changed, on top of the newest
    // version, so their changes to other fields stay.
    //
    // "Save and publish" adds _publish, which saves and publishes in one
    // changeset.
    //
    // In a locale other than the default, the save sends the localized
    // fields, an emptied one as null so that it falls back again, and only
    // the shared fields that changed: they are the default locale's, which
    // a role limited to other locales may not touch.
    const inLocale = loc !== undefined && !inDefault;
    const sendable = (f: FieldMeta) => !inLocale || f.localized || changed.includes(f);
    const outgoing = (f: FieldMeta, value: Value) =>
        inLocale && f.localized && f.kind !== 'boolean' && !hasValue(value) ? null : value;
    form.transform((data) => {
        const extra = publishing.current
            ? {
                  _publish: true,
                  ...(redirecting.current ? {} : { _redirect: false }),
                  ...(bypassReason.current ? { _bypass_reason: bypassReason.current } : {}),
              }
            : {};
        const ruledOut = ruled ? (withoutHidden(collection.fields, data, ruleValues) as typeof data) : data;
        // A field the role may not change (ADR 0043) is never sent: the
        // server keeps its value, or gives a new record its default.
        const sent = Object.fromEntries(
            Object.entries(ruledOut).filter(([name]) => !collection.fields.some((f) => f.name === name && f.locked)),
        ) as typeof data;
        // A decorative rich text image's alt "" would arrive as null.
        if (isNew) {
            return keepDecorative({ ...sent, ...extra });
        }
        const fields = (stale ? changed : collection.fields).filter((f) => sendable(f) && f.name in sent);
        // The fields AI filled that the person saves unedited (ADR 0053):
        // the server writes them into the version's cause.
        const note = aiNote(
            suggestions,
            data,
            fields.map((f) => f.name),
        );
        return keepDecorative({
            ...Object.fromEntries(fields.map((f) => [f.name, outgoing(f, sent[f.name] ?? null)])),
            _version: stale ? record._version : base,
            ...extra,
            ...(note ? { _ai: note } : {}),
        });
    });

    function save(e?: FormEvent, andPublish = false) {
        e?.preventDefault();
        if (readOnly || form.processing || (!isNew && !dirty)) {
            return;
        }
        const blocked = Object.values(shownProblems);
        if (blocked.length > 0) {
            toast(blocked[0] ?? t('document.fieldNeedsAttention'), 'error');
            return;
        }
        publishing.current = andPublish;
        const refocus = focusedPlace();
        form.submit({
            preserveScroll: true,
            onFinish: () => {
                publishing.current = false;
                bypassReason.current = '';
                afterSave.current = null;
            },
            onSuccess: (page) => {
                if (andPublish && !(page.props as unknown as SharedProps).flash?.error) {
                    onPublished();
                }
                // "Save and compare": comparing starts once the save is in.
                if (afterSave.current && !(page.props as unknown as SharedProps).flash?.error) {
                    afterSave.current();
                    return;
                }
                // The save starts a new editor, which would leave a keyboard
                // user at the top of the page: put focus back where it was.
                requestAnimationFrame(() => restoreFocus(refocus));
            },
            onError: (errors) => {
                // An error about the collection as a whole, such as a single
                // collection that someone else just created, has no field
                // to show it beside.
                const general = Object.entries(errors).find(([key]) => !isFieldError(key));
                if (general) {
                    toast(general[1], 'error');
                    return;
                }
                const n = Object.keys(errors).length;
                // With tabs, the first tab with an error opens and the
                // cursor goes to its first invalid field (ADR 0041).
                const moved = revealFirstError(Object.keys(errors));
                toast(
                    moved
                        ? t('editor.errorsInTab', { count: n, tab: moved })
                        : t('document.fieldsNeedAttention', { count: n }),
                    'error',
                );
            },
        });
    }

    useHotkey('s', () => save(), !readOnly);

    // Who else has the document open, and news of their saves.
    const people = usePresence({
        root: pannier.path,
        collection: collection.name,
        id: record?.id,
        editing: dirty && !readOnly,
        base: viewing > 0 ? viewing : base,
        latest: document.latest,
        saved,
        paused: form.processing || publishBusy || viewing > 0,
        onNewer,
    });

    // Publish: the primary action of a collection with drafts. With unsaved
    // changes it saves and publishes; otherwise it publishes the latest
    // save, first offering the unpublished records it links to.
    const published = info._status === 'published';
    // Behind the gate: a new document, unsaved changes (a new save is never
    // approved), or a latest save without its approvals.
    const gated = !!gate && (isNew || dirty || !review?.approved);
    const publishBlocked = stale
        ? t('document.publishLoadFirst', { version: newest?.number ?? '' })
        : !isNew && !dirty && published
          ? t('document.publishLatestShown')
          : gated && !gate.bypass.allowed
            ? review && !dirty
                ? t('review.publishNeedsApproval', { count: Math.max(review.needed - review.approvals, 1) })
                : t('review.publishNeedsReview')
            : '';
    const publishLabel =
        gated && gate.bypass.allowed && !publishBlocked
            ? t('review.publishWithoutApproval')
            : isNew
              ? t('document.createAndPublish')
              : dirty
                ? t('document.saveAndPublish')
                : published
                  ? t('document.published')
                  : t('document.publish');
    function publish(reason = '') {
        if (!canPublish || viewing > 0 || deleted || form.processing || publishBusy) {
            return;
        }
        if (gated && gate.bypass.allowed && !reason && !publishBlocked) {
            setBypassOpen(true);
            return;
        }
        bypassReason.current = reason;
        setBypassOpen(false);
        if (publishBlocked) {
            if (stale) {
                toast(publishBlocked, 'error');
            }
            return;
        }
        // A page under a page that is not published is not on the site until
        // that one is: say so, once (ADR 0040).
        if (draftAbove.length > 0 && !offSiteSeen.current) {
            setConfirm('offSite');
            return;
        }
        if (isNew) {
            save(undefined, true);
            return;
        }
        // A published page whose address publishing changes: say so first,
        // with the redirect it adds.
        if (record && collection.autoRedirects && info._status && info._status !== 'draft') {
            const values = Object.fromEntries(changed.map((f) => [f.name, form.data[f.name] ?? null]));
            setPublishBusy(true);
            void fetchMoves(`${paths.document(collection.name, record.id)}/moves`, loc ? viewLocale : '', values).then(
                (found) => {
                    setPublishBusy(false);
                    if (found.length > 0) {
                        setMoves(found);
                        return;
                    }
                    continuePublish(true);
                },
            );
            return;
        }
        continuePublish(true);
    }

    // continuePublish publishes, after the move dialog when there was one:
    // saving first with unsaved changes, else offering linked records.
    function continuePublish(redirect: boolean) {
        redirecting.current = redirect;
        setMoves(null);
        if (dirty) {
            save(undefined, true);
            return;
        }
        if (links.length > 0) {
            setLinksDialog('before');
            return;
        }
        sendPublish([]);
    }

    function sendPublish(withRecords: { collection: string; id: string }[]) {
        if (!record) {
            return;
        }
        router.post(
            paths.action(collection.name, record.id, 'publish'),
            {
                _version: base,
                with: withRecords,
                ...(redirecting.current ? {} : { redirect: false }),
                ...(bypassReason.current ? { bypass_reason: bypassReason.current } : {}),
            },
            {
                preserveScroll: true,
                onStart: () => setPublishBusy(true),
                onFinish: () => {
                    setPublishBusy(false);
                    setLinksDialog(null);
                    bypassReason.current = '';
                },
                onError: (errors) => {
                    // Publishing checks every rule, Required included. The
                    // errors are this record's unless others went with it.
                    const first = Object.entries(errors)[0];
                    if (withRecords.length === 0) {
                        form.setError(errors as Record<string, string>);
                    }
                    toast(
                        first
                            ? withRecords.length === 0
                                ? t('document.notPublishedField', {
                                      field: pathLabel(collection.fields, first[0]),
                                      message: first[1],
                                  })
                                : t('document.notPublishedMessage', { message: first[1] })
                            : t('document.notPublished'),
                        'error',
                    );
                },
            },
        );
    }

    useHotkey('enter', () => publish(), canPublish && viewing === 0 && !deleted, true);

    // The application's record actions (ADR 0050, section 3) that apply to
    // the record. They act on what is saved, so they wait for a save.
    const recordActions = !isNew && !readOnly && viewing === 0 && !deleted ? (document.actions ?? []) : [];
    const actionBlocked = (): string | null => (dirty ? t('document.saveFirst') : null);
    // runAction runs an action with its form's values, says what happened,
    // and loads the record again. It answers the form's errors, if any.
    async function runAction(action: ActionMeta, input: Record<string, Value> = {}) {
        if (!record) {
            return null;
        }
        setActionBusy(true);
        const answer = await postAction(paths.runAction(collection.name, record.id, action.id), { input });
        setActionBusy(false);
        if (answer.ok) {
            setAsking(null);
            toast(answer.message, 'success');
            router.reload({ only: ['document', 'list', 'collections'] });
            return null;
        }
        if (answer.errors && Object.keys(answer.errors).length > 0 && action.fields.length > 0) {
            // The form's own errors stay in its dialog.
            const own = Object.fromEntries(
                Object.entries(answer.errors).filter(([key]) => action.fields.some((f) => f.name === key)),
            );
            if (Object.keys(own).length > 0) {
                return own;
            }
        }
        setAsking(null);
        toast(answer.message, 'error');
        return null;
    }
    function startAction(action: ActionMeta) {
        if (actionBusy || actionBlocked()) {
            return;
        }
        if (asks(action)) {
            setAsking(action);
        } else {
            void runAction(action);
        }
    }
    // Without Publish, the first primary action that applies takes the
    // main button's place, and the others go in its menu.
    const mainAction = canPublish ? undefined : recordActions.find((a) => a.tone === 'primary');
    const menuActions = recordActions.filter((a) => a !== mainAction);
    useHotkey('.', () => (inPreview ? setPaneRail((open) => !open) : rail.setOpen(!rail.open)), !isNew);

    // Previous and next follow the list beside the editor: its search,
    // sort and page (the server works them out, see list.neighbours). K
    // and J move up and down it, as long as no input has the key.
    const neighbours = !isNew ? list?.neighbours : undefined;
    function go(to: Neighbour | null | undefined) {
        if (to) {
            router.visit(paths.documentAt(collection.name, to.id, to.offset));
        }
    }
    const singularLower = collection.singular.toLowerCase();
    const previousLabel = neighbours?.previous
        ? t('document.previousHint', { title: display(neighbours.previous.title) || t('common.untitled') })
        : t('document.noPrevious', { singular: singularLower });
    const nextLabel = neighbours?.next
        ? t('document.nextHint', { title: display(neighbours.next.title) || t('common.untitled') })
        : t('document.noNext', { singular: singularLower });
    usePlainKey('k', () => go(neighbours?.previous), !!neighbours?.previous);
    usePlainKey('j', () => go(neighbours?.next), !!neighbours?.next);

    // Duplicate makes a new record, a draft where there are drafts, from the
    // last save, and opens it. With unsaved changes it would copy without
    // them, so it waits for a save.
    function duplicate(subpages = false) {
        if (record && !dirty) {
            router.post(paths.duplicate(collection.name, record.id, subpages));
        }
    }

    // Collapsed fields that someone opened, and the one to focus once it
    // shows.
    const [opened, setOpened] = useState<Set<string>>(() => new Set());
    const [focusField, setFocusField] = useState<string | null>(null);
    useEffect(() => {
        if (!focusField) {
            return;
        }
        const box = window.document.querySelector(`[data-field="${focusField}"]`);
        (
            box?.querySelector<HTMLElement>('[aria-invalid="true"]') ??
            box?.querySelector<HTMLElement>(
                'input:not([type=hidden]), textarea, select, [contenteditable="true"], button',
            )
        )?.focus();
        setFocusField(null);
    }, [focusField]);
    function openField(field: FieldMeta) {
        setOpened((all) => new Set(all).add(field.name));
        setFocusField(field.name);
    }
    // A collapsed field shows once opened, while it or its saved value
    // holds something, and while it has a problem to show.
    const shows = (field: FieldMeta) =>
        opened.has(field.name) ||
        (sideBySide && !!field.localized && hasValue(loc?.values[field.name]?.[compare ?? ''] ?? null)) ||
        hasValue(form.data[field.name]) ||
        hasValue(initial[field.name]) ||
        field.name in problems ||
        Object.keys(errors).some((key) => key.split('.')[0] === field.name);

    // After "Save and publish", offer the linked records that are not
    // published.
    useEffect(() => {
        if (!offerLinks) {
            return;
        }
        onOfferSeen();
        if (links.length > 0 && info._status === 'published') {
            setLinksDialog('after');
        }
        // eslint-disable-next-line react-hooks/exhaustive-deps
    }, [offerLinks]);

    // Warn before leaving with unsaved changes.
    useEffect(() => {
        if (!dirty || readOnly) {
            return;
        }
        const leave = router.on('before', (event) => {
            const visit = event.detail.visit;
            if (leaveAnyway.current || visit.method !== 'get' || visit.only.length > 0) {
                return;
            }
            event.preventDefault();
            setLeaving(visit.url.href);
        });
        const unload = (e: BeforeUnloadEvent) => e.preventDefault();
        window.addEventListener('beforeunload', unload);
        return () => {
            leave();
            window.removeEventListener('beforeunload', unload);
        };
    }, [dirty, readOnly]);

    const titleField = collection.fields.find((f) => f.name === collection.titleField);
    const titleIsText = titleField?.kind === 'text';
    // An untranslated title shows its fallback, or any locale's title.
    const titleValues = loc?.values[collection.titleField] ?? {};
    const anyTitleLocale = locales.locales.find((l) => display(titleValues[l.code] ?? null) !== '')?.code;
    const fallbackTitle = loc
        ? display(record?.[collection.titleField] ?? null) ||
          (anyTitleLocale ? display(titleValues[anyTitleLocale] ?? null) : '')
        : '';
    // A single without a title field, such as the site strings, goes by
    // the collection's name.
    const title =
        (collection.single && !titleField ? collection.label : '') ||
        display(form.data[collection.titleField]) ||
        fallbackTitle ||
        (isNew ? t('collection.new', { singular: collection.singular.toLowerCase() }) : t('common.untitled'));
    // A collection with drafts shows its publishing status instead of a
    // select field's value.
    // A single document has nothing to tell apart in a list, so its
    // select fields (a theme, a colour scheme) stay in the form.
    const statusField =
        collection.drafts || collection.single ? undefined : collection.fields.find((f) => f.kind === 'select');
    const status = statusField ? display(form.data[statusField.name]) : '';
    const current = history[0];
    const lastSave = history.find(isSave);
    const viewed = history.find((v) => v.number === viewing);

    // The fields in cards (docs/admin-layout.md). Sidebar fields go in the
    // details rail while it sits open beside the editor on its Details
    // view; otherwise, at the end of the form, so none is out of reach.
    // A sequence's reference (ADR 0050) that is not the title, such as a
    // booking's beside its guest's name: no one edits it, so it is a chip
    // beside the title rather than a locked input in a card.
    const references = collection.fields.filter((f) => f.sequence && f.name !== collection.titleField);
    const bodyFields = collection.fields.filter(
        (f) => !(titleIsText && f.name === collection.titleField) && !references.includes(f),
    );
    // The search engine fields (ADR 0033) have a card of their own at the
    // end of the main column, with the search-result preview.
    const isSEO = (f: FieldMeta) => !f.sidebar && (collection.seo?.fields.includes(f.name) ?? false);
    const seoFields = bodyFields.filter(isSEO);
    const mainFields = bodyFields.filter((f) => !f.sidebar && !isSEO(f));
    const mainGroups = groupFields(mainFields);
    const sideGroups = groupFields(bodyFields.filter((f) => f.sidebar));
    // With Tab on a field (ADR 0041), the main column is in tabs, with the
    // search engine fields in a tab of their own; the right column stays
    // outside them. The open tab is in the address.
    const tabs = buildTabs(collection, mainFields, seoFields);
    // Reverse fields (ADR 0041): read-only cards of what points at the
    // record, for its current version; in its tab, at the end of the main
    // column, or with Sidebar in the right column.
    const reverse = (record && viewing === 0 && !deleted ? (collection.reverse ?? []) : []).flatMap((meta) => {
        const value = document.reverse?.[meta.name];
        return value ? [{ meta, value }] : [];
    });
    const mainReverse = reverse.filter((r) => !r.meta.sidebar);
    const sideReverse = reverse.filter((r) => r.meta.sidebar);
    const reverseIn = (tab: (typeof tabs)[number] | undefined) =>
        mainReverse.filter((r) => {
            const title = r.meta.tab.trim();
            return title === '' || title === collection.tabs?.first.trim()
                ? tab?.id === tabs[0]?.id
                : tab?.title === title;
        });
    const reverseCards = (list: typeof reverse) =>
        list.map(({ meta, value }) => <ReverseCard key={meta.name} meta={meta} value={value} />);
    const [openTab, setOpenTab] = useEditorTab(tabs, `${collection.name}:${record?.id ?? 'new'}`);
    // The preview sits beside the edit pane when the editor has room for
    // both at their least (the editor's width, not the window's: the
    // sidebar takes some). With less, it opens over the edit pane, and
    // "Back to the form" hides it until the Preview button shows it again,
    // with the page as it was. It starts hidden there, and its page is
    // not loaded until it is first shown.
    const previewShown = inPreview;
    const [previewHidden, setPreviewHidden] = useState(true);
    const previewBeside = previewShown && fullRoom >= splitFrom;
    const previewOver = previewShown && !previewBeside;
    const previewCovers = previewOver && !previewHidden;
    const [overSeen, setOverSeen] = useState(false);
    if (previewCovers && !overSeen) {
        setOverSeen(true);
    }
    // Focus (beside only): the preview fills the editor area; Click to
    // edit opens the fields in a drawer over it.
    const focus = focusChosen && previewBeside;
    const drawerPath = focus ? drawerChosen : null;
    // Compare (ADR 0029, note of 2026-12-10): side by side while the editor
    // has room for two columns and nothing else takes it. Starting it
    // closes the details rail and the preview; opening either again while
    // comparing shows compare stacked under each input, as a narrow editor
    // does, until it is closed.
    const comparing = !!loc && compare !== null && compare !== viewLocale;
    const roomBeside = compareFits(editorRoom) && !previewShown && !rail.open;
    const sideBySide = comparing && roomBeside;
    const compareCode = comparing ? compare : null;
    const compareDir = locales.locales.find((l) => l.code === compare)?.dir ?? 'ltr';
    const otherSide = (code: string) => localeSide(code, compareDir, locales.label(code), locales.label(viewLocale));
    // The search engines' view of the page (ADR 0033, note of 2026-12-10):
    // one answer from the server for the Search engines card, the details
    // rail's "Search: n suggestions" and the preview column's search
    // views, asked for while any of them is on screen.
    const seoPreviewed = !!collection.seo?.preview && seoFields.length > 0;
    const [seoCardOnScreen, setSEOCardOnScreen] = useState(false);
    const [previewView, setPreviewView] = useState<PreviewView>('page');
    const seoInRail = railOpen && rail.view === 'details' && record !== null && viewing === 0 && !deleted;
    const seo = useSEOPreview(
        collection.name,
        record?.id ?? null,
        form.data,
        seoPreviewed && (seoCardOnScreen || seoInRail || (previewShown && previewView !== 'page')),
    );
    // goToSEOChecks opens the Search engines card, in its tab, and puts the
    // cursor on its suggestions (or the card, before they have come).
    const [seoFocus, setSEOFocus] = useState(0);
    function goToSEOChecks() {
        const tab = tabs.find((tab) => tab.seo);
        if (tab) {
            setOpenTab(tab.id);
        }
        setSEOFocus((n) => n + 1);
    }
    useEffect(() => {
        if (seoFocus === 0) {
            return;
        }
        let tries = 0;
        let frame = 0;
        const step = () => {
            const target = window.document.getElementById('seo-checks') ?? window.document.getElementById('seo-card');
            if (target) {
                const still = window.matchMedia?.('(prefers-reduced-motion: reduce)').matches;
                target.focus({ preventScroll: true });
                target.scrollIntoView({ block: 'start', behavior: still ? 'auto' : 'smooth' });
                return;
            }
            if (++tries <= 20) {
                frame = requestAnimationFrame(step);
            }
        };
        frame = requestAnimationFrame(step);
        return () => cancelAnimationFrame(frame);
    }, [seoFocus]);
    function startCompare(code: string | null) {
        setCompare(code);
        if (code !== null && code !== viewLocale && compareFits(editorRoom)) {
            setPreviewOpen(false, false);
            if (rail.open) {
                rail.setOpen(false, false);
            }
        }
    }
    // startVersionCompare starts comparing versions (VersionCompare.tsx),
    // which shows saved versions only: with unsaved changes it asks to save
    // them first, and starts once the save is done.
    const [askSaveFirst, setAskSaveFirst] = useState<CompareTarget | null>(null);
    const afterSave = useRef<(() => void) | null>(null);
    const compareOpener = useRef('');
    function startVersionCompare(target: CompareTarget) {
        // A menu gives the cursor back to its button before its item runs.
        const active = window.document.activeElement;
        compareOpener.current =
            active instanceof HTMLElement ? (active.getAttribute('aria-label') ?? active.textContent ?? '').trim() : '';
        if (dirty && !readOnly) {
            setAskSaveFirst(target);
            return;
        }
        onCompare(target, compareOpener.current);
    }
    function saveAndCompare() {
        const target = askSaveFirst;
        setAskSaveFirst(null);
        if (target === null) {
            return;
        }
        afterSave.current = () => onCompare(target, compareOpener.current);
        save();
    }
    const previewButton = useRef<HTMLButtonElement>(null);
    function openPreview() {
        setPreviewHidden(false);
        if (!previewOpen) {
            setPreviewOpen(true);
        }
    }
    // The cursor goes back to the Preview button once the form is no
    // longer under the preview (an inert form takes no focus).
    const [focusPreviewButton, setFocusPreviewButton] = useState(0);
    useEffect(() => {
        if (focusPreviewButton > 0) {
            previewButton.current?.focus();
        }
    }, [focusPreviewButton]);
    function showForm() {
        setPreviewHidden(true);
        setFocusPreviewButton((n) => n + 1);
    }
    const railBeside = record !== null && rail.open && rail.wide && !previewShown;
    const sideInRail = railBeside && (rail.view === 'details' || history.length === 0);
    // Without the rail beside the form, the sidebar fields go at the end of
    // the first tab, not under every tab: they are part of the content, not
    // of Media or Search engines.
    const sideInFirstTab = !sideInRail && tabs.length > 0;
    const tabFields = (tab: (typeof tabs)[number]) => [
        ...tab.groups.flatMap((g) => g.fields),
        ...(tab.seo ?? []),
        ...(sideInFirstTab && tab.id === tabs[0]?.id ? sideGroups.flatMap((g) => g.fields) : []),
    ];
    const tabOf = (name: string) => tabs.find((tab) => tabFields(tab).some((f) => f.name === name));
    // The errors and browser-only problems of a tab's fields.
    const tabErrors = (tab: (typeof tabs)[number]) => {
        const names = new Set(tabFields(tab).map((f) => f.name));
        return [...Object.keys(errors), ...Object.keys(shownProblems)].filter((key) =>
            names.has(key.split('.')[0] ?? ''),
        ).length;
    };
    // reveal opens a field's tab (and the field, when it is collapsed) and
    // puts the cursor in it.
    function reveal(name: string) {
        const tab = tabOf(name);
        if (tab) {
            setOpenTab(tab.id);
        }
        setOpened((all) => new Set(all).add(name));
        setFocusField(name);
    }
    // Click-to-edit (ADR 0032): a click on a marked element in the preview
    // opens the field at its path, with its tab, its collapsed field and the
    // item cards around it, and puts the cursor in it.
    const [revealTarget, setRevealTarget] = useState<RevealTarget | null>(null);
    function revealPath(path: string) {
        const top = path.split('.')[0] ?? '';
        const tab = tabOf(top);
        if (tab) {
            setOpenTab(tab.id);
        }
        setOpened((all) => new Set(all).add(top));
        setRevealTarget({ path, n: Date.now() });
    }
    useEffect(() => {
        if (!revealTarget) {
            return;
        }
        // The tab, the field and the cards open over a few renders: wait
        // for the field itself, then settle for the nearest one there.
        let tries = 0;
        let frame = 0;
        const step = () => {
            if (fieldBox(revealTarget.path)?.path === revealTarget.path || ++tries > 20) {
                focusFieldAt(revealTarget.path);
                return;
            }
            frame = requestAnimationFrame(step);
        };
        frame = requestAnimationFrame(step);
        return () => cancelAnimationFrame(frame);
    }, [revealTarget]);
    // A click in the preview on another record's field (an article's
    // author) opens that record with the preview kept and the field focused.
    useEffect(() => {
        const next = takePreviewHandoff(collection.name, record?.id ?? '');
        if (next === null) {
            return;
        }
        if (canPreview) {
            openPreview();
        }
        if (next) {
            revealPath(next);
        }
        // eslint-disable-next-line react-hooks/exhaustive-deps -- once per record
    }, [collection.name, record?.id]);
    // The field the cursor is in, which the preview highlights back.
    const [focusedPath, setFocusedPath] = useState('');
    useEffect(() => {
        const onFocus = (e: FocusEvent) => {
            const el = e.target instanceof Element ? e.target : null;
            if (!el || el.closest('[data-preview-column]')) {
                return;
            }
            setFocusedPath(el.closest('[data-field]')?.getAttribute('data-field') ?? '');
        };
        window.addEventListener('focusin', onFocus);
        return () => window.removeEventListener('focusin', onFocus);
    }, []);
    // What the preview's outlines say, for every field and item the form
    // holds now.
    const labels = useMemo(() => markLabels(collection.fields, form.data), [collection.fields, form.data]);

    // Comments (ADR 0031, phase 3a): the document's conversations, in the
    // details rail, with a count beside each field that has open ones.
    const commentsOn = record !== null && !deleted && !!can.comment?.allowed;
    const commentsApi = useMemo(
        () => commentsAPI(paths.root, collection.name, record?.id ?? ''),
        [paths.root, collection.name, record?.id],
    );
    const comments = useThreads(commentsApi, commentsOn);
    const openThreads = comments.threads.filter((th) => !th.resolved_at).length;
    const [draftOn, setDraftOn] = useState<{ path: string; n: number } | null>(null);
    const [threadFocus, setThreadFocus] = useState<{ id: string; n: number } | null>(null);
    const commentLabel = (path: string) => labels[path] ?? fieldLabel(path.split('.')[0] ?? path);
    function showComments() {
        showRail('comments');
    }
    function startComment(path: string) {
        showComments();
        setDraftOn({ path, n: Date.now() });
    }
    const commentsHere = useMemo<CommentsHere | null>(
        () =>
            commentsOn
                ? {
                      counts: openCounts(comments.threads),
                      canComment: true,
                      label: commentLabel,
                      open: (path) => {
                          showComments();
                          const first = comments.threads.find((th) => !th.resolved_at && markerPath(th.path) === path);
                          if (first) {
                              setThreadFocus({ id: first.id, n: Date.now() });
                          }
                      },
                      start: startComment,
                  }
                : null,
        // The functions read the latest state when called.
        // eslint-disable-next-line react-hooks/exhaustive-deps
        [commentsOn, comments.threads, labels, inPreview],
    );
    // The rail's Comments view shows them fresh.
    const commentsShown = railOpen && rail.view === 'comments';
    useEffect(() => {
        if (commentsShown && commentsOn) {
            void comments.reload();
        }
        // eslint-disable-next-line react-hooks/exhaustive-deps
    }, [commentsShown]);
    // A notification's link names a conversation: open it.
    useEffect(() => {
        const id = new URLSearchParams(window.location.search).get('comment');
        if (id && commentsOn) {
            showComments();
            setThreadFocus({ id, n: Date.now() });
        }
        // eslint-disable-next-line react-hooks/exhaustive-deps -- once per record
    }, [collection.name, record?.id]);
    // ⌘⌥M (Ctrl+Alt+M) comments on the field the cursor is in, or on the
    // document.
    useEffect(() => {
        if (!commentsOn) {
            return;
        }
        const onKey = (e: KeyboardEvent) => {
            if ((isMac ? e.metaKey : e.ctrlKey) && e.altKey && !e.shiftKey && e.code === 'KeyM') {
                e.preventDefault();
                const active = window.document.activeElement;
                const inForm = active instanceof Element && !active.closest('aside, [data-preview-column]');
                startComment(inForm ? (active.closest('[data-field]')?.getAttribute('data-field') ?? '') : '');
            }
        };
        window.addEventListener('keydown', onKey);
        return () => window.removeEventListener('keydown', onKey);
        // eslint-disable-next-line react-hooks/exhaustive-deps
    }, [commentsOn, inPreview]);
    // After a refused save: reveal the first field with an error, in the
    // order of the tabs, and return the tab's title when that opened
    // another tab.
    function revealFirstError(keys: string[]): string | null {
        if (inLayout && pageField) {
            // The page layout: the block with the first error, or the page
            // settings, with the cursor in the field.
            const first = keys.find(isFieldError);
            const [top, at, ...rest] = (first ?? '').split('.');
            const item = top === pageField.name && at !== undefined ? pageItems[Number(at)] : undefined;
            if (item) {
                pickBlock(item._key);
                revealPath([pageField.name, item._key, ...rest].join('.'));
            } else if (top && top !== pageField.name) {
                pickBlock(null);
                reveal(top);
            }
            return null;
        }
        if (tabs.length === 0) {
            return null;
        }
        const names = new Set(keys.map((key) => key.split('.')[0]));
        const order = [...tabs.flatMap(tabFields), ...(sideInFirstTab ? [] : sideGroups.flatMap((g) => g.fields))];
        const first = order.find((f) => names.has(f.name));
        if (!first) {
            return null;
        }
        const tab = tabOf(first.name);
        reveal(first.name);
        return tab && tab.id !== openTab ? tab.title : null;
    }
    // The list of errors above the tabs, each opening its field.
    const errorItems =
        tabs.length > 0
            ? Object.entries(errors)
                  .filter(([key]) => isFieldError(key))
                  .map(([key, message]) => ({ key, label: pathLabel(collection.fields, key), message }))
            : [];
    // AI's text tasks in a field's menu and Suggest in the Search engines
    // card (ADR 0053, phase 2): on a saved record, for the fields the
    // server names, while the field may change.
    const aiFields = new Set(ai && record && document.ai ? document.ai.edit : []);
    const aiSEOFields = ai && record && document.ai ? document.ai.seo : [];
    const canAIText = (f: FieldMeta) =>
        aiFields.has(f.name) && !readOnly && !deleted && !form.processing && !fieldLocked(f) && !f.locked;
    const canSuggestSEO =
        aiSEOFields.length > 0 &&
        !readOnly &&
        !deleted &&
        collection.fields.some((f) => aiSEOFields.includes(f.name) && !fieldLocked(f) && !f.locked);
    function startTextTask(field: FieldMeta, task: TextTask) {
        if (!record) {
            return;
        }
        const code = field.localized && locales.on ? viewLocale : (pannier.content?.code ?? '');
        setTextRequest({
            task,
            field,
            value: form.data[field.name] ?? null,
            collection: collection.name,
            id: record.id,
            locale: viewLocale,
            lang: code,
            dir: locales.locales.find((l) => l.code === code)?.dir ?? pannier.content?.dir ?? 'ltr',
        });
    }
    // applyAI fills what an answer suggests, for the fields the person
    // left as they were when it was asked, and returns their names and an
    // Undo that puts back the values and marks they had just before. Fields
    // changed meanwhile keep the person's text, and a toast says which.
    function applyAI(
        task: Parameters<typeof suggest>[1],
        model: string,
        values: Record<string, Value>,
        sent: Record<string, Value>,
    ) {
        const { kept, changed } = unchangedSince(sent, latest.current, Object.keys(values));
        if (changed.length > 0) {
            toast(
                t('ai.changedMeanwhile', {
                    count: changed.length,
                    fields: formatList(changed.map((name) => fieldLabel(name))),
                }),
                'error',
            );
        }
        const filled = Object.fromEntries(kept.map((name) => [name, values[name] ?? null]));
        const before = Object.fromEntries(kept.map((name) => [name, latest.current[name] ?? null]));
        const marks = latestSuggestions.current;
        if (kept.length > 0) {
            form.setData((data) => ({ ...data, ...filled }));
            setSuggestions((s) => suggest(s, task, model, filled));
        }
        const undo = {
            label: t('common.undo'),
            undo: true,
            onSelect: () => {
                form.setData((data) => ({ ...data, ...before }));
                setSuggestions((s) => withdraw(s, marks, kept));
            },
        };
        return { kept, undo };
    }
    function acceptText(answer: TextAnswer) {
        const request = textRequest;
        const field = request?.field;
        setTextRequest(null);
        if (!field || !request) {
            return;
        }
        const { kept, undo } = applyAI(
            answer.task,
            answer.model,
            { [field.name]: answer.value },
            { [field.name]: request.value },
        );
        if (kept.length === 0) {
            return;
        }
        toast(t('ai.text.accepted', { field: field.label }), 'success', undo);
        reveal(field.name);
    }
    async function suggestSEO() {
        if (!record || suggestingSEO) {
            return;
        }
        seoAbort.current?.abort();
        const controller = new AbortController();
        seoAbort.current = controller;
        setSuggestingSEO(true);
        const sent = { ...form.data };
        try {
            const answer = await askAI<SEOAnswer>(
                paths.aiSEO,
                { collection: collection.name, id: record.id, locale: viewLocale, values: keepDecorative(form.data) },
                controller.signal,
            );
            const values = Object.fromEntries(
                answer.fields
                    .filter((name) => {
                        const f = collection.fields.find((f) => f.name === name);
                        return f && !fieldLocked(f) && !f.locked;
                    })
                    .map((name) => [name, answer.values[name] ?? '']),
            );
            if (Object.keys(values).length === 0) {
                return;
            }
            const { kept: names, undo } = applyAI('seo', answer.model, values, sent);
            if (names.length === 0) {
                return;
            }
            toast(t('ai.seo.done', { count: names.length }), 'success', undo);
            const first = names[0];
            if (first) {
                reveal(first);
            }
        } catch (e) {
            if (e instanceof AIError) {
                toast(e.message, 'error');
            }
        } finally {
            if (seoAbort.current === controller) {
                setSuggestingSEO(false);
            }
        }
    }
    const seoAI = canSuggestSEO
        ? { onSuggest: () => void suggestSEO(), busy: suggestingSEO, model: ai?.model ?? '', disabled: form.processing }
        : undefined;

    // fieldCell draws a field: in a card's grid (plain); as the left cell of
    // a side-by-side row (cell), whose row is hidden instead; or across
    // both columns (span), a list field with its items' counterparts.
    const fieldCell = (field: FieldMeta, mode: 'plain' | 'cell' | 'span') => (
        <div
            key={field.name}
            data-field={field.name}
            className={`group/field relative ${mode === 'plain' ? fieldWidthClass(field) : 'min-w-0'} ${field.when ? 'animate-field-in' : ''}`}
            hidden={mode !== 'cell' && hidden.has(field.name)}
        >
            <Changed marked={!isNew && changed.includes(field)}>
                <FieldInput
                    // RequiredWhen marks the field required while its rule holds.
                    field={
                        !field.required && field.requiredWhen && isRequired(field, rules)
                            ? { ...field, required: true }
                            : field
                    }
                    value={form.data[field.name] ?? null}
                    values={form.data}
                    error={errors[field.name]}
                    errors={errors}
                    disabled={readOnly || form.processing || fieldLocked(field)}
                    options={document.options[field.name] ?? []}
                    titles={document.titles?.[field.name]}
                    saved={isNew ? undefined : (initial[field.name] ?? null)}
                    onChange={(value) => form.setData(field.name, value)}
                    onProblem={reportProblem(field.name)}
                    problemAt={reportProblem}
                    compare={mode === 'span' && isList(field) ? listCompareOf(field) : undefined}
                    labelHint={
                        localized && !field.localized ? (
                            <>
                                <SharedMark locked={!readOnly && fieldLocked(field) ? lockedReason : undefined} />
                                {isSuggested(suggestions, field.name, form.data[field.name] ?? null) && <AIMark />}
                                {isPrefilled(field.name) && <PrefillMark />}
                            </>
                        ) : isSuggested(suggestions, field.name, form.data[field.name] ?? null) ? (
                            <AIMark />
                        ) : isPrefilled(field.name) ? (
                            <PrefillMark />
                        ) : undefined
                    }
                />
                {notes(field)}
            </Changed>
            {/* After the input, so focusing the field's box finds the input first. */}
            {!markerInLabelRow(field) &&
                (canAIText(field) ? (
                    <div className="absolute top-0 end-0 z-[1] flex items-center gap-0.5">
                        <AIFieldMenu
                            field={field}
                            empty={!hasValue(form.data[field.name] ?? null)}
                            onPick={(task) => startTextTask(field, task)}
                        />
                        <CommentMarker path={field.name} place="row" />
                    </div>
                ) : (
                    <CommentMarker path={field.name} place="corner" />
                ))}
        </div>
    );
    const renderField = (field: FieldMeta) => fieldCell(field, 'plain');
    // Whether "Use suggestion" in the Search engines card may fill a field.
    const seoEditable = (field: FieldMeta) =>
        !readOnly && !form.processing && !fieldLocked(field) && !field.locked && !field.readOnly;
    const isList = (field: FieldMeta) => field.kind === 'group' || field.kind === 'blocks';
    // The other language's value of a localized field, while comparing.
    const otherValue = (field: FieldMeta): Value | undefined =>
        compareCode ? loc?.values[field.name]?.[compareCode] : undefined;
    // Copy from the right column: where the field can change and the
    // value differs.
    const canCopy = (field: FieldMeta) =>
        !readOnly &&
        !form.processing &&
        !fieldLocked(field) &&
        !field.locked &&
        !field.readOnly &&
        hasValue(otherValue(field) ?? null) &&
        !sameValue(otherValue(field) ?? null, form.data[field.name] ?? null);
    // copyFrom copies a field's value from the other language, items with
    // their keys, as an unsaved change. Replacing a value can be undone
    // from the toast; the cursor goes to the field.
    function copyFrom(field: FieldMeta) {
        if (!compareCode) {
            return;
        }
        const before = form.data[field.name] ?? null;
        form.setData(field.name, structuredClone(otherValue(field) ?? null));
        toast(
            t('locale.copiedField', { field: field.label, locale: locales.label(compareCode) }),
            'success',
            hasValue(before)
                ? { label: t('common.undo'), undo: true, onSelect: () => form.setData(field.name, before) }
                : undefined,
        );
        setFocusField(field.name);
    }
    const listCompareOf = (field: FieldMeta) =>
        compareCode && field.localized
            ? listCompare({
                  field,
                  other: otherValue(field),
                  mine: form.data[field.name],
                  side: otherSide(compareCode),
                  onCopy: canCopy(field) ? () => copyFrom(field) : undefined,
              })
            : undefined;
    // renderRow draws a field as a row of the side-by-side compare: a
    // localized field with its value in the other language beside it, a
    // shared one across both columns.
    const renderRow = (field: FieldMeta) =>
        !compareCode || !field.localized || isList(field) ? (
            fieldCell(field, 'span')
        ) : (
            <CompareRow
                key={field.name}
                hidden={hidden.has(field.name)}
                left={fieldCell(field, 'cell')}
                right={
                    <CompareCell
                        field={field}
                        value={otherValue(field)}
                        side={otherSide(compareCode)}
                        onCopy={canCopy(field) ? () => copyFrom(field) : undefined}
                        untranslated={!hasValue(form.data[field.name] ?? null) && hasValue(otherValue(field) ?? null)}
                    />
                }
            />
        );
    const render = sideBySide ? renderRow : renderField;
    // notes go under an input: the locale's.
    const notes = (field: FieldMeta) => localeNotes(field);
    // Under a localized input: the value it falls back to while it is
    // empty, with "Copy from …", and with compare on, its value in the
    // other locale.
    function localeNotes(field: FieldMeta) {
        // The locale a read fell back to; in the default locale, which has
        // no fallback, any other locale with a value.
        const read = fallback[field.name];
        // A site string (ADR 0040) nobody has written in this locale, nor in
        // a locale it falls back to, shows its default from the code: on a
        // site without locales, and before the strings are first saved, too.
        if (
            field.readDefault !== undefined &&
            !hasValue(form.data[field.name] ?? null) &&
            (read === undefined || read === 'default')
        ) {
            return (
                <>
                    <DefaultHint
                        value={field.readDefault}
                        disabled={readOnly || form.processing || fieldLocked(field)}
                        onCopy={() => form.setData(field.name, field.readDefault ?? null)}
                    />
                    {loc && compare && compare !== viewLocale && !sideBySide && (
                        <CompareValue
                            field={field}
                            value={loc.values[field.name]?.[compare]}
                            label={locales.label(compare)}
                            code={compare}
                            titles={document.titles?.[field.name]}
                        />
                    )}
                </>
            );
        }
        if (!loc || !field.localized) {
            return null;
        }
        const values = loc.values[field.name] ?? {};
        const from =
            read ??
            (inDefault ? locales.locales.find((l) => !l.default && hasValue(values[l.code] ?? null))?.code : undefined);
        const shown = from ? (read ? (record?.[field.name] ?? null) : (values[from] ?? null)) : null;
        const hint = from !== undefined && hasValue(shown) && !hasValue(form.data[field.name] ?? null);
        // Side by side, the value from the language on the right is beside
        // the input already.
        const fallsBack = hint && !(sideBySide && from === compare);
        const stacked = comparing && !sideBySide;
        if (!fallsBack && !stacked) {
            return null;
        }
        // While the banner offers to fill the whole translation, the
        // title's own Copy from link would be a third way to do it.
        const bannerFills = fillPrompt && field.name === collection.titleField && titleIsText;
        return (
            <>
                {from && fallsBack && !bannerFills && (
                    <FallbackHint
                        field={field}
                        value={shown}
                        from={locales.label(from)}
                        // The heading already shows the title greyed.
                        compact={field.name === collection.titleField && titleIsText}
                        disabled={readOnly || form.processing || fieldLocked(field)}
                        onCopy={() => form.setData(field.name, structuredClone(shown))}
                        titles={document.titles?.[field.name]}
                    />
                )}
                {compare && stacked && (
                    <CompareValue
                        field={field}
                        value={values[compare]}
                        label={locales.label(compare)}
                        code={compare}
                        titles={document.titles?.[field.name]}
                    />
                )}
            </>
        );
    }
    const cards = (groups: typeof mainGroups) =>
        visibleGroups(groups).map((group) => (
            <FieldCard
                key={group.title}
                group={group}
                shows={shows}
                render={render}
                onOpen={readOnly ? undefined : openField}
                side={sideBySide}
            />
        ));
    // Beside the title: a select field's value (collections without drafts)
    // and a deleted record's mark. The publishing status is in the details
    // rail and on the publish button, so it is not repeated here.
    // A title AI filled is marked beside it: it has no label of its own.
    const titleSuggested =
        !!titleField && isSuggested(suggestions, titleField.name, form.data[titleField.name] ?? null);
    const chips = (
        <>
            {statusField && status && (
                <Badge tone={optionTone(statusField, status)}>{optionLabel(statusField, status)}</Badge>
            )}
            {references.map((f) => {
                const value = display(form.data[f.name]);
                return (
                    value && (
                        <Badge key={f.name}>
                            {/* A reference reads left to right in every language. */}
                            <bdi dir="ltr" title={f.label}>
                                {value}
                            </bdi>
                        </Badge>
                    )
                );
            })}
            {deleted && <Badge tone="danger">{t('document.deleted')}</Badge>}
            {titleSuggested && <AIMark />}
        </>
    );
    const hasChips = !!status || deleted || titleSuggested || references.some((f) => display(form.data[f.name]) !== '');
    // Filling this locale from another (lib/fill.ts): every localized
    // field the editor may change, as unsaved changes to review and save.
    const canFill =
        !!loc && localized && !isNew && !readOnly && viewing === 0 && !deleted && canLocalized && !seesPublished;
    const fillCodes = locales.locales.filter((l) => l.code !== viewLocale).map((l) => l.code);
    const sourceValues = (code: string) =>
        Object.fromEntries(collection.fields.map((f) => [f.name, loc?.values[f.name]?.[code] ?? null]));
    const fillPlan = (code: string, mode: FillMode) => planFill(collection.fields, sourceValues(code), form.data, mode);
    const [filling, setFilling] = useState<string | null>(null);
    // An empty translation offers to be filled from the default locale.
    const mayPrompt = canFill && !inDefault && !dirty && !!loc?.locales[viewLocale]?.missing;
    // How much each locale would fill, worked out only while the dialog
    // or the prompt needs it.
    const fillSources: FillSource[] =
        canFill && (filling !== null || mayPrompt)
            ? (() => {
                  const counts = fillCounts(collection.fields, loc?.values ?? {}, fillCodes, form.data);
                  return fillCodes.map((code) => ({ code, label: locales.label(code), count: counts[code] ?? 0 }));
              })()
            : [];
    // The locale the dialog offers first: the default, else the first
    // with something to copy.
    function fillDefault(): string {
        const counts = fillCounts(collection.fields, loc?.values ?? {}, fillCodes, form.data);
        return (
            fillCodes.find((code) => code === locales.defaultCode && (counts[code] ?? 0) > 0) ??
            fillCodes.find((code) => (counts[code] ?? 0) > 0) ??
            fillCodes[0] ??
            ''
        );
    }
    function applyFill(code: string, mode: FillMode) {
        const plan = fillPlan(code, mode);
        setFilling(null);
        if (plan.filled.length === 0) {
            toast(t('locale.fillNone', { locale: locales.label(viewLocale) }));
            return;
        }
        form.setData((data) => ({ ...data, ...plan.values }));
        toast(t('locale.filled', { count: plan.filled.length, locale: locales.label(code) }));
        // The menu or prompt that started it is gone: the cursor goes to
        // the first field filled, opening its tab.
        const first = plan.filled[0];
        if (first) {
            reveal(first);
        }
    }
    // fillFrom fills at once when nothing here would be overwritten, and
    // asks first otherwise.
    function fillFrom(code: string) {
        if (fillPlan(code, 'all').conflicts.length > 0) {
            setFilling(code);
            return;
        }
        applyFill(code, 'all');
    }
    const fillPrompt = mayPrompt && (fillSources.find((s) => s.code === locales.defaultCode)?.count ?? 0) > 0;

    // Translate from the default locale with AI (ADR 0053): the server reads
    // the saved source values the editor may read and change, and the
    // answer fills the form unsaved, each field marked until edited.
    const translatable = (f: FieldMeta) =>
        f.localized &&
        (f.kind === 'text' || f.kind === 'longtext' || f.kind === 'richtext') &&
        !fieldLocked(f) &&
        !f.locked &&
        !f.readOnly &&
        !hidden.has(f.name) &&
        hasValue(loc?.values[f.name]?.[locales.defaultCode] ?? null);
    const canTranslate = !!ai && canFill && !inDefault && collection.fields.some(translatable);
    function startTranslate() {
        if (translating) {
            return;
        }
        // Fields that already have text here are replaced only once the
        // editor agrees.
        const replaced = collection.fields.filter((f) => translatable(f) && hasValue(form.data[f.name] ?? null));
        if (replaced.length > 0) {
            setConfirmTranslate(replaced.map((f) => f.label));
            return;
        }
        void runTranslate();
    }
    async function runTranslate() {
        setConfirmTranslate(null);
        translateAbort.current?.abort();
        const controller = new AbortController();
        translateAbort.current = controller;
        setTranslating(true);
        const from = locales.label(locales.defaultCode);
        const sent = { ...form.data };
        try {
            const answer = await askAI<TranslateAnswer>(
                paths.aiTranslate,
                { collection: collection.name, id: record?.id, from: locales.defaultCode, locale: viewLocale },
                controller.signal,
            );
            if (answer.fields.length === 0) {
                toast(t('ai.translate.nothing', { locale: from }));
                return;
            }
            const { kept, undo } = applyAI('translate', answer.model, answer.values, sent);
            if (kept.length === 0) {
                return;
            }
            const skipped = answer.skipped.map((name) => collection.fields.find((f) => f.name === name)?.label ?? name);
            toast(
                skipped.length > 0
                    ? t('ai.translate.doneSkipped', {
                          count: kept.length,
                          locale: from,
                          fields: formatList(skipped),
                      })
                    : t('ai.translate.done', { count: kept.length, locale: from }),
                'success',
                undo,
            );
            const first = kept[0];
            if (first) {
                reveal(first);
            }
        } catch (e) {
            if (e instanceof AIError) {
                toast(e.message, 'error');
            }
        } finally {
            if (translateAbort.current === controller) {
                setTranslating(false);
            }
        }
    }

    // The content locale, with the actions in the header's first row.
    const localeControls = localized && (
        <>
            <LocaleSwitcher
                locales={locales}
                doc={loc}
                compare={compare}
                onCompare={startCompare}
                fieldLabel={fieldLabel}
                disabled={isNew ? t('locale.newRecord', { locale: locales.label(locales.defaultCode) }) : undefined}
                onFill={canFill && !form.processing ? () => setFilling(fillDefault()) : undefined}
                onTranslate={canTranslate && !form.processing && !translating ? startTranslate : undefined}
            />
            {comparing && !sideBySide && <CompareChip label={locales.label(compare)} onStop={() => setCompare(null)} />}
        </>
    );

    // A form with submissions goes with them when the editor may delete
    // them (ADR 0034, section 1); the server refuses otherwise.
    const formSubmissions = document.submissions?.all ?? 0;
    const withSubmissions = formSubmissions > 0 && document.submissions?.canDelete === true;

    function destroy() {
        if (record) {
            const url = paths.document(collection.name, record.id);
            router.delete(withSubmissions ? `${url}${url.includes('?') ? '&' : '?'}with_submissions=1` : url, {
                onFinish: () => setConfirm(null),
            });
        }
    }

    function restore() {
        if (record) {
            router.post(
                paths.restore(collection.name, record.id, viewing, canPublish && restoreAndPublish),
                undefined,
                {
                    onFinish: () => setConfirm(null),
                },
            );
        }
    }

    function unpublish() {
        if (record) {
            router.post(paths.action(collection.name, record.id, 'unpublish'), undefined, {
                preserveScroll: true,
                onFinish: () => setConfirm(null),
            });
        }
    }

    // publishVersion publishes the version on view; the working copy stays.
    function publishVersion() {
        if (record) {
            router.post(
                paths.action(collection.name, record.id, 'publish'),
                { version: viewing, _version: saved },
                { preserveScroll: true, onFinish: () => setConfirm(null) },
            );
        }
    }

    function copy(textToCopy: string, message: string) {
        void navigator.clipboard.writeText(textToCopy).then(() => toast(message));
    }

    // The save bar floats under the page, lined up with its column: a card
    // like the others while everything is saved, raised and edged with the
    // accent while there are unsaved changes, and with the warning colour
    // when someone saved first.
    const saveBar =
        !readOnly || (canPublish && !isNew && viewing === 0 && !deleted) ? (
            <div
                className={`flex min-h-14 flex-wrap items-center justify-end gap-x-3 gap-y-1.5 rounded-xl bg-surface px-3 py-2 transition-shadow sm:h-14 sm:flex-nowrap sm:px-4 sm:py-0 ${
                    stale ? 'shadow-pop ring-1 ring-warning' : dirty ? 'shadow-pop ring-1 ring-accent' : 'shadow-card'
                }`}
            >
                {/* On a narrow screen the state has a line of its own and wraps,
                    rather than being cut to "S…" (WCAG 1.4.10). */}
                <p
                    id="document-save-state"
                    className="flex min-w-0 flex-1 basis-full items-center gap-2 text-[13px] text-muted sm:basis-auto"
                    aria-live="polite"
                >
                    {stale ? (
                        <>
                            <TriangleAlert className="size-4 shrink-0 text-warning" aria-hidden />
                            <span
                                className="sm:truncate"
                                title={newerFields ? t('document.changedFields', { fields: newerFields }) : undefined}
                            >
                                <Trans
                                    k={
                                        newest
                                            ? dirty
                                                ? 'document.staleBy'
                                                : 'document.staleByOpen'
                                            : dirty
                                              ? 'document.staleNewer'
                                              : 'document.staleNewerOpen'
                                    }
                                    params={{ actor: newest?.actor ?? '', number: newest?.number ?? '' }}
                                    values={{
                                        b: (text) => <span className="font-medium text-fg">{text}</span>,
                                    }}
                                />
                            </span>
                            {canPublish && (
                                <span className="shrink-0 text-fg">
                                    {t('document.publishLoadFirst', { version: newest?.number ?? '' })}
                                </span>
                            )}
                        </>
                    ) : dirty && isNew ? (
                        <>
                            <span className="size-2 shrink-0 rounded-full bg-warning" aria-hidden />
                            {t('document.notCreatedYet')}
                        </>
                    ) : dirty ? (
                        <>
                            <span className="size-2 shrink-0 rounded-full bg-accent" aria-hidden />
                            <span className="font-medium text-fg sm:truncate">
                                {t('document.unsavedChanges', { count: changed.length })}
                            </span>
                            <span className="hidden truncate sm:inline">
                                · {formatList(changed.map((f) => f.label))}
                            </span>
                        </>
                    ) : isNew ? (
                        t('collection.new', { singular: collection.singular.toLowerCase() })
                    ) : (
                        <>
                            <span className="size-2 shrink-0 rounded-full bg-success" aria-hidden />
                            <span className="sm:truncate">
                                <Trans
                                    k={lastSave ? 'document.savedAsBy' : 'document.savedAs'}
                                    params={{
                                        base,
                                        ago: lastSave ? timeAgo(lastSave.createdAt) : '',
                                        actor: lastSave?.actor ?? '',
                                    }}
                                    values={{
                                        b: (text) => <span className="font-medium text-fg tabular-nums">{text}</span>,
                                    }}
                                />
                            </span>
                        </>
                    )}
                </p>
                {!isNew && (dirty || stale) && (
                    <span
                        className={`hidden shrink-0 text-[12px] tabular-nums sm:inline ${stale ? 'font-medium text-warning' : 'text-subtle'}`}
                    >
                        {t('document.basedOn', { base })}
                    </span>
                )}
                {stale ? (
                    <Button
                        tone="ghost"
                        onClick={() => (dirty ? setConfirm('latest') : onLoadLatest())}
                        disabled={form.processing}
                    >
                        {t('document.loadVersion', { version: newest?.number ?? '' })}
                    </Button>
                ) : (
                    dirty &&
                    !isNew && (
                        <Button tone="ghost" onClick={() => form.reset()} disabled={form.processing}>
                            {t('document.discard')}
                        </Button>
                    )
                )}
                {!readOnly && (
                    <Button
                        type="submit"
                        tone={canPublish || mainAction ? 'secondary' : 'primary'}
                        disabled={form.processing || (!isNew && !dirty)}
                        title={stale ? t('document.saveOnTop', { version: newest?.number ?? '' }) : undefined}
                        aria-keyshortcuts={modShortcut('S')}
                    >
                        {isNew
                            ? canPublish
                                ? t('document.createDraft')
                                : t('document.create')
                            : stale
                              ? t('document.saveAnyway')
                              : t('common.save')}
                        <span className="ms-1 hidden items-center gap-0.5 opacity-70 sm:inline-flex" aria-hidden>
                            {/* i18n-ignore: a key name */}
                            <span className="text-[11px]">{modKey}S</span>
                        </span>
                    </Button>
                )}
                {!canPublish && recordActions.length > 0 && (
                    <div className="flex shrink-0">
                        {mainAction && (
                            <Button
                                onClick={() => startAction(mainAction)}
                                disabled={actionBusy || actionBlocked() !== null}
                                title={actionBlocked() ?? undefined}
                                className={menuActions.length > 0 ? 'rounded-e-none' : ''}
                            >
                                {mainAction.label}
                            </Button>
                        )}
                        {menuActions.length > 0 && (
                            <Menu
                                label={t('actions.menu')}
                                side="top"
                                trigger={(props) =>
                                    mainAction ? (
                                        <button
                                            type="button"
                                            {...props}
                                            aria-label={t('actions.more')}
                                            title={t('actions.more')}
                                            className={`${buttonClass('primary')} rounded-s-none border-s border-accent-fg/25 px-1.5`}
                                        >
                                            <ChevronDown className="size-4" aria-hidden />
                                        </button>
                                    ) : (
                                        <button type="button" {...props} className={buttonClass('primary')}>
                                            {t('actions.menu')}
                                            <ChevronDown className="size-4" aria-hidden />
                                        </button>
                                    )
                                }
                                items={actionItems(menuActions, startAction, actionBlocked)}
                            />
                        )}
                    </div>
                )}
                {canPublish && (
                    <div className="flex shrink-0">
                        <Button
                            onClick={() => publish()}
                            aria-keyshortcuts={modShortcut('Shift+Enter')}
                            disabled={form.processing || publishBusy || publishBlocked !== ''}
                            title={publishBlocked || (isNew || dirty ? publishLabel : undefined)}
                            aria-describedby={publishBlocked ? 'document-save-state' : undefined}
                            className={isNew ? '' : 'rounded-e-none'}
                        >
                            {/* Narrow screens say "Publish"; the title says the rest. */}
                            <span className="hidden sm:inline">{publishLabel}</span>
                            <span className="sm:hidden">
                                {published && !dirty ? t('document.published') : t('document.publish')}
                            </span>
                            <span className="ms-1 hidden text-[11px] opacity-70 sm:inline" aria-hidden>
                                {/* i18n-ignore: a key name */}
                                {modKey}⇧↵
                            </span>
                        </Button>
                        {!isNew && record && (
                            <Menu
                                label={t('document.publishing')}
                                side="top"
                                trigger={(props) => (
                                    <button
                                        type="button"
                                        {...props}
                                        aria-label={t('document.morePublishing')}
                                        title={t('document.morePublishing')}
                                        className={`${buttonClass('primary')} rounded-s-none border-s border-accent-fg/25 px-1.5`}
                                    >
                                        <ChevronDown className="size-4" aria-hidden />
                                    </button>
                                )}
                                items={[
                                    ...(canCompareLive
                                        ? [
                                              {
                                                  label: t('compare.withLive'),
                                                  icon: Columns2,
                                                  onSelect: () => startVersionCompare('live'),
                                              },
                                          ]
                                        : []),
                                    {
                                        label: t('document.scheduleMenu'),
                                        icon: CalendarClock,
                                        hint: schedules.length > 0 ? t('document.scheduleSet') : undefined,
                                        onSelect: () => setScheduling(true),
                                    },
                                    // The application's actions (ADR 0050):
                                    // the others after Schedule, the
                                    // destructive ones with Unpublish.
                                    ...(recordActions.some((a) => a.tone !== 'danger')
                                        ? [
                                              'separator' as const,
                                              ...actionItems(
                                                  recordActions.filter((a) => a.tone !== 'danger'),
                                                  startAction,
                                                  actionBlocked,
                                              ),
                                          ]
                                        : []),
                                    'separator' as const,
                                    ...actionItems(
                                        recordActions.filter((a) => a.tone === 'danger'),
                                        startAction,
                                        actionBlocked,
                                    ),
                                    {
                                        label: t('document.unpublish'),
                                        icon: CloudOff,
                                        danger: true,
                                        disabled: info._status === 'draft',
                                        hint:
                                            info._status === 'draft' ? t('document.unpublishNotPublished') : undefined,
                                        onSelect: () => setConfirm('unpublish'),
                                    },
                                ]}
                            />
                        )}
                    </div>
                )}
            </div>
        ) : undefined;

    // The editor's header: the way back and the record's actions, the
    // title, and under it the title's fallback (and compare, stacked).
    const headerDescription =
        document.submissions && record ? (
            <>
                {titleField && titleIsText ? notes(titleField) : null}
                <FormTabs formId={record.id} current="form" newCount={document.submissions.new} />
            </>
        ) : titleField && titleIsText ? (
            notes(titleField)
        ) : undefined;
    const headerBack = (
        <>
            <Link
                href={collection.single ? paths.home : paths.collection(collection.name)}
                className="-ms-1.5 grid size-7 shrink-0 place-items-center rounded-md text-muted hover:bg-hover hover:text-fg"
                aria-label={
                    collection.single
                        ? t('document.backToCollections')
                        : t('document.backTo', {
                              label: collection.label.toLowerCase(),
                          })
                }
                title={
                    collection.single
                        ? t('document.backToCollections')
                        : t('document.backTo', {
                              label: collection.label.toLowerCase(),
                          })
                }
            >
                <ArrowLeft className="size-4" aria-hidden />
            </Link>
            <nav aria-label={t('document.breadcrumb')} className="flex min-w-0 items-center">
                {collection.single ? (
                    <span className="flex min-w-0 items-center gap-1.5 px-1 text-[13px] font-medium text-muted">
                        <CollectionIcon name={collection.name} single={collection.single} icon={collection.icon} />
                        <span className="truncate">{collection.label}</span>
                    </span>
                ) : (
                    <Link
                        href={paths.collection(collection.name)}
                        className="flex h-7 min-w-0 items-center gap-1.5 rounded-md px-1 text-[13px] font-medium text-muted transition-colors hover:bg-hover hover:text-fg"
                    >
                        <CollectionIcon name={collection.name} single={collection.single} icon={collection.icon} />
                        <span className="truncate">{collection.label}</span>
                    </Link>
                )}
                {treePlace && treePlace.ancestors.length > 0 && (
                    <ol className="flex min-w-0 items-center">
                        {treePlace.ancestors.map((a, i) => (
                            <li
                                key={a.id}
                                className={`min-w-0 items-center ${
                                    i < treePlace.ancestors.length - 1 ? 'hidden md:flex' : 'flex'
                                }`}
                            >
                                <ChevronRight className="size-3.5 shrink-0 text-subtle" aria-hidden />
                                <Link
                                    href={paths.document(collection.name, a.id)}
                                    className="flex h-7 max-w-40 min-w-0 items-center rounded-md px-1 text-[13px] text-muted transition-colors hover:bg-hover hover:text-fg"
                                >
                                    <span className="truncate">{display(a.title) || t('common.untitled')}</span>
                                </Link>
                            </li>
                        ))}
                    </ol>
                )}
            </nav>
            {/* The record's actions share the row of the way back,
                                        so the title has the column's width to itself. */}
            <div className="ms-auto flex shrink-0 items-center gap-1 ps-2">
                {record && <PeopleStack people={people} onOpen={() => showRail('details')} />}
                {localeControls}
                {canPreview && (
                    <button
                        ref={previewButton}
                        type="button"
                        onClick={() =>
                            previewOpen && !(previewOver && previewHidden) ? setPreviewOpen(false) : openPreview()
                        }
                        // Over the form, pressed only while the preview shows.
                        aria-pressed={previewOpen && !(previewOver && previewHidden)}
                        aria-label={t('preview.open')}
                        title={t('preview.toggle')}
                        className={`inline-flex h-8 items-center gap-1.5 rounded-md px-2 text-[13px] transition-colors ${
                            previewOpen && !(previewOver && previewHidden)
                                ? 'bg-accent-soft text-accent-text'
                                : 'text-muted hover:bg-hover hover:text-fg'
                        }`}
                    >
                        <Eye className="size-4" aria-hidden />
                        <span className="hidden sm:inline">{t('preview.open')}</span>
                    </button>
                )}
                {!isNew && record && (
                    <button
                        type="button"
                        onClick={() => {
                            if (inPreview) {
                                setPaneRail(!paneRail);
                                return;
                            }
                            rail.setOpen(!rail.open);
                        }}
                        aria-pressed={railOpen}
                        aria-keyshortcuts={isMac ? 'Meta+.' : 'Control+.'}
                        title={t('rail.toggle', { keys: `${modKey}.` })}
                        className={`inline-flex h-8 items-center gap-1.5 rounded-md px-2 text-[13px] transition-colors ${
                            railOpen ? 'bg-accent-soft text-accent-text' : 'text-muted hover:bg-hover hover:text-fg'
                        }`}
                    >
                        <PanelRight className="size-4" aria-hidden />
                        <span className="hidden sm:inline">{t('rail.details')}</span>
                    </button>
                )}
                {!isNew && record && (
                    <Menu
                        label={t('document.actions')}
                        trigger={(props) => (
                            <button
                                type="button"
                                {...props}
                                aria-label={t('document.moreActions')}
                                title={t('document.moreActions')}
                                className={`${buttonClass('ghost')} px-2`}
                            >
                                <EllipsisVertical className="size-4 sm:hidden" aria-hidden />
                                <span className="hidden sm:inline">{t('document.moreActions')}</span>
                                <ChevronDown className="hidden size-3.5 sm:block" aria-hidden />
                            </button>
                        )}
                        items={[
                            ...(collection.single || collection.duplicable === false || viewOnly
                                ? []
                                : [
                                      {
                                          label: t('document.duplicate'),
                                          icon: Copy,
                                          disabled: deleted || !can.create.allowed || dirty,
                                          hint: !can.create.allowed
                                              ? t('document.notAllowed')
                                              : dirty
                                                ? t('document.saveFirst')
                                                : collection.notCopied?.length
                                                  ? // Fields the role may not
                                                    // change keep their
                                                    // defaults (ADR 0043).
                                                    t('document.notCopied', {
                                                        fields: formatList(collection.notCopied),
                                                    })
                                                  : undefined,
                                          onSelect: () => duplicate(),
                                      },
                                      // A tree page with pages under it can
                                      // be copied with them.
                                      ...(collection.tree && (treePlace?.descendants?.length ?? 0) > 0
                                          ? [
                                                {
                                                    label: t('document.duplicateSubpages'),
                                                    icon: CopyPlus,
                                                    disabled: deleted || !can.create.allowed || dirty,
                                                    hint: !can.create.allowed
                                                        ? t('document.notAllowed')
                                                        : dirty
                                                          ? t('document.saveFirst')
                                                          : undefined,
                                                    onSelect: () => duplicate(true),
                                                },
                                            ]
                                          : []),
                                  ]),
                            ...(document.siteURL
                                ? [
                                      {
                                          label: t('document.openOnSite'),
                                          icon: ExternalLink,
                                          onSelect: () => window.open(document.siteURL, '_blank', 'noopener'),
                                      },
                                  ]
                                : []),
                            {
                                label: t('document.copyId'),
                                icon: Fingerprint,
                                onSelect: () => copy(record.id, t('document.idCopied')),
                            },
                            {
                                label: t('document.copyLink'),
                                icon: Link2,
                                onSelect: () =>
                                    copy(
                                        `${window.location.origin}${pannier.path}/collections/${collection.name}/${record.id}`,
                                        t('document.linkCopied'),
                                    ),
                            },
                            ...(history.length > 0
                                ? [
                                      {
                                          label: t('document.viewHistory'),
                                          icon: History,
                                          onSelect: () => showRail('history'),
                                      },
                                  ]
                                : []),
                            ...(viewOnly
                                ? []
                                : [
                                      'separator' as const,
                                      {
                                          label: t('document.delete', {
                                              singular: collection.singular.toLowerCase(),
                                          }),
                                          icon: Trash2,
                                          danger: true,
                                          disabled: deleted || !can.delete.allowed,
                                          // Why not, own records
                                          // included (ADR 0043).
                                          hint: can.delete.allowed
                                              ? undefined
                                              : can.delete.reason || t('document.notAllowed'),
                                          onSelect: () => setConfirm('delete'),
                                      },
                                  ]),
                        ]}
                    />
                )}
                {neighbours && (
                    <div
                        role="group"
                        aria-label={t('document.recordNav', {
                            label: collection.label.toLowerCase(),
                        })}
                        className="ms-1 flex items-center"
                    >
                        <IconButton
                            icon={ChevronUp}
                            label={previousLabel}
                            aria-keyshortcuts="K"
                            disabled={!neighbours.previous}
                            onClick={() => go(neighbours.previous)}
                        />
                        <IconButton
                            icon={ChevronDown}
                            label={nextLabel}
                            aria-keyshortcuts="J"
                            disabled={!neighbours.next}
                            onClick={() => go(neighbours.next)}
                        />
                    </div>
                )}
            </div>
        </>
    );

    const titleRow = (
        <>
            {/* The title, with a deleted record's mark beside it. A
                sequence's reference, which no one edits, is a heading, not a locked input with its reason under it. */}
            {titleField && titleIsText && !titleField.sequence ? (
                <div className="max-w-full min-w-0">
                    <h1 className="sr-only">{title}</h1>
                    <Changed marked={!isNew && changed.includes(titleField)}>
                        <div data-field={titleField.name}>
                            <FieldInput
                                field={titleField}
                                isTitle
                                value={form.data[titleField.name] ?? null}
                                values={form.data}
                                error={form.errors[titleField.name]}
                                disabled={readOnly || form.processing || fieldLocked(titleField)}
                                placeholder={hasValue(initial[titleField.name] ?? null) ? undefined : fallbackTitle}
                                options={[]}
                                onChange={(value) => form.setData(titleField.name, value)}
                                onProblem={reportProblem(titleField.name)}
                            />
                        </div>
                    </Changed>
                </div>
            ) : (
                <h1 className={pageTitleClass}>{title}</h1>
            )}
            {titleField && titleIsText && !titleField.sequence && (
                <CommentMarker path={titleField.name} place="title" />
            )}
            {titleField && titleIsText && !titleField.sequence && canAIText(titleField) && (
                <AIFieldMenu
                    field={titleField}
                    place="title"
                    empty={!hasValue(form.data[titleField.name] ?? null)}
                    onPick={(task) => startTextTask(titleField, task)}
                />
            )}
            {hasChips && <div className="flex shrink-0 items-center gap-1.5">{chips}</div>}
        </>
    );
    // Side by side, the title is a row too, lined up with the cards'
    // columns: the other language's title beside it.
    const headerTitle =
        sideBySide && compareCode && titleField && titleIsText && titleField.localized ? (
            <div className={`${compareGridClass} w-full px-4 sm:px-5`}>
                <div className="flex min-w-0 flex-wrap items-center gap-x-2.5 gap-y-1">{titleRow}</div>
                <CompareCell
                    title
                    field={titleField}
                    value={otherValue(titleField)}
                    side={otherSide(compareCode)}
                    onCopy={canCopy(titleField) ? () => copyFrom(titleField) : undefined}
                />
            </div>
        ) : (
            titleRow
        );
    // The edit pane's parts for a page (ADR 0032, phase 3): the blocks of
    // its field, the one selected (null for the page settings), and what
    // each entry of the outline counts as problems and changes.
    const pageItems = pageField ? asItems(form.data[pageField.name]) : [];
    const savedPageItems =
        pageField && !isNew ? new Map(asItems(initial[pageField.name] ?? null).map((it) => [it._key, it])) : null;
    const layoutIndex = layoutSelected ? pageItems.findIndex((it) => it._key === layoutSelected) : -1;
    const layoutItem = layoutIndex >= 0 ? pageItems[layoutIndex] : undefined;
    // Choosing an entry of the outline shows its fields and puts the cursor
    // on their heading; "Outline" goes back, with the cursor on the entry.
    const drilled = inLayout && layoutDrilled;
    const [inspectorFocus, setInspectorFocus] = useState(0);
    const [outlineFocus, setOutlineFocus] = useState<{ key: string | null; n: number } | null>(null);
    useEffect(() => {
        if (outlineFocus) {
            focusOutline(outlineFocus.key);
        }
    }, [outlineFocus]);
    useEffect(() => {
        if (inspectorFocus === 0) {
            return;
        }
        const heading = window.document.getElementById(inspectorHeadingId);
        heading?.focus({ preventScroll: true });
        const still = window.matchMedia?.('(prefers-reduced-motion: reduce)').matches;
        heading?.scrollIntoView({ block: 'nearest', behavior: still ? 'auto' : 'smooth' });
    }, [inspectorFocus]);
    function pickBlock(key: string | null, moveFocus = false) {
        onLayoutSelect(key, true);
        setPaneRail(false);
        if (moveFocus) {
            setInspectorFocus((n) => n + 1);
        }
    }
    function backToOutline() {
        const key = layoutItem?._key ?? null;
        onLayoutSelect(key, false);
        setOutlineFocus({ key, n: Date.now() });
    }
    // selectForPath selects what a click in the preview is about: its block,
    // or the page settings for any other field.
    function selectForPath(path: string) {
        if (!pageField) {
            return;
        }
        const [top, key] = path.split('.');
        if (top === pageField.name && key && pageItems.some((it) => it._key === key)) {
            pickBlock(key);
        } else if (top !== pageField.name && !(titleIsText && top === collection.titleField)) {
            pickBlock(null);
        }
    }
    const layoutDisabled = readOnly || form.processing || (pageField ? fieldLocked(pageField) : true);
    const problemKeys = [...Object.keys(errors).filter(isFieldError), ...Object.keys(shownProblems)];
    const blockProblems = (item: { _key: string }, i: number) =>
        pageField
            ? itemErrors(errors, pageField.name, i).length +
              Object.keys(shownProblems).filter((k) => k.startsWith(`${pageField.name}.${item._key}.`)).length
            : 0;
    const inHeader = (name: string) => titleIsText && name === collection.titleField;
    const settingsProblems = problemKeys.filter((k) => {
        const top = k.split('.')[0] ?? '';
        return top !== pageField?.name && !inHeader(top);
    }).length;
    const settingsChanged = !isNew && changed.some((f) => f !== pageField && !inHeader(f.name));
    const settingsFields = mainFields.filter((f) => f !== pageField);
    const layoutBlock = layoutItem ? pageField?.blocks?.find((b) => b.name === layoutItem._type) : undefined;
    const layoutScope = layoutItem && ruled ? scope(layoutBlock?.fields ?? [], layoutItem, rules) : null;
    const layoutBlockName = layoutItem
        ? t('items.name', {
              kind: layoutBlock?.label ?? layoutItem._type ?? t('items.kindBlock'),
              number: layoutIndex + 1,
          })
        : '';
    const layoutItemError =
        pageField && layoutItem
            ? (errors[`${pageField.name}.${layoutIndex}`] ??
              errors[`${pageField.name}.${layoutIndex}._type`] ??
              errors[`${pageField.name}.${layoutIndex}._key`])
            : undefined;
    const outline = pageField && (
        <Outline
            field={pageField}
            items={pageItems}
            saved={savedPageItems}
            selected={layoutItem?._key ?? null}
            // Choosing an entry drills into it; removing the selected block
            // selects a neighbour and stays in the outline.
            onSelect={(key, moveFocus = true) => (moveFocus ? pickBlock(key, true) : onLayoutSelect(key, false))}
            onAdded={(key) => {
                pickBlock(key);
                revealPath(`${pageField.name}.${key}`);
            }}
            onChange={(next) => form.setData(pageField.name, next)}
            problems={blockProblems}
            settingsProblems={settingsProblems}
            settingsChanged={settingsChanged}
            error={errors[pageField.name]}
            disabled={layoutDisabled}
            document={document}
            actions={previewBeside && !focus ? <FoldButton folded={false} onFold={setPaneFolded} /> : undefined}
        />
    );
    const blockName = (item: ListItem, i: number) =>
        t('items.name', {
            kind: pageField?.blocks?.find((b) => b.name === item._type)?.label ?? item._type ?? t('items.kindBlock'),
            number: i + 1,
        });
    const previousItem = layoutIndex > 0 ? pageItems[layoutIndex - 1] : undefined;
    const nextItem = layoutIndex >= 0 ? pageItems[layoutIndex + 1] : undefined;
    const inspector = pageField && (
        <Inspector
            title={layoutItem ? layoutBlockName : t('layout.pageSettings')}
            onBack={backToOutline}
            bare={focus}
            fold={previewBeside && !focus ? <FoldButton folded={false} onFold={setPaneFolded} /> : undefined}
            step={
                layoutItem
                    ? {
                          position: layoutIndex + 1,
                          total: pageItems.length,
                          previous: previousItem && {
                              name: blockName(previousItem, layoutIndex - 1),
                              onGo: () => pickBlock(previousItem._key),
                          },
                          next: nextItem && {
                              name: blockName(nextItem, layoutIndex + 1),
                              onGo: () => pickBlock(nextItem._key),
                          },
                      }
                    : undefined
            }
        >
            {layoutItem ? (
                <div
                    key={layoutItem._key}
                    data-field={`${pageField.name}.${layoutItem._key}`}
                    className="@container space-y-4 rounded-xl bg-surface p-4 shadow-card"
                >
                    {layoutItemError && <p className="text-[13px] text-danger">{layoutItemError}</p>}
                    {(layoutBlock?.fields ?? []).length === 0 && !layoutItemError && (
                        <p className="text-[13px] text-subtle">{t('layout.blockNothing')}</p>
                    )}
                    <ItemFields
                        listName={pageField.name}
                        path={pageField.name}
                        schemaPath={pageField.name}
                        item={layoutItem}
                        index={layoutIndex}
                        fields={(layoutBlock?.fields ?? []).filter((sf) => !layoutScope || !isHidden(sf, layoutScope))}
                        rules={layoutScope}
                        label={layoutBlockName}
                        errors={errors}
                        disabled={layoutDisabled}
                        savedItem={savedPageItems ? (savedPageItems.get(layoutItem._key) ?? null) : undefined}
                        problemAt={reportProblem}
                        onChange={(next) =>
                            form.setData((data) => ({
                                ...data,
                                [pageField.name]: asItems(data[pageField.name] ?? null).map((it) =>
                                    it._key === next._key ? next : it,
                                ),
                            }))
                        }
                    />
                </div>
            ) : (
                <>
                    {cards(groupFields(settingsFields))}
                    {reverseCards(mainReverse)}
                    {seoFields.length > 0 && (
                        <SearchEnginesCard
                            collection={collection}
                            fields={seoFields}
                            values={form.data}
                            preview={seo.preview}
                            failed={seo.failed}
                            onVisible={setSEOCardOnScreen}
                            isNew={isNew}
                            shows={shows}
                            render={render}
                            onOpen={readOnly ? undefined : openField}
                            side={false}
                            onChange={(name, value) => form.setData(name, value)}
                            editable={seoEditable}
                            onReveal={reveal}
                            ai={seoAI}
                        />
                    )}
                    {cards(sideGroups)}
                    {reverseCards(sideReverse)}
                </>
            )}
        </Inspector>
    );

    const railView = (placement?: RailPlacement) =>
        record ? (
            <DetailsRail
                placement={placement}
                collection={collection}
                record={record}
                history={history}
                view={rail.view}
                onView={rail.setView}
                onClose={() => (inPreview ? setPaneRail(false) : rail.setOpen(false))}
                viewing={viewing}
                deleted={deleted}
                saved={saved}
                base={base}
                stale={stale}
                seesPublished={seesPublished}
                onCompareLive={canCompareLive ? () => startVersionCompare('live') : undefined}
                schedules={schedules}
                onSchedule={canPublish ? () => setScheduling(true) : undefined}
                usedBy={document.usedBy}
                seo={
                    seoPreviewed && viewing === 0 && !deleted
                        ? {
                              count: seo.preview?.checks?.length ?? null,
                              failed: seo.failed,
                              onOpen: goToSEOChecks,
                          }
                        : undefined
                }
                submissions={document.submissions}
                owner={document.owner}
                review={
                    review ? (
                        <ReviewPanel
                            review={review}
                            url={`${pannier.path}/collections/${collection.name}/${record.id}`}
                            dirty={dirty}
                            onRequestChanges={() => setAskingChanges(true)}
                        />
                    ) : undefined
                }
                releases={
                    document.releases ? (
                        <ReleasesPanel
                            releases={document.releases}
                            collection={collection.name}
                            id={record.id}
                            version={saved}
                            dirty={dirty}
                        />
                    ) : undefined
                }
                onOwner={(id) =>
                    router.patch(
                        paths.document(collection.name, record.id),
                        { _owner: id === '' ? null : id },
                        { preserveScroll: true, preserveState: true },
                    )
                }
                people={people}
                fields={
                    sideInRail ? (
                        <>
                            {visibleGroups(sideGroups).map((group) => (
                                <RailSection key={group.title} title={group.title}>
                                    <div className="space-y-4">{group.fields.map((f) => renderField(f))}</div>
                                </RailSection>
                            ))}
                            {sideReverse.map(({ meta, value }) => (
                                <ReverseRailSection key={meta.name} meta={meta} value={value} />
                            ))}
                        </>
                    ) : undefined
                }
                href={(n) =>
                    n === saved && !deleted
                        ? paths.document(collection.name, record.id)
                        : paths.version(collection.name, record.id, n)
                }
                fieldLabel={fieldLabel}
                comments={
                    commentsOn
                        ? {
                              open: openThreads,
                              view: (
                                  <CommentsView
                                      api={commentsApi}
                                      threads={comments.threads}
                                      state={comments.state}
                                      onPut={comments.put}
                                      onDrop={comments.drop}
                                      onRetry={() => void comments.reload()}
                                      me={auth.user?.id ?? ''}
                                      canComment={commentsOn}
                                      canModerate={can.update.allowed}
                                      fields={collection.fields
                                          .filter((f) => !hidden.has(f.name))
                                          .map((f) => ({
                                              path: f.name,
                                              label: f.label,
                                          }))}
                                      label={commentLabel}
                                      exists={(path) => path in labels}
                                      onGo={revealPath}
                                      draftOn={draftOn}
                                      focus={threadFocus}
                                  />
                              ),
                          }
                        : undefined
                }
            />
        ) : null;
    const detailsRail = railView();

    // Focus: entering remembers where the cursor was, and leaving (Escape,
    // F or the button) puts it back there, or on the Focus button.
    const focusReturn = useFocusReturn();
    const focusButton = () => window.document.querySelector<HTMLElement>('[data-preview-focus]');
    function setFocus(on: boolean) {
        if (on === focus) {
            return;
        }
        if (on) {
            focusReturn.remember();
            onPreviewUi({ focus: true, drawer: null });
            announce(t('preview.focusAnnounce'));
            return;
        }
        onPreviewUi({ focus: false, drawer: null });
        focusReturn.restore(focusButton);
    }
    usePlainKey('f', () => setFocus(!focus), previewBeside && !!record);
    // The drawer closes back to the preview, where the cursor goes to the
    // part of the page that was clicked (the frame keeps it focused).
    function closeDrawer() {
        onPreviewUi({ drawer: null });
        requestAnimationFrame(() => {
            const frame = window.document.querySelector<HTMLIFrameElement>('[data-preview-column] iframe');
            (frame ?? focusButton())?.focus({ preventScroll: true });
        });
    }
    // Escape closes the drawer, then leaves Focus, unless a dialog, a menu
    // or a list took the key.
    const escapeRef = useRef<() => void>(() => undefined);
    escapeRef.current = () => (drawerPath !== null ? closeDrawer() : setFocus(false));
    useEffect(() => {
        if (!focus) {
            return;
        }
        const onKey = (e: KeyboardEvent) => {
            if (e.key !== 'Escape' || e.defaultPrevented) {
                return;
            }
            const el = e.target instanceof Element ? e.target : null;
            if (
                el?.closest('[role="dialog"], [role="menu"], [role="listbox"], dialog') ||
                window.document.querySelector('dialog[open], [role="dialog"], [role="menu"]')
            ) {
                return;
            }
            e.preventDefault();
            escapeRef.current();
        };
        window.addEventListener('keydown', onKey);
        return () => window.removeEventListener('keydown', onKey);
    }, [focus]);
    // What the drawer says it holds: the block (or the record) and the
    // field that was clicked.
    const drawerTitle = (path: string): { context: string; title: string } => {
        const [top = '', key, sub] = path.split('.');
        if (pageField && top === pageField.name) {
            const item = pageItems.find((it) => it._key === key);
            const block = item ? pageField.blocks?.find((b) => b.name === item._type) : undefined;
            const label = block?.fields?.find((f) => f.name === sub)?.label;
            return { context: layoutBlockName, title: label ?? layoutBlockName };
        }
        return {
            context: pageField ? t('layout.pageSettings') : collection.singular,
            title: top ? fieldLabel(top) : collection.singular,
        };
    };

    // The edit pane's width and fold, per collection.
    const paneWidth = prefs.pane[collection.name] ?? (pageField ? paneDefault.blocks : paneDefault.form);
    const paneFolded = (prefs.folded[collection.name] ?? false) && previewBeside && !focus;
    function setPaneFolded(folded: boolean) {
        changePrefs((p) => {
            p.folded[collection.name] = folded;
        });
    }
    const [previewScale, setPreviewScale] = useState<number | null>(null);

    const previewColumn = previewShown && record && document.preview && (previewBeside || overSeen) && (
        <PreviewColumn
            collection={collection.name}
            recordId={record.id}
            locale={new URLSearchParams(window.location.search).get('locale') ?? ''}
            values={form.data}
            dirty={dirty}
            config={document.preview}
            fieldLabel={fieldLabel}
            over={previewOver}
            hidden={previewOver && previewHidden}
            onShowForm={showForm}
            onClose={() => {
                setPreviewOpen(false);
                setFocusPreviewButton((n) => n + 1);
            }}
            focus={focus}
            onFocusToggle={() => setFocus(!focus)}
            focusTitle={
                <>
                    <span className="min-w-0 truncate text-[13px] font-semibold">{title}</span>
                    {hasChips && <span className="flex shrink-0 items-center gap-1.5">{chips}</span>}
                </>
            }
            onScale={setPreviewScale}
            onEscape={() => {
                if (focus && !window.document.querySelector('dialog[open], [role="dialog"], [role="menu"]')) {
                    escapeRef.current();
                }
            }}
            selected={layoutItem && pageField ? `${pageField.name}.${layoutItem._key}` : ''}
            labels={labels}
            highlight={focusedPath}
            onFocusField={(path) => {
                // Over the form, a click on a field shows the form with it.
                if (previewOver) {
                    setPreviewHidden(true);
                }
                // The title is in the header, which Focus folds away.
                if (focus && titleIsText && path === collection.titleField) {
                    setFocus(false);
                    revealPath(path);
                    return;
                }
                // For a page, a click on a block selects it, and on another
                // field shows the page settings.
                if (inLayout) {
                    selectForPath(path);
                }
                // In Focus, the fields open in the drawer.
                if (focus) {
                    onPreviewUi({ drawer: path });
                }
                revealPath(path);
            }}
            stageBadge={review ? <StageBadge review={review} /> : undefined}
            seo={seoPreviewed ? { view: previewView, onView: setPreviewView, ...seo } : undefined}
        />
    );

    // The edit pane: a page's outline or one entry's fields, or the form.
    // Details is a column of its own beside the preview (EditorSplit).
    const paneBody = (form: ReactNode) => (inLayout ? (drilled ? inspector : outline) : form);
    const strip = (
        <FoldedStrip
            onUnfold={() => setPaneFolded(false)}
            entries={
                inLayout
                    ? {
                          settings: {
                              current: drilled && !layoutItem,
                              onPick: () => {
                                  setPaneFolded(false);
                                  pickBlock(null, true);
                              },
                          },
                          blocks: pageItems.map((item, i) => ({
                              key: item._key,
                              name: blockName(item, i),
                              current: drilled && layoutItem?._key === item._key,
                              onPick: () => {
                                  setPaneFolded(false);
                                  pickBlock(item._key, true);
                              },
                          })),
                      }
                    : undefined
            }
        />
    );
    const drawer = focus && drawerPath !== null ? { ...drawerTitle(drawerPath), onClose: closeDrawer } : null;

    // The form's fields: the editor's main column, or the edit pane in
    // Preview for a record without a page layout.
    const formFields = (
        <div className="min-w-0 flex-1 space-y-4">
            {dirty && !readOnly && <AlsoEditing people={people} />}
            {tabs.length > 0 ? (
                <>
                    <ErrorList items={errorItems} onGo={(key) => reveal(key.split('.')[0] ?? key)} />
                    <EditorTabs
                        tabs={tabs}
                        open={openTab}
                        onOpen={setOpenTab}
                        errors={tabErrors}
                        changed={(tab) => !isNew && tabFields(tab).some((f) => changed.includes(f))}
                        panel={(tab) =>
                            tab.seo ? (
                                <SearchEnginesCard
                                    collection={collection}
                                    fields={tab.seo}
                                    values={form.data}
                                    preview={seo.preview}
                                    failed={seo.failed}
                                    onVisible={setSEOCardOnScreen}
                                    isNew={isNew}
                                    shows={shows}
                                    render={render}
                                    onOpen={readOnly ? undefined : openField}
                                    side={sideBySide}
                                    onChange={(name, value) => form.setData(name, value)}
                                    editable={seoEditable}
                                    onReveal={reveal}
                                    ai={seoAI}
                                />
                            ) : (
                                <>
                                    {cards(tab.groups)}
                                    {reverseCards(reverseIn(tab))}
                                    {sideInFirstTab && tab.id === tabs[0]?.id && (
                                        <>
                                            {cards(sideGroups)}
                                            {reverseCards(sideReverse)}
                                        </>
                                    )}
                                </>
                            )
                        }
                    />
                </>
            ) : (
                <>
                    {cards(mainGroups)}
                    {reverseCards(mainReverse)}
                </>
            )}
            {tabs.length === 0 && seoFields.length > 0 && (
                <SearchEnginesCard
                    collection={collection}
                    fields={seoFields}
                    values={form.data}
                    preview={seo.preview}
                    failed={seo.failed}
                    onVisible={setSEOCardOnScreen}
                    isNew={isNew}
                    shows={shows}
                    render={render}
                    onOpen={readOnly ? undefined : openField}
                    side={sideBySide}
                    onChange={(name, value) => form.setData(name, value)}
                    editable={seoEditable}
                    onReveal={reveal}
                    ai={seoAI}
                />
            )}
            {!sideInRail && !sideInFirstTab && (
                <>
                    {cards(sideGroups)}
                    {reverseCards(sideReverse)}
                </>
            )}
        </div>
    );

    return (
        <TreeFieldContext.Provider value={treeField}>
            <RevealContext.Provider value={revealTarget}>
                <CommentsContext.Provider value={commentsHere}>
                    <>
                        <div ref={editorBox} className="relative flex min-h-0 flex-1">
                            <Head
                                title={t('document.pageTitle', {
                                    title,
                                    collection: collection.label,
                                    site: pannier.name,
                                })}
                            />
                            <form
                                onSubmit={save}
                                noValidate
                                // Under the preview, the form is out of reach until it shows again.
                                inert={previewCovers || undefined}
                                className="flex min-h-0 min-w-0 flex-1 flex-col"
                            >
                                <Page
                                    // One form's width (narrow); with the details rail beside it,
                                    // the default width, which leaves the form about as wide. In
                                    // Preview, the whole editor area, the panes scrolling inside it.
                                    width={
                                        previewBeside
                                            ? 'full'
                                            : inPreview || sideBySide
                                              ? 'wide'
                                              : railBeside
                                                ? 'default'
                                                : 'narrow'
                                    }
                                    fill={previewBeside}
                                    tight={focus}
                                    footer={saveBar}
                                    header={
                                        // Focus folds the header into the preview's toolbar.
                                        focus ? undefined : sideBySide && compareCode ? (
                                            <>
                                                <div className="mb-1 flex min-w-0 items-center">{headerBack}</div>
                                                <CompareHeads
                                                    editing={locales.label(viewLocale)}
                                                    editingCode={viewLocale}
                                                    other={locales.label(compareCode)}
                                                    otherCode={compareCode}
                                                    choices={locales.locales
                                                        .filter((l) => l.code !== viewLocale && l.code !== compareCode)
                                                        .map((l) => ({ code: l.code, label: l.label }))}
                                                    onPick={startCompare}
                                                    onStop={() => setCompare(null)}
                                                />
                                                <PageHeader description={headerDescription} title={headerTitle} />
                                            </>
                                        ) : (
                                            <PageHeader
                                                // The title's fallback and compare, under the title row.
                                                description={headerDescription}
                                                back={headerBack}
                                                title={headerTitle}
                                            />
                                        )
                                    }
                                >
                                    {deleted ? (
                                        <Banner tone="danger" icon={Trash2}>
                                            <p>
                                                {t(
                                                    current
                                                        ? viewing === document.latest
                                                            ? 'document.deletedBy'
                                                            : 'document.deletedByOlder'
                                                        : viewing === document.latest
                                                          ? 'document.deletedLast'
                                                          : 'document.deletedOlder',
                                                    {
                                                        singular: collection.singular.toLowerCase(),
                                                        actor: current?.actor ?? '',
                                                        ago: current ? timeAgo(current.createdAt) : '',
                                                        version: viewing,
                                                    },
                                                )}
                                            </p>
                                            {/* A version that keeps changes only (ADR 0050)
                                                cannot bring the record back. */}
                                            {viewed?.changesOnly && <p>{t('history.changesOnly')}</p>}
                                            {!viewOnly && can.create.allowed && !viewed?.changesOnly && (
                                                <Button
                                                    size="sm"
                                                    tone="secondary"
                                                    onClick={() => setConfirm('restore')}
                                                >
                                                    <RotateCcw className="size-3.5" aria-hidden />{' '}
                                                    {t('document.restoreThisVersion')}
                                                </Button>
                                            )}
                                        </Banner>
                                    ) : viewing > 0 ? (
                                        <Banner tone="accent" icon={History}>
                                            <p>
                                                <Trans
                                                    k={viewed ? `document.viewingBy.${viewed.op}` : 'document.viewing'}
                                                    params={{
                                                        version: viewing,
                                                        actor: viewed?.actor ?? '',
                                                        ago: viewed ? timeAgo(viewed.createdAt) : '',
                                                    }}
                                                    values={{
                                                        b: (text) => (
                                                            <span className="font-semibold tabular-nums">{text}</span>
                                                        ),
                                                    }}
                                                />
                                            </p>
                                            <div className="flex gap-2">
                                                <Link
                                                    href={paths.document(collection.name, record?.id ?? '')}
                                                    className="inline-flex h-7 items-center rounded-md px-2.5 text-[13px] font-medium text-accent-text hover:bg-accent-soft"
                                                >
                                                    {t('document.backToCurrent')}
                                                </Link>
                                                {record &&
                                                    mayCompareVersions &&
                                                    viewing !== saved &&
                                                    viewed &&
                                                    // A publish has the values of the save under it.
                                                    isSave(viewed) && (
                                                        <Link
                                                            href={withCompare(
                                                                paths.document(collection.name, record.id),
                                                                viewing,
                                                            )}
                                                            className="inline-flex h-7 items-center gap-1.5 rounded-md px-2.5 text-[13px] font-medium text-accent-text hover:bg-accent-soft"
                                                        >
                                                            <Columns2 className="size-3.5" aria-hidden />
                                                            {t('compare.withDraft')}
                                                        </Link>
                                                    )}
                                                {canPublish &&
                                                    viewed &&
                                                    isSave(viewed) &&
                                                    viewing !== info._published_version && (
                                                        <Button
                                                            size="sm"
                                                            tone="secondary"
                                                            onClick={() => setConfirm('publishVersion')}
                                                        >
                                                            {t('document.publishVersion', { version: viewing })}
                                                        </Button>
                                                    )}
                                                {!viewOnly && can.update.allowed && viewing !== document.latest && (
                                                    <Button
                                                        size="sm"
                                                        tone="secondary"
                                                        onClick={() => setConfirm('restore')}
                                                    >
                                                        <RotateCcw className="size-3.5" aria-hidden />{' '}
                                                        {t('document.restore')}
                                                    </Button>
                                                )}
                                            </div>
                                        </Banner>
                                    ) : isNew && document.restorable ? (
                                        <Banner tone="neutral" icon={History}>
                                            <p>
                                                {t('document.restorableBanner', {
                                                    label: collection.label,
                                                    lower: collection.label.toLowerCase(),
                                                })}
                                            </p>
                                            <Link
                                                href={paths.version(
                                                    collection.name,
                                                    document.restorable.id,
                                                    document.restorable.number,
                                                )}
                                                className="inline-flex h-7 shrink-0 items-center rounded-md px-2.5 text-[13px] font-medium text-accent-text hover:bg-accent-soft"
                                            >
                                                {t('document.openVersion', { version: document.restorable.number })}
                                            </Link>
                                        </Banner>
                                    ) : seesPublished ? (
                                        <Banner tone="neutral" icon={EyeOff}>
                                            <p>{t('document.seesPublished')}</p>
                                        </Banner>
                                    ) : (
                                        !isNew &&
                                        !can.update.allowed && (
                                            <Banner tone="neutral" icon={LockKeyhole}>
                                                <p>{t('document.readOnlyReason', { reason: can.update.reason })}</p>
                                            </Banner>
                                        )
                                    )}
                                    {loc &&
                                        viewing === 0 &&
                                        !deleted &&
                                        !seesPublished &&
                                        can.update.allowed &&
                                        lockedReason && (
                                            <Banner tone="neutral" icon={LockKeyhole}>
                                                <p>
                                                    {readOnly
                                                        ? t('document.readOnlyReason', { reason: lockedReason })
                                                        : canLocalized
                                                          ? t('locale.sharedReadOnly', { reason: lockedReason })
                                                          : t('locale.localizedReadOnly', { reason: lockedReason })}
                                                </p>
                                            </Banner>
                                        )}
                                    {fillPrompt && (
                                        <Banner tone="neutral" icon={ClipboardPaste}>
                                            <p>
                                                {t('locale.fillEmptyPrompt', {
                                                    locale: locales.label(locales.defaultCode),
                                                })}
                                            </p>
                                            <div className="flex flex-wrap items-center gap-2">
                                                {fillCodes.length > 1 && (
                                                    <Button
                                                        size="sm"
                                                        tone="ghost"
                                                        onClick={() => setFilling(locales.defaultCode)}
                                                    >
                                                        {t('locale.fillOther')}
                                                    </Button>
                                                )}
                                                <Button
                                                    size="sm"
                                                    tone="secondary"
                                                    onClick={() => fillFrom(locales.defaultCode)}
                                                >
                                                    {t('locale.fillFromLocale', {
                                                        locale: locales.label(locales.defaultCode),
                                                    })}
                                                </Button>
                                                {canTranslate && (
                                                    <AIButton
                                                        label={t('ai.translate.action', {
                                                            locale: locales.label(locales.defaultCode),
                                                        })}
                                                        busyLabel={t('ai.translate.busy', {
                                                            locale: locales.label(locales.defaultCode),
                                                        })}
                                                        busy={translating}
                                                        disabled={form.processing}
                                                        onClick={startTranslate}
                                                    />
                                                )}
                                            </div>
                                        </Banner>
                                    )}
                                    {translating && !fillPrompt && (
                                        <Banner tone="neutral" icon={Sparkles}>
                                            <p role="status">
                                                {t('ai.translate.busy', {
                                                    locale: locales.label(locales.defaultCode),
                                                })}
                                            </p>
                                        </Banner>
                                    )}
                                    {loc && !inDefault && viewing === 0 && !deleted && outdated.length > 0 && (
                                        <Banner tone="neutral" icon={TriangleAlert}>
                                            <p>
                                                {t('locale.outdatedBanner', {
                                                    locale: locales.label(locales.defaultCode),
                                                    current: locales.label(viewLocale),
                                                    fields: formatList(outdated.map(fieldLabel)),
                                                })}
                                            </p>
                                            {compare !== locales.defaultCode && (
                                                <Button
                                                    size="sm"
                                                    tone="secondary"
                                                    onClick={() => startCompare(locales.defaultCode)}
                                                >
                                                    {t('locale.compareWithLocale', {
                                                        locale: locales.label(locales.defaultCode),
                                                    })}
                                                </Button>
                                            )}
                                        </Banner>
                                    )}
                                    {viewing === 0 && !deleted && (document.redirectChain?.length ?? 0) > 0 && (
                                        <Banner tone="neutral" icon={TriangleAlert}>
                                            <p>
                                                {t('redirects.chain', {
                                                    to: display(form.data.to ?? null),
                                                    chain: (document.redirectChain ?? []).join(' → '),
                                                })}
                                            </p>
                                        </Banner>
                                    )}
                                    {viewing === 0 && !deleted && (
                                        <ScheduleBanner
                                            schedules={schedules}
                                            base={saved}
                                            onChange={canPublish ? () => setScheduling(true) : undefined}
                                        />
                                    )}

                                    <RuleRoot.Provider value={ruled ? rules : null}>
                                        {previewBeside ? (
                                            <EditorSplit
                                                width={paneWidth}
                                                folded={paneFolded}
                                                onWidth={(w) =>
                                                    changePrefs((p) => {
                                                        p.pane[collection.name] = w;
                                                    })
                                                }
                                                onFolded={setPaneFolded}
                                                percent={previewScale}
                                                focus={focus}
                                                drawer={drawer}
                                                pane={paneBody(formFields)}
                                                strip={strip}
                                                preview={previewColumn}
                                                rail={paneRail && record ? railView : null}
                                            />
                                        ) : inPreview ? (
                                            <>
                                                {paneBody(formFields)}
                                                {paneRail && detailsRail}
                                            </>
                                        ) : (
                                            <div className="xl:flex xl:items-start xl:gap-6">
                                                {formFields}
                                                {rail.open && detailsRail}
                                            </div>
                                        )}
                                    </RuleRoot.Provider>
                                </Page>
                            </form>
                            {previewOver && previewColumn}

                            <ConfirmDialog
                                open={confirmTranslate !== null}
                                onClose={() => setConfirmTranslate(null)}
                                onConfirm={() => void runTranslate()}
                                title={t('ai.translate.replaceTitle', { locale: locales.label(viewLocale) })}
                                confirm={t('ai.translate.replaceConfirm')}
                                tone="primary"
                            >
                                <p>
                                    {t('ai.translate.replaceBody', {
                                        fields: formatList(confirmTranslate ?? []),
                                        locale: locales.label(locales.defaultCode),
                                    })}
                                </p>
                            </ConfirmDialog>

                            <AITextDialog
                                request={textRequest}
                                onClose={() => setTextRequest(null)}
                                onAccept={acceptText}
                                maxInstruction={document.ai?.instruction ?? 200}
                            />

                            {filling !== null && canFill && (
                                <FillDialog
                                    current={locales.label(viewLocale)}
                                    sources={fillSources}
                                    initial={filling}
                                    plan={(code) => fillPlan(code, 'all')}
                                    fieldLabel={(name) => collection.fields.find((f) => f.name === name)?.label ?? name}
                                    onFill={applyFill}
                                    onClose={() => setFilling(null)}
                                />
                            )}

                            <ConfirmDialog
                                open={leaving !== null}
                                onClose={() => setLeaving(null)}
                                onConfirm={() => {
                                    const url = leaving;
                                    setLeaving(null);
                                    if (url) {
                                        leaveAnyway.current = true;
                                        router.visit(url, { onFinish: () => (leaveAnyway.current = false) });
                                    }
                                }}
                                title={t('document.leaveTitle')}
                                confirm={t('document.leaveConfirm')}
                            >
                                {t('document.leaveBody', { singular: collection.singular.toLowerCase() })}
                            </ConfirmDialog>
                            <ActionDialog
                                action={asking}
                                text={asking?.confirmText ?? ''}
                                onClose={() => setAsking(null)}
                                onRun={(input) => (asking ? runAction(asking, input) : Promise.resolve(null))}
                            />
                            <ConfirmDialog
                                open={confirm === 'delete'}
                                onClose={() => setConfirm(null)}
                                onConfirm={destroy}
                                title={
                                    collection.single
                                        ? t('document.deleteTitleSingle', { label: collection.label.toLowerCase() })
                                        : t('document.deleteTitle', { title })
                                }
                                confirm={
                                    withSubmissions
                                        ? t('forms.deleteWithSubmissions', { count: formSubmissions })
                                        : t('common.delete')
                                }
                            >
                                {formSubmissions > 0
                                    ? withSubmissions
                                        ? t('forms.deleteBodyWith', { count: formSubmissions })
                                        : t('forms.deleteBodyRefused', { count: formSubmissions })
                                    : collection.single
                                      ? t('document.deleteBodySingle', { label: collection.label.toLowerCase() })
                                      : t('document.deleteBody')}
                            </ConfirmDialog>
                            <ConfirmDialog
                                open={confirm === 'restore'}
                                onClose={() => setConfirm(null)}
                                onConfirm={restore}
                                title={t('document.restoreTitle', { version: viewing })}
                                confirm={t('document.restore')}
                                tone="primary"
                            >
                                <p>
                                    {t(
                                        deleted
                                            ? collection.drafts && !canPublish
                                                ? 'document.restoreBodyDeletedDraft'
                                                : 'document.restoreBodyDeleted'
                                            : collection.drafts && !canPublish
                                              ? 'document.restoreBodyDraft'
                                              : 'document.restoreBody',
                                        { singular: collection.singular.toLowerCase(), version: viewing },
                                    )}
                                </p>
                                {canPublish && (
                                    <label className="mt-3 flex items-center gap-2 text-fg">
                                        <input
                                            type="checkbox"
                                            checked={restoreAndPublish}
                                            onChange={(e) => setRestoreAndPublish(e.target.checked)}
                                            className="size-4 accent-[var(--accent)]"
                                        />
                                        {t('document.restoreAndPublish', { version: viewing })}
                                    </label>
                                )}
                            </ConfirmDialog>
                            <ConfirmDialog
                                open={confirm === 'unpublish'}
                                onClose={() => setConfirm(null)}
                                onConfirm={unpublish}
                                title={t('document.unpublishTitle', { title })}
                                confirm={t('document.unpublish')}
                            >
                                {t('document.unpublishBody')}
                                {(treePlace?.publishedBelow ?? 0) > 0 && (
                                    <p className="mt-2 font-medium text-fg">
                                        {t('tree.unpublishBelow', { count: treePlace?.publishedBelow ?? 0 })}
                                    </p>
                                )}
                            </ConfirmDialog>
                            <ConfirmDialog
                                open={confirm === 'offSite'}
                                onClose={() => setConfirm(null)}
                                onConfirm={() => {
                                    offSiteSeen.current = true;
                                    setConfirm(null);
                                    publish();
                                }}
                                title={t('tree.offSiteTitle', { title })}
                                confirm={t('tree.publishAnyway')}
                                tone="primary"
                            >
                                {t('tree.offSiteBody', {
                                    count: draftAbove.length,
                                    pages: formatList(draftAbove.map((a) => display(a.title) || t('common.untitled'))),
                                })}
                            </ConfirmDialog>
                            <ConfirmDialog
                                open={confirm === 'publishVersion'}
                                onClose={() => setConfirm(null)}
                                onConfirm={publishVersion}
                                title={t('document.publishVersionTitle', { version: viewing })}
                                confirm={t('document.publishVersion', { version: viewing })}
                                tone="primary"
                            >
                                {t('document.publishVersionBody', {
                                    singular: collection.singular.toLowerCase(),
                                    version: viewing,
                                    saved,
                                })}
                            </ConfirmDialog>
                            {record && moves && (
                                <MoveDialog
                                    open
                                    moves={moves}
                                    below={treePlace?.publishedBelow ?? 0}
                                    localeLabel={loc ? locales.label : undefined}
                                    busy={publishBusy || form.processing}
                                    onClose={() => setMoves(null)}
                                    onPublish={continuePublish}
                                />
                            )}
                            {record && linksDialog && (
                                <LinksDialog
                                    open
                                    mode={linksDialog}
                                    title={title}
                                    singular={collection.singular}
                                    links={links}
                                    busy={publishBusy}
                                    onClose={() => setLinksDialog(null)}
                                    onPublish={sendPublish}
                                />
                            )}
                            {record && review && (
                                <RequestChangesDialog
                                    open={askingChanges}
                                    onClose={() => setAskingChanges(false)}
                                    url={`${pannier.path}/collections/${collection.name}/${record.id}`}
                                    version={review.version}
                                />
                            )}
                            {gate && canPublish && (
                                <BypassDialog
                                    open={bypassOpen}
                                    onClose={() => setBypassOpen(false)}
                                    onPublish={(reason) => publish(reason)}
                                    workflow={gate.workflow}
                                    busy={publishBusy || form.processing}
                                />
                            )}
                            {record && canPublish && (
                                <ScheduleDialog
                                    open={scheduling}
                                    onClose={() => setScheduling(false)}
                                    collection={collection}
                                    url={paths.action(collection.name, record.id, 'schedule')}
                                    base={saved}
                                    dirty={dirty}
                                    schedules={schedules}
                                />
                            )}
                            <ConfirmDialog
                                open={confirm === 'latest'}
                                onClose={() => setConfirm(null)}
                                onConfirm={() => {
                                    setConfirm(null);
                                    onLoadLatest();
                                }}
                                title={t('document.loadTitle', { version: newest?.number ?? '' })}
                                confirm={t('document.loadConfirm')}
                            >
                                {t('document.loadBody', {
                                    count: changed.length,
                                    fields: formatList(changed.map((f) => f.label)),
                                    version: newest?.number ?? '',
                                    actor: newest?.actor ?? t('document.someone'),
                                })}
                            </ConfirmDialog>
                            <ConfirmDialog
                                open={askSaveFirst !== null}
                                onClose={() => setAskSaveFirst(null)}
                                onConfirm={saveAndCompare}
                                title={t('compare.saveFirstTitle')}
                                confirm={t('compare.saveAndCompare')}
                                tone="primary"
                                busy={form.processing}
                            >
                                {t('compare.saveFirstBody')}
                            </ConfirmDialog>
                        </div>
                    </>
                </CommentsContext.Provider>
            </RevealContext.Provider>
        </TreeFieldContext.Provider>
    );
}

// Where focus is in the editor: the focused element's id, and the field it
// is in, for elements without an id such as the rich text editor.
type FocusPlace = { id: string; field: string | null } | null;

function focusedPlace(): FocusPlace {
    const active = window.document.activeElement;
    if (!(active instanceof HTMLElement) || active === window.document.body) {
        return null;
    }
    return { id: active.id, field: active.closest('[data-field]')?.getAttribute('data-field') ?? null };
}

function restoreFocus(place: FocusPlace) {
    if (!place) {
        return;
    }
    const byId = place.id ? window.document.getElementById(place.id) : null;
    const box = place.field ? window.document.querySelector(`[data-field="${CSS.escape(place.field)}"]`) : null;
    const target =
        byId ??
        box?.querySelector<HTMLElement>('input:not([type=hidden]), textarea, select, [contenteditable="true"], button');
    target?.focus({ preventScroll: true });
}

function Banner({
    tone,
    icon: Icon,
    children,
}: {
    tone: 'accent' | 'danger' | 'neutral';
    icon: typeof TriangleAlert;
    children: React.ReactNode;
}) {
    const tones = {
        accent: 'bg-accent-soft text-accent-text',
        danger: 'bg-danger-soft text-danger',
        neutral: 'bg-surface text-muted shadow-card',
    };
    return (
        <div
            className={`mb-4 flex flex-wrap items-center gap-x-3 gap-y-2 rounded-xl px-4 py-2.5 text-[13px] ${tones[tone]}`}
        >
            <Icon className="size-4 shrink-0" aria-hidden />
            <div className="flex min-w-0 flex-1 flex-wrap items-center justify-between gap-2">{children}</div>
        </div>
    );
}

// PrefillMark follows the label of a field a new record's address filled
// in (the lane and days chosen on a timeline, the record "New … with this"
// came from), drawn as AI's mark is, until the person changes the field.
function PrefillMark() {
    return (
        <span className="ms-1 inline-flex items-center gap-0.5 self-center rounded bg-accent-soft px-1 py-0.5 text-[11px] leading-none font-medium text-accent-text">
            <CornerDownRight className="size-3" aria-hidden />
            {t('editor.prefilled')}
        </span>
    );
}

import { Head, router, usePage } from '@inertiajs/react';
import {
    ArrowRight,
    ArrowUpDown,
    ChevronDown,
    ChevronRight,
    ChevronUp,
    Equal,
    GitCompareArrows,
    List,
    Minus,
    Pencil,
    Plus,
    RotateCcw,
    Undo2,
    X,
    type LucideIcon,
} from 'lucide-react';
import { useEffect, useMemo, useRef, useState, type ReactNode } from 'react';

import {
    changeGroup,
    changesOf,
    diffRecord,
    itemLabel,
    itemName,
    restoreValue,
    type Change,
    type FieldDiff,
    type ItemDiff,
} from '@/lib/compareDiff';
import { keepDecorative } from '@/lib/decorative';
import { draftInfo, latestSave } from '@/lib/drafts';
import { muteSaved } from '@/lib/flash';
import { display, timeAgo } from '@/lib/format';
import { formatList, t, type MessageKey } from '@/lib/i18n';
import { usePlainKey } from '@/lib/keys';
import { useContentLocales } from '@/lib/locales';
import { announce } from '@/lib/notifications';
import { usePaths } from '@/lib/paths';
import { startValues, useVersionValues, versionRows, versionValuesURL, type VersionRow } from '@/lib/versions';
import type { CollectionMeta, DocumentProps, HistoryEntry, SharedProps, Value } from '@/types';

import { compareFits, compareGridClass } from './Compare';
import { DiffValue, Hatch, oneLine, type Lookup } from './DiffValue';
import { hasValue } from './FieldCards';
import { useEditorRoom } from './PreviewColumn';
import { useToast } from './Toasts';
import { Trans } from './Trans';
import { Badge, Button, CollectionIcon, ConfirmDialog, IconButton, Menu, Page, Popover, pageTitleClass } from './ui';

// Comparing two versions of a record (ADR 0024, note of 2026-12-15): a
// read-only mode that takes the editor's place. The older version is on
// the start side, the newer (usually the draft) on the end side; every
// change is marked where it is, and unchanged fields fold in place. A bar
// steps through the changes (J and K), lists them, restores all of the
// older version and exits (Escape). Restoring saves the draft at once,
// through the editor's own save (permission, validation, the write and a
// new version in one transaction), with Undo in its toast.

// What is compared: an older version, and the draft or a newer version.
export interface CompareSpec {
    from: number;
    to: 'draft' | number;
}

// normalized keeps the older side first.
export function normalized(spec: CompareSpec): CompareSpec {
    return spec.to !== 'draft' && spec.to < spec.from ? { from: spec.to, to: spec.from } : spec;
}

const statusIcon: Record<Change['kind'], LucideIcon> = {
    changed: Pencil,
    added: Plus,
    removed: Minus,
    moved: ArrowUpDown,
};

// A save that can be compared: not a delete, and with values.
const comparable = (row: VersionRow) =>
    (row.entry.op === 'create' || row.entry.op === 'update') && !row.entry.changesOnly;

export function VersionCompare({
    collection,
    document,
    spec,
    onPick,
    onExit,
}: {
    collection: CollectionMeta;
    document: DocumentProps;
    spec: CompareSpec;
    onPick: (spec: CompareSpec) => void;
    onExit: () => void;
}) {
    const { pannier } = usePage<SharedProps>().props;
    const paths = usePaths();
    const toast = useToast();
    const locales = useContentLocales();
    const record = document.record!;
    const loc = document.locale;
    const viewLocale = loc?.current ?? locales.defaultCode;
    const code = loc ? viewLocale : '';
    const dir = locales.locales.find((l) => l.code === viewLocale)?.dir ?? 'ltr';
    const info = draftInfo(record);
    const live = collection.drafts ? (info._published_version ?? null) : null;
    const rows = versionRows(document.history);
    const saved = latestSave(document.history, record);
    const savedRef = useRef(saved);
    savedRef.current = saved;

    // The values of each side: a version's from the server, as History
    // reads it; the draft's as the editor starts from them.
    const url = (n: number) => versionValuesURL(paths.root, collection.name, record.id, n, loc?.current ?? '');
    const fromLoad = useVersionValues(url(spec.from));
    const toLoad = useVersionValues(spec.to === 'draft' ? null : url(spec.to));
    const draftValues = useMemo(() => startValues(collection.fields, record, loc), [collection.fields, record, loc]);
    const fromData = fromLoad.state === 'ready' ? fromLoad.data : null;
    const toData = spec.to === 'draft' ? null : toLoad.state === 'ready' ? toLoad.data : null;
    const ready = fromData !== null && (spec.to === 'draft' || toData !== null);
    const before = fromData?.values ?? {};
    const after = spec.to === 'draft' ? draftValues : (toData?.values ?? {});
    const lookups: { before: Lookup; after: Lookup } = {
        before: {
            titles: { ...document.titles, ...fromData?.titles },
            media: { ...document.media, ...fromData?.media },
        },
        after:
            spec.to === 'draft'
                ? { titles: document.titles ?? {}, media: document.media ?? {} }
                : { titles: { ...document.titles, ...toData?.titles }, media: { ...document.media, ...toData?.media } },
    };
    const failed = fromLoad.state === 'failed' || (spec.to !== 'draft' && toLoad.state === 'failed');
    useEffect(() => {
        if (failed) {
            toast(t('compare.failed'), 'error');
            onExit();
        }
        // eslint-disable-next-line react-hooks/exhaustive-deps
    }, [failed]);

    // The fields in the editor's order: the title, the main column, the
    // search engine fields, the sidebar's. A field hidden from the role is
    // in neither version's values and is left out.
    const titleField = collection.fields.find((f) => f.name === collection.titleField);
    const seo = new Set(collection.seo?.fields ?? []);
    const ordered = [
        ...(titleField ? [titleField] : []),
        ...collection.fields.filter((f) => f !== titleField && !f.sidebar && !seo.has(f.name)),
        ...collection.fields.filter((f) => f !== titleField && !f.sidebar && seo.has(f.name)),
        ...collection.fields.filter((f) => f !== titleField && f.sidebar),
    ].filter((f) => f.name in before && (spec.to === 'draft' || f.name in after));
    const diffs = useMemo(
        () => (ready ? diffRecord(ordered, before, after) : []),
        // eslint-disable-next-line react-hooks/exhaustive-deps
        [ready, fromData, toData, draftValues],
    );
    const changes = useMemo(() => changesOf(diffs), [diffs]);
    const count = changes.length;

    // The names of the sides, in sentences and heads.
    const fromName = t('compare.versionLabel', { version: spec.from });
    const toName = spec.to === 'draft' ? t('compare.draft') : t('compare.versionLabel', { version: spec.to });

    // Who may restore: the draft is on the end side, and the role may
    // change it and the field (ADR 0043, and a locale it may not edit).
    const seesPublished = collection.drafts && document.can.preview?.allowed === false;
    const canWrite = spec.to === 'draft' && document.can.update.allowed && !document.deleted && !seesPublished;
    const writable = (name: string) => {
        const f = collection.fields.find((x) => x.name === name);
        if (!f || f.locked || f.readOnly || f.sequence) return false;
        if (!loc) return true;
        return f.localized
            ? (loc.locales[viewLocale]?.canEdit ?? true)
            : (loc.locales[locales.defaultCode]?.canEdit ?? true);
    };
    const mayRestore = (path: string[]) => canWrite && writable(path[0] ?? '');

    // The width: two columns of at least 420 px, else one column with each
    // change inline (before → after).
    const box = useRef<HTMLDivElement>(null);
    const room = useEditorRoom(box);
    const wide = room === 0 || compareFits(room);

    // --- State -------------------------------------------------------------

    // The current change, by its path, so it stays the same change when a
    // restore takes others out of the list; index is where it was, for the
    // step after a restore took it out too.
    const [cur, setCur] = useState<{ id: string; index: number } | null>(null);
    const stepped = cur !== null;
    // Items opened or closed by hand, by path; folds of unchanged fields
    // opened, by their first field's path.
    const [openItems, setOpenItems] = useState<Record<string, boolean>>({});
    const [openFolds, setOpenFolds] = useState<Set<string>>(() => new Set());
    // Fields restored while comparing, by path: they stay in place, grey,
    // with Undo, so restoring does not take the row (and the cursor) away.
    const [restored, setRestored] = useState<Map<string, { saved: number; undo: () => void }>>(() => new Map());
    const [busy, setBusy] = useState(false);
    const [confirmAll, setConfirmAll] = useState(false);
    const [listOpen, setListOpen] = useState(false);
    const curIndex = cur ? changes.findIndex((c) => c.id === cur.id) : -1;
    const at = curIndex >= 0 ? curIndex : Math.min(cur?.index ?? 0, Math.max(count - 1, 0));
    const current = curIndex >= 0 ? changes[curIndex] : undefined;

    // On entry, the cursor goes to the mode's heading and a screen reader
    // hears what is compared and how to move.
    const heading = useRef<HTMLHeadingElement>(null);
    const entered = useRef(false);
    useEffect(() => {
        if (!ready || entered.current) {
            return;
        }
        entered.current = true;
        heading.current?.focus();
        announce(
            count === 0
                ? t('compare.enteredNone', { from: fromName, to: toName })
                : t('compare.entered', { from: fromName, to: toName, count }),
        );
        // eslint-disable-next-line react-hooks/exhaustive-deps
    }, [ready]);

    // --- Moving between changes ------------------------------------------

    const [focusTarget, setFocusTarget] = useState<{ id: string; n: number } | null>(null);
    useEffect(() => {
        if (!focusTarget) return;
        let tries = 0;
        let frame = 0;
        const step = () => {
            const el = window.document.querySelector<HTMLElement>(`[data-change="${CSS.escape(focusTarget.id)}"]`);
            if (el) {
                const still = window.matchMedia?.('(prefers-reduced-motion: reduce)').matches;
                el.focus({ preventScroll: true });
                el.scrollIntoView({ block: 'center', behavior: still ? 'auto' : 'smooth' });
                return;
            }
            if (++tries <= 20) frame = requestAnimationFrame(step);
        };
        frame = requestAnimationFrame(step);
        return () => cancelAnimationFrame(frame);
    }, [focusTarget]);

    function sentence(change: Change): string {
        const path = [...change.trail.map((s) => s.label), change.label].join(', ');
        let text = t('compare.announce', { n: changes.indexOf(change) + 1, count, path, status: statusWord(change) });
        if (change.kind === 'changed' && change.field && !change.field.items) {
            const fd = change.field;
            text += ` ${t('compare.announceValues', {
                from: fromName,
                to: toName,
                before: oneLine(fd.field, fd.before, lookups.before, fd.schemaPath),
                after: oneLine(fd.field, fd.after, lookups.after, fd.schemaPath),
            })}`;
        }
        return text;
    }

    function go(i: number) {
        const change = changes[i];
        if (!change) return;
        setCur({ id: change.id, index: i });
        // Open the items around it.
        const opened: Record<string, boolean> = {};
        const end = change.kind === 'changed' ? change.path.length : change.path.length - 2;
        for (let k = 2; k <= end; k += 2) {
            opened[change.path.slice(0, k).join('.')] = true;
        }
        setOpenItems((all) => ({ ...all, ...opened }));
        setFocusTarget({ id: change.id, n: Date.now() });
        announce(sentence(change));
    }
    // Next from a change a restore took out is the change now in its place.
    const next = () => go(!stepped ? 0 : curIndex >= 0 ? Math.min(at + 1, count - 1) : at);
    const previous = () => go(!stepped ? 0 : Math.max(at - 1, 0));
    usePlainKey('j', next, ready && count > 0 && !confirmAll);
    usePlainKey('k', previous, ready && count > 0 && !confirmAll);

    // Escape leaves the mode, unless a menu, the list of changes or a
    // dialog takes it first.
    useEffect(() => {
        const onKey = (e: KeyboardEvent) => {
            if (e.key !== 'Escape' || e.defaultPrevented) return;
            if (window.document.querySelector('dialog[open], [role="menu"]') || listOpen) return;
            e.preventDefault();
            onExit();
        };
        window.addEventListener('keydown', onKey);
        return () => window.removeEventListener('keydown', onKey);
    }, [onExit, listOpen]);

    // --- Restoring ---------------------------------------------------------

    // write saves fields of the draft through the editor's own save: the
    // version it was based on goes with it, so someone else's newer save is
    // never overwritten. done gets the number the save made.
    const inLocale = !!loc && viewLocale !== locales.defaultCode;
    function write(values: Record<string, Value>, done: (saved: number) => void) {
        const sent: Record<string, Value> = {};
        for (const [name, value] of Object.entries(values)) {
            const f = collection.fields.find((x) => x.name === name);
            // In another locale, an emptied localized field is sent as null,
            // so that it falls back again, as the editor sends it.
            sent[name] = inLocale && f?.localized && f.kind !== 'boolean' && !hasValue(value) ? null : value;
        }
        setBusy(true);
        muteSaved(true);
        router.patch(
            paths.document(collection.name, record.id),
            keepDecorative({ ...sent, _version: savedRef.current }),
            {
                preserveScroll: true,
                preserveState: true,
                onSuccess: (page) => {
                    const props = page.props as unknown as SharedProps & { document?: DocumentProps };
                    if (props.flash?.error) {
                        return;
                    }
                    const n = latestSave(props.document?.history ?? [], props.document?.record ?? null);
                    savedRef.current = n;
                    done(n);
                },
                onError: (errors) => {
                    const first = Object.values(errors)[0];
                    toast(first ? t('compare.notRestored', { reason: first }) : t('compare.notRestoredPlain'), 'error');
                },
                onFinish: () => {
                    setBusy(false);
                    window.setTimeout(() => muteSaved(false), 1000);
                },
            },
        );
    }

    function undoWith(field: string, previous: Value, after?: () => void) {
        return () =>
            write({ [field]: previous }, (n) => {
                toast(t('compare.undone', { version: n }));
                after?.();
            });
    }

    // restore undoes one change and saves.
    function restore(change: Change) {
        const { field, value } = restoreValue(change, before, after);
        const previous = structuredClone(after[field] ?? null);
        const name = [...change.trail.map((s) => s.label), change.label].join(' › ');
        write({ [field]: value }, (n) => {
            const forget = () =>
                setRestored((all) => {
                    const next = new Map(all);
                    next.delete(change.id);
                    return next;
                });
            const undo = undoWith(field, previous, forget);
            if (change.kind === 'changed') {
                setRestored((all) => new Map(all).set(change.id, { saved: n, undo }));
            }
            const message =
                change.kind === 'changed'
                    ? t('compare.restoredField', { field: name, version: spec.from, saved: n })
                    : change.kind === 'added'
                      ? t('compare.removedDone', { item: name, version: spec.from, saved: n })
                      : change.kind === 'removed'
                        ? t('compare.putBackDone', { item: name, version: spec.from, saved: n })
                        : t('compare.movedBackDone', { item: name, version: spec.from, saved: n });
            toast(message, 'success', { label: t('common.undo'), undo: true, onSelect: undo });
            // The cursor stays where it was: on the row, which stays, or for
            // an item on the next change.
            setCur({ id: change.id, index: changes.indexOf(change) });
            if (change.kind === 'changed') {
                setFocusTarget({ id: change.id, n: Date.now() });
            } else {
                window.requestAnimationFrame(() => heading.current?.focus());
            }
        });
    }

    // Restore all of the older version: every field it differs in that
    // the role may change.
    const differing = diffs.filter((d) => d.changes > 0);
    const restorable = differing.filter((d) => writable(d.field.name));
    const kept = differing.filter((d) => !writable(d.field.name));
    function restoreAll() {
        const values = Object.fromEntries(restorable.map((d) => [d.field.name, structuredClone(d.before ?? null)]));
        const previous = Object.fromEntries(restorable.map((d) => [d.field.name, structuredClone(d.after ?? null)]));
        setConfirmAll(false);
        write(values, () => {
            onExit();
            toast(t('compare.restoredAll', { version: spec.from }), 'success', {
                label: t('common.undo'),
                undo: true,
                onSelect: () => write(previous, (n) => toast(t('compare.undone', { version: n }))),
            });
        });
    }

    // --- Words ---------------------------------------------------------------

    function statusWord(change: Change): string {
        if (change.kind === 'moved') {
            return change.item?.moved === 'up' ? t('compare.movedUp') : t('compare.movedDown');
        }
        return t(`compare.status.${change.kind}` as MessageKey);
    }

    // A version's line in its head and menu: published, saved or created,
    // by whom and when.
    function metaOf(entry: HistoryEntry, row?: VersionRow): { key: MessageKey; actor: string; when: string } {
        const publish = entry.number === live ? row?.events.find((e) => e.op === 'publish') : undefined;
        const by = publish ?? entry;
        return {
            key: publish
                ? 'compare.publishedMeta'
                : entry.op === 'create'
                  ? 'compare.createdMeta'
                  : 'compare.savedMeta',
            actor: by.actor,
            when: timeAgo(by.createdAt),
        };
    }
    const plain = (key: MessageKey, params: Record<string, string | number>) => t(key, params).replace(/<\/?b>/g, '');
    const lastSave = document.history.find((v) => v.op === 'create' || v.op === 'update');
    const rowOf = (n: number) => rows.find((r) => r.entry.number === n);

    // --- The bar and the heads ---------------------------------------------

    // The newer side's title names what is compared.
    const title =
        display(after[collection.titleField] ?? null) ||
        display(record[collection.titleField] ?? null) ||
        t('common.untitled');
    const menuItems = (which: 'from' | 'to') => {
        const other = which === 'from' ? spec.to : spec.from;
        const mine = which === 'from' ? spec.from : spec.to;
        const pick = (v: 'draft' | number) => {
            if (v === mine || v === other) return;
            onPick(normalized(which === 'from' ? { from: v as number, to: spec.to } : { from: spec.from, to: v }));
        };
        return [
            {
                label: t('compare.draft'),
                description:
                    other === 'draft' || which === 'from'
                        ? t('compare.otherSide')
                        : lastSave
                          ? plain('compare.draftMeta', {
                                version: lastSave.number,
                                when: timeAgo(lastSave.createdAt),
                                actor: lastSave.actor,
                            })
                          : undefined,
                disabled: other === 'draft' || which === 'from',
                hint: mine === 'draft' ? t('compare.shown') : undefined,
                onSelect: () => pick('draft'),
            },
            ...rows.filter(comparable).map((row) => {
                const n = row.entry.number;
                const m = metaOf(row.entry, row);
                return {
                    label:
                        n === live
                            ? `${t('compare.versionLabel', { version: n })} · ${t('history.live')}`
                            : t('compare.versionLabel', { version: n }),
                    description: n === other ? t('compare.otherSide') : plain(m.key, { actor: m.actor, when: m.when }),
                    disabled: n === other,
                    hint: n === mine ? t('compare.shown') : undefined,
                    onSelect: () => pick(n),
                };
            }),
        ];
    };

    function SideHead({ which }: { which: 'from' | 'to' }) {
        const v = which === 'from' ? spec.from : spec.to;
        const name = which === 'from' ? fromName : toName;
        const row = v === 'draft' ? undefined : rowOf(v);
        const meta = v === 'draft' ? null : row ? metaOf(row.entry, row) : null;
        return (
            <div className="flex min-h-8 min-w-0 items-center gap-2">
                <Menu
                    label={which === 'from' ? t('compare.pickFrom') : t('compare.pickWith')}
                    align="start"
                    header={
                        <p className="px-2 pt-1.5 pb-1 text-[11px] font-medium tracking-wide text-subtle uppercase">
                            {which === 'from' ? t('compare.pickFrom') : t('compare.pickWith')}
                        </p>
                    }
                    items={menuItems(which)}
                    trigger={(props) => (
                        <button
                            type="button"
                            {...props}
                            aria-label={t('compare.pickSide', { side: name })}
                            className="-ms-2 inline-flex h-8 shrink-0 items-center gap-1 rounded-md px-2 text-[14px] font-semibold text-fg hover:bg-hover"
                        >
                            {name}
                            <ChevronDown className="size-3.5 text-subtle" aria-hidden />
                        </button>
                    )}
                />
                {v === live && <Badge tone="success">{t('history.live')}</Badge>}
                {wide && (
                    <p className="min-w-0 truncate text-[13px] text-subtle">
                        {v === 'draft' && lastSave ? (
                            <Trans
                                k="compare.draftMeta"
                                params={{
                                    version: lastSave.number,
                                    when: timeAgo(lastSave.createdAt),
                                    actor: lastSave.actor,
                                }}
                                values={{ b: (text) => <span className="font-medium text-muted">{text}</span> }}
                            />
                        ) : meta ? (
                            <Trans
                                k={meta.key}
                                params={{ actor: meta.actor, when: meta.when }}
                                values={{ b: (text) => <span className="font-medium text-muted">{text}</span> }}
                            />
                        ) : null}
                    </p>
                )}
            </div>
        );
    }

    const position =
        count === 0 ? t('compare.noChanges') : t('compare.position', { n: Math.min(at, count - 1) + 1, count });
    const stepButtons = (
        <>
            <IconButton
                icon={ChevronUp}
                label={t('compare.previous')}
                onClick={previous}
                disabled={count === 0}
                aria-keyshortcuts="K"
            />
            <IconButton
                icon={ChevronDown}
                label={t('compare.next')}
                onClick={next}
                disabled={count === 0}
                aria-keyshortcuts="J"
            />
        </>
    );
    const changesButton = () => (
        <Popover
            label={t('compare.changes')}
            align="end"
            side={wide ? 'bottom' : 'top'}
            open={listOpen}
            onOpenChange={setListOpen}
            trigger={(props) => (
                <button
                    type="button"
                    {...props}
                    disabled={count === 0}
                    className={`inline-flex h-8 items-center gap-1.5 rounded-full px-3 text-[13px] font-medium text-muted hover:bg-hover hover:text-fg disabled:opacity-40 ${listOpen ? 'bg-hover text-fg' : ''}`}
                >
                    <List className="size-4" aria-hidden />
                    {t('compare.changes')}
                </button>
            )}
        >
            {(close) => (
                <ChangesList
                    changes={changes}
                    current={stepped ? current : undefined}
                    statusWord={statusWord}
                    unchanged={diffs.filter((d) => d.changes === 0).map((d) => d.field.label)}
                    onGo={(c) => {
                        close();
                        go(changes.indexOf(c));
                    }}
                />
            )}
        </Popover>
    );
    const restoreAllButton = (short: boolean) =>
        canWrite && restorable.length > 0 ? (
            <Button
                tone="ghost"
                onClick={() => setConfirmAll(true)}
                disabled={busy}
                aria-label={short ? t('compare.restoreAll', { version: spec.from }) : undefined}
            >
                <RotateCcw className="size-3.5" aria-hidden />
                {short ? t('compare.restoreAllShort') : t('compare.restoreAll', { version: spec.from })}
            </Button>
        ) : null;

    const bar = (
        <div className="sticky -top-5 z-20 -mt-1 mb-4 bg-canvas pt-1 pb-2 sm:-top-7">
            <div className="flex min-h-10 flex-wrap items-center gap-x-3 gap-y-1">
                <h1
                    ref={heading}
                    tabIndex={-1}
                    className="flex min-w-0 items-center gap-2 text-[15px] font-semibold focus:outline-none"
                >
                    <GitCompareArrows className="size-4 shrink-0" aria-hidden />
                    {wide ? t('compare.mode') : t('compare.modeShort')}
                </h1>
                <span className="flex min-w-0 items-center gap-1.5 text-[13px] text-muted">
                    <span aria-hidden>·</span>
                    {wide && (
                        <>
                            <CollectionIcon name={collection.name} single={collection.single} icon={collection.icon} />
                            <span className="truncate">{collection.label}</span>
                            <span aria-hidden>/</span>
                        </>
                    )}
                    <span className="truncate">{title}</span>
                </span>
                <div className="ms-auto flex items-center gap-1">
                    {wide && ready && (
                        <>
                            <span className="me-1 text-[13px] text-muted tabular-nums">{position}</span>
                            {stepButtons}
                            {changesButton()}
                            {canWrite && restorable.length > 0 && (
                                <span className="mx-1 h-5 w-px bg-line" aria-hidden />
                            )}
                            {restoreAllButton(false)}
                        </>
                    )}
                    <button
                        type="button"
                        onClick={onExit}
                        aria-keyshortcuts="Escape"
                        className="ms-1 inline-flex h-8 shrink-0 items-center gap-2 rounded-full bg-accent px-3.5 text-[13px] font-medium text-accent-fg shadow-xs hover:bg-accent-hover"
                    >
                        {!wide && <X className="size-4" aria-hidden />}
                        {wide ? t('compare.exit') : t('compare.exitShort')}
                        {wide && (
                            <span className="rounded bg-accent-fg/15 px-1 text-[11px] opacity-80" aria-hidden>
                                {/* i18n-ignore: a key name */}
                                Esc
                            </span>
                        )}
                    </button>
                </div>
            </div>
            <div
                role="group"
                aria-label={t('compare.columns')}
                className={`mt-2 rounded-xl bg-surface px-4 py-1.5 shadow-card sm:px-5 ${wide ? `${compareGridClass} items-center` : 'flex items-center gap-3'}`}
            >
                <SideHead which="from" />
                <div className="relative flex min-w-0 items-center gap-2">
                    <span
                        className={`grid size-6 shrink-0 place-items-center rounded-full bg-hover text-muted ${wide ? 'absolute -start-7' : ''}`}
                        aria-hidden
                    >
                        <ArrowRight className="size-3.5 rtl:-scale-x-100" />
                    </span>
                    <SideHead which="to" />
                </div>
            </div>
        </div>
    );
    const phoneBar =
        !wide && ready ? (
            <div className="flex items-center gap-1 rounded-xl bg-surface px-2 py-1.5 shadow-card">
                <IconButton icon={ChevronUp} label={t('compare.previous')} onClick={previous} disabled={count === 0} />
                <span className="shrink-0 text-[13px] whitespace-nowrap text-muted tabular-nums">{position}</span>
                <IconButton icon={ChevronDown} label={t('compare.next')} onClick={next} disabled={count === 0} />
                <span className="ms-auto" />
                {changesButton()}
                {restoreAllButton(true)}
            </div>
        ) : undefined;

    // --- The body --------------------------------------------------------------

    const ctx: RowContext = {
        wide,
        code,
        dir,
        lookups,
        fromName,
        toName,
        spec,
        current: cur?.id,
        busy,
        changes,
        mayRestore,
        restore,
        statusWord,
        restored,
        openItems,
        toggleItem: (id, open) => setOpenItems((all) => ({ ...all, [id]: open })),
        openFolds,
        toggleFold: (id) =>
            setOpenFolds((all) => {
                const next = new Set(all);
                if (next.has(id)) next.delete(id);
                else next.add(id);
                return next;
            }),
    };

    const titleDiff = titleField ? diffs.find((d) => d.field === titleField) : undefined;
    // The title is a row only while it differs, or was just restored.
    const body = diffs.filter((d) => d !== titleDiff || titleDiff.changes > 0 || restored.has(d.path.join('.')));
    // Runs of fields go in a card together; a list field with changes has a
    // card of its own; a run with no changes is one fold row.
    const ownCard = (d: FieldDiff) =>
        !!d.items && (d.changes > 0 || [...restored.keys()].some((k) => k.startsWith(`${d.path.join('.')}.`)));
    const segments: FieldDiff[][] = [];
    for (const d of body) {
        const last = segments[segments.length - 1];
        if (ownCard(d) || !last || (last[0] && ownCard(last[0]))) {
            segments.push([d]);
        } else {
            last.push(d);
        }
    }

    return (
        <div ref={box} className="relative flex min-h-0 flex-1" data-version-compare>
            <Head title={t('compare.pageTitle', { title, site: pannier.name })} />
            <Page width="wide" header={bar} footer={phoneBar}>
                {!ready ? (
                    <p className="px-1 text-[13px] text-subtle" role="status">
                        {t('compare.loading')}
                    </p>
                ) : (
                    <div className="space-y-4 pb-6">
                        <div className="flex flex-wrap items-baseline gap-x-3 gap-y-1 px-1">
                            <h2 lang={code || undefined} className={pageTitleClass}>
                                {title}
                            </h2>
                            {titleDiff && titleDiff.changes === 0 && (
                                <span className="inline-flex items-center gap-1 text-[12px] text-subtle">
                                    <Equal className="size-3" aria-hidden />
                                    {t('compare.fieldSame', { field: titleDiff.field.label })}
                                </span>
                            )}
                        </div>
                        {count === 0 && (
                            <p
                                className="rounded-xl bg-surface px-5 py-4 text-[14px] text-muted shadow-card"
                                role="status"
                            >
                                {spec.to === 'draft'
                                    ? t('compare.matchesDraft', { version: spec.from })
                                    : t('compare.matchesVersion', { from: spec.from, to: spec.to })}
                            </p>
                        )}
                        {segments.map((seg) => {
                            const first = seg[0] as FieldDiff;
                            if (ownCard(first)) {
                                return (
                                    <section
                                        key={first.path.join('.')}
                                        className="rounded-xl bg-surface p-4 shadow-card sm:p-5"
                                    >
                                        <ListField diff={first} ctx={ctx} top />
                                    </section>
                                );
                            }
                            if (seg.every((d) => d.changes === 0 && !restored.has(d.path.join('.')))) {
                                return (
                                    <div key={first.path.join('.')} className="px-1">
                                        <Rows diffs={seg} ctx={ctx} foldable />
                                    </div>
                                );
                            }
                            return (
                                <section
                                    key={first.path.join('.')}
                                    className="rounded-xl bg-surface p-4 shadow-card sm:p-5"
                                >
                                    <Rows diffs={seg} ctx={ctx} foldable />
                                </section>
                            );
                        })}
                    </div>
                )}
            </Page>
            <ConfirmDialog
                open={confirmAll}
                onClose={() => setConfirmAll(false)}
                onConfirm={restoreAll}
                title={t('compare.restoreAllTitle', { version: spec.from })}
                confirm={t('compare.restoreAllConfirm', { version: spec.from })}
                tone="primary"
                busy={busy}
            >
                <p>{t('compare.restoreAllBody', { version: spec.from, count })}</p>
                <ul className="my-2 max-h-48 space-y-1 overflow-y-auto rounded-lg bg-raised px-3 py-2 text-fg ring-1 ring-line">
                    {summaryLines(changes, statusWord).map((line, i) => {
                        const Icon = statusIcon[line.kind];
                        return (
                            <li key={i} className="flex items-start gap-2">
                                <Icon className="mt-0.5 size-3.5 shrink-0 text-subtle" aria-hidden />
                                <span className="min-w-0">{line.text}</span>
                            </li>
                        );
                    })}
                </ul>
                {kept.length > 0 && (
                    <p className="mb-2">
                        {t('compare.restoreAllKept', { fields: formatList(kept.map((d) => d.field.label)) })}
                    </p>
                )}
                <p>{t('compare.restoreAllNote', { current: saved })}</p>
            </ConfirmDialog>
        </div>
    );
}

// summaryLines are the lines of "Restore all": per top-level part, the
// fields it puts back, and the items it adds, removes or moves.
function summaryLines(changes: Change[], statusWord: (c: Change) => string): { kind: Change['kind']; text: string }[] {
    const lines: { kind: Change['kind']; text: string }[] = [];
    const byGroup = new Map<string, Change[]>();
    for (const c of changes) {
        const { group } = changeGroup(c);
        const key = group.join(' › ');
        byGroup.set(key, [...(byGroup.get(key) ?? []), c]);
    }
    for (const [group, list] of byGroup) {
        const fields = list.filter((c) => c.kind === 'changed');
        if (fields.length > 0) {
            const names = formatList(fields.map((c) => [...changeGroup(c).rest, c.label].join(' · ')));
            lines.push({
                kind: 'changed',
                text: group ? t('compare.summaryIn', { place: group, items: names }) : names,
            });
        }
        for (const c of list.filter((c) => c.kind !== 'changed')) {
            const item = t('compare.summaryItem', { item: c.label, status: statusWord(c) });
            lines.push({ kind: c.kind, text: group ? t('compare.summaryIn', { place: group, items: item }) : item });
        }
    }
    return lines;
}

// --- The list of changes ----------------------------------------------------

function ChangesList({
    changes,
    current,
    statusWord,
    unchanged,
    onGo,
}: {
    changes: Change[];
    current?: Change;
    statusWord: (c: Change) => string;
    unchanged: string[];
    onGo: (c: Change) => void;
}) {
    const ref = useRef<HTMLDivElement>(null);
    useEffect(() => {
        ref.current?.querySelector<HTMLElement>('[aria-current="true"], button')?.focus();
    }, []);
    let lastGroup: string | null = null;
    return (
        <div ref={ref} className="max-h-[min(32rem,70vh)] w-80 max-w-[calc(100vw-2rem)] overflow-y-auto p-1.5">
            <p className="px-2 pt-1 pb-1 text-[11px] font-medium tracking-wide text-subtle uppercase">
                {t('compare.changeCount', { count: changes.length })}
            </p>
            <ol>
                {changes.map((c, i) => {
                    const { group, rest } = changeGroup(c);
                    const g = group.join(' › ');
                    const head = g !== lastGroup && g !== '' ? g : null;
                    lastGroup = g;
                    const Icon = statusIcon[c.kind];
                    const detail =
                        c.kind === 'changed'
                            ? ''
                            : c.kind === 'moved'
                              ? t(c.item?.moved === 'up' ? 'compare.movedUpFromTo' : 'compare.movedDownFromTo', {
                                    from: c.item?.from ?? '',
                                    to: c.item?.to ?? '',
                                })
                              : statusWord(c);
                    return (
                        <li key={c.id}>
                            {head && <p className="px-2 pt-2 pb-0.5 text-[12px] text-muted">{head}</p>}
                            <button
                                type="button"
                                aria-current={c === current ? 'true' : undefined}
                                onClick={() => onGo(c)}
                                className={`flex w-full items-center gap-2 rounded-md px-2 py-1.5 text-start text-[13px] hover:bg-hover focus:bg-hover focus:outline-none ${c === current ? 'bg-hover font-medium' : ''}`}
                            >
                                <span className="w-5 shrink-0 text-end text-[11px] text-subtle tabular-nums">
                                    {i + 1}
                                </span>
                                <span
                                    className={`grid size-5 shrink-0 place-items-center rounded ${toneClass(c.kind)}`}
                                >
                                    <Icon className="size-3" aria-hidden />
                                </span>
                                <span className="min-w-0 flex-1 truncate">
                                    {[...rest, c.label].join(' · ')}
                                    {detail && <span className="text-subtle"> · {detail}</span>}
                                </span>
                            </button>
                        </li>
                    );
                })}
            </ol>
            {unchanged.length > 0 && (
                <p className="mt-1 border-t border-line px-2 pt-2 pb-1 text-[12px] text-subtle">
                    {t('compare.unchangedSummary', { list: formatList(unchanged) })}
                </p>
            )}
        </div>
    );
}

function toneClass(kind: Change['kind'] | 'same'): string {
    switch (kind) {
        case 'changed':
            return 'bg-warning-soft text-warning';
        case 'added':
            return 'bg-success-soft text-success';
        case 'removed':
            return 'bg-danger-soft text-danger';
        case 'moved':
            return 'bg-hover text-fg';
        default:
            return 'text-subtle';
    }
}

// --- Rows ---------------------------------------------------------------------

interface RowContext {
    wide: boolean;
    code: string;
    dir: 'ltr' | 'rtl';
    lookups: { before: Lookup; after: Lookup };
    fromName: string;
    toName: string;
    spec: CompareSpec;
    current?: string;
    busy: boolean;
    changes: Change[];
    mayRestore: (path: string[]) => boolean;
    restore: (change: Change) => void;
    statusWord: (change: Change) => string;
    restored: Map<string, { saved: number; undo: () => void }>;
    openItems: Record<string, boolean>;
    toggleItem: (id: string, open: boolean) => void;
    openFolds: Set<string>;
    toggleFold: (id: string) => void;
}

function StatusChip({ kind, children }: { kind: Change['kind']; children: ReactNode }) {
    const Icon = statusIcon[kind];
    const tone =
        kind === 'changed' ? 'warning' : kind === 'added' ? 'success' : kind === 'removed' ? 'danger' : 'neutral';
    return (
        <Badge tone={tone}>
            <Icon className="me-1 size-3" aria-hidden />
            {children}
        </Badge>
    );
}

function ActionButton({
    icon: Icon,
    label,
    name,
    onClick,
    disabled,
}: {
    icon: LucideIcon;
    label: string;
    name: string;
    onClick: () => void;
    disabled?: boolean;
}) {
    return (
        <button
            type="button"
            onClick={onClick}
            disabled={disabled}
            aria-label={name}
            className="inline-flex h-7 shrink-0 items-center gap-1 rounded-md px-2 text-[13px] font-medium text-muted hover:bg-hover hover:text-fg disabled:opacity-40"
        >
            <Icon className="size-3.5 rtl:-scale-x-100" aria-hidden />
            {label}
        </button>
    );
}

// Rows draws fields one under another: a changed field with both values,
// each run of unchanged fields folded into one row that names them, and
// for a field of an item added or removed, its value beside the hatch.
function Rows({ diffs, ctx, foldable }: { diffs: FieldDiff[]; ctx: RowContext; foldable: boolean }) {
    const out: ReactNode[] = [];
    let run: FieldDiff[] = [];
    const flush = () => {
        if (run.length === 0) return;
        const id = `fold:${run[0]?.path.join('.')}`;
        const open = ctx.openFolds.has(id);
        const names = run.map((d) => d.field.label);
        out.push(
            <div key={id} className="border-b border-dashed border-line py-1 last:border-b-0">
                <button
                    type="button"
                    aria-expanded={open}
                    onClick={() => ctx.toggleFold(id)}
                    className="flex w-full min-w-0 items-center gap-2 rounded-md py-1.5 text-start text-[13px] hover:bg-hover"
                >
                    <ChevronRight
                        className={`size-3.5 shrink-0 text-subtle transition-transform ${open ? 'rotate-90 rtl:-rotate-90' : ''}`}
                        aria-hidden
                    />
                    <span className="shrink-0 font-medium text-muted">
                        {open
                            ? t('compare.hideUnchangedFields', { count: run.length })
                            : t('compare.showUnchangedFields', { count: run.length })}
                    </span>
                    <span className="min-w-0 truncate text-subtle">{formatList(names)}</span>
                </button>
                {open && run.map((d) => <SameRow key={d.path.join('.')} diff={d} ctx={ctx} />)}
            </div>,
        );
        run = [];
    };
    for (const d of diffs) {
        const restoredHere = ctx.restored.get(d.path.join('.'));
        const holdsRestored = !!d.items && restoredIn(ctx, d.path);
        if (d.status === 'same' && d.changes === 0 && !restoredHere && !holdsRestored && foldable) {
            run.push(d);
            continue;
        }
        flush();
        if (restoredHere && d.changes === 0) {
            out.push(<RestoredRow key={d.path.join('.')} diff={d} ctx={ctx} restored={restoredHere} />);
        } else if (d.status === 'same' && d.changes === 0 && !holdsRestored) {
            out.push(<SameRow key={d.path.join('.')} diff={d} ctx={ctx} />);
        } else if (d.items) {
            out.push(
                <div key={d.path.join('.')} className="border-b border-dashed border-line py-3 last:border-b-0">
                    <ListField diff={d} ctx={ctx} />
                </div>,
            );
        } else if (d.status === 'added' || d.status === 'removed') {
            out.push(<InheritedRow key={d.path.join('.')} diff={d} ctx={ctx} />);
        } else {
            out.push(<ChangedRow key={d.path.join('.')} diff={d} ctx={ctx} />);
        }
    }
    flush();
    return <>{out}</>;
}

function rowLabel(ctx: RowContext, change: Change | undefined, fallback: string): string {
    if (!change) return fallback;
    return t('compare.rowLabel', {
        path: [...change.trail.map((s) => s.label), change.label].join(', '),
        status: ctx.statusWord(change),
    });
}

function ChangedRow({ diff, ctx }: { diff: FieldDiff; ctx: RowContext }) {
    const id = diff.path.join('.');
    const change = ctx.changes.find((c) => c.id === id);
    const current = ctx.current === id;
    return (
        <div
            data-change={id}
            data-current={current || undefined}
            role="group"
            tabIndex={-1}
            aria-label={rowLabel(ctx, change, diff.field.label)}
            className={`-mx-2 scroll-my-32 rounded-lg border-b border-dashed border-line px-2 py-3 last:border-b-0 focus:outline-none ${current ? 'ring-2 ring-fg' : 'focus-visible:ring-2 focus-visible:ring-fg'}`}
        >
            <div className="mb-1.5 flex min-h-7 items-center gap-2">
                <span className="text-[13px] font-medium">{diff.field.label}</span>
                <StatusChip kind="changed">{t('compare.status.changed')}</StatusChip>
                <span className="ms-auto" />
                {change && ctx.mayRestore(diff.path) && (
                    <ActionButton
                        icon={RotateCcw}
                        label={t('compare.restore')}
                        name={t('compare.restoreField', {
                            version: ctx.spec.from,
                            field: [...change.trail.map((s) => s.label), diff.field.label].join(', '),
                        })}
                        disabled={ctx.busy}
                        onClick={() => ctx.restore(change)}
                    />
                )}
            </div>
            {ctx.wide ? (
                <div className={compareGridClass}>
                    <div className="min-w-0">
                        <DiffValue diff={diff} at="before" lookups={ctx.lookups} code={ctx.code} dir={ctx.dir} />
                    </div>
                    <div className="min-w-0">
                        <DiffValue diff={diff} at="after" lookups={ctx.lookups} code={ctx.code} dir={ctx.dir} />
                    </div>
                </div>
            ) : (
                <DiffValue diff={diff} at="inline" lookups={ctx.lookups} code={ctx.code} dir={ctx.dir} />
            )}
        </div>
    );
}

function RestoredRow({
    diff,
    ctx,
    restored,
}: {
    diff: FieldDiff;
    ctx: RowContext;
    restored: { saved: number; undo: () => void };
}) {
    const id = diff.path.join('.');
    return (
        <div
            data-change={id}
            data-restored
            data-current={ctx.current === id || undefined}
            role="group"
            tabIndex={-1}
            aria-label={`${diff.field.label}, ${t('compare.restoredMark', { version: restored.saved })}`}
            className={`-mx-2 scroll-my-32 rounded-lg border-b border-dashed border-line bg-raised px-2 py-3 last:border-b-0 focus:outline-none ${ctx.current === id ? 'ring-2 ring-fg' : 'focus-visible:ring-2 focus-visible:ring-fg'}`}
        >
            <div className="mb-1.5 flex min-h-7 items-center gap-2">
                <span className="text-[13px] font-medium text-muted">{diff.field.label}</span>
                <Badge>
                    <RotateCcw className="me-1 size-3" aria-hidden />
                    {t('compare.restoredMark', { version: restored.saved })}
                </Badge>
                <span className="ms-auto" />
                <ActionButton
                    icon={Undo2}
                    label={t('common.undo')}
                    name={t('compare.undoField', { field: diff.field.label })}
                    disabled={ctx.busy}
                    onClick={restored.undo}
                />
            </div>
            <DiffValue diff={diff} at="single" lookups={ctx.lookups} code={ctx.code} dir={ctx.dir} />
        </div>
    );
}

// SameRow is an unchanged field, shown once across both sides.
function SameRow({ diff, ctx }: { diff: FieldDiff; ctx: RowContext }) {
    return (
        <div className="border-b border-dashed border-line py-2.5 last:border-b-0">
            <p className="mb-1 flex items-center gap-2 text-[13px]">
                <span className="font-medium text-muted">{diff.field.label}</span>
                <span className="inline-flex items-center gap-1 text-[12px] text-subtle">
                    <Equal className="size-3" aria-hidden />
                    {t('compare.sameInBoth')}
                </span>
            </p>
            {diff.items ? (
                <p className="text-[13px] text-muted">{t('items.count', { count: diff.items.length })}</p>
            ) : (
                <DiffValue diff={diff} at="single" lookups={ctx.lookups} code={ctx.code} dir={ctx.dir} />
            )}
        </div>
    );
}

// InheritedRow is a field of an item that only one side has: its value on
// that side, the hatch on the other.
function InheritedRow({ diff, ctx }: { diff: FieldDiff; ctx: RowContext }) {
    const added = diff.status === 'added';
    const missing = (
        <Hatch>
            {added
                ? t('compare.itemNotInVersion', { version: ctx.spec.from })
                : ctx.spec.to === 'draft'
                  ? t('compare.notInDraft')
                  : t('compare.itemNotInVersion', { version: ctx.spec.to })}
        </Hatch>
    );
    const value = hasValue(added ? (diff.after ?? null) : (diff.before ?? null)) ? (
        <DiffValue diff={diff} at={added ? 'after' : 'before'} lookups={ctx.lookups} code={ctx.code} dir={ctx.dir} />
    ) : (
        <p className="py-1.5 text-[13px] text-subtle italic">{t('compare.empty')}</p>
    );
    return (
        <div className="border-b border-dashed border-line py-2.5 last:border-b-0">
            <p className="mb-1.5 text-[13px] font-medium text-muted">{diff.field.label}</p>
            {ctx.wide ? (
                <div className={compareGridClass}>
                    <div className="min-w-0">{added ? missing : value}</div>
                    <div className="min-w-0">{added ? value : missing}</div>
                </div>
            ) : (
                value
            )}
        </div>
    );
}

// ListField is a group or blocks field: its label with how many changes
// it holds, then its items in the newer order, the removed ones where they
// were.
function ListField({ diff, ctx, top = false }: { diff: FieldDiff; ctx: RowContext; top?: boolean }) {
    const items = diff.items ?? [];
    const changed = items.filter((it) => it.changes > 0).length;
    const newer = items.filter((it) => it.status !== 'removed').length;
    const older = items.filter((it) => it.status !== 'added').length;
    const allOpen = items.every((it) => isOpen(ctx, it));
    return (
        <div>
            <div className="mb-2 flex min-h-7 flex-wrap items-center gap-x-2 gap-y-1">
                <span className={top ? 'text-[14px] font-medium' : 'text-[13px] font-medium'}>{diff.field.label}</span>
                {diff.changes > 0 && (
                    <StatusChip kind="changed">{t('compare.changeCount', { count: diff.changes })}</StatusChip>
                )}
                <span className="text-[13px] text-subtle">
                    {top
                        ? t(diff.field.kind === 'blocks' ? 'compare.inBlocks' : 'compare.inItems', {
                              n: changed,
                              count: items.length,
                          })
                        : t('compare.itemsCount', { count: newer, before: older, version: ctx.fromName })}
                </span>
                {top && items.length > 1 && (
                    <button
                        type="button"
                        onClick={() => items.forEach((it) => ctx.toggleItem(it.path.join('.'), !allOpen))}
                        className="ms-auto inline-flex h-7 items-center rounded-md px-2 text-[13px] text-muted hover:bg-hover hover:text-fg"
                    >
                        {allOpen ? t('items.collapseAll') : t('items.expandAll')}
                    </button>
                )}
            </div>
            <ol className="space-y-2">
                {items.map((it) => (
                    <ItemRow key={it.key} list={diff} item={it} ctx={ctx} />
                ))}
            </ol>
        </div>
    );
}

function isOpen(ctx: RowContext, item: ItemDiff): boolean {
    return ctx.openItems[item.path.join('.')] ?? (item.changes > 0 || restoredIn(ctx, item.path));
}

// restoredIn says whether a field restored while comparing is inside path:
// what holds it stays open, so the restored row stays where it was.
function restoredIn(ctx: RowContext, path: string[]): boolean {
    const prefix = `${path.join('.')}.`;
    return [...ctx.restored.keys()].some((k) => k.startsWith(prefix));
}

function ItemRow({ list, item, ctx }: { list: FieldDiff; item: ItemDiff; ctx: RowContext }) {
    const id = item.path.join('.');
    const open = isOpen(ctx, item);
    const field = list.field;
    const name = itemName(field, item.after ?? item.before, item.to ?? item.from ?? 0);
    const label = itemLabel(field, item, list.items);
    const own = ctx.changes.find((c) => c.id === id);
    const current = ctx.current === id;
    const inner = item.changes - (item.moved ? 1 : 0);
    const edge =
        item.status === 'added'
            ? 'border-s-success'
            : item.status === 'removed'
              ? 'border-s-danger'
              : inner > 0
                ? 'border-s-warning'
                : item.moved
                  ? 'border-s-fg'
                  : 'border-s-transparent';
    const action =
        own && ctx.mayRestore(item.path)
            ? own.kind === 'added'
                ? {
                      icon: RotateCcw,
                      label: t('compare.remove'),
                      name: t('compare.removeItem', { item: label, version: ctx.spec.from }),
                  }
                : own.kind === 'removed'
                  ? {
                        icon: RotateCcw,
                        label: t('compare.putBack'),
                        name: t('compare.putBackItem', { item: label, version: ctx.spec.from }),
                    }
                  : {
                        icon: RotateCcw,
                        label: t('compare.moveBack'),
                        name: t('compare.moveBackItem', {
                            item: label,
                            position: item.from ?? '',
                            version: ctx.spec.from,
                        }),
                    }
            : null;
    const body = item.fields;
    return (
        <li>
            <div
                data-change={own ? id : undefined}
                data-current={current || undefined}
                role={own ? 'group' : undefined}
                tabIndex={own ? -1 : undefined}
                aria-label={own ? rowLabel(ctx, own, label) : undefined}
                className={`scroll-my-32 rounded-lg border-s-[3px] bg-surface ring-1 ring-line focus:outline-none ${edge} ${current ? 'ring-2 ring-fg' : 'focus-visible:ring-2 focus-visible:ring-fg'}`}
            >
                <div className="flex min-h-10 flex-wrap items-center gap-x-2 gap-y-1 px-2 py-1">
                    <button
                        type="button"
                        aria-expanded={open}
                        onClick={() => ctx.toggleItem(id, !open)}
                        className="flex h-8 min-w-40 flex-1 items-center gap-2 rounded-md px-1 text-start hover:bg-hover"
                    >
                        <ChevronRight
                            className={`size-3.5 shrink-0 text-subtle transition-transform ${open ? 'rotate-90 rtl:-rotate-90' : ''}`}
                            aria-hidden
                        />
                        <span className="w-4 shrink-0 text-end text-[12px] text-subtle tabular-nums">
                            {item.status === 'removed' ? '−' : item.to}
                        </span>
                        {name.kind && <span className="shrink-0 text-[13px] font-medium">{name.kind}</span>}
                        <span
                            lang={ctx.code || undefined}
                            className={`min-w-0 truncate text-[13px] ${name.kind ? 'text-muted' : 'font-medium'}`}
                        >
                            {name.kind ? `· ${name.text}` : name.text}
                        </span>
                    </button>
                    <span className="flex shrink-0 items-center gap-1.5">
                        {item.status === 'added' && <StatusChip kind="added">{t('compare.status.added')}</StatusChip>}
                        {item.status === 'removed' && (
                            <>
                                <StatusChip kind="removed">
                                    {ctx.spec.to === 'draft'
                                        ? t('compare.removedInDraft')
                                        : t('compare.removedInVersion', { version: ctx.spec.to })}
                                </StatusChip>
                                <span className="text-[12px] text-subtle">
                                    {t('compare.wasAt', { position: item.from ?? '' })}
                                </span>
                            </>
                        )}
                        {item.moved && (
                            <>
                                <StatusChip kind="moved">
                                    {item.moved === 'up' ? t('compare.movedUp') : t('compare.movedDown')}
                                </StatusChip>
                                <span className="text-[12px] text-subtle">
                                    {t('compare.wasAt', { position: item.from ?? '' })}
                                </span>
                            </>
                        )}
                        {inner > 0 && item.status === 'changed' && (
                            <StatusChip kind="changed">{t('compare.changeCount', { count: inner })}</StatusChip>
                        )}
                        {item.changes === 0 && (
                            <span className="inline-flex items-center gap-1 text-[12px] text-subtle">
                                <Equal className="size-3" aria-hidden />
                                {t('compare.noChanges')}
                            </span>
                        )}
                        {action && own && (
                            <ActionButton
                                icon={action.icon}
                                label={action.label}
                                name={action.name}
                                disabled={ctx.busy}
                                onClick={() => ctx.restore(own)}
                            />
                        )}
                    </span>
                </div>
                {open && body.length > 0 && (
                    <div className="border-t border-line px-3 py-1 sm:px-4">
                        <Rows
                            diffs={body}
                            ctx={ctx}
                            foldable={item.status === 'changed' || restoredIn(ctx, item.path)}
                        />
                    </div>
                )}
            </div>
        </li>
    );
}

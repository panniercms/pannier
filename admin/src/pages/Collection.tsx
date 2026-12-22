import { Head, Link, router, usePage } from '@inertiajs/react';
import {
    CalendarRange,
    ChevronLeft,
    ChevronRight,
    Copy,
    FileQuestion,
    FileText,
    ListTree,
    Plus,
    SearchX,
    Table2,
    TriangleAlert,
    X,
} from 'lucide-react';
import { useEffect, useRef, useState } from 'react';

import { ActionDialog, actionItems, asks, buttonLabel, postAction } from '@/components/Actions';
import RecordTable, { ColumnPicker, SelectAllBanner, useColumns, type Selection } from '@/components/RecordTable';
import Studio from '@/components/Studio';
import TableFilters, { clearView } from '@/components/TableFilters';
import Timeline from '@/components/Timeline';
import TreeView from '@/components/TreeView';
import { useToast } from '@/components/Toasts';
import {
    Badge,
    Button,
    ConfirmDialog,
    Dialog,
    EmptyState,
    IconButton,
    Page,
    buttonClass,
    cardClass,
    compactSelectClass,
} from '@/components/ui';
import { useDelayedFlag, useReloading } from '@/lib/delayed';
import { display } from '@/lib/format';
import { formatNumber, t } from '@/lib/i18n';
import { visitView } from '@/lib/listView';
import { announce } from '@/lib/navigation';
import { xsrfToken } from '@/lib/media';
import { usePaths } from '@/lib/paths';
import { useViewOnly } from '@/lib/viewingAs';
import { useRovingFocus } from '@/lib/roving';
import { useListPresence } from '@/lib/presence';
import type { ActionMeta, CollectionMeta, PannierRecord, ListProps, SharedProps, Value, ViewKind } from '@/types';

// Collection is a collection's page: a table of its records, with search,
// filters, sorting, pages and bulk actions (docs/admin-layout.md). Its view
// lives in the URL, so it can be shared, and the document page keeps it
// for its previous, next and back.
//
// A single collection has no table: it opens its document, or the editor
// that creates it, so this page only shows when it does not exist yet and
// the user may not create it.
// MissingPagesButton is what the redirects' table header shows (ADR 0033):
// the log of missing pages, with the paths asked for in the last week.
interface MissingPagesButton {
    href: string;
    count: number;
}

export default function Collection({
    collection,
    list,
    missingPages,
}: {
    collection: CollectionMeta;
    list?: ListProps;
    missingPages?: MissingPagesButton;
}) {
    const { pannier } = usePage<SharedProps>().props;
    if (!list) {
        return (
            <>
                <Head title={t('app.pageTitle', { title: collection.label, site: pannier.name })} />
                <Page width="wide" title={collection.label}>
                    <div className={cardClass}>
                        <EmptyState
                            icon={FileText}
                            title={t('collection.notCreatedTitle', { label: collection.label })}
                        >
                            <p>{t('collection.notCreatedBody')}</p>
                        </EmptyState>
                    </div>
                </Page>
            </>
        );
    }
    return (
        <>
            <Head title={t('app.pageTitle', { title: collection.label, site: pannier.name })} />
            <Table key={collection.name} collection={collection} list={list} missingPages={missingPages} />
        </>
    );
}

Collection.layout = (page: React.ReactNode) => <Studio>{page}</Studio>;

type BulkAction = 'publish' | 'unpublish' | 'duplicate' | 'delete' | 'run';

interface BulkResult {
    action: BulkAction;
    done: number;
    unchanged: number;
    refused: { id: string; title: Value; reason: string }[];
}

function Table({
    collection,
    list,
    missingPages,
}: {
    collection: CollectionMeta;
    list: ListProps;
    missingPages?: MissingPagesButton;
}) {
    const paths = usePaths();
    const viewOnly = useViewOnly();
    const toast = useToast();
    const { page } = list;
    const presence = useListPresence(collection.name, list.presence);
    // A search, a filter, a sort or another page keeps the rows on view,
    // dimmed, until the new ones arrive.
    const reloading = useReloading('list');
    const stale = useDelayedFlag(reloading);
    const [columns, setColumns] = useColumns(collection);
    const [selection, setSelection] = useState<Selection>({ ids: new Set(), all: false });
    const [confirmDelete, setConfirmDelete] = useState(false);
    const [busy, setBusy] = useState(false);
    // The bulk actions are one Tab stop; the arrow keys move between them.
    const bulkBar = useRovingFocus<HTMLDivElement>();
    const [details, setDetails] = useState<BulkResult | null>(null);
    // The application's record actions (ADR 0050): the one asking in its
    // dialog, for one row's record or for the selection.
    const [asking, setAsking] = useState<{ action: ActionMeta; record: PannierRecord | null } | null>(null);

    // A new page, sort or filter starts with nothing selected.
    const view = `${page.offset}|${page.limit}|${page.total}|${page.data.map((r) => r.id).join(',')}`;
    useEffect(() => setSelection({ ids: new Set(), all: false }), [view]);

    // After a search or a filter, say how many records match: the rows
    // change out of sight of a screen reader, whose focus stays in the
    // search box or the filter (WCAG 4.1.3). Not on the first load.
    const query = `${list.search}|${JSON.stringify(list.filters ?? [])}|${(list.status ?? []).join(',')}`;
    const lastQuery = useRef(query);
    useEffect(() => {
        if (lastQuery.current === query) {
            return;
        }
        lastQuery.current = query;
        announce(
            page.total === 0
                ? t('table.noMatchBody', { label: collection.label.toLowerCase() })
                : t('table.resultCount', { count: page.total }),
        );
    }, [query, page.total, collection.label]);

    // When the bulk actions bar goes (after an action, or clearing the
    // selection from it), focus would fall to the page: it goes to the
    // checkbox that selects every row instead, or the page's heading
    // (WCAG 2.4.3).
    function focusTable() {
        requestAnimationFrame(() => {
            const active = document.activeElement;
            if (active && active !== document.body && !bulkBar.ref.current?.contains(active)) {
                return;
            }
            (
                document.querySelector<HTMLElement>('[data-select-all]') ??
                document.querySelector<HTMLElement>('main h1')
            )?.focus();
        });
    }

    const can = list.can;
    // View as is read-only (ADR 0043): nothing here creates or changes.
    const canCreate = list.canCreate && !viewOnly;
    const canPublish = !viewOnly && collection.drafts && can?.publish?.allowed;
    const canDelete = !viewOnly && can?.delete.allowed;
    // Duplicating makes new records, so it needs permission to create.
    const canDuplicate = collection.duplicable !== false && canCreate;
    const actions = viewOnly ? [] : (list.actions ?? []);
    const bulkActions = actions.filter((a) => a.bulk);
    const selectable = Boolean(canPublish || canDelete || canDuplicate || bulkActions.length > 0);
    const count = selection.all ? page.total : selection.ids.size;
    const filtered = list.search !== '' || (list.filters ?? []).length > 0 || (list.status ?? []).length > 0;
    const singular = collection.singular.toLowerCase();
    // A page tree (ADR 0040) shows its pages under their parents, unless the
    // editor chose the table; a search or a filter lists the matches flat.
    const [treeMode, setTreeMode] = useTreeMode(collection);
    const showTree = Boolean(collection.tree) && treeMode && !filtered;
    // Another view of the records (ADR 0050, section 4), part of the
    // address: the timeline shows the same records, searched and filtered
    // the same way, by date.
    const showTimeline = list.view === 'timeline' && Boolean(list.timeline && collection.timeline);
    const showTable = !showTree && !showTimeline;

    // run runs a bulk action on the selection, or on the records ids (a
    // row's menu).
    async function run(
        action: BulkAction,
        ids?: string[],
        extra: { run?: ActionMeta; input?: Record<string, Value> } = {},
    ) {
        setBusy(true);
        let result: BulkResult | null = null;
        let problem = '';
        try {
            const response = await fetch(paths.bulk(collection.name), {
                method: 'POST',
                headers: {
                    'Content-Type': 'application/json',
                    Accept: 'application/json',
                    'X-XSRF-TOKEN': xsrfToken(),
                },
                body: JSON.stringify({
                    ...(ids
                        ? { action, ids }
                        : selection.all
                          ? { action, all: true }
                          : { action, ids: [...selection.ids] }),
                    ...(extra.run ? { run: extra.run.id, input: extra.input ?? {} } : {}),
                }),
            });
            const data = (await response.json().catch(() => ({}))) as Partial<BulkResult> & { message?: string };
            if (response.ok) {
                result = data as BulkResult;
            } else {
                problem = data.message ?? t('table.bulkFailed');
            }
        } catch {
            problem = t('table.bulkFailed');
        }
        setBusy(false);
        setConfirmDelete(false);
        if (!result) {
            toast(problem, 'error');
            return;
        }
        if (!ids) {
            setSelection({ ids: new Set(), all: false });
        }
        router.reload({ only: ['list', 'collections'], onFinish: focusTable });
        const r = result;
        const parts: string[] = [];
        if (r.done > 0 || (r.unchanged === 0 && r.refused.length === 0)) {
            parts.push(
                r.action === 'run'
                    ? t('table.bulkDone.run', { count: r.done, action: extra.run ? buttonLabel(extra.run) : '' })
                    : t(`table.bulkDone.${r.action}`, { count: r.done }),
            );
        }
        if (r.unchanged > 0) {
            parts.push(
                t(`table.bulkUnchanged.${r.action === 'unpublish' ? 'unpublish' : 'publish'}`, { count: r.unchanged }),
            );
        }
        if (r.refused.length > 0) {
            parts.push(t('table.bulkRefused', { count: r.refused.length }));
        }
        toast(
            parts.join(' · '),
            r.refused.length > 0 && r.done === 0 ? 'error' : 'success',
            r.refused.length > 0 ? { label: t('table.bulkDetails'), onSelect: () => setDetails(r) } : undefined,
        );
    }

    // runOne runs an action on one row's record, from its menu, and says
    // what happened. It answers the form's errors, if any.
    async function runOne(action: ActionMeta, record: PannierRecord, input: Record<string, Value> = {}) {
        setBusy(true);
        const answer = await postAction(paths.runAction(collection.name, record.id, action.id), { input });
        setBusy(false);
        if (!answer.ok && answer.errors && action.fields.some((f) => answer.errors?.[f.name])) {
            return answer.errors;
        }
        setAsking(null);
        toast(answer.message, answer.ok ? 'success' : 'error');
        if (answer.ok) {
            router.reload({ only: ['list', 'collections'] });
        }
        return null;
    }
    // startAction runs an action, or asks first: on a row's record, or on
    // the selection when record is null.
    function startAction(action: ActionMeta, record: PannierRecord | null) {
        // A row asks when its record has a question (an action may ask for
        // some records only); a selection when the action may ask at all.
        const ask = record ? action.fields.length > 0 || !!list.actionConfirms?.[record.id]?.[action.id] : asks(action);
        if (ask) {
            setAsking({ action, record });
        } else if (record) {
            void runOne(action, record);
        } else {
            void run('run', undefined, { run: action });
        }
    }
    function rowItems(record: PannierRecord) {
        const applies = list.actionsFor?.[record.id] ?? [];
        const mine = actionItems(
            actions.filter((a) => applies.includes(a.id)),
            (a) => startAction(a, record),
            () => (busy ? t('actions.busy') : null),
        );
        const own = canDuplicate
            ? [
                  {
                      label: t('table.duplicate'),
                      icon: Copy,
                      disabled: busy,
                      onSelect: () => void run('duplicate', [record.id]),
                  },
              ]
            : [];
        return [...own, ...(own.length > 0 && mine.length > 0 ? (['separator'] as const) : []), ...mine];
    }

    const empty = page.total === 0;

    return (
        <Page
            width="wide"
            fill
            title={collection.label}
            count={formatNumber(page.total)}
            actions={
                (missingPages || canCreate) && (
                    <>
                        {missingPages && (
                            <Link href={missingPages.href} className={buttonClass('secondary')}>
                                <FileQuestion className="size-4" aria-hidden />
                                {t('missingPages.title')}
                                {missingPages.count > 0 && (
                                    <span aria-hidden>
                                        <Badge tone="neutral">{formatNumber(missingPages.count)}</Badge>
                                    </span>
                                )}
                                <span className="sr-only">
                                    {t('missingPages.recent', {
                                        count: missingPages.count,
                                        n: formatNumber(missingPages.count),
                                    })}
                                </span>
                            </Link>
                        )}
                        {canCreate && (
                            <Link href={paths.create(collection.name)} className={buttonClass('primary')}>
                                <Plus className="size-4" aria-hidden />
                                {t('collection.new', { singular })}
                            </Link>
                        )}
                    </>
                )
            }
        >
            {/* The card is as tall as its rows, up to the height left, and
                then scrolls inside, so the pages sit under the last row. */}
            <section
                aria-label={collection.label}
                className="relative -mx-4 flex min-h-0 flex-col bg-surface shadow-card sm:mx-0 sm:rounded-xl"
            >
                <TableFilters
                    collection={collection}
                    list={list}
                    end={
                        <>
                            {collection.tree && (
                                <ViewSwitch
                                    views={['tree', 'table']}
                                    current={treeMode && !filtered ? 'tree' : 'table'}
                                    disabled={filtered ? { tree: t('tree.viewFiltered') } : undefined}
                                    onChange={(v) => setTreeMode(v === 'tree')}
                                />
                            )}
                            {(collection.views ?? []).length > 1 && (
                                <ViewSwitch
                                    views={[...(collection.views ?? [])].reverse()}
                                    current={list.view ?? 'table'}
                                    onChange={(v) =>
                                        visitView((p) => {
                                            p.set('view', v === (collection.defaultView ?? 'table') ? '' : v);
                                            p.delete('from');
                                        })
                                    }
                                />
                            )}
                            {showTable && (
                                <ColumnPicker collection={collection} columns={columns} onChange={setColumns} />
                            )}
                        </>
                    }
                />
                {list.problems.length > 0 && (
                    <div
                        role="status"
                        className="flex items-start gap-2 border-b border-line bg-warning-soft px-3 py-2 text-[12px]"
                    >
                        <TriangleAlert className="mt-px size-3.5 shrink-0 text-warning" aria-hidden />
                        <p>
                            {t('table.problems')} {list.problems.join(' ')}
                        </p>
                    </div>
                )}
                {showTree && (
                    <TreeView
                        collection={collection}
                        canCreate={canCreate}
                        canUpdate={Boolean(list.can?.update.allowed)}
                    />
                )}
                {showTimeline && <Timeline collection={collection} list={list} />}
                {showTable && selectable && (
                    <SelectAllBanner
                        pageCount={page.data.length}
                        total={page.total}
                        selection={selection}
                        onSelect={setSelection}
                    />
                )}
                <p className="sr-only" aria-live="polite">
                    {stale ? t('table.loading', { label: collection.label.toLowerCase() }) : ''}
                </p>
                {!showTable ? null : empty ? (
                    <div className="min-h-0 overflow-y-auto">
                        {filtered ? (
                            <EmptyState icon={SearchX} title={t('table.noMatchTitle')}>
                                <p>{t('table.noMatchBody', { label: collection.label.toLowerCase() })}</p>
                                <Button
                                    tone="secondary"
                                    className="mt-4"
                                    onClick={() => visitView((p) => clearView(p))}
                                >
                                    {t('table.clearFilters')}
                                </Button>
                            </EmptyState>
                        ) : (
                            <EmptyState
                                icon={FileText}
                                title={t('table.emptyTitle', { label: collection.label.toLowerCase() })}
                            >
                                {canCreate ? (
                                    <Link
                                        href={paths.create(collection.name)}
                                        className={`${buttonClass('primary')} mt-4`}
                                    >
                                        <Plus className="size-4" aria-hidden />
                                        {t('table.createFirst', { singular })}
                                    </Link>
                                ) : (
                                    <p>{t('table.emptyBody')}</p>
                                )}
                            </EmptyState>
                        )}
                    </div>
                ) : (
                    <div
                        aria-busy={reloading || undefined}
                        className={`scrollbar-thin min-h-0 overflow-auto transition-opacity ${stale ? 'opacity-55' : ''}`}
                    >
                        <RecordTable
                            collection={collection}
                            list={list}
                            columns={columns}
                            selection={selection}
                            onSelect={setSelection}
                            selectable={selectable}
                            presence={presence}
                            rowActions={canDuplicate || actions.length > 0 ? rowItems : undefined}
                        />
                    </div>
                )}
                {!empty && showTable && <Pagination list={list} />}
            </section>
            {/* Under the card, not over its last rows: the card gives up the
                room when it is full, and a short table keeps every row
                reachable. */}
            {count > 0 && (
                <div className="flex shrink-0 justify-center pt-3">
                    <div
                        ref={bulkBar.ref}
                        role="toolbar"
                        aria-label={t('table.bulkActions')}
                        onKeyDown={bulkBar.onKeyDown}
                        onFocus={bulkBar.onFocus}
                        className="animate-pop flex items-center gap-1 rounded-lg bg-surface p-1 ps-3 shadow-pop"
                    >
                        <span className="pe-2 text-[13px] font-medium whitespace-nowrap tabular-nums">
                            {t('table.selected', { count })}
                        </span>
                        {canPublish && (
                            <>
                                <Button size="sm" tone="ghost" disabled={busy} onClick={() => void run('publish')}>
                                    {t('table.publish')}
                                </Button>
                                <Button size="sm" tone="ghost" disabled={busy} onClick={() => void run('unpublish')}>
                                    {t('table.unpublish')}
                                </Button>
                            </>
                        )}
                        {canDuplicate && (
                            <Button size="sm" tone="ghost" disabled={busy} onClick={() => void run('duplicate')}>
                                {t('table.duplicate')}
                            </Button>
                        )}
                        {/* The application's actions that take a selection
                            (ADR 0050), destructive ones after the rest. */}
                        {[
                            ...bulkActions.filter((a) => a.tone !== 'danger'),
                            ...bulkActions.filter((a) => a.tone === 'danger'),
                        ].map((a) => (
                            <Button
                                key={a.id}
                                size="sm"
                                tone="ghost"
                                className={a.tone === 'danger' ? 'text-danger hover:text-danger' : ''}
                                disabled={busy}
                                onClick={() => startAction(a, null)}
                            >
                                {a.label}
                            </Button>
                        ))}
                        {canDelete && (
                            <Button
                                size="sm"
                                tone="ghost"
                                className="text-danger hover:text-danger"
                                disabled={busy}
                                onClick={() => setConfirmDelete(true)}
                            >
                                {t('table.delete')}
                            </Button>
                        )}
                        <IconButton
                            icon={X}
                            label={t('table.clearSelection')}
                            onClick={() => {
                                setSelection({ ids: new Set(), all: false });
                                focusTable();
                            }}
                        />
                    </div>
                </div>
            )}
            <ConfirmDialog
                open={confirmDelete}
                onClose={() => setConfirmDelete(false)}
                onConfirm={() => void run('delete')}
                busy={busy}
                title={t('table.deleteTitle', { count })}
                confirm={t('table.deleteConfirm', { count })}
            >
                <p>{t('table.deleteBody', { count })}</p>
            </ConfirmDialog>
            <ActionDialog
                action={asking?.action ?? null}
                text={
                    asking
                        ? asking.record
                            ? (list.actionConfirms?.[asking.record.id]?.[asking.action.id] ?? '')
                            : t('actions.bulkConfirm', { count, action: buttonLabel(asking.action) })
                        : ''
                }
                onClose={() => setAsking(null)}
                onRun={async (input) => {
                    if (!asking) {
                        return null;
                    }
                    if (asking.record) {
                        return runOne(asking.action, asking.record, input);
                    }
                    const action = asking.action;
                    setAsking(null);
                    await run('run', undefined, { run: action, input });
                    return null;
                }}
            />
            <Dialog open={details !== null} onClose={() => setDetails(null)} title={t('table.refusedTitle')}>
                {details && <RefusedList result={details} onClose={() => setDetails(null)} />}
            </Dialog>
        </Page>
    );
}

// useTreeMode remembers, per collection, whether the editor looks at its
// tree or its table.
function useTreeMode(collection: CollectionMeta): [boolean, (tree: boolean) => void] {
    const key = `pannier.view.${collection.name}`;
    const [tree, setTree] = useState(() => {
        try {
            return window.localStorage.getItem(key) !== 'table';
        } catch {
            return true;
        }
    });
    return [
        tree,
        (next: boolean) => {
            setTree(next);
            try {
                window.localStorage.setItem(key, next ? 'tree' : 'table');
            } catch {
                // Private windows may refuse; the choice lasts the page.
            }
        },
    ];
}

// ViewSwitch chooses how a collection's page shows its records: a page
// tree's tree or its table (a search or a filter shows the table, so the
// tree cannot be chosen then), or the table and a view the collection
// declares, such as a timeline (ADR 0050).
type SwitchView = 'tree' | ViewKind;

const switchViews: Record<SwitchView, { icon: typeof Table2; label: () => string }> = {
    tree: { icon: ListTree, label: () => t('tree.viewTree') },
    table: { icon: Table2, label: () => t('tree.viewTable') },
    timeline: { icon: CalendarRange, label: () => t('timeline.viewTimeline') },
};

function ViewSwitch<V extends SwitchView>({
    views,
    current,
    disabled,
    onChange,
}: {
    views: V[];
    current: V;
    // The views that cannot be chosen now, with why.
    disabled?: Partial<Record<V, string>>;
    onChange: (view: V) => void;
}) {
    const item = (on: boolean) =>
        `inline-flex h-7 items-center gap-1.5 rounded-md px-2 text-[12px] font-medium transition-colors disabled:cursor-not-allowed disabled:opacity-50 ${
            on ? 'bg-accent-soft text-accent-text' : 'text-muted hover:bg-hover hover:text-fg'
        }`;
    return (
        <div role="group" aria-label={t('tree.view')} className="flex items-center gap-0.5">
            {views.map((v) => {
                const { icon: Icon, label } = switchViews[v];
                const why = disabled?.[v];
                return (
                    <button
                        key={v}
                        type="button"
                        aria-pressed={v === current}
                        disabled={Boolean(why)}
                        title={why}
                        onClick={() => onChange(v)}
                        className={item(v === current)}
                    >
                        <Icon className="size-4" aria-hidden />
                        <span className="hidden sm:inline">{label()}</span>
                        <span className="sr-only sm:hidden">{label()}</span>
                    </button>
                );
            })}
        </div>
    );
}

// RefusedList says which records a bulk action could not change, grouped
// by why.
function RefusedList({ result, onClose }: { result: BulkResult; onClose: () => void }) {
    const groups = new Map<string, BulkResult['refused']>();
    for (const r of result.refused) {
        groups.set(r.reason, [...(groups.get(r.reason) ?? []), r]);
    }
    return (
        <>
            <div className="space-y-3 p-5">
                <h2 className="text-[15px] font-semibold">{t('table.refusedTitle')}</h2>
                <div className="scrollbar-thin max-h-80 space-y-3 overflow-y-auto">
                    {[...groups].map(([reason, records]) => (
                        <div key={reason} className="space-y-1">
                            <p className="text-[13px] font-medium">{reason}</p>
                            <ul className="list-disc ps-5 text-[13px] text-muted">
                                {records.map((r) => (
                                    <li key={r.id}>{display(r.title) || t('common.untitled')}</li>
                                ))}
                            </ul>
                        </div>
                    ))}
                </div>
            </div>
            <div className="flex justify-end border-t border-line bg-raised px-5 py-3">
                <Button tone="secondary" onClick={onClose}>
                    {t('common.close')}
                </Button>
            </div>
        </>
    );
}

// Pagination: the range shown, the page size and page numbers.
function Pagination({ list }: { list: ListProps }) {
    const { page } = list;
    const pages = Math.max(1, Math.ceil(page.total / page.limit));
    const current = Math.floor(page.offset / page.limit) + 1;
    const go = (n: number) =>
        visitView((p) => p.set('offset', n > 1 ? String((n - 1) * page.limit) : ''), { keepPage: true });
    // 1 … 4 5 6 … 12: the first, the last and the current with its
    // neighbours.
    const numbers: (number | 'gap')[] = [];
    for (let n = 1; n <= pages; n++) {
        if (n === 1 || n === pages || Math.abs(n - current) <= 1) {
            numbers.push(n);
        } else if (numbers[numbers.length - 1] !== 'gap') {
            numbers.push('gap');
        }
    }
    return (
        <nav
            aria-label={t('list.pages')}
            className="flex h-11 shrink-0 items-center gap-3 border-t border-line px-3 text-[12px] text-muted"
        >
            <span className="tabular-nums">
                {t('list.range', {
                    from: formatNumber(page.offset + 1),
                    to: formatNumber(page.offset + page.data.length),
                    total: formatNumber(page.total),
                })}
            </span>
            <label className="hidden items-center gap-1.5 sm:flex">
                <span>{t('table.perPage')}</span>
                <select
                    value={page.limit}
                    onChange={(e) => visitView((p) => p.set('limit', e.target.value === '50' ? '' : e.target.value))}
                    className={`${compactSelectClass} text-[12px]`}
                >
                    {[25, 50, 100].map((n) => (
                        <option key={n} value={n}>
                            {n}
                        </option>
                    ))}
                </select>
            </label>
            <div className="flex-1" />
            {pages > 1 && (
                <div className="flex items-center gap-0.5">
                    <IconButton
                        icon={ChevronLeft}
                        label={t('list.previousPage')}
                        disabled={current === 1}
                        onClick={() => go(current - 1)}
                    />
                    {numbers.map((n, i) =>
                        n === 'gap' ? (
                            <span
                                key={`gap-${i}`}
                                className="hidden w-6 text-center text-subtle sm:inline-block"
                                aria-hidden
                            >
                                …
                            </span>
                        ) : (
                            <button
                                key={n}
                                type="button"
                                onClick={() => go(n)}
                                aria-current={n === current ? 'page' : undefined}
                                aria-label={t('table.page', { page: n })}
                                className={`hidden h-7 min-w-7 rounded-md px-1.5 tabular-nums sm:inline-block ${
                                    n === current
                                        ? 'bg-accent-soft font-medium text-accent-text'
                                        : 'hover:bg-hover hover:text-fg'
                                }`}
                            >
                                {formatNumber(n)}
                            </button>
                        ),
                    )}
                    <IconButton
                        icon={ChevronRight}
                        label={t('list.nextPage')}
                        disabled={current === pages}
                        onClick={() => go(current + 1)}
                    />
                </div>
            )}
        </nav>
    );
}

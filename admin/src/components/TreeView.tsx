import { Link, router } from '@inertiajs/react';
import {
    ChevronDown,
    ChevronRight,
    Copy,
    CopyPlus,
    Ellipsis,
    FilePlus,
    FileText,
    FolderInput,
    Lock,
    MoveRight,
} from 'lucide-react';
import { useCallback, useEffect, useId, useRef, useState, type DragEvent, type KeyboardEvent } from 'react';

import {
    Badge,
    Button,
    Dialog,
    EmptyState,
    IconButton,
    Menu,
    type MenuItem,
    Skeleton,
    SkeletonText,
    buttonClass,
} from '@/components/ui';
import { useDelayedFlag } from '@/lib/delayed';
import { inlineArrow, isRtl } from '@/lib/direction';
import { publishTone, statusLabel } from '@/lib/drafts';
import { display } from '@/lib/format';
import { formatNumber, t } from '@/lib/i18n';
import { localeQuery } from '@/lib/locales';
import { announce } from '@/lib/navigation';
import { usePaths } from '@/lib/paths';
import type { CollectionMeta, RelationOption, TreeNode } from '@/types';

import { RecordPicker } from './RecordPicker';

// TreeView shows a tree collection's pages under their parents (ADR 0040,
// docs/trees.md), as the WAI-ARIA tree pattern: one Tab stop, the arrow
// keys move and open, Enter opens a page's editor. The pages under a page
// load when it is opened. A page moves by dragging it onto another (or to
// the top level), and without a pointer (WCAG 2.5.7) with Alt+→ (into the
// page above it), Alt+← (out of its parent) or M, which opens the Move
// dialog with a parent picker. Pages under one parent are in order of
// title: a tree has no order of its own.
//
// A user who may open only their own pages (ADR 0043) sees a placeholder
// for a page they cannot open that has pages of theirs under it, so those
// keep their place: no title, address or status, no way to open it, move
// it or move a page into it, but it opens and closes like any other.

interface Level {
    nodes: TreeNode[];
    total: number;
}

// A row on view: a page, or the "show more" row of a parent.
interface Row {
    key: string;
    node?: TreeNode;
    // The parent's ID, "" at the top.
    parent: string;
    level: number;
    posinset: number;
    setsize: number;
}

const ROOT = '';

export default function TreeView({
    collection,
    canCreate,
    canUpdate,
}: {
    collection: CollectionMeta;
    canCreate: boolean;
    canUpdate: boolean;
}) {
    const paths = usePaths();
    const hintId = useId();
    const [levels, setLevels] = useState<Record<string, Level>>({});
    const [loading, setLoading] = useState<Set<string>>(new Set());
    const [expanded, setExpanded] = useState<Set<string>>(new Set());
    const [focused, setFocused] = useState<string | null>(null);
    const [dragging, setDragging] = useState<string | null>(null);
    const [dropOn, setDropOn] = useState<string | null>(null);
    const [moving, setMoving] = useState<TreeNode | null>(null);
    const [busy, setBusy] = useState(false);
    const [problem, setProblem] = useState('');
    const tree = useRef<HTMLUListElement>(null);
    // Which parent each loaded page sits under, for Left and moves.
    const parentOf = useRef<Record<string, string>>({});

    // usePaths gives new functions on every render; the loader keeps the
    // latest without changing, so the first load runs once.
    const pathsRef = useRef(paths);
    pathsRef.current = paths;
    const load = useCallback(
        async (parent: string, offset = 0) => {
            setLoading((l) => new Set(l).add(parent));
            try {
                const url = pathsRef.current.tree(collection.name, parent, offset);
                const locale = localeQuery();
                const response = await fetch(`${url}${url.includes('?') ? locale : locale.replace(/^&/, '?')}`, {
                    headers: { Accept: 'application/json' },
                });
                if (!response.ok) {
                    throw new Error(String(response.status));
                }
                const data = (await response.json()) as Level;
                for (const n of data.nodes) {
                    parentOf.current[n.id] = parent;
                }
                setLevels((all) => ({
                    ...all,
                    [parent]: {
                        nodes: offset > 0 ? [...(all[parent]?.nodes ?? []), ...data.nodes] : data.nodes,
                        total: data.total,
                    },
                }));
                setProblem('');
            } catch {
                setProblem(t('tree.loadFailed'));
            } finally {
                setLoading((l) => {
                    const next = new Set(l);
                    next.delete(parent);
                    return next;
                });
            }
        },
        [collection.name],
    );

    useEffect(() => {
        void load(ROOT);
    }, [load]);

    // The rows on view, top to bottom.
    const rows: Row[] = [];
    const walk = (parent: string, level: number) => {
        const l = levels[parent];
        if (!l) {
            return;
        }
        const more = l.total > l.nodes.length;
        const setsize = l.nodes.length + (more ? 1 : 0);
        l.nodes.forEach((node, i) => {
            rows.push({ key: node.id, node, parent, level, posinset: i + 1, setsize });
            if (expanded.has(node.id)) {
                walk(node.id, level + 1);
            }
        });
        if (more) {
            rows.push({ key: `more:${parent}`, parent, level, posinset: setsize, setsize });
        }
    };
    walk(ROOT, 1);

    // The row a person chose (focused or clicked), and the row Tab enters
    // the tree on: the chosen one, else the first. Nothing is chosen before
    // the person touches the tree, so the toolbar never names a page they
    // did not pick.
    const chosen = focused && rows.some((r) => r.key === focused) ? focused : null;
    const current = chosen ?? rows[0]?.key ?? null;
    const focusedNode = chosen ? (rows.find((r) => r.key === chosen)?.node ?? null) : null;
    // What the toolbar acts on: never a placeholder.
    const currentNode = focusedNode && !focusedNode.unreachable ? focusedNode : null;

    function focusRow(key: string | undefined) {
        if (!key) {
            return;
        }
        setFocused(key);
        requestAnimationFrame(() => document.getElementById(rowId(key))?.focus());
    }

    function rowId(key: string) {
        return `tree-${hintId}-${key.replace(/[^a-z0-9-]/gi, '_')}`;
    }

    function toggle(node: TreeNode, open: boolean) {
        setExpanded((e) => {
            const next = new Set(e);
            if (open) {
                next.add(node.id);
            } else {
                next.delete(node.id);
            }
            return next;
        });
        if (open && !levels[node.id]) {
            void load(node.id);
        }
    }

    // Is candidate the page id or one of the pages under it, as far as the
    // tree has loaded them?
    function within(candidate: string, id: string): boolean {
        for (let at: string | undefined = candidate; at; at = parentOf.current[at]) {
            if (at === id) {
                return true;
            }
        }
        return false;
    }

    function titleOf(node: TreeNode | null | undefined): string {
        if (node?.unreachable) {
            return t('tree.unreachable');
        }
        return display(node?.title ?? null) || t('common.untitled');
    }

    function findNode(id: string): TreeNode | undefined {
        for (const l of Object.values(levels)) {
            const n = l.nodes.find((x) => x.id === id);
            if (n) {
                return n;
            }
        }
        return undefined;
    }

    // move puts node under parent ("" for the top level), as a save of its
    // parent field; the server refuses a cycle, a tree too deep and a path
    // that is taken, and says why.
    function move(node: TreeNode, parent: string, onDone?: () => void) {
        const from = parentOf.current[node.id] ?? ROOT;
        if (from === parent) {
            onDone?.();
            return;
        }
        if (parent !== ROOT && findNode(parent)?.unreachable) {
            setProblem(t('tree.cannotMoveInto'));
            announce(t('tree.cannotMoveInto'));
            return;
        }
        router.post(
            paths.move(collection.name, node.id),
            { parent: parent || null },
            {
                preserveScroll: true,
                preserveState: true,
                onStart: () => setBusy(true),
                onFinish: () => setBusy(false),
                onSuccess: (page) => {
                    if ((page.props as { flash?: { error?: string } }).flash?.error) {
                        return;
                    }
                    parentOf.current[node.id] = parent;
                    // Out of its old place at once, so it never shows twice
                    // while both places reload.
                    setLevels((all) => {
                        const old = all[from];
                        return old
                            ? {
                                  ...all,
                                  [from]: { nodes: old.nodes.filter((n) => n.id !== node.id), total: old.total - 1 },
                              }
                            : all;
                    });
                    // The lists the two parents are in, for their counts.
                    const counts = new Set<string>();
                    for (const p of [from, parent]) {
                        if (p !== ROOT && parentOf.current[p] !== undefined) {
                            counts.add(parentOf.current[p] ?? ROOT);
                        }
                    }
                    counts.delete(from);
                    counts.delete(parent);
                    // Reload every list the move touched, then give the moved
                    // page focus: a list that finishes later re-draws its rows
                    // and would take focus away again (WCAG 2.4.3).
                    void Promise.all([...[...counts].map((p) => load(p)), load(from), load(parent)]).then(() => {
                        if (parent) {
                            setExpanded((e) => new Set(e).add(parent));
                        }
                        focusRow(node.id);
                    });
                    announce(
                        parent
                            ? t('tree.movedInto', { title: titleOf(node), parent: titleOf(findNode(parent)) })
                            : t('tree.movedTop', { title: titleOf(node) }),
                    );
                    onDone?.();
                },
                onError: (errors) => {
                    const message = Object.values(errors)[0] ?? t('tree.moveFailed');
                    setProblem(message);
                    announce(message);
                },
            },
        );
    }

    function onKeyDown(e: KeyboardEvent<HTMLLIElement>, row: Row) {
        if (e.target !== e.currentTarget) {
            return;
        }
        const at = rows.findIndex((r) => r.key === row.key);
        const node = row.node;
        // Right to left, the left arrow opens and goes in, the right one out.
        const key = inlineArrow(e.key, isRtl(e.currentTarget));
        const open = node ? expanded.has(node.id) : false;
        const handled = () => {
            e.preventDefault();
            e.stopPropagation();
        };
        if (e.altKey && node && canUpdate && (key === 'ArrowRight' || key === 'ArrowLeft')) {
            handled();
            if (node.unreachable) {
                return;
            }
            if (key === 'ArrowRight') {
                // Into the page above it, under the same parent.
                const siblings = levels[row.parent]?.nodes ?? [];
                const i = siblings.findIndex((n) => n.id === node.id);
                const above = siblings[i - 1];
                if (!above) {
                    announce(t('tree.noPageAbove', { title: titleOf(node) }));
                    return;
                }
                move(node, above.id);
            } else {
                if (row.parent === ROOT) {
                    announce(t('tree.atTop', { title: titleOf(node) }));
                    return;
                }
                move(node, parentOf.current[row.parent] ?? ROOT);
            }
            return;
        }
        switch (key) {
            case 'ArrowDown':
                handled();
                focusRow(rows[at + 1]?.key);
                break;
            case 'ArrowUp':
                handled();
                focusRow(rows[at - 1]?.key);
                break;
            case 'Home':
                handled();
                focusRow(rows[0]?.key);
                break;
            case 'End':
                handled();
                focusRow(rows[rows.length - 1]?.key);
                break;
            case 'ArrowRight':
                handled();
                if (node && node.children > 0) {
                    if (!open) {
                        toggle(node, true);
                    } else {
                        focusRow(rows[at + 1]?.key);
                    }
                }
                break;
            case 'ArrowLeft':
                handled();
                if (node && open) {
                    toggle(node, false);
                } else if (row.parent !== ROOT) {
                    focusRow(row.parent);
                }
                break;
            case 'Enter':
            case ' ':
                handled();
                if (node?.unreachable) {
                    // Nothing to open: it opens and closes instead.
                    if (node.children > 0) {
                        toggle(node, !open);
                    }
                } else if (node) {
                    router.visit(paths.document(collection.name, node.id));
                } else {
                    void load(row.parent, levels[row.parent]?.nodes.length ?? 0);
                }
                break;
            case 'm':
            case 'M':
                if (node && !node.unreachable && canUpdate && !e.metaKey && !e.ctrlKey) {
                    handled();
                    setMoving(node);
                }
                break;
        }
    }

    // Dragging a page onto another puts it inside; onto the top bar, at the
    // top level. A page cannot go inside itself or a page under it.
    function dragStart(e: DragEvent, node: TreeNode) {
        e.stopPropagation();
        e.dataTransfer.effectAllowed = 'move';
        e.dataTransfer.setData('text/plain', node.id);
        setDragging(node.id);
    }
    function dragOver(e: DragEvent, target: string) {
        if (!dragging || (target !== ROOT && (within(target, dragging) || findNode(target)?.unreachable))) {
            return;
        }
        e.preventDefault();
        e.stopPropagation();
        e.dataTransfer.dropEffect = 'move';
        setDropOn(target);
    }
    function drop(e: DragEvent, target: string) {
        e.preventDefault();
        e.stopPropagation();
        const node = dragging ? findNode(dragging) : undefined;
        setDragging(null);
        setDropOn(null);
        if (node && !(target !== ROOT && within(target, node.id))) {
            move(node, target);
        }
    }

    const rootLoading = loading.has(ROOT) && !levels[ROOT];
    const skeleton = useDelayedFlag(rootLoading);
    const root = levels[ROOT];

    if (root && root.total === 0) {
        return (
            <EmptyState icon={FileText} title={t('table.emptyTitle', { label: collection.label.toLowerCase() })}>
                {canCreate ? (
                    <Link href={paths.create(collection.name)} className={`${buttonClass('primary')} mt-4`}>
                        {t('table.createFirst', { singular: collection.singular.toLowerCase() })}
                    </Link>
                ) : (
                    <p>{t('table.emptyBody')}</p>
                )}
            </EmptyState>
        );
    }

    // The rows are one flat list of treeitems, each with its level, place
    // and set size, as the tree pattern allows: a page's name is its own
    // row's text, not its children's too.
    const renderRows = () =>
        rows.flatMap((row) => {
            const node = row.node;
            const isCurrent = row.key === current;
            const isChosen = row.key === chosen;
            if (!node) {
                const l = levels[row.parent];
                const left = (l?.total ?? 0) - (l?.nodes.length ?? 0);
                return [
                    <li
                        key={row.key}
                        id={rowId(row.key)}
                        role="treeitem"
                        aria-level={row.level}
                        aria-posinset={row.posinset}
                        aria-setsize={row.setsize}
                        aria-selected={false}
                        tabIndex={isCurrent ? 0 : -1}
                        onFocus={() => setFocused(row.key)}
                        onKeyDown={(e) => onKeyDown(e, row)}
                        className="outline-none [&:focus-visible>div]:ring-2 [&:focus-visible>div]:ring-accent [&:focus-visible>div]:ring-inset"
                    >
                        <div
                            className="flex h-9 items-center"
                            style={{ paddingInlineStart: `${(row.level - 1) * 20 + 36}px` }}
                        >
                            <button
                                type="button"
                                tabIndex={-1}
                                onClick={() => void load(row.parent, l?.nodes.length ?? 0)}
                                className="rounded px-1.5 text-[13px] text-accent-text hover:underline"
                            >
                                {t('tree.showMore', { count: left })}
                            </button>
                        </div>
                    </li>,
                ];
            }
            const open = expanded.has(node.id);
            const hasChildren = node.children > 0;
            const target = dropOn === node.id;
            const placeholder = !!node.unreachable;
            return [
                <li
                    key={row.key}
                    id={rowId(row.key)}
                    role="treeitem"
                    aria-level={row.level}
                    aria-posinset={row.posinset}
                    aria-setsize={row.setsize}
                    aria-expanded={hasChildren ? open : undefined}
                    aria-selected={isChosen}
                    aria-busy={loading.has(node.id) || undefined}
                    tabIndex={isCurrent ? 0 : -1}
                    draggable={canUpdate && !placeholder}
                    onDragStart={(e) => dragStart(e, node)}
                    onDragEnd={() => {
                        setDragging(null);
                        setDropOn(null);
                    }}
                    onFocus={(e) => {
                        if (e.target === e.currentTarget) {
                            setFocused(row.key);
                        }
                    }}
                    onKeyDown={(e) => onKeyDown(e, row)}
                    className="outline-none [&:focus-visible>div]:ring-2 [&:focus-visible>div]:ring-accent [&:focus-visible>div]:ring-inset"
                >
                    <div
                        onDragOver={(e) => dragOver(e, node.id)}
                        onDragLeave={() => setDropOn((d) => (d === node.id ? null : d))}
                        onDrop={(e) => drop(e, node.id)}
                        className={`group flex min-h-10 items-center gap-2 border-b border-line pe-2 ${
                            target ? 'bg-accent-soft' : isChosen ? 'bg-hover' : 'hover:bg-hover'
                        } ${dragging === node.id ? 'opacity-50' : ''}`}
                        style={{ paddingInlineStart: `${(row.level - 1) * 20 + 8}px` }}
                    >
                        <button
                            type="button"
                            tabIndex={-1}
                            aria-hidden="true"
                            disabled={!hasChildren}
                            onClick={() => toggle(node, !open)}
                            className="grid size-6 shrink-0 place-items-center rounded text-subtle hover:bg-hover hover:text-fg disabled:invisible"
                        >
                            {open ? <ChevronDown className="size-4" /> : <ChevronRight className="size-4" />}
                        </button>
                        {placeholder ? (
                            <span className="flex min-w-0 items-center gap-1.5 text-[13px] text-muted italic">
                                <Lock className="size-3.5 shrink-0" aria-hidden />
                                <span className="truncate">{titleOf(node)}</span>
                            </span>
                        ) : (
                            <Link
                                href={paths.document(collection.name, node.id)}
                                tabIndex={-1}
                                className="min-w-0 truncate text-[13px] font-medium hover:underline"
                            >
                                {titleOf(node)}
                            </Link>
                        )}
                        <span className="flex min-w-0 flex-1 items-center gap-2">
                            {placeholder ? (
                                <span className="min-w-0 truncate text-[12px] text-muted">
                                    {t('tree.unreachableHint')}
                                </span>
                            ) : (
                                <code className="hidden min-w-0 truncate font-mono text-[12px] text-muted sm:inline">
                                    {node.path ? <bdi dir="ltr">{node.path}</bdi> : t('tree.noPathShort')}
                                </code>
                            )}
                            {node.status && <Badge tone={publishTone(node.status)}>{statusLabel(node.status)}</Badge>}
                            {hasChildren && (
                                <span className="sr-only">{t('tree.childCount', { count: node.children })}</span>
                            )}
                        </span>
                        {loading.has(node.id) && <Skeleton width={48} height={10} radius="sm" />}
                        {canCreate && !placeholder && (
                            <Link
                                href={paths.createInside(collection.name, node.id)}
                                tabIndex={-1}
                                // Mouse only: the toolbar above offers it to everyone.
                                aria-hidden="true"
                                aria-label={t('tree.addInside', { title: titleOf(node) })}
                                title={t('tree.addInside', { title: titleOf(node) })}
                                className="grid size-7 shrink-0 place-items-center rounded-md text-muted opacity-0 group-hover:opacity-100 hover:bg-surface hover:text-fg focus:opacity-100"
                            >
                                <FilePlus className="size-4" aria-hidden />
                            </Link>
                        )}
                        {canUpdate && !placeholder && (
                            <IconButton
                                icon={FolderInput}
                                label={t('tree.moveLabel', { title: titleOf(node) })}
                                tabIndex={-1}
                                aria-hidden="true"
                                onClick={() => setMoving(node)}
                                className="opacity-0 group-hover:opacity-100 focus:opacity-100"
                            />
                        )}
                    </div>
                </li>,
                open && !levels[node.id] && (
                    <li key={`${row.key}:loading`} role="none" aria-hidden="true">
                        <TreeSkeleton level={row.level + 1} rows={Math.min(node.children, 3)} />
                    </li>
                ),
            ];
        });

    // The Duplicate menu's items, and every action in one menu for phones.
    const duplicateItems = (node: TreeNode): MenuItem[] => [
        {
            label: t('tree.duplicate'),
            icon: Copy,
            disabled: busy,
            onSelect: () => router.post(paths.duplicate(collection.name, node.id)),
        },
        {
            label: t('tree.duplicateSubpages'),
            icon: CopyPlus,
            disabled: busy || node.children === 0,
            hint: node.children === 0 ? t('tree.noSubpages') : undefined,
            onSelect: () => router.post(paths.duplicate(collection.name, node.id, true)),
        },
    ];
    const phoneActions = (node: TreeNode): MenuItem[] => [
        ...(canUpdate
            ? [{ label: t('tree.move'), icon: MoveRight, disabled: busy, onSelect: () => setMoving(node) }]
            : []),
        ...(canCreate
            ? [
                  {
                      label: t('tree.addInsideShort'),
                      icon: FilePlus,
                      onSelect: () => router.visit(paths.createInside(collection.name, node.id)),
                  },
              ]
            : []),
        // Without the hints: a phone's menu has no room beside the label.
        ...(canCreate && collection.duplicable !== false
            ? duplicateItems(node).map((item) => ({ ...item, hint: undefined }))
            : []),
    ];

    return (
        <div className="group/tree flex min-h-0 flex-col">
            {/* The bar keeps its height whether a page is chosen or not, so
                choosing one never moves the rows under the pointer. */}
            <div className="flex min-h-11 flex-wrap items-center gap-2 border-b border-line px-3 py-1.5">
                {!currentNode && (canUpdate || canCreate) && (
                    <p className="text-[12px] text-muted">{t('tree.chooseFirst')}</p>
                )}
                {currentNode && (
                    <>
                        {/* On a phone the actions are one menu, so a long
                            title never pushes them off the screen. */}
                        <div className="sm:hidden">
                            <Menu
                                label={t('tree.actionsFor', { title: titleOf(currentNode) })}
                                align="start"
                                items={phoneActions(currentNode)}
                                trigger={(props) => (
                                    <button type="button" {...props} className={buttonClass('ghost', 'sm')}>
                                        <Ellipsis className="size-4" aria-hidden />
                                        <span className="max-w-[14rem] truncate">
                                            {t('tree.actionsFor', { title: titleOf(currentNode) })}
                                        </span>
                                    </button>
                                )}
                            />
                        </div>
                        <div
                            role="toolbar"
                            aria-label={t('tree.actions')}
                            className="hidden min-w-0 items-center gap-1 sm:flex"
                        >
                            {canUpdate && (
                                <Button
                                    size="sm"
                                    tone="ghost"
                                    disabled={busy}
                                    onClick={() => setMoving(currentNode)}
                                    aria-keyshortcuts="M"
                                >
                                    <MoveRight className="size-4" aria-hidden />
                                    {t('tree.moveCurrent', { title: titleOf(currentNode) })}
                                </Button>
                            )}
                            {canCreate && (
                                <Link
                                    href={paths.createInside(collection.name, currentNode.id)}
                                    className={`${buttonClass('ghost', 'sm')}`}
                                >
                                    <FilePlus className="size-4" aria-hidden />
                                    {t('tree.addInsideCurrent', { title: titleOf(currentNode) })}
                                </Link>
                            )}
                            {canCreate && collection.duplicable !== false && (
                                // The copy opens in the editor, as from the editor's
                                // own Duplicate. With subpages, every page under it
                                // is copied too, under the new copy.
                                <Menu
                                    label={t('tree.duplicateCurrent', { title: titleOf(currentNode) })}
                                    align="start"
                                    items={duplicateItems(currentNode)}
                                    trigger={(props) => (
                                        <button type="button" {...props} className={buttonClass('ghost', 'sm')}>
                                            <Copy className="size-4" aria-hidden />
                                            {t('tree.duplicateCurrent', { title: titleOf(currentNode) })}
                                            <ChevronDown className="size-3.5" aria-hidden />
                                        </button>
                                    )}
                                />
                            )}
                        </div>
                    </>
                )}
            </div>
            {dragging && (
                <div
                    onDragOver={(e) => dragOver(e, ROOT)}
                    onDragLeave={() => setDropOn((d) => (d === ROOT ? null : d))}
                    onDrop={(e) => drop(e, ROOT)}
                    className={`border-b border-dashed border-line px-3 py-2 text-center text-[12px] text-muted ${
                        dropOn === ROOT ? 'bg-accent-soft text-accent-text' : ''
                    }`}
                >
                    {t('tree.dropTop')}
                </div>
            )}
            {problem && (
                <p role="alert" className="border-b border-line bg-danger-soft px-3 py-2 text-[13px] text-danger">
                    {problem}
                </p>
            )}
            <div className="scrollbar-thin min-h-0 overflow-auto">
                {skeleton && !root && <TreeSkeleton level={1} rows={6} />}
                {root && (
                    <ul
                        ref={tree}
                        role="tree"
                        aria-label={collection.label}
                        aria-describedby={hintId}
                        aria-busy={loading.size > 0 || busy || undefined}
                    >
                        {renderRows()}
                    </ul>
                )}
            </div>
            {root && (
                <div className="flex min-h-11 shrink-0 flex-wrap items-center gap-x-4 gap-y-1 border-t border-line px-3 py-2 text-[12px] text-muted">
                    <p>{t('tree.topCount', { count: root.total, shown: formatNumber(root.total) })}</p>
                    {/* The keys, for a keyboard in the tree: read with it by
                        screen readers (aria-describedby), shown only while the
                        tree has focus and never on a touch screen. Under the
                        rows, so showing them moves nothing under the pointer. */}
                    <p
                        id={hintId}
                        className="sr-only ms-auto pointer-fine:group-has-[[role=tree]:focus-within]/tree:not-sr-only"
                    >
                        {canUpdate ? t('tree.keyboardHelp') : t('tree.keyboardHelpRead')}
                    </p>
                </div>
            )}
            {moving && (
                <MoveDialog
                    collection={collection}
                    node={moving}
                    busy={busy}
                    problem={problem}
                    exclude={Object.keys(parentOf.current).filter((id) => within(id, moving.id))}
                    options={Object.values(levels).flatMap((l) =>
                        l.nodes.filter((n) => !n.unreachable).map((n) => ({ id: n.id, title: display(n.title) })),
                    )}
                    onClose={() => {
                        setMoving(null);
                        setProblem('');
                        focusRow(moving.id);
                    }}
                    onMove={(parent) => move(moving, parent, () => setMoving(null))}
                />
            )}
        </div>
    );
}

// TreeSkeleton has the shape of a few rows of pages while they load.
function TreeSkeleton({ level, rows }: { level: number; rows: number }) {
    return (
        <div aria-hidden="true">
            {Array.from({ length: Math.max(rows, 1) }, (_, i) => (
                <div
                    key={i}
                    className="flex h-10 items-center gap-2 border-b border-line"
                    style={{ paddingInlineStart: `${(level - 1) * 20 + 40}px` }}
                >
                    <SkeletonText className="text-[13px]" width={`${30 + ((i * 17) % 30)}%`} />
                </div>
            ))}
        </div>
    );
}

// MoveDialog moves a page without dragging: to the top level, or inside a
// page chosen by search. The page and those under it cannot be chosen.
function MoveDialog({
    collection,
    node,
    busy,
    problem,
    exclude,
    options,
    onClose,
    onMove,
}: {
    collection: CollectionMeta;
    node: TreeNode;
    busy: boolean;
    problem: string;
    exclude: string[];
    // The pages the tree has loaded, which the picker offers first.
    options: RelationOption[];
    onClose: () => void;
    onMove: (parent: string) => void;
}) {
    const id = useId();
    const [where, setWhere] = useState<'top' | 'inside'>('inside');
    const [parent, setParent] = useState('');
    const [parentTitle, setParentTitle] = useState<string | null>(null);
    const title = display(node.title) || t('common.untitled');
    const heading = t('tree.moveTitle', { title });
    const canMove = where === 'top' || parent !== '';
    return (
        <Dialog open onClose={onClose} title={heading} className="max-w-lg">
            <form
                onSubmit={(e) => {
                    e.preventDefault();
                    if (canMove) {
                        onMove(where === 'top' ? '' : parent);
                    }
                }}
            >
                <div className="space-y-3 p-5">
                    <h2 className="text-[15px] font-semibold">{heading}</h2>
                    <p className="text-[13px] text-muted">{t('tree.moveBody')}</p>
                    <fieldset className="space-y-2">
                        <legend className="sr-only">{t('tree.moveWhere')}</legend>
                        <label className="flex items-center gap-2 text-[13px]">
                            <input
                                type="radio"
                                name={`${id}-where`}
                                checked={where === 'inside'}
                                onChange={() => setWhere('inside')}
                                className="size-4 accent-[var(--accent)]"
                            />
                            {t('tree.moveInside')}
                        </label>
                        {where === 'inside' && (
                            <div className="ps-6">
                                <span id={`${id}-picker-label`} className="sr-only">
                                    {t('tree.parentLabel')}
                                </span>
                                <RecordPicker
                                    id={`${id}-picker`}
                                    target={collection.name}
                                    label={t('tree.parentLabel')}
                                    value={parent}
                                    title={parentTitle}
                                    initial={options}
                                    required
                                    disabled={busy}
                                    exclude={[node.id, ...exclude]}
                                    describedBy={problem ? `${id}-problem` : undefined}
                                    invalid={!!problem}
                                    onChange={(next, option) => {
                                        setParent(next ?? '');
                                        setParentTitle(option ? (display(option.title) ?? null) : null);
                                    }}
                                />
                            </div>
                        )}
                        <label className="flex items-center gap-2 text-[13px]">
                            <input
                                type="radio"
                                name={`${id}-where`}
                                checked={where === 'top'}
                                onChange={() => setWhere('top')}
                                className="size-4 accent-[var(--accent)]"
                            />
                            {t('tree.moveTop')}
                        </label>
                    </fieldset>
                    {problem && (
                        <p id={`${id}-problem`} role="alert" className="text-[13px] text-danger">
                            {problem}
                        </p>
                    )}
                </div>
                <div className="flex justify-end gap-2 border-t border-line bg-raised px-5 py-3">
                    <Button tone="secondary" type="button" onClick={onClose} disabled={busy}>
                        {t('common.cancel')}
                    </Button>
                    <Button type="submit" disabled={busy || !canMove}>
                        {t('tree.moveConfirm')}
                    </Button>
                </div>
            </form>
        </Dialog>
    );
}

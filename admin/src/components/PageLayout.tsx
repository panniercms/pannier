import {
    ArrowDown,
    ArrowLeft,
    ArrowUp,
    ChevronLeft,
    ChevronRight,
    Copy,
    Ellipsis,
    GripVertical,
    PanelLeftClose,
    PanelLeftOpen,
    Plus,
    Settings2,
    Trash2,
} from 'lucide-react';
import { useEffect, useRef, useState, type DragEvent, type KeyboardEvent, type ReactNode } from 'react';

import { dropIndex, duplicateItem, insertItem, moveItem, nearLimit, newItem, removeItem } from '@/lib/blocks';
import { t } from '@/lib/i18n';
import type { BlockMeta, DocumentProps, FieldMeta, ListItem } from '@/types';

import { BlockChooser } from './BlockPicker';
import { itemSummary } from './ListInput';
import { useToast } from './Toasts';
import { IconButton, Menu, buttonClass } from './ui';

// The edit pane of a page in Preview (ADR 0032, phase 3 and the note of
// 2026-12-15). For a record whose main content is one blocks field
// (schema.PageLayout), Preview shows, beside the page, an outline of the
// blocks; choosing one shows its fields instead ("drilling in"), with a
// way back and "‹ 1 of 5 ›" to step through the blocks, and "Page settings"
// shows the page's other fields. It is the same form: the outline changes
// the field's value as the blocks input would, and the save bar, change
// marks, errors and publishing are the editor's own.

// The ids the editor moves focus with.
export const outlineItemId = (key: string) => `page-outline-${key}`;
export const outlineSettingsId = 'page-outline-settings';
export const inspectorHeadingId = 'page-inspector-heading';

export function focusOutline(key: string | null) {
    window.document.getElementById(key ? outlineItemId(key) : outlineSettingsId)?.focus();
}

export interface OutlineProps {
    field: FieldMeta;
    items: ListItem[];
    // The items as last saved, by key; null for a new record.
    saved: Map<string, ListItem> | null;
    selected: string | null;
    // Selects a block, or the page settings with null; focus goes to the
    // fields unless moveFocus is false.
    onSelect: (key: string | null, moveFocus?: boolean) => void;
    // Selects a block that was just added, with the cursor in its first
    // field.
    onAdded: (key: string) => void;
    onChange: (items: ListItem[]) => void;
    // How many errors and browser-only problems an item has, and the page
    // settings.
    problems: (item: ListItem, i: number) => number;
    settingsProblems: number;
    settingsChanged: boolean;
    // An error about the list as a whole, such as too few blocks.
    error?: string;
    disabled: boolean;
    document?: DocumentProps;
    // Buttons beside the outline's heading, such as folding the pane.
    actions?: ReactNode;
}

// Outline lists the page's blocks: their type and what they say. A block's
// button selects it; Alt+↑ and Alt+↓ on it, or its grip, move it; its menu
// moves, duplicates and removes it; the button before it adds a block
// there, with the blocks input's chooser.
export function Outline({
    field,
    items,
    saved,
    selected,
    onSelect,
    onAdded,
    onChange,
    problems,
    settingsProblems,
    settingsChanged,
    error,
    disabled,
    document,
    actions,
}: OutlineProps) {
    const toast = useToast();
    const blocks = field.blocks ?? [];
    const max = field.maxItems ?? 100;
    const atMax = items.length >= max;
    const [announcement, setAnnouncement] = useState('');
    const [drag, setDrag] = useState<{ key: string; to: number | null } | null>(null);
    const [armed, setArmed] = useState<string | null>(null);
    const latest = useRef({ items, onChange });
    latest.current = { items, onChange };
    // Focus to move once the outline has drawn its new state.
    const focusNext = useRef<string | null>(null);
    useEffect(() => {
        const id = focusNext.current;
        focusNext.current = null;
        if (id) {
            window.document.getElementById(id)?.focus();
        }
    });

    const blockOf = (item: ListItem): BlockMeta | undefined => blocks.find((b) => b.name === item._type);
    const kindOf = (item: ListItem) => blockOf(item)?.label ?? item._type ?? t('items.kindBlock');
    const nameOf = (item: ListItem, i: number) => t('items.name', { kind: kindOf(item), number: i + 1 });
    const chooserLabel = t('items.blocksFor', { label: field.label.toLowerCase() });

    function move(from: number, to: number) {
        const item = items[from];
        const next = moveItem(items, from, to);
        if (!item || next === items) {
            return;
        }
        onChange(next);
        setAnnouncement(t('items.moved', { kind: kindOf(item), position: to + 1, total: items.length }));
        focusNext.current = outlineItemId(item._key);
    }

    function insert(at: number, block: BlockMeta) {
        if (atMax) {
            return;
        }
        const item = newItem(
            [],
            items.map((it) => it._key),
            block,
        );
        onChange(insertItem(items, at, item));
        setAnnouncement(t('layout.added', { kind: block.label, position: at + 1 }));
        onAdded(item._key);
    }

    function duplicate(i: number) {
        if (atMax) {
            return;
        }
        const { items: next, copy } = duplicateItem(items, i);
        const item = items[i];
        if (!copy || !item) {
            return;
        }
        onChange(next);
        setAnnouncement(t('items.duplicated', { kind: kindOf(item), position: i + 2 }));
        focusNext.current = outlineItemId(copy._key);
    }

    function remove(i: number) {
        const item = items[i];
        if (!item) {
            return;
        }
        const name = nameOf(item, i);
        const after = items[i + 1] ?? items[i - 1] ?? null;
        onChange(removeItem(items, i));
        // The selection moves to a neighbour; the cursor stays in the
        // outline.
        if (selected === item._key) {
            onSelect(after?._key ?? null, false);
        }
        focusNext.current = after ? outlineItemId(after._key) : outlineSettingsId;
        toast(t('items.removed', { name: name.toLowerCase(), field: field.label.toLowerCase() }), 'success', {
            label: t('common.undo'),
            undo: true,
            onSelect: () => {
                const now = latest.current.items;
                if (now.some((it) => it._key === item._key)) {
                    return;
                }
                latest.current.onChange(insertItem(now, i, item));
                setAnnouncement(t('items.restored', { name: name.toLowerCase(), field: field.label.toLowerCase() }));
                focusNext.current = outlineItemId(item._key);
            },
        });
    }

    function onItemKey(e: KeyboardEvent, i: number) {
        if (disabled || !e.altKey || (e.key !== 'ArrowUp' && e.key !== 'ArrowDown')) {
            return;
        }
        e.preventDefault();
        e.stopPropagation();
        move(i, e.key === 'ArrowUp' ? i - 1 : i + 1);
    }

    function onDragOver(e: DragEvent, i: number) {
        if (!drag) {
            return;
        }
        e.preventDefault();
        e.dataTransfer.dropEffect = 'move';
        const box = e.currentTarget.getBoundingClientRect();
        const to = e.clientY > box.top + box.height / 2 ? i + 1 : i;
        if (drag.to !== to) {
            setDrag({ ...drag, to });
        }
    }

    function onDrop(e: DragEvent) {
        if (!drag) {
            return;
        }
        e.preventDefault();
        const from = items.findIndex((it) => it._key === drag.key);
        if (from >= 0 && drag.to !== null) {
            move(from, dropIndex(from, drag.to));
        }
        setDrag(null);
        setArmed(null);
    }

    const chooserTrigger =
        (label: string, compact: boolean) =>
        (props: { onClick: () => void; 'aria-expanded': boolean; 'aria-haspopup': 'dialog' | 'menu'; id: string }) =>
            compact ? (
                <button
                    type="button"
                    {...props}
                    aria-label={label}
                    title={atMax ? t('items.listFull') : label}
                    disabled={atMax}
                    // 24 px tall to point at, over the 8 px between two
                    // entries and their edges.
                    className="group/insert absolute inset-x-0 -top-2 z-[1] flex h-6 items-center justify-center rounded key-visible:outline-2 key-visible:outline-accent disabled:cursor-not-allowed"
                >
                    <span
                        aria-hidden
                        className="absolute inset-x-2 top-1/2 h-px bg-accent opacity-0 group-hover/insert:opacity-100 group-focus-visible/insert:opacity-100"
                    />
                    <span
                        aria-hidden
                        className="relative grid size-4 place-items-center rounded-full bg-accent text-accent-fg opacity-0 group-hover/insert:opacity-100 group-focus-visible/insert:opacity-100 group-disabled/insert:hidden [@media(hover:none)]:opacity-100"
                    >
                        <Plus className="size-3" />
                    </span>
                </button>
            ) : (
                <button
                    type="button"
                    {...props}
                    disabled={atMax}
                    title={atMax ? t('items.listFull') : undefined}
                    className="inline-flex h-8 items-center gap-1.5 rounded-md px-2.5 text-[13px] font-medium text-muted ring-1 ring-line-field hover:bg-hover hover:text-fg disabled:cursor-not-allowed disabled:opacity-40"
                >
                    <Plus className="size-4" aria-hidden />
                    {label}
                </button>
            );

    return (
        // As tall as its entries, up to the pane's height: then the entries
        // scroll and "Add block" stays in view under them.
        <section
            aria-labelledby="page-outline-heading"
            className="flex max-h-full min-h-0 flex-col rounded-xl bg-surface p-2 shadow-card"
        >
            <div className="flex shrink-0 items-center gap-1 ps-2 pb-1">
                <h2 id="page-outline-heading" className="min-w-0 flex-1 pt-1 pb-1 text-[12px] font-medium text-muted">
                    {t('layout.outline')}
                </h2>
                {actions}
            </div>
            <button
                id={outlineSettingsId}
                type="button"
                aria-current={selected === null ? 'true' : undefined}
                onClick={() => onSelect(null)}
                className={`flex h-9 w-full shrink-0 items-center gap-2 rounded-md px-2 text-start text-[13px] ${
                    selected === null ? 'bg-accent-soft font-medium text-accent-text' : 'text-fg hover:bg-hover'
                }`}
            >
                <Settings2 className="size-4 shrink-0 opacity-70" aria-hidden />
                <span className="min-w-0 flex-1 truncate">{t('layout.pageSettings')}</span>
                <Marks changed={settingsChanged ? 'changed' : null} problems={settingsProblems} />
            </button>
            <div className="mt-2 flex min-h-0 shrink flex-col border-t border-line pt-2">
                <p id="page-outline-blocks" className="shrink-0 px-2 pb-1 text-[12px] font-medium text-muted">
                    {field.label}
                </p>
                {items.length === 0 ? (
                    <p className="px-2 py-1 text-[13px] text-subtle">{t('layout.noBlocks')}</p>
                ) : (
                    <ol
                        aria-labelledby="page-outline-blocks"
                        className="scrollbar-thin min-h-0 shrink overflow-y-auto pt-2"
                    >
                        {items.map((item, i) => {
                            const name = nameOf(item, i);
                            const savedItem = saved?.get(item._key);
                            const state = !saved
                                ? null
                                : !savedItem
                                  ? 'new'
                                  : sameItem(item, savedItem)
                                    ? null
                                    : 'changed';
                            const count = problems(item, i);
                            const block = blockOf(item);
                            const text = itemSummary(block?.fields ?? [], item, field.name, document);
                            const isSelected = selected === item._key;
                            return (
                                <li
                                    key={item._key}
                                    className="relative"
                                    onDragOver={(e) => onDragOver(e, i)}
                                    onDrop={onDrop}
                                >
                                    {!disabled && (
                                        <BlockChooser
                                            label={chooserLabel}
                                            blocks={blocks}
                                            onPick={(b) => insert(i, b)}
                                            trigger={chooserTrigger(t('layout.insertBefore', { name }), true)}
                                        />
                                    )}
                                    {drag && drag.to === i && <DropLine at="top" />}
                                    {drag && drag.to === items.length && i === items.length - 1 && (
                                        <DropLine at="bottom" />
                                    )}
                                    <div
                                        draggable={!disabled && armed === item._key}
                                        onDragStart={(e) => {
                                            e.dataTransfer.effectAllowed = 'move';
                                            e.dataTransfer.setData('text/plain', name);
                                            setDrag({ key: item._key, to: null });
                                        }}
                                        onDragEnd={() => {
                                            setDrag(null);
                                            setArmed(null);
                                        }}
                                        className={`group mt-2 flex items-center gap-0.5 rounded-md ${
                                            isSelected ? 'bg-accent-soft' : 'hover:bg-hover'
                                        } ${count > 0 ? 'ring-1 ring-danger' : ''} ${drag?.key === item._key ? 'opacity-50' : ''}`}
                                    >
                                        {!disabled && (
                                            <span
                                                aria-hidden="true"
                                                title={t('items.dragToMove')}
                                                onPointerDown={() => setArmed(item._key)}
                                                onPointerUp={() => setArmed(null)}
                                                className="grid h-8 w-4 shrink-0 cursor-grab place-items-center text-subtle hover:text-fg active:cursor-grabbing"
                                            >
                                                <GripVertical className="size-3.5" />
                                            </span>
                                        )}
                                        <button
                                            id={outlineItemId(item._key)}
                                            type="button"
                                            aria-current={isSelected ? 'true' : undefined}
                                            aria-keyshortcuts={disabled ? undefined : 'Alt+ArrowUp Alt+ArrowDown'}
                                            title={disabled ? undefined : t('items.altArrowsMove')}
                                            onClick={() => onSelect(item._key)}
                                            onKeyDown={(e) => onItemKey(e, i)}
                                            className={`flex min-h-10 min-w-0 flex-1 items-center gap-2 rounded-md py-0.5 text-start ${
                                                disabled ? 'px-2' : 'pe-1'
                                            }`}
                                        >
                                            <span className="w-4 shrink-0 text-end text-[12px] text-subtle tabular-nums">
                                                {i + 1}
                                            </span>
                                            <span className="min-w-0 flex-1">
                                                <span
                                                    className={`block truncate text-[13px] leading-[18px] ${
                                                        isSelected
                                                            ? 'font-semibold text-accent-text'
                                                            : 'font-medium text-fg'
                                                    }`}
                                                >
                                                    {kindOf(item)}
                                                </span>
                                                <span className="block truncate text-[12px] leading-4 text-muted">
                                                    {text || t('items.empty')}
                                                </span>
                                            </span>
                                            <Marks changed={state} problems={count} />
                                        </button>
                                        {!disabled && (
                                            <Menu
                                                label={t('layout.actionsFor', { name })}
                                                items={[
                                                    {
                                                        label: t('items.moveUp', { name: name.toLowerCase() }),
                                                        icon: ArrowUp,
                                                        disabled: i === 0,
                                                        onSelect: () => move(i, i - 1),
                                                    },
                                                    {
                                                        label: t('items.moveDown', { name: name.toLowerCase() }),
                                                        icon: ArrowDown,
                                                        disabled: i === items.length - 1,
                                                        onSelect: () => move(i, i + 1),
                                                    },
                                                    {
                                                        label: t('items.duplicate', { name: name.toLowerCase() }),
                                                        icon: Copy,
                                                        disabled: atMax,
                                                        hint: atMax ? t('items.listFull') : undefined,
                                                        onSelect: () => duplicate(i),
                                                    },
                                                    'separator',
                                                    {
                                                        label: t('items.remove', { name: name.toLowerCase() }),
                                                        icon: Trash2,
                                                        danger: true,
                                                        onSelect: () => remove(i),
                                                    },
                                                ]}
                                                trigger={(props) => (
                                                    <button
                                                        type="button"
                                                        {...props}
                                                        aria-label={t('layout.actionsFor', { name })}
                                                        title={t('layout.actionsFor', { name })}
                                                        className="grid size-7 shrink-0 place-items-center rounded text-subtle opacity-0 group-focus-within:opacity-100 group-hover:opacity-100 hover:bg-hover hover:text-fg focus-visible:opacity-100 aria-expanded:opacity-100 [@media(hover:none)]:opacity-100"
                                                    >
                                                        <Ellipsis className="size-4" aria-hidden />
                                                    </button>
                                                )}
                                            />
                                        )}
                                    </div>
                                </li>
                            );
                        })}
                    </ol>
                )}
                {!disabled && (
                    <div className="mt-1 flex shrink-0 flex-wrap items-center gap-x-2 gap-y-1 border-t border-line px-1 pt-2">
                        <BlockChooser
                            label={chooserLabel}
                            blocks={blocks}
                            onPick={(b) => insert(items.length, b)}
                            trigger={chooserTrigger(t('items.addTo', { label: field.label.toLowerCase() }), false)}
                        />
                        {/* The count only near the limit, where it helps. */}
                        {nearLimit(items.length, max) && (
                            <span className="text-[12px] text-subtle tabular-nums">
                                {t('items.countOf', { count: items.length, max })}
                            </span>
                        )}
                    </div>
                )}
                {error && <p className="mt-2 px-2 text-[13px] text-danger">{error}</p>}
            </div>
            <p className="sr-only" aria-live="polite">
                {announcement}
            </p>
        </section>
    );
}

function sameItem(a: ListItem, b: ListItem): boolean {
    return JSON.stringify(a) === JSON.stringify(b);
}

// Marks says an entry changed since the last save and how many problems
// it has, in words for a screen reader.
function Marks({ changed, problems }: { changed: 'new' | 'changed' | null; problems: number }) {
    return (
        <>
            {changed && (
                <span
                    className="size-1.5 shrink-0 rounded-full bg-accent"
                    title={t(changed === 'new' ? 'items.stateNewTitle' : 'items.stateChangedTitle')}
                >
                    <span className="sr-only">{t(changed === 'new' ? 'items.stateNew' : 'items.stateChanged')}</span>
                </span>
            )}
            {problems > 0 && (
                <span className="shrink-0 rounded-full bg-danger-soft px-1.5 text-[11px] font-medium text-danger tabular-nums">
                    {t('items.problems', { count: problems })}
                </span>
            )}
        </>
    );
}

function DropLine({ at }: { at: 'top' | 'bottom' }) {
    return (
        <span
            aria-hidden="true"
            className={`pointer-events-none absolute inset-x-0 h-0.5 rounded-full bg-accent ${at === 'top' ? 'top-[3px]' : '-bottom-[2px]'}`}
        />
    );
}

// Inspector is one entry of the outline, drilled into: the selected
// block's fields, or the page settings. Its heading takes the cursor when
// the entry is chosen; "Outline" goes back, and for a block "‹ 1 of 5 ›"
// steps to the one before or after. In Focus's drawer it is bare: the
// drawer has its own heading.
export function Inspector({
    title,
    step,
    onBack,
    fold,
    bare = false,
    children,
}: {
    title: string;
    // For a block: its place among the blocks, and the blocks around it.
    step?: {
        position: number;
        total: number;
        previous?: { name: string; onGo: () => void };
        next?: { name: string; onGo: () => void };
    };
    onBack: () => void;
    fold?: ReactNode;
    bare?: boolean;
    children: ReactNode;
}) {
    return (
        <section aria-labelledby={inspectorHeadingId} className="min-w-0 space-y-3">
            {bare ? (
                <h2 id={inspectorHeadingId} tabIndex={-1} className="sr-only">
                    {title}
                </h2>
            ) : (
                <div className="sticky top-0 z-10 -mx-1 flex min-h-12 items-center gap-1 bg-canvas px-1 pt-0.5 pb-1">
                    <button
                        type="button"
                        onClick={onBack}
                        aria-label={t('layout.backToOutline')}
                        title={t('layout.backToOutline')}
                        className={`${buttonClass('ghost', 'sm')} shrink-0`}
                    >
                        <ArrowLeft className="size-3.5 rtl:rotate-180" aria-hidden />
                        {t('layout.outline')}
                    </button>
                    <h2
                        id={inspectorHeadingId}
                        tabIndex={-1}
                        className="ms-1 min-w-0 flex-1 truncate text-[15px] font-semibold focus:outline-none key-visible:rounded key-visible:outline-2 key-visible:outline-accent"
                    >
                        {title}
                    </h2>
                    {step && (
                        <div className="flex shrink-0 items-center">
                            <span className="px-1 text-[12px] text-muted tabular-nums">
                                {t('layout.blockPosition', { position: step.position, total: step.total })}
                            </span>
                            <IconButton
                                icon={ChevronLeft}
                                className="rtl:-scale-x-100 aria-disabled:cursor-not-allowed aria-disabled:opacity-40"
                                label={
                                    step.previous
                                        ? t('layout.previousBlock', { name: step.previous.name })
                                        : t('layout.noPreviousBlock')
                                }
                                // Not disabled: the cursor stays on it at the first or last block.
                                aria-disabled={!step.previous}
                                onClick={step.previous?.onGo}
                            />
                            <IconButton
                                icon={ChevronRight}
                                className="rtl:-scale-x-100 aria-disabled:cursor-not-allowed aria-disabled:opacity-40"
                                label={
                                    step.next
                                        ? t('layout.nextBlock', { name: step.next.name })
                                        : t('layout.noNextBlock')
                                }
                                // Not disabled: the cursor stays on it at the first or last block.
                                aria-disabled={!step.next}
                                onClick={step.next?.onGo}
                            />
                        </div>
                    )}
                    {fold}
                </div>
            )}
            {/* Stepping with ‹ › keeps the cursor on the button; this says
                which block is shown now. */}
            <span className="sr-only" aria-live="polite">
                {title}
            </span>
            {children}
        </section>
    );
}

// FoldButton folds the edit pane to a strip; the strip's own button
// unfolds it.
export function FoldButton({ folded, onFold }: { folded: boolean; onFold: (folded: boolean) => void }) {
    return (
        <IconButton
            icon={folded ? PanelLeftOpen : PanelLeftClose}
            className="rtl:-scale-x-100"
            label={folded ? t('layout.showForm') : t('layout.hideForm')}
            aria-expanded={!folded}
            onClick={() => onFold(!folded)}
        />
    );
}

// FoldedStrip is the edit pane folded: a button that unfolds it and, for
// a page, Page settings and the blocks by number, each unfolding the pane
// at that entry.
export function FoldedStrip({
    onUnfold,
    entries,
}: {
    onUnfold: () => void;
    entries?: {
        settings: { current: boolean; onPick: () => void };
        blocks: { key: string; name: string; current: boolean; onPick: () => void }[];
    };
}) {
    return (
        <div className="flex w-12 flex-col items-center gap-1 overflow-y-auto rounded-xl bg-surface py-2 shadow-card scrollbar-thin">
            <FoldButton folded onFold={onUnfold} />
            {entries && (
                <>
                    <span aria-hidden className="my-1 h-px w-6 shrink-0 bg-line" />
                    <IconButton
                        icon={Settings2}
                        label={t('layout.pageSettings')}
                        aria-current={entries.settings.current ? 'true' : undefined}
                        active={entries.settings.current}
                        onClick={entries.settings.onPick}
                    />
                    {entries.blocks.map((b, i) => (
                        <button
                            key={b.key}
                            type="button"
                            aria-label={b.name}
                            title={b.name}
                            aria-current={b.current ? 'true' : undefined}
                            onClick={b.onPick}
                            className={`grid size-8 shrink-0 place-items-center rounded-lg text-[12px] tabular-nums transition-colors ${
                                b.current
                                    ? 'bg-accent-soft font-semibold text-accent-text'
                                    : 'text-muted hover:bg-hover hover:text-fg'
                            }`}
                        >
                            {i + 1}
                        </button>
                    ))}
                </>
            )}
        </div>
    );
}

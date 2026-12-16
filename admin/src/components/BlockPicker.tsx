import { useEffect, useId, useMemo, useRef, useState, type KeyboardEvent, type ReactNode } from 'react';

import { inlineArrow, isRtl } from '@/lib/direction';
import { t } from '@/lib/i18n';
import type { BlockMeta } from '@/types';

import { Menu, Tile } from './ui';

// Past this many block types the picker gets a filter box.
const FILTER_FROM = 9;

// BlockPicker is the "Add block" popover for a blocks field where some block
// has a preview image: a grid of cards, each with a picture of the block, its
// name and what it is for. Arrow keys move between cards, Enter picks one and
// Escape closes it. Without any preview, ListInput keeps the plain Menu.
export function BlockPicker({
    blocks,
    label,
    onPick,
    trigger,
}: {
    blocks: BlockMeta[];
    label: string;
    onPick: (block: BlockMeta) => void;
    trigger: (props: {
        onClick: () => void;
        'aria-expanded': boolean;
        'aria-haspopup': 'dialog';
        id: string;
    }) => ReactNode;
}) {
    const [open, setOpen] = useState(false);
    const [query, setQuery] = useState('');
    const id = useId();
    const box = useRef<HTMLDivElement>(null);
    const grid = useRef<HTMLDivElement>(null);
    const filter = useRef<HTMLInputElement>(null);
    const filterable = blocks.length >= FILTER_FROM;

    const shown = useMemo(() => {
        const q = query.trim().toLowerCase();
        return q ? blocks.filter((b) => `${b.label} ${b.help}`.toLowerCase().includes(q)) : blocks;
    }, [blocks, query]);

    function cards(): HTMLButtonElement[] {
        return Array.from(grid.current?.querySelectorAll<HTMLButtonElement>('[role=option]') ?? []);
    }

    useEffect(() => {
        if (!open) {
            return;
        }
        (filterable ? filter.current : cards()[0])?.focus();
        function away(e: MouseEvent) {
            if (!box.current?.contains(e.target as Node)) {
                setOpen(false);
                setQuery('');
            }
        }
        document.addEventListener('mousedown', away);
        return () => document.removeEventListener('mousedown', away);
    }, [open, filterable]);

    function close(refocus: boolean) {
        setOpen(false);
        setQuery('');
        if (refocus) {
            document.getElementById(id)?.focus();
        }
    }

    function onKeyDown(e: KeyboardEvent) {
        if (e.key === 'Escape') {
            e.preventDefault();
            close(true);
            return;
        }
        if (e.key === 'Tab') {
            close(false);
            return;
        }
        const list = cards();
        const at = list.indexOf(document.activeElement as HTMLButtonElement);
        if (e.key === 'ArrowDown' && at === -1) {
            e.preventDefault();
            list[0]?.focus();
            return;
        }
        // Right to left, the cards run from the right: the left arrow is next.
        const key = inlineArrow(e.key, isRtl(grid.current));
        if (at < 0 || !['ArrowRight', 'ArrowLeft', 'ArrowDown', 'ArrowUp', 'Home', 'End'].includes(key)) {
            return;
        }
        e.preventDefault();
        // How many cards fit in a row, from the grid's computed columns.
        const columns = Math.max(1, getComputedStyle(grid.current!).gridTemplateColumns.split(' ').length);
        let next = at;
        if (key === 'Home') {
            next = 0;
        } else if (key === 'End') {
            next = list.length - 1;
        } else {
            next = at + { ArrowRight: 1, ArrowLeft: -1, ArrowDown: columns, ArrowUp: -columns }[key]!;
        }
        if (next < 0 && filterable) {
            filter.current?.focus();
        } else {
            list[Math.min(list.length - 1, Math.max(0, next))]?.focus();
        }
    }

    return (
        <div ref={box} className="relative" onKeyDown={onKeyDown}>
            {trigger({ onClick: () => setOpen((o) => !o), 'aria-expanded': open, 'aria-haspopup': 'dialog', id })}
            {open && (
                <div
                    role="dialog"
                    aria-label={label}
                    className="animate-pop absolute start-0 top-full z-40 mt-1 w-[min(38rem,calc(100vw-2rem))] rounded-lg border border-line bg-surface p-2 shadow-pop"
                >
                    {filterable && (
                        <input
                            ref={filter}
                            type="search"
                            value={query}
                            onChange={(e) => setQuery(e.target.value)}
                            placeholder={t('items.filterBlocks')}
                            aria-label={t('items.filterBlocks')}
                            className="mb-2 block w-full rounded-md border-0 bg-surface px-2.5 py-1.5 text-[13px] text-fg shadow-xs ring-1 ring-line-field placeholder:text-subtle focus:ring-1 focus:ring-subtle key-focus:ring-2 key-focus:ring-accent focus:outline-none"
                        />
                    )}
                    <div
                        ref={grid}
                        role="listbox"
                        aria-label={label}
                        className="grid max-h-[26rem] grid-cols-2 gap-2 overflow-y-auto sm:grid-cols-3"
                    >
                        {shown.map((b) => (
                            <button
                                key={b.name}
                                type="button"
                                role="option"
                                aria-selected="false"
                                onClick={() => {
                                    close(false);
                                    onPick(b);
                                }}
                                className="flex min-w-0 flex-col gap-1.5 rounded-md p-1.5 text-start hover:bg-hover focus:bg-hover focus:outline-none key-visible:ring-2 key-visible:ring-accent"
                            >
                                <Preview block={b} />
                                <span className="min-w-0 px-0.5">
                                    <span className="block truncate text-[13px] font-medium text-fg">{b.label}</span>
                                    {b.help && <span className="block truncate text-[12px] text-muted">{b.help}</span>}
                                </span>
                            </button>
                        ))}
                    </div>
                    {shown.length === 0 && (
                        <p className="px-2 py-3 text-[13px] text-subtle">{t('items.noBlocksMatch')}</p>
                    )}
                </div>
            )}
        </div>
    );
}

// Preview is the picture of a block in a fixed box, shown whole. A block
// without one, or whose image does not load, shows its tile instead.
function Preview({ block }: { block: BlockMeta }) {
    const [broken, setBroken] = useState(false);
    return (
        <span className="grid aspect-[4/3] w-full place-items-center overflow-hidden rounded-md border border-line bg-raised">
            {block.preview && !broken ? (
                <img
                    src={block.preview}
                    alt=""
                    loading="lazy"
                    decoding="async"
                    onError={() => setBroken(true)}
                    className="size-full object-contain"
                />
            ) : (
                <Tile name={block.name} label={block.label} size="lg" />
            )}
        </span>
    );
}

// BlockChooser is the way to choose a block type to add: the picker with
// pictures when some block has one, else a plain menu of the types with
// what each is for. The blocks input's "Add block" and the page layout's
// outline (ADR 0032, phase 3) both use it.
export function BlockChooser({
    blocks,
    label,
    onPick,
    trigger,
}: {
    blocks: BlockMeta[];
    label: string;
    onPick: (block: BlockMeta) => void;
    trigger: (props: {
        onClick: () => void;
        'aria-expanded': boolean;
        'aria-haspopup': 'dialog' | 'menu';
        id: string;
    }) => ReactNode;
}) {
    if (blocks.some((b) => b.preview)) {
        return <BlockPicker label={label} blocks={blocks} onPick={onPick} trigger={trigger} />;
    }
    return (
        <Menu
            label={label}
            align="start"
            items={blocks.map((b) => ({ label: b.label, description: b.help || undefined, onSelect: () => onPick(b) }))}
            trigger={trigger}
        />
    );
}

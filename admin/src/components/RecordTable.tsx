import { Link, router } from '@inertiajs/react';
import { ArrowDown, ArrowUp, ChevronDown, ChevronUp, Columns3, EllipsisVertical, ImageIcon } from 'lucide-react';
import { useEffect, useRef, useState, type MouseEvent, type ReactNode } from 'react';

import { display, formatDate, formatDay, formatNumber, timeAgo } from '@/lib/format';
import { formatList, formatLocale, t } from '@/lib/i18n';
import { firstPublishedKey, visitView } from '@/lib/listView';
import { announce } from '@/lib/navigation';
import { fallbackOf, useContentLocales } from '@/lib/locales';
import { usePaths } from '@/lib/paths';
import type { CollectionMeta, FieldMeta, PannierRecord, ListPresence, ListProps, MediaItem } from '@/types';

import { MediaThumb } from './Media';
import { PresenceDot } from './Presence';
import { PublishBadge, ScheduleMark } from './Publishing';
import { Avatar, Badge, Button, IconButton, Menu, Popover, Tile, optionTone, type MenuItem } from './ui';
import { optionLabel } from './MultiSelectInput';

// RecordTable is the collection page's table: a row per record, with the
// title first, then the status for a collection with drafts, the columns
// the editor chose, and when and by whom it was last edited.
//
// A row opens its document: the title is a real link (⌘-click opens a new
// tab), and a click anywhere else on the row does the same. Arrow keys move
// between rows, Enter opens one and x selects it.
//
// On narrow screens the table scrolls sideways inside its box, with the
// checkbox and title columns kept in view.

// --- Columns ---------------------------------------------------------------

// columnable says whether a field can be a column; the title always is
// the first.
function columnable(collection: CollectionMeta, f: FieldMeta): boolean {
    return f.name !== collection.titleField && !['richtext', 'json', 'group', 'blocks'].includes(f.kind);
}

// columnFields lists what can be a column, in order: the columnable
// fields and, for a collection with drafts, when each record was first
// published, shown and sorted like a date and time field.
function columnFields(collection: CollectionMeta): FieldMeta[] {
    const fields = collection.fields.filter((f) => columnable(collection, f));
    if (collection.drafts) {
        fields.push({
            name: firstPublishedKey,
            kind: 'datetime',
            label: t('table.firstPublished'),
            help: '',
            required: false,
            private: false,
            options: null,
            target: '',
            source: '',
            maxLength: 0,
            places: 0,
            default: null,
            accept: null,
        });
    }
    return fields;
}

const storageKey = (collection: string) => `pannier.columns.${collection}`;

// useColumns returns the columns shown, in order, remembered per browser
// and collection, and a function to change them (null goes back to the
// collection's default).
export function useColumns(collection: CollectionMeta): [string[], (columns: string[] | null) => void] {
    const read = (): string[] | null => {
        try {
            const saved = window.localStorage.getItem(storageKey(collection.name));
            const parsed: unknown = saved ? JSON.parse(saved) : null;
            return Array.isArray(parsed) ? parsed.filter((c): c is string => typeof c === 'string') : null;
        } catch {
            return null;
        }
    };
    const [chosen, setChosen] = useState<string[] | null>(read);
    // eslint-disable-next-line react-hooks/exhaustive-deps
    useEffect(() => setChosen(read()), [collection.name]);
    const valid = (names: string[]) => names.filter((n) => columnFields(collection).some((f) => f.name === n));
    const columns = valid(chosen ?? collection.columns ?? []);
    function change(next: string[] | null) {
        setChosen(next);
        try {
            if (next === null) {
                window.localStorage.removeItem(storageKey(collection.name));
            } else {
                window.localStorage.setItem(storageKey(collection.name), JSON.stringify(next));
            }
        } catch {
            // Without storage the choice lasts until the page is left.
        }
    }
    return [columns, change];
}

// ColumnPicker shows, hides and reorders the columns.
export function ColumnPicker({
    collection,
    columns,
    onChange,
}: {
    collection: CollectionMeta;
    columns: string[];
    onChange: (columns: string[] | null) => void;
}) {
    const fields = columnFields(collection);
    // Shown columns first, in their order, then the others as declared.
    const ordered = [
        ...columns.map((n) => fields.find((f) => f.name === n)).filter((f): f is FieldMeta => Boolean(f)),
        ...fields.filter((f) => !columns.includes(f.name)),
    ];
    function move(name: string, step: -1 | 1) {
        const at = columns.indexOf(name);
        const to = at + step;
        if (at < 0 || to < 0 || to >= columns.length) {
            return;
        }
        const next = [...columns];
        [next[at], next[to]] = [next[to] as string, next[at] as string];
        onChange(next);
        // Keep focus on the column that moved: on the same button, or on the
        // other one when this end is reached and the button is disabled.
        // Otherwise focus would fall to the page (WCAG 2.4.3).
        requestAnimationFrame(() => {
            const same = document.getElementById(`column-${name}-${step < 0 ? 'up' : 'down'}`);
            const other = document.getElementById(`column-${name}-${step < 0 ? 'down' : 'up'}`);
            ((same as HTMLButtonElement | null)?.disabled ? other : same)?.focus();
        });
        announce(
            t('table.columnMoved', {
                label: fields.find((f) => f.name === name)?.label ?? name,
                position: to + 1,
                total: columns.length,
            }),
        );
    }
    return (
        <Popover
            label={t('table.columns')}
            align="end"
            className="w-64"
            trigger={(props) => (
                <button
                    type="button"
                    {...props}
                    title={t('table.columns')}
                    className="inline-flex h-7 items-center gap-1.5 rounded-md px-2 text-[12px] font-medium text-muted ring-1 ring-line-field hover:bg-hover hover:text-fg"
                >
                    <Columns3 className="size-3.5" aria-hidden />
                    {t('table.columns')}
                </button>
            )}
        >
            {() => (
                <div className="p-1">
                    <ul className="scrollbar-thin max-h-80 overflow-y-auto">
                        {ordered.map((f) => {
                            const shown = columns.includes(f.name);
                            const at = columns.indexOf(f.name);
                            return (
                                <li
                                    key={f.name}
                                    className="flex h-8 items-center gap-1 rounded-md pe-0.5 ps-2 hover:bg-hover"
                                >
                                    <label className="flex min-w-0 flex-1 cursor-pointer items-center gap-2 text-[13px]">
                                        <input
                                            type="checkbox"
                                            className="size-3.5 accent-[var(--accent)]"
                                            checked={shown}
                                            onChange={() =>
                                                onChange(
                                                    shown ? columns.filter((c) => c !== f.name) : [...columns, f.name],
                                                )
                                            }
                                        />
                                        <span className="truncate">{f.label}</span>
                                    </label>
                                    {shown && (
                                        <>
                                            <button
                                                id={`column-${f.name}-up`}
                                                type="button"
                                                disabled={at === 0}
                                                onClick={() => move(f.name, -1)}
                                                aria-label={t('table.moveUp', { label: f.label })}
                                                title={t('table.moveUp', { label: f.label })}
                                                className="grid size-6 place-items-center rounded text-subtle hover:text-fg disabled:opacity-30"
                                            >
                                                <ChevronUp className="size-3.5" aria-hidden />
                                            </button>
                                            <button
                                                id={`column-${f.name}-down`}
                                                type="button"
                                                disabled={at === columns.length - 1}
                                                onClick={() => move(f.name, 1)}
                                                aria-label={t('table.moveDown', { label: f.label })}
                                                title={t('table.moveDown', { label: f.label })}
                                                className="grid size-6 place-items-center rounded text-subtle hover:text-fg disabled:opacity-30"
                                            >
                                                <ChevronDown className="size-3.5" aria-hidden />
                                            </button>
                                        </>
                                    )}
                                </li>
                            );
                        })}
                    </ul>
                    <div className="mt-1 border-t border-line pt-1">
                        <Button tone="ghost" size="sm" className="w-full justify-start" onClick={() => onChange(null)}>
                            {t('table.resetColumns')}
                        </Button>
                    </div>
                </div>
            )}
        </Popover>
    );
}

// --- Sorting ---------------------------------------------------------------

// sortable says whether the table offers to sort by a field: ordering by
// an ID (a relation or a media item) means nothing to an editor.
function sortable(f: FieldMeta): boolean {
    return !['relation', 'relations', 'multiselect', 'media', 'richtext', 'json', 'group', 'blocks', 'link'].includes(
        f.kind,
    );
}

// nextSort cycles a column through its first order, the other, and back
// to the default (newest first).
function nextSort(current: string, key: string, descFirst: boolean): string {
    const first = descFirst ? `-${key}` : key;
    const second = descFirst ? key : `-${key}`;
    if (current === first) {
        return second;
    }
    if (current === second) {
        return '';
    }
    return first;
}

function SortHeader({
    label,
    sortKey,
    sort,
    descFirst = false,
    align = 'left',
}: {
    label: string;
    sortKey: string | null;
    sort: string;
    descFirst?: boolean;
    align?: 'left' | 'right';
}) {
    if (!sortKey) {
        return <span className="truncate">{label}</span>;
    }
    const dir = sort === sortKey ? 'asc' : sort === `-${sortKey}` ? 'desc' : null;
    const Icon = dir === 'desc' ? ArrowDown : ArrowUp;
    return (
        <button
            type="button"
            onClick={() => visitView((p) => p.set('sort', nextSort(sort, sortKey, descFirst)))}
            title={t('table.sortBy', { label })}
            className={`group/sort inline-flex max-w-full items-center gap-1 rounded hover:text-fg ${align === 'right' ? 'flex-row-reverse' : ''} ${dir ? 'text-fg' : ''}`}
        >
            <span className="truncate">{label}</span>
            <Icon className={`size-3 shrink-0 ${dir ? '' : 'opacity-0 group-hover/sort:opacity-40'}`} aria-hidden />
        </button>
    );
}

function ariaSort(sort: string, key: string | null): 'ascending' | 'descending' | undefined {
    if (!key) {
        return undefined;
    }
    return sort === key ? 'ascending' : sort === `-${key}` ? 'descending' : undefined;
}

// --- Cells -----------------------------------------------------------------

const numeric = (f: FieldMeta) => f.kind === 'integer' || f.kind === 'decimal';

function Cell({ field, record, list }: { field: FieldMeta; record: PannierRecord; list: ListProps }) {
    const value = record[field.name];
    if (value === null || value === undefined || value === '' || (Array.isArray(value) && value.length === 0)) {
        return <span className="text-subtle">–</span>;
    }
    // One plain value as text; lists and documents are handled by kind.
    const text = typeof value === 'object' ? display(value) : String(value);
    switch (field.kind) {
        case 'select':
            // Options with labels (from the application's translations, or
            // a redirect's Language) show the label as written; plain
            // options are capitalised.
            return <Badge tone={optionTone(field, text)}>{optionLabel(field, text)}</Badge>;
        case 'slug':
        case 'email':
        case 'url':
            // Left to right in every language (a path, an address).
            return (
                <bdi dir="ltr" className="block truncate">
                    {text}
                </bdi>
            );
        case 'boolean':
            return <span className={value ? '' : 'text-muted'}>{display(value)}</span>;
        case 'integer':
        case 'decimal':
            return <span className="tabular-nums">{formatNumber(field, value)}</span>;
        case 'date':
            return <span className="tabular-nums">{formatDay(text)}</span>;
        case 'datetime':
            // The day in the cell, the time on hover, to keep the column narrow.
            return (
                <time className="tabular-nums" dateTime={text} title={formatDate(value)}>
                    {new Date(text).toLocaleDateString(formatLocale(), { dateStyle: 'medium' })}
                </time>
            );
        case 'relation': {
            const title = list.titles[field.name]?.[text];
            return <span className="truncate">{display(title ?? null) || t('common.untitled')}</span>;
        }
        case 'multiselect': {
            // Each option as a chip, as a select shows its one.
            const chosen = Array.isArray(value) ? value.filter((v): v is string => typeof v === 'string') : [];
            const labels = chosen.map((o) => optionLabel(field, o));
            return (
                <span className="flex min-w-0 items-center gap-1" title={formatList(labels)}>
                    {chosen.slice(0, 2).map((o, i) => (
                        <span key={o} className="min-w-0 truncate">
                            <Badge>
                                <span>{labels[i]}</span>
                            </Badge>
                        </span>
                    ))}
                    {chosen.length > 2 && (
                        <span className="shrink-0 text-[11px] text-subtle">
                            {t('table.more', { count: chosen.length - 2 })}
                        </span>
                    )}
                </span>
            );
        }
        case 'relations': {
            const ids = Array.isArray(value) ? value.filter((v): v is string => typeof v === 'string') : [];
            const titles = ids.map((id) => display(list.titles[field.name]?.[id] ?? null) || t('common.untitled'));
            return (
                <span className="flex min-w-0 items-center gap-1" title={formatList(titles)}>
                    {titles.slice(0, 2).map((title, i) => (
                        <span key={ids[i]} className="min-w-0 truncate">
                            <Badge>{title}</Badge>
                        </span>
                    ))}
                    {titles.length > 2 && (
                        <span className="shrink-0 text-[11px] text-subtle">
                            {t('table.more', { count: titles.length - 2 })}
                        </span>
                    )}
                </span>
            );
        }
        case 'media': {
            const item = list.media?.[text];
            return item ? (
                <MediaThumb item={item} className="size-7 rounded" />
            ) : (
                <span className="text-subtle">–</span>
            );
        }
        case 'color':
            return (
                <span className="inline-flex items-center gap-1.5">
                    <span className="size-3 rounded-sm ring-1 ring-line" style={{ background: text }} aria-hidden />
                    <span className="font-mono text-[12px]">{text}</span>
                </span>
            );
    }
    return <span className="truncate">{display(value)}</span>;
}

// Leading is what the title cell starts with: the record's image when the
// collection has a media field, else the collection's tile. Data (ADR 0050)
// and a title that is a sequence's reference get no tile: the same letter
// on every row of bookings or orders tells nobody anything.
function Leading({
    collection,
    record,
    media,
}: {
    collection: CollectionMeta;
    record: PannierRecord;
    media?: Record<string, MediaItem>;
}) {
    const imageField = collection.fields.find((f) => f.kind === 'media');
    if (!imageField) {
        const titleField = collection.fields.find((f) => f.name === collection.titleField);
        if (collection.kind === 'data' || titleField?.sequence) {
            return null;
        }
        return <Tile name={collection.name} label={collection.label} size="sm" />;
    }
    const id = record[imageField.name];
    const item = typeof id === 'string' ? media?.[id] : undefined;
    if (!item) {
        return (
            <span className="grid size-7 shrink-0 place-items-center rounded bg-hover text-subtle" aria-hidden>
                <ImageIcon className="size-3.5" />
            </span>
        );
    }
    return <MediaThumb item={item} className="size-7 shrink-0 rounded" />;
}

// --- The table -------------------------------------------------------------

export interface Selection {
    ids: Set<string>;
    // Every record that matches the view, not only those on the page.
    all: boolean;
}

export default function RecordTable({
    collection,
    list,
    columns,
    selection,
    onSelect,
    selectable,
    presence,
    rowActions,
}: {
    collection: CollectionMeta;
    list: ListProps;
    columns: string[];
    selection: Selection;
    onSelect: (selection: Selection) => void;
    selectable: boolean;
    presence: ListPresence;
    // The actions in each row's menu, such as Duplicate; none, no menu.
    rowActions?: (record: PannierRecord) => (MenuItem | 'separator')[];
}) {
    const paths = usePaths();
    // Values that came from another locale (ADR 0029) are greyed, with the
    // locale they came from on hover.
    const locales = useContentLocales();
    const rows = list.page.data;
    const choices = columnFields(collection);
    const fields = columns.map((n) => choices.find((f) => f.name === n)).filter((f): f is FieldMeta => Boolean(f));
    const titleField = collection.fields.find((f) => f.name === collection.titleField);
    const sort = list.sort;
    const [cursor, setCursor] = useState(-1);
    const body = useRef<HTMLTableSectionElement>(null);

    const allOnPage = rows.length > 0 && rows.every((r) => selection.ids.has(r.id));
    const someOnPage = rows.some((r) => selection.ids.has(r.id));

    function toggle(id: string) {
        const ids = new Set(selection.ids);
        if (ids.has(id)) {
            ids.delete(id);
        } else {
            ids.add(id);
        }
        onSelect({ ids, all: false });
    }

    function focusRow(i: number) {
        const at = Math.max(0, Math.min(rows.length - 1, i));
        setCursor(at);
        body.current?.querySelector<HTMLAnchorElement>(`[data-row-link="${at}"]`)?.focus();
    }

    // Arrow keys move between rows and x selects the focused one, while
    // nothing else (an input, a menu, a dialog) has the keys.
    useEffect(() => {
        function onKey(e: KeyboardEvent) {
            if (e.defaultPrevented || e.metaKey || e.ctrlKey || e.altKey) {
                return;
            }
            const target = e.target instanceof Element ? e.target : null;
            if (
                target?.closest('input, textarea, select, [contenteditable="true"], [role=menu], [role=dialog]') ||
                document.querySelector('dialog[open]')
            ) {
                return;
            }
            const inTable = Boolean(target?.closest('[data-record-table]'));
            if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
                if (!inTable && target !== document.body) {
                    return;
                }
                e.preventDefault();
                focusRow(cursor < 0 ? 0 : cursor + (e.key === 'ArrowDown' ? 1 : -1));
            } else if (
                e.key.toLowerCase() === 'x' &&
                selectable &&
                cursor >= 0 &&
                rows[cursor] &&
                (inTable || target === document.body)
            ) {
                e.preventDefault();
                toggle(rows[cursor].id);
            }
        }
        window.addEventListener('keydown', onKey);
        return () => window.removeEventListener('keydown', onKey);
    });

    // A click on the row, outside its links and controls, opens it as the
    // title link would: ⌘ or Ctrl, or the middle button, in a new tab.
    function onRowClick(e: MouseEvent, href: string) {
        const target = e.target as Element;
        if (target.closest('a, button, input, label') || window.getSelection()?.toString()) {
            return;
        }
        if (e.metaKey || e.ctrlKey || e.button === 1) {
            window.open(href, '_blank', 'noopener');
            return;
        }
        router.visit(href);
    }

    const th =
        'sticky top-0 z-20 h-9 border-b border-line bg-raised px-3 text-start text-[12px] font-medium whitespace-nowrap text-muted';
    // The checkbox and title columns stay in view when the table scrolls
    // sideways; in the header they sit above both.
    const stickyLeft = 'sticky z-10';
    const corner = 'z-30';

    return (
        <table
            aria-label={collection.label}
            className="w-full border-separate border-spacing-0 text-[13px]"
            data-record-table
        >
            <thead>
                <tr>
                    {selectable && (
                        <th scope="col" className={`${th} ${corner} start-0 w-10 min-w-10 pe-0`}>
                            <input
                                type="checkbox"
                                className="size-3.5 align-middle accent-[var(--accent)]"
                                aria-label={t('table.selectPage')}
                                title={t('table.selectPage')}
                                data-select-all
                                checked={allOnPage}
                                ref={(el) => {
                                    if (el) {
                                        el.indeterminate = someOnPage && !allOnPage;
                                    }
                                }}
                                onChange={() =>
                                    onSelect({
                                        ids: allOnPage ? new Set() : new Set(rows.map((r) => r.id)),
                                        all: false,
                                    })
                                }
                            />
                        </th>
                    )}
                    <th
                        scope="col"
                        aria-sort={ariaSort(sort, titleField?.name ?? null)}
                        className={`${th} ${corner} ${selectable ? 'start-10' : 'start-0'} min-w-40 border-e border-e-line sm:min-w-56 sm:border-e-0`}
                    >
                        <SortHeader
                            label={titleField?.label ?? t('table.title')}
                            sortKey={titleField ? collection.titleField : null}
                            sort={sort}
                        />
                    </th>
                    {collection.drafts && (
                        <th scope="col" className={th}>
                            {t('table.status')}
                        </th>
                    )}
                    {fields.map((f) => (
                        <th
                            key={f.name}
                            scope="col"
                            aria-sort={ariaSort(sort, sortable(f) ? f.name : null)}
                            className={`${th} ${numeric(f) ? 'text-end' : ''}`}
                        >
                            <SortHeader
                                label={f.label}
                                sortKey={sortable(f) ? f.name : null}
                                sort={sort}
                                align={numeric(f) ? 'right' : 'left'}
                            />
                        </th>
                    ))}
                    <th scope="col" aria-sort={ariaSort(sort, '_updated_at')} className={th}>
                        <SortHeader label={t('table.updated')} sortKey="_updated_at" sort={sort} descFirst />
                    </th>
                    <th scope="col" className={`${th} ${rowActions ? '' : 'pe-4'}`}>
                        {t('table.by')}
                    </th>
                    {rowActions && (
                        <th scope="col" className={`${th} w-10 pe-2`}>
                            <span className="sr-only">{t('table.rowActions')}</span>
                        </th>
                    )}
                </tr>
            </thead>
            <tbody ref={body}>
                {rows.map((record, i) => {
                    const href = paths.document(collection.name, record.id);
                    const title = display(record[collection.titleField]);
                    const fallback = fallbackOf(record);
                    const titleFrom = fallback[collection.titleField];
                    const selected = selection.ids.has(record.id);
                    const saver = list.savers?.[record.id];
                    // Opaque, so the sticky columns hide what scrolls under them.
                    const bg = selected
                        ? 'bg-[color-mix(in_srgb,var(--accent)_8%,var(--surface))]'
                        : 'bg-surface group-hover:bg-raised';
                    const td = `h-11 border-b border-line px-3 align-middle group-last:border-b-0 ${bg}`;
                    return (
                        <tr
                            key={record.id}
                            onClick={(e) => onRowClick(e, href)}
                            onAuxClick={(e) => e.button === 1 && onRowClick(e, href)}
                            aria-selected={selectable ? selected : undefined}
                            className={`group cursor-pointer ${cursor === i ? '[&>td:first-child]:shadow-[inset_2px_0_0_var(--accent)]' : ''}`}
                        >
                            {selectable && (
                                <td className={`${td} ${stickyLeft} start-0 w-10 min-w-10 pe-0`}>
                                    <input
                                        type="checkbox"
                                        className="size-3.5 align-middle accent-[var(--accent)]"
                                        aria-label={t('table.selectRow', { title: title || t('common.untitled') })}
                                        checked={selected}
                                        onChange={() => toggle(record.id)}
                                    />
                                </td>
                            )}
                            <td
                                className={`${td} ${stickyLeft} ${selectable ? 'start-10' : 'start-0'} max-w-[55vw] min-w-40 border-e border-e-line sm:max-w-[28rem] sm:min-w-56 sm:border-e-0`}
                            >
                                <span className="flex min-w-0 items-center gap-2.5">
                                    <Leading collection={collection} record={record} media={list.media} />
                                    <Link
                                        href={href}
                                        data-row-link={i}
                                        onFocus={() => setCursor(i)}
                                        title={
                                            titleFrom
                                                ? t('locale.fromLocale', { locale: locales.label(titleFrom) })
                                                : undefined
                                        }
                                        className={`min-w-0 truncate font-medium outline-none hover:underline key-visible:underline ${title ? (titleFrom ? 'text-muted' : '') : 'text-subtle italic'}`}
                                    >
                                        {title || t('common.untitled')}
                                    </Link>
                                    <PresenceDot people={presence[record.id]} />
                                </span>
                            </td>
                            {collection.drafts && (
                                <td className={td}>
                                    <span className="flex items-center gap-1.5">
                                        <PublishBadge record={record} />
                                        <ScheduleMark record={record} />
                                    </span>
                                </td>
                            )}
                            {fields.map((f) => (
                                <td
                                    key={f.name}
                                    className={`${td} max-w-64 whitespace-nowrap ${numeric(f) ? 'text-end' : ''}`}
                                >
                                    <span
                                        className={`flex min-w-0 items-center ${numeric(f) ? 'justify-end' : ''} ${fallback[f.name] ? 'text-muted' : ''}`}
                                        title={
                                            fallback[f.name]
                                                ? t('locale.fromLocale', {
                                                      locale: locales.label(fallback[f.name] ?? ''),
                                                  })
                                                : undefined
                                        }
                                    >
                                        <Cell field={f} record={record} list={list} />
                                    </span>
                                </td>
                            ))}
                            <td className={`${td} whitespace-nowrap text-muted`}>
                                <time dateTime={record._updated_at} title={formatDate(record._updated_at)}>
                                    {timeAgo(record._updated_at)}
                                </time>
                            </td>
                            <td className={`${td} ${rowActions ? '' : 'pe-4'} whitespace-nowrap text-muted`}>
                                {saver ? (
                                    <span className="inline-flex items-center gap-1.5">
                                        <Avatar name={saver.name} kind={saver.kind} size="sm" />
                                        <span className="max-w-32 truncate">{saver.name}</span>
                                    </span>
                                ) : (
                                    <span className="text-subtle">–</span>
                                )}
                            </td>
                            {rowActions && (
                                <td className={`${td} w-10 pe-2`}>
                                    {(() => {
                                        // One action is a button of its own, not a menu
                                        // that holds a single item.
                                        const only = rowActions(record).filter((i) => i !== 'separator');
                                        if (only.length !== 1) {
                                            return null;
                                        }
                                        const [item] = only;
                                        return (
                                            <IconButton
                                                icon={item.icon ?? EllipsisVertical}
                                                label={t('table.actionOn', {
                                                    action: item.label,
                                                    title: title || t('common.untitled'),
                                                })}
                                                // aria-disabled, not disabled: while the action
                                                // runs the button keeps focus, as a menu's
                                                // trigger does.
                                                aria-disabled={item.disabled || undefined}
                                                onClick={() => !item.disabled && item.onSelect()}
                                                className="size-7 aria-disabled:cursor-not-allowed aria-disabled:opacity-40"
                                            />
                                        );
                                    })()}
                                    {rowActions(record).filter((i) => i !== 'separator').length > 1 && (
                                        <Menu
                                            label={t('table.actionsFor', { title: title || t('common.untitled') })}
                                            // Over the table's scrolling box, not inside it.
                                            fixed
                                            items={rowActions(record)}
                                            trigger={(props) => (
                                                <IconButton
                                                    {...props}
                                                    icon={EllipsisVertical}
                                                    label={t('table.actionsFor', {
                                                        title: title || t('common.untitled'),
                                                    })}
                                                    className="size-7"
                                                />
                                            )}
                                        />
                                    )}
                                </td>
                            )}
                        </tr>
                    );
                })}
            </tbody>
        </table>
    );
}

// SelectAllBanner offers every matching record once the whole page is
// selected, as Shopify's index does.
export function SelectAllBanner({
    pageCount,
    total,
    selection,
    onSelect,
}: {
    pageCount: number;
    total: number;
    selection: Selection;
    onSelect: (selection: Selection) => void;
}): ReactNode {
    if (total <= pageCount || selection.ids.size < pageCount) {
        return null;
    }
    return (
        <div className="flex flex-wrap items-center justify-center gap-x-2 border-b border-line bg-raised px-3 py-1.5 text-[12px] text-muted">
            {selection.all ? (
                <>
                    <span>{t('table.allSelected', { count: total })}</span>
                    <button
                        type="button"
                        onClick={() => onSelect({ ids: new Set(), all: false })}
                        className="font-medium text-accent-text hover:underline"
                    >
                        {t('table.clearSelection')}
                    </button>
                </>
            ) : (
                <>
                    <span>{t('table.pageSelected', { count: pageCount })}</span>
                    <button
                        type="button"
                        onClick={() => onSelect({ ...selection, all: true })}
                        className="font-medium text-accent-text hover:underline"
                    >
                        {t('table.selectAllMatching', { count: total })}
                    </button>
                </>
            )}
        </div>
    );
}

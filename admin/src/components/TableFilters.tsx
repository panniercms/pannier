import { ChevronDown, Plus, Search, X } from 'lucide-react';
import { useEffect, useRef, useState, type FormEvent, type ReactNode } from 'react';

import { display } from '@/lib/format';
import { formatList, formatLocale, t } from '@/lib/i18n';
import { clearFilter, dayOf, dayStart, filterables, setFilter, visitView, type Filterable } from '@/lib/listView';
import { usePaths } from '@/lib/paths';
import { useRovingFocus } from '@/lib/roving';
import type { CollectionMeta, ListFilter, ListProps, RelationOption, Titles, Value } from '@/types';

import { localeQuery, useContentLocales } from '@/lib/locales';

import { TableLocales } from './Locales';
import { RecordSearch } from './RecordPicker';
import { Button, Popover, inputClass, searchInputClass } from './ui';
import { optionLabel } from './MultiSelectInput';

// The filter bar above the table: search, the publishing status (for
// collections with drafts), and a condition per field. Every change goes
// into the URL (lib/listView.ts), so a view can be shared as a link.

const statuses = ['draft', 'published', 'changed', 'scheduled'] as const;

export default function TableFilters({
    collection,
    list,
    end,
}: {
    collection: CollectionMeta;
    list: ListProps;
    end?: ReactNode;
}) {
    const [query, setQuery] = useState(list.search);
    const first = useRef(true);
    const all = filterables(collection, {
        created: t('table.created'),
        updated: t('table.updated'),
        firstPublished: t('table.firstPublished'),
    });
    const filters = list.filters ?? [];
    const applied = all.filter((f) => filters.some((c) => c.path === f.path));
    const available = all.filter((f) => !applied.includes(f));
    const canFilterStatus = collection.drafts && list.can?.preview?.allowed !== false;
    const locales = useContentLocales();
    const localized = locales.on && collection.fields.some((f) => f.localized);

    // Search as you type, a moment after the last key.
    useEffect(() => {
        if (first.current) {
            first.current = false;
            return;
        }
        const timer = window.setTimeout(() => visitView((p) => p.set('search', query), { replace: true }), 250);
        return () => window.clearTimeout(timer);
        // eslint-disable-next-line react-hooks/exhaustive-deps
    }, [query]);
    useEffect(() => setQuery(list.search), [collection.name, list.search]);

    function apply(path: string, conditions: ListFilter[]) {
        visitView((p) => setFilter(p, path, conditions));
    }

    return (
        <div className="flex flex-wrap items-center gap-2 px-3 py-2.5">
            <div className="relative w-full sm:w-64">
                <Search
                    className="pointer-events-none absolute top-1/2 start-2.5 size-4 -translate-y-1/2 text-subtle"
                    aria-hidden
                />
                <input
                    type="search"
                    value={query}
                    onChange={(e) => setQuery(e.target.value)}
                    aria-label={t('list.search', { collection: collection.label.toLowerCase() })}
                    placeholder={t('list.search', { collection: collection.label.toLowerCase() })}
                    className={`${searchInputClass} h-8 pe-8 ps-8 text-[13px]`}
                />
                {query && (
                    <button
                        type="button"
                        onClick={() => setQuery('')}
                        aria-label={t('list.clearSearch')}
                        className="absolute top-1/2 end-1 grid size-6 -translate-y-1/2 place-items-center rounded text-subtle hover:text-fg"
                    >
                        <X className="size-3.5" aria-hidden />
                    </button>
                )}
            </div>
            {localized && <TableLocales locales={locales} filters={filters} />}
            {collection.owned && <MineToggle filters={filters} />}
            {canFilterStatus && <StatusFilter selected={list.status ?? []} />}
            {applied.map((f) => (
                <FilterChip
                    key={f.path}
                    filterable={f}
                    conditions={filters.filter((c) => c.path === f.path)}
                    titles={list.filterTitles ?? {}}
                    onApply={(conditions) => apply(f.path, conditions)}
                    onRemove={() => visitView((p) => clearFilter(p, f.path))}
                />
            ))}
            {available.length > 0 && (
                <Popover
                    label={t('table.addFilter')}
                    className="w-72"
                    trigger={(props) => (
                        <button
                            type="button"
                            {...props}
                            className="inline-flex h-7 items-center gap-1 rounded-md border border-dashed border-line-strong px-2 text-[12px] font-medium text-muted hover:bg-hover hover:text-fg"
                        >
                            <Plus className="size-3.5" aria-hidden />
                            {t('table.addFilter')}
                        </button>
                    )}
                >
                    {(close) => (
                        <AddFilter
                            available={available}
                            onApply={(path, conditions) => {
                                close();
                                apply(path, conditions);
                            }}
                            onCancel={close}
                        />
                    )}
                </Popover>
            )}
            {(filters.length > 0 || (list.status ?? []).length > 0) && (
                <button
                    type="button"
                    onClick={() => visitView((p) => clearView(p))}
                    className="h-7 rounded-md px-2 text-[12px] font-medium text-muted hover:bg-hover hover:text-fg"
                >
                    {t('table.clearFilters')}
                </button>
            )}
            <div className="flex-1" />
            {end}
        </div>
    );
}

// ownerKey is the system field of the record's owner (ADR 0043).
const ownerKey = '_owner';

// MineToggle narrows the table to the records the editor owns, as
// filter[_owner]=me (ADR 0043), and back.
function MineToggle({ filters }: { filters: ListFilter[] }) {
    const on = filters.some((f) => f.path === ownerKey && f.op === 'eq' && f.values.includes('me'));
    return (
        <button
            type="button"
            aria-pressed={on}
            onClick={() =>
                visitView((p) =>
                    on
                        ? clearFilter(p, ownerKey)
                        : setFilter(p, ownerKey, [{ path: ownerKey, op: 'eq', values: ['me'] }]),
                )
            }
            className={`h-7 rounded-md px-2 text-[12px] font-medium ring-1 ${
                on ? 'bg-accent-soft text-fg ring-accent' : 'text-muted ring-line hover:bg-hover hover:text-fg'
            }`}
        >
            {t('table.mine')}
        </button>
    );
}

// clearView removes the filters, the status and the search.
export function clearView(params: URLSearchParams) {
    clearFilter(params);
    params.delete('status');
    params.delete('search');
}

const chipClass =
    'inline-flex h-7 max-w-72 items-center gap-1 rounded-md bg-hover ps-2 text-[12px] font-medium text-fg ring-1 ring-line';

function StatusFilter({ selected }: { selected: string[] }) {
    const label = (s: string) => t(`table.status.${s as (typeof statuses)[number]}`);
    return (
        <Popover
            label={t('table.statusFilter')}
            className="w-56 p-1"
            trigger={(props) => (
                <button
                    type="button"
                    {...props}
                    className={
                        selected.length > 0
                            ? `${chipClass} pe-2`
                            : 'inline-flex h-7 items-center gap-1 rounded-md px-2 text-[12px] font-medium text-muted ring-1 ring-line-field hover:bg-hover hover:text-fg'
                    }
                >
                    <span className="truncate">
                        {selected.length > 0
                            ? t('table.statusIs', { statuses: formatList(selected.map(label), 'disjunction') })
                            : t('table.statusFilter')}
                    </span>
                    <ChevronDown className="size-3.5 shrink-0 text-subtle" aria-hidden />
                </button>
            )}
        >
            {() => (
                <div role="group" aria-label={t('table.statusFilter')}>
                    {statuses.map((s) => (
                        <label
                            key={s}
                            className="flex h-8 cursor-pointer items-center gap-2 rounded-md px-2 text-[13px] hover:bg-hover"
                        >
                            <input
                                type="checkbox"
                                className="size-3.5 accent-[var(--accent)]"
                                checked={selected.includes(s)}
                                onChange={(e) => {
                                    const next = e.target.checked
                                        ? statuses.filter((x) => x === s || selected.includes(x))
                                        : selected.filter((x) => x !== s);
                                    visitView((p) => p.set('status', next.join(',')));
                                }}
                            />
                            {label(s)}
                        </label>
                    ))}
                </div>
            )}
        </Popover>
    );
}

function FilterChip({
    filterable,
    conditions,
    titles,
    onApply,
    onRemove,
}: {
    filterable: Filterable;
    conditions: ListFilter[];
    titles: Titles;
    onApply: (conditions: ListFilter[]) => void;
    onRemove: () => void;
}) {
    const text = describeFilter(filterable, conditions, titles);
    return (
        <span className={chipClass}>
            <Popover
                label={t('table.editFilter', { label: filterable.label })}
                className="w-72"
                trigger={(props) => (
                    <button type="button" {...props} className="truncate" title={text}>
                        {text}
                    </button>
                )}
            >
                {(close) => (
                    <FilterEditor
                        filterable={filterable}
                        initial={conditions}
                        titles={titles[filterable.path] ?? {}}
                        onApply={(next) => {
                            close();
                            onApply(next);
                        }}
                        onCancel={close}
                    />
                )}
            </Popover>
            <button
                type="button"
                onClick={onRemove}
                aria-label={t('table.removeFilter', { label: filterable.label })}
                title={t('table.removeFilter', { label: filterable.label })}
                className="grid h-7 w-6 shrink-0 place-items-center rounded-e-md text-subtle hover:text-fg"
            >
                <X className="size-3.5" aria-hidden />
            </button>
        </span>
    );
}

function AddFilter({
    available,
    onApply,
    onCancel,
}: {
    available: Filterable[];
    onApply: (path: string, conditions: ListFilter[]) => void;
    onCancel: () => void;
}) {
    const [chosen, setChosen] = useState<Filterable | null>(null);
    if (chosen) {
        return (
            <FilterEditor
                filterable={chosen}
                initial={[]}
                titles={{}}
                onApply={(conditions) => onApply(chosen.path, conditions)}
                onCancel={onCancel}
            />
        );
    }
    return (
        <div className="scrollbar-thin max-h-80 overflow-y-auto p-1">
            <p className="px-2 pt-1 pb-1.5 text-[11px] font-medium text-subtle">{t('table.filterBy')}</p>
            {available.map((f, i) => (
                <button
                    key={f.path}
                    type="button"
                    autoFocus={i === 0}
                    onClick={() => setChosen(f)}
                    className="flex h-8 w-full items-center rounded-md px-2 text-start text-[13px] hover:bg-hover focus:bg-hover focus:outline-none"
                >
                    {f.label}
                </button>
            ))}
        </div>
    );
}

// --- Editing one filter ----------------------------------------------------

// A mode is one way to filter a kind of field; each maps to conditions.
type Mode =
    | 'contains'
    | 'starts'
    | 'eq'
    | 'ne'
    | 'in'
    | 'nin'
    | 'any'
    | 'all'
    | 'none'
    | 'between'
    | 'gt'
    | 'lt'
    | 'yes'
    | 'no'
    | 'empty'
    | 'set';

function modesFor(f: Filterable): Mode[] {
    const nullable: Mode[] = f.nullable ? ['empty', 'set'] : [];
    switch (f.kind) {
        case 'text':
            return ['contains', 'starts', 'eq', 'ne', ...nullable];
        case 'plain':
            return ['eq', 'ne', ...nullable];
        case 'select':
        case 'relation':
            return ['in', 'nin', ...nullable];
        case 'relations':
        case 'multiselect':
            return ['any', 'all', 'none', ...nullable];
        case 'boolean':
            return ['yes', 'no'];
        case 'number':
            return ['between', 'eq', 'gt', 'lt', ...nullable];
        case 'date':
            return ['between', ...nullable];
        case 'media':
            return ['set', 'empty'];
    }
}

function modeLabel(f: Filterable, m: Mode): string {
    switch (m) {
        case 'contains':
            return t('filter.mode.contains');
        case 'starts':
            return t('filter.mode.starts');
        case 'eq':
            return t('filter.mode.is');
        case 'ne':
            return t('filter.mode.isNot');
        case 'in':
            return t('filter.mode.isAnyOf');
        case 'nin':
            return t('filter.mode.isNoneOf');
        case 'any':
            return t('filter.mode.hasAnyOf');
        case 'all':
            return t('filter.mode.hasAllOf');
        case 'none':
            return t('filter.mode.hasNoneOf');
        case 'between':
            return f.kind === 'date' ? t('filter.mode.dateRange') : t('filter.mode.between');
        case 'gt':
            return t('filter.mode.moreThan');
        case 'lt':
            return t('filter.mode.lessThan');
        case 'yes':
            return t('value.yes');
        case 'no':
            return t('value.no');
        case 'empty':
            return f.kind === 'media' ? t('filter.mode.noFile') : t('filter.mode.empty');
        case 'set':
            return f.kind === 'media' ? t('filter.mode.hasFile') : t('filter.mode.set');
    }
}

// modeOf works out the mode of existing conditions.
function modeOf(f: Filterable, conditions: ListFilter[]): Mode {
    const ops = conditions.map((c) => c.op);
    const nullCondition = conditions.find((c) => c.op === 'null');
    if (nullCondition) {
        return nullCondition.values[0] === 'true' ? 'empty' : 'set';
    }
    if (f.kind === 'boolean') {
        const v = conditions[0]?.values[0];
        return (conditions[0]?.op === 'ne') === (v === 'true') ? 'no' : 'yes';
    }
    if (ops.some((o) => ['gte', 'lte'].includes(o)) || (f.kind === 'date' && ops.length > 0)) {
        return 'between';
    }
    const op = ops[0];
    if (op && modesFor(f).includes(op as Mode)) {
        return op as Mode;
    }
    if (op === 'eq' && (f.kind === 'select' || f.kind === 'relation')) {
        return 'in';
    }
    if (op === 'eq' && (f.kind === 'relations' || f.kind === 'multiselect')) {
        return 'any';
    }
    return modesFor(f)[0] ?? 'eq';
}

// The values of a filter being edited: one or more for lists, or a range.
interface Draft {
    mode: Mode;
    text: string;
    picked: string[];
    from: string;
    to: string;
}

function draftOf(f: Filterable, conditions: ListFilter[]): Draft {
    const mode = modeOf(f, conditions);
    const values = conditions.flatMap((c) => (c.op === 'null' ? [] : c.values));
    const one = (op: string) => conditions.find((c) => c.op === op)?.values[0] ?? '';
    let from = one('gte') || one('gt');
    let to = one('lte') || one('lt');
    if (f.kind === 'date' && f.dateTime) {
        from = from && dayOf(from);
        to =
            to &&
            dayOf(
                to,
                conditions.some((c) => c.op === 'lt'),
            );
    }
    return { mode, text: values[0] ?? '', picked: values, from, to };
}

// conditionsOf turns an edited filter into conditions, or null when it
// needs a value it does not have.
function conditionsOf(f: Filterable, d: Draft): ListFilter[] | null {
    const path = f.path;
    const c = (op: string, values: string[]): ListFilter => ({ path, op, values });
    switch (d.mode) {
        case 'empty':
            return [c('null', ['true'])];
        case 'set':
            return [c('null', ['false'])];
        case 'yes':
            return [c('eq', ['true'])];
        case 'no':
            return [c('eq', ['false'])];
        case 'in':
        case 'nin':
        case 'any':
        case 'all':
        case 'none':
            return d.picked.length > 0 ? [c(d.mode, d.picked)] : null;
        case 'between': {
            const out: ListFilter[] = [];
            if (f.kind === 'date' && f.dateTime) {
                if (d.from) {
                    out.push(c('gte', [dayStart(d.from)]));
                }
                if (d.to) {
                    out.push(c('lt', [dayStart(d.to, 1)]));
                }
            } else {
                if (d.from) {
                    out.push(c('gte', [d.from]));
                }
                if (d.to) {
                    out.push(c('lte', [d.to]));
                }
            }
            return out.length > 0 ? out : null;
        }
    }
    return d.text.trim() === '' ? null : [c(d.mode, [d.text])];
}

function FilterEditor({
    filterable: f,
    initial,
    titles,
    onApply,
    onCancel,
}: {
    filterable: Filterable;
    initial: ListFilter[];
    titles: Record<string, Value>;
    onApply: (conditions: ListFilter[]) => void;
    onCancel: () => void;
}) {
    const [draft, setDraft] = useState<Draft>(() => draftOf(f, initial));
    const [known, setKnown] = useState<Record<string, string>>(() =>
        Object.fromEntries(Object.entries(titles).map(([id, title]) => [id, display(title)])),
    );
    const modes = modesFor(f);
    // The modes are radios: one Tab stop, and the arrow keys choose.
    const radios = useRovingFocus<HTMLDivElement>({ activate: true });
    const conditions = conditionsOf(f, draft);
    const set = (change: Partial<Draft>) => setDraft((d) => ({ ...d, ...change }));

    function submit(e: FormEvent) {
        e.preventDefault();
        if (conditions) {
            onApply(conditions);
        }
    }

    const needsText = ['contains', 'starts', 'eq', 'ne', 'gt', 'lt'].includes(draft.mode);
    const needsPick = ['in', 'nin', 'any', 'all', 'none'].includes(draft.mode);
    const inputType = f.kind === 'number' ? 'number' : 'text';

    return (
        <form onSubmit={submit} className="space-y-3 p-3">
            <p className="text-[13px] font-semibold">{f.label}</p>
            <div
                ref={radios.ref}
                role="radiogroup"
                aria-label={t('filter.how', { label: f.label })}
                onKeyDown={radios.onKeyDown}
                onFocus={radios.onFocus}
                className="flex flex-wrap gap-1"
            >
                {modes.map((m) => (
                    <button
                        key={m}
                        type="button"
                        role="radio"
                        aria-checked={draft.mode === m}
                        onClick={() => set({ mode: m })}
                        className={`h-7 rounded-md px-2 text-[12px] font-medium transition-colors ${
                            draft.mode === m
                                ? 'bg-accent-soft text-accent-text'
                                : 'text-muted ring-1 ring-line-field hover:bg-hover hover:text-fg'
                        }`}
                    >
                        {modeLabel(f, m)}
                    </button>
                ))}
            </div>
            {needsText && (
                <input
                    autoFocus
                    type={inputType}
                    step="any"
                    aria-label={t('filter.value', { label: f.label })}
                    value={draft.text}
                    onChange={(e) => set({ text: e.target.value })}
                    className={inputClass}
                />
            )}
            {draft.mode === 'between' && (
                <div className="flex items-center gap-2">
                    <input
                        autoFocus
                        type={f.kind === 'date' ? 'date' : 'number'}
                        step="any"
                        aria-label={t('filter.from', { label: f.label })}
                        value={draft.from}
                        onChange={(e) => set({ from: e.target.value })}
                        className={inputClass}
                    />
                    <span className="text-[12px] text-subtle">{t('filter.to')}</span>
                    <input
                        type={f.kind === 'date' ? 'date' : 'number'}
                        step="any"
                        aria-label={t('filter.until', { label: f.label })}
                        value={draft.to}
                        onChange={(e) => set({ to: e.target.value })}
                        className={inputClass}
                    />
                </div>
            )}
            {needsPick && (f.kind === 'select' || f.kind === 'multiselect') && (
                <div className="scrollbar-thin max-h-56 space-y-0.5 overflow-y-auto">
                    {(f.field?.options ?? []).map((option) => (
                        <label
                            key={option}
                            className="flex h-8 cursor-pointer items-center gap-2 rounded-md px-1.5 text-[13px] hover:bg-hover"
                        >
                            <input
                                type="checkbox"
                                className="size-3.5 accent-[var(--accent)]"
                                checked={draft.picked.includes(option)}
                                onChange={(e) =>
                                    set({
                                        picked: e.target.checked
                                            ? [...draft.picked, option]
                                            : draft.picked.filter((v) => v !== option),
                                    })
                                }
                            />
                            <span>{optionLabel(f.field ?? {}, option)}</span>
                        </label>
                    ))}
                </div>
            )}
            {needsPick && (f.kind === 'relation' || f.kind === 'relations') && f.field && (
                <RelationValues
                    target={f.field.target}
                    label={f.label}
                    picked={draft.picked}
                    known={known}
                    onChange={(picked, option) => {
                        if (option) {
                            setKnown((k) => ({ ...k, [option.id]: option.title ?? '' }));
                        }
                        set({ picked });
                    }}
                />
            )}
            <div className="flex justify-end gap-2 pt-1">
                <Button tone="ghost" size="sm" onClick={onCancel}>
                    {t('common.cancel')}
                </Button>
                <Button type="submit" size="sm" disabled={!conditions}>
                    {t('filter.apply')}
                </Button>
            </div>
        </form>
    );
}

// RelationValues picks records of the target collection, by search.
function RelationValues({
    target,
    label,
    picked,
    known,
    onChange,
}: {
    target: string;
    label: string;
    picked: string[];
    known: Record<string, string>;
    onChange: (picked: string[], option?: RelationOption) => void;
}) {
    const paths = usePaths();
    const [open, setOpen] = useState(picked.length === 0);
    const [initial, setInitial] = useState<RelationOption[]>([]);
    const [initialLoading, setInitialLoading] = useState(true);
    useEffect(() => {
        const controller = new AbortController();
        setInitialLoading(true);
        fetch(`${paths.root}/search?collection=${encodeURIComponent(target)}&q=${localeQuery()}`, {
            headers: { Accept: 'application/json' },
            signal: controller.signal,
        })
            .then((r) => (r.ok ? r.json() : { results: [] }))
            .then((data: { results: RelationOption[] }) => {
                setInitial(data.results.map((r) => ({ id: r.id, title: r.title })));
                setInitialLoading(false);
            })
            .catch(() => {
                if (!controller.signal.aborted) {
                    setInitialLoading(false);
                }
            });
        return () => controller.abort();
    }, [paths.root, target]);

    return (
        <div className="space-y-2">
            {picked.length > 0 && (
                <ul className="flex flex-wrap gap-1">
                    {picked.map((id) => (
                        <li
                            key={id}
                            className="inline-flex h-6 max-w-full items-center gap-1 rounded bg-hover ps-1.5 text-[12px]"
                        >
                            <span className="truncate">{known[id] || t('common.untitled')}</span>
                            <button
                                type="button"
                                onClick={() => onChange(picked.filter((p) => p !== id))}
                                aria-label={t('filter.unpick', { title: known[id] || t('common.untitled') })}
                                className="grid size-6 place-items-center text-subtle hover:text-fg"
                            >
                                <X className="size-3" aria-hidden />
                            </button>
                        </li>
                    ))}
                </ul>
            )}
            <div>
                {!open && (
                    <button
                        type="button"
                        onClick={() => setOpen(true)}
                        className="inline-flex h-7 items-center gap-1 rounded-md px-2 text-[12px] font-medium text-muted ring-1 ring-line-field hover:bg-hover hover:text-fg"
                    >
                        <Plus className="size-3.5" aria-hidden />
                        {t('filter.choose', { label: label.toLowerCase() })}
                    </button>
                )}
                {open && (
                    <RecordSearch
                        target={target}
                        label={label}
                        initial={initial}
                        initialLoading={initialLoading}
                        selected={picked}
                        onPick={(option) => {
                            const next = picked.includes(option.id)
                                ? picked.filter((p) => p !== option.id)
                                : [...picked, option.id];
                            onChange(next, option);
                        }}
                        onClose={() => setOpen(false)}
                        inline
                    />
                )}
            </div>
        </div>
    );
}

// --- Describing a filter ---------------------------------------------------

// describeFilter says what a filter keeps, as the text of its chip.
export function describeFilter(f: Filterable, conditions: ListFilter[], titles: Titles): string {
    const label = f.label;
    const d = draftOf(f, conditions);
    const value = (v: string): string => {
        if (f.kind === 'relation' || f.kind === 'relations') {
            const title = titles[f.path]?.[v];
            return title ? display(title) : t('common.untitled');
        }
        if (f.kind === 'date') {
            return formatDay(v);
        }
        return f.field?.options?.includes(v) ? optionLabel(f.field, v) : v;
    };
    // "is draft or published"; "has any of A, B, C" says its own quantifier.
    const values = formatList(d.picked.map(value), d.mode === 'in' || d.mode === 'nin' ? 'disjunction' : 'unit');
    switch (d.mode) {
        case 'empty':
            return f.kind === 'media' ? t('filter.says.noFile', { label }) : t('filter.says.empty', { label });
        case 'set':
            return f.kind === 'media' ? t('filter.says.hasFile', { label }) : t('filter.says.set', { label });
        case 'yes':
            return t('filter.says.yes', { label });
        case 'no':
            return t('filter.says.no', { label });
        case 'contains':
            return t('filter.says.contains', { label, value: d.text });
        case 'starts':
            return t('filter.says.starts', { label, value: d.text });
        case 'eq':
            return t('filter.says.is', { label, value: value(d.text) });
        case 'ne':
            return t('filter.says.isNot', { label, value: value(d.text) });
        case 'in':
            return t('filter.says.is', { label, value: values });
        case 'nin':
            return t('filter.says.isNot', { label, value: values });
        case 'any':
            return t('filter.says.hasAnyOf', { label, value: values });
        case 'all':
            return t('filter.says.hasAllOf', { label, value: values });
        case 'none':
            return t('filter.says.hasNoneOf', { label, value: values });
        case 'gt':
            return t('filter.says.moreThan', { label, value: d.text });
        case 'lt':
            return t('filter.says.lessThan', { label, value: d.text });
        case 'between': {
            const from = d.from && value(d.from);
            const to = d.to && value(d.to);
            if (from && to) {
                return t('filter.says.between', { label, from, to });
            }
            return from ? t('filter.says.from', { label, from }) : t('filter.says.until', { label, to });
        }
    }
}

// formatDay writes a YYYY-MM-DD day in the current language.
function formatDay(day: string): string {
    const [y, m, d] = day.split('-').map(Number);
    if (!y || !m || !d) {
        return day;
    }
    return new Date(y, m - 1, d).toLocaleDateString(formatLocale(), { dateStyle: 'medium' });
}

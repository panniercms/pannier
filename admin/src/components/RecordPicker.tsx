import { Check, ChevronsUpDown, Loader2, Search, X } from 'lucide-react';
import {
    useEffect,
    useId,
    useMemo,
    useRef,
    useState,
    type KeyboardEvent as ReactKeyboardEvent,
    type ReactNode,
} from 'react';

import { inputClass, SkeletonText } from '@/components/ui';
import { useDelayedFlag } from '@/lib/delayed';
import { t } from '@/lib/i18n';
import { localeQuery } from '@/lib/locales';
import { usePaths } from '@/lib/paths';
import type { RelationOption } from '@/types';

// useRecordSearch finds documents of one collection by text, through the
// admin's search endpoint. With no text it shows the initial documents the
// page already has (the first ones by title), so opening a picker is instant.
function useRecordSearch(target: string, query: string, initial: RelationOption[], enabled: boolean) {
    const paths = usePaths();
    const [results, setResults] = useState<RelationOption[]>(initial);
    const [loading, setLoading] = useState(false);

    useEffect(() => {
        if (!enabled) {
            return;
        }
        const q = query.trim();
        if (q === '') {
            setResults(initial);
            setLoading(false);
            return;
        }
        const controller = new AbortController();
        setLoading(true);
        const timer = window.setTimeout(() => {
            const url = `${paths.root}/search?collection=${encodeURIComponent(target)}&q=${encodeURIComponent(q)}${localeQuery()}`;
            fetch(url, { headers: { Accept: 'application/json' }, signal: controller.signal })
                .then((r) => (r.ok ? r.json() : { results: [] }))
                .then((data: { results: RelationOption[] }) => {
                    setResults(data.results.map((r) => ({ id: r.id, title: r.title, url: r.url })));
                    setLoading(false);
                })
                .catch(() => {});
        }, 150);
        return () => {
            controller.abort();
            window.clearTimeout(timer);
        };
    }, [enabled, query, target, paths.root, initial]);

    return { results, loading };
}

// toggledPick returns a many-to-many field's IDs after picking id: taken
// out when it is chosen, else added at the end unless the field holds the
// most it takes already (max, 0 for no limit), when nothing changes.
export function toggledPick(ids: string[], id: string, max: number): string[] {
    if (ids.includes(id)) {
        return ids.filter((x) => x !== id);
    }
    return max > 0 && ids.length >= max ? ids : [...ids, id];
}

// RecordSearch is the popover of a record picker: a search box over a list
// of documents. Arrow keys move, Enter picks, Escape closes.
export function RecordSearch({
    target,
    label,
    initial,
    selected,
    onPick,
    onClose,
    inline = false,
    initialLoading = false,
    exclude,
    full = false,
}: {
    target: string;
    label: string;
    initial: RelationOption[];
    selected: string[];
    onPick: (option: RelationOption) => void;
    onClose: () => void;
    // In the flow of a panel, such as a filter's editor, rather than over
    // what follows.
    inline?: boolean;
    // The initial documents are still on their way, for a picker that
    // fetches them when it opens.
    initialLoading?: boolean;
    // Documents that cannot be chosen, such as a page and the pages under
    // it, which cannot be its parent (ADR 0040).
    exclude?: string[];
    // The field holds the most it takes: documents not chosen are shown
    // but cannot be picked; chosen ones can still be taken out.
    full?: boolean;
}) {
    const [query, setQuery] = useState('');
    const [active, setActive] = useState(0);
    const found = useRecordSearch(target, query, initial, true);
    const searching = found.loading;
    const excluded = (exclude ?? []).join(',');
    const results = useMemo(
        () => (excluded ? found.results.filter((r) => !excluded.split(',').includes(r.id)) : found.results),
        [found.results, excluded],
    );
    const loading = searching || (initialLoading && query.trim() === '');
    // With nothing to show yet, skeleton rows stand where the documents
    // will be; over earlier matches, those stay, dimmed, while newer ones
    // are found. Both only after a moment, so a quick answer shows neither.
    const skeleton = useDelayedFlag(loading && results.length === 0);
    const stale = useDelayedFlag(loading && results.length > 0);
    const listId = useId();
    const list = useRef<HTMLUListElement>(null);

    useEffect(() => setActive(0), [results]);
    useEffect(() => {
        list.current?.querySelector('[data-active=true]')?.scrollIntoView({ block: 'nearest' });
    }, [active]);

    function onKeyDown(e: ReactKeyboardEvent) {
        if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
            e.preventDefault();
            if (results.length > 0) {
                const step = e.key === 'ArrowDown' ? 1 : -1;
                setActive((a) => (a + step + results.length) % results.length);
            }
        } else if (e.key === 'Enter') {
            e.preventDefault();
            const option = results[active];
            if (option && !(full && !selected.includes(option.id))) {
                onPick(option);
            }
        } else if (e.key === 'Escape') {
            e.preventDefault();
            e.stopPropagation();
            onClose();
        } else if (e.key === 'Tab') {
            onClose();
        }
    }

    return (
        <div
            className={`overflow-hidden rounded-lg border border-line bg-surface ${
                inline ? 'mt-1' : 'animate-pop absolute top-full end-0 start-0 z-40 mt-1 shadow-pop'
            }`}
        >
            <div className="flex items-center gap-2 border-b border-line px-2.5 focus-within:shadow-[inset_0_-2px_0_var(--accent)]">
                <Search className="size-4 shrink-0 text-subtle" aria-hidden />
                <input
                    autoFocus
                    role="combobox"
                    aria-expanded
                    aria-controls={listId}
                    aria-activedescendant={results[active] ? `${listId}-${results[active].id}` : undefined}
                    aria-label={t('picker.search', { label })}
                    placeholder={t('picker.searchPlaceholder', { label })}
                    value={query}
                    onChange={(e) => setQuery(e.target.value)}
                    onKeyDown={onKeyDown}
                    className="h-9 w-full bg-transparent text-[13px] outline-none placeholder:text-subtle"
                />
                {stale && <Loader2 className="size-4 shrink-0 animate-spin text-subtle" aria-hidden />}
            </div>
            <p className="sr-only" aria-live="polite">
                {skeleton || stale ? t('picker.loading', { label }) : ''}
            </p>
            <ul
                ref={list}
                id={listId}
                role="listbox"
                aria-label={label}
                aria-busy={loading || undefined}
                className={`scrollbar-thin max-h-64 overflow-y-auto p-1 transition-opacity ${stale ? 'opacity-55' : ''}`}
            >
                {results.map((option, i) => {
                    const isSelected = selected.includes(option.id);
                    const off = full && !isSelected;
                    return (
                        <li
                            key={option.id}
                            id={`${listId}-${option.id}`}
                            role="option"
                            aria-selected={isSelected}
                            aria-disabled={off || undefined}
                            data-active={i === active}
                            onMouseDown={(e) => e.preventDefault()}
                            onMouseEnter={() => setActive(i)}
                            onClick={() => !off && onPick(option)}
                            className={`flex h-8 items-center gap-2 rounded-md px-2 text-[13px] ${
                                i === active ? 'bg-hover' : ''
                            } ${off ? 'cursor-not-allowed text-subtle' : 'cursor-pointer'}`}
                        >
                            <span className="min-w-0 flex-1 truncate">{option.title || t('common.untitled')}</span>
                            {isSelected && <Check className="size-4 shrink-0 text-accent" aria-hidden />}
                        </li>
                    );
                })}
                {results.length === 0 && (loading || skeleton) && <SkeletonOptions shown={skeleton} />}
                {!loading && !skeleton && results.length === 0 && (
                    <li className="px-2 py-3 text-center text-[13px] text-muted">
                        {query.trim() === '' ? t('picker.nothingYet', { label }) : t('picker.noMatch', { label })}
                    </li>
                )}
            </ul>
        </div>
    );
}

// SkeletonOptions has the shape of a few documents in the list, while they
// are found. Before it is shown it keeps the room, unseen.
function SkeletonOptions({ shown }: { shown: boolean }) {
    return (
        <li role="presentation" aria-hidden="true" className={shown ? '' : 'invisible'}>
            {['70%', '52%', '61%', '45%'].map((width) => (
                <span key={width} className="flex h-8 items-center px-2">
                    <SkeletonText className="w-full text-[13px]" width={width} />
                </span>
            ))}
        </li>
    );
}

// usePopover closes a popover on a click outside its box.
export function usePopover() {
    const [open, setOpen] = useState(false);
    const box = useRef<HTMLDivElement>(null);
    useEffect(() => {
        if (!open) {
            return;
        }
        function away(e: MouseEvent) {
            if (!box.current?.contains(e.target as Node)) {
                setOpen(false);
            }
        }
        document.addEventListener('mousedown', away);
        return () => document.removeEventListener('mousedown', away);
    }, [open]);
    return { open, setOpen, box };
}

// RecordPicker chooses one document of the target collection.
export function RecordPicker({
    id,
    target,
    label,
    value,
    title,
    initial,
    required,
    disabled,
    describedBy,
    invalid,
    onChange,
    after,
    initialLoading = false,
    exclude,
}: {
    id: string;
    target: string;
    label: string;
    value: string;
    // The chosen document's title, when the page knows it.
    title: string | null | undefined;
    initial: RelationOption[];
    required: boolean;
    disabled: boolean;
    describedBy?: string;
    invalid?: boolean;
    onChange: (id: string | null, option?: RelationOption) => void;
    after?: ReactNode;
    // The initial documents are still on their way (RecordSearch).
    initialLoading?: boolean;
    exclude?: string[];
}) {
    const { open, setOpen, box } = usePopover();
    const trigger = useRef<HTMLButtonElement>(null);

    function close() {
        setOpen(false);
        trigger.current?.focus();
    }

    return (
        <div ref={box} className="relative flex gap-2">
            <div className="relative min-w-0 flex-1">
                <button
                    ref={trigger}
                    id={id}
                    type="button"
                    disabled={disabled}
                    aria-haspopup="listbox"
                    aria-expanded={open}
                    // The field's label and the chosen document: without
                    // the second, the label would hide the value (WCAG 4.1.2).
                    aria-labelledby={`${id}-label ${id}-value`}
                    aria-describedby={describedBy}
                    aria-invalid={invalid || undefined}
                    onClick={() => setOpen(!open)}
                    onKeyDown={(e) => {
                        if (e.key === 'ArrowDown' && !open) {
                            e.preventDefault();
                            setOpen(true);
                        }
                    }}
                    className={`${inputClass} flex h-[34px] items-center gap-2 text-start`}
                >
                    <span id={`${id}-value`} className={`min-w-0 flex-1 truncate ${value === '' ? 'text-subtle' : ''}`}>
                        {value === ''
                            ? t('picker.choose', { label: label.toLowerCase() })
                            : title || `${value.slice(0, 8)}…`}
                    </span>
                    <ChevronsUpDown className="size-4 shrink-0 text-subtle" aria-hidden />
                </button>
                {value !== '' && !required && !disabled && (
                    <button
                        type="button"
                        onClick={() => {
                            onChange(null);
                            // The button goes with the value; focus stays in the field.
                            trigger.current?.focus();
                        }}
                        className="absolute top-1/2 end-8 grid size-6 -translate-y-1/2 place-items-center rounded text-subtle hover:bg-hover hover:text-fg"
                        aria-label={t('picker.clear', { label: label.toLowerCase() })}
                        title={t('common.clear')}
                    >
                        <X className="size-3.5" aria-hidden />
                    </button>
                )}
                {open && (
                    <RecordSearch
                        target={target}
                        label={label}
                        initial={initial}
                        selected={value === '' ? [] : [value]}
                        onPick={(option) => {
                            onChange(option.id, option);
                            close();
                        }}
                        onClose={close}
                        initialLoading={initialLoading}
                        exclude={exclude}
                    />
                )}
            </div>
            {after}
        </div>
    );
}

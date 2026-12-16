import { router, usePage } from '@inertiajs/react';
import {
    Bell,
    CheckCheck,
    Clock,
    CornerDownLeft,
    House,
    Languages,
    LogOut,
    Monitor,
    Moon,
    PanelLeftClose,
    PanelLeftOpen,
    Plus,
    Search,
    Sun,
    UserRound,
    type LucideIcon,
} from 'lucide-react';
import { Fragment, useEffect, useId, useMemo, useRef, useState, type KeyboardEvent, type MouseEvent } from 'react';

import { publishTone, statusLabel } from '@/lib/drafts';
import { useDelayedFlag } from '@/lib/delayed';
import { display, timeAgo } from '@/lib/format';
import { t, type MessageKey } from '@/lib/i18n';
import { modKey } from '@/lib/keys';
import { localeQuery, useContentLocales } from '@/lib/locales';
import { announce, markAllRead } from '@/lib/notifications';
import { usePaths } from '@/lib/paths';
import { readRecent } from '@/lib/recent';
import type { Theme } from '@/lib/theme';
import { useTools } from '@/lib/tools';
import { collectionIcon } from '@/lib/collectionIcon';
import type { PublishStatus, SharedProps, Value } from '@/types';

import { nextTheme, sidebarKeys } from './Sidebar';
import { Badge, Dialog, Kbd, Skeleton, SkeletonText, Tile } from './ui';

// The command palette (⌘K) is the quickest way round the admin, as in
// Sanity and Shopify: type to find records in every collection you may
// read, or to jump to a collection or tool, create a document, or run a
// command. With nothing typed it shows the documents opened lately in this
// browser and the places you can go.

type Group = 'records' | 'recent' | 'goTo' | 'create' | 'actions';

const groupLabels: Record<Group, MessageKey> = {
    records: 'palette.group.records',
    recent: 'palette.group.recent',
    goTo: 'palette.group.goTo',
    create: 'palette.group.create',
    actions: 'palette.group.actions',
};

interface Item {
    id: string;
    group: Group;
    label: string;
    // The language of the label, when it is a record's title in a locale
    // other than the one on view.
    lang?: string;
    // Muted text at the right, such as the collection of a record.
    hint?: string;
    icon?: LucideIcon;
    tile?: { name: string; label: string };
    status?: PublishStatus;
    // A key combination that does the same, shown at the right.
    keys?: string;
    // Where it goes, or what it does.
    href?: string;
    run?: () => void;
}

// What GET {path}/search sends for each match (internal/adminui/search.go).
interface Result {
    collection: string;
    collectionLabel: string;
    singular: string;
    id: string;
    title: Value;
    status?: PublishStatus;
    // For a localized title, the locale whose title matched and is sent.
    locale?: string;
}

export interface PaletteProps {
    open: boolean;
    onClose: () => void;
    path: string;
    theme: Theme;
    onTheme: (theme: Theme) => void;
    // The current area's list column (Sidebar.tsx), when it has one.
    list?: { shown: boolean; onChange: (shown: boolean) => void };
}

export default function CommandPalette(props: PaletteProps) {
    return (
        <Dialog
            open={props.open}
            onClose={props.onClose}
            title={t('palette.title')}
            className="top-[12vh] mt-0 max-w-xl self-start"
        >
            <Palette {...props} />
        </Dialog>
    );
}

function Palette({ onClose, path, theme, onTheme, list }: PaletteProps) {
    const { pannier, auth } = usePage<SharedProps>().props;
    const paths = usePaths();
    const tools = useTools();
    const { current: viewLocale, defaultCode: defaultLocale } = useContentLocales();
    const listId = useId();
    const [query, setQuery] = useState('');
    // The matches, and the text they were found for.
    const [found, setFound] = useState<{ q: string; results: Result[] }>({ q: '', results: [] });
    const [loading, setLoading] = useState(false);
    // The highlighted item, by ID, so results arriving below it do not
    // move the highlight.
    const [activeId, setActiveId] = useState<string | null>(null);
    const listRef = useRef<HTMLUListElement>(null);
    const q = query.trim();
    // Matches for earlier text stay until the new ones arrive.
    // While a search runs with no matches on view, skeleton rows stand
    // where the records will be; over earlier matches, the spinner in the
    // box says that newer ones are coming. Records that arrive while the
    // skeleton is held for its minimum wait for it, so nothing jumps.
    const searching = q !== '' && found.q !== q;
    const skeleton = useDelayedFlag(searching && found.results.length === 0);
    const refreshing = useDelayedFlag(searching && found.results.length > 0);
    const results = skeleton ? [] : found.results;

    // Search records a moment after the last key.
    useEffect(() => {
        if (q === '') {
            setFound({ q: '', results: [] });
            setLoading(false);
            return;
        }
        const controller = new AbortController();
        const timer = window.setTimeout(() => {
            setLoading(true);
            fetch(`${path}/search?q=${encodeURIComponent(q)}${localeQuery()}`, {
                headers: { Accept: 'application/json' },
                credentials: 'same-origin',
                signal: controller.signal,
            })
                .then((r) => (r.ok ? (r.json() as Promise<{ results: Result[] }>) : { results: [] }))
                .then((data) => {
                    setFound({ q, results: data.results });
                    setLoading(false);
                })
                .catch(() => {
                    // Aborted by the next key, or offline: keep what is shown.
                });
        }, 150);
        return () => {
            controller.abort();
            window.clearTimeout(timer);
        };
    }, [q, path]);

    // The recent list is read once, when the palette opens.
    const [recent] = useState(() => (auth.user ? readRecent(auth.user.id) : []));

    const items = useMemo(() => {
        const lower = q.toLowerCase();
        const matches = (...labels: string[]) => lower === '' || labels.some((l) => l.toLowerCase().includes(lower));
        const byName = new Map(pannier.collections.map((c) => [c.name, c]));
        const out: Item[] = [];

        // Recent documents, with nothing typed. Those of collections the
        // user may no longer read are left out.
        if (lower === '') {
            for (const d of recent) {
                const c = byName.get(d.collection);
                if (!c) {
                    continue;
                }
                out.push({
                    id: `recent:${d.collection}:${d.id}`,
                    group: 'recent',
                    label: d.title || (c.single ? c.label : t('common.untitled')),
                    hint: t('palette.recentHint', { collection: c.label, when: timeAgo(d.at) }),
                    tile: { name: c.name, label: c.label },
                    href: `${path}/collections/${d.collection}/${d.id}`,
                });
            }
        }

        // Places: home, every collection, the tools and your account.
        const places: Item[] = [
            { id: 'go:home', group: 'goTo', label: t('palette.goHome'), icon: House, href: paths.home },
            ...pannier.collections.map((c): Item => ({
                id: `go:${c.name}`,
                group: 'goTo',
                label: c.label,
                // A group the developer named says so, as the rail does;
                // Content, the default, goes without.
                hint: c.group ? c.groupLabel : undefined,
                icon: collectionIcon(c.name, c.single, c.icon),
                href: paths.collection(c.name, false),
            })),
            ...tools.map((tool): Item => ({
                id: `go:${tool.id}`,
                group: 'goTo',
                label: tool.label,
                // Settings says so, as the rail does.
                hint: tool.group === 'settings' ? t('shell.settingsGroup') : undefined,
                icon: tool.icon,
                href: tool.href,
            })),
            { id: 'go:account', group: 'goTo', label: t('palette.goAccount'), icon: UserRound, href: paths.account },
            {
                id: 'go:notifications',
                group: 'goTo',
                label: t('notifications.title'),
                icon: Bell,
                href: paths.notifications,
            },
        ];
        out.push(...places.filter((p) => matches(p.label, p.hint ?? '')));

        if (lower === '') {
            return out;
        }

        // A title that matched in another language than the one on view
        // says which, and opens the editor in it.
        const localeLabel = (code: string) => pannier.locales?.find((l) => l.code === code)?.label ?? code;
        for (const r of results) {
            const other = r.locale && r.locale !== viewLocale ? r.locale : '';
            const inLocale = r.locale && r.locale !== defaultLocale ? `?locale=${encodeURIComponent(r.locale)}` : '';
            out.push({
                id: `record:${r.collection}:${r.id}`,
                group: 'records',
                label: display(r.title) || t('common.untitled'),
                lang: other || undefined,
                hint: other
                    ? t('palette.recordHintLocale', { collection: r.collectionLabel, locale: localeLabel(other) })
                    : r.collectionLabel,
                tile: { name: r.collection, label: r.collectionLabel },
                status: r.status,
                href: `${path}/collections/${r.collection}/${r.id}${inLocale}`,
            });
        }

        // A single collection is created by opening it, so it has no "New".
        for (const c of pannier.collections) {
            if (c.single || !c.canCreate) {
                continue;
            }
            const label = t('collection.new', { singular: c.singular.toLowerCase() });
            if (matches(label, c.label)) {
                out.push({
                    id: `new:${c.name}`,
                    group: 'create',
                    label,
                    icon: Plus,
                    tile: { name: c.name, label: c.label },
                    href: `${path}/collections/${c.name}/new`,
                });
            }
        }

        const themeLabel: Record<Theme, MessageKey> = {
            light: 'palette.themeLight',
            dark: 'palette.themeDark',
            system: 'palette.themeSystem',
        };
        const next = nextTheme[theme];
        const actions: Item[] = [
            {
                id: 'action:theme',
                group: 'actions',
                label: t(themeLabel[next]),
                icon: next === 'dark' ? Moon : next === 'light' ? Sun : Monitor,
                run: () => onTheme(next),
            },
            ...(list
                ? [
                      {
                          id: 'action:list',
                          group: 'actions',
                          label: list.shown ? t('palette.hideList') : t('palette.showList'),
                          icon: list.shown ? PanelLeftClose : PanelLeftOpen,
                          keys: sidebarKeys,
                          run: () => list.onChange(!list.shown),
                      } satisfies Item,
                  ]
                : []),
            // Opens the Language card of your account (ADR 0036).
            {
                id: 'action:language',
                group: 'actions',
                label: t('palette.changeLanguage'),
                icon: Languages,
                href: `${paths.account}#language`,
            },
            // Marks every notification read (ADR 0042), with no visit.
            {
                id: 'action:readNotifications',
                group: 'actions',
                label: t('palette.markNotificationsRead'),
                icon: CheckCheck,
                run: () => {
                    void markAllRead(path)
                        .then(() => announce(t('notifications.allRead')))
                        .catch(() => undefined);
                },
            },
            {
                id: 'action:signOut',
                group: 'actions',
                label: t('palette.signOut'),
                icon: LogOut,
                run: () => router.post(`${path}/logout`),
            },
        ];
        out.push(...actions.filter((a) => matches(a.label)));
        return out;
    }, [q, results, recent, pannier, path, paths, tools, viewLocale, defaultLocale, theme, onTheme, list]);

    // Typing starts again from the top.
    useEffect(() => setActiveId(null), [q]);
    const at = items.findIndex((item) => item.id === activeId);
    const active = at < 0 ? 0 : at;
    const activeItem = items[active];

    useEffect(() => {
        listRef.current?.querySelector('[aria-selected=true]')?.scrollIntoView({ block: 'nearest' });
    }, [active, items]);

    function choose(item: Item | undefined, newTab = false) {
        if (!item) {
            return;
        }
        if (item.href && newTab) {
            window.open(item.href, '_blank', 'noopener');
            return;
        }
        onClose();
        if (item.href) {
            router.visit(item.href);
        } else {
            item.run?.();
        }
    }

    function move(by: number) {
        if (items.length === 0) {
            return;
        }
        const next = (active + by + items.length) % items.length;
        setActiveId(items[next]?.id ?? null);
    }

    function onKeyDown(e: KeyboardEvent) {
        if (e.key === 'ArrowDown' || (e.ctrlKey && e.key === 'n')) {
            e.preventDefault();
            move(1);
        } else if (e.key === 'ArrowUp' || (e.ctrlKey && e.key === 'p')) {
            e.preventDefault();
            move(-1);
        } else if (e.key === 'Home' && e.ctrlKey) {
            e.preventDefault();
            setActiveId(items[0]?.id ?? null);
        } else if (e.key === 'End' && e.ctrlKey) {
            e.preventDefault();
            setActiveId(items[items.length - 1]?.id ?? null);
        } else if (e.key === 'Enter') {
            e.preventDefault();
            choose(activeItem, e.metaKey || e.ctrlKey);
        }
    }

    function onItemClick(e: MouseEvent, item: Item) {
        choose(item, e.metaKey || e.ctrlKey);
    }

    // The items in their groups, in the order they were added.
    const groups: { group: Group; items: { item: Item; index: number }[] }[] = [];
    items.forEach((item, index) => {
        const last = groups[groups.length - 1];
        if (last && last.group === item.group) {
            last.items.push({ item, index });
        } else {
            groups.push({ group: item.group, items: [{ item, index }] });
        }
    });

    // Matching records are listed after the places, so their skeleton
    // stands there too.
    const firstAfterPlaces = groups.findIndex((g) => g.group !== 'goTo');
    const skeletonAt = firstAfterPlaces < 0 ? groups.length : firstAfterPlaces;

    return (
        <div onKeyDown={onKeyDown}>
            <div className="flex items-center gap-2.5 border-b border-line px-4 focus-within:shadow-[inset_0_-2px_0_var(--accent)]">
                <Search className="size-4 shrink-0 text-subtle" aria-hidden />
                <input
                    autoFocus
                    role="combobox"
                    aria-expanded="true"
                    aria-controls={listId}
                    aria-autocomplete="list"
                    aria-activedescendant={activeItem ? `${listId}-${active}` : undefined}
                    aria-label={t('palette.inputLabel')}
                    value={query}
                    onChange={(e) => setQuery(e.target.value)}
                    placeholder={t('palette.inputPlaceholder')}
                    className="h-12 flex-1 bg-transparent text-[15px] placeholder:text-subtle focus:outline-none"
                />
                {refreshing && !skeleton && (
                    <span
                        className="size-3 animate-spin rounded-full border-2 border-line border-t-accent"
                        aria-hidden
                    />
                )}
            </div>
            <p className="sr-only" aria-live="polite">
                {q === '' ? '' : loading ? t('palette.searching') : t('palette.resultCount', { count: items.length })}
            </p>
            <ul
                id={listId}
                ref={listRef}
                role="listbox"
                aria-busy={searching || undefined}
                aria-label={t('palette.title')}
                className="scrollbar-thin max-h-[min(60vh,32rem)] overflow-y-auto p-1.5"
            >
                {items.length === 0 &&
                    (searching || skeleton ? (
                        // Before the skeleton shows, it keeps its room
                        // unseen, rather than saying "nothing found".
                        <SkeletonRows shown={skeleton} />
                    ) : (
                        <li role="presentation" className="px-3 py-8 text-center text-[13px] text-muted">
                            {t('palette.nothingFound', { query: q })}
                        </li>
                    ))}
                {groups.map(({ group, items: entries }, gi) => (
                    <Fragment key={group}>
                        {/* Records come after the places. */}
                        {skeleton && gi === skeletonAt && <SkeletonRows shown />}
                        <li role="presentation">
                            <p
                                id={`${listId}-${group}`}
                                className="px-2.5 pt-2.5 pb-1 text-[12px] font-medium text-subtle"
                                aria-hidden
                            >
                                {t(groupLabels[group])}
                            </p>
                            <ul role="group" aria-labelledby={`${listId}-${group}`}>
                                {entries.map(({ item, index }) => (
                                    <Option
                                        key={item.id}
                                        id={`${listId}-${index}`}
                                        item={item}
                                        query={group === 'records' || group === 'goTo' || group === 'create' ? q : ''}
                                        active={index === active}
                                        onHover={() => setActiveId(item.id)}
                                        onClick={(e) => onItemClick(e, item)}
                                    />
                                ))}
                            </ul>
                        </li>
                    </Fragment>
                ))}
                {skeleton && items.length > 0 && skeletonAt === groups.length && <SkeletonRows shown />}
            </ul>
            {/* Keys mean nothing on a touch screen. */}
            <div className="flex flex-wrap items-center gap-x-3 gap-y-1 border-t border-line bg-raised px-4 py-2 text-[12px] text-subtle pointer-coarse:hidden">
                <span className="flex items-center gap-1">
                    <Kbd>↑</Kbd>
                    <Kbd>↓</Kbd> {t('palette.hintMove')}
                </span>
                <span className="flex items-center gap-1">
                    <Kbd>↵</Kbd> {t('palette.hintOpen')}
                </span>
                <span className="hidden items-center gap-1 sm:flex">
                    <Kbd>{modKey}</Kbd>
                    <Kbd>↵</Kbd> {t('palette.hintNewTab')}
                </span>
                <span className="flex items-center gap-1">
                    {/* i18n-ignore: a key name */}
                    <Kbd>esc</Kbd> {t('palette.hintClose')}
                </span>
            </div>
        </div>
    );
}

function Option({
    id,
    item,
    query,
    active,
    onHover,
    onClick,
}: {
    id: string;
    item: Item;
    query: string;
    active: boolean;
    onHover: () => void;
    onClick: (e: MouseEvent) => void;
}) {
    const Icon = item.icon;
    return (
        <li
            id={id}
            role="option"
            aria-selected={active}
            // Only a pointer that moves chooses a row: the list redrawing
            // under a resting pointer (typing, scrolling) fires mousemove
            // with no movement, which would take the keyboard's row away.
            onMouseMove={active ? undefined : (e) => (e.movementX !== 0 || e.movementY !== 0) && onHover()}
            onClick={onClick}
            onAuxClick={(e) => {
                // A middle click opens a link in a new tab, as on a link.
                if (e.button === 1 && item.href) {
                    e.preventDefault();
                    window.open(item.href, '_blank', 'noopener');
                }
            }}
            className={`flex h-9 cursor-pointer items-center gap-2.5 rounded-md px-2.5 text-[13px] ${
                active ? 'bg-accent-soft text-accent-text' : 'text-fg hover:bg-hover/60'
            }`}
        >
            {item.tile && item.group !== 'create' ? (
                <Tile name={item.tile.name} label={item.tile.label} size="sm" />
            ) : Icon ? (
                <span className="grid size-5 shrink-0 place-items-center">
                    <Icon className="size-4 opacity-70" aria-hidden />
                </span>
            ) : (
                <span className="size-5 shrink-0" />
            )}
            <span className="min-w-0 flex-1 truncate" lang={item.lang}>
                <Highlight text={item.label} query={query} />
            </span>
            {item.status && item.status !== 'published' && (
                <Badge tone={publishTone(item.status)}>{statusLabel(item.status)}</Badge>
            )}
            {item.hint && (
                <span className={`max-w-[40%] shrink-0 truncate text-[12px] ${active ? 'opacity-80' : 'text-subtle'}`}>
                    {item.hint}
                </span>
            )}
            {item.keys && <Kbd>{item.keys}</Kbd>}
            {item.group === 'recent' && !active && <Clock className="size-3.5 shrink-0 text-subtle" aria-hidden />}
            {active && <CornerDownLeft className="size-3.5 shrink-0 opacity-60" aria-hidden />}
        </li>
    );
}

// Highlight marks every place the query occurs in the text, ignoring case.
function Highlight({ text, query }: { text: string; query: string }) {
    const q = query.toLowerCase();
    if (q === '') {
        return <>{text}</>;
    }
    const lower = text.toLowerCase();
    const parts: { text: string; match: boolean }[] = [];
    let at = 0;
    for (let i = lower.indexOf(q); i >= 0 && q.length > 0; i = lower.indexOf(q, at)) {
        if (i > at) {
            parts.push({ text: text.slice(at, i), match: false });
        }
        parts.push({ text: text.slice(i, i + q.length), match: true });
        at = i + q.length;
    }
    if (at < text.length) {
        parts.push({ text: text.slice(at), match: false });
    }
    return (
        <>
            {parts.map((part, i) =>
                part.match ? (
                    <mark key={i} className="bg-transparent font-semibold text-current">
                        {part.text}
                    </mark>
                ) : (
                    <span key={i}>{part.text}</span>
                ),
            )}
        </>
    );
}

// SkeletonRows has the shape of a few matching records under their
// heading, while they are searched for. Before it is shown it keeps its
// room, unseen.
function SkeletonRows({ shown }: { shown: boolean }) {
    return (
        <li role="presentation" aria-hidden="true" className={shown ? '' : 'invisible'}>
            <SkeletonText className="px-2.5 pt-2.5 pb-1 text-[12px]" width="4.5rem" />
            {['62%', '48%', '55%'].map((width) => (
                <div key={width} className="flex h-9 items-center gap-2.5 px-2.5">
                    <Skeleton width={20} height={20} />
                    <span className="min-w-0 flex-1">
                        <SkeletonText className="text-[13px]" width={width} />
                    </span>
                    <SkeletonText className="text-[12px]" width="4rem" />
                </div>
            ))}
        </li>
    );
}

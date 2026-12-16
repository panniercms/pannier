import { Link, router, usePage } from '@inertiajs/react';
import {
    Bell,
    House,
    Layers,
    LibraryBig,
    LogOut,
    Monitor,
    Moon,
    PanelLeftClose,
    PanelLeftOpen,
    Search,
    Settings,
    Sun,
    UserRound,
    X,
    type LucideIcon,
} from 'lucide-react';
import { useCallback, useId, useState } from 'react';

import { collectionIcon } from '@/lib/collectionIcon';
import { formatNumber, t } from '@/lib/i18n';
import { isMac, modKey } from '@/lib/keys';
import { usePaths } from '@/lib/paths';
import type { Theme } from '@/lib/theme';
import { isCurrentTool, useTools } from '@/lib/tools';
import type { CollectionMeta, CollectionSummary, SharedProps } from '@/types';

import { useUnread } from '@/lib/notifications';

import { countText, NotificationBell, NotificationsPanel, panelClass } from './Notifications';
import { Avatar, IconButton, Kbd, Menu, Popover, searchInputClass } from './ui';

// The admin's navigation (ADR 0022; variant B of the note of 2026-12-11):
// an icon rail and a list column, as in Mail or Xcode.
//
// The rail, always there from the md breakpoint, holds the site's logo and
// one item per area: Dashboard, each group of collections (Content, and those
// the developer names with schema.Collection's Group), the tools of everyone's
// work (Media, Activity, My reviews, Releases, Submissions), then Settings.
// Search sits under the logo; the notifications bell and the account at the
// bottom. The bell carries the unread count, as in the phone's header; the
// account menu still starts with Notifications (the owner's request of
// 2026-12-11), and in the drawer the avatar carries the unread dot.
// Each item is a line icon with its name under it, as text.
//
// An area of more than one page (a group, Settings) has a list column beside
// the rail: its name, then its pages with line icons and counts. A record's
// page (the editor) hides the column, to give the form room; "Show list"
// brings it back. The browser remembers both choices (pannier.sidebar).
//
// Below md, a slim header opens a drawer with every area and, under each,
// its pages.

const storageKey = 'pannier.sidebar';

// From this many pages an area's list offers a filter above them.
const filterFrom = 12;

interface Saved {
    // The list column on pages other than a record's: shown unless false.
    list?: boolean;
    // The list column on a record's page: hidden unless true.
    recordList?: boolean;
}

function readSaved(): Saved {
    try {
        const saved = JSON.parse(localStorage.getItem(storageKey) ?? '{}') as Saved;
        return typeof saved === 'object' && saved !== null ? saved : {};
    } catch {
        return {};
    }
}

function save(change: Saved) {
    try {
        localStorage.setItem(storageKey, JSON.stringify({ ...readSaved(), ...change }));
    } catch {
        // Private windows and blocked storage forget the choice.
    }
}

// useListColumn returns whether the list column is shown on a record's page
// (record) or elsewhere, and a setter that remembers the choice for that
// kind of page in this browser.
export function useListColumn(record: boolean): [boolean, (shown: boolean) => void] {
    const [saved, setSaved] = useState(readSaved);
    const shown = record ? saved.recordList === true : saved.list !== false;
    const choose = useCallback(
        (next: boolean) => {
            const change = record ? { recordList: next } : { list: next };
            save(change);
            setSaved((s) => ({ ...s, ...change }));
        },
        [record],
    );
    return [shown, choose];
}

export const sidebarKeys = `${modKey}\\`;

export const nextTheme: Record<Theme, Theme> = { system: 'light', light: 'dark', dark: 'system' };

type CollectionItem = SharedProps['pannier']['collections'][number];

// A group of collections: its name ('' for Content), its label in the
// person's language, and its collections in the developer's order.
interface Group {
    id: string;
    label: string;
    collections: CollectionItem[];
}

// groupCollections puts the collections in their groups, the groups in the
// order their first collection comes.
export function groupCollections(collections: CollectionItem[]): Group[] {
    const groups: Group[] = [];
    const byId = new Map<string, Group>();
    for (const c of collections) {
        const id = c.group ?? '';
        let g = byId.get(id);
        if (!g) {
            g = { id, label: (id && c.groupLabel) || id || t('nav.content'), collections: [] };
            byId.set(id, g);
            groups.push(g);
        }
        g.collections.push(c);
    }
    return groups;
}

// A page in an area's list.
export interface NavItem {
    id: string;
    label: string;
    href: string;
    icon: LucideIcon;
    current: boolean;
    // A collection's number of records, when the page sent counts.
    count?: number;
    // A collection of one record.
    single?: boolean;
}

// An area of the rail. One with items has a list column; one without is a
// single page.
export interface Area {
    id: string;
    label: string;
    // The rail's name, when shorter than label (nav.short.*).
    short?: string;
    icon: LucideIcon;
    href: string;
    current: boolean;
    items: NavItem[];
    // Settings comes last in the rail.
    end?: boolean;
}

// useAreas returns the rail's areas for the signed-in person, and the one
// the current page is in (none on Account or Notifications).
export function useAreas(): { areas: Area[]; current?: Area; record: boolean } {
    const page = usePage<SharedProps & { collection?: CollectionMeta; collections?: CollectionSummary[] }>();
    const { pannier } = page.props;
    const paths = usePaths();
    const tools = useTools();
    const component = page.component;
    const collection = page.props.collection?.name;
    const summaries = page.props.collections;

    // The open collection.
    const active = ['Collection', 'Document', 'Strings', 'Submissions'].includes(component) ? collection : undefined;
    // Content pages send each collection's count; other pages do not.
    const counts = new Map<string, number>();
    for (const c of summaries ?? []) {
        counts.set(c.name, c.count);
    }

    const areas: Area[] = [
        {
            id: 'home',
            label: t('shell.home'),
            icon: House,
            href: paths.home,
            current: component === 'Home',
            items: [],
        },
    ];
    for (const g of groupCollections(pannier.collections)) {
        const items = g.collections.map((c) => {
            const here = c.name === active;
            return {
                id: c.name,
                label: c.label,
                href: paths.collection(c.name, here),
                icon: collectionIcon(c.name, c.single, c.icon),
                current: here,
                count: counts.get(c.name),
                single: c.single,
            };
        });
        const here = items.find((i) => i.current);
        areas.push({
            id: `group:${g.id}`,
            label: g.label,
            icon: g.id === '' ? LibraryBig : Layers,
            href: (here ?? items[0]).href,
            current: here !== undefined,
            items,
        });
    }
    for (const tool of tools.filter((tool) => tool.group === 'main')) {
        areas.push({
            id: tool.id,
            label: tool.label,
            short: tool.short,
            icon: tool.icon,
            href: tool.href,
            current: isCurrentTool(tool, component),
            items: [],
        });
    }
    const settings: NavItem[] = tools
        .filter((tool) => tool.group === 'settings')
        .map((tool) => ({
            id: tool.id,
            label: tool.label,
            href: tool.href,
            icon: tool.icon,
            current: isCurrentTool(tool, component),
        }));
    if (settings.length > 0) {
        // The site's own settings (its name, tagline and look) are a
        // document, by convention the single collection named "settings".
        // People look for them under Settings, so its first entry opens the
        // same document as its own group does (the owner's choice for review
        // finding 33). The group stays the document's area, so this entry is
        // never marked current, and the rail's Settings still opens Users.
        const site = pannier.collections.find((c) => c.single && c.name === 'settings');
        areas.push({
            id: 'settings',
            label: t('shell.settingsGroup'),
            short: t('nav.short.settings'),
            icon: Settings,
            href: settings[0].href,
            current: settings.some((i) => i.current),
            items: site
                ? [
                      {
                          id: 'site-settings',
                          label: t('nav.siteSettings'),
                          href: paths.collection(site.name, false),
                          icon: collectionIcon(site.name, true, site.icon),
                          current: false,
                          single: true,
                      },
                      ...settings,
                  ]
                : settings,
            end: true,
        });
    }
    return {
        areas,
        current: areas.find((a) => a.current),
        // A record's page, where the list column is hidden unless asked.
        // A single document is its collection's only page, so it is not.
        record: component === 'Document' && page.props.collection?.single !== true,
    };
}

// --- The rail --------------------------------------------------------------

export interface RailProps {
    areas: Area[];
    onSearch: () => void;
    theme: Theme;
    onTheme: (theme: Theme) => void;
    className?: string;
}

export function Rail({ areas, onSearch, theme, onTheme, className = '' }: RailProps) {
    const { pannier } = usePage<SharedProps>().props;
    const paths = usePaths();
    return (
        <aside className={`w-[4.5rem] shrink-0 flex-col items-center bg-shell pt-3 pb-2 ${className}`}>
            <Link
                href={paths.home}
                className="mb-2 grid size-9 shrink-0 place-items-center rounded-[10px]"
                aria-label={pannier.name}
                title={pannier.name}
            >
                <Logo className="size-7" />
            </Link>
            <nav
                aria-label={t('shell.mainNav')}
                className="scrollbar-thin flex min-h-0 w-full flex-1 flex-col items-center overflow-y-auto px-1 py-1"
            >
                {/* A grid of equal rows: when a name takes two lines, every
                    item grows with it, so the icons keep one rhythm. */}
                <ul className="grid w-full auto-rows-fr gap-0.5">
                    {/* Search is the rail's first item, drawn like the areas.
                        Its name starts with the word it shows (WCAG 2.5.3). */}
                    <li>
                        <button
                            type="button"
                            onClick={onSearch}
                            aria-label={t('shell.searchPlaceholder')}
                            aria-keyshortcuts={isMac ? 'Meta+K' : 'Control+K'}
                            title={t('shell.searchPlaceholder')}
                            className={`${railItemClass} text-muted hover:bg-shell-hover hover:text-fg`}
                        >
                            <Search className="size-[1.125rem] shrink-0" strokeWidth={1.75} aria-hidden />
                            <span className={railLabelClass}>{t('shell.search')}</span>
                        </button>
                    </li>
                    {areas.map((area) => (
                        <li key={area.id}>
                            <RailLink area={area} />
                        </li>
                    ))}
                </ul>
            </nav>
            <div className="flex w-full shrink-0 flex-col items-center gap-1 pt-2">
                {/* The bell, as in the phone's header (review finding 31):
                    review requests and failed schedules are found where
                    people look for them. The account menu keeps its item. */}
                {/* Across the rail's width, so its panel opens clear of the
                    rail, as the account's does. */}
                <div className="self-stretch">
                    <NotificationBell side="end" align="end" className="mx-auto size-9 rounded-full" />
                </div>
                <AccountMenu compact theme={theme} onTheme={onTheme} />
            </div>
        </aside>
    );
}

// railItemClass draws one item of the rail: a line icon with its name under
// it, at the top of its row. The name has the item's full width, about
// 64 px: a word wider than that gets a shorter rail name in its language
// (nav.short.*) rather than a hyphen.
const railItemClass =
    'flex size-full flex-col items-center justify-start gap-0.5 rounded-[10px] pt-1.5 pb-1 text-center text-[10px] leading-tight font-medium tracking-tight transition-colors';

// railLabelClass is an item's name: centred, up to two lines, broken only
// between words (a single word breaks only when it would be cut off).
const railLabelClass = 'line-clamp-2 max-w-full break-words hyphens-none';

// RailLink is an area in the rail: its line icon with its name under it.
// The name is real text, so it names the link. An area with a list is
// marked as where you are (aria-current="true") on any of its pages; a
// single page as the page.
function RailLink({ area }: { area: Area }) {
    const Icon = area.icon;
    const current = area.current ? (area.items.length > 0 ? 'true' : 'page') : undefined;
    return (
        <Link
            href={area.href}
            aria-current={current}
            title={area.short && area.short !== area.label ? area.label : undefined}
            className={`${railItemClass} ${
                area.current ? 'bg-shell-active text-fg' : 'text-muted hover:bg-shell-hover hover:text-fg'
            }`}
        >
            <Icon className="size-[1.125rem] shrink-0" strokeWidth={1.75} aria-hidden />
            <span className={railLabelClass}>{area.short ?? area.label}</span>
        </Link>
    );
}

// --- The list column -------------------------------------------------------

// ListColumn is the current area's pages beside the rail: the area's name,
// a button that narrows the column, and the pages. Narrowed (compact), it
// keeps only the pages' icons, each named by its page, so you can still
// move between them; the same button widens it again.
export function ListColumn({
    area,
    compact,
    onToggle,
    className = '',
}: {
    area: Area;
    compact: boolean;
    onToggle: () => void;
    className?: string;
}) {
    const id = useId();
    const toggle = (
        <IconButton
            icon={compact ? PanelLeftOpen : PanelLeftClose}
            label={t(compact ? 'shell.showList' : 'shell.hideList', { keys: sidebarKeys })}
            aria-keyshortcuts={isMac ? 'Meta+\\' : 'Control+\\'}
            aria-expanded={!compact}
            onClick={onToggle}
            className="hover:bg-shell-hover"
        />
    );
    return (
        <nav
            aria-labelledby={`${id}-title`}
            className={`${compact ? 'w-14' : 'w-[12.5rem]'} shrink-0 flex-col border-s border-line bg-shell ${className}`}
        >
            <div className={`flex h-14 shrink-0 items-center gap-1 pt-1 ${compact ? 'justify-center' : 'pe-2 ps-4'}`}>
                <p
                    id={`${id}-title`}
                    className={compact ? 'sr-only' : 'min-w-0 flex-1 truncate text-[15px] font-semibold tracking-tight'}
                >
                    {area.label}
                </p>
                {toggle}
            </div>
            {compact ? (
                <ul className="scrollbar-thin min-h-0 flex-1 space-y-px overflow-y-auto px-2 pb-3">
                    {area.items.map((item) => (
                        <li key={item.id}>
                            <ItemLink item={item} compact />
                        </li>
                    ))}
                </ul>
            ) : (
                <AreaItems area={area} className="scrollbar-thin min-h-0 flex-1 overflow-y-auto px-2 pb-3" />
            )}
        </nav>
    );
}

// AreaItems lists an area's pages, with a filter above a long list.
function AreaItems({ area, className = '', labelledBy }: { area: Area; className?: string; labelledBy?: string }) {
    const id = useId();
    const [query, setQuery] = useState('');
    const filtered = area.items.length >= filterFrom;
    const q = query.trim().toLowerCase();
    const shown = q ? area.items.filter((i) => i.label.toLowerCase().includes(q)) : area.items;
    return (
        <div className={className}>
            {filtered && (
                <div className="px-1 pb-2">
                    <label htmlFor={`${id}-filter`} className="sr-only">
                        {t('nav.filterCollections')}
                    </label>
                    <input
                        id={`${id}-filter`}
                        type="search"
                        value={query}
                        onChange={(e) => setQuery(e.target.value)}
                        onKeyDown={(e) => {
                            if (e.key === 'Escape' && query) {
                                e.preventDefault();
                                setQuery('');
                            }
                        }}
                        placeholder={t('nav.filterCollections')}
                        className={`${searchInputClass} h-7 px-3 text-[12px]`}
                    />
                </div>
            )}
            <ul aria-labelledby={labelledBy} className="space-y-px">
                {shown.map((item) => (
                    <li key={item.id}>
                        <ItemLink item={item} />
                    </li>
                ))}
            </ul>
            {q !== '' && shown.length === 0 && (
                <p role="status" className="px-2 py-2 text-[12px] text-muted">
                    {t('nav.noMatch', { query })}
                </p>
            )}
        </div>
    );
}

// ItemLink is one page of an area: its line icon, its name, and a
// collection's count (none for a single document).
function ItemLink({ item, compact = false }: { item: NavItem; compact?: boolean }) {
    const Icon = item.icon;
    const here = item.current;
    if (compact) {
        // Only the icon shows; the page's name is the link's text for
        // screen readers and its tooltip for the pointer.
        return (
            <Link
                href={item.href}
                aria-current={here ? 'page' : undefined}
                title={item.label}
                className={`grid h-9 w-full place-items-center rounded-lg transition-colors ${
                    here ? 'bg-shell-active text-fg' : 'text-muted hover:bg-shell-hover hover:text-fg'
                }`}
            >
                <Icon className="size-4 shrink-0" strokeWidth={1.75} aria-hidden />
                <span className="sr-only">{item.label}</span>
            </Link>
        );
    }
    return (
        <Link
            href={item.href}
            aria-current={here ? 'page' : undefined}
            className={`flex h-8 items-center gap-2.5 rounded-lg px-2 text-[13px] transition-colors ${
                here ? 'bg-shell-active font-medium text-fg' : 'text-fg hover:bg-shell-hover'
            }`}
        >
            <Icon className={`size-4 shrink-0 ${here ? '' : 'text-muted'}`} strokeWidth={1.75} aria-hidden />
            <span className="min-w-0 flex-1 truncate">{item.label}</span>
            {/* A single document has nothing to count, so it shows nothing. */}
            {!item.single && item.count !== undefined && (
                <span
                    className={`text-[12px] tabular-nums ${here ? '' : 'text-subtle'}`}
                    title={t('nav.documentCount', { count: item.count })}
                >
                    <span aria-hidden>{formatNumber(item.count)}</span>
                    <span className="sr-only">{t('nav.documentCount', { count: item.count })}</span>
                </span>
            )}
        </Link>
    );
}

// --- The drawer of narrow screens -------------------------------------------

// DrawerNav is the navigation on a narrow screen: the site and a close
// button, search, then every area: a single page as a link, an area of
// several pages as a small grey title over its pages. The account is at the
// bottom.
export function DrawerNav({
    areas,
    onClose,
    onSearch,
    theme,
    onTheme,
}: {
    areas: Area[];
    onClose: () => void;
    onSearch: () => void;
    theme: Theme;
    onTheme: (theme: Theme) => void;
}) {
    const { pannier } = usePage<SharedProps>().props;
    const paths = usePaths();
    const id = useId();
    const single = areas.filter((a) => a.items.length === 0);
    const lists = areas.filter((a) => a.items.length > 0);
    return (
        <div className="flex h-full w-full flex-col">
            <div className="flex h-12 shrink-0 items-center gap-1 pe-2 ps-3">
                <Link
                    href={paths.home}
                    className="flex min-w-0 flex-1 items-center gap-2 rounded-md py-1 font-semibold tracking-tight"
                >
                    <Logo />
                    <span className="truncate text-[14px]">{pannier.name}</span>
                </Link>
                <IconButton icon={X} label={t('shell.closeMenu')} onClick={onClose} />
            </div>
            <div className="shrink-0 px-3 pb-2">
                <button
                    type="button"
                    onClick={onSearch}
                    aria-keyshortcuts={isMac ? 'Meta+K' : 'Control+K'}
                    className="flex h-8 w-full items-center gap-2 rounded-full bg-surface/70 px-3 text-[13px] text-subtle ring-1 ring-line transition-colors hover:bg-surface hover:text-muted"
                >
                    <Search className="size-4 shrink-0" aria-hidden />
                    <span className="min-w-0 flex-1 truncate text-start">{t('shell.searchPlaceholder')}</span>
                    <span className="flex shrink-0 gap-0.5 pointer-coarse:hidden" aria-hidden>
                        <Kbd>{modKey}</Kbd>
                        {/* i18n-ignore: a key name */}
                        <Kbd>K</Kbd>
                    </span>
                </button>
            </div>
            <nav aria-label={t('shell.mainNav')} className="scrollbar-thin min-h-0 flex-1 overflow-y-auto px-2 pb-3">
                <ul className="space-y-px">
                    {single.map((area) => (
                        <li key={area.id}>
                            <ItemLink
                                item={{
                                    id: area.id,
                                    label: area.label,
                                    href: area.href,
                                    icon: area.icon,
                                    current: area.current,
                                }}
                            />
                        </li>
                    ))}
                </ul>
                {lists.map((area, i) => (
                    <section key={area.id} className="mt-4">
                        <p id={`${id}-${i}`} className={sectionTitleClass}>
                            {area.label}
                        </p>
                        <AreaItems area={area} labelledBy={`${id}-${i}`} />
                    </section>
                ))}
            </nav>
            <div className="flex h-14 shrink-0 items-center px-2">
                <AccountMenu theme={theme} onTheme={onTheme} />
            </div>
        </div>
    );
}

// The small grey title over a group of pages.
export const sectionTitleClass = 'px-2 pb-1 text-[11px] font-semibold text-subtle';

// --- The account -----------------------------------------------------------

// AccountMenu is the account's button and menu: Notifications, your
// account, the theme, and signing out. Compact, in the rail, it is the
// avatar alone, under the bell; the drawer shows the name beside it, and
// while notifications are unread a dot on the avatar's top end corner, with
// the button's name saying how many. Notifications opens the notifications panel beside the rail
// (above the account in the drawer), with focus in it; Escape gives focus
// back to the avatar.
function AccountMenu({
    compact = false,
    theme,
    onTheme,
}: {
    compact?: boolean;
    theme: Theme;
    onTheme: (theme: Theme) => void;
}) {
    const { pannier, auth } = usePage<SharedProps>().props;
    const paths = usePaths();
    const unread = useUnread();
    const [panel, setPanel] = useState(false);
    const [button, setButton] = useState<HTMLButtonElement | null>(null);
    if (!auth.user) {
        return null;
    }
    const user = auth.user;
    const themeIcon = theme === 'dark' ? Moon : theme === 'light' ? Sun : Monitor;
    // In the rail the bell above says what is unread; in the drawer the
    // avatar does.
    const dot = unread > 0 && !compact;
    const name = dot
        ? t('shell.accountOfUnread', { name: user.name, count: unread })
        : t('shell.accountOf', { name: user.name });
    return (
        // In the rail it spans the rail's width, so the panel opens clear of
        // the rail, not over its edge.
        <div className={compact ? 'self-stretch' : 'min-w-0 flex-1'}>
            <Popover
                label={t('notifications.title')}
                side={compact ? 'end' : 'top'}
                align={compact ? 'end' : 'start'}
                open={panel}
                onOpenChange={setPanel}
                returnFocus={() => button}
                className={compact ? panelClass : 'w-full'}
                trigger={() => (
                    <Menu
                        label={t('shell.account')}
                        side="top"
                        align="start"
                        trigger={(props) => (
                            <button
                                type="button"
                                {...props}
                                ref={setButton}
                                onClick={() => {
                                    setPanel(false);
                                    props.onClick();
                                }}
                                // Named by its text, never aria-label: the
                                // initials shown are not words, so they are
                                // hidden, and screen-reader text names it; in
                                // the drawer it holds the visible name
                                // (WCAG 2.5.3).
                                title={compact ? user.name : undefined}
                                className={`flex items-center gap-2 text-start text-[13px] transition-colors ${
                                    compact
                                        ? 'mx-auto size-9 justify-center rounded-full hover:bg-shell-hover'
                                        : 'h-9 w-full rounded-lg px-1.5 hover:bg-shell-hover'
                                }`}
                            >
                                <span aria-hidden="true" className="relative inline-flex shrink-0">
                                    <Avatar name={user.name} />
                                    {dot && (
                                        <span
                                            data-testid="unread-dot"
                                            className="absolute -top-0.5 -end-0.5 size-2.5 rounded-full bg-accent ring-2 ring-shell"
                                        />
                                    )}
                                </span>
                                <span className="sr-only">{name}</span>
                                {!compact && (
                                    <span aria-hidden="true" className="min-w-0 flex-1 truncate font-medium">
                                        {user.name}
                                    </span>
                                )}
                            </button>
                        )}
                        header={
                            <div className="mb-1 border-b border-line px-2 pt-1.5 pb-2.5">
                                <p className="text-[13px] font-medium">{user.name}</p>
                                <p className="text-[12px] text-muted">{user.email}</p>
                                <p className="mt-1 text-[12px] text-subtle">{user.roleLabel}</p>
                            </div>
                        }
                        items={[
                            {
                                label: t('notifications.title'),
                                icon: Bell,
                                badge: unread > 0 ? countText(unread) : undefined,
                                badgeLabel: unread > 0 ? t('notifications.unreadCount', { n: unread }) : undefined,
                                onSelect: () => setPanel(true),
                            },
                            {
                                label: t('shell.yourAccount'),
                                icon: UserRound,
                                onSelect: () => router.visit(paths.account),
                            },
                            {
                                label: t(`shell.theme.${theme}`),
                                icon: themeIcon,
                                onSelect: () => onTheme(nextTheme[theme]),
                            },
                            'separator' as const,
                            {
                                label: t('shell.signOut'),
                                icon: LogOut,
                                onSelect: () => router.post(`${pannier.path}/logout`),
                            },
                        ]}
                    />
                )}
            >
                {(close) => <NotificationsPanel close={close} focusFirst />}
            </Popover>
        </div>
    );
}

// Pannier's two joined n's use the admin foreground in both themes.
export function Logo({ className = 'size-6' }: { className?: string }) {
    return (
        <svg viewBox="0 0 32 32" className={`shrink-0 fill-fg ${className}`} aria-hidden="true">
            <path d="M1 24V4h5v2q1.5-2.5 4.5-2.5Q15 3.5 15 10v9l2-1.6V4h5v2q1.5-2.5 4.5-2.5Q31 3.5 31 10v14h-5V11q0-2.5-2-2.5T22 11v9L10 30V11q0-2.5-2-2.5T6 11v13Z" />
        </svg>
    );
}

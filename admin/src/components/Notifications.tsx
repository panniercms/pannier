import { Link, router, usePage } from '@inertiajs/react';
import { Bell, BellOff, CalendarX2, KeyRound, MailX, UserCheck, UserPlus, UserX, type LucideIcon } from 'lucide-react';
import { useEffect, useRef, useState, type MouseEvent } from 'react';

import { useDelayedFlag } from '@/lib/delayed';
import { formatDate, timeAgo } from '@/lib/format';
import { formatNumber, t } from '@/lib/i18n';
import {
    announce,
    fetchRecent,
    markAllRead,
    markRead,
    useUnread,
    type NotificationItem,
    type Recent,
} from '@/lib/notifications';
import type { SharedProps } from '@/types';

import { Avatar, Badge, Button, Popover, SkeletonText } from './ui';

// Notifications (ADR 0042): a panel of the newest items. On wide screens
// the account menu in the rail opens it (its avatar carries a dot while any
// are unread); on narrow screens the bell in the slim header does, and so
// does the account menu in the drawer. Opening the panel marks nothing
// read: opening an item does, and so does Mark all read.

// bellLabel names the bell with its count in words, for screen readers.
export function bellLabel(unread: number): string {
    return unread > 0 ? t('notifications.bellUnread', { count: unread }) : t('notifications.bell');
}

// countText is the badge's number: 99+ above 99.
export function countText(unread: number): string {
    return unread > 99 ? t('notifications.manyUnread', { count: formatNumber(99) }) : formatNumber(unread);
}

export function NotificationBell({
    align = 'start',
    side = 'bottom',
    panelClassName = '',
    className = '',
}: {
    align?: 'start' | 'end';
    side?: 'top' | 'bottom' | 'end';
    panelClassName?: string;
    // The trigger's size and shape, in place of the 32 px icon button.
    className?: string;
}) {
    const unread = useUnread();
    const label = bellLabel(unread);
    return (
        <Popover
            label={t('notifications.title')}
            align={align}
            side={side}
            className={`${panelClass} ${panelClassName}`}
            trigger={(props) => (
                <button
                    type="button"
                    {...props}
                    aria-label={label}
                    title={label}
                    className={`relative grid shrink-0 place-items-center transition-colors hover:bg-hover hover:text-fg ${
                        className || 'size-8 rounded-md'
                    } ${props['aria-expanded'] ? 'bg-hover text-fg' : 'text-muted'}`}
                >
                    <Bell className="size-4" aria-hidden />
                    {unread > 0 && (
                        <span aria-hidden="true" className="pointer-events-none absolute -top-1 -end-1.5">
                            <Badge tone="inverted">{countText(unread)}</Badge>
                        </span>
                    )}
                </button>
            )}
        >
            {(close) => <NotificationsPanel close={close} />}
        </Popover>
    );
}

// panelClass is the panel's popover width, wherever it opens.
export const panelClass = 'w-[22rem] max-w-[calc(100vw-1rem)]';

const panelSkeletonRows = 3;

// NotificationsPanel is the panel's content, for a Popover: the newest
// items, Mark all read and See all. With focusFirst, focus moves to its
// heading when it opens, as when a menu item opens it.
export function NotificationsPanel({ close, focusFirst = false }: { close: () => void; focusFirst?: boolean }) {
    const { pannier } = usePage<SharedProps>().props;
    const root = pannier.path;
    const [recent, setRecent] = useState<Recent | null>(null);
    const [failed, setFailed] = useState(false);
    const [attempt, setAttempt] = useState(0);
    const heading = useRef<HTMLHeadingElement>(null);
    const unread = useUnread();
    const loading = recent === null && !failed;
    const skeleton = useDelayedFlag(loading);

    useEffect(() => {
        if (focusFirst) {
            heading.current?.focus();
        }
    }, [focusFirst]);

    useEffect(() => {
        let stopped = false;
        setFailed(false);
        fetchRecent(root)
            .then((r) => !stopped && setRecent(r))
            .catch(() => !stopped && setFailed(true));
        return () => {
            stopped = true;
        };
    }, [root, attempt]);

    async function readAll() {
        try {
            await markAllRead(root);
        } catch {
            return;
        }
        const now = new Date().toISOString();
        setRecent((r) => r && { ...r, unread: 0, items: r.items.map((i) => ({ ...i, readAt: i.readAt ?? now })) });
        heading.current?.focus();
        announce(t('notifications.allRead'));
    }

    return (
        <div className="flex max-h-[min(32rem,calc(100dvh-5rem))] flex-col">
            <div className="flex shrink-0 items-center gap-2 border-b border-line px-3 py-2">
                <h2 ref={heading} tabIndex={-1} className="min-w-0 flex-1 text-[13px] font-semibold outline-none">
                    {t('notifications.title')}
                </h2>
                {unread > 0 && (
                    <Button tone="ghost" size="sm" onClick={() => void readAll()}>
                        {t('notifications.markAllRead')}
                    </Button>
                )}
            </div>
            <div className="scrollbar-thin min-h-0 flex-1 overflow-y-auto" aria-busy={loading}>
                {skeleton && (
                    <ul aria-hidden="true" className="p-1.5">
                        {Array.from({ length: panelSkeletonRows }, (_, i) => (
                            <li key={i} className="flex gap-2.5 px-2 py-2">
                                <span className="skeleton mt-0.5 block size-7 shrink-0 rounded-full" />
                                <SkeletonText lines={2} className="flex-1 text-[13px] leading-5" />
                            </li>
                        ))}
                    </ul>
                )}
                {loading && <p className="sr-only">{t('notifications.loading')}</p>}
                {failed && (
                    <div className="flex flex-col items-start gap-2 px-3 py-4 text-[13px] text-muted">
                        <p>{t('notifications.loadFailed')}</p>
                        <Button tone="secondary" size="sm" onClick={() => setAttempt((a) => a + 1)}>
                            {t('notifications.retry')}
                        </Button>
                    </div>
                )}
                {recent && recent.items.length === 0 && (
                    <div className="flex flex-col items-center gap-2 px-4 py-8 text-center">
                        <span className="grid size-9 place-items-center rounded-full bg-hover text-subtle">
                            <BellOff className="size-4" aria-hidden />
                        </span>
                        <p className="text-[13px] text-muted">{t('notifications.emptyAll')}</p>
                    </div>
                )}
                {recent && recent.items.length > 0 && (
                    <ul className="p-1.5">
                        {recent.items.map((item) => (
                            <li key={item.id}>
                                <ItemLink item={item} root={root} onOpen={close} />
                            </li>
                        ))}
                    </ul>
                )}
            </div>
            <div className="shrink-0 border-t border-line px-1.5 py-1.5">
                <Link
                    href={`${root}/notifications`}
                    onClick={close}
                    className="flex h-8 items-center justify-center rounded-md text-[13px] font-medium text-accent-text hover:bg-hover"
                >
                    {t('notifications.seeAll')}
                </Link>
            </div>
        </div>
    );
}

const kindIcons: Record<string, LucideIcon> = {
    'schedule.failed': CalendarX2,
    'user.deactivated': UserX,
    'user.reactivated': UserCheck,
    'invite.accepted': UserPlus,
    'password.reset_link_used': KeyRound,
    'mail.failed': MailX,
};

// ItemLink is one item as a link: opening it marks it read, then visits
// where it leads. A click that opens a new tab marks it read and leaves
// this page alone.
export function ItemLink({ item, root, onOpen }: { item: NotificationItem; root: string; onOpen?: () => void }) {
    async function open(e: MouseEvent<HTMLAnchorElement>) {
        const newTab = e.metaKey || e.ctrlKey || e.shiftKey || e.altKey || e.button !== 0;
        if (newTab) {
            if (!item.readAt) {
                void markRead(root, item.id).catch(() => undefined);
            }
            return;
        }
        e.preventDefault();
        if (!item.readAt) {
            await markRead(root, item.id).catch(() => undefined);
        }
        onOpen?.();
        router.visit(item.href);
    }
    return (
        <a
            href={item.href}
            onClick={(e) => void open(e)}
            className="flex min-h-11 gap-2.5 rounded-md px-2 py-2 text-[13px] leading-5 hover:bg-hover"
        >
            <ItemBody item={item} />
        </a>
    );
}

// ItemBody is what an item shows, in the panel and on the page: the
// kind's icon, the sentence, who did it and when, and whether it is
// unread, by a dot, bold text and a hidden word, not by colour alone.
export function ItemBody({ item }: { item: NotificationItem }) {
    const Icon = kindIcons[item.kind] ?? Bell;
    const unread = item.readAt === null;
    const full = formatDate(item.updatedAt);
    return (
        <>
            <span
                aria-hidden="true"
                className={`mt-0.5 grid size-7 shrink-0 place-items-center rounded-full ${
                    item.tone === 'danger' ? 'bg-danger-soft text-danger' : 'bg-hover text-muted'
                }`}
            >
                <Icon className="size-4" />
            </span>
            <span className="min-w-0 flex-1">
                {unread && <span className="sr-only">{t('notifications.unread')} </span>}
                <span className={`block break-words ${unread ? 'font-semibold text-fg' : 'text-muted'}`}>
                    {item.text}
                </span>
                <span className="mt-0.5 flex items-center gap-1.5 text-[12px] text-subtle">
                    <span aria-hidden="true" className="inline-flex">
                        <Avatar name={item.actor.name} kind={item.actor.kind} size="sm" />
                    </span>
                    <span className="min-w-0 truncate">{item.actor.name}</span>
                    <span aria-hidden="true">·</span>
                    <time dateTime={item.updatedAt} title={full}>
                        <span aria-hidden="true">{timeAgo(item.updatedAt)}</span>
                        <span className="sr-only">{full}</span>
                    </time>
                </span>
            </span>
            {unread && <span aria-hidden="true" className="mt-2 size-2 shrink-0 rounded-full bg-accent" />}
        </>
    );
}

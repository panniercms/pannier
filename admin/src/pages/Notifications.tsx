import { Head, Link, router, usePage } from '@inertiajs/react';
import { BellOff, Check } from 'lucide-react';
import { useEffect, useRef } from 'react';

import { ItemLink } from '@/components/Notifications';
import Studio from '@/components/Studio';
import { formatNumber, t } from '@/lib/i18n';
import { announce, markAllRead, markRead, setUnread, type NotificationItem } from '@/lib/notifications';
import type { SharedProps } from '@/types';

import { Button, cardClass, EmptyState, IconButton, Page } from '@/components/ui';

interface Props {
    filter: 'unread' | 'all';
    items: NotificationItem[];
    // The cursor of the next page, or "" on the last one.
    next: string;
    // Whether this is the first page.
    first: boolean;
    unread: number;
}

// Notifications is the full list of the bell's items (ADR 0042): Unread or
// All, 50 a page, newest first, with Mark read per item and Mark all read.
export default function Notifications({ filter, items, next, first, unread }: Props) {
    const { pannier } = usePage<SharedProps>().props;
    const root = pannier.path;
    const base = `${root}/notifications`;
    const heading = useRef<HTMLHeadingElement>(null);

    useEffect(() => setUnread(unread), [unread]);

    const href = (change: { filter?: string; cursor?: string }) => {
        const q = new URLSearchParams();
        const f = change.filter ?? filter;
        if (f === 'all') {
            q.set('filter', 'all');
        }
        if (change.cursor) {
            q.set('cursor', change.cursor);
        }
        const s = q.toString();
        return s ? `${base}?${s}` : base;
    };

    async function readAll() {
        try {
            await markAllRead(root);
        } catch {
            return;
        }
        router.reload({
            only: ['items', 'unread', 'next'],
            onSuccess: () => {
                heading.current?.focus();
                announce(t('notifications.allRead'));
            },
        });
    }

    async function readOne(item: NotificationItem) {
        try {
            await markRead(root, item.id);
        } catch {
            return;
        }
        router.reload({ only: ['items', 'unread', 'next'] });
    }

    const filters = [
        { name: 'unread', label: t('notifications.filterUnread') },
        { name: 'all', label: t('notifications.filterAll') },
    ] as const;

    return (
        <Page
            header={
                <header className="mb-4 flex flex-wrap items-start gap-x-4 gap-y-2 sm:mb-6">
                    <div className="flex min-h-8 min-w-0 flex-1 flex-wrap items-center gap-x-2.5">
                        <h1
                            ref={heading}
                            tabIndex={-1}
                            className="min-w-0 text-[24px] leading-tight font-semibold tracking-[-0.02em] outline-none"
                        >
                            {t('notifications.title')}
                        </h1>
                        {unread > 0 && (
                            <span className="text-[13px] text-subtle tabular-nums">
                                {t('notifications.unreadCount', { count: unread, n: formatNumber(unread) })}
                            </span>
                        )}
                    </div>
                    {unread > 0 && (
                        <Button tone="secondary" onClick={() => void readAll()}>
                            <Check className="size-4" aria-hidden />
                            {t('notifications.markAllRead')}
                        </Button>
                    )}
                </header>
            }
        >
            <Head title={t('app.pageTitle', { title: t('notifications.title'), site: pannier.name })} />
            <section aria-labelledby="notifications-list" className={`${cardClass} flex flex-col`}>
                <h2 id="notifications-list" className="sr-only">
                    {filter === 'all' ? t('notifications.filterAll') : t('notifications.filterUnread')}
                </h2>
                <nav aria-label={t('notifications.filters')} className="flex shrink-0 gap-1 p-1.5 pb-0">
                    {filters.map((f) => (
                        <Link
                            key={f.name}
                            href={href({ filter: f.name, cursor: '' })}
                            preserveScroll
                            aria-current={f.name === filter ? 'page' : undefined}
                            className={`flex h-7 items-center gap-1.5 rounded-md px-2.5 text-[12px] font-medium transition-colors ${
                                f.name === filter ? 'bg-accent-soft text-fg' : 'text-muted hover:bg-hover hover:text-fg'
                            }`}
                        >
                            {f.label}
                        </Link>
                    ))}
                </nav>
                {items.length === 0 ? (
                    <EmptyState
                        icon={BellOff}
                        title={filter === 'unread' ? t('notifications.emptyUnread') : t('notifications.emptyAll')}
                    >
                        {filter === 'unread' && t('notifications.emptyUnreadHint')}
                    </EmptyState>
                ) : (
                    <ul className="p-1.5">
                        {items.map((item) => (
                            <li key={item.id} className="group flex items-start gap-1">
                                <div className="min-w-0 flex-1">
                                    <ItemLink item={item} root={root} />
                                </div>
                                {item.readAt === null && (
                                    <IconButton
                                        icon={Check}
                                        label={t('notifications.markRead')}
                                        className="mt-1.5"
                                        onClick={() => void readOne(item)}
                                    />
                                )}
                            </li>
                        ))}
                    </ul>
                )}
                {(next || !first) && (
                    <div className="flex justify-between gap-2 border-t border-line p-2">
                        {!first ? (
                            <Link
                                href={href({ cursor: '' })}
                                className="rounded-md px-2 py-1 text-[13px] text-accent-text hover:bg-hover"
                            >
                                {t('notifications.newest')}
                            </Link>
                        ) : (
                            <span />
                        )}
                        {next && (
                            <Link
                                href={href({ cursor: next })}
                                className="rounded-md px-2 py-1 text-[13px] text-accent-text hover:bg-hover"
                            >
                                {t('notifications.older')}
                            </Link>
                        )}
                    </div>
                )}
            </section>
        </Page>
    );
}

Notifications.layout = (page: React.ReactNode) => <Studio>{page}</Studio>;

import { Head, Link, usePage } from '@inertiajs/react';
import { ClipboardCheck } from 'lucide-react';

import Studio from '@/components/Studio';
import { formatDate, timeAgo } from '@/lib/format';
import { formatNumber, t } from '@/lib/i18n';
import type { SharedProps, WaitingReviewItem } from '@/types';

import { Badge, cardClass, EmptyState, Page } from '@/components/ui';

// Reviews is My reviews (ADR 0031, phase 3b): the documents waiting for an
// approval the signed-in person may give, the longest waiting first.

export default function Reviews({ items }: { items: WaitingReviewItem[] }) {
    const { pannier } = usePage<SharedProps>().props;
    return (
        <Page
            title={t('reviews.title')}
            count={items.length > 0 ? formatNumber(items.length) : undefined}
            description={t('reviews.intro')}
        >
            <Head title={t('app.pageTitle', { title: t('reviews.title'), site: pannier.name })} />
            <section aria-label={t('reviews.title')} className={cardClass}>
                {items.length === 0 ? (
                    <EmptyState icon={ClipboardCheck} title={t('reviews.none')}>
                        {t('reviews.noneHint')}
                    </EmptyState>
                ) : (
                    <ul className="divide-y divide-line/60">
                        {items.map((item) => (
                            <li key={`${item.collection}/${item.id}`}>
                                <Link
                                    href={item.url}
                                    className="flex flex-wrap items-center gap-x-3 gap-y-1 px-4 py-3 hover:bg-hover"
                                >
                                    <span className="min-w-0 flex-1 space-y-0.5">
                                        <span className="block font-medium">{item.title || t('common.untitled')}</span>
                                        <span className="block text-[12px] text-muted">
                                            {item.movedBy
                                                ? t('reviews.sentBy', {
                                                      collection: item.collectionLabel,
                                                      actor: item.movedBy.name,
                                                      ago: timeAgo(item.movedAt),
                                                  })
                                                : item.collectionLabel}
                                        </span>
                                    </span>
                                    <span className="flex items-center gap-2" title={formatDate(item.movedAt)}>
                                        <Badge tone="warning">{item.stage.label}</Badge>
                                        <span className="text-[12px] text-subtle tabular-nums">
                                            {t('reviews.approvals', { got: item.approvals, count: item.needed })}
                                        </span>
                                    </span>
                                </Link>
                            </li>
                        ))}
                    </ul>
                )}
            </section>
        </Page>
    );
}

Reviews.layout = (page: React.ReactNode) => <Studio>{page}</Studio>;

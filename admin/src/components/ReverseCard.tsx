import { Link, usePage } from '@inertiajs/react';
import { ArrowRight, Plus } from 'lucide-react';
import { useId } from 'react';

import { publishTone, statusLabel } from '@/lib/drafts';
import { display } from '@/lib/format';
import { formatNumber, t } from '@/lib/i18n';
import type { ReverseMeta, ReverseValue, SharedProps } from '@/types';

import { RailSection } from './DetailsRail';
import { Badge, Tile, buttonClass, cardClass } from './ui';

// Reverse fields (ADR 0041, docs/admin-layout.md): what points at the open
// record, such as an author's articles. Nothing in them is editable in
// place: each record opens in its own editor, "Show all" opens the target
// collection's table with the field's filter, and "New … with this …"
// opens a new record that already points here. The values come with the
// page, so there is nothing to wait for.

// reverseLinks are the addresses a reverse field's card links to. They do
// not carry the open collection's list view, which belongs to another
// table.
function useReverseLinks(meta: ReverseMeta, value: ReverseValue) {
    const { pannier } = usePage<SharedProps>().props;
    const base = `${pannier.path}/collections/${meta.target}`;
    return {
        record: (id: string) => `${base}/${id}`,
        all: `${base}?${value.query}`,
        create: `${base}/new?${value.newQuery}`,
    };
}

function ReverseList({ meta, value }: { meta: ReverseMeta; value: ReverseValue }) {
    const links = useReverseLinks(meta, value);
    if (value.items.length === 0) {
        return <p className="text-[13px] text-muted">{t('reverse.empty')}</p>;
    }
    return (
        <ul className="-mx-2 space-y-0.5">
            {value.items.map((item) => (
                <li key={item.id}>
                    <Link
                        href={links.record(item.id)}
                        className="flex min-h-9 items-center gap-2 rounded-md px-2 py-1 text-[13px] transition-colors hover:bg-hover"
                    >
                        <Tile name={meta.target} label={meta.targetLabel} size="sm" />
                        <span className="min-w-0 flex-1 truncate">{display(item.title) || t('common.untitled')}</span>
                        {item.status && <Badge tone={publishTone(item.status)}>{statusLabel(item.status)}</Badge>}
                    </Link>
                </li>
            ))}
        </ul>
    );
}

function ShowAll({ meta, value }: { meta: ReverseMeta; value: ReverseValue }) {
    const links = useReverseLinks(meta, value);
    if (value.total === 0) {
        return null;
    }
    return (
        <Link
            href={links.all}
            className="inline-flex min-h-6 items-center gap-1 text-[13px] font-medium text-accent-text hover:underline"
        >
            {t('reverse.showAll', { count: value.total })}
            <ArrowRight className="size-3.5" aria-hidden />
        </Link>
    );
}

function NewLink({ meta, value }: { meta: ReverseMeta; value: ReverseValue }) {
    const links = useReverseLinks(meta, value);
    if (!value.canCreate) {
        return null;
    }
    return (
        <Link href={links.create} className={buttonClass('secondary', 'sm')}>
            <Plus className="size-3.5" aria-hidden />
            {meta.newLabel}
        </Link>
    );
}

// ReverseCard draws a reverse field in the main column, as a card.
export function ReverseCard({ meta, value }: { meta: ReverseMeta; value: ReverseValue }) {
    const heading = useId();
    return (
        <section aria-labelledby={heading} className={cardClass}>
            <div className="flex flex-wrap items-center gap-x-3 gap-y-2 px-4 pt-4 sm:px-5">
                <h2 id={heading} className="flex items-baseline gap-2 text-[14px] font-semibold">
                    {meta.label}
                    <span className="text-[13px] font-normal text-muted tabular-nums">
                        <span aria-hidden>{formatNumber(value.total)}</span>
                        <span className="sr-only">{t('reverse.count', { count: value.total })}</span>
                    </span>
                </h2>
                <div className="ms-auto">
                    <NewLink meta={meta} value={value} />
                </div>
            </div>
            <div className="space-y-2 px-4 pt-2 pb-4 sm:px-5">
                <p className="text-[12px] text-subtle">{meta.help || t('reverse.readOnly')}</p>
                <ReverseList meta={meta} value={value} />
                <ShowAll meta={meta} value={value} />
            </div>
        </section>
    );
}

// ReverseRailSection draws a sidebar reverse field (schema.Sidebar) in the
// details rail.
export function ReverseRailSection({ meta, value }: { meta: ReverseMeta; value: ReverseValue }) {
    return (
        <RailSection
            title={meta.label}
            action={
                <span className="text-[12px] text-muted tabular-nums">
                    <span aria-hidden>{formatNumber(value.total)}</span>
                    <span className="sr-only">{t('reverse.count', { count: value.total })}</span>
                </span>
            }
        >
            <div className="space-y-2">
                <ReverseList meta={meta} value={value} />
                <div className="flex flex-wrap items-center gap-2">
                    <ShowAll meta={meta} value={value} />
                    <NewLink meta={meta} value={value} />
                </div>
            </div>
        </RailSection>
    );
}

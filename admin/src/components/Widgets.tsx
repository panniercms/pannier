import { Link, router, usePage } from '@inertiajs/react';
import { Activity, CircleCheck, Clock, Plus, StickyNote, TriangleAlert } from 'lucide-react';
import { useState, type ReactNode } from 'react';

import { DayBars, Meter } from '@/components/charts';
import { Avatar, Badge, buttonClass, CollectionIcon, EmptyState, statusTone, Tile } from '@/components/ui';
import { changeLabeler } from '@/lib/changes';
import { useDelayedFlag, useReloading } from '@/lib/delayed';
import { display, formatDate, timeAgo } from '@/lib/format';
import { formatList, formatLocale, formatNumber, t } from '@/lib/i18n';
import { useContentLocales } from '@/lib/locales';
import { formatBytes } from '@/lib/media';
import { usePaths } from '@/lib/paths';
import { readRecent } from '@/lib/recent';
import type {
    ActivityEntry,
    AppWidgetView,
    ActivityWidget,
    AttentionWidget,
    CollectionSummary,
    ContributorsWidget,
    FieldNames,
    LatestWidget,
    MediaWidget,
    PipelineEntry,
    Placement,
    ScheduledItem,
    SharedProps,
    TodayLane,
    TodayRecord,
    TodayWidget,
    WidgetRecord,
    WidgetResult,
} from '@/types';

// The widgets of the home dashboard (ADR 0047). Each one renders its own
// card from the data the server loaded for it (internal/adminui/widgets.go),
// or, when that failed, a card that says so; the rest of the page is not
// affected. A few need no data from the server: the documents you opened
// come from this browser, the collections and quick create from the page.

// How many changes the activity list shows before "Show more".
const activityShown = 8;

export interface WidgetContext {
    collections: CollectionSummary[];
    // The widget's title as the gallery names it.
    title: string;
    // Inside the dashboard editor: links and buttons are inert, and a
    // widget with no data yet says it shows after saving.
    editing: boolean;
}

interface WidgetProps {
    placement: Placement;
    result: WidgetResult | undefined;
    context: WidgetContext;
}

// Widget renders a placed widget.
export function Widget({ placement, result, context }: WidgetProps) {
    const id = `w-${placement.id}`;
    const title = context.title;
    if (result?.error) {
        return (
            <Card id={id} title={title}>
                <p role="status" className="flex items-start gap-2 text-[13px] text-danger">
                    <TriangleAlert className="mt-px size-4 shrink-0" aria-hidden />
                    {result.error}
                </p>
            </Card>
        );
    }
    const data = result?.data;
    // Widgets whose data comes with the page render whatever the server sent.
    switch (placement.widget) {
        case 'continue':
            return <ContinueCard id={id} title={title} collections={context.collections} />;
        case 'collections':
            return <CollectionsCard id={id} title={title} collections={context.collections} />;
        case 'note':
            return <NoteCard id={id} settings={placement.settings ?? {}} />;
    }
    if (result === undefined) {
        // Added in the editor: its data comes with the next page.
        return (
            <Card id={id} title={title}>
                <p className="text-[13px] text-muted">{t('dashboard.afterSave')}</p>
            </Card>
        );
    }
    // An application's own widget (pannier.Widget): its ID has a dot.
    if (placement.widget.includes('.')) {
        return <AppWidgetCard id={id} title={title} view={data as AppWidgetView} />;
    }
    switch (placement.widget) {
        case 'activity':
            return <ActivityCard id={id} title={title} data={data as ActivityWidget} />;
        case 'coming-up': {
            const d = data as { upcoming: ScheduledItem[]; failed: ScheduledItem[] };
            return <ComingUpCard id={id} title={title} upcoming={d.upcoming} failed={d.failed} />;
        }
        case 'pipeline':
            return <PipelineCard id={id} title={title} pipeline={(data as { pipeline: PipelineEntry[] }).pipeline} />;
        case 'attention':
            return <AttentionCard id={id} title={title} data={data as AttentionWidget} />;
        case 'contributors':
            return <ContributorsCard id={id} title={title} data={data as ContributorsWidget} />;
        case 'media':
            return <MediaCard id={id} title={title} media={data as MediaWidget} />;
        case 'recent': {
            const d = data as { activity: ActivityEntry[]; fieldNames: Record<string, FieldNames> };
            return <RecentActivity id={id} title={title} activity={d.activity} fieldNames={d.fieldNames} />;
        }
        case 'latest':
            return <LatestCard id={id} data={data as LatestWidget} />;
        case 'today':
            return <TodayCard id={id} data={data as TodayWidget} />;
        case 'my-drafts':
            return <MyDraftsCard id={id} title={title} data={data as { items: WidgetRecord[]; total: number }} />;
        case 'reviews':
            return <ReviewsCard id={id} title={title} data={data as ReviewsData} />;
        case 'quick-create':
            return (
                <QuickCreateCard
                    id={id}
                    title={title}
                    collections={(data as { collections: QuickCollection[] }).collections}
                />
            );
    }
    return null;
}

function Card({
    id,
    title,
    action,
    className = '',
    children,
}: {
    id: string;
    title: string;
    action?: ReactNode;
    className?: string;
    children: ReactNode;
}) {
    return (
        <section
            aria-labelledby={`${id}-heading`}
            className={`@container h-full min-w-0 rounded-xl bg-surface p-4 shadow-card ${className}`}
        >
            <div className="mb-3 flex min-h-7 flex-wrap items-center justify-between gap-x-3 gap-y-1">
                <h2 id={`${id}-heading`} className="min-w-0 text-[13px] font-semibold">
                    {title}
                </h2>
                {action}
            </div>
            {children}
        </section>
    );
}

// --- Continue where you left off -------------------------------------------

function ContinueCard({ id, title, collections }: { id: string; title: string; collections: CollectionSummary[] }) {
    const { auth } = usePage<SharedProps>().props;
    const paths = usePaths();
    const [recent] = useState(() => (auth.user ? readRecent(auth.user.id) : []));
    const byName = new Map(collections.map((c) => [c.name, c]));
    const continuing = recent.filter((d) => byName.has(d.collection)).slice(0, 4);
    return (
        <Card id={id} title={title}>
            {continuing.length === 0 ? (
                <p className="text-[13px] text-muted">{t('home.continueEmpty')}</p>
            ) : (
                <ul className="grid gap-3 @lg:grid-cols-2 @4xl:grid-cols-4">
                    {continuing.map((d) => {
                        const c = byName.get(d.collection);
                        if (!c) {
                            return null;
                        }
                        return (
                            <li key={`${d.collection}:${d.id}`}>
                                <Link
                                    href={`${paths.root}/collections/${d.collection}/${d.id}`}
                                    className="flex h-full flex-col gap-2.5 rounded-lg bg-raised p-3.5 ring-1 ring-line transition-shadow hover:shadow-pop"
                                >
                                    <span className="flex items-center gap-2 text-[12px] text-muted">
                                        <Tile name={c.name} label={c.label} size="sm" />
                                        <span className="min-w-0 flex-1 truncate">{c.label}</span>
                                    </span>
                                    <span className="line-clamp-2 font-medium">
                                        {d.title || (c.single ? c.label : t('common.untitled'))}
                                    </span>
                                    <span
                                        className="mt-auto flex items-center gap-1.5 text-[12px] text-subtle"
                                        title={formatDate(d.at)}
                                    >
                                        <Clock className="size-3.5" aria-hidden />
                                        {timeAgo(d.at)}
                                    </span>
                                </Link>
                            </li>
                        );
                    })}
                </ul>
            )}
        </Card>
    );
}

// --- Content activity ------------------------------------------------------

function ActivityCard({ id, title, data }: { id: string; title: string; data: ActivityWidget }) {
    const paths = usePaths();
    const { activity, days } = data;
    const series = [
        { key: 'saves', label: t('home.saves'), color: 'var(--chart-1)' },
        { key: 'publishes', label: t('home.publishes'), color: 'var(--chart-2)', hatch: true },
    ];
    // Another period is on its way: its bars stand as skeletons after a
    // moment, and the totals of the old one stay, dimmed.
    const [asked, setAsked] = useState(days);
    const reloading = useReloading('widgets');
    const skeleton = useDelayedFlag(reloading);
    const pressed = reloading ? asked : days;

    function choose(next: number) {
        setAsked(next);
        const query = Object.fromEntries(new URLSearchParams(window.location.search));
        delete query.days;
        router.get(paths.home, next === 30 ? query : { ...query, days: next }, {
            only: ['widgets'],
            preserveState: true,
            preserveScroll: true,
            replace: true,
        });
    }

    return (
        <Card
            id={id}
            title={title}
            action={
                <div role="group" aria-label={t('home.range')} className="flex rounded-md bg-hover p-0.5">
                    {data.ranges.map((r) => (
                        <button
                            key={r}
                            type="button"
                            aria-pressed={r === pressed}
                            onClick={() => choose(r)}
                            title={t('home.rangeLong', { days: r })}
                            className={`h-6 rounded px-2 text-[12px] font-medium tabular-nums transition-colors ${
                                r === pressed
                                    ? 'bg-surface text-fg shadow-xs ring-1 ring-line-field'
                                    : 'text-muted hover:text-fg'
                            }`}
                        >
                            {t('home.rangeShort', { days: r })}
                        </button>
                    ))}
                </div>
            }
        >
            <p className="sr-only" aria-live="polite">
                {skeleton ? t('home.activityLoading', { days: asked }) : ''}
            </p>
            <p
                className={`mb-4 flex flex-wrap items-baseline gap-x-4 gap-y-1 transition-opacity ${skeleton ? 'opacity-55' : ''}`}
            >
                <span>
                    <span className="text-xl font-semibold tabular-nums">{formatNumber(activity.saves)}</span>{' '}
                    <span className="text-[13px] text-muted">{t('home.totalSaves', { count: activity.saves })}</span>
                </span>
                <span>
                    <span className="text-xl font-semibold tabular-nums">{formatNumber(activity.publishes)}</span>{' '}
                    <span className="text-[13px] text-muted">
                        {t('home.totalPublishes', { count: activity.publishes })}
                    </span>
                </span>
                <span className="text-[12px] text-subtle">{t('home.rangeLong', { days })}</span>
            </p>
            <DayBars
                days={activity.series.map((d) => d.day)}
                series={series}
                values={activity.series.map((d) => [d.saves, d.publishes])}
                summary={t('home.activitySummary', {
                    days,
                    saves: formatNumber(activity.saves),
                    publishes: formatNumber(activity.publishes),
                })}
                loading={skeleton ? asked : 0}
            />
        </Card>
    );
}

// --- Publishing ------------------------------------------------------------

function PipelineCard({ id, title, pipeline }: { id: string; title: string; pipeline: PipelineEntry[] }) {
    const paths = usePaths();
    const statuses = [
        { key: 'draft', count: (p: PipelineEntry) => p.drafts },
        { key: 'changed', count: (p: PipelineEntry) => p.changed },
        { key: 'scheduled', count: (p: PipelineEntry) => p.scheduled },
    ] as const;
    // One line per collection, with only the counts that are not zero: a
    // collection with nothing waiting is left out.
    const waiting = pipeline.filter((p) => statuses.some((s) => s.count(p) > 0));
    return (
        <Card id={id} title={title}>
            {waiting.length === 0 ? (
                <p className="flex items-center gap-1.5 text-[13px] text-muted">
                    <CircleCheck className="size-3.5 text-success" aria-hidden />
                    {t('home.pipelineClear')}
                </p>
            ) : (
                <ul className="space-y-0.5">
                    {waiting.map((p) => (
                        <li key={p.collection} className="flex flex-wrap items-center gap-x-2.5 py-1">
                            <Tile name={p.collection} label={p.label} size="sm" />
                            <span
                                id={`${id}-${p.collection}`}
                                className="min-w-0 flex-1 truncate text-[13px] font-medium"
                            >
                                {p.label}
                            </span>
                            <span className="flex shrink-0 gap-0.5">
                                {statuses.map((s) => {
                                    const count = s.count(p);
                                    if (count === 0) return null;
                                    return (
                                        <Link
                                            key={s.key}
                                            id={`${id}-${p.collection}-${s.key}`}
                                            href={`${paths.collection(p.collection, false)}?status=${s.key}`}
                                            // Named "Articles 2 drafts": the collection, then the
                                            // visible text, which the name must contain (WCAG 2.5.3).
                                            aria-labelledby={`${id}-${p.collection} ${id}-${p.collection}-${s.key}`}
                                            className="rounded-md px-1.5 py-0.5 text-[12px] text-muted tabular-nums transition-colors hover:bg-hover hover:text-fg"
                                        >
                                            {t(`home.pipelineCount.${s.key}`, { count })}
                                        </Link>
                                    );
                                })}
                            </span>
                        </li>
                    ))}
                </ul>
            )}
        </Card>
    );
}

function ComingUpCard({
    id,
    title,
    upcoming,
    failed,
}: {
    id: string;
    title: string;
    upcoming: ScheduledItem[];
    failed: ScheduledItem[];
}) {
    return (
        <Card id={id} title={title}>
            {failed.length > 0 && (
                <div className="mb-3 rounded-lg bg-danger-soft p-2.5">
                    <p className="mb-1.5 flex items-center gap-1.5 text-[12px] font-semibold text-danger">
                        <TriangleAlert className="size-3.5" aria-hidden />
                        {t('home.failedSchedules', { count: failed.length })}
                    </p>
                    <ul className="space-y-1">
                        {failed.map((s) => (
                            <ScheduleRow key={`${s.collection}:${s.id}:${s.action}`} item={s} />
                        ))}
                    </ul>
                </div>
            )}
            {upcoming.length === 0 ? (
                <p className="text-[13px] text-muted">{t('home.nothingScheduled')}</p>
            ) : (
                <ul className="space-y-1">
                    {upcoming.map((s) => (
                        <ScheduleRow key={`${s.collection}:${s.id}:${s.action}`} item={s} />
                    ))}
                </ul>
            )}
        </Card>
    );
}

function ScheduleRow({ item: s }: { item: ScheduledItem }) {
    const paths = usePaths();
    const when = s.failedAt ? timeAgo(s.failedAt) : timeAgo(s.at);
    return (
        <li>
            <Link
                href={paths.document(s.collection, s.id)}
                className="-mx-1.5 flex items-start gap-2.5 rounded-md px-1.5 py-1.5 transition-colors hover:bg-hover"
            >
                <Tile name={s.collection} label={s.collectionLabel} size="sm" />
                <span className="min-w-0 flex-1 text-[13px]">
                    <span className="block truncate font-medium">{display(s.title) || t('common.untitled')}</span>
                    <span
                        className={`block text-[12px] text-muted ${s.failedAt ? 'line-clamp-2' : 'truncate'}`}
                        title={formatDate(s.failedAt ?? s.at)}
                    >
                        {s.failedAt
                            ? t('home.failedLine', { error: s.error ?? '' })
                            : t(`home.scheduleLine.${s.action}`, { when, name: s.actor })}
                    </span>
                </span>
            </Link>
        </li>
    );
}

// --- Needs attention -------------------------------------------------------

function AttentionCard({ id, title, data }: { id: string; title: string; data: AttentionWidget }) {
    const paths = usePaths();
    const items: { key: string; href: string; text: string; tile?: { name: string; label: string } }[] = [
        ...data.stale.map((p) => ({
            key: `stale:${p.collection}`,
            href: `${paths.collection(p.collection, false)}?status=draft&sort=_updated_at`,
            text: t('home.staleDrafts', { count: p.stale, label: p.label, days: data.staleDays }),
            tile: { name: p.collection, label: p.label },
        })),
        ...(data.missingAlt > 0
            ? [
                  {
                      key: 'alt',
                      href: `${paths.media}?type=${encodeURIComponent('image/')}`,
                      text: t('home.missingAlt', { count: data.missingAlt }),
                  },
              ]
            : []),
    ];
    return (
        <Card id={id} title={title}>
            {items.length === 0 ? (
                <p className="flex items-center gap-2 text-[13px] text-muted">
                    <CircleCheck className="size-4 text-success" aria-hidden />
                    {t('home.allClear')}
                </p>
            ) : (
                <ul className="space-y-1">
                    {items.map((item) => (
                        <li key={item.key}>
                            <Link
                                href={item.href}
                                className="-mx-1.5 flex items-start gap-2.5 rounded-md px-1.5 py-1.5 text-[13px] transition-colors hover:bg-hover"
                            >
                                {item.tile ? (
                                    <Tile name={item.tile.name} label={item.tile.label} size="sm" />
                                ) : (
                                    <span className="grid size-5 shrink-0 place-items-center">
                                        <TriangleAlert className="size-4 text-warning" aria-hidden />
                                    </span>
                                )}
                                <span className="min-w-0 flex-1">{item.text}</span>
                            </Link>
                        </li>
                    ))}
                </ul>
            )}
        </Card>
    );
}

// --- People and media ------------------------------------------------------

function ContributorsCard({ id, title, data }: { id: string; title: string; data: ContributorsWidget }) {
    const { contributors, days } = data;
    const most = Math.max(0, ...contributors.map((c) => c.saves));
    return (
        <Card
            id={id}
            title={title}
            action={<span className="text-[12px] text-subtle">{t('home.rangeLong', { days })}</span>}
        >
            {contributors.length === 0 ? (
                <p className="text-[13px] text-muted">{t('home.noContributors')}</p>
            ) : (
                <ol className="space-y-2.5">
                    {contributors.map((c) => (
                        <li key={`${c.kind}:${c.name}`} className="flex items-center gap-2.5">
                            <Avatar name={c.name} kind={c.kind} size="sm" />
                            <div className="min-w-0 flex-1 space-y-1">
                                <p className="flex items-baseline justify-between gap-2 text-[13px]">
                                    <span className="truncate font-medium">{c.name}</span>
                                    <span className="shrink-0 text-[12px] text-muted tabular-nums">
                                        {t('home.contributorSaves', { count: c.saves, value: formatNumber(c.saves) })}
                                    </span>
                                </p>
                                <Meter value={c.saves} max={most} />
                            </div>
                        </li>
                    ))}
                </ol>
            )}
        </Card>
    );
}

function MediaCard({ id, title, media }: { id: string; title: string; media: MediaWidget }) {
    const paths = usePaths();
    return (
        <Card
            id={id}
            title={title}
            action={
                <Link
                    href={paths.media}
                    aria-label={t('home.openMediaLong')}
                    className="text-[12px] font-medium text-accent-text hover:underline"
                >
                    {t('home.openMedia')}
                </Link>
            }
        >
            <dl className="grid grid-cols-2 gap-3">
                <div className="rounded-lg bg-raised px-3 py-2.5 ring-1 ring-line">
                    <dt className="text-[12px] text-muted">{t('home.mediaFiles')}</dt>
                    <dd className="text-lg font-semibold tabular-nums">{formatNumber(media.files)}</dd>
                </div>
                <div className="rounded-lg bg-raised px-3 py-2.5 ring-1 ring-line">
                    <dt className="text-[12px] text-muted">{t('home.mediaStorage')}</dt>
                    <dd className="text-lg font-semibold tabular-nums">{formatBytes(media.bytes)}</dd>
                </div>
            </dl>
        </Card>
    );
}

// --- Recent changes and collections ----------------------------------------

function RecentActivity({
    id,
    title,
    activity,
    fieldNames,
}: {
    id: string;
    title: string;
    activity: ActivityEntry[];
    fieldNames: Record<string, FieldNames>;
}) {
    const paths = usePaths();
    const locales = useContentLocales();
    const [all, setAll] = useState(false);
    const shown = all ? activity : activity.slice(0, activityShown);
    return (
        <section
            aria-labelledby={`${id}-heading`}
            className="h-full min-w-0 overflow-hidden rounded-xl bg-surface shadow-card"
        >
            <h2 id={`${id}-heading`} className="px-4 pt-4 pb-2 text-[13px] font-semibold">
                {title}
            </h2>
            {activity.length === 0 ? (
                <EmptyState icon={Activity} title={t('home.noActivityTitle')}>
                    {t('home.noActivityBody')}
                </EmptyState>
            ) : (
                <>
                    <ol className="divide-y divide-line border-t border-line">
                        {shown.map((a) => (
                            <li key={`${a.collection}:${a.id}:${a.number}`}>
                                <ActivityRow
                                    entry={a}
                                    root={paths.root}
                                    changeLabel={changeLabeler(fieldNames?.[a.collection], locales)}
                                />
                            </li>
                        ))}
                    </ol>
                    {activity.length > activityShown && (
                        <button
                            type="button"
                            onClick={() => setAll(!all)}
                            aria-expanded={all}
                            className="block w-full border-t border-line px-4 py-2.5 text-start text-[13px] font-medium text-accent-text transition-colors hover:bg-hover"
                        >
                            {all ? t('home.showLess') : t('home.showMore')}
                        </button>
                    )}
                </>
            )}
        </section>
    );
}

function ActivityRow({
    entry: a,
    root,
    changeLabel,
}: {
    entry: ActivityEntry;
    root: string;
    changeLabel: (key: string) => string;
}) {
    return (
        <Link
            href={
                a.op === 'delete'
                    ? `${root}/collections/${a.collection}/${a.id}/versions/${a.number}`
                    : `${root}/collections/${a.collection}/${a.id}`
            }
            className="flex items-center gap-3 px-4 py-3 transition-colors hover:bg-hover"
        >
            <Avatar name={a.actor} kind={a.actorKind} />
            <div className="min-w-0 flex-1 text-[13px]">
                <p className="truncate">
                    <span className="font-medium">{a.actor}</span>{' '}
                    <span className="text-muted">
                        {t(`home.activity.${a.op}`, { singular: a.singular.toLowerCase() })}
                    </span>{' '}
                    <span className={`font-medium ${a.op === 'delete' ? 'line-through opacity-70' : ''}`}>
                        {display(a.title) || t('common.untitled')}
                    </span>
                </p>
                {a.op === 'update' && (
                    <p className="truncate text-[12px] text-subtle">
                        {a.changed.length > 0
                            ? t('home.changed', { fields: formatList(a.changed.map(changeLabel)) })
                            : t('history.hiddenChanges')}
                    </p>
                )}
            </div>
            <span className="shrink-0 text-[12px] text-subtle" title={formatDate(a.createdAt)}>
                {timeAgo(a.createdAt)}
            </span>
        </Link>
    );
}

function CollectionsCard({ id, title, collections }: { id: string; title: string; collections: CollectionSummary[] }) {
    const paths = usePaths();
    return (
        <Card id={id} title={title}>
            <ul className="-mx-1.5 space-y-0.5">
                {collections.map((c) => (
                    <li
                        key={c.name}
                        className="group relative flex h-9 items-center gap-2.5 rounded-md px-1.5 transition-colors hover:bg-hover"
                    >
                        <CollectionIcon name={c.name} single={c.single} icon={c.icon} className="size-4 text-muted" />
                        <Link
                            href={paths.collection(c.name, false)}
                            className="min-w-0 flex-1 truncate text-[13px] font-medium after:absolute after:inset-0 after:rounded-md"
                        >
                            {c.label}
                        </Link>
                        {/* A single document has nothing to count: it shows
                            nothing once it exists. */}
                        {c.single ? (
                            c.count === 0 && <span className="text-[12px] text-subtle">{t('home.notCreated')}</span>
                        ) : (
                            <span
                                className="text-[12px] text-subtle tabular-nums"
                                title={t('home.count', {
                                    count: c.count,
                                    singular: c.singular.toLowerCase(),
                                    plural: c.label.toLowerCase(),
                                })}
                            >
                                <span aria-hidden>{formatNumber(c.count)}</span>
                                <span className="sr-only">
                                    {t('home.count', {
                                        count: c.count,
                                        singular: c.singular.toLowerCase(),
                                        plural: c.label.toLowerCase(),
                                    })}
                                </span>
                            </span>
                        )}
                        {c.canCreate && !c.single && (
                            <Link
                                href={paths.create(c.name)}
                                className="relative z-10 grid size-7 place-items-center rounded-md text-muted hover:bg-surface hover:text-fg sm:opacity-0 sm:group-hover:opacity-100 sm:focus:opacity-100"
                                aria-label={t('collection.new', { singular: c.singular.toLowerCase() })}
                                title={t('collection.new', { singular: c.singular.toLowerCase() })}
                            >
                                <Plus className="size-4" aria-hidden />
                            </Link>
                        )}
                    </li>
                ))}
            </ul>
        </Card>
    );
}

// --- New in ADR 0047 -------------------------------------------------------

function RecordRows({ items, labelled = false }: { items: WidgetRecord[]; labelled?: boolean }) {
    const paths = usePaths();
    return (
        <ul className="space-y-0.5">
            {items.map((r) => (
                <li key={`${r.collection}:${r.id}`}>
                    <Link
                        href={paths.document(r.collection, r.id)}
                        className="-mx-1.5 flex items-center gap-2.5 rounded-md px-1.5 py-1.5 transition-colors hover:bg-hover"
                    >
                        {labelled && <Tile name={r.collection} label={r.collectionLabel ?? r.collection} size="sm" />}
                        <span className="min-w-0 flex-1 text-[13px]">
                            <span className="block truncate font-medium">
                                {display(r.title) || t('common.untitled')}
                            </span>
                            <span className="block truncate text-[12px] text-muted" title={formatDate(r.updatedAt)}>
                                {labelled
                                    ? t('dashboard.recordLine', {
                                          collection: r.collectionLabel ?? r.collection,
                                          when: timeAgo(r.updatedAt),
                                      })
                                    : timeAgo(r.createdAt)}
                            </span>
                        </span>
                        {r.status && r.status !== 'published' && (
                            <Badge tone={statusTone(r.status)}>
                                {t(`table.status.${r.status as 'draft' | 'changed'}`)}
                            </Badge>
                        )}
                    </Link>
                </li>
            ))}
        </ul>
    );
}

function LatestCard({ id, data }: { id: string; data: LatestWidget }) {
    const paths = usePaths();
    return (
        <Card
            id={id}
            title={t('dashboard.latestIn', { collection: data.label })}
            action={
                <Link
                    href={paths.collection(data.collection, false)}
                    aria-label={t('dashboard.allOf', { collection: data.label, count: data.total })}
                    className="text-[12px] font-medium text-accent-text hover:underline"
                >
                    {t('dashboard.all', { count: data.total, n: formatNumber(data.total) })}
                </Link>
            }
        >
            {data.items.length === 0 ? (
                <p className="text-[13px] text-muted">
                    {t('dashboard.latestEmpty', { collection: data.label.toLowerCase() })}
                </p>
            ) : (
                <RecordRows items={data.items} />
            )}
        </Card>
    );
}

function MyDraftsCard({
    id,
    title,
    data,
}: {
    id: string;
    title: string;
    data: { items: WidgetRecord[]; total: number };
}) {
    return (
        <Card
            id={id}
            title={title}
            action={
                data.total > data.items.length ? (
                    <span className="text-[12px] text-subtle">
                        {t('dashboard.ofTotal', { shown: data.items.length, total: formatNumber(data.total) })}
                    </span>
                ) : undefined
            }
        >
            {data.items.length === 0 ? (
                <p className="flex items-center gap-1.5 text-[13px] text-muted">
                    <CircleCheck className="size-3.5 text-success" aria-hidden />
                    {t('dashboard.noDrafts')}
                </p>
            ) : (
                <RecordRows items={data.items} labelled />
            )}
        </Card>
    );
}

interface ReviewsData {
    items: {
        collection: string;
        collectionLabel: string;
        id: string;
        title: string;
        approvals: number;
        needed: number;
        movedAt: string;
    }[];
    total: number;
}

function ReviewsCard({ id, title, data }: { id: string; title: string; data: ReviewsData }) {
    const paths = usePaths();
    return (
        <Card
            id={id}
            title={title}
            action={
                <Link href={paths.reviews} className="text-[12px] font-medium text-accent-text hover:underline">
                    {t('dashboard.allReviews', { count: data.total, n: formatNumber(data.total) })}
                </Link>
            }
        >
            {data.items.length === 0 ? (
                <p className="flex items-center gap-1.5 text-[13px] text-muted">
                    <CircleCheck className="size-3.5 text-success" aria-hidden />
                    {t('dashboard.noReviews')}
                </p>
            ) : (
                <ul className="space-y-0.5">
                    {data.items.map((r) => (
                        <li key={`${r.collection}:${r.id}`}>
                            <Link
                                href={paths.document(r.collection, r.id)}
                                className="-mx-1.5 flex items-center gap-2.5 rounded-md px-1.5 py-1.5 transition-colors hover:bg-hover"
                            >
                                <Tile name={r.collection} label={r.collectionLabel} size="sm" />
                                <span className="min-w-0 flex-1 text-[13px]">
                                    <span className="block truncate font-medium">
                                        {r.title || t('common.untitled')}
                                    </span>
                                    <span className="block truncate text-[12px] text-muted">
                                        {t('dashboard.approvals', { count: r.approvals, needed: r.needed })}
                                    </span>
                                </span>
                            </Link>
                        </li>
                    ))}
                </ul>
            )}
        </Card>
    );
}

// --- Today (ADR 0050, phase 3) ----------------------------------------------

// TodayCard is a collection's day on its timeline, in the server's time
// zone: who arrives, leaves and stays, and the lanes free, as the
// timeline's phone agenda shows a day. Each row opens its record.
function TodayCard({ id, data }: { id: string; data: TodayWidget }) {
    const paths = usePaths();
    const timeline = `${paths.collection(data.collection, false)}?view=timeline&from=${data.from}`;
    const heading = new Intl.DateTimeFormat(formatLocale(), {
        weekday: 'long',
        day: 'numeric',
        month: 'long',
        timeZone: 'UTC',
    }).format(new Date(`${data.day}T00:00:00Z`));
    const laneName = (r: TodayRecord) =>
        r.lane === ''
            ? t('timeline.noLane', { lane: data.laneLabel.toLowerCase() })
            : display(r.laneTitle) || t('common.untitled');
    const more = (count: number, shown: number) =>
        count > shown && (
            <Link href={timeline} className="mt-1 self-start text-[12px] font-medium text-accent-text hover:underline">
                {t('dashboard.today.more', { count: count - shown, n: formatNumber(count - shown) })}
            </Link>
        );
    const records = (key: string, title: string, list: TodayWidget['arriving'], empty: string) => (
        <TodaySection id={`${id}-${key}`} title={title} count={list.count}>
            {list.items.length === 0 ? (
                <p className="text-[13px] text-muted">{empty}</p>
            ) : (
                <ul className="space-y-0.5">
                    {list.items.map((r) => (
                        <li key={r.id}>
                            <TodayRow
                                href={paths.document(data.collection, r.id)}
                                first={laneName(r)}
                                second={r.text || display(r.title) || t('common.untitled')}
                                code={r.code != null ? display(r.code) : ''}
                            />
                        </li>
                    ))}
                </ul>
            )}
            {more(list.count, list.items.length)}
        </TodaySection>
    );
    return (
        <Card
            id={id}
            title={t('dashboard.today.title', { collection: data.label })}
            action={
                <Link href={timeline} className="text-[12px] font-medium text-accent-text hover:underline">
                    {t('dashboard.today.timeline')}
                </Link>
            }
        >
            <p className="-mt-2 mb-3 text-[12px] text-muted">{heading}</p>
            <div className="grid gap-3 @lg:grid-cols-2 @4xl:grid-cols-4">
                {records('arriving', t('timeline.arriving'), data.arriving, t('dashboard.today.noArrivals'))}
                {records('leaving', t('timeline.leaving'), data.leaving, t('dashboard.today.noDepartures'))}
                {records('staying', t('timeline.staying'), data.staying, t('dashboard.today.noStays'))}
                <TodaySection
                    id={`${id}-free`}
                    title={data.dateTime ? t('dashboard.today.freeToday') : t('timeline.free')}
                    count={data.free.count}
                >
                    {data.free.items.length === 0 ? (
                        <p className="text-[13px] text-muted">
                            {data.dateTime ? t('dashboard.today.noneFreeToday') : t('dashboard.today.noneFree')}
                        </p>
                    ) : (
                        <ul className="space-y-0.5">
                            {data.free.items.map((l: TodayLane) => (
                                <li key={l.id}>
                                    <TodayRow
                                        href={paths.document(data.laneCollection, l.id)}
                                        first={display(l.title) || t('common.untitled')}
                                        second={l.note ?? ''}
                                        code=""
                                    />
                                </li>
                            ))}
                        </ul>
                    )}
                    {more(data.free.count, data.free.items.length)}
                </TodaySection>
            </div>
        </Card>
    );
}

// TodaySection is one of the day's lists, its count large like a figure.
// Screen readers hear its title and count as one heading.
function TodaySection({
    id,
    title,
    count,
    children,
}: {
    id: string;
    title: string;
    count: number;
    children: ReactNode;
}) {
    return (
        <section
            aria-labelledby={id}
            className="flex min-w-0 flex-col gap-1.5 rounded-lg bg-raised px-3 py-2.5 ring-1 ring-line"
        >
            <h3 id={id} className="flex items-baseline justify-between gap-2">
                <span aria-hidden className="text-[12px] text-muted">
                    {title}
                </span>
                <span aria-hidden className="text-lg font-semibold tabular-nums">
                    {formatNumber(count)}
                </span>
                <span className="sr-only">{t('timeline.sectionCount', { title, count: formatNumber(count) })}</span>
            </h3>
            {children}
        </section>
    );
}

function TodayRow({ href, first, second, code }: { href: string; first: string; second: string; code: string }) {
    return (
        <Link
            href={href}
            className="-mx-1.5 flex items-center gap-2.5 rounded-md px-1.5 py-1.5 transition-colors hover:bg-hover"
        >
            <span className="min-w-0 flex-1 text-[13px]">
                <span className="block truncate font-medium">{first}</span>
                {second && <span className="block truncate text-[12px] text-muted">{second}</span>}
            </span>
            {code && <span className="shrink-0 font-mono text-[11px] text-muted">{code}</span>}
        </Link>
    );
}

interface QuickCollection {
    name: string;
    label: string;
    singular: string;
}

function QuickCreateCard({ id, title, collections }: { id: string; title: string; collections: QuickCollection[] }) {
    const paths = usePaths();
    return (
        <Card id={id} title={title}>
            <ul className="flex flex-wrap gap-2">
                {collections.map((c) => (
                    <li key={c.name}>
                        <Link href={paths.create(c.name)} className={buttonClass('secondary', 'sm')}>
                            <Plus className="size-3.5" aria-hidden />
                            {t('collection.new', { singular: c.singular.toLowerCase() })}
                        </Link>
                    </li>
                ))}
            </ul>
        </Card>
    );
}

// A note is plain text, never HTML; line breaks are kept.
function NoteCard({ id, settings }: { id: string; settings: Record<string, string | number> }) {
    const title = String(settings.title ?? '') || t('dashboard.note');
    const link = String(settings.link ?? '');
    const isSite = link.startsWith('/');
    return (
        <Card id={id} title={title}>
            <div className="flex gap-2.5">
                <StickyNote className="mt-0.5 size-4 shrink-0 text-subtle" aria-hidden />
                <div className="min-w-0 flex-1 space-y-2 text-[13px]">
                    <p className="break-words whitespace-pre-line">{String(settings.text ?? '')}</p>
                    {link && (
                        <a
                            href={link}
                            {...(isSite ? {} : { target: '_blank', rel: 'noreferrer noopener' })}
                            className="inline-block font-medium break-all text-accent-text hover:underline"
                        >
                            {String(settings.linkText ?? '') || link}
                        </a>
                    )}
                </div>
            </div>
        </Card>
    );
}

// --- An application's widgets (ADR 0047, phase 2) ---------------------------

// AppLink is a link an application's widget gives: a path on the site in
// this tab, an address elsewhere in a new one. The server allows only
// http, https and paths.
function AppLink({ href, className, children }: { href: string; className: string; children: ReactNode }) {
    const isSite = href.startsWith('/');
    return (
        <a href={href} {...(isSite ? {} : { target: '_blank', rel: 'noreferrer noopener' })} className={className}>
            {children}
        </a>
    );
}

// AppWidgetCard draws what an application's widget loaded, with Pannier's
// own components: figures, a list, buttons or a plain text. Nothing it
// sends is read as HTML.
function AppWidgetCard({ id, title, view }: { id: string; title: string; view: AppWidgetView }) {
    switch (view?.view) {
        case 'figures':
            return (
                <Card id={id} title={title}>
                    <dl
                        aria-label={t('dashboard.app.figures')}
                        className="grid grid-cols-1 gap-3 @3xs:grid-cols-2 @md:grid-cols-3"
                    >
                        {view.figures.map((f, i) => {
                            const value = typeof f.value === 'number' ? formatNumber(f.value) : f.value;
                            return (
                                <div
                                    key={i}
                                    className="flex flex-col rounded-lg bg-raised px-3 py-2.5 ring-1 ring-line"
                                >
                                    <dt className="text-[12px] text-muted">{f.label}</dt>
                                    <dd className="text-lg font-semibold tabular-nums">
                                        {f.link ? (
                                            <AppLink href={f.link} className="text-accent-text hover:underline">
                                                {value}
                                            </AppLink>
                                        ) : (
                                            value
                                        )}
                                    </dd>
                                    {f.note && <dd className="text-[12px] text-muted">{f.note}</dd>}
                                </div>
                            );
                        })}
                    </dl>
                </Card>
            );
        case 'list':
            return (
                <Card
                    id={id}
                    title={title}
                    action={
                        view.more ? (
                            <AppLink
                                href={view.more.link}
                                className="text-[12px] font-medium text-accent-text hover:underline"
                            >
                                {view.more.label}
                            </AppLink>
                        ) : undefined
                    }
                >
                    {view.items.length === 0 ? (
                        <p className="text-[13px] text-muted">{view.empty || t('dashboard.app.empty')}</p>
                    ) : (
                        <ul className="space-y-0.5">
                            {view.items.map((item, i) => {
                                const body = (
                                    <span className="min-w-0 flex-1 text-[13px]">
                                        <span className="block truncate font-medium">{item.title}</span>
                                        {item.meta && (
                                            <span className="block truncate text-[12px] text-muted">{item.meta}</span>
                                        )}
                                    </span>
                                );
                                const row = '-mx-1.5 flex items-center gap-2.5 rounded-md px-1.5 py-1.5';
                                return (
                                    <li key={i}>
                                        {item.link ? (
                                            <AppLink
                                                href={item.link}
                                                className={`${row} transition-colors hover:bg-hover`}
                                            >
                                                {body}
                                            </AppLink>
                                        ) : (
                                            <div className={row}>{body}</div>
                                        )}
                                    </li>
                                );
                            })}
                        </ul>
                    )}
                </Card>
            );
        case 'links':
            return (
                <Card id={id} title={title}>
                    <ul className="flex flex-wrap gap-2">
                        {view.links.map((l, i) => (
                            <li key={i}>
                                <AppLink href={l.link} className={buttonClass('secondary', 'sm')}>
                                    {l.label}
                                </AppLink>
                            </li>
                        ))}
                    </ul>
                </Card>
            );
        case 'text':
            return (
                <Card id={id} title={title}>
                    <div className="space-y-2 text-[13px]">
                        <p className="break-words whitespace-pre-line">{view.text}</p>
                        {view.link && (
                            <AppLink
                                href={view.link}
                                className="inline-block font-medium break-all text-accent-text hover:underline"
                            >
                                {view.linkText || view.link}
                            </AppLink>
                        )}
                    </div>
                </Card>
            );
    }
    return null;
}

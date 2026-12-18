import { Head, Link, router, usePage } from '@inertiajs/react';
import { ChevronDown, ChevronLeft, ChevronRight, ChevronsLeft, Download, History, X } from 'lucide-react';
import { useState, type ReactNode } from 'react';

import Studio from '@/components/Studio';
import { Trans } from '@/components/Trans';
import {
    Avatar,
    Badge,
    EmptyState,
    IconButton,
    Menu,
    Page,
    buttonClass,
    cardClass,
    inputClass,
    compactSelectClass,
} from '@/components/ui';
import {
    causeKey,
    recordKey,
    releaseItemsKey,
    releaseKey,
    scheduleKey,
    submissionKey,
    tokenKey,
    transferKey,
    userKey,
    webhookKey,
} from '@/lib/activity';
import { changeLabeler } from '@/lib/changes';
import { formatDate } from '@/lib/format';
import { formatList, formatLocale, formatNumber, t, type MessageKey, type Params } from '@/lib/i18n';
import { jobTitle } from '@/lib/jobs';
import { useContentLocales } from '@/lib/locales';
import { aiTaskNames, modelLabel } from '@/lib/ai';
import { usePaths } from '@/lib/paths';
import { en } from '@/locales/en';
import type { ActivityFilters, FieldNames, LogEntry, LogGroup, SharedProps } from '@/types';

// A collection the user may see the activity of, with its fields' names
// for what each version changed.
interface CollectionOption extends FieldNames {
    name: string;
    label: string;
    singular: string;
    titleField: string;
}

// Where a page of Activity is (activity.go): its size, how many entries
// there are and how many are newer than its first. Counting stops at upTo,
// so a count of upTo means "at least".
interface Paging {
    limit: number;
    limits: number[];
    total: number;
    newer: number;
    upTo: number;
}

interface Props {
    groups: LogGroup[];
    nextCursor: string | null;
    prevCursor: string | null;
    paging: Paging;
    filters: ActivityFilters;
    // Names for an actor or record the filters point at, which the selects
    // cannot show.
    labels: { actor?: string; record?: string };
    collections: CollectionOption[];
    // The "What" groups this role may see.
    whatOptions: string[];
    // Everyone who can sign in, when the role may read the audit log.
    people: { value: string; label: string }[];
    canAudit: boolean;
    // Whether the "AI assisted" filter shows (ADR 0053): once AI has a key.
    aiFilter: boolean;
    // The IDs of the users among the actors and people who are deactivated
    // now (ADR 0038).
    deactivated: string[];
}

const groupLabels: Record<string, MessageKey> = {
    content: 'activity.group.content',
    publishing: 'activity.group.publishing',
    media: 'activity.group.media',
    people: 'activity.group.people',
    auth: 'activity.group.auth',
    schema: 'activity.group.schema',
    reviews: 'activity.group.reviews',
    submissions: 'activity.group.submissions',
};

// Activity is the merged log of ADR 0031: every change, one line per
// changeset, with sign-ins and other audit events between them. The
// filters live in the URL, so a filtered view can be linked to and shared.
export default function Activity({
    groups,
    nextCursor,
    prevCursor,
    paging,
    filters,
    labels,
    collections,
    whatOptions,
    people,
    canAudit,
    aiFilter,
    deactivated,
}: Props) {
    const { pannier, auth } = usePage<SharedProps>().props;
    const paths = usePaths();
    const me = auth.user ? `user:${auth.user.id}` : '';

    // go reloads the page with some filters changed; any change starts
    // again from the newest entry, at the same page size.
    function go(change: Partial<ActivityFilters>) {
        const next: ActivityFilters = { ...filters, cursor: '', after: '', ...change };
        router.get(paths.activity, query(next), { preserveState: true });
    }

    const exportHref = (format: string) => {
        const q = new URLSearchParams(query({ ...filters, cursor: '', after: '', limit: '' }));
        q.set('format', format);
        return `${paths.activity}/export?${q.toString()}`;
    };

    const actorOptions = [
        { value: '', label: t('activity.whoAnyone') },
        ...(me ? [{ value: me, label: t('activity.whoYou') }] : []),
        ...people
            .filter((p) => p.value !== me)
            .map((p) =>
                deactivated.includes(p.value.replace(/^user:/, ''))
                    ? { ...p, label: t('activity.actorDeactivated', { name: p.label }) }
                    : p,
            ),
    ];
    if (filters.actor && !actorOptions.some((o) => o.value === filters.actor)) {
        actorOptions.push({ value: filters.actor, label: labels.actor ?? filters.actor });
    }

    const chips: { key: string; label: string; clear: Partial<ActivityFilters> }[] = [];
    if (filters.subject_id) {
        chips.push({
            key: 'record',
            label: labels.record
                ? t('activity.filterRecord', { title: labels.record })
                : t('activity.filterRecordUnnamed'),
            clear: { subject_id: '' },
        });
    }
    if (filters.changeset) {
        chips.push({ key: 'changeset', label: t('activity.filterChangeset'), clear: { changeset: '' } });
    }
    if (filters.event) {
        chips.push({ key: 'event', label: t('activity.filterEvent', { event: filters.event }), clear: { event: '' } });
    }
    const filtered =
        filters.actor !== '' ||
        filters.group !== '' ||
        filters.subject !== '' ||
        filters.since !== '' ||
        filters.until !== '' ||
        filters.failed ||
        filters.ai ||
        chips.length > 0;

    // Lines under one heading per day.
    const days: { day: string; groups: LogGroup[] }[] = [];
    for (const g of groups) {
        const day = dayLabel(g.createdAt);
        const last = days[days.length - 1];
        if (last && last.day === day) {
            last.groups.push(g);
        } else {
            days.push({ day, groups: [g] });
        }
    }

    return (
        <Page
            width="wide"
            title={t('activity.title')}
            actions={
                <Menu
                    label={t('activity.export')}
                    trigger={(props) => (
                        <button type="button" {...props} className={buttonClass('secondary')}>
                            <Download className="size-4" aria-hidden /> {t('activity.export')}
                        </button>
                    )}
                    items={[
                        { label: t('activity.exportCsv'), onSelect: () => window.location.assign(exportHref('csv')) },
                        {
                            label: t('activity.exportJsonl'),
                            onSelect: () => window.location.assign(exportHref('jsonl')),
                        },
                    ]}
                />
            }
        >
            <Head title={t('app.pageTitle', { title: t('activity.title'), site: pannier.name })} />
            <div className="space-y-6">
                <section aria-label={t('activity.filters')} className={`${cardClass} space-y-3 p-4`}>
                    <div className="grid grid-cols-2 gap-3 sm:grid-cols-3 lg:grid-cols-5">
                        <FilterField id="actor" label={t('activity.who')}>
                            <select
                                id="actor"
                                className={inputClass}
                                value={filters.actor}
                                onChange={(e) => go({ actor: e.target.value })}
                            >
                                {actorOptions.map((o) => (
                                    <option key={o.value} value={o.value}>
                                        {o.label}
                                    </option>
                                ))}
                            </select>
                        </FilterField>
                        <FilterField id="group" label={t('activity.what')}>
                            <select
                                id="group"
                                className={inputClass}
                                value={filters.group}
                                onChange={(e) => go({ group: e.target.value })}
                            >
                                <option value="">{t('activity.whatEverything')}</option>
                                {whatOptions.map((g) => (
                                    <option key={g} value={g}>
                                        {groupLabels[g] ? t(groupLabels[g]) : g}
                                    </option>
                                ))}
                            </select>
                        </FilterField>
                        <FilterField id="subject" label={t('activity.collection')}>
                            <select
                                id="subject"
                                className={inputClass}
                                value={filters.subject}
                                onChange={(e) => go({ subject: e.target.value, subject_id: '' })}
                            >
                                <option value="">{t('activity.collectionAny')}</option>
                                {collections.map((c) => (
                                    <option key={c.name} value={c.name}>
                                        {c.label}
                                    </option>
                                ))}
                                {filters.subject && !collections.some((c) => c.name === filters.subject) && (
                                    <option value={filters.subject}>{filters.subject}</option>
                                )}
                            </select>
                        </FilterField>
                        <FilterField id="since" label={t('activity.since')}>
                            <input
                                id="since"
                                type="date"
                                className={inputClass}
                                value={filters.since.slice(0, 10)}
                                max={filters.until.slice(0, 10) || undefined}
                                onChange={(e) => go({ since: e.target.value })}
                            />
                        </FilterField>
                        <FilterField id="until" label={t('activity.until')}>
                            <input
                                id="until"
                                type="date"
                                className={inputClass}
                                value={filters.until.slice(0, 10)}
                                min={filters.since.slice(0, 10) || undefined}
                                onChange={(e) => go({ until: e.target.value })}
                            />
                        </FilterField>
                    </div>
                    <div className="flex flex-wrap items-center gap-2">
                        {canAudit && (
                            <label className="flex cursor-pointer items-center gap-2 text-[13px] text-muted">
                                <input
                                    type="checkbox"
                                    checked={filters.failed}
                                    onChange={(e) => go({ failed: e.target.checked })}
                                    className="size-4 accent-[var(--accent)]"
                                />
                                {t('activity.failedOnly')}
                            </label>
                        )}
                        {aiFilter && (
                            <label className="flex cursor-pointer items-center gap-2 text-[13px] text-muted">
                                <input
                                    type="checkbox"
                                    checked={filters.ai}
                                    onChange={(e) => go({ ai: e.target.checked })}
                                    className="size-4 accent-[var(--accent)]"
                                />
                                {t('activity.aiOnly')}
                            </label>
                        )}
                        {chips.map((chip) => (
                            <span
                                key={chip.key}
                                className="inline-flex h-7 items-center gap-1 rounded-md bg-accent-soft pe-0.5 ps-2.5 text-[12px] font-medium text-accent-text"
                            >
                                {chip.label}
                                <button
                                    type="button"
                                    onClick={() => go(chip.clear)}
                                    aria-label={t('activity.removeFilter', { label: chip.label })}
                                    title={t('activity.removeFilter', { label: chip.label })}
                                    className="grid size-6 place-items-center rounded hover:bg-hover"
                                >
                                    <X className="size-3" aria-hidden />
                                </button>
                            </span>
                        ))}
                        <div className="flex-1" />
                        {filtered && (
                            <Link href={paths.activity} className={buttonClass('ghost', 'sm')}>
                                {t('activity.clearFilters')}
                            </Link>
                        )}
                    </div>
                </section>

                {groups.length === 0 ? (
                    <div className={cardClass}>
                        <EmptyState icon={History} title={t('activity.emptyTitle')}>
                            {filtered ? t('activity.emptyFiltered') : t('activity.emptyAll')}
                        </EmptyState>
                    </div>
                ) : (
                    days.map((d) => (
                        <section key={d.day} aria-label={d.day}>
                            <h2 className="mb-1.5 px-1 text-[12px] font-medium text-subtle">{d.day}</h2>
                            <ol className={`${cardClass} divide-y divide-line`}>
                                {d.groups.map((g) => (
                                    <Line
                                        key={g.key}
                                        group={g}
                                        collections={collections}
                                        onlyThis={() => go({ changeset: g.changesetId })}
                                    />
                                ))}
                            </ol>
                        </section>
                    ))
                )}

                {groups.length > 0 && (
                    <Pager
                        paging={paging}
                        shown={groups.reduce((n, g) => n + g.entries.length, 0)}
                        onNewest={prevCursor ? () => go({}) : undefined}
                        onPrevious={prevCursor ? () => go({ after: prevCursor }) : undefined}
                        onNext={nextCursor ? () => go({ cursor: nextCursor }) : undefined}
                        onLimit={(n) => go({ limit: n === 50 ? '' : String(n) })}
                    />
                )}
            </div>
        </Page>
    );
}

Activity.layout = (page: React.ReactNode) => <Studio>{page}</Studio>;

// Pager pages through Activity the way the collection tables do: the
// entries shown out of how many, the page size, and previous and next with
// "Page 3 of 12". The log pages by cursor (an entry's time and ID), which
// costs the same deep in a long log as at its start, so there is no jump
// to a numbered page; "Newest" goes back to the start.
function Pager({
    paging,
    shown,
    onNewest,
    onPrevious,
    onNext,
    onLimit,
}: {
    paging: Paging;
    shown: number;
    onNewest?: () => void;
    onPrevious?: () => void;
    onNext?: () => void;
    onLimit: (n: number) => void;
}) {
    const { limit, total, newer, upTo } = paging;
    const totalMore = total >= upTo;
    const pages = Math.max(1, Math.ceil(total / limit));
    const page = Math.floor(newer / limit) + 1;
    const from = newer + 1;
    const to = newer + shown;
    return (
        <nav
            aria-label={t('list.pages')}
            className={`${cardClass} flex flex-wrap items-center gap-x-3 gap-y-2 px-3 py-2 text-[12px] text-muted`}
        >
            <span className="tabular-nums">
                {newer >= upTo
                    ? t('activity.pageDeep', { n: formatNumber(upTo) })
                    : totalMore
                      ? t('activity.rangeMore', {
                            from: formatNumber(from),
                            to: formatNumber(to),
                            total: formatNumber(upTo),
                        })
                      : t('list.range', { from: formatNumber(from), to: formatNumber(to), total: formatNumber(total) })}
            </span>
            <label className="flex items-center gap-1.5">
                <span>{t('table.perPage')}</span>
                <select
                    value={limit}
                    onChange={(e) => onLimit(Number(e.target.value))}
                    className={`${compactSelectClass} text-[12px]`}
                >
                    {paging.limits.map((n) => (
                        <option key={n} value={n}>
                            {n}
                        </option>
                    ))}
                </select>
            </label>
            <div className="flex-1" />
            <div className="flex items-center gap-0.5">
                <IconButton icon={ChevronsLeft} label={t('activity.newest')} disabled={!onNewest} onClick={onNewest} />
                <IconButton
                    icon={ChevronLeft}
                    label={t('list.previousPage')}
                    disabled={!onPrevious}
                    onClick={onPrevious}
                />
                <span className="px-1.5 text-fg tabular-nums" aria-current="page">
                    {newer >= upTo
                        ? t('activity.pageUnknown')
                        : totalMore
                          ? t('activity.pageOfMore', { page: formatNumber(page), pages: formatNumber(pages) })
                          : t('activity.pageOf', { page: formatNumber(page), pages: formatNumber(pages) })}
                </span>
                <IconButton icon={ChevronRight} label={t('list.nextPage')} disabled={!onNext} onClick={onNext} />
            </div>
        </nav>
    );
}

function FilterField({ id, label, children }: { id: string; label: string; children: ReactNode }) {
    return (
        <div className="min-w-0 space-y-1">
            <label htmlFor={id} className="block text-[12px] font-medium text-muted">
                {label}
            </label>
            {children}
        </div>
    );
}

// Line is one changeset or event: a sentence, who and when, and the
// details behind a toggle.
function Line({
    group,
    collections,
    onlyThis,
}: {
    group: LogGroup;
    collections: CollectionOption[];
    onlyThis: () => void;
}) {
    const [open, setOpen] = useState(false);
    const first = group.entries[0];
    if (!first) {
        return null;
    }
    // Files moved together to one folder (ADR 0044, phase 2) are one
    // sentence: "moved 12 files to Spring".
    const moved = movedTogether(group.entries);
    const more = moved ? 0 : group.entries.length - 1;
    const time = new Date(group.createdAt).toLocaleTimeString(formatLocale(), { hour: 'numeric', minute: '2-digit' });
    const origin: [string, string][] = [];
    if (group.via) {
        origin.push([t('activity.origin.via'), viaLabel(group.via)]);
    }
    if (group.ip) {
        origin.push([t('activity.origin.ip'), group.ip]);
    }
    if (group.userAgent) {
        origin.push([t('activity.origin.userAgent'), group.userAgent]);
    }
    if (group.host) {
        origin.push([t('activity.origin.host'), group.host]);
    }
    if (group.client) {
        origin.push([t('activity.origin.client'), group.client]);
    }
    if (group.note) {
        origin.push([t('activity.origin.note'), group.note]);
    }
    // A record action's run (ADR 0050): which, and who ran it, also when
    // it wrote as the system.
    if (group.actionLabel) {
        origin.push([t('activity.origin.action'), group.actionLabel]);
    }
    if (group.actionBy) {
        origin.push([t('activity.origin.actionBy'), group.actionBy.name]);
    }
    // The queued job or the workflow step that made the changes (ADR 0050,
    // section 6), by its name.
    if (group.job) {
        origin.push([
            group.via === 'workflow' ? t('activity.origin.process') : t('activity.origin.job'),
            jobTitle(group.job),
        ]);
    }
    origin.push([t('activity.origin.when'), formatDate(group.createdAt)]);

    return (
        <li>
            <div className="flex items-start gap-3 px-3 py-2.5">
                <span className="mt-0.5">
                    <Avatar name={first.actor.name || '?'} kind={first.actor.kind} />
                </span>
                <div className="min-w-0 flex-1">
                    <p className="text-[13px] text-fg">
                        {moved ? (
                            <MovedSentence entry={first} count={group.entries.length} folder={moved.folder} />
                        ) : (
                            <Sentence entry={first} collections={collections} />
                        )}
                        {more > 0 && (
                            <span className="ms-2 align-middle">
                                <Badge>{t('activity.more', { count: more })}</Badge>
                            </span>
                        )}
                        {first.outcome !== 'ok' && (
                            <span className="ms-2 align-middle">
                                <Badge tone="danger">
                                    {first.outcome === 'denied'
                                        ? t('activity.outcome.denied')
                                        : t('activity.outcome.failed')}
                                </Badge>
                            </span>
                        )}
                    </p>
                    <p className="mt-0.5 text-[12px] text-muted">
                        {time}
                        {group.via ? ` · ${viaLabel(group.via)}` : ''}
                    </p>
                    {open && (
                        <div className="mt-2.5 space-y-3">
                            <ul className="space-y-1.5">
                                {group.entries.map((e, i) => (
                                    <li key={e.id} className="text-[13px]">
                                        {(i > 0 || moved) && (
                                            <p>
                                                <Sentence entry={e} collections={collections} />
                                            </p>
                                        )}
                                        <EntryDetails entry={e} collections={collections} />
                                    </li>
                                ))}
                            </ul>
                            <dl className="grid grid-cols-[auto_1fr] gap-x-4 gap-y-1 rounded-md bg-raised px-3 py-2 text-[12px]">
                                {origin.map(([k, v]) => (
                                    <div key={k} className="contents">
                                        <dt className="text-subtle">{k}</dt>
                                        <dd className="min-w-0 break-words text-muted">{v}</dd>
                                    </div>
                                ))}
                            </dl>
                            {group.kind === 'version' && group.changesetId && (
                                <button type="button" onClick={onlyThis} className={buttonClass('ghost', 'sm')}>
                                    {t('activity.onlyThis')}
                                </button>
                            )}
                        </div>
                    )}
                </div>
                <button
                    type="button"
                    onClick={() => setOpen(!open)}
                    aria-expanded={open}
                    aria-label={open ? t('activity.hideDetails') : t('activity.showDetails')}
                    title={open ? t('activity.hideDetails') : t('activity.showDetails')}
                    className="grid size-7 shrink-0 place-items-center rounded-md text-muted hover:bg-hover hover:text-fg"
                >
                    {open ? (
                        <ChevronDown className="size-4" aria-hidden />
                    ) : (
                        <ChevronRight className="size-4" aria-hidden />
                    )}
                </button>
            </div>
        </li>
    );
}

// movedTogether reports whether a changeset's entries are files moved to
// one folder, more than one, and where to.
function movedTogether(entries: LogEntry[]): { folder: string } | null {
    if (entries.length < 2) {
        return null;
    }
    let folder: string | null = null;
    for (const e of entries) {
        const to = e.data?.folder;
        if (e.event !== 'media.updated' || !Array.isArray(to) || e.changed?.length !== 1 || e.changed[0] !== 'folder') {
            return null;
        }
        const path = pathText(to);
        if (folder !== null && folder !== path) {
            return null;
        }
        folder = path;
    }
    return { folder: folder ?? '' };
}

// MovedSentence says that someone moved many files to a folder at once.
function MovedSentence({ entry, count, folder }: { entry: LogEntry; count: number; folder: string }) {
    const { deactivated } = usePage<{ deactivated: string[] }>().props;
    const actor =
        entry.actor.kind === 'user' && entry.actor.id && deactivated.includes(entry.actor.id)
            ? t('activity.actorDeactivated', { name: entry.actor.name })
            : entry.actor.name || t('activity.someone');
    return (
        <Trans
            k={folder ? 'activity.e.media.movedMany' : 'activity.e.media.movedManyTop'}
            params={{ actor, count, folder }}
            values={{ b: (s) => <strong className="font-medium">{s}</strong> }}
        />
    );
}

// Sentence says what an entry did, as one translated sentence.
function Sentence({ entry, collections }: { entry: LogEntry; collections: CollectionOption[] }) {
    const { deactivated } = usePage<{ deactivated: string[] }>().props;
    const paths = usePaths();
    const data = entry.data ?? {};
    const text = (key: string) => (typeof data[key] === 'string' ? (data[key] as string) : '');
    const collection = collectionOf(entry, collections);
    const params: Params = {
        actor:
            entry.actor.kind === 'user' && entry.actor.id && deactivated.includes(entry.actor.id)
                ? t('activity.actorDeactivated', { name: entry.actor.name })
                : entry.actor.name || t('activity.someone'),
        title:
            entry.title ||
            (entry.event.startsWith('backup.') ? (entry.subject_id ?? '') : '') ||
            // A calendar feed of a lane the reader may not see (ADR 0050).
            (data.hidden === true ? t('activity.hiddenTitle') : '') ||
            t('activity.untitled'),
        collection: collection?.label ?? text('collection'),
        role: text('role'),
        // Whose passkey (ADR 0038), by their name now.
        user: text('user'),
        reason: text('reason'),
        format: text('format').toUpperCase(),
        event: entry.event,
        date: formatDate(text('before')),
        // A review workflow's stage (ADR 0031, phase 3b).
        stage: text('stage_label'),
        // Where a file or a folder of the media library moved to (ADR 0044).
        folder: pathText(data.folder ?? data.into),
        // A record action (ADR 0050), by its label when it ran.
        action: text('label'),
        count: number(data.count),
        // A translation removed, or confirmed still current (its language).
        language: text('removed_locale_label') || text('locale_label'),
        // Whom a record was given to, the page it moved under.
        owner: text('owner'),
        parent: text('parent'),
        // The document a release's change was about.
        item: text('item_title'),
        // A submission's new status.
        status: submissionStatus(text('to')),
    };
    // A collection that is a single record is named by its name.
    if (data.single === true && collection) {
        params.title = collection.label;
    }
    let bold = (s: ReactNode): ReactNode => <strong className="font-medium">{s}</strong>;

    let key = `activity.e.${entry.event}`;
    const caused = causeKey(entry);
    const schedule = scheduleKey(entry);
    const items = releaseItemsKey(entry);
    const special = recordKey(entry) ?? webhookKey(entry) ?? tokenKey(entry) ?? userKey(entry) ?? submissionKey(entry);
    if (caused) {
        // A version saved for a reason (ADR 0052).
        key = caused;
        params.number = entry.cause?.restored_from ?? 0;
        params.release = text('release_title');
        params.model = modelLabel(entry.cause?.ai?.model ?? '');
        params.tasks = formatList(aiTaskNames(entry.cause?.ai?.tasks ?? []));
        const original = data.original;
        if (
            caused === 'activity.e.record.duplicated' &&
            typeof original === 'string' &&
            collection &&
            entry.cause?.copy_of
        ) {
            // The original, while it exists and may be opened.
            params.title = original || params.title;
            const href = paths.document(collection.name, entry.cause.copy_of);
            bold = (s) => (
                <Link href={href} className="font-medium text-accent-text hover:underline">
                    {s}
                </Link>
            );
        }
    } else if (releaseKey(entry)) {
        key = releaseKey(entry) ?? key;
    } else if (items) {
        key = items.key;
        params.count = items.count;
    } else if (schedule) {
        key = schedule.key;
        params.date = formatDate(schedule.date);
        params.until = formatDate(schedule.until);
        params.reason = schedule.reason ?? '';
    } else if (special) {
        key = special;
    } else if (transferKey(entry)) {
        key = transferKey(entry) ?? key;
        params.count = number(data.count);
        params.owner = text('to_name');
    } else if (entry.event === 'agent.refused') {
        const name = text('collection');
        params.tool = text('tool');
        params.collection = collections.find((c) => c.name === name)?.label ?? name;
        key = name ? 'activity.e.agent.refusedIn' : 'activity.e.agent.refused';
    } else if (entry.event === 'auth.sign_in_failed') {
        const reason = text('reason');
        if (reason === 'throttled') {
            key = 'activity.e.auth.throttled';
        } else if (reason === 'deactivated') {
            key = 'activity.e.auth.deactivated';
        } else if (reason === 'passkey') {
            // Refused passkeys (ADR 0038): a counter that went backwards is the
            // one a security review looks for.
            key =
                text('passkey') === 'counter'
                    ? 'activity.e.auth.passkeyCounter'
                    : entry.actor.id
                      ? 'activity.e.auth.passkeyFailed'
                      : 'activity.e.auth.passkeyUnknown';
        } else if (reason === 'second_factor') {
            // A wrong code after a right password (ADR 0038, phase 2b).
            key = data.throttled
                ? 'activity.e.auth.codeThrottled'
                : data.second_factor === 'recovery_code'
                  ? 'activity.e.auth.recoveryFailed'
                  : data.refused === 'reused'
                    ? 'activity.e.auth.codeReused'
                    : 'activity.e.auth.codeFailed';
        } else if (reason === 'unknown_account') {
            key = data.throttled ? 'activity.e.auth.throttledUnknown' : 'activity.e.auth.unknownAccount';
        } else {
            key = 'activity.e.auth.wrongPassword';
        }
    } else if (entry.event === 'media.updated' && Array.isArray(data.folder) && entry.changed?.length === 1) {
        key = params.folder ? 'activity.e.media.moved' : 'activity.e.media.movedTop';
    } else if (entry.event === 'media_folder.updated' && Array.isArray(data.into)) {
        key = params.folder ? 'activity.e.media_folder.moved' : 'activity.e.media_folder.movedTop';
    } else if (entry.event === 'auth.signed_in' && data.method === 'passkey') {
        key = 'activity.e.auth.signedInPasskey';
    } else if (entry.event === 'auth.signed_in' && data.second_factor === 'totp') {
        key = 'activity.e.auth.signedInTOTP';
    } else if (entry.event === 'auth.signed_in' && data.second_factor === 'recovery_code') {
        key = 'activity.e.auth.signedInRecovery';
    } else if (entry.event === 'user.updated' && data.recovery_codes === true) {
        key = 'activity.e.user.recoveryCodes';
    } else if (entry.event === 'user.updated' && typeof data.second_factor === 'boolean') {
        key = data.second_factor ? 'activity.e.user.twoFactorOn' : 'activity.e.user.twoFactorOff';
    } else if (entry.event === 'user.updated' && data.password_removed === true) {
        key = 'activity.e.user.passwordRemoved';
    } else if (entry.event.startsWith('passkey.') && params.user && params.user !== params.actor) {
        key = `activity.e.${entry.event}For`;
    } else if (entry.event === 'user.updated' && typeof data.deactivated === 'boolean') {
        key = data.deactivated ? 'activity.e.user.deactivated' : 'activity.e.user.reactivated';
    } else if (entry.event === 'user.updated' && params.role) {
        key = 'activity.e.user.roleChanged';
    } else if (entry.event === 'auth.signed_out_everywhere' && data.except_current === true) {
        key = 'activity.e.auth.signedOutOthers';
    } else if (entry.event === 'action.run') {
        if (!entry.title) {
            params.title = text('title') || t('activity.untitled');
        }
        key = entry.outcome === 'ok' ? 'activity.e.action.run' : 'activity.e.action.refused';
    } else if (entry.event === 'comment.updated' && typeof data.resolved === 'boolean') {
        key = data.resolved ? 'activity.e.comment.resolved' : 'activity.e.comment.reopened';
    } else if (entry.event === 'review.given' || entry.event === 'review.withdrawn') {
        const changes = text('verdict') === 'request_changes';
        key =
            entry.event === 'review.given'
                ? changes
                    ? 'activity.e.review.changesRequested'
                    : 'activity.e.review.approved'
                : changes
                  ? 'activity.e.review.changesWithdrawn'
                  : 'activity.e.review.approvalWithdrawn';
    }
    if (!(key in en)) {
        key = 'activity.e.unknown';
    }
    return <Trans k={key as MessageKey} params={params} values={{ b: bold }} />;
}

function number(v: unknown): number {
    return typeof v === 'number' ? v : 0;
}

// submissionStatus names a submission's status in the person's language.
function submissionStatus(status: string): string {
    const key = `submissions.status.${status}`;
    return status && key in en ? t(key as MessageKey) : status;
}

// EntryDetails lists what changed, with a link to the version or record.
function EntryDetails({ entry, collections }: { entry: LogEntry; collections: CollectionOption[] }) {
    const paths = usePaths();
    const data = entry.data ?? {};
    const lines: ReactNode[] = [];
    const number = (key: string) => (typeof data[key] === 'number' ? (data[key] as number) : 0);
    const collection = collectionOf(entry, collections);
    const locales = useContentLocales();

    const text = (key: string) => (typeof data[key] === 'string' ? (data[key] as string) : '');

    if (
        entry.changed &&
        entry.changed.length > 0 &&
        entry.op === 'update' &&
        !entry.event.startsWith('comment.') &&
        !entry.event.startsWith('review.') &&
        !entry.event.startsWith('workflow.') &&
        !entry.event.startsWith('release.') &&
        !entry.event.startsWith('media_folder.') &&
        !entry.event.startsWith('webhook.')
    ) {
        const label =
            entry.subject === '@mail'
                ? mailFieldLabel
                : changeLabeler(entry.subject === '@media' ? 'media' : collection, locales);
        lines.push(t('activity.d.changed', { fields: formatList(entry.changed.map(label)) }));
    } else if (collection && entry.op === 'update' && entry.kind === 'version' && (entry.changed ?? []).length === 0) {
        // Every change was to fields the role hides (ADR 0043).
        lines.push(t('history.hiddenChanges'));
    }
    if (entry.event === 'mail.test_sent') {
        const host = typeof data.host === 'string' ? data.host : '';
        const kind = typeof data.kind === 'string' ? data.kind : typeof data.mailer === 'string' ? data.mailer : '';
        lines.push(host ? t('activity.d.mailTestHost', { kind, host }) : t('activity.d.mailTest', { kind }));
        if (number('code')) {
            lines.push(t('activity.d.mailCode', { code: number('code') }));
        }
    }
    for (const [list, key] of [
        [data.granted, 'activity.d.granted'],
        [data.revoked, 'activity.d.revoked'],
    ] as const) {
        if (Array.isArray(list)) {
            for (const g of list as { action: string; subject: string }[]) {
                lines.push(t(key, { action: actionLabel(g.action), subject: subjectLabel(g.subject, collections) }));
            }
        }
    }
    if (typeof data.super === 'boolean') {
        lines.push(data.super ? t('activity.d.superOn') : t('activity.d.superOff'));
    }
    if (typeof data.require_second_factor === 'boolean') {
        lines.push(
            data.require_second_factor ? t('activity.d.secondFactorRequired') : t('activity.d.secondFactorOptional'),
        );
    }
    // A schedule whose sentence names its dates does not repeat them.
    const scheduled = scheduleKey(entry);
    for (const [action, key] of [
        ['publish', 'activity.d.publishAt'],
        ['unpublish', 'activity.d.unpublishAt'],
    ] as const) {
        const sc = data[action] as { at?: string } | undefined;
        if (
            sc?.at &&
            (!scheduled || scheduled.key === 'activity.e.schedule.cleared' || !entry.changed?.includes(action))
        ) {
            lines.push(t(key, { when: formatDate(sc.at) }));
        }
    }
    if (entry.event === 'records.transferred' && data.left && typeof data.left === 'object') {
        const left = Object.values(data.left as Record<string, unknown>).reduce<number>(
            (n, v) => n + (typeof v === 'number' ? v : 0),
            0,
        );
        if (left > 0) {
            lines.push(t('activity.d.recordsLeft', { count: left }));
        }
    }
    if (entry.event === 'agent.refused' && text('reason')) {
        // Recorded in English, as the agent was told.
        lines.push(text('reason'));
    }
    if (entry.event === 'media.pruned') {
        lines.push(t('activity.d.variants', { count: number('variants') }));
        lines.push(t('activity.d.orphans', { count: number('orphans') }));
    }
    if (entry.event === 'audit.pruned') {
        lines.push(t('activity.d.deleted', { count: number('deleted') }));
    }
    if (entry.event === 'mail.log_pruned') {
        lines.push(t('activity.d.mailRowsDeleted', { count: number('count') }));
    }
    // Why a scheduled release could not be published, as recorded.
    if (entry.event === 'release.updated' && text('error')) {
        lines.push(t('activity.d.reason', { reason: text('error') }));
    }
    if (entry.event === 'notifications.pruned') {
        lines.push(t('activity.d.notificationsDeleted', { count: number('deleted') }));
    }
    if (entry.event === 'audit.exported') {
        lines.push(t('activity.d.exported', { count: number('entries') }));
    }
    if (entry.event === 'schema.applied' && Array.isArray(data.steps)) {
        for (const step of data.steps as { summary: string }[]) {
            lines.push(step.summary);
        }
    }
    if (entry.event === 'backup.restored') {
        if (typeof data.trail === 'string') {
            lines.push(t('activity.d.trail', { file: data.trail }));
        }
        if (typeof data.safety === 'string') {
            lines.push(t('activity.d.safety', { file: data.safety }));
        }
        if (number('paused_webhooks') > 0) {
            lines.push(t('activity.d.pausedWebhooks', { count: number('paused_webhooks') }));
        }
    }

    let link: ReactNode = null;
    if (entry.event.startsWith('review.')) {
        const c = text('collection');
        const id = text('record_id');
        if (c && id && collections.some((o) => o.name === c)) {
            link = (
                <Link href={paths.document(c, id)} className="text-accent-text hover:underline">
                    {t('activity.d.openRecord')}
                </Link>
            );
        }
    } else if (entry.event.startsWith('comment.')) {
        const c = text('collection');
        const id = text('record_id');
        if (entry.event !== 'comment.deleted' && c && id && collections.some((o) => o.name === c)) {
            link = (
                <Link
                    href={`${paths.document(c, id)}${paths.document(c, id).includes('?') ? '&' : '?'}${new URLSearchParams({ comment: text('thread_id') })}`}
                    className="text-accent-text hover:underline"
                >
                    {t('activity.d.openComment')}
                </Link>
            );
        }
    } else if (collection && entry.subject_id && entry.number) {
        link = (
            <Link
                href={paths.version(collection.name, entry.subject_id, entry.number)}
                className="text-accent-text hover:underline"
            >
                {t('activity.version', { number: entry.number })}
            </Link>
        );
    } else if (entry.event.startsWith('schedule.')) {
        const sc = (data.publish ?? data.unpublish) as { collection?: string; record_id?: string } | undefined;
        if (sc?.collection && sc.record_id && collections.some((c) => c.name === sc.collection)) {
            link = (
                <Link href={paths.document(sc.collection, sc.record_id)} className="text-accent-text hover:underline">
                    {t('activity.d.openRecord')}
                </Link>
            );
        }
    }
    if (lines.length === 0 && !link) {
        return null;
    }
    return (
        <div className="space-y-0.5 border-s-2 border-line ps-3 text-[12px] text-muted">
            {lines.map((line, i) => (
                <p key={i}>{line}</p>
            ))}
            {link && <p>{link}</p>}
        </div>
    );
}

function collectionOf(entry: LogEntry, collections: CollectionOption[]): CollectionOption | undefined {
    const name =
        entry.event.startsWith('schedule.') || entry.event.startsWith('comment.') || entry.event.startsWith('review.')
            ? (entry.data?.collection as string | undefined)
            : entry.event.startsWith('record.')
              ? entry.subject
              : undefined;
    return collections.find((c) => c.name === name);
}

// pathText writes a folder's path, names from the top level, as one line.
function pathText(v: unknown): string {
    return Array.isArray(v) ? v.filter((x) => typeof x === 'string').join(' / ') : '';
}

// mailFieldLabel names a field of the mail settings in a list of changes.
function mailFieldLabel(field: string): string {
    const key = `mail.field.${field}`;
    return key in en ? t(key as MessageKey) : field;
}

function viaLabel(via: string): string {
    const key = `activity.via.${via}`;
    return key in en ? t(key as MessageKey) : via;
}

function actionLabel(action: string): string {
    const key = `roles.action.${action}`;
    return key in en ? t(key as MessageKey) : action;
}

function subjectLabel(subject: string, collections: CollectionOption[]): string {
    switch (subject) {
        case '*':
            return t('activity.subject.every');
        case '@users':
            return t('activity.subject.users');
        case '@roles':
            return t('activity.subject.roles');
        case '@media':
            return t('activity.subject.media');
        case '@audit':
            return t('activity.subject.audit');
        case '@mail':
            return t('activity.subject.mail');
        case '@workflows':
            return t('activity.subject.workflows');
        case '@webhooks':
            return t('activity.subject.webhooks');
        case '@calendars':
            return t('activity.subject.calendars');
        case '@jobs':
            return t('activity.subject.jobs');
        case '@releases':
            return t('activity.subject.releases');
        case '@dashboard':
            return t('activity.subject.dashboard');
    }
    return collections.find((c) => c.name === subject)?.label ?? subject;
}

// query turns the filters into URL parameters, leaving out empty ones.
function query(f: ActivityFilters): Record<string, string> {
    const out: Record<string, string> = {};
    for (const [k, v] of Object.entries(f)) {
        if (k === 'failed' || k === 'ai') {
            if (v) {
                out[k] = '1';
            }
        } else if (typeof v === 'string' && v !== '') {
            out[k] = v;
        }
    }
    return out;
}

function dayLabel(value: string): string {
    const d = new Date(value);
    const today = new Date();
    const yesterday = new Date();
    yesterday.setDate(today.getDate() - 1);
    if (d.toDateString() === today.toDateString()) {
        return t('history.today');
    }
    if (d.toDateString() === yesterday.toDateString()) {
        return t('history.yesterday');
    }
    return d.toLocaleDateString(formatLocale(), { day: 'numeric', month: 'long', year: 'numeric' });
}

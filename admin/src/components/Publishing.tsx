import { router, usePage } from '@inertiajs/react';
import { ArrowRight, CalendarClock, TriangleAlert } from 'lucide-react';
import { useId, useState, type FormEvent } from 'react';

import { fromLocalInput, toLocalInput } from '@/components/FieldInput';
import { draftInfo, overdue, publishTone, scheduleText, schedulerDocs, statusLabel, statusTitle } from '@/lib/drafts';
import { display, formatDate, timeAgo } from '@/lib/format';
import { t } from '@/lib/i18n';
import { xsrfToken } from '@/lib/media';
import type { CollectionMeta, PannierRecord, PageMove, Schedule, SharedProps, UnpublishedLink } from '@/types';

import { Badge, Button, Dialog, inputClass } from './ui';

// The pieces of the editor and the list for collections with drafts
// (ADR 0024): the status, the schedule mark, the dialog that offers to
// publish linked records, and the schedule dialog.

// PublishBadge shows a working copy's status, with what it means on hover.
export function PublishBadge({ record }: { record: PannierRecord }) {
    const info = draftInfo(record);
    if (!info._status) {
        return null;
    }
    return (
        <span title={statusTitle(info)} className="inline-flex">
            <Badge tone={publishTone(info._status)}>{statusLabel(info._status)}</Badge>
        </span>
    );
}

// ScheduleMark is a clock that says, on hover, when the record publishes or
// unpublishes. It turns red when a schedule failed or is overdue.
export function ScheduleMark({ record }: { record: PannierRecord }) {
    const schedule = draftInfo(record)._schedule;
    if (!schedule) {
        return null;
    }
    const lines: string[] = [];
    if (schedule.publish_at) {
        lines.push(scheduleText('publish', schedule.publish_at));
    }
    if (schedule.unpublish_at) {
        lines.push(scheduleText('unpublish', schedule.unpublish_at));
    }
    const late = overdue(schedule.publish_at) || overdue(schedule.unpublish_at);
    if (schedule.error) {
        lines.push(t('drafts.scheduleFailed', { error: schedule.error }));
    } else if (late) {
        lines.push(t('drafts.scheduleOverdue'));
    }
    const label = lines.join('\n');
    return (
        <span title={label} aria-label={label} role="img" className="inline-flex shrink-0">
            <CalendarClock
                className={`size-3.5 ${schedule.error || late ? 'text-danger' : 'text-accent-text'}`}
                aria-hidden
            />
        </span>
    );
}

// --- Publishing with linked records ----------------------------------------

// LinksDialog lists the records a record links to that are not published,
// each with a checkbox, to publish them with it. Before publishing it
// offers "this one only"; after a save and publish, "not now".
export function LinksDialog({
    open,
    mode,
    title,
    singular,
    links,
    busy,
    onClose,
    onPublish,
}: {
    open: boolean;
    mode: 'before' | 'after';
    title: string;
    singular: string;
    links: UnpublishedLink[];
    busy: boolean;
    onClose: () => void;
    // with is the linked records to publish; alone publishes none of them.
    onPublish: (with_: { collection: string; id: string }[]) => void;
}) {
    const { pannier } = usePage<SharedProps>().props;
    const unique = links.filter((l, i) => links.findIndex((o) => o.collection === l.collection && o.id === l.id) === i);
    const [chosen, setChosen] = useState(
        () => new Set(unique.filter((l) => l.canPublish).map((l) => `${l.collection}:${l.id}`)),
    );
    const selected = unique.filter((l) => l.canPublish && chosen.has(`${l.collection}:${l.id}`));
    const label = (name: string) => pannier.collections.find((c) => c.name === name);
    const thing = singular.toLowerCase();

    return (
        <Dialog
            open={open}
            onClose={onClose}
            title={mode === 'before' ? t('links.titleBefore') : t('links.titleAfter')}
        >
            <div className="space-y-3 p-5">
                <h2 className="text-[15px] font-semibold">
                    {mode === 'before' ? t('links.titleBefore') : t('links.titleAfter')}
                </h2>
                <p className="text-[13px] text-muted">
                    {t(mode === 'before' ? 'links.bodyBefore' : 'links.bodyAfter', { count: unique.length, title })}
                </p>
                <ul className="divide-y divide-line rounded-lg ring-1 ring-line">
                    {unique.map((l) => {
                        const key = `${l.collection}:${l.id}`;
                        const c = label(l.collection);
                        return (
                            <li key={key}>
                                <label
                                    className={`flex items-center gap-3 px-3 py-2 text-[13px] ${l.canPublish ? 'cursor-pointer' : 'opacity-60'}`}
                                    title={
                                        l.canPublish
                                            ? undefined
                                            : t('links.cannotPublish', {
                                                  collection: (c?.label ?? l.collection).toLowerCase(),
                                              })
                                    }
                                >
                                    <input
                                        type="checkbox"
                                        checked={l.canPublish && chosen.has(key)}
                                        disabled={!l.canPublish || busy}
                                        onChange={(e) =>
                                            setChosen((all) => {
                                                const next = new Set(all);
                                                if (e.target.checked) {
                                                    next.add(key);
                                                } else {
                                                    next.delete(key);
                                                }
                                                return next;
                                            })
                                        }
                                        className="size-4 accent-[var(--accent)]"
                                    />
                                    <span className="min-w-0 flex-1 truncate font-medium">
                                        {display(l.title) || t('common.untitled')}
                                    </span>
                                    <span className="shrink-0 text-[12px] text-subtle">
                                        {l.canPublish ? (c?.singular ?? l.collection) : t('links.notAllowed')}
                                    </span>
                                </label>
                            </li>
                        );
                    })}
                </ul>
            </div>
            <div className="flex flex-wrap justify-end gap-2 border-t border-line bg-raised px-5 py-3">
                {mode === 'before' ? (
                    <Button tone="secondary" onClick={() => onPublish([])} disabled={busy}>
                        {t('links.publishOnly', { thing })}
                    </Button>
                ) : (
                    <Button tone="secondary" onClick={onClose} disabled={busy}>
                        {t('links.notNow')}
                    </Button>
                )}
                <Button
                    onClick={() => onPublish(selected.map((l) => ({ collection: l.collection, id: l.id })))}
                    disabled={busy || (mode === 'after' && selected.length === 0)}
                    autoFocus
                >
                    {mode === 'before'
                        ? selected.length === 0
                            ? t('links.publish')
                            : t('links.publishCount', { count: selected.length + 1 })
                        : t('links.publishCount', { count: selected.length })}
                </Button>
            </div>
        </Dialog>
    );
}

// --- Publishing at a new address (ADR 0033) -----------------------------------

// fetchMoves asks the server where publishing would move the record: the
// working copy with the editor's unsaved values on top, in the locale on
// view. A failure counts as no move: the dialog only informs.
export async function fetchMoves(url: string, locale: string, values: Record<string, unknown>): Promise<PageMove[]> {
    try {
        const response = await fetch(url, {
            method: 'POST',
            body: JSON.stringify({ locale, values }),
            headers: {
                Accept: 'application/json',
                'Content-Type': 'application/json',
                'X-XSRF-TOKEN': xsrfToken(),
            },
        });
        if (!response.ok) {
            return [];
        }
        return ((await response.json()) as { moves: PageMove[] }).moves ?? [];
    } catch {
        return [];
    }
}

// MoveDialog says that publishing moves the page, from where to where in
// each locale, and that a redirect will be added from the old address,
// with a box to leave it out.
export function MoveDialog({
    open,
    moves,
    below = 0,
    localeLabel,
    busy,
    onClose,
    onPublish,
}: {
    open: boolean;
    moves: PageMove[];
    // In a page tree (ADR 0040): the published pages under it, which move
    // with it, each with a redirect.
    below?: number;
    // The name of a content locale, for a site with more than one.
    localeLabel?: (code: string) => string;
    busy: boolean;
    onClose: () => void;
    onPublish: (redirect: boolean) => void;
}) {
    const [redirect, setRedirect] = useState(true);
    const boxId = useId();
    const several = moves.length > 1 || (moves[0]?.locale ?? '') !== '';
    return (
        <Dialog open={open} onClose={onClose} title={t('moves.title')} className="max-w-lg">
            <div className="space-y-3 p-5">
                <h2 className="text-[15px] font-semibold">{t('moves.title')}</h2>
                <ul className="space-y-2">
                    {moves.map((m) => (
                        <li key={`${m.locale}:${m.from}`} className="text-[13px]">
                            <p className="text-muted">
                                {several && localeLabel && m.locale
                                    ? t('moves.bodyIn', { locale: localeLabel(m.locale), from: m.from, to: m.to })
                                    : t('moves.body', { from: m.from, to: m.to })}
                            </p>
                            <p
                                className="mt-1 flex flex-wrap items-center gap-1.5 font-mono text-[12px] text-fg"
                                aria-hidden="true"
                            >
                                <span className="break-all">{m.from}</span>
                                <ArrowRight className="size-3.5 shrink-0 text-subtle" />
                                <span className="break-all">{m.to}</span>
                            </p>
                        </li>
                    ))}
                </ul>
                {below > 0 && <p className="text-[13px] text-muted">{t('tree.movesBelow', { count: below })}</p>}
                <div className="flex items-start gap-2.5 rounded-lg bg-raised p-3 ring-1 ring-line">
                    <input
                        id={boxId}
                        type="checkbox"
                        checked={redirect}
                        disabled={busy}
                        onChange={(e) => setRedirect(e.target.checked)}
                        aria-describedby={`${boxId}-help`}
                        className="mt-0.5 size-4 shrink-0 accent-[var(--accent)]"
                    />
                    <div className="text-[13px]">
                        <label htmlFor={boxId} className="font-medium">
                            {t('moves.redirect', { count: moves.length })}
                        </label>
                        <p id={`${boxId}-help`} className="text-muted">
                            {t('moves.redirectHelp')}
                        </p>
                    </div>
                </div>
            </div>
            <div className="flex justify-end gap-2 border-t border-line bg-raised px-5 py-3">
                <Button tone="secondary" onClick={onClose} disabled={busy}>
                    {t('common.cancel')}
                </Button>
                <Button onClick={() => onPublish(redirect)} disabled={busy} autoFocus>
                    {t('moves.publish')}
                </Button>
            </div>
        </Dialog>
    );
}

// --- Scheduling --------------------------------------------------------------

// ScheduleDialog sets when a record publishes and unpublishes, in the
// editor's own time zone, and cancels either. A publish pins the latest
// save, so the dialog says when there are saves since.
export function ScheduleDialog({
    open,
    onClose,
    collection,
    url,
    base,
    dirty,
    schedules,
}: {
    open: boolean;
    onClose: () => void;
    collection: CollectionMeta;
    // The record's schedule URL.
    url: string;
    // The latest save, which a scheduled publish publishes.
    base: number;
    dirty: boolean;
    schedules: Schedule[];
}) {
    return (
        <Dialog open={open} onClose={onClose} title={t('schedule.title')} className="max-w-lg">
            <ScheduleForm
                onClose={onClose}
                collection={collection}
                url={url}
                base={base}
                dirty={dirty}
                schedules={schedules}
            />
        </Dialog>
    );
}

function ScheduleForm({
    onClose,
    collection,
    url,
    base,
    dirty,
    schedules,
}: Omit<Parameters<typeof ScheduleDialog>[0], 'open'>) {
    const existing = {
        publish: schedules.find((s) => s.action === 'publish'),
        unpublish: schedules.find((s) => s.action === 'unpublish'),
    };
    const [values, setValues] = useState({
        publish: toLocalInput(existing.publish?.at ?? null),
        unpublish: toLocalInput(existing.unpublish?.at ?? null),
    });
    const [errors, setErrors] = useState<Record<string, string>>({});
    const [busy, setBusy] = useState(false);
    const zone = Intl.DateTimeFormat().resolvedOptions().timeZone;
    const thing = collection.singular.toLowerCase();

    // What would change: a new time, a failed schedule set again, or a
    // publish that would now pin a newer save.
    const send = (action: 'publish' | 'unpublish') => {
        const value = values[action];
        const was = existing[action];
        if (!value) {
            return false;
        }
        return (
            !was ||
            value !== toLocalInput(was.at) ||
            !!was.error ||
            (action === 'publish' && (was.version ?? 0) !== base)
        );
    };
    const changes = send('publish') || send('unpublish');
    const general = Object.entries(errors).filter(([k]) => k !== 'publish_at' && k !== 'unpublish_at');
    const fieldLabel = (name: string) => collection.fields.find((f) => f.name === name)?.label ?? name;

    function submit(e: FormEvent) {
        e.preventDefault();
        if (!changes || busy) {
            return;
        }
        const data: Record<string, string | number> = { _version: base };
        if (send('publish')) {
            data.publish_at = utc(values.publish);
        }
        if (send('unpublish')) {
            data.unpublish_at = utc(values.unpublish);
        }
        router.put(url, data, {
            preserveScroll: true,
            preserveState: true,
            onStart: () => setBusy(true),
            onFinish: () => setBusy(false),
            onError: (errs) => setErrors(errs),
            onSuccess: (page) => {
                if (!(page.props as unknown as SharedProps).flash?.error) {
                    onClose();
                }
            },
        });
    }

    function cancel(action: 'publish' | 'unpublish') {
        router.delete(`${url}${url.includes('?') ? '&' : '?'}action=${action}`, {
            preserveScroll: true,
            preserveState: true,
            onStart: () => setBusy(true),
            onFinish: () => setBusy(false),
            onSuccess: () => setValues((v) => ({ ...v, [action]: '' })),
        });
    }

    const row = (action: 'publish' | 'unpublish', label: string) => {
        const was = existing[action];
        const id = `schedule-${action}`;
        const error = errors[`${action}_at`];
        const late = was && !was.error && overdue(was.at);
        return (
            <div className="space-y-1.5">
                <label htmlFor={id} className="block text-[13px] font-medium">
                    {label}
                </label>
                <div className="flex flex-wrap items-center gap-2">
                    <input
                        id={id}
                        type="datetime-local"
                        className={`${inputClass} max-w-60 tabular-nums`}
                        // To the minute: a schedule has no use for seconds,
                        // which the browser would otherwise show.
                        step={60}
                        value={values[action].slice(0, 16)}
                        min={toLocalInput(new Date().toISOString()).slice(0, 16)}
                        disabled={busy}
                        aria-invalid={error ? true : undefined}
                        onChange={(e) => setValues((v) => ({ ...v, [action]: e.target.value }))}
                    />
                    {was && (
                        <Button tone="ghost" size="sm" onClick={() => cancel(action)} disabled={busy}>
                            {action === 'publish' ? t('schedule.cancelPublish') : t('schedule.cancelUnpublish')}
                        </Button>
                    )}
                </div>
                {was && (
                    <p className="text-[12px] text-muted">
                        {action === 'publish' && was.version
                            ? t('schedule.setByVersion', {
                                  actor: was.actor_name,
                                  ago: timeAgo(was.created_at),
                                  version: was.version,
                              })
                            : t('schedule.setBy', { actor: was.actor_name, ago: timeAgo(was.created_at) })}
                        {action === 'publish' && was.version && was.version < base && !was.error && (
                            <span className="text-warning"> {t('schedule.savedSince', { base })}</span>
                        )}
                    </p>
                )}
                {was?.error && (
                    <p className="text-[12px] text-danger">
                        {t('schedule.failed', { ago: timeAgo(was.failed_at), error: was.error })}
                    </p>
                )}
                {was && late && (
                    <p className="text-[12px] text-danger">{t('schedule.overdue', { ago: timeAgo(was.at) })}</p>
                )}
                {error && <p className="text-[12px] text-danger">{error}</p>}
            </div>
        );
    };

    return (
        <form onSubmit={submit} noValidate>
            <div className="space-y-4 p-5">
                <div className="space-y-1">
                    <h2 className="text-[15px] font-semibold">{t('schedule.title')}</h2>
                    <p className="text-[13px] text-muted">
                        {t(dirty ? 'schedule.introDirty' : 'schedule.intro', { zone, base })}
                    </p>
                </div>
                {general.length > 0 && (
                    <div className="space-y-1 rounded-lg bg-danger-soft p-3 text-[13px] text-danger">
                        <p className="font-medium">{t('schedule.cannotPublish', { thing })}</p>
                        <ul className="list-disc ps-5">
                            {general.map(([k, message]) => (
                                <li key={k}>{t('schedule.fieldError', { field: fieldLabel(k), message })}</li>
                            ))}
                        </ul>
                    </div>
                )}
                {row('publish', t('schedule.publishAt'))}
                {row('unpublish', t('schedule.unpublishAt'))}
            </div>
            <div className="flex justify-end gap-2 border-t border-line bg-raised px-5 py-3">
                <Button tone="secondary" onClick={onClose}>
                    {t('common.cancel')}
                </Button>
                <Button type="submit" disabled={busy || !changes}>
                    {t('schedule.submit')}
                </Button>
            </div>
        </form>
    );
}

// utc turns a datetime-local value into the UTC time the server takes.
function utc(local: string): string {
    const value = fromLocalInput(local);
    return typeof value === 'string' ? value : '';
}

// ScheduleBanner sits under the editor's header while a record has a
// schedule: when it runs, and what went wrong if it failed or is overdue.
export function ScheduleBanner({
    schedules,
    base,
    onChange,
}: {
    schedules: Schedule[];
    base: number;
    onChange?: () => void;
}) {
    if (schedules.length === 0) {
        return null;
    }
    const failed = schedules.find((s) => s.error);
    const late = schedules.find((s) => !s.error && overdue(s.at));
    const tone = failed || late ? 'bg-danger-soft text-danger' : 'bg-accent-soft text-accent-text';
    const Icon = failed || late ? TriangleAlert : CalendarClock;
    return (
        <div className={`mb-4 flex flex-wrap items-center gap-x-3 gap-y-2 rounded-xl px-4 py-2.5 text-[13px] ${tone}`}>
            <Icon className="size-4 shrink-0" aria-hidden />
            <div className="flex min-w-0 flex-1 flex-wrap items-center justify-between gap-2">
                <div className="min-w-0 space-y-0.5">
                    {schedules.map((s) => (
                        <p key={s.action}>
                            <span className="font-medium">
                                {s.action === 'publish'
                                    ? t('banner.publishes', { version: s.version ?? '' })
                                    : t('banner.unpublishes')}
                            </span>{' '}
                            <span title={formatDate(s.at)}>{formatDate(s.at)}</span>
                            {s.action === 'publish' && s.version && s.version < base && !s.error && (
                                <span className="opacity-80"> · {t('banner.notIncluded', { base })}</span>
                            )}
                        </p>
                    ))}
                    {failed ? (
                        <p>
                            {t(failed.action === 'publish' ? 'banner.failedPublish' : 'banner.failedUnpublish', {
                                error: failed.error ?? '',
                            })}
                        </p>
                    ) : (
                        late && (
                            <p>
                                {t('banner.overdue', { ago: timeAgo(late.at) })}{' '}
                                <a
                                    href={schedulerDocs}
                                    target="_blank"
                                    rel="noreferrer"
                                    className="font-medium underline underline-offset-2"
                                >
                                    {t('banner.howToRun')}
                                </a>
                            </p>
                        )
                    )}
                </div>
                {onChange && (
                    <Button size="sm" tone="secondary" onClick={onChange}>
                        {t('common.change')}
                    </Button>
                )}
            </div>
        </div>
    );
}

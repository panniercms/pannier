import { Head, Link, router, usePage } from '@inertiajs/react';
import { AlertTriangle, CalendarClock, ExternalLink, Package, Rocket, Trash2, Undo2 } from 'lucide-react';
import { useId, useState, type FormEvent } from 'react';

import { fromLocalInput, toLocalInput } from '@/components/FieldInput';
import { releaseStatusLabel, releaseTone } from '@/components/Releases';
import Studio from '@/components/Studio';
import { formatDate, timeAgo } from '@/lib/format';
import { formatNumber, t } from '@/lib/i18n';
import type { Permission, ReleaseItemRow, ReleaseProblemRow, ReleaseSummary, SharedProps } from '@/types';

import {
    Badge,
    Button,
    buttonClass,
    cardClass,
    CardHeader,
    ConfirmDialog,
    Dialog,
    EmptyState,
    inputClass,
    Page,
    pageTitleClass,
} from '@/components/ui';

// A release (ADR 0031, section 3): its documents, each with the version it
// publishes and what changed outside it since it was added; what stands in
// the way of publishing it; and Publish, Schedule and Revert. A conflict (a
// document published outside the release since it was added) is resolved
// per document: keep the release's version, update to the latest save, or
// remove it.

interface Props {
    release: ReleaseSummary;
    items: ReleaseItemRow[];
    hidden: number;
    blockers: ReleaseProblemRow[];
    warnings: ReleaseProblemRow[];
    previewUrl: string | null;
    can: { update: Permission; delete: Permission; publish: Permission };
}

function titleOf(item: ReleaseItemRow): string {
    return typeof item.title === 'string' && item.title !== '' ? item.title : t('common.untitled');
}

export default function Release({ release, items, hidden, blockers, warnings, previewUrl, can }: Props) {
    const { pannier } = usePage<SharedProps>().props;
    const base = `${pannier.path}/releases/${release.id}`;
    const [busy, setBusy] = useState(false);
    const [confirm, setConfirm] = useState<'' | 'publish' | 'revert' | 'delete'>('');
    const [scheduling, setScheduling] = useState(false);
    const [include, setInclude] = useState<string[]>([]);
    const options = {
        preserveScroll: true,
        onStart: () => setBusy(true),
        onFinish: () => {
            setBusy(false);
            setConfirm('');
        },
    };
    const editable = release.status === 'open' || release.status === 'reverted';
    const byItem = (key: string) => blockers.filter((b) => b.item === key);
    const warningsOf = (key: string) => warnings.filter((w) => w.item === key);
    const general = blockers.filter((b) => !b.item);
    const changedSince = items.filter((i) => i.changedSincePublished);

    function resolve(item: ReleaseItemRow, how: 'latest' | 'keep') {
        router.patch(
            `${base}/items/${item.collection}/${item.id}`,
            { resolve: how, _revision: release.revision },
            options,
        );
    }
    function remove(item: ReleaseItemRow) {
        router.delete(`${base}/items/${item.collection}/${item.id}`, options);
    }

    const actions = (
        <div className="flex flex-wrap items-center gap-2">
            {previewUrl && (
                <a href={previewUrl} target="_blank" rel="noreferrer" className={buttonClass('secondary')}>
                    <ExternalLink className="size-4" aria-hidden />
                    {t('releases.preview')}
                    <span className="sr-only">{t('releases.opensNewTab')}</span>
                </a>
            )}
            {editable && can.publish.allowed && (
                <>
                    <Button tone="secondary" onClick={() => setScheduling(true)} disabled={busy || blockers.length > 0}>
                        <CalendarClock className="size-4" aria-hidden />
                        {t('releases.schedule')}
                    </Button>
                    <Button onClick={() => setConfirm('publish')} disabled={busy || blockers.length > 0}>
                        <Rocket className="size-4" aria-hidden />
                        {t('releases.publish')}
                    </Button>
                </>
            )}
            {release.status === 'scheduled' && can.update.allowed && (
                <Button tone="secondary" onClick={() => router.delete(`${base}/schedule`, options)} disabled={busy}>
                    {t('releases.unschedule')}
                </Button>
            )}
            {release.status === 'published' && can.publish.allowed && (
                <Button tone="secondary" onClick={() => setConfirm('revert')} disabled={busy}>
                    <Undo2 className="size-4" aria-hidden />
                    {t('releases.revert')}
                </Button>
            )}
            {can.delete.allowed && (
                <Button tone="ghost" onClick={() => setConfirm('delete')} disabled={busy}>
                    <Trash2 className="size-4" aria-hidden />
                    {t('releases.delete')}
                </Button>
            )}
        </div>
    );

    return (
        <Page
            title={
                <span className="flex flex-wrap items-center gap-2">
                    <h1 className={pageTitleClass}>{release.title}</h1>
                    <Badge tone={releaseTone(release.status)}>{releaseStatusLabel(release.status)}</Badge>
                </span>
            }
            description={release.description || undefined}
            actions={actions}
        >
            <Head title={t('app.pageTitle', { title: release.title, site: pannier.name })} />
            <p className="mb-4 text-[13px] text-muted">
                <Link href={`${pannier.path}/releases`} className="hover:underline">
                    {t('releases.back')}
                </Link>
                {' · '}
                {release.status === 'scheduled' && release.publishAt
                    ? t('releases.scheduledFor', { at: formatDate(release.publishAt) })
                    : release.status === 'published' && release.publishedAt
                      ? t('releases.publishedAt', { at: formatDate(release.publishedAt) })
                      : t('releases.createdBy', { actor: release.createdBy.name, ago: timeAgo(release.createdAt) })}
            </p>

            {release.error && (
                <div role="status" className={`${cardClass} mb-4 flex gap-2 px-4 py-3 text-[13px] text-danger`}>
                    <AlertTriangle className="mt-0.5 size-4 shrink-0" aria-hidden />
                    <span>{release.error}</span>
                </div>
            )}

            {(general.length > 0 || (editable && blockers.length > 0)) && (
                <section aria-labelledby="release-blockers" className={`${cardClass} mb-4`}>
                    <CardHeader>
                        <h2 id="release-blockers" className="text-[13px] font-semibold">
                            {t('releases.blockersTitle', { count: blockers.length })}
                        </h2>
                    </CardHeader>
                    <ul className="space-y-1 px-4 pb-3 text-[13px]">
                        {blockers.map((b, i) => (
                            <li key={i} className="flex gap-2">
                                <AlertTriangle className="mt-0.5 size-3.5 shrink-0 text-warning" aria-hidden />
                                <span>{b.text}</span>
                            </li>
                        ))}
                    </ul>
                </section>
            )}

            <section aria-labelledby="release-items" className={cardClass}>
                <CardHeader>
                    <h2 id="release-items" className="text-[13px] font-semibold">
                        {t('releases.itemsTitle')}{' '}
                        <span className="font-normal text-muted tabular-nums">{formatNumber(items.length)}</span>
                    </h2>
                </CardHeader>
                {items.length === 0 ? (
                    <EmptyState icon={Package} title={t('releases.empty')}>
                        {t('releases.emptyHint')}
                    </EmptyState>
                ) : (
                    <ul className="divide-y divide-line/60">
                        {items.map((item) => {
                            const problems = byItem(item.key);
                            const notes = warningsOf(item.key);
                            return (
                                <li key={item.key} className="space-y-2 px-4 py-3">
                                    <div className="flex flex-wrap items-center gap-x-3 gap-y-1">
                                        <span className="min-w-0 flex-1 space-y-0.5">
                                            {item.missing ? (
                                                <span className="block font-medium">{t('releases.deleted')}</span>
                                            ) : (
                                                <Link href={item.url} className="block font-medium hover:underline">
                                                    {titleOf(item)}
                                                </Link>
                                            )}
                                            <span className="block text-[12px] text-muted">
                                                {item.collectionLabel}
                                                {' · '}
                                                {item.action === 'unpublish'
                                                    ? t('releases.unpublishes')
                                                    : t('releases.publishesVersion', { version: item.version })}
                                                {item.versionUrl && (
                                                    <>
                                                        {' · '}
                                                        <Link href={item.versionUrl} className="underline">
                                                            {t('releases.showChanges')}
                                                        </Link>
                                                    </>
                                                )}
                                            </span>
                                        </span>
                                        <span className="flex flex-wrap items-center gap-2">
                                            {item.conflict && (
                                                <Badge tone="danger">{t('releases.conflictBadge')}</Badge>
                                            )}
                                            {!item.conflict && item.changedSinceAdded && (
                                                <Badge tone="warning">{t('releases.changedBadge')}</Badge>
                                            )}
                                            {item.changedSincePublished && (
                                                <Badge tone="warning">{t('releases.changedSincePublished')}</Badge>
                                            )}
                                        </span>
                                    </div>
                                    {problems.length > 0 && (
                                        <ul className="space-y-0.5 text-[12px] text-danger">
                                            {problems.map((p, i) => (
                                                <li key={i}>{p.text}</li>
                                            ))}
                                        </ul>
                                    )}
                                    {notes.length > 0 && (
                                        <ul className="space-y-0.5 text-[12px] text-muted">
                                            {notes.map((p, i) => (
                                                <li key={i}>{p.text}</li>
                                            ))}
                                        </ul>
                                    )}
                                    {editable && can.update.allowed && (
                                        <div className="flex flex-wrap gap-2">
                                            {item.conflict && (
                                                <Button
                                                    tone="secondary"
                                                    size="sm"
                                                    onClick={() => resolve(item, 'keep')}
                                                    disabled={busy}
                                                >
                                                    {t('releases.keep')}
                                                </Button>
                                            )}
                                            {(item.conflict || item.changedSinceAdded) && !item.missing && (
                                                <Button
                                                    tone="secondary"
                                                    size="sm"
                                                    onClick={() => resolve(item, 'latest')}
                                                    disabled={busy}
                                                >
                                                    {t('releases.update')}
                                                </Button>
                                            )}
                                            <Button tone="ghost" size="sm" onClick={() => remove(item)} disabled={busy}>
                                                {t('releases.remove')}
                                                <span className="sr-only">: {titleOf(item)}</span>
                                            </Button>
                                        </div>
                                    )}
                                </li>
                            );
                        })}
                    </ul>
                )}
                {hidden > 0 && (
                    <p className="border-t border-line/60 px-4 py-3 text-[12px] text-muted">
                        {t('releases.hidden', { count: hidden })}
                    </p>
                )}
            </section>

            <ConfirmDialog
                open={confirm === 'publish'}
                onClose={() => setConfirm('')}
                onConfirm={() => router.post(`${base}/publish`, { _revision: release.revision }, options)}
                title={t('releases.publishTitle', { title: release.title })}
                confirm={t('releases.publish')}
                tone="primary"
                busy={busy}
            >
                {t('releases.publishBody', { count: items.length })}
            </ConfirmDialog>
            <ConfirmDialog
                open={confirm === 'revert'}
                onClose={() => setConfirm('')}
                onConfirm={() => router.post(`${base}/revert`, { _revision: release.revision, include }, options)}
                title={t('releases.revertTitle', { title: release.title })}
                confirm={t('releases.revert')}
                busy={busy}
            >
                <p>{t('releases.revertBody')}</p>
                {changedSince.length > 0 && (
                    <fieldset className="mt-3 space-y-1.5">
                        <legend className="mb-1 font-medium text-fg">{t('releases.revertChanged')}</legend>
                        {changedSince.map((item) => (
                            <label key={item.key} className="flex items-center gap-2">
                                <input
                                    type="checkbox"
                                    checked={include.includes(item.key)}
                                    onChange={(e) =>
                                        setInclude((list) =>
                                            e.target.checked ? [...list, item.key] : list.filter((k) => k !== item.key),
                                        )
                                    }
                                />
                                {titleOf(item)}
                            </label>
                        ))}
                    </fieldset>
                )}
            </ConfirmDialog>
            <ConfirmDialog
                open={confirm === 'delete'}
                onClose={() => setConfirm('')}
                onConfirm={() => router.delete(base, options)}
                title={t('releases.deleteTitle', { title: release.title })}
                confirm={t('releases.delete')}
                busy={busy}
            >
                {t('releases.deleteBody')}
            </ConfirmDialog>
            <ScheduleDialog
                open={scheduling}
                onClose={() => setScheduling(false)}
                url={`${base}/schedule`}
                revision={release.revision}
            />
        </Page>
    );
}

function ScheduleDialog({
    open,
    onClose,
    url,
    revision,
}: {
    open: boolean;
    onClose: () => void;
    url: string;
    revision: number;
}) {
    const titleId = useId();
    const [local, setLocal] = useState('');
    const [error, setError] = useState('');
    const [busy, setBusy] = useState(false);
    function submit(e: FormEvent) {
        e.preventDefault();
        router.put(
            url,
            { publish_at: publishAt(local), _revision: revision },
            {
                preserveScroll: true,
                onStart: () => setBusy(true),
                onFinish: () => setBusy(false),
                onSuccess: onClose,
                onError: (errs) => setError((errs as Record<string, string>).publish_at ?? ''),
            },
        );
    }
    return (
        <Dialog open={open} onClose={onClose} labelledBy={titleId}>
            <form onSubmit={submit} noValidate>
                <div className="space-y-4 p-5">
                    <h2 id={titleId} className="text-[15px] font-semibold">
                        {t('releases.scheduleTitle')}
                    </h2>
                    <p className="text-[13px] text-muted">{t('releases.scheduleIntro')}</p>
                    <div className="space-y-1.5">
                        <label htmlFor="release-publish-at" className="block text-[13px] font-medium">
                            {t('releases.publishAt')}
                        </label>
                        <input
                            id="release-publish-at"
                            type="datetime-local"
                            className={`${inputClass} max-w-60 tabular-nums`}
                            value={local}
                            min={toLocalInput(new Date().toISOString())}
                            required
                            aria-invalid={error ? true : undefined}
                            aria-describedby={error ? 'release-publish-at-error' : undefined}
                            onChange={(e) => setLocal(e.target.value)}
                        />
                        {error && (
                            <p id="release-publish-at-error" className="text-[13px] text-danger">
                                {error}
                            </p>
                        )}
                    </div>
                </div>
                <div className="flex justify-end gap-2 border-t border-line bg-raised px-5 py-3">
                    <Button tone="secondary" onClick={onClose}>
                        {t('common.cancel')}
                    </Button>
                    <Button type="submit" disabled={busy || local === ''}>
                        {t('releases.schedule')}
                    </Button>
                </div>
            </form>
        </Dialog>
    );
}

// publishAt is the chosen local time in RFC 3339, or "" when none.
function publishAt(local: string): string {
    const at = fromLocalInput(local);
    return typeof at === 'string' ? at : '';
}

Release.layout = (page: React.ReactNode) => <Studio>{page}</Studio>;

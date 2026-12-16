import { Head, Link, router, usePage } from '@inertiajs/react';
import { Package, Plus } from 'lucide-react';
import { useId, useState, type FormEvent } from 'react';

import { releaseStatusLabel, releaseTone } from '@/components/Releases';
import Studio from '@/components/Studio';
import { formatDate, timeAgo } from '@/lib/format';
import { formatNumber, t } from '@/lib/i18n';
import type { Permission, ReleaseSummary, SharedProps } from '@/types';

import { Badge, Button, cardClass, Dialog, EmptyState, Field, inputClass, Page } from '@/components/ui';

// Releases (ADR 0031, section 3): named sets of changes to documents,
// published together, now or at a time, previewed as a whole, and
// reverted. This page lists them and makes new ones; documents are added
// from their editor ("Add to release…").

interface Props {
    releases: ReleaseSummary[];
    can: { create: Permission };
}

export default function Releases({ releases, can }: Props) {
    const { pannier } = usePage<SharedProps>().props;
    const [creating, setCreating] = useState(false);
    return (
        <Page
            title={t('releases.title')}
            count={releases.length > 0 ? formatNumber(releases.length) : undefined}
            description={t('releases.intro')}
            actions={
                can.create.allowed && (
                    <Button onClick={() => setCreating(true)}>
                        <Plus className="size-4" aria-hidden />
                        {t('releases.new')}
                    </Button>
                )
            }
        >
            <Head title={t('app.pageTitle', { title: t('releases.title'), site: pannier.name })} />
            <section aria-label={t('releases.title')} className={cardClass}>
                {releases.length === 0 ? (
                    <EmptyState icon={Package} title={t('releases.none')}>
                        {t('releases.noneHint')}
                    </EmptyState>
                ) : (
                    <ul className="divide-y divide-line/60">
                        {releases.map((rel) => (
                            <li key={rel.id}>
                                <Link
                                    href={rel.url}
                                    className="flex flex-wrap items-center gap-x-3 gap-y-1 px-4 py-3 hover:bg-hover"
                                >
                                    <span className="min-w-0 flex-1 space-y-0.5">
                                        <span className="block font-medium">{rel.title}</span>
                                        <span className="block text-[12px] text-muted">
                                            {t('releases.summary', {
                                                count: rel.items,
                                                actor: rel.createdBy.name,
                                                ago: timeAgo(rel.updatedAt),
                                            })}
                                        </span>
                                        {rel.error && (
                                            <span className="block text-[12px] text-danger">{rel.error}</span>
                                        )}
                                    </span>
                                    <span className="flex items-center gap-2">
                                        {rel.status === 'scheduled' && rel.publishAt && (
                                            <span className="text-[12px] text-muted tabular-nums">
                                                {formatDate(rel.publishAt)}
                                            </span>
                                        )}
                                        <Badge tone={releaseTone(rel.status)}>{releaseStatusLabel(rel.status)}</Badge>
                                    </span>
                                </Link>
                            </li>
                        ))}
                    </ul>
                )}
            </section>
            <NewReleaseDialog open={creating} onClose={() => setCreating(false)} />
        </Page>
    );
}

function NewReleaseDialog({ open, onClose }: { open: boolean; onClose: () => void }) {
    const { pannier } = usePage<SharedProps>().props;
    const titleId = useId();
    const [title, setTitle] = useState('');
    const [description, setDescription] = useState('');
    const [errors, setErrors] = useState<Record<string, string>>({});
    const [busy, setBusy] = useState(false);
    function submit(e: FormEvent) {
        e.preventDefault();
        router.post(
            `${pannier.path}/releases`,
            { title, description },
            {
                onStart: () => setBusy(true),
                onFinish: () => setBusy(false),
                onError: (errs) => setErrors(errs as Record<string, string>),
            },
        );
    }
    return (
        <Dialog open={open} onClose={onClose} labelledBy={titleId}>
            <form onSubmit={submit} noValidate>
                <div className="space-y-4 p-5">
                    <h2 id={titleId} className="text-[15px] font-semibold">
                        {t('releases.new')}
                    </h2>
                    <Field id="release-title" label={t('releases.titleLabel')} error={errors.title} required>
                        <input
                            id="release-title"
                            className={inputClass}
                            value={title}
                            maxLength={120}
                            required
                            autoFocus
                            aria-invalid={errors.title ? true : undefined}
                            aria-describedby={errors.title ? 'release-title-error' : undefined}
                            onChange={(e) => setTitle(e.target.value)}
                        />
                    </Field>
                    <Field
                        id="release-description"
                        label={t('releases.descriptionLabel')}
                        help={t('releases.descriptionHelp')}
                        error={errors.description}
                    >
                        <textarea
                            id="release-description"
                            className={`${inputClass} h-auto min-h-20 py-2`}
                            value={description}
                            maxLength={2000}
                            aria-describedby="release-description-help"
                            onChange={(e) => setDescription(e.target.value)}
                        />
                    </Field>
                </div>
                <div className="flex justify-end gap-2 border-t border-line bg-raised px-5 py-3">
                    <Button tone="secondary" onClick={onClose}>
                        {t('common.cancel')}
                    </Button>
                    <Button type="submit" disabled={busy}>
                        {t('releases.create')}
                    </Button>
                </div>
            </form>
        </Dialog>
    );
}

Releases.layout = (page: React.ReactNode) => <Studio>{page}</Studio>;

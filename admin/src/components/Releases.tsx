import { Link, router, usePage } from '@inertiajs/react';
import { PackagePlus } from 'lucide-react';
import { useId, useState } from 'react';

import { t } from '@/lib/i18n';
import type { DocumentReleases, ReleaseStatus, SharedProps } from '@/types';

import { Badge, Button, Dialog, type BadgeTone } from './ui';

// Releases (ADR 0031, section 3) in the editor: the releases that hold the
// document, with what each does to it, and "Add to release…", which pins
// the document's latest save in an open release.

export function releaseTone(status: ReleaseStatus): BadgeTone {
    switch (status) {
        case 'published':
            return 'success';
        case 'scheduled':
            return 'warning';
        case 'reverted':
            return 'danger';
    }
    return 'neutral';
}

export function releaseStatusLabel(status: ReleaseStatus): string {
    switch (status) {
        case 'scheduled':
            return t('releases.status.scheduled');
        case 'published':
            return t('releases.status.published');
        case 'reverted':
            return t('releases.status.reverted');
    }
    return t('releases.status.open');
}

interface ReleasesPanelProps {
    releases: DocumentReleases;
    collection: string;
    id: string;
    // The record's version the editor last saw, so a save made since is
    // not added unseen.
    version: number;
    // Unsaved changes: a release pins the latest save, so they wait.
    dirty: boolean;
}

export function ReleasesPanel({ releases, collection, id, version, dirty }: ReleasesPanelProps) {
    const [adding, setAdding] = useState(false);
    const canAdd = releases.can.add.allowed;
    return (
        <div className="space-y-3">
            {releases.in.length === 0 ? (
                <p className="text-[13px] text-muted">{t('releases.railNone')}</p>
            ) : (
                <ul className="space-y-2">
                    {releases.in.map((rel) => (
                        <li key={rel.id} className="space-y-1">
                            <div className="flex items-center justify-between gap-2">
                                <Link
                                    href={rel.url}
                                    className="min-w-0 truncate text-[13px] font-medium hover:underline"
                                >
                                    {rel.title}
                                </Link>
                                <Badge tone={releaseTone(rel.status)}>{releaseStatusLabel(rel.status)}</Badge>
                            </div>
                            <p className="text-[12px] text-muted">
                                {rel.action === 'unpublish'
                                    ? t('releases.railUnpublishes')
                                    : t('releases.railPublishes', { version: rel.version ?? 0 })}
                                {rel.conflict && <> · {t('releases.conflictShort')}</>}
                                {!rel.conflict && rel.changedSinceAdded && <> · {t('releases.changedShort')}</>}
                            </p>
                        </li>
                    ))}
                </ul>
            )}
            {canAdd && releases.open.length > 0 && (
                <Button
                    tone="secondary"
                    size="sm"
                    onClick={() => setAdding(true)}
                    disabled={dirty}
                    title={dirty ? t('releases.saveFirst') : undefined}
                >
                    <PackagePlus className="size-3.5" aria-hidden />
                    {t('releases.add')}
                </Button>
            )}
            {canAdd && releases.open.length === 0 && (
                <p className="text-[12px] text-subtle">{t('releases.railNoOpen')}</p>
            )}
            {!canAdd && releases.can.add.reason && <p className="text-[12px] text-subtle">{releases.can.add.reason}</p>}
            <AddToReleaseDialog
                open={adding}
                onClose={() => setAdding(false)}
                releases={releases.open}
                collection={collection}
                id={id}
                version={version}
            />
        </div>
    );
}

function AddToReleaseDialog({
    open,
    onClose,
    releases,
    collection,
    id,
    version,
}: {
    open: boolean;
    onClose: () => void;
    releases: DocumentReleases['open'];
    collection: string;
    id: string;
    version: number;
}) {
    const { pannier } = usePage<SharedProps>().props;
    const titleId = useId();
    const [release, setRelease] = useState(releases[0]?.id ?? '');
    const [action, setAction] = useState<'publish' | 'unpublish'>('publish');
    const [busy, setBusy] = useState(false);
    // The rail is inside the editor's form, so this dialog has no form of
    // its own: Add posts directly.
    function submit() {
        if (!release) {
            return;
        }
        router.post(
            `${pannier.path}/releases/${release}/items`,
            { collection, id, action, _version: version },
            {
                preserveScroll: true,
                onStart: () => setBusy(true),
                onFinish: () => setBusy(false),
                onSuccess: onClose,
            },
        );
    }
    return (
        <Dialog open={open} onClose={onClose} labelledBy={titleId}>
            <div>
                <div className="space-y-4 p-5">
                    <h2 id={titleId} className="text-[15px] font-semibold">
                        {t('releases.addTitle')}
                    </h2>
                    <p className="text-[13px] text-muted">{t('releases.addIntro')}</p>
                    <fieldset className="space-y-2">
                        <legend className="mb-1 text-[13px] font-medium">{t('releases.addWhich')}</legend>
                        {releases.map((rel) => (
                            <label key={rel.id} className="flex items-center gap-2 text-[13px]">
                                <input
                                    type="radio"
                                    name="release"
                                    value={rel.id}
                                    checked={release === rel.id}
                                    onChange={() => setRelease(rel.id)}
                                />
                                {rel.title}
                            </label>
                        ))}
                    </fieldset>
                    <fieldset className="space-y-2">
                        <legend className="mb-1 text-[13px] font-medium">{t('releases.addAction')}</legend>
                        <label className="flex items-center gap-2 text-[13px]">
                            <input
                                type="radio"
                                name="action"
                                value="publish"
                                checked={action === 'publish'}
                                onChange={() => setAction('publish')}
                            />
                            {t('releases.actionPublish')}
                        </label>
                        <label className="flex items-center gap-2 text-[13px]">
                            <input
                                type="radio"
                                name="action"
                                value="unpublish"
                                checked={action === 'unpublish'}
                                onChange={() => setAction('unpublish')}
                            />
                            {t('releases.actionUnpublish')}
                        </label>
                    </fieldset>
                </div>
                <div className="flex justify-end gap-2 border-t border-line bg-raised px-5 py-3">
                    <Button tone="secondary" onClick={onClose}>
                        {t('common.cancel')}
                    </Button>
                    <Button onClick={submit} disabled={busy || !release}>
                        {t('releases.addConfirm')}
                    </Button>
                </div>
            </div>
        </Dialog>
    );
}

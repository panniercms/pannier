import { Head, Link, router, usePage } from '@inertiajs/react';
import { Plus, Webhook as WebhookIcon, X } from 'lucide-react';
import { useState } from 'react';

import Studio from '@/components/Studio';
import { payloadOf, valuesOf, WebhookForm, type WebhookValues } from '@/components/WebhookForm';
import { formatDate } from '@/lib/format';
import { formatNumber, t } from '@/lib/i18n';
import { reasonText, statusLabel, statusTone } from '@/lib/webhooks';
import type { Permission, SharedProps, WebhookChoices, WebhookRow } from '@/types';

import { Badge, Button, cardClass, CardHeader, Dialog, EmptyState, IconButton, Page } from '@/components/ui';

// Webhooks is Settings → Webhooks (ADR 0045, phase 2): every webhook with
// its state, last delivery and failures, and New webhook. Each opens on its
// own page, with its settings, secret and delivery log.

interface Props extends WebhookChoices {
    webhooks: WebhookRow[];
    can: { update: Permission };
}

export default function Webhooks(props: Props) {
    const { webhooks, can } = props;
    const { pannier, errors } = usePage<SharedProps>().props;
    const [creating, setCreating] = useState(false);
    const [busy, setBusy] = useState(false);
    const editing = can.update.allowed;

    function create(v: WebhookValues) {
        router.post(`${pannier.path}/webhooks`, payloadOf(v) as Record<string, string>, {
            preserveScroll: true,
            onStart: () => setBusy(true),
            onFinish: () => setBusy(false),
        });
    }

    return (
        <Page
            title={t('webhooks.title')}
            description={t('webhooks.intro')}
            actions={
                editing && (
                    <Button onClick={() => setCreating(true)}>
                        <Plus className="size-4" aria-hidden />
                        {t('webhooks.new')}
                    </Button>
                )
            }
        >
            <Head title={t('app.pageTitle', { title: t('webhooks.title'), site: pannier.name })} />
            <div className="space-y-4">
                {!props.queued && webhooks.length > 0 && (
                    <p role="note" className="rounded-xl bg-raised px-4 py-3 text-[13px] text-muted">
                        {t('webhooks.syncNote')}
                    </p>
                )}
                {webhooks.length === 0 ? (
                    <section className={cardClass}>
                        <EmptyState icon={WebhookIcon} title={t('webhooks.none')}>
                            {t('webhooks.noneHint')}
                        </EmptyState>
                    </section>
                ) : (
                    <section aria-labelledby="webhooks-list" className={cardClass}>
                        <CardHeader>
                            <h2 id="webhooks-list" className="text-[13px] font-medium">
                                {t('webhooks.list')}
                            </h2>
                        </CardHeader>
                        <ul className="divide-y divide-line/60">
                            {webhooks.map((w) => (
                                <li key={w.id} className="flex flex-wrap items-start gap-x-4 gap-y-1 px-4 py-3">
                                    <div className="min-w-0 flex-1 space-y-0.5">
                                        <p className="flex flex-wrap items-center gap-2">
                                            <Link
                                                href={`${pannier.path}/webhooks/${w.id}`}
                                                className="font-medium text-accent-text underline-offset-2 hover:underline"
                                            >
                                                {w.name}
                                            </Link>
                                            <Badge tone={statusTone(w.status)}>{statusLabel(w.status)}</Badge>
                                            {w.declared && <Badge>{t('webhooks.declared')}</Badge>}
                                        </p>
                                        <p className="truncate font-mono text-[12px] text-muted" title={w.urlMasked}>
                                            {w.urlMasked}
                                        </p>
                                        {w.status !== 'enabled' && reasonText(w) && (
                                            <p className="text-[12px] text-muted">{reasonText(w)}</p>
                                        )}
                                    </div>
                                    <dl className="grid grid-cols-[auto_auto] gap-x-3 gap-y-0.5 text-[12px] text-muted">
                                        <dt>{t('webhooks.lastDelivery')}</dt>
                                        <dd className="text-fg">
                                            {w.lastSuccessAt ? formatDate(w.lastSuccessAt) : t('webhooks.never')}
                                        </dd>
                                        <dt>{t('webhooks.waiting')}</dt>
                                        <dd className="text-fg">{formatNumber(w.pending)}</dd>
                                        <dt>{t('webhooks.failedDay')}</dt>
                                        <dd className={w.failed > 0 ? 'text-danger' : 'text-fg'}>
                                            {formatNumber(w.failed)}
                                        </dd>
                                    </dl>
                                </li>
                            ))}
                        </ul>
                    </section>
                )}
            </div>
            <Dialog
                open={creating}
                onClose={() => setCreating(false)}
                labelledBy="new-webhook-title"
                className="max-w-2xl"
            >
                <div className="flex items-center justify-between gap-2 border-b border-line px-5 py-3">
                    <h2 id="new-webhook-title" className="text-[15px] font-semibold">
                        {t('webhooks.newTitle')}
                    </h2>
                    <IconButton icon={X} label={t('common.close')} onClick={() => setCreating(false)} />
                </div>
                <div className="max-h-[75vh] overflow-y-auto px-5 py-4">
                    <WebhookForm
                        initial={valuesOf(null)}
                        choices={props}
                        errors={errors}
                        busy={busy}
                        submitLabel={t('webhooks.create')}
                        onSubmit={create}
                        onCancel={() => setCreating(false)}
                    />
                </div>
            </Dialog>
        </Page>
    );
}

Webhooks.layout = (page: React.ReactNode) => <Studio>{page}</Studio>;

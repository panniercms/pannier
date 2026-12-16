import { Head, Link, router, usePage } from '@inertiajs/react';
import { Inbox, RotateCw, Trash2, X } from 'lucide-react';
import { useId, useState, type FormEvent } from 'react';

import { MailTabs } from '@/components/MailTabs';
import Studio from '@/components/Studio';
import { formatDate } from '@/lib/format';
import { formatNumber, t } from '@/lib/i18n';
import type { SharedProps } from '@/types';

import {
    Badge,
    Button,
    buttonClass,
    cardClass,
    ConfirmDialog,
    Dialog,
    EmptyState,
    IconButton,
    inputClass,
    Page,
} from '@/components/ui';

type Status = 'sent' | 'logged' | 'retrying' | 'failed' | 'not_sent';

interface Row {
    id: string;
    mailable: string;
    connection: string;
    from: string;
    recipients: { type: string; email: string }[];
    subject: string;
    status: Status;
    attempts: number;
    error: string | null;
    providerId: string | null;
    createdAt: string;
    sentAt: string | null;
    updatedAt: string;
    resendable: boolean;
}

interface Filters {
    status: string;
    since: string;
    until: string;
    recipient: string;
    mailable: string;
}

interface Props {
    rows: Row[];
    total: number;
    page: number;
    perPage: number;
    filters: Filters;
    statuses: Status[];
    mailables: string[];
    can: { update: boolean; delete: boolean };
    // How many alerts are open, for the Alerts tab.
    openAlerts: number;
}

const tones: Record<Status, 'success' | 'neutral' | 'danger' | 'warning'> = {
    sent: 'success',
    // Written to the server's log: nobody received it, nothing failed.
    logged: 'neutral',
    retrying: 'warning',
    failed: 'danger',
    not_sent: 'danger',
};

function statusLabel(s: Status): string {
    switch (s) {
        case 'sent':
            return t('mailLog.status.sent');
        case 'logged':
            return t('mailLog.status.logged');
        case 'retrying':
            return t('mailLog.status.retrying');
        case 'failed':
            return t('mailLog.status.failed');
    }
    return t('mailLog.status.notSent');
}

// MailLog is the Mail tool's Log tab (ADR 0035, section 5): every email
// the pannier mailer handled, with its status through retries, filters kept
// in the URL, Send again for Pannier's own emails and Delete. No body is
// kept, so none is shown.
export default function MailLog({ rows, total, page, perPage, filters, statuses, mailables, can, openAlerts }: Props) {
    const { pannier } = usePage<SharedProps>().props;
    const base = `${pannier.path}/mail/log`;
    const ids = useId();
    const [opened, setOpened] = useState<Row | null>(null);
    const [confirm, setConfirm] = useState<string[] | null>(null);
    const [sending, setSending] = useState<string | null>(null);

    const query = (change: Partial<Filters> & { page?: number }) => {
        const next = { ...filters, ...change };
        const q = new URLSearchParams();
        for (const key of ['status', 'since', 'until', 'recipient', 'mailable'] as const) {
            if (next[key]) {
                q.set(key, next[key]);
            }
        }
        const p = change.page ?? 1;
        if (p > 1) {
            q.set('page', String(p));
        }
        const s = q.toString();
        return s ? `${base}?${s}` : base;
    };

    function apply(e: FormEvent<HTMLFormElement>) {
        e.preventDefault();
        const data = new FormData(e.currentTarget);
        const value = (k: string) => {
            const v = data.get(k);
            return typeof v === 'string' ? v : '';
        };
        router.get(
            query({
                status: value('status'),
                since: value('since'),
                until: value('until'),
                recipient: value('recipient'),
                mailable: value('mailable'),
            }),
            {},
            { preserveState: true },
        );
    }

    function resend(id: string) {
        setSending(id);
        router.post(`${base}/${id}/resend`, undefined, {
            preserveScroll: true,
            onFinish: () => setSending(null),
            onSuccess: () => setOpened(null),
        });
    }

    function destroy(which: string[]) {
        router.delete(base, {
            data: { ids: which },
            preserveScroll: true,
            onFinish: () => {
                setConfirm(null);
                setOpened(null);
            },
        });
    }

    const pages = Math.max(1, Math.ceil(total / perPage));
    const to = (r: Row) => r.recipients.map((x) => x.email).join(', ');

    return (
        <Page width="wide" title={t('mail.title')} description={t('mailLog.intro')}>
            <Head title={t('app.pageTitle', { title: t('mailLog.pageTitle'), site: pannier.name })} />
            <div className="space-y-4">
                <MailTabs current="log" alerts={openAlerts} />
                <form
                    onSubmit={apply}
                    aria-label={t('mailLog.filters')}
                    className={`${cardClass} grid grid-cols-1 gap-3 p-3 sm:grid-cols-2 lg:grid-cols-5`}
                >
                    <label className="block text-[12px] font-medium text-muted">
                        {t('mailLog.filterStatus')}
                        <select name="status" defaultValue={filters.status} className={`${inputClass} mt-1`}>
                            <option value="">{t('mailLog.anyStatus')}</option>
                            {statuses.map((s) => (
                                <option key={s} value={s}>
                                    {statusLabel(s)}
                                </option>
                            ))}
                        </select>
                    </label>
                    <label className="block text-[12px] font-medium text-muted">
                        {t('mailLog.filterSince')}
                        <input type="date" name="since" defaultValue={filters.since} className={`${inputClass} mt-1`} />
                    </label>
                    <label className="block text-[12px] font-medium text-muted">
                        {t('mailLog.filterUntil')}
                        <input type="date" name="until" defaultValue={filters.until} className={`${inputClass} mt-1`} />
                    </label>
                    <label className="block text-[12px] font-medium text-muted">
                        {t('mailLog.filterRecipient')}
                        <input
                            type="email"
                            name="recipient"
                            autoComplete="off"
                            defaultValue={filters.recipient}
                            className={`${inputClass} mt-1`}
                        />
                    </label>
                    <label className="block text-[12px] font-medium text-muted">
                        {t('mailLog.filterMailable')}
                        <select name="mailable" defaultValue={filters.mailable} className={`${inputClass} mt-1`}>
                            <option value="">{t('mailLog.anyMailable')}</option>
                            {mailables.map((m) => (
                                <option key={m} value={m}>
                                    {m}
                                </option>
                            ))}
                        </select>
                    </label>
                    <div className="flex items-end gap-2 sm:col-span-2 lg:col-span-5">
                        <Button type="submit">{t('mailLog.apply')}</Button>
                        <Link href={base} className={buttonClass('ghost')}>
                            {t('mailLog.clear')}
                        </Link>
                    </div>
                </form>

                <section aria-labelledby={`${ids}-log`} className={`${cardClass} flex flex-col`}>
                    <h2 id={`${ids}-log`} className="sr-only">
                        {t('mailLog.tableTitle')}
                    </h2>
                    {rows.length === 0 ? (
                        <EmptyState icon={Inbox} title={t('mailLog.empty')}>
                            {t('mailLog.emptyHint')}
                        </EmptyState>
                    ) : (
                        <div className="overflow-x-auto">
                            <table className="w-full text-[13px]">
                                <thead>
                                    <tr className="border-b border-line text-start text-[12px] text-muted">
                                        <th scope="col" className="px-3 py-2 font-medium whitespace-nowrap">
                                            {t('mailLog.colWhen')}
                                        </th>
                                        <th scope="col" className="px-3 py-2 font-medium">
                                            {t('mailLog.colStatus')}
                                        </th>
                                        <th scope="col" className="px-3 py-2 font-medium">
                                            {t('mailLog.colTo')}
                                        </th>
                                        <th scope="col" className="px-3 py-2 font-medium">
                                            {t('mailLog.colSubject')}
                                        </th>
                                        <th scope="col" className="px-3 py-2 font-medium">
                                            {t('mailLog.colMailable')}
                                        </th>
                                    </tr>
                                </thead>
                                <tbody className="divide-y divide-line">
                                    {rows.map((r) => (
                                        <tr key={r.id} className="hover:bg-hover/50">
                                            <th
                                                scope="row"
                                                className="px-3 py-2 text-start font-normal whitespace-nowrap"
                                            >
                                                <button
                                                    type="button"
                                                    onClick={() => setOpened(r)}
                                                    className="rounded text-accent-text underline-offset-2 hover:underline"
                                                >
                                                    {formatDate(r.createdAt)}
                                                </button>
                                            </th>
                                            <td className="px-3 py-2">
                                                <Badge tone={tones[r.status]}>{statusLabel(r.status)}</Badge>
                                            </td>
                                            <td className="max-w-[14rem] truncate px-3 py-2" title={to(r)}>
                                                {to(r)}
                                            </td>
                                            <td className="max-w-[18rem] truncate px-3 py-2" title={r.subject}>
                                                {r.subject}
                                            </td>
                                            <td className="px-3 py-2 font-mono text-[12px] text-muted">{r.mailable}</td>
                                        </tr>
                                    ))}
                                </tbody>
                            </table>
                        </div>
                    )}
                    {pages > 1 && (
                        <nav
                            aria-label={t('mailLog.pages')}
                            className="flex items-center justify-between gap-2 border-t border-line p-2 text-[13px]"
                        >
                            {page > 1 ? (
                                <Link
                                    href={query({ page: page - 1 })}
                                    className="rounded-md px-2 py-1 text-accent-text hover:bg-hover"
                                >
                                    {t('mailLog.newer')}
                                </Link>
                            ) : (
                                <span />
                            )}
                            <span className="text-muted">{t('mailLog.pageOf', { page, pages })}</span>
                            {page < pages ? (
                                <Link
                                    href={query({ page: page + 1 })}
                                    className="rounded-md px-2 py-1 text-accent-text hover:bg-hover"
                                >
                                    {t('mailLog.older')}
                                </Link>
                            ) : (
                                <span />
                            )}
                        </nav>
                    )}
                </section>
                <p className="text-[12px] text-muted">
                    {t('mailLog.count', { count: total, n: formatNumber(total) })} {t('mailLog.noBodies')}
                </p>
            </div>

            <Dialog
                open={opened !== null}
                onClose={() => setOpened(null)}
                title={t('mailLog.paneTitle')}
                className="max-w-xl"
            >
                {opened && (
                    <>
                        <div className="flex items-center justify-between gap-2 border-b border-line px-5 py-3">
                            <h2 className="text-[15px] font-semibold">{t('mailLog.paneTitle')}</h2>
                            <IconButton icon={X} label={t('common.close')} onClick={() => setOpened(null)} />
                        </div>
                        <div className="max-h-[70vh] space-y-4 overflow-y-auto px-5 py-4">
                            <div className="flex flex-wrap items-center gap-2">
                                <Badge tone={tones[opened.status]}>{statusLabel(opened.status)}</Badge>
                                <span className="flex-1" />
                                {can.update && opened.resendable && opened.status !== 'sent' && (
                                    <Button
                                        tone="secondary"
                                        size="sm"
                                        disabled={sending === opened.id}
                                        onClick={() => resend(opened.id)}
                                    >
                                        <RotateCw className="size-3.5" aria-hidden />
                                        {t('mailLog.sendAgain')}
                                    </Button>
                                )}
                                {can.delete && (
                                    <Button tone="danger" size="sm" onClick={() => setConfirm([opened.id])}>
                                        <Trash2 className="size-3.5" aria-hidden />
                                        {t('mailLog.delete')}
                                    </Button>
                                )}
                            </div>
                            {opened.error && (
                                <p className="rounded-lg bg-danger-soft px-3 py-2 text-[13px] break-words">
                                    {opened.error}
                                </p>
                            )}
                            <dl className="grid grid-cols-1 gap-x-4 gap-y-1.5 text-[13px] sm:grid-cols-[auto_1fr]">
                                <dt className="text-muted">{t('mailLog.subject')}</dt>
                                <dd className="break-words">{opened.subject}</dd>
                                <dt className="text-muted">{t('mailLog.to')}</dt>
                                <dd className="break-all">
                                    {opened.recipients.map((x) => (
                                        <span key={x.type + x.email} className="block">
                                            {x.type === 'to' ? x.email : `${x.type.toUpperCase()}: ${x.email}`}
                                        </span>
                                    ))}
                                </dd>
                                <dt className="text-muted">{t('mailLog.from')}</dt>
                                <dd className="break-all">{opened.from}</dd>
                                <dt className="text-muted">{t('mailLog.mailable')}</dt>
                                <dd className="font-mono text-[12px]">{opened.mailable}</dd>
                                <dt className="text-muted">{t('mailLog.connection')}</dt>
                                <dd className="font-mono text-[12px]">{opened.connection}</dd>
                                <dt className="text-muted">{t('mailLog.attempts')}</dt>
                                <dd>{formatNumber(opened.attempts)}</dd>
                                <dt className="text-muted">{t('mailLog.created')}</dt>
                                <dd>{formatDate(opened.createdAt)}</dd>
                                {opened.sentAt && (
                                    <>
                                        <dt className="text-muted">{t('mailLog.sent')}</dt>
                                        <dd>{formatDate(opened.sentAt)}</dd>
                                    </>
                                )}
                                {opened.providerId && (
                                    <>
                                        <dt className="text-muted">{t('mailLog.providerId')}</dt>
                                        <dd className="font-mono text-[12px] break-all">{opened.providerId}</dd>
                                    </>
                                )}
                            </dl>
                            {opened.status === 'logged' && (
                                <p className="text-[12px] text-muted">{t('mailLog.loggedNote')}</p>
                            )}
                            {!opened.resendable && opened.status !== 'sent' && (
                                <p className="text-[12px] text-muted">{t('mailLog.notResendable')}</p>
                            )}
                        </div>
                    </>
                )}
            </Dialog>

            <ConfirmDialog
                open={confirm !== null}
                onClose={() => setConfirm(null)}
                onConfirm={() => confirm && destroy(confirm)}
                title={t('mailLog.deleteTitle')}
                confirm={t('mailLog.delete')}
            >
                {t('mailLog.deleteBody')}
            </ConfirmDialog>
        </Page>
    );
}

MailLog.layout = (page: React.ReactNode) => <Studio>{page}</Studio>;

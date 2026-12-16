import { Head, Link, router, usePage } from '@inertiajs/react';
import { Check, Copy, Inbox, KeyRound, Pause, Play, RotateCw, Send, Trash2, X } from 'lucide-react';
import { useId, useState, type FormEvent } from 'react';

import { useToast } from '@/components/Toasts';
import Studio from '@/components/Studio';
import { payloadOf, valuesOf, WebhookForm, type WebhookValues } from '@/components/WebhookForm';
import { formatDate } from '@/lib/format';
import { formatNumber, t } from '@/lib/i18n';
import {
    failureText,
    messageStatusLabel,
    messageStatusTone,
    postJSON,
    reasonText,
    statusLabel,
    statusTone,
} from '@/lib/webhooks';
import type { Permission, SharedProps, WebhookChoices, WebhookResult, WebhookRow } from '@/types';

import {
    Badge,
    Button,
    buttonClass,
    cardClass,
    ConfirmDialog,
    Dialog,
    EmptyState,
    Field,
    IconButton,
    inputClass,
    Page,
} from '@/components/ui';

// Webhook is one webhook (ADR 0045, phase 2): its Settings tab (the form,
// the secret, rotation) and its Deliveries tab (the log with filters,
// attempts and Redeliver), with Send test, Pause and Resume, and Delete
// above both. A new or rotated secret arrives once, in `secret`.

interface Attempt {
    id: string;
    number: number;
    started_at: string;
    duration_ms: number;
    status_code: number | null;
    error: string;
    detail: string;
    response: string | null;
}

interface LogRow {
    id: string;
    type: string;
    subject: string;
    subjectId: string;
    status: string;
    attempts: number;
    lastError: string;
    lastStatus: number | null;
    createdAt: string;
    deliveredAt: string | null;
    nextAttemptAt: string | null;
    test: boolean;
    redeliverable: boolean;
}

interface Opened {
    id: string;
    type: string;
    status: string;
    body: string;
    withheld: boolean;
    attempts: Attempt[];
    redeliverable: boolean;
    createdAt: string;
}

interface Log {
    rows: LogRow[];
    total: number;
    page: number;
    perPage: number;
    filters: { status: string; type: string; since: string; until: string };
    statuses: string[];
    types: string[];
    opened: Opened | null;
}

interface Props extends WebhookChoices {
    webhook: WebhookRow;
    secret: string;
    tab: 'settings' | 'deliveries';
    log?: Log;
    can: { update: Permission };
}

export default function Webhook(props: Props) {
    const { webhook: w, secret, tab, can } = props;
    const { pannier, errors } = usePage<SharedProps>().props;
    const base = `${pannier.path}/webhooks/${w.id}`;
    const editing = can.update.allowed;
    // A webhook declared in code is changed there; its log, Send test,
    // Redeliver, Pause and Resume stay.
    const settable = editing && !w.declared;
    const toast = useToast();
    const [busy, setBusy] = useState(false);
    const [deleting, setDeleting] = useState(false);
    const [resuming, setResuming] = useState(false);
    const [testing, setTesting] = useState(false);
    const [result, setResult] = useState<WebhookResult | null>(null);
    const [problem, setProblem] = useState('');

    const options = { preserveScroll: true, onStart: () => setBusy(true), onFinish: () => setBusy(false) };

    function save(v: WebhookValues) {
        router.put(base, payloadOf(v) as Record<string, string>, options);
    }

    async function sendTest() {
        setTesting(true);
        setResult(null);
        setProblem('');
        try {
            setResult(await postJSON(`${base}/test`));
        } catch (e) {
            setProblem(e instanceof Error ? e.message : t('webhooks.requestFailed'));
        } finally {
            setTesting(false);
        }
    }

    function resume(discard: boolean) {
        router.post(
            `${base}/resume`,
            { discard },
            { ...options, onFinish: () => (setBusy(false), setResuming(false)) },
        );
    }

    return (
        <Page
            width="wide"
            title={w.name}
            description={
                <span className="font-mono text-[12px] break-all" translate="no">
                    {w.urlMasked}
                </span>
            }
            actions={
                editing && (
                    <div className="flex flex-wrap gap-2">
                        <Button tone="secondary" onClick={() => void sendTest()} disabled={testing}>
                            <Send className="size-4" aria-hidden />
                            {t('webhooks.sendTest')}
                        </Button>
                        {w.status === 'enabled' ? (
                            <Button
                                tone="secondary"
                                disabled={busy}
                                onClick={() => router.post(`${base}/pause`, {}, options)}
                            >
                                <Pause className="size-4" aria-hidden />
                                {t('webhooks.pause')}
                            </Button>
                        ) : (
                            <Button
                                tone="secondary"
                                disabled={busy}
                                onClick={() => (w.pending > 0 ? setResuming(true) : resume(false))}
                            >
                                <Play className="size-4" aria-hidden />
                                {t('webhooks.resume')}
                            </Button>
                        )}
                        {settable && (
                            <IconButton
                                icon={Trash2}
                                label={t('webhooks.deleteNamed', { name: w.name })}
                                onClick={() => setDeleting(true)}
                            />
                        )}
                    </div>
                )
            }
        >
            <Head title={t('app.pageTitle', { title: w.name, site: pannier.name })} />
            <div className="space-y-4">
                <div className="flex flex-wrap items-center gap-3">
                    <Link href={`${pannier.path}/webhooks`} className="text-[13px] text-accent-text hover:underline">
                        {t('webhooks.back')}
                    </Link>
                    <Badge tone={statusTone(w.status)}>{statusLabel(w.status)}</Badge>
                    {w.declared && <Badge>{t('webhooks.declared')}</Badge>}
                    <nav aria-label={t('webhooks.tabs')} className="flex gap-1">
                        {(['settings', 'deliveries'] as const).map((name) => (
                            <Link
                                key={name}
                                href={name === 'settings' ? base : `${base}/deliveries`}
                                aria-current={name === tab ? 'page' : undefined}
                                className={`flex h-7 items-center rounded-md px-2.5 text-[12px] font-medium transition-colors ${
                                    name === tab ? 'bg-accent-soft text-fg' : 'text-muted hover:bg-hover hover:text-fg'
                                }`}
                            >
                                {name === 'settings' ? t('webhooks.tabSettings') : t('webhooks.tabDeliveries')}
                            </Link>
                        ))}
                    </nav>
                </div>
                {w.status !== 'enabled' && (
                    <p
                        role="status"
                        className={`rounded-xl px-4 py-3 text-[13px] ${w.status === 'disabled' ? 'bg-danger-soft' : 'bg-warning-soft'}`}
                    >
                        {reasonText(w) || statusLabel(w.status)}{' '}
                        {w.pending > 0 && t('webhooks.waitingCount', { count: w.pending, n: formatNumber(w.pending) })}
                    </p>
                )}
                {w.declared && (
                    <p className="rounded-xl bg-raised px-4 py-3 text-[13px] ring-1 ring-line">
                        {t('webhooks.declaredHelp')}
                    </p>
                )}
                {secret && <SecretOnce secret={secret} />}
                {tab === 'settings' ? (
                    <>
                        <SecretCard webhook={w} overlaps={props.overlaps} editing={settable} base={base} />
                        <section aria-labelledby="webhook-settings" className={`${cardClass} p-4 sm:p-5`}>
                            <h2 id="webhook-settings" className="mb-4 text-[14px] font-semibold">
                                {t('webhooks.settingsTitle')}
                            </h2>
                            {settable ? (
                                <WebhookForm
                                    initial={valuesOf(w)}
                                    choices={props}
                                    errors={errors}
                                    busy={busy}
                                    submitLabel={t('webhooks.save')}
                                    onSubmit={save}
                                />
                            ) : (
                                <ReadOnly webhook={w} />
                            )}
                        </section>
                    </>
                ) : (
                    props.log && (
                        <Deliveries
                            log={props.log}
                            base={base}
                            messages={`${pannier.path}/webhooks/messages`}
                            editing={editing}
                            onResult={(r) =>
                                r.delivered
                                    ? toast(t('server.webhooks.redelivered'))
                                    : r.queued
                                      ? toast(t('server.webhooks.redeliverQueued'))
                                      : toast(t('server.webhooks.redeliverFailed', { reason: r.reason }), 'error')
                            }
                        />
                    )
                )}
            </div>

            <Dialog
                open={testing || result !== null || problem !== ''}
                onClose={() => {
                    setResult(null);
                    setProblem('');
                }}
                labelledBy="webhook-test-title"
                className="max-w-lg"
            >
                <div className="flex items-center justify-between gap-2 border-b border-line px-5 py-3">
                    <h2 id="webhook-test-title" className="text-[15px] font-semibold">
                        {t('webhooks.testTitle')}
                    </h2>
                    <IconButton
                        icon={X}
                        label={t('common.close')}
                        onClick={() => {
                            setResult(null);
                            setProblem('');
                        }}
                    />
                </div>
                <div className="space-y-3 px-5 py-4 text-[13px]" aria-live="polite">
                    {testing && <p className="text-muted">{t('webhooks.testSending')}</p>}
                    {problem && <p className="rounded-lg bg-danger-soft px-3 py-2">{problem}</p>}
                    {result && <ResultView result={result} />}
                </div>
            </Dialog>

            <Dialog open={resuming} onClose={() => setResuming(false)} labelledBy="webhook-resume-title">
                <div className="space-y-2 p-5">
                    <h2 id="webhook-resume-title" className="text-[15px] font-semibold">
                        {t('webhooks.resumeTitle')}
                    </h2>
                    <p className="text-[13px] text-muted">
                        {t('webhooks.resumeBody', { count: w.pending, n: formatNumber(w.pending) })}
                    </p>
                </div>
                <div className="flex flex-wrap justify-end gap-2 border-t border-line bg-raised px-5 py-3">
                    <Button tone="secondary" onClick={() => setResuming(false)}>
                        {t('common.cancel')}
                    </Button>
                    <Button tone="danger" disabled={busy} onClick={() => resume(true)}>
                        {t('webhooks.resumeDiscard')}
                    </Button>
                    <Button disabled={busy} onClick={() => resume(false)} autoFocus>
                        {t('webhooks.resumeSend', { count: w.pending, n: formatNumber(w.pending) })}
                    </Button>
                </div>
            </Dialog>

            <ConfirmDialog
                open={deleting}
                onClose={() => setDeleting(false)}
                onConfirm={() => router.delete(base, options)}
                busy={busy}
                title={t('webhooks.deleteTitle', { name: w.name })}
                confirm={t('webhooks.delete')}
            >
                {t('webhooks.deleteBody')}
            </ConfirmDialog>
        </Page>
    );
}

Webhook.layout = (page: React.ReactNode) => <Studio>{page}</Studio>;

// SecretOnce shows a new secret, once, to copy.
function SecretOnce({ secret }: { secret: string }) {
    const toast = useToast();
    const [copied, setCopied] = useState(false);
    return (
        <section
            aria-labelledby="webhook-secret-once"
            className="space-y-2 rounded-xl bg-success-soft p-4 ring-1 ring-line"
        >
            <h2 id="webhook-secret-once" className="text-[13px] font-semibold">
                {t('webhooks.secretOnceTitle')}
            </h2>
            <p className="text-[13px]">{t('webhooks.secretOnce')}</p>
            <div className="flex gap-2">
                <code
                    data-testid="webhook-secret"
                    tabIndex={0}
                    className="min-w-0 flex-1 overflow-x-auto rounded-md bg-surface px-2.5 py-1.5 font-mono text-[12px] whitespace-nowrap ring-1 ring-line"
                >
                    {secret}
                </code>
                <Button
                    tone="secondary"
                    onClick={() =>
                        void navigator.clipboard.writeText(secret).then(() => {
                            setCopied(true);
                            toast(t('webhooks.secretCopied'));
                        })
                    }
                >
                    {copied ? <Check className="size-4" aria-hidden /> : <Copy className="size-4" aria-hidden />}
                    {copied ? t('common.copied') : t('common.copy')}
                </Button>
            </div>
            <p className="text-[12px] text-muted">{t('webhooks.secretUsage')}</p>
        </section>
    );
}

// SecretCard says when the secret was made, whether an old one still
// signs, and offers Rotate secret.
function SecretCard({
    webhook: w,
    overlaps,
    editing,
    base,
}: {
    webhook: WebhookRow;
    overlaps: number[];
    editing: boolean;
    base: string;
}) {
    const id = useId();
    const [rotating, setRotating] = useState(false);
    const [hours, setHours] = useState(overlaps.includes(24) ? 24 : (overlaps[0] ?? 0));
    const previous = w.previousUntil && new Date(w.previousUntil) > new Date() ? w.previousUntil : null;
    const overlapLabel = (h: number) =>
        h === 0
            ? t('webhooks.overlapNone')
            : h % 24 === 0
              ? t('webhooks.overlapDays', { count: h / 24 })
              : t('webhooks.overlapHours', { count: h });
    return (
        <section aria-labelledby={`${id}-title`} className={`${cardClass} p-4 sm:p-5`}>
            <div className="flex flex-wrap items-start gap-3">
                <div className="min-w-0 flex-1 space-y-1">
                    <h2 id={`${id}-title`} className="flex items-center gap-2 text-[14px] font-semibold">
                        <KeyRound className="size-4 text-muted" aria-hidden /> {t('webhooks.secretTitle')}
                    </h2>
                    <p className="text-[13px] text-muted">
                        {t('webhooks.secretSet', { when: formatDate(w.secretSetAt) })}
                    </p>
                    {previous && (
                        <p className="text-[13px]">{t('webhooks.previousUntil', { when: formatDate(previous) })}</p>
                    )}
                </div>
                {editing && (
                    <div className="flex flex-wrap gap-2">
                        {previous && (
                            <Button
                                tone="secondary"
                                size="sm"
                                onClick={() => router.delete(`${base}/previous-secret`, { preserveScroll: true })}
                            >
                                {t('webhooks.endPrevious')}
                            </Button>
                        )}
                        <Button tone="secondary" size="sm" onClick={() => setRotating(true)}>
                            <RotateCw className="size-3.5" aria-hidden />
                            {t('webhooks.rotate')}
                        </Button>
                    </div>
                )}
            </div>
            <Dialog open={rotating} onClose={() => setRotating(false)} labelledBy={`${id}-rotate`}>
                <form
                    onSubmit={(e: FormEvent) => {
                        e.preventDefault();
                        router.post(`${base}/rotate`, { overlap_hours: hours }, { onFinish: () => setRotating(false) });
                    }}
                >
                    <div className="space-y-3 p-5">
                        <h2 id={`${id}-rotate`} className="text-[15px] font-semibold">
                            {t('webhooks.rotateTitle')}
                        </h2>
                        <p className="text-[13px] text-muted">{t('webhooks.rotateBody')}</p>
                        <Field id={`${id}-overlap`} label={t('webhooks.overlap')}>
                            <select
                                id={`${id}-overlap`}
                                className={inputClass}
                                value={hours}
                                onChange={(e) => setHours(Number(e.target.value))}
                            >
                                {overlaps.map((h) => (
                                    <option key={h} value={h}>
                                        {overlapLabel(h)}
                                    </option>
                                ))}
                            </select>
                        </Field>
                    </div>
                    <div className="flex justify-end gap-2 border-t border-line bg-raised px-5 py-3">
                        <Button tone="secondary" onClick={() => setRotating(false)}>
                            {t('common.cancel')}
                        </Button>
                        <Button type="submit" autoFocus>
                            {t('webhooks.rotate')}
                        </Button>
                    </div>
                </form>
            </Dialog>
        </section>
    );
}

// ReadOnly lists the settings for someone who may only read them.
function ReadOnly({ webhook: w }: { webhook: WebhookRow }) {
    return (
        <dl className="grid grid-cols-1 gap-x-4 gap-y-1.5 text-[13px] sm:grid-cols-[12rem_1fr]">
            <dt className="text-muted">{t('webhooks.form.events')}</dt>
            <dd className="font-mono text-[12px]">{w.events.join(', ')}</dd>
            <dt className="text-muted">{t('webhooks.form.collections')}</dt>
            <dd>{w.collections.length > 0 ? w.collections.join(', ') : t('webhooks.form.allCollections')}</dd>
            <dt className="text-muted">{t('webhooks.form.readsAs')}</dt>
            <dd>{w.readsAs}</dd>
            <dt className="text-muted">{t('webhooks.form.includeRecord')}</dt>
            <dd>{w.includeRecord ? t('webhooks.yes') : t('webhooks.no')}</dd>
            <dt className="text-muted">{t('webhooks.form.includeDrafts')}</dt>
            <dd>{w.includeDrafts ? t('webhooks.yes') : t('webhooks.no')}</dd>
            <dt className="text-muted">{t('webhooks.form.includeValues')}</dt>
            <dd>{w.includeValues ? t('webhooks.yes') : t('webhooks.no')}</dd>
        </dl>
    );
}

// ResultView says how an attempt went.
function ResultView({ result }: { result: WebhookResult }) {
    return (
        <div className="space-y-2">
            <p className={`rounded-lg px-3 py-2 ${result.delivered ? 'bg-success-soft' : 'bg-danger-soft'}`}>
                {result.delivered
                    ? t('webhooks.testDelivered', { status: result.status, ms: formatNumber(result.durationMs) })
                    : t('webhooks.testFailed', { reason: result.reason || failureText(result.error) })}
            </p>
            {result.status > 0 && !result.delivered && (
                <p className="text-muted">{t('webhooks.answered', { status: result.status })}</p>
            )}
            {result.detail && (
                <p className="font-mono text-[12px] break-all text-muted" translate="no">
                    {result.detail}
                </p>
            )}
            {result.response && (
                <div className="space-y-1">
                    <p className="text-[12px] font-medium text-muted">{t('webhooks.response')}</p>
                    <pre
                        tabIndex={0}
                        className="max-h-48 overflow-auto rounded-md bg-raised p-2 font-mono text-[12px] whitespace-pre-wrap"
                    >
                        {result.response}
                    </pre>
                </div>
            )}
        </div>
    );
}

// Deliveries is the log: filters kept in the URL, a table of messages, a
// message's attempts and body in a dialog, Redeliver, and Redeliver failed
// since….
function Deliveries({
    log,
    base,
    messages,
    editing,
    onResult,
}: {
    log: Log;
    base: string;
    // Where a message's Redeliver posts.
    messages: string;
    editing: boolean;
    onResult: (r: WebhookResult) => void;
}) {
    const id = useId();
    const toast = useToast();
    const [sending, setSending] = useState('');
    const [since, setSince] = useState('');
    const logBase = `${base}/deliveries`;
    const query = (change: Partial<Log['filters']> & { page?: number; message?: string }) => {
        const next = { ...log.filters, ...change };
        const q = new URLSearchParams();
        for (const key of ['status', 'type', 'since', 'until'] as const) {
            if (next[key]) {
                q.set(key, next[key]);
            }
        }
        if ((change.page ?? 1) > 1) {
            q.set('page', String(change.page));
        } else if (change.page === undefined && log.page > 1 && change.message !== undefined) {
            q.set('page', String(log.page));
        }
        if (change.message) {
            q.set('message', change.message);
        }
        const s = q.toString();
        return s ? `${logBase}?${s}` : logBase;
    };

    function apply(e: FormEvent<HTMLFormElement>) {
        e.preventDefault();
        const data = new FormData(e.currentTarget);
        const value = (k: string) => {
            const v = data.get(k);
            return typeof v === 'string' ? v : '';
        };
        router.get(
            query({ status: value('status'), type: value('type'), since: value('since'), until: value('until') }),
            {},
            { preserveState: true },
        );
    }

    async function redeliver(message: string) {
        setSending(message);
        try {
            onResult(await postJSON(`${messages}/${message}/redeliver`));
            router.reload();
        } catch (e) {
            toast(e instanceof Error ? e.message : t('webhooks.requestFailed'), 'error');
        } finally {
            setSending('');
        }
    }

    const pages = Math.max(1, Math.ceil(log.total / log.perPage));
    const opened = log.opened;
    return (
        <div className="space-y-4">
            <form
                onSubmit={apply}
                aria-label={t('webhooks.log.filters')}
                className={`${cardClass} grid grid-cols-1 gap-3 p-3 sm:grid-cols-2 lg:grid-cols-4`}
            >
                <label className="block text-[12px] font-medium text-muted">
                    {t('webhooks.log.status')}
                    <select name="status" defaultValue={log.filters.status} className={`${inputClass} mt-1`}>
                        <option value="">{t('webhooks.log.anyStatus')}</option>
                        {log.statuses.map((s) => (
                            <option key={s} value={s}>
                                {messageStatusLabel(s)}
                            </option>
                        ))}
                    </select>
                </label>
                <label className="block text-[12px] font-medium text-muted">
                    {t('webhooks.log.event')}
                    <select name="type" defaultValue={log.filters.type} className={`${inputClass} mt-1`}>
                        <option value="">{t('webhooks.log.anyEvent')}</option>
                        {log.types.map((ty) => (
                            <option key={ty} value={ty}>
                                {ty}
                            </option>
                        ))}
                    </select>
                </label>
                <label className="block text-[12px] font-medium text-muted">
                    {t('webhooks.log.since')}
                    <input type="date" name="since" defaultValue={log.filters.since} className={`${inputClass} mt-1`} />
                </label>
                <label className="block text-[12px] font-medium text-muted">
                    {t('webhooks.log.until')}
                    <input type="date" name="until" defaultValue={log.filters.until} className={`${inputClass} mt-1`} />
                </label>
                <div className="flex items-end gap-2 sm:col-span-2 lg:col-span-4">
                    <Button type="submit">{t('webhooks.log.apply')}</Button>
                    <Link href={logBase} className={buttonClass('ghost')}>
                        {t('webhooks.log.clear')}
                    </Link>
                </div>
            </form>

            <section aria-labelledby={`${id}-log`} className={`${cardClass} flex flex-col`}>
                <h2 id={`${id}-log`} className="sr-only">
                    {t('webhooks.log.title')}
                </h2>
                {log.rows.length === 0 ? (
                    <EmptyState icon={Inbox} title={t('webhooks.log.empty')}>
                        {t('webhooks.log.emptyHint')}
                    </EmptyState>
                ) : (
                    <div className="overflow-x-auto">
                        <table className="w-full text-[13px]">
                            <thead>
                                <tr className="border-b border-line text-start text-[12px] text-muted">
                                    <th scope="col" className="px-3 py-2 font-medium whitespace-nowrap">
                                        {t('webhooks.log.when')}
                                    </th>
                                    <th scope="col" className="px-3 py-2 font-medium">
                                        {t('webhooks.log.event')}
                                    </th>
                                    <th scope="col" className="px-3 py-2 font-medium">
                                        {t('webhooks.log.status')}
                                    </th>
                                    <th scope="col" className="px-3 py-2 font-medium">
                                        {t('webhooks.log.attempts')}
                                    </th>
                                    <th scope="col" className="px-3 py-2 font-medium">
                                        {t('webhooks.log.latest')}
                                    </th>
                                </tr>
                            </thead>
                            <tbody className="divide-y divide-line">
                                {log.rows.map((m) => (
                                    <tr key={m.id} className="hover:bg-hover/50">
                                        <th scope="row" className="px-3 py-2 text-start font-normal whitespace-nowrap">
                                            <Link
                                                href={query({ message: m.id })}
                                                preserveState
                                                preserveScroll
                                                className="rounded text-accent-text underline-offset-2 hover:underline"
                                            >
                                                {formatDate(m.createdAt)}
                                            </Link>
                                        </th>
                                        <td className="px-3 py-2 font-mono text-[12px]">{m.type}</td>
                                        <td className="px-3 py-2">
                                            <Badge tone={messageStatusTone(m.status)}>
                                                {messageStatusLabel(m.status)}
                                            </Badge>
                                        </td>
                                        <td className="px-3 py-2">{formatNumber(m.attempts)}</td>
                                        <td className="max-w-[18rem] truncate px-3 py-2 text-muted">
                                            {m.lastError
                                                ? failureText(m.lastError)
                                                : m.lastStatus
                                                  ? t('webhooks.answered', { status: m.lastStatus })
                                                  : ''}
                                        </td>
                                    </tr>
                                ))}
                            </tbody>
                        </table>
                    </div>
                )}
                {pages > 1 && (
                    <nav
                        aria-label={t('webhooks.log.pages')}
                        className="flex items-center justify-between gap-2 border-t border-line p-2 text-[13px]"
                    >
                        {log.page > 1 ? (
                            <Link
                                href={query({ page: log.page - 1 })}
                                className="rounded-md px-2 py-1 text-accent-text hover:bg-hover"
                            >
                                {t('webhooks.log.newer')}
                            </Link>
                        ) : (
                            <span />
                        )}
                        <span className="text-muted">{t('webhooks.log.pageOf', { page: log.page, pages })}</span>
                        {log.page < pages ? (
                            <Link
                                href={query({ page: log.page + 1 })}
                                className="rounded-md px-2 py-1 text-accent-text hover:bg-hover"
                            >
                                {t('webhooks.log.older')}
                            </Link>
                        ) : (
                            <span />
                        )}
                    </nav>
                )}
            </section>
            <p className="text-[12px] text-muted">
                {t('webhooks.log.count', { count: log.total, n: formatNumber(log.total) })}
            </p>

            {editing && (
                <form
                    className={`${cardClass} flex flex-wrap items-end gap-3 p-3`}
                    aria-labelledby={`${id}-again`}
                    onSubmit={(e) => {
                        e.preventDefault();
                        router.post(`${base}/redeliver`, { since, until: '' }, { preserveScroll: true });
                    }}
                >
                    <h2 id={`${id}-again`} className="w-full text-[13px] font-medium">
                        {t('webhooks.log.redeliverFailedTitle')}
                    </h2>
                    <label className="block text-[12px] font-medium text-muted">
                        {t('webhooks.log.since')}
                        <input
                            type="date"
                            value={since}
                            onChange={(e) => setSince(e.target.value)}
                            className={`${inputClass} mt-1`}
                        />
                    </label>
                    <Button type="submit" tone="secondary">
                        <RotateCw className="size-4" aria-hidden />
                        {t('webhooks.log.redeliverFailed')}
                    </Button>
                </form>
            )}

            <Dialog
                open={opened !== null}
                onClose={() => router.get(query({}), {}, { preserveState: true, preserveScroll: true })}
                labelledBy={`${id}-message`}
                className="max-w-2xl"
            >
                {opened && (
                    <>
                        <div className="flex items-center justify-between gap-2 border-b border-line px-5 py-3">
                            <h2 id={`${id}-message`} className="text-[15px] font-semibold">
                                {t('webhooks.log.messageTitle')}
                            </h2>
                            <IconButton
                                icon={X}
                                label={t('common.close')}
                                onClick={() => router.get(query({}), {}, { preserveState: true, preserveScroll: true })}
                            />
                        </div>
                        <div className="max-h-[70vh] space-y-4 overflow-y-auto px-5 py-4 text-[13px]">
                            <div className="flex flex-wrap items-center gap-2">
                                <Badge tone={messageStatusTone(opened.status)}>
                                    {messageStatusLabel(opened.status)}
                                </Badge>
                                <span className="font-mono text-[12px]" translate="no">
                                    {opened.type}
                                </span>
                                <span className="flex-1" />
                                {editing && opened.redeliverable && (
                                    <Button
                                        tone="secondary"
                                        size="sm"
                                        disabled={sending === opened.id}
                                        onClick={() => void redeliver(opened.id)}
                                    >
                                        <RotateCw className="size-3.5" aria-hidden />
                                        {t('webhooks.log.redeliver')}
                                    </Button>
                                )}
                            </div>
                            <dl className="grid grid-cols-1 gap-x-4 gap-y-1 sm:grid-cols-[auto_1fr]">
                                <dt className="text-muted">{t('webhooks.log.messageId')}</dt>
                                <dd className="font-mono text-[12px] break-all" translate="no">
                                    {opened.id}
                                </dd>
                                <dt className="text-muted">{t('webhooks.log.when')}</dt>
                                <dd>{formatDate(opened.createdAt)}</dd>
                            </dl>
                            <section aria-labelledby={`${id}-attempts`} className="space-y-2">
                                <h3 id={`${id}-attempts`} className="text-[13px] font-medium">
                                    {t('webhooks.log.attempts')}
                                </h3>
                                {opened.attempts.length === 0 ? (
                                    <p className="text-muted">{t('webhooks.log.noAttempts')}</p>
                                ) : (
                                    <ol className="space-y-2">
                                        {opened.attempts.map((a) => (
                                            <li key={a.id} className="rounded-lg p-2.5 ring-1 ring-line">
                                                <p>
                                                    {t('webhooks.log.attemptLine', {
                                                        number: a.number,
                                                        when: formatDate(a.started_at),
                                                        ms: formatNumber(a.duration_ms),
                                                    })}
                                                </p>
                                                <p className={a.error ? 'text-danger' : 'text-success'}>
                                                    {a.error
                                                        ? failureText(a.error)
                                                        : t('webhooks.answered', { status: a.status_code ?? 0 })}
                                                    {a.error && a.status_code
                                                        ? ` (${formatNumber(a.status_code)})`
                                                        : ''}
                                                </p>
                                                {a.detail && (
                                                    <p
                                                        className="font-mono text-[12px] break-all text-muted"
                                                        translate="no"
                                                    >
                                                        {a.detail}
                                                    </p>
                                                )}
                                                {a.response && (
                                                    <pre
                                                        tabIndex={0}
                                                        aria-label={t('webhooks.response')}
                                                        className="mt-1 max-h-32 overflow-auto rounded-md bg-raised p-2 font-mono text-[12px] whitespace-pre-wrap"
                                                    >
                                                        {a.response}
                                                    </pre>
                                                )}
                                            </li>
                                        ))}
                                    </ol>
                                )}
                            </section>
                            <section aria-labelledby={`${id}-body`} className="space-y-1">
                                <h3 id={`${id}-body`} className="text-[13px] font-medium">
                                    {t('webhooks.log.body')}
                                </h3>
                                {opened.body ? (
                                    <pre
                                        tabIndex={0}
                                        className="max-h-64 overflow-auto rounded-md bg-raised p-2 font-mono text-[12px] whitespace-pre-wrap"
                                        translate="no"
                                    >
                                        {prettyJSON(opened.body)}
                                    </pre>
                                ) : opened.withheld ? (
                                    <p className="text-muted">{t('webhooks.log.bodyWithheld')}</p>
                                ) : (
                                    <p className="text-muted">{t('webhooks.log.noBody')}</p>
                                )}
                            </section>
                        </div>
                    </>
                )}
            </Dialog>
        </div>
    );
}

function prettyJSON(body: string): string {
    try {
        return JSON.stringify(JSON.parse(body), null, 2);
    } catch {
        return body;
    }
}

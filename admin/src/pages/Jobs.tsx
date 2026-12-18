import { Head, Link, router, usePage } from '@inertiajs/react';
import { CircleCheck, Hourglass, Inbox, RotateCw, X } from 'lucide-react';
import { useId, useState, type ReactNode } from 'react';

import Studio from '@/components/Studio';
import { formatDate, timeAgo } from '@/lib/format';
import { formatNumber, t } from '@/lib/i18n';
import type { Permission, SharedProps } from '@/types';

import {
    Badge,
    Button,
    cardClass,
    compactSelectClass,
    ConfirmDialog,
    Dialog,
    EmptyState,
    IconButton,
    Page,
    type BadgeTone,
} from '@/components/ui';

// Jobs is Settings › Jobs (ADR 0050, section 6; docs/ideas.md #34): what
// the site does in the background, as Laravel Go keeps it. Queued lists the
// jobs waiting on the database queue, Failed the jobs that failed for good
// on a worker, whatever its connection, and Processes the runs of
// the application's workflows, called processes here so they are not
// taken for the review workflows. Retry needs no question, as Send again
// in the email log; Cancel asks first, naming the job or process by the
// end of its ID so two of one name are told apart. A retry that did not
// confirm marks its failure (claim): the job may have run or been queued
// again, so the page says to check it, and offers only Dismiss, which asks
// first. A job's payload is never shown: it may hold personal data. Nor is an error's text, which can quote a
// recipient or a signed address: the page says what kind of error it was,
// with a reference the server log carries with the whole message.

interface Problem {
    kind: 'error' | 'timeout' | 'panic' | 'tries' | 'unknown' | 'lock' | 'dispatch' | 'step';
    ref: string;
}

interface Queued {
    row: number;
    id: string;
    ref: string;
    name: string;
    title: string;
    connection: string;
    queue: string;
    attempts: number;
    state: 'ready' | 'delayed' | 'running' | 'stalled';
    availableAt: string;
    createdAt: string;
    reservedAt: string | null;
    workflow: boolean;
    // why is why it cannot be cancelled, or empty.
    why: string;
}

// Claim is a retry of a failed job that has not settled. Dismiss sends
// its token, so a page that showed another claim dismisses nothing.
interface Claim {
    state: 'pending' | 'uncertain';
    at: string;
    token: string;
    problem: Problem | null;
}

interface Failed {
    row: number;
    id: string;
    name: string;
    title: string;
    connection: string;
    queue: string;
    problem: Problem;
    failedAt: string;
    retryable: boolean;
    // why is why it cannot be retried, or empty.
    why: string;
    claim: Claim | null;
    // dismissable offers Dismiss: its retry is uncertain.
    dismissable: boolean;
    workflow: boolean;
}

type RunStatus = 'pending' | 'running' | 'waiting' | 'completed' | 'failed' | 'cancelled';

interface Run {
    id: string;
    ref: string;
    workflow: string;
    title: string;
    status: RunStatus;
    problem: Problem | null;
    wakeAt: string | null;
    createdAt: string;
    finishedAt: string | null;
    waits: string[];
}

interface Overview {
    connection: string;
    driver: string;
    listed: boolean;
    queued: Queued[];
    queuedTotal: number;
    failedKept: boolean;
    failed: Failed[];
    failedTotal: number;
    workflows: boolean;
    runs: Run[];
}

type Tab = 'queued' | 'failed' | 'processes';

interface Props {
    tab: Tab;
    status: string;
    overview: Overview;
    limit: number;
    hasWorkflows: boolean;
    can: { update: Permission };
}

const runTones: Record<RunStatus, BadgeTone> = {
    pending: 'neutral',
    running: 'accent',
    waiting: 'warning',
    completed: 'success',
    failed: 'danger',
    cancelled: 'neutral',
};

function runStatusLabel(s: RunStatus): string {
    switch (s) {
        case 'pending':
            return t('jobs.run.pending');
        case 'running':
            return t('jobs.run.running');
        case 'waiting':
            return t('jobs.run.waiting');
        case 'completed':
            return t('jobs.run.completed');
        case 'failed':
            return t('jobs.run.failed');
    }
    return t('jobs.run.cancelled');
}

// problemText says what kind of error a job or process had.
function problemText(p: Problem): string {
    switch (p.kind) {
        case 'timeout':
            return t('jobs.problem.timeout');
        case 'panic':
            return t('jobs.problem.panic');
        case 'tries':
            return t('jobs.problem.tries');
        case 'unknown':
            return t('jobs.problem.unknown');
        case 'lock':
            return t('jobs.problem.lock');
        case 'dispatch':
            return t('jobs.problem.dispatch');
        case 'step':
            return t('jobs.problem.step');
    }
    return t('jobs.problem.error');
}

// ProblemNote is the kind of error and where to find the whole message.
function ProblemNote({ problem }: { problem: Problem }) {
    return (
        <div className="space-y-1 rounded-lg bg-danger-soft px-3 py-2 text-[13px]">
            <p>{problemText(problem)}</p>
            <p className="text-[12px] text-muted">{t('jobs.problemRef', { ref: problem.ref })}</p>
        </div>
    );
}

// claimBadge names the state of a retry that has not settled.
function ClaimBadge({ claim }: { claim: Claim }) {
    if (claim.state === 'pending') {
        return <Badge tone="accent">{t('jobs.claim.pending')}</Badge>;
    }
    return <Badge tone="warning">{t('jobs.claim.uncertain')}</Badge>;
}

// ClaimNote says what became of the last retry, and what to do.
function ClaimNote({ claim }: { claim: Claim }) {
    const when = formatDate(claim.at);
    const text =
        claim.state === 'pending' ? t('jobs.claim.pendingBody', { when }) : t('jobs.claim.uncertainBody', { when });
    return (
        <div className="space-y-1 rounded-lg bg-warning-soft px-3 py-2 text-[13px]">
            <p>{text}</p>
            {claim.problem && (
                <p className="text-[12px] text-muted">{t('jobs.problemRef', { ref: claim.problem.ref })}</p>
            )}
        </div>
    );
}

function QueuedState({ job }: { job: Queued }) {
    switch (job.state) {
        case 'running':
            return <Badge tone="accent">{t('jobs.state.running')}</Badge>;
        case 'stalled':
            return <Badge tone="warning">{t('jobs.state.stalled')}</Badge>;
        case 'delayed':
            return (
                <span title={formatDate(job.availableAt)}>
                    <Badge>{t('jobs.state.delayed', { when: formatDate(job.availableAt) })}</Badge>
                </span>
            );
    }
    return <Badge>{t('jobs.state.ready')}</Badge>;
}

// Note is a sentence in place of a table, when there is nothing the
// table could show and the reason is worth saying.
function Note({ icon, title, children }: { icon: typeof Inbox; title: string; children: ReactNode }) {
    return (
        <EmptyState icon={icon} title={title}>
            {children}
        </EmptyState>
    );
}

const th = 'px-3 py-2 text-start font-medium whitespace-nowrap';
// A column a phone leaves out: the row's dialog or a wider screen has it.
const wide = 'hidden sm:table-cell';

export default function Jobs({ tab, status, overview, limit, hasWorkflows, can }: Props) {
    const { pannier } = usePage<SharedProps>().props;
    const base = `${pannier.path}/jobs`;
    const ids = useId();
    const [cancelJob, setCancelJob] = useState<Queued | null>(null);
    const [cancelRun, setCancelRun] = useState<Run | null>(null);
    const [dismissFailed, setDismissFailed] = useState<Failed | null>(null);
    const [opened, setOpened] = useState<Failed | null>(null);
    const [openedJob, setOpenedJob] = useState<Queued | null>(null);
    const [openedRun, setOpenedRun] = useState<Run | null>(null);
    const [busy, setBusy] = useState<string | null>(null);
    const mayUpdate = can.update.allowed;

    const tabs: { name: Tab; label: string }[] = [
        {
            name: 'queued',
            label: overview.listed
                ? t('jobs.tabQueuedCount', { count: overview.queuedTotal, n: formatNumber(overview.queuedTotal) })
                : t('jobs.tabQueued'),
        },
        {
            name: 'failed',
            label: overview.failedKept
                ? t('jobs.tabFailedCount', { count: overview.failedTotal, n: formatNumber(overview.failedTotal) })
                : t('jobs.tabFailed'),
        },
    ];
    if (hasWorkflows) {
        tabs.push({ name: 'processes', label: t('jobs.tabProcesses') });
    }

    function post(key: string, url: string, after?: () => void) {
        setBusy(key);
        router.post(url, undefined, {
            preserveScroll: true,
            onFinish: () => {
                setBusy(null);
                after?.();
            },
        });
    }

    // retry sends the failure's row with its job's ID, so a row that holds
    // another failure by now is left alone.
    function retry(f: Failed) {
        post(`failed:${f.row}`, `${base}/failed/${f.row}/retry?id=${encodeURIComponent(f.id)}`, () => setOpened(null));
    }

    // dismiss sends the claim's token with the row and the job's ID, so a
    // claim another page or administrator dealt with is left alone.
    function dismiss(f: Failed) {
        setBusy(`failed:${f.row}`);
        const token = f.claim?.token ?? '';
        router.delete(`${base}/failed/${f.row}?id=${encodeURIComponent(f.id)}&token=${encodeURIComponent(token)}`, {
            preserveScroll: true,
            onFinish: () => {
                setBusy(null);
                setDismissFailed(null);
                setOpened(null);
            },
        });
    }

    // cancelQueued sends the job's ID with its row, so a row that holds
    // another job by now is left alone.
    function cancelQueued(job: Queued) {
        setBusy(`queued:${job.row}`);
        router.delete(
            `${base}/queued/${encodeURIComponent(job.connection)}/${job.row}?id=${encodeURIComponent(job.id)}`,
            {
                preserveScroll: true,
                onFinish: () => {
                    setBusy(null);
                    setCancelJob(null);
                    setOpenedJob(null);
                },
            },
        );
    }

    // cancellable says Cancel is offered: no worker holds the job, and
    // cancelling it leaves nothing elsewhere wrong.
    const cancellable = (job: Queued) => (job.state === 'ready' || job.state === 'delayed') && !job.why;

    // A job whose payload cannot be read has no name: the row number
    // tells it apart, and names its details button.
    const queuedName = (job: Queued) =>
        job.workflow ? t('jobs.advance') : job.title || t('jobs.unreadable', { row: job.row });
    const failedName = (f: Failed) =>
        f.workflow ? t('jobs.advance') : f.title || t('jobs.unreadable', { row: f.row });

    const showing = (shown: number, total: number) =>
        total > shown ? (
            <p className="border-t border-line px-3 py-2 text-[12px] text-muted">
                {t('jobs.showing', { count: total, shown: formatNumber(shown), n: formatNumber(total) })}
            </p>
        ) : null;

    let body: ReactNode;
    if (tab === 'queued') {
        if (overview.driver === 'sync') {
            body = (
                <Note icon={CircleCheck} title={t('jobs.syncTitle')}>
                    {t('jobs.syncBody', { connection: overview.connection })}
                </Note>
            );
        } else if (overview.driver === 'discard') {
            body = (
                <Note icon={Inbox} title={t('jobs.discardTitle')}>
                    {t('jobs.discardBody', { connection: overview.connection })}
                </Note>
            );
        } else if (overview.driver !== 'database') {
            body = (
                <Note icon={Inbox} title={t('jobs.elsewhereTitle')}>
                    {t('jobs.elsewhereBody', { connection: overview.connection, driver: overview.driver })}
                </Note>
            );
        } else if (!overview.listed) {
            body = (
                <Note icon={Inbox} title={t('jobs.noTableTitle')}>
                    {t('jobs.noTableBody')}
                </Note>
            );
        } else if (overview.queued.length === 0) {
            body = (
                <Note icon={Inbox} title={t('jobs.queuedEmpty')}>
                    {t('jobs.queuedEmptyHint')}
                </Note>
            );
        } else {
            body = (
                <>
                    <div className="overflow-x-auto">
                        <table className="w-full text-[13px]">
                            <thead>
                                <tr className="border-b border-line text-start text-[12px] text-muted">
                                    <th scope="col" className={th}>
                                        {t('jobs.colJob')}
                                    </th>
                                    <th scope="col" className={`${th} ${wide}`}>
                                        {t('jobs.colState')}
                                    </th>
                                    <th scope="col" className={`${th} ${wide}`}>
                                        {t('jobs.colQueue')}
                                    </th>
                                    <th scope="col" className={`${th} ${wide}`}>
                                        {t('jobs.colAttempts')}
                                    </th>
                                    <th scope="col" className={`${th} ${wide}`}>
                                        {t('jobs.colAdded')}
                                    </th>
                                    {mayUpdate && (
                                        <th scope="col" className={th}>
                                            <span className="sr-only">{t('jobs.colActions')}</span>
                                        </th>
                                    )}
                                </tr>
                            </thead>
                            <tbody className="divide-y divide-line">
                                {overview.queued.map((job) => (
                                    <tr key={`${job.connection}:${job.row}`} className="hover:bg-hover/50">
                                        <th scope="row" className="px-3 py-2 text-start font-normal">
                                            <button
                                                type="button"
                                                onClick={() => setOpenedJob(job)}
                                                className={`rounded text-accent-text underline-offset-2 hover:underline ${job.workflow ? '' : 'font-mono text-[12px]'}`}
                                                title={job.name}
                                            >
                                                {queuedName(job)}
                                            </button>{' '}
                                            <span className="font-mono text-[11px] text-muted">{job.ref}</span>
                                            {/* A phone shows the state and the queue here, without
                                                their columns; the job's dialog has the rest. */}
                                            <span className="mt-1 flex flex-wrap items-center gap-1.5 sm:hidden">
                                                <QueuedState job={job} />
                                                <span className="font-mono text-[12px] text-muted">{job.queue}</span>
                                            </span>
                                        </th>
                                        <td className={`${wide} px-3 py-2 whitespace-nowrap`}>
                                            <QueuedState job={job} />
                                        </td>
                                        <td className={`${wide} px-3 py-2 font-mono text-[12px] text-muted`}>
                                            {job.queue}
                                        </td>
                                        <td className={`${wide} px-3 py-2 tabular-nums`}>
                                            {formatNumber(job.attempts)}
                                        </td>
                                        <td
                                            className={`${wide} px-3 py-2 whitespace-nowrap`}
                                            title={formatDate(job.createdAt)}
                                        >
                                            {timeAgo(job.createdAt)}
                                        </td>
                                        {mayUpdate && (
                                            <td className="px-3 py-2 text-end whitespace-nowrap">
                                                {cancellable(job) && (
                                                    <Button
                                                        tone="secondary"
                                                        size="sm"
                                                        disabled={busy === `queued:${job.row}`}
                                                        onClick={() => setCancelJob(job)}
                                                        aria-label={t('jobs.cancelJobRefLabel', {
                                                            title: queuedName(job),
                                                            ref: job.ref,
                                                        })}
                                                    >
                                                        {t('jobs.cancel')}
                                                    </Button>
                                                )}
                                            </td>
                                        )}
                                    </tr>
                                ))}
                            </tbody>
                        </table>
                    </div>
                    {showing(overview.queued.length, overview.queuedTotal)}
                </>
            );
        }
    } else if (tab === 'failed') {
        if (!overview.failedKept) {
            body = (
                <Note icon={Inbox} title={t('jobs.failedNotKeptTitle')}>
                    {t('jobs.failedNotKeptBody')}
                </Note>
            );
        } else if (overview.failed.length === 0) {
            body = (
                <Note icon={CircleCheck} title={t('jobs.failedEmpty')}>
                    {t('jobs.failedEmptyHint')}
                </Note>
            );
        } else {
            body = (
                <>
                    <div className="overflow-x-auto">
                        <table className="w-full text-[13px]">
                            <thead>
                                <tr className="border-b border-line text-start text-[12px] text-muted">
                                    <th scope="col" className={th}>
                                        {t('jobs.colFailedAt')}
                                    </th>
                                    <th scope="col" className={`${th} ${wide}`}>
                                        {t('jobs.colJob')}
                                    </th>
                                    <th scope="col" className={`${th} ${wide}`}>
                                        {t('jobs.colError')}
                                    </th>
                                    <th scope="col" className={`${th} ${wide}`}>
                                        {t('jobs.colQueue')}
                                    </th>
                                    {mayUpdate && (
                                        <th scope="col" className={th}>
                                            <span className="sr-only">{t('jobs.colActions')}</span>
                                        </th>
                                    )}
                                </tr>
                            </thead>
                            <tbody className="divide-y divide-line">
                                {overview.failed.map((f) => (
                                    <tr key={f.row} className="hover:bg-hover/50">
                                        <th
                                            scope="row"
                                            className="px-3 py-2 text-start font-normal sm:whitespace-nowrap"
                                        >
                                            <button
                                                type="button"
                                                onClick={() => setOpened(f)}
                                                className="rounded text-accent-text underline-offset-2 hover:underline"
                                            >
                                                {formatDate(f.failedAt)}
                                            </button>
                                            {/* A phone shows the job and its retry here, without
                                                their columns. */}
                                            <span
                                                className={`mt-1 block sm:hidden ${f.workflow ? '' : 'font-mono text-[12px]'}`}
                                            >
                                                {failedName(f)}
                                            </span>
                                            {f.claim && (
                                                <span className="mt-1 block sm:hidden">
                                                    <ClaimBadge claim={f.claim} />
                                                </span>
                                            )}
                                        </th>
                                        <td
                                            className={`${wide} px-3 py-2 ${f.workflow ? '' : 'font-mono text-[12px]'}`}
                                            title={f.name}
                                        >
                                            {failedName(f)}
                                        </td>
                                        <td className={`${wide} max-w-[22rem] px-3 py-2 text-muted`}>
                                            {f.claim && (
                                                <span className="me-1.5">
                                                    <ClaimBadge claim={f.claim} />
                                                </span>
                                            )}
                                            {problemText(f.problem)}{' '}
                                            <span className="font-mono text-[11px]">{f.problem.ref}</span>
                                        </td>
                                        <td className={`${wide} px-3 py-2 text-[12px] text-muted`}>
                                            {t('jobs.queueOn', { queue: f.queue, connection: f.connection })}
                                        </td>
                                        {mayUpdate && (
                                            <td className="px-3 py-2 text-end whitespace-nowrap">
                                                <span className="inline-flex gap-1.5">
                                                    {f.retryable && (
                                                        <Button
                                                            tone="secondary"
                                                            size="sm"
                                                            disabled={busy === `failed:${f.row}`}
                                                            onClick={() => retry(f)}
                                                            aria-label={t('jobs.retryJobRefLabel', {
                                                                title: failedName(f),
                                                                ref: f.problem.ref,
                                                            })}
                                                        >
                                                            <RotateCw className="size-3.5" aria-hidden />
                                                            {t('jobs.retry')}
                                                        </Button>
                                                    )}
                                                    {f.dismissable && (
                                                        <Button
                                                            tone="secondary"
                                                            size="sm"
                                                            disabled={busy === `failed:${f.row}`}
                                                            onClick={() => setDismissFailed(f)}
                                                            aria-label={t('jobs.dismissLabel', {
                                                                title: failedName(f),
                                                                ref: f.problem.ref,
                                                            })}
                                                        >
                                                            {t('jobs.dismiss')}
                                                        </Button>
                                                    )}
                                                </span>
                                            </td>
                                        )}
                                    </tr>
                                ))}
                            </tbody>
                        </table>
                    </div>
                    {showing(overview.failed.length, overview.failedTotal)}
                </>
            );
        }
    } else if (!overview.workflows) {
        body = (
            <Note icon={Hourglass} title={t('jobs.noWorkflowTablesTitle')}>
                {t('jobs.noWorkflowTablesBody')}
            </Note>
        );
    } else {
        body = (
            <>
                <form
                    method="get"
                    action={base}
                    className="flex flex-wrap items-center gap-2 border-b border-line px-3 py-2"
                    onSubmit={(e) => e.preventDefault()}
                >
                    <label htmlFor={`${ids}-status`} className="text-[12px] font-medium text-muted">
                        {t('jobs.filterStatus')}
                    </label>
                    <select
                        id={`${ids}-status`}
                        value={status}
                        onChange={(e) =>
                            router.get(
                                base,
                                { tab: 'processes', ...(e.target.value ? { status: e.target.value } : {}) },
                                { preserveState: true, preserveScroll: true },
                            )
                        }
                        className={compactSelectClass}
                    >
                        <option value="">{t('jobs.anyStatus')}</option>
                        <option value="unfinished">{t('jobs.unfinished')}</option>
                        {(['waiting', 'running', 'pending', 'failed', 'completed', 'cancelled'] as const).map((s) => (
                            <option key={s} value={s}>
                                {runStatusLabel(s)}
                            </option>
                        ))}
                    </select>
                </form>
                {overview.runs.length === 0 ? (
                    <Note icon={Hourglass} title={t('jobs.runsEmpty')}>
                        {t('jobs.runsEmptyHint')}
                    </Note>
                ) : (
                    <div className="overflow-x-auto">
                        <table className="w-full text-[13px]">
                            <thead>
                                <tr className="border-b border-line text-start text-[12px] text-muted">
                                    <th scope="col" className={th}>
                                        {t('jobs.colStarted')}
                                    </th>
                                    <th scope="col" className={th}>
                                        {t('jobs.colProcess')}
                                    </th>
                                    <th scope="col" className={`${th} ${wide}`}>
                                        {t('jobs.colStatus')}
                                    </th>
                                    <th scope="col" className={`${th} ${wide}`}>
                                        {t('jobs.colNext')}
                                    </th>
                                    {mayUpdate && (
                                        <th scope="col" className={th}>
                                            <span className="sr-only">{t('jobs.colActions')}</span>
                                        </th>
                                    )}
                                </tr>
                            </thead>
                            <tbody className="divide-y divide-line">
                                {overview.runs.map((run) => {
                                    const ended = ['completed', 'failed', 'cancelled'].includes(run.status);
                                    return (
                                        <tr key={run.id} className="hover:bg-hover/50">
                                            <th
                                                scope="row"
                                                className="px-3 py-2 text-start font-normal sm:whitespace-nowrap"
                                            >
                                                <button
                                                    type="button"
                                                    onClick={() => setOpenedRun(run)}
                                                    className="rounded text-accent-text underline-offset-2 hover:underline"
                                                >
                                                    {formatDate(run.createdAt)}
                                                </button>{' '}
                                                <span className="font-mono text-[11px] text-muted">{run.ref}</span>
                                            </th>
                                            <td className="px-3 py-2" title={run.workflow}>
                                                <span className="font-mono text-[12px]">{run.title}</span>
                                                {/* A phone shows the status here, without its column. */}
                                                <span className="mt-1 block sm:hidden">
                                                    <Badge tone={runTones[run.status]}>
                                                        {runStatusLabel(run.status)}
                                                    </Badge>
                                                </span>
                                            </td>
                                            <td className={`${wide} px-3 py-2 whitespace-nowrap`}>
                                                <Badge tone={runTones[run.status]}>{runStatusLabel(run.status)}</Badge>
                                            </td>
                                            <td className={`${wide} max-w-[18rem] truncate px-3 py-2 text-muted`}>
                                                {runNext(run)}
                                            </td>
                                            {mayUpdate && (
                                                <td className="px-3 py-2 text-end whitespace-nowrap">
                                                    <span className="inline-flex gap-1.5">
                                                        {run.status === 'failed' && (
                                                            <Button
                                                                tone="secondary"
                                                                size="sm"
                                                                disabled={busy === `run:${run.id}`}
                                                                onClick={() =>
                                                                    post(
                                                                        `run:${run.id}`,
                                                                        `${base}/processes/${encodeURIComponent(run.id)}/retry`,
                                                                    )
                                                                }
                                                                aria-label={t('jobs.retryJobRefLabel', {
                                                                    title: run.title,
                                                                    ref: run.ref,
                                                                })}
                                                            >
                                                                <RotateCw className="size-3.5" aria-hidden />
                                                                {t('jobs.retry')}
                                                            </Button>
                                                        )}
                                                        {!ended && (
                                                            <Button
                                                                tone="secondary"
                                                                size="sm"
                                                                disabled={busy === `run:${run.id}`}
                                                                onClick={() => setCancelRun(run)}
                                                                aria-label={t('jobs.cancelRunRefLabel', {
                                                                    title: run.title,
                                                                    ref: run.ref,
                                                                    when: formatDate(run.createdAt),
                                                                })}
                                                            >
                                                                {t('jobs.cancel')}
                                                            </Button>
                                                        )}
                                                    </span>
                                                </td>
                                            )}
                                        </tr>
                                    );
                                })}
                            </tbody>
                        </table>
                    </div>
                )}
                {overview.runs.length >= limit && (
                    <p className="border-t border-line px-3 py-2 text-[12px] text-muted">
                        {t('jobs.runsLimit', { count: limit, n: formatNumber(limit) })}
                    </p>
                )}
            </>
        );
    }

    return (
        <Page width="wide" title={t('jobs.title')} description={t('jobs.intro')}>
            <Head title={t('app.pageTitle', { title: t('jobs.title'), site: pannier.name })} />
            <div className="space-y-4">
                <nav aria-label={t('jobs.tabs')} className="flex flex-wrap gap-1">
                    {tabs.map((x) => (
                        <Link
                            key={x.name}
                            href={x.name === 'queued' ? base : `${base}?tab=${x.name}`}
                            aria-current={x.name === tab ? 'page' : undefined}
                            className={`flex h-7 items-center rounded-md px-2.5 text-[12px] font-medium transition-colors ${
                                x.name === tab ? 'bg-accent-soft text-fg' : 'text-muted hover:bg-hover hover:text-fg'
                            }`}
                        >
                            {x.label}
                        </Link>
                    ))}
                </nav>
                <section aria-labelledby={`${ids}-list`} className={`${cardClass} flex flex-col`}>
                    <h2 id={`${ids}-list`} className="sr-only">
                        {tabs.find((x) => x.name === tab)?.label}
                    </h2>
                    {body}
                </section>
                <p className="text-[12px] text-muted">
                    {overview.connection === overview.driver
                        ? t('jobs.connectionOnly', { connection: overview.connection })
                        : t('jobs.connection', { connection: overview.connection, driver: overview.driver })}{' '}
                    {t('jobs.noPayload')}
                </p>
            </div>

            <Dialog
                open={openedJob !== null}
                onClose={() => setOpenedJob(null)}
                title={t('jobs.queuedTitle')}
                className="max-w-xl"
            >
                {openedJob && (
                    <>
                        <div className="flex items-center justify-between gap-2 border-b border-line px-5 py-3">
                            <h2 className="text-[15px] font-semibold">{t('jobs.queuedTitle')}</h2>
                            <IconButton icon={X} label={t('common.close')} onClick={() => setOpenedJob(null)} />
                        </div>
                        <div className="max-h-[70vh] space-y-4 overflow-y-auto px-5 py-4">
                            <div className="flex flex-wrap items-center justify-between gap-2">
                                <QueuedState job={openedJob} />
                                {mayUpdate && cancellable(openedJob) && (
                                    <Button
                                        tone="secondary"
                                        size="sm"
                                        disabled={busy === `queued:${openedJob.row}`}
                                        onClick={() => setCancelJob(openedJob)}
                                    >
                                        {t('jobs.cancel')}
                                    </Button>
                                )}
                            </div>
                            <dl className="grid grid-cols-1 gap-x-4 gap-y-1.5 text-[13px] sm:grid-cols-[auto_1fr]">
                                <dt className="text-muted">{t('jobs.colJob')}</dt>
                                <dd className="font-mono text-[12px] break-all">
                                    {openedJob.workflow ? t('jobs.advance') : openedJob.name || queuedName(openedJob)}
                                </dd>
                                <dt className="text-muted">{t('jobs.id')}</dt>
                                <dd className="font-mono text-[12px] break-all">{openedJob.id}</dd>
                                <dt className="text-muted">{t('jobs.colQueue')}</dt>
                                <dd className="font-mono text-[12px]">
                                    {t('jobs.queueOn', { queue: openedJob.queue, connection: openedJob.connection })}
                                </dd>
                                <dt className="text-muted">{t('jobs.colAttempts')}</dt>
                                <dd className="tabular-nums">{formatNumber(openedJob.attempts)}</dd>
                                <dt className="text-muted">{t('jobs.colAdded')}</dt>
                                <dd>{formatDate(openedJob.createdAt)}</dd>
                                <dt className="text-muted">{t('jobs.due')}</dt>
                                <dd>{formatDate(openedJob.availableAt)}</dd>
                                {openedJob.reservedAt && (
                                    <>
                                        <dt className="text-muted">{t('jobs.taken')}</dt>
                                        <dd>{formatDate(openedJob.reservedAt)}</dd>
                                    </>
                                )}
                            </dl>
                            {openedJob.state === 'stalled' && (
                                <p className="text-[12px] text-muted">{t('jobs.stalledHint')}</p>
                            )}
                            {openedJob.why && <p className="text-[12px] text-muted">{openedJob.why}</p>}
                        </div>
                    </>
                )}
            </Dialog>

            <Dialog
                open={opened !== null}
                onClose={() => setOpened(null)}
                title={t('jobs.failedTitle')}
                className="max-w-xl"
            >
                {opened && (
                    <>
                        <div className="flex items-center justify-between gap-2 border-b border-line px-5 py-3">
                            <h2 className="text-[15px] font-semibold">{t('jobs.failedTitle')}</h2>
                            <IconButton icon={X} label={t('common.close')} onClick={() => setOpened(null)} />
                        </div>
                        <div className="max-h-[70vh] space-y-4 overflow-y-auto px-5 py-4">
                            {mayUpdate && (opened.retryable || opened.dismissable) && (
                                <div className="flex justify-end gap-1.5">
                                    {opened.retryable && (
                                        <Button
                                            tone="secondary"
                                            size="sm"
                                            disabled={busy === `failed:${opened.row}`}
                                            onClick={() => retry(opened)}
                                        >
                                            <RotateCw className="size-3.5" aria-hidden />
                                            {t('jobs.retry')}
                                        </Button>
                                    )}
                                    {opened.dismissable && (
                                        <Button
                                            tone="secondary"
                                            size="sm"
                                            disabled={busy === `failed:${opened.row}`}
                                            onClick={() => setDismissFailed(opened)}
                                        >
                                            {t('jobs.dismiss')}
                                        </Button>
                                    )}
                                </div>
                            )}
                            {opened.claim && <ClaimNote claim={opened.claim} />}
                            <ProblemNote problem={opened.problem} />
                            <dl className="grid grid-cols-1 gap-x-4 gap-y-1.5 text-[13px] sm:grid-cols-[auto_1fr]">
                                <dt className="text-muted">{t('jobs.colJob')}</dt>
                                <dd className="font-mono text-[12px] break-all">{opened.name || failedName(opened)}</dd>
                                <dt className="text-muted">{t('jobs.id')}</dt>
                                <dd className="font-mono text-[12px] break-all">{opened.id}</dd>
                                <dt className="text-muted">{t('jobs.colQueue')}</dt>
                                <dd className="font-mono text-[12px]">
                                    {t('jobs.queueOn', { queue: opened.queue, connection: opened.connection })}
                                </dd>
                                <dt className="text-muted">{t('jobs.colFailedAt')}</dt>
                                <dd>{formatDate(opened.failedAt)}</dd>
                            </dl>
                            {!opened.retryable && opened.why && <p className="text-[12px] text-muted">{opened.why}</p>}
                        </div>
                    </>
                )}
            </Dialog>

            <Dialog
                open={openedRun !== null}
                onClose={() => setOpenedRun(null)}
                title={t('jobs.runTitle')}
                className="max-w-xl"
            >
                {openedRun && (
                    <>
                        <div className="flex items-center justify-between gap-2 border-b border-line px-5 py-3">
                            <h2 className="text-[15px] font-semibold">{t('jobs.runTitle')}</h2>
                            <IconButton icon={X} label={t('common.close')} onClick={() => setOpenedRun(null)} />
                        </div>
                        <div className="max-h-[70vh] space-y-4 overflow-y-auto px-5 py-4">
                            <Badge tone={runTones[openedRun.status]}>{runStatusLabel(openedRun.status)}</Badge>
                            {openedRun.problem && <ProblemNote problem={openedRun.problem} />}
                            <dl className="grid grid-cols-1 gap-x-4 gap-y-1.5 text-[13px] sm:grid-cols-[auto_1fr]">
                                <dt className="text-muted">{t('jobs.colProcess')}</dt>
                                <dd className="font-mono text-[12px] break-all">{openedRun.workflow}</dd>
                                <dt className="text-muted">{t('jobs.run')}</dt>
                                <dd className="font-mono text-[12px] break-all">{openedRun.id}</dd>
                                <dt className="text-muted">{t('jobs.colStarted')}</dt>
                                <dd>{formatDate(openedRun.createdAt)}</dd>
                                {openedRun.finishedAt && (
                                    <>
                                        <dt className="text-muted">{t('jobs.finished')}</dt>
                                        <dd>{formatDate(openedRun.finishedAt)}</dd>
                                    </>
                                )}
                                {openedRun.wakeAt && (
                                    <>
                                        <dt className="text-muted">{t('jobs.wakes')}</dt>
                                        <dd>{formatDate(openedRun.wakeAt)}</dd>
                                    </>
                                )}
                                {openedRun.waits.length > 0 && (
                                    <>
                                        <dt className="text-muted">{t('jobs.waitsFor')}</dt>
                                        <dd className="font-mono text-[12px] break-all">
                                            {openedRun.waits.map((w) => (
                                                <span key={w} className="block">
                                                    {w}
                                                </span>
                                            ))}
                                        </dd>
                                    </>
                                )}
                            </dl>
                        </div>
                    </>
                )}
            </Dialog>

            <ConfirmDialog
                open={cancelJob !== null}
                onClose={() => setCancelJob(null)}
                onConfirm={() => cancelJob && cancelQueued(cancelJob)}
                busy={cancelJob !== null && busy === `queued:${cancelJob.row}`}
                title={t('jobs.cancelJobTitle')}
                confirm={t('jobs.cancelJobConfirm')}
                dismiss={t('jobs.keepJob')}
            >
                {t('jobs.cancelJobRefBody', {
                    title: cancelJob ? queuedName(cancelJob) : '',
                    ref: cancelJob?.ref ?? '',
                    queue: cancelJob?.queue ?? '',
                })}
            </ConfirmDialog>
            <ConfirmDialog
                open={cancelRun !== null}
                onClose={() => setCancelRun(null)}
                onConfirm={() =>
                    cancelRun &&
                    post(`run:${cancelRun.id}`, `${base}/processes/${encodeURIComponent(cancelRun.id)}/cancel`, () =>
                        setCancelRun(null),
                    )
                }
                busy={cancelRun !== null && busy === `run:${cancelRun.id}`}
                title={t('jobs.cancelRunTitle')}
                confirm={t('jobs.cancelRunConfirm')}
                dismiss={t('jobs.keepRun')}
            >
                {t('jobs.cancelRunRefBody', {
                    title: cancelRun?.title ?? '',
                    ref: cancelRun?.ref ?? '',
                    when: cancelRun ? formatDate(cancelRun.createdAt) : '',
                })}
            </ConfirmDialog>
            <ConfirmDialog
                open={dismissFailed !== null}
                onClose={() => setDismissFailed(null)}
                onConfirm={() => dismissFailed && dismiss(dismissFailed)}
                busy={dismissFailed !== null && busy === `failed:${dismissFailed.row}`}
                title={t('jobs.dismissTitle')}
                confirm={t('jobs.dismissConfirm')}
                dismiss={t('jobs.keepJob')}
            >
                {t('jobs.dismissBody', {
                    title: dismissFailed ? failedName(dismissFailed) : '',
                    ref: dismissFailed?.problem.ref ?? '',
                })}
            </ConfirmDialog>
        </Page>
    );
}

// runNext says what a run does next, or how it ended.
function runNext(run: Run): string {
    if (run.status === 'waiting' && run.waits.length > 0) {
        return run.wakeAt
            ? t('jobs.next.waitsUntil', { what: run.waits.join(', '), when: formatDate(run.wakeAt) })
            : t('jobs.next.waitsFor', { what: run.waits.join(', ') });
    }
    if (run.wakeAt) {
        return t('jobs.next.wakes', { when: formatDate(run.wakeAt) });
    }
    if (run.problem) {
        return problemText(run.problem);
    }
    if (run.finishedAt) {
        return t('jobs.next.finished', { when: timeAgo(run.finishedAt) });
    }
    return '';
}

Jobs.layout = (page: React.ReactNode) => <Studio>{page}</Studio>;

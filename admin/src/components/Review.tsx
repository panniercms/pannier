import { router, usePage } from '@inertiajs/react';
import { Check, CircleDot, MessageSquareText, Undo2 } from 'lucide-react';
import { useId, useState, type FormEvent } from 'react';

import { formatDate, timeAgo } from '@/lib/format';
import { t } from '@/lib/i18n';
import type { DocumentReview, Review, SharedProps, WorkflowStage } from '@/types';

import { Badge, Button, Dialog, inputClass } from './ui';

// Review workflows (ADR 0031, phase 3b) in the editor: the document's
// stage, the approvals its latest save has, Approve and Request changes,
// and the dialog in which a full-access role says why a save is published
// without approval.

// stageOf returns the stage with this key.
export function stageOf(review: DocumentReview, key: string): WorkflowStage | undefined {
    return review.workflow.stages.find((s) => s.key === key);
}

// StageBadge shows the stage of a document's latest save: green once it
// may be published, amber while it waits for review, plain in the first
// stage.
export function StageBadge({ review }: { review: DocumentReview }) {
    const stage = stageOf(review, review.stage);
    if (!stage) {
        return null;
    }
    const first = review.workflow.stages[0]?.key === stage.key;
    const tone = review.approved ? 'success' : first ? 'neutral' : 'warning';
    return (
        <span
            title={t('review.stageTitle', { stage: stage.label, workflow: review.workflow.label })}
            className="inline-flex"
        >
            <Badge tone={tone}>{stage.label}</Badge>
        </span>
    );
}

interface ReviewPanelProps {
    review: DocumentReview;
    // Where the stage and review routes are: the document's admin URL.
    url: string;
    // Unsaved changes: moving and reviewing apply to the latest save, so
    // they wait for a save.
    dirty: boolean;
    // Opens the Request changes dialog, which the editor draws outside
    // its form.
    onRequestChanges: () => void;
}

// ReviewPanel is the Review section of the details rail.
export function ReviewPanel({ review, url, dirty, onRequestChanges }: ReviewPanelProps) {
    const [busy, setBusy] = useState(false);
    const stages = review.workflow.stages;
    const current = stages.findIndex((s) => s.key === review.stage);
    const next = stageOf(review, review.next);
    // Moves people may make by hand: every stage that does not itself allow
    // publishing; those are entered by approvals.
    const moves = stages.filter((s, i) => i !== current && !s.publishable);
    const mine = (r: Review) => r.author.kind === review.me.kind && r.author.id === review.me.id;
    const approvedByMe = review.reviews.some(
        (r) => r.version === review.version && r.verdict === 'approve' && r.counts && mine(r),
    );
    const options = { preserveScroll: true, onStart: () => setBusy(true), onFinish: () => setBusy(false) };

    function move(stage: string) {
        router.post(`${url}/stage`, { stage, _version: review.version }, options);
    }
    function approve() {
        router.post(`${url}/reviews`, { verdict: 'approve', _version: review.version }, options);
    }
    function withdraw(id: string) {
        router.delete(`${url}/reviews/${id}`, options);
    }

    return (
        <div className="space-y-3">
            <ol
                aria-label={t('review.stages', { workflow: review.workflow.label })}
                className="flex flex-wrap items-center gap-1"
            >
                {stages.map((s, i) => (
                    <li
                        key={s.key}
                        aria-current={i === current ? 'step' : undefined}
                        className={`inline-flex h-6 items-center gap-1 rounded-md px-2 text-[12px] ${
                            i === current
                                ? review.approved
                                    ? 'bg-success-soft font-medium text-success'
                                    : 'bg-accent-soft font-medium text-accent-text'
                                : i < current
                                  ? 'text-muted'
                                  : 'text-subtle'
                        }`}
                    >
                        {i < current ? (
                            <Check className="size-3" aria-hidden />
                        ) : i === current ? (
                            <CircleDot className="size-3" aria-hidden />
                        ) : null}
                        {s.label}
                    </li>
                ))}
            </ol>
            <p className="text-[12px] text-muted">
                {review.movedBy && review.movedAt
                    ? t('review.movedBy', {
                          actor: review.movedBy.name,
                          ago: timeAgo(review.movedAt),
                          version: review.version,
                      })
                    : t('review.startsHere', { version: review.version })}
            </p>
            {next && (
                <p className="text-[13px]" aria-live="polite">
                    {review.approved
                        ? t('review.mayPublish')
                        : t('review.approvalsOf', {
                              got: review.approvals,
                              count: review.needed,
                              stage: next.label,
                          })}
                </p>
            )}
            {dirty && <p className="text-[12px] text-warning">{t('review.saveFirst')}</p>}
            <div className="flex flex-wrap gap-1.5">
                {review.can.approve.allowed && !review.approved && !approvedByMe && (
                    <Button size="sm" onClick={approve} disabled={busy || dirty}>
                        <Check className="me-1 size-3.5" aria-hidden />
                        {t('review.approve')}
                    </Button>
                )}
                {review.can.approve.allowed && current > 0 && (
                    <Button size="sm" tone="secondary" onClick={onRequestChanges} disabled={busy || dirty}>
                        <MessageSquareText className="me-1 size-3.5" aria-hidden />
                        {t('review.requestChanges')}
                    </Button>
                )}
                {review.can.move.allowed &&
                    moves.map((s) => (
                        <Button
                            key={s.key}
                            size="sm"
                            tone="secondary"
                            onClick={() => move(s.key)}
                            disabled={busy || dirty}
                        >
                            {t('review.moveTo', { stage: s.label })}
                        </Button>
                    ))}
            </div>
            {!review.can.approve.allowed && review.can.approve.reason && !review.approved && (
                <p className="text-[12px] text-muted">{review.can.approve.reason}</p>
            )}
            {review.reviews.length > 0 && (
                <ul aria-label={t('review.reviews')} className="space-y-2 border-t border-line/60 pt-3">
                    {review.reviews.map((r) => (
                        <li key={r.id} className="space-y-0.5 text-[12px]">
                            <p className="flex flex-wrap items-center gap-x-1.5">
                                <span className="font-medium text-fg">{r.author.name}</span>
                                <span className={r.verdict === 'approve' ? 'text-success' : 'text-warning'}>
                                    {r.verdict === 'approve' ? t('review.approved') : t('review.askedForChanges')}
                                </span>
                                <span className="text-subtle tabular-nums">
                                    {t('review.versionShort', { version: r.version })}
                                </span>
                                <span className="text-subtle" title={formatDate(r.created_at)}>
                                    {timeAgo(r.created_at)}
                                </span>
                            </p>
                            {r.verdict === 'approve' && !r.counts && r.version === review.version && (
                                <p className="text-subtle">{t('review.doesNotCount')}</p>
                            )}
                            {r.body && <p className="whitespace-pre-wrap text-muted">{r.body}</p>}
                            {mine(r) && (
                                <button
                                    type="button"
                                    onClick={() => withdraw(r.id)}
                                    disabled={busy}
                                    className="inline-flex items-center gap-1 rounded text-subtle underline-offset-2 hover:text-fg hover:underline"
                                >
                                    <Undo2 className="size-3" aria-hidden />
                                    {t('review.withdraw')}
                                </button>
                            )}
                        </li>
                    ))}
                </ul>
            )}
        </div>
    );
}

// RequestChangesDialog asks what should change, and sends it as a review
// of version, the latest save, to url, the document's admin URL.
export function RequestChangesDialog({
    open,
    onClose,
    url,
    version,
}: {
    open: boolean;
    onClose: () => void;
    url: string;
    version: number;
}) {
    const { flash } = usePage<SharedProps>().props;
    const error = flash.error;
    const [busy, setBusy] = useState(false);
    const onSend = (body: string, done: () => void) =>
        router.post(
            `${url}/reviews`,
            { verdict: 'request_changes', body, _version: version },
            {
                preserveScroll: true,
                onStart: () => setBusy(true),
                onFinish: () => setBusy(false),
                onSuccess: done,
            },
        );
    const id = useId();
    const [body, setBody] = useState('');
    const [problem, setProblem] = useState('');
    function submit(e: FormEvent) {
        e.preventDefault();
        // The rail sits inside the editor's form: this form's submit is not
        // the editor's save.
        e.stopPropagation();
        if (body.trim() === '') {
            setProblem(t('review.changesRequired'));
            return;
        }
        onSend(body.trim(), () => {
            setBody('');
            setProblem('');
            onClose();
        });
    }
    return (
        <Dialog open={open} onClose={onClose} title={t('review.requestChangesTitle')}>
            <form onSubmit={submit} noValidate>
                <div className="space-y-3 p-5">
                    <h2 className="text-[15px] font-semibold">{t('review.requestChangesTitle')}</h2>
                    <p className="text-[13px] text-muted">{t('review.requestChangesIntro')}</p>
                    <label htmlFor={id} className="block text-[13px] font-medium">
                        {t('review.whatShouldChange')}
                    </label>
                    <textarea
                        id={id}
                        rows={4}
                        value={body}
                        maxLength={5000}
                        onChange={(e) => setBody(e.target.value)}
                        aria-invalid={problem ? true : undefined}
                        aria-describedby={problem ? `${id}-error` : undefined}
                        className={`${inputClass} h-auto py-2`}
                        autoFocus
                    />
                    {(problem || error) && (
                        <p id={`${id}-error`} className="text-[12px] text-danger">
                            {problem || error}
                        </p>
                    )}
                </div>
                <div className="flex justify-end gap-2 border-t border-line bg-raised px-5 py-3">
                    <Button tone="secondary" onClick={onClose}>
                        {t('common.cancel')}
                    </Button>
                    <Button type="submit" disabled={busy}>
                        {t('review.sendRequest')}
                    </Button>
                </div>
            </form>
        </Dialog>
    );
}

// BypassDialog asks a full-access role why a save that is not approved is
// published anyway. The reason is kept with the change and shown in
// Activity.
export function BypassDialog({
    open,
    onClose,
    onPublish,
    workflow,
    busy,
}: {
    open: boolean;
    onClose: () => void;
    onPublish: (reason: string) => void;
    workflow: string;
    busy: boolean;
}) {
    const id = useId();
    const [reason, setReason] = useState('');
    const [problem, setProblem] = useState('');
    function submit(e: FormEvent) {
        e.preventDefault();
        // The rail sits inside the editor's form: this form's submit is not
        // the editor's save.
        e.stopPropagation();
        if (reason.trim() === '') {
            setProblem(t('review.bypassRequired'));
            return;
        }
        setProblem('');
        onPublish(reason.trim());
    }
    return (
        <Dialog open={open} onClose={onClose} title={t('review.bypassTitle')}>
            <form onSubmit={submit} noValidate>
                <div className="space-y-3 p-5">
                    <h2 className="text-[15px] font-semibold">{t('review.bypassTitle')}</h2>
                    <p className="text-[13px] text-muted">{t('review.bypassIntro', { workflow })}</p>
                    <label htmlFor={id} className="block text-[13px] font-medium">
                        {t('review.bypassReason')}
                    </label>
                    <textarea
                        id={id}
                        rows={3}
                        value={reason}
                        maxLength={500}
                        onChange={(e) => setReason(e.target.value)}
                        aria-invalid={problem ? true : undefined}
                        aria-describedby={`${id}-help${problem ? ` ${id}-error` : ''}`}
                        className={`${inputClass} h-auto py-2`}
                        autoFocus
                    />
                    <p id={`${id}-help`} className="text-[12px] text-subtle">
                        {t('review.bypassHelp')}
                    </p>
                    {problem && (
                        <p id={`${id}-error`} className="text-[12px] text-danger">
                            {problem}
                        </p>
                    )}
                </div>
                <div className="flex justify-end gap-2 border-t border-line bg-raised px-5 py-3">
                    <Button tone="secondary" onClick={onClose}>
                        {t('common.cancel')}
                    </Button>
                    <Button type="submit" tone="danger" disabled={busy}>
                        {t('review.bypassPublish')}
                    </Button>
                </div>
            </form>
        </Dialog>
    );
}

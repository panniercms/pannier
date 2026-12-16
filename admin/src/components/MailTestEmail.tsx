import { CircleCheck, CircleX, Send } from 'lucide-react';
import { useState, type FormEvent } from 'react';

import { Section } from '@/components/MailConnection';
import { Badge, Button, Field, describedBy, inputClass } from '@/components/ui';
import { formatDate } from '@/lib/format';
import { t, type MessageKey } from '@/lib/i18n';
import { xsrfToken } from '@/lib/media';
import { usePaths } from '@/lib/paths';
import type { MailTestResult, MailTestStep } from '@/types';

// TestEmail sends a short email with the form's values, saved or not, and
// shows each step of what happened.
export function TestEmail({
    me,
    managed,
    settings,
    backup = false,
}: {
    me: string;
    managed: boolean;
    settings: Record<string, unknown>;
    // backup sends through the backup connection.
    backup?: boolean;
}) {
    const paths = usePaths();
    const [to, setTo] = useState(me);
    const [sending, setSending] = useState(false);
    const [result, setResult] = useState<MailTestResult | null>(null);
    const [problem, setProblem] = useState('');
    const [sentTo, setSentTo] = useState('');

    async function send(e: FormEvent) {
        e.preventDefault();
        setSending(true);
        setResult(null);
        setProblem('');
        try {
            const response = await fetch(`${paths.mail}/test`, {
                method: 'POST',
                headers: {
                    Accept: 'application/json',
                    'Content-Type': 'application/json',
                    'X-XSRF-TOKEN': xsrfToken(),
                },
                body: JSON.stringify({
                    to,
                    settings: managed ? { ...settings, port: Number(settings.port) || 0 } : null,
                    backup,
                }),
            });
            const body = (await response.json().catch(() => ({}))) as {
                message?: string;
                errors?: Record<string, string[]>;
            } & Partial<MailTestResult>;
            if (!response.ok) {
                const first = body.errors ? Object.values(body.errors)[0]?.[0] : undefined;
                setProblem(first ?? body.message ?? t('mail.test.failedRequest'));
                return;
            }
            setSentTo(to);
            setResult(body as MailTestResult);
        } catch {
            setProblem(t('mail.test.failedRequest'));
        } finally {
            setSending(false);
        }
    }

    return (
        <Section
            title={backup ? t('mail.backup.testTitle') : t('mail.test.title')}
            intro={backup ? t('mail.backup.testIntro') : managed ? t('mail.test.intro') : t('mail.test.introCode')}
        >
            <form onSubmit={send} noValidate className="grid gap-3 sm:grid-cols-[1fr_auto] sm:items-start">
                <Field id="mail-test-to" label={t('mail.test.to')} error={problem}>
                    <input
                        id="mail-test-to"
                        type="email"
                        autoComplete="email"
                        className={inputClass}
                        value={to}
                        aria-invalid={problem ? true : undefined}
                        aria-describedby={describedBy('mail-test-to', undefined, problem)}
                        onChange={(e) => setTo(e.target.value)}
                    />
                </Field>
                <Button type="submit" className="h-[34px] sm:mt-[25px]" disabled={sending || to.trim() === ''}>
                    <Send className="size-4" aria-hidden /> {t('mail.test.send')}
                </Button>
            </form>
            <div aria-live="polite">
                {sending && <ResultSkeleton />}
                {result && <TestOutcome result={result} to={sentTo} />}
            </div>
        </Section>
    );
}

// ResultSkeleton holds the place of the steps while the test runs (up to
// 15 seconds).
function ResultSkeleton() {
    return (
        <div className="space-y-2.5" aria-busy="true">
            <span className="sr-only">{t('mail.test.sending')}</span>
            {[72, 56, 64].map((w) => (
                <div key={w} className="flex items-center gap-2.5">
                    <span className="size-4 shrink-0 animate-pulse rounded-full bg-hover" />
                    <span className="h-3.5 animate-pulse rounded bg-hover" style={{ width: `${w}%` }} />
                </div>
            ))}
        </div>
    );
}

function TestOutcome({ result, to }: { result: MailTestResult; to: string }) {
    return (
        <div className="space-y-3 text-[13px]">
            {result.steps.length > 0 && (
                <ul className="space-y-1.5">
                    {result.steps.map((step, i) => (
                        <li key={i} className="flex items-start gap-2.5">
                            {step.ok ? (
                                <CircleCheck
                                    className="mt-px size-4 shrink-0 text-success"
                                    aria-label={t('mail.test.ok')}
                                />
                            ) : (
                                <CircleX
                                    className="mt-px size-4 shrink-0 text-danger"
                                    aria-label={t('mail.test.failed')}
                                />
                            )}
                            <span className="min-w-0">
                                {stepText(step)}
                                {!step.ok && step.reply && (
                                    <code className="mt-0.5 block font-mono text-[12px] break-words text-muted">
                                        {[step.code || '', step.enhanced ?? '', step.reply].filter(Boolean).join(' ')}
                                    </code>
                                )}
                            </span>
                        </li>
                    ))}
                </ul>
            )}
            {result.status ? (
                <p>{t('mail.test.api', { status: result.status, message: result.message ?? '' })}</p>
            ) : null}
            {result.ok ? (
                <p className="flex items-center gap-2 font-medium text-success">
                    <CircleCheck className="size-4" aria-hidden /> {t('mail.test.sent', { to })}
                </p>
            ) : (
                <div className="space-y-1 rounded-lg bg-danger-soft p-3">
                    <p className="font-medium text-danger">{t('mail.test.notSent')}</p>
                    <p>{t(`mail.advice.${result.advice || 'other'}` as MessageKey)}</p>
                </div>
            )}
            {result.conversation.length > 0 && (
                <details className="group">
                    <summary className="cursor-pointer text-[13px] font-medium text-accent-text">
                        {t('mail.test.conversation')}
                    </summary>
                    <p className="mt-1.5 text-[12px] text-muted">{t('mail.test.conversationNote')}</p>
                    <pre className="mt-1.5 max-h-80 overflow-auto rounded-md bg-raised p-3 font-mono text-[12px] leading-relaxed ring-1 ring-line">
                        {result.conversation.map((l, i) => (
                            <span key={i} className={l.client ? 'text-fg' : 'text-muted'}>
                                {/* i18n-ignore: the sides of an SMTP conversation */}
                                {l.client ? 'C: ' : 'S: '}
                                {l.text}
                                {'\n'}
                            </span>
                        ))}
                    </pre>
                </details>
            )}
            {!result.ok && result.mailer !== 'pannier' && result.error && <Badge tone="danger">{result.error}</Badge>}
        </div>
    );
}

function stepText(step: MailTestStep): string {
    if (!step.ok) {
        switch (step.stage) {
            case 'connect':
                return t('mail.step.connectFailed');
            case 'tls':
                return t('mail.step.tlsFailed');
            case 'auth':
                return t('mail.step.authFailed');
            case 'from':
                return t('mail.step.fromFailed');
            case 'rcpt':
                return step.refused?.length
                    ? t('mail.step.rcptRefused', { addresses: step.refused.join(', ') })
                    : t('mail.step.rcptFailed');
            default:
                return t('mail.step.dataFailed');
        }
    }
    switch (step.stage) {
        case 'connect':
            return t('mail.step.connect', { host: step.host ?? '', address: step.address ?? '' });
        case 'tls':
            return step.certExpires
                ? t('mail.step.tls', { version: step.tlsVersion ?? '', date: formatDate(step.certExpires) })
                : t('mail.step.tlsNoDate', { version: step.tlsVersion ?? '' });
        case 'auth':
            return t('mail.step.auth', { username: step.username ?? '', mechanism: step.mechanism ?? '' });
        case 'from':
            return t('mail.step.from');
        case 'rcpt':
            return t('mail.step.rcpt');
        default:
            return t('mail.step.data', { size: step.size ?? 0 });
    }
}

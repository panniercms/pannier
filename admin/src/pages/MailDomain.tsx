import { Head, useForm, usePage } from '@inertiajs/react';
import { CircleCheck, CircleX, Info, RefreshCw, TriangleAlert } from 'lucide-react';
import { useCallback, useEffect, useState, type FormEvent } from 'react';

import { Section } from '@/components/MailConnection';
import { MailTabs } from '@/components/MailTabs';
import Studio from '@/components/Studio';
import { Button, describedBy, Field, inputClass, Page, readingColumn } from '@/components/ui';
import { t } from '@/lib/i18n';
import { xsrfToken } from '@/lib/media';
import { usePaths } from '@/lib/paths';
import type { MailDomainCheck, MailDomainPage, MailDomainReport, Permission, SharedProps } from '@/types';

interface Props {
    domain: MailDomainPage;
    openAlerts: number;
    can: { update: Permission };
}

// MailDomain is the Domain check tab (ADR 0035, section 6): the From
// domain's SPF, DKIM and DMARC records, read by this server's own resolver
// and sent to no one else. The check runs when the page opens and again on
// request; each result is a sentence and the record as found.
export default function MailDomain({ domain, openAlerts, can }: Props) {
    const { pannier } = usePage<SharedProps>().props;
    const paths = usePaths();
    const [report, setReport] = useState<MailDomainReport | null>(null);
    const [checking, setChecking] = useState(false);
    const [problem, setProblem] = useState('');
    const form = useForm('put', `${paths.mail}/domain`, { dkim_selector: domain.selector });
    const editable = domain.managed && can.update.allowed;

    const check = useCallback(async () => {
        setChecking(true);
        setProblem('');
        try {
            const response = await fetch(`${paths.mail}/domain/check`, {
                method: 'POST',
                headers: { Accept: 'application/json', 'X-XSRF-TOKEN': xsrfToken() },
            });
            const body = (await response.json().catch(() => ({}))) as Partial<MailDomainReport> & {
                message?: string;
            };
            if (!response.ok) {
                setProblem(body.message ?? t('mail.domain.failedRequest'));
                return;
            }
            setReport(body as MailDomainReport);
        } catch {
            setProblem(t('mail.domain.failedRequest'));
        } finally {
            setChecking(false);
        }
    }, [paths.mail]);

    useEffect(() => {
        if (domain.domain !== '') {
            void check();
        }
    }, [check, domain.domain, domain.selector]);

    function saveSelector(e: FormEvent) {
        e.preventDefault();
        form.submit({ preserveScroll: true });
    }

    const selectorHelp = domain.providerSelector
        ? t('mail.domain.selectorProvider', { selector: domain.providerSelector })
        : t('mail.domain.selectorHelp');

    return (
        <Page width="wide" title={t('mail.title')} description={t('mail.domain.intro')}>
            <Head title={t('app.pageTitle', { title: t('mail.domain.title'), site: pannier.name })} />
            <div className="space-y-4">
                <MailTabs current="domain" alerts={openAlerts} />
                <div className={readingColumn}>
                    {domain.domain === '' ? (
                        <div
                            role="status"
                            className="flex items-start gap-2.5 rounded-xl bg-warning-soft p-3.5 text-[13px]"
                        >
                            <TriangleAlert className="mt-px size-4 shrink-0 text-warning" aria-hidden />
                            <span>{t('mail.domain.noDomain')}</span>
                        </div>
                    ) : (
                        <Section
                            title={t('mail.domain.resultsTitle', { domain: domain.domain })}
                            intro={t('mail.domain.note')}
                        >
                            <div aria-live="polite" aria-busy={checking} className="space-y-3">
                                {checking && !report && <span className="sr-only">{t('mail.domain.checking')}</span>}
                                {problem && <p className="text-[13px] text-danger">{problem}</p>}
                                {report && (
                                    <ul className="space-y-3">
                                        {report.checks.map((c) => (
                                            <CheckRow key={c.check} check={c} />
                                        ))}
                                    </ul>
                                )}
                            </div>
                            <div className="flex justify-end">
                                <Button tone="secondary" disabled={checking} onClick={() => void check()}>
                                    <RefreshCw className={`size-4 ${checking ? 'animate-spin' : ''}`} aria-hidden />
                                    {t('mail.domain.checkAgain')}
                                </Button>
                            </div>
                        </Section>
                    )}
                    <Section title={t('mail.domain.selectorTitle')}>
                        <form
                            onSubmit={saveSelector}
                            noValidate
                            className="grid gap-3 sm:grid-cols-[1fr_auto] sm:items-start"
                        >
                            <Field
                                id="mail-dkim-selector"
                                label={t('mail.domain.selector')}
                                help={selectorHelp}
                                error={form.errors.dkim_selector}
                            >
                                <input
                                    id="mail-dkim-selector"
                                    type="text"
                                    autoComplete="off"
                                    spellCheck={false}
                                    className={inputClass}
                                    value={form.data.dkim_selector}
                                    // i18n-ignore: an example DKIM selector
                                    placeholder={domain.providerSelector || 's1'}
                                    disabled={!editable}
                                    aria-invalid={form.errors.dkim_selector ? true : undefined}
                                    aria-describedby={describedBy(
                                        'mail-dkim-selector',
                                        selectorHelp,
                                        form.errors.dkim_selector,
                                    )}
                                    onChange={(e) => form.setData('dkim_selector', e.target.value)}
                                />
                            </Field>
                            {editable && (
                                <Button
                                    type="submit"
                                    className="h-[34px] sm:mt-[25px]"
                                    disabled={form.processing || !form.isDirty}
                                >
                                    {t('common.save')}
                                </Button>
                            )}
                        </form>
                    </Section>
                </div>
            </div>
        </Page>
    );
}

MailDomain.layout = (page: React.ReactNode) => <Studio>{page}</Studio>;

const checkNames = {
    spf: 'mail.domain.spf',
    dkim: 'mail.domain.dkim',
    dmarc: 'mail.domain.dmarc',
} as const;

// CheckRow is one record's result: its status as an icon with a label, the
// sentence, and the record as found.
function CheckRow({ check }: { check: MailDomainCheck }) {
    const icon = {
        ok: (
            <CircleCheck
                className="mt-px size-4 shrink-0 text-success"
                role="img"
                aria-label={t('mail.domain.status.ok')}
            />
        ),
        warn: (
            <TriangleAlert
                className="mt-px size-4 shrink-0 text-warning"
                role="img"
                aria-label={t('mail.domain.status.warn')}
            />
        ),
        fail: (
            <CircleX
                className="mt-px size-4 shrink-0 text-danger"
                role="img"
                aria-label={t('mail.domain.status.fail')}
            />
        ),
        info: (
            <Info className="mt-px size-4 shrink-0 text-muted" role="img" aria-label={t('mail.domain.status.info')} />
        ),
    }[check.status];
    return (
        <li className="flex items-start gap-2.5 text-[13px]" data-check={check.check}>
            {icon}
            <div className="min-w-0 flex-1 space-y-1">
                <p>
                    <span className="font-medium">{t(checkNames[check.check])}</span> {check.text}
                </p>
                {check.name && (
                    <p className="text-[12px] text-muted">{t('mail.domain.readAt', { name: check.name })}</p>
                )}
                {check.records.map((r, i) => (
                    <code
                        key={i}
                        className="block rounded-md bg-raised px-2 py-1 font-mono text-[12px] break-all ring-1 ring-line"
                    >
                        {r}
                    </code>
                ))}
            </div>
        </li>
    );
}

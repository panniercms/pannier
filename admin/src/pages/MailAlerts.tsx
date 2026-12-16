import { Head, useForm, usePage } from '@inertiajs/react';
import { BellRing, CircleCheck } from 'lucide-react';
import type { FormEvent } from 'react';

import { Section } from '@/components/MailConnection';
import { MailTabs } from '@/components/MailTabs';
import Studio from '@/components/Studio';
import { Badge, Button, describedBy, Field, inputClass, Page, readingColumn } from '@/components/ui';
import { formatDate } from '@/lib/format';
import { t, type MessageKey } from '@/lib/i18n';
import { usePaths } from '@/lib/paths';
import type { MailAlertState, MailAlertsPage, Permission, SharedProps } from '@/types';

interface Props {
    alerts: MailAlertsPage;
    openAlerts: number;
    can: { update: Permission };
}

// MailAlerts is the Alerts tab (ADR 0035, section 6). Alerts always show in
// the admin; by email they go only through the other connection, so an
// alert about the main connection needs a backup; and to a Slack-style
// webhook. The page shows each cause's state, who else gets alert emails,
// and whether a webhook is saved (never its address, which holds a token).
export default function MailAlerts({ alerts, openAlerts, can }: Props) {
    const { pannier } = usePage<SharedProps>().props;
    const paths = usePaths();
    const editable = alerts.managed && can.update.allowed;
    const form = useForm('put', `${paths.mail}/alerts`, {
        alert_to: alerts.to,
        alerts_on: alerts.alertsOn,
        alert_webhook: '',
        remove_webhook: false,
    });

    function submit(e: FormEvent) {
        e.preventDefault();
        form.submit({
            preserveScroll: true,
            onSuccess: () => form.setData((d) => ({ ...d, alert_webhook: '', remove_webhook: false })),
        });
    }

    const saved = (alerts.webhook === 'set' || alerts.webhook === 'previous_key') && !form.data.remove_webhook;
    let webhookHelp = t('mail.alerts.webhookHelp');
    if (saved) {
        webhookHelp = t('mail.alerts.webhookSaved');
    } else if (alerts.webhook === 'unreadable') {
        webhookHelp = t('mail.alerts.webhookUnreadable');
    }
    const toHelp = t('mail.alerts.toHelp', { count: alerts.max });
    const emailNote = alerts.backupSetUp ? t('mail.alerts.emailWithBackup') : t('mail.alerts.emailWithoutBackup');

    return (
        <Page width="wide" title={t('mail.title')} description={t('mail.alerts.intro')}>
            <Head title={t('app.pageTitle', { title: t('mail.alerts.title'), site: pannier.name })} />
            <div className="space-y-4">
                <MailTabs current="alerts" alerts={openAlerts} />
                <div className={readingColumn}>
                    <AlertStates alerts={alerts} />
                    <form onSubmit={submit} noValidate className="space-y-4">
                        <Section title={t('mail.alerts.email')} intro={emailNote}>
                            <label className="flex items-start gap-2.5 text-[13px]">
                                <input
                                    type="checkbox"
                                    className="mt-0.5 size-4 accent-[var(--color-accent)]"
                                    checked={form.data.alerts_on}
                                    disabled={!editable}
                                    onChange={(e) => form.setData('alerts_on', e.target.checked)}
                                />
                                <span>
                                    <span className="block font-medium">{t('mail.alerts.emailOn')}</span>
                                    <span className="block text-muted">{t('mail.alerts.emailOnHelp')}</span>
                                </span>
                            </label>
                            <Field
                                id="mail-alert-to"
                                label={t('mail.alerts.to')}
                                help={toHelp}
                                error={form.errors.alert_to}
                            >
                                <textarea
                                    id="mail-alert-to"
                                    rows={3}
                                    spellCheck={false}
                                    autoComplete="off"
                                    className={`${inputClass} h-auto py-2`}
                                    value={form.data.alert_to}
                                    disabled={!editable}
                                    // i18n-ignore: an example address
                                    placeholder="ops@example.com"
                                    aria-invalid={form.errors.alert_to ? true : undefined}
                                    aria-describedby={describedBy('mail-alert-to', toHelp, form.errors.alert_to)}
                                    onChange={(e) => form.setData('alert_to', e.target.value)}
                                />
                            </Field>
                        </Section>
                        <Section title={t('mail.alerts.webhook')} intro={t('mail.alerts.webhookIntro')}>
                            <Field
                                id="mail-alert-webhook"
                                label={t('mail.alerts.webhookURL')}
                                help={webhookHelp}
                                error={form.errors.alert_webhook}
                            >
                                <div className="flex gap-2">
                                    <input
                                        id="mail-alert-webhook"
                                        type="password"
                                        autoComplete="off"
                                        spellCheck={false}
                                        className={inputClass}
                                        value={form.data.alert_webhook}
                                        placeholder={saved ? t('mail.secret.keep') : ''}
                                        disabled={!editable}
                                        aria-invalid={form.errors.alert_webhook ? true : undefined}
                                        aria-describedby={describedBy(
                                            'mail-alert-webhook',
                                            webhookHelp,
                                            form.errors.alert_webhook,
                                        )}
                                        onChange={(e) =>
                                            form.setData((d) => ({
                                                ...d,
                                                alert_webhook: e.target.value,
                                                remove_webhook: false,
                                            }))
                                        }
                                    />
                                    {editable && saved && (
                                        <Button
                                            tone="secondary"
                                            onClick={() =>
                                                form.setData((d) => ({ ...d, alert_webhook: '', remove_webhook: true }))
                                            }
                                        >
                                            {t('mail.secret.remove')}
                                        </Button>
                                    )}
                                </div>
                                {form.data.remove_webhook && (
                                    <p className="text-[13px] text-warning">{t('mail.alerts.webhookRemoving')}</p>
                                )}
                            </Field>
                        </Section>
                        {editable && (
                            <div className="flex justify-end">
                                <Button type="submit" disabled={form.processing || !form.isDirty}>
                                    {t('common.save')}
                                </Button>
                            </div>
                        )}
                    </form>
                </div>
            </div>
        </Page>
    );
}

MailAlerts.layout = (page: React.ReactNode) => <Studio>{page}</Studio>;

// AlertStates lists the causes with an open alert first, then the ones that
// were resolved, or says that nothing has gone wrong.
function AlertStates({ alerts }: { alerts: MailAlertsPage }) {
    const states = [...alerts.states].sort(
        (a, b) => Number(b.open) - Number(a.open) || alerts.causes.indexOf(a.cause) - alerts.causes.indexOf(b.cause),
    );
    if (states.length === 0) {
        return (
            <div role="status" className="flex items-start gap-2.5 rounded-xl bg-surface p-3.5 text-[13px] shadow-card">
                <CircleCheck className="mt-px size-4 shrink-0 text-success" aria-hidden />
                <span>{t('mail.alerts.none')}</span>
            </div>
        );
    }
    return (
        <Section title={t('mail.alerts.stateTitle')}>
            <ul className="divide-y divide-line">
                {states.map((s) => (
                    <AlertRow key={s.cause} state={s} />
                ))}
            </ul>
        </Section>
    );
}

function AlertRow({ state }: { state: MailAlertState }) {
    const label = t(`mail.alerts.cause.${state.cause}` as MessageKey);
    return (
        <li className="flex items-start gap-2.5 py-2.5 text-[13px] first:pt-0 last:pb-0">
            <BellRing className={`mt-px size-4 shrink-0 ${state.open ? 'text-danger' : 'text-subtle'}`} aria-hidden />
            <div className="min-w-0 flex-1 space-y-0.5">
                <p className="flex flex-wrap items-center gap-2 font-medium">
                    {label}
                    {state.open ? (
                        <Badge tone="danger">{t('mail.alerts.open')}</Badge>
                    ) : (
                        <Badge tone="success">{t('mail.alerts.resolved')}</Badge>
                    )}
                </p>
                <p className="text-muted">
                    {state.open
                        ? t('mail.alerts.openSince', {
                              when: formatDate(state.openedAt),
                              count: state.total,
                              last: formatDate(state.alertedAt),
                          })
                        : t('mail.alerts.resolvedAt', { when: formatDate(state.resolvedAt) })}
                </p>
            </div>
        </li>
    );
}

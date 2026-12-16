import { Head, usePage } from '@inertiajs/react';
import { CircleCheck, TriangleAlert } from 'lucide-react';
import type { FormEvent } from 'react';

import {
    Connection,
    LockMark,
    Section,
    TextField,
    defaultPort,
    kindLabel,
    lockedHint,
    useMailForm,
    type MailForm,
} from '@/components/MailConnection';
import { MailTabs } from '@/components/MailTabs';
import { TestEmail } from '@/components/MailTestEmail';
import Studio from '@/components/Studio';
import { Button, Page, readingColumn } from '@/components/ui';
import { formatDate } from '@/lib/format';
import { t } from '@/lib/i18n';
import { usePaths } from '@/lib/paths';
import type { MailPage, Permission, SharedProps } from '@/types';

interface Props {
    mail: MailPage;
    // How many alerts are open, for the Alerts tab.
    openAlerts: number;
    // The signed-in user's address, where the test email goes by default.
    me: string;
    can: { update: Permission };
}

// Mail is where a site owner sets up how the site sends email (ADR 0035):
// the connection (SMTP or Resend), the sender, and a test email that says
// step by step what happened. Fields set in the server's environment are
// locked and say which variable sets them. Secrets never come to the page:
// it knows only whether one is saved, when and by whom.
export default function Mail({ mail, openAlerts, me, can }: Props) {
    const { pannier } = usePage<SharedProps>().props;
    const paths = usePaths();
    const editable = mail.managed && can.update.allowed;
    const form = useMailForm(paths.mail, mail.settings);

    function submit(e: FormEvent) {
        e.preventDefault();
        form.transform((data) => ({ ...data, port: Number(data.port) || 0 }));
        form.submit({
            preserveScroll: true,
            onSuccess: () => form.setData((d) => ({ ...d, secret: '', remove_secret: false })),
        });
    }

    return (
        <Page width="wide" title={t('mail.title')} description={t('mail.intro')}>
            <Head title={t('app.pageTitle', { title: t('mail.title'), site: pannier.name })} />
            <div className="space-y-4">
                <MailTabs current="settings" alerts={openAlerts} />
                <div className={readingColumn}>
                    <Status mail={mail} />
                    {mail.managed ? (
                        <form onSubmit={submit} noValidate className="space-y-4">
                            <Connection mail={mail} form={form} editable={editable} />
                            <Sender mail={mail} form={form} editable={editable} />
                            {editable && (
                                <div className="flex items-center justify-end gap-3">
                                    {mail.updatedAt && (
                                        <span className="text-[12px] text-muted">
                                            {t('mail.savedBy', {
                                                when: formatDate(mail.updatedAt),
                                                name: mail.updatedBy,
                                            })}
                                        </span>
                                    )}
                                    <Button type="submit" disabled={form.processing || !form.isDirty}>
                                        {t('common.save')}
                                    </Button>
                                </div>
                            )}
                        </form>
                    ) : null}
                    {can.update.allowed && <TestEmail me={me} managed={mail.managed} settings={form.data} />}
                </div>
            </div>
        </Page>
    );
}

Mail.layout = (page: React.ReactNode) => <Studio>{page}</Studio>;

// logMailers are the mailers that deliver nothing: Laravel Go's log
// mailer, and the array mailer some test setups use.
const logMailers = new Set(['log', 'array']);

// Status says in one sentence how the site sends email now.
function Status({ mail }: { mail: MailPage }) {
    let tone: 'ok' | 'warning' = 'ok';
    let text: string;
    const s = mail.settings;
    const from = s.from_address ? (s.from_name ? `${s.from_name} <${s.from_address}>` : s.from_address) : '';
    if (!mail.managed && logMailers.has(mail.mailer)) {
        // Written to the log or kept in memory: nobody receives anything,
        // whatever a send says.
        tone = 'warning';
        text = t('mail.status.logMailer', { mailer: mail.mailer });
    } else if (!mail.managed) {
        text = t('mail.status.code', { mailer: mail.mailer });
    } else if (mail.secret.state === 'unreadable') {
        tone = 'warning';
        text = t('mail.status.unreadable');
    } else if (!mail.setUp) {
        tone = 'warning';
        text = s.kind ? t('mail.status.incomplete') : mail.local ? t('mail.status.local') : t('mail.status.none');
    } else if (s.kind === 'smtp') {
        text = t('mail.status.smtp', { host: s.host, port: s.port || defaultPort(s.encryption), from });
    } else if (s.kind === 'app') {
        text = t('mail.status.app', { mailer: s.mailer, from });
    } else {
        text = t('mail.status.provider', { provider: kindLabel(s.kind), from });
    }
    if (mail.lastSent) {
        text = `${text} ${t('mail.status.lastSent', { when: formatDate(mail.lastSent) })}`;
    }
    if (mail.backupSetUp && mail.setUp) {
        text = `${text} ${t('mail.status.backup')}`;
    }
    if (mail.recentFailures > 0) {
        tone = 'warning';
        text = `${text} ${t('mail.status.failures', { count: mail.recentFailures })}`;
    }
    return (
        <div
            role="status"
            className={`flex items-start gap-2.5 rounded-xl p-3.5 text-[13px] ${tone === 'warning' ? 'bg-warning-soft' : 'bg-surface shadow-card'}`}
        >
            {tone === 'warning' ? (
                <TriangleAlert className="mt-px size-4 shrink-0 text-warning" aria-hidden />
            ) : (
                <CircleCheck className="mt-px size-4 shrink-0 text-success" aria-hidden />
            )}
            <span>{text}</span>
        </div>
    );
}

function Sender({ mail, form, editable }: { mail: MailPage; form: MailForm; editable: boolean }) {
    const force = lockedHint(mail, 'force_from');
    return (
        <Section title={t('mail.sender')} intro={t('mail.senderIntro')}>
            <div className="grid gap-5 sm:grid-cols-2">
                <TextField
                    mail={mail}
                    form={form}
                    editable={editable}
                    field="from_address"
                    type="email"
                    label={t('mail.field.from_address')}
                    // i18n-ignore: an example address
                    placeholder="hello@example.com"
                />
                <TextField
                    mail={mail}
                    form={form}
                    editable={editable}
                    field="from_name"
                    label={t('mail.field.from_name')}
                />
            </div>
            <label className="flex items-start gap-2.5 text-[13px]">
                <input
                    type="checkbox"
                    className="mt-0.5 size-4 accent-[var(--color-accent)]"
                    checked={form.data.force_from}
                    disabled={!editable || force.locked}
                    onChange={(e) => form.setData('force_from', e.target.checked)}
                />
                <span>
                    <span className="flex items-center gap-1 font-medium">
                        {t('mail.field.force_from')} <LockMark locked={force.locked} />
                    </span>
                    <span className="block text-muted">{force.help ?? t('mail.forceFromHelp')}</span>
                </span>
            </label>
            <TextField
                mail={mail}
                form={form}
                editable={editable}
                field="reply_to"
                type="email"
                label={t('mail.field.reply_to')}
                help={t('mail.replyToHelp')}
            />
        </Section>
    );
}

import { Head, usePage } from '@inertiajs/react';
import { CircleCheck, TriangleAlert } from 'lucide-react';
import type { FormEvent } from 'react';

import { Connection, useMailForm } from '@/components/MailConnection';
import { MailTabs } from '@/components/MailTabs';
import { TestEmail } from '@/components/MailTestEmail';
import Studio from '@/components/Studio';
import { Button, Page, readingColumn } from '@/components/ui';
import { t } from '@/lib/i18n';
import { usePaths } from '@/lib/paths';
import type { MailBackupPage, Permission, SharedProps } from '@/types';

interface Props {
    backup: MailBackupPage;
    openAlerts: number;
    // The signed-in user's address, where the test email goes by default.
    me: string;
    can: { update: Permission };
}

// MailBackup is the Backup connection tab (ADR 0035, phase 3): a second
// connection the site tries when the main one fails, so a mail server down
// for maintenance does not stop the site's email. Its fields are the main
// connection's; none is set by the environment. Secrets never come to the
// page.
export default function MailBackup({ backup, openAlerts, me, can }: Props) {
    const { pannier } = usePage<SharedProps>().props;
    const paths = usePaths();
    const editable = backup.managed && can.update.allowed;
    const form = useMailForm(`${paths.mail}/backup`, {
        ...backup.settings,
        from_address: '',
        from_name: '',
        force_from: true,
        reply_to: '',
    });

    function submit(e: FormEvent) {
        e.preventDefault();
        form.transform((data) => ({ ...data, port: Number(data.port) || 0 }));
        form.submit({
            preserveScroll: true,
            onSuccess: () => form.setData((d) => ({ ...d, secret: '', remove_secret: false })),
        });
    }

    return (
        <Page width="wide" title={t('mail.title')} description={t('mail.backup.intro')}>
            <Head title={t('app.pageTitle', { title: t('mail.backup.title'), site: pannier.name })} />
            <div className="space-y-4">
                <MailTabs current="backup" alerts={openAlerts} />
                <div className={readingColumn}>
                    <BackupStatus backup={backup} />
                    {backup.managed && (
                        <form onSubmit={submit} noValidate className="space-y-4">
                            <Connection mail={backup} form={form} editable={editable} />
                            {editable && (
                                <div className="flex justify-end">
                                    <Button type="submit" disabled={form.processing || !form.isDirty}>
                                        {t('common.save')}
                                    </Button>
                                </div>
                            )}
                        </form>
                    )}
                    {editable && backup.primary !== '' && <TestEmail me={me} managed settings={form.data} backup />}
                </div>
            </div>
        </Page>
    );
}

MailBackup.layout = (page: React.ReactNode) => <Studio>{page}</Studio>;

// BackupStatus says in one sentence whether the backup can take over.
function BackupStatus({ backup }: { backup: MailBackupPage }) {
    let warning = true;
    let text: string;
    if (!backup.managed) {
        text = t('mail.backup.status.code');
    } else if (backup.primary === '') {
        text = t('mail.backup.status.noPrimary');
    } else if (backup.settings.kind === '') {
        warning = false;
        text = t('mail.backup.status.none');
    } else if (backup.secret.state === 'unreadable') {
        text = t('mail.backup.status.unreadable');
    } else if (!backup.setUp) {
        text = t('mail.backup.status.incomplete');
    } else {
        warning = false;
        text = t('mail.backup.status.ready');
    }
    return (
        <div
            role="status"
            className={`flex items-start gap-2.5 rounded-xl p-3.5 text-[13px] ${warning ? 'bg-warning-soft' : 'bg-surface shadow-card'}`}
        >
            {warning ? (
                <TriangleAlert className="mt-px size-4 shrink-0 text-warning" aria-hidden />
            ) : (
                <CircleCheck className="mt-px size-4 shrink-0 text-success" aria-hidden />
            )}
            <span>{text}</span>
        </div>
    );
}

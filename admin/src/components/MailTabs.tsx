import { Link, usePage } from '@inertiajs/react';

import { t } from '@/lib/i18n';
import type { SharedProps } from '@/types';

// MailTabs switch between the Mail tool's tabs (ADR 0035, section 3): the
// settings, the backup connection, the alerts, the Domain check and the
// email log, as links, the current one marked for assistive technology.
// The Alerts tab counts the alerts that are open.
export function MailTabs({
    current,
    alerts = 0,
}: {
    current: 'settings' | 'backup' | 'alerts' | 'domain' | 'log';
    alerts?: number;
}) {
    const { pannier } = usePage<SharedProps>().props;
    const tabs = [
        { name: 'settings', label: t('mail.tabSettings'), href: `${pannier.path}/mail` },
        { name: 'backup', label: t('mail.tabBackup'), href: `${pannier.path}/mail/backup` },
        {
            name: 'alerts',
            label: alerts > 0 ? t('mail.tabAlertsOpen', { count: alerts }) : t('mail.tabAlerts'),
            href: `${pannier.path}/mail/alerts`,
        },
        { name: 'domain', label: t('mail.tabDomain'), href: `${pannier.path}/mail/domain` },
        { name: 'log', label: t('mail.tabLog'), href: `${pannier.path}/mail/log` },
    ] as const;
    return (
        <nav aria-label={t('mail.tabs')} className="flex flex-wrap gap-1">
            {tabs.map((tab) => (
                <Link
                    key={tab.name}
                    href={tab.href}
                    aria-current={tab.name === current ? 'page' : undefined}
                    className={`flex h-7 items-center rounded-md px-2.5 text-[12px] font-medium transition-colors ${
                        tab.name === current ? 'bg-accent-soft text-fg' : 'text-muted hover:bg-hover hover:text-fg'
                    }`}
                >
                    {tab.label}
                </Link>
            ))}
        </nav>
    );
}

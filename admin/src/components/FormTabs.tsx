import { Link, usePage } from '@inertiajs/react';

import { formatNumber, t } from '@/lib/i18n';
import type { SharedProps } from '@/types';

// FormTabs switch between a form's editor and its submissions (ADR 0034,
// section 13): two links, the current one marked for assistive technology.
export function FormTabs({
    formId,
    current,
    newCount,
}: {
    formId: string;
    current: 'form' | 'submissions';
    newCount?: number;
}) {
    const { pannier } = usePage<SharedProps>().props;
    const tabs = [
        { name: 'form', label: t('forms.tabForm'), href: `${pannier.path}/collections/forms/${formId}` },
        { name: 'submissions', label: t('forms.tabSubmissions'), href: `${pannier.path}/forms/${formId}/submissions` },
    ] as const;
    return (
        <nav aria-label={t('forms.tabs')} className="mt-2 flex gap-1">
            {tabs.map((tab) => (
                <Link
                    key={tab.name}
                    href={tab.href}
                    aria-current={tab.name === current ? 'page' : undefined}
                    className={`flex h-7 items-center gap-1.5 rounded-md px-2.5 text-[12px] font-medium transition-colors ${
                        tab.name === current ? 'bg-accent-soft text-fg' : 'text-muted hover:bg-hover hover:text-fg'
                    }`}
                >
                    {tab.label}
                    {tab.name === 'submissions' && newCount !== undefined && newCount > 0 && (
                        <span className="rounded bg-accent px-1 text-[11px] text-accent-fg tabular-nums">
                            {/* With a space before it, so the tab's name is
                                "Submissions 2 new", not "Submissions2 new". */}
                            <span className="sr-only"> {t('forms.newCountSr', { count: newCount })}</span>
                            <span aria-hidden>{formatNumber(newCount)}</span>
                        </span>
                    )}
                </Link>
            ))}
        </nav>
    );
}

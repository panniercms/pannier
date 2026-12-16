import { Head, usePage } from '@inertiajs/react';
import type { ReactNode } from 'react';

import { t } from '@/lib/i18n';
import type { SharedProps } from '@/types';

import { Logo } from './Sidebar';

// AuthFrame frames the pages shown before signing in.
export default function AuthFrame({
    title,
    intro,
    footer,
    children,
}: {
    title: string;
    intro?: ReactNode;
    // Below the card, such as the language picker.
    footer?: ReactNode;
    children: ReactNode;
}) {
    const { pannier } = usePage<SharedProps>().props;
    return (
        <div
            className="grid min-h-dvh place-items-center bg-canvas px-4 py-10"
            style={{
                backgroundImage: 'radial-gradient(var(--line) 1px, transparent 1px)',
                backgroundSize: '20px 20px',
            }}
        >
            <Head title={t('app.pageTitle', { title, site: pannier.name })} />
            {/* The one landmark of the page, so every part of it is in one. */}
            <main className="w-full max-w-sm">
                <div className="mb-6 flex flex-col items-center gap-4 text-center">
                    <Logo className="size-10" />
                    <div className="space-y-1.5">
                        <h1 className="text-xl font-semibold tracking-tight">{title}</h1>
                        {intro && <div className="text-[13px] text-muted">{intro}</div>}
                    </div>
                </div>
                <div className="rounded-xl bg-surface p-6 shadow-pop ring-1 ring-line">{children}</div>
                {footer}
            </main>
        </div>
    );
}

import { Head, Link, usePage } from '@inertiajs/react';
import { ArrowLeft } from 'lucide-react';
import { useState } from 'react';

import { buttonClass } from '@/components/ui';
import ViewingAsBanner from '@/components/ViewingAs';
import { t } from '@/lib/i18n';
import { lastPage } from '@/lib/lastPage';
import type { SharedProps } from '@/types';

function errorTitle(status: number): string {
    switch (status) {
        case 403:
            return t('error.403');
        case 404:
            return t('error.404');
        case 503:
            return t('error.503');
    }
    return t('error.500');
}

// The status's own words ("Not Found"), which the server sends when it has
// nothing more to say: the title already says them, in the person's language.
const statusTexts = new Set([
    'bad request',
    'unauthorized',
    'forbidden',
    'not found',
    'method not allowed',
    'gone',
    'page expired',
    'too many requests',
    'internal server error',
    'server error',
    'service unavailable',
]);

export default function Error({ error }: { error: { status: number; message: string } }) {
    const { pannier } = usePage<SharedProps>().props;
    const title = errorTitle(error.status);
    // The page before this one, which opened, so the way back is one step
    // (View as keeps its banner and "Stop viewing" here too).
    const [back] = useState(lastPage);
    return (
        <div className="flex min-h-dvh flex-col bg-canvas md:p-2">
            <ViewingAsBanner />
            <div className="grid flex-1 place-items-center px-4 text-center">
                <Head title={t('app.pageTitle', { title, site: pannier.name })} />
                <div className="max-w-md space-y-4">
                    <p className="text-[13px] font-semibold text-accent-text tabular-nums">{error.status}</p>
                    <h1 className="text-2xl font-semibold tracking-tight">{title}</h1>
                    {error.message &&
                        error.message.toLowerCase() !== title.toLowerCase() &&
                        !statusTexts.has(error.message.trim().toLowerCase()) && (
                            <p className="text-muted">{error.message}</p>
                        )}
                    <div className="mt-2 flex flex-wrap items-center justify-center gap-2">
                        {back && (
                            <Link href={back} className={buttonClass('primary')}>
                                <ArrowLeft className="size-4" aria-hidden />
                                {t('error.back')}
                            </Link>
                        )}
                        <Link href={`${pannier.path}/`} className={buttonClass('secondary')}>
                            {t('error.backTo', { name: pannier.name })}
                        </Link>
                    </div>
                </div>
            </div>
        </div>
    );
}

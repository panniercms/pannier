import { router, usePage } from '@inertiajs/react';
import { Eye } from 'lucide-react';
import { useState } from 'react';

import { t } from '@/lib/i18n';
import type { SharedProps } from '@/types';

import { Button } from './ui';

// ViewingAsBanner says, on every page, that a full-access administrator is
// viewing the admin as someone else (ADR 0043, "View as"): read-only, with
// one button to stop. It stays at the top of the page's column, so it is
// never scrolled away, and is a landmark of its own for screen readers.
export default function ViewingAsBanner() {
    const { pannier } = usePage<SharedProps>().props;
    const [busy, setBusy] = useState(false);
    const viewing = pannier.viewingAs;
    if (!viewing) {
        return null;
    }
    function stop() {
        setBusy(true);
        router.post(`${pannier.path}/view-as/stop`, {}, { onFinish: () => setBusy(false) });
    }
    return (
        <section
            aria-label={t('viewAs.banner.label')}
            data-testid="viewing-as"
            className="flex shrink-0 flex-wrap items-center gap-x-3 gap-y-2 bg-warning-soft px-4 py-2 text-[13px] text-fg md:mb-2 md:rounded-xl"
        >
            <Eye className="size-4 shrink-0 text-warning" aria-hidden />
            <p className="min-w-0 flex-1">
                <span className="font-medium">
                    {t('viewAs.banner.title', { name: viewing.name, role: viewing.roleLabel })}
                </span>{' '}
                <span>{t('viewAs.banner.body')}</span>
            </p>
            <Button tone="secondary" size="sm" onClick={stop} disabled={busy}>
                {t('viewAs.stop', { name: viewing.name })}
            </Button>
        </section>
    );
}

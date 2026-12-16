import { usePage } from '@inertiajs/react';
import { Lock } from 'lucide-react';

import { t } from '@/lib/i18n';
import type { DocumentProps } from '@/types';

// useUnreachable tells whether a related record (an ID, or a link's
// "collection:id") exists but cannot be opened by the user, whose role
// reaches only its own records there (ADR 0043). Such a record is titled
// "A record you cannot open" and has no Open button, which would lead to
// a page that is not found.
export function useUnreachable(): (ref: string) => boolean {
    const unreachable = usePage<{ document?: DocumentProps }>().props.document?.unreachable ?? [];
    return (ref) => ref !== '' && unreachable.includes(ref);
}

// CannotOpen stands where a related record's Open button would be when the
// user cannot open it: a lock that is not a control, so the keyboard passes
// it by; the record's title already says it cannot be opened.
export function CannotOpen() {
    return (
        <span
            className="grid size-[34px] shrink-0 place-items-center rounded-md text-muted ring-1 ring-line"
            title={t('field.cannotOpen')}
        >
            <Lock className="size-4" aria-hidden />
        </span>
    );
}

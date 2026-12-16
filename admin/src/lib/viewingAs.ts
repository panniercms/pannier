import { usePage } from '@inertiajs/react';

import type { SharedProps } from '@/types';

// useViewOnly says whether the admin is shown as someone else ("View as",
// ADR 0043, note of 2026-12-15): a read-only mode, so the pages hide what
// would change anything (save, publish, add, delete, edit the dashboard)
// rather than offering it and refusing on click. The banner's "Stop
// viewing" is the way out.
export function useViewOnly(): boolean {
    return !!usePage<SharedProps>().props.pannier?.viewingAs;
}

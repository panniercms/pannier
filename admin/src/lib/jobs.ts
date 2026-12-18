import { t } from '@/lib/i18n';
import type { HistoryEntry } from '@/types';

// Background work (ADR 0050, section 6): how the admin names Laravel Go's
// jobs and workflows, which it calls processes, apart from the review
// workflows.

// jobTitle is a job's or a workflow's name without its package path, as
// Laravel Go's worker prints it: "content.SendConfirmation" for
// ".../fernhallow/content.SendConfirmation". Names given with JobName,
// such as "podcasts.process", are kept as they are.
export function jobTitle(name: string): string {
    const i = name.lastIndexOf('/');
    return i >= 0 && i < name.length - 1 ? name.slice(i + 1) : name;
}

// historyActor is the name a version was saved under, marked "(job)" or
// "(process)" when a queued job or a workflow step saved it.
export function historyActor(v: Pick<HistoryEntry, 'actor' | 'via'>): string {
    switch (v.via) {
        case 'job':
            return t('history.actorJob', { actor: v.actor });
        case 'workflow':
            return t('history.actorProcess', { actor: v.actor });
    }
    return v.actor;
}

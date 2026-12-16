import type { DraftInfo, PannierRecord, HistoryEntry, PublishStatus } from '@/types';

import { formatDate, timeAgo } from './format';
import { t } from './i18n';

// Helpers for collections with drafts (ADR 0024).

// Where the docs explain running the scheduler that carries schedules out.
export const schedulerDocs = 'https://github.com/panniercms/pannier/blob/main/docs/api.md#scheduling';

// draftInfo reads a record's publishing keys, which are not field values.
export function draftInfo(record: PannierRecord | null | undefined): DraftInfo {
    return (record ?? {}) as unknown as DraftInfo;
}

export function statusLabel(status: PublishStatus): string {
    return t(`drafts.status.${status}`);
}

export function publishTone(status: PublishStatus): 'warning' | 'success' | 'accent' {
    return status === 'draft' ? 'warning' : status === 'published' ? 'success' : 'accent';
}

// statusTitle is the longer description shown when hovering a status.
export function statusTitle(info: DraftInfo): string {
    const when = info._published_at ? timeAgo(info._published_at) : '';
    switch (info._status) {
        case 'draft':
            return t('drafts.title.draft');
        case 'published':
            return when ? t('drafts.title.published', { when }) : t('drafts.title.publishedNoTime');
        case 'changed': {
            const version = info._published_version ?? '?';
            return when ? t('drafts.title.changed', { when, version }) : t('drafts.title.changedNoTime', { version });
        }
    }
    return when ? t('drafts.title.publishedWhen', { when }) : '';
}

// latestSave is the number of the record's latest save (create or update):
// publishing and unpublishing raise the version but leave the working copy
// as it is, so they never make an editor's copy stale.
export function latestSave(history: HistoryEntry[], record: PannierRecord | null): number {
    const save = history.find((v) => v.op === 'create' || v.op === 'update');
    return save?.number ?? record?._version ?? 0;
}

// overdue reports whether a scheduled time passed more than two minutes
// ago. The scheduler runs every minute, so by then it should have run.
export function overdue(at: string | undefined): boolean {
    return !!at && new Date(at).getTime() < Date.now() - 2 * 60 * 1000;
}

export function scheduleText(action: 'publish' | 'unpublish', at: string): string {
    return t(`drafts.scheduleLine.${action}`, { date: formatDate(at), ago: timeAgo(at) });
}

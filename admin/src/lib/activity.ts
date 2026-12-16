import type { HistoryEntry, LogEntry } from '@/types';

import type { MessageKey } from './i18n';

// Which sentence Activity and History say for entries whose event alone
// does not tell what happened: a record's version saved for a reason (ADR
// 0052), a release's change of status, a schedule, a transfer of records.
// Each returns null when the plain sentence of the event fits.

const changedOnly = (entry: LogEntry, field: string) => entry.changed?.length === 1 && entry.changed[0] === field;

// causeKey is the sentence of a record's version with a cause: a restore,
// a duplicate, a release's publish or revert.
export function causeKey(entry: LogEntry): MessageKey | null {
    const cause = entry.cause;
    if (cause?.ai && entry.event === 'media.updated') {
        // Alt text AI wrote, saved from the media library (ADR 0053).
        return 'activity.e.media.altTextAI';
    }
    if (!cause || !entry.event.startsWith('record.')) {
        return null;
    }
    if (cause.restored_from) {
        return entry.op === 'create' ? 'activity.e.record.restoredDeleted' : 'activity.e.record.restored';
    }
    if (cause.copy_of && entry.op === 'create') {
        return 'activity.e.record.duplicated';
    }
    if (cause.without_approval && entry.op === 'publish' && !cause.release) {
        return 'activity.e.record.publishedWithoutApproval';
    }
    if (cause.removed_locale && entry.op === 'update') {
        return 'activity.e.record.translationRemoved';
    }
    if (cause.ai && entry.op === 'update') {
        // A save with AI's suggestions (ADR 0053).
        return cause.ai.tasks.includes('translate') ? 'activity.e.record.translatedAI' : 'activity.e.record.editedAI';
    }
    if (cause.release && (entry.op === 'publish' || entry.op === 'unpublish')) {
        // The release may since have been deleted: then it has no title.
        const named = typeof entry.data?.release_title === 'string';
        if (cause.reverted) {
            return named ? 'activity.e.record.releaseReverted' : 'activity.e.record.releaseRevertedGone';
        }
        if (entry.op === 'publish') {
            return named ? 'activity.e.record.releasePublished' : 'activity.e.record.releasePublishedGone';
        }
        return named ? 'activity.e.record.releaseUnpublished' : 'activity.e.record.releaseUnpublishedGone';
    }
    return null;
}

// recordKey is the sentence of a record's version that did one thing an
// edit does not say: gave the record to another owner, moved a page in its
// tree; or of a version of a collection that is a single record, which
// the collection's name names.
export function recordKey(entry: LogEntry): MessageKey | null {
    if (!entry.event.startsWith('record.')) {
        return null;
    }
    const data = entry.data ?? {};
    if (entry.op === 'update' && typeof data.owner_id === 'string') {
        if (data.owner_id === '') {
            return 'activity.e.record.ownerRemoved';
        }
        return typeof data.owner === 'string'
            ? 'activity.e.record.ownerChanged'
            : 'activity.e.record.ownerChangedUnknown';
    }
    if (entry.op === 'update' && data.moved === true) {
        if (data.parent_id === '') {
            return 'activity.e.record.movedTop';
        }
        return typeof data.parent === 'string' ? 'activity.e.record.moved' : 'activity.e.record.movedUnknown';
    }
    if (data.single === true) {
        switch (entry.op) {
            case 'create':
                return 'activity.e.record.createdSingle';
            case 'update':
                return 'activity.e.record.updatedSingle';
            case 'delete':
                return 'activity.e.record.deletedSingle';
            case 'publish':
                return 'activity.e.record.publishedSingle';
            case 'unpublish':
                return 'activity.e.record.unpublishedSingle';
        }
    }
    return null;
}

// userKey is the sentence of a change to a user's password or email
// address alone, by themselves or by someone else.
export function userKey(entry: LogEntry): MessageKey | null {
    if (entry.event !== 'user.updated') {
        return null;
    }
    const own = entry.actor.kind === 'user' && !!entry.actor.id && entry.actor.id === entry.subject_id;
    if (changedOnly(entry, 'password')) {
        return own ? 'activity.e.user.passwordChangedOwn' : 'activity.e.user.passwordChanged';
    }
    if (changedOnly(entry, 'email')) {
        return own ? 'activity.e.user.emailChangedOwn' : 'activity.e.user.emailChanged';
    }
    return null;
}

// tokenKey is the sentence of a token's version or use, which names an
// agent token (ADR 0039) as one, and says why a use was refused.
export function tokenKey(entry: LogEntry): MessageKey | null {
    if (!entry.event.startsWith('token.')) {
        return null;
    }
    const data = entry.data ?? {};
    const agent = data.audience === 'agent';
    switch (entry.event) {
        case 'token.created':
            return agent ? 'activity.e.token.createdAgent' : null;
        case 'token.updated':
            if (entry.changed?.includes('secret')) {
                return agent ? 'activity.e.token.rotatedAgent' : 'activity.e.token.rotated';
            }
            return agent ? 'activity.e.token.updatedAgent' : null;
        case 'token.revoked':
            return agent ? 'activity.e.token.revokedAgent' : null;
        case 'token.expired_used':
            return agent ? 'activity.e.token.expiredUsedAgent' : null;
        case 'token.used':
            if (entry.outcome === 'denied' && data.reason === 'deactivated') {
                return agent ? 'activity.e.token.usedDeactivatedAgent' : 'activity.e.token.usedDeactivated';
            }
            if (entry.outcome === 'denied' && data.reason === 'audience') {
                return agent ? 'activity.e.token.usedWrongPlaceAgent' : 'activity.e.token.usedWrongPlace';
            }
            if (data.previous_secret === true) {
                return agent ? 'activity.e.token.usedPreviousAgent' : 'activity.e.token.usedPrevious';
            }
            return agent ? 'activity.e.token.usedAgent' : null;
    }
    return null;
}

// webhookKey is the sentence of a change to a webhook that its version
// alone does not say (its secret rotated, paused, turned off or on), and
// of the webhooks' events.
export function webhookKey(entry: LogEntry): MessageKey | null {
    const data = entry.data ?? {};
    if (entry.event === 'webhook.updated') {
        if (changedOnly(entry, 'secret')) {
            return 'activity.e.webhook.secret_rotated';
        }
        if (changedOnly(entry, 'previous_secret')) {
            return 'activity.e.webhook.previousEnded';
        }
        if (entry.changed?.includes('status')) {
            return statusKey(data.status, data.reason);
        }
        return null;
    }
    if (entry.event === 'webhook.secret_rotated' && data.ended_previous === true) {
        return 'activity.e.webhook.previousEnded';
    }
    if (entry.event === 'webhook.disabled') {
        return statusKey('disabled', data.reason);
    }
    return null;
}

function statusKey(status: unknown, reason: unknown): MessageKey | null {
    switch (status) {
        case 'enabled':
            return 'activity.e.webhook.enabled';
        case 'paused':
            if (reason === 'address_changed') {
                return 'activity.e.webhook.pausedMoved';
            }
            return reason === 'restored' ? 'activity.e.webhook.pausedRestored' : 'activity.e.webhook.paused';
        case 'disabled':
            if (reason === 'failing') {
                return 'activity.e.webhook.disabledFailing';
            }
            return reason === 'gone' ? 'activity.e.webhook.disabledGone' : 'activity.e.webhook.disabled';
    }
    return null;
}

// submissionKey is the sentence of a submission's event (ADR 0034) whose
// name alone does not say it: deleted with the form, exported by person,
// and an email sent again from the email log.
export function submissionKey(entry: LogEntry): MessageKey | null {
    const data = entry.data ?? {};
    if (entry.event === 'submission.deleted' && data.reason === 'form deleted') {
        return 'activity.e.submission.deletedWithForm';
    }
    if (entry.event === 'submission.exported' && data.by === 'person') {
        return 'activity.e.submission.exportedPerson';
    }
    if (entry.event === 'mail.resent' && data.source === 'test') {
        return 'activity.e.mail.resentTest';
    }
    return null;
}

// releaseItemsKey is the sentence of a change to a release's documents:
// one named when the reader may see it, or how many.
export function releaseItemsKey(entry: LogEntry): { key: MessageKey; count: number } | null {
    const data = entry.data ?? {};
    if (entry.event !== 'release.updated' || typeof data.items_added !== 'number') {
        return null;
    }
    const n = (k: string) => (typeof data[k] === 'number' ? (data[k] as number) : 0);
    const added = n('items_added');
    const removed = n('items_removed');
    const updated = n('items_updated');
    const named = typeof data.item_title === 'string';
    const kinds = [added, removed, updated].filter((c) => c > 0).length;
    if (kinds !== 1) {
        return null;
    }
    if (added > 0) {
        return { key: named ? 'activity.e.release.itemAdded' : 'activity.e.release.itemsAdded', count: added };
    }
    if (removed > 0) {
        return { key: named ? 'activity.e.release.itemRemoved' : 'activity.e.release.itemsRemoved', count: removed };
    }
    return { key: named ? 'activity.e.release.itemUpdated' : 'activity.e.release.itemsUpdated', count: updated };
}

// releaseKey is the sentence of a change to a release that changed its
// status: scheduled, unscheduled, failed to publish on time, reverted.
export function releaseKey(entry: LogEntry): MessageKey | null {
    const data = entry.data ?? {};
    if (entry.event !== 'release.updated' || typeof data.previous_status !== 'string') {
        return null;
    }
    const status = data.status;
    if (status === 'scheduled') {
        return 'activity.e.release.scheduled';
    }
    if (status === 'reverted') {
        return 'activity.e.release.reverted';
    }
    if (status === 'open' && data.previous_status === 'scheduled') {
        // A schedule that could not be carried out leaves the release open
        // with the reason.
        return entry.changed?.includes('error') ? 'activity.e.release.failed' : 'activity.e.release.unscheduled';
    }
    return null;
}

type ScheduleAt = { at?: string; error?: string };

// scheduleKey is the sentence of a schedule: carried out, or failed with
// the reason; and for a record whose title is known, with the dates it
// names, what is to be published or unpublished and when, or that the
// schedule was cleared.
export function scheduleKey(entry: LogEntry): { key: MessageKey; date: string; until: string; reason?: string } | null {
    if (!entry.event.startsWith('schedule.')) {
        return null;
    }
    const titled = !!entry.title;
    const carried = entry.data?.carried_out;
    if (carried === 'publish' || carried === 'unpublish') {
        const key: MessageKey =
            carried === 'publish'
                ? titled
                    ? 'activity.e.schedule.carriedOutPublish'
                    : 'activity.e.schedule.carriedOutPublishIn'
                : titled
                  ? 'activity.e.schedule.carriedOutUnpublish'
                  : 'activity.e.schedule.carriedOutUnpublishIn';
        return { key, date: '', until: '' };
    }
    for (const action of ['publish', 'unpublish'] as const) {
        const error = (entry.data?.[action] as ScheduleAt | undefined)?.error;
        if (entry.event === 'schedule.updated' && entry.changed?.includes(action) && error) {
            const key: MessageKey =
                action === 'publish'
                    ? titled
                        ? 'activity.e.schedule.failedPublish'
                        : 'activity.e.schedule.failedPublishIn'
                    : titled
                      ? 'activity.e.schedule.failedUnpublish'
                      : 'activity.e.schedule.failedUnpublishIn';
            return { key, date: '', until: '', reason: error };
        }
    }
    if (!titled) {
        return null;
    }
    if (entry.event === 'schedule.deleted') {
        return { key: 'activity.e.schedule.cleared', date: '', until: '' };
    }
    const data = entry.data ?? {};
    const changed = (entry.changed ?? []).filter((a) => a === 'publish' || a === 'unpublish');
    const set = changed.map((a) => data[a] as ScheduleAt | undefined);
    if (set.some((sc) => sc?.error)) {
        return null;
    }
    const publish = changed.includes('publish') ? (data.publish as ScheduleAt | undefined)?.at : undefined;
    const unpublish = changed.includes('unpublish') ? (data.unpublish as ScheduleAt | undefined)?.at : undefined;
    if (publish && unpublish) {
        return { key: 'activity.e.schedule.both', date: publish, until: unpublish };
    }
    if (publish) {
        return { key: 'activity.e.schedule.publish', date: publish, until: '' };
    }
    if (unpublish) {
        return { key: 'activity.e.schedule.unpublish', date: unpublish, until: '' };
    }
    if (changed.length > 0 && set.every((sc) => !sc)) {
        // What was changed is gone: that part of the schedule was cleared.
        return { key: 'activity.e.schedule.cleared', date: '', until: '' };
    }
    return null;
}

// transferKey is the sentence of records.transferred: to whom, by name
// when it was recorded, or to nobody.
export function transferKey(entry: LogEntry): MessageKey | null {
    if (entry.event !== 'records.transferred') {
        return null;
    }
    const data = entry.data ?? {};
    if (!data.to) {
        return 'activity.e.records.transferredNobody';
    }
    return typeof data.to_name === 'string' && data.to_name !== ''
        ? 'activity.e.records.transferred'
        : 'activity.e.records.transferredSomeone';
}

// historyCauseKey is how History says why a version was saved, in its own
// short style, or null for a plain one.
export function historyCauseKey(v: HistoryEntry): MessageKey | null {
    const cause = v.cause;
    if (!cause) {
        return null;
    }
    if (cause.restoredFrom) {
        return v.op === 'create' ? 'history.cause.restoredDeleted' : 'history.cause.restored';
    }
    if (cause.copyOf && v.op === 'create') {
        return cause.original ? 'history.cause.duplicated' : 'history.cause.duplicatedGone';
    }
    if (cause.removedLocale && v.op === 'update') {
        return 'history.cause.translationRemoved';
    }
    if (cause.ai && v.op === 'update') {
        return cause.ai.tasks.includes('translate') ? 'history.cause.translatedAI' : 'history.cause.editedAI';
    }
    if (cause.withoutApproval && v.op === 'publish' && !cause.release) {
        return 'history.cause.withoutApproval';
    }
    if (cause.release && cause.releaseTitle && (v.op === 'publish' || v.op === 'unpublish')) {
        if (cause.reverted) {
            return 'history.cause.reverted';
        }
        return v.op === 'publish' ? 'history.cause.releasePublished' : 'history.cause.releaseUnpublished';
    }
    return null;
}

// historyEventKey is how History says a publish or unpublish that follows a
// save, by whom and when: with the release that made it, when one did.
export function historyEventKey(e: HistoryEntry): MessageKey {
    const release = e.cause?.release && e.cause.releaseTitle;
    if (release && e.cause?.reverted) {
        return 'history.event.releaseReverted';
    }
    if (e.op === 'publish') {
        if (!release && e.cause?.withoutApproval) {
            return 'history.event.publishWithoutApproval';
        }
        return release ? 'history.event.releasePublish' : 'history.event.publish';
    }
    return release ? 'history.event.releaseUnpublish' : 'history.event.unpublish';
}

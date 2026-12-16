import { describe, expect, test } from 'vite-plus/test';

import {
    causeKey,
    historyCauseKey,
    historyEventKey,
    recordKey,
    releaseItemsKey,
    releaseKey,
    scheduleKey,
    submissionKey,
    tokenKey,
    transferKey,
    userKey,
    webhookKey,
} from '@/lib/activity';
import type { HistoryEntry, LogEntry } from '@/types';

function entry(over: Partial<LogEntry>): LogEntry {
    return {
        kind: 'version',
        id: '1',
        created_at: '2026-12-16T10:00:00Z',
        event: 'record.updated',
        outcome: 'ok',
        actor: { kind: 'user', name: 'Ada' },
        data: {},
        ...over,
    };
}

function version(over: Partial<HistoryEntry>): HistoryEntry {
    return { number: 4, op: 'update', actor: 'Ada', actorKind: 'user', changed: [], createdAt: '', ...over };
}

describe('causeKey', () => {
    test('a plain edit has no sentence of its own', () => {
        expect(causeKey(entry({ op: 'update' }))).toBeNull();
    });
    test('a save with AI says what AI did, and the combined sentence for several tasks', () => {
        const ai = (tasks: string[]) => entry({ op: 'update', cause: { ai: { tasks, fields: ['body'], model: 'm' } } });
        expect(causeKey(ai(['translate']))).toBe('activity.e.record.translatedAI');
        expect(causeKey(ai(['shorten']))).toBe('activity.e.record.shortenedAI');
        expect(causeKey(ai(['rewrite']))).toBe('activity.e.record.rewroteAI');
        expect(causeKey(ai(['fix_spelling']))).toBe('activity.e.record.spellingAI');
        expect(causeKey(ai(['seo']))).toBe('activity.e.record.seoAI');
        expect(causeKey(ai(['seo', 'shorten']))).toBe('activity.e.record.severalAI');
        expect(historyCauseKey(version({ cause: { ai: { tasks: ['rewrite'], model: 'm' } } }))).toBe(
            'history.cause.rewroteAI',
        );
        expect(historyCauseKey(version({ cause: { ai: { tasks: ['translate', 'seo'], model: 'm' } } }))).toBe(
            'history.cause.severalAI',
        );
    });
    test('a restore, and a restore of a deleted record', () => {
        expect(causeKey(entry({ op: 'update', cause: { restored_from: 3 } }))).toBe('activity.e.record.restored');
        expect(causeKey(entry({ event: 'record.created', op: 'create', cause: { restored_from: 3 } }))).toBe(
            'activity.e.record.restoredDeleted',
        );
    });
    test('a duplicate', () => {
        expect(causeKey(entry({ event: 'record.created', op: 'create', cause: { copy_of: 'x' } }))).toBe(
            'activity.e.record.duplicated',
        );
    });
    test('a release publishes, unpublishes and reverts, named or deleted since', () => {
        const named = { release_title: 'Spring launch' };
        const publish = entry({ event: 'record.published', op: 'publish', cause: { release: 'r' }, data: named });
        expect(causeKey(publish)).toBe('activity.e.record.releasePublished');
        expect(causeKey({ ...publish, data: {} })).toBe('activity.e.record.releasePublishedGone');
        expect(causeKey({ ...publish, op: 'unpublish', event: 'record.unpublished' })).toBe(
            'activity.e.record.releaseUnpublished',
        );
        const reverted = { ...publish, cause: { release: 'r', reverted: true } };
        expect(causeKey(reverted)).toBe('activity.e.record.releaseReverted');
        expect(causeKey({ ...reverted, op: 'unpublish', event: 'record.unpublished', data: {} })).toBe(
            'activity.e.record.releaseRevertedGone',
        );
    });
});

describe('releaseKey', () => {
    const update = (status: string, previous: string, changed = ['publish_at', 'status']) =>
        entry({ event: 'release.updated', op: 'update', changed, data: { status, previous_status: previous } });
    test('says what the change of status did', () => {
        expect(releaseKey(update('scheduled', 'open'))).toBe('activity.e.release.scheduled');
        expect(releaseKey(update('open', 'scheduled'))).toBe('activity.e.release.unscheduled');
        expect(releaseKey(update('open', 'scheduled', ['error', 'publish_at', 'status']))).toBe(
            'activity.e.release.failed',
        );
        expect(releaseKey(update('reverted', 'published', ['status']))).toBe('activity.e.release.reverted');
    });
    test('a change that kept the status is the plain sentence', () => {
        expect(
            releaseKey(entry({ event: 'release.updated', op: 'update', changed: ['title'], data: { status: 'open' } })),
        ).toBeNull();
    });
});

describe('scheduleKey', () => {
    const at = '2026-12-20T09:00:00Z';
    const until = '2027-01-20T09:00:00Z';
    test('names what is to happen when the title is known', () => {
        const set = entry({
            event: 'schedule.created',
            op: 'create',
            title: 'About',
            changed: ['publish'],
            data: { publish: { at } },
        });
        expect(scheduleKey(set)).toEqual({ key: 'activity.e.schedule.publish', date: at, until: '' });
        expect(
            scheduleKey({
                ...set,
                changed: ['publish', 'unpublish'],
                data: { publish: { at }, unpublish: { at: until } },
            }),
        ).toEqual({ key: 'activity.e.schedule.both', date: at, until });
        expect(scheduleKey({ ...set, event: 'schedule.deleted', op: 'delete' })?.key).toBe(
            'activity.e.schedule.cleared',
        );
    });
    test('keeps the plain sentence without a title or for a failure', () => {
        const set = entry({ event: 'schedule.created', changed: ['publish'], data: { publish: { at } } });
        expect(scheduleKey(set)).toBeNull();
        expect(scheduleKey({ ...set, title: 'About', data: { publish: { at, error: 'refused' } } })).toBeNull();
    });
});

describe('transferKey', () => {
    test('to someone by name, to someone unnamed, to nobody', () => {
        const e = entry({ kind: 'event', event: 'records.transferred', data: { to: 'u2', to_name: 'Grace' } });
        expect(transferKey(e)).toBe('activity.e.records.transferred');
        expect(transferKey({ ...e, data: { to: 'u2' } })).toBe('activity.e.records.transferredSomeone');
        expect(transferKey({ ...e, data: { to: '' } })).toBe('activity.e.records.transferredNobody');
    });
});

describe('History', () => {
    test('says why a version was saved', () => {
        expect(historyCauseKey(version({}))).toBeNull();
        expect(historyCauseKey(version({ cause: { restoredFrom: 2 } }))).toBe('history.cause.restored');
        expect(historyCauseKey(version({ op: 'create', cause: { restoredFrom: 2 } }))).toBe(
            'history.cause.restoredDeleted',
        );
        expect(historyCauseKey(version({ op: 'create', cause: { copyOf: 'x', original: 'About' } }))).toBe(
            'history.cause.duplicated',
        );
        expect(historyCauseKey(version({ op: 'create', cause: { copyOf: 'x' } }))).toBe('history.cause.duplicatedGone');
    });
    test('a publish by a release names it while it exists', () => {
        const publish = version({ op: 'publish', cause: { release: 'r', releaseTitle: 'Spring' } });
        expect(historyEventKey(publish)).toBe('history.event.releasePublish');
        expect(historyEventKey({ ...publish, cause: { release: 'r', releaseTitle: '' } })).toBe(
            'history.event.publish',
        );
        expect(historyEventKey({ ...publish, cause: { release: 'r', releaseTitle: 'Spring', reverted: true } })).toBe(
            'history.event.releaseReverted',
        );
        expect(historyEventKey({ ...publish, op: 'unpublish' })).toBe('history.event.releaseUnpublish');
    });
});

describe('the audit of Activity (2026-12-16)', () => {
    test('a publish that skipped the approval, a translation removed', () => {
        expect(causeKey(entry({ event: 'record.published', op: 'publish', cause: { without_approval: true } }))).toBe(
            'activity.e.record.publishedWithoutApproval',
        );
        expect(causeKey(entry({ op: 'update', cause: { removed_locale: 'fr' } }))).toBe(
            'activity.e.record.translationRemoved',
        );
        const publish = version({ op: 'publish', cause: { withoutApproval: true } });
        expect(historyEventKey(publish)).toBe('history.event.publishWithoutApproval');
        expect(historyCauseKey(publish)).toBe('history.cause.withoutApproval');
        expect(historyCauseKey(version({ cause: { removedLocale: 'fr' } }))).toBe('history.cause.translationRemoved');
    });
    test('an owner given, a page moved, a single record', () => {
        const update = (data: Record<string, unknown>) => entry({ op: 'update', data });
        expect(recordKey(update({ owner_id: 'u2', owner: 'Grace' }))).toBe('activity.e.record.ownerChanged');
        expect(recordKey(update({ owner_id: 'u2' }))).toBe('activity.e.record.ownerChangedUnknown');
        expect(recordKey(update({ owner_id: '' }))).toBe('activity.e.record.ownerRemoved');
        expect(recordKey(update({ moved: true, parent_id: 'p', parent: 'About' }))).toBe('activity.e.record.moved');
        expect(recordKey(update({ moved: true, parent_id: 'p' }))).toBe('activity.e.record.movedUnknown');
        expect(recordKey(update({ moved: true, parent_id: '' }))).toBe('activity.e.record.movedTop');
        expect(recordKey(update({ single: true }))).toBe('activity.e.record.updatedSingle');
        expect(recordKey(update({}))).toBeNull();
    });
    test('a password or an email address, of oneself or someone else', () => {
        const own = entry({ event: 'user.updated', actor: { kind: 'user', id: 'u1', name: 'Ada' }, subject_id: 'u1' });
        expect(userKey({ ...own, changed: ['password'] })).toBe('activity.e.user.passwordChangedOwn');
        expect(userKey({ ...own, changed: ['email'], subject_id: 'u2' })).toBe('activity.e.user.emailChanged');
        expect(userKey({ ...own, changed: ['email', 'name'] })).toBeNull();
    });
    test('agent tokens are called so, and a token sent to the wrong place says it', () => {
        const used = entry({ kind: 'event', event: 'token.used', data: { audience: 'agent' } });
        expect(tokenKey(used)).toBe('activity.e.token.usedAgent');
        expect(tokenKey({ ...used, data: {} })).toBeNull();
        expect(tokenKey({ ...used, outcome: 'denied', data: { reason: 'audience' } })).toBe(
            'activity.e.token.usedWrongPlace',
        );
        expect(tokenKey({ ...used, outcome: 'denied', data: { reason: 'audience', audience: 'agent' } })).toBe(
            'activity.e.token.usedWrongPlaceAgent',
        );
        expect(tokenKey(entry({ event: 'token.updated', changed: ['secret'], data: { audience: 'agent' } }))).toBe(
            'activity.e.token.rotatedAgent',
        );
    });
    test('a webhook rotated, paused, turned off and on', () => {
        const update = (changed: string[], data: Record<string, unknown> = {}) =>
            entry({ event: 'webhook.updated', changed, data });
        expect(webhookKey(update(['secret']))).toBe('activity.e.webhook.secret_rotated');
        expect(webhookKey(update(['previous_secret']))).toBe('activity.e.webhook.previousEnded');
        expect(webhookKey(update(['reason', 'status'], { status: 'paused', reason: 'manual' }))).toBe(
            'activity.e.webhook.paused',
        );
        expect(webhookKey(update(['reason', 'status'], { status: 'disabled', reason: 'failing' }))).toBe(
            'activity.e.webhook.disabledFailing',
        );
        expect(webhookKey(update(['status'], { status: 'enabled' }))).toBe('activity.e.webhook.enabled');
        expect(webhookKey(update(['url']))).toBeNull();
        const ended = entry({ kind: 'event', event: 'webhook.secret_rotated', data: { ended_previous: true } });
        expect(webhookKey(ended)).toBe('activity.e.webhook.previousEnded');
    });
    test('submissions deleted with their form, exported by person', () => {
        const e = entry({ kind: 'event', event: 'submission.deleted', data: { reason: 'form deleted' } });
        expect(submissionKey(e)).toBe('activity.e.submission.deletedWithForm');
        expect(submissionKey({ ...e, data: { reason: 'manual' } })).toBeNull();
        expect(submissionKey({ ...e, event: 'submission.exported', data: { by: 'person' } })).toBe(
            'activity.e.submission.exportedPerson',
        );
    });
    test('documents added to, removed from and brought up to date in a release', () => {
        const items = (data: Record<string, unknown>) =>
            entry({
                event: 'release.updated',
                changed: ['items'],
                data: { items_removed: 0, items_updated: 0, ...data },
            });
        expect(releaseItemsKey(items({ items_added: 1, item_title: 'About' }))).toEqual({
            key: 'activity.e.release.itemAdded',
            count: 1,
        });
        expect(releaseItemsKey(items({ items_added: 3 }))).toEqual({ key: 'activity.e.release.itemsAdded', count: 3 });
        expect(releaseItemsKey(items({ items_added: 0, items_removed: 2 }))?.key).toBe(
            'activity.e.release.itemsRemoved',
        );
        expect(releaseItemsKey(items({ items_added: 0, items_updated: 1, item_title: 'About' }))?.key).toBe(
            'activity.e.release.itemUpdated',
        );
    });
    test('a schedule carried out, or that failed', () => {
        const done = entry({
            event: 'schedule.deleted',
            op: 'delete',
            title: 'About',
            data: { carried_out: 'publish' },
        });
        expect(scheduleKey(done)?.key).toBe('activity.e.schedule.carriedOutPublish');
        expect(scheduleKey({ ...done, title: '' })?.key).toBe('activity.e.schedule.carriedOutPublishIn');
        const failed = entry({
            event: 'schedule.updated',
            title: 'About',
            changed: ['unpublish'],
            data: { unpublish: { at: '2026-12-20T09:00:00Z', error: 'Refused' } },
        });
        expect(scheduleKey(failed)).toEqual({
            key: 'activity.e.schedule.failedUnpublish',
            date: '',
            until: '',
            reason: 'Refused',
        });
    });
});

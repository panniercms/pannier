import { describe, expect, test } from 'vite-plus/test';

import { liveEntry } from '@/lib/versions';
import type { HistoryEntry } from '@/types';

function history(...ops: HistoryEntry['op'][]): HistoryEntry[] {
    return ops
        .map((op, i) => ({ number: i + 1, op, actor: 'Ada', actorKind: 'user' as const, changed: [], createdAt: '' }))
        .reverse();
}

describe('liveEntry', () => {
    test('the newest publish, not the save it published', () => {
        expect(liveEntry(history('create', 'publish', 'update', 'publish'), 3)).toBe(4);
    });
    test('a draft saved since is not live', () => {
        expect(liveEntry(history('create', 'publish', 'update'), 1)).toBe(2);
    });
    test('the published save, when its publish is not in the history', () => {
        expect(liveEntry(history('create', 'update'), 1)).toBe(1);
    });
});

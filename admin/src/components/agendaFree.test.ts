import { expect, test } from 'vitest';

import { agendaFree } from './agendaFree';

const lanes = [
    { id: 'a', title: 'Room A' },
    { id: 'b', title: 'Room B' },
    // A lane the person may not read: a visible booking's, without a title.
    { id: 'c', title: null },
];

test('a lane the person may not read is never free', () => {
    const got = agendaFree({ truncated: false }, lanes, new Set(['a']), new Set());
    expect(got.unknown).toBeNull();
    expect(got.free.map((l) => l.id)).toEqual(['b']);
});

test('records cut short tell nothing free', () => {
    expect(agendaFree({ truncated: true }, lanes, new Set(), new Set())).toEqual({ free: [], unknown: 'records' });
});

test('blocked dates cut short or unread tell nothing free', () => {
    expect(agendaFree({ truncated: false, blocksTruncated: true }, lanes, new Set(), new Set()).unknown).toBe('blocks');
    expect(agendaFree({ truncated: false, blocksFailed: true }, lanes, new Set(), new Set()).unknown).toBe('blocks');
});

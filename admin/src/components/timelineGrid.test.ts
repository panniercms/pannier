import { expect, test } from 'vitest';

import { holders, reach, stopAt, stopsOf, type GridItem } from '@/components/timelineGrid';

// A lane of 14 days: a stay on days 3–5 that holds it, a cancelled one on
// 8–9 that does not, and days 11–12 an imported calendar blocks.
const stay: GridItem = { id: 'stay', from: 3, to: 6, track: 0, record: true, holds: true };
const cancelled: GridItem = { id: 'gone', from: 8, to: 10, track: 0, record: true, holds: false };
const blocked: GridItem = { id: 'block', from: 11, to: 13, track: 0, record: false, holds: true };
const lane = [stay, cancelled, blocked];

test('a lane’s stops are its free days and each bar once', () => {
    const stops = stopsOf(lane, 14, true);
    const names = stops.map((s) => (s.kind === 'day' ? s.day : s.item.id));
    // Blocked days stay stops (they say so); days under a bar are the bar's.
    expect(names).toEqual([0, 1, 2, 'stay', 6, 7, 'gone', 10, 11, 12, 13]);
    // The "No lane" row: bars only.
    expect(stopsOf(lane, 14, false).map((s) => (s.kind === 'bar' ? s.item.id : s.day))).toEqual(['stay', 'gone']);
});

test('a choice stops before what holds the lane, not before a cancelled stay', () => {
    const held = holders(lane, 14);
    expect(held.map((h) => h?.id ?? '')).toEqual([
        '',
        '',
        '',
        'stay',
        'stay',
        'stay',
        '',
        '',
        '',
        '',
        '',
        'block',
        'block',
        '',
    ]);
    expect(reach(held, 0, 2)).toEqual({ end: 2, stop: null });
    expect(reach(held, 0, 9)).toEqual({ end: 2, stop: stay });
    expect(reach(held, 6, 13)).toEqual({ end: 10, stop: blocked });
    expect(reach(held, 10, 0)).toEqual({ end: 6, stop: stay });
    expect(reach(held, 13, 13)).toEqual({ end: 13, stop: null });
});

test('the stop at a column, or the nearest', () => {
    const stops = stopsOf(lane, 14, true);
    expect(stopAt(stops, 4)).toMatchObject({ kind: 'bar', item: { id: 'stay' } });
    expect(stopAt(stops, 7)).toEqual({ kind: 'day', day: 7 });
    expect(stopAt(stopsOf(lane, 14, false), 12)).toMatchObject({ kind: 'bar', item: { id: 'gone' } });
});

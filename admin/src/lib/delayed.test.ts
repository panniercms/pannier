import { afterEach, beforeEach, describe, expect, test, vi } from 'vite-plus/test';

import { delayedFlag } from '@/lib/delayed';

describe('delayedFlag', () => {
    let changes: boolean[];
    const options = { delay: 180, minimum: 320 };

    beforeEach(() => {
        vi.useFakeTimers();
        changes = [];
    });
    afterEach(() => {
        vi.useRealTimers();
    });

    test('a fast answer never shows the skeleton', () => {
        const flag = delayedFlag((s) => changes.push(s), options);
        flag.set(true);
        vi.advanceTimersByTime(150);
        flag.set(false);
        vi.advanceTimersByTime(1000);
        expect(changes).toEqual([]);
    });

    test('a slow answer shows it after the delay', () => {
        const flag = delayedFlag((s) => changes.push(s), options);
        flag.set(true);
        vi.advanceTimersByTime(179);
        expect(changes).toEqual([]);
        vi.advanceTimersByTime(1);
        expect(changes).toEqual([true]);
    });

    test('once shown, it stays for the minimum', () => {
        const flag = delayedFlag((s) => changes.push(s), options);
        flag.set(true);
        vi.advanceTimersByTime(200);
        expect(changes).toEqual([true]);
        // The answer comes 20ms after the skeleton showed.
        flag.set(false);
        vi.advanceTimersByTime(299);
        expect(changes).toEqual([true]);
        vi.advanceTimersByTime(1);
        expect(changes).toEqual([true, false]);
    });

    test('shown longer than the minimum, it goes at once', () => {
        const flag = delayedFlag((s) => changes.push(s), options);
        flag.set(true);
        vi.advanceTimersByTime(1000);
        flag.set(false);
        expect(changes).toEqual([true, false]);
    });

    test('loading again while it is held keeps it up, without a flicker', () => {
        const flag = delayedFlag((s) => changes.push(s), options);
        flag.set(true);
        vi.advanceTimersByTime(200);
        flag.set(false);
        vi.advanceTimersByTime(100);
        flag.set(true);
        vi.advanceTimersByTime(1000);
        expect(changes).toEqual([true]);
        flag.set(false);
        expect(changes).toEqual([true, false]);
    });

    test('setting the same state twice changes nothing', () => {
        const flag = delayedFlag((s) => changes.push(s), options);
        flag.set(true);
        vi.advanceTimersByTime(100);
        // A second "loading" must not restart the delay.
        flag.set(true);
        vi.advanceTimersByTime(80);
        expect(changes).toEqual([true]);
    });

    test('dispose cancels what is pending', () => {
        const flag = delayedFlag((s) => changes.push(s), options);
        flag.set(true);
        flag.dispose();
        vi.advanceTimersByTime(1000);
        expect(changes).toEqual([]);
    });
});

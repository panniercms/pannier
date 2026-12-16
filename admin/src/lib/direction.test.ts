import { describe, expect, test } from 'vite-plus/test';

import { inlineArrow } from '@/lib/direction';

describe('inlineArrow', () => {
    test('left to right, keys are unchanged', () => {
        for (const key of ['ArrowLeft', 'ArrowRight', 'ArrowUp', 'Home', 'a']) {
            expect(inlineArrow(key, false)).toBe(key);
        }
    });

    test('right to left, left and right swap and nothing else does', () => {
        expect(inlineArrow('ArrowLeft', true)).toBe('ArrowRight');
        expect(inlineArrow('ArrowRight', true)).toBe('ArrowLeft');
        for (const key of ['ArrowUp', 'ArrowDown', 'Home', 'End', 'Enter']) {
            expect(inlineArrow(key, true)).toBe(key);
        }
    });
});

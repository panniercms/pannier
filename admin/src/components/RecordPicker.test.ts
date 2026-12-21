import { describe, expect, test } from 'vite-plus/test';

import { limitHint } from '@/components/MultiSelectInput';
import { toggledPick } from '@/components/RecordPicker';

// A many-to-many field with MaxItems (ADR 0055): the picker adds no more at
// the limit, and still takes chosen documents out.
describe('relations picker at its limit', () => {
    test('adds and takes out without a limit', () => {
        expect(toggledPick(['a'], 'b', 0)).toEqual(['a', 'b']);
        expect(toggledPick(['a', 'b'], 'a', 0)).toEqual(['b']);
    });

    test('adds nothing at the limit, and takes out', () => {
        expect(toggledPick(['a'], 'b', 2)).toEqual(['a', 'b']);
        expect(toggledPick(['a', 'b'], 'c', 2)).toEqual(['a', 'b']);
        expect(toggledPick(['a', 'b'], 'b', 2)).toEqual(['a']);
    });

    test('says how many it takes', () => {
        expect(limitHint({ maxItems: 3 })).toBe('Choose up to 3.');
        expect(limitHint({ minItems: 2, maxItems: 0 })).toBe('Choose at least 2, or none.');
        expect(limitHint({ minItems: 2, maxItems: 4 })).toBe('Choose 2 to 4, or none.');
        expect(limitHint({ minItems: 0, maxItems: 0 })).toBe('');
    });
});

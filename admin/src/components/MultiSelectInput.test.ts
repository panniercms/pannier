import { describe, expect, test } from 'vite-plus/test';

import { chosenOf, toggled } from '@/components/MultiSelectInput';

// A multi-select keeps its values in the options' order (ADR 0041), as the
// server does, so an equal selection is never an unsaved change.
describe('multi-select values', () => {
    const options = ['news', 'events', 'jobs', 'press'];

    test('reads the options it holds, in their order', () => {
        expect(chosenOf({ options }, ['jobs', 'news', 'sport'])).toEqual(['news', 'jobs']);
        expect(chosenOf({ options }, null)).toEqual([]);
        expect(chosenOf({ options }, 'news')).toEqual([]);
    });

    test('adds and takes out in the options order', () => {
        expect(toggled(options, ['jobs'], 'news')).toEqual(['news', 'jobs']);
        expect(toggled(options, ['news', 'jobs'], 'press')).toEqual(['news', 'jobs', 'press']);
        expect(toggled(options, ['news', 'jobs'], 'news')).toEqual(['jobs']);
        expect(toggled(options, ['jobs'], 'jobs')).toEqual([]);
    });
});

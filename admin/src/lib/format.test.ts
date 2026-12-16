import { describe, expect, test } from 'vite-plus/test';

import { relatedTitles } from '@/lib/format';

describe('relatedTitles', () => {
    const titles = {
        '0193b6c0-0000-7000-8000-000000000001': 'Design',
        '0193b6c0-0000-7000-8000-000000000002': 'Dessin',
    };

    test('names related records by title, in order', () => {
        expect(
            relatedTitles(['0193b6c0-0000-7000-8000-000000000002', '0193b6c0-0000-7000-8000-000000000001'], titles),
        ).toBe('Dessin, Design');
        expect(relatedTitles('0193b6c0-0000-7000-8000-000000000001', titles)).toBe('Design');
    });

    test('a record without a title shows the start of its ID', () => {
        expect(relatedTitles(['0193b6c0-0000-7000-8000-000000000009'], titles)).toBe('0193b6c0…');
        expect(relatedTitles(['0193b6c0-0000-7000-8000-000000000001'], undefined)).toBe('0193b6c0…');
    });

    test('nothing to name is empty', () => {
        expect(relatedTitles(null, titles)).toBe('');
        expect(relatedTitles([], titles)).toBe('');
        expect(relatedTitles('', titles)).toBe('');
    });
});
